package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/theme"
	"strings"
	"testing"
)

// The release gate: all eight embedded official themes must parse through the
// Theme Pack V1 validator with unique ids/names, valid images and budgets.
func TestOfficialThemesAllValid(t *testing.T) {
	theme.ResetOfficialRegistryForTest()
	if err := theme.ValidateOfficialThemes(); err != nil {
		t.Fatalf("official registry invalid: %v", err)
	}
	themes := theme.OfficialThemes()
	if len(themes) != theme.OfficialExpectedCount {
		t.Fatalf("expected %d official themes, got %d", theme.OfficialExpectedCount, len(themes))
	}
	ids := map[string]bool{}
	names := map[string]bool{}
	var total int64
	for _, ot := range themes {
		m := ot.Manifest
		if ids[m.ID] {
			t.Fatalf("duplicate official id %q", m.ID)
		}
		ids[m.ID] = true
		if names[m.Name] {
			t.Fatalf("duplicate official name %q", m.Name)
		}
		names[m.Name] = true
		if !strings.HasPrefix(m.ID, "official-") {
			t.Fatalf("official id %q must carry the official- prefix", m.ID)
		}
		if theme.IsBuiltinThemeID(m.ID) {
			t.Fatalf("official id %q collides with a base style", m.ID)
		}
		if m.Background == nil || m.Background.Image != "background.webp" {
			t.Fatalf("%s: background must be background.webp", m.ID)
		}
		if m.Background.PaneOpacity == nil || *m.Background.PaneOpacity != 0.5 {
			t.Fatalf("%s: paneOpacity must be 0.5, got %v", m.ID, m.Background.PaneOpacity)
		}
		if m.Background.SafeArea != "left" {
			t.Fatalf("%s: safeArea must be left, got %q", m.ID, m.Background.SafeArea)
		}
		if m.Recipes.Density != "comfortable" {
			t.Fatalf("%s: density must be comfortable", m.ID)
		}
		if m.Author != "Reasonix Contributors" || m.License != "MIT" {
			t.Fatalf("%s: author/license = %q/%q", m.ID, m.Author, m.License)
		}
		if ot.BgSize > theme.OfficialMaxBackground {
			t.Fatalf("%s: background %d bytes exceeds budget", m.ID, ot.BgSize)
		}
		if len(ot.BgDigest) != 16 || len(ot.PreviewDigest) != 16 {
			t.Fatalf("%s: digests not computed", m.ID)
		}
		total += ot.BgSize
		// Every official Manifest must ship full light+dark surface coverage and
		// zero contrast warnings.
		for _, mode := range []string{"light", "dark"} {
			tk := m.Tokens.Light
			if mode == "dark" {
				tk = m.Tokens.Dark
			}
			for _, key := range []string{"bg", "bgSoft", "bgElev", "panel", "sidebar", "chat", "workspace", "workspaceFiles", "border", "borderSoft", "fg", "fgDim", "fgFaint", "accent", "accentFg"} {
				if strings.TrimSpace(tk[key]) == "" {
					t.Fatalf("%s %s: missing token %q", m.ID, mode, key)
				}
			}
			// ok/warn/err stay inherited from the base style.
			for _, key := range []string{"ok", "warn", "err"} {
				if _, set := tk[key]; set {
					t.Fatalf("%s %s: %s must inherit the base style", m.ID, mode, key)
				}
			}
		}
		if warns := theme.ComputeContrastWarnings(&m); len(warns) != 0 {
			t.Fatalf("%s: contrast warnings: %v", m.ID, warns)
		}
	}
	if total > theme.OfficialMaxTotalBytes {
		t.Fatalf("official backgrounds total %d bytes exceeds %d", total, theme.OfficialMaxTotalBytes)
	}
}

func TestOfficialImagesDimensionsAndBudgets(t *testing.T) {
	for _, ot := range theme.OfficialThemes() {
		bg, err := theme.OfficialThemesFS.ReadFile(theme.OfficialThemeDirName + "/" + ot.Manifest.ID + "/background.webp")
		if err != nil {
			t.Fatal(err)
		}
		if err := theme.ValidateOfficialImage(bg, "background.webp", theme.OfficialBackgroundWidth, theme.OfficialBackgroundHeight, theme.OfficialMaxBackground); err != nil {
			t.Fatalf("%s background: %v", ot.Manifest.ID, err)
		}
		pv, err := theme.OfficialThemesFS.ReadFile(theme.OfficialThemeDirName + "/" + ot.Manifest.ID + "/preview.webp")
		if err != nil {
			t.Fatal(err)
		}
		if err := theme.ValidateOfficialImage(pv, "preview.webp", theme.OfficialPreviewWidth, theme.OfficialPreviewHeight, theme.OfficialMaxPreview); err != nil {
			t.Fatalf("%s preview: %v", ot.Manifest.ID, err)
		}
	}
}

