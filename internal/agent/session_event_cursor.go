package agent

// tl2171 读侧流式解码三期：byte-offset 增量投影（cursor 型侧车）。
//
// 任务书：docs/reasonix/tasklist/任务书/tl2171-body.md（方案=评估报告推荐全
// 采纳，用户拍板 20261219）；评估：docs/reasonix/handoff/tl2171-sidecar代价
// 评估-20261219.md。机制对标 Codex thread_history_projection_state（next byte
// offset + next ordinal，断点续放），承载形态按评估 §一.5 收口：JSON 小文件
// 而非 sqlite（我方热读路径已被一期缓存+checkpoint+display index 三层占位，
// sqlite 是第二个解码态真相源=失败模式①）。
//
// 机制（与评估报告逐条对应）：
//   - 惰性建索引=首载重放副产品：发布点与 tl2169 缓存 seed/resume 同位
//     （replayFullAndMaybeSeed 播种成功 / 增长续放成功两处），零额外解码；
//   - 续放语义：进程重启后内存缓存 miss 时查 cursor，锚校验（日志 size+mtime
//     +checkpoint size+mtime，沿 appendSessionDisplayReadModel 的 size+mtime
//     先例与 tl2169「同 size 同 mtime 就地改写不在模型内」同款口径）全过→
//     checkpoint 基态 + replaySessionEventLogResumed 从 next_offset 断点续放
//     （跳过重放前缀）；任一锚失配/文件缺失/形状非法→静默回退全量重放
//     （=改动前行为，正确性永不依赖侧车新鲜度——stale cursor 的最坏后果是
//     miss 一次全款，不是读到错数据）；
//   - 坏行语义：保留我方 damaged→回退全量重放（不照搬 Codex skip，不改损坏
//     可见性）；
//   - 回退三档：删侧车文件（单会话）/ REASONIX_EVENT_LOG_REPLAY_CACHE=0
//     （全局——本机制整个活在 tl2169 读侧收口内，共用其开关）/ 放弃分支
//     （无数据迁移面）。
//
// 锚定与基态（评估 §一.5 留白「cursor 与 checkpoint 基态的对接 schema 属
// 实施件范围」——本文件即该对接的实现，口径钉死如下）：
//   - next_offset = 干净重放边界（JSON 解码器 InputOffset 停在末记录值尾，
//     不含 JSONL 尾行换行——实测 lastGoodEnd = size-1，故 next_offset ∈
//     (0, log_size] 且间隙纯纯空白才发布，见 sessionEventLogTailIsWhitespace），
//     next_ordinal = 干净施加记录数（records 是全量记录计数器，replace 不清
//     零——与全量重放同口径），last_revision/collection_items 同边界簿记；
//   - content_digest = 该边界转录摘要（hex，tl1459F2 身份折口径）。续放正确
//     性由锚校验+同代绑定承载：发布点与 checkpoint 同代，锚全等 ⇒ checkpoint
//     字节 == 发布时字节 ⇒ 其解码基态 == 重放基态（CAS 红线不破——tl2171
//     对偶测试钉摘要逐位一致）；content_digest 同时是对偶测试与未来消费方的
//     一致性校验面；
//   - hasher_state = tl2170 O(1) 摘要恢复态（marshalState 捕获），重启命中
//     路径 restore 免逐条重喂（线B 报告缺口A：逐条重喂与解码同价）；缺省
//     （哈希失败/非 marshal 哈希）回退 addAll=改动前行为。
//
// strict 锚的诚实边界（如实记录）：任何 append 都会同时顶大日志与重写
// checkpoint（anchor rewrite，save.go「keeps the compatibility .jsonl fresh」
// 注释），锚即失配 → 回退全量重放。故 cursor 兑现的场景=「无写入的重启首载」
// （关应用重开/重开 tab/崩溃后即开）——恰是评估 §二.3 指认的「每进程生命周期
// 一次全款」；带写入的间隔由 tl2169 内存缓存承着，重启+已增长=现状全量重放
// （安全回退，代价同改动前）。
//
// times 等价性证明（本路径 base.times=零时刻，与全量重放显示逐位一致）：
// times[] 的全部消费点=SessionUserMessage.At 回退链（session_content.go:104 /
// session_load_cache.go:160），且 m.CreatedAt>0 时覆盖 times。逐类消息：
// ①CreatedAt>0 → At=m.CreatedAt（times 被覆盖，两路一致）；②tl1642 追加记录
// 零值行已被 stamp 成 rec.CreatedAt>0 → 归①；③未 stamp 的追加行
// （rec.CreatedAt 零）→ replay times[i]=零时刻；④replace 折叠行 → replay
// times 全零。③④在 cursor 路径同为零时刻 → At 逐位一致。tl2171 对偶测试钉。
//
// DP-0032 口径：新增文件；JSONL 格式零触碰；既有 sidecar（context.json/
// display-index/meta/CAS ledger）零触碰；唯一数据面登记=删除/换位/归档链
// （store 层同 commit 已进）；写侧（save 路径）零触碰——发布只发生在读侧
// seed/resume 同位点，桌面「保存后必读」的现场形态下游标随 append 刷新
// （评估 <5%/append 预算口径），但不在写路径。

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"time"

	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/store"
)

