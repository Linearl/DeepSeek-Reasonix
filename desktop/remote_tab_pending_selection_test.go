package main

import (
	"encoding/json"
	"io"
	"net/http"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"
	"testing"
	"time"
)

func TestRemoteTabReconnectDefersCachedSessionSelectionUntilReady(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "old", Path: oldPath, Title: "Old", Current: true},
		{Name: "target", Path: targetPath, Title: "Target"},
	})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "old", SessionPath: oldPath})

	started := make(chan string, 2)
	fs.mu.Lock()
	fs.resumeStarted = started
	fs.mu.Unlock()
	a.remoteTabsHostStatus("box", "reconnecting", "")
	waitForTabState(t, a, meta.ID, "reconnecting")
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{
		SessionName: "target", SessionPath: targetPath, SessionTitle: "Target",
	}); err != nil {
		t.Fatal(err)
	}

	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	state, sessionPath, route := tab.State, tab.Session.Path, tab.Routing.CurrentPath
	pending := tab.PendingSelection
	a.registry.Mu.Unlock()
	if state != "reconnecting" || sessionPath != oldPath || route != oldPath || pending == nil || pending.Path != targetPath {
		t.Fatalf("deferred state/session/route/pending = %q/%q/%q/%+v", state, sessionPath, route, pending)
	}
	select {
	case path := <-started:
		t.Fatalf("selection resumed %q before the tab was ready", path)
	default:
	}

	a.remoteTabsHostStatus("box", "connected", "")
	select {
	case path := <-started:
		if path != targetPath {
			t.Fatalf("ready resume path = %q, want %q", path, targetPath)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("deferred selection was not resumed after reconnect")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.registry.Mu.Lock()
		state, sessionPath, route = tab.State, tab.Session.Path, tab.Routing.CurrentPath
		pending = tab.PendingSelection
		a.registry.Mu.Unlock()
		if state == "ready" && sessionPath == targetPath && route == targetPath && pending == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("final state/session/route/pending = %q/%q/%q/%+v", state, sessionPath, route, pending)
		}
		time.Sleep(time.Millisecond)
	}
	select {
	case path := <-started:
		t.Fatalf("deferred selection resumed more than once; extra path %q", path)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRemoteTabDeferredResumeRejectsSupersededSelectionRevision(t *testing.T) {
	requests := 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{
			StatusCode: http.StatusNoContent, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader("")), Request: req,
		}, nil
	})}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Base: "http://127.0.0.1:43210", Gen: 7,
		SelectionRevision: 2,
		Routing:           remoteTabSessionRouting{CurrentPath: "/sessions/newer.jsonl", Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.registry.ResumeTabSessionPathForOpenSelection(tab.Id, "stale", "/sessions/stale.jsonl", "Stale", 1, nil)
	if requests != 0 {
		t.Fatalf("superseded deferred selection sent %d Serve requests", requests)
	}
}

