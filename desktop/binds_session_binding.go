package main

// binds_session_binding.go — session 域绑定卷·写权威/装配快照/杂层面（tl2011 D 批纯移动拆分，源 binds_session.go）。
// agent trash 委托、tab 替换授权、写权威修复、绑定快照、notice、频道附件、feedback 回填、todo dismissal。
// 方法体逐字节搬运零变更。

// binds_session.go — tl2065 binds 收拢卷2（session 域）。
// 28 根文件 153 方法物理收拢：字节级 cut&paste，零行为变更（session_shims.go 垫片件随件跳过）。
// 守卫核对：tl1208 豁免表 (文件,函数) 双键与本卷零交集；根 *.go glob 扫描面自动含新卷文件。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 153 方法，字节级搬运（cut&paste）。

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/collab"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
)

// agentTrashList assembles the trash entries the trash_list tool reports.
// It rides the SAME listing chain the Trash page renders (ListTrashedSessions
// → listTrashedSessionBuckets), so the agent's view of the trash cannot drift
// from the user's; hasTurn is probed from the bucket transcript itself with
// the same probe delete_session's impact uses.
func (a *App) agentTrashList() ([]agent.TrashEntry, error) {
	return session.AgentTrashEntriesFromMetas(a.ListTrashedSessions())
}

// agentTrashRestore restores one trashed session through the Trash page's own
// channel (RestoreSession → restoreSession): the destroy/open/cleanup-pending
// guards, the artifact conflict preflight, the topic-index/grouping heal and
// the tree-change broadcast all run — nothing about the restore is re-implemented
// here (task tl1710 件2; non-goal: no file-level bypass of the host).
func (a *App) agentTrashRestore(path string) error {
	return a.RestoreSession(path)
}

// authorizeTabReplacementLocked validates and binds a replacement before it
// is published. App.Mu must be held by the caller.
func (a *App) authorizeTabReplacementLocked(tab *WorkspaceTab, ctrl control.SessionAPI, action, authority string) error {
	if !a.ownsRuntimeTabLocked(tab) {
		return fmt.Errorf("tab %q changed while %s; retry", tab.ID, action)
	}
	if err := bindTabWriteAuthority(tab, ctrl); err != nil {
		return fmt.Errorf("bind %s session authority: %w", authority, err)
	}
	return nil
}

// restoreTabWriteAuthorityAfterStale is the tl 1201 self-heal: when a save
// fails because the bound write authority went stale, re-bind a fresh
// generation instead of retrying the same dead authority (the 2026-10-27
// 17:01-17:03 storm: autosave five rounds all stale, submit dropped, close
// refused — nothing ever re-acquired the lease). Two paths, tried in order:
//
//  1. The tab's lease object is still alive (released=false, lock held) —
//     re-issue a fresh generation from it. IssueAndBindWriteAuthority fails
//     closed when the object is a rotation leftover, so this can never mint
//     against a dead lease.
//  2. Acquire the lease fresh. A live holder anywhere — another tab, a
//     detached runtime, a foreign window — keeps the OS lock and fails the
//     acquire, so real cross-process mutual exclusion is never stolen (tl
//     1201 acceptance 4). A FREE lock (crashed holder's leftover, damaged
//     identity) is taken over, which is exactly the zombie-recovery path.
//
// Reports whether the authority is usable again; the caller retries the save
// either way and every remaining failure stays visible through the existing
// warn/report paths.
func (a *App) restoreTabWriteAuthorityAfterStale(tab *WorkspaceTab) bool {
	if tab == nil || tab.ReadOnly {
		return false
	}
	a.mu.RLock()
	ctrl := tab.Ctrl
	resident := !tab.Removed && a.tabs[tab.ID] == tab
	a.mu.RUnlock()
	if !resident || ctrl == nil {
		return false
	}
	concrete, ok := ctrl.(*control.Controller)
	if !ok || concrete == nil {
		return false
	}
	return a.repairTabWriteAuthority(tab, concrete)
}

// healCollabTargetWriteAuthority is the tl1311 delivery-pump reopen seam: a
// collab target reported no-longer-writable, so the same resource remount a
// manual tab reopen performs is driven here on the pump's behalf — across
// BOTH surfaces a live collab target can live in (the visible tab registry
// and the detached runtime registry, unlike the save-path heal above which
// only sees a.tabs). Read-only tabs and tabs without a live controller are
// declined; the caller (idle-turn bridge) then keeps the 579 three-strike
// classification for that failure.
func (a *App) healCollabTargetWriteAuthority(tabID string) bool {
	tabID = strings.TrimSpace(tabID)
	if tabID == "" {
		return false
	}
	a.mu.RLock()
	tab := a.tabs[tabID]
	resident := tab != nil && !tab.Removed
	if tab == nil {
		for _, detached := range a.detachedSessions {
			if detached != nil && detached.ID == tabID {
				tab = detached
				resident = true
				break
			}
		}
	}
	var concrete *control.Controller
	if tab != nil && resident {
		concrete, _ = tab.Ctrl.(*control.Controller)
	}
	a.mu.RUnlock()
	if tab == nil || !resident || tab.ReadOnly || concrete == nil {
		return false
	}
	return a.repairTabWriteAuthority(tab, concrete)
}

