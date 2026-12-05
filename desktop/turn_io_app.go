package main

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
)

// bound command surface (frontend → controller)
// Each method guards on a nil controller so a pre-startup or failed-build call is
// a no-op, never a panic.

// Submit runs raw user input as a turn; slash commands and @-references are
// resolved by the controller. Output arrives asynchronously on eventChannel.
func (a *App) Submit(input string) error {
	return a.SubmitToTab("", input)
}

var errEmptyTurnInput = errors.New("message cannot be empty")

func validateTurnInput(input string) error {
	if strings.TrimSpace(input) == "" {
		return errEmptyTurnInput
	}
	return nil
}

func (a *App) SubmitToTab(tabID, input string) error {
	if err := validateTurnInput(input); err != nil {
		return err
	}
	return a.submitToTab(tabID, input, false)
}

// submitToTab is the shared submit body. fromBridge marks submissions driven
// by the IM takeover bridge; local (frontend) submissions on a taken-over tab
// reclaim remote control first — typing locally is the grab-back gesture.
func (a *App) submitToTab(tabID, input string, fromBridge bool, submissionID ...string) error {
	_, err := a.submitToTabResult(tabID, input, fromBridge, false, submissionID...)
	return err
}

func (a *App) submitToTabResult(tabID, input string, fromBridge, classifyManagement bool, submissionID ...string) (control.SubmitResult, error) {
	management := control.SubmitResult{Disposition: control.SubmitManagementHandled}
	trimmed := strings.TrimSpace(input)
	if trimmed == "/reload" {
		tab, _ := a.tabAndCtrlByID(tabID)
		if a.tabIsReadOnly(tab) {
			return control.SubmitResult{}, readOnlyChannelErr()
		}
		if tab == nil {
			return control.SubmitResult{}, a.workspaceNotReadyErr(tab)
		}
		if !fromBridge && a.botBridge != nil {
			a.botBridge.ReclaimFromDesktop(tab.ID)
		}
		return management, a.ReloadRuntime(tab.ID)
	}
	if trimmed == "/effort" || strings.HasPrefix(trimmed, "/effort ") {
		tab, _ := a.tabAndCtrlByID(tabID)
		if a.tabIsReadOnly(tab) {
			return control.SubmitResult{}, readOnlyChannelErr()
		}
		if tab == nil {
			return control.SubmitResult{}, a.workspaceNotReadyErr(tab)
		}
		if !fromBridge && a.botBridge != nil {
			a.botBridge.ReclaimFromDesktop(tab.ID)
		}
		a.runEffortCommandForTab(tabID, trimmed)
		return management, nil
	}
	if classifyManagement {
		tab, ctrl := a.tabAndCtrlByID(tabID)
		if a.tabIsReadOnly(tab) {
			return control.SubmitResult{}, readOnlyChannelErr()
		}
		if err := a.workspaceRuntimeAdmissionErr(tab, ctrl); err != nil {
			return control.SubmitResult{}, err
		}
		if err := a.ensureTabControllerWorkspace(tab); err != nil {
			return control.SubmitResult{}, err
		}
		ctrl = a.controllerForTab(tab)
		if ctrl == nil {
			return control.SubmitResult{}, a.workspaceNotReadyErr(tab)
		}
		managementRoute := false
		if classifier, ok := ctrl.(interface {
			ClassifySubmitRoute(input string) control.SubmitDisposition
		}); ok {
			managementRoute = classifier.ClassifySubmitRoute(input) == control.SubmitManagementHandled
		}
		if managementRoute {
			// Management commands still take the tab admission lock so they cannot
			// race an active turn or a controller replacement.
			admission, admittedCtrl, err := a.beginTabTurn(tabID, !fromBridge, submissionID...)
			if err != nil {
				return control.SubmitResult{}, err
			}
			defer admission.abort()
			tab = admission.tab
			a.ensureTabTopicIndexedForUserTurn(tab)
			managementResult := management
			submitBody := func(c control.SessionAPI) {
				if submitter, supported := c.(interface {
					SubmitDisplayWithResult(display, input string) control.SubmitResult
				}); supported {
					managementResult = submitter.SubmitDisplayWithResult(input, input)
				} else {
					c.SubmitDisplay(input, input)
				}
			}
			submitBody(admittedCtrl)
			started := admission.finish(admittedCtrl)
			// tl1342: the write-authority gate refuses management submissions the
			// same way it refuses turns (submitCommandOrTurn runs the gate for
			// every Submit*) — the retry is equally valid here.
			a.retryTabTurnAfterStaleWriteAuthority(admission, admittedCtrl, started, !fromBridge, submissionID, func(_ *tabTurnAdmission, c control.SessionAPI) {
				submitBody(c)
			})
			return managementResult, nil
		}
	}
	admission, ctrl, err := a.beginTabTurn(tabID, !fromBridge, submissionID...)
	if err != nil {
		return control.SubmitResult{}, err
	}
	defer admission.abort()
	tab := admission.tab
	a.ensureTabTopicIndexedForUserTurn(tab)
	result := control.SubmitResult{Disposition: control.SubmitTurnStarted}
	// 任务 801（Phase 3）：autopilot 下待注入时把决策模式块前置进 model input
	// （memory compose 同款：display 保持用户原文）。注入失败/未待注入时块为
	// 空，提交路径零变化——绝不阻断。
	display := input
	if block, inject := a.decisionPatternsInjectBlock(tab); inject {
		input = block + input
	}
	// submitTurnBody submits the prepared (display, input) pair and harvests
	// the admission receipt. Shared verbatim by the first attempt and the
	// tl1342 retry so the two can never drift.
	submitTurnBody := func(c control.SessionAPI) {
		if submitter, ok := c.(interface {
			SubmitDisplayWithResult(display, input string) control.SubmitResult
		}); ok {
			result = submitter.SubmitDisplayWithResult(display, input)
		} else {
			c.SubmitDisplay(display, input)
		}
		// 任务900（上游 #9806/PR10781 语义）：受理锁释放后 tab 可能已换上重建后
		// 的控制器，替换者不持有本次提交的 receipt。ctrl 是受理本提交的那个控制
		// 器（beginTabTurn 返回），turn id 在 Submit 返回时已同步入账（spawnGuarded
		// → prepareTurnAdmission → ledger.Begin），这里直接取走，调用方无需再向
		// 重解析出的控制器查询。
		if result.TurnID == "" && firstSubmissionID(submissionID) != "" {
			if admitted, ok := c.(interface{ TurnIDForSubmission(string) string }); ok {
				result.TurnID = admitted.TurnIDForSubmission(firstSubmissionID(submissionID))
			}
		}
	}
	submitTurnBody(ctrl)
	started := admission.finish(ctrl)
	// tl1342: the UI send surface. A stale write authority made the gate drop
	// this input before admission (a warn notice is all the void Submit*
	// contract ever reports); heal through the 1311/1201 repair seam and rerun
	// the exact submission once on a fresh admission. The retry deliberately
	// happens AFTER finish released turnStartMu — the retry's own beginTabTurn
	// re-occupies the sink reservation cancelTurnStart cleared.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, !fromBridge, submissionID, func(_ *tabTurnAdmission, c control.SessionAPI) {
		submitTurnBody(c)
	})
	return result, nil
}

