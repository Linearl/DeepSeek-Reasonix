package main

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
	"reasonix/internal/secrets"
)

func (a *App) Effort() EffortInfo {
	return a.EffortForTab("")
}

// effortForTabDirect is the unbounded effort read: provider entry resolution
// (per-root config snapshot plus session-binding reconcile per call; a full
// disk load before task 609) followed by capability mapping. Task 421 bounds it behind EffortForTab in effort_fetch.go; binding surfaces must go through EffortForTab so a stalled read cannot hang a tab switch.
func (a *App) effortForTabDirect(tabID string) EffortInfo {
	entry, err := a.currentProviderEntryForTab(tabID)
	if err != nil {
		return EffortInfo{Current: "auto", Levels: []string{}}
	}
	cap := config.EffortCapabilityForEntry(entry)
	if !cap.Supported {
		return EffortInfo{Supported: false, Current: "auto", Default: cap.Default, Levels: []string{}}
	}
	// Task 1161a: the composer menu reads EffortMenuDomain — the same
	// capability mapping the dispatch path validates against, pre-filtered to
	// levels that reach the wire. The raw vocabulary and the wire can drift
	// (a thinking-locked entry keeps the full depth menu but the runtime drops
	// every non-default level with a boot warning), and a level that would
	// never be honoured must never render as pickable. Both surfaces the
	// composer reads (levels and the labelled options) are filtered from this
	// single source, in lockstep with the settings surfaces that already read
	// EffortMenuDomain (task 1151).
	levels := cap.Levels
	if levels == nil {
		levels = []string{}
	}
	options := config.ReasoningCapabilityForEntry(entry).Options
	menu, _ := config.EffortMenuDomain(entry)
	if menu != nil {
		levels = menu
		if len(options) > 0 {
			allowed := make(map[string]bool, len(menu))
			for _, level := range menu {
				allowed[strings.ToLower(strings.TrimSpace(level))] = true
			}
			filtered := make([]provider.ReasoningOption, 0, len(options))
			for _, option := range options {
				if allowed[strings.ToLower(strings.TrimSpace(option.ID))] {
					filtered = append(filtered, option)
				}
			}
			options = filtered
		}
	}
	return EffortInfo{Supported: true, Current: config.EffortDisplay(entry), Default: cap.Default, Levels: levels, Options: options, AliasFold: cap.AliasFold}
}

func (a *App) SetEffort(level string) error {
	return a.SetEffortForTab("", level)
}

func (a *App) SetEffortForTab(tabID, level string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		if strings.TrimSpace(tabID) == "" {
			entry, err := a.currentProviderEntryForTab("")
			if err != nil {
				return err
			}
			effort, err := config.NormalizeEffort(entry, level)
			if err != nil {
				return err
			}
			return a.applyProviderEffortConfig(entry, effort)
		}
		return fmt.Errorf("tab %q not found", tabID)
	}
	// tl1388: resolve the effective tab id once — the "" alias means "the
	// active tab" and must not leak into the async bookkeeping (in-flight map
	// key, logs, test waits) as an empty key.
	tabID = tab.ID
	// Fast paths serialize with the other rebuild paths (see runtimeRebuildMu):
	// the per-request override must not land on a controller an in-flight
	// rebuild is about to replace, so even a fast-path-capable switch waits out
	// a running rebuild. switchStarted feeds the fast-path elapsed_ms lines
	// (task 148) so an effort-vs-model fast-path comparison reads from logs
	// directly; the fallback path keeps its own runtime build end line.
	switchStarted := time.Now()
	a.runtimeRebuildMu.Lock()
	tab.turnStartMu.Lock()
	handled, err := a.tryEffortFastPaths(tab, tabID, level, switchStarted)
	if err != nil || handled {
		a.runtimeRebuildMu.Unlock()
		tab.turnStartMu.Unlock()
		return err
	}
	a.runtimeRebuildMu.Unlock()
	tab.turnStartMu.Unlock()
	// Keep the active-work refusal synchronous (the pre-tl1388 contract): the
	// guard read is cheap, and the caller formats this error into the composer's
	// busy hint — deferring it to the background rebuild would turn an
	// immediate "finish or cancel the turn" answer into a silent accept. The
	// goroutine re-checks under the locks, so a turn starting after this read
	// still refuses the rebuild; the pre-check only makes refusals faster, it
	// never admits a build the guard would decline.
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), "effort"); err != nil {
		return err
	}
	// Task 1301, made asynchronous by tl1388: reaching this point = both fast
	// paths declined (a recovery-forked session keeps its reanchor semantics,
	// or the provider cannot vary depth per request) and the fallback used to
	// hold this call — and the composer with it — for the full runtime
	// rebuild, seconds on recovery forks. The rebuild now runs on a background
	// goroutine (spawnAsyncEffortRebuild): this call returns at once, the
	// "applying" transition lights now and settles when the rebuild lands
	// (runtime:rebuilt is the fence, effort:settled the backstop for exits
	// that never swap). Fast paths never emit, so normal sessions keep their
	// instant no-feedback behavior.
	a.notifyTabEffortApplying(tab)
	a.spawnAsyncEffortRebuild(tab, tabID, level, switchStarted)
	return nil
}

