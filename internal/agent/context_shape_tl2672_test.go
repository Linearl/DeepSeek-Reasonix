package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2672ShapeFixture 构造覆盖全部统计面的合成 transcript：system / user
// （含 execution-policy 尾、CJK）/ assistant（reasoning、合法 tool call、
// 空参数 call、ServerSearch、ResponsesItems、images）/ tool 结果 / LocalOnly
// 显示行。消息走 Session.Add 漏斗（带 ID、喂增量表）——正常会话形态。
func tl2672ShapeFixture(t *testing.T, turns int) (*Agent, *Session) {
	t.Helper()
	sess := NewSession("system prompt for the tl2672 shape fixture 中文")
	policyTail := "\n\n<execution-policy>never auto-approve</execution-policy>"
	for i := 0; i < turns; i++ {
		sess.Add(provider.Message{
			Role:    provider.RoleUser,
			Content: fmt.Sprintf("turn %d 中文内容 with ascii bulk to give the estimator real bytes to walk", i) + policyTail,
		})
		sess.Add(provider.Message{
			Role:             provider.RoleAssistant,
			Content:          fmt.Sprintf("reply %d with 中文 and more bulk", i),
			ReasoningContent: fmt.Sprintf("thinking through turn %d", i),
			ToolCalls: []provider.ToolCall{
				{ID: fmt.Sprintf("call-%d-a", i), Name: "read_file", Arguments: `{"path":"a.go"}`},
				{ID: fmt.Sprintf("call-%d-b", i), Name: "wait", Arguments: ""},
			},
		})
		sess.Add(provider.Message{
			Role:       provider.RoleTool,
			ToolCallID: fmt.Sprintf("call-%d-a", i),
			Name:       "read_file",
			Content:    fmt.Sprintf("tool result %d payload", i),
		})
		sess.Add(provider.Message{
			Role:         provider.RoleUser,
			Content:      fmt.Sprintf("follow-up %d", i),
			ServerSearch: []provider.ServerSearchCall{{ID: "s1", Query: "中文 query", Results: []provider.ServerSearchHit{{Title: "hit 中文", URL: "https://example.com/x"}}}},
		})
	}
	// LocalOnly 显示行（投影剔除，两条统计线都必须忽略它）。
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "local only display row", LocalOnly: true})
	ag := New(nil, tool.NewRegistry(), sess, Options{ContextWindow: 1_000_000}, event.Discard)
	return ag, sess
}

// TestTL2672ShapeMemoParity 是增量读数的对账契约（破坏即红①）：统计线
// （漏斗/重建共享 msgShapePartsOf）与权威全量线（estimatedVisibleRequestTokens
// / charsOfMessages）必须在追加前后逐字节同值。统计线漂移、表漏喂、读路径
// 走错线——任何一种实现错误都在这里红。
func TestTL2672ShapeMemoParity(t *testing.T) {
	ag, sess := tl2672ShapeFixture(t, 40)
	visible := ag.modelVisibleMessages()

	wantTokens := ag.estimatedVisibleRequestTokens(visible)
	wantChars := int64(charsOfMessages(visible))
	view, ok := ag.estimatedVisibleRequestTokensMemo(visible)
	if !ok {
		t.Fatalf("incremental estimate refused on a plain healthy session")
	}
	if view.tokens != wantTokens || view.compactChars != wantChars {
		t.Fatalf("pre-append parity: incremental (tokens=%d chars=%d) vs full (tokens=%d chars=%d)",
			view.tokens, view.compactChars, wantTokens, wantChars)
	}

	// 追加若干轮后仍逐字节同值——漏斗增量喂入的条目必须与重建等价。
	for i := 0; i < 5; i++ {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("appended %d with extra bulk 中文", i)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("appended reply %d", i)})
	}
	visible = ag.modelVisibleMessages()
	wantTokens = ag.estimatedVisibleRequestTokens(visible)
	wantChars = int64(charsOfMessages(visible))
	view, ok = ag.estimatedVisibleRequestTokensMemo(visible)
	if !ok {
		t.Fatalf("incremental estimate refused after appends")
	}
	if view.tokens != wantTokens || view.compactChars != wantChars {
		t.Fatalf("post-append parity: incremental (tokens=%d chars=%d) vs full (tokens=%d chars=%d)",
			view.tokens, view.compactChars, wantTokens, wantChars)
	}

	// 重写（compaction commit / rewind 形态）后表戳失配 → 重建 → 仍同值。
	kept := sess.Snapshot()
	sess.Rewrite(kept[:len(kept)/2], "tl2672 rewrite probe")
	visible = ag.modelVisibleMessages()
	wantTokens = ag.estimatedVisibleRequestTokens(visible)
	wantChars = int64(charsOfMessages(visible))
	view, ok = ag.estimatedVisibleRequestTokensMemo(visible)
	if !ok {
		t.Fatalf("incremental estimate refused after rewrite")
	}
	if view.tokens != wantTokens || view.compactChars != wantChars {
		t.Fatalf("post-rewrite parity: incremental (tokens=%d chars=%d) vs full (tokens=%d chars=%d)",
			view.tokens, view.compactChars, wantTokens, wantChars)
	}
}

