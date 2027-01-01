package main

// tl2515 桌面半：/tabs/<id>/inbox 定向提交与回执查询的应用层实现。
//
// 三条硬约束（任务书/交接原文）：
//   1. 目标核实放在最终入队处——提交路径 = CaptureInboxTarget（围栏①）+
//      enqueueInboxFollowupForTargetSource 的重捕对比（围栏②，最终入队点）+
//      控制器 ExpectedSessionPath（围栏③）。任何一层不匹配都是 coded 拒收。
//   2. 桌面拒收绝不转投普通项目——本路由无 /p/ 分量，代理路径结构性不可达；
//      拒收即终局，不得新开标签重投。
//   3. 单次操作回执与队列当前列表分开——回执查询只命中原持有者或其有效记录
//      （manifest 持久化回执，7 天有效），绝不查询任意项目队列；未命中答
//      receipt_unconfirmed（无法证实），禁止读作「未入队」。

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"unicode"

	"reasonix/internal/control"
	"reasonix/internal/servepool"
	"reasonix/internal/sessioninbox"
)

// Reopened tabs may share a durable session. Remote paths are exact server
// paths and must never be canonicalized by the desktop's local filesystem.
type inboxSessionKey struct {
	remote                  bool
	hostID, workspace, path string
}

func inboxSessionFor(target InboxTargetView) inboxSessionKey {
	if target.Remote {
		return inboxSessionKey{true, target.HostID, target.Workspace, target.SessionPath}
	}
	return inboxSessionKey{path: sessionRuntimeKey(target.SessionPath)}
}

func incompleteInboxRemote(target InboxTargetView) bool {
	return target.Remote && (strings.TrimSpace(target.HostID) == "" || strings.TrimSpace(target.Workspace) == "")
}

// inboxKeyBinding is one process-local idempotency-key reservation: which
// session a gateway operation key is bound to, sealed with the durable item
// id once the enqueue is confirmed.
type inboxKeyBinding struct {
	sessionKey    inboxSessionKey
	originalTabID string // route proof for a vanished tab, not part of session identity
	itemID        string
	inFlight      int
	uncertain     bool
	sequence      uint64
}

// inboxKeyRegistry rejects same-key-different-target submissions (同键换目标
// 须拒绝). It is DEDUP METADATA, not a second queue (任务书 non-goal): no
// bodies, no dispatch, no ordering — the durable dedup and receipts live in
// the per-session sessioninbox stores. Process-local by design; the restart
// boundary is reported in the tl2515 receipt: after a desktop restart the
// per-session stores still dedup within their session (manifest-persisted,
// 7-day receipt TTL), while cross-target reuse detection is only relearned
// from the first same-session replay. Evicting a confirmed binding at
// capacity has the same cross-target boundary for that key.
type inboxKeyRegistry struct {
	mu       sync.Mutex
	byKey    map[string]inboxKeyBinding
	sequence uint64
}

// maxInboxKeyBindings bounds the registry. Keys are GC-generated operation
// ids; the bound keeps a runaway client from growing the map without limit.
const maxInboxKeyBindings = 4096

// Every successful reservation owns one reference, including replays.
// Only idle, confirmed records may yield space to a new key.
func (r *inboxKeyRegistry) reserve(key string, sessionKey inboxSessionKey, tabID string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byKey == nil {
		r.byKey = map[string]inboxKeyBinding{}
	}
	b, ok := r.byKey[key]
	if ok && b.sessionKey != sessionKey {
		return "inbox_idempotency_target_conflict"
	}
	if !ok {
		if len(r.byKey) >= maxInboxKeyBindings {
			var oldest string
			for k, candidate := range r.byKey {
				if candidate.inFlight == 0 && candidate.itemID != "" &&
					(oldest == "" || candidate.sequence < r.byKey[oldest].sequence) {
					oldest = k
				}
			}
			if oldest == "" {
				return "inbox_capacity_items"
			}
			delete(r.byKey, oldest)
		}
		r.sequence++
		b = inboxKeyBinding{sessionKey: sessionKey, originalTabID: tabID, sequence: r.sequence}
	}
	b.inFlight++
	r.byKey[key] = b
	return ""
}

// A refusal settles only its own attempt. A receipt resolves uncertainty
// even if another attempt failed.
func (r *inboxKeyRegistry) settle(key, itemID string, uncertain bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	b := r.byKey[key]
	b.inFlight--
	if itemID != "" {
		b.itemID = itemID
	}
	b.uncertain = b.itemID == "" && (b.uncertain || uncertain)
	if b.inFlight == 0 && b.itemID == "" && !b.uncertain {
		delete(r.byKey, key)
		return
	}
	r.byKey[key] = b
}

