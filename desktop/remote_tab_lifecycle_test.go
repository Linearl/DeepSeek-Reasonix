package main

import (
	"encoding/json"
	"net/http"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRemoteTabSnapshotReplaysAndClearsPendingPrompt(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	a.registry.Mu.Lock()
	gen := a.registry.Tabs[meta.ID].Gen
	a.registry.Mu.Unlock()
	a.registry.CacheRemotePendingEvent(meta.ID, gen, "approval_request", json.RawMessage(`{"kind":"approval_request","approval":{"id":"approval-1","tool":"bash"}}`))
	snap, err := a.RemoteTabSnapshot(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingEvents) != 1 || !strings.Contains(string(snap.PendingEvents[0]), "approval-1") {
		t.Fatalf("pending replay = %s", snap.PendingEvents)
	}
	if err := a.ApproveRemoteTab(meta.ID, "approval-1", "deny"); err != nil {
		t.Fatal(err)
	}
	snap, err = a.RemoteTabSnapshot(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingEvents) != 0 {
		t.Fatalf("resolved prompt was still replayed: %s", snap.PendingEvents)
	}

	form := json.RawMessage(`{"kind":"extension_surface","extension":{"pluginId":"remote-plugin","surfaceId":"setup","kind":"form","form":{"title":"Remote setup","fields":[{"key":"region","label":"Region","kind":"input"}]}}}`)
	if !a.registry.CacheRemotePendingExtensionForm(meta.ID, gen, form) {
		t.Fatal("actionable extension form was not retained")
	}
	snap, err = a.RemoteTabSnapshot(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingEvents) != 1 || !strings.Contains(string(snap.PendingEvents[0]), "remote-plugin") {
		t.Fatalf("pending extension form replay = %s", snap.PendingEvents)
	}
	fs.mu.Lock()
	fs.failNext = "form rejected"
	fs.mu.Unlock()
	if err := a.SubmitRemoteTabExtensionForm(meta.ID, "remote-plugin", "setup", map[string]any{"region": "us-west"}); err == nil {
		t.Fatal("failed extension form submission succeeded")
	}
	snap, err = a.RemoteTabSnapshot(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingEvents) != 1 {
		t.Fatalf("failed extension form submission cleared replay: %s", snap.PendingEvents)
	}
	if err := a.SubmitRemoteTabExtensionForm(meta.ID, "remote-plugin", "setup", map[string]any{"region": "us-west"}); err != nil {
		t.Fatal(err)
	}
	snap, err = a.RemoteTabSnapshot(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingEvents) != 0 {
		t.Fatalf("submitted extension form was still replayed: %s", snap.PendingEvents)
	}
}

func TestRemoteTabSnapshotRehydratesAndDropsPriorSessionPromptOnStatusAdoption(t *testing.T) {
	const firstPath = "/sessions/first.jsonl"
	const nextPath = "/sessions/next.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "first", Path: firstPath, Current: true}})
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
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "first", SessionPath: firstPath})
	a.registry.Mu.Lock()
	gen := a.registry.Tabs[meta.ID].Gen
	a.registry.Mu.Unlock()
	a.registry.CacheRemotePendingEvent(meta.ID, gen, "approval_request", json.RawMessage(`{"kind":"approval_request","approval":{"id":"old-approval"}}`))
	readyBefore := log.count("remote-tab:" + meta.ID + ":state ")
	fs.mu.Lock()
	fs.statusPayload = `{"sessionName":"next","sessionPath":"` + nextPath + `","pendingPrompt":false}`
	fs.mu.Unlock()
	snap, err := a.RemoteTabSnapshot(meta.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.PendingEvents) != 0 {
		t.Fatalf("new session snapshot replayed prior prompt: %s", snap.PendingEvents)
	}
	a.registry.Mu.Lock()
	path := a.registry.Tabs[meta.ID].Routing.CurrentPath
	a.registry.Mu.Unlock()
	if path != nextPath || log.count("remote-tab:"+meta.ID+":state ") != readyBefore+1 {
		t.Fatalf("status adoption path/ready barrier = %q/%v", path, log.recorded())
	}
}

