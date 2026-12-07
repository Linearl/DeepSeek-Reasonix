package desktopremote

// registry_tab.go — tl2070 波1：tab 注册/选区提交/attach 栅栏/resume 提交/
// 状态序列等纯 Registry 方法自 main（binds_remote.go 的 25 个纯 registry
// 触点函数）迁入。迁移判据=矩阵普查 REG+PURE：除 r.registry 状态外无
// App 能力触点；hooks 消费面不变（5 面），泵链编排段（bootstrap/attach/
// pump/frame_publish/命令体）留 main 候 hooks 扩面子波。

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
)

// tabModelSeq stamps every remote-tab model assignment; the credential
// proxy uses the stamps to resolve "most recently set" without relying on
// map iteration order.（原 main remote_projects.go remoteTabModelSeq）
var tabModelSeq atomic.Uint64

// NextTabModelSeq returns the next model-assignment stamp.
func NextTabModelSeq() uint64 { return tabModelSeq.Add(1) }

// RemoveTabOrderID drops one id from the remote strip order.
// （原 main remote_projects.go removeRemoteTabOrderID）
func RemoveTabOrderID(order []string, id string) []string {
	out := order[:0]
	for _, existing := range order {
		if existing != id {
			out = append(out, existing)
		}
	}
	return out
}

func (r *Registry) RegisterTabOpen(tab *Tab, hostLabel string, opts RemoteTabOpenOptions) TabOpenRegistration {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.Tabs == nil {
		r.Tabs = map[string]*Tab{}
	}
	var result TabOpenRegistration
	for _, existing := range r.Tabs {
		if existing.Ref != tab.Ref || existing.State == "error" {
			continue
		}
		result.ReuseID = existing.Id
		result.ReuseBlank = existing.Session.Reset
		result.Revive = existing.State == "disconnected" || existing.State == "serve_down"
		// A ready tab keeps its current route until /new succeeds. Revived shells
		// still need the requested blank identity committed before bootstrap so
		// their first attach enters the requested session.
		result.CommitSelection = strings.TrimSpace(opts.SessionName) != "" || strings.TrimSpace(opts.SessionPath) != "" || opts.NewSession && result.Revive
		if strings.TrimSpace(opts.SessionName) != "" || strings.TrimSpace(opts.SessionPath) != "" || opts.NewSession {
			result.Selection = NewTabPendingOpenSelection(opts)
			result.PreviousSelection = &TabOpenSelection{
				Session: existing.Session, TopicTitle: existing.TopicTitle,
				CurrentPath: existing.Routing.CurrentPath,
				Pending:     CloneRemotePendingEvents(existing.PendingEvents), Runtime: existing.Runtime,
			}
		}
		return result
	}
	for id, existing := range r.Tabs {
		if existing.Ref != tab.Ref || existing.State != "error" {
			continue
		}
		if existing.Cancel != nil {
			result.Retired = append(result.Retired, existing.Cancel)
		}
		delete(r.Tabs, id)
		r.Layout.Order = RemoveTabOrderID(r.Layout.Order, id)
	}
	tab.ModelSeq = NextTabModelSeq()
	r.Tabs[tab.Id] = tab
	r.Layout.Order = append(r.Layout.Order, tab.Id)
	return result
}

