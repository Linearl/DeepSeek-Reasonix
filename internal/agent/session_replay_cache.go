package agent

// tl2169 读侧流式解码一期（拍板 A）：schema-1 重放结果缓存 + 只增长续放。
//
// 调研基线（tl2165 §2.2 / 本件前置基线测试）：tl1227 读侧单路径化之后，唯一
// 热读路径是 schema-1 事件日志的 replaySessionEventLogWithContext 全量重放，
// 而 P18-R1 的 cachedSessionLoadResult 只服务 schema-2 图缓存 state——schema-1
// 重放从不产出 state，两张既有缓存在现代日志上结构性永不命中。实测后果：
// 同一会话两分钟 20 次 load、ioRead 3208MB/5min（~45× 读放大）、解码临时对象
// 占堆 70.8%、transcript_read 500~1692ms 每次全额重付。
//
// 本缓存按「解析结果按 (size, mtime) 签名复用；文件只增长则从上次位置续读」
// 的业界形态（magpie: "a file that only grew is read from where it was left"；
// Codex byte-offset 断点续放）收敛重复解码：
//
//   - 纯命中：log 的 (size, mtime) 与上次干净重放一致 → 直接物化缓存结果，
//     零解码（O(copy)）；
//   - 增长续放：size 变大 → replaySessionEventLogResumed 从缓存 lastGoodEnd
//     只解码增量；任何 damaged/错误即回退全量重放（正确性同旧路径，代价同旧
//     路径——撕尾本来就是重放语义的一部分）；
//   - 真变化必失效：size 缩小（轮转/重写）、size 不变而 mtime 变（同尺寸改写）
//     一律全量重读并重新播种。同 size 同 mtime 的就地改写不在模型内（与
//     appendSessionDisplayReadModel 的 size+mtime 新鲜度证明同款口径）。
//
// 正确性契约（与 P18-R1 同源，破坏即红对偶见 session_replay_cache_tl2169_test.go）：
//   1. 缓存只省工不改字节：命中/续放结果与全量重放逐字节等价（msgs JSON、
//      times、digest、damaged 语义），等价性由对偶测试钉死；
//   2. 读侧消费不动写侧：本文件只挂在 loadSessionTranscriptMode 的读路径收口，
//      save 路径的 replaySessionEventLogWithContext 调用方签名与行为不变
//      （它现在是 replaySessionEventLogResumed(from=0, base=空) 的薄包装）；
//   3. 缓存切片只换不改：entry.msgs/times 从不原地追加/改写，读者拿到的永远
//      是私有顶层数组副本（exact-cap），调用方 append/assignLegacyMessageIDs
//      的原地写不会污染缓存；嵌套数组与既有 P18/schema-2 materialize 同款
//      共享语义；
//   4. sidecar 同步纪律：纯进程内缓存，零新侧车、零磁盘格式变化、读路径
//      不碰 sidecar 口径；
//   5. 只缓存干净全量重放（err==nil && !damaged && !recoveredFromReplace &&
//      records>0）与干净增量续放——撕尾/拒付/超限现场永不入缓存。
//
// 回退：REASONIX_EVENT_LOG_REPLAY_CACHE=0 恢复改动前行为（env 开关先例：
// REASONIX_EVENT_LOG_LOAD_CACHE）。会话关闭/删除/冷回收沿用宿主既有
// InvalidateSessionGraph 调用点（读侧缓存统一在该口失效）。
//
// tl2200 观测面：每次读路径 load 恰好一行 `cache: load` 日志（Info 级，
// desktop.log 默认级别即可 grep），原因枚举封闭类 = sessionReplayCacheLoadReason
// （hit/resumed/first_load/invalidated/save_bump/version_change/other）。单一
// emit 点 = logSessionReplayCacheLoad，wrapper 是唯一调用处；分支只标 reason。
// 打点只读：不改任何命中/失效判定，tl2169 计数器原样；invalidated 归因依赖
// invalidate 时的一笔标记簿记（sessionReplayCacheInvalidated，同样只喂日志）。

import (
	"context"
	"log/slog"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/provider"
)

