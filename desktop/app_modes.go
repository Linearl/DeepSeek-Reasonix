package main

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// Approve answers a pending approval_request by ID: allow runs the call, session
// also remembers the grant for the rest of the session.
func (a *App) Approve(id string, allow, session, persist bool) {
	ctrl := a.ctrlByTabID("")
	if ctrl != nil {
		ctrl.Approve(id, allow, session, persist)
	}
}

// ApproveTab is like Approve but scoped to a specific tab.
func (a *App) ApproveTab(tabID, id string, allow, session, persist bool) {
	ctrl := a.ctrlForRuntimeTabID(tabID)
	if ctrl != nil {
		ctrl.Approve(id, allow, session, persist)
	}
}

// ResolvePlanDecision answers a Plan card while preserving whether the user
// chose to start execution, revise the plan, or exit without executing.
func (a *App) ResolvePlanDecision(id, action string) error {
	ctrl := a.ctrlByTabID("")
	if ctrl == nil {
		return fmt.Errorf("no active session")
	}
	return ctrl.ResolvePlanDecision(id, control.PlanDecisionAction(action))
}

// ResolvePlanDecisionTab is like ResolvePlanDecision but scoped to a runtime
// tab so a delayed bridge call cannot answer a prompt in another tab.
func (a *App) ResolvePlanDecisionTab(tabID, id, action string) error {
	ctrl := a.ctrlForRuntimeTabID(tabID)
	if ctrl == nil {
		return fmt.Errorf("no active session")
	}
	return ctrl.ResolvePlanDecision(id, control.PlanDecisionAction(action))
}

// ResolveRecovery answers an Auto Guard card. action is continue|revise. For
// revise, feedback is steered into the
// agent and the pending mutation is refused in the same operation.
func (a *App) ResolveRecovery(id, action, feedback string) error {
	return a.ResolveRecoveryTab("", id, action, feedback)
}

// ResolveRecoveryTab is like ResolveRecovery but scoped to a specific tab.
func (a *App) ResolveRecoveryTab(tabID, id, action, feedback string) error {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil {
		return fmt.Errorf("no active session")
	}
	return ctrl.ResolveRecovery(id, agent.RecoveryAction(action), feedback)
}

// SetRecoveryCheckpointEnabled is retained as a no-op Wails surface for older
// generated frontends. Auto Guard is always built into Auto.
func (a *App) SetRecoveryCheckpointEnabled(_ bool) {}

// SetRecoveryCheckpointEnabledTab is retained as a no-op Wails surface.
func (a *App) SetRecoveryCheckpointEnabledTab(_ string, _ bool) {}

// RecoveryCheckpointEnabled is retained for older generated frontends. Auto
// Guard is always built into Auto, so it always reports true.
func (a *App) RecoveryCheckpointEnabled() bool {
	return true
}

// RecoveryCheckpointEnabledTab is the tab-scoped compatibility alias.
func (a *App) RecoveryCheckpointEnabledTab(_ string) bool {
	return true
}

// ReplayPendingPrompts asks every tab's controller to re-emit any approval/ask
// prompt that is currently blocking its run loop. The frontend calls this once
// its event subscription is live (on load/reconnect) so a session that was
// already awaiting confirmation rebuilds its modal instead of showing a
// "waiting" status with no way to answer — and no way to stop.
func (a *App) ReplayPendingPrompts() {
	a.mu.RLock()
	tabs := a.runtimeTabsLocked()
	ctrls := make([]control.SessionAPI, 0, len(tabs))
	for _, t := range tabs {
		if t.Ctrl != nil {
			ctrls = append(ctrls, t.Ctrl)
		}
	}
	a.mu.RUnlock()
	for _, ctrl := range ctrls {
		ctrl.ReplayPendingPrompts()
	}
}

// ReplayPendingPromptsForTab re-emits only the prompt owned by tabID. Tab
// switches use this scoped form so a background session's ask/approval cannot
// depend on whichever tab happens to be backend-active when the replay RPC
// arrives. ReplayPendingPrompts remains bound for reconnect compatibility.
func (a *App) ReplayPendingPromptsForTab(tabID string) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl != nil {
		ctrl.ReplayPendingPrompts()
	}
}

