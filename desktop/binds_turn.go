package main

// binds_turn.go — tl2065 binds 收拢卷6（turn/task/delivery/inbox 域）。
// 字节级 cut&paste，零行为变更。登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 12 文件 / 121 方法，字节级搬运（cut&paste）。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/procutil"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/taskcatalog"
	"reasonix/internal/taskmonitor"
	"reasonix/internal/workspacelease"
	"reasonix/internal/worktree"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// AcceptDelivery accepts the active tab's pending delivery checks.
func (a *App) AcceptDelivery() error {
	return a.AcceptDeliveryToTab("")
}

// AcceptDeliveryToTab clears one tab's awaiting-delivery state. It touches no
// other status, starts no turn, and is idempotent: accepting a tab that is not
// awaiting delivery succeeds and changes nothing.
func (a *App) AcceptDeliveryToTab(tabID string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		return a.workspaceNotReadyErr(nil)
	}
	a.mu.Lock()
	cleared := a.tabs[tab.ID] == tab && awaitingDelivery(tab)
	if cleared {
		tab.ActivityStatus = ""
	}
	a.mu.Unlock()
	if cleared {
		a.emitProjectTreeChanged()
	}
	return nil
}

// IsolatedWorktreeAvailability reports whether workspaceRoot can use the
// optional Git isolation path. A false result never disables writing itself;
// the cross-platform workspace writer lease remains the no-Git fallback.
func (a *App) IsolatedWorktreeAvailability(workspaceRoot string) worktree.Availability {
	return inspectDeliveryWorktree(a.bootContext(), workspaceRoot)
}

// CreateIsolatedWorktree creates a durable branch-backed worktree and opens it
// as a project. It never switches or modifies the source checkout, and it does
// not delete the new worktree if later UI registration fails. The opened tab
// infers the delivery quality floor (switchable to standard at any time).
func (a *App) CreateIsolatedWorktree(workspaceRoot string) (IsolatedWorktreeOpenResult, error) {
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	created, err := func() (worktree.Result, error) {
		releaseAdmission, err := a.beginWorkspaceRuntimeAdmission(workspaceRoot)
		if err != nil {
			return worktree.Result{}, err
		}
		defer releaseAdmission()
		return createDeliveryWorktree(a.bootContext(), workspaceRoot, config.DeliveryWorktreeDir())
	}()
	if err != nil {
		return IsolatedWorktreeOpenResult{}, err
	}

	var tab TabMeta
	if a.singleSurfaceLayoutEnabled() {
		tab, err = a.ensureBlankSurface("project", created.WorkspaceRoot)
	} else {
		tab, err = a.ensureBlankTab("project", created.WorkspaceRoot)
	}
	if err != nil {
		return IsolatedWorktreeOpenResult{}, fmt.Errorf("isolated worktree was created at %s but Reasonix could not open it: %w", created.WorktreeRoot, err)
	}
	return IsolatedWorktreeOpenResult{
		WorkspaceRoot:  created.WorkspaceRoot,
		WorktreeRoot:   created.WorktreeRoot,
		SourceRoot:     created.SourceRoot,
		Branch:         created.Branch,
		SourceDirty:    created.SourceDirty,
		SourceRevision: created.Head,
		TaskID:         tab.ID,
		ConversationID: tab.TopicID,
		Tab:            tab,
	}, nil
}

// DeliveryWorktreeAvailability is the deprecated alias of
// IsolatedWorktreeAvailability, kept bound for one compatibility version.
func (a *App) DeliveryWorktreeAvailability(workspaceRoot string) worktree.Availability {
	return a.IsolatedWorktreeAvailability(workspaceRoot)
}

// CreateDeliveryWorktree is the deprecated alias of CreateIsolatedWorktree,
// kept bound for one compatibility version.
func (a *App) CreateDeliveryWorktree(workspaceRoot string) (DeliveryWorktreeOpenResult, error) {
	return a.CreateIsolatedWorktree(workspaceRoot)
}

// InspectWorktreeMerge inspects the diff and merge status for the given tab's
// isolated worktree against its base repository branch.
func (a *App) InspectWorktreeMerge(tabID string) (worktree.MergeInspection, error) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	if tab == nil {
		a.mu.RUnlock()
		return worktree.MergeInspection{Available: false, Reason: "tab not found", ChangedFiles: []string{}, ConflictFiles: []string{}, Blockers: []worktree.MergeBlocker{}, CleanupBlockers: []worktree.MergeBlocker{}}, a.workspaceNotReadyErr(nil)
	}
	wsRoot := tab.WorkspaceRoot
	a.mu.RUnlock()
	inspection, err := inspectWorktreeMerge(a.bootContext(), wsRoot, config.DeliveryWorktreeDir())
	if err != nil {
		return inspection, err
	}
	if blockers := a.inspectWorktreeMergeRuntimeBlockers(inspection.SourceRoot, inspection.WorktreeRoot); len(blockers) > 0 {
		inspection.CanMerge = false
		inspection.Blockers = append(inspection.Blockers, blockers...)
	}
	return inspection, nil
}

// GetWorktreeStatus is the stable status-query name for new clients. It keeps
// the existing inspection implementation as the single owner of merge guards.
func (a *App) GetWorktreeStatus(tabID string) (worktree.MergeInspection, error) {
	return a.InspectWorktreeMerge(tabID)
}

// PrepareWorktreeMerge performs the same fresh inspection used immediately
// before a merge request. The request is intentionally small so clients cannot
// smuggle stale paths or identities across the Wails boundary.
func (a *App) PrepareWorktreeMerge(tabID string) (worktree.MergeInspection, error) {
	return a.InspectWorktreeMerge(tabID)
}

// MergeWorktreeBack merges only after active-work and dual-workspace lease
// gates. It intentionally leaves navigation, tab closure, and cleanup to the
// second phase. The runtime blockers check + per-root merge reservation are
// NOT taken here anymore (tl1727 归一化#6): both this bridge and the
// merge_worktree_back tool face share the gate sunk into worktree.MergeBack
// (registered at NewApp as reserveWorktreeMergeRuntime). Reserving here too
// would deadlock the merge — reserveWorktreeMergeRuntime refuses overlapping
// merge reservations — so the bridge keeps only the fail-fast blockers read
// and the lease pair, and the core owns the reservation lifetime.
func (a *App) MergeWorktreeBack(request MergeWorktreeBackRequest) (worktree.MergeResult, error) {
	a.worktreeMergeMu.Lock()
	defer a.worktreeMergeMu.Unlock()

	tab, wsRoot, err := a.mergeableWorktreeTab(request.TabID)
	if err != nil {
		return worktree.MergeResult{Error: err.Error()}, err
	}
	inspection, err := inspectWorktreeMerge(a.bootContext(), wsRoot, config.DeliveryWorktreeDir())
	if err != nil {
		return worktree.MergeResult{Error: err.Error()}, err
	}
	if blockers := a.inspectWorktreeMergeRuntimeBlockers(inspection.SourceRoot, inspection.WorktreeRoot); len(blockers) > 0 {
		err := mergeRuntimeBlockersError(blockers)
		return worktree.MergeResult{Error: err.Error()}, err
	}
	release, err := holdWorktreeMergeLeases(a.bootContext(), inspection.SourceRoot, inspection.WorktreeRoot)
	if err != nil {
		return worktree.MergeResult{Error: err.Error()}, err
	}
	defer release()
	if _, currentRoot, err := a.mergeableWorktreeTabIdentity(request.TabID, tab); err != nil || !sameProjectRoot(currentRoot, wsRoot) {
		if err == nil {
			err = fmt.Errorf("worktree tab identity changed while waiting for merge access")
		}
		return worktree.MergeResult{Error: err.Error()}, err
	}
	return mergeWorktreeBack(a.bootContext(), config.DeliveryWorktreeDir(), worktree.MergeRequest{
		WorkspaceRoot: wsRoot, ExpectedTargetBranch: request.ExpectedTargetBranch,
		ExpectedTargetHead: request.ExpectedTargetHead, ExpectedWorktreeHead: request.ExpectedWorktreeHead,
		ExpectedWorktreeStateToken: request.ExpectedWorktreeStateToken,
		AutoCommitDirty:            request.AutoCommitDirty,
	})
}

// FinalizeWorktreeMerge is the cleanup phase. The frontend calls it only after
// navigating to source and closing the worktree view; the backend proves no
// visible or detached runtime still references the allocation.
func (a *App) FinalizeWorktreeMerge(request worktree.CleanupRequest) (worktree.CleanupResult, error) {
	a.worktreeMergeMu.Lock()
	defer a.worktreeMergeMu.Unlock()
	releaseReservation, err := a.reserveWorktreeCleanup(request.WorktreeRoot)
	if err != nil {
		return worktree.CleanupResult{Blockers: []worktree.MergeBlocker{{Code: "runtime_reference", Message: err.Error(), Paths: []string{}}}, Error: err.Error()}, err
	}
	defer releaseReservation()
	release, err := holdWorktreeMergeLeases(a.bootContext(), request.SourceRoot, request.WorktreeRoot)
	if err != nil {
		return worktree.CleanupResult{Blockers: []worktree.MergeBlocker{}, Error: err.Error()}, err
	}
	defer release()
	if a.worktreeRuntimeReferenced(request.WorktreeRoot) {
		err := fmt.Errorf("a runtime still references the reserved worktree; it was preserved")
		return worktree.CleanupResult{Blockers: []worktree.MergeBlocker{{Code: "runtime_reference", Message: err.Error(), Paths: []string{}}}, Error: err.Error()}, err
	}
	result, err := finalizeWorktreeMerge(a.bootContext(), config.DeliveryWorktreeDir(), request)
	if err != nil && !result.RecoveryRetained {
		return result, err
	}
	if result.Completed || result.RecoveryRetained {
		if err := a.forgetFinalizedWorktreeProject(request); err != nil {
			result.Error = err.Error()
			return result, nil
		}
	}
	return result, nil
}

func (a *App) forgetFinalizedWorktreeProject(request worktree.CleanupRequest) error {
	if err := removeWorktreeProject(request.WorktreeRoot); err != nil {
		return fmt.Errorf("recovery worktree was retained, but the former project registration could not be removed: %w", err)
	}
	forgetWorkspace(request.WorktreeRoot)
	a.catalogRegisteredProjectRoots.Delete(projectRootKey(normalizeProjectRoot(request.WorktreeRoot)))
	if sameProjectRoot(loadWorkspace(), request.WorktreeRoot) {
		saveWorkspace(request.SourceRoot)
	}
	if a.workspaceHub != nil {
		a.workspaceHub.reconcileRoots()
	}
	a.emitProjectTreeChanged()
	return nil
}

// CloseMergedWorktreeTab closes only the exact idle worktree view after the
// exact source tab is active. It rechecks the predicate under App.Mu at the
// removal point; an already-pruned single-surface worktree is idempotent only
// when no detached runtime references it.
func (a *App) CloseMergedWorktreeTab(request CloseMergedWorktreeTabRequest) (CloseMergedWorktreeTabResult, error) {
	worktreeKey, err := workspacelease.CanonicalWorkspace(request.WorktreeRoot)
	if err != nil {
		return CloseMergedWorktreeTabResult{}, fmt.Errorf("resolve worktree identity: %w", err)
	}
	sourceKey, err := workspacelease.CanonicalWorkspace(request.SourceRoot)
	if err != nil {
		return CloseMergedWorktreeTabResult{}, fmt.Errorf("resolve source identity: %w", err)
	}
	if err := a.requireNavigationIntent(request.NavigationIntentToken); err != nil {
		return CloseMergedWorktreeTabResult{}, err
	}
	releaseRuntime := a.lockRuntimeMutation("close-merged-worktree-tab-snapshot")
	a.sessionRemovalMu.Lock()
	a.mu.Lock()
	tab, err := a.validateMergedWorktreeCloseLocked(request, worktreeKey, sourceKey)
	if err != nil {
		a.mu.Unlock()
		a.sessionRemovalMu.Unlock()
		releaseRuntime()
		return CloseMergedWorktreeTabResult{}, err
	}
	a.mu.Unlock()
	if tab != nil {
		if err := a.snapshotMergedWorktreeCloseTab(tab); err != nil {
			a.sessionRemovalMu.Unlock()
			releaseRuntime()
			return CloseMergedWorktreeTabResult{}, err
		}
	}
	a.sessionRemovalMu.Unlock()
	releaseRuntime()
	if hook := a.navigationIntent.BeforeCloseFinalHook; hook != nil {
		hook()
	}

	// Linearization order: navigation fence -> runtime barrier -> removal gate
	// -> App.Mu. A newer intent published during the first snapshot wins here.
	a.navigationIntent.Mu.Lock()
	defer a.navigationIntent.Mu.Unlock()
	if a.navigationIntent.Token != strings.TrimSpace(request.NavigationIntentToken) {
		return CloseMergedWorktreeTabResult{}, fmt.Errorf("navigation changed before worktree close; resources were preserved")
	}
	releaseRuntime = a.lockRuntimeMutation("close-merged-worktree-tab-final")
	defer releaseRuntime()
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	a.mu.Lock()
	current, err := a.validateMergedWorktreeCloseLocked(request, worktreeKey, sourceKey)
	if err != nil {
		a.mu.Unlock()
		return CloseMergedWorktreeTabResult{}, err
	}
	if current != tab {
		a.mu.Unlock()
		return CloseMergedWorktreeTabResult{}, fmt.Errorf("worktree tab changed before close; resources were preserved")
	}
	if current == nil {
		a.mu.Unlock()
		return CloseMergedWorktreeTabResult{Closed: true, Idempotent: true}, nil
	}
	a.mu.Unlock()
	if err := a.snapshotMergedWorktreeCloseTab(current); err != nil {
		return CloseMergedWorktreeTabResult{}, err
	}
	a.mu.Lock()
	final, err := a.validateMergedWorktreeCloseLocked(request, worktreeKey, sourceKey)
	if err != nil {
		a.mu.Unlock()
		return CloseMergedWorktreeTabResult{}, err
	}
	if final != current {
		a.mu.Unlock()
		return CloseMergedWorktreeTabResult{}, fmt.Errorf("worktree tab changed at close linearization; resources were preserved")
	}
	a.markTabRemovedLocked(current)
	delete(a.tabs, current.ID)
	a.removeTabOrderLocked(current.ID)
	a.saveTabsLocked()
	a.mu.Unlock()

	if a.terminals != nil {
		a.terminals.closeForTab(current.ID)
	}
	a.closeTabRuntimeAdmissionHeld(current)
	if a.workspaceHub != nil {
		a.workspaceHub.reconcileRoots()
	}
	a.emitProjectTreeRuntimeChangedWithLegacy()
	return CloseMergedWorktreeTabResult{Closed: true}, nil
}

func (a *App) snapshotMergedWorktreeCloseTab(tab *WorkspaceTab) error {
	if err := a.snapshotTabDurable(tab); err != nil {
		return fmt.Errorf("save worktree session before closing: %w", err)
	}
	if err := a.saveTabSessionMetaForCurrentSession(tab); err != nil {
		return fmt.Errorf("save worktree session metadata before closing: %w", err)
	}
	return nil
}

