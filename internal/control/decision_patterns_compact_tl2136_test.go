package control

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/memory"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2136 验收 2/3 的压缩流 e2e（boot 半边见 internal/boot/
// decision_patterns_prompt_test.go）：
//   - 验收 2（核心）：无块旧会话触发一次全量压缩后，system prompt 含决策模式
//     块——走 endMaintenance → rebuildHostState → MemorySystemReload 真通路
//     （tl-1194 守卫套件同款），闭包镜像 boot memoryReload 的决策模式尾块
//     （真实 agent.ApplyDecisionPatternsBlock；collab/skills 段属 boot 包，
//     镜像不含，不影响本断言）；
//   - 验收 3（守护）：局部压缩（compressVisibleRange 段摘要路径）不进
//     maintaining 括号、不触发重建钩子——system prompt 逐字节不动，块恰一份
//     仍在（结构性成立的可执行断言）。

const tl2136DPContent = "## DP-0001（2026-12-09 固化）\n- 场景：宿主通报应用已更新\n- 决策：从中断点续做\n"

// tl2136SystemWithBlock 构造带块的 system prompt 形态（boot 产物同构简化版）。
const tl2136SystemWithBlock = "base prompt\n\n<decision-patterns>\n以下是本工作区沉淀的决策模式（用户确认过的决策边界）。\n\n" + tl2136DPContent + "</decision-patterns>"

func tl2136CountBlocks(prompt string) int {
	return strings.Count(prompt, "<decision-patterns>")
}

// tl2136Fixture lays down a workspace + user dir + the solidified DP file
// (writeDP=false reproduces the old-session shape: the file does not exist yet).
func tl2136Fixture(t *testing.T, writeDP bool) (ws, userDir, dpPath string) {
	t.Helper()
	root := t.TempDir()
	ws = filepath.Join(root, "ws")
	userDir = filepath.Join(root, "user")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "AGENTS.md"),
		[]byte("## Standing instructions\n\nKeep answers terse.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dpPath = filepath.Join(ws, "decision-patterns.md")
	if writeDP {
		if err := os.WriteFile(dpPath, []byte(tl2136DPContent), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return ws, userDir, dpPath
}

// tl2136Session: leading system + one user anchor turn + a bulk tail heavy
// enough that both a full fold and a range fold have real work.
func tl2136Session(system string) *agent.Session {
	sess := agent.NewSession(system)
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "anchor turn"})
	for i := range 20 {
		id := "bulk-" + string(rune('a'+i))
		sess.Add(provider.Message{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: id, Name: "read_file", Arguments: "{}"}}})
		sess.Add(provider.Message{Role: provider.RoleTool, ToolCallID: id, Name: "read_file", Content: strings.Repeat("line\n", 200)})
	}
	return sess
}

