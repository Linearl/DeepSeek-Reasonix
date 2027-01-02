package control

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
)

func TestTL995DismissalSurvivesTurnCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		rec := &askMailRecorder{}
		c, sink := askMailController(t, rec, nil)
		defer c.Close()
		done := make(chan error, 1)
		c.runGuarded(func(ctx context.Context) error {
			_, err := c.Ask(ctx, askProbeQuestions())
			done <- err
			return err
		})
		synctest.Wait()
		id := pendingIdentityFor(t, c, sink.lastAskID())
		if err := c.ResolvePromptExact(id, PromptAnswer{}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("skip did not stop the turn: %v", err)
		}
		if d, ok := c.FinalPromptDecision(id.PromptID); !ok || d.Outcome != askUnansweredOutcome || len(d.Answers) != 0 {
			t.Errorf("skip must remain answerable as a follow-up: %+v", d)
		}
		notices := 0
		for _, n := range sink.notices() {
			if n.Code == askUnansweredNoticeCode {
				notices++
			}
		}
		if notices != 1 {
			t.Errorf("unanswered notices = %d", notices)
		}
		assertOneInitiatedOneDecided(t, rec, AskDeciderCancelled)
	})
}

func TestTL995QueuedAnswerNeverReopens(t *testing.T) {
	c, sink := askTimeoutController(t, false, time.Second)
	defer c.Close()
	c.approval.promptMu.Lock()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	var got []event.AskAnswer
	go func() {
		var err error
		got, err = c.Ask(ctx, askActivityQuestion())
		done <- err
	}()
	deadline := time.Now().Add(controlTestReceiveWindow)
	for len(c.PendingPromptIdentities()) == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	ids := c.PendingPromptIdentities()
	if len(ids) != 1 {
		c.approval.promptMu.Unlock()
		t.Fatal("missing queued ask")
	}
	id := ids[0].PromptID
	if err := c.AnswerQuestionChecked(id, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"table"}}}); err != nil {
		c.approval.promptMu.Unlock()
		t.Fatal(err)
	}
	c.approval.promptMu.Unlock()
	if err := waitForValue(t, "queued answer lost", done); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || len(got[0].Selected) != 1 || got[0].Selected[0] != "table" || c.PendingPrompt() {
		t.Fatalf("queued answer = %+v", got)
	}
	if sink.lastAskID() != "" {
		t.Fatal("already resolved queued ask was emitted again")
	}
}

func TestTL995ParentDeadlineDuringCascadeLookup(t *testing.T) {
	enableCascadeApproval(t)
	synctest.Test(t, func(t *testing.T) {
		rec := &askMailRecorder{}
		c, sink := askMailController(t, rec, nil)
		defer c.Close()
		ctx, cancel := context.WithTimeout(t.Context(), 60*time.Millisecond)
		defer cancel()
		stub := &cascadeStubAsker{}
		lookups := 0
		c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
			lookups++
			<-ctx.Done()
			return stub, "src-contact", true
		}
		c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
		got, err := c.Ask(withHeartbeatTurn(ctx), highRiskQuestion())
		if !errors.Is(err, context.DeadlineExceeded) || len(got) != 0 || lookups != 1 || stub.calls.Load() != 0 {
			t.Fatalf("expired lookup: err=%v answers=%d lookups=%d calls=%d", err, len(got), lookups, stub.calls.Load())
		}
		if started, decided := rec.snapshot(); len(started)+len(decided) != 0 || sink.lastAskID() != "" || c.PendingPrompt() {
			t.Fatal("expired lookup reached a decision surface")
		}
	})
}

func TestTL995CancelledDelegateCannotAnswer(t *testing.T) {
	enableCascadeApproval(t)
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "error", true: "late answer"}[late], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			rec := &askMailRecorder{}
			c, sink := askMailController(t, rec, nil)
			defer c.Close()
			c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
				return delegateFunc(func(context.Context, []event.AskQuestion) ([]event.AskAnswer, error) {
					cancel()
					if late {
						return []event.AskAnswer{{QuestionID: "q1", Selected: []string{"late"}}}, nil
					}
					return nil, context.Canceled
				}), "src-contact", true
			}
			c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
			got, err := c.Ask(withHeartbeatTurn(ctx), highRiskQuestion())
			if !errors.Is(err, context.Canceled) || len(got) > 0 || sink.lastAskID() != "" || c.PendingPrompt() {
				t.Errorf("cancelled hop: answers=%d err=%v panel=%q", len(got), err, sink.lastAskID())
			}
			assertOneInitiatedOneDecided(t, rec, AskDeciderCancelled)
		})
	}
}