// SetPlanMode toggles the plan-first workflow while preserving the current
// tool-approval posture and sandbox settings.
func (a *App) SetPlanMode(on bool) {
	a.setPlanModeForTab("", on)
}

func (a *App) setPlanModeForTab(tabID string, on bool) {
	if on {
		a.SetCollaborationModeForTab(tabID, "plan")
		return
	}
	a.SetCollaborationModeForTab(tabID, "normal")
}

// SetMode applies a composer gating mode ("plan" | "yolo" | "plan-yolo" |
// anything else =
// normal) in one call, so a turn submitted right after the switch can't race a
// half-applied plan/tool-auto-approval pair.
func (a *App) SetMode(mode string) {
	a.SetModeForTab("", mode)
}

// SetModeForTab returns the pending approval prompt ids the switch
// auto-allowed, so the frontend dismisses exactly those cards and keeps the
// ones the backend still holds (plan/memory/sandbox-escape never drain, and
// auto keeps approvals an allow policy would not cover — #6432).
func (a *App) SetModeForTab(tabID, mode string) []string {
	tab := a.tabByID(tabID)
	if tab == nil {
		return nil
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	normalized := normalizeTabMode(mode)
	a.mu.Lock()
	if a.tabs[tab.ID] != tab {
		a.mu.Unlock()
		return nil
	}
	rotateApprovalRevision(tab)
	tab.Mode = normalized
	tab.ToolApprovalMode = normalizeToolApprovalMode(tab.ToolApprovalMode)
	if tabModeHasAutoApproveTools(normalized) {
		tab.ToolApprovalMode = control.ToolApprovalYolo
	} else if tab.ToolApprovalMode == control.ToolApprovalYolo {
		tab.ToolApprovalMode = control.ToolApprovalAsk
	}
	// tl1795 audit finding: this legacy setter bypassed the task-325 reverse
	// linkage — "normal"/"plan" under a holding autopilot flipped approval to
	// ask and left the unattended flag standing (the exact stale-posture
	// shape tl1795 closes on the tier path). Same fail-closed family, same
	// live-posture drop.
	autopilotClosed := closeAutopilotForOffYolo(tab, tab.ToolApprovalMode)
	ctrl := tab.Ctrl
	approvalMode := tab.ToolApprovalMode
	tabIDForSave := tab.ID
	a.mu.Unlock()
	if autopilotClosed {
		a.noticeCodeForTab(tabIDForSave, event.LevelWarn, NoticeCodeAutopilotClosedOffYolo, autopilotClosedOffYoloText)
		dropAutopilotLivePosture(ctrl)
	}
	drained := applyTabModeToController(ctrl, normalized)
	drained = append(drained, applyTabToolApprovalModeToController(ctrl, approvalMode)...)
	a.mu.Lock()
	if a.tabs[tabIDForSave] == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	return drained
}

// modeApplier / toolApprovalApplier are the drained-id-reporting variants of
// SessionAPI's SetMode / SetToolApprovalMode. Asserted optionally so test
// fakes implementing the plain SessionAPI keep compiling (they report nil).
type modeApplier interface {
	ApplyMode(plan, autoApproveTools bool) []string
}

type toolApprovalApplier interface {
	ApplyToolApprovalMode(mode string) []string
}

func applyTabModeToController(ctrl control.SessionAPI, mode string) []string {
	if ctrl == nil {
		return nil
	}
	plan, yolo := false, false
	switch normalizeTabMode(mode) {
	case "plan":
		plan = true
	case "yolo":
		yolo = true
	case "plan-yolo":
		plan, yolo = true, true
	}
	if applier, ok := ctrl.(modeApplier); ok {
		return applier.ApplyMode(plan, yolo)
	}
	ctrl.SetMode(plan, yolo)
	return nil
}

func applyTabToolApprovalModeToController(ctrl control.SessionAPI, mode string) []string {
	if ctrl == nil {
		return nil
	}
	mode = normalizeToolApprovalMode(mode)
	if applier, ok := ctrl.(toolApprovalApplier); ok {
		return applier.ApplyToolApprovalMode(mode)
	}
	ctrl.SetToolApprovalMode(mode)
	return nil
}

func normalizeCollaborationMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "plan":
		return "plan"
	case "goal":
		return "goal"
	case "autopilot":
		return "autopilot"
	default:
		return "normal"
	}
}

