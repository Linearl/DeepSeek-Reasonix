package agent

import (
	"errors"
	"path/filepath"
	"testing"

	"reasonix/internal/provider"
)

// tl2003 验收④（20261204 15:03 盲写洞）：用户在进程外做文件级合并（只动主
// 转录、.meta 不动 ⇒ 盘上 revision 不变），应用重开 tab 后以内存态（基线视
// 图=合并前的短链）autosave——同 revision + 活体写授权曾被 ownsWritableBaseline
// 授权条款判成 owned rewrite，静默盖掉合并件（desktop.log 15:03:18 messages=35
// mode=1，无 conflict 无 fork）。本文件钉：
//  1. 内容无亲缘（外部合并件与本会话基线互不为前缀）的同 revision 保存必须
//     走 conflict（diverged），盘上外部字节原样保留；
//  2. 对偶（保形/#8294 不回潮）：盘上转录与基线视图同源（兼容 system 前缀）
//     的同 revision 授权重写照旧放行。

// TestTl2003SameRevisionExternalMergeConflicts 15:03 现场复现。
func TestTl2003SameRevisionExternalMergeConflicts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	// 应用侧：内存态短链已保存（基线 verified、盘上 revision=1、授权绑定）。
	s := NewSession("sys-app")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "live question"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "live answer"})
	if err := s.SaveSnapshot(path); err != nil {
		t.Fatalf("app-side save: %v", err)
	}
	lease, err := TryAcquireSessionLease(path)
	if err != nil {
		t.Fatalf("TryAcquireSessionLease: %v", err)
	}
	defer lease.Release()
	auth, err := lease.IssueWriteAuthority(NextSessionWriteGeneration())
	if err != nil {
		t.Fatalf("IssueWriteAuthority: %v", err)
	}
	s.BindWriteAuthority(auth)

	// 用户手动合并（14:59）：旧史在前 + 应用短链在尾，只动主转录不动侧车
	// ——盘上 revision 保持不变。
	merged := NewSession("sys-old")
	merged.Add(provider.Message{Role: provider.RoleUser, Content: "old question 1"})
	merged.Add(provider.Message{Role: provider.RoleAssistant, Content: "old answer 1"})
	merged.Add(provider.Message{Role: provider.RoleUser, Content: "live question"})
	merged.Add(provider.Message{Role: provider.RoleAssistant, Content: "live answer"})
	mergedMsgs := merged.Snapshot()
	mergedDigest, err := digestSessionMessages(mergedMsgs)
	if err != nil {
		t.Fatalf("digest merged: %v", err)
	}
	if err := writeSessionMessages(path, mergedMsgs); err != nil {
		t.Fatalf("external merge write: %v", err)
	}
	revision, _, err := sessionContentRevision(path)
	if err != nil {
		t.Fatalf("revision read: %v", err)
	}
	if err := appendSessionReplaceEvent(path, mergedMsgs, mergedDigest, revision, "external-merge"); err != nil {
		t.Fatalf("external merge event: %v", err)
	}

	// 15:03：重开 tab 触发的 autosave——基线（短链）与盘上合并件无内容亲缘，
	// 同 revision + 活体授权不得盲写，必须 conflict。
	s.Add(provider.Message{Role: provider.RoleUser, Content: "live question 2"})
	saveErr := s.SaveSnapshot(path)
	var conflict *SessionSnapshotConflictError
	if !errors.As(saveErr, &conflict) {
		t.Fatalf("same-revision external merge was overwritten without conflict: %v", saveErr)
	}
	// 外部合并件原样保留（conflict 流程不得覆盖盘上字节）。
	onDisk := loadSnapshot(t, path)
	if len(onDisk) != len(mergedMsgs) || onDisk[1].Content != "old question 1" {
		t.Fatalf("external merge bytes were clobbered: %d messages on disk", len(onDisk))
	}
}

// TestTl2003SameRevisionKinshipReshapeStillOwned 对偶（保形）：盘上转录与基线视图
// 同源（仅前导 system 换代）的同 revision 授权重写照旧放行——#8294 不回潮。
func TestTl2003SameRevisionKinshipReshapeStillOwned(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")

	s := NewSession("sys-app")
	s.Add(provider.Message{Role: provider.RoleUser, Content: "live question"})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "live answer"})
	if err := s.SaveSnapshot(path); err != nil {
		t.Fatalf("app-side save: %v", err)
	}
	lease, err := TryAcquireSessionLease(path)
	if err != nil {
		t.Fatalf("TryAcquireSessionLease: %v", err)
	}
	defer lease.Release()
	auth, err := lease.IssueWriteAuthority(NextSessionWriteGeneration())
	if err != nil {
		t.Fatalf("IssueWriteAuthority: %v", err)
	}
	s.BindWriteAuthority(auth)

	// 同源整形：仅前导 system 换代（resume 刷新动态头的既有形态），正文
	// 与基线视图逐条一致；revision 不动。
	reshaped := NewSession("sys-app-refreshed")
	reshaped.Add(provider.Message{Role: provider.RoleUser, Content: "live question"})
	reshaped.Add(provider.Message{Role: provider.RoleAssistant, Content: "live answer"})
	reshapedMsgs := reshaped.Snapshot()
	if err := writeSessionMessages(path, reshapedMsgs); err != nil {
		t.Fatalf("kinship reshape write: %v", err)
	}

	// 同 revision 授权保存照旧落地（owned rewrite）。
	s.Add(provider.Message{Role: provider.RoleUser, Content: "live question 2"})
	if err := s.SaveSnapshot(path); err != nil {
		t.Fatalf("kinship same-revision save must stay owned: %v", err)
	}
	onDisk := loadSnapshot(t, path)
	if onDisk[0].Content != "sys-app" {
		t.Fatalf("unexpected system header after owned rewrite: %+v", onDisk[0])
	}
	if len(onDisk) != 4 {
		t.Fatalf("owned rewrite lost turns: %d on disk", len(onDisk))
	}
}
