// tl2368 分段压缩保底①：统一规划判定与一次操作的跨轮累计面。
package agent

import (
	"fmt"
	"log/slog"
	"time"

	"reasonix/internal/provider"
)

// planFoldSegmentation 判定本次折叠是否必须分段：完整折叠区（未截短）装不进
// 一次摘要请求预算（summaryInputBudget）时置真——分段形态不再用单发安全前缀
// 收窄折叠区，完整折叠区一次交阶梯/并发池/合并（道域与副作用细则见
// foldRequest.segmentPlan 注释；诊断 20261219 §3.2/§3.3）。咬合门槛与基线
// segmentEngaged 同源：分段机制不生效的窗口（summarySegmentInputBudget 不
// enforced，≤64K 级）不规划——小窗的 overflow/单发梯级语义原样。
func (a *Agent) planFoldSegmentation(req foldRequest, trigger, instructions string, preliminaryFold []provider.Message, start int) bool {
	if req.slim || trigger == CompactionTriggerOverflow ||
		(!req.mustFree && IsManualClassTrigger(trigger)) ||
		(!req.allowChunked && trigger != CompactionTriggerPressure) {
		return false
	}
	if _, segEnforced := a.summarySegmentInputBudget(); !segEnforced {
		return false
	}
	singleBudget := a.summaryInputBudget(instructions)
	if singleBudget <= 0 {
		return false
	}
	fullFoldTokens := a.guardedSummaryInputTokens(preliminaryFold)
	if fullFoldTokens <= singleBudget {
		return false
	}
	// tl1675 纪律：道口决策落日志（计划范围=完整折叠区、安全前缀=不适用）。
	slog.Warn("agent: fold operation plans the segmented lane over the complete fold region — the single-shot safe prefix does not apply",
		"trigger", trigger, "session", a.sessionLogRef(),
		"planned_start", start, "fold_messages", len(preliminaryFold),
		"fold_tokens", fullFoldTokens, "single_budget", singleBudget,
		"safe_prefix_applied", false)
	return true
}

// compactionOperationTrace 是一次操作（一次 Prepare）的跨轮累计：「一次操作
// 统计涵盖所有轮次」——轮数与各轮出口在此累计，foldContext 所有返回路径经
// defer 一次成行；每轮分段/合并/请求明细仍由各轮自身日志与遥测承载。
type compactionOperationTrace struct {
	agent    *Agent
	trigger  string
	start    time.Time
	rounds   int
	outcomes []string
}

func newCompactionOperationTrace(a *Agent, trigger string) *compactionOperationTrace {
	return &compactionOperationTrace{agent: a, trigger: trigger, start: time.Now()}
}

func (t *compactionOperationTrace) round(outcome CompactionOutcome, err error) {
	t.rounds++
	switch {
	case err != nil:
		t.outcomes = append(t.outcomes, "error")
	case outcome == CompactionInstalled:
		t.outcomes = append(t.outcomes, "installed")
	case outcome == CompactionNoop:
		t.outcomes = append(t.outcomes, "noop")
	case outcome == CompactionDeferred:
		t.outcomes = append(t.outcomes, "deferred")
	default:
		t.outcomes = append(t.outcomes, fmt.Sprintf("outcome_%d", int(outcome)))
	}
}

func (t *compactionOperationTrace) finish() {
	action := ""
	t.agent.sess.compactionMu.Lock()
	if r := t.agent.sess.compactionState.LastReceipt; r != nil {
		action = r.Action
	}
	t.agent.sess.compactionMu.Unlock()
	slog.Info("agent: compaction operation summary",
		"trigger", t.trigger, "rounds", t.rounds, "round_outcomes", t.outcomes,
		"receipt_action", action, "elapsed_ms", time.Since(t.start).Milliseconds())
}