func TestTL995ExpiredHopReroutesOnce(t *testing.T) {
	enableCascadeApproval(t)
	synctest.Test(t, func(t *testing.T) {
		rec := &askMailRecorder{}
		c, sink := askMailController(t, rec, func(o *Options) {
			o.Autopilot = true
			o.AutopilotMaxRuntime = time.Minute
			o.AutopilotAskWait = 10 * time.Second
			o.CascadeAskWait = time.Second
		})
		defer c.Close()
		calls := 0
		releaseLate := make(chan struct{})
		c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
			calls++
			return delegateFunc(func(ctx context.Context, _ []event.AskQuestion) ([]event.AskAnswer, error) {
				<-ctx.Done()
				<-releaseLate
				return []event.AskAnswer{{QuestionID: "q1", Selected: []string{"late"}}}, nil
			}), "src-contact", true
		}
		c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
		var got []event.AskAnswer
		var err error
		go func() { got, err = c.Ask(t.Context(), highRiskQuestion()) }()
		synctest.Wait()
		time.Sleep(time.Second)
		synctest.Wait()
		id := sink.lastAskID()
		if id == "" || calls != 1 {
			t.Errorf("expected one source lookup and a local fallback: lookups=%d id=%q", calls, id)
		}
		if id != "" {
			c.AnswerQuestion(id, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"local"}}})
			c.AnswerQuestion(id, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"duplicate"}}})
		}
		close(releaseLate)
		synctest.Wait()
		if err != nil || len(got) != 1 || len(got[0].Selected) != 1 || got[0].Selected[0] != "local" || c.PendingPrompt() {
			t.Fatalf("reroute: answers=%v err=%v", got, err)
		}
		assertOneInitiatedOneDecided(t, rec, AskDeciderHuman)
	})
}

func TestTL995TimelyReplySurvivesSlowNotice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		delegate := delegateFunc(func(context.Context, []event.AskQuestion) ([]event.AskAnswer, error) {
			return []event.AskAnswer{{QuestionID: "q1", Selected: []string{"A"}}}, nil
		})
		got, err := boundedAsk(t.Context(), delegate, askProbeQuestions(), time.Second, func() {
			time.Sleep(2 * time.Second)
		})
		if err != nil || len(got) != 1 || len(got[0].Selected) != 1 || got[0].Selected[0] != "A" {
			t.Fatalf("timely answer lost while publishing: %v %v", got, err)
		}
	})
}

func TestTL995PanelTerminalDecision(t *testing.T) {
	for _, tc := range []struct {
		mode, outcome string
		wantErr       error
	}{
		{"reversible", "auto_answered", nil},
		{"refuse", "timeout_refused", nil},
		{"stop", "timeout_stopped", ErrAutopilotAskUnanswered},
		{"abandon", askUnansweredOutcome, context.Canceled},
		{"close", askUnansweredOutcome, context.Canceled},
		{"cancel", askUnansweredOutcome, context.Canceled},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, sink := askTimeoutController(t, tc.mode == "refuse", time.Second)
				defer c.Close()
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				qs := highRiskQuestion()
				if tc.mode == "reversible" {
					qs = askActivityQuestion()
				}
				done := make(chan error, 1)
				go func() {
					_, err := c.Ask(ctx, qs)
					done <- err
				}()
				synctest.Wait()
				id := sink.lastAskID()
				if id == "" {
					t.Fatal("panel did not open")
				}
				switch tc.mode {
				case "abandon":
					if c.AbandonPendingPrompts("fixture") != 1 {
						t.Fatal("ask not withdrawn")
					}
				case "close":
					c.Close()
				case "cancel":
					cancel()
				default:
					time.Sleep(time.Second)
				}
				synctest.Wait()
				select {
				case err := <-done:
					if !errors.Is(err, tc.wantErr) {
						t.Fatalf("ask error = %v, want %v", err, tc.wantErr)
					}
				default:
					t.Fatal("panel exited without waking waiter")
				}
				if err := c.AnswerQuestionChecked(id, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"late"}}}); err == nil {
					t.Error("late desktop reply reported as accepted")
				}
				c.ReplayPendingPrompts()
				opens, closes := 0, 0
				for _, e := range sink.all() {
					switch e.Kind {
					case event.AskRequest:
						opens++
					case event.PromptClosed:
						closes++
					case event.PromptAnswered:
						t.Error("policy or cancellation recorded as human answer")
					}
				}
				if opens != 1 || closes != 1 || c.PendingPrompt() || len(c.PendingPromptIdentities()) != 0 {
					t.Fatalf("opens=%d closes=%d pending=%v", opens, closes, c.PendingPromptIdentities())
				}
				d, ok := c.FinalPromptDecision(id)
				if !ok || d.Outcome != tc.outcome || len(d.Answers) != 0 || d.Allow {
					t.Fatalf("reconciled decision = %+v, want %s without a human selection", d, tc.outcome)
				}
			})
		})
	}
}

