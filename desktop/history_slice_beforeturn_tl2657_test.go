package main

// tl2657 跨页直达的后端钉：BeforeTurn 把页窗口上界收缩到目标问——一次请求
// 切出目标邻域，不再线性补读；身份校验与预算复用既有机制，续读语义不变。

import (
	"fmt"
	"testing"

	"reasonix/internal/provider"
)

// beforeTurnFixture builds a 1-user+1-assistant session with total turns.
func beforeTurnFixture(t *testing.T, total int) (*App, string) {
	t.Helper()
	app := historySliceTestApp(t)
	dir := t.TempDir()
	msgs := []provider.Message{{Role: provider.RoleSystem, Content: "sys"}}
	for i := range total {
		msgs = append(msgs, historySliceUser(i, fmt.Sprintf("question-%d", i)), historySliceAssistant(i, fmt.Sprintf("answer-%d", i)))
	}
	sess, path := saveHistorySliceSession(t, dir, "before-turn.jsonl", msgs)
	newLiveHistoryTab(t, app, dir, path, sess)
	return app, path
}

// 一次直达：BeforeTurn=3、预算 2 回合 → 页恰含回合 2–3，终点不超过目标问。
func TestHistorySliceBeforeTurnLandsOnTargetTurn(t *testing.T) {
	app, _ := beforeTurnFixture(t, 60)
	page := app.HistorySliceForTab("test", HistorySliceRequest{Turns: 2, Entries: 100, Bytes: 8 << 20, BeforeTurn: 3})
	if page.Stale {
		t.Fatal("unexpected stale page")
	}
	if page.StartTurn != 2 || page.EndTurn != 3 {
		t.Fatalf("page spans turns %d..%d, want 2..3 (target neighbourhood only)", page.StartTurn, page.EndTurn)
	}
	foundTargetQuestion := false
	for _, e := range page.Entries {
		if e.Turn == 3 && e.Message.Role == "user" && e.Message.Content == "question-2" {
			foundTargetQuestion = true
		}
		if e.Turn > 3 {
			t.Fatalf("entry turn %d leaked past the BeforeTurn cap", e.Turn)
		}
	}
	if !foundTargetQuestion {
		t.Fatal("target turn's user row missing from the direct page")
	}
	// 直达页与末页之间留有空档：EndTurn < TotalTurns 是预期语义（不拼接）。
	if page.EndTurn >= page.TotalTurns {
		t.Fatalf("direct page EndTurn=%d TotalTurns=%d, want a gap", page.EndTurn, page.TotalTurns)
	}
}

// BeforeTurn=0（缺省）保持最新页行为；BeforeTurn 超出总回合数等价最新页。
func TestHistorySliceBeforeTurnZeroAndOvershoot(t *testing.T) {
	app, _ := beforeTurnFixture(t, 12)
	latest := app.HistorySliceForTab("test", HistorySliceRequest{Turns: 3, Entries: 100, Bytes: 8 << 20})
	zero := app.HistorySliceForTab("test", HistorySliceRequest{Turns: 3, Entries: 100, Bytes: 8 << 20, BeforeTurn: 0})
	if zero.StartTurn != latest.StartTurn || zero.EndTurn != latest.EndTurn || len(zero.Entries) != len(latest.Entries) {
		t.Fatalf("BeforeTurn=0 page %d..%d (%d entries) differs from latest %d..%d (%d entries)",
			zero.StartTurn, zero.EndTurn, len(zero.Entries), latest.StartTurn, latest.EndTurn, len(latest.Entries))
	}
	over := app.HistorySliceForTab("test", HistorySliceRequest{Turns: 3, Entries: 100, Bytes: 8 << 20, BeforeTurn: 999})
	if over.StartTurn != latest.StartTurn || over.EndTurn != latest.EndTurn {
		t.Fatalf("overshoot BeforeTurn page %d..%d differs from latest %d..%d", over.StartTurn, over.EndTurn, latest.StartTurn, latest.EndTurn)
	}
}

