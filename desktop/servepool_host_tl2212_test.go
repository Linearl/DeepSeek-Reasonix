package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/config"
)

// TestGlobalServePoolSessionsUsesWorkspaceSessionDir is the tl2212 wiring
// proof: the gateway's virtual "global" sessions source must read the
// global-workspace project session dir — the same data plane the desktop
// Global tab lists — not the legacy app-level config.SessionDir() CLI dir
// that holds almost none of the live conversations (the bug answered a
// permanent empty list for GET /p/global/sessions while the desktop showed
// the same project full of sessions).
func TestGlobalServePoolSessionsUsesWorkspaceSessionDir(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	globalDir := desktopSessionDir("")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The two data planes must differ for this test to be meaningful: the
	// legacy dir must not be where the workspace session lands.
	if legacy := config.SessionDir(); legacy != "" && strings.EqualFold(filepath.Clean(legacy), filepath.Clean(globalDir)) {
		t.Fatalf("test setup: workspace dir %q collides with legacy session dir %q", globalDir, legacy)
	}
	// Write the session BEFORE installing the catalog: the install-time
	// reconcile indexes it (the proven order in the topic-title tests).
	// writeTopicSessionWithPrompt with an empty workspaceRoot stamps the
	// BranchMeta scope "global" — the record scope the catalog indexes and
	// the one the desktop Global tab (and this wiring) lists.
	wantPath := writeTopicSessionWithPrompt(t, globalDir, "global-tl2212.jsonl", "topic-tl2212", "TL2212 global topic", "", "hello from tl2212", time.Now())
	installSessionCatalogForTest(t, app, globalDir, "global", "")
	// Topic titles are derived metadata: flush the same metadata sync pass the
	// production catalog machinery runs before listing.
	if err := syncSessionCatalogMetadata(app, context.Background(), app.sessionCatalog.Load()); err != nil {
		t.Fatalf("sync session catalog metadata: %v", err)
	}

	entries, err := app.globalServePoolSessions()
	if err != nil {
		t.Fatalf("globalServePoolSessions: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("globalServePoolSessions = %+v, want exactly the one workspace session", entries)
	}
	got := entries[0]
	if got.Name != "global-tl2212" || got.Path != wantPath {
		t.Fatalf("session entry = %+v, want name global-tl2212 at %q", got, wantPath)
	}
	if got.Title != "TL2212 global topic" {
		t.Fatalf("session title = %q, want TL2212 global topic", got.Title)
	}
	// The listed path lives in the workspace project session dir (the desktop
	// tab data plane) and inside the virtual source's AllowedDir, so
	// resume/history scope checks pass for the same registration.
	if !strings.HasPrefix(got.Path, globalDir) {
		t.Fatalf("session path %q outside the workspace session dir %q", got.Path, globalDir)
	}
	if allowed := desktopSessionDir(""); !strings.EqualFold(filepath.Clean(allowed), filepath.Clean(globalDir)) {
		t.Fatalf("AllowedDir resolution = %q, want the workspace session dir %q", allowed, globalDir)
	}
}