// submitUserTurnToTabWithSink 与 submitHeartbeatTurnToTabWithSink 共用
// submitTurnToTabWithSinkBody 受理体（tl1780 双胞胎合并）：tab 受理锁、bot
// sink 换装、话题索引、提交、finish、未受理时清 sink，逐行等价。两入口仅差
// 提交动作一行（普通回合 vs 心跳回合）。注：user 入口当前全仓无调用者（唯一
// 活入口是心跳引擎调用的 heartbeat 版），入口按任务书保留候拍板。
func (a *App) submitTurnToTabWithSinkBody(tabID, input string, forwarder event.Sink, submit func(control.SessionAPI)) bool {
	admission, ctrl, err := a.beginTabTurn(tabID, false)
	if err != nil {
		return false
	}
	defer admission.abort()
	tab := admission.tab
	var generation uint64
	if forwarder != nil {
		generation = tab.Sink.SetBotSink(forwarder)
	}
	a.ensureTabTopicIndexedForUserTurn(tab)
	submit(ctrl)
	started := admission.finish(ctrl)
	if !started && forwarder != nil {
		tab.Sink.ClearBotSink(generation)
	}
	return started
}

func (a *App) submitUserTurnToTabWithSink(tabID, input string, forwarder event.Sink) bool {
	return a.submitTurnToTabWithSinkBody(tabID, input, forwarder, func(c control.SessionAPI) {
		c.SubmitUserTurn(input, input)
	})
}

// submitHeartbeatTurnToTabWithSink is submitUserTurnToTabWithSink for
// scheduled runs (task 1062): the turn is identical in every respect except
// its context carries the heartbeat-turn marker, which gives asks fired during
// the run the short unattended backstop instead of the attended unbounded
// wait. Called by the heartbeat engine for every run — regular tasks and
// autopilot-guard wakes alike.
func (a *App) submitHeartbeatTurnToTabWithSink(tabID, input string, forwarder event.Sink) bool {
	return a.submitTurnToTabWithSinkBody(tabID, input, forwarder, func(c control.SessionAPI) {
		c.SubmitHeartbeatTurn(input, input)
	})
}

