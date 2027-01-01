package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2062 破坏即红对偶的构造器：给一个已构造的 Agent 手动安装「压缩投影覆盖」
// 运行态（与 commitSummaryProjection 安装的形态同构：ProjectionVersion>=1 且
// CoveredCount>0）。直接装配而非跑完整 compaction 链路，是为了把本文件钉在
// 「answer 组装层的检测与指针」这个修复面上——真压缩触发链路由
// TestRunSubAgentCompactedViewAppendsEvidencePointer（e2e，小窗口触发真折叠）
// 单独覆盖。
func installFoldedProjectionForTest(t *testing.T, sub *Agent, covered, version int) {
	t.Helper()
	sub.sess.compactionMu.Lock()
	sub.sess.compactionState = CompactionState{
		Projection: ContextProjection{
			ProjectionVersion: uint64(version),
			CoveredCount:      covered,
		},
	}
	sub.sess.compactionMu.Unlock()
}

func newEvidencePointerTestAgent(t *testing.T) *Agent {
	t.Helper()
	prov := &scriptedProvider{name: "p", turns: [][]provider.Chunk{
		{{Type: provider.ChunkText, Text: "final answer"}, {Type: provider.ChunkDone}},
	}}
	return New(prov, tool.NewRegistry(), NewSession("sys"), Options{}, event.Discard)
}

// 破坏即红主对偶：折叠态 answer 必须携带证据指针（header+投影读数+transcript
// 路径）；删除 appendCompactionEvidencePointer 或检测条件（投影覆盖）后第一段
// 断言必红。对偶面：未折叠（fresh）的 answer 保持逐字节不变——指针不得在无压
// 缩的短任务上空转刷存在感。
func TestCompactedSubagentAnswerCarriesEvidencePointer(t *testing.T) {
	const transcriptPath = `C:\sessions\subagents\sa_x.jsonl`

	folded := newEvidencePointerTestAgent(t)
	installFoldedProjectionForTest(t, folded, 42, 3)
	got := appendCompactionEvidencePointer("the answer", folded, transcriptPath)
	if !strings.Contains(got, compactionEvidencePointerHeader) {
		t.Fatalf("compacted answer lost the evidence pointer header: %q", got)
	}
	if !strings.Contains(got, "projection v3") || !strings.Contains(got, "first 42 canonical messages") {
		t.Fatalf("evidence pointer lost the compaction readout: %q", got)
	}
	if !strings.Contains(got, transcriptPath) {
		t.Fatalf("evidence pointer lost the transcript path: %q", got)
	}
	if !strings.HasPrefix(got, "the answer") {
		t.Fatalf("pointer must be appended after the answer, got %q", got)
	}

	// 对偶：无投影（本轮与继承均无折叠）不得附加指针。
	fresh := newEvidencePointerTestAgent(t)
	if got := appendCompactionEvidencePointer("the answer", fresh, transcriptPath); got != "the answer" {
		t.Fatalf("fresh answer must stay byte-identical, got %q", got)
	}
}

// 恢复路径组合（失败模式总纲⑤）：指针块只依赖「投影覆盖存在」，所以
// continue_from 继承的折叠态（loaded projection，本轮无新折叠）同样要指路；
// ephemeral run（无持久 transcript）指针缺席但不得 panic。
func TestEvidencePointerCoversContinuedAndEphemeralShapes(t *testing.T) {
	const transcriptPath = "/sessions/subagents/sa_cont.jsonl"

	continued := newEvidencePointerTestAgent(t)
	installFoldedProjectionForTest(t, continued, 7, 2)
	got := appendCompactionEvidencePointer("continued answer", continued, transcriptPath)
	if !strings.Contains(got, compactionEvidencePointerHeader) || !strings.Contains(got, "projection v2") {
		t.Fatalf("continued run with a loaded projection lost the pointer: %q", got)
	}

	foldedNoPath := newEvidencePointerTestAgent(t)
	installFoldedProjectionForTest(t, foldedNoPath, 7, 2)
	if got := appendCompactionEvidencePointer("ephemeral answer", foldedNoPath, "  "); got != "ephemeral answer" {
		t.Fatalf("ephemeral run (no persisted transcript) must keep the answer unchanged, got %q", got)
	}
	if got := appendCompactionEvidencePointer("nil agent answer", nil, transcriptPath); got != "nil agent answer" {
		t.Fatalf("nil agent must keep the answer unchanged, got %q", got)
	}
}

