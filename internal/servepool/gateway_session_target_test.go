package servepool

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectAndVirtualSessionTargetForwarding(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	root := t.TempDir()
	m := attachmentsManagerTL2474(t, root)
	id := WorkspaceSlug(root)
	dir := projectSessionDirTL2474(t, root)
	a := writeSessionFileTL2474(t, dir, "a &甲.jsonl")
	b := writeSessionFileTL2474(t, dir, "b.jsonl")
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		target := query.Get("session")
		if target == "" || target != r.Header.Get("X-Reasonix-Expected-Session-Path") {
			t.Errorf("unfenced forward: %s target=%q", r.URL.Path, target)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.URL.Path == "/attachment" && query.Get("path") != ".reasonix/attachments/a.png" {
			t.Error("forward dropped the attachment path")
		}
		_, _ = w.Write([]byte(target))
	}))
	defer backend.Close()
	takeoverGateForceRunning(t, m, id, backendPort(t, backend))
	g := NewGateway(m, "s")
	g.SetVirtualSource("global", VirtualSource{
		AllowedDir: dir,
		Todos: func() ([]map[string]any, error) {
			t.Error("an unscoped todos hook cannot answer an explicit session")
			return nil, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	for _, scope := range []string{"global", id} {
		base := ts.URL + "/p/" + scope + "/"
		for _, tc := range []struct{ method, tail, selector, want string }{
			{"GET", "todos?", a, a},
			{"POST", "submit?", "b", b},
			{"POST", "tool-approval-mode?", a, a},
			{"POST", "composer-profile?", b, b},
			{"POST", "model?", "a &甲", a},
			{"POST", "attachments?", b, b},
			{"GET", "attachment?path=.reasonix/attachments/a.png&", a, a},
		} {
			addr := base + tc.tail + "session=" + url.QueryEscape(tc.selector)
			resp, body := attachmentsDoTL2474(t, tc.method, addr, "{}")
			if resp.StatusCode != http.StatusOK || body != tc.want {
				t.Fatalf("%s %s = %d %q, want %q", scope, tc.tail, resp.StatusCode, body, tc.want)
			}
		}
	}
}

func TestVirtualStatusAndContextDoNotReadOrChangeBinding(t *testing.T) {
	m := attachmentsManagerTL2474(t, t.TempDir())
	dir := t.TempDir()
	path := writeSessionFileTL2474(t, dir, "selected.jsonl")
	previous := writeSessionFileTL2474(t, dir, "previous.jsonl")
	g := NewGateway(m, "s")
	g.virtualCur["global"] = previous
	g.SetVirtualSource("global", VirtualSource{
		AllowedDir: dir,
		Status: func() (map[string]any, error) {
			return map[string]any{"sessionPath": previous, "toolApprovalMode": "auto"}, nil
		},
		Context: func() (map[string]int, error) {
			return map[string]int{"used": 18, "window": 99}, nil
		},
	})
	ts := httptest.NewServer(g)
	defer ts.Close()
	for _, route := range []string{"status", "context"} {
		resp, body := attachmentsDoTL2474(t, http.MethodGet, ts.URL+"/p/global/"+route+"?session=selected", "")
		var view map[string]any
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &view) != nil {
			t.Fatalf("%s = %d %q", route, resp.StatusCode, body)
		}
		if route == "status" && (view["sessionPath"] != path || view["toolApprovalMode"] != nil || view["running"] != nil) {
			t.Fatalf("unexpected virtual runtime claims: %s", body)
		}
		if route == "context" && (view["window"] != float64(0) || view["used"] != float64(0)) {
			t.Fatalf("leaked foreground context: %s", body)
		}
	}
	g.virtualMu.Lock()
	bound := g.virtualCur["global"]
	g.virtualMu.Unlock()
	if bound != previous {
		t.Fatalf("explicit read changed the binding to %q", bound)
	}
}

func TestExplicitSessionRejectsAmbiguityAndCrossProjectAttachment(t *testing.T) {
	ts, _, _, _ := newHistoryTargetGatewayTL2514(t)
	for _, route := range []string{"todos", "context", "status", "attachment"} {
		code, body := doGatewayHistoryTL2514(t, ts, "GET", "/p/global/"+route+"?session=a-dup", "")
		if code != http.StatusConflict || !strings.Contains(body, "ambiguous_session") {
			t.Fatalf("%s ambiguous selection = %d %q", route, code, body)
		}
	}

	t.Setenv("REASONIX_HOME", t.TempDir())
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)
	g := NewGateway(m, "s")
	g.SetProjectAttachment(func(string, string) ProjectAttachmentResponse {
		return ProjectAttachmentResponse{Status: http.StatusOK, Name: "x.png", Body: []byte("image")}
	})
	project := httptest.NewServer(g)
	defer project.Close()
	base := project.URL + "/p/" + id + "/attachment?path=x.png&session="
	wrong := filepath.Join(t.TempDir(), "same.jsonl")
	right := writeSessionFileTL2474(t, projectSessionDirTL2474(t, root), "same.jsonl")
	resp, _ := attachmentsDoTL2474(t, "GET", base+url.QueryEscape(wrong), "")
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("cross-project read = %d", resp.StatusCode)
	}
	resp, body := attachmentsDoTL2474(t, "GET", base+url.QueryEscape(right), "")
	if resp.StatusCode != http.StatusOK || body != "image" || m.Port(id) != 0 {
		t.Fatalf("stopped project read = %d %q port=%d", resp.StatusCode, body, m.Port(id))
	}
}
