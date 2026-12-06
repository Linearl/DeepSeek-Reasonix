package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/config"
)

func (a *App) RenameRemoteProjectSession(hostID, workspace, name, title string) error {
	if err := setRemoteSessionTitleOverride(hostID, workspace, name, title); err != nil {
		return err
	}

	a.registry.Mu.Lock()
	var live *remoteTab
	var liveID string
	var client *http.Client
	var base string
	for _, tab := range a.registry.Tabs {
		if tab.Ref.HostID == hostID && tab.Ref.Workspace == workspace && tab.Client != nil {
			live = tab
			liveID = tab.Id
			client = tab.Client
			base = tab.Base
			break
		}
	}
	a.registry.Mu.Unlock()
	if live == nil {
		return nil
	}
	if strings.TrimSpace(name) == "" {
		next := strings.TrimSpace(title)
		if next == "" {
			next = a.localizedDefaultTopicTitle()
		}
		a.registry.Mu.Lock()
		current := a.registry.Tabs[liveID]
		if current != live || current.Client != client || !current.Session.Reset {
			a.registry.Mu.Unlock()
			return nil
		}
		changed := current.TopicTitle != next
		current.TopicTitle = next
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		if changed {
			a.emitRemoteEvent("remote-tab:updated", meta)
			a.saveTabsFromRemote()
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries, err := serveSessions(ctx, client, base)
	if err != nil {
		return nil
	}
	for _, entry := range entries {
		if !entry.Current || entry.Name != name {
			continue
		}
		next := strings.TrimSpace(title)
		if next == "" {
			next = strings.TrimSpace(entry.Title)
		}
		if next == "" {
			next = remoteWorkspaceName(workspace)
		}
		a.registry.Mu.Lock()
		current := a.registry.Tabs[liveID]
		if current != live || current.Client != client {
			a.registry.Mu.Unlock()
			return nil
		}
		changed := current.TopicTitle != next
		if changed {
			current.TopicTitle = next
		}
		meta := remoteTabMetaLocked(current)
		a.registry.Mu.Unlock()
		if changed {
			a.emitRemoteEvent("remote-tab:updated", meta)
			a.saveTabsFromRemote()
		}
		return nil
	}
	return nil
}

func (a *App) resumeRemoteTabSession(tabID, name string) {
	a.resumeRemoteTabSessionPath(tabID, name, "", "")
}

func (a *App) resumeRemoteTabSessionPath(tabID, name, sessionPath, sessionTitle string) {
	a.resumeRemoteTabSessionPathForSelection(tabID, name, sessionPath, sessionTitle, 0)
}

func (a *App) resumeRemoteTabSessionPathForSelection(tabID, name, sessionPath, sessionTitle string, selectionRevision uint64) bool {
	return a.resumeRemoteTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle, selectionRevision, nil)
}

func (a *App) resumeRemoteTabSessionPathForOpenSelection(tabID, name, sessionPath, sessionTitle string, selectionRevision uint64, previous *remoteTabOpenSelection) bool {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	a.registry.Mu.Unlock()
	if tab == nil {
		return true
	}
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || (selectionRevision != 0 && tab.SelectionRevision != selectionRevision) {
		a.registry.Mu.Unlock()
		return true
	}
	if tab.Client == nil || tab.State != "ready" {
		if tab.State == "connecting" || tab.State == "reconnecting" {
			// Always defer the selection while connecting: the first click
			// after a fresh desktop start has selectionRevision 0, which
			// previously fell through to "return false" — the user's click
			// was silently dropped because the SSH tunnel wasn't ready yet.
			requeueRemoteTabOpenSelectionLocked(tab, &remoteTabPendingOpenSelection{
				Name: strings.TrimSpace(name), Path: strings.TrimSpace(sessionPath), Title: strings.TrimSpace(sessionTitle),
				Revision: selectionRevision, Deferred: true, IdentityCommitted: true, Previous: previous,
			})
			a.registry.Mu.Unlock()
			return true
		}
		a.registry.Mu.Unlock()
		return false
	}
	consumeQueuedRemoteTabOpenSelectionLocked(tab, selectionRevision)
	client, base, gen := tab.Client, tab.Base, tab.Gen
	failureRoute := remoteTabProvisionalResume{
		targetPath: tab.Routing.CurrentPath, pathRevision: tab.Routing.PathRevision,
		selectionRevision: tab.SelectionRevision, previousSelection: previous,
	}
	a.registry.Mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var target serveSessionEntry
	if sessionPath != "" {
		target = serveSessionEntry{Name: strings.TrimSpace(name), Path: strings.TrimSpace(sessionPath), Title: strings.TrimSpace(sessionTitle)}
	} else {
		entries, err := serveSessions(ctx, client, base)
		if err != nil {
			return a.completeRemoteTabResumeFailure(tabID, tab, client, gen, failureRoute, fmt.Sprintf("Could not open remote session %q: %v", name, err))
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
		route := a.beginRemoteTabProvisionalResume(tabID, tab, client, gen, target.Path)
		route.previousSelection = previous
		mountedPath, err := servePostSessionPath(ctx, client, serveURL(base, "/resume"), body)
		if err != nil {
			var statusErr *serveHTTPStatusError
			if errors.As(err, &statusErr) {
				message := err.Error()
				if remoteSessionTransitionBusy(err) {
					message = "Finish the current turn before switching sessions."
				}
				return a.completeRemoteTabResumeFailure(tabID, tab, client, gen, route, message)
			}
			// A transport failure is ambiguous: Serve may have committed the
			// resume before the tunnel lost its response. Query its current route
			// before deciding whether to commit or restore local state.
			reconcileCtx, reconcileCancel := context.WithTimeout(context.Background(), 3*time.Second)
			current, reconcileErr := serveCurrentSession(reconcileCtx, client, base)
			reconcileCancel()
			if reconcileErr != nil || current.Path == "" {
				// Do not publish either transcript from an unconfirmed generation.
				// A fresh attach resolves Serve's current session before ready.
				if startRetry := a.registry.ReconnectRemoteTabGeneration(tabID, gen); startRetry {
					procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabResumeReattach", func() { a.reattachRemoteTab(tabID) }, a.panicSink)
				}
				return true
			}
			if current.Path != target.Path {
				return a.reconcileRemoteTabRejectedResume(tabID, tab, client, gen, route, current, err)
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
		if !a.commitAndPublishRemoteTabResume(tabID, tab, client, gen, route, target, title) {
			// A newer route won the publication fence; never restore the older
			// selection over it. The spectator pin was for the losing route —
			// drop it so the winning session renders as foreground.
			a.clearRemoteTabSpectator(tabID, gen)
			return true
		}
		procutil.GoRemoteTabSafe(&a.registry.Tasks, "remoteTabResumeStatus", func() { _, _ = a.RemoteTabStatus(tabID) }, a.panicSink)
		return true
	}
	return a.completeRemoteTabResumeFailure(tabID, tab, client, gen, failureRoute, fmt.Sprintf("remote session %q not found", name))
}

func (a *App) SetRemoteSessionPinned(hostID, workspace, name string, pinned bool) error {
	return setRemoteSessionPinned(hostID, workspace, name, pinned)
}

func (a *App) SetRemoteProjectTitle(hostID, workspace, title string) error {
	return editUserConfig(func(c *config.Config) error {
		entry, ok := c.RemoteProject(hostID, workspace)
		if !ok {
			return fmt.Errorf("remote project %s:%s is not pinned", hostID, workspace)
		}
		entry.Title = strings.TrimSpace(title)
		return c.UpsertRemoteProject(entry)
	})
}

func (a *App) DeleteRemoteProjectSession(hostID, workspace, name string) error {
	client, base, done, err := a.serveClientForRef(hostID, workspace)
	if err != nil {
		return err
	}
	defer done()
	ctx, cancel := commandContext(a)
	defer cancel()
	body, _ := json.Marshal(map[string]string{"name": name})
	return servePost(ctx, client, serveURL(base, "/delete-session"), body)
}

func (a *App) remoteTabPost(tabID, path string, body map[string]any) error {
	gated := path == "/goal/resume" || path == "/compact" || path == "/summarize"
	for {
		revision, admittedGen := "", uint64(0)
		if gated {
			var err error
			revision, admittedGen, err = a.ensureRemoteModelSettings(tabID)
			if err != nil {
				return err
			}
		}
		client, base, expectedPath, err := a.remoteTabCommandTarget(tabID)
		if err != nil {
			return err
		}
		if !a.remoteTabAdmissionCurrent(tabID, admittedGen) {
			continue
		}
		ctx, cancel := commandContext(a)
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		err = servePostForSession(ctx, client, serveURL(base, path), payload, expectedPath, revision)
		cancel()
		return err
	}
}

func (a *App) remoteTabGet(tabID, path string) (json.RawMessage, error) {
	client, base, err := a.remoteTabCommandClient(tabID)
	if err != nil {
		return nil, err
	}
	ctx, cancel := commandContext(a)
	defer cancel()
	return serveGet(ctx, client, serveURL(base, path))
}

func (a *App) SetRemoteTabModel(tabID, ref string) error {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return nil
	}
	a.remoteTabModelMu.Lock()
	defer a.remoteTabModelMu.Unlock()
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q is not connected", tabID)
	}
	hostID := tab.Ref.HostID
	workspace := tab.Ref.Workspace
	currentModel := tab.Model
	expectedPath := tab.Routing.CurrentPath
	expectedGen := tab.Gen
	client, base := tab.Client, tab.Base
	usable := client != nil && tab.State == "ready"
	a.registry.Mu.Unlock()
	localProxy := a.remoteTabLocalProxy(tabID)

	next := ref
	if localProxy {
		cfg, err := config.Load()
		if err != nil {
			return err
		}
		if strings.TrimSpace(currentModel) == "" {
			currentModel = strings.TrimSpace(cfg.DefaultModel)
		}
		entry, ok := cfg.ResolveModel(ref)
		if !ok {
			return fmt.Errorf("unknown model %q", ref)
		}
		if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, entry.Name) {
			return fmt.Errorf("model %q is not available", ref)
		}
		canonical := entry.Name + "/" + entry.Model
		if _, err := resolveProxyProvider(cfg, canonical); err != nil {
			return err
		}
		if !usable {
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		rt, err := a.remoteRT()
		if err != nil {
			return err
		}
		ctx, cancel := commandContext(a)
		defer cancel()
		if err := rt.SwitchCredentialProxyModel(ctx, hostID, workspace, currentModel, canonical, expectedPath); err != nil {
			return err
		}
		next = canonical
	} else {
		if !usable {
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		payload, _ := json.Marshal(map[string]any{"ref": ref})
		ctx, cancel := commandContext(a)
		defer cancel()
		if err := servePostForSession(ctx, client, serveURL(base, "/model"), payload, expectedPath); err != nil {
			return err
		}
	}

	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != expectedGen {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q closed while switching model", tabID)
	}
	if current.Routing.CurrentPath != expectedPath {
		// The fenced request changed the session that was visible when it began,
		// but another client has since promoted a newer foreground route. Do not
		// label that newer session with the older session's model response.
		a.registry.Mu.Unlock()
		return nil
	}
	current.Model = next
	current.ModelSeq = remoteTabModelSeq.Add(1)
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	a.saveTabsFromRemote()
	a.emitRemoteEvent("remote-tab:updated", meta)
	return nil
}

func (a *App) remoteTabLocalProxy(tabID string) bool {
	hostID, ok := a.remoteTabHostID(tabID)
	if !ok {
		return false
	}
	cfg, err := config.Load()
	if err != nil {
		return false
	}
	host, ok := cfg.RemoteHost(hostID)
	return ok && host.CredentialProxyEnabled()
}

func (a *App) remoteTabHostID(tabID string) (string, bool) {
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if tab := a.registry.Tabs[tabID]; tab != nil {
		return tab.Ref.HostID, true
	}
	return "", false
}

func (a *App) remoteServeModelsForTab(tabID, current string) ([]ModelInfo, error) {
	raw, err := a.remoteTabGet(tabID, "/models")
	if err != nil {
		return nil, err
	}
	var payload struct {
		Models []struct {
			Ref      string `json:"ref"`
			Provider string `json:"provider"`
			Model    string `json:"model"`
			Active   bool   `json:"active"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	cur := strings.TrimSpace(current)
	out := make([]ModelInfo, 0, len(payload.Models))
	for _, entry := range payload.Models {
		ref := strings.TrimSpace(entry.Ref)
		if ref == "" {
			continue
		}
		out = append(out, ModelInfo{Ref: ref, Provider: entry.Provider, Model: entry.Model, Current: ref == cur || entry.Active})
	}
	return out, nil
}

func (a *App) SetRemoteTabEffort(tabID, level string) error {
	return a.remoteTabPost(tabID, "/effort", map[string]any{"level": level})
}

func (a *App) PauseRemoteTabGoal(tabID string) error {
	return a.remoteTabPost(tabID, "/goal/pause", nil)
}

func (a *App) ResumeRemoteTabGoal(tabID string) error {
	return a.remoteTabPost(tabID, "/goal/resume", nil)
}

func (a *App) CancelRemoteTabJobs(tabID string, jobIDs []string) error {
	return a.remoteTabPost(tabID, "/jobs/cancel", map[string]any{"ids": jobIDs})
}

func (a *App) SteerRemoteTab(tabID, input string) error {
	input = strings.TrimSpace(input)
	if input == "" {
		return fmt.Errorf("guidance is required")
	}
	return a.remoteTabPost(tabID, "/inbox/items", map[string]any{"input": input, "intent": "steer"})
}

func (a *App) CompactRemoteTab(tabID, instructions string) error {
	return a.remoteTabPost(tabID, "/compact", map[string]any{"instructions": strings.TrimSpace(instructions)})
}

func (a *App) ReplayRemoteTabPrompts(tabID string) (json.RawMessage, error) {
	return a.remoteTabGet(tabID, "/pending-prompts")
}

func (a *App) ForkRemoteTab(tabID string, turn int, name string) error {
	return a.remoteTabPost(tabID, "/fork", map[string]any{"turn": turn, "name": name})
}

func (a *App) SummarizeRemoteTab(tabID string, turn int, mode string) error {
	return a.remoteTabPost(tabID, "/summarize", map[string]any{"turn": turn, "mode": mode})
}

func (a *App) refreshRemoteTabTitle(tabID string) {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil || tab.Client == nil {
		a.registry.Mu.Unlock()
		return
	}
	client, base, gen, expectedPath := tab.Client, tab.Base, tab.Gen, tab.Routing.CurrentPath
	refreshPath := expectedPath
	if refreshPath == "" {
		// An unsaved blank session has no path until its first turn materializes.
		// NUL cannot occur in a real path, so it safely keys that in-flight lookup.
		refreshPath = "\x00"
	}
	if tab.TitleRefresh.Path == refreshPath {
		a.registry.Mu.Unlock()
		return
	}
	tab.TitleRefresh.Seq++
	refreshSeq := tab.TitleRefresh.Seq
	tab.TitleRefresh.Path = refreshPath
	a.registry.Mu.Unlock()
	defer func() {
		a.registry.Mu.Lock()
		if current := a.registry.Tabs[tabID]; current == tab && current.TitleRefresh.Seq == refreshSeq {
			current.TitleRefresh.Path = ""
		}
		a.registry.Mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entries, err := serveSessions(ctx, client, base)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.Current || expectedPath != "" && strings.TrimSpace(entry.Path) != strings.TrimSpace(expectedPath) {
			continue
		}
		entry.Name = strings.TrimSpace(entry.Name)
		entry.Path = strings.TrimSpace(entry.Path)
		if !a.adoptRemoteTabTitleListing(tabID, tab, client, gen, expectedPath, entry) {
			return
		}

		override, migrateErr := migrateRemoteSessionTitleOverride(tab.Ref.HostID, tab.Ref.Workspace, entry.Name)
		if migrateErr != nil || override == "" {
			override = remoteSessionTitleOverride(tab.Ref.HostID, tab.Ref.Workspace, entry.Name)
		}
		if override != "" {
			a.applyRemoteTabTitleOverride(tabID, tab, client, gen, entry, override)
		}
		return
	}
}

func (a *App) adoptRemoteTabTitleListing(tabID string, tab *remoteTab, client *http.Client, gen uint64, expectedPath string, entry serveSessionEntry) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.Routing.CurrentPath != expectedPath {
		a.registry.Mu.Unlock()
		return false
	}
	// Linearize the durable identity before migrating the synthetic blank's
	// preferences. Preference I/O runs later without either application lock.
	title := strings.TrimSpace(entry.Title)
	changed := title != "" && current.TopicTitle != title
	identityChanged := current.Session.Name != entry.Name || current.Session.Path != entry.Path || current.Session.Reset || current.Session.NewSession
	if changed {
		current.TopicTitle = title
	}
	current.Session.Reset = false
	current.Session.NewSession = false
	current.Session.Name = entry.Name
	current.Session.Path = entry.Path
	if current.Routing.CurrentPath != entry.Path {
		current.Routing.CurrentPath = entry.Path
		current.Routing.PathRevision++
		current.Routing.Revision++
	}
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	if changed || identityChanged {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
	return true
}

func (a *App) applyRemoteTabTitleOverride(tabID string, tab *remoteTab, client *http.Client, gen uint64, entry serveSessionEntry, override string) {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	current := a.registry.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen ||
		current.Session.Name != entry.Name || current.Session.Path != entry.Path ||
		current.Routing.CurrentPath != entry.Path {
		a.registry.Mu.Unlock()
		return
	}
	changed := current.TopicTitle != override
	if changed {
		current.TopicTitle = override
	}
	meta := remoteTabMetaLocked(current)
	a.registry.Mu.Unlock()
	if changed {
		a.emitRemoteEvent("remote-tab:updated", meta)
		a.saveTabsFromRemote()
	}
}

func (a *App) resetRemoteTabSession(tabID string) error {
	return a.rotateRemoteTabSession(tabID, "/new")
}

// ClearRemoteTabSession clears the active remote transcript through Serve's
// dedicated session-rotation endpoint. It intentionally bypasses /submit so
// the frontend does not create an optimistic conversational turn for /clear.
func (a *App) ClearRemoteTabSession(tabID string) error {
	return a.rotateRemoteTabSession(tabID, "/clear")
}

func (a *App) rotateRemoteTabSession(tabID, path string) error {
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[tabID]
	if tab == nil {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q is not connected", tabID)
	}
	a.registry.Mu.Unlock()
	tab.SessionMu.Lock()
	defer tab.SessionMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q closed while starting a new session", tabID)
	}
	if tab.Client == nil {
		if path != "/new" {
			a.registry.Mu.Unlock()
			return fmt.Errorf("remote tab %q is not connected", tabID)
		}
		tab.Session.NewSession = true
		tab.Session.Name = ""
		tab.Session.Path = ""
		if tab.Routing.CurrentPath != "" {
			tab.Routing.CurrentPath = ""
			tab.Routing.PathRevision++
		}
		tab.Routing.Revision++
		a.registry.Mu.Unlock()
		return nil
	}
	client, base := tab.Client, tab.Base
	requestPath := tab.Routing.CurrentPath
	requestPathRevision := tab.Routing.PathRevision
	a.registry.Mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	rotatedPath, err := servePostSessionPathForSession(ctx, client, serveURL(base, path), nil, requestPath)
	if err != nil {
		// Session rotation can be rejected while the current remote turn is active.
		// That does not invalidate the attached session or its event pump, so
		// return an action error while leaving the tab ready and observable.
		return err
	}
	target := serveSessionEntry{Path: rotatedPath, Current: true}
	title := a.localizedDefaultTopicTitle()
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	a.registry.Mu.Lock()
	if a.registry.Tabs[tabID] != tab || tab.Client != client {
		a.registry.Mu.Unlock()
		return fmt.Errorf("remote tab %q changed while starting a new session", tabID)
	}
	if tab.Routing.PathRevision != requestPathRevision || tab.Routing.CurrentPath != requestPath {
		alreadyAdopted := tab.Routing.CurrentPath == target.Path
		a.registry.Mu.Unlock()
		if alreadyAdopted {
			a.saveTabsFromRemote()
		}
		// A session_changed frame won the race. Its foreground identity is newer
		// than this HTTP response, even when a second rotation already moved on.
		return nil
	}
	tab.TopicTitle = title
	tab.Session.Reset = true
	tab.Session.NewSession = true
	tab.Session.Name = target.Name
	tab.Session.Path = target.Path
	tab.Routing.CurrentPath = target.Path
	tab.Routing.PathRevision++
	tab.Routing.Revision++
	tab.PendingEvents = nil
	tab.Runtime.Revision++
	tab.Runtime.Running = false
	tab.Runtime.TurnStartedAt = 0
	tab.Runtime.PendingPrompt = false
	tab.Runtime.BackgroundJobs = 0
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = false
	meta := remoteTabMetaLocked(tab)
	a.registry.Mu.Unlock()
	a.emitRemoteEvent("remote-tab:updated", meta)
	a.saveTabsFromRemote()
	a.registry.EmitRemoteTabStateLocked(tab, "ready", "")
	return nil
}
