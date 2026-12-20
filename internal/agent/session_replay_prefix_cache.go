package agent

import (
	"context"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/fileutil"
)

// tl2132 R2: the schema-1 replay prefix cache.
//
// 现场机制（desktop.log 2026-12-11 16:29:32-16:30:49，2650 条 collab 会话）：
// 80 秒内同一会话被 mode=full 加载 45+ 次，每次 transcript_read 440-915ms，
// holder/held_by=load:full 连环互踩 20+ 条（wait_ms 252~1450），save 被挤到
// 秒级等待，用户切 tab 撞上 60s 超时横幅。r1 断掉了 listing 投影的锁内全量
// 解码，但 full load 本身仍是全价：tl1227 读侧单路径化退役了 schema-2 图
// 重放后，load 路径不再产出 sessionEventLogState，P18-R1 的
// cachedSessionLoadResult（图缓存读侧）在主线上永远 miss——每次 LoadSession
// 都是全量 wire 重放。活跃会话的消费者（tab 绑定/ancillary 读/ persist 事件
// 后的目录与搜索索引/恢复路径）各读各的，每读一次付一次 O(N) 解码，并在单
// 把 save-path 互斥锁上串行成锁风暴。
//
// 本缓存放的是 wire 重放的前缀：{lastGoodEnd 记录边界, msgs, times,
// collectionItems, records, lastRevision}。命中条件是文件只长了（append 型
// 增长），此时只重放 [lastGoodEnd, size) 的尾部（replaySessionEventLogTail
// WithContext）并物化合并结果——重复 load 从 O(全量) 收敛为 O(增量)+
// O(消息条数) 的浅拷贝。缩文件（重写/轮转）一律 miss 走全量重放自愈；
// 尾部撞上撕裂行返回带 damaged 的有效前缀（与全量重放同语义），但损坏的
// 扩展不回存——下一次 save 的 rewrite-and-compact 换代后自然全量重放。
//
// 防篡改强度与全量重放一致：不新增「偏移可信」假设，链校验
// （append 的 MessageIndex 必须等于前缀条数）在接缝处照常生效。消息载荷
// 按仓内惯例浅共享（Session.Snapshot 同款），缓存主本与每次返回各持独立
// 数组（cloneSessionEventReplay），双方互不踩对方的后备数组。
//
// 内存纪律沿用 task 499 的 byte 上界配置（同一组 clamp helper）：字节记账
// 用重放到的日志字节数（与图缓存同款保守代理），超单条上界的会话不入场，
// 超总上界 LRU 逐出——逐出只是回到全量重放，从不错。
//
// 回退：REASONIX_REPLAY_PREFIX_CACHE=0 恢复每次全量重放的原行为。

const sessionReplayPrefixCacheCapacity = 4

var (
	sessionReplayPrefixCacheMu   sync.Mutex
	sessionReplayPrefixCache     = map[string]*sessionReplayPrefixEntry{}
	sessionReplayPrefixCacheByID int
	sessionReplayPrefixBytes     int64

	replayPrefixHits      atomic.Uint64
	replayPrefixMisses    atomic.Uint64
	replayPrefixExtends   atomic.Uint64
	replayPrefixPuts      atomic.Uint64
	replayPrefixEvictions atomic.Uint64
	replayPrefixRefusals  atomic.Uint64
)

// SessionReplayPrefixCacheEnabled reports the tl2132 R2 gate. Default on;
// REASONIX_REPLAY_PREFIX_CACHE=0 restores the always-full-replay load path.
func SessionReplayPrefixCacheEnabled() bool {
	return os.Getenv("REASONIX_REPLAY_PREFIX_CACHE") != "0"
}

// sessionReplayPrefixCacheReadable reports whether this layer's READ path may
// serve at the loadSessionTranscriptMode dispatcher. Since the tl2156 merge
// the tl2169 replay cache is the default service tier and this layer is its
// disabled-state fallback tier: the read gate only opens when tl2169 is off
// (env=0). tl2170 写读一致化：the session_load.go Put site gates its seeding
// with this SAME predicate (one decision, two sites — the pre-tl2170 shape
// was a closed read gate next to an unconditional Put, i.e. a dead-layer
// clone paid on every load; 失败模式①双真相源 的缓存版). Gate closed means
// zero writes, zero reads, zero cost; gate open keeps the write/read pairing
// the tl2132r2 test face pins.
func sessionReplayPrefixCacheReadable() bool {
	return !sessionReplayCacheEnabled() && SessionReplayPrefixCacheEnabled()
}

