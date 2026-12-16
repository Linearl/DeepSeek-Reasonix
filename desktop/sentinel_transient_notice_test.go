package main

import (
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/session"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/i18n"
)

// tl1923：[sentinel].disabled_rules 告知的 transient（in-memory only）语义
// 在 desktop 持久化面的两条断言——
//  1. display buffer 不收 Transient notice（flushDisplay 因此不落
//     .planner-display sidecar，历史会话重开不再重放）；非 Transient 的普通
//     notice 照收（破坏即红对偶：过滤若误伤全体 notice，本测试先红）；
//  2. sessionPlannerDisplayTurns 读侧剔除 transient 化之前落盘的存量行
//     （禁用告知固定中文文案 + 恢复告知 i18n 三语值 + 新 Code 标识），普通
//     notice 行与引用同文案的 tool 行不受影响。

const sentinelDisabledNoticeTextTl1923 = "Sentinel 硬规则已被配置禁用。"

func TestDisplayBufferSkipsTransientSentinelNotice(t *testing.T) {
	var buffer tabcore.DisplayTurnBuffer
	tabcore.RecordHistoryDisplayEvent(&buffer, event.Event{
		Kind: event.Notice, Level: event.LevelWarn, Transient: true,
		Code:   event.NoticeCodeSentinelDisabledRules,
		Text:   sentinelDisabledNoticeTextTl1923,
		Detail: "disabled: write_system_config",
	})
	tabcore.RecordHistoryDisplayEvent(&buffer, event.Event{
		Kind: event.Notice, Level: event.LevelWarn,
		Text: "ordinary persisted warning",
	})
	got := buffer.Materialize()
	if len(got) != 1 {
		t.Fatalf("messages = %d, want only the ordinary notice: %+v", len(got), got)
	}
	if got[0].Content != "ordinary persisted warning" {
		t.Fatalf("ordinary notice changed: %+v", got[0])
	}
}

func TestSessionPlannerDisplayTurnsFiltersLegacySentinelNotices(t *testing.T) {
	session.ResetPlannerDisplayCacheForTest()
	t.Cleanup(session.ResetPlannerDisplayCacheForTest)

	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "legacy.jsonl")
	legacyTurns := []plannerDisplayTurn{{
		TurnID:   "turn_legacy",
		UserHash: "abc",
		Messages: []HistoryMessage{
			// tl1923 前落盘的存量：禁用告知（发射方硬编码中文，任何语言同值）。
			{Role: "notice", Level: "warn", Content: sentinelDisabledNoticeTextTl1923,
				Detail: "[sentinel].disabled_rules 当前禁用了这些硬底线规则：write_system_config。"},
			// 存量：恢复告知（tl1400 引入，依当时进程语言落盘——三语逐一覆盖）。
			{Role: "notice", Level: "info", Content: i18n.English.SentinelDisabledRulesRestored},
			{Role: "notice", Level: "info", Content: i18n.Chinese.SentinelDisabledRulesRestored},
			{Role: "notice", Level: "info", Content: i18n.ChineseTraditional.SentinelDisabledRulesRestored},
			// 新发射方带 Code 的行（理论上不会再落盘，读侧按 Code 双保险）。
			{Role: "notice", Level: "warn", Code: event.NoticeCodeSentinelDisabledRules, Content: sentinelDisabledNoticeTextTl1923},
			// 不受影响面：普通 notice 行。
			{Role: "notice", Level: "info", Content: "guardian enabled · model=x"},
			// 不受影响面：引用了同文案的 tool 行（过滤必须逐字精确，不得误伤）。
			{Role: "tool", Content: "grep: " + sentinelDisabledNoticeTextTl1923},
		},
	}}
	if err := session.SaveSessionPlannerDisplays(dir, session.SessionPlannerDisplayMap{
		filepath.Base(sessionPath): legacyTurns,
	}); err != nil {
		t.Fatal(err)
	}

	turns := sessionPlannerDisplayTurns(dir, sessionPath)
	if len(turns) != 1 {
		t.Fatalf("turns = %d, want 1 (surviving rows only)", len(turns))
	}
	var contents []string
	for _, msg := range turns[0].Messages {
		contents = append(contents, msg.Role+":"+msg.Content)
	}
	if len(contents) != 2 {
		t.Fatalf("surviving rows = %d (%v), want exactly the ordinary notice and the quoting tool row", len(contents), contents)
	}
	if contents[0] != "notice:guardian enabled · model=x" {
		t.Fatalf("ordinary notice row must survive, got %q", contents[0])
	}
	if contents[1] != "tool:grep: "+sentinelDisabledNoticeTextTl1923 {
		t.Fatalf("tool row quoting the wording must survive, got %q", contents[1])
	}
}

