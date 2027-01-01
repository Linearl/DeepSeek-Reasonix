package agent

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/skill"
	"reasonix/internal/tool"
)

// tl2623 一等 agent 入口的验收对偶（A2 免 use_capability 委派 / A3 目录 /
// A4 续接透传 / A5 结构化回执 / A6 防重复 / A7 兼容面不动）。可见面本身
//（A1）在 internal/boot 的 provider-surface 测试钉住。

func newTestAgentTool(t *testing.T, prov provider.Provider, parentReg *tool.Registry) *AgentTool {
	t.Helper()
	// 只读派发要求父注册表至少有一件只读工具，否则只读注册表为空直接报错。
	if parentReg != nil && len(parentReg.Names()) == 0 {
		parentReg.Add(fakeTool{name: "read_file", readOnly: true})
	}
	task := newTestTaskTool(t, prov, parentReg, DefaultTaskSystemPrompt, "", "", nil)
	readOnly := NewReadOnlyTaskTool(task)
	return NewAgentTool(task, readOnly)
}

// newTestAgentToolWithLookup wires a live profile lookup on the underlying
// task tool, mirroring the boot wiring the call-time validation relies on.
func newTestAgentToolWithLookup(t *testing.T, prov provider.Provider, parentReg *tool.Registry, store *skill.Store) *AgentTool {
	t.Helper()
	agentTool := newTestAgentTool(t, prov, parentReg)
	if lookup := agentTool.task.ProfileNamesLookup(); lookup == nil {
		agentTool.task.profileLookup = func(name string) (ProfileDefinition, bool) {
			sk, ok := store.Read(name)
			if !ok || sk.RunAs != skill.RunSubagent {
				return ProfileDefinition{}, false
			}
			return ProfileFromSkill(sk), true
		}
	}
	return agentTool
}

func agentReceiptFromOutput(t *testing.T, out string) map[string]any {
	t.Helper()
	start := strings.Index(out, "<agent-receipt>")
	if start < 0 {
		t.Fatalf("no <agent-receipt> line in output:\n%s", out)
	}
	end := strings.Index(out[start:], "</agent-receipt>")
	if end < 0 {
		t.Fatalf("unterminated <agent-receipt> in output:\n%s", out)
	}
	var receipt map[string]any
	if err := json.Unmarshal([]byte(out[start+len("<agent-receipt>"):start+end]), &receipt); err != nil {
		t.Fatalf("receipt is not valid JSON: %v\n%s", err, out)
	}
	return receipt
}

// backgroundJobIDFromOutput extracts the "Started background task %q" job id
// (the generic extractJobID helper grabs the first quoted string, which the
// receipt line owns in agent results).
func backgroundJobIDFromOutput(t *testing.T, out string) string {
	t.Helper()
	const marker = `Started background task "`
	start := strings.Index(out, marker)
	if start < 0 {
		return ""
	}
	rest := out[start+len(marker):]
	if end := strings.Index(rest, `"`); end >= 0 {
		return rest[:end]
	}
	return ""
}

// A2/A5：provider-visible 一等入口直接派发（不经 use_capability），正文保持
// task 的既有形态，回试行携带结构化 agentId/status/resultReader。
func TestAgentDispatchRoutesToTaskWithoutUseCapability(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "found 3 callers of Foo"},
		{Type: provider.ChunkDone},
	}}
	agentTool := newTestAgentTool(t, sub, tool.NewRegistry())

	out, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"find callers of Foo"}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if strings.Contains(out, "use_capability") {
		t.Fatalf("dispatch must not route through use_capability:\n%s", out)
	}
	receipt := agentReceiptFromOutput(t, out)
	if id, _ := receipt["agentId"].(string); !strings.HasPrefix(id, "sa_") {
		t.Fatalf("receipt agentId = %v, want sa_ prefix", receipt["agentId"])
	}
	if receipt["status"] != "completed" {
		t.Fatalf("receipt status = %v, want completed", receipt["status"])
	}
	if receipt["agentType"] != "general" {
		t.Fatalf("receipt agentType = %v, want general", receipt["agentType"])
	}
	if receipt["resultReader"] != "read_subagent_result" {
		t.Fatalf("receipt resultReader = %v, want read_subagent_result", receipt["resultReader"])
	}
	if transcript, _ := receipt["transcript"].(string); transcript == "" {
		t.Fatalf("receipt transcript = %v, want a path", receipt["transcript"])
	}
	// 正文（既有 task 形态）原样保留在回试行之下。
	if !strings.Contains(out, "Subagent reference: sa_") || !strings.Contains(out, "found 3 callers of Foo") {
		t.Fatalf("body must keep the task result shape below the receipt:\n%s", out)
	}
	// 子代理拿到的是委派 prompt（隔离上下文），系统提示为 writer 默认。
	if sys := sub.lastReq.Messages[0]; sys.Role != provider.RoleSystem || sys.Content != DefaultTaskSystemPrompt {
		t.Fatalf("child system prompt = %+v, want writer default", sys)
	}
}