// Fail-closed: a broken entry never makes it into the registry.
func TestOfficialFailClosedSkipsInvalid(t *testing.T) {
	if _, err := theme.LoadOfficialTheme("does-not-exist"); err == nil {
		t.Fatal("expected error for missing official theme")
	}
	if theme.FindOfficialTheme("does-not-exist") != nil {
		t.Fatal("missing theme must not enter the registry")
	}
	if theme.IsOfficialThemeID("graphite") {
		t.Fatal("base styles are not official themes")
	}
}

func TestOfficialReservedIDsRefused(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()

	officialID := theme.OfficialThemes()[0].Manifest.ID
	for _, id := range []string{"graphite", "aurora", officialID} {
		if !theme.IsReservedThemeID(id) {
			t.Fatalf("%s must be reserved", id)
		}
		if err := app.DeleteThemePack(id); err == nil {
			t.Fatalf("delete %s must fail", id)
		}
		if _, err := app.SaveThemePack(ThemeSaveInput{ID: id, Name: "Hijack", BaseStyle: "graphite"}); err == nil {
			t.Fatalf("save %s must fail", id)
		}
		if _, err := app.CopyThemePack("graphite", id, "Hijack"); err == nil {
			t.Fatalf("copy onto reserved id %s must fail", id)
		}
		if _, err := app.ExportThemePack(id, filepath.Join(t.TempDir(), "out.reasonix-theme")); err == nil {
			t.Fatalf("export %s must fail", id)
		}
		if _, _, err := importThemePackZIPBytesForID(id); err == nil {
			t.Fatalf("import over reserved id %s must fail", id)
		}
	}
	// Overwrite path must refuse reserved ids too.
	if err := theme.PublishThemeDir(officialID, t.TempDir(), true); err == nil {
		t.Fatal("publish over official id must fail")
	}
}

// importThemePackZIPBytesForID builds an in-memory package for a reserved id.
func importThemePackZIPBytesForID(id string) (*theme.ThemePackManifest, string, error) {
	raw := fmt.Sprintf(`{"schemaVersion":1,"id":%q,"name":"Hijack","baseStyle":"graphite"}`, id)
	tmp := filepath.Join(os.TempDir(), "hijack-"+id+".reasonix-theme")
	if err := theme.WriteThemeZip(tmp, &theme.ThemePackManifest{SchemaVersion: 1, ID: id, Name: "Hijack", BaseStyle: "graphite"}, nil); err != nil {
		return nil, "", err
	}
	defer os.Remove(tmp)
	_ = raw
	return theme.ImportThemePackZIP(tmp)
}

