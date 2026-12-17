package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/secrets"
	"reasonix/internal/store"
	"reasonix/internal/turnevent"
)

// 任务 921：存量超限 events 会话的空闲期兜底清（884 遗留①）——auto 模式下空闲期
// 强制维护重写（CompactSessionFile），接管 fold-no-shrink WARN 的真超限会话与
// 「无 save 无旋转」的死会话。完整设计与实测见 tmp/handoff-921.md。

const (
	// 首扫延迟：给启动期让路（配置加载、tab 恢复），也给「刚重启的会话」
	// 一个被 lease 保护的窗口。
	eventsIdleSweepFirstDelay = 5 * time.Minute
	// 常规 tick。比 cold-cache 的 10 分钟稀：本循环每次可能 load+rewrite
	// 百 MB 级会话，超限存量又是低频事件。
	eventsIdleSweepTickInterval = 30 * time.Minute
	// 每 tick 处理上限：CompactSessionFile 是全量 load+rewrite，串行限量
	// 防止升级后首扫面对大批量超限存量时一次性堆叠 IO。
	eventsIdleSweepMaxPerPass = 3
	// park 重入线：清完后日志再涨 10%（或会话有新活动）才允许重清——
	// 与 fold-no-shrink WARN 的重警增长（710，1.10）同一语义，防止
	// 「清完又清」的每 tick 重写循环。
	eventsIdleSweepParkRegrow = 1.10
	// park 表防御性帽：会话数远小于此；撞帽整体重置（代价只是至多一次
	// 重复清理），不做逐条淘汰猜测（与 warnRotateSkipOnce 同一纪律）。
	eventsIdleSweepParkMax = 512
	// L1 重写「白跑」门槛（tl1285 P0-③）：freed 低于该值的重写计入独立
	// skip 桶、不计入 compacted 吞吐（20261031 实测一轮 compacted=3 含一个
	// freed=14 字节的空转），并触发 L1→L2 降级（与 freed≤0 同一处理）。
	eventsIdleSweepNoGainFloorBytes = 64 << 10
	// 本进程 tab 会话的「最近活跃」窗口（用户 20261031 01:02 拍板，先取
	// 10 分钟可后调）：tab 打开 ≠ busy——真在工作（运行中 turn/待答
	// prompt/后台任务，RuntimeState.ActiveWork）或刚活跃（窗口内）才让路；
	// 空闲超窗的 tab 会话照常纳入 sweep。
	eventsIdleSweepTabIdleWindow = 10 * time.Minute
	// tl2059 aging lane：老化判据的「未活跃」线。调研基线（包143 前置调研
	// 20261206）：>30d 存量 163 件/212.2 MiB，是装机 canonical walk 扫描面
	// 无界增长的主体。lane 判据 = 未活跃超此线 ∧ events 超 auto cap；与会话
	// 保存完全解耦（根因①：save.go:698 的轮转门只盖活跃保存会话）。
	eventsAgingIdleDays = 30 * 24 * time.Hour
	// 每 tick 归档动作上限：与主 sweep 的 3 同量级再收紧一档——压缩虽是
	// ~0.2s 级（100MiB SpeedFastest），动作面仍从窄（tl2279 转正后本限流
	// 是 lane 的核心护栏之一，原值不变）。
	eventsAgingMaxPerPass = 2
	// 子目录盲区修复的走深上限：sessions/ 直下一层是 pre-repair 分叉副本
	// 等真实形态（调研实测 165 件/133.1 MiB），两层已是防御性余量；再深不
	// 存在已知形态，不做无界递归。
	eventsAgingMaxWalkDepth = 2
)

// eventsAgingSkipReasons is the aging lane's own skip taxonomy, kept separate
// from the main sweep's so the pass summaries answer "why did the aging lane
// not touch this session" without mixing buckets across lanes. tl2279: the
// lane is promoted (always-on under auto+cap), so the old "aging scan off"
// bucket is gone with its switch.
var eventsAgingSkipReasons = []string{
	"aging: under cap", "aging: below compress floor",
	"aging: session busy", "parked: awaiting regrowth or new activity",
	"aging: main sweep acted this tick", "aging: archive budget (next tick)",
}

// eventsIdleSweepSlim carries the tl-1172 degradation ladder wiring for one
// pass. 零值 = 关（experimental_events_slim_oversize 默认关）：关闭时 pass 的
// 判定与动作和引入前逐字节一致。
type eventsIdleSweepSlim struct {
	Enabled bool
	// CapBytes 是 L3 的触发线：L2 压缩后归档字节数仍超 cap 才裁剪。
	CapBytes int64
	// Compress 是 L2（agent.CompressSessionEventLogZst）；Trim 是 L3
	// （agent.TrimSessionOversizeToolResults）。注入以便测试驱动。
	Compress func(path string) (int64, int64, error)
	Trim     func(path string) (int64, int64, int, error)
	// CompactLedger 是 tl 1172 剩余部分的 checkpoint 截断（turnevent.
	// CompactSessionLedgerWith，<id>.Turns.jsonl 的 idle checkpoint 截断）。
	// 与 events.jsonl 的 L1/L2/L3 正交：fold 判的是主事件日志的折叠收益，
	// turn ledger 的断点在投影 ack 供给（ack 只在 desktop 重建投影时发出，
	// 冷存量/弃用会话永远等不到，cutoff 停死），两者互不替代。注入以便测试
	// 驱动；nil = 关（slim.Enabled=false 时不注入，pass 行为与引入前一致）。
	CompactLedger func(path string) (int64, int64, error)
}

