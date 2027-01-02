package control

import (
	"fmt"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// BenchmarkControllerContextMaintenanceSnapshotTL2672Live (tl2672 装机读数口)
// measures the FIELD shape, not the idle shape: every iteration appends a
// message first (a live turn / active compaction keeps moving the memo key),
// so every read is a memo MISS — the exact reads that timed out past the
// desktop 2s cap on 20270102 (compaction at 85%, five timeout notices in five
// minutes).
//
// 改前基线（HEAD 5d45e3b3e2，同形态探针实测，本机 AMD Ryzen AI 7 H 350）：
// cold miss 129ms；每读前 append 形态 worst 154ms/读（全量重算线）。
// 改后（per-message wire-shape 增量表 + SWR 门）：同 fixture live 读收敛到
// 个位至低两位数毫秒——对照读数进 tl2672 提交正文。b.N 大时每轮都是
// 「append → miss → 增量估算」，正是面板轮询撞上活跃 turn 的装机形态。
func BenchmarkControllerContextMaintenanceSnapshotTL2672Live(b *testing.B) {
	sess := agent.NewSession("system")
	bulk := make([]byte, 512)
	for i := range bulk {
		bulk[i] = byte('a' + i%26)
	}
	for i := 0; i < 3000; i++ {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("turn %d %s", i, bulk)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("reply %d %s", i, bulk)})
	}
	ag := agent.New(nil, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	c := New(Options{Executor: ag, Sink: event.Discard, SessionPath: filepath.Join(b.TempDir(), "bench.jsonl")})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("live append %d to move the memo key", i)})
		_ = c.ContextMaintenanceSnapshot()
	}
}
