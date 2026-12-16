package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"strings"
	"testing"

	desktopremote "reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/config"
)

func seedClassicBridgeTestHost(t *testing.T, hostID string) {
	seedBridgeTestHost(t, hostID)
	if err := editUserConfig(func(c *config.Config) error { return c.SetDesktopLayoutStyle("classic") }); err != nil {
		t.Fatal(err)
	}
}

func readPersistedTabsFile(t *testing.T) desktopTabsFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(config.ReasonixHomeDir(), tabsFileName))
	if err != nil {
		t.Fatalf("read tabs file: %v", err)
	}
	var f desktopTabsFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("parse tabs file: %v", err)
	}
	return f
}

func seedLocalTab(a *App, id string) {
	a.mu.Lock()
	if a.tabs == nil {
		a.tabs = map[string]*WorkspaceTab{}
	}
	a.tabs[id] = &WorkspaceTab{ID: id, Scope: "global"}
	a.tabOrder = append(a.tabOrder, id)
	a.mu.Unlock()
}

func TestRemoveRemoteHostReplacesSoleRemoteSurfaceWithLocalBlank(t *testing.T) {
	seedBridgeTestHost(t, "box")
	a := NewApp()
	a.remoteRuntime = &fakeRemoteKernel{}
	t.Cleanup(func() { a.shutdown(context.Background()) })
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{
		"remote-only": {
			Id: "remote-only", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"},
			State: "disconnected", Session: remoteTabSessionState{NewSession: true},
		},
	}
	a.registry.Layout.Order = []string{"remote-only"}
	a.registry.Layout.StripOrder = []string{"remote-only"}
	a.registry.Layout.ActiveID = "remote-only"
	a.registry.Mu.Unlock()

	if err := a.RemoveRemoteHost("box"); err != nil {
		t.Fatal(err)
	}
	tabs := a.ListTabs()
	if len(tabs) != 1 || tabs[0].Remote != nil || !tabs[0].Active {
		t.Fatalf("tabs after deleting sole remote host = %+v, want one active local blank", tabs)
	}
	a.registry.Mu.Lock()
	remoteCount := len(a.registry.Tabs)
	a.registry.Mu.Unlock()
	if remoteCount != 0 {
		t.Fatalf("deleted host retained %d remote tabs", remoteCount)
	}
}

// TestRemoteTabOpenPersistRoundTrip: an open remote tab lands in
// desktop-tabs.json; closing removes it again.
func TestRemoteTabOpenPersistRoundTrip(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "s1", Path: "/remote/sessions/s1.jsonl", Title: "Prior chat", Current: true}})
	kernel := &fakeRemoteKernel{
		statuses:    []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView:  RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL},
		ensureToken: "s3cret",
	}
	seedClassicBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)

	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{SessionName: "s1", SessionPath: "/remote/sessions/s1.jsonl", SessionTitle: "Prior chat"})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, meta.ID, "ready")

	f := readPersistedTabsFile(t)
	if len(f.RemoteTabs) != 1 || len(f.RemoteTabOrder) != 1 {
		t.Fatalf("persisted remote section = %+v / %v, want one entry", f.RemoteTabs, f.RemoteTabOrder)
	}
	entry := f.RemoteTabs[0]
	if entry.ID != meta.ID || entry.HostID != "box" || entry.Workspace != "~/app" {
		t.Fatalf("persisted entry = %+v, want id/host/workspace for %s", entry, meta.ID)
	}
	if entry.SessionName != "s1" || entry.SessionPath != "/remote/sessions/s1.jsonl" {
		t.Fatalf("persisted session = %q at %q, want s1", entry.SessionName, entry.SessionPath)
	}
	if f.RemoteTabOrder[0] != entry.ID {
		t.Fatalf("persisted remote order = %v, want the entry id first", f.RemoteTabOrder)
	}
	if f.ActiveTab != meta.ID {
		t.Fatalf("persisted active tab = %q, want the active remote id", f.ActiveTab)
	}

	if err := a.CloseRemoteTab(meta.ID); err != nil {
		t.Fatal(err)
	}
	if f = readPersistedTabsFile(t); len(f.RemoteTabs) != 0 {
		t.Fatalf("closed tab still persisted: %+v", f.RemoteTabs)
	}
}

