package control

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"reasonix/internal/event"
)

// tl2222p3 control-side integration: the gateway pass-through actions ride
// ResolvePromptExact — the single controller decision boundary. These tests
// pin the REAL controller chain (requestApproval / Ask as the agent-facing
// producers, the bridge-shaped identity lookup + exact resolve as the
// consumer) so the "remote decision == desktop decision" claim holds at the
// source, not just through desktop stubs.

type passthroughApprovalResult struct {
	allow    bool
	feedback string
	err      error
}

// startApprovalTurn runs one turn whose body parks behind a pending tool
// approval, publishing the ApprovalRequest event the gateway would read and
// the eventual decision outcome. A non-nil hold gates the turn body AFTER the
// outcome is published: the turn stays alive (same active turnID, not yet
// terminal) until the gate closes, letting tests probe the resolved-but-live
// window deterministically (tl2402) instead of racing the turn teardown.
func startApprovalTurn(t *testing.T, subject string, result chan<- passthroughApprovalResult, hold <-chan struct{}) (*Controller, <-chan event.Event) {
	t.Helper()
	requests := make(chan event.Event, 1)
	root := t.TempDir()
	c := New(Options{
		SessionDir: root, SessionPath: filepath.Join(root, "session.jsonl"),
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.ApprovalRequest {
				select {
				case requests <- e:
				default:
				}
			}
		}),
	})
	t.Cleanup(func() { c.Cancel(); waitIdle(t, c); c.Close() })
	c.SetTurnEventRoutingMetadata("tl2222p3", "")
	c.runGuarded(func(ctx context.Context) error {
		allow, _, feedback, err := c.requestApprovalWithReason(ctx, "bash", subject, nil, "tl2222p3")
		if result != nil {
			result <- passthroughApprovalResult{allow: allow, feedback: feedback, err: err}
		}
		if err == nil && hold != nil {
			select {
			case <-hold:
			case <-ctx.Done():
			}
		}
		return err
	})
	return c, requests
}

// pendingIdentityFor is the bridge-shaped lookup stage: find the pending
// prompt identity by the request id the gateway client passed.
func pendingIdentityFor(t *testing.T, c *Controller, requestID string) PromptIdentity {
	t.Helper()
	for _, id := range c.PendingPromptIdentities() {
		if id.PromptID == requestID {
			return id
		}
	}
	t.Fatalf("pending prompt %q not registered (identities=%+v)", requestID, c.PendingPromptIdentities())
	return PromptIdentity{}
}

// TestPassthroughApprovalApproveTL2222p3 (验收: GC approve 等效桌面批准): the
// exact resolve's approve arm lets the parked approval through with
// allow-once semantics — the reply path is the desktop card's own.
func TestPassthroughApprovalApproveTL2222p3(t *testing.T) {
	result := make(chan passthroughApprovalResult, 1)
	c, requests := startApprovalTurn(t, "echo hello", result, nil)
	request := waitForValue(t, "approval request", requests)

	identity := pendingIdentityFor(t, c, request.ItemID)
	if identity.Kind != PromptApproval {
		t.Fatalf("pending kind = %q, want approval", identity.Kind)
	}
	if err := c.ResolvePromptExact(identity, PromptAnswer{Allow: true}); err != nil {
		t.Fatalf("gateway-equivalent approve: %v", err)
	}
	got := waitForValue(t, "approval outcome", result)
	if got.err != nil {
		t.Fatalf("requestApprovalWithReason: %v", got.err)
	}
	if !got.allow {
		t.Fatalf("approve arm: allow = false, want true")
	}
}

// TestPassthroughApprovalDenyCarriesFeedbackTL2222p3 (验收: GC deny 等效桌面
// 拒绝): the deny arm refuses the approval and carries the typed reason as
// the reply feedback — the tl1480 deny arm the desktop card uses.
func TestPassthroughApprovalDenyCarriesFeedbackTL2222p3(t *testing.T) {
	result := make(chan passthroughApprovalResult, 1)
	c, requests := startApprovalTurn(t, "rm -rf draft", result, nil)
	request := waitForValue(t, "approval request", requests)

	identity := pendingIdentityFor(t, c, request.ItemID)
	if err := c.ResolvePromptExact(identity, PromptAnswer{Allow: false, Feedback: "不要动那个目录"}); err != nil {
		t.Fatalf("gateway-equivalent deny: %v", err)
	}
	got := waitForValue(t, "approval outcome", result)
	if got.err != nil {
		t.Fatalf("requestApprovalWithReason: %v", got.err)
	}
	if got.allow {
		t.Fatalf("deny arm: allow = true, want false")
	}
	if got.feedback != "不要动那个目录" {
		t.Fatalf("deny feedback = %q, want the gateway-typed reason", got.feedback)
	}
}

