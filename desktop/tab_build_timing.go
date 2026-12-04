package main

import (
	"log/slog"
	"time"

	"reasonix/internal/agent"
)

// tl1956: tab 控制器构建/重绑（hydrate → canonical probe → resume → publish）
// 分段计时纯观测打点（零行为变更）。
//
// 2026-12-03 实测在启动窗关闭后点击打开话题（此时 boot.BootTimeline 已闭合静默），
// open authority verdict → frontend hydrate → canonical probe 之间 29.5s 零日志。
// 本 trace 挂在 buildTabControllerWithContextCore 与 rebindViaFreshBuild 两条
// 汇流路径上，把整段拆成 reconcile / config / prepare / assembly_gate / boot /
// session_load / lease / resume / post_resume / publish 十段：
//   - 单段达到 500ms 走 SlowSegmentWarnGate 限频 WARN（带段名、耗时、tab、path）；
//   - 整段结束落一条汇总行：慢打开（总耗时或任一段超阈值）打 INFO，正常快速打开
//     降级 DEBUG（默认 INFO 级 desktop.log 零新增噪音）。
var (
	tabBuildSlowSegmentThreshold = agent.DefaultSessionOpenSlowSegmentThreshold
	tabBuildSummaryInfoThreshold = agent.DefaultSessionOpenSummaryInfoThreshold
	tabBuildNow                  = time.Now
	tabBuildWarnGate             = agent.NewSlowSegmentWarnGate(agent.DefaultSessionOpenWarnCooldown)
)

var tabBuildSegmentOrder = []string{
	"reconcile",
	"config",
	"prepare",
	"assembly_gate",
	"boot",
	"session_load",
	"lease",
	"resume",
	"post_resume",
	"publish",
}

type tabBuildTrace struct {
	tabID     string
	trigger   string // "open_build" | "rebind"
	path      string
	messages  int
	startedAt time.Time
	durations map[string]time.Duration
	recorded  map[string]bool
}

func beginTabBuildTrace(tabID, trigger, path string) *tabBuildTrace {
	return &tabBuildTrace{
		tabID:     tabID,
		trigger:   trigger,
		path:      path,
		startedAt: tabBuildNow(),
		durations: make(map[string]time.Duration, len(tabBuildSegmentOrder)),
		recorded:  make(map[string]bool, len(tabBuildSegmentOrder)),
	}
}

func (t *tabBuildTrace) setPath(path string) {
	if t == nil || path == "" {
		return
	}
	t.path = path
}

func (t *tabBuildTrace) setMessages(n int) {
	if t == nil || n < 0 {
		return
	}
	t.messages = n
}

func (t *tabBuildTrace) record(segment string, d time.Duration) {
	if t == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	t.durations[segment] += d
	t.recorded[segment] = true
}

func (t *tabBuildTrace) finish(outcome string) {
	if t == nil {
		return
	}
	now := tabBuildNow()
	total := now.Sub(t.startedAt)
	if total < 0 {
		total = 0
	}
	threshold := tabBuildSlowSegmentThreshold
	anySlow := false
	gatePath := t.path
	if gatePath == "" {
		gatePath = t.tabID
	}
	for _, seg := range tabBuildSegmentOrder {
		if !t.recorded[seg] {
			continue
		}
		d := t.durations[seg]
		if d < threshold {
			continue
		}
		anySlow = true
		elapsedMs := d.Milliseconds()
		if ok, suppressed := tabBuildWarnGate.Allow(gatePath, seg, elapsedMs, now); ok {
			attrs := []any{
				"tab", t.tabID,
				"trigger", t.trigger,
				"path", t.path,
				"segment", seg,
				"elapsed_ms", elapsedMs,
				"threshold_ms", threshold.Milliseconds(),
				"messages", t.messages,
			}
			if suppressed > 0 {
				attrs = append(attrs, "suppressed", suppressed)
			}
			slog.Warn("desktop: tab open build segment slow", attrs...)
		}
	}
	summaryAttrs := []any{
		"tab", t.tabID,
		"trigger", t.trigger,
		"path", t.path,
		"outcome", outcome,
		"messages", t.messages,
		"reconcile_ms", t.durations["reconcile"].Milliseconds(),
		"config_ms", t.durations["config"].Milliseconds(),
		"prepare_ms", t.durations["prepare"].Milliseconds(),
		"assembly_gate_ms", t.durations["assembly_gate"].Milliseconds(),
		"boot_ms", t.durations["boot"].Milliseconds(),
		"session_load_ms", t.durations["session_load"].Milliseconds(),
		"lease_ms", t.durations["lease"].Milliseconds(),
		"resume_ms", t.durations["resume"].Milliseconds(),
		"post_resume_ms", t.durations["post_resume"].Milliseconds(),
		"publish_ms", t.durations["publish"].Milliseconds(),
		"total_ms", total.Milliseconds(),
	}
	if anySlow || total >= tabBuildSummaryInfoThreshold {
		slog.Info("desktop: tab open build phases", summaryAttrs...)
	} else {
		slog.Debug("desktop: tab open build phases", summaryAttrs...)
	}
}
