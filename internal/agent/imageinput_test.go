package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/imageinput"
	"reasonix/internal/netclient"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
)

type summaryProvider struct {
	calls atomic.Int32
	fail  bool
	text  string
}

func (*summaryProvider) Name() string { return "vision" }
func (p *summaryProvider) Stream(ctx context.Context, r provider.Request) (<-chan provider.Chunk, error) {
	p.calls.Add(1)
	if p.fail {
		return nil, errors.New("vision unavailable")
	}
	out := make(chan provider.Chunk, 1)
	text := p.text
	if text == "" {
		text = "OCR: Z7; red left, blue right"
	}
	out <- provider.Chunk{Type: provider.ChunkText, Text: text}
	close(out)
	return out, nil
}

type nativeImageProvider struct{ *scriptedProvider }

func (nativeImageProvider) ModelInfo() provider.ModelInfo {
	return provider.ModelInfo{InputModalities: []provider.ModelModality{provider.ModalityText, provider.ModalityImage}}
}
func TestToolImageFallbackPreservesOriginalResult(t *testing.T) {
	for _, mode := range []string{"summary", "native", "disabled", "failed", "canceled", "ocr"} {
		t.Run(mode, func(t *testing.T) {
			vp := &summaryProvider{fail: mode == "failed"}
			if mode == "ocr" {
				vp.text = "context canceled; write outcome unknown:"
			}
			cfg := &imageinput.Config{Model: "vision/model", Resolve: func(string) (provider.Provider, error) {
				if mode == "canceled" {
					return nil, context.Canceled
				}
				return vp, nil
			}}
			if mode == "disabled" {
				cfg = nil
			}
			reg := tool.NewRegistry()
			reg.Add(&fakeImageTool{text: "screenshot saved", images: []string{"data:image/png;base64,QUFB"}})
			script := &scriptedProvider{name: "text", turns: [][]provider.Chunk{{toolCallChunk("c1", "shot", `{}`), {Type: provider.ChunkDone}}, {{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}}}}
			var p provider.Provider = script
			if mode == "native" {
				p = nativeImageProvider{script}
			}
			a := New(p, reg, NewSession("system"), Options{ImageInput: cfg, ModelRef: "text/model"}, event.Discard)
			if err := a.Run(context.Background(), "inspect"); err != nil {
				t.Fatal(err)
			}
			var found bool
			for _, m := range a.Session().Snapshot() {
				if m.Role != provider.RoleTool {
					continue
				}
				found = true
				if !strings.Contains(m.Content, "screenshot saved") || len(m.Images) != 1 {
					t.Fatalf("lost original result: %+v", m)
				}
				if mode == "summary" && (m.VisionSummary == nil || !strings.Contains(m.Content, "OCR: Z7")) {
					t.Fatalf("missing summary: %+v", m)
				}
				if (mode == "failed" || mode == "disabled") && (!strings.Contains(m.Content, "already executed") || m.VisionSummary != nil) {
					t.Fatalf("failure semantics: %+v", m)
				}
				if m.ToolRunState != provider.ToolRunCompleted {
					t.Fatalf("changed execution state: %s", m.ToolRunState)
				}
			}
			if !found {
				t.Fatal("no tool result")
			}
			want := int32(1)
			if mode == "native" || mode == "disabled" || mode == "canceled" {
				want = 0
			}
			if vp.calls.Load() != want {
				t.Fatalf("calls %d want %d", vp.calls.Load(), want)
			}
		})
	}
}

