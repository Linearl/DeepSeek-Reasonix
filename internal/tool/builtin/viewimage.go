package builtin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"reasonix/internal/tool"
)

// Bound encoded payload size consistently with MCP image results.
const viewImageMaxBytes = 3 << 20
const viewImageMaxPixels = 40_000_000
const viewImageMaxPaths = 16
const viewImageCellSize = 512

var (
	errViewImageBytes  = errors.New("image exceeds 3 MiB limit")
	errViewImagePixels = errors.New("image exceeds 40 million pixel limit")
)

type viewImage struct {
	workDir     string
	paths       *PathResolver
	forbidRoots []string
}

func init()                    { tool.RegisterBuiltin(viewImage{}) }
func (viewImage) Name() string { return "view_image" }
func (viewImage) Description() string {
	return "View local PNG, JPEG, GIF or WebP images instead of using read_file. Supply either path for one original or paths for one indexed contact sheet (1-16 images, first frames, up to 512x512 per cell). Total input and output are each limited to 3 MiB and 40 million pixels."
}
func (viewImage) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","minProperties":1,"maxProperties":1,"additionalProperties":false,"properties":{
		"path":{"type":"string","minLength":1,"description":"Image file path"},
		"paths":{"type":"array","items":{"type":"string","minLength":1},"minItems":1,"maxItems":16,"description":"Image paths in row-major order, instead of path"}
	}}`)
}
func (viewImage) ReadOnly() bool { return true }
func (v viewImage) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	text, _, err := v.ExecuteWithImages(ctx, args)
	if err == nil {
		text += "\nVisual content requires a structured image channel and an image-capable model."
	}
	return text, err
}
func (v viewImage) ExecuteWithImages(ctx context.Context, args json.RawMessage) (string, []string, error) {
	var p struct {
		Path  *string  `json:"path"`
		Paths []string `json:"paths"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", nil, fmt.Errorf("invalid args: %w", err)
	}
	if p.Paths != nil {
		if p.Path != nil {
			return "", nil, fmt.Errorf("supply either path or paths, not both")
		}
		return v.contactSheet(ctx, p.Paths)
	}
	if p.Path == nil {
		return "", nil, fmt.Errorf("path or paths is required")
	}
	src, err := v.readImage(ctx, *p.Path, viewImageMaxBytes, viewImageMaxPixels)
	if err != nil {
		return "", nil, err
	}
	text := fmt.Sprintf("[image: %s, %dx%d] %s", src.mime, src.width, src.height, src.displayPath)
	return text, []string{"data:" + src.mime + ";base64," + base64.StdEncoding.EncodeToString(src.data)}, nil
}

type viewImageSource struct {
	data              []byte
	mime, displayPath string
	width, height     int
}

func (v viewImage) checkedImagePath(rp ResolvedPath) (string, error) {
	// The shared canonicalizer may return only a cleaned path on timeout. Resolve
	// existing files and deny roots strictly before relying on their identities.
	raw := rp.Path
	// tl2076 form: post-sanitize read paths that still carry ".." escaped the
	// resolve root — fail-closed (CodeQL go/path-injection DotDotCheck barrier).
	if strings.Contains(raw, "..") {
		return "", fmt.Errorf("read %s: path traversal not allowed", rp.DisplayPath)
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("read %s: cannot resolve absolute image path", rp.DisplayPath)
	}
	target, err := filepath.EvalSymlinks(abs)
	if err != nil || !filepath.IsAbs(target) {
		return "", fmt.Errorf("read %s: cannot resolve image path", rp.DisplayPath)
	}
	if confineRead(v.forbidRoots, target) {
		return "", fmt.Errorf("read %s: file not found", rp.DisplayPath)
	}
	for _, root := range v.forbidRoots {
		resolved, ok := resolveViewImageRoot(root, os.Lstat)
		if !ok {
			return "", fmt.Errorf("read %s: cannot verify read restrictions", rp.DisplayPath)
		}
		if withinFold(root, abs) || withinFold(root, target) || withinFold(resolved, target) {
			return "", fmt.Errorf("read %s: file not found", rp.DisplayPath)
		}
	}
	return target, nil
}

// Only missing components may be reattached. Lstat sees a dangling link itself,
// so a failed resolution of that link cannot be mistaken for a future directory.
func resolveViewImageRoot(root string, lstat func(string) (os.FileInfo, error)) (string, bool) {
	if !filepath.IsAbs(root) {
		return "", false
	}
	current, tail := filepath.Clean(root), ""
	for {
		_, err := lstat(current)
		if err == nil {
			break
		}
		parent := filepath.Dir(current)
		if !errors.Is(err, os.ErrNotExist) || parent == current {
			return "", false
		}
		tail = filepath.Join(filepath.Base(current), tail)
		current = parent
	}
	resolved, err := filepath.EvalSymlinks(current)
	if err != nil || !filepath.IsAbs(resolved) {
		return "", false
	}
	if tail != "" {
		info, err := os.Stat(resolved)
		if err != nil || !info.IsDir() {
			return "", false
		}
	}
	return filepath.Join(resolved, tail), true
}

