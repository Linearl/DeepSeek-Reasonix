package main

// tabcore_host_interface.go — tl2010c 设计定稿（拍板② Host 15 方法接口）。
// WorkspaceTab/tabEventSink 迁 internal/desktop/tabcore 时，本文件随迁为
// internal/desktop/tabcore/host.go（包名改 tabcore，注释保留）。接口方法集
// = sink 方法体 app.* 引用实测（tl2010 报告 §6-1 + 本波 grep 复核）：
// reconcileWorkspaceForTab/clearForegroundSubagents/noteSubagentActivity/
// observeAutopilotResumeTurnStarted|TurnDone/rearmDecisionPatternsForTab/
// noteGoTurnTrace/metrics.Load/noteBackgroundAskToast/setTabActivityStatus/
// emitProjectTreeRuntimeChangedWithLegacy/scheduleTabSnapshot/botBridge/
// tabByEventSinkIDLocked(+mu)/noteSubagentLifecycle。
// 锁域纪律：全部回调在 main 侧实现（hostApp 持 *App），锁获取点留 main。

import (
	"context"

	"reasonix/internal/control"
	"reasonix/internal/event"
)

// tabcoreHost is the composition-root callback surface injected into
// tabEventSink once the sink moves into internal/desktop/tabcore.
type tabcoreHost interface {
	TabByEventSinkID(sinkID string) *WorkspaceTab
	ReconcileWorkspaceForTab(tabID string)
	ClearForegroundSubagents(tabID string)
	NoteSubagentActivity(tabID, subagentRef string)
	ObserveAutopilotResumeTurnStarted(tabID string)
	ObserveAutopilotResumeTurnDone(tabID string, e event.Event)
	RearmDecisionPatternsForTab(tabID string, e event.Event)
	NoteGoTurnTrace(tabID string, e event.Event)
	ObserveMetrics(tabID string, e event.Event)
	NoteBackgroundAskToast(tabID string, e event.Event, emit func(context.Context, string, ...any))
	ScheduleTabSnapshot(tabID string)
	SetTabActivityStatus(tabID, status string) bool
	EmitProjectTreeRuntimeChangedWithLegacy()
	NoteSubagentLifecycle(tabID string, info event.SubagentLifecycleInfo)
	BotBridge() tabcoreBotBridgeView
}

// tabcoreBotBridgeView is the sink-facing slice of botBridgeHub.
type tabcoreBotBridgeView interface {
	Observe(tabID string, e event.Event)
}

// 迁移时同款钉搬进 tabcore：var _ tabcoreHost = (*hostApp)(nil)。
// hostApp 是 main 侧实现（持 *App，锁获取点留 main），迁移时与 sink 同步落地。
var _ = control.SessionAPI(nil)
