package main

// tl2535: the root-parameterized desktop listing hook for a NOT-running
// project's /sessions — pins the data plane (ProjectSessionDir), scope
// isolation from the Global entry, and the sidebar 口径 (Running=tab holdings only).

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
)

func TestServePoolSessionsForRootListsProjectSessions(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	projectRoot := t.TempDir()
	if err := addProject(projectRoot, "TL2535 Project"); err != nil {
		t.Fatal(err)
	}
	sessionDir := desktopSessionDir(projectRoot)
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Session A carries a topic title (desktop-naming ladder wins); B has no
	// topic, so its title falls to the SessionPreview excerpt — the same
	// value the project serve's own /sessions derives for the same file.
	now := time.Now()
	pathA := writeTopicSessionWithPrompt(t, sessionDir, "tl2535-a.jsonl", "topic-tl2535-a", "TL2535 topic title", projectRoot, "first question alpha", now.Add(-2*time.Hour))
	pathB := writeTopicSessionWithPrompt(t, sessionDir, "tl2535-b.jsonl", "", "", projectRoot, "second question beta", now)
	// A global-scope session must not bleed into the project list.
	globalDir := desktopSessionDir("")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTopicSessionWithPrompt(t, globalDir, "tl2535-global.jsonl", "topic-tl2535-global", "TL2535 global title", "", "global question", now)

	installSessionCatalogForTest(t, app, sessionDir, "project", projectRoot)
	reconcileSessionCatalogForTest(t, app, globalDir, "global", "")
	if err := syncSessionCatalogMetadata(app, context.Background(), app.sessionCatalog.Load()); err != nil {
		t.Fatalf("sync session catalog metadata: %v", err)
	}

	// The consistency anchor with the project serve's own list: the serve
	// derives its preview-title from agent.SessionPreview on this transcript.
	previewFirst, previewTurns := agent.SessionPreview(pathB)
	if previewTurns != 1 {
		t.Fatalf("setup: SessionPreview = %d turns, want 1", previewTurns)
	}
	wantB := previewFirst
	if r := []rune(wantB); len(r) > 50 {
		wantB = string(r[:47]) + "..."
	}

	entries, err := app.servePoolSessionsForRoot(projectRoot)
	if err != nil {
		t.Fatalf("servePoolSessionsForRoot: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %+v, want exactly the two project sessions (no global bleed)", entries)
	}
	// Catalog order is last-activity DESC: B (now) before A (now-2h) — the
	// same newest-first reading the desktop sidebar shows for this project.
	if entries[0].Name != "tl2535-b" || entries[1].Name != "tl2535-a" {
		t.Fatalf("order = %s,%s; want tl2535-b (newest activity) first, tl2535-a second",
			entries[0].Name, entries[1].Name)
	}
	byName := map[string]int{}
	for i, e := range entries {
		byName[e.Name] = i
	}
	a, b := entries[byName["tl2535-a"]], entries[byName["tl2535-b"]]
	if a.Path != pathA || b.Path != pathB {
		t.Fatalf("paths = %q,%q; want %q,%q (the canonical ProjectSessionDir paths)", a.Path, b.Path, pathA, pathB)
	}
	if a.Title != "TL2535 topic title" {
		t.Fatalf("session A title = %q, want the topic title (desktop naming 口径)", a.Title)
	}
	if b.Title != wantB {
		t.Fatalf("session B title = %q, want the preview-derived title %q (matches the serve's fallback ladder)", b.Title, wantB)
	}
	for _, e := range entries {
		// Stopped project 口径: no desktop tabs hold these sessions, so
		// neither Running (desktop tab holdings — never the stale on-disk
		// lease markers a dead serve may have left) nor Current may be set.
		if e.Running || e.Current {
			t.Fatalf("session %s running=%v current=%v; want both false for a stopped project with no desktop tabs", e.Name, e.Running, e.Current)
		}
		if e.Turns <= 0 {
			t.Fatalf("session %s turns = %d, want the transcript-derived count (tl2474 P2 fill)", e.Name, e.Turns)
		}
		if e.MtimeMilli <= 0 {
			t.Fatalf("session %s mtimeMilli = %d, want the catalog activity time", e.Name, e.MtimeMilli)
		}
		if !strings.HasPrefix(e.Path, sessionDir) {
			t.Fatalf("session %s path %q outside the project session dir %q", e.Name, e.Path, sessionDir)
		}
	}

	// Scope isolation (tl2535 judgment point 5): the Global virtual entry
	// still lists exactly its own scope — the real-project hook and the
	// global entry read different directories through the same method.
	globals, err := app.globalServePoolSessions()
	if err != nil {
		t.Fatalf("globalServePoolSessions: %v", err)
	}
	if len(globals) != 1 || globals[0].Name != "tl2535-global" {
		t.Fatalf("global entries = %+v, want exactly the one global session (no project bleed)", globals)
	}
}
