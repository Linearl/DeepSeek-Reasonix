package builtin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

func TestViewImageWorkspaceAndConfinement(t *testing.T) {
	dir := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 2, 3))); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "picture.bin")
	if err := os.WriteFile(path, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	ts := (Workspace{Dir: dir}).Tools("view_image")
	if len(ts) != 1 {
		t.Fatalf("tools: %v", ts)
	}
	out, images, err := ts[0].(tool.ImageTool).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": "picture.bin"}))
	if err != nil || !strings.Contains(out, "2x3") || len(images) != 1 || images[0] != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(b.Bytes()) {
		t.Fatalf("output=%s images=%v err=%v", out, images, err)
	}
	alias := filepath.Join(t.TempDir(), "alias.png")
	if err := os.Symlink(path, alias); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	for _, p := range []string{path, alias} {
		_, images, err := (viewImage{forbidRoots: realRoots([]string{dir})}).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": p}))
		if err == nil || len(images) != 0 {
			t.Fatalf("forbidden image read: %s", p)
		}
	}
}

func TestViewImageAttachmentUsesWorkspaceInsteadOfProcessCWD(t *testing.T) {
	workspace := t.TempDir()
	processDir := t.TempDir()
	rel := filepath.Join(".reasonix", "attachments", "shared.png")
	for root, bounds := range map[string]image.Rectangle{
		workspace:  image.Rect(0, 0, 2, 3),
		processDir: image.Rect(0, 0, 7, 9),
	} {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		if err := png.Encode(&data, image.NewRGBA(bounds)); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(processDir)
	tool := (Workspace{Dir: workspace}).Tools("view_image")[0].(tool.ImageTool)
	out, _, err := tool.ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": filepath.ToSlash(rel)}))
	if err != nil || !strings.Contains(out, "2x3") {
		t.Fatalf("output=%q err=%v, want workspace image dimensions 2x3", out, err)
	}
}

func TestViewImageStrictReadPaths(t *testing.T) {
	dir, blocked := t.TempDir(), t.TempDir()
	writeViewPNG(t, dir, "ok.png", 2, 3, color.RGBA{A: 255})
	writeViewPNG(t, blocked, "private.png", 2, 3, color.RGBA{A: 255})
	for alias, target := range map[string]string{
		"allowed.png": filepath.Join(dir, "ok.png"),
		"denied.png":  filepath.Join(blocked, "private.png"),
		"broken.png":  filepath.Join(dir, "missing.png"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, alias)); err != nil {
			t.Fatal(err)
		}
	}
	v := viewImage{workDir: dir, forbidRoots: realRoots([]string{blocked})}
	original, err := os.ReadFile(filepath.Join(dir, "ok.png"))
	if err != nil {
		t.Fatal(err)
	}
	out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"path": "allowed.png"}))
	if err != nil || len(images) != 1 || images[0] != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(original) ||
		!strings.Contains(out, "allowed.png") {
		t.Fatalf("allowed image: out=%q images=%d err=%v", out, len(images), err)
	}
	for path, want := range map[string]string{"denied.png": "file not found", "broken.png": "cannot resolve image path"} {
		for _, args := range []map[string]any{{"path": path}, {"paths": []string{"ok.png", path}}} {
			out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, args))
			if err == nil || out != "" || len(images) != 0 || !strings.Contains(err.Error(), want) ||
				!strings.Contains(err.Error(), path) || strings.Contains(err.Error(), blocked) {
				t.Fatalf("%v: out=%q images=%d err=%v", args, out, len(images), err)
			}
			if args["paths"] != nil && !strings.Contains(err.Error(), "cell 2") {
				t.Fatalf("missing failed cell: %v", err)
			}
		}
	}
}

