package agent

import (
	"strings"
	"testing"

	"reasonix/internal/config"
)

// tl2624：委派策略四面统一——task、read_only_task、use_capability 的
// provider-visible 文案与主 system prompt 的 DelegationPolicy 同框架：
// 委派收益作门槛（而非任务权重）、正向委派类别、防重复规则、直接执行例外。
// 文案互相矛盾（例如 skills policy 曾把 subagent 称作 "heavy path"）会压低
// 普通任务的委派概率，这里按面 pin 住关键句。
func TestTaskDescriptionCarriesDelegationStrategy(t *testing.T) {
	desc := (&TaskTool{}).Description()
	for _, want := range []string{
		"multi-file investigation or cross-module analysis",
		"research, review, or independent verification",
		"delegation benefit, not task weight",
		"Once a search or investigation is dispatched here, do not run the same search yourself",
		"Do not dispatch for single-file, single-step changes",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("task description missing %q: %s", want, desc)
		}
	}
}

func TestReadOnlyTaskDescriptionCarriesDelegationStrategy(t *testing.T) {
	desc := (&ReadOnlyTaskTool{}).Description()
	for _, want := range []string{
		"multi-file investigation or cross-module analysis",
		"research, review, or independent verification",
		"delegation benefit, not task weight",
		"Once a search or investigation is dispatched here, do not run the same search yourself",
		"Do not dispatch for single-file, single-step lookups",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("read_only_task description missing %q: %s", want, desc)
		}
	}
}

func TestUseCapabilityDescriptionAlignsWithDelegationBenefit(t *testing.T) {
	desc := (&UseCapabilityTool{}).Description()
	for _, want := range []string{
		"task:subagent dispatches focused sub-work to an isolated sub-agent",
		"absorbs the tool noise",
		"a search already dispatched there is not repeated inline",
	} {
		if !strings.Contains(desc, want) {
			t.Errorf("use_capability description missing %q: %s", want, desc)
		}
	}
}

// 统一性守门：任何 provider-visible 委派文案都不得重提权重门槛口径，
// 且防重复规则必须与主 prompt 同句式，避免两面说法漂移。
func TestDelegationSurfacesNeverReintroduceWeightGate(t *testing.T) {
	surfaces := map[string]string{
		"task":           (&TaskTool{}).Description(),
		"read_only_task": (&ReadOnlyTaskTool{}).Description(),
		"use_capability": (&UseCapabilityTool{}).Description(),
		"main prompt":    config.DelegationPolicy,
	}
	for name, desc := range surfaces {
		if strings.Contains(desc, "heavy path") {
			t.Errorf("%s reintroduced the weight-gate wording %q", name, "heavy path")
		}
	}
	if !strings.Contains(surfaces["task"], "do not run the same search yourself") ||
		!strings.Contains(surfaces["read_only_task"], "do not run the same search yourself") ||
		!strings.Contains(surfaces["main prompt"], "do not run the same search yourself") {
		t.Error("anti-duplication rule must use the same wording across task, read_only_task, and the main prompt")
	}
}
