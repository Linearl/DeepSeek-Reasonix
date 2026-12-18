package main

// binds_workspace.go — tl2065 binds 收拢卷5（workspace/tab/window/theme 域）。
// 25 根文件 124 方法物理收拢：字节级 cut&paste，零行为变更（tray.go 平台构建标签件不收）。
// 适应登记：wails runtime 裸引用 9 处改写为 wailsruntime 别名（与 stdlib runtime 裸名冲突消解，语义恒等）；
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 25 文件 / 124 方法，字节级搬运（cut&paste）。

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/desktop/internal/desktop/open"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/remote"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/desktop/internal/desktop/theme"
	"reasonix/desktop/internal/desktop/window"
	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/checkpoint"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/fileref"
	fileenc "reasonix/internal/fileutil/encoding"
	"reasonix/internal/provider"
	"runtime"
	goruntime "runtime"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

func (a *App) mcpAppsSandboxAvailable() bool { return a.mcpAppsSandbox.available() }

func (a *App) activeMCPRuntime() (*WorkspaceTab, control.SessionAPI, string) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.activeTabLocked()
	if tab == nil {
		return nil, nil, ""
	}
	return tab, tab.Ctrl, tab.WorkspaceRoot
}

func (a *App) controllerForTab(tab *WorkspaceTab) control.SessionAPI {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if tab.ID != "" && !a.ownsRuntimeTabLocked(tab) {
		return nil
	}
	return tab.Ctrl
}

// currentSessionPathFor is the locked form of tab.currentSessionPath: it
// snapshots Ctrl/SessionPath under a.Mu, then queries the controller off-lock.
// Use it on paths that do not otherwise hold a.Mu.
func (a *App) currentSessionPathFor(tab *WorkspaceTab) string {
	if tab == nil {
		return ""
	}
	a.mu.RLock()
	ctrl := tab.Ctrl
	fallback := strings.TrimSpace(tab.SessionPath)
	a.mu.RUnlock()
	if ctrl != nil {
		if path := strings.TrimSpace(ctrl.SessionPath()); path != "" {
			return path
		}
	}
	return fallback
}

func (a *App) snapshotTab(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	readOnly := tab.ReadOnly
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if readOnly || ctrl == nil {
		return nil
	}
	// 任务 710: background/redundant fan-out saves (TurnDone autosave, switch
	// follow-ups) coalesce behind a fresh durable save so a large session
	// cannot multiply a seconds-per-save cost across the whole saver fan.
	return ctrl.Snapshot()
}

func (a *App) snapshotTabDurable(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	readOnly := tab.ReadOnly
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if readOnly || ctrl == nil {
		return nil
	}
	if d, ok := ctrl.(durableSnapshotController); ok {
		return d.SnapshotDurable()
	}
	return ctrl.Snapshot()
}

func (a *App) snapshotTabForAction(tab *WorkspaceTab, action string) error {
	// 任务 710: action boundaries are pre-mutation (model/effort rebind,
	// session switch) — always durable, never coalesced.
	if err := a.snapshotTabDurable(tab); err != nil {
		a.reportTabSnapshotError(tab, action, err)
		if strings.TrimSpace(action) == "" {
			return fmt.Errorf("save current session: %w", err)
		}
		return fmt.Errorf("save current session before %s: %w", action, err)
	}
	return nil
}

func (a *App) reportTabSnapshotError(tab *WorkspaceTab, action string, err error) {
	if err == nil {
		return
	}
	tabID := ""
	if tab != nil {
		tabID = tab.ID
	}
	slog.Warn("desktop: session snapshot failed", "tab", tabID, "action", action, "err", err)
	// tl2191: GC 转交（远程接管 force 链路）交割写权后，桌面后台自动保存撞上
	// stale 写权属预期让位路径——写权已主动让给远端（新持有者在写），无数据
	// 丢失风险，弹「会话自动保存失败」横幅会诱导误判为故障。此处静默让位：
	// 保留上面的 slog 记录，跳过用户面 Notice；且先于防抖记账返回，紧随其后
	// 的真实失败（磁盘/权限错）仍立即告警（破坏即红对偶见
	// autosave_stale_yield_test.go）。收窄面仅 autosave+stale：动作前保存与
	// 写权缺失（missing）形态维持原告警，non-goals=不动写权机制与保存节奏。
	if action == "autosave" && errors.Is(err, agent.ErrSessionWriteAuthorityStale) {
		return
	}
	if tab == nil || tab.Sink == nil {
		return
	}
	// Autosave fires once per turn; on a persistently failing disk that would
	// stream a chat warning after every turn. Rate-limit the user-facing
	// notice per tab (the slog line above records every failure).
	if action == "autosave" {
		tab.SaveMu.Lock()
		now := time.Now()
		if !tab.LastAutosaveWarnAt.IsZero() && now.Sub(tab.LastAutosaveWarnAt) < autosaveWarnInterval {
			tab.SaveMu.Unlock()
			return
		}
		tab.LastAutosaveWarnAt = now
		tab.SaveMu.Unlock()
	}
	prefix := "Session autosave failed"
	if strings.TrimSpace(action) != "" && action != "autosave" {
		prefix = "Session save failed before " + action
	}
	tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: prefix + ": " + snapshotUserNoticeReason(err)})
}

func (a *App) reconciledSessionPathForTab(tab *WorkspaceTab) string {
	if tab == nil {
		return ""
	}
	path, _ := a.reconcileTabWithPinnedSessionMeta(tab)
	if ctrl := a.controllerForTab(tab); path == "" && ctrl != nil {
		path = ctrl.SessionPath()
	}
	return path
}

func (a *App) ensureTabControllerWorkspace(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	tab.ReconcileMu.Lock()
	defer tab.ReconcileMu.Unlock()

	a.mu.RLock()
	current := a.tabs[tab.ID]
	ctrl := tab.Ctrl
	readOnly := tab.ReadOnly
	a.mu.RUnlock()
	if current != tab || ctrl == nil || readOnly {
		return nil
	}
	if controllerHasActiveRuntimeWork(ctrl) {
		return nil
	}
	if !a.tabWorkspaceRebuildNeeded(tab, ctrl) {
		return nil
	}
	if err := ctrlDurableSnapshot(ctrl); err != nil {
		return err
	}
	ctrl.Close()

	a.mu.Lock()
	var hostKey string
	if current := a.tabs[tab.ID]; current == tab {
		tab.Ctrl = nil
		tab.Ready = false
		clearTabStartupError(tab)
		tab.ActivityStatus = ""
		if tab.Sink == nil {
			tab.Sink = newTabSink(tab.ID, a, a.ctx)
		}
		hostKey = takeTabSharedHostKey(tab)
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	if hostKey != "" {
		a.releaseSharedHost(hostKey)
	}

	a.buildTabController(tab)
	if tab.Ctrl == nil {
		if tab.StartupErr != "" {
			return fmt.Errorf("workspace failed to restart with corrected root: %s", tab.StartupErr)
		}
		return fmt.Errorf("workspace failed to restart with corrected root")
	}
	return nil
}

// tabWorkspaceRebuildNeeded reports whether the tab's controller is bound to a
// workspace or session other than what the tab now wants — the rebuild
// trigger ensureTabControllerWorkspace acts on. Callers hold tab.ReconcileMu.
func (a *App) tabWorkspaceRebuildNeeded(tab *WorkspaceTab, ctrl control.SessionAPI) bool {
	path, hasBinding := a.reconcileTabWithPinnedSessionMeta(tab)
	desiredRoot := strings.TrimSpace(tab.WorkspaceRoot)
	ctrlRoot, rootOK := safeControllerWorkspaceRoot(ctrl)
	ctrlDir, dirOK := safeControllerSessionDir(ctrl)
	if !rootOK || !dirOK {
		return false
	}
	if !hasBinding {
		if desiredRoot == "" || strings.TrimSpace(ctrlRoot) == "" || sameDesktopPath(ctrlRoot, desiredRoot) {
			return false
		}
	}
	desiredDir := tabSessionDir(tab)
	rootMatches := desiredRoot == "" || sameDesktopPath(ctrlRoot, desiredRoot)
	dirMatches := desiredDir == "" || sameDesktopPath(ctrlDir, desiredDir)
	if !dirMatches && path != "" {
		if validPath, _, err := validateSessionPath(ctrlDir, path); err == nil && sessionRuntimeKey(validPath) == sessionRuntimeKey(path) {
			dirMatches = true
		}
	}
	if strings.TrimSpace(ctrlRoot) == "" && dirMatches {
		rootMatches = true
	}
	if tab.Scope == "global" {
		if strings.TrimSpace(ctrlRoot) == "" {
			rootMatches = true
		}
		if sameDesktopPath(ctrlDir, config.SessionDir()) || sameDesktopPath(ctrlDir, desktopSessionDir(globalWorkspaceRoot())) {
			dirMatches = true
		}
	}
	sessionMatches := path == "" || sessionRuntimeKey(ctrl.SessionPath()) == sessionRuntimeKey(path)
	return !(rootMatches && dirMatches && sessionMatches)
}

func (a *App) ListWorkspaces() []WorkspaceMeta {
	migrateLegacyWorkspacesIntoProjects()
	activeRoot := ""
	cur, _ := os.Getwd()
	a.mu.RLock()
	if tab := a.activeTabLocked(); tab != nil && tab.WorkspaceRoot != "" {
		activeRoot = normalizeProjectRoot(tab.WorkspaceRoot)
	}
	a.mu.RUnlock()
	if activeRoot == "" {
		activeRoot = normalizeProjectRoot(cur)
	}
	projects := loadProjectsFile().Projects
	out := make([]WorkspaceMeta, 0, len(projects))
	for _, project := range projects {
		out = append(out, WorkspaceMeta{
			Path:    project.Root,
			Name:    projectDisplayName(project),
			Current: activeRoot != "" && sameProjectRoot(project.Root, activeRoot),
		})
	}
	return out
}

func (a *App) RemoveWorkspace(dir string) error {
	if dir == "" {
		return fmt.Errorf("workspace path is required")
	}
	dir = normalizeProjectRoot(dir)

	fallback, err := a.removeWorkspaceSessions(dir)
	if err != nil {
		return err
	}

	// The fallback tab is already linked into a.tabs; its controller build is
	// asynchronous and does not touch removed session files, so it does not
	// need the removal lock.
	if fallback != nil {
		a.startTabControllerBuild(fallback)
	}

	forgetWorkspace(dir)
	if err := removeProject(dir); err != nil {
		return err
	}
	// If the removed workspace was the active one, clear the pointer
	// so we don't leave a stale reference to a deleted project.
	if loadWorkspace() == dir {
		if remaining := loadProjectsFile(); len(remaining.Projects) > 0 {
			// Fall back to the first remaining project
			saveWorkspace(remaining.Projects[0].Root)
		} else {
			// No projects left; clear the active pointer entirely
			clearWorkspace()
		}
	}
	a.emitProjectTreeMetadataChanged()
	return nil
}

func (a *App) SwitchWorkspace(dir string) (string, error) {
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = home
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}

	// Open a registered topic so the new workspace appears in the project tree
	// immediately instead of only existing as an in-memory tab.
	topic, err := a.CreateTopic("project", dir, "")
	if err != nil {
		return "", err
	}
	var meta TabMeta
	if a.singleSurfaceLayoutEnabled() {
		meta, err = a.ActivateTopic("project", dir, topic.ID, "")
	} else {
		meta, err = a.OpenProjectTab(dir, topic.ID)
	}
	if err != nil {
		return "", err
	}
	return meta.WorkspaceRoot, nil
}

func (a *App) singleSurfaceLayoutEnabled() bool {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return true
	}
	return singleSurfaceLayoutStyle(cfg.DesktopLayoutStyle())
}

// removeWorkspaceSessions snapshots, unlinks, and closes every tab bound to
// dir under the removal lock, returning the fallback Global tab when the
// removal empties the tab set. Project bookkeeping runs after release.
func (a *App) removeWorkspaceSessions(dir string) (*WorkspaceTab, error) {
	var fallback *WorkspaceTab
	// sessionRemovalMu covers every step that can still touch this workspace's
	// session files; a runtime unlinked from a.tabs/detachedSessions is invisible
	// to DeleteSession/TrashTopic/RestoreSession and must stop writing first.
	if err := func() error {
		defer a.lockRuntimeMutation("remove-workspace")()
		a.sessionRemovalMu.Lock()
		defer a.sessionRemovalMu.Unlock()

		type workspaceTabCandidate struct {
			id  string
			tab *WorkspaceTab
		}

		var closeTabs []*WorkspaceTab
		var closeDetached []*WorkspaceTab
		a.mu.Lock()
		if a.workspaceHasRunningSessions(dir) {
			a.mu.Unlock()
			return fmt.Errorf("workspace has running sessions; stop them before removing")
		}
		candidates := make([]workspaceTabCandidate, 0)
		for id, tab := range a.tabs {
			if !tabInWorkspace(tab, dir) {
				continue
			}
			candidates = append(candidates, workspaceTabCandidate{id: id, tab: tab})
		}
		a.mu.Unlock()

		snapshotted := make(map[string]*WorkspaceTab, len(candidates))
		// tl1502: the user can delete the workspace folder outside the app while
		// its tabs are still open. The pre-unlink snapshot then has nothing left
		// to save FOR — the workspace is being removed either way — so a root
		// that no longer exists must skip the snapshot instead of failing the
		// whole removal with "save current session before removing workspace".
		// Removal is a registry eviction (forgetWorkspace + removeProject below,
		// both pure JSON and already idempotent toward missing paths); a missing
		// disk path must not block it.
		rootGone := !existingDirectory(dir)
		for _, candidate := range candidates {
			id, tab := candidate.id, candidate.tab
			snapshotted[id] = tab
			if rootGone {
				slog.Warn("desktop: skip snapshot before removing workspace; root no longer exists", "tab", id, "workspace", dir)
				continue
			}
			if err := a.snapshotTabDurable(tab); err != nil {
				slog.Warn("desktop: snapshot before removing workspace failed", "tab", id, "workspace", dir, "err", err)
				return fmt.Errorf("save current session before removing workspace: %w", err)
			}
		}

		a.mu.Lock()
		if a.workspaceHasRunningSessions(dir) {
			a.mu.Unlock()
			return fmt.Errorf("workspace has running sessions; stop them before removing")
		}
		for id, tab := range a.tabs {
			if tabInWorkspace(tab, dir) && snapshotted[id] != tab {
				a.mu.Unlock()
				return fmt.Errorf("workspace tabs changed while removing; retry")
			}
		}
		for _, candidate := range candidates {
			id, tab := candidate.id, candidate.tab
			if tab == nil || a.tabs[id] != tab || !tabInWorkspace(tab, dir) {
				continue
			}
			a.markTabRemovedLocked(tab)
			closeTabs = append(closeTabs, tab)
			delete(a.tabs, id)
			a.removeTabOrderLocked(id)
			if a.activeTabID == id {
				a.activeTabID = ""
			}
		}
		for key, tab := range a.detachedSessions {
			if !tabInWorkspace(tab, dir) {
				continue
			}
			closeDetached = append(closeDetached, tab)
			delete(a.detachedSessions, key)
		}
		if len(a.tabs) == 0 {
			fallback = a.createTabEntry("global", globalTabWorkspaceRoot(), "")
			fallback.TopicTitle = "Global"
			fallback.Sink = newTabSink(fallback.ID, a, a.ctx)
			a.tabs[fallback.ID] = fallback
			a.tabOrder = append(a.tabOrder, fallback.ID)
			a.activeTabID = fallback.ID
		} else if a.activeTabID == "" {
			if ordered := a.orderedTabIDsLocked(); len(ordered) > 0 {
				a.activeTabID = ordered[0]
			}
		}
		a.saveTabsLocked()
		a.mu.Unlock()

		for _, tab := range closeTabs {
			a.closeTabRuntimeAdmissionHeld(tab)
		}
		for _, tab := range closeDetached {
			a.closeTabRuntimeAdmissionHeld(tab)
		}
		return nil
	}(); err != nil {
		return nil, err
	}
	return fallback, nil
}