// TestTL2672ShapeMemoParityPerMessagePolicy 把单条统计线对到权威
// requestCalibrationTextShape：同一消息 × 四种 SharedWindowInputPolicy，
// msgShapePartsOf + calibrationCounts 组合必须与权威线的单条段贡献同值
//（policy 只切换 reasoning/items/search 的计入，base 组恒定）。
func TestTL2672ShapeMemoParityPerMessagePolicy(t *testing.T) {
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "system 中文"},
		{Role: provider.RoleUser, Content: "user 中文 bulk" + "\n\n<execution-policy>x</execution-policy>"},
		{Role: provider.RoleAssistant, Content: "assistant 中文", ReasoningContent: "thinking 中文",
			ToolCalls: []provider.ToolCall{{ID: "c1", Name: "t", Arguments: `{"a":1}`}}},
		{Role: provider.RoleAssistant, Content: "no calls", ReasoningContent: "dangling reasoning"},
		{Role: provider.RoleUser, Content: "search carrier",
			ServerSearch: []provider.ServerSearchCall{{ID: "s", Query: "q 中文"}}},
		{Role: provider.RoleUser, Content: "items carrier", ResponsesItems: []json.RawMessage{json.RawMessage(`{"type":"x"}`)}},
		{Role: provider.RoleUser, Content: "local", LocalOnly: true},
	}
	policies := []provider.SharedWindowInputPolicy{
		{},
		{ReplaysOrdinaryReasoning: true},
		{ReplaysResponsesItems: true},
		{ReplaysOrdinaryReasoning: true, ReplaysResponsesItems: true},
	}
	for _, policy := range policies {
		for _, m := range msgs {
			// 权威线输入走同一 per-msg normalize 链（RepairRejectedArguments →
			// ModelMessages → user 尾剥离），与 partsOf 的统计线同序。
			wire := provider.RepairRejectedArguments([]provider.Message{m})
			wire = provider.ModelMessages(wire)
			if len(wire) > 0 && wire[0].Role == provider.RoleUser {
				wire[0].Content = reTrailingExecutionPolicy.ReplaceAllString(wire[0].Content, "")
			}
			parts := msgShapePartsOf(m)
			gotChars, gotRunes, gotBytes := parts.calibrationCounts(policy)
			wantChars, wantRunes, wantBytes := requestCalibrationTextShape(provider.Request{Messages: wire}, policy)
			if gotChars != wantChars || gotRunes != wantRunes || gotBytes != wantBytes {
				t.Fatalf("policy %+v msg %q: parts (%d,%d,%d) vs authoritative (%d,%d,%d)",
					policy, m.Content, gotChars, gotRunes, gotBytes, wantChars, wantRunes, wantBytes)
			}
			if wantCompact := int64(msgChars(m)); parts.compactChars != wantCompact {
				t.Fatalf("msg %q: compact chars = %d, want %d", m.Content, parts.compactChars, wantCompact)
			}
		}
	}
}