// tl2136CompactFixture mirrors compactFixture with a DP-aware reload closure.
func tl2136CompactFixture(t *testing.T, ws, userDir, system string, calls *atomic.Int64, dpPath string) (*Controller, *agent.Agent) {
	t.Helper()
	prov := &scriptedTurns{turns: [][]provider.Chunk{textTurn("summary"), textTurn("summary")}}
	exec := agent.New(prov, tool.NewRegistry(), tl2136Session(system), agent.Options{
		SessionPath:   filepath.Join(ws, "session.json"),
		ContextWindow: 10_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	c := New(Options{
		Executor:   exec,
		SessionDir: ws,
		Label:      "test",
		Memory:     memory.Load(memory.Options{CWD: ws, UserDir: userDir}),
		MemorySystemReload: func(withDuty bool) string {
			calls.Add(1)
			// tl2136 镜像 boot memoryReload：Compose + 尾块动态追加，固化
			// 文件每次重组现读（旧会话一次全量压缩后即生效）。
			rebuilt := memory.Compose("base prompt", memory.Load(memory.Options{CWD: ws, UserDir: userDir}))
			return agent.ApplyDecisionPatternsBlock(rebuilt, agent.DecisionPatternsSystemOptions{Enabled: true, Path: dpPath})
		},
	})
	return c, exec
}

// TestFullCompactionSurfacesDecisionPatternsBlock 覆盖验收 2（核心）：无块旧
// 会话 + 固化文件随后出现 → 一次全量压缩后 system prompt 恰含一份块。
func TestFullCompactionSurfacesDecisionPatternsBlock(t *testing.T) {
	ws, userDir, dpPath := tl2136Fixture(t, false) // 旧会话形态：固化文件尚不存在
	var calls atomic.Int64
	_, exec := tl2136CompactFixture(t, ws, userDir, "base prompt", &calls, dpPath)

	if before := exec.Session().Snapshot()[0].Content; tl2136CountBlocks(before) != 0 {
		t.Fatalf("old session must start without the block:\n%.400q", before)
	}

	// 固化链随后产出文件（tl2136 非目标：不改固化链本身）。
	if err := os.WriteFile(dpPath, []byte(tl2136DPContent), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := exec.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if calls.Load() == 0 {
		t.Fatal("full compaction did not fire the host state rebuild hook")
	}
	msgs := exec.Session().Snapshot()
	if len(msgs) == 0 || msgs[0].Role != provider.RoleSystem {
		t.Fatalf("no leading system message: %+v", msgs)
	}
	if got := tl2136CountBlocks(msgs[0].Content); got != 1 {
		t.Fatalf("after one full compaction the block must appear exactly once, got %d:\n%.600q", got, msgs[0].Content)
	}
	if !strings.Contains(msgs[0].Content, "从中断点续做") {
		t.Fatalf("the block must carry the freshly read solidified content:\n%.600q", msgs[0].Content)
	}
}

// TestPartialCompactionLeavesDecisionPatternsSystemIntact 覆盖验收 3（守护）：
// 局部（段）压缩不触发重建钩子——system prompt 逐字节不动，块恰一份仍在。
func TestPartialCompactionLeavesDecisionPatternsSystemIntact(t *testing.T) {
	ws, userDir, dpPath := tl2136Fixture(t, true)
	var calls atomic.Int64
	_, exec := tl2136CompactFixture(t, ws, userDir, tl2136SystemWithBlock, &calls, dpPath)

	before := exec.Session().Snapshot()
	if len(before) == 0 || tl2136CountBlocks(before[0].Content) != 1 {
		t.Fatalf("fixture must start with exactly one block:\n%.400q", before[0].Content)
	}
	systemBefore := before[0].Content

	// 锚 = canonical index 1 的 user 轮（index 0 是 system）；方向 after 的
	// 段摘要把锚之后的 bulk 折叠，system（前缀区）不在折叠面内。
	if err := exec.SummarizeFrom(context.Background(), 1); err != nil {
		t.Fatalf("SummarizeFrom (partial fold): %v", err)
	}

	if calls.Load() != 0 {
		t.Fatalf("partial compaction must not fire the rebuild hook (system is structurally untouched), calls=%d", calls.Load())
	}
	after := exec.Session().Snapshot()
	if len(after) == 0 || after[0].Role != provider.RoleSystem {
		t.Fatalf("no leading system message after partial fold: %+v", after)
	}
	if after[0].Content != systemBefore {
		t.Fatalf("partial compaction must not touch the system prompt byte-for-byte:\nbefore=%.200q\nafter =%.200q", systemBefore, after[0].Content)
	}
	if got := tl2136CountBlocks(after[0].Content); got != 1 {
		t.Fatalf("the block must survive a partial compaction exactly once, got %d:\n%.600q", got, after[0].Content)
	}
	// 局部压缩是投影式折叠：canonical 不缩（投影层收模型视图），真折叠证据 =
	// 投影有效且投影视图确实小于 canonical（防静默 no-op 假绿）。
	st := exec.ContextMaintenanceSnapshot()
	if !st.ProjectionValid || st.ProjectionVersion == 0 {
		t.Fatalf("partial fold must install a real projection: valid=%v version=%d", st.ProjectionValid, st.ProjectionVersion)
	}
	if st.ProjectedTokens >= st.CanonicalTokens {
		t.Fatalf("projected view must shrink below canonical (a real fold happened): projected=%d canonical=%d", st.ProjectedTokens, st.CanonicalTokens)
	}
}
