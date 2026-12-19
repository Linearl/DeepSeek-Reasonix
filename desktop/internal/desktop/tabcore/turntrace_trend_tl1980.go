package tabcore

// turntrace_trend_tl1980.go — tl1980 观测基建二期模块 1（metrics 趋势）的
// 累计面：hub 的 per-session 回合记录有界出窗（MaxTraceTurnsPerSession），
// 进程级累计单独持有（TurnTraceTrend），按最小间隔节流写
// logs/metrics/trend.jsonl（applog.TrendLog）。
//
// 计数语义（与 telemetry turnTrace 块的窗口记录正交，只增不改）：
//   - Go 侧（NoteGoSummary）：每回合恰一次——TurnTraceRecord.GoCounted 钉
//     「本回合的 Go 摘要已入累计」，重复 TurnDone（tl1979r2 实证过的双落
//     形态）不重复计；
//   - 前端侧（NoteFrontendMetrics）：随回传行累加（与记录并入同语义）；
//   - iostate/hydrate：行时刻直接读进程级快照（iostate.CurrentSnapshot /
//     TrendHydrateCounters 函数缝——避免 tabcore→desktop boot 依赖）。
//
// 频率纪律：节流默认 60s（trendMinIntervalMs，测试可收窄），闲置进程不
// 产行；崩溃最多丢最近一个节流窗的累计增量（趋势口径可接受，schema 文档
// 写明）。锁面：全部字段由 h.Mu 守护（NoteGoSummary/NoteFrontendMetrics
// 既有锁内调用）。

import (
	"time"

	"reasonix/desktop/internal/desktop/applog"
	"reasonix/internal/iostate"
	"reasonix/internal/turntrace"
)

// TurnTraceTrend 是进程级累计观测计数（趋势行数据源）。
type TurnTraceTrend struct {
	Turns       int64
	Wire        int64
	Bridge      int64
	Sub         int64
	Commit      int64
	Flush       int64
	FenceDrops  int64
	ReplaySkips int64
	GapLt50     int64
	GapLt200    int64
	GapLt1000   int64
	GapGe1000   int64
}

// TrendVersion 是趋势行携带的版本串（main 注入；空缺省）。
var TrendVersion string

// TrendHydrateCounters 是 hydrate 耗时计数的函数缝（main 注入
// desktop boot.HydrateTrendCounters；零值缺省 0,0,0——desktop boot 包不进
// 本模块依赖图）。
var TrendHydrateCounters = func() (count, maxMs, lastMs int64) { return 0, 0, 0 }

// trendMinIntervalMs 是两行趋势行的最小写间隔（测试可收窄）。
var trendMinIntervalMs int64 = 60_000

// trendBootMs 在装趋势出口时钉进程启动时刻（跨 boot 分段键）。
var trendBootMs int64

// SetTrendLog 给 hub 装趋势落盘出口（main 启动期调用一次；nil 卸载）。
func (h *TurnTraceHub) SetTrendLog(tl *applog.TrendLog) {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	h.trendLog = tl
	trendBootMs = time.Now().UnixMilli()
	h.trendLastEmit = 0
}

// noteTrendGoLocked 并入一次 Go 侧摘要到累计面（每回合恰一次，调用方负责
// goCounted 守卫）。调用方已持 h.Mu。
func (h *TurnTraceHub) noteTrendGoLocked(sum turntrace.Summary) {
	h.trendAcc.Turns++
	h.trendAcc.Wire += sum.WireDeltas
	h.trendAcc.Bridge += sum.BridgeDeltas
	if len(sum.GapBuckets) == 4 {
		h.trendAcc.GapLt50 += sum.GapBuckets[0]
		h.trendAcc.GapLt200 += sum.GapBuckets[1]
		h.trendAcc.GapLt1000 += sum.GapBuckets[2]
		h.trendAcc.GapGe1000 += sum.GapBuckets[3]
	}
}

// noteTrendFrontendLocked 并入前端回传行计数。调用方已持 h.Mu。
func (h *TurnTraceHub) noteTrendFrontendLocked(rec TurnTraceRecord) {
	h.trendAcc.Sub += rec.SubDeltas
	h.trendAcc.Commit += rec.CommitDeltas
	h.trendAcc.Flush += rec.FlushCount
	h.trendAcc.FenceDrops += rec.FenceDrops
	h.trendAcc.ReplaySkips += rec.ReplaySkips
}

// maybeEmitTrendRowLocked 节流落一行趋势快照。调用方已持 h.Mu。
func (h *TurnTraceHub) maybeEmitTrendRowLocked() {
	if h.trendLog == nil {
		return
	}
	nowMs := time.Now().UnixMilli()
	if h.trendLastEmit != 0 && nowMs-h.trendLastEmit < trendMinIntervalMs {
		return
	}
	h.trendLastEmit = nowMs
	count, maxMs, lastMs := TrendHydrateCounters()
	ioSnap := iostate.CurrentSnapshot()
	h.trendLog.AppendRow(applog.TrendRow{
		TS:   nowMs,
		Boot: trendBootMs,
		Ver:  TrendVersion,

		Turns:       h.trendAcc.Turns,
		Wire:        h.trendAcc.Wire,
		Bridge:      h.trendAcc.Bridge,
		Sub:         h.trendAcc.Sub,
		Commit:      h.trendAcc.Commit,
		Flush:       h.trendAcc.Flush,
		FenceDrops:  h.trendAcc.FenceDrops,
		ReplaySkips: h.trendAcc.ReplaySkips,

		GapLt50:   h.trendAcc.GapLt50,
		GapLt200:  h.trendAcc.GapLt200,
		GapLt1000: h.trendAcc.GapLt1000,
		GapGe1000: h.trendAcc.GapGe1000,

		LockWaits:     ioSnap.LockWaits,
		LockWaitMaxMs: ioSnap.LockWaitMaxMs,

		HydrateCount:  count,
		HydrateMaxMs:  maxMs,
		HydrateLastMs: lastMs,
	})
}
