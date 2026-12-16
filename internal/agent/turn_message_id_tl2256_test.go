package agent

import (
	"context"
	"testing"

	"reasonix/internal/provider"
)

// tl2256: announce 与落盘的时序桥——admission 点 mint 一次，emit 携带 + ctx
// stamp；run_loop 构建 user message 时消费。take-once 是承重细节：goal 续轮
// 从同源 ctx 派生后续 turn 的 ctx，若 id 不消费即清，第一轮的 id 会误盖到
// 续轮的不同消息上（异行同 id=身份体系腐蚀）。本文件钉 slot 语义三面：
//  ① stamp→take 取得一次、二次 take 空；
//  ② 未 stamp 的 ctx（旧调用方）take 恒空零影响；
//  ③ WithTurnUserMessageID("") no-op（不打占位 slot）。
//
// 破坏即红对偶：撤 run_loop 的 TakeTurnUserMessageID 消费（或改为 Peek 不
// 清空）→ ①的红半边（续轮误取）由 TestTakeOnceConsumesAcrossDerivedContexts
// 红；撤 stamp 桥 → control 层 emit 断言（inbox_user_input_test.go 家族扩展）
// 红。
func TestTakeTurnUserMessageIDTakesOnce(t *testing.T) {
	const id = "01JZTL2256AAAAAAAAAAAAAAAA"
	ctx := WithTurnUserMessageID(context.Background(), id)
	if got := PeekTurnUserMessageID(ctx); got != id {
		t.Fatalf("peek = %q, want %q", got, id)
	}
	if got := TakeTurnUserMessageID(ctx); got != id {
		t.Fatalf("take = %q, want %q", got, id)
	}
	if got := TakeTurnUserMessageID(ctx); got != "" {
		t.Fatalf("second take = %q, want empty (take-once)", got)
	}
	if got := PeekTurnUserMessageID(ctx); got != "" {
		t.Fatalf("peek after take = %q, want empty", got)
	}
}

func TestTakeTurnUserMessageIDEmptyContexts(t *testing.T) {
	if got := TakeTurnUserMessageID(context.Background()); got != "" {
		t.Fatalf("unstamped ctx take = %q, want empty", got)
	}
	if got := TakeTurnUserMessageID(nil); got != "" {
		t.Fatalf("nil ctx take = %q, want empty", got)
	}
	// 空 id stamp = no-op（不打占位 slot，后续 stamp 不被吞）。
	ctx := WithTurnUserMessageID(context.Background(), "")
	if got := TakeTurnUserMessageID(ctx); got != "" {
		t.Fatalf("empty-stamp take = %q, want empty", got)
	}
}

// 续轮形态：第一 turn 消费后，同源派生 ctx（WithX 包裹链）上的 take 恒空。
func TestTakeOnceConsumesAcrossDerivedContexts(t *testing.T) {
	const id = "01JZTL2256BBBBBBBBBBBBBBBBBBBBBBBB"
	root := WithTurnUserMessageID(context.Background(), id)
	derived := context.WithValue(root, struct{}{}, "decorations") // 模拟 orchestrator 链上追加
	if got := TakeTurnUserMessageID(derived); got != id {
		t.Fatalf("first turn take = %q, want %q", got, id)
	}
	continuation := context.WithValue(derived, struct{}{}, "continuation-turn")
	if got := TakeTurnUserMessageID(continuation); got != "" {
		t.Fatalf("continuation take = %q, want empty (must mint fresh)", got)
	}
}

// run_loop 供给面：预置 id 的 user message 进 AddBatch 后原样保留（mint 只填
// 空）——session_ids_test.go 已有 mutators pin，此处钉「announce 链路构造形态」
// 端到端：slot → message → AddBatch。
func TestPresetIDSurvivesAddBatchFromSlot(t *testing.T) {
	const id = "01JZTL2256CCCCCCCCCCCCCCCCCCCCCCCC"
	ctx := WithTurnUserMessageID(context.Background(), id)
	userMessage := provider.Message{
		Role: provider.RoleUser, Origin: provider.MessageOriginUser, Content: "hello",
		ID: TakeTurnUserMessageID(ctx),
	}
	if userMessage.ID != id {
		t.Fatalf("slot-fed id = %q, want %q", userMessage.ID, id)
	}
	s := NewSession("sys")
	s.AddBatch(userMessage)
	if s.Messages[1].ID != id {
		t.Fatalf("AddBatch overwrote preset id: got %q, want %q", s.Messages[1].ID, id)
	}
}