// eventsIdleSweepConfig is the effective knob set for one tick: the sweep
// exists only under auto rotation with a cap — off/manual are explicit user
// choices (task 333: manual keeps today's behaviour, entries stay in the
// storage panel), so the sweep never overrides them.
type eventsIdleSweepConfig struct {
	enabled bool
	factor  float64
	capMB   int64
	// slim 是 tl-1172 三级降级的开关面（experimental_events_slim_oversize），
	// 只在 auto+cap 主开关之下生效（本 sweep 的存在前提不变）。
	slim bool
	// tl2279 转正：aging lane 的两级开关面（experimental_events_aging_scan /
	// _archive）已删——lane 挂 auto+cap 主门之下随 tick 恒跑（off/manual
	// 永不越权，task 333 纪律不变），达自身判据（>30d 未活跃 ∧ 超 cap）自动
	// 归档。护栏原样保留：归档白名单保护位（tl1885）、eventsAgingMaxPerPass
	// 限流、busy/地板/park/mainActed 让位、归档动作打点。旧键由 config
	// deprecated 清单承接（config_key_warn.go，tl2041 先例）。
}

func loadEventsIdleSweepConfig() eventsIdleSweepConfig {
	cfg, err := config.Load()
	if err != nil {
		return eventsIdleSweepConfig{}
	}
	return eventsIdleSweepFromConfig(cfg)
}

// eventsIdleSweepFromConfig is the knob judgment in one pure function: the
// sweep exists only under auto rotation with a cap — off/manual are explicit
// user choices (task 333), so it never overrides them. cap 是 fold-no-shrink
// 判定和本 sweep 的共同前提：无 cap 的 auto 模式只有因子判据，保存路径已
// 在管，本循环没有额外可清的形态。nil/err 读作全关。
func eventsIdleSweepFromConfig(cfg *config.Config) eventsIdleSweepConfig {
	if cfg == nil || config.EventsAutoRotationMode(cfg) != config.EventsAutoRotationAuto {
		return eventsIdleSweepConfig{}
	}
	factor, capMB := eventsRotationJudgmentFrom(cfg)
	// tl2279：agingScan/agingArchive 两字段随转正删除（判据命中即动作，无
	// 手开开关）；旋钮面只剩主门判据与 slim。
	return eventsIdleSweepConfig{
		enabled: capMB > 0,
		factor:  factor,
		capMB:   capMB,
		slim:    cfg.ExperimentalEventsSlimOversize,
	}
}

// eventsIdleSweepPark records the last completed sweep of one session: the
// log size it landed at and the activity stamp it was made for. Re-entry
// needs either ~10% regrowth or new activity — whichever comes first.
type eventsIdleSweepPark struct {
	attemptSize int64
	activityAt  int64
}

// eventsIdleSweepCandidate is one session's sweep input: plain stats plus the
// busy mark and the sidecar multi-head mirror, before any judgment. Factored
// so tests can drive the pass without a live session catalog.
type eventsIdleSweepCandidate struct {
	Path           string
	EventsBytes    int64
	LiveBytes      int64
	LastActivityAt int64
	Busy           bool
	// tl1280: the schema-2 MultiHead / LandingBytes readings left with the
	// write-path slow lane. A flat log's transcript IS the fold product, so
	// the task-1073 proxy (LiveBytes) is the honest estimate for every
	// candidate now.
}

// eventsIdleSweepReleasableBytes is the quota-ranking 口径 (tl1285 P0-②): how
// many bytes THIS session can plausibly give back — the log size minus the
// fold's predicted landing. The old volume-desc ranking fed the 3-rewrite
// quota to the largest sessions by SIZE, so when the biggest offender was
// busy (correctly skipped without consuming quota) the budget degraded to
// "the next three by size", which the 20261031 pass measured at 8.7MB freed
// while a 177MB floor session waited — a 17x inverted benefit ratio. Ranking
// by the predicted release puts the budget where the bytes are.
func eventsIdleSweepReleasableBytes(c eventsIdleSweepCandidate) int64 {
	if r := c.EventsBytes - foldLandingBytes(c); r > 0 {
		return r
	}
	return 0
}

// foldLandingBytes is the profitability estimate's second input. tl1280: the
// schema-2 fold-landing measurement left with the slow lane, so every
// candidate uses the task-1073 transcript proxy — for a flat log the
// transcript IS the fold product, so the proxy is exact.
func foldLandingBytes(c eventsIdleSweepCandidate) int64 {
	return c.LiveBytes
}

// eventsIdleSweepDecision is the whole per-session policy in one testable
// function: it reports whether the sweep may rewrite the session right now,
// and why not otherwise (the skip taxonomy the pass and the tests share).
//
// Park semantics mirror coldCacheCompactDecision's once-per-window guard,
// keyed on the size the last sweep landed at instead of an attempt stamp:
// a swept session whose log stayed over cap (真超限类, rotate cannot get
// under cap) must not be rewritten every tick — the rewrite freed everything
// it could, doing it again frees nothing but IO. New activity or ~10% regrowth
// is the re-arm signal.
//
// Task 1073 P0-1: a fold-profitability gate (agent.EventsFoldProfitable, the
// SAME expression the save path uses) sits here as a second over-limit line:
// over the cap but the fold would save <10% ⇒ skip ("fold would not shrink"),
// because a rewrite that cannot shrink the log frees nothing but IO (73
// measured no-gain sweeps freed [−217, 0] bytes each). This guard was missing
// on the sweep path — the save path had it since task 339 — which is why the
// sweep kept re-attempting sessions that were already at the fold floor.
func eventsIdleSweepDecision(enabled bool, overLimit, busy, foldProfitable bool, currentSize int64, park *eventsIdleSweepPark, lastActivityAt int64) (bool, string) {
	if !enabled {
		return false, "auto rotation off"
	}
	if !overLimit {
		return false, "under limit"
	}
	if !foldProfitable {
		return false, "fold would not shrink"
	}
	if busy {
		return false, "session busy"
	}
	if park != nil && park.activityAt == lastActivityAt &&
		currentSize < int64(float64(park.attemptSize)*eventsIdleSweepParkRegrow) {
		return false, "parked: awaiting regrowth or new activity"
	}
	return true, "eligible"
}

// eventsIdleSweepResult reports one sweep attempt for the accounting log,
// reusing the storage-panel result shape so both surfaces read the same.
type eventsIdleSweepResult = SessionEventsCompactResult

