package servepool

// tl2474 P1: the virtual "global" scope had no attachment routes, so GC's
// image upload in 代理模式 (POST /p/global/attachments) hit the unhandled-route
// fallthrough and answered HTTP 501 — while a real project's /attachments
// proxied through fine (serve has had the endpoint since tl2277). The fix
// registers both read-side and write-side routes on the virtual scope and
// forwards them to the pooled project serve that owns the currently bound
// session: POST /attachments saves the upload into that project's workspace
// (the @ref a later inbox/submit message resolves), GET /attachment streams
// the saved image back.
//
// A6 red-first evidence (this file, before the gateway cases existed):
// TestGatewayVirtualAttachmentsForwardToOwningProjectServe failed with
// "POST /p/global/attachments -> 501, want 200" — the exact GC report shape
// ("图片上传失败: HTTP 501 Not Implemented").
//
// The 501 degrade contract itself stays pinned by
// TestGatewayVirtualUnregisteredRoutesAnswer501: routes the virtual scope
// deliberately does not implement (capabilities — the GC 台账判例) must keep
// answering the explicit JSON 501, never a silent 404/200.

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/config"
)

// attachmentsManagerTL2474 is newTestManager plus the virtual "global" scope
// the desktop registers (servepool_host.go) — the shape the attachment routes
// live behind.
func attachmentsManagerTL2474(t *testing.T, root string) *Manager {
	t.Helper()
	m, err := NewManager(Config{
		ReasonixBin:  "definitely-not-a-real-binary", // spawn always fails; forwards must hit the forced backend
		ProjectRoots: []string{root},
		Virtual:      []ProjectState{{ID: "global", Name: "Global", Root: "Global"}},
		IdleTimeout:  50 * time.Millisecond,
		SpawnTimeout: 300 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m
}

// attachmentProbeTL2474 records what the fake project serve received, so the
// test can assert the forward landed on the right route with per-project auth.
type attachmentProbeTL2474 struct {
	mu      sync.Mutex
	methods []string
	paths   []string
	cookies []string
	tokens  []string // ?token= query on the forwarded request (must be stripped)
}

func (p *attachmentProbeTL2474) record(r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.methods = append(p.methods, r.Method)
	p.paths = append(p.paths, r.URL.Path)
	p.cookies = append(p.cookies, r.Header.Get("Cookie"))
	p.tokens = append(p.tokens, r.URL.Query().Get("token"))
}

func (p *attachmentProbeTL2474) last() (method, path, cookie, token string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.methods) == 0 {
		return "", "", "", ""
	}
	return p.methods[len(p.methods)-1], p.paths[len(p.paths)-1], p.cookies[len(p.cookies)-1], p.tokens[len(p.tokens)-1]
}

// newAttachmentBackendTL2474 stands in for the pooled project serve: same
// routes and wire shapes as internal/serve (POST /attachments returns an @ref,
// GET /attachment streams bytes back).
func newAttachmentBackendTL2474(t *testing.T) (*httptest.Server, *attachmentProbeTL2474) {
	t.Helper()
	probe := &attachmentProbeTL2474{}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probe.record(r)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/attachments":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ref":".reasonix/attachments/tl2474.png"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/attachment":
			_, _ = w.Write([]byte("pngbytes-tl2474"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(backend.Close)
	return backend, probe
}

// attachmentsVirtualGatewayTL2474 builds the gateway with a virtual "global"
// scope whose AllowedDir is the registered project's session dir, plus the
// bound-session helper: POST /p/global/resume the way GC 代理模式 binds the
// foreground before uploading.
func attachmentsVirtualGatewayTL2474(t *testing.T, m *Manager, sessDir, sessPath string) *httptest.Server {
	t.Helper()
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "att-sess", Path: sessPath, MtimeMilli: 1}}, nil
		},
		AllowedDir: sessDir,
	})
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts
}

func attachmentsResumeTL2474(t *testing.T, ts *httptest.Server, sessPath string) {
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
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("resume = %d %q, want 204", resp.StatusCode, string(body))
	}
}

func attachmentsDoTL2474(t *testing.T, method, url, body string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer s")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, string(data)
}