func TestTL995ProbeAndCancelledEntryHaveNoSurface(t *testing.T) {
	rec := &askMailRecorder{}
	c, sink := askMailController(t, rec, func(o *Options) { o.ApprovalTimeout = 50 * time.Millisecond })
	defer c.Close()
	for _, qs := range [][]event.AskQuestion{nil, {}} {
		if got, err := c.Ask(t.Context(), qs); err != nil || len(got) != 0 {
			t.Fatalf("probe: %v %v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Ask(withHeartbeatTurn(ctx), highRiskQuestion()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled ask = %v", err)
	}
	if started, decided := rec.snapshot(); len(started)+len(decided) != 0 || sink.lastAskID() != "" || c.PendingPrompt() {
		t.Fatal("empty or cancelled ask reached a decision surface")
	}
	c.Close()
	for _, batch := range [][]event.AskQuestion{nil, highRiskQuestion()} {
		if _, err := c.Ask(t.Context(), batch); !errors.Is(err, ErrPromptNotPending) {
			t.Fatalf("closed responder accepted ask: %v", err)
		}
	}
}

func TestTL995AnswerCommitWinsConcurrentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	panel := make(chan string, 1)
	rec := &askMailRecorder{}
	c, _ := askMailController(t, rec, func(o *Options) {
		o.Sink = event.FuncSink(func(e event.Event) {
			switch e.Kind {
			case event.AskRequest:
				panel <- e.Ask.ID
			case event.PromptAnswered:
				// The resolver owns the commit, but the reply is not buffered yet.
				cancel()
			}
		})
	})
	defer c.Close()
	done := make(chan error, 1)
	var got []event.AskAnswer
	go func() {
		var err error
		got, err = c.Ask(ctx, askProbeQuestions())
		done <- err
	}()
	id := waitForValue(t, "missing ask", panel)
	if err := c.AnswerQuestionChecked(id, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"A"}}}); err != nil {
		t.Fatal(err)
	}
	if err := waitForValue(t, "missing decision", done); err != nil || ctx.Err() == nil || len(got) != 1 || len(got[0].Selected) != 1 || got[0].Selected[0] != "A" {
		t.Fatalf("commit lost: %v %v", got, err)
	}
	if d, ok := c.FinalPromptDecision(id); !ok || d.Outcome != "answered" {
		t.Fatalf("cancel overwrote persisted answer: %+v", d)
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderHuman)
}