// SessionEventCursorSchemaVersion is the on-disk schema of the replay cursor
// sidecar. Loaders reject any other version so a future layout change fails
// closed into the full-replay fallback instead of misreading a stale offset
// (the display index's fail-closed discipline).
const SessionEventCursorSchemaVersion = 1

// sessionEventCursor is the on-disk cursor: ~几百字节 JSON（offset+ordinal+
// 锚[+hasher_state]），Codex projection_state 的 JSON 同构最小集。
type sessionEventCursor struct {
	SchemaVersion int `json:"schema_version"`
	// 锚①：事件日志（发布时 size+mtime；消费时逐位全等才续放）。
	LogSize    int64     `json:"log_size"`
	LogModTime time.Time `json:"log_mtime"`
	// 断点：干净重放边界（发布条件保证 next_offset ≤ log_size 且间隙纯空白，
	// 尾行换行不计入边界；仍独立存——语义角色不同：offset 是续放点，
	// size/mtime 是新鲜度锚；Codex 同款双列）。
	NextOffset  int64 `json:"next_offset"`
	NextOrdinal int64 `json:"next_ordinal"`
	// 边界簿记：ledger 位置与集合预算账（续放基态字段，缺失按形状非法弃用）。
	LastRevision    int64 `json:"last_revision"`
	CollectionItems int   `json:"collection_items"`
	// 锚②+一致性：checkpoint 基态文件（发布时 size+mtime）与该边界转录摘要
	// （hex）。checkpoint 是基态唯一现成源（评估 §二.3）。
	CheckpointSize    int64     `json:"checkpoint_size"`
	CheckpointModTime time.Time `json:"checkpoint_mtime"`
	ContentDigest     string    `json:"content_digest"`
	HasherStateB64    string    `json:"hasher_state,omitempty"`
}

// sessionEventCursorPath derives the cursor sidecar path from the event log
// path (the read-side plumbing speaks log paths; store.SessionEventCursor
// speaks transcript paths — the reverse mapping is a suffix trim, the
// established store-side form).
func sessionEventCursorPath(logPath string) string {
	if logPath == "" || !strings.HasSuffix(logPath, store.SessionEventLogSuffix) {
		return ""
	}
	return store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))
}

// sessionEventCursorCheckpointPath derives the checkpoint base path from the
// event log path (same reverse mapping).
func sessionEventCursorCheckpointPath(logPath string) string {
	if logPath == "" || !strings.HasSuffix(logPath, store.SessionEventLogSuffix) {
		return ""
	}
	return strings.TrimSuffix(logPath, store.SessionEventLogSuffix) + store.SessionTranscriptSuffix
}

// sessionTranscriptDigestHex renders the transcript digest a hasher holds.
func sessionTranscriptDigestHex(hasher *sessionTranscriptHasher) string {
	if hasher == nil {
		return ""
	}
	if d, ok := hasher.sum(); ok {
		return hex.EncodeToString(d[:])
	}
	return ""
}