// TestRemoteTabRestoreBuildsDisconnectedShells: restore rebuilds shells
// without connecting anything; invalid and local-colliding ids are skipped.
// Restored shells stay in the strip but must NOT become the startup active
// surface — first open would otherwise land on the disconnected placeholder.
func TestRemoteTabRestoreBuildsDisconnectedShells(t *testing.T) {
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	seedLocalTab(a, "local-1")
	f := desktopTabsFile{
		RemoteTabs: []desktopRemoteTabEntry{
			{ID: "r-1", HostID: "box", Workspace: "~/app", TopicTitle: "Fix bug", SessionName: "s1", SessionPath: "/remote/sessions/s1.jsonl"},
			{ID: "r-2", HostID: "box", Workspace: "~/web", SessionPath: "/remote/sessions/blank.jsonl", SessionReset: true},
			{ID: "", HostID: "box", Workspace: "~/skip"},
			{ID: "local-1", HostID: "box", Workspace: "~/dup"},
		},
		RemoteTabOrder: []string{"r-2", "r-1"},
		ActiveTab:      "r-1",
	}
	a.restoreRemoteTabShells(f)

	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if len(a.registry.Tabs) != 2 || a.registry.Tabs["r-1"] == nil || a.registry.Tabs["r-2"] == nil {
		t.Fatalf("restored shells = %+v", a.registry.Tabs)
	}
	for id, tab := range a.registry.Tabs {
		if tab.State != "disconnected" {
			t.Fatalf("shell %s state = %q, want disconnected", id, tab.State)
		}
		if tab.Client != nil || tab.Cancel != nil {
			t.Fatalf("shell %s connected during restore", id)
		}
	}
	if got := a.registry.Tabs["r-1"].TopicTitle; got != "Fix bug" {
		t.Fatalf("restored title = %q, want the persisted one", got)
	}
	if tab := a.registry.Tabs["r-1"]; tab.Session.NewSession || tab.Session.Name != "s1" || tab.Session.Path != "/remote/sessions/s1.jsonl" {
		t.Fatalf("restored session identity = %+v", tab.Session)
	}
	if tab := a.registry.Tabs["r-2"]; !tab.Session.NewSession || !tab.Session.Reset || tab.Session.Path != "/remote/sessions/blank.jsonl" {
		t.Fatalf("restored blank session identity = %+v", tab.Session)
	}
	if got := strings.Join(a.registry.Layout.Order, ","); got != "r-2,r-1" {
		t.Fatalf("restored remote order = %q, want r-2,r-1", got)
	}
	if a.registry.Layout.ActiveID != "" {
		t.Fatalf("remoteActiveTabID = %q, want local startup surface", a.registry.Layout.ActiveID)
	}
}

func TestRemoteTabBlankSessionPersistsResetState(t *testing.T) {
	tab := &remoteTab{
		Id: "blank", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"},
		Session: remoteTabSessionState{NewSession: true, Path: "/remote/sessions/blank.jsonl", Reset: true},
		Routing: remoteTabSessionRouting{CurrentPath: "/remote/sessions/blank.jsonl", Running: map[string]bool{}},
	}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{tab.Id: tab}, appstate.RemoteTabLayoutState{Order: []string{tab.Id}})
	entries, _, _, _ := a.remoteTabsFileEntries(nil)
	if len(entries) != 1 || !entries[0].SessionReset || entries[0].SessionPath != tab.Session.Path {
		t.Fatalf("persisted blank entry = %+v", entries)
	}
}

