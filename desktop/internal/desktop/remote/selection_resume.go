package desktopremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
)

// selection_resume.go — tl2083 波3 批7：选区提交与 resume 链自 main
// （binds_remote.go）迁入。跨注册表激活互斥（App.tabSelectionMu，本地 tabs
// 域）经 TabSelectionAcquire/Release hook 回壳；内核重附（reattach，
// EnsureServer 耦合）留 main，泵亡路径经既有 ReattachTab hook 回壳。

// ApplyPendingTabOpenSelection commits only the newest deferred intent once
// the shell reaches ready, then uses the normal transition path.
func (r *Registry) ApplyPendingTabOpenSelection(tabID string) {
	r.tabSelectionAcquire()
	defer r.tabSelectionRelease()
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	r.Mu.Unlock()
	if tab == nil {
		return
	}
	tab.RouteEventMu.Lock()
	r.Mu.Lock()
	current := r.Tabs[tabID]
	if current != tab || current.State != "ready" || current.PendingSelection == nil || !current.PendingSelection.Deferred {
		r.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return
	}
	selection := current.PendingSelection
	current.PendingSelection = nil
	if selection.Revision == 0 {
		current.SelectionRevision++
		selection.Revision = current.SelectionRevision
	} else if current.SelectionRevision != selection.Revision {
		r.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return
	}
	if selection.NewSession {
		// Recheck the authoritative state at application time. The tab may have
		// earned content while the shell was reconnecting, so reuseBlank from
		// registration is only a snapshot and cannot discard this newer intent.
		reuseCurrentBlank := current.Session.Reset
		r.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		if reuseCurrentBlank {
			return
		}
		if err := r.RotateTabSession(tabID, "/new"); err != nil {
			r.EmitRemoteTabState(tabID, "ready", err.Error())
		}
		return
	}
	previous := selection.Previous
	identityChanged := !selection.IdentityCommitted
	if previous == nil {
		previous = &TabOpenSelection{
			Session: current.Session, TopicTitle: current.TopicTitle,
			CurrentPath: current.Routing.CurrentPath,
			Pending:     CloneRemotePendingEvents(current.PendingEvents), Runtime: current.Runtime,
			Revision: selection.Revision,
		}
	}
	if identityChanged {
		current.Session.NewSession = false
		current.Session.Name = selection.Name
		current.Session.Path = selection.Path
		if selection.Title != "" {
			current.TopicTitle = selection.Title
		}
		if selection.Path != "" {
			CommitTabAttachRoute(current, selection.Path, false)
		}
	}
	selection.Deferred = false
	selection.IdentityCommitted = true
	selection.Previous = previous
	current.PendingSelection = selection
	current.Err = ""
	meta := RemoteTabMetaLocked(current)
	r.Mu.Unlock()
	tab.RouteEventMu.Unlock()

	if identityChanged {
		r.emitRemoteEvent("remote-tab:updated", meta)
		r.saveTabsFromRemote()
	}
	r.ResumeTabOpenAsync(tabID, selection.Name, selection.Path, selection.Title, previous)
}

// ResumeTabOpenAsync defers the resume until the tab's selection lock is
// free, then reconciles the deferred open selection afterwards.
func (r *Registry) ResumeTabOpenAsync(tabID, name, sessionPath, sessionTitle string, selection *TabOpenSelection) {
	revision := uint64(0)
	if selection != nil {
		if selection.Revision == 0 {
			r.Mu.Lock()
			if current := r.Tabs[tabID]; current != nil {
				selection.Revision = current.SelectionRevision
			}
			r.Mu.Unlock()
		}
		revision = selection.Revision
	}
	procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabResume", func() {
		r.Mu.Lock()
		tab := r.Tabs[tabID]
		r.Mu.Unlock()
		if tab == nil {
			return
		}
		func() {
			tab.SelectionMu.Lock()
			defer tab.SelectionMu.Unlock()
			r.ResumeTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle, revision, selection)
		}()
		r.ApplyPendingTabOpenSelection(tabID)
	}, r.hooks.PanicSink)
}