func TestReadyTabRapidSelectionsRollbackToServeAuthoritativeSnapshot(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const firstPath = "/sessions/first.jsonl"
	const secondPath = "/sessions/second.jsonl"
	requests := 0
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		return &http.Response{
			StatusCode: http.StatusConflict, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader("busy")), Request: req,
		}, nil
	})}
	ref := RemoteTabRef{HostID: "box", Workspace: "~/app"}
	tab := &remoteTab{
		Id: "remote-1", Ref: ref, State: "ready", Client: client, Base: "http://127.0.0.1:43210", Gen: 7,
		Session: remoteTabSessionState{Name: "old", Path: oldPath}, TopicTitle: "Old",
		Routing: remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})

	firstOpts := RemoteTabOpenOptions{SessionName: "first", SessionPath: firstPath, SessionTitle: "First"}
	first := a.registry.RegisterTabOpen(&remoteTab{Id: "unused-first", Ref: ref}, "Box", firstOpts)
	if !a.registry.CommitTabOpenRegistration(&first, "Box", firstOpts) || tab.PendingSelection == nil {
		t.Fatal("first ready selection was not retained until its resume started")
	}
	secondOpts := RemoteTabOpenOptions{SessionName: "second", SessionPath: secondPath, SessionTitle: "Second"}
	second := a.registry.RegisterTabOpen(&remoteTab{Id: "unused-second", Ref: ref}, "Box", secondOpts)
	if !a.registry.CommitTabOpenRegistration(&second, "Box", secondOpts) {
		t.Fatal("second ready selection was not committed")
	}
	if second.PreviousSelection == nil || second.PreviousSelection.CurrentPath != oldPath {
		t.Fatalf("second rollback snapshot = %+v, want Serve-authoritative %q", second.PreviousSelection, oldPath)
	}

	if handled := a.registry.ResumeTabSessionPathForOpenSelection(tab.Id, "first", firstPath, "First", first.Selection.Revision, first.PreviousSelection); !handled {
		t.Fatal("superseded first selection requested rollback")
	}
	if requests != 0 {
		t.Fatalf("superseded first selection sent %d Serve requests", requests)
	}
	if handled := a.registry.ResumeTabSessionPathForOpenSelection(tab.Id, "second", secondPath, "Second", second.Selection.Revision, second.PreviousSelection); handled {
		t.Fatal("rejected second selection was treated as committed")
	}
	if requests != 1 || tab.Routing.CurrentPath != oldPath || tab.Session.Path != oldPath || tab.TopicTitle != "Old" {
		t.Fatalf("rejected rapid selection left requests/route/session/title = %d/%q/%q/%q", requests, tab.Routing.CurrentPath, tab.Session.Path, tab.TopicTitle)
	}
}

func TestReadyTabInFlightSelectionsSerializeThroughDefinitiveRollback(t *testing.T) {
	isolateDesktopUserDirs(t)
	const oldPath = "/sessions/old.jsonl"
	const firstPath = "/sessions/first.jsonl"
	const secondPath = "/sessions/second.jsonl"
	firstStarted := make(chan struct{}, 1)
	releaseFirst := make(chan struct{})
	secondStarted := make(chan struct{}, 1)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		var payload struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(req.Body).Decode(&payload)
		switch payload.Path {
		case firstPath:
			firstStarted <- struct{}{}
			<-releaseFirst
		case secondPath:
			secondStarted <- struct{}{}
		default:
			t.Fatalf("unexpected resume path %q", payload.Path)
		}
		return &http.Response{
			StatusCode: http.StatusConflict, Header: make(http.Header),
			Body: io.NopCloser(strings.NewReader("busy")), Request: req,
		}, nil
	})}
	ref := RemoteTabRef{HostID: "box", Workspace: "~/app"}
	tab := &remoteTab{
		Id: "remote-1", Ref: ref, State: "ready", Client: client, Base: "http://127.0.0.1:43210", Gen: 7,
		Session: remoteTabSessionState{Name: "old", Path: oldPath}, TopicTitle: "Old",
		Routing: remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})

	firstOpts := RemoteTabOpenOptions{SessionName: "first", SessionPath: firstPath, SessionTitle: "First"}
	first := a.registry.RegisterTabOpen(&remoteTab{Id: "unused-first", Ref: ref}, "Box", firstOpts)
	if !a.registry.CommitTabOpenRegistration(&first, "Box", firstOpts) {
		t.Fatal("first ready selection was not committed")
	}
	a.registry.ResumeTabOpenAsync(tab.Id, "first", firstPath, "First", first.PreviousSelection)
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first resume did not start")
	}

	secondOpts := RemoteTabOpenOptions{SessionName: "second", SessionPath: secondPath, SessionTitle: "Second"}
	second := a.registry.RegisterTabOpen(&remoteTab{Id: "unused-second", Ref: ref}, "Box", secondOpts)
	if !a.registry.CommitTabOpenRegistration(&second, "Box", secondOpts) {
		t.Fatal("second selection was not queued")
	}
	a.registry.Mu.Lock()
	queued, sessionPath := tab.PendingSelection, tab.Session.Path
	a.registry.Mu.Unlock()
	if queued != second.Selection || !queued.Deferred || sessionPath != firstPath {
		t.Fatalf("in-flight selection queue/session = %+v/%q, want deferred second/%q", queued, sessionPath, firstPath)
	}
	select {
	case <-secondStarted:
		t.Fatal("second resume started before the first resolved")
	default:
	}
	close(releaseFirst)
	select {
	case <-secondStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("queued second resume did not start after first rollback")
	}
	if second.Selection.Previous == nil || second.Selection.Previous.CurrentPath != oldPath {
		t.Fatalf("second rollback snapshot = %+v, want authoritative %q", second.Selection.Previous, oldPath)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		a.registry.Mu.Lock()
		path, sessionPath, title, pending := tab.Routing.CurrentPath, tab.Session.Path, tab.TopicTitle, tab.PendingSelection
		a.registry.Mu.Unlock()
		if path == oldPath && sessionPath == oldPath && title == "Old" && pending == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("rejected in-flight selections left route/session/title/pending = %q/%q/%q/%+v", path, sessionPath, title, pending)
		}
		time.Sleep(time.Millisecond)
	}
	a.registry.Tasks.Wait()
}