func (v viewImage) readImage(ctx context.Context, path string, bytesLeft, pixelsLeft int) (*viewImageSource, error) {
	if strings.TrimSpace(path) == "" {
		return nil, fmt.Errorf("path is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	rp := sanitizeReadPath(v.workDir, path, v.paths)
	target, err := v.checkedImagePath(rp)
	if err != nil {
		return nil, err
	}
	target = filepath.Clean(target)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := os.Lstat(target)
	if err != nil {
		return nil, fmt.Errorf("read %s: cannot verify image file", rp.DisplayPath)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular image file", rp.DisplayPath)
	}
	if info.Size() > int64(bytesLeft) {
		return nil, errViewImageBytes
	}
	f, err := os.Open(target)
	if err != nil {
		return nil, fmt.Errorf("read %s: cannot open image file", rp.DisplayPath)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("read %s: cannot verify opened image identity", rp.DisplayPath)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(bytesLeft)+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: cannot read image file", rp.DisplayPath)
	}
	if len(data) > bytesLeft {
		return nil, errViewImageBytes
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid or unsupported image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > pixelsLeft/cfg.Height {
		return nil, errViewImagePixels
	}
	mime := map[string]string{"png": "image/png", "jpeg": "image/jpeg", "gif": "image/gif", "webp": "image/webp"}[format]
	if mime == "" {
		return nil, fmt.Errorf("unsupported image format %q", format)
	}
	return &viewImageSource{data: data, mime: mime, displayPath: rp.DisplayPath, width: cfg.Width, height: cfg.Height}, nil
}

func (v viewImage) contactSheet(ctx context.Context, paths []string) (string, []string, error) {
	if len(paths) == 0 || len(paths) > viewImageMaxPaths {
		return "", nil, fmt.Errorf("provide 1 to %d paths per batch", viewImageMaxPaths)
	}

	// Validate the whole batch before decoding, then render from the same bounded bytes.
	sources := make([]*viewImageSource, len(paths))
	bytesLeft, pixelsLeft := viewImageMaxBytes, viewImageMaxPixels
	var cellW, cellH int
	for i, path := range paths {
		src, err := v.readImage(ctx, path, bytesLeft, pixelsLeft)
		if err == errViewImageBytes || err == errViewImagePixels {
			return "", nil, fmt.Errorf("cell %d: total input %w; split into smaller batches", i+1, err)
		}
		if err != nil {
			return "", nil, fmt.Errorf("cell %d: %w", i+1, err)
		}
		sources[i] = src
		bytesLeft -= len(src.data)
		pixelsLeft -= src.width * src.height
		w, h := viewImageTileSize(src.width, src.height, viewImageCellSize, viewImageCellSize)
		cellW, cellH = max(cellW, w), max(cellH, h)
	}

	rows := int(math.Sqrt(float64(len(paths))))
	cols := min(4, (len(paths)+rows-1)/rows)
	rows = (len(paths) + cols - 1) / cols
	width, height := cols*cellW, rows*cellH
	if width*height > viewImageMaxPixels {
		return "", nil, fmt.Errorf("contact sheet: %w; split into smaller batches", errViewImagePixels)
	}
	sheet := image.NewRGBA(image.Rect(0, 0, width, height))
	var text strings.Builder
	fmt.Fprintf(&text, "[contact sheet: image/png, %dx%d, %d columns x %d rows]", width, height, cols, rows)
	for i, src := range sources {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		img, _, err := image.Decode(bytes.NewReader(src.data))
		if err != nil {
			return "", nil, fmt.Errorf("decode cell %d (%s): %w", i+1, src.displayPath, err)
		}
		if img.Bounds().Empty() {
			return "", nil, fmt.Errorf("decode cell %d: empty frame", i+1)
		}
		row, col := i/cols, i%cols
		w, h := viewImageTileSize(img.Bounds().Dx(), img.Bounds().Dy(), cellW, cellH)
		x, y := col*cellW+(cellW-w)/2, row*cellH+(cellH-h)/2
		draw.ApproxBiLinear.Scale(sheet, image.Rect(x, y, x+w, y+h), img, img.Bounds(), draw.Src, nil)
		fmt.Fprintf(&text, "\n%d. (row %d, column %d) %s", i+1, row+1, col+1, paths[i])
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	var buf viewImageBuffer
	if err := png.Encode(&buf, sheet); err != nil {
		return "", nil, fmt.Errorf("encode contact sheet: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return "", nil, err
	}
	return text.String(), []string{"data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

func viewImageTileSize(w, h, maxW, maxH int) (int, int) {
	scale := min(1, float64(maxW)/float64(w), float64(maxH)/float64(h))
	return max(1, int(math.Round(float64(w)*scale))), max(1, int(math.Round(float64(h)*scale)))
}

type viewImageBuffer struct{ bytes.Buffer }

func (b *viewImageBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > viewImageMaxBytes {
		return 0, fmt.Errorf("%w; split into smaller batches", errViewImageBytes)
	}
	return b.Buffer.Write(p)
}
