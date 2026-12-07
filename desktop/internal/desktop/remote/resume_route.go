package desktopremote

// resume_route.go — tl2070 波1：provisional resume 路由状态机自 main
// （remote_tab_resume_route.go）迁入。字段随 tabcore.WorkspaceTab 先例
// 全导出（main 侧 binds 的 resume 编排段经别名消费字段）。

import (
	"encoding/json"
	"strings"
)

type TabProvisionalResume struct {
	TargetPath        string
	PreviousPath      string
	PathRevision      uint64
	PreviousPending   map[string]json.RawMessage
	PreviousRuntime   TabRuntimeState
	Active            bool
	SelectionRevision uint64
	PreviousSelection *TabOpenSelection
}

func ProbeTabFrame(frame string) (kind, path string, current, reset bool) {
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

func RestoreTabProvisionalRouteLocked(current *Tab, route TabProvisionalResume) {
	current.Routing.CurrentPath = route.PreviousPath
	current.Routing.PathRevision++
	current.Routing.RehydratingPath = ""
	current.Routing.RehydratingFrames = nil
	current.Routing.Revision++
	current.PendingEvents = route.PreviousPending
	restoredRuntime := route.PreviousRuntime
	restoredRuntime.Revision = max(current.Runtime.Revision, route.PreviousRuntime.Revision) + 1
	current.Runtime = restoredRuntime
}

func CloneRemotePendingEvents(src map[string]json.RawMessage) map[string]json.RawMessage {
	if src == nil {
		return nil
	}
	dst := make(map[string]json.RawMessage, len(src))
	for key, frame := range src {
		dst[key] = append(json.RawMessage(nil), frame...)
	}
	return dst
}

func RemotePendingEventKey(kind string, frame json.RawMessage) string {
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
