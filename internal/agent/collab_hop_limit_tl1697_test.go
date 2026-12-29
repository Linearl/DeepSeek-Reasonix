package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"reasonix/internal/sessioncollab"
)

func TestTalkToSessionHopRangeAndParent(t *testing.T) {
	env := newStatusTestEnv(t)
	tool := NewTalkToSessionTool(statusToolCfg(env, env.fromID))
	writer := sessioncollab.NewSessionMailStore(env.mailDir)
	inbound, err := writer.Deliver(context.Background(), sessioncollab.MailMessage{From: env.toID, To: env.fromID, Body: "chain head"})
	if err != nil {
		t.Fatal(err)
	}
	send := func(hop string) error {
		raw := fmt.Sprintf(`{"to":%q,"message":"reply","hop":%s,"thread_id":%q}`, env.toID, hop, inbound.ID)
		_, err := tool.Execute(context.Background(), json.RawMessage(raw))
		return err
	}
	for _, bad := range []string{"-1", "1.5", "9223372036854775808", fmt.Sprint(math.MaxInt)} {
		if err := send(bad); err == nil {
			t.Fatalf("accepted hop %s", bad)
		}
	}
	if err := send("1001"); err != nil {
		t.Fatal(err)
	}
	rows, err := writer.InboxMessages(env.toID)
	if err != nil || len(rows) != 1 || rows[0].Hop != 1001 || rows[0].ThreadID != inbound.ID {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
}

func TestGetMessageStatusLegacyRefusedHop(t *testing.T) {
	env := newStatusTestEnv(t)
	store := newMailStoreForTest(t, env.mailDir)
	sent, err := store.Deliver(context.Background(), newMailMsgForTest(env.fromID, env.toID, "too deep"))
	if err != nil {
		t.Fatal(err)
	}
	receipt := receiptForTest(sent, sessioncollab.ReceiptRefusedHop)
	receipt.Detail = "collaboration chain hop limit reached"
	if err := store.RecordDeliveryReceipt(context.Background(), receipt); err != nil {
		t.Fatal(err)
	}
	tool := NewGetMessageStatusTool(statusToolCfg(env, env.fromID))
	out, err := tool.Execute(context.Background(), json.RawMessage(`{"message_id":"`+sent.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"semantics"`) {
		t.Fatalf("outcome must carry semantics: %s", out)
	}
	if !strings.Contains(out, "refused_hop") || strings.Contains(out, "实验特性") || strings.Contains(out, "当前上限") {
		t.Fatalf("unexpected legacy receipt guidance: %s", out)
	}
}