func (a *App) SetCollaborationMode(mode string) {
	a.SetCollaborationModeForTab("", mode)
}

// SetComposerProfileForTab applies the controller-facing profile axes under one
// turn gate. Frontends use this before submit and after controller rebuilds so a
// turn cannot observe collaboration, approval, and goal from different UI
// generations.
func (a *App) SetComposerProfileForTab(tabID, collaborationMode, toolApprovalMode, goal string) ([]string, error) {
	if a.registry.IsTab(tabID) {
		return []string{}, nil
	}
	return setLocalComposerProfile(a, a.tabByID(tabID), collaborationMode, &toolApprovalMode, goal, nil)
}

func setLocalComposerProfile(a *App, tab *WorkspaceTab, collaborationMode string, approval *string, goal string, owner *localReceiptOwner) ([]string, error) {
	collaborationMode = normalizeCollaborationMode(collaborationMode)
	goal = strings.TrimSpace(goal)

	if tab == nil {
		return []string{}, fmt.Errorf("tab is no longer available")
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	if owner != nil && !owner.controllerPathMatches() {
		return []string{}, errVirtualBindingChanged
	}
	var toolApprovalMode string
	if approval == nil {
		// A collaboration-only request may arrive after a newer approval choice.
		// Mirror the live controller under the turn gate without reapplying it.
		toolApprovalMode = a.tabRuntimeSnapshot(tab).CurrentToolApprovalMode()
	} else {
		toolApprovalMode = normalizeToolApprovalMode(*approval)
	}

	if owner != nil && collaborationMode == "autopilot" {
		return startGatewayAutopilot(a, owner, approval, goal)
	}
	a.mu.Lock()
	if err := acceptPolicyWriteLocked(a, tab, owner); err != nil {
		a.mu.Unlock()
		return nil, err
	}
	tab.ToolApprovalMode = toolApprovalMode
	// Task 325 reverse linkage: a composer profile that would pair autopilot
	// with a non-yolo approval posture turns autopilot off instead (same
	// fail-closed direction as SetToolApprovalModeForTab).
	autopilotClosed := closeAutopilotForOffYolo(tab, toolApprovalMode)
	exitRemote := owner != nil && collaborationMode == "normal" && closeAutopilotForTier(tab)
	if goal != "" {
		tab.Goal = goal
		tab.Mode = tabModeFromAxes(false, toolApprovalMode == control.ToolApprovalYolo)
	} else {
		tab.Goal = ""
		tab.Mode = tabModeFromAxes(collaborationMode == "plan", toolApprovalMode == control.ToolApprovalYolo)
	}
	ctrl := tab.Ctrl
	mode := tab.Mode
	goal = tab.Goal
	tabIDForSave := tab.ID
	a.mu.Unlock()

	if autopilotClosed {
		a.noticeCodeForTab(tabIDForSave, event.LevelWarn, NoticeCodeAutopilotClosedOffYolo, autopilotClosedOffYoloText)
		// tl1795: the tab-side reverse linkage cleared tab.Autopilot; the live
		// controller must drop its construction-time autopilot posture in the
		// same switch, or the ask chain keeps the unattended timers armed.
		dropAutopilotLivePosture(ctrl)
	}
	if exitRemote {
		dropAutopilotLivePosture(ctrl)
	}
	if ctrl != nil {
		ctrl.SetPlanMode(tabModeHasPlan(mode))
	}
	var drained []string
	if approval != nil {
		drained = applyTabToolApprovalModeToController(ctrl, toolApprovalMode)
	}
	syncTabGoalToController(ctrl, goal)

	a.mu.Lock()
	if a.tabs[tabIDForSave] == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	if drained == nil {
		return []string{}, nil
	}
	return drained, nil
}

func (a *App) SetCollaborationModeForTab(tabID, mode string) {
	tab := a.tabByID(tabID)
	if tab == nil {
		return
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	mode = normalizeCollaborationMode(mode)
	approvalMode := a.tabRuntimeSnapshot(tab).CurrentToolApprovalMode()
	a.mu.Lock()
	if a.tabs[tab.ID] != tab {
		a.mu.Unlock()
		return
	}
	rotateApprovalRevision(tab)
	// Task 465 two-axis matrix: dim-2 switches seed the autopilot fields from
	// the tab's current values; the task-544 auto-continue switch rides along
	// (tl2362) — the autopilot branch re-judges via gateRestoredAutopilotDefaults.
	autopilotOn, autopilotRuntime, autopilotGrace := tab.Autopilot, tab.AutopilotMaxRuntime, tab.AutopilotApprovalGrace
	autopilotAskEnabled, autopilotAskWait := tab.AutopilotAskTimeoutEnabled, tab.AutopilotAskWait
	autopilotAskAutoContinue := tab.AutopilotAskAutoContinue
	// Remember whether autopilot was on before this switch so the [tab-mode]
	// switch log carries the before/after edge (task 806).
	wasAutopilot := tab.Autopilot
	// Task 325 legacy refusal flag: the tier switch no longer refuses (task 465
	// auto-satisfies), so this stays false on the composer path; the field
	// remains in the X4 判据锚 log line for schema stability.
	autopilotRefused := false
	// Task 465: the tier switch auto-satisfied the yolo precondition instead of
	// refusing; assumedYolo marks that decision for the log/notice record.
	assumedYolo := false
	switch mode {
	case "plan":
		tab.Mode = tabModeFromAxes(true, approvalMode == control.ToolApprovalYolo)
		tab.Goal = ""
	case "goal":
		tab.Mode = tabModeFromAxes(false, approvalMode == control.ToolApprovalYolo)
	case "autopilot":
		// The bound comes from the [desktop] preferences; without one autopilot
		// stays off - the same refusal the CLI makes - and the tier falls back
		// rather than starting an unbounded unattended run.
		prefOn, prefRuntime, prefGrace, prefAskEnabled, prefAskWait, prefAskAutoContinue := desktopAutopilotDefaults()
		effectiveApproval := approvalMode
		if prefOn && !autopilotGateAllowed(approvalMode) {
			effectiveApproval = control.ToolApprovalYolo
			assumedYolo = true
		}
		autopilotOn, autopilotRuntime, autopilotGrace, autopilotAskEnabled, autopilotAskWait, autopilotAskAutoContinue = gateRestoredAutopilotDefaults(prefOn, prefRuntime, prefGrace, prefAskEnabled, prefAskWait, prefAskAutoContinue, effectiveApproval)
		if autopilotOn {
			// dim-2 (plan/goal) survives the tier switch: goal × autopilot is a
			// legal product state (the goal guard works unattended too); approval
			// is pinned to yolo (autopilot implies yolo).
			tab.Mode = tabModeFromAxes(tabModeHasPlan(tab.Mode), true)
			tab.ToolApprovalMode = control.ToolApprovalYolo
		} else {
			// Preference off: leave the posture untouched and drop back out of
			// the tier (bounds stay zeroed — an unbounded run is never implicit).
			tab.Mode = tabModeFromAxes(tabModeHasPlan(tab.Mode), approvalMode == control.ToolApprovalYolo)
			autopilotOn, autopilotRuntime, autopilotGrace = false, 0, 0
			autopilotAskEnabled, autopilotAskWait = false, 0
		}
		// X4 判据锚: every input and the outcome in one line, so "did my
		// autopilot toggle actually land" is answerable from desktop.log alone.
		// assumed_yolo is the task-465 decision record.
		slog.Info("desktop: autopilot toggle", "tab", tab.ID, "preference_on", prefOn, "approval_mode", approvalMode,
			"applied", autopilotOn, "refused_requires_yolo", autopilotRefused, "assumed_yolo", assumedYolo, "max_runtime", autopilotRuntime.String())
	default:
		tab.Mode = tabModeFromAxes(false, approvalMode == control.ToolApprovalYolo)
		tab.Goal = ""
	}
	tab.Autopilot = autopilotOn
	tab.AutopilotMaxRuntime = autopilotRuntime
	tab.AutopilotApprovalGrace = autopilotGrace
	tab.AutopilotAskTimeoutEnabled = autopilotAskEnabled
	tab.AutopilotAskWait = autopilotAskWait
	tab.AutopilotAskAutoContinue = autopilotAskAutoContinue
	// tl2136：决策模式注入不再挂切档信号（消息侧 arm/pending 状态机已拆），
	// 块改 system prompt 尾部恒注入（internal/boot applyPromptTailBlocks），
	// 全部模式一致。
	ctrl := tab.Ctrl
	goal := tab.Goal
	plan := tabModeHasPlan(tab.Mode)
	tabIDForSave := tab.ID
	// Task 806 (P2): the collaboration axis had no switch log — the 2026-10-12
	// ask 事故的唯一悬案就是"模式从哪条入口切成了什么"无法定案. One line per
	// switch: target mode plus the before/after autopilot and approval posture,
	// joinable with the approval-axis line by the [tab-mode] tag.
	slog.Info("[tab-mode] collaboration mode switch", "tab", tabIDForSave, "mode", mode,
		"autopilot_pre", wasAutopilot, "autopilot_post", autopilotOn, "approval_post", tab.ToolApprovalMode)
	a.mu.Unlock()
	a.applyCollabModeEffects(tab, tabIDForSave, ctrl, plan, goal, autopilotOn, wasAutopilot, autopilotRefused, assumedYolo)
}

// applyCollabModeEffects fires the user-visible notices and the controller
// posture apply for a collaboration-mode switch. Callers have released a.Mu.
func (a *App) applyCollabModeEffects(tab *WorkspaceTab, tabIDForSave string, ctrl control.SessionAPI, plan bool, goal string, autopilotOn, wasAutopilot, autopilotRefused, assumedYolo bool) {
	if autopilotRefused {
		// Task 325: the refusal tells the user exactly which switch to flip.
		a.noticeCodeForTab(tabIDForSave, event.LevelWarn, NoticeCodeAutopilotRequiresYolo, autopilotRequiresYoloText)
	}
	if wasAutopilot && !autopilotOn {
		// tl1795: the engagement path can clear tab.Autopilot (preference off /
		// no runtime bound) while a live controller still carries the
		// construction-time autopilot posture — drop it here too, or the next
		// ask arms the unattended timers behind an attended tab.
		dropAutopilotLivePosture(ctrl)
	}
	if !wasAutopilot && autopilotOn {
		// tl1804: the mirror join direction. The tier switch wrote
		// tab.Autopilot and the five runtime fields above (under turnStartMu),
		// but the live controller kept its construction-time attended posture
		// until the next rebuild — the ask chain waited attended waits in a
		// session the user had just handed to a run with nobody watching. Arm
		// the unattended posture here so reversible asks auto-decide and
		// high-risk asks run the autopilot timeout semantics from the next ask
		// on, without touching the leave direction above (tl1795 semantics
		// byte-for-byte).
		armAutopilotLivePosture(ctrl, tab)
	}
	if assumedYolo && autopilotOn {
		// Task 465 decision record (user-visible half): the tier switch moved
		// approval to yolo by itself; the live controller must carry that
		// posture or the turn stacks ask prompts (#6432: nothing drains).
		a.noticeCodeForTab(tabIDForSave, event.LevelInfo, NoticeCodeAutopilotAssumedYolo, autopilotAssumedYoloText)
		_ = applyTabToolApprovalModeToController(ctrl, control.ToolApprovalYolo)
	}
	if ctrl != nil {
		ctrl.SetPlanMode(plan)
		syncTabGoalToController(ctrl, goal)
	}
	a.mu.Lock()
	if a.tabs[tabIDForSave] == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
}

// QuestionAnswer is the frontend's reply to one question in an ask_request.
type QuestionAnswer struct {
	QuestionID string   `json:"questionId"`
	Selected   []string `json:"selected"`
}

// AnswerQuestion resolves a pending ask_request (the `ask` tool) by ID with the
// user's selections per question.
func (a *App) AnswerQuestion(id string, answers []QuestionAnswer) {
	a.AnswerQuestionForTab("", id, answers)
}

func (a *App) AnswerQuestionForTab(tabID, id string, answers []QuestionAnswer) {
	ctrl := a.ctrlByTabID(tabID)
	if ctrl == nil {
		return
	}
	out := make([]event.AskAnswer, len(answers))
	for i, an := range answers {
		out[i] = event.AskAnswer{QuestionID: an.QuestionID, Selected: an.Selected}
	}
	ctrl.AnswerQuestion(id, out)
}

// Compact runs a plain compaction pass (the "compact now" button). Focus-guided
// compaction goes through Submit("/compact <focus>") or CompactForTabWithFocus.
func (a *App) Compact() error {
	return a.CompactForTab("")
}

// CompactForTab compacts the requested tab without depending on which tab is
// focused when the asynchronous frontend call reaches the backend.
func (a *App) CompactForTab(tabID string) error {
	// tl1723: the button carries no focus — the focusless default keeps the
	// pre-existing binding byte-for-byte. Focus-guided passes go through the
	// CompactForTabWithFocus variant (or the slash command).
	return a.CompactForTabWithFocus(tabID, "")
}

// CompactForTabWithFocus is CompactForTab with an explicit focus string
// handed to the compaction core (tl1723 focus passthrough): the same
// "keep what the focus names" steering the slash command gets from
// "/compact <focus>", now reachable from the desktop layer without routing
// through Submit. Empty focus behaves exactly like CompactForTab.
func (a *App) CompactForTabWithFocus(tabID, focus string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	if ctrl == nil {
		return nil
	}
	if err := a.ensureTabControllerWorkspace(tab); err != nil {
		return err
	}
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return nil
	}
	// tl1719: the "compact now" button names itself — the compaction receipt
	// and events attribute this pass to the ui entry (same manual-class core
	// as the slash command and the serve endpoint).
	return ctrl.CompactForTrigger(a.ctx, focus, agent.CompactionTriggerUI)
}

// workspaceNotReadyErr names why a session action arrived before the tab's
// controller existed: still starting, or failed to start. Silently returning
// nil here swallowed the click with no feedback (#3938).
//
// This is the bound-method form: StartupErr is written under a.Mu by the
// build goroutine while Submit-family calls race it, so read it under the
// lock. Callers must not hold a.Mu.
func (a *App) workspaceNotReadyErr(tab *WorkspaceTab) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.workspaceNotReadyErrLocked(tab)
}

