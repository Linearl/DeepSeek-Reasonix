package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"reasonix/internal/provider"
)

// Verify that each cold page's opaque cursor can be retained and replayed
// independently, and that rewriting the session fences every old cursor.
func TestHistorySliceColdPageCursorsRemainReplayableUntilRewrite(t *testing.T) {
	app := historySliceTestApp(t)
	dir := desktopSessionDir("")
	var messages []provider.Message
	for turn := range 80 {
		messages = append(messages,
			historySliceUser(turn, "same question"),
			historySliceAssistant(turn, fmt.Sprintf("answer-%03d", turn+1)),
		)
	}
	session, path := saveHistorySliceSession(t, dir, "reversible.jsonl", messages)
	tab := &WorkspaceTab{ID: "cold", Scope: "global", Ready: true, SessionPath: path, DisabledMCP: map[string]ServerView{}}
	app.tabs = map[string]*WorkspaceTab{tab.ID: tab}
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID

	// Discover all opaque page boundaries from the real no-controller cold path.
	var pages []HistorySlice
	cursor := ""
	for len(pages) < 100 {
		page := app.HistorySliceForTab(tab.ID, HistorySliceRequest{Cursor: cursor, Turns: 1})
		if page.Error != "" || page.Stale || len(page.Entries) == 0 {
			t.Fatalf("cold page %d failed: error=%q stale=%v entries=%d", len(pages), page.Error, page.Stale, len(page.Entries))
		}
		pages = append(pages, page)
		if !page.HasOlder {
			break
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			t.Fatalf("cold page %d did not advance opaque cursor", len(pages)-1)
		}
		cursor = page.NextCursor
	}
	if len(pages) != 80 {
		t.Fatalf("cold page count = %d, want 80", len(pages))
	}
	// Cold arbitrary access: start with the saved cursor at page 40, visit
	// pages 39 and 41, then revisit 80. Compare every entry and its content.
	for _, n := range []int{39, 38, 40, 0, 78, 39} {
		want := pages[n+1]
		got := app.HistorySliceForTab(tab.ID, HistorySliceRequest{Cursor: pages[n].NextCursor, Turns: 1})
		if got.Stale || !reflect.DeepEqual(got.Entries, want.Entries) {
			t.Fatalf("replay saved cursor from page %d mismatch: stale=%v got=%d want=%d", n, got.Stale, len(got.Entries), len(want.Entries))
		}
	}
	// Prompts are identical but entry identity is unique and pagination retains
	// deterministic order without duplicate entry IDs.
	seen := map[string]bool{}
	for _, page := range pages {
		for _, entry := range page.Entries {
			if seen[entry.EntryID] {
				t.Fatalf("duplicate entry ID %q across cold pages", entry.EntryID)
			}
			seen[entry.EntryID] = true
		}
	}
	if len(seen) != 160 {
		t.Fatalf("unique entries=%d, want 160", len(seen))
	}

	// A session rewrite invalidates a previously captured cursor.
	session.Rewrite(messages[:20], "tl2314 rewrite")
	if err := session.Save(path); err != nil {
		t.Fatal(err)
	}
	waitHistoryIndexRebuilds(t, app)
	stale := app.HistorySliceForTab(tab.ID, HistorySliceRequest{Cursor: pages[40].NextCursor, Turns: 1})
	if !stale.Stale {
		t.Fatal("cursor from before rewrite must be rejected as stale")
	}
	if _, err := os.Stat(filepath.Join(dir, "reversible.jsonl")); err != nil {
		t.Fatalf("session file disappeared: %v", err)
	}
}
