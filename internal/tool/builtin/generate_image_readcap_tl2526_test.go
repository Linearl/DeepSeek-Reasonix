package builtin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/tool"
)

// tl2526 r3: postJSON read b64 bodies through io.LimitReader(1<<20);
// gpt-image-2 answers ~2-3MB, so the cut body failed as "unreadable image
// response". These pin the raised ceiling and the named over-cap error.

// generateImageLargeB64 returns a valid base64 string whose decoded PNG is
// larger than the old 1MiB ceiling but under the current cap — the shape
// gpt-image-2 actually returns.
func generateImageLargeB64(t *testing.T) string {
	t.Helper()
	// Decode the tiny fixture to get a valid PNG header, then pad with zeros
	// to a size the old cap could not carry. image dims are irrelevant here:
	// the saver in these tests accepts any bytes.
	raw, err := base64.StdEncoding.DecodeString(generateImageTinyPNG)
	if err != nil {
		t.Fatalf("fixture b64: %v", err)
	}
	padded := make([]byte, 0, 2<<20)
	padded = append(padded, raw...)
	for len(padded) < 2<<20 {
		padded = append(padded, 0)
	}
	return base64.StdEncoding.EncodeToString(padded)
}

// TestGenerateImageLargeB64ResponseSurvivesRead is the fix's red line: with
// the old 1<<20 ceiling this fails exactly as the installed build did
// ("unreadable image response"). Keep it next to the cap constant.
func TestGenerateImageLargeB64ResponseSurvivesRead(t *testing.T) {
	large := generateImageLargeB64(t)
	cfg := generateImageTestConfig(func(string, []byte) (string, error) {
		return ".reasonix/attachments/generated-large.png", nil
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images/generations" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"b64_json": large}}})
	}))
	defer srv.Close()
	cfg.Providers = []config.ProviderEntry{{Name: "openai-image", BaseURL: srv.URL + "/v1", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY", ModelOverrides: imageOutOverride("gpt-image-2")}}
	gi := NewGenerateImageTool(cfg).(tool.ImageTool)
	text, _, err := gi.ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err != nil {
		t.Fatalf("ExecuteWithImages (large b64 must survive the read ceiling): %v", err)
	}
	if !strings.Contains(text, "generated-image: ") {
		t.Errorf("text lists no generated-image line: %q", text)
	}
}

// TestGenerateImageOverCapB64IsNamedError pins the +1 contract: a body at or
// past the cap is reported by name, never parsed as a truncated prefix (which
// would surface as the misleading "unreadable image response").
func TestGenerateImageOverCapB64IsNamedError(t *testing.T) {
	cfg := generateImageTestConfig(func(string, []byte) (string, error) {
		return ".reasonix/attachments/generated-over.png", nil
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// imageGenB64ResponseCap bytes of non-JSON: long enough to hit the cap.
		_, _ = io.WriteString(w, strings.Repeat("x", int(imageGenB64ResponseCap)))
	}))
	defer srv.Close()
	cfg.Providers = []config.ProviderEntry{{Name: "openai-image", BaseURL: srv.URL + "/v1", Model: "gpt-image-2", APIKeyEnv: "OPENAI_IMAGE_KEY", ModelOverrides: imageOutOverride("gpt-image-2")}}
	gi := NewGenerateImageTool(cfg).(tool.ImageTool)
	_, _, err := gi.ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"prompt": "a cat"}))
	if err == nil {
		t.Fatal("over-cap body must be an error, got nil")
	}
	if !strings.Contains(err.Error(), "exceeded") || strings.Contains(err.Error(), "unreadable image response") {
		t.Errorf("over-cap must be the named 'exceeded' error, not the unreadable-prefix one: %v", err)
	}
}

// TestGenerateImageDownloadOverCapIsNamedError covers the download shape:
// the raw image read shares the ceiling family and must also refuse by name.
func TestGenerateImageDownloadOverCapIsNamedError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, strings.Repeat("y", int(imageGenDownloadCap)))
	}))
	defer srv.Close()
	_, _, err := downloadBytes(context.Background(), srv.Client(), srv.URL+"/generated.png")
	if err == nil {
		t.Fatal("over-cap download must be an error, got nil")
	}
	if !strings.Contains(err.Error(), "exceeded") {
		t.Errorf("over-cap download must be the named 'exceeded' error: %v", err)
	}
}
