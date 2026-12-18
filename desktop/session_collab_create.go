package main

// session_collab_create.go — 协作会话创建与删除面（tl2011 D 批纯移动拆分，源 session_collab.go）。
// create/createOne/模型解析/首信投递（Task 365 C5 级联授权挂接）/caller 联系人/注册根/target scope 解析/delete/release。
// 方法体逐字节搬运零变更。

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/sessioncollab"
)

// createCollabSession is the host capability behind create_collab_session
// (task 144, hardened by 154): it creates the topic, files it into the requested
// group, AND writes the transcript + contact_id + purpose immediately, so the
// session is addressable in the contact directory before anyone opens it. The
// previous version only minted a topic_id and left a pending purpose for a
// first-run stamp — which meant talk_to_session(to=new_topic) returned not-found
// until the user manually opened the session (incident 2026-09-17).
func (a *App) createCollabSession(req agent.CreateCollabSessionRequest) (agent.CreateCollabSessionResult, error) {
	// Task 156.B (audit F154-6): the global tab carries a non-empty
	// WorkspaceRoot (globalWorkspaceRoot(), app.go), so the old
	// "workspaceRoot != ''" probe misfiled every global-tab collab session
	// as a project topic — which re-created the "global-workspace" project
	// after the user deleted it (ghost-project loop, incident 2026-09-17).
	// Compare against the real global workspace root instead; only a genuinely
	// different project root counts as project scope.
	//
	// A requested project must be one the desktop already knows: creating a
	// session in an unknown root would leave a project nobody opened, which is
	// how the ghost project above appeared in the first place.
	scope, root, serr := resolveCollabTargetScope(req.WorkspaceRoot, req.ProjectRoot, a.registeredCollabProjectRoots())
	if serr != nil {
		return agent.CreateCollabSessionResult{}, serr
	}
	_, defaultApproval := desktopNewSessionDefaults(scope, root)

	items := req.ItemList()
	result := agent.CreateCollabSessionResult{}
	var firstErr error
	for _, item := range items {
		one, err := a.createOneCollabSession(scope, root, item, defaultApproval)
		if err != nil {
			// Partial success is the contract (task 166): an item is created the
			// moment its file and contact_id land, so a later failure never rolls
			// back what already exists — the caller retries only the failures.
			result.Failed = append(result.Failed, agent.CreateCollabSessionFailure{
				Title:  strings.TrimSpace(item.Title),
				Reason: err.Error(),
			})
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		result.Created = append(result.Created, one)
	}
	if len(result.Created) == 0 {
		if firstErr == nil {
			firstErr = fmt.Errorf("no session was created")
		}
		return result, firstErr
	}
	// The single form keeps its historical flat fields so existing callers and
	// tests read the same shape they always did.
	if len(items) == 1 {
		first := result.Created[0]
		result.TopicID = first.TopicID
		result.ContactID = first.ContactID
		result.SessionPath = first.SessionPath
		result.Purpose = first.Purpose
		result.Group = first.Group
		result.GroupID = first.GroupID
		result.Model = first.Model
		result.Scope = first.Scope
		result.ProjectRoot = first.ProjectRoot
	}
	// Task 167: a first message rides the existing mailbox path — the same
	// MailStore.Deliver the talk_to_session tool uses, drained by the same pump,
	// so there is no second delivery channel to keep in step.
	if body := strings.TrimSpace(req.Message); body != "" {
		a.queueCollabFirstMessage(&result, body, req.Delivery)
	}
	// A brand-new topic is a tree change; re-emit so the sidebar and session
	// catalog pick up the file we just wrote (sub-item B: no manual refresh).
	a.emitProjectTreeChanged()
	return result, nil
}

// createOneCollabSession creates a single collaborating session: topic, group,
// transcript, contact_id, purpose, approval mode and (when requested) the model
// pin. It is the loop body of the batch form and the whole of the single form.
func (a *App) createOneCollabSession(scope, root string, item agent.CreateCollabSessionItem, defaultApproval string) (agent.CreateCollabSessionItemResult, error) {
	title, purpose := strings.TrimSpace(item.Title), strings.TrimSpace(item.Purpose)
	if title == "" || purpose == "" {
		return agent.CreateCollabSessionItemResult{}, fmt.Errorf("title and purpose are required for every session")
	}
	group, groupID := strings.TrimSpace(item.Group), strings.TrimSpace(item.GroupID)
	if group == "" && groupID == "" {
		return agent.CreateCollabSessionItemResult{}, fmt.Errorf("group or group_id is required: an ungrouped expert session is invisible to the team view")
	}
	// Task 162: an explicit model pin is validated with the same provider/model
	// resolution the settings UI uses. A bare id is refused rather than guessed,
	// because two endpoints may expose the same model name.
	modelRef, merr := resolveRequestedCollabModel(scope, root, item.Model)
	if merr != nil {
		return agent.CreateCollabSessionItemResult{}, merr
	}
	meta, err := a.CreateTopic(scope, root, title)
	if err != nil {
		return agent.CreateCollabSessionItemResult{}, err
	}
	if group != "" || groupID != "" {
		if err := a.AddTopicToGroup(scope, root, meta.ID, groupID, group); err != nil {
			return agent.CreateCollabSessionItemResult{TopicID: meta.ID, Title: title, Purpose: purpose}, err
		}
	}

	// Create the transcript now, not on first open. The directory enumerates
	// .jsonl files, so without a file the session is invisible to
	// list_addressable_sessions and talk_to_session.
	dir := desktopSessionDir(root)
	sessionPath, ferr := createEmptySessionFile(dir, "collab")
	if ferr != nil {
		return agent.CreateCollabSessionItemResult{TopicID: meta.ID, Title: title}, fmt.Errorf("session file for %q: %w", title, ferr)
	}
	// Stamp contact_id + purpose + topic + scope onto the branch meta so the
	// directory sees a complete record immediately. This is the "创建即注册"
	// step: no pending-purpose round-trip through the pump.
	if _, perr := agent.SetSessionPurpose(sessionPath, purpose); perr != nil {
		return agent.CreateCollabSessionItemResult{TopicID: meta.ID, Title: title, SessionPath: sessionPath}, fmt.Errorf("register purpose for %q: %w", title, perr)
	}
	// Task 156.C: inherit the desktop default tool approval mode (Ask/Auto/
	// YOLO from settings) so a collab session that auto-starts a turn from a
	// cross-session message can actually run tools. A hardcoded "ask" here
	// made every remotely-triggered tool call abort with "approval aborted"
	// — nobody is present to approve a turn the user never opened.
	// Task 162 follows the same pattern for the model pin: an explicit ref is
	// written here so the session starts on it instead of on the default.
	if uerr := agent.UpdateBranchMeta(sessionPath, false, func(m *agent.BranchMeta) error {
		m.TopicID = meta.ID
		m.TopicTitle = meta.Title
		m.Scope = scope
		m.WorkspaceRoot = root
		m.ToolApprovalMode = defaultApproval
		if modelRef != "" {
			m.Model = modelRef
		}
		return nil
	}); uerr != nil {
		return agent.CreateCollabSessionItemResult{TopicID: meta.ID, Title: title, SessionPath: sessionPath}, fmt.Errorf("bind topic %q to session: %w", meta.ID, uerr)
	}

	return agent.CreateCollabSessionItemResult{
		Title:       title,
		Purpose:     purpose,
		TopicID:     meta.ID,
		ContactID:   agent.SessionContactID(sessionPath),
		SessionPath: sessionPath,
		Group:       group,
		GroupID:     groupID,
		Model:       modelRef,
		Scope:       scope,
		ProjectRoot: root,
	}, nil
}

// resolveRequestedCollabModel validates an optional `provider/model` ref against
// the configuration that governs the new session (project config for a project
// scope, user config otherwise — the same source desktopNewSessionDefaults
// uses). The empty ref means "no pin": the session keeps resolving its default
// at first open, exactly as before (task 162 acceptance 4).
func resolveRequestedCollabModel(scope, root, requested string) (string, error) {
	requested = strings.TrimSpace(requested)
	if requested == "" {
		return "", nil
	}
	prov, model, ok := strings.Cut(requested, "/")
	prov, model = strings.TrimSpace(prov), strings.TrimSpace(model)
	if !ok || prov == "" || model == "" {
		return "", fmt.Errorf("model %q must be a `provider/model` ref: a bare model id is ambiguous when two endpoints expose the same name, so the host will not pick one for you", requested)
	}
	cfg := config.LoadForEdit(config.UserConfigPath())
	if strings.TrimSpace(scope) == "project" && strings.TrimSpace(root) != "" {
		if projectCfg, cerr := config.LoadForRootReadOnly(root); cerr == nil {
			cfg = projectCfg
		}
	}
	if _, exists := cfg.Provider(prov); !exists {
		return "", fmt.Errorf("model %q names provider %q, which is not configured in this workspace", requested, prov)
	}
	if _, resolved := cfg.ResolveModel(requested); !resolved {
		return "", fmt.Errorf("provider %q does not expose model %q — check the model id in the provider settings", prov, model)
	}
	return requested, nil
}

// queueCollabFirstMessage hands the caller's first instruction to every created
// session through the collaboration mailbox (task 167). Failures are reported on
// the item, never swallowed: the session exists, so the caller can retry just the
// message with talk_to_session.
func (a *App) queueCollabFirstMessage(result *agent.CreateCollabSessionResult, body, delivery string) {
	mode := strings.TrimSpace(delivery)
	if mode == "" {
		// Creating a session WITH an instruction means "start working": a
		// followup would wait for a turn that never comes. steer keeps the
		// explicit followup available for callers who want it queued instead.
		mode = string(sessioncollab.DeliverySteer)
	}
	mailDir := config.SessionCollabMailDir()
	if strings.TrimSpace(mailDir) == "" {
		result.Failed = append(result.Failed, agent.CreateCollabSessionFailure{Title: "(first message)", Reason: "the collaboration mailbox directory is unavailable"})
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	from := a.collabCallerContactID()
	result.Delivery = mode
	for i := range result.Created {
		item := &result.Created[i]
		if strings.TrimSpace(item.ContactID) == "" {
			result.Failed = append(result.Failed, agent.CreateCollabSessionFailure{Title: item.Title, Reason: "the session has no contact_id, so it cannot receive the first message"})
			continue
		}
		msg, derr := store.Deliver(context.Background(), sessioncollab.MailMessage{
			From:     from,
			To:       item.ContactID,
			Body:     body,
			Delivery: mode,
			Hop:      0,
			ReplyTo:  from,
		})
		if derr != nil {
			result.Failed = append(result.Failed, agent.CreateCollabSessionFailure{Title: item.Title, Reason: "first message could not be queued: " + derr.Error()})
			continue
		}
		item.MessageID = msg.ID
		if result.MessageID == "" {
			result.MessageID = msg.ID
		}
		// Task 365 C5: the steer path never runs the mail pump's onDelivered
		// hook, so the very message that creates the task relationship used
		// to leave the cascade grant unregistered — the child's first
		// sensitive ask missed cascadeDelegateFor and parked locally. Bind
		// the grant here, with the same semantics as onDelivered
		// (target=recipient, source=sender). Registering is idempotent and
		// the TTL re-arms, so a later mail delivery just refreshes it.
		registerCascadeGrant(item.ContactID, from)
	}
	// Deliver now instead of waiting for the next pump tick, so a steer reaches
	// the new session while the caller is still in its turn.
	if a.sessionCollab != nil {
		a.sessionCollab.drainOnce()
	}
}

// collabCallerContactID resolves the CALLING session's collaboration address at
// call time. Task 158.B / S4: the boot-time snapshot is empty for desktop
// sessions, so the address must come from the live tab, never from startup
// state, or every message would read as coming from "(未登记)".
func (a *App) collabCallerContactID() string {
	a.mu.RLock()
	tab := a.tabs[a.activeTabID]
	a.mu.RUnlock()
	if tab == nil {
		return ""
	}
	path := strings.TrimSpace(a.currentSessionPathFor(tab))
	if path == "" {
		return ""
	}
	if id := agent.SessionContactID(path); id != "" {
		return id
	}
	if minted, err := agent.EnsureContactID(path); err == nil {
		return minted
	}
	return ""
}

// registeredCollabProjectRoots is the set of project roots the desktop already
// knows: the saved project list (what the sidebar shows) plus every project a
// live tab is open on. A root outside this set is not a project yet — creating
// a session "in" it would invent a project nobody opened.
//
// The union matters in both directions: a project the user opened but has not
// re-saved is still real, and a project persisted without an open tab is real
// too.
func (a *App) registeredCollabProjectRoots() []string {
	var roots []string
	seen := func(root string) bool {
		for _, r := range roots {
			if sameDesktopPath(r, root) {
				return true
			}
		}
		return false
	}
	for _, p := range loadProjectsFile().Projects {
		if root := strings.TrimSpace(p.Root); root != "" && !seen(root) {
			roots = append(roots, root)
		}
	}
	for _, root := range a.knownProjectRoots() {
		if root != "" && !seen(root) {
			roots = append(roots, root)
		}
	}
	return roots
}

// resolveCollabTargetScope decides WHERE a newly created collaborating session
// lands, and refuses the request when it cannot be honoured.
//
// No requested project: the caller's own scope wins, except that the global
// workspace root is not a project (task 156.B — treating it as one re-created a
// deleted "global-workspace" project).
//
// Requested project: it must be a root the desktop already knows. A typo that
// silently created a project would leave a stray project in the sidebar and a
// session in the wrong place, so the error lists what is available instead.
func resolveCollabTargetScope(callerRoot, requestedRoot string, registered []string) (string, string, error) {
	requested := strings.TrimSpace(requestedRoot)
	if requested == "" {
		if wr := strings.TrimSpace(callerRoot); wr != "" && !sameDesktopPath(wr, globalWorkspaceRoot()) {
			return "project", wr, nil
		}
		return "global", "", nil
	}
	if sameDesktopPath(requested, globalWorkspaceRoot()) {
		return "", "", fmt.Errorf("project %q is the global workspace, not a project — omit `project` to create the session in Global", requested)
	}
	for _, root := range registered {
		if sameDesktopPath(root, requested) {
			return "project", root, nil
		}
	}
	if len(registered) == 0 {
		return "", "", fmt.Errorf("project %q is not a registered project and this desktop has no projects yet — add the project first, or omit `project` to create the session in the calling session's scope", requested)
	}
	// The next step has to exist: these are the roots the caller may pass.
	// Bounded so a large list cannot flood the tool result.
	const maxListed = 10
	listed := registered
	suffix := ""
	if len(listed) > maxListed {
		listed = listed[:maxListed]
		suffix = fmt.Sprintf(" (and %d more)", len(registered)-maxListed)
	}
	return "", "", fmt.Errorf("project %q is not a registered project — pass one of: %s%s, or omit `project` to create the session in the calling session's scope",
		requested, strings.Join(listed, ", "), suffix)
}

// deleteCollabSession is the host capability behind delete_session (154-A).
//
// dryRun=true: inspect only — fill the impact report from the live tab map and
// return without touching the file. A dry run MUST NOT delete (audit F154-2: a
// prior version called the trashing path unconditionally, so "just looking"
// would move the session to trash and then claim dry_run).
//
// dryRun=false: release this process's own runtime bindings first — the same
// sequence the desktop Delete uses — so the removal guard does not refuse a
// lease we ourselves hold. Then trash, and re-emit a tree change so the
// directory and sidebar drop it immediately.
//
// The trash is manual-restore: the desktop has no automatic 30-day purge.
func (a *App) deleteCollabSession(contactID, sessionPath string, dryRun bool) (agent.DeleteSessionImpact, agent.DeleteSessionResult, error) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return agent.DeleteSessionImpact{}, agent.DeleteSessionResult{}, fmt.Errorf("session path is required")
	}
	dir := sessionDirectoryForPath(sessionPath)
	if dir == "" {
		return agent.DeleteSessionImpact{}, agent.DeleteSessionResult{}, fmt.Errorf("cannot determine the session directory for %q", sessionPath)
	}

	// Impact is computed from live state, independent of dryRun, so the dry run
	// and the real delete report the same truth.
	//
	// Task 158.D: Title comes from the SAME source the contact directory uses
	// (branch meta custom/topic title, else the file stem). The dry run used to
	// leave it empty, so the caller could not tell which conversation it was
	// about to trash — and it matched nothing a user would recognise.
	impact := agent.DeleteSessionImpact{
		ContactID:   contactID,
		SessionPath: sessionPath,
		Title:       agent.SessionDirectoryTitle(sessionPath),
	}
	// tl-1144: registry topics this delete may need to converge once the trash
	// lands — witnesses must be read BEFORE the artifacts move (the branch meta
	// sidecar, plus the tab binding the impact probe finds below).
	convTopics := map[string]bool{}
	if id := branchMetaTopicWitness(sessionPath); id != "" {
		convTopics[id] = true
	}
	a.mu.Lock()
	for _, tab := range a.tabs {
		if tab == nil || tab.Ctrl == nil {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(tab.Ctrl.SessionPath()), sessionPath) {
			continue
		}
		impact.OpenTab = true
		if status := tab.Ctrl.RuntimeStatus(); status.Running {
			impact.HasTurn = true
			impact.TurnInFlight = true
		}
		if id := strings.TrimSpace(tab.TopicID); id != "" {
			convTopics[id] = true
		}
		break
	}
	a.mu.Unlock()
	// Task 158.D: no live tab does NOT mean "nothing here". The transcript is
	// read the same way read_session_tail reads it — from the file — so a
	// session that already ran a turn (the reported case: 45s of work) is never
	// reported as empty just because nothing is bound to it right now.
	if !impact.HasTurn && agent.SessionTranscriptHasContent(sessionPath) {
		impact.HasTurn = true
	}

	if dryRun {
		return impact, agent.DeleteSessionResult{}, nil
	}

	// Real delete: release this process's own bindings first, mirroring the
	// desktop Delete (app.go:deleteSession). Without this the removal guard
	// sees a lease we hold and refuses with "in use by another Reasonix window"
	// — and the impact report never comes back. The helper also handles the
	// teardown timeout and finishDestroyHandles (audit §T2-a); the afterTrash
	// hook rides its delayed branch so the tl-1144 topic-registry convergence
	// lands exactly when the file really leaves. When the trash already
	// happened here, converge directly (locks are released by then — the
	// convergence takes its own).
	//
	// tl1305 trash 后 metadata 刷新：afterTrash 同时收口桌面 Delete 尾部的
	// 另外两步（app_session_delete.go deleteSession）——bot 自动会话映射不清
	// 会让 bot 消息继续路由向已 trash 的路径；prompt history tape 不重置会
	// 让下一条 prompt 提议引用已删会话。挂进闭包使 delayed 分支（teardown
	// 超时、文件稍后才真正离开）也在正确的时刻刷新。
	afterTrash := func() {
		a.convergeTopicsAfterSessionTrash(convTopics)
		if err := botruntime.ForgetAutoSessionMappingsForPath(sessionPath); err != nil {
			log.Printf("[desktop] clear auto bot session mapping after trash: %v", err)
		}
		a.invalidatePromptHistoryCache()
	}
	delayed, err := a.releaseSessionRuntimeForDelete(dir, sessionPath, afterTrash)
	if err != nil {
		return impact, agent.DeleteSessionResult{}, err
	}
	if !delayed {
		afterTrash()
	}

	a.removeSessionCatalogPath(sessionPath, "session_deleted")
	a.emitProjectTreeChanged()
	return impact, agent.DeleteSessionResult{
		ContactID:    contactID,
		SessionPath:  sessionPath,
		Trashed:      true,
		RestoreUntil: "manual — restore from the Trash page",
	}, nil
}