// 直达页的 NextCursor 继续向老翻页：跳转后可继续向上阅读，页序不重不漏。
func TestHistorySliceBeforeTurnPageContinuesTowardOlder(t *testing.T) {
	app, _ := beforeTurnFixture(t, 40)
	direct := app.HistorySliceForTab("test", HistorySliceRequest{Turns: 4, Entries: 100, Bytes: 8 << 20, BeforeTurn: 10})
	if !direct.HasOlder || direct.NextCursor == "" {
		t.Fatalf("direct page HasOlder=%v cursor=%q, want an older-page entry point", direct.HasOlder, direct.NextCursor)
	}
	older := app.HistorySliceForTab("test", HistorySliceRequest{Turns: 4, Entries: 100, Bytes: 8 << 20, Cursor: direct.NextCursor})
	if older.Stale {
		t.Fatal("continuing from a direct page must not be stale")
	}
	if older.EndTurn >= direct.StartTurn {
		t.Fatalf("continuation EndTurn=%d overlaps direct StartTurn=%d", older.EndTurn, direct.StartTurn)
	}
	// 直达页 = turns 7..10（目标邻域），续页从其页首（turn 6 末）继续向老。
	if older.StartTurn != 3 || older.EndTurn != 6 {
		t.Fatalf("continuation spans %d..%d, want 3..6", older.StartTurn, older.EndTurn)
	}
}

// 事件格式路径（legacy event rows）同样按 BeforeTurn 收缩窗口。
func TestHistorySliceEventRowsBeforeTurn(t *testing.T) {
	rows := []HistoryMessage{}
	for i := range 20 {
		rows = append(rows,
			HistoryMessage{Role: "user", Content: fmt.Sprintf("question-%d", i)},
			HistoryMessage{Role: "assistant", Content: fmt.Sprintf("answer-%d", i)},
		)
	}
	src := &historySliceSource{sessionID: "event-rows", digest: "event-digest"}
	page := pageHistoryEventRows(src, rows, HistorySliceRequest{Turns: 2, Entries: 100, Bytes: 8 << 20, BeforeTurn: 5})
	if page.StartTurn != 4 || page.EndTurn != 5 {
		t.Fatalf("event page spans %d..%d, want 4..5", page.StartTurn, page.EndTurn)
	}
	if page.TotalTurns != 20 {
		t.Fatalf("event page TotalTurns=%d, want 20", page.TotalTurns)
	}
	if !page.HasOlder || page.NextCursor == "" {
		t.Fatalf("event page HasOlder=%v cursor=%q", page.HasOlder, page.NextCursor)
	}
}

// 事件格式路径的直达页可继续向老翻页（空档保留，不拼接）。
func TestHistorySliceEventRowsBeforeTurnContinues(t *testing.T) {
	rows := []HistoryMessage{}
	for i := range 20 {
		rows = append(rows,
			HistoryMessage{Role: "user", Content: fmt.Sprintf("question-%d", i)},
			HistoryMessage{Role: "assistant", Content: fmt.Sprintf("answer-%d", i)},
		)
	}
	src := &historySliceSource{sessionID: "event-rows-cont", digest: "event-digest"}
	direct := pageHistoryEventRows(src, rows, HistorySliceRequest{Turns: 2, Entries: 100, Bytes: 8 << 20, BeforeTurn: 5})
	cont := pageHistoryEventRows(src, rows, HistorySliceRequest{Turns: 2, Entries: 100, Bytes: 8 << 20, Cursor: direct.NextCursor})
	if cont.Stale {
		t.Fatal("event continuation unexpectedly stale")
	}
	if cont.EndTurn >= direct.StartTurn {
		t.Fatalf("event continuation EndTurn=%d overlaps direct StartTurn=%d", cont.EndTurn, direct.StartTurn)
	}
}
