// tl2531: desktop-inline answers for the virtual scope's session-ops routes
// (attachments, todos, model, tool-approval-mode, composer-profile, submit
// slash commands) — consulted BEFORE the owning-project forward. Why inline:
// the desktop already holds Global-native sessions (the /inbox/items gate
// pattern); a dedicated backend would be a second truth source, and every op
// here is an existing desktop capability. All rejections answer coded JSON
// {"error","code"} — GC surfaces the error text (跨仓契约 20261227); session-log
// shapes ride the desktop's own switch paths (no new event types, tl2532 lane).
package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"reasonix/internal/control"
	"reasonix/internal/provider"
	"reasonix/internal/servepool"
)

// installServePoolVirtualSessionGate wires the app-owned session-ops gate
// into the gateway (the inbox-gate placement, servepool_host.go).
func (a *App) installServePoolVirtualSessionGate(gw *servepool.Gateway) {
	if gw == nil {
		return
	}
	gw.SetVirtualSessionGate(a.servePoolVirtualSessionGate)
}

// virtualGateJSONError is the coded-body writer for every gate-written
// error (the servePoolInboxGate family: {"error","code"}, Marshal-escaped
// so request-derived text never leaves the encoder unescaped — tl2297).
func virtualGateJSONError(status int, code, message string) (bool, int, string, []byte, http.Header) {
	payload, merr := json.Marshal(map[string]string{"error": message, "code": code})
	if merr != nil {
		payload = []byte(`{"error":"virtual session op failed","code":"virtual_session_op_failed"}`)
	}
	return true, status, "application/json", payload, nil
}

// isGlobalScopeSessionPath reports whether the session transcript lives in
// the desktop Global scope's session dir (desktopSessionDir("")) — the
// family no pooled project serve owns.
func isGlobalScopeSessionPath(path string) bool {
	dir := desktopSessionDir("")
	if dir == "" || path == "" {
		return false
	}
	got := filepath.ToSlash(filepath.Clean(filepath.Dir(filepath.Clean(path))))
	want := filepath.ToSlash(filepath.Clean(dir))
	return strings.EqualFold(got, want)
}

