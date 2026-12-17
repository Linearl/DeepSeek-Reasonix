package main

// binds_topic.go — tl2065 binds 收拢卷4（topic+project tree 域）。
// 13 根文件 68 方法物理收拢：字节级 cut&paste，零行为变更。
// tl1208 守卫核对：豁免表双键与本卷零交集（project_tree_organization_store/tabs 等豁免文件不在卷内）。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 13 文件 / 68 方法，字节级搬运（cut&paste）。

import (
	"context"
	"errors"
	"fmt"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"log/slog"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/topic"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/secrets"
	"reasonix/internal/sessioncatalog"
	"reasonix/internal/store"
	"sort"
	"strings"
	"time"
)

// RelocateProject repoints a project at a different folder on disk (task 47).
//
// A project's identity IS its root path, so a move is not a rewrite of one field: the
// same key is stored in the registry (desktop-projects.json, where PinnedProjects and
// SidebarOrder also hold paths) and in each session's branch-meta sidecar, where it
// decides which project a transcript belongs to. Rewriting only one side leaves a
// tree that disagrees with its own transcripts - sessions that vanish from the project
// or fall back to Global.
//
// Pass order is registry first, sessions second. If the session pass fails, the error
// carries how many already moved, so a retry is an informed decision instead of a
// guess: the registry already points at the new folder and the remaining sidecars
// still carry the old one.
func (a *App) RelocateProject(oldRoot, newRoot string) error {
	from := normalizeProjectRoot(oldRoot)
	to := normalizeProjectRoot(newRoot)
	if from == "" || to == "" {
		return fmt.Errorf("both the current and the new folder are required")
	}
	if sameProjectRoot(from, to) {
		return fmt.Errorf("the project already points at that folder")
	}
	if info, err := os.Stat(to); err != nil || !info.IsDir() {
		return fmt.Errorf("the new folder must exist and be a directory: %s", to)
	}

	// The registry pass carries the two rejections that depend on it: the project must
	// exist, and the new root must not already belong to another project (two projects
	// sharing a key would make every lookup ambiguous).
	var (
		found    bool
		conflict string
	)
	if err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		index := projectIndexByRoot(f.Projects, from)
		if index < 0 {
			return false, nil
		}
		found = true
		if other := projectIndexByRoot(f.Projects, to); other >= 0 {
			// A user-facing refusal, not a write failure: report it through the closure
			// because updateProjectsFile only carries errors.
			conflict = strings.TrimSpace(f.Projects[other].Root)
			return false, nil
		}
		f.Projects[index].Root = to
		// tl2180: record the completed move so every stale-root registration
		// chain (a sidecar the pass below cannot reach, a remembered
		// workspace, another app instance started before the relocate)
		// resolves to the new root instead of resurrecting a fresh default
		// entry at the dead one.
		f.RecordRelocatedRoot(from, to)
		if next, changed := replacePathInList(f.PinnedProjects, from, to); changed {
			f.PinnedProjects = next
		}
		if next, changed := replacePathInList(f.SidebarOrder, from, to); changed {
			f.SidebarOrder = next
		}
		return true, nil
	}); err != nil {
		return fmt.Errorf("update the project registry: %w", err)
	}
	if !found {
		return fmt.Errorf("no project is registered at %s", from)
	}
	if conflict != "" {
		return fmt.Errorf("another project already uses that folder: %s", conflict)
	}

	moved, total, err := a.relocateSessionWorkspaceRoots(from, to)
	if err != nil {
		return fmt.Errorf("moved %d of %d session records before failing: %w", moved, total, err)
	}

	// tl2180: live tabs still carry the old root in memory; the next turn or
	// repair chain on one of them would registerProjectRoot/registerTopic the
	// dead root back into the registry (the incident's resurrected duplicate).
	// Realign them now — the runtime keeps its session file (transcripts stay
	// where they are written), only the registration identity moves, the same
	// "next load picks it up" contract the reload path documents.
	a.realignProjectTabsForRelocation(from, to)

	// The tree refreshes from the registry; tabs pick the new root up through the
	// existing workspace-root sync on their next load.
	a.emitProjectTreeMetadataChanged()
	return nil
}

// realignProjectTabsForRelocation repoints live project tabs (visible and
// detached) at the relocated root, so registration chains driven by an open
// tab cannot file topics under the dead root anymore. Caller must not hold a.Mu.
func (a *App) realignProjectTabsForRelocation(from, to string) {
	a.mu.Lock()
	changed := false
	for _, tab := range a.tabs {
		changed = relocateTabWorkspaceRoot(tab, from, to) || changed
	}
	for _, tab := range a.detachedSessions {
		changed = relocateTabWorkspaceRoot(tab, from, to) || changed
	}
	if changed {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	if changed {
		a.emitProjectTreeMetadataChanged()
	}
}

func relocateTabWorkspaceRoot(tab *WorkspaceTab, from, to string) bool {
	if tab == nil || tab.Scope != "project" {
		return false
	}
	if !sameProjectRoot(tab.WorkspaceRoot, from) || tab.WorkspaceRoot == to {
		return false
	}
	tab.WorkspaceRoot = to
	return true
}

// relocateSessionWorkspaceRoots rewrites the workspace root recorded in every
// transcript's branch meta that points at from, and reports how many it changed.
//
// tl2180: the scan covers every known session directory, not just the flat
// legacy dir — project transcripts live under their per-project slug dir
// (config.ProjectSessionDir), and the old flat-dir-only scan silently skipped
// every one of them, leaving stale old-root metas behind for the repair
// chains to trip over.
//
// Each sidecar is written on its own so an interrupted run leaves whole records
// behind: the ones already written point at the new folder and the rest still point
// at the old one, which the returned error makes visible.
func (a *App) relocateSessionWorkspaceRoots(from, to string) (moved, total int, err error) {
	for _, dir := range a.knownSessionDirs() {
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(dir, "..") {
			continue
		}
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			// A missing directory (the new root's slug dir does not exist
			// yet) has nothing to rewrite — not a failure.
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			sessionPath := filepath.Join(dir, entry.Name())
			meta, ok, loadErr := agent.LoadBranchMeta(sessionPath)
			if loadErr != nil || !ok {
				continue
			}
			if !sameProjectRoot(meta.WorkspaceRoot, from) {
				continue
			}
			total++
			meta.WorkspaceRoot = to
			if saveErr := agent.SaveBranchMetaPreserveUpdated(sessionPath, meta); saveErr != nil {
				return moved, total, saveErr
			}
			moved++
		}
	}
	return moved, total, nil
}

// PickProjectFolder asks for the folder a project should point at (task 47). It
// starts where the project lives today so a sibling rename is one click away, and
// returns "" when the user cancels.
func (a *App) PickProjectFolder(currentRoot string) (string, error) {
	if a.ctx == nil {
		return "", nil
	}
	cur := strings.TrimSpace(currentRoot)
	if cur == "" {
		cur, _ = os.Getwd()
	}
	return runtime.OpenDirectoryDialog(a.ctx, runtime.OpenDialogOptions{
		Title:            "Choose the project's new folder",
		DefaultDirectory: dialogDefaultDirectory(cur),
	})
}

// ReloadProjectTreeSessions is the manual refresh exit behind the sidebar's
// 「重载会话列表」 menu item. Errors from individual removals never abort the
// reload: one wedged topic must not keep the other residues from converging —
// each failure logs and stays for the next reload.
func (a *App) ReloadProjectTreeSessions(scope, workspaceRoot string) (ProjectTreeReloadResult, error) {
	scope, workspaceRoot, err := normalizeOrganizationTarget(scope, workspaceRoot)
	if err != nil {
		return ProjectTreeReloadResult{}, err
	}
	result := ProjectTreeReloadResult{Scope: scope, WorkspaceRoot: workspaceRoot, RemovedTopicIDs: []string{}}

	// Phase 1 — shadow sweep (zero-binding registration residue).
	referenced := a.tabReferencedTopicIDs()
	for topicID, ref := range registryShellRefs() {
		if !reloadScopeMatchesRef(scope, workspaceRoot, ref) {
			continue
		}
		if referenced[topicID] {
			// A live or detached tab holds this topic — the session may be
			// mid-creation with no transcript yet. Never swept.
			result.SkippedReferenced++
			continue
		}
		if ref.pinned {
			// Same protection as the 1145 auto reconcile: a pinned entry is
			// user-curated state; the existing archive menu is its removal path.
			result.SkippedPinned++
			continue
		}
		if !heartbeatTopicIsShellOnApp(a, topicID, registryShellScopeRoot(ref)) {
			continue // real history or a session file exists — keep
		}
		if err := a.deleteTopic(topicID); err != nil {
			slog.Warn("desktop: session-list reload could not remove a shadow registration",
				"topic", topicID, "scope", ref.scope, "err", err)
			continue
		}
		result.RemovedTopicIDs = append(result.RemovedTopicIDs, topicID)
	}

	// Phase 2 — push the now-clean sidecar into the catalog metadata projection
	// synchronously (bounded), so the first page pull after this call already
	// reflects the truth instead of waiting for the 30s metadata tick.
	catalog := a.sessionCatalog.Load()
	if catalog != nil && !a.shuttingDown.Load() {
		ctx, cancel := context.WithTimeout(a.bootContext(), sessionCatalogMetadataSyncTimeout)
		if syncErr := syncSessionCatalogMetadata(a, ctx, catalog); syncErr != nil && !errors.Is(syncErr, context.Canceled) {
			slog.Debug("desktop: session-list reload metadata sync", "err", syncErr)
		}
		cancel()
	}

	// Phase 3 — remount live sessions: the existing single-flight reconcile per
	// catalog directory of this scope (legacy migration + directory scan +
	// copy sweep; the same primitives the archive path rides).
	for _, target := range a.sessionCatalogTargets() {
		if !reloadScopeMatchesTarget(scope, workspaceRoot, target) {
			continue
		}
		if a.requestSessionCatalogReconcile(target.Path) {
			result.ReconciledDirs++
		}
	}

	// Phase 4 — the one signal the sidebar honors: a reason="metadata" v2 tree
	// event (same contract as every manage_sessions write).
	revision := uint64(0)
	if catalog != nil {
		revision = catalog.Status().Revision
	}
	a.emitProjectTreeChangedV2(revision, nil, "metadata")
	a.requestSessionCatalogMetadataSync()
	return result, nil
}

// catalogRuntimeSnapshots copies runtime identity under App.Mu, then lets all
// controller calls happen after the app lock is released. Controllers own
// their own locks and must never become part of the App.Mu lock order.
func (a *App) catalogRuntimeSnapshots() []catalogRuntimeSnapshot {
	if a == nil {
		return []catalogRuntimeSnapshot{}
	}
	a.mu.RLock()
	snapshots := make([]catalogRuntimeSnapshot, 0, len(a.tabs)+len(a.detachedSessions))
	collect := func(tab *WorkspaceTab, open bool) {
		if tab == nil || strings.TrimSpace(tab.TopicID) == "" {
			return
		}
		snapshots = append(snapshots, catalogRuntimeSnapshot{
			Scope: tab.Scope, WorkspaceRoot: tab.WorkspaceRoot, TopicID: tab.TopicID,
			SessionPath: tab.SessionPath, Activity: tab.ActivityStatus, TopicTitle: tab.TopicTitle,
			TopicTitleSource: tab.TopicTitleSource, Ctrl: tab.Ctrl, Open: open,
		})
	}
	for _, tab := range a.tabs {
		collect(tab, true)
	}
	for _, tab := range a.detachedSessions {
		collect(tab, false)
	}
	a.mu.RUnlock()
	// 740: re-attribute each snapshot to the catalog filing after the lock is
	// released (the catalog read takes its own lock, so it must never join the
	// App.Mu lock order) so every consumer — runtime overlays, runtime-only
	// page merges, and the runtime snapshot grouping — sees one identity.
	applyCatalogFiledIdentity(a, snapshots)
	return snapshots
}

