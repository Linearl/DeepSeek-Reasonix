package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/theme"
	"testing"

	"reasonix/internal/config"
)

func TestActivateBaseStyleClearsActivePack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()

	// Seed a user pack and activate it.
	m := &theme.ThemePackManifest{
		SchemaVersion: 1, ID: "user-amber-skin", Name: "User Amber", BaseStyle: "amber",
		Recipes: theme.DefaultThemePackRecipes(),
	}
	staging, err := theme.WriteThemeStaging(m, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(staging)
	if err := theme.PublishThemeDir(m.ID, staging, false); err != nil {
		t.Fatal(err)
	}
	if err := app.ActivateThemePack(m.ID); err != nil {
		t.Fatal(err)
	}
	if err := app.ActivateBaseStyle("slate"); err != nil {
		t.Fatal(err)
	}
	exp, err := app.GetThemeExperience()
	if err != nil {
		t.Fatal(err)
	}
	if exp.ActiveThemeID != "" || exp.ActivePack != nil {
		t.Fatalf("expected no active pack after base style, got %+v", exp)
	}
	if exp.BaseStyle != "slate" || exp.EffectiveStyle != "slate" {
		t.Fatalf("base/effective = %q/%q, want slate", exp.BaseStyle, exp.EffectiveStyle)
	}
}

func TestActivateThemePackRejectsBaseStyle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()
	if err := app.ActivateThemePack("amber"); err == nil {
		t.Fatal("expected base style activation to fail")
	}
}

func TestMigrateV1BaseActiveIDToBaseStyle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	// Write v1 state with base style as activeThemeId.
	statePath := filepath.Join(config.MemoryUserDir(), theme.ThemeStateFileName)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"schemaVersion": 1, "activeThemeId": "amber"})
	if err := os.WriteFile(statePath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	exp, err := app.GetThemeExperience()
	if err != nil {
		t.Fatal(err)
	}
	if exp.ActiveThemeID != "" {
		t.Fatalf("activeThemeId should be cleared, got %q", exp.ActiveThemeID)
	}
	if exp.BaseStyle != "amber" {
		t.Fatalf("baseStyle = %q, want amber after migration", exp.BaseStyle)
	}
	// File rewritten as v2 without base id.
	st := theme.LoadThemeDesktopState()
	if st.SchemaVersion != theme.ThemeStateSchemaVer || st.ActiveThemeID != "" {
		t.Fatalf("persisted state = %+v", st)
	}
}

func TestOfficialThemeOrderFixed(t *testing.T) {
	theme.ResetOfficialRegistryForTest()
	themes := theme.OfficialThemes()
	if len(themes) != len(theme.OfficialThemeOrderFixed) {
		t.Fatalf("count %d want %d", len(themes), len(theme.OfficialThemeOrderFixed))
	}
	for i, ot := range themes {
		if ot.Manifest.ID != theme.OfficialThemeOrderFixed[i] {
			t.Fatalf("order[%d] = %q, want %q", i, ot.Manifest.ID, theme.OfficialThemeOrderFixed[i])
		}
	}
}

func TestDisableThemePackKeepsBaseStyle(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()
	if err := app.ActivateBaseStyle("nocturne"); err != nil {
		t.Fatal(err)
	}
	// Activate official if present.
	if len(theme.OfficialThemes()) == 0 {
		t.Skip("no official themes")
	}
	id := theme.OfficialThemes()[0].Manifest.ID
	if err := app.ActivateThemePack(id); err != nil {
		t.Fatal(err)
	}
	if err := app.DisableThemePack(); err != nil {
		t.Fatal(err)
	}
	exp, err := app.GetThemeExperience()
	if err != nil {
		t.Fatal(err)
	}
	if exp.ActiveThemeID != "" {
		t.Fatalf("expected disabled pack, got %q", exp.ActiveThemeID)
	}
	if exp.BaseStyle != "nocturne" {
		t.Fatalf("baseStyle should stay nocturne, got %q", exp.BaseStyle)
	}
}

func TestRestoreGraphiteAppearance(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	app := NewApp()
	_ = app.ActivateBaseStyle("carbon")
	if len(theme.OfficialThemes()) > 0 {
		_ = app.ActivateThemePack(theme.OfficialThemes()[0].Manifest.ID)
	}
	if err := app.RestoreGraphiteAppearance(); err != nil {
		t.Fatal(err)
	}
	exp, err := app.GetThemeExperience()
	if err != nil {
		t.Fatal(err)
	}
	if exp.BaseStyle != "graphite" || exp.ActiveThemeID != "" {
		t.Fatalf("got base=%q active=%q", exp.BaseStyle, exp.ActiveThemeID)
	}
}