// RunShell executes a shell command directly (bypassing the model) and streams
// output as events on eventChannel.
func (a *App) RunShell(command string) error {
	return a.RunShellForTab("", command)
}

func (a *App) RunShellForTab(tabID, command string) error {
	admission, ctrl, err := a.beginTabTurn(tabID, true)
	if err != nil {
		return err
	}
	defer admission.abort()
	tab := admission.tab
	a.ensureTabTopicIndexedForUserTurn(tab)
	ctrl.RunShell(command)
	admission.finish(ctrl)
	return nil
}

// SubmitDisplay runs input as a turn while recording a shorter UI-only display
// string for the saved desktop transcript. The model still receives input.
// emitBackendSubmittedUserInput announces a backend-driven direct submission's
// user row on the tab's visible event stream (task 734, issue #42). The wire
// protocol's only user-message channel is the UserInput event (task 580), and
// today only the durable-inbox claim path emits it: composer submissions
// render their row optimistically, but a backend caller (one-click analysis)
// submits through SubmitToTab with no composer on the other end — the row
// stayed invisible until the next history reload. Best-effort by the same
// contract as the inbox emission: a missing tab or blank display must never
// fail the submission that already succeeded.
func (a *App) emitBackendSubmittedUserInput(tabID, display string) {
	if a == nil || strings.TrimSpace(display) == "" {
		return
	}
	tab, _ := a.tabAndCtrlByID(tabID)
	if tab == nil {
		return
	}
	tab.Sink.Emit(event.Event{Kind: event.UserInput, Text: display})
}

func (a *App) SubmitDisplay(display, input string) error {
	return a.SubmitDisplayToTab("", display, input)
}

func (a *App) SubmitDisplayToTab(tabID, display, input string) error {
	return a.submitDisplayToTab(tabID, display, input, "")
}

func (a *App) SubmitDeliveryRecoveryToTab(tabID, display, input string) error {
	return a.submitDeliveryRecoveryToTab(tabID, display, input, "")
}

// InvocationRequest is the Wails-bound form of a composer invocation entity.
type InvocationRequest struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Offset int    `json:"offset"`
}

func controlInvocationRequests(invocations []InvocationRequest) []control.InvocationRequest {
	out := make([]control.InvocationRequest, 0, len(invocations))
	for _, invocation := range invocations {
		out = append(out, control.InvocationRequest{
			Name: invocation.Name, Kind: invocation.Kind, Offset: invocation.Offset,
		})
	}
	return out
}

func (a *App) SubmitInvocationsToTab(tabID, display, input string, invocations []InvocationRequest) error {
	return a.submitInvocationsToTab(tabID, display, input, invocations, "")
}

func validateInvocationTurnInput(input string, invocations []InvocationRequest) error {
	// A skill-only turn legitimately has no explicit task: the resolved
	// invocation content becomes the provider input. Without an invocation,
	// keep the same empty-input protection as every other submit path.
	if len(invocations) > 0 {
		return nil
	}
	return validateTurnInput(input)
}

func (a *App) submitInitialGoalToLocalTab(
	tabID, toolApprovalMode, goal, display, input string,
	invocations []InvocationRequest,
	submissionID ...string,
) ([]string, error) {
	admission, ctrl, err := a.beginTabTurn(tabID, true, submissionID...)
	if err != nil {
		return []string{}, err
	}
	defer admission.abort()

	tab := admission.tab
	toolApprovalMode = normalizeToolApprovalMode(toolApprovalMode)
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return []string{}, fmt.Errorf("goal is required")
	}
	a.mu.Lock()
	if a.tabs[tab.ID] != tab {
		a.mu.Unlock()
		return []string{}, a.workspaceNotReadyErr(nil)
	}
	tab.ToolApprovalMode = toolApprovalMode
	tab.Goal = goal
	tab.Mode = tabModeFromAxes(false, toolApprovalMode == control.ToolApprovalYolo)
	a.saveTabsLocked()
	a.mu.Unlock()

	ctrl.SetPlanMode(false)
	drained := applyTabToolApprovalModeToController(ctrl, toolApprovalMode)
	syncTabGoalToController(ctrl, goal)
	a.ensureTabTopicIndexedForUserTurn(tab)
	if len(invocations) > 0 {
		ctrl.SubmitInvocationDisplay(display, input, controlInvocationRequests(invocations))
	} else {
		ctrl.SubmitDisplay(display, input)
	}
	started := admission.finish(ctrl)
	// tl1342: goal activation submits through the same gated Submit* family;
	// a stale write authority drops the first turn silently here too.
	a.retryTabTurnAfterStaleWriteAuthority(admission, ctrl, started, true, submissionID, func(_ *tabTurnAdmission, c control.SessionAPI) {
		if len(invocations) > 0 {
			c.SubmitInvocationDisplay(display, input, controlInvocationRequests(invocations))
		} else {
			c.SubmitDisplay(display, input)
		}
	})
	return drained, nil
}

