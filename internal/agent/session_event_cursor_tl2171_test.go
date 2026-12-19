package agent

// tl2171 读侧流式解码三期（byte-offset 增量投影 cursor 型侧车）验收测试面。
//
// 任务书验收五条的对偶落点（本文件承载 ①②④；③评估先于代码已闭合随交付
// 回执引用；⑤包级测试+三 GOOS 构建在交付流程）：
//
//   ①断点续放实证：TestTL2171CursorServesRestartHitFromOffset（端到端：
//     重启形态下从 cursor 断点续放、重放起点 offset>0、不全量重放）+
//     TestTL2171ResumeHelperBaseIsCheckpointMarker（机制直证：续放基态来自
//     checkpoint 而非日志前缀解码——marker 法让数据流可见）。
//   ②投影与 canonical 一致性（CAS 红线）：TestTL2171CursorServesRestartHit…内
//     双跑对偶（msgs JSON 逐字节 + 转录摘要逐位一致；load 出的 hasher 累积
//     == 全量重放累积，持久化基线/CAS 连续性不破）。
//   ④破坏即红对偶（任务书四场景）：缺失/损坏（截断+字节翻转+offset 越界）/
//     脏尾/跨机错位——四形态全部静默回退全量重放且结果逐字节正确；
//     damaged 语义不变（脏尾场景 damaged=true 与改动前一致）。
//
// 偶发口径：本面全部为稳定复现类（锚校验/文件形态确定性构造），按
// 20261216 用户拍板 ×1 即可，无 ×3 项。

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2171Stats snapshots the replay-cache counters plus the tl2171 disk-cursor
// counter for delta assertions (counters are global; every assertion here is
// before/after).
type tl2171Stats struct {
	tl2169ReplayStats
	cursorHits uint64
}

func tl2171StatsNow() tl2171Stats {
	return tl2171Stats{tl2169ReplayStatsNow(), SessionReplayCursorHits()}
}

func (a tl2171Stats) sub(b tl2171Stats) tl2171Stats {
	return tl2171Stats{a.tl2169ReplayStats.sub(b.tl2169ReplayStats), a.cursorHits - b.cursorHits}
}

// tl2171WriteCheckpoint persists the checkpoint base exactly the way the
// production save path does (writeSessionMessages: one provider.Message per
// line, atomic publish). The cursor's checkpoint anchors bind to whatever this
// leaves on disk.
func tl2171WriteCheckpoint(t testing.TB, sessionPath string, msgs []provider.Message) {
	t.Helper()
	if err := writeSessionMessages(sessionPath, msgs); err != nil {
		t.Fatalf("write checkpoint fixture: %v", err)
	}
}

// tl2171ReadCursor loads the on-disk cursor for assertions.
func tl2171ReadCursor(t testing.TB, logPath string) sessionEventCursor {
	t.Helper()
	raw, err := os.ReadFile(store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix)))
	if err != nil {
		t.Fatalf("read cursor sidecar: %v", err)
	}
	var c sessionEventCursor
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("decode cursor sidecar: %v", err)
	}
	return c
}

