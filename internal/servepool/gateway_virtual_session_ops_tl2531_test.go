// tl2531 red-green set for the virtual session-ops routes. The Global-native
// family (no pooled serve owns the session; the desktop holds it directly)
// answered 501 on every one of these before the desktop-inline gate
// (用户 20261226 23:1x 真机实测). Each TestTL2531*GlobalNative* test goes red
// when the gate wiring is removed; the code tests pin the route-miss vs
// no-forward-target discriminator; pooled-fixture tests guard the untouched
// forward path (non-goal).
package servepool

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// tl2531 global-native fixture: a bound session NO pooled project owns (the
// Global workspace session dir), a stub serve that would answer any wrongly
// forwarded request, and a VirtualSessionGate recording what it was asked.
type gateProbeTL2531 struct {
	mu     sync.Mutex
	ops    []string
	bodies [][]byte
	paths  []string
}

func (p *gateProbeTL2531) recordOp(op string, body []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ops = append(p.ops, op)
	p.bodies = append(p.bodies, body)
}

func (p *gateProbeTL2531) lastOp() (string, []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.ops) == 0 {
		return "", nil
	}
	return p.ops[len(p.ops)-1], p.bodies[len(p.bodies)-1]
}

// gateAnswerTL2531 is the canned per-op answer the stub gate gives, mirroring
// the desktop gate's wire parity with internal/serve.
func gateAnswerTL2531(op string) (bool, int, string, []byte, http.Header) {
	switch op {
	case "attachments":
		return true, http.StatusOK, "application/json", []byte(`{"ref":".reasonix/attachments/gate-tl2531.png"}`), nil
	case "attachment":
		h := http.Header{}
		h.Set("Content-Type", "image/png")
		h.Set("Cache-Control", "private, max-age=3600")
		return true, http.StatusOK, "image/png", []byte("gatepng-tl2531"), h
	case "todos":
		return true, http.StatusOK, "application/json", []byte(`[{"content":"gate-todo-tl2531","status":"pending"}]`), nil
	case "model", "tool-approval-mode", "submit":
		return true, http.StatusNoContent, "", nil, nil
	case "composer-profile":
		return true, http.StatusOK, "application/json", []byte(`{"drainedApprovalIDs":["a1"]}`), nil
	}
	return false, 0, "", nil, nil
}

// gateFixtureTL2531: the manager registers one unrelated project (no owning
// map for the session), the backend answers any wrongly-forwarded request,
// and the gate records ops. sessPath lives outside every pooled session dir.
func gateFixtureTL2531(t *testing.T) (*httptest.Server, *gateProbeTL2531, *attachmentProbeTL2474, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))

	other := filepath.Join(home, "global-native-sessions")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	sessPath := filepath.Join(other, "video-cap-test.jsonl")
	if err := os.WriteFile(sessPath, []byte(`{"role":"user","content":"视频能力测试 fixture"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	gp := &gateProbeTL2531{}
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "video-cap-test", Path: sessPath, MtimeMilli: 1}}, nil
		},
		AllowedDir: other,
	})
	g.SetVirtualSessionGate(func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
		gp.recordOp(req.Op, req.Body)
		return gateAnswerTL2531(req.Op)
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts, gp, probe, sessPath
}

// pooledFixtureTL2531: the bound session lives in the registered project's
// session dir (the owning-serve forward shape), gate still installed — the
// precedence and fallthrough tests ride this.
func pooledFixtureTL2531(t *testing.T, gateHandled bool) (*httptest.Server, *gateProbeTL2531, *attachmentProbeTL2474, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))
	sessDir := projectSessionDirTL2474(t, root)
	sessPath := writeSessionFileTL2474(t, sessDir, "pooled-sess.jsonl")

	gp := &gateProbeTL2531{}
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "pooled-sess", Path: sessPath, MtimeMilli: 1}}, nil
		},
		AllowedDir: sessDir,
	})
	g.SetVirtualSessionGate(func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
		gp.recordOp(req.Op, req.Body)
		if !gateHandled {
			return false, 0, "", nil, nil
		}
		return gateAnswerTL2531(req.Op)
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts, gp, probe, sessPath
}

func resumeTL2531(t *testing.T, ts *httptest.Server, sessPath string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/p/global/resume",
		strings.NewReader(`{"path":`+strconv.Quote(sessPath)+`}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer s")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("resume = %d, want 204", resp.StatusCode)
	}
}

