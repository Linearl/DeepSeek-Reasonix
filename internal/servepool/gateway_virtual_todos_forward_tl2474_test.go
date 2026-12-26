// tl2474 A5: the virtual Global GET /todos wiring. The landed Todos hook is a
// return-a-slice form with no request context and no sight of the gateway-held
// resume binding, so the nil-hook case forwards to the owning pooled serve
// (attachments 同款); a registered hook stays first (tl2220 untouched) and the
// unbound / out-of-pool cases keep explicit JSON 501s, never a silent 404.
// Red-first evidence: the forward test failed with "GET /p/global/todos ->
// 501 \"virtual project has no todos source\"" before the forward existed.
package servepool

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func todosForwardFixtureTL2474(t *testing.T) (*httptest.Server, *attachmentProbeTL2474, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))
	sessDir := projectSessionDirTL2474(t, root)
	sessPath := writeSessionFileTL2474(t, sessDir, "todo-sess.jsonl")
	ts := attachmentsVirtualGatewayTL2474(t, m, sessDir, sessPath)
	return ts, probe, sessPath
}

func TestGatewayVirtualTodosForwardToOwningProjectServe(t *testing.T) {
	ts, probe, sessPath := todosForwardFixtureTL2474(t)
	attachmentsResumeTL2474(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /p/global/todos -> %d %q, want 200 with the serve's real todos (pre-fix this was the nil-hook 501)", resp.StatusCode, body)
	}
	if !strings.Contains(body, "tl2474-serve-todo") {
		t.Fatalf("todos body = %q, want the owning serve's wire shape", body)
	}
	if method, path, _, token := probe.last(); method != http.MethodGet || path != "/todos" || token != "" {
		t.Fatalf("forwarded request = %s %s token=%q, want GET /todos with no gateway token", method, path, token)
	}
}

// TestGatewayVirtualTodosWithoutBoundSessionKeeps501Degrade pins the A5
// contract: the forward needs a pooled session to resolve, and without one
// the answer stays in the tl2220 explicit-JSON 501 family (actionable next
// step in the message), never a silent 404 or an empty 200.
func TestGatewayVirtualTodosWithoutBoundSessionKeeps501Degrade(t *testing.T) {
	ts, probe, _ := todosForwardFixtureTL2474(t)
	resp, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "resume") {
		t.Fatalf("GET /p/global/todos unbound -> %d %q, want 501 with the resume-first degrade message", resp.StatusCode, body)
	}
	if _, path, _, _ := probe.last(); path == "/todos" {
		t.Fatalf("unbound request must not reach a serve, probe saw %s", path)
	}
}

// TestGatewayVirtualTodosHookWinsWhenRegistered pins the precedence: a
// registered Todos hook answers inline exactly as the landed bf9a89c75a
// design — the forward must not shadow it even when a pooled session is
// bound and a backend stands ready.
func TestGatewayVirtualTodosHookWinsWhenRegistered(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	backend, probe := newAttachmentBackendTL2474(t)
	takeoverGateForceRunning(t, m, WorkspaceSlug(root), backendPort(t, backend))
	sessDir := projectSessionDirTL2474(t, root)
	sessPath := writeSessionFileTL2474(t, sessDir, "todo-sess.jsonl")

	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		Sessions: func() ([]SessionEntry, error) {
			return []SessionEntry{{Name: "todo-sess", Path: sessPath, MtimeMilli: 1}}, nil
		},
		AllowedDir: sessDir,
		Todos: func() ([]map[string]any, error) {
			return []map[string]any{{"content": "hook-todo", "status": "pending"}}, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()
	attachmentsResumeTL2474(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "hook-todo") {
		t.Fatalf("GET /p/global/todos with a registered hook -> %d %q, want 200 hook-todo (hook precedence)", resp.StatusCode, body)
	}
	if _, path, _, _ := probe.last(); path == "/todos" {
		t.Fatalf("hook path must not forward; probe saw %s", path)
	}
}

func TestGatewayVirtualTodosOutsidePooledSetIsDefinite501(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	m := attachmentsManagerTL2474(t, t.TempDir()) // registers one project; the session below lives elsewhere
	other := t.TempDir()
	sessPath := writeSessionFileTL2474(t, other, "orphan-todo.jsonl")
	ts := attachmentsVirtualGatewayTL2474(t, m, other, sessPath)
	attachmentsResumeTL2474(t, ts, sessPath)

	resp, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/todos", "")
	if resp.StatusCode != http.StatusNotImplemented || !strings.Contains(body, "pooled project") {
		t.Fatalf("GET /p/global/todos outside the pooled set -> %d %q, want 501 with the no-forward-target message", resp.StatusCode, body)
	}
}
