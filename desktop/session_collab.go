package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"sort"
	"strings"
	"sync"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/safego"
	"reasonix/internal/secrets"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
)

// Session collaboration pump (task 19 / 142).
//
// talk_to_session only appends to a durable mailbox: a tool cannot drive another
// session's controller. This pump is the delivery half — it claims new mail for
// every open tab that owns a contact_id and enqueues it as a follow-up on that
// tab's inbox, where the existing idle dispatcher runs it.
//
// Scope, stated plainly: this is the ONLY live delivery path. A session with no
// open tab is not woken, and a headless/CLI process has no pump at all, so its
// mail waits. Delivery is at-least-once *for tabs that are open*: a message is
// acked only after it reached the target's inbox, and a redelivery reuses the
// message id as the inbox idempotency key, so a retry cannot duplicate a turn.
// 任务 599：周期从 sessioncollab.DeliveryPumpIntervalMS 推导——talk_to_session
// 返回体的 retryAfterMs 建议复查间隔与本 ticker 同源，编译期保证不漂移。
const sessionCollabPumpInterval = time.Duration(sessioncollab.DeliveryPumpIntervalMS) * time.Millisecond

// Task 485 P2: per-contact retry backoff for failed delivery passes. A
// refused pass is NOT acked, so without backoff the pump retried it every
// tick forever (568 WARN lines in one morning during the lease leak). The
// schedule doubles from collabRetryBackoffBase up to collabRetryBackoffMax;
// on-demand "deliver now" passes bypass it entirely.

// collabRetryCapUncapped marks the pump-level retry chain having no attempt
// ceiling (tl1747 observation field): the backoff caps at collabRetryBackoffMax
// but the chain never gives up, so the structured retry_cap reads 0 = uncapped.
const collabRetryCapUncapped = 0

type sessionCollabPump struct {
	app *App

	mu      sync.Mutex
	started bool
	stop    chan struct{}

	// retryMu guards the per-contact backoff state (task 485 P2).
	retryMu sync.Mutex
	retry   map[string]*collabRetryState

	// idleTurns is the task-569 idle-turn bridge state (per-target idle clock +
	// in-flight marks). The bridge itself is switch-gated (default off).
	idleTurns *idleTurnBridge

	// 任务887: dormant reverse-lookup cache — candidates (durable queued
	// follow-up, no runtime in this process) probed at most every
	// dormantProbeInterval; sweep passes rebuild views from it every tick.
	dormantMu      sync.Mutex
	dormantProbeAt time.Time
	dormant        []dormantQueuedTarget

	// tl1340: retention-WARN dedup state — one stale-pending WARN per message
	// per threshold window (the map is nil until the first stale hit, and is
	// dropped entirely when the mailbox drains).
	staleWarnedMu sync.Mutex
	staleWarned   map[string]time.Time
}

// contactRetryDue reports whether a pump pass may touch the contact. A
// contact with no recorded failure is always due.
func (p *sessionCollabPump) contactRetryDue(contactID string, now time.Time) bool {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	st, ok := p.retry[contactID]
	return !ok || !now.Before(st.NotBefore)
}

// deferContactRetry schedules the next attempt after another consecutive
// failure: first failure waits 5s, then doubling up to the 5-minute cap.
func (p *sessionCollabPump) deferContactRetry(contactID string, now time.Time) {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	failures := 1
	if st, ok := p.retry[contactID]; ok {
		failures = st.Failures + 1
	}
	if p.retry == nil {
		p.retry = map[string]*collabRetryState{}
	}
	p.retry[contactID] = &collabRetryState{Failures: failures, NotBefore: now.Add(collabRetryDelay(failures))}
}

// resetContactRetry clears a contact's backoff after a successful pass.
func (p *sessionCollabPump) resetContactRetry(contactID string) {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	delete(p.retry, contactID)
}

// contactRetryFailures reads a contact's current consecutive-failure count
// (0 = no active chain). Observation-only (tl1747): it never mutates the
// retry state — the structured decision records carry it as retry_attempt.
func (p *sessionCollabPump) contactRetryFailures(contactID string) int {
	p.retryMu.Lock()
	defer p.retryMu.Unlock()
	if st, ok := p.retry[contactID]; ok {
		return st.Failures
	}
	return 0
}