// tl2171RequireSameMsgsAndDigest asserts the CAS-red-line half of transcript
// equivalence: message bytes (JSON) and the transcript digest are bit-identical
// between two loads. times are deliberately NOT compared byte-wise here — the
// cursor resume's zero-times base is display-equivalent (proof in
// session_event_cursor.go header), pinned separately by
// TestTL2171CursorResumeDisplayAtEquivalent.
func tl2171RequireSameMsgsAndDigest(t testing.TB, got, want sessionLoadResult, label string) {
	t.Helper()
	gotJSON, err := json.Marshal(got.msgs)
	if err != nil {
		t.Fatalf("%s: marshal got msgs: %v", label, err)
	}
	wantJSON, err := json.Marshal(want.msgs)
	if err != nil {
		t.Fatalf("%s: marshal want msgs: %v", label, err)
	}
	if !bytesEqual(gotJSON, wantJSON) {
		t.Fatalf("%s: transcript bytes diverge (got %d msgs/%d bytes, want %d msgs/%d bytes)",
			label, len(got.msgs), len(gotJSON), len(want.msgs), len(wantJSON))
	}
	gotDigest, gotErr := digestSessionMessages(got.msgs)
	wantDigest, wantErr := digestSessionMessages(want.msgs)
	if (gotErr == nil) != (wantErr == nil) {
		t.Fatalf("%s: digest error diverge: got %v want %v", label, gotErr, wantErr)
	}
	if gotErr == nil && !bytesEqual(gotDigest[:], wantDigest[:]) {
		t.Fatalf("%s: transcript digest diverge (CAS red line)", label)
	}
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestTL2171CursorServesRestartHitFromOffset is acceptance ①+②: seed →
// checkpoint on disk → reseed (publishes the cursor) → simulated restart
// (in-memory invalidate) → the next load is served by the cursor from
// next_offset>0 without a full replay, byte-identical to the full replay
// (msgs JSON + digest), and hands the in-memory cache a seeded entry so the
// following load is an ordinary hit (cursor is a bridge, not a steady cache).
func TestTL2171CursorServesRestartHitFromOffset(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 50, 10, 256)
	logPath := store.SessionEventLog(sessionPath)

	// load #1：首载全量重放（无 checkpoint → 不发布游标——无基态无用武之地）。
	first, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load #1: %v", err)
	}
	if _, statErr := os.Stat(store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))); !os.IsNotExist(statErr) {
		t.Fatalf("cursor must not be published without a checkpoint base (stat err=%v)", statErr)
	}

	// checkpoint 基态落盘（生产写函数，格式与真实 save 逐字节同款）。
	tl2171WriteCheckpoint(t, sessionPath, first.msgs)

	// load #2：重启形态 #1（内存缓存失效、无游标）→ 全量重放重播种 + 游标发布
	// （惰性建索引=首载重放副产品）。
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	second, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load #2: %v", err)
	}
	cursorPath := store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))
	if _, statErr := os.Stat(cursorPath); statErr != nil {
		t.Fatalf("seed load with checkpoint base must publish the cursor: %v", statErr)
	}
	cursor := tl2171ReadCursor(t, logPath)
	// 边界口径：JSON 解码器 InputOffset 停在末记录值尾，不含 JSONL 尾行换行
	// ——合法边界=next_offset ∈ (0, log_size] 且间隙纯空白（发布侧已保证）。
	if cursor.NextOffset <= 0 || cursor.NextOffset > cursor.LogSize || cursor.LogSize-cursor.NextOffset > 2 {
		t.Fatalf("published cursor boundary invalid: next_offset=%d log_size=%d", cursor.NextOffset, cursor.LogSize)
	}
	// records 是记录计数器（消息数≠记录数）：fixture=1 条 replace（装 50 条
	// 消息）+ 10 条单消息 append = 11 条记录。
	if cursor.NextOrdinal != 11 {
		t.Fatalf("published cursor ordinal=%d, want 11", cursor.NextOrdinal)
	}

	// load #3：重启形态 #2（内存缓存失效、游标在）→ 断点续放命中。
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	statsBefore := tl2171StatsNow()
	buf := tl2200Capture(t)
	hasher := newSessionTranscriptHasher()
	resumed, err := tl2169DecodeTranscript(t, sessionPath, hasher)
	if err != nil {
		t.Fatalf("load #3 (cursor resume): %v", err)
	}
	d := tl2171StatsNow().sub(statsBefore)
	if d.cursorHits != 1 || d.seeds != 0 || d.missNoEntry != 0 || d.hitsFull != 0 {
		t.Fatalf("cursor-hit counter shape: %+v (want exactly one cursorHit, no seed, no in-memory miss/hit)", d)
	}
	// 验收①直证：重放起点 offset>0——断点边界即游标 offset，前缀未重放
	//（计数器形状上 seeds/miss 皆零，唯一通路是 resume 分支）。
	if cursor.NextOffset <= 0 {
		t.Fatalf("resume start offset must be >0, got %d", cursor.NextOffset)
	}
	// 验收②直证：与全量重放逐字节一致（msgs JSON + 转录摘要；CAS 红线）。
	tl2171RequireSameMsgsAndDigest(t, resumed, second, "cursor resume vs full replay")
	// load 出的 hasher 累积 == 全量重放累积（持久化基线连续性）。
	resumedDigest, ok := hasher.sum()
	fullDigest, fullErr := digestSessionMessages(second.msgs)
	if !ok || fullErr != nil || !bytesEqual(resumedDigest[:], fullDigest[:]) {
		t.Fatalf("load hasher accumulation diverges from full replay digest (CAS baseline)")
	}
	// 观测面：`cache: load` 行 mode=hit reason=hit detail=cursor_disk（tl2200
	// 封闭枚举不扩，磁盘层以 detail 区分）。
	ln := tl2200RequireOneLine(t, buf, logPath, "hit", "hit")
	if !strings.Contains(ln, "cursor_disk") {
		t.Fatalf("cursor-hit observation line missing cursor_disk detail: %s", ln)
	}

	// load #4：游标命中已顺路播种内存缓存 → 普通内存命中（游标是桥不是稳态）。
	statsBefore = tl2171StatsNow()
	buf = tl2200Capture(t)
	after, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load #4: %v", err)
	}
	d = tl2171StatsNow().sub(statsBefore)
	if d.hitsFull != 1 || d.cursorHits != 0 {
		t.Fatalf("post-resume load must be an ordinary in-memory hit: %+v", d)
	}
	ln = tl2200RequireOneLine(t, buf, logPath, "hit", "hit")
	if strings.Contains(ln, "cursor_disk") {
		t.Fatalf("in-memory hit must not carry the cursor detail: %s", ln)
	}
	tl2171RequireSameMsgsAndDigest(t, after, second, "in-memory hit after resume")
}