// 容量与字节上限（内存纪律）：accounted = lastGoodEnd（已重放日志字节），
// 与图缓存同款简化（解码负载 ≥ 原始字节，账面偏保守方向）；总上限兜底
// 闭会话滞留（桌面关 tab/删会话/冷回收都调 InvalidateSessionGraph 即时清）。
// 默认上限取 512MiB：现场日志（transcript_read 0.5~1.7s ≈ 60~170MB 日志字节）
// 的单条目必须能进场，否则本件对现场会话零收益；4 条 LRU 覆盖主会话+伴随。
const (
	sessionReplayCacheCapacityDefault = 4
	sessionReplayCacheMaxBytesDefault = int64(512) << 20
	sessionReplayCacheEntryMaxBytes   = int64(512) << 20
)

var (
	sessionReplayCacheMu    sync.Mutex
	sessionReplayCache      = map[string]*sessionReplayCacheEntry{}
	sessionReplayCacheBytes int64 // guarded by sessionReplayCacheMu：live 条目 lastGoodEnd 账面和
	// 命中分类计数（验收③读数口：重复 load 消除实证 + 失效原因分布）。
	sessionReplayCacheHitsFull    atomic.Uint64 // 纯命中（零解码）
	sessionReplayCacheHitsResumed atomic.Uint64 // 增长续放（只解码增量）
	sessionReplayCacheSeeds       atomic.Uint64 // 干净全量重放入缓存
	// tl2676 写侧续体计数：全量 replace 写成功后由 seedSessionReplayCacheFromReplaceWrite
	// 固化条目的次数（与读侧 seeds 分列——验收按「写后读=纯命中」归因）。
	sessionReplayCacheSeedsFromSave atomic.Uint64
	sessionReplayCacheMissNoEntry   atomic.Uint64 // 无条目（首读）
	sessionReplayCacheMissShrunk    atomic.Uint64 // 真变化：日志缩小（轮转/重写压缩）
	sessionReplayCacheMissRewrote   atomic.Uint64 // 真变化：同尺寸 mtime 变（同尺寸改写）
	sessionReplayCacheMissDirty     atomic.Uint64 // 增长续放遇脏尾/错误 → 回退全量
	sessionReplayCacheMissFullErr   atomic.Uint64 // 全量重放本身报错（拒付/超限，不入缓存）
	// tl2171 磁盘游标续放命中（重启首载跨进程桥）：内存缓存 miss 时 cursor
	// 锚全等 → checkpoint 基态 + offset 断点续放。独立计数器+独立 getter，
	// 不动 tl2169 统计签名；`cache: load` 行上以 reason=hit detail=cursor_disk
	// 区分（tl2200 封闭枚举不扩——该类描述的是内存缓存决策树）。
	sessionReplayCursorHits atomic.Uint64
	// tl2383 缓存边界 fail-open 计数：读包装层/前缀缓存读门内任何 panic 在
	// 此 +1 并降级为 miss/一次全量重放（panic 绝不上抛）。
	sessionReplayCachePanics atomic.Uint64
	// tl2200 失效镜像清理标记：InvalidateSessionGraph 清掉的键记一笔，下一次
	// load 据此把 miss 归因为 invalidated（否则与 first_load 无法区分——缓存键
	// 被清后条目同样不存在）。只喂日志行，不参与任何命中/失效判定（零行为
	// 变更）；store 重新播种即清，invalidate 消费即清，生命周期与缓存键一致。
	sessionReplayCacheInvalidated = map[string]struct{}{}
)

// tl2200 命中/失效原因观测枚举（封闭类）：每次读路径 load 恰好一行日志
// （desktop.log 默认 Info 级可 grep，形态 `msg="cache: load" mode=... reason=...`）。
// 枚举是 typed 常量而非裸字符串——新增 miss 路径不登记就无法上屏（编译面），
// 运行时护栏 + 场景矩阵测试是另外两道锁（session_replay_cache_tl2200_test.go）。
//
// 与任务书五类失效的映射：首次加载=first_load；失效镜像清理=invalidated；
// save bump=save_bump（文件被 save 顶大但续放失败回退全量）；版本换代=
// version_change（缩小/同尺寸改写，真变化全量重读）；其他=other（stat 失败/
// 条目超限等异常形态）。hit/resumed 是命中侧两种形态。
type sessionReplayCacheLoadReason string

