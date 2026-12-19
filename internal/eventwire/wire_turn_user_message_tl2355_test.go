package eventwire

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/event"
)

// tl2355: the turn_started frame carries the user message that opens the turn
// (`userMessage`), so a remote frontend renders the user's own row the moment
// the turn starts instead of waiting for a history hydrate. Additive
// omitempty: emitters that cannot know the payload leave the key out
// entirely, so older ledgers and older frontends stay byte-compatible (两形态
// 兼容). The ledger round-trips Envelope.Event verbatim (wire struct JSON),
// so a replayed turn_started keeps the payload like MessageID/At do.
func TestToWireTurnStartedCarriesUserMessage(t *testing.T) {
	w := ToWire(event.Event{Kind: event.TurnStarted, UserMessage: &event.TurnUserMessage{
		ID: "01JZTL2355AAAAAAAAAAAAAAAA", Role: "user", Content: "帮我看下这个报错", Timestamp: 1766100000000,
	}})
	b, err := json.Marshal(w)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"userMessage":`) {
		t.Fatalf("wire JSON missing userMessage key: %s", s)
	}
	for _, key := range []string{`"id":`, `"role":"user"`, `"content":`, `"timestamp":`} {
		if !strings.Contains(s, key) {
			t.Fatalf("wire JSON userMessage missing %s: %s", key, s)
		}
	}
	var back Event
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.UserMessage == nil {
		t.Fatalf("wire round-trip lost userMessage: %s", s)
	}
	if back.UserMessage.ID != "01JZTL2355AAAAAAAAAAAAAAAA" || back.UserMessage.Content != "帮我看下这个报错" || back.UserMessage.Timestamp != 1766100000000 {
		t.Fatalf("wire round-trip userMessage = %+v", back.UserMessage)
	}
}

// 破坏即红对偶（wire 半边）：无 payload 的 turn_started（旧发射端 admission
// 帧 / host 自动轮）→ 键整体省略，旧 GC/旧账本字节兼容；撤 ToWire 的
// UserMessage 拷贝或改掉 omitempty → 本断言红。同时验证旧帧（不含
// userMessage 键的 JSON）解析不炸——向后兼容读侧。
func TestToWireTurnStartedWithoutUserMessageStaysLegacy(t *testing.T) {
	plain := ToWire(event.Event{Kind: event.TurnStarted, Status: event.TurnInProgress})
	pb, err := json.Marshal(plain)
	if err != nil {
		t.Fatalf("marshal plain: %v", err)
	}
	if strings.Contains(string(pb), "userMessage") {
		t.Fatalf("payload-free turn_started must omit userMessage: %s", pb)
	}

	// 旧帧读侧：legacy JSON（无 userMessage 键）解析不炸、字段零值。
	var back Event
	if err := json.Unmarshal(pb, &back); err != nil {
		t.Fatalf("legacy frame unmarshal: %v", err)
	}
	if back.UserMessage != nil {
		t.Fatalf("legacy frame must not synthesize userMessage: %+v", back.UserMessage)
	}
}
