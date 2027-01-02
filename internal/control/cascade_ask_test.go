package control

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/turnevent"
)

// Task 225 round-2: the cascade delegate must answer per the source's own
// policy, give up boundedly when the source is unattended, and stop before
// the chain can cycle. The switch is experimental, so each test arms the
// isolated REASONIX_HOME config first (the same pattern config's own tests
// use).
func enableCascadeApproval(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load isolated config: %v", err)
	}
	if err := cfg.SetExperimentalCascadeApproval(true); err != nil {
		t.Fatalf("arm cascade approval: %v", err)
	}
	// SaveTo the isolated home: Save() with no SourcePath falls back to the
	// RELATIVE "reasonix.toml" — i.e. the package working directory — which
	// leaked a config file into internal/control the first time this ran.
	if err := cfg.SaveTo(filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("save isolated config: %v", err)
	}
	start := time.Now()
	if !config.CascadeApprovalLive() {
		t.Fatal("cascade approval switch did not take effect in the isolated home")
	}
	t.Logf("isolated live cascade switch read: %v", time.Since(start))
}

type cascadeStubAsker struct {
	calls   atomic.Int32
	block   bool
	answers []event.AskAnswer
}

func (s *cascadeStubAsker) Ask(ctx context.Context, questions []event.AskQuestion) ([]event.AskAnswer, error) {
	s.calls.Add(1)
	if s.block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return s.answers, nil
}

// cascadeStubSource declares the task source's capability for routeAsk
// (task 1022): a live, human, ask-responder source with a mounted answer
// surface (tl2681 LiveResponder — the shape the old fixtures used to get
// implicitly from the ambient switch alone; the approval lane's answer-
// surface screen needs the declaration now).
func cascadeStubSource() *CascadeSource {
	return &CascadeSource{Contact: "src-contact", AskResponder: true, Liveness: true, LiveResponder: true}
}

func delegatedApprovalContext(ctx context.Context, c *Controller, source string) context.Context {
	c.onCascadeSourceCapability = func(contact string) *CascadeSource {
		return &CascadeSource{Contact: contact, AskResponder: true, Liveness: true, LiveResponder: true}
	}
	return context.WithValue(ctx, approvalSourceKey{c, c.SessionPath()}, approvalSource{contact: source, messageID: "test-message"})
}

func cascadeAskFixture(t *testing.T, stub *cascadeStubAsker) *Controller {
	t.Helper()
	c := New(Options{Sink: &askProbeSink{}, SessionDir: t.TempDir(), ApprovalTimeout: 120 * time.Millisecond})
	// tl2681: the ask-mode gate keeps an approval on its local panel, so the
	// cascade-mechanics fixtures must run in a non-ask posture (auto) — the
	// same reason cascadeAutopilotFixture exists for tl2602.
	c.SetToolApprovalMode(ToolApprovalAuto)
	wireCascadeStub(c, stub)
	return c
}

func wireCascadeStub(c *Controller, stub *cascadeStubAsker) {
	if stub == nil {
		return
	}
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
		return stub, "src-contact", true
	}
	c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
}

// cascadeAutopilotFixture is the posture that still cascades after tl2602
// (用户 2026-12-30 拍板): an attended session keeps its prompt local, so every
// cascade-mechanics test below runs on autopilot. AutopilotMaxRuntime must be
// set or New leaves the autopilot flag off (the session would be attended).
func cascadeAutopilotFixture(t *testing.T, stub *cascadeStubAsker) *Controller {
	t.Helper()
	c := New(Options{
		Sink: &askProbeSink{}, SessionDir: t.TempDir(), ApprovalTimeout: 120 * time.Millisecond,
		Autopilot: true, AutopilotMaxRuntime: time.Minute,
	})
	// tl2681: ask mode never forwards approvals — mechanics tests run auto.
	c.SetToolApprovalMode(ToolApprovalAuto)
	wireCascadeStub(c, stub)
	return c
}