// assertCancelTriple pins the unified cancel observability (issue #150 要点2):
// GC face (decision ledger row), RX face (PromptClosed + pending set empty)
// and transcript face (decision receipt + answerable notice) agree.
func assertCancelTriple(t *testing.T, c *Controller, sink *askTimeoutSink, id string) {
	t.Helper()
	d, ok := c.FinalPromptDecision(id)
	if !ok || d.Outcome != askUnansweredOutcome {
		t.Fatalf("GC ledger face = %+v ok=%v, want an unanswered row", d, ok)
	}
	notices := 0
	for _, n := range sink.notices() {
		if n.Code == askUnansweredNoticeCode {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("transcript notice face = %d unanswered notices, want 1", notices)
	}
	receipt := false
	for _, r := range sessionAskReceipts(t, c) {
		if r.Kind == "ask" && r.Outcome == askUnansweredOutcome && r.ID == id {
			receipt = true
		}
	}
	if !receipt {
		t.Fatalf("transcript receipt face: no unanswered receipt for %s", id)
	}
	closed := 0
	for _, e := range sink.all() {
		if e.Kind == event.PromptClosed {
			closed++
		}
	}
	if closed != 1 {
		t.Fatalf("RX close face = %d PromptClosed events, want 1", closed)
	}
	if c.PendingPrompt() || len(c.PendingPromptIdentities()) != 0 {
		t.Fatalf("RX pending face: still pending %v", c.PendingPromptIdentities())
	}
}

// 任何态可取消且取消可观测（issue #150 要点2）：waiting 与 proposed（排队中）
// 两态的取消落同一三面体；forwarded（级联在途、无面板身份）以审批信为可观测
// 面，三面体自然为空。
func TestTL995CancelObservableFromEveryLiveState(t *testing.T) {
	t.Run("waiting", func(t *testing.T) {
		rec := &askMailRecorder{}
		c, sink := askMailController(t, rec, nil)
		defer c.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := c.Ask(ctx, askProbeQuestions())
			done <- err
		}()
		id := waitPanel(t, sink)
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("ask err = %v", err)
		}
		assertCancelTriple(t, c, sink, id)
		assertOneInitiatedOneDecided(t, rec, AskDeciderCancelled)
	})
	t.Run("proposed", func(t *testing.T) {
		rec := &askMailRecorder{}
		c, sink := askMailController(t, rec, nil)
		defer c.Close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		c.approval.promptMu.Lock()
		done := make(chan error, 1)
		go func() {
			_, err := c.Ask(ctx, askProbeQuestions())
			done <- err
		}()
		deadline := time.Now().Add(controlTestReceiveWindow)
		for len(c.PendingPromptIdentities()) == 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		ids := c.PendingPromptIdentities()
		if len(ids) != 1 {
			c.approval.promptMu.Unlock()
			t.Fatal("missing queued ask")
		}
		id := ids[0].PromptID
		cancel()
		err := <-done
		c.approval.promptMu.Unlock()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("queued ask err = %v", err)
		}
		if sink.lastAskID() != "" {
			t.Fatal("cancelled queued ask emitted a panel")
		}
		assertCancelTriple(t, c, sink, id)
	})
	t.Run("forwarded", func(t *testing.T) {
		enableCascadeApproval(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		rec := &askMailRecorder{}
		c, sink := askMailController(t, rec, nil)
		defer c.Close()
		c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
			return delegateFunc(func(context.Context, []event.AskQuestion) ([]event.AskAnswer, error) {
				cancel()
				return nil, context.Canceled
			}), "src-contact", true
		}
		c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
		if _, err := c.Ask(withHeartbeatTurn(ctx), highRiskQuestion()); !errors.Is(err, context.Canceled) {
			t.Fatalf("forwarded cancel err = %v", err)
		}
		if sink.lastAskID() != "" || c.PendingPrompt() {
			t.Fatal("forwarded cancel opened a panel")
		}
		assertOneInitiatedOneDecided(t, rec, AskDeciderCancelled)
	})
}

// 重路由·跟随（issue #150 要点3）：surface 迁移（会话重开/标签切换的
// reattach 信号）后 ask 跟随存活，后续作答照常采纳——跟随不失效。
func TestTL995RerouteFollowKeepsAskAnswerable(t *testing.T) {
	rec := &askMailRecorder{}
	c, sink := askMailController(t, rec, nil)
	defer c.Close()
	done := make(chan error, 1)
	go func() {
		_, err := c.Ask(t.Context(), askProbeQuestions())
		done <- err
	}()
	id := waitPanel(t, sink)
	c.NotifyAskReattached(id)
	if err := c.AnswerQuestionChecked(id, []event.AskAnswer{{QuestionID: "q1", Selected: []string{"A"}}}); err != nil {
		t.Fatalf("answer after follow: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatalf("ask err = %v", err)
	}
	if d, ok := c.FinalPromptDecision(id); !ok || d.Outcome != "answered" {
		t.Fatalf("decision after follow = %+v", d)
	}
	assertOneInitiatedOneDecided(t, rec, AskDeciderHuman)
}

// 重路由·失效（issue #150 要点3）：绑定失效的拆面路径（AbandonPendingPrompts
// 等）与普通取消落同一三面体——统一取消语义，死因可区分于状态机事件层。
func TestTL995InvalidateLeavesCancelTriple(t *testing.T) {
	rec := &askMailRecorder{}
	c, sink := askMailController(t, rec, nil)
	defer c.Close()
	done := make(chan error, 1)
	go func() {
		_, err := c.Ask(t.Context(), askProbeQuestions())
		done <- err
	}()
	id := waitPanel(t, sink)
	if n := c.AbandonPendingPrompts("tl995-invalidate"); n != 1 {
		t.Fatalf("abandoned = %d, want 1", n)
	}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("ask err = %v", err)
	}
	assertCancelTriple(t, c, sink, id)
	assertOneInitiatedOneDecided(t, rec, AskDeciderCancelled)
}
