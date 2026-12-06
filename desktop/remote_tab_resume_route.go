package main

import (
	"encoding/json"
	"strings"
)

type remoteTabProvisionalResume struct {
	targetPath        string
	previousPath      string
	pathRevision      uint64
	previousPending   map[string]json.RawMessage
	previousRuntime   remoteTabRuntimeState
	active            bool
	selectionRevision uint64
	previousSelection *remoteTabOpenSelection
}

func probeRemoteTabFrame(frame string) (kind, path string, current, reset bool) {
	var probe struct {
		Kind           string `json:"kind"`
		SessionPath    string `json:"sessionPath"`
		SessionCurrent bool   `json:"sessionCurrent"`
		SessionReset   bool   `json:"sessionReset"`
	}
	kind = "?"
	if json.Unmarshal([]byte(frame), &probe) == nil && probe.Kind != "" {
		kind = probe.Kind
	}
	return kind, strings.TrimSpace(probe.SessionPath), probe.SessionCurrent, probe.SessionReset
}





func restoreRemoteTabProvisionalRouteLocked(current *remoteTab, route remoteTabProvisionalResume) {
	current.Routing.CurrentPath = route.previousPath
	current.Routing.PathRevision++
	current.Routing.RehydratingPath = ""
	current.Routing.RehydratingFrames = nil
	current.Routing.Revision++
	current.PendingEvents = route.previousPending
	restoredRuntime := route.previousRuntime
	restoredRuntime.Revision = max(current.Runtime.Revision, route.previousRuntime.Revision) + 1
	current.Runtime = restoredRuntime
}











func cloneRemotePendingEvents(src map[string]json.RawMessage) map[string]json.RawMessage {
	if src == nil {
		return nil
	}
	dst := make(map[string]json.RawMessage, len(src))
	for key, frame := range src {
		dst[key] = append(json.RawMessage(nil), frame...)
	}
	return dst
}

func remotePendingEventKey(kind string, frame json.RawMessage) string {
	var probe struct {
		Approval *struct {
			ID string `json:"id"`
		} `json:"approval"`
		Ask *struct {
			ID string `json:"id"`
		} `json:"ask"`
	}
	_ = json.Unmarshal(frame, &probe)
	id := ""
	if probe.Approval != nil {
		id = probe.Approval.ID
	} else if probe.Ask != nil {
		id = probe.Ask.ID
	}
	return kind + ":" + strings.TrimSpace(id)
}