// workspaceHasRunningSessions reports whether any tab bound to dir still has
// active runtime work. Callers hold a.Mu.
func (a *App) workspaceHasRunningSessions(dir string) bool {
	for _, tab := range a.tabs {
		if tabInWorkspace(tab, dir) && tab.HasActiveRuntimeWork() {
			return true
		}
	}
	for _, tab := range a.detachedSessions {
		if tabInWorkspace(tab, dir) && tab.HasActiveRuntimeWork() {
			return true
		}
	}
	return false
}

// createAppMenu builds the native application menu bar. macOS only: it's the
// platform convention there, and the Edit menu's standard roles are what make
// Cmd+C/V work in the webview. On Windows/Linux a menu bar renders as a stray
// in-window "File" strip (the Edit/Window mac roles don't show), so return nil.
func (a *App) createAppMenu() *menu.Menu {
	if goruntime.GOOS != "darwin" {
		return nil
	}

	m := menu.NewMenu()

	m.Append(menu.AppMenu())

	fileMenu := m.AddSubmenu("File")
	fileMenu.AddText("Settings", keys.CmdOrCtrl(","), func(_ *menu.CallbackData) {
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "app:open-settings")
		}
	})
	fileMenu.AddText("Toggle Developer Tools", keys.CmdOrCtrl("i"), func(_ *menu.CallbackData) {
		if a.ctx != nil {
			wailsruntime.WindowExecJS(a.ctx, `window.webkit.messageHandlers.external.postMessage("wails:openInspector");`)
		}
	})
	fileMenu.AddText("Show Reasonix", nil, func(_ *menu.CallbackData) {
		a.showMainWindow()
	})
	fileMenu.AddText("Quit Reasonix", keys.CmdOrCtrl("q"), func(_ *menu.CallbackData) {
		a.quitApp()
	})
	m.Append(menu.EditMenu())
	m.Append(menu.WindowMenu())

	return m
}

// buildTabControllerBoot is a thin wrapper around boot.BuildWithAssembly so
// the large controller assembly path can stay under function-size / complexity
// budgets. Task 405 Q1: the assembly is surfaced so the startup chain can feed
// the 363A runtime-reuse pool (hit → skip discovery; post-build → store).
// opts.ReuseAssembly may be nil (gate off / cold pool) — BuildWithAssembly
// then behaves exactly like boot.Build.
func (a *App) buildTabControllerBoot(ctx context.Context, opts boot.Options) (control.SessionAPI, *boot.ReusedAssembly, error) {
	return boot.BuildWithAssembly(ctx, opts)
}

// buildTabControllerBootFenced keeps optimistic builds concurrent with each
// other but excludes live MCP mutation. The generation check happens after the
// gate so a build that loaded stale configuration never launches extensions.
func (a *App) buildTabControllerBootFenced(ctx context.Context, generation uint64, opts boot.Options) (control.SessionAPI, *boot.ReusedAssembly, error) {
	a.extensionBuildMu.RLock()
	defer a.extensionBuildMu.RUnlock()
	if a.currentExtensionGeneration() != generation {
		return nil, nil, errTabControllerExtensionsChanged
	}
	return a.buildTabControllerBoot(ctx, opts)
}

// lockTabControllerPublication makes extension generation and project
// maintenance reservations part of the same publication admission. An MCP
// writer bumps the generation before releasing runtimeAdmissionMu, while a
// worktree mutation publishes its canonical reservation before releasing the
// write side, so neither stale registries nor a late project controller can be
// installed afterward.
func (a *App) lockTabControllerPublication(generation uint64, scope, workspaceRoot string) (func(), bool) {
	a.runtimeAdmissionMu.RLock()
	if a.currentExtensionGeneration() != generation {
		a.runtimeAdmissionMu.RUnlock()
		return nil, false
	}
	if scope != "project" {
		return a.runtimeAdmissionMu.RUnlock, true
	}
	key := canonicalRuntimeRoot(workspaceRoot)
	if key == "" || a.workspaceMergeReservedSnapshot(key) {
		a.runtimeAdmissionMu.RUnlock()
		return nil, false
	}
	return a.runtimeAdmissionMu.RUnlock, true
}

func (a *App) handleTabControllerBootError(
	tab *WorkspaceTab,
	registration *sharedHostMCPRegistration,
	rootKey string,
	buildGeneration uint64,
	wailsCtx context.Context,
	err error,
) bool {
	if err == nil {
		return false
	}
	registration.rollback()
	if errors.Is(err, errTabControllerExtensionsChanged) {
		a.abandonSupersededBuild(tab, nil, rootKey, "")
		a.scheduleDeferredStartupBuild(tab.ID)
		return true
	}
	a.mu.Lock()
	if a.tabBuildSupersededLocked(tab, buildGeneration) {
		a.mu.Unlock()
		a.abandonSupersededBuild(tab, nil, rootKey, "")
		return true
	}
	leaseHeld, save := a.markTabStartupFailureLocked(tab, err, keepStartupRestore)
	hostKey := takeTabSharedHostKey(tab)
	tab.ReleaseSessionLease()
	a.mu.Unlock()
	a.writeTabsSaveRequest(save)
	if hostKey != "" {
		a.releaseSharedHost(hostKey)
	}
	if leaseHeld {
		a.scheduleDeferredStartupBuild(tab.ID)
	}
	a.emitReady(wailsCtx, tab.ID)
	return true
}

// kickTabEviction schedules an async eviction check for the tab that just lost
// the foreground. Safe to call for tabs that cannot be evicted — the gate
// re-verifies everything after the debounce. Armed only on the Wails runtime
// (a.Ctx non-nil), the same convention as startHistoryIdlePrefetch /
// startHistoryIndexMigration: a test-constructed App never spawns background
// goroutines that would reach back into a stale App after the test returns.
//
// tl2309：每次武装登记一个新的离开序号，回调携带「武装时的 tab 指针 + 序号」。
// 两连离开交叉时（离开① → 中途回来 → 离开②），离开①的回调在防抖窗到期时
// 已相对最新离开过期，按序号废弃——否则它会在第二次离开仅 1 秒后就驱逐，
// 第二次防抖窗失效。
func (a *App) kickTabEviction(tabID string) {
	if tabID == "" || a.ctx == nil {
		return
	}
	tab, seq, ok := a.armTabEviction(tabID)
	if !ok {
		return
	}
	procutil.GoSafe("tabEviction", func() {
		time.Sleep(historyTabEvictionDebounce)
		runIdleTabEviction(a, tabID, tab, seq, defaultTabRevisitPolicy())
	}, a.panicSink)
}

// armTabEviction records a new leave generation for the tab and returns the
// armed identity (tab pointer + seq) the callback must carry. Caller-visible
// copy so the sleeping goroutine never re-reads "latest" state as its own.
func (a *App) armTabEviction(tabID string) (*WorkspaceTab, uint64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	tab, live := a.tabs[tabID]
	if !live {
		return nil, 0, false
	}
	if a.tabEvictionLeaveSeq == nil {
		a.tabEvictionLeaveSeq = make(map[string]uint64)
	}
	a.tabEvictionLeaveSeq[tabID]++
	return tab, a.tabEvictionLeaveSeq[tabID], true
}

// evictIdleTabRuntime releases one backgrounded tab's session runtime when
// every guard holds. One-shot: a failed gate just drops this round. Direct
// callers (tests, non-armed paths) run under the CURRENT leave generation, so
// they behave exactly as before tl2309; only callbacks armed by an older
// kickTabEviction can be discarded.
func (a *App) evictIdleTabRuntime(tabID string) {
	a.mu.RLock()
	tab := a.tabs[tabID]
	var seq uint64
	if a.tabEvictionLeaveSeq != nil {
		seq = a.tabEvictionLeaveSeq[tabID]
	}
	a.mu.RUnlock()
	if tab == nil {
		return
	}
	runIdleTabEviction(a, tabID, tab, seq, tabRevisitPolicy{})
}

// runIdleTabEviction carries the identity and sequence from one leave.
// Direct callers use the zero policy to skip the optional revisit window.
func runIdleTabEviction(a *App, tabID string, armedTab *WorkspaceTab, armedSeq uint64, policy tabRevisitPolicy) {
	retained := false
	a.evictIdleTabRuntimeUnderBarrier(tabID, armedTab, armedSeq, func() bool {
		retained = policy.reserve(a)
		return retained
	})
	if retained {
		// Wait without holding either runtime barrier. Re-enter the exact same
		// guards once, without permission to extend the deadline again.
		if !policy.wait(a, armedTab, tabID, armedSeq) {
			return
		}
		a.evictIdleTabRuntimeUnderBarrier(tabID, armedTab, armedSeq, nil)
	}
	// 竞态收口：用户在驱逐执行窗内点回该 tab 时，Ctrl 仍非 nil——SetActiveTab
	// 的 kickLazyBuild 判 false，不会起构建；驱逐落地后它就是个没人构建的
	// 骨架。屏障已释放，此处按最新状态补探测重建（ lazyTabNeedsBuildLocked
	// 复查幂等：已被别的路径构建过即不重复）。
	a.mu.RLock()
	tab := a.tabs[tabID]
	needsBuild := tab != nil && a.activeTabID == tabID && lazyTabNeedsBuildLocked(tab)
	a.mu.RUnlock()
	if needsBuild {
		slog.Info("desktop: rebuilding tab evicted mid-switch", "tab", tabID)
		a.startTabControllerBuild(tab)
	}
}

func (a *App) evictIdleTabRuntimeUnderBarrier(tabID string, armedTab *WorkspaceTab, armedSeq uint64, retain func() bool) {
	defer a.lockRuntimeMutation("evict-tab")()
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()

	a.mu.RLock()
	tab := a.tabs[tabID]
	if tab == nil || tab.Removed || tab.Closing || tab.Autopilot || tab.ReadOnly {
		a.mu.RUnlock()
		return
	}
	// tl2309：过期回调废弃——武装序号已不是最新（有更新的离开）或绑定身份
	// 已变（tab 被关闭后同 ID 重建），本轮弃权；最新离开自有自己的回调。
	if tab != armedTab || a.tabEvictionLeaveSeq[tabID] != armedSeq {
		a.mu.RUnlock()
		slog.Debug("desktop: idle tab eviction dropped (stale leave callback)", "tab", tabID)
		return
	}
	if a.activeTabID == tabID {
		// 用户在防抖窗内切回来了：不驱逐。
		a.mu.RUnlock()
		return
	}
	ctrl := tab.Ctrl
	if ctrl == nil || tab.BuildCancel != nil || strings.TrimSpace(tab.StartupErr) != "" {
		a.mu.RUnlock()
		return
	}
	if tab.HasActiveRuntimeWork() {
		a.mu.RUnlock()
		return
	}
	sessionPath := tabCurrentSessionPath(tab)
	if strings.TrimSpace(sessionPath) == "" {
		a.mu.RUnlock()
		return
	}
	if !historyColdDecodeOversize(sessionPath) {
		// 小会话不值得驱逐（解码态本身可忽略）。
		a.mu.RUnlock()
		return
	}
	busy := false
	for _, detached := range a.detachedSessions {
		if detached == tab {
			busy = true
		}
	}
	if busy {
		a.mu.RUnlock()
		return
	}
	a.mu.RUnlock()

	// 屏障已挡住新轮/新构建。此刻再核活路径状态：轮可能刚结束、自动保存可能
	// 未落——有未保存变更就放弃（下轮重试），已落盘才继续。
	if ctrl.SessionHasUnsavedChanges() {
		slog.Debug("desktop: idle tab eviction skipped (unsaved changes)", "tab", tabID)
		return
	}
	if status := ctrl.RuntimeStatus(); status.Running || status.PendingPrompt || status.BackgroundJobs > 0 {
		slog.Debug("desktop: idle tab eviction skipped (runtime work)", "tab", tabID)
		return
	}

	a.mu.RLock()
	// 驱逐执行期间 tab 可能被关掉/换绑：指针与绑定以锁内最新为准。
	tab = a.tabs[tabID]
	if tab == nil || tab.Removed || tab.Ctrl != ctrl {
		a.mu.RUnlock()
		return
	}
	closeSink := tab.Sink
	a.mu.RUnlock()

	if retain != nil && retain() {
		return
	}
	slog.Info("desktop: evicting idle background tab runtime (tl1281)",
		"tab", tabID, "path", sessionPath)
	// tl2127 屏障第一步：先清路径阻断新快照进入释放区（在途保存经 snapshotMu
	// 串行自然落定，新保存从此刻起 no-op）。
	ctrl.SetSessionPath("")
	restore := func(reason string) {
		// tl2309 屏障中止恢复：控制器仍在服务，持久化必须回到普通态——
		// 非空重绑撤销 persistenceDetached（tl2127 契约），否则后续每笔
		// 快照静默 no-op，重开即丢内容。重绑在 snapshotMu 上排队，与在途
		// 保存互斥；本函数持有的 sessionRemovalMu/runtimeAdmission 写锁均
		// 不在保存方所需锁链上，不构成等待死锁。
		slog.Debug("desktop: idle tab eviction aborted, persistence restored", "tab", tabID, "reason", reason)
		ctrl.SetSessionPath(sessionPath)
	}
	if !a.awaitIdleTabAutosave(tab) {
		// 快照迟迟不落：放弃本轮，别让 Close 跟一次在飞的保存竞写。
		// tl2309：放弃前恢复绑定（改前直接 return，留下脱离态的存活控制器）。
		restore("snapshot still saving")
		return
	}
	// tl2309 等待窗重验：awaitIdleTabAutosave 可长至 5 秒，期间用户可切回
	// （SetActiveTab 不持 sessionRemovalMu）、可再离开（新离开序号武装）。
	// 重验不过=身份/活跃/序号任一已变，恢复绑定放弃本轮——不可逆解绑只在
	// 重验通过后执行。
	a.mu.RLock()
	tab = a.tabs[tabID]
	rebound := tab == nil || tab.Removed || tab.Ctrl != ctrl ||
		a.activeTabID == tabID || a.tabEvictionLeaveSeq[tabID] != armedSeq
	a.mu.RUnlock()
	if rebound {
		restore("tab rebound during save wait")
		return
	}
	ctrl.Cancel()
	ctrl.Close()
	a.releaseTabSharedHost(tab)
	if closeSink != nil {
		closeSink.ClearContext()
	}
	tab.ReleaseSessionLease()
	a.mu.Lock()
	if cur := a.tabs[tabID]; cur == tab {
		// 回到任务 619② 骨架态：无控制器、冷读可读、点击懒构建。
		tab.Ctrl = nil
		tab.Ready = false
	}
	a.releaseSessionRuntimeLocked(tab)
	a.mu.Unlock()
}

