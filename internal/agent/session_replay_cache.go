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
	sessionReplayCacheMissNoEntry atomic.Uint64 // 无条目（首读）
	sessionReplayCacheMissShrunk  atomic.Uint64 // 真变化：日志缩小（轮转/重写压缩）
	sessionReplayCacheMissRewrote atomic.Uint64 // 真变化：同尺寸 mtime 变（同尺寸改写）
	sessionReplayCacheMissDirty   atomic.Uint64 // 增长续放遇脏尾/错误 → 回退全量
	sessionReplayCacheMissFullErr atomic.Uint64 // 全量重放本身报错（拒付/超限，不入缓存）
)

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
func replaySessionEventLogForRead(ctx context.Context, logPath string, limits sessionReplayLimits, hasher *sessionTranscriptHasher) (sessionEventReplay, error) {
	// tl2176 (CodeQL go/path-injection): DotDotCheck-shaped barrier directly
	// on the logPath flow (tl1999 #342 / tl2021 #348-351 / tl2052 #353-354
	// same recipe). The tl2169 guard below checks the DERIVED cache key,
	// which CodeQL does not treat as severing logPath's taint into the
	// os.Stat sinks downstream (214/261); guarding logPath itself does.
	// Behaviorally a no-op on real paths (absolute, resolution-cleaned
	// upstream): a traversal-shaped log is served by the ordinary full
	// replay — the exact fallback every cache miss already takes — and
	// never seeds or resumes from the cache.
	if strings.Contains(logPath, "..") {
		sessionReplayCacheMissNoEntry.Add(1)
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	key := sessionGraphCacheKey(logPath)
	if !sessionReplayCacheEnabled() || key == "" {
		// 禁用/空键：直连全量重放，不播种不计数——回退语义=改动前行为
		// （零缓存副作用）。
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	// tl2021 同款 DotDot 屏障（CodeQL go/path-injection 形态一致）：".."-形
	// key 不可能有缓存条目（无人播种），走普通 miss=全量重放，行为与旧路径
	// 逐位一致；barrier 只是把这件事对静态扫描显式化。
	if strings.Contains(key, "..") {
		sessionReplayCacheMissNoEntry.Add(1)
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	info, err := os.Stat(logPath)
	if err != nil || info.IsDir() {
		// Let the full replay produce the honest error (missing log etc.).
		sessionReplayCacheMissNoEntry.Add(1)
		return replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
	}
	if info.Size() > sessionReplayCacheEntryMaxBytes {
		// 同图缓存 per-entry 拒收口径：巨日志不入缓存（收益换内存账）。
		return replayFullAndMaybeSeed(ctx, key, logPath, limits, hasher)
	}
	entry := sessionReplayCacheLookup(key)
	switch {
	case entry == nil:
		sessionReplayCacheMissNoEntry.Add(1)
	case info.Size() < entry.logSize:
		sessionReplayCacheMissShrunk.Add(1)
	case info.Size() == entry.logSize && !info.ModTime().Equal(entry.logModTime):
		// 真变化（同尺寸改写/修复重写）：必须失效重读——拆掉本判定即红。
		sessionReplayCacheMissRewrote.Add(1)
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
		slog.Debug("session: load from replay cache",
			"path", key, "messages", len(msgs), "log_bytes", info.Size(), "mode", "hit")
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
				sessionReplayCacheHitsResumed.Add(1)
				msgs, times := copyTranscript(res.msgs, res.times)
				slog.Debug("session: load resumed from replay cache",
					"path", key, "messages", len(msgs),
					"resumed_bytes", fresh.Size()-entry.lastGoodEnd,
					"resumed_ms", time.Since(resumeStart).Milliseconds(), "mode", "resumed")
				res.msgs, res.times = msgs, times
				res.size = fresh.Size()
				return res, nil
			}
		}
		// 脏续放/续放后 stat 失败：回退全量重放。hasher 已预喂前缀，全量
		// 重放内部对 replace 记录 rehash 会重启累积；对无 replace 开头的日志
		// （非典型）显式 rehash 最终结果兜底，保证与单次全量重放逐位一致。
		sessionReplayCacheMissDirty.Add(1)
		full, fullErr := replaySessionEventLogWithContext(ctx, logPath, limits, newSessionTranscriptHasher())
		// 无条件 rehash 兜底：错误路径上调用方 hasher 不再被消费（load 链即
		// 刻返回错误），rehash 仅保证不留半截前缀累积状态。
		hasher.rehash(full.msgs)
		return full, fullErr
	}
	return replayFullAndMaybeSeed(ctx, key, logPath, limits, hasher)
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
	if info, statErr := os.Stat(logPath); statErr == nil && !info.IsDir() && info.Size() <= sessionReplayCacheEntryMaxBytes {
		// tl2170: capture the fresh full replay's digest state — the hasher
		// holds exactly the stored transcript's accumulation here (miss paths
		// feed nothing before the replay; internal replace rehashes already
		// folded in), so a hit restores it instead of re-feeding N messages.
		seedState, _ := hasher.marshalState()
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
	return res, nil
}