// TestTL2171ResumeHelperBaseIsCheckpointMarker is the mechanism-level proof of
// acceptance ①: the resumed transcript is assembled from the CHECKPOINT base
// (prefix decode skipped), not from replaying the log prefix. A distinguishing
// marker is planted in the checkpoint before the cursor publishes; the resume
// result carries the marker while the full replay of the same log does not —
// data flow made visible. This deliberately exercises the documented
// same-size/same-mtime model boundary to make the base source observable; the
// correctness face (real same-generation checkpoints) is the byte-equality
// dual in TestTL2171CursorServesRestartHitFromOffset.
func TestTL2171ResumeHelperBaseIsCheckpointMarker(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 40, 5, 256)
	logPath := store.SessionEventLog(sessionPath)

	canonical, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("load #1: %v", err)
	}
	// marker 基态：同一转录、一条消息内容带识别标记（checkpoint 是设计内的
	// 基态源；marker 让「基态被使用、前缀未被解码」可观测）。
	marked := make([]provider.Message, len(canonical.msgs))
	copy(marked, canonical.msgs)
	const marker = "tl2171-cursor-base-marker"
	marked[0].Content = marker
	tl2171WriteCheckpoint(t, sessionPath, marked)

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("load #2 (seed+publish): %v", err)
	}
	cursor := tl2171ReadCursor(t, logPath)
	if cursor.NextOffset <= 0 {
		t.Fatalf("cursor offset must be >0 for the resume proof, got %d", cursor.NextOffset)
	}

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	res, resErr, served, outcome := sessionEventCursorResume(
		context.Background(), logPath, defaultSessionReplayLimits, newSessionTranscriptHasher(), nil)
	if !served || resErr != nil || outcome != "" {
		t.Fatalf("cursor resume must serve (served=%v err=%v outcome=%q)", served, resErr, outcome)
	}
	// 续放起点直证：helper 以 cursor.NextOffset（>0）为 from 调
	// replaySessionEventLogResumed——结果边界即断点边界。
	if res.lastGoodEnd != cursor.NextOffset {
		t.Fatalf("resume end %d must equal the cursor boundary %d", res.lastGoodEnd, cursor.NextOffset)
	}
	found := false
	for _, m := range res.msgs {
		if m.Content == marker {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("resumed transcript does not carry the checkpoint marker — the base was NOT the checkpoint (prefix may have been decoded)")
	}
	if res.records != int(cursor.NextOrdinal) {
		t.Fatalf("resumed records=%d, want cursor ordinal %d", res.records, cursor.NextOrdinal)
	}
}