func TestViewImageFutureReadRoot(t *testing.T) {
	dir := t.TempDir()
	writeViewPNG(t, dir, "ok.png", 2, 3, color.RGBA{A: 255})
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(alias, "future", "private")
	physical, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := resolveViewImageRoot(root, os.Lstat); !ok || got != filepath.Join(physical, "future", "private") {
		t.Fatalf("uncreated root resolved to %q, ok=%v", got, ok)
	}
	v := (Workspace{Dir: dir, ForbidReadRoots: []string{root}}).Tools("view_image")[0].(tool.ImageTool)
	out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"path": "ok.png"}))
	if err != nil || len(images) != 1 || !strings.Contains(out, "2x3") {
		t.Fatalf("unrelated image: out=%q images=%d err=%v", out, len(images), err)
	}
	viewSheet(t, v, []string{"ok.png", "ok.png"})
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	writeViewPNG(t, root, "private.png", 2, 3, color.RGBA{A: 255})
	const denied = "future/private/private.png"
	for _, args := range []map[string]any{{"path": denied}, {"paths": []string{"ok.png", denied}}} {
		out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, args))
		if err == nil || out != "" || len(images) != 0 || !strings.Contains(err.Error(), "file not found") {
			t.Fatalf("%v: out=%q images=%d err=%v", args, out, len(images), err)
		}
	}
}

func TestViewImageUnresolvedReadRoot(t *testing.T) {
	dir := t.TempDir()
	writeViewPNG(t, dir, "ok.png", 2, 3, color.RGBA{A: 255})
	broken := filepath.Join(dir, "broken-root")
	if err := os.Symlink(filepath.Join(dir, "missing"), broken); err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{broken, filepath.Join(broken, "future"), filepath.Join(dir, "ok.png", "child")} {
		v := viewImage{workDir: dir, forbidRoots: []string{root}}
		for _, args := range []map[string]any{{"path": "ok.png"}, {"paths": []string{"ok.png", "ok.png"}}} {
			out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, args))
			if err == nil || out != "" || len(images) != 0 || !strings.Contains(err.Error(), "cannot verify read restrictions") ||
				strings.Contains(err.Error(), root) {
				t.Fatalf("root=%q %v: out=%q images=%d err=%v", root, args, out, len(images), err)
			}
		}
	}
	if _, ok := resolveViewImageRoot(filepath.Join(dir, "unreadable"), func(path string) (os.FileInfo, error) {
		if filepath.Base(path) == "unreadable" {
			return nil, &os.PathError{Op: "lstat", Path: path, Err: os.ErrPermission}
		}
		return os.Lstat(path)
	}); ok {
		t.Fatal("treated a permission failure as an uncreated root")
	}

	// A bounded root lookup can supply a cleaned alias instead of its physical path.
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	v := viewImage{workDir: dir, forbidRoots: []string{alias}}
	out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"path": "ok.png"}))
	if err == nil || out != "" || len(images) != 0 || !strings.Contains(err.Error(), "file not found") {
		t.Fatalf("unresolved root alias: out=%q images=%d err=%v", out, len(images), err)
	}
}

func TestViewImageRejectsInvalidInputs(t *testing.T) {
	dir := t.TempDir()
	for name, data := range map[string][]byte{"text.png": []byte("not an image"), "large.png": make([]byte, viewImageMaxBytes+1)} {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		_, images, err := (viewImage{}).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": p}))
		if err == nil || len(images) != 0 {
			t.Fatalf("accepted %s", name)
		}
	}
	for _, p := range []string{"", dir, filepath.Join(dir, "missing")} {
		_, _, err := (viewImage{}).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": p}))
		if err == nil {
			t.Fatalf("accepted %q", p)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := (viewImage{}).ExecuteWithImages(ctx, argsJSON(t, map[string]any{"path": "x"})); !errors.Is(err, context.Canceled) {
		t.Fatalf("error %v", err)
	}
}

func TestViewImageExternalAlias(t *testing.T) {
	external := t.TempDir()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "x.png"), b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	resolver := NewPathResolver()
	token := "__reasonix_external_folder/test/Images"
	resolver.RegisterReadRoot(token, external)
	ts := (Workspace{Dir: t.TempDir(), ReadPaths: resolver}).Tools("view_image")
	for _, name := range []string{"x.png", "missing.png"} {
		out, _, err := ts[0].(tool.ImageTool).ExecuteWithImages(context.Background(), argsJSON(t, map[string]any{"path": token + "/" + name}))
		if name == "x.png" && err != nil {
			t.Fatal(err)
		}
		if err != nil {
			out += err.Error()
		}
		if strings.Contains(out, external) || !strings.Contains(out, token) {
			t.Fatalf("alias not preserved: %s", out)
		}
	}
}

func writeViewPNG(t *testing.T, dir, name string, w, h int, c color.RGBA) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(img, img.Bounds(), image.NewUniform(c), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}

func viewSheet(t *testing.T, v tool.ImageTool, paths []string) (string, image.Image) {
	t.Helper()
	out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"paths": paths}))
	if err != nil || len(images) != 1 {
		t.Fatalf("got %d image blocks, want one: %v", len(images), err)
	}
	data, ok := strings.CutPrefix(images[0], "data:image/png;base64,")
	if !ok {
		t.Fatal("missing PNG data URL")
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) > viewImageMaxBytes {
		t.Fatalf("encoded sheet: %d bytes, err=%v", len(raw), err)
	}
	sheet, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return out, sheet
}

