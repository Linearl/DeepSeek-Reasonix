package desktopremote

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/tabcore"
)

// frame_publish.go — tl2083 波3 批4：frame 发布/路由链自 main（binds_remote.go）
// 迁入。main 侧能力经 Hooks 回壳：权威状态探测（RemoteTabStatusProbe）、标题
// 刷新（RefreshRemoteTabTitle）、panic 归集（PanicSink）；事件恒经 OnRemoteEvent
// hook 回 main（W2 判据：包内不得自建事件通道）。

func (r *Registry) PublishRemoteTabFrame(tabID string, gen uint64, sessionPath, kind string, frame json.RawMessage) bool {
	return r.PublishRemoteTabFrameForRoute(tabID, nil, nil, gen, sessionPath, false, kind, frame)
}

// PublishRemoteTabFrameForRoute holds the tab's route/event boundary from the
// final route validation through frontend publication. A concurrent adoption
// therefore publishes its barrier wholly before or after the validated frame.
func (r *Registry) PublishRemoteTabFrameForRoute(tabID string, expectedTab *Tab, expectedClient *http.Client, gen uint64, sessionPath string, requireRehydrating bool, kind string, frame json.RawMessage) bool {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	r.Mu.Unlock()
	if tab == nil {
		return false
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	return r.PublishRemoteTabFrameForRouteLocked(tabID, tab, expectedTab, expectedClient, gen, sessionPath, requireRehydrating, kind, frame)
}

// publishRemoteTabFrameForRouteLocked publishes while tab.RouteEventMu is held.
// PublishRemoteTabFrameForRouteLocked publishes while tab.RouteEventMu is held (main
// resume-ready drain calls it across the lock boundary until that chain
// migrates in its own batch).
func (r *Registry) PublishRemoteTabFrameForRouteLocked(tabID string, tab, expectedTab *Tab, expectedClient *http.Client, gen uint64, sessionPath string, requireRehydrating bool, kind string, frame json.RawMessage) bool {
	r.Mu.Lock()
	current := r.Tabs[tabID]
	valid := current == tab && current.Gen == gen &&
		(expectedTab == nil || current == expectedTab) &&
		(expectedClient == nil || current.Client == expectedClient) &&
		(sessionPath == "" || current.Routing.CurrentPath == sessionPath) &&
		(!requireRehydrating || current.Routing.RehydratingPath == sessionPath)
	r.Mu.Unlock()
	if !valid {
		return false
	}
	refreshRuntime := false
	switch kind {
	case "turn_started":
		r.RecordRemoteTabTurnStarted(tabID, gen, frame)
		refreshRuntime = true
	case "approval_request", "ask_request":
		r.CacheRemotePendingEvent(tabID, gen, kind, frame)
		refreshRuntime = true
	case "extension_surface":
		refreshRuntime = r.CacheRemotePendingExtensionForm(tabID, gen, frame)
	case "turn_done":
		r.CompleteRemoteTabTurn(tabID, gen)
	case "prompt_closed":
		// 任务536: the prompt is gone backend-side (cancel/timeout/refusal), so
		// the cached panel frame must not survive a reconnect replay — a remote
		// tab would otherwise re-show a dead ask/approval panel whose every
		// submission is refused with "prompt is not pending".
		r.ExpireRemotePendingPromptEvent(tabID, gen, frame)
	}
	r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:event", tabID), frame)
	if refreshRuntime {
		procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabRuntimeStatus", func() { _, _ = r.remoteTabStatus(tabID) }, r.hooks.PanicSink)
	}
	if kind == "turn_done" {
		// Capture the durable session name immediately, closing the window
		// where a replacement Serve could otherwise lose a just-finished
		// conversation before the slower generated-title refresh runs.
		procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabTitle", func() {
			_, _ = r.remoteTabStatus(tabID)
			// The serve generates the session title from the finished
			// conversation; pick it up shortly after the turn settles.
			time.Sleep(1500 * time.Millisecond)
			r.refreshRemoteTabTitle(tabID)
		}, r.hooks.PanicSink)
	}
	return true
}

// RouteRemoteTabFrame tracks background runtime without leaking its frames
// into the foreground reducer. Untagged frames remain legacy-compatible.
func (r *Registry) RouteRemoteTabFrame(tabID string, gen uint64, sessionPath, kind string) bool {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		r.Mu.Unlock()
		return false
	}
	if tab.Routing.Running == nil {
		tab.Routing.Running = map[string]bool{}
	}
	changed := false
	if sessionPath != "" {
		switch kind {
		case "turn_started":
			tab.Routing.Revision++
			changed = !tab.Routing.Running[sessionPath]
			tab.Routing.Running[sessionPath] = true
		case "turn_done":
			tab.Routing.Revision++
			changed = tab.Routing.Running[sessionPath]
			tab.Routing.Running[sessionPath] = false
		}
	}
	foreground := sessionPath == "" || tab.Routing.CurrentPath != "" && sessionPath == tab.Routing.CurrentPath
	_, knownBackground := tab.Routing.Running[sessionPath]
	// A detached turn can finish while background jobs remain. Its later notice
	// makes /sessions authoritative again, so refresh project-tree rows without
	// forwarding that background notice to the foreground reducer.
	backgroundChanged := !foreground && (changed || kind == "turn_done" || kind == "notice" && knownBackground)
	meta := RemoteTabMetaLocked(tab)
	r.Mu.Unlock()
	if backgroundChanged {
		r.emitRemoteEvent("remote-tab:updated", meta)
	}
	return foreground
}