func (a *App) validateMergedWorktreeCloseLocked(request CloseMergedWorktreeTabRequest, worktreeKey, sourceKey string) (*WorkspaceTab, error) {
	if request.TabID == "" || request.SourceTabID == "" || request.TabID == request.SourceTabID {
		return nil, fmt.Errorf("merged worktree close identity is incomplete")
	}
	source := a.tabs[request.SourceTabID]
	if source == nil || a.activeTabID != source.ID || canonicalRuntimeRoot(source.WorkspaceRoot) != sourceKey {
		return nil, fmt.Errorf("source tab is no longer the active recorded workspace; resources were preserved")
	}
	tab := a.tabs[request.TabID]
	if tab == nil {
		if a.runtimeReferencesCanonicalLocked(worktreeKey) {
			return nil, fmt.Errorf("a detached runtime still references the worktree; resources were preserved")
		}
		return nil, nil
	}
	if canonicalRuntimeRoot(tab.WorkspaceRoot) != worktreeKey {
		return nil, fmt.Errorf("worktree tab identity changed; resources were preserved")
	}
	if tab.HasActiveRuntimeWork() || mergeActivityActive(tab.ActivityStatus) {
		return nil, fmt.Errorf("worktree tab is no longer idle; resources were preserved")
	}
	return tab, nil
}

func (a *App) mergeableWorktreeTab(tabID string) (*WorkspaceTab, string, error) {
	return a.mergeableWorktreeTabIdentity(tabID, nil)
}

func (a *App) mergeableWorktreeTabIdentity(tabID string, expected *WorkspaceTab) (*WorkspaceTab, string, error) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	if tab == nil || (expected != nil && tab != expected) {
		a.mu.RUnlock()
		return nil, "", fmt.Errorf("worktree tab was closed or replaced")
	}
	root, ready, startupErr, ctrl, activity := tab.WorkspaceRoot, tab.Ready, tab.StartupErr, tab.Ctrl, tab.ActivityStatus
	a.mu.RUnlock()
	if !ready || ctrl == nil || strings.TrimSpace(startupErr) != "" {
		return nil, "", fmt.Errorf("worktree tab is still building or unavailable")
	}
	if activeWorkForController(ctrl).active() || mergeActivityActive(activity) {
		return nil, "", fmt.Errorf("worktree tab has active, waiting, or background work")
	}
	return tab, root, nil
}

func (a *App) inspectWorktreeMergeRuntimeBlockers(sourceRoot, worktreeRoot string) []worktree.MergeBlocker {
	rootKeys, err := canonicalMergeRuntimeRoots(sourceRoot, worktreeRoot)
	if err != nil {
		return []worktree.MergeBlocker{{Code: "identity", Message: err.Error(), Paths: []string{}}}
	}
	return a.worktreeMergeRuntimeBlockers(rootKeys)
}

func (a *App) worktreeMergeRuntimeBlockers(rootKeys []string) []worktree.MergeBlocker {
	building, active := false, false
	tabIDs := map[string]struct{}{}
	a.mu.RLock()
	for _, tab := range a.runtimeTabsLocked() {
		if tab == nil || !canonicalRootOverlapsAny(canonicalRuntimeRoot(tab.WorkspaceRoot), rootKeys) {
			continue
		}
		tabIDs[tab.ID] = struct{}{}
		if !tab.Ready || tab.Ctrl == nil || strings.TrimSpace(tab.StartupErr) != "" {
			building = true
		}
		if tab.HasActiveRuntimeWork() || mergeActivityActive(tab.ActivityStatus) {
			active = true
		}
	}
	a.mu.RUnlock()

	blockers := []worktree.MergeBlocker{}
	if building {
		blockers = append(blockers, worktree.MergeBlocker{Code: "tab_building", Message: "a source or worktree runtime is still building or unavailable", Paths: []string{}})
	}
	if active {
		blockers = append(blockers, worktree.MergeBlocker{Code: "active_work", Message: "a source or worktree runtime still has active or waiting work", Paths: []string{}})
	}
	if a.terminals != nil && a.terminals.hasRunningForTabs(tabIDs) {
		blockers = append(blockers, worktree.MergeBlocker{Code: "active_terminal", Message: "close source and worktree terminals before merging", Paths: []string{}})
	}
	return blockers
}

func (a *App) publishWorktreeMergeReservationSnapshotLocked() {
	roots := make([]string, 0, len(a.worktreeReservations.Merge))
	for root := range a.worktreeReservations.Merge {
		roots = append(roots, root)
	}
	sort.Strings(roots)
	a.worktreeReservations.MergeSnapshot.Store(&appstate.WorktreeMergeReservationSnapshot{Roots: roots})
}

func (a *App) workspaceMergeReservedSnapshot(workspaceKey string) bool {
	snapshot := a.worktreeReservations.MergeSnapshot.Load()
	return snapshot != nil && canonicalRootOverlapsAny(workspaceKey, snapshot.Roots)
}

// reserveWorktreeMergeRuntime briefly quiesces turn starts and controller
// publication, proves both workspaces are idle, then publishes canonical
// per-root reservations. The global admission barrier is released before Git
// work begins so unrelated workspaces are not frozen for the merge duration.
func (a *App) reserveWorktreeMergeRuntime(sourceRoot, worktreeRoot string) (func(), error) {
	rootKeys, err := canonicalMergeRuntimeRoots(sourceRoot, worktreeRoot)
	if err != nil {
		return nil, err
	}
	a.runtimeAdmissionMu.Lock()
	defer a.runtimeAdmissionMu.Unlock()
	a.worktreeReservations.Mu.Lock()
	defer a.worktreeReservations.Mu.Unlock()
	if a.worktreeReservations.Merge == nil {
		a.worktreeReservations.Merge = map[string]struct{}{}
	}
	for _, key := range rootKeys {
		if a.cleanupReservationOverlapsLocked(key) || a.mergeReservationOverlapsLocked(key) {
			return nil, fmt.Errorf("workspace maintenance is already in progress")
		}
	}
	if blockers := a.worktreeMergeRuntimeBlockers(rootKeys); len(blockers) > 0 {
		return nil, mergeRuntimeBlockersError(blockers)
	}
	for _, key := range rootKeys {
		a.worktreeReservations.Merge[key] = struct{}{}
	}
	a.publishWorktreeMergeReservationSnapshotLocked()
	return func() {
		a.worktreeReservations.Mu.Lock()
		for _, key := range rootKeys {
			delete(a.worktreeReservations.Merge, key)
		}
		a.publishWorktreeMergeReservationSnapshotLocked()
		a.worktreeReservations.Mu.Unlock()
	}, nil
}

func (a *App) worktreeRuntimeReferenced(worktreeRoot string) bool {
	key, err := workspacelease.CanonicalWorkspace(worktreeRoot)
	if err != nil {
		return true
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.runtimeReferencesCanonicalLocked(key)
}

func (a *App) runtimeReferencesCanonicalLocked(worktreeKey string) bool {
	if worktreeKey == "" {
		return true
	}
	for _, tab := range a.runtimeTabsLocked() {
		if tab != nil && pathWithinCanonicalWorktree(canonicalRuntimeRoot(tab.WorkspaceRoot), worktreeKey) {
			return true
		}
	}
	return false
}

func (a *App) workspaceCleanupReservedLocked(workspaceKey string) bool {
	for reservedRoot := range a.worktreeReservations.Cleanup {
		if pathWithinCanonicalWorktree(workspaceKey, reservedRoot) {
			return true
		}
	}
	return false
}

func (a *App) workspaceMergeReservedLocked(workspaceKey string) bool {
	for reservedRoot := range a.worktreeReservations.Merge {
		if pathWithinCanonicalWorktree(workspaceKey, reservedRoot) || pathWithinCanonicalWorktree(reservedRoot, workspaceKey) {
			return true
		}
	}
	return false
}

func (a *App) cleanupReservationOverlapsLocked(worktreeKey string) bool {
	for reservedRoot := range a.worktreeReservations.Cleanup {
		if pathWithinCanonicalWorktree(worktreeKey, reservedRoot) || pathWithinCanonicalWorktree(reservedRoot, worktreeKey) {
			return true
		}
	}
	return false
}

func (a *App) mergeReservationOverlapsLocked(workspaceKey string) bool {
	for reservedRoot := range a.worktreeReservations.Merge {
		if pathWithinCanonicalWorktree(workspaceKey, reservedRoot) || pathWithinCanonicalWorktree(reservedRoot, workspaceKey) {
			return true
		}
	}
	return false
}

func (a *App) reserveWorktreeCleanup(worktreeRoot string) (func(), error) {
	key, err := canonicalRuntimeRootErr(worktreeRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve cleanup worktree identity: %w", err)
	}
	// Reserve the complete allocation while the checkout moves to quarantine,
	// so late runtimes cannot enter either path. Adjacent allocations remain
	// independent reservation domains.
	allocationKey, err := canonicalRuntimeRootErr(filepath.Dir(key))
	if err != nil {
		return nil, fmt.Errorf("resolve cleanup allocation identity: %w", err)
	}
	a.worktreeReservations.Mu.Lock()
	if a.worktreeReservations.Cleanup == nil {
		a.worktreeReservations.Cleanup = map[string]struct{}{}
	}
	if a.cleanupReservationOverlapsLocked(allocationKey) || a.mergeReservationOverlapsLocked(allocationKey) {
		a.worktreeReservations.Mu.Unlock()
		return nil, fmt.Errorf("worktree maintenance is already in progress")
	}
	a.mu.RLock()
	referenced := a.runtimeReferencesCanonicalLocked(allocationKey)
	if !referenced {
		a.worktreeReservations.Cleanup[allocationKey] = struct{}{}
	}
	a.mu.RUnlock()
	a.worktreeReservations.Mu.Unlock()
	if referenced {
		return nil, fmt.Errorf("a visible or background runtime still references the worktree; it was preserved")
	}
	return func() {
		a.worktreeReservations.Mu.Lock()
		delete(a.worktreeReservations.Cleanup, allocationKey)
		a.worktreeReservations.Mu.Unlock()
	}, nil
}

// beginWorkspaceRuntimeAdmission holds every worktree maintenance-reservation
// gate through a runtime owner's final App.Mu publication. Callers must invoke
// it before acquiring App.Mu and defer the returned release.
func (a *App) beginWorkspaceRuntimeAdmission(workspaceRoot string) (func(), error) {
	key, err := canonicalRuntimeRootErr(workspaceRoot)
	if err != nil {
		return nil, fmt.Errorf("resolve runtime workspace identity: %w", err)
	}
	a.worktreeReservations.Mu.Lock()
	if err := a.workspaceRuntimeReservationErrLocked(key); err != nil {
		a.worktreeReservations.Mu.Unlock()
		return nil, fmt.Errorf("%w; retry after maintenance completes", err)
	}
	return a.worktreeReservations.Mu.Unlock, nil
}

// A receipt belongs to a durable session, not the UI tab which originally
// submitted it. Rebinding is read-only; enqueue still uses the original fence.
func (a *App) remoteReceiptTarget(original InboxTargetView) (InboxTargetView, error) {
	if original.HostID == "" || original.Workspace == "" {
		return original, nil // old callers cannot safely rebind without identity
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	var chosen *remoteTab
	for _, tab := range a.registry.Tabs {
		if tab == nil || tab.Ref.HostID != original.HostID || tab.Ref.Workspace != original.Workspace ||
			tab.Routing.CurrentPath != original.SessionPath || tab.State != "ready" ||
			tab.Client == nil || tab.Routing.RehydratingPath != "" {
			continue
		}
		if chosen == nil || tab.Id < chosen.Id || tab.Id == original.TabID {
			chosen = tab
		}
		if tab.Id == original.TabID {
			break
		}
	}
	if chosen == nil {
		return InboxTargetView{}, fmt.Errorf("inbox receipt session unavailable")
	}
	return InboxTargetView{TabID: chosen.Id, SessionPath: original.SessionPath, Generation: chosen.Gen,
		Selection: chosen.SelectionRevision, Remote: true, HostID: chosen.Ref.HostID, Workspace: chosen.Ref.Workspace}, nil
}

func (a *App) localReceiptTarget(path string) (localReceiptOwner, error) {
	key := sessionRuntimeKey(path)
	if key == "" {
		return localReceiptOwner{}, fmt.Errorf("inbox receipt session unavailable")
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	var owner localReceiptOwner
	for _, tab := range a.runtimeTabsLocked() {
		if tab.Ctrl == nil || tab.ReadOnly || sessionRuntimeKey(tab.SessionPath) != key {
			continue
		}
		if owner.ctrl != nil && owner.ctrl != tab.Ctrl {
			return localReceiptOwner{}, fmt.Errorf("inbox receipt owner is ambiguous")
		}
		owner = localReceiptOwner{tab: tab, ctrl: tab.Ctrl, path: tab.SessionPath, generation: tab.SessionGeneration}
	}
	if owner.ctrl == nil {
		return owner, fmt.Errorf("inbox receipt session unavailable")
	}
	return owner, nil
}

func (a *App) localReceiptOwnerCurrent(owner localReceiptOwner) bool {
	if sessionRuntimeKey(owner.ctrl.SessionPath()) != sessionRuntimeKey(owner.path) {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.runtimeTabsLocked() {
		if tab == owner.tab && tab.Ctrl == owner.ctrl && !tab.ReadOnly && tab.SessionGeneration == owner.generation &&
			sessionRuntimeKey(tab.SessionPath) == sessionRuntimeKey(owner.path) {
			return true
		}
	}
	return false
}

func (a *App) CaptureInboxTarget(tabID, expectedPath string) (InboxTargetView, error) {
	a.runtimeAdmissionMu.RLock()
	defer a.runtimeAdmissionMu.RUnlock()
	return a.captureInboxTarget(tabID, expectedPath)
}

func (a *App) captureInboxTarget(tabID, expectedPath string) (InboxTargetView, error) {
	a.registry.Mu.Lock()
	remote := a.registry.Tabs[tabID]
	if remote != nil {
		defer a.registry.Mu.Unlock()
		if remote.State != "ready" || remote.Client == nil || remote.Routing.RehydratingPath != "" || remote.Routing.CurrentPath == "" || remote.Routing.CurrentPath != expectedPath {
			return InboxTargetView{}, fmt.Errorf("inbox target changed")
		}
		return InboxTargetView{TabID: tabID, SessionPath: expectedPath, Generation: remote.Gen, Selection: remote.SelectionRevision,
			Remote: true, HostID: remote.Ref.HostID, Workspace: remote.Ref.Workspace}, nil
	}
	a.registry.Mu.Unlock()
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.tabs {
		if tab.ID == tabID && tab.Ctrl != nil && tab.SessionPath != "" && tab.SessionPath == expectedPath {
			return InboxTargetView{TabID: tabID, SessionPath: expectedPath, Generation: tab.SessionGeneration}, nil
		}
	}
	return InboxTargetView{}, fmt.Errorf("inbox target changed")
}

func (a *App) remoteInboxTarget(target InboxTargetView) (*http.Client, string, error) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	tab := a.registry.Tabs[target.TabID]
	if tab == nil || tab.Client == nil || tab.State != "ready" || tab.Gen != target.Generation || tab.SelectionRevision != target.Selection || tab.Routing.CurrentPath != target.SessionPath || tab.Routing.RehydratingPath != "" || (target.HostID != "" && (tab.Ref.HostID != target.HostID || tab.Ref.Workspace != target.Workspace)) {
		return nil, "", fmt.Errorf("inbox target changed")
	}
	return tab.Client, tab.Base, nil
}

// EnqueueInboxFollowupForTarget is additive; older bindings retain their APIs.
func (a *App) EnqueueInboxFollowupForTarget(target InboxTargetView, display, submit string, invocations []InvocationRequest, key string) (InboxReceiptView, error) {
	return a.enqueueInboxFollowupForTargetSource(target, display, submit, invocations, key, "desktop")
}

// enqueueInboxFollowupForTargetSource is EnqueueInboxFollowupForTarget with
// an explicit envelope Source (tl2515): the gateway tab route stamps
// "gateway-inbox:<device>" so the drain merge groups remote sends
// structurally (the same convention as the /p/<id>/inbox gate). The target
// verification contract is identical — the FINAL enqueue point re-captures
// the target and rejects any drift; a remote tab keeps its route fencing.
func (a *App) enqueueInboxFollowupForTargetSource(target InboxTargetView, display, submit string, invocations []InvocationRequest, key, source string) (InboxReceiptView, error) {
	if strings.TrimSpace(key) == "" {
		return InboxReceiptView{}, inboxNotSubmitted(fmt.Errorf("idempotency key required"))
	}
	if target.Remote {
		// The remote serve's envelope keeps its own source stamping; the
		// behavior is identical to the unstamped variant.
		client, base, err := a.remoteInboxTarget(target)
		if err != nil {
			return InboxReceiptView{}, inboxNotSubmitted(control.ErrInboxSessionChanged)
		}
		return a.enqueueRemoteFollowupAt(client, base, target.SessionPath, display, submit, invocations, key)
	}
	a.runtimeAdmissionMu.RLock()
	defer a.runtimeAdmissionMu.RUnlock()
	current, err := a.captureInboxTarget(target.TabID, target.SessionPath)
	if err != nil || current != target {
		return InboxReceiptView{}, inboxNotSubmitted(control.ErrInboxSessionChanged)
	}
	ctrl, err := a.inboxCtrl(target.TabID)
	if err != nil {
		// A coded refusal (read-only tab, workspace starting/failed) keeps
		// its precise face; only uncoded controller unavailability is
		// generalized to the not-submitted family.
		if _, coded := inboxErrorCodeFor(err); coded {
			return InboxReceiptView{}, err
		}
		return InboxReceiptView{}, inboxNotSubmitted(err)
	}
	return a.enqueueInboxWithControllerSource(target.TabID, ctrl, sessioninbox.IntentFollowup, display, submit, invocations, key, false, "", target.SessionPath, source, false, "", "")
}

// LookupInboxFollowupForTarget never creates an item, including on a missing
// or expired receipt. Position zero identifies an already removed item.
func (a *App) LookupInboxFollowupForTarget(target InboxTargetView, key string) (InboxReceiptView, error) {
	if target.Remote {
		current, err := a.remoteReceiptTarget(target)
		if err != nil {
			return InboxReceiptView{}, err
		}
		target = current
		client, base, err := a.remoteInboxTarget(target)
		if err != nil {
			return InboxReceiptView{}, err
		}
		ctx, cancel := desktopremote.CommandContext(a.bootContext())
		defer cancel()
		data, err := serveGet(ctx, client, serveURL(base, "/inbox/receipt?key="+url.QueryEscape(key)+"&session="+url.QueryEscape(target.SessionPath)))
		if err != nil {
			return InboxReceiptView{}, err
		}
		var receipt InboxReceiptView
		if err := json.Unmarshal(data, &receipt); err != nil {
			return receipt, err
		}
		currentClient, currentBase, err := a.remoteInboxTarget(target)
		if err != nil || currentClient != client || currentBase != base {
			return InboxReceiptView{}, fmt.Errorf("inbox receipt route changed during read")
		}
		return receipt, nil
	}
	a.runtimeAdmissionMu.RLock()
	defer a.runtimeAdmissionMu.RUnlock()
	owner, err := a.localReceiptTarget(target.SessionPath)
	if err != nil {
		return InboxReceiptView{}, err
	}
	reader, ok := owner.ctrl.(interface {
		LookupInboxReceiptForSession(string, string) (sessioninbox.InboxReceipt, bool, error)
	})
	if !ok {
		return InboxReceiptView{}, fmt.Errorf("inbox receipt lookup unavailable")
	}
	receipt, found, err := reader.LookupInboxReceiptForSession(owner.path, key)
	if err != nil {
		return InboxReceiptView{}, err
	}
	if !found {
		return InboxReceiptView{}, fmt.Errorf("inbox receipt unconfirmed")
	}
	if !a.localReceiptOwnerCurrent(owner) {
		return InboxReceiptView{}, fmt.Errorf("inbox receipt owner changed during read")
	}
	return InboxReceiptView{ItemID: receipt.ItemID, Disposition: string(receipt.Disposition), Position: receipt.Position, Paused: receipt.Paused, Idempotent: receipt.Idempotent}, nil
}

// healInboxDispatchAfterStaleAuthority applies the tl1296 inbox heal contract
// to a surface whose dispatch leg just ran:
//
//  1. probe the write-authority verdict the dispatch leg hit — the refusal
//     surfaces only as a transcript notice, never as the surface method's
//     error, so the probe is the only reliable classifier (the same
//     void-contract shape tl1342 probes after Submit*);
//  2. a healthy verdict returns false with zero side effects — the probe is
//     the only code path touched on the happy path;
//  3. stale/missing → heal through the shared repair core (lease 可重取判据
//     在 repairTabWriteAuthority 内：活 lease 重发一代，空闲锁才接管) and
//     re-drive the queue head once on the fresh authority;
//  4. a declined heal (live holder elsewhere, tab gone) returns false and
//     keeps the pre-tl1296 behavior: the item stays queued behind the refusal
//     notice and manual reopen remains the remedy.
//
// The report lets the caller decide whether to emit the stream correction:
// only surfaces that can verify delivery (an explicit item id) should speak.
func (a *App) healInboxDispatchAfterStaleAuthority(tabID string, ctrl control.SessionAPI) bool {
	if !submissionRefusedByStaleWriteAuthority(ctrl) {
		return false
	}
	if !a.healCollabTargetWriteAuthority(tabID) {
		slog.Warn("desktop: inbox dispatch refused at the write-authority gate and the heal declined",
			"tab", tabID, "reason", "inbox_write_authority_heal_declined")
		return false
	}
	if redrive, ok := ctrl.(inboxDispatchRedrive); ok {
		redrive.NotifyInboxRuntimeReady()
	}
	slog.Info("desktop: stale write authority healed, inbox queue re-driven on a fresh authority",
		"tab", tabID)
	return true
}

// emitInboxAuthorityHealedNotice posts the post-heal correction on the tab's
// stream, mirroring the tl1342 "restored automatically" notice. Delivery is
// verified first: the retried item must have left the retryable states.
func (a *App) emitInboxAuthorityHealedNotice(tabID, id string, ctrl control.SessionAPI) {
	state, ok := inboxItemState(ctrl, id)
	if ok && (state == sessioninbox.StateQueued || state == sessioninbox.StateUncertain || state == sessioninbox.StateBlocked) {
		return // still stranded — the refusal notice stays the last word
	}
	if tab := a.tabByID(tabID); tab != nil && tab.Sink != nil {
		tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo,
			Code: noticeCodeWriteAuthorityRecovered, Text: noticeInboxAuthorityAutoRetried})
	}
}

func (a *App) GetTaskCatalogStatus() TaskCatalogStatus {
	if catalog := taskcatalog.Shared(); catalog != nil {
		return catalog.Status()
	}
	return TaskCatalogStatus{State: "opening", Mode: "memory", Pending: 1}
}

func (a *App) taskProjectKeys(req TaskPageRequest) ([]string, string, error) {
	switch strings.TrimSpace(req.Scope) {
	case "session":
		target, err := a.taskMonitorTargetForTab(req.TabID)
		if err != nil {
			return nil, "", err
		}
		key := taskcatalog.RegisterSharedProject(target.projectDir, workspaceName(target.projectDir))
		return []string{key}, target.sessionID, nil
	case "project", "":
		key := strings.TrimSpace(req.ProjectKey)
		if key == "" {
			root := a.projectDir()
			key = taskcatalog.RegisterSharedProject(root, workspaceName(root))
		} else if !a.allowedTaskProjectKey(key) {
			return nil, "", fmt.Errorf("unknown project key")
		}
		return []string{key}, "", nil
	case "all":
		projects := loadProjectsFile()
		keys := []string{taskcatalog.RegisterSharedProject(globalWorkspaceRoot(), projects.GlobalTitle)}
		for _, project := range projects.Projects {
			keys = append(keys, taskcatalog.RegisterSharedProject(project.Root, projectDisplayName(project)))
		}
		return keys, "", nil
	default:
		return nil, "", fmt.Errorf("unknown task scope %q", req.Scope)
	}
}

func (a *App) allowedTaskProjectRoots() []string {
	roots := []string{globalWorkspaceRoot(), a.projectDir()}
	for _, project := range loadProjectsFile().Projects {
		roots = append(roots, project.Root)
	}
	return roots
}

func (a *App) allowedTaskProjectKey(key string) bool {
	_, ok := a.resolveTaskProject(key)
	return ok
}

// resolveTaskProject maps a project key to an allowlisted workspace root without
// consulting the SQLite task catalog. Control actions use FileStore as authority.
func (a *App) resolveTaskProject(key string) (taskcatalog.Project, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return taskcatalog.Project{}, false
	}
	projects := loadProjectsFile()
	labels := map[string]string{
		globalWorkspaceRoot(): projects.GlobalTitle,
		a.projectDir():        workspaceName(a.projectDir()),
	}
	for _, project := range projects.Projects {
		labels[project.Root] = projectDisplayName(project)
	}
	for _, root := range a.allowedTaskProjectRoots() {
		if taskcatalog.ProjectKey(root) != key {
			continue
		}
		label := labels[root]
		if strings.TrimSpace(label) == "" {
			label = workspaceName(root)
		}
		return taskcatalog.Project{Key: key, Root: root, Label: label}, true
	}
	return taskcatalog.Project{}, false
}

