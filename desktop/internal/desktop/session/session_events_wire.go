package session

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
)

// session_events_wire.go — 会话事件清单/压缩的判定与 wire 面（tl2011 波5 R5a
// 迁移自根 session_events_app.go；分层归属=域服务）。6 纯函数+3 wire 类型+
// String 方法出包；App 扫描编排方法（TabSessionEventsSize/SessionEventsInventory/
// allSessionMetasAcrossDirs/sessionEventsName/CompactSessionEvents/
// CompactAllSessionEvents——a.mu 注册表扫描）留 main。main 消费面经根垫片
// 零改动续用（events_idle_sweep 与两个测试件）。

// EventsRotationJudgmentFrom computes the display judgment from an already
// loaded config: auto mode uses the configured thresholds, off/manual fall
// back to the built-in factor so the card's "over limit" keeps a stable
// meaning when the gate is not auto. Loading once keeps the mode and the
// thresholds from disagreeing between two reads (review finding, 2026-09-28).
func EventsRotationJudgmentFrom(cfg *config.Config) (factor float64, capMB int64) {
	if config.EventsAutoRotationMode(cfg) == config.EventsAutoRotationAuto {
		return config.EventsRotationFactor(cfg), config.EventsRotationCapMB(cfg)
	}
	return config.EventsRotationFactorDefault, 0
}

// EventsRotationJudgment reads the display judgment with its own config load
// (used by tests and single callers).
func EventsRotationJudgment() (factor float64, capMB int64) {
	cfg, err := config.Load()
	if err != nil {
		return config.EventsRotationFactorDefault, 0
	}
	return EventsRotationJudgmentFrom(cfg)
}

// SessionEventsEntryJudgment fills the derived observability fields of one
// inventory row (任务 373 R4 备料): the best-case fold reclaim and the
// repair-futile mark. Pure arithmetic on already-statted sizes plus the view's
// judgment thresholds, factored out so tests can pin the semantics without a
// live session catalog.
func SessionEventsEntryJudgment(entry *SessionEventsEntry, mode string, capMB int64) {
	if entry.EventsBytes > entry.LiveBytes {
		entry.ReclaimBytes = entry.EventsBytes - entry.LiveBytes
	}
	entry.LiveOverCap = mode == config.EventsAutoRotationAuto && capMB > 0 &&
		entry.LiveBytes > capMB<<20
}

// SessionEventsDisplayTitle is tl 1076's name chain: the topic title (the
// same name the sidebar project tree shows for this conversation) first, then
// a user-chosen session title, then the first-message preview, then a
// human-readable stamp carved from the session file name (20260927-030006.576
// 166300-... -> "0927 03:00"). A bare jsonl path is what the user rejected -
// the last resort is a short recognizable label, never the full path.
//
// 任务书（tl 1076）验收锚点是"topic > Title > Preview"三级顺序：pre-1076 的
// task-345 顺序（title > preview > topic）导致未被单独命名的会话显示成首条
// 用户消息的截断（"已经安装驱动了，稍后我…"），用户无法据此识别会话。
func SessionEventsDisplayTitle(topic, title, preview, path string) string {
	for _, candidate := range []string{topic, title, preview} {
		if s := strings.TrimSpace(candidate); s != "" {
			if runecount := len([]rune(s)); runecount > 40 {
				return string([]rune(s)[:40]) + "…"
			}
			return s
		}
	}
	base := strings.TrimSuffix(filepath.Base(strings.TrimSpace(path)), ".jsonl")
	// tl1330: the stamp carve moved to sessionStampLabelFromBase so every
	// fallback label in the app shares one implementation. Behavior unchanged.
	if stamp := SessionStampLabelFromBase(base); stamp != "" {
		return stamp
	}
	if base != "" && base != "." {
		return base
	}
	return strings.TrimSpace(path)
}

// IsSessionNotIdle reports whether a compact failure is the lease-busy skip.
// The typed check replaces an error-string match so rewording the agent's
// message cannot silently turn "skipped" rows into "failed" (review finding).
func IsSessionNotIdle(err error) bool {
	var leaseErr *agent.SessionLeaseError
	return errors.As(err, &leaseErr)
}

