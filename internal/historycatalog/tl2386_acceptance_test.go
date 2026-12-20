package historycatalog

// tl2386 验收矩阵补充用例：启动路径四档、追加会话可检索、放宽额度显式重建、
// 覆盖判据单元表测。周期路径四档与防循环主证见 tl2386_govern_test.go。

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/provider"
)

// tl2386BuildOversizeLibrary 建一个已索引的库并 Close，返回 (rootDir, dbPath, foldedSize)。
func tl2386BuildOversizeLibrary(t *testing.T, cap int64) (string, string, int64) {
	t.Helper()
	ctx := context.Background()
	rootDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	catalog, err := Open(ctx, Options{Path: dbPath, MaxBytes: 1 << 30})
	if err != nil {
		t.Fatal(err)
	}
	tl2386SaveSessions(t, rootDir, 6, 150_000)
	if !catalog.RegisterRoot(Root{Path: rootDir, Scope: "global"}) {
		t.Fatal("root not queued")
	}
	flushCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := catalog.Flush(flushCtx); err != nil {
		t.Fatalf("initial index: %v", err)
	}
	size := tl2386Size(t, catalog, dbPath)
	if err := catalog.Close(ctx); err != nil {
		t.Fatal(err)
	}
	return rootDir, dbPath, size
}

// tl2386WaitForReason 等待 OnRevision 回调里出现指定 reason（启动后台 wipe 异步）。
func tl2386WaitForReason(t *testing.T, ch chan string, reason string, timeout time.Duration) {
	t.Helper()
	deadline := time.After(timeout)
	for {
		select {
		case got := <-ch:
			if got == reason {
				return
			}
		case <-deadline:
			t.Fatalf("expected reason %q within %v", reason, timeout)
		}
	}
}

// 用例 6：启动路径四档

func TestTl2386StartupBandBehavior(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("startup_0.8x_no_action", func(t *testing.T) {
		t.Parallel()
		rootDir, dbPath, size := tl2386BuildOversizeLibrary(t, 1<<30)
		reasons := newTl2386Reasons()
		catalog, err := Open(ctx, Options{Path: dbPath, MaxBytes: size * 5 / 4, OnRevision: reasons.onRevision})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = catalog.Close(context.Background()) })
		time.Sleep(300 * time.Millisecond) // 给启动后台检查留观察窗口
		t.Logf("startup reasons=%v status=[%s]", reasons.snapshot(), fmt.Sprint(catalog.Status().Indexed, "/", catalog.Status().Total))
		if reasons.count("rebuild-oversize") != 0 {
			t.Fatalf("0.8x startup wiped: %v", reasons.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); hits == 0 {
			t.Fatal("0.8x startup lost the newest marker")
		}
	})

	t.Run("startup_1.5x_no_wipe", func(t *testing.T) {
		t.Parallel()
		rootDir, dbPath, size := tl2386BuildOversizeLibrary(t, 1<<30)
		reasons := newTl2386Reasons()
		catalog, err := Open(ctx, Options{Path: dbPath, MaxBytes: size * 2 / 3, OnRevision: reasons.onRevision})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = catalog.Close(context.Background()) })
		time.Sleep(300 * time.Millisecond)
		if reasons.count("rebuild-oversize") != 0 {
			t.Fatalf("1.5x startup wiped (must leave eviction to the tick): %v", reasons.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); hits == 0 {
			t.Fatal("1.5x startup lost the newest marker")
		}
	})

	t.Run("startup_exactly_2x_no_wipe", func(t *testing.T) {
		t.Parallel()
		rootDir, dbPath, size := tl2386BuildOversizeLibrary(t, 1<<30)
		reasons := newTl2386Reasons()
		catalog, err := Open(ctx, Options{Path: dbPath, MaxBytes: (size + 1) / 2, OnRevision: reasons.onRevision})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = catalog.Close(context.Background()) })
		time.Sleep(300 * time.Millisecond)
		if reasons.count("rebuild-oversize") != 0 {
			t.Fatalf("exactly-2x startup wiped (size > 2*cap is strict): %v", reasons.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); hits == 0 {
			t.Fatal("exactly-2x startup lost the newest marker")
		}
	})

	t.Run("startup_3x_wipes_once_and_rebuilds", func(t *testing.T) {
		t.Parallel()
		rootDir, dbPath, size := tl2386BuildOversizeLibrary(t, 1<<30)
		// 记录源文件校验值：wipe/重建绝不能触碰原文。
		digests := map[string]string{}
		for i := 0; i < 6; i++ {
			p := filepath.Join(rootDir, fmt.Sprintf("tl2386_%02d.jsonl", i))
			sum, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.Sum256(sum)
			digests[p] = hex.EncodeToString(h[:])
		}
		reasons := newTl2386Reasons()
		wipeSeen := make(chan string, 64)
		catalog, err := Open(ctx, Options{Path: dbPath, MaxBytes: size / 3, OnRevision: func(_ Status, _ []string, reason string) {
			reasons.onRevision(Status{}, nil, reason)
			wipeSeen <- reason
		}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = catalog.Close(context.Background()) })
		// 等启动后台 wipe 提交后再注册 root，避免 Flush 与后台 wipe 竞速把
		// 刚建好的索引再次清掉（与仓内 TestOpenTriggersBackgroundWipeWhenFarOverCap 同法）。
		tl2386WaitForReason(t, wipeSeen, "rebuild-oversize", 20*time.Second)
		if !catalog.RegisterRoot(Root{Path: rootDir, Scope: "global"}) {
			t.Fatal("root not queued")
		}
		flushCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := catalog.Flush(flushCtx); err != nil {
			t.Fatalf("rebuild flush: %v", err)
		}
		if reasons.count("rebuild-oversize") != 1 {
			t.Fatalf("3x startup did not wipe exactly once: %v", reasons.snapshot())
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm00"); hits == 0 {
			t.Fatal("3x startup rebuild lost the oldest marker")
		}
		if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm05"); hits == 0 {
			t.Fatal("3x startup rebuild lost the newest marker")
		}
		for p, want := range digests {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatal(err)
			}
			h := sha256.Sum256(data)
			if got := hex.EncodeToString(h[:]); got != want {
				t.Fatalf("source file changed across startup wipe+rebuild: %s", p)
			}
		}
	})
}