func (a *App) ListTaskPage(req TaskPageRequest) TaskPage {
	status := a.GetTaskCatalogStatus()
	out := TaskPage{Items: []TaskCatalogItem{}, Status: status, Partial: true}
	catalog := taskcatalog.Shared()
	if catalog == nil {
		return out
	}
	keys, sessionID, err := a.taskProjectKeys(req)
	if err != nil {
		out.Status.LastError = err.Error()
		return out
	}
	for _, key := range keys {
		if _, ok, lookupErr := catalog.Project(a.bootContext(), key); lookupErr != nil || !ok {
			out.Status.LastError = "unknown project key"
			return out
		}
	}
	page, err := catalog.ListPage(a.bootContext(), taskcatalog.PageRequest{ProjectKeys: keys, SessionID: sessionID,
		States: req.States, Query: req.Query, Cursor: req.Cursor, Limit: req.Limit})
	if err != nil {
		out.Status.LastError = err.Error()
		return out
	}
	a.overlayTaskCatalogRuntime(page.Items)
	return TaskPage{Items: page.Items, NextCursor: page.NextCursor, Revision: page.Revision,
		Partial: page.Partial, StaleCursor: page.StaleCursor, Status: page.Status}
}

func (a *App) overlayTaskCatalogRuntime(items []TaskCatalogItem) {
	type controllerRef struct {
		projectKey string
		sessionID  string
		ctrl       control.SessionAPI
	}
	a.mu.RLock()
	tabs := a.runtimeTabsLocked()
	controllers := make([]controllerRef, 0, len(tabs))
	for _, tab := range tabs {
		if tab == nil || tab.Ctrl == nil {
			continue
		}
		root := strings.TrimSpace(tab.WorkspaceRoot)
		if root == "" {
			root = globalWorkspaceRoot()
		}
		controllers = append(controllers, controllerRef{projectKey: taskcatalog.ProjectKey(root), ctrl: tab.Ctrl})
	}
	a.mu.RUnlock()
	for i := range controllers {
		controllers[i].sessionID = agent.BranchID(controllers[i].ctrl.SessionPath())
	}

	type runtimeValue struct{ status string }
	running := map[string]runtimeValue{}
	for _, controller := range controllers {
		for _, job := range controller.ctrl.Jobs() {
			key := controller.projectKey + "\x00" + controller.sessionID + "\x00" + job.ID
			running[key] = runtimeValue{status: job.Status}
		}
	}
	for i := range items {
		key := items[i].ProjectKey + "\x00" + items[i].Task.SessionID + "\x00" + items[i].Task.JobID
		value, ok := running[key]
		if !ok {
			continue
		}
		items[i].Task.RuntimeState = taskmonitor.RuntimeStateAlive
		switch value.status {
		case "running":
			items[i].Task.State = taskmonitor.TaskStateRunning
		case "done":
			items[i].Task.RuntimeState = taskmonitor.RuntimeStateExited
			items[i].Task.State = taskmonitor.TaskStateSucceeded
		case "failed":
			items[i].Task.RuntimeState = taskmonitor.RuntimeStateExited
			items[i].Task.State = taskmonitor.TaskStateFailed
		case "killed", "interrupted":
			items[i].Task.RuntimeState = taskmonitor.RuntimeStateExited
			items[i].Task.State = taskmonitor.TaskStateCancelled
		}
	}
}

func (a *App) ListTaskEventPage(req TaskEventPageRequest) TaskEventPage {
	out := TaskEventPage{Items: []taskmonitor.TaskEvent{}, NextSequence: req.After}
	if !a.allowedTaskProjectKey(req.ProjectKey) {
		out.Partial = true
		return out
	}
	catalog := taskcatalog.Shared()
	if catalog == nil {
		out.Partial = true
		return out
	}
	page, err := catalog.ListEventPage(a.bootContext(), req.ProjectKey, req.TaskID, req.After, req.Limit)
	if err != nil {
		out.Partial = true
		return out
	}
	return page
}

func (a *App) taskActionProject(key string) (taskcatalog.Project, error) {
	project, ok := a.resolveTaskProject(key)
	if !ok {
		return taskcatalog.Project{}, fmt.Errorf("unknown project key")
	}
	// Catalog may supply a display label only. Never override the allowlisted
	// root — a stale or damaged SQLite projection must not redirect FileStore.
	if catalog := taskcatalog.Shared(); catalog != nil {
		if row, found, err := catalog.Project(a.bootContext(), project.Key); err == nil && found {
			if strings.TrimSpace(row.Label) != "" {
				project.Label = row.Label
			}
		}
	}
	return project, nil
}

func (a *App) StopTaskByKey(req TaskActionRequest) (taskmonitor.ControlResult, error) {
	project, err := a.taskActionProject(req.ProjectKey)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().StopTaskWithKiller(a.bootContext(), project.Root, req.TaskID, req.ExpectedVersion, req.Reason, req.IdempotencyKey,
		desktopTaskJobKiller{app: a, projectDir: project.Root})
}

func (a *App) CancelTaskByKey(req TaskActionRequest) (taskmonitor.ControlResult, error) {
	project, err := a.taskActionProject(req.ProjectKey)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().CancelTaskWithKiller(a.bootContext(), project.Root, req.TaskID, req.ExpectedVersion, req.Reason, req.IdempotencyKey,
		desktopTaskJobKiller{app: a, projectDir: project.Root})
}

func (a *App) RequeueTaskByKey(req TaskActionRequest) (taskmonitor.ControlResult, error) {
	project, err := a.taskActionProject(req.ProjectKey)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().RequeueTask(a.bootContext(), project.Root, req.TaskID, req.ExpectedVersion, req.IdempotencyKey)
}

func (a *App) OpenTaskSessionByKey(req TaskOpenRequest) (taskmonitor.ControlResult, error) {
	project, err := a.taskActionProject(req.ProjectKey)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().OpenTaskSession(a.bootContext(), project.Root, req.TaskID)
}

func (a *App) RebuildTaskCatalog() error {
	if a == nil || a.shuttingDown.Load() {
		return fmt.Errorf("application is shutting down")
	}
	projects := loadProjectsFile()
	items := []taskcatalog.Project{{Root: globalWorkspaceRoot(), Label: projects.GlobalTitle}}
	for _, project := range projects.Projects {
		items = append(items, taskcatalog.Project{Root: project.Root, Label: projectDisplayName(project)})
	}
	return taskcatalog.RebuildSharedCatalog(a.bootContext(), items)
}