// A GET owns no submission reference. Check scope again after I/O in case
// a reservation changed while the receipt was being read.
func (r *inboxKeyRegistry) confirm(key string, sessionKey inboxSessionKey, itemID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	b, ok := r.byKey[key]
	if !ok {
		return true
	}
	if b.sessionKey != sessionKey || itemID == "" {
		return false
	}
	b.itemID, b.uncertain = itemID, false
	r.byKey[key] = b
	return true
}

// inboxKeyReg lazily builds the app's registry (tests construct App{} bare,
// so no constructor owns the field — same pattern as tabFanoutHubPtr).
func (a *App) inboxKeyReg() *inboxKeyRegistry {
	if r := a.inboxKeyRegPtr.Load(); r != nil {
		return r
	}
	r := &inboxKeyRegistry{}
	if a.inboxKeyRegPtr.CompareAndSwap(nil, r) {
		return r
	}
	return a.inboxKeyRegPtr.Load()
}

// gatewayInboxCoded renders one coded TabBridgeResponse in the inbox family.
func gatewayInboxCoded(status int, code, message string) servepool.TabBridgeResponse {
	return servepool.TabBridgeResponse{Status: status, Code: code, Message: message}
}

// inboxReceiptPayload is the unified wire receipt: 操作号、目标、itemId、
// disposition（任务书「统一返回」四元组）。idempotent=true = 原记录重放，
// absent = 初次受理。position 是队列当前排位、position 0 = 条目已离开队列；
// 它绝不是完成证据——完成状态从标签的回合事件流取，不从回执排位推导。
func inboxReceiptPayload(operationKey, tabID, sessionPath string, rec InboxReceiptView) map[string]any {
	payload := map[string]any{
		"operationKey": operationKey,
		"tabId":        tabID,
		"sessionPath":  sessionPath,
		"itemId":       rec.ItemID,
		"disposition":  rec.Disposition,
		"position":     rec.Position,
		"paused":       rec.Paused,
	}
	if rec.Idempotent {
		payload["idempotent"] = true
	}
	return payload
}

type inboxExpectedSettings struct {
	approvalMode, modelRef, effort, effortState string
}

// A nil override inherits an unconfirmed provider setting. Only an explicit
// empty override on a live tab confirms that the user selected auto.
func gatewayTabEffort(level *string, live bool) string {
	if level == nil {
		return ""
	}
	value := strings.TrimSpace(*level)
	if value == "" && live {
		return "auto"
	}
	return value
}

// Absence is the legacy contract. Explicit nulls, blanks and aliases must
// never normalize to a missing expectation or to the default approval mode.
// The one sanctioned blank is the explicit inherit pair (tl2631): GC
// DeliveryTracker.ready sends expectedEffort:"" (orEmpty()) alongside
// expectedEffortState:"inherit" for inherit tabs, so an empty effort string
// paired with state=inherit parses as the inherit expectation — a blank
// WITHOUT the state key still refuses to become a missing expectation.
func parseInboxSettings(mode, model, effort, state json.RawMessage) (inboxExpectedSettings, bool) {
	var s inboxExpectedSettings
	if mode != nil {
		if json.Unmarshal(mode, &s.approvalMode) != nil {
			return s, false
		}
		switch s.approvalMode {
		case control.ToolApprovalAsk, control.ToolApprovalAuto, control.ToolApprovalYolo, control.ToolApprovalDontAsk:
		default:
			return s, false
		}
	}
	if model != nil && (json.Unmarshal(model, &s.modelRef) != nil || s.modelRef == "" ||
		s.modelRef != strings.TrimSpace(s.modelRef) || strings.IndexFunc(s.modelRef, unicode.IsControl) >= 0) {
		return s, false
	}
	if effort != nil && (json.Unmarshal(effort, &s.effort) != nil ||
		s.effort != strings.TrimSpace(s.effort) || strings.IndexFunc(s.effort, unicode.IsControl) >= 0) {
		return s, false
	}
	if state != nil && (json.Unmarshal(state, &s.effortState) != nil ||
		!((s.effortState == "inherit" && s.effort == "") || (s.effortState == "explicit" && s.effort != ""))) {
		return s, false
	}
	// tl2631 同源契约：空串仅在显式 inherit 组合下合法（GC orEmpty() 线上形态）；
	// 无 state 键的空白仍按「不得归一为缺失期望」拒绝。
	if effort != nil && s.effort == "" && state == nil {
		return s, false
	}
	return s, true
}

