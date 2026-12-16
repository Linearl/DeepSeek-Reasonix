package sessioninbox

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/store"
)

// tl2260 交付状态链测试：schema 字段（①）与按 id 精确销账（②）钉在 Store 层。
// 验收矩阵（任务书）：合并 ×N vs 单条结算按 id 全销账；带字段条目重启后状态
// 随条目恢复不重放；无字段旧条目行为与现状一致。

// deliverySeedRow plants one row via the public lifecycle APIs and returns its
// id. The face parameter composes the stamp shapes a crash window leaves:
//   - "queued": fresh enqueue.
//   - "delivered": ClaimItem (admitted into a turn).
//   - "consumed_running": ClaimItem + MarkDeliveryConsumed (stamp→ack window).
//   - "consumed_parked": consumed stamp then SetState(uncertain) — the
//     post-crash rewrite face the reconcile sweep must settle by id.
//   - "consumed_steer": steer accepted then MarkSteerConsumed — the loader's
//     durable hand-off boundary, the row itself surviving until its ack.
func deliverySeedRow(t *testing.T, s *Store, text, idem, face string) string {
	t.Helper()
	rec, err := s.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: text}, Idempotency: idem})
	if err != nil {
		t.Fatal(err)
	}
	switch face {
	case "queued":
	case "delivered":
		if err := s.ClaimItem(rec.ItemID); err != nil {
			t.Fatal(err)
		}
	case "consumed_running":
		if err := s.ClaimItem(rec.ItemID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.MarkDeliveryConsumed([]string{rec.ItemID}); err != nil {
			t.Fatal(err)
		}
	case "consumed_parked":
		if err := s.ClaimItem(rec.ItemID); err != nil {
			t.Fatal(err)
		}
		if _, err := s.MarkDeliveryConsumed([]string{rec.ItemID}); err != nil {
			t.Fatal(err)
		}
		if err := s.SetState(rec.ItemID, StateUncertain, BlockReasonRestartOrphan); err != nil {
			t.Fatal(err)
		}
	case "consumed_steer":
		if err := s.SetState(rec.ItemID, StateSteerAccepted, ""); err != nil {
			t.Fatal(err)
		}
		if err := s.MarkSteerConsumed(rec.ItemID); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown delivery face %q", face)
	}
	return rec.ItemID
}

func deliveryStates(s *Store) map[string]DeliveryState {
	snap := s.Snapshot()
	out := make(map[string]DeliveryState, len(snap.Items))
	for _, item := range snap.Items {
		out[item.ID] = item.Delivery
	}
	return out
}

// 生命周期打标：queued → delivered（ClaimItem/steer accept）→ consumed
// （MarkSteerConsumed）；RetryItem 重置 queued（用户重试=重跑，清扫不得误删
// 刚复活的工作）。
func TestDeliveryStateStampsThroughLifecycle(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.jsonl"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	rec, err := s.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: "work"}, Idempotency: "k-life"})
	if err != nil {
		t.Fatal(err)
	}
	if id := rec.ItemID; deliveryStates(s)[id] != DeliveryQueued {
		t.Fatalf("fresh enqueue delivery = %q, want queued", deliveryStates(s)[id])
	}
	if err := s.ClaimItem(rec.ItemID); err != nil {
		t.Fatal(err)
	}
	if got := deliveryStates(s)[rec.ItemID]; got != DeliveryDelivered {
		t.Fatalf("after ClaimItem delivery = %q, want delivered", got)
	}
	if err := s.SetState(rec.ItemID, StateSteerAccepted, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkSteerConsumed(rec.ItemID); err != nil {
		t.Fatal(err)
	}
	if got := deliveryStates(s)[rec.ItemID]; got != DeliveryConsumed {
		t.Fatalf("after MarkSteerConsumed delivery = %q, want consumed", got)
	}
	// RetryItem 只接 uncertain/blocked：模拟 ack 失败后的 park 形态再重试。
	if err := s.SetState(rec.ItemID, StateUncertain, "turn completed but inbox acknowledgement failed"); err != nil {
		t.Fatal(err)
	}
	if err := s.RetryItem(rec.ItemID); err != nil {
		t.Fatal(err)
	}
	if got := deliveryStates(s)[rec.ItemID]; got != DeliveryQueued {
		t.Fatalf("after RetryItem delivery = %q, want queued (retry resets the chain)", got)
	}
}

// 验收 A1：合并消息（×N 构造）vs 单条结算 —— 一次 MarkDeliveryConsumed 把
// 载体 + 全部 parked 成员按 id 销账，无关行不动，幂等键随行清理。
func TestMarkDeliveryConsumedSettlesMergedMembersById(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.jsonl"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const memberCount = 3
	memberKeys := make([]string, memberCount)
	for i := range memberKeys {
		memberKeys[i] = "k-member-" + string(rune('a'+i))
	}
	carrierID := deliverySeedRow(t, s, "carrier", "k-carrier", "delivered")
	mQueued := deliverySeedRow(t, s, "member a", memberKeys[0], "queued")
	mBlocked := deliverySeedRow(t, s, "member b", memberKeys[1], "queued")
	if err := s.SetState(mBlocked, StateBlocked, "merged into "+carrierID); err != nil {
		t.Fatal(err)
	}
	mUncertain := deliverySeedRow(t, s, "member c", memberKeys[2], "consumed_parked")
	unrelated := deliverySeedRow(t, s, "genuinely unresolved work", "k-unrelated", "queued")

	settled, err := s.MarkDeliveryConsumed([]string{carrierID, mQueued, mBlocked, mUncertain})
	if err != nil {
		t.Fatal(err)
	}
	if len(settled) != 3 {
		t.Fatalf("settled = %d rows, want the 3 parked members", len(settled))
	}
	states := deliveryStates(s)
	if _, ok := states[mQueued]; ok {
		t.Fatalf("queued member %s must be settled by id, still present", mQueued)
	}
	if _, ok := states[mBlocked]; ok {
		t.Fatalf("blocked member %s must be settled by id, still present", mBlocked)
	}
	if _, ok := states[mUncertain]; ok {
		t.Fatalf("uncertain member %s must be settled by id, still present", mUncertain)
	}
	if got := states[carrierID]; got != DeliveryConsumed {
		t.Fatalf("carrier delivery = %q, want consumed (in-flight, own ack finishes it)", got)
	}
	if got := states[unrelated]; got != DeliveryQueued {
		t.Fatalf("unrelated row delivery = %q, want untouched queued", got)
	}
	// 幂等键随 drop 清理：同键重新入队得到新行，而不是去重到已删除行上。
	for i, key := range memberKeys {
		again, err := s.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: "member replay"}, Idempotency: key})
		if err != nil {
			t.Fatal(err)
		}
		if again.Idempotent {
			t.Fatalf("member %d re-enqueue deduplicated onto a settled row", i)
		}
	}
}