// logContactRetryFailed emits the contact-level failed_retrying record
// (tl1747). The retry_attempt field reads the pump's consecutive-failure
// count AFTER deferContactRetry advanced it (so the first failing pass
// reads 1); retry_cap 0 = uncapped — the backoff alone is bounded, the
// chain never gives up.
func logContactRetryFailed(p *sessionCollabPump, contactID, topicID, reason string) {
	logDeliveryDecision(slog.LevelWarn, "failed_retrying", reason, contactID, topicID,
		"retry_attempt", p.contactRetryFailures(contactID), "retry_cap", collabRetryCapUncapped)
}

// logContactRetryRecovered emits the record that closes a failure chain —
// the numerator of the retry success rate (tl1747). prev is the failed-pass
// count the chain had accumulated before this successful pass.
func logContactRetryRecovered(contactID, topicID string, prev int) {
	logDeliveryDecision(slog.LevelInfo, "delivered", "contact_retry_recovered", contactID, topicID,
		"retry_attempt", prev, "retry_cap", collabRetryCapUncapped)
}

func newSessionCollabPump(app *App) *sessionCollabPump {
	return &sessionCollabPump{app: app, idleTurns: newIdleTurnBridge()}
}

func (p *sessionCollabPump) Start() {
	p.mu.Lock()
	if p.started {
		p.mu.Unlock()
		return
	}
	p.started = true
	p.stop = make(chan struct{})
	stop := p.stop
	p.mu.Unlock()
	// 任务1017 批A：崩溃重启后立即回收 stale 锁 sidecar（不等下次取件）。
	// 2026-10-19 现场：僵死进程 21:04 崩溃退出，其 collab inbox 锁 sidecar 一路
	// 残留到 22:47 第一次取件才被清（5h24m 中的 1h43m 在重启之后）——旧回收点
	// 只挂在「锁竞争失败」与「共享读」两条路上，重启后无人取件就无人回收。
	// 两侧锁（collab-inbox 聚合锁 + mail 传输锁）各清一次；无锁、纯文件操作，
	// 防误杀边界（存活持有者一字不动）由 reclaim 内部契约保证。
	reclaimStaleCollabLockSidecarsAtBoot()
	// Task 188: the pump owns the delivery path whose last words before the
	// 2026-09-20 silent exit were "[session-collab] opened session" — wrap the
	// loop so a panic inside a delivery pass is recovered with its stack in the
	// rolling log instead of taking the whole process down unseen.
	safego.Go("sessioncollab.pump.loop", func() { p.loop(stop) })
}

func (p *sessionCollabPump) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.started {
		return
	}
	p.started = false
	if p.stop != nil {
		close(p.stop)
		p.stop = nil
	}
}

func (p *sessionCollabPump) loop(stop chan struct{}) {
	ticker := time.NewTicker(sessionCollabPumpInterval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			p.pumpTick(time.Now())
		}
	}
}

// pumpTick is one pump interval's work, extracted so tests can drive the
// gating order directly. tl1741：跨会话协作撤开关——信件泵无条件运转（原
// 默认开=行为零变化），foreground heal 顺序语义保持不变。
func (p *sessionCollabPump) pumpTick(now time.Time) {
	p.sweepForegroundTurnHeals(now)
	p.drainOnce()
}

// SessionCollabDrainResult reports one delivery pass so failures stay visible.
type SessionCollabDrainResult struct {
	Delivered int                        `json:"delivered"`
	Refused   int                        `json:"refused"`
	Targets   []SessionCollabDrainTarget `json:"targets"`
}

type SessionCollabDrainTarget struct {
	TabID     string `json:"tabId"`
	ContactID string `json:"contactId"`
	Delivered int    `json:"delivered"`
	Refused   int    `json:"refused"`
	Error     string `json:"error,omitempty"`
}

// DrainSessionCollabMail performs one delivery pass on demand. Exposed for
// tests and for a user-triggered "deliver now"; the pump calls the same code.
// On-demand passes bypass the retry backoff (task 485 P2): an explicit
// "deliver now" is the user saying try, not the pump hammering a busy lease.
func (a *App) DrainSessionCollabMail() SessionCollabDrainResult {
	if a.sessionCollab == nil {
		return SessionCollabDrainResult{}
	}
	return a.sessionCollab.drain(false)
}

