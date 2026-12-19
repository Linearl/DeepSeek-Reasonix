package desktopremote

// serve_session.go — tl2070 波1：serve 会话共享层自 main（remote_listing.go
// listing 段 + remote_tab.go 的 serveGet）迁入。这是泵链/serve/三族共用的
// 会话 HTTP 合同层：GET /sessions 行形态、loopback 客户端、会话栅栏头。
// main 侧经 remote_shims.go 别名引用（真源自此包）。

import (
	"bytes"
	"context"
	crand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"reasonix/internal/turntrace"
)

const (
	ServeSnapshotMaxBytes = 32 << 20
	ServeSessionsMaxBytes = 8 << 20
	ServeEventMaxBytes    = 8 << 20
)

// This listing-only bridge lets project groups show sessions before the full
// remote-tab attach and event-pump surface lands.

// ServeSessionEntry mirrors one GET /sessions row from the Serve.
type ServeSessionEntry struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Title      string `json:"title"`
	Turns      int    `json:"turns"`
	Current    bool   `json:"current"`
	Running    bool   `json:"running"`
	TakenOver  bool   `json:"takenOver,omitempty"`
	MtimeMilli int64  `json:"mtimeMilli"`
}

type ServeHTTPStatusError struct {
	url        string
	statusCode int
	message    string
}

func (e *ServeHTTPStatusError) Error() string {
	if e.message != "" {
		return fmt.Sprintf("%s: status %d: %s", e.url, e.statusCode, e.message)
	}
	return fmt.Sprintf("%s: status %d", e.url, e.statusCode)
}

// RemoteSessionView mirrors one serve /sessions entry on the frontend side.
// tl2070 波1 ①a：视图类型随域迁移（main 留别名，wailsjs 模型漂移经
// check-bridge-signatures 登记制收口）。
type RemoteSessionView struct {
	Name           string `json:"name"`
	Path           string `json:"path,omitempty"`
	Title          string `json:"title,omitempty"`
	Turns          int    `json:"turns,omitempty"`
	Current        bool   `json:"current,omitempty"`
	Running        bool   `json:"running,omitempty"`
	LastActivityAt int64  `json:"lastActivityAt,omitempty"`
	Pinned         bool   `json:"pinned,omitempty"`
}

// ServeURL joins a serve base URL and an API path.
func ServeURL(base, path string) string {
	return strings.TrimRight(base, "/") + path
}

func NewServeHTTPClient(base string) (*http.Client, error) {
	parsed, err := url.Parse(strings.TrimSpace(base))
	if err != nil {
		return nil, fmt.Errorf("invalid remote serve URL: %w", err)
	}
	ip := net.ParseIP(parsed.Hostname())
	if parsed.Scheme != "http" || ip == nil || !ip.IsLoopback() || parsed.User != nil {
		return nil, fmt.Errorf("remote serve URL must use loopback HTTP")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{
		Jar:       jar,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}, nil
}

// ServePost keeps the bounded response text in failures so remote lease and
// busy-state hints reach the desktop surface.
func ServePost(ctx context.Context, client *http.Client, url string, body []byte) error {
	_, err := ServePostSessionPath(ctx, client, url, body)
	return err
}

const ExpectedSessionPathHeader = "X-Reasonix-Expected-Session-Path"
const ExpectedModelSettingsHeader = "X-Reasonix-Expected-Model-Settings"

// ServePostForSession fences a foreground mutation to the session the Desktop
// tab displayed when the command was issued. Older Serve binaries ignore the
// optional header and retain their single-session behavior.
func ServePostForSession(ctx context.Context, client *http.Client, url string, body []byte, expectedPath string, modelRevision ...string) error {
	if body == nil {
		body = []byte("{}")
	}
	resp, err := ServeDoForSession(ctx, client, http.MethodPost, url, body, expectedPath, modelRevision...)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	return &ServeHTTPStatusError{
		url: url, statusCode: resp.StatusCode, message: strings.TrimSpace(string(data)),
	}
}

// ServePostSessionPath preserves the ordinary 2xx contract while reading the
// optional path header returned by session-rotation endpoints. Older Serve
// binaries omit it and keep their legacy untagged single-session behavior.
func ServePostSessionPath(ctx context.Context, client *http.Client, url string, body []byte) (string, error) {
	return ServePostSessionPathForSession(ctx, client, url, body, "")
}

func ServePostSessionPathForSession(ctx context.Context, client *http.Client, url string, body []byte, expectedPath string) (string, error) {
	if body == nil {
		body = []byte("{}")
	}
	resp, err := ServeDoForSession(ctx, client, http.MethodPost, url, body, expectedPath)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return strings.TrimSpace(resp.Header.Get("X-Reasonix-Session-Path")), nil
	}
	return "", &ServeHTTPStatusError{
		url: url, statusCode: resp.StatusCode, message: strings.TrimSpace(string(data)),
	}
}

// ServeDo issues a JSON request; the csrf guard rejects non-JSON POSTs.
func ServeDo(ctx context.Context, client *http.Client, method, url string, body []byte) (*http.Response, error) {
	return ServeDoForSession(ctx, client, method, url, body, "")
}

