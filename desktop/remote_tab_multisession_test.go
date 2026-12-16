package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRemoteTabAllSessionEventsRouteOnlyCurrentFrames(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "current", Path: "/sessions/current.jsonl", Current: true},
		{Name: "background", Path: "/sessions/background.jsonl", Running: true},
	})
	fs.mu.Lock()
	fs.eventFrames = []string{
		`{"kind":"turn_started","sessionPath":"/sessions/background.jsonl"}`,
		`{"kind":"turn_started","sessionPath":"/sessions/current.jsonl"}`,
		`{"kind":"ready","sessionPath":"/sessions/current.jsonl"}`,
	}
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:    []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView:  RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL},
		ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	log := &eventLog{}
	a := newBareApp()
	a.remoteRuntime = kernel
	a.remoteEventHook = log.add
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "current", SessionPath: "/sessions/current.jsonl", SessionTitle: "Current"})
	events := log.recorded()
	for _, event := range events {
		if strings.HasPrefix(event, "remote-tab:"+meta.ID+":event") && strings.Contains(event, "/sessions/background.jsonl") {
			t.Fatalf("background frame leaked to foreground reducer: %v", events)
		}
	}
	if !slices.ContainsFunc(events, func(event string) bool {
		return strings.HasPrefix(event, "remote-tab:"+meta.ID+":event") && strings.Contains(event, "/sessions/current.jsonl")
	}) {
		t.Fatalf("current-session frame was not forwarded: %v", events)
	}
	a.registry.Mu.Lock()
	backgroundRunning := a.registry.Tabs[meta.ID].Routing.Running["/sessions/background.jsonl"]
	a.registry.Mu.Unlock()
	if !backgroundRunning {
		t.Fatal("background running state was not retained for the project tree")
	}
	sessions, err := a.RemoteProjectSessions("box", "~/app")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(sessions, func(session RemoteSessionView) bool {
		return session.Path == "/sessions/background.jsonl" && session.Running
	}) {
		t.Fatalf("background session is not marked running: %+v", sessions)
	}
	fs.mu.Lock()
	fs.sessions[1].Running = false
	fs.mu.Unlock()
	sessions, err = a.RemoteProjectSessions("box", "~/app")
	if err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(sessions, func(session RemoteSessionView) bool {
		return session.Path == "/sessions/background.jsonl" && session.Running
	}) {
		t.Fatalf("authoritative idle listing did not clear stale running state: %+v", sessions)
	}
}

func TestBackgroundCompletionNoticeRefreshesRemoteRows(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const backgroundPath = "/sessions/background.jsonl"
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {
			Id: "remote-1", Gen: 7,
			Routing: remoteTabSessionRouting{
				CurrentPath: currentPath,
				Running:     map[string]bool{backgroundPath: true},
			},
		},
	})
	a.remoteEventHook = log.add // tl2066 预存红随件：断言面漏接线（同文件健康测试同款缝），补上后计数链可达
	if a.registry.RouteRemoteTabFrame("remote-1", 7, backgroundPath, "notice") {
		t.Fatal("background completion notice was routed to the foreground")
	}
	if got := log.count("remote-tab:updated"); got != 1 {
		t.Fatalf("background completion emitted %d row refreshes, want 1", got)
	}
}

func TestRecoveredBackgroundTerminalFrameRefreshesRemoteRows(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const originalPath = "/sessions/background.jsonl"
	const recoveredPath = "/sessions/background-recovered.jsonl"
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {
			Id: "remote-1", Gen: 7,
			Routing: remoteTabSessionRouting{
				CurrentPath: currentPath,
				Running:     map[string]bool{originalPath: true},
			},
		},
	})
	a.remoteEventHook = log.add // tl2066 预存红随件：断言面漏接线（同文件健康测试同款缝）
	if a.registry.RouteRemoteTabFrame("remote-1", 7, recoveredPath, "turn_done") {
		t.Fatal("recovered background terminal frame was routed to the foreground")
	}
	if got := log.count("remote-tab:updated"); got != 1 {
		t.Fatalf("recovered terminal frame emitted %d row refreshes, want 1", got)
	}
}

