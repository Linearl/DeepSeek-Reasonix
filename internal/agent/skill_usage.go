package agent

import (
	"context"
	"fmt"

	"reasonix/internal/skill"
	"reasonix/internal/subagentmailbox"
)

// Wake dispatch is always a new background job. Its independent job context
// deliberately inherits the invocation, not the user's wake source.
type profileWakeSource struct{}

func userProfileWake(ctx context.Context) bool {
	return ctx.Value(profileWakeSource{}) == subagentmailbox.FromUser
}

// A resolved request that fails validation has no later dispatch. Other
// fleet members remain previews until their own runProfileSpec call.
func recordRejectedProfile(ctx context.Context, origin skill.UsageOrigin, err *error) {
	if *err != nil {
		_, call := origin.Begin(ctx, "profile", userProfileWake(ctx), true)
		call.Finish(*err)
	}
}

func finishProfileDispatch(ctx context.Context, trk *subagentProgressTracker, usage *skill.UsageCall, handedOff *bool, meta *subagentDispatchMeta, err *error) {
	if *handedOff {
		return
	}
	RecordSubagentUsage(ctx, trk.usageSummary())
	if p := recover(); p != nil {
		usage.Finish(fmt.Errorf("profile interrupted"))
		trk.finish(nil, fmt.Errorf("panic: %v", p))
		panic(p)
	}
	// A bounded foreground dispatch can return a receipt while its job still
	// runs. Only the job knows the actual outcome.
	if meta.JobID == "" {
		usage.Finish(*err)
	}
	trk.finish(ctx.Err(), *err)
}