// awaitIdleTabAutosave waits for an in-flight tab snapshot to finish WITHOUT
// marking the tab closing — eviction keeps the tab alive, and closing is a
// one-way flag (nothing resets it), so setting it here would silently disable
// every future snapshot of the rebuilt session. Bounded poll instead of a
// cond wait: false = still saving past the deadline, and the caller aborts
// this round (conservative; the next switch-away retries).
func (a *App) awaitIdleTabAutosave(tab *WorkspaceTab) bool {
	if tab == nil {
		return true
	}
	deadline := time.Now().Add(idleTabAutosaveWaitLimit)
	for {
		tab.SaveMu.Lock()
		saving := tab.Saving
		tab.SaveMu.Unlock()
		if !saving {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (a *App) setTabReadOnly(tabID string, readOnly bool) {
	var terminalSessions []*terminalSession
	a.mu.Lock()
	tab := a.tabs[tabID]
	if tab == nil || (tab.ReadOnly == readOnly && (readOnly || !tab.Takeover.Spectator)) {
		a.mu.Unlock()
		return
	}
	if a.terminals != nil {
		if readOnly {
			// Close the creation gate and detach existing sessions before
			// exposing the tab as read-only. The process I/O cleanup happens
			// after App.Mu is released.
			terminalSessions = a.terminals.detachForTab(tabID)
		} else {
			// Reopen the terminal gate before exposing the tab as writable. A
			// concurrent create must never observe writable App state while
			// the terminal manager still treats this tab as closed.
			a.terminals.reopenForTab(tabID)
		}
	}
	tab.ReadOnly = readOnly
	if !readOnly {
		tab.Takeover.Spectator = false
	}
	a.saveTabsLocked()
	a.mu.Unlock()
	if len(terminalSessions) > 0 {
		// Existing shells can keep modifying the workspace without renderer
		// input, so entering a read-only channel must terminate them as part of
		// the same capability transition.
		a.terminals.closeSessions(terminalSessions)
	}
}

func (a *App) tabReconcileMemoKeyOf(tab *WorkspaceTab) tabReconcileMemoKey {

	a.mu.RLock()

	sessionPath := canonicalTabSessionPath(tab.SessionPath)

	key := tabReconcileMemoKey{

		SessionPath: sessionPath,

		Scope: tab.Scope,

		WorkspaceRoot: tab.WorkspaceRoot,

		TopicID: tab.TopicID,

		BuildGeneration: tab.BuildGeneration,
	}

	a.mu.RUnlock()

	key.ProjectsStamp = configFileStampOf(filepath.Join(desktopConfigDir(), desktopProjectsFile))

	key.OrgStamp = configFileStampOf(filepath.Join(desktopConfigDir(), desktopProjectOrganizationFile))

	if sessionPath != "" {

		// Task 1161: existence-only for the transcript itself — appends cannot

		// move the binding, and their mtime churn kept this memo dead on

		// active tabs.

		key.SessionStamp = sessionTranscriptStampOf(sessionPath)

		if metaPath := agent.BranchMetaPath(sessionPath); metaPath != "" {

			key.MetaStamp = configFileStampOf(metaPath)

		}

	}

	return key

}

func (a *App) tabReconcileMemoResultFor(tab *WorkspaceTab) (path string, ok bool, fresh bool) {

	if tab == nil || strings.TrimSpace(tab.ID) == "" {

		return "", false, false

	}

	key := a.tabReconcileMemoKeyOf(tab)

	a.mu.RLock()

	defer a.mu.RUnlock()

	if tab.ReconcileMemo.Key != key {

		return "", false, false

	}

	return tab.ReconcileMemo.Path, tab.ReconcileMemo.Ok, true

}

func (a *App) storeTabReconcileResult(tab *WorkspaceTab, path string, ok bool) {

	if tab == nil || strings.TrimSpace(tab.ID) == "" {

		return

	}

	key := a.tabReconcileMemoKeyOf(tab)

	a.mu.Lock()

	tab.ReconcileMemo = tabReconcileMemo{Key: key, Path: path, Ok: ok}

	a.mu.Unlock()

}

func (a *App) reconcileTabWithPinnedSessionMeta(tab *WorkspaceTab) (string, bool) {
	path, ok, _ := a.reconcileTabWithPinnedSessionMetaObserved(tab, nil)
	return path, ok
}

// reconcileTabWithPinnedSessionMetaObserved is the instrumented twin of
// reconcileTabWithPinnedSessionMeta: same steps in the same order, plus (a)
// a reconcileObservation for the effort breakdown and (b) mark calls that
// append the in-flight phase to the tab's effort-read phase trail
// (effort_phase_trail.go), so the 2s-timeout warn line names the step the
// read stands in instead of only "reconcile". mark is nil for every
// non-effort caller (the plain wrapper above keeps the old signature). The
// slow-phase log now starts at reconcile entry, so its total_ms spans the
// memo check too — the previously unattributed memo-key time no longer falls
// between the lines.
func (a *App) reconcileTabWithPinnedSessionMetaObserved(tab *WorkspaceTab, mark func(phase string)) (path string, ok bool, obs reconcileObservation) {
	markPhase := func(phase string) {
		if mark != nil {
			mark(phase)
		}
	}
	if tab == nil {
		return "", false, obs
	}
	start := time.Now()
	sessionPath, ctrl, scope, workspaceRoot, current, entryFresh := a.readReconcileEntry(tab)
	if !entryFresh {
		// tl1500 刀①: 写锁被持有/排队时不排队应答——「无法探测变更」按
		// 「绑定未变」处理：tab 自身的绑定路径原样作为 settled 结果返回
		// （与 memo 命中同形状），绝不进入走 a.Mu 的 memo/apply 后段。无
		// 绑定路径则按无绑定应答。切 tab 绑定/文件/记忆等读者在保存家族
		// 占锁期间由此保持 <100ms 返回（2026-11-08 装机挂死主链）。
		obs.stale = true
		slog.Warn("desktop: session reconcile stale fallback (writer holds a.Mu; tl1500 刀①)",
			"tab", tab.ID, "cause", "binding_snapshot_stale")
		a.logSlowSessionReconcile(tab, start, "stale_snapshot", time.Since(start))
		if sessionPath != "" {
			return sessionPath, true, obs
		}
		return "", false, obs
	}
	if current != tab {
		return "", false, obs
	}
	// Task 691: the task-639 memo now gates EVERY caller, not just the effort
	// read. One tab switch was firing 30-70 full reconciles through the other
	// callers (reconciledSessionPathForTab, activeSessionDir, memory/settings
	// reads) — each a confirmed-nothing re-derivation of a settled binding,
	// ~150-250ms under disk pressure, stacking into the switch-tab ancillary
	// and meta legs. A fresh memo serves the stored (path, ok) outcome; any
	// input that could move a binding busts it and the next call re-reconciles
	// once (tab_reconcile_memo.go for the freshness contract).
	markPhase("memo")
	memoPath, memoOK, fresh := a.tabReconcileMemoResultFor(tab)
	obs.memoMs = time.Since(start)
	if fresh {
		obs.memoHit = true
		// Task 889: a slow settled skip (memo key stats + lock waits under
		// congestion) now lands as a phase log instead of staying an
		// unattributed reconcile_ms in the effort breakdown.
		a.logSlowSessionReconcile(tab, start, "memo", obs.memoMs)
		return memoPath, memoOK, obs
	}
	// Task 889: without this line a slow key computation in front of a walk
	// would be swallowed by the walk's own phase log (total_ms includes
	// memo time, phase_ms does not).
	a.logSlowSessionReconcile(tab, start, "memokey", obs.memoMs)
	if a.reconcileReadProbe != nil {
		a.reconcileReadProbe(tab.ID)
	}
	// Task 639: phase timers only — this reconcile is on the effort read
	// path, and the slow log below is what turns a 1.2s sample into a named
	// culprit (path branch, binding resolve, or binding apply).
	walkStart := time.Now()
	defer func() { obs.walkMs = time.Since(walkStart) }()
	if sessionPath != "" {
		branchStart := time.Now()
		markPhase("path")
		resolved, ok := a.reconcileTabWithSessionPathMarked(tab, sessionPath, mark)
		a.logSlowSessionReconcile(tab, start, "path", time.Since(branchStart))
		if ok {
			a.storeTabReconcileResult(tab, resolved, true)
			return resolved, true, obs
		}
	}
	if ctrl == nil {
		a.storeTabReconcileResult(tab, "", false)
		return "", false, obs
	}
	sessionPath = strings.TrimSpace(ctrl.SessionPath())
	if sessionPath == "" {
		a.storeTabReconcileResult(tab, "", false)
		return "", false, obs
	}
	resolveStart := time.Now()
	markPhase("resolve")
	binding, ok := a.resolveSessionBinding(sessionPath)
	resolveMs := time.Since(resolveStart)
	if !ok {
		a.logSlowSessionReconcile(tab, start, "resolve", resolveMs)
		a.storeTabReconcileResult(tab, "", false)
		return "", false, obs
	}
	if scope == "project" && binding.Scope != "project" && normalizeProjectRoot(workspaceRoot) != "" {
		if root, ok := safeControllerWorkspaceRoot(ctrl); ok && sameProjectRoot(root, workspaceRoot) {
			a.storeTabReconcileResult(tab, "", false)
			return "", false, obs
		}
	}
	applyStart := time.Now()
	markPhase("apply")
	a.applySessionBindingToTab(tab, binding)
	applyMs := time.Since(applyStart)
	a.logSlowSessionReconcile(tab, start, "apply", applyMs)
	a.storeTabReconcileResult(tab, binding.Path, true)
	return binding.Path, true, obs
}

func (a *App) reconcileTabWithSessionPath(tab *WorkspaceTab, sessionPath string) (string, bool) {
	return a.reconcileTabWithSessionPathMarked(tab, sessionPath, nil)
}

// readReconcileEntry reads the reconcile inputs (tab identity + binding
// fields). tl1500 刀①: TryRLock first — on success this is the exact locked
// read the old entry did, plus a binding-snapshot publish; when a writer holds
// or queues on a.Mu, fresh=false and only the tab's own session path is
// served, letting the caller treat "cannot probe for changes" as "binding
// unchanged" instead of joining the reader convoy. The lock-free field read in
// the stale arm follows the activeWorkspaceRoot precedent (binding reads may
// be served outside a.Mu when the probing lock is unavailable).
func (a *App) readReconcileEntry(tab *WorkspaceTab) (sessionPath string, ctrl control.SessionAPI, scope, workspaceRoot string, current *WorkspaceTab, fresh bool) {
	if a.mu.TryRLock() {
		current = a.tabs[tab.ID]
		sessionPath = strings.TrimSpace(tab.SessionPath)
		ctrl = tab.Ctrl
		scope = tab.Scope
		workspaceRoot = tab.WorkspaceRoot
		a.publishBindingSnapshotLocked()
		a.mu.RUnlock()
		return sessionPath, ctrl, scope, workspaceRoot, current, true
	}
	// Stale: caller must skip the memo/walk/apply legs.
	return strings.TrimSpace(tab.SessionPath), nil, "", "", nil, false
}

// reconcileTabWithSessionPathMarked is the instrumented twin of
// reconcileTabWithSessionPath: identical body, with the resolve/apply
// sub-steps announced to the effort-read phase trail when mark is non-nil.
// The split matters during congestion — the binding walk (disk) and the
// apply (App.Mu publish, where field samples queued for 90s+) are different
// culprits behind the same reconcile_ms.
func (a *App) reconcileTabWithSessionPathMarked(tab *WorkspaceTab, sessionPath string, mark func(phase string)) (string, bool) {
	if tab == nil || strings.TrimSpace(sessionPath) == "" {
		return "", false
	}
	if mark != nil {
		mark("resolve")
	}
	binding, ok := a.resolveSessionBinding(sessionPath)
	if !ok {
		return "", false
	}
	if mark != nil {
		mark("apply")
	}
	a.applySessionBindingToTab(tab, binding)
	return binding.Path, true
}

// SetActiveTab switches the frontend's active tab. Restored remote shells
// reconnect only when activated.
func (a *App) SetActiveTab(tabID string) error {
	start := time.Now()
	var path string
	var snapshotMs, saveMs int64
	// Task 692 (issue #37): the backend half of a tab switch had no timing at
	// all — the frontend stage probes (ReportTabSwitchTiming) only cover the
	// WebView side, so a 1050ms SetActiveTab left zero trace in desktop.log.
	// Registered before the lock so the slow log fires after the unlock defer.
	defer func() { logSlowSetActiveTab(start, tabID, path, snapshotMs, saveMs) }()
	a.tabSelectionMu.Lock()
	defer a.tabSelectionMu.Unlock()

	if a.registry == nil { // 写路径惰性兜底装配（E2-W1 测试兼容）：零值 Registry 即 bare Registry 可驱动（Registry 设计自证）
		a.registry = &desktopremote.Registry{}
	}
	a.registry.Mu.Lock()
	if _, isRemote := a.registry.Tabs[tabID]; isRemote {
		path = "remote"
		switchingFromLocal := a.registry.Layout.ActiveID == ""
		a.registry.Mu.Unlock()
		if switchingFromLocal {
			if err := a.snapshotActiveLocalBeforeRemote(); err != nil {
				return err
			}
		}

		a.registry.Mu.Lock()
		tab, isRemote := a.registry.Tabs[tabID]
		if !isRemote {
			a.registry.Mu.Unlock()
			return fmt.Errorf("tab %q not found", tabID)
		}
		a.registry.Layout.ActiveID = tabID
		revive := tab.State == "disconnected"
		terminalState, terminalErr := "", ""
		if revive {
			tab.State = "connecting"
		} else if tab.State == "error" || tab.State == "serve_down" {
			terminalState, terminalErr = tab.State, tab.Err
		}
		hostID, workspace := tab.Ref.HostID, tab.Ref.Workspace
		a.registry.Mu.Unlock()
		if revive {
			a.registry.EmitRemoteTabState(tabID, "connecting", "")
			procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabServe", func() { a.bootstrapRemoteTab(tabID, hostID, workspace) }, a.panicSink)
		} else if terminalState != "" {
			// A restored shell can fail before its React surface subscribes. Re-publish
			// the authoritative terminal state on activation so the recovery UI does
			// not remain on an inferred connecting placeholder.
			a.registry.EmitRemoteTabState(tabID, terminalState, terminalErr)
		}
		segStart := time.Now()
		a.saveTabsFromRemote()
		saveMs = time.Since(segStart).Milliseconds()
		return nil
	}
	a.registry.Mu.Unlock()
	a.mu.RLock()
	_, ok := a.tabs[tabID]
	alreadyActive := a.activeTabID == tabID
	a.mu.RUnlock()
	if !ok {
		return fmt.Errorf("tab %q not found", tabID)
	}
	if alreadyActive {
		path = "same-active"
		a.registry.Mu.Lock()
		a.registry.Layout.ActiveID = ""
		a.registry.Mu.Unlock()
		segStart := time.Now()
		a.saveTabsFromRemote()
		saveMs = time.Since(segStart).Milliseconds()
		return nil
	}
	a.mu.RLock()
	active := a.tabs[a.activeTabID]
	a.mu.RUnlock()
	path = "local"
	// tl2310: 切换分层关联计时的 backend 记录从这里开（已排除 remote /
	// same-active 非切换形态）。保存链两段与运行时构建段随后回填；前端段由
	// 前端 hydrate 完成时经 ReportSwitchTrace 一次性合并成聚合行。采样关闭
	// 时 trace=nil，以下各 note 全部空操作。
	switchTrace := switchTraces.beginBackend(tabID)
	segStart := time.Now()
	if err := a.snapshotTabForSwitch(active); err != nil {
		return err
	}
	snapshotMs = time.Since(segStart).Milliseconds()

	a.mu.Lock()
	if _, ok := a.tabs[tabID]; !ok {
		a.mu.Unlock()
		return fmt.Errorf("tab %q not found", tabID)
	}
	if a.activeTabID == tabID {
		a.mu.Unlock()
		a.registry.Mu.Lock()
		a.registry.Layout.ActiveID = ""
		a.registry.Mu.Unlock()
		a.saveTabsFromRemote()
		return nil
	}
	a.activeTabID = tabID
	next := a.tabs[tabID]
	// 任务 619 ②: activating a lazy restored tab kicks its controller build.
	// Startup only builds the previously-active (and autopilot) tabs; the rest
	// stay published skeletons. A click is the load trigger.
	kickLazyBuild := lazyTabNeedsBuildLocked(next)
	// A direct click supersedes pending publication without cancelling its
	// build: the tab stays open, and selecting that same tab keeps it alive.
	supersededReq, supersededTab := a.supersedePendingTopicActivationLocked(tabID, false)
	dir, entries, activeID, version := a.saveTabsCollectLocked()
	a.mu.Unlock()
	a.registry.Mu.Lock()
	a.registry.Layout.ActiveID = ""
	a.registry.Mu.Unlock()

	// I/O outside the lock — disk writes can block for hundreds of ms on
	// Windows when antivirus or the search indexer briefly locks the file.
	segStart = time.Now()
	a.saveTabsWrite(dir, entries, activeID, version)
	saveMs = time.Since(segStart).Milliseconds()
	// tl2310: 保存链段（snapshot 调度 + tabs 写盘）回填 backend 记录。
	switchTraces.noteSave(switchTrace, snapshotMs, saveMs)
	if active != nil {
		active.ClearRuntimeDisplayCurrency()
	}
	if next != nil {
		next.ClearRuntimeDisplayCurrency()
	}
	if supersededReq != "" {
		a.emitTopicActivation(TopicActivationEvent{RequestID: supersededReq, TabID: supersededTab, Phase: topicActivationPhaseCancelled})
	}
	if kickLazyBuild {
		a.startTabControllerBuild(next)
	} else {
		// tl2310: 未触发构建 = controller 已就绪（驻留命中形态），运行时段
		// 记 0 闭环；触发构建的切换由 buildTabControllerWithContextCore 终态
		// 回填（晚于前端回传时输出 runtime 补发行）。
		switchTraces.noteRuntimeReady(switchTrace, 0)
	}
	// tl1281 切换驱逐：旧活跃 tab 防抖后空闲即释放解码态（oversize 会话才
	// 驱逐；守卫在 evictIdleTabRuntime 内全量重查）。async——切换路径零延迟。
	if active != nil && active.ID != tabID {
		a.kickTabEviction(active.ID)
	}
	a.kickDeferredRebuildRetry()
	// 任务 451 方案 B：切换是预取候选变化的事件（新活跃 tab 让位出候选、
	// 旧活跃 tab 若无 runtime 则成为冷候选），kick 一轮防抖预取。
	a.kickHistoryIdlePrefetch()
	return nil
}

// snapshotTabForSwitch is the SetActiveTab form of snapshotTabForAction. A tab
// click must not queue on the session save-path mutex: behind a large
// session's full-decode load that wait measured p50 28s / max 69s (schema-2
// replay research 2026-10-04) and is the whole "tab switch takes >10s" report.
//
// 任务 831①: the uncontended inline snapshot is gone too. The P14 try-lock
// still serialized a full marshal+digest+append pass into the click whenever
// the save path happened to be free — on a 728MB session that measured
// SetActiveTab slow total_ms=1003 snapshot_ms=1000. Now every state hands the
// flush to the tab's background snapshot loop (scheduleTabSnapshot): it is
// single-flight per tab and refuses work once the tab closes, so it cannot
// race DeleteSession (#4384); append-only semantics make a slightly-late flush
// lossless; and TurnDone autosave has already persisted every completed turn,
// so the switch-time snapshot is a durability net rather than the only copy.
// The former legacy blocking fallback (controllers without the try-lock
// capability) degrades to the same loop — no synchronous snapshot remains on
// this path. Close, shutdown, and remote-takeover paths keep their
// synchronous snapshots.
func (a *App) snapshotTabForSwitch(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	readOnly := tab.ReadOnly
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if readOnly || ctrl == nil {
		return nil
	}
	a.scheduleTabSnapshot(tab.ID)
	return nil
}

// markTabStartupFailureLocked owns the failed-startup state transition. A
// terminal recovery failure also returns a tab snapshot to write after unlock.
func (a *App) markTabStartupFailureLocked(tab *WorkspaceTab, err error, policy startupFailureRestorePolicy) (bool, *tabsSaveRequest) {
	leaseHeld := setTabStartupError(tab, err)
	tab.Ready = false
	phase := sessionRuntimeFailed
	if leaseHeld {
		phase = sessionRuntimeLeaseBlocked
	}
	a.setSessionRuntimePhaseLocked(tab, phase, err)

	rt := a.runtimeForTabLocked(tab)
	suppress := !leaseHeld && policy == suppressStartupRestore
	if rt != nil {
		rt.SuppressStartupRestore = suppress
	}
	if !suppress {
		return leaseHeld, nil
	}
	dir, entries, activeID, version := a.saveTabsCollectLocked()
	return leaseHeld, &tabsSaveRequest{dir: dir, entries: entries, activeID: activeID, version: version}
}

func (a *App) writeTabsSaveRequest(req *tabsSaveRequest) {
	if req != nil {
		a.saveTabsWrite(req.dir, req.entries, req.activeID, req.version)
	}
}

func (a *App) suppressTabStartupRestoreLocked(tab *WorkspaceTab) bool {
	rt := a.runtimeForTabLocked(tab)
	return rt != nil && rt.Phase == sessionRuntimeFailed && rt.SuppressStartupRestore
}

func (a *App) balanceRequestTarget(tabID string) (*WorkspaceTab, control.SessionAPI, uint64) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	var ctrl control.SessionAPI
	if tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if tab == nil || ctrl == nil {
		return nil, nil, 0
	}
	return tab, ctrl, tab.RuntimeDisplayGeneration()
}

func (a *App) applyBalanceDisplayHint(tabID string, target *WorkspaceTab, ctrl control.SessionAPI, requested, primary string, generation uint64) {
	if requested != "" || primary == "" || a.balanceDisplayCurrency() != "" {
		return
	}
	// A response from an old tab, model, session, or display preference may
	// never rebind the current session.
	a.mu.RLock()
	current := a.tabByIDLocked(tabID)
	currentController := current != nil && current.Ctrl == ctrl
	a.mu.RUnlock()
	if current == target && currentController {
		target.SelectRuntimeDisplayCurrencyAtGeneration(primary, generation)
	}
}

// startTabsSaveFlusher switches the queue to deferred writes and starts the
// single flusher goroutine. Idempotent; called once from App.startup on the
// process that owns local tabs (the remote web-window child returns earlier
// and never starts one).
func (a *App) startTabsSaveFlusher() {
	q := &a.tabsSaveQueue
	q.mu.Lock()
	if q.running {
		q.mu.Unlock()
		return
	}
	q.kick = make(chan struct{}, 1)
	q.running = true
	q.mu.Unlock()
	go q.flusherLoop(a)
}

// flushQueuedTabsSave waits up to timeout for everything enqueued so far to
// reach disk. Best-effort and bounded (the shutdownBody stats.Flush
// precedent) — the shutdown watchdog bounds the whole teardown either way.
// Returns false if the queue did not drain in time.
func (a *App) flushQueuedTabsSave(timeout time.Duration) bool {
	q := &a.tabsSaveQueue
	q.mu.Lock()
	if !q.running || (!q.hasSnap && !q.inFlight) {
		q.mu.Unlock()
		return true
	}
	if q.drained == nil {
		q.drained = make(chan struct{})
	}
	wait := q.drained
	q.mu.Unlock()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-wait:
		return true
	case <-timer.C:
		return false
	}
}

func (a *App) ListThemePacks() ([]ThemePackView, error) {
	return theme.ListThemePacks(a.SetDesktopAppearance)
}

// GetActiveThemePack returns the currently enabled pack (nil pack when none).
func (a *App) GetActiveThemePack() (ThemeActiveView, error) {
	return theme.GetActiveThemePack(a.SetDesktopAppearance)
}

// GetThemeExperience returns the unified appearance state for overview + gallery.
func (a *App) GetThemeExperience() (ThemeExperienceView, error) {
	return theme.GetThemeExperience(a.SetDesktopAppearance)
}

// ActivateThemePack enables an official, user or plugin theme. Empty id clears
// the pack (same as DisableThemePack). Base style ids are rejected — use
// ActivateBaseStyle. Plugin theme ids (plugin:<plugin>:<theme>) persist in
// full so a later plugin reinstall can restore the theme.
func (a *App) ActivateThemePack(id string) error {
	return theme.ActivateThemePack(a.SetDesktopAppearance, id)
}

// ActivateBaseStyle writes the base color direction and clears any active pack.
// Theme mode (auto/light/dark), fonts and zoom are preserved.
func (a *App) ActivateBaseStyle(style string) error {
	return theme.ActivateBaseStyle(a.SetDesktopAppearance, style)
}

// DisableThemePack clears the active pack and restores the configured base style.
// Theme mode, fonts and zoom are preserved.
func (a *App) DisableThemePack() error {
	return theme.DisableThemePack(a.SetDesktopAppearance)
}

// RestoreGraphiteAppearance disables any pack and sets base style to Graphite.
// Theme mode, fonts and zoom are preserved.
func (a *App) RestoreGraphiteAppearance() error {
	return theme.RestoreGraphiteAppearance(a.SetDesktopAppearance)
}

// ResetThemePack is a compatibility wrapper for older frontends.
// Prefer DisableThemePack or RestoreGraphiteAppearance.
func (a *App) ResetThemePack() error {
	return a.DisableThemePack()
}

// SaveThemePack creates or updates a user theme from the editor payload.
func (a *App) SaveThemePack(input ThemeSaveInput) (ThemePackView, error) {
	return theme.SaveThemePack(a.SetDesktopAppearance, input)
}

// DeleteThemePack removes a user theme. Active theme falls back to none (Graphite path).
func (a *App) DeleteThemePack(id string) error {
	return theme.DeleteThemePack(id)
}

// CopyThemePack duplicates a base, official or user theme into a new user theme id.
func (a *App) CopyThemePack(sourceID, newID, newName string) (ThemePackView, error) {
	return theme.CopyThemePack(sourceID, newID, newName)
}

// ImportThemePack opens a file dialog (or uses sourcePath in tests) and imports a ZIP.
// When replace is false and the id exists, the extract is kept as a pending import
// (NeedsReplace=true) so a subsequent ImportThemePack("", true) publishes without
// re-opening the file dialog. Host paths never leave the Go side.
func (a *App) ImportThemePack(sourcePath string, replace bool) (ThemeImportResult, error) {
	return theme.ImportThemePack(a.ctx, a.SetDesktopAppearance, sourcePath, replace)
}

// ExportThemePack writes the theme to a user-selected destination.
func (a *App) ExportThemePack(id, destPath string) (string, error) {
	return theme.ExportThemePack(a.ctx, id, destPath)
}

// PickThemeBackground opens a native file dialog for a local background image.
// Returns a data URL for the editor preview — never exposes the absolute path.
func (a *App) PickThemeBackground() (string, error) {
	return theme.PickThemeBackground(a.ctx)
}

func (a *App) trayLocale() string {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return ""
	}
	return cfg.DesktopLanguage()
}

