package main

import (
	"bytes"
	"encoding/json"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/servepool"
)

func TestVirtualGateAndStoppedProjectCallbackAttachmentContractTL2544(t *testing.T) {
	app, heldPath, _ := newVirtualSessionGateFixtureTL2531(t)
	for _, tab := range app.tabs {
		if tab != nil && tab.Ctrl != nil {
			ctrl := tab.Ctrl
			t.Cleanup(ctrl.Close)
		}
	}
	root := globalWorkspaceRoot()
	attDir := filepath.Join(root, ".reasonix", "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		mime string
		data []byte
	}{
		{"报告 终稿;A.pdf", "application/pdf", []byte("pdf payload")},
		{"pixel.png", "image/png", []byte("image payload")},
		{"voice.mp3", "audio/mpeg", []byte("audio payload")},
		{"clip.mp4", "video/mp4", []byte("video payload")},
		{"archive.zip", "application/zip", []byte("archive payload")},
		{"opaque.bin", "application/octet-stream", []byte("binary payload")},
	}
	for _, tc := range cases {
		if err := os.WriteFile(filepath.Join(attDir, tc.name), tc.data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rel := ".reasonix/attachments/" + tc.name
			handled, status, contentType, body, headers := app.servePoolVirtualSessionGate(servepool.VirtualSessionGateRequest{
				SessionPath: heldPath,
				Op:          "attachment",
				Query:       url.Values{"path": []string{rel}},
			})
			if !handled || status != http.StatusOK || contentType != tc.mime || !bytes.Equal(body, tc.data) {
				t.Fatalf("virtual read = %v %d %q %q, want handled 200 %s with original bytes", handled, status, contentType, body, tc.mime)
			}
			if headers.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("virtual nosniff = %q, want nosniff", headers.Get("X-Content-Type-Options"))
			}
			disposition, params, err := mime.ParseMediaType(headers.Get("Content-Disposition"))
			if err != nil || disposition != "attachment" || params["filename"] != tc.name {
				t.Fatalf("virtual disposition = %q (parse error %v), want safe attachment filename %q", headers.Get("Content-Disposition"), err, tc.name)
			}

			callback := servePoolAttachmentForRoot(root, rel)
			if callback.Status != http.StatusOK || callback.ContentType != tc.mime || !bytes.Equal(callback.Body, tc.data) {
				t.Fatalf("stopped-project callback = %d %q %q, want 200 %s with original bytes", callback.Status, callback.ContentType, callback.Body, tc.mime)
			}
			disposition, params, err = mime.ParseMediaType(callback.Disposition)
			if err != nil || disposition != "attachment" || params["filename"] != tc.name {
				t.Fatalf("callback disposition = %q (parse error %v), want safe attachment filename %q", callback.Disposition, err, tc.name)
			}
		})
	}

	largePath := filepath.Join(attDir, "large.bin")
	if err := os.WriteFile(largePath, []byte{0}, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(largePath, provider.MaxImageAttachmentBytes+1); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attDir, "active.html"), []byte("must not be returned"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(attDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		filepath.Join(root, "secret.txt"):          "traversal target must not be returned",
		filepath.Join(attDir, "unknown.unlisted"):  "unlisted content must not be returned",
		filepath.Join(attDir, "sub", "nested.png"): "nested content must not be returned",
	} {
		if err := os.WriteFile(name, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(attDir, "missing.pdf")); !os.IsNotExist(err) {
		t.Fatalf("missing-file fixture unexpectedly exists or cannot be checked: %v", err)
	}
	badPaths := []string{
		".reasonix/attachments/../../secret.txt",
		".reasonix/attachments/active.html",
		".reasonix/attachments/unknown.unlisted",
		".reasonix/attachments/sub/nested.png",
		".reasonix/attachments/missing.pdf",
		".reasonix/attachments/large.bin",
	}
	for _, rel := range badPaths {
		t.Run("rejected_"+filepath.Base(rel), func(t *testing.T) {
			handled, status, contentType, body, _ := app.servePoolVirtualSessionGate(servepool.VirtualSessionGateRequest{
				SessionPath: heldPath,
				Op:          "attachment",
				Query:       url.Values{"path": []string{rel}},
			})
			wantStatus, wantCode := http.StatusNotFound, "attachment_not_found"
			if filepath.Base(rel) == "large.bin" {
				wantStatus, wantCode = http.StatusRequestEntityTooLarge, "attachment_too_large"
			}
			var payload map[string]string
			if err := json.Unmarshal(body, &payload); err != nil {
				t.Fatalf("virtual error body is not JSON: %q: %v", body, err)
			}
			if !handled || status != wantStatus || contentType != "application/json" || payload["code"] != wantCode || payload["error"] == "" {
				t.Fatalf("virtual rejection = %v %d %q %+v, want JSON %d with %s and error", handled, status, contentType, payload, wantStatus, wantCode)
			}
			if bytes.Contains(body, []byte("must not be returned")) {
				t.Fatalf("virtual error returned file content: %q", body)
			}

			callback := servePoolAttachmentForRoot(root, rel)
			if callback.Status != wantStatus || callback.Code != wantCode || callback.Error == "" || len(callback.Body) != 0 {
				t.Fatalf("stopped-project callback rejection = %+v, want %d %s with no body", callback, wantStatus, wantCode)
			}
		})
	}
}
