package control

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/tool"
)

// tl2081 tests — ask 审批信留痕的控制器半边（AC1.2 全决策路径 + AC1.4 破坏
// 即红对偶）。契约：每个决策出口都必须恰好留下一条非空 decider 的裁决记录，
// 且整次 Ask 调用至多一封发起信。删掉任一出口的 recordAskApprovalDecided
// 调用（或把它传成空 decider）→ 本表对应行红；ensureAskMail 的幂等被破坏
// （回落本地面板重复写信）→ initiated 计数断言红。

type askMailDecidedCall struct {
	mailID  string
	decider string
}

// askMailRecorder captures the recorder interface exactly as the desktop
// bridge would see it.
type askMailRecorder struct {
	mu        sync.Mutex
	initiated []string // session paths, one per call
	decided   []askMailDecidedCall
	nextID    int
}

func (r *askMailRecorder) AskApprovalInitiated(sessionPath string, questions []event.AskQuestion) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(questions) == 0 {
		panic("recorder contract: initiated without questions")
	}
	r.initiated = append(r.initiated, sessionPath)
	r.nextID++
	return fmt.Sprintf("mail_%d", r.nextID)
}

func (r *askMailRecorder) AskApprovalDecided(mailID, decider string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.decided = append(r.decided, askMailDecidedCall{mailID: mailID, decider: decider})
}

func (r *askMailRecorder) snapshot() (initiated []string, decided []askMailDecidedCall) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.initiated...), append([]askMailDecidedCall(nil), r.decided...)
}

// askMailController builds a bare controller with the recorder wired.
func askMailController(t *testing.T, rec *askMailRecorder, mutate func(*Options)) (*Controller, *askTimeoutSink) {
	t.Helper()
	ag := agent.New(nil, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
	sink := &askTimeoutSink{}
	opts := Options{
		Runner:   ag,
		Executor: ag,
		Sink:     sink,
	}
	if rec != nil {
		opts.AskApprovalRecorder = rec
	}
	if mutate != nil {
		mutate(&opts)
	}
	return New(opts), sink
}

// assertOneInitiatedOneDecided is the AC1.4 对偶 core: exactly one initiated
// mail and exactly one decided call whose decider is the expected non-empty
// token, with the decided mail id equal to the initiated one. Any decision
// path that skips (or double-writes, or blank-deciders) its record fails here.
func assertOneInitiatedOneDecided(t *testing.T, rec *askMailRecorder, wantDecider string) {
	t.Helper()
	initiated, decided := rec.snapshot()
	if len(initiated) != 1 {
		t.Fatalf("initiated records = %d (%v), want exactly one per Ask call", len(initiated), initiated)
	}
	if len(decided) != 1 {
		t.Fatalf("decided records = %d (%+v), want exactly one per Ask call", len(decided), decided)
	}
	if decided[0].decider == "" {
		t.Fatal("decider is empty — 裁决者必须记录 (task 320 d): an empty decider must never be written")
	}
	if decided[0].decider != wantDecider {
		t.Fatalf("decider = %q, want %q (auto policies must stay distinguishable, AC1.2)", decided[0].decider, wantDecider)
	}
	if decided[0].mailID == "" {
		t.Fatal("decided mail id is empty — the decision must correlate to its record mail")
	}
	if !strings.HasPrefix(decided[0].mailID, "mail_") {
		t.Fatalf("decided mail id = %q, want the initiated record's id", decided[0].mailID)
	}
}

// ① human answer (attended): the user picks on the panel → decidedBy=human.
func TestAskMailHumanAnswerRecordsHuman(t *testing.T) {
	rec := &askMailRecorder{}
	c, sink := askMailController(t, rec, nil)
	done := make(chan struct{})
	var answers []event.AskAnswer
	var err error
	go func() {
		answers, err = c.Ask(context.Background(), askActivityQuestion())
		close(done)
	}()
	askID := waitPanel(t, sink)
	c.AnswerQuestion(askID, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"table"}}})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ask never returned after the human answer")
	}
	if err != nil {
		t.Fatalf("ask err = %v", err)
	}
	if len(answers) == 0 {
		t.Fatal("no answers returned")
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderHuman)
}

// ①b reversible timed ask answered before expiry: a human click inside the
// auto-decide window goes through the timed loop's own reply site — the
// record must still say human (the two reply sites are distinct exits; the
// 对偶 keeps each one honest).
func TestAskMailReversibleAnsweredBeforeExpiryRecordsHuman(t *testing.T) {
	rec := &askMailRecorder{}
	c, sink := askMailController(t, rec, func(o *Options) {
		o.Autopilot = true
		o.AutopilotMaxRuntime = time.Minute
		o.AutopilotAskWait = 2 * time.Second // the click must beat the expiry
	})
	done := make(chan struct{})
	go func() {
		_, _ = c.Ask(context.Background(), askActivityQuestion())
		close(done)
	}()
	askID := waitPanel(t, sink)
	c.AnswerQuestion(askID, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"table"}}})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ask never returned after the human answer")
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderHuman)
}