func TestRemoteTabDoesNotPublishReadyWithoutEventStream(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	fs.mu.Lock()
	fs.eventsStatus = http.StatusServiceUnavailable
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "error")
	time.Sleep(50 * time.Millisecond)
	a.registry.Mu.Lock()
	state := a.registry.Tabs[meta.ID].State
	a.registry.Mu.Unlock()
	if state == "ready" {
		t.Fatal("tab published ready after /events failed")
	}
}

func TestRemoteTabDoesNotPublishReadyWhenEventStreamClosesDuringAttach(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	fs.mu.Lock()
	fs.eventsCloseEarly = true
	fs.enterDelay = 100 * time.Millisecond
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
	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "serve_down")
	for _, event := range log.recorded() {
		if strings.HasPrefix(event, "remote-tab:"+meta.ID+":state ") && strings.Contains(event, `"state":"ready"`) {
			t.Fatalf("closed event stream published ready: %v", log.recorded())
		}
	}
}

func TestRemoteTabReviveAppliesRequestedNamedSession(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved"}})
	feed := make(chan string, 1)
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
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Gen++
	tab.Cancel, tab.Client, tab.Base, tab.Token = nil, nil, "", ""
	tab.State = "disconnected"
	tab.Session = remoteTabSessionState{NewSession: true}
	a.registry.Mu.Unlock()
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
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{SessionName: "saved"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("revived resume request did not start")
	}
	feed <- `{"kind":"notice","text":"revived output","sessionPath":"/saved.jsonl"}`
	deadline := time.Now().Add(time.Second)
	for log.count("remote-tab:"+meta.ID+":event") < 3 {
		if time.Now().After(deadline) {
			t.Fatalf("revived target frame was dropped while /resume was pending: %v", log.recorded())
		}
		time.Sleep(time.Millisecond)
	}
	close(release)
	waitForTabState(t, a, meta.ID, "ready")
	_, resumed, _ := fs.snapshot()
	if resumed != "/saved.jsonl" {
		t.Fatalf("revived shell resumed %q, want the selected session", resumed)
	}
}

func TestRemoteTabServeDownCanRetry(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "error", Error: "temporary"}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "serve_down")
	kernel.ensureView = RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true}); err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "ready")
}

func TestRemoteTabServeDownNewSessionClearsPendingBeforeDelayedMarker(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const freshPath = "/sessions/fresh.jsonl"
	feed := make(chan string, 1)
	fs := newFakeServe(t, "s3cret", nil)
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
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})

	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Gen++
	tab.Cancel, tab.Client, tab.Base, tab.Token = nil, nil, "", ""
	tab.State = "serve_down"
	tab.Session = remoteTabSessionState{Name: "old", Path: oldPath}
	tab.Routing.CurrentPath = oldPath
	tab.PendingEvents = map[string]json.RawMessage{
		"approval_request:old": json.RawMessage(`{"kind":"approval_request","approval":{"id":"old"}}`),
	}
	tab.Runtime = desktopremote.TabRuntimeState{PendingPrompt: true, Cancellable: true}
	a.registry.Mu.Unlock()
	fs.mu.Lock()
	fs.newSessionPath = freshPath
	fs.eventFeed = feed
	fs.mu.Unlock()

	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true}); err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "ready")
	a.registry.Mu.Lock()
	path, pending, prompt := tab.Routing.CurrentPath, len(tab.PendingEvents), tab.Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if path != freshPath || pending != 0 || prompt {
		t.Fatalf("fresh attach route/pending/prompt = %q/%d/%v, want %q/0/false", path, pending, prompt, freshPath)
	}

	eventPrefix := "remote-tab:" + meta.ID + ":event"
	before := log.count(eventPrefix)
	feed <- `{"kind":"session_changed","sessionPath":"/sessions/fresh.jsonl","sessionCurrent":true,"sessionReset":true}`
	waitForRemoteEventCount(t, log, eventPrefix, before+1)
	a.registry.Mu.Lock()
	pending, prompt = len(tab.PendingEvents), tab.Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if pending != 0 || prompt {
		t.Fatalf("delayed reset marker restored stale prompt: pending=%d prompt=%v", pending, prompt)
	}
}

