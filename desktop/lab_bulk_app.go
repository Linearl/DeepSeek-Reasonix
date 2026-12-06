package main

import (
	"reasonix/internal/config"
)

// 任务 1006 — 实验室批量开关（范围×行为两轴 + 重启两选项）的桌面绑定层。
//
// 计算与护栏全在 config.PlanLabBulk（纯函数，可测）；本层只做三件事：
// ① 把计划投影成前端视图；② Apply 走既有 applyConfigOnly 单事务写入；
// ③ NeedsRestart 恒 true——批量面覆盖大量 boot-snapshot 开关，写入即下次
//    启动生效（task 987「需重启明示」口径），前端据此给「立即重启/稍后
//    重启」两选项（稍后 = 配置已写入，不打断在飞任务）。

// LabBulkSkipView 单项不进批量的记录（原因码映射见前端文案表）。
type LabBulkSkipView struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// LabBulkPlanView 批量计划视图（确认前的预览 + 执行后的回执共用）。
type LabBulkPlanView struct {
	Scope         string            `json:"scope"`
	On            bool              `json:"on"`
	Targets       []string          `json:"targets"`
	StableInScope []string          `json:"stableInScope"`
	SkippedStable []string          `json:"skippedStable"`
	Skipped       []LabBulkSkipView `json:"skipped"`
	// Applied 仅执行后非空（预览为 null）——已写配置的特性 id。
	Applied []string `json:"applied"`
	// NeedsRestart 恒 true：配置已写入，下次启动生效。
	NeedsRestart bool `json:"needsRestart"`
}

func labBulkPlanView(plan config.LabBulkPlan, applied []string, executed bool) LabBulkPlanView {
	v := LabBulkPlanView{
		Scope:         string(plan.Scope),
		On:            plan.On,
		Targets:       plan.Targets,
		StableInScope: plan.StableInScope,
		SkippedStable: plan.SkippedStable,
		Skipped:       make([]LabBulkSkipView, 0, len(plan.Skipped)),
		Applied:       applied,
		NeedsRestart:  true,
	}
	for _, s := range plan.Skipped {
		v.Skipped = append(v.Skipped, LabBulkSkipView{ID: s.ID, Reason: s.Reason})
	}
	if !executed {
		v.Applied = nil
	}
	if v.Targets == nil {
		v.Targets = []string{}
	}
	if v.StableInScope == nil {
		v.StableInScope = []string{}
	}
	if v.SkippedStable == nil {
		v.SkippedStable = []string{}
	}
	return v
}