// TestActivateDisconnectedShellReconnects resumes the persisted session in
// the existing shell instead of replacing it with a blank conversation.
func TestActivateDisconnectedShellReconnects(t *testing.T) {
	fs := newFakeServe(t, "s3cret", []serveSessionEntry{{Name: "s1", Path: "/remote/sessions/s1.jsonl"}})
	kernel := &fakeRemoteKernel{
		statuses:    []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView:  RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL},
		ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{
		"shell-1": {Id: "shell-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "disconnected", Session: remoteTabSessionState{Name: "s1", Path: "/remote/sessions/s1.jsonl"}, HostLabel: "box", TopicTitle: "Prior chat"},
	}
	a.registry.Layout.Order = []string{"shell-1"}
	a.registry.Mu.Unlock()

	if err := a.SetActiveTab("shell-1"); err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, "shell-1", "ready")
	newCalled, resumePath, _ := fs.snapshot()
	if newCalled != 0 || resumePath != "/remote/sessions/s1.jsonl" {
		t.Fatalf("revive called new=%d resume=%q, want persisted s1", newCalled, resumePath)
	}
	a.registry.Mu.Lock()
	active := a.registry.Layout.ActiveID
	a.registry.Mu.Unlock()
	if active != "shell-1" {
		t.Fatalf("remoteActiveTabID = %q, want shell-1", active)
	}
}

func TestSetActiveRemoteTabPersistsAndUnknownKeepsSelection(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("HOME", home)
	a := newBareApp()
	seedLocalTab(a, "local-1")
	a.mu.Lock()
	a.activeTabID = "local-1"
	a.mu.Unlock()
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{
		"remote-1": {Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "ready"},
	}
	a.registry.Layout.Order = []string{"remote-1"}
	a.registry.Mu.Unlock()

	if err := a.SetActiveTab("remote-1"); err != nil {
		t.Fatal(err)
	}
	if got := readPersistedTabsFile(t).ActiveTab; got != "remote-1" {
		t.Fatalf("persisted active tab = %q, want remote-1", got)
	}
	if err := a.SetActiveTab("missing"); err == nil {
		t.Fatal("unknown tab activation succeeded")
	}
	a.registry.Mu.Lock()
	active := a.registry.Layout.ActiveID
	a.registry.Mu.Unlock()
	if active != "remote-1" {
		t.Fatalf("unknown activation cleared remote selection: %q", active)
	}
}

// 837 语义变更（原 TestSetActiveRemoteTabBlocksWhenCurrentSessionCannotPersist）：
// local→remote 切换的本地兜底快照同样移交后台单飞，持久化失败不再阻塞选择。
//
// 目录用 robustTempDir 而非 t.TempDir：837 后台化意味着测试断言通过时后台
// 单飞可能仍在向该目录重试写盘，裸 t.TempDir 的 RemoveAll 与后台写竞态会把
// 已全绿的测试染红（Windows 报「目录非空」——robustTempDir 注释里点名的
// main-v2 CI flake 同款）。
func TestSetActiveRemoteTabProceedsWhenCurrentSessionCannotPersist(t *testing.T) {
	path := filepath.Join(robustTempDir(t), "blocked.jsonl")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir blocked path: %v", err)
	}
	a, _ := appWithTab(t, path)
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{
		"remote-1": {Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "ready"},
	}
	a.registry.Layout.Order = []string{"remote-1"}
	a.registry.Mu.Unlock()

	if err := a.SetActiveTab("remote-1"); err != nil {
		t.Fatalf("SetActiveTab(remote) = %v, want selection to proceed while the flush retries in the background", err)
	}
	a.registry.Mu.Lock()
	active := a.registry.Layout.ActiveID
	a.registry.Mu.Unlock()
	if active != "remote-1" {
		t.Fatalf("remote active tab = %q, want remote-1", active)
	}
}