const (
	replayLoadHit           sessionReplayCacheLoadReason = "hit"            // 纯命中：零解码物化
	replayLoadResumed       sessionReplayCacheLoadReason = "resumed"        // 增长续放：只解码增量
	replayLoadFirstLoad     sessionReplayCacheLoadReason = "first_load"     // 首次加载（无条目）
	replayLoadInvalidated   sessionReplayCacheLoadReason = "invalidated"    // 失效镜像清理后的首读
	replayLoadSaveBump      sessionReplayCacheLoadReason = "save_bump"      // 增长续放遇脏尾/错误，回退全量
	replayLoadVersionChange sessionReplayCacheLoadReason = "version_change" // 版本换代：缩小/同尺寸改写
	replayLoadOther         sessionReplayCacheLoadReason = "other"          // 其他：stat 失败/条目超限等
)

// allSessionReplayCacheLoadReasons is the closed class itself; the tl2200
// closed-enum test pins this slice to the exact expected string set, and the
// scenario matrix must cover every member — a reason added here without a
// scenario, or a scenario re-routed to a different reason, turns the test red.
var allSessionReplayCacheLoadReasons = []sessionReplayCacheLoadReason{
	replayLoadHit, replayLoadResumed,
	replayLoadFirstLoad, replayLoadInvalidated, replayLoadSaveBump, replayLoadVersionChange,
	replayLoadOther,
}

func sessionReplayCacheLoadReasonRegistered(r sessionReplayCacheLoadReason) bool {
	for _, v := range allSessionReplayCacheLoadReasons {
		if v == r {
			return true
		}
	}
	return false
}

// hitSide reports whether the reason is a cache-served outcome (mode=hit) as
// opposed to a full-replay miss (mode=miss).
func (r sessionReplayCacheLoadReason) hitSide() bool {
	return r == replayLoadHit || r == replayLoadResumed
}

// sessionReplayCacheLoadObs carries one load's observation fields from the
// decision branches to the single emission point (the wrapper). reason=="" is
// the deliberate no-line case: the two traversal barriers and the
// cache-disabled passthrough stay silent (barriers are CodeQL-shaped no-ops on
// real paths; disabled means the cache never participated — 改动前零副作用语义).
type sessionReplayCacheLoadObs struct {
	reason       sessionReplayCacheLoadReason
	canonicalKey string
	path         string // 原始 logPath（与既有 `session: load phases` 行同拼写，便于 grep 关联）
	logBytes     int64
	logModNS     int64
	detail       string // 补充形态：version_change 的 shrunk/rewrote、未播种标记 not_seeded 等
	resumedBytes int64
	resumedMs    int64
	start        time.Time
	// mute silences the observation line for callers that run the decision
	// body only for its side effects (the tl2676 lock-hold prewarm): the
	// locked pass still emits exactly one line per user-facing load.
	mute bool
}

func (obs *sessionReplayCacheLoadObs) noteResumed(fresh os.FileInfo, lastGoodEnd int64, resumeStart time.Time) {
	obs.reason = replayLoadResumed
	obs.logBytes = fresh.Size()
	obs.logModNS = fresh.ModTime().UnixNano()
	obs.resumedBytes = fresh.Size() - lastGoodEnd
	obs.resumedMs = time.Since(resumeStart).Milliseconds()
}

// logSessionReplayCacheLoad emits THE one observation line per read-path load.
// Single emission point for the whole cache file (the tl2200 source-pin test
// enforces it). Info level on purpose: desktop.log defaults to Info and the
// tl2169-era Debug lines never reached it — the counter-without-an-exit gap
// the 线B audit flagged. Loads are user-action-paced (装机窗实测 ~23 慢载/时)，
// 4MB 滚动窗按此速率可保留数日；若出现 turn 风暴级连击，收敛手段（命中侧降
// 采样+行内累计计数）留作后续有读数时的小件，本件先保逐事件精度。
func logSessionReplayCacheLoad(obs sessionReplayCacheLoadObs, messages int, err error) {
	if obs.reason == "" || obs.mute {
		return
	}
	if !sessionReplayCacheLoadReasonRegistered(obs.reason) {
		// 封闭类护栏：未登记原因不得以正常 reason 形态上屏——降级为 other 并
		// 显式标注，让日志自身暴露分类滥用（与场景矩阵测试互为对偶）。
		obs.reason = replayLoadOther
		obs.detail = "unregistered_reason"
	}
	attrs := []any{
		"mode", map[bool]string{true: "hit", false: "miss"}[obs.reason.hitSide()],
		"reason", string(obs.reason),
		"path", obs.path,
		"messages", messages,
		"log_bytes", obs.logBytes,
		"elapsed_ms", time.Since(obs.start).Milliseconds(),
	}
	if obs.detail != "" {
		attrs = append(attrs, "detail", obs.detail)
	}
	if obs.resumedBytes > 0 {
		attrs = append(attrs, "resumed_bytes", obs.resumedBytes)
	}
	if obs.resumedMs > 0 {
		attrs = append(attrs, "resumed_ms", obs.resumedMs)
	}
	if err != nil {
		attrs = append(attrs, "err", err.Error())
	}
	slog.Info("cache: load", attrs...)
}

