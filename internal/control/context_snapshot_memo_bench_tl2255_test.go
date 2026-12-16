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

// BenchmarkControllerContextMaintenanceSnapshot (tl2255 装机读数口) measures
// one ContextMaintenanceSnapshot read over a mature-session transcript — the
// leg the desktop tab switch awaits (issue #51: 12.8s worst case, 7-15s-class
// compute). Run with -benchmem.
//
// 改前基线（main-v2-stable d66249fd82，同 benchmark 文件）与本支改后读数对
// 照见交付报告 §四。Benchmark 语义：首轮 = 冷真算（memo miss），后续 =
// memo 命中——b.N 大时读数收敛到命中成本，正是面板连续重绘的装机形态。
func BenchmarkControllerContextMaintenanceSnapshot(b *testing.B) {
	sess := agent.NewSession("system")
	for i := 0; i < 4000; i++ {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("turn %d: a realistic mid-size user message with some bulk to make the estimator walk real bytes", i)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("answer %d: an equally realistic assistant reply carrying the session forward", i)})
	}
	ag := agent.New(nil, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	c := New(Options{Executor: ag, Sink: event.Discard, SessionPath: filepath.Join(b.TempDir(), "bench.jsonl")})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = c.ContextMaintenanceSnapshot()
	}
}