// TestTL2672ShapeMemoRefusesSuspectArgs 钉 fail-open：非空非法 JSON 参数的
// never-ran 修复是跨消息判定，表统计线不可信——memo 变体必须拒绝（ok=false），
// 调用方回退全量。回归防护：把 suspect 会话静默当健康表用会让读数漂移。
func TestTL2672ShapeMemoRefusesSuspectArgs(t *testing.T) {
	sess := NewSession("system")
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "seed"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "bad call",
		ToolCalls: []provider.ToolCall{{ID: "c1", Name: "t", Arguments: `{not json`}}})
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "tail"})
	ag := New(nil, tool.NewRegistry(), sess, Options{ContextWindow: 1_000_000}, nil)
	visible := ag.modelVisibleMessages()
	if _, ok := ag.estimatedVisibleRequestTokensMemo(visible); ok {
		t.Fatalf("memo served a suspect-args table; must fail open to the full estimate")
	}
	if want := ag.estimatedVisibleRequestTokens(visible); want <= 0 {
		t.Fatalf("full estimate = %d, want a real number", want)
	}
}

// TestTL2672ShapeTableClearKeepsReadExact 钉「表是纯缓存」：清掉增量表后
// 读数必须与表在场完全一致（fail-open 全量），并且下一次读自动重建表。
// 「跳过增量更新」类实现错误（漏喂/错喂）在该契约下只会退化为慢，读数
// 不会漂移——对账（Parity）负责红掉漂移，这里红掉「清缓存改变读数」。
func TestTL2672ShapeTableClearKeepsReadExact(t *testing.T) {
	ag, sess := tl2672ShapeFixture(t, 20)
	visible := ag.modelVisibleMessages()
	withTable, ok := ag.estimatedVisibleRequestTokensMemo(visible)
	if !ok {
		t.Fatalf("incremental estimate refused")
	}
	sess.invalidateShapeTable()
	visible = ag.modelVisibleMessages()
	withoutTable, ok := ag.estimatedVisibleRequestTokensMemo(visible)
	if !ok {
		t.Fatalf("incremental estimate refused after table clear")
	}
	if withTable.tokens != withoutTable.tokens || withTable.compactChars != withoutTable.compactChars {
		t.Fatalf("cleared table changed the reading: %d/%d vs %d/%d",
			withTable.tokens, withTable.compactChars, withoutTable.tokens, withoutTable.compactChars)
	}
	// gauge 主入口在无表时也必须自愈（ContextUsedTokens 首读即重建）。
	if got := ag.ContextUsedTokens(); got != withTable.tokens {
		t.Fatalf("ContextUsedTokens after clear = %d, want %d", got, withTable.tokens)
	}
}

// TestTL2672ReadingsTrackAppends 是漂移红的正向形式：事件追加必须推动读数
// 增长——若实现把读数错误缓存（读数不随事件更新），这里红。同时对账
// agent 侧 memo（contextUsage）在每次 key 移动后给的是新值。
func TestTL2672ReadingsTrackAppends(t *testing.T) {
	ag, sess := tl2672ShapeFixture(t, 10)
	before := ag.ContextUsedTokens()
	big := strings.Repeat("payload ", 2000)
	sess.Add(provider.Message{Role: provider.RoleUser, Content: big})
	after := ag.ContextUsedTokens()
	if after <= before {
		t.Fatalf("gauge did not grow after a large append: %d -> %d", before, after)
	}
	snap := ag.ContextMaintenanceSnapshot()
	if snap.ProjectedTokens <= 0 || snap.CanonicalTokens < snap.ProjectedTokens {
		t.Fatalf("maintenance snapshot drifted: canonical=%d projected=%d", snap.CanonicalTokens, snap.ProjectedTokens)
	}
}
