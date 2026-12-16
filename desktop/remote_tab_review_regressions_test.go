package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

func TestSetActiveTabRepublishesTerminalRemoteState(t *testing.T) {
	log := &eventLog{}
	tab := &remoteTab{
		Id: "remote-terminal", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"},
		State: "serve_down", Err: "bootstrap failed",
		Routing: remoteTabSessionRouting{Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add
	if err := a.SetActiveTab(tab.Id); err != nil {
		t.Fatal(err)
	}
	events := strings.Join(log.recorded(), "\n")
	if !strings.Contains(events, `remote-tab:remote-terminal:state {"state":"serve_down","error":"bootstrap failed"}`) {
		t.Fatalf("terminal activation events = %s", events)
	}
}

func TestRemoteTabServeDownSavedSessionClearsPendingBeforeDelayedMarker(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const savedPath = "/sessions/saved.jsonl"
	feed := make(chan string, 1)
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "old", Path: oldPath, Title: "Old", Current: true},
		{Name: "saved", Path: savedPath, Title: "Saved"},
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
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "old", SessionPath: oldPath})

	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Gen++
	tab.Cancel, tab.Client, tab.Base, tab.Token = nil, nil, "", ""
	tab.State = "serve_down"
	tab.PendingEvents = map[string]json.RawMessage{
		"approval_request:old": json.RawMessage(`{"kind":"approval_request","approval":{"id":"old"}}`),
	}
	tab.Runtime = desktopremote.TabRuntimeState{PendingPrompt: true, Cancellable: true}
	a.registry.Mu.Unlock()
	fs.mu.Lock()
	fs.eventFeed = feed
	fs.mu.Unlock()

	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{SessionName: "saved", SessionPath: savedPath, SessionTitle: "Saved"}); err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "ready")
	a.registry.Mu.Lock()
	path, pending, prompt := tab.Routing.CurrentPath, len(tab.PendingEvents), tab.Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if path != savedPath || pending != 0 || prompt {
		t.Fatalf("saved attach route/pending/prompt = %q/%d/%v, want %q/0/false", path, pending, prompt, savedPath)
	}

	eventPrefix := "remote-tab:" + meta.ID + ":event"
	before := log.count(eventPrefix)
	feed <- `{"kind":"session_changed","sessionPath":"/sessions/saved.jsonl","sessionCurrent":true}`
	waitForRemoteEventCount(t, log, eventPrefix, before+1)
	a.registry.Mu.Lock()
	pending, prompt = len(tab.PendingEvents), tab.Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if pending != 0 || prompt {
		t.Fatalf("delayed saved-session marker restored stale prompt: pending=%d prompt=%v", pending, prompt)
	}
}

func TestExternalResumeRefreshesAdoptedSessionTitle(t *testing.T) {
	const firstPath = "/sessions/first.jsonl"
	const nextPath = "/sessions/next.jsonl"
	feed := make(chan string, 1)
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "first", Path: firstPath, Title: "First title", Current: true}})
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
	fs.mu.Lock()
	fs.eventFeed = feed
	fs.mu.Unlock()
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "first", SessionPath: firstPath})
	fs.mu.Lock()
	fs.sessions = []serveSessionEntry{{Name: "next", Path: nextPath, Title: "Next title", Current: true}}
	fs.mu.Unlock()

	eventPrefix := "remote-tab:" + meta.ID + ":event"
	before := log.count(eventPrefix)
	feed <- `{"kind":"session_changed","sessionPath":"/sessions/next.jsonl","sessionCurrent":true}`
	waitForRemoteEventCount(t, log, eventPrefix, before+1)
	deadline := time.Now().Add(2 * time.Second)
	for {
		a.registry.Mu.Lock()
		title, path := a.registry.Tabs[meta.ID].TopicTitle, a.registry.Tabs[meta.ID].Routing.CurrentPath
		a.registry.Mu.Unlock()
		if title == "Next title" && path == nextPath {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("externally adopted title/path = %q/%q, want Next title/%q", title, path, nextPath)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRemoteAttachRetiringSessionConflictKeepsCurrentReady(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "current", Path: currentPath, Title: "Current title", Current: true},
		{Name: "retiring", Path: "/sessions/retiring.jsonl", Title: "Retiring title"},
	})
	fs.mu.Lock()
	fs.failEnter = "session is finishing background teardown; retry shortly"
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "retiring", SessionPath: "/sessions/retiring.jsonl"})
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	state, path, title := tab.State, tab.Routing.CurrentPath, tab.TopicTitle
	a.registry.Mu.Unlock()
	if state != "ready" || path != currentPath || title != "Current title" {
		t.Fatalf("soft attach state/path/title = %q/%q/%q, want ready/%q/Current title", state, path, title, currentPath)
	}
}