func TestRemoteTabFocusOnlyAttachPreservesCurrentServeSession(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "current", Path: "/current.jsonl", Title: "Current", Current: true}})
	kernel := &fakeRemoteKernel{statuses: []RemoteConnectionStatusView{{HostID: "box", State: "connected"}}, ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret"}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "ready")
	newCalled, resumed, _ := fs.snapshot()
	if newCalled != 0 || resumed != "" {
		t.Fatalf("focus-only attach changed Serve session: new=%d resume=%q", newCalled, resumed)
	}
}

func TestRemoteSavedSessionLookupCannotReviveDisconnectedGeneration(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved"}})
	fs.sessionsStarted = make(chan struct{}, 1)
	fs.sessionsRelease = make(chan struct{})
	kernel := &fakeRemoteKernel{statuses: []RemoteConnectionStatusView{{HostID: "box", State: "connected"}}, ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret"}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})

	done := make(chan struct{})
	go func() { a.registry.ResumeTabSessionPathForOpenSelection(meta.ID, "saved", "", "", 0, nil); close(done) }()
	select {
	case <-fs.sessionsStarted:
	case <-time.After(time.Second):
		t.Fatal("saved-session lookup did not start")
	}
	a.suspendRemoteTabPumps("box", "reconnecting", "")
	close(fs.sessionsRelease)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("saved-session lookup did not finish")
	}
	a.registry.Mu.Lock()
	state := a.registry.Tabs[meta.ID].State
	a.registry.Mu.Unlock()
	if state != "reconnecting" {
		t.Fatalf("stale session lookup changed state to %q", state)
	}
}

func TestRemoteTabReplacementServeReentersLearnedSessionBeforeReady(t *testing.T) {
	oldServe := newFakeServe(t, "s3cret", nil)
	newServe := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "generated", Path: "/generated.jsonl", Title: "Generated"}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: oldServe.server.URL, InstanceID: "serve-old"}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	oldServe.mu.Lock()
	oldServe.statusPayload = `{"running":false,"sessionName":"generated"}`
	oldServe.mu.Unlock()
	if _, err := a.RemoteTabStatus(meta.ID); err != nil {
		t.Fatal(err)
	}

	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Gen++
	tab.Cancel, tab.Client, tab.Base, tab.Token = nil, nil, "", ""
	tab.State = "reconnecting"
	a.registry.Mu.Unlock()
	kernel.ensureView = RemoteServerView{HostID: "box", State: "ready", LocalURL: newServe.server.URL, InstanceID: "serve-new"}

	if !a.reattachRemoteTabOnce(meta.ID) {
		t.Fatal("replacement serve reattach failed")
	}
	_, resumed, _ := newServe.snapshot()
	if resumed != "/generated.jsonl" {
		t.Fatalf("replacement serve resumed %q, want /generated.jsonl", resumed)
	}
	a.registry.Mu.Lock()
	state, instanceID := a.registry.Tabs[meta.ID].State, a.registry.Tabs[meta.ID].Session.InstanceID
	a.registry.Mu.Unlock()
	if state != "ready" || instanceID != "serve-new" {
		t.Fatalf("reattached state/instance = %q/%q", state, instanceID)
	}
}

