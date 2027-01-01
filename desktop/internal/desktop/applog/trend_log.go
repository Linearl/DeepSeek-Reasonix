package applog

// trend_log.go — tl1980 观测基建二期模块 1（metrics 趋势）的落盘出口：
// 进程级累计计数按行追加进 logs/metrics/trend.jsonl（1MB×7 滚动，独立文件
// 族，不与 desktop.log 抢滚动窗口）。一行 = 一个自启动以来的累计快照
// （cumulative-since-boot），跨 boot 对比由查询脚本
// scripts/metrics-trend.mjs 聚合（按 boot 分段、按天汇总、突增检测）。
//
// 选型理由（先例对齐）：复用 rollingLogWriter（desktop 1097 已参数化），
// 不发明新滚动算法；JSONL 追加而非改写 telemetry.json（会话文件归属会话，
// 趋势是进程级）；行携带 boot/ver 让脚本无需外部元数据即可分段对比。
//
// 失败语义（对齐本包日志面）：best-effort——目录建不出/写失败静默丢行并
// 计数，绝不连累 turn 主路径；Close 幂等。

import (
	"encoding/json"
	"path/filepath"
	"sync"
	"time"

	"reasonix/internal/config"
)

const (
	// MetricsLogSubDir 与 logs/desktop/、logs/launcher/ 同构的子域目录。
	MetricsLogSubDir = "metrics"
	trendLogFileName = "trend.jsonl"
	// 1MB/份 × 7 份 ≈ 7MB 上限：一行 ~400B，重度使用（每分钟一行）≈
	// 17MB/天 —— 不对：60s 节流下一行/分钟只在 turn 关闭时触发，闲置进程
	// 不产行。7 份对数月跨度足够，超出滚动淘汰最老代（趋势查询按现有代聚合）。
	trendLogMaxSizeBytes = 1 << 20
	trendLogMaxBackups   = 7
)

// TrendRow 是趋势文件一行的形态：全部字段为进程级累计（自 boot 起），
// 脚本侧做差分/分段。字段名短（行体积敏感），schema 文档钉语义。
type TrendRow struct {
	TS   int64  `json:"ts"`            // 行落盘时刻 unix ms
	Boot int64  `json:"boot"`          // 进程启动 unix ms（跨 boot 分段键）
	Ver  string `json:"ver,omitempty"` // 出包版本（注入 main.Version；源码构建缺省）

	Turns       int64 `json:"turns"`       // 回合收口数（Go 侧首见语义，不重复计）
	Wire        int64 `json:"wire"`        // wire-arrive 增量
	Bridge      int64 `json:"bridge"`      // bridge-enqueue 增量
	Sub         int64 `json:"sub"`         // subscription-deliver 增量
	Commit      int64 `json:"commit"`      // reducer-commit 增量
	Flush       int64 `json:"flush"`       // render-flush 帧数
	FenceDrops  int64 `json:"fenceDrops"`  // stream-fence 丢弃（tl 任务书「skip 突增」告警对象）
	ReplaySkips int64 `json:"replaySkips"` // replay 已渲染跳过

	GapLt50   int64 `json:"gapLt50"`   // wire-arrive 间隔桶 <50ms
	GapLt200  int64 `json:"gapLt200"`  // <200ms
	GapLt1000 int64 `json:"gapLt1000"` // <1000ms
	GapGe1000 int64 `json:"gapGe1000"` // ≥1000ms（卡顿直读数）

	LockWaits     int64 `json:"lockWaits"`     // iostate 进程级锁等待超阈次数
	LockWaitMaxMs int64 `json:"lockWaitMaxMs"` // 峰值

	HydrateCount  int64 `json:"hydrateCount"`  // tab hydrate 次数（boot timeline 侧累计）
	HydrateMaxMs  int64 `json:"hydrateMaxMs"`  // 单次耗时峰值
	HydrateLastMs int64 `json:"hydrateLastMs"` // 最近一次耗时
}

// TrendLogPath 解析趋势文件路径：<MemoryUserDir>/logs/metrics/trend.jsonl。
// 用户态目录不可解析时返回空串（调用方退化为不装）。
func TrendLogPath() string {
	base := config.MemoryUserDir()
	if base == "" {
		return ""
	}
	return filepath.Join(base, DesktopLogDirName, MetricsLogSubDir, trendLogFileName)
}

// TrendLog 是趋势文件的追加写句柄。多 goroutine 共享安全（写互斥）；
// 零值不可用，走 NewTrendLog。
type TrendLog struct {
	mu sync.Mutex
	w  *rollingLogWriter
}

// NewTrendLog 打开（必要时建目录）趋势文件。打开失败返回 nil——调用方
// 必须容忍 nil（日志失败绝不连累主路径）。
func NewTrendLog(path string) *TrendLog {
	if path == "" {
		return nil
	}
	w := newRollingLogWriterWithMax(path, trendLogMaxSizeBytes, trendLogMaxBackups)
	if err := w.ensureLocked(); err != nil {
		return nil
	}
	return &TrendLog{w: w}
}

// AppendRow 追加一行累计快照。节流（写间隔）由调用方持有——本层只管落盘。
func (t *TrendLog) AppendRow(row TrendRow) {
	if t == nil || t.w == nil {
		return
	}
	if row.TS == 0 {
		row.TS = time.Now().UnixMilli()
	}
	b, err := json.Marshal(row)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	_, _ = t.w.Write(append(b, '\n'))
}

// Close 落盘句柄收口（幂等）。进程退出路径调用；不调也只丢缓冲在写的一行。
func (t *TrendLog) Close() error {
	if t == nil || t.w == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.w.Close()
}
