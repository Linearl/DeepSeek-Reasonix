package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/session"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/history"
	"reasonix/internal/sessioncatalog"
)

type desktopSessionCatalogPersistObserver struct{ app *App }

func (observer desktopSessionCatalogPersistObserver) EnqueueSessionPersist(event agent.SessionPersistEvent) bool {
	a := observer.app
	if a == nil || a.shuttingDown.Load() || strings.TrimSpace(event.Path) == "" {
		return false
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return false
	}
	path := filepath.Clean(event.Path)
	if event.Removed {
		go func() {
			ctx, cancel := context.WithTimeout(a.bootContext(), 5*time.Second)
			defer cancel()
			_ = catalog.RemoveSession(ctx, path, "authoritative_persist_removed")
		}()
		return true
	}
	// IndexSessionPath loads authoritative branch metadata, correcting this
	// global fallback to the real project scope. Exact-path requests also make
	// bot/controller saves visible without waiting for the directory sweep.
	return catalog.RequestIndexSession(sessioncatalog.DirectoryTarget{
		Path: filepath.Dir(path), Scope: "global",
	}, path)
}

func (a *App) currentSessionCatalogStatus() SessionCatalogStatus {
	if a == nil {
		return SessionCatalogStatus{State: string(sessioncatalog.StateDegraded), Mode: string(sessioncatalog.ModeMemory)}
	}
	return session.CurrentSessionCatalogStatus(a.sessionCatalog.Load(), a.catalogRebuilding.Load())
}