func TestRemoteResumeTransportFailureReconcilesCommittedTarget(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	seedBridgeTestHost(t, "box")
	postCalls := 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.Method == http.MethodPost && req.URL.Path == "/resume":
			postCalls++
			// Model a response lost after Serve has already committed targetPath.
			return nil, io.ErrUnexpectedEOF
		case req.Method == http.MethodGet && req.URL.Path == "/sessions":
			body := `[{"name":"target","path":"/sessions/target.jsonl","title":"Target","current":true}]`
			return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
		default:
			return nil, errors.New("unexpected request")
		}
	})}
	tab := &remoteTab{
		Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "ready",
		Client: client, Base: "http://127.0.0.1:43210", Gen: 7,
		TopicTitle: "Old",
		Session:    remoteTabSessionState{Name: "old", Path: oldPath},
		Routing:    remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.registry.ResumeTabSessionPathForOpenSelection(tab.Id, "target", targetPath, "Target", 0, nil)
	a.registry.Mu.Lock()
	state, path, sessionPath, title := tab.State, tab.Routing.CurrentPath, tab.Session.Path, tab.TopicTitle
	rehydrating := tab.Routing.RehydratingPath
	a.registry.Mu.Unlock()
	if postCalls != 1 || state != "ready" || path != targetPath || sessionPath != targetPath || title != "Target" || rehydrating != "" {
		t.Fatalf("reconciled resume calls/state/route/session/title/rehydrating = %d/%q/%q/%q/%q/%q", postCalls, state, path, sessionPath, title, rehydrating)
	}
}

func TestRemoteResumeReplayStopsAfterLaterSessionAdoption(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	const laterPath = "/sessions/later.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Name: "target", Path: targetPath},
		Routing: remoteTabSessionRouting{
			CurrentPath: targetPath, RehydratingPath: targetPath, Running: map[string]bool{},
			RehydratingFrames: []json.RawMessage{
				json.RawMessage(`{"kind":"text","text":"target-first","sessionPath":"/sessions/target.jsonl"}`),
				json.RawMessage(`{"kind":"text","text":"target-second","sessionPath":"/sessions/target.jsonl"}`),
			},
		},
	}
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = log.add
	firstFrameEntered := make(chan struct{})
	releaseFirstFrame := make(chan struct{})
	var firstFrameOnce sync.Once
	a.remoteEventHook = func(name string, payload any) {
		log.add(name, payload)
		if name == "remote-tab:"+tab.Id+":event" {
			data, _ := json.Marshal(payload)
			if strings.Contains(string(data), "target-first") {
				firstFrameOnce.Do(func() { close(firstFrameEntered) })
				<-releaseFirstFrame
			}
		}
	}
	route := desktopremote.TabProvisionalResume{TargetPath: targetPath, PreviousPath: oldPath, Active: true}
	resumeDone := make(chan struct{})
	go func() {
		a.registry.PublishTabResumeReady(tab.Id, tab, client, tab.Gen, route)
		close(resumeDone)
	}()
	select {
	case <-firstFrameEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("first replay frame did not reach publication")
	}
	adoptDone := make(chan struct{})
	go func() {
		a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, laterPath, true)
		close(adoptDone)
	}()
	select {
	case <-adoptDone:
		t.Fatal("later route adoption overtook an in-flight frame publication")
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseFirstFrame)
	select {
	case <-adoptDone:
	case <-time.After(2 * time.Second):
		t.Fatal("later route adoption did not complete after publication")
	}
	select {
	case <-resumeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("resume replay did not stop after later adoption")
	}
	events := strings.Join(log.recorded(), "\n")
	secondFrame := strings.Index(events, "target-second")
	laterReady := strings.LastIndex(events, "remote-tab:"+tab.Id+":state")
	if !strings.Contains(events, "target-first") || secondFrame < 0 || laterReady < secondFrame {
		t.Fatalf("later adoption overtook the ordered replay: %s", events)
	}
	a.registry.Mu.Lock()
	path, rehydrating := tab.Routing.CurrentPath, tab.Routing.RehydratingPath
	a.registry.Mu.Unlock()
	if path != laterPath || rehydrating != "" {
		t.Fatalf("later route/rehydration = %q/%q, want %q/empty", path, rehydrating, laterPath)
	}
}