// Global-native (no pooled owner): desktop gate must answer inline.

func TestTL2531GlobalNativeAttachmentsUploadViaDesktopGate(t *testing.T) {
	ts, gp, probe, sessPath := gateFixtureTL2531(t)
	resumeTL2531(t, ts, sessPath)

	upload := `{"data":"` + base64.StdEncoding.EncodeToString([]byte("png")) + `","mime":"image/png"}`
	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/attachments", upload)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /p/global/attachments -> %d %q, want 200 via the desktop gate (pre-fix: 501 no forward target)", resp.StatusCode, body)
	}
	if !strings.Contains(body, ".reasonix/attachments/gate-tl2531.png") {
		t.Fatalf("upload body = %q, want the gate's @ref", body)
	}
	if op, reqBody := gp.lastOp(); op != "attachments" || !strings.Contains(string(reqBody), "image/png") {
		t.Fatalf("gate op/body = %q %q, want attachments with the upload body", op, string(reqBody))
	}
	if _, path, _, _ := probe.last(); path == "/attachments" {
		t.Fatalf("upload was forwarded to a serve (%s); the desktop gate must answer Global-native sessions inline", path)
	}
}

func TestTL2531GlobalNativeAttachmentReadBackViaDesktopGate(t *testing.T) {
	ts, _, probe, sessPath := gateFixtureTL2531(t)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodGet,
		ts.URL+"/p/global/attachment?path=.reasonix/attachments/gate-tl2531.png", "")
	if resp.StatusCode != http.StatusOK || body != "gatepng-tl2531" {
		t.Fatalf("GET /p/global/attachment -> %d %q, want 200 gatepng-tl2531 via the desktop gate (pre-fix: 501)", resp.StatusCode, body)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/png") {
		t.Fatalf("Content-Type = %q, want image/png", ct)
	}
	if _, path, _, _ := probe.last(); path == "/attachment" {
		t.Fatalf("read-back was forwarded to a serve; the desktop gate must answer inline")
	}
}

func TestTL2531GlobalNativeTodosViaDesktopGate(t *testing.T) {
	ts, _, probe, sessPath := gateFixtureTL2531(t)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /p/global/todos -> %d %q, want 200 via the desktop gate (pre-fix: 501 no forward target)", resp.StatusCode, body)
	}
	if !strings.Contains(body, "gate-todo-tl2531") {
		t.Fatalf("todos body = %q, want the gate's wire shape", body)
	}
	if _, path, _, _ := probe.last(); path == "/todos" {
		t.Fatalf("todos was forwarded to a serve; the desktop gate must answer inline")
	}
}

func TestTL2531GlobalModelSwitchViaDesktopGate(t *testing.T) {
	ts, gp, _, sessPath := gateFixtureTL2531(t)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/model", `{"ref":"minimax/MiniMax-M2"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /p/global/model -> %d %q, want 204 via the desktop gate (pre-fix: 501 unhandled route)", resp.StatusCode, body)
	}
	if op, reqBody := gp.lastOp(); op != "model" || !strings.Contains(string(reqBody), "minimax/MiniMax-M2") {
		t.Fatalf("gate op/body = %q %q, want model with the ref", op, string(reqBody))
	}
}

func TestTL2531GlobalToolApprovalModeViaDesktopGate(t *testing.T) {
	ts, gp, _, sessPath := gateFixtureTL2531(t)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/tool-approval-mode?session="+url.QueryEscape(sessPath)+"&expectedTabId=t&expectedBindVersion=v&expectedApprovalRevision=r", `{"mode":"auto"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /p/global/tool-approval-mode -> %d %q, want 204 via the desktop gate (pre-fix: 501 unhandled route)", resp.StatusCode, body)
	}
	if op, reqBody := gp.lastOp(); op != "tool-approval-mode" || !strings.Contains(string(reqBody), `"auto"`) {
		t.Fatalf("gate op/body = %q %q, want tool-approval-mode with the mode", op, string(reqBody))
	}
}

