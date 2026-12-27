package effort

// switch.go — effort 切换状态机（tl2087 自根 app_effort.go 随迁，cut&paste 语义
// 保持）：SetEffortForTab 算法（快路径/活动工作拒绝/异步化回退）、快路径族、
// 异步重建合并/排水循环、回退重建编排、构建/交换边界、全局（无 tab）配置写、
// /effort 命令。锁纪律与效果面留宿主（SwitchHost 端口，参照
// ManageSessionsHost 先例：端口在壳调用时逐次传入，域内测试注入假宿主）；
// 域只拥有算法本身（顺序、错误路径、合并语义、打点）。

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
	"reasonix/internal/secrets"
)

// SwitchHost is the host surface the effort switch machine needs (tl2087).
// Lock acquisition, tab/controller mutation and wails notification effects
// stay host-side (锁纪律在实现内); the machine owns the algorithm order,
// error paths, coalescing semantics and observability lines.
type SwitchHost interface {
	// ── 取数（只读）──
	// TabByID resolves a tab (nil = no such tab; "" resolves the active tab).
	TabByID(tabID string) *tabcore.WorkspaceTab
	// CurrentEntryForTab is the bounded provider entry read (task 609
	// snapshot path; stays root-side — it is the reconcile/snapshot
	// machinery's consumer, shared with non-effort surfaces).
	CurrentEntryForTab(tabID string) (*config.ProviderEntry, error)
	ControllerForTab(tab *tabcore.WorkspaceTab) control.SessionAPI
	ReconciledSessionPath(tab *tabcore.WorkspaceTab) string
	CurrentSessionPath(tab *tabcore.WorkspaceTab) string
	TabRuntimeSnapshot(tab *tabcore.WorkspaceTab) tabcore.TabRuntimeSnapshot
	// TabGone reports whether the tab was closed (or torn down and recreated)
	// while a rebuild queued. Shutdown is NOT an exit condition here.
	TabGone(tab *tabcore.WorkspaceTab) bool
	// DeferredRebuildSequence snapshots the tab's deferred-rebuild token.
	DeferredRebuildSequence(tabID string) uint64

	// ── 锁与串行化（锁纪律在实现内）──
	// SerializeWithSwitchLocks runs fn under runtimeRebuildMu + tab.TurnStartMu
	// (the fast-path probe window; the per-request override must not land on a
	// controller an in-flight rebuild is about to replace).
	SerializeWithSwitchLocks(tab *tabcore.WorkspaceTab, fn func() (bool, error)) (bool, error)
	// AcquireRebuildLocks acquires the rebuild locks for the background
	// fallback and returns the release func (callers must NOT hold them).
	AcquireRebuildLocks(tab *tabcore.WorkspaceTab) func()

	// ── 守卫与写面 ──
	// ActiveWorkError is the active-work refusal (pre-tl1388 synchronous
	// contract; the guard read is cheap, the caller formats the busy hint).
	ActiveWorkError(tab *tabcore.WorkspaceTab) error
	// SetTabEffort writes tab.Effort under the App lock (fast per-request hit;
	// takes the tab pointer — the pre-tl2087 inline write wrote the resolved
	// tab directly, not an ID re-resolution).
	SetTabEffort(tab *tabcore.WorkspaceTab, effort string)
	// AttachExistingSession re-attaches a restored runtime; reports whether
	// the attach happened.
	AttachExistingSession(tab *tabcore.WorkspaceTab, path string) bool
	EnsureTabWorkspace(tab *tabcore.WorkspaceTab) error
	EnsureTabSessionLeaseForRebuild(tab *tabcore.WorkspaceTab, path, reason string) error
	SnapshotTabForAction(tab *tabcore.WorkspaceTab, reason string) error
	SessionPathAfterSnapshot(ctrl control.SessionAPI, fallback string) string
	LookupSharedHost(key string) *plugin.Host
	AcquireRuntimeAssemblyForRoot(workspaceRoot string) *boot.ReusedAssembly
	StoreRuntimeAssemblyForRoot(workspaceRoot string, assembly *boot.ReusedAssembly)
	BindControllerDisplayRecorder(ctrl *control.Controller)
	ConfigureControllerRuntime(ctrl, oldCtrl control.SessionAPI, runtime tabcore.NormalizedTabRuntime)
	ResumeControllerRuntimeWithMessages(ctrl control.SessionAPI, messages []provider.Message, path string, requested tabcore.NormalizedTabRuntime) (tabcore.NormalizedTabRuntime, error)
	// InstallSwappedController authorizes and installs the replacement under
	// the App lock (authorize fail = close + lease release inside, as before).
	InstallSwappedController(tab *tabcore.WorkspaceTab, newCtrl *control.Controller, modelRef, effort, path string, restored tabcore.NormalizedTabRuntime) error
	CloseReplacedControllerAfterHandoff(newCtrl, oldCtrl control.SessionAPI)
	ClearDeferredRebuildVersion(tabID string, seq uint64)
	PersistTabSessionPath(tab *tabcore.WorkspaceTab, path string)
	// ApplyConfigChange runs a config mutation through the desktop apply chain.
	ApplyConfigChange(mutator func(*config.Config) error) error
	// NewEffortBootOptions assembles the boot options for the effort rebuild
	// (the task-974 jobs/lease handoff, #7575 session temp, task-128 opener,
	// collab/registry callback wiring — 装配面留宿主). The machine overrides
	// the reuse pair via RuntimeReload and drives the build itself.
	NewEffortBootOptions(tab *tabcore.WorkspaceTab, snap tabcore.TabRuntimeSnapshot, modelRef, effort string, oldCtrl control.SessionAPI, sharedHost *plugin.Host) boot.Options
	BootContext() context.Context

	// ── 效果面（通知/日志）──
	NotifyApplying(tab *tabcore.WorkspaceTab)
	NotifySettled(tab *tabcore.WorkspaceTab)
	NotifyRuntimeRebuilt(tab *tabcore.WorkspaceTab)
	NotifyMetaRefresh(tab *tabcore.WorkspaceTab)
	WarnTab(tabID, msg string)
	Notice(tabID, msg string)
	GoSafe(name string, fn func())
	LogRuntimeBuildEnd(trigger string, buildStart time.Time, sharedHostReused bool, extra ...any)
}

