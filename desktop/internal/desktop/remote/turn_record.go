package desktopremote

import (
	"encoding/json"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
)

// turn_record.go — tl2083 波3 批4：泵侧 turn 记录段自 main（binds_remote.go）
// 迁入。全部为 r.Mu/r.Tabs 纯状态面 + 既有 OnRemoteEvent hook，零新 App 能力
// 触点；wails 绑定面不受影响（迁移函数均为非绑定编排方法）。

func (r *Registry) CompleteRemoteTabTurn(tabID string, gen uint64) {
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		r.Mu.Unlock()
		return
	}
	tab.Runtime.Revision++
	tab.PendingEvents = nil
	tab.Runtime.Running = false
	tab.Runtime.TurnStartedAt = 0
	tab.Runtime.PendingPrompt = false
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = tab.Runtime.BackgroundJobs > 0
	// A completed turn makes the fresh session non-blank even when the
	// best-effort /sessions title lookup fails. New Topic must never reuse
	// a conversation that already has a completed turn.
	tab.Session.Reset = false
	meta := RemoteTabMetaLocked(tab)
	r.Mu.Unlock()
	r.emitRemoteEvent("remote-tab:updated", meta)
}

func (r *Registry) RecordRemoteTabTurnStarted(tabID string, gen uint64, frame json.RawMessage) {
	var payload struct {
		TurnStartedAt int64 `json:"turnStartedAt"`
	}
	_ = json.Unmarshal(frame, &payload)
	if payload.TurnStartedAt <= 0 {
		payload.TurnStartedAt = time.Now().UnixMilli()
	}
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		r.Mu.Unlock()
		return
	}
	tab.Runtime.Revision++
	tab.Runtime.Running = true
	tab.Runtime.TurnStartedAt = payload.TurnStartedAt
	tab.Runtime.PendingPrompt = false
	tab.Runtime.CancelRequested = false
	tab.Runtime.Cancellable = true
	meta := RemoteTabMetaLocked(tab)
	r.Mu.Unlock()
	r.emitRemoteEvent("remote-tab:updated", meta)
}

func (r *Registry) CacheRemotePendingEvent(tabID string, gen uint64, kind string, frame json.RawMessage) {
	key := RemotePendingEventKey(kind, frame)
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	if tab == nil || tab.Gen != gen {
		r.Mu.Unlock()
		return
	}
	tab.Runtime.Revision++
	if tab.PendingEvents == nil {
		tab.PendingEvents = make(map[string]json.RawMessage)
	}
	tab.PendingEvents[key] = append(json.RawMessage(nil), frame...)
	tab.Runtime.PendingPrompt = true
	tab.Runtime.Cancellable = true
	meta := RemoteTabMetaLocked(tab)
	r.Mu.Unlock()
	r.emitRemoteEvent("remote-tab:updated", meta)
}

func (r *Registry) ClearRemotePendingEvent(tabID, kind, callID string) {
	r.Mu.Lock()
	var meta tabcore.TabMeta
	changed := false
	if tab := r.Tabs[tabID]; tab != nil {
		tab.Runtime.Revision++
		delete(tab.PendingEvents, kind+":"+strings.TrimSpace(callID))
		pending := len(tab.PendingEvents) > 0
		changed = tab.Runtime.PendingPrompt != pending
		tab.Runtime.PendingPrompt = pending
		meta = RemoteTabMetaLocked(tab)
	}
	r.Mu.Unlock()
	if changed {
		r.emitRemoteEvent("remote-tab:updated", meta)
	}
}

// ExpireRemotePendingPromptEvent drops the cached ask/approval panel frame a
// prompt_closed signal names (任务536). The prompt is gone backend-side, so a
// reconnecting remote tab must not replay a dead panel whose submissions are
// refused with "prompt is not pending". The frame carries promptKind ("ask" |
// "approval" | ...) and the prompt id in promptId/itemId; an unparsable frame
// clears nothing (fail-safe: a stale cache is the pre-536 behavior).
func (r *Registry) ExpireRemotePendingPromptEvent(tabID string, gen uint64, frame json.RawMessage) {
	var probe struct {
		PromptKind string `json:"promptKind"`
		PromptID   string `json:"promptId"`
		ItemID     string `json:"itemId"`
	}
	_ = json.Unmarshal(frame, &probe)
	id := strings.TrimSpace(probe.PromptID)
	if id == "" {
		id = strings.TrimSpace(probe.ItemID)
	}
	if id == "" {
		return
	}
	switch strings.TrimSpace(probe.PromptKind) {
	case "ask":
		r.ClearRemotePendingEvent(tabID, "ask_request", id)
	case "approval", "plan", "recovery":
		r.ClearRemotePendingEvent(tabID, "approval_request", id)
	}
}

// TabCurrentModel reports the tab's cached model selection. Callers outside
// the domain (model catalogs, plan usage) use it to resolve the effective
// model without racing the tab table.
func (r *Registry) TabCurrentModel(tabID string) (string, bool) {
	if !r.IsTab(tabID) {
		return "", false
	}
	r.Mu.Lock()
	tab := r.Tabs[tabID]
	cur := ""
	if tab != nil {
		cur = tab.Model
	}
	r.Mu.Unlock()
	return cur, true
}
