package main

// remote_tab_review_adoption_test.go — remote tab 回归测试·adoption 互斥与前景卷（tl2012 E 批纯移动拆分，源 remote_tab_review_regressions_test.go）。
// rejected resume 调和族、adoption 拒覆盖族、commit 发布门、前景 runtime 重置、可见性提交等待、观众路由抗 foreground 标记。
// 逐字节搬运零变更。

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

func TestRemoteRejectedResumeReconciliationWaitsForFramePublication(t *testing.T) {
	const previousPath = "/sessions/previous.jsonl"
	const targetPath = "/sessions/target.jsonl"
	const authoritativePath = "/sessions/authoritative.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Path: targetPath},
		Routing: remoteTabSessionRouting{
			CurrentPath: targetPath, RehydratingPath: targetPath, Running: map[string]bool{},
		},
	}
	frameEntered := make(chan struct{})
	releaseFrame := make(chan struct{})
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = func(name string, payload any) {
		log.add(name, payload)
		if name == "remote-tab:"+tab.Id+":event" {
			close(frameEntered)
			<-releaseFrame
		}
	}
	frameDone := make(chan bool, 1)
	go func() {
		frame := json.RawMessage(`{"kind":"text","text":"target-frame","sessionPath":"/sessions/target.jsonl"}`)
		frameDone <- a.registry.PublishRemoteTabFrameForRoute(tab.Id, tab, client, tab.Gen, targetPath, true, "text", frame)
	}()
	select {
	case <-frameEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("target frame did not reach publication")
	}
	reconcileDone := make(chan struct{})
	go func() {
		route := desktopremote.TabProvisionalResume{TargetPath: targetPath, PreviousPath: previousPath, Active: true}
		a.registry.ReconcileTabRejectedResume(tab.Id, tab, client, tab.Gen, route, serveSessionEntry{Path: authoritativePath}, errors.New("resume response lost"))
		close(reconcileDone)
	}()
	select {
	case <-reconcileDone:
		t.Fatal("ambiguous-resume reconciliation overtook an in-flight frame")
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseFrame)
	if !<-frameDone {
		t.Fatal("target frame was rejected before authoritative reconciliation")
	}
	select {
	case <-reconcileDone:
	case <-time.After(2 * time.Second):
		t.Fatal("ambiguous-resume reconciliation did not complete")
	}
	events := strings.Join(log.recorded(), "\n")
	frameIndex := strings.Index(events, "target-frame")
	readyIndex := strings.LastIndex(events, "remote-tab:"+tab.Id+":state")
	if frameIndex < 0 || readyIndex < frameIndex {
		t.Fatalf("authoritative ready barrier overtook the target frame: %s", events)
	}
	a.registry.Mu.Lock()
	currentPath := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if currentPath != authoritativePath {
		t.Fatalf("reconciled route = %q, want %q", currentPath, authoritativePath)
	}
}

func TestRemoteRejectedResumeReconciliationCannotOverwriteNewerAdoption(t *testing.T) {
	const previousPath = "/sessions/previous.jsonl"
	const targetPath = "/sessions/target.jsonl"
	const staleAuthoritativePath = "/sessions/stale-authoritative.jsonl"
	const newerPath = "/sessions/newer.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Path: targetPath},
		Routing: remoteTabSessionRouting{
			CurrentPath: targetPath, RehydratingPath: targetPath, Running: map[string]bool{},
		},
	}
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add
	// This route marker arrives after the reconciliation query returned C but
	// before its caller acquired the route/publication mutex.
	a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, newerPath, true)
	eventsBefore := len(log.recorded())
	route := desktopremote.TabProvisionalResume{TargetPath: targetPath, PreviousPath: previousPath, Active: true}
	a.registry.ReconcileTabRejectedResume(tab.Id, tab, client, tab.Gen, route, serveSessionEntry{Path: staleAuthoritativePath}, errors.New("resume response lost"))
	a.registry.Mu.Lock()
	currentPath := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if currentPath != newerPath {
		t.Fatalf("stale reconciliation replaced newer route with %q, want %q", currentPath, newerPath)
	}
	if eventsAfter := len(log.recorded()); eventsAfter != eventsBefore {
		t.Fatalf("stale reconciliation emitted %d events after newer adoption, want 0", eventsAfter-eventsBefore)
	}
}

