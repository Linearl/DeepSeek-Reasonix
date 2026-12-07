package main

import (
	"errors"
	"fmt"
	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/tabcore"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
)

const inboxWailsErrorPrefix = "reasonix_error:"

// inboxSteerDegradedNoticeText describes a same-session composer steer that
// failed the mid-turn admission gate and degraded to a queued follow-up —
// the same semantic the cross-session pump surfaces as a "steer_degraded"
// notice (session_collab.go:sessionCollabSteerDegradedText), adapted to
// same-session wording: no messageId / get_message_status, no cross-process
// retry-exhausted face — the Controller itself dispatches the queued
// follow-up on the next turn.
func inboxSteerDegradedNoticeText() string {
	return "你发送的引导未能注入当前回合（回合不可注入或已结束），已自动降级为排队 follow-up。" +
		"当前回合结束后会自动作为下一轮输入处理，消息不会丢失。"
}

// emitInboxSteerDegradedNotice emits the same-session composer steer
// degradation notice on the tab's event channel. 任务894 no-action tier:
// UI-layer notice only (model never sees it); the durable queue keeps the
// item for the next turn's input. Best effort — a missing tab or sink drops
// the notice silently, matching noticeCodeForTab's existing contract.
func (a *App) emitInboxSteerDegradedNotice(tabID string) {
	a.noticeCodeForTab(tabID, event.LevelInfo, event.NoticeCodeSteerDegraded, inboxSteerDegradedNoticeText())
}

type inboxCodedError struct {
	code  string
	cause error
}

func (e *inboxCodedError) Error() string { return inboxWailsErrorPrefix + e.code }
func (e *inboxCodedError) Unwrap() error { return e.cause }

// inboxWailsError keeps backend errors machine-stable across the Wails boundary.
// The frontend translates known product states at display time; unknown errors
// stay untouched so useful diagnostic details are not discarded.
func inboxWailsError(err error) error {
	if err == nil {
		return nil
	}
	known := []struct {
		target error
		code   string
	}{
		{control.ErrInboxSessionChanged, "inbox_not_submitted"},
		{sessioninbox.ErrCapacityItems, "inbox_capacity_items"},
		{sessioninbox.ErrCapacityBytes, "inbox_capacity_bytes"},
		{sessioninbox.ErrItemTooLarge, "inbox_item_too_large"},
		{sessioninbox.ErrNotFound, "inbox_item_not_found"},
		{sessioninbox.ErrInvalidState, "inbox_invalid_state"},
		{sessioninbox.ErrSchemaReadonly, "inbox_schema_readonly"},
		{sessioninbox.ErrClosed, "inbox_closed"},
		{sessioninbox.ErrEmpty, "inbox_empty"},
		{sessioninbox.ErrPaused, "inbox_paused"},
		{sessioninbox.ErrIdempotencyConflict, "inbox_idempotency_conflict"},
	}
	for _, item := range known {
		if errors.Is(err, item.target) {
			return &inboxCodedError{code: item.code, cause: err}
		}
	}
	switch {
	case err.Error() == "channel session is read-only":
		return &inboxCodedError{code: "channel_read_only", cause: err}
	case err.Error() == "workspace is still starting":
		return &inboxCodedError{code: "workspace_starting", cause: err}
	case strings.HasPrefix(err.Error(), "workspace failed to start:"):
		return &inboxCodedError{code: "workspace_start_failed", cause: err}
	default:
		return err
	}
}

// InboxItemView is the Wails-facing metadata row (never full body).
type InboxItemView struct {
	ID          string `json:"id"`
	Intent      string `json:"intent"`
	State       string `json:"state"`
	Preview     string `json:"preview"`
	ByteSize    int64  `json:"byteSize"`
	Source      string `json:"source,omitempty"`
	BlockReason string `json:"blockReason,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`
	Position    int    `json:"position"`
}

// InboxSnapshotView is the Wails-facing queue snapshot.
type InboxSnapshotView struct {
	Revision    int64           `json:"revision"`
	Paused      bool            `json:"paused"`
	Recovered   bool            `json:"recovered"`
	RecoveredN  int             `json:"recoveredCount,omitempty"`
	SessionPath string          `json:"sessionPath,omitempty"`
	Items       []InboxItemView `json:"items"`
	ItemsCount  int             `json:"itemsCount"`
	Bytes       int64           `json:"bytes"`
	MaxItems    int             `json:"maxItems"`
	MaxBytes    int64           `json:"maxBytes"`
}