// Switcher owns the switch machine state: one tab's pending background
// rebuild entry each (tl1388 coalescing map; root asyncEffortRebuild/
// asyncEffortMu moved in with the machine). Entries are added when a switch
// spawns the goroutine and removed when it exits; a switch arriving
// mid-rebuild coalesces onto the running goroutine (latest level wins).
// Same lazy-init contract as the root fields it replaces: guarded by its own
// mutex, never held with the App's tab lock.
type Switcher struct {
	mu      sync.Mutex
	pending map[string]*appstate.AsyncEffortRebuildState
}

// NewSwitcher builds the empty machine.
func NewSwitcher() *Switcher {
	return &Switcher{}
}

// RebuildInFlight reports whether a background effort rebuild is queued or
// running for tabID (tl1388). Tests wait it out before asserting on the
// swapped controller; nothing in production polls it.
func (s *Switcher) RebuildInFlight(tabID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.pending[tabID]
	return ok
}

// SetForSession keeps the guarded request out of the tab-only async queue.
// The fallback already tries the fast paths under the same rebuild locks.
func (s *Switcher) SetForSession(h SwitchHost, tab *tabcore.WorkspaceTab, level string, check func() error) error {
	_, err := s.rebuildFallback(h, tab, tab.ID, level, time.Now(), check)
	return err
}