func TestSessionPlannerDisplayTurnsDropsTurnWhenOnlySentinelRowsRemain(t *testing.T) {
	session.ResetPlannerDisplayCacheForTest()
	t.Cleanup(session.ResetPlannerDisplayCacheForTest)

	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "only-sentinel.jsonl")
	if err := session.SaveSessionPlannerDisplays(dir, session.SessionPlannerDisplayMap{
		filepath.Base(sessionPath): []plannerDisplayTurn{{
			TurnID:   "turn_only_sentinel",
			UserHash: "def",
			Messages: []HistoryMessage{
				{Role: "notice", Level: "warn", Content: sentinelDisabledNoticeTextTl1923},
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if turns := sessionPlannerDisplayTurns(dir, sessionPath); len(turns) != 0 {
		t.Fatalf("turn whose only rows are sentinel notices must disappear entirely, got %+v", turns)
	}
	// sidecar 本体不写回（存量处置=读侧隐藏，不碰 filelock 并发面）：文件仍在。
	if _, err := os.Stat(filepath.Join(dir, session.SessionPlannerDisplayFile)); err != nil {
		t.Fatalf("sidecar must be left untouched by the read-side filter: %v", err)
	}
}

// TestSettingsViewExposesSentinelDisabledRules (tl1923 验收 3 后端面) pins the
// read-only settings readback that powers the permanent indicator row: the
// [sentinel].disabled_rules set must reach both settings faces verbatim, and
// editing the config (add/remove an id) must be reflected on the next read —
// the indicator follows the config, there is no separate state to drift.
func TestSettingsViewExposesSentinelDisabledRules(t *testing.T) {
	isolateDesktopUserDirs(t)
	project := robustTempDir(t)

	writeRules := func(rules []string) {
		t.Helper()
		cfg := config.LoadForEdit(config.UserConfigPath())
		if rules == nil {
			cfg.Sentinel.DisabledRules = nil
		} else {
			cfg.Sentinel.DisabledRules = rules
		}
		if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
			t.Fatalf("save config: %v", err)
		}
	}

	app := NewApp()
	app.tabs = map[string]*WorkspaceTab{
		"project": {ID: "project", Scope: "project", WorkspaceRoot: project, Ready: true},
	}
	app.activeTabID = "project"

	writeRules([]string{"write_system_config", "force_push_protected"})
	got := app.Settings().SentinelDisabledRules
	if len(got) != 2 || got[0] != "write_system_config" || got[1] != "force_push_protected" {
		t.Fatalf("Settings().SentinelDisabledRules = %v, want the configured set", got)
	}

	writeRules([]string{"write_system_config"})
	got = app.Settings().SentinelDisabledRules
	if len(got) != 1 || got[0] != "write_system_config" {
		t.Fatalf("after removal SentinelDisabledRules = %v, want the shrunken set", got)
	}

	writeRules(nil)
	if got := app.Settings().SentinelDisabledRules; len(got) != 0 {
		t.Fatalf("after clearing SentinelDisabledRules = %v, want empty (未禁用面)", got)
	}
}
