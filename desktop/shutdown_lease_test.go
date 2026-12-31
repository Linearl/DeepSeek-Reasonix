package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/provider"
)

func leasedShutdownTab(t *testing.T, a *App, id string) *WorkspaceTab {
	t.Helper()
	path := write456SessionPath(t, id+".jsonl")
	tab := &WorkspaceTab{ID: id, SessionPath: path}
	if err := tabEnsureSessionLease(tab, path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tab.ReleaseSessionLease)
	a.tabs[id] = tab
	return tab
}

func TestShutdownReleasesIdleTabLeasesBeforeRestore(t *testing.T) {
	isolateDesktopUserDirs(t)
	const childPath = "REASONIX_TEST_SHUTDOWN_LEASE_PATH"
	if path := os.Getenv(childPath); path != "" {
		// No fixture release: only the real shutdown hook can retire this record.
		child := NewApp()
		tab := &WorkspaceTab{ID: "interrupted", SessionPath: path}
		child.tabs[tab.ID] = tab
		if err := tabEnsureSessionLease(tab, path); err != nil {
			t.Fatal(err)
		}
		child.ForceQuit.Store(true)
		if child.beforeClose(context.Background()) || !agent.SessionLeaseHeldByCurrentRuntime(path) {
			t.Fatal("manual quit must defer lease teardown until shutdown")
		}
		child.shutdown(context.Background())
		return
	}
	path := write456SessionPath(t, "interrupted.jsonl")
	cmd := exec.Command(os.Args[0], "-test.run=^TestShutdownReleasesIdleTabLeasesBeforeRestore$")
	cmd.Env = append(os.Environ(), childPath+"="+path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("manual quit helper: %v: %s", err, out)
	}
	logs := captureVerdictLogs(t, func() {
		NewApp().reconcileRestoredSessionKeys([]desktopTabEntry{{SessionPath: path}})
	})
	if strings.Contains(logs, "retired stale lease record") {
		t.Errorf("restart required stale cleanup: %s", logs)
	}
	a := NewApp()
	visible := leasedShutdownTab(t, a, "visible")
	detached := leasedShutdownTab(t, a, "detached")
	delete(a.tabs, detached.ID)
	a.detachedSessions = map[string]*WorkspaceTab{detached.SessionLeaseRuntimeKey(): detached}
	ready := leasedShutdownTab(t, a, "ready")
	ctrl := &shutdownSnapshotController{SessionAPI: control.New(control.Options{SessionPath: ready.SessionPath})}
	ready.Ctrl = ctrl
	a.detachedSessions[ready.SessionLeaseRuntimeKey()] = ready
	a.tabs["blank"] = &WorkspaceTab{ID: "blank"}
	a.tabs["missing"] = nil

	a.shutdown(context.Background())
	if len(ctrl.calls) != 2 {
		t.Fatalf("duplicate visible/detached owner closed more than once: %v", ctrl.calls)
	}
	for _, tab := range []*WorkspaceTab{visible, detached, ready} {
		path := tab.SessionPath
		if _, err := agent.LoadSessionLeaseInfo(path); !os.IsNotExist(err) {
			t.Errorf("%s: owner record survived shutdown: %v", tab.ID, err)
			continue
		}
		if tab.SessionLeaseRuntimeKey() != "" || agent.SessionLeaseHeldByCurrentRuntime(path) {
			t.Errorf("%s: lease still registered", tab.ID)
		}
		next, err := agent.TryAcquireSessionLease(path)
		if err != nil {
			t.Fatal(err)
		}
		next.Release()
	}
}

func TestShutdownSavesPendingMessageBeforeRelease(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	dir := t.TempDir()
	path := filepath.Join(dir, "shutdown-durable.jsonl")
	ctrl := newAuthorityTestController(t, dir, path, "durable")
	t.Cleanup(ctrl.Close)
	tab := &WorkspaceTab{ID: "durable", Ctrl: ctrl, Ready: true, SessionPath: path}
	a.tabs[tab.ID] = tab
	if err := tabEnsureSessionLease(tab, path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tab.ReleaseSessionLease)
	if err := bindTabWriteAuthority(tab, ctrl); err != nil {
		t.Fatal(err)
	}
	const message = "pending at manual quit"
	ctrl.Executor().Session().Add(provider.Message{Role: provider.RoleUser, Content: message})
	if !ctrl.SessionHasUnsavedChanges() {
		t.Fatal("fixture requires an unsaved message")
	}
	a.shutdown(context.Background())
	next, err := agent.TryAcquireSessionLease(path)
	if err != nil {
		t.Fatalf("cannot reopen saved session: %v", err)
	}
	defer next.Release()
	saved, err := agent.LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(saved.Messages); n == 0 || saved.Messages[n-1].Content != message {
		t.Fatal("pending message missing from the reopened session")
	}
}

type guardedShutdownController struct {
	*shutdownSnapshotController
	dirty  bool
	status control.RuntimeStatus
}

func (c *guardedShutdownController) SessionHasUnsavedChanges() bool       { return c.dirty }
func (c *guardedShutdownController) RuntimeStatus() control.RuntimeStatus { return c.status }

