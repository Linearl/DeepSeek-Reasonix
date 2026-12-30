package main

// session_collab_roster.go — 协作花名册与会话控制面（tl2011 D 批纯移动拆分，源 session_collab.go）。
// AddressableSessionView/roster/可寻址列表/knownProjectRoots/status/info/stop/setModel/reopen/release/turnStatus/rosterIndex/unknown-model 包装。
// 方法体逐字节搬运零变更。

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
)

// AddressableSessionView is one session in the contact directory (task 141).
// ContactID is the stable address (empty until first contact); TopicID and the
// path are shown so a human can recognise the row, and Purpose is optional —
// the title carries the meaning when no duty has been registered.
type AddressableSessionView struct {
	ContactID   string `json:"contactId"`
	Purpose     string `json:"purpose,omitempty"`
	Title       string `json:"title,omitempty"`
	TopicID     string `json:"topicId,omitempty"`
	SessionPath string `json:"sessionPath"`
	Scope       string `json:"scope,omitempty"`
	Workspace   string `json:"workspaceRoot,omitempty"`
	Open        bool   `json:"open"`
	Archived    bool   `json:"archived"`
}

// collabRoster enumerates every session on this machine — global, every project
// dir, and the archive. Purpose is optional metadata; every conversation belongs
// in the directory, the same way MiMo's session-chat lists every conversation.
func (a *App) collabRoster() []sessioncollab.Identity {
	load := func(sessionPath string) sessioncollab.MetaInfo {
		m, found, err := agent.LoadBranchMeta(sessionPath)
		if err != nil {
			return sessioncollab.MetaInfo{}
		}
		// One title source for the whole collaboration surface (task 158.D):
		// the same helper the agent-side directory and the delete dry run use.
		title := agent.SessionDirectoryTitle(sessionPath)
		info := sessioncollab.MetaInfo{
			Title: title,
			OK:    true,
		}
		if found {
			info.ContactID = m.ContactID
			info.Purpose = m.Purpose
			info.TopicID = m.TopicID
			info.Scope = strings.TrimSpace(m.Scope)
			info.WorkspaceRoot = strings.TrimSpace(m.WorkspaceRoot)
		}
		// Include sessions with no sidecar yet: they are conversations too.
		return info
	}
	var out []sessioncollab.Identity
	seen := map[string]bool{}
	topicTitlesByRoot := map[string]map[string]string{}
	topicSourcesByRoot := map[string]map[string]string{}
	add := func(ids []sessioncollab.Identity, workspace, scope string, archived, allowSidebarTopicTitle bool) {
		for _, id := range ids {
			key := strings.ToLower(id.SessionPath)
			if seen[key] {
				continue
			}
			seen[key] = true
			id.Workspace = workspace
			id.Scope = scope
			id.Archived = archived
			// The sidebar's topic title index is the current display source. A
			// branch sidecar can predate a rename, so prefer the scoped index
			// when it has a title and retain the session title as a safe fallback.
			if topicID := strings.TrimSpace(id.TopicID); topicID != "" && allowSidebarTopicTitle {
				root := ""
				if scope == "project" {
					root = workspace
				}
				cacheKey := strings.ToLower(cleanDesktopPath(root))
				titles, ok := topicTitlesByRoot[cacheKey]
				if !ok {
					titles = loadTopicTitles(root)
					topicTitlesByRoot[cacheKey] = titles
					topicSourcesByRoot[cacheKey] = loadTopicTitleSources(root)
				}
				if title := strings.TrimSpace(titles[topicID]); title != "" {
					id.Title = a.localizedTopicTitle(title, topicSourcesByRoot[cacheKey][topicID])
				}
			}
			out = append(out, id)
		}
	}
	add(sessioncollab.ScanDirMeta(config.SessionDir(), "", load), "", "global", false, true)
	// tl1948: recover real project roots from desktop-projects.json and sidecar
	// metadata instead of filepath.Dir(filepath.Dir(dir)), which stripped both
	// sessions and <slug> and produced <state>/projects.
	projectsFile := loadProjectsFile()
	dirToRoot := make(map[string]string, len(projectsFile.Projects))
	for _, p := range projectsFile.Projects {
		if d := cleanDesktopPath(config.ProjectSessionDir(p.Root)); d != "" {
			dirToRoot[strings.ToLower(d)] = p.Root
		}
	}
	globalSessDir := strings.ToLower(cleanDesktopPath(desktopSessionDir(globalWorkspaceRoot())))
	for _, dir := range config.AllProjectSessionDirs() {
		cleanDir := strings.ToLower(cleanDesktopPath(dir))
		dirScope, dirRoot := "", ""
		if cleanDir != "" && cleanDir == globalSessDir {
			dirScope = "global"
		} else if regRoot, ok := dirToRoot[cleanDir]; ok {
			dirScope, dirRoot = "project", regRoot
		}
		for _, id := range sessioncollab.ScanDirMeta(dir, "", load) {
			resolvedScope, resolvedRoot := resolveRosterProjectSessionTarget(dirScope, dirRoot, id.Scope, id.Workspace, id.TopicID, projectsFile)
			metaRoot := normalizeProjectRoot(id.Workspace)
			trustedTitleScope := dirScope != "" || (metaRoot != "" && !sessionBindingWorkspaceRootBlocked(metaRoot) && !sameProjectRoot(metaRoot, globalWorkspaceRoot())) || strings.EqualFold(strings.TrimSpace(id.Scope), "global")
			add([]sessioncollab.Identity{id}, resolvedRoot, resolvedScope, false, trustedTitleScope)
		}
	}
	for _, id := range sessioncollab.ScanDirMeta(config.ArchiveDir(), "", load) {
		resolvedScope, resolvedRoot := resolveRosterProjectSessionTarget("", "", id.Scope, id.Workspace, id.TopicID, projectsFile)
		metaRoot := normalizeProjectRoot(id.Workspace)
		trustedTitleScope := (metaRoot != "" && !sessionBindingWorkspaceRootBlocked(metaRoot) && !sameProjectRoot(metaRoot, globalWorkspaceRoot())) || strings.EqualFold(strings.TrimSpace(id.Scope), "global")
		add([]sessioncollab.Identity{id}, resolvedRoot, resolvedScope, true, trustedTitleScope)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

// resolveRosterProjectSessionTarget resolves (scope, workspaceRoot) for one
// session scanned from <state>/projects/<slug>/sessions (tl1948). Never returns
// a session storage directory such as <state>/projects or <state>/projects/<slug>.
func resolveRosterProjectSessionTarget(dirScope, dirRoot, metaScope, metaWorkspace, topicID string, f desktopProjectFile) (string, string) {
	metaScope = strings.TrimSpace(metaScope)
	metaRoot := normalizeProjectRoot(metaWorkspace)
	metaRootValid := metaRoot != "" && !sessionBindingWorkspaceRootBlocked(metaRoot) && !sameProjectRoot(metaRoot, globalWorkspaceRoot())

	if dirScope == "global" {
		if strings.EqualFold(metaScope, "project") && metaRootValid && projectIndexByRoot(f.Projects, metaRoot) >= 0 {
			return "project", metaRoot
		}
		return "global", ""
	}
	if dirScope == "project" && dirRoot != "" && !sessionBindingWorkspaceRootBlocked(dirRoot) {
		return "project", normalizeProjectRoot(dirRoot)
	}
	if metaRootValid {
		return "project", metaRoot
	}
	if topicID = strings.TrimSpace(topicID); topicID != "" {
		if regScope, regRoot, ok := topicScopeInProjectsFile(f, topicID); ok {
			if regScope == "global" {
				return "global", ""
			}
			if regRoot != "" && !sessionBindingWorkspaceRootBlocked(regRoot) {
				return "project", normalizeProjectRoot(regRoot)
			}
		}
	}
	return "global", ""
}

// heartbeatTopicExists (tl 1059) reports whether topicID names a real
// conversation, using the same session directory the collaboration roster
// lists — the single source the heartbeat panel's session picker offers, so a
// binding accepted here is exactly one the picker showed. Injected into the
// heartbeat engine at startup to gate the create-only explicit topicId field.
// Archived sessions resolve too: resuming a conversation from the archive is
// unusual but harmless (the run opens it like any other binding).
func (a *App) heartbeatTopicExists(topicID string) bool {
	if a == nil || strings.TrimSpace(topicID) == "" {
		return false
	}
	for _, id := range a.collabRoster() {
		if id.TopicID == topicID {
			return true
		}
	}
	return false
}

// projectRootForSessionDir recovers the registered project root for a
// <state>/projects/<slug>/sessions layout (tl1948). Returns "" for global or
// unregistered directories rather than stripping levels into <state>/projects.
func projectRootForSessionDir(sessionsDir string) string {
	scope, root, _, ok := legacyMigrationTargetForDir(sessionsDir)
	if !ok || scope != "project" || sessionBindingWorkspaceRootBlocked(root) {
		return ""
	}
	return normalizeProjectRoot(root)
}

// ListAddressableSessions enumerates the contact directory for the desktop
// surface. Renaming a topic never changes ContactID, so a reference taken before
// the rename still resolves; sessions without a contact_id yet are still listed
// and can be addressed by topic_id or title.
func (a *App) ListAddressableSessions() []AddressableSessionView {
	open := map[string]bool{}
	for _, target := range a.sessionCollabTargets() {
		open[target.contactID] = true
	}
	out := make([]AddressableSessionView, 0)
	for _, id := range a.collabRoster() {
		out = append(out, AddressableSessionView{
			ContactID:   id.ContactID,
			Purpose:     id.Purpose,
			Title:       id.Title,
			TopicID:     id.TopicID,
			SessionPath: id.SessionPath,
			Scope:       id.Scope,
			Workspace:   id.Workspace,
			Open:        id.ContactID != "" && open[id.ContactID],
			Archived:    id.Archived,
		})
	}
	return out
}

// knownProjectRoots lists configured project roots, newest-agnostic order.
func (a *App) knownProjectRoots() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	seen := map[string]bool{}
	var roots []string
	for _, tab := range a.tabs {
		if tab == nil || tab.Scope != "project" {
			continue
		}
		root := strings.TrimSpace(tab.WorkspaceRoot)
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true
		roots = append(roots, root)
	}
	return roots
}

// collabSessionStatus answers the in-process running/idle truth for one
// contact (task 218). Only controllers this App owns are visible; anything
// else — another process, a runtime that was never stood up — is unknown,
// because a guessed idle would invite double-dispatch onto a busy peer. No
// turn-edge timestamp is tracked here yet, so lastTurnAtMS stays 0 and the
// tool falls back to the mailbox's own last-delivery time.
//
// pending (task 218, dispatch-round feedback) counts the session-inbox items
// queued inside the controller — a steer degraded to followup lands there,
// past the collab mailbox cursor, so the file-only counter cannot see it.
func (a *App) collabSessionStatus(contactID string) (running bool, lastTurnAtMS int64, pending int, known bool) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return false, 0, 0, false
	}
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.contactID != contactID || target.ctrl == nil {
			continue
		}
		snap := target.ctrl.InboxSnapshot()
		for _, item := range snap.Items {
			if item.State == sessioninbox.StateQueued {
				pending++
			}
		}
		return target.ctrl.RuntimeStatus().Running, 0, pending, true
	}
	return false, 0, 0, false
}

