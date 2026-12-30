package control

import (
	"log/slog"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/boottrace"
)

// tl1956: Controller.Resume 分段计时纯观测打点（零行为变更）。
//
// 复用 agent.SlowSegmentWarnGate 与 500ms 阈值常量：单段超阈值走限频 WARN，
// 整段结束落一条汇总行（慢恢复 INFO，正常快速恢复 DEBUG——零新增噪音）。
var (
	resumeSlowSegmentThreshold = agent.DefaultSessionOpenSlowSegmentThreshold
	resumeSummaryInfoThreshold = agent.DefaultSessionOpenSummaryInfoThreshold
	resumeNow                  = time.Now
	resumeWarnGate             = agent.NewSlowSegmentWarnGate(agent.DefaultSessionOpenWarnCooldown)
)

var controllerResumeSegmentOrder = []string{
	"lock_wait",
	"set_session",
	"projection_sidecar",
	"state_restore",
	"session_v4",
	"rebind_aux",
	"recover_turn",
	"host_rebuild",
	"post_resume",
}

type controllerResumeTrace struct {
	path          string
	startedAt     time.Time
	stateRestored time.Time
	durations     map[string]time.Duration
	recorded      map[string]bool
}

func beginControllerResumeTrace(path string) *controllerResumeTrace {
	return &controllerResumeTrace{
		path:      path,
		startedAt: resumeNow(),
		durations: make(map[string]time.Duration, len(controllerResumeSegmentOrder)),
		recorded:  make(map[string]bool, len(controllerResumeSegmentOrder)),
	}
}

func (t *controllerResumeTrace) record(segment string, d time.Duration) {
	if t == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	t.durations[segment] += d
	t.recorded[segment] = true
}

func (t *controllerResumeTrace) finish(messages int) {
	if t == nil {
		return
	}
	now := resumeNow()
	total := now.Sub(t.startedAt)
	if !t.stateRestored.IsZero() && boottrace.SampleStage(t.startedAt, "controller_resume") {
		slog.Info("boot: controller resume", "callpoint", "controller_resume",
			"elapsed_ms", total.Milliseconds(), "boot_ms", boottrace.At(now),
			"state_restore_ms", t.durations["state_restore"].Milliseconds(),
			"state_restore_boot_ms", boottrace.At(t.stateRestored),
			"lock_wait_ms", t.durations["lock_wait"].Milliseconds())
	}
	if total < 0 {
		total = 0
	}
	threshold := resumeSlowSegmentThreshold
	anySlow := false
	for _, seg := range controllerResumeSegmentOrder {
		if !t.recorded[seg] {
			continue
		}
		d := t.durations[seg]
		if d < threshold {
			continue
		}
		anySlow = true
		elapsedMs := d.Milliseconds()
		if ok, suppressed := resumeWarnGate.Allow(t.path, seg, elapsedMs, now); ok {
			attrs := []any{
				"path", t.path,
				"segment", seg,
				"elapsed_ms", elapsedMs,
				"threshold_ms", threshold.Milliseconds(),
				"messages", messages,
			}
			if suppressed > 0 {
				attrs = append(attrs, "suppressed", suppressed)
			}
			slog.Warn("controller: resume segment slow", attrs...)
		}
	}
	summaryAttrs := []any{
		"path", t.path,
		"messages", messages,
		"lock_wait_ms", t.durations["lock_wait"].Milliseconds(),
		"set_session_ms", t.durations["set_session"].Milliseconds(),
		"projection_sidecar_ms", t.durations["projection_sidecar"].Milliseconds(),
		"state_restore_ms", t.durations["state_restore"].Milliseconds(),
		"session_v4_ms", t.durations["session_v4"].Milliseconds(),
		"rebind_aux_ms", t.durations["rebind_aux"].Milliseconds(),
		"recover_turn_ms", t.durations["recover_turn"].Milliseconds(),
		"host_rebuild_ms", t.durations["host_rebuild"].Milliseconds(),
		"post_resume_ms", t.durations["post_resume"].Milliseconds(),
		"total_ms", total.Milliseconds(),
	}
	if anySlow || total >= resumeSummaryInfoThreshold {
		slog.Info("controller: resume phases", summaryAttrs...)
	} else {
		slog.Debug("controller: resume phases", summaryAttrs...)
	}
}