// eventsIdleSweepSkipReasons is the fixed skip taxonomy the pass counts per
// tick (task 1073 P0-2). "under limit" gets its own bucket because it is the
// overwhelming majority of the ~130 candidates a tick walks — folding it into
// one total would drown the rare, actionable reasons (busy/parked/no-gain).
// tl 1172 adds the two slim-side refusal buckets: foreign-lease busy（不与在写
// 运行时争抢）与压缩失败（下 tick 重试）。tl 1285 P0-③ adds the no-gain
// rewrite bucket: a landed rewrite that freed below the floor is IO, not
// throughput, and must not inflate the compacted count.
var eventsIdleSweepSkipReasons = []string{
	"auto rotation off", "under limit", "fold would not shrink",
	"session busy", "parked: awaiting regrowth or new activity",
	"compact no gain (below floor)",
	"slim: foreign lease busy", "slim: compress failed (will retry)",
	"slim: ledger parked (awaiting regrowth)", "slim: ledger compact failed (will retry)",
}

// runEventsIdleSweepPass runs one sweep pass over pre-collected candidates:
// over-limit judgment, decision, then the injected compact action — ranked by
// predicted releasable bytes (tl 1285 P0-②) so the per-pass budget lands
// where the bytes are, capped at eventsIdleSweepMaxPerPass rewrites. Both
// actions are injected so tests can drive pass behaviour without a live
// session; the production wiring passes agent.CompactSessionFile and
// agent.RetireStaleConcurrentHeadsNow.
//
// Task 945: a multi-head candidate about to be rewritten retires its stale
// concurrent heads first — rotation only drops bytes a retired head no longer
// makes reachable. A retire failure never blocks the rewrite.
//
// park updates happen here (success records the landed size; lease-busy and
// failures leave the park untouched so the next tick retries — same contract
// as runEventsRepairRounds' skipped/failed rows).
//
// tl 1172 三级降级（slim.Enabled 时；关态本函数行为与引入前逐字节一致）：
// L1 折叠仍是第一级（10% 门槛原样保留——门槛拒绝落在 "fold would not shrink"
// 跳过，这正是被降级接管的对象）：
//   - L2 整文件 zstd 归档（agent.CompressSessionEventLogZst，无损可逆）：
//     空闲会话直接压；外部 lease busy 不碰（不与在写运行时争抢）；
//   - L3 确定性裁剪（agent.TrimSessionOversizeToolResults，有损、头尾+标记）：
//     仅当 L2 后归档字节数仍超 slim.CapBytes；
//   - L1 跑了但没省到字节（freed 低于 eventsIdleSweepNoGainFloorBytes：
//     sweep 的 live 代理与真实 rotated content 判断分歧的形态，20261031
//     实测 freed=14 字节白跑）⇒ 同样降级 L2——任一级真正省到字节即停。
//
// tl 1285（用户 20261031 01:02 口径）移除 busy 维护窗口：busy 判据已改为
// 「真在工作」（tick 侧，见 eventsIdleSweepBusyFor），本进程 tab 打开不再
// 整轮否决，busyStreak/4-tick 窗口随之退役——原机制要求连续 2 小时不重启，
// 而 tab 常开的活跃会话恰恰最常跨重启，实测正是 177MB 未被压的第一位原因
// （P0-①）。
func runEventsIdleSweepPass(cands []eventsIdleSweepCandidate, knobs eventsIdleSweepConfig, park map[string]eventsIdleSweepPark, retire func(path string) ([]string, error), compact func(path string) (int64, int64, error), slim eventsIdleSweepSlim, ledgerPark map[string]int64) []eventsIdleSweepResult {
	sorted := append([]eventsIdleSweepCandidate(nil), cands...)
	sort.SliceStable(sorted, func(i, j int) bool {
		ri, rj := eventsIdleSweepReleasableBytes(sorted[i]), eventsIdleSweepReleasableBytes(sorted[j])
		if ri != rj {
			return ri > rj
		}
		return sorted[i].EventsBytes > sorted[j].EventsBytes
	})
	results := []eventsIdleSweepResult{}
	skips := make(map[string]int, len(eventsIdleSweepSkipReasons))
	rewrites := 0
	for _, c := range sorted {
		if rewrites >= eventsIdleSweepMaxPerPass {
			break
		}
		overLimit := agent.EventsLogAboveThreshold(c.EventsBytes, c.LiveBytes, knobs.factor, knobs.capMB)
		p, hasPark := park[c.Path]
		var parkPtr *eventsIdleSweepPark
		if hasPark {
			parkPtr = &p
		}
		// Task 1073 P0-1: the sweep now shares the save path's profitability
		// guard — a fold that would save <10% of the log is refused here too,
		// so the pass no longer burns its 3-rewrite budget on rewrites that
		// free nothing (73 measured no-gain sweeps). tl 1186 corrects the
		// estimate's 口径: the second input is the fold's predicted LANDING
		// (the repair-retire survivor union, measured once per over-limit
		// schema-2 candidate in tick), not the main transcript — on deep-branch
		// multi-head logs the transcript (view) is far below the landing, so
		// the old proxy passed sessions whose rotation then freed [−217, 0]
		// bytes, and pinned the very sessions the sweep exists for.
		profitable := agent.EventsFoldProfitable(c.EventsBytes, foldLandingBytes(c))
		ok, reason := eventsIdleSweepDecision(knobs.enabled, overLimit, c.Busy, profitable, c.EventsBytes, parkPtr, c.LastActivityAt)
		if !ok {
			// tl 1172: L1 被门槛正确拒绝后的降级动作（L1 现状不变，见函数头）。
			if slim.Enabled && overLimit && !profitable {
				// park 闸与 L1 同一语义：上次压缩落地的尺寸 +10% 增长或新活动
				// 才允许再压。没有这道闸，物化回明文的会话会在同尺寸下每个
				// tick 重压一次——正是验收 2 要防的「频繁重写」。
				if hasPark && parkPtr.activityAt == c.LastActivityAt &&
					c.EventsBytes < int64(float64(parkPtr.attemptSize)*eventsIdleSweepParkRegrow) {
					skips["parked: awaiting regrowth or new activity"]++
					results = append(results, eventsIdleSweepResult{Path: c.Path, Skipped: true,
						Error: "parked: awaiting regrowth or new activity"})
					continue
				}
				if c.Busy {
					// 外部运行时持有 lease：不争抢，等它空闲的 tick。（tl1285：
					// 本进程 tab 不再产生 busy 窗口分支——真在工作时不压，
					// 空闲超窗即走普通路径。）
					skips["slim: foreign lease busy"]++
				} else {
					res, handled := slimAttempt(c, slim, park, "tl1172-L2-fold-no-shrink")
					if handled {
						rewrites++
					} else {
						skips["slim: compress failed (will retry)"]++
					}
					results = append(results, res)
					continue
				}
			}
			skips[reason]++
			if reason != "under limit" && reason != "auto rotation off" {
				results = append(results, eventsIdleSweepResult{Path: c.Path, Skipped: true, Error: reason})
			}
			continue
		}
		res := eventsIdleSweepResult{Path: c.Path}
		// tl1280: the schema-2 stale-head retire left with the slow lane; the
		// injected retire hook stays in the signature so the pass harness does
		// not churn, but no candidate reaches it any more.
		_ = retire
		before, after, err := compact(c.Path)
		res.Before, res.After, res.Freed = before, after, before-after
		if err != nil {
			// Lease-busy/失败都不 park：下一 tick 重试。重写是原子的
			// （SaveRewriteCompact 的 CAS+staged write），失败不损原日志。
			res.Error = err.Error()
			res.Skipped = isSessionNotIdle(err)
			if !res.Skipped {
				slog.Warn("desktop: events idle sweep compact failed (will retry next tick)",
					"path", c.Path, "bytes", c.EventsBytes, "err", secrets.RedactError(err))
			}
		} else {
			park[c.Path] = eventsIdleSweepPark{attemptSize: after, activityAt: c.LastActivityAt}
			rewrites++
			slog.Info("desktop: events idle sweep compacted",
				"path", c.Path, "bytesBefore", before, "bytesAfter", after,
				"freedBytes", before-after)
			// tl 1285 P0-③: a rewrite that freed below the floor is IO, not
			// throughput — park it (it landed), but count it into its own skip
			// bucket instead of the compacted total.
			if res.Freed < eventsIdleSweepNoGainFloorBytes {
				reason := "compact no gain (below floor)"
				skips[reason]++
				res.Skipped = true
				res.Error = reason
			}
			// tl 1172: L1 跑了但没省到字节——sweep 的 live 代理判「折叠有收益」
			// 而真实 rotated content 拒绝旋转的分歧形态（107MB 实证会话）。
			// 任一级「真正省到字节」即停：L1 无收益（含低于门槛的白跑）⇒ 降级 L2。
			if slim.Enabled && res.Freed < eventsIdleSweepNoGainFloorBytes && overLimit {
				slimRes, handled := slimAttempt(c, slim, park, "tl1172-L2-after-no-gain-fold")
				if handled {
					rewrites++
					results = append(results, slimRes)
					continue
				}
				skips["slim: compress failed (will retry)"]++
			}
		}
		results = append(results, res)
	}
	// tl 1172 剩余部分：turn ledger 的 checkpoint 截断（fold-vs-截断的选择
	// 语义——两动作正交，超限会话两样都做）。独立第二遍而不是塞进主循环的
	// continue 网：ledger 截断不占 rewrites 预算（几 MB 级读+一次性原子写，
	// 与百 MB 级 events.jsonl 重写不同量级），且对 busy 一律不碰——turnevent
	// 无进程间文件锁，本进程 tab 的 controller 实例与外部 lease 的运行时都
	// 可能持有写入侧，原子替换会让在写实例与盘上脱节。park 门与 L1/L2 同一
	// 语义（落地尺寸 +10% 增长才允许再截；新活动自然推高 turns.jsonl 尺寸，
	// 无需单独 activity 维度）。
	if slim.CompactLedger != nil && ledgerPark != nil {
		for _, c := range sorted {
			over := agent.EventsLogAboveThreshold(c.EventsBytes, c.LiveBytes, knobs.factor, knobs.capMB)
			if !over || c.Busy {
				continue
			}
			size := statFileSize(store.SessionTurnEventLog(c.Path))
			if size <= 0 {
				continue
			}
			if pk, ok := ledgerPark[c.Path]; ok && float64(size) < float64(pk)*eventsIdleSweepParkRegrow {
				skips["slim: ledger parked (awaiting regrowth)"]++
				continue
			}
			before, after, err := slim.CompactLedger(c.Path)
			if err != nil {
				skips["slim: ledger compact failed (will retry)"]++
				slog.Warn("desktop: events idle sweep ledger checkpoint compact failed (will retry next tick)",
					"path", c.Path, "bytes", size, "err", secrets.RedactError(err))
				continue
			}
			if len(ledgerPark) > eventsIdleSweepParkMax {
				clear(ledgerPark)
			}
			ledgerPark[c.Path] = after
			slog.Info("desktop: events idle sweep checkpoint-compacted turn ledger",
				"path", c.Path, "bytesBefore", before, "bytesAfter", after,
				"freedBytes", before-after)
		}
	}
	// Task 1073 P0-2: one INFO per pass with every skip reason bucketed, so
	// "why was this session never swept" is answerable from the log alone
	// (the cooking-20260804-085122 investigation was blocked precisely because
	// the skip branches were silent). Under-limit is its own bucket.
	if len(skips) > 0 || rewrites > 0 {
		fields := make([]any, 0, len(eventsIdleSweepSkipReasons)*2+2)
		for _, reason := range eventsIdleSweepSkipReasons {
			fields = append(fields, "skipped_"+reason, skips[reason])
		}
		slog.Info("desktop: events idle sweep skip summary", fields...)
	}
	return results
}