func TestTL2531GlobalComposerProfileViaDesktopGate(t *testing.T) {
	ts, gp, _, sessPath := gateFixtureTL2531(t)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/composer-profile?session="+url.QueryEscape(sessPath)+"&expectedTabId=t&expectedBindVersion=v&expectedApprovalRevision=r",
		`{"collaborationMode":"plan","toolApprovalMode":"ask","goal":""}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /p/global/composer-profile -> %d %q, want 200 via the desktop gate (pre-fix: 501 unhandled route)", resp.StatusCode, body)
	}
	if !strings.Contains(body, "drainedApprovalIDs") {
		t.Fatalf("composer-profile body = %q, want the serve wire shape", body)
	}
	if op, _ := gp.lastOp(); op != "composer-profile" {
		t.Fatalf("gate op = %q, want composer-profile", op)
	}
}

func TestTL2531GlobalSubmitEffortViaDesktopGate(t *testing.T) {
	ts, gp, _, sessPath := gateFixtureTL2531(t)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/submit", `{"input":"/effort high"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /p/global/submit (/effort) -> %d %q, want 204 via the desktop gate (pre-fix: 501 unhandled route)", resp.StatusCode, body)
	}
	if op, reqBody := gp.lastOp(); op != "submit" || !strings.Contains(string(reqBody), "/effort high") {
		t.Fatalf("gate op/body = %q %q, want submit with the effort command", op, string(reqBody))
	}
}

// 501 discriminator codes (requirement 3): "no such route" vs "no forward
// target" must be distinguishable in the error body so the client can give
// the right next step (GC 线 tl2529 在修文案侧).

func TestTL2531RouteMiss501CarriesRouteCode(t *testing.T) {
	m := attachmentsManagerTL2474(t, t.TempDir())
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "s", Path: "x.jsonl", MtimeMilli: 1}}, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/spawn-child-session", `{}`)
	if resp.StatusCode != http.StatusNotImplemented {
		t.Fatalf("route miss -> %d, want 501", resp.StatusCode)
	}
	var decoded struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("route-miss body %q is not JSON: %v", body, err)
	}
	if decoded.Code != "route_not_implemented" {
		t.Fatalf("route-miss code = %q, want route_not_implemented (client must tell this from no-forward-target)", decoded.Code)
	}
}

func TestTL2531NoForwardTarget501CarriesTargetCode(t *testing.T) {
	// Global-native session, NO gate installed (desktop did not register one —
	// e.g. an older desktop fronted by a newer gateway binary): the answer
	// must stay the definite 501 but carry the target discriminator.
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	m := attachmentsManagerTL2474(t, t.TempDir())
	other := filepath.Join(home, "orphan-sessions")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	sessPath := filepath.Join(other, "orphan.jsonl")
	if err := os.WriteFile(sessPath, []byte(`{"role":"user","content":"hi"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "orphan", Path: sessPath, MtimeMilli: 1}}, nil
		},
		AllowedDir: other,
	})
	ts := httptest.NewServer(g)
	defer ts.Close()
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/attachments", `{"data":"cG5n"}`)
	if resp.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "pooled project") {
		t.Fatalf("no-target upload -> %d %q, want 501 with the no-forward-target message", resp.StatusCode, body)
	}
	var decoded struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &decoded); err != nil {
		t.Fatalf("no-target body %q is not JSON: %v", body, err)
	}
	if decoded.Code != "no_forward_target" {
		t.Fatalf("no-target code = %q, want no_forward_target", decoded.Code)
	}
}

// Precedence and fallthrough: the real-project forward stays intact.

func TestTL2531GatePrecedesForwardWhenOwningServeExists(t *testing.T) {
	ts, _, probe, sessPath := pooledFixtureTL2531(t, true)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/attachments", `{"data":"cG5n","mime":"image/png"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "gate-tl2531") {
		t.Fatalf("upload -> %d %q, want the gate's answer to win over the forward", resp.StatusCode, body)
	}
	if _, path, _, _ := probe.last(); path == "/attachments" {
		t.Fatalf("forward happened despite the gate answering; gate must precede the owning-serve forward")
	}
}

func TestTL2531GateMissFallsBackToOwningServe(t *testing.T) {
	ts, gp, probe, sessPath := pooledFixtureTL2531(t, false)
	resumeTL2531(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/attachments", `{"data":"cG5n","mime":"image/png"}`)
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "tl2474.png") {
		t.Fatalf("gate-declined upload -> %d %q, want the owning-serve forward (real-project path must stay intact)", resp.StatusCode, body)
	}
	if _, path, _, _ := probe.last(); path != "/attachments" {
		t.Fatalf("forwarded path = %q, want /attachments", path)
	}
	if op, _ := gp.lastOp(); op != "attachments" {
		t.Fatalf("gate op = %q, want the consulted-then-declined attachments op", op)
	}
}

func TestTL2531GlobalWriteForwardsToOwningServe(t *testing.T) {
	// A pooled session addressed via /p/global with the gate declining must
	// forward model/todos/submit to the owning serve — the tl2323 shared
	// virtual entry keeps serving real-project sessions.
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))
	sessDir := projectSessionDirTL2474(t, root)
	sessPath := writeSessionFileTL2474(t, sessDir, "pooled-sess.jsonl")

	// Extend the backend with the write routes the forward targets; the mux
	// records into the same probe the assertions read.
	backend.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		probe.record(r)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/model":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/todos":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"content":"serve-todo","status":"pending"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/submit":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/attachments":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ref":".reasonix/attachments/tl2474.png"}`))
		default:
			http.NotFound(w, r)
		}
	})
	backend2 := httptest.NewServer(mux)
	defer backend2.Close()
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend2))

	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "pooled-sess", Path: sessPath, MtimeMilli: 1}}, nil
		},
		AllowedDir: sessDir,
	})
	g.SetVirtualSessionGate(func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
		return false, 0, "", nil, nil
	})
	ts := httptest.NewServer(g)
	defer ts.Close()
	resumeTL2531(t, ts, sessPath)

	resp, _ := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/model", `{"ref":"m"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /p/global/model (pooled session, gate declined) -> %d, want 204 from the owning serve", resp.StatusCode)
	}
	todosResp, todosBody := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if todosResp.StatusCode != http.StatusOK || !strings.Contains(todosBody, "serve-todo") {
		t.Fatalf("GET /p/global/todos (pooled session, gate declined) -> %d %q, want the serve's todos", todosResp.StatusCode, todosBody)
	}
	resp, _ = attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/submit", `{"input":"/effort high"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /p/global/submit (pooled session, gate declined) -> %d, want 204 from the owning serve", resp.StatusCode)
	}
	if _, path, _, _ := probe.last(); path != "/submit" {
		t.Fatalf("last forwarded path = %q, want /submit", path)
	}
}

