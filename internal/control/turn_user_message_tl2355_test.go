package control

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/tool"
)

// tl2355: the admission turn_started frame carries the user message that opens
// the turn, so a remote frontend (GC) renders the user's own row the moment
// the turn starts instead of waiting for a history hydrate. The serve
// submission path (composer / remote composer) reaches the wire through this
// admission frame — the run-loop frame that follows is suppressed as a
// duplicate transition (persistAndPublish), so the payload MUST ride here.
func TestAdmissionTurnStartedCarriesUserMessage(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	sess := agent.NewSession("system")
	exec := agent.New(nil, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	events := make(chan event.Event, 32)
	runner := &fakeTurnRunner{}
	c := New(Options{
		Runner:      runner,
		Executor:    exec,
		Sink:        event.FuncSink(func(e event.Event) { events <- e }),
		SessionDir:  dir,
		SessionPath: path,
	})
	defer c.Close()

	c.SubmitDisplay("帮我看下这个报错", "帮我看下这个报错")
	gotEvents := waitForTurnEvents(t, events)
	waitIdle(t, c)

	var start *event.TurnUserMessage
	starts := 0
	for _, e := range gotEvents {
		if e.Kind == event.TurnStarted {
			starts++
			if e.UserMessage != nil {
				start = e.UserMessage
			}
		}
	}
	if starts == 0 {
		t.Fatalf("no turn_started frame delivered: %+v", gotEvents)
	}
	if start == nil {
		t.Fatalf("admission turn_started carries no userMessage (starts=%d): %+v", starts, gotEvents)
	}
	if start.Role != "user" || start.Content != "帮我看下这个报错" || start.Timestamp <= 0 {
		t.Fatalf("admission userMessage = %+v, want role=user content=提交文本 timestamp>0", start)
	}
}

// Park drain half: a submission parked behind a running turn starts later via
// the FIFO drain; its turn_started payload must be ITS OWN text (the drained
// entry's), not the submit that merely reopened the gate — the 任务920 FIFO
// self-heal swaps the starting body to the parked head, so the payload has to
// follow the body that actually starts.
func TestParkedDrainTurnStartedCarriesDrainedEntryText(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	sess := agent.NewSession("system")
	exec := agent.New(nil, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	events := make(chan event.Event, 64)
	release := make(chan struct{})
	var starts []string
	runner := &blockingTurnRunner{onRun: func(input string) {
		starts = append(starts, input)
		if strings.HasPrefix(input, "first") {
			<-release
		}
	}}
	c := New(Options{
		Runner:      runner,
		Executor:    exec,
		Sink:        event.FuncSink(func(e event.Event) { events <- e }),
		SessionDir:  dir,
		SessionPath: path,
	})
	defer c.Close()

	c.SubmitDisplay("first turn text", "first turn text")
	waitRunning(t, c)
	c.SubmitDisplay("second parked text", "second parked text")
	close(release)
	waitIdle(t, c)

	// Drain the event channel (both turns ran; waitIdle fenced completion).
	var userMessages []string
	for {
		select {
		case e := <-events:
			if e.Kind == event.TurnStarted && e.UserMessage != nil {
				userMessages = append(userMessages, e.UserMessage.Content)
			}
		default:
			if len(userMessages) == 0 {
				t.Fatalf("no turn_started carried a userMessage across gate-open + parked-drain admissions")
			}
			if len(userMessages) != 2 {
				t.Fatalf("userMessage frames = %v, want both admissions (first + second)", userMessages)
			}
			if userMessages[0] != "first turn text" || userMessages[1] != "second parked text" {
				t.Fatalf("userMessage frames = %v, want drained-entry text per turn in FIFO order", userMessages)
			}
			return
		}
	}
}

// Payload extraction unit face: display wins over the raw submit (matching the
// inbox announce's FirstTrimmed(display, submit) convention), blank payloads
// stay nil so the frame keeps the exact legacy shape, and a nil record is
// safe (host-generated turn paths without a replay record).
func TestParkedTurnReplayTurnUserMessage(t *testing.T) {
	var nilReplay *parkedTurnReplay
	if got := nilReplay.turnUserMessage(); got != nil {
		t.Fatalf("nil replay must yield nil payload, got %+v", got)
	}
	if got := newTurnParkReplay("   ", "", "test"); got.turnUserMessage() != nil {
		t.Fatalf("blank submit must yield nil payload, got %+v", got.turnUserMessage())
	}
	um := newTurnParkReplay("raw submit text", "display text", "test").turnUserMessage()
	if um == nil || um.Role != "user" || um.Content != "display text" || um.Timestamp <= 0 {
		t.Fatalf("replay payload = %+v, want display text with role=user and timestamp>0", um)
	}
	if um.ID != "" {
		t.Fatalf("serve-path payload must leave ID empty (id mints at append time), got %q", um.ID)
	}
}

func waitRunning(t *testing.T, c *Controller) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !c.Running() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for the controller to start running")
		}
		time.Sleep(time.Millisecond)
	}
}

// blockingTurnRunner lets the test hold the first turn open while a second
// submission parks behind it.
type blockingTurnRunner struct {
	onRun func(input string)
}

func (b *blockingTurnRunner) Run(ctx context.Context, input string) error {
	b.onRun(input)
	return nil
}