func TestViewImageContactSheet(t *testing.T) {
	dir := t.TempDir()
	paths := []string{"z.png", "b.png", "图.png", "a.png"}
	colors := []color.RGBA{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 0, 255}}
	for i, name := range paths {
		writeViewPNG(t, dir, name, 4, 3, colors[i])
	}
	v := (Workspace{Dir: dir}).Tools("view_image")[0].(tool.ImageTool)
	out, sheet := viewSheet(t, v, paths)
	if sheet.Bounds() != image.Rect(0, 0, 8, 6) {
		t.Fatalf("unexpected 2x2 sheet: %v", sheet.Bounds())
	}
	for i, name := range paths {
		row, col := i/2, i%2
		index := fmt.Sprintf("%d. (row %d, column %d) %s", i+1, row+1, col+1, name)
		if !strings.Contains(out, index) {
			t.Errorf("missing %q in %q", index, out)
		}
		if got := color.RGBAModel.Convert(sheet.At(col*4+2, row*3+1)); got != colors[i] {
			t.Errorf("cell %d=%v, want %v", i+1, got, colors[i])
		}
	}
}

func TestViewImagePathsConfinementAndAliases(t *testing.T) {
	dir, external := t.TempDir(), t.TempDir()
	writeViewPNG(t, dir, "local.png", 2, 2, color.RGBA{A: 255})
	writeViewPNG(t, external, "x.png", 2, 2, color.RGBA{A: 255})
	const token = "__reasonix_external_folder/test/Images"
	resolver := NewPathResolver()
	resolver.RegisterReadRoot(token, external)
	ws := Workspace{Dir: dir, ReadPaths: resolver}
	paths := []string{"local.png", token + "/x.png"}
	out, _ := viewSheet(t, ws.Tools("view_image")[0].(tool.ImageTool), paths)
	if strings.Contains(out, external) || !strings.Contains(out, paths[1]) {
		t.Fatalf("alias not preserved: %s", out)
	}
	ws.ForbidReadRoots = []string{external}
	v := ws.Tools("view_image")[0].(tool.ImageTool)
	out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"paths": paths}))
	if err == nil || out != "" || len(images) != 0 || strings.Contains(err.Error(), external) ||
		!strings.Contains(err.Error(), paths[1]) || !strings.Contains(err.Error(), "file not found") {
		t.Fatalf("forbidden second cell: out=%q images=%d err=%v", out, len(images), err)
	}
}

func TestViewImagePathsScale(t *testing.T) {
	dir := t.TempDir()
	v := viewImage{workDir: dir}
	red := color.RGBA{R: 255, A: 255}
	writeViewPNG(t, dir, "wide.png", 1024, 512, red)
	writeViewPNG(t, dir, "tall.png", 512, 1024, red)
	out, one := viewSheet(t, v, []string{"wide.png"})
	if one.Bounds() != image.Rect(0, 0, 512, 256) || !strings.Contains(out, "1. (row 1, column 1) wide.png") {
		t.Fatalf("single tile: %q %v", out, one.Bounds())
	}
	paths := []string{"wide.png", "tall.png", "wide.png", "tall.png", "wide.png", "tall.png", "wide.png", "tall.png"}
	blocks := 0
	for _, path := range paths {
		_, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"path": path}))
		if err != nil || len(images) != 1 {
			t.Fatalf("single %s: images=%d err=%v", path, len(images), err)
		}
		blocks += len(images)
	}
	_, sheet := viewSheet(t, v, paths)
	if sheet.Bounds() != image.Rect(0, 0, 2048, 1024) {
		t.Fatalf("unexpected 4x2 sheet: %v", sheet.Bounds())
	}
	for _, p := range []image.Point{{0, 128}, {511, 383}, {640, 0}, {895, 511}} {
		if got := color.RGBAModel.Convert(sheet.At(p.X, p.Y)); got != red {
			t.Errorf("missing image at %v", p)
		}
	}
	for _, p := range []image.Point{{0, 127}, {511, 384}, {639, 0}, {896, 511}} {
		if _, _, _, a := sheet.At(p.X, p.Y).RGBA(); a != 0 {
			t.Errorf("stretched into padding at %v", p)
		}
	}
	t.Logf("individual calls: %d blocks, sheet: 1 block, %v", blocks, sheet.Bounds())
}

