package main

import (
	"net/http"
	"testing"

	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/servepool"
)

type tl2497AskTimerStub struct {
	tl2516PromptStub
	identity  control.PromptIdentity
	snapshot  control.AskTimerSnapshot
	available bool
	reads     []control.PromptIdentity
	onRead    func()
}

func (s *tl2497AskTimerStub) PendingAskTimer(identity control.PromptIdentity) (control.AskTimerSnapshot, bool) {
	s.mu.Lock()
	s.reads = append(s.reads, identity)
	snapshot, available := s.snapshot, s.available && identity == s.identity
	onRead := s.onRead
	s.mu.Unlock()
	if onRead != nil {
		onRead()
	}
	return snapshot, available
}

func TestTl2497AskTimerSnapshotRunningPausedAndOnlyPendingAsks(t *testing.T) {
	running := control.PromptIdentity{PromptID: "ask-running", TurnID: "turn-1", RuntimeEpoch: "epoch-1", Kind: control.PromptAsk}
	paused := control.PromptIdentity{PromptID: "ask-paused", TurnID: "turn-1", RuntimeEpoch: "epoch-1", Kind: control.PromptAsk}
	approval := control.PromptIdentity{PromptID: "approval", TurnID: "turn-1", RuntimeEpoch: "epoch-1", Kind: control.PromptApproval}
	stub := &tl2497AskTimerStub{
		tl2516PromptStub: tl2516PromptStub{tl2222p3PromptStub: tl2222p3PromptStub{
			identities: []control.PromptIdentity{running, paused, approval},
			asks:       map[string][]event.AskQuestion{"ask-running": {{ID: "q1"}}, "ask-paused": {{ID: "q2"}}},
		}},
	}
	app, tab := newTl2516Fixture(t, stub)
	stub.identity, stub.snapshot, stub.available = running, control.AskTimerSnapshot{State: "running", RemainingMs: 12500, Revision: 1}, true

	// The timer contract is per complete identity, so switch the fixture's
	// authoritative sample between the two asks without changing prompt state.
	stub.onRead = func() {
		stub.mu.Lock()
		defer stub.mu.Unlock()
		if len(stub.reads) == 1 {
			stub.identity = paused
			stub.snapshot = control.AskTimerSnapshot{State: "paused", Revision: 4}
		}
	}
	payload := tl2516Decode(t, app.gatewayTabPrompts(tab.ID))
	entries := tl2516Entries(t, payload)
	byID := map[string]servepool.TabPromptEntry{}
	for _, entry := range entries {
		byID[entry.RequestID] = entry
	}
	if got := byID[running.PromptID].AskTimer; got == nil || got.State != "running" || got.RemainingMs != 12500 || got.Revision != 1 {
		t.Fatalf("running timer = %+v", got)
	}
	if got := byID[paused.PromptID].AskTimer; got == nil || got.State != "paused" || got.RemainingMs != 0 || got.Revision != 4 {
		t.Fatalf("paused timer = %+v, want no remaining milliseconds", got)
	}
	rawEntries := payload["requests"].([]any)
	pausedWire := rawEntries[1].(map[string]any)["askTimer"].(map[string]any)
	if _, present := pausedWire["remainingMs"]; present {
		t.Fatalf("paused timer includes remainingMs: %+v", pausedWire)
	}
	if byID[approval.PromptID].AskTimer != nil {
		t.Fatalf("approval carried ask timer: %+v", byID[approval.PromptID])
	}
	if len(stub.reads) != 2 || stub.reads[0] != running || stub.reads[1] != paused {
		t.Fatalf("timer read identities = %+v", stub.reads)
	}

	pausedDetail := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, paused.PromptID))
	if got, ok := pausedDetail["askTimer"].(map[string]any); !ok || len(got) != 2 ||
		got["state"] != "paused" || got["revision"] != float64(4) {
		t.Fatalf("wrong paused timer in pending detail: %+v", pausedDetail)
	}
	runningDetailStub := &tl2497AskTimerStub{tl2516PromptStub: tl2516PromptStub{tl2222p3PromptStub: tl2222p3PromptStub{
		identities: []control.PromptIdentity{running},
		asks:       map[string][]event.AskQuestion{running.PromptID: {{ID: "q1"}}},
	}}, identity: running, snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 12500, Revision: 1}, available: true}
	runningApp, runningTab := newTl2516Fixture(t, runningDetailStub)
	runningDetail := tl2516Decode(t, runningApp.gatewayTabPromptDetail(runningTab.ID, running.PromptID))
	if got, ok := runningDetail["askTimer"].(map[string]any); !ok || len(got) != 3 ||
		got["state"] != "running" || got["revision"] != float64(1) || got["remainingMs"] != float64(12500) {
		t.Fatalf("wrong running timer in pending detail: %+v", runningDetail)
	}
}