// CommitTabOpenRegistration applies a reused shell's requested identity
// only after the single-surface visibility transaction has succeeded. Until
// then the persisted shell and Serve remain aligned on the previous session.
func (r *Registry) CommitTabOpenRegistration(registration *TabOpenRegistration, hostLabel string, opts RemoteTabOpenOptions) bool {
	if registration.ReuseID == "" {
		return false
	}
	r.Mu.Lock()
	existing := r.Tabs[registration.ReuseID]
	if existing == nil {
		r.Mu.Unlock()
		return false
	}
	r.Mu.Unlock()
	if !existing.SelectionMu.TryLock() {
		r.Mu.Lock()
		defer r.Mu.Unlock()
		if r.Tabs[registration.ReuseID] != existing {
			return false
		}
		existing.HostLabel = hostLabel
		if registration.Selection != nil {
			registration.Selection.Deferred = true
			registration.Selection.Revision = 0
			registration.Selection.IdentityCommitted = false
			registration.Selection.Previous = nil
			existing.PendingSelection = registration.Selection
		}
		return true
	}
	defer existing.SelectionMu.Unlock()
	existing.RouteEventMu.Lock()
	defer existing.RouteEventMu.Unlock()
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if r.Tabs[registration.ReuseID] != existing {
		return false
	}
	existing.HostLabel = hostLabel
	if registration.Selection != nil {
		registration.ReuseBlank = existing.Session.Reset
		registration.PreviousSelection = &TabOpenSelection{
			Session: existing.Session, TopicTitle: existing.TopicTitle,
			CurrentPath: existing.Routing.CurrentPath,
			Pending:     CloneRemotePendingEvents(existing.PendingEvents), Runtime: existing.Runtime,
		}
		// A ready selection commits its provisional identity before its async
		// /resume starts. If another click wins first, restore the snapshot Serve
		// still owns before committing the newer provisional identity.
		pending := existing.PendingSelection
		if pending != nil && pending.IdentityCommitted && pending.Previous != nil {
			RestoreTabOpenSelectionLocked(existing, pending.Previous)
			registration.PreviousSelection = pending.Previous
			registration.ReuseBlank = pending.Previous.Session.Reset
		}
		existing.SelectionRevision++
		registration.Selection.Revision = existing.SelectionRevision
		registration.Selection.ReuseBlank = registration.ReuseBlank
		registration.Selection.Previous = registration.PreviousSelection
		if registration.PreviousSelection != nil {
			registration.PreviousSelection.Revision = existing.SelectionRevision
		}
		if existing.State == "connecting" || existing.State == "reconnecting" {
			registration.Selection.Deferred = true
			existing.PendingSelection = registration.Selection
			return true
		}
		existing.PendingSelection = nil
	}
	if registration.CommitSelection {
		existing.Session.NewSession = opts.NewSession
		existing.Session.Name = strings.TrimSpace(opts.SessionName)
		existing.Session.Path = strings.TrimSpace(opts.SessionPath)
		if title := strings.TrimSpace(opts.SessionTitle); title != "" {
			existing.TopicTitle = title
		}
		if existing.Session.NewSession {
			CommitTabAttachRoute(existing, "", true)
		} else if existing.Session.Path != "" {
			CommitTabAttachRoute(existing, existing.Session.Path, false)
		}
		if existing.State == "ready" {
			registration.Selection.IdentityCommitted = true
			existing.PendingSelection = registration.Selection
		}
		existing.Err = ""
	}
	if registration.Revive {
		existing.State = "connecting"
		existing.Err = ""
	}
	return true
}

func (r *Registry) TabMetaSnapshot(tabID string) (tabcore.TabMeta, bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tab := r.Tabs[tabID]
	if tab == nil {
		return tabcore.TabMeta{}, false
	}
	return RemoteTabMetaLocked(tab), true
}

// ClearTabSpectator drops the read-only spectator pin when the route it
// was pinned to lost the publication fence (or after reclaim lands the
// foreground on the session).
func (r *Registry) ClearTabSpectator(tabID string, gen uint64) {
	r.Mu.Lock()
	current := r.Tabs[tabID]
	// gen 0 means "any generation" — used by failure cleanups where the
	// caller doesn't track the exact generation.
	if current == nil || (gen != 0 && current.Gen != gen) {
		r.Mu.Unlock()
		return
	}
	if !current.Session.TakenOver {
		r.Mu.Unlock()
		return
	}
	current.Session.TakenOver = false
	r.Mu.Unlock()
	// No emit: let the /status poll propagate the change.
}

