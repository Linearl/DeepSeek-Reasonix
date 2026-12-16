package main

import (
	"encoding/json"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"testing"
)

// 任务536：prompt_closed 必须同步清掉 remote tab 的挂起面板缓存——远端会话
// 重连时按 pendingEvents 重放面板，缓存不清就会复活动已死的 ask/approval 卡，
// 用户提交只会得到 "prompt is not pending"（536 现场的 remote 形态）。
func TestExpireRemotePendingPromptEventClearsCachedPanel(t *testing.T) {
	a := newAppWithRemoteRegistry(map[string]*remoteTab{})
	meta := TabMeta{ID: "tab-536"}
	a.registry.Mu.Lock()
	a.registry.Tabs[meta.ID] = &remoteTab{
		Runtime: desktopremote.TabRuntimeState{PendingPrompt: true, Cancellable: true},
		PendingEvents: map[string]json.RawMessage{
			"ask_request:3":      json.RawMessage(`{"kind":"ask_request","ask":{"id":"3"}}`),
			"approval_request:5": json.RawMessage(`{"kind":"approval_request","approval":{"id":"5"}}`),
		},
	}
	a.registry.Mu.Unlock()

	// ask 关闭信号（promptId 形态）：只清 ask 缓存，approval 缓存保留。
	a.registry.ExpireRemotePendingPromptEvent(meta.ID, 1, json.RawMessage(`{"kind":"prompt_closed","promptKind":"ask","promptId":"3"}`))
	a.registry.Mu.Lock()
	tab := a.registry.Tabs[meta.ID]
	_, askLeft := tab.PendingEvents["ask_request:3"]
	_, approvalLeft := tab.PendingEvents["approval_request:5"]
	prompt := tab.Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if askLeft {
		t.Fatal("prompt_closed(ask) 后 ask_request 缓存仍在，重连会复活死面板")
	}
	if !approvalLeft {
		t.Fatal("prompt_closed(ask) 不得误伤 approval 缓存")
	}
	if !prompt {
		t.Fatal("approval 缓存仍在时 pendingPrompt 不得翻转")
	}

	// approval 关闭信号（itemId 形态 + promptKind=approval）：清掉最后一个，
	// pendingPrompt 随之归零。
	a.registry.ExpireRemotePendingPromptEvent(meta.ID, 1, json.RawMessage(`{"kind":"prompt_closed","promptKind":"approval","itemId":"5"}`))
	a.registry.Mu.Lock()
	pending := len(a.registry.Tabs[meta.ID].PendingEvents)
	prompt = a.registry.Tabs[meta.ID].Runtime.PendingPrompt
	a.registry.Mu.Unlock()
	if pending != 0 {
		t.Fatalf("缓存剩 %d 条，want 0", pending)
	}
	if prompt {
		t.Fatal("缓存清空后 pendingPrompt 必须归零")
	}

	// 缺 id/缺 kind 的坏帧是 fail-safe 无操作（保持 536 前行为）。
	a.registry.ExpireRemotePendingPromptEvent(meta.ID, 1, json.RawMessage(`{"kind":"prompt_closed"}`))
	a.registry.Mu.Lock()
	pending = len(a.registry.Tabs[meta.ID].PendingEvents)
	a.registry.Mu.Unlock()
	if pending != 0 {
		t.Fatalf("坏帧不得改缓存状态：剩 %d 条", pending)
	}
}