// publishSessionEventCursor captures the clean replay boundary into the cursor
// sidecar (best-effort: any failure logs at Debug and is swallowed — a missed
// publication costs one future miss, never correctness). Callers are the
// tl2169 seed/resume success points only; res must be a clean replay
// (err==nil, !damaged, !recoveredFromReplace, records>0, lastGoodEnd==size).
// hasherState is the already-captured tl2170 digest state (may be nil/empty —
// publish proceeds; consumers fall back to addAll). contentDigest is the hex
// transcript digest at the boundary ("" when the hasher could not produce one).
func publishSessionEventCursor(ctx context.Context, logPath string, res sessionEventReplay, hasherState []byte, contentDigest string) {
	path := sessionEventCursorPath(logPath)
	if path == "" || strings.Contains(path, "..") {
		slog.Debug("cursor: publish skip", "logPath", logPath, "why", "path_guard")
		return
	}
	info, err := os.Stat(logPath)
	if err != nil || info.IsDir() || info.Size() < res.lastGoodEnd {
		// 日志缩到边界之下（轮转/重写形态）：本边界不发布。
		slog.Debug("cursor: publish skip", "logPath", logPath, "why", "log_guard")
		return
	}
	if !sessionEventLogTailIsWhitespace(logPath, res.lastGoodEnd, info.Size()) {
		// 边界之后不是纯空白 = 重放止于半途（并发顶大/撕尾形态）：本边界
		// 不发布，下一次读侧 seed/resume 会带着新边界重试。
		slog.Debug("cursor: publish skip", "logPath", logPath, "why", "tail_guard")
		return
	}
	ckptPath := sessionEventCursorCheckpointPath(logPath)
	ckpt, err := os.Stat(ckptPath)
	if err != nil || ckpt.IsDir() {
		// 无 checkpoint 基态的会话（创建后从未保存）游标无用武之地，不发布。
		slog.Debug("cursor: publish skip", "logPath", logPath, "why", "ckpt_guard", "ckptPath", ckptPath, "statErr", err != nil)
		return
	}
	c := sessionEventCursor{
		SchemaVersion:     SessionEventCursorSchemaVersion,
		LogSize:           info.Size(),
		LogModTime:        info.ModTime(),
		NextOffset:        res.lastGoodEnd,
		NextOrdinal:       int64(res.records),
		LastRevision:      res.lastRevision,
		CollectionItems:   res.collectionItems,
		CheckpointSize:    ckpt.Size(),
		CheckpointModTime: ckpt.ModTime(),
		ContentDigest:     contentDigest,
	}
	if len(hasherState) > 0 {
		c.HasherStateB64 = base64.StdEncoding.EncodeToString(hasherState)
	}
	b, err := marshalJSONIndentContext(ctx, &c)
	if err != nil {
		slog.Debug("cursor: publish marshal failed", "path", path, "err", err.Error())
		return
	}
	b = append(b, '\n')
	if err := atomicWriteFileContext(ctx, path, ".events-cursor.*.tmp", "", b, 0o600, true); err != nil {
		slog.Debug("cursor: publish write failed", "path", path, "err", err.Error())
	}
}

// loadSessionEventCursor reads and shape-checks the cursor. Every refusal is
// an honest miss: the caller falls back to the ordinary full replay.
func loadSessionEventCursor(logPath string) (*sessionEventCursor, error) {
	path := sessionEventCursorPath(logPath)
	if path == "" {
		return nil, fmt.Errorf("cursor: log path is not an event log")
	}
	b, err := fileencoding.ReadFileUTF8(path)
	if err != nil {
		return nil, err
	}
	var c sessionEventCursor
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("decode session event cursor: %w", err)
	}
	if c.SchemaVersion != SessionEventCursorSchemaVersion {
		return nil, fmt.Errorf("unsupported session event cursor schema %d", c.SchemaVersion)
	}
	return &c, nil
}

// sessionEventLogTailIsWhitespace reports whether bytes [from, size) of the
// log are pure ASCII whitespace. The JSON decoder's InputOffset stops at the
// end of the last decoded VALUE, so a newline-terminated JSONL log ends with
// a trailing newline the boundary never counts (measured: lastGoodEnd =
// size-1 on every clean pass). A cursor may therefore publish next_offset <
// log_size as long as the gap is whitespace-only — resuming from that offset
// decodes the whitespace harmlessly into EOF. Anything else after the boundary
// (real records the replay never saw, torn bytes) refuses the publication; the
// next read-side seed/resume re-publishes with the fresh boundary.
func sessionEventLogTailIsWhitespace(logPath string, from, size int64) bool {
	if size <= from {
		return true
	}
	span := size - from
	if span > 4096 {
		return false // 纯空白间隙不该有这么长：按非边界处理
	}
	f, err := os.Open(logPath)
	if err != nil {
		return false
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return false
	}
	buf := make([]byte, span)
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	for _, b := range buf {
		if b != ' ' && b != '\t' && b != '\r' && b != '\n' {
			return false
		}
	}
	return true
}