// releaseSessionRuntimeForDelete tears down this process's own controller and
// handles for a session, then trashes it. It mirrors the subset of
// app.deleteSession that the collab path needs — the desktop sequence holds
// both locks across the whole teardown + trash, and it MUST call
// finishDestroyHandles: Finish() clears the jobs manager's destroying[stem]
// marker, and that marker is what suppresses background-job notifications for
// the session. Leaving it set means a session restored from trash has its
// future progress events permanently swallowed (audit §T2-a).
//
// afterTrash (nil allowed) runs when the trash actually landed: inline on the
// sync path is NOT this function's job (the caller converges after the locks
// release), but the delayed-trash goroutine owns it — the caller has no other
// way to run something at that moment. Returns delayed=true when the trash was
// handed to the goroutine, so the caller skips its inline convergence.
func (a *App) releaseSessionRuntimeForDelete(dir, sessionPath string, afterTrash func()) (delayed bool, err error) {
	release := a.lockRuntimeMutation("delete-collab-session")
	defer release()
	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	removed, _ := a.removeSessionRuntimeBindings(dir, sessionPath)
	if err := a.prepareRemovedSessionRuntimes(removed); err != nil {
		a.closeRemainingRemovedSessionRuntimesAdmissionHeld(removed, map[control.SessionAPI]bool{})
		return false, err
	}
	destroys := a.destroyHandlesForSession(dir, sessionPath, removed)
	timedOut := waitDestroyHandles(destroys)
	a.closeRemainingRemovedSessionRuntimesAfterDestroyAdmissionHeld(removed, map[control.SessionAPI]bool{})
	if timedOut {
		// A slow teardown must not block the caller forever, but the file must
		// not be trashed out from under a still-live job either. Mark cleanup
		// pending and let the same delayed trash the desktop uses finish it.
		if err := agent.MarkCleanupPending(sessionPath, "delete"); err != nil {
			a.closeRemainingRemovedSessionRuntimesAfterDestroyAdmissionHeld(removed, map[control.SessionAPI]bool{})
			return false, err
		}
		key := filepath.Base(sessionPath)
		go delayedDesktopSessionTrash(dir, sessionPath, key, destroys, afterTrash)
		return true, nil
	}
	err = trashSessionArtifacts(dir, sessionPath, filepath.Base(sessionPath))
	finishDestroyHandles(destroys)
	if err != nil {
		a.closeRemainingRemovedSessionRuntimesAfterDestroyAdmissionHeld(removed, map[control.SessionAPI]bool{})
		return false, err
	}
	a.closeRemainingRemovedSessionRuntimesAfterDestroyAdmissionHeld(removed, map[control.SessionAPI]bool{})
	return false, nil
}
