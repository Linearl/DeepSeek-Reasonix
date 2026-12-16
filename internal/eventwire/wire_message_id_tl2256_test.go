package eventwire

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/event"
)

// tl2256: the user_input frame carries the transcript message's durable id
// (`messageId`). Additive omitempty: emitters that cannot know the id yet omit
// the key entirely, so older ledgers and older frontends stay byte-compatible
// (两形态兼容). The ledger round-trips Envelope.Event verbatim (wire struct
// JSON), so a replayed user_input carries the SAME id its live emission did —
// one identity across the live, replay and hydrate channels (MergedSegments /
// At precedent).
func TestToWireUserInputCarriesMessageID(t *testing.T) {
	const msgID = "01JZTL2256AAAAAAAAAAAAAAAA"
	w := ToWire(event.Event{Kind: event.UserInput, Text: "persisted question", ItemID: "item-1", MessageID: msgID})
	b, err := json.Marshal(w)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"messageId":`) {
		t.Fatalf("wire JSON missing messageId key: %s", s)
	}
	var back Event
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.MessageID != msgID {
		t.Fatalf("wire round-trip MessageID = %q, want %q", back.MessageID, msgID)
	}

	// 破坏即红对偶（wire 半边）：无 id 发射端 → 键整体省略（旧前端/旧账本字节
	// 兼容面）；撤 ToWire 的 MessageID 拷贝 → 本断言红。
	plain := ToWire(event.Event{Kind: event.UserInput, Text: "legacy announce", ItemID: "plain-1"})
	pb, err := json.Marshal(plain)
	if err != nil {
		t.Fatalf("marshal plain: %v", err)
	}
	if strings.Contains(string(pb), "messageId") {
		t.Fatalf("no-id wire JSON must omit messageId: %s", pb)
	}
}