// 验收 A2（Store 面）：按 id 清扫只动戳证明已消费的行 —— delivered/legacy
// 不动，running 的 stamp→ack 窗口行不动（自己的 ack 收尾）。
func TestSettleConsumedByDeliveryDropsOnlyConsumed(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.jsonl"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	consumedParked := deliverySeedRow(t, s, "crashed after stamp", "k-cp", "consumed_parked")
	delivered := deliverySeedRow(t, s, "admitted, transcript unknown", "k-dl", "delivered")
	legacy := deliverySeedRow(t, s, "legacy row", "k-lg", "queued")
	consumedRunning := deliverySeedRow(t, s, "stamp ack window", "k-cr", "consumed_running")

	removed, err := s.SettleConsumedByDelivery()
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0].ID != consumedParked {
		t.Fatalf("removed = %+v, want only the consumed parked row %s", removed, consumedParked)
	}
	states := deliveryStates(s)
	if _, ok := states[consumedParked]; ok {
		t.Fatalf("consumed parked row must be swept by id")
	}
	if got := states[delivered]; got != DeliveryDelivered {
		t.Fatalf("delivered row = %q, want kept (admission is not injection)", got)
	}
	if got := states[legacy]; got != DeliveryQueued {
		t.Fatalf("legacy row = %q, want kept (no stamp, matcher path)", got)
	}
	if got := states[consumedRunning]; got != DeliveryConsumed {
		t.Fatalf("running stamped row = %q, want kept until its own ack", got)
	}
}

// 验收 A4：带字段条目重启后 —— 状态随条目恢复（delivery=consumed 落盘），
// 重开后的恢复路按既有判据摘除（steer_consumed 行由 P15 无条件兜底——本件
// 的按 id 清扫刻意不碰该态，见 SettleConsumedByDelivery 文档），不重放；
// 幂等键随行清理。
func TestConsumedDeliverySurvivesReopenAndSettles(t *testing.T) {
	session := filepath.Join(t.TempDir(), "s.jsonl")
	s, err := Open(session, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	id := deliverySeedRow(t, s, "consumed before the restart", "k-reopen", "consumed_steer")
	s.Close()
	reopened, err := Open(session, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	states := deliveryStates(reopened)
	got, ok := states[id]
	if !ok {
		t.Fatalf("row must survive the reopen with its stamp, got %+v", states)
	}
	if got != DeliveryConsumed {
		t.Fatalf("reopened row delivery = %q, want consumed (state recovered with the item)", got)
	}
	// 生产重启路：RecoverOrphanedInFlightOwnedBy（P15 对 steer_consumed 无条件
	// 兜底）摘除；按 id 清扫对该态保持克制（1004 keep-half 合同）。
	recovered, err := reopened.RecoverOrphanedInFlightOwnedBy(func(string) bool { return false }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if recovered != 0 {
		t.Fatalf("recovered = %d, want 0 (consumed rows drop, not recover)", recovered)
	}
	if _, ok := deliveryStates(reopened)[id]; ok {
		t.Fatalf("consumed steer row %s must not replay after the reopen", id)
	}
	again, err := reopened.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: "consumed before the restart"}, Idempotency: "k-reopen"})
	if err != nil {
		t.Fatal(err)
	}
	if again.Idempotent {
		t.Fatalf("re-enqueue deduplicated onto the settled row")
	}
}