// sessionEventCursorResumeOutcome labels a cursor miss for the Debug line
// (deliberately outside the tl2200 closed enum — that class describes the
// in-memory cache decision tree; the cursor is a disk pre-layer whose misses
// converge into first_load/invalidated as before).
type sessionEventCursorResumeOutcome string

const (
	cursorMissNoCursor      sessionEventCursorResumeOutcome = "no_cursor"         // 缺失/损坏/schema 未知
	cursorMissAnchorLog     sessionEventCursorResumeOutcome = "anchor_log"        // 日志 size/mtime 失配（含增长/改写）
	cursorMissShape         sessionEventCursorResumeOutcome = "shape"             // offset/ordinal 形状非法
	cursorMissAnchorCkpt    sessionEventCursorResumeOutcome = "anchor_checkpoint" // checkpoint 缺失/size/mtime 失配
	cursorMissCkptDecode    sessionEventCursorResumeOutcome = "checkpoint_decode" // checkpoint 解码失败
	cursorMissNoDigestState sessionEventCursorResumeOutcome = "no_digest_state"   // 无 hasher_state 且逐条重喂失败
	cursorMissResumeDirty   sessionEventCursorResumeOutcome = "resume_dirty"      // 断点续放遇脏/错（damaged 语义不变）
	cursorMissAnchorRaced   sessionEventCursorResumeOutcome = "anchor_raced"      // 续放后复 stat 锚失配
)