// slimAttempt runs the L2 archive (and, only when the archived size still
// exceeds the cap, the L3 deterministic trim followed by one re-archive) and
// records the park on success so the landed size gates re-entry until new
// activity or ~10% regrowth — the same re-arm semantics an L1 rewrite gets.
// handled=false means the compress failed and the caller should count a retry
// next tick; the original log is untouched in that case (staged write +
// publish-time validation, agent 层契约).
func slimAttempt(c eventsIdleSweepCandidate, slim eventsIdleSweepSlim, park map[string]eventsIdleSweepPark, reason string) (eventsIdleSweepResult, bool) {
	res := eventsIdleSweepResult{Path: c.Path}
	before, after, err := slim.Compress(c.Path)
	if err != nil {
		res.Error = err.Error()
		res.Skipped = true
		slog.Warn("desktop: events idle sweep slim compress failed (will retry next tick)",
			"path", c.Path, "bytes", c.EventsBytes, "err", secrets.RedactError(err))
		return res, false
	}
	// L2 后仍超 cap ⇒ L3（有损，头尾保留 + 显式标记；红线要求可解释）。
	if slim.Trim != nil && slim.CapBytes > 0 && after > slim.CapBytes {
		tb, ta, trimmed, trimErr := slim.Trim(c.Path)
		if trimErr != nil {
			slog.Warn("desktop: events idle sweep slim trim failed (archive kept)",
				"path", c.Path, "archivedBytes", after, "err", secrets.RedactError(trimErr))
		} else if trimmed > 0 {
			slog.Info("desktop: events idle sweep slim trimmed oversized tool results",
				"path", c.Path, "fieldsTrimmed", trimmed, "bytesBefore", tb, "bytesAfter", ta)
			// 裁剪经 SaveRewriteCompact 发布了明文 ⇒ 归档已过期，再压一次收尾。
			if _, a2, cerr := slim.Compress(c.Path); cerr != nil {
				slog.Warn("desktop: events idle sweep slim re-archive after trim failed (plaintext kept)",
					"path", c.Path, "err", secrets.RedactError(cerr))
				after = ta
			} else {
				before, after = tb, a2
			}
		}
	}
	res.Before, res.After, res.Freed = before, after, before-after
	if park != nil {
		park[c.Path] = eventsIdleSweepPark{attemptSize: before, activityAt: c.LastActivityAt}
	}
	slog.Info("desktop: events idle sweep slimmed oversized session",
		"path", c.Path, "reason", reason, "bytesBefore", before, "bytesAfter", after,
		"freedBytes", before-after)
	return res, true
}

