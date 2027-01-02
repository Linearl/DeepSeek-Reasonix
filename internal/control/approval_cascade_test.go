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

func activeApprovalResponder(t *testing.T, panel *askProbeSink) *Controller {
	t.Helper()
	dir := t.TempDir()
	started := make(chan struct{})
	runner := &perRunCtxRunner{onRun: func(ctx context.Context, _ string) {
		close(started)
		<-ctx.Done()
	}}
	c := New(Options{
		Runner: runner, SessionDir: dir, SessionPath: filepath.Join(dir, "source.jsonl"),
		Sink: panel, ApprovalTimeout: 2 * time.Second,
	})
	t.Cleanup(func() { c.Cancel(); waitIdle(t, c); c.Close() })
	panel.ctrl = c
	c.Submit("active source")
	waitForSignal(t, "source turn", started)
	return c
}

func TestApprovalDispatchCurrentTurn(t *testing.T) {
	enableCascadeApproval(t)
	dir := t.TempDir()
	local := make(chan event.Approval, 4)
	result := make(chan error, 1)
	runner := &perRunCtxRunner{}
	c := New(Options{
		Runner: runner, SessionDir: dir, SessionPath: filepath.Join(dir, "child.jsonl"),
		ApprovalTimeout: 3 * time.Second,
		// tl2681: the delegated turn keeps its task-225 forwarding right only
		// outside ask mode; the explicit ask rule keeps the approval alive in
		// that auto posture (an unruled write is cleared before the cascade).
		Policy: permission.New("ask", nil, []string{"write_file"}, nil),
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.ApprovalRequest {
				local <- e.Approval
			}
		}),
	})
	c.SetToolApprovalMode(ToolApprovalAuto)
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
	parent := activeApprovalResponder(t, panel)
	hops := func() int { n, _ := panel.counts(); return n }
	grant := CascadeGrant{Controller: parent, MessageID: "m1", Generation: 1}
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) { return grant, "src-contact", true }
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
		name    string
		req     InboxRequest
		grantID string
	}{
		{"manual", InboxRequest{}, "m1"},
		{"queued", InboxRequest{Source: "desktop"}, "m1"},
		{"unproven", InboxRequest{Source: delegated.Source}, "m1"},
		{"other sender", InboxRequest{Source: "collab:another", CollabMailTo: target, CollabMsgID: "m2"}, "m2"},
		{"other recipient", InboxRequest{Source: delegated.Source, CollabMailTo: "other", CollabMsgID: "m3"}, "m3"},
		{"other message", InboxRequest{Source: delegated.Source, CollabMailTo: target, CollabMsgID: "m6"}, "m1"},
	} {
		grant.MessageID = tc.grantID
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
	grant.MessageID, grant.Generation = delegated.CollabMsgID, 2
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
	enableCascadeApproval(t)
	dir := t.TempDir()
	c := New(Options{SessionDir: dir, SessionPath: filepath.Join(dir, "child.jsonl"), Sink: event.Discard, ApprovalTier: ApprovalTierParent})
	t.Cleanup(c.Close)
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-write_file", Selected: []string{"Allow"}}}}
	wireCascadeStub(c, stub)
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
		if got := c.approvalSender(ctx, c.SessionPath()); got.contact != tc.want || got.messageID != "" {
			t.Fatalf("merged with %q: approval source = %+v, want only contact %q", tc.source, got, tc.want)
		}
		if tc.source == first.Source {
			reply, decided := c.reviewUnattendedApproval(ctx, "write_file", "sample", "", nil)
			if !decided || reply.allow || stub.calls.Load() != 0 {
				t.Fatal("a single grant must not authorize other messages in a merged turn")
			}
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
		// tl2681: ask mode keeps approvals local — the grace/cascade mechanics
		// run in the auto posture.
		c.SetToolApprovalMode(ToolApprovalAuto)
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
	original := activeApprovalResponder(t, panel)
	replacement := activeApprovalResponder(t, &askProbeSink{})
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

func TestApprovalDispatchPerHop(t *testing.T) {
	enableCascadeApproval(t)
	dir := t.TempDir()
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	runner := &perRunCtxRunner{onRun: func(ctx context.Context, _ string) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
		}
	}}
	panel := &askProbeSink{autoAnswers: []event.AskAnswer{{Selected: []string{"Deny"}}}}
	middle := New(Options{
		Runner: runner, SessionDir: dir, SessionPath: filepath.Join(dir, "middle.jsonl"), Sink: panel,
		Autopilot: true, AutopilotMaxRuntime: time.Minute, ApprovalTimeout: 2 * time.Second,
	})
	t.Cleanup(middle.Close)
	panel.ctrl = middle
	target, err := agent.EnsureContactID(middle.SessionPath())
	if err != nil {
		t.Fatal(err)
	}
	ancestorPanel := &askProbeSink{autoAnswers: []event.AskAnswer{{Selected: []string{"Allow"}}}}
	ancestor := activeApprovalResponder(t, ancestorPanel)
	asks := func() int { n, _ := ancestorPanel.counts(); return n }
	middle.onCascadeSourceCapability = func(string) *CascadeSource { return cascadeStubSource() }
	messageID := "m1"
	middle.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
		grant := CascadeGrant{Controller: ancestor, MessageID: messageID, Generation: 1}
		if asks() >= 2 {
			grant.Generation = 2
		}
		return grant, "src-contact", true
	}
	child := cascadeAskFixture(t, nil)
	t.Cleanup(child.Close)
	child.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
		return CascadeGrant{Controller: middle, MessageID: "test-message", Generation: 1}, "middle", true
	}
	ctx := delegatedApprovalContext(context.Background(), child, "middle")
	receipt, err := middle.TryEnqueueFollowup(InboxRequest{
		Submit: "delegated", Source: "collab:src-contact", CollabMailTo: target, CollabMsgID: "m1",
	})
	if err != nil || receipt.Paused || receipt.Idempotent {
		t.Fatalf("middle admission = %+v, err = %v", receipt, err)
	}
	waitForSignal(t, "delegated middle turn", started)
	_, allow, err := child.askApprovalSource(ctx, "write_file", "overwrite sample", "", nil)
	if err != nil || !allow || asks() != 1 {
		t.Fatalf("valid second hop: allow=%v err=%v ancestor=%d", allow, err, asks())
	}
	_, allow, err = child.askApprovalSource(ctx, "write_file", "overwrite sample", "", nil)
	if n, _ := panel.counts(); err != nil || allow || asks() != 2 || n != 1 {
		t.Fatalf("renewed second hop: allow=%v err=%v ancestor=%d middle=%d", allow, err, asks(), n)
	}
	messageID = "test-message"
	_, allow, err = child.askApprovalSource(ctx, "write_file", "overwrite sample", "", nil)
	if n, _ := panel.counts(); err != nil || allow || asks() != 2 || n != 2 {
		t.Fatalf("second hop borrowed child message: allow=%v err=%v ancestor=%d middle=%d", allow, err, asks(), n)
	}
	messageID = "m1"
	release <- struct{}{}
	waitIdle(t, middle)

	middle.SubmitUserTurn("manual", "manual")
	waitForSignal(t, "manual middle turn", started)
	_, allow, err = child.askApprovalSource(ctx, "write_file", "overwrite sample", "", nil)
	if n, _ := panel.counts(); err != nil || allow || asks() != 2 || n != 3 {
		t.Fatalf("manual second hop: allow=%v err=%v ancestor=%d middle=%d", allow, err, asks(), n)
	}
	release <- struct{}{}
	waitIdle(t, middle)
}

