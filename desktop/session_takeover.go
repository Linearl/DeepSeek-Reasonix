package main

// session_takeover.go — Local takeover of a session held by a same-machine
// serve process — the desktop half of the single-writer handoff protocol
// (internal/serve's /ownership, /handoff, /external/frames, /reclaim and
// /mirror-end).
//
// The scenario: a remote desktop connected to this machine over SSH and left a
// resident serve holding session leases. The user now sits at THIS machine and
// opens the project locally. The tab lands in lease_blocked; instead of the
// dead-end banner it can now take the session over: Serve releases the lease,
// this window rebuilds on it, and the remote tab keeps watching through the
// frame mirror. When the remote side reclaims, this tab demotes itself to a
// read-only spectator fed by the same mirror in reverse.
//
// tl2011 D批 takeover 簇迁移（包142）：镜像类型与全部方法、注册表状态对象、
// 发现/收养/所有权协议体已迁 internal/desktop/session（session_takeover_
// registry/mirror/adopt 三件，TakeoverHost 钩子形态）；类型/常量/seam 别名随
// takeover_shims.go。本件留：wails 导出面（QuerySessionTakeover/TakeoverSession
// 签名保形）与 App.mu/runtimeRebuildMu 锁纪律编排段；integrity 锚（任务456 ②
// adoptLocalLeaseHeldSession 回退）随本件保留。

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
)

// findTakeoverTarget scans resident serves for one holding (or mirroring) the
// session, and returns a ready-to-use client for it.
//（原注释随走；发现/客户端/所有权协议经包，probe 退避经壳）
func (a *App) findTakeoverTarget(ctx context.Context, sessionPath string) (takeoverServeRecord, *http.Client, SessionTakeoverView, error) {
	records := discoverLocalTakeoverServesForMirror()
	// Handshake failures back off: a serve whose token file was rotated by a
	// later bootstrap would otherwise burn a failed login every probe.
	records = a.serveProbesFresh(records)
	var lastErr error
	for _, record := range records {
		client, err := session.TakeoverClient(ctx, a.takeoverHost(), record)
		if err != nil {
			a.noteServeProbeFailure(record.Base)
			lastErr = err
			continue
		}
		view, err := takeoverOwnership(ctx, client, record.Base, sessionPath)
		if err != nil {
			lastErr = err
			continue
		}
		if view.Holder == "serve" && !view.Mirrored {
			return record, client, view, nil
		}
	}
	if lastErr != nil {
		return takeoverServeRecord{}, nil, SessionTakeoverView{}, fmt.Errorf("no reachable local serve holds this session: %w", lastErr)
	}
	return takeoverServeRecord{}, nil, SessionTakeoverView{}, fmt.Errorf("no resident serve on this machine holds this session")
}

