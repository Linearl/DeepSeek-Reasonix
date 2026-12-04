package boot

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/iostate"
)

// tl1977 steer②：前一运行的 IO 慢态聚合随 boot summary 带出。
// 全部纯收集器/注入断言，不碰启动路径（对齐 startup_metrics_test.go 惯例）。

// prevIOSinkBody is the sink shape internal/iostate writes (schemaVersion 1).
const prevIOSinkBody = `{"schemaVersion":1,"canonicalTimeouts":3,"lockWaits":2,"lockWaitMaxMs":1500,"gitRootTimeouts":1,"lastEventAt":"2026-12-03T09:39:39Z"}`

// TestBootSummaryAttrsCarryPrevIO：有前一运行计数时，汇总 attrs 必须带齐
// prev_io_* 四键（tl1986 起 +git_root；slog 行与落盘行共用本渲染，单一来源）。
func TestBootSummaryAttrsCarryPrevIO(t *testing.T) {
	obs := replaceBootTimeline(t)
	obs.prevIO = iostate.Snapshot{CanonicalTimeouts: 3, LockWaits: 2, LockWaitMaxMs: 1500, GitRootTimeouts: 1}

	obs.mu.Lock()
	defer obs.mu.Unlock()
	kv := kvMap(bootSummaryAttrsLocked(obs))
	if got := kv["prev_io_canonical_timeouts"]; got != int64(3) {
		t.Fatalf("prev_io_canonical_timeouts = %v, want 3", got)
	}
	if got := kv["prev_io_lock_waits"]; got != int64(2) {
		t.Fatalf("prev_io_lock_waits = %v, want 2", got)
	}
	if got := kv["prev_io_lock_wait_max_ms"]; got != int64(1500) {
		t.Fatalf("prev_io_lock_wait_max_ms = %v, want 1500", got)
	}
	if got := kv["prev_io_git_root_timeouts"]; got != int64(1) {
		t.Fatalf("prev_io_git_root_timeouts = %v, want 1 (tl1986)", got)
	}
}

// TestBootSummaryAttrsQuietPrevIOAbsent：零值（无事件/无 sink）时四键必须缺席
// ——安静启动的汇总行与基线逐字节一致。
func TestBootSummaryAttrsQuietPrevIOAbsent(t *testing.T) {
	obs := replaceBootTimeline(t)

	obs.mu.Lock()
	defer obs.mu.Unlock()
	kv := kvMap(bootSummaryAttrsLocked(obs))
	for _, key := range []string{"prev_io_canonical_timeouts", "prev_io_lock_waits", "prev_io_lock_wait_max_ms", "prev_io_git_root_timeouts"} {
		if _, ok := kv[key]; ok {
			t.Fatalf("key %q must be absent when the previous run had no events", key)
		}
	}
}

// TestBootTimelineEmitSummaryConsumesPrevIO：emit 时消费状态文件（读出注入 +
// 文件重置）——crash 前的最后状态留痕必须落在这次 emit 里，且文件不残留。
func TestBootTimelineEmitSummaryConsumesPrevIO(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics", "io-slow-state.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(prevIOSinkBody), 0o600); err != nil {
		t.Fatal(err)
	}
	iostate.SetStatePath(path)
	t.Cleanup(func() { iostate.SetStatePath("") })

	obs := replaceBootTimeline(t)
	if !BootTimelineEmitSummary("previo-test") {
		t.Fatal("first emit should report true")
	}

	obs.mu.Lock()
	prevIO := obs.prevIO
	obs.mu.Unlock()
	if prevIO != (iostate.Snapshot{CanonicalTimeouts: 3, LockWaits: 2, LockWaitMaxMs: 1500, GitRootTimeouts: 1}) {
		t.Fatalf("emit consumed wrong prevIO: %+v", prevIO)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("consume must reset the sink file, err=%v", err)
	}
	// 第二次 emit 仍必须 no-op（双触发幂等不受消费逻辑影响）。
	if BootTimelineEmitSummary("previo-test-2") {
		t.Fatal("second emit should be a no-op")
	}
}

// 对偶（破坏即红）：状态文件缺失时 emit 必须照常成功且 prevIO 为零值——
// 消费逻辑不得反过来要求「一定有留痕文件」，安静机器不得出现 prev_io_* 字段。
func TestBootTimelineEmitSummaryToleratesMissingSink(t *testing.T) {
	iostate.SetStatePath(filepath.Join(t.TempDir(), "does-not-exist", "io-slow-state.json"))
	t.Cleanup(func() { iostate.SetStatePath("") })

	obs := replaceBootTimeline(t)
	if !BootTimelineEmitSummary("previo-missing-test") {
		t.Fatal("emit without a sink file must still succeed")
	}
	obs.mu.Lock()
	prevIO := obs.prevIO
	obs.mu.Unlock()
	if prevIO != (iostate.Snapshot{}) {
		t.Fatalf("missing sink must read zero, got %+v", prevIO)
	}
}