func TestOfficialListOrderAndKinds(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()

	// Two user themes.
	for _, id := range []string{"user-a", "user-b"} {
		m := &theme.ThemePackManifest{SchemaVersion: 1, ID: id, Name: id, BaseStyle: "slate", Recipes: theme.DefaultThemePackRecipes()}
		staging, err := theme.WriteThemeStaging(m, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(staging)
		if err := theme.PublishThemeDir(id, staging, false); err != nil {
			t.Fatal(err)
		}
	}

	list, err := app.ListThemePacks()
	if err != nil {
		t.Fatal(err)
	}
	base, official, media, user := 0, 0, 0, 0
	seenOfficial := 0
	for i, p := range list {
		switch p.Kind {
		case theme.ThemeKindBase:
			base++
			if !p.Builtin {
				t.Fatal("base must keep builtin=true")
			}
		case theme.ThemeKindOfficial:
			official++
			seenOfficial = i
			if !p.Builtin || !p.HasBackground || p.BackgroundURL == "" || p.PreviewURL == "" {
				t.Fatalf("official view incomplete: %+v", p)
			}
			if p.NameKey == "" || p.DescriptionKey == "" {
				t.Fatalf("official i18n keys missing: %+v", p)
			}
		case theme.ThemeKindMedia:
			// tl1343: media presets ride the same list; token-only with i18n keys.
			media++
			if !p.Builtin {
				t.Fatal("media must keep builtin=true")
			}
			if p.HasBackground || p.BackgroundURL != "" || p.PreviewURL != "" {
				t.Fatalf("media is token-only: %+v", p)
			}
			if p.NameKey == "" || p.DescriptionKey == "" {
				t.Fatalf("media i18n keys missing: %+v", p)
			}
		case theme.ThemeKindUser:
			user++
			if p.Builtin {
				t.Fatal("user theme must not be builtin")
			}
		default:
			t.Fatalf("unknown kind %q", p.Kind)
		}
	}
	if base != 6 || official != theme.OfficialExpectedCount || media != theme.MediaExpectedCount || user < 2 {
		t.Fatalf("list = %d base + %d official + %d media + %d user", base, official, media, user)
	}
	haveA, haveB := false, false
	for _, p := range list {
		if p.ID == "user-a" {
			haveA = true
		}
		if p.ID == "user-b" {
			haveB = true
		}
	}
	if !haveA || !haveB {
		t.Fatal("expected user-a and user-b in list")
	}
	// Order: base first, then official, then user.
	if list[0].Kind != theme.ThemeKindBase || list[6].Kind != theme.ThemeKindOfficial || list[len(list)-1].Kind != theme.ThemeKindUser {
		t.Fatal("list order must be base, official, user")
	}
	_ = seenOfficial
}

func TestOfficialActivateRestoreReset(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()

	id := theme.OfficialThemes()[1].Manifest.ID
	if err := app.ActivateThemePack(id); err != nil {
		t.Fatal(err)
	}
	active, err := app.GetActiveThemePack()
	if err != nil {
		t.Fatal(err)
	}
	if active.ActiveThemeID != id || active.Pack == nil || active.Pack.Kind != theme.ThemeKindOfficial {
		t.Fatalf("active = %+v", active)
	}
	if active.Pack.BackgroundURL == "" || active.Pack.PreviewURL == "" {
		t.Fatalf("official pack must carry background + preview URLs: %+v", active.Pack)
	}
	// Restart recovery: a fresh App reads the same state file.
	app2 := NewApp()
	active2, err := app2.GetActiveThemePack()
	if err != nil {
		t.Fatal(err)
	}
	if active2.ActiveThemeID != id {
		t.Fatalf("restart did not restore official theme: %+v", active2)
	}
	// Reset returns to the Graphite path.
	if err := app2.ResetThemePack(); err != nil {
		t.Fatal(err)
	}
	active3, _ := app2.GetActiveThemePack()
	if active3.ActiveThemeID != "" || active3.Pack != nil {
		t.Fatalf("reset failed: %+v", active3)
	}
}

func TestOfficialCopyBecomesEditableUserTheme(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()

	src := theme.OfficialThemes()[2].Manifest.ID
	created, err := app.CopyThemePack(src, "my-fortune", "My Fortune")
	if err != nil {
		t.Fatal(err)
	}
	if created.Kind != theme.ThemeKindUser || created.ID != "my-fortune" {
		t.Fatalf("copy view = %+v", created)
	}
	// Background bytes were embedded -> private copy on disk.
	m, err := theme.LoadUserThemeManifest("my-fortune")
	if err != nil {
		t.Fatal(err)
	}
	if m.Background == nil || m.Background.Image == "" {
		t.Fatal("copy must keep the background")
	}
	img, err := theme.ResolveThemeImageAbs("my-fortune", m.Background.Image)
	if err != nil {
		t.Fatal(err)
	}
	if err := theme.ValidateThemeImageFile(img); err != nil {
		t.Fatalf("copied background invalid: %v", err)
	}
	// The copy is an ordinary user theme: editable and exportable.
	if _, err := app.SaveThemePack(ThemeSaveInput{ID: "my-fortune", Name: "Renamed", BaseStyle: m.BaseStyle, Replace: true}); err != nil {
		t.Fatalf("edit copy: %v", err)
	}
	if _, err := app.ExportThemePack("my-fortune", filepath.Join(t.TempDir(), "copy")); err != nil {
		t.Fatalf("export copy: %v", err)
	}
}

func TestOfficialAssetRoute(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	_ = NewApp() // 构造面回归钉：装配不再依赖 App（tl2009 daf8ce9ca0 去方法化随件）

	ot := theme.OfficialThemes()[0]
	id := ot.Manifest.ID
	bgURL := theme.OfficialAssetURL(id, "background.webp")
	pvURL := theme.OfficialAssetURL(id, theme.OfficialPreviewName)
	if bgURL == "" || pvURL == "" {
		t.Fatal("official URLs empty")
	}
	if theme.OfficialAssetURL(id, "theme.json") != "" || theme.OfficialAssetURL(id, "../theme.json") != "" {
		t.Fatal("undeclared assets must not resolve")
	}

	mw := themeAssetMiddleware()
	handler := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	}))

	// GET background
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, bgURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET bg status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/webp" {
		t.Fatalf("bg content-type %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("official cache-control %q", cc)
	}
	if rec.Body.Len() != int(ot.BgSize) {
		t.Fatalf("bg bytes %d != %d", rec.Body.Len(), ot.BgSize)
	}

	// HEAD preview
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, pvURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("HEAD preview status %d", rec.Code)
	}

	// Wrong digest
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, theme.ThemeAssetURLPrefix+id+"/deadbeefdeadbeef/background.webp", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("wrong digest status %d", rec.Code)
	}

	// Undeclared filename
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, theme.ThemeAssetURLPrefix+id+"/"+ot.BgDigest+"/theme.json", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("undeclared file status %d", rec.Code)
	}

	// Path traversal stays rejected
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, theme.ThemeAssetURLPrefix+id+"/x/../background.webp", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("traversal status %d", rec.Code)
	}

	// Wrong method
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, bgURL, nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST status %d", rec.Code)
	}
}

// v1.20+: REASONIX_SAFE_MODE no longer restricts official theme packs.
func TestOfficialThemesAvailableDespiteSafeModeEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_SAFE_MODE", "1")
	app := NewApp()

	list, err := app.ListThemePacks()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 6 {
		t.Fatalf("official themes must remain available, got %d packs", len(list))
	}
	// Activation of an official pack must not be refused solely by Safe Mode env.
	if err := app.ActivateThemePack(theme.OfficialThemes()[0].Manifest.ID); err != nil {
		t.Fatalf("official activation: %v", err)
	}
}
