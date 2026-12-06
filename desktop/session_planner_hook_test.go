package main

// 迁移说明（tl2011 S2）：驱动 tabRecordSessionPlannerDisplayForTurn hook 装配链
// （main init 装配，包内裸测试无宿主），故留 main 包。

import (
	"path/filepath"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
)

func TestRecordSessionPlannerDisplayForTurnIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	first := []tabcore.HistoryMessage{{Role: "assistant", Content: "partial"}}
	final := []tabcore.HistoryMessage{{Role: "assistant", Content: "recovered partial"}, {Role: "notice", Content: "interrupted"}}
	if err := tabRecordSessionPlannerDisplayForTurn(dir, path, "turn-1", "prompt", first); err != nil {
		t.Fatalf("record first projection: %v", err)
	}
	if err := tabRecordSessionPlannerDisplayForTurn(dir, path, "turn-1", "prompt", final); err != nil {
		t.Fatalf("upsert recovered projection: %v", err)
	}

	got := SessionPlannerDisplayTurns(dir, path)
	if len(got) != 1 || got[0].TurnID != "turn-1" || len(got[0].Messages) != 2 || got[0].Messages[0].Content != "recovered partial" {
		t.Fatalf("turn-id upsert = %+v, want one updated projection", got)
	}
}