// 接线 + 分层断言：指针属于 prose 侧（host receipts 之前），G1 的 raw answer
// 通道记录的仍是 child 原文——host 后缀（completion report / 指针 / receipts）
// 都不得污染 parser 依赖的原文。receipts 侧是否非空取决于 child 的 evidence
// ledger（fresh agent 无 receipt → receipts 块为空），所以顺序断言只约束
// 「receipts 存在时指针必须在其前」。
func TestComposeSubagentAnswerAppendsPointerBeforeReceipts(t *testing.T) {
	sub := newEvidencePointerTestAgent(t)
	installFoldedProjectionForTest(t, sub, 9, 4)
	ctx := WithSubagentRawAnswerSink(context.Background())

	got := composeSubagentAnswer(ctx, "child prose", sub, WritePathSet{}, "task", "/sessions/subagents/sa_y.jsonl")

	if !strings.Contains(got, compactionEvidencePointerHeader) {
		t.Fatalf("composed answer lost the evidence pointer: %q", got)
	}
	prose, receipts := splitHostReceipts(got)
	if !strings.Contains(prose, compactionEvidencePointerHeader) {
		t.Fatalf("pointer must ride the prose side (before receipts), prose=%q receipts=%q", prose, receipts)
	}
	if receipts != "" {
		if !strings.Contains(receipts, hostReceiptsHeader) {
			t.Fatalf("receipts side malformed: %q", receipts)
		}
		if strings.Index(got, compactionEvidencePointerHeader) > strings.Index(got, hostReceiptsHeader) {
			t.Fatalf("pointer must precede host receipts, got %q", got)
		}
	}
	if raw := SubagentRawAnswer(ctx); raw != "child prose" {
		t.Fatalf("raw answer channel (G1) recorded %q, want the child's own prose only", raw)
	}

	// 对偶：无折叠时 composeSubagentAnswer 的其余形态零变化。
	fresh := newEvidencePointerTestAgent(t)
	plain := composeSubagentAnswer(ctx, "child prose", fresh, WritePathSet{}, "task", "/sessions/subagents/sa_z.jsonl")
	if strings.Contains(plain, compactionEvidencePointerHeader) {
		t.Fatalf("uncompacted run must not grow a pointer: %q", plain)
	}
}

// fleet 聚合场景：长 answer 的 preview 头尾保留机制必须让指针存活（指针在
// prose 末尾=tail 窗口内），ref 指引照旧。
func TestEvidencePointerSurvivesFleetAggregatePreview(t *testing.T) {
	sub := newEvidencePointerTestAgent(t)
	installFoldedProjectionForTest(t, sub, 5, 1)
	// ~45KB prose: comfortably past the 32KiB aggregate budget so the preview
	// truncation (head+tail window) actually fires.
	answer := composeSubagentAnswer(context.Background(),
		strings.Repeat("chatter. ", 5000), sub, WritePathSet{}, "task", "/sessions/subagents/sa_f.jsonl")

	out := formatBoundedSubagentAggregate("fleet:\n", []subagentAggregateItem{
		{header: "1. reader\n", status: "completed\n", answer: answer, ref: "sa_f"},
	})
	if !strings.Contains(out, "preview truncated") {
		t.Fatal("expected the prose to be truncated in this fixture")
	}
	if !strings.Contains(out, compactionEvidencePointerHeader) {
		t.Fatalf("fleet aggregate dropped the evidence pointer:\n%s", out)
	}
	if !strings.Contains(out, "sa_f.jsonl") {
		t.Fatalf("fleet aggregate lost the transcript path:\n%s", out)
	}
}

// runSubSession 接线面：ref+store 解析出 sessionPath；ephemeral/无 store 解析
// 为空（指针自动关闭）。
func TestSubagentTranscriptPathResolution(t *testing.T) {
	dir := t.TempDir()
	tt := &TaskTool{transcripts: NewSubagentStore(dir)}
	if got := tt.subagentTranscriptPath("sa_20260101_000000000_abc123"); got != filepath.Join(dir, "sa_20260101_000000000_abc123.jsonl") {
		t.Fatalf("transcript path = %q", got)
	}
	if got := tt.subagentTranscriptPath("  "); got != "" {
		t.Fatalf("empty ref must resolve to an empty path, got %q", got)
	}
	if got := (&TaskTool{}).subagentTranscriptPath("sa_20260101_000000000_abc123"); got != "" {
		t.Fatalf("missing store must resolve to an empty path, got %q", got)
	}
	if got := (*TaskTool)(nil).subagentTranscriptPath("sa_x"); got != "" {
		t.Fatalf("nil tool must resolve to an empty path, got %q", got)
	}
}

