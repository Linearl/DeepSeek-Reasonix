package agent

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
)

func viewImageProxyRegistry(t *testing.T, dir string) *tool.Registry {
	t.Helper()
	targets := tool.NewRegistry()
	for _, target := range (builtin.Workspace{Dir: dir}).Tools("view_image") {
		targets.Add(target)
	}
	reg := tool.NewRegistry()
	reg.Add(NewUseCapabilityTool(t.Context(), nil, nil, targets, nil, nil, nil))
	return reg
}

func TestViewImageCapabilityDispatch(t *testing.T) {
	dir := t.TempDir()
	original := pngDataURL(3, 2)
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(original, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.png"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	reg := viewImageProxyRegistry(t, dir)
	const call = `{"action":"call","capability_id":"tool:view_image",`
	for _, tc := range []struct {
		name, args, want string
	}{
		{"path", call + `"arguments":{"path":"a.png"}}`, "original"},
		{"spread path", call + `"path":"a.png"}`, "original"},
		{"double path", call + `"arguments":` + call + `"arguments":{"path":"a.png"}}}`, "original"},
		{"paths", call + `"arguments":{"paths":["a.png","a.png"]}}`, "sheet"},
		{"spread paths", call + `"paths":["a.png","a.png"]}`, "sheet"},
		{"double paths", call + `"arguments":` + call + `"arguments":{"paths":["a.png","a.png"]}}}`, "sheet"},
		{"both", call + `"arguments":{"path":"a.png","paths":["a.png"]}}`, "reject"},
		{"both spread", call + `"path":"a.png","paths":["a.png"]}`, "reject"},
		{"both double", call + `"arguments":` + call + `"arguments":{"path":"a.png","paths":["a.png"]}}}`, "reject"},
		{"empty", call + `"arguments":{}}`, "reject"},
		{"empty paths", call + `"arguments":{"paths":[]}}`, "reject"},
		{"unknown", call + `"arguments":{"other":"a.png"}}`, "reject"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := New(nativeImageProvider{&scriptedProvider{name: "test"}}, reg, NewSession("sys"), Options{}, event.Discard)
			out := a.executeOne(t.Context(), &a.turn, provider.ToolCall{ID: "view", Name: "use_capability", Arguments: tc.args})
			if tc.want == "reject" {
				if len(out.images) != 0 || !strings.Contains(out.output, `argument validation failed for "view_image"`) {
					t.Fatalf("expected rejection before dispatch, images=%d output=%q", len(out.images), out.output)
				}
				return
			}
			if out.errMsg != "" || out.resolvedName != "view_image" || len(out.images) != 1 {
				t.Fatalf("target=%s images=%d error=%q output=%q", out.resolvedName, len(out.images), out.errMsg, out.output)
			}
			if tc.want == "original" && out.images[0] != original {
				t.Fatal("proxy changed the original image")
			}
			if tc.want == "sheet" && !strings.Contains(out.output, "2. (row 1, column 2) a.png") {
				t.Fatalf("missing second tile: %s", out.output)
			}
		})
	}
}

func TestViewImageModelRequestBudget(t *testing.T) {
	dir := t.TempDir()
	paths := []string{"h.png", "c.png", "f.png", "a.png", "e.png", "g.png", "b.png", "d.png"}
	var colors []color.RGBA
	var singles []provider.Chunk
	call := func(id string, args map[string]any) provider.Chunk {
		t.Helper()
		raw, err := json.Marshal(map[string]any{"action": "call", "capability_id": "tool:view_image", "arguments": args})
		if err != nil {
			t.Fatal(err)
		}
		return toolCallChunk(id, "use_capability", string(raw))
	}
	for i, path := range paths {
		c := color.RGBA{R: uint8(30 * i), G: uint8(255 - 30*i), B: 80, A: 255}
		colors = append(colors, c)
		img := image.NewRGBA(image.Rect(0, 0, 1024, 1024))
		draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, path), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		singles = append(singles, call(path, map[string]any{"path": path}))
	}
	request := func(calls []provider.Chunk) provider.Request {
		t.Helper()
		script := &scriptedProvider{name: "test", turns: [][]provider.Chunk{
			append(calls, provider.Chunk{Type: provider.ChunkDone}),
			{{Type: provider.ChunkText, Text: "done"}, {Type: provider.ChunkDone}},
		}}
		a := New(nativeImageProvider{script}, viewImageProxyRegistry(t, dir), NewSession("sys"), Options{}, event.Discard)
		if err := a.Run(t.Context(), "Compare the images."); err != nil {
			t.Fatal(err)
		}
		if len(script.requests) != 2 {
			t.Fatalf("got %d model requests, want the initial and follow-up requests", len(script.requests))
		}
		return script.requests[1]
	}
	individual := request(singles)
	sheet := request([]provider.Chunk{call("sheet", map[string]any{"paths": paths})})
	for _, tc := range []struct {
		name string
		req  provider.Request
		n    int
		size image.Rectangle
	}{
		{"individual", individual, 8, image.Rect(0, 0, 1024, 1024)},
		{"sheet", sheet, 1, image.Rect(0, 0, 2048, 1024)},
	} {
		blocks, pixels, payload := 0, 0, 0
		for _, m := range tc.req.Messages {
			if m.Role != provider.RoleTool && len(m.Images) == 0 {
				continue
			}
			if m.Role != provider.RoleTool || len(m.Images) != 1 || blocks >= tc.n {
				t.Fatalf("%s: unexpected %s result, images=%d text=%.200s", tc.name, m.Role, len(m.Images), m.Content)
			}
			raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(m.Images[0], "data:image/png;base64,"))
			if err != nil {
				t.Fatal(err)
			}
			img, err := png.Decode(bytes.NewReader(raw))
			if err != nil {
				t.Fatal(err)
			}
			if img.Bounds() != tc.size {
				t.Fatalf("%s: image size %v, want %v", tc.name, img.Bounds(), tc.size)
			}
			if tc.n == 1 {
				for i, path := range paths {
					row, col := i/4, i%4
					index := fmt.Sprintf("%d. (row %d, column %d) %s", i+1, row+1, col+1, path)
					if !strings.Contains(m.Content, index) || color.RGBAModel.Convert(img.At(col*512+256, row*512+256)) != colors[i] {
						t.Errorf("sheet cell %d does not match %s", i+1, path)
					}
				}
			} else if m.ToolCallID != paths[blocks] || color.RGBAModel.Convert(img.At(512, 512)) != colors[blocks] {
				t.Errorf("individual result %d does not match %s", blocks+1, paths[blocks])
			}
			blocks++
			pixels += img.Bounds().Dx() * img.Bounds().Dy()
			payload += len(raw)
		}
		if blocks != tc.n || payload > 3<<20 || pixels > 40_000_000 {
			t.Fatalf("%s: blocks=%d pixels=%d bytes=%d", tc.name, blocks, pixels, payload)
		}
		t.Logf("%s: blocks=%d pixels=%d PNG bytes=%d local image budget=%d", tc.name, blocks, pixels, payload, imageEstimateTokensOf(tc.req))
	}
	if singleCost, sheetCost := imageEstimateTokensOf(individual), imageEstimateTokensOf(sheet); sheetCost <= 0 || sheetCost >= singleCost {
		t.Fatalf("local image budget: individual=%d sheet=%d", singleCost, sheetCost)
	}
}
