// tl2677 red-green set for the virtual scope's POST /p/<id>/delete-session
// (the gateway 501'd it before this route). Pins the wire contract the N-rod
// GC client consumes: recycle-only semantics (the stub gate trashes; the
// transcript bytes survive in .trash — never a hard remove), the definite
// 404/409/400 coded misses, the coded 501 for a missing or declining gate,
// and two hard-safety invariants: NEVER forwarded to the pooled serve chain
// (its /delete-session hard-removes), and a /sessions 503 leaves the delete
// chain fully functional.
package servepool

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const tl2677SessionName = "tl2677-gone.jsonl"

var tl2677TranscriptBytes = []byte(`{"role":"user","content":"tl2677 fixture transcript"}` + "\n")

// tl2677GateStub is the delete arm of a VirtualSessionGate stub: it performs
// the desktop hook's wire contract in stub form — the transcript moves into
// the session dir's .trash bucket (the recycle semantics) and the endpoint
// answers 204 empty — or one of the canned rejections below.
func tl2677GateStub(t *testing.T, sessPath string) VirtualSessionGateFunc {
	return func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
		if req.Op != "delete-session" {
			return false, 0, "", nil, nil
		}
		if req.SessionPath != sessPath {
			t.Errorf("gate consulted with an unexpected path %q, want %q", req.SessionPath, sessPath)
		}
		dir := filepath.Dir(req.SessionPath)
		key := filepath.Base(req.SessionPath)
		bucket := filepath.Join(dir, ".trash", key)
		if err := os.MkdirAll(bucket, 0o755); err != nil {
			t.Errorf("stub trash mkdir: %v", err)
			return virtualGateStubError(http.StatusInternalServerError, "delete_failed", "stub trash mkdir failed")
		}
		if err := os.Rename(req.SessionPath, filepath.Join(bucket, key)); err != nil {
			t.Errorf("stub trash move: %v", err)
			return virtualGateStubError(http.StatusInternalServerError, "delete_failed", "stub trash move failed")
		}
		return true, http.StatusNoContent, "", nil, nil
	}
}

// virtualGateStubError is the coded {"error","code"} body shape the stub
// gate answers with (the virtualGateJSONError wire family, test-local).
func virtualGateStubError(status int, code, message string) (bool, int, string, []byte, http.Header) {
	payload, _ := json.Marshal(map[string]string{"error": message, "code": code})
	return true, status, "application/json", payload, nil
}

// deleteFixtureTL2677: one global-scope session dir holding
// tl2677-gone.jsonl, a stub serve that RECORDS any wrongly forwarded request
// (spawn is forced to it), and a trash-simulating session gate. Returns the
// server, the probe (empty last() = nothing was ever forwarded), the global
// session dir and the session path.
func deleteFixtureTL2677(t *testing.T) (*httptest.Server, *attachmentProbeTL2474, string, string) {
	t.Helper()
	return deleteFixtureWithGateTL2677(t, tl2677GateStub)
}

// deleteFixtureWithGateTL2677 is deleteFixtureTL2677 with the gate injectable
// (nil = no gate wired — the coded-501 degrade shape).
func deleteFixtureWithGateTL2677(t *testing.T, gate func(*testing.T, string) VirtualSessionGateFunc) (*httptest.Server, *attachmentProbeTL2474, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))

	globalDir := filepath.Join(home, "global-sessions")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessPath := filepath.Join(globalDir, tl2677SessionName)
	if err := os.WriteFile(sessPath, tl2677TranscriptBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: strings.TrimSuffix(tl2677SessionName, ".jsonl"), Path: sessPath, MtimeMilli: 1}}, nil
		},
		AllowedDir: globalDir,
	})
	if gate != nil {
		g.SetVirtualSessionGate(gate(t, sessPath))
	}
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts, probe, globalDir, sessPath
}

func postDeleteTL2677(t *testing.T, ts *httptest.Server, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/p/global/delete-session", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer s")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		raw.Write(buf[:n])
		if rerr != nil {
			break
		}
	}
	return resp, raw.String()
}

func noForwardTL2677(t *testing.T, probe *attachmentProbeTL2474) {
	t.Helper()
	if method, path, _, _ := probe.last(); method != "" || path != "" {
		t.Fatalf("delete reached the pooled serve chain (%s %s); the virtual scope must never forward a delete (the serve hard-removes)", method, path)
	}
}