func (p *sessionCollabPump) drainOnce() {
	// Task 221: re-arm the drain merge before any delivery, so a settings
	// change lands with the next pass and the queued merge sees it.
	syncCollabInboxMergeMode()
	// tl1340: with the admission gate on, the retention sweep rides every
	// pass — stranded pending mail becomes a searchable WARN without waiting
	// for someone to diff mailbox files. Gate off ⇒ no sweep, byte-identical.
	if collabAdmissionGateEnabled() {
		p.sweepStaleMailPending(time.Now())
	}
	result := p.drain(true)
	if result.Delivered == 0 && result.Refused == 0 {
		// 任务 569: the idle-turn bridge still gets its pass on quiet ticks —
		// exactly the ticks where a degraded follow-up would otherwise sit
		// forever (验收②: no queued item ⇒ no turn is opened at all).
		p.sweepIdleInboxTurns(time.Now())
		return
	}
	log.Printf("[session-collab] delivered=%d refused=%d across %d tab(s)", result.Delivered, result.Refused, len(result.Targets))
	p.sweepIdleInboxTurns(time.Now())
}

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

// applyPendingPurposes stamps purpose + contact_id onto sessions whose topic
// was created with a purpose but had no transcript yet. This is the second half
// of "create a session in a group": the first half cannot know the file path.
func (p *sessionCollabPump) applyPendingPurposes() {
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewPendingPurposeStore(mailDir)
	pending := store.List()
	if len(pending) == 0 {
		return
	}
	a := p.app
	a.mu.Lock()
	type topicTab struct {
		topicID string
		path    string
	}
	var candidates []topicTab
	for _, tab := range a.tabs {
		if tab == nil || tab.Removed || tab.Ctrl == nil {
			continue
		}
		topicID := strings.TrimSpace(tab.TopicID)
		path := strings.TrimSpace(tab.Ctrl.SessionPath())
		if topicID == "" || path == "" {
			continue
		}
		candidates = append(candidates, topicTab{topicID: topicID, path: path})
	}
	a.mu.Unlock()

	for _, c := range candidates {
		purpose, ok := pending[c.topicID]
		if !ok {
			continue
		}
		if _, err := agent.SetSessionPurpose(c.path, purpose); err != nil {
			log.Printf("[session-collab] stamp purpose on %s: %v", c.path, err)
			continue
		}
		if err := store.Clear(c.topicID); err != nil {
			log.Printf("[session-collab] clear pending purpose %s: %v", c.topicID, err)
		}
	}
}

