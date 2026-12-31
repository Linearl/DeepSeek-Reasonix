package config

import (
	"strings"
	"testing"
)

// tl2624：主 system prompt 的正向委派策略。验收矩阵——
// A1 委派类别明示（多文件调查/跨模块/research/review/独立验证）；
// A2 正向触发 + 直接执行例外（单文件/单步骤/简单命令/依赖当前对话上下文）；
// A3 防重复规则（已派子代理的搜索/调查不重复执行）；
// A6 评估型问题例外（只提问/描述问题时交付评估，不自动派改码子代理）；
// A7 不自动委派所有小任务（收益门槛而非任务权重门槛）。
func TestDelegationPolicyPositiveCategories(t *testing.T) {
	for _, want := range []string{
		"multi-file investigations",
		"cross-module analysis",
		"research, review, and independent verification",
		"Independent sub-tasks run in parallel",
	} {
		if !strings.Contains(DelegationPolicy, want) {
			t.Errorf("DelegationPolicy missing delegation category %q: %q", want, DelegationPolicy)
		}
	}
}

func TestDelegationPolicyBenefitReplacesWeightGate(t *testing.T) {
	if !strings.Contains(DelegationPolicy, "delegation benefit, not task weight") {
		t.Errorf("DelegationPolicy must frame the trigger as delegation benefit: %q", DelegationPolicy)
	}
	for _, banned := range []string{"heavy path", "heavy work", "complex task"} {
		if strings.Contains(DelegationPolicy, banned) {
			t.Errorf("DelegationPolicy must not gate delegation on %q: %q", banned, DelegationPolicy)
		}
	}
}

func TestDelegationPolicyAntiDuplicationRule(t *testing.T) {
	if !strings.Contains(DelegationPolicy, "Once a search or investigation is already dispatched to a subagent, do not run the same search yourself") {
		t.Errorf("DelegationPolicy missing the anti-duplication rule: %q", DelegationPolicy)
	}
}

func TestDelegationPolicyInlineExceptions(t *testing.T) {
	for _, want := range []string{
		"single-file or single-step",
		"a simple command suffices",
		"depends on this conversation's context",
		"do not delegate every small task",
	} {
		if !strings.Contains(DelegationPolicy, want) {
			t.Errorf("DelegationPolicy missing the inline exception %q: %q", want, DelegationPolicy)
		}
	}
}

func TestDelegationPolicyKeepsEvaluationException(t *testing.T) {
	if !strings.Contains(DelegationPolicy, "the deliverable is your assessment") {
		t.Errorf("DelegationPolicy must keep the assessment-only exception (AutonomyPolicy parity): %q", DelegationPolicy)
	}
}

// 与 AutonomyPolicy 同款字节上限：委派策略是定向规则，不是教程；增长即审。
func TestDelegationPolicyStaysBounded(t *testing.T) {
	if len(DelegationPolicy) > 1200 {
		t.Fatalf("DelegationPolicy grew to %d bytes (cap 1200)", len(DelegationPolicy))
	}
}