// GetProjectTreeRuntimeSnapshot returns the complete in-memory runtime
// projection. The frontend subscribes first and then calls this method; the
// independent revision makes either arrival order deterministic.
func (a *App) GetProjectTreeRuntimeSnapshot() ProjectTreeRuntimeSnapshot {
	if a == nil {
		return ProjectTreeRuntimeSnapshot{Topics: []ProjectRuntimeTopic{}}
	}
	snapshot := a.GetRuntimeStateSnapshot()
	return ProjectTreeRuntimeSnapshot{Revision: snapshot.Revision, Topics: snapshot.Topics}
}

func (a *App) projectTreeRuntimeTopics(snapshots []catalogRuntimeSnapshot) []ProjectRuntimeTopic {
	type runtimeGroup struct {
		scope         string
		workspaceRoot string
		snapshots     []catalogRuntimeSnapshot
	}
	groups := map[string]*runtimeGroup{}
	for _, snapshot := range snapshots {
		scope, root := normalizeDesktopTopicScope(snapshot.Scope, snapshot.WorkspaceRoot)
		snapshot.Scope, snapshot.WorkspaceRoot = scope, root
		key := topicSummaryKey(scope, root, snapshot.TopicID)
		group := groups[key]
		if group == nil {
			group = &runtimeGroup{scope: scope, workspaceRoot: root}
			groups[key] = group
		}
		group.snapshots = append(group.snapshots, snapshot)
	}
	keys := make([]string, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	topics := make([]ProjectRuntimeTopic, 0, len(keys))
	for _, key := range keys {
		group := groups[key]
		nodes, _ := runtimeProjectTopicNodes(a, group.scope, group.workspaceRoot, group.snapshots)
		if len(nodes) > 0 {
			topics = append(topics, ProjectRuntimeTopic{Scope: group.scope, WorkspaceRoot: group.workspaceRoot, Node: nodes[0]})
		}
	}
	return topics
}

func (a *App) attachExistingSessionRuntime(tab *WorkspaceTab, path string, wailsCtx context.Context) bool {
	attached := a.attachExistingSessionRuntimeCore(tab, path, wailsCtx)
	if attached {
		a.emitProjectTreeRuntimeChangedWithLegacy()
	}
	return attached
}

func (a *App) closeTab(tabID string, allowDetach bool) error {
	replenishScope, replenishRoot := a.replenishScopeForTab(tabID)
	err := a.closeTabRuntime(tabID, allowDetach)
	if err != nil {
		return err
	}
	a.emitProjectTreeRuntimeChangedWithLegacy()
	// tl1290: closing the last tab no longer refuses (see closeTabRuntime);
	// instead the removal is followed by a fresh blank session tab so the
	// desktop never ends up with an empty tab strip (browser convention).
	a.replenishLastTabSurface(replenishScope, replenishRoot)
	return nil
}

// replenishScopeForTab captures the scope/workspace root a replacement blank
// tab should inherit, BEFORE the close removes the binding. A project tab
// replenishes into the same project; anything else replenishes as a global
// new-conversation tab. Called without holding a.Mu (takes a read lock).
func (a *App) replenishScopeForTab(tabID string) (string, string) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[tabID]
	if tab == nil {
		return "global", ""
	}
	if tab.Scope == "project" && strings.TrimSpace(tab.WorkspaceRoot) != "" {
		return "project", tab.WorkspaceRoot
	}
	return "global", ""
}

// replenishLastTabSurface appends a fresh blank session tab (and activates it)
// when a close left the desktop with no surface at all — no local tabs and no
// remote tabs. The reuse/dedup rules of ensureBlankTab apply unchanged: an
// open blank tab is reused, a previously indexed unused blank topic is
// recycled, and the runtime starts through the same lazy build path as the
// sidebar's "new session" button (task 619② contract). Best-effort: on error
// the sidebar's new-session action remains the recovery path.
func (a *App) replenishLastTabSurface(scope, workspaceRoot string) {
	a.mu.RLock()
	remaining := len(a.tabs)
	a.mu.RUnlock()
	if remaining > 0 || a.registry.HasTabSurface() {
		return
	}
	// singleSurfaceMu serializes surface appends so two concurrent closes of
	// the final two tabs cannot both observe "zero tabs" and each append a
	// replacement (acceptance: consecutive closes never pile up empty tabs).
	a.singleSurfaceMu.Lock()
	defer a.singleSurfaceMu.Unlock()
	a.mu.RLock()
	remaining = len(a.tabs)
	a.mu.RUnlock()
	if remaining > 0 || a.registry.HasTabSurface() {
		return
	}
	if _, err := a.ensureBlankTab(scope, workspaceRoot); err != nil {
		// tl1373 (clear-text-logging): the error text can carry the workspace
		// root or session path; redact before it lands in the log.
		slog.Warn("desktop: replenishing the last closed tab with a fresh session failed",
			"scope", scope, "err", secrets.RedactError(err))
	}
}

func (a *App) emitProjectTreeChangedEvent() {
	if a.projectTreeChangedHook != nil {
		a.projectTreeChangedHook()
		return
	}
	a.emitProjectTreeRuntimeChanged()
	a.emitRuntimeEvent("project-tree:changed")
}

func (a *App) emitProjectTreeRuntimeChanged() {
	if a == nil {
		return
	}
	snapshot := a.GetRuntimeStateSnapshot()
	a.emitRuntimeEvent("project-tree:runtime-changed", ProjectTreeRuntimeSnapshot{Revision: snapshot.Revision, Topics: snapshot.Topics})
	a.emitRuntimeEvent("runtime-state:changed", snapshot)
}

// The tagged legacy event keeps the previous frontend usable for one release.
func (a *App) emitProjectTreeRuntimeChangedWithLegacy() {
	a.emitProjectTreeRuntimeChanged()
	a.emitRuntimeEvent("project-tree:changed", map[string]string{"reason": "runtime"})
}

func (a *App) emitRuntimeEvent(name string, payload ...any) {
	if a != nil && a.ctx != nil {
		a.runtimeEvents.Emit(a.ctx, name, payload...)
	}
}

func (a *App) reapStaleTopicActivityStatus(now time.Time) {
	activityAt := a.projectTreeRuntime.ActivityAtSnapshot()
	a.mu.Lock()
	var reaped []string
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || !liveTopicActivityStatus(tab.ActivityStatus) {
			continue
		}
		if at := activityAt[tab.ID]; at.IsZero() || now.Sub(at) < topicActivityStatusTTL {
			continue
		}
		reaped = append(reaped, tab.ID+":"+tab.ActivityStatus)
		tab.ActivityStatus = ""
	}
	a.mu.Unlock()
	if len(reaped) == 0 {
		return
	}
	slog.Warn("desktop: cleared stale topic activity status (no turn event within TTL)",
		"tabs", reaped, "ttl", topicActivityStatusTTL.String())
	a.emitProjectTreeRuntimeChangedWithLegacy()
}

