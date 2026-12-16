package main

import (
	"fmt"
	"log/slog"
	"runtime"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/internal/plannedexit"
	"reasonix/internal/repair"
)

func (a *App) recordPreviousRunDiagnostics() {
	previous := a.lifecycle.previousRun
	if previous.Abnormal {
		report := previousRunReport(previous)
		_ = writePendingReport(report, true)
		if m := a.metrics.Load(); m != nil {
			m.Inc("desktop_legacy_exit", "abnormal")
			m.Inc("desktop_legacy_exit_phase", appstats.MetricBucket(previous.Phase))
			m.Persist()
		}
	}
	// tl2259 (P2, 计划内退出登记表): the disposition switch below collapsed to
	// ONE question — "did the dead PID register a planned exit?" — replacing
	// the three scattered vouches this loop used to consult:
	//   - updateRestartMarkerFreshForLifecycle (task 847/873, marker peek),
	//   - webView2RestartingResidueVouched (tl1530, journal line + phase gate),
	//   - lifecycleNoiseBenign (task 377 family, phase-shape guesses
	//     shutting_down/healthy).
	// Every planned exit now registers BEFORE quitting (internal/plannedexit);
	// the judge recognizes only "a death with no registration" and reports it
	// (task 1018-fix2's sink analysis still holds: wedged/unknown — and now
	// every unregistered phase, including running-phase deaths — have no other
	// crash sink). The phase guesses were the last inference-based exemption:
	// a healthy-phase residue used to be excused WITHOUT proof, which quietly
	// swallowed genuine kills (acceptance row 2: 无登记强杀必报崩溃); a
	// registration is evidence, a phase is a guess.
	//
	// Task 847/873 history lives on inside the registry semantics: the
	// registration is the exiting process's own witness (PID self-
	// certification), and the registry TTL bounds the vouch exactly like the
	// old 10-minute marker window. tl1530's phase gate is preserved as its
	// rollback: the WebView2 relaunch failure path UNREGISTERs, so a process
	// that stays alive cannot excuse its own later real death.
	//
	// Task 1002 (847 家族新形态, 20261019/20 装机实锤): attribution still runs
	// FIRST — a record an earlier boot already saw (prior-pass stamp) is a
	// late claimant, is retired without a report, and must NOT consume the
	// dead PID's registration (it belongs to the direct successor's boot).
	updateRestart, webView2Restart, plannedOther, abnormalPhase := 0, 0, 0, 0
	staleRetired := 0
	for _, lifecycle := range a.lifecycle.previousRuns {
		if lifecycleRecordPredatesPass(lifecycle.UpdatedAt, a.lifecycle.priorPassAt) {
			staleRetired++
			continue
		}
		disposition := "abnormal_phase"
		if entry, ok := plannedexit.Consume(lifecycle.PID); ok {
			disposition = "planned_exit:" + entry.Reason
			switch entry.Reason {
			case plannedexit.ReasonUpdatePublish, plannedexit.ReasonVersionSwitch,
				plannedexit.ReasonUpdater, plannedexit.ReasonRestartActive:
				updateRestart++
			case plannedexit.ReasonWebview2Restart:
				webView2Restart++
			default:
				plannedOther++
			}
		} else {
			// No registration: the only crash verdict left. A kill, a go.fatal,
			// a silent death — every death the exiting process did not announce.
			abnormalPhase++
		}
		if disposition == "abnormal_phase" {
			// Task 1018-fix2: unregistered deaths have no other sink — report.
			_ = writePendingReport(desktopLifecycleReport(lifecycle), true)
		}
		slog.Info("desktop: lifecycle residue dispositioned (tl2259 planned-exit registry)",
			"pid", lifecycle.PID, "phase", lifecycle.Phase, "disposition", disposition,
			"reported", disposition == "abnormal_phase",
			"exit_code", lifecycle.ExitCode, "death_at", lifecycle.DeathAt,
			"exit_reason", lifecycle.ExitReason,
			"task_1027_wedge_point", wedgePointBucket(lifecycle.WedgePoint))
		if m := a.metrics.Load(); m != nil {
			m.Inc("desktop_exit_phase", appstats.MetricBucket(lifecycle.Phase))
			// Task 1027 (issue #60): the crash-report surface carries the
			// wedge point as a payload field; the metrics stream is the
			// aggregatable companion. Planned exits carry no wedge point and
			// never touch this signal.
			if strings.EqualFold(strings.TrimSpace(lifecycle.Phase), "wedged") {
				m.Inc("desktop_exit_wedge_point", wedgePointBucket(lifecycle.WedgePoint))
			}
			switch disposition {
			case "planned_exit:" + plannedexit.ReasonUpdatePublish,
				"planned_exit:" + plannedexit.ReasonVersionSwitch,
				"planned_exit:" + plannedexit.ReasonUpdater,
				"planned_exit:" + plannedexit.ReasonRestartActive:
				m.Inc("desktop_exit_phase", "update_restart_suppressed")
			case "planned_exit:" + plannedexit.ReasonWebview2Restart:
				m.Inc("desktop_exit_phase", "webview2_restart_suppressed")
			case "abnormal_phase":
				m.Inc("desktop_exit_phase", "abnormal_phase_reported")
				m.Inc("desktop_exit", "residue_reported")
			default:
				m.Inc("desktop_exit_phase", "planned_exit_suppressed")
			}
		}
	}
	if total := updateRestart + webView2Restart + plannedOther + abnormalPhase; total > 0 {
		slog.Info("desktop: lifecycle residue dispositioned",
			"total", total, "update_restart_suppressed", updateRestart,
			"webview2_restart_suppressed", webView2Restart,
			"planned_exit_suppressed", plannedOther, "abnormal_phase_reported", abnormalPhase)
		if m := a.metrics.Load(); m != nil {
			m.Persist()
		}
	}
	// Task 1002: stale retirements get their own named line — they are not a
	// vouch (nothing "approves" the death) but an attribution ruling: an
	// earlier boot already had its chance at this evidence.
	if staleRetired > 0 {
		slog.Info("desktop: stale lifecycle residue retired without a crash report",
			"count", staleRetired,
			"priorPassAt", a.lifecycle.priorPassAt.Format(time.RFC3339),
			"rule", "an earlier boot's consume pass already ran after the record's last phase write")
		if m := a.metrics.Load(); m != nil {
			m.Inc("desktop_exit_phase", "stale_record_retired")
			m.Persist()
		}
	}
}