func (p *sessionCollabPump) drain(respectBackoff bool) SessionCollabDrainResult {
	p.applyPendingPurposes()
	// Task 224 redo (user ruling): when experimental_collab_background_delivery
	// is on, the host pump does NOT stand up sessions or deliver — no new tab
	// ever appears in the tab bar. Messages stay in MailStore and are consumed
	// exclusively by the agent's drain_inbox tool. Visibility: mailbox only
	// (drain_inbox / get_session_status unreadInbox). Backpressure: none needed
	// — the pump skips entirely, so there is no deliverOne retry loop.
	if collabBackgroundDelivery() {
		return SessionCollabDrainResult{}
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return SessionCollabDrainResult{}
	}
	mail := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	pendingContacts := mail.PendingContacts()

	// Deliverability is not "is there a visible tab": a session whose runtime is
	// alive with no tab (detached) can take work exactly like an open one, and a
	// session with neither is opened so the work can land. Only if the open fails
	// does the message wait — never the other way round.
	covered := map[string]bool{}
	var result SessionCollabDrainResult
	now := time.Now()

	for _, target := range p.app.sessionCollabLiveTargets(pendingContacts) {
		covered[target.contactID] = true
		if respectBackoff && !p.contactRetryDue(target.contactID, now) {
			continue
		}
		delivered, refused, err := p.deliverToTarget(target)
		if err != nil {
			// Task 485 P2: a failed pass used to retry every pump tick (4-5s),
			// each attempt logging a WARN — the 2026-10-05 lease leak turned
			// that into 568 refused lines in half an hour. Back the contact
			// off (doubling, capped); a settled delivery resets it.
			p.deferContactRetry(target.contactID, now)
			// tl1747: the contact-level retry moment gets its structured record.
			logContactRetryFailed(p, target.contactID, target.topicID, "contact_pass_failed")
		} else {
			// tl1747: a success that closes an active failure chain is the
			// numerator of the retry success rate — one record per recovered
			// chain, carrying the failed-pass count it recovered from.
			if prev := p.contactRetryFailures(target.contactID); prev > 0 {
				logContactRetryRecovered(target.contactID, target.topicID, prev)
			}
			p.resetContactRetry(target.contactID)
		}
		result.Delivered += delivered
		result.Refused += refused
		if delivered == 0 && refused == 0 && err == nil {
			continue
		}
		entry := SessionCollabDrainTarget{
			TabID:     target.tabID,
			ContactID: target.contactID,
			Delivered: delivered,
			Refused:   refused,
		}
		if target.detached {
			entry.TabID = target.tabID + " (detached)"
		}
		if err != nil {
			entry.Error = err.Error()
			log.Printf("[session-collab] target %s contact %s: %v", entry.TabID, target.contactID, err)
		}
		result.Targets = append(result.Targets, entry)
	}

	// Nothing running for this contact: stand the session up so the next pass
	// can deliver. An open failure is logged, not acked, so the message stays.
	roster := p.app.collabRosterIndex()
	for _, contact := range pendingContacts {
		if covered[contact] {
			continue
		}
		if respectBackoff && !p.contactRetryDue(contact, now) {
			continue
		}
		id, ok := roster[contact]
		if !ok || id.Archived || strings.TrimSpace(id.SessionPath) == "" {
			continue
		}
		// 任务1206（开轮仲裁 SSOT）：补位前问仲裁层——「可开轮?谁负责」。
		// 责任方已在（可见 tab/detached/构建在飞）则让位，下一 pass 的 live
		// targets 自然接管；租约在他处不空转撞锁；认领竞争失败（桥/恢复链
		// 已在拉起）即短路——887 的「桥+drain 同窗双开」由此收口。时机未变：
		// 仍是同一循环、同一 backoff、同一 pass。
		release, gate := p.app.wakeStandUpGate(id.SessionPath, wakeClaimantDrain)
		if !gate.Granted {
			p.app.recordWakeOutcome(appstate.WakeLedgerEntry{
				SessionPath: id.SessionPath,
				ContactID:   contact,
				Claimant:    string(wakeClaimantDrain),
				Outcome:     gate.Outcome,
				Reason:      gate.Reason,
				At:          now,
			})
			continue
		}
		// Open the session so the next pass can deliver. When
		// experimental_collab_background_delivery is on, drain() already
		// returned early above — this path only runs with the switch off.
		// Task 264: with session_collab_background on, the stand-up builds a
		// DETACHED runtime (no tab in the bar — the user's final ruling);
		// delivery semantics are unchanged, the next pass lands through the
		// detached branch. Off keeps the baseline: open + auto-activate.
		open := p.app.OpenTopicSession
		if collabOpenDetached() {
			open = p.app.OpenTopicSessionDetached
		}
		if _, err := open(id.Scope, id.Workspace, id.TopicID, id.SessionPath); err != nil {
			// codeql[go/clear-text-logging] the flagged chain only carries the
			// provider env-var NAME from config validation errors, never the
			// key value; RedactError also strips any provider-echoed key text.
			p.deferContactRetry(contact, now)
			// tl1747: the stand-up failure also arms the contact's backoff, so
			// it counts as a retrying failure too (decision_reason distinguishes
			// it from a failed delivery pass).
			logContactRetryFailed(p, contact, "", "session_open_failed")
			p.app.recordWakeOutcome(appstate.WakeLedgerEntry{
				SessionPath: id.SessionPath,
				ContactID:   contact,
				Claimant:    string(wakeClaimantDrain),
				Outcome:     wakeFailed,
				Reason:      secrets.RedactError(err),
				At:          now,
			})
			release()
			log.Printf("[session-collab] cannot open session for contact %s (%s): %v", contact, id.Title, secrets.RedactError(err))
			continue
		}
		p.app.recordWakeOutcome(appstate.WakeLedgerEntry{
			SessionPath: id.SessionPath,
			ContactID:   contact,
			Claimant:    string(wakeClaimantDrain),
			Outcome:     wakeOpened,
			At:          now,
		})
		release()
		log.Printf("[session-collab] opened session %q to accept a message for contact %s (background=%v)", id.Title, contact, collabOpenDetached())
	}
	return result
}