// reconcileTabActivityStatus clears an event-driven status the session's
// controller does not corroborate on open. Two families: a live spinner whose
// TurnDone was missed while the session was detached (would spin forever after
// reopen), and — task 730 — a waiting_confirmation whose prompt no longer
// exists (the resolution/TurnDone event was lost the same way, leaving a
// "待确认" badge over a finished conversation). waiting_confirmation still
// waits on the USER, so the silence-based TTL watchdog must never reap it; the
// controller corroboration here is the only sanctioned clear. The controller
// query takes the controller's own lock, so it runs outside App.Mu (the same
// lock order rule as catalogRuntimeSnapshots).
func (a *App) reconcileTabActivityStatus(tab *WorkspaceTab) bool {
	if a == nil || tab == nil {
		return false
	}
	a.mu.RLock()
	status := tab.ActivityStatus
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if ctrl == nil {
		return false
	}
	stale := false
	if liveTopicActivityStatus(status) {
		stale = !ctrl.Running()
	} else if status == topicStatusWaitingConfirmation {
		stale = !ctrl.PendingPrompt()
	}
	if !stale {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if tab.ActivityStatus != status {
		// A new turn (or its TurnDone) landed while the locks were dropped.
		return false
	}
	tab.ActivityStatus = ""
	slog.Warn("desktop: cleared stale topic activity status on session open", "tab", tab.ID, "status", status)
	return true
}

// setTabActivityStatus records the project-tree status for a tab's in-flight
// turn and notes the event time for the TTL watchdog.
func (a *App) setTabActivityStatus(tabID, status string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	tab := a.tabByEventSinkIDLocked(tabID)
	if tab == nil {
		return false
	}
	noteProjectTreeActivity(&a.projectTreeRuntime, tab.ID)
	status = normalizeTopicStatus(status)
	if tab.ActivityStatus == status {
		return false
	}
	tab.ActivityStatus = status
	return true
}

func (a *App) emitTopicActivation(ev TopicActivationEvent) {

	a.mu.RLock()

	hook := a.activationEventHook

	a.mu.RUnlock()

	if hook != nil {

		hook(ev)

		return

	}

	a.emitRuntimeEvent(topicActivationEventChannel, ev)

}

func (a *App) supersedePendingTopicActivationLocked(exceptTabID string, cancelBuild bool) (string, string) {

	reqID := a.LatestActivationRequestID

	tabID := a.PendingActivationTabID

	a.ActivationGen++

	a.LatestActivationRequestID = ""

	a.PendingActivationTabID = ""

	if cancelBuild && tabID != "" && tabID != exceptTabID {

		if prev := a.tabs[tabID]; prev != nil {

			a.supersedeTabBuildLocked(prev)

		}

	}

	return reqID, tabID

}

func (a *App) supersedePendingTopicActivation(exceptTabID string) (string, string) {

	a.mu.Lock()

	reqID, tabID := a.supersedePendingTopicActivationLocked(exceptTabID, true)

	a.mu.Unlock()

	return reqID, tabID

}

func (a *App) finishTopicActivation(gen uint64, requestID string) {

	a.mu.Lock()

	if a.ActivationGen == gen && a.LatestActivationRequestID == requestID {

		a.LatestActivationRequestID = ""

		a.PendingActivationTabID = ""

	}

	a.mu.Unlock()

}

func (a *App) StartTopicActivation(req TopicActivationRequest) (TopicActivationTicket, error) {

	a.singleSurfaceMu.Lock()

	defer a.singleSurfaceMu.Unlock()

	var meta TabMeta

	var err error

	if strings.TrimSpace(req.SessionPath) != "" {

		meta, err = a.openTopicSession(req.Scope, req.WorkspaceRoot, req.TopicID, req.SessionPath)

	} else if strings.TrimSpace(req.Scope) == "project" {

		meta, err = a.openProjectTab(req.WorkspaceRoot, req.TopicID)

	} else {

		meta, err = a.openGlobalTab(req.TopicID)

	}

	if err != nil {

		// The open failed before anything changed hands: leave a previously

		// pending activation untouched, same as ActivateTopic leaves state

		// untouched on error.

		return TopicActivationTicket{}, err

	}

	requestID := strings.TrimSpace(req.RequestID)

	if requestID == "" {

		requestID = newTopicActivationRequestID()

	}

	// The open succeeded and may already have started this tab's build (new

	// tab) inside the call above. Register this activation as the latest and

	// cancel the previous pending activation's build when it targets a

	// different tab — its completion is guarded off by the generation bump

	// either way.

	a.mu.Lock()

	prevReqID, prevTabID := a.supersedePendingTopicActivationLocked(meta.ID, true)

	gen := a.ActivationGen

	a.LatestActivationRequestID = requestID

	a.PendingActivationTabID = meta.ID

	a.mu.Unlock()

	if prevReqID != "" {

		a.emitTopicActivation(TopicActivationEvent{RequestID: prevReqID, TabID: prevTabID, Phase: topicActivationPhaseCancelled})

	}

	a.emitTopicActivation(TopicActivationEvent{RequestID: requestID, TabID: meta.ID, Phase: topicActivationPhaseStarting})

	procutil.GoSafe("topic-activation-completion", func() {

		a.runTopicActivationCompletion(gen, requestID, meta.ID)

	}, a.panicSink)

	return TopicActivationTicket{RequestID: requestID, TabID: meta.ID, Meta: meta}, nil

}

func (a *App) runTopicActivationCompletion(gen uint64, requestID, tabID string) {

	// Wait for the in-flight build first, WITHOUT holding singleSurfaceMu:

	// the synchronous phase of a newer activation needs that mutex and never

	// waits on a build, so this ordering cannot deadlock. A nil channel means

	// no build is in flight (reuse/fast path, or the synchronous test build

	// already finished) and the completion proceeds immediately.

	a.mu.RLock()

	tab := a.tabs[tabID]

	var buildDone chan struct{}

	if tab != nil {

		buildDone = tab.BuildDone

	}

	a.mu.RUnlock()

	if buildDone != nil {

		<-buildDone

	}

	// A reused/reattached runtime is already usable. Publish ready before

	// prune: keepOnlyVisibleTab takes runtimeRebuildMu, which an in-flight

	// MCP rebuild on the previous tab can hold for a long time.

	emittedReady := a.emitTopicActivationReadyIfCurrent(gen, requestID, tabID)

	// The generation check and the prune serialize against new activations

	// through singleSurfaceMu: either this completion runs entirely before the

	// next activation's synchronous phase (its tabs are not there to prune),

	// or after it (the generation no longer matches and nothing is pruned).

	a.singleSurfaceMu.Lock()

	defer a.singleSurfaceMu.Unlock()

	a.mu.RLock()

	latest := a.ActivationGen == gen &&

		a.LatestActivationRequestID == requestID &&

		a.PendingActivationTabID == tabID &&

		a.tabs[tabID] != nil

	a.mu.RUnlock()

	if !latest {

		return

	}

	if _, err := a.keepOnlyVisibleTab(tabID); err != nil {

		a.finishTopicActivation(gen, requestID)

		if !emittedReady {

			a.emitTopicActivation(TopicActivationEvent{

				RequestID: requestID,

				TabID: tabID,

				Phase: topicActivationPhaseFailed,

				// keepOnlyVisibleTab errors can wrap snapshot/path details; the

				// event stays generic, the slog entry keeps the specifics.

				Error: "failed to switch the visible session",
			})

		}

		return

	}

	if emittedReady {

		a.finishTopicActivation(gen, requestID)

		a.scheduleTabMetaExtrasRefresh(tabID)

		return

	}

	// Preserve today's failure semantics: a failed build leaves the tab

	// visible with StartupErr and a failed/lease_blocked runtime phase; the

	// prune still happened (the surface switched), only the terminal event

	// differs.

	a.mu.RLock()

	tab = a.tabs[tabID]

	ready := tab != nil && tab.Ready && tab.Ctrl != nil

	startupErr, leaseHeld := "", false

	if tab != nil {

		startupErr = tab.StartupErr

		leaseHeld = tab.StartupErrLeaseHeld

	}

	a.mu.RUnlock()

	a.finishTopicActivation(gen, requestID)

	switch {

	case ready:

		a.emitTopicActivation(TopicActivationEvent{RequestID: requestID, TabID: tabID, Phase: topicActivationPhaseReady})

		// The activation just made this tab visible: refresh the expensive

		// meta fields off-lock and push them to the frontend.

		a.scheduleTabMetaExtrasRefresh(tabID)

	default:

		a.emitTopicActivation(TopicActivationEvent{

			RequestID: requestID,

			TabID: tabID,

			Phase: topicActivationPhaseFailed,

			Error: sanitizedTopicActivationError(startupErr, leaseHeld),
		})

	}

}

func (a *App) emitTopicActivationReadyIfCurrent(gen uint64, requestID, tabID string) bool {

	a.mu.RLock()

	tab := a.tabs[tabID]

	ok := a.ActivationGen == gen &&

		a.LatestActivationRequestID == requestID &&

		a.PendingActivationTabID == tabID &&

		tab != nil && tab.Ready && tab.Ctrl != nil

	a.mu.RUnlock()

	if !ok {

		return false

	}

	a.emitTopicActivation(TopicActivationEvent{RequestID: requestID, TabID: tabID, Phase: topicActivationPhaseReady})

	return true

}

func (a *App) scheduleTabMetaExtrasRefresh(tabID string) {

	a.mu.RLock()

	tab := a.tabs[tabID]

	a.mu.RUnlock()

	if tab == nil || !tab.MetaExtrasRefreshing.CompareAndSwap(false, true) {

		return

	}

	procutil.GoSafe("tab-meta-extras-refresh", func() {

		a.refreshTabMetaExtras(tab)

	}, a.panicSink)

}

func (a *App) refreshTabMetaExtras(tab *WorkspaceTab) {

	if tab == nil {

		return

	}

	defer tab.MetaExtrasRefreshing.Store(false)

	a.mu.RLock()

	if a.tabs[tab.ID] != tab {

		a.mu.RUnlock()

		return

	}

	root := tab.WorkspaceRoot

	model := tab.Model

	ctrl := tab.Ctrl

	snapshotModel, snapshotRoot := model, root

	a.mu.RUnlock()

	if root == "" {

		root, _ = os.Getwd()

	}

	gitBranch := ""

	if root != "" {

		gitBranch = workspaceGitBranch(root)

	}

	imageInputEnabled := false

	audioInputEnabled := false

	videoInputEnabled := false

	visionFallbackEnabled := false

	if cfg, err := a.loadConfigForVision(root); err == nil && cfg != nil {

		if model == "" {

			model = cfg.DefaultModel

		}

		if entry, ok := cfg.ResolveModel(model); ok {

			imageInputEnabled = config.EffectiveVision(entry)

			audioInputEnabled = config.EffectiveAudioInput(entry)

			videoInputEnabled = config.EffectiveVideoInput(entry)

		}

		visionFallbackEnabled = strings.TrimSpace(cfg.Agent.VisionModel) != ""

	}

	if snapshot, ok := ctrl.(interface{ ImageInputSnapshot() (bool, bool, bool) }); ok {

		if enabled, fallback, available := snapshot.ImageInputSnapshot(); available {

			imageInputEnabled, visionFallbackEnabled = enabled, fallback

		}

	}

	if snapshot, ok := ctrl.(interface{ AudioInputEnabled() bool }); ok {

		audioInputEnabled = snapshot.AudioInputEnabled()

	}

	if snapshot, ok := ctrl.(interface{ VideoInputEnabled() bool }); ok {

		videoInputEnabled = snapshot.VideoInputEnabled()

	}

	a.mu.Lock()

	if a.tabs[tab.ID] != tab || tab.Ctrl != ctrl || tab.Model != snapshotModel || tab.WorkspaceRoot != snapshotRoot {

		a.mu.Unlock()

		return

	}

	tab.MetaExtras.Store(&tabMetaExtras{

		WorkspaceRoot: root,

		Model: model,

		GitBranch: gitBranch,

		ImageInputEnabled: imageInputEnabled,

		AudioInputEnabled: audioInputEnabled,

		VideoInputEnabled: videoInputEnabled,

		VisionFallbackEnabled: visionFallbackEnabled,

		FetchedAt: time.Now(),
	})

	a.mu.Unlock()

	meta := a.MetaForTab(tab.ID)

	a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tab.ID, Meta: meta})

}

// startTopicActivityReapLoop arms the TTL watchdog. Ungated on purpose: the
// user accepted the visible change (stale spinners now clear after ~10-15min
// instead of spinning forever), and the idle cost is negligible — a gate here
// would only re-add the forever-spinner defect it fixes.
func (a *App) startTopicActivityReapLoop() {
	procutil.GoSafe("topicActivityReapLoop", func() {
		ticker := time.NewTicker(topicActivityReapTick)
		defer ticker.Stop()
		for now := range ticker.C {
			a.reapStaleTopicActivityStatus(now)
		}
	}, a.panicSink)
}

func (a *App) TrashTopic(topicID string) error {
	return markTopicArchiveForceable(friendlySessionFileError(a.trashTopic(topicID, false)))
}

// TrashTopicForce is the force-archive entry point used by the UI for a topic
// that could not be archived through the regular path (e.g. a session that
// failed to recover left its runtime lease held). It skips the active-work
// gate — a failed session has already Ctrl.Close()'d and is not running — so a
// blocked topic can still be trashed. tl1367 line 4: force is a real unlock —
// before the file moves, stale lease holders (leftover records from dead
// processes, records whose pid was reused by an unrelated program, this
// window's own zombie runtimes) are reclaimed through the same primitives as
// the task-456 takeover, so a stale-held archive completes in ONE call. A
// live holder running this application is real occupation: it is never
// grabbed silently — the removal guard still refuses and the refusal carries
// the holder identity (tl1367 line 1) for the localized "who holds it and how
// to close it" copy.
func (a *App) TrashTopicForce(topicID string) error {
	// tl1367-fix defect B: a self-held session whose tab is open in THIS window
	// is the exact shape "force" exists to clear — close the tab (canceling its
	// run, saving first) before the archive takes the global gates, so one
	// force click completes the archive instead of bouncing the user back with
	// "close that tab first". Must run BEFORE trashTopic's locks: closeTabRuntime
	// needs both the runtime-mutation barrier and sessionRemovalMu. A tab whose
	// work will not stop within the grace window detaches to the background
	// runtime; the terminal fallback below then cancels that runtime's turn
	// (the cost the force confirm copy announces).
	a.closeTopicTabsForForceArchive(topicID)
	err := friendlySessionFileError(a.trashTopic(topicID, true))
	// tl1404 终局兜底:强制归档仍被拒时,预算内进程级清场收尾——缺文件残留
	// 活体、holder unknown+save 锁长持、门禁热态、运行中 runtime、以及任何
	// 未知新根因,都必须在有限步骤内归档成功。唯一不升级的形态是真实占用
	// (活的、可指认的其它 Reasonix 进程,tl1367 line 1):它有明确的关闭路径,
	// 不是死局。
	if terminalFallbackEligible(err) {
		if terminalErr := a.terminalTopicArchive(topicID, err); terminalErr == nil {
			return nil
		}
	}
	if err != nil && sessionLeaseHolderIdentityMissing(err) {
		// tl1392 copy discipline: the user IS inside the force flow — a
		// refusal that still recommends force loops forever (the package-73
		// self-referential toast), and a bare restart promise over-delivers
		// when the boot restore re-acquires the session. Render the after-force
		// copy: what was swept, what still holds the session, and the steps
		// that exist (report the log / restart and archive before opening).
		// Deliberately NOT wrapped in topicArchiveForceableError: the frontend
		// must not re-offer the button the user just clicked.
		return &sessionLeaseHeldBusyAfterForceError{Cause: err}
	}
	return err
}

