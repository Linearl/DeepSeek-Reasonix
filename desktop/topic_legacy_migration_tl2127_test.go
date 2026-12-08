package main

// tl2127 端到端收录面：压缩失败现场的 unsaved-dump 转储不得被 legacy 迁移
// 收养成独立会话条目。
//
// 现场（20261209 06:49 用户截图）：两个 dump 会话
// topicId=legacy_unsaved-mimo-v2_6_flash-20261208T223825/T223606_unsaved-dump_*
// 以「[跨会话消息]来自 contact…」标题出现在 Global 列表（16 小时+新消息），
// 实为 16 段分段压缩整轮作废（stale 风暴）后快照拒绝止损转储的泄漏——
// dump 文件被目录扫描面当主转录、经 legacySessionTopicID 收养注册进花名册。
//
// 收录链断点已收在 store.IsSessionTranscriptName（面一，d7dcee5751）：
// ListSessionOrder 不再发现 dump 文件，迁移扫描自然看不到。本用例在
// desktop 迁移面钉端到端终态：构造压缩失败现场（裸 dump + 已收养带
// legacy_unsaved meta 两形态）+ 一个正常 legacy 会话，迁移后树与花名册只
// 收正常会话；dump 文件本体保留（清理候用户拍板，不自删）。
//
// 破坏即红对偶：去掉面一的排除（恢复收录逻辑）→ 本用例红（dump 被收养成
// legacy_unsaved 条目，列表出现 dump 行）。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/store"
)

func writeTL2127DumpSession(t *testing.T, dir, stem, prompt string, modTime time.Time) string {
	t.Helper()
	path := filepath.Join(dir, stem+store.SessionUnsavedDumpSuffix)
	var b []byte
	line, err := json.Marshal(map[string]string{"role": "user", "content": prompt})
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, line...)
	b = append(b, '\n')
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("write unsaved dump: %v", err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTL2127UnsavedDumpNeverAdoptedIntoGlobalTopics(t *testing.T) {
	isolateDesktopUserDirs(t)
	dir := config.SessionDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 压缩失败现场两形态（223606 裸转储 / 223825 已被收养带 legacy_unsaved
	// meta 的转储——现场泄漏条目的落盘形态）。
	writeTL2127DumpSession(t, dir, "unsaved-mimo-v2.6-flash-20261208T223606", "cross-session message body", time.Now().Add(-16*time.Hour))
	adopted := writeTL2127DumpSession(t, dir, "unsaved-mimo-v2.6-flash-20261208T223825", "cross-session message body", time.Now().Add(-16*time.Hour))
	if err := agent.SaveBranchMetaPreserveUpdated(adopted, agent.BranchMeta{
		ID:      agent.BranchID(adopted),
		Scope:   "global",
		TopicID: "legacy_unsaved-mimo-v2_6_flash-20261208T223825_unsaved-dump_deadbeef01",
	}); err != nil {
		t.Fatal(err)
	}
	// 同目录的正常会话：列表功能不得回退。
	regular := writeLegacySession(t, dir, "normal-conversation.jsonl", "a normal conversation", time.Now().Add(-time.Hour))

	migrateLegacySessionsIntoGlobalTopics(dir)

	f := loadProjectsFile()
	leaked := []string{}
	for _, topicID := range f.GlobalTopics {
		if len(topicID) > 0 && topicID[0:14] == "legacy_unsaved" {
			leaked = append(leaked, topicID)
		}
	}
	if len(leaked) != 0 {
		t.Fatalf("unsaved-dump transcripts must never be adopted into the session list, leaked topics: %v", leaked)
	}
	if !slices.Contains(f.GlobalTopics, legacySessionTopicID(regular)) {
		t.Fatalf("the normal conversation must still migrate, global topics = %v", f.GlobalTopics)
	}

	// 迁移不得改写 dump 文件本体（meta 收养=泄漏的一部分，两者都必须不发生）。
	if _, err := os.Stat(adopted); err != nil {
		t.Fatalf("the dump file must stay on disk untouched: %v", err)
	}
	if meta, ok, err := agent.LoadBranchMeta(adopted); err != nil || !ok {
		t.Fatalf("load dump meta: ok=%v err=%v", ok, err)
	} else if meta.TopicID != "legacy_unsaved-mimo-v2_6_flash-20261208T223825_unsaved-dump_deadbeef01" {
		t.Fatalf("the pre-existing adopted dump meta must stay untouched, got %+v", meta)
	}
}