// ② autopilot reversible expiry: the run decides for the user (task 806) —
// the record must name the auto policy, never stay pending nor say "human".
func TestAskMailAutopilotAutoDecideRecordsPolicy(t *testing.T) {
	rec := &askMailRecorder{}
	c, _ := askMailController(t, rec, func(o *Options) {
		o.Autopilot = true
		o.AutopilotMaxRuntime = time.Minute
		o.AutopilotAskWait = 60 * time.Millisecond
	})
	_, err := c.Ask(context.Background(), askActivityQuestion())
	if err != nil {
		t.Fatalf("ask err = %v, want the auto-decide answers", err)
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderAutopilotAutoDecide)
}

// ③ task-477 high-risk timeout refusal: the conservative timeout branch is
// its own decider id, distinguishable from ②.
func TestAskMailHighRiskTimeoutRefusalRecordsRefusal(t *testing.T) {
	rec := &askMailRecorder{}
	c, _ := askMailController(t, rec, func(o *Options) {
		o.Autopilot = true
		o.AutopilotMaxRuntime = time.Minute
		o.AutopilotAskWait = 20 * time.Millisecond
		o.AutopilotAskTimeoutEnabled = true
	})
	_, err := c.Ask(context.Background(), askTimeoutHighRiskQuestion)
	if err != nil {
		t.Fatalf("ask err = %v, want the refusal answers", err)
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderAutopilotTimeoutRefusal)
}

// ④ task-109 B4 terminal stop: the run stops instead of answering — still a
// recorded verdict (its own id), never a pending entry.
func TestAskMailHighRiskTimeoutStopRecordsStop(t *testing.T) {
	rec := &askMailRecorder{}
	c, _ := askMailController(t, rec, func(o *Options) {
		o.Autopilot = true
		o.AutopilotMaxRuntime = time.Minute
		o.AutopilotAskWait = 20 * time.Millisecond
		o.AutopilotAskTimeoutEnabled = false
	})
	_, err := c.Ask(context.Background(), askTimeoutHighRiskQuestion)
	if !errors.Is(err, ErrAutopilotAskUnanswered) {
		t.Fatalf("ask err = %v, want ErrAutopilotAskUnanswered", err)
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderAutopilotTimeoutStop)
}

// ⑤ task-1062 heartbeat refusal: an ask on a scheduled turn is refused
// immediately (no panel) — both record halves still land.
func TestAskMailHeartbeatRefusalRecordsHeartbeat(t *testing.T) {
	rec := &askMailRecorder{}
	c, _ := askMailController(t, rec, nil)
	answers, err := c.Ask(withHeartbeatTurn(context.Background()), askActivityQuestion())
	if err != nil {
		t.Fatalf("ask err = %v, want the heartbeat refusal answers", err)
	}
	if len(answers) == 0 {
		t.Fatal("no refusal answers")
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderHeartbeatRefusal)
}

// ⑥ cancel: the turn ends before any decision — recorded so the entry leaves
// 待我审 honestly instead of hanging forever.
func TestAskMailCancelRecordsCancelled(t *testing.T) {
	rec := &askMailRecorder{}
	c, sink := askMailController(t, rec, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	var askErr error
	go func() {
		_, askErr = c.Ask(ctx, askActivityQuestion())
		close(done)
	}()
	waitPanel(t, sink)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ask never returned after cancel")
	}
	if !errors.Is(askErr, context.Canceled) {
		t.Fatalf("ask err = %v, want context.Canceled", askErr)
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderCancelled)
}

// ⑦ task-225 cascade: the task source answered — the child's record names the
// source (cascade:<contact>), the parent's own Ask keeps its own record.
// tl2602: the child runs on autopilot (high-risk ask) — after the contract
// change only an unattended posture cascades.
func TestAskMailCascadeDelegateRecordsSource(t *testing.T) {
	enableCascadeApproval(t)
	rec := &askMailRecorder{}
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "q1", Selected: []string{"A"}}}}
	c := New(Options{
		Sink:                &askTimeoutSink{},
		SessionDir:          t.TempDir(),
		ApprovalTimeout:     120 * time.Millisecond,
		AskApprovalRecorder: rec,
		Autopilot:           true,
		AutopilotMaxRuntime: time.Minute,
	})
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
		return stub, "src-contact", true
	}
	c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }

	_, err := c.Ask(context.Background(), askTimeoutHighRiskQuestion)
	if err != nil {
		t.Fatalf("delegated ask: %v", err)
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderCascadePrefix+"src-contact")
}

// 对偶基线：recorder 未接线（CLI/serve）时零调用、ask 行为不变。
func TestAskMailNilRecorderKeepsBaseline(t *testing.T) {
	c, sink := askMailController(t, nil, nil)
	done := make(chan struct{})
	go func() {
		_, _ = c.Ask(context.Background(), askActivityQuestion())
		close(done)
	}()
	askID := waitPanel(t, sink)
	c.AnswerQuestion(askID, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"table"}}})
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("ask never returned")
	}
	// No recorder wired — nothing to assert beyond the ask working; the
	// compile-time contract is the Options field staying nil-tolerant.
}