// ─── tl2059/tl2279: aging lane（老化扫描通道——独立于会话保存的防增量判据）──
//
// 根因（包143 前置调研 20261206，四层）：轮转门只在保存时触发
// （save.go:698）——老化会话不再保存，永不被检查；fold 不回本+slim 关=
// 永久豁免；ListSessions 子目录盲区（save_list.go:125）；地板归档需再保存
// 才闩。lane 的判据与会话保存完全解耦：未活跃超 eventsAgingIdleDays ∧
// events 超 auto cap，免 fold 收益门（根因②的直接对策——收益门拒收的
// 「live≈日志本体」形态正是 L2 压缩的目标客）。
//
// tl2279 转正（宪法 D13 转正形态，用户 20261216 拍板 2B）：原两级开关
// （experimental_events_aging_scan 观察档 / _archive 动作档，均默认关）
// 删除——lane 挂 auto+cap 主门之下随 tick 恒跑，命中判据即走既有 L2 原语
// （CompressSessionEventLogZstWithReason，无损可逆、读路径透明物化），
// 不再需要手开开关。观察档（mark-only）随开关一并退役：其存在前提是
// 「动作须手开」，转正后无双态基础。
//
// 护栏（强制常开必须留护栏，宪法纪律；全部原样保留）：
//   - 归档白名单保护位（rewritelog 曾被误摘的判例：tl1850 补收窄误删
//     guardian.rewritelog、tl1850r2 同 commit 补回，session_selfheal.go
//     sessionBackupAllowlist 内注；派单口径 tl1885）——双向校验回归必跑
//     （TestSessionBackupAllowlistGate* 三件：清单→白名单/红面自测/豁免卫生）；
//   - eventsAgingMaxPerPass 限流不变；busy/压缩地板/park 闩/mainActed 让位
//     全保留；归档动作打点（slog 时间戳+path+bytesBefore/bytesAfter）可检索。
//
// 回退：逃生=回滚版本（任务书明裁不留 off 总闸）；已归档文件由读路径原语
// 物化即逐字节还原（tl1172 契约自带，零迁移）。子目录盲区修复随 lane 走
// （有界递归，eventsAgingMaxWalkDepth），主 sweep 候选收集零改动。

// eventsAgingDecision is the aging lane's per-session policy in one testable
// function, mirroring eventsIdleSweepDecision's shape. It assumes the age
// precondition already filtered the candidate in (collection only feeds
// sessions idle past eventsAgingIdleDays). Returns the action ("", "archive")
// and the reason shared by the skip summary and the tests. tl2279: the
// scan/archive switch pair is gone — a candidate that passes every guard
// archives (the promoted always-on form), so the old "mark" observation tier
// and the "aging scan off" refusal are deleted with their switches.
func eventsAgingDecision(overCap, busy, compressFloorOK, mainActed bool, currentSize int64, park *eventsIdleSweepPark, lastActivityAt int64) (string, string) {
	if !overCap {
		return "", "aging: under cap"
	}
	if mainActed {
		// 主 sweep 本 tick 刚动过（L1 重写或 slim 压缩）：让位一个 tick，别
		// 在同一份刚落盘的形态上叠动作（读数是收集期快照，已过期）。
		return "", "aging: main sweep acted this tick"
	}
	if busy {
		return "", "aging: session busy"
	}
	if !compressFloorOK {
		// 归档原语的地板（sessionEventZstCompressFloor=4MiB）：小 cap 配置下
		// 「超 cap 但压不动」的文件，动作必败、日志必刷屏，直接跳过。
		return "", "aging: below compress floor"
	}
	if park != nil && park.activityAt == lastActivityAt &&
		currentSize < int64(float64(park.attemptSize)*eventsIdleSweepParkRegrow) {
		return "", "parked: awaiting regrowth or new activity"
	}
	return "archive", "aging archive due"
}