// collabSessionInfo (task 274 ①) reports a contact's current model through
// the same live-target walk as collabSessionStatus: the model is a runtime
// fact, so a runtime this host cannot see answers known=false and the row
// simply omits the fields — never a stale guess. Only attached tabs carry a
// model (detached runtimes expose none on RuntimeStatus), which is reported
// honestly rather than fabricated. provider is the catalog prefix of the
// modelRef ("provider/model"), matching what the switcher shows; it still
// feeds the SessionInfo tool face — the ProjectNode tree stamp that used to
// share it is gone (tl1547 A2: rows render no inline provider tag anymore).
func (a *App) collabSessionInfo(contactID string) (modelRef string, provider string, known bool) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return "", "", false
	}
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.contactID != contactID {
			continue
		}
		if target.tabID == "" {
			return "", "", false // detached: no model surface on the runtime
		}
		tab := a.tabByID(target.tabID)
		if tab == nil {
			return "", "", false
		}
		a.mu.RLock()
		model := strings.TrimSpace(tab.Model)
		a.mu.RUnlock()
		if model == "" {
			return "", "", false
		}
		prov, _, _ := strings.Cut(model, "/")
		return model, prov, true
	}
	return "", "", false
}

func (a *App) collabSessionMetadata(contactID string) (effort string, approvalMode string, known bool) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return "", "", false
	}
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.contactID != contactID || target.tabID == "" {
			continue
		}
		tab := a.tabByID(target.tabID)
		if tab == nil {
			return "", "", false
		}
		snap := a.tabRuntimeSnapshot(tab)
		if snap.Effort != nil {
			effort = strings.TrimSpace(*snap.Effort)
		}
		return effort, strings.TrimSpace(snap.CurrentToolApprovalMode()), true
	}
	return "", "", false
}

