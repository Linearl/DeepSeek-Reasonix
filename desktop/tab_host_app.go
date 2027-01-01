package main

// tab_host_app.go — tl2010e C 批：tabcore.Host 的 main 侧实现（tl2010c 拍板②
// Host 15 方法/接口注入随 Host 同款）。锁获取点全部留在 main（D14 锁域纪律）；
// sink 域兄弟步骤经 newTabSink 注入钩子；WorkspaceTab 域控制经 wireTabHooks 注入。

import (
	"context"

	"reasonix/desktop/internal/desktop/botapp"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/event"
)

// hostApp implements tabcore.Host on top of *App.
type hostApp struct{ a *App }

func newHostApp(a *App) *hostApp { return &hostApp{a: a} }

var _ tabcore.Host = (*hostApp)(nil)

func (h *hostApp) TabByEventSinkID(sinkID string) *tabcore.WorkspaceTab {
	if h.a == nil {
		return nil
	}
	h.a.mu.RLock()
	defer h.a.mu.RUnlock()
	return h.a.tabByEventSinkIDLocked(sinkID)
}

func (h *hostApp) HasTabController(sinkID string) bool {
	if h.a == nil {
		return false
	}
	h.a.mu.RLock()
	defer h.a.mu.RUnlock()
	tab := h.a.tabByEventSinkIDLocked(sinkID)
	return tab != nil && tab.Ctrl != nil
}

func (h *hostApp) ReconcileWorkspaceForTab(tabID string) {
	if h.a == nil {
		return
	}
	h.a.reconcileWorkspaceForTab(tabID)
}

func (h *hostApp) ClearForegroundSubagents(tabID string) {
	if h.a == nil {
		return
	}
	h.a.clearForegroundSubagents(tabID)
}

func (h *hostApp) NoteSubagentActivity(tabID, subagentRef string) {
	if h.a == nil {
		return
	}
	h.a.noteSubagentActivity(tabID, subagentRef)
}

func (h *hostApp) ObserveAutopilotResumeTurnStarted(tabID string) {
	if h.a == nil {
		return
	}
	h.a.observeAutopilotResumeTurnStarted(tabID)
}

func (h *hostApp) ObserveAutopilotResumeTurnDone(tabID string, e event.Event) {
	if h.a == nil {
		return
	}
	h.a.observeAutopilotResumeTurnDone(tabID, e)
}

func (h *hostApp) NoteGoTurnTrace(tabID string, e event.Event) {
	if h.a == nil {
		return
	}
	noteGoTurnTrace(h.a, tabID, e)
}

func (h *hostApp) ObserveMetrics(tabID string, e event.Event) {
	if h.a == nil {
		return
	}
	// HEAD 原语义（Emit 内联块）：metrics hub observe + 持久化。
	if m := h.a.metrics.Load(); m != nil {
		m.Observe(e)
		persistMetricsEvent(h.a, m, tabID, e)
	}
}

func (h *hostApp) NoteBackgroundAskToast(tabID string, e event.Event, emit func(context.Context, string, ...any)) {
	h.a.noteBackgroundAskToast(tabID, e, func(name string, payload ...any) {
		emit(context.Background(), name, payload...)
	})
}

func (h *hostApp) ScheduleTabSnapshot(tabID string) {
	if h.a == nil {
		return
	}
	h.a.scheduleTabSnapshot(tabID)
}

func (h *hostApp) SetTabActivityStatus(tabID, status string) bool {
	if h.a == nil {
		return false
	}
	return h.a.setTabActivityStatus(tabID, status)
}

func (h *hostApp) EmitProjectTreeRuntimeChangedWithLegacy() {
	if h.a == nil {
		return
	}
	h.a.emitProjectTreeRuntimeChangedWithLegacy()
}

func (h *hostApp) NoteSubagentLifecycle(tabID string, info event.SubagentLifecycleInfo) {
	if h.a == nil {
		return
	}
	h.a.noteSubagentLifecycle(tabID, info)
}

func (h *hostApp) BotBridge() tabcore.BotBridgeView {
	if h.a == nil || h.a.botBridge == nil {
		return nil
	}
	return botBridgeView{h.a.botBridge}
}

// botBridgeView adapts the bot god-view hub to the sink-facing interface.
type botBridgeView struct{ hub *botapp.BridgeHub }

func (v botBridgeView) Observe(tabID string, e event.Event) { v.hub.Observe(tabID, e) }

// newTabSink builds a tab sink wired to the app host and the downgraded
// domain-step hooks (Emit stays on the type; domain siblings live in main).
func newTabSink(tabID string, a *App, ctx context.Context) *tabcore.TabEventSink {
	s := tabcore.NewTabEventSink(tabID, newHostApp(a), ctx)
	s.HookRecordTurnStarted = func() int64 { return tabSinkRecordTurnStarted(s) }
	s.HookRecordUsageTelemetry = func(e event.Event) { tabSinkRecordUsageTelemetry(s, e) }
	s.HookRecordTurnDone = func() { tabSinkRecordTurnDone(s) }
	s.HookFlushDisplay = func(turnID string, cancelled bool) { tabSinkFlushDisplay(s, turnID, cancelled) }
	s.HookRecordReadTelemetry = func(e event.Event) { tabSinkRecordReadTelemetry(s, e) }
	wrapSinkForFanout(a, s)
	return s
}

// wireTabHooks injects the main-side takeover watcher control into a tab.
func wireTabHooks(t *tabcore.WorkspaceTab) {
	if t == nil {
		return
	}
	t.TakeoverWatchStart = func(key string) { tabStartTakeoverRequestWatcher(t, key) }
	t.TakeoverWatchStop = func() { tabStopTakeoverRequestWatcher(t) }
}

// sinkRebind is the main-side rebind orchestration wrapper: SetBinding
// primitive + Task 557 foreground-subagent move (semantics preserved from the
// pre-migration setBinding body; the move runs outside the sink lock).
func sinkRebind(s *tabcore.TabEventSink, tabID string, host tabcore.Host, generation ...uint64) {
	prev, prevHost := s.Binding()
	s.SetBinding(tabID, host, generation...)
	if prev != tabID {
		if ha, ok := prevHost.(*hostApp); ok && ha.a != nil {
			ha.a.moveForegroundSubagents(prev, tabID)
		}
	}
}