// Jobs returns the still-running background jobs for the status bar. It refreshes
// on demand (mount, turn end, and on each notice the frontend receives).
func (a *App) Jobs() []JobView {
	return a.JobsForTab("")
}

func (a *App) JobsForTab(tabID string) []JobView {
	out := []JobView{}
	ctrl := a.ctrlForRuntimeTabID(tabID)
	return a.jobsForCtrl(ctrl, out)
}

// CancelJob stops one running background job in the active tab.
func (a *App) CancelJob(jobID string) (bool, error) {
	return a.CancelJobForTab("", jobID)
}

// CancelJobForTab stops one running background job without relying on whatever
// tab happens to be active when the asynchronous frontend call completes.
func (a *App) CancelJobForTab(tabID, jobID string) (bool, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return false, fmt.Errorf("job id is required")
	}
	if tabID != "" {
		if a.registry.IsTab(tabID) {
			if err := a.CancelRemoteTabJobs(tabID, []string{jobID}); err != nil {
				return false, err
			}
			return true, nil
		}
		ctrl := a.ctrlForRuntimeTabID(tabID)
		if ctrl != nil {
			return cancelJobForController(ctrl, jobID)
		}
		return false, nil
	}
	return cancelJobForController(a.ctrlForRuntimeTabID(tabID), jobID)
}

// CancelSubagentForTab terminates one running foreground (synchronous)
// sub-agent by transcript ref, without relying on whatever tab happens to be
// active when the asynchronous frontend call completes (tl1209). The child
// unwinds through the same cancelled-outcome path a background job's Kill
// uses; the turn itself keeps running. Background jobs are NOT reachable here
// — they keep stopping through CancelJobForTab (jobs.Kill).
func (a *App) CancelSubagentForTab(tabID, ref string) (bool, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return false, fmt.Errorf("subagent ref is required")
	}
	ctrl := a.ctrlForRuntimeTabID(tabID)
	if ctrl == nil {
		return false, nil
	}
	canceller, ok := ctrl.(interface{ CancelSubagent(string) bool })
	if !ok {
		return false, fmt.Errorf("subagent cancellation is unavailable")
	}
	return canceller.CancelSubagent(ref), nil
}

func (a *App) jobsForCtrl(ctrl control.SessionAPI, out []JobView) []JobView {
	if ctrl == nil {
		return out
	}
	for _, v := range ctrl.Jobs() {
		out = append(out, JobView{ID: v.ID, Kind: v.Kind, Label: v.Label, Detail: v.Detail, Status: v.Status, StartedAt: v.StartedAt, Tps: v.Tps, ParentToolCallID: v.ParentToolCallID})
	}
	return out
}

// taskStore is the Store backing the task monitor panel.
func (a *App) taskStore() taskmonitor.WriteStore {
	return taskcatalog.ObservedStore()
}

// taskControl returns the process-wide ControlService backing the task
// monitor panel. A single instance keeps control operations serialized within
// this process (across processes the FileStore's per-task lock still
// arbitrates), and avoids re-creating the service on every Wails call.
func (a *App) taskControl() *taskmonitor.ControlService {
	a.taskCtrlOnce.Do(func() {
		a.taskCtrl = taskmonitor.NewControlService(a.taskStore())
	})
	return a.taskCtrl
}

func (a *App) projectDir() string {
	return a.activeWorkspaceRoot()
}

// taskMonitorTargetForTab snapshots the workspace and session identity owned by
// tabID. Wails dispatches bound calls concurrently, so resolving the active tab
// inside a task operation would allow a later tab switch to retarget it.
func (a *App) taskMonitorTargetForTab(tabID string) (taskMonitorTabTarget, error) {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return taskMonitorTabTarget{}, fmt.Errorf("task monitor tab id is required")
	}

	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	if tab == nil {
		a.mu.RUnlock()
		return taskMonitorTabTarget{}, fmt.Errorf("task monitor tab %q is unavailable", tabID)
	}
	workspaceRoot := strings.TrimSpace(tab.WorkspaceRoot)
	tabSessionPath := strings.TrimSpace(tab.SessionPath)
	ctrl := tab.Ctrl
	leaseKey := tab.SessionLeaseRuntimeKey()
	a.mu.RUnlock()

	projectDir := workspaceRoot
	if projectDir == "" {
		projectDir = "."
	}
	sessionDir := desktopSessionDir(workspaceRoot)
	sessionPath := tabSessionPath
	if ctrl != nil {
		if dir := strings.TrimSpace(ctrl.SessionDir()); dir != "" {
			sessionDir = dir
		}
		if path := strings.TrimSpace(ctrl.SessionPath()); path != "" {
			sessionPath = path
		}
	}
	// During a recovery handoff the lease-backed tab path is newer than the
	// controller path until the controller commits the handoff.
	if tabSessionPath != "" && sessionRuntimeKey(tabSessionPath) == leaseKey {
		sessionPath = tabSessionPath
		sessionDir = filepath.Dir(tabSessionPath)
	} else if ctrl == nil && tabSessionPath != "" {
		sessionDir = filepath.Dir(tabSessionPath)
	}

	target := taskMonitorTabTarget{
		projectDir:  projectDir,
		sessionDir:  sessionDir,
		sessionPath: sessionPath,
	}
	if sessionPath != "" {
		target.sessionID = agent.BranchID(sessionPath)
	}
	return target, nil
}

func (a *App) ListTasks() ([]taskmonitor.TaskSnapshot, error) {
	return a.taskStore().ListTasks(a.ctx, a.projectDir())
}

// CurrentTaskSessionID returns the stable branch ID for the active desktop
// session. Task Monitor uses this as an optional view filter; an empty value
// means that the active tab has no session controller yet.
func (a *App) CurrentTaskSessionID() string {
	_, ctrl := a.activeTabAndCtrl()
	if ctrl == nil {
		return ""
	}
	return agent.BranchID(ctrl.SessionPath())
}

// ListTasksForSession limits the project task view to one desktop session.
// The unfiltered ListTasks method remains for compatibility with existing
// callers and project-wide diagnostics.
func (a *App) ListTasksForSession(sessionID string) ([]taskmonitor.TaskSnapshot, error) {
	tasks, err := a.ListTasks()
	if err != nil || strings.TrimSpace(sessionID) == "" {
		return tasks, err
	}
	return filterTasksBySession(tasks, sessionID), nil
}

// ListTasksForTab returns the task view owned by tabID and filters it to that
// tab's session when one is available. It deliberately avoids active-tab state.
func (a *App) ListTasksForTab(tabID string) ([]taskmonitor.TaskSnapshot, error) {
	target, err := a.taskMonitorTargetForTab(tabID)
	if err != nil {
		return nil, err
	}
	tasks, err := a.taskStore().ListTasks(a.ctx, target.projectDir)
	if err != nil || target.sessionID == "" {
		return tasks, err
	}
	return filterTasksBySession(tasks, target.sessionID), nil
}

func (a *App) GetTask(taskID string) (*taskmonitor.TaskSnapshot, error) {
	return a.taskStore().GetTask(a.ctx, a.projectDir(), taskID)
}

func (a *App) ListTaskEvents(taskID string, afterSequence int) ([]taskmonitor.TaskEvent, error) {
	return a.taskStore().ListEvents(a.ctx, a.projectDir(), taskID, afterSequence)
}

func (a *App) ListTaskEventsForTab(tabID, taskID string, afterSequence int) ([]taskmonitor.TaskEvent, error) {
	target, err := a.taskMonitorTargetForTab(tabID)
	if err != nil {
		return nil, err
	}
	return a.taskStore().ListEvents(a.ctx, target.projectDir, taskID, afterSequence)
}

func (a *App) StopTask(taskID string, expectedVersion uint64, reason, idemKey string) (taskmonitor.ControlResult, error) {
	projectDir := a.projectDir()
	return a.taskControl().StopTaskWithKiller(
		a.ctx, projectDir, taskID, expectedVersion, reason, idemKey,
		desktopTaskJobKiller{app: a, projectDir: projectDir},
	)
}

func (a *App) StopTaskForTab(tabID, taskID string, expectedVersion uint64, reason, idemKey string) (taskmonitor.ControlResult, error) {
	target, err := a.taskMonitorTargetForTab(tabID)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().StopTaskWithKiller(
		a.ctx, target.projectDir, taskID, expectedVersion, reason, idemKey,
		desktopTaskJobKiller{app: a, projectDir: target.projectDir},
	)
}

func (a *App) CancelTask(taskID string, expectedVersion uint64, reason, idemKey string) (taskmonitor.ControlResult, error) {
	projectDir := a.projectDir()
	return a.taskControl().CancelTaskWithKiller(
		a.ctx, projectDir, taskID, expectedVersion, reason, idemKey,
		desktopTaskJobKiller{app: a, projectDir: projectDir},
	)
}

func (a *App) CancelTaskForTab(tabID, taskID string, expectedVersion uint64, reason, idemKey string) (taskmonitor.ControlResult, error) {
	target, err := a.taskMonitorTargetForTab(tabID)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().CancelTaskWithKiller(
		a.ctx, target.projectDir, taskID, expectedVersion, reason, idemKey,
		desktopTaskJobKiller{app: a, projectDir: target.projectDir},
	)
}

func (a *App) RequeueTask(taskID string, expectedVersion uint64, idemKey string) (taskmonitor.ControlResult, error) {
	return a.taskControl().RequeueTask(a.ctx, a.projectDir(), taskID, expectedVersion, idemKey)
}

func (a *App) RequeueTaskForTab(tabID, taskID string, expectedVersion uint64, idemKey string) (taskmonitor.ControlResult, error) {
	target, err := a.taskMonitorTargetForTab(tabID)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().RequeueTask(a.ctx, target.projectDir, taskID, expectedVersion, idemKey)
}

func (a *App) OpenTaskSession(taskID string) (taskmonitor.ControlResult, error) {
	return a.taskControl().OpenTaskSession(a.ctx, a.projectDir(), taskID)
}

func (a *App) OpenTaskSessionForTab(tabID, taskID string) (taskmonitor.ControlResult, error) {
	target, err := a.taskMonitorTargetForTab(tabID)
	if err != nil {
		return taskmonitor.ControlResult{}, err
	}
	return a.taskControl().OpenTaskSession(a.ctx, target.projectDir, taskID)
}

// Use the existing build/swap/lease boundary before accepting a new turn.
// A failed rebuild leaves the previous snapshot visible and rejects this turn.
func (a *App) refreshTabImageCapability(tab *WorkspaceTab) error {
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	current, ok := a.controllerForTab(tab).(imageCapabilitySnapshot)
	if !ok || !current.ImageCapabilityChanged() {
		return nil
	}
	if err := a.rebuildSettingTurnLocked("image input", tab, false, false); err != nil {
		return fmt.Errorf("refresh image input configuration: %w", err)
	}
	return nil
}

// beginTabTurn reserves one tab until its TurnDone fan-out completes.
func (a *App) beginTabTurn(tabID string, reclaim bool, submissionID ...string) (*tabTurnAdmission, control.SessionAPI, error) {
	return a.beginRuntimeTurn(tabID, reclaim, false, submissionID...)
}

func (a *App) beginRuntimeTurn(tabID string, reclaim, detached bool, submissionID ...string) (*tabTurnAdmission, control.SessionAPI, error) {
	for {
		tab, ctrl := a.tabAndCtrlByID(tabID)
		if detached {
			a.mu.RLock()
			tab = a.tabByEventSinkIDLocked(tabID)
			ctrl = nil
			if tab != nil {
				ctrl = tab.Ctrl
			}
			a.mu.RUnlock()
		}
		if a.tabIsReadOnly(tab) {
			return nil, nil, readOnlyChannelErr()
		}
		// Task 539: a session yielding to a remote takeover must not start
		// new turns — the yield completes only when the runtime drains, so a
		// new turn here would defer the takeover indefinitely.
		if sessionYieldActiveForTab(tab) {
			return nil, nil, errTabYieldingToTakeover
		}
		// tl 1266 方向③: 前置实体校验。tab 声称延续的会话 .jsonl 查无（被删/
		// 清理待执行/来自已销毁实例）时拒绝受理并给断开文案——在 ErrTurnRunning
		// 判定之前拦截，消息才不会经降级链排进已死执行体的队列（20261030
		// 用户实锤：点「继续」两次无反应）。重试循环的每个 continue 都会重新
		// 解析 tab 并重过本检查。
		if err := a.sessionEntityAdmissionErrForTab(tab); err != nil {
			return nil, nil, err
		}
		if err := a.workspaceRuntimeAdmissionErr(tab, ctrl); err != nil {
			return nil, nil, err
		}
		// Slow workspace repair stays outside the runtime admission barrier.
		if err := a.ensureTabControllerWorkspace(tab); err != nil {
			return nil, nil, err
		}

		a.runtimeAdmissionMu.RLock()
		abort := func() {
			tab.TurnStartMu.Unlock()
			a.runtimeAdmissionMu.RUnlock()
		}
		tab.TurnStartMu.Lock()
		if a.tabIsReadOnly(tab) {
			abort()
			return nil, nil, readOnlyChannelErr()
		}
		if sessionYieldActiveForTab(tab) {
			abort()
			return nil, nil, errTabYieldingToTakeover
		}
		if reclaim && a.botBridge != nil {
			a.botBridge.ReclaimFromDesktop(tab.ID)
		}
		ctrl = a.controllerForTab(tab)
		if err := a.workspaceRuntimeAdmissionErr(tab, ctrl); err != nil {
			abort()
			return nil, nil, err
		}
		ctrl = a.controllerForTab(tab)
		if err := a.workspaceRuntimeAdmissionErr(tab, ctrl); err != nil {
			abort()
			return nil, nil, err
		}
		if ctrl.RuntimeStatus().Running {
			if waiter, ok := ctrl.(turnFinishingWaiter); ok {
				if done, finishing := waiter.TurnFinishingDone(); finishing {
					// Re-resolve after waiting so close/switch cannot misroute retry.
					abort()
					<-done
					continue
				}
				// Fan-out can end between RuntimeStatus and TurnFinishingDone.
				// Re-check before reporting busy so that completed boundary retries
				// instead of preserving the original false rejection window.
				if !ctrl.RuntimeStatus().Running {
					abort()
					continue
				}
			}
			abort()
			return nil, nil, control.ErrTurnRunning
		}
		if a.ctx != nil {
			needed, err := modelSettingsNeedApply(ctrl)
			if err != nil {
				abort()
				return nil, nil, fmt.Errorf("read saved model settings: %w", err)
			}
			if needed {
				abort()
				if err := a.refreshTabModelSettings(tab); err != nil {
					return nil, nil, err
				}
				continue
			}
		}
		if snapshot, ok := ctrl.(imageCapabilitySnapshot); a.ctx != nil && ok && snapshot.ImageCapabilityChanged() {
			abort()
			if err := a.refreshTabImageCapability(tab); err != nil {
				return nil, nil, err
			}
			continue
		}
		if tab.Sink != nil && !tab.Sink.TryBeginTurn(submissionID...) {
			abort()
			return nil, nil, control.ErrTurnRunning
		}
		if metadata, ok := ctrl.(interface {
			SetTurnEventRoutingMetadata(runtimeEpoch, submissionID string)
		}); ok {
			epoch := ""
			if tab.Sink != nil {
				epoch = tab.Sink.RuntimeEpochSnapshot()
			}
			metadata.SetTurnEventRoutingMetadata(epoch, firstSubmissionID(submissionID))
		}
		return &tabTurnAdmission{app: a, tab: tab}, ctrl, nil
	}
}