// QuerySessionTakeover reports whether the lease-blocked tab's session can be
// taken over from a local serve, plus the occupancy details the confirmation
// dialog shows (remote attached, turn running, holder identity).
//（原注释随走；wails 导出面签名保形）
func (a *App) QuerySessionTakeover(tabID string) (*SessionTakeoverView, error) {
	tab := a.tabByID(tabID)
	if tab == nil {
		return nil, fmt.Errorf("unknown tab")
	}
	path := strings.TrimSpace(tabCurrentSessionPath(tab))
	if path == "" {
		path = strings.TrimSpace(tab.SessionPath)
	}
	if path == "" {
		return &SessionTakeoverView{Available: false, Reason: "tab has no session"}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, _, view, err := a.findTakeoverTarget(ctx, path)
	if err != nil {
		// Task 456 ②/③: no resident serve holds the session — inspect the
		// LOCAL lease record before reporting the dead-end "no resident serve"
		// error. A self-held or dead-holder lease is adoptable right here; a
		// live local runtime at least gets pid + cleanup guidance instead of
		// an unsolvable message.
		if holder := a.inspectLocalLeaseHolder(path); holder.verdict != leaseHolderNone && holder.info != nil {
			if guidance, ok := localLeaseHolderGuidance(holder); ok {
				// tl1367: a reused-pid record is as adoptable as a dead-holder
				// record — the pid is alive but belongs to an unrelated program,
				// so the record is stale (the lock probe still arbitrates).
				adoptable := holder.verdict == leaseHolderSelf || holder.verdict == leaseHolderForeignDead || holder.verdict == leaseHolderForeignReused
				return &SessionTakeoverView{
					Available:   adoptable,
					Reason:      guidance,
					SessionPath: path,
					Holder:      "desktop-local",
					HolderPID:   holder.info.PID,
				}, nil
			}
		}
		return &SessionTakeoverView{Available: false, Reason: err.Error(), SessionPath: path}, nil
	}
	view.Available = true
	view.SessionPath = path
	return &view, nil
}

// TakeoverSession performs the confirmed takeover: Serve releases the session
// (draining or cancelling its active turn per mode) and the tab's deferred
// rebuild picks the now-free lease up. mode is "wait" or "interrupt".
//（原注释随走；wails 导出面签名保形；rebuild 事务留 main）
func (a *App) TakeoverSession(tabID, mode string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		return fmt.Errorf("unknown tab")
	}
	if a.takeoverTabState(tab) == takeoverTabUnavailable {
		return fmt.Errorf("tab is no longer waiting for a session lease")
	}
	path := strings.TrimSpace(tabCurrentSessionPath(tab))
	if path == "" {
		path = strings.TrimSpace(tab.SessionPath)
	}
	if path == "" {
		return fmt.Errorf("tab has no session")
	}
	if mode != "wait" && mode != "interrupt" {
		mode = "wait"
	}
	a.mu.RLock()
	sourceEpoch := a.runtimeEpochForTabLocked(tab)
	a.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), takeoverHandoffTimeout+30*time.Second)
	defer cancel()
	var record takeoverServeRecord
	var client *http.Client
	var view SessionTakeoverView
	var err error
	if takeoverFindTargetForTest != nil {
		record, client, view, err = takeoverFindTargetForTest(ctx, a, path)
	} else {
		record, client, view, err = a.findTakeoverTarget(ctx, path)
	}
	if err != nil {
		// Task 456 ②: the serve scan came up empty — the incident's dead end
		// ("no resident serve on this machine holds this session" for a
		// session this very window's background runtime held). Fall back to
		// desktop-internal adoption of the locally-held session; when even
		// that is refused, surface the pid-liveness guidance instead of the
		// unsolvable serve error.
		if adoptErr := a.adoptLocalLeaseHeldSession(tab, path); adoptErr == nil {
			return nil
		} else if guidance, ok := a.describeLocalLeaseBlocker(path); ok {
			return fmt.Errorf("%s", guidance)
		}
		return err
	}
	if view.Mirrored || view.Holder != "serve" {
		return fmt.Errorf("serve no longer holds this session (%s)", view.Holder)
	}
	body, err := json.Marshal(map[string]any{
		"sessionPath":    path,
		"targetWriterId": agent.SessionWriterID(),
		"force":          true,
		"mode":           mode,
		"timeoutMs":      takeoverHandoffTimeout.Milliseconds(),
	})
	if err != nil {
		return err
	}
	rawURL := serveURL(record.Base, "/handoff")
	resp, err := serveDo(ctx, client, http.MethodPost, rawURL, body)
	if err != nil {
		return fmt.Errorf("takeover handoff: %w", err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("takeover handoff: %s", strings.TrimSpace(string(respBody)))
	}
	var grant takeoverGrant
	if err := json.Unmarshal(respBody, &grant); err != nil || grant.MirrorID == "" || grant.HandoffID == "" || grant.SourceWriterID == "" {
		return fmt.Errorf("takeover handoff: invalid grant")
	}
	if grant.TargetWriterID != agent.SessionWriterID() {
		a.endFailedTakeover(record, client, grant)
		return fmt.Errorf("takeover handoff: grant targets another runtime")
	}
	if sessionRuntimeKey(grant.SessionPath) != "" && sessionRuntimeKey(grant.SessionPath) != sessionRuntimeKey(path) {
		a.endFailedTakeover(record, client, grant)
		return fmt.Errorf("takeover handoff: grant targets another session")
	}
	if hook := takeoverAfterGrantHookForTest; hook != nil {
		hook()
	}

	// The handoff request must not hold runtimeRebuildMu because Serve may wait
	// for an active turn. Once the grant exists, however, validation, targeted
	// acquisition, lease/mirror installation and controller publication are one
	// serialized transaction. A concurrent tab rebuild therefore wins before
	// acquisition or waits until this transaction commits; it can never be
	// overwritten by a stale takeover.
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	switch state := a.takeoverTabStateAt(tab, sourceEpoch, path); {
	case state == takeoverTabUnavailable || tab.SessionLeaseRuntimeKey() != "":
		a.endFailedTakeover(record, client, grant)
		return fmt.Errorf("tab changed while taking over the session; retry")
	case state == takeoverTabLocalSpectator:
		return a.promoteLocalTakeoverSpectator(tab, path, sourceEpoch, record, client, grant)
	}
	lease, err := agent.TryAcquireSessionLeaseWithHandoff(path, grant.SourceWriterID, grant.HandoffID)
	if err != nil {
		a.endFailedTakeover(record, client, grant)
		return userFacingSessionLeaseError("", err)
	}
	oldLease := tabSwapSessionLease(tab, lease)
	if oldLease != nil {
		tabSwapSessionLease(tab, oldLease)
		if err := lease.ReleaseForHandoff(grant.SourceWriterID, grant.ReturnHandoffID); err != nil {
			// This cannot be installed on the changed tab; let a return-only
			// mirror retain and retry it without disturbing the old tab lease.
			key := sessionRuntimeKey(path)
			a.registerTakeoverMirror(key, tabID, path, record, client, grant)
			a.takeoverMirrorForKey(key).HoldPendingReturn(lease)
			return fmt.Errorf("return takeover lease: %w", err)
		}
		a.endFailedTakeover(record, client, grant)
		return fmt.Errorf("tab already owns another session lease")
	}

	key := sessionRuntimeKey(path)
	a.registerTakeoverMirror(key, tabID, path, record, client, grant)
	previousStartup := tabGetStartupState(tab)
	pendingSequence := a.deferredRebuildSequence(tab.ID)
	err = a.rebuildStartupTabLocked(tab)
	if err == nil {
		ctrl := a.controllerForTab(tab)
		if ctrl == nil || sessionRuntimeKey(ctrl.SessionPath()) != key || tab.SessionLeaseRuntimeKey() != key {
			err = fmt.Errorf("session startup did not publish the handed-off controller")
		}
	}
	if err != nil {
		if returned := tab.TakeSessionLease(); returned != nil {
			if m := a.takeoverMirrorForKey(key); m != nil {
				m.ReturnLeaseAfterFailedTakeover(returned)
			} else if releaseErr := returned.ReleaseForHandoff(grant.SourceWriterID, grant.ReturnHandoffID); releaseErr != nil {
				tabAdoptSessionLease(tab, returned)
			}
		}
		a.mu.Lock()
		if a.tabs[tab.ID] == tab && !tab.Removed && tab.Ctrl == nil {
			tabRestoreStartupState(tab, previousStartup)
			a.setSessionRuntimePhaseLocked(tab, sessionRuntimeLeaseBlocked, &sessionLeaseBusyError{})
			a.saveTabsLocked()
		}
		a.mu.Unlock()
		return err
	}
	a.setTabReadOnly(tabID, false)
	a.clearDeferredRebuildVersion(tabID, pendingSequence)
	return nil
}

