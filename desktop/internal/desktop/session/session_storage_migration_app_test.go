package session

// session_storage_migration_app_test.go — 包143 manage 簇二刷 M1 随件（破坏即红）。
//
// 迁移前 session_storage_migration_app.go 零测试覆盖；本件钉的是迁移面实读到的
// 语义（路径收集去重 / v5 状态映射 / 目标解析 / 探测路径 / tl1287④ 失败必须点名
// 探测路径），任何回退即红。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/sessioncatalog"
)

// isolateSessionMigrationState points REASONIX_STATE_HOME at a fresh temp dir so
// config.SessionDir()/ProjectSessionDir() resolve deterministically.
func isolateSessionMigrationState(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_STATE_HOME", home)
	return home
}

// The v4 backfill's mapping anchors must start with the global session dir and
// fold duplicate catalog targets: blank paths are skipped, and two spellings of
// one directory (trailing separator / different case) count once.
func TestV4BackfillV3DirsDedupsFoldedPathsAndSkipsBlanks(t *testing.T) {
	home := isolateSessionMigrationState(t)
	global := filepath.Join(home, "sessions")
	projA := filepath.Join(home, "projects", "a", "sessions")
	projB := filepath.Join(home, "projects", "b", "sessions")

	got := V4BackfillV3Dirs([]sessioncatalog.DirectoryTarget{
		{Path: "   "},
		{Path: global},
		{Path: projA + string(filepath.Separator)},
		{Path: projA},
		{Path: strings.ToUpper(projA)},
		{Path: projB},
	})

	want := []string{global, filepath.Clean(projA), filepath.Clean(projB)}
	if len(got) != len(want) {
		t.Fatalf("dirs = %q, want %q (global first, duplicates folded)", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("dirs[%d] = %q, want %q (order and cleaned spelling preserved)", i, got[i], want[i])
		}
	}
}

// The v5 importer's "import" is the user-facing route the backfill calls a
// rebuild; every other status passes through untouched.
func TestV5StatusViewMapsImportToRebuild(t *testing.T) {
	if got := v5StatusView("import"); got != "rebuild" {
		t.Fatalf(`v5StatusView("import") = %q, want "rebuild"`, got)
	}
	for _, status := range []string{"skip", "conflict", "fail", "imported", ""} {
		if got := v5StatusView(status); got != status {
			t.Fatalf("v5StatusView(%q) = %q, want it passed through unchanged", status, got)
		}
	}
}

// A registry workspace root routes onto that project's session dir; a blank
// root is the global scope and answers the global session dir.
func TestDesktopV5TargetResolverRoutesRoots(t *testing.T) {
	isolateSessionMigrationState(t)
	root := filepath.Join(t.TempDir(), "ws")
	resolve := desktopV5TargetResolver()

	got, err := resolve(root)
	if err != nil {
		t.Fatalf("resolve(%q) error: %v", root, err)
	}
	if want := config.ProjectSessionDir(root); got != want {
		t.Fatalf("resolve(%q) = %q, want ProjectSessionDir %q", root, got, want)
	}

	got, err = resolve("  ")
	if err != nil {
		t.Fatalf("resolve(blank) error: %v", err)
	}
	if want := config.SessionDir(); got != want {
		t.Fatalf("resolve(blank) = %q, want global SessionDir %q", got, want)
	}
}

// The default v5 source is the upstream store location: the sibling
// desktop-sessions-v5/by-id next to the fork's session directory.
func TestDefaultV5SourceRootSiblingOfSessionDir(t *testing.T) {
	home := isolateSessionMigrationState(t)
	want := filepath.Join(home, "desktop-sessions-v5", "by-id")
	if got := defaultV5SourceRoot(); got != want {
		t.Fatalf("defaultV5SourceRoot() = %q, want %q", got, want)
	}
	if got := SessionV5StoreLocation(); got != want {
		t.Fatalf("SessionV5StoreLocation() = %q, want the probed default %q", got, want)
	}
}

// Availability follows the store DIRECTORY: absent → unavailable, present →
// available, and a plain file at that path is not a store.
func TestSessionV5StoreAvailableReflectsStoreDirectory(t *testing.T) {
	isolateSessionMigrationState(t)
	store := defaultV5SourceRoot()

	if SessionV5StoreAvailable() {
		t.Fatalf("SessionV5StoreAvailable() = true with no store at %q", store)
	}
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	if !SessionV5StoreAvailable() {
		t.Fatalf("SessionV5StoreAvailable() = false with the store directory present at %q", store)
	}
	if err := os.RemoveAll(store); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if SessionV5StoreAvailable() {
		t.Fatalf("SessionV5StoreAvailable() = true with a FILE at %q", store)
	}
}

// tl1287④: a failed v5 plan must say WHERE it looked before giving up — the
// user-tested gap was a hidden button with no way to learn why.
func TestPlanSessionV5ImportNamesProbedPathOnMissingStore(t *testing.T) {
	isolateSessionMigrationState(t)
	source := defaultV5SourceRoot()

	view, err := PlanSessionV5Import()
	if err == nil {
		t.Fatalf("PlanSessionV5Import() = %+v with no store at %q, want an error", view, source)
	}
	if view != nil {
		t.Fatalf("PlanSessionV5Import() view = %+v alongside the error, want nil", view)
	}
	if want := "cannot open the upstream v5 store at " + source; !strings.Contains(err.Error(), want) {
		t.Fatalf("PlanSessionV5Import() error = %q, want it to name the probed path: %q", err, want)
	}
}

// An empty (but well-formed) store plans as a v5-import over the default
// source with no entries: the view's shared shape must stay stable for the
// panel, which renders both plan kinds with one component.
func TestPlanSessionV5ImportEmptyStoreShape(t *testing.T) {
	home := isolateSessionMigrationState(t)
	source := defaultV5SourceRoot()
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}

	view, err := PlanSessionV5Import()
	if err != nil {
		t.Fatalf("PlanSessionV5Import() error over an empty store: %v", err)
	}
	if view.Kind != "v5-import" {
		t.Fatalf("Kind = %q, want %q", view.Kind, "v5-import")
	}
	if view.SourceRoot != filepath.Join(home, "desktop-sessions-v5", "by-id") {
		t.Fatalf("SourceRoot = %q, want the default v5 source", view.SourceRoot)
	}
	if !view.V5StoreFound {
		t.Fatal("V5StoreFound = false, want true: the plan only exists because the store opened")
	}
	if view.Entries == nil || len(view.Entries) != 0 {
		t.Fatalf("Entries = %#v, want an empty non-nil slice (JSON `[]` for the panel)", view.Entries)
	}
	if view.GeneratedAt.IsZero() {
		t.Fatal("GeneratedAt is zero, want the plan's generation time forwarded")
	}
}