// InboxReceiptView is returned after durable enqueue/steer.
type InboxReceiptView struct {
	ItemID      string `json:"itemId"`
	Disposition string `json:"disposition"`
	Position    int    `json:"position"`
	Paused      bool   `json:"paused"`
	Idempotent  bool   `json:"idempotent,omitempty"`
	Error       string `json:"error,omitempty"`
}

// InboxCancelResultView is the backend-confirmed withdrawal receipt. The
// frontend must restore only these durable item IDs into the draft.
type InboxCancelResultView struct {
	DiscardedItemIDs []string `json:"discardedItemIds"`
	Warning          string   `json:"warning,omitempty"`
}

type inboxChangedView struct {
	TabID       string `json:"tabId"`
	SessionPath string `json:"sessionPath,omitempty"`
	Revision    int64  `json:"revision,omitempty"`
}

// InboxEnvelopeView is the full body for the editor (fetched by id only).
type InboxEnvelopeView struct {
	ID          string `json:"id"`
	DisplayText string `json:"displayText"`
	RawText     string `json:"rawText"`
	SubmitText  string `json:"submitText"`
}

func inboxSnapshotView(snap sessioninbox.InboxSnapshot) InboxSnapshotView {
	items := make([]InboxItemView, 0, len(snap.Items))
	for i, it := range snap.Items {
		items = append(items, InboxItemView{
			ID:          it.ID,
			Intent:      string(it.Intent),
			State:       string(it.State),
			Preview:     it.Preview,
			ByteSize:    it.ByteSize,
			Source:      it.Source,
			BlockReason: it.BlockReason,
			CreatedAt:   it.CreatedAt.UTC().Format("2006-01-02T15:04:05Z"),
			Position:    i + 1,
		})
	}
	return InboxSnapshotView{
		Revision:    snap.Revision,
		Paused:      snap.Paused,
		Recovered:   snap.Recovered,
		RecoveredN:  snap.RecoveredN,
		SessionPath: snap.SessionPath,
		Items:       items,
		ItemsCount:  len(items),
		Bytes:       snap.Capacity.Bytes,
		MaxItems:    snap.Capacity.MaxItems,
		MaxBytes:    snap.Capacity.MaxBytes,
	}
}

func (a *App) inboxCtrl(tabID string) (control.SessionAPI, error) {
	tab, ctrl := a.tabAndCtrlByID(tabID)
	if a.tabIsReadOnly(tab) {
		return nil, inboxWailsError(readOnlyChannelErr())
	}
	if ctrl == nil {
		return nil, inboxWailsError(a.workspaceNotReadyErr(tab))
	}
	return ctrl, nil
}

// InboxSnapshot returns durable inbox metadata for a tab (no bodies).
func (a *App) InboxSnapshot(tabID string) (InboxSnapshotView, error) {
	if a.registry.IsTab(tabID) {
		return a.remoteInboxSnapshot(tabID)
	}
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return InboxSnapshotView{}, err
	}
	return inboxSnapshotView(ctrl.InboxSnapshot()), nil
}

// EnqueueInboxFollowup durably queues a follow-up for the tab.
func (a *App) EnqueueInboxFollowup(tabID, display, submit, idempotency string) (InboxReceiptView, error) {
	return a.enqueueInbox(tabID, sessioninbox.IntentFollowup, display, submit, nil, idempotency, false)
}

// EnqueueInboxFollowupWithInvocations preserves rich-composer Skill/Subagent
// entities in the durable envelope instead of degrading them to slash text.
func (a *App) EnqueueInboxFollowupWithInvocations(tabID, display, submit string, invocations []InvocationRequest, idempotency string) (InboxReceiptView, error) {
	return a.enqueueInbox(tabID, sessioninbox.IntentFollowup, display, submit, invocations, idempotency, false)
}

// EnqueueInboxSteer durably queues guidance as a next-turn follow-up.
// tl1607: without a turnId fence mid-turn injection has a closing-window race
// (see enqueueInboxWithControllerSource) — use EnqueueInboxSteerForTurn to
// inject into a known-active turn.
func (a *App) EnqueueInboxSteer(tabID, display, submit, idempotency string) (InboxReceiptView, error) {
	return a.enqueueInbox(tabID, sessioninbox.IntentSteer, display, submit, nil, idempotency, true)
}

