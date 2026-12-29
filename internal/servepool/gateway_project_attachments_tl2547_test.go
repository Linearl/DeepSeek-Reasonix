package servepool

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func projectAttachmentRequest(t *testing.T, ts *httptest.Server, id, path string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/p/"+id+"/attachment?path="+url.QueryEscape(path), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer s")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestStoppedProjectAttachmentReadsWithoutSpawn(t *testing.T) {
	root := t.TempDir()
	attDir := filepath.Join(root, ".reasonix", "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "readme.md"), []byte("project attachment"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)
	g := NewGateway(m, "s")
	g.SetProjectAttachment(func(workspaceRoot, relPath string) ProjectAttachmentResponse {
		if workspaceRoot != root || relPath != ".reasonix/attachments/readme.md" {
			return ProjectAttachmentResponse{Status: http.StatusNotFound, Code: "attachment_not_found", Error: "unexpected path"}
		}
		data, err := os.ReadFile(filepath.Join(workspaceRoot, filepath.FromSlash(relPath)))
		if err != nil {
			return ProjectAttachmentResponse{Status: http.StatusNotFound, Code: "attachment_not_found", Error: err.Error()}
		}
		info, err := os.Stat(filepath.Join(workspaceRoot, filepath.FromSlash(relPath)))
		if err != nil {
			return ProjectAttachmentResponse{Status: http.StatusNotFound, Code: "attachment_not_found", Error: err.Error()}
		}
		return ProjectAttachmentResponse{Status: http.StatusOK, ContentType: "text/markdown; charset=utf-8", Disposition: "attachment; filename=readme.md", Name: "readme.md", ModTime: info.ModTime(), Body: data}
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	resp := projectAttachmentRequest(t, ts, id, ".reasonix/attachments/readme.md")
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "project attachment" {
		t.Fatalf("stopped project attachment = %d %q, want 200 with file bytes", resp.StatusCode, body)
	}
	if got := resp.Header.Get("Content-Type"); got != "text/markdown; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want markdown", got)
	}
	if got := resp.Header.Get("Content-Disposition"); !strings.HasPrefix(got, "attachment") {
		t.Fatalf("Content-Disposition = %q, want attachment", got)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
	}
	if got := m.Port(id); got != 0 {
		t.Fatalf("attachment read spawned project serve on port %d", got)
	}
}

func TestStoppedProjectAttachmentRejectsDangerousType(t *testing.T) {
	root := t.TempDir()
	attDir := filepath.Join(root, ".reasonix", "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "active.html"), []byte("<script>bad()</script>"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)
	g := NewGateway(m, "s")
	g.SetProjectAttachment(func(workspaceRoot, relPath string) ProjectAttachmentResponse {
		return ProjectAttachmentResponse{Status: http.StatusNotFound, Code: "attachment_not_found", Error: "active content denied"}
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	resp := projectAttachmentRequest(t, ts, id, ".reasonix/attachments/active.html")
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]string
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("error body is not JSON: %q: %v", body, err)
	}
	if resp.StatusCode != http.StatusNotFound || payload["code"] != "attachment_not_found" {
		t.Fatalf("dangerous attachment response = %d %+v, want coded 404", resp.StatusCode, payload)
	}
	if got := m.Port(id); got != 0 {
		t.Fatalf("rejected attachment read spawned project serve on port %d", got)
	}
}

func TestRunningProjectAttachmentStillForwards(t *testing.T) {
	root := t.TempDir()
	m := newTestManager(t, root)
	id := WorkspaceSlug(root)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/attachment" {
			t.Errorf("forwarded request = %s %s, want GET /attachment", r.Method, r.URL.Path)
		}
		_, _ = io.WriteString(w, "running serve owns this read")
	}))
	defer backend.Close()
	port := backend.Listener.Addr().(*net.TCPAddr).Port
	forceProjectState(t, m, id, "running", port)
	g := NewGateway(m, "s")
	g.SetProjectAttachment(func(string, string) ProjectAttachmentResponse {
		t.Error("running project attachment must not call stopped-project reader")
		return ProjectAttachmentResponse{Status: http.StatusInternalServerError}
	})
	ts := httptest.NewServer(g)
	defer ts.Close()

	resp := projectAttachmentRequest(t, ts, id, ".reasonix/attachments/readme.md")
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || string(body) != "running serve owns this read" {
		t.Fatalf("running project attachment = %d %q, want forwarded serve response", resp.StatusCode, body)
	}
}
