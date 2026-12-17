package main

import (
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// tl2310: 会话切换分层关联计时（阶段①新基线，来源
// docs/reasonix/report/会话内存优化-改进建议-ChatGPT-20261217.md §1.2/§8.3）。
// 目标：把「切回一个会话到可交互」拆成五段独立耗时——有效性检查 / 展示消息
// 装配 / 保存链 / 运行时构建 / 视口恢复——并用同一 trace（tab#seq）串联前后端，
// 先分清慢在哪里，再决定优化。本文件只做聚合与输出：
//
//   - 纯内存 + 日志态：无持久化索引、无 sidecar 触碰、无 JSONL 格式改动
//     （DP-0032 硬边界）；
//   - 前端段由前端采集，经 ReportSwitchTrace 一次性回传（fire-and-forget，
//     ReportTabSwitchTiming 同款先例——诊断通道绝不反噬调用方）；
//   - 后端段（保存链 / 运行时构建）由 SetActiveTab 与 controller build 接线
//     记入 per-tab 最近一条 backend 记录，前端回传到达时按 tab 合并；
//   - 一次切换一行 greppable 汇总 `desktop: session switch trace`，各行以
//     tab= 与 seq= 串联；各进程各报各的单调钟，不跨进程减时间戳（§8.1）。
//
// 开销红线 <1ms/次：热路径只有 map 读写与 time.Now，日志行仅在采样开启时
// 输出一次。采样开关 SetSwitchTraceSampling 关闭后仅保留既有日志口径
// （回退=关采样，保留已有日志）。

// switchTraceState 三态样本口径（验收 2）：驻留命中 / 驻留过期重载 / 冷加载。
const (
	switchTraceStateHit   = "resident-hit"
	switchTraceStateStale = "resident-stale"
	switchTraceStateCold  = "cold"
)

// switchTraceBackendTTL 限制前端回传能合并的 backend 记录年龄：超过即视为
// 无关联（旧记录静默作废，不跨切换串数据）。
const switchTraceBackendTTL = 120 * time.Second

// switchTraceSample 是前端回传的前端段 + 实测数载荷。字段全量可缺省：
// JSON 反序列化零值即「本段未采集」，聚合行只输出已采集段。
type switchTraceSample struct {
	Seq            int64  `json:"seq"`
	State          string `json:"state"`
	ValidMs        int64  `json:"validMs"`        // 段1 有效性检查（stale/代次/校验）
	AssembleMs     int64  `json:"assembleMs"`     // 段2 展示消息装配（读+apply）
	ViewportMs     int64  `json:"viewportMs"`     // 段5 视口恢复（锚点定位）
	SendReadyLagMs int64  `json:"sendReadyLagMs"` // 实测数①：正确视口→允许发送时差
	SendReadyKnown bool   `json:"sendReadyKnown,omitempty"`
	AppendOnly     string `json:"appendOnly,omitempty"` // 实测数③：true/false（仅过期重载）
	StaleOldBytes  int64  `json:"staleOldBytes,omitempty"`
	StaleNewBytes  int64  `json:"staleNewBytes,omitempty"`
	StaleOldItems  int64  `json:"staleOldItems,omitempty"`
	StaleNewItems  int64  `json:"staleNewItems,omitempty"`
	Top1Bytes      int64  `json:"top1Bytes,omitempty"` // 实测数②：最近视口独占字节
	Top2Bytes      int64  `json:"top2Bytes,omitempty"` // 实测数②：次新视口独占字节
	IdleBytes      int64  `json:"idleBytes,omitempty"` // 实测数②：空闲会话独占字节
	RevisitMs      int64  `json:"revisitMs,omitempty"` // 实测数②：距上次访问间隔
	RevisitKnown   bool   `json:"revisitKnown,omitempty"`
}

// switchTraceBackend 是 SetActiveTab 后端段的 per-tab 记录。保存链两段
// （snapshot / tabs 写盘）在切换完成时已就绪；运行时构建段由 controller
// build 完成（或发现已就绪）时补写。
type switchTraceBackend struct {
	tabID       string
	startedAt   time.Time
	snapshotMs  int64
	saveWriteMs int64
	runtimeMs   int64
	runtimeSet  bool // 区分「构建段为 0（已就绪）」与「尚未回填」
	merged      bool // 已被一次前端回传合并过：不再合并 backend 段（记录留给 runtime 晚到回填）
}

// switchTraceRegistry 是聚合器本体。tab 键控、只留最近一条 backend 记录：
// 切换是低频用户动作，同 tab 的上一次切换若未被回传合并即作废，不做无界
// 积累。
type switchTraceRegistry struct {
	mu        sync.Mutex
	latest    map[string]*switchTraceBackend
	sampling  atomic.Bool
	nowFn     func() time.Time // 测试注入
	emitFn    func(msg string, attrs ...any)
	mergedSeq map[string]int64 // tab → 最近一次合并输出的前端 seq
}

// switchTraces 全局唯一聚合器。包级单例与 historyLoadPhases 同款（进程内
// 诊断态；App 可有测试多实例，聚合器只服务日志，不参与行为决策）。
var switchTraces = newSwitchTraceRegistry()

func newSwitchTraceRegistry() *switchTraceRegistry {
	r := &switchTraceRegistry{
		latest:    make(map[string]*switchTraceBackend),
		mergedSeq: make(map[string]int64),
		nowFn:     time.Now,
		emitFn:    func(msg string, attrs ...any) { slog.Info(msg, attrs...) },
	}
	r.sampling.Store(true)
	return r
}

// enabled 报告采样是否开启。关闭时所有接线点直接跳过（开销≈一次原子读）。
func (r *switchTraceRegistry) enabled() bool { return r.sampling.Load() }

// SetSwitchTraceSampling 是采样开关绑定（验收 4：详细采样可一键关闭，回退
// =关采样，保留已有日志——既有 ReportTabSwitchTiming / switch-tab summary
// 等口径不受本开关影响）。
func (a *App) SetSwitchTraceSampling(enabled bool) {
	switchTraces.sampling.Store(enabled)
	slog.Info("desktop: switch trace sampling", "enabled", enabled)
}

// SwitchTraceSamplingEnabled 供测试与诊断面读当前开关态。
func (a *App) SwitchTraceSamplingEnabled() bool { return switchTraces.sampling.Load() }

// beginBackend 在 SetActiveTab（local 分支）入口开一条 backend 记录。
// 返回记录指针供后续段写入；采样关闭时返回 nil（nil 安全：各 note 方法
// 空操作，调用方无需分支）。
func (r *switchTraceRegistry) beginBackend(tabID string) *switchTraceBackend {
	if !r.enabled() || tabID == "" {
		return nil
	}
	rec := &switchTraceBackend{tabID: tabID, startedAt: r.nowFn()}
	r.mu.Lock()
	r.latest[tabID] = rec
	r.mu.Unlock()
	return rec
}

// noteSave 把保存链两段写入 backend 记录（SetActiveTab 既有 snapshotMs /
// saveMs 变量直入，不新增计时点）。
func (r *switchTraceRegistry) noteSave(rec *switchTraceBackend, snapshotMs, saveWriteMs int64) {
	if rec == nil {
		return
	}
	rec.snapshotMs = snapshotMs
	rec.saveWriteMs = saveWriteMs
}

// noteRuntimeReady 把运行时构建段写入 backend 记录。goRuntimeMs=0 且
// set=false 表示「该 tab controller 已就绪，本次切换零构建」——两者在
// 聚合行都以 runtime_ms 呈现，但只有 build 真跑过的切换才有意义。
func (r *switchTraceRegistry) noteRuntimeReady(rec *switchTraceBackend, buildMs int64) {
	if rec == nil {
		return
	}
	rec.runtimeMs = buildMs
	rec.runtimeSet = true
}

// noteRuntimeBuildDone 是 controller build 终态回填口：build 先于前端回传
// 完成时，耗时在记录里等合并（不补行）；晚于回传时输出 runtime 补发行
// （同一 tab#seq）。outcome 非 ok（superseded/error）回填 -2——该切换的
// 构建段没有可信读数，宁可显式标记也不冒充 0。没有待合并记录（启动链
// build、TTL 前已消费）时静默。
func (r *switchTraceRegistry) noteRuntimeBuildDone(tabID string, buildMs int64, outcome string) {
	if !r.enabled() || tabID == "" {
		return
	}
	r.mu.Lock()
	rec := r.latest[tabID]
	if rec == nil || rec.runtimeSet {
		r.mu.Unlock()
		return
	}
	if outcome == "ok" {
		rec.runtimeMs = buildMs
	} else {
		rec.runtimeMs = -2
	}
	rec.runtimeSet = true
	r.mu.Unlock()
	// 前端已回传过（mergedSeq 有 seq）才补行；build 先完成时聚合行稍后
	// 直接合并该值。emitRuntimeLate 内部查无 seq 即静默。
	r.emitRuntimeLate(tabID, rec.runtimeMs)
}

// mergeFrontend 合并前端回传与 backend 记录并输出一行聚合汇总。返回是否
// 输出（采样关闭或载荷全空时不输出）。backend 记录按 tab 取最近一条，
// 超过 TTL 或不存在时只用前端段（仍输出：前端段自含五段中的三段）。
//
// 关联口径：seq 以前端为准（前端 noteBeginSwitch 的 per-tab 单调序号），
// backend 段只是同 tab 最近一次 SetActiveTab 的耗时——两侧行都带 tab= 与
// seq=，grep 可串联。
func (r *switchTraceRegistry) mergeFrontend(tabID string, s switchTraceSample) bool {
	if !r.enabled() || tabID == "" || s.Seq <= 0 {
		return false
	}
	now := r.nowFn()
	r.mu.Lock()
	rec := r.latest[tabID]
	if rec != nil && (rec.merged || now.Sub(rec.startedAt) > switchTraceBackendTTL) {
		// 已合并过（同记录二次回传）或超 TTL：backend 段不再合并，防止
		// 跨切换串数据；记录本身保留在位——runtime 晚到回填仍要写它。
		rec = nil
	}
	var snapshotMs, saveMs, runtimeMs int64
	runtimePending := false
	if rec != nil {
		snapshotMs, saveMs = rec.snapshotMs, rec.saveWriteMs
		runtimeMs = rec.runtimeMs
		runtimePending = !rec.runtimeSet
		rec.merged = true
	}
	// 记住输出过的 seq：runtime build 晚到时补发行能对上同一 trace。
	r.mergedSeq[tabID] = s.Seq
	r.mu.Unlock()

	attrs := []any{
		"tab", tabID,
		"seq", s.Seq,
	}
	if s.State != "" {
		attrs = append(attrs, "state", s.State)
	}
	attrs = append(attrs,
		"valid_ms", s.ValidMs,
		"assemble_ms", s.AssembleMs,
		"viewport_ms", s.ViewportMs,
	)
	if runtimePending {
		attrs = append(attrs, "runtime_ms", -1)
	} else {
		attrs = append(attrs, "runtime_ms", runtimeMs)
	}
	attrs = append(attrs,
		"save_ms", snapshotMs+saveMs,
		"save_snapshot_ms", snapshotMs,
		"save_write_ms", saveMs,
	)
	if s.SendReadyKnown {
		attrs = append(attrs, "send_ready_lag_ms", s.SendReadyLagMs)
	}
	// 实测数②：字节快照与回访间隔（采集侧保证 0=未采集时不带键）。
	if s.Top1Bytes > 0 {
		attrs = append(attrs, "top1_bytes", s.Top1Bytes)
	}
	if s.Top2Bytes > 0 {
		attrs = append(attrs, "top2_bytes", s.Top2Bytes)
	}
	if s.IdleBytes > 0 {
		attrs = append(attrs, "idle_bytes", s.IdleBytes)
	}
	if s.RevisitKnown {
		attrs = append(attrs, "revisit_ms", s.RevisitMs)
	}
	// 实测数③：过期重载的 append-only 判定。
	if s.AppendOnly != "" {
		attrs = append(attrs,
			"append_only", s.AppendOnly,
			"stale_old_bytes", s.StaleOldBytes,
			"stale_new_bytes", s.StaleNewBytes,
			"stale_old_items", s.StaleOldItems,
			"stale_new_items", s.StaleNewItems,
		)
	}
	r.emitFn("desktop: session switch trace", attrs...)
	return true
}

// emitRuntimeLate 运行时构建晚于前端回传完成时的补发行：同一 tab#seq，
// runtime_ms 单独成行（聚合行该值为 -1），grep 两者可拼出完整五段。
func (r *switchTraceRegistry) emitRuntimeLate(tabID string, buildMs int64) {
	if !r.enabled() || tabID == "" {
		return
	}
	r.mu.Lock()
	seq := r.mergedSeq[tabID]
	r.mu.Unlock()
	if seq <= 0 {
		return
	}
	r.emitFn("desktop: session switch trace runtime", "tab", tabID, "seq", seq, "runtime_ms", buildMs)
}

// ParseSwitchTraceSample 从前端回传的 JSON 载荷解析样本。解析失败返回
// false——诊断载荷格式漂移绝不反噬切换链路（调用方静默丢弃）。
func ParseSwitchTraceSample(payload string) (switchTraceSample, bool) {
	var s switchTraceSample
	if strings.TrimSpace(payload) == "" {
		return s, false
	}
	if err := json.Unmarshal([]byte(payload), &s); err != nil {
		return s, false
	}
	if s.Seq <= 0 {
		return s, false
	}
	return s, true
}

// ReportSwitchTrace 是前端回传绑定：一次 hydrate 完成时把前端段 + 实测数
// 一次性带回后端，与该 tab 最近一次 SetActiveTab 的 backend 段合并成一行。
// fire-and-forget：ReportTabSwitchTiming 同款先例，诊断通道不返回错误、
// 不参与任何行为决策。
func (a *App) ReportSwitchTrace(tabID string, payload string) {
	s, ok := ParseSwitchTraceSample(payload)
	if !ok {
		return
	}
	switchTraces.mergeFrontend(strings.TrimSpace(tabID), s)
}
