package agent

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"log/slog"
	"reflect"
	"sync/atomic"
	"time"

	"reasonix/internal/provider"
)

// tl2616 写侧追加复用（tl2600 调研报告 §3 步骤 3）。
//
// 调研实锤：允许改写的保存（SaveRewrite / 冲突升级 / 恢复整合）在尾 CAS 捷径
// 里于任何前缀比较之前就选定整份 replace，把旧消息连同一批内嵌图整轮重带——
// 抽样里 9 条「旧消息对象全部一致、仅在尾部增加消息」的 replace 记录累计
// 33.8MB，新增载荷只有约 41KB（约 811 倍）。
//
// 本文件的职责边界：
//   - ownedRewriteAppendCandidate：放宽口径的廉价预筛（决策「要不要多付一次
//     全量读盘」），只做准入，不做裁决；
//   - ownedRewriteAppendReuseEligible：权威的严格一致判定（决策「能不能真的
//     落一条 append 记录」），对刚读出的磁盘转写逐字段比较，并计时计数。
//
// 严格口径是硬约束：转写身份（messageForSessionIdentity）刻意折叠 ID 与
// CreatedAt，放宽比较（messagesEqualForStorage）看不见「只改编号/时间」；
// 而 append 记录重放时原样保留磁盘前缀，旧消息一旦有任何字段不同，重放结果
// 就与内存分叉。「错误允许改写后把旧消息改动当作新增」是必须失败的反例。
// 任何不确定（前缀不一致、尾部缺编号或缺时间、编码失败）都回落原 replace
// 写法——行为与改动前完全一致。

// sessionOwnedAppendReuse* 是复用判定的过程计数（旁路统计的生产化延续）：
// 扫描次数、授予次数与授予的追加字节、回落次数。测试直接读取，运维从
// structured log 读取同一组数字。
var (
	sessionOwnedAppendReuseScans    atomic.Int64
	sessionOwnedAppendReuseGrants   atomic.Int64
	sessionOwnedAppendReuseBytes    atomic.Int64
	sessionOwnedAppendReuseDeclines atomic.Int64
)

// ownedRewriteAppendCandidate reports whether a rewrite-mode save looks like a
// pure tail addition against the persisted view, so the full disk classifier
// must decide the write shape instead of the tail-CAS rewrite shortcut.
//
// The check is deliberately relaxed and cheap. Transcript identity folds the
// writer numbering and per-message times, so a save admitted here is only a
// candidate — the authoritative strict comparison runs against the freshly
// loaded disk transcript inside checkSnapshotWrite. False negatives are
// impossible: the relaxed prefix admits a superset of the strict shape, so a
// save declined here is a genuine rewrite whose prefix scan fails early and
// keeps the original shortcut (and its zero extra read cost).
func (s *Session) ownedRewriteAppendCandidate(path string, next []provider.Message, nextDigest [sha256.Size]byte) bool {
	state := s.persistState(path)
	// Unchanged content: the tail CAS owns the no-op decision exactly as
	// before; an append record would carry nothing.
	if !state.ok || state.digest == nextDigest {
		return false
	}
	s.mu.RLock()
	persisted := s.persistedMessages
	s.mu.RUnlock()
	// messagesHavePrefix short-circuits at the first difference, so genuine
	// rewrites — the shape this gate exists to keep cheap — pay a near-constant
	// scan. A strict superset (rewind/no-op/empty baseline) never qualifies.
	return len(persisted) > 0 && len(next) > len(persisted) && messagesHavePrefix(next, persisted)
}

// ownedRewriteAppendReuseEligible decides whether an owned rewrite may reuse
// the append event. next is the pending snapshot and existing the freshly
// loaded disk transcript; the scan runs inside the save-path lock and is
// timed, counted and logged — the 前缀扫描计时 requirement of the 调研报告.
// Every decline reason names the exact gate so a regression triage starts from
// one log line.
func ownedRewriteAppendReuseEligible(path string, next, existing []provider.Message) bool {
	start := time.Now()
	sessionOwnedAppendReuseScans.Add(1)
	ok, reason, tailBytes := ownedRewriteAppendReuseScan(next, existing)
	fields := []any{
		"path", canonicalSessionSavePath(path),
		"scan_ms", time.Since(start).Milliseconds(),
		"persisted_msgs", len(existing),
	}
	if ok {
		sessionOwnedAppendReuseGrants.Add(1)
		sessionOwnedAppendReuseBytes.Add(tailBytes)
		fields = append(fields, "append_msgs", len(next)-len(existing), "append_bytes", tailBytes)
		slog.Info("session: owned rewrite reuses append event", fields...)
	} else {
		sessionOwnedAppendReuseDeclines.Add(1)
		fields = append(fields, "reason", reason)
		slog.Info("session: owned rewrite keeps replace event", fields...)
	}
	return ok
}

// ownedRewriteAppendReuseScan is the strict shape check itself. ok grants the
// append; reason is a stable decline tag; tailBytes is the encoded append
// payload the append branch will carry (the byte side of the 旁路统计).
func ownedRewriteAppendReuseScan(next, existing []provider.Message) (ok bool, reason string, tailBytes int64) {
	if len(existing) == 0 || len(next) <= len(existing) {
		return false, "shape", 0
	}
	// Full-field comparison of the stored prefix: numbering, times, content,
	// raw content, images, tool calls, tool state, diagnostics — every field
	// the identity fold hides included. One different field is a genuine
	// history rewrite.
	for i := range existing {
		if !messagesFullyIdentical(next[i], existing[i]) {
			return false, "prefix", 0
		}
	}
	tail := next[len(existing):]
	for i := range tail {
		// Append replay fills a missing per-message time from the record's wall
		// clock, and the random-read model and user-history sidecars key
		// user-visible rows on both fields. A tail lacking either cannot
		// round-trip identically, so it keeps the replace write.
		if tail[i].CreatedAt <= 0 {
			return false, "tail-time", 0
		}
		if tail[i].ID == "" {
			return false, "tail-id", 0
		}
		b, err := json.Marshal(tail[i])
		if err != nil {
			return false, "tail-encoding", 0
		}
		tailBytes += int64(len(b)) + 1
	}
	return true, "", tailBytes
}

// messagesFullyIdentical compares two messages over every field, including
// the writer numbering (ID) and per-message CreatedAt that transcript identity
// (messageForSessionIdentity) deliberately folds away. It is the strict twin
// of messagesEqualForStorage with the same DeepEqual fast path — structurally
// identical messages skip serialization, and the fallback marshal comparison
// distinguishes nil from empty slices exactly like the JSON encoders do.
func messagesFullyIdentical(a, b provider.Message) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	ab, err := json.Marshal(a)
	if err != nil {
		return false
	}
	bb, err := json.Marshal(b)
	if err != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}