func (a *App) startSessionCatalog() {
	if a == nil || a.shuttingDown.Load() {
		return
	}
	a.catalogLifecycleMu.Lock()
	if a.catalogCancel != nil {
		a.catalogLifecycleMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(a.bootContext())
	done := make(chan struct{})
	a.catalogCancel = cancel
	a.catalogDone = done
	a.catalogLifecycleMu.Unlock()
	history.RegisterSessionPersistObserver(desktopSessionCatalogPersistObserverKey, desktopSessionCatalogPersistObserver{app: a})

	go func() {
		defer close(done)
		a.runSessionCatalog(ctx)
	}()
}

func (a *App) stopSessionCatalog(timeout time.Duration) bool {
	if a == nil {
		return true
	}
	a.catalogLifecycleMu.Lock()
	cancel := a.catalogCancel
	done := a.catalogDone
	a.catalogCancel = nil
	a.catalogDone = nil
	a.catalogLifecycleMu.Unlock()
	if cancel != nil {
		cancel()
	}
	catalog := a.sessionCatalog.Swap(nil)
	deadline := time.Now().Add(timeout)
	// Pair the nil publication with the request-side locked recheck. Once this
	// barrier passes, the snapshot contains every reconcile that can use catalog
	// and no new one can be added.
	a.catalogReconcileMu.Lock()
	reconcileDone := make([]<-chan struct{}, 0, len(a.catalogReconcileJobs))
	for _, job := range a.catalogReconcileJobs {
		reconcileDone = append(reconcileDone, job.Done)
	}
	a.catalogReconcileMu.Unlock()
	stopped := true
	for _, done := range reconcileDone {
		if !waitChannelBefore(done, deadline) {
			stopped = false
			break
		}
	}
	if catalog != nil {
		remaining := max(time.Until(deadline), 0)
		ctx, closeCancel := context.WithTimeout(context.Background(), remaining)
		err := catalog.Close(ctx)
		closeCancel()
		if err != nil {
			stopped = false
		}
	}
	if done != nil && !waitChannelBefore(done, deadline) {
		stopped = false
	}
	return stopped
}

func (a *App) cancelAllTabBuilds() {
	if a == nil {
		return
	}
	a.mu.Lock()
	for _, tab := range a.tabs {
		a.supersedeTabBuildLocked(tab)
	}
	for _, tab := range a.detachedSessions {
		a.supersedeTabBuildLocked(tab)
	}
	a.mu.Unlock()
}

func (a *App) emitProjectTreeChangedV2(revision uint64, roots []string, reason string) {
	if roots == nil {
		roots = []string{}
	}
	a.emitRuntimeEvent("project-tree:changed-v2", ProjectTreeChangedV2{Revision: revision, Roots: roots, Reason: reason})
	// One-release compatibility event. Its wrapper is catalog-only, so legacy
	// frontends refresh without making current frontends rebuild the whole tree
	// after they already consumed the targeted v2 revision.
	a.emitRuntimeEvent("project-tree:changed", map[string]string{"reason": "catalog-v2"})
}

func (a *App) requestSessionCatalogReconcile(dir string) bool {
	catalog := a.sessionCatalog.Load()
	if catalog == nil || a.shuttingDown.Load() || strings.TrimSpace(dir) == "" {
		return false
	}
	clean := filepath.Clean(dir)
	key := projectRootKey(clean)
	target := sessioncatalog.DirectoryTarget{Path: clean, Scope: "global"}
	for _, candidate := range a.sessionCatalogTargets() {
		if sameDesktopPath(candidate.Path, clean) {
			target = candidate
			break
		}
	}
	a.catalogReconcileMu.Lock()
	if a.sessionCatalog.Load() != catalog || a.shuttingDown.Load() {
		a.catalogReconcileMu.Unlock()
		return false
	}
	if a.catalogReconcileJobs == nil {
		a.catalogReconcileJobs = map[string]*appstate.DesktopCatalogReconcileJob{}
	}
	if job := a.catalogReconcileJobs[key]; job != nil {
		job.Target = target
		job.Dirty = true
		a.catalogReconcileMu.Unlock()
		return true
	}
	done := make(chan struct{})
	a.catalogReconcileJobs[key] = &appstate.DesktopCatalogReconcileJob{Target: target, Done: done}
	a.catalogReconcileMu.Unlock()
	go a.runSessionCatalogReconcile(key, done)
	return true
}

func (a *App) runSessionCatalogReconcile(key string, done chan struct{}) {
	defer close(done)
	for {
		a.catalogReconcileMu.Lock()
		job := a.catalogReconcileJobs[key]
		if job == nil {
			a.catalogReconcileMu.Unlock()
			return
		}
		target := job.Target
		job.Dirty = false
		a.catalogReconcileMu.Unlock()
		catalog := a.sessionCatalog.Load()
		if catalog == nil || a.shuttingDown.Load() {
			a.catalogReconcileMu.Lock()
			delete(a.catalogReconcileJobs, key)
			a.catalogReconcileMu.Unlock()
			return
		}

		if a.catalogReconcileHook != nil {
			a.catalogReconcileHook(target)
		}
		// Explicit reconcile bypasses disposable migration markers. Signatures
		// keep periodic passes cheap, but an old CLI or restored backup must
		// never be permanently hidden by a timestamp/content collision.
		migrated, migratedPaths := forceMigrateLegacySessionsIntoGlobalTopicsWithPaths(target.Path)
		if len(migrated) > 0 {
			ctx, cancel := context.WithTimeout(a.bootContext(), 30*time.Second)
			// Publish the exact migrated sessions before the broader metadata
			// projection. On large stores (and especially Windows), the metadata
			// pass can take long enough to defeat this interactive fast path.
			for _, path := range migratedPaths {
				if err := catalog.IndexSessionPath(ctx, target, path); err != nil && !errors.Is(err, context.Canceled) {
					slog.Debug("desktop: index migrated session", "path", path, "err", err)
				}
			}
			_ = syncSessionCatalogMetadata(a, ctx, catalog)
			cancel()
		}
		// Keep the per-directory single-flight slot until the catalog scan ends.
		// Enqueuing would reopen the pre-scan stampede window while the catalog
		// worker was still reconciling the same directory.
		if err := catalog.ReconcileDirectory(a.bootContext(), target); err != nil && !errors.Is(err, context.Canceled) {
			slog.Debug("desktop: reconcile session catalog", "path", target.Path, "err", err)
		}
		// The count sweep rides the reconcile worker; every move re-proves
		// coverage from disk, so a stale projection after a failed scan is safe.
		a.sweepExcessRecoveryCopies(catalog, target)

		a.catalogReconcileMu.Lock()
		job = a.catalogReconcileJobs[key]
		if job == nil {
			a.catalogReconcileMu.Unlock()
			return
		}
		if job.Dirty && !a.shuttingDown.Load() {
			a.catalogReconcileMu.Unlock()
			continue
		}
		delete(a.catalogReconcileJobs, key)
		a.catalogReconcileMu.Unlock()
		if a.catalogReconcileDoneHook != nil {
			a.catalogReconcileDoneHook(target)
		}
		return
	}
}

func (a *App) saveTabSessionMetaSnapshotAndIndex(snap tabSessionMetaSnapshot) error {
	if err := saveTabSessionMetaSnapshot(snap); err != nil {
		return err
	}
	// Transcript saves index through the observer; enqueue again after the
	// sidecar commit so scope and title changes are visible without a full scan.
	a.requestSessionCatalogIndexPath(snap.Scope, snap.WorkspaceRoot, snap.Path)
	return nil
}

func (a *App) requestSessionCatalogPath(scope, workspaceRoot, path string) {
	if strings.TrimSpace(path) != "" {
		_ = history.PersistObserver().EnqueueSessionPersist(agent.SessionPersistEvent{Path: path, Rewrite: true})
	}
	a.requestSessionCatalogIndexPath(scope, workspaceRoot, path)
}

// requestSessionCatalogIndexPath publishes one committed session/sidecar
// change without walking its directory. A saturated exact-path queue falls
// back to a scoped reconcile so the disposable projection still converges.
func (a *App) requestSessionCatalogIndexPath(scope, workspaceRoot, path string) {
	catalog := a.sessionCatalog.Load()
	if catalog == nil || a.shuttingDown.Load() || strings.TrimSpace(path) == "" {
		return
	}
	target := sessioncatalog.DirectoryTarget{
		Path: sessionDirectoryForPath(path), Scope: scope, WorkspaceRoot: workspaceRoot,
	}
	if !catalog.RequestIndexSession(target, path) {
		a.requestSessionCatalogReconcile(target.Path)
	}
}

func (a *App) removeSessionCatalogPath(path, reason string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	_ = history.PersistObserver().EnqueueSessionPersist(agent.SessionPersistEvent{Path: path, Removed: true})
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.bootContext(), 150*time.Millisecond)
	defer cancel()
	if err := catalog.RemoveSession(ctx, path, reason); err != nil && !errors.Is(err, context.Canceled) {
		slog.Debug("desktop: remove session catalog row", "err", err)
	}
}

