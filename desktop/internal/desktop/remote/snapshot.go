package desktopremote

// snapshot.go — tl2070 波1：tab 快照/status 投影状态机自 main
// （remote_tab_snapshot.go + remote_runtime_wire.go 的 UnmarshalJSON）迁入。
// RemoteTabSnapshot 是绑定面 wire 类型（①a 漂移：main 留别名）。

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

// ErrTabStatusSuperseded marks the benign lost race where a /status
// response lands after SSE-derived runtime state already advanced the tab
// revision. Adoption was correctly skipped; callers (watchdog, close policy)
// merely skip the snapshot instead of surfacing a crash.
var ErrTabStatusSuperseded = errors.New("status was superseded by newer runtime state")

type RemoteTabSnapshot struct {
	History       json.RawMessage   `json:"history"`
	Context       json.RawMessage   `json:"context,omitempty"`
	Todos         json.RawMessage   `json:"todos,omitempty"`
	Checkpoints   json.RawMessage   `json:"checkpoints,omitempty"`
	Models        json.RawMessage   `json:"models,omitempty"`
	Commands      json.RawMessage   `json:"commands,omitempty"`
	Status        json.RawMessage   `json:"status,omitempty"`
	PendingEvents []json.RawMessage `json:"pendingEvents,omitempty"`
}

// SanitizeRemoteHistory keeps older Serve builds from leaking provider-only
// transient blocks into the desktop transcript.
func SanitizeRemoteHistory(body []byte) []byte {
	var rows []map[string]json.RawMessage
	if json.Unmarshal(body, &rows) != nil {
		return body
	}
	changed := false
	for _, row := range rows {
		var role, content string
		if json.Unmarshal(row["role"], &role) != nil || role != "user" || json.Unmarshal(row["content"], &content) != nil {
			continue
		}
		clean := agent.UserPreviewText(content)
		if clean == content {
			continue
		}
		encoded, err := json.Marshal(clean)
		if err == nil {
			row["content"] = encoded
			changed = true
		}
	}
	if !changed {
		return body
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(rows) != nil {
		return body
	}
	return bytes.TrimSpace(out.Bytes())
}

type TabStatusPayload struct {
	RuntimeState    *event.RuntimeStateSnapshot `json:"runtimeState"`
	SessionName     string                      `json:"sessionName"`
	SessionPath     string                      `json:"sessionPath"`
	Running         *bool                       `json:"running"`
	PendingPrompt   *bool                       `json:"pendingPrompt"`
	BackgroundJobs  *int                        `json:"backgroundJobs"`
	CancelRequested *bool                       `json:"cancelRequested"`
	Cancellable     *bool                       `json:"cancellable"`
	// TakenOver reports Serve's single-writer handoff state: a local runtime
	// on the serve host owns the session and this tab is read-only.
	TakenOver *bool `json:"takenOver"`
}

func ApplyTabStatusPayload(tab *Tab, payload TabStatusPayload) {
	if payload.RuntimeState != nil && ValidRuntimeState(*payload.RuntimeState) {
		AcceptRuntimeStateLocked(tab, payload.SessionPath, *payload.RuntimeState, true)
		payload.Running, payload.PendingPrompt, payload.BackgroundJobs, payload.CancelRequested, payload.Cancellable = nil, nil, nil, nil, nil
	} else if payload.RuntimeState == nil && payload.Running != nil {
		// An actual legacy status confirms only its selected session. Never
		// leave a previous schema-1 observation shadowing these legacy facts.
		delete(tab.RuntimeStates, tab.Routing.CurrentPath)
		delete(tab.RuntimeUnknown, tab.Routing.CurrentPath)
		tab.Runtime.Snapshot = event.RuntimeStateSnapshot{}
		tab.Runtime.SyncFailed = false
	}
	if name := strings.TrimSpace(payload.SessionName); name != "" {
		tab.Session.Name = name
		tab.Session.NewSession = false
		tab.Session.Reset = false
	}
	if payload.Running != nil {
		tab.Runtime.Running = *payload.Running
		if tab.Routing.CurrentPath != "" {
			if tab.Routing.Running == nil {
				tab.Routing.Running = map[string]bool{}
			}
			tab.Routing.Revision++
			tab.Routing.Running[tab.Routing.CurrentPath] = *payload.Running
		}
	}
	if payload.TakenOver != nil {
		tab.Session.TakenOver = *payload.TakenOver
	}
	if payload.PendingPrompt != nil {
		tab.Runtime.PendingPrompt = *payload.PendingPrompt
	}
	if payload.BackgroundJobs != nil {
		tab.Runtime.BackgroundJobs = max(0, *payload.BackgroundJobs)
	}
	if payload.CancelRequested != nil {
		tab.Runtime.CancelRequested = *payload.CancelRequested
	}
	if payload.Cancellable != nil {
		tab.Runtime.Cancellable = *payload.Cancellable
	}
	if (tab.Runtime.Running || tab.Runtime.PendingPrompt) && tab.Runtime.TurnStartedAt <= 0 {
		tab.Runtime.TurnStartedAt = time.Now().UnixMilli()
	} else if !tab.Runtime.Running && !tab.Runtime.PendingPrompt {
		tab.Runtime.TurnStartedAt = 0
	}
}

func TabReadyBarrier(tab *Tab, pathChanged bool) bool {
	return pathChanged && tab != nil && tab.State == "ready"
}

// Decode before converting to value fields: missing false/zero facts are not
// observations of an idle runtime. Unknown extension fields remain compatible.
func DecodeRuntimeState(data json.RawMessage) (event.RuntimeStateSnapshot, error) {
	var fields map[string]json.RawMessage
	var state event.RuntimeStateSnapshot
	if err := json.Unmarshal(data, &fields); err != nil {
		return state, err
	}
	for _, key := range []string{"schemaVersion", "runtimeEpoch", "revision", "phase", "running", "pendingPrompt", "cancelRequested", "cancellable", "backgroundJobs"} {
		value, found := fields[key]
		if !found || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return state, fmt.Errorf("runtime state missing %s", key)
		}
	}
	if err := json.Unmarshal(data, &state); err != nil {
		return state, err
	}
	if !ValidRuntimeState(state) {
		return state, fmt.Errorf("invalid runtime state")
	}
	return state, nil
}

func (p *TabStatusPayload) UnmarshalJSON(data []byte) error {
	type plain TabStatusPayload
	var wire struct {
		*plain
		State json.RawMessage `json:"runtimeState"`
	}
	wire.plain = (*plain)(p)
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.State) == 0 {
		return nil
	}
	state, err := DecodeRuntimeState(wire.State)
	if err != nil {
		return err
	}
	p.RuntimeState = &state
	return nil
}