// Unbound / bad-shape contracts on the new routes.

func TestTL2531GlobalWritesWithoutBoundSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	sessDir := projectSessionDirTL2474(t, root)
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "s", Path: filepath.Join(sessDir, "s.jsonl"), MtimeMilli: 1}}, nil
		},
		AllowedDir: sessDir,
	})
	g.SetVirtualSessionGate(func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
		return gateAnswerTL2531(req.Op)
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	// Without an original binding, policy changes fail even after resume.
	// Other writes retain their "POST /resume first" contract.
	for _, tc := range []struct{ method, path, body string }{
		{http.MethodPost, "/p/global/model", `{"ref":"m"}`},
		{http.MethodPost, "/p/global/tool-approval-mode", `{"mode":"auto"}`},
		{http.MethodPost, "/p/global/submit", `{"input":"/effort high"}`},
		{http.MethodPost, "/p/global/attachments", `{"data":"cG5n"}`},
	} {
		resp, body := attachmentsDoTL2474(t, tc.method, ts.URL+tc.path, tc.body)
		if tc.path == "/p/global/tool-approval-mode" {
			if resp.StatusCode != http.StatusConflict || !strings.Contains(body, "missing_target_identity") {
				t.Fatalf("unbound approval: %d %q", resp.StatusCode, body)
			}
			continue
		}
		if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "no session bound") {
			t.Fatalf("%s %s unbound -> %d %q, want 400 no-session-bound", tc.method, tc.path, resp.StatusCode, body)
		}
	}
}

// Whitelist text: the default route-miss message must list the new
// routes (the error text's next steps must exist).

func TestTL2531RouteMissMessageListsNewRoutes(t *testing.T) {
	m := attachmentsManagerTL2474(t, t.TempDir())
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "s", Path: "x.jsonl", MtimeMilli: 1}}, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	_, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/capabilities", "")
	for _, want := range []string{"/model", "/tool-approval-mode", "/composer-profile", "/submit"} {
		if !strings.Contains(body, want) {
			t.Fatalf("route-miss message %q does not list %s", body, want)
		}
	}
}

// Compile-time guard: the VirtualSessionGate wire types the desktop registers.
var _ VirtualSessionGateFunc = func(req VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
	_ = req.SessionPath
	return false, 0, "", nil, nil
}
