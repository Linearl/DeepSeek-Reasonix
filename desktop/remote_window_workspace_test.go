package main

// remote_window_workspace_test.go — remote window 测试·workspace 打开与断连恢复卷（tl2012 E 批纯移动拆分，源 remote_window_test.go）。
// ServeURL、workspace 打开/切换/失败保留、重连指向、真机 SSH 掉线恢复、等待辅助、handoff/并发/停止关闭。
// 逐字节搬运零变更。

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/remote"
	"reasonix/internal/remote/bootstrap"
	"reasonix/internal/remote/sshtest"
)

func TestServeURLWithToken(t *testing.T) {
	cases := []struct {
		localURL, token, want string
	}{
		{"http://127.0.0.1:54321/", "tok-1", "http://127.0.0.1:54321?token=tok-1"},
		{"http://127.0.0.1:54321", "tok-1", "http://127.0.0.1:54321?token=tok-1"},
		{"http://127.0.0.1:54321/?token=old", "tok-1", "http://127.0.0.1:54321/?token=old"},
		{"http://127.0.0.1:54321/", "", "http://127.0.0.1:54321/"},
	}
	for _, c := range cases {
		if got := serveURLWithToken(c.localURL, c.token); got != c.want {
			t.Fatalf("serveURLWithToken(%q, %q) = %q, want %q", c.localURL, c.token, got, c.want)
		}
	}
}