// tl2602 对偶: an attended session never reaches the delegate, however legal
// the hop is — the question surfaces on the session's own panel instead.
func TestAttendedAskKeepsPromptLocalDespiteLegalSource(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{block: true}
	sink := &promptEventSink{}
	c := New(Options{Sink: sink, SessionDir: t.TempDir(), ApprovalTimeout: 120 * time.Millisecond})
	wireCascadeStub(c, stub)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan struct{})
	var answers []event.AskAnswer
	var err error
	go func() {
		defer close(done)
		answers, err = c.Ask(ctx, highRiskQuestion())
	}()
	askID := ""
	for askID == "" {
		for _, e := range sink.all() {
			if e.Kind == event.AskRequest {
				askID = e.ItemID
			}
		}
		if askID != "" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("the local ask panel never surfaced for the attended session")
		case <-time.After(5 * time.Millisecond):
		}
	}
	c.AnswerQuestion(askID, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"Hold"}}})
	waitForSignal(t, "attended ask did not return after the local answer", done)
	if err != nil {
		t.Fatalf("attended ask err = %v, want the local user's answer", err)
	}
	if len(answers) != 1 || answers[0].Selected[0] != "Hold" {
		t.Fatalf("answers = %+v, want the local panel's selection", answers)
	}
	if stub.calls.Load() != 0 {
		t.Fatalf("delegate calls = %d, want 0 — an attended session must not cascade (tl2602)", stub.calls.Load())
	}
}

// The source's Ask answers directly — the delegate returns its answers to the
// child untouched (its own autopilot/user semantics decided inside). tl2602:
// the child is autopilot here; an attended child keeps its prompt local.
func TestCascadeDelegateAnswersForTheChild(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "q1", Selected: []string{"A"}}}}
	c := cascadeAutopilotFixture(t, stub)

	got, err := c.Ask(context.Background(), highRiskQuestion())
	if err != nil {
		t.Fatalf("delegated ask: %v", err)
	}
	if len(got) != 1 || len(got[0].Selected) != 1 || got[0].Selected[0] != "A" {
		t.Fatalf("answers = %+v, want the delegate's answer", got)
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("delegate calls = %d, want 1", stub.calls.Load())
	}
}

// The parent's deadline bounds an already dispatched hop. A live config
// read can outlast 60 ms on disk, so advance the deadline only once the
// delegate is blocked. Keep the wall-clock guard outside the test clock.
func TestCascadeDelegateTimeoutFallsBackBounded(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{block: true}
	c := cascadeAutopilotFixture(t, stub)
	defer c.Close()

	start := time.Now()
	synctest.Test(t, func(t *testing.T) {
		const budget = 60 * time.Millisecond
		ctx, cancel := context.WithTimeout(t.Context(), budget)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := c.Ask(ctx, highRiskQuestion())
			done <- err
		}()
		synctest.Wait()
		if stub.calls.Load() != 1 || ctx.Err() != nil || len(done) != 0 {
			t.Fatalf("before deadline: calls=%d parent=%v finished=%t", stub.calls.Load(), ctx.Err(), len(done) != 0)
		}
		time.Sleep(budget)
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, context.DeadlineExceeded) || c.PendingPrompt() {
				t.Fatalf("parent deadline: err=%v pending=%t", err, c.PendingPrompt())
			}
		default:
			t.Fatalf("ask still blocked after %v", budget)
		}
	})
	if stub.calls.Load() != 1 {
		t.Fatalf("delegate calls = %d, want the bounded attempt to reach it", stub.calls.Load())
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("ask took %v; the combined delegate+local bounds must keep it short", elapsed)
	}
}

// A chain that grants itself would otherwise stack Ask frames forever: once
// the stamped depth reaches the bound the prompt stays local and the delegate
// is never consulted. tl2602: autopilot child, so the bound — not the attended
// posture — is what keeps the prompt local.
func TestCascadeHopBoundKeepsPromptLocal(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{}
	c := cascadeAutopilotFixture(t, stub)

	ctx := context.Background()
	for i := 0; i < agent.MaxCascadeHops(); i++ {
		ctx = agent.WithCascadeHop(ctx)
	}
	if !agent.CascadeHopExhausted(ctx) {
		t.Fatalf("hop depth %d must be exhausted at the bound %d", agent.MaxCascadeHops(), agent.MaxCascadeHops())
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		_, err := c.Ask(ctx, highRiskQuestion())
		if !errors.Is(err, context.DeadlineExceeded) && err == nil {
			t.Errorf("bounded local wait must end with an error, got %v", err)
		}
	}()
	waitForSignal(t, "hop-exhausted prompt must not block past the local bound", done)
	if stub.calls.Load() != 0 {
		t.Fatalf("delegate calls = %d, want 0 once the hop bound is reached", stub.calls.Load())
	}
}