// validateAndBindSessionRebindLocked performs the final identity check and
// authority bind as one publication admission. App.Mu must be held.
func (a *App) validateAndBindSessionRebindLocked(tab *WorkspaceTab, source tabRuntimeSnapshot, transition sessionRuntimePathTransition, candidate *sessionRebindCandidate, lease *agent.SessionLease) error {
	if tab.Removed ||
		a.tabs[tab.ID] != tab ||
		tab.Ctrl != source.Ctrl ||
		a.runtimeForTabLocked(tab) != transition.runtime ||
		!a.sessionRuntimePathTransitionValidLocked(transition) {
		return fmt.Errorf("tab runtime changed while switching sessions; retry")
	}
	if err := bindCandidateWriteAuthority(candidate.ctrl, lease); err != nil {
		return fmt.Errorf("resume session: bind write authority: %w", err)
	}
	return nil
}

// commitStartupWriteAuthorityLocked commits extension registration and write
// authority under the final publication lock. App.Mu must be held on entry;
// failure paths release it and retire the unpublished controller.
func (a *App) commitStartupWriteAuthorityLocked(tab *WorkspaceTab, ctrl control.SessionAPI, registration *sharedHostMCPRegistration, rootKey, acquiredLeaseKey string, wailsCtx context.Context) bool {
	if !registration.commit() {
		a.mu.Unlock()
		a.abandonSupersededBuild(tab, ctrl, rootKey, acquiredLeaseKey)
		a.scheduleDeferredStartupBuild(tab.ID)
		return false
	}
	if err := bindTabWriteAuthority(tab, ctrl); err != nil {
		_, save := a.markTabStartupFailureLocked(tab, err, suppressStartupRestore)
		a.mu.Unlock()
		a.writeTabsSaveRequest(save)
		a.abandonSupersededBuild(tab, ctrl, rootKey, acquiredLeaseKey)
		a.emitReady(wailsCtx, tab.ID)
		return false
	}
	return true
}

// publishBindingSnapshotLocked copies the current binding into a fresh
// snapshot and publishes it. Caller must hold a.Mu (read or write).
func (a *App) publishBindingSnapshotLocked() *appBindingSnapshot {
	snap := &appBindingSnapshot{at: time.Now()}
	if tab := a.activeTabLocked(); tab != nil {
		snap.activeTabID = tab.ID
		snap.tab = tab
		snap.ctrl = tab.Ctrl
		snap.root = strings.TrimSpace(tab.WorkspaceRoot)
		snap.present = true
	}
	a.bindingSnap.Store(snap)
	return snap
}

// bindingSnapshotNow returns the newest binding state without waiting on a.Mu.
// fresh=true: the TryRLock succeeded and the snapshot was refreshed from live
// state — byte-identical to the old RLock read. fresh=false: a writer holds or
// is queued on a.Mu (Go RWMutex writer priority); the last published snapshot
// answers instead and every stale answer is logged (tl1307 precondition ②).
func (a *App) bindingSnapshotNow() (*appBindingSnapshot, bool) {
	if a.mu.TryRLock() {
		snap := a.publishBindingSnapshotLocked()
		a.mu.RUnlock()
		return snap, true
	}
	snap := a.bindingSnap.Load()
	if snap == nil {
		// Bootstrap: a writer holds the lock and no reader ever published.
		// Publish the empty binding (no active tab) so callers get a stable
		// stale answer; the next uncontended read refreshes it.
		snap = &appBindingSnapshot{at: time.Now()}
		a.bindingSnap.CompareAndSwap(nil, snap)
	}
	slog.Warn("desktop: binding snapshot stale fallback (writer holds a.Mu; tl1500 刀①)",
		"age_ms", time.Since(snap.at).Milliseconds(),
		"active_tab", snap.activeTabID,
		"has_tab", snap.present)
	return snap, false
}

func (a *App) noticeForTab(tabID, text string) {
	tab := a.tabByID(tabID)
	if tab != nil && tab.Sink != nil {
		tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: text})
	}
}

func (a *App) warnForTab(tabID, text string) {
	tab := a.tabByID(tabID)
	if tab != nil && tab.Sink != nil {
		tab.Sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: text})
	}
}

// SaveChannelAttachment stores one pasted/screenshot image data URL under the
// global workspace .reasonix/attachments and returns the ABSOLUTE path — the
// channel message body references files by absolute path so receivers in any
// workspace can resolve them (the relative form only resolves against its
// owning workspace root, which channel members do not share).
func (a *App) SaveChannelAttachment(dataURL string) (string, error) {
	rel, err := control.SaveImageDataURLIn(globalWorkspaceRoot(), dataURL)
	if err != nil {
		return "", err
	}
	return filepath.Join(globalWorkspaceRoot(), filepath.FromSlash(rel)), nil
}

