package control

import (
	"context"
	"log"
	"strings"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/tool"
)

// tl2602 附带核实（现状记录，不是合同）：HealStalledRunning (tl1288) 没有
// 「有挂起提问就不自愈」的护栏，而同文件的 HealStuckCanceling (tl2094) 有
// approval.hasPending() 护栏。本测试如实钉住当前行为——回合阻塞在一个有人
// 值守的 ask 上、安静超过 maxQuiet 时，自愈会取消该回合、ask 以
// context.Canceled 收场。
//
// 是否加护栏待用户拍板（tl2602 候拍板项）：护栏可能是无人值守子会话问不出
// 答案时唯一的泄压阀，改它不在本件范围。本测试若在未来变红，说明护栏已
// 落地——届时把断言翻成「不自愈」并引用拍板记录，而不是删测试。
func TestHealStalledRunningCancelsAttendedAsk_NoPendingGuard_StatusQuo(t *testing.T) {
	sink := &promptEventSink{}
	ag := agent.New(nil, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
	c := New(Options{Runner: ag, Executor: ag, Sink: sink, SessionDir: t.TempDir()})
	t.Cleanup(c.Close)

	askErr := make(chan error, 1)
	released := make(chan struct{})
	started := make(chan struct{})
	c.runGuarded(func(ctx context.Context) error {
		close(started)
		_, err := c.Ask(ctx, askProbeQuestions())
		askErr <- err
		<-released
		return err
	})
	<-started

	// 面板已发出：挂起 ask 在册，回合在等用户。
	deadline := time.Now().Add(controlTestReceiveWindow)
	for {
		if _, pending := c.approval.snapshotPrompts(); len(pending) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the attended ask never surfaced — fixture did not reach the waiting state")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !c.approval.hasPending() {
		t.Fatal("fixture: an emitted ask must count as a pending prompt")
	}

	// 现状：有挂起提问也照样自愈。
	healed, stalled := c.HealStalledRunning(time.Millisecond)
	if !healed {
		t.Fatalf("现状已变：有挂起 ask 时 HealStalledRunning 没有自愈（healed=%v stalled=%v）。若护栏已拍板落地，请翻转本断言并引用拍板记录", healed, stalled)
	}

	select {
	case err := <-askErr:
		if err == nil {
			t.Fatal("自愈后 ask 返回 nil 错误——回合 ctx 没有被取消，与现状记录不符")
		}
	case <-time.After(controlTestReceiveWindow):
		t.Fatal("自愈后 ask 仍阻塞——被自愈的回合里挂着一个永远无人答的面板")
	}
	close(released)
}

// tl2602 D2: the cascade delegate-failure line must separate "this hop's wait
// expired" from "the upstream turn was cancelled". Both end with
// context.Canceled on the delegate ctx; only parentCtxErr tells them apart
// (nil = the parent is alive and the hop's own deadline fired).
func TestCascadeDelegateFailureLogDistinguishesHopTimeoutFromParentCancel(t *testing.T) {
	enableCascadeApproval(t)

	hopBuf := captureStdLog(t)
	stub := &cascadeStubAsker{block: true}
	c := cascadeLogFixture(t, stub)
	c.cascadeAskWait = 40 * time.Millisecond
	if _, err := c.Ask(context.Background(), highRiskQuestion()); err == nil {
		t.Fatal("a blocked delegate with a short cascade wait must end with an error")
	}
	hopLine := cascadeFailureLine(t, hopBuf)
	if !strings.Contains(hopLine, "parentCtxErr=<nil>") {
		t.Fatalf("hop-expiry line must show a live parent, got: %s", hopLine)
	}
	if !strings.Contains(hopLine, "wait=40ms") {
		t.Fatalf("hop-expiry line must name the hop's wait bound, got: %s", hopLine)
	}

	parentBuf := captureStdLog(t)
	stub2 := &cascadeStubAsker{block: true}
	c2 := cascadeLogFixture(t, stub2)
	c2.cascadeAskWait = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	askDone := make(chan struct{})
	var askErr error
	go func() {
		defer close(askDone)
		_, askErr = c2.Ask(ctx, highRiskQuestion())
	}()
	waitForCalls(t, stub2)
	cancel()
	waitForSignal(t, "ask did not return after the parent cancel", askDone)
	if askErr == nil {
		t.Fatal("a parent cancel must end the ask with an error")
	}
	// The local fallback after the failed hop inherits the cancelled parent, so
	// the hop failure line is the only cascade line in this buffer.
	parentLine := cascadeFailureLine(t, parentBuf)
	if !strings.Contains(parentLine, "parentCtxErr=context canceled") {
		t.Fatalf("parent-cancel line must name the parent's error, got: %s", parentLine)
	}
}

// cascadeLogFixture is autopilot (the posture that still cascades) with a
// short autopilot ask wait, so the local fallback after a failed hop also ends
// promptly instead of sitting out the 10-minute default.
func cascadeLogFixture(t *testing.T, stub *cascadeStubAsker) *Controller {
	t.Helper()
	c := New(Options{
		Sink: &promptEventSink{}, SessionDir: t.TempDir(),
		Autopilot: true, AutopilotMaxRuntime: time.Minute, AutopilotAskWait: 40 * time.Millisecond,
	})
	wireCascadeStub(c, stub)
	return c
}

func waitForCalls(t *testing.T, stub *cascadeStubAsker) {
	t.Helper()
	deadline := time.After(controlTestReceiveWindow)
	for stub.calls.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("the delegate was never called")
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// captureStdLog redirects the standard logger for the duration of the test.
func captureStdLog(t *testing.T) *strings.Builder {
	t.Helper()
	var buf strings.Builder
	old := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(old)
		log.SetFlags(oldFlags)
	})
	return &buf
}