// SessionReplayPrefixCacheStats returns the cache counters so on-device
// readings can prove the fast path fired instead of inferring it.
func SessionReplayPrefixCacheStats() (hits, misses, extends, puts, evictions, refusals uint64) {
	return replayPrefixHits.Load(), replayPrefixMisses.Load(), replayPrefixExtends.Load(),
		replayPrefixPuts.Load(), replayPrefixEvictions.Load(), replayPrefixRefusals.Load()
}

// sessionReplayPrefixHeadBytes is the identity probe of the log's first
// record, captured at Put and re-read at Get. A rewrite that lands at or
// above the cached byte boundary with a different first record (compact,
// rotation, external edit) fails this probe and takes the honest miss — one
// 128-byte ReadAt, the same trust level the full replay's own decode would
// establish, minus the O(N) price.
const sessionReplayPrefixHeadBytes = 128

type sessionReplayPrefixEntry struct {
	replay      sessionEventReplay
	lastGoodEnd int64
	head        []byte
	modTime     time.Time
	lastUsed    time.Time
	approxBytes int64
	// hasherState is the running transcript-digest state captured after the
	// prefix (or the extended transcript) was hashed — the serve path
	// resumes it instead of re-hashing every message per load (tl2132 R2).
	hasherState []byte
}

func sessionReplayPrefixCacheGet(logPath string) *sessionReplayPrefixEntry {
	key := sessionGraphCacheKey(logPath)
	if key == "" {
		return nil
	}
	sessionReplayPrefixCacheMu.Lock()
	defer sessionReplayPrefixCacheMu.Unlock()
	entry, ok := sessionReplayPrefixCache[key]
	if !ok || entry == nil {
		replayPrefixMisses.Add(1)
		return nil
	}
	entry.lastUsed = time.Now()
	replayPrefixHits.Add(1)
	return entry
}

func sessionReplayPrefixCachePut(logPath string, replay sessionEventReplay, hasher *sessionTranscriptHasher) {
	if !SessionReplayPrefixCacheEnabled() {
		return
	}
	// tl2176 (CodeQL go/path-injection): DotDotCheck-shaped barrier directly
	// on the logPath flow (tl1999 #342 / tl2021 #348-351 / tl2052 #353-354
	// same recipe) ahead of the os.Stat/head-probe sinks below. A refusal is
	// the honest "not cached" outcome — the next load replays fully — so the
	// guard is behaviorally a no-op on real paths (absolute, cleaned
	// upstream) and a safe no-store on traversal-shaped ones.
	if strings.Contains(logPath, "..") {
		replayPrefixRefusals.Add(1)
		return
	}
	if replay.damaged || replay.lastGoodEnd <= 0 || len(replay.msgs) == 0 {
		return
	}
	key := sessionGraphCacheKey(logPath)
	if key == "" {
		return
	}
	size := replay.lastGoodEnd
	if entryMax := currentSessionGraphCacheEntryMaxBytes(); size > entryMax {
		replayPrefixRefusals.Add(1)
		return
	}
	info, err := os.Stat(logPath)
	if err != nil {
		replayPrefixRefusals.Add(1)
		return
	}
	head := make([]byte, min(int64(sessionReplayPrefixHeadBytes), size))
	if n, readErr := readSessionEventLogBytesAt(logPath, head); readErr != nil || int64(n) < int64(len(head)) {
		replayPrefixRefusals.Add(1)
		return
	}
	sessionReplayPrefixCacheMu.Lock()
	defer sessionReplayPrefixCacheMu.Unlock()
	if old, ok := sessionReplayPrefixCache[key]; ok && old != nil {
		sessionReplayPrefixBytes -= old.approxBytes
	} else {
		sessionReplayPrefixCacheByID++
	}
	state, _ := hasher.marshalState()
	sessionReplayPrefixCache[key] = &sessionReplayPrefixEntry{
		replay:      cloneSessionEventReplay(replay),
		lastGoodEnd: replay.lastGoodEnd,
		head:        head,
		modTime:     info.ModTime(),
		lastUsed:    time.Now(),
		approxBytes: size,
		hasherState: state,
	}
	sessionReplayPrefixBytes += size
	sessionReplayPrefixEvictOverbudgetLocked(key)
	replayPrefixPuts.Add(1)
}

