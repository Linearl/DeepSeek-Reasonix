package main

// binds_diagnostics.go — tl2078 自 binds_app.go 细分新卷（diagnostics+遥测面）。\n能力诊断 3 + perf/heap 2 + metrics 6 + beacon 2 + 用量统计 1，14 方法。\n字节级 cut&paste 零行为变更；方案=docs/reasonix/issues/reports/调研报告【非诊断】/tl2078-misc卷细分方案-20261207.md（乙档已批）。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/google/pprof/profile"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"log/slog"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/applog"
	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/desktop/internal/desktop/beaconusage"
	"reasonix/desktop/internal/desktop/devinfo"
	"reasonix/internal/capdiag"
	"reasonix/internal/config"
	"reasonix/internal/plugin"
	"runtime"
	"sort"
	"time"
)

// CapabilityDiagnostics returns a read-only capability report for the active
// workspace. When includeSessionRuntime is true, connected/failed/deferred
// status is merged from the active tab Host only — no new MCP processes are
// started, and no controller rebuild or session snapshot is triggered.
func (a *App) CapabilityDiagnostics(includeSessionRuntime bool) capdiag.Report {
	root, host := a.activeDiagSnapshot(includeSessionRuntime)
	opts := capdiag.Options{Root: root, Live: false}

	if !includeSessionRuntime {
		return capdiag.Collect(opts)
	}

	opts.RuntimeHost = host
	if host == nil {
		return capdiag.CollectWithRuntimeUnavailable(opts)
	}
	return capdiag.Collect(opts)
}

// activeDiagSnapshot reads workspace root and optional Host under one lock so
// a tab switch cannot pair project A's config with project B's runtime Host.
func (a *App) activeDiagSnapshot(includeHost bool) (root string, host *plugin.Host) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.activeTabLocked()
	if tab == nil {
		return "", nil
	}
	root = tab.WorkspaceRoot
	if includeHost && tab.Ctrl != nil {
		host = tab.Ctrl.Host()
	}
	return root, host
}

func recordSettingsMetricsSnapshot(a *App, c *config.Config) {
	if a == nil || version == "dev" || c == nil {
		return
	}
	m := a.metrics.Load()
	if m == nil {
		return
	}
	m.ObserveSettingsSnapshot(c)
	m.Persist()
}

// recordDiagnosticMetric persists one bounded operational signal even when the
// native event arrives before Wails OnStartup installs the session aggregator.
func (a *App) recordDiagnosticMetric(signal, bucket string) {
	a.recordDiagnosticMetricCount(signal, bucket, 1)
}

func (a *App) recordDiagnosticMetricCount(signal, bucket string, count int) {
	if count <= 0 {
		return
	}
	if version == "dev" {
		return
	}
	m := a.metrics.Load()
	if m == nil {
		cfg, err := config.Load()
		if err != nil || !cfg.DesktopMetrics() {
			return
		}
		m = appstats.NewAggregator(config.MemoryUserDir(), version)
	}
	m.Add(signal, appstats.MetricBucket(bucket), count)
	m.Persist()
}

// flushMetrics drains the pending file from prior sessions and POSTs it, then
// clears it on success or folds it back to retry next launch. Runs at launch
// (mirroring the ping) so the current session's counts ship next time.
//
// tl2262: an unconfigured crash_report_endpoint (the fork default) keeps the
// pending file untouched — no rename, no POST, no fold-back churn.
func (a *App) flushMetrics() {
	if version == "dev" {
		return
	}
	if appstats.Endpoint() == "" {
		return
	}
	cfg, err := config.Load()
	if err != nil || !cfg.DesktopMetrics() {
		return
	}
	path := filepath.Join(config.MemoryUserDir(), appstats.PendingFile)
	temp := path + ".sending"
	appstats.PendingMu.Lock()
	if os.Rename(path, temp) != nil {
		appstats.PendingMu.Unlock()
		return // nothing pending
	}
	appstats.PendingMu.Unlock()
	flat := appstats.Flatten(appstats.ReadCounters(temp))
	device := devinfo.CollectDeviceInfo()
	runtimeContext := webRuntimeContextForTelemetry(500 * time.Millisecond)
	payload := appstats.Payload{
		Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH, Channel: channel,
		OSBuild: device.OSBuild, OSRevision: device.OSRevision,
		DistroID: device.DistroID, DistroVersion: device.DistroVersion,
		KernelVersion: device.KernelVersion, SessionType: device.SessionType,
		RuntimeEngine: runtimeContext.Engine, RuntimeVersion: runtimeContext.RuntimeVersion,
		GPUMode: runtimeContext.GPUMode, Counters: flat,
	}
	if id, err := installID(); err == nil {
		payload.InstallID = id
	}
	if len(flat) == 0 || postMetrics(a.bootContext(), payload) {
		_ = os.Remove(temp)
		return
	}
	appstats.PendingMu.Lock()
	pending := appstats.ReadCounters(path)
	pending.Merge(appstats.ReadCounters(temp))
	appstats.WriteCounters(path, pending)
	appstats.PendingMu.Unlock()
	_ = os.Remove(temp)
}