func TestGatewayVirtualAttachmentsForwardToOwningProjectServe(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	id := WorkspaceSlug(root)

	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, id, backendPort(t, backend))

	// The session the virtual foreground will bind must live in the project's
	// session dir — the same dir the gateway maps back to the owning project.
	sessDir := config.ProjectSessionDir(root)
	if sessDir == "" {
		t.Fatal("project session dir unresolvable")
	}
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(strings.ToLower(sessDir), strings.ToLower(home)) {
		t.Fatalf("setup: session dir %q escaped the isolated home %q", sessDir, home)
	}
	sessPath := filepath.Join(sessDir, "att-sess.jsonl")
	if err := os.WriteFile(sessPath, []byte(`{"role":"user","content":"hello tl2474"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ts := attachmentsVirtualGatewayTL2474(t, m, sessDir, sessPath)
	attachmentsResumeTL2474(t, ts, sessPath)

	// A1: the upload rides the gateway into the project serve's
	// POST /attachments and the @ref comes back out.
	upload := `{"data":"` + base64.StdEncoding.EncodeToString([]byte("png")) + `","mime":"image/png"}`
	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/attachments", upload)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /p/global/attachments -> %d %q, want 200 with an @ref (pre-fix this was the GC 501)", resp.StatusCode, body)
	}
	if !strings.Contains(body, ".reasonix/attachments/tl2474.png") {
		t.Fatalf("upload body = %q, want the serve's @ref", body)
	}
	// The forward lands on the serve's route; the gateway's own ?token= must
	// not leak upstream. (The per-project reasonix_token cookie only rides
	// along when the pooled record carries a token — production spawns always
	// do; this harness forces a record without one.)
	if method, path, _, token := probe.last(); method != http.MethodPost || path != "/attachments" || token != "" {
		t.Fatalf("forwarded request = %s %s token=%q, want POST /attachments with no gateway token", method, path, token)
	}

	// Read side: GET /attachment streams the saved image back through the
	// gateway with the ?path= query intact.
	resp2, body2 := attachmentsDoTL2474(t, http.MethodGet,
		ts.URL+"/p/global/attachment?path=.reasonix/attachments/tl2474.png", "")
	if resp2.StatusCode != http.StatusOK || body2 != "pngbytes-tl2474" {
		t.Fatalf("GET /p/global/attachment -> %d %q, want 200 %q", resp2.StatusCode, body2, "pngbytes-tl2474")
	}
	if method, path, _, _ := probe.last(); method != http.MethodGet || path != "/attachment" {
		t.Fatalf("forwarded read = %s %s, want GET /attachment", method, path)
	}
}

// TestGatewayVirtualUnregisteredRoutesAnswer501 pins the A6 dual: routes the
// virtual scope deliberately does not implement (capabilities — the GC 台账
// 判例) must answer the explicit JSON 501 degrade, never a silent 404 or a
// fake 200, no matter how many routes get registered around them.
func TestGatewayVirtualUnregisteredRoutesAnswer501(t *testing.T) {
	m := attachmentsManagerTL2474(t, t.TempDir())
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "s", Path: "x.jsonl", MtimeMilli: 1}}, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	for _, tc := range []struct {
		method string
		path   string
	} {
		{http.MethodGet, "/p/global/capabilities"},
		{http.MethodPost, "/p/global/capabilities"},
	} {
		resp, body := attachmentsDoTL2474(t, tc.method, ts.URL+tc.path, "")
		if resp.StatusCode != http.StatusNotImplemented {
			t.Fatalf("%s %s -> %d, want the explicit 501 degrade", tc.method, tc.path, resp.StatusCode)
		}
		if !strings.Contains(body, "virtual project supports") {
			t.Fatalf("%s %s body = %q, want the capability-listing 501 message", tc.method, tc.path, body)
		}
	}
}

// TestGatewayVirtualAttachmentsWithoutBoundSession pins the registered-but-
// no-target contract: with the route registered but no foreground bound, the
// definite 400 (the same "POST /resume first" semantics as /history and
// /inbox/items) replaces the pre-fix unhandled-route 501.
func TestGatewayVirtualAttachmentsWithoutBoundSessionIsDefinite400(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	sessDir := config.ProjectSessionDir(root)
	if sessDir == "" {
		t.Fatal("project session dir unresolvable")
	}
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := attachmentsVirtualGatewayTL2474(t, m, sessDir, filepath.Join(sessDir, "att-sess.jsonl"))

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/attachments", `{"data":"cG5n"}`)
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(body, "no session bound") {
		t.Fatalf("POST without a bound session -> %d %q, want 400 no-session-bound", resp.StatusCode, body)
	}
	resp2, body2 := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/attachment?path=x.png", "")
	if resp2.StatusCode != http.StatusBadRequest || !strings.Contains(body2, "no session bound") {
		t.Fatalf("GET without a bound session -> %d %q, want 400 no-session-bound", resp2.StatusCode, body2)
	}
}

// TestGatewayVirtualAttachmentsOutsidePooledSet pins the unresolvable-target
// degrade: a bound session that no pooled project's session dir owns has no
// serve to forward to — the definite JSON 501 (tl2212 semantics: a definite
// failure the client can report, never an empty success), not a silent
// response.
func TestGatewayVirtualAttachmentsOutsidePooledSetIsDefinite501(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	m := attachmentsManagerTL2474(t, t.TempDir()) // registers one project, but the session below lives elsewhere

	other := filepath.Join(home, "elsewhere-sessions")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	sessPath := filepath.Join(other, "orphan-sess.jsonl")
	if err := os.WriteFile(sessPath, []byte(`{"role":"user","content":"hi"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ts := attachmentsVirtualGatewayTL2474(t, m, other, sessPath)
	attachmentsResumeTL2474(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodPost, ts.URL+"/p/global/attachments", `{"data":"cG5n"}`)
	if resp.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "pooled project") {
		t.Fatalf("POST outside the pooled set -> %d %q, want 501 with the no-forward-target message", resp.StatusCode, body)
	}
}