// AdoptRemoteTabFrameCurrent consumes Serve's publication-time foreground
// marker. Unlike the running cache, this marker follows switches initiated by
// other HTTP clients and slash/recovery path changes while a tab stays open.
func (r *Registry) AdoptRemoteTabFrameCurrent(tabID string, gen uint64, sessionPath string, reset bool) {
	if sessionPath == "" {
		return
	}
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	r.Mu.Unlock()
	if tab == nil {
		return
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	resetTitle := ""
	if reset {
		resetTitle = r.localizedDefaultTopicTitle()
	}
	r.Mu.Lock()
	current := r.Tabs[tabID]
	if current != tab || current.Gen != gen {
		r.Mu.Unlock()
		return
	}
	// A spectator watches the session it explicitly selected; the serve's
	// foreground keeps emitting current markers for other sessions, and
	// adopting one silently re-routes the tab while the spectator banner
	// (takenOver) stays pinned to the old session — reclaim and submit then
	// target a session the tab is not displaying.
	if sessionPath != current.Routing.CurrentPath && current.Session.TakenOver {
		r.Mu.Unlock()
		return
	}
	if !AdoptTabSessionPathLocked(current, sessionPath) {
		r.Mu.Unlock()
		return
	}
	if reset {
		current.Session.Name = ""
		current.Session.NewSession = true
		current.Session.Reset = true
		current.TopicTitle = resetTitle
	} else {
		// The routing marker has no title. Stop displaying the previous
		// session's title while the authoritative /sessions row is fetched.
		current.TopicTitle = RemoteWorkspaceName(current.Ref.Workspace)
	}
	meta := RemoteTabMetaLocked(current)
	ready := current.State == "ready"
	r.Mu.Unlock()
	r.emitRemoteEvent("remote-tab:updated", meta)
	if !reset {
		procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabAdoptedTitle", func() { r.refreshRemoteTabTitle(tabID) }, r.hooks.PanicSink)
	}
	if ready {
		// The frontend treats ready -> ready as a new surface generation. Emit it
		// before the triggering frame is forwarded so that frame is buffered until
		// the newly current session snapshot replaces the old transcript.
		r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "ready"})
	}
}

// ReconcileRemoteTabFramePath distinguishes a possible foreground recovery or
// slash-command rotation from a path already observed as background work.
func (r *Registry) ReconcileRemoteTabFramePath(tabID string, gen uint64, sessionPath string) bool {
	if _, err := r.remoteTabStatus(tabID); err != nil {
		return false
	}
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		r.Mu.Unlock()
		return false
	}
	if tab.Routing.CurrentPath == sessionPath {
		r.Mu.Unlock()
		return true
	}
	// The authoritative status confirmed another foreground path. Remember
	// this tag as background so a lossy detached stream does not synchronously
	// fetch /status for every later token or notice from the same session.
	if tab.Routing.Running == nil {
		tab.Routing.Running = map[string]bool{}
	}
	var refresh *tabcore.TabMeta
	if _, known := tab.Routing.Running[sessionPath]; !known {
		tab.Routing.Running[sessionPath] = false
		tab.Routing.Revision++
		meta := RemoteTabMetaLocked(tab)
		refresh = &meta
	}
	r.Mu.Unlock()
	if refresh != nil {
		r.emitRemoteEvent("remote-tab:updated", *refresh)
	}
	return false
}

func (r *Registry) RouteRemoteTabFrameReconciled(tabID string, gen uint64, sessionPath, kind string) bool {
	pathUnknown := r.TabFramePathUnknown(tabID, gen, sessionPath, kind)
	if r.RouteRemoteTabFrame(tabID, gen, sessionPath, kind) {
		return true
	}
	return pathUnknown && r.ReconcileRemoteTabFramePath(tabID, gen, sessionPath) &&
		r.RouteRemoteTabFrame(tabID, gen, sessionPath, kind)
}

func (r *Registry) RouteRemoteTabWireFrame(tabID string, gen uint64, sessionPath, kind string, current, reset bool) bool {
	if current {
		r.AdoptRemoteTabFrameCurrent(tabID, gen, sessionPath, reset)
	}
	return r.RouteRemoteTabFrameReconciled(tabID, gen, sessionPath, kind)
}