func (a *App) showFromTray() {
	a.showMainWindowFrom("tray")
}

func (a *App) quitFromTray() {
	a.quitApp()
}

// MinimiseMainWindow backs the Windows frameless titlebar controls.
func (a *App) MinimiseMainWindow() {
	if a.ctx == nil {
		return
	}
	wailsruntime.WindowMinimise(a.ctx)
}

// ToggleMaximiseMainWindow backs the Windows frameless titlebar controls.
func (a *App) ToggleMaximiseMainWindow() {
	if a.ctx == nil {
		return
	}
	wailsruntime.WindowToggleMaximise(a.ctx)
}

// IsMainWindowMaximised reports the native maximise state for the Windows
// frameless titlebar controls.
func (a *App) IsMainWindowMaximised() bool {
	if a.ctx == nil {
		return false
	}
	return wailsruntime.WindowIsMaximised(a.ctx)
}

// CloseMainWindow preserves Reasonix's configured close behavior for the
// Windows frameless titlebar close button.
func (a *App) CloseMainWindow() {
	if a.ctx == nil {
		return
	}
	if a.beforeClose(a.ctx) {
		return
	}
	a.ForceQuit.Store(true)
	wailsruntime.Quit(a.ctx)
}

func (a *App) observeIncompleteWindowRestore() {
	if !windowRestoreDiagnosticsSupported() {
		return
	}
	windowRestoreMu.Lock()
	state, err := readWindowRestoreState()
	if err != nil {
		windowRestoreMu.Unlock()
		return
	}
	if state.PID > 0 && windowRestoreOwnerAlive(state.PID) {
		windowRestoreMu.Unlock()
		return
	}
	_ = os.Remove(windowRestoreStatePath())
	windowRestoreMu.Unlock()
	if state.TimeoutReported {
		return
	}
	_ = writePendingReport(windowRestoreFailureReport("incomplete", state.Source, state.StartedAt), true)
	a.recordDiagnosticMetric("desktop_restore", "incomplete")
}