// EnqueueInboxSteerForTurn durably records guidance while ensuring its
// mid-turn injection is fenced to the exact turn observed by the frontend.
// A raced completion keeps the item as a follow-up instead of steering the
// replacement turn.
func (a *App) EnqueueInboxSteerForTurn(tabID, turnID, display, submit, idempotency string) (InboxReceiptView, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return InboxReceiptView{}, fmt.Errorf("turnId is required")
	}
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return InboxReceiptView{}, err
	}
	status := ctrl.RuntimeStatus()
	if status.TurnID != turnID || !status.Running {
		return InboxReceiptView{}, fmt.Errorf("turn %q is not the active turn for tab %q", turnID, tabID)
	}
	return a.enqueueInboxWithController(tabID, ctrl, sessioninbox.IntentSteer, display, submit, nil, idempotency, true, turnID, "")
}

// SteerInboxItem attempts to apply an existing durable queue item to the
// current turn. It never creates a second entry for the same instruction.
func (a *App) SteerInboxItem(tabID, itemID string) (InboxReceiptView, error) {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return InboxReceiptView{}, err
	}
	rec, err := ctrl.TrySteerInboxItem(strings.TrimSpace(itemID))
	if err != nil {
		err = inboxWailsError(err)
		return InboxReceiptView{Error: err.Error()}, err
	}
	a.emitInboxChanged(tabID)
	return InboxReceiptView{
		ItemID:      rec.ItemID,
		Disposition: string(rec.Disposition),
		Position:    rec.Position,
		Paused:      rec.Paused,
		Idempotent:  rec.Idempotent,
	}, nil
}

// SteerInboxItemForTurn is the exact-turn counterpart for an existing durable
// guidance item.
func (a *App) SteerInboxItemForTurn(tabID, turnID, itemID string) (InboxReceiptView, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return InboxReceiptView{}, fmt.Errorf("turnId is required")
	}
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return InboxReceiptView{}, err
	}
	status := ctrl.RuntimeStatus()
	if status.TurnID != turnID || !status.Running {
		return InboxReceiptView{}, fmt.Errorf("turn %q is not the active turn for tab %q", turnID, tabID)
	}
	exact, ok := ctrl.(interface {
		TrySteerInboxItemForTurn(string, string) (sessioninbox.InboxReceipt, error)
	})
	if !ok {
		return InboxReceiptView{}, fmt.Errorf("exact-turn steer is unavailable")
	}
	rec, err := exact.TrySteerInboxItemForTurn(turnID, strings.TrimSpace(itemID))
	if err != nil {
		err = inboxWailsError(err)
		return InboxReceiptView{Error: err.Error()}, err
	}
	a.emitInboxChanged(tabID)
	// 任务1094缺陷B：steer 降级为 queued_followup 时补 notice（同
	// enqueueInboxWithController 的降级分支），与 enqueueInboxWithController
	// 同款判据。
	if rec.Disposition == sessioninbox.DispositionQueuedFollowup && !rec.Idempotent {
		a.emitInboxSteerDegradedNotice(tabID)
	}
	return InboxReceiptView{
		ItemID: rec.ItemID, Disposition: string(rec.Disposition), Position: rec.Position,
		Paused: rec.Paused, Idempotent: rec.Idempotent,
	}, nil
}

// CancelTabWithInboxItems cancels the turn and atomically discards only the
// durable pending items currently shown by that tab's Composer.
func (a *App) CancelTabWithInboxItems(tabID string, itemIDs []string) error {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return err
	}
	if err := ctrl.CancelWithInboxItems(itemIDs, "desktop"); err != nil {
		return inboxWailsError(err)
	}
	a.emitInboxChanged(tabID)
	return nil
}

// CancelTabWithInboxItemsResult is the receipt-capable cancellation API. It is
// additive so older desktop frontends can continue using the legacy method.
func (a *App) CancelTabWithInboxItemsResult(tabID string, itemIDs []string) (InboxCancelResultView, error) {
	view := InboxCancelResultView{DiscardedItemIDs: []string{}}
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return view, err
	}
	result, err := ctrl.CancelWithInboxItemsResult(itemIDs, "desktop")
	if err != nil {
		return view, inboxWailsError(err)
	}
	view.DiscardedItemIDs = append(view.DiscardedItemIDs, result.DiscardedItemIDs...)
	view.Warning = result.Warning
	a.emitInboxChanged(tabID)
	return view, nil
}