// 删除成功 = 回收语义生效：204；原文 jsonl 离开会话目录；字节级原文仍在
// .trash 桶里（禁硬删断言）；全程零转发。
func TestTL2677DeleteSessionTrashesTranscript(t *testing.T) {
	ts, probe, globalDir, sessPath := deleteFixtureTL2677(t)

	resp, body := postDeleteTL2677(t, ts, `{"name":"tl2677-gone"}`)
	if resp.StatusCode != http.StatusNoContent || body != "" {
		t.Fatalf("delete = %d %q, want 204 empty (the serve delete-family success shape)", resp.StatusCode, body)
	}
	if _, err := os.Stat(sessPath); !os.IsNotExist(err) {
		t.Fatalf("session file still in the session dir after delete: %v", err)
	}
	key := tl2677SessionName
	trashed := filepath.Join(globalDir, ".trash", key, key)
	got, err := os.ReadFile(trashed)
	if err != nil {
		t.Fatalf("trashed transcript missing at %s: %v", trashed, err)
	}
	if string(got) != string(tl2677TranscriptBytes) {
		t.Fatalf("trashed transcript bytes drifted: got %q want %q", got, tl2677TranscriptBytes)
	}
	noForwardTL2677(t, probe)

	// The follow-up delete of the now-absent name is a definite coded 404.
	resp, body = postDeleteTL2677(t, ts, `{"name":"tl2677-gone"}`)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "session_not_found") {
		t.Fatalf("second delete = %d %q, want coded 404 session_not_found", resp.StatusCode, body)
	}
}

// 会话不存在 = 明确 404 类错误码（never a silent 200）。
func TestTL2677DeleteSessionNotFoundCoded(t *testing.T) {
	ts, probe, _, _ := deleteFixtureTL2677(t)

	resp, body := postDeleteTL2677(t, ts, `{"name":"never-existed"}`)
	if resp.StatusCode != http.StatusNotFound || !strings.Contains(body, "session_not_found") {
		t.Fatalf("missing delete = %d %q, want coded 404 session_not_found", resp.StatusCode, body)
	}
	noForwardTL2677(t, probe)
}

// 歧义名（同名命中多个 allowed 目录）= 明确 409，绝不删第一个命中。
func TestTL2677DeleteSessionAmbiguousName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))

	globalDir := filepath.Join(home, "global-sessions")
	projectDir := projectSessionDirTL2474(t, root)
	for _, dir := range []string{globalDir, projectDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, tl2677SessionName), tl2677TranscriptBytes, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions:      func() ([]SessionEntry, error) { return []SessionEntry{}, nil },
		AllowedDir:    globalDir,
		AllowedDirsFn: func() []string { return []string{projectDir} },
	})
	g.SetVirtualSessionGate(func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
		t.Errorf("gate consulted for an ambiguous name: %+v", req)
		return true, http.StatusNoContent, "", nil, nil
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	resp, body := postDeleteTL2677(t, ts, `{"name":"tl2677-gone"}`)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "ambiguous_session") {
		t.Fatalf("ambiguous delete = %d %q, want coded 409 ambiguous_session", resp.StatusCode, body)
	}
	for _, dir := range []string{globalDir, projectDir} {
		if _, err := os.Stat(filepath.Join(dir, tl2677SessionName)); err != nil {
			t.Fatalf("ambiguous delete removed a file in %s: %v", dir, err)
		}
	}
	noForwardTL2677(t, probe)
}

// 穿越名 = 明确 403；越界金丝雀文件原样不动，真实会话同样不动。
func TestTL2677DeleteSessionTraversalOutOfScope(t *testing.T) {
	ts, probe, globalDir, sessPath := deleteFixtureTL2677(t)

	// "../tl2677-escape.jsonl" from the session dir lands exactly here (the
	// allowed dir's parent). Plant the canary so the assertion proves the
	// refusal, not a lucky miss.
	canary := filepath.Join(filepath.Dir(globalDir), "tl2677-escape.jsonl")
	if err := os.WriteFile(canary, []byte("canary"), 0o644); err != nil {
		t.Fatal(err)
	}

	resp, body := postDeleteTL2677(t, ts, `{"name":"../tl2677-escape.jsonl"}`)
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "path_out_of_scope") {
		t.Fatalf("traversal delete = %d %q, want coded 403 path_out_of_scope", resp.StatusCode, body)
	}
	if _, err := os.Stat(canary); err != nil {
		t.Fatalf("out-of-scope canary was disturbed: %v", err)
	}
	if _, err := os.Stat(sessPath); err != nil {
		t.Fatalf("real session disturbed by a traversal attempt: %v", err)
	}
	noForwardTL2677(t, probe)
}