func TestFocusOnlyAttachRoutesImmediatePendingPrompt(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "current", Path: currentPath, Current: true}})
	fs.mu.Lock()
	fs.eventFrames = []string{
		`{"kind":"approval_request","sessionPath":"/sessions/current.jsonl","approval":{"id":"approval-1"}}`,
		`{"kind":"ready","sessionPath":"/sessions/current.jsonl"}`,
	}
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:    []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView:  RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL},
		ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	log := &eventLog{}
	a := newBareApp()
	a.remoteRuntime = kernel
	a.remoteEventHook = log.add
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{})
	events := log.recorded()
	if !slices.ContainsFunc(events, func(event string) bool {
		return strings.HasPrefix(event, "remote-tab:"+meta.ID+":event") && strings.Contains(event, `"approval-1"`)
	}) {
		t.Fatalf("focus-only attach dropped the immediate pending prompt: %v", events)
	}
	a.registry.Mu.Lock()
	gotPath := a.registry.Tabs[meta.ID].Routing.CurrentPath
	a.registry.Mu.Unlock()
	if gotPath != currentPath {
		t.Fatalf("focus-only path = %q, want %q", gotPath, currentPath)
	}
}

func TestNamedAttachPublishesResolvedRouteBeforeResume(t *testing.T) {
	const targetPath = "/sessions/target.jsonl"
	feed := make(chan string, 1)
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "target", Path: targetPath}})
	fs.mu.Lock()
	fs.eventFeed = feed
	fs.resumeStarted = make(chan string, 1)
	fs.resumeRelease = make(chan struct{})
	started, release := fs.resumeStarted, fs.resumeRelease
	fs.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	log := &eventLog{}
	a := newBareApp()
	a.remoteRuntime = kernel
	a.remoteEventHook = log.add
	cleanupRemoteTabPumps(t, a)
	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{SessionName: "target"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("named resume request did not start")
	}
	feed <- `{"kind":"approval_request","sessionPath":"/sessions/target.jsonl","approval":{"id":"approval-target"}}`
	deadline := time.Now().Add(time.Second)
	for !slices.ContainsFunc(log.recorded(), func(event string) bool {
		return strings.HasPrefix(event, "remote-tab:"+meta.ID+":event") && strings.Contains(event, "approval-target")
	}) {
		if time.Now().After(deadline) {
			t.Fatalf("named target prompt was dropped while /resume was pending: %v", log.recorded())
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	waitForTabState(t, a, meta.ID, "ready")
}

func TestForegroundRecoveryPathIsReconciledBeforeRoutingFrame(t *testing.T) {
	const oldPath = "/sessions/current.jsonl"
	const recoveryPath = "/sessions/current-recovery.jsonl"
	feed := make(chan string, 1)
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "current", Path: oldPath, Current: true}})
	fs.mu.Lock()
	fs.eventFrames = []string{`{"kind":"ready","sessionPath":"/sessions/current.jsonl"}`}
	fs.eventFeed = feed
	fs.statusPayload = `{"running":false,"sessionName":"current","sessionPath":"/sessions/current.jsonl"}`
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	log := &eventLog{}
	a := newBareApp()
	a.remoteRuntime = kernel
	a.remoteEventHook = log.add
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{})
	fs.mu.Lock()
	fs.statusPayload = `{"running":false,"sessionName":"current-recovery","sessionPath":"/sessions/current-recovery.jsonl"}`
	fs.mu.Unlock()
	feed <- `{"kind":"notice","text":"continued on recovery","sessionPath":"/sessions/current-recovery.jsonl"}`
	deadline := time.Now().Add(2 * time.Second)
	for {
		events := log.recorded()
		if slices.ContainsFunc(events, func(event string) bool {
			return strings.HasPrefix(event, "remote-tab:"+meta.ID+":event") && strings.Contains(event, "continued on recovery")
		}) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("recovery frame was not routed after status reconciliation: %v", events)
		}
		time.Sleep(time.Millisecond)
	}
	a.registry.Mu.Lock()
	got := a.registry.Tabs[meta.ID].Routing.CurrentPath
	a.registry.Mu.Unlock()
	if got != recoveryPath {
		t.Fatalf("foreground route = %q, want recovered path %q", got, recoveryPath)
	}
}