func TestTl2497AskTimerOmitsUnavailableInvalidAndNonPendingValues(t *testing.T) {
	identity := control.PromptIdentity{PromptID: "ask-1", TurnID: "turn-1", RuntimeEpoch: "epoch-1", Kind: control.PromptAsk}
	cases := []struct {
		name           string
		snapshot       control.AskTimerSnapshot
		available      bool
		sampleIdentity control.PromptIdentity
		questions      bool
	}{
		{name: "unknown snapshot", snapshot: control.AskTimerSnapshot{State: "unknown", Revision: 1}, available: true, questions: true},
		{name: "zero revision", snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 1}, available: true, questions: true},
		{name: "nonpositive remaining", snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 0, Revision: 1}, available: true, questions: true},
		{name: "negative remaining", snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: -1, Revision: 1}, available: true, questions: true},
		{name: "paused with remaining value", snapshot: control.AskTimerSnapshot{State: "paused", RemainingMs: 1, Revision: 1}, available: true, questions: true},
		{name: "wrong prompt", snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 1000, Revision: 1}, available: true, sampleIdentity: control.PromptIdentity{PromptID: "other", TurnID: "turn-1", RuntimeEpoch: "epoch-1", Kind: control.PromptAsk}, questions: true},
		{name: "wrong turn", snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 1000, Revision: 1}, available: true, sampleIdentity: control.PromptIdentity{PromptID: "ask-1", TurnID: "old-turn", RuntimeEpoch: "epoch-1", Kind: control.PromptAsk}, questions: true},
		{name: "wrong runtime epoch", snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 1000, Revision: 1}, available: true, sampleIdentity: control.PromptIdentity{PromptID: "ask-1", TurnID: "turn-1", RuntimeEpoch: "old-epoch", Kind: control.PromptAsk}, questions: true},
		{name: "details unavailable", snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 1000, Revision: 1}, available: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			asks := map[string][]event.AskQuestion{}
			if tc.questions {
				asks[identity.PromptID] = []event.AskQuestion{{ID: "q1"}}
			}
			stub := &tl2497AskTimerStub{tl2516PromptStub: tl2516PromptStub{tl2222p3PromptStub: tl2222p3PromptStub{
				identities: []control.PromptIdentity{identity},
				asks:       asks,
			}}, identity: identity, snapshot: tc.snapshot, available: tc.available}
			if tc.sampleIdentity.PromptID != "" {
				stub.identity = tc.sampleIdentity
			}
			app, tab := newTl2516Fixture(t, stub)
			payload := tl2516Decode(t, app.gatewayTabPrompts(tab.ID))
			entries := tl2516Entries(t, payload)
			if len(entries) != 1 || entries[0].AskTimer != nil {
				t.Fatalf("snapshot = %+v, want timer omitted", entries)
			}
			detail := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, identity.PromptID))
			if detail["askTimer"] != nil {
				t.Fatalf("detail = %+v, want timer omitted", detail)
			}
			if !tc.questions && len(stub.reads) != 0 {
				t.Fatalf("timer sampled without available ask detail: %+v", stub.reads)
			}
		})
	}
	oldApp, oldTab := newTl2516Fixture(t, &tl2516PromptStub{tl2222p3PromptStub: tl2222p3PromptStub{
		identities: []control.PromptIdentity{identity},
		asks:       map[string][]event.AskQuestion{identity.PromptID: {{ID: "q1"}}},
	}})
	oldPayload := tl2516Decode(t, oldApp.gatewayTabPrompts(oldTab.ID))
	if entries := tl2516Entries(t, oldPayload); len(entries) != 1 || entries[0].AskTimer != nil {
		t.Fatalf("old controller snapshot = %+v, want optional timer omitted", entries)
	}
	oldDetail := tl2516Decode(t, oldApp.gatewayTabPromptDetail(oldTab.ID, identity.PromptID))
	if oldDetail["askTimer"] != nil {
		t.Fatalf("old controller detail = %+v, want optional timer omitted", oldDetail)
	}

	resolvedStub := &tl2497AskTimerStub{tl2516PromptStub: tl2516PromptStub{
		ledger: map[string]control.PromptFinalDecision{identity.PromptID: {PromptID: identity.PromptID, Kind: control.PromptAsk, Outcome: "answered"}},
	}, identity: identity, snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 9000, Revision: 2}, available: true}
	app, tab := newTl2516Fixture(t, resolvedStub)
	detail := tl2516Decode(t, app.gatewayTabPromptDetail(tab.ID, identity.PromptID))
	if detail["state"] != "resolved" || detail["askTimer"] != nil || len(resolvedStub.reads) != 0 {
		t.Fatalf("resolved detail sampled or carried timer: %+v, reads=%+v", detail, resolvedStub.reads)
	}
}

func TestTl2497AskTimerReadUsesIdentityAndCheckedBinding(t *testing.T) {
	identity := control.PromptIdentity{PromptID: "ask-1", TurnID: "turn-1", RuntimeEpoch: "epoch-1", Kind: control.PromptAsk}
	stub := &tl2497AskTimerStub{
		tl2516PromptStub: tl2516PromptStub{tl2222p3PromptStub: tl2222p3PromptStub{
			identities: []control.PromptIdentity{identity},
			asks:       map[string][]event.AskQuestion{identity.PromptID: {{ID: "q1"}}},
		}},
		identity: identity, snapshot: control.AskTimerSnapshot{State: "running", RemainingMs: 5000, Revision: 2}, available: true,
	}
	app, tab := newTl2516Fixture(t, stub)
	stub.onRead = func() {
		app.mu.Lock()
		tab.SessionPath = "C:/ws/tl2516/rebound.jsonl"
		app.mu.Unlock()
	}
	resp := app.gatewayTabPrompts(tab.ID)
	if resp.Status != http.StatusConflict || resp.Code != "bind_conflict" {
		t.Fatalf("late timer read response = %+v, want checked-read bind conflict", resp)
	}
	if len(stub.reads) != 1 || stub.reads[0] != identity {
		t.Fatalf("timer read identities = %+v, want the captured complete identity", stub.reads)
	}
}