// RunEventsRepairRounds is the multi-round core behind the all-session repair,
// with the scan and the compact action injected so tests can drive round
// progression without a live session catalog.
func RunEventsRepairRounds(maxRounds int, inventory func() SessionEventsInventoryView, compact func(path string) (int64, int64, error)) []SessionEventsCompactResult {
	if maxRounds <= 0 || maxRounds > 3 {
		maxRounds = 3
	}
	results := []SessionEventsCompactResult{}
	for round := 1; round <= maxRounds; round++ {
		inv := inventory()
		if inv.OverCount == 0 {
			break
		}
		freedThisRound := int64(0)
		for _, entry := range inv.Entries {
			if !entry.OverLimit {
				continue
			}
			res := SessionEventsCompactResult{Path: entry.Path, Name: entry.Name, Round: round}
			start := time.Now()
			before, after, err := compact(entry.Path)
			res.ElapsedMs = time.Since(start).Milliseconds()
			res.Before, res.After = before, after
			res.Freed = before - after
			if err != nil {
				res.Error = err.Error()
				res.Skipped = IsSessionNotIdle(err)
			} else {
				freedThisRound += res.Freed
			}
			results = append(results, res)
		}
		if freedThisRound <= 0 {
			break // nothing moved (all busy/failed): do not spin the next round
		}
	}
	return results
}

// SessionEventsEntry is one session's event-log footprint for the task-333
// storage panel. Both byte counts are plain file stats — the same basis the
// perf monitor's eventsMb uses — and the over-limit mark comes from
// agent.EventsLogAboveThreshold, so the statistic card shares the gate's
// judgment source.
type SessionEventsEntry struct {
	Path        string  `json:"path"`
	Name        string  `json:"name"`
	EventsBytes int64   `json:"eventsBytes"`
	LiveBytes   int64   `json:"liveBytes"` // main transcript jsonl (live content proxy)
	Ratio       float64 `json:"ratio"`     // eventsBytes / LiveBytes, 0 when live is 0
	OverLimit   bool    `json:"overLimit"`
	Open        bool    `json:"open"`
	// Task 345: Busy marks a session the repair must not touch right now -
	// its tab is open (the desktop holds the lease) or any lease record is
	// live (another writer, serve, or a stale in-process holder). The panel
	// disables the per-row repair and shows the state so "which of these is
	// safe to fix" is answered before the click, not after the skip.
	Busy bool `json:"busy"`
	// 任务 373 R4 备料：处置可观测两字段。ReclaimBytes 是 fold 的回收上限
	// （events − live，向下取 0）——「修这条能拿回多少」在点击之前可读，处置
	// 排序不必再靠 events 总大小猜。LiveOverCap 标记 live 内容本身超 auto
	// cap 的会话：fold 后的 log（≈live）仍超 cap，修复不可能把它修到 cap 之
	// 下——面板可据此把「修复无效」类与「修复有收益」类分开（2026-10-10 实测
	// 两类并存：头部 116MB/3.1x 未超 4x 因子，而 95-111MB 档多为此类，正是
	// fold-no-shrink WARN 刷屏的来源）。
	ReclaimBytes int64 `json:"reclaimBytes"`
	LiveOverCap  bool  `json:"liveOverCap"`
}

// SessionEventsInventoryView is the statistic card's data: every session in
// the active directory (sorted over-limit first by size) plus the totals and
// the thresholds the marks were judged against.
type SessionEventsInventoryView struct {
	Entries   []SessionEventsEntry `json:"entries"`
	OverCount int                  `json:"overCount"` // sessions over the effective threshold
	Mode      string               `json:"mode"`
	Factor    float64              `json:"factor"` // judgment factor (auto: configured; off/manual: built-in default)
	CapMB     int64                `json:"capMB"`  // judgment cap in MiB (auto only; 0 = none)
	// IdleSweepOff (task 1073): explicit notice when cap=0 in auto mode — the
	// idle sweep is disabled entirely (eventsIdleSweepFromConfig enabled =
	// capMB>0) and only the factor judgment remains. This used to be silent:
	// the user saw "上限 0" with no hint that the automatic maintenance rewrite
	// was off, while config.toml said 50. The panel now says so instead of
	// leaving the operator guessing.
	IdleSweepOff bool `json:"idleSweepOff"`
}

// SessionEventsCompactResult reports one compact attempt: the byte delta the
// user sees, plus skipped/error state for the batch list.
type SessionEventsCompactResult struct {
	Path      string `json:"path"`
	Name      string `json:"name"`
	Round     int    `json:"round"`
	Before    int64  `json:"before"`
	After     int64  `json:"after"`
	Freed     int64  `json:"freed"`
	ElapsedMs int64  `json:"elapsedMs"`
	Skipped   bool   `json:"skipped"` // session busy (lease held elsewhere)
	Error     string `json:"error,omitempty"`
}

// String renders a compact result for logs/tests.
func (r SessionEventsCompactResult) String() string {
	if r.Error != "" {
		return fmt.Sprintf("%s (round %d): %s", r.Name, r.Round, r.Error)
	}
	return fmt.Sprintf("%s (round %d): %d -> %d", r.Name, r.Round, r.Before, r.After)
}