// consumeSessionReplayCacheInvalidationMarker reports and clears the tl2200
// invalidation marker for key. Bookkeeping only — no hit/miss decision reads it.
func consumeSessionReplayCacheInvalidationMarker(key string) bool {
	sessionReplayCacheMu.Lock()
	defer sessionReplayCacheMu.Unlock()
	_, ok := sessionReplayCacheInvalidated[key]
	delete(sessionReplayCacheInvalidated, key)
	return ok
}

type sessionReplayCacheEntry struct {
	msgs            []provider.Message
	times           []time.Time
	records         int
	collectionItems int
	lastRevision    int64
	lastGoodEnd     int64
	logSize         int64
	logModTime      time.Time
	lastUsed        time.Time
	// hasherState is the tl2170 O(1) digest resume: the running transcript
	// hash state captured when this entry was stored (exactly the
	// accumulation a full replay of the stored transcript produces). The
	// hit/resume paths restore it instead of re-feeding every message — the
	// tl2132 R2 mechanism (save_persist_state.go marshalState/restoreState)
	// wired into this layer; per-hit re-hashing a field-sized transcript cost
	// the same order as the decode it replaced (线B 报告缺口A). nil/empty =
	// no capture (hash failed or non-marshalable hash): callers fall back to
	// addAll, byte-identical to the pre-tl2170 behavior.
	hasherState []byte
}

// sessionReplayCacheEnabled reads the tl2169 gate. Default on;
// REASONIX_EVENT_LOG_REPLAY_CACHE=0 restores the always-full-replay read path.
func sessionReplayCacheEnabled() bool {
	return os.Getenv("REASONIX_EVENT_LOG_REPLAY_CACHE") != "0"
}

// SessionReplayCacheStats snapshots the hit/miss classification counters so an
// on-device reading can prove the fast path fired and attribute every miss to
// its cause (tl2169 acceptance ③ and the report's 失效原因分布).
func SessionReplayCacheStats() (hitsFull, hitsResumed, seeds, missNoEntry, missShrunk, missRewrote, missDirty, missFullErr uint64) {
	return sessionReplayCacheHitsFull.Load(),
		sessionReplayCacheHitsResumed.Load(),
		sessionReplayCacheSeeds.Load(),
		sessionReplayCacheMissNoEntry.Load(),
		sessionReplayCacheMissShrunk.Load(),
		sessionReplayCacheMissRewrote.Load(),
		sessionReplayCacheMissDirty.Load(),
		sessionReplayCacheMissFullErr.Load()
}

// SessionReplayCursorHits reports the tl2171 disk-cursor resume hits (the
// restart bridge: in-memory miss + valid cursor → checkpoint base + offset
// resume). Separate getter so the tl2169 stats signature stays stable.
func SessionReplayCursorHits() uint64 {
	return sessionReplayCursorHits.Load()
}

// SessionReplayCachePanics reports the tl2383 fail-open counter: panics caught
// at the cache read boundary and degraded to the full-replay miss path (grep
// the ERROR "cache: read panic" lines for path and stack).
func SessionReplayCachePanics() uint64 {
	return sessionReplayCachePanics.Load()
}

// invalidateSessionReplayCache drops one session's replay cache entry (session
// path or log path, same normalization as the graph cache). Dropping is always
// correct: the next read replays fully and re-seeds.
func invalidateSessionReplayCache(sessionOrLogPath string) {
	key := sessionGraphCacheKey(sessionOrLogPath)
	if key == "" {
		return
	}
	sessionReplayCacheMu.Lock()
	if old, ok := sessionReplayCache[key]; ok && old != nil {
		sessionReplayCacheBytes -= old.lastGoodEnd
	}
	delete(sessionReplayCache, key)
	sessionReplayCacheInvalidated[key] = struct{}{} // tl2200 归因标记（只喂日志）
	sessionReplayCacheMu.Unlock()
}