// Caller holds runtimeAdmissionMu.RLock. Model, effort and approval switches take
// TurnStartMu, so keep it from final target capture through the enqueue.
func lockLocalInboxController(a *App, target InboxTargetView, expected ...inboxExpectedSettings) (control.SessionAPI, func(), error) {
	release := noopRuntimeAdmission
	var tab *WorkspaceTab
	if len(expected) > 0 && expected[0] != (inboxExpectedSettings{}) {
		tab = a.tabByID(target.TabID)
		if tab == nil {
			return nil, nil, control.ErrInboxSessionChanged
		}
		tab.TurnStartMu.Lock()
		release = tab.TurnStartMu.Unlock
	}
	current, err := a.captureInboxTarget(target.TabID, target.SessionPath)
	if err != nil || current != target {
		release()
		return nil, nil, control.ErrInboxSessionChanged
	}
	ctrl, err := a.inboxCtrl(target.TabID)
	if err == nil && tab != nil {
		owner := localReceiptOwner{tab: tab, ctrl: ctrl, path: target.SessionPath, generation: target.Generation, boundTabID: target.TabID}
		s := expected[0]
		changed := (s.approvalMode != "" && ctrl.ToolApprovalMode() != s.approvalMode) ||
			(s.modelRef != "" && strings.TrimSpace(ctrl.ModelRef()) != s.modelRef)
		pathMatches := owner.controllerPathMatches()
		a.mu.RLock()
		same := pathMatches && owner.matchesTabLocked(a)
		effort := gatewayTabEffort(tab.Effort, same)
		state := gatewayEffortState(tab.Effort)
		a.mu.RUnlock()
		if !same {
			release()
			return nil, nil, control.ErrInboxSessionChanged
		}
		if changed || (s.effort != "" && effort != s.effort) || (s.effortState != "" && state != s.effortState) {
			err = &inboxCodedError{code: "inbox_settings_changed", cause: errors.New("the target approval mode, model or effort changed")}
		}
	}
	if err != nil {
		release()
		return nil, nil, err
	}
	return ctrl, release, nil
}

// enqueueInboxSteerForTarget only injects into the current exact turn of the
// captured desktop tab. A stale turn or binding is rejected without follow-up
// degradation, because that would silently change the user's requested intent.
func (a *App) enqueueInboxSteerForTarget(target InboxTargetView, turnID, display, submit, key, source string, settings inboxExpectedSettings) (InboxReceiptView, error) {
	turnID = strings.TrimSpace(turnID)
	if turnID == "" || target.Remote {
		return InboxReceiptView{}, &inboxCodedError{code: "inbox_steer_rejected", cause: fmt.Errorf("a local turnId is required")}
	}
	a.runtimeAdmissionMu.RLock()
	defer a.runtimeAdmissionMu.RUnlock()
	ctrl, release, err := lockLocalInboxController(a, target, settings)
	if errors.Is(err, control.ErrInboxSessionChanged) {
		return InboxReceiptView{}, &inboxCodedError{code: "steer_target_changed", cause: fmt.Errorf("inbox target changed")}
	}
	if err != nil {
		return InboxReceiptView{}, err
	}
	defer release()
	status := ctrl.RuntimeStatus()
	if !status.Running || status.TurnID != turnID {
		return InboxReceiptView{}, &inboxCodedError{code: "steer_not_running", cause: fmt.Errorf("turn is no longer active for the target tab")}
	}
	strict, ok := ctrl.(interface {
		TryEnqueueStrictSteerForTurn(string, control.InboxRequest) (sessioninbox.InboxReceipt, error)
	})
	if !ok {
		return InboxReceiptView{}, &inboxCodedError{code: "inbox_steer_rejected", cause: fmt.Errorf("strict steer is unavailable")}
	}
	rec, err := strict.TryEnqueueStrictSteerForTurn(turnID, control.InboxRequest{
		ExpectedSessionPath: target.SessionPath, Intent: sessioninbox.IntentSteer,
		Display: display, Raw: submit, Submit: submit, Idempotency: key, Source: source,
		Extra: map[string]string{"tabId": target.TabID, "bindVersion": tabBindVersion(target.Generation)},
	})
	if err != nil {
		return InboxReceiptView{}, inboxWailsError(err)
	}
	if !rec.Idempotent {
		a.emitInboxChanged(target.TabID)
	}
	return InboxReceiptView{
		ItemID: rec.ItemID, Disposition: string(rec.Disposition), Position: rec.Position,
		Paused: rec.Paused, Idempotent: rec.Idempotent,
	}, nil
}