// eventsAgingCollectDir walks one session directory (and, bounded, its
// subdirectories — the tl2059 blind-spot fix) collecting candidates idle past
// eventsAgingIdleDays. Pure filesystem + injected busy mark: no App state, so
// tests drive it against fixture trees. depth counts remaining recursion.
func eventsAgingCollectDir(dir string, depth int, now time.Time, busyFor func(path string, lastActivity time.Time) bool, out *[]eventsIdleSweepCandidate) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return
	}
	if dir == "" || out == nil {
		return
	}
	rows, err := agent.ListSessionOrder(dir)
	if err != nil {
		return
	}
	for _, row := range rows {
		// 归档态（明文缺失）按 .zst 字节数计——与主 sweep 同一口径
		// （SessionEventLogZstSize）。
		eventsBytes := agent.SessionEventLogZstSize(row.Path)
		if eventsBytes <= 0 {
			continue
		}
		if now.Sub(row.LastActivityAt) <= eventsAgingIdleDays {
			continue
		}
		busy := busyFor != nil && busyFor(row.Path, row.LastActivityAt)
		*out = append(*out, eventsIdleSweepCandidate{
			Path:           row.Path,
			EventsBytes:    eventsBytes,
			LiveBytes:      statFileSize(row.Path),
			LastActivityAt: row.LastActivityAt.UnixMilli(),
			Busy:           busy,
		})
	}
	if depth <= 0 {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		eventsAgingCollectDir(filepath.Join(dir, e.Name()), depth-1, now, busyFor, out)
	}
}

// runEventsAgingLanePass runs one aging pass over pre-collected (age-qualified)
// candidates: decision, then the injected compress action, ranked by events
// bytes (the stale byte mass is the scan-face damage), capped at
// eventsAgingMaxPerPass actions. mainActed carries the paths the main sweep
// touched this tick so the lane defers one tick instead of stacking actions on
// a just-landed shape. tl2279 转正后本 pass 只有一个动作档（archive）——原
// mark-only 观察分支随两级开关一并退役；归档白名单保护位（sessionBackupAllowlist，
// rewritelog 误摘判例 tl1850r2/派单口径 tl1885）是误伤防线，pass 侧不重复建
// 第二套清单（双真相源纪律）。
func runEventsAgingLanePass(cands []eventsIdleSweepCandidate, knobs eventsIdleSweepConfig, park map[string]eventsIdleSweepPark, compress func(path string) (int64, int64, error), mainActed map[string]bool) []eventsIdleSweepResult {
	results := []eventsIdleSweepResult{}
	// tl2279：主门判据内建于动作层（与主 pass 的 enabled 判据同构）。原两级
	// 开关在 pass 层自带「scan 关=零动作」防线，转正删键后这道防线不能跟着
	// 消失——主门关（off/manual/nil 归一的零值形态）必须零行为，不依赖调用
	// 方早退（TestEventsAgingLanePassMasterGateOffZeroBehavior 钉）。
	if !knobs.enabled {
		return results
	}
	sorted := append([]eventsIdleSweepCandidate(nil), cands...)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].EventsBytes != sorted[j].EventsBytes {
			return sorted[i].EventsBytes > sorted[j].EventsBytes
		}
		return sorted[i].Path < sorted[j].Path
	})
	skips := make(map[string]int, len(eventsAgingSkipReasons))
	actions := 0
	for _, c := range sorted {
		p, hasPark := park[c.Path]
		var parkPtr *eventsIdleSweepPark
		if hasPark {
			parkPtr = &p
		}
		overCap := knobs.capMB > 0 && c.EventsBytes > knobs.capMB<<20
		floorOK := c.EventsBytes >= 4<<20 // sessionEventZstCompressFloor 同值；desktop 侧不触 agent 私有常量
		action, reason := eventsAgingDecision(overCap, c.Busy, floorOK, mainActed[c.Path], c.EventsBytes, parkPtr, c.LastActivityAt)
		if action == "" {
			skips[reason]++
			if reason != "aging: under cap" {
				results = append(results, eventsIdleSweepResult{Path: c.Path, Skipped: true, Error: reason})
			}
			continue
		}
		// action == "archive"
		if actions >= eventsAgingMaxPerPass {
			skips["aging: archive budget (next tick)"]++
			results = append(results, eventsIdleSweepResult{Path: c.Path, Skipped: true, Error: "aging archive budget (next tick)"})
			continue
		}
		res := eventsIdleSweepResult{Path: c.Path}
		before, after, err := compress(c.Path)
		res.Before, res.After, res.Freed = before, after, before-after
		if err != nil {
			res.Error = err.Error()
			res.Skipped = true
			slog.Warn("desktop: events aging lane archive failed (will retry next tick)",
				"path", c.Path, "bytes", c.EventsBytes, "err", secrets.RedactError(err))
		} else {
			park[c.Path] = eventsIdleSweepPark{attemptSize: after, activityAt: c.LastActivityAt}
			actions++
			// tl2279 打点契约（可检索）：时间戳由 slog 默认字段承载，行内带
			// path + bytesBefore + bytesAfter + freedBytes；归档文件头另有
			// reason/CompressedAt 自描述（session_events_zst.go 契约）。
			slog.Info("desktop: events aging lane archived (zstd, lossless; materializes on next read/append)",
				"path", c.Path, "bytesBefore", before, "bytesAfter", after,
				"freedBytes", before-after)
		}
		results = append(results, res)
	}
	if len(skips) > 0 || actions > 0 {
		fields := make([]any, 0, len(eventsAgingSkipReasons)*2+2)
		for _, reason := range eventsAgingSkipReasons {
			fields = append(fields, "skipped_"+reason, skips[reason])
		}
		fields = append(fields, "archived", actions)
		slog.Info("desktop: events aging lane pass summary", fields...)
	}
	return results
}

