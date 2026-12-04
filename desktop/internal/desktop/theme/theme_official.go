package theme

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"sync"

	"embed"
)

// Official themes are read-only, MIT-licensed Reasonix assets embedded into the
// desktop binary. They reuse the Theme Pack V1 validator and the same
// content-addressed asset route as user themes, but read from embed.FS instead
// of the user library and are served with immutable caching.
//
// Fail-closed contract: an invalid official entry is dropped from the registry
// (never listed, never served) without affecting startup; the build-time test
// in theme_official_test.go fails long before that can ship.

// themes/official 是根 themes/ 同名目录的包内副本（go:embed 不能跨包引用；
// 改主题资产时两处同步）。
//
//go:embed themes/official
var OfficialThemesFS embed.FS

const (
	OfficialThemeDirName     = "themes/official"
	OfficialPreviewName      = "preview.webp"
	OfficialBackgroundWidth  = 2560
	OfficialBackgroundHeight = 1440
	OfficialPreviewWidth     = 480
	OfficialPreviewHeight    = 270
	OfficialMaxBackground    = 2359296  // 2.25 MiB per background
	OfficialMaxPreview       = 122880   // 120 KiB per thumbnail
	OfficialMaxTotalBytes    = 18 << 20 // 18 MiB across all backgrounds
	OfficialExpectedCount    = 8        // release gate: all eight themes
	ThemeKindBase            = "base"
	ThemeKindOfficial        = "official"
	ThemeKindUser            = "user"
)

// Fixed gallery / list order (not alphabetical).
var OfficialThemeOrderFixed = []string{
	"official-rose-dawn",
	"official-fortune-forge",
	"official-crimson-horizon",
	"official-sage-breeze",
	"official-spark-notebook",
	"official-violet-starlight",
	"official-cyan-stage",
	"official-noir-gold",
}

type officialTheme struct {
	Manifest      ThemePackManifest
	BgDigest      string
	PreviewDigest string
	BgSize        int64
}

var (
	officialOnce     sync.Once
	officialRegistry map[string]*officialTheme
	officialOrder    []string
	officialLoadErr  error
)

// loadOfficialRegistry parses and validates every embedded official theme once.
// Invalid entries are skipped (fail-closed); the first error is remembered for
// diagnostics and tests.
func loadOfficialRegistry() {
	officialRegistry = map[string]*officialTheme{}
	officialOrder = nil
	entries, err := OfficialThemesFS.ReadDir(OfficialThemeDirName)
	if err != nil {
		officialLoadErr = fmt.Errorf("read official themes: %w", err)
		return
	}
	var total int64
	var firstErr error
	remember := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		id := e.Name()
		ot, err := LoadOfficialTheme(id)
		if err != nil {
			remember(fmt.Errorf("official theme %q: %w", id, err))
			continue
		}
		if _, dup := officialRegistry[ot.Manifest.ID]; dup {
			remember(fmt.Errorf("official theme id %q is duplicated", ot.Manifest.ID))
			continue
		}
		officialRegistry[ot.Manifest.ID] = ot
		officialOrder = append(officialOrder, ot.Manifest.ID)
		total += ot.BgSize
	}
	if total > OfficialMaxTotalBytes {
		remember(fmt.Errorf("official backgrounds total %d bytes exceeds %d", total, OfficialMaxTotalBytes))
	}
	// Prefer the explicit product order; append any unexpected extras last.
	ordered := make([]string, 0, len(officialRegistry))
	seen := map[string]bool{}
	for _, id := range OfficialThemeOrderFixed {
		if _, ok := officialRegistry[id]; ok {
			ordered = append(ordered, id)
			seen[id] = true
		}
	}
	var extras []string
	for id := range officialRegistry {
		if !seen[id] {
			extras = append(extras, id)
		}
	}
	sort.Strings(extras)
	officialOrder = append(ordered, extras...)
	officialLoadErr = firstErr
}

func LoadOfficialTheme(dirID string) (*officialTheme, error) {
	if !ThemePackIDRe.MatchString(dirID) {
		return nil, fmt.Errorf("invalid directory name")
	}
	base := OfficialThemeDirName + "/" + dirID
	raw, err := OfficialThemesFS.ReadFile(base + "/" + themePackManifestName)
	if err != nil {
		return nil, fmt.Errorf("read Manifest: %w", err)
	}
	m, err := ParseThemePackManifest(raw)
	if err != nil {
		return nil, err
	}
	if m.ID != dirID {
		return nil, fmt.Errorf("Manifest id %q does not match directory %q", m.ID, dirID)
	}
	if IsBuiltinThemeID(m.ID) {
		return nil, fmt.Errorf("official theme id %q collides with a base style", m.ID)
	}
	if m.Background == nil || m.Background.Image == "" {
		return nil, fmt.Errorf("official themes require a background image")
	}
	if m.Background.Image != "background.webp" {
		return nil, fmt.Errorf("official background must be background.webp, got %q", m.Background.Image)
	}

	bg, err := OfficialThemesFS.ReadFile(base + "/" + m.Background.Image)
	if err != nil {
		return nil, fmt.Errorf("read background: %w", err)
	}
	if err := ValidateOfficialImage(bg, m.Background.Image, OfficialBackgroundWidth, OfficialBackgroundHeight, OfficialMaxBackground); err != nil {
		return nil, fmt.Errorf("background: %w", err)
	}
	preview, err := OfficialThemesFS.ReadFile(base + "/" + OfficialPreviewName)
	if err != nil {
		return nil, fmt.Errorf("read preview: %w", err)
	}
	if err := ValidateOfficialImage(preview, OfficialPreviewName, OfficialPreviewWidth, OfficialPreviewHeight, OfficialMaxPreview); err != nil {
		return nil, fmt.Errorf("preview: %w", err)
	}
	return &officialTheme{
		Manifest:      *m,
		BgDigest:      themeBytesDigest(bg),
		PreviewDigest: themeBytesDigest(preview),
		BgSize:        int64(len(bg)),
	}, nil
}

