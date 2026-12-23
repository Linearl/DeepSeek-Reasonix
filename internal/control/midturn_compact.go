package control

import (
	"context"
	"log/slog"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/sessioninbox"
)

// parseCompactCommand reports whether text is the /compact management command
// and returns its focus argument. The parser mirrors the idle slash surface
// (submitCommandOrTurnReady's `/compact` case in controller.go) so a mid-turn
// steer and an idle submission agree on what counts as the command.
func parseCompactCommand(text string) (focus string, ok bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "/compact" {
		return "", true
	}
	if strings.HasPrefix(trimmed, "/compact ") {
		return strings.TrimSpace(strings.TrimPrefix(trimmed, "/compact")), true
	}
	return "", false
}

// inboxSteerCommandText mirrors inboxSteerLoader's text resolution so the
// command parse sees the same bytes the agent would have been handed.
func inboxSteerCommandText(env sessioninbox.PromptEnvelope) string {
	text := strings.TrimSpace(env.SubmitText)
	if text == "" {
		text = strings.TrimSpace(env.DisplayText)
	}
	return text
}

// requestMidTurnCompactLocked parks a mid-turn /compact request. The caller
// already holds c.mu.
func (c *Controller) requestMidTurnCompactLocked(focus string) {
	c.midTurnCompact = true
	c.midTurnCompactFocus = focus
}

// takeMidTurnCompact claims the parked request (take-and-clear).
func (c *Controller) takeMidTurnCompact() (focus string, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.midTurnCompact {
		return "", false
	}
	focus = c.midTurnCompactFocus
	c.midTurnCompact = false
	c.midTurnCompactFocus = ""
	return focus, true
}

// runMidTurnCompact executes one manual-class compaction pass for a /compact
// that arrived while a turn was running. It is called on the run goroutine
// from the tool-round gap hook (dispatchQueuedAtToolGap) — the same point a
// steer lands after the previous tool round — or from the turn-close fallback
// in finishGuardedTurn when the turn ended without another gap.
//
// It deliberately does NOT claim the rotation gate that CompactForTrigger
// takes: that gate refuses while a turn is running, which is exactly the state
// this path serves. The pass itself runs the same manual-class core as the
// idle slash surface (CompactNowWithTrigger → 手动类折叠核心) and keeps the
// same persistence tail (tl1723: SnapshotRewrite after a successful fold).
func (c *Controller) runMidTurnCompact(focus string) {
	if c.executor == nil {
		return
	}
	if err := c.executor.CompactNowWithTrigger(context.Background(), focus, agent.CompactionTriggerSlash); err != nil {
		c.notice("compaction failed: " + err.Error())
		return
	}
	if err := c.SnapshotRewrite(); err != nil {
		slog.Warn("controller: snapshot after mid-turn compact", "err", err)
	}
	c.notice("compacted")
}