// sessionCollabTarget is one place mail can land: a visible tab, or a detached
// runtime that outlived its tab. Reasonix's model is that closing a tab does not
// necessarily stop the work — detachedSessions holds exactly those runtimes, so
// collaboration must be able to reach them without opening a tab.
type sessionCollabTarget struct {
	tabID     string
	contactID string
	// detached marks a target with no visible tab: the controller is reached
	// through the runtime, not through inboxCtrl(tabID).
	detached bool
	// activeTab marks the currently focused tab. A followup queued into it is
	// invisible in the transcript until the turn finishes, so delivery prefers
	// a mid-turn steer.
	activeTab bool
	// topicID (task 1022) is the conversation this target's controller is
	// bound to. The cascade routeAsk screen reads it to tell a
	// heartbeat/守护线 topic (never a legal ask-responder target) from a
	// human one; empty means "unknown" and fails closed in the control layer.
	topicID string
	ctrl    control.SessionAPI
}

// deliverToTarget hands every pending message to the target and acks only what
// is settled. A delivery failure is NOT acked, so the next pass retries it, and
// the sender is told once. Acking a message before it is in the target's inbox
// would make delivery at-most-once — the failure mode where a user's task
// disappears with nothing but a local log line.
func (p *sessionCollabPump) deliverToTarget(target sessionCollabTarget) (delivered, refused int, err error) {
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return 0, 0, nil
	}
	mail := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	// tl1340: resolve the gate ONCE per target pass — roster and rosters are
	// snapshots; every message in this pass is judged against the same
	// policy inputs (determinism within a pass).
	gateOn := collabAdmissionGateEnabled()
	var admit func(sessioncollab.MailMessage) sessioncollab.AdmissionDecision
	var allow, deny []string
	var roster map[string]sessioncollab.Identity
	if gateOn {
		allow, deny = collabAdmissionLists()
		roster = p.app.collabRosterIndex()
		admit = func(msg sessioncollab.MailMessage) sessioncollab.AdmissionDecision {
			return resolveCollabAdmissionDecision(msg, roster, allow, deny)
		}
	}
	return runCollabDelivery(mail, target.contactID, collabDelivery{
		Enqueue: func(msg sessioncollab.MailMessage, body string, forceFollowup bool) (bool, error) {
			return p.deliverOne(target, msg, body, forceFollowup)
		},
		Notify: p.notifySenderOnce,
		// 任务894：无需行动回执（steer 降级等）走 UI 通知层，不注入模型。
		NotifySilent: p.silenceSenderNotice,
		DeriveHop:    p.verifyHop,
		Render:       sessionCollabDeliveryText,
		// 任务585: a settled 570 receipt proves a prior pass handed this message
		// over already — re-claiming it after a restart must not re-inject it.
		SettledReceipt: func(msg sessioncollab.MailMessage) string {
			if r, ok := mail.DeliveryReceipt(msg.ID); ok && sessioncollab.DeliveryReceiptSettled(r.Outcome) {
				return r.Outcome
			}
			return ""
		},
		// 任务 570 c1: every settle outcome lands in the receipt store, so the
		// sender can query the truth by message id instead of trusting the
		// "queued" green light.
		RecordReceipt: p.recordDeliveryReceipt,
		// Task 225: a settled delivery binds the target's approval prompts to
		// this sender for the grant window — the task-source registration the
		// cascade delegate resolves later.
		OnDelivered: func(msg sessioncollab.MailMessage) { registerCascadeGrant(msg.To, msg.From) },
		// tl1340: the admission code gate + structured decision log ride the
		// experimental_collab_admission_gate switch; admit=nil/observ=false
		// keeps the legacy path byte-identical.
		Admit:      admit,
		Observ:     gateOn,
		TopicLabel: target.topicID,
	})
}

// recordDeliveryReceipt persists one message's settle outcome (任务 570 c1).
// Best-effort: a receipt failure never changes the delivery decision — the
// message itself is already settled or still pending at this point, and the
// pump logs the loss so it is not silent.
func (p *sessionCollabPump) recordDeliveryReceipt(msg sessioncollab.MailMessage, outcome, detail string) {
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	if err := store.RecordDeliveryReceipt(context.Background(), sessioncollab.DeliveryReceipt{
		MessageID: msg.ID,
		From:      msg.From,
		To:        msg.To,
		Delivery:  msg.Delivery,
		Outcome:   outcome,
		Detail:    detail,
	}); err != nil {
		log.Printf("[session-collab] delivery receipt for %s (%s): %v", msg.ID, outcome, err)
	}
}

