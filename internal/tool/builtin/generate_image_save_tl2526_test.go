package builtin_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
)

// tl2526 acceptance: pass a valid PNG whose raw bytes exceed 1 MiB through
// the real GenerateImage HTTP/base64 path and production attachment saver;
// verify the saved bytes, decoded image, card path, and text-only receipt. An
// over-cap provider body must fail before the saver creates any attachment.
func TestGenerateImageLargePNGIsSavedThroughProductionAttachmentPath(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 800, 800))
	state := uint32(0x12345678)
	for y := 0; y < 800; y++ {
		for x := 0; x < 800; x++ {
			state ^= state << 13
			state ^= state >> 17
			state ^= state << 5
			img.SetNRGBA(x, y, color.NRGBA{R: byte(state), G: byte(state >> 8), B: byte(state >> 16), A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	raw := encoded.Bytes()
	if len(raw) <= 1<<20 || len(raw) >= 3<<20 {
		t.Fatalf("fixture PNG size = %d bytes, want 1-3 MiB", len(raw))
	}
	largeB64 := base64.StdEncoding.EncodeToString(raw)
	root := t.TempDir()
	cfg := builtin.GenerateImageConfigForSaveTest(func(mime string, data []byte) (string, error) {
		return control.SaveGeneratedImageBytesInRoot(root, mime, data)
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images/generations" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": largeB64}}})
	}))
	defer srv.Close()
	cfg.Providers = []config.ProviderEntry{{Name: "offline-image", BaseURL: srv.URL + "/v1", Model: "gpt-image-2", APIKeyEnv: "OFFLINE_IMAGE_KEY", ModelOverrides: builtin.ImageOutputForSaveTest("gpt-image-2")}}
	gi := builtin.NewGenerateImageTool(cfg).(tool.ImageTool)
	text, images, err := gi.ExecuteWithImages(context.Background(), json.RawMessage(`{"prompt":"offline fixture"}`))
	if err != nil {
		t.Fatalf("ExecuteWithImages: %v", err)
	}
	_, refLine, found := strings.Cut(text, "generated-image: ")
	ref, _, _ := strings.Cut(refLine, "\n")
	ref = strings.TrimSpace(ref)
	if !found || !strings.HasPrefix(ref, ".reasonix/attachments/generated-") {
		t.Fatalf("missing generated attachment ref in result: %q", text)
	}
	if len(images) != 0 || strings.Contains(text, "base64") || !strings.Contains(text, "view_image") {
		t.Fatalf("expected a text-only receipt, got %d images and %d text bytes", len(images), len(text))
	}
	attachment, err := control.OpenAttachmentInRoot(root, ref)
	if err != nil {
		t.Fatalf("open generated image for the tool card: %v", err)
	}
	defer attachment.Close()
	if attachment.Mime != "image/png" {
		t.Fatalf("served MIME = %q, want image/png", attachment.Mime)
	}
	saved, err := io.ReadAll(attachment.File)
	if err != nil {
		t.Fatalf("read saved attachment %q: %v", ref, err)
	}
	if !bytes.Equal(saved, raw) {
		t.Fatalf("saved bytes differ: got %d, want %d", len(saved), len(raw))
	}
	decoded, err := png.Decode(bytes.NewReader(saved))
	if err != nil {
		t.Fatalf("decode saved PNG: %v", err)
	}
	if decoded.Bounds() != img.Bounds() {
		t.Errorf("decoded bounds = %v, want %v", decoded.Bounds(), img.Bounds())
	}
}

func TestGenerateImageOverCapBodyCreatesNoAttachment(t *testing.T) {
	root := t.TempDir()
	cfg := builtin.GenerateImageConfigForSaveTest(func(mime string, data []byte) (string, error) {
		return control.SaveGeneratedImageBytesInRoot(root, mime, data)
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, strings.Repeat("x", int(builtin.ImageResponseCapForSaveTest)))
	}))
	defer srv.Close()
	cfg.Providers = []config.ProviderEntry{{Name: "offline-image", BaseURL: srv.URL + "/v1", Model: "gpt-image-2", APIKeyEnv: "OFFLINE_IMAGE_KEY", ModelOverrides: builtin.ImageOutputForSaveTest("gpt-image-2")}}
	gi := builtin.NewGenerateImageTool(cfg).(tool.ImageTool)
	_, _, err := gi.ExecuteWithImages(context.Background(), json.RawMessage(`{"prompt":"offline fixture"}`))
	if err == nil || !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("over-cap response error = %v, want named exceeded error", err)
	}
	attachments := filepath.Join(root, ".reasonix", "attachments")
	entries, readErr := os.ReadDir(attachments)
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatalf("read attachment directory: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("over-cap response created %d attachments", len(entries))
	}
}