// ResumeTabSessionPathForOpenSelection switches a ready tab to the requested
// session. A connecting/reconnecting tab defers the selection; a missing
// session or failed /resume restores the preflight identity. The bool reports
// whether the request was fully handled (false = the caller surfaces the
// restored failure state).
func (r *Registry) ResumeTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle string, selectionRevision uint64, previous *TabOpenSelection) bool {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	r.Mu.Unlock()
	if tab == nil {
		return true
	}
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()
	r.Mu.Lock()
	if r.Tabs[tabID] != tab || (selectionRevision != 0 && tab.SelectionRevision != selectionRevision) {
		r.Mu.Unlock()
		return true
	}
	if tab.Client == nil || tab.State != "ready" {
		if tab.State == "connecting" || tab.State == "reconnecting" {
			// Always defer the selection while connecting: the first click
			// after a fresh desktop start has selectionRevision 0, which
			// previously fell through to "return false" — the user's click
			// was silently dropped because the SSH tunnel wasn't ready yet.
			RequeueTabOpenSelectionLocked(tab, &TabPendingOpenSelection{
				Name: strings.TrimSpace(name), Path: strings.TrimSpace(sessionPath), Title: strings.TrimSpace(sessionTitle),
				Revision: selectionRevision, Deferred: true, IdentityCommitted: true, Previous: previous,
			})
			r.Mu.Unlock()
			return true
		}
		r.Mu.Unlock()
		return false
	}
	ConsumeQueuedTabOpenSelectionLocked(tab, selectionRevision)
	client, base, gen := tab.Client, tab.Base, tab.Gen
	failureRoute := TabProvisionalResume{
		TargetPath: tab.Routing.CurrentPath, PathRevision: tab.Routing.PathRevision,
		SelectionRevision: tab.SelectionRevision, PreviousSelection: previous,
	}
	r.Mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var target ServeSessionEntry
	if sessionPath != "" {
		target = ServeSessionEntry{Name: strings.TrimSpace(name), Path: strings.TrimSpace(sessionPath), Title: strings.TrimSpace(sessionTitle)}
	} else {
		entries, err := ServeSessions(ctx, client, base)
		if err != nil {
			return r.CompleteTabResumeFailure(tabID, tab, client, gen, failureRoute, fmt.Sprintf("Could not open remote session %q: %v", name, err))
		}
		for _, entry := range entries {
			if entry.Name == name {
				target = entry
				break
			}
		}
	}
	if target.Path != "" {
		body, _ := json.Marshal(map[string]string{"path": target.Path})
		// /resume may reattach a controller already producing frames. Route them
		// before the request returns so the all-session pump does not discard its
		// handoff output or prompt replay as background work.
		route := r.BeginTabProvisionalResume(tabID, tab, client, gen, target.Path)
		route.PreviousSelection = previous
		mountedPath, err := ServePostSessionPath(ctx, client, ServeURL(base, "/resume"), body)
		if err != nil {
			var statusErr *ServeHTTPStatusError
			if errors.As(err, &statusErr) {
				message := err.Error()
				if RemoteSessionTransitionBusy(err) {
					message = "Finish the current turn before switching sessions."
				}
				return r.CompleteTabResumeFailure(tabID, tab, client, gen, route, message)
			}
			// A transport failure is ambiguous: Serve may have committed the
			// resume before the tunnel lost its response. Query its current route
			// before deciding whether to commit or restore local state.
			reconcileCtx, reconcileCancel := context.WithTimeout(context.Background(), 3*time.Second)
			current, reconcileErr := ServeCurrentSession(reconcileCtx, client, base)
			reconcileCancel()
			if reconcileErr != nil || current.Path == "" {
				// Do not publish either transcript from an unconfirmed generation.
				// A fresh attach resolves Serve's current session before ready.
				if startRetry := r.ReconnectRemoteTabGeneration(tabID, gen); startRetry {
					procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabResumeReattach", func() { r.reattachTab(tabID) }, r.hooks.PanicSink)
				}
				return true
			}
			if current.Path != target.Path {
				return r.ReconcileTabRejectedResume(tabID, tab, client, gen, route, current, err)
			}
			if target.Name == "" {
				target.Name = current.Name
			}
			if target.Title == "" {
				target.Title = current.Title
			}
			target.Running = target.Running || current.Running
			target.TakenOver = current.TakenOver
		} else {
			target.TakenOver = strings.TrimSpace(mountedPath) != ""
		}
		title := strings.TrimSpace(target.Title)
		if title == "" {
			title = name
		}
		if !r.CommitAndPublishTabResume(tabID, tab, client, gen, route, target, title) {
			// A newer route won the publication fence; never restore the older
			// selection over it. The spectator pin was for the losing route —
			// drop it so the winning session renders as foreground.
			r.ClearTabSpectator(tabID, gen)
			return true
		}
		procutil.GoRemoteTabSafe(&r.Tasks, "remoteTabResumeStatus", func() { _, _ = r.remoteTabStatus(tabID) }, r.hooks.PanicSink)
		return true
	}
	return r.CompleteTabResumeFailure(tabID, tab, client, gen, failureRoute, fmt.Sprintf("remote session %q not found", name))
}

