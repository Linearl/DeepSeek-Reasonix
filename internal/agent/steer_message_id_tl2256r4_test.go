package agent

import (
	"context"
	"reflect"
	"testing"
	"time"

	"reasonix/internal/agent/testutil"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func TestConsumedSteerPersistsTranscriptMessageID(t *testing.T) {
	a, drained := runWithMidTurnSteer(t, func(a *Agent) {
		if !a.SteerItem("item-r4-id-1", func() (SteerPayload, error) {
			return SteerPayload{Text: "补一张时序图"}, nil
		}) {
			t.Fatal("durable steer should be accepted mid-run")
		}
	})
	injected := injectedSteerMessage(t, a, "补一张时序图")
	if injected.ID == "" {
		t.Fatal("injected steer message carries no durable transcript id (mint-once bridge missing)")
	}
	steerEvents := 0
	for _, e := range drained {
		if e.Kind != event.Steer {
			continue
		}
		steerEvents++
		if e.MessageID != injected.ID {
			t.Fatalf("Steer event MessageID = %q, want the persisted transcript id %q", e.MessageID, injected.ID)
		}
	}
	if steerEvents != 1 {
		t.Fatalf("consumed steer should emit exactly one visible Steer event, got %d", steerEvents)
	}
}

func TestConsumedSteerMessageIDsAreUnique(t *testing.T) {
	release := make(chan struct{})
	hijack := &blockingSteerProbeTool{release: release}
	reg := tool.NewRegistry()
	reg.Add(hijack)
	mp := testutil.NewMock("steer-r4-mock",
		testutil.Turn{ToolCalls: []provider.ToolCall{{ID: "p1", Name: "steer_probe", Arguments: `{}`}}},
		testutil.Turn{Text: "round two"},
		testutil.Turn{Text: "done"},
	)
	sink := event.FuncSink(func(event.Event) {})
	a := New(mp, reg, NewSession(""), Options{}, sink)
	hijack.agent = a

	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background(), "go") }()
	deadline := time.Now().Add(5 * time.Second)
	for !a.SteerRunActive() {
		if time.Now().After(deadline) {
			t.Fatal("steer intake never armed; the run loop did not start")
		}
		time.Sleep(2 * time.Millisecond)
	}
	if !a.SteerItem("item-r4-id-2a", func() (SteerPayload, error) {
		return SteerPayload{Text: "第一条补充"}, nil
	}) {
		t.Fatal("first steer should be accepted")
	}
	if !a.SteerItem("item-r4-id-2b", func() (SteerPayload, error) {
		return SteerPayload{Text: "第二条补充"}, nil
	}) {
		t.Fatal("second steer should be accepted")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Run failed: %v", err)
	}
	first := injectedSteerMessage(t, a, "第一条补充")
	second := injectedSteerMessage(t, a, "第二条补充")
	if first.ID == "" || second.ID == "" {
		t.Fatalf("steer transcript ids missing: %q / %q", first.ID, second.ID)
	}
	if first.ID == second.ID {
		t.Fatalf("two distinct steers share one transcript id %q (identity collision)", first.ID)
	}
}

func TestSteerMessageIDDigestInvariant(t *testing.T) {
	withID := provider.Message{
		Role: provider.RoleUser, Origin: provider.MessageOriginUser,
		Content:    MidTurnSteerPrefix + "\n补一张时序图",
		RawContent: "补一张时序图",
		ID:         "01JZTL2256R4STEERAAAAAAAAAAAAAA", CreatedAt: 1794751003946,
	}
	withoutID := withID
	withoutID.ID = ""
	withoutID.CreatedAt = 0
	foldedWith := messageForSessionIdentity(withID)
	foldedWithout := messageForSessionIdentity(withoutID)
	if !reflect.DeepEqual(foldedWith, foldedWithout) {
		t.Fatalf("identity fold diverges on steer id: with=%+v without=%+v (id must stay out of transcript identity)", foldedWith, foldedWithout)
	}
	if foldedWith.ID != "" {
		t.Fatalf("messageForSessionIdentity leaked ID %q into the identity fold", foldedWith.ID)
	}
}