// collabSessionStop (task 274 ②) cancels a peer's active turn through the
// same cancel chain the session's own stop button uses. The remote-stop trace
// is written to the target's transcript BEFORE the cancel lands, so history
// records who ended the turn (the 237-family copy lives in the notice text).
// known=false: this host cannot see that runtime — the caller reports it
// instead of pretending a stop happened.
func (a *App) collabSessionStop(contactID string) (stopped, wasRunning, known bool, err error) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return false, false, false, nil
	}
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.contactID != contactID || target.ctrl == nil {
			continue
		}
		if !target.ctrl.RuntimeStatus().Running {
			return false, false, true, nil // idle: idempotent no-op, honest receipt
		}
		target.ctrl.Notice("本会话的运行中 turn 已被发起方对话远程停止（remote stop from the parent conversation）")
		cancelCtrlWithSource(target.ctrl, control.CancelSourceRemoteSession)
		return true, true, true, nil
	}
	return false, false, false, nil
}

// collabSessionSetModel (task 274 ③) observes the active-turn state so the
// tool can fail closed FIRST, then routes the change through the tab's own
// switcher setter (SetModelForTab — the same build+swap path the UI uses;
// its rebuildControllerActiveWorkErrorFor guard is the second line of
// defence if a turn starts between this check and the swap).
// detached runtimes have no switcher surface: known=true, applied=false, no
// error — the tool renders the specific refusal.
func (a *App) collabSessionSetModel(contactID, model string) (applied, wasRunning, known bool, newRef string, err error) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return false, false, false, "", nil
	}
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.contactID != contactID {
			continue
		}
		if target.ctrl == nil {
			return false, false, false, "", nil
		}
		if target.ctrl.RuntimeStatus().Running {
			// Fail closed (user hard constraint): never swap a running turn's
			// model — sampling and promptCacheKey consistency would break.
			return false, true, true, "", nil
		}
		if target.tabID == "" {
			return false, false, true, "", nil
		}
		if err := a.SetModelForTab(target.tabID, model); err != nil {
			// Task 387: actionable refusal — name the entries the target's own
			// switcher would offer (its workspace config catalog), capped so a
			// huge catalog stays a one-line error.
			if wrapped, wrapErr := a.wrapUnknownModelErr(target.tabID, model, err); wrapErr == nil {
				err = wrapped
			}
			return false, false, true, "", err
		}
		if tab := a.tabByID(target.tabID); tab != nil {
			a.mu.RLock()
			newRef = strings.TrimSpace(tab.Model)
			a.mu.RUnlock()
		}
		return true, false, true, newRef, nil
	}
	return false, false, false, "", nil
}

