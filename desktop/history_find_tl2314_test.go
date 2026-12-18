package main

import (
	"fmt"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

func TestTL2314SearchOlderPage(t *testing.T) {
	app := historySliceTestApp(t)
	tab := newColdHistoryTab(t, app)
	var msgs []provider.Message
	for i := 1; i <= 80; i++ {
		answer := fmt.Sprintf("第%d轮 unique answer", i)
		if i == 42 {
			answer += strings.Repeat("很", 30000)
		}
		msgs = append(msgs, historySliceUser(i, "same question"), historySliceAssistant(i, answer))
	}
	sess, path := saveHistorySliceSession(t, tabSessionDir(tab), "earlier.jsonl", msgs)
	tab.SessionPath = path
	latest := app.HistorySliceForTab(tab.ID, HistorySliceRequest{Turns: 10})
	if latest.Stale || latest.Error != "" || latest.StartTurn != 71 || latest.NextCursor == "" {
		t.Fatal("latest page did not start at 71")
	}
	cursor := latest.NextCursor
	seen := map[string]bool{}
	partial := false
	for i := 0; i < 100; i++ {
		p := app.FindHistoryPageForTab(tab.ID, cursor, " SAME QUESTION ")
		if p.Stale || p.Error != "" {
			t.Fatalf("scan failed: %+v", p)
		}
		partial = partial || p.Partial
		for _, hit := range p.Hits {
			if hit.EntryID == "" || seen[hit.EntryID] || hit.Turn < 1 || hit.Turn > 70 || hit.Snippet != "same question" {
				t.Fatalf("unexpected hit: %+v", hit)
			}
			seen[hit.EntryID] = true
		}
		if !p.HasOlder {
			break
		}
		if p.NextCursor == "" || p.NextCursor == cursor {
			t.Fatal("non advancing cursor")
		}
		cursor = p.NextCursor
	}
	if len(seen) != 70 || !partial {
		t.Fatalf("older prompts %d/70, partial=%t", len(seen), partial)
	}
	hit := app.FindHistoryPageForTab(tab.ID, latest.NextCursor, "第50轮")
	if len(hit.Hits) != 1 || hit.Hits[0].Turn != 50 || !strings.Contains(hit.Hits[0].Snippet, "第50轮") {
		t.Fatalf("wrong target: %+v", hit)
	}
	for _, bad := range []string{"", "invalid", encodeHistorySliceCursor(historySliceCursor{V: 2, Before: 0})} {
		got := app.FindHistoryPageForTab(tab.ID, bad, "same")
		if !got.Stale || len(got.Hits) > 0 {
			t.Fatal("bad cursor read the tail")
		}
	}
	if got := app.FindHistoryPageForTab("missing", latest.NextCursor, "same"); len(got.Hits) != 0 || (!got.Stale && got.Error == "") {
		t.Fatal("unavailable tab was treated as a valid empty result")
	}
	sess.Rewrite(msgs[:10], "rewrite")
	if err := sess.Save(path); err != nil {
		t.Fatal(err)
	}
	waitHistoryIndexRebuilds(t, app)
	if got := app.FindHistoryPageForTab(tab.ID, latest.NextCursor, "same"); !got.Stale || len(got.Hits) > 0 {
		t.Fatal("rewrite must invalidate earlier hits")
	}
}