func TestUnknownBackgroundPathReconcilesStatusOnlyOnce(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const backgroundPath = "/sessions/background.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "current", Path: currentPath, Current: true}})
	fs.mu.Lock()
	fs.statusPayload = `{"running":false,"sessionName":"current","sessionPath":"/sessions/current.jsonl"}`
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	log := &eventLog{}
	a := newBareApp()
	a.remoteRuntime = kernel
	a.remoteEventHook = log.add
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{})
	a.registry.Mu.Lock()
	gen := a.registry.Tabs[meta.ID].Gen
	a.registry.Mu.Unlock()
	countStatusRequests := func() int {
		count := 0
		for _, call := range fs.recorded() {
			if strings.HasPrefix(call, "GET /status") {
				count++
			}
		}
		return count
	}
	before := countStatusRequests()
	beforeRefreshes := log.count("remote-tab:updated")
	if a.registry.RouteRemoteTabFrameReconciled(meta.ID, gen, backgroundPath, "notice") {
		t.Fatal("unknown background frame was routed to the foreground")
	}
	if a.registry.RouteRemoteTabFrameReconciled(meta.ID, gen, backgroundPath, "turn_done") {
		t.Fatal("known background frame was routed to the foreground")
	}
	after := countStatusRequests()
	if after-before != 1 {
		t.Fatalf("unknown background path triggered %d status requests, want 1", after-before)
	}
	if got := log.count("remote-tab:updated") - beforeRefreshes; got != 2 {
		t.Fatalf("unknown background notice and terminal frame emitted %d row refreshes, want 2", got)
	}
}

func TestKnownBackgroundPathAdoptsFrameForegroundMarker(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const resumedPath = "/sessions/background.jsonl"
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {
			Id: "remote-1", Gen: 7,
			Session: remoteTabSessionState{Path: currentPath},
			Routing: remoteTabSessionRouting{
				CurrentPath: currentPath,
				Running:     map[string]bool{resumedPath: true},
			},
		},
	})
	a.remoteEventHook = log.add // tl2066 预存红随件：断言面漏接线（同文件健康测试同款缝）
	a.registry.AdoptRemoteTabFrameCurrent("remote-1", 7, resumedPath, false)
	if !a.registry.RouteRemoteTabFrameReconciled("remote-1", 7, resumedPath, "text") {
		t.Fatal("publication-time foreground marker did not reclassify a cached background path")
	}
	a.registry.Mu.Lock()
	path := a.registry.Tabs["remote-1"].Routing.CurrentPath
	revision := a.registry.Tabs["remote-1"].Routing.Revision
	a.registry.Mu.Unlock()
	if path != resumedPath || revision != 1 {
		t.Fatalf("adopted route = %q revision %d, want %q revision 1", path, revision, resumedPath)
	}
	if got := log.count("remote-tab:updated"); got != 1 {
		t.Fatalf("foreground adoption emitted %d row refreshes, want 1", got)
	}
}

func TestForegroundMarkerPublishesRehydrateBeforeForwardedFrame(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const resumedPath = "/sessions/resumed.jsonl"
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {
			Id: "remote-1", Gen: 7, State: "ready",
			Session: remoteTabSessionState{Path: currentPath},
			Routing: remoteTabSessionRouting{CurrentPath: currentPath, Running: map[string]bool{}},
		},
	})
	a.remoteEventHook = log.add // tl2066 预存红随件：断言面漏接线（同文件健康测试同款缝）
	if !a.registry.RouteRemoteTabWireFrame("remote-1", 7, resumedPath, "text", true, false) {
		t.Fatal("new foreground frame was not routed")
	}
	a.emitRemoteEvent("remote-tab:remote-1:event", map[string]any{"kind": "text", "sessionPath": resumedPath})
	events := log.recorded()
	stateIndex, frameIndex := -1, -1
	for i, got := range events {
		if strings.HasPrefix(got, "remote-tab:remote-1:state ") {
			stateIndex = i
		}
		if strings.HasPrefix(got, "remote-tab:remote-1:event ") {
			frameIndex = i
		}
	}
	if stateIndex < 0 || frameIndex < 0 || stateIndex >= frameIndex {
		t.Fatalf("session rehydrate was not published before the frame: %v", events)
	}
}

