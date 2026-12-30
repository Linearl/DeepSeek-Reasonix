package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/agent"
	"reasonix/internal/control"
	"reasonix/internal/event"
)

type exactTurnRunner struct {
	once    sync.Once
	started chan struct{}
}

func (r *exactTurnRunner) Run(ctx context.Context, _ string) error {
	r.once.Do(func() { close(r.started) })
	<-ctx.Done()
	return ctx.Err()
}

func TestTurnRuntimeAPIRoutesStopAnswerAndReplayByExactTurn(t *testing.T) {
	dir := t.TempDir()
	runner := &exactTurnRunner{started: make(chan struct{})}
	sink := newTabSink("tab", nil, context.Background())
	terminal := make(chan event.Event, 1)
	sink.SetBotSink(event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			terminal <- e
		}
	}))
	ctrl := control.New(control.Options{
		Runner: runner, Sink: sink, SessionDir: dir,
		SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	t.Cleanup(ctrl.Close)
	tab := &WorkspaceTab{ID: "tab", Scope: "global", Ready: true, Ctrl: ctrl, Sink: sink}
	app := &App{registry: desktopremote.NewRegistry(), tabs: map[string]*WorkspaceTab{tab.ID: tab}, activeTabID: tab.ID}
	setSinkApp(sink, app)

	start, err := app.StartTurnForTab(tab.ID, "hold this turn", "submission-1")
	if err != nil {
		t.Fatalf("StartTurnForTab: %v", err)
	}
	if !strings.HasPrefix(start.TurnID, "turn_") || start.SubmissionID != "submission-1" {
		t.Fatalf("start receipt = %+v, want stable turn and submission ids", start)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}

	if err := app.AnswerPromptForTab(tab.ID, "turn_stale", "prompt-1", nil); err == nil {
		t.Fatal("stale turn id answered an active turn prompt")
	}
	if _, err := app.EnqueueInboxSteerForTurn(tab.ID, "turn_stale", "late steer", "late steer", ""); err == nil {
		t.Fatal("stale turn id steered the active turn")
	}
	if err := app.AnswerPromptForTab(tab.ID, start.TurnID, "already-answered", nil); err != nil {
		t.Fatalf("same-turn duplicate/unknown answer should be idempotent: %v", err)
	}

	before, err := app.TurnEventsForTab(tab.ID, 0)
	if err != nil {
		t.Fatalf("TurnEventsForTab before cancel: %v", err)
	}
	if len(before.Events) == 0 || before.Events[0].Status != event.TurnQueued {
		t.Fatalf("events before cancel = %+v, want durable queued prefix", before)
	}
	if err := app.InterruptTurnForTab(tab.ID, start.TurnID); err != nil {
		t.Fatalf("InterruptTurnForTab: %v", err)
	}
	select {
	case done := <-terminal:
		if done.Status != event.TurnInterrupted {
			t.Fatalf("terminal status = %q, want interrupted", done.Status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not reach terminal state after exact interrupt")
	}
	after, err := app.TurnEventsForTab(tab.ID, before.Events[len(before.Events)-1].Sequence)
	if err != nil {
		t.Fatalf("TurnEventsForTab after cancel: %v", err)
	}
	if len(after.Events) == 0 || after.Events[len(after.Events)-1].Status != event.TurnInterrupted {
		t.Fatalf("events after cancel = %+v, want non-nil interrupted suffix", after)
	}
	empty, err := app.TurnEventsForTab(tab.ID, after.Events[len(after.Events)-1].Sequence)
	if err != nil {
		t.Fatalf("empty replay: %v", err)
	}
	if empty.Events == nil || len(empty.Events) != 0 {
		t.Fatalf("empty replay events = %#v, want []", empty.Events)
	}
}

// A stale stop is rejected. An explicit session stop still works.
func TestInterruptTurnForTabRejectsStaleTurnID(t *testing.T) {
	dir := t.TempDir()
	runner := &exactTurnRunner{started: make(chan struct{})}
	sink := newTabSink("tab", nil, context.Background())
	terminal := make(chan event.Event, 1)
	sink.SetBotSink(event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			terminal <- e
		}
	}))
	ctrl := control.New(control.Options{
		Runner: runner, Sink: sink, SessionDir: dir,
		SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	t.Cleanup(ctrl.Close)
	tab := &WorkspaceTab{ID: "tab", Scope: "global", Ready: true, Ctrl: ctrl, Sink: sink}
	app := &App{registry: desktopremote.NewRegistry(), tabs: map[string]*WorkspaceTab{tab.ID: tab}, activeTabID: tab.ID}
	setSinkApp(sink, app)

	if err := app.InterruptTurnForTab(tab.ID, "turn_none"); !errors.Is(err, errTurnNotRunning) {
		t.Fatalf("idle stop = %v, want %v", err, errTurnNotRunning)
	}
	if err := app.InterruptTurnForTab(tab.ID, "turn_none"); err == nil || err.Error() != "reasonix_error:turn_not_running" {
		t.Fatalf("idle stop wire error = %v, want stable reasonix_error code", err)
	}

	if _, err := app.StartTurnForTab(tab.ID, "hold this turn", "submission-1"); err != nil {
		t.Fatalf("StartTurnForTab: %v", err)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}
	if err := app.InterruptTurnForTab(tab.ID, "turn_stale"); !errors.Is(err, errStopTurnChanged) {
		t.Fatalf("stale-id stop = %v, want %v", err, errStopTurnChanged)
	}
	if st := ctrl.RuntimeStatus(); !st.Running || st.CancelRequested || st.StopLevel != control.StopLevelNone {
		t.Fatalf("stale request reached the active turn: %+v", st)
	}
	if err := app.CancelStopForTab(tab.ID); err != nil {
		t.Fatalf("explicit session stop: %v", err)
	}
	select {
	case done := <-terminal:
		if done.Status != event.TurnInterrupted {
			t.Fatalf("terminal status = %q, want interrupted", done.Status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not reach terminal state after session stop")
	}
}

func TestStartTurnForTabReturnsManagementDispositionWithoutTurnID(t *testing.T) {
	dir := t.TempDir()
	sink := newTabSink("tab", nil, context.Background())
	ctrl := control.New(control.Options{SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"), Sink: sink})
	t.Cleanup(ctrl.Close)
	tab := &WorkspaceTab{ID: "tab", Scope: "global", Ready: true, Ctrl: ctrl, Sink: sink}
	app := &App{registry: desktopremote.NewRegistry(), tabs: map[string]*WorkspaceTab{tab.ID: tab}, activeTabID: tab.ID}
	setSinkApp(sink, app)

	start, err := app.StartTurnForTab(tab.ID, "/context", "submission-management")
	if err != nil {
		t.Fatalf("StartTurnForTab management command: %v", err)
	}
	if start.Disposition != control.SubmitManagementHandled || start.TurnID != "" {
		t.Fatalf("management receipt = %+v, want management_handled without turn id", start)
	}
	replay, err := app.TurnEventsForTab(tab.ID, 0)
	if err != nil {
		t.Fatalf("TurnEventsForTab: %v", err)
	}
	if len(replay.Events) != 0 {
		t.Fatalf("management command created durable turn events: %+v", replay.Events)
	}
}

// 任务900（上游 #9806/PR10781 同款 TestStartTurnForTabAnswersWithAdmitting
// ControllerReceipt）：turn id 属于受理本次提交的那个控制器。受理锁释放后
// tab 被换上重建后的控制器（/compact 完成时的 runtime rebuild 即此形状；此
// 处用 TurnStarted 时替换 tab.Ctrl 站位该重建窗口），回执仍须来自受理控制
// 器——向替换者查询会拿到空 turn id（579/580 turn admission 族：消息已受理
// 运行却无 durable turn id 关联）。
func TestStartTurnForTabAnswersWithAdmittingControllerReceipt(t *testing.T) {
	dir := t.TempDir()
	runner := &exactTurnRunner{started: make(chan struct{})}
	sink := newTabSink("tab", nil, context.Background())
	terminal := make(chan event.Event, 1)
	sink.SetBotSink(event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			terminal <- e
		}
	}))
	tab := &WorkspaceTab{ID: "tab", Scope: "global", Ready: true, Sink: sink}
	app := &App{registry: desktopremote.NewRegistry(), tabs: map[string]*WorkspaceTab{tab.ID: tab}, activeTabID: tab.ID}
	setSinkApp(sink, app)

	replacementDir := t.TempDir()
	replacement := control.New(control.Options{SessionDir: replacementDir, SessionPath: filepath.Join(replacementDir, "session.jsonl")})
	t.Cleanup(replacement.Close)
	var swap sync.Once
	ctrl := control.New(control.Options{
		Runner: runner, SessionDir: dir, SessionPath: filepath.Join(dir, "session.jsonl"),
		Sink: event.FuncSink(func(e event.Event) {
			sink.Emit(e)
			if e.Kind == event.TurnStarted {
				swap.Do(func() {
					app.mu.Lock()
					tab.Ctrl = replacement
					app.mu.Unlock()
				})
			}
		}),
	})
	t.Cleanup(ctrl.Close)
	tab.Ctrl = ctrl

	start, err := app.StartTurnForTab(tab.ID, "hold this turn", "submission-swapped")
	if err != nil {
		t.Fatalf("StartTurnForTab: %v", err)
	}
	if want := ctrl.TurnIDForSubmission("submission-swapped"); want == "" || start.TurnID != want {
		t.Fatalf("turn id = %q, want the admitting controller's receipt %q", start.TurnID, want)
	}
	if start.SubmissionID != "submission-swapped" {
		t.Fatalf("submission id = %q, want the submitted id", start.SubmissionID)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}
	ctrl.Cancel()
	select {
	case done := <-terminal:
		if done.Status != event.TurnInterrupted {
			t.Fatalf("terminal status = %q, want interrupted", done.Status)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish after cancel")
	}
}

func TestStartTurnForTabRejectsManagementDuringActiveTurn(t *testing.T) {
	dir := t.TempDir()
	runner := &exactTurnRunner{started: make(chan struct{})}
	sink := newTabSink("tab", nil, context.Background())
	terminal := make(chan event.Event, 1)
	sink.SetBotSink(event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			terminal <- e
		}
	}))
	ctrl := control.New(control.Options{
		Runner: runner, Sink: sink, SessionDir: dir,
		SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	t.Cleanup(ctrl.Close)
	tab := &WorkspaceTab{ID: "tab", Scope: "global", Ready: true, Ctrl: ctrl, Sink: sink}
	app := &App{registry: desktopremote.NewRegistry(), tabs: map[string]*WorkspaceTab{tab.ID: tab}, activeTabID: tab.ID}
	setSinkApp(sink, app)

	start, err := app.StartTurnForTab(tab.ID, "hold this turn", "submission-active")
	if err != nil {
		t.Fatalf("StartTurnForTab active turn: %v", err)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}
	if _, err := app.StartTurnForTab(tab.ID, "/context", "submission-management"); !errors.Is(err, control.ErrTurnRunning) {
		t.Fatalf("management command during active turn = %v, want ErrTurnRunning", err)
	}
	status := ctrl.RuntimeStatus()
	if !status.Running || status.TurnID != start.TurnID {
		t.Fatalf("active turn changed after rejected management command: %+v", status)
	}
	ctrl.Cancel()
	select {
	case <-terminal:
	case <-time.After(5 * time.Second):
		t.Fatal("turn did not finish after cancellation")
	}
}

// tl1304 ② → tl2567 停止简化: the stop button's press must ride the targeted
// single-stop machine (CancelStopIfTurn), not the bare cancel — a wedged turn
// that ignores the graceful cancel still gets the controller's bounded
// auto-finalization, and every later press (from the same entry or
// CancelStopForTab) is IDEMPOTENT: the same handling level, no re-signal, no
// click-driven escalation (the 461-P7 ladder is retired — the executor force
// fires only at the controller's own deadline, pinned by internal/control).
type wedgedTurnRunner struct {
	started chan struct{}
	release chan struct{}
	bodyCtx context.Context
}

func (r *wedgedTurnRunner) Run(ctx context.Context, _ string) error {
	r.bodyCtx = ctx
	r.started <- struct{}{}
	<-r.release
	return nil
}

func TestInterruptTurnForTabDrivesSingleIdempotentStop(t *testing.T) {
	t.Run("same_button", func(t *testing.T) { testIdempotentStop(t, false) })
	t.Run("session_repeat_press", func(t *testing.T) { testIdempotentStop(t, true) })
}

func testIdempotentStop(t *testing.T, sessionRepeat bool) {
	t.Helper()
	// tl1789: t.TempDir's RemoveAll raced the turn-settle session write on
	// Windows ("directory is not empty" fails the whole test). Manage the dir
	// manually with a retrying removal registered FIRST (runs LAST — after
	// ctrl.Close and the release), outlasting any lagging writer; the
	// settle-wait at the end of the test shrinks the retry window to near zero.
	dir, err := os.MkdirTemp("", "tl1789-escalation")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 40; i++ {
			if rmErr := os.RemoveAll(dir); rmErr == nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	})
	runner := &wedgedTurnRunner{started: make(chan struct{}, 1), release: make(chan struct{})}
	sink := newTabSink("tab", nil, context.Background())
	done := make(chan struct{})
	cancels := 0
	sink.SetBotSink(event.FuncSink(func(e event.Event) {
		if e.Kind == event.TurnDone {
			close(done)
		}
		if e.Kind == event.TurnStatusChanged && e.Status == event.TurnCancelling {
			cancels++
		}
	}))
	ctrl := control.New(control.Options{
		Runner: runner, Sink: sink, SessionDir: dir,
		SessionPath: filepath.Join(dir, "session.jsonl"),
	})
	t.Cleanup(ctrl.Close)
	release := sync.OnceFunc(func() { close(runner.release) })
	t.Cleanup(release)
	tab := &WorkspaceTab{ID: "tab", Scope: "global", Ready: true, Ctrl: ctrl, Sink: sink}
	app := &App{registry: desktopremote.NewRegistry(), tabs: map[string]*WorkspaceTab{tab.ID: tab}, activeTabID: tab.ID}
	setSinkApp(sink, app)

	if _, err := app.StartTurnForTab(tab.ID, "wedged turn", "submission-1"); err != nil {
		t.Fatalf("StartTurnForTab: %v", err)
	}
	select {
	case <-runner.started:
	case <-time.After(5 * time.Second):
		t.Fatal("turn runner did not start")
	}

	// 1st press: the single stop — graceful cancel + the bounded
	// auto-finalization deadline armed. The bare cancel this entry's ancestor
	// used before left StopLevel at None forever.
	turnID := ctrl.RuntimeStatus().TurnID
	if err := app.InterruptTurnForTab(tab.ID, turnID); err != nil {
		t.Fatalf("first press: %v", err)
	}
	armDeadline := time.Now().Add(2 * time.Second)
	for ctrl.RuntimeStatus().StopLevel != control.StopLevelNormal && time.Now().Before(armDeadline) {
		time.Sleep(5 * time.Millisecond)
	}
	st := ctrl.RuntimeStatus()
	if st.StopLevel != control.StopLevelNormal {
		t.Fatalf("first press: stop level = %d, want StopLevelNormal", st.StopLevel)
	}
	if st.StopDeadlineUnix <= time.Now().Unix() {
		t.Fatalf("the single stop must arm a future auto-finalization deadline, got %d", st.StopDeadlineUnix)
	}
	select {
	case <-runner.bodyCtx.Done():
	default:
		t.Fatal("the stop must cancel the turn context (the graceful half)")
	}
	select {
	case <-agent.StopForceDone(runner.bodyCtx):
		t.Fatal("the stop must not fire the executor force signal early")
	default:
	}

	// Repeat presses — through the same entry and/or the session-level entry —
	// are idempotent: same level, same deadline, exactly ONE TurnCancelling
	// emit, and no premature force. Reverting the controller to click-driven
	// escalation turns the level/deadline checks below red (破坏即红).
	armedDeadline := st.StopDeadlineUnix
	for i := 0; i < 2; i++ {
		var repeatErr error
		if sessionRepeat && i == 1 {
			repeatErr = app.CancelStopForTab(tab.ID)
		} else {
			repeatErr = app.InterruptTurnForTab(tab.ID, turnID)
		}
		if repeatErr != nil {
			t.Fatalf("repeat press %d: %v", i+1, repeatErr)
		}
		if now := ctrl.RuntimeStatus(); now.StopLevel != control.StopLevelNormal || now.StopDeadlineUnix != armedDeadline {
			t.Fatalf("repeat press %d escalated or re-armed: level=%d deadline=%d, want level=%d deadline=%d",
				i+1, now.StopLevel, now.StopDeadlineUnix, control.StopLevelNormal, armedDeadline)
		}
		select {
		case <-agent.StopForceDone(runner.bodyCtx):
			t.Fatal("a repeat press must never fire the executor force signal")
		default:
		}
	}
	if cancels != 1 {
		t.Fatalf("%d TurnCancelling emits for one stop with idempotent repeats, want exactly 1", cancels)
	}

	// Release only after observing the idempotent repeats. A wait before
	// cleanup cannot prove settlement when cleanup itself is what unblocks
	// the simulated tool.
	release()
	settle := time.After(5 * time.Second)
	select {
	case <-done:
	case <-settle:
		t.Fatal("turn did not finish after the wedged tool returned")
	}
	if boundary, pending := ctrl.TurnFinishingDone(); pending {
		select {
		case <-boundary:
		case <-settle:
			t.Fatal("turn settlement stalled after TurnDone")
		}
	}
	// TurnFinishingDone closes before the final projection is committed.
	// Wait for the published state too, sharing the same five-second budget.
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		snap := ctrl.RuntimeStateSnapshot()
		if !snap.Running && snap.Phase == "idle" {
			if snap.CancelRequested || snap.StopLevel != control.StopLevelNone || snap.StopDeadlineUnix != 0 {
				t.Fatalf("idle projection retained cancel=%v level=%d deadline=%d", snap.CancelRequested, snap.StopLevel, snap.StopDeadlineUnix)
			}
			break
		}
		select {
		case <-settle:
			t.Fatalf("released turn did not settle: phase=%s running=%v", snap.Phase, snap.Running)
		case <-tick.C:
		}
	}
}