func (a *App) enqueueInbox(tabID string, intent sessioninbox.InboxIntent, display, submit string, invocations []InvocationRequest, idempotency string, trySteer bool) (InboxReceiptView, error) {
	a.registry.Mu.Lock()
	remote := a.registry.Tabs[tabID] != nil
	a.registry.Mu.Unlock()
	if remote && !trySteer {
		return a.enqueueRemoteFollowup(tabID, display, submit, invocations, idempotency)
	}
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return InboxReceiptView{}, err
	}
	return a.enqueueInboxWithController(tabID, ctrl, intent, display, submit, invocations, idempotency, trySteer, "", "")
}

func (a *App) enqueueInboxWithController(tabID string, ctrl control.SessionAPI, intent sessioninbox.InboxIntent, display, submit string, invocations []InvocationRequest, idempotency string, trySteer bool, turnID, expectedPath string) (InboxReceiptView, error) {
	view, err := a.enqueueInboxWithControllerSource(tabID, ctrl, intent, display, submit, invocations, idempotency, trySteer, turnID, expectedPath, "desktop", false, "", "")
	// 任务1094缺陷B：本会话 composer 引导降级（EnqueueInboxSteerForTurn /
	// SteerInboxItemForTurn 复用本路径，trySteer=true + disposition
	// queued_followup = mid-turn 注入未成功、降级为下一轮输入）此前完全静默，
	// 用户只看到「必须点恢复执行才能发」。补一条与跨会话路径 steer_degraded
	// 同语义的 notice（session_collab.go:sessionCollabSteerDegradedText 的
	// same-session 适配版），文案说明「消息将在下一轮发送，不会丢失」。
	// 只在 trySteer 且降级时 emit——非 steer（followup 入队）不触发，跨会话
	// collab pump 走 enqueueInboxWithControllerSource 而非本函数，不会双发。
	if trySteer && err == nil && view.Disposition == string(sessioninbox.DispositionQueuedFollowup) && !view.Idempotent {
		a.emitInboxSteerDegradedNotice(tabID)
	}
	return view, err
}

// enqueueInboxWithControllerSource is enqueueInboxWithController with an
// explicit envelope Source. Task 221's drain merge groups by Source, so the
// collaboration pump stamps "collab:<fromContactID>" to make the sender
// structurally addressable instead of only inside the message text.
func (a *App) enqueueInboxWithControllerSource(tabID string, ctrl control.SessionAPI, intent sessioninbox.InboxIntent, display, submit string, invocations []InvocationRequest, idempotency string, trySteer bool, turnID, expectedPath, source string, receiptRequested bool, collabMsgID, collabMailTo string) (InboxReceiptView, error) {
	if ensurer, ok := ctrl.(interface{ EnsureSessionPath() }); ok {
		ensurer.EnsureSessionPath()
	}
	if strings.TrimSpace(source) == "" {
		source = "desktop"
	}
	submit = strings.TrimSpace(submit)
	display = strings.TrimSpace(display)
	if submit == "" && len(invocations) == 0 {
		submit = display
	}
	if display == "" {
		display = submit
	}
	req := control.InboxRequest{
		ExpectedSessionPath: expectedPath,
		Intent:              intent,
		Display:             display,
		Raw:                 submit,
		Submit:              submit,
		Source:              source,
		Idempotency:         strings.TrimSpace(idempotency),
		Invocations:         controlInvocationRequests(invocations),
		// Task 309 read-receipt bookkeeping (collab mail only; other callers
		// pass false/"","").
		ReceiptRequested: receiptRequested,
		CollabMsgID:      collabMsgID,
		CollabMailTo:     collabMailTo,
	}
	var (
		rec sessioninbox.InboxReceipt
		err error
	)
	// tl1607: turnID=="" 的引导一律走 followup 语义，不再尝试无围栏的当轮
	// 注入（TryEnqueueAndSteer）。机理：收尾窗口（turn 的 exit flush 与
	// controller 观测 running=false 之间）内 agent 的 steerRunActive 门仍可
	// 能为 true，无围栏 steer 会被收进当轮队列，而该轮的消费冲刷已经过去——
	// 消息不进模型也不进历史（internal/agent Steer 注释的 580 家族
	// 「消息没进来」机理）。没有精确 turnID 就无法区分「真当轮」与「窗口」，
	// 唯一消缝语义 = 持久排队为下一轮消息：空闲即派发，运行/收尾中留待
	// 下一轮（finishing 闸门关窗 kick 消费，见 internal/control
	// inbox_finishing_gate_test.go 轨迹①）。真正的 mid-turn 注入必须走
	// turnID 围栏分支（TryEnqueueAndSteerForTurn）。
	if trySteer && turnID != "" {
		exact, ok := ctrl.(interface {
			TryEnqueueAndSteerForTurn(string, control.InboxRequest) (sessioninbox.InboxReceipt, error)
		})
		if !ok {
			return InboxReceiptView{}, fmt.Errorf("exact-turn steer is unavailable")
		}
		rec, err = exact.TryEnqueueAndSteerForTurn(turnID, req)
	} else {
		rec, err = ctrl.TryEnqueueFollowup(req)
	}
	if err != nil {
		err = inboxWailsError(err)
		return InboxReceiptView{Error: err.Error()}, err
	}
	a.emitInboxChanged(tabID)
	return InboxReceiptView{
		ItemID:      rec.ItemID,
		Disposition: string(rec.Disposition),
		Position:    rec.Position,
		Paused:      rec.Paused,
		Idempotent:  rec.Idempotent,
	}, nil
}

