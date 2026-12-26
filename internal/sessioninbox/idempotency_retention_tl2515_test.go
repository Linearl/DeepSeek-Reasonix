package sessioninbox

// tl2515 去重期限与幂等冲突契约测试。idempotencyReceiptTTL /
// maxIdempotencyReceipts 是 RX↔GC 协议面的一部分：tl2518 的手机端按
// 「已消费后 7 天内仍可核对原回执」对账，改期限必须同步改本测试并更新
// 两端交接样本——本测试红 = 协议变更未经两端拍板。

import (
	"errors"
	"testing"
	"time"
)

// TestIdempotencyReceiptRetentionContractTL2515 钉死去重期限常量：
// 消费回执保留 7 天、上限 512 条（manifest 持久化，随会话目录存活）。
func TestIdempotencyReceiptRetentionContractTL2515(t *testing.T) {
	if idempotencyReceiptTTL != 7*24*time.Hour {
		t.Fatalf("idempotencyReceiptTTL = %v, want 168h (7d) — the dedup deadline is a cross-end protocol constant (tl2515→tl2518)", idempotencyReceiptTTL)
	}
	if maxIdempotencyReceipts != 512 {
		t.Fatalf("maxIdempotencyReceipts = %d, want 512", maxIdempotencyReceipts)
	}
}

// TestReceiptLookupExpiryPathTL2515 校验冲突与记录过期两条路径：
//   - 同键改内容 → ErrIdempotencyConflict，队列仍一条；
//   - 消费后回执在有效期内 LookupReceipt 命中（已消费仍可核对）；
//   - 超期后未命中（「记录不可考」，查询方必须按 unconfirmed 处理，
//     不得当作「未入队」——wire 侧契约由 desktop 层测试钉）。
func TestReceiptLookupExpiryPathTL2515(t *testing.T) {
	s, err := Open(t.TempDir()+"/session.jsonl", Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	// 同键改内容 → 冲突，且不产生第二条。
	first, err := s.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: "original text"}, Idempotency: "tl2515-k"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Enqueue(EnqueueRequest{Envelope: PromptEnvelope{SubmitText: "different text"}, Idempotency: "tl2515-k"})
	if !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("same key with different content = %v, want ErrIdempotencyConflict", err)
	}
	if got := len(s.Snapshot().Items); got != 1 {
		t.Fatalf("conflicting enqueue created items = %d, want 1", got)
	}

	// 消费条目（删除记账）→ 回执落盘；有效期内 LookupReceipt 命中。
	if err := s.DeletePendingOrAcceptedItem(first.ItemID); err != nil {
		t.Fatal(err)
	}
	if rec, found := s.LookupReceipt("tl2515-k"); !found || rec.ItemID != first.ItemID {
		t.Fatalf("receipt within TTL = %+v found=%v, want the consumed item's receipt", rec, found)
	}

	// 过期路径：CompletedAt 推到 TTL 之外 → 明确未命中。
	s.mu.Lock()
	rec := s.man.Receipts["tl2515-k"]
	rec.CompletedAt = time.Now().Add(-idempotencyReceiptTTL - time.Hour)
	s.man.Receipts["tl2515-k"] = rec
	s.mu.Unlock()
	if _, found := s.LookupReceipt("tl2515-k"); found {
		t.Fatal("expired receipt still confirmed — the dedup deadline leaked")
	}
}