// Only a pre-dispatch fence can disambiguate the legacy desktop refusal.
// In particular, an opaque remote error must keep the reservation alive.
func gatewayInboxRejectionCode(err error) (string, bool) {
	code, coded := inboxErrorCodeFor(err)
	if code != "inbox_not_submitted" {
		return code, coded
	}
	if errors.Is(err, control.ErrInboxSessionChanged) {
		return "inbox_target_changed", true
	}
	return "", false
}

// A background tab can still be a skeleton after restore or idle eviction.
// Only distinguish that case for an exact, current local binding. This is a
// refusal, never permission to enqueue, switch tabs, or wake a different tab.
func (a *App) coldInboxRefusal(tabID, session, binding string) (servepool.TabBridgeResponse, bool) {
	if binding == "" || (a.registry != nil && a.registry.IsTab(tabID)) {
		return servepool.TabBridgeResponse{}, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	tab := a.tabs[tabID]
	if tab == nil || tab.ID != tabID || tab.Removed || tab.Closing || tab.Ctrl != nil ||
		tab.SessionPath != session || tabBindVersion(tab.SessionGeneration) != binding {
		return servepool.TabBridgeResponse{}, false
	}
	if tab.ReadOnly || tab.Takeover.Spectator {
		return gatewayInboxCoded(http.StatusConflict, "channel_read_only", "the channel is read-only"), true
	}
	code, ok := inboxErrorCodeFor(inboxWailsError(a.workspaceNotReadyErrLocked(tab)))
	return gatewayInboxCoded(http.StatusConflict, code, "the tab's controller is not ready"), ok
}

// gatewayTabInboxSubmit accepts a follow-up or an exact-turn steer on one tab.
func (a *App) gatewayTabInboxSubmit(tabID, deviceID string, body []byte) servepool.TabBridgeResponse {
	var req struct {
		Session              string          `json:"session"`
		BindVersion          string          `json:"bindVersion,omitempty"`
		Display              string          `json:"display"`
		Input                string          `json:"input"`
		Intent               string          `json:"intent"`
		TurnID               string          `json:"turnId,omitempty"`
		IdempotencyKey       string          `json:"idempotencyKey"`
		ExpectedApprovalMode json.RawMessage `json:"expectedApprovalMode"`
		ExpectedModelRef     json.RawMessage `json:"expectedModelRef"`
		ExpectedEffort       json.RawMessage `json:"expectedEffort"`
		ExpectedEffortState  json.RawMessage `json:"expectedEffortState"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		return gatewayInboxCoded(http.StatusBadRequest, "invalid_body", "invalid JSON body")
	}
	settings, valid := parseInboxSettings(req.ExpectedApprovalMode, req.ExpectedModelRef, req.ExpectedEffort, req.ExpectedEffortState)
	if !valid {
		return gatewayInboxCoded(http.StatusConflict, "inbox_settings_changed", "invalid expected approval mode, model or effort")
	}
	// session 是目标围栏（预期的会话路径）：没有它，「提交前切换」和同名异
	// 路径都拦不住——必须由客户端从 GET /tabs 行原样带回。
	session := strings.TrimSpace(req.Session)
	if session == "" {
		return gatewayInboxCoded(http.StatusBadRequest, "missing_session",
			"session (the expected session path of the target tab, from GET /tabs) is required")
	}
	key := strings.TrimSpace(req.IdempotencyKey)
	if key == "" {
		return gatewayInboxCoded(http.StatusBadRequest, "missing_idempotency_key",
			"idempotencyKey is required for every targeted submission")
	}
	input := strings.TrimSpace(req.Input)
	if input == "" {
		return gatewayInboxCoded(http.StatusBadRequest, "missing_input", "input is required")
	}
	intent := strings.TrimSpace(req.Intent)
	if intent == "" {
		intent = "followup"
	}
	switch intent {
	case "followup", "steer":
	default:
		return gatewayInboxCoded(http.StatusBadRequest, "unsupported_intent",
			"only followup and steer intents are accepted on the tab route")
	}
	turnID := strings.TrimSpace(req.TurnID)
	bindVersion := strings.TrimSpace(req.BindVersion)
	if intent == "steer" && (turnID == "" || bindVersion == "") {
		return gatewayInboxCoded(http.StatusBadRequest, "missing_steer_identity", "steer requires turnId and bindVersion")
	}

	// Capture first: a path alone cannot distinguish two remote hosts.
	target, err := a.CaptureInboxTarget(tabID, session)
	if err != nil {
		if intent == "steer" {
			return gatewayInboxCoded(http.StatusConflict, "steer_target_changed", err.Error())
		}
		if refusal, ok := a.coldInboxRefusal(tabID, session, bindVersion); ok {
			return refusal
		}
		return gatewayInboxCoded(http.StatusConflict, "inbox_target_changed", err.Error())
	}
	if incompleteInboxRemote(target) || (bindVersion != "" && tabBindVersion(target.Generation) != bindVersion) {
		return gatewayInboxCoded(http.StatusConflict, "inbox_target_changed", "the target tab binding changed")
	}
	if target.Remote && settings != (inboxExpectedSettings{}) {
		return gatewayInboxCoded(http.StatusConflict, "inbox_settings_changed", "remote settings cannot be verified before submission")
	}

	// 同键换目标拒绝：先订键（进程内去重元数据，见 inboxKeyRegistry 注释）。
	reg := a.inboxKeyReg()
	sessionKey := inboxSessionFor(target)
	if code := reg.reserve(key, sessionKey, tabID); code != "" {
		if code == "inbox_capacity_items" {
			return gatewayInboxCoded(http.StatusConflict, code, "operation registry full; no submission attempted")
		}
		return gatewayInboxCoded(http.StatusConflict, code,
			"this operation key was already submitted to a different session; replay it against the original target or issue a new key")
	}

	// 来源戳与 /p/<id>/inbox 门同款约定（tl2222）：设备身份骑传输头。
	source := "gateway-inbox:unknown"
	if device := strings.TrimSpace(deviceID); device != "" {
		source = "gateway-inbox:" + device
	}
	// 围栏②：最终入队处重捕对比 + 控制器 ExpectedSessionPath 围栏③。
	var receipt InboxReceiptView
	if intent == "steer" {
		receipt, err = a.enqueueInboxSteerForTarget(target, turnID, strings.TrimSpace(req.Display), input, key, source, settings)
	} else {
		receipt, err = a.enqueueInboxFollowupForTargetSource(target, strings.TrimSpace(req.Display), input, nil, key, source, settings)
	}
	if err != nil {
		if code, coded := gatewayInboxRejectionCode(err); coded {
			// coded 家族 = 确定性未提交（目标变化/只读/容量/暂停/幂等冲突…）：
			// store 未记录任何条目，释放预定让键可被合法重用。
			reg.settle(key, "", false)
			return gatewayInboxCoded(http.StatusConflict, code, err.Error())
		}
		// 不确定结局（远端运输层失败等）：条目可能已受理——保留预定，
		// 其它目标不得复用该键；同会话重放由 store 幂等兜底。
		reg.settle(key, "", true)
		return gatewayInboxCoded(http.StatusConflict, "receipt_unconfirmed",
			"check the original session and operation key via GET /tabs/{tabId}/inbox/receipt")
	}
	reg.settle(key, receipt.ItemID, false)
	return servepool.TabBridgeResponse{Payload: inboxReceiptPayload(key, tabID, target.SessionPath, receipt)}
}

// gatewayTabInboxSnapshot reads only the named local desktop controller. It
// uses the same session path and opaque bindVersion the caller saw in /tabs.
func (a *App) gatewayTabInboxSnapshot(tabID, session, bindVersion string) servepool.TabBridgeResponse {
	session = strings.TrimSpace(session)
	bindVersion = strings.TrimSpace(bindVersion)
	if session == "" || bindVersion == "" {
		return gatewayInboxCoded(http.StatusBadRequest, "missing_target_identity", "session and bindVersion are required")
	}
	a.runtimeAdmissionMu.RLock()
	defer a.runtimeAdmissionMu.RUnlock()
	tab, ctrl := a.tabAndCtrlByID(strings.TrimSpace(tabID))
	if tab == nil {
		return gatewayInboxCoded(http.StatusNotFound, "tab_not_found", "target tab was not found")
	}
	if a.tabIsReadOnly(tab) {
		return gatewayInboxCoded(http.StatusForbidden, "channel_read_only", "target tab is read-only")
	}
	if ctrl == nil {
		return gatewayInboxCoded(http.StatusServiceUnavailable, "inbox_unavailable", "target desktop controller is unavailable")
	}
	target, err := a.captureInboxTarget(strings.TrimSpace(tabID), session)
	if err != nil {
		return gatewayInboxCoded(http.StatusConflict, "inbox_target_changed", err.Error())
	}
	if target.Remote || tabBindVersion(target.Generation) != bindVersion {
		return gatewayInboxCoded(http.StatusConflict, "inbox_target_changed", "the target tab binding changed")
	}
	ctrl, err = a.inboxCtrl(tabID)
	if err != nil {
		code, coded := inboxErrorCodeFor(err)
		if !coded {
			code = "inbox_unavailable"
		}
		return gatewayInboxCoded(http.StatusConflict, code, err.Error())
	}
	snapshot := inboxSnapshotView(ctrl.InboxSnapshot())
	if snapshot.SessionPath == "" || snapshot.SessionPath != session {
		return gatewayInboxCoded(http.StatusConflict, "inbox_target_changed", "the controller inbox belongs to a different session")
	}
	current, err := a.captureInboxTarget(strings.TrimSpace(tabID), session)
	if err != nil || current != target {
		return gatewayInboxCoded(http.StatusConflict, "inbox_target_changed", "the target tab binding changed during the read")
	}
	snapshot.TabID = tabID
	snapshot.BindVersion = bindVersion
	return servepool.TabBridgeResponse{Payload: snapshot}
}

// gatewayTabInboxReceipt answers GET /tabs/<id>/inbox/receipt (tl2515):
// look up ONE operation's receipt against its original holder or the holder's
// durable record. Never answers from an arbitrary project queue; a miss is
// receipt_unconfirmed (无法证实), never "not enqueued".
func (a *App) gatewayTabInboxReceipt(tabID, key, session string) servepool.TabBridgeResponse {
	key = strings.TrimSpace(key)
	if key == "" {
		return gatewayInboxCoded(http.StatusBadRequest, "missing_key", "the key query parameter is required")
	}
	session = strings.TrimSpace(session)
	if session == "" {
		// 未钉会话时从路由标签解析（回执属于会话而非 UI 标签）。
		session = a.tabRouteSessionPath(tabID)
		if session == "" {
			return gatewayInboxCoded(http.StatusConflict, "receipt_unconfirmed",
				"the target tab is gone and no session was pinned; the receipt cannot be confirmed — this is not evidence that the item was not enqueued")
		}
	}
	reg := a.inboxKeyReg()
	reg.mu.Lock()
	binding, bound := reg.byKey[key]
	reg.mu.Unlock()

	// Only the original route can recover from its reservation alone. Any
	// other tab must independently prove it currently holds the same session.
	var target InboxTargetView
	var err error
	if bound && binding.originalTabID == tabID {
		s := binding.sessionKey
		target = InboxTargetView{TabID: tabID, SessionPath: session, Remote: s.remote, HostID: s.hostID, Workspace: s.workspace}
	} else {
		target, err = a.CaptureInboxTarget(tabID, session)
	}
	if err == nil && !incompleteInboxRemote(target) {
		scope := inboxSessionFor(target)
		if !bound || binding.sessionKey == scope {
			receipt, err := a.LookupInboxFollowupForTarget(target, key)
			if err == nil && strings.TrimSpace(receipt.ItemID) != "" && reg.confirm(key, scope, receipt.ItemID) {
				return servepool.TabBridgeResponse{Payload: inboxReceiptPayload(key, tabID, session, receipt)}
			}
		}
	}
	return gatewayInboxCoded(http.StatusConflict, "receipt_unconfirmed",
		"the receipt cannot be confirmed (expired past the dedup deadline, restart loss, or the target session is no longer held) — this is not evidence that the item was not enqueued")
}

// tabRouteSessionPath resolves the session the route tab currently holds
// (local tab first, then the remote registry).
func (a *App) tabRouteSessionPath(tabID string) string {
	a.mu.RLock()
	tab := a.tabs[tabID]
	local := tab != nil && a.tabs[tab.ID] == tab
	path := ""
	if local {
		path = strings.TrimSpace(tab.SessionPath)
	}
	a.mu.RUnlock()
	if local && path != "" {
		return path
	}
	a.registry.Mu.Lock()
	defer a.registry.Mu.Unlock()
	if remote := a.registry.Tabs[tabID]; remote != nil {
		return strings.TrimSpace(remote.Routing.CurrentPath)
	}
	return ""
}