func TestOpenRemoteWorkspaceOpensWebWindow(t *testing.T) {
	fake := &fakeRemoteKernel{
		ensureView:  RemoteServerView{HostID: "box", Workspace: "/srv", State: "ready", LocalURL: "http://127.0.0.1:54321/"},
		ensureToken: "tok-123",
	}
	a := NewApp()
	a.remoteRuntime = fake
	calls := make(chan remoteWindowLaunch, 2)
	a.remoteWindowOpener = func(l remoteWindowLaunch) error {
		calls <- l
		return nil
	}
	if err := a.OpenRemoteWorkspace("box", "/srv"); err != nil {
		t.Fatal(err)
	}
	select {
	case l := <-calls:
		want := "http://127.0.0.1:54321?token=tok-123"
		if l.URL != want {
			t.Fatalf("window URL = %q, want %q", l.URL, want)
		}
		if !strings.Contains(l.Title, "box") {
			t.Fatalf("window title = %q, want host label", l.Title)
		}
		if l.HostKey != remoteWindowHostKey("box") {
			t.Fatalf("window host key = %q", l.HostKey)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no web window opened")
	}
	if got := a.RemoteLastWorkspace("box"); got != "/srv" {
		t.Fatalf("last workspace = %q, want /srv", got)
	}
}

func TestOpenRemoteWorkspaceFailureKeepsWindowUntouched(t *testing.T) {
	const hostID = "failing-box"
	fake := &fakeRemoteKernel{ensureErr: errors.New("serve failed")}
	a := NewApp()
	a.remoteRuntime = fake
	a.remoteWindowOpener = func(remoteWindowLaunch) error {
		t.Fatal("window opened on serve failure")
		return nil
	}
	if err := a.OpenRemoteWorkspace(hostID, "/srv"); err == nil {
		t.Fatal("expected serve failure to surface")
	}
	if got := a.RemoteLastWorkspace(hostID); got != "" {
		t.Fatalf("failed open recorded last workspace %q", got)
	}
}

// TestOpenRemoteWorkspaceWorkspaceSwitchRequiresServerSuccess covers the atomic
// switch contract: a new Serve + tunnel must be established before the window
// is re-pointed; a failed switch keeps the previous window and last workspace.
func TestOpenRemoteWorkspaceWorkspaceSwitchRequiresServerSuccess(t *testing.T) {
	fake := &fakeRemoteKernel{
		ensureView:  RemoteServerView{HostID: "box", Workspace: "/srv", State: "ready", LocalURL: "http://127.0.0.1:54321/"},
		ensureToken: "t1",
	}
	a := NewApp()
	a.remoteRuntime = fake
	calls := make(chan remoteWindowLaunch, 4)
	a.remoteWindowOpener = func(l remoteWindowLaunch) error {
		calls <- l
		return nil
	}
	if err := a.OpenRemoteWorkspace("box", "/srv"); err != nil {
		t.Fatal(err)
	}
	if l := <-calls; !strings.HasSuffix(l.URL, "token=t1") {
		t.Fatalf("first window URL = %q", l.URL)
	}

	// Successful switch to a new workspace re-points the window.
	fake.ensureView = RemoteServerView{HostID: "box", Workspace: "/srv2", State: "ready", LocalURL: "http://127.0.0.1:5555/"}
	fake.ensureToken = "t2"
	if err := a.OpenRemoteWorkspace("box", "/srv2"); err != nil {
		t.Fatal(err)
	}
	if l := <-calls; !strings.HasSuffix(l.URL, "token=t2") {
		t.Fatalf("switched window URL = %q", l.URL)
	}

	// Failed switch leaves the window and last workspace untouched.
	fake.ensureErr = errors.New("boom")
	if err := a.OpenRemoteWorkspace("box", "/srv3"); err == nil {
		t.Fatal("expected switch failure to surface")
	}
	select {
	case l := <-calls:
		t.Fatalf("window re-pointed on failed switch: %q", l.URL)
	case <-time.After(200 * time.Millisecond):
	}
	if got := a.RemoteLastWorkspace("box"); got != "/srv2" {
		t.Fatalf("last workspace after failed switch = %q, want /srv2", got)
	}
}

func TestRemoteWindowCloseOnTerminalDisconnectKeepsTransient(t *testing.T) {
	a := NewApp()
	key := remoteWindowHostKey("box")
	p := spawnRemoteWindowHelper(t)
	defer waitRemoteWindowHelperExit(t, p)
	a.remoteWindows.record(key, p)

	// Transient reconnect states keep the window.
	a.onStatus(RemoteConnectionStatusView{HostID: "box", State: "reconnecting"})
	a.onStatus(RemoteConnectionStatusView{HostID: "box", State: "degraded"})
	if !a.hasRemoteWindow("box") {
		t.Fatal("window closed during transient reconnect")
	}

	// A deterministic terminal failure closes it.
	a.onStatus(RemoteConnectionStatusView{HostID: "box", State: "stopped", Error: "auth failed"})
	waitRemoteWindowHelperExit(t, p)
	if a.hasRemoteWindow("box") {
		t.Fatal("window survived terminal disconnect")
	}
}

func TestRemoteWindowReconnectRepointsWindow(t *testing.T) {
	fake := &fakeRemoteKernel{
		ensureView:  RemoteServerView{HostID: "box", Workspace: "/srv", State: "ready", LocalURL: "http://127.0.0.1:9999/"},
		ensureToken: "tok-re",
	}
	a := NewApp()
	a.remoteRuntime = fake
	key := remoteWindowHostKey("box")
	p := spawnRemoteWindowHelper(t)
	defer func() { _ = p.Kill(); waitRemoteWindowHelperExit(t, p) }()
	a.remoteWindows.record(key, p)
	calls := make(chan remoteWindowLaunch, 2)
	a.remoteWindowOpener = func(l remoteWindowLaunch) error {
		calls <- l
		return nil
	}

	a.onStatus(RemoteConnectionStatusView{HostID: "box", State: "connected"})
	select {
	case l := <-calls:
		if l.URL != "http://127.0.0.1:9999?token=tok-re" {
			t.Fatalf("re-pointed URL = %q", l.URL)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("window not re-pointed after reconnect")
	}
}

func TestRemoteWindowRecoversAcrossRealSSHDrop(t *testing.T) {
	const hostID = "box"
	sshServer := sshtest.Start(t, sshtest.Options{Password: "test-password"})
	serve := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("remote-serve-ok"))
	}))
	defer serve.Close()

	host, err := remote.ResolveHost(nil, "test@"+sshServer.Addr, nil)
	if err != nil {
		t.Fatal(err)
	}
	knownHostsDir := t.TempDir()
	policy := &remote.HostKeyPolicy{
		SystemKnownHosts: []string{filepath.Join(knownHostsDir, "none")},
		ManagedPath:      filepath.Join(knownHostsDir, "known_hosts"),
		Prompt: func(context.Context, remote.HostKeyQuestion) (bool, error) {
			return true, nil
		},
	}

	seedLifecycleHost(t, hostID)
	a := NewApp()
	sink := &reconnectWindowSink{app: a, statuses: make(chan RemoteConnectionStatusView, 32)}
	mgr := newDesktopRemoteManager(sink)
	a.remoteRuntime = mgr
	mgr.SetNewClientForTest(func(opts remote.Options) (desktopremote.SSHClient, error) {
		opts.Host = host
		opts.HostKeys = policy
		opts.Auth = remote.AuthOptions{
			DisableAgent: true,
			Password:     func() (string, error) { return "test-password", nil },
		}
		opts.Keepalive = remote.KeepalivePolicy{Interval: 25 * time.Millisecond, MaxMisses: 1, Timeout: 200 * time.Millisecond}
		opts.Backoff = remote.BackoffPolicy{Initial: time.Millisecond, Max: 10 * time.Millisecond}
		return remote.New(opts)
	})
	serveAddr := strings.TrimPrefix(serve.URL, "http://")
	mgr.SetEnsureServeForTest(func(_ context.Context, _ bootstrap.Conn, opts bootstrap.Options) (bootstrap.Result, error) {
		return bootstrap.Result{
			State:  bootstrap.ServeState{Addr: serveAddr, Workspace: opts.Workspace},
			Token:  "reconnect-token",
			Reused: true,
		}, nil
	})

	launches := make(chan remoteWindowLaunch, 4)
	a.remoteWindowOpener = func(launch remoteWindowLaunch) error {
		launches <- launch
		return nil
	}
	window := spawnRemoteWindowHelper(t)
	t.Cleanup(func() {
		_ = mgr.Disconnect(hostID)
		_ = window.Kill()
		waitRemoteWindowHelperExit(t, window)
	})

	if err := mgr.Connect(hostID); err != nil {
		t.Fatal(err)
	}
	waitForRemoteWindowStatus(t, sink.statuses, "connected", 0)
	a.remoteWindows.record(remoteWindowHostKey(hostID), window)
	if err := a.OpenRemoteWorkspace(hostID, "/srv/project"); err != nil {
		t.Fatal(err)
	}
	first := waitForRemoteWindowLaunch(t, launches)
	assertRemoteServeReachable(t, first.URL)

	sshServer.DropConnections()
	waitForRemoteWindowStatus(t, sink.statuses, "reconnecting", 1)
	waitForRemoteWindowStatus(t, sink.statuses, "connected", 1)
	refreshed := waitForRemoteWindowLaunch(t, launches)
	if refreshed.URL != first.URL {
		t.Fatalf("reconnected window URL = %q, want persistent forward URL %q", refreshed.URL, first.URL)
	}
	assertRemoteServeReachable(t, refreshed.URL)
}