func TestApprovalDispatchQueuedIdentity(t *testing.T) {
	enableCascadeApproval(t)
	panel := &askProbeSink{autoAnswers: []event.AskAnswer{{Selected: []string{"Allow"}}}}
	parent := activeApprovalResponder(t, panel)
	parent.SetTurnEventRoutingMetadata("first", "")
	c := cascadeAskFixture(t, nil)
	t.Cleanup(c.Close)
	ctx := delegatedApprovalContext(context.Background(), c, "parent")
	grant := CascadeGrant{Controller: parent, MessageID: "test-message"}
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) { return grant, "parent", true }
	if source, allow, _ := c.askApprovalSource(ctx, "write_file", "sample", "", nil); source != "" || allow {
		t.Fatalf("zero generation: source=%q allow=%v", source, allow)
	}
	grant.Generation = 1
	grant.MessageID = ""
	if source, allow, _ := c.askApprovalSource(ctx, "write_file", "sample", "", nil); source != "" || allow {
		t.Fatalf("missing grant message: source=%q allow=%v", source, allow)
	}
	grant.MessageID = "test-message"
	parent.approval.promptMu.Lock()
	done := make(chan error, 1)
	go func() {
		_, _, err := c.askApprovalSource(ctx, "write_file", "sample", "", nil)
		done <- err
	}()
	func() {
		defer parent.approval.promptMu.Unlock()
		waitForWakeCondition(t, "queued approval", func() bool { return len(parent.PendingPromptIdentities()) == 1 })
		parent.SetTurnEventRoutingMetadata("second", "")
	}()
	err := waitForValue(t, "queued prompt discarded", done)
	if n, _ := panel.counts(); !errors.Is(err, errStaleApprovalSource) || n != 0 || len(parent.PendingPromptIdentities()) != 0 {
		t.Fatalf("stale routing: err=%v asks=%d pending=%d", err, n, len(parent.PendingPromptIdentities()))
	}
}

