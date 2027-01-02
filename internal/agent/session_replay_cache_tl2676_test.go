// tl2676 对偶+自愈+密集写入基准三件套：rewrite 形态 save（appended replace /
// fold rename）改变日志前缀字节，(size,mtime) 模型误判为只增长→续放落入新
// 文件记录中部→save_bump 回退全量且修前不重播种（条目带毒每读全价）。断言
// 三面：①SeedFromSaveMatchesFullReplay 写侧条目与全量重放逐字段等价；②
// FoldRenamePoisonHealsSingleFull 毒化恰一次全款即恢复命中；③DenseRewriteLoop
// 7800+ 条 20 轮 reshape+SaveRewrite+并发 Load——save_bump=0、全量=0、锁等待<1s。
package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2676LookupEntry fetches the in-memory replay-cache entry for a session path.
func tl2676LookupEntry(t *testing.T, sessionPath string) *sessionReplayCacheEntry {
	t.Helper()
	entry := sessionReplayCacheLookup(sessionGraphCacheKey(store.SessionEventLog(sessionPath)))
	if entry == nil {
		t.Fatalf("replay cache entry missing for %s", sessionPath)
	}
	return entry
}

// TestTL2676SeedFromSaveMatchesFullReplay pins the seeder's equivalence contract:
// the entry a rewrite-shaped save installs must equal a clean full replay's result.
func TestTL2676SeedFromSaveMatchesFullReplay(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 40, 6, 240)
	s := mustLoadSessionForTest(t, sessionPath)
	msgs := s.Snapshot()
	// reshape：改一条既有消息破坏 exactAppend 前缀 + 追加两条 → replace 写形。
	msgs[len(msgs)-3].Content = msgs[len(msgs)-3].Content + " tl2676 reshaped"
	msgs = append(msgs,
		provider.Message{Role: provider.RoleUser, Content: "tl2676 extra user turn"},
		provider.Message{Role: provider.RoleAssistant, Content: "tl2676 extra assistant turn"},
	)
	s.Replace(msgs)
	if err := s.SaveRewrite(sessionPath); err != nil {
		t.Fatalf("SaveRewrite: %v", err)
	}
	entry := tl2676LookupEntry(t, sessionPath)

	logPath := store.SessionEventLog(sessionPath)
	hasher := newSessionTranscriptHasher()
	replay, err := replaySessionEventLogWithContext(context.Background(), logPath, limitsForSessionLog(logPath, defaultSessionReplayLimits), hasher)
	if err != nil {
		t.Fatalf("full replay: %v", err)
	}
	if replay.damaged || replay.recoveredFromReplace {
		t.Fatalf("fixture replay unexpectedly damaged/recovered: damaged=%v recovered=%v", replay.damaged, replay.recoveredFromReplace)
	}

	entryDigest, err := digestSessionMessages(entry.msgs)
	if err != nil {
		t.Fatalf("digest entry msgs: %v", err)
	}
	replayDigest, err := digestSessionMessages(replay.msgs)
	if err != nil {
		t.Fatalf("digest replay msgs: %v", err)
	}
	if entryDigest != replayDigest {
		t.Fatalf("seeded entry digest != full replay digest — 写侧播种偷换语义即红")
	}
	if len(entry.msgs) != len(replay.msgs) {
		t.Fatalf("messages: entry=%d replay=%d", len(entry.msgs), len(replay.msgs))
	}
	// replace 重放把 times 重置为零；写侧播种同形。
	for i, ts := range entry.times {
		if !ts.IsZero() {
			t.Fatalf("entry.times[%d] not zero: %v", i, ts)
		}
	}
	if len(entry.times) != len(replay.times) {
		t.Fatalf("times: entry=%d replay=%d", len(entry.times), len(replay.times))
	}
	if entry.records != replay.records {
		t.Fatalf("records: entry=%d replay=%d", entry.records, replay.records)
	}
	if entry.collectionItems != replay.collectionItems {
		t.Fatalf("collectionItems: entry=%d replay=%d — preflight 计数漂移即红", entry.collectionItems, replay.collectionItems)
	}
	if entry.lastRevision != replay.lastRevision {
		t.Fatalf("lastRevision: entry=%d replay=%d", entry.lastRevision, replay.lastRevision)
	}
	if entry.lastGoodEnd != entry.logSize {
		t.Fatalf("seed boundary: lastGoodEnd=%d logSize=%d（应钉在写后 EOF）", entry.lastGoodEnd, entry.logSize)
	}
	if gap := entry.logSize - replay.lastGoodEnd; gap < 0 || gap > 2 {
		t.Fatalf("log tail gap beyond trailing whitespace: %d", gap)
	}
	// tl2170 摘要态：播种累积态须与全量重放逐位一致。
	restored := newSessionTranscriptHasher()
	if !restored.restoreState(entry.hasherState) {
		t.Fatalf("entry hasherState failed to restore")
	}
	wantDigest, wantOK := hasher.sum()
	gotDigest, gotOK := restored.sum()
	if !wantOK || !gotOK || wantDigest != gotDigest {
		t.Fatalf("hasher state mismatch: want=%x ok=%v got=%x ok=%v", wantDigest, wantOK, gotDigest, gotOK)
	}
}