// lifecycleRecordPredatesPass reports whether a claimed record's last phase
// write happened before a PREVIOUS boot's consume pass — i.e. that pass
// already saw this record (or an identical file), so the current boot is a
// late claimant rather than the record's direct successor and the record
// cannot honestly be surfaced as "上次运行" evidence here. Fail-open on
// purpose: a missing or unparseable timestamp keeps the report-always
// behavior (task 1002 — the false-banner fix must never eat a real crash).
func lifecycleRecordPredatesPass(updatedAt string, priorPassAt time.Time) bool {
	if priorPassAt.IsZero() {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(updatedAt))
	if err != nil {
		return false
	}
	return at.Before(priorPassAt)
}

func previousRunReport(previous repair.PreviousRunObservation) crashReport {
	phase := appstats.MetricBucket(previous.Phase)
	uptime := appstats.MetricBucket(previous.UptimeBucket)
	profile := appstats.MetricBucket(previous.InstallProfile)
	update := "none"
	if previous.UpdateTo != "" {
		update = sanitizeCrashField(previous.UpdateFrom+" -> "+previous.UpdateTo, 128)
	}
	message := fmt.Sprintf(`[desktop.legacy_abnormal_exit]

Reasonix consumed a legacy v1.18-v1.19 startup record whose owner was no longer running.

--- lifecycle context ---
phase: %s
uptime bucket: %s
install profile: %s
previous version: %s
update transition: %s`,
		phase,
		uptime,
		profile,
		sanitizeCrashField(previous.Version, 64),
		update,
	)
	report := baseCrashReport("crash")
	report.SchemaVersion = 2
	report.Source = "native.lifecycle.legacy"
	report.Label = "desktop.legacy_abnormal_exit"
	report.ErrorType = "LegacyAbnormalDesktopExit"
	report.ErrorMessage = "A legacy startup record was consumed once after its owner stopped."
	report.TopFrame = "desktop.lifecycle.legacy." + phase
	report.FingerprintHint = "desktop.legacy_abnormal_exit." + runtime.GOOS + "." + phase
	report.OccurredAt = time.Now().UTC().Format(time.RFC3339)
	report.Message = sanitizeCrashText(message, maxCrashDetailBytes)
	return report
}

// wedgePointEnum collapses a raw wedge point to its aggregatable stage name:
// the per-tab teardown stage stamps a live tab ID (closing_tab:<id>), which
// would fan the remote metric into unbounded cardinality — only the stage
// prefix is kept. All other stage names pass through unchanged.
func wedgePointEnum(point string) string {
	if i := strings.IndexByte(point, ':'); i >= 0 {
		return point[:i]
	}
	return point
}