// 837 语义变更（原 TestSetActiveLocalTabKeepsRemoteSelectionWhenSessionCannotPersist）：
// remote→local 切换快照后台化（831① 起生效），持久化失败不再阻塞切换——
// remote 选择被清除、本地目标 tab 正常激活。目录用 robustTempDir，同因见
// TestSetActiveRemoteTabProceedsWhenCurrentSessionCannotPersist 注释。
func TestSetActiveLocalTabSwitchesWhenSessionCannotPersist(t *testing.T) {
	path := filepath.Join(robustTempDir(t), "blocked.jsonl")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir blocked path: %v", err)
	}
	a, _ := appWithTab(t, path)
	seedLocalTab(a, "target")
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{
		"remote-1": {Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "ready"},
	}
	a.registry.Layout.ActiveID = "remote-1"
	a.registry.Layout.Order = []string{"remote-1"}
	a.registry.Mu.Unlock()

	if err := a.SetActiveTab("target"); err != nil {
		t.Fatalf("SetActiveTab(local) = %v, want switch to proceed while the flush retries in the background", err)
	}
	a.registry.Mu.Lock()
	active := a.registry.Layout.ActiveID
	a.registry.Mu.Unlock()
	if active != "" {
		t.Fatalf("remote active tab = %q, want selection cleared by the local switch", active)
	}
	if a.activeTabID != "target" {
		t.Fatalf("local active tab = %q, want target", a.activeTabID)
	}
}

// 837 后语义澄清（原名保持）：切换兜底快照（snapshotActiveLocalBeforeRemote）
// 已移交后台单飞，但 OpenRemoteProjectTab 在 one-surface 策略下还会经
// keepOnlyRemoteVisibleTab 对将被 prune/detach 的本地 tab 做 pre-destroy 落盘
// （关闭后永无快照机会，正确性必需，不后台化）。本地会话无法持久化时打开仍
// 被该屏障阻塞，结构变更不发生。
func TestOpenRemoteProjectTabBlocksBeforeMutationWhenLocalSessionCannotPersist(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("HOME", home)
	seedBridgeTestHost(t, "box")
	path := filepath.Join(t.TempDir(), "blocked.jsonl")
	if err := os.Mkdir(path, 0o755); err != nil {
		t.Fatalf("mkdir blocked path: %v", err)
	}
	a, _ := appWithTab(t, path)

	_, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true})
	if err == nil || !strings.Contains(err.Error(), "save current session before switching tabs") {
		t.Fatalf("OpenRemoteProjectTab error = %v, want persistence failure", err)
	}
	a.registry.Mu.Lock()
	remoteCount := len(a.registry.Tabs)
	a.registry.Mu.Unlock()
	if remoteCount != 0 {
		t.Fatalf("remote tab count = %d, want no mutation after failed save", remoteCount)
	}
}

// TestOpenRemoteProjectTabRevivesShell: the tree-group path (ensure-open)
// reconnects a disconnected shell in place instead of only activating it.
func TestOpenRemoteProjectTabRevivesShell(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	kernel := &fakeRemoteKernel{
		statuses:    []RemoteConnectionStatusView{{HostID: "box", State: "connected"}},
		ensureView:  RemoteServerView{HostID: "box", State: "ready", LocalURL: fs.server.URL},
		ensureToken: "s3cret",
	}
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{
		"shell-1": {Id: "shell-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "disconnected", Session: remoteTabSessionState{NewSession: true}, HostLabel: "box", TopicTitle: "app"},
	}
	a.registry.Layout.Order = []string{"shell-1"}
	a.registry.Mu.Unlock()

	meta, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true})
	if err != nil {
		t.Fatal(err)
	}
	if meta.ID != "shell-1" {
		t.Fatalf("revived tab id = %q, want the shell id shell-1", meta.ID)
	}
	waitForTabState(t, a, "shell-1", "ready")
}