func TestRemoteTabServeDownRetryPreservesNamedSession(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved"}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "saved"})
	a.parkRemoteTabsForServer("box", "~/app", "serve_down", "stopped")
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{}); err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "ready")
	_, resumed, _ := fs.snapshot()
	if resumed != "/saved.jsonl" {
		t.Fatalf("retry resumed %q, want the parked named session", resumed)
	}
}

func TestRemoteResumeBusyKeepsCurrentSessionReady(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved"}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	fs.mu.Lock()
	fs.failEnter = "cannot resume while a turn is running"
	fs.mu.Unlock()
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{SessionName: "saved"}); err != nil {
		t.Fatal(err)
	}
	waitForRemoteTabError(t, a, meta.ID, "Finish the current turn")
	a.registry.Mu.Lock()
	state, message := a.registry.Tabs[meta.ID].State, a.registry.Tabs[meta.ID].Err
	a.registry.Mu.Unlock()
	if state != "ready" || !strings.Contains(message, "Finish the current turn") {
		t.Fatalf("busy resume state/error = %q/%q, want ready non-terminal notice", state, message)
	}
}

func TestRemoteResumeRejectedKeepsCurrentSessionReady(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved"}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	fs.mu.Lock()
	fs.failEnter = "session is already leased by another process"
	fs.mu.Unlock()
	a.registry.ResumeTabSessionPathForOpenSelection(meta.ID, "saved", "", "", 0, nil)
	a.registry.Mu.Lock()
	state, message := a.registry.Tabs[meta.ID].State, a.registry.Tabs[meta.ID].Err
	a.registry.Mu.Unlock()
	if state != "ready" || !strings.Contains(message, "already leased") {
		t.Fatalf("rejected resume state/error = %q/%q, want ready action error", state, message)
	}
}

func TestRemoteResumeRejectedRestoresForegroundRoute(t *testing.T) {
	const oldPath = "/old.jsonl"
	const targetPath = "/target.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "old", Path: oldPath, Current: true},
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
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{})
	fs.mu.Lock()
	fs.failEnter = "session is already leased by another process"
	fs.mu.Unlock()
	a.registry.ResumeTabSessionPathForOpenSelection(meta.ID, "target", targetPath, "Target", 0, nil)
	a.registry.Mu.Lock()
	got := a.registry.Tabs[meta.ID].Routing.CurrentPath
	a.registry.Mu.Unlock()
	if got != oldPath {
		t.Fatalf("foreground route after rejected resume = %q, want %q", got, oldPath)
	}
}