// 验收 A3：无字段旧条目 —— 旧 manifest（deliveryState 缺失）照常装载（非
// readonly），按 id 清扫不动它，matcher 文本路照旧生效（消费侧兼容：读取
// 支持两种形态）。
func TestLegacyRowWithoutDeliveryFieldKeepsLegacyBehavior(t *testing.T) {
	session := filepath.Join(t.TempDir(), "s.jsonl")
	s, err := Open(session, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: "legacy applied guidance"}, Idempotency: "k-legacy"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(func() string {
		for _, item := range s.Snapshot().Items {
			return item.ID
		}
		return ""
	}(), StateUncertain, BlockReasonRestartOrphan); err != nil {
		t.Fatal(err)
	}
	s.Close()
	// 把 manifest 重写为无 deliveryState 字段的旧形态（blob 不动，校验和照旧
	// 成立——投递戳只在 manifest，不在 blob）。
	stripDelivery := func() {
		t.Helper()
		path := filepath.Join(store.SessionInboxDir(session), manifestName)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var raw map[string]any
		if err := json.Unmarshal(data, &raw); err != nil {
			t.Fatal(err)
		}
		items, _ := raw["items"].([]any)
		for _, it := range items {
			if m, ok := it.(map[string]any); ok {
				delete(m, "deliveryState")
			}
		}
		out, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stripDelivery()

	legacy, err := Open(session, Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	snap := legacy.Snapshot()
	if snap.Readonly {
		t.Fatalf("legacy manifest must load writable, got readonly pause: %+v", snap)
	}
	if len(snap.Items) != 1 || snap.Items[0].Delivery != "" {
		t.Fatalf("legacy rows = %+v, want one row with an empty delivery stamp", snap.Items)
	}
	removed, err := legacy.SettleConsumedByDelivery()
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 0 {
		t.Fatalf("id-keyed sweep must not touch legacy rows, removed %+v", removed)
	}
	// matcher 文本路照旧：P15 的内容匹配对该行仍然生效。
	dropped, err := legacy.SettleAppliedResidue(func(_ InboxItemMeta, env PromptEnvelope) bool {
		return env.SubmitText == "legacy applied guidance"
	})
	if err != nil {
		t.Fatal(err)
	}
	if dropped != 1 {
		t.Fatalf("matcher settle on legacy row = %d, want 1", dropped)
	}
}

// 幂等重放携带戳：auto-key 重发（同内容新行）得到新的 queued 行，不会被旧行
// 的痕迹波及。旧行用生产重启路（recovery）摘除——steer_consumed 态不进按 id
// 清扫的摘除面。
func TestDeliveryStampDoesNotLeakAcrossIdempotentReplays(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "s.jsonl"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	first := deliverySeedRow(t, s, "same content", "", "queued") // auto content key
	if err := s.SetState(first, StateSteerAccepted, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkSteerConsumed(first); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecoverOrphanedInFlightOwnedBy(func(string) bool { return false }, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := deliveryStates(s)[first]; ok {
		t.Fatalf("consumed steer row must drop via the recovery path")
	}
	second, err := s.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: "same content"}})
	if err != nil {
		t.Fatal(err)
	}
	if second.Idempotent || second.ItemID == first {
		t.Fatalf("fresh resend must be a new queued row, got %+v", second)
	}
	if got := deliveryStates(s)[second.ItemID]; got != DeliveryQueued {
		t.Fatalf("fresh row delivery = %q, want queued", got)
	}
}

// 守卫：nil store 与空 id 列表不炸不误伤。
func TestMarkDeliveryConsumedGuards(t *testing.T) {
	var nilStore *Store
	if _, err := nilStore.MarkDeliveryConsumed([]string{"x"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("nil store = %v, want %v", err, ErrClosed)
	}
	if _, err := nilStore.SettleConsumedByDelivery(); !errors.Is(err, ErrClosed) {
		t.Fatalf("nil store sweep = %v, want %v", err, ErrClosed)
	}
	s, err := Open(filepath.Join(t.TempDir(), "s.jsonl"), Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if settled, err := s.MarkDeliveryConsumed(nil); err != nil || len(settled) != 0 {
		t.Fatalf("nil ids = (%+v, %v), want zero/no-op", settled, err)
	}
	if settled, err := s.MarkDeliveryConsumed([]string{"", "  "}); err != nil || len(settled) != 0 {
		t.Fatalf("blank ids = (%+v, %v), want zero/no-op", settled, err)
	}
	if removed, err := s.SettleConsumedByDelivery(); err != nil || len(removed) != 0 {
		t.Fatalf("empty sweep = (%+v, %v), want zero/no-op", removed, err)
	}
}