func TestOpenRemoteProjectTabAppliesSingleSurfacePolicy(t *testing.T) {
	fs := newFakeServe(t, "s3cret", nil)
	kernel := &fakeRemoteKernel{statuses: []RemoteConnectionStatusView{{HostID: "box", State: "connected"}, {HostID: "box-two", State: "connected"}}, ensureView: RemoteServerView{State: "ready", LocalURL: fs.server.URL}, ensureToken: "s3cret"}
	seedBridgeTestHost(t, "box")
	if err := editUserConfig(func(c *config.Config) error {
		if err := c.SetDesktopLayoutStyle("workbench"); err != nil {
			return err
		}
		return c.UpsertRemoteHost(config.RemoteHostEntry{Name: "box-two", Host: "127.0.0.1", Port: 22, User: "dev"})
	}); err != nil {
		t.Fatal(err)
	}
	a := newBareApp()
	a.remoteRuntime = kernel
	cleanupRemoteTabPumps(t, a)
	seedLocalTab(a, "local")
	a.mu.Lock()
	a.activeTabID = "local"
	a.mu.Unlock()

	first, err := a.OpenRemoteProjectTab("box", "~/app", RemoteTabOpenOptions{NewSession: true})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, first.ID, "ready")
	second, err := a.OpenRemoteProjectTab("box-two", "~/other", RemoteTabOpenOptions{NewSession: true})
	if err != nil {
		t.Fatal(err)
	}
	waitForTabState(t, a, second.ID, "ready")

	tabs := a.ListTabs()
	if len(tabs) != 1 || tabs[0].ID != second.ID || !tabs[0].Active {
		t.Fatalf("single-surface tabs = %+v, want only active remote %q", tabs, second.ID)
	}
	a.mu.RLock()
	localCount := len(a.tabs)
	a.mu.RUnlock()
	a.registry.Mu.Lock()
	remoteCount := len(a.registry.Tabs)
	a.registry.Mu.Unlock()
	if localCount != 0 || remoteCount != 1 {
		t.Fatalf("single-surface registry counts local=%d remote=%d", localCount, remoteCount)
	}
	if err := a.CloseRemoteTab(second.ID); err == nil || !strings.Contains(err.Error(), "cannot close the last tab") {
		t.Fatalf("close final remote surface error = %v", err)
	}
	a.registry.Mu.Lock()
	_, stillVisible := a.registry.Tabs[second.ID]
	a.registry.Mu.Unlock()
	if !stillVisible {
		t.Fatal("failed final-surface close removed the remote tab")
	}
}