func TestRemoteResumeBuffersTargetFramesUntilPostCommit(t *testing.T) {
	const oldPath = "/old.jsonl"
	const targetPath = "/target.jsonl"
	feed := make(chan string, 4)
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "old", Path: oldPath, Current: true},
		{Name: "target", Path: targetPath, Running: true},
	})
	fs.mu.Lock()
	fs.eventFrames = []string{`{"kind":"ready","sessionPath":"/old.jsonl"}`}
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
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{})
	eventPrefix := "remote-tab:" + meta.ID + ":event"
	readyPrefix := "remote-tab:" + meta.ID + ":state"
	waitForRemoteEventCount(t, log, readyPrefix, 2)
	eventsBefore, readyBefore := log.count(eventPrefix), log.count(readyPrefix)
	done := make(chan struct{})
	go func() {
		a.registry.ResumeTabSessionPathForOpenSelection(meta.ID, "target", targetPath, "Target", 0, nil)
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("resume request did not start")
	}
	// Until /resume commits, Serve's authoritative status is still the old
	// foreground. A poll from the runtime watchdog must not roll the provisional
	// target route back and create a second target ready barrier.
	_, _ = a.RemoteTabStatus(meta.ID)
	a.registry.Mu.Lock()
	provisionalPath := a.registry.Tabs[meta.ID].Routing.CurrentPath
	rehydratingPath := a.registry.Tabs[meta.ID].Routing.RehydratingPath
	a.registry.Mu.Unlock()
	if provisionalPath != targetPath || rehydratingPath != targetPath {
		t.Fatalf("old status rolled back provisional route: current/rehydrating = %q/%q", provisionalPath, rehydratingPath)
	}
	feed <- `{"kind":"approval_request","approval":{"id":"target-approval"},"sessionPath":"/target.jsonl","sessionCurrent":true}`
	feed <- `{"kind":"text","text":"first retained delta","sessionPath":"/target.jsonl","sessionCurrent":true}`
	feed <- `{"kind":"notice","text":"second retained notice","sessionPath":"/target.jsonl","sessionCurrent":true}`
	deadline := time.Now().Add(time.Second)
	for {
		a.registry.Mu.Lock()
		pending := len(a.registry.Tabs[meta.ID].PendingEvents)
		buffered := len(a.registry.Tabs[meta.ID].Routing.RehydratingFrames)
		a.registry.Mu.Unlock()
		if pending == 1 && buffered == 3 {
			break
		}
		select {
		case <-done:
			t.Fatal("resume returned before the test released its response")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("target frames were not retained while /resume was pending: pending=%d buffered=%d log=%v", pending, buffered, log.recorded())
		}
		time.Sleep(time.Millisecond)
	}
	if got := log.count(eventPrefix); got != eventsBefore {
		t.Fatalf("provisional target frame reached the old transcript: events %d -> %d, log=%v", eventsBefore, got, log.recorded())
	}
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("resume did not finish")
	}
	if got := log.count(readyPrefix); got != readyBefore+1 {
		t.Fatalf("committed resume emitted %d ready barriers, want %d: %v", got, readyBefore+1, log.recorded())
	}
	events := log.recorded()
	readyIndex, approvalIndex, firstIndex, secondIndex := -1, -1, -1, -1
	for i, got := range events {
		if strings.HasPrefix(got, readyPrefix+" ") {
			readyIndex = i
		}
		if strings.Contains(got, `"id":"target-approval"`) {
			approvalIndex = i
		}
		if strings.Contains(got, `"text":"first retained delta"`) {
			firstIndex = i
		}
		if strings.Contains(got, `"text":"second retained notice"`) {
			secondIndex = i
		}
	}
	if readyIndex < 0 || approvalIndex <= readyIndex || firstIndex <= approvalIndex || secondIndex <= firstIndex {
		t.Fatalf("buffered target frames were not replayed in order after ready: %v", events)
	}
	a.registry.Mu.Lock()
	pending := len(a.registry.Tabs[meta.ID].PendingEvents)
	rehydrating := a.registry.Tabs[meta.ID].Routing.RehydratingPath
	a.registry.Mu.Unlock()
	if pending != 1 || rehydrating != "" {
		t.Fatalf("committed target pending/rehydrating = %d/%q, want 1/empty", pending, rehydrating)
	}
}

func TestRemoteNewBusyKeepsCurrentSessionReady(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved", Current: true}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "saved"})
	a.registry.Mu.Lock()
	previousTitle := a.registry.Tabs[meta.ID].TopicTitle
	previousSession := a.registry.Tabs[meta.ID].Session
	previousRoute := a.registry.Tabs[meta.ID].Routing.CurrentPath
	previousRuntime := a.registry.Tabs[meta.ID].Runtime
	a.registry.Mu.Unlock()
	fs.mu.Lock()
	fs.failEnter = "cannot start a new session while a turn is running"
	fs.mu.Unlock()
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true}); err == nil || !strings.Contains(err.Error(), "while a turn is running") {
		t.Fatalf("busy new-session error = %v", err)
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	state, message, title, client := tab.State, tab.Err, tab.TopicTitle, tab.Client
	session, route, runtime := tab.Session, tab.Routing.CurrentPath, tab.Runtime
	a.registry.Mu.Unlock()
	if state != "ready" || message != "" || title != previousTitle || client == nil {
		t.Fatalf("busy new-session state/error/title/client = %q/%q/%q/%v, want ready current attachment", state, message, title, client)
	}
	if session != previousSession || route != previousRoute || runtime != previousRuntime {
		t.Fatalf("busy new-session changed current identity/runtime: session=%+v route=%q runtime=%+v", session, route, runtime)
	}
}