func TestViewImagePathsEncodedLimit(t *testing.T) {
	dir := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 512, 512))
	// Repeated tiles compress across each PNG scanline and may fit the output budget.
	rng := rand.NewChaCha8([32]byte{})
	paths := make([]string, 8)
	total := 0
	for i := range paths {
		if _, err := rng.Read(img.Pix); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, nil); err != nil {
			t.Fatal(err)
		}
		paths[i] = fmt.Sprintf("noise-%d.jpg", i)
		if err := os.WriteFile(filepath.Join(dir, paths[i]), buf.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		total += buf.Len()
	}
	if total > viewImageMaxBytes {
		t.Fatal("fixture exceeds input limit")
	}
	t.Logf("total JPEG input: %d bytes", total)
	out, images, err := (viewImage{workDir: dir}).ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"paths": paths}))
	if err == nil || out != "" || len(images) != 0 || !strings.Contains(err.Error(), "encode contact sheet") ||
		!strings.Contains(err.Error(), "3 MiB") || !strings.Contains(err.Error(), "batch") {
		t.Fatalf("oversized output: out=%q images=%d err=%v", out, len(images), err)
	}
}

func TestViewImagePathsRejectInvalid(t *testing.T) {
	v := viewImage{workDir: t.TempDir()}
	writeViewPNG(t, v.workDir, "a.png", 1, 1, color.RGBA{A: 255})
	for _, arg := range []string{
		`{}`, `{"paths":null}`, `{"paths":[]}`, `{"paths":"a.png"}`,
		`{"path":"a.png","paths":["a.png"]}`, `{"path":"a.png","paths":[]}`,
		`{"paths":["a.png",null]}`, `{"paths":["a.png","  "]}`, `{"paths":["a.png","missing.png"]}`,
	} {
		if out, images, err := v.ExecuteWithImages(t.Context(), json.RawMessage(arg)); err == nil || out != "" || len(images) != 0 {
			t.Errorf("accepted %s", arg)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, images, err := v.ExecuteWithImages(ctx, json.RawMessage(`{"paths":["a.png"]}`)); !errors.Is(err, context.Canceled) || len(images) != 0 {
		t.Fatalf("canceled call: images=%d err=%v", len(images), err)
	}
}

func TestViewImagePathsLimits(t *testing.T) {
	dir := t.TempDir()
	v := viewImage{workDir: dir}
	writeViewPNG(t, dir, "a.png", 1, 1, color.RGBA{A: 255})
	paths := make([]string, 16)
	for i := range paths {
		paths[i] = "a.png"
	}
	out, sheet := viewSheet(t, v, paths)
	if strings.Count(out, "a.png") != 16 || sheet.Bounds() != image.Rect(0, 0, 4, 4) {
		t.Fatalf("lost repeated cells: %q %v", out, sheet.Bounds())
	}
	if err := os.Truncate(filepath.Join(dir, "a.png"), viewImageMaxBytes/2+1); err != nil {
		t.Fatal(err)
	}
	// A valid GIF header with no frame data catches decoding before the aggregate pixel check.
	if err := os.WriteFile(filepath.Join(dir, "large.gif"), []byte("GIF89a\x88\x13\x88\x13\x00\x00\x00"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		paths []string
		want  string
	}{
		{append(paths, "a.png"), "16"},
		{paths[:2], "3 MiB"},
		{[]string{"large.gif", "large.gif"}, "40 million"},
		{[]string{"large.gif"}, "decode"},
	} {
		out, images, err := v.ExecuteWithImages(t.Context(), argsJSON(t, map[string]any{"paths": tc.paths}))
		if err == nil || out != "" || len(images) != 0 || !strings.Contains(err.Error(), tc.want) ||
			(tc.want != "decode" && !strings.Contains(err.Error(), "batch")) {
			t.Errorf("want %q, got out=%q images=%d err=%v", tc.want, out, len(images), err)
		}
	}
}