// eventsIdleSweepBusyFor is the per-candidate busy judgment in one pure
// function (tl1285, 用户 20261031 01:02 口径): tab 打开 ≠ busy。真在工作
// （运行中 turn/待答 prompt/后台任务）或刚活跃（eventsIdleSweepTabIdleWindow
// 内）的本进程 tab 会话让路；空闲超窗的 tab 会话照常纳入 sweep。tabOpen=false
// 的候选由调用方的外部 lease 检查另行判定。无运行态读取能力（RuntimeState-
// Reader 断言失败）时保守让路。
func eventsIdleSweepBusyFor(tabOpen, activeWork bool, lastActivity, now time.Time, stateReadable bool) bool {
	if !tabOpen {
		return false
	}
	if !stateReadable || activeWork {
		return true
	}
	return now.Sub(lastActivity) < eventsIdleSweepTabIdleWindow
}

type eventsIdleSweepLoop struct {
	a    *App
	mu   sync.Mutex
	park map[string]eventsIdleSweepPark
	// ledgerPark 记录每个会话 turn ledger checkpoint 截断的落地尺寸
	// （tl 1172 剩余部分）。持锁纪律与 park 相同。
	ledgerPark map[string]int64
	// agingPark 记录老化 lane 的归档落地状态（tl2059）：键=会话路径，
	// 值=落地尺寸+活动戳，再入需 +10% 增长或新活动（与主 park 同语义）。
	// 独立成表——主 sweep 与 lane 的动作面不同，混账会让任一侧的再入判定
	// 被另一侧的动作污染。
	agingPark map[string]eventsIdleSweepPark
}

// startEventsIdleSweepLoop boots the unconditioned ticker: the lab switch is
// read live on every tick, so OFF costs one config read and never touches a
// session, while switching auto on applies without a restart.
func (a *App) startEventsIdleSweepLoop() {
	l := &eventsIdleSweepLoop{a: a, park: make(map[string]eventsIdleSweepPark), ledgerPark: make(map[string]int64), agingPark: make(map[string]eventsIdleSweepPark)}
	procutil.GoSafe("eventsIdleSweepLoop", l.run, a.panicSink)
}

func (l *eventsIdleSweepLoop) run() {
	timer := time.NewTimer(eventsIdleSweepFirstDelay)
	defer timer.Stop()
	<-timer.C
	l.tick(time.Now())
	ticker := time.NewTicker(eventsIdleSweepTickInterval)
	defer ticker.Stop()
	for now := range ticker.C {
		l.tick(now)
	}
}

// runAgingLaneTick is the tl2059/tl2279 aging lane's per-tick entry: collect
// age-qualified candidates (including the subdirectory blind spot the main
// sweep's ListSessions collection cannot see), then hand them to the lane
// pass. Runs AFTER the main pass in the same tick — 错峰 = 主 sweep 先行、
// lane 收尾，同一低频 tick（30 分钟）内不再另起定时器；低频性由判据本身
// （>30d 未活跃 ∧ 超 cap）与 park 闩保证，不靠更高频的轮询。tl2279 转正后
// 本入口随主 sweep tick 恒跑（调用门=主 sweep 的 enabled 早退，off/manual
// 依旧零越权），不再有 scan 开关门。
func (l *eventsIdleSweepLoop) runAgingLaneTick(now time.Time, knobs eventsIdleSweepConfig, mainActed map[string]bool) {
	busyFor := func(path string, lastActivity time.Time) bool {
		if _, ctrl := l.a.controllerForSessionPath(path); ctrl != nil {
			activeWork, readable := false, false
			if rs, ok := ctrl.(control.RuntimeStateReader); ok {
				readable = true
				activeWork = rs.RuntimeStateSnapshot().ActiveWork()
			}
			return eventsIdleSweepBusyFor(true, activeWork, lastActivity, now, readable)
		}
		if leaseInfo, leaseErr := agent.LoadSessionLeaseInfo(path); leaseErr == nil && leaseInfo != nil {
			return true
		}
		return false
	}
	var cands []eventsIdleSweepCandidate
	for _, dir := range l.a.knownSessionDirs() {
		eventsAgingCollectDir(dir, eventsAgingMaxWalkDepth, now, busyFor, &cands)
	}
	if len(cands) == 0 {
		return
	}
	l.mu.Lock()
	if len(l.agingPark) > eventsIdleSweepParkMax {
		l.agingPark = make(map[string]eventsIdleSweepPark)
	}
	compress := func(path string) (int64, int64, error) {
		// tl2279：原「archive 开关关 ⇒ 拒绝」的纵深防御随开关删除——动作
		// 面的误伤防线现由归档原语的白名单保护位（tl1885）+pass 侧判据承担。
		return agent.CompressSessionEventLogZstWithReason(path, "tl2059-aging-lane")
	}
	results := runEventsAgingLanePass(cands, knobs, l.agingPark, compress, mainActed)
	l.mu.Unlock()
	archived, skipped := 0, 0
	for _, res := range results {
		if res.Skipped || res.Error != "" {
			skipped++
		} else {
			archived++
		}
	}
	slog.Info("desktop: events aging lane pass done",
		"at", now.Format(time.RFC3339), "candidates", len(cands),
		"archived", archived, "skipped", skipped)
}