// ReqTraceIDHeader 是跨进程 trace 传播头（tl1980）。serve 侧 internal/serve
// 持同一字面量（跨模块常量不共享——schema 文档是权威钉面）。
const ReqTraceIDHeader = "X-Reasonix-Req-Id"

// newReqTraceID 生成 req_<16hex> 形态的请求 trace id（serve 侧
// validReqTraceID 只认本形态）。
func newReqTraceID() string {
	b := make([]byte, 8)
	if _, err := crand.Read(b); err != nil {
		return ""
	}
	return "req_" + hex.EncodeToString(b)
}

// spanStatusClass 折叠响应状态到观测枚举（serve 侧 httpStatusClass 同表）。
func spanStatusClass(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "ok"
	case code >= 300 && code < 400:
		return "redirect"
	case code >= 400 && code < 500:
		return "client-error"
	default:
		return "server-error"
	}
}

func ServeDoForSession(ctx context.Context, client *http.Client, method, url string, body []byte, expectedPath string, modelRevision ...string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if len(modelRevision) > 0 && modelRevision[0] != "" {
		req.Header.Set(ExpectedModelSettingsHeader, modelRevision[0])
	}
	if expectedPath = strings.TrimSpace(expectedPath); expectedPath != "" {
		req.Header.Set(ExpectedSessionPathHeader, expectedPath)
	}
	// tl1980 跨进程 span：POST 附 req id 头并在出站前后落 serve-send span 对
	// （serve 侧对应 serve-recv；双方同一 trace_id 供脚本合并）。GET（事件泵
	// /listing）不打点——长连与高频读不应产行。id 生成失败（熵不可用）时
	// 跳过打点直发，绝不因观测阻塞请求。
	if method == http.MethodPost {
		reqID := newReqTraceID()
		if reqID != "" && turntrace.IsValidCrossProcSpan("serve-send") {
			req.Header.Set(ReqTraceIDHeader, reqID)
			turntrace.SpanNote("serve-send", reqID, "begin", 0, "")
			start := time.Now()
			resp, doErr := client.Do(req)
			status := "ok"
			if doErr != nil {
				status = "err"
			} else {
				status = spanStatusClass(resp.StatusCode)
			}
			turntrace.SpanNote("serve-send", reqID, "end", time.Since(start).Milliseconds(), status)
			return resp, doErr
		}
	}
	return client.Do(req)
}

// ServeHandshake exchanges the pre-shared token for the session cookie.
// Serve replies 204 on success; the cookie lands in client's jar.
func ServeHandshake(ctx context.Context, client *http.Client, base, token string) error {
	body, err := json.Marshal(map[string]string{"token": token})
	if err != nil {
		return err
	}
	resp, err := ServeDo(ctx, client, http.MethodPost, ServeURL(base, "/auth/token"), body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusNoContent {
		return nil
	}
	return fmt.Errorf("serve auth handshake: status %d", resp.StatusCode)
}

// ServeSessions lists the serve's sessions.
func ServeSessions(ctx context.Context, client *http.Client, base string) ([]ServeSessionEntry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ServeURL(base, "/sessions"), nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("serve /sessions: status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, ServeSessionsMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > ServeSessionsMaxBytes {
		return nil, fmt.Errorf("serve /sessions response exceeds %d bytes", ServeSessionsMaxBytes)
	}
	var out []ServeSessionEntry
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func SingleCurrentServeSession(entries []ServeSessionEntry) *ServeSessionEntry {
	var current *ServeSessionEntry
	for i := range entries {
		if !entries[i].Current {
			continue
		}
		if current != nil {
			return nil
		}
		current = &entries[i]
	}
	return current
}

func SessionRunningConflict(entries []ServeSessionEntry, live map[string]bool) bool {
	listedPaths := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		listedPaths[entry.Path] = struct{}{}
		if running, ok := live[entry.Path]; entry.Running && ok && !running {
			return true
		}
	}
	for path, running := range live {
		if _, listed := listedPaths[path]; !running && !listed {
			return true
		}
	}
	return false
}

func SessionRunning(listed bool, live map[string]bool, path string, preferLive bool) bool {
	if preferLive {
		if running, ok := live[path]; ok {
			// A raced false can mean a completed turn or remaining background jobs.
			// The bounded refresh resolves the ordinary case; after repeated races,
			// retain the conservative row rather than hiding active background work.
			if listed && !running {
				return true
			}
			return running
		}
	}
	return listed || live[path]
}

func AuthoritativeSessionTitle(hostID, workspace string, current *ServeSessionEntry) string {
	if current == nil {
		return ""
	}
	title := strings.TrimSpace(current.Title)
	if override := RemoteSessionTitleOverride(hostID, workspace, current.Name); override != "" {
		title = override
	}
	if title == "" {
		title = RemoteWorkspaceName(workspace)
	}
	return title
}

// ServeGet fetches a JSON member of the tab snapshot, returning the raw
// payload for verbatim passthrough.（原 remote_tab.go serveGet）
func ServeGet(ctx context.Context, client *http.Client, url string) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, ServeSnapshotMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > ServeSnapshotMaxBytes {
		return nil, fmt.Errorf("%s: response exceeds %d bytes", url, ServeSnapshotMaxBytes)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	return json.RawMessage(data), nil
}
