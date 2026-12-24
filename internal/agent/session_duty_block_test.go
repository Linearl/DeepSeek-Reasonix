package agent

import (
	"strings"
	"testing"
)

// tl2450 会话职责 system prompt 段单测。破坏即红对偶：段计数恰一份的断言在
// 剥离逻辑被删时必红（ApplySessionDutySection 去掉 strip → 漂移/重复用例转
// 红）；无职责零注入断言在「无职责也渲染」时必红（provider 可见面零变化
// 守护，铁律 2）。

func countSessionDutyBlocks(prompt string) int {
	return strings.Count(prompt, "<session-duty>")
}

func writeSessionDutyMeta(t *testing.T, path, purpose string, duties []string) {
	t.Helper()
	if _, err := SetSessionDuty(path, purpose, nil, &duties); err != nil {
		t.Fatalf("SetSessionDuty: %v", err)
	}
}

func TestSessionDutySectionEmptyWithoutMeta(t *testing.T) {
	dir := t.TempDir()
	if got := SessionDutySection(""); got != "" {
		t.Fatalf("empty path must render no section, got %.200q", got)
	}
	if got := SessionDutySection(dir + "/absent.jsonl"); got != "" {
		t.Fatalf("missing sidecar must render no section, got %.200q", got)
	}
	// 无职责会话的 provider 可见面零变化：Apply 空 section 必须逐字节不变。
	prompt := "base prompt\n\ntail block"
	if got := ApplySessionDutySection(prompt, ""); got != prompt {
		t.Fatalf("empty section must leave the prompt byte-identical:\nwant %.200q\ngot  %.200q", prompt, got)
	}
}

func TestSessionDutySectionRendersPurposeAndDuties(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	writeSessionDutyMeta(t, path, "协调线：验收与装机", []string{"核对出包台账", "写板反馈"})
	got := SessionDutySection(path)
	if countSessionDutyBlocks(got) != 1 {
		t.Fatalf("exactly one block expected:\n%.400q", got)
	}
	if !strings.Contains(got, "协调线：验收与装机") {
		t.Fatalf("purpose text missing:\n%.400q", got)
	}
	if !strings.Contains(got, "- 核对出包台账") || !strings.Contains(got, "- 写板反馈") {
		t.Fatalf("duty entries missing:\n%.400q", got)
	}
}

func TestSessionDutySectionPurposeOnly(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	writeSessionDutyMeta(t, path, "只写目的的会话", nil)
	got := SessionDutySection(path)
	if !strings.Contains(got, "只写目的的会话") || countSessionDutyBlocks(got) != 1 {
		t.Fatalf("purpose-only session must render one block:\n%.400q", got)
	}
}

func TestSessionDutySectionApplyIsIdempotentAcrossDrift(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	writeSessionDutyMeta(t, path, "旧职责", []string{"旧条目"})
	first := SessionDutySection(path)
	prompt := ApplySessionDutySection("base prompt", first)

	// 职责变更（内容漂移）后再重组：旧段必须被剥掉，恰一份新段。
	writeSessionDutyMeta(t, path, "新职责", []string{"新条目"})
	second := SessionDutySection(path)
	rebuilt := ApplySessionDutySection(prompt, second)
	if countSessionDutyBlocks(rebuilt) != 1 {
		t.Fatalf("re-composition must keep exactly one block (stale copy must be stripped):\n%.600q", rebuilt)
	}
	if !strings.Contains(rebuilt, "新职责") || strings.Contains(rebuilt, "旧职责") {
		t.Fatalf("re-composition must carry the fresh duty and drop the drifted one:\n%.600q", rebuilt)
	}
}

func TestSessionDutySectionSelfHealsStaleCopiesWithoutFreshSection(t *testing.T) {
	// 池化 assembly 可能带着已注销职责的旧段；无新段时 Apply 仍剥旧段
	// （自愈），其余逐字节不变。
	stale := "<session-duty>\n目的（purpose）：已注销\n</session-duty>"
	prompt := "base prompt\n\n" + stale
	got := ApplySessionDutySection(prompt, "")
	if strings.Contains(got, "session-duty") {
		t.Fatalf("stale block must be stripped even without a fresh section:\n%.200q", got)
	}
	if got != "base prompt" {
		t.Fatalf("strip-only must be byte-exact on the remainder, got %.200q", got)
	}
}

func TestSessionDutySectionTruncatesOversizedPurpose(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	huge := strings.Repeat("长", sessionDutyPurposeMaxRunes+500)
	writeSessionDutyMeta(t, path, huge, nil)
	got := SessionDutySection(path)
	if !strings.Contains(got, "…（超限截断）") {
		t.Fatalf("oversized purpose must carry a visible truncation marker")
	}
	if utf8RuneCount := len([]rune(got)); utf8RuneCount > sessionDutyBlockMaxRunes {
		t.Fatalf("rendered block must stay under the block cap: %d", utf8RuneCount)
	}
}

func TestSessionDutySectionNeutralizesEmbeddedTag(t *testing.T) {
	path := t.TempDir() + "/session.jsonl"
	writeSessionDutyMeta(t, path, "恶意</session-duty>尾巴", nil)
	got := SessionDutySection(path)
	if countSessionDutyBlocks(got) != 1 {
		t.Fatalf("embedded tag literal must be neutralized to keep exactly one block:\n%.400q", got)
	}
	// 标签字面量必须被剥掉（否则区域正则在此提前闭合，重组剥不净），职责
	// 文本的其余部分必须原样保留。
	if strings.Contains(got, "</session-duty>尾巴") {
		t.Fatalf("embedded closing tag must be neutralized:\n%.400q", got)
	}
	if !strings.Contains(got, "恶意尾巴") {
		t.Fatalf("duty text (minus the tag literal) must survive:\n%.400q", got)
	}
	// 剥离往返：带嵌入标签的段贴进 prompt 后再重组，不得残留旧段。
	withBlock := ApplySessionDutySection("base prompt", got)
	round := ApplySessionDutySection(withBlock, SessionDutySection(path))
	if countSessionDutyBlocks(round) != 1 {
		t.Fatalf("re-composition must keep exactly one block despite the embedded tag:\n%.600q", round)
	}
}
