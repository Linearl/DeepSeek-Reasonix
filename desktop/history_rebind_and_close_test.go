package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/control"
	"reasonix/internal/event"
)

func TestRebindTabToLoadedSessionPersistsAndRestoresSessionProfile(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := globalTabWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}

	currentPath := filepath.Join(dir, "current.jsonl")
	targetPath := filepath.Join(dir, "target.jsonl")
	writeHistoryTestSession(t, currentPath, "current prompt")
	writeHistoryTestSession(t, targetPath, "target prompt")
	if err := agent.SaveBranchMetaPreserveUpdated(targetPath, agent.BranchMeta{
		TokenMode:        boot.TokenModeFull,
		Mode:             "yolo",
		ToolApprovalMode: control.ToolApprovalYolo,
	}); err != nil {
		t.Fatalf("SaveBranchMetaPreserveUpdated target: %v", err)
	}

	loaded, err := agent.LoadSession(targetPath)
	if err != nil {
		t.Fatalf("LoadSession: %v", err)
	}
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: currentPath, Label: "current", Sink: event.Discard})
	ctrl.SetMode(true, false)
	ctrl.SetToolApprovalMode(control.ToolApprovalAuto)
	defer ctrl.Close()

	app := NewApp()
	tab := &WorkspaceTab{
		ID:               "tab",
		Scope:            "global",
		WorkspaceRoot:    root,
		SessionPath:      currentPath,
		Ctrl:             ctrl,
		Ready:            true,
		Mode:             "plan",
		ToolApprovalMode: control.ToolApprovalAuto,
		Sink:             newTabSink("tab", app, nil),
		DisabledMCP:      map[string]ServerView{},
	}
	app.tabs[tab.ID] = tab
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID

	if err := app.rebindTabToLoadedSessionPath(tab, targetPath, loaded); err != nil {
		t.Fatalf("rebindTabToLoadedSessionPath: %v", err)
	}

	currentMeta, ok, err := agent.LoadBranchMeta(currentPath)
	if err != nil || !ok {
		t.Fatalf("LoadBranchMeta current ok=%v err=%v", ok, err)
	}
	if currentMeta.TokenMode != boot.TokenModeFull || currentMeta.AgentPreset != "" ||
		currentMeta.Mode != "plan" || currentMeta.ToolApprovalMode != control.ToolApprovalAuto {
		t.Fatalf("current session profile = token:%q preset:%q mode:%q approval:%q, want full/empty/plan/auto",
			currentMeta.TokenMode, currentMeta.AgentPreset, currentMeta.Mode, currentMeta.ToolApprovalMode)
	}
	if got := currentTabTokenMode(tab); got != boot.TokenModeFull {
		t.Fatalf("rebound token mode = %q, want full", got)
	}
	if got := currentTabMode(tab); got != "yolo" {
		t.Fatalf("rebound mode = %q, want yolo", got)
	}
	if got := currentTabToolApprovalMode(tab); got != control.ToolApprovalYolo {
		t.Fatalf("rebound tool approval = %q, want yolo", got)
	}
}

