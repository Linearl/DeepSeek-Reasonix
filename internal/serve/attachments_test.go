package serve

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/provider"
	"reasonix/internal/stats"
)

// minimalPNG returns a valid 1x1 white PNG.
func minimalPNG() []byte {
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.White)
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestUploadAttachmentJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	// serve.New opens the process-local usage catalog under the redirected
	// REASONIX_HOME; on Windows its SQLite handle keeps the TempDir cache
	// file locked past the test, reding t.TempDir's RemoveAll cleanup
	// (2026-09-22 登记，任务496片5清零). Registered after t.TempDir so LIFO
	// runs it before that cleanup.
	t.Cleanup(func() { _ = stats.CloseUsageCatalogs(context.Background()) })

	projRoot := filepath.Join(home, "project")
	if err := os.MkdirAll(projRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc, WorkspaceRoot: projRoot})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	defer srv.Close()

	pngData := minimalPNG()
	b64 := base64.StdEncoding.EncodeToString(pngData)
	body, _ := json.Marshal(map[string]string{
		"data": b64,
		"mime": "image/png",
	})

	resp, err := http.Post(srv.URL+"/attachments", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

	var result map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	ref := result["ref"]
	if ref == "" {
		t.Fatal("ref is empty")
	}
	if !strings.Contains(ref, ".reasonix/attachments/") {
		t.Fatalf("ref %q does not contain .reasonix/attachments/", ref)
	}
	if !strings.HasSuffix(ref, ".png") {
		t.Fatalf("ref %q does not end with .png", ref)
	}
	// Verify the file was actually written (relative to project root).
	if _, err := os.Stat(filepath.Join(projRoot, ref)); err != nil {
		t.Fatalf("file not written: %v", err)
	}
}

func TestUploadAttachmentNoData(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Cleanup(func() { _ = stats.CloseUsageCatalogs(context.Background()) })

	projRoot := filepath.Join(home, "project")
	os.MkdirAll(projRoot, 0o755)

	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc, WorkspaceRoot: projRoot})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	defer srv.Close()

	body, _ := json.Marshal(map[string]string{"mime": "image/png"})
	resp, err := http.Post(srv.URL+"/attachments", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 400 {
		t.Fatalf("status = %d, want 400", resp.StatusCode)
	}
}

