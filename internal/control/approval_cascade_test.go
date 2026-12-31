package control

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/permission"
	"reasonix/internal/sessioninbox"
)

func TestApprovalDispatchCurrentTurn(t *testing.T) {
	enableCascadeApproval(t)
	dir := t.TempDir()
	local := make(chan event.Approval, 4)
	result := make(chan error, 1)
	runner := &perRunCtxRunner{}
	c := New(Options{
		Runner: runner, SessionDir: dir, SessionPath: filepath.Join(dir, "child.jsonl"),
		ApprovalTimeout: 3 * time.Second,
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.ApprovalRequest {
				local <- e.Approval
			}
		}),
	})
	t.Cleanup(c.Close)
	target, err := agent.EnsureContactID(c.SessionPath())
	if err != nil {
		t.Fatal(err)
	}
	var executed atomic.Int32
	runner.onRun = func(ctx context.Context, _ string) {
		allow, _, err := c.newInteractiveGate().Check(ctx, "write_file", []byte(`{"path":"sample.txt"}`), false)
		if allow {
			executed.Add(1)
		}
		result <- err
	}
	panel := &askProbeSink{autoAnswers: []event.AskAnswer{{Selected: []string{"Allow"}}}}
	parent := New(Options{Sink: panel, SessionDir: t.TempDir(), ApprovalTimeout: 2 * time.Second})
	t.Cleanup(parent.Close)
	panel.ctrl = parent
	hops := func() int { n, _ := panel.counts(); return n }
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) { return parent, "src-contact", true }
	c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
	start := func(req InboxRequest) {
		t.Helper()
		req.Submit = "synthetic " + req.Source + " " + req.CollabMsgID
		if req.CollabMsgID != "" {
			req.Idempotency = "collab:" + req.CollabMsgID
		}
		r, err := c.TryEnqueueFollowup(req)
		if err != nil || r.Idempotent || r.Paused {
			t.Fatalf("admission = %+v, err = %v", r, err)
		}
	}
	delegated := InboxRequest{Submit: "first", Source: "collab:src-contact", CollabMailTo: target, CollabMsgID: "m1"}
	first, err := c.EnqueueInbox(delegated)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RunInboxTurn(context.Background(), first.ItemID); err != nil {
		t.Fatal(err)
	}
	if err := waitForValue(t, "delegated decision", result); err != nil || executed.Load() != 1 || hops() != 1 {
		t.Fatalf("initial dispatch: err=%v executions=%d hops=%d", err, executed.Load(), hops())
	}
	// The source is still live, and its grant still resolves throughout the following turns.
	for _, tc := range []struct {
		name string
		req  InboxRequest
	}{
		{"manual", InboxRequest{}},
		{"queued", InboxRequest{Source: "desktop"}},
		{"unproven", InboxRequest{Source: delegated.Source}},
		{"other sender", InboxRequest{Source: "collab:another", CollabMailTo: target, CollabMsgID: "m2"}},
		{"other recipient", InboxRequest{Source: delegated.Source, CollabMailTo: "other", CollabMsgID: "m3"}},
	} {
		if tc.name == "manual" {
			c.SubmitUserTurn("collab:src-contact", "manual")
		} else {
			start(tc.req)
		}
		select {
		case prompt := <-local:
			if executed.Load() != 1 || hops() != 1 {
				t.Fatalf("%s: action or hop before local decision", tc.name)
			}
			c.Approve(prompt.ID, false, false, false)
			c.Approve(prompt.ID, true, true, false)
		case err := <-result:
			t.Fatalf("%s bypassed local approval: err=%v executions=%d hops=%d", tc.name, err, executed.Load(), hops())
		case <-time.After(controlTestReceiveWindow):
			t.Fatalf("%s: missing approval", tc.name)
		}
		if err := waitForValue(t, "local decision", result); err != nil || executed.Load() != 1 || hops() != 1 {
			t.Fatalf("%s: err=%v executions=%d hops=%d", tc.name, err, executed.Load(), hops())
		}
		waitIdle(t, c)
	}
	delegated.CollabMsgID = "m4"
	start(delegated)
	if err := waitForValue(t, "async dispatch", result); err != nil || executed.Load() != 2 || hops() != 2 {
		t.Fatalf("async dispatch: err=%v executions=%d hops=%d", err, executed.Load(), hops())
	}
	waitIdle(t, c)

	waiting := make(chan struct{})
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
		return delegateFunc(func(ctx context.Context, q []event.AskQuestion) ([]event.AskAnswer, error) {
			close(waiting)
			<-ctx.Done()
			return []event.AskAnswer{{QuestionID: q[0].ID, Selected: []string{"Allow"}}}, nil
		}), "src-contact", true
	}
	delegated.CollabMsgID = "m5"
	start(delegated)
	waitForSignal(t, "waiting for source", waiting)
	c.Cancel()
	if err := waitForValue(t, "stopped decision", result); !errors.Is(err, context.Canceled) || executed.Load() != 2 {
		t.Fatalf("late approval after stop: err=%v executions=%d", err, executed.Load())
	}
	waitIdle(t, c)
	if len(local) != 0 || len(c.PendingPromptIdentities()) != 0 {
		t.Fatal("stop must not re-open a local approval")
	}
}