func (a *App) showMainWindowFrom(source string) {
	if a.ctx == nil {
		return
	}
	if !windowRestoreDiagnosticsSupported() {
		if a.desktopShell.coordinator != nil {
			a.desktopShell.coordinator.Present(source)
		} else {
			applyDesktopPresentPlan(a.ctx, desktopPresentPlanFor("", a.BackgroundMaximised.Swap(false)))
		}
		a.kickDeferredRebuildRetry()
		return
	}

	windowRestoreMu.Lock()
	attemptID := windowRestoreSequence.Add(1)
	state := windowRestoreState{
		SchemaVersion: windowRestoreStateVersion,
		PID:           os.Getpid(),
		AttemptID:     attemptID,
		Source:        appstats.MetricBucket(source),
		StartedAt:     time.Now().UTC().Format(time.RFC3339Nano),
	}
	_ = writeWindowRestoreState(state)
	windowRestoreMu.Unlock()

	if a.desktopShell.coordinator != nil {
		a.desktopShell.coordinator.Present(source)
	} else {
		applyDesktopPresentPlan(a.ctx, desktopPresentPlanFor("", a.BackgroundMaximised.Swap(false)))
	}
	procutil.GoSafe("windowRestoreMonitor", func() {
		restored := waitForWindowRestoreConfirmation()
		a.completeWindowRestoreAttempt(attemptID, state, restored)
	}, a.panicSink)
	a.kickDeferredRebuildRetry()
}

func (a *App) completeWindowRestoreAttempt(attemptID uint64, state windowRestoreState, restored bool) {
	metric := "success"
	windowRestoreMu.Lock()
	if windowRestoreSequence.Load() != attemptID {
		windowRestoreMu.Unlock()
		return
	}
	if restored {
		_ = os.Remove(windowRestoreStatePath())
	} else {
		metric = "timeout"
		if writePendingReport(windowRestoreFailureReport("timeout", state.Source, state.StartedAt), true) {
			state.TimeoutReported = true
			_ = writeWindowRestoreState(state)
		}
	}
	windowRestoreMu.Unlock()
	a.recordDiagnosticMetric("desktop_restore", metric)
	if !restored {
		showWindowRestoreFailure(a)
	}
}

// SaveWindowState 是前端调用的绑定方法；几何只在落盘校验后持久化。
func (a *App) SaveWindowState(state DesktopWindowState) error {
	return window.SaveWindowState(state)
}

func (a *App) WorkspaceChanges(tabID string) WorkspaceChangesView {
	out := WorkspaceChangesView{Files: []WorkspaceChangeView{}, GitAvailable: true}
	tabID = strings.TrimSpace(tabID)

	workspaceRoot, ctrl, ok := a.workspaceChangesTarget(tabID)
	if !ok {
		out.GitAvailable = false
		out.GitErr = fmt.Sprintf("tab %q not found", tabID)
		return out
	}

	base, err := workspaceBaseFromRoot(workspaceRoot)
	if err != nil {
		out.GitAvailable = false
		out.GitErr = err.Error()
		return out
	}

	out.GitBranch = workspaceGitBranch(base)

	changes := map[string]*workspaceChangeAccumulator{}
	add := func(path string) *workspaceChangeAccumulator {
		path = normalizeWorkspaceRelPath(base, path)
		if path == "" {
			return nil
		}
		if changes[path] == nil {
			changes[path] = &workspaceChangeAccumulator{view: WorkspaceChangeView{Path: path}}
		}
		return changes[path]
	}

	if ctrl != nil {
		for _, meta := range ctrl.Checkpoints() {
			for _, path := range meta.Paths {
				acc := add(path)
				if acc == nil {
					continue
				}
				acc.hasSession = true
				if len(acc.view.Turns) == 0 || acc.view.Turns[len(acc.view.Turns)-1] != meta.Turn {
					acc.view.Turns = append(acc.view.Turns, meta.Turn)
				}
				if meta.Time.UnixMilli() >= acc.view.LatestTime {
					acc.view.LatestPrompt = meta.Prompt
					acc.view.LatestTime = meta.Time.UnixMilli()
				}
			}
		}
	}

	gitEntries, gitErr := workspaceGitStatus(base)
	if gitErr != nil {
		out.GitAvailable = false
		out.GitErr = gitErr.Error()
	}
	for _, entry := range gitEntries {
		acc := add(entry.Path)
		if acc == nil {
			continue
		}
		acc.hasGit = true
		acc.view.GitStatus = entry.Status
		acc.view.OldPath = normalizeWorkspaceRelPath(base, entry.OldPath)
	}

	out.Files = make([]WorkspaceChangeView, 0, len(changes))
	for _, acc := range changes {
		if acc.hasSession {
			acc.view.Sources = append(acc.view.Sources, "session")
			// Session-owned files with a recorded preimage can one-click revert
			// to the first Reasonix touch (not Git HEAD).
			if ctrl != nil {
				if state, ok := ctrl.CheckpointFileState(acc.view.Path); ok && state.Owned {
					acc.view.CanSessionRevert = true
				}
			}
		}
		if acc.hasGit {
			acc.view.Sources = append(acc.view.Sources, "git")
		}
		out.Files = append(out.Files, acc.view)
	}
	sort.Slice(out.Files, func(i, j int) bool {
		a, b := out.Files[i], out.Files[j]
		if len(a.Sources) != len(b.Sources) {
			return len(a.Sources) > len(b.Sources)
		}
		return strings.ToLower(a.Path) < strings.ToLower(b.Path)
	})
	return out
}

func (a *App) workspaceChangesTarget(tabID string) (string, control.SessionAPI, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var tab *WorkspaceTab
	if tabID == "" {
		tab = a.activeTabLocked()
	} else {
		tab = a.tabs[tabID]
	}
	if tab == nil {
		return "", nil, tabID == ""
	}
	return tab.WorkspaceRoot, tab.Ctrl, true
}

func (a *App) workspaceBaseForTab(tabID string) (string, error) {
	tabID = strings.TrimSpace(tabID)
	workspaceRoot, _, ok := a.workspaceChangesTarget(tabID)
	if !ok {
		return "", fmt.Errorf("tab %q not found", tabID)
	}
	return workspaceBaseFromRoot(workspaceRoot)
}

// GitBranches returns all local git branches for the active workspace's repo.
func (a *App) GitBranches() ([]string, error) {
	base, err := a.activeWorkspaceBase()
	if err != nil {
		return nil, err
	}
	cmd := workspaceGit("-C", base, "branch", "--format=%(refname:short)")
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	branches := append([]string{}, strings.FieldsFunc(strings.TrimSpace(string(raw)), func(r rune) bool { return r == '\n' })...)
	return branches, nil
}

// GitCheckout switches the active workspace's git branch and returns the
// current branch name, or an error when git is unavailable.
func (a *App) GitCheckout(branch string) error {
	base, err := a.activeWorkspaceBase()
	if err != nil {
		return err
	}
	cmd := workspaceGit("-C", base, "checkout", branch)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if len(out) > 0 {
			return fmt.Errorf("git checkout: %s", strings.TrimSpace(string(out)))
		}
		return err
	}
	return nil
}

func (a *App) WorkspaceGitHistory(tabID string, path string) ([]GitCommitView, error) {
	base, err := a.workspaceBaseForTab(tabID)
	if err != nil {
		return nil, err
	}

	args := []string{"-C", base, "log", "--pretty=format:%H%x00%an%x00%ad%x00%s", "-z", "-n", "100"}
	if path != "" {
		args = append(args, "--", path)
	}

	cmd := workspaceGit(args...)
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	parts := bytes.Split(raw, []byte{0})
	out := []GitCommitView{}
	// 4 parts per commit: hash, author, date, message
	for i := 0; i+3 < len(parts); i += 4 {
		out = append(out, GitCommitView{
			Hash:    string(parts[i]),
			Author:  string(parts[i+1]),
			Date:    string(parts[i+2]),
			Message: string(parts[i+3]),
		})
	}
	return out, nil
}

func (a *App) WorkspaceGitCommitDetail(tabID string, hash string, path string) (GitCommitDetailView, error) {
	base, err := a.workspaceBaseForTab(tabID)
	if err != nil {
		return GitCommitDetailView{}, err
	}

	if path != "" {
		// Single file diff
		cmd := workspaceGit("-C", base, "show", "--relative", "--pretty=format:", "--patch", hash, "--", path)
		raw, err := cmd.Output()
		if err != nil {
			return GitCommitDetailView{}, err
		}
		diffStr := strings.TrimSpace(string(raw))
		return GitCommitDetailView{Diff: &diffStr}, nil
	}

	// Project level: list of files changed
	cmd := workspaceGit("-C", base, "diff-tree", "--relative", "--no-commit-id", "--name-only", "-r", hash)
	raw, err := cmd.Output()
	if err != nil {
		return GitCommitDetailView{}, err
	}

	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	var files []string
	for _, line := range lines {
		if line != "" {
			files = append(files, line)
		}
	}
	return GitCommitDetailView{Files: files}, nil
}

// workspaceEntryAbsoluteForTab resolves a panel path to an absolute path and
// its workspace base, rejecting external folder-reference tokens and any
// escape from the workspace root.
func (a *App) workspaceEntryAbsoluteForTab(tabID, rel string) (path, base string, err error) {
	cleanRel, err := normalizeWorkspaceEntryRel(rel)
	if err != nil {
		return "", "", fmt.Errorf("invalid workspace path %q", rel)
	}
	root, ctrl, ok := a.workspaceTargetForTab(tabID)
	if !ok {
		return "", "", fmt.Errorf("workspace tab is not available")
	}
	if browser := externalFolderRefBrowserFromController(ctrl); browser != nil {
		if _, _, isExternal := browser.ExternalFolderRefLocalPath(cleanRel); isExternal {
			return "", "", fmt.Errorf("%q is a session folder reference, not a workspace file", cleanRel)
		}
	}
	base, err = workspaceBaseFromRoot(root)
	if err != nil {
		return "", "", err
	}
	path, inWorkspace, err := workspacePathForBase(base, cleanRel)
	if err != nil {
		return "", "", err
	}
	if !inWorkspace {
		return "", "", os.ErrPermission
	}
	return path, base, nil
}

// RenameWorkspaceEntry renames one workspace entry in place (same directory).
// It returns the new workspace-relative slash path.
func (a *App) RenameWorkspaceEntry(rel, newName string) (string, error) {
	return a.RenameWorkspaceEntryForTab("", rel, newName)
}

