package main

import (
	"fmt"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/effort"
	"reasonix/internal/boot"
	"reasonix/internal/config"
)

// tl2087 壳-域分离后本文件只剩绑定壳与遗留兼容面：effort 切换/读取/命令的
// 算法本体在 internal/desktop/effort（Switcher/Fetcher + FetchHost/SwitchHost
// 端口，适配器在 effort_wiring.go）；壳只委托（棘轮口径不变）。wire 类型
// EffortInfo/EffortDomainView 经 effort_shims.go 别名保根。

func (a *App) Effort() EffortInfo {
	return a.EffortForTab("")
}

// effortForTabDirect is the unbounded effort read: provider entry resolution
// (per-root config snapshot plus session-binding reconcile per call; a full
// disk load before task 609 — the read machinery stays root-side as the
// config_snapshot consumer) followed by the domain capability mapping
// (effort.InfoForEntry). Task 421 bounds it behind EffortForTab (the effort
// fetch machine, effort_fetch.go); binding surfaces must go through
// EffortForTab so a stalled read cannot hang a tab switch.
func (a *App) effortForTabDirect(tabID string) EffortInfo {
	entry, err := a.currentProviderEntryForTab(tabID)
	if err != nil {
		return EffortInfo{Current: "auto", Levels: []string{}}
	}
	return effort.InfoForEntry(entry)
}

func (a *App) SetEffort(level string) error {
	return a.SetEffortForTab("", level)
}

// SetEffortForTab delegates the switch algorithm to the effort domain
// (tab resolution, fast paths, active-work refusal, async fallback spawn).
func (a *App) SetEffortForTab(tabID, level string) error {
	return a.effortSwitcher().SetForTab(effortSwitchHost{effortFetchHost{a}}, tabID, level)
}

// effortFetcher lazily returns the read machine (NewApp wires it; the guard
// only serves &App{} test literals doing single-threaded setup).
func (a *App) effortFetcher() *effort.Fetcher {
	if a.effortFetch == nil {
		a.effortFetch = effort.NewFetcher()
	}
	return a.effortFetch
}

// warmupEffortForTabs spawns the boot-time effort warmup for the restored
// tabs (tl2502; semantics on effort.Fetcher.Warmup). One background round per
// process, active-first order preserved by the caller; the cold first read
// then hits the task-1161 stale-serve fast path instead of standing in the
// reconcile walk + snapshot first load behind the 2s cap.
func (a *App) warmupEffortForTabs(tabs []*WorkspaceTab) {
	if len(tabs) == 0 {
		return
	}
	ids := make([]string, 0, len(tabs))
	for _, tab := range tabs {
		if tab != nil && tab.ID != "" {
			ids = append(ids, tab.ID)
		}
	}
	if len(ids) == 0 {
		return
	}
	go a.effortFetcher().WarmupOnce(effortFetchHost{a}, ids)
}

// effortSwitcher lazily returns the switch machine (NewApp wires it; the
// guard only serves &App{} test literals doing single-threaded setup).
func (a *App) effortSwitcher() *effort.Switcher {
	if a.effortSwitch == nil {
		a.effortSwitch = effort.NewSwitcher()
	}
	return a.effortSwitch
}

// SetAgentPresetDeprecatedNotice is returned by the deprecated execution-mode
// Wails methods. Reasonix runs one adaptive standard execution; these methods
// remain bound for one compatibility version as no-op wrappers: they never require an idle tab, never save a mode, and never rebuild an agent.
const SetAgentPresetDeprecatedNotice = "Reasonix now uses one adaptive standard execution: planning, verification, and review strength follow task risk automatically. Execution modes are no longer switchable; this call is accepted for compatibility and ignored."

func (a *App) SetTokenMode(mode string) error {
	// Deprecated no-op compatibility wrapper.
	return a.SetAgentPreset(boot.NormalizeAgentPreset(mode))
}

func (a *App) SetTokenModeForTab(tabID, mode string) error {
	// Deprecated no-op compatibility wrapper.
	return a.SetAgentPresetForTab(tabID, boot.NormalizeAgentPreset(mode))
}

// SetAgentPreset is a deprecated no-op compatibility wrapper.
func (a *App) SetAgentPreset(preset string) error {
	return a.SetAgentPresetForTab("", preset)
}

// SetAgentPresetForTab is a deprecated no-op compatibility wrapper: it accepts
// the legacy argument, does not require an idle tab, saves no mode, rebuilds
// no agent, and always succeeds with the deprecation notice.
func (a *App) SetAgentPresetForTab(tabID, preset string) error {
	normalized, err := boot.NormalizeAgentPresetErr(preset)
	if err != nil {
		return err
	}
	if tab := a.tabByID(tabID); tab == nil && strings.TrimSpace(tabID) != "" {
		return fmt.Errorf("tab %q not found", tabID)
	}
	return a.SetQualityFloorForTab(tabID, normalized)
}