// inboxDispatchExhausted surfaces the 任务579 controller-side retry exhaustion
// (runtime unpublished, bounded 5/15/45s budget spent) as a 任务570 delivery
// receipt — get_message_status can then answer the sender truthfully instead
// of the queued_followup green light standing forever. The idle-turn bridge
// records the same outcome from its own budget; the latest write wins.
// Best-effort: the item itself stays queued in the inbox, never dropped.
func (a *App) inboxDispatchExhausted(info control.InboxDispatchExhausted) {
	if info.CollabMsgID == "" {
		return // local queue entry: no mail message to answer
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	detail := fmt.Sprintf("目标空闲开轮尝试 %d 次未成功（%v）；消息仍保留在目标会话收件箱队列，未丢失，可人工重试", info.Attempts, info.Err)
	if err := store.RecordDeliveryReceipt(context.Background(), sessioncollab.DeliveryReceipt{
		MessageID: info.CollabMsgID,
		From:      strings.TrimPrefix(info.Source, "collab:"),
		To:        info.CollabMailTo,
		Outcome:   sessioncollab.ReceiptOpenRetryExhausted,
		Detail:    detail,
		Attempts:  info.Attempts,
	}); err != nil {
		log.Printf("[session-collab] dispatch exhaustion receipt for %s: %v", info.CollabMsgID, err)
	}
	// tl1340 ③: the queued_followup → exhausted moment gets its structured
	// decision record (why this message will not move, and for whom).
	// tl1747: exhaustion is one of the three counted reliability outcomes, so
	// the record no longer rides the admission gate switch; retry_cap names
	// the controller's bounded budget (5/15/45s = 3 retries).
	lastErr := ""
	if info.Err != nil {
		lastErr = info.Err.Error()
	}
	logDeliveryDecision(slog.LevelWarn, "degraded", "open_retry_exhausted", info.CollabMailTo, "",
		"msg_id", info.CollabMsgID,
		"source", info.Source,
		"item_id", info.ItemID,
		"attempts", info.Attempts,
		"retry_cap", control.InboxRuntimeRetryAttempts,
		"err", lastErr)
}

// verifyHop derives the chain depth from the thread the message answers instead
// of trusting the number the sender typed. A reply that names a parent thread
// gets parent.Hop+1 — mechanically, so a relay cannot declare itself a first
// hop. A message that claims to be a reply but carries no resolvable parent is
// refused, because its depth is unverifiable.
//
// Residual, stated plainly: a sender that fabricates a brand-new thread (no
// parent) legitimately starts a new chain at hop 0. That is a new conversation,
// not a hidden relay, but it does mean the ceiling bounds *threaded* chains
// rather than every possible message.
func (p *sessionCollabPump) verifyHop(msg sessioncollab.MailMessage) (int, error) {
	isReply := msg.ThreadID != "" && msg.ThreadID != msg.ID
	if !isReply {
		if msg.Hop > 0 {
			// Claiming depth without a parent to derive it from.
			return 0, fmt.Errorf("hop=%d claimed but threadId does not name a parent", msg.Hop)
		}
		return 0, nil
	}
	if strings.TrimSpace(msg.From) == "" {
		return 0, fmt.Errorf("reply has no sender to resolve thread %s", msg.ThreadID)
	}
	mailDir := config.SessionCollabMailDir()
	// Task 194 + 156.B: the predicates (thread must live in the sender's own mailbox,
	// and must have been opened by the peer being answered) live in sessioncollab so the
	// tool layer and this pump cannot drift apart.
	parent, _, perr := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit()).ResolveReplyParent(msg)
	if perr != nil {
		return 0, perr
	}
	derived := parent.Hop + 1
	if derived > sessionCollabHopLimit() {
		return derived, errSessionCollabHopExhausted
	}
	return derived, nil
}