func waitForRemoteWindowStatus(t *testing.T, statuses <-chan RemoteConnectionStatusView, state string, minAttempt int) {
	t.Helper()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for {
		select {
		case status := <-statuses:
			if status.State == state && status.Attempt >= minAttempt {
				return
			}
		case <-timer.C:
			t.Fatalf("remote status did not reach %s at attempt >= %d", state, minAttempt)
		}
	}
}

func waitForRemoteWindowLaunch(t *testing.T, launches <-chan remoteWindowLaunch) remoteWindowLaunch {
	t.Helper()
	select {
	case launch := <-launches:
		return launch
	case <-time.After(10 * time.Second):
		t.Fatal("remote window was not opened")
		return remoteWindowLaunch{}
	}
}

func assertRemoteServeReachable(t *testing.T, rawURL string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		t.Fatalf("GET remote Serve through SSH forward: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remote Serve status = %d, want 200", resp.StatusCode)
	}
}

// TestRemoteWindowDisconnectClosesLiveWindowAfterHandoff is the real
// single-instance sequence: the live window stays registered while a
// short-lived handoff process (spawned by re-opening the host) exits at the
// gate. An explicit disconnect must still close the live window.
func TestRemoteWindowDisconnectClosesLiveWindowAfterHandoff(t *testing.T) {
	fake := &fakeRemoteKernel{}
	a := NewApp()
	a.remoteRuntime = fake
	key := remoteWindowHostKey("box")

	live := spawnRemoteWindowHelper(t)
	a.remoteWindows.record(key, live)
	handoff := spawnRemoteWindowHelper(t)
	defer func() { _ = handoff.Kill(); waitRemoteWindowHelperExit(t, handoff) }()
	handoffGen := a.remoteWindows.record(key, handoff)
	a.remoteWindows.clearIf(key, handoffGen, handoff.Pid)
	if !a.hasRemoteWindow("box") {
		t.Fatal("live window registration lost after handoff exit")
	}

	if err := a.DisconnectRemoteHost("box"); err != nil {
		t.Fatal(err)
	}
	// Disconnect kills the live window; its Wait clears the registration.
	waitRemoteWindowHelperExit(t, live)
	if a.hasRemoteWindow("box") {
		t.Fatal("live window survived explicit disconnect after handoff")
	}
}