// SaveChannelClipboardImage reads the native OS clipboard image and stores it
// under the global workspace .reasonix/attachments (tl1465 D: the group-chat
// paste fallback chain — clipboard hints without file payload — previously
// anchored at the ACTIVE session workspace, so the chip previewed but the
// group message referenced a file outside the channel home). Same contract as
// SaveChannelAttachment: the ABSOLUTE path, ready to embed as @<path>.
func (a *App) SaveChannelClipboardImage() (string, error) {
	rel, err := control.SaveClipboardImageIn(globalWorkspaceRoot())
	if err != nil {
		return "", err
	}
	return filepath.Join(globalWorkspaceRoot(), filepath.FromSlash(rel)), nil
}

// ChannelAttachmentDataURL reads a channel attachment image back as a preview
// data URL. tl1421 probe discipline: the path must resolve INSIDE the channel
// attachment root (global workspace .reasonix/attachments); absolute paths are
// canonical (what the send chain embeds), the relative form is accepted as the
// storage primitive's native shape. Escapes are rejected, not widened.
// tl1465: message bodies reference attachments with the @-token grammar, and
// the renderer passes the token verbatim — normalize the leading @ away HERE,
// before any validation, so the containment check sees the bare path. The @
// strip is a prefix trim only; everything after it still has to clear the
// relative/containment/symlink gauntlet, so an "@.." escape gains nothing.
func (a *App) ChannelAttachmentDataURL(path string) (string, error) {
	root := globalWorkspaceRoot()
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return "", errChannelAttachmentEmpty
	}
	trimmed = strings.TrimPrefix(trimmed, "@")
	trimmed = strings.TrimSpace(trimmed)
	if trimmed == "" {
		return "", errChannelAttachmentEmpty
	}
	rel := trimmed
	if filepath.IsAbs(trimmed) {
		absRoot, err := filepath.Abs(root)
		if err != nil {
			return "", err
		}
		absPath, err := filepath.Abs(trimmed)
		if err != nil {
			return "", err
		}
		if absPath != absRoot && !strings.HasPrefix(absPath, absRoot+string(filepath.Separator)) {
			return "", errChannelAttachmentOutside
		}
		rel, err = filepath.Rel(absRoot, absPath)
		if err != nil {
			return "", err
		}
	}
	return control.ImageDataURLIn(root, filepath.ToSlash(rel))
}

// startFeedbackBackfillLoop arms the periodic 兜底扫描 (task 1016 可靠性兜底②):
// notes whose md lacks the notified marker get their notification delivered and
// the marker stamped. Runs in the background, never blocks startup.
func (a *App) startFeedbackBackfillLoop(ctx context.Context) {
	procutil.GoSafe("feedbackBackfill", func() {
		ticker := time.NewTicker(feedbackBackfillInterval)
		defer ticker.Stop()
		mail := collab.NewFeedbackMailNotifier(globalWorkspaceRoot(), a.createCollabSession)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				res, err := mail.BackfillFeedbackNotifications(ctx)
				if err != nil {
					slog.Warn("feedback: backfill pass failed", "err", err)
				} else if res.Delivered > 0 || res.Errors > 0 {
					slog.Info("feedback: backfill pass", "delivered", res.Delivered, "errors", res.Errors)
				}
			}
		}
	}, a.panicSink)
}

// DismissTodoBatchForTab records a closed completed todo list on the session
// sidecar (and its parent/covering leaf) so the shelf stays hidden after an
// upgrade remounts the same conversation on a different path.
func (a *App) DismissTodoBatchForTab(tabID, batchKey string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		return a.workspaceNotReadyErr(nil)
	}
	sessionPath := strings.TrimSpace(tabCurrentSessionPath(tab))
	batchKey = strings.TrimSpace(batchKey)
	if sessionPath == "" || batchKey == "" {
		return nil
	}
	var firstErr error
	for _, path := range a.todoDismissalPersistPaths(sessionPath) {
		if err := agent.RecordDismissedTodoBatch(path, batchKey); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (a *App) todoDismissalReadPaths(sessionPath string) []string {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return nil
	}
	paths := []string{sessionPath}
	if parent := parentSessionPathForTodoDismissal(sessionPath); parent != "" {
		paths = append(paths, parent)
	}
	return uniqueExistingSessionPaths(paths)
}

func (a *App) todoDismissalPersistPaths(sessionPath string) []string {
	paths := a.todoDismissalReadPaths(sessionPath)
	if a != nil {
		if leaf := strings.TrimSpace(a.continuePathForOpen(sessionPath)); leaf != "" {
			paths = append(paths, leaf)
		}
	}
	return uniqueExistingSessionPaths(paths)
}

func (a *App) dismissedTodoBatchesForSession(sessionPath string) []string {
	var sets [][]string
	for _, path := range a.todoDismissalReadPaths(sessionPath) {
		sets = append(sets, agent.DismissedTodoBatches(path))
	}
	out := agent.MergeDismissedTodoBatches(sets...)
	if out == nil {
		return []string{}
	}
	return out
}
