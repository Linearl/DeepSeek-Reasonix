package main

// tl2599（包172）启动预载名单收敛：启动健康扫描段只预载实际打开的 tab 会话。
// 用户判据（2026-12-29）：「用户没有打开的tab标签页的对话，在启动时进行初始化
// 显然是不合理的」。详见任务书 tl2599-body.md 与本文件函数注释。

import (
	"os"
	"sort"
	"strings"
)

// startupHealthScanRoster returns the session paths the startup health sweep
// may replay: the conversations this window actually holds open. A tab whose
// session file never materialized (RestoredMissingPath) drops out here.
func (a *App) startupHealthScanRoster() []string {
	a.mu.RLock()
	activeID := a.activeTabID
	tabs := make([]*WorkspaceTab, 0, len(a.tabs))
	for _, id := range a.tabOrder {
		if tab := a.tabs[id]; tab != nil {
			tabs = append(tabs, tab)
		}
	}
	// 防御：绕过 tabOrder 写进的 tab（测试/非常规路径）也进名单。
	if len(tabs) != len(a.tabs) {
		ordered := make(map[string]bool, len(a.tabOrder))
		for _, id := range a.tabOrder {
			ordered[id] = true
		}
		for id, tab := range a.tabs {
			if tab != nil && !ordered[id] {
				tabs = append(tabs, tab)
			}
		}
	}
	detached := make([]*WorkspaceTab, 0, len(a.detachedSessions))
	for _, tab := range a.detachedSessions {
		if tab != nil {
			detached = append(detached, tab)
		}
	}
	a.mu.RUnlock()
	sort.Slice(detached, func(i, j int) bool { return detached[i].ID < detached[j].ID })
	return existingSessionPaths(startupHealthRosterPaths(activeID, tabs, detached))
}

// startupHealthRosterPaths is the roster policy in one pure function: open tabs
// (active-first, then tab order) plus detached collab sessions, deduped by the
// restore dedupe key; nil/Removed/Closing/blank never enter; max_cached_tabs never gates it (A4).
func startupHealthRosterPaths(activeID string, tabs []*WorkspaceTab, detached []*WorkspaceTab) []string {
	seen := make(map[string]bool, len(tabs)+len(detached))
	out := make([]string, 0, len(tabs)+len(detached))
	add := func(tab *WorkspaceTab) {
		if tab == nil || tab.Removed || tab.Closing {
			return
		}
		path := strings.TrimSpace(tab.SessionPath)
		if path == "" {
			return
		}
		key := sessionRuntimeKey(path)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, path)
	}
	for _, tab := range orderTabsActiveFirst(tabs, activeID) {
		add(tab)
	}
	for _, tab := range detached {
		add(tab)
	}
	return out
}

// existingSessionPaths keeps only the roster paths whose transcript exists on
// disk right now. Stat cost is a few syscalls per open tab; the replay it
// gates is a full-log decode.
func existingSessionPaths(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, path := range paths {
		if info, err := os.Stat(path); err != nil || info.IsDir() {
			continue
		}
		out = append(out, path)
	}
	return out
}
