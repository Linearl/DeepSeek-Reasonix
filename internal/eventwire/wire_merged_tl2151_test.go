package eventwire

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/event"
)

// tl2151: the merged carrier's user_input frame carries the structured
// segments stamp (`mergedSegments` JSON). Additive omitempty: non-merged
// events omit the key entirely, so older ledgers and older frontends stay
// byte-compatible (两形态兼容). The ledger round-trips Envelope.Event verbatim,
// so replays keep the stamp just like they keep `at` (tl 1152 precedent).
func TestToWireUserInputCarriesMergedSegments(t *testing.T) {
	const stamp = `[{"id":"id-a","source":"collab:sc_a","intent":"followup","createdAtMs":1765265940000}]`
	w := ToWire(event.Event{Kind: event.UserInput, Text: "[合并消息 ×1]", ItemID: "carrier-1", MergedSegments: stamp})
	b, err := json.Marshal(w)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(b)
	if !strings.Contains(s, `"mergedSegments":`) {
		t.Fatalf("wire JSON missing mergedSegments key: %s", s)
	}
	// JSON 编码会转义引号，断言走解码回读（保真 = 逐字节还原）。
	var back Event
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back.MergedSegments != stamp {
		t.Fatalf("wire round-trip MergedSegments = %q, want %q", back.MergedSegments, stamp)
	}

	// 破坏即红对偶（wire 半边）：撤 ToWire 的 MergedSegments 拷贝 → 此断言红。
	plain := ToWire(event.Event{Kind: event.UserInput, Text: "普通条目", ItemID: "plain-1"})
	pb, err := json.Marshal(plain)
	if err != nil {
		t.Fatalf("marshal plain: %v", err)
	}
	if strings.Contains(string(pb), "mergedSegments") {
		t.Fatalf("non-merged wire JSON must omit mergedSegments: %s", pb)
	}
}