// A2 只读面：read_only=true 路由 ReadOnlyTaskTool，回执 readOnly=true，
// 子代理系统提示为只读默认。
func TestAgentReadOnlyDispatchRoutesToReadOnlyTask(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "survey complete"},
		{Type: provider.ChunkDone},
	}}
	agentTool := newTestAgentTool(t, sub, tool.NewRegistry())

	out, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"survey the tree","read_only":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	receipt := agentReceiptFromOutput(t, out)
	if receipt["readOnly"] != true {
		t.Fatalf("receipt readOnly = %v, want true", receipt["readOnly"])
	}
	if sys := sub.lastReq.Messages[0]; sys.Role != provider.RoleSystem || sys.Content != DefaultReadOnlyTaskSystemPrompt {
		t.Fatalf("child system prompt = %+v, want read-only default", sys)
	}
}

// A3：action=list 返回目录（状态 available/disabled + 硬上限），未知名字
// 走 unsupported 拒绝（调用时校验，会话中途禁用不改 prompt）。
func TestAgentListDirectoryStatuses(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "ok"},
		{Type: provider.ChunkDone},
	}}
	store := skill.New(skill.Options{HomeDir: t.TempDir(), ProjectRoot: t.TempDir()})
	agentTool := newTestAgentToolWithLookup(t, sub, tool.NewRegistry(), store)
	agentTool.WithAgentTypes(func() []AgentTypeEntry {
		return []AgentTypeEntry{
			{Name: "explore", Description: "read-only survey", Source: "skill"},
			{Name: "ghost", Description: "currently not loadable", Source: "skill"},
		}
	})

	out, err := agentTool.Execute(testTaskContext(), []byte(`{"action":"list"}`))
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	var dir struct {
		Agents []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"agents"`
		Limits struct {
			MaxSubagentDepth       int `json:"max_subagent_depth"`
			MaxSubagentConcurrency int `json:"max_subagent_concurrency"`
			MaxParallelWriters     int `json:"max_parallel_writers"`
		} `json:"limits"`
	}
	if err := json.Unmarshal([]byte(out), &dir); err != nil {
		t.Fatalf("list output is not valid JSON: %v\n%s", err, out)
	}
	statuses := map[string]string{}
	for _, row := range dir.Agents {
		statuses[row.Name] = row.Status
	}
	if statuses["explore"] != "available" {
		t.Fatalf("explore status = %q, want available (rows=%v)", statuses["explore"], dir.Agents)
	}
	if statuses["ghost"] != "disabled" {
		t.Fatalf("ghost status = %q, want disabled", statuses["ghost"])
	}
	if statuses["(default)"] != "available" {
		t.Fatalf("default row status = %q, want available", statuses["(default)"])
	}
	if dir.Limits.MaxSubagentDepth <= 0 || dir.Limits.MaxSubagentConcurrency <= 0 || dir.Limits.MaxParallelWriters <= 0 {
		t.Fatalf("limits must report the hard caps: %+v", dir.Limits)
	}

	// 未知类型定点查询：unsupported + 指出可用名单。
	if _, err := agentTool.Execute(testTaskContext(), []byte(`{"action":"list","agent_type":"nope"}`)); err == nil ||
		!strings.Contains(err.Error(), "unsupported") || !strings.Contains(err.Error(), "explore") {
		t.Fatalf("unknown agent_type list = %v, want unsupported error naming the directory", err)
	}
}

// 第 3 条调用时强制校验：未知 agent_type 拒绝派发；已知类型（explore 内置
// skill profile）透传为 profile 并以 skill body 作为子代理系统提示。
func TestAgentAgentTypeValidatedAtCallTime(t *testing.T) {
	sub := &mockProvider{name: "sub", streams: [][]provider.Chunk{
		{{Type: provider.ChunkText, Text: "survey done"}, {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "survey done"}, {Type: provider.ChunkDone}},
	}}
	store := skill.New(skill.Options{HomeDir: t.TempDir(), ProjectRoot: t.TempDir()})
	agentTool := newTestAgentToolWithLookup(t, sub, tool.NewRegistry(), store)
	agentTool.WithAgentTypes(func() []AgentTypeEntry {
		return []AgentTypeEntry{{Name: "explore", Description: "read-only survey", Source: "skill"}}
	})

	if _, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"x","agent_type":"nope"}`)); err == nil ||
		!strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unknown agent_type dispatch = %v, want unsupported rejection", err)
	}
	sk, ok := store.Read("explore")
	if !ok {
		t.Skip("explore builtin missing from the skill store")
	}
	out, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"survey the tree","agent_type":"explore"}`))
	if err != nil {
		t.Fatalf("explore dispatch: %v", err)
	}
	if !strings.Contains(out, "survey done") {
		t.Fatalf("explore dispatch output = %q", out)
	}
	if sys := sub.lastReq.Messages[0]; sys.Role != provider.RoleSystem || sys.Content != store.Prepare(sk).Body {
		t.Fatalf("child system prompt = %.80q, want the explore skill body", sys.Content)
	}
}

// A6：同一规范化 prompt 二次派发得到明确防重复提示；不同 prompt 不提示。
func TestAgentDuplicateDispatchNotice(t *testing.T) {
	sub := &mockProvider{name: "sub", streams: [][]provider.Chunk{
		{{Type: provider.ChunkText, Text: "first run"}, {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "second run"}, {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "third run"}, {Type: provider.ChunkDone}},
	}}
	agentTool := newTestAgentTool(t, sub, tool.NewRegistry())

	first, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"survey   the tree"}`))
	if err != nil {
		t.Fatalf("first dispatch: %v", err)
	}
	if strings.Contains(first, "DUPLICATE-DISPATCH") {
		t.Fatalf("first dispatch must not carry a duplicate notice:\n%s", first)
	}
	ref := subagentRefFromOutput(t, first)

	// 格式差异（大小写/空白）不改变规范化匹配。
	second, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"Survey\nthe\ttree"}`))
	if err != nil {
		t.Fatalf("second dispatch: %v", err)
	}
	if !strings.Contains(second, "DUPLICATE-DISPATCH notice") || !strings.Contains(second, ref) {
		t.Fatalf("repeat dispatch must name the earlier agentId in the notice:\n%s", second)
	}
	// 提示不阻断：第二次派发照常执行完成。
	if !strings.Contains(second, "second run") {
		t.Fatalf("duplicate notice must not block the dispatch:\n%s", second)
	}
	third, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"a different investigation entirely"}`))
	if err != nil {
		t.Fatalf("third dispatch: %v", err)
	}
	if strings.Contains(third, "DUPLICATE-DISPATCH") {
		t.Fatalf("different prompt must not trigger the notice:\n%s", third)
	}
}