func TestKnownBackgroundPromptReconcilesLegacyServeStatus(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const resumedPath = "/sessions/background.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "current", Path: currentPath, Current: true}})
	fs.mu.Lock()
	fs.statusPayload = `{"running":true,"sessionName":"background","sessionPath":"/sessions/background.jsonl"}`
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionPath: currentPath})
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	tab.Routing.Running[resumedPath] = true
	gen := tab.Gen
	a.registry.Mu.Unlock()
	if !a.registry.RouteRemoteTabFrameReconciled(meta.ID, gen, resumedPath, "approval_request") {
		t.Fatal("legacy foreground prompt from a cached background path was discarded")
	}
	a.registry.Mu.Lock()
	got := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if got != resumedPath {
		t.Fatalf("legacy status reconciliation route = %q, want %q", got, resumedPath)
	}
}

func TestProvisionalResumeRouteFencesStaleSessionListing(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const targetPath = "/sessions/target.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "current", Path: currentPath, Current: true},
		{Name: "target", Path: targetPath},
	})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionPath: currentPath})

	fs.mu.Lock()
	fs.sessionsStarted = make(chan struct{}, 1)
	fs.sessionsRelease = make(chan struct{})
	sessionsStarted, sessionsRelease := fs.sessionsStarted, fs.sessionsRelease
	fs.resumeStarted = make(chan string, 1)
	fs.resumeRelease = make(chan struct{})
	resumeStarted, resumeRelease := fs.resumeStarted, fs.resumeRelease
	fs.mu.Unlock()
	t.Cleanup(func() {
		for _, ch := range []chan struct{}{sessionsRelease, resumeRelease} {
			select {
			case <-ch:
			default:
				close(ch)
			}
		}
	})

	listingDone := make(chan error, 1)
	go func() {
		_, err := a.RemoteProjectSessions("box", "~/app")
		listingDone <- err
	}()
	select {
	case <-sessionsStarted:
	case <-time.After(time.Second):
		t.Fatal("session listing did not start")
	}
	resumeDone := make(chan struct{})
	go func() {
		a.registry.ResumeTabSessionPathForOpenSelection(meta.ID, "target", targetPath, "Target", 0, nil)
		close(resumeDone)
	}()
	select {
	case <-resumeStarted:
	case <-time.After(time.Second):
		t.Fatal("resume request did not start")
	}
	close(sessionsRelease)
	if err := <-listingDone; err != nil {
		t.Fatal(err)
	}
	a.registry.Mu.Lock()
	got := a.registry.Tabs[meta.ID].Routing.CurrentPath
	a.registry.Mu.Unlock()
	if got != targetPath {
		t.Fatalf("stale /sessions response replaced provisional route with %q, want %q", got, targetPath)
	}
	close(resumeRelease)
	select {
	case <-resumeDone:
	case <-time.After(time.Second):
		t.Fatal("resume did not finish after release")
	}
}