// SetForTab applies an effort switch for one tab (the SetEffortForTab binding
// algorithm). tl1388: the "" alias means "the active tab" and is resolved
// once — it must not leak into the async bookkeeping (in-flight map key,
// logs, test waits) as an empty key.
func (s *Switcher) SetForTab(h SwitchHost, tabID, level string) error {
	tab := h.TabByID(tabID)
	if tab == nil {
		if strings.TrimSpace(tabID) == "" {
			entry, err := h.CurrentEntryForTab("")
			if err != nil {
				return err
			}
			effort, err := config.NormalizeEffort(entry, level)
			if err != nil {
				return err
			}
			return ApplyProviderEffortConfig(h, entry, effort)
		}
		return fmt.Errorf("tab %q not found", tabID)
	}
	// tl1388: resolve the effective tab id once — the "" alias means "the
	// active tab" and must not leak into the async bookkeeping (in-flight map
	// key, logs, test waits) as an empty key.
	tabID = tab.ID
	// Fast paths serialize with the other rebuild paths (runtimeRebuildMu):
	// the per-request override must not land on a controller an in-flight
	// rebuild is about to replace, so even a fast-path-capable switch waits
	// out a running rebuild. switchStarted feeds the fast-path elapsed_ms
	// lines (task 148) so an effort-vs-model fast-path comparison reads from
	// logs directly; the fallback path keeps its own runtime build end line.
	switchStarted := time.Now()
	handled, err := h.SerializeWithSwitchLocks(tab, func() (bool, error) {
		return s.tryFastPaths(h, tab, tabID, level, switchStarted)
	})
	if err != nil || handled {
		return err
	}
	// Keep the active-work refusal synchronous (the pre-tl1388 contract): the
	// guard read is cheap, and the caller formats this error into the
	// composer's busy hint — deferring it to the background rebuild would turn
	// an immediate "finish or cancel the turn" answer into a silent accept.
	// The goroutine re-checks under the locks, so a turn starting after this
	// read still refuses the rebuild; the pre-check only makes refusals
	// faster, it never admits a build the guard would decline.
	if err := h.ActiveWorkError(tab); err != nil {
		return err
	}
	// Task 1301, made asynchronous by tl1388: reaching this point = both fast
	// paths declined (a recovery-forked session keeps its reanchor semantics,
	// or the provider cannot vary depth per request) and the fallback used to
	// hold this call — and the composer with it — for the full runtime
	// rebuild, seconds on recovery forks. The rebuild now runs on a background
	// goroutine (spawnAsyncRebuild): this call returns at once, the
	// "applying" transition lights now and settles when the rebuild lands
	// (runtime:rebuilt is the fence, effort:settled the backstop for exits
	// that never swap). Fast paths never emit, so normal sessions keep their
	// instant no-feedback behavior.
	h.NotifyApplying(tab)
	s.spawnAsyncRebuild(h, tab, tabID, level, switchStarted)
	return nil
}