// sessionReplayCacheLookup returns a consistent snapshot of the entry for key.
// The returned slices are the cache-owned arrays — callers MUST copy before
// appending and must never mutate them (see the file contract above).
func sessionReplayCacheLookup(key string) *sessionReplayCacheEntry {
	sessionReplayCacheMu.Lock()
	defer sessionReplayCacheMu.Unlock()
	entry := sessionReplayCache[key]
	if entry != nil {
		entry.lastUsed = time.Now()
	}
	return entry
}

// sessionReplayCacheStore replaces (or seeds) the entry for key and evicts
// LRU over BOTH bounds (entry count and total accounted bytes; the just-stored
// entry is never evicted by its own store). Replacement is by fresh entry
// object — the old entry's slices stay valid for any reader that snapshotted
// them.
func sessionReplayCacheStore(key string, entry *sessionReplayCacheEntry) {
	if key == "" || entry == nil {
		return
	}
	entry.lastUsed = time.Now()
	sessionReplayCacheMu.Lock()
	if old, ok := sessionReplayCache[key]; ok && old != nil {
		// 替换：旧条目账面先出预算再进新的，重复播种不双计（图缓存同款）。
		sessionReplayCacheBytes -= old.lastGoodEnd
	}
	sessionReplayCache[key] = entry
	sessionReplayCacheBytes += entry.lastGoodEnd
	delete(sessionReplayCacheInvalidated, key) // 重新播种即清归因标记
	for len(sessionReplayCache) > 1 &&
		(len(sessionReplayCache) > sessionReplayCacheCapacityDefault || sessionReplayCacheBytes > sessionReplayCacheMaxBytesDefault) {
		oldestKey := ""
		var oldestUsed time.Time
		for k, e := range sessionReplayCache {
			if k == key && len(sessionReplayCache) > 1 {
				continue // 刚存的条目不被自己的 store 挤出（图缓存同款）
			}
			if oldestKey == "" || e.lastUsed.Before(oldestUsed) {
				oldestKey, oldestUsed = k, e.lastUsed
			}
		}
		if oldestKey == "" {
			break
		}
		if old := sessionReplayCache[oldestKey]; old != nil {
			sessionReplayCacheBytes -= old.lastGoodEnd
		}
		delete(sessionReplayCache, oldestKey)
	}
	sessionReplayCacheMu.Unlock()
}

// copyTranscript returns private exact-cap copies of msgs/times: callers may
// append or mutate top-level elements without touching the cache.
func copyTranscript(msgs []provider.Message, times []time.Time) ([]provider.Message, []time.Time) {
	outMsgs := make([]provider.Message, len(msgs))
	copy(outMsgs, msgs)
	outTimes := make([]time.Time, len(times))
	copy(outTimes, times)
	return outMsgs, outTimes
}