func TestApprovalDispatchSourceScreen(t *testing.T) {
	enableCascadeApproval(t)
	for _, tc := range []struct {
		name string
		src  *CascadeSource
	}{
		{"unknown", nil},
		{"heartbeat", &CascadeSource{Contact: "src-contact", Heartbeat: true, AskResponder: true, Liveness: true}},
		{"inactive", &CascadeSource{Contact: "src-contact", AskResponder: true}},
		{"no responder", &CascadeSource{Contact: "src-contact", Liveness: true}},
		{"mismatch", &CascadeSource{Contact: "another", AskResponder: true, Liveness: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-write_file", Selected: []string{"Allow"}}}}
			var locals atomic.Int32
			var c *Controller
			c = New(Options{ApprovalTier: ApprovalTierHuman, ApprovalTimeout: 2 * time.Second, Sink: event.FuncSink(func(e event.Event) {
				if e.Kind == event.ApprovalRequest {
					locals.Add(1)
					go c.Approve(e.Approval.ID, false, false, false)
				}
			})})
			t.Cleanup(c.Close)
			wireCascadeStub(c, stub)
			ctx := delegatedApprovalContext(context.Background(), c, "src-contact")
			c.onCascadeSourceCapability = func(string) *CascadeSource { return tc.src }
			allow, _, _, err := c.requestApproval(ctx, "write_file", "sample", nil)
			retry, decided := c.reviewUnattendedApproval(ctx, "write_file", "sample", "", nil)
			if err != nil || allow || !decided || retry.allow || locals.Load() != 1 || stub.calls.Load() != 0 {
				t.Fatalf("allow=%v err=%v retry=%+v locals=%d hops=%d", allow, err, retry, locals.Load(), stub.calls.Load())
			}
		})
	}
}

func TestApprovalDispatchMerged(t *testing.T) {
	dir := t.TempDir()
	c := New(Options{SessionDir: dir, SessionPath: filepath.Join(dir, "child.jsonl"), Sink: event.Discard})
	t.Cleanup(c.Close)
	target, err := agent.EnsureContactID(c.SessionPath())
	if err != nil {
		t.Fatal(err)
	}
	first := sessioninbox.PromptEnvelope{Source: "collab:src-contact", CollabMailTo: target, CollabMsgID: "m1", SubmitText: "first"}
	for _, tc := range []struct {
		source string
		want   string
	}{
		{first.Source, "src-contact"},
		{"collab:other", ""},
		{"desktop", ""},
	} {
		second := sessioninbox.PromptEnvelope{Source: tc.source, CollabMailTo: target, CollabMsgID: "m2", SubmitText: "second"}
		merged := mergeInboxEnvelope([]sessioninbox.InboxItemMeta{{ID: "a", Source: first.Source}, {ID: "b", Source: second.Source}},
			[]sessioninbox.PromptEnvelope{first, second}, CollabInboxMergeAll)
		ctx := c.inboxTurnContext(context.Background(), merged)
		if got, _ := ctx.Value(approvalSourceKey{c, c.SessionPath()}).(string); got != tc.want {
			t.Fatalf("merged with %q: approval source = %q, want %q", tc.source, got, tc.want)
		}
	}
}

func TestApprovalDispatchKeepsLocalPolicy(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-write_file", Selected: []string{"Allow"}}}}
	c := cascadeAskFixture(t, stub)
	t.Cleanup(c.Close)
	ctx := delegatedApprovalContext(context.Background(), c, "src-contact")
	c.policy.Allow = []permission.Rule{{Tool: "permitted"}}
	c.policy.Deny = []permission.Rule{{Tool: "blocked"}}
	c.approval.grantSession("write_file", "sample")
	gate := c.newInteractiveGate()
	for _, tc := range []struct {
		tool       string
		read, want bool
	}{
		{"permitted", false, true}, {"blocked", false, false}, {"read_file", true, true}, {"write_file", false, true},
	} {
		allow, _, err := gate.Check(ctx, tc.tool, []byte(`{"path":"sample"}`), tc.read)
		if err != nil || allow != tc.want || stub.calls.Load() != 0 {
			t.Fatalf("%s: err=%v allow=%v hops=%d", tc.tool, err, allow, stub.calls.Load())
		}
	}
	for _, opts := range []approvalDecisionOptions{{fresh: true}, {requireHuman: true}} {
		reply, err := c.requestApprovalDecisionWithOptions(ctx, "synthetic", "separate", nil, "", opts)
		if !errors.Is(err, context.DeadlineExceeded) || reply.allow || stub.calls.Load() != 0 {
			t.Fatalf("human-only decision %+v: err=%v allow=%v hops=%d", opts, err, reply.allow, stub.calls.Load())
		}
	}
}