// asyncEffortRebuildState tracks one tab's background effort rebuild loop
// (tl1388). latest holds a level requested while a rebuild was already in
// flight; the running loop rebuilds for it after the in-flight swap lands.
// Guarded by App.asyncEffortMu.
type asyncEffortRebuildState struct {
	latest string
}

// spawnAsyncEffortRebuild runs the fallback rebuild for an effort switch on a
// background goroutine (tl1388). A switch arriving while a rebuild is already
// running for the same tab coalesces onto it (latest level wins) instead of
// stacking goroutines or blocking on the rebuild mutex: the second
// SetEffortForTab call returns immediately and the loop rebuilds for the new
// level after the first swap lands.
func (a *App) spawnAsyncEffortRebuild(tab *WorkspaceTab, tabID, level string, switchStarted time.Time) {
	a.asyncEffortMu.Lock()
	if st, ok := a.asyncEffortRebuild[tabID]; ok {
		st.latest = level
		a.asyncEffortMu.Unlock()
		slog.Info("desktop: effort switch", "tab", tabID, "path", "fallback-async-coalesced", "level", level, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 148/tl1388: the running rebuild lands at this level afterwards; elapsed_ms: task 148.
		return
	}
	st := &asyncEffortRebuildState{latest: level}
	if a.asyncEffortRebuild == nil {
		a.asyncEffortRebuild = make(map[string]*asyncEffortRebuildState)
	}
	a.asyncEffortRebuild[tabID] = st
	a.asyncEffortMu.Unlock()
	slog.Info("desktop: effort switch", "tab", tabID, "path", "fallback-async", "level", level, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 148/tl1388: the call returns here and the rebuild settles later (paired against the runtime build end path=fallback line); elapsed_ms: task 148.
	procutil.GoSafe("async-effort-rebuild", func() { a.runAsyncEffortRebuild(tab, tabID, st, switchStarted) }, a.panicSink)
}

// runAsyncEffortRebuild drains one tab's background effort rebuild loop: each
// iteration rebuilds for the latest requested level and exits when no new
// request arrived while the last rebuild ran. The consume and the map-entry
// removal happen under asyncEffortMu together, so a request arriving around
// the exit decision either lands in the entry before its removal (and is
// drained by this loop) or finds no entry and spawns a fresh goroutine.
func (a *App) runAsyncEffortRebuild(tab *WorkspaceTab, tabID string, st *asyncEffortRebuildState, switchStarted time.Time) {
	for {
		a.asyncEffortMu.Lock()
		level := st.latest
		st.latest = ""
		if level == "" {
			delete(a.asyncEffortRebuild, tabID)
			a.asyncEffortMu.Unlock()
			return
		}
		a.asyncEffortMu.Unlock()
		// The tab may have been closed (or torn down and recreated) while a
		// rebuild queued; rebuilding into a stale tab would only fail
		// authorization late and noisy. Drop the pending request with the tab.
		// Shutdown is NOT an exit condition here: the synchronous path ran with
		// a nil App.ctx (bootContext falls back) and boot.Build drives its own
		// cancellation, so only the tab identity gates this exit.
		a.mu.RLock()
		gone := tab.removed || a.tabs[tab.ID] != tab
		a.mu.RUnlock()
		if gone {
			a.asyncEffortMu.Lock()
			st.latest = ""
			delete(a.asyncEffortRebuild, tabID)
			a.asyncEffortMu.Unlock()
			return
		}
		handled, err := a.rebuildTabEffortFallback(tab, tabID, level, switchStarted)
		switch {
		case handled && err == nil:
			// A fast path served the switch after all (the caller's decline
			// went stale) — no rebuild, no runtime:rebuilt fence; settle the
			// applying transition explicitly.
			a.notifyTabEffortSettled(tab)
		case err != nil:
			// Same failure surface the synchronous path had via the call's
			// error return, just delivered through the tab sink now that no
			// call is in flight to carry it: redact (effort rebuild errors can
			// echo provider config), warn, settle the applying transition.
			// The warn/settled precede the in-flight deregistration so a waiter
			// that sees the entry gone has also seen the failure land.
			text := secrets.RedactError(err)
			slog.Warn("desktop: async effort rebuild failed", "tab", tabID, "level", level, "err", text)
			a.warnForTab(tabID, "effort: "+text)
			a.notifyTabEffortSettled(tab)
			a.asyncEffortMu.Lock()
			st.latest = ""
			delete(a.asyncEffortRebuild, tabID)
			a.asyncEffortMu.Unlock()
			return
		}
		// Swap landed: swapEffortController already emitted the runtime:rebuilt
		// fence (the primary clear of the applying transition). Loop for any
		// coalesced switch.
	}
}

// effortRebuildInFlight reports whether a background effort rebuild is queued
// or running for tabID (tl1388). Tests wait it out before asserting on the
// swapped controller; nothing in production polls it.
func (a *App) effortRebuildInFlight(tabID string) bool {
	a.asyncEffortMu.Lock()
	defer a.asyncEffortMu.Unlock()
	_, ok := a.asyncEffortRebuild[tabID]
	return ok
}

// rebuildTabEffortFallback is the fallback rebuild for an effort switch: both
// fast paths declined, so the tab's controller is rebuilt around the new
// depth. It acquires the rebuild locks itself so it can run on the background
// goroutine (tl1388); callers must NOT hold runtimeRebuildMu or
// tab.turnStartMu. It reports whether a fast path ended up serving the switch
// (see the re-check below) and, otherwise, the rebuild/swap error.
func (a *App) rebuildTabEffortFallback(tab *WorkspaceTab, tabID, level string, switchStarted time.Time) (bool, error) {
	pendingSequence := a.deferredRebuildSequence(tab.ID)
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	tab.turnStartMu.Lock()
	defer tab.turnStartMu.Unlock()
	// Re-check under the locks: the caller's decline can be stale by the time
	// this goroutine acquires them — an overlapping path may have applied the
	// level meanwhile. A same-level or per-request hit settles without a
	// pointless build (which would also leave the applying transition waiting
	// on a swap that never changes anything).
	if handled, err := a.tryEffortFastPaths(tab, tabID, level, switchStarted); err != nil || handled {
		return handled, err
	}
	// Task 1301: reaching this point = both fast paths declined (a
	// recovery-forked session keeps its reanchor semantics, or the provider
	// cannot vary depth per request); the applying transition was lit by the
	// caller before this goroutine spawned, and the swap's runtime:rebuilt
	// fence settles it.
	prevPath := a.reconciledSessionPathForTab(tab)
	if prevPath == "" {
		prevPath = a.currentSessionPathFor(tab)
	}
	// Recomputing prevPath after this attach would be a dead store: it is
	// unconditionally derived again after ensureTabControllerWorkspace below.
	if a.controllerForTab(tab) == nil && prevPath != "" {
		a.attachExistingSessionRuntime(tab, prevPath, a.ctx)
	}
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), "effort"); err != nil {
		return false, err
	}
	if err := a.ensureTabControllerWorkspace(tab); err != nil {
		return false, err
	}
	prevPath = a.reconciledSessionPathForTab(tab)
	if prevPath == "" {
		prevPath = a.currentSessionPathFor(tab)
	}
	if a.controllerForTab(tab) == nil && prevPath != "" && a.attachExistingSessionRuntime(tab, prevPath, a.ctx) {
		prevPath = a.reconciledSessionPathForTab(tab)
		if prevPath == "" {
			prevPath = a.currentSessionPathFor(tab)
		}
		if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), "effort"); err != nil {
			return false, err
		}
	}
	snap := a.tabRuntimeSnapshot(tab)
	runtime := snap.normalizedRuntime()
	entry, err := a.currentProviderEntryForTab(tabID)
	if err != nil {
		return false, err
	}
	modelRef := entry.Name + "/" + entry.Model
	effort, err := config.NormalizeEffort(entry, level)
	if err != nil {
		return false, err
	}
	var carried []provider.Message
	oldCtrl := a.controllerForTab(tab)
	if oldCtrl != nil {
		if prevPath == "" {
			prevPath = oldCtrl.SessionPath()
		}
		if err := a.ensureTabSessionLeaseForRebuild(tab, prevPath, "effort"); err != nil {
			return false, err
		}
		if err := a.snapshotTabForAction(tab, "changing effort"); err != nil {
			return false, err
		}
		prevPath = sessionPathAfterSnapshot(oldCtrl, prevPath)
		carried = oldCtrl.History()
	}
	sharedHost := a.lookupSharedHost(snap.sharedHostKey)
	runtimeBuildStart := time.Now()
	slog.Info("desktop: runtime build begin", "tab", tabID, "trigger", "set-effort", "model", modelRef, "effort", level, "autopilot", tab.autopilot) // task 196: name who is building a runtime, so a startup burst can be attributed instead of inferred.
	defer logRuntimeBuildEnd("set-effort", runtimeBuildStart, sharedHost != nil, "path", "fallback")                                                 // task 334: reaching the build = both fast paths declined; reason rides the agent: effort override declined line.
	newCtrl, err := a.buildEffortController(tab, tabID, modelRef, effort, snap, runtime, oldCtrl, sharedHost)
	if err != nil {
		return false, err
	}
	return false, a.swapEffortController(tab, newCtrl, oldCtrl, modelRef, effort, prevPath, runtime, pendingSequence, carried)
}

