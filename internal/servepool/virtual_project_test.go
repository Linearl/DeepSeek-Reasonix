package servepool

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/serve"
)

// TestVirtualProjectManifestAndSessions covers the task-16 protocol: a
// manifest-only virtual project ("global") appears in /manifest with state
// running, Open is a no-op success, and /p/<id>/sessions is served inline
// from the registered sessions source — no serve process involved.
func TestVirtualProjectManifestAndSessions(t *testing.T) {
	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual: []ProjectState{
			{ID: "global", Name: "Global", Root: "Global"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	if !m.IsVirtual("global") {
		t.Fatal("global should be virtual")
	}
	if m.IsVirtual("nope") {
		t.Fatal("unknown id must not be virtual")
	}
	// Open is a no-op success (no spawn attempt against the bogus binary).
	if err := m.Open("global"); err != nil {
		t.Fatalf("Open(global) = %v, want nil", err)
	}
	if m.Port("global") != 0 {
		t.Fatal("virtual project must not report a port")
	}

	g := NewGateway(m, "secret")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{
				{Name: "sess-1", Path: `C:\sessions\sess-1.jsonl`, Title: "First", Turns: 3, MtimeMilli: 1234},
			}, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	get := func(path string) (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 4096)
		n, _ := resp.Body.Read(buf)
		return resp, buf[:n]
	}

	// /manifest carries the virtual project.
	resp, body := get("/manifest")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("manifest status = %d", resp.StatusCode)
	}
	var projects []ProjectState
	if err := json.Unmarshal(body, &projects); err != nil {
		t.Fatalf("manifest decode: %v (%s)", err, body)
	}
	found := false
	for _, p := range projects {
		if p.ID == "global" && p.State == "running" && p.Name == "Global" {
			found = true
		}
	}
	if !found {
		t.Fatalf("manifest missing virtual global: %s", body)
	}

	// /p/global/sessions is served inline from the registered source.
	resp, body = get("/p/global/sessions")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual sessions status = %d (%s)", resp.StatusCode, body)
	}
	var entries []SessionEntry
	if err := json.Unmarshal(body, &entries); err != nil {
		t.Fatalf("sessions decode: %v (%s)", err, body)
	}
	if len(entries) != 1 || entries[0].Name != "sess-1" || entries[0].Turns != 3 {
		t.Fatalf("unexpected sessions payload: %s", body)
	}

	// tl2244: /p/<id>/status is now a supported inline endpoint (session-detail
	// expansion); the default view answers 200. Unknown tails keep the 501
	// degrade contract (gateway_virtual_endpoints_tl2244_test.go).
	resp, _ = get("/p/global/status")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("virtual status status = %d, want 200", resp.StatusCode)
	}
}