func TestRemoteRejectedResumeReconcilesReselectedCurrentSession(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const authoritativePath = "/sessions/authoritative.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Path: currentPath},
		Routing: remoteTabSessionRouting{CurrentPath: currentPath, PathRevision: 9, Running: map[string]bool{}},
	}
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add
	route := a.registry.BeginTabProvisionalResume(tab.Id, tab, client, tab.Gen, currentPath)
	if route.Active || route.PathRevision != 9 {
		t.Fatalf("reselection route = %+v, want inactive revision 9", route)
	}
	a.registry.ReconcileTabRejectedResume(tab.Id, tab, client, tab.Gen, route, serveSessionEntry{Path: authoritativePath}, errors.New("resume response lost"))
	a.registry.Mu.Lock()
	got := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if got != authoritativePath {
		t.Fatalf("reselected current route = %q, want authoritative %q", got, authoritativePath)
	}
	if log.count("remote-tab:"+tab.Id+":state") != 1 {
		t.Fatalf("authoritative reconciliation did not publish one ready barrier: %v", log.recorded())
	}
}

func TestRemoteRejectedResumeRollbackCannotMarkNewerRouteErrored(t *testing.T) {
	const previousPath = "/sessions/previous.jsonl"
	const targetPath = "/sessions/target.jsonl"
	const newerPath = "/sessions/newer.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Path: previousPath},
		Routing: remoteTabSessionRouting{CurrentPath: previousPath, Running: map[string]bool{}},
	}
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add
	route := a.registry.BeginTabProvisionalResume(tab.Id, tab, client, tab.Gen, targetPath)
	a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, newerPath, true)
	eventsBefore := len(log.recorded())
	a.registry.ReconcileTabRejectedResume(tab.Id, tab, client, tab.Gen, route, serveSessionEntry{Path: previousPath}, errors.New("resume response lost"))
	a.registry.Mu.Lock()
	got := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if got != newerPath {
		t.Fatalf("stale rollback replaced newer route with %q, want %q", got, newerPath)
	}
	if eventsAfter := len(log.recorded()); eventsAfter != eventsBefore {
		t.Fatalf("stale rollback emitted %d events after newer adoption, want 0", eventsAfter-eventsBefore)
	}
}

func TestRemoteReselectionSuccessCannotOverwriteNewerAdoption(t *testing.T) {
	const previousPath = "/sessions/previous.jsonl"
	const newerPath = "/sessions/newer.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Path: previousPath},
		Routing: remoteTabSessionRouting{CurrentPath: previousPath, PathRevision: 3, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	route := a.registry.BeginTabProvisionalResume(tab.Id, tab, client, tab.Gen, previousPath)
	a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, newerPath, true)
	if _, committed := a.registry.CommitTabResume(tab.Id, tab, client, tab.Gen, route, serveSessionEntry{Path: previousPath}, "Previous"); committed {
		t.Fatal("late reselection success overwrote a newer route")
	}
	a.registry.Mu.Lock()
	got := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if got != newerPath {
		t.Fatalf("late reselection changed route to %q, want %q", got, newerPath)
	}
}