// spawnAsyncRebuild runs the fallback rebuild for an effort switch on a
// background goroutine (tl1388). A switch arriving while a rebuild is already
// running for the same tab coalesces onto it (latest level wins) instead of
// stacking goroutines or blocking on the rebuild mutex: the second
// SetForTab call returns immediately and the loop rebuilds for the new level
// after the first swap lands.
func (s *Switcher) spawnAsyncRebuild(h SwitchHost, tab *tabcore.WorkspaceTab, tabID, level string, switchStarted time.Time) {
	s.mu.Lock()
	if st, ok := s.pending[tabID]; ok {
		st.Latest = level
		s.mu.Unlock()
		slog.Info("desktop: effort switch", "tab", tabID, "path", "fallback-async-coalesced", "level", level, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 148/tl1388: the running rebuild lands at this level afterwards; elapsed_ms: task 148.
		return
	}
	st := &appstate.AsyncEffortRebuildState{Latest: level}
	if s.pending == nil {
		s.pending = make(map[string]*appstate.AsyncEffortRebuildState)
	}
	s.pending[tabID] = st
	s.mu.Unlock()
	slog.Info("desktop: effort switch", "tab", tabID, "path", "fallback-async", "level", level, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 148/tl1388: the call returns here and the rebuild settles later (paired against the runtime build end path=fallback line); elapsed_ms: task 148.
	h.GoSafe("async-effort-rebuild", func() { s.runAsyncRebuild(h, tab, tabID, st, switchStarted) })
}

// runAsyncRebuild drains one tab's background effort rebuild loop: each
// iteration rebuilds for the latest requested level and exits when no new
// request arrived while the last rebuild ran. The consume and the map-entry
// removal happen under the switcher mutex together, so a request arriving
// around the exit decision either lands in the entry before its removal (and
// is drained by this loop) or finds no entry and spawns a fresh goroutine.
func (s *Switcher) runAsyncRebuild(h SwitchHost, tab *tabcore.WorkspaceTab, tabID string, st *appstate.AsyncEffortRebuildState, switchStarted time.Time) {
	for {
		s.mu.Lock()
		level := st.Latest
		st.Latest = ""
		if level == "" {
			delete(s.pending, tabID)
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		// The tab may have been closed (or torn down and recreated) while a
		// rebuild queued; rebuilding into a stale tab would only fail
		// authorization late and noisy. Drop the pending request with the tab.
		// Shutdown is NOT an exit condition here: the synchronous path ran
		// with a nil App.Ctx (bootContext falls back) and boot.Build drives
		// its own cancellation, so only the tab identity gates this exit.
		if h.TabGone(tab) {
			s.mu.Lock()
			st.Latest = ""
			delete(s.pending, tabID)
			s.mu.Unlock()
			return
		}
		handled, err := s.rebuildFallback(h, tab, tabID, level, switchStarted, nil)
		switch {
		case handled && err == nil:
			// A fast path served the switch after all (the caller's decline
			// went stale) — no rebuild, no runtime:rebuilt fence; settle the
			// applying transition explicitly.
			h.NotifySettled(tab)
		case err != nil:
			// Same failure surface the synchronous path had via the call's
			// error return, just delivered through the tab sink now that no
			// call is in flight to carry it: redact (effort rebuild errors can
			// echo provider config), warn, settle the applying transition.
			// The warn/settled precede the in-flight deregistration so a
			// waiter that sees the entry gone has also seen the failure land.
			text := secrets.RedactError(err)
			slog.Warn("desktop: async effort rebuild failed", "tab", tabID, "level", level, "err", text)
			h.WarnTab(tabID, "effort: "+text)
			h.NotifySettled(tab)
			s.mu.Lock()
			st.Latest = ""
			delete(s.pending, tabID)
			s.mu.Unlock()
			return
		}
		// Swap landed: swapController already emitted the runtime:rebuilt
		// fence (the primary clear of the applying transition). Loop for any
		// coalesced switch.
	}
}

// rebuildFallback is the fallback rebuild for an effort switch: both fast
// paths declined, so the tab's controller is rebuilt around the new depth.
// It acquires the rebuild locks itself (via the host) so it can run on the
// background goroutine or a session-scoped caller. Do not hold rebuild locks or
// the tab's turn-start mutex. It reports whether a fast path ended up serving
// the switch (see the re-check below) and, otherwise, the rebuild/swap error.
func (s *Switcher) rebuildFallback(h SwitchHost, tab *tabcore.WorkspaceTab, tabID, level string, switchStarted time.Time, check func() error) (bool, error) {
	pendingSequence := h.DeferredRebuildSequence(tab.ID)
	release := h.AcquireRebuildLocks(tab)
	defer release()
	if check != nil {
		if err := check(); err != nil {
			return false, err
		}
	}
	// Re-check under the locks: the caller's decline can be stale by the time
	// this goroutine acquires them — an overlapping path may have applied the
	// level meanwhile. A same-level or per-request hit settles without a
	// pointless build (which would also leave the applying transition waiting
	// on a swap that never changes anything).
	if handled, err := s.tryFastPaths(h, tab, tabID, level, switchStarted); err != nil || handled {
		return handled, err
	}
	// Task 1301: reaching this point = both fast paths declined (a
	// recovery-forked session keeps its reanchor semantics, or the provider
	// cannot vary depth per request); the applying transition was lit by the
	// caller before this goroutine spawned, and the swap's runtime:rebuilt
	// fence settles it.
	prevPath := h.ReconciledSessionPath(tab)
	if prevPath == "" {
		prevPath = h.CurrentSessionPath(tab)
	}
	// Recomputing prevPath after this attach would be a dead store: it is
	// unconditionally derived again after EnsureTabWorkspace below.
	if h.ControllerForTab(tab) == nil && prevPath != "" {
		h.AttachExistingSession(tab, prevPath)
	}
	if err := h.ActiveWorkError(tab); err != nil {
		return false, err
	}
	if err := h.EnsureTabWorkspace(tab); err != nil {
		return false, err
	}
	prevPath = h.ReconciledSessionPath(tab)
	if prevPath == "" {
		prevPath = h.CurrentSessionPath(tab)
	}
	if h.ControllerForTab(tab) == nil && prevPath != "" && h.AttachExistingSession(tab, prevPath) {
		prevPath = h.ReconciledSessionPath(tab)
		if prevPath == "" {
			prevPath = h.CurrentSessionPath(tab)
		}
		if err := h.ActiveWorkError(tab); err != nil {
			return false, err
		}
	}
	snap := h.TabRuntimeSnapshot(tab)
	runtime := snap.NormalizedRuntime()
	entry, err := h.CurrentEntryForTab(tabID)
	if err != nil {
		return false, err
	}
	modelRef := entry.Name + "/" + entry.Model
	effort, err := config.NormalizeEffort(entry, level)
	if err != nil {
		return false, err
	}
	var carried []provider.Message
	oldCtrl := h.ControllerForTab(tab)
	if oldCtrl != nil {
		if prevPath == "" {
			prevPath = oldCtrl.SessionPath()
		}
		if err := h.EnsureTabSessionLeaseForRebuild(tab, prevPath, "effort"); err != nil {
			return false, err
		}
		if err := h.SnapshotTabForAction(tab, "changing effort"); err != nil {
			return false, err
		}
		prevPath = h.SessionPathAfterSnapshot(oldCtrl, prevPath)
		carried = oldCtrl.History()
	}
	sharedHost := h.LookupSharedHost(snap.SharedHostKey)
	runtimeBuildStart := time.Now()
	slog.Info("desktop: runtime build begin", "tab", tabID, "trigger", "set-effort", "model", modelRef, "effort", level, "autopilot", tab.Autopilot) // task 196: name who is building a runtime, so a startup burst can be attributed instead of inferred.
	defer h.LogRuntimeBuildEnd("set-effort", runtimeBuildStart, sharedHost != nil, "path", "fallback")                                               // task 334: reaching the build = both fast paths declined; reason rides the agent: effort override declined line.
	newCtrl, err := s.buildController(h, tab, tabID, modelRef, effort, snap, runtime, oldCtrl, sharedHost)
	if err != nil {
		return false, err
	}
	return false, s.swapController(h, tab, newCtrl, oldCtrl, modelRef, effort, prevPath, runtime, pendingSequence, carried)
}

// tryFastPaths attempts the same-level short circuit and the per-request
// effort override; it reports whether the switch was handled without a
// rebuild. Callers hold the rebuild locks (via the host's serialization).
func (s *Switcher) tryFastPaths(h SwitchHost, tab *tabcore.WorkspaceTab, tabID, level string, switchStarted time.Time) (bool, error) {
	// Same-level short circuit, before any attach/workspace side effects:
	// switching to the depth this tab already runs must not pay for a full
	// runtime rebuild (nor even re-enter the attach/workspace paths). tab.Effort
	// holds the depth the tab currently runs — seeded from the provider entry
	// at attach time and rewritten by every effort/model switch.
	if tab.Effort != nil {
		if entry, err := h.CurrentEntryForTab(tabID); err == nil {
			if effort, err := config.NormalizeEffort(entry, level); err == nil &&
				strings.EqualFold(strings.TrimSpace(*tab.Effort), effort) {
				slog.Info("desktop: effort switch", "tab", tabID, "path", "fast-same-level", "level", effort, "elapsed_ms", time.Since(switchStarted).Milliseconds()) // task 334: fast path observability (paired against runtime build end path=fallback); elapsed_ms: task 148.
				return true, nil
			}
		}
	}
	// Per-request fast path: providers whose effort vocabulary is request-
	// scoped (provider.Request.EffortOverride) take the new depth on the next
	// call, so switching costs no rebuild at all. Providers that cannot vary
	// depth per request return false here and fall through to the build+swap
	// path below, which keeps re-anchoring semantics (recovery branches,
	// snapshot) identical to the model switch.
	if ctrl := h.ControllerForTab(tab); ctrl != nil {
		if entry, err := h.CurrentEntryForTab(tabID); err == nil {
			effort, nerr := config.NormalizeEffort(entry, level)
			if nerr != nil && !config.IsEffortNotConfigurable(nerr) {
				// Task 354: an unsupported level is a usage error — fail fast
				// with no build instead of paying the full rebuild for a level
				// the provider never offered. The capability-class
				// (not-configurable) error keeps falling through to rebuild.
				return false, nerr
			}
			if nerr == nil {
				if setter, ok := ctrl.(interface {
					SetSessionEffortOverride(string) bool
				}); ok && setter.SetSessionEffortOverride(effort) {
					h.SetTabEffort(tab, effort)
					if recorder, ok := ctrl.(interface {
						PersistSessionMetadata(string, string, string) error
					}); ok {
						if err := recorder.PersistSessionMetadata("", config.EffortDisplay(&config.ProviderEntry{Effort: effort}), ""); err != nil {
							return false, err
						}
					}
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

// buildController builds the replacement controller for an effort switch
// (both fast paths declined; the fallback reason rides the agent line). The
// boot options assembly (jobs/lease handoff, session temp, callback wiring)
// is the host's 装配面; this side owns the 363A runtime-reuse choreography and
// the build/swap boundary observability.
func (s *Switcher) buildController(h SwitchHost, tab *tabcore.WorkspaceTab, tabID, modelRef string, effort string, snap tabcore.TabRuntimeSnapshot, runtime tabcore.NormalizedTabRuntime, oldCtrl control.SessionAPI, sharedHost *plugin.Host) (*control.Controller, error) {
	// tl1660: feed the 363A runtime-reuse pool into the effort rebuild (same
	// shape as the model-switch rebuild in the root's app_model.go). An effort
	// switch changes only the wire's reasoning depth — skill/command/hook
	// discovery and the prompt re-scan are effort-independent, so the
	// 20261117 incident's 14-30s builds (skills 8.5-13s + agent:tools 1.6-2.6s
	// per boot: stage timings) are pure rediscovery tax. Acquire the OUTGOING
	// generation's assembly; publish the fresh one under the post-switch
	// identity.
	// tl1859（方案A）：键放宽为 root-only——effort 本就不进复用内容，键里也
	// 不再有 model/effort 维度，出向/入向天然同键。ReuseAssembly 仅在池冷时
	// 为 nil，构建退化为 boot.Build 同形。
	reuseAssembly := h.AcquireRuntimeAssemblyForRoot(snap.WorkspaceRoot)
	buildSegmentStart := time.Now()
	opts := h.NewEffortBootOptions(tab, snap, modelRef, effort, oldCtrl, sharedHost)
	// tl1660: the reuse pair rides the embedded RuntimeReload (promoted names
	// cannot appear in the outer literal — same shape as the model-switch and
	// rebind chains).
	opts.RuntimeReload = boot.RuntimeReload{
		ReuseAssembly: reuseAssembly,
		PreviousPlan:  boot.FullReusePlan(),
	}
	newCtrl, assembly, err := boot.BuildWithAssembly(h.BootContext(), opts)
	if err != nil {
		return nil, err
	}
	// tl1660: publish the freshly built assembly under the post-switch identity
	// so the next effort switch (or any same-key rebuild) skips discovery too.
	// tl1859（方案A）：identity=root-only，换 effort/模型 命中同一池条目
	// （last-writer-wins）。No-op when the build reused without producing a new
	// assembly.
	h.StoreRuntimeAssemblyForRoot(snap.WorkspaceRoot, assembly)
	h.BindControllerDisplayRecorder(newCtrl)
	h.ConfigureControllerRuntime(newCtrl, oldCtrl, runtime)
	// tl1660: the build/swap boundary read — boot's stage timings cover only
	// the build's interior and the caller's runtime-build-end line only the
	// whole window, so the resume/swap half of a slow switch was attributable
	// only by subtraction across two logs. One line closes it: swap_ms =
	// runtime-build-end ms − build_ms. assembly_reused names whether the 363A
	// pool served this build.
	slog.Info("desktop: effort rebuild segments", "tab", tabID, "trigger", "set-effort", "build_ms", time.Since(buildSegmentStart).Milliseconds(), "shared_host_reused", sharedHost != nil, "assembly_reused", reuseAssembly != nil)
	return newCtrl, nil
}

// swapController authorizes and installs the effort-switch controller: path
// derivation and resume run here (algorithm + error paths), the lock-held
// tab mutation and the notification fence stay host-side in the original
// order.
func (s *Switcher) swapController(h SwitchHost, tab *tabcore.WorkspaceTab, newCtrl *control.Controller, oldCtrl control.SessionAPI, modelRef string, effort string, prevPath string, runtime tabcore.NormalizedTabRuntime, pendingSequence uint64, carried []provider.Message) error {
	path := agent.ContinueSessionPath(prevPath, newCtrl.SessionDir(), newCtrl.Label())
	if err := h.EnsureTabSessionLeaseForRebuild(tab, path, "effort"); err != nil {
		newCtrl.Close()
		return err
	}
	restoredRuntime, err := h.ResumeControllerRuntimeWithMessages(newCtrl, carried, path, runtime)
	if err != nil {
		newCtrl.Close()
		return err
	}
	if err := h.InstallSwappedController(tab, newCtrl, modelRef, effort, path, restoredRuntime); err != nil {
		return err
	}
	// Task 974: a handoff-built replacement adopts the outgoing job manager
	// first, then the outgoing close keeps its background jobs running (same
	// as the task-890 model swap; plain close for non-handoff builds).
	h.CloseReplacedControllerAfterHandoff(newCtrl, oldCtrl)
	h.ClearDeferredRebuildVersion(tab.ID, pendingSequence)
	h.PersistTabSessionPath(tab, path)
	h.NotifyRuntimeRebuilt(tab)
	// tl1653: push the settled meta right behind the runtime:rebuilt fence —
	// the same lane and ordering the model swap uses (tl1389). The effort
	// rebuild re-anchors the session (a recovery-forked session rebuilds to
	// re-anchor; a pre-snapshot conflict can move the path) and rewrites
	// tab.Label/tab.effort with no agent event to carry them, so without this
	// push the frontend's meta fingerprint (sessionPath/revision/digest) stays
	// stale until an unrelated pull — exactly the drift the 20261116 incident
	// turned into a blank transcript on the next switch-back.
	h.NotifyMetaRefresh(tab)
	return nil
}

// ApplyProviderEffortConfig persists an effort level on the global (no-tab)
// path: the entry is ensured, anthropic adaptive thinking is armed once, and
// the write fans out to the official-family sibling connections.
func ApplyProviderEffortConfig(h SwitchHost, entry *config.ProviderEntry, effort string) error {
	return h.ApplyConfigChange(func(cfg *config.Config) error {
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
		for _, name := range ProviderTargetNames(cfg, entry) {
			if err := cfg.SetProviderEffort(name, effort); err != nil {
				return err
			}
		}
		return nil
	})
}

// RunCommand handles the /effort slash command for one tab (root
// runEffortCommandForTab cut&paste): capability report, usage, normalize,
// switch, confirm.
func (s *Switcher) RunCommand(h SwitchHost, tabID, input string) {
	entry, err := h.CurrentEntryForTab(tabID)
	if err != nil {
		h.Notice(tabID, "effort: "+err.Error())
		return
	}
	cap := config.EffortCapabilityForEntry(entry)
	if !cap.Supported {
		h.Notice(tabID, fmt.Sprintf("effort is not configurable for %s", entry.Name))
		return
	}
	args := strings.Fields(input)
	if len(args) < 2 {
		h.Notice(tabID, fmt.Sprintf("effort for %s: %s (default: %s; options: %s)", entry.Name, config.EffortDisplay(entry), cap.Default, strings.Join(cap.Levels, "|")))
		return
	}
	if len(args) > 2 {
		h.Notice(tabID, "usage: /effort "+strings.Join(cap.Levels, "|"))
		return
	}
	effort, err := config.NormalizeEffort(entry, args[1])
	if err != nil {
		h.Notice(tabID, err.Error())
		return
	}
	if err := s.SetForTab(h, tabID, args[1]); err != nil {
		h.Notice(tabID, "effort: "+err.Error())
		return
	}
	display := effort
	if display == "" {
		display = "auto"
	}
	h.Notice(tabID, fmt.Sprintf("effort for %s set to %s", entry.Name, display))
}
