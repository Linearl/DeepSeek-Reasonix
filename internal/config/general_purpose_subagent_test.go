package config

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl2626（包 173，用户 20261230 拍板）：experimental_general_purpose_subagent
// 默认启用——general-purpose 纳入默认子代理目录，不再要求实验室开关；显式
// false 保留为回退路径（task 632 旧语义）。nil-means-on 指针形态照 task 265
// 先例（TestTask265NilMeansOnSwitchesRoundTrip）。破坏即红对偶：旧默认 false
// 行为回潮（缺省读 false / gate 默认关）即本文件红。
func TestTl2626GeneralPurposeSubagentDefaultOn(t *testing.T) {
	// A1: 新安装缺省（无键，nil）= 启用。
	if got := (&Config{}).GeneralPurposeSubagentEnabled(); !got {
		t.Fatal("tl2626: an untouched config must enable the general-purpose subagent (default ON); got false — 旧默认 false 回潮即红")
	}
	if got := Default().GeneralPurposeSubagentEnabled(); !got {
		t.Fatal("tl2626: Default() must enable the general-purpose subagent; got false")
	}

	// A2/A7: 全局 config.toml 显式 true —— 行为同 nil（兼容旧 bool 写法）。
	var on Config
	if _, err := toml.Decode("[agent]\nexperimental_general_purpose_subagent = true\n", &on); err != nil {
		t.Fatalf("decode explicit true: %v", err)
	}
	if !on.GeneralPurposeSubagentEnabled() {
		t.Fatal("tl2626: explicit true must keep the subagent enabled")
	}

	// A3/A5/A7: 显式 false = 回退路径——读取为关、渲染存档不弹回。
	var off Config
	if _, err := toml.Decode("[agent]\nexperimental_general_purpose_subagent = false\n", &off); err != nil {
		t.Fatalf("decode explicit false: %v", err)
	}
	if off.GeneralPurposeSubagentEnabled() {
		t.Fatal("tl2626: an explicit false must stay the recorded rollback path (reads disabled)")
	}
	out := RenderTOMLForScope(&off, RenderScopeUser)
	if !strings.Contains(out, "experimental_general_purpose_subagent = false") {
		t.Fatalf("tl2626: explicit off must render false so a save keeps the rollback:\n%s", out)
	}

	// A6: 缺省保存渲染 = true（nil 与 true 同渲染，265 口径；丢档教训 81/123）。
	out = RenderTOMLForScope(&Config{}, RenderScopeUser)
	if !strings.Contains(out, "experimental_general_purpose_subagent = true") {
		t.Fatalf("tl2626: nil pointer must render on (task 265 precedent):\n%s", out)
	}

	// A4: 项目 reasonix.toml 两级覆盖——全局 true + 项目未写 = 保持 true；
	// 项目显式 false 覆盖全局 true（BurntSushi 未定义键保留前值，同
	// mergeRuntimeTOMLFileSnapshot 的 decode-to-same-cfg 语义）。
	var two Config
	if _, err := toml.Decode("[agent]\nexperimental_general_purpose_subagent = true\n", &two); err != nil {
		t.Fatalf("decode global true: %v", err)
	}
	if _, err := toml.Decode("[agent]\nmax_steps = 4\n", &two); err != nil {
		t.Fatalf("decode project file without the key: %v", err)
	}
	if !two.GeneralPurposeSubagentEnabled() {
		t.Fatal("tl2626: a project file without the key must not flip the global true off")
	}
	if _, err := toml.Decode("[agent]\nexperimental_general_purpose_subagent = false\n", &two); err != nil {
		t.Fatalf("decode project override false: %v", err)
	}
	if two.GeneralPurposeSubagentEnabled() {
		t.Fatal("tl2626: a project-level explicit false must override the global true")
	}
}