// TestOpenRemoteWorkspaceConcurrentDisconnectClosesLateWindow forces an
// explicit disconnect to begin while the child window opener is still in
// flight. The per-host lifecycle must let the opener finish registration first
// and then close that exact process; otherwise disconnect can miss the late
// registration and leave a window pointing at a dead tunnel.
func TestOpenRemoteWorkspaceConcurrentDisconnectClosesLateWindow(t *testing.T) {
	fake := &fakeRemoteKernel{
		ensureView:  RemoteServerView{HostID: "box", Workspace: "/srv", State: "ready", LocalURL: "http://127.0.0.1:54321/"},
		ensureToken: "tok-concurrent",
	}
	a := NewApp()
	a.remoteRuntime = fake
	key := remoteWindowHostKey("box")
	live := spawnRemoteWindowHelper(t)
	waited := false
	defer func() {
		if !waited {
			_ = live.Kill()
			waitRemoteWindowHelperExit(t, live)
		}
	}()

	openerEntered := make(chan struct{})
	releaseOpener := make(chan struct{})
	a.remoteWindowOpener = func(remoteWindowLaunch) error {
		close(openerEntered)
		<-releaseOpener
		a.remoteWindows.record(key, live)
		return nil
	}

	openDone := make(chan error, 1)
	go func() { openDone <- a.OpenRemoteWorkspace("box", "/srv") }()
	select {
	case <-openerEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("remote window opener did not start")
	}

	value, ok := a.remoteWindowLifecycles.hosts.Load(key)
	if !ok {
		t.Fatal("host lifecycle was not registered")
	}
	hostLifecycle := value.(*remoteWindowHostLifecycle)
	openGeneration := hostLifecycle.generation.Load()
	disconnectDone := make(chan error, 1)
	go func() { disconnectDone <- a.DisconnectRemoteHost("box") }()
	deadline := time.Now().Add(5 * time.Second)
	for hostLifecycle.generation.Load() == openGeneration {
		if time.Now().After(deadline) {
			t.Fatal("disconnect did not enter the host lifecycle")
		}
		runtime.Gosched()
	}

	close(releaseOpener)
	select {
	case err := <-openDone:
		if err != nil {
			t.Fatalf("OpenRemoteWorkspace: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("OpenRemoteWorkspace did not finish")
	}
	select {
	case err := <-disconnectDone:
		if err != nil {
			t.Fatalf("DisconnectRemoteHost: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("DisconnectRemoteHost did not finish")
	}

	waitRemoteWindowHelperExit(t, live)
	waited = true
	if a.hasRemoteWindow("box") {
		t.Fatal("late window registration survived concurrent disconnect")
	}
}

// TestOpenRemoteWorkspaceWindowOpenFailureKeepsServeReady covers a successful
// serve/tunnel followed by a failed window open without losing ready state.
func TestOpenRemoteWorkspaceWindowOpenFailureKeepsServeReady(t *testing.T) {
	const hostID = "open-fail-box"
	fake := &fakeRemoteKernel{
		ensureView:  RemoteServerView{HostID: hostID, Workspace: "/srv2", State: "ready", LocalURL: "http://127.0.0.1:6666/"},
		ensureToken: "tok-fail",
	}
	a := NewApp()
	a.remoteRuntime = fake
	a.remoteWindowOpener = func(remoteWindowLaunch) error {
		return errors.New("window spawn failed")
	}
	err := a.OpenRemoteWorkspace(hostID, "/srv2")
	if err == nil || !strings.Contains(err.Error(), "window spawn failed") {
		t.Fatalf("open error = %v, want the opener failure", err)
	}
	// The recorded workspace stays aligned with the ready serve for reuse.
	status, _ := a.RemoteServerStatus(hostID, "/srv2")
	if status.State != "ready" || status.Workspace != "/srv2" {
		t.Fatalf("serve state after failed open = %+v, want ready /srv2", status)
	}
	if got := a.RemoteLastWorkspace(hostID); got != "/srv2" {
		t.Fatalf("last workspace = %q, want /srv2 (the running serve)", got)
	}
}

func TestRemoteWindowDisconnectAndStopCloseWindow(t *testing.T) {
	fake := &fakeRemoteKernel{}
	a := NewApp()
	a.remoteRuntime = fake
	verify := func(err error, wantOpen bool) {
		if err != nil {
			t.Fatal(err)
		}
		if got := a.hasRemoteWindow("box"); got != wantOpen {
			t.Fatalf("window open = %v, want %v", got, wantOpen)
		}
	}
	p := spawnRemoteWindowHelper(t)
	defer waitRemoteWindowHelperExit(t, p)
	a.remoteWindows.record(remoteWindowHostKey("box"), p)
	err := a.DisconnectRemoteHost("box")
	waitRemoteWindowHelperExit(t, p)
	verify(err, false)
	p2 := spawnRemoteWindowHelper(t)
	defer waitRemoteWindowHelperExit(t, p2)
	a.remoteWindows.record(remoteWindowHostKey("box"), p2)
	a.remoteWindows.setWorkspace(remoteWindowHostKey("box"), "/srv")
	verify(a.StopRemoteServer("box", "/other"), true)
	err = a.StopRemoteServer("box", "/srv")
	waitRemoteWindowHelperExit(t, p2)
	verify(err, false)
	if got := fake.stoppedWorkspaces; len(got) != 2 || got[0] != "/other" || got[1] != "/srv" {
		t.Fatalf("StopRemoteServer forwarded %v, want [/other /srv]", got)
	}
}
