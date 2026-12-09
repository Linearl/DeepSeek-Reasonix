package agent

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// A conversation rewind that only removes tail messages must keep the fold
// usable: the covered prefix is byte-identical, so the projection stays valid
// for the shorter transcript and the model-visible view keeps the compacted
// size instead of ballooning back to the pre-compaction transcript and
// re-paying a full summary.
func TestTailOnlyRewindKeepsCompactedView(t *testing.T) {
	const window = 10_000
	big := strings.Repeat("line\n", 200)
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "system"},
		{Role: provider.RoleUser, Content: "first task"},
	}
	for i := range 40 {
		id := fmt.Sprintf("old-%d", i)
		msgs = append(msgs,
			provider.Message{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: id, Name: "read_file", Arguments: "{}"}}},
			provider.Message{Role: provider.RoleTool, ToolCallID: id, Name: "read_file", Content: big},
		)
	}
	msgs = append(msgs,
		provider.Message{Role: provider.RoleUser, Content: "recent question"},
		provider.Message{Role: provider.RoleAssistant, Content: "recent answer"},
	)
	sess := &Session{Messages: msgs}
	a := New(&fakeProvider{reply: "structured digest"}, tool.NewRegistry(), sess, Options{
		ContextWindow: window,
		CompactRatio:  0.80,
		RecentKeep:    2,
		ArchiveDir:    t.TempDir(),
	}, event.Discard)

	fold := a.compactTrigger()
	before := estimateMessagesTokens(provider.ModelMessages(sess.Messages))
	if before < fold {
		t.Fatalf("fixture estimates %d tokens, below the fold trigger %d", before, fold)
	}
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("compact: %v", err)
	}
	if after := projectionTokens(a); after >= fold {
		t.Fatalf("compacted view %d tokens still at or above fold %d", after, fold)
	}

	a.sess.compactionMu.Lock()
	saved := a.sess.compactionState
	a.sess.compactionMu.Unlock()

	// tl2152: 权威摘要尾部追加占 canonical 末槽——对「折时保护区」的末交换
	// 做 prefix 回退会切进摘要槽（covered 溢出=合法失效，回退语义不变）。
	// 本测试的真前提是「尾回退不动覆盖区」：折后新增一轮再回退该轮——
	// covered 与摘要槽都在边界之下，覆盖区零触碰。
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "post-fold recent question"})
	sess.Add(provider.Message{Role: provider.RoleAssistant, Content: "post-fold recent answer"})
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()

	// Rewind past the post-fold exchange — a tail-only truncation.
	boundary := len(canonical) - 2
	sess.Rewrite(canonical[:boundary], "rewind_truncate")
	truncated, _ := a.sess.conversation.snapshotMessagesVersion()

	if !projectionContentValid(saved, truncated) {
		t.Fatal("tail-only truncation must keep the projection valid")
	}
	view := provider.ModelMessages(modelVisibleFromProjection(saved.Projection, truncated))
	if after := estimateMessagesTokens(view); after >= fold {
		t.Fatalf("spliced view %d tokens ballooned past the fold trigger %d", after, fold)
	}
	for _, m := range view {
		if m.Content == "post-fold recent answer" || m.Content == "post-fold recent question" {
			t.Fatal("rewound message still visible in the spliced view")
		}
	}
	// 权威摘要仍在视图恰一份（回退未触碰折叠区；按键去重剥 canonical 副本——
	// 本例摘要槽在回退边界之下，canonical 本就不再有副本）。
	if got := countRangesSummaries(view); got != 1 {
		t.Fatalf("compacted view must keep exactly one summary after the tail rewind, got %d", got)
	}
}
