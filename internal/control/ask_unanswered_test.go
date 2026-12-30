package control

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/tool"
)

// tl2602 B tests — the answerable trace for an ask that died on a cancel.

// unansweredSink keeps every event so the tests can read the notice and the
// receipt payload in arrival order.
type unansweredSink struct {
	mu     sync.Mutex
	events []event.Event
}

func (s *unansweredSink) Emit(e event.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, e)
}

func (s *unansweredSink) all() []event.Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]event.Event(nil), s.events...)
}

func (s *unansweredSink) byCode(code string) []event.Event {
	var out []event.Event
	for _, e := range s.all() {
		if e.Kind == event.Notice && e.Code == code {
			out = append(out, e)
		}
	}
	return out
}

// unansweredFixture runs a guarded turn blocked on an attended ask and waits
// for the panel to be out. cancel ends the turn; the returned channel carries
// the ask's error.
func unansweredFixture(t *testing.T) (*Controller, *unansweredSink, context.CancelFunc, <-chan error) {
	t.Helper()
	sink := &unansweredSink{}
	ag := agent.New(nil, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
	// The inbox a late answer queues into needs a persisted session path.
	dir := t.TempDir()
	c := New(Options{Runner: ag, Executor: ag, Sink: sink, SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl")})
	unansweredSinkByCtrl.Store(c, sink)
	t.Cleanup(func() { unansweredSinkByCtrl.Delete(c); c.Close() })
	askErr := make(chan error, 1)
	started := make(chan struct{})
	c.runGuarded(func(ctx context.Context) error {
		close(started)
		_, err := c.Ask(ctx, askProbeQuestions())
		askErr <- err
		return err
	})
	<-started
	deadline := time.Now().Add(controlTestReceiveWindow)
	for {
		if _, pending := c.approval.snapshotPrompts(); len(pending) == 1 {
			return c, sink, func() { c.CancelFrom(CancelSourceStopButton) }, askErr
		}
		if time.Now().After(deadline) {
			t.Fatal("the attended ask never surfaced")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// 面板发出后回合被取消 → 留下记录：一条 durable 回执 + 一条可检索 notice，
// 且回执 outcome 是 unanswered（与 answered/auto_answered 可区分）。
func TestCancelledAskLeavesAnswerableTrace(t *testing.T) {
	c, sink, cancel, askErr := unansweredFixture(t)
	cancel()
	if err := <-askErr; !errors.Is(err, context.Canceled) {
		t.Fatalf("ask err = %v, want context.Canceled", err)
	}

	notices := sink.byCode(askUnansweredNoticeCode)
	if len(notices) != 1 {
		t.Fatalf("unanswered notices = %d, want exactly one", len(notices))
	}
	if notices[0].ItemID == "" || notices[0].Level != event.LevelWarn {
		t.Fatalf("notice must carry the ask id and warn: %+v", notices[0])
	}
	receipts := sessionAskReceipts(t, c)
	if len(receipts) != 1 || receipts[0].Outcome != askUnansweredOutcome || receipts[0].ID != notices[0].ItemID {
		t.Fatalf("receipts = %+v, want one unanswered receipt keyed to the ask id", receipts)
	}
	if dec, ok := c.FinalPromptDecision(notices[0].ItemID); !ok || dec.Outcome != askUnansweredOutcome {
		t.Fatalf("final decision ledger = %+v ok=%v, want an unanswered row", dec, ok)
	}
}

// 补答 → 投递进会话：作为一条 follow-up 进收件箱，正文引用原问题并带用户的回答。
func TestLateAnswerQueuesFollowupQuotingTheQuestion(t *testing.T) {
	c, _, cancel, askErr := unansweredFixture(t)
	cancel()
	<-askErr
	askIDStr := unansweredAskID(t, c)

	itemID, err := c.AnswerUnansweredAsk(askIDStr, "Which fix?", "A")
	if err != nil {
		t.Fatalf("late answer: %v", err)
	}
	if itemID == "" {
		t.Fatal("late answer returned no inbox item id")
	}
	meta, env, err := c.ReadInboxItem(itemID)
	if err != nil {
		t.Fatalf("read inbox item: %v", err)
	}
	if meta.Source != askLateAnswerSource || meta.Intent != sessioninbox.IntentFollowup {
		t.Fatalf("item = source:%q intent:%q, want %q/%q", meta.Source, meta.Intent, askLateAnswerSource, sessioninbox.IntentFollowup)
	}
	if !strings.Contains(env.SubmitText, "Which fix?") || !strings.Contains(env.SubmitText, "A") {
		t.Fatalf("follow-up must quote the question and carry the answer; got %q", env.SubmitText)
	}
	// A double-click is one item (idempotency keyed on the ask id).
	again, err := c.AnswerUnansweredAsk(askIDStr, "Which fix?", "A")
	if err != nil {
		t.Fatalf("second late answer: %v", err)
	}
	if again != itemID {
		t.Fatalf("second late answer created a new item %q, want the idempotent %q", again, itemID)
	}
}

// 回合仍在跑时补答不得打断：另一回合在跑时投递，只入队、不派发，回合结束后才派发。
func TestLateAnswerWhileTurnRunsStaysQueued(t *testing.T) {
	c, _, cancel, askErr := unansweredFixture(t)
	cancel()
	<-askErr
	askIDStr := unansweredAskID(t, c)

	// A fresh turn now runs and blocks.
	turnStarted := make(chan struct{})
	release := make(chan struct{})
	c.runGuarded(func(ctx context.Context) error {
		close(turnStarted)
		<-release
		return nil
	})
	<-turnStarted

	itemID, err := c.AnswerUnansweredAsk(askIDStr, "Which fix?", "A")
	if err != nil {
		t.Fatalf("late answer: %v", err)
	}
	if st := c.RuntimeStatus(); !st.Running {
		t.Fatal("fixture: the blocking turn must still be running")
	}
	// The item is queued, not consumed.
	if _, _, err := c.ReadInboxItem(itemID); err != nil {
		t.Fatalf("the late answer must be durably queued while the turn runs: %v", err)
	}
	snap := c.InboxSnapshot()
	if len(snap.Items) != 1 || snap.Items[0].State != sessioninbox.StateQueued {
		t.Fatalf("inbox = %+v, want exactly one queued item", snap.Items)
	}
	close(release)
}

// 三种不留：正常作答、autopilot 自答、心跳拒绝。
func TestAnsweredAutopilotAndHeartbeatAsksLeaveNoUnansweredTrace(t *testing.T) {
	t.Run("answered", func(t *testing.T) {
		sink := &unansweredSink{}
		ag := agent.New(nil, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
		c := New(Options{Runner: ag, Executor: ag, Sink: sink, SessionDir: t.TempDir()})
		t.Cleanup(c.Close)
		done := make(chan struct{})
		go func() { defer close(done); _, _ = c.Ask(context.Background(), askProbeQuestions()) }()
		waitForAskId(t, c)
		id := c.PendingPromptIdentities()[0].PromptID
		c.AnswerQuestion(id, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"A"}}})
		<-done
		assertNoUnansweredTrace(t, c, sink)
	})
	t.Run("autopilot auto-decide", func(t *testing.T) {
		sink := &unansweredSink{}
		ag := agent.New(nil, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
		c := New(Options{Runner: ag, Executor: ag, Sink: sink, SessionDir: t.TempDir(),
			Autopilot: true, AutopilotMaxRuntime: time.Minute, AutopilotAskWait: 20 * time.Millisecond})
		t.Cleanup(c.Close)
		if _, err := c.Ask(context.Background(), askActivityQuestion()); err != nil {
			t.Fatalf("autopilot ask err = %v", err)
		}
		assertNoUnansweredTrace(t, c, sink)
	})
	t.Run("heartbeat refusal", func(t *testing.T) {
		sink := &unansweredSink{}
		ag := agent.New(nil, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
		c := New(Options{Runner: ag, Executor: ag, Sink: sink, SessionDir: t.TempDir()})
		t.Cleanup(c.Close)
		if _, err := c.Ask(withHeartbeatTurn(context.Background()), askActivityQuestion()); err != nil {
			t.Fatalf("heartbeat ask err = %v", err)
		}
		assertNoUnansweredTrace(t, c, sink)
	})
}

// unansweredSinkByCtrl maps each fixture controller back to the sink it was
// built with: New wraps the sink (inboxEventSink), so c.sink cannot be cast back.
var unansweredSinkByCtrl sync.Map

func sinkOf(t *testing.T, c *Controller) *unansweredSink {
	t.Helper()
	v, ok := unansweredSinkByCtrl.Load(c)
	if !ok {
		t.Fatal("fixture: no sink registered for this controller")
	}
	return v.(*unansweredSink)
}

// unansweredAskID reads the ask id off the unanswered notice the cancel left.
func unansweredAskID(t *testing.T, c *Controller) string {
	t.Helper()
	notices := sinkOf(t, c).byCode(askUnansweredNoticeCode)
	if len(notices) != 1 {
		t.Fatalf("fixture: expected exactly one unanswered notice, got %d", len(notices))
	}
	return notices[0].ItemID
}

func waitForAskId(t *testing.T, c *Controller) {
	t.Helper()
	deadline := time.Now().Add(controlTestReceiveWindow)
	for len(c.PendingPromptIdentities()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the ask never became pending")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func assertNoUnansweredTrace(t *testing.T, c *Controller, sink *unansweredSink) {
	t.Helper()
	if got := sink.byCode(askUnansweredNoticeCode); len(got) != 0 {
		t.Fatalf("an answered/decided ask left an unanswered notice: %+v", got)
	}
	for _, r := range sessionAskReceipts(t, c) {
		if r.Outcome == askUnansweredOutcome {
			t.Fatalf("an answered/decided ask left an unanswered receipt: %+v", r)
		}
	}
}

// sessionAskReceipts reads every ask decision receipt the session holds,
// through the public snapshot (the same path a reload replays).
func sessionAskReceipts(t *testing.T, c *Controller) []*provider.DecisionReceipt {
	t.Helper()
	if c.executor == nil || c.executor.Session() == nil {
		t.Fatal("fixture: the controller has no session to read receipts from")
	}
	var out []*provider.DecisionReceipt
	for _, m := range c.executor.Session().Snapshot() {
		if m.DecisionReceipt != nil && m.DecisionReceipt.Kind == "ask" {
			out = append(out, m.DecisionReceipt)
		}
		for _, r := range m.DecisionReceipts {
			if r != nil && r.Kind == "ask" {
				out = append(out, r)
			}
		}
	}
	return out
}