func (a *App) workspaceNotReadyErrLocked(tab *WorkspaceTab) error {
	startupErr := ""
	var issue *SessionRuntimeIssue
	if tab != nil {
		startupErr = tab.StartupErr
		issue = a.sessionRuntimeViewLocked(tab).Issue
	}
	if strings.TrimSpace(startupErr) != "" {
		return fmt.Errorf("workspace failed to start: %s", startupErr)
	}
	if issue != nil && strings.TrimSpace(issue.Message) != "" {
		return fmt.Errorf("workspace failed to start: %s", issue.Message)
	}
	return fmt.Errorf("workspace is still starting")
}

// tabIsReadOnly reads tab.ReadOnly under a.Mu; setTabReadOnly can flip it
// concurrently with Submit-family bound calls. Callers must not hold a.Mu.
func (a *App) tabIsReadOnly(tab *WorkspaceTab) bool {
	if tab == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return tab.ReadOnly
}

// applyNewSessionDefaultModel makes a freshly rotated or reused blank session
// obey the same default as EnsureBlankTab. Existing conversations keep their
// saved model until the user starts a new one.
func (a *App) applyNewSessionDefaultModel(tab *WorkspaceTab) error {
	if tab == nil {
		return nil
	}
	a.mu.RLock()
	scope := tab.Scope
	root := tab.WorkspaceRoot
	a.mu.RUnlock()
	if strings.TrimSpace(scope) != "project" {
		scope = "global"
		root = ""
	}
	defaultModel, _ := desktopNewSessionDefaults(scope, root)
	return a.alignReusableBlankTabModel(tab, defaultModel)
}

