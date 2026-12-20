package control

import (
	"fmt"
	"strings"
	"time"
)

// AutopilotPosture carries the [desktop] preference-derived unattended-run
// bounds into ApplyComposerProfileAutopilot. Serve reads the same config keys
// the desktop tier switch reads (desktopAutopilotDefaults), so both entries
// stay one preference flip apart. MaxRuntime <= 0 means the preference is off
// (or the bound is missing/malformed): the tier falls back instead of arming —
// an unbounded unattended run is never implicit (the CLI and the desktop gate
// make the same refusal).
type AutopilotPosture struct {
	// MaxRuntime is the wall-clock bound of the unattended run. > 0 = the
	// preference is on and the tier may arm.
	MaxRuntime time.Duration
	// ApprovalGrace is how long the unattended reviewer waits for a human
	// before deciding; <= 0 resolves to DefaultAutopilotApprovalGrace inside
	// ArmAutopilotPosture, matching the construction-time resolution.
	ApprovalGrace time.Duration
	// AskTimeoutEnabled / AskWait are the task-477 ask-timeout sub-option pair.
	AskTimeoutEnabled bool
	AskWait           time.Duration
	// AskAutoContinue is the task-544 ask auto-continue sub-option.
	AskAutoContinue bool
}

// LeaveAutopilotIfActive drops the live unattended posture when one is armed
// (tl2399). It is the shared serve-side leave entry: the attended composer
// tiers reach it through ApplyComposerProfile, and POST /tool-approval-mode
// calls it directly for the ask/auto half of the task-325 reverse linkage —
// a programmatic yolo writer (heartbeat tasks, unattended runs) legitimately
// keeps the posture, so that endpoint must not leave unconditionally. Nil- and
// attended-safe, so callers need no pre-check; the ordering contract is
// ClearAutopilotPosture's (durations zeroed before the atomic store).
func (c *Controller) LeaveAutopilotIfActive() {
	if c == nil || !c.autopilot.Load() {
		return
	}
	c.ClearAutopilotPosture()
}

// ApplyComposerProfileAutopilot is ApplyComposerProfile for the autopilot tier
// (task 465 two-axis matrix; serve POST /composer-profile case "autopilot",
// tl2382). Desktop authority: SetCollaborationModeForTab("autopilot") plus
// applyCollabModeEffects. Semantics:
//
//   - the task-325 yolo precondition is AUTO-SATISFIED, never refused (assumed
//     yolo), draining like a manual yolo pick; already-yolo never re-drains;
//   - dim-2 survives: an empty goal neither sets nor clears the durable goal
//     and plan stays untouched (goal × autopilot is legal); a non-empty goal
//     is a full-profile write (goal lands, plan drops);
//   - MaxRuntime > 0 arms the live posture (already-armed never re-arms, so
//     the wall-clock deadline never extends); <= 0 drops a live posture
//     (preference-off fallback) and leaves approval untouched.
//
// Transactional: the fallible durable Goal write commits first; a failure leaves posture and approval unchanged.
func (c *Controller) ApplyComposerProfileAutopilot(toolApprovalMode, goal string, posture AutopilotPosture) ([]string, error) {
	toolApprovalMode = strings.ToLower(strings.TrimSpace(toolApprovalMode))
	switch toolApprovalMode {
	case ToolApprovalAsk, ToolApprovalAuto, ToolApprovalYolo:
	default:
		return nil, fmt.Errorf("tool approval mode must be ask, auto, or yolo")
	}
	goal = strings.TrimSpace(goal)
	if goal != "" {
		// Full-profile write: goal outranks plan, same as ApplyComposerProfile.
		if strings.TrimSpace(c.Goal()) != goal {
			if err := c.SetGoalDurable(goal); err != nil {
				return nil, fmt.Errorf("persist goal state: %w", err)
			}
		}
		c.applyPlanMode(false)
	}
	wasAutopilot := c.autopilot.Load()
	if posture.MaxRuntime <= 0 {
		// Preference off / unbounded bound: the tier falls back — approval and
		// dim-2 stay untouched, and a live posture drops with the tier (tl1795
		// leave direction). Nothing was auto-allowed, so drained stays empty.
		if wasAutopilot {
			c.ClearAutopilotPosture()
		}
		return []string{}, nil
	}
	if !wasAutopilot {
		// tl1804 join direction: raise the unattended posture before the
		// approval pin (desktop applyCollabModeEffects ordering). A refused
		// arm (unbounded or already-armed) changes nothing.
		c.ArmAutopilotPosture(posture.ApprovalGrace, posture.AskWait, posture.AskTimeoutEnabled, posture.AskAutoContinue, posture.MaxRuntime)
	}
	// The drain list stays a non-nil empty slice when no approval switch
	// happened, so the wire shape of drainedApprovalIDs never flips to null.
	drained := []string{}
	if c.ToolApprovalMode() != ToolApprovalYolo {
		drained = c.ApplyToolApprovalMode(ToolApprovalYolo)
	}
	return drained, nil
}