// replaySessionEventLogForRead is the read-side entry every schema-1 transcript
// read funnels through (loadSessionTranscriptMode is the tl1174/tl1227 single
// read dispatcher). It serves a cached clean replay when the log bytes are
// unchanged, resumes from the cached offset when the log only grew, and falls
// back to the ordinary full replay — re-seeding the cache — in every other
// case. Behavior is byte-identical to calling replaySessionEventLogWithContext
// directly; only the work differs (proven by the tl2169 test pairs).
//
// tl2200: this wrapper is also the single observation emission point — the
// decision branches only label a reason, and exactly one `cache: load` line is
// emitted per load after the work completes (see logSessionReplayCacheLoad).
func replaySessionEventLogForRead(ctx context.Context, logPath string, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (sessionEventReplay, error) {
	obs := sessionReplayCacheLoadObs{start: time.Now()}
	res, err := replaySessionEventLogReadGuarded(ctx, logPath, limits, hasher, &obs) // tl2383 fail-open
	startupReads(ctx).noteReplay(obs)
	logSessionReplayCacheLoad(obs, len(res.msgs), err)
	return res, err
}

// replaySessionEventLogForReadObserved is the tl2169 decision body with the
// tl2200 reason labels threaded through. Every branch sets obs.reason exactly
// once (or leaves it empty for the deliberate no-line paths); the counters are
// untouched.
func replaySessionEventLogForReadObserved(ctx context.Context, logPath string, limits sessionReplayLimits, hasher *sessionTranscriptHasher, obs *sessionReplayCacheLoadObs) (sessionEventReplay, error) {
	// tl2176 (CodeQL go/path-injection): DotDotCheck-shaped barrier directly
	// on the logPath flow (tl1999 #342 / tl2021 #348-351 / tl2052 #353-354
	// same recipe). The tl2169 guard below checks the DERIVED cache key,
	// which CodeQL does not treat as severing logPath's taint into the
	// os.Stat sinks downstream (214/261); guarding logPath itself does.
	// Behaviorally a no-op on real paths (absolute, resolution-cleaned
	// upstream): a traversal-shaped log is served by the ordinary full
	// replay — the exact fallback every cache miss already takes — and
	// never seeds or resumes from the cache. tl2200: barrier paths stay
	// silent (obs.reason empty) — zero field frequency, counters cover them.
	if strings.Contains(logPath, "..") {
		sessionReplayCacheMissNoEntry.Add(1)
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	key := sessionGraphCacheKey(logPath)
	obs.canonicalKey = key
	if !sessionReplayCacheEnabled() || key == "" {
		// 禁用/空键：直连全量重放，不播种不计数不打点——回退语义=改动前行为
		// （零缓存副作用）。
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	// tl2021 同款 DotDot 屏障（CodeQL go/path-injection 形态一致）：".."-形
	// key 不可能有缓存条目（无人播种），走普通 miss=全量重放，行为与旧路径
	// 逐位一致；barrier 只是把这件事对静态扫描显式化。tl2200 同上：静默。
	if strings.Contains(key, "..") {
		sessionReplayCacheMissNoEntry.Add(1)
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	info, err := os.Stat(logPath)
	if err != nil || info.IsDir() {
		// Let the full replay produce the honest error (missing log etc.).
		sessionReplayCacheMissNoEntry.Add(1)
		obs.reason = replayLoadOther
		obs.path = logPath
		obs.detail = "stat_failed"
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	obs.path = logPath
	obs.logBytes = info.Size()
	obs.logModNS = info.ModTime().UnixNano()
	entry := sessionReplayCacheLookup(key)
	// tl2171 读侧三期：磁盘断点游标预层——内存缓存 miss（entry==nil：进程
	// 重启/驱逐/失效）时先问 cursor；锚全等 → checkpoint 基态 + 从
	// next_offset 断点续放（跳过重放前缀，验收①的「重放起点 offset>0」）。
	// 早失效在此静默落 Debug 后落入下方既有 switch（=改动前路径）；迟失效
	// （脏续放/竞态）由 helper 自回退全量重放并直接服务（结果通道，不重复
	// 重放）。巨日志同样可达（游标是磁盘层，不占内存预算——命中只服务不
	// 入内存缓存）；tl2169 开关关态整个预层不可达（回退=改动前行为）。
	if entry == nil {
		cursorSeed := func(res sessionEventReplay, fi os.FileInfo) {
			committed, _ := hasher.marshalState()
			sessionReplayCacheStore(key, &sessionReplayCacheEntry{
				msgs: res.msgs, times: res.times,
				records: res.records, collectionItems: res.collectionItems,
				lastRevision: res.lastRevision, lastGoodEnd: res.lastGoodEnd,
				logSize: fi.Size(), logModTime: fi.ModTime(),
				hasherState: committed,
			})
		}
		res, resErr, served, outcome := sessionEventCursorResume(ctx, logPath, limits, hasher, cursorSeed)
		if served {
			if outcome == "" {
				sessionReplayCursorHits.Add(1)
				obs.reason = replayLoadHit
				obs.detail = "cursor_disk"
				// 缓存切片只换不改：调用方拿私有副本（tl2169 契约③同款）。
				msgs, times := copyTranscript(res.msgs, res.times)
				res.msgs, res.times = msgs, times
				return res, nil
			}
			// 迟失效：helper 已自回退全量重放（含 rehash 兜底），直接服务。
			cursorDebugLine(logPath, outcome, "")
			sessionReplayCacheMissDirty.Add(1)
			obs.reason = replayLoadSaveBump
			obs.detail = "cursor_" + string(outcome)
			return res, resErr
		}
		cursorDebugLine(logPath, outcome, "")
	}
	if info.Size() > sessionReplayCacheEntryMaxBytes {
		// 同图缓存 per-entry 拒收口径：巨日志不入缓存（收益换内存账）。
		obs.reason = replayLoadOther
		obs.detail = "entry_oversize"
		return replayFullAndMaybeSeed(ctx, key, logPath, limits, hasher)
	}
	switch {
	case entry == nil:
		sessionReplayCacheMissNoEntry.Add(1)
		if consumeSessionReplayCacheInvalidationMarker(key) {
			obs.reason = replayLoadInvalidated
		} else {
			obs.reason = replayLoadFirstLoad
		}
	case info.Size() < entry.logSize:
		sessionReplayCacheMissShrunk.Add(1)
		obs.reason = replayLoadVersionChange
		obs.detail = "shrunk"
	case info.Size() == entry.logSize && !info.ModTime().Equal(entry.logModTime):
		// 真变化（同尺寸改写/修复重写）：必须失效重读——拆掉本判定即红。
		sessionReplayCacheMissRewrote.Add(1)
		obs.reason = replayLoadVersionChange
		obs.detail = "rewrote"
	case info.Size() == entry.logSize && info.ModTime().Equal(entry.logModTime):
		// 纯命中：零解码，O(copy) 物化。
		msgs, times := copyTranscript(entry.msgs, entry.times)
		// tl2170: O(1) 摘要恢复（tl2132 R2 的 hasherState 机制接线到本层）。
		// 逐条 addAll 重喂在现场规模转录上每次命中白付 ≈解码同价的固定成本
		// （装机读数命中路径 100~190ms，线B 报告缺口A）。恢复的累积态与全量
		// 重放逐位一致（等价性对偶 session_replay_cache_tl2170_test.go）；
		// 采集缺失（哈希失败/非 marshal 哈希）回退逐条重喂=改动前行为。
		if !hasher.restoreState(entry.hasherState) {
			hasher.addAll(msgs)
		}
		sessionReplayCacheHitsFull.Add(1)
		obs.reason = replayLoadHit
		return sessionEventReplay{
			msgs: msgs, times: times,
			records: entry.records, collectionItems: entry.collectionItems,
			lastRevision: entry.lastRevision, lastGoodEnd: entry.lastGoodEnd,
			size: info.Size(),
		}, nil
	default:
		// 只增长：从缓存断点续放。damaged/错误一律回退全量（语义与全量重放
		// 完全一致；撕尾是暂态，回退只是省不到这一次，不是正确性代价）。
		// tl2170: 前缀摘要同走 O(1) 恢复（命中路径同款机制）；采集缺失回退
		// 逐条预喂=改动前行为。尾部 replace 记录的 rehash 语义不变。
		if !hasher.restoreState(entry.hasherState) {
			hasher.addAll(entry.msgs)
		}
		resumeStart := time.Now()
		res, resErr := replaySessionEventLogResumed(ctx, logPath, entry.lastGoodEnd, sessionEventReplay{
			msgs: entry.msgs, times: entry.times,
			records:         entry.records,
			collectionItems: entry.collectionItems,
			lastRevision:    entry.lastRevision,
			lastGoodEnd:     entry.lastGoodEnd,
		}, limits, hasher)
		if resErr == nil && !res.damaged && !res.recoveredFromReplace && res.records > entry.records {
			// 干净续放成功：re-stat 后更新缓存断点（entry 持有 res 的切片，
			// 返回给调用方前复制私有副本——缓存切片只换不改纪律）。
			if fresh, statErr := os.Stat(logPath); statErr == nil && !fresh.IsDir() {
				// tl2170: capture the extended transcript's digest state so the
				// next hit/resume restores it at O(1) (the tail replay just left
				// the hasher holding exactly the extended accumulation — a tail
				// replace rehashed it, same as the full pass).
				resumedState, _ := hasher.marshalState()
				sessionReplayCacheStore(key, &sessionReplayCacheEntry{
					msgs: res.msgs, times: res.times,
					records: res.records, collectionItems: res.collectionItems,
					lastRevision: res.lastRevision, lastGoodEnd: res.lastGoodEnd,
					logSize: fresh.Size(), logModTime: fresh.ModTime(),
					hasherState: resumedState,
				})
				// tl2171：cursor 与内存缓存 seed/resume 同位发布——干净续放把
				// 断点推进到新边界，磁盘游标顺路跟上（桌面「存后必读」现场
				// 形态下即每 append +1 次 ~300B 原子发布的节奏；仍在读侧，写
				// 路径零触碰）。
				publishSessionEventCursor(ctx, logPath, res, resumedState, sessionTranscriptDigestHex(hasher))
				sessionReplayCacheHitsResumed.Add(1)
				msgs, times := copyTranscript(res.msgs, res.times)
				obs.noteResumed(fresh, entry.lastGoodEnd, resumeStart)
				res.msgs, res.times = msgs, times
				res.size = fresh.Size()
				return res, nil
			}
		}
		// 脏续放/续放后 stat 失败：回退全量重放（hasher rehash 兜底）。tl2676:
		// 走播种式全量——改写形态把旧断点变成新文件记录中部，裸全量不重种
		// 即条目带毒每读全价（现场 128 条 resume_dirty 连环即此）。
		sessionReplayCacheMissDirty.Add(1)
		obs.reason = replayLoadSaveBump
		switch {
		case resErr != nil:
			obs.detail = "resume_err"
		case res.damaged || res.recoveredFromReplace:
			obs.detail = "resume_dirty"
		default:
			obs.detail = "resume_stale" // re-stat 失败或 records 未增长
		}
		full, fullErr := replayFullAndMaybeSeed(ctx, key, logPath, limits, newSessionTranscriptHasher())
		// 无条件 rehash 兜底：错误路径上调用方 hasher 不再被消费（load 链即
		// 刻返回错误），rehash 仅保证不留半截前缀累积状态。
		hasher.rehash(full.msgs)
		return full, fullErr
	}
	// miss（first_load/invalidated/version_change）：全量重放并尝试播种。
	res, err := replayFullAndMaybeSeed(ctx, key, logPath, limits, hasher)
	if obs.reason == replayLoadFirstLoad || obs.reason == replayLoadInvalidated {
		// tl2200 未播种标记：本次全量重放不干净（撕尾/超限打捞/空/报错）→
		// 缓存入不了条目，下一个 load 还是 miss——装机窗反复全价形态的主导
		// 嫌疑（never-seedable 会话），一条 grep 即可定谳。
		if err != nil {
			obs.detail = "not_seeded_err"
		} else if res.damaged || res.recoveredFromReplace || res.records == 0 {
			obs.detail = "not_seeded"
		}
	}
	return res, err
}

// replayFullAndMaybeSeed runs the ordinary full replay and, when it finished
// clean, seeds the cache with its result. Callers get a private copy so the
// cached slices are never aliased by the Session.
func replayFullAndMaybeSeed(ctx context.Context, key, logPath string, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (sessionEventReplay, error) {
	// tl2176 (CodeQL go/path-injection): DotDotCheck-shaped barrier on logPath
	// itself (same recipe as the caller above). A traversal-shaped path gets
	// the plain full replay and skips the seeding tail (os.Stat at 303 +
	// store): the honest replay result is returned untouched, nothing enters
	// the cache under a ".."-shaped path, and every reachable real path is
	// behaviorally unchanged.
	if strings.Contains(logPath, "..") {
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	res, err := replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	if err != nil || res.damaged || res.recoveredFromReplace || res.records == 0 {
		if err != nil {
			sessionReplayCacheMissFullErr.Add(1)
		}
		return res, err
	}
	if info, statErr := os.Stat(logPath); statErr == nil && !info.IsDir() {
		// tl2170: capture the fresh full replay's digest state — the hasher
		// holds exactly the stored transcript's accumulation here (miss paths
		// feed nothing before the replay; internal replace rehashes already
		// folded in), so a hit restores it instead of re-feeding N messages.
		seedState, _ := hasher.marshalState()
		if info.Size() <= sessionReplayCacheEntryMaxBytes {
			sessionReplayCacheStore(key, &sessionReplayCacheEntry{
				msgs: res.msgs, times: res.times,
				records: res.records, collectionItems: res.collectionItems,
				lastRevision: res.lastRevision, lastGoodEnd: res.lastGoodEnd,
				logSize: info.Size(), logModTime: info.ModTime(),
				hasherState: seedState,
			})
			sessionReplayCacheSeeds.Add(1)
			msgs, times := copyTranscript(res.msgs, res.times)
			res.msgs, res.times = msgs, times
		}
		// tl2171：cursor 与内存缓存 seed 同位发布（惰性建索引=首载重放副产品，
		// 零额外解码）。巨日志（超 per-entry 上限不入内存缓存）同样发布——
		// 磁盘游标不占内存预算，恰是重启首载全款最痛的形态。并发顶大形态由
		// 发布侧尾空白守卫拒绝（下一读重试）。
		if res.lastGoodEnd <= info.Size() {
			publishSessionEventCursor(ctx, logPath, res, seedState, sessionTranscriptDigestHex(hasher))
		}
	}
	return res, nil
}
