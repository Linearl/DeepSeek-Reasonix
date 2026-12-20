package historycatalog

// tl2386 复现与验收用例（包166 调研串行槽；底稿=调研报告【非诊断】GLM54-任务05）。
// 口径：wipe 空窗不得报完整空；重建后仍超限不得反复清空+全量重读（降级逐出）；
// 恰好 2x 走逐出；停 worker 后按 ticker 同序回放，不在 worker 运行中改 MaxBytes。

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/provider"
)

// 夹具与观测工具（自调研任务 05 底稿移植）

// tl2386SynthText 生成约 bytes 字节的变化填充词（纯字母数字 token）。
func tl2386SynthText(bytes int) string {
	var sb strings.Builder
	for i := 0; sb.Len() < bytes; i++ {
		fmt.Fprintf(&sb, "w%04dx%d ", i, (i*7)%23)
	}
	return sb.String()
}

// tl2386SaveSessions 在 rootDir 写 n 个会话，第 i 个含唯一检索词 qxm%02d；
// modtime 依 i 递增回拨（index 0 最旧）。
func tl2386SaveSessions(t *testing.T, rootDir string, n, fillBytes int) []string {
	t.Helper()
	now := time.Now()
	paths := make([]string, 0, n)
	for i := 0; i < n; i++ {
		marker := fmt.Sprintf("qxm%02d", i)
		path := filepath.Join(rootDir, fmt.Sprintf("tl2386_%02d.jsonl", i))
		saveMessages(t, path,
			provider.Message{Role: provider.RoleUser, Content: "question " + marker + " " + tl2386SynthText(fillBytes/4)},
			provider.Message{Role: provider.RoleAssistant, Content: "answer " + marker + " " + tl2386SynthText(fillBytes)},
		)
		paths = append(paths, path)
	}
	for i, p := range paths {
		setSessionModTime(t, p, now.Add(time.Duration(i-n)*time.Hour))
	}
	return paths
}

type tl2386Reasons struct {
	mu sync.Mutex
	m  map[string]int
}

func newTl2386Reasons() *tl2386Reasons { return &tl2386Reasons{m: map[string]int{}} }

func (r *tl2386Reasons) onRevision(_ Status, _ []string, reason string) {
	r.mu.Lock()
	r.m[reason]++
	r.mu.Unlock()
}

func (r *tl2386Reasons) snapshot() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]int, len(r.m))
	for k, v := range r.m {
		out[k] = v
	}
	return out
}

func (r *tl2386Reasons) count(reason string) int { return r.snapshot()[reason] }

// tl2386Size 复用容量口径：checkpoint 后 db+wal 实际字节（govern.go historyDBFileSize 同义）。
func tl2386Size(t *testing.T, c *Catalog, dbPath string) int64 {
	t.Helper()
	checkpoint(t, c)
	return historyDBFileSize(dbPath)
}