func TestRemoteResumeCommitPublicationBlocksNewerAdoption(t *testing.T) {
	isolateDesktopUserDirs(t)
	const targetPath = "/sessions/target.jsonl"
	const newerPath = "/sessions/newer.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Path: targetPath},
		Routing: remoteTabSessionRouting{
			CurrentPath: targetPath, RehydratingPath: targetPath, PathRevision: 4, Running: map[string]bool{},
		},
	}
	metadataEntered := make(chan struct{})
	releaseMetadata := make(chan struct{})
	var once sync.Once
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = func(name string, _ any) {
		if name == "remote-tab:updated" {
			once.Do(func() {
				close(metadataEntered)
				<-releaseMetadata
			})
		}
	}
	route := desktopremote.TabProvisionalResume{TargetPath: targetPath, Active: true}
	resumeDone := make(chan bool, 1)
	go func() {
		resumeDone <- a.registry.CommitAndPublishTabResume(tab.Id, tab, client, tab.Gen, route, serveSessionEntry{Path: targetPath}, "Target")
	}()
	select {
	case <-metadataEntered:
	case <-time.After(time.Second):
		t.Fatal("resume metadata publication did not start")
	}
	adoptDone := make(chan struct{})
	go func() {
		a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, newerPath, true)
		close(adoptDone)
	}()
	select {
	case <-adoptDone:
		t.Fatal("newer adoption overtook the in-flight resume publication")
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseMetadata)
	select {
	case committed := <-resumeDone:
		if !committed {
			t.Fatal("resume commit was unexpectedly rejected")
		}
	case <-time.After(time.Second):
		t.Fatal("resume publication did not finish")
	}
	select {
	case <-adoptDone:
	case <-time.After(time.Second):
		t.Fatal("newer adoption remained blocked after resume publication")
	}
	a.registry.Mu.Lock()
	path := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if path != newerPath {
		t.Fatalf("foreground route = %q, want newer adoption %q", path, newerPath)
	}
}

func TestRemoteAttachResponseCannotOverwriteNewerAdoption(t *testing.T) {
	const responsePath = "/sessions/response.jsonl"
	const newerPath = "/sessions/newer.jsonl"
	tab := &remoteTab{
		Id: "remote-1", Gen: 7, TopicTitle: "Newer",
		Session: remoteTabSessionState{Name: "newer", Path: newerPath},
		Routing: remoteTabSessionRouting{CurrentPath: newerPath, PathRevision: 5, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	committed := a.registry.CommitTabAttachResponse(tab.Id, tab, tab.Gen, 4, serveSessionEntry{
		Name: "response", Path: responsePath, Title: "Stale response",
	}, false)
	if committed {
		t.Fatal("stale attach response overwrote a newer route adoption")
	}
	a.registry.Mu.Lock()
	path, name, title := tab.Routing.CurrentPath, tab.Session.Name, tab.TopicTitle
	a.registry.Mu.Unlock()
	if path != newerPath || name != "newer" || title != "Newer" {
		t.Fatalf("stale attach response changed newer identity: path=%q name=%q title=%q", path, name, title)
	}
}

func TestExternalSessionAdoptionResetsAndSeedsForegroundRuntime(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	tab := &remoteTab{
		Routing: remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{targetPath: true}},
		Session: remoteTabSessionState{Name: "old", Path: oldPath},
		PendingEvents: map[string]json.RawMessage{
			"approval_request:old": json.RawMessage(`{"kind":"approval_request"}`),
		},
		Runtime: desktopremote.TabRuntimeState{
			Running: true, TurnStartedAt: 99, BackgroundJobs: 3,
			PendingPrompt: true, CancelRequested: true, Cancellable: true,
		},
	}
	if !adoptRemoteTabSessionPathLocked(tab, targetPath) {
		t.Fatal("target session was not adopted")
	}
	if len(tab.PendingEvents) != 0 || !tab.Runtime.Running || tab.Runtime.TurnStartedAt != 0 ||
		tab.Runtime.BackgroundJobs != 0 || tab.Runtime.PendingPrompt || tab.Runtime.CancelRequested || !tab.Runtime.Cancellable {
		t.Fatalf("adopted runtime retained old controller state: %+v pending=%d", tab.Runtime, len(tab.PendingEvents))
	}
}

// The revived-open contract moved to async bootstrap (tl2073 A1, replacing
// the retired "snapshot failed" hard-failure contract): OpenRemoteProjectTab
// succeeds immediately, commits the requested identity only after the
// single-surface visibility transaction, and a bootstrap failure leaves the
// serve untouched (no client/pump attached) so retrying the navigation is
// safe (binds_remote.go OpenRemoteProjectTab comment).
func TestRevivedSessionSelectionWaitsForVisibilityCommit(t *testing.T) {
	seedBridgeTestHost(t, "box")
	if err := editUserConfig(func(c *config.Config) error { return c.SetDesktopLayoutStyle("workbench") }); err != nil {
		t.Fatal(err)
	}
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	remote := &remoteTab{
		Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "disconnected",
		TopicTitle: "Old title",
		Session:    remoteTabSessionState{Name: "old", Path: oldPath},
		Routing:    remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{remote.Id: remote})
	cleanupRemoteTabPumps(t, a)
	a.registry.Layout.ActiveID = remote.Id
	a.registry.Layout.Order = []string{remote.Id}
	// Deterministic async bootstrap: reachable host, unreachable serve.
	kernel := &fakeRemoteKernel{
		statuses:  []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureErr: errors.New("serve unreachable"),
	}
	a.remoteRuntime = kernel
	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{
		SessionName: "target", SessionPath: targetPath, SessionTitle: "Target title",
	})
	if err != nil {
		t.Fatalf("revived open = %v, want success under the async bootstrap contract", err)
	}
	if meta.ID != remote.Id {
		t.Fatalf("revived open returned tab %q, want reused %q", meta.ID, remote.Id)
	}
	if kernel.ensureCalls != 1 {
		t.Fatalf("EnsureServer calls = %d, want 1 (bootstrap runs in the background)", kernel.ensureCalls)
	}
	// A failed bootstrap lands the tab in error without ever attaching a serve
	// client. The requested identity stays committed (the visibility
	// transaction succeeded before bootstrap started), so the navigation is
	// safely retryable against the untouched serve session.
	waitForTabState(t, a, remote.Id, "error")
	a.registry.Mu.Lock()
	name, sessionPath := remote.Session.Name, remote.Session.Path
	route, title := remote.Routing.CurrentPath, remote.TopicTitle
	client, errText := remote.Client, remote.Err
	a.registry.Mu.Unlock()
	if name != "target" || sessionPath != targetPath || route != targetPath || title != "Target title" {
		t.Fatalf("failed bootstrap dropped the committed selection: name=%q session=%q route=%q title=%q", name, sessionPath, route, title)
	}
	if client != nil {
		t.Fatal("failed bootstrap attached a serve client; the failed open would not be retry-safe")
	}
	if !strings.Contains(errText, "serve unreachable") {
		t.Fatalf("bootstrap failure surfaced %q, want the serve error", errText)
	}
	// Retrying the same open after the failure must succeed with a fresh shell
	// (the errored one is retired), never resurfacing the old failure.
	meta2, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{
		SessionName: "target", SessionPath: targetPath, SessionTitle: "Target title",
	})
	if err != nil {
		t.Fatalf("retry open after bootstrap failure = %v, want success", err)
	}
	if meta2.ID == remote.Id {
		t.Fatal("retry reused the errored shell; want a fresh shell")
	}
}