func (a *App) assignFreshSessionTopic(tab *WorkspaceTab) {
	if tab == nil {
		return
	}
	topicID := newTopicID()
	a.mu.Lock()
	scope := tab.Scope
	workspaceRoot := tab.WorkspaceRoot
	tab.TopicID = topicID
	tab.TopicTitle = defaultTopicTitle
	tab.TopicTitleSource = topicTitleSourceAuto
	if current := a.tabs[tab.ID]; current == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	if strings.TrimSpace(scope) == "global" {
		workspaceRoot = ""
	} else {
		workspaceRoot = normalizeProjectRoot(workspaceRoot)
	}
	// NewSession already rotated the runtime to a fresh session; if the sidebar
	// topic index repair fails here, keep the session usable and let session
	// metadata repair it later (task 550 ①: logged and counted, not silent).
	if err := ensureTopicIndexedWithCreatedAt(scope, workspaceRoot, topicID, defaultTopicTitle, topicTitleSourceAuto, time.Now().UnixMilli()); err != nil {
		a.topicIndexWriteFailures.Add(1)
		slog.Warn("desktop: new-session topic index write failed; sidebar row waits for session metadata repair",
			"topic_id", topicID, "scope", scope, "workspace_root", workspaceRoot, "err", err)
	}
}