// Durable follow-ups are new runs even when a controller dispatches them on
// its own after TurnDone. Resolve the runtime owner again after detach/attach.
func (a *App) beforeInboxDispatch(ctrl *control.Controller) (func(), error) {
	a.mu.RLock()
	var owner *WorkspaceTab
	for _, tab := range a.runtimeTabsLocked() {
		if tab.Ctrl == ctrl {
			owner = tab
			break
		}
	}
	a.mu.RUnlock()
	if owner == nil {
		return nil, control.ErrInboxRuntimeUnpublished
	}
	admission, current, err := a.beginRuntimeTurn(owner.ID, false, true)
	if err != nil {
		return nil, err
	}
	if current != ctrl {
		admission.abort()
		if replacement, ok := current.(*control.Controller); ok {
			go replacement.NotifyInboxRuntimeReady()
		}
		return nil, control.ErrInboxRuntimeUnpublished
	}
	return func() { admission.finish(ctrl) }, nil
}

// Submit runs raw user input as a turn; slash commands and @-references are
// resolved by the controller. Output arrives asynchronously on eventChannel.
func (a *App) Submit(input string) error {
	return a.SubmitToTab("", input)
}

func (a *App) SubmitToTab(tabID, input string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	return a.submitToTab(tabID, input, false)
}

// submitToTab is the shared submit body. fromBridge marks submissions driven
// by the IM takeover bridge; local (frontend) submissions on a taken-over tab
// reclaim remote control first — typing locally is the grab-back gesture.
func (a *App) submitToTab(tabID, input string, fromBridge bool, submissionID ...string) error {
	_, err := a.submitToTabResult(tabID, input, fromBridge, false, submissionID...)
	return err
}

func (a *App) submitToTabResult(tabID, input string, fromBridge, classifyManagement bool, submissionID ...string) (control.SubmitResult, error) {
	// tl2222: a desktop-user submission is the grab-back gesture for a
	// remotely-opened tab — the remote-close marker clears here so a tab the
	// human has adopted can never be closed by the remote side. fromBridge
	// submissions are the remote side talking and must NOT clear it.
	a.clearRemoteOpenedMarker(tabID, fromBridge)
	management := control.SubmitResult{Disposition: control.SubmitManagementHandled}
	trimmed := strings.TrimSpace(input)
	if trimmed == "/reload" {
		tab, _ := a.tabAndCtrlByID(tabID)
		if a.tabIsReadOnly(tab) {
			return control.SubmitResult{}, readOnlyChannelErr()
		}
		if tab == nil {
			return control.SubmitResult{}, a.workspaceNotReadyErr(tab)
		}
		if !fromBridge && a.botBridge != nil {
			a.botBridge.ReclaimFromDesktop(tab.ID)
		}
		return management, a.ReloadRuntime(tab.ID)
	}
	if trimmed == "/effort" || strings.HasPrefix(trimmed, "/effort ") {
		tab, _ := a.tabAndCtrlByID(tabID)
		if a.tabIsReadOnly(tab) {
			return control.SubmitResult{}, readOnlyChannelErr()
		}
		if tab == nil {
			return control.SubmitResult{}, a.workspaceNotReadyErr(tab)
		}
		if !fromBridge && a.botBridge != nil {
			a.botBridge.ReclaimFromDesktop(tab.ID)
		}
		// tl2087: /effort 命令处理随域迁 internal/desktop/effort（RunCommand）。
		a.effortSwitcher().RunCommand(effortSwitchHost{effortFetchHost{a}}, tabID, trimmed)
		return management, nil
	}
	if classifyManagement {
		tab, ctrl := a.tabAndCtrlByID(tabID)
		if a.tabIsReadOnly(tab) {
			return control.SubmitResult{}, readOnlyChannelErr()
		}
		if err := a.workspaceRuntimeAdmissionErr(tab, ctrl); err != nil {
			return control.SubmitResult{}, err
		}
		if err := a.ensureTabControllerWorkspace(tab); err != nil {
			return control.SubmitResult{}, err
		}
		ctrl = a.controllerForTab(tab)
		if ctrl == nil {
			return control.SubmitResult{}, a.workspaceNotReadyErr(tab)
		}
		managementRoute := false
		if classifier, ok := ctrl.(interface {
			ClassifySubmitRoute(input string) control.SubmitDisposition
		}); ok {
			managementRoute = classifier.ClassifySubmitRoute(input) == control.SubmitManagementHandled
		}
		if managementRoute {
			// Management commands still take the tab admission lock so they cannot
			// race an active turn or a controller replacement.
			admission, admittedCtrl, err := a.beginTabTurn(tabID, !fromBridge, submissionID...)
			if err != nil {
				return control.SubmitResult{}, err
			}
			defer admission.abort()
			tab = admission.tab
			a.ensureTabTopicIndexedForUserTurn(tab)
			managementResult := management
			submitBody := func(c control.SessionAPI) {
				if submitter, supported := c.(interface {
					SubmitDisplayWithResult(display, input string) control.SubmitResult
				}); supported {
					managementResult = submitter.SubmitDisplayWithResult(input, input)
				} else {
					c.SubmitDisplay(input, input)
				}
			}
			submitBody(admittedCtrl)
			started := admission.finish(admittedCtrl)
			// tl1342: the write-authority gate refuses management submissions the
			// same way it refuses turns (submitCommandOrTurn runs the gate for
			// every Submit*) — the retry is equally valid here.
			a.retryTabTurnAfterStaleWriteAuthority(admission, admittedCtrl, started, !fromBridge, submissionID, func(_ *tabTurnAdmission, c control.SessionAPI) {
				submitBody(c)
			})
			return managementResult, nil
		}
	}
	admission, ctrl, err := a.beginTabTurn(tabID, !fromBridge, submissionID...)
	if err != nil {
		return control.SubmitResult{}, err
	}
	defer admission.abort()
	tab := admission.tab
	a.ensureTabTopicIndexedForUserTurn(tab)
	result := control.SubmitResult{Disposition: control.SubmitTurnStarted}
	// tl2136：决策模式注入块已迁 system prompt 尾部恒注入（boot 两个组装点：
	// boot 主路径 + 压缩后 memoryReload），提交路径不再前置任何块——消息侧
	// arm/pending/CAS/rearm 状态机整套拆除，提交面回归纯 (input, input)。
	// submitTurnBody submits the prepared (display, input) pair and harvests
	// the admission receipt. Shared verbatim by the first attempt and the
	// tl1342 retry so the two can never drift.
	submitTurnBody := func(c control.SessionAPI) {
		if submitter, ok := c.(interface {
			SubmitDisplayWithResult(display, input string) control.SubmitResult
		}); ok {
			result = submitter.SubmitDisplayWithResult(input, input)
		} else {
			c.SubmitDisplay(input, input)
		}
		// 任务900（上游 #9806/PR10781 语义）：受理锁释放后 tab 可能已换上重建后
		// 的控制器，替换者不持有本次提交的 receipt。ctrl 是受理本提交的那个控制
		// 器（beginTabTurn 返回），turn id 在 Submit 返回时已同步入账（spawnGuarded
		// → prepareTurnAdmission → ledger.Begin），这里直接取走，调用方无需再向
		// 重解析出的控制器查询。
		if result.TurnID == "" && firstSubmissionID(submissionID) != "" {
			if admitted, ok := c.(interface{ TurnIDForSubmission(string) string }); ok {
				result.TurnID = admitted.TurnIDForSubmission(firstSubmissionID(submissionID))
			}
		}
		// tl2256 R4 B1: harvest the admission-time minted transcript id the same
		// way as the turn id — one synchronous read after Submit returned.
		if result.MessageID == "" && firstSubmissionID(submissionID) != "" {
			if admitted, ok := c.(interface{ MessageIDForSubmission(string) string }); ok {
				result.MessageID = admitted.MessageIDForSubmission(firstSubmissionID(submissionID))
			}
		}
	}
	submitTurnBody(ctrl)
	started := admission.finish(ctrl)
	// tl1342: the UI send surface. A stale write authority made the gate drop
	// this input before admission (a warn notice is all the void Submit*
	// contract ever reports); heal through the 1311/1201 repair seam and rerun
	// the exact submission once on a fresh admission. The retry deliberately
	// happens AFTER finish released turnStartMu — the retry's own beginTabTurn
	// re-occupies the sink reservation cancelTurnStart cleared.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, !fromBridge, submissionID, func(_ *tabTurnAdmission, c control.SessionAPI) {
		submitTurnBody(c)
	})
	return result, nil
}

// submitUserTurnToTabWithSink 与 submitHeartbeatTurnToTabWithSink 共用
// submitTurnToTabWithSinkBody 受理体（tl1780 双胞胎合并）：tab 受理锁、bot
// sink 换装、话题索引、提交、finish、未受理时清 sink，逐行等价。两入口仅差
// 提交动作一行（普通回合 vs 心跳回合）。tl2081：submit 闭包加收 tab——心跳
// 入口要在提交前给心跳自有会话补注册 identityType=heartbeat（自动化桶数据
// 生产者）。注：user 入口当前全仓无调用者（唯一活入口是心跳引擎调用的
// heartbeat 版），入口按任务书保留候拍板。
func (a *App) submitTurnToTabWithSinkBody(tabID, input string, forwarder event.Sink, submit func(tab *tabcore.WorkspaceTab, c control.SessionAPI)) bool {
	admission, ctrl, err := a.beginTabTurn(tabID, false)
	if err != nil {
		return false
	}
	defer admission.abort()
	tab := admission.tab
	var generation uint64
	if forwarder != nil {
		generation = tab.Sink.SetBotSink(forwarder)
	}
	a.ensureTabTopicIndexedForUserTurn(tab)
	submit(tab, ctrl)
	started := admission.finish(ctrl)
	if !started && forwarder != nil {
		tab.Sink.ClearBotSink(generation)
	}
	return started
}

func (a *App) submitUserTurnToTabWithSink(tabID, input string, forwarder event.Sink) bool {
	return a.submitTurnToTabWithSinkBody(tabID, input, forwarder, func(_ *tabcore.WorkspaceTab, c control.SessionAPI) {
		c.SubmitUserTurn(input, input)
	})
}

// submitHeartbeatTurnToTabWithSink is submitUserTurnToTabWithSink for
// scheduled runs (task 1062): the turn is identical in every respect except
// its context carries the heartbeat-turn marker, which gives asks fired during
// the run the short unattended backstop instead of the attended unbounded
// wait. Called by the heartbeat engine for every run — regular tasks and
// autopilot-guard wakes alike.
//
// tl2081（AC2.1 自动化桶数据生产者）：提交前给心跳自有会话补注册
// identityType=heartbeat。作用域沿用 task-17 origin 戳的判定
// （isHeartbeatTopicSession）——只有调度器自建的心跳话题才注册；复用模式绑
// 定的用户会话（task 437）绝不改身份，否则它的来信会被误分拣进自动化桶、
// 准入来源也被翻成 system。注册幂等（SetSessionIdentityType 同值零写盘），
// 每次心跳回合自愈一次，历史遗留的未注册会话随下一次运行自动补齐。
func (a *App) submitHeartbeatTurnToTabWithSink(tabID, input string, forwarder event.Sink) bool {
	return a.submitTurnToTabWithSinkBody(tabID, input, forwarder, func(tab *tabcore.WorkspaceTab, c control.SessionAPI) {
		stampHeartbeatIdentityForSubmit(a, tab)
		c.SubmitHeartbeatTurn(input, input)
	})
}

// stampHeartbeatIdentityForSubmit stamps identityType=heartbeat on the tab's
// session when the bound topic carries the task-17 heartbeat origin stamp.
// Package-level on purpose (cascadeDelegateFor 先例): a procedural helper, not
// App surface — the method ratchet stays at baseline. Best-effort: a failure
// logs and never blocks the scheduled turn (SetSessionIdentityType is
// idempotent — same-value stamps cost no write).
func stampHeartbeatIdentityForSubmit(a *App, tab *tabcore.WorkspaceTab) {
	if a == nil || tab == nil || strings.TrimSpace(tab.SessionPath) == "" {
		return
	}
	if !a.isHeartbeatTopicSession(tab.TopicID) {
		return // a user-owned (reuse-bound) session keeps its own identity
	}
	if _, err := agent.SetSessionIdentityType(tab.SessionPath, sessioncollab.IdentityHeartbeat, ""); err != nil {
		log.Printf("[heartbeat] identity registration failed for %s: %v", tab.SessionPath, err)
	}
}

// RunShell executes a shell command directly (bypassing the model) and streams
// output as events on eventChannel.
func (a *App) RunShell(command string) error {
	return a.RunShellForTab("", command)
}

func (a *App) RunShellForTab(tabID, command string) error {
	admission, ctrl, err := a.beginTabTurn(tabID, true)
	if err != nil {
		return err
	}
	defer admission.abort()
	tab := admission.tab
	a.ensureTabTopicIndexedForUserTurn(tab)
	ctrl.RunShell(command)
	admission.finish(ctrl)
	return nil
}

// SubmitDisplay runs input as a turn while recording a shorter UI-only display
// string for the saved desktop transcript. The model still receives input.
// emitBackendSubmittedUserInput announces a backend-driven direct submission's
// user row on the tab's visible event stream (task 734, issue #42). The wire
// protocol's only user-message channel is the UserInput event (task 580), and
// today only the durable-inbox claim path emits it: composer submissions
// render their row optimistically, but a backend caller (one-click analysis)
// submits through SubmitToTab with no composer on the other end — the row
// stayed invisible until the next history reload. Best-effort by the same
// contract as the inbox emission: a missing tab or blank display must never
// fail the submission that already succeeded.
func (a *App) emitBackendSubmittedUserInput(tabID, display string) {
	if a == nil || strings.TrimSpace(display) == "" {
		return
	}
	tab, _ := a.tabAndCtrlByID(tabID)
	if tab == nil {
		return
	}
	tab.Sink.Emit(event.Event{Kind: event.UserInput, Text: display})
}

func (a *App) SubmitDisplay(display, input string) error {
	return a.SubmitDisplayToTab("", display, input)
}

func (a *App) SubmitDisplayToTab(tabID, display, input string) error {
	return a.submitDisplayToTab(tabID, display, input, "")
}

func (a *App) SubmitDeliveryRecoveryToTab(tabID, display, input string) error {
	return a.submitDeliveryRecoveryToTab(tabID, display, input, "")
}

func (a *App) SubmitInvocationsToTab(tabID, display, input string, invocations []InvocationRequest) error {
	return a.submitInvocationsToTab(tabID, display, input, invocations, "")
}

