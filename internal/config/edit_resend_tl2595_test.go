package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl2595（2026-12-29 用户指定，宪法 D13 退役）：「运行中编辑重发」实验退役——
// 回合运行中不允许从历史用户消息中止并回溯重发，实验键 experimental_edit_resend
// 整键消亡（tl2594 同款退役钉）。本文件是 Go 配置面的退役钉，任一面回潮即红：
//   - 键消亡：AgentConfig 不再有该字段，渲染面不再输出该键，setter 不存在；
//   - deprecated 承接：存量手写键落在 config_key_warn 清单，加载 WARN 不阻断；
//   - 旧值不敏感：旧 true / 旧 false 都按关闭语义（运行中编辑恒拒绝），缺省、
//     相邻键读数一致；
//   - 保存掉行：带旧键的配置重新渲染后不再写出该键；
//   - 表A/批量面清账：labFeatureTiers / labBulkSetters 均无 editResend 残留。
//
// TestEditResendKeyExtinct pins 键消亡 + setter 消亡 + 渲染面不输出。
func TestEditResendKeyExtinct(t *testing.T) {
	if _, ok := reflect.TypeFor[AgentConfig]().FieldByName("ExperimentalEditResend"); ok {
		t.Fatal("ExperimentalEditResend must be gone from the agent struct (tl2595 运行中编辑重发退役)")
	}
	if _, ok := reflect.TypeFor[Config]().MethodByName("SetExperimentalEditResend"); ok {
		t.Fatal("Config.SetExperimentalEditResend must be gone (tl2595：实验退役，无 setter 可调)")
	}
	out := RenderTOML(Default())
	if strings.Contains(out, "experimental_edit_resend") {
		t.Fatalf("render face must not emit the retired key:\n%s", indexOfLine(out, "experimental_edit_resend"))
	}
}

// TestEditResendLegacyKeyWarned pins deprecated 承接：存量手写键
// agent.experimental_edit_resend 必须落在 deprecatedConfigKeys 清单（WARN 可见
// 不阻断，提示语点名退役任务）。
func TestEditResendLegacyKeyWarned(t *testing.T) {
	reason, ok := deprecatedConfigKeys["agent.experimental_edit_resend"]
	if !ok {
		t.Fatal("agent.experimental_edit_resend must carry a config_key_warn entry (存量手写键承接)")
	}
	if !strings.Contains(reason, "tl2595") {
		t.Fatalf("warn reason must name the retirement task: %s", reason)
	}
}

// TestEditResendLegacyValueLoadsAndLeavesNeighbours pins「旧值按关闭语义」：旧
// true / 旧 false 的手写配置都必须正常加载（不报错、不阻断），且旧值不写入任何
// 真实开关——相邻键（草稿优化 / 平滑跟随 / 分栏）读数与缺省逐项一致；相邻键
// 显式设置时照常读回（其他配置正常加载）。
func TestEditResendLegacyValueLoadsAndLeavesNeighbours(t *testing.T) {
	def := Default()
	for _, flag := range []string{"true", "false"} {
		var got Config
		body := "[agent]\nexperimental_edit_resend = " + flag + "\n"
		if _, err := toml.Decode(body, &got); err != nil {
			t.Fatalf("手写 experimental_edit_resend=%s 残留的 config 必须正常加载（deprecated 承接，WARN 可见不阻断）: %v", flag, err)
		}
		if got.Agent.ExperimentalDraftRewrite != def.Agent.ExperimentalDraftRewrite {
			t.Fatalf("legacy experimental_edit_resend=%s must not touch experimental_draft_rewrite", flag)
		}
		if got.Desktop.ExperimentalSmoothScrollFollow != def.Desktop.ExperimentalSmoothScrollFollow {
			t.Fatalf("legacy experimental_edit_resend=%s must not touch experimental_smooth_scroll_follow", flag)
		}
		if got.Desktop.ExperimentalSplitView != def.Desktop.ExperimentalSplitView {
			t.Fatalf("legacy experimental_edit_resend=%s must not touch experimental_split_view", flag)
		}
	}
	// 其他配置照常加载：旧键与相邻键并存时，相邻键的显式值原样读回。
	var got Config
	body := "[agent]\nexperimental_edit_resend = true\nexperimental_draft_rewrite = true\n[desktop]\nexperimental_smooth_scroll_follow = true\n"
	if _, err := toml.Decode(body, &got); err != nil {
		t.Fatalf("旧键与相邻键并存的 config 必须正常加载: %v", err)
	}
	if !got.Agent.ExperimentalDraftRewrite || !got.Desktop.ExperimentalSmoothScrollFollow {
		t.Fatalf("相邻键显式 true 必须原样读回（其他配置不受旧键影响）: draftRewrite=%v smooth=%v",
			got.Agent.ExperimentalDraftRewrite, got.Desktop.ExperimentalSmoothScrollFollow)
	}
}