// TestPassthroughAnswerUsesRealQuestionIDsTL2222p3 (验收: GC answer 等效桌面
// 作答): the exported PendingAskQuestions snapshot lets the gateway key the
// free text to the REAL question ids — formatAnswers keys by QuestionID, so
// a fabricated id would render "(left unanswered)". The ask resolves with
// the text selected on every question.
func TestPassthroughAnswerUsesRealQuestionIDsTL2222p3(t *testing.T) {
	asks := make(chan event.Event, 1)
	answers := make(chan []event.AskAnswer, 1)
	release := make(chan struct{})
	root := t.TempDir()
	c := New(Options{
		SessionDir: root, SessionPath: filepath.Join(root, "session.jsonl"),
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.AskRequest {
				select {
				case asks <- e:
				default:
				}
			}
		}),
	})
	t.Cleanup(func() {
		close(release)
		c.Cancel()
		waitIdle(t, c)
		c.Close()
	})
	c.SetTurnEventRoutingMetadata("tl2222p3-ask", "")
	c.runGuarded(func(ctx context.Context) error {
		got, err := c.Ask(ctx, askProbeQuestions())
		if err == nil {
			answers <- got
		}
		select {
		case <-release:
		case <-ctx.Done():
		}
		return err
	})
	request := waitForValue(t, "ask request", asks)

	questions := c.PendingAskQuestions(request.Ask.ID)
	if len(questions) != 1 || questions[0].ID != request.Ask.Questions[0].ID {
		t.Fatalf("PendingAskQuestions = %+v, want the live ask's real questions", questions)
	}
	if c.PendingAskQuestions("no-such-id") != nil {
		t.Fatal("PendingAskQuestions answered for a non-ask id (honest nil required)")
	}

	answersWant := make([]event.AskAnswer, 0, len(questions))
	for _, q := range questions {
		answersWant = append(answersWant, event.AskAnswer{QuestionID: q.ID, Selected: []string{"走影子表双写"}})
	}
	identity := PromptIdentity{PromptID: request.Ask.ID, TurnID: request.TurnID, RuntimeEpoch: "tl2222p3-ask", Kind: PromptAsk}
	if err := c.ResolvePromptExact(identity, PromptAnswer{Questions: answersWant}); err != nil {
		t.Fatalf("gateway-equivalent answer: %v", err)
	}
	got := waitForValue(t, "ask reply", answers)
	if len(got) != 1 || got[0].QuestionID != questions[0].ID || len(got[0].Selected) != 1 || got[0].Selected[0] != "走影子表双写" {
		t.Fatalf("ask reply = %+v, want the gateway text selected on the real question id", got)
	}
}

// TestPassthroughTurnEndedRejectionTL2222p3 (破坏即红·回合已结束拒绝透传):
// a pass-through retry that missed the idempotency window still gets an
// honest coded rejection, never a silent re-execution. Both honest-rejection
// arms are pinned under deterministic conditions (tl2402; the original single
// arm raced the turn teardown — replay before teardown read
// already_resolved, after it read stale_turn, and only the former passed):
//   - turn still alive behind the hold gate + prompt already resolved →
//     ErrPromptAlreadyResolved (turnID still matches, WasResolved set);
//   - gate closed and the turn fully torn down (ActiveTurnID empty) →
//     ErrPromptStaleTurn.
func TestPassthroughTurnEndedRejectionTL2222p3(t *testing.T) {
	result := make(chan passthroughApprovalResult, 1)
	hold := make(chan struct{})
	c, requests := startApprovalTurn(t, "echo again", result, hold)
	request := waitForValue(t, "approval request", requests)
	identity := pendingIdentityFor(t, c, request.ItemID)

	if err := c.ResolvePromptExact(identity, PromptAnswer{Allow: true}); err != nil {
		t.Fatalf("first resolve: %v", err)
	}
	got := waitForValue(t, "approval outcome", result)
	if got.err != nil {
		t.Fatalf("requestApprovalWithReason: %v", got.err)
	}

	// Arm 1 — resolved-but-live window, held open by the gate: the turnID
	// still matches, so the retry must hit the resolved-set rejection, not a
	// teardown-dependent verdict.
	err := c.ResolvePromptExact(identity, PromptAnswer{Allow: true})
	if !errors.Is(err, ErrPromptAlreadyResolved) {
		t.Fatalf("retry while turn alive = %v, want ErrPromptAlreadyResolved", err)
	}
	// And the pending set is empty: the identity-lookup stage of the gateway
	// answers no_pending_request for any NEW pass-through.
	if left := c.PendingPromptIdentities(); len(left) != 0 {
		t.Fatalf("pending identities after resolution = %+v, want empty", left)
	}

	// Arm 2 — let the turn finish for real, then replay: the identity now
	// belongs to a terminal turn, so the rejection is the stale-turn code.
	close(hold)
	waitIdle(t, c)
	err = c.ResolvePromptExact(identity, PromptAnswer{Allow: true})
	if !errors.Is(err, ErrPromptStaleTurn) {
		t.Fatalf("retry after turn ended = %v, want ErrPromptStaleTurn", err)
	}
}