// wedgePointBucket is the enumerated wedge point for remote surfaces (metrics
// bucket, report payload field): the stage name normalized through
// appstats.MetricBucket, or the explicit "unknown" when the record carries none — the
// task-1027 acceptance forbids a missing/blank value where the field is
// emitted.
func wedgePointBucket(point string) string {
	if strings.TrimSpace(point) == "" {
		return "unknown"
	}
	return appstats.MetricBucket(wedgePointEnum(point))
}

// desktopLifecycleReport builds the desktop.abnormal_exit.v2 report shape.
// Task 1018 silenced every disposition; task 1018-fix2 restored the call for
// the abnormal_phase disposition only (wedged/unknown have no other crash
// sink), planned exits staying read-and-clear. It remains the canonical schema
// for pre-1018 backlog and the task-736 attribution field-mapping doc.
func desktopLifecycleReport(previous desktopLifecycleObservation) crashReport {
	phase := appstats.MetricBucket(previous.Phase)
	// Task 736 (issue #39): occurredAt used to be the record's last phase
	// write — "healthy" stamped seconds after startup, hours before the death
	// it claimed to timestamp. The launcher-observed death moment is the
	// actual value; without it, the discovery moment is the honest bound
	// (death happened no later than this) and the message says so.
	occurredAt := previous.DeathAt
	deathLine := ""
	if occurredAt == "" {
		occurredAt = previous.DetectedAt
	} else {
		deathLine = fmt.Sprintf("\ndeath observed: %s (launcher, exit code %d)", previous.DeathAt, previous.ExitCode)
	}
	// Task 1027 (issue #60): the wedge point names the teardown stage the
	// shutdown watchdog was waiting on. Enumerated for remote aggregation:
	// the per-tab stage carries a live tab ID (closing_tab:<id>), which
	// would fan out into unbounded buckets, so the ID suffix is dropped
	// before appstats.MetricBucket normalizes the name. A wedged exit WITHOUT a
	// wedge point (a pre-1027 record) reports the explicit "unknown" — the
	// acceptance forbids a missing field. A non-wedged exit has no wedge
	// point at all, and the omitempty wire field stays absent rather than
	// emitting noise.
	wedgePoint := ""
	wedgeLine := ""
	if strings.EqualFold(strings.TrimSpace(previous.Phase), "wedged") {
		wedgePoint = wedgePointBucket(previous.WedgePoint)
		wedgeLine = fmt.Sprintf("\nwedge point: %s (shutdown watchdog forced exit)", wedgePoint)
	}
	// tl1786: the launcher now classifies the exit code into the death class
	// the fork's exit surfaces can produce (external TerminateProcess-class
	// kill, wails browser-crash dialog path, native NTSTATUS fault, ...).
	// Empty on pre-tl1786 evidence — the line stays absent then, byte-for-byte.
	reasonLine := ""
	if strings.TrimSpace(previous.ExitReason) != "" {
		reasonLine = fmt.Sprintf("\nexit class: %s", previous.ExitReason)
	}
	message := fmt.Sprintf(`[desktop.abnormal_exit.v2]

Reasonix found a per-process lifecycle record whose desktop process was no longer running.

--- lifecycle context ---
phase: %s
pid: %d%s%s%s
previous version: %s
previous channel: %s
started at: %s
last phase update: %s
discovered at: %s`,
		phase,
		previous.PID,
		deathLine,
		wedgeLine,
		reasonLine,
		sanitizeCrashField(previous.Version, 64),
		sanitizeCrashField(previous.Channel, 32),
		sanitizeCrashField(previous.StartedAt, 64),
		sanitizeCrashField(previous.UpdatedAt, 64),
		sanitizeCrashField(previous.DetectedAt, 64),
	)
	report := baseCrashReport("crash")
	report.SchemaVersion = 3
	report.Source = "native.lifecycle"
	report.Label = "desktop.abnormal_exit.v2"
	report.ErrorType = "AbnormalDesktopExit"
	report.ErrorMessage = "A per-process lifecycle record remained after its desktop process stopped."
	report.TopFrame = "desktop.lifecycle.v2." + phase
	report.FingerprintHint = "desktop.abnormal_exit.v2." + runtime.GOOS + "." + phase
	report.OccurredAt = sanitizeCrashField(occurredAt, 64)
	report.ProcessPID = previous.PID
	report.ExitPhase = previous.Phase
	report.WedgePoint = wedgePoint
	report.Message = sanitizeCrashText(message, maxCrashDetailBytes)
	return report
}