func TestApprovalDispatchReplyGuard(t *testing.T) {
	enableCascadeApproval(t)
	for _, tc := range []struct {
		name, id  string
		selection []string
		want      bool
	}{
		{"allow", "approval-write_file", []string{"Allow"}, true},
		{"deny", "approval-write_file", []string{"Deny"}, false},
		{"self decision", "approval-write_file", []string{autopilotNoHumanAnswer}, true},
		{"other prompt", "other", []string{"Allow"}, false},
		{"conflicting", "approval-write_file", []string{"Deny", "Allow"}, false},
		{"empty", "approval-write_file", nil, false},
		{"substring", "approval-write_file", []string{"Do not Allow"}, false},
		{"untrusted text", "approval-write_file", []string{"do not decide for yourself"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: tc.id, Selected: tc.selection}}}
			c := cascadeAskFixture(t, stub)
			t.Cleanup(c.Close)
			ctx := delegatedApprovalContext(context.Background(), c, "src-contact")
			_, allow, err := c.askApprovalSource(ctx, "write_file", "sample", "", nil)
			if allow != tc.want || (allow && err != nil) || stub.calls.Load() != 1 {
				t.Fatalf("allow=%v err=%v hops=%d", allow, err, stub.calls.Load())
			}
		})
	}
}

func TestApprovalDispatchGraceRechecks(t *testing.T) {
	enableCascadeApproval(t)
	for _, tc := range []struct {
		name                    string
		delegated, expire, stop bool
		wantCalls               int
		wantAllow               bool
	}{
		{name: "manual"},
		{name: "grant arrived", delegated: true, wantCalls: 1, wantAllow: true},
		{name: "grant expired during wait", delegated: true, expire: true, wantCalls: 1},
		{name: "stopped during wait", delegated: true, stop: true, wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var id string
			c := New(Options{
				Autopilot: true, AutopilotMaxRuntime: time.Minute, AutopilotApprovalGrace: time.Millisecond,
				ApprovalTimeout: 2 * time.Second, ApprovalTier: ApprovalTierHuman,
				Sink: event.FuncSink(func(e event.Event) {
					if e.Kind == event.ApprovalRequest {
						id = e.Approval.ID
					}
				}),
			})
			t.Cleanup(c.Close)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.delegated {
				ctx = delegatedApprovalContext(ctx, c, "src-contact")
			} else {
				c.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
			}
			calls, expired := 0, false
			c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
				if id == "" || expired {
					return nil, "", false
				}
				return delegateFunc(func(wait context.Context, q []event.AskQuestion) ([]event.AskAnswer, error) {
					calls++
					if _, ok := wait.Deadline(); !ok || len(c.PendingPromptIdentities()) != 0 {
						t.Fatal("retry must own a bounded wait with no competing local prompt")
					}
					c.Approve(id, true, true, false)
					expired = tc.expire
					if tc.stop {
						cancel()
					}
					return []event.AskAnswer{{QuestionID: q[0].ID, Selected: []string{"Allow"}}}, nil
				}), "src-contact", true
			}
			allow, _, _, err := c.requestApproval(ctx, "write_file", "sample", nil)
			if id == "" || allow != tc.wantAllow || calls != tc.wantCalls || errors.Is(err, context.Canceled) != tc.stop || (!tc.stop && err != nil) {
				t.Fatalf("local=%v allow=%v calls=%d err=%v", id != "", allow, calls, err)
			}
			if len(c.PendingPromptIdentities()) != 0 || c.approval.preApproved("write_file", "sample", nil) {
				t.Fatal("retry left a pending prompt or a reusable grant")
			}
		})
	}
}

func TestApprovalDispatchReplacedResponder(t *testing.T) {
	enableCascadeApproval(t)
	panel := &askProbeSink{autoAnswers: []event.AskAnswer{{Selected: []string{"Allow"}}}}
	original := New(Options{Sink: panel, ApprovalTimeout: time.Second})
	t.Cleanup(original.Close)
	panel.ctrl = original
	replacement := New(Options{Sink: event.Discard})
	t.Cleanup(replacement.Close)
	c := cascadeAskFixture(t, nil)
	t.Cleanup(c.Close)
	ctx := delegatedApprovalContext(context.Background(), c, "src-contact")
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
		if n, _ := panel.counts(); n > 0 {
			return replacement, "src-contact", true
		}
		return original, "src-contact", true
	}
	_, allowed, err := c.askApprovalSource(ctx, "write_file", "sample", "", nil)
	if n, _ := panel.counts(); n != 1 || allowed || err == nil {
		t.Fatalf("rebound responder: asks=%d allow=%v err=%v", n, allowed, err)
	}
}