// sessionReplayPrefixCacheDrop forgets one log's entry (generation-style
// invalidation: shrink, rotate, heal). Missing entries are a no-op.
func sessionReplayPrefixCacheDrop(logPath string) {
	key := sessionGraphCacheKey(logPath)
	if key == "" {
		return
	}
	sessionReplayPrefixCacheMu.Lock()
	defer sessionReplayPrefixCacheMu.Unlock()
	if entry, ok := sessionReplayPrefixCache[key]; ok && entry != nil {
		sessionReplayPrefixBytes -= entry.approxBytes
		delete(sessionReplayPrefixCache, key)
	}
}

func sessionReplayPrefixEvictOverbudgetLocked(justPut string) {
	maxBytes := currentSessionGraphCacheMaxBytes()
	for len(sessionReplayPrefixCache) > sessionReplayPrefixCacheCapacity ||
		(sessionReplayPrefixBytes > maxBytes && len(sessionReplayPrefixCache) > 1) {
		oldestKey := ""
		var oldestUsed time.Time
		for key, entry := range sessionReplayPrefixCache {
			if key == justPut && len(sessionReplayPrefixCache) > 1 {
				continue
			}
			if oldestKey == "" || entry.lastUsed.Before(oldestUsed) ||
				(entry.lastUsed.Equal(oldestUsed) && key < oldestKey) {
				oldestKey, oldestUsed = key, entry.lastUsed
			}
		}
		if oldestKey == "" {
			break
		}
		if entry := sessionReplayPrefixCache[oldestKey]; entry != nil {
			sessionReplayPrefixBytes -= entry.approxBytes
		}
		delete(sessionReplayPrefixCache, oldestKey)
		replayPrefixEvictions.Add(1)
	}
}

// sessionReplayPrefixHeadMatches re-reads the identity probe and compares it
// with the entry's captured head bytes. Read failures take the honest miss.
func sessionReplayPrefixHeadMatches(logPath string, head []byte) bool {
	if len(head) == 0 {
		return false
	}
	got := make([]byte, len(head))
	n, err := readSessionEventLogBytesAt(logPath, got)
	if err != nil || n != len(head) {
		return false
	}
	return string(got) == string(head)
}