// TestTL2171CursorFallbackMissingSidecar 场景⑤（侧车缺失）：删游标文件 →
// 全量重放（=改动前行为），结果逐字节正确，且重播种后游标自愈重建。
func TestTL2171CursorFallbackMissingSidecar(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 30, 6, 256)
	logPath := store.SessionEventLog(sessionPath)
	reference, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("reference load: %v", err)
	}
	tl2171WriteCheckpoint(t, sessionPath, reference.msgs)
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed+publish load: %v", err)
	}
	cursorPath := store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))
	if err := os.Remove(cursorPath); err != nil {
		t.Fatalf("remove cursor: %v", err)
	}

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	statsBefore := tl2171StatsNow()
	res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("fallback load: %v", err)
	}
	d := tl2171StatsNow().sub(statsBefore)
	if d.cursorHits != 0 || d.seeds != 1 {
		t.Fatalf("missing-cursor fallback must take the full-replay path: %+v", d)
	}
	tl2171RequireSameMsgsAndDigest(t, res, reference, "missing-cursor fallback")
	if _, statErr := os.Stat(cursorPath); statErr != nil {
		t.Fatalf("fallback reseed must republish the cursor (self-heal): %v", statErr)
	}
}

// TestTL2171CursorFallbackCorruptSidecar 场景⑥（侧车损坏，真实构造形态）：
// 截断 JSON / 字节翻转 / offset 越界——三形态全部静默回退全量重放且结果正确。
func TestTL2171CursorFallbackCorruptSidecar(t *testing.T) {
	t.Run("truncated_json", func(t *testing.T) {
		tl2171CorruptCursorCase(t, func(raw []byte) []byte {
			return raw[:len(raw)/2] // 撕写形态：截一半
		})
	})
	t.Run("byte_flip", func(t *testing.T) {
		tl2171CorruptCursorCase(t, func(raw []byte) []byte {
			// 位翻转形态：翻转首个 '{'（结构破坏，JSON 解析必败）。
			out := append([]byte(nil), raw...)
			out[0] = 'x'
			return out
		})
	})
	t.Run("offset_out_of_range", func(t *testing.T) {
		tl2171CorruptCursorCase(t, func(raw []byte) []byte {
			// 形状破坏：next_offset 越界（> log size）——锚/形状校验弃用。
			var c sessionEventCursor
			if err := json.Unmarshal(raw, &c); err != nil {
				t.Fatalf("decode cursor fixture: %v", err)
			}
			c.NextOffset = c.LogSize + 4096
			out, err := json.Marshal(&c)
			if err != nil {
				t.Fatalf("marshal corrupted cursor: %v", err)
			}
			return out
		})
	})
}

// tl2171CorruptCursorCase 跑一个损坏形态：播种+发布 → 按 mutate 破坏游标 →
// 断言回退全量重放、结果逐字节正确。
func tl2171CorruptCursorCase(t *testing.T, mutate func([]byte) []byte) {
	t.Helper()
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 30, 6, 256)
	logPath := store.SessionEventLog(sessionPath)
	reference, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("reference load: %v", err)
	}
	tl2171WriteCheckpoint(t, sessionPath, reference.msgs)
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed+publish load: %v", err)
	}
	cursorPath := store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))
	raw, err := os.ReadFile(cursorPath)
	if err != nil {
		t.Fatalf("read cursor: %v", err)
	}
	if err := os.WriteFile(cursorPath, mutate(raw), 0o600); err != nil {
		t.Fatalf("write corrupted cursor: %v", err)
	}

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	statsBefore := tl2171StatsNow()
	res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("fallback load: %v", err)
	}
	d := tl2171StatsNow().sub(statsBefore)
	if d.cursorHits != 0 || d.seeds != 1 {
		t.Fatalf("corrupt-cursor fallback must take the full-replay path: %+v", d)
	}
	tl2171RequireSameMsgsAndDigest(t, res, reference, "corrupt-cursor fallback")
}

// TestTL2171CursorFallbackDirtyTail 场景④（脏尾）：发布后日志被撕尾（崩溃
// 残迹形态）→ 锚失配回退全量重放，damaged=true 与改动前语义逐位一致。
func TestTL2171CursorFallbackDirtyTail(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 30, 6, 256)
	logPath := store.SessionEventLog(sessionPath)
	reference, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("reference load: %v", err)
	}
	tl2171WriteCheckpoint(t, sessionPath, reference.msgs)
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed+publish load: %v", err)
	}
	// 撕尾：半个 JSON 行（真实崩溃残迹形态，tl2200 测试的 torn tail 同款构造）。
	f, err := os.OpenFile(logPath, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatalf("open log for torn tail: %v", err)
	}
	if _, err := f.WriteString(`{"schema_version":1,"type":"appe`); err != nil {
		t.Fatalf("write torn tail: %v", err)
	}
	f.Close()

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	statsBefore := tl2171StatsNow()
	res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("fallback load: %v", err)
	}
	d := tl2171StatsNow().sub(statsBefore)
	// 脏尾全量重放以 damaged 收场：tl2169 契约只缓存干净重放 → 不播种
	// （seeds==0），但路径确是全量重放（missNoEntry+1，游标未命中）。
	if d.cursorHits != 0 || d.seeds != 0 || d.missNoEntry != 1 {
		t.Fatalf("dirty-tail fallback must take the uncached full-replay path: %+v", d)
	}
	if !res.damaged {
		t.Fatal("dirty-tail fallback must keep the damaged flag (损坏可见性不变)")
	}
	// 前缀逐字节正确（damaged 重放的前缀语义）。
	if len(res.msgs) != len(reference.msgs) {
		t.Fatalf("damaged replay prefix = %d msgs, want the clean prefix %d", len(res.msgs), len(reference.msgs))
	}
	tl2171RequireSameMsgsAndDigest(t, res, reference, "dirty-tail prefix")
}