// bigEvidenceTool 每次调用返回 ~2KB 读数（e2e 夹具：渐进膨胀——单轮过大会在
// 折叠区域成形前就冲破 hard ceiling，渐进小步让第三轮请求前的可折叠前缀恰好
// 含早期工具读数 ≥minFoldTokens）。
type bigEvidenceTool struct{}

func (bigEvidenceTool) Name() string        { return "big_reader" }
func (bigEvidenceTool) Description() string { return "Read one chunk of evidence." }
func (bigEvidenceTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"chunk":{"type":"integer"}},"required":["chunk"]}`)
}
func (bigEvidenceTool) ReadOnly() bool { return true }
func (bigEvidenceTool) Execute(context.Context, json.RawMessage) (string, error) {
	return strings.Repeat("evidence detail ", 128), nil // ~2KB ≈ 500 billed tokens
}

// e2e（tl2062 验收主用例）：构造「长子代理真实触发会话压缩」。夹具利用
// scriptedProvider 的按调用序消费语义与渐进注入时序：
//   - 每个模型轮回「toolCall + 短文本」混合形态：被模型消费则继续调 big_reader
//     （每轮 +2KB）；被折叠的摘要请求消费则摘要=短文本（非空，经济性必过；
//     ChunkToolCall 在摘要流里只计数不阻断）。
//   - 时序推演（est≈0.25 token/char，window=8000，触发线=4000，RecentKeep=2
//     保留尾部 2 条）：每轮 +500 tokens，第 8 轮请求前首次跨线（est≈4074）。
//     此时 tl1713 yield 门：可折叠前缀≈3000 ≥ floor(min(8192, 8000/8)=1000)
//     且 ≥10%×source；残留≈26% ≤60% → 首试必过（不 park）。摘要输入≈3000+
//     指令 < 8000 窗口，admission 输出余量 ≈5000 ≥256 → 摘要请求放行落地。
//     （小窗口不可用：1500 窗口下摘要输入自身装不下 → 输出余量 76 <256 被拒，
//     折叠死锁——这也是生产窗口远大于测试窗口的原因。）
//   - 最后一个 turn 是纯文本 final：turns 用尽后 scriptedProvider 重复末轮，
//     run 以它为 final answer 结束。
//
// 折叠落地后回传 answer 必须自动附证据指针。去掉 appendCompactionEvidencePointer
// 或其检测条件后本用例必红。
func TestRunSubAgentCompactedViewAppendsEvidencePointer(t *testing.T) {
	workTurn := func(n int) []provider.Chunk {
		return []provider.Chunk{
			{Type: provider.ChunkToolCall, ToolCall: &provider.ToolCall{ID: fmt.Sprintf("call-%d", n), Name: "big_reader", Arguments: fmt.Sprintf(`{"chunk":%d}`, n)}},
			{Type: provider.ChunkText, Text: "reading more evidence…"},
			{Type: provider.ChunkDone},
		}
	}
	turns := make([][]provider.Chunk, 0, 18)
	for n := 1; n <= 17; n++ {
		turns = append(turns, workTurn(n))
	}
	turns = append(turns, []provider.Chunk{{Type: provider.ChunkText, Text: "final short answer"}, {Type: provider.ChunkDone}})
	prov := &scriptedProvider{name: "p", turns: turns}

	reg := tool.NewRegistry()
	reg.Add(bigEvidenceTool{})
	transcriptPath := filepath.Join(t.TempDir(), "subagents", "sa_e2e.jsonl")

	answer, err := RunSubAgentWithSession(withNoClosedLoop(context.Background()),
		prov, reg, NewSession("sys"), "long forensic investigation",
		Options{
			ContextWindow:          8000,
			CompactRatio:           0.5,
			RecentKeep:             2,
			EvidenceTranscriptPath: transcriptPath,
		}, event.Discard)
	if err != nil {
		t.Fatalf("RunSubAgentWithSession: %v", err)
	}
	if !strings.Contains(answer, compactionEvidencePointerHeader) {
		t.Fatalf("compacted subagent answer lost the evidence pointer (projection must have been installed mid-run): %q", answer)
	}
	if !strings.Contains(answer, transcriptPath) {
		t.Fatalf("evidence pointer lost the persisted transcript path: %q", answer)
	}
}