func (a *App) ensureTabTopicIndexedForUserTurn(tab *WorkspaceTab) {
	if tab == nil {
		return
	}
	topicID := newTopicID()
	a.mu.Lock()
	if strings.TrimSpace(tab.TopicID) != "" {
		a.mu.Unlock()
		return
	}
	scope := tab.Scope
	workspaceRoot := tab.WorkspaceRoot
	tab.TopicID = topicID
	tab.TopicTitle = defaultTopicTitle
	tab.TopicTitleSource = topicTitleSourceAuto
	if current := a.tabs[tab.ID]; current == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	if strings.TrimSpace(scope) == "global" {
		scope = "global"
		workspaceRoot = ""
	} else {
		scope = "project"
		workspaceRoot = normalizeProjectRoot(workspaceRoot)
	}

	// Task 550 ①: same no-silent-failure contract as assignFreshSessionTopic.
	if err := ensureTopicIndexedWithCreatedAt(scope, workspaceRoot, topicID, defaultTopicTitle, topicTitleSourceAuto, time.Now().UnixMilli()); err != nil {
		a.topicIndexWriteFailures.Add(1)
		slog.Warn("desktop: first-turn topic index write failed; sidebar row waits for session metadata repair",
			"topic_id", topicID, "scope", scope, "workspace_root", workspaceRoot, "err", err)
	}
	path := a.currentSessionPathFor(tab)
	a.persistTabSessionPath(tab, path)
	a.emitProjectTreeChangedForSessionDirs(sessionDirectoryForPath(path))
}