// TestEditResendSaveDropsLegacyLine pins「保存其他设置后旧键不再写出」：带旧键
// 的配置经 fixed-key-set 渲染后，输出不含旧键，相邻键原样保留。
func TestEditResendSaveDropsLegacyLine(t *testing.T) {
	var got Config
	body := "[agent]\nexperimental_edit_resend = true\nexperimental_draft_rewrite = true\n"
	if _, err := toml.Decode(body, &got); err != nil {
		t.Fatalf("带旧键的 config 必须正常加载: %v", err)
	}
	out := RenderTOML(&got)
	if strings.Contains(out, "experimental_edit_resend") {
		t.Fatalf("保存（渲染）后旧键必须掉行，实际仍在写出:\n%s", indexOfLine(out, "experimental_edit_resend"))
	}
	if !strings.Contains(out, "experimental_draft_rewrite = true") {
		t.Fatal("保存后相邻键 experimental_draft_rewrite 必须原样保留（其他设置不丢）")
	}
}

// TestEditResendLedgersCleared pins 表A/批量清账：labFeatureTiers 不再收
// experimental_edit_resend/editResend 条目，批量 setter 注册表不再有 editResend
// 面；「旧 true 经批量面恢复开关」这条反例由批量 plan 的负钉直接钉死。
func TestEditResendLedgersCleared(t *testing.T) {
	for i := range labFeatureTiers {
		for _, k := range labFeatureTiers[i].renderKeys {
			if k == "experimental_edit_resend" {
				t.Fatal("labFeatureTiers must drop the experimental_edit_resend render key (键消亡清账)")
			}
		}
		if labFeatureTiers[i].id == "editResend" {
			t.Fatal("labFeatureTiers must drop the editResend entry (键消亡清账)")
		}
	}
	if _, bulkable := labBulkSetters["editResend"]; bulkable {
		t.Fatal("labBulkSetters must drop the editResend entry (运行中编辑恒拒绝，无批量面)")
	}
	if reason, excluded := labBulkExcluded["editResend"]; excluded {
		t.Fatalf("labBulkExcluded must not carry editResend either (键已消亡，不是「保留但不批量」): %s", reason)
	}
	// 「旧 true 经批量恢复开关」反例：批量拨动（推荐档/可选档/稳定档）任何面
	// 都不得再把 editResend 列为目标或跳过项——它没有开关可拨。
	stableIDs := LabStableFeatureIDs()
	for _, scope := range []LabBulkScope{LabBulkScopeStable, LabBulkScopeRecommended, LabBulkScopeOptional} {
		for _, on := range []bool{false, true} {
			p := PlanLabBulk(scope, on, stableIDs, false)
			if planIDs(p)["editResend"] {
				t.Fatalf("bulk %s/on=%v must not target editResend (tl2595 键消亡；旧 true 经批量恢复开关即红)", scope, on)
			}
			for _, skip := range p.Skipped {
				if skip.ID == "editResend" {
					t.Fatalf("bulk %s/on=%v must not list editResend as skipped (键已消亡)", scope, on)
				}
			}
		}
	}
	// 见证人：批量面本身仍在工作（推荐档关仍以 todoSidebar 为目标，防止上面的
	// 负钉因 plan 恒空而假绿）。
	if !planIDs(PlanLabBulk(LabBulkScopeRecommended, false, stableIDs, false))["todoSidebar"] {
		t.Fatal("recommended/off must still target todoSidebar (批量面见证人；plan 为空则上面的负钉是假绿)")
	}
}