// returnTakeoverLeaseForShutdown publishes the reverse reservation while the
// tab still owns its lease. The controller snapshot has already completed in
// shutdownBody; a failed reservation leaves the lease installed so the normal
// release fallback can still make progress.
//（原注释随走；体原样留 main——shutdown 编排，注册表查询经壳）
func (a *App) returnTakeoverLeaseForShutdown(tab *WorkspaceTab) bool {
	if tab == nil {
		return false
	}
	path := strings.TrimSpace(tabCurrentSessionPath(tab))
	m := a.takeoverMirrorForKey(sessionRuntimeKey(path))
	if m == nil {
		return false
	}
	_, _, _, grant := m.SnapshotClient()
	if grant.SourceWriterID == "" || grant.ReturnHandoffID == "" {
		return false
	}
	lease := tab.TakeSessionLease()
	if lease == nil {
		return false
	}
	if err := lease.ReleaseForHandoff(grant.SourceWriterID, grant.ReturnHandoffID); err != nil {
		tabAdoptSessionLease(tab, lease)
		slog.Warn("desktop: reserve takeover lease return during shutdown", "session", path, "err", err)
		return false
	}
	return true
}

// tabHoldingSession returns the live tab currently owning the session path,
// using the same liveness notion as sessionParentLive. Mirrors outlive tab
// rebuilds, so lease-affecting actions must resolve the tab through the
// session rather than a snapshotted tab ID.
//（原注释随走；体原样留 main=App.mu 扫描纪律面，镜像 demote 经 host.TabHoldingSession 回调）
func (a *App) tabHoldingSession(sessionPath string) *WorkspaceTab {
	key := sessionRuntimeKey(sessionPath)
	if a == nil || key == "" {
		return nil
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	holding := func(tab *WorkspaceTab) bool {
		if tab == nil {
			return false
		}
		if sessionRuntimeKey(tab.SessionPath) == key {
			return true
		}
		return tab.Ctrl != nil && sessionRuntimeKey(tab.Ctrl.SessionPath()) == key
	}
	for _, tab := range a.tabs {
		if holding(tab) {
			return tab
		}
	}
	for _, tab := range a.detachedSessions {
		if holding(tab) {
			return tab
		}
	}
	return nil
}