// TestReorderTabsMixedPersistsBothOrders: the full strip order partitions into
// local and remote orders; both persist; unknown remote ids reject the whole
// reorder without mutating either side.
func TestReorderTabsMixedPersistsBothOrders(t *testing.T) {
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	seedLocalTab(a, "l1")
	seedLocalTab(a, "l2")
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{"r1": {Id: "r1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}}}
	a.registry.Layout.Order = []string{"r1"}
	a.registry.Mu.Unlock()

	if err := a.ReorderTabs([]string{"r1", "l2", "l1"}); err != nil {
		t.Fatal(err)
	}
	a.mu.RLock()
	order := append([]string(nil), a.tabOrder...)
	a.mu.RUnlock()
	if len(order) != 2 || order[0] != "l2" || order[1] != "l1" {
		t.Fatalf("local order = %v, want [l2 l1]", order)
	}
	f := readPersistedTabsFile(t)
	if len(f.RemoteTabOrder) != 1 || f.RemoteTabOrder[0] != "r1" {
		t.Fatalf("persisted remote order = %v, want [r1]", f.RemoteTabOrder)
	}
	if got := strings.Join(f.TabOrder, ","); got != "r1,l2,l1" {
		t.Fatalf("persisted mixed strip order = %q, want r1,l2,l1", got)
	}

	if err := a.ReorderTabs([]string{"l1", "l2", "ghost"}); err == nil {
		t.Fatal("reorder accepted an unknown remote id")
	}
	a.mu.RLock()
	order = append([]string(nil), a.tabOrder...)
	a.mu.RUnlock()
	if len(order) != 2 || order[0] != "l2" || order[1] != "l1" {
		t.Fatalf("local order after rejected reorder = %v, want unchanged [l2 l1]", order)
	}
}

func TestReconcileTabStripOrderPreservesMixedOrderAndRepairsMembership(t *testing.T) {
	got := reconcileTabStripOrder(
		[]string{"remote-1", "gone", "local-2", "remote-1"},
		[]string{"local-1", "local-2"},
		[]string{"remote-1", "remote-2"},
	)
	if joined := strings.Join(got, ","); joined != "remote-1,local-2,local-1,remote-2" {
		t.Fatalf("reconciled strip order = %q", joined)
	}
}

func TestRemoteTabMetasMarksOnlySelectedTabActive(t *testing.T) {
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {
			Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/one"},
			Runtime: desktopremote.TabRuntimeState{
				Running: true, TurnStartedAt: 123, PendingPrompt: true,
				BackgroundJobs: 2, CancelRequested: true, Cancellable: true,
			},
		},
		"remote-2": {Id: "remote-2", Ref: RemoteTabRef{HostID: "box", Workspace: "~/two"}},
	}, appstate.RemoteTabLayoutState{
		Order:      []string{"remote-1", "remote-2"},
		ActiveID:   "remote-2",
		StripOrder: []string{"remote-1", "local-1", "remote-2"},
	})
	metas, active, order := a.registry.TabMetas([]string{"local-1"})
	if active != "remote-2" || strings.Join(order, ",") != "remote-1,local-1,remote-2" {
		t.Fatalf("active/order = %q / %v", active, order)
	}
	for _, meta := range metas {
		if meta.Active != (meta.ID == "remote-2") {
			t.Fatalf("meta %s active = %v", meta.ID, meta.Active)
		}
		if meta.ID == "remote-1" && (!meta.Running || meta.TurnStartedAt != 123 || !meta.PendingPrompt || meta.BackgroundJobs != 2 || !meta.CancelRequested || !meta.Cancellable) {
			t.Fatalf("inactive remote runtime meta = %+v", meta)
		}
	}
}

func TestCloseFinalLocalTabAllowsRemainingRemoteSurface(t *testing.T) {
	a := newBareApp()
	seedLocalTab(a, "local")
	a.registry.Tabs = map[string]*remoteTab{
		"remote": {Id: "remote", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "disconnected"},
	}
	a.registry.Layout.Order = []string{"remote"}
	a.registry.Layout.StripOrder = []string{"local", "remote"}
	a.registry.Layout.ActiveID = "remote"
	if err := a.CloseTab("local"); err != nil {
		t.Fatalf("CloseTab(local) with remote survivor: %v", err)
	}
	a.mu.RLock()
	localCount := len(a.tabs)
	a.mu.RUnlock()
	if localCount != 0 {
		t.Fatalf("local tab count = %d, want 0", localCount)
	}
	if tabs := a.ListTabs(); len(tabs) != 1 || tabs[0].ID != "remote" || !tabs[0].Active {
		t.Fatalf("remaining surfaces = %+v, want active remote", tabs)
	}
}