func TestShutdownPreservesUnsafeLeases(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	for _, tc := range []struct {
		name   string
		dirty  bool
		status control.RuntimeStatus
		err    error
	}{
		{name: "failed", err: errors.New("snapshot failed")},
		{name: "dirty", dirty: true},
		{name: "running", status: control.RuntimeStatus{Running: true}},
		{name: "prompt", status: control.RuntimeStatus{PendingPrompt: true}},
		{name: "jobs", status: control.RuntimeStatus{BackgroundJobs: 1}},
	} {
		tab := leasedShutdownTab(t, a, tc.name)
		tab.Ctrl = &guardedShutdownController{
			shutdownSnapshotController: &shutdownSnapshotController{sessionPath: tab.SessionPath, shutdown: func() error { return tc.err }},
			dirty:                      tc.dirty, status: tc.status,
		}
	}
	building := leasedShutdownTab(t, a, "building")
	building.BuildDone = make(chan struct{})
	saving := leasedShutdownTab(t, a, "saving")
	saving.Saving = true
	unsettled := leasedShutdownTab(t, a, "unsettled")
	unsettled.SaveFailures = 1
	leasedShutdownTab(t, a, "ready-without-controller").Ready = true
	foreignPath := write456SessionPath(t, "foreign.jsonl")
	release := spawnForeignLeaseHolder(t, foreignPath)
	defer release()
	a.tabs["foreign"] = &WorkspaceTab{ID: "foreign", ReadOnly: true, SessionPath: foreignPath}
	a.shutdown(context.Background())
	info, locked, err := agent.InspectSessionLease(foreignPath)
	if err != nil || !locked || info == nil || info.PID == os.Getpid() {
		t.Fatalf("foreign lease changed: locked=%v err=%v", locked, err)
	}
	delete(a.tabs, "foreign")
	for id, tab := range a.tabs {
		if !agent.SessionLeaseHeldByCurrentRuntime(tab.SessionPath) {
			t.Errorf("%s: released an unsafe lease", id)
		}
	}
}

func TestShutdownConcurrentCallsShareTeardown(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	tab := leasedShutdownTab(t, a, "duplicate")
	started, resume := make(chan struct{}), make(chan struct{})
	ctrl := &shutdownSnapshotController{SessionAPI: control.New(control.Options{SessionPath: tab.SessionPath})}
	ctrl.shutdown = func() error {
		if len(ctrl.calls) == 1 {
			close(started)
			<-resume
		}
		return nil
	}
	tab.Ctrl = ctrl
	done := make(chan struct{}, 2)
	quit := func() {
		a.shutdown(context.Background())
		done <- struct{}{}
	}
	go quit()
	<-started
	go quit()
	select {
	case <-done:
		close(resume)
		<-done
		t.Fatal("second shutdown returned before the final snapshot")
	case <-time.After(25 * time.Millisecond):
	}
	close(resume)
	<-done
	<-done
	if len(ctrl.calls) != 2 || agent.SessionLeaseHeldByCurrentRuntime(tab.SessionPath) {
		t.Fatalf("want one snapshot, close and release, got %v, key=%q", ctrl.calls, tab.SessionLeaseRuntimeKey())
	}
}

func TestShutdownTimeoutKeepsLeaseAndClosesNextTab(t *testing.T) {
	isolateDesktopUserDirs(t)
	old := shutdownTabCloseTimeout
	shutdownTabCloseTimeout = 50 * time.Millisecond
	t.Cleanup(func() { shutdownTabCloseTimeout = old })
	a := NewApp()
	blocked := leasedShutdownTab(t, a, "blocked")
	other := leasedShutdownTab(t, a, "other")
	resume, finished := make(chan struct{}), make(chan struct{})
	blocked.Ctrl = &guardedShutdownController{shutdownSnapshotController: &shutdownSnapshotController{
		sessionPath: blocked.SessionPath, shutdown: func() error {
			<-resume
			close(finished)
			return nil
		},
	}}
	a.shutdown(context.Background())
	held := agent.SessionLeaseHeldByCurrentRuntime(blocked.SessionPath)
	close(resume)
	<-finished
	if !held || agent.SessionLeaseHeldByCurrentRuntime(other.SessionPath) {
		t.Fatalf("snapshot timed out: blocked held=%v, other held=%v", held, other.SessionLeaseRuntimeKey() != "")
	}
}

func TestShutdownDoesNotReleaseSuccessorOrHandoff(t *testing.T) {
	isolateDesktopUserDirs(t)
	a := NewApp()
	tab := leasedShutdownTab(t, a, "rebound")
	tab.Ctrl = &guardedShutdownController{shutdownSnapshotController: &shutdownSnapshotController{
		sessionPath: tab.SessionPath, shutdown: func() error {
			tab.ReleaseSessionLease()
			if err := tabEnsureSessionLease(tab, tab.SessionPath); err != nil {
				t.Errorf("bind successor: %v", err)
				return err
			}
			return nil
		},
	}}
	reserved := leasedShutdownTab(t, a, "handoff")
	lease := reserved.TakeSessionLease()
	defer lease.Release()
	if err := lease.ReleaseForHandoff(agent.SessionWriterID(), "resume"); err != nil {
		t.Fatal(err)
	}
	mirror := leasedShutdownTab(t, a, "mirror")
	a.registerTakeoverMirror(mirror.SessionLeaseRuntimeKey(), mirror.ID, mirror.SessionPath, takeoverServeRecord{}, nil,
		takeoverGrant{SourceWriterID: agent.SessionWriterID(), ReturnHandoffID: "return"})
	a.shutdown(context.Background())
	if !agent.SessionLeaseHeldByCurrentRuntime(tab.SessionPath) {
		t.Fatal("shutdown released the successor generation")
	}
	a.reconcileRestoredSessionKeys([]desktopTabEntry{{SessionPath: reserved.SessionPath}})
	next, err := agent.TryAcquireSessionLeaseWithHandoff(reserved.SessionPath, agent.SessionWriterID(), "resume")
	if err != nil {
		t.Fatalf("reserved handoff lost: %v", err)
	}
	next.Release()
	returned, err := agent.TryAcquireSessionLeaseWithHandoff(mirror.SessionPath, agent.SessionWriterID(), "return")
	if err != nil {
		t.Fatalf("reverse takeover reservation lost: %v", err)
	}
	returned.Release()
}