func (a *App) submitInitialGoalToLocalTab(
	tabID, toolApprovalMode, goal, display, input string,
	invocations []InvocationRequest,
	submissionID ...string,
) ([]string, error) {
	admission, ctrl, err := a.beginTabTurn(tabID, true, submissionID...)
	if err != nil {
		return []string{}, err
	}
	defer admission.abort()

	tab := admission.tab
	toolApprovalMode = normalizeToolApprovalMode(toolApprovalMode)
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return []string{}, fmt.Errorf("goal is required")
	}
	a.mu.Lock()
	if a.tabs[tab.ID] != tab {
		a.mu.Unlock()
		return []string{}, a.workspaceNotReadyErr(nil)
	}
	tab.ToolApprovalMode = toolApprovalMode
	tab.Goal = goal
	tab.Mode = tabModeFromAxes(false, toolApprovalMode == control.ToolApprovalYolo)
	a.saveTabsLocked()
	a.mu.Unlock()

	ctrl.SetPlanMode(false)
	drained := applyTabToolApprovalModeToController(ctrl, toolApprovalMode)
	syncTabGoalToController(ctrl, goal)
	a.ensureTabTopicIndexedForUserTurn(tab)
	if len(invocations) > 0 {
		ctrl.SubmitInvocationDisplay(display, input, controlInvocationRequests(invocations))
	} else {
		ctrl.SubmitDisplay(display, input)
	}
	started := admission.finish(ctrl)
	// tl1342: goal activation submits through the same gated Submit* family;
	// a stale write authority drops the first turn silently here too.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, submissionID, func(_ *tabTurnAdmission, c control.SessionAPI) {
		if len(invocations) > 0 {
			c.SubmitInvocationDisplay(display, input, controlInvocationRequests(invocations))
		} else {
			c.SubmitDisplay(display, input)
		}
	})
	return drained, nil
}

// SubmitInitialGoalToTab activates a Goal and submits its first turn on the
// requested tab.
func (a *App) SubmitInitialGoalToTab(
	tabID, goal, display, input string,
	invocations []InvocationRequest,
	collaborationMode, toolApprovalMode string,
) ([]string, error) {
	if err := validateInvocationTurnInput(input, invocations); err != nil {
		return []string{}, err
	}
	return a.submitInitialGoalToLocalTab(
		tabID, toolApprovalMode, goal, display, input, invocations,
	)
}

func (a *App) SubmitEditedDisplayToTab(tabID, display, input, original string) error {
	return a.submitEditedDisplayToTab(tabID, display, input, original, "")
}

func (a *App) bindControllerDisplayRecorder(ctrl control.SessionAPI) {
	if ctrl == nil {
		return
	}
	ctrl.SetDisplayRecorder(func(content, display string) {
		dir := ctrl.SessionDir()
		if dir == "" {
			dir = config.SessionDir()
		}
		_ = recordSessionDisplay(dir, ctrl.SessionPath(), content, display)
	})
}

// Cancel aborts the in-flight turn.
func (a *App) Cancel() {
	a.CancelTab("")
}

func (a *App) CancelTab(tabID string) {
	if ctrl := a.ctrlByTabID(tabID); ctrl != nil {
		ctrl.Cancel()
	}
}

// CancelStopForTab stops the turn that is live in this tab at press time.
// tl2567 停止简化: the press pins the session, the tab binding and the live
// turn exactly like the targeted InterruptTurnForTab/gateway stop — the old
// unnumbered escalation entry (which advanced a level per press and could
// reach past a turn that rotated mid-flight) is retired. A repeat press while
// the stop is already in flight rides the same idempotent controller entry
// and returns the same handling state; a turn that rotated between the status
// read and the controller decision is refused (errStopTurnChanged), never
// chased. Controllers without the targeted half (older builds, fakes) keep
// their legacy entry; controllers without any escalation half fall back to
// the ordinary cancel. tl1514 验收③: the fallback is announced, never
// silent — a log-only degradation used to be indistinguishable from "stop
// delivered", so a wedged turn whose presses all degraded kept its L1
// semantics with no trace naming why.
// tl1931 档①: returns an error when no controller can receive the stop
// (another process owns the turn → owner_elsewhere; otherwise workspace not
// ready) instead of silently swallowing the click as a no-op.
func (a *App) CancelStopForTab(tabID string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		if work := a.ActiveWorkForTab(tabID); work.Running || work.Cancellable || len(work.Jobs) > 0 {
			// owner_elsewhere rides the same coded-error contract
			// inboxCancel.ts already decodes ("stop it there, or wait").
			return &inboxCodedError{code: "owner_elsewhere", cause: errors.New("session is running in another process")}
		}
		return a.workspaceNotReadyErr(tab)
	}
	if targeted, ok := ctrl.(boundStopController); ok {
		turnID := strings.TrimSpace(targeted.RuntimeStatus().TurnID)
		if turnID == "" {
			// No live turn at press time: the controller's own coded no-op
			// receipt (log + runtime-mirror refresh) — never a silent
			// swallow, never a fabricated cancelling event.
			return cancelStopReceiptFallback(ctrl)
		}
		target, err := a.desktopStopTarget(tabID, turnID)
		if err != nil {
			return err
		}
		if _, matched := targeted.CancelStopIfTurn(turnID, target.path, func() func() {
			return target.lockStopBinding(a, tabID)
		}); !matched {
			return errStopTurnChanged
		}
		return nil
	}
	if legacy, ok := ctrl.(interface{ CancelStop() }); ok {
		legacy.CancelStop()
		return nil
	}
	// tl1999 (CodeQL go/clear-text-logging #347): the controller object graph
	// is modeled as sensitive-carrying (the APIKeyEnv field write in
	// internal/cli repairInvalidProviderKeyEnvs taints the whole struct — the
	// query's "tainted write taints the entire struct" step), and fmt.Sprintf
	// is a taint passthrough regardless of the %T verb, so the old
	// fmt.Sprintf("%T", ctrl) kept a live flow to the logger sink and the
	// inline // codeql[...] suppression comment is not honored for this
	// query. controllerFamilyForLog emits string literals only — there is no
	// data-flow edge from ctrl into its result — so the source→sink path is
	// cut instead of annotated.
	slog.Warn("desktop: escalation interface missing; stop fell back to the plain cancel (tl1514 验收③)",
		"tab_id", tabID,
		"controller_family", controllerFamilyForLog(ctrl),
		"action", "plain_cancel_no_ladder")
	ctrl.Cancel()
	return nil
}

// cancelStopReceiptFallback drives the no-turn stop receipt through the
// controller's own single-stop entry when one exists, degrading to the plain
// cancel receipt otherwise. Both shapes log the coded receipt and refresh the
// runtime mirror; neither fabricates turn traffic for a turn that is gone.
func cancelStopReceiptFallback(ctrl control.SessionAPI) error {
	if noTurn, ok := ctrl.(interface{ CancelStop() }); ok {
		noTurn.CancelStop()
		return nil
	}
	ctrl.Cancel()
	return nil
}

// CancelTabWithResult stops whatever runs in this tab and reports the outcome.
// A tab whose controller is absent but whose active work is visible still has
// a running turn — it belongs to another process (heartbeat, serve pool, a
// second writer), so the frontend says so rather than reporting a failure.
func (a *App) CancelTabWithResult(tabID string) CancelTabResult {
	if ctrl := a.ctrlByTabID(tabID); ctrl != nil {
		if st := ctrl.RuntimeStatus(); st.Running || st.Cancellable || st.PendingPrompt || st.BackgroundJobs > 0 {
			ctrl.Cancel()
			return CancelTabResult{TabID: tabID, Cancelled: true}
		}
	}
	if work := a.ActiveWorkForTab(tabID); work.Running || work.Cancellable || len(work.Jobs) > 0 {
		return CancelTabResult{TabID: tabID, OwnerElsewhere: true}
	}
	return CancelTabResult{TabID: tabID, NoRunningTurn: true}
}

// Steer sends mid-turn guidance to the agent without interrupting the in-flight request.
func (a *App) Steer(text string) error {
	return a.SteerForTab("", text)
}

// SteerForTab sends mid-turn guidance to a specific tab's active agent turn.
// A rejected steer is returned to the frontend so its guidance shelf retains
// the text and submits it as a regular follow-up after the turn completes.
func (a *App) SteerForTab(tabID, text string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	if err := a.ensureTabControllerWorkspace(tab); err != nil {
		return err
	}
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	steerer, ok := ctrl.(interface{ TrySteer(string) bool })
	if !ok {
		return fmt.Errorf("this runtime cannot accept mid-turn guidance")
	}
	if !steerer.TrySteer(text) {
		return fmt.Errorf("the turn ended before guidance could be applied; it will remain queued for the next turn")
	}
	return nil
}

func (a *App) tabAndCtrlByID(tabID string) (*WorkspaceTab, control.SessionAPI) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	if tab == nil {
		a.mu.RUnlock()
		return nil, nil
	}
	ctrl := tab.Ctrl
	retryStartup := ctrl == nil && (tab.StartupErrLeaseHeld || tab.ModelApplication.StartupRetry)
	a.mu.RUnlock()
	if retryStartup && a.tryRecoverStartupLeaseHeldTab(tab) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		if a.tabs[tab.ID] != tab {
			return nil, nil
		}
		return tab, tab.Ctrl
	}
	return tab, ctrl
}

// activeTabAndCtrl snapshots the active tab and its controller in one locked
// read, so callers never do a check-then-use on tab.Ctrl after the lock is
// released (a rebuild can swap the controller in between).
func (a *App) activeTabAndCtrl() (*WorkspaceTab, control.SessionAPI) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.activeTabLocked()
	if tab == nil {
		return nil, nil
	}
	return tab, tab.Ctrl
}

// The WithID entry points correlate one optimistic desktop user item with the
// raw TurnDone produced by the turn that this call actually admits.
func (a *App) SubmitToTabWithID(tabID, input, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	return a.submitToTab(tabID, input, false, submissionID)
}

func (a *App) SubmitDisplayToTabWithID(tabID, display, input, submissionID string) error {
	return a.submitDisplayToTab(tabID, display, input, submissionID)
}

func (a *App) submitDisplayToTab(tabID, display, input, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	timedSubmitStage("controller_submit", func() { ctrl.SubmitDisplay(display, input) })
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: a stale write authority dropped this input at the gate; heal and
	// retry once on a fresh admission (see turn_write_authority_retry.go).
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitDisplay(display, input)
	})
	return nil
}

func (a *App) SubmitDeliveryRecoveryToTabWithID(tabID, display, input, submissionID string) error {
	return a.submitDeliveryRecoveryToTab(tabID, display, input, submissionID)
}

func (a *App) submitDeliveryRecoveryToTab(tabID, display, input, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	timedSubmitStage("controller_submit", func() { ctrl.SubmitDeliveryRecovery(display, input) })
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: the banner "inputs that did not reach the conversation" resend
	// rides this surface — the same stale heal + single retry applies, so the
	// recovery itself must not die on the very gate it recovers from.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitDeliveryRecovery(display, input)
	})
	return nil
}

func (a *App) SubmitInvocationsToTabWithID(tabID, display, input string, invocations []InvocationRequest, submissionID string) error {
	return a.submitInvocationsToTab(tabID, display, input, invocations, submissionID)
}

func (a *App) submitInvocationsToTab(tabID, display, input string, invocations []InvocationRequest, submissionID string) error {
	if err := validateInvocationTurnInput(input, invocations); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	requests := controlInvocationRequests(invocations)
	timedSubmitStage("controller_submit", func() {
		ctrl.SubmitInvocationDisplay(display, input, requests)
	})
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: same stale heal + single retry as the other WithID surfaces.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitInvocationDisplay(display, input, requests)
	})
	return nil
}

func (a *App) SubmitInitialGoalToTabWithID(
	tabID, goal, display, input string,
	invocations []InvocationRequest,
	collaborationMode, toolApprovalMode, submissionID string,
) ([]string, error) {
	if err := validateInvocationTurnInput(input, invocations); err != nil {
		return []string{}, err
	}
	return a.submitInitialGoalToLocalTab(
		tabID, toolApprovalMode, goal, display, input, invocations, submissionID,
	)
}

func (a *App) SubmitEditedDisplayToTabWithID(tabID, display, input, original, submissionID string) error {
	return a.submitEditedDisplayToTab(tabID, display, input, original, submissionID)
}

func (a *App) submitEditedDisplayToTab(tabID, display, input, original, submissionID string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	var admission *tabTurnAdmission
	var ctrl control.SessionAPI
	var beginErr error
	timedSubmitStage("begin_tab_turn", func() {
		admission, ctrl, beginErr = a.beginTabTurn(tabID, true, submissionID)
	})
	if beginErr != nil {
		return beginErr
	}
	defer admission.abort()
	tab := admission.tab
	timedSubmitStage("topic_index", func() { a.ensureTabTopicIndexedForUserTurn(tab) })
	timedSubmitStage("controller_submit", func() { ctrl.SubmitEditedDisplay(display, input, original) })
	started := false
	timedSubmitStage("admission_finish", func() { started = admission.finish(ctrl) })
	// tl1342: same stale heal + single retry as the other WithID surfaces.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, []string{submissionID}, func(_ *tabTurnAdmission, c control.SessionAPI) {
		c.SubmitEditedDisplay(display, input, original)
	})
	return nil
}

// noteTurnTraceFrontendMetrics 是 ReportFrontendLog 的 turn-metrics 分支：
// 解析前端回传行、并入 hub、安排一次延迟保存兜底（前端行晚于 TurnDone
// 的既有保存到达）。
func (a *App) noteTurnTraceFrontendMetrics(message, detail string) {
	rec, tabID := parseTurnMetricsDetail(detail)
	if rec == nil {
		return
	}
	tab := a.tabByID(tabID)
	if tab == nil {
		return
	}
	sp := tabCurrentSessionPath(tab)
	if sp == "" {
		return
	}
	tabcore.AppTurnTraceHub.NoteFrontendMetrics(sp, *rec)
	procutil.GoSafe("turnTraceDelayedSave", func() {
		time.AfterFunc(1500*time.Millisecond, func() {
			// 会话可能已切换/关闭：重新解析当前路径，找不到就放弃（记录仍在
			// hub，随下一次生命周期保存带出）。
			if cur := a.tabByID(tabID); cur != nil {
				if curSp := tabCurrentSessionPath(cur); curSp != "" {
					_ = saveTelemetry(curSp+".telemetry.json", tabTelemetrySnapshotFor(cur))
				}
			}
		})
	}, a.panicSink)
}

// retryTabTurnAfterStaleWriteAuthority is the tl1342 single cooldown retry on
// the desktop submission surfaces. Call it where admission.finish runs, with:
//
//   - admission/ctrl: the first attempt's admission token and admitting
//     controller;
//   - started: admission.finish's return — a started turn owns the gate and is
//     never retried (a stale probe next to a running turn is mid-turn
//     staleness, not a dropped input; healing under a live turn could disturb
//     it);
//   - reclaim/submissionID: the exact beginTabTurn arguments the surface used,
//     so the retry re-runs the full admission (turnStartMu, runtime admission,
//     sink tryBeginTurn — the first finish's started=false already released the
//     sink reservation via cancelTurnStart, which is what makes the retry's
//     tryBeginTurn land);
//   - resubmit: the surface's own submit body against a fresh admission.
//
// Retry contract: exactly one attempt, only after a successful heal. A refused
// heal (live holder elsewhere, tab gone) keeps the pre-tl1342 behavior — the
// dropped submission stays a warn notice the banner recovery already covers.
func (a *App) retryTabTurnAfterStaleWriteAuthority(
	admission *tabTurnAdmission,
	ctrl control.SessionAPI,
	started bool,
	reclaim bool,
	submissionID []string,
	resubmit func(*tabTurnAdmission, control.SessionAPI),
) {
	// admission.released==true here is the REQUIRED state (the caller finished
	// the first attempt, releasing turnStartMu and the sink reservation), not a
	// guard condition — this retry must run strictly after finish.
	if admission == nil || started || !submissionRefusedByStaleWriteAuthority(ctrl) {
		return
	}
	tab := admission.tab
	if tab == nil {
		return
	}
	tabID := tab.ID
	if !a.healCollabTargetWriteAuthority(tabID) {
		slog.Warn("desktop: submit refused at the write-authority gate and the heal declined",
			"tab", tabID, "reason", "write_authority_heal_declined")
		return
	}
	if staleWriteAuthoritySubmitRetryCooldown > 0 {
		time.Sleep(staleWriteAuthoritySubmitRetryCooldown)
	}
	retryAdmission, retryCtrl, err := a.beginTabTurn(tabID, reclaim, submissionID...)
	if err != nil {
		// Healed but the gate is genuinely busy again (a heartbeat or takeover
		// turn slipped in during the cooldown). The heal itself succeeded; the
		// next real submit flows normally, and this input stays on the banner
		// recovery path like any other refused submit.
		//
		// tl2112 (CodeQL go/clear-text-logging #360): beginTabTurn can return
		// config-validation errors (carrying provider APIKeyEnv) or startup
		// errors via refreshTabModelSettings/refreshTabImageCapability/
		// workspaceRuntimeAdmissionErr; logging err verbatim lets a
		// sensitive-tainted error reach slog. retryAdmissionErrKind emits
		// string literals only (tl1999 precedent), cutting the source->sink
		// data-flow edge while keeping failure classification actionable.
		slog.Warn("desktop: write authority healed but the retry admission failed",
			"tab", tabID, "err_kind", retryAdmissionErrKind(err))
		return
	}
	defer retryAdmission.abort()
	resubmit(retryAdmission, retryCtrl)
	retryStarted := retryAdmission.finish(retryCtrl)
	if retryStarted {
		slog.Info("desktop: stale write authority healed, submission retried on a fresh admission",
			"tab", tabID)
		if retryTab := retryAdmission.tab; retryTab != nil && retryTab.Sink != nil {
			retryTab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo,
				Code: noticeCodeWriteAuthorityRecovered, Text: noticeWriteAuthorityAutoRetried})
		}
	}
}