func messagesHaveConversationContent(messages []provider.Message) bool {
	for _, msg := range messages {
		if msg.Role != provider.RoleSystem {
			return true
		}
	}
	return false
}

// SetAutoApproveTools toggles YOLO/full-access tool auto-approval:
// approval-gated tool calls run without asking, while ask questions and plan
// approvals still wait for the user. Runtime-only — not written to config.
func (a *App) SetAutoApproveTools(on bool) {
	if on {
		a.SetToolApprovalModeForTab("", control.ToolApprovalYolo)
		return
	}
	a.SetToolApprovalModeForTab("", control.ToolApprovalAsk)
}

// SetBypass is the legacy Wails binding for SetAutoApproveTools.
func (a *App) SetBypass(on bool) {
	a.SetAutoApproveTools(on)
}

func (a *App) SetToolApprovalMode(mode string) {
	a.SetToolApprovalModeForTab("", mode)
}

// SetToolApprovalModeForTab returns the pending approval prompt ids the
// switch auto-allowed (see SetModeForTab). The legacy programmatic writer
// keeps its silent failure shape (heartbeat callers ignore it); the tier
// entry below is the fail-fast one (tl1795).
func (a *App) SetToolApprovalModeForTab(tabID, mode string) []string {
	drained, _ := a.setToolApprovalModeForTabInner(a.tabByID(tabID), mode, false, nil)
	return drained
}

// SetApprovalTierForTab is the task-595 four-tier single-select on the
// approval-posture axis: ask|auto|yolo|autopilot, one click lands the axis
// exactly on the picked tier. Picking any of the three attended tiers while autopilot holds also leaves autopilot in the same call — on the mode bar the yolo tier is plain yolo, not an autopilot alias — while picking the autopilot tier delegates to the task-465 engagement (auto-assumes yolo). The plan/goal axis rides along untouched. Programmatic writers that must keep (autopilot, yolo) coherent keep using SetToolApprovalModeForTab.
// tl1795: the error return is the fail-fast half — a tier switch the backend
// could not land (tab gone, tab replaced mid-call) must reach the frontend so
// it rolls its optimistic bare flag back instead of pinning a stale profile
// against the persisted tab state across the restart window.
func (a *App) SetApprovalTierForTab(tabID, tier string) ([]string, error) {
	if strings.ToLower(strings.TrimSpace(tier)) == "autopilot" {
		a.SetCollaborationModeForTab(tabID, "autopilot")
		return nil, nil
	}
	return a.setToolApprovalModeForTabInner(a.tabByID(tabID), tier, true, nil)
}