// closeTopicTabsForForceArchive closes this window's visible tabs bound to the
// topic ahead of a force archive, reusing the user-facing close policy
// (stop_and_close: snapshot save → cancel owned work → bounded wait → close).
// Detached background sessions are left to the existing self-lease reclaim
// paths; only tabs the user can SEE are closed here, because "force" from the
// UI means "this session I am looking at must go".
func (a *App) closeTopicTabsForForceArchive(topicID string) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return
	}
	a.mu.RLock()
	tabIDs := make([]string, 0, 4)
	for _, tab := range a.tabs {
		if tab != nil && tab.TopicID == topicID && strings.TrimSpace(tab.ID) != "" {
			tabIDs = append(tabIDs, tab.ID)
		}
	}
	a.mu.RUnlock()
	for _, id := range tabIDs {
		if err := a.CloseTabWithPolicy(id, "stop_and_close"); err != nil {
			slog.Info("desktop: force archive could not close a topic tab before archiving",
				"tab", id, "err", err)
		} else {
			slog.Info("desktop: force archive closed the topic's tab before archiving", "tab", id)
		}
	}
}

func (a *App) topicHasActiveRuntimeWork(topicID string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tabs := range []map[string]*WorkspaceTab{a.tabs, a.detachedSessions} {
		for _, tab := range tabs {
			if tab != nil && tab.TopicID == topicID && tab.HasActiveRuntimeWork() {
				return true
			}
		}
	}
	return false
}

// reclaimTopicSelfLeasesLocked releases session leases held by this process for
// the archive targets when the holding tab has no real runtime work. Force
// archive (TrashTopicForce) must succeed even when a session could not be
// closed through the normal path — e.g. a tab in a readOnly/failed-restore
// state that topicArchiveLeaseOwners cannot match — leaving its jsonl.lease.lock
// held by this process and blocking the removal guard. Releasing here is safe:
// it only touches leases whose owning tab reports no active work, so a genuinely
// in-use session is never stripped. Caller holds sessionRemovalMu; a.Mu is
// taken here.
func (a *App) reclaimTopicSelfLeasesLocked(topicID string, targets []topicTrashTarget) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, target := range targets {
		key := sessionRuntimeKey(target.sessionPath)
		if key == "" {
			continue
		}
		for _, tabs := range []map[string]*WorkspaceTab{a.tabs, a.detachedSessions} {
			for _, tab := range tabs {
				if tab == nil || tab.TopicID != topicID {
					continue
				}
				if tab.SessionLeaseRuntimeKey() != key {
					continue
				}
				if tab.HasActiveRuntimeWork() {
					continue // genuinely in use — protect
				}
				// No runtime activity: release the self-held lease so the
				// removal guard can acquire it. Only release on the exact key
				// so an unrelated rebuild's lease is untouched.
				tabReleaseSessionLeaseForKey(tab, key)
			}
		}
	}
}

// reclaimTopicStaleLeaseHolders is the tl1367 line-4 force-unlock half: force
// archive must actually clear stale lease holders, not merely skip the UI
// confirm. For every archive target whose recorded holder is provably stale —
// a leftover record from a dead process (zombie), a record whose pid was
// reused by an unrelated program, or this window's own leftover record — the
// stale identity is retired through agent.ClearStaleSessionLeaseInfo, the
// verify-free-then-remove primitive the task-456 takeover already uses: a
// live holder's OS lock is never touched. An in-process holder is released
// only in the provable-zombie form of the task-456 takeover sweep (bound the
// lease, no controller, no build in flight) — the form
// reclaimTopicSelfLeasesLocked cannot see because its holder tab carries a
// different or empty TopicID. A live holder running this application is REAL
// occupation: it is never grabbed silently — the ownership acquisition below
// still refuses and the caller's error keeps the holder identity (tl1367
// line 1). Caller holds sessionRemovalMu (same contract as
// reclaimTopicSelfLeasesLocked).
func (a *App) reclaimTopicStaleLeaseHolders(targets []topicTrashTarget) {
	for _, target := range targets {
		key := sessionRuntimeKey(target.sessionPath)
		if key == "" {
			continue
		}
		holder := a.inspectLocalLeaseHolder(target.sessionPath)
		switch holder.verdict {
		case leaseHolderSelf:
			if !holder.locked {
				// Leftover self record on a free lock: retire it like any stale
				// record so the archive starts against a clean identity.
				forceRetireStaleLeaseRecord(key, holder.info)
				continue
			}
			// The lock is held inside this process. reclaimTopicSelfLeasesLocked
			// already released no-work owners matched by topic; what remains is
			// the task-456 zombie form. Release exactly those provably dead
			// holders; a functional owner survives and the removal guard keeps
			// refusing (never a silent grab of a working runtime).
			a.releaseZombieSessionLeaseHoldersForKey(key, nil)
		case leaseHolderForeignDead, leaseHolderForeignReused:
			// Stale record forms: a dead holder, or a pid now owned by an
			// unrelated program (tl1367 line 3 verdict). ClearStaleSessionLeaseInfo
			// removes the record only while the OS lock is provably free, so a
			// live unidentified holder of the lock file itself is never touched.
			forceRetireStaleLeaseRecord(key, holder.info)
		case leaseHolderForeignLive:
			// Real occupation: a live process running this application holds the
			// session. Force reports who holds it and how to close it — the
			// refusal below carries the identity; nothing is cleared here.
		case leaseHolderNone:
			// tl1383: an absent or UNREADABLE holder record used to be invisible
			// to this sweep — force had no verdict to act on and the refusal
			// repeated forever (the 2026-11-04 holder_class=unknown pid=0
			// archive refusals). Both repairs stay provable-stale-only:
			// ClearStaleSessionLeaseInfo removes a record only while the OS
			// lock is free, and the zombie sweep releases only bound-lease
			// holders with no controller and no build in flight — a live holder
			// survives both untouched and the ownership acquisition below
			// refuses with the unidentified-holder copy.
			forceRetireStaleLeaseRecord(key, holder.info)
			a.releaseZombieSessionLeaseHoldersForKey(key, nil)
			// tl1392: the third refusal source no force lever could reach — an
			// IN-PROCESS orphan (a registry entry, or a live lease object with
			// no tab binding at all, whose disk record was already torn). The
			// tab/zombie sweeps above match holders through tabs; an unbound
			// orphan misses both, so "tear the disk record" succeeded while the
			// next acquire kept refusing (the package-73 force loop). The
			// sweep's own evidence discipline (identity missing/torn/pid-less
			// on disk) decides; a usable holder record is never touched.
			if cleared, sweepErr := agent.SweepOrphanInProcessSessionLease(key); sweepErr != nil {
				slog.Warn("desktop: force archive orphan sweep failed",
					"err", sweepErr)
			} else if cleared > 0 {
				slog.Info("desktop: force archive cleared an in-process orphan lease holder",
					"cleared", cleared)
			}
		}
	}
}

func (a *App) trashTopic(topicID string, force bool) (retErr error) {
	return a.trashTopicBounded(topicID, force, false, time.Time{})
}

// trashTopicBounded runs the full single-topic archive. terminal+deadline
// switch the gate policy (bounded wait instead of TryLock fail-fast) and the
// commit semantics (cancel running turns, guard-less trash, no refusal
// branches) — the tl1404 terminal fallback. The regular path passes
// terminal=false and keeps every behavior byte-identical.
func (a *App) trashTopicBounded(topicID string, force, terminal bool, deadline time.Time) (retErr error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return fmt.Errorf("topicID is required")
	}
	started := time.Now()
	trace := topicArchiveTrace{phase: "start"}
	defer func() {
		outcome := "ok"
		if retErr != nil {
			outcome = "failed"
		}
		slog.Debug("desktop: topic archive timing", "outcome", outcome, "phase", trace.phase,
			"total_ms", time.Since(started).Milliseconds(), "target_count", trace.targetCount, "runtime_count", trace.runtimeCount)
	}()
	fallback, changedDirs, err := a.commitTopicArchive(topicID, &trace, force, terminal, deadline)
	if err != nil {
		return err
	}
	a.finishTopicArchive(fallback, changedDirs, &trace)
	return nil
}

// finishTopicArchive runs the post-commit phases both the regular and the
// terminal archive path share (blank cleanup, fallback runtime, tree events).
func (a *App) finishTopicArchive(fallback fallbackRuntimeTarget, changedDirs []string, trace *topicArchiveTrace) {
	if fallback.workspaceRoot != "" {
		changedDirs = append(changedDirs, desktopSessionDir(fallback.workspaceRoot))
	} else if fallback.needs {
		changedDirs = append(changedDirs, desktopSessionDir(globalWorkspaceRoot()))
	}
	// Remove abandoned transient blanks before fallback construction registers
	// the project; otherwise reconciliation can promote a default-titled blank
	// into the topic registry and make it ineligible for cleanup.
	trace.phase = "discard_existing_blanks"
	a.discardUnusedTransientBlankSessions(changedDirs, "")
	if fallback.needs {
		trace.phase = "open_fallback"
		fallback.topicID = ""
		if err := a.openFallbackRuntime(fallback); err != nil {
			// Runtime construction errors can include provider configuration
			// details, so keep this recovery diagnostic value-free.
			slog.Warn("desktop: open fallback after topic archive failed")
		}
	}
	keepPath := ""
	a.mu.RLock()
	if tab := a.tabs[a.activeTabID]; tab != nil {
		keepPath = tab.SessionPath
	}
	a.mu.RUnlock()
	trace.phase = "discard_unused_blanks"
	a.discardUnusedTransientBlankSessions(changedDirs, keepPath)
	trace.phase = "notify"
	if len(changedDirs) > 0 {
		a.emitProjectTreeChangedForSessionDirs(changedDirs...)
	} else {
		a.emitProjectTreeMetadataChanged()
	}
}

