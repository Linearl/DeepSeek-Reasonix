package control

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"reasonix/internal/sessioninbox"
)

// tl2151（tl2143 方案 B 续件）：合并 stamp 的结构化 segments 数据面。
//
// 数据面契约（用户 20261209 17:39 三点拍板定稿）：
//  1. 只加不改——stamp 文本形态零变化（tl2108 golden 契约面）、既有 Extra 三键
//     （mergedFrom/mergeMode/mergeSource）字节不变（task 543 settle 面依赖）；
//     新增 mergedSegmentsV1 一个键，JSON 数组逐段保留结构化元数据。
//  2. 保真——顶级成员从 InboxItemMeta 带 id/source/intent/createdAtMs；
//     载体重合并（task 1106）展平的叶段只从段头回收 id+source（原队列行已删，
//     intent/时间不可恢复→零值省略，消费侧逐字段降级）。
//  3. 投递——carrier 的 user_input 事件携带 MergedSegments（wire
//     mergedSegments 键），随 turn-event ledger 全量 JSON 自动随 replay。

// mergedSegmentsV1 的解码视图（测试专用）。
type tl2151SegmentMeta struct {
	ID          string `json:"id"`
	Source      string `json:"source"`
	Intent      string `json:"intent"`
	CreatedAtMs int64  `json:"createdAtMs"`
}

func decodeTL2151Segments(t *testing.T, raw string) []tl2151SegmentMeta {
	t.Helper()
	var metas []tl2151SegmentMeta
	if err := json.Unmarshal([]byte(raw), &metas); err != nil {
		t.Fatalf("mergedSegmentsV1 not valid JSON: %v\nraw=%s", err, raw)
	}
	return metas
}

// 破坏即红对偶①（数据面半边）：撤 mergedSegmentsV1 stamp → 本测试红；
// 改既有三键或 stamp 文本 → 既有 golden/settle 测试红。三面合起来钉死
// 「只加不改」。
func TestMergeEnvelopeStampsStructuredSegmentsV1(t *testing.T) {
	atA := time.Date(2026, 12, 9, 17, 39, 0, 0, time.FixedZone("CST", 8*3600))
	metas := []sessioninbox.InboxItemMeta{
		{ID: "47628574-908f-4d05-b0ff-9d0f4ea1c2d3", Source: "collab:sc_3ce3ba59beb6460805bf8476", Intent: sessioninbox.IntentFollowup, CreatedAt: atA},
		{ID: "8822a861-1234-4abc-9def-556677889900", Source: "desktop", Intent: sessioninbox.IntentSteer, CreatedAt: atA.Add(3 * time.Minute)},
	}
	envelopes := []sessioninbox.PromptEnvelope{{SubmitText: "正文甲"}, {SubmitText: "正文乙"}}
	merged := mergeInboxEnvelope(metas, envelopes, CollabInboxMergeAll)

	// —— 保真断言：逐字段与成员 meta 一致（含 desktop 来源段的时间，这是
	// 文本派生路径拿不到的唯一字段——投递文本头只有 collab 投递形态才有
	// 「发送于」）。
	raw := merged.Extra[mergedSegmentsExtraKey]
	if raw == "" {
		t.Fatal("mergedSegmentsV1 key missing from merged envelope Extra")
	}
	segs := decodeTL2151Segments(t, raw)
	if len(segs) != 2 {
		t.Fatalf("segments = %d, want 2 (raw=%s)", len(segs), raw)
	}
	if segs[0].ID != metas[0].ID || segs[0].Source != metas[0].Source || segs[0].Intent != "followup" || segs[0].CreatedAtMs != atA.UnixMilli() {
		t.Fatalf("segment 0 fidelity broken: %+v", segs[0])
	}
	if segs[1].ID != metas[1].ID || segs[1].Source != "desktop" || segs[1].Intent != "steer" || segs[1].CreatedAtMs != atA.Add(3*time.Minute).UnixMilli() {
		t.Fatalf("segment 1 fidelity broken: %+v", segs[1])
	}

	// —— 只加不改：既有三键字节不变。
	if got, want := merged.Extra["mergedFrom"], metas[0].ID+","+metas[1].ID; got != want {
		t.Fatalf("mergedFrom = %q, want %q", got, want)
	}
	if got := merged.Extra["mergeMode"]; got != CollabInboxMergeAll {
		t.Fatalf("mergeMode = %q, want %q", got, CollabInboxMergeAll)
	}
	if got := merged.Extra["mergeSource"]; got != "task221" {
		t.Fatalf("mergeSource = %q, want task221", got)
	}
	if len(merged.Extra) != 4 {
		t.Fatalf("Extra keys = %d, want exactly 4 (only-add discipline)", len(merged.Extra))
	}

	// —— stamp 文本形态零变化：合并体里绝不允许泄漏 JSON/新键痕迹。
	for _, banned := range []string{"mergedSegmentsV1", `"intent"`, "createdAtMs"} {
		if strings.Contains(merged.SubmitText, banned) {
			t.Fatalf("stamp text leaked structured-stamp token %q:\n%s", banned, merged.SubmitText)
		}
	}
	if !strings.HasPrefix(merged.SubmitText, "[合并消息 ×2]\n\n── 合并自 inbox 条目 ") {
		t.Fatalf("stamp text shape changed:\n%s", merged.SubmitText)
	}
}