func cascadeFailureLine(t *testing.T, buf *strings.Builder) string {
	t.Helper()
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "[cascade-approval] delegate") && strings.Contains(line, "failed") {
			return line
		}
	}
	t.Fatalf("no cascade delegate failure line was logged; buffer:\n%s", buf.String())
	return ""
}

// tl2602 D1: the "cancel requested" summary line names who cancelled. Before
// this the line read the same for a stop press, a remote stop and a new
// submission interrupting the running turn, so a desktop.log could not answer
// "who ended this ask" (the 12-30 incident's open question). Remove the
// source= field from signalCancel and every row here goes red.
func TestCancelRequestedLogNamesSource(t *testing.T) {
	cases := []struct {
		name   string
		cancel func(c *Controller)
		want   string
	}{
		{"stop button", func(c *Controller) { c.CancelStop() }, "source=" + CancelSourceStopButton},
		{"CancelFrom", func(c *Controller) { c.CancelFrom(CancelSourceRemoteSession) }, "source=" + CancelSourceRemoteSession},
		{"plain Cancel", func(c *Controller) { c.Cancel() }, "source=" + CancelSourceUnspecified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			read := captureSlog(t)
			c, askErr := askBlockedController(t)
			tc.cancel(c)
			if err := <-askErr; err == nil {
				t.Fatal("the cancel must end the blocked ask with an error")
			}
			assertLoggedLine(t, read(), "control: cancel requested (canceling armed)", tc.want)
		})
	}
}

// The new-submission interrupt cancels the turn context directly (it never
// reaches signalCancel), so its origin needs its own line — otherwise the
// incident's "no cancel request in the log at all" shape stays unexplained.
func TestNewSubmissionInterruptLogsItsSource(t *testing.T) {
	read := captureSlog(t)
	c, askErr := askBlockedController(t)
	c.Submit("a new message while the ask blocks the turn")
	if err := <-askErr; err == nil {
		t.Fatal("the interrupt must end the blocked ask with an error")
	}
	assertLoggedLine(t, read(), "control: cancel requested (direct turn context cancel)", "source="+CancelSourceNewSubmission)
}

// askBlockedController runs a guarded turn blocked on an attended ask (the
// incident's shape) and returns once the panel is out. askErr receives the
// ask's error; the turn body then returns, so the cleanup finds an idle runtime.
func askBlockedController(t *testing.T) (*Controller, <-chan error) {
	t.Helper()
	ag := agent.New(nil, tool.NewRegistry(), agent.NewSession("sys"), agent.Options{}, event.Discard)
	sink := &promptEventSink{}
	c := New(Options{Runner: ag, Executor: ag, Sink: sink, SessionDir: t.TempDir()})
	t.Cleanup(c.Close)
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
			return c, askErr
		}
		if time.Now().After(deadline) {
			t.Fatal("the attended ask never surfaced")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func assertLoggedLine(t *testing.T, logOut, phrase, want string) {
	t.Helper()
	found := false
	for _, line := range strings.Split(logOut, "\n") {
		if !strings.Contains(line, phrase) {
			continue
		}
		found = true
		if !strings.Contains(line, want) {
			t.Fatalf("cancel line lacks %s: %s", want, line)
		}
	}
	if !found {
		t.Fatalf("no %q line was logged; log:\n%s", phrase, logOut)
	}
}
