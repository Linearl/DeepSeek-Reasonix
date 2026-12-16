package main

// 迁移说明（tl2011 S2）：驱动 tabs.go 并发读槽原语（readFileWithTimeoutSlots，main
// 侧状态），故留 main 包；域逻辑测试已随包 internal/desktop/session/sessions_test.go。

import (
	"path/filepath"
	"reasonix/desktop/internal/desktop/session"
	"testing"
)

func TestSetSessionTitlePreservesExistingTitlesWhenTimedReadSlotsFull(t *testing.T) {
	dir := t.TempDir()
	if err := session.SaveSessionTitles(dir, map[string]string{"old.jsonl": "Old"}); err != nil {
		t.Fatalf("save old title: %v", err)
	}
	sessionPath := filepath.Join(dir, "new.jsonl")
	release := occupyReadFileWithTimeoutSlots(t)
	if err := session.SetSessionTitle(dir, sessionPath, "New"); err != nil {
		t.Fatalf("SetSessionTitle: %v", err)
	}
	release()

	m := loadSessionTitles(dir)
	if got := m["old.jsonl"]; got != "Old" {
		t.Fatalf("old title = %q, want Old (all titles: %v)", got, m)
	}
	if got := m["new.jsonl"]; got != "New" {
		t.Fatalf("new title = %q, want New (all titles: %v)", got, m)
	}
}