// 结构化路径元数据保真的降级半边：载体重合并（task 1106）展平的叶段——
// 原队列行已删，只从段头回收 id+source；intent/createdAtMs 零值在 JSON 里
// 省略（消费侧逐字段降级，不假造）。
func TestMergeEnvelopeFlattenedLeafStampKeepsHeaderSource(t *testing.T) {
	nested := mergeInboxEnvelope(
		[]sessioninbox.InboxItemMeta{
			{ID: "12ba92b9", Source: "collab:sc_a", Intent: sessioninbox.IntentFollowup, CreatedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)},
			{ID: "id-b", Intent: sessioninbox.IntentSteer},
		},
		[]sessioninbox.PromptEnvelope{{SubmitText: "原文A"}, {SubmitText: "原文B"}},
		CollabInboxMergeAll,
	)
	merged := mergeInboxEnvelope(
		[]sessioninbox.InboxItemMeta{
			{ID: "carrier-shell", Source: "collab:sc_a", Intent: sessioninbox.IntentFollowup, CreatedAt: time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)},
			{ID: "id-c", Source: "desktop", Intent: sessioninbox.IntentFollowup, CreatedAt: time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)},
		},
		[]sessioninbox.PromptEnvelope{nested, {SubmitText: "原文C"}},
		CollabInboxMergeAll,
	)
	segs := decodeTL2151Segments(t, merged.Extra[mergedSegmentsExtraKey])
	if len(segs) != 3 {
		t.Fatalf("segments = %d, want 3 flattened leaves (raw=%s)", len(segs), merged.Extra[mergedSegmentsExtraKey])
	}
	// 叶段一：段头带来源 → source 保真，intent/时间零值省略。
	if segs[0].ID != "12ba92b9" || segs[0].Source != "collab:sc_a" {
		t.Fatalf("leaf 0 = %+v, want id 12ba92b9 with header source collab:sc_a", segs[0])
	}
	if segs[0].Intent != "" || segs[0].CreatedAtMs != 0 {
		t.Fatalf("leaf 0 must omit unrecoverable fields (intent/createdAt), got %+v", segs[0])
	}
	// 叶段二：段头无来源 → 只有 id。
	if segs[1].ID != "id-b" || segs[1].Source != "" || segs[1].Intent != "" || segs[1].CreatedAtMs != 0 {
		t.Fatalf("leaf 1 = %+v, want id-only degraded shape", segs[1])
	}
	// 顶级成员：全字段保真。
	if segs[2].ID != "id-c" || segs[2].Source != "desktop" || segs[2].Intent != "followup" || segs[2].CreatedAtMs == 0 {
		t.Fatalf("top-level segment 2 = %+v, want full fidelity", segs[2])
	}
}

// 投递链线程化：carrier 的 user_input 事件携带结构化 segments；无 stamp 的
// 条目事件保持空值（wire omitempty，旧形态字节不变）。
func TestEmitInboxUserInputCarriesMergedSegments(t *testing.T) {
	rec := &inboxUserInputRecorder{}
	c := newInboxUserInputController(t, rec)
	const stamp = `[{"id":"id-a","source":"collab:sc_a","intent":"followup","createdAtMs":1765265940000}]`
	c.emitInboxUserInput("carrier-1", "[合并消息 ×1]\n\n── 合并自 inbox 条目 id-a ──\n原文A", time.Time{}, stamp, "")
	events := rec.userInputEvents()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if events[0].MergedSegments != stamp {
		t.Fatalf("MergedSegments = %q, want the Extra stamp verbatim", events[0].MergedSegments)
	}
	c.emitInboxUserInput("plain-1", "普通条目", time.Time{}, "", "")
	if events = rec.userInputEvents(); len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	if events[1].MergedSegments != "" {
		t.Fatalf("non-merged event carries MergedSegments = %q, want empty", events[1].MergedSegments)
	}
}

// RunInboxTurn 全链路：消费合并 carrier（UpdateItem 写入的合并 envelope 带
// 结构化 stamp）→ 发出的 user_input 事件带 MergedSegments。
func TestRunInboxTurnDeliversMergedSegmentsStamp(t *testing.T) {
	rec := &inboxUserInputRecorder{}
	c := newInboxUserInputController(t, rec)
	snap, err := c.EnqueueInbox(InboxRequest{
		Intent:  sessioninbox.IntentFollowup,
		Display: "稍后要被合并的条目",
		Submit:  "稍后要被合并的条目",
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := c.ensureInbox()
	if err != nil {
		t.Fatal(err)
	}
	// 手工把该条目改写成合并 carrier（与 maybeMergeInboxDispatchGroup 同一
	// 写入口 UpdateItem），stamp 走同一 Extra 键。
	merged := mergeInboxEnvelope(
		[]sessioninbox.InboxItemMeta{
			{ID: snap.ItemID, Source: "collab:sc_a", Intent: sessioninbox.IntentFollowup, CreatedAt: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)},
			{ID: "id-mate", Source: "collab:sc_a", Intent: sessioninbox.IntentFollowup},
		},
		[]sessioninbox.PromptEnvelope{{SubmitText: "成员一"}, {SubmitText: "成员二"}},
		CollabInboxMergeSameSender,
	)
	if _, err := st.UpdateItem(snap.ItemID, merged); err != nil {
		t.Fatal(err)
	}
	if err := c.RunInboxTurn(context.Background(), snap.ItemID); err != nil {
		t.Fatal(err)
	}
	events := rec.userInputEvents()
	if len(events) != 1 {
		t.Fatalf("events = %d, want 1", len(events))
	}
	if !strings.Contains(events[0].Text, "[合并消息 ×2]") {
		t.Fatalf("delivered text is not the merged body: %q", events[0].Text)
	}
	segs := decodeTL2151Segments(t, events[0].MergedSegments)
	if len(segs) != 2 || segs[0].ID != snap.ItemID || segs[0].Source != "collab:sc_a" || segs[0].Intent != "followup" || segs[0].CreatedAtMs == 0 {
		t.Fatalf("delivered MergedSegments fidelity broken: %s", events[0].MergedSegments)
	}
}