// commitTopicArchive runs the single-topic archive: it takes the two global
// mutation gates, applies the active-work gate, scans the trash targets, then
// hands off to commitTopicArchiveTargets for the remaining phases. tl1240
// splits the gates/checks/scan from the per-topic core so the batch endpoint
// (topic_archive_batch.go) can hold the gates once and share one disk scan
// across the whole batch. Phase order matters: the active-work gate must reject
// before the scan's runtime-tabs merge touches live tab controllers (a
// readOnly/pending tab may not implement the full session API).
//
// The gates stay TryLock fail-fast on the regular path. The tl1404 terminal
// path (terminal=true) waits for them within the deadline instead — a fork or
// rebuild loop keeping the rebuild gate hot is a deadlock form, not a refusal
// form, and the terminal owns it. Deadline exceeded reports
// errTopicArchiveTerminalTimeout (honest failure, never forceable).
func (a *App) commitTopicArchive(topicID string, trace *topicArchiveTrace, force, terminal bool, deadline time.Time) (fallbackRuntimeTarget, []string, error) {
	trace.phase = "runtime_lock"
	releaseRuntime, ok := a.tryLockRuntimeMutation("trash-topic")
	for !ok && terminal && time.Now().Before(deadline) {
		time.Sleep(terminalArchiveGatePollInterval)
		releaseRuntime, ok = a.tryLockRuntimeMutation("trash-topic")
	}
	if !ok {
		if terminal {
			return fallbackRuntimeTarget{}, nil, errTopicArchiveTerminalTimeout
		}
		return fallbackRuntimeTarget{}, nil, errTopicArchiveBusy
	}
	defer releaseRuntime()
	trace.phase = "removal_lock"
	lockedRemoval := a.sessionRemovalMu.TryLock()
	for !lockedRemoval && terminal && time.Now().Before(deadline) {
		time.Sleep(terminalArchiveGatePollInterval)
		lockedRemoval = a.sessionRemovalMu.TryLock()
	}
	if !lockedRemoval {
		if terminal {
			return fallbackRuntimeTarget{}, nil, errTopicArchiveTerminalTimeout
		}
		return fallbackRuntimeTarget{}, nil, errTopicArchiveBusy
	}
	defer a.sessionRemovalMu.Unlock()
	trace.phase = "active_work_check"
	if !force && a.topicHasActiveRuntimeWork(topicID) {
		return fallbackRuntimeTarget{}, nil, errTopicHasActiveWork
	}
	trace.phase = "target_scan"
	targets, err := a.topicTrashTargets(topicID)
	if err != nil {
		return fallbackRuntimeTarget{}, nil, err
	}
	return a.commitTopicArchiveTargets(topicID, targets, trace, force, terminal)
}

// commitTopicArchiveTargets runs the post-scan phases of the topic archive
// assuming both global mutation gates (runtime rebuild/admission +
// sessionRemovalMu) are already held by the caller and the topic has already
// passed its active-work gate. targets comes from the caller's target scan; a
// nil/empty slice behaves like the single path with no matches. force is only
// set by the single-topic force entry point — the batch endpoint is regular
// archive only, so a topic that needs force stays a per-topic action.
// terminal (tl1404) additionally swaps every remaining refusal for a
// clear-down: running turns are canceled, an untakeable removal guard
// degrades to a guard-less trash, and residue is torn instead of protected.
func (a *App) commitTopicArchiveTargets(topicID string, targets []topicTrashTarget, trace *topicArchiveTrace, force, terminal bool) (fallbackRuntimeTarget, []string, error) {
	trace.phase = "force_reclaim_self_lease"
	if force {
		a.reclaimTopicSelfLeasesLocked(topicID, targets)
		// tl1367 line 4: force is a real unlock — stale holders (dead pid,
		// reused pid, self leftover/zombie) are reclaimed before the ownership
		// acquisition so the archive completes in one call; a live foreign
		// holder is left untouched and still refuses with its identity.
		a.reclaimTopicStaleLeaseHolders(targets)
	}
	trace.targetCount = len(targets)
	changedDirs := make([]string, 0, len(targets))
	for _, target := range targets {
		changedDirs = append(changedDirs, target.dir)
	}
	trace.phase = "snapshot"
	removed := a.captureTopicRuntimeBindings(topicID)
	trace.runtimeCount = len(removed)
	if err := a.snapshotTopicRuntimeBindings(removed, terminal); err != nil {
		return fallbackRuntimeTarget{}, nil, err
	}
	trace.phase = "acquire_removal_ownership"
	ownership, err := acquireTopicArchiveOwnership(a, targets, removed, terminal)
	if err != nil {
		return fallbackRuntimeTarget{}, nil, err
	}
	defer ownership.release()
	trace.phase = "mark_cleanup_pending"
	rollbackMarkers, err := markTopicArchiveCleanupPending(topicID, targets)
	if err != nil {
		ownership.rollback()
		return fallbackRuntimeTarget{}, nil, err
	}
	trace.phase = "detach_runtimes"
	fallback, unchanged := a.removeTopicRuntimeBindingsIfUnchanged(topicID, removed)
	if !unchanged {
		rollbackMarkers()
		ownership.rollback()
		return fallbackRuntimeTarget{}, nil, errTopicArchiveBusy
	}
	a.finalizeRemovedTopicRuntimes(removed)
	destroyBegun := false
	closedRemoved := map[control.SessionAPI]bool{}
	defer func() {
		if destroyBegun {
			a.closeRemainingRemovedSessionRuntimesAfterDestroyAdmissionHeld(removed, closedRemoved)
		} else {
			a.closeRemainingRemovedSessionRuntimesAdmissionHeld(removed, closedRemoved)
		}
	}()
	trace.phase = "teardown"
	destroyBatches := make([][]control.SessionDestroyHandle, len(targets))
	for i, target := range targets {
		destroys := a.destroyHandlesForSession(target.dir, target.sessionPath, removed)
		destroyBatches[i] = destroys
		destroyBegun = destroyBegun || len(destroys) > 0
	}
	timedOutTargets := waitDestroyHandleBatches(destroyBatches)
	for i, target := range targets {
		destroys := destroyBatches[i]
		a.closeRemovedSessionRuntimesForSessionAfterDestroyAdmissionHeld(removed, target.dir, target.sessionPath, closedRemoved)
		a.removeSessionCatalogPath(target.sessionPath, "topic_archived")
		if timedOutTargets[i] {
			guard := ownership.take(target.sessionPath)
			go a.delayedDesktopTopicTrash(target.dir, target.sessionPath, target.key, guard, destroys)
			continue
		}
		trace.phase = "move_artifacts"
		var err error
		if hook := topicArchiveCleanupHookForTest; hook != nil {
			err = hook()
		}
		// Take the guard only when it will actually be used: on a pre-trash
		// failure the guard must stay in the batch so the deferred
		// ownership.release() retires its locks (a taken-and-dropped guard
		// would wedge the session's locks until restart).
		if err == nil {
			guard := ownership.take(target.sessionPath)
			if sessionTrashTargetFileMissing(target.sessionPath) {
				// tl1383: the transcript is gone — nothing to protect or move.
				// Release any converted guard (its lock files are pure residue
				// for a missing file), settle the cleanup-pending marker so
				// startup reconciliation does not re-run, and let the topic
				// metadata deletion below retire the sidebar entry.
				if guard != nil {
					if relErr := guard.RemoveSidecarsAndRelease(); relErr != nil {
						slog.Warn("desktop: topic archive could not retire the guard sidecars of a missing session file", "err", relErr)
					}
					guard = nil
				}
				// tl1404: a vanished transcript still leaves session-owned
				// residue on disk (meta/event sidecars, lock and identity
				// files — and possibly an in-process orphan lease this path
				// can only clear through the evidence-gated sweep). Tearing it
				// here is what turns the old fake-success into a real one.
				if cleared, sweepErr := agent.SweepOrphanInProcessSessionLease(target.key); sweepErr != nil {
					slog.Warn("desktop: topic archive orphan sweep failed for a missing session file", "err", sweepErr)
				} else if cleared > 0 {
					slog.Info("desktop: topic archive cleared an in-process orphan lease holder of a missing session file",
						"cleared", cleared)
				}
				removeSessionOwnedResidue(target.sessionPath, target.key)
				err = agent.ClearCleanupPending(target.sessionPath)
			} else if guard == nil && terminal {
				// tl1404 terminal: the guard could not be taken even after the
				// in-process clear-down — trash without it (the unique-bucket
				// flow), tearing whatever lock/identity residue remains.
				err = trashSessionArtifactsTerminal(target.dir, target.sessionPath, target.key)
			} else {
				err = trashSessionArtifactsWithGuard(target.dir, target.sessionPath, target.key, guard)
			}
		}
		finishDestroyHandles(destroys)
		if err != nil {
			// Cleanup-pending is the durable commit point. Once bindings have
			// detached, report the archive as accepted and let startup
			// reconciliation finish any filesystem operation that could not.
			slog.Warn("desktop: topic archive cleanup remains pending")
		}
	}
	trace.phase = "delete_topic_metadata"
	// tl1429b: a first deleteTopic attempt can lose a metadata file lock to a
	// concurrent sidebar/catalog refresh; the loser left the topic sitting in
	// the sidebar until the user archived again (or restarted). One immediate
	// retry settles the transient contention in-place; a real failure still
	// keeps the metadata-pending marker for the startup reconcile.
	if err := a.deleteTopic(topicID); err != nil {
		if retryErr := a.deleteTopic(topicID); retryErr != nil {
			slog.Warn("desktop: topic archive metadata cleanup remains pending")
			// tl1429b-2: the startup metadata reconcile only runs at the NEXT
			// launch, so the topic sat in the sidebar until the user archived
			// again (the package-79 residual). Settle it in-process: a bounded
			// background retry chain (each success also clears the marker and
			// emits the tree event). Permanent failure keeps the marker for the
			// startup reconcile backstop — same semantics as before, just with
			// a same-session convergence window instead of restart-or-rearchive.
			go a.settleTopicArchiveMetadataDelete(topicID)
		} else if clearErr := clearTopicArchiveMetadataPending(topicID); clearErr != nil {
			slog.Warn("desktop: topic archive metadata marker cleanup remains pending")
		}
	} else if err := clearTopicArchiveMetadataPending(topicID); err != nil {
		slog.Warn("desktop: topic archive metadata marker cleanup remains pending")
	}
	return fallback, changedDirs, nil
}

// settleTopicArchiveMetadataDelete retries the failed topic-metadata delete on
// a bounded backoff until it converges or the attempts run out. deleteTopic
// already emits the sidebar tree event on success, so the entry disappears
// without any user action. The metadata-pending marker is only cleared here
// when the delete truly succeeded; a permanent failure leaves it for the
// startup reconcile (pre-existing backstop).
func (a *App) settleTopicArchiveMetadataDelete(topicID string) {
	a.settleTopicArchiveMetadataDeleteWith(a.deleteTopic, topicID)
}

func (a *App) settleTopicArchiveMetadataDeleteWith(delete func(string) error, topicID string) {
	if retryTopicMetadataDeleteUntilSettled(delete, topicID, topicArchiveMetadataDeleteSettleAttempts, topicArchiveMetadataDeleteSettleInterval) {
		if err := clearTopicArchiveMetadataPending(topicID); err != nil {
			slog.Warn("desktop: topic archive metadata marker cleanup remains pending")
		}
		slog.Info("desktop: topic archive metadata delete settled after the in-process retry chain",
			"topic_base", topicID)
	}
}

func (a *App) topicTrashTargets(topicID string) ([]topicTrashTarget, error) {
	targets, err := a.topicTrashTargetsFromDirIndexes(topicID, topicSessionIndexForDir)
	if err != nil {
		return nil, err
	}
	return a.appendTopicRuntimeTrashTargets(topicID, targets)
}

