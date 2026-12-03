package agent

import (
	"testing"

	"reasonix/internal/provider"
)

// tl1968 验收矩阵（先写矩阵后落地；修复对象 = migrateLegacyProviderContent）：
//
//	#     验收项                                                                                     钉
//	T1    纯 transient 块 user 消息（<session-context> 整条即全部内容）→ 迁移是值恒等 no-op，          TestTL1968PureTransientBlockMigrationIsAllocationNoop
//	    不得分配新底层数组（loader 按「切片头是否换新」判 dirty；分配即每次 load 假修复，
//	    实证活体 20261130-235409-collab 每日数百条 "transcript repaired on load" pre==post）
//	T2    块外壳内含真实用户文本 → 迁移照常赋 RawContent（值变化允许分配），且第二遍不再分配           TestTL1968WrapperWithUserTextMigratesOnce
//	    （normalize(normalize(x))==normalize(x) 的分配形态：一遍收敛）
//	T3    对偶（破坏即红守卫）：ProviderContent 旧形态必须仍然触发真迁移（新数组 + 字段搬家），        TestTL1968ProviderContentMigrationStillAllocates
//	    防止本修复把「真需要迁移」的判定一刀切没
//	T4    loader 判 dirty 的等价谓词（NormalizeSession + migrate 后切片头比对）对纯块转录必须判干净    TestTL1968LoadRepairDetectorTreatsPureBlockSessionAsClean
//	    （session_load.go 修432 的判定形态的直测）
//
// 机制背景（归因见交付报告）：5 条 <session-context> boot 快照消息以 Content 存盘、
// RawContent 为空；hasLegacyProviderWrapper 命中 → 旧代码无条件分配新数组并给 RawContent
// 赋 UserPreviewText(...)——纯块剥壳后是空串，赋值前后同值；结果值幂等但分配不幂等，
// 每次 load 都被判「repaired」，repairPending 又把每次保存逼成全量重写（append-only 快路径
// 被 save.go/​save_writer_tail.go 的 normalizedDirty 门拦下）。

// tl1968PureSessionContextBlock mirrors the on-disk shape of the collab
// specimen sessions (20261130-235409 / 20260927-020815): a user message whose
// whole content is the boot-time session-context snapshot block.
func tl1968PureSessionContextBlock() string {
	return `<session-context version="1">
This host-generated snapshot carries the current value of each runtime section it lists.
<runtime-section name="current-time">2026-12-03T13:00:00+08:00</runtime-section>
digest=fe3ae4f57e397bee2b250916e71d37539f29db76d
</session-context>`
}

func TestTL1968PureTransientBlockMigrationIsAllocationNoop(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: tl1968PureSessionContextBlock()},
		{Role: provider.RoleUser, Content: "real user turn"},
	}
	got := migrateLegacyProviderContent(msgs)
	if len(got) != len(msgs) {
		t.Fatalf("count changed: %d -> %d", len(msgs), len(got))
	}
	if len(got) > 0 && &got[0] != &msgs[0] {
		t.Fatal("pure transient-block message caused a fresh backing array: loader will flag the transcript repaired on every load (tl1968 root cause)")
	}
	for i := range msgs {
		if got[i].RawContent != msgs[i].RawContent || got[i].Content != msgs[i].Content {
			t.Fatalf("msg %d unexpectedly rewritten: content %q -> %q raw %q -> %q", i, msgs[i].Content, got[i].Content, msgs[i].RawContent, got[i].RawContent)
		}
	}
}

func TestTL1968WrapperWithUserTextMigratesOnce(t *testing.T) {
	content := tl1968PureSessionContextBlock() + "\n帮我把这个会话收个尾"
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: content},
	}
	first := migrateLegacyProviderContent(msgs)
	if len(first) > 0 && &first[0] == &msgs[0] {
		t.Fatal("wrapper with real user text must migrate (value changes); got the input slice unchanged")
	}
	if first[0].RawContent != "帮我把这个会话收个尾" {
		t.Fatalf("RawContent = %q, want the unwrapped user text", first[0].RawContent)
	}
	if first[0].Content != content {
		t.Fatalf("Content must stay provider-visible: got %q", first[0].Content)
	}
	// 分配幂等：第二遍相对自己的输入不再分配（值已收敛）。
	second := migrateLegacyProviderContent(first)
	if len(second) > 0 && &second[0] != &first[0] {
		t.Fatal("second migration pass re-allocated although the value was already migrated")
	}
}

func TestTL1968ProviderContentMigrationStillAllocates(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleUser, Content: "legacy provider bytes", ProviderContent: "wire bytes", RawContent: ""},
	}
	got := migrateLegacyProviderContent(msgs)
	if len(got) > 0 && &got[0] == &msgs[0] {
		t.Fatal("ProviderContent legacy shape must still migrate with a fresh array (guard against over-disabling the migration)")
	}
	if got[0].Content != "wire bytes" || got[0].ProviderContent != "" || got[0].RawContent != "legacy provider bytes" {
		t.Fatalf("migration fields wrong: content=%q provider=%q raw=%q", got[0].Content, got[0].ProviderContent, got[0].RawContent)
	}
}

// TestTL1968LoadRepairDetectorTreatsPureBlockSessionAsClean 复刻
// session_load.go 的 dirty 判定形态（NormalizeSession 后再 migrate，比对切片头），
// 对「系统条 + 纯块 user + 正常 user」转录必须判干净。
func TestTL1968LoadRepairDetectorTreatsPureBlockSessionAsClean(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: tl1968PureSessionContextBlock()},
		{Role: provider.RoleAssistant, Content: "answer"},
		{Role: provider.RoleUser, Content: "next turn"},
	}
	normalized := NormalizeSession(msgs)
	normalized = migrateLegacyProviderContent(normalized)
	if len(normalized) != len(msgs) || (len(msgs) > 0 && &normalized[0] != &msgs[0]) {
		t.Fatal("load-repair detector would mark this session normalizedDirty on every load (tl1968)")
	}
}