func tl2386HealthCounts(t *testing.T, c *Catalog) map[string]int {
	t.Helper()
	rows, err := c.db.Query(`SELECT health, COUNT(*) FROM history_sources GROUP BY health`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var health string
		var n int
		if err := rows.Scan(&health, &n); err != nil {
			t.Fatal(err)
		}
		out[health] = n
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func tl2386Hits(t *testing.T, c *Catalog, rootDir, marker string) (int, bool) {
	t.Helper()
	result, err := c.Search(context.Background(), SearchRequest{Query: marker, Roots: []string{rootDir}})
	if err != nil {
		t.Fatal(err)
	}
	return len(result.Items), result.Partial
}

// tl2386OpenDeterministic 开库并停掉 worker，由测试按 ticker 同序回放。
func tl2386OpenDeterministic(t *testing.T, dbPath string, maxBytes int64, reasons *tl2386Reasons) *Catalog {
	t.Helper()
	catalog, err := Open(context.Background(), Options{Path: dbPath, MaxBytes: maxBytes, OnRevision: reasons.onRevision})
	if err != nil {
		t.Fatal(err)
	}
	catalog.cancel()
	catalog.wg.Wait()
	t.Cleanup(func() { _ = catalog.Close(context.Background()) })
	return catalog
}

func tl2386RegisterAndDrain(t *testing.T, c *Catalog, root Root) {
	t.Helper()
	if !c.RegisterRoot(root) {
		t.Fatal("root not queued")
	}
	c.drainPending(context.Background())
}

// tl2386Tick 按 worker ticker case 的同序回放一轮治理。
func tl2386Tick(ctx context.Context, c *Catalog) {
	c.markAllRootsDirty()
	c.governSize(ctx)
	c.drainPending(ctx)
}

// 用例 1：防循环主证（修前红：四轮反复清空+全量重读）

func TestTl2386OversizeGovernDoesNotCycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rootDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
	tl2386SaveSessions(t, rootDir, 6, 150_000)
	tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
	baseline := tl2386Size(t, catalog, dbPath)
	catalog.opts.MaxBytes = baseline / 3 // 稳定体积 3×cap：>2x 区间
	t.Logf("baseline=%d cap=%d", baseline, catalog.opts.MaxBytes)

	statsBefore := catalog.IndexStats()
	type roundRow struct {
		round       int
		preTotal    int64
		wipes       int
		midPartial  bool
		midStatus   Status
		postTotal   int64
		okCount     int
		fullReloads int64
		oldestHits  int
		newestHits  int
		millis      int64
	}
	rows := []roundRow{}
	for round := 1; round <= 4; round++ {
		pre := tl2386Size(t, catalog, dbPath)
		tickReasons := newTl2386Reasons()
		catalog.opts.OnRevision = tickReasons.onRevision
		// 与 worker ticker case 同序回放：markAllRootsDirty→governSize→排空重建。
		start := time.Now()
		catalog.markAllRootsDirty()
		catalog.governSize(ctx)
		midStatus := catalog.Status()
		midPartial := CoverageIncomplete(midStatus)
		catalog.drainPending(ctx)
		elapsed := time.Since(start)
		stats := catalog.IndexStats()
		row := roundRow{
			round: round, preTotal: pre,
			wipes:      tickReasons.count("rebuild-oversize"),
			midPartial: midPartial, midStatus: midStatus,
			postTotal:   tl2386Size(t, catalog, dbPath),
			okCount:     tl2386HealthCounts(t, catalog)["ok"],
			fullReloads: stats.FullReloads - statsBefore.FullReloads,
			oldestHits:  func() int { h, _ := tl2386Hits(t, catalog, rootDir, "qxm00"); return h }(),
			newestHits:  func() int { h, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); return h }(),
			millis:      elapsed.Milliseconds(),
		}
		rows = append(rows, row)
		statsBefore = stats
		t.Logf("round=%d pre=%d wipes=%d midStatus=[ready=%v indexed=%d total=%d pending=%d] midIncomplete=%v post=%d ok=%d fullReloads=%d oldest=%d newest=%d elapsed=%dms",
			row.round, row.preTotal, row.wipes, midStatus.State == "ready", midStatus.Indexed, midStatus.Total, midStatus.Pending,
			row.midPartial, row.postTotal, row.okCount, row.fullReloads, row.oldestHits, row.newestHits, row.millis)
	}

	// 轮 1：一次性 wipe 发生（保留旧清空分支），空窗期覆盖未知必须可见。
	if rows[0].wipes != 1 {
		t.Fatalf("round 1 did not wipe exactly once: wipes=%d", rows[0].wipes)
	}
	if !rows[0].midPartial {
		t.Fatalf("round 1 wipe window reported complete coverage despite empty index: status=[indexed=%d total=%d pending=%d]",
			rows[0].midStatus.Indexed, rows[0].midStatus.Total, rows[0].midStatus.Pending)
	}
	// 轮 2-4：重建后体积仍超限，必须降级为逐出——不得再 wipe、不得每轮全量重读。
	for _, row := range rows[1:] {
		if row.wipes != 0 {
			t.Fatalf("round %d wiped again (cycle not prevented): wipes=%d pre=%d", row.round, row.wipes, row.preTotal)
		}
		if row.fullReloads != 0 {
			t.Fatalf("round %d reloaded all sessions again without any change: fullReloads=%d", row.round, row.fullReloads)
		}
		if row.newestHits == 0 {
			t.Fatalf("round %d lost the newest marker after degrade-to-evict", row.round)
		}
	}
	// 逐出后体积收敛到 cap 以内（80% 目标由 evictToTarget 保证）。
	if final := tl2386Size(t, catalog, dbPath); final > catalog.opts.MaxBytes {
		t.Fatalf("final size %d still above cap %d after degrade-to-evict", final, catalog.opts.MaxBytes)
	}
}

// 用例 2：wipe 空窗覆盖未知可见（桌面与工具同一判据），各三次

