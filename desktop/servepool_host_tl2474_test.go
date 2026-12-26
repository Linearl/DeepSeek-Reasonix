// tl2474 P2: GC showed "0 轮" for every session under the Global group while the
// same sessions showed real counts under their projects. The serve list endpoints
// never ship a bare zero (they recompute SessionPreview per row), but the gateway's
// virtual Global listing is wired from the desktop session catalog, whose rows can
// sit at Turns=0/TurnsState=unknown (startup indexing, repair pending) — and with
// `turns,omitempty` that zero became GC's "0 轮". This test pins the fill: a
// 3-user-turn transcript whose catalog row carries Turns=0 must list with the same
// count the serve endpoints compute (agent.SessionPreview — three-path consistency).
package main

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
)

func TestGlobalServePoolSessionsFillsTurnsFromTranscript(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()
	globalDir := desktopSessionDir("")
	if err := os.MkdirAll(globalDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Three user turns, user-only transcript (the exact line shape
	// writeTopicSessionWithPrompt writes — proven decodeable).
	path := filepath.Join(globalDir, "tl2474-turns.jsonl")
	var b strings.Builder
	for i := 0; i < 3; i++ {
		b.WriteString(`{"role":"user","content":"tl2474 question ` + strconv.Itoa(i) + `"}` + "\n")
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := agent.SaveBranchMetaPreserveUpdated(path, agent.BranchMeta{
		CreatedAt:  now.Add(-time.Minute),
		UpdatedAt:  now,
		Scope:      "global",
		TopicID:    "topic-tl2474",
		TopicTitle: "TL2474 turns",
	}); err != nil {
		t.Fatal(err)
	}

	// DisableRepair (the test harness default) keeps the catalog row at
	// Turns=0/TurnsState=unknown — the production shape GC saw (startup
	// indexing window, repair not yet applied).
	installSessionCatalogForTest(t, app, globalDir, "global", "")
	if err := syncSessionCatalogMetadata(app, context.Background(), app.sessionCatalog.Load()); err != nil {
		t.Fatalf("sync session catalog metadata: %v", err)
	}

	// The consistency anchor: what /sessions and /projects fill for this
	// transcript is SessionPreview's count — that exact number is the only
	// acceptable wire value for the gateway Global list too.
	_, wantTurns := agent.SessionPreview(path)
	if wantTurns != 3 {
		t.Fatalf("setup: SessionPreview = %d turns, want 3 — the transcript fixture stopped counting user turns", wantTurns)
	}

	entries, err := app.globalServePoolSessions()
	if err != nil {
		t.Fatalf("globalServePoolSessions: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("globalServePoolSessions = %+v, want exactly the one fixture session", entries)
	}
	got := entries[0]
	if got.Name != "tl2474-turns" {
		t.Fatalf("session name = %q, want tl2474-turns", got.Name)
	}
	if got.Turns != wantTurns {
		t.Fatalf("gateway global session turns = %d, want %d (SessionPreview fill missing — GC renders 0 轮 while /sessions shows the real count)", got.Turns, wantTurns)
	}
}
