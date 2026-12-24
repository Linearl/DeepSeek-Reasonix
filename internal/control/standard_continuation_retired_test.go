package control

import (
	"reflect"
	"testing"
)

// tl2462 常开收口（破坏即红护栏③，controller 面）：Controller 的
// SetStandardContinuation 镜像 setter 与 StandardContinuation getter 已随
// 退役链删除——回潮即红（反射面，零依赖）。
//
// 恒开语义的正钉分布：planner_gate 恒打 ContinuationStandardFlow 标的行为由
// agent 包 TestHostContinuationStandardFlowGate（标单独开闸）+
// TestStandardFlowContinuationConstantOn（E2E 同数续跑）承接；本包侧的让位
// 语义（审查层恒让位）由 TestStopReviewEntryDormantUnderConstantOn 承接。
func TestRetiredStandardContinuationMirrorStayGone(t *testing.T) {
	typ := reflect.TypeFor[*Controller]()
	for _, method := range []string{"SetStandardContinuation", "StandardContinuation"} {
		if m, ok := typ.MethodByName(method); ok {
			t.Fatalf("tl2462: retired mirror %s must not come back (found %s)", method, m.Name)
		}
	}
}

// TestStopReviewEntryDormantUnderConstantOn（tl2462 恒开让位钉）：非 Goal
// 普通会话的轮末审查入口恒返回 nil——原 standard_continuation=true 世界逐字
// 行为（两引擎绝不交错）。护栏②对偶面：若有人给审查层重新接上任何「开关」
// 判定（flag 回潮），本钉与 runStopReviewContinuations 的恒 nil 收口冲突即红。
func TestStopReviewEntryDormantUnderConstantOn(t *testing.T) {
	o := &turnOrchestrator{c: &Controller{}}
	if err := o.runStopReviewContinuations(t.Context(), nil); err != nil {
		t.Fatalf("review entry must stay dormant under constant-on StandardFlow: %v", err)
	}
}
