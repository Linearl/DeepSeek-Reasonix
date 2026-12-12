package history

import (
	"encoding/json"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// tl2146 r2 返修（用户 20261211 报障：历史告警卡时间全=加载时刻）：前端
// historyNoticeItems 的「重建时刻」兜底已随件撤除，本文件钉 Go 侧的数据半边
// ——所有 notice 行构造点把记录自带的墙钟锚（provider.Message.CreatedAt，
// run_loop userCreatedAt 同一写入路径）透传到 wire 既有可选字段 CreatedAt。
// 持久化与投影零变化（只读不写）；零值维持 0——wire omitempty 省略，前端
// 降级不显示，绝不冒充事件时刻。破坏即红对偶=TestZeroCreatedAtOmitsWireKey
// （若有人把 tag 的 omitempty 摘掉，缺字段行 wire shape 变化 → 红）。

const stampA = int64(1_765_000_000_000)

func hostGuidanceMessage(created int64) provider.Message {
	return provider.Message{Role: provider.RoleUser, Origin: provider.MessageOriginHost, Content: "Ready to continue; the remaining checklist item is done. Please review.", CreatedAt: created}
}

func TestHostGuidanceRowsCarriesCreatedAt(t *testing.T) {
	rows, handled := HostGuidanceRows(hostGuidanceMessage(stampA))
	if !handled || len(rows) != 1 {
		t.Fatalf("HostGuidanceRows handled = %v rows = %d, want 1 row", handled, len(rows))
	}
	if rows[0].CreatedAt != stampA {
		t.Fatalf("guidance row createdAt = %d, want %d (persisted wall clock)", rows[0].CreatedAt, stampA)
	}
	zero, handled := HostGuidanceRows(hostGuidanceMessage(0))
	if !handled || len(zero) != 1 {
		t.Fatalf("zero-time HostGuidanceRows handled = %v rows = %d", handled, len(zero))
	}
	if zero[0].CreatedAt != 0 {
		t.Fatalf("zero-time row createdAt = %d, want 0 (degrade to no time row)", zero[0].CreatedAt)
	}
}

func TestLocalOnlyReadPauseCarriesCreatedAt(t *testing.T) {
	m := provider.Message{Role: provider.RoleUser, LocalOnly: true, ReadPause: &provider.ReadPause{}, CreatedAt: stampA}
	rows, handled := LocalOnlyRows(m)
	if !handled || len(rows) == 0 {
		t.Fatalf("LocalOnlyRows handled = %v rows = %d", handled, len(rows))
	}
	last := rows[len(rows)-1]
	if last.Code != event.TurnOutcomeIncompleteRead || last.CreatedAt != stampA {
		t.Fatalf("read pause row code = %q createdAt = %d, want %q/%d", last.Code, last.CreatedAt, event.TurnOutcomeIncompleteRead, stampA)
	}
}

func TestInterruptedTurnNoticeCarriesCreatedAt(t *testing.T) {
	failed := InterruptedTurnNotice(&provider.InterruptedTurnRecovery{TerminalStatus: "failed"}, stampA)
	if failed.Code != event.NoticeCodeProviderRequestFailed || failed.Level != "warn" {
		t.Fatalf("failed row code = %q level = %q", failed.Code, failed.Level)
	}
	if failed.CreatedAt != stampA {
		t.Fatalf("failed row createdAt = %d, want %d", failed.CreatedAt, stampA)
	}
	cancelled := InterruptedTurnNotice(&provider.InterruptedTurnRecovery{TerminalStatus: "interrupted"}, stampA)
	if cancelled.Code != event.NoticeCodeCancelledTurn || cancelled.CreatedAt != stampA {
		t.Fatalf("cancelled row code = %q createdAt = %d, want %q/%d", cancelled.Code, cancelled.CreatedAt, event.NoticeCodeCancelledTurn, stampA)
	}
}

func TestConvertHistoryMessageNoticeRowsCarryCreatedAt(t *testing.T) {
	state := NewHistoryMessageConvertState(nil)
	receiptMsg := provider.Message{
		Role:            provider.RoleAssistant,
		Content:         "done",
		CreatedAt:       stampA,
		DecisionReceipt: &provider.DecisionReceipt{},
	}
	rows := state.ConvertHistoryMessage(0, receiptMsg, func(string) string { return "" }, nil, nil, nil)
	if len(rows) == 0 || rows[0].Code != event.NoticeCodeDecisionReceipt {
		t.Fatalf("receipt rows = %+v, want decision receipt row first", rows)
	}
	if rows[0].CreatedAt != stampA {
		t.Fatalf("receipt row createdAt = %d, want %d", rows[0].CreatedAt, stampA)
	}

	// Interrupted turn via the converter: the LocalOnly carrier's CreatedAt
	// rides into the notice row.
	carrier := provider.Message{Role: provider.RoleUser, LocalOnly: true, CreatedAt: stampA, InterruptedTurn: &provider.InterruptedTurnRecovery{TerminalStatus: "interrupted"}}
	rows = state.ConvertHistoryMessage(1, carrier, func(string) string { return "" }, nil, nil, nil)
	found := false
	for _, row := range rows {
		if row.Code == event.NoticeCodeCancelledTurn {
			found = true
			if row.CreatedAt != stampA {
				t.Fatalf("interrupted row createdAt = %d, want %d", row.CreatedAt, stampA)
			}
		}
	}
	if !found {
		t.Fatalf("interrupted notice row missing among %+v", rows)
	}
}

// 破坏即红对偶：零值 CreatedAt 的行 wire shape 不含 createdAt 键——前端以
// 「字段缺席」判降级（不显示）。若 HistoryMessage.CreatedAt 的 omitempty 被
// 摘掉（或行构造点了非零假值），缺字段语义破坏 → 本断言红。
func TestZeroCreatedAtOmitsWireKey(t *testing.T) {
	rows, _ := HostGuidanceRows(hostGuidanceMessage(0))
	wire, err := json.Marshal([]tabcore.HistoryMessage{rows[0]})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), `"createdAt"`) {
		t.Fatalf("zero-time wire shape carries createdAt key: %s", wire)
	}
	withStamp, _ := json.Marshal([]tabcore.HistoryMessage{{Role: "notice", Content: "x", CreatedAt: stampA}})
	if !strings.Contains(string(withStamp), `"createdAt":`) {
		t.Fatalf("stamped wire shape lost createdAt: %s", withStamp)
	}
}