// SubmitInitialGoalToTab activates a Goal and submits its first turn on the
// requested tab.
func (a *App) SubmitInitialGoalToTab(
	tabID, goal, display, input string,
	invocations []InvocationRequest,
	collaborationMode, toolApprovalMode string,
) ([]string, error) {
	if err := validateInvocationTurnInput(input, invocations); err != nil {
		return []string{}, err
	}
	return a.submitInitialGoalToLocalTab(
		tabID, toolApprovalMode, goal, display, input, invocations,
	)
}

func (a *App) SubmitEditedDisplayToTab(tabID, display, input, original string) error {
	return a.submitEditedDisplayToTab(tabID, display, input, original, "")
}

func (a *App) bindControllerDisplayRecorder(ctrl control.SessionAPI) {
	if ctrl == nil {
		return
	}
	ctrl.SetDisplayRecorder(func(content, display string) {
		dir := ctrl.SessionDir()
		if dir == "" {
			dir = config.SessionDir()
		}
		_ = recordSessionDisplay(dir, ctrl.SessionPath(), content, display)
	})
}

// Cancel aborts the in-flight turn.
func (a *App) Cancel() {
	a.CancelTab("")
}

func (a *App) CancelTab(tabID string) {
	if ctrl := a.ctrlByTabID(tabID); ctrl != nil {
		ctrl.Cancel()
	}
}

// CancelStopForTab drives the 任务461-P7 three-level stop escalation for one
// tab: each press advances one level (graceful cancel → force grace → force).
// Controllers without the escalation half (older builds, fakes) fall back to
// the ordinary cancel. tl1514 验收③: the fallback is announced, never silent —
// a log-only degradation used to be indistinguishable from "escalation
// delivered", so a wedged turn whose presses all degraded kept its L1
// semantics with no trace naming why.
// tl1931 档①: returns an error when no controller can receive the escalation
// (another process owns the turn → owner_elsewhere; otherwise workspace not
// ready) instead of silently swallowing the click as a no-op.
func (a *App) CancelStopForTab(tabID string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if ctrl == nil {
		if work := a.ActiveWorkForTab(tabID); work.Running || work.Cancellable || len(work.Jobs) > 0 {
			// owner_elsewhere rides the same coded-error contract
			// inboxCancel.ts already decodes ("stop it there, or wait").
			return &inboxCodedError{code: "owner_elsewhere", cause: errors.New("session is running in another process")}
		}
		return a.workspaceNotReadyErr(tab)
	}
	if esc, ok := ctrl.(interface{ CancelStop() }); ok {
		esc.CancelStop()
		return nil
	}
	// tl1999 (CodeQL go/clear-text-logging #347): the controller object graph
	// is modeled as sensitive-carrying (the APIKeyEnv field write in
	// internal/cli repairInvalidProviderKeyEnvs taints the whole struct — the
	// query's "tainted write taints the entire struct" step), and fmt.Sprintf
	// is a taint passthrough regardless of the %T verb, so the old
	// fmt.Sprintf("%T", ctrl) kept a live flow to the logger sink and the
	// inline // codeql[...] suppression comment is not honored for this
	// query. controllerFamilyForLog emits string literals only — there is no
	// data-flow edge from ctrl into its result — so the source→sink path is
	// cut instead of annotated.
	slog.Warn("desktop: escalation interface missing; stop fell back to the plain cancel (tl1514 验收③)",
		"tab_id", tabID,
		"controller_family", controllerFamilyForLog(ctrl),
		"action", "plain_cancel_no_ladder")
	ctrl.Cancel()
	return nil
}