// The sensitive-write approval path cascades the same way the Ask path does
// (the pre-225 gap the task's open question asked about: ask and permission
// prompts are NOT the same route). A source's "Allow" grants the request; a
// refusal or an unreachable source keeps the safe direction.
func TestCascadeApprovalAllowsFromSourceAnswer(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-write_file", Selected: []string{"Allow"}}}}
	c := cascadeAskFixture(t, stub)

	allow, _, _, err := c.requestApproval(delegatedApprovalContext(context.Background(), c, "src-contact"), "write_file", "/tmp/x", nil)
	if err != nil {
		t.Fatalf("approval: %v", err)
	}
	if !allow {
		t.Fatal("source Allow must grant the request")
	}
	if stub.calls.Load() != 1 {
		t.Fatalf("delegate calls = %d, want 1", stub.calls.Load())
	}
}

// A denying source answer refuses without consulting the local UI, and an
// unreachable source falls back to the bounded local prompt — never a silent
// allow (225: a non-autopilot source shows its user; an offline source keeps
// the pre-225 local wait, which ApprovalTimeout bounds in this fixture).
func TestCascadeApprovalDenyAndFallback(t *testing.T) {
	enableCascadeApproval(t)

	deny := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-push", Selected: []string{"Deny"}}}}
	cDeny := cascadeAskFixture(t, deny)
	allow, _, _, err := cDeny.requestApproval(delegatedApprovalContext(context.Background(), cDeny, "src-contact"), "push", "origin main", nil)
	if err != nil {
		t.Fatalf("denied approval: %v", err)
	}
	if allow {
		t.Fatal("source Deny must refuse")
	}
	if deny.calls.Load() != 1 {
		t.Fatalf("deny delegate calls = %d, want 1", deny.calls.Load())
	}

	dead := &cascadeStubAsker{block: true}
	cDead := cascadeAskFixture(t, dead)
	// A wedged source is bounded by the parent deadline, not by the 10-minute
	// default: the child turn itself carries the deadline here, mirroring a
	// real child run whose ctx is cancelled or times out.
	parentCtx, cancelParent := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancelParent()
	start := time.Now()
	_, _, _, err = cDead.requestApproval(delegatedApprovalContext(parentCtx, cDead, "src-contact"), "write_file", "/tmp/y", nil)
	if err == nil {
		t.Fatal("unreachable source must end bounded with the local-prompt timeout, not silently allow")
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("fallback took %v; combined bounds must keep it short", elapsed)
	}
}

// ── task 732 (fork issue #40): the delegated wait must be visible in the turn
// ledger while it blocks. Before the stamp, a forwarded ask left the open
// turn's ledger silent for the whole bounded wait, and the doctor's
// responsiveness reader classified that silence as a hang.

// cascadeWaitLedgerFixture arms the switch, opens a real ledger, and holds a
// turn open via the gated runner (the shape Ask runs in: an in_progress turn
// with the model blocked). Autopilot is on because after tl2602 only an
// unattended posture cascades — an attended session would never wait here.
func cascadeWaitLedgerFixture(t *testing.T) (*Controller, *turnEventGateRunner, chan event.Event, *turnevent.Ledger) {
	t.Helper()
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
		ApprovalTimeout: 120 * time.Millisecond,
		Autopilot:       true, AutopilotMaxRuntime: time.Minute,
	})
	t.Cleanup(c.Close)
	c.Submit("run")
	waitForSignal(t, "runner did not start", runner.started)
	ledger := c.turnEventLedger()
	if ledger == nil {
		t.Fatal("controller did not open a turn ledger")
	}
	return c, runner, done, ledger
}