// tryEffortFastPaths attempts the same-level short circuit and the
// per-request effort override; it reports whether the switch was handled
// without a rebuild. Callers hold runtimeRebuildMu and tab.turnStartMu.
func (a *App) tryEffortFastPaths(tab *WorkspaceTab, tabID, level string, switchStarted time.Time) (bool, error) {
	// Same-level short circuit, before any attach/workspace side effects:
	// switching to the depth this tab already runs must not pay for a full
	// runtime rebuild (nor even re-enter the attach/workspace paths). tab.effort holds the depth the tab currently runs — seeded from the provider entry at attach time and rewritten by every effort/model switch.
	if tab.effort != nil {
		if entry, err := a.currentProviderEntryForTab(tabID); err == nil {
			if effort, err := config.NormalizeEffort(entry, level); err == nil &&
				strings.EqualFold(strings.TrimSpace(*tab.effort), effort) {
				slog.Info("desktop: effort switch", "tab", tabID, "path", "fast-same-level", "level", effort, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 334: fast path observability (paired against runtime build end path=fallback); elapsed_ms: task 148.
				return true, nil
			}
		}
	}
	// Per-request fast path: providers whose effort vocabulary is request-
	// scoped (provider.Request.EffortOverride) take the new depth on the next
	// call, so switching costs no rebuild at all. Providers that cannot vary depth per request return false here and fall through to the build+swap path below, which keeps re-anchoring semantics (recovery branches, snapshot) identical to the model switch.
	if ctrl := a.controllerForTab(tab); ctrl != nil {
		if entry, err := a.currentProviderEntryForTab(tabID); err == nil {
			effort, nerr := config.NormalizeEffort(entry, level)
			if nerr != nil && !config.IsEffortNotConfigurable(nerr) {
				// Task 354: an unsupported level is a usage error — fail fast
				// with no build instead of paying the full rebuild for a level
				// the provider never offered. The capability-class (not-configurable) error keeps falling through to rebuild.
				return false, nerr
			}
			if nerr == nil {
				if setter, ok := ctrl.(interface {
					SetSessionEffortOverride(string) bool
				}); ok && setter.SetSessionEffortOverride(effort) {
					a.mu.Lock()
					tab.effort = &effort
					a.mu.Unlock()
					slog.Info("desktop: effort switch", "tab", tabID, "path", "fast-per-request", "level", effort, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 334: fast path observability; declines log on the agent side with reason; elapsed_ms: task 148.
					return true, nil
				}
			} else {
				// tl1653: the capability-class fall-through used to be silent —
				// a rebuild followed with zero fast-path trace, indistinguishable
				// from the agent-side declines (which do log). Name the branch.
				slog.Info("desktop: effort switch", "tab", tabID, "path", "fast-skipped-not-configurable", "level", level, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 148: elapsed_ms.
			}
		} else {
			// tl1653: a failed entry read also skipped the fast path silently
			// and paid the rebuild below. Log the read failure so the decline
			// trail names its cause instead of vanishing (20261116 incident:
			// zero "effort override declined" lines across a 19.7s fallback).
			slog.Warn("desktop: effort switch", "tab", tabID, "path", "fast-skipped-entry-read-failed", "level", level, "err", secrets.RedactError(err), "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 148: elapsed_ms.
		}
	} else {
		// tl1653: a tab without a live controller (restored/detached runtime —
		// the 20261116 incident shape: an open-topic tab whose history loaded
		// cold, no runtime attached) skips the per-request arm entirely and
		// pays the rebuild in the caller's fallback. That silent exit is why
		// the incident's full logs had zero "effort override declined" lines:
		// the decline never reached the agent. Name it.
		slog.Info("desktop: effort switch", "tab", tabID, "path", "fast-skipped-no-controller", "level", level, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 148: elapsed_ms.
	}
	return false, nil
}

// buildEffortController builds the replacement controller for an effort
// switch (both fast paths declined; the fallback reason rides the agent line).
func (a *App) buildEffortController(tab *WorkspaceTab, tabID, modelRef string, effort string, snap tabRuntimeSnapshot, runtime normalizedTabRuntime, oldCtrl control.SessionAPI, sharedHost *plugin.Host) (*control.Controller, error) {
	// Task 974: hand the outgoing controller's background-job manager and
	// write lease to the replacement (same handoff as the task-890 model
	// swap) so background jobs survive the rebuild; nil/nil falls back to a
	// fresh pair — pre-974 behavior.
	handoffJobs, handoffLease := jobsHandoffFrom(oldCtrl)
	// tl1660: feed the 363A runtime-reuse pool into the effort rebuild (same
	// shape as the model-switch rebuild in app_model.go). An effort switch
	// changes only the wire's reasoning depth — skill/command/hook discovery
	// and the prompt re-scan are effort-independent, so the 20261117 incident's
	// 14-30s builds (skills 8.5-13s + agent:tools 1.6-2.6s per boot: stage
	// timings) are pure rediscovery tax. Acquire the OUTGOING generation's
	// assembly; publish the fresh one under the post-switch identity.
	// tl1859（方案A）：键放宽为 root-only——effort 本就不进复用内容，键里也
	// 不再有 model/effort 维度，出向/入向天然同键。ReuseAssembly 仅在池冷时
	// 为 nil，构建退化为 boot.Build 同形。
	reuseAssembly := a.acquireRuntimeAssembly(runtimeAssemblyKeyForTab(snap.workspaceRoot))
	buildSegmentStart := time.Now()
	newCtrl, assembly, err := boot.BuildWithAssembly(a.bootContext(), boot.Options{
		AutonomousUpdateController: newAutonomousUpdateController(a),
		WorktreeProjectOpener:      appWorktreeProjectOpener{app: a}, // 任务128：会话自主建项目——注册为项目并开后台 tab
		Model:                      modelRef,
		Autopilot:                  tab.autopilot,
		MaxRuntime:                 tab.autopilotMaxRuntime,
		AutopilotApprovalGrace:     tab.autopilotApprovalGrace,
		AutopilotAskTimeoutEnabled: tab.autopilotAskTimeoutEnabled,
		AutopilotAskWait:           tab.autopilotAskWait,
		RequireKey:                 false,
		StatsSource:                "desktop",
		TaskStore:                  a.taskStore(),
		OnConfigLoadWarnings:       a.configLoadWarningsHandler(),
		Sink:                       snap.sink,
		WorkspaceRoot:              snap.workspaceRoot,
		SessionDir:                 sessionDirForSnapshot(snap),
		EffortOverride:             &effort,
		SharedHost:                 sharedHost,
		MCPHostProfile:             plugin.HostProfileDesktopApps,
		CleanupPendingReconciler:   a.reconcileDesktopCleanupPending,
		SubagentParentLive:         a.subagentParentProbeForBuild(tab),
		SessionRecoveryMeta:        a.tabSessionRecoveryMeta(tab),
		PinnedContextLoader:        pinnedContextLoader(snap.workspaceRoot),
		OnSessionRecovered:         a.handleTabSessionRecovered(tab),
		OnSessionTransition:        a.handleTabSessionTransition(tab),
		OnSessionPromoted:          a.handleTabSessionPromoted(tab),
		BeforeInboxDispatch:        a.beforeInboxDispatch,
		OnInboxDispatchExhausted:   a.inboxDispatchExhausted,
		OnSessionTitleChanged:      a.onSessionTitleChanged,
		OnCreateCollabSession:      a.createCollabSession,
		OnSessionStatus:            a.collabSessionStatus,
		OnSessionWorkDetail:        a.collabSessionWorkDetail,
		OnSessionInfo:              a.collabSessionInfo,
		OnSessionGroup:             a.collabSessionGroup,
		OnSessionGroupMatch:        a.collabSessionGroupMatch,
		OnSessionVersions:          a.collabSessionVersions,
		OnAdoptSessionVersion:      a.collabAdoptSessionVersion,
		OnSessionStop:              a.collabSessionStop,
		OnSessionSetModel:          a.collabSessionSetModel,
		OnSessionReopen:            a.collabSessionReopen,
		OnSessionRelease:           a.collabSessionRelease,
		OnSessionTurnStatus:        a.collabSessionTurnStatus,
		OnCascadeDelegate:          cascadeDelegateFor,
		OnCascadeSourceCapability:  cascadeSourceCapabilityFor,
		OnFallbackSwitch:           a.fallbackSwitch,
		OnDeleteSession:            a.deleteCollabSession,
		OnTrashList:                a.agentTrashList,
		OnTrashRestore:             a.agentTrashRestore,
		OnRegistryShellProbe:       a.resolveRegistryShell,
		OnRegistryShellTrash:       a.trashRegistryShell,
		OnRenameSession:            a.renameCollabSession,
		OnMoveTopicToGroup:         a.moveCollabTopicToGroup,
		OnManageSessions:           a.AgentManageSessions,
		// Keep the private temporary directory across effort switches (#7575).
		SessionTemp: sessionTempFromController(oldCtrl),
		// tl1660: the reuse pair rides the embedded RuntimeReload (promoted
		// names cannot appear in the outer literal — same shape as the
		// model-switch and rebind chains).
		RuntimeReload: boot.RuntimeReload{
			ReuseAssembly: reuseAssembly,
			PreviousPlan:  boot.FullReusePlan(),
		},
		// Task 974: the shared pair keeps background jobs alive across the swap.
		Jobs:           handoffJobs,
		WorkspaceLease: handoffLease,
	})
	if err != nil {
		return nil, err
	}
	// tl1660: publish the freshly built assembly under the post-switch identity
	// so the next effort switch (or any same-key rebuild) skips discovery too.
	// tl1859（方案A）：identity=root-only，换 effort/模型 命中同一池条目
	// （last-writer-wins）。No-op when the build reused without producing a new
	// assembly.
	a.storeRuntimeAssembly(runtimeAssemblyKeyForTab(snap.workspaceRoot), assembly)
	a.bindControllerDisplayRecorder(newCtrl)
	configureControllerRuntime(newCtrl, oldCtrl, runtime)
	// tl1660: the build/swap boundary read — boot's stage timings cover only
	// the build's interior and the caller's runtime-build-end line only the
	// whole window, so the resume/swap half of a slow switch was attributable
	// only by subtraction across two logs. One line closes it: swap_ms =
	// runtime-build-end ms − build_ms. assembly_reused names whether the 363A
	// pool served this build.
	slog.Info("desktop: effort rebuild segments", "tab", tabID, "trigger", "set-effort", "build_ms", time.Since(buildSegmentStart).Milliseconds(), "shared_host_reused", sharedHost != nil, "assembly_reused", reuseAssembly != nil)
	return newCtrl, nil
}

// swapEffortController authorizes and installs the effort-switch controller.
func (a *App) swapEffortController(tab *WorkspaceTab, newCtrl *control.Controller, oldCtrl control.SessionAPI, modelRef string, effort string, prevPath string, runtime normalizedTabRuntime, pendingSequence uint64, carried []provider.Message) error {
	path := agent.ContinueSessionPath(prevPath, newCtrl.SessionDir(), newCtrl.Label())
	if err := a.ensureTabSessionLeaseForRebuild(tab, path, "effort"); err != nil {
		newCtrl.Close()
		return err
	}
	restoredRuntime, err := resumeControllerRuntimeWithMessages(newCtrl, carried, path, runtime)
	if err != nil {
		newCtrl.Close()
		return err
	}
	a.mu.Lock()
	if err := a.authorizeTabReplacementLocked(tab, newCtrl, "switching effort", "effort-switch"); err != nil {
		a.mu.Unlock()
		newCtrl.Close()
		tab.releaseSessionLease()
		return err
	}
	tab.Ctrl = newCtrl
	tab.model = modelRef
	tab.effort = &effort
	tab.Label = newCtrl.Label()
	applyNormalizedRuntimeToTabLocked(tab, restoredRuntime)
	clearTabStartupError(tab)
	tab.Ready = true
	a.supersedeTabBuildLocked(tab)
	a.saveTabsLocked()
	a.mu.Unlock()
	// Task 974: a handoff-built replacement adopts the outgoing job manager
	// first, then the outgoing close keeps its background jobs running (same
	// as the task-890 model swap; plain close for non-handoff builds).
	closeReplacedControllerAfterHandoff(newCtrl, oldCtrl)
	a.clearDeferredRebuildVersion(tab.ID, pendingSequence)
	a.persistTabSessionPath(tab, path)
	a.notifyTabRuntimeRebuilt(tab)
	// tl1653: push the settled meta right behind the runtime:rebuilt fence —
	// the same lane and ordering the model swap uses (tl1389). The effort
	// rebuild re-anchors the session (a recovery-forked session rebuilds to
	// re-anchor; a pre-snapshot conflict can move the path) and rewrites
	// tab.Label/tab.effort with no agent event to carry them, so without this
	// push the frontend's meta fingerprint (sessionPath/revision/digest) stays
	// stale until an unrelated pull — exactly the drift the 20261116 incident
	// turned into a blank transcript on the next switch-back.
	a.notifyTabMetaRefresh(tab)
	return nil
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

func (a *App) applyProviderEffortConfig(entry *config.ProviderEntry, effort string) error {
	return a.applyConfigChange(func(cfg *config.Config) error {
		if _, ok := cfg.Provider(entry.Name); !ok {
			if err := cfg.UpsertProvider(*entry); err != nil {
				return err
			}
		}
		if entry.Kind == "anthropic" && effort != "" && entry.Thinking == "" {
			if err := cfg.SetProviderThinking(entry.Name, "adaptive"); err != nil {
				return err
			}
		}
		for _, name := range providerEffortTargetNames(cfg, entry) {
			if err := cfg.SetProviderEffort(name, effort); err != nil {
				return err
			}
		}
		return nil
	})
}

func providerEffortTargetNames(cfg *config.Config, entry *config.ProviderEntry) []string {
	if cfg == nil || entry == nil {
		return nil
	}
	out := []string{entry.Name}
	seen := map[string]bool{entry.Name: true}
	kind := officialProviderKindFromEntry(*entry)
	if kind == "" {
		return out
	}
	var family []string
	switch kind {
	case "deepseek":
		family = []string{"deepseek", "deepseek-flash", "deepseek-pro"}
	}
	for _, name := range family {
		if seen[name] {
			continue
		}
		p, ok := cfg.Provider(name)
		if !ok || officialProviderKindFromEntry(*p) != kind {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func (a *App) runEffortCommandForTab(tabID, input string) {
	entry, err := a.currentProviderEntryForTab(tabID)
	if err != nil {
		a.noticeForTab(tabID, "effort: "+err.Error())
		return
	}
	cap := config.EffortCapabilityForEntry(entry)
	if !cap.Supported {
		a.noticeForTab(tabID, fmt.Sprintf("effort is not configurable for %s", entry.Name))
		return
	}
	args := strings.Fields(input)
	if len(args) < 2 {
		a.noticeForTab(tabID, fmt.Sprintf("effort for %s: %s (default: %s; options: %s)", entry.Name, config.EffortDisplay(entry), cap.Default, strings.Join(cap.Levels, "|")))
		return
	}
	if len(args) > 2 {
		a.noticeForTab(tabID, "usage: /effort "+strings.Join(cap.Levels, "|"))
		return
	}
	effort, err := config.NormalizeEffort(entry, args[1])
	if err != nil {
		a.noticeForTab(tabID, err.Error())
		return
	}
	if err := a.SetEffortForTab(tabID, args[1]); err != nil {
		a.noticeForTab(tabID, "effort: "+err.Error())
		return
	}
	display := effort
	if display == "" {
		display = "auto"
	}
	a.noticeForTab(tabID, fmt.Sprintf("effort for %s set to %s", entry.Name, display))
}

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
		ref = tab.model
		workspaceRoot = tab.WorkspaceRoot
		effortOverride = cloneStringPtr(tab.effort)
	}
	a.mu.RUnlock()
	// Task 609: resolve against the per-root config snapshot instead of a
	// full LoadForRoot per call — this line was the read-side hot path behind
	// EffortForTab (431-1350ms, multi-second AV outliers per task 421). The snapshot reloads itself when the tracked config files change, so value freshness matches a fresh load.
	reloadsBefore := a.cfgSnapshotReloadCount(workspaceRoot)
	mark("snapshot")
	snapshotStart := time.Now()
	cfg, snapshotTiming, err := a.cachedConfigForRootTimed(workspaceRoot, func(segment string) {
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
	logEffortReadBreakdown(effortReadBreakdown{
		tabID:            tabID,
		total:            time.Since(readStart),
		reconcile:        reconcileMs,
		memo:             reconcileObs.memoMs,
		walk:             reconcileObs.walkMs,
		memoHit:          reconcileObs.memoHit,
		snapshot:         snapshotMs,
		snapshotWait:     snapshotTiming.wait,
		snapshotStat:     snapshotTiming.stat,
		snapshotLoad:     snapshotTiming.load,
		snapshotReloaded: a.cfgSnapshotReloadCount(workspaceRoot) != reloadsBefore,
		resolve:          resolveMs,
		afterTimeout:     a.effortReadAfterTimeout(tabID),
	})
	return entry, nil
}

// EffortDomainView is the effort menu domain of one model reference
// (task 1151): what the subagent-profile editor may offer while that model is
// picked. An empty ref resolves the inherit chain (agent.subagent_model, then
// the main model) — the same domain the global agent.subagent_effort row
// renders, so both surfaces stay in lockstep.
type EffortDomainView struct {
	Supported bool     `json:"supported"`
	Levels    []string `json:"levels"`
	AliasFold bool     `json:"aliasFold,omitempty"`
}

// EffortDomainForRef resolves the effort menu domain for a model ref
// (task 1151): config.EffortMenuDomain over the resolved entry — the same
// capability mapping the dispatch path validates against, pre-filtered to
// levels that reach the wire. An unknown ref yields an empty domain; the
// editor then offers only the inherit option instead of a stale vocabulary.
func (a *App) EffortDomainForRef(ref string) EffortDomainView {
	out := EffortDomainView{Levels: []string{}}
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return out
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		ref = desktopSubagentEffortModelRef(cfg, "")
	}
	if ref == "" {
		return out
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return out
	}
	menu, fold := config.EffortMenuDomain(entry)
	if menu != nil {
		out.Levels = menu
	}
	out.Supported = len(out.Levels) > 0
	out.AliasFold = fold
	return out
}

// desktopSubagentEffortModelRef resolves the model a subagent effort setting
// applies to. explicitRef (a per-profile override or frontmatter model) wins;
// the chain mirrors the dispatch resolution: agent.subagent_model, then the
// main (default) model, then the new-session chat model — the same order the
// write path (setSubagentEffortConfig) validates against.
func desktopSubagentEffortModelRef(cfg *config.Config, explicitRef string) string {
	if cfg == nil {
		return ""
	}
	ref := strings.TrimSpace(explicitRef)
	if ref == "" {
		ref = strings.TrimSpace(cfg.Agent.SubagentModel)
	}
	if ref == "" {
		ref = strings.TrimSpace(cfg.DefaultModel)
	}
	if ref == "" {
		if resolved, _, ok := cfg.ResolveNewSessionChatModel(); ok {
			ref = resolved
		}
	}
	return ref
}

// desktopSubagentEffortDomain projects the effort menu domain of the model a
// subagent effort setting applies to for the settings views (task 1151).
// levels is the wire-legal menu (composer's "auto" alias included; an empty
// list means the model offers no effort knob); aliasFold is the MiMo identity
// mark; applies reports whether the persisted stored level survives dispatch
// for this model (an empty stored level is auto and always applies).
func desktopSubagentEffortDomain(cfg *config.Config, explicitRef, stored string) (levels []string, aliasFold, applies bool) {
	levels, aliasFold = []string{}, false
	applies = strings.TrimSpace(stored) == ""
	ref := desktopSubagentEffortModelRef(cfg, explicitRef)
	if ref == "" || cfg == nil {
		return levels, aliasFold, applies
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return levels, aliasFold, applies
	}
	menu, fold := config.EffortMenuDomain(entry)
	if menu != nil {
		levels = menu
	}
	aliasFold = fold
	if !applies {
		applies = config.EffortLevelReachesWire(entry, stored)
	}
	return levels, aliasFold, applies
}

// desktopDefaultModelEffortDomain projects the effort menu domain of the
// default model for SettingsView (tl1925 I4-1), using the same
// config.EffortMenuDomain authority as Composer and subagent effort so
// built-in protocol-default connections (empty stored supported_efforts) stay
// selectable instead of disabled.
func desktopDefaultModelEffortDomain(cfg *config.Config) (levels []string, aliasFold bool) {
	levels, aliasFold = []string{}, false
	if cfg == nil {
		return levels, aliasFold
	}
	ref := strings.TrimSpace(cfg.DefaultModel)
	if ref == "" || strings.EqualFold(ref, "auto") {
		if resolved, _, ok := cfg.ResolveNewSessionChatModel(); ok {
			ref = resolved
		}
	}
	if ref == "" {
		return levels, aliasFold
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return levels, aliasFold
	}
	menu, fold := config.EffortMenuDomain(entry)
	if menu != nil {
		levels = menu
	}
	return levels, fold
}