// 第 5 条后台面：run_in_background 派发返回稳定 job id + agentId，后台防
// 重复提示随回执出现。
func TestAgentBackgroundDispatchReceipt(t *testing.T) {
	sub := &mockProvider{name: "sub", chunks: []provider.Chunk{
		{Type: provider.ChunkText, Text: "background answer"},
		{Type: provider.ChunkDone},
	}}
	agentTool := newTestAgentTool(t, sub, tool.NewRegistry())

	jm := jobs.NewManager(event.Discard)
	defer jm.Close()
	ctx := testTaskContext()
	ctx = jobs.WithSession(ctx, "parent-session")
	ctx = jobs.WithManager(ctx, jm)
	ctx = withCallContext(ctx, "call-agent-bg", event.Discard, nil, false)

	out, err := agentTool.Execute(ctx, []byte(`{"prompt":"long background investigation","run_in_background":true}`))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	receipt := agentReceiptFromOutput(t, out)
	if receipt["status"] != "background" {
		t.Fatalf("receipt status = %v, want background", receipt["status"])
	}
	if id, _ := receipt["agentId"].(string); !strings.HasPrefix(id, "sa_") {
		t.Fatalf("receipt agentId = %v, want sa_ prefix", receipt["agentId"])
	}
	jobID := backgroundJobIDFromOutput(t, out)
	if jobID == "" {
		t.Fatalf("no stable background job id in output:\n%s", out)
	}
	if !strings.Contains(out, "Do not duplicate this agent's work") {
		t.Fatalf("background receipt must carry the anti-duplication advisory:\n%s", out)
	}
	res := jm.WaitForSession(context.Background(), "parent-session", []string{jobID}, 5)
	if len(res) != 1 || res[0].Status != jobs.Done {
		t.Fatalf("background job result = %+v, want done", res)
	}
}

