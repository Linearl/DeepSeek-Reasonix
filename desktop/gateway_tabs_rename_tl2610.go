package main

// tl2610: the POST /tabs/<id>/rename action — topic rename over the gateway
// with the four-field binding guard. Registers in gatewayTabActions
// (gateway_tabs_bridge.go).

import (
	"encoding/json"
	"net/http"
	"strings"

	"reasonix/internal/servepool"
)

// gatewayTabRenameRequest is the POST /tabs/<id>/rename body. The four
// binding fields — tabId (route), topicId, sessionPath, bindVersion — must
// echo the client's /tabs row; any mismatch refuses without side effects.
// Only the display title changes (App.RenameTopic): the session file name,
// topic ID and bindVersion stay untouched.
type gatewayTabRenameRequest struct {
	Title       string `json:"title"`
	TopicID     string `json:"topicId"`
	SessionPath string `json:"sessionPath"`
	BindVersion string `json:"bindVersion"`
}

func tabActionRename(a *App, tabID, _ string, body []byte) servepool.TabBridgeResponse {
	var req gatewayTabRenameRequest
	if len(body) == 0 || json.Unmarshal(body, &req) != nil {
		return codedTabActionError(http.StatusBadRequest, "invalid_body",
			"rename requires a JSON body with title, topicId, sessionPath and bindVersion")
	}
	title := strings.TrimSpace(req.Title)
	topicID := strings.TrimSpace(req.TopicID)
	sessionPath := strings.TrimSpace(req.SessionPath)
	bindVersion := strings.TrimSpace(req.BindVersion)
	if title == "" || topicID == "" || sessionPath == "" || bindVersion == "" {
		return codedTabActionError(http.StatusBadRequest, "invalid_body",
			"title, topicId, sessionPath and bindVersion are required")
	}
	target := a.gatewayActionTarget(tabID)
	if target == nil {
		return codedTabActionError(http.StatusNotFound, "tab_not_found", "no such tab")
	}
	if target.tab.ID != tabID || target.topicID != topicID || target.path != sessionPath || tabBindVersion(target.generation) != bindVersion {
		return tabBindingConflict()
	}
	if err := a.RenameTopic(topicID, title); err != nil {
		return codedTabActionError(http.StatusConflict, "rename_failed", err.Error())
	}
	entry, ok := a.gatewayTabEntry(tabID)
	if !ok {
		return codedTabActionError(http.StatusServiceUnavailable, "rename_failed", "tab vanished after rename")
	}
	return servepool.TabBridgeResponse{Entry: &entry}
}