// controllerFamilyForLog names the controller family for degradation logs
// WITHOUT deriving any value from the controller: tl1999 (CodeQL
// go/clear-text-logging #347) — the whole controller object graph counts as
// sensitive-carrying for that query (CleartextLoggingCustomizations.qll
// StructPasswordFieldSource + the "tainted write taints the entire struct"
// propagation step), and fmt.Sprintf taints through regardless of the %T
// verb, so even a type-name-only reference poisons the logging call. The
// no-binding type switch below produces string LITERALS only; nothing flows
// from ctrl into the result.
//
// Diagnostic tradeoff vs the old fmt.Sprintf("%T", ctrl): the exact dynamic
// type name is gone. Operationally the loss is nil — the standard
// *control.Controller implements CancelStop (internal/control/
// stop_escalation.go) and never reaches this fallback, so the actionable
// distinction is exactly the three families kept here.
func controllerFamilyForLog(ctrl control.SessionAPI) string {
	switch ctrl.(type) {
	case nil:
		return "session_api_nil"
	case *control.Controller:
		return "control_controller"
	default:
		return "session_api_other"
	}
}

// CancelTabResult reports what a session-level stop actually did, so the
// frontend can distinguish "cancelled here", "another process owns the turn"
// and "nothing was running" instead of showing a blanket failure.
type CancelTabResult struct {
	TabID          string `json:"tabId"`
	Cancelled      bool   `json:"cancelled"`
	OwnerElsewhere bool   `json:"ownerElsewhere"`
	NoRunningTurn  bool   `json:"noRunningTurn"`
}

// CancelTabWithResult stops whatever runs in this tab and reports the outcome.
// A tab whose controller is absent but whose active work is visible still has
// a running turn — it belongs to another process (heartbeat, serve pool, a
// second writer), so the frontend says so rather than reporting a failure.
func (a *App) CancelTabWithResult(tabID string) CancelTabResult {
	if ctrl := a.ctrlByTabID(tabID); ctrl != nil {
		if st := ctrl.RuntimeStatus(); st.Running || st.Cancellable || st.PendingPrompt || st.BackgroundJobs > 0 {
			ctrl.Cancel()
			return CancelTabResult{TabID: tabID, Cancelled: true}
		}
	}
	if work := a.ActiveWorkForTab(tabID); work.Running || work.Cancellable || len(work.Jobs) > 0 {
		return CancelTabResult{TabID: tabID, OwnerElsewhere: true}
	}
	return CancelTabResult{TabID: tabID, NoRunningTurn: true}
}

// Steer sends mid-turn guidance to the agent without interrupting the in-flight request.
func (a *App) Steer(text string) error {
	return a.SteerForTab("", text)
}

// SteerForTab sends mid-turn guidance to a specific tab's active agent turn.
// A rejected steer is returned to the frontend so its guidance shelf retains
// the text and submits it as a regular follow-up after the turn completes.
func (a *App) SteerForTab(tabID, text string) error {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	if err := a.ensureTabControllerWorkspace(tab); err != nil {
		return err
	}
	ctrl = a.controllerForTab(tab)
	if ctrl == nil {
		return a.workspaceNotReadyErr(tab)
	}
	steerer, ok := ctrl.(interface{ TrySteer(string) bool })
	if !ok {
		return fmt.Errorf("this runtime cannot accept mid-turn guidance")
	}
	if !steerer.TrySteer(text) {
		return fmt.Errorf("the turn ended before guidance could be applied; it will remain queued for the next turn")
	}
	return nil
}

func (a *App) tabAndCtrlByID(tabID string) (*WorkspaceTab, control.SessionAPI) {
	a.mu.RLock()
	tab := a.tabByIDLocked(tabID)
	if tab == nil {
		a.mu.RUnlock()
		return nil, nil
	}
	ctrl := tab.Ctrl
	retryStartup := ctrl == nil && (tab.StartupErrLeaseHeld || tab.ModelApplication.StartupRetry)
	a.mu.RUnlock()
	if retryStartup && a.tryRecoverStartupLeaseHeldTab(tab) {
		a.mu.RLock()
		defer a.mu.RUnlock()
		if a.tabs[tab.ID] != tab {
			return nil, nil
		}
		return tab, tab.Ctrl
	}
	return tab, ctrl
}

// activeTabAndCtrl snapshots the active tab and its controller in one locked
// read, so callers never do a check-then-use on tab.Ctrl after the lock is
// released (a rebuild can swap the controller in between).
func (a *App) activeTabAndCtrl() (*WorkspaceTab, control.SessionAPI) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.activeTabLocked()
	if tab == nil {
		return nil, nil
	}
	return tab, tab.Ctrl
}

// activeMCPRuntime snapshots the complete target of a Wails MCP action in one
// critical section. MCP operations may outlive a frontend tab switch; carrying
// the invoking workspace root prevents config/authorization reads from drifting to the
// newly active tab while controller calls still target the original runtime.
// mcpAppsSandboxAvailable reports whether Desktop may declare the Apps
// capability profile for newly acquired shared hosts.