func TestRemoteNewSessionFencesStaleSessionListing(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const rotatedPath = "/sessions/rotated.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "current", Path: currentPath, Current: true}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionPath: currentPath})

	fs.mu.Lock()
	fs.sessionsStarted = make(chan struct{}, 1)
	fs.sessionsRelease = make(chan struct{})
	fs.newSessionPath = rotatedPath
	started, release := fs.sessionsStarted, fs.sessionsRelease
	fs.mu.Unlock()
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	listingDone := make(chan error, 1)
	go func() {
		_, err := a.RemoteProjectSessions("box", "~/app")
		listingDone <- err
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("session listing did not start")
	}
	if err := a.resetRemoteTabSession(meta.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-listingDone; err != nil {
		t.Fatal(err)
	}
	a.registry.Mu.Lock()
	path := a.registry.Tabs[meta.ID].Routing.CurrentPath
	a.registry.Mu.Unlock()
	if path != rotatedPath {
		t.Fatalf("stale /sessions response replaced rotated route with %q, want %q", path, rotatedPath)
	}
}

func TestFailedProvisionalResumeRestoresRouteWithNewRevision(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const targetPath = "/sessions/target.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "current", Path: currentPath, Current: true}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionPath: currentPath})
	a.registry.Mu.Lock()
	before := a.registry.Tabs[meta.ID].Routing.Revision
	a.registry.Mu.Unlock()
	fs.mu.Lock()
	fs.failEnter = "resume rejected"
	fs.mu.Unlock()
	a.registry.ResumeTabSessionPathForOpenSelection(meta.ID, "target", targetPath, "Target", 0, nil)
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	path, revision := tab.Routing.CurrentPath, tab.Routing.Revision
	a.registry.Mu.Unlock()
	if path != currentPath || revision != before+2 {
		t.Fatalf("failed resume route = %q revision %d, want %q revision %d", path, revision, currentPath, before+2)
	}
}

func TestRemoteProjectSessionsAdoptsAuthoritativeCurrentRoute(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "a", Path: "/a.jsonl"}, {Name: "b", Path: "/b.jsonl", Current: true}})
	seedBridgeTestHost(t, "box")
	client, _ := remoteSessionTestClient(t, fs)
	log := &eventLog{}
	tab := &remoteTab{
		Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "ready",
		Client: client, Base: fs.server.URL, Gen: 7,
		Session:       remoteTabSessionState{Name: "a", Path: "/a.jsonl"},
		Routing:       remoteTabSessionRouting{CurrentPath: "/a.jsonl", Running: map[string]bool{}},
		PendingEvents: map[string]json.RawMessage{"approval_request:1": json.RawMessage(`{"kind":"approval_request"}`)},
		Runtime:       desktopremote.TabRuntimeState{PendingPrompt: true},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add
	readyPrefix := "remote-tab:" + tab.Id + ":state"
	sessions, err := a.RemoteProjectSessions("box", "~/app")
	if err != nil {
		t.Fatal(err)
	}
	current := slices.DeleteFunc(append([]RemoteSessionView(nil), sessions...), func(session RemoteSessionView) bool { return !session.Current })
	if len(current) != 1 || current[0].Path != "/b.jsonl" {
		t.Fatalf("current rows = %+v, want only authoritative session b", current)
	}
	a.registry.Mu.Lock()
	name, path, route := tab.Session.Name, tab.Session.Path, tab.Routing.CurrentPath
	pendingEvents, pendingPrompt := len(tab.PendingEvents), tab.Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if name != "b" || path != "/b.jsonl" || route != "/b.jsonl" {
		t.Fatalf("adopted identity = %q/%q/%q, want b//b.jsonl//b.jsonl", name, path, route)
	}
	if pendingEvents != 0 || pendingPrompt {
		t.Fatalf("listing adoption retained stale prompts: events=%d pending=%v", pendingEvents, pendingPrompt)
	}
	if got := log.count(readyPrefix); got != 1 {
		t.Fatalf("listing adoption emitted %d ready barriers, want 1", got)
	}
}