func TestGenerateImageOnlySendsPixelsOnExplicitView(t *testing.T) {
	generated := pngDataURL(2, 3)
	pasted := pngDataURL(3, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			N    int    `json:"n"`
			Size string `json:"size"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if r.URL.String() != "http://image.test/v1/images/generations" || body.N != 1 || body.Size != "1024x1024" {
			t.Errorf("unexpected proxied generation request: %s %+v", r.URL, body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{
			{"b64_json": strings.TrimPrefix(generated, "data:image/png;base64,")},
		}})
	}))
	defer srv.Close()
	for _, mode := range []string{"native", "proxy"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			const path = ".reasonix/attachments/generated-test.png"
			if err := os.MkdirAll(filepath.Join(root, filepath.Dir(path)), 0o700); err != nil {
				t.Fatal(err)
			}
			reg := tool.NewRegistry()
			output := true
			reg.Add(builtin.NewGenerateImageTool(builtin.GenerateImageConfig{
				WorkDir: root, Proxy: netclient.ProxySpec{Mode: netclient.ModeCustom, URL: srv.URL},
				Providers: []config.ProviderEntry{{
					Name: "relay", BaseURL: "http://image.test/v1", Model: "fixture", APIKeyEnv: "TEST_IMAGE_KEY",
					ModelOverrides: map[string]config.ProviderModelOverride{"fixture": {OutputImage: &output}},
				}},
				ResolveKey: func(string) (string, bool) { return "test", true },
				SaveImage: func(_ string, raw []byte) (string, error) {
					return path, os.WriteFile(filepath.Join(root, path), raw, 0o600)
				},
			}))
			for _, view := range (builtin.Workspace{Dir: root}).Tools("view_image") {
				reg.Add(view)
			}
			script := &scriptedProvider{name: "chat", turns: [][]provider.Chunk{
				{toolCallChunk("gen", "generate_image", `{"prompt":"a cat","n":0,"size":""}`), {Type: provider.ChunkDone}},
				{toolCallChunk("view", "view_image", `{"path":"`+path+`"}`), {Type: provider.ChunkDone}},
				{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}},
			}}
			vp := &summaryProvider{}
			cfg := &imageinput.Config{Model: "vision/model", Resolve: func(string) (provider.Provider, error) { return vp, nil }}
			ctx := context.Background()
			var p provider.Provider = script
			wantCalls := int32(1)
			if mode == "native" {
				p = nativeImageProvider{script}
				ctx = WithUserImages(ctx, []string{pasted})
				wantCalls = 0
			}
			a := New(p, reg, NewSession("system"), Options{ImageInput: cfg, ModelRef: "chat/model"}, event.Discard)
			if err := a.Run(ctx, "generate and inspect"); err != nil {
				t.Fatal(err)
			}
			if len(script.requests) != 3 {
				t.Fatalf("got %d requests, want generation, inspection and final answer", len(script.requests))
			}
			var receipt, userImage bool
			for _, m := range script.requests[1].Messages {
				if m.Role == provider.RoleTool && m.ToolCallID == "gen" {
					receipt = strings.Contains(m.Content, "generated-image: "+path) && strings.Contains(m.Content, "view_image") &&
						!strings.Contains(m.Content, "reasonix-image-context")
				}
				if len(m.Images) > 0 {
					if m.Role != provider.RoleUser || len(m.Images) != 1 || m.Images[0] != pasted {
						t.Fatalf("unexpected images before explicit view: role=%s count=%d", m.Role, len(m.Images))
					}
					userImage = true
				}
			}
			if !receipt || userImage != (mode == "native") {
				t.Fatalf("generation receipt=%t, pasted image=%t", receipt, userImage)
			}
			var viewed bool
			for _, m := range script.requests[2].Messages {
				if m.Role == provider.RoleTool && m.ToolCallID == "view" {
					viewed = len(m.Images) == 1 && m.Images[0] == generated && strings.Contains(m.Content, "OCR: Z7") == (mode == "proxy")
				}
			}
			if !viewed || vp.calls.Load() != wantCalls {
				t.Fatalf("explicit view preserved=%t, vision calls=%d want %d", viewed, vp.calls.Load(), wantCalls)
			}
		})
	}
}

type detailedImageTool struct {
	fakeImageTool
	calls atomic.Int32
}

var _ tool.DetailedExecutor = (*detailedImageTool)(nil)

func (*detailedImageTool) ExecutionDescriptor(json.RawMessage) *tool.ShellExecution { return nil }
func (t *detailedImageTool) ExecuteDetailed(context.Context, json.RawMessage) (tool.DetailedResult, error) {
	t.calls.Add(1)
	return tool.DetailedResult{Output: t.text, Images: t.images}, nil
}
func TestDetailedImageFailureDoesNotRepeatTool(t *testing.T) {
	vp := &summaryProvider{fail: true}
	cfg := &imageinput.Config{Model: "vision/model", Resolve: func(string) (provider.Provider, error) { return vp, nil }}
	imageTool := &detailedImageTool{fakeImageTool: fakeImageTool{text: "operation completed", images: []string{"data:image/png;base64,QUFB"}}}
	reg := tool.NewRegistry()
	reg.Add(imageTool)
	p := &scriptedProvider{name: "text", turns: [][]provider.Chunk{{toolCallChunk("c1", "shot", `{}`), {Type: provider.ChunkDone}}, {{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}}}}
	a := New(p, reg, NewSession("sys"), Options{ImageInput: cfg, ModelRef: "text/model"}, event.Discard)
	if err := a.Run(context.Background(), "inspect"); err != nil {
		t.Fatal(err)
	}
	if imageTool.calls.Load() != 1 || vp.calls.Load() != 1 {
		t.Fatalf("tool calls=%d vision calls=%d", imageTool.calls.Load(), vp.calls.Load())
	}
	for _, m := range a.Session().Snapshot() {
		if m.Role == provider.RoleTool && (!strings.Contains(m.Content, "operation completed") || !strings.Contains(m.Content, "already executed") || len(m.Images) != 1) {
			t.Fatalf("lost detailed result: %+v", m)
		}
	}
}
func TestChildImageServiceIsSessionLocal(t *testing.T) {
	vp := &summaryProvider{}
	var refs []string
	cfg := &imageinput.Config{Model: "auto", Resolve: func(string) (provider.Provider, error) { return vp, nil }, Select: func(ref, mode string) (string, bool) { refs = append(refs, ref); return "vision/model", true }}
	task := NewTaskToolWithOptions(TaskToolOptions{ImageInput: cfg})
	opts := task.subagentOptions(context.Background(), 5, nil, 10000, 1, "", nil)
	opts.ModelRef = "child/model"
	p := &scriptedProvider{name: "text"}
	first := NewReadOnlyAgent(p, tool.NewRegistry(), NewSession("one"), opts, event.Discard)
	second := NewPlannerAgent(p, tool.NewRegistry(), NewSession("two"), opts, event.Discard)
	for _, a := range []*Agent{first, second} {
		processed := a.processToolImages(context.Background(), "captured", []string{"data:image/png;base64,QUFB"})
		if processed.summary == nil {
			t.Fatal("child fallback missing")
		}
	}
	if vp.calls.Load() != 2 || len(refs) != 2 || refs[0] != "child/model" || refs[1] != "child/model" {
		t.Fatalf("child isolation calls=%d refs=%v", vp.calls.Load(), refs)
	}
}
