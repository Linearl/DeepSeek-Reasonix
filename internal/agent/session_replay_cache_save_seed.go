// tl2676 写侧缓存续体与锁前预热：save 闭环不整体作废读侧重放缓存，大会话
// load 的全量解码不再占用 save-path 锁。现场机制：rewrite 形态 save（appended
// replace / fold rename）改变日志前缀字节，(size,mtime) 模型误判为只增长→续
// 放落入新文件记录中部→save_bump 回退全量且不重播种→条目带毒每读必全价。
// 治本两层：①seedSessionReplayCacheFromReplaceWrite 用写侧已知信息固化条目
// （下一次读纯命中零解码，等价性由 replace 重放语义+CAS digest 闭环既有恒等
// 承载，对偶测试再钉）；②prewarmSessionReplayCacheForLoad 锁前把缓存推到当
// 前态，锁内正式读退化为命中/小 delta 续放。红线：零新 sidecar、不做弱化校验。
package agent

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// sessionReplaySeedShape tells the save-side seeder how the just-landed
// replace record sits in the log, so it can pin the entry's cumulative record
// count exactly (the same number a full replay of the new log would count).
type sessionReplaySeedShape int

const (
	// replaySeedFoldedReplace: the log now holds exactly one replace record
	// (compactSessionEventLog renamed a fresh single-record log into place).
	// A full replay counts records=1 regardless of history.
	replaySeedFoldedReplace sessionReplaySeedShape = iota
	// replaySeedAppendedReplace: the replace record was appended onto the
	// previous bytes (appendSessionReplaceEvent), so a full replay counts
	// previousRecords+1. The seeder takes previousRecords from the in-memory
	// entry only when that entry provably describes the pre-write bytes
	// (logSize equal, boundary at the tail-whitespace gap); otherwise it
	// declines and leaves the heal to the read side (断环层兜底).
	replaySeedAppendedReplace
)

// sessionReplaySeedTailWhitespaceMax bounds the trailing-whitespace gap a
// vouchable entry may carry between its replay boundary and the log size
// (one newline-terminated row); wider means it does not describe that tail.
const sessionReplaySeedTailWhitespaceMax = 2

// seedSessionReplayCacheFromReplaceWrite installs the replay-cache entry for
// logPath directly from a successfully written full-replace record. Best
// effort by contract: every guard failure declines and the next read falls
// back to the ordinary (now self-healing) paths. Callers invoke it right
// after the log write returned nil, inside the save-path lock window.
//
// revision is the Revision stamped into the record (baseRevision+1 by the
// writers); logSizeBefore is the log size observed before the write (the
// appended-replace shape needs it to vouch for the previous entry).
func seedSessionReplayCacheFromReplaceWrite(logPath string, msgs []provider.Message, revision int64, shape sessionReplaySeedShape, logSizeBefore int64) {
	if !sessionReplayCacheEnabled() {
		return
	}
	if logPath == "" || strings.Contains(logPath, "..") {
		return
	}
	if len(msgs) == 0 {
		return
	}
	key := sessionGraphCacheKey(logPath)
	if key == "" || strings.Contains(key, "..") {
		return
	}
	fresh, err := os.Stat(logPath)
	if err != nil || fresh.IsDir() || fresh.Size() > sessionReplayCacheEntryMaxBytes {
		return // per-entry 内存纪律与读侧同口径
	}
	records := 0
	switch shape {
	case replaySeedFoldedReplace:
		records = 1
	case replaySeedAppendedReplace:
		prev := sessionReplayCacheLookup(key)
		if prev == nil || prev.logSize != logSizeBefore ||
			logSizeBefore-prev.lastGoodEnd > sessionReplaySeedTailWhitespaceMax {
			return // 前态不可证：放弃，读侧续放/断环层接管
		}
		records = prev.records + 1
	default:
		return
	}
	if records <= 0 {
		return
	}
	// collectionItems 用与解码同一计数函数对写入字节做 token 预检（零物化、
	// 零漂移）；超限/失败即放弃播种——预算账面宁可缺一条目，不可错一口数。
	limits := limitsForSessionLog(logPath, defaultSessionReplayLimits)
	rawMsgs, marshalErr := json.Marshal(msgs)
	if marshalErr != nil {
		return
	}
	_, collectionItems, preflightErr := preflightSessionEventMessages(
		context.Background(), logPath, rawMsgs, 0, 0, limits)
	if preflightErr != nil {
		return
	}
	// tl2170 摘要态：replace 重放对该记录走 rehash，此处同形采集；采集失败
	// 留空 → 命中/续放回退逐条重喂（改动前行为），绝不带半截态入缓存。
	hasher := newSessionTranscriptHasher()
	hasher.rehash(msgs)
	var hasherState []byte
	if !hasher.failed() {
		hasherState, _ = hasher.marshalState()
	}
	entryMsgs, entryTimes := copyTranscript(msgs, make([]time.Time, len(msgs)))
	sessionReplayCacheStore(key, &sessionReplayCacheEntry{
		msgs:            entryMsgs,
		times:           entryTimes,
		records:         records,
		collectionItems: collectionItems,
		lastRevision:    revision,
		lastGoodEnd:     fresh.Size(),
		logSize:         fresh.Size(),
		logModTime:      fresh.ModTime(),
		hasherState:     hasherState,
	})
	sessionReplayCacheSeedsFromSave.Add(1)
	shapeText := "folded_replace"
	if shape == replaySeedAppendedReplace {
		shapeText = "appended_replace"
	}
	slog.Info("cache: seed from save",
		"path", logPath,
		"log_bytes", fresh.Size(),
		"messages", len(msgs),
		"records", records,
		"collection_items", collectionItems,
		"shape", shapeText)
}

