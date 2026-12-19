package agent

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2355: the run-loop chain (synchronous inbox/bot/ACP turns and bare agent
// runs — the chains that never Begin the controller ledger, so their
// turn_started frames are the ONLY ones that reach the wire) rides the opening
// user message on TurnStarted. The frame's ID must be the SAME pre-minted id
// (tl2256 slot) the appended transcript row carries — one identity across the
// announce, the frame and the hydrate page. The controller admission chain
// suppresses this frame as a duplicate transition, so filling it here cannot
// double-deliver there.
func TestRunLoopTurnStartedCarriesUserMessage(t *testing.T) {
	const id = "01JZTL2355DDDDDDDDDDDDDDDDDDDDDDDD"
	ctx := WithTurnUserMessageID(context.Background(), id)
	prov := &scriptedProvider{name: "p", turns: [][]provider.Chunk{
		{{Type: provider.ChunkText, Text: "ok"}, {Type: provider.ChunkDone}},
	}}
	var starts []event.Event
	sink := event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnStarted {
			starts = append(starts, e)
		}
	})
	sess := NewSession("")
	a := New(prov, tool.NewRegistry(), sess, Options{}, sink)

	if err := a.Run(ctx, "帮我看下这个报错"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(starts) != 1 {
		t.Fatalf("turn_started frames = %d, want exactly one", len(starts))
	}
	um := starts[0].UserMessage
	if um == nil {
		t.Fatalf("run-loop turn_started carries no userMessage")
	}
	if um.ID != id || um.Role != "user" || um.Content != "帮我看下这个报错" || um.Timestamp <= 0 {
		t.Fatalf("run-loop userMessage = %+v, want id=%s role=user content=原文 timestamp>0", um, id)
	}
	// 身份闸对偶：落盘行与帧共用同一枚 id（announce 已由 control 层钉住）。
	var rowID string
	for _, m := range sess.Messages {
		if m.Role == provider.RoleUser && m.RawContent == "帮我看下这个报错" {
			rowID = m.ID
		}
	}
	if rowID != id {
		t.Fatalf("transcript user row id = %q, want the frame's %q (双绘身份闸)", rowID, id)
	}
}

// 破坏即红对偶（id 复用半边）：帧若重新 Take（或在帧后再 Take 一次），落盘行
// 的 slot 已被消费 → 落盘 id 空、帧 id 独占——身份闸断裂。本断言钉「帧与行
// 同一枚」；撤 run_loop 的提前 take 共用（帧里 Take、行里再 Take）→ 上一个
// 测试的 rowID 断言红，本测试钉续轮形态：slot 已空的 ctx（goal continuation）
// 帧与行都不带 id，仍允许 mint fresh。
func TestRunLoopTurnStartedContinuationHasNoID(t *testing.T) {
	prov := &scriptedProvider{name: "p", turns: [][]provider.Chunk{
		{{Type: provider.ChunkText, Text: "ok"}, {Type: provider.ChunkDone}},
	}}
	var starts []event.Event
	sink := event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnStarted {
			starts = append(starts, e)
		}
	})
	sess := NewSession("")
	a := New(prov, tool.NewRegistry(), sess, Options{}, sink)

	// Slot already consumed upstream (the first turn of a derived chain took
	// it): continuation turns see empty and mint fresh at append.
	consumed := WithTurnUserMessageID(context.Background(), "01JZTL2355EEEEEEEEEEEEEEEEEEEEEEEE")
	TakeTurnUserMessageID(consumed)
	if err := a.Run(consumed, "continuation nudge"); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(starts) != 1 {
		t.Fatalf("turn_started frames = %d, want exactly one", len(starts))
	}
	um := starts[0].UserMessage
	if um == nil {
		t.Fatal("continuation turn_started still carries a userMessage payload")
	}
	if um.ID != "" {
		t.Fatalf("continuation userMessage ID = %q, want empty (mint fresh at append)", um.ID)
	}
	if !strings.Contains(um.Content, "continuation nudge") {
		t.Fatalf("continuation userMessage content = %q, want the raw input", um.Content)
	}
}