// collabSessionReopen (tl1311) drives the tab-reopen resource remount for a
// peer session (or the calling session itself — reopen is the one
// session_control action allowed on self) that outside injections can no
// longer wake: resolve the backing tab across the visible and detached
// registries, then run the tl1201 stale-authority repair (live-lease
// re-issue, or free-lock takeover + authority rebind — the same remount the
// manual close-and-reopen tab path performs). known=false for runtimes this
// host cannot see; reopened=false (nil error) = nothing to repair or the
// repair was declined — an honest receipt, never a guessed success.
func (a *App) collabSessionReopen(contactID string) (reopened, known bool, err error) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return false, false, nil
	}
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.contactID != contactID {
			continue
		}
		if target.ctrl == nil {
			return false, true, nil
		}
		return a.healCollabTargetWriteAuthority(target.tabID), true, nil
	}
	return false, false, nil
}

// collabSessionRelease (tl2004) is the session_release tool's host hook: the
// open-tab precondition lives here because the live controller's in-memory
// message state is exactly what must not survive an external file repair.
// Any live target on the session (visible or detached tab) refuses with the
// "close the tab first" remedy; with no live target the controller is already
// gone and the agent-local release (orphan lease sweep + snapshot cache drop)
// is the whole remaining surface. The lease verdict (another process holds
// it) comes back from ReleaseSessionInProcessState's state and the tool
// renders it — this hook only refuses on its own precondition.
func (a *App) collabSessionRelease(sessionPath string) error {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return fmt.Errorf("session_release: empty session path")
	}
	key := sessionRuntimeKey(sessionPath)
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.ctrl == nil {
			continue
		}
		if sessionRuntimeKey(strings.TrimSpace(target.ctrl.SessionPath())) != key {
			continue
		}
		return fmt.Errorf(
			"this session still has an open tab in the app — its controller holds the live message state, and releasing around it is what turns repairs into overwrites; close the tab first, then call again")
	}
	return nil
}

