package planusage

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	CnEndpoint     = "https://open.bigmodel.cn/api/monitor/usage/quota/limit"
	GlobalEndpoint = "https://api.z.ai/api/monitor/usage/quota/limit"
)

func fetch(ctx context.Context, src Source, transport http.RoundTripper) result {
	if src.Endpoint != CnEndpoint && src.Endpoint != GlobalEndpoint {
		return result{code: "unsupported"}
	}
	return queryEndpoint(ctx, src, transport, false, decodeZhipu)
}

// decodeZhipu adapts the GLM wire to the shared parser contract: the second
// return is a failure code only — the window status is recomputed from the
// windows themselves (windowsStatus, identical to normalize's grade).
func decodeZhipu(body []byte) ([]Window, string) {
	limits, code := Decode(body)
	if code != "" {
		return nil, code
	}
	windows, _ := normalize(limits)
	return windows, ""
}

// queryEndpoint performs one GET against an endpoint the caller already
// allow-listed, with the family's auth header shape, and hands the 2xx body to
// the family's parser. Zhipu takes the raw key with NO Bearer prefix; the
// other families take Bearer — the two header shapes are not interchangeable.
func queryEndpoint(ctx context.Context, src Source, transport http.RoundTripper, bearer bool, parse func([]byte) ([]Window, string)) result {
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.Endpoint, nil)
	if err != nil {
		return result{code: "unsupported"}
	}
	if bearer {
		req.Header.Set("Authorization", "Bearer "+src.Key)
	} else {
		req.Header.Set("Authorization", src.Key)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Language", "en-US,en")
	resp, err := client.Do(req)
	if err != nil {
		return networkError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		code := "upstream_unavailable"
		switch resp.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			code = "auth_failed"
		case http.StatusTooManyRequests:
			code = "rate_limited"
		case http.StatusRequestTimeout, http.StatusGatewayTimeout:
			code = "timeout"
		}
		return result{code: code, retryAfter: retryAfter(resp.Header.Get("Retry-After"), time.Now())}
	}
	const limit = 1 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return networkError(err)
	}
	if len(raw) > limit {
		return result{code: "parse_error"}
	}
	windows, code := parse(raw)
	if code != "" {
		return result{code: code}
	}
	return result{windows: windows, status: windowsStatus(windows)}
}

func networkError(err error) result {
	var e net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &e) && e.Timeout() {
		return result{code: "timeout"}
	}
	return result{code: "upstream_unavailable"}
}

func retryAfter(header string, now time.Time) time.Duration {
	if sec, err := strconv.ParseUint(strings.TrimSpace(header), 10, 32); err == nil {
		return time.Duration(sec) * time.Second
	}
	if at, err := http.ParseTime(header); err == nil && at.After(now) {
		return at.Sub(now)
	}
	return 0
}

type bucket struct {
	until time.Time
	calls int
}

// Bucket by the live socket peer. Forwarded headers and device ids are not
// authenticated principals and must not allow a caller to reset the limit.
func (s *Service) limit(addr string) int {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	id := s.id("plan-client", host)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	for k, v := range s.clients {
		if !v.until.After(now) {
			delete(s.clients, k)
		}
	}
	b, ok := s.clients[id]
	if !ok {
		if len(s.clients) >= 512 {
			return 60
		}
		b.until = now.Add(time.Minute)
	}
	if b.calls >= s.options.RequestsPerMinute {
		return max(1, int(math.Ceil(b.until.Sub(now).Seconds())))
	}
	b.calls++
	s.clients[id] = b
	return 0
}

// ServeHTTP is mounted only behind the desktop gateway's bearer and policy gates.
func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fail := func(status int, code string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if seconds := s.limit(r.RemoteAddr); seconds > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(seconds))
		fail(http.StatusTooManyRequests, "client_rate_limited")
		return
	}
	data, err := s.read(r.Context(), r.URL.Query().Get("refresh") == "1")
	if err != nil {
		fail(http.StatusServiceUnavailable, "config_unavailable")
		return
	}
	_ = json.NewEncoder(w).Encode(data)
}