// CompleteTabResumeFailure is one publication transaction: observers of its
// error must already see the restored identity. The route fence also prevents
// a newer selection or authoritative frame from being overwritten by the old
// failure.
func (r *Registry) CompleteTabResumeFailure(tabID string, tab *Tab, client *http.Client, gen uint64, route TabProvisionalResume, message string) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	current := r.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.SelectionRevision != route.SelectionRevision || current.Routing.CurrentPath != route.TargetPath ||
		route.Active && (current.Routing.RehydratingPath != route.TargetPath || current.Routing.PathRevision != route.PathRevision+1) ||
		!route.Active && current.Routing.PathRevision != route.PathRevision ||
		route.PreviousSelection != nil && current.SelectionRevision != route.PreviousSelection.Revision {
		r.Mu.Unlock()
		return true
	}
	if route.PreviousSelection != nil {
		RestoreTabOpenSelectionLocked(current, route.PreviousSelection)
	} else if route.Active {
		RestoreTabProvisionalRouteLocked(current, route)
	}
	current.Err = message
	meta := RemoteTabMetaLocked(current)
	r.Mu.Unlock()
	if route.PreviousSelection != nil {
		r.emitRemoteEvent("remote-tab:updated", meta)
		r.saveTabsFromRemote()
	}
	r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", tabID), RemoteTabStateView{State: "ready", Error: message})
	return false
}