// tick collects candidates across every known session directory (oversized
// sessions span project roots — the 2026-10-14 victims sat in both the
// global workspace and cooking_action_recognition), then hands them to the
// pass. Busy marks combine this process's live tabs with any lease record,
// mirroring the storage panel's Busy field.
func (l *eventsIdleSweepLoop) tick(now time.Time) {
	// tl1787 续作：pre-repair 分叉的元信息拼接 pass（独立开关，先于 events
	// 旋钮门——两机制正交；失败不阻塞本函数后续的既有 sweep）。
	l.runPreRepairAutoSpliceTick(now)
	knobs := loadEventsIdleSweepConfig()
	if !knobs.enabled {
		return
	}
	var cands []eventsIdleSweepCandidate
	for _, dir := range l.a.knownSessionDirs() {
		infos, err := agent.ListSessions(dir)
		if err != nil {
			continue
		}
		for _, info := range infos {
			// tl 1172 L2: 归档态（明文缺失）按 .zst 字节数计——压缩态会话以
			// 归档尺寸参与超限判定（远离 cap ⇒ 判「未超限」⇒ 不再被碰）。
			eventsBytes := agent.SessionEventLogZstSize(info.Path)
			if eventsBytes <= 0 {
				continue // nothing on disk to clear
			}
			// tl1285（用户 20261031 01:02 口径）：busy = 外部 lease，或本进程
			// tab 真在工作/刚活跃（eventsIdleSweepBusyFor）。tab 打开而空闲超
			// 窗的会话纳入 sweep——旧「tab 打开即 busy」正是 177MB 会话拿不到
			// 压缩窗口的第一位原因（P0-①：跨重启清零的 busyStreak 只是其
			// 放大器，判据本身改对后 streak 机制整体退役）。
			busy := false
			if _, ctrl := l.a.controllerForSessionPath(info.Path); ctrl != nil {
				activeWork, readable := false, false
				if rs, ok := ctrl.(control.RuntimeStateReader); ok {
					readable = true
					activeWork = rs.RuntimeStateSnapshot().ActiveWork()
				}
				busy = eventsIdleSweepBusyFor(true, activeWork, info.LastActivityAt, now, readable)
			} else if leaseInfo, leaseErr := agent.LoadSessionLeaseInfo(info.Path); leaseErr == nil && leaseInfo != nil {
				busy = true
			}
			// tl1280: the schema-2 multi-head mirror and fold-landing
			// measurement left with the slow lane; every candidate carries the
			// flat-log readings only.
			live := statFileSize(info.Path)
			cands = append(cands, eventsIdleSweepCandidate{
				Path:           info.Path,
				EventsBytes:    eventsBytes,
				LiveBytes:      live,
				LastActivityAt: info.LastActivityAt.UnixMilli(),
				Busy:           busy,
			})
		}
	}
	if len(cands) == 0 {
		// 主 sweep 无候选不早退：aging lane（tl2059）在同一 tick 独立收集，
		// 全年轻会话不影响 lane 的观察/动作。
		l.runAgingLaneTick(now, knobs, nil)
		return
	}
	l.mu.Lock()
	if len(l.park) > eventsIdleSweepParkMax {
		l.park = make(map[string]eventsIdleSweepPark)
	}
	if len(l.ledgerPark) > eventsIdleSweepParkMax {
		l.ledgerPark = make(map[string]int64)
	}
	// tl 1172 三级降级接线：开关关态 Compress/Trim 不注入、Enabled=false，
	// pass 行为与引入前逐字节一致（铁律 2）。
	slim := eventsIdleSweepSlim{
		Enabled:  knobs.slim,
		CapBytes: knobs.capMB << 20,
		Compress: agent.CompressSessionEventLogZst,
		Trim:     agent.TrimSessionOversizeToolResults,
	}
	if knobs.slim {
		// tl 1172 剩余部分：turn ledger 的 checkpoint 截断与 L2/L3 同受
		// experimental_events_slim_oversize 开关管（同一实验档，回板口径
		// 一致）。证据=planner display sidecar 的 per-turn 投影记录：display
		// 里有的 turn 视为投影消费义务已解除（ack 的盘上等价物），display
		// 缺席的第一个 pending turn 挡住其后全部（前缀语义，红线）。
		slim.CompactLedger = func(path string) (int64, int64, error) {
			displays := loadSessionPlannerDisplays(filepath.Dir(path))
			proven := make(map[string]struct{}, len(displays[filepath.Base(path)]))
			for _, turn := range displays[filepath.Base(path)] {
				if turn.TurnID != "" {
					proven[turn.TurnID] = struct{}{}
				}
			}
			return turnevent.CompactSessionLedgerWith(path, agent.BranchID(path), func(turnID string) bool {
				_, ok := proven[turnID]
				return ok
			})
		}
	}
	results := runEventsIdleSweepPass(cands, knobs, l.park,
		nil, // tl1280: the schema-2 stale-head retire left with the slow lane
		agent.CompactSessionFile, slim, l.ledgerPark)
	l.mu.Unlock()
	compacted, skipped := 0, 0
	mainActed := make(map[string]bool, len(results))
	for _, res := range results {
		if res.Error != "" || res.Skipped {
			skipped++
		} else {
			compacted++
			mainActed[res.Path] = true
		}
	}
	slog.Info("desktop: events idle sweep pass done",
		"at", now.Format(time.RFC3339), "candidates", len(cands),
		"compacted", compacted, "skipped", skipped)
	// tl2059/tl2279: aging lane——主 pass 之后收尾（错峰：主 sweep 先行动作
	// 面，lane 只接它不要的老化形态），mainActed 让位本 tick 刚动过的会话。
	// 转正后恒跑（原 agingScan 开关门删除）——主门 enabled 早退已保证
	// off/manual 零越权。
	l.runAgingLaneTick(now, knobs, mainActed)
}

// statFileSize is the never-erroring stat the sweep candidates need: a missing
// file reads as zero (skipped by the candidate filter).
func statFileSize(path string) int64 {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return 0
	}
	if path == "" {
		return 0
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return 0
	}
	return info.Size()
}