func postMetrics(ctx context.Context, p appstats.Payload) bool {
	// tl2262: belt and suspenders — the flush gates on the same resolution, but
	// no caller may turn an unconfigured endpoint into a network request.
	endpoint := appstats.Endpoint()
	if endpoint == "" {
		return false
	}
	body, err := json.Marshal(p)
	if err != nil {
		return false
	}
	c, err := httpClient()
	if err != nil {
		return false
	}
	c.Timeout = appstats.PostTimeout
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode < 300
}

// PerfTimeSeries serves the monitoring panel's WS chart (task 338). windowMinutes
// is clamped to (0, 48h]; 0 or a bogus value falls back to the last hour.
func (a *App) PerfTimeSeries(windowMinutes int) PerfTimeSeriesView {
	if windowMinutes <= 0 || windowMinutes > 48*60 {
		windowMinutes = 60
	}
	view := PerfTimeSeriesView{Points: []PerfPoint{}, IntervalSeconds: 5}
	if cfg, err := config.Load(); err == nil && cfg != nil {
		view.Enabled = cfg.Agent.ExperimentalPerfMonitor
		if cfg.Agent.PerfMonitorIntervalSeconds > 0 {
			view.IntervalSeconds = cfg.Agent.PerfMonitorIntervalSeconds
		}
	}
	samples, err := readPerfSamples(perfMonitorDir(), time.Duration(windowMinutes)*time.Minute, time.Now())
	if err != nil {
		return view
	}
	for _, sample := range samples {
		view.Points = append(view.Points, PerfPoint{
			TS:           sample.TS,
			WorkingSetMB: sample.WorkingSetMB,
			HeapInuseMB:  sample.HeapInuseMB,
			Goroutines:   sample.Goroutines,
			Handles:      sample.Handles,
			CPUPercent:   sample.CPUPercent,
			EventsMB:     sample.EventsMB,
		})
	}
	view.Available = len(view.Points) > 0
	return view
}

// SampleHeapBreakdown samples the live heap (same write as the old heap
// button — the pprof file remains on disk for export) and returns the
// category split for the pie chart (task 338).
func (a *App) SampleHeapBreakdown() (HeapBreakdownView, error) {
	view := HeapBreakdownView{Categories: []HeapCategory{}}
	helper := &perfMonitor{dir: perfMonitorDir()}
	path := helper.writeHeapProfile(time.Now())
	if path == "" {
		return view, fmt.Errorf("heap profile could not be written under %s", perfMonitorDir())
	}
	view.Path = path
	if info, err := os.Stat(path); err == nil {
		view.SampledAt = info.ModTime().UTC().Format(time.RFC3339)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return view, fmt.Errorf("read heap profile: %w", err)
	}
	parsed, err := profile.ParseData(data)
	if err != nil {
		return view, fmt.Errorf("parse heap profile: %w", err)
	}
	categories, total := aggregateHeapProfile(parsed)
	view.Categories = categories
	view.TotalBytes = total
	return view, nil
}

// ExportScrollDiagnostics validates a local, content-free trace, asks the user
// where to save it, and writes a ZIP. It performs no network requests.
func (a *App) ExportScrollDiagnostics(payload string) (string, error) {
	archive, reportID, err := buildScrollDiagnosticsArchive(payload)
	if err != nil {
		return "", err
	}
	if a.ctx == nil {
		return "", nil
	}
	defaultFilename := fmt.Sprintf("reasonix-scroll-diagnostics-%s.zip", reportID[:8])
	path, err := wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
		Title:                "Export scroll diagnostics",
		DefaultDirectory:     dialogDefaultDirectory(a.activeWorkspaceRoot()),
		DefaultFilename:      safeExportFilename(defaultFilename),
		CanCreateDirectories: true,
		Filters:              exportFileFilters("application/zip", ".zip"),
	})
	if err != nil || path == "" {
		return "", err
	}
	if filepath.Ext(path) == "" {
		path += ".zip"
	}
	if err := a.SaveExportFile(path, string(archive), false); err != nil {
		return "", err
	}
	return path, nil
}

// ExportLogs packages local application logs and the same read-only diagnostic
// snapshots shown in DiagnosticsSettingsPage into a timestamped ZIP archive
// under <MemoryUserDir>/export-log/. Binding-shell delegate (D14): packaging
// and rollback cleanup live in desktop/internal/desktop/applog.
func (a *App) ExportLogs() (string, error) {
	return applog.ExportLogs(applog.ExportLogsOptions{
		Version:     version,
		Diagnostics: collectExportDiagnostics(a),
	})
}