func TestTl2386WipeWindowReportsIncompleteCoverage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for attempt := 1; attempt <= 3; attempt++ {
		t.Run(fmt.Sprintf("attempt_%d", attempt), func(t *testing.T) {
			rootDir := t.TempDir()
			dbPath := filepath.Join(t.TempDir(), "history.sqlite")
			catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
			tl2386SaveSessions(t, rootDir, 4, 120_000)
			tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
			baseline := tl2386Size(t, catalog, dbPath)
			catalog.opts.MaxBytes = baseline / 3

			// 查询前完整状态（旧覆盖的合法快照）。
			if _, prePartial := tl2386Hits(t, catalog, rootDir, "qxm03"); prePartial {
				t.Fatal("pre-wipe query on a settled index reported partial")
			}
			// 治理清空提交、重建未排空：空窗期。
			catalog.markAllRootsDirty()
			catalog.governSize(ctx)
			status := catalog.Status()
			// 桌面判据与工具判据是同一个函数（编译期同源）。
			if !CoverageIncomplete(status) {
				t.Fatalf("attempt %d: wipe window reported complete coverage: state=%s indexed=%d total=%d pending=%d",
					attempt, status.State, status.Indexed, status.Total, status.Pending)
			}
			if _, partial := tl2386Hits(t, catalog, rootDir, "qxm03"); !partial {
				t.Fatalf("attempt %d: search in wipe window did not flag Partial", attempt)
			}
			// 排空重建后恢复完整。
			catalog.drainPending(ctx)
			status = catalog.Status()
			if CoverageIncomplete(status) {
				t.Fatalf("attempt %d: rebuild finished but coverage still incomplete: %+v", attempt, status)
			}
			if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm03"); hits == 0 {
				t.Fatalf("attempt %d: rebuild lost the marker", attempt)
			}
		})
	}
}

// 用例 3：冷启动已超限路径（启动后台 wipe 窗口同样不得假完整）

func TestTl2386StartupWipeWindowReportsIncomplete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rootDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	// 预建一个超限库。
	catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
	tl2386SaveSessions(t, rootDir, 4, 120_000)
	tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
	baseline := tl2386Size(t, catalog, dbPath)
	if err := catalog.Close(context.Background()); err != nil {
		t.Fatal(err)
	}

	wipeObserved := make(chan struct{}, 1)
	reopened, err := Open(ctx, Options{Path: dbPath, MaxBytes: baseline / 3, OnRevision: func(_ Status, _ []string, reason string) {
		if reason == "rebuild-oversize" {
			select {
			case wipeObserved <- struct{}{}:
			default:
			}
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close(context.Background()) })
	select {
	case <-wipeObserved:
	case <-time.After(20 * time.Second):
		t.Fatal("startup wipe did not publish within 20s")
	}
	// wipe 已提交、roots 尚未注册：覆盖未知，不得报成完整空。
	status := reopened.Status()
	if !CoverageIncomplete(status) {
		t.Fatalf("startup wipe window reported complete coverage: state=%s indexed=%d total=%d pending=%d",
			status.State, status.Indexed, status.Total, status.Pending)
	}
	// 注册并排空后恢复完整、命中回归。
	if !reopened.RegisterRoot(Root{Path: rootDir, Scope: "global"}) {
		t.Fatal("root not queued")
	}
	flushCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := reopened.Flush(flushCtx); err != nil {
		t.Fatalf("flush rebuilt root: %v", err)
	}
	status = reopened.Status()
	if CoverageIncomplete(status) {
		t.Fatalf("startup rebuild finished but coverage still incomplete: %+v", status)
	}
	if hits, _ := tl2386Hits(t, reopened, rootDir, "qxm03"); hits == 0 {
		t.Fatal("startup rebuild lost the marker")
	}
}

// 用例 4：仅 WAL 虚高不当稳定超限（固化既有 checkpoint 复测行为）

func TestTl2386WALOnlyOverageDoesNotWipe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rootDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
	tl2386SaveSessions(t, rootDir, 6, 150_000)
	tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
	stable := tl2386Size(t, catalog, dbPath)
	// cap 低于 db+wal 瞬时读数但高于 fold 后的稳定体积：让 WAL 虚高成为唯一超限来源。
	catalog.opts.MaxBytes = stable * 9 / 10
	// 追加一批会话制造 WAL 峰值，不主动 checkpoint。
	for i := 6; i < 9; i++ {
		marker := fmt.Sprintf("qxm%02d", i)
		path := filepath.Join(rootDir, fmt.Sprintf("tl2386_%02d.jsonl", i))
		saveMessages(t, path,
			provider.Message{Role: provider.RoleUser, Content: "question " + marker + " " + tl2386SynthText(150_000)},
			provider.Message{Role: provider.RoleAssistant, Content: "answer " + marker + " " + tl2386SynthText(150_000)},
		)
	}
	if err := catalog.ReconcileRoot(ctx, Root{Path: rootDir, Scope: "global"}); err != nil {
		t.Fatal(err)
	}
	liveSize := historyDBFileSize(dbPath) // 不 checkpoint：含 WAL 虚高的瞬时读数
	var walSize int64
	if info, err := os.Stat(dbPath + "-wal"); err == nil {
		walSize = info.Size()
	}
	reasons := newTl2386Reasons()
	catalog.opts.OnRevision = reasons.onRevision
	catalog.governSize(ctx)
	t.Logf("liveSize=%d wal=%d cap=%d reasons=%v", liveSize, walSize, catalog.opts.MaxBytes, reasons.snapshot())
	if reasons.count("rebuild-oversize") != 0 {
		t.Fatalf("WAL-only overage triggered a wipe: %v", reasons.snapshot())
	}
	if final := tl2386Size(t, catalog, dbPath); final > catalog.opts.MaxBytes {
		t.Fatalf("govern left the folded size %d above cap %d", final, catalog.opts.MaxBytes)
	}
	if liveSize > catalog.opts.MaxBytes {
		t.Logf("WAL-only overage exercised: live=%d > cap=%d (folded govern pass handled it without a wipe)", liveSize, catalog.opts.MaxBytes)
	}
}