func TestRebindTabToDetachedSessionPreservesRunningSourceRuntime(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := globalTabWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}

	sourcePath := filepath.Join(dir, "running-source.jsonl")
	targetPath := filepath.Join(dir, "detached-target.jsonl")
	writeHistoryTestSession(t, sourcePath, "source prompt")
	writeHistoryTestSession(t, targetPath, "target prompt")
	loaded, err := agent.LoadSession(targetPath)
	if err != nil {
		t.Fatalf("load target: %v", err)
	}

	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}

	sourceRunner := &blockingRunner{started: make(chan struct{}), release: make(chan struct{})}
	sourceSink := newTabSink("visible", app, app.ctx)
	targetSink := newTabSink("detached", app, nil)
	installNoopRuntimeEvents(app, sourceSink, targetSink)
	sourceCtrl := control.New(control.Options{
		Runner: sourceRunner, SessionDir: dir, SessionPath: sourcePath,
		Label: "source", Sink: sourceSink,
	})
	targetCtrl := control.New(control.Options{
		SessionDir: dir, SessionPath: targetPath, Label: "target", Sink: targetSink,
	})
	tab := &WorkspaceTab{
		ID: "visible", Scope: "global", WorkspaceRoot: root,
		SessionPath: sourcePath, Ctrl: sourceCtrl, Ready: true, Sink: sourceSink,
		DisabledMCP: map[string]ServerView{},
	}
	app.tabs[tab.ID] = tab
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID
	if err := tabEnsureSessionLease(tab, sourcePath); err != nil {
		t.Fatalf("lease source: %v", err)
	}
	app.mu.Lock()
	app.newSessionRuntimeLocked(tab, sessionRuntimeKey(sourcePath))
	app.advanceSessionRuntimeEpochLocked(tab)
	app.mu.Unlock()

	targetLease, err := agent.TryAcquireSessionLease(targetPath)
	if err != nil {
		t.Fatalf("lease target: %v", err)
	}
	detachedTarget := &WorkspaceTab{
		ID: detachedRuntimeTabID(sessionRuntimeKey(targetPath)), Scope: "global",
		WorkspaceRoot: root, SessionPath: targetPath, Ctrl: targetCtrl,
		Ready: true, Sink: targetSink, DisabledMCP: map[string]ServerView{},
	}
	tabAdoptSessionLease(detachedTarget, targetLease)
	app.mu.Lock()
	app.detachedSessions[sessionRuntimeKey(targetPath)] = detachedTarget
	app.newSessionRuntimeLocked(detachedTarget, sessionRuntimeKey(targetPath))
	app.advanceSessionRuntimeEpochLocked(detachedTarget)
	app.mu.Unlock()
	sourceReleased := false
	t.Cleanup(func() {
		if !sourceReleased {
			close(sourceRunner.release)
		}
		sourceCtrl.Close()
		targetCtrl.Close()
		tab.ReleaseSessionLease()
		app.mu.RLock()
		detachedSource := app.detachedSessions[sessionRuntimeKey(sourcePath)]
		app.mu.RUnlock()
		if detachedSource != nil {
			detachedSource.ReleaseSessionLease()
		}
	})

	sourceCtrl.Submit("keep source running")
	select {
	case <-sourceRunner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("source turn did not start")
	}

	if err := app.rebindTabToLoadedSessionPath(tab, targetPath, loaded); err != nil {
		t.Fatalf("reattach target: %v", err)
	}
	if tab.Ctrl != targetCtrl || tab.SessionLeaseRuntimeKey() != sessionRuntimeKey(targetPath) {
		t.Fatalf("visible target runtime = ctrl %p lease %q, want %p/%q",
			tab.Ctrl, tab.SessionLeaseRuntimeKey(), targetCtrl, sessionRuntimeKey(targetPath))
	}
	if !sourceCtrl.Running() {
		t.Fatal("reattaching the target cancelled the running source controller")
	}
	app.mu.RLock()
	detachedSource := app.detachedSessions[sessionRuntimeKey(sourcePath)]
	targetStillDetached := app.detachedSessions[sessionRuntimeKey(targetPath)]
	app.mu.RUnlock()
	if detachedSource == nil || detachedSource.Ctrl != sourceCtrl ||
		detachedSource.SessionLeaseRuntimeKey() != sessionRuntimeKey(sourcePath) {
		t.Fatalf("running source was not preserved as detached runtime: %#v", detachedSource)
	}
	if targetStillDetached != nil {
		t.Fatalf("target remained detached after reattach: %#v", targetStillDetached)
	}

	close(sourceRunner.release)
	sourceReleased = true
	waitNotRunning(t, sourceCtrl)
}

