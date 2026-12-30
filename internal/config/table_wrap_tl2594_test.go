package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl2594（2026-12-29 用户指定，宪法 D13 判据一·稳定功能强制常开）：
// 「表格按栏宽换行」开关退役——对话表格恒按栏宽换行，配置键
// experimental_table_wrap 整键消亡。本文件是 Go 面的退役钉（tl2493 同款），
// 任一面回潮即红：
//   - 键消亡：DesktopConfig 不再有该字段，渲染面不再输出该键；
//   - deprecated 承接：存量手写键落在 config_key_warn 清单，加载 WARN 不阻断；
//   - 旧值不敏感：带旧键 true/false 的配置都正常加载，相邻键读数与缺省一致；
//   - 保存掉行：带旧键的配置重新渲染后不再写出该键；
//   - 批量面清账：表A / 批量 setter / 批量 plan 都不再有 tableWrap——「批量
//     关闭恢复横排」这条反例由 planIDs 的负钉直接钉死。
//
// TestTableWrapKeyExtinct pins 键消亡 + 渲染面不输出。
func TestTableWrapKeyExtinct(t *testing.T) {
	if _, ok := reflect.TypeFor[DesktopConfig]().FieldByName("ExperimentalTableWrap"); ok {
		t.Fatal("ExperimentalTableWrap must be gone from the desktop prefs struct (tl2594 表格换行恒开退役)")
	}
	if _, ok := reflect.TypeFor[Config]().MethodByName("SetExperimentalTableWrap"); ok {
		t.Fatal("Config.SetExperimentalTableWrap must be gone (tl2594：开关退役，无 setter 可调)")
	}
	out := RenderTOML(Default())
	if strings.Contains(out, "experimental_table_wrap") {
		t.Fatalf("render face must not emit the retired key:\n%s", indexOfLine(out, "experimental_table_wrap"))
	}
}

// TestTableWrapLegacyKeyWarned pins deprecated 承接：存量手写键
// desktop.experimental_table_wrap 必须落在 deprecatedConfigKeys 清单（WARN 可见
// 不阻断，提示语点名退役任务）。
func TestTableWrapLegacyKeyWarned(t *testing.T) {
	reason, ok := deprecatedConfigKeys["desktop.experimental_table_wrap"]
	if !ok {
		t.Fatal("desktop.experimental_table_wrap must carry a config_key_warn entry (存量手写键承接)")
	}
	if !strings.Contains(reason, "tl2594") {
		t.Fatalf("warn reason must name the retirement task: %s", reason)
	}
}

// TestTableWrapLegacyValueLoadsAndLeavesNeighbours pins「旧值不再敏感」：带旧键
// true / false 的手写配置都必须正常加载（不报错、不阻断），且旧值不写入任何
// 真实开关——相邻键（对话权限下拉框 / 发送目标下拉框 / 平滑跟随）读数与缺省
// 逐项一致；相邻键显式设置时照常读回（其他配置正常加载）。
func TestTableWrapLegacyValueLoadsAndLeavesNeighbours(t *testing.T) {
	def := Default()
	for _, flag := range []string{"true", "false"} {
		var got Config
		body := "[desktop]\nexperimental_table_wrap = " + flag + "\n"
		if _, err := toml.Decode(body, &got); err != nil {
			t.Fatalf("手写 experimental_table_wrap=%s 残留的 config 必须正常加载（deprecated 承接，WARN 可见不阻断）: %v", flag, err)
		}
		if got.Desktop.ExperimentalApprovalSelect != def.Desktop.ExperimentalApprovalSelect {
			t.Fatalf("legacy experimental_table_wrap=%s must not touch experimental_approval_select", flag)
		}
		if got.Desktop.ExperimentalSendTargetSelect != def.Desktop.ExperimentalSendTargetSelect {
			t.Fatalf("legacy experimental_table_wrap=%s must not touch experimental_send_target_select", flag)
		}
		if got.Desktop.ExperimentalSmoothScrollFollow != def.Desktop.ExperimentalSmoothScrollFollow {
			t.Fatalf("legacy experimental_table_wrap=%s must not touch experimental_smooth_scroll_follow", flag)
		}
	}
	// 其他配置照常加载：旧键与相邻键并存时，相邻键的显式值原样读回。
	var got Config
	body := "[desktop]\nexperimental_table_wrap = false\nexperimental_approval_select = true\nexperimental_send_target_select = true\nexperimental_smooth_scroll_follow = true\n"
	if _, err := toml.Decode(body, &got); err != nil {
		t.Fatalf("旧键与相邻键并存的 config 必须正常加载: %v", err)
	}
	if !got.Desktop.ExperimentalApprovalSelect || !got.Desktop.ExperimentalSendTargetSelect || !got.Desktop.ExperimentalSmoothScrollFollow {
		t.Fatalf("相邻键显式 true 必须原样读回（其他配置不受旧键影响）: approval=%v sendTarget=%v smooth=%v",
			got.Desktop.ExperimentalApprovalSelect, got.Desktop.ExperimentalSendTargetSelect, got.Desktop.ExperimentalSmoothScrollFollow)
	}
}