// sessionEventCursorResume attempts the cross-restart resume: valid cursor +
// matching anchors → checkpoint base + tail replay from next_offset
// (replay-start offset > 0, prefix decode skipped). Outcomes:
//
//   - HIT: served=true, err=nil — the caller's hasher holds exactly the
//     resumed transcript's digest accumulation (CAS red line: identical to a
//     full replay of the same bytes, pinned by the tl2171 dual-run test);
//   - LATE MISS (after the digest commit: dirty resume, race): the helper
//     itself performs the full-replay fallback with the same rehash discipline
//     as the tl2169 save_bump path and serves it — served=true with the full
//     replay's (possibly erroring) result, so the caller never replays twice;
//   - EARLY MISS (before the digest commit): served=false with a pristine
//     caller hasher — the caller falls through to its ordinary miss path.
//
// seedCache, when non-nil, is invoked on a clean hit within the per-entry byte
// cap to install the in-memory entry (oversize logs still get served but stay
// uncached — memory discipline intact).
func sessionEventCursorResume(
	ctx context.Context,
	logPath string,
	limits sessionReplayLimits,
	hasher *sessionTranscriptHasher,
	seedCache func(res sessionEventReplay, info os.FileInfo),
) (res sessionEventReplay, resErr error, served bool, outcome sessionEventCursorResumeOutcome) {
	c, err := loadSessionEventCursor(logPath)
	if err != nil {
		return sessionEventReplay{}, nil, false, cursorMissNoCursor
	}
	info, err := os.Stat(logPath)
	if err != nil || info.IsDir() || info.Size() != c.LogSize || !info.ModTime().Equal(c.LogModTime) {
		// 增长/改写/轮转：strict 锚失配 → 全量重放（=改动前行为）。诚实边界
		// 见文件头。
		return sessionEventReplay{}, nil, false, cursorMissAnchorLog
	}
	if c.NextOffset <= 0 || c.NextOffset > c.LogSize || c.NextOrdinal <= 0 ||
		c.NextOrdinal > int64(^uint(0)>>1) || c.CollectionItems < 0 {
		return sessionEventReplay{}, nil, false, cursorMissShape
	}
	if !sessionEventLogTailIsWhitespace(logPath, c.NextOffset, c.LogSize) {
		// 边界与锚尺寸之间夹了非空白字节（同 mtime 就地追加的极端形态）：
		// 弃用回全量重放（belt-and-braces，锚已挡住常态）。
		return sessionEventReplay{}, nil, false, cursorMissShape
	}
	ckptPath := sessionEventCursorCheckpointPath(logPath)
	ckpt, err := os.Stat(ckptPath)
	if err != nil || ckpt.IsDir() || ckpt.Size() != c.CheckpointSize || !ckpt.ModTime().Equal(c.CheckpointModTime) {
		return sessionEventReplay{}, nil, false, cursorMissAnchorCkpt
	}
	ckptMsgs, err := decodeSessionJSONLMessagesContext(ctx, ckptPath)
	if err != nil || len(ckptMsgs) == 0 {
		// 空基态同样是形状非法（发布条件 records>0 蕴含非空转录）。
		return sessionEventReplay{}, nil, false, cursorMissCkptDecode
	}
	// 基态 digest：优先 O(1) 恢复（tl2170），缺省逐条重喂（改动前行为）。
	// 此处才触碰调用方 hasher——提交点之后的一切失败走自回退（save_bump 同款
	// 纪律），提交点之前的失败不污染调用方 hasher。
	stateRestored := false
	if len(c.HasherStateB64) > 0 {
		if state, decErr := base64.StdEncoding.DecodeString(c.HasherStateB64); decErr == nil {
			stateRestored = hasher.restoreState(state)
		}
	}
	if !stateRestored {
		fed := true
		for _, m := range ckptMsgs {
			hasher.add(m)
			// hasher 可为 nil（只读调用方传 nil）：只走 nil 安全方法、禁直访字段
			// ——直访 hasher.err 即包165 装机启动必崩的栈顶（tl2171 R1）。
			if hasher.failed() {
				fed = false
				break
			}
		}
		if !fed {
			// hasher 已部分喂入（提交点之后）：自回退重置为干净空态。
			hasher.rehash(nil)
			return sessionEventReplay{}, nil, false, cursorMissNoDigestState
		}
	}
	// tl2383 seam: past the digest commit — the caller's hasher may now hold
	// restored/partial state (what the fail-open boundary must reset).
	sessionReplayCachePanicHookCall("cursor_after_restore")
	base := sessionEventReplay{
		msgs:            ckptMsgs,
		times:           make([]time.Time, len(ckptMsgs)),
		records:         int(c.NextOrdinal),
		collectionItems: c.CollectionItems,
		lastRevision:    c.LastRevision,
		lastGoodEnd:     c.NextOffset,
	}
	res, resErr = replaySessionEventLogResumed(ctx, logPath, c.NextOffset, base, limits, hasher)
	if resErr != nil || res.damaged || res.recoveredFromReplace || res.records <= 0 {
		// 坏行/错误语义与 tl2169 脏续放同款：回退全量重放（damaged 可见性
		// 不变），hasher 以 rehash 兜底。tl2676: 走播种式全量，干净重建即
		// 重种内存缓存，迟失效不留带毒条目。
		full, fullErr := replayFullAndMaybeSeed(ctx, sessionGraphCacheKey(logPath), logPath, limits, newSessionTranscriptHasher())
		hasher.rehash(full.msgs)
		return full, fullErr, true, cursorMissResumeDirty
	}
	fresh, statErr := os.Stat(logPath)
	if statErr != nil || fresh.IsDir() || fresh.Size() != c.LogSize || !fresh.ModTime().Equal(c.LogModTime) {
		// 续放期间日志被动过：走全量重放回退（hasher 已提交，全量重放内部
		// replace 会重启累积，非 replace 开头由 rehash 兜底），绝不以半截锚
		// 入缓存。tl2676: 同走播种式全量。
		full, fullErr := replayFullAndMaybeSeed(ctx, sessionGraphCacheKey(logPath), logPath, limits, newSessionTranscriptHasher())
		hasher.rehash(full.msgs)
		return full, fullErr, true, cursorMissAnchorRaced
	}
	res.size = fresh.Size()
	if seedCache != nil && fresh.Size() <= sessionReplayCacheEntryMaxBytes {
		seedCache(res, fresh)
	}
	return res, nil, true, ""
}

// cursorDebugLine emits the cursor layer's single Debug observation per
// attempt (Info 级保持静默：tl2200 的 `cache: load` 行仍是每次 load 唯一
// Info 观测；cursor 结果经 detail=cursor_* 并入该行，见接线处).
func cursorDebugLine(logPath string, outcome sessionEventCursorResumeOutcome, detail string) {
	attrs := []any{"path", logPath, "outcome", string(outcome)}
	if detail != "" {
		attrs = append(attrs, "detail", detail)
	}
	slog.Debug("cursor: resume attempt", attrs...)
}

// digestHex renders raw digest bytes the way the cursor stores them.
func digestHex(d [sha256.Size]byte) string {
	return hex.EncodeToString(d[:])
}