// CommitTabAttachResponse applies an attach response only while it still
// owns the foreground route. A session_changed frame for a newer adoption is
// authoritative even when the older /new or /resume response arrives later.
func (r *Registry) CommitTabAttachResponse(tabID string, tab *Tab, gen, requestPathRevision uint64, target ServeSessionEntry, reset bool) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current := r.Tabs[tabID]
	if current != tab || current.Gen != gen {
		return false
	}
	target.Path = strings.TrimSpace(target.Path)
	if current.Routing.PathRevision != requestPathRevision && current.Routing.CurrentPath != target.Path {
		return false
	}
	alreadyAdopted := current.Routing.PathRevision != requestPathRevision
	if !alreadyAdopted {
		CommitTabAttachRoute(current, target.Path, reset)
	}
	current.Session.TakenOver = target.TakenOver
	if name := strings.TrimSpace(target.Name); name != "" {
		current.Session.Name = name
	}
	if title := strings.TrimSpace(target.Title); title != "" {
		current.TopicTitle = title
	}
	if current.Routing.Running == nil {
		current.Routing.Running = map[string]bool{}
	}
	return true
}

// TabStreamStable waits out the SSE open-stability window and re-checks the
// generation afterwards.
func (r *Registry) TabStreamStable(ctx context.Context, tabID string, gen uint64) bool {
	timer := time.NewTimer(TabStreamOpenStability)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return r.TabGenerationCurrent(tabID, gen)
	}
}

func (r *Registry) MarkTabAttached(tabID string, gen uint64) bool {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen || tab.State != "connecting" {
		return false
	}
	tab.AttachedGen = gen
	return true
}

func (r *Registry) TabGenerationCurrent(tabID string, gen uint64) bool {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tab := r.Tabs[tabID]
	return tab != nil && tab.Gen == gen
}

func (r *Registry) TabCommandClient(tabID string) (*http.Client, string, error) {
	client, base, _, err := r.TabCommandTarget(tabID)
	return client, base, err
}

func (r *Registry) TabCommandTarget(tabID string) (*http.Client, string, string, error) {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	var client *http.Client
	var base, expectedPath string
	usable := tab != nil && tab.Client != nil && tab.State == "ready"
	if usable {
		client, base = tab.Client, tab.Base
		expectedPath = tab.Routing.CurrentPath
	}
	r.Mu.Unlock()
	if !usable {
		return nil, "", "", fmt.Errorf("remote tab %q is not connected", tabID)
	}
	return client, base, expectedPath, nil
}