func TestRemoteResumeReplaysPromptArrivingDuringDrain(t *testing.T) {
	const targetPath = "/sessions/target.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Routing: remoteTabSessionRouting{
			CurrentPath: targetPath, RehydratingPath: targetPath, Running: map[string]bool{},
			RehydratingFrames: []json.RawMessage{
				json.RawMessage(`{"kind":"text","text":"drain-start","sessionPath":"/sessions/target.jsonl"}`),
			},
		},
	}
	firstPublished := make(chan struct{})
	release := make(chan struct{})
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.remoteEventHook = func(name string, payload any) {
		log.add(name, payload)
		data, _ := json.Marshal(payload)
		if name == "remote-tab:"+tab.Id+":event" && strings.Contains(string(data), "drain-start") {
			close(firstPublished)
			<-release
		}
	}
	done := make(chan struct{})
	go func() {
		a.registry.PublishTabResumeReady(tab.Id, tab, client, tab.Gen, desktopremote.TabProvisionalResume{TargetPath: targetPath, Active: true})
		close(done)
	}()
	select {
	case <-firstPublished:
	case <-time.After(time.Second):
		t.Fatal("resume drain did not publish its first frame")
	}
	// The aggregate snapshot has already copied an empty prompt set. A prompt
	// arriving now must therefore reach the frontend through the fenced drain.
	a.registry.Mu.Lock()
	snapshotPending := len(tab.PendingEvents)
	a.registry.Mu.Unlock()
	if snapshotPending != 0 {
		t.Fatalf("snapshot pending events = %d, want 0", snapshotPending)
	}
	approval := json.RawMessage(`{"kind":"approval_request","approval":{"id":"during-drain"},"sessionPath":"/sessions/target.jsonl","sessionCurrent":true}`)
	if !a.registry.BufferTabResumeFrame(tab.Id, tab.Gen, targetPath, "approval_request", approval) {
		t.Fatal("prompt arriving during drain was not buffered")
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("resume drain did not finish")
	}
	events := strings.Join(log.recorded(), "\n")
	if !strings.Contains(events, `"id":"during-drain"`) {
		t.Fatalf("prompt arriving after snapshot was not replayed: %s", events)
	}
	a.registry.Mu.Lock()
	pending, rehydrating := len(tab.PendingEvents), tab.Routing.RehydratingPath
	a.registry.Mu.Unlock()
	if pending != 1 || rehydrating != "" {
		t.Fatalf("post-drain pending/rehydrating = %d/%q, want 1/empty", pending, rehydrating)
	}
}

func TestRemoteRotationResponseCannotOverwriteLaterRouteAdoption(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const responsePath = "/sessions/response.jsonl"
	const laterPath = "/sessions/later.jsonl"
	requestEntered := make(chan struct{})
	releaseResponse := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/new" {
			http.NotFound(w, r)
			return
		}
		close(requestEntered)
		<-releaseResponse
		w.Header().Set("X-Reasonix-Session-Path", responsePath)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: server.Client(), Base: server.URL, Gen: 7,
		Session: remoteTabSessionState{Name: "old", Path: oldPath},
		Routing: remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	done := make(chan error, 1)
	go func() { done <- a.registry.RotateTabSession(tab.Id, "/new") }()
	select {
	case <-requestEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("rotation request did not reach Serve")
	}
	a.registry.AdoptRemoteTabFrameCurrent(tab.Id, tab.Gen, laterPath, true)
	close(releaseResponse)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("rotation did not finish")
	}
	a.registry.Mu.Lock()
	path, sessionPath := tab.Routing.CurrentPath, tab.Session.Path
	a.registry.Mu.Unlock()
	if path != laterPath || sessionPath == responsePath {
		t.Fatalf("stale rotation response replaced later route: routing/session = %q/%q, want later route %q", path, sessionPath, laterPath)
	}
}

func TestRemoteStatusAdoptionWaitsForFramePublication(t *testing.T) {
	const currentPath = "/sessions/current.jsonl"
	const laterPath = "/sessions/later.jsonl"
	client := &http.Client{}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Gen: 7,
		Session: remoteTabSessionState{Path: currentPath},
		Routing: remoteTabSessionRouting{CurrentPath: currentPath, Running: map[string]bool{}},
		Runtime: desktopremote.TabRuntimeState{Revision: 11},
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
		frame := json.RawMessage(`{"kind":"text","text":"current-frame","sessionPath":"/sessions/current.jsonl"}`)
		frameDone <- a.registry.PublishRemoteTabFrame(tab.Id, tab.Gen, currentPath, "text", frame)
	}()
	select {
	case <-frameEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("current frame did not reach publication")
	}
	statusDone := make(chan bool, 1)
	go func() {
		statusDone <- a.recordRemoteTabSessionStatus(tab.Id, client, tab.Gen, 11, json.RawMessage(`{"sessionPath":"/sessions/later.jsonl"}`))
	}()
	select {
	case <-statusDone:
		t.Fatal("status route adoption overtook an in-flight frame publication")
	case <-time.After(100 * time.Millisecond):
	}
	close(releaseFrame)
	if !<-frameDone || !<-statusDone {
		t.Fatal("ordered frame publication or status adoption was rejected")
	}
	events := strings.Join(log.recorded(), "\n")
	frameIndex := strings.Index(events, "current-frame")
	readyIndex := strings.LastIndex(events, "remote-tab:"+tab.Id+":state")
	if frameIndex < 0 || readyIndex < frameIndex {
		t.Fatalf("status ready barrier overtook the current frame: %s", events)
	}
	a.registry.Mu.Lock()
	adoptedPath := tab.Routing.CurrentPath
	a.registry.Mu.Unlock()
	if adoptedPath != laterPath {
		t.Fatalf("status route = %q, want %q", adoptedPath, laterPath)
	}
}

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
