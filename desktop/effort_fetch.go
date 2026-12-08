package main

import (
	"reasonix/desktop/internal/desktop/effort"
)

// tl2087 壳-域分离后本文件只剩绑定壳与 compaction 探针取数面：读缓存/
// stale-serve/单飞刷新/2s 超时机器本体在 internal/desktop/effort（Fetcher +
// FetchHost 端口，适配器在 effort_wiring.go）。

// EffortForTab returns the effort control state for a tab — the binding shell
// over the effort read machine (task 421 bounded fetch, task 1161 fast path,
// tl1702 compaction skip; semantics documented on effort.Fetcher.ForTab).
func (a *App) EffortForTab(tabID string) EffortInfo {
	return a.effortFetcher().ForTab(effortFetchHost{a}, tabID)
}

// compactionRunningForTab reports whether the tab's controller has a
// compaction pass in flight (tl1702). No controller / no capability = false.
// The probe is 取数面（tabAndCtrlForUsage 留根）：fake or older controllers
// without the capability simply report "not compacting" (pre-tl1702 behavior).
func (a *App) compactionRunningForTab(tabID string) bool {
	_, ctrl := a.tabAndCtrlForUsage(tabID)
	probe, ok := ctrl.(effort.CompactionProbe)
	if !ok {
		return false
	}
	return probe.CompactionRunning()
}