// retryAdmissionErrKind classifies a beginTabTurn rejection into a constant
// label for structured logs WITHOUT deriving any output bytes from err
// (tl2112, CodeQL go/clear-text-logging #360; same literal-only barrier shape
// as controllerFamilyForLog in tl1999).
func retryAdmissionErrKind(err error) string {
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, control.ErrTurnRunning):
		return "turn_running"
	case errors.Is(err, errTabYieldingToTakeover):
		return "yielding_to_takeover"
	case errors.Is(err, errSessionDisconnected):
		return "session_disconnected"
	case errors.Is(err, context.Canceled):
		return "context_canceled"
	case errors.Is(err, context.DeadlineExceeded):
		return "context_deadline_exceeded"
	case errors.Is(err, agent.ErrSessionLeaseHeld):
		return "session_lease_held"
	}
	msg := err.Error()
	switch {
	case msg == readOnlyChannelErr().Error():
		return "read_only_channel"
	case strings.HasPrefix(msg, "workspace cleanup is in progress"):
		return "workspace_cleanup"
	case strings.HasPrefix(msg, "workspace merge-back is in progress"):
		return "workspace_merge"
	case strings.HasPrefix(msg, "workspace identity is unavailable"):
		return "workspace_identity_unavailable"
	case strings.HasPrefix(msg, "workspace is still starting"):
		return "workspace_starting"
	case strings.HasPrefix(msg, "workspace failed to start"):
		return "workspace_start_failed"
	case strings.HasPrefix(msg, "workspace failed to restart"):
		return "workspace_restart_failed"
	case strings.HasPrefix(msg, "read saved model settings:"):
		return "model_settings_read_failed"
	case strings.HasPrefix(msg, "model settings were saved but this session could not apply them:"):
		return "model_settings_apply_failed"
	case strings.HasPrefix(msg, "refresh image input configuration:"):
		return "image_capability_refresh_failed"
	default:
		return "admission_other"
	}
}

// NotifyAskInteractionForTab forwards the ask panel's first selection or typed
// edit (task 806 要素①) to the tab's controller, which stops the reversible
// ask's auto-decide timer. Fire-and-forget: an unknown tab, a missing
// controller, or a prompt class without a timer is a silent no-op — the worst
// case is the pre-806 plain wait/timeout behavior, never an error surfaced to
// the user.
func (a *App) NotifyAskInteractionForTab(tabID, id string) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return
	}
	ctrl.NotifyAskInteraction(id)
}

// NotifyAskActivityForTab forwards panel hover (mousemove on the ask panel;
// task 844) to the tab's controller, which resets the reversible ask's
// auto-decide window — "the user is reading" — bounded by the controller's
// absolute hover budget, so continuous movement cannot defer the auto-decide
// forever. Same fire-and-forget posture as the interaction hop above.
func (a *App) NotifyAskActivityForTab(tabID, id string) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return
	}
	ctrl.NotifyAskActivity(id)
}

// NotifyAskTakeoverForTab forwards the ask panel's takeover toggle (task 849)
// to the tab's controller: true parks the reversible ask's auto-decide timer
// and its absolute hover budget outright — the user explicitly declared
// themselves present, so the ask waits indefinitely no matter how long they
// think — and since tl1408 it parks the autopilot high-risk window as well
// (the incident this closes: the high-risk panel surfaced the button, the
// backend answered false, the button rolled back and the 15s countdown
// expired beneath the user's hands). false releases the takeover, re-arming a
// fresh window. Unlike the two hops above this one reports back: false means
// no timed ask consumed the toggle (attended ask, high-risk ask without a
// held window outside autopilot, unknown/expired ID), which is the frontend's
// cue to roll its button state back so the panel never shows a takeover the
// backend is not honoring.
func (a *App) NotifyAskTakeoverForTab(tabID, id string, taking bool) bool {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return false
	}
	return ctrl.NotifyAskTakeover(id, taking)
}

// noteBackgroundAskToast fires the task-991 reminder when an AskRequest lands
// on a tab that is provably not the active one. Conservative on every edge:
// no active tab (startup/replay) or a self-addressed event emits nothing, so
// the toast can never fire for a panel the user is already looking at.
func (a *App) noteBackgroundAskToast(tabID string, e event.Event, emit func(string, ...any)) {
	if a == nil || tabID == "" || e.Ask.ID == "" {
		return
	}
	a.mu.RLock()
	active := a.activeTabID
	a.mu.RUnlock()
	// Only a positively-known background tab toasts: with no active tab the
	// surface state is unknown (startup replay), and guessing "background"
	// there would re-toast every pending ask on every reopen.
	if active == "" || active == tabID {
		return
	}
	summary := ""
	if len(e.Ask.Questions) > 0 {
		summary = clipAskSummary(e.Ask.Questions[0].Prompt)
	}
	log.Printf("[ask-panel] background ask surfaced as toast tab=%s ask=%s waitMs=%d", tabID, e.Ask.ID, e.Ask.AutoDecideWaitMs)
	emit(askBackgroundNoticeEvent, AskBackgroundNotice{
		TabID:   tabID,
		AskID:   e.Ask.ID,
		WaitMs:  e.Ask.AutoDecideWaitMs,
		Summary: summary,
	})
}

// NotifyAskReattachForTab (task 991) is the toast-click hop: the user is
// coming to look at the panel, so the timed wait re-arms a fresh window and a
// fresh hover budget — the same re-presented semantics a session reopen uses
// (task 178). Deliberately NOT the task-806 interaction signal: a click that
// switches tabs must not stop the timer outright, or "clicked, then walked
// away" would hang the run forever; the fresh window still decides if the
// user never arrives. Fire-and-forget like the rest of the ask-signal bridge:
// unknown tab, missing controller, or a prompt class without a timer is a
// silent no-op.
func (a *App) NotifyAskReattachForTab(tabID, id string) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil || id == "" {
		return
	}
	if notifier, ok := ctrl.(interface{ NotifyAskReattached(string) }); ok {
		notifier.NotifyAskReattached(id)
	}
}

// boundedContextUsageCompute runs the controller-derived gauge read bounded
// by contextUsageReadTimeout (task 882). The direct read runs on its own
// goroutine; if it exceeds the cap, the switch does not wait: the last cached
// value is served (or a defined default on the first read, before any cache
// exists - used/window zero means no data yet, which the gauge hides) and a
// warn log plus a tab notice record the fallback, so a degraded sample is
// diagnosable instead of silently slow. The stage tag matches the frontend's
// switch-tab ancillary batch name so the warn line pairs with the
// "switch-tab:ancillary context" timing breadcrumb.
func (a *App) boundedContextUsageCompute(tabID string, ctrl control.SessionAPI) contextUsageCompute {
	limit := a.contextUsageReadLimit()
	// tl2255: the read's session identity, captured before the goroutine so the
	// cache entry carries the session it was computed against.
	sessionPath := ctrl.SessionPath()
	// Buffered channel: once the timeout branch has returned, the late send
	// lands in the buffer and the goroutine exits - an abandoned read never
	// leaks on the send, and its storeContextUsageCache still lands.
	done := make(chan contextUsageCompute, 1)
	go func() {
		compute := a.contextUsageComputeRun(ctrl)
		a.storeContextUsageCache(tabID, sessionPath, compute)
		done <- compute
	}()
	select {
	case compute := <-done:
		a.contextUsageNoticeCleared(tabID)
		return compute
	case <-time.After(limit):
		if cached, at, ok := a.cachedContextUsageForTab(tabID, sessionPath); ok {
			// A fallback hit is not an error for the caller - the switch must
			// go through - but it must leave a trace, or the multi-second
			// stalls that motivated task 882 would stay invisible forever.
			// 任务 1021: the notice trace is DEDUPED per tab — a session whose
			// gauge read blocks for minutes (a live compaction recomputes the
			// full transcript on every read) used to fire this notice once per
			// ancillary batch, flooding the transcript with identical lines.
			// The warn log keeps every occurrence; the notice reports the
			// FIRST timeout and a folded count once a read finally succeeds
			// (contextUsageNoticeCleared).
			slog.Warn("desktop: context usage read timed out; serving cached value",
				"tab", tabID, "stage", "switch-tab:ancillary context",
				"limit", limit, "cache_age", time.Since(at).Round(time.Millisecond))
			if first, _ := a.contextUsageNoticeMarkTimeout(tabID); first {
				a.noticeForTab(tabID, fmt.Sprintf("context read timed out (>%s); showing last known value", limit))
			}
			return cached
		}
		slog.Warn("desktop: context usage read timed out; no cached value, serving default",
			"tab", tabID, "stage", "switch-tab:ancillary context", "limit", limit)
		if first, _ := a.contextUsageNoticeMarkTimeout(tabID); first {
			a.noticeForTab(tabID, fmt.Sprintf("context read timed out (>%s); showing default", limit))
		}
		// tl2181：超时且缓存为空的读数必须显式标注「无读数」——零值 compute
		// 会被前端渲染成 0%/距压缩 0（20261211 现场），NoReading 让前端改显
		// 「未知」；破坏即红①的红证面。
		return contextUsageCompute{noReading: true}
	}
}

// contextUsageNoticeMarkTimeout records one timeout for tabID and reports
// whether the caller should EMIT the user-facing notice: true only for the
// first timeout of an armed window (subsequent timeouts are folded into the
// same notice — their count surfaces via the clear message below).
func (a *App) contextUsageNoticeMarkTimeout(tabID string) (emit bool, suppressed int) {
	a.contextUsageCacheMu.Lock()
	defer a.contextUsageCacheMu.Unlock()
	if a.contextUsageNotices == nil {
		a.contextUsageNotices = make(map[string]appstate.ContextUsageNoticeState)
	}
	st := a.contextUsageNotices[tabID]
	if st.Armed {
		st.Suppress++
		a.contextUsageNotices[tabID] = st
		return false, st.Suppress
	}
	a.contextUsageNotices[tabID] = appstate.ContextUsageNoticeState{Armed: true}
	return true, 0
}

// contextUsageNoticeCleared runs on a successful (non-timeout) read: when
// timeouts were folded into an already-showing notice, ONE follow-up notice
// tells the user how many repeats it absorbed; then the marker disarms so the
// next degraded window announces itself again. The first-success call
// (suppressed == 0) is silent — the normal path must stay quiet (task 882).
func (a *App) contextUsageNoticeCleared(tabID string) {
	a.contextUsageCacheMu.Lock()
	st := a.contextUsageNotices[tabID]
	delete(a.contextUsageNotices, tabID)
	a.contextUsageCacheMu.Unlock()
	if st.Suppress > 0 {
		a.noticeForTab(tabID, fmt.Sprintf("context read recovered; %d repeat timeout(s) folded into the previous notice", st.Suppress))
	}
}

// contextUsageReadLimit resolves the timeout for one read: the production
// constant, unless a test shortened it via contextUsageReadLimitOverride.
func (a *App) contextUsageReadLimit() time.Duration {
	if a.contextUsageReadLimitOverride > 0 {
		return a.contextUsageReadLimitOverride
	}
	return contextUsageReadTimeout
}

// contextUsageComputeRun is the unbounded direct read; the stub exists so
// tests can simulate a slow source without a real transcript.
func (a *App) contextUsageComputeRun(ctrl control.SessionAPI) contextUsageCompute {
	if a.contextUsageReadStub != nil {
		return a.contextUsageReadStub(ctrl)
	}
	return contextUsageComputeFromController(ctrl)
}

// cachedContextUsageForTab returns the tab's last completed read, but only
// when it belongs to the same session (tl2255): sessionPath must match the
// entry's identity, and an empty want (a controller with no persistence
// identity) never matches — an unidentified session must not inherit another
// session's gauge numbers.
func (a *App) cachedContextUsageForTab(tabID, sessionPath string) (contextUsageCompute, time.Time, bool) {
	a.contextUsageCacheMu.Lock()
	defer a.contextUsageCacheMu.Unlock()
	entry, ok := a.contextUsageCache[tabID]
	if !ok {
		return contextUsageCompute{}, time.Time{}, false
	}
	if sessionPath == "" || entry.sessionPath != sessionPath {
		return contextUsageCompute{}, time.Time{}, false
	}
	return entry.compute, entry.at, true
}

func (a *App) storeContextUsageCache(tabID, sessionPath string, compute contextUsageCompute) {
	a.contextUsageCacheMu.Lock()
	defer a.contextUsageCacheMu.Unlock()
	if a.contextUsageCache == nil {
		a.contextUsageCache = make(map[string]contextUsageCacheEntry)
	}
	a.contextUsageCache[tabID] = contextUsageCacheEntry{compute: compute, at: time.Now(), sessionPath: sessionPath}
}

// tl2136：decisionPatternsInjectBlock 与 rearmDecisionPatternsForTab 已随消息
// 侧注入状态机（arm/pending/CAS/rearm）整体拆除——决策模式块改为 system
// prompt 尾部恒注入（internal/boot applyPromptTailBlocks，boot 主路径与压缩后
// memoryReload 两个组装点共用），桌面提交面不再承担任何注入职责。

// detachedTurnWallClockLimit resolves the effective cap: env (seconds, test/
// debug granularity) wins, then the config key, then the default. 0 disables.
func (a *App) detachedTurnWallClockLimit() time.Duration {
	if raw := strings.TrimSpace(os.Getenv("REASONIX_DETACHED_TURN_WALL_CLOCK_SECONDS")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			if n <= 0 {
				return 0 // env<=0 = 显式关闭（逃生口）
			}
			return time.Duration(n) * time.Second
		}
	}
	if cfg, _, err := a.loadDesktopUserConfigForView(); err == nil && cfg != nil {
		switch {
		case cfg.Agent.DetachedTurnWallClockMinutes < 0:
			return 0 // 配置显式关闭
		case cfg.Agent.DetachedTurnWallClockMinutes > 0:
			return time.Duration(cfg.Agent.DetachedTurnWallClockMinutes) * time.Minute
		}
	}
	return detachedTurnWallClockDefault
}