// TestVirtualProjectResumeHistory covers the inline history flow (task 16
// follow-up): resume binds a session inside AllowedDir, /history renders it;
// paths outside AllowedDir are rejected; history without a bound session
// answers 400.
func TestVirtualProjectResumeHistory(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "hist-1.jsonl")
	// Minimal native event-log-free transcript: one user line.
	if err := os.WriteFile(sessionPath, []byte(`{"role":"user","content":"hi"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsidePath := filepath.Join(t.TempDir(), "outside.jsonl")

	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	g := NewGateway(m, "secret")
	g.SetVirtualSource("global", VirtualSource{
		Sessions:   func() ([]SessionEntry, error) { return []SessionEntry{}, nil },
		History:    func(path string) (any, error) { return serve.HistoryJSONForFile(path) },
		AllowedDir: dir,
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	do := func(method, path string, body string) (*http.Response, []byte) {
		t.Helper()
		var rd io.Reader
		if body != "" {
			rd = strings.NewReader(body)
		}
		req, _ := http.NewRequest(method, ts.URL+path, rd)
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 64*1024)
		n, _ := resp.Body.Read(buf)
		return resp, buf[:n]
	}

	// History before resume → 400 (tl2514: explicit session reference required).
	if resp, _ := do(http.MethodGet, "/p/global/history", ""); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("history before resume = %d, want 400", resp.StatusCode)
	}

	// Resume with a path outside AllowedDir → 403.
	body := `{"path":"` + strings.ReplaceAll(outsidePath, `\`, `\\`) + `"}`
	if resp, _ := do(http.MethodPost, "/p/global/resume", body); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("resume outside scope = %d, want 403", resp.StatusCode)
	}

	// Resume inside scope → 204. tl2514 契约更新：读取不再消费 resume 绑定——
	// 无参 history 保持 400；显式 ?session=（完整路径）→ 200 with the user turn.
	body = `{"path":"` + strings.ReplaceAll(sessionPath, `\`, `\\`) + `"}`
	if resp, _ := do(http.MethodPost, "/p/global/resume", body); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("resume = %d, want 204", resp.StatusCode)
	}
	resp, raw := do(http.MethodGet, "/p/global/history", "")
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("selector-less history = %d, want 400 session_required (%s)", resp.StatusCode, raw)
	}
	resp, raw = do(http.MethodGet, "/p/global/history?session="+url.QueryEscape(strings.ReplaceAll(filepath.ToSlash(sessionPath), `\`, `/`)), "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("explicit-path history = %d (%s)", resp.StatusCode, raw)
	}
	if !strings.Contains(string(raw), `"role":"user"`) || !strings.Contains(string(raw), `"hi"`) {
		t.Fatalf("history payload missing user turn: %s", raw)
	}
}

// TestVirtualProjectSessionsSourceUnavailable is the tl2212 破坏即红对偶: a
// virtual source without a Sessions fn, one that errors, or one that returns
// nil without an error must all answer with a definite failure — never the
// historical silent `200 []` that made remote clients render "no
// conversations" while the workspace data was simply not wired in.
func TestVirtualProjectSessionsSourceUnavailable(t *testing.T) {
	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()

	get := func() (*http.Response, []byte) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/p/global/sessions", nil)
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, raw
	}

	// No source registered at all → 503 (pre-existing contract).
	resp, body := get()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("sessions without any source = %d (%s), want 503", resp.StatusCode, body)
	}

	// Source registered but Sessions fn missing → 501, not an empty success.
	g.SetVirtualSource("global", VirtualSource{})
	resp, body = get()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("sessions without Sessions fn = %d (%s), want 501", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "no sessions source") {
		t.Fatalf("sessions without Sessions fn body = %s, want explicit message", body)
	}

	// Sessions fn cannot provide data → 503 carrying the reason.
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return nil, errors.New("session directory unavailable")
		},
	})
	resp, body = get()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("sessions fn error = %d (%s), want 503", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), "session directory unavailable") {
		t.Fatalf("sessions fn error body = %s, want the fn's error message", body)
	}

	// Sessions fn returning nil without an error is a contract violation and
	// must surface as a failure, not an empty success.
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) { return nil, nil },
	})
	resp, body = get()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("sessions fn nil list = %d (%s), want 503", resp.StatusCode, body)
	}

	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) { return []SessionEntry{}, nil },
	})
	resp, body = get()
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("ready empty global directory: status=%d body=%s, want 200 []", resp.StatusCode, body)
	}
	if !m.IsVirtual("global") || m.Port("global") != 0 {
		t.Fatal("global must remain virtual without a serve port")
	}
}

// TestVirtualProjectSessionsWiredToWorkspaceDir is the tl2212 wiring shape:
// the desktop registers a Sessions fn that scans the main workspace's session
// directory (the same data plane its own tab lists), so GET /sessions returns
// the real list instead of an empty one, and the AllowedDir matches that same
// directory so resume/history stay in scope. Other virtual paths keep their
// 501 degrade-gracefully semantics.
func TestVirtualProjectSessionsWiredToWorkspaceDir(t *testing.T) {
	dir := t.TempDir()
	// Two transcript files like the workspace scanner would find.
	for _, name := range []string{"ws-1.jsonl", "ws-2.jsonl"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(`{"role":"user","content":"hi"}`+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m, err := NewManager(Config{
		ReasonixBin: "definitely-not-a-real-binary",
		Virtual:     []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	g := NewGateway(m, "secret")
	// Wire exactly like the desktop does: Sessions scans the workspace session
	// dir, AllowedDir is that same dir.
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			entries, err := os.ReadDir(dir)
			if err != nil {
				return nil, err
			}
			out := make([]SessionEntry, 0, len(entries))
			for _, e := range entries {
				name := e.Name()
				if filepath.Ext(name) != ".jsonl" {
					continue
				}
				out = append(out, SessionEntry{
					Name:    strings.TrimSuffix(name, ".jsonl"),
					Path:    filepath.Join(dir, name),
					Title:   strings.TrimSuffix(name, ".jsonl"),
					Turns:   1,
					Current: name == "ws-1.jsonl",
				})
			}
			return out, nil
		},
		History:    func(path string) (any, error) { return serve.HistoryJSONForFile(path) },
		AllowedDir: dir,
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/p/global/sessions", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("wired sessions status = %d (%s), want 200", resp.StatusCode, raw)
	}
	var listed []SessionEntry
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatalf("wired sessions decode: %v (%s)", err, raw)
	}
	if len(listed) != 2 {
		t.Fatalf("wired sessions = %s, want both workspace sessions", raw)
	}
	seen := map[string]bool{}
	for _, e := range listed {
		seen[e.Name] = true
		if !strings.HasPrefix(e.Path, dir) {
			t.Fatalf("session path %q outside the wired workspace dir %q", e.Path, dir)
		}
	}
	if !seen["ws-1"] || !seen["ws-2"] {
		t.Fatalf("wired sessions missing expected names: %s", raw)
	}

	// tl2244: /status stays 200 on a fully wired source too (session-detail
	// expansion); the unknown-tail 501 contract is guarded separately.
	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/p/global/status", nil)
	req2.Header.Set("Authorization", "Bearer secret")
	resp2, err := http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("virtual status after wiring = %d, want 200", resp2.StatusCode)
	}
}