func TestRemoteTabResumeRequeuesSelectionWhenReadinessDrops(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	started := make(chan string, 1)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodPost && req.URL.Path == "/resume" {
			started <- targetPath
			return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"running":false}`)), Request: req}, nil
	})}
	previous := &desktopremote.TabOpenSelection{
		Session: remoteTabSessionState{Name: "old", Path: oldPath}, TopicTitle: "Old",
		CurrentPath: oldPath, Revision: 1,
	}
	tab := &remoteTab{
		Id: "remote-1", State: "reconnecting", Gen: 7, SelectionRevision: 1,
		TopicTitle: "Target", Session: remoteTabSessionState{Name: "target", Path: targetPath},
		Routing: remoteTabSessionRouting{CurrentPath: targetPath, Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	if deferred := a.registry.ResumeTabSessionPathForOpenSelection(tab.Id, "target", targetPath, "Target", 1, previous); !deferred {
		t.Fatal("readiness loss did not preserve the committed selection")
	}
	if tab.PendingSelection == nil || !tab.PendingSelection.IdentityCommitted || tab.PendingSelection.Previous != previous {
		t.Fatalf("queued selection = %+v, want committed selection with original rollback", tab.PendingSelection)
	}
	select {
	case <-started:
		t.Fatal("resume ran while the tab was reconnecting")
	default:
	}

	a.registry.Mu.Lock()
	tab.State, tab.Client, tab.Base = "ready", client, "http://127.0.0.1:43210"
	a.registry.Mu.Unlock()
	a.registry.ApplyPendingTabOpenSelection(tab.Id)
	select {
	case path := <-started:
		if path != targetPath {
			t.Fatalf("resumed path = %q, want %q", path, targetPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued selection was not resumed after readiness returned")
	}
}

func TestRemoteTabReadinessLossPreservesNewerQueuedSelection(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const firstPath = "/sessions/first.jsonl"
	const secondPath = "/sessions/second.jsonl"
	ref := RemoteTabRef{HostID: "box", Workspace: "~/app"}
	previous := &desktopremote.TabOpenSelection{
		Session: remoteTabSessionState{Name: "old", Path: oldPath}, TopicTitle: "Old",
		CurrentPath: oldPath, Revision: 1,
	}
	firstPending := &desktopremote.TabPendingOpenSelection{
		Name: "first", Path: firstPath, Title: "First", Revision: 1,
		IdentityCommitted: true, Previous: previous,
	}
	tab := &remoteTab{
		Id: "remote-1", Ref: ref, State: "ready", SelectionRevision: 1,
		Session: remoteTabSessionState{Name: "first", Path: firstPath}, TopicTitle: "First",
		Routing:          remoteTabSessionRouting{CurrentPath: firstPath, Running: map[string]bool{}},
		PendingSelection: firstPending,
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})

	tab.SessionMu.Lock()
	a.registry.ResumeTabOpenAsync(tab.Id, "first", firstPath, "First", previous)
	deadline := time.Now().Add(2 * time.Second)
	for tab.SelectionMu.TryLock() {
		tab.SelectionMu.Unlock()
		if time.Now().After(deadline) {
			t.Fatal("first selection did not acquire the lifecycle lock")
		}
		time.Sleep(time.Millisecond)
	}
	secondOpts := RemoteTabOpenOptions{SessionName: "second", SessionPath: secondPath, SessionTitle: "Second"}
	second := a.registry.RegisterTabOpen(&remoteTab{Id: "unused-second", Ref: ref}, "Box", secondOpts)
	if !a.registry.CommitTabOpenRegistration(&second, "Box", secondOpts) {
		t.Fatal("newer selection was not queued")
	}
	a.registry.Mu.Lock()
	tab.State = "reconnecting"
	a.registry.Mu.Unlock()
	tab.SessionMu.Unlock()
	a.registry.Tasks.Wait()

	a.registry.Mu.Lock()
	pending := tab.PendingSelection
	a.registry.Mu.Unlock()
	if pending != second.Selection || !pending.Deferred || pending.Path != secondPath || pending.Revision != 0 {
		t.Fatalf("readiness loss replaced newer selection: %+v", pending)
	}
}

func TestRemoteTabNewSessionSupersedesDeferredCachedSelection(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	const freshPath = "/sessions/fresh.jsonl"
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{
		{Name: "old", Path: oldPath, Title: "Old", Current: true},
		{Name: "target", Path: targetPath, Title: "Target"},
	})
	kernel := &fakeRemoteKernel{
		statuses:   []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView: RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	meta := openReadyRemoteTab(t, a, RemoteTabOpenOptions{SessionName: "old", SessionPath: oldPath})

	resumeStarted := make(chan string, 1)
	newStarted := make(chan struct{}, 1)
	fs.mu.Lock()
	fs.resumeStarted, fs.newStarted, fs.newSessionPath = resumeStarted, newStarted, freshPath
	fs.mu.Unlock()
	a.remoteTabsHostStatus("box", "reconnecting", "")
	waitForTabState(t, a, meta.ID, "reconnecting")
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{SessionName: "target", SessionPath: targetPath}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true}); err != nil {
		t.Fatal(err)
	}
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	pending := tab.PendingSelection
	a.registry.Mu.Unlock()
	if pending == nil || !pending.NewSession || pending.Path != "" {
		t.Fatalf("pending selection = %+v, want newest New Session intent", pending)
	}

	a.remoteTabsHostStatus("box", "connected", "")
	select {
	case <-newStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("deferred New Session did not rotate after reconnect")
	}
	select {
	case path := <-resumeStarted:
		t.Fatalf("superseded cached session resumed %q", path)
	default:
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.registry.Mu.Lock()
		state, path, reset, currentPending := tab.State, tab.Routing.CurrentPath, tab.Session.Reset, tab.PendingSelection
		a.registry.Mu.Unlock()
		if state == "ready" && path == freshPath && reset && currentPending == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("final state/path/reset/pending = %q/%q/%v/%+v", state, path, reset, currentPending)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestRemoteTabNewSessionRestoresRouteFromCommittedDeferredSelection(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const targetPath = "/sessions/target.jsonl"
	const freshPath = "/sessions/fresh.jsonl"
	ref := RemoteTabRef{HostID: "box", Workspace: "~/app"}
	previous := &desktopremote.TabOpenSelection{
		Session: remoteTabSessionState{Name: "old", Path: oldPath}, TopicTitle: "Old",
		CurrentPath: oldPath, Revision: 1,
	}
	tab := &remoteTab{
		Id: "remote-1", Ref: ref, State: "reconnecting", SelectionRevision: 1,
		Session: remoteTabSessionState{Name: "target", Path: targetPath}, TopicTitle: "Target",
		Routing: remoteTabSessionRouting{CurrentPath: targetPath, Running: map[string]bool{}},
		PendingSelection: &desktopremote.TabPendingOpenSelection{
			Name: "target", Path: targetPath, Title: "Target", Revision: 1,
			Deferred: true, IdentityCommitted: true, Previous: previous,
		},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	opts := RemoteTabOpenOptions{NewSession: true}
	registration := a.registry.RegisterTabOpen(&remoteTab{Id: "unused", Ref: ref}, "Box", opts)
	if !a.registry.CommitTabOpenRegistration(&registration, "Box", opts) {
		t.Fatal("New Session did not reuse the reconnecting tab")
	}
	if tab.Session.Path != oldPath || tab.Routing.CurrentPath != oldPath || tab.PendingSelection == nil || !tab.PendingSelection.NewSession {
		t.Fatalf("supersession left session/route/pending = %q/%q/%+v", tab.Session.Path, tab.Routing.CurrentPath, tab.PendingSelection)
	}

	expectedPath := make(chan string, 1)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		expectedPath <- req.Header.Get(expectedSessionPathHeader)
		header := make(http.Header)
		header.Set("X-Reasonix-Session-Path", freshPath)
		return &http.Response{StatusCode: http.StatusNoContent, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})}
	a.registry.Mu.Lock()
	tab.State, tab.Client, tab.Base = "ready", client, "http://127.0.0.1:43210"
	a.registry.Mu.Unlock()
	a.registry.ApplyPendingTabOpenSelection(tab.Id)
	select {
	case got := <-expectedPath:
		if got != oldPath {
			t.Fatalf("/new expected-session path = %q, want authoritative %q", got, oldPath)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("deferred New Session did not reach Serve")
	}
}

func TestRemoteTabDeferredNewSessionRechecksCurrentBlankState(t *testing.T) {
	const oldPath = "/sessions/old.jsonl"
	const freshPath = "/sessions/fresh.jsonl"
	requested := make(chan struct{}, 1)
	client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodPost || req.URL.Path != "/new" {
			t.Fatalf("request = %s %s, want POST /new", req.Method, req.URL.Path)
		}
		requested <- struct{}{}
		header := make(http.Header)
		header.Set("X-Reasonix-Session-Path", freshPath)
		return &http.Response{StatusCode: http.StatusNoContent, Header: header, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	})}
	tab := &remoteTab{
		Id: "remote-1", State: "ready", Client: client, Base: "http://127.0.0.1:43210",
		Session:           remoteTabSessionState{Name: "old", Path: oldPath, Reset: false},
		Routing:           remoteTabSessionRouting{CurrentPath: oldPath, Running: map[string]bool{}},
		SelectionRevision: 1,
		PendingSelection: &desktopremote.TabPendingOpenSelection{
			NewSession: true, ReuseBlank: true, Revision: 1, Deferred: true,
		},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab})
	a.registry.ApplyPendingTabOpenSelection(tab.Id)

	select {
	case <-requested:
	case <-time.After(2 * time.Second):
		t.Fatal("deferred New Session was discarded using the stale blank snapshot")
	}
	a.registry.Mu.Lock()
	path, reset := tab.Routing.CurrentPath, tab.Session.Reset
	a.registry.Mu.Unlock()
	if path != freshPath || !reset {
		t.Fatalf("rotated state path/reset = %q/%v, want %q/true", path, reset, freshPath)
	}
}
