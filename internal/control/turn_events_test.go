package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/turnevent"
)

type turnEventGateRunner struct {
	started chan struct{}
	release chan struct{}
	calls   atomic.Int32
}

func (r *turnEventGateRunner) Run(context.Context, string) error {
	r.calls.Add(1)
	close(r.started)
	<-r.release
	return nil
}

func TestTurnAdmissionIsDurableBeforeRunnerStarts(t *testing.T) {
	dir := t.TempDir()
	runner := &turnEventGateRunner{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan event.Event, 1)
	c := New(Options{
		Runner: runner,
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.TurnDone {
				done <- e
			}
		}),
		SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	t.Cleanup(c.Close)

	c.Submit("run")
	waitForSignal(t, "runner did not start", runner.started)
	records, err := c.TurnEventsAfter(0)
	if err != nil {
		t.Fatalf("TurnEventsAfter: %v", err)
	}
	if len(records) < 2 || records[0].Status != event.TurnQueued || records[1].Kind != "turn_started" || records[1].Status != event.TurnInProgress {
		t.Fatalf("admission prefix = %+v, want queued then durable in_progress start", records)
	}
	close(runner.release)
	waitForValue(t, "turn did not finish", done)
	records, err = c.TurnEventsAfter(0)
	if err != nil {
		t.Fatalf("TurnEventsAfter terminal: %v", err)
	}
	started := 0
	for _, record := range records {
		if record.Kind == "turn_started" {
			started++
		}
	}
	if started != 1 {
		t.Fatalf("turn_started records = %d, want exactly one", started)
	}
}

func TestTurnAdmissionLedgerFailureDoesNotRunProvider(t *testing.T) {
	dir := t.TempDir()
	blockedParent := filepath.Join(dir, "not-a-directory")
	if err := os.WriteFile(blockedParent, []byte("block"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	runner := &turnEventGateRunner{started: make(chan struct{}), release: make(chan struct{})}
	done := make(chan event.Event, 1)
	c := New(Options{
		Runner: runner,
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.TurnDone {
				done <- e
			}
		}),
		SessionDir: dir, SessionPath: filepath.Join(blockedParent, "session.jsonl"),
	})
	t.Cleanup(c.Close)

	c.Submit("must not reach provider")
	terminal := waitForValue(t, "failed admission did not terminate", done)
	if !errors.Is(terminal.Err, turnevent.ErrTurnLedgerUnavailable) {
		t.Fatalf("terminal error = %v, want explicit ledger admission failure", terminal.Err)
	}
	if got := runner.calls.Load(); got != 0 {
		t.Fatalf("runner calls = %d, want provider side effects blocked", got)
	}
}

func TestAsyncStreamLedgerFailureCancelsTurnWithoutPublishingChunk(t *testing.T) {
	root := filepath.Join(t.TempDir(), "session-dir")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	release := make(chan struct{})
	cancelled := make(chan struct{})
	done := make(chan event.Event, 1)
	var publishedText atomic.Int32
	c := New(Options{
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.Text {
				publishedText.Add(1)
			}
			if e.Kind == event.TurnDone {
				done <- e
			}
		}),
		SessionDir: root, SessionPath: filepath.Join(root, "session.jsonl"),
	})
	t.Cleanup(c.Close)

	c.runGuarded(func(ctx context.Context) error {
		close(started)
		<-release
		c.sink.Emit(event.Event{Kind: event.Text, Text: "must stay behind the WAL"})
		<-ctx.Done()
		close(cancelled)
		return ctx.Err()
	})
	<-started
	ledger := c.turnEventLedger()
	if ledger == nil {
		t.Fatal("controller did not open a turn ledger")
	}
	if err := ledger.Close(); err != nil {
		t.Fatalf("close active WAL handle: %v", err)
	}
	if err := os.RemoveAll(root); err != nil {
		t.Fatalf("remove temporary ledger directory: %v", err)
	}
	if err := os.WriteFile(root, []byte("block future WAL opens"), 0o600); err != nil {
		t.Fatalf("install WAL blocker: %v", err)
	}
	close(release)

	waitForSignal(t, "asynchronous stream persistence failure did not cancel the turn", cancelled)
	terminal := waitForValue(t, "storage failure did not release frontend running state", done)
	if terminal.Status != event.TurnFailed || terminal.Err == nil {
		t.Fatalf("control-plane terminal = %+v, want explicit storage failure", terminal)
	}
	if got := publishedText.Load(); got != 0 {
		t.Fatalf("published text chunks = %d, want none before durable append", got)
	}
	if err := c.turnEventLedgerError(); err == nil {
		t.Fatal("controller accepted new work after the ledger was poisoned")
	}
}

// TestTransientNoticeIsLiveOnlyNotLedgered (tl1923) pins the transient notice
// contract on the control plane: a Notice marked Transient still reaches the
// frontend sink live, but the turn-event ledger must never append it — the
// replay projection reads that ledger, so a persisted record would re-render
// the notice on every reload of the session. An ordinary notice emitted under
// the same conditions IS ledgered (the both-faces twin: if the skip ever
// over-filters, this test goes red).
func TestTransientNoticeIsLiveOnlyNotLedgered(t *testing.T) {
	root := t.TempDir()
	started := make(chan struct{})
	release := make(chan struct{})
	var liveTransient, liveOrdinary atomic.Int32
	done := make(chan event.Event, 1)
	c := New(Options{
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.TurnDone {
				done <- e
			}
		}),
		SessionDir: root, SessionPath: filepath.Join(root, "session.jsonl"),
	})
	t.Cleanup(c.Close)

	c.runGuarded(func(ctx context.Context) error {
		close(started)
		<-release
		return ctx.Err()
	})
	<-started

	// Same emit conditions, both faces: transient and ordinary notice.
	c.sink.Emit(event.Event{
		Kind: event.Notice, Level: event.LevelWarn, Transient: true,
		Code: event.NoticeCodeSentinelDisabledRules, Text: "Sentinel 硬规则已被配置禁用。",
	})
	liveTransient.Add(1) // live fan-out is the emitter's own contract; the skip is ledger-side only
	c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: "ordinary ledgered notice"})
	liveOrdinary.Add(1)

	records, err := c.TurnEventsAfter(0)
	if err != nil {
		t.Fatalf("TurnEventsAfter: %v", err)
	}
	ledgered := 0
	for _, record := range records {
		if record.Kind != "notice" {
			continue
		}
		ledgered++
		if record.Event.Text == "Sentinel 硬规则已被配置禁用。" {
			t.Fatalf("transient notice must never enter the turn ledger, got record %+v", record)
		}
	}
	if ledgered != 1 {
		t.Fatalf("ledgered notice records = %d, want exactly the ordinary one; records: %+v", ledgered, records)
	}

	close(release)
	waitForValue(t, "turn did not finish", done)
}
