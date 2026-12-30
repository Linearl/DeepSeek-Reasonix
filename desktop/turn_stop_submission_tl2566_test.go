package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/event"
)

func TestListTabsTurnSubmissionTL2566(t *testing.T) {
	app, tab := newTabsBridgeFixtureTL2222(t)
	dir := t.TempDir()
	runner := &exactTurnRunner{started: make(chan struct{})}
	sink := newTabSink(tab.ID, nil, context.Background())
	setSinkApp(sink, app)
	done := make(chan struct{}, 1)
	sink.SetBotSink(event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			done <- struct{}{}
		}
	}))
	ctrl := control.New(control.Options{
		Runner: runner, Sink: sink, SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	t.Cleanup(ctrl.Close)
	app.mu.Lock()
	tab.Ctrl, tab.Sink, tab.Ready = ctrl, sink, true
	app.mu.Unlock()
	start, err := app.StartTurnForTab(tab.ID, "hold this turn", "submission-A")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctrl.Cancel()
		deadline := time.After(5 * time.Second)
		select {
		case <-done:
		case <-deadline:
			t.Error("missing TurnDone after cancellation")
			return
		}
		if boundary, pending := ctrl.TurnFinishingDone(); pending {
			select {
			case <-boundary:
			case <-deadline:
				t.Error("turn did not settle after TurnDone")
			}
		}
	})
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}
	if start.TurnID == "" || start.SubmissionID != "submission-A" {
		t.Fatalf("missing admission receipt: %+v", start)
	}
	check := func(want string) {
		t.Helper()
		tabs := app.ListTabs()
		if len(tabs) != 1 || tabs[0].ID != tab.ID || !tabs[0].Running ||
			tabs[0].TurnID != start.TurnID || tabs[0].TurnSubmissionID != want {
			t.Fatalf("ListTabs = %+v, want live turn %q with submission %q", tabs, start.TurnID, want)
		}
		data, err := json.Marshal(tabs[0])
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(data, &wire); err != nil {
			t.Fatal(err)
		}
		id, present := wire["turnSubmissionId"]
		if present != (want != "") || (present && id != want) {
			t.Fatalf("turnSubmissionId = %v (present=%v), want %q or omitted if empty", id, present, want)
		}
	}
	check(start.SubmissionID)
	// A binding change clears the sink even while the ledger retains A.
	sink.SetSessionGeneration(sink.SessionGenerationSnapshot() + 1)
	check("")
}

type submissionLookupTL2566 struct{ stubSessionAPI }

func (*submissionLookupTL2566) TurnIDForSubmission(id string) string {
	return map[string]string{"submission-A": "turn_A", "submission-B": "turn_B"}[id]
}

func TestDesktopTurnIDsRequireExactSubmissionTL2566(t *testing.T) {
	ctrl := &submissionLookupTL2566{}
	reserved := func(t *testing.T, id string) *tabEventSink {
		t.Helper()
		sink := newTabSink("tab", nil, context.Background())
		if !sink.TryBeginTurn(id) {
			t.Fatal("could not reserve submission")
		}
		return sink
	}
	for _, tc := range []struct {
		name, turn, submission, want string
	}{
		{"same_turn", "turn_A", "submission-A", "submission-A"},
		{"sink_ahead", "turn_A", "submission-B", ""},
		{"status_ahead", "turn_B", "submission-A", ""},
		{"next_turn", "turn_B", "submission-B", "submission-B"},
		{"unknown_submission", "turn_B", "unknown", ""},
		{"both_turns_empty", "", "unknown", ""},
		{"empty_turn", "", "submission-A", ""},
		{"empty_submission", "turn_A", "", ""},
		{"case_mismatch", "turn_a", "submission-A", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tab := &WorkspaceTab{Ctrl: ctrl, Sink: reserved(t, tc.submission)}
			turn, id := desktopTurnIDs(tab, tc.turn)
			if turn != tc.turn || id != tc.want {
				t.Fatalf("got (%q, %q), want (%q, %q)", turn, id, tc.turn, tc.want)
			}
		})
	}
	for name, tab := range map[string]*WorkspaceTab{
		"no_sink":    {Ctrl: ctrl},
		"legacy":     {Ctrl: &stubSessionAPI{}, Sink: reserved(t, "submission-A")},
		"no_control": {Sink: reserved(t, "submission-A")},
	} {
		t.Run(name, func(t *testing.T) {
			if turn, id := desktopTurnIDs(tab, "turn_A"); turn != "turn_A" || id != "" {
				t.Fatalf("got (%q, %q), want turn_A without a submission", turn, id)
			}
		})
	}
}