func (a *App) requestSessionCatalogMetadataSync() {
	catalog := a.sessionCatalog.Load()
	if catalog == nil || a.shuttingDown.Load() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(a.bootContext(), 5*time.Second)
		defer cancel()
		_ = syncSessionCatalogMetadata(a, ctx, catalog)
	}()
}

// GetProjectTreeSnapshot 是导出 wire 绑定：实现体迁 internal/desktop/session
// （session_catalog_tree_snapshot.go，包144 tl2077），壳=单委托（projects 文件在
// 委托点现读，C2 参数注入先例）。
func (a *App) GetProjectTreeSnapshot() ProjectTreeSnapshot {
	return session.GetProjectTreeSnapshot(catalogHost{a}, loadProjectsFile())
}

func (a *App) catalogIndexingDone(status SessionCatalogStatus) bool {
	if status.State != string(sessioncatalog.StateReady) || status.RepairActive > 0 {
		return false
	}
	catalog := a.sessionCatalog.Load()
	if catalog == nil {
		return false
	}
	ctx, cancel := a.catalogReadContext()
	defer cancel()
	targets := a.sessionCatalogTargets()
	if len(targets) == 0 {
		return false
	}
	sawExisting := false
	for _, target := range targets {
		if _, err := os.Stat(target.Path); os.IsNotExist(err) {
			continue
		}
		sawExisting = true
		if !catalog.DirectoryScanReady(ctx, target.Path) {
			return false
		}
	}
	return sawExisting
}
