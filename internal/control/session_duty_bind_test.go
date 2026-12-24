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

// tl2450 会话职责 system prompt 注入控制面验收：
//   - A1（新会话首轮请求前注入）：空会话绑定已登记职责的路径 → leading
//     system prompt 恰含一份职责段——绑定发生在任何请求之前，无前缀缓存可
//     失效，新会话启动注入的落地面；
//   - A2 破坏即红（压缩前不注入）：带历史的旧会话绑定不注入；纯元数据写入
//     （set_session_purpose / 桌面 pump 形态）不改运行中会话的 prompt——
//     职责变更新增独立触发器即红；
//   - A2 后半 + A4（压缩后刷新注入 & 不破坏 # Memory 重建）：旧会话一次
//     全量压缩后职责段长出且恰一份，# Memory 区域仍在——走 endMaintenance
//     → rebuildHostState → MemorySystemReload 真通路，闭包镜像 boot
//     memoryReload 的职责段应用（真实 agent.ApplySessionDutySection）；
//   - A3（职责变更下一次刷新点生效）：改元数据后再压一次，新值在、旧值不在；
//   - tl-1194 保护条款①对偶：extension-owned base（baseOverridden）绑定钩子
//     跳过，扩展段不被职责段改写。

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
		MemorySystemReload: func() string {
			calls.Add(1)
			rebuilt := memory.Compose("base prompt", memory.Load(memory.Options{CWD: ws, UserDir: userDir}))
			// tl2450 镜像 boot memoryReload：职责段活路径现读现拼。
			return agent.ApplySessionDutySection(rebuilt, agent.SessionDutySection(exec.SessionPath()))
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
	// rebuildHostState（endMaintenance 收尾与 Resume 归一化共用的同一个刷新
	// 面实现；第二次全量压缩对已折叠会话是合法的 no-op 拒绝，不必再造史）。
	registerDuty(t, path, "改版后的职责")
	c.rebuildHostState()
	prompt = leadingSystem(t, exec)
	if got := dutyBlocks(prompt); got != 1 {
		t.Fatalf("re-composition must keep exactly one duty section, got %d:\n%.600q", got, prompt)
	}
	if !strings.Contains(prompt, "改版后的职责") || strings.Contains(prompt, "\n目的（purpose）：压缩面验收职责\n") {
		t.Fatalf("the duty change must land at the next refresh point without stale drift:\n%.600q", prompt)
	}
}