// TestTL2676FoldRenamePoisonHealsSingleFull reproduces the field poison: a
// fold-rename whose output is LARGER than the cached state masquerades as
// append-only growth; the resume lands mid-record and fails dirty. Post-fix
// the dirty fallback re-seeds — exactly ONE full replay heals the entry.
func TestTL2676FoldRenamePoisonHealsSingleFull(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 30, 4, 200)
	logPath := store.SessionEventLog(sessionPath)

	if _, err := LoadSession(sessionPath); err != nil {
		t.Fatalf("initial LoadSession: %v", err)
	}
	entry := tl2676LookupEntry(t, sessionPath)
	sizeBefore := entry.logSize

	// fold-rename 到更大输出：旧断点成为新文件的记录中部。
	grown := make([]provider.Message, 0, 140)
	for i := range 130 {
		grown = append(grown, provider.Message{
			Role:    provider.RoleUser,
			Content: fmt.Sprintf("tl2676 poison filler %03d %s", i, strings.Repeat("x", 400)),
		})
	}
	digest, err := digestSessionMessages(grown)
	if err != nil {
		t.Fatalf("digest: %v", err)
	}
	if err := compactSessionEventLog(sessionPath, grown, digest, 9, "tl2676-poison-fold"); err != nil {
		t.Fatalf("compact: %v", err)
	}
	info, err := os.Stat(logPath)
	if err != nil {
		t.Fatalf("stat folded log: %v", err)
	}
	if info.Size() <= sizeBefore {
		t.Fatalf("fixture degenerate: fold output %d not larger than cached %d", info.Size(), sizeBefore)
	}

	// 断环钉（决策体直读，绕开预热）：首读 save_bump+重播种，二读纯命中。
	limits := limitsForSessionLog(logPath, defaultSessionReplayLimits)
	h1 := newSessionTranscriptHasher()
	var obs1 sessionReplayCacheLoadObs
	obs1.start = time.Now()
	if _, err := replaySessionEventLogForReadObserved(context.Background(), logPath, limits, h1, &obs1); err != nil {
		t.Fatalf("poisoned read: %v", err)
	}
	if obs1.reason != replayLoadSaveBump {
		t.Fatalf("poisoned read reason=%v, want save_bump", obs1.reason)
	}
	healed := tl2676LookupEntry(t, sessionPath)
	if healed.logSize != info.Size() {
		t.Fatalf("dirty fallback did not reseed: entry.logSize=%d log=%d — 断环失败即红", healed.logSize, info.Size())
	}
	h2 := newSessionTranscriptHasher()
	var obs2 sessionReplayCacheLoadObs
	obs2.start = time.Now()
	if _, err := replaySessionEventLogForReadObserved(context.Background(), logPath, limits, h2, &obs2); err != nil {
		t.Fatalf("healed read: %v", err)
	}
	if !obs2.reason.hitSide() {
		t.Fatalf("healed read reason=%v, want hit side — 脏回退未重播种即红", obs2.reason)
	}

	// LoadSession 级契约：预热静默断环，锁内正式读恰一行纯命中。
	buf := tl2200Capture(t)
	if _, err := LoadSession(sessionPath); err != nil {
		t.Fatalf("LoadSession after heal: %v", err)
	}
	lines := tl2200CacheLoadLines(buf, logPath)
	if len(lines) != 1 || !strings.Contains(lines[0], "mode=hit") {
		t.Fatalf("LoadSession lines: want exactly one hit line, got %v — 预热重复打行/锁内未命中即红", lines)
	}
}

