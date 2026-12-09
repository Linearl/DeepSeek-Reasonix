package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2127：压缩失败现场的 unsaved-dump 转储不得泄漏进会话列表。
//
// 现场（20261209 06:49 用户截图）：16 段分段压缩整轮作废（stale 风暴，
// errCompressStaleContext）后，快照拒绝止损转储把内存转录倾倒为
// unsaved-*.unsaved-dump.jsonl；目录扫描面把它当主转录收养成
// legacy_unsaved-* 独立条目，两个「[跨会话消息]来自 contact…」泄漏进
// Global 会话列表（223606=5555 条含 785 处 stale、223825=1095 条含 69 处
// stale）。转储是诊断旁路不是会话：列表收录面（ListSessionOrder/
// ListSessions——会话列表、resume picker、desktop 迁移收养的共同上游）
// 必须不出现 dump 行；文件本身保留在盘上供事后取证，清理候用户拍板。
//
// 破坏即红对偶：去掉 store.IsSessionTranscriptName 对
// store.SessionUnsavedDumpSuffix 的显式排除 → 本用例红（dump 行回归列表，
// 即恢复收录逻辑）。

// writeTL2127Dump writes a field-shaped unsaved-dump transcript (555-message
// body keeps the dump non-empty so legacy listing projection rules that drop
// empty rows cannot mask the classification regression).
func writeTL2127Dump(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	var b strings.Builder
	for i := 0; i < 555; i++ {
		line, err := json.Marshal(provider.Message{Role: provider.RoleUser, Content: "cross-session message body"})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestTL2127UnsavedDumpNeverEntersSessionList pins the listing filter: dump
// files (bare and adopted-with-meta shapes) never surface in any listing
// projection, while the regular session beside them keeps listing normally,
// and the dump files stay on disk (隐藏区语义：用户看不到但文件保留).
func TestTL2127UnsavedDumpNeverEntersSessionList(t *testing.T) {
	dir := t.TempDir()
	dumpBare := writeTL2127Dump(t, dir, "unsaved-mimo-v2.6-flash-20261208T223606"+store.SessionUnsavedDumpSuffix)
	dumpAdopted := writeTL2127Dump(t, dir, "unsaved-mimo-v2.6-flash-20261208T223825"+store.SessionUnsavedDumpSuffix)
	// 已收养形态：现场两个泄漏条目的 meta 已带 legacy_unsaved-* topic id，
	// 列表过滤必须同时压住这一形态（否则既有条目在重扫面复活）。
	if err := SaveBranchMetaPreserveUpdated(dumpAdopted, BranchMeta{
		ID:      BranchID(dumpAdopted),
		TopicID: "legacy_unsaved-mimo-v2_6-flash-20261208T223825_unsaved-dump_abc123",
	}); err != nil {
		t.Fatal(err)
	}
	regular := filepath.Join(dir, "real-conversation.jsonl")
	s := NewSession("")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "a real conversation"})
	if err := s.Save(regular); err != nil {
		t.Fatal(err)
	}

	ordered, err := ListSessionOrder(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ordered) != 1 || ordered[0].Path != regular {
		t.Fatalf("ListSessionOrder = %+v, want only the real conversation (dump rows must not appear)", ordered)
	}

	listed, err := ListSessions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Path != regular {
		t.Fatalf("ListSessions = %+v, want only the real conversation", listed)
	}

	metadata, err := ListSessionsMetadataOnly(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(metadata) != 1 || metadata[0].Path != regular {
		t.Fatalf("ListSessionsMetadataOnly = %+v, want only the real conversation", metadata)
	}

	// 隐藏区语义：文件保留（诊断旁路取证能力不动）。
	for _, dump := range []string{dumpBare, dumpAdopted} {
		if _, err := os.Stat(dump); err != nil {
			t.Fatalf("dump %s must stay on disk: %v", filepath.Base(dump), err)
		}
	}
}

// TestTL2127FreshDumpKeepsRegularSessionListingFresh pins the no-regression
// face: a directory whose only dump activity is a fresh dump beside an
// already-indexed session keeps listing that session with its recorded
// projection (the exclusion must not degrade the real row's projection).
func TestTL2127FreshDumpKeepsRegularSessionListingFresh(t *testing.T) {
	dir := t.TempDir()
	regular := filepath.Join(dir, "keeper.jsonl")
	s := NewSession("")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "keeper preview"})
	if err := s.Save(regular); err != nil {
		t.Fatal(err)
	}
	if err := SaveBranchMetaPreserveUpdated(regular, BranchMeta{
		TopicID:       "topic-keeper",
		TopicTitle:    "Keeper",
		Preview:       "keeper preview",
		Turns:         1,
		SchemaVersion: BranchMetaCountsVersion,
	}); err != nil {
		t.Fatal(err)
	}
	writeTL2127Dump(t, dir, "unsaved-mimo-v2.6-flash-20261209T064900"+store.SessionUnsavedDumpSuffix)
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "unsaved-mimo-v2.6-flash-20261209T064900"+store.SessionUnsavedDumpSuffix), future, future); err != nil {
		t.Fatal(err)
	}

	listed, err := ListSessions(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].Path != regular || listed[0].TopicID != "topic-keeper" {
		t.Fatalf("ListSessions = %+v, want the keeper session with its recorded topic id", listed)
	}
}