func (a *App) setToolApprovalModeForTabInner(tab *WorkspaceTab, mode string, tierSingleSelect bool, owner *localReceiptOwner) ([]string, error) {
	if tab == nil {
		return nil, fmt.Errorf("tab is no longer available")
	}
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	mode = normalizeToolApprovalMode(mode)
	plan := tabModeHasPlan(a.tabRuntimeSnapshot(tab).CurrentMode())
	if owner != nil && !owner.controllerPathMatches() {
		return nil, errVirtualBindingChanged
	}
	a.mu.Lock()
	if err := acceptPolicyWriteLocked(a, tab, owner); err != nil {
		a.mu.Unlock()
		return nil, err
	}
	// Task 806 (P2): capture the before state for the switch log below — the
	// 2026-10-12 ask 事故的唯一悬案就是"用户从哪条入口把模式切成了什么"无法
	// 定案，because neither approval-axis entry wrote a log line.
	preApproval, preAutopilot := tab.ToolApprovalMode, tab.Autopilot
	tab.ToolApprovalMode = mode
	tab.Mode = tabModeFromAxes(plan, mode == control.ToolApprovalYolo)
	// Task 325 reverse linkage (fail-closed): autopilot on + approval leaving
	// yolo must not persist, and blocking the approval switch here would also
	// trap heartbeat runs that legitimately set their task's mode — so the unattended flag is the side that yields. The live controller keeps its built-in autopilot posture until the next rebuild, but its approval mode is updated below in the same call, so no build accepts the combination. Task 595: the composer tier path additionally treats a yolo pick under a holding autopilot as leaving the tier (single-select bar).
	autopilotClosed := closeAutopilotForOffYolo(tab, mode)
	// tierYoloLeave marks the deliberate yolo-pick leave: no surprise notice
	// (the mode bar moving is the feedback), guard cleanup still runs.
	tierYoloLeave := false
	if !autopilotClosed && tierSingleSelect {
		tierYoloLeave = closeAutopilotForTier(tab)
		autopilotClosed = tierYoloLeave
	}
	ctrl := tab.Ctrl
	tabIDForSave := tab.ID
	a.mu.Unlock()
	if autopilotClosed && !tierYoloLeave {
		a.noticeCodeForTab(tabIDForSave, event.LevelWarn, NoticeCodeAutopilotClosedOffYolo, autopilotClosedOffYoloText)
	}
	if autopilotClosed {
		// tl1795: the tab-side leave (595 tier single-select or the 325
		// off-yolo reverse linkage) must also drop the live controller's
		// construction-time autopilot posture — the ask chain reads that copy,
		// and a stale true arms the 15s auto-decide behind an attended tab.
		dropAutopilotLivePosture(ctrl)
	}
	drained := applyTabToolApprovalModeToController(ctrl, mode)
	a.mu.Lock()
	if a.tabs[tabIDForSave] == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	// Task 806 (P2): one line per approval-axis switch — which entry (the
	// task-595 tier bar vs the legacy setter), the before/after approval mode,
	// and the autopilot edge (closeAutopilotForOffYolo / closeAutopilotForTier
	// may have cleared it). Joinable with the collaboration-axis line in
	// SetCollaborationModeForTab by the [tab-mode] tag.
	slog.Info("[tab-mode] approval mode switch",
		"tab", tabIDForSave,
		"entry", map[bool]string{true: "tier", false: "legacy"}[tierSingleSelect],
		"approval_pre", preApproval, "approval_post", mode,
		"autopilot_pre", preAutopilot, "autopilot_post", tab.Autopilot,
		"tier_yolo_leave", tierYoloLeave)
	return drained, nil
}