func TestRemoteStatusRefreshPublishesInactiveRuntimeMeta(t *testing.T) {
	client := &http.Client{}
	log := &eventLog{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {Id: "remote-1", Ref: RemoteTabRef{HostID: "box", Workspace: "~/one"}, Client: client, Gen: 4},
		"remote-2": {Id: "remote-2", Ref: RemoteTabRef{HostID: "box", Workspace: "~/two"}},
	}, appstate.RemoteTabLayoutState{ActiveID: "remote-2"})
	a.remoteEventHook = log.add
	statusSeq := a.registry.ReserveTabStatusSequence("remote-1", client, 4)
	a.recordRemoteTabSessionStatus("remote-1", client, 4, statusSeq, json.RawMessage(`{"running":true,"pendingPrompt":true,"backgroundJobs":3,"cancelRequested":true,"cancellable":true}`))
	metas, _, _ := a.registry.TabMetas(nil)
	var got TabMeta
	for _, meta := range metas {
		if meta.ID == "remote-1" {
			got = meta
		}
	}
	if got.Active || !got.Running || !got.PendingPrompt || got.BackgroundJobs != 3 || !got.CancelRequested || !got.Cancellable || got.TurnStartedAt <= 0 {
		t.Fatalf("inactive status projection = %+v", got)
	}
	if log.count("remote-tab:updated ") != 1 {
		t.Fatalf("runtime status update events = %v", log.recorded())
	}
}

func TestRemoteStatusRefreshRejectsOutOfOrderSnapshot(t *testing.T) {
	client := &http.Client{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {Id: "remote-1", Client: client, Gen: 4},
	})
	older := a.registry.ReserveTabStatusSequence("remote-1", client, 4)
	newer := a.registry.ReserveTabStatusSequence("remote-1", client, 4)
	a.recordRemoteTabSessionStatus("remote-1", client, 4, newer, json.RawMessage(`{"running":false,"pendingPrompt":false}`))
	a.recordRemoteTabSessionStatus("remote-1", client, 4, older, json.RawMessage(`{"running":true,"pendingPrompt":true}`))
	a.registry.Mu.Lock()
	runtime := a.registry.Tabs["remote-1"].Runtime
	a.registry.Mu.Unlock()
	if runtime.Running || runtime.PendingPrompt {
		t.Fatalf("older status overwrote newer settled state: %+v", runtime)
	}
}