func TestCascadeWaitLedgerMarksWaitingUserDuringDelegateWait(t *testing.T) {
	enableCascadeApproval(t)
	c, runner, done, ledger := cascadeWaitLedgerFixture(t)

	stub := &cascadeStubAsker{block: true}
	wireCascadeStub(c, stub)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	askDone := make(chan struct{})
	go func() {
		defer close(askDone)
		_, _ = c.Ask(ctx, highRiskQuestion())
	}()

	// Mid-wait: the delegate is blocked, no local ask exists, and the ledger
	// must say waiting_user — exactly the state the doctor reads.
	deadline := time.Now().Add(controlTestReceiveWindow)
	for ledger.CurrentStatus() != event.TurnWaitingUser {
		if time.Now().After(deadline) {
			t.Fatalf("ledger status during cascade wait = %q, want waiting_user", ledger.CurrentStatus())
		}
		time.Sleep(5 * time.Millisecond)
	}
	records, err := c.TurnEventsAfter(0)
	if err != nil {
		t.Fatalf("TurnEventsAfter: %v", err)
	}
	// The wait stamp (turn_status) and its naming notice both carry
	// waiting_user; whichever landed last, the trail must hold the stamp
	// itself — that record is what the doctor's reader keys on.
	if records[len(records)-1].Status != event.TurnWaitingUser {
		t.Fatalf("last ledger record = %s/%s, want status waiting_user",
			records[len(records)-1].Kind, records[len(records)-1].Status)
	}
	stamped := false
	named := false
	for _, rec := range records {
		if rec.Kind == "turn_status" && rec.Status == event.TurnWaitingUser {
			stamped = true
		}
		if rec.Kind == "notice" && strings.Contains(rec.Event.Text, "cascade") && strings.Contains(rec.Event.Text, "src-contact") {
			named = true
		}
	}
	if !stamped {
		t.Fatal("turn_status(waiting_user) stamp missing — the doctor would have nothing to read")
	}
	if !named {
		t.Fatal("cascade wait notice missing — a waiting_user record without a local ask must stay explainable in the transcript")
	}

	cancel()
	waitForSignal(t, "ask did not return after the delegate wait was cancelled", askDone)
	// The restore stamp lands before Ask returns to its caller.
	deadline = time.Now().Add(controlTestReceiveWindow)
	for ledger.CurrentStatus() != event.TurnInProgress {
		if time.Now().After(deadline) {
			t.Fatalf("ledger status after the delegate wait = %q, want the in_progress restore", ledger.CurrentStatus())
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(runner.release)
	waitForValue(t, "turn did not finish", done)
}

// A delegate answer must hand back a turn whose ledger reads in_progress
// again — the wait window stays in the record trail, the stuck flag does not.
func TestCascadeWaitLedgerRestoresWhenDelegateAnswers(t *testing.T) {
	enableCascadeApproval(t)
	c, runner, done, ledger := cascadeWaitLedgerFixture(t)

	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "q1", Selected: []string{"A"}}}}
	wireCascadeStub(c, stub)

	got, err := c.Ask(context.Background(), highRiskQuestion())
	if err != nil {
		t.Fatalf("delegated ask: %v", err)
	}
	if len(got) != 1 || len(got[0].Selected) != 1 || got[0].Selected[0] != "A" {
		t.Fatalf("answers = %+v, want the delegate's answer", got)
	}
	if ledger.CurrentStatus() != event.TurnInProgress {
		t.Fatalf("ledger status after the delegate answered = %q, want the in_progress restore", ledger.CurrentStatus())
	}
	records, err := c.TurnEventsAfter(0)
	if err != nil {
		t.Fatalf("TurnEventsAfter: %v", err)
	}
	flipped, restored := false, false
	for _, rec := range records {
		if rec.Kind != "turn_status" {
			continue
		}
		if rec.Status == event.TurnWaitingUser {
			flipped = true
		}
		if flipped && rec.Status == event.TurnInProgress {
			restored = true
		}
	}
	if !flipped || !restored {
		t.Fatalf("wait window trail incomplete: flipped=%v restored=%v, want both turn_status stamps", flipped, restored)
	}
	close(runner.release)
	waitForValue(t, "turn did not finish", done)
}
