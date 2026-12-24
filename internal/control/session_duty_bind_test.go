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

// tl2450 控制面验收：A1 首轮前注入、A2 压缩前不注入（红线）、A4 压缩后注入且
// # Memory 仍在、A3 变更下一次刷新点生效、tl-1194 条款①扩展段跳过。

func dutyFixture(t *testing.T) (ws, userDir string) {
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
	return ws, userDir
}

func registerDuty(t *testing.T, path, purpose string) {
	t.Helper()
	if _, err := agent.SetSessionPurpose(path, purpose); err != nil {
		t.Fatalf("SetSessionPurpose: %v", err)
	}
}

func dutyBlocks(prompt string) int {
	return strings.Count(prompt, "<session-duty>")
}

func leadingSystem(t *testing.T, exec *agent.Agent) string {
	t.Helper()
	msgs := exec.Session().Snapshot()
	if len(msgs) == 0 || msgs[0].Role != provider.RoleSystem {
		t.Fatalf("no leading system message: %+v", msgs)
	}
	return msgs[0].Content
}

// dutyBindFixture: fresh boot-like controller（仅 leading system 消息）+ 已登记
// 职责的路径。
func dutyBindFixture(t *testing.T, ws, purpose string) (*Controller, *agent.Agent, string) {
	t.Helper()
	path := filepath.Join(ws, "bound.jsonl")
	if purpose != "" {
		registerDuty(t, path, purpose)
	}
	exec := agent.New(&scriptedTurns{turns: [][]provider.Chunk{textTurn("ok")}}, tool.NewRegistry(),
		agent.NewSession("base prompt"), agent.Options{}, event.Discard)
	c := New(Options{Executor: exec, SessionDir: ws, Label: "test"})
	return c, exec, path
}