// ReadInboxItem returns the full envelope for editing.
func (a *App) ReadInboxItem(tabID, id string) (InboxEnvelopeView, error) {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return InboxEnvelopeView{}, err
	}
	meta, env, err := ctrl.ReadInboxItem(id)
	if err != nil {
		return InboxEnvelopeView{}, inboxWailsError(err)
	}
	return InboxEnvelopeView{
		ID:          meta.ID,
		DisplayText: env.DisplayText,
		RawText:     env.RawText,
		SubmitText:  env.SubmitText,
	}, nil
}

// UpdateInboxItem rewrites a durable entry and re-freezes refs.
func (a *App) UpdateInboxItem(tabID, id, display, submit string) error {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return err
	}
	if _, err := ctrl.UpdateInboxItem(id, display, submit, submit); err != nil {
		return inboxWailsError(err)
	}
	a.emitInboxChanged(tabID)
	return nil
}

// DeleteInboxItem removes a durable entry.
func (a *App) DeleteInboxItem(tabID, id string) error {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return err
	}
	if err := ctrl.DeleteInboxItem(id); err != nil {
		return inboxWailsError(err)
	}
	a.emitInboxChanged(tabID)
	return nil
}

// MoveInboxItem reorders (toIndex is 0-based).
func (a *App) MoveInboxItem(tabID, id string, toIndex int) error {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return err
	}
	if err := ctrl.MoveInboxItem(id, toIndex); err != nil {
		return inboxWailsError(err)
	}
	a.emitInboxChanged(tabID)
	return nil
}

// UnreadMailCount reports how many cross-session mailbox messages the tab's
// session has not consumed (task 221#6, mailbox badge semantics from the 批五
// survey: unread lives at the mailbox layer). The probe is read-only — the
// seen cursor is never advanced by asking, mirroring sessioncollab.InboxStatus.
// A tab whose session has no mailbox identity simply reports zero.
func (a *App) UnreadMailCount(tabID string) (int, error) {
	if a.registry.IsTab(tabID) {
		return 0, nil
	}
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return 0, err
	}
	sessionPath := strings.TrimSpace(ctrl.InboxSnapshot().SessionPath)
	if sessionPath == "" {
		return 0, nil
	}
	contactID := agent.SessionContactID(sessionPath)
	if contactID == "" {
		return 0, nil
	}
	mail := sessioncollab.NewMailStore(config.SessionCollabMailDir())
	unread, _ := mail.InboxStatus(contactID)
	return unread, nil
}

// SetInboxPaused pauses or resumes dispatch.
// 任务1206（开轮仲裁 SSOT）：面板 resume 前问仲裁层——owner 是用户手里这个
// tab（inboxCtrl 已保证 ctrl 已发布），裁决与原因落记账单点（1007 的
// 「已读没开轮、责任无处查」在恢复方向也可查）。不改变动作本身：用户意志
// 的暂停/恢复照旧直达 controller。
func (a *App) SetInboxPaused(tabID string, paused bool) error {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return err
	}
	if !paused {
		// 会话路径经窄接口取（部分测试桩不实现 SessionPath，缺了就跳过问询，
		// 动作照旧）。
		if sp, ok := ctrl.(interface{ SessionPath() string }); ok {
			if sessionPath := strings.TrimSpace(sp.SessionPath()); sessionPath != "" {
				verdict := a.canWakeSession(sessionPath)
				a.recordWakeOutcome(appstate.WakeLedgerEntry{
					SessionPath: sessionPath,
					Claimant:    string(wakeClaimantPanel),
					Outcome:     wakeResumed,
					Reason:      "panel_resume owner=" + string(verdict.Owner),
				})
			}
		}
	}
	if err := ctrl.SetInboxPaused(paused); err != nil {
		return inboxWailsError(err)
	}
	// tl1296: only the resume leg re-drives a queue — heal there when the
	// dispatch just bounced off a stale write authority. The pause leg never
	// heals: pausing needs no write authority and must not rotate generations.
	if !paused {
		a.healInboxDispatchAfterStaleAuthority(tabID, ctrl)
	}
	a.emitInboxChanged(tabID)
	return nil
}