// TestTL2171CursorFallbackCrossMachineMisalignment 场景⑦（跨机错位）：
// checkpoint 被同步成另一代内容（OneDrive 部分同步形态）→ checkpoint 锚
// 失配回退全量重放，不产出拼接转录。
func TestTL2171CursorFallbackCrossMachineMisalignment(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 30, 6, 256)
	logPath := store.SessionEventLog(sessionPath)
	reference, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("reference load: %v", err)
	}
	tl2171WriteCheckpoint(t, sessionPath, reference.msgs)
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed+publish load: %v", err)
	}
	// 异代 checkpoint（内容与尺寸都不同——真实跨机部分同步形态）。
	foreign := make([]provider.Message, len(reference.msgs)-1)
	copy(foreign, reference.msgs[:len(reference.msgs)-1])
	tl2171WriteCheckpoint(t, sessionPath, foreign)

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	statsBefore := tl2171StatsNow()
	res, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("fallback load: %v", err)
	}
	d := tl2171StatsNow().sub(statsBefore)
	if d.cursorHits != 0 || d.seeds != 1 {
		t.Fatalf("misaligned-checkpoint fallback must take the full-replay path: %+v", d)
	}
	// 结果来自日志权威重放，绝不是异代 checkpoint 拼接。
	tl2171RequireSameMsgsAndDigest(t, res, reference, "misalignment fallback")
}

// TestTL2171CursorResumeDisplayAtEquivalent pins the times equivalence proof:
// the cursor resume's zero-times base is display-identical to the full replay
// through the exact At fallback chain both times consumers use
// (session_content.go / session_load_cache.go), across every message class —
// stamped appends, legacy zero-CreatedAt append rows, and replace-collapsed
// rows. If a future change adds a times consumer, this proof must be re-derived.
func TestTL2171CursorResumeDisplayAtEquivalent(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2171WriteLegacyShapedLog(t, dir)
	logPath := store.SessionEventLog(sessionPath)

	full, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("full load: %v", err)
	}
	tl2171WriteCheckpoint(t, sessionPath, full.msgs)
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed+publish load: %v", err)
	}
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	resumed, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("resume load: %v", err)
	}
	if SessionReplayCursorHits() == 0 {
		t.Fatal("fixture must have gone through the cursor resume path for this proof to bind")
	}
	if len(full.msgs) != len(resumed.msgs) || len(full.times) != len(resumed.times) {
		t.Fatalf("shape diverge: msgs %d/%d times %d/%d",
			len(full.msgs), len(resumed.msgs), len(full.times), len(resumed.times))
	}
	for i := range full.msgs {
		atFull := time.Time{}
		if i < len(full.times) {
			atFull = full.times[i]
		}
		if full.msgs[i].CreatedAt > 0 {
			atFull = time.UnixMilli(full.msgs[i].CreatedAt)
		}
		atResumed := time.Time{}
		if i < len(resumed.times) {
			atResumed = resumed.times[i]
		}
		if resumed.msgs[i].CreatedAt > 0 {
			atResumed = time.UnixMilli(resumed.msgs[i].CreatedAt)
		}
		if !atFull.Equal(atResumed) {
			t.Fatalf("display At[%d] diverge: full=%v resumed=%v (times equivalence proof broken)", i, atFull, atResumed)
		}
	}
}