// TestTL2676DenseRewriteLoopNoFullReplay is the acceptance bench (验收 1-3):
// 7800+ messages × 20 dense rounds of reshape+SaveRewrite with a concurrent
// LoadSession per round (the field regime): zero mode=miss lines, save-path
// lock waits below the 1s gate, memory/churn readings logged for the report.
func TestTL2676DenseRewriteLoopNoFullReplay(t *testing.T) {
	if testing.Short() {
		t.Skip("tl2676 dense-write bench: skipped in -short")
	}
	dir := t.TempDir()
	// 7800 seed + 20 append rows ≈ 7820 条；行内容默认 ~300B，现场量级对照
	// 用 TL2676_BENCH_MSGBYTES 放大（如 2048≈16MB 日志），两侧同值即同工况。
	msgBytes := 280
	if v := os.Getenv("TL2676_BENCH_MSGBYTES"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 64 && n <= 8192 {
			msgBytes = n
		}
	}
	sessionPath := tl2169WriteSchema1Log(t, dir, 7800, 20, msgBytes)
	resetEventsRotation(t)
	SetEventsAutoRotation("auto", 2.0, 4) // 小 cap：复现现场 append→fold→append 循环
	resetFoldProbeMemoForTest()

	s := mustLoadSessionForTest(t, sessionPath)
	if got := len(s.Snapshot()); got < 7800 {
		t.Fatalf("fixture too small: %d messages", got)
	}

	runtime.GC()
	var before, ms runtime.MemStats
	runtime.ReadMemStats(&before)
	hits0, resumed0, _, _, missNoEntry0, missShrunk0, missRewrote0, missDirty0 := SessionReplayCacheStats()

	buf := tl2200Capture(t)
	const rounds = 20
	var wg sync.WaitGroup
	maxSaveWaitMs, maxHeapInuse, allocStart := int64(0), uint64(0), before.TotalAlloc
	for i := range rounds {
		msgs := s.Snapshot()
		// 现场 reshape：改写既有消息（破坏 exactAppend → 全量 replace 写形）。
		msgs[len(msgs)-2].Content = fmt.Sprintf("%s tl2676 round %d reshape", msgs[len(msgs)-2].Content, i)
		msgs = append(msgs,
			provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("tl2676 round %d user %s", i, strings.Repeat("u", 280))},
			provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("tl2676 round %d assistant %s", i, strings.Repeat("a", 280))},
		)
		wg.Add(1)
		go func() {
			defer wg.Done()
			loaded, err := LoadSession(sessionPath) // 与 save 并发——现场 save/load 互踩形态
			if err != nil {
				t.Errorf("round %d LoadSession: %v", i, err)
				return
			}
			// 与 save 并发启动：看到本轮 save 前的一致态（锁内串行）。
			if got := len(loaded.Snapshot()); got < 7800 {
				t.Errorf("round %d loaded %d messages, want >= 7800", i, got)
			}
		}()
		if err := s.SaveRewrite(sessionPath); err != nil {
			t.Fatalf("round %d SaveRewrite: %v", i, err)
		}
		wg.Wait()
		if w := s.lastSaveLockWaitMs.Load(); w > maxSaveWaitMs {
			maxSaveWaitMs = w
		}
		runtime.ReadMemStats(&ms)
		if ms.HeapInuse > maxHeapInuse {
			maxHeapInuse = ms.HeapInuse
		}
	}

	hits1, resumed1, _, _, missNoEntry1, missShrunk1, missRewrote1, missDirty1 := SessionReplayCacheStats()
	runtime.ReadMemStats(&ms)

	missLines := 0
	for _, ln := range tl2200CacheLoadLines(buf, store.SessionEventLog(sessionPath)) {
		if strings.Contains(ln, "mode=miss") {
			missLines++
			t.Logf("miss line in dense window: %s", ln)
		}
	}
	allocTotal := ms.TotalAlloc - allocStart
	// 读数先行上报告（before 对照跑挂时读数也必须在场），断言后置。
	t.Logf("TL2676 dense bench readings: rounds=%d messages=%d max_save_lock_wait_ms=%d max_heap_inuse_mib=%.1f total_alloc_mib_in_window=%.1f hits +%d resumed +%d miss_lines=%d save_bump_delta=%d first_load_delta=%d shrunk_delta=%d rewrote_delta=%d",
		rounds, len(s.Snapshot()), maxSaveWaitMs,
		float64(maxHeapInuse)/(1<<20), float64(allocTotal)/(1<<20),
		hits1-hits0, resumed1-resumed0, missLines,
		missDirty1-missDirty0, missNoEntry1-missNoEntry0, missShrunk1-missShrunk0, missRewrote1-missRewrote0)
	if missLines != 0 {
		t.Fatalf("dense window emitted %d mode=miss lines — save_bump/全量重放闭环未断即红", missLines)
	}
	if d := missDirty1 - missDirty0; d != 0 {
		t.Fatalf("save_bump counter delta=%d in dense window, want 0", d)
	}
	if missShrunk1 != missShrunk0 || missRewrote1 != missRewrote0 {
		t.Fatalf("version_change counter moved: shrunk %d→%d rewrote %d→%d", missShrunk0, missShrunk1, missRewrote0, missRewrote1)
	}
	if missNoEntry1 != missNoEntry0 {
		t.Fatalf("first_load counter moved in dense window: %d→%d", missNoEntry0, missNoEntry1)
	}
	if hits1-hits0 <= 0 && resumed1-resumed0 <= 0 {
		t.Fatalf("dense window served no cache hits: hits +%d resumed +%d", hits1-hits0, resumed1-resumed0)
	}
	if maxSaveWaitMs >= 1000 {
		t.Fatalf("save-path lock waited %dms (>1s WARN gate) in dense window", maxSaveWaitMs)
	}
}

// mustLoadSessionForTest is the package-shared loader shim: tests construct
// sessions through the production entry (lock discipline included).
func mustLoadSessionForTest(t *testing.T, path string) *Session {
	t.Helper()
	s, err := LoadSession(path)
	if err != nil {
		t.Fatalf("LoadSession %s: %v", path, err)
	}
	return s
}

// TestTL2676FixtureRecordShapeStable guards the fixture writer against silent
// wire drift (the dual tests depend on the replace-record reset semantics).
func TestTL2676FixtureRecordShapeStable(t *testing.T) {
	dir := t.TempDir()
	sessionPath := tl2169WriteSchema1Log(t, dir, 3, 2, 64)
	b, err := os.ReadFile(store.SessionEventLog(sessionPath))
	if err != nil {
		t.Fatalf("read fixture log: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("fixture records: %d", len(lines))
	}
	var head struct {
		Type          string `json:"type"`
		SchemaVersion int    `json:"schema_version"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &head); err != nil || head.Type != "replace" {
		t.Fatalf("fixture first record: type=%q err=%v", head.Type, err)
	}
	_ = regexp.MustCompile(`^tl2676`) // 占位引用保持 import 面
	_ = filepath.Base(sessionPath)
}
