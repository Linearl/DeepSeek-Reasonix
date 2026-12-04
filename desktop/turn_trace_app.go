package main

// turn_trace_app.go — tl1979 观测基建一期的 desktop 侧接线：
//
//   - bridge-enqueue span（emitRuntimeEvent 的独立打点行，载荷断言
//     wireEventTab 后交 turntrace.Observe）；
//   - turn 关闭时把 Go 侧 span 摘要（wire-arrive / bridge-enqueue 计数与
//     间隔桶）并回本 tab 的 telemetry 累计面；
//   - 前端三 stage（subscription-deliver / reducer-commit / render-flush）
//     经既有 ReportFrontendLog 通道以 feature=turn-metrics 回传一行汇总，
//     此处解析并入同一累计面（boot-timeline 先例：tab_timing.go 的
//     feature 特判分支）；
//   - 锁等待计数直接读 tl1977 既有 iostate.CurrentSnapshot()（进程级累计），
//     零新增接线。
//
// 落盘选型：telemetry.json 扩展（<session>.telemetry.json 的 turnTrace 块，
// bounded 32 回合 + omitempty 旧读端兼容）——理由见交付报告 §2。前端汇总
// 晚于 Go 侧 TurnDone 的保存到达（wire 异步），故收到后安排一次延迟保存
// 兜底（1.5s，goSafe 包裹；既有生命周期保存同样会自然带出）。
//
// 只增不改：本文件全部为新增；对既有文件的触碰仅限独立打点行与
// telemetrySnapshot 返回字面量的一个新字段（候对账清单见交付报告 §7）。

import (
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/event"
	"reasonix/internal/iostate"
	"reasonix/internal/turntrace"
)

// turnTraceRecord 是一个回合的观测计数行（无正文、无路径，仅计数与毫秒
// 边界——与 metrics 既有隐私口径一致）。
type turnTraceRecord struct {
	TurnID string `json:"turnId"`

	// Go 侧两 stage（turntrace.Summary 摘要）。
	WireDeltas    int64   `json:"wireDeltas,omitempty"`
	BridgeDeltas  int64   `json:"bridgeDeltas,omitempty"`
	WireBeginMs   int64   `json:"wireBeginMs,omitempty"`
	WireLastMs    int64   `json:"wireLastMs,omitempty"`
	GapBuckets    []int64 `json:"gapBuckets,omitempty"` // lt50/lt200/lt1000/ge1000
	BridgeBeginMs int64   `json:"bridgeBeginMs,omitempty"`
	BridgeLastMs  int64   `json:"bridgeLastMs,omitempty"`

	// 前端三 stage（feature=turn-metrics 回传）。
	SubDeltas    int64 `json:"subDeltas,omitempty"`    // subscription-deliver
	CommitDeltas int64 `json:"commitDeltas,omitempty"` // reducer-commit
	FlushCount   int64 `json:"flushCount,omitempty"`   // render-flush
	FenceDrops   int64 `json:"fenceDrops,omitempty"`   // stream-fence 丢弃
	ReplaySkips  int64 `json:"replaySkips,omitempty"`  // replay 已渲染跳过
}

// turnTraceSnapshotBlock 是 telemetry.json 的 turnTrace 块：bounded 回合计数
// + 进程级 IO 慢态累计（tl1977 iostate 的当前值快照）。
type turnTraceSnapshotBlock struct {
	Turns   []turnTraceRecord `json:"turns,omitempty"`
	Iostate iostate.Snapshot  `json:"iostate"`
}

// turnTraceSession 是一个会话的累计面：按 turnId 归并、按到达序成环
// （bounded window），快照幂等（不 drain——额外一次快照不丢记录）。
type turnTraceSession struct {
	order   []string // turnId 到达序，旧者先出窗
	byTurn  map[string]*turnTraceRecord
	iostate iostate.Snapshot
}

// turnTraceHub 是进程级 hub：sessionPath → 累计面。
type turnTraceHub struct {
	mu       sync.Mutex
	sessions map[string]*turnTraceSession
}

// maxTraceTurnsPerSession 是单会话保留的回合数窗口。
const maxTraceTurnsPerSession = 32

var appTurnTraceHub = &turnTraceHub{sessions: map[string]*turnTraceSession{}}

func (h *turnTraceHub) sessionLocked(sessionPath string) *turnTraceSession {
	s := h.sessions[sessionPath]
	if s == nil {
		s = &turnTraceSession{byTurn: map[string]*turnTraceRecord{}}
		h.sessions[sessionPath] = s
	}
	return s
}

// noteGoSummary 并入 Go 侧摘要（TurnDone 时调用）；锁等待计数随快照随带。
func (h *turnTraceHub) noteGoSummary(sessionPath string, sum turntrace.Summary) {
	if sessionPath == "" || sum.TurnID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessionLocked(sessionPath)
	rec := s.byTurn[sum.TurnID]
	if rec == nil {
		rec = &turnTraceRecord{TurnID: sum.TurnID}
		s.byTurn[sum.TurnID] = rec
		s.order = append(s.order, sum.TurnID)
		for len(s.order) > maxTraceTurnsPerSession {
			delete(s.byTurn, s.order[0])
			s.order = s.order[1:]
		}
	}
	rec.WireDeltas = sum.WireDeltas
	rec.BridgeDeltas = sum.BridgeDeltas
	rec.WireBeginMs = sum.WireBeginMs
	rec.WireLastMs = sum.WireLastMs
	rec.GapBuckets = sum.GapBuckets
	rec.BridgeBeginMs = sum.BridgeBeginMs
	rec.BridgeLastMs = sum.BridgeLastMs
	s.iostate = iostate.CurrentSnapshot()
}