// A1：空会话绑定 → 首轮请求前 prompt 已含职责段。
func TestFreshBindInjectsSessionDutyBeforeFirstRequest(t *testing.T) {
	ws, _ := dutyFixture(t)
	c, exec, path := dutyBindFixture(t, ws, "派单验收线：核对台账与装机")

	c.SetFreshSessionPath(path)

	prompt := leadingSystem(t, exec)
	if got := dutyBlocks(prompt); got != 1 {
		t.Fatalf("fresh bind must carry exactly one duty section before the first request, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "派单验收线：核对台账与装机") {
		t.Fatalf("the duty section must carry the registered purpose:\n%.600q", prompt)
	}
}

// A1 边界：无职责会话绑定 → prompt 逐字节不变（零注入，铁律 2）。
func TestFreshBindWithoutRegisteredDutyLeavesPromptUntouched(t *testing.T) {
	ws, _ := dutyFixture(t)
	c, exec, path := dutyBindFixture(t, ws, "")

	c.SetFreshSessionPath(path)

	if got := leadingSystem(t, exec); got != "base prompt" {
		t.Fatalf("bind without a registered duty must leave the prompt byte-identical, got %.200q", got)
	}
}

// A2 红线前半：带历史的旧会话绑定不注入（刷新面之外不动运行中会话）。
func TestBindWithHistoryDoesNotInjectSessionDuty(t *testing.T) {
	ws, _ := dutyFixture(t)
	path := filepath.Join(ws, "bound.jsonl")
	registerDuty(t, path, "迟到的职责登记")

	exec := agent.New(&scriptedTurns{turns: [][]provider.Chunk{textTurn("ok")}}, tool.NewRegistry(),
		bulkHistorySession("base prompt"), agent.Options{}, event.Discard)
	c := New(Options{Executor: exec, SessionDir: ws, Label: "test"})

	c.SetSessionPath(path)

	if got := leadingSystem(t, exec); got != "base prompt" {
		t.Fatalf("a conversation with history must not gain the duty section at bind time:\n%.400q", got)
	}
}

// A2 红线后半：纯元数据写入（运行中会话的 set_session_purpose 形态）不改 prompt。
func TestMetadataWriteAloneNeverRewritesPrompt(t *testing.T) {
	ws, _ := dutyFixture(t)
	c, exec, path := dutyBindFixture(t, ws, "")

	c.SetFreshSessionPath(path)
	before := leadingSystem(t, exec)

	registerDuty(t, path, "运行中途登记的职责")

	if got := leadingSystem(t, exec); got != before {
		t.Fatalf("a metadata write alone must never rewrite the running prompt:\nbefore=%.200q\ngot   =%.200q", before, got)
	}
}

// tl-1194 保护条款①对偶：extension-owned base 下绑定钩子跳过。
func TestExtensionOwnedBaseSkipsDutyBind(t *testing.T) {
	ws, _ := dutyFixture(t)
	c, exec, path := dutyBindFixture(t, ws, "扩展会话的职责")

	c.ApplyExtensionSystemPrompt("extension owned base")

	c.SetFreshSessionPath(path)

	if got := leadingSystem(t, exec); got != "extension owned base" {
		t.Fatalf("an extension-owned base must not be rewritten at bind (tl-1194 clause 1):\n%.400q", got)
	}
}

// dutyCompactFixture: 旧会话形态（bulk 历史、prompt 无职责段）+ 镜像 boot
// memoryReload 的重组闭包（含真实职责段应用，活路径取 executor.SessionPath）。
func dutyCompactFixture(t *testing.T, ws, userDir string, calls *atomic.Int64) (*Controller, *agent.Agent, string) {
	t.Helper()
	path := filepath.Join(ws, "session.json")
	prov := &scriptedTurns{turns: [][]provider.Chunk{textTurn("summary"), textTurn("summary")}}
	exec := agent.New(prov, tool.NewRegistry(), bulkHistorySession("base prompt"), agent.Options{
		SessionPath:   path,
		ContextWindow: 10_000, CompactRatio: 0.8, RecentKeep: 2,
	}, event.Discard)
	c := New(Options{
		Executor:   exec,
		SessionDir: ws,
		Label:      "test",
		Memory:     memory.Load(memory.Options{CWD: ws, UserDir: userDir}),
		MemorySystemReload: func(withDuty bool) string {
			calls.Add(1)
			rebuilt := memory.Compose("base prompt", memory.Load(memory.Options{CWD: ws, UserDir: userDir}))
			// tl2450 镜像 boot memoryReload：职责段按重组来源门控——压缩收尾
			// (withDuty) 才现读现拼，其余面 strip-only（A2 红线）。
			section := ""
			if withDuty {
				section = agent.SessionDutySection(exec.SessionPath())
			}
			return agent.ApplySessionDutySection(rebuilt, section)
		},
	})
	return c, exec, path
}

// A2 后半 + A4 + A3：压缩后注入、# Memory 仍在、变更下一次压缩生效。
func TestFullCompactionSurfacesSessionDutyAndKeepsMemoryRegion(t *testing.T) {
	ws, userDir := dutyFixture(t)
	var calls atomic.Int64
	c, exec, path := dutyCompactFixture(t, ws, userDir, &calls)

	// 旧会话形态：职责元数据随后登记（「创建即注册」之前已存在的会话）。
	registerDuty(t, path, "压缩面验收职责")

	if err := exec.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	if calls.Load() == 0 {
		t.Fatal("full compaction did not fire the host state rebuild hook")
	}
	prompt := leadingSystem(t, exec)
	if got := dutyBlocks(prompt); got != 1 {
		t.Fatalf("after one full compaction the duty section must appear exactly once, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "压缩面验收职责") {
		t.Fatalf("the duty section must carry the registered purpose:\n%.600q", prompt)
	}
	// A4：职责段不破坏 # Memory 重建——重组产物仍含 memory 区域。
	if !strings.Contains(prompt, "# Memory") {
		t.Fatalf("post-compaction rebuild must keep the # Memory region (tl-1194):\\n%.600q", prompt)
	}

	// A3：职责变更 → 下一次刷新点生效，旧值不漂移。第二次刷新直接走
	// rebuildHostState(true)（白盒模拟压缩收尾钩子——withDuty=true 的唯一生产
	// 入口；第二次全量压缩对已折叠会话是合法的 no-op 拒绝，不必再造史）。
	registerDuty(t, path, "改版后的职责")
	c.rebuildHostState(true)
	prompt = leadingSystem(t, exec)
	if got := dutyBlocks(prompt); got != 1 {
		t.Fatalf("re-composition must keep exactly one duty section, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "改版后的职责") || strings.Contains(prompt, "\n目的（purpose）：压缩面验收职责\n") {
		t.Fatalf("the duty change must land at the next refresh point without stale drift:\n%.600q", prompt)
	}
}

// A2 新反例（20261224 口径收紧，用户拍板）：非压缩性 Resume 重组不注入职责段
// ——走真通路 Resume → selfHealAfterResume → rebuildHostState(false) →
// reload(false)（tl1735 的 resume 归一化面），已登记职责的旧会话在首次 Resume
// 后 prompt 不得含职责段；压缩收尾面（rebuildHostState(true)）之后才长出。
// 破坏即红：把 Resume 面改回 withDuty=true（或删掉来源门控）本用例红。
func TestNonCompactionResumeKeepsSessionDutyOut(t *testing.T) {
	ws, userDir := dutyFixture(t)
	var calls atomic.Int64
	c, exec, path := dutyCompactFixture(t, ws, userDir, &calls)

	// 职责在 Resume 之前已登记（旧会话带既有职责打开的形态）。
	registerDuty(t, path, "首次 Resume 不得注入的职责")

	// 真通路：Resume（内部 selfHealAfterResume → rebuildHostState(false)）。
	c.Resume(exec.Session(), path)

	if got := leadingSystem(t, exec); dutyBlocks(got) != 0 {
		t.Fatalf("a non-compaction resume recomposition must NOT surface the duty section (A2 red line):\n%.600q", got)
	}

	// 对照：同一会话压缩收尾面（withDuty=true 的唯一生产入口）后职责段长出。
	c.rebuildHostState(true)
	prompt := leadingSystem(t, exec)
	if got := dutyBlocks(prompt); got != 1 {
		t.Fatalf("the compaction face must compose the duty section exactly once, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "首次 Resume 不得注入的职责") {
		t.Fatalf("the duty section must carry the registered purpose:\n%.600q", prompt)
	}
}