// RetryInboxItem resets uncertain/blocked items to queued. tl1296: when the
// dispatch leg lands on a refused write-authority gate, the shared heal
// remounts the authority and re-drives the queue head once instead of leaving
// the row stranded behind the "close and reopen" notice.
func (a *App) RetryInboxItem(tabID, id string) error {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return err
	}
	if err := ctrl.RetryInboxItem(id); err != nil {
		return inboxWailsError(err)
	}
	if a.healInboxDispatchAfterStaleAuthority(tabID, ctrl) {
		a.emitInboxAuthorityHealedNotice(tabID, id, ctrl)
	}
	a.emitInboxChanged(tabID)
	return nil
}

// RefreshInboxReferences re-freezes @-refs for an item.
func (a *App) RefreshInboxItem(tabID, id string) error {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return err
	}
	if err := ctrl.RefreshInboxReferences(id); err != nil {
		return inboxWailsError(err)
	}
	a.emitInboxChanged(tabID)
	return nil
}

// SteerForTab still works for compatibility; prefer EnqueueInboxSteer so the
// guidance is durable before admission.
func (a *App) emitInboxChanged(tabID string) {
	if a == nil || a.ctx == nil {
		return
	}
	tabcore.RuntimeEventsEmitFallback(a.ctx, "InboxChanged", map[string]string{"tabId": tabID})
}

// ClearSessionConfirm checks for a non-empty inbox before clear.
func (a *App) InboxHasItems(tabID string) (bool, error) {
	ctrl, err := a.inboxCtrl(tabID)
	if err != nil {
		return false, err
	}
	return len(ctrl.InboxSnapshot().Items) > 0, nil
}

// isConversationDualOpen reports whether the conversation rooted at
// sessionPath is currently open in two or more live tabs of this window
// (task 203). The same path in two tabs, or a non-empty topic opened twice
// (the prompt-fanout shape behind the observed real dual writer), counts;
// removed or empty-path tabs never do. Registered as the concurrent writer
// probe at startup.
func (a *App) isConversationDualOpen(sessionPath string) bool {
	sessionPath = strings.TrimSpace(sessionPath)
	if a == nil || sessionPath == "" {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	// First resolve this conversation's own topic from the tab that holds it
	// (task 203 audit M1: topic counting must be scoped to the queried
	// conversation — an unrelated conversation's dual open must neither
	// attribute a local race as dual-tab nor block a merge group).
	samePath := 0
	targetTopic := ""
	for _, tab := range a.tabs {
		if tab == nil || tab.Removed {
			continue
		}
		if p := strings.TrimSpace(tabCurrentSessionPath(tab)); p == sessionPath {
			samePath++
			if samePath > 1 {
				return true
			}
			if topic := strings.TrimSpace(tab.TopicID); topic != "" && targetTopic == "" {
				targetTopic = topic
			}
		}
	}
	if targetTopic == "" {
		return false
	}
	// Only the tabs of that topic count: prompt fanout opens the same topic in
	// several tabs with different session paths — that is the real dual writer.
	topicTabs := 0
	for _, tab := range a.tabs {
		if tab == nil || tab.Removed {
			continue
		}
		if strings.TrimSpace(tab.TopicID) == targetTopic {
			topicTabs++
			if topicTabs > 1 {
				return true
			}
		}
	}
	return false
}

// IsConversationDualOpen is the merge-surface view of the same check (task
// 203): the recovery-copy merge refuses to run while a conversation is being
// written by two tabs, so the user resolves the dual writer first.
func (a *App) IsConversationDualOpen(sessionPath string) bool {
	return a.isConversationDualOpen(sessionPath)
}

// FormatInboxRecoveryNotice builds the recovery banner text.
func FormatInboxRecoveryNotice(n int) string {
	if n <= 0 {
		return ""
	}
	return fmt.Sprintf("Recovered %d pending instruction(s). Inbox is paused — review before resuming.", n)
}