// topicTrashTargetsFromDirIndexes resolves a topic's on-disk trash targets
// using the given per-directory index getter. The single-topic path passes
// topicSessionIndexForDir directly (index built per dir, cached by signature as
// before); the batch path passes a memoized getter so the whole batch pays one
// disk pass per directory instead of one per topic (tl1240). Runtime tab
// bindings are NOT consulted here — the caller layers
// appendTopicRuntimeTrashTargets after its active-work gate, because the
// runtime merge dereferences live tab controllers that a gated-off topic must
// never touch.
func (a *App) topicTrashTargetsFromDirIndexes(topicID string, dirIndex func(dir string) (topicSessionDirIndex, error)) ([]topicTrashTarget, error) {
	topicID = strings.TrimSpace(topicID)
	var targets []topicTrashTarget
	seen := map[string]bool{}
	addTarget := func(dir, path string) error {
		sessionPath, key, err := validateSessionPath(dir, path)
		if err != nil {
			return err
		}
		// tl1429c: dedup by the session's canonical identity, not the raw
		// spelling. The same physical file routinely enters the scan under two
		// spellings (an on-disk dir listing vs a stored tab/roster path from an
		// era when slugs preserved case) — the 2026-11-06 17:46 incident: the
		// archive acquired the removal guard for spelling A, then refused
		// ITSELF on spelling B (holder=self_lock kind=removal_guard) and the
		// heal correctly left the in-flight guard alone. The lock layer works
		// on canonical paths, so target identity must too.
		id := sessionRuntimeKey(sessionPath)
		if id == "" {
			id = dir + "\x00" + sessionPath
		}
		if seen[id] {
			return nil
		}
		seen[id] = true
		if err := validateSessionTrashTarget(dir, sessionPath, key); err != nil {
			return err
		}
		targets = append(targets, topicTrashTarget{dir: dir, sessionPath: sessionPath, key: key})
		return nil
	}
	for _, dir := range a.knownSessionDirs() {
		index, err := dirIndex(dir)
		if err != nil {
			return nil, err
		}
		for _, match := range index.byTopic[topicID] {
			if !agent.IsCleanupPending(match.path) {
				if err := addTarget(dir, match.path); err != nil {
					return nil, err
				}
			}
		}
		// tl1404: the dir index only lists transcripts present on disk, so a
		// session whose transcript vanished (the tl1363 zombie-entry family's
		// no-tab form) used to escape the scan entirely — the archive
		// fake-succeeded on such topics (metadata deleted) while its orphan
		// lease/lock residue stayed alive and wedged the path forever. The
		// meta sidecar is the only disk trace tying a lost transcript to its
		// topic: supplement the scan with a meta pass so missing-file targets
		// reach the residue-teardown chain. The shared index stays untouched
		// (heartbeat and tree consumers keep their own semantics).
		if err := topic.AppendMissingFileTrashTargets(topicID, dir, seen, addTarget); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

// appendTopicRuntimeTrashTargets merges the topic's live tab bindings into the
// target set. It reads App state, so callers hold the global mutation gates.
func (a *App) appendTopicRuntimeTrashTargets(topicID string, targets []topicTrashTarget) ([]topicTrashTarget, error) {
	topicID = strings.TrimSpace(topicID)
	// tl1429c: the merge dedups by canonical session identity (same key the
	// scan layer uses), so a runtime binding spelled differently from the disk
	// listing (legacy case-preserving tab paths) merges into the existing
	// target instead of adding a second acquire for the same file.
	seen := map[string]bool{}
	for _, target := range targets {
		id := sessionRuntimeKey(target.sessionPath)
		if id == "" {
			id = target.dir + "\x00" + target.sessionPath
		}
		seen[id] = true
	}
	addTarget := func(dir, path string) ([]topicTrashTarget, error) {
		sessionPath, key, err := validateSessionPath(dir, path)
		if err != nil {
			return targets, err
		}
		id := sessionRuntimeKey(sessionPath)
		if id == "" {
			id = dir + "\x00" + sessionPath
		}
		if seen[id] {
			return targets, nil
		}
		seen[id] = true
		if err := validateSessionTrashTarget(dir, sessionPath, key); err != nil {
			return targets, err
		}
		return append(targets, topicTrashTarget{dir: dir, sessionPath: sessionPath, key: key}), nil
	}
	a.mu.RLock()
	var runtimeTargets []struct{ dir, path string }
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || tab.TopicID != topicID {
			continue
		}
		if path := canonicalTabSessionPath(tabCurrentSessionPath(tab)); path != "" {
			dir := tabSessionDir(tab)
			if filepath.IsAbs(path) {
				dir = filepath.Dir(path)
			}
			runtimeTargets = append(runtimeTargets, struct{ dir, path string }{dir: dir, path: path})
		}
	}
	a.mu.RUnlock()
	var err error
	for _, target := range runtimeTargets {
		targets, err = addTarget(target.dir, target.path)
		if err != nil {
			return targets, err
		}
	}
	return targets, nil
}

func (a *App) discardUnusedTransientBlankSessions(dirs []string, keepPath string) {
	// Forced legacy repair promotes indexed sidecars under this same lock. Hold
	// it through classification, deletion, and scoped registry cleanup so a
	// concurrent reconcile cannot reinsert a zero-byte ghost after we sweep it.
	legacyMigrationMu.Lock()
	defer legacyMigrationMu.Unlock()

	keepPath = canonicalTabSessionPath(strings.TrimSpace(keepPath))
	kept := map[string]bool{}
	if keepPath != "" {
		kept[keepPath] = true
	}
	if a != nil {
		a.mu.RLock()
		for _, tabs := range []map[string]*WorkspaceTab{a.tabs, a.detachedSessions} {
			for _, tab := range tabs {
				if tab == nil {
					continue
				}
				if path := canonicalTabSessionPath(strings.TrimSpace(tab.SessionPath)); path != "" {
					kept[path] = true
				}
			}
		}
		a.mu.RUnlock()
	}
	siblingDirs := append([]string(nil), dirs...)
	if a != nil {
		siblingDirs = append(siblingDirs, a.knownSessionDirs()...)
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(dir, "..") {
			continue
		}
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if entry.IsDir() || !store.IsSessionTranscriptName(name) {
				continue
			}
			path := filepath.Join(dir, name)
			if kept[canonicalTabSessionPath(path)] {
				continue
			}
			if !unusedTransientBlankSession(dir, path) {
				continue
			}
			meta, hasMeta, _ := agent.LoadBranchMeta(path)
			removed := discardTransientBlankSessionArtifacts(path)
			if removed && hasMeta && !transientTopicHasSibling(siblingDirs, path, meta) {
				cleanupTransientBlankTopicRegistration(meta)
			}
			if removed && a != nil {
				a.removeSessionCatalogPath(path, "transient_blank_discarded")
			}
		}
	}
}

// BatchTrashTopics archives several topics under one acquisition of the global
// mutation gates. Per-topic failures are isolated: a topic that fails before
// its durable commit point (cleanup-pending) is reported in Items and the batch
// continues with the remaining topics — the single-topic path's rollback rules
// apply unchanged per topic. A fully-busy acquisition declines the whole batch
// with errTopicArchiveBusy, same as the single-topic endpoint.
func (a *App) BatchTrashTopics(topicIDs []string) (desktopBatchTopicArchiveResult, error) {
	ordered := normalizedBatchTopicIDs(topicIDs)
	if len(ordered) == 0 {
		return desktopBatchTopicArchiveResult{}, fmt.Errorf("topicIDs is required")
	}
	started := time.Now()
	result := desktopBatchTopicArchiveResult{Items: make([]desktopBatchTopicArchiveItem, 0, len(ordered))}
	trace := topicArchiveTrace{phase: "start"}
	defer func() {
		slog.Debug("desktop: batch topic archive timing", "phase", trace.phase,
			"total_ms", time.Since(started).Milliseconds(), "requested", len(ordered),
			"succeeded", result.Succeeded, "failed", result.Failed,
			"target_count", trace.targetCount, "runtime_count", trace.runtimeCount)
	}()
	trace.phase = "runtime_lock"
	releaseRuntime, ok := a.tryLockRuntimeMutation("batch-trash-topics")
	if !ok {
		return result, errTopicArchiveBusy
	}
	defer releaseRuntime()
	trace.phase = "removal_lock"
	if !a.sessionRemovalMu.TryLock() {
		return result, errTopicArchiveBusy
	}
	defer a.sessionRemovalMu.Unlock()
	// Per-topic active-work gate FIRST, before any scan: the runtime part of
	// the scan dereferences live tab controllers, and a gated-off topic must
	// never be touched (same phase order as the single-topic path).
	trace.phase = "active_work_check"
	survivors := make([]string, 0, len(ordered))
	for _, topicID := range ordered {
		if a.topicHasActiveRuntimeWork(topicID) {
			result.Failed++
			result.Items = append(result.Items, batchTopicArchiveFailureItem(topicID, errTopicHasActiveWork))
			continue
		}
		survivors = append(survivors, topicID)
	}
	if len(survivors) == 0 {
		return result, nil
	}
	// Merged target scan: one pass over the session directories for all
	// surviving topics; runtime tab bindings merge per topic afterwards.
	trace.phase = "target_scan"
	index := memoizedTopicSessionDirIndex()
	targetsByTopic := make(map[string][]topicTrashTarget, len(survivors))
	for _, topicID := range survivors {
		targets, err := a.topicTrashTargetsFromDirIndexes(topicID, index)
		if err != nil {
			result.Failed++
			result.Items = append(result.Items, batchTopicArchiveFailureItem(topicID, err))
			continue
		}
		targets, err = a.appendTopicRuntimeTrashTargets(topicID, targets)
		if err != nil {
			result.Failed++
			result.Items = append(result.Items, batchTopicArchiveFailureItem(topicID, err))
			continue
		}
		targetsByTopic[topicID] = targets
	}
	batchChangedDirs := map[string]bool{}
	var batchFallback fallbackRuntimeTarget
	for _, topicID := range survivors {
		item := desktopBatchTopicArchiveItem{TopicID: topicID}
		// Topics already reported as failed by the active-work gate or the
		// scan have no entry here — their failure item is already appended.
		targets, ok := targetsByTopic[topicID]
		if !ok {
			continue
		}
		topicTrace := topicArchiveTrace{phase: "start"}
		fallback, changedDirs, err := a.commitTopicArchiveTargets(topicID, targets, &topicTrace, false, false)
		trace.targetCount += topicTrace.targetCount
		trace.runtimeCount += topicTrace.runtimeCount
		trace.phase = topicTrace.phase
		if err != nil {
			result.Failed++
			result.Items = append(result.Items, batchTopicArchiveFailureItem(topicID, err))
			continue
		}
		item.OK = true
		result.Succeeded++
		for _, dir := range changedDirs {
			batchChangedDirs[dir] = true
		}
		// Mirror the single-path tail: every fallback workspace whose sessions
		// were removed joins the sweep set; the last fallback that actually
		// emptied the tab strip decides the fallback runtime target.
		if fallback.workspaceRoot != "" {
			batchChangedDirs[desktopSessionDir(fallback.workspaceRoot)] = true
		}
		if fallback.needs {
			batchFallback = fallback
		}
		result.Items = append(result.Items, item)
	}
	if result.Succeeded == 0 {
		// Nothing changed — stay silent like the single path, which never
		// reaches its notify tail after a failure.
		return result, nil
	}
	if batchFallback.needs && batchFallback.workspaceRoot == "" {
		batchChangedDirs[desktopSessionDir(globalWorkspaceRoot())] = true
	}
	changedDirs := make([]string, 0, len(batchChangedDirs))
	for dir := range batchChangedDirs {
		changedDirs = append(changedDirs, dir)
	}
	// Remove abandoned transient blanks before fallback construction registers
	// the project (same ordering rationale as the single-topic path).
	trace.phase = "discard_existing_blanks"
	a.discardUnusedTransientBlankSessions(changedDirs, "")
	if batchFallback.needs {
		trace.phase = "open_fallback"
		batchFallback.topicID = ""
		if err := a.openFallbackRuntime(batchFallback); err != nil {
			// Runtime construction errors can include provider configuration
			// details, so keep this recovery diagnostic value-free.
			slog.Warn("desktop: open fallback after batch topic archive failed")
		}
	}
	keepPath := ""
	a.mu.RLock()
	if tab := a.tabs[a.activeTabID]; tab != nil {
		keepPath = tab.SessionPath
	}
	a.mu.RUnlock()
	trace.phase = "discard_unused_blanks"
	a.discardUnusedTransientBlankSessions(changedDirs, keepPath)
	trace.phase = "notify"
	if len(changedDirs) > 0 {
		a.emitProjectTreeChangedForSessionDirs(changedDirs...)
	} else {
		a.emitProjectTreeMetadataChanged()
	}
	result.TotalMs = time.Since(started).Milliseconds()
	return result, nil
}

