package planusage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlanUsageConflictingMeasures(t *testing.T) {
	for _, tc := range []struct {
		name, fields string
		conflict     bool
	}{
		{"complete", `"percentage":20,"used":8,"remaining":2,"limit":10`, true},
		{"derived left", `"percentage":"90","used":1,"limit":10`, true},
		{"derived used", `"percentage":10,"remaining":1,"limit":10`, true},
		{"no total", `"percentage":90,"used":1,"remaining":9`, true},
		{"zero capacity", `"percentage":75,"used":0,"limit":0`, true},
		{"decimal mismatch", `"percentage":33.1,"used":1,"limit":3`, true},
		{"real zero", `"percentage":0,"used":0,"limit":10`, false},
		{"exhausted", `"percentage":100,"remaining":0,"limit":10`, false},
		{"rounded", `"percentage":33,"used":1,"limit":3`, false},
		{"rounded decimal", `"percentage":"66.7","used":2,"limit":3`, false},
		{"partial", `"percentage":30,"remaining":7`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"nextResetTime":1893456000,"amountUnit":"tokens",` + tc.fields + `}]}}`
			limits, code := Decode([]byte(raw))
			if code != "" {
				t.Fatal(code)
			}
			windows, status := normalize(limits)
			if len(windows) != 1 || windows[0].Kind != "five_hour" || windows[0].ResetAt == nil {
				t.Fatal("lost window metadata")
			}
			w := windows[0]
			if !tc.conflict {
				if status == "unknown" || w.UsedPercent == nil || w.RemainingPercent == nil || w.Remaining == nil {
					t.Fatal("lost consistent or incomplete measures")
				}
				return
			}
			if status != "unknown" || w.UsedPercent != nil || w.RemainingPercent != nil ||
				w.Used != nil || w.Remaining != nil || w.Total != nil || w.Unit != nil ||
				!slices.Contains(w.Unknown, "percentage") || !slices.Contains(w.Unknown, "amounts") {
				t.Fatal("conflicting measures were reported as usable")
			}
			weekly := limits[0]
			weekly.Unit = new(int64(6))
			weekly.Percentage = json.RawMessage("45")
			weekly.Used, weekly.Remaining, weekly.Total = nil, nil, nil
			both, status := normalize(append(limits, weekly))
			if status != "partial" || len(both) != 2 || both[1].RemainingPercent == nil || *both[1].RemainingPercent != 55 {
				t.Fatal("conflict affected an independent window")
			}
		})
	}
}

func TestPlanUsageWindows(t *testing.T) {
	for _, tt := range []struct {
		body, status, kind string
		pct, remain, reset bool
	}{
		{`"unit":3,"percentage":0`, "partial", "five_hour", true, false, false},
		{`"unit":6,"percentage":"41.5","nextResetTime":"2030-01-01T03:30:00+08:00"`, "partial", "weekly", true, false, true},
		{`"unit":6,"percentage":"3x","nextResetTime":10`, "unknown", "weekly", false, false, false},
		{`"unit":6,"percentage":null,"nextResetTime":"opaque"`, "unknown", "weekly", false, false, false},
		{`"unit":3,"number":6,"percentage":12`, "unknown", "unknown", true, false, false},
		{`"unit":42,"percentage":9`, "unknown", "unknown", true, false, false},
		{`"percentage":100,"nextResetTime":1893456000000`, "unknown", "unknown", true, false, true},
		{`"unit":3,"percentage":50,"amountUnit":"tokens","used":10,"limit":20,"nextResetTime":1893456000`, "ok", "five_hour", true, true, true},
		{`"unit":6,"amountUnit":"requests","remaining":10,"limit":20`, "partial", "weekly", false, true, false},
		{`"unit":3,"amountUnit":"credits","remaining":11,"used":10,"limit":20`, "unknown", "five_hour", false, false, false},
		{`"unit":3,"percentage":101,"amountUnit":"sentinel","used":10,"limit":20`, "unknown", "five_hour", false, false, false},
		{`"unit":3,"percentage":"NaN","amountUnit":"tokens","used":-5,"limit":1`, "unknown", "five_hour", false, false, false},
	} {
		data, code := Decode([]byte(`{"success":true,"data":{"limits":[{"type":"TOKENS_LIMIT",` + tt.body + `}]}}`))
		if code != "" {
			t.Errorf("parse %s: %s", tt.body, code)
			continue
		}
		out, status := normalize(data)
		if len(out) != 1 || status != tt.status {
			t.Errorf("%s: %v %s", tt.body, out, status)
			continue
		}
		w := out[0]
		if (w.UsedPercent != nil) != tt.pct || (w.RemainingPercent != nil) != tt.pct || w.Kind != tt.kind || (w.Remaining != nil) != tt.remain || (w.ResetAt != nil) != tt.reset {
			t.Errorf("%s: %+v", tt.body, w)
		}
		if w.UsedPercent != nil && *w.UsedPercent+*w.RemainingPercent != 100 {
			t.Fatal("bad percent")
		}
		if tt.remain && (w.Used == nil || w.Total == nil || *w.Used != 10 || *w.Total != 20 || *w.Remaining != 10) {
			t.Fatal("bad quantities")
		}
		if !tt.remain && w.Total != nil {
			t.Fatal("fabricated total")
		}
	}
	for _, v := range []string{"", `{"data":{}}`, `{"success":false,"msg":"sentinel"}`, "{"} {
		if _, code := Decode([]byte(v)); code == "" {
			t.Error("accepted malformed response")
		}
	}
}

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPlanUsageProviderBoundary(t *testing.T) {
	for _, tt := range []struct {
		status int
		code   string
	}{
		{401, "auth_failed"}, {403, "auth_failed"}, {429, "rate_limited"}, {503, "upstream_unavailable"}, {302, "upstream_unavailable"}, {504, "timeout"}, {200, "parse_error"},
	} {
		var calls int
		f := fakeTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.String() != CnEndpoint || req.Method != "GET" || req.Header.Get("Authorization") != "canary" {
				t.Fatal("unexpected provider request")
			}
			return &http.Response{StatusCode: tt.status, Header: http.Header{"Location": {"https://unknown.invalid/"}, "Retry-After": {"91"}}, Body: io.NopCloser(strings.NewReader("raw-canary"))}, nil
		})
		r := fetch(context.Background(), Source{Key: "canary", Endpoint: CnEndpoint}, f)
		if r.code != tt.code || calls != 1 || (tt.status == 429 && r.retryAfter != 91*time.Second) {
			t.Fatalf("status %d %v calls %d", tt.status, r, calls)
		}
		if fetch(context.Background(), Source{Key: "canary", Endpoint: "https://api.z.ai.invalid/"}, f).code != "unsupported" || calls != 1 {
			t.Fatal("queried other host")
		}
	}
	if networkError(context.DeadlineExceeded).code != "timeout" || networkError(errors.New("secret")).code != "upstream_unavailable" {
		t.Fatal("unbounded error")
	}
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	if retryAfter(now.Add(75*time.Second).Format(http.TimeFormat), now) != 75*time.Second {
		t.Fatal("date retry")
	}
}

func TestPlanUsageConcurrentCacheAndRotation(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	sources := []Source{{Identity: "private-id-a", Endpoint: CnEndpoint, Key: "fake-key-1"}, {Identity: "private-id-b", Endpoint: CnEndpoint, Key: "fake-key-2"}, {Identity: "private-id-c", Endpoint: GlobalEndpoint, Key: "fake-key-3"}}
	service := New("gateway-a", Options{MaxAge: 4 * time.Minute}, func() ([]Source, error) { return sources, nil })
	service.now = func() time.Time { return now }
	var calls [5]atomic.Int32
	var failure bool
	service.fetch = func(ctx context.Context, src Source) result {
		i := int(src.Key[len(src.Key)-1] - '0')
		calls[i].Add(1)
		if i == 2 && failure {
			return result{code: "rate_limited", retryAfter: 180 * time.Second}
		}
		pct := float64(10 * i)
		data := []Window{{Kind: "weekly", UsedPercent: &pct}}
		return result{status: "partial", windows: data}
	}
	read := func(force bool) Snapshot {
		data, err := service.read(context.Background(), force)
		if err != nil || len(data.Accounts) != 3 {
			t.Errorf("read %v size=%d", err, len(data.Accounts))
		}
		return data
	}
	wave := func(force bool, count int32) {
		var wg sync.WaitGroup
		for range 32 {
			wg.Go(func() { read(force) })
		}
		wg.Wait()
		for i := 1; i <= 3; i++ {
			if calls[i].Load() != count {
				t.Fatalf("account %d calls=%d want=%d", i, calls[i].Load(), count)
			}
		}
	}
	wave(false, 1)
	first := read(false)
	seen := map[string]bool{}
	for _, a := range first.Accounts {
		if seen[a.Alias] || a.Freshness != "fresh" || a.UpdatedAt == nil {
			t.Fatal("alias conflict")
		}
		seen[a.Alias] = true
	}
	if service.id("plan-alias", "a") == New("other", Options{}, nil).id("plan-alias", "a") {
		t.Fatal("alias not server bound")
	}
	sources[0], sources[2] = sources[2], sources[0]
	restart := New("gateway-a", Options{}, service.sources)
	restart.now, restart.fetch = service.now, service.fetch
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(func() Snapshot { v, _ := restart.read(context.Background(), false); return v }())
	if !bytes.Equal(a, b) || bytes.Contains(a, []byte("private-id")) || bytes.Contains(a, []byte("fake-key")) {
		t.Fatal("reordered, leaked or crossed account")
	}
	wave(true, 2)
	now = now.Add(16 * time.Second)
	wave(true, 3)
	now = now.Add(61 * time.Second)
	failure = true
	wave(false, 4)
	stale := read(true)
	var staleAlias string
	for _, a := range stale.Accounts {
		if *a.Windows[0].UsedPercent == 20 {
			staleAlias = a.Alias
			if a.Freshness != "stale" || a.Code != "rate_limited" || now.Sub(*a.UpdatedAt) != 61*time.Second {
				t.Fatal("failure dropped timestamp")
			}
		} else if a.Freshness != "fresh" {
			t.Fatal("independent account lost")
		}
	}
	if staleAlias == "" {
		t.Fatal("missing stale account")
	}
	now = now.Add(179 * time.Second)
	for _, a := range read(true).Accounts {
		if a.Alias == staleAlias && a.Freshness != "expired" {
			t.Fatal("expired cached quota shown as usable")
		}
	}
	if calls[2].Load() != 4 {
		t.Fatal("Retry-After ignored")
	}
	now = now.Add(time.Second)
	failure = false
	wave(false, 5)
	sources[1].Key = "fake-key-4"
	for _, a := range read(false).Accounts {
		if a.Alias == staleAlias && *a.Windows[0].UsedPercent != 40 {
			t.Fatal("stale key")
		}
	}
	if calls[4].Load() != 1 {
		t.Fatal("rotation not detected")
	}
}

func TestPlanUsageSharedCredential(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	sources := []Source{
		{Identity: "openai", Endpoint: CnEndpoint, Key: "synthetic-a"},
		{Identity: "anthropic", Endpoint: CnEndpoint, Key: "synthetic-a"},
		{Identity: "other", Endpoint: CnEndpoint, Key: "synthetic-b"},
		{Identity: "global", Endpoint: GlobalEndpoint, Key: "synthetic-a"},
	}
	s := New("synthetic-pair", Options{}, func() ([]Source, error) { return sources, nil })
	s.now = func() time.Time { return now }
	var calls atomic.Int32
	limited := false
	s.fetch = func(_ context.Context, src Source) result {
		calls.Add(1)
		p := 25.0
		if src.Endpoint == GlobalEndpoint {
			p = 50
		} else if src.Key == "synthetic-b" {
			if limited {
				return result{code: "rate_limited", retryAfter: time.Minute}
			}
			p = 75
		}
		return result{status: "partial", windows: []Window{{Kind: "weekly", UsedPercent: &p}}}
	}
	check := func(manual bool, wantCalls int32, second float64) {
		t.Helper()
		snapshot, err := s.read(context.Background(), manual)
		if err != nil || len(snapshot.Accounts) != 4 || calls.Load() != wantCalls {
			t.Fatalf("accounts=%d calls=%d want=%d err=%v", len(snapshot.Accounts), calls.Load(), wantCalls, err)
		}
		want := map[string]float64{}
		for i, pct := range []float64{25, second, 75, 50} {
			src := sources[i]
			want["glm-"+s.id("plan-alias", src.Identity, src.Endpoint)] = pct
		}
		for _, a := range snapshot.Accounts {
			pct, ok := want[a.Alias]
			if !ok || len(a.Windows) != 1 || a.Windows[0].UsedPercent == nil || *a.Windows[0].UsedPercent != pct {
				t.Fatal("alias was duplicated or attributed to the wrong quota")
			}
			if limited && pct == 75 {
				if a.Freshness != "stale" || a.Code != "rate_limited" {
					t.Fatal("shared account lost its rate limit or cached reading")
				}
			} else if a.Freshness != "fresh" || a.Code != "" {
				t.Fatal("unaffected or recovered account is not fresh")
			}
			delete(want, a.Alias)
		}
	}
	check(false, 3, 25)
	check(true, 3, 25)
	now = now.Add(time.Minute)
	check(false, 6, 25)
	sources[1].Key = "synthetic-b"
	check(false, 6, 75)
	limited = true
	now = now.Add(16 * time.Second)
	check(true, 9, 75)
	now = now.Add(16 * time.Second)
	check(true, 11, 75) // only the two unaffected quotas retry
	limited = false
	now = now.Add(44 * time.Second)
	check(false, 12, 75) // both aliases recover from one request
}

func TestPlanUsageHTTPPartialAndRateLimit(t *testing.T) {
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	s := New("gateway", Options{RequestsPerMinute: 2}, func() ([]Source, error) {
		return []Source{{Identity: "a", Endpoint: CnEndpoint, Key: "fake-key-1"}, {Identity: "b", Endpoint: GlobalEndpoint, Key: "fake-key-2"}, {Identity: "c", Endpoint: CnEndpoint, Key: ""}}, nil
	})
	s.now = func() time.Time { return now }
	var count atomic.Int32
	s.fetch = func(ctx context.Context, src Source) result {
		count.Add(1)
		if src.Key == "fake-key-2" {
			return result{code: "auth_failed"}
		}
		past := now.Add(-time.Minute)
		return result{status: "partial", windows: []Window{{Kind: "weekly", ResetAt: &past}}}
	}
	call := func(method string, port int) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/provider-plan-usage", nil)
		r.RemoteAddr = fmt.Sprintf("[::1]:%d", port)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if call("POST", 1).Code != 405 || count.Load() != 0 {
		t.Fatal("write was accepted")
	}
	for i := 1; i <= 2; i++ {
		w := call("GET", i)
		body := w.Body.String()
		if w.Code != 200 || strings.Contains(body, "fake-key") || !strings.Contains(body, "auth_failed") || !strings.Contains(body, "no_key") || !strings.Contains(body, `"usedPercent":null`) || strings.Contains(body, `"freshness":"fresh"`) {
			t.Fatalf("response %d %s", w.Code, body)
		}
	}
	w := call("GET", 3)
	if w.Code != 429 || w.Header().Get("Retry-After") != "60" || count.Load() != 2 {
		t.Fatalf("rate limit %d count %d", w.Code, count.Load())
	}
	now = now.Add(time.Minute)
	if call("GET", 4).Code != 200 {
		t.Fatal("still limited")
	}
}