func TestExternalSessionResetPreservesBlankIdentity(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const freshPath = "/sessions/fresh.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "old", Path: oldPath}})
	seedBridgeTestHost(t, "box")
	client, _ := remoteSessionTestClient(t, fs)
	log := &eventLog{}
	tab := &remoteTab{
		Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "ready",
		Client: client, Base: fs.server.URL, Gen: 7,
		TopicTitle: "Old title",
		Session:    remoteTabSessionState{Name: "old", Path: oldPath},
		Routing:    remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
		PendingEvents: map[string]json.RawMessage{
			"approval_request:old": json.RawMessage(`{"kind":"approval_request"}`),
		},
		Runtime: desktopremote.TabRuntimeState{Running: true, PendingPrompt: true, Cancellable: true},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add // tl2066 预存红随件：断言面漏接线（同文件健康测试同款缝）
	if !a.registry.RouteRemoteTabWireFrame(tab.Id, tab.Gen, freshPath, "session_changed", true, true) {
		t.Fatal("fresh external session barrier was not routed")
	}
	a.registry.Mu.Lock()
	name, path, route, title := tab.Session.Name, tab.Session.Path, tab.Routing.CurrentPath, tab.TopicTitle
	reset, newSession := tab.Session.Reset, tab.Session.NewSession
	pending := len(tab.PendingEvents)
	running, pendingPrompt := tab.Runtime.Running, tab.Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if name != "" || path != freshPath || route != freshPath || title != a.localizedDefaultTopicTitle() || !reset || !newSession {
		t.Fatalf("external reset identity = %q/%q/%q/%q reset=%v new=%v", name, path, route, title, reset, newSession)
	}
	if pending != 0 || running || pendingPrompt {
		t.Fatalf("external reset retained old runtime: pending=%d running=%v prompt=%v", pending, running, pendingPrompt)
	}
	if got := log.count("remote-tab:" + tab.Id + ":state"); got != 1 {
		t.Fatalf("external reset emitted %d ready barriers, want 1", got)
	}
	sessions, err := a.RemoteProjectSessions("box", "~/app")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 2 || !slices.ContainsFunc(sessions, func(session RemoteSessionView) bool {
		return session.Name == "" && session.Path == freshPath && session.Current
	}) {
		t.Fatalf("external blank session missing from listing: %+v", sessions)
	}
}

func remoteSessionTestClient(t *testing.T, fs *fakeServe) (*http.Client, context.Context) {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	t.Cleanup(cancel)
	if err := serveHandshake(ctx, client, fs.server.URL, "s3cret"); err != nil {
		t.Fatal(err)
	}
	return client, ctx
}

func TestEnterRemoteSessionPathSkipsSessionCatalog(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	client, ctx := remoteSessionTestClient(t, fs)
	target, err := desktopremote.EnterRemoteSessionTarget(ctx, client, fs.server.URL, RemoteTabOpenOptions{SessionName: "known", SessionPath: "/remote/sessions/known.jsonl", SessionTitle: "Known"})
	if err != nil {
		t.Fatal(err)
	}
	if target.Path != "/remote/sessions/known.jsonl" || target.Title != "Known" {
		t.Fatalf("target = %+v", target)
	}
	for _, call := range fs.recorded() {
		if strings.HasPrefix(call, "GET /sessions") {
			t.Fatalf("explicit path unnecessarily fetched the session catalog: %v", fs.recorded())
		}
	}
}

func TestEnterRemoteSessionPathReturnsSpectatorMountSynchronously(t *testing.T) {
	const path = "/remote/sessions/taken-over.jsonl"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/resume" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Reasonix-Session-Path", path)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	target, err := desktopremote.EnterRemoteSessionTarget(context.Background(), srv.Client(), srv.URL, RemoteTabOpenOptions{SessionPath: path})
	if err != nil {
		t.Fatal(err)
	}
	if !target.TakenOver {
		t.Fatalf("resume target = %+v, want synchronous spectator marker", target)
	}
	tab := &remoteTab{
		Id: "remote-1", Gen: 3,
		Routing: remoteTabSessionRouting{CurrentPath: path, Running: map[string]bool{}},
	}
	app := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	if !app.registry.CommitTabAttachResponse(tab.Id, tab, tab.Gen, tab.Routing.PathRevision, target, false) {
		t.Fatal("spectator attach response was not committed")
	}
	if !tab.Session.TakenOver {
		t.Fatal("spectator marker was not committed before ready publication")
	}
}

func TestRemoteTabResumeCommitsSpectatorBeforeReady(t *testing.T) {
	const path = "/remote/sessions/taken-over.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", Gen: 4, State: "ready", Client: client,
		Routing: remoteTabSessionRouting{CurrentPath: path, Running: map[string]bool{}},
	}
	app := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	route := desktopremote.TabProvisionalResume{TargetPath: path, PathRevision: tab.Routing.PathRevision}
	meta, committed := app.registry.CommitTabResume(tab.Id, tab, client, tab.Gen, route, serveSessionEntry{Path: path, TakenOver: true}, "Taken over")
	if !committed || !tab.Session.TakenOver || !meta.TakenOver || !meta.ReadOnly {
		t.Fatalf("resume spectator commit = committed=%v tab=%v meta=%+v", committed, tab.Session.TakenOver, meta)
	}
}

func TestEnterRemoteSessionUnknownName(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "s1", Path: "/x.jsonl"}})
	client, ctx := remoteSessionTestClient(t, fs)
	err := enterRemoteSession(ctx, client, fs.server.URL, RemoteTabOpenOptions{SessionName: "missing"})
	if err == nil || !strings.Contains(err.Error(), `"missing" not found`) {
		t.Fatalf("err = %v, want unknown session error", err)
	}
}