// 用例 7：逐出态追加会话可检索、旧 evicted 不回填

func TestTl2386AppendSessionSearchableInEvictBand(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rootDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
	tl2386SaveSessions(t, rootDir, 6, 150_000)
	tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
	baseline := tl2386Size(t, catalog, dbPath)
	catalog.opts.MaxBytes = baseline * 2 / 3 // 1.5×：逐出档
	tl2386Tick(ctx, catalog)
	if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm00"); hits != 0 {
		t.Fatal("setup: oldest session not evicted")
	}
	// 追加一条新会话并触发再扫描。
	path := filepath.Join(rootDir, "tl2386_new.jsonl")
	saveMessages(t, path,
		provider.Message{Role: provider.RoleUser, Content: "question qxmnew appended"},
		provider.Message{Role: provider.RoleAssistant, Content: "answer qxmnew appended"},
	)
	if err := catalog.ReconcileRoot(ctx, Root{Path: rootDir, Scope: "global"}); err != nil {
		t.Fatal(err)
	}
	if hits, _ := tl2386Hits(t, catalog, rootDir, "qxmnew"); hits == 0 {
		t.Fatal("appended session is not searchable")
	}
	if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm00"); hits != 0 {
		t.Fatal("unchanged evicted session was backfilled by the append rescan")
	}
}

// 用例 8：放宽额度后显式重建恢复原命中、源文件校验值不变

func TestTl2386ExplicitRebuildRestoresHitsAndKeepsSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rootDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
	paths := tl2386SaveSessions(t, rootDir, 6, 150_000)
	tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
	baseline := tl2386Size(t, catalog, dbPath)
	catalog.opts.MaxBytes = baseline / 3 // 3× 档
	tl2386Tick(ctx, catalog)             // wipe 一次
	tl2386Tick(ctx, catalog)             // 降级逐出：部分旧会话 evicted
	if hits, _ := tl2386Hits(t, catalog, rootDir, "qxm00"); hits != 0 {
		t.Fatal("setup: oldest session should be evicted in the degraded band")
	}
	digests := map[string]string{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(data)
		digests[p] = hex.EncodeToString(h[:])
	}
	if err := catalog.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	// 放宽额度 + 显式重建（RebuildHistoryIndex/CLI reindex 的同一入口）。
	status, err := Rebuild(ctx, Options{Path: dbPath, MaxBytes: baseline * 2}, []Root{{Path: rootDir, Scope: "global"}})
	if err != nil {
		t.Fatalf("explicit rebuild: %v", err)
	}
	t.Logf("rebuild status=[%s] indexed=%d/%d", status.State, status.Indexed, status.Total)
	fresh, err := Open(ctx, Options{Path: dbPath, MaxBytes: baseline * 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close(context.Background()) })
	if !fresh.RegisterRoot(Root{Path: rootDir, Scope: "global"}) {
		t.Fatal("root not queued")
	}
	flushCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if err := fresh.Flush(flushCtx); err != nil {
		t.Fatalf("flush after rebuild: %v", err)
	}
	for _, marker := range []string{"qxm00", "qxm05"} {
		if hits, _ := tl2386Hits(t, fresh, rootDir, marker); hits == 0 {
			t.Fatalf("explicit rebuild lost the original hit %s", marker)
		}
	}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		h := sha256.Sum256(data)
		if got := hex.EncodeToString(h[:]); got != digests[p] {
			t.Fatalf("source file changed across explicit rebuild: %s", p)
		}
	}
}

// 用例 9：覆盖判据单元表测