func TestRebindTabToDetachedSessionReleasesIdleSourceSharedHost(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := globalTabWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}

	sourcePath := filepath.Join(dir, "idle-source.jsonl")
	targetPath := filepath.Join(dir, "detached-target.jsonl")
	writeHistoryTestSession(t, sourcePath, "source prompt")
	writeHistoryTestSession(t, targetPath, "target prompt")
	loaded, err := agent.LoadSession(targetPath)
	if err != nil {
		t.Fatalf("load target: %v", err)
	}

	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	hostKey := root
	sharedHost := app.acquireSharedHost(hostKey)
	if got := app.acquireSharedHost(hostKey); got != sharedHost {
		t.Fatal("source and detached target did not share one plugin host")
	}

	sourceSink := newTabSink("visible", app, app.ctx)
	targetSink := newTabSink("detached", app, nil)
	installNoopRuntimeEvents(app, sourceSink, targetSink)
	sourceCtrl := control.New(control.Options{
		SessionDir: dir, SessionPath: sourcePath, Label: "source",
		Sink: sourceSink, Host: sharedHost,
	})
	targetCtrl := control.New(control.Options{
		SessionDir: dir, SessionPath: targetPath, Label: "target",
		Sink: targetSink, Host: sharedHost,
	})
	tab := &WorkspaceTab{
		ID: "visible", Scope: "global", WorkspaceRoot: root,
		SessionPath: sourcePath, Ctrl: sourceCtrl, Ready: true, Sink: sourceSink,
		SharedHostKey: hostKey, DisabledMCP: map[string]ServerView{},
	}
	app.tabs[tab.ID] = tab
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID
	if err := tabEnsureSessionLease(tab, sourcePath); err != nil {
		t.Fatalf("lease source: %v", err)
	}
	app.mu.Lock()
	app.newSessionRuntimeLocked(tab, sessionRuntimeKey(sourcePath))
	app.advanceSessionRuntimeEpochLocked(tab)
	app.mu.Unlock()

	targetLease, err := agent.TryAcquireSessionLease(targetPath)
	if err != nil {
		t.Fatalf("lease target: %v", err)
	}
	detachedTarget := &WorkspaceTab{
		ID: detachedRuntimeTabID(sessionRuntimeKey(targetPath)), Scope: "global",
		WorkspaceRoot: root, SessionPath: targetPath, Ctrl: targetCtrl,
		Ready: true, Sink: targetSink, SharedHostKey: hostKey,
		DisabledMCP: map[string]ServerView{},
	}
	tabAdoptSessionLease(detachedTarget, targetLease)
	app.mu.Lock()
	app.detachedSessions[sessionRuntimeKey(targetPath)] = detachedTarget
	app.newSessionRuntimeLocked(detachedTarget, sessionRuntimeKey(targetPath))
	app.advanceSessionRuntimeEpochLocked(detachedTarget)
	app.mu.Unlock()
	t.Cleanup(func() {
		sourceCtrl.Close()
		targetCtrl.Close()
		tab.ReleaseSessionLease()
		detachedTarget.ReleaseSessionLease()
		app.closeAllSharedHosts()
	})

	if refs, ok := sharedHostRefsForTest(t, app, hostKey); !ok || refs != 2 {
		t.Fatalf("shared host refs before reattach = %d, present=%v, want 2/true", refs, ok)
	}
	tab.SessionGeneration = 7
	sourceSink.SetSessionGeneration(7)
	if err := app.rebindTabToLoadedSessionPath(tab, targetPath, loaded); err != nil {
		t.Fatalf("reattach target: %v", err)
	}
	if tab.SessionGeneration != 8 || tab.Sink != targetSink || targetSink.SessionGenerationSnapshot() != 8 {
		t.Fatalf("reattached generation: tab=%d sink=%d, want 8", tab.SessionGeneration, targetSink.SessionGenerationSnapshot())
	}
	if tab.Ctrl != targetCtrl || tab.SharedHostKey != hostKey {
		t.Fatalf("visible target runtime = ctrl %p host %q, want %p/%q",
			tab.Ctrl, tab.SharedHostKey, targetCtrl, hostKey)
	}
	if refs, ok := sharedHostRefsForTest(t, app, hostKey); !ok || refs != 1 {
		t.Fatalf("shared host refs after reattach = %d, present=%v, want 1/true", refs, ok)
	}
}