func TestRemoteResumeLeaseConflictFailsAttach(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved"}})
	fs.mu.Lock()
	fs.failEnter = "this session is in use by another Reasonix window or process"
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{SessionName: "saved"})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "error")
	a.registry.Mu.Lock()
	state, message, client := a.registry.Tabs[meta.ID].State, a.registry.Tabs[meta.ID].Err, a.registry.Tabs[meta.ID].Client
	a.registry.Mu.Unlock()
	if state != "error" || !strings.Contains(message, "session is in use") || client != nil {
		t.Fatalf("lease-conflict attach state/error/client = %q/%q/%v", state, message, client)
	}
}

func TestRemoteSnapshotRejectsChangedGeneration(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	fs.mu.Lock()
	fs.historyStarted = make(chan struct{}, 1)
	fs.historyRelease = make(chan struct{})
	started, release := fs.historyStarted, fs.historyRelease
	fs.mu.Unlock()
	errCh := make(chan error, 1)
	go func() {
		_, err := a.RemoteTabSnapshot(meta.ID)
		errCh <- err
	}()
	<-started
	a.suspendRemoteTabPumps("box", "reconnecting", "")
	close(release)
	if err := <-errCh; err == nil || !strings.Contains(err.Error(), "changed while loading snapshot") {
		t.Fatalf("snapshot error = %v, want generation fence", err)
	}
}

func TestRemoteStopAndCloseCancelsBeforeRemovingTab(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	fs.mu.Lock()
	fs.statusPayload = `{"running":true,"pendingPrompt":false,"backgroundJobs":1,"cancellable":true,"jobs":[{"id":"job-remote","kind":"task","label":"verify","status":"running","startedAt":1}]}`
	fs.statusAfterCancel = `{"running":false,"pendingPrompt":false,"backgroundJobs":0,"cancellable":false}`
	fs.mu.Unlock()
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedClassicBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	work := a.ActiveWorkForTab(meta.ID)
	if !work.Running || !work.Cancellable {
		t.Fatalf("remote active work = %+v", work)
	}
	if err := a.CloseTabWithPolicy(meta.ID, "stop_and_close"); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(fs.recorded(), func(call string) bool { return strings.HasPrefix(call, "POST /cancel") }) {
		t.Fatalf("stop-and-close did not cancel remote work: %v", fs.recorded())
	}
	if !slices.Contains(fs.recorded(), `POST /jobs/cancel {"ids":["job-remote"]}`) {
		t.Fatalf("stop-and-close did not cancel remote background jobs: %v", fs.recorded())
	}
	a.registry.Mu.Lock()
	_, present := a.registry.Tabs[meta.ID]
	a.registry.Mu.Unlock()
	if present {
		t.Fatal("remote tab remained after work became idle")
	}
}

func TestRemoteResumeListFailureKeepsCurrentAttachmentReady(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "saved", Path: "/saved.jsonl", Title: "Saved"}})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{NewSession: true})
	fs.mu.Lock()
	fs.failSessions = true
	fs.mu.Unlock()
	a.registry.ResumeTabSessionPathForOpenSelection(meta.ID, "saved", "", "", 0, nil)
	a.registry.Mu.Lock()
	state, message := a.registry.Tabs[meta.ID].State, a.registry.Tabs[meta.ID].Err
	a.registry.Mu.Unlock()
	if state != "ready" || !strings.Contains(message, "Could not open remote session") {
		t.Fatalf("list failure state/error = %q/%q, want ready non-terminal notice", state, message)
	}
}