// A4：continue_from 透传——同一子代理第二次派发保留 child context（既有
// 机制经 agent 入口原样生效，语义面不动）。
func TestAgentContinueFromKeepsChildContext(t *testing.T) {
	sub := &mockProvider{name: "sub", streams: [][]provider.Chunk{
		{{Type: provider.ChunkText, Text: "first answer"}, {Type: provider.ChunkDone}},
		{{Type: provider.ChunkText, Text: "second answer"}, {Type: provider.ChunkDone}},
	}}
	reg := tool.NewRegistry()
	reg.Add(fakeTool{name: "read_file", readOnly: true})
	agentTool := newTestAgentTool(t, sub, reg)

	first, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"first task"}`))
	if err != nil {
		t.Fatalf("first dispatch: %v", err)
	}
	receipt := agentReceiptFromOutput(t, first)
	ref, _ := receipt["agentId"].(string)
	if ref == "" {
		t.Fatalf("receipt agentId missing:\n%s", first)
	}
	if cf, _ := receipt["continueFrom"].(string); cf != ref {
		t.Fatalf("receipt continueFrom = %v, want %q", receipt["continueFrom"], ref)
	}

	second, err := agentTool.Execute(testTaskContext(), []byte(`{"prompt":"second task","continue_from":"`+ref+`"}`))
	if err != nil {
		t.Fatalf("second dispatch: %v", err)
	}
	if !strings.Contains(second, "second answer") {
		t.Fatalf("second dispatch output = %q, want continued answer", second)
	}
	if len(sub.requests) != 2 {
		t.Fatalf("provider requests = %d, want 2", len(sub.requests))
	}
	msgs := sub.requests[1].Messages
	if len(msgs) < 4 {
		t.Fatalf("continued request messages = %+v, want prior transcript plus new task", msgs)
	}
	if !strings.Contains(msgs[1].Content, "first task") || msgs[2].Content != "first answer" || !strings.Contains(lastUser(sub.requests[1]), "second task") {
		t.Fatalf("continued request = %+v, want first task/answer preserved then second task", msgs)
	}
}

// 工具 schema 是静态面：目录名单（profile 名）不得进 schema（缓存稳定），
// 任务书参数齐备。
func TestAgentSchemaStaticFace(t *testing.T) {
	agentTool := newTestAgentTool(t, &mockProvider{name: "sub"}, tool.NewRegistry())
	agentTool.WithAgentTypes(func() []AgentTypeEntry {
		return []AgentTypeEntry{{Name: "explore", Description: "survey", Source: "skill"}}
	})
	schema := string(agentTool.Schema())
	for _, want := range []string{"agent_type", "read_only", "write_paths", "run_in_background", "continue_from", `"dispatch"`, `"list"`} {
		if !strings.Contains(schema, want) {
			t.Fatalf("agent schema missing %q:\n%s", want, schema)
		}
	}
	for _, forbidden := range []string{"explore", "general-purpose"} {
		if strings.Contains(schema, forbidden) {
			t.Fatalf("agent schema must stay static (no directory names): found %q", forbidden)
		}
	}
}

// 边界清单（tl2623）：只读子代理注册表无条件排除 agent（其 read_only=false
// 默认值会开出 writer 通道）；writer 子代理按深度门控保留。
func TestAgentEntrySubagentRegistryBoundaries(t *testing.T) {
	parent := tool.NewRegistry()
	agentTool := newTestAgentTool(t, &mockProvider{name: "sub"}, parent)
	parent.Add(agentTool)
	parent.Add(agentTool.readOnly) // read_only_task 在父面，嵌套只读委派靠它
	parent.Add(fakeTool{name: "read_file", readOnly: true})

	writerChild := SubagentToolRegistryForDepth(parent, nil, 1, 2)
	if _, ok := writerChild.Get("agent"); !ok {
		t.Fatal("writer child with depth budget must keep the agent entry (same recursion class as task)")
	}
	cappedChild := SubagentToolRegistryForDepth(parent, nil, 2, 2)
	if _, ok := cappedChild.Get("agent"); ok {
		t.Fatal("agent must drop at max_subagent_depth like task")
	}
	readOnlyChild := ReadOnlySubagentToolRegistry(parent, nil)
	if _, ok := readOnlyChild.Get("agent"); ok {
		t.Fatal("read-only child registry must exclude the agent entry unconditionally")
	}
	// 真正的越权面：还有深度余量的只读子代理（read_only_task 在场可嵌套），
	// agent 仍必须缺席——其 read_only=false 默认值会开出 writer 通道。
	readOnlyNested := ReadOnlySubagentToolRegistryForDepth(parent, nil, 1, 2)
	if _, ok := readOnlyNested.Get("read_only_task"); !ok {
		t.Fatal("sanity: nested read-only delegation must keep read_only_task")
	}
	if _, ok := readOnlyNested.Get("agent"); ok {
		t.Fatal("read-only child with depth budget must NOT get the agent entry (writer-dispatch channel)")
	}
	meta := SubagentMetaTools()
	found := false
	for _, name := range meta {
		if name == "agent" {
			found = true
		}
	}
	if !found {
		t.Fatal("agent must be in the subagent meta-tool strip list")
	}
}

// 描述面（工具自身可见面）：触发条件、防重复与续接指引在场（tl2624 的
// system prompt 面另行覆盖）。
func TestAgentDescriptionCarriesDelegationGuidance(t *testing.T) {
	desc := (&AgentTool{}).Description()
	for _, want := range []string{
		"multi-file investigations",
		"independent sub-tasks",
		"do not re-run the same searches yourself",
		`action="list"`,
		"continue_from",
		"send_message",
	} {
		if !strings.Contains(desc, want) {
			t.Fatalf("agent description missing %q:\n%s", want, desc)
		}
	}
}

// 防重复环有界：超过 agentDispatchHistoryLimit 后最旧记录被挤出。
func TestAgentDispatchHistoryBounded(t *testing.T) {
	agentTool := NewAgentTool(nil, nil)
	for i := 0; i < agentDispatchHistoryLimit+5; i++ {
		agentTool.recordDispatch(fmtPrompt(i), "", false, "")
	}
	agentTool.mu.Lock()
	got := len(agentTool.history)
	agentTool.mu.Unlock()
	if got != agentDispatchHistoryLimit {
		t.Fatalf("history length = %d, want %d", got, agentDispatchHistoryLimit)
	}
	if notice := agentTool.recordDispatch(fmtPrompt(0), "", false, ""); notice != "" {
		t.Fatalf("evicted prompt must not trigger a notice, got %q", notice)
	}
}

func fmtPrompt(i int) string {
	return normalizeDispatchPrompt("prompt-" + strconv.Itoa(i) + "-x")
}