func collectExportDiagnostics(a *App) map[string]any {
	if a == nil {
		return nil
	}
	return map[string]any{
		"capability-diagnostics.json": a.CapabilityDiagnostics(false),
		"runtime-doctor.json":         a.RuntimeDoctor(),
		"crash-pending.json":          a.CrashPendingDiagnostics(),
	}
}

// UsageStats 用量统计面板聚合（前端 UsageStatsPanel；appstats 纯函数包）。
func (a *App) UsageStats(req appstats.UsageStatsRequest) (appstats.UsageStatsRange, error) {
	return appstats.UsageStats(req)
}

// sendBeacons is the startup entry: schedule one beacon round after the
// jitter window. It never blocks startup and never writes on the way out —
// if the process exits during the wait the round is silently dropped and the
// next launch reschedules it (the daily claim only records successes, so the
// day's daily ping still goes out on that later launch). Every gate decision
// and the schedule itself land in desktop.log (tl1998 r2).
func (a *App) sendBeacons() {
	cfg, err := config.Load()
	if err != nil {
		slog.Warn("desktop: beacon round skipped", "reason", "config load failed", "err", err)
		return
	}
	if allowed, reason := beaconReportingAllowed(cfg); !allowed {
		slog.Warn("desktop: beacon round skipped", "reason", reason, "phase", "scheduled")
		return
	}
	delay := beaconJitter(beaconJitterMax)
	slog.Info("desktop: beacon round scheduled", "delay_s", delay.Seconds(), "endpoint", beaconTarget())
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-a.bootContext().Done():
			timer.Stop()
			return
		}
		// Fail-closed re-check: the switch or the environment may have changed
		// during the wait.
		cfg, err = config.Load()
		if err != nil {
			slog.Warn("desktop: beacon round skipped", "reason", "config load failed", "err", err, "phase", "rechecked")
			return
		}
		if allowed, reason := beaconReportingAllowed(cfg); !allowed {
			slog.Warn("desktop: beacon round skipped", "reason", reason, "phase", "rechecked")
			return
		}
	}
	a.deliverBeacons()
}