// noteFrontendMetrics 并入前端三 stage 计数（feature=turn-metrics 回传行）。
func (h *turnTraceHub) noteFrontendMetrics(sessionPath string, rec turnTraceRecord) {
	if sessionPath == "" || rec.TurnID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessionLocked(sessionPath)
	cur := s.byTurn[rec.TurnID]
	if cur == nil {
		cur = &turnTraceRecord{TurnID: rec.TurnID}
		s.byTurn[rec.TurnID] = cur
		s.order = append(s.order, rec.TurnID)
		for len(s.order) > maxTraceTurnsPerSession {
			delete(s.byTurn, s.order[0])
			s.order = s.order[1:]
		}
	}
	cur.SubDeltas += rec.SubDeltas
	cur.CommitDeltas += rec.CommitDeltas
	cur.FlushCount += rec.FlushCount
	cur.FenceDrops += rec.FenceDrops
	cur.ReplaySkips += rec.ReplaySkips
}

// snapshotForSession 返回 bounded 副本 + 当前 iostate 累计。幂等：不消耗。
func (h *turnTraceHub) snapshotForSession(sessionPath string) *turnTraceSnapshotBlock {
	if sessionPath == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionPath]
	if s == nil {
		return nil
	}
	block := &turnTraceSnapshotBlock{Iostate: iostate.CurrentSnapshot()}
	if len(s.order) == 0 {
		return block
	}
	block.Turns = make([]turnTraceRecord, 0, len(s.order))
	for _, id := range s.order {
		if rec := s.byTurn[id]; rec != nil {
			block.Turns = append(block.Turns, *rec)
		}
	}
	return block
}

// observeBridgeEnqueueSpan 是 bridge-enqueue span 的打点入口：仅认 turn 通道
// 载荷（wireEventTab），其余 runtime 事件名（InboxChanged 等）零开销路过。
// 由 tabEventSink.emitRuntimeEvent 顶部的一行独立调用（只增不改）。
func observeBridgeEnqueueSpan(payload []any) {
	if len(payload) == 0 {
		return
	}
	w, ok := payload[0].(wireEventTab)
	if !ok || w.TurnID == "" {
		return
	}
	turntrace.Observe(turntrace.BridgeEnqueue, w.TurnID, w.Kind)
}

// noteGoTurnTrace 挂在 tabEventSink.Emit 的遥测 switch 之前：TurnDone 时把
// 该回合的 Go 侧 span 摘要（关闭仍开着的 span 并产出 end 行）并回 hub。
func noteGoTurnTrace(app *App, tabID string, e event.Event) {
	if app == nil || e.TurnID == "" || e.Kind != event.TurnDone {
		return
	}
	tab := app.tabByID(tabID)
	if tab == nil {
		return
	}
	sp := tab.currentSessionPath()
	if sp == "" {
		return
	}
	if sum, ok := turntrace.TakeTurnSummary(e.TurnID); ok {
		appTurnTraceHub.noteGoSummary(sp, sum)
	}
}

// noteTurnTraceFrontendMetrics 是 ReportFrontendLog 的 turn-metrics 分支：
// 解析前端回传行、并入 hub、安排一次延迟保存兜底（前端行晚于 TurnDone
// 的既有保存到达）。
func (a *App) noteTurnTraceFrontendMetrics(message, detail string) {
	rec, tabID := parseTurnMetricsDetail(detail)
	if rec == nil {
		return
	}
	tab := a.tabByID(tabID)
	if tab == nil {
		return
	}
	sp := tab.currentSessionPath()
	if sp == "" {
		return
	}
	appTurnTraceHub.noteFrontendMetrics(sp, *rec)
	procutil.GoSafe("turnTraceDelayedSave", func() {
		time.AfterFunc(1500*time.Millisecond, func() {
			// 会话可能已切换/关闭：重新解析当前路径，找不到就放弃（记录仍在
			// hub，随下一次生命周期保存带出）。
			if cur := a.tabByID(tabID); cur != nil {
				if curSp := cur.currentSessionPath(); curSp != "" {
					_ = saveTelemetry(curSp+".telemetry.json", cur.telemetrySnapshot())
				}
			}
		})
	}, a.panicSink)
}

// parseTurnMetricsDetail 解析 detail 的 k=v 空格分隔串（值不含空格——格式
// 由前端 lib/turnTrace.ts 产出、schema 文档钉死）。trace_id 缺失时返回 nil：
// 回传行损坏不能静默成空记录。
func parseTurnMetricsDetail(detail string) (*turnTraceRecord, string) {
	if strings.TrimSpace(detail) == "" {
		return nil, ""
	}
	fields := strings.Fields(detail)
	var turnID, tabID string
	rec := &turnTraceRecord{}
	num := func(key string) int64 {
		for _, f := range fields {
			if v, ok := strings.CutPrefix(f, key+"="); ok {
				n, err := strconv.ParseInt(v, 10, 64)
				if err != nil {
					return -1
				}
				return n
			}
		}
		return 0
	}
	for _, f := range fields {
		if v, ok := strings.CutPrefix(f, "trace_id="); ok {
			turnID = v
		}
		if v, ok := strings.CutPrefix(f, "tab="); ok {
			tabID = v
		}
	}
	if turnID == "" {
		return nil, ""
	}
	rec.TurnID = turnID
	// 负数 = 字段存在但值损坏：钳 0 计入（记录保真优先于丢弃证据）。
	rec.SubDeltas = max64(num("sub_deltas"), 0)
	rec.CommitDeltas = max64(num("commit_deltas"), 0)
	rec.FlushCount = max64(num("flush_count"), 0)
	rec.FenceDrops = max64(num("fence_drops"), 0)
	rec.ReplaySkips = max64(num("replay_skips"), 0)
	return rec, tabID
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