func TestTl2386CoverageIncompletePredicate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status Status
		want   bool
	}{
		{"ready and fully indexed", Status{State: "ready", Indexed: 6, Total: 6, Pending: 0}, false},
		{"degraded", Status{State: "degraded", Indexed: 6, Total: 6}, true},
		{"roots pending", Status{State: "ready", Indexed: 6, Total: 6, Pending: 1}, true},
		{"partially indexed", Status{State: "ready", Indexed: 3, Total: 6}, true},
		{"empty projection after wipe", Status{State: "ready", Indexed: 0, Total: 0, Pending: 0}, false},
		{"genuinely empty catalog", Status{State: "ready", Indexed: 0, Total: 0, Pending: 0}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := CoverageIncomplete(tt.status); got != tt.want {
				t.Fatalf("CoverageIncomplete(%+v)=%v, want %v", tt.status, got, tt.want)
			}
		})
	}
}

// 用例 10：真空库与真实无命中返回完整空

func TestTl2386VacuumCatalogReturnsCompleteEmpty(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("no roots registered", func(t *testing.T) {
		t.Parallel()
		dbPath := filepath.Join(t.TempDir(), "history.sqlite")
		catalog, err := Open(ctx, Options{Path: dbPath, MaxBytes: 1 << 30})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = catalog.Close(context.Background()) })
		result, err := catalog.Search(ctx, SearchRequest{Query: "qxm", Roots: []string{t.TempDir()}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Items) != 0 || result.Partial {
			t.Fatalf("vacuum catalog reported partial: items=%d partial=%v", len(result.Items), result.Partial)
		}
		if CoverageIncomplete(catalog.Status()) {
			t.Fatalf("vacuum catalog status incomplete: %+v", catalog.Status())
		}
	})
	t.Run("registered empty root scans to complete", func(t *testing.T) {
		t.Parallel()
		rootDir := t.TempDir()
		dbPath := filepath.Join(t.TempDir(), "history.sqlite")
		catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
		tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
		result, err := catalog.Search(ctx, SearchRequest{Query: "qxm", Roots: []string{rootDir}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Items) != 0 || result.Partial {
			t.Fatalf("empty root reported partial: items=%d partial=%v", len(result.Items), result.Partial)
		}
		if CoverageIncomplete(catalog.Status()) {
			t.Fatalf("scanned empty root status incomplete: %+v", catalog.Status())
		}
	})
}

// 用例 11：防循环标记的判定语义（cap 变化与体积收敛）

func TestTl2386OversizeWipeMarkSemantics(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rootDir := t.TempDir()
	dbPath := filepath.Join(t.TempDir(), "history.sqlite")
	catalog := tl2386OpenDeterministic(t, dbPath, 1<<30, newTl2386Reasons())
	tl2386SaveSessions(t, rootDir, 6, 150_000)
	tl2386RegisterAndDrain(t, catalog, Root{Path: rootDir, Scope: "global"})
	baseline := tl2386Size(t, catalog, dbPath)
	catalog.opts.MaxBytes = baseline / 3

	// 无标记：wipe 分支未 exhaust，允许首次清空重建。
	if catalog.oversizeWipeExhausted(ctx, baseline) {
		t.Fatal("unset mark must not exhaust the wipe branch")
	}
	tl2386Tick(ctx, catalog) // wipe 一次，写入标记（size=baseline, cap=baseline/3）
	tl2386Tick(ctx, catalog) // 降级逐出：重建后体积未收敛 → exhausted → evict
	firstRound2 := newTl2386Reasons()
	catalog.opts.OnRevision = firstRound2.onRevision
	tl2386Tick(ctx, catalog)
	if firstRound2.count("rebuild-oversize") != 0 {
		t.Fatalf("mark not honored on the unchanged-cap third tick: %v", firstRound2.snapshot())
	}
	// 同 cap、体积未收敛：exhausted。
	if !catalog.oversizeWipeExhausted(ctx, baseline) {
		t.Fatal("same cap with a non-converged size must be exhausted")
	}
	// 同 cap、重建显著收敛（<60% 记录体积）：不 exhausted，允许再次尝试。
	if catalog.oversizeWipeExhausted(ctx, baseline*wipeConvergenceFloorPercent/100-1) {
		t.Fatal("converged rebuild size must allow another wipe attempt")
	}
	// cap 变化（模拟用户调 max_mb 后重启）：旧标记不适用，不 exhausted。
	catalog.opts.MaxBytes = baseline / 2
	if catalog.oversizeWipeExhausted(ctx, baseline) {
		t.Fatal("a mark recorded under a different cap must not exhaust the wipe branch")
	}
	catalog.opts.MaxBytes = baseline / 3
	if markSize, markCap := catalog.oversizeWipeMark(ctx); markSize <= 0 || markCap != baseline/3 {
		t.Fatalf("mark not persisted: size=%d cap=%d", markSize, markCap)
	}
}