// TestTableWrapSaveDropsLegacyLine pins「保存其他设置后旧键不再写出」：带旧键
// 的配置经 fixed-key-set 渲染后，输出不含旧键，相邻键原样保留。
func TestTableWrapSaveDropsLegacyLine(t *testing.T) {
	var got Config
	body := "[desktop]\nexperimental_table_wrap = false\nexperimental_approval_select = true\n"
	if _, err := toml.Decode(body, &got); err != nil {
		t.Fatalf("带旧键的 config 必须正常加载: %v", err)
	}
	out := RenderTOML(&got)
	if strings.Contains(out, "experimental_table_wrap") {
		t.Fatalf("保存（渲染）后旧键必须掉行，实际仍在写出:\n%s", indexOfLine(out, "experimental_table_wrap"))
	}
	if !strings.Contains(out, "experimental_approval_select = true") {
		t.Fatal("保存后相邻键 experimental_approval_select 必须原样保留（其他设置不丢）")
	}
}

// TestTableWrapLedgersCleared pins 三表对账：表A 不再收 tableWrap 条目、批量
// setter 注册表不再有 tableWrap 面、批量 plan 的任何面都不含 tableWrap。
func TestTableWrapLedgersCleared(t *testing.T) {
	for i := range labFeatureTiers {
		for _, k := range labFeatureTiers[i].renderKeys {
			if k == "experimental_table_wrap" {
				t.Fatal("labFeatureTiers must drop the experimental_table_wrap render key (键消亡清账)")
			}
		}
		if labFeatureTiers[i].id == "tableWrap" {
			t.Fatal("labFeatureTiers must drop the tableWrap entry (键消亡清账)")
		}
	}
	if _, bulkable := labBulkSetters["tableWrap"]; bulkable {
		t.Fatal("labBulkSetters must drop the tableWrap entry (换行恒开，无批量面)")
	}
	if reason, excluded := labBulkExcluded["tableWrap"]; excluded {
		t.Fatalf("labBulkExcluded must not carry tableWrap either (键已消亡，不是「保留但不批量」): %s", reason)
	}
	// 「批量关闭恢复横排」反例：批量关（稳定档 / 推荐档 / 可选档）任何面都
	// 不得再把 tableWrap 列为目标或跳过项——它没有开关可关。
	stableIDs := LabStableFeatureIDs()
	for _, scope := range []LabBulkScope{LabBulkScopeStable, LabBulkScopeRecommended, LabBulkScopeOptional} {
		for _, on := range []bool{false, true} {
			p := PlanLabBulk(scope, on, stableIDs, false)
			if planIDs(p)["tableWrap"] {
				t.Fatalf("bulk %s/on=%v must not target tableWrap (换行恒开；批量关闭恢复横排即红)", scope, on)
			}
			for _, skip := range p.Skipped {
				if skip.ID == "tableWrap" {
					t.Fatalf("bulk %s/on=%v must not list tableWrap as skipped (键已消亡)", scope, on)
				}
			}
		}
	}
	// 见证人：批量面本身仍在工作（推荐档关仍以 todoSidebar 为目标，防止上面
	// 的负钉因 plan 恒空而假绿）。
	if !planIDs(PlanLabBulk(LabBulkScopeRecommended, false, stableIDs, false))["todoSidebar"] {
		t.Fatal("recommended/off must still target todoSidebar (批量面见证人；plan 为空则上面的负钉是假绿)")
	}
}
