package config

import (
	"strings"
	"testing"
)

// tl2179 开关退役（宪法 D13 判据一：稳定功能→删开关强制常开）——
// experimental_capability_groups 键整体消亡的退役钉。原 979 setter/render/
// 表A 三钉随键退役转为「键消亡+deprecated 承接+三表清账」对偶钉：键还活着
// 任何一个钉即红（破坏即红）。

// TestCapabilityGroupsKeyExtinct pins 键消亡：Config 树上不再存在
// experimental_capability_groups 定义，渲染面也不再输出该键。
func TestCapabilityGroupsKeyExtinct(t *testing.T) {
	for _, k := range collectExperimentalTOMLKeys(Default()) {
		if k == "experimental_capability_groups" {
			t.Fatal("experimental_capability_groups must be gone from the Config struct (tl2179 开关退役)")
		}
	}
	if out := RenderTOML(Default()); strings.Contains(out, "experimental_capability_groups") {
		t.Fatalf("render face must not emit the retired key:\n%s", indexOfLine(out, "experimental_capability_groups"))
	}
}

// TestCapabilityGroupsLegacyKeyWarned pins deprecated 承接：存量手写键
// agent.experimental_capability_groups 必须落在 deprecatedConfigKeys 清单
// （WARN 可见不阻断，fixed-key-set 渲染下次保存清行）。
func TestCapabilityGroupsLegacyKeyWarned(t *testing.T) {
	reason, ok := deprecatedConfigKeys["agent.experimental_capability_groups"]
	if !ok {
		t.Fatal("agent.experimental_capability_groups must carry a config_key_warn entry (存量手写键承接)")
	}
	if !strings.Contains(reason, "tl2179") {
		t.Fatalf("warn reason must name the retirement task: %s", reason)
	}
}

// TestCapabilityGroupsLedgersCleared pins 三表对账：labFeatureTiers /
// labNonFeatureKeys / labSpecialKeys 三张登记表都不再收该键（退役批随件
// 清账——表头口径「键消亡后应从此清单移除」）。
func TestCapabilityGroupsLedgersCleared(t *testing.T) {
	for i := range labFeatureTiers {
		for _, k := range labFeatureTiers[i].renderKeys {
			if k == "experimental_capability_groups" {
				t.Fatal("labFeatureTiers must drop the capabilityGroups entry (键消亡清账)")
			}
		}
		if labFeatureTiers[i].id == "capabilityGroups" {
			t.Fatal("labFeatureTiers must drop the capabilityGroups id (键消亡清账)")
		}
	}
	if _, exempt := labNonFeatureKeys["experimental_capability_groups"]; exempt {
		t.Fatal("labNonFeatureKeys must not re-register the retired key")
	}
	if _, special := labSpecialKeys["experimental_capability_groups"]; special {
		t.Fatal("labSpecialKeys must not re-register the retired key")
	}
}

// indexOfLine returns the offending line for failure output ("" when absent).
func indexOfLine(s, needle string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, needle) {
			return line
		}
	}
	return "(no matching line)"
}
