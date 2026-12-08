package agent

import (
	"testing"

	"reasonix/internal/provider"
)

// tl2103 验收矩阵（先写矩阵后落地；修复对象 = migrateLegacyProviderContent 的
// host-origin 误判 + session_load.go 的 repair 打点风暴）：
//
//	#      验收项                                                                                    钉
//	T1     现场 root cause：host-origin 裸形态（Content=带 transient 包装的 host 指导、RawContent=""）   TestTL2103HostGuidanceRawLessShapeIsNotAMigration
//	      不得触发迁移（零分配零改写）。实证活体 20260927-020815.856309600-collab msg1524：
//	      origin=host 落盘裸形态，append 型保存永不改写历史 → 修复永不落盘 → 每次 load 重修
//	      （desktop.log.1 12:42–12:45 同文件 222 次 repair，1499→1500 循环）
//	T2     对偶（防过度禁用）：user-origin 同形态必须照常迁移（真 legacy 用户轮的修复面不动）           TestTL2103UserTurnRawLessShapeStillMigrates
//	T3     loader 判 dirty 谓词形态（NormalizeSession+migrate 切片头比对）对含 host 裸形态的转录       TestTL2103LoadRepairDetectorTreatsHostShapeAsClean
//	      必须判干净——这是「repaired on load」日志的直接开关
//	T4     幂等证据（tl1969 三项纪律之①）：migrate(migrate(x))==migrate(x)，host 形态两遍全等        TestTL2103MigrationIdempotentOnHostShape
//
// 机制背景（归因见交付报告）：HostGeneratedUserMessage 只设 Content（message_origin.go），
// Session.Add 原样 append 进 event log；log 重放出的视图每次 load 都被 migrate 当 legacy
// 用户轮补 RawContent（值变化→切片头换新→normalizedDirty→repairPending 全量重写保存），
// 而 append-only 保存从不改写历史记录——修复在内存视图里做完就丢，损坏永存。

// tl2103HostGuidanceShape mirrors the incident specimen: host-generated user-role
// guidance (feedback nudge, task-172 T2) wrapped by withTurnPreferences
// (reasoning-language + context-state transient blocks), persisted raw-less
// with Origin=host.
func tl2103HostGuidanceShape() provider.Message {
	content := "<reasoning-language>\n必须使用简体中文\n</reasoning-language>\n\n" +
		"<context-state>上下文 86k/1000k (8%)；压缩进度 85%</context-state>\n\n" +
		"[Feedback inbox nudge task-172 T2]\nThe user just sent a corrective mid-turn message."
	return provider.Message{
		Role:    provider.RoleUser,
		Origin:  provider.MessageOriginHost,
		Content: content,
	}
}

func TestTL2103HostGuidanceRawLessShapeIsNotAMigration(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		tl2103HostGuidanceShape(),
		{Role: provider.RoleAssistant, Content: "answer"},
	}
	got := migrateLegacyProviderContent(msgs)
	if len(got) != len(msgs) {
		t.Fatalf("count changed: %d -> %d", len(msgs), len(got))
	}
	if len(got) > 0 && &got[0] != &msgs[0] {
		t.Fatal("host-origin raw-less guidance caused a fresh backing array: the loader will flag the transcript repaired on every load and the repair can never persist through append-only saves (tl2103 root cause)")
	}
	for i := range msgs {
		if got[i].RawContent != msgs[i].RawContent || got[i].Content != msgs[i].Content {
			t.Fatalf("msg %d unexpectedly rewritten: content %q -> %q raw %q -> %q", i, msgs[i].Content, got[i].Content, msgs[i].RawContent, got[i].RawContent)
		}
	}
}

func TestTL2103UserTurnRawLessShapeStillMigrates(t *testing.T) {
	// Same bytes, but authored by the user (Origin zero = user): the legacy
	// user-turn migration must keep working — guard against over-disabling.
	msg := tl2103HostGuidanceShape()
	msg.Origin = ""
	msgs := []provider.Message{msg}
	got := migrateLegacyProviderContent(msgs)
	if len(got) > 0 && &got[0] == &msgs[0] {
		t.Fatal("user-origin wrapped turn must still migrate (value changes); got the input slice unchanged")
	}
	if got[0].RawContent == "" {
		t.Fatal("user-origin wrapped turn must gain RawContent from the migration")
	}
}

func TestTL2103LoadRepairDetectorTreatsHostShapeAsClean(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		tl2103HostGuidanceShape(),
		{Role: provider.RoleAssistant, Content: "answer"},
		{Role: provider.RoleUser, Content: "next turn"},
	}
	normalized := NormalizeSession(msgs)
	normalized = migrateLegacyProviderContent(normalized)
	if len(normalized) != len(msgs) || (len(msgs) > 0 && &normalized[0] != &msgs[0]) {
		t.Fatal("load-repair detector would mark this session normalizedDirty on every load (tl2103)")
	}
}

func TestTL2103MigrationIdempotentOnHostShape(t *testing.T) {
	msgs := []provider.Message{
		tl2103HostGuidanceShape(),
		// A legacy user turn that DID migrate once: second pass must hold.
		{Role: provider.RoleUser, Origin: provider.MessageOriginUser,
			Content:    "<context-state>上下文 9k/1000k (1%)；压缩进度 9%</context-state>\n\n帮我把这个会话收个尾",
			RawContent: "帮我把这个会话收个尾"},
	}
	first := migrateLegacyProviderContent(msgs)
	second := migrateLegacyProviderContent(first)
	if len(first) != len(second) {
		t.Fatalf("count changed across passes: %d -> %d", len(first), len(second))
	}
	for i := range first {
		if first[i].Content != second[i].Content || first[i].RawContent != second[i].RawContent || first[i].Origin != second[i].Origin {
			t.Fatalf("msg %d not at fixpoint across passes: %+v vs %+v", i, first[i], second[i])
		}
	}
}
