package workflow

// tl2487 —— require_tests 关卡的判定接线：evidence 的逐包事实 → 关卡分支值。
// 通用退出码关卡不经过这里（保持只看退出码的既有语义）；只有声明了
// require_tests 的关卡在退出码 0 时才追加「测试确实跑到了」的判定。

import (
	"fmt"
	"strings"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
)

// gateTestFacts resolves the facts a require_tests gate judges: the runner's
// extracted summaries when present, else the output text when it carries
// readable ones (scripted runners in tests).
func gateTestFacts(res GateResult) evidence.GoTestRunFacts {
	if res.Tests.Stream != "" || strings.TrimSpace(res.Output) == "" {
		return res.Tests
	}
	return evidence.InduceGoTestFacts(res.Output)
}

// requireTestsVerdict judges the run's facts against the requirement.
func requireTestsVerdict(n *Node, res GateResult) evidence.TestHitVerdict {
	return evidence.JudgeTestHits(n.Command, res.ExitCode, gateTestFacts(res))
}

// requireTestsGap returns "" only when the gate's declared requirement is
// satisfied by an exit-0 run; otherwise it names the gap with an executable
// next step. An undecidable shape is a gap too — evidence short of a hit must
// never masquerade as a passed requirement.
func requireTestsGap(n *Node, res GateResult) string {
	facts := gateTestFacts(res)
	v := evidence.JudgeTestHits(n.Command, res.ExitCode, facts)
	if !v.Judgable {
		return v.Reason
	}
	// `all` promises every package-with-tests ran: a truncated window cannot
	// confirm the unseen ones even when every visible package hit.
	if facts.Truncated && n.RequireTests == RequireTestsAll {
		return "output truncated: packages outside the retained window cannot be confirmed; next step: re-run with a narrower package list"
	}
	switch n.RequireTests {
	case RequireTestsAny:
		if !v.HitAny {
			return v.Reason
		}
	case RequireTestsAll:
		if !v.AllWithTestsHit {
			return v.Reason
		}
	}
	return ""
}

// gateRequireUnmet lands an exit-0-but-unmet gate on the fail terminal: the
// zero exit code and the gap stay visible, no fixer round is started (a zero
// exit names a filter problem, not a failing test a fixer could repair), and
// nothing claims the tests passed.
func (s *runState) gateRequireUnmet(n *Node, res GateResult, round int, gap string) error {
	s.gatePassed[n.ID] = false
	s.output[n.ID] = res.Output
	detail := truncate(fmt.Sprintf("exit 0, tests not confirmed: %s", gap), 240)
	if !s.hasFailReceiver(n.ID) {
		return withReason(ReasonGateFailed, fmt.Errorf("workflow: gate %q exited 0 but did not run the required tests (%s); no fail branch receives it", n.ID, gap))
	}
	s.status[n.ID] = stDone
	s.term[n.ID] = termGateFailed
	if s.gateFailDetail == nil {
		s.gateFailDetail = map[string]string{}
	}
	s.gateFailDetail[n.ID] = detail
	s.emit(n, event.WorkflowNodeFailed, round, detail)
	s.resolveOutEdges(n.ID, termGateFailed)
	s.checkpoint()
	return nil
}