func ValidateOfficialImage(data []byte, name string, wantW, wantH int, maxBytes int64) error {
	if int64(len(data)) > maxBytes {
		return fmt.Errorf("%s exceeds %d bytes", name, maxBytes)
	}
	head := data
	if len(head) > 512 {
		head = head[:512]
	}
	mime := sniffThemeImageMIME(head, name)
	if mime != "image/webp" {
		return fmt.Errorf("%s must be WebP", name)
	}
	cfg, format, err := decodeThemeImageConfig(bytesReader(data), mime)
	if err != nil {
		return fmt.Errorf("decode %s: %w", name, err)
	}
	if format != "webp" {
		return fmt.Errorf("%s must be WebP", name)
	}
	if cfg.Width != wantW || cfg.Height != wantH {
		return fmt.Errorf("%s must be %d×%d, got %d×%d", name, wantW, wantH, cfg.Width, cfg.Height)
	}
	return nil
}

func bytesReader(b []byte) io.Reader {
	return bytes.NewReader(b)
}

func themeBytesDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])[:16]
}

func OfficialThemes() []*officialTheme {
	officialOnce.Do(loadOfficialRegistry)
	out := make([]*officialTheme, 0, len(officialOrder))
	for _, id := range officialOrder {
		out = append(out, officialRegistry[id])
	}
	return out
}

func FindOfficialTheme(id string) *officialTheme {
	officialOnce.Do(loadOfficialRegistry)
	return officialRegistry[id]
}

func IsOfficialThemeID(id string) bool {
	return FindOfficialTheme(id) != nil
}

// IsReservedThemeID covers the six base styles, the eight official themes and
// the embedded media presets: user saves, imports, copies, overwrites and
// deletes must refuse them.
func IsReservedThemeID(id string) bool {
	return IsBuiltinThemeID(id) || IsOfficialThemeID(id) || isMediaThemeID(id)
}

// OfficialAssetURL builds the content-addressed URL for an embedded asset.
// Only the Manifest-declared background and the fixed preview name are served.
func OfficialAssetURL(id, filename string) string {
	ot := FindOfficialTheme(id)
	if ot == nil {
		return ""
	}
	switch filename {
	case ot.Manifest.Background.Image:
		return ThemeAssetURLPrefix + id + "/" + ot.BgDigest + "/" + filename
	case OfficialPreviewName:
		return ThemeAssetURLPrefix + id + "/" + ot.PreviewDigest + "/" + filename
	default:
		return ""
	}
}

// ReadOfficialAsset returns embedded asset bytes after digest verification.
func ReadOfficialAsset(id, filename string) ([]byte, string, error) {
	ot := FindOfficialTheme(id)
	if ot == nil {
		return nil, "", fmt.Errorf("unknown official theme")
	}
	var name, digest string
	switch filename {
	case ot.Manifest.Background.Image:
		name, digest = ot.Manifest.Background.Image, ot.BgDigest
	case OfficialPreviewName:
		name, digest = OfficialPreviewName, ot.PreviewDigest
	default:
		return nil, "", fmt.Errorf("asset not declared")
	}
	data, err := fs.ReadFile(OfficialThemesFS, OfficialThemeDirName+"/"+id+"/"+name)
	if err != nil {
		return nil, "", err
	}
	if got := themeBytesDigest(data); got != digest {
		return nil, "", fmt.Errorf("digest mismatch")
	}
	return data, name, nil
}

// ValidateOfficialThemes gates the build: every embedded entry must parse and
// pass the V1 validator plus image budgets, and the release set must be complete.
func ValidateOfficialThemes() error {
	officialOnce.Do(loadOfficialRegistry)
	if officialLoadErr != nil {
		return officialLoadErr
	}
	if len(officialOrder) != OfficialExpectedCount {
		return fmt.Errorf("expected %d official themes, found %d", OfficialExpectedCount, len(officialOrder))
	}
	return nil
}

// ResetOfficialRegistryForTest clears the cached registry (tests only).
func ResetOfficialRegistryForTest() {
	officialOnce = sync.Once{}
	officialRegistry = nil
	officialOrder = nil
	officialLoadErr = nil
}