// armDetachedTurnWallClock watches one submitted detached/background turn and
// cancels it through the existing cancel path when it exceeds the cap. Never
// touches a.Mu — the captured controller answers for itself.
func (a *App) armDetachedTurnWallClock(taskID, tabID string, ctrl control.SessionAPI) {
	limit := a.detachedTurnWallClockLimit()
	if limit <= 0 || ctrl == nil {
		return
	}
	turnID := ctrl.RuntimeStatus().TurnID
	bindDeadline := time.Now().Add(detachedTurnWallClockBindWindow)
	for turnID == "" && time.Now().Before(bindDeadline) {
		time.Sleep(50 * time.Millisecond)
		turnID = ctrl.RuntimeStatus().TurnID
	}
	procutil.GoSafe("detachedTurnWallClock:"+tabID, func() {
		timer := time.NewTimer(limit)
		defer timer.Stop()
		<-timer.C
		st := ctrl.RuntimeStatus()
		if turnID != "" && st.TurnID != turnID {
			// 绑定的回合已经结束、运行时换到了别的回合（下一轮心跳或用户
			// 回合）——不代别人按停止。
			return
		}
		if !st.Cancellable {
			return // 已结束/收尾中，无需干预
		}
		slog.Warn("desktop: detached heartbeat turn hit the wall clock; cancelling via the existing cancel path",
			"cause", "detached_turn_wall_clock_exceeded",
			"task", taskID, "tab", tabID, "turn", turnID, "limit", limit.String())
		ctrl.Cancel()
	}, a.panicSink)
}

func (a *App) RewriteDraftForTab(tabID, draft, contextTail string, contextBudgetKB int) string {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return ""
	}
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil || a.tabIsReadOnly(tab) {
		return ""
	}
	return rewriteDraftViaCtrl(a.ctx, ctrl, draft, contextTail, contextBudgetKB)
}

// RewriteDraftForChannel is the tl1441 ③ channel face of 任务 1024 draft
// rewrite. A channel tab owns no session controller, but the rewrite is a pure
// auxiliary-model call (contextTail is passed in explicitly; nothing from the
// owning session leaks into the prompt), so it borrows the first live session
// controller instead of adding a second aux-model plumbing route. Same contract
// as the tab face: failure/timeout/empty silently returns "" and the frontend
// degrades to "no rewrite".
func (a *App) RewriteDraftForChannel(draft, contextTail string, contextBudgetKB int) string {
	draft = strings.TrimSpace(draft)
	if draft == "" {
		return ""
	}
	a.mu.RLock()
	ctrl := a.borrowReadyRewriteCtrlLocked()
	a.mu.RUnlock()
	if ctrl == nil {
		return ""
	}
	return rewriteDraftViaCtrl(a.ctx, ctrl, draft, contextTail, contextBudgetKB)
}

// borrowReadyRewriteCtrlLocked picks the controller to host a channel rewrite:
// the active tab first (the one the user is most likely to consider "current"),
// then any other ready, writable tab. Callers must hold a.Mu (read).
func (a *App) borrowReadyRewriteCtrlLocked() control.SessionAPI {
	if tab := a.tabs[a.activeTabID]; tab != nil && tab.Ctrl != nil && tab.Ready && !tab.ReadOnly {
		return tab.Ctrl
	}
	for _, id := range a.orderedTabIDsLocked() {
		if tab := a.tabs[id]; tab != nil && tab.Ctrl != nil && tab.Ready && !tab.ReadOnly {
			return tab.Ctrl
		}
	}
	return nil
}

// EditAndResendForTab runs the tl1544 atomic edit-resend on one tab: cancel
// the running turn if any (three-level escalation, bounded waits), treat the
// parked/guidance queues, fork the conversation at the historical turn, and
// resubmit the edited prompt. The controller API itself is ungated; the
// RUNNING-state frontend entry is the lab-switch consumer, so this bridge
// stays a thin pass-through like CommitRewindForTab.
func (a *App) EditAndResendForTab(tabID string, turn int, display, input, original string) EditAndResendView {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return EditAndResendView{OK: false, Error: readOnlyChannelErr().Error()}
	}
	// Task 539: the takeover-yield window restarts runtime work on commit; a
	// fork-then-resend landing inside it would race the handoff. Same refusal
	// shape as the rewind bridge.
	if sessionYieldActiveForTab(tab) {
		return EditAndResendView{OK: false, Error: errTabYieldingToTakeover.Error()}
	}
	if ctrl == nil {
		return EditAndResendView{OK: false, Error: "no controller"}
	}
	if err := ctrl.EditAndResend(turn, display, input, original); err != nil {
		return EditAndResendView{OK: false, Error: err.Error()}
	}
	view := EditAndResendView{OK: true}
	// The fork moved the tab onto a new session file; publish the tab meta so
	// the frontend's resident-tab reconciliation sees the new path and
	// revision in the same turn (tl1518's resident-stale consumer).
	if tab != nil {
		meta := a.tabMetaAfterHeadSwitch(tab)
		view.Branch = meta.SessionPath
		view.TabID, view.Tab = meta.ID, &meta
	}
	return view
}

// JobOutputForTab reads one background job's recent output without relying on
// whatever tab happens to be active when the asynchronous frontend call
// completes (same tab-routing contract as CancelJobForTab). Read-only and
// non-consuming: bash_output's incremental cursor is untouched.
func (a *App) JobOutputForTab(tabID, jobID string) (JobOutputView, error) {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		return JobOutputView{}, fmt.Errorf("job id is required")
	}
	if tabID != "" && a.registry.IsTab(tabID) {
		return JobOutputView{}, fmt.Errorf("background job output is unavailable for remote tabs")
	}
	ctrl := a.ctrlForRuntimeTabID(tabID)
	if ctrl == nil {
		return JobOutputView{Found: false}, nil
	}
	reader, ok := ctrl.(interface {
		JobOutput(string) (string, string, bool)
	})
	if !ok {
		return JobOutputView{}, fmt.Errorf("background job output is unavailable")
	}
	text, status, found := reader.JobOutput(jobID)
	return JobOutputView{Text: text, Status: status, Found: found}, nil
}

// PendingDecisionCardsForTab returns the tab session's pending decision cards.
// An empty list is the normal off-switch / nothing-pending answer.
func (a *App) PendingDecisionCardsForTab(tabID string) ([]PendingCardView, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		return []PendingCardView{}, a.workspaceNotReadyErr(tab)
	}
	cards := ctrl.PendingDecisionCards()
	views := make([]PendingCardView, 0, len(cards))
	for _, c := range cards {
		views = append(views, pendingCardView(c))
	}
	return views, nil
}

// WithdrawPendingCardForTab resolves one pending card as withdrawn: the
// underlying prompt answers deny (approval) or dismiss (ask) through the
// ordinary resolution paths, and the durable card records the withdrawal.
func (a *App) WithdrawPendingCardForTab(tabID, promptID string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	if err := ctrl.WithdrawPendingCard(promptID); err != nil {
		return fmt.Errorf("withdraw pending card %s: %w", promptID, err)
	}
	return nil
}

func (a *App) mutatePinnedFiles(tabID, relPath string, pin bool) (PinnedFileInfo, string, error) {
	unlockRuntime := a.lockRuntimeMutation("pinned context")
	defer unlockRuntime()
	tab := a.tabByID(tabID)
	if tab == nil {
		return PinnedFileInfo{}, "", errors.New("tab not found")
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()

	a.mu.RLock()
	if a.tabs[tab.ID] != tab || tab.Removed {
		a.mu.RUnlock()
		return PinnedFileInfo{}, "", errors.New("tab changed while updating pinned context")
	}
	root := tab.WorkspaceRoot
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if ctrl == nil {
		return PinnedFileInfo{}, "", a.workspaceNotReadyErr(tab)
	}
	if ctrl.RuntimeStatus().Running {
		return PinnedFileInfo{}, "", control.ErrTurnRunning
	}
	sessionPath := ctrl.SessionPath()
	state, err := loadPinnedContextState(sessionPath)
	if err != nil {
		return PinnedFileInfo{}, "", err
	}
	clean, err := normalizePinnedRelPath(relPath)
	if err != nil {
		return PinnedFileInfo{}, "", err
	}
	oldFiles := append([]string(nil), state.Files...)
	candidate := append([]string(nil), oldFiles...)
	alreadyPinned := false
	if pin {
		alreadyPinned = slices.Contains(candidate, clean)
		if !alreadyPinned && len(candidate) >= maxPinnedFileCount {
			return PinnedFileInfo{}, "", fmt.Errorf("at most %d files can be pinned", maxPinnedFileCount)
		}
		if !alreadyPinned {
			candidate = append(candidate, clean)
		}
	} else {
		next := make([]string, 0, len(candidate))
		for _, path := range candidate {
			if path != clean {
				next = append(next, path)
			}
		}
		candidate = next
	}
	candidate, err = normalizePinnedContextFiles(candidate)
	if err != nil {
		return PinnedFileInfo{}, "", err
	}
	build := buildPinnedContext(root, candidate)
	info := PinnedFileInfo{Path: clean}
	if pin {
		var ok bool
		info, ok = pinnedInfoForPath(build.Infos, clean)
		if !ok {
			return PinnedFileInfo{}, "", errors.New("pinned file could not be inspected")
		}
		if info.Error != "" && !alreadyPinned {
			return PinnedFileInfo{}, "", errors.New(info.Error)
		}
	}
	if candidateChanged := strings.Join(oldFiles, "\x00") != strings.Join(candidate, "\x00"); candidateChanged {
		if err := savePinnedContextState(sessionPath, candidate); err != nil {
			return PinnedFileInfo{}, "", err
		}
	}
	tab.SetPinnedFiles(candidate)
	return info, tab.ID, nil
}

func (a *App) PinFileForTab(tabID, relPath string) (PinnedFileInfo, error) {
	info, changedTabID, err := a.mutatePinnedFiles(tabID, relPath, true)
	if err != nil {
		return PinnedFileInfo{}, err
	}
	if changedTabID != "" {
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: changedTabID, Meta: a.MetaForTab(changedTabID)})
	}
	return info, nil
}

func (a *App) UnpinFileForTab(tabID, relPath string) error {
	_, changedTabID, err := a.mutatePinnedFiles(tabID, relPath, false)
	if err != nil {
		return err
	}
	if changedTabID != "" {
		a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: changedTabID, Meta: a.MetaForTab(changedTabID)})
	}
	return nil
}

func (a *App) GetPinnedFilesForTab(tabID string) ([]PinnedFileInfo, error) {
	tab := a.tabByID(tabID)
	if tab == nil {
		return []PinnedFileInfo{}, errors.New("tab not found")
	}
	a.mu.RLock()
	if a.tabs[tab.ID] != tab || tab.Removed {
		a.mu.RUnlock()
		return []PinnedFileInfo{}, errors.New("tab not found")
	}
	root := tab.WorkspaceRoot
	ctrl := tab.Ctrl
	a.mu.RUnlock()
	if ctrl == nil {
		return []PinnedFileInfo{}, a.workspaceNotReadyErr(tab)
	}
	state, err := loadPinnedContextState(ctrl.SessionPath())
	if err != nil {
		return []PinnedFileInfo{}, err
	}
	infos := buildPinnedContext(root, state.Files).Infos
	if infos == nil {
		infos = []PinnedFileInfo{}
	}
	return infos, nil
}

// installServePoolInboxGate wires the app-owned inbox gate into the gateway.
func (a *App) installServePoolInboxGate(gw *servepool.Gateway) {
	if gw == nil {
		return
	}
	gw.SetInboxGate(a.servePoolInboxGate)
}

// servePoolInboxGate answers POST /p/<id>/inbox/items when the named session
// is held by a desktop tab; anything else forwards to the serve unchanged
// (its fence answers honestly).
// tl2222 enhancements: the enqueue Source stamps the remote device
// ("gateway-inbox:<device id>", "gateway-inbox:unknown" when the request
// carried no device header — task 221's drain merge groups by Source, so the
// desktop UI can tell remote sends apart), and every gate-written error is a
// JSON body in the coded family ({"error","code"}) instead of raw err.Error()
// text, so a client branches on code: queued (2xx receipt) vs refused (4xx
// code).
func (a *App) servePoolInboxGate(req servepool.InboxGateRequest) (bool, int, string, []byte) {
	path := a.resolveGatewayTakeoverSessionPath(req.ProjectRoot, req.SessionName)
	if path == "" {
		return false, 0, "", nil
	}
	key := sessionRuntimeKey(path)
	a.mu.Lock()
	tabs := make([]*WorkspaceTab, 0, 2)
	for _, tab := range a.tabs {
		if tab != nil && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
			tabs = append(tabs, tab)
		}
	}
	a.mu.Unlock()
	if len(tabs) == 0 {
		// Not desktop-held (or the lease moved on): the serve's fence is the
		// honest answerer.
		return false, 0, "", nil
	}
	tab := tabs[0]
	gatewayInboxJSONError := func(status int, code, message string) (bool, int, string, []byte) {
		payload, merr := json.Marshal(map[string]string{"error": message, "code": code})
		if merr != nil {
			// Unreachable for map[string]string (Marshal cannot fail here);
			// the fallback answers a fixed coded body so request-derived
			// text (message may carry err text quoting the input) never
			// leaves the encoder's HTML escaping (tl2297 reflected-xss).
			payload = []byte(`{"error":"inbox enqueue failed","code":"inbox_not_submitted"}`)
		}
		return true, status, "application/json", payload
	}
	var body struct {
		Input          string `json:"input"`
		Display        string `json:"display"`
		Intent         string `json:"intent"`
		IdempotencyKey string `json:"idempotencyKey"`
	}
	if err := json.Unmarshal(req.Body, &body); err != nil || body.Input == "" {
		return gatewayInboxJSONError(http.StatusBadRequest, "missing_input", "missing input")
	}
	intent := sessioninbox.IntentFollowup
	trySteer := false
	if req.Intent == "steer" {
		intent = sessioninbox.IntentSteer
		trySteer = true
	}
	ctrl, err := a.inboxCtrl(tab.ID)
	if err != nil {
		code, ok := inboxErrorCodeFor(err)
		if !ok {
			code = "inbox_not_submitted"
		}
		return gatewayInboxJSONError(http.StatusConflict, code, err.Error())
	}
	idempotency := body.IdempotencyKey
	if idempotency == "" {
		idempotency = "gateway-inbox-" + servepool.RandomToken()
	}
	// tl2222 Source audit: the device id rides the standard
	// X-Reasonix-Device-Id header the gateway already reads for the access
	// log (tl2219); unknown stays explicit.
	source := "gateway-inbox:unknown"
	if device := strings.TrimSpace(req.DeviceID); device != "" {
		source = "gateway-inbox:" + device
	}
	rec, err := a.enqueueInboxWithControllerSource(tab.ID, ctrl, intent, body.Display, body.Input, nil, idempotency, trySteer, "", "", source, false, "", "")
	if err != nil {
		code, ok := inboxErrorCodeFor(err)
		if !ok {
			code = "inbox_not_submitted"
		}
		return gatewayInboxJSONError(http.StatusConflict, code, err.Error())
	}
	payload, err := json.Marshal(map[string]any{
		"itemID":      rec.ItemID,
		"disposition": rec.Disposition,
		"position":    rec.Position,
		"paused":      rec.Paused,
		"idempotent":  rec.Idempotent,
		"source":      source,
	})
	if err != nil {
		return gatewayInboxJSONError(http.StatusInternalServerError, "receipt_marshal_failed", err.Error())
	}
	return true, http.StatusAccepted, "application/json", payload
}