func newAtomicRebindTestApp(t *testing.T) (*App, *WorkspaceTab, control.SessionAPI, string, string, *agent.Session) {
	t.Helper()
	isolateDesktopUserDirs(t)
	root := globalTabWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}
	sourcePath := filepath.Join(dir, "atomic-source.jsonl")
	targetPath := filepath.Join(dir, "atomic-target.jsonl")
	writeHistoryTestSession(t, sourcePath, "source prompt")
	writeHistoryTestSession(t, targetPath, "target prompt")
	if err := agent.SaveBranchMetaPreserveUpdated(targetPath, agent.BranchMeta{
		TokenMode:        boot.TokenModeDelivery,
		Mode:             "normal",
		ToolApprovalMode: control.ToolApprovalAsk,
	}); err != nil {
		t.Fatalf("save target profile: %v", err)
	}
	loaded, err := agent.LoadSession(targetPath)
	if err != nil {
		t.Fatalf("load target: %v", err)
	}
	sourceSession, err := agent.LoadSession(sourcePath)
	if err != nil {
		t.Fatalf("load source: %v", err)
	}
	exec := agent.New(nil, nil, sourceSession, agent.Options{}, event.Discard)
	oldCtrl := control.New(control.Options{
		Executor: exec, SessionDir: dir, SessionPath: sourcePath, Label: "source", Sink: event.Discard,
	})
	oldCtrl.Resume(sourceSession, sourcePath)
	oldCtrl.SetPlanMode(true)
	oldCtrl.SetToolApprovalMode(control.ToolApprovalYolo)

	app := NewApp()
	app.ctx = context.Background()
	app.readyHook = func() {}
	tab := &WorkspaceTab{
		ID:               "atomic-rebind",
		Scope:            "global",
		WorkspaceRoot:    root,
		SessionPath:      sourcePath,
		Ctrl:             oldCtrl,
		Ready:            true,
		Model:            "",
		Mode:             "plan-yolo",
		ToolApprovalMode: control.ToolApprovalYolo,
		Sink:             newTabSink("atomic-rebind", app, app.ctx),
		DisabledMCP:      map[string]ServerView{},
	}
	app.tabs[tab.ID] = tab
	app.tabOrder = []string{tab.ID}
	app.activeTabID = tab.ID
	if err := tabEnsureSessionLease(tab, sourcePath); err != nil {
		t.Fatalf("lease source: %v", err)
	}
	app.mu.Lock()
	app.newSessionRuntimeLocked(tab, sessionRuntimeKey(sourcePath))
	app.advanceSessionRuntimeEpochLocked(tab)
	app.mu.Unlock()
	t.Cleanup(func() {
		if ctrl := app.controllerForTab(tab); ctrl != nil {
			ctrl.Close()
		}
		tab.ReleaseSessionLease()
	})
	return app, tab, oldCtrl, sourcePath, targetPath, loaded
}

func assertAtomicRebindFailurePreservedSource(
	t *testing.T,
	app *App,
	tab *WorkspaceTab,
	oldCtrl control.SessionAPI,
	sourcePath string,
	targetPath string,
	oldEpoch string,
) {
	t.Helper()
	if got := app.controllerForTab(tab); got != oldCtrl {
		t.Fatalf("controller after failed rebind = %p, want source %p", got, oldCtrl)
	}
	if tab.SessionGeneration != 0 || tab.Sink.SessionGenerationSnapshot() != 0 {
		t.Fatal("failed rebind advanced the source generation")
	}
	if got := tabCurrentSessionPath(tab); sessionRuntimeKey(got) != sessionRuntimeKey(sourcePath) {
		t.Fatalf("session path after failed rebind = %q, want %q", got, sourcePath)
	}
	if got := tab.SessionLeaseRuntimeKey(); got != sessionRuntimeKey(sourcePath) {
		t.Fatalf("lease after failed rebind = %q, want source key %q", got, sessionRuntimeKey(sourcePath))
	}
	if !oldCtrl.PlanMode() || oldCtrl.ToolApprovalMode() != control.ToolApprovalYolo ||
		currentTabTokenMode(tab) != boot.TokenModeFull {
		t.Fatalf("source profile changed after failed rebind: plan=%v approval=%q token=%q",
			oldCtrl.PlanMode(), oldCtrl.ToolApprovalMode(), currentTabTokenMode(tab))
	}
	app.mu.RLock()
	view := app.sessionRuntimeViewLocked(tab)
	sourceRuntime := app.runtimeBySessionKey[sessionRuntimeKey(sourcePath)]
	targetRuntime := app.runtimeBySessionKey[sessionRuntimeKey(targetPath)]
	app.mu.RUnlock()
	if view.Phase != sessionRuntimeReady || view.Epoch != oldEpoch {
		t.Fatalf("runtime after failed rebind = phase %q epoch %q, want ready/%q", view.Phase, view.Epoch, oldEpoch)
	}
	if sourceRuntime == nil || sourceRuntime.Owner != tab || targetRuntime != nil {
		t.Fatalf("registry after failed rebind source=%#v target=%#v", sourceRuntime, targetRuntime)
	}
	if meta := app.MetaForTab(tab.ID); !meta.Ready || meta.Runtime.Phase != sessionRuntimeReady {
		t.Fatalf("failed rebind disabled source runtime: ready=%v phase=%q", meta.Ready, meta.Runtime.Phase)
	}
}