// ReconcileTabRejectedResume installs the route Serve reports after an
// ambiguous transport failure. The common unchanged case restores the exact
// preflight snapshot; an externally changed route drops controller-local state
// and publishes the authoritative identity behind a new ready barrier. It
// commits rejection and any pre-open restoration before publishing its error.
func (r *Registry) ReconcileTabRejectedResume(tabID string, tab *Tab, client *http.Client, gen uint64, route TabProvisionalResume, authoritative ServeSessionEntry, resumeErr error) bool {
	authoritative.Path = strings.TrimSpace(authoritative.Path)
	if authoritative.Path == route.PreviousPath || route.PreviousSelection != nil && authoritative.Path == route.PreviousSelection.CurrentPath {
		return r.CompleteTabResumeFailure(tabID, tab, client, gen, route, resumeErr.Error())
	}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	current := r.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.SelectionRevision != route.SelectionRevision ||
		current.Routing.CurrentPath != route.TargetPath ||
		route.Active && current.Routing.RehydratingPath != route.TargetPath ||
		!route.Active && current.Routing.PathRevision != route.PathRevision {
		r.Mu.Unlock()
		return true
	}
	if !AdoptTabSessionPathLocked(current, authoritative.Path) {
		current.Routing.RehydratingPath = ""
		current.Routing.RehydratingFrames = nil
	}
	current.Session.Name = strings.TrimSpace(authoritative.Name)
	current.Session.Path = authoritative.Path
	current.Session.TakenOver = authoritative.TakenOver
	current.Session.NewSession = false
	current.Session.Reset = false
	current.Runtime.Running = authoritative.Running || current.Routing.Running[authoritative.Path]
	current.Runtime.Cancellable = current.Runtime.Running
	title := strings.TrimSpace(authoritative.Title)
	if title == "" {
		title = strings.TrimSpace(authoritative.Name)
	}
	if title == "" {
		title = RemoteWorkspaceName(current.Ref.Workspace)
	}
	current.TopicTitle = title
	meta := RemoteTabMetaLocked(current)
	r.Mu.Unlock()
	r.emitRemoteEvent("remote-tab:updated", meta)
	r.saveTabsFromRemote()
	r.TransitionRemoteTabStateLocked(tab, gen, "ready", "ready", resumeErr.Error())
	// The probed third path is Serve-authoritative. The generic open-selection
	// rollback must not replace it with the preflight route.
	return true
}

// CommitAndPublishTabResume keeps the successful HTTP commit, metadata
// publication, and ready/replay handoff in the same route epoch. Without this
// fence a newer session_changed adoption could publish between those steps and
// then be overwritten by the older resume metadata.
func (r *Registry) CommitAndPublishTabResume(tabID string, tab *Tab, client *http.Client, gen uint64, route TabProvisionalResume, target ServeSessionEntry, title string) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	meta, committed := r.CommitTabResume(tabID, tab, client, gen, route, target, title)
	if !committed {
		return false
	}
	r.emitRemoteEvent("remote-tab:updated", meta)
	r.saveTabsFromRemote()
	// Frames received while /resume was in flight were held behind the
	// provisional route. Rehydrate the committed session before replaying its
	// retained prompts or later live output.
	r.publishTabResumeReadyLocked(tabID, tab, client, gen, route)
	return true
}

// PublishTabResumeReady publishes the ready barrier and the buffered frame
// drain. A later session adoption waits until every frame from this snapshot
// is visible, then publishes its own ready barrier.
func (r *Registry) PublishTabResumeReady(tabID string, tab *Tab, client *http.Client, gen uint64, route TabProvisionalResume) {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	r.publishTabResumeReadyLocked(tabID, tab, client, gen, route)
}

// publishTabResumeReadyLocked publishes while tab.RouteEventMu is held.
func (r *Registry) publishTabResumeReadyLocked(tabID string, tab *Tab, client *http.Client, gen uint64, route TabProvisionalResume) {
	if !r.TransitionRemoteTabStateLocked(tab, gen, "ready", "ready", "") {
		return
	}
	for {
		r.Mu.Lock()
		current := r.Tabs[tabID]
		if current != tab || current.Client != client || current.Gen != gen || current.Routing.RehydratingPath != route.TargetPath {
			r.Mu.Unlock()
			return
		}
		frames := current.Routing.RehydratingFrames
		current.Routing.RehydratingFrames = nil
		if len(frames) == 0 {
			// Clearing the path under the same lock that producers use closes the
			// replay/live race: a later frame either joined this drain or observes
			// the committed live route after every older frame was published.
			current.Routing.RehydratingPath = ""
			r.Mu.Unlock()
			return
		}
		r.Mu.Unlock()
		for _, frame := range frames {
			kind, path, _, _ := ProbeTabFrame(string(frame))
			if path != "" && path != route.TargetPath {
				return
			}
			if !r.PublishRemoteTabFrameForRouteLocked(tabID, tab, tab, client, gen, route.TargetPath, true, kind, frame) {
				return
			}
		}
	}
}