// prewarmSessionReplayCacheForLoad is the tl2676 lock-hold shrink for the
// full-load path: LoadSession holds the save-path mutex across the entire
// transcript decode, so a large session's read queued the same mutex every
// writer needs (field: save waited 6853ms behind holder=load:full). The
// prewarm replays the SAME read path once OUTSIDE the mutex purely to move
// the replay cache to the current log state; the locked pass that follows
// then serves a pure hit (O(copy)) or a small delta resume, and only a
// genuinely raced/uncacheable log still decodes under the lock.
//
// The prewarm is best effort with zero behavioral authority: its result and
// error are discarded, it never touches the graph cache (that layer requires
// the save-path lock), it is silent on the `cache: load` line (mute obs — the
// locked pass still emits exactly one line per load, the tl2200 contract),
// and it does not count into the startup-reads load budget. A torn tail read
// mid-append simply fails to seed; the locked pass re-reads honestly.
func prewarmSessionReplayCacheForLoad(ctx context.Context, sessionPath string) {
	if !sessionReplayCacheEnabled() {
		// tl2169 缓存被禁（=0 时 R2 前缀缓存接管）：预热无缓存可暖，跳过，
		// 否则每次 load 白付一遍无缓存全量重放（R2 增长负载回归实锤）。
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.Contains(sessionPath, "..") {
		return
	}
	logPath := store.SessionEventLog(sessionPath)
	if logPath == "" || strings.Contains(logPath, "..") {
		return
	}
	if info, err := os.Stat(logPath); err != nil || info.IsDir() || info.Size() == 0 {
		return // 非 native 会话没有可预热的重放缓存
	}
	limits := limitsForSessionLog(sessionPath, defaultSessionReplayLimits)
	if _, err := probeSessionEventLogWithLimits(sessionPath, limits); err != nil {
		return // 拒付/未来 schema：锁内读会给出诚实错误，预热不掺和
	}
	var obs sessionReplayCacheLoadObs
	obs.mute = true
	obs.start = time.Now()
	_, _ = replaySessionEventLogReadGuarded(ctx, logPath, limits, newSessionTranscriptHasher(), &obs)
}

// sessionEventRepairTailHealthy reports whether a replay that stopped short
// of the log end only left a pure-whitespace tail (the healthy newline-terminated
// shape; the boundary口径与 cursor 发布一致). tl2676: repairSessionEventLogTail
// used to truncate+re-append '\n' on exactly this healthy shape — zero byte
// change, fresh mtime — flipping the read side's (size,mtime) freshness proof
// into a same-size full replay on every save-probe pass. Whitespace does not
// block future appends (the decoder skips leading whitespace), so there is
// nothing to repair; a >4096-byte gap is refused by the checker itself and
// keeps taking the real preserve+truncate path.
func sessionEventRepairTailHealthy(path string, replay *sessionEventReplay) bool {
	if replay == nil || replay.lastGoodEnd >= replay.size {
		return true
	}
	return sessionEventLogTailIsWhitespace(path, replay.lastGoodEnd, replay.size)
}

// appendSessionReplaceEventSeeded is appendSessionReplaceEvent plus the
// tl2676 save-side cache continuation: a landed full-replace record installs
// the replay-cache entry directly (shape=appended; the seeder declines when
// the previous entry cannot vouch for the pre-write bytes). All rewrite-shaped
// save callers go through this wrapper; the plain writer stays untouched for
// non-save callers (recovery/export) whose next read takes the read-side heal.
func appendSessionReplaceEventSeeded(sessionPath string, msgs []provider.Message, digest [sha256.Size]byte, baseRevision int64, reason string) error {
	logSizeBefore := sessionEventLogSize(sessionPath)
	err := appendSessionReplaceEvent(sessionPath, msgs, digest, baseRevision, reason)
	if err == nil {
		seedSessionReplayCacheFromReplaceWrite(store.SessionEventLog(sessionPath), msgs, baseRevision+1, replaySeedAppendedReplace, logSizeBefore)
	}
	return err
}

// compactSessionEventLogSeeded is compactSessionEventLog plus the tl2676 save
// side cache continuation: the folded single-record log installs the entry
// (shape=folded, records=1 exactly what a full replay counts).
func compactSessionEventLogSeeded(sessionPath string, msgs []provider.Message, digest [sha256.Size]byte, baseRevision int64, reason string) error {
	err := compactSessionEventLog(sessionPath, msgs, digest, baseRevision, reason)
	if err == nil {
		seedSessionReplayCacheFromReplaceWrite(store.SessionEventLog(sessionPath), msgs, baseRevision+1, replaySeedFoldedReplace, 0)
	}
	return err
}