func TestRebindTargetLeaseFailureKeepsSourceRuntimeAtomic(t *testing.T) {
	app, tab, oldCtrl, sourcePath, targetPath, loaded := newAtomicRebindTestApp(t)
	app.mu.RLock()
	oldEpoch := app.sessionRuntimeViewLocked(tab).Epoch
	app.mu.RUnlock()

	holder, err := agent.TryAcquireSessionLease(targetPath)
	if err != nil {
		t.Fatalf("hold target lease: %v", err)
	}
	defer holder.Release()

	err = app.rebindTabToLoadedSessionPath(tab, targetPath, loaded)
	if !errors.Is(err, agent.ErrSessionLeaseHeld) {
		t.Fatalf("rebind error = %v, want ErrSessionLeaseHeld", err)
	}
	assertAtomicRebindFailurePreservedSource(t, app, tab, oldCtrl, sourcePath, targetPath, oldEpoch)
	if _, err := agent.TryAcquireSessionLease(sourcePath); !errors.Is(err, agent.ErrSessionLeaseHeld) {
		t.Fatalf("source lease became acquirable after failed target claim: %v", err)
	}
}

func TestRebindPostLeaseValidationFailureRollsBackCandidate(t *testing.T) {
	app, tab, oldCtrl, sourcePath, targetPath, loaded := newAtomicRebindTestApp(t)
	app.mu.RLock()
	oldEpoch := app.sessionRuntimeViewLocked(tab).Epoch
	app.mu.RUnlock()
	app.rebindCandidateHook = func(stage string) error {
		if stage == "lease_acquired" {
			return errors.New("injected post-lease validation failure")
		}
		return nil
	}

	err := app.rebindTabToLoadedSessionPath(tab, targetPath, loaded)
	if err == nil || !strings.Contains(err.Error(), "injected post-lease") {
		t.Fatalf("rebind error = %v, want injected validation failure", err)
	}
	assertAtomicRebindFailurePreservedSource(t, app, tab, oldCtrl, sourcePath, targetPath, oldEpoch)
	targetLease, err := agent.TryAcquireSessionLease(targetPath)
	if err != nil {
		t.Fatalf("candidate target lease leaked after rollback: %v", err)
	}
	targetLease.Release()
}