func TestApprovalDispatchIdleSource(t *testing.T) {
	enableCascadeApproval(t)
	t.Run("turn ends while waiting", func(t *testing.T) {
		dir := t.TempDir()
		runner := &turnEventGateRunner{started: make(chan struct{}), release: make(chan struct{})}
		var asks atomic.Int32
		parent := New(Options{
			Runner: runner, SessionDir: dir, SessionPath: filepath.Join(dir, "parent.jsonl"),
			Sink: event.FuncSink(func(e event.Event) {
				if e.Kind == event.AskRequest && asks.Add(1) == 1 {
					close(runner.release)
				}
			}),
		})
		t.Cleanup(parent.Close)
		parent.Submit("finish on ask")
		waitForSignal(t, "parent started", runner.started)
		c := cascadeAskFixture(t, nil)
		t.Cleanup(c.Close)
		c.onCascadeDelegate = func(string) (agent.Asker, string, bool) { return parent, "parent", true }
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		ctx = delegatedApprovalContext(ctx, c, "parent")
		_, allow, err := c.askApprovalSource(ctx, "write_file", "sample", "", nil)
		if err == nil || allow || ctx.Err() != nil || asks.Load() != 1 || len(parent.PendingPromptIdentities()) != 0 {
			t.Fatalf("lost source: allow=%v err=%v caller=%v asks=%d pending=%d", allow, err, ctx.Err(), asks.Load(), len(parent.PendingPromptIdentities()))
		}
	})
	t.Run("already idle", func(t *testing.T) {
		dir := t.TempDir()
		panel := &askProbeSink{autoAnswers: []event.AskAnswer{{Selected: []string{"Allow"}}}}
		parent := New(Options{
			Runner: &perRunCtxRunner{onRun: func(context.Context, string) {}}, Sink: panel,
			SessionDir: dir, SessionPath: filepath.Join(dir, "parent.jsonl"), ApprovalTimeout: time.Second,
		})
		t.Cleanup(parent.Close)
		panel.ctrl = parent
		parent.Submit("finished")
		waitIdle(t, parent)
		if turn := parent.RuntimeStatus().TurnID; turn != "" {
			t.Fatalf("expected idle source, got turn %q", turn)
		}
		var locals atomic.Int32
		var c *Controller
		c = New(Options{ApprovalTimeout: time.Second, Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.ApprovalRequest {
				locals.Add(1)
				go c.Approve(e.Approval.ID, false, false, false)
			}
		})})
		t.Cleanup(c.Close)
		c.onCascadeDelegate = func(string) (agent.Asker, string, bool) { return parent, "parent", true }
		ctx := delegatedApprovalContext(context.Background(), c, "parent")
		allow, _, _, err := c.requestApproval(ctx, "write_file", "sample", nil)
		if n, _ := panel.counts(); err != nil || allow || n != 0 || locals.Load() != 1 {
			t.Fatalf("idle source: allow=%v err=%v source=%d local=%d", allow, err, n, locals.Load())
		}
	})
}

func TestApprovalDispatchExpiredGrantCannotSelfApprove(t *testing.T) {
	enableCascadeApproval(t)
	c := cascadeAskFixture(t, nil)
	t.Cleanup(c.Close)
	c.approvalTier = ApprovalTierParent
	ctx := delegatedApprovalContext(context.Background(), c, "parent")
	calls := 0
	c.onCascadeDelegate = func(string) (agent.Asker, string, bool) {
		if calls > 0 {
			return nil, "", false
		}
		return delegateFunc(func(ctx context.Context, q []event.AskQuestion) ([]event.AskAnswer, error) {
			calls++
			return []event.AskAnswer{{QuestionID: q[0].ID, Selected: []string{"Allow"}}}, nil
		}), "parent", true
	}
	reply, decided := c.reviewUnattendedApproval(ctx, "write_file", "sample", "", nil)
	if !decided || reply.allow || calls != 1 {
		t.Fatalf("expired during grace retry: decided=%v allow=%v calls=%d", decided, reply.allow, calls)
	}
}