// GET /attachment must serve back exactly the bytes POST /attachments stored —
// the upload->display loop the web composer relies on (tl1813).
func TestGetAttachmentRoundTrip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Cleanup(func() { _ = stats.CloseUsageCatalogs(context.Background()) })

	projRoot := filepath.Join(home, "project")
	if err := os.MkdirAll(projRoot, 0o755); err != nil {
		t.Fatal(err)
	}

	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc, WorkspaceRoot: projRoot})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	defer srv.Close()

	body, _ := json.Marshal(map[string]string{
		"data": base64.StdEncoding.EncodeToString(minimalPNG()),
		"mime": "image/png",
	})
	up, err := http.Post(srv.URL+"/attachments", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer up.Body.Close()
	if up.StatusCode != 200 {
		t.Fatalf("upload status = %d, want 200", up.StatusCode)
	}
	var result map[string]string
	if err := json.NewDecoder(up.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	ref := result["ref"]
	if ref == "" {
		t.Fatal("upload returned empty ref")
	}

	get, err := http.Get(srv.URL + "/attachment?path=" + url.QueryEscape(ref))
	if err != nil {
		t.Fatal(err)
	}
	defer get.Body.Close()
	if get.StatusCode != 200 {
		t.Fatalf("get status = %d, want 200", get.StatusCode)
	}
	if ct := get.Header.Get("Content-Type"); ct != "image/png" {
		t.Fatalf("content type = %q, want image/png", ct)
	}
	if !strings.HasPrefix(get.Header.Get("Content-Disposition"), "attachment") || get.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("unsafe attachment response headers: disposition=%q nosniff=%q", get.Header.Get("Content-Disposition"), get.Header.Get("X-Content-Type-Options"))
	}
	served, err := io.ReadAll(get.Body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(served, minimalPNG()) {
		t.Fatalf("served bytes differ from uploaded png (got %d bytes)", len(served))
	}
}

func TestGetAttachmentRejectsEscapes(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Cleanup(func() { _ = stats.CloseUsageCatalogs(context.Background()) })

	projRoot := filepath.Join(home, "project")
	if err := os.MkdirAll(projRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	// a secret outside the attachments dir must not be reachable
	if err := os.WriteFile(filepath.Join(projRoot, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(projRoot, ".reasonix", "attachments"), 0o755); err != nil {
		t.Fatal(err)
	}
	attDir := filepath.Join(projRoot, ".reasonix", "attachments")
	if err := os.MkdirAll(filepath.Join(attDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"x.html":                      "active content must not be returned",
		"x.unlisted":                  "unlisted content must not be returned",
		filepath.Join("sub", "x.png"): "nested content must not be returned",
	} {
		if err := os.WriteFile(filepath.Join(attDir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(attDir, "clipboard-absent.png")); !os.IsNotExist(err) {
		t.Fatalf("missing-file fixture unexpectedly exists or cannot be checked: %v", err)
	}

	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc, WorkspaceRoot: projRoot})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	defer srv.Close()

	cases := []struct {
		name string
		path string
	}{
		{"traversal", ".reasonix/attachments/../../secret.txt"},
		{"backslash traversal", `.reasonix/attachments\..\..\secret.txt`},
		{"absolute", filepath.Join(projRoot, "secret.txt")},
		{"outside root", "secret.txt"},
		{"nested", ".reasonix/attachments/sub/x.png"},
		{"active content", ".reasonix/attachments/x.html"},
		{"unlisted extension", ".reasonix/attachments/x.unlisted"},
		{"missing file", ".reasonix/attachments/clipboard-absent.png"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Get(srv.URL + "/attachment?path=" + url.QueryEscape(tc.path))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusNotFound {
				t.Fatalf("path %q returned %d, want 404", tc.path, resp.StatusCode)
			}
			var payload map[string]string
			if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
				t.Fatalf("error response is not JSON: %v", err)
			}
			if payload["code"] != "attachment_not_found" {
				t.Fatalf("error code = %q, want attachment_not_found", payload["code"])
			}
			if payload["error"] == "" {
				t.Fatal("error response has no error field")
			}
		})
	}
}

func TestGetAttachmentServesDocumentsAndCodesOversize(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Cleanup(func() { _ = stats.CloseUsageCatalogs(context.Background()) })
	projRoot := filepath.Join(home, "project")
	attDir := filepath.Join(projRoot, ".reasonix", "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "notes.txt"), []byte("plain text"), 0o600); err != nil {
		t.Fatal(err)
	}
	largePath := filepath.Join(attDir, "large.bin")
	if err := os.WriteFile(largePath, []byte{0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(largePath, provider.MaxImageAttachmentBytes+1); err != nil {
		t.Fatal(err)
	}
	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc, WorkspaceRoot: projRoot})
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	defer srv.Close()

	get, err := http.Get(srv.URL + "/attachment?path=" + url.QueryEscape(".reasonix/attachments/notes.txt"))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(get.Body)
	get.Body.Close()
	if get.StatusCode != http.StatusOK || string(body) != "plain text" || get.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("text attachment = %d %q type=%q", get.StatusCode, body, get.Header.Get("Content-Type"))
	}

	large, err := http.Get(srv.URL + "/attachment?path=" + url.QueryEscape(".reasonix/attachments/large.bin"))
	if err != nil {
		t.Fatal(err)
	}
	defer large.Body.Close()
	var payload map[string]string
	if err := json.NewDecoder(large.Body).Decode(&payload); err != nil {
		t.Fatalf("oversize response is not JSON: %v", err)
	}
	if large.StatusCode != http.StatusRequestEntityTooLarge || payload["code"] != "attachment_too_large" || payload["error"] == "" {
		t.Fatalf("oversize response = %d %+v, want coded 413", large.StatusCode, payload)
	}
}

func TestGetAttachmentRepresentativeTypesKeepDownloadContract(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Cleanup(func() { _ = stats.CloseUsageCatalogs(context.Background()) })
	root := t.TempDir()
	attDir := filepath.Join(root, ".reasonix", "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		mime string
		data string
	}{
		{"报告 终稿;A.pdf", "application/pdf", "pdf payload"},
		{"pixel.png", "image/png", "image payload"},
		{"voice.mp3", "audio/mpeg", "audio payload"},
		{"clip.mp4", "video/mp4", "video payload"},
		{"archive.zip", "application/zip", "archive payload"},
		{"opaque.bin", "application/octet-stream", "binary payload"},
	}
	for _, tc := range cases {
		if err := os.WriteFile(filepath.Join(attDir, tc.name), []byte(tc.data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	bc := NewBroadcaster()
	ctrl := control.New(control.Options{Sink: bc, WorkspaceRoot: root})
	t.Cleanup(ctrl.Close)
	srv := httptest.NewServer(New(ctrl, bc, config.ServeConfig{}).Handler())
	t.Cleanup(srv.Close)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Get(srv.URL + "/attachment?path=" + url.QueryEscape(".reasonix/attachments/"+tc.name))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != http.StatusOK || string(body) != tc.data {
				t.Fatalf("response = %d %q, want 200 with original bytes", resp.StatusCode, body)
			}
			if got := resp.Header.Get("Content-Type"); got != tc.mime {
				t.Fatalf("Content-Type = %q, want %q", got, tc.mime)
			}
			if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
			}
			disposition, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
			if err != nil || disposition != "attachment" || params["filename"] != tc.name {
				t.Fatalf("Content-Disposition = %q (parse error %v), want safe attachment filename %q", resp.Header.Get("Content-Disposition"), err, tc.name)
			}
		})
	}
}
