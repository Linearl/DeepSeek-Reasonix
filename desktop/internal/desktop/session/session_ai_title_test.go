package session

// session_ai_title_test.go — 包143 manage 簇二刷 M3a 随件（破坏即红）。
//
// 钉迁移面实读到的语义：转写构造的轮数/字数上限与空轮丢弃（常量原值 3 / 500），
// 目录预览按运行时键匹配、键为空即无匹配。

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/sessioncatalog"
)

func TestSessionTitleTranscriptBoundsTurnsAndRunes(t *testing.T) {
	// The bounds are the contract; the literals are the pre-migration values.
	if AITitleMaxTurns != 3 || AITitleMaxTurnRunes != 500 {
		t.Fatalf("bounds = (%d, %d), want (3, 500)", AITitleMaxTurns, AITitleMaxTurnRunes)
	}
	long := strings.Repeat("字", AITitleMaxTurnRunes+37)
	got := SessionTitleTranscript([]string{"  first  ", "", long, "fourth", "fifth"})
	want := []string{"first", strings.Repeat("字", AITitleMaxTurnRunes), "fourth"}
	parts := strings.Split(got, "\n\n")
	if len(parts) != len(want) {
		t.Fatalf("transcript has %d turns, want %d: %q", len(parts), len(want), got)
	}
	for i := range want {
		if parts[i] != want[i] {
			t.Fatalf("turn %d = %.60q, want %.60q (trimmed, blank dropped, cut at %d runes, extra turns dropped)",
				i, parts[i], want[i], AITitleMaxTurnRunes)
		}
	}
	if got := SessionTitleTranscript(nil); got != "" {
		t.Fatalf("transcript of no turns = %q, want empty", got)
	}
}

func TestTopicSessionPreviewMatchesByRuntimeKey(t *testing.T) {
	prev := sessionRuntimeKeyFn
	t.Cleanup(func() { sessionRuntimeKeyFn = prev })
	// A key that folds case and separators, like the host's canonical key.
	sessionRuntimeKeyFn = func(path string) string { return strings.ToLower(filepath.ToSlash(filepath.Clean(path))) }
	sessions := []sessioncatalog.SessionRecord{
		{Path: filepath.Join("w", "A.jsonl"), Preview: "  preview A  "},
		{Path: filepath.Join("w", "B.jsonl"), Preview: "preview B"},
	}
	if got := TopicSessionPreview(sessions, filepath.Join("W", "a.jsonl")); got != "preview A" {
		t.Fatalf("preview for the fold-equivalent path = %q, want %q (trimmed)", got, "preview A")
	}
	if got := TopicSessionPreview(sessions, filepath.Join("w", "missing.jsonl")); got != "" {
		t.Fatalf("preview of an unlisted path = %q, want empty", got)
	}
	// Without a host key nothing can match — never a wrong session's preview.
	sessionRuntimeKeyFn = nil
	if got := TopicSessionPreview(sessions, filepath.Join("w", "A.jsonl")); got != "" {
		t.Fatalf("preview with no runtime key = %q, want empty", got)
	}
}