// collabSessionTurnStatus (task 319) exposes the peer's authoritative turn
// lifecycle to the subscription verdict: a turn that reached a NON-completed
// terminal state (failed/interrupted/recovery_required) is the peer dying
// instead of finishing — the signal that a dispatched task went silent.
// known=false: runtime not visible (another process / not stood up) — the
// verdict then never fires rather than guessing a death.

// wrapUnknownModelErr (task 387): an unknown-model refusal gains the list of
// models the target workspace actually offers, so the caller can retry with a
// valid id without opening the target's switcher. Non-unknown errors (lease,
// active work, persistence) pass through untouched.
func (a *App) wrapUnknownModelErr(tabID, model string, err error) (error, error) {
	if err == nil || !strings.Contains(err.Error(), "unknown model") {
		return nil, errors.New("not-unknown")
	}
	tab := a.tabByID(tabID)
	if tab == nil {
		return nil, errors.New("no-tab")
	}
	cfg, cfgErr := config.LoadForRoot(tab.WorkspaceRoot)
	if cfgErr != nil || cfg == nil {
		return nil, errors.New("no-config")
	}
	names := make([]string, 0, 8)
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		for _, m := range p.Models {
			names = append(names, p.Name+"/"+m)
			if len(names) >= 8 {
				break
			}
		}
		if len(names) >= 8 {
			break
		}
	}
	if len(names) == 0 {
		return nil, errors.New("empty-catalog")
	}
	more := ""
	if len(names) >= 8 {
		more = ", …"
	}
	return fmt.Errorf("%w — available models on that session's workspace: %s%s", err, strings.Join(names, ", "), more), nil
}

func (a *App) collabSessionTurnStatus(contactID string) (status string, known bool) {
	contactID = strings.TrimSpace(contactID)
	if contactID == "" {
		return "", false
	}
	for _, target := range a.sessionCollabLiveTargets(nil) {
		if target.contactID != contactID || target.ctrl == nil {
			continue
		}
		return string(target.ctrl.RuntimeStatus().Status), true
	}
	return "", false
}

// sessionCollabLiveTargets / sessionCollabTargets 于任务 1206 搬入仲裁层
// （session_wake_arbiter.go）：「哪里能承接投递/开轮」的表面扫描就是 tab 态
// 判定本体，四触发源共用一个出处（wakeSurfaceLive 单点语义）。本文件保留
// 全部调用点与 sessionCollabTarget 类型。

// collabRosterIndex maps contact_id to the newest identity that owns it.
func (a *App) collabRosterIndex() map[string]sessioncollab.Identity {
	out := map[string]sessioncollab.Identity{}
	for _, id := range a.collabRoster() {
		if strings.TrimSpace(id.ContactID) == "" {
			continue
		}
		out[id.ContactID] = id
	}
	return out
}

// （sessionCollabTargets 本体已搬入仲裁层 session_wake_arbiter.go，任务 1206：
// 「可见 tab 是否承接投递」的 Ctrl/ReadOnly/Spectator 判定是 tab 态语义的单点，
// 由 wakeSurfaceLive 承载；可见臂自 1206 起回填 ctrl，消费方不再各自经 tabByID
// 二次解析——922 的桥侧解析块随之移除。）
