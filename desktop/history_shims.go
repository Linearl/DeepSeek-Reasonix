package main

// history_shims.go — tl2013 分包 F1 批波2 随件 + tl2071 行转换器族随件：history 域
// 服务根消费面垫片。
//
// 分层归属=绑定壳过渡垫片（G 批壳收拢时随消费点回收）。包名与 reasonix/internal/history
// 冲突，别名 dhist；可变 seam（OverlayTailBudget）禁 var 值拷贝别名，测试直指。
// tl2071：行转换器族（convert 核/messageRow/steer/hostGuidance/localOnly/
// interruptedTurn/replay+display 内容/todo+tool 助手）已整批迁 dhist，本文件收拢
// 其根消费面同名垫片；类型面 HistoryMessage/HistoryToolCall 真源在 tabcore，
// plannerDisplayTurn 真源在 session——垫片签名零类型漂移。

import (
	dhist "reasonix/desktop/internal/desktop/history"

	"reasonix/internal/provider"
)

func persistedUserTimesForWindow(sessionPath string) map[string]int64 {
	return dhist.PersistedUserTimesForWindow(sessionPath)
}

// historyTimeOverlayFullLookupEnabled 根读点垫片（原 var 名裸读改调此函数，编译器指路）。
func historyTimeOverlayFullLookupEnabled() bool { return dhist.OverlayFullLookup }

func historyColdArtifactBytes(sessionPath string) int64 { return dhist.ColdArtifactBytes(sessionPath) }

func historyColdDecodeOversize(sessionPath string) bool { return dhist.ColdDecodeOversize(sessionPath) }

func resetHistoryTimeOverlayCache() { dhist.ResetTimeOverlayCache() }

func historyTimeOverlayStats() (hits, misses, extends int) { return dhist.TimeOverlayStats() }

func historyPersistedUserRole(role provider.Role, pinnedRevision bool) provider.Role {
	return dhist.PersistedUserRole(role, pinnedRevision)
}

// ── tl2071 行转换器族垫片（真源 dhist；族外调用点零改动）────────────────────

// historyMessageConvertState 类型别名（windowed slice 路径 primeHistoryPlannerState
// 签名引用；同一性保留，根侧方法调用面 ConvertHistoryMessage/ConsumeHistoryPlannerState）。
type historyMessageConvertState = dhist.HistoryMessageConvertState

func newHistoryMessageConvertState(plannerTurns []plannerDisplayTurn) *historyMessageConvertState {
	return dhist.NewHistoryMessageConvertState(plannerTurns)
}

func historyMessagesWithPlannerDisplays(msgs []provider.Message, resolveUserContent func(string) string, plannerTurns []plannerDisplayTurn, checkpointTurns map[int]int) []HistoryMessage {
	return dhist.MessagesWithPlannerDisplays(msgs, resolveUserContent, plannerTurns, checkpointTurns)
}

func historyMessagesWithPlannerDisplaysAndLookups(msgs []provider.Message, resolveUserContent func(string) string, plannerTurns []plannerDisplayTurn, checkpointTurns map[int]int, replayedTodoArgs map[string]string, toolResults map[string]provider.Message) []HistoryMessage {
	return dhist.MessagesWithPlannerDisplaysAndLookups(msgs, resolveUserContent, plannerTurns, checkpointTurns, replayedTodoArgs, toolResults)
}

func hostGuidanceRows(m provider.Message) ([]HistoryMessage, bool) {
	return dhist.HostGuidanceRows(m)
}

func historySteerRows(m provider.Message, unapplied bool) ([]HistoryMessage, bool) {
	return dhist.SteerRows(m, unapplied)
}

func historyLocalOnlyRows(m provider.Message) ([]HistoryMessage, bool) {
	return dhist.LocalOnlyRows(m)
}

func interruptedTurnHistoryNotice(recovery *provider.InterruptedTurnRecovery) HistoryMessage {
	return dhist.InterruptedTurnNotice(recovery, 0)
}

func historyReplayUserContent(content string) string {
	return dhist.ReplayUserContent(content)
}

func historyTodoArgsWithCompleteSteps(msgs []provider.Message) map[string]string {
	return dhist.TodoArgsWithCompleteSteps(msgs)
}

func historyToolResultsByID(msgs []provider.Message) map[string]provider.Message {
	return dhist.ToolResultsByID(msgs)
}

func historyToolCall(tc provider.ToolCall, args string, result provider.Message) HistoryToolCall {
	return dhist.ToolCall(tc, args, result)
}

func historyToolResultContent(content string, canArchive bool) (display string, archived bool, errPreview string) {
	return dhist.ToolResultContent(content, canArchive)
}