// tabHoldingGatewaySession snapshots the first workspace tab whose current
// session matches path (the servePoolInboxGate lookup, shared).
func (a *App) tabHoldingGatewaySession(path string) localReceiptOwner {
	key := sessionRuntimeKey(path)
	if key == "" {
		return localReceiptOwner{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, tab := range a.tabs {
		if tab != nil && sessionRuntimeKey(tabCurrentSessionPath(tab)) == key {
			return localReceiptOwner{tab: tab, ctrl: tab.Ctrl, path: path, generation: tab.SessionGeneration}
		}
	}
	return localReceiptOwner{}
}

var errVirtualBindingChanged = errors.New("session binding changed")

// Called under the selected tab's TurnStartMu, before any switch or no-op.
// Read the controller path outside a.mu. Rebinding also takes TurnStartMu.
func (owner localReceiptOwner) checkVirtualWrite(a *App) error {
	if !owner.controllerPathMatches() {
		return errVirtualBindingChanged
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	if !owner.matchesTabLocked(a) {
		return errVirtualBindingChanged
	}
	return nil
}

func (owner localReceiptOwner) controllerPathMatches() bool {
	if owner.boundTabID != "" {
		return owner.ctrl != nil && owner.path != "" && owner.ctrl.SessionPath() == owner.path
	}
	return owner.ctrl != nil && sessionRuntimeKey(owner.ctrl.SessionPath()) == sessionRuntimeKey(owner.path)
}

func (owner localReceiptOwner) matchesTabLocked(a *App) bool {
	tab := owner.tab
	if tab.Removed || tab.Closing || tab.ReadOnly || tab.Takeover.Spectator || a.tabs[tab.ID] != tab ||
		tab.Ctrl != owner.ctrl || tab.SessionGeneration != owner.generation {
		return false
	}
	if owner.boundTabID != "" {
		return tab.ID == owner.boundTabID && tab.SessionPath == owner.path && tab.Ready &&
			a.sessionRuntimeViewLocked(tab).Phase == sessionRuntimeReady && !a.shuttingDown.Load() &&
			(a.registry == nil || !a.registry.IsTab(tab.ID))
	}
	return tab.SessionPath == "" || sessionRuntimeKey(tab.SessionPath) == sessionRuntimeKey(owner.path)
}

// virtualGateRoot: the holding tab's root, else the Global workspace root
// for global-scope sessions (a real workspace on disk — upload/read-back
// keep working across tab closes, matching the real-project behavior).
func virtualGateRoot(tab *WorkspaceTab, globalScope bool) string {
	if tab != nil {
		return tab.WorkspaceRoot
	}
	if globalScope {
		return globalWorkspaceRoot()
	}
	return ""
}

func (a *App) servePoolVirtualSessionGate(req servepool.VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
	switch req.Op {
	case "tool-approval-mode", "composer-profile", "model", "submit":
		if req.Query.Has("expectedTabId") || req.Query.Has("expectedBindVersion") {
			return boundGatewaySettingsWrite(a, req)
		}
	}
	if req.Op == "tool-approval-mode" || req.Op == "composer-profile" {
		return virtualSwitchErrorResponse(errVirtualBindingChanged)
	}
	owner := a.tabHoldingGatewaySession(req.SessionPath)
	tab := owner.tab
	globalScope := isGlobalScopeSessionPath(req.SessionPath)
	switch req.Op {
	case "attachments":
		return a.virtualGateUploadAttachment(tab, globalScope, req.Body)
	case "attachment":
		return virtualGateReadAttachment(tab, globalScope, req.Query.Get("path"))
	case "todos":
		return a.virtualGateTodos(tab, globalScope)
	case "delete-session":
		// tl2677: GC 会话列表左滑删除 rides the desktop delete chain
		// (App.deleteSession → the .trash bucket move).
		return a.virtualGateDeleteSession(req.SessionPath)
	default:
		return a.virtualGateSessionWrite(owner, globalScope, req.Op, req.Body)
	}
}

// Capture the named generation only. Each switch rechecks the captured
// controller, generation and write authority under the turn-start lock.
func boundGatewaySettingsWrite(a *App, req servepool.VirtualSessionGateRequest) (bool, int, string, []byte, http.Header) {
	id, version := req.Query.Get("expectedTabId"), req.Query.Get("expectedBindVersion")
	a.mu.RLock()
	tab := a.tabs[id]
	if id == "" || len(req.Query["expectedTabId"]) != 1 || len(req.Query["expectedBindVersion"]) != 1 ||
		tab == nil || tab.ID != id || tab.SessionPath != req.SessionPath || tabBindVersion(tab.SessionGeneration) != version {
		a.mu.RUnlock()
		return virtualSwitchErrorResponse(errVirtualBindingChanged)
	}
	owner := localReceiptOwner{tab: tab, ctrl: tab.Ctrl, path: req.SessionPath, generation: tab.SessionGeneration, boundTabID: id}
	a.mu.RUnlock()
	if owner.ctrl == nil {
		if refusal, ok := a.coldInboxRefusal(id, req.SessionPath, version); ok {
			return virtualGateJSONError(refusal.Status, refusal.Code, refusal.Message)
		}
		return virtualSwitchErrorResponse(errVirtualBindingChanged)
	}
	owner.approvalRevision = expectedSetting(req.Query, "expectedApprovalRevision")
	owner.expectedModelRef = expectedSetting(req.Query, "expectedModelRef")
	return a.virtualGateSessionWrite(owner, false, req.Op, req.Body)
}

// virtualGateUploadAttachment: serve's uploadAttachment wire (base64 in,
// {"ref"} out, 50 MiB ceiling) for Global-native / desktop-held sessions; an
// unheld real-project session declines so the owning-serve forward answers.
func (a *App) virtualGateUploadAttachment(tab *WorkspaceTab, globalScope bool, body []byte) (bool, int, string, []byte, http.Header) {
	if tab == nil && !globalScope {
		return false, 0, "", nil, nil
	}
	root := virtualGateRoot(tab, globalScope)
	if root == "" {
		return virtualGateJSONError(http.StatusBadRequest, "workspace_root_unknown", "workspace root unknown")
	}
	var reqBody struct {
		Data string `json:"data"`
		Mime string `json:"mime"`
	}
	if err := json.Unmarshal(body, &reqBody); err != nil || reqBody.Data == "" {
		return virtualGateJSONError(http.StatusBadRequest, "missing_data", "data field required (base64-encoded image)")
	}
	raw, err := base64.StdEncoding.DecodeString(reqBody.Data)
	if err != nil {
		// URL-safe fallback, the serve decode ladder.
		raw, err = base64.URLEncoding.DecodeString(reqBody.Data)
		if err != nil {
			return virtualGateJSONError(http.StatusBadRequest, "bad_base64", "invalid base64 data")
		}
	}
	if int64(len(raw)) > provider.MaxImageAttachmentBytes {
		return virtualGateJSONError(http.StatusRequestEntityTooLarge, "attachment_too_large",
			"file too large (max 50 MiB): "+control.ErrImageAttachmentTooLarge.Error())
	}
	ref, err := control.SaveImageBytesInRoot(root, strings.TrimSpace(reqBody.Mime), raw)
	if err != nil {
		return virtualGateJSONError(http.StatusBadRequest, "attachment_save_failed", err.Error())
	}
	payload, _ := json.Marshal(map[string]string{"ref": ref})
	return true, http.StatusOK, "application/json", payload, nil
}

// virtualGateReadAttachment: shared flat attachment containment and file-type
// checks with buffered bytes — ≤50 MiB; GC's loader does not range-request.
func virtualGateReadAttachment(tab *WorkspaceTab, globalScope bool, relPath string) (bool, int, string, []byte, http.Header) {
	if tab == nil && !globalScope {
		return false, 0, "", nil, nil
	}
	root := virtualGateRoot(tab, globalScope)
	if root == "" {
		return virtualGateJSONError(http.StatusBadRequest, "workspace_root_unknown", "workspace root unknown")
	}
	img, err := control.OpenAttachmentInRoot(root, relPath)
	if err != nil {
		if errors.Is(err, control.ErrImageAttachmentTooLarge) {
			return virtualGateJSONError(http.StatusRequestEntityTooLarge, "attachment_too_large", err.Error())
		}
		return virtualGateJSONError(http.StatusNotFound, "attachment_not_found", err.Error())
	}
	defer img.Close()
	data, err := io.ReadAll(io.LimitReader(img.File, provider.MaxImageAttachmentBytes+1))
	if err != nil {
		return virtualGateJSONError(http.StatusInternalServerError, "attachment_read_failed", err.Error())
	}
	if len(data) > provider.MaxImageAttachmentBytes {
		return virtualGateJSONError(http.StatusRequestEntityTooLarge, "attachment_too_large", control.ErrImageAttachmentTooLarge.Error())
	}
	header := http.Header{}
	header.Set("Cache-Control", "private, max-age=3600")
	header.Set("Content-Disposition", control.AttachmentContentDisposition(img.Name))
	header.Set("X-Content-Type-Options", "nosniff")
	return true, http.StatusOK, img.Mime, data, header
}

// virtualGateTodos: held → the holding controller's todos in serve's wire
// shape; unheld global → [] (todos are runtime state — 有则显示，无则空不报错);
// unheld real-project declines so the owning-serve forward answers.
func (a *App) virtualGateTodos(tab *WorkspaceTab, globalScope bool) (bool, int, string, []byte, http.Header) {
	if tab == nil {
		if !globalScope {
			return false, 0, "", nil, nil
		}
		return true, http.StatusOK, "application/json", []byte("[]"), nil
	}
	ctrl, err := a.inboxCtrl(tab.ID)
	if err != nil {
		return virtualGateJSONError(http.StatusConflict, "session_not_ready", err.Error())
	}
	raw := ctrl.Todos()
	out := make([]map[string]any, 0, len(raw))
	for _, t := range raw {
		item := map[string]any{"content": t.Content, "status": t.Status}
		if t.ActiveForm != "" {
			item["activeForm"] = t.ActiveForm
		}
		if t.Level != 0 {
			item["level"] = t.Level
		}
		out = append(out, item)
	}
	payload, _ := json.Marshal(out)
	return true, http.StatusOK, "application/json", payload, nil
}

// virtualSessionWriteOps carries the desktop's tab-scoped switch paths so
// the wire/parse layer tests without a live app (the effortSwitcher host
// pattern); production fills it from the App methods.
type virtualSessionWriteOps struct {
	switchModel  func(tabID, ref string) error
	switchEffort func(tabID, level string) error
	setApproval  func(tabID, mode string) error
	composer     func(tabID, collaborationMode string, toolApprovalMode *string, goal string) ([]string, error)
}

func (a *App) realVirtualSessionWriteOps(owner localReceiptOwner) virtualSessionWriteOps {
	check := func() error { return owner.checkVirtualWrite(a) }
	return virtualSessionWriteOps{
		switchModel: func(_ string, ref string) error {
			id := owner.tab.ID
			return switchLocalTabModel(a, owner.tab, id, ref, a.deferredRebuildSequence(id), check)
		},
		switchEffort: func(_ string, level string) error {
			return a.effortSwitcher().SetForSession(effortSwitchHost{effortFetchHost{a}}, owner.tab, level, func() error {
				if err := check(); err != nil {
					return err
				}
				if owner.boundTabID != "" && (owner.expectedModelRef == "" || owner.ctrl.ModelRef() != owner.expectedModelRef) {
					return errSettingsChanged
				}
				return nil
			})
		},
		setApproval: func(_ string, mode string) error {
			_, err := a.setToolApprovalModeForTabInner(owner.tab, mode, false, &owner)
			return err
		},
		composer: func(_ string, collaboration string, approval *string, goal string) ([]string, error) {
			return setLocalComposerProfile(a, owner.tab, collaboration, approval, goal, &owner)
		},
	}
}

// virtualGateSessionWrite: unheld real-project sessions decline (the
// owning-serve forward answers); unheld global sessions answer the coded
// 409 session_not_held family (next step POST /tabs/open exists, tl2222).
func (a *App) virtualGateSessionWrite(owner localReceiptOwner, globalScope bool, op string, body []byte) (bool, int, string, []byte, http.Header) {
	if owner.tab == nil {
		if !globalScope {
			return false, 0, "", nil, nil
		}
		return virtualGateJSONError(http.StatusConflict, "session_not_held",
			"session not held by the desktop; open it as a desktop tab (POST /tabs/open), then resend")
	}
	// Model and effort already take the rebuild barrier. Approval switches
	// need admission protection against eviction and close before TurnStartMu.
	if op == "tool-approval-mode" || op == "composer-profile" {
		a.runtimeAdmissionMu.RLock()
		defer a.runtimeAdmissionMu.RUnlock()
	}
	return runVirtualSessionWrite(a.realVirtualSessionWriteOps(owner), owner.tab.ID, op, body)
}

// runVirtualSessionWrite: serve wire parity — model→204; approval-mode→204;
// composer-profile→200 {"drainedApprovalIDs"}; submit intercepts /effort and
// /model (serve text-command family); turn-shaped input → coded inbox pointer.
func runVirtualSessionWrite(ops virtualSessionWriteOps, tabID, op string, body []byte) (bool, int, string, []byte, http.Header) {
	var reqBody struct {
		Input             string          `json:"input"`
		Ref               string          `json:"ref"`
		Mode              string          `json:"mode"`
		CollaborationMode string          `json:"collaborationMode"`
		ToolApprovalMode  json.RawMessage `json:"toolApprovalMode"`
		Goal              string          `json:"goal"`
	}
	decodeErr := json.Unmarshal(body, &reqBody)
	if decodeErr != nil {
		return virtualGateJSONError(http.StatusBadRequest, "bad_request_body", "bad body")
	}

	switchModelByRef := func(ref string) (bool, int, string, []byte, http.Header) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return virtualGateJSONError(http.StatusBadRequest, "missing_model_ref", "missing model ref")
		}
		if err := ops.switchModel(tabID, ref); err != nil {
			return virtualSwitchErrorResponse(err)
		}
		return true, http.StatusNoContent, "", nil, nil
	}

	switch op {
	case "model":
		return switchModelByRef(reqBody.Ref)

	case "tool-approval-mode":
		mode := strings.ToLower(strings.TrimSpace(reqBody.Mode))
		switch mode {
		case control.ToolApprovalAsk, control.ToolApprovalAuto, control.ToolApprovalYolo:
		default:
			return virtualGateJSONError(http.StatusBadRequest, "bad_mode", "mode must be ask, auto, or yolo")
		}
		// The drained list is serve's 204 shape (ignored there too — the
		// approval-drain receipt is the composer-profile response's job).
		if err := ops.setApproval(tabID, mode); err != nil {
			return virtualSwitchErrorResponse(err)
		}
		return true, http.StatusNoContent, "", nil, nil

	case "composer-profile":
		var approval *string
		if reqBody.ToolApprovalMode != nil {
			approval = new(string)
			decodeErr = json.Unmarshal(reqBody.ToolApprovalMode, approval)
		}
		if decodeErr != nil {
			return virtualGateJSONError(http.StatusBadRequest, "bad_request_body", "bad body")
		}
		collaborationMode := strings.ToLower(strings.TrimSpace(reqBody.CollaborationMode))
		switch collaborationMode {
		case "normal", "plan", "goal", "autopilot":
		default:
			return virtualGateJSONError(http.StatusBadRequest, "bad_collaboration_mode",
				"collaboration mode must be normal, plan, goal, or autopilot")
		}
		drained, err := ops.composer(tabID, collaborationMode, approval, reqBody.Goal)
		if errors.Is(err, errVirtualBindingChanged) || errors.Is(err, errSettingsChanged) {
			return virtualSwitchErrorResponse(err)
		}
		if err != nil {
			// Serve parity: ApplyComposerProfile failures answer 503.
			return virtualGateJSONError(http.StatusServiceUnavailable, "composer_profile_failed", err.Error())
		}
		if drained == nil {
			drained = []string{}
		}
		payload, _ := json.Marshal(map[string]any{"drainedApprovalIDs": drained})
		return true, http.StatusOK, "application/json", payload, nil

	case "submit":
		input := strings.TrimSpace(reqBody.Input)
		if strings.HasPrefix(input, "/effort") {
			level := strings.TrimSpace(strings.TrimPrefix(input, "/effort"))
			if level == "" {
				return virtualGateJSONError(http.StatusBadRequest, "missing_effort_level", "missing effort level")
			}
			if err := ops.switchEffort(tabID, level); err != nil {
				return virtualSwitchErrorResponse(err)
			}
			return true, http.StatusNoContent, "", nil, nil
		}
		if strings.HasPrefix(input, "/model ") {
			return switchModelByRef(strings.TrimSpace(strings.TrimPrefix(input, "/model")))
		}
		return virtualGateJSONError(http.StatusNotImplemented, "submit_not_supported",
			"turn submission on the virtual scope rides POST /inbox/items; POST /submit carries only the /effort and /model commands here")

	default:
		return virtualGateJSONError(http.StatusNotImplemented, "op_not_implemented", "unknown session op "+op)
	}
}

// virtualSwitchErrorResponse maps switch failures onto the serve families:
// unknown-target refusals are 400; everything else is the 409 conflict
// family (active work / session in use / session changed).
func virtualSwitchErrorResponse(err error) (bool, int, string, []byte, http.Header) {
	msg := err.Error()
	switch {
	case errors.Is(err, errSettingsChanged):
		return virtualGateJSONError(http.StatusConflict, "settings_changed", msg)
	case errors.Is(err, errVirtualBindingChanged):
		return virtualGateJSONError(http.StatusConflict, "bind_conflict", msg)
	case strings.Contains(msg, "unknown model"),
		strings.Contains(msg, "not configurable"),
		strings.Contains(msg, "unknown provider"),
		strings.Contains(msg, "must be"):
		return virtualGateJSONError(http.StatusBadRequest, "switch_refused", msg)
	default:
		return virtualGateJSONError(http.StatusConflict, "switch_failed", msg)
	}
}