func (a *App) RenameWorkspaceEntryForTab(tabID, rel, newName string) (string, error) {
	if a == nil {
		return "", fmt.Errorf("no active app")
	}
	newName = strings.TrimSpace(newName)
	if newName == "" || newName == "." || newName == ".." {
		return "", fmt.Errorf("a file name is required")
	}
	if strings.ContainsAny(newName, `/\`) || strings.ContainsRune(newName, 0) {
		return "", fmt.Errorf("the new name must not contain path separators")
	}
	oldPath, base, err := a.workspaceEntryAbsoluteForTab(tabID, rel)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(oldPath); err != nil {
		return "", err
	}
	newPath := filepath.Join(filepath.Dir(oldPath), newName)
	// Case-only renames (README.md → readme.md) are not a collision on
	// case-insensitive filesystems; on case-sensitive systems the duplicate
	// check below stays strict.
	sameFile := newPath == oldPath
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		sameFile = sameFile || strings.EqualFold(newPath, oldPath)
	}
	if !sameFile {
		if _, err := os.Lstat(newPath); err == nil {
			return "", fmt.Errorf("%q already exists in this folder", newName)
		} else if !os.IsNotExist(err) {
			return "", err
		}
	}
	if err := os.Rename(oldPath, newPath); err != nil {
		return "", err
	}
	newRel, err := filepath.Rel(base, newPath)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(newRel), nil
}

// TrashWorkspaceEntries moves workspace entries to the OS trash (recycle-bin
// semantics, restorable). Batch: every entry is attempted, failures aggregate.
func (a *App) TrashWorkspaceEntries(rels []string) WorkspaceFileOpsResult {
	return a.TrashWorkspaceEntriesForTab("", rels)
}

func (a *App) TrashWorkspaceEntriesForTab(tabID string, rels []string) WorkspaceFileOpsResult {
	res := newWorkspaceFileOpsResult()
	if a == nil {
		return res.fail(strings.Join(rels, ","), fmt.Errorf("no active app"))
	}
	type trashedEntry struct{ rel, path string }
	entries := make([]trashedEntry, 0, len(rels))
	for _, rel := range rels {
		path, _, err := a.workspaceEntryAbsoluteForTab(tabID, rel)
		if err != nil {
			res = res.fail(rel, err)
			continue
		}
		if _, err := os.Lstat(path); err != nil {
			res = res.fail(rel, err)
			continue
		}
		entries = append(entries, trashedEntry{rel, path})
	}
	if len(entries) == 0 {
		return res
	}
	paths := make([]string, 0, len(entries))
	for _, e := range entries {
		paths = append(paths, e.path)
	}
	if err := trashWorkspacePaths(paths); err != nil {
		// The platform call is batch-wide; report the failure against every
		// entry it covered so the panel can surface all of them.
		for _, e := range entries {
			res = res.fail(e.rel, err)
		}
		return res
	}
	for _, e := range entries {
		res.Succeeded = append(res.Succeeded, e.rel)
	}
	return res
}

// DeleteWorkspaceEntriesPermanent permanently removes workspace entries
// (os.RemoveAll, recursive for directories). The frontend must run the
// double-confirm dialog with the non-restorable warning before calling.
func (a *App) DeleteWorkspaceEntriesPermanent(rels []string) WorkspaceFileOpsResult {
	return a.DeleteWorkspaceEntriesPermanentForTab("", rels)
}

func (a *App) DeleteWorkspaceEntriesPermanentForTab(tabID string, rels []string) WorkspaceFileOpsResult {
	res := newWorkspaceFileOpsResult()
	if a == nil {
		return res.fail(strings.Join(rels, ","), fmt.Errorf("no active app"))
	}
	for _, rel := range rels {
		path, _, err := a.workspaceEntryAbsoluteForTab(tabID, rel)
		if err != nil {
			res = res.fail(rel, err)
			continue
		}
		if _, err := os.Lstat(path); err != nil {
			res = res.fail(rel, err)
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			res = res.fail(rel, err)
			continue
		}
		res.Succeeded = append(res.Succeeded, rel)
	}
	return res
}

func (a *App) activeWorkspaceBase() (string, error) {
	return workspaceBaseFromRoot(a.activeWorkspaceRoot())
}

func (a *App) workspaceTargetForTab(tabID string) (string, control.SessionAPI, bool) {
	tabID = strings.TrimSpace(tabID)
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabByIDLocked(tabID)
	if tab == nil {
		if tabID == "" {
			return ".", nil, true
		}
		return "", nil, false
	}
	return tab.WorkspaceRoot, tab.Ctrl, true
}

func (a *App) remoteWorkspaceTargetForTab(tabID string) (string, string, bool) {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" || a.registry == nil {
		return "", "", false
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || strings.TrimSpace(tab.Ref.HostID) == "" || strings.TrimSpace(tab.Ref.Workspace) == "" {
		return "", "", false
	}
	return tab.Ref.HostID, tab.Ref.Workspace, true
}

// ListDir lists one directory level (directories first, then files, each
// alphabetical) for the "@" file-reference menu. rel resolves against the active
// tab workspace. The menu navigates one level at a time, never recursively —
// bounded for huge trees.
func (a *App) ListDir(rel string) []DirEntry {
	return a.ListDirForTab("", rel)
}

// ListDirForTab is the tab-scoped variant used by multi-tab frontend surfaces.
func (a *App) ListDirForTab(tabID, rel string) []DirEntry {
	root, ctrl, ok := a.workspaceTargetForTab(tabID)
	if !ok {
		if hostID, workspace, rok := a.remoteWorkspaceTargetForTab(tabID); rok {
			rt, err := a.remoteRT()
			if err != nil {
				return []DirEntry{}
			}
			wfs, ok := rt.(desktopremote.WorkspaceFS)
			if !ok {
				return []DirEntry{}
			}
			entries, err := wfs.ListWorkspaceDir(a.bootContext(), hostID, workspace, rel)
			if err != nil {
				return []DirEntry{}
			}
			out := make([]DirEntry, 0, len(entries))
			for _, e := range entries {
				out = append(out, DirEntry{Name: e.Name, IsDir: e.IsDir, Symlink: e.Symlink})
			}
			return out
		}
		return []DirEntry{}
	}
	if browser := externalFolderRefBrowserFromController(ctrl); browser != nil {
		if entries, handled := browser.ListExternalFolderRefDir(rel); handled {
			return externalFolderDirEntries(entries)
		}
	}
	// tl2214 R2: a hand-typed absolute path outside the workspace (@D:\ , a
	// pasted cross-project dir) lists its own directory level instead of
	// falling through workspacePathForBase's permission reject to an empty
	// list. Workspace-relative and in-root tokens keep the existing branch.
	// The @ref log lines restore observability: the 0820 board pass found the
	// frontend never reached this branch, and desktop.log had zero "ref"
	// hits to prove which side was broken. A failed listing logs the cause
	// (unreadable/nonexistent) so an empty menu can be explained from the log.
	if abs := externalDirListPath(rel); abs != "" {
		entries, ok := listExternalDirEntries(abs)
		if ok {
			slog.Info("desktop: @ref external dir listed", "tab", tabID, "path", abs, "count", len(entries))
			return entries
		}
		slog.Warn("desktop: @ref external dir list failed", "tab", tabID, "path", abs)
	}
	base, err := workspaceBaseFromRoot(root)
	if err != nil {
		return []DirEntry{}
	}
	dir := base
	if rel != "" {
		path, ok, err := workspacePathForBase(base, rel)
		if err != nil || !ok {
			return []DirEntry{}
		}
		dir = path
	}
	es, err := os.ReadDir(dir)
	if err != nil {
		return []DirEntry{}
	}
	dirs, files := []DirEntry{}, []DirEntry{}
	for _, e := range es {
		name := e.Name()
		if skipWorkspaceEntry(rel, name, e.IsDir()) {
			continue
		}
		if e.IsDir() {
			dirs = append(dirs, DirEntry{Name: name, IsDir: true})
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, DirEntry{Name: name, IsDir: false})
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name) })
	return append(dirs, files...)
}

// SearchFileRefs finds workspace files by basename for bare "@token" completion.
func (a *App) SearchFileRefs(query string) []DirEntry {
	return a.SearchFileRefsForTab("", query)
}

// SearchFileRefsForTab is the tab-scoped variant used by multi-tab frontend surfaces.
func (a *App) SearchFileRefsForTab(tabID, query string) []DirEntry {
	root, ctrl, ok := a.workspaceTargetForTab(tabID)
	if !ok {
		return []DirEntry{}
	}
	base, err := workspaceBaseFromRoot(root)
	if err != nil {
		return []DirEntry{}
	}
	results := fileref.Search(base, query, fileRefSearchLimit)
	out := make([]DirEntry, 0, len(results))
	for _, r := range results {
		out = append(out, DirEntry{Name: r.Path, IsDir: r.IsDir})
	}
	if browser := externalFolderRefBrowserFromController(ctrl); browser != nil {
		out = append(out, externalFolderDirEntries(browser.SearchExternalFolderRefs(query, fileRefSearchLimit))...)
	}
	return out
}

func (a *App) workspaceOrExternalPathForTab(tabID, rel string) (string, bool, error) {
	root, ctrl, ok := a.workspaceTargetForTab(tabID)
	if !ok {
		return "", false, os.ErrNotExist
	}
	if browser := externalFolderRefBrowserFromController(ctrl); browser != nil {
		if path, _, ok := browser.ExternalFolderRefLocalPath(rel); ok {
			return path, true, nil
		}
	}
	base, err := workspaceBaseFromRoot(root)
	if err != nil {
		return "", false, err
	}
	return workspacePathForBase(base, rel)
}

// ReadFile returns a small text preview for a file under the current workspace
// or a session-authorized external folder ref.
func (a *App) ReadFile(rel string) FilePreview {
	return a.ReadFileForTab("", rel)
}

// ReadFileForTab returns a preview resolved against the requested tab.
func (a *App) ReadFileForTab(tabID, rel string) FilePreview {
	out := FilePreview{Path: rel}
	path, ok, err := a.workspaceOrExternalPathForTab(tabID, rel)
	if err != nil || !ok {
		if hostID, workspace, rok := a.remoteWorkspaceTargetForTab(tabID); rok {
			return a.readRemoteWorkspaceFileForTab(hostID, workspace, rel)
		}
		out.Err = "invalid path"
		return out
	}
	info, err := os.Stat(path)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	if info.IsDir() {
		out.Err = "path is a directory"
		return out
	}
	if !info.Mode().IsRegular() {
		out.Err = "path is not a regular file"
		return out
	}
	out.Size = info.Size()
	if kind, mime := previewMediaKind(path); kind != "" {
		token := a.ensureMediaTokenStore().create(path, info.Name(), mime, kind, info.Size(), info.ModTime())
		out.Kind = kind
		out.Mime = mime
		out.URL = "/__reasonix_workspace_media/" + token + "/" + url.PathEscape(info.Name())
		return out
	}
	f, err := os.Open(path)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	defer f.Close()

	buf := make([]byte, filePreviewLimit+1)
	n, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		out.Err = err.Error()
		return out
	}
	data := buf[:n]
	if len(data) > filePreviewLimit {
		data = data[:filePreviewLimit]
		out.Truncated = true
	}

	// Check for BOM first (just the first 2-3 bytes — always complete
	// even at a truncation boundary). BOM-prefixed files skip the NUL
	// check since UTF-16 normally contains 0x00 for ASCII characters.
	bomKind := fileenc.DetectQuick(data)
	if bomKind != fileenc.UTF8 {
		enc, _ := fileenc.Detect(data)
		if enc == fileenc.LossyUTF8 {
			out.Binary = true
			return out
		}
		decoded := fileenc.Decode(data, enc)
		out.Body = string(decoded)
		return out
	}

	// No BOM — NUL in raw bytes is a binary signal.
	if bytes.Contains(data, []byte{0}) {
		out.Binary = true
		return out
	}

	// Trim any partial multi-byte rune at the truncation boundary BEFORE
	// encoding detection. Without this, a large UTF-8 file truncated
	// mid-character would fail utf8.Valid and be misdetected as GB18030
	// or LossyUTF8, producing mojibake or a false binary classification.
	if out.Truncated {
		data = trimUTF8PartialSuffix(data)
	}
	enc, _ := fileenc.Detect(data)
	if enc == fileenc.LossyUTF8 {
		out.Binary = true
		return out
	}
	out.Body = string(fileenc.Decode(data, enc))
	return out
}

func (a *App) readRemoteWorkspaceFileForTab(hostID, workspace, rel string) FilePreview {
	out := FilePreview{Path: rel}
	rt, err := a.remoteRT()
	if err != nil {
		out.Err = err.Error()
		return out
	}
	wfs, ok := rt.(desktopremote.WorkspaceFS)
	if !ok {
		out.Err = "remote workspace filesystem unavailable"
		return out
	}
	res := wfs.ReadWorkspaceFile(
		a.bootContext(),
		hostID,
		workspace,
		rel,
		filePreviewLimit,
		desktopremote.DefaultRemoteMediaMaxBytes,
		previewMediaKind,
	)
	out.Size = res.Size
	out.Truncated = res.Truncated
	out.Binary = res.Binary
	out.Kind = res.Kind
	out.Mime = res.Mime
	out.Body = res.Body
	out.Err = res.Err
	if res.MediaTooLarge {
		out.Binary = true
		out.Err = "media file exceeds 10 MiB preview limit"
		return out
	}
	if len(res.MediaBytes) > 0 && res.Kind != "" {
		token := a.ensureMediaTokenStore().createMemory(res.MediaBytes, res.Filename, res.Mime, res.Kind, res.ModTime)
		out.URL = "/__reasonix_workspace_media/" + token + "/" + url.PathEscape(res.Filename)
	}
	return out
}

// SaveRemoteWorkspaceFileForTab opens a native Save dialog and streams a remote
// workspace file directly to the chosen local path via SFTP Download.
func (a *App) SaveRemoteWorkspaceFileForTab(tabID, rel string) (string, error) {
	hostID, workspace, ok := a.remoteWorkspaceTargetForTab(tabID)
	if !ok {
		return "", os.ErrInvalid
	}
	rt, err := a.remoteRT()
	if err != nil {
		return "", err
	}
	wfs, ok := rt.(desktopremote.WorkspaceFS)
	if !ok {
		return "", errors.New("remote workspace filesystem unavailable")
	}
	defaultName := filepath.Base(strings.ReplaceAll(rel, "\\", "/"))
	if defaultName == "" || defaultName == "." || defaultName == "/" {
		defaultName = "download"
	}
	savePath, err := wailsruntime.SaveFileDialog(a.bootContext(), wailsruntime.SaveDialogOptions{
		Title:           "Save Remote File",
		DefaultFilename: defaultName,
	})
	if err != nil || strings.TrimSpace(savePath) == "" {
		return "", err
	}
	if err := wfs.DownloadWorkspaceFile(a.bootContext(), hostID, workspace, rel, savePath); err != nil {
		return "", err
	}
	return savePath, nil
}

// OpenWorkspacePath opens a workspace or authorized external-ref file/folder in
// the OS default app.
func (a *App) OpenWorkspacePath(rel string) error {
	return a.OpenWorkspacePathForTab("", rel)
}

// OpenWorkspacePathForTab opens a path resolved against the requested tab.
func (a *App) OpenWorkspacePathForTab(tabID, rel string) error {
	path, ok, err := a.workspaceOrExternalPathForTab(tabID, rel)
	if err != nil || !ok {
		return os.ErrInvalid
	}
	return open.OpenWorkspacePath(path)
}

// RevealWorkspacePath shows a workspace or authorized external-ref file in the
// native file manager.
func (a *App) RevealWorkspacePath(rel string) error {
	return a.RevealWorkspacePathForTab("", rel)
}

// RevealWorkspacePathForTab reveals a path resolved against the requested tab.
func (a *App) RevealWorkspacePathForTab(tabID, rel string) error {
	path, ok, err := a.workspaceOrExternalPathForTab(tabID, rel)
	if err != nil || !ok {
		return os.ErrInvalid
	}
	return revealPath(path)
}

// RevealPath shows an arbitrary absolute path in the native file manager.
func (a *App) RevealPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return os.ErrInvalid
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return revealPath(path)
}

func (a *App) withActiveWorkspace(fn func() (string, error)) (string, error) {
	var result string
	err := a.withActiveWorkspaceDo(func() error {
		var err error
		result, err = fn()
		return err
	})
	return result, err
}

func (a *App) withActiveWorkspaceDo(fn func() error) error {
	root := a.activeWorkspaceRoot()
	if root != "" && root != "." {
		prev, err := os.Getwd()
		if err != nil {
			return err
		}
		if err := os.Chdir(root); err != nil {
			return err
		}
		defer func() { _ = os.Chdir(prev) }()
	}
	return fn()
}

// SavePastedImage stores a browser clipboard image data URL under the active
// tab's workspace .reasonix/attachments and returns the relative @-reference path.
func (a *App) SavePastedImage(dataURL string) (string, error) {
	return a.withActiveWorkspace(func() (string, error) {
		return control.SaveImageDataURLIn(a.activeWorkspaceRoot(), dataURL)
	})
}

// SaveClipboardImage reads the native OS clipboard image under the active tab's
// workspace .reasonix/attachments and returns the relative @-reference path.
func (a *App) SaveClipboardImage() (string, error) {
	return a.withActiveWorkspace(control.SaveClipboardImage)
}

// SavePastedFile stores a dropped non-image file (the browser exposes its bytes
// as a data URL but not a real path) under the active tab's workspace
// .reasonix/attachments and returns the relative @-reference path.
func (a *App) SavePastedFile(name, dataURL string) (string, error) {
	return a.withActiveWorkspace(func() (string, error) {
		return control.SaveAttachmentDataURL(name, dataURL)
	})
}

// SavePastedAudio stores a pasted/dropped audio file (task 1008) under the
// active tab's workspace .reasonix/attachments and returns the relative
// @-reference path. The five accepted formats are validated here so a stray
// binary never lands under an audio name; the 50 MB ceiling mirrors the
// provider's inline audio limit (the generic 25 MB file cap does not apply).
func (a *App) SavePastedAudio(name, dataURL string) (string, error) {
	return a.withActiveWorkspace(func() (string, error) {
		return control.SaveAudioAttachmentDataURL(name, dataURL)
	})
}

// SavePastedVideo stores a pasted/dropped video file (tl1767) under the
// active tab's workspace .reasonix/attachments and returns the relative
// @-reference path. The accepted formats are validated here so a stray
// binary never lands under a video name; the 50 MB ceiling mirrors the
// provider's inline video limit (the generic 25 MB file cap does not apply).
func (a *App) SavePastedVideo(name, dataURL string) (string, error) {
	return a.withActiveWorkspace(func() (string, error) {
		return control.SaveVideoAttachmentDataURL(name, dataURL)
	})
}

// tl2193: attachment stores/reads anchor at the OWNING tab's workspace root —
// the conversation the user pasted into — never at the mutable backend
// active tab. On 20261212 the startup-activation race (frontend
// activeTabFromBackend restored its remembered tab while the backend's
// settleRestoredTabSkeleton published desktop-tabs.json ActiveTab) left the
// frontend view and the backend active tab diverged for ~15 minutes; every
// active-tab-anchored clipboard paste landed in the wrong project root
// (.reasonix/attachments under D:\1.workspace\Harry_Potter) while the user
// pasted in the Global workspace, and rx resolved the @-reference against the
// session's true root and rejected it. Single source of truth: the tab
// registry — the same root the rx read side resolves against. An unknown tab
// or a tab without a workspace root DECLINES with a visible error instead of
// guessing a root: no silent cross-project writes (失败模式④ no silent green).
func (a *App) attachmentWorkspaceRootForTab(tabID string) (string, error) {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return "", errors.New("attachment declined: no owning tab")
	}
	a.mu.RLock()
	tab := a.tabs[tabID]
	if tab == nil {
		for _, detached := range a.detachedSessions {
			if detached != nil && detached.ID == tabID {
				tab = detached
				break
			}
		}
	}
	var root string
	if tab != nil {
		root = strings.TrimSpace(tab.WorkspaceRoot)
	}
	a.mu.RUnlock()
	if root == "" {
		return "", fmt.Errorf("attachment declined: tab %s has no workspace root", tabID)
	}
	return root, nil
}

// SavePastedImageForTab is the tab-scoped SavePastedImage (tl2193): the image
// lands under the OWNING tab's workspace .reasonix/attachments. No chdir —
// the base is explicit, so the save is immune to the process-cwd races the
// withActiveWorkspace dance is subject to.
func (a *App) SavePastedImageForTab(tabID, dataURL string) (string, error) {
	root, err := a.attachmentWorkspaceRootForTab(tabID)
	if err != nil {
		return "", err
	}
	return control.SaveImageDataURLIn(root, dataURL)
}

// SaveClipboardImageForTab is the tab-scoped SaveClipboardImage (tl2193):
// native clipboard image under the owning tab's workspace attachments.
func (a *App) SaveClipboardImageForTab(tabID string) (string, error) {
	root, err := a.attachmentWorkspaceRootForTab(tabID)
	if err != nil {
		return "", err
	}
	return control.SaveClipboardImageIn(root)
}

// SavePastedFileForTab is the tab-scoped SavePastedFile (tl2193).
func (a *App) SavePastedFileForTab(tabID, name, dataURL string) (string, error) {
	root, err := a.attachmentWorkspaceRootForTab(tabID)
	if err != nil {
		return "", err
	}
	return control.SaveAttachmentDataURLIn(root, name, dataURL)
}

// SavePastedAudioForTab is the tab-scoped SavePastedAudio (tl2193).
func (a *App) SavePastedAudioForTab(tabID, name, dataURL string) (string, error) {
	root, err := a.attachmentWorkspaceRootForTab(tabID)
	if err != nil {
		return "", err
	}
	return control.SaveAudioAttachmentDataURLIn(root, name, dataURL)
}

// SavePastedVideoForTab is the tab-scoped SavePastedVideo (tl2193).
func (a *App) SavePastedVideoForTab(tabID, name, dataURL string) (string, error) {
	root, err := a.attachmentWorkspaceRootForTab(tabID)
	if err != nil {
		return "", err
	}
	return control.SaveVideoAttachmentDataURLIn(root, name, dataURL)
}

// PickExportFile opens the native save dialog and returns the selected path. It
// returns "" when the user cancels.
func (a *App) PickExportFile(defaultFilename, mimeType string) (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	defaultFilename = safeExportFilename(defaultFilename)
	ext := strings.ToLower(filepath.Ext(defaultFilename))
	path, err := wailsruntime.SaveFileDialog(a.ctx, wailsruntime.SaveDialogOptions{
		Title:                "Export session",
		DefaultDirectory:     dialogDefaultDirectory(a.activeWorkspaceRoot()),
		DefaultFilename:      defaultFilename,
		CanCreateDirectories: true,
		Filters:              exportFileFilters(mimeType, ext),
	})
	if err != nil || path == "" {
		return "", err
	}
	if ext != "" && filepath.Ext(path) == "" {
		path += ext
	}
	return path, nil
}

// SaveExportFile writes an exported session payload to a path previously picked
// by PickExportFile. An empty path is treated as a cancelled export.
func (a *App) SaveExportFile(path, payload string, base64Encoded bool) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	var data []byte
	var err error
	if base64Encoded {
		data, err = base64.StdEncoding.DecodeString(payload)
		if err != nil {
			return fmt.Errorf("decode export payload: %w", err)
		}
	} else {
		data = []byte(payload)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return exportOperationError("save export file", path, err)
	}
	return nil
}

// SaveExportImageFiles writes one or more base64-encoded image parts. A single
// image keeps the native save dialog's normal overwrite semantics. Multi-part
// exports use numbered sibling paths and never overwrite an existing sibling;
// every payload is staged before any target is committed, and a failed commit
// removes only files created by this call.
func (a *App) SaveExportImageFiles(path string, payloads []string) error {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	if len(payloads) == 0 {
		return errors.New("no image payloads to export")
	}
	if len(payloads) == 1 {
		return a.SaveExportFile(path, payloads[0], true)
	}

	targets := make([]string, len(payloads))
	for i := range payloads {
		targets[i] = numberedExportPath(path, i, len(payloads))
	}

	return saveExclusiveExportPayloads(targets, len(payloads), func(index int) ([]byte, error) {
		decoded, err := base64.StdEncoding.DecodeString(payloads[index])
		if err != nil {
			return nil, fmt.Errorf("decode export image part %d: %w", index+1, err)
		}
		return decoded, nil
	})
}

// AttachmentDataURL returns a safe data URL for a stored image attachment.
func (a *App) AttachmentDataURL(path string) (string, error) {
	return a.withActiveWorkspace(func() (string, error) {
		return control.ImageDataURLIn(a.activeWorkspaceRoot(), path)
	})
}

// AttachmentDataURLForTab is the tab-scoped AttachmentDataURL (tl2193): the
// preview resolves against the OWNING tab's workspace root, so a divergence
// between the visible tab and the backend active tab can no longer read the
// wrong project's attachments. Fulfills the optional Task-234 reader slot the
// frontend already declares (MessageAttachments routes through it when
// present).
func (a *App) AttachmentDataURLForTab(tabID, path string) (string, error) {
	root, err := a.attachmentWorkspaceRootForTab(tabID)
	if err != nil {
		return "", err
	}
	return control.ImageDataURLIn(root, path)
}

// AttachDropped turns an absolute path from the native file-drop bridge into a
// composer context entry. Images are stored as attachments so the chip shows a
// thumbnail; in-workspace files are referenced relatively (no copy); directories
// outside the workspace are registered as current-session folder references;
// files outside the workspace are copied into .reasonix/attachments.
func (a *App) AttachDropped(path string) (DroppedItem, error) {
	var item DroppedItem
	err := a.withActiveWorkspaceDo(func() error {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if isImageExt(path) {
			// tl2277: an image the user explicitly dropped must not silently fall
			// through to the generic-attachment fallback when the image gate
			// rejects it (e.g. the 50 MB ceiling) — the fallback either surfaces
			// the misleading 25 MB copy error or, in-tree, demotes the image to a
			// workspace @ref with no honest message at all. Report the image
			// gate's own error verbatim.
			rel, err := control.SaveImageFileIn(a.activeWorkspaceRoot(), path)
			if err != nil {
				return err
			}
			preview, _ := control.ImageDataURLIn(a.activeWorkspaceRoot(), rel)
			item = DroppedItem{Kind: "attachment", Path: rel, PreviewURL: preview}
			return nil
		}
		// Task 1008: an out-of-tree audio file copies into the attachments with
		// the 50 MB audio ceiling; in-tree audio keeps the workspace @ref path
		// (the controller resolves it as audio input when the model allows).
		if isAudioExt(path) {
			if rel, err := control.SaveAudioAttachmentFileIn(a.activeWorkspaceRoot(), path); err == nil {
				item = DroppedItem{Kind: "attachment", Path: rel}
				return nil
			}
		}
		// tl1767: an out-of-tree video file takes the same attachment copy path
		// with the 50 MB video ceiling; in-tree video keeps the workspace @ref.
		if isVideoExt(path) {
			if rel, err := control.SaveVideoAttachmentFileIn(a.activeWorkspaceRoot(), path); err == nil {
				item = DroppedItem{Kind: "attachment", Path: rel}
				return nil
			}
		}
		if rel, ok := workspaceRelativeIn(path, a.activeWorkspaceRoot()); ok {
			item = DroppedItem{Kind: "workspace", Path: rel, IsDir: info.IsDir()}
			return nil
		}
		if info.IsDir() {
			tab, ctrl := a.tabAndCtrlByID("")
			if err := a.ensureTabControllerWorkspace(tab); err != nil {
				return err
			}
			if tab != nil {
				ctrl = a.controllerForTab(tab)
			}
			if ctrl == nil {
				return fmt.Errorf("workspace is not ready")
			}
			token, displayPath, err := ctrl.RegisterExternalFolderRef(path)
			if err != nil {
				return err
			}
			item = DroppedItem{Kind: "workspace", Path: token, IsDir: true, DisplayPath: displayPath}
			return nil
		}
		rel, err := control.SaveAttachmentFileIn(a.activeWorkspaceRoot(), path)
		if err != nil {
			return err
		}
		item = DroppedItem{Kind: "attachment", Path: rel}
		return nil
	})
	if err != nil {
		return DroppedItem{}, err
	}
	return item, nil
}

// AttachDroppedForTab is the tab-scoped AttachDropped (tl2193): every store /
// reference decision resolves against the OWNING tab's workspace root with an
// explicit base — no process-cwd dependence, no active-tab anchoring. The
// folder-reference branch binds the owning tab's controller, not the active
// tab's.
func (a *App) AttachDroppedForTab(tabID, path string) (DroppedItem, error) {
	root, err := a.attachmentWorkspaceRootForTab(tabID)
	if err != nil {
		return DroppedItem{}, err
	}
	var item DroppedItem
	err = func() error {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if isImageExt(path) {
			// tl2277: same no-silent-fallthrough contract as AttachDropped — an
			// image gate rejection (e.g. the 50 MB ceiling) reports the image
			// gate's own error instead of degrading to the generic-attachment
			// fallback or an unannotated workspace @ref.
			rel, err := control.SaveImageFileIn(root, path)
			if err != nil {
				return err
			}
			preview, _ := control.ImageDataURLIn(root, rel)
			item = DroppedItem{Kind: "attachment", Path: rel, PreviewURL: preview}
			return nil
		}
		// Task 1008 / tl1767: out-of-tree audio/video copies (same ceilings as
		// the active-tab variant); in-tree files keep the workspace @ref path.
		if isAudioExt(path) {
			if rel, err := control.SaveAudioAttachmentFileIn(root, path); err == nil {
				item = DroppedItem{Kind: "attachment", Path: rel}
				return nil
			}
		}
		if isVideoExt(path) {
			if rel, err := control.SaveVideoAttachmentFileIn(root, path); err == nil {
				item = DroppedItem{Kind: "attachment", Path: rel}
				return nil
			}
		}
		if rel, ok := workspaceRelativeIn(path, root); ok {
			item = DroppedItem{Kind: "workspace", Path: rel, IsDir: info.IsDir()}
			return nil
		}
		if info.IsDir() {
			tab, ctrl := a.tabAndCtrlByID(tabID)
			if err := a.ensureTabControllerWorkspace(tab); err != nil {
				return err
			}
			if tab != nil {
				ctrl = a.controllerForTab(tab)
			}
			if ctrl == nil {
				return fmt.Errorf("workspace is not ready")
			}
			token, displayPath, err := ctrl.RegisterExternalFolderRef(path)
			if err != nil {
				return err
			}
			item = DroppedItem{Kind: "workspace", Path: token, IsDir: true, DisplayPath: displayPath}
			return nil
		}
		rel, err := control.SaveAttachmentFileIn(root, path)
		if err != nil {
			return err
		}
		item = DroppedItem{Kind: "attachment", Path: rel}
		return nil
	}()
	if err != nil {
		return DroppedItem{}, err
	}
	return item, nil
}

// PickWorkspace opens a folder chooser and, on a pick, opens a new project tab
// scoped to that folder. Returns the chosen path ("" if cancelled).
func (a *App) PickWorkspace() (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	cur, _ := os.Getwd()
	a.mu.RLock()
	if tab := a.activeTabLocked(); tab != nil && tab.WorkspaceRoot != "" {
		cur = tab.WorkspaceRoot
	}
	a.mu.RUnlock()
	dir, err := wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:            "Choose working folder",
		DefaultDirectory: dialogDefaultDirectory(cur),
	})
	if err != nil || dir == "" {
		return "", err
	}
	return a.SwitchWorkspace(dir)
}

func (a *App) ensureMediaTokenStore() *mediaTokenStore {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.mediaTokens == nil {
		a.mediaTokens = newMediaTokenStore()
	}
	return a.mediaTokens
}

// workspaceMediaMiddleware serves only files whose identity still matches the
// regular file authorized when the short-lived token was minted.
func (a *App) workspaceMediaMiddleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			const prefix = "/__reasonix_workspace_media/"
			if !strings.HasPrefix(r.URL.Path, prefix) {
				next.ServeHTTP(w, r)
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}

			parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, prefix), "/", 2)
			if len(parts) == 0 || parts[0] == "" {
				http.NotFound(w, r)
				return
			}
			entry := a.ensureMediaTokenStore().get(parts[0])
			if entry == nil {
				http.NotFound(w, r)
				return
			}

				var content io.ReadSeeker
				if entry.memBody != nil {
					content = bytes.NewReader(entry.memBody)
				} else {
					f, err := os.Open(entry.absPath)
					if err != nil {
						http.NotFound(w, r)
						return
					}
					defer f.Close()
					opened, err := f.Stat()
					if err != nil || entry.identity == nil || !opened.Mode().IsRegular() || !os.SameFile(entry.identity, opened) {
						http.NotFound(w, r)
						return
					}
					content = f
					if entry.markdownImage {
						snapshot, snapshotErr := readValidatedMarkdownImageSnapshot(f, entry.mime, opened.Size())
						if snapshotErr != nil {
							if errors.Is(snapshotErr, desktopremote.ErrMarkdownImageTooLarge) {
								http.Error(w, "markdown image exceeds the decode budget", http.StatusRequestEntityTooLarge)
							} else {
								http.Error(w, "markdown image is invalid", http.StatusUnsupportedMediaType)
							}
							return
						}
						content = bytes.NewReader(snapshot)
					}
				}

				disposition := "inline"
				contentType := entry.mime
				if r.URL.Query().Get("download") == "1" {
					disposition = "attachment"
					contentType = "application/octet-stream"
				}
				w.Header().Set("Content-Type", contentType)
				// RFC 6266 §4.3 filename* alongside ASCII fallback (filebrowser http/raw.go checklist).
				dispHeader := mime.FormatMediaType(disposition, map[string]string{"filename": entry.filename})
				if !strings.Contains(strings.ToLower(dispHeader), "filename*=") {
					dispHeader += "; filename*=UTF-8''" + url.PathEscape(entry.filename)
				}
				w.Header().Set("Content-Disposition", dispHeader)
				w.Header().Set("X-Content-Type-Options", "nosniff")
				w.Header().Set("Cache-Control", "private, max-age=600")
				switch entry.kind {
				case "image":
					w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
					w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
					w.Header().Set("Referrer-Policy", "no-referrer")
				case "html":
					// HTML previews (tl 1110) ride the same token route but must never
					// carry a script-executing response: the route is same-origin with
					// the app shell, so a served <script> could reach the parent window.
					// Defense in depth behind the iframe sandbox attribute: the sandbox
					// directive forces the document into an opaque origin regardless of
					// what the embedding iframe declares, so a bug widening the iframe
					// sandbox still cannot hand the page a same-origin handle on the
					// app. Inline style/image allowances keep static HTML rendering.
					w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src data:; sandbox")
					w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
					w.Header().Set("Referrer-Policy", "no-referrer")
				default:
					// PDF, video, and other read-only media previews: forbid script execution.
					w.Header().Set("Content-Security-Policy", "script-src 'none'")
					w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
					w.Header().Set("Referrer-Policy", "no-referrer")
				}
				http.ServeContent(w, r, entry.filename, entry.modTime, content)
		})
	}
}

// ResolveWorkspacePathForTab returns the absolute local path represented by a
// workspace-relative path or a session-authorized external folder reference.
// Keeping this resolution in the backend ensures the renderer cannot mistake an
// external reference token for a child of the workspace root.
func (a *App) ResolveWorkspacePathForTab(tabID, rel string) (string, error) {
	path, ok, err := a.workspaceOrExternalPathForTab(tabID, rel)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", os.ErrInvalid
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	return filepath.Clean(abs), nil
}

// TurnCheckLog uses the existing archived tool-result reader, scoped to the
// session that supplied the check's exact call ID. It never executes a command.
func (a *App) TurnCheckLog(tabID, sessionPath, toolID, resultID string) *TurnCheckLogView {
	_, ctrl, ok := a.workspaceChangesTarget(tabID)
	if !ok || ctrl == nil || sessionPath == "" || ctrl.SessionPath() != sessionPath || toolID == "" || resultID == "" {
		return nil
	}
	var source *provider.Message
	for _, message := range ctrl.History() {
		if message.Role == provider.RoleTool && message.ID == resultID && message.ToolCallID == toolID {
			source = &message
			break
		}
	}
	if source == nil || ctrl.SessionPath() != sessionPath {
		return nil
	}
	output := source.RawContent
	if output == "" {
		output = source.Content
	}
	truncated := len(output) > tabcore.WorkspaceChangeDetailLimit
	if truncated {
		output = output[len(output)-tabcore.WorkspaceChangeDetailLimit:]
		for len(output) > 0 && !utf8.RuneStart(output[0]) {
			output = output[1:]
		}
	}
	return &TurnCheckLogView{Output: output, Truncated: truncated}
}

// WorkspaceTurnChanges reads one frozen turn from the addressed session. The
// session path is a correlation token only; it never authorizes reading a path.
func (a *App) WorkspaceTurnChanges(tabID, sessionPath string, turn int, resultID string) *checkpoint.TurnChanges {
	_, ctrl, ok := a.workspaceChangesTarget(tabID)
	if !ok || ctrl == nil || turn < 0 || sessionPath == "" || ctrl.SessionPath() != sessionPath {
		return (*checkpoint.Store)(nil).TurnChanges(turn)
	}
	result := ctrl.CheckpointTurnChanges(turn)
	if ctrl.SessionPath() != sessionPath || resultID == "" || result.ID != resultID {
		return (*checkpoint.Store)(nil).TurnChanges(turn)
	}
	return result.Summary()
}

// WorkspaceTurnChangeDetail only returns a path already present in that turn.
func (a *App) WorkspaceTurnChangeDetail(tabID, sessionPath string, turn int, resultID, path string) *checkpoint.TurnFile {
	_, ctrl, ok := a.workspaceChangesTarget(tabID)
	if !ok || ctrl == nil || turn < 0 || sessionPath == "" || ctrl.SessionPath() != sessionPath {
		return nil
	}
	result := ctrl.CheckpointTurnChanges(turn)
	if ctrl.SessionPath() != sessionPath || resultID == "" || result.ID != resultID {
		return nil
	}
	for _, file := range result.Files {
		if file.Path == path {
			return &file
		}
	}
	return nil
}

func (a *App) beginProjectRuntimeAdmission(scope, workspaceRoot string) (func(), error) {
	if scope != "project" {
		return noopRuntimeAdmission, nil
	}
	return a.beginWorkspaceRuntimeAdmission(workspaceRoot)
}

func (a *App) beginChangedProjectRuntimeAdmission(tab *WorkspaceTab, scope, workspaceRoot string) (func(), error) {
	if scope != "project" {
		return noopRuntimeAdmission, nil
	}
	a.mu.RLock()
	sameWorkspace := tab.Scope == "project" && sameProjectRoot(tab.WorkspaceRoot, workspaceRoot)
	a.mu.RUnlock()
	if sameWorkspace {
		return noopRuntimeAdmission, nil
	}
	return a.beginWorkspaceRuntimeAdmission(workspaceRoot)
}

func (a *App) publishRestoredTab(tab *WorkspaceTab, releaseAdmission func()) {
	defer releaseAdmission()
	a.mu.Lock()
	a.tabs[tab.ID] = tab
	a.tabOrder = append(a.tabOrder, tab.ID)
	a.mu.Unlock()
}

// workspaceRuntimeAdmissionErr rejects submits that race cleanup reservation
// or controller readiness. Callers must not hold App.Mu.
func (a *App) workspaceRuntimeAdmissionErr(tab *WorkspaceTab, ctrl control.SessionAPI) error {
	a.worktreeReservations.Mu.Lock()
	defer a.worktreeReservations.Mu.Unlock()
	a.mu.RLock()
	defer a.mu.RUnlock()
	if tab != nil && tab.Scope == "project" {
		if key := canonicalRuntimeRoot(tab.WorkspaceRoot); key == "" {
			return fmt.Errorf("workspace identity is unavailable")
		} else if err := a.workspaceRuntimeReservationErrLocked(key); err != nil {
			return err
		}
	}
	if tab != nil && ctrl != nil && tab.Ctrl == ctrl {
		if a.sessionRuntimeViewLocked(tab).Phase == sessionRuntimeReady {
			return nil
		}
	}
	return a.workspaceNotReadyErrLocked(tab)
}

// workspaceRuntimeReservationErrLocked applies every destructive worktree
// lifecycle reservation to one canonical project root. The caller holds
// worktreeReservations.Mu so a successful check stays ordered with reservation
// publication.
func (a *App) workspaceRuntimeReservationErrLocked(workspaceKey string) error {
	if a.workspaceCleanupReservedLocked(workspaceKey) {
		return fmt.Errorf("workspace cleanup is in progress")
	}
	if a.workspaceMergeReservedLocked(workspaceKey) {
		return fmt.Errorf("workspace merge-back is in progress")
	}
	return nil
}

// GetDesktopZoomFactor 返回已持久化的重启缩放系数；未设置时 1.0。
func (a *App) GetDesktopZoomFactor() float64 {
	return window.GetDesktopZoomFactor()
}

// SetDesktopZoomFactor 持久化下次启动生效的缩放系数（钳制在 0.5–2.0）。
func (a *App) SetDesktopZoomFactor(factor float64) error {
	return window.SetDesktopZoomFactor(factor)
}

// RestartApplication 以同参数重启整个进程使新缩放系数生效。
func (a *App) RestartApplication() error {
	return window.RestartApplication()
}

// ConfirmAction shows a native confirmation dialog and returns true when the user
// clicks the confirm button. For destructive actions the dialog type is Warning so
// the platform can apply its danger styling (red tint on macOS, etc.).
func (a *App) ConfirmAction(req NativeConfirmRequest) (bool, error) {
	if a.ctx == nil {
		return false, nil
	}
	dialogType := wailsruntime.QuestionDialog
	if req.Destructive {
		dialogType = wailsruntime.WarningDialog
	}
	confirm := req.ConfirmLabel
	if confirm == "" {
		confirm = "OK"
	}
	cancel := req.CancelLabel
	if cancel == "" {
		cancel = "Cancel"
	}
	title := req.Title
	if title == "" {
		title = req.Message
	}
	body := req.Message
	if req.Detail != "" {
		if body != "" {
			body += "\n\n" + req.Detail
		} else {
			body = req.Detail
		}
	}
	defaultBtn := confirm
	if req.Destructive {
		// On destructive actions, make cancel the default so Enter / Space
		// does NOT accidentally confirm. ESC always maps to CancelButton.
		defaultBtn = cancel
	}
	result, err := wailsruntime.MessageDialog(a.ctx, wailsruntime.MessageDialogOptions{
		Type:          dialogType,
		Title:         title,
		Message:       body,
		Buttons:       []string{confirm, cancel},
		DefaultButton: defaultBtn,
		CancelButton:  cancel,
	})
	if err != nil {
		return false, err
	}
	return result == confirm, nil
}

// PickBlankProjectParent opens a folder chooser defaulting to the active
// project's parent, where sibling projects are normally created.
func (a *App) PickBlankProjectParent() (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	cur, _ := os.Getwd()
	a.mu.RLock()
	if tab := a.activeTabLocked(); tab != nil && tab.WorkspaceRoot != "" {
		cur = filepath.Dir(tab.WorkspaceRoot)
	}
	a.mu.RUnlock()
	return wailsruntime.OpenDirectoryDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title:            "Choose where to create the project",
		DefaultDirectory: dialogDefaultDirectory(cur),
	})
}

// CreateBlankProject creates one new directory below parentDir and returns its
// absolute path; opening it remains on the existing workspace navigation path.
func (a *App) CreateBlankProject(parentDir, projectName string) (string, error) {
	return createBlankProject(parentDir, projectName)
}

func (a *App) GetDesktopShellStatus() DesktopShellStatusView {
	if a == nil {
		return DesktopShellStatusView{TrayState: "unavailable", Reason: "shell_unavailable"}
	}
	a.mu.RLock()
	state := a.desktopShell.trayState
	reason := a.desktopShell.trayReason
	ready := a.TrayReady
	a.mu.RUnlock()
	if state == "" {
		state = "probing"
	}
	return DesktopShellStatusView{
		TrayState:                state,
		BackgroundCloseAvailable: backgroundCloseUsesApplicationHide(goruntime.GOOS) || ready,
		Reason:                   reason,
	}
}

func (a *App) setTrayHealth(t *desktopTray, state, reason string) {
	if a == nil {
		return
	}
	if state != "probing" && state != "ready" && state != "unavailable" {
		state = "unavailable"
		reason = "invalid_state"
	}
	ready := state == "ready"
	a.mu.Lock()
	if t != nil && a.tray != t {
		a.mu.Unlock()
		return
	}
	changed := a.desktopShell.trayState != state || a.desktopShell.trayReason != reason || a.TrayReady != ready
	a.desktopShell.trayState = state
	a.desktopShell.trayReason = reason
	a.TrayReady = ready
	ctx := a.ctx
	a.mu.Unlock()

	if ready && t != nil {
		t.markReady()
	}
	if changed {
		bucket := reason
		if ready {
			bucket = "ready"
		}
		a.recordDiagnosticMetric("desktop_tray", appstats.MetricBucket(bucket))
		if a.desktopShell.coordinator != nil && !a.shuttingDown.Load() && !a.ForceQuit.Load() {
			a.desktopShell.coordinator.trayStateChanged(ready)
		}
		a.runtimeEvents.Emit(ctx, desktopShellEvent, a.GetDesktopShellStatus())
	}
}