// notifySenderOnce writes a status note back to the sender's mailbox at most
// once per (message, kind), so a target that stays unavailable for hours does
// not turn into a mail flood while still never being silent.
func (p *sessionCollabPump) notifySenderOnce(msg sessioncollab.MailMessage, kind, note string) {
	if strings.TrimSpace(msg.From) == "" {
		return
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	if !store.MarkNotified(msg.From, msg.ID+":"+kind) {
		log.Printf("[session-collab] %s notice for %s already sent", kind, msg.ID)
		return
	}
	log.Printf("[session-collab] %s for message %s from %s", kind, msg.ID, msg.From)
	// 任务548 P0-2（死信可达）：状态通知必须走「新链形态」——不拷回原消息的
	// Hop/ThreadID。历史形态把 Hop+ThreadID 原样拷回且 From 留空，通知自身在
	// 发送方的泵会被 verifyHop 二次拒收（threadId 非空 ⇒ 视为 reply，而 reply
	// 无 From ⇒ "reply has no sender"；threadId 为空而 hop>0 ⇒ "claimed but
	// no parent"）——2026-10-06 事故里四封拒收通知全数如此，派活方对「消息
	// 被拒」永久失聪。新链形态（Hop=0、threadId 留空、From=目标 contact）
	// isReply=false 且 hop=0，必过溯源门；原 messageId 与拒因已在正文里。
	// 代价：同步 wait 不再按 threadId 提前命中状态通知，会等满超时后在本通知
	// 落邮箱时读到——换来的是死信信号在一切拒收场景下可达。
	if _, err := store.Deliver(context.Background(), sessioncollab.MailMessage{
		From:    msg.To, // 目标会话（泵所在方）是通知的真实来源
		To:      msg.From,
		Body:    note,
		Hop:     0,
		ReplyTo: "",
		Kind:    "system", // 任务461 P8 ②：平台状态通知自动已读，不顶未读数
	}); err != nil {
		log.Printf("[session-collab] %s notice to %s failed: %v", kind, msg.From, err)
	}
}

// silenceSenderNotice (任务894) 是无需行动回执的降级通道：通知对人必须仍
// 可见（静默 ≠ 不可见），但绝不成为独立的模型消息（这正是本任务要省掉的
// 轮次成本）。可见面按可达性排序：
//  1. 570 回执存储——同一结算点已写入，get_message_status(messageId) 按 id
//     可查，跨进程/跨机器通用（talk_to_session 返回值就带 messageId）；
//  2. Notice 事件——发送方是本窗口存活会话时，打进它所在 tab 的事件通道
//     （UI 通知层，人可见、模型不可见）；
//  3. 日志行。
//
// 反向守卫（漏行动拦截）：需行动结局走到这里是调用点分级错误——静默会吞掉
// 发送方的行动信号，所以大声记日志并回退到注入通道（notifySenderOnce），
// 宁可多一个轮次也不丢行动。
func (p *sessionCollabPump) silenceSenderNotice(msg sessioncollab.MailMessage, kind, outcome, text string) {
	if sessioncollab.ReceiptNeedsAction(outcome) {
		log.Printf("[session-collab] WARN misrouted %s notice for %s (outcome=%s): action-needed tier must inject — falling back to the sender mailbox channel", kind, msg.ID, outcome)
		p.notifySenderOnce(msg, kind, text)
		return
	}
	log.Printf("[session-collab] %s for message %s settled without sender action — UI notice layer only (no model injection)", kind, msg.ID)
	if p.app == nil {
		return
	}
	for _, t := range p.app.sessionCollabLiveTargets(nil) {
		if t.contactID != msg.From || t.tabID == "" {
			continue
		}
		p.app.noticeCodeForTab(t.tabID, event.LevelInfo, event.NoticeCodeCollabDeliverySilent, text)
		return
	}
	// 发送方不在本窗口（另一进程/机器，或已关闭）：本侧的义务只有日志与
	// 570 回执——发送方按 messageId 用 get_message_status 查终态。
}

// deliverOne hands one message to the target. It reports whether a steer
// actually injected, so the caller can tell the sender when it degraded. A
// detached target is reached through its controller — there is no visible tab
// to address by id. forceFollowup (tl1340) is the admission gate's inferred
// verdict: the message lands as a queued follow-up regardless of its delivery
// mode — no mid-turn steer is attempted.
func (p *sessionCollabPump) deliverOne(target sessionCollabTarget, msg sessioncollab.MailMessage, body string, forceFollowup bool) (bool, error) {
	// Task 309: the idempotency key defaults to content-based (from, thread,
	// body) — a retried send mints a fresh msg.ID but must dedup onto the
	// original delivery, and the pump's own redelivery of the same mail lands
	// on the same key too. The store still rejects differing content under
	// one key. [agent] session_collab_mail_idempotent_default=false restores
	// the per-message key (no content dedup).
	idem := "collab:" + msg.ID
	if config.SessionCollabMailIdempotentEnabled() {
		sum := sha256.Sum256([]byte(msg.From + "\x00" + msg.ThreadID + "\x00" + strings.TrimSpace(msg.Body)))
		idem = "collab:" + msg.From + ":" + msg.ThreadID + ":" + hex.EncodeToString(sum[:8])
	}
	// Task 221: stamp the sender into the envelope Source so the drain-time
	// merge can group by sender structurally ("collab:<contactID>") instead of
	// parsing the rendered header text.
	source := "collab:" + msg.From
	if target.detached {
		if target.ctrl == nil {
			return false, fmt.Errorf("detached runtime has no controller")
		}
		if msg.Delivery != string(sessioncollab.DeliverySteer) || forceFollowup {
			_, err := p.app.enqueueInboxWithControllerSource(target.tabID, target.ctrl, sessioninbox.IntentFollowup, body, body, nil, idem, false, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
			return false, collabAdmissionErr(err)
		}
		receipt, err := p.app.enqueueInboxWithControllerSource(target.tabID, target.ctrl, sessioninbox.IntentSteer, body, body, nil, idem, true, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
		if err != nil {
			return false, collabAdmissionErr(err)
		}
		steered := sessionCollabReceiptSteered(receipt.Disposition)
		if !steered {
			log.Printf("[session-collab] steer degraded to follow-up for %s (disposition=%s)", msg.To, receipt.Disposition)
			p.logSteerDegraded(target, msg, receipt.Disposition)
		}
		return steered, nil
	}
	// A followup queued into a tab that is already running a turn is invisible
	// in the transcript until that turn finishes — and the user sees nothing.
	// When the target is the currently active tab, steer it mid-turn so the
	// message is rendered immediately. The existing steer path already falls
	// back to a queued follow-up when the target cannot take a steer, so this
	// degrades safely.
	ctrl, ctrlErr := p.app.inboxCtrl(target.tabID)
	if ctrlErr != nil {
		return false, ctrlErr
	}
	if forceFollowup || (msg.Delivery != string(sessioncollab.DeliverySteer) && !target.activeTab) {
		_, err := p.app.enqueueInboxWithControllerSource(target.tabID, ctrl, sessioninbox.IntentFollowup, body, body, nil, idem, false, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
		return false, collabAdmissionErr(err)
	}
	receipt, err := p.app.enqueueInboxWithControllerSource(target.tabID, ctrl, sessioninbox.IntentSteer, body, body, nil, idem, true, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
	if err != nil {
		// Steer rejected: fall back to a queued follow-up so the message is not lost.
		if msg.Delivery != string(sessioncollab.DeliverySteer) {
			_, ferr := p.app.enqueueInboxWithControllerSource(target.tabID, ctrl, sessioninbox.IntentFollowup, body, body, nil, idem, false, "", "", source, msg.ReceiptRequested, msg.ID, msg.To)
			if ferr != nil {
				return false, collabAdmissionErr(ferr)
			}
			return false, nil
		}
		return false, collabAdmissionErr(err)
	}
	steered := sessionCollabReceiptSteered(receipt.Disposition)
	if !steered {
		log.Printf("[session-collab] steer degraded to follow-up for %s (disposition=%s)", msg.To, receipt.Disposition)
		p.logSteerDegraded(target, msg, receipt.Disposition)
	}
	return steered, nil
}

// logSteerDegraded is the tl1340 structured record for an admission that
// degraded from a steer to a queued follow-up inside deliverOne (disposition
// detail lives here; the caller's degraded record names the outcome class).
// Gate-off pump passes emit nothing new.
func (p *sessionCollabPump) logSteerDegraded(target sessionCollabTarget, msg sessioncollab.MailMessage, disposition string) {
	if !collabAdmissionGateEnabled() {
		return
	}
	logDeliveryDecision(slog.LevelWarn, "degraded", "steer_admission_degraded", target.contactID, target.topicID,
		"msg_id", msg.ID, "from", msg.From, "disposition", disposition)
}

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
	add := func(ids []sessioncollab.Identity, workspace, scope string, archived bool) {
		for _, id := range ids {
			key := strings.ToLower(id.SessionPath)
			if seen[key] {
				continue
			}
			seen[key] = true
			id.Workspace = workspace
			id.Scope = scope
			id.Archived = archived
			out = append(out, id)
		}
	}
	add(sessioncollab.ScanDirMeta(config.SessionDir(), "", load), "", "global", false)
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
			add([]sessioncollab.Identity{id}, resolvedRoot, resolvedScope, false)
		}
	}
	add(sessioncollab.ScanDirMeta(config.ArchiveDir(), "", load), "", "global", true)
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
		target.ctrl.Cancel()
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