// TestSpectatorRouteResistsForegroundCurrentMarker pins the regression where
// the serve foreground's sessionCurrent marker re-routed a spectator tab that
// had explicitly selected a mirrored session: the banner stayed on the watched
// session while routing (and every reclaim/submit) silently moved to the
// foreground, so reclaim looked successful and messages landed in the wrong
// transcript.
func TestSpectatorRouteResistsForegroundCurrentMarker(t *testing.T) {
	const watched = "/sessions/watched.jsonl"
	const foreground = "/sessions/foreground.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 3,
		Session: remoteTabSessionState{Path: watched, TakenOver: true},
		Routing: remoteTabSessionRouting{CurrentPath: watched, Running: map[string]bool{}},
	}
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add
	eventsBefore := len(log.recorded())

	a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, foreground, false)
	a.registry.Mu.Lock()
	path, taken := tab.Routing.CurrentPath, tab.Session.TakenOver
	a.registry.Mu.Unlock()
	if path != watched || !taken {
		t.Fatalf("foreground marker stole the spectator route: path=%q takenOver=%v", path, taken)
	}
	if eventsAfter := len(log.recorded()); eventsAfter != eventsBefore {
		t.Fatalf("blocked adoption emitted %d events, want 0", eventsAfter-eventsBefore)
	}

	// Once the spectator pin lifts (reclaim landed or the probe cleared it),
	// foreground rotation frames adopt again.
	a.registry.Mu.Lock()
	tab.Session.TakenOver = false
	a.registry.Mu.Unlock()
	a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, foreground, false)
	a.registry.Mu.Lock()
	path = tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if path != foreground {
		t.Fatalf("foreground adoption after the spectator pin lifted was blocked: %q", path)
	}
}
