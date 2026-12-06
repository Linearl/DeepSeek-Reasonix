package session

// session_display_label_chain_test.go — 包143 manage 簇二刷 M3c 随件（破坏即红）。
//
// 标签链只经 SessionLabelHost 端口取三个宿主值：本件用假宿主钉候选顺序与
// 「何时才问宿主」——路径为空直接回话题标签且不碰宿主；有时间戳标签就不取默认标题；
// 什么都没有才取本地化默认；恢复命名的文件追加「已恢复」标记。
// 根包 session_display_label_test.go 的三条端到端用例经适配器+真实 App 覆盖 locale 分支。

import (
	"path/filepath"
	"strings"
	"testing"
)

type fakeLabelHost struct{ calls int }

func (f *fakeLabelHost) TopicTitleFromText(text string) string {
	f.calls++
	return "normalized:" + text
}

func (f *fakeLabelHost) LocalizedDefaultTopicTitle() string {
	f.calls++
	return "default-title"
}

func (f *fakeLabelHost) RecoveredSessionLabelSuffix() string {
	f.calls++
	return "（已恢复）"
}

var _ SessionLabelHost = (*fakeLabelHost)(nil)

func TestSessionDisplayLabelForPathChainEndsAtHostDefaults(t *testing.T) {
	dir := t.TempDir()
	host := &fakeLabelHost{}

	// No session file: the row's own topic label is the answer (trimmed),
	// and the host is not consulted at all.
	if got := SessionDisplayLabelForPath(host, "  ", " 会话主题 "); got != "会话主题" {
		t.Fatalf("label for an empty path = %q, want the row's topic label", got)
	}
	if host.calls != 0 {
		t.Fatalf("host consulted %d times for an empty path, want 0", host.calls)
	}

	// A stamped transcript name with no titles and no sidecar: the time label
	// carved from the name, still without the host.
	stamped := filepath.Join(dir, "20261031-220415.123-mimo-token-plan-mimo-v2.6-flash.jsonl")
	if got := SessionDisplayLabelForPath(host, stamped, "话题标签"); got != "20261031 22:04" {
		t.Fatalf("label for a stamped name = %q, want %q (time label outranks the topic label)", got, "20261031 22:04")
	}
	if host.calls != 0 {
		t.Fatalf("host consulted %d times for a stamped name, want 0", host.calls)
	}

	// No stamp, no titles: only now the localized default.
	if got := SessionDisplayLabelForPath(host, filepath.Join(dir, "plain.jsonl"), "话题标签"); got != "话题标签" {
		t.Fatalf("label = %q, want the topic label (the last candidate before the default)", got)
	}
	if got := SessionDisplayLabelForPath(host, filepath.Join(dir, "plain.jsonl"), ""); got != "default-title" {
		t.Fatalf("label with nothing in hand = %q, want the localized default", got)
	}

	// A recovery-named file (name copied from the root end-to-end test) adds
	// the localized marker on top of its own label, so sibling rows of one
	// conversation stay tellable apart (tl1330).
	recovery := filepath.Join(dir, "20261031-220415.123-mimo-token-plan-mimo-v2.6-flash-recovery-7503ae1e8c61e196.jsonl")
	got := SessionDisplayLabelForPath(host, recovery, "")
	if !strings.HasPrefix(got, "20261031 22:04") || !strings.HasSuffix(got, "（已恢复）") {
		t.Fatalf("label for a recovery-named file = %q, want its own label plus the recovered marker", got)
	}
}