// cachedSessionReplayResult serves the native replay from the prefix cache:
// byte-stable logs materialize straight from the cached prefix; append-grown
// logs replay only [lastGoodEnd, size). The caller must hold the save-path
// lock for the session (LoadSession already does), the same hold the load
// window always had — the tail replay reads the file the save path writes.
// ok=false means "fall through to the ordinary full replay": every guard
// failure is a normal miss, never an error.
func cachedSessionReplayResult(ctx context.Context, sessionPath, logPath string, hasher *sessionTranscriptHasher) (out sessionLoadResult, ok bool) {
	// tl2383 fail-open boundary: same "work-only" contract as the replay cache,
	// so a panic degrades to the ordinary miss (zero result, ok=false).
	defer func() {
		if r := recover(); r != nil {
			if ci, ok := r.(fileutil.CrashInjection); ok {
				panic(ci.Inner) // 崩溃注入 ≠ 缓存缺陷：穿透 fail-open（durability 通道）
			}
			sessionReplayCacheFailOpen("prefix_cache_read", logPath, hasher, r)
		}
	}()
	if !SessionReplayPrefixCacheEnabled() || logPath == "" || sessionPath == "" {
		return sessionLoadResult{}, false
	}
	// tl2176 (CodeQL go/path-injection): DotDotCheck-shaped barrier directly
	// on the logPath flow (tl1999 #342 / tl2021 #348-351 / tl2052 #353-354
	// same recipe) ahead of the os.Stat / head-probe / tail-replay sinks
	// below. ok=false is the ordinary miss — the caller falls through to the
	// full replay — so the guard is behaviorally a no-op on real paths and
	// the safe fallback on traversal-shaped ones; it runs before the lookup,
	// so it never drops a legitimately cached entry.
	if strings.Contains(logPath, "..") {
		return sessionLoadResult{}, false
	}
	entry := sessionReplayPrefixCacheGet(logPath)
	if entry == nil {
		return sessionLoadResult{}, false
	}
	info, err := os.Stat(logPath)
	if err != nil || info.IsDir() {
		// The log vanished or turned unreadable: drop the entry and let the
		// full replay surface the real error.
		sessionReplayPrefixCacheDrop(logPath)
		return sessionLoadResult{}, false
	}
	if info.Size() < entry.lastGoodEnd {
		// Shrink: rotation/rewrite-compact replaced the bytes under us.
		sessionReplayPrefixCacheDrop(logPath)
		return sessionLoadResult{}, false
	}
	if info.Size() > entry.lastGoodEnd {
		// Append growth — the live-writer shape from the tl2132 R2 field
		// reading. Replay only the tail onto a clone of the prefix. The
		// hasher must see the WHOLE transcript in message order (the full
		// replay hashes every record it applies): feed the prefix first, the
		// tail replay appends the rest — a replace inside the tail rehashes
		// and replaces the accumulated state exactly like the full pass.
		if !sessionReplayPrefixHeadMatches(logPath, entry.head) {
			// The bytes grew but the head record changed: a rewrite posing as
			// growth (compact/rotation/external edit). Honest miss.
			sessionReplayPrefixCacheDrop(logPath)
			return sessionLoadResult{}, false
		}
		if !hasher.restoreState(entry.hasherState) {
			// State capture unavailable (non-marshalable hash or a failed
			// capture): re-hash the prefix, the exact full-replay behavior.
			hasher.addAll(entry.replay.msgs)
		}
		sessionReplayCachePanicHookCall("prefix_after_hasher") // tl2383 seam
		res, err := replaySessionEventLogTailWithContext(ctx, logPath, entry.lastGoodEnd, entry.replay, defaultSessionReplayLimits, hasher)
		if err != nil {
			// Hard tail error (limit trip, IO): miss into the full replay,
			// which owns the salvage semantics.
			replayPrefixMisses.Add(1)
			return sessionLoadResult{}, false
		}
		// The drift verdict runs on the extended replay exactly like the full
		// path's — same experimental gate, same inputs, same semantics.
		if res.damaged {
			// tl2132 R2 返修（包148 甄别实锤）：damaged 扩展必须 miss 回全量，
			// 不能服务「陈旧前缀+damaged」。反例形态=consolidate promote：同首
			// 消息的更长 replace 重写让文件变大、head 128B 指纹相同、尾部从旧
			// 记录边界起解码必残缺——此时陈旧前缀是错转录，只有全量重放才给
			// 诚实的新内容。代价=真撕裂尾窗口（写方正在 append 的微秒窗）退化
			// 为一次全量重放，结果语义与修前逐字节一致；heal 后自然回到增量。
			sessionReplayPrefixCacheDrop(logPath)
			replayPrefixMisses.Add(1)
			return sessionLoadResult{}, false
		}
		drift := detectSessionCheckpointDrift(ctx, sessionPath, logPath, res)
		replayPrefixExtends.Add(1)
		// Publish the extended prefix for the next load. res is this call's
		// own working copy (the tail replay cloned the base), so handing it
		// out shares nothing with the cache master that Put clones. The
		// hasher now holds the extended transcript's digest state.
		sessionReplayPrefixCachePut(logPath, res, hasher)
		return sessionLoadResult{
			msgs:            res.msgs,
			times:           res.times,
			fromEvents:      true,
			damaged:         res.damaged,
			checkpointDrift: drift,
		}, true
	}
	// Byte-stable: serve a fresh copy of the cached prefix — the cache
	// master and the returned transcript keep independent arrays. The mtime
	// guard catches a same-size content swap the size checks cannot see; a
	// metadata-only touch takes the honest miss into the full replay.
	if !info.ModTime().Equal(entry.modTime) || !sessionReplayPrefixHeadMatches(logPath, entry.head) {
		sessionReplayPrefixCacheDrop(logPath)
		return sessionLoadResult{}, false
	}
	// The hasher resumes the captured digest state — the same accumulation
	// the full replay would have produced, at O(1) per load.
	if !hasher.restoreState(entry.hasherState) {
		hasher.addAll(entry.replay.msgs)
	}
	sessionReplayCachePanicHookCall("prefix_after_hasher") // tl2383 seam
	served := cloneSessionEventReplay(entry.replay)
	// The drift verdict runs here too — same gate, same inputs as the full
	// path, so downstream consumers cannot tell the two apart.
	drift := detectSessionCheckpointDrift(ctx, sessionPath, logPath, entry.replay)
	return sessionLoadResult{
		msgs:            served.msgs,
		times:           served.times,
		fromEvents:      true,
		damaged:         served.damaged,
		checkpointDrift: drift,
	}, true
}