// TestRemoteTabStatusSupersededRaceReturnsSentinel: when an SSE-derived frame
// advances the tab revision while a /status poll is in flight, RemoteTabStatus
// must fail with the superseded sentinel — a benign stale snapshot, distinct
// from transport failures — instead of an opaque error that surfaces as a
// crash report.
func TestRemoteTabStatusSupersededRaceReturnsSentinel(t *testing.T) {
	client := &http.Client{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {Id: "remote-1", Client: client, Gen: 4, State: "ready"},
	})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// The serve streams a turn_started between reservation and recording:
		// the frame handler advances the revision mid-poll.
		a.registry.ReserveTabStatusSequence("remote-1", client, 4)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"running":false,"pendingPrompt":false}`))
	}))
	t.Cleanup(server.Close)
	a.registry.Mu.Lock()
	a.registry.Tabs["remote-1"].Base = server.URL
	a.registry.Mu.Unlock()

	_, err := a.RemoteTabStatus("remote-1")
	if err == nil {
		t.Fatal("superseded status poll returned nil error")
	}
	if !errors.Is(err, errRemoteTabStatusSuperseded) {
		t.Fatalf("superseded race error = %v, want errRemoteTabStatusSuperseded", err)
	}
	if want := `remote tab "remote-1" status was superseded by newer runtime state`; err.Error() != want {
		t.Fatalf("superseded race message = %q, want %q", err.Error(), want)
	}
}

func TestRemoteStatusRefreshRejectsSnapshotOlderThanTurnDone(t *testing.T) {
	client := &http.Client{}
	a := newAppWithRemoteRegistry(map[string]*remoteTab{
		"remote-1": {Id: "remote-1", Client: client, Gen: 4, Runtime: desktopremote.TabRuntimeState{Running: true}},
	})
	stale := a.registry.ReserveTabStatusSequence("remote-1", client, 4)
	a.registry.CompleteRemoteTabTurn("remote-1", 4)
	a.recordRemoteTabSessionStatus("remote-1", client, 4, stale, json.RawMessage(`{"running":true,"pendingPrompt":true}`))
	a.registry.Mu.Lock()
	runtime := a.registry.Tabs["remote-1"].Runtime
	a.registry.Mu.Unlock()
	if runtime.Running || runtime.PendingPrompt {
		t.Fatalf("pre-turn_done status revived settled runtime: %+v", runtime)
	}
}

// TestSingleSurfaceTabsFileCollapsesRemote: the workbench layout (the only
// single-surface layout since tl1450 retired creation) keeps exactly one
// surface across local and remote tabs, preferring the active one.
func TestSingleSurfaceTabsFileCollapsesRemote(t *testing.T) {
	f := desktopTabsFile{
		Tabs:       []desktopTabEntry{{ID: "l1"}, {ID: "l2"}},
		RemoteTabs: []desktopRemoteTabEntry{{ID: "r1", HostID: "h", Workspace: "~/a"}, {ID: "r2", HostID: "h", Workspace: "~/b"}},
		ActiveTab:  "r1",
	}
	out := singleSurfaceTabsFile(f)
	if len(out.Tabs) != 0 || len(out.RemoteTabs) != 1 || out.RemoteTabs[0].ID != "r1" {
		t.Fatalf("single-surface collapse = %+v", out)
	}
	if out.ActiveTab != "r1" {
		t.Fatalf("collapsed ActiveTab = %q, want the remote r1", out.ActiveTab)
	}
}

func TestSingleSurfaceTabsFilePrefersActiveLocalOverRemote(t *testing.T) {
	f := desktopTabsFile{
		Tabs:       []desktopTabEntry{{ID: "l1"}, {ID: "l2"}},
		RemoteTabs: []desktopRemoteTabEntry{{ID: "r1", HostID: "h", Workspace: "~/a"}},
		ActiveTab:  "l2",
	}
	out := singleSurfaceTabsFile(f)
	if len(out.Tabs) != 1 || out.Tabs[0].ID != "l2" || len(out.RemoteTabs) != 0 || out.ActiveTab != "l2" {
		t.Fatalf("single-surface local collapse = %+v", out)
	}
}

// TestSuspendSkipsDisconnectedShells: host status transitions never flip a
// restored shell into a runtime state.
func TestSuspendSkipsDisconnectedShells(t *testing.T) {
	a := newBareApp()
	a.registry.Mu.Lock()
	a.registry.Tabs = map[string]*remoteTab{
		"shell": {Id: "shell", Ref: RemoteTabRef{HostID: "box", Workspace: "~/app"}, State: "disconnected"},
		"live":  {Id: "live", Ref: RemoteTabRef{HostID: "box", Workspace: "~/web"}, State: "ready"},
	}
	a.registry.Mu.Unlock()
	a.suspendRemoteTabPumps("box", "reconnecting", "")
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if a.registry.Tabs["shell"].State != "disconnected" {
		t.Fatalf("shell state = %q, want disconnected", a.registry.Tabs["shell"].State)
	}
	if a.registry.Tabs["live"].State != "reconnecting" {
		t.Fatalf("live state = %q, want reconnecting", a.registry.Tabs["live"].State)
	}
}

// TestTabsFileWithoutRemoteTabsKeepsLegacyShape: with no remote tabs open the
// persisted file carries no remote keys, so local-only usage stays
// byte-compatible with the pre-remote format.
func TestTabsFileWithoutRemoteTabsKeepsLegacyShape(t *testing.T) {
	seedBridgeTestHost(t, "box")
	a := newBareApp()
	seedLocalTab(a, "l1")
	a.mu.Lock()
	a.activeTabID = "l1"
	a.mu.Unlock()
	a.saveTabsFromRemote()
	data, err := os.ReadFile(filepath.Join(config.ReasonixHomeDir(), tabsFileName))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "remoteTabs") || strings.Contains(string(data), "remoteTabOrder") {
		t.Fatalf("tabs file mentions remote keys with none open:\n%s", data)
	}
}