// 用例 5：四档边界（周期治理路径；启动路径见用例 6）

func TestTl2386BandBoundariesPeriodic(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	buildFixture := func(t *testing.T) (*Catalog, string, string, int64) {
		rootDir := t.TempDir()
		dbPath := filepath.Join(t.TempDir(), "history.sqlite")
		catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
		tl2386SaveSessions(t, rootDir, 6, 150_000)
		tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
		return catalog, rootDir, dbPath, tl2386Size(t, catalog, dbPath)
	}
	t.Run("band_0.8x_is_noop", func(t *testing.T) {
		catalog, rootDir, _, size := buildFixture(t)
		catalog.opts.MaxBytes = size * 5 / 4 // size ≈ 0.8×cap
		reasons := newTl2386Reasons()
		catalog.opts.OnRevision = reasons.onRevision
		tl2386Tick(ctx, catalog)
		if reasons.count("evict") != 0 || reasons.count("rebuild-oversize") != 0 {
			t.Fatalf("0.8x band must be a no-op, reasons=%v", reasons.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm00"); hits == 0 {
			t.Fatal("0.8x band lost oldest marker")
		}
	})
	t.Run("band_1.5x_evicts_not_wipes", func(t *testing.T) {
		catalog, rootDir, _, size := buildFixture(t)
		catalog.opts.MaxBytes = size * 2 / 3 // size = 1.5×cap
		reasons := newTl2386Reasons()
		catalog.opts.OnRevision = reasons.onRevision
		tl2386Tick(ctx, catalog)
		if reasons.count("rebuild-oversize") != 0 {
			t.Fatalf("1.5x band must evict, not wipe: %v", reasons.snapshot())
		}
		if reasons.count("evict") < 1 {
			t.Fatalf("1.5x band evicted nothing: %v", reasons.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm00"); hits != 0 {
			t.Fatal("1.5x band kept the oldest session searchable (eviction did not run)")
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); hits == 0 {
			t.Fatal("1.5x band wrongly evicted the newest session")
		}
	})
	t.Run("band_exactly_2x_evicts_not_wipes", func(t *testing.T) {
		catalog, rootDir, _, size := buildFixture(t)
		// 恰好 2×：cap=(size+1)/2 使 2*cap>=size，size > 2*cap 为假 → 逐出分支。
		catalog.opts.MaxBytes = (size + 1) / 2
		reasons := newTl2386Reasons()
		catalog.opts.OnRevision = reasons.onRevision
		tl2386Tick(ctx, catalog)
		if reasons.count("rebuild-oversize") != 0 {
			t.Fatalf("exactly 2x must take the evict branch (strict >), got wipe: %v", reasons.snapshot())
		}
		if reasons.count("evict") < 1 {
			t.Fatalf("exactly 2x evicted nothing: %v", reasons.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); hits == 0 {
			t.Fatal("exactly-2x band lost the newest marker")
		}
	})
	t.Run("band_3x_wipes_once_then_degrades_to_evict", func(t *testing.T) {
		catalog, rootDir, _, size := buildFixture(t)
		catalog.opts.MaxBytes = size / 3 // size = 3×cap
		reasons := newTl2386Reasons()
		catalog.opts.OnRevision = reasons.onRevision
		tl2386Tick(ctx, catalog)
		if reasons.count("rebuild-oversize") != 1 {
			t.Fatalf("3x band did not wipe exactly once: %v", reasons.snapshot())
		}
		// 第二个 tick：降级为逐出，不再清空。
		round2 := newTl2386Reasons()
		catalog.opts.OnRevision = round2.onRevision
		tl2386Tick(ctx, catalog)
		if round2.count("rebuild-oversize") != 0 {
			t.Fatalf("second govern wiped again (cycle): %v", round2.snapshot())
		}
		if round2.count("evict") < 1 {
			t.Fatalf("second govern neither wiped nor evicted: %v", round2.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); hits == 0 {
			t.Fatal("degrade-to-evict lost the newest marker")
		}
	})
}
