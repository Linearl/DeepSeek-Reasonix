package main

import (
	"log/slog"
	"math"
	"reasonix/desktop/internal/desktop/boot"
	"strings"
)

// slowTabSwitchLogMs is the threshold below which a stage is not worth a log line. Tab
// switches happen constantly and most are fast; the ones worth seeing in desktop.log are
// the ones the user experiences as slow.
const slowTabSwitchLogMs = 150

// switchOutStagePrefix marks the stages that measure leaving a tab, and switchOutLogMs is
// their (lower) threshold - see ReportTabSwitchTiming.
const switchOutStagePrefix = "switch-out:"
const switchOutLogMs = 50

// ReportTabSwitchTiming lets the frontend publish how long a switch-tab stage took.
//
// useController already measures these stages (see loadTimed) and writes breadcrumbs, but
// breadcrumbs only reach the in-memory crash context - so a slow switch left no trace in
// desktop.log and the only way to diagnose it was to read the code and guess. This closes
// that gap with a channel the user can reproduce and the log can answer.
//
// Deliberately one-way and fire-and-forget: a diagnostic that can fail a tab switch is
// worse than no diagnostic. The threshold keeps a fast switch silent.
// ReportFrontendLog is the general form of the timing channel below: one line per
// fork-feature event the frontend wants visible in desktop.log.
//
// The fork's features are mostly frontend-side (project grouping, colour filtering, question
// search, draft persistence, paging) and had no way to reach the log at all - a frontend bug
// left nothing behind. This is that channel. feature= keeps the lines greppable and
// separable from upstream behaviour, matching the Go-side convention.
//
// Level is clamped: "warn" and "error" map through, everything else is info, so a frontend
// call cannot fabricate an error-level line. Detail is a free-form string; callers pass a
// compact key=value tail rather than a formatted sentence.
func (a *App) ReportFrontendLog(feature string, level string, message string, detail string) {
	if feature == "" || message == "" {
		return
	}
	// 任务 824 ③④: 前端 boot-timeline 事件（hydrate 到达 / UI 状态 apply）
	// 进 Go 侧收集器，汇入 boot:summary。解析失败静默丢弃——诊断通道绝不
	// 能反过来让调用方失败。随后照常打日志。
	if feature == "boot-timeline" {
		boot.BootTimelineNoteFrontendEvent(detail)
	}
	// tl1979: 前端三 stage（subscription-deliver / reducer-commit /
	// render-flush）的 turn 级计数回传行——并入 telemetry 累计面（boot-timeline
	// 同款先例：特判分支 + 失败静默，诊断通道绝不反噬调用方）。
	if feature == "turn-metrics" {
		a.noteTurnTraceFrontendMetrics(message, detail)
	}
	attrs := []any{"feature", feature}
	if detail != "" {
		attrs = append(attrs, "detail", detail)
	}
	switch level {
	case "warn":
		slog.Warn("desktop: frontend "+message, attrs...)
	case "error":
		slog.Error("desktop: frontend "+message, attrs...)
	default:
		slog.Info("desktop: frontend "+message, attrs...)
	}
}

// normalizeTimingMs converts a frontend millisecond duration (which may arrive
// as a sub-millisecond float64 from performance.now() over Wails JSON IPC) into
// a non-negative integer millisecond value. Non-finite or non-positive values
// clamp to 0; huge values clamp to math.MaxInt32 to avoid int overflow.
func normalizeTimingMs(ms float64) int {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms <= 0 {
		return 0
	}
	rounded := math.Round(ms)
	if rounded >= math.MaxInt32 {
		return math.MaxInt32
	}
	return int(rounded)
}

// ReportTabSwitchTiming accepts float64 milliseconds (tl2123): JavaScript
// numbers are IEEE-754 float64 and Wails unmarshals each bound argument with
// encoding/json. Declaring int caused every sub-millisecond performance.now()
// reading (e.g. 579.5) to fail argument parsing before entering Go, silently
// dropping startup/switch-tab history timing telemetry. The frontend now rounds
// at the source; accepting float64 here provides a tolerant fallback for older
// bundles or any fractional caller while logging clean integer milliseconds.
func (a *App) ReportTabSwitchTiming(tabID string, stage string, ms float64) {
	roundedMs := normalizeTimingMs(ms)
	// Task 196: the switch-out stages get a lower bar. Switching out of a long session
	// also resumes and releases the source tab - the user reports that direction as slow
	// too - but at 150ms a 120ms teardown is dropped silently, and that is exactly the
	// evidence needed to tell "the teardown is slow" from "nothing happened here".
	threshold := slowTabSwitchLogMs
	if strings.HasPrefix(stage, switchOutStagePrefix) {
		threshold = switchOutLogMs
	}
	if roundedMs < threshold {
		return
	}
	slog.Info("desktop: tab switch timing", "tab", tabID, "stage", stage, "ms", roundedMs)
}
