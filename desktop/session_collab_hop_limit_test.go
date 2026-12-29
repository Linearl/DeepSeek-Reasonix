package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/sessioncollab"
)

// Exercise both the old default and a resumed thread crossing the old maximum.
// A missing hop is not a reliable count of earlier replies.
func TestPumpSessionChainsIgnoreLegacyHopLimit(t *testing.T) {
	for _, legacy := range []int{-1, 0, 5, 1000} {
		for _, omit := range []bool{false, true} {
			t.Run(fmt.Sprintf("legacy=%d/omit=%t", legacy, omit), func(t *testing.T) {
				isolateDesktopUserDirs(t)
				if legacy >= 0 {
					cfg := config.Default()
					cfg.Agent.SessionCollabHopLimit = legacy
					cfg.Desktop.SessionCollabHopLimit = legacy
					if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
						t.Fatal(err)
					}
				}
				checkSessionChain(t, omit)
			})
		}
	}
}

func checkSessionChain(t *testing.T, omit bool) {
	t.Helper()
	mail := sessioncollab.NewSessionMailStore(config.SessionCollabMailDir())
	pump := &sessionCollabPump{}
	from, to := "sc_from", "sc_target"
	var parent sessioncollab.MailMessage
	for i := 0; i < 10; i++ {
		msg := sessioncollab.MailMessage{From: from, To: to, ReplyTo: from, ThreadID: parent.ID, Body: fmt.Sprintf("relay %d", i), Delivery: "followup"}
		if !omit && i > 0 {
			msg.Hop = parent.Hop + 1
			if i == 7 {
				msg.Hop = 999
			} // resume with the sender's stored metadata
		}
		sent, err := mail.Deliver(context.Background(), msg)
		if err != nil {
			t.Fatalf("leg %d: %v", i, err)
		}
		if sent.Hop != msg.Hop || (i > 0 && sent.ThreadID != parent.ID) {
			t.Fatalf("metadata changed: %+v", sent)
		}
		want := 0
		if i > 0 {
			want = parent.Hop + 1
		}
		deliveries, receipts := 0, 0
		d := receiptTestDelivery(collabDelivery{DeriveHop: pump.verifyHop, Render: sessionCollabDeliveryText,
			Enqueue: func(m sessioncollab.MailMessage, body string, force bool) (bool, error) {
				deliveries++
				if m.ID != sent.ID || !strings.Contains(body, fmt.Sprintf("hop 传 %d", want+1)) || !strings.Contains(body, sent.ID) {
					t.Fatalf("leg %d: %s", i, body)
				}
				return false, nil
			},
		}, mail)
		record := d.RecordReceipt
		d.RecordReceipt = func(m sessioncollab.MailMessage, outcome, detail string) { receipts++; record(m, outcome, detail) }
		for _, count := range []int{1, 0} {
			got, refused, err := runCollabDelivery(mail, to, d)
			if err != nil || got != count || refused != 0 {
				t.Fatalf("leg %d: got=%d refused=%d err=%v", i, got, refused, err)
			}
		}
		r, ok := mail.DeliveryReceipt(sent.ID)
		if !ok || r.Outcome != sessioncollab.ReceiptQueuedFollowup || deliveries != 1 || receipts != 1 {
			t.Fatalf("leg %d: %d deliveries, %d receipts, %+v", i, deliveries, receipts, r)
		}
		parent = sent
		from, to = to, from
	}
}

func TestSessionHopArithmeticNeverWraps(t *testing.T) {
	isolateDesktopUserDirs(t)
	mail := sessioncollab.NewSessionMailStore(config.SessionCollabMailDir())
	pump := &sessionCollabPump{}
	for _, n := range []int{-1, math.MaxInt} {
		bad := sessioncollab.MailMessage{From: "sc_a", To: "sc_b", ThreadID: "msg_parent", Body: "bad", Hop: n}
		if _, err := mail.Deliver(context.Background(), bad); !errors.Is(err, sessioncollab.ErrInvalidHop) {
			t.Fatalf("hop=%d err=%v", n, err)
		}
		if _, err := pump.verifyHop(bad); !errors.Is(err, sessioncollab.ErrInvalidHop) {
			t.Fatalf("verify hop=%d err=%v", n, err)
		}
	}
	if _, err := mail.Deliver(context.Background(), sessioncollab.MailMessage{From: "sc_b", To: "sc_a", Body: "first"}); err != nil {
		t.Fatal(err)
	}
	if err := appendRawLine(mail.InboxPath("sc_a"), fmt.Sprintf(`{"id":"msg_parent","fromContactId":"sc_b","toContactId":"sc_a","body":"bad","hop":%d}`, math.MaxInt)); err != nil {
		t.Fatal(err)
	}
	reply := sessioncollab.MailMessage{From: "sc_a", To: "sc_b", ThreadID: "msg_parent", ReplyTo: "sc_a"}
	if _, err := pump.verifyHop(reply); !errors.Is(err, sessioncollab.ErrInvalidHop) {
		t.Fatalf("parent overflow: %v", err)
	}
	if body := sessionCollabDeliveryText(reply, math.MaxInt); strings.Contains(body, "hop 传 -") {
		t.Fatal(body)
	}
}