// TabAdmissionCurrent reports whether the tab still runs the generation
// a run-admission decision (model-settings revision or legacy skip) was made
// for. Generation 0 marks an ungated decision; any other replaced generation
// must be re-admitted so a reconnect's newer Serve never receives an unfenced
// request that was approved against the retired connection.
func (r *Registry) TabAdmissionCurrent(tabID string, generation uint64) bool {
	if generation == 0 {
		return true
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tab := r.Tabs[tabID]
	return tab != nil && tab.Gen == generation
}

func (r *Registry) IsTab(tabID string) bool {
	if strings.TrimSpace(tabID) == "" {
		return false
	}
	r.Mu.Lock()
	_, ok := r.Tabs[tabID]
	r.Mu.Unlock()
	return ok
}

// TabRefFor returns the host+workspace ref when tabID belongs to a
// remote tab; view builders use it to mark remote-shaped metas.
func (r *Registry) TabRefFor(tabID string) (tabcore.RemoteTabRef, bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if tab := r.Tabs[tabID]; tab != nil {
		return tab.Ref, true
	}
	return tabcore.RemoteTabRef{}, false
}

func (r *Registry) TabHostID(tabID string) (string, bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if tab := r.Tabs[tabID]; tab != nil {
		return tab.Ref.HostID, true
	}
	return "", false
}

func (r *Registry) TabFramePathUnknown(tabID string, gen uint64, sessionPath, kind string) bool {
	if sessionPath == "" {
		return false
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen || sessionPath == tab.Routing.CurrentPath {
		return false
	}
	_, knownBackground := tab.Routing.Running[sessionPath]
	if !knownBackground {
		return true
	}
	// Transitional frames are sparse and must remain compatible with a Serve
	// that did not attach sessionCurrent. Revalidate them after a background
	// cache hit; ordinary output is covered by the per-frame marker above.
	switch kind {
	case "turn_started", "approval_request", "ask_request":
		return true
	default:
		return false
	}
}

func (r *Registry) InstallTabAttachPump(ctx context.Context, tabID string, tab *Tab, client *http.Client, base, token, targetPath string, installRoute bool) (context.Context, uint64, uint64, error) {
	tab.RouteEventMu.Lock()
	r.Mu.Lock()
	if r.Tabs[tabID] != tab {
		r.Mu.Unlock()
		tab.RouteEventMu.Unlock()
		return nil, 0, 0, fmt.Errorf("remote tab %q closed during bootstrap", tabID)
	}
	// Retire any pump installed by a concurrent reconnect so exactly one
	// generation owns the event stream.
	tab.Gen++
	if tab.Cancel != nil {
		tab.Cancel()
	}
	tab.Client = client
	tab.Base = base
	tab.Token = token
	if installRoute {
		CommitTabAttachRoute(tab, targetPath, false)
	}
	attachPathRevision := tab.Routing.PathRevision
	gen := tab.Gen
	pumpCtx, cancelPump := context.WithCancel(ctx)
	tab.Cancel = cancelPump
	r.Mu.Unlock()
	tab.RouteEventMu.Unlock()

	return pumpCtx, gen, attachPathRevision, nil
}

func (r *Registry) HasTabSurface() bool {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	return len(r.Tabs) > 0
}

// TabMetas builds the metas of every open remote tab alongside the active id
// and the reconciled strip order.
func (r *Registry) TabMetas(localIDs []string) ([]tabcore.TabMeta, string, []string) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	ids := r.OrderedTabIDsLocked()
	metas := make([]tabcore.TabMeta, 0, len(ids))
	for _, id := range ids {
		if tab := r.Tabs[id]; tab != nil {
			meta := RemoteTabMetaLocked(tab)
			meta.Active = id == r.Layout.ActiveID
			metas = append(metas, meta)
		}
	}
	r.Layout.StripOrder = ReconcileTabStripOrder(r.Layout.StripOrder, localIDs, ids)
	return metas, r.Layout.ActiveID, append([]string(nil), r.Layout.StripOrder...)
}

// OrderedTabIDsLocked returns the remote strip order with self-repair:
// registry keys missing from the order append in sorted order (mirrors
// orderedTabIDsLocked for the local side). Caller holds remoteTabMu.
func (r *Registry) OrderedTabIDsLocked() []string {
	seen := make(map[string]bool, len(r.Layout.Order))
	out := make([]string, 0, len(r.Tabs))
	for _, id := range r.Layout.Order {
		if r.Tabs[id] != nil && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	var missing []string
	for id := range r.Tabs {
		if !seen[id] {
			missing = append(missing, id)
		}
	}
	sort.Strings(missing)
	return append(out, missing...)
}

func (r *Registry) TabsForHost(hostID string) []*Tab {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tabs := make([]*Tab, 0, 2)
	for _, tab := range r.Tabs {
		if tab.Ref.HostID == hostID {
			tabs = append(tabs, tab)
		}
	}
	return tabs
}

func (r *Registry) BeginTabProvisionalResume(tabID string, tab *Tab, client *http.Client, gen uint64, targetPath string) TabProvisionalResume {
	route := TabProvisionalResume{TargetPath: strings.TrimSpace(targetPath)}
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current := r.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" {
		return route
	}
	route.SelectionRevision = current.SelectionRevision
	route.PreviousPath = current.Routing.CurrentPath
	route.PathRevision = current.Routing.PathRevision
	if route.TargetPath == route.PreviousPath {
		return route
	}
	route.PreviousPending = CloneRemotePendingEvents(current.PendingEvents)
	route.PreviousRuntime = current.Runtime
	route.Active = true
	current.Routing.CurrentPath = route.TargetPath
	current.Routing.PathRevision++
	current.Routing.RehydratingPath = route.TargetPath
	current.Routing.RehydratingFrames = nil
	current.Routing.Revision++
	ResetTabForegroundRuntimeLocked(current)
	current.Runtime.Running = current.Routing.Running[route.TargetPath]
	current.Runtime.Cancellable = current.Runtime.Running
	return route
}

func (r *Registry) RollbackTabProvisionalResume(tabID string, tab *Tab, client *http.Client, gen uint64, route TabProvisionalResume) bool {
	tab.RouteEventMu.Lock()
	defer tab.RouteEventMu.Unlock()
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current := r.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.SelectionRevision != route.SelectionRevision ||
		current.Routing.CurrentPath != route.TargetPath {
		return false
	}
	if !route.Active {
		// Re-selecting the already current session creates no rehydration epoch.
		// The path revision still proves whether this failed request owns the
		// visible route or a newer adoption has already superseded it.
		return current.Routing.PathRevision == route.PathRevision
	}
	if current.Routing.RehydratingPath != route.TargetPath {
		return false
	}
	RestoreTabProvisionalRouteLocked(current, route)
	return true
}

func (r *Registry) CommitTabResume(tabID string, tab *Tab, client *http.Client, gen uint64, route TabProvisionalResume, target ServeSessionEntry, title string) (tabcore.TabMeta, bool) {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	current := r.Tabs[tabID]
	if current != tab || current.Client != client || current.Gen != gen || current.State != "ready" ||
		current.Routing.CurrentPath != route.TargetPath ||
		route.Active && current.Routing.RehydratingPath != route.TargetPath ||
		!route.Active && current.Routing.PathRevision != route.PathRevision {
		return tabcore.TabMeta{}, false
	}
	current.TopicTitle = title
	current.Session.Reset = false
	current.Session.NewSession = false
	current.Session.Name = strings.TrimSpace(target.Name)
	current.Session.Path = target.Path
	current.Session.TakenOver = target.TakenOver
	current.Routing.CurrentPath = target.Path
	// Close the provisional routing epoch so a listing that began while
	// /resume was in flight cannot publish its pre-switch snapshot afterward.
	current.Routing.Revision++
	current.Runtime.Revision++
	current.Runtime.Running = current.Runtime.Running || target.Running || current.Routing.Running[target.Path]
	current.Runtime.Cancellable = current.Runtime.Cancellable || current.Runtime.Running
	return RemoteTabMetaLocked(current), true
}

func (r *Registry) BufferTabResumeFrame(tabID string, gen uint64, sessionPath, kind string, frame json.RawMessage) bool {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return false
	}
	key := ""
	switch kind {
	case "approval_request", "ask_request":
		key = RemotePendingEventKey(kind, frame)
	case "extension_surface":
		if RemotePendingExtensionForm(frame) {
			key = RemotePendingExtensionFormKey
		}
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen || tab.Routing.RehydratingPath != sessionPath {
		return false
	}
	if key != "" {
		tab.Runtime.Revision++
		if tab.PendingEvents == nil {
			tab.PendingEvents = make(map[string]json.RawMessage)
		}
		tab.PendingEvents[key] = append(json.RawMessage(nil), frame...)
		tab.Runtime.PendingPrompt = true
		tab.Runtime.Cancellable = true
	}
	// Actionable frames must also cross the same fenced handoff as ordinary
	// output. Snapshot hydration deduplicates prompt IDs against live-buffered
	// events, while this replay closes the window after snapshot capture.
	tab.Routing.RehydratingFrames = append(tab.Routing.RehydratingFrames, append(json.RawMessage(nil), frame...))
	return true
}

// TabStatusURL selects the status endpoint for a tab. A spectator
// pinned to a taken-over session asks for that session's mirrored view; the
// serve's foreground belongs to whatever else it runs.
func (r *Registry) TabStatusURL(tabID string) string {
	path := "/status?runtime=1"
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab != nil && tab.Session.TakenOver && strings.TrimSpace(tab.Routing.CurrentPath) != "" {
		path += "&session=" + url.QueryEscape(tab.Routing.CurrentPath)
	}
	r.Mu.Unlock()
	return path
}

func (r *Registry) TabClientGeneration(tabID string, client *http.Client) uint64 {
	r.Mu.Lock()
	defer r.Mu.Unlock()
	if tab := r.Tabs[tabID]; tab != nil && tab.Client == client {
		return tab.Gen
	}
	return 0
}

func (r *Registry) ReserveTabStatusSequence(tabID string, client *http.Client, gen uint64) uint64 {
	if gen == 0 {
		return 0
	}
	r.Mu.Lock()
	defer r.Mu.Unlock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Client != client || tab.Gen != gen {
		return 0
	}
	tab.Runtime.Revision++
	return tab.Runtime.Revision
}
