package history

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2256: hydrate 通道的 durable 身份半边——canonical 行构造点
// （historyMessageRow）把 provider.Message.ID 透传到 wire 可选字段
// HistoryMessage.MessageID。读路径投影零变化（只读不写）；与 live
// announce（wire messageId）和 ledger 重放共享同一 id，前端准入闸按身份
// 裁决双绘。id 不进任何 transcript digest（messageForSessionIdentity fold
// 既有口径），本文件只钉投影透传面。
//
// 破坏即红对偶：撤 historyMessageRow 的 MessageID 拷贝 → TestHistoryMessageRow
// CarriesMessageID 红；摘 wire tag 的 omitempty → 无 id 行 wire shape 变化 →
// TestLegacyRowOmitsMessageIDKey 红。

func TestHistoryMessageRowCarriesMessageID(t *testing.T) {
	msg := provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginUser, Content: "persisted question", ID: "01JZTL2256AAAAAAAAAAAAAAAA"}
	hm, visible := historyMessageRow(msg, msg.Content, nil, nil, nil)
	if !visible {
		t.Fatalf("user row must be visible")
	}
	if hm.MessageID != msg.ID {
		t.Fatalf("MessageID = %q, want %q (durable identity passthrough)", hm.MessageID, msg.ID)
	}

	// assistant 面同样 1:1 透传。
	am := provider.Message{Role: provider.RoleAssistant, Content: "the answer", ID: "01JZTL2256BBBBBBBBBBBBBBBBBBBBBBBB"}
	ahm, visible := historyMessageRow(am, am.Content, nil, nil, nil)
	if !visible || ahm.MessageID != am.ID {
		t.Fatalf("assistant row MessageID passthrough broken (visible=%v id=%q)", visible, ahm.MessageID)
	}

	// MessagesWithPlannerDisplays 全通道入口：页行带 id（A3 跨重启稳定性半边）。
	out := MessagesWithPlannerDisplays([]provider.Message{msg, am}, func(s string) string { return s }, nil, nil)
	if len(out) != 2 {
		t.Fatalf("rows = %d, want 2", len(out))
	}
	if out[0].MessageID != msg.ID || out[1].MessageID != am.ID {
		t.Fatalf("full-pass passthrough broken: %q / %q", out[0].MessageID, out[1].MessageID)
	}
}

func TestLegacyRowOmitsMessageIDKey(t *testing.T) {
	// 无 id 旧数据（pre-id 会话、旧后端）：wire 键整体省略——旧前端字节兼容。
	msg := provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginUser, Content: "legacy row"}
	hm, visible := historyMessageRow(msg, msg.Content, nil, nil, nil)
	if !visible {
		t.Fatalf("user row must be visible")
	}
	if hm.MessageID != "" {
		t.Fatalf("legacy row MessageID = %q, want empty", hm.MessageID)
	}
	b, err := json.Marshal(hm)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if strings.Contains(string(b), "messageId") {
		t.Fatalf("no-id wire JSON must omit messageId: %s", b)
	}
}

// 写侧 id 供给面（announce==落盘 同一 id 的另一半）在 internal/agent 钉：
// AddBatch 只填空不覆盖（session_ids_test.go TestSessionMutatorsMintMissingIDs
// 既有 pin）+ turn_message_id_tl2256_test.go 的 take-once slot 语义。本文件
// 只钉 hydrate 投影面。