// reconcileTopicArchiveMetadataPending converges the topic-archive metadata
// markers at startup (app_tabs.go). tl1429b-2: the per-target trash now runs
// under a.sessionRemovalMu (bounded wait, skip-on-busy) — same discipline as
// reconcileDesktopCleanupPending: an unserialized trash here raced in-flight
// removal guards and double-trashed sessions. A target that stays busy is
// left marked; the next startup retries.
func (a *App) reconcileTopicArchiveMetadataPending() error {
	pending, err := listTopicArchiveMetadataPending()
	if err != nil {
		return err
	}
	var errs []error
	for _, item := range pending {
		itemFailed := false
		for _, target := range item.Sessions {
			sessionPath, key, err := validateSessionPath(target.Dir, target.SessionPath)
			if err == nil {
				err = agent.MarkCleanupPending(sessionPath, "delete")
			}
			if err == nil {
				if !a.lockSessionRemovalMuBounded() {
					err = fmt.Errorf("session removal flows hold the mutex; retry at the next startup")
				} else {
					err = reconcileDesktopTrashSessionArtifacts(target.Dir, sessionPath, key)
					a.sessionRemovalMu.Unlock()
				}
			}
			if err != nil {
				errs = append(errs, err)
				itemFailed = true
			}
		}
		if err := a.deleteTopic(item.TopicID); err != nil {
			errs = append(errs, err)
			itemFailed = true
		}
		if itemFailed {
			continue
		}
		if err := clearTopicArchiveMetadataPending(item.TopicID); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// delayedDesktopTopicTrash is the destroy-timeout completion of a topic
// archive: it waits for the runtime teardowns to settle, then trashes the
// session artifacts under the guard the archive handed over. tl1429b-2: the
// trash itself takes a.sessionRemovalMu. The goroutine can hold its removal
// guard for an unbounded teardown wait, and without the mutex every later
// guard acquirer for this session (a boot-time cleanup-pending reconcile, a
// user's next archive) used to be refused by this LIVE handle and heal past
// it by evicting the guard — two destructive flows on one session. With the
// mutex, later flows serialize behind this trash (or honestly report busy);
// the in-flight guard stays exactly that. The wait happens BEFORE the mutex
// so a slow teardown never blocks the removal flows.
func (a *App) delayedDesktopTopicTrash(dir, sessionPath, key string, guard *agent.SessionRemovalGuard, destroys []control.SessionDestroyHandle) {
	waitAllDestroyHandles(destroys)
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	if err := trashSessionArtifactsWithGuard(dir, sessionPath, key, guard); err != nil {
		slog.Warn("desktop: delayed topic archive cleanup remains pending")
	}
	finishDestroyHandles(destroys)
}

func (a *App) captureTopicRuntimeBindings(topicID string) []removedSessionRuntime {
	a.mu.RLock()
	defer a.mu.RUnlock()
	var captured []removedSessionRuntime
	for _, tabs := range []map[string]*WorkspaceTab{a.tabs, a.detachedSessions} {
		for _, tab := range tabs {
			if tab == nil || tab.TopicID != topicID {
				continue
			}
			item := removedRuntimeFromTab(tab, tabRuntimeSessionDir(tab), canonicalTabSessionPath(tabCurrentSessionPath(tab)))
			item.FailedStartup = a.suppressTabStartupRestoreLocked(tab)
			captured = append(captured, item)
		}
	}
	return captured
}

// snapshotTopicRuntimeBindings keeps bindings usable until every writable
// controller snapshots. The caller owns runtime admission, blocking new turns.
// The tl1404 terminal mode never refuses: a running turn is canceled (the
// lost-turn cost the force confirm copy announces, logged here with the who)
// and the save-before-remove snapshot courtesy is skipped — the session is
// being discarded, and a wedged runtime must not wedge the archive.
func (a *App) snapshotTopicRuntimeBindings(captured []removedSessionRuntime, terminal bool) error {
	for _, item := range captured {
		if item.Ctrl == nil || item.ReadOnly {
			continue
		}
		if terminal {
			if item.Ctrl.Running() {
				item.Ctrl.Cancel()
				slog.Warn("desktop: terminal archive canceled a running turn",
					"session_base", filepath.Base(item.SessionPath))
			}
			continue
		}
		if item.Ctrl.Running() {
			return errTopicHasActiveWork
		}
		if err := item.Ctrl.Snapshot(); err != nil {
			if item.FailedStartup && failedStartupSnapshotError(err) {
				slog.Warn("desktop: skipping unavailable failed runtime snapshot before removing topic")
				continue
			}
			if !errors.Is(err, agent.ErrSessionSnapshotConflict) {
				return err
			}
			kind, _ := agent.SnapshotConflictKind(err)
			slog.Warn("desktop: skipping stale runtime snapshot before removing topic", "conflict_kind", kind)
		}
	}
	return nil
}

func (a *App) topicRuntimeBindingsMatchLocked(tabs map[string]*WorkspaceTab, topicID string, expected map[*WorkspaceTab]removedSessionRuntime) (int, bool) {
	matched := 0
	for _, tab := range tabs {
		if tab == nil || tab.TopicID != topicID {
			continue
		}
		item, ok := expected[tab]
		if !ok || tab.Ctrl != item.Ctrl || tabRuntimeSessionDir(tab) != item.SessionDir ||
			canonicalTabSessionPath(tabCurrentSessionPath(tab)) != item.SessionPath ||
			a.suppressTabStartupRestoreLocked(tab) != item.FailedStartup {
			return 0, false
		}
		matched++
	}
	return matched, true
}

// removeTopicRuntimeBindingsIfUnchanged commits only when the captured runtime
// generation still matches, so stale completion cannot remove a rebound tab.
func (a *App) removeTopicRuntimeBindingsIfUnchanged(topicID string, captured []removedSessionRuntime) (fallbackRuntimeTarget, bool) {
	expected := make(map[*WorkspaceTab]removedSessionRuntime, len(captured))
	for _, item := range captured {
		expected[item.Tab] = item
	}
	a.mu.Lock()
	visible, visibleOK := a.topicRuntimeBindingsMatchLocked(a.tabs, topicID, expected)
	detached, detachedOK := a.topicRuntimeBindingsMatchLocked(a.detachedSessions, topicID, expected)
	if !visibleOK || !detachedOK || visible+detached != len(captured) {
		a.mu.Unlock()
		return fallbackRuntimeTarget{}, false
	}
	var fallback fallbackRuntimeTarget
	fallbackSet := false
	for id, tab := range a.tabs {
		if _, ok := expected[tab]; !ok {
			continue
		}
		if !fallbackSet {
			fallback = fallbackRuntimeTarget{scope: tab.Scope, workspaceRoot: tab.WorkspaceRoot}
			fallbackSet = true
		}
		a.markTabRemovedLocked(tab)
		delete(a.tabs, id)
		a.removeTabOrderLocked(id)
		if a.activeTabID == id {
			a.activeTabID = ""
		}
	}
	for key, tab := range a.detachedSessions {
		if _, ok := expected[tab]; !ok {
			continue
		}
		if !fallbackSet {
			fallback = fallbackRuntimeTarget{scope: tab.Scope, workspaceRoot: tab.WorkspaceRoot}
			fallbackSet = true
		}
		a.markTabRemovedLocked(tab)
		delete(a.detachedSessions, key)
	}
	if a.activeTabID == "" && len(a.tabOrder) > 0 {
		a.activeTabID = a.tabOrder[0]
	}
	fallback.needs = len(captured) > 0 && len(a.tabs) == 0
	dir, entries, activeID, version := a.saveTabsCollectLocked()
	a.mu.Unlock()
	a.saveTabsWrite(dir, entries, activeID, version)
	return fallback, true
}

func (a *App) finalizeRemovedTopicRuntimes(removed []removedSessionRuntime) {
	for _, item := range removed {
		if item.Sink != nil {
			item.Sink.ClearContext()
		}
		if item.Ctrl == nil || item.ReadOnly {
			continue
		}
		item.Ctrl.SetSessionPath("")
		a.quiesceTabAutosave(item.Tab)
	}
}

func (a *App) tryLockRuntimeMutation(operation string) (func(), bool) {
	if hook := a.runtimeMutationBeforeLockHook; hook != nil {
		hook(operation)
	}
	if !a.runtimeRebuildMu.TryLock() {
		return nil, false
	}
	if !a.runtimeAdmissionMu.TryLock() {
		a.runtimeRebuildMu.Unlock()
		return nil, false
	}
	return func() {
		a.runtimeAdmissionMu.Unlock()
		a.runtimeRebuildMu.Unlock()
	}, true
}

// terminalTopicArchive is the final rung of the archive ladder: a bounded
// chain of terminal-mode archive attempts until the budget runs out. Each
// destructive step inside logs who/why/what (see the call sites); this entry
// logs the WHO (pid+topic), the WHY (the refusing class), and the outcome.
func (a *App) terminalTopicArchive(topicID string, cause error) error {
	terminalArchiveFallbackRuns.Add(1)
	started := time.Now()
	deadline := started.Add(terminalArchiveBudget)
	slog.Warn("desktop: topic archive entering terminal fallback",
		"topic", topicID, "pid", os.Getpid(),
		"reason", terminalFallbackReason(cause),
		"budget_ms", terminalArchiveBudget.Milliseconds())
	var lastErr error
	for attempt := 0; attempt == 0 || time.Now().Before(deadline); attempt++ {
		if attempt > 0 {
			time.Sleep(terminalArchiveGatePollInterval)
		}
		err := a.trashTopicBounded(topicID, true, true, deadline)
		if err == nil {
			slog.Warn("desktop: topic archive terminal fallback completed",
				"topic", topicID, "pid", os.Getpid(),
				"attempts", attempt+1, "elapsed_ms", time.Since(started).Milliseconds())
			return nil
		}
		lastErr = err
		if errors.Is(err, errTopicArchiveTerminalTimeout) || errors.Is(err, errTopicArchiveExternalHolder) {
			// The budget is gone, or the holder is provably outside this
			// process — neither frees up inside the budget; retrying burns the
			// user's time for nothing.
			break
		}
	}
	slog.Error("desktop: topic archive terminal fallback exhausted its budget",
		"topic", topicID, "pid", os.Getpid(),
		"reason", terminalFallbackReason(lastErr), "last_error", lastErr.Error())
	return lastErr
}

// forceReleaseTopicTabLeases releases the session lease of every in-process
// tab (visible or detached) holding key, regardless of runtime activity.
// Terminal-archive-only: the ordinary sweep protects active work; the
// terminal has already canceled it (snapshot stage) and the user accepted the
// lost-turn cost in the force confirm copy. Caller holds the archive gates
// (same locking shape as reclaimTopicSelfLeasesLocked).
func (a *App) forceReleaseTopicTabLeases(key string) {
	a.mu.Lock()
	released := 0
	for _, tabs := range []map[string]*WorkspaceTab{a.tabs, a.detachedSessions} {
		for _, tab := range tabs {
			if tab == nil || tab.SessionLeaseRuntimeKey() != key {
				continue
			}
			tabReleaseSessionLeaseForKey(tab, key)
			released++
		}
	}
	a.mu.Unlock()
	if released > 0 {
		slog.Warn("desktop: terminal archive released in-process tab lease holders",
			"key_holders_released", released)
	}
}

// terminalArchiveOwnershipReclaim tears down THIS process's lease state for
// one target before a guard retry: tab-bound leases first (unbinding the
// tab), then whatever remains registered at the agent layer (unbound objects,
// owner entries, identity records, lock files). Both halves leave slog trails.
func (a *App) terminalArchiveOwnershipReclaim(key string) {
	a.forceReleaseTopicTabLeases(key)
	if agent.ForceReleaseInProcessSessionLease(key) {
		slog.Warn("desktop: terminal archive force-released the session's in-process lease state",
			"session_base", filepath.Base(key))
	}
}

// terminalArchiveGuardAfterReclaim is the single arbitration point of the
// terminal ownership path: clear this process's lease state for the key, take
// one guard retry, and decide what a still-failing guard means.
//
//   - guard taken            → (guard, nil)
//   - bypassable refusal     → (nil, nil): the OS lease lock is FREE (only
//     the save lock is contested — a wedged saver or a foreign save handle);
//     the trash step proceeds unguarded, tearing whatever residue remains.
//   - non-bypassable refusal → (nil, err): the OS lease lock is still held
//     with no in-process state left to release — a live EXTERNAL holder the
//     terminal must never grab (tl1367 line 1; the identity record may be
//     torn, so the lock itself is the arbiter). The original refusal is
//     wrapped in errTopicArchiveExternalHolder so the retry loop stops
//     immediately while the whole error chain stays reachable.
func (a *App) terminalArchiveGuardAfterReclaim(sessionPath, key string, cause error) (*agent.SessionRemovalGuard, error) {
	a.terminalArchiveOwnershipReclaim(key)
	guard, err := acquireSessionRemovalGuardForOp("terminal_archive", sessionPath)
	if err == nil {
		return guard, nil
	}
	// tl1429: the old input here was SessionLeaseHeldByOtherRuntime, whose
	// lock probe reports true for BOTH a foreign process and an in-process
	// handle whose registry entry is the only trace (the self-lock form:
	// holder record pid-less, no lease object, no tab). The user-side
	// 2026-11-04 17:55 incident burned the whole terminal budget on exactly
	// that misclassification ("held outside this process" for a lock this
	// process itself held). The registry arbitrates now: a booked handle is
	// this process's own state — ForceReleaseInProcessSessionLease above
	// already tears it down, and a still-failing guard then degrades to the
	// guard-less trash below; only an unbooked lock stays "outside".
	if agent.SessionLeaseHeldOutsideProcess(key) {
		slog.Warn("desktop: terminal fallback keeps the refusal: the lease lock is held outside this process",
			"session_base", filepath.Base(sessionPath))
		return nil, fmt.Errorf("%w: %w", errTopicArchiveExternalHolder, cause)
	}
	slog.Warn("desktop: terminal archive could not take the removal guard; trashing without it",
		"session_base", filepath.Base(sessionPath), "reason", terminalFallbackReason(err))
	return nil, nil
}

func (a *App) liveSessionPathForTopic(scope, workspaceRoot, topicID string) string {
	if a == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if tab := a.liveRuntimeForTopicLocked(scope, workspaceRoot, topicID); tab != nil {
		return tabCurrentSessionPath(tab)
	}
	return ""
}

func (a *App) liveRuntimeForTopicLocked(scope, workspaceRoot, topicID string) *WorkspaceTab {
	var best *WorkspaceTab
	visit := func(tab *WorkspaceTab) {
		if tab == nil || !tabMatchesTopicTarget(tab, scope, workspaceRoot, topicID) {
			return
		}
		if tabCurrentSessionPath(tab) == "" {
			return
		}
		if best == nil {
			best = tab
			return
		}
		if best.Ctrl == nil && tab.Ctrl != nil {
			best = tab
			return
		}
		if normalizeTopicStatus(best.ActivityStatus) == "" && normalizeTopicStatus(tab.ActivityStatus) != "" {
			best = tab
		}
	}
	for _, tab := range a.tabs {
		visit(tab)
	}
	for _, tab := range a.detachedSessions {
		visit(tab)
	}
	return best
}

func (a *App) resolveOpenSessionPath(scope, workspaceRoot, topicID, requested string) string {
	live := a.liveSessionPathForTopic(scope, workspaceRoot, topicID)
	return preferLiveSessionPath(requested, live, a.ordinaryOpenSessionPaths(scope, workspaceRoot, topicID, requested)...)
}

func (a *App) catalogTopicRecord(scope, workspaceRoot, topicID string) (sessioncatalog.TopicRecord, bool) {
	if a == nil || strings.TrimSpace(topicID) == "" {
		return sessioncatalog.TopicRecord{}, false
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return sessioncatalog.TopicRecord{}, false
	}
	topic, ok, err := catalog.GetTopic(a.bootContext(), sessioncatalog.TopicKey{
		Scope: scope, WorkspaceRoot: workspaceRoot, TopicID: topicID,
	})
	if err != nil || !ok {
		return sessioncatalog.TopicRecord{}, false
	}
	return topic, true
}

// ordinaryOpenSessionPaths are the catalog identities of the sidebar row:
// RepresentativePath, the canonical covering leaf, and the parent that
// continue would follow. History inspect paths are not in this set.
func (a *App) ordinaryOpenSessionPaths(scope, workspaceRoot, topicID, requested string) []string {
	var ordinary []string
	if topic, ok := a.catalogTopicRecord(scope, workspaceRoot, topicID); ok {
		if rep := strings.TrimSpace(topic.RepresentativePath); rep != "" {
			ordinary = append(ordinary, rep)
		}
		if canonical := sessioncatalog.CanonicalSessionPathForTopic(topic.Sessions, ""); canonical != "" {
			ordinary = append(ordinary, canonical)
		}
	} else if path := a.catalogSessionPathForTopic(scope, workspaceRoot, topicID); path != "" {
		ordinary = append(ordinary, path)
	}
	if continued := a.continuePathForOpen(requested); continued != "" {
		ordinary = append(ordinary, requested, continued)
	}
	return ordinary
}

func (a *App) openTopicTabPreferLiveActivation(scope, workspaceRoot, topicID, sessionPath string, activate bool) (TabMeta, error) {
	sessionPath = a.resolveOpenSessionPath(scope, workspaceRoot, topicID, sessionPath)
	a.mu.Lock()
	if promoted := a.promoteDetachedRuntimeLocked(sessionPath, activate); promoted != nil {
		meta := a.tabMeta(promoted, promoted.ID == a.activeTabID)
		a.saveTabsLocked()
		a.mu.Unlock()
		// A TurnDone missed while the runtime was detached leaves a permanent
		// spinner; reconcile against the controller's real turn state on open.
		a.reconcileTabActivityStatus(promoted)
		a.emitProjectTreeRuntimeChangedWithLegacy()
		return enrichTabMeta(meta), nil
	}
	a.mu.Unlock()
	return a.openTopicTabWithActivation(scope, workspaceRoot, topicID, sessionPath, activate)
}

func (a *App) promoteDetachedRuntimeLocked(sessionPath string, activate bool) *WorkspaceTab {
	key := sessionRuntimeKey(sessionPath)
	if key == "" {
		return nil
	}
	tab := a.detachedSessions[key]
	if tab == nil || tab.Ctrl == nil {
		return nil
	}
	delete(a.detachedSessions, key)
	if a.tabs[tab.ID] == nil {
		a.tabs[tab.ID] = tab
		a.tabOrder = append(a.tabOrder, tab.ID)
	}
	if activate {
		a.activeTabID = tab.ID
	}
	return tab
}

// renameCatalogOnlyTopic persists a rename for a topic known only to the
// session catalog (metadata shell, no title map entry, no open tab) through
// the same title metadata path as an indexed topic, instead of failing the
// rename (#9090). It returns the usual "not found" error when the catalog
// does not list the topic either.
func (a *App) renameCatalogOnlyTopic(topicID, title string) error {
	scope, workspaceRoot, ok := a.findCatalogTopicLocation(topicID)
	if !ok {
		return fmt.Errorf("topic %q not found", topicID)
	}
	if scope == "global" {
		workspaceRoot = ""
	}
	if err := setTopicTitle(workspaceRoot, topicID, title); err != nil {
		return err
	}
	// tl1413: same shared tail as the indexed RenameTopic branches — the
	// bounded catalog push before the change events keeps the rename-return
	// contract (sidebar reads the fresh title on its very next refetch).
	a.finishTopicRename(a.updateTopicSessionTitles(topicID, title))
	return nil
}

// findCatalogTopicLocation resolves a topic that exists only in the session
// catalog to its scope and workspace root.
func (a *App) findCatalogTopicLocation(topicID string) (string, string, bool) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return "", "", false
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return "", "", false
	}
	ctx, cancel := a.catalogReadContext()
	defer cancel()
	if _, ok, err := catalog.GetTopic(ctx, sessioncatalog.TopicKey{Scope: "global", TopicID: topicID}); err == nil && ok {
		return "global", "", true
	}
	for _, p := range loadProjectsFile().Projects {
		root := normalizeProjectRoot(p.Root)
		if root == "" {
			continue
		}
		if _, ok, err := catalog.GetTopic(ctx, sessioncatalog.TopicKey{Scope: "project", WorkspaceRoot: root, TopicID: topicID}); err == nil && ok {
			return "project", root, true
		}
	}
	return "", "", false
}

// ListProjectTopics keeps authoritative topic-state failures visible to the
// Wails caller instead of converting a future-schema or unreadable database
// into an apparently empty sidebar page.
func (a *App) ListProjectTopics(req ProjectTopicPageRequest) (ProjectTopicPage, error) {
	// Remote roots are virtual identities whose sessions come from the Serve
	// catalog. Never build local topic-state or legacy metadata paths from them;
	// their colon is an invalid Windows path component.
	if strings.HasPrefix(strings.TrimSpace(req.WorkspaceRoot), "remote-project:") {
		return ProjectTopicPage{Items: []ProjectNode{}}, nil
	}
	if err := topicStateReadable(topicTitleRoot(req.Scope, req.WorkspaceRoot)); err != nil {
		return ProjectTopicPage{Items: []ProjectNode{}}, err
	}
	return listProjectTopics(a, req)
}
