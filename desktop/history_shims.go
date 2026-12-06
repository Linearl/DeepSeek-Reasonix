package main

// history_shims.go — tl2013 分包 F1 批波2 随件：history 域服务根消费面垫片。
//
// 分层归属=绑定壳过渡垫片（G 批壳收拢时随消费点回收）。包名与 reasonix/internal/history
// 冲突，别名 dhist；可变 seam（OverlayTailBudget）禁 var 值拷贝别名，测试直指。
// 行转换器族（SteerRows/HostGuidanceRows/LocalOnlyRows 等）随 historyMessageRow
// 主渲染器留根（history_slice 渲染管道手术簇，波2 不含），垫片仅覆盖已迁四件。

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

func historyServerSearch(in []provider.ServerSearchCall) []provider.ServerSearchCall {
	return dhist.ServerSearch(in)
}

func historyPersistedUserRole(role provider.Role, pinnedRevision bool) provider.Role {
	return dhist.PersistedUserRole(role, pinnedRevision)
}