// deliverBeacons performs the actual boot/daily/counters round. Split from
// sendBeacons so tests can exercise the payload path without the wait.
//
// The counters drain claims whatever earlier rounds accumulated and ships it;
// this round's own increments (boot_channel, beacon_daily) are recorded after
// the drain, so they ride the NEXT round's counters payload — a launch never
// mixes its own fresh counts into the flush it triggers.
func (a *App) deliverBeacons() {
	id, err := installID()
	if err != nil {
		slog.Warn("desktop: beacon round skipped", "reason", "install id unavailable", "stage", "install_id", "err", err)
		return
	}
	// tl2064: the theme-mode bucket reads the persisted preference (config is
	// the only truth; no UI state). A load failure degrades to the unknown
	// bucket — the beacon never blocks or errors on its own bookkeeping.
	cfg, err := config.Load()
	if err != nil {
		cfg = nil
	}
	// Counters first: claim the accumulated counts so a crashed send cannot
	// double-report, then ship them at the end (after the fold-back decision).
	drained := drainBeaconCounters()

	var pubIP string
	if beaconPublicIPResolver != nil {
		pubIP = beaconPublicIPResolver.Resolve(a.bootContext())
	}

	envelope := beaconEnvelope{
		Event:     "boot",
		InstallID: id,
		Version:   version,
		// tl2018 second contract fix: the receiver's SAFE validation accepts the
		// dash form only ("windows-amd64" — the shape in the tl1997 deployment
		// report's T4 example; the slash form POSTs fine otherwise and comes
		// back 422, verified live 2026-12-04). Platform stays content-free.
		Platform: runtime.GOOS + "-" + runtime.GOARCH,
		Surface:  "desktop",
		Theme:    beaconThemeValue(cfg),
		TS:       time.Now().UTC().Format(time.RFC3339),
		PublicIP: pubIP,
	}
	_ = postBeacon(a.bootContext(), "boot", envelope)

	// Daily ping: at most one successful send per calendar day. The claim is
	// written only after the POST succeeded, so a failed or missed attempt
	// (shutdown during the jitter wait) retries on the next launch.
	day := time.Now().Format("2006-01-02")
	if beaconDailyClaimDate() == day {
		recordBeaconCounter("beacon_daily", "claim_hit", 1)
	} else {
		daily := envelope
		daily.Event = "daily"
		if err := postBeacon(a.bootContext(), "daily", daily); err == nil {
			writeBeaconDailyClaim(day)
			recordBeaconCounter("beacon_daily", "sent", 1)
		}
	}
	// Example signal (tl1998 phase 1 ships the framework plus two
	// self-observation signals; the list grows on demand). Recorded after the
	// drain, riding the next round.
	recordBeaconCounter("boot_channel", beaconChannelBucket(), 1)

	usageOn := beaconUsageEnabled(cfg)
	if !usageOn {
		// Fail-closed: if experimental_beacon_usage_signals was turned off
		// (or defaults off), strip any queued tl2122 usage signals so nothing
		// leaks onto the wire or folds back.
		delete(drained, beaconusage.SignalPanelOpen)
		delete(drained, beaconusage.SignalDockTab)
		delete(drained, beaconusage.SignalLabNonDefaultGroup)
	}

	counters := make([]beaconCounter, 0, len(drained)*2)
	for signal, buckets := range drained {
		for bucket, count := range buckets {
			if isBeaconUsageSignal(signal) {
				if err := beaconusage.ValidateUsageCounter(signal, bucket, count); err != nil {
					continue
				}
			}
			counters = append(counters, beaconCounter{Signal: signal, Bucket: bucket, Count: count})
		}
	}

	// tl2122: lab_nondefault_group is evaluated from authoritative Go config
	// at most once per calendar day (mirrors the daily claim: written only
	// after a successful counters POST; the snapshot never enters the drained
	// fold-back map, so a failed send retries the drained counts next round
	// and re-appends the snapshot exactly once).
	var sentLabGroups bool
	if usageOn && beaconLabGroupsClaimDate() != day {
		labGroups := beaconusage.CountLabNonDefaultByGroup(cfg)
		if len(labGroups) > 0 {
			groupNames := make([]string, 0, len(labGroups))
			for g := range labGroups {
				groupNames = append(groupNames, g)
			}
			sort.Strings(groupNames)
			for _, g := range groupNames {
				n := labGroups[g]
				if err := beaconusage.ValidateUsageCounter(beaconusage.SignalLabNonDefaultGroup, g, n); err != nil {
					continue
				}
				counters = append(counters, beaconCounter{
					Signal: beaconusage.SignalLabNonDefaultGroup,
					Bucket: g,
					Count:  n,
				})
				sentLabGroups = true
			}
		}
	}

	if len(counters) == 0 {
		return
	}
	payload := beaconCountersPayload{beaconEnvelope: envelope, Counters: counters}
	payload.Event = "counters"
	if err := postBeacon(a.bootContext(), "counters", payload); err != nil {
		// The lab-group snapshot rode this failed POST; claiming the day now
		// would make the retry skip it — exactly the double-report hole the
		// daily claim exists to close. Leave the claim untouched so the next
		// round re-evaluates the snapshot against the fresh config, and let
		// fold-back restore the drained non-usage counts.
		foldBackBeaconCounters(drained)
	} else if sentLabGroups {
		writeBeaconLabGroupsClaim(day)
	}
}

// normalizeUnixMs converts a JS number timestamp (float64 over Wails JSON IPC)
// into a non-negative Unix millisecond int64 (tl2123 same-class float fallback
// for tl2122 beacon usage signals). IEEE-754 float64 represents integers
// exactly up to 2^53 (~year 287,396 AD). Non-finite or non-positive values map
// to 0 so beaconusage.DedupTracker falls back to Go's own clock.
func normalizeUnixMs(tsUnixMs float64) int64 {
	if math.IsNaN(tsUnixMs) || math.IsInf(tsUnixMs, 0) || tsUnixMs <= 0 {
		return 0
	}
	const maxSafeUnixMs = 1 << 53
	rounded := math.Round(tsUnixMs)
	if rounded >= maxSafeUnixMs {
		return maxSafeUnixMs
	}
	return int64(rounded)
}

// RecordBeaconUsage records one anonymous tl2122 usage signal (panel_open or
// dock_tab) onto the existing beacon counters channel. Binding-shell delegate
// (D14): allowlist validation and anti-duplicate tracking live in
// desktop/internal/desktop/beaconusage. Default-off fail-closed via
// [desktop].experimental_beacon_usage_signals. Accepts float64 so Wails JSON
// argument parsing never rejects a fractional JS timestamp (tl2123).
func (a *App) RecordBeaconUsage(signal, bucket string, tsUnixMs float64) {
	recordBeaconUsageEvent(signal, bucket, normalizeUnixMs(tsUnixMs))
}

// RecordUIPerf records one turn's frontend latency summary as anonymous
// (signal, bucket) counters — same privacy posture as the event-stream
// metrics: bounded enums only, never content.
func (a *App) RecordUIPerf(signals map[string]string) {
	for signal, bucket := range filterUIPerfSignals(signals) {
		a.recordDiagnosticMetric(signal, bucket)
	}
}
