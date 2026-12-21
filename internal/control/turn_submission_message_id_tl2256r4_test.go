package control

import (
	"context"
	"path/filepath"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/tool"
)

type ctxCapturingRunner struct {
	ctxs []context.Context
}

func (f *ctxCapturingRunner) Run(ctx context.Context, _ string) error {
	f.ctxs = append(f.ctxs, ctx)
	return nil
}

type perRunCtxRunner struct {
	onRun func(ctx context.Context, input string)
}

func (f *perRunCtxRunner) Run(ctx context.Context, input string) error {
	f.onRun(ctx, input)
	return nil
}

func newR4TestController(t *testing.T, runner agent.Runner, sink event.Sink) *Controller {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	sess := agent.NewSession("system")
	exec := agent.New(nil, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	c := New(Options{
		Runner:      runner,
		Executor:    exec,
		Sink:        sink,
		SessionDir:  dir,
		SessionPath: path,
	})
	t.Cleanup(func() { c.Close() })
	return c
}

func drainTurnEvents(t *testing.T, events chan event.Event) []event.Event {
	t.Helper()
	drained := make([]event.Event, 0, 32)
	for {
		select {
		case e := <-events:
			drained = append(drained, e)
		default:
			return drained
		}
	}
}

func TestDesktopDirectSubmitMintsOneMessageID(t *testing.T) {
	events := make(chan event.Event, 64)
	runner := &ctxCapturingRunner{}
	c := newR4TestController(t, runner, event.FuncSink(func(e event.Event) { events <- e }))
	const submissionID = "sub-r4-direct-1"
	c.SetTurnEventRoutingMetadata("epoch-r4", submissionID)

	c.SubmitDisplay("帮我看下这个报错", "帮我看下这个报错")
	waitIdle(t, c)
	if len(runner.ctxs) == 0 {
		t.Fatal("turn body never ran")
	}
	got := drainTurnEvents(t, events)

	var frameID string
	for _, e := range got {
		if e.Kind == event.TurnStarted && e.UserMessage != nil && e.UserMessage.ID != "" {
			frameID = e.UserMessage.ID
			break
		}
	}
	if frameID == "" {
		t.Fatalf("no admission frame carries a minted message id: %+v", got)
	}
	if slot := agent.TakeTurnUserMessageID(runner.ctxs[0]); slot != frameID {
		t.Fatalf("run-ctx slot id = %q, want the frame id %q (ctx bridge missing: append-time mint came back)", slot, frameID)
	}
	if gotID := c.MessageIDForSubmission(submissionID); gotID != frameID {
		t.Fatalf("MessageIDForSubmission(%q) = %q, want %q (receipt channel broken)", submissionID, gotID, frameID)
	}
}

func TestDesktopDirectSubmitWithoutRoutingStillBridgesCtx(t *testing.T) {
	events := make(chan event.Event, 64)
	runner := &ctxCapturingRunner{}
	c := newR4TestController(t, runner, event.FuncSink(func(e event.Event) { events <- e }))

	c.SubmitDisplay("plain text turn", "plain text turn")
	waitIdle(t, c)
	if len(runner.ctxs) == 0 {
		t.Fatal("turn body never ran")
	}
	got := drainTurnEvents(t, events)

	frameID := ""
	for _, e := range got {
		if e.Kind == event.TurnStarted && e.UserMessage != nil && e.UserMessage.ID != "" {
			frameID = e.UserMessage.ID
			break
		}
	}
	if frameID == "" {
		t.Fatalf("no-id admission frame on the routing-less direct path: %+v", got)
	}
	if slot := agent.TakeTurnUserMessageID(runner.ctxs[0]); slot != frameID {
		t.Fatalf("run-ctx slot id = %q, want frame id %q", slot, frameID)
	}
	if c.MessageIDForSubmission("") != "" {
		t.Fatal("empty submission must map to no receipt id")
	}
}

func TestParkedDirectSubmitCarriesOwnMintedID(t *testing.T) {
	events := make(chan event.Event, 128)
	release := make(chan struct{})
	ctxs := map[string]context.Context{}
	runner := &perRunCtxRunner{onRun: func(ctx context.Context, input string) {
		ctxs[input] = ctx
		if input == "first holds the gate" {
			<-release
		}
	}}
	c := newR4TestController(t, runner, event.FuncSink(func(e event.Event) { events <- e }))

	c.SetTurnEventRoutingMetadata("epoch-r4-park", "sub-r4-first")
	c.SubmitDisplay("first holds the gate", "first holds the gate")
	waitRunning(t, c)
	c.SetTurnEventRoutingMetadata("epoch-r4-park", "sub-r4-parked")
	c.SubmitDisplay("parked follow-up", "parked follow-up")
	close(release)
	waitIdle(t, c)

	frameIDs := map[string]string{} // content → frame id
	for {
		select {
		case e := <-events:
			if e.Kind == event.TurnStarted && e.UserMessage != nil && e.UserMessage.ID != "" {
				frameIDs[e.UserMessage.Content] = e.UserMessage.ID
			}
		default:
			if len(frameIDs) < 2 {
				t.Fatalf("expected both admissions to carry minted frame ids, got %+v", frameIDs)
			}
			if frameIDs["first holds the gate"] == frameIDs["parked follow-up"] {
				t.Fatal("two submissions minted the same message id")
			}
			for input, id := range frameIDs {
				ctx, ok := ctxs[input]
				if !ok {
					t.Fatalf("turn body for %q never ran", input)
				}
				if slot := agent.TakeTurnUserMessageID(ctx); slot != id {
					t.Fatalf("parked-run ctx slot id = %q, want its own frame id %q (drain ctx bridge missing)", slot, id)
				}
			}
			if got := c.MessageIDForSubmission("sub-r4-parked"); got != frameIDs["parked follow-up"] {
				t.Fatalf("parked receipt mapping = %q, want %q", got, frameIDs["parked follow-up"])
			}
			return
		}
	}
}
