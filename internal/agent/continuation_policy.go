package agent

import "context"

// ContinuationPolicy is the internal host policy for synthetic same-Run
// continuation. It is not a user configuration key.
type ContinuationPolicy uint8

const (
	// ContinuationDisabled is the default: a clean terminal ends the Run after
	// hard safety/readiness gates. Ordinary agents leave this unset.
	ContinuationDisabled ContinuationPolicy = iota
	// ContinuationExplicitFlow opts a dedicated Goal/review/guardian/typed-report
	// run into host-owned continuation helpers.
	ContinuationExplicitFlow
	// ContinuationStandardFlow (task 1070) opts an ordinary Standard session
	// into the bounded same-Run continuation helpers (executor-handoff nudge,
	// Standard todo continuation, stalled-intent repair, todo-progress nudge).
	// It is deliberately a separate value: the dedicated flows keep their
	// ExplicitFlow semantics (EBM and the goal/review/guardian boundary
	// decisions still read ContinuationExplicitFlow only). tl2462 常开收口：
	// 原 lab 开关 standard_continuation 退役，controller 恒为普通会话打这个
	// 标，标本身即开闸（不再要 agent 侧 boot 快照键）。Safety exclusions are
	// unchanged: every helper still runs its own eligibility gates (plan mode
	// / read-only / ForbidMutation / subagent depth / bounded rounds /
	// no-progress stop).
	ContinuationStandardFlow
)

type continuationPolicyKey struct{}

// WithContinuationPolicy opts one Run into an explicit continuation flow.
func WithContinuationPolicy(ctx context.Context, policy ContinuationPolicy) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, continuationPolicyKey{}, policy)
}

func continuationPolicyFromContext(ctx context.Context) (ContinuationPolicy, bool) {
	if ctx == nil {
		return ContinuationDisabled, false
	}
	policy, ok := ctx.Value(continuationPolicyKey{}).(ContinuationPolicy)
	return policy, ok
}

func (a *Agent) hostContinuationEnabled(ctx context.Context) bool {
	if a == nil {
		return false
	}
	policy, ok := continuationPolicyFromContext(ctx)
	if !ok {
		policy = a.continuationPolicy
	}
	if policy == ContinuationExplicitFlow {
		return true
	}
	// Task 1070 (tl2462 常开收口): the Standard flow reuses the same
	// continuation helpers and is CONSTANT-ON — the tag alone opens the gate
	// (原 lab 开关 standard_continuation 与 agent 侧 boot 快照键均已退役).
	// ExplicitFlow runs keep their dedicated semantics either way.
	return policy == ContinuationStandardFlow
}

// stalledIntentNudgeEnabled reports whether the stalled-intent repair may fire
// this run. Constant-on via hostContinuationEnabled (tl2462：原
// stalled_intent_nudge 配置键退役；ExplicitFlow 与 StandardFlow 均可达).
func (a *Agent) stalledIntentNudgeEnabled(ctx context.Context) bool {
	return a.hostContinuationEnabled(ctx)
}

// stalledIntentNudgeCap returns the effective per-run nudge limit.
// tl2462：原 stalled_intent_nudge_limit 旋钮退役，每轮恒 1（功能内部约束）。
func (a *Agent) stalledIntentNudgeCap() int {
	return maxStalledIntentNudges
}
