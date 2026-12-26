package agent

// tl2446 管道退出码门：门禁判定形态窄拦截，其余管道形态警告放行。
// 本文件收拢全部判定逻辑，execute_one.go 只留两处接线（原 hard-block 原地替换）。

import (
	"strings"

	"reasonix/internal/evidence"
)

// applyPipeExitGates rules on the tl2446 pipe shapes for bash calls, in
// order: gate-form deny (verifier piped into a viewer final stage, with a
// copyable pipefail rewrite) → advisory pass-through (flag the plan) →
// legacy non-pipe hard block (`;`/`||` after an inline interpreter keeps the
// pre-existing inline_nonterminal deny).
func applyPipeExitGates(plan *toolCallPlan) (toolOutcome, bool) {
	if plan.evidenceName != "bash" {
		return toolOutcome{}, false
	}
	if evidence.BashToolCallGatePipeViewer(plan.evidenceArgs) {
		msg := evidence.GatePipeViewerBlockMessage(plan.evidenceArgs)
		return toolOutcome{
			output:    msg,
			blocked:   true,
			errMsg:    "blocked: gate command piped into a viewer",
			execution: shellPreflightExecution(plan, true),
		}, true
	}
	if evidence.BashToolCallPipeExitAdvisory(plan.evidenceArgs) {
		plan.pipeExitAdvisory = true
		return toolOutcome{}, false
	}
	if evidence.BashToolCallUsesNonTerminalInlineInterpreter(plan.evidenceArgs) {
		msg := evidence.ShellContractPreflightMessage("inline_nonterminal")
		return toolOutcome{
			output:    msg,
			blocked:   true,
			errMsg:    "blocked: non-terminal inline interpreter command",
			execution: shellPreflightExecution(plan, false),
		}, true
	}
	return toolOutcome{}, false
}

// appendPipeExitAdvisory 把「退出码=末段」一行提醒附到放行管道命令的成功结果上。
func appendPipeExitAdvisory(result string, on bool) string {
	if !on {
		return result
	}
	return strings.TrimRight(result, "\n") + "\n" + evidence.PipeExitAdvisoryMessage
}