// persistTabTokenMode persists the deprecated dual-write compatibility values
// (agentPreset=balanced, tokenMode=full) so one-version-old clients keep
// parsing tab state and session metas. The values are fixed; nothing reads them to alter runtime behavior.
func (a *App) persistTabTokenMode(tab *WorkspaceTab) {
	if a == nil || tab == nil {
		return
	}
	a.mu.Lock()
	a.saveTabsLocked()
	a.mu.Unlock()
	_ = a.saveTabSessionMetaForCurrentSession(tab)
}

// EffortDomainForRef resolves the effort menu domain for a model ref
// (task 1151): config.EffortMenuDomain over the resolved entry — the same
// capability mapping the dispatch path validates against, pre-filtered to
// levels that reach the wire. An unknown ref yields an empty domain; the
// editor then offers only the inherit option instead of a stale vocabulary.
// Shell loads the desktop user config; the projection is effort.DomainForRef.
func (a *App) EffortDomainForRef(ref string) EffortDomainView {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return EffortDomainView{Levels: []string{}}
	}
	return effort.DomainForRef(cfg, ref)
}

// currentProviderEntryForTab stays root-side (tl2087 定性：读路径机器——task-609
// per-root config snapshot + task-639/691 reconcile memo 的消费面，共享于
// 非 effort 面；仅分段打点格式化随迁 effort.LogReadBreakdown)。
func (a *App) currentProviderEntryForTab(tabID string) (*config.ProviderEntry, error) {
	readStart := time.Now()
	// Task 889: announce each segment to the in-flight phase trail (a no-op
	// without an EffortForTab attempt), so the timeout warn can say which
	// step a blown 2s read is standing in.
	mark := func(phase string) { a.effortPhaseMark(tabID, phase) }
	// Task 639/691: the session reconcile below is defensive healing with a
	// full disk walk (project registry reads, per-dir session path
	// validation, branch-meta sidecar loads). A settled tab re-derives the same binding on every read, so reconcileTabWithPinnedSessionMeta itself now serves the memoized outcome (tab_reconcile_memo.go) and only walks when an input that could move a binding changed.
	mark("reconcile")
	reconcileStart := time.Now()
	_, _, reconcileObs := a.reconcileTabWithPinnedSessionMetaObserved(a.tabByID(tabID), mark)
	reconcileMs := time.Since(reconcileStart)
	a.mu.RLock()
	ref := ""
	workspaceRoot := ""
	effortOverride := (*string)(nil)
	if tab := a.tabByIDLocked(tabID); tab != nil {
		ref = tab.Model
		workspaceRoot = tab.WorkspaceRoot
		effortOverride = cloneStringPtr(tab.Effort)
	}
	a.mu.RUnlock()
	// Task 609: resolve against the per-root config snapshot instead of a
	// full LoadForRoot per call — this line was the read-side hot path behind
	// EffortForTab (431-1350ms, multi-second AV outliers per task 421). The
	// snapshot reloads itself when the tracked config files change, so value
	// freshness matches a fresh load.
	reloadsBefore := a.cfgSnapshotReloadCount(workspaceRoot)
	mark("snapshot")
	snapshotStart := time.Now()
	cfg, timingInfo, err := a.cachedConfigForRootTimed(workspaceRoot, func(segment string) {
		mark("snapshot." + segment)
	})
	snapshotMs := time.Since(snapshotStart)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ref) == "" {
		ref = cfg.DefaultModel
	}
	mark("model")
	resolveStart := time.Now()
	// tl1654 (round 3): a ref naming a deleted provider no longer resurrects
	// that connection — the fallback chain moves the request to the default
	// model instead.
	resolved, _, ok := cfg.ResolveModelWithFallback(ref)
	if !ok {
		return nil, fmt.Errorf("unknown model %q", ref)
	}
	entry, ok := cfg.ResolveModel(resolved)
	if !ok {
		return nil, fmt.Errorf("unknown model %q", resolved)
	}
	resolveMs := time.Since(resolveStart)
	if effortOverride != nil {
		entry.Effort = *effortOverride
	}
	mark("done")
	// Task 639: answer "what is left of the read after the task-609 snapshot"
	// from the log instead of from code reading. The capability mapping in
	// effortForTabDirect is deliberately not a segment: it is pure in-memory table work, so any real cost shows up as total_ms exceeding the sum of the segments here.
	effort.LogReadBreakdown(effort.Breakdown{
		TabID:            tabID,
		Total:            time.Since(readStart),
		Reconcile:        reconcileMs,
		Memo:             reconcileObs.memoMs,
		Walk:             reconcileObs.walkMs,
		MemoHit:          reconcileObs.memoHit,
		Snapshot:         snapshotMs,
		SnapshotWait:     timingInfo.Wait,
		SnapshotStat:     timingInfo.Stat,
		SnapshotLoad:     timingInfo.Load,
		SnapshotReloaded: a.cfgSnapshotReloadCount(workspaceRoot) != reloadsBefore,
		Resolve:          resolveMs,
		AfterTimeout:     a.effortReadAfterTimeout(tabID),
	})
	return entry, nil
}