func TestCloseTabPersistsSessionProfileBeforeRemovingVisibleTab(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := globalTabWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}

	currentPath := filepath.Join(dir, "profile.jsonl")
	otherPath := filepath.Join(dir, "other.jsonl")
	writeHistoryTestSession(t, currentPath, "profile prompt")
	writeHistoryTestSession(t, otherPath, "other prompt")
	if err := agent.SaveBranchMetaPreserveUpdated(currentPath, agent.BranchMeta{}); err != nil {
		t.Fatalf("SaveBranchMetaPreserveUpdated current: %v", err)
	}

	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: currentPath, Label: "profile", Sink: event.Discard})
	ctrl.SetMode(true, false)
	ctrl.SetToolApprovalMode(control.ToolApprovalAuto)
	ctrl.SetGoal("finish the review")

	app := NewApp()
	tab := &WorkspaceTab{
		ID:               "profile",
		Scope:            "global",
		WorkspaceRoot:    root,
		SessionPath:      currentPath,
		Ctrl:             ctrl,
		Ready:            true,
		Mode:             "plan",
		ToolApprovalMode: control.ToolApprovalAuto,
		Sink:             newTabSink("profile", app, nil),
		DisabledMCP:      map[string]ServerView{},
	}
	other := &WorkspaceTab{
		ID:            "other",
		Scope:         "global",
		WorkspaceRoot: root,
		SessionPath:   otherPath,
		Ready:         true,
		DisabledMCP:   map[string]ServerView{},
	}
	app.tabs[tab.ID] = tab
	app.tabs[other.ID] = other
	app.tabOrder = []string{tab.ID, other.ID}
	app.activeTabID = tab.ID

	if err := app.CloseTab(tab.ID); err != nil {
		t.Fatalf("CloseTab: %v", err)
	}

	meta, ok, err := agent.LoadBranchMeta(currentPath)
	if err != nil || !ok {
		t.Fatalf("LoadBranchMeta current ok=%v err=%v", ok, err)
	}
	if meta.TokenMode != boot.TokenModeFull || meta.AgentPreset != "" ||
		meta.Mode != "plan" || meta.ToolApprovalMode != control.ToolApprovalAuto || meta.Goal != "finish the review" {
		t.Fatalf("closed session profile = token:%q preset:%q mode:%q approval:%q goal:%q, want full/empty/plan/auto/goal",
			meta.TokenMode, meta.AgentPreset, meta.Mode, meta.ToolApprovalMode, meta.Goal)
	}
}

func TestKeepOnlyVisibleTabPersistsRemovedSessionProfile(t *testing.T) {
	isolateDesktopUserDirs(t)
	root := globalTabWorkspaceRoot()
	dir := desktopSessionDir(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}

	keepPath := filepath.Join(dir, "keep.jsonl")
	removedPath := filepath.Join(dir, "removed.jsonl")
	writeHistoryTestSession(t, keepPath, "keep prompt")
	writeHistoryTestSession(t, removedPath, "removed prompt")
	if err := agent.SaveBranchMetaPreserveUpdated(removedPath, agent.BranchMeta{}); err != nil {
		t.Fatalf("SaveBranchMetaPreserveUpdated removed: %v", err)
	}

	removedCtrl := control.New(control.Options{SessionDir: dir, SessionPath: removedPath, Label: "removed", Sink: event.Discard})
	removedCtrl.SetMode(true, false)
	removedCtrl.SetToolApprovalMode(control.ToolApprovalAuto)
	removedCtrl.SetGoal("keep this profile")

	app := NewApp()
	keep := &WorkspaceTab{
		ID:            "keep",
		Scope:         "global",
		WorkspaceRoot: root,
		SessionPath:   keepPath,
		Ready:         true,
		DisabledMCP:   map[string]ServerView{},
	}
	removed := &WorkspaceTab{
		ID:               "removed",
		Scope:            "global",
		WorkspaceRoot:    root,
		SessionPath:      removedPath,
		Ctrl:             removedCtrl,
		Ready:            true,
		Mode:             "plan",
		ToolApprovalMode: control.ToolApprovalAuto,
		Sink:             newTabSink("removed", app, nil),
		DisabledMCP:      map[string]ServerView{},
	}
	app.tabs[keep.ID] = keep
	app.tabs[removed.ID] = removed
	app.tabOrder = []string{keep.ID, removed.ID}
	app.activeTabID = removed.ID

	if _, err := app.keepOnlyVisibleTab(keep.ID); err != nil {
		t.Fatalf("keepOnlyVisibleTab: %v", err)
	}

	meta, ok, err := agent.LoadBranchMeta(removedPath)
	if err != nil || !ok {
		t.Fatalf("LoadBranchMeta removed ok=%v err=%v", ok, err)
	}
	if meta.TokenMode != boot.TokenModeFull || meta.AgentPreset != "" ||
		meta.Mode != "plan" || meta.ToolApprovalMode != control.ToolApprovalAuto || meta.Goal != "keep this profile" {
		t.Fatalf("removed session profile = token:%q preset:%q mode:%q approval:%q goal:%q, want full/empty/plan/auto/goal",
			meta.TokenMode, meta.AgentPreset, meta.Mode, meta.ToolApprovalMode, meta.Goal)
	}
}