// 空 name = coded 400。
func TestTL2677DeleteSessionMissingName(t *testing.T) {
	ts, _, _, _ := deleteFixtureTL2677(t)

	for _, body := range []string{`{}`, `{"name":"  "}`, `not json`} {
		resp, payload := postDeleteTL2677(t, ts, body)
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(payload, "missing_name") {
			t.Fatalf("body %q = %d %q, want coded 400 missing_name", body, resp.StatusCode, payload)
		}
	}
}

// gate 未接线 = coded 501 delete_unavailable（端点存在但不能力行，绝不静默）。
func TestTL2677DeleteSessionNoHookCoded501(t *testing.T) {
	ts, probe, _, sessPath := deleteFixtureWithGateTL2677(t, nil)

	resp, body := postDeleteTL2677(t, ts, `{"name":"tl2677-gone"}`)
	if resp.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "delete_unavailable") {
		t.Fatalf("no-gate delete = %d %q, want coded 501 delete_unavailable", resp.StatusCode, body)
	}
	if _, err := os.Stat(sessPath); err != nil {
		t.Fatalf("session file disturbed without a gate: %v", err)
	}
	noForwardTL2677(t, probe)
}

// gate 拒答 = coded 501，文件原地不动，且绝不转发到硬删链。
func TestTL2677DeleteSessionHookDeclineCoded501(t *testing.T) {
	ts, probe, _, sessPath := deleteFixtureWithGateTL2677(t, func(*testing.T, string) VirtualSessionGateFunc {
		return func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
			return false, 0, "", nil, nil
		}
	})

	resp, body := postDeleteTL2677(t, ts, `{"name":"tl2677-gone"}`)
	if resp.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "delete_unavailable") {
		t.Fatalf("declining gate = %d %q, want coded 501 delete_unavailable", resp.StatusCode, body)
	}
	if _, err := os.Stat(sessPath); err != nil {
		t.Fatalf("session file disturbed by a declining gate: %v", err)
	}
	noForwardTL2677(t, probe)
}

// 失败契约可消费：gate 的 coded 409 session_busy（桌面 busy 族的形状）原样
// 透传，文件不动。
func TestTL2677DeleteSessionBusyContractForwarded(t *testing.T) {
	ts, probe, _, sessPath := deleteFixtureWithGateTL2677(t, func(*testing.T, string) VirtualSessionGateFunc {
		return func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
			if req.Op != "delete-session" {
				return false, 0, "", nil, nil
			}
			return virtualGateStubError(http.StatusConflict, "session_busy", "this session is in use by another Reasonix window or process")
		}
	})

	resp, body := postDeleteTL2677(t, ts, `{"name":"tl2677-gone"}`)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "session_busy") {
		t.Fatalf("busy delete = %d %q, want coded 409 session_busy verbatim", resp.StatusCode, body)
	}
	if _, err := os.Stat(sessPath); err != nil {
		t.Fatalf("session file disturbed by a busy refusal: %v", err)
	}
	noForwardTL2677(t, probe)
}

// 503 场景行为可解释：/sessions 源不可用 → 列表 503 带明确错误 JSON；同一
// 服务器上删除链路照常工作（删除不依赖列表，503 只属于列表）。
func TestTL2677Sessions503DeleteChainStillWorks(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))
	globalDir := filepath.Join(home, "global-sessions")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	sessPath := filepath.Join(globalDir, tl2677SessionName)
	if err := os.WriteFile(sessPath, tl2677TranscriptBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		// The 间歇 503 shape (tl2212): the source cannot see the data right
		// now — a definite error, never a silent empty list.
		Sessions:   func() ([]SessionEntry, error) { return nil, errors.New("session directory unavailable, retry later") },
		AllowedDir: globalDir,
	})
	g.SetVirtualSessionGate(tl2677GateStub(t, sessPath))
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/p/global/sessions", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer s")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	listBody := new(strings.Builder)
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		listBody.Write(buf[:n])
		if rerr != nil {
			break
		}
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable || !strings.Contains(listBody.String(), "session directory unavailable") {
		t.Fatalf("sessions under outage = %d %q, want 503 with the definite error JSON", resp.StatusCode, listBody.String())
	}

	resp, body := postDeleteTL2677(t, ts, `{"name":"tl2677-gone"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete under sessions-503 = %d %q, want 204 (the delete chain does not depend on the listing)", resp.StatusCode, body)
	}
	trashed := filepath.Join(globalDir, ".trash", tl2677SessionName, tl2677SessionName)
	if _, err := os.Stat(trashed); err != nil {
		t.Fatalf("transcript not in the trash bucket under sessions-503: %v", err)
	}
	noForwardTL2677(t, probe)
}