// TestTL2171CursorHasherStateFallback pins the digest-state fallback: a cursor
// published without hasher_state resumes via per-message re-feed (the exact
// pre-tl2170 behavior) with identical msgs and digest.
func TestTL2171CursorHasherStateFallback(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 30, 6, 256)
	logPath := store.SessionEventLog(sessionPath)
	reference, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher())
	if err != nil {
		t.Fatalf("reference load: %v", err)
	}
	tl2171WriteCheckpoint(t, sessionPath, reference.msgs)
	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	if _, err := tl2169DecodeTranscript(t, sessionPath, newSessionTranscriptHasher()); err != nil {
		t.Fatalf("seed+publish load: %v", err)
	}
	// 剥 hasher_state（发布侧哈希失败的真实形态）。
	cursorPath := store.SessionEventCursor(strings.TrimSuffix(logPath, store.SessionEventLogSuffix))
	var c sessionEventCursor
	raw, err := os.ReadFile(cursorPath)
	if err != nil {
		t.Fatalf("read cursor: %v", err)
	}
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("decode cursor: %v", err)
	}
	if c.HasherStateB64 == "" {
		t.Fatal("fixture cursor carries no hasher state — nothing to strip（构造失败必须显式失败，禁止静默 SKIP）")
	}
	c.HasherStateB64 = ""
	stripped, err := json.Marshal(&c)
	if err != nil {
		t.Fatalf("marshal stripped cursor: %v", err)
	}
	if err := os.WriteFile(cursorPath, stripped, 0o600); err != nil {
		t.Fatalf("write stripped cursor: %v", err)
	}

	invalidateSessionReplayCache(sessionPath)
	invalidateSessionReplayCache(logPath)
	hasher := newSessionTranscriptHasher()
	res, err := tl2169DecodeTranscript(t, sessionPath, hasher)
	if err != nil {
		t.Fatalf("resume load: %v", err)
	}
	tl2171RequireSameMsgsAndDigest(t, res, reference, "no-hash-state resume")
	resumedDigest, ok := hasher.sum()
	fullDigest, fullErr := digestSessionMessages(reference.msgs)
	if !ok || fullErr != nil || !bytesEqual(resumedDigest[:], fullDigest[:]) {
		t.Fatal("no-hash-state resume digest diverges (addAll fallback must be byte-identical)")
	}
}

// tl2171WriteLegacyShapedLog builds a schema-1 log carrying every times-class
// the At equivalence proof must cover: a replace seed, appends with batch
// CreatedAt (tl1642-stamped), and an append record with a ZERO CreatedAt
// (legacy writer shape).
func tl2171WriteLegacyShapedLog(t testing.TB, dir string) string {
	t.Helper()
	sessionPath := filepath.Join(dir, "conv-tl2171-times.jsonl")
	logPath := store.SessionEventLog(sessionPath)
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		t.Fatalf("create event log: %v", err)
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	base := time.UnixMilli(1765400000000)
	write := func(rec tl2169EventRecord) {
		t.Helper()
		if err := enc.Encode(rec); err != nil {
			t.Fatalf("encode event record: %v", err)
		}
	}
	msg := func(tag string, i int) provider.Message {
		return provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("tl2171 %s %d padded content", tag, i)}
	}
	seed := []provider.Message{msg("replace", 0), msg("replace", 1)}
	seedJSON, err := json.Marshal(seed)
	if err != nil {
		t.Fatalf("marshal seed: %v", err)
	}
	write(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeReplace, Revision: 1, Messages: seedJSON, CreatedAt: base})
	// 追加 #1：正常批次时间（tl1642 后真实形态）。
	one, err := json.Marshal([]provider.Message{msg("stamped", 2)})
	if err != nil {
		t.Fatalf("marshal append: %v", err)
	}
	write(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeAppend, Revision: 2, MessageIndex: 2, Messages: one, CreatedAt: base.Add(time.Second)})
	// 追加 #2：零批次时间（legacy 写侧形态——rec.CreatedAt 零，消息不 stamp）。
	two, err := json.Marshal([]provider.Message{msg("legacy", 3)})
	if err != nil {
		t.Fatalf("marshal legacy append: %v", err)
	}
	write(tl2169EventRecord{SchemaVersion: sessionEventSchemaVersion, Type: sessionEventTypeAppend, Revision: 3, MessageIndex: 3, Messages: two})
	if err := f.Sync(); err != nil {
		t.Fatalf("sync event log: %v", err)
	}
	return sessionPath
}
