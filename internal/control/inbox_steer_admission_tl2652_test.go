package control

// tl2652 · steer 准入判据对照钉（破坏即红）：模式契约钉兜「判据在入口间
// 漂移/被绕开就地展开」，语义对偶钉兜「任一侧 degrade 语义被改回去」；两
// 者任一发生即红。语义契约原文见 inbox_steer_admission.go 的文档注释。

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/tool"
)

// tl2652SteerTestController builds a controller whose first provider turn
// blocks until released (same scaffold family as TestStrictSteerAdmissionTL2507).
// Cleanup order is release → Close(+autosave drain) → temp dir removal; the
// dir is a manual os.MkdirTemp with a bounded RemoveAll retry because t.TempDir
// races the session-save goroutine's file handles on Windows (unlinkat:
// directory not empty — same face the desktop steer scaffold works around).
func tl2652SteerTestController(t *testing.T) (*Controller, *inboxSteerProvider, func(), chan event.Event) {
	t.Helper()
	dir, err := os.MkdirTemp("", "tl2652-steer")
	if err != nil {
		t.Fatal(err)
	}
	prov := &inboxSteerProvider{started: make(chan struct{}), release: make(chan struct{})}
	sess := agent.NewSession("sys")
	exec := agent.New(prov, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	sink, done, _ := collectSink()
	c := New(Options{Runner: exec, Executor: exec, Sink: sink, SessionDir: dir, SessionPath: filepath.Join(dir, "s.jsonl")})
	releaseOnce := sync.OnceFunc(func() { close(prov.release) })
	t.Cleanup(func() {
		c.Close()
		c.autosaveWG.Wait()
		deadline := time.Now().Add(5 * time.Second)
		for {
			removeErr := os.RemoveAll(dir)
			if removeErr == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Logf("tl2652: temp dir cleanup incomplete: %v", removeErr)
				break
			}
			time.Sleep(100 * time.Millisecond)
		}
	})
	t.Cleanup(releaseOnce)
	return c, prov, releaseOnce, done
}

// tl2652HoldActiveTurn starts a blocked provider turn and returns its exact
// turn id — the id both admission entries fence against.
func tl2652HoldActiveTurn(t *testing.T, c *Controller, prov *inboxSteerProvider) string {
	t.Helper()
	c.Submit("hold the tl2652 turn")
	waitForSignal(t, "tl2652 provider turn", prov.started)
	turnID := c.RuntimeStatus().TurnID
	if turnID == "" {
		t.Fatal("missing active turn id")
	}
	return turnID
}

// tl2652SessionContains polls the executor session until the text shows up
// (steer flush and parked-steer delivery both land asynchronously).
func tl2652SessionContains(t *testing.T, c *Controller, text string) bool {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		for _, msg := range c.executor.Session().Snapshot() {
			if strings.Contains(msg.Content, text) {
				return true
			}
		}
		waitIdleAdmission(t, c)
		time.Sleep(time.Millisecond)
	}
	return false
}

// TestSteerAdmissionModeContractTL2652（模式契约钉）pins the explicit
// lenient/strict divergence in inbox_steer_admission.go: 每个状态都以两种
// 模式直接评估共享判据——退出窗口（running=false 而 agent 仍消费引导）
// lenient 放行 / strict 归因 not_running；strict 专属拆毁闸 finishing；
// 换轮在两模式同归因 turn_ended（失败归因一份实现）。有人绕开共享判据
// 就地展开、或在入口间漂移判据，即红。
func TestSteerAdmissionModeContractTL2652(t *testing.T) {
	c, prov, releaseOnce, done := tl2652SteerTestController(t)
	turnID := tl2652HoldActiveTurn(t, c, prov)

	// ① 当轮活跃（running=true）：两模式同一成功条件，都放行。
	c.mu.Lock()
	liveL := c.admitExactTurnSteer(turnID, "", steerAdmissionLenient)
	liveS := c.admitExactTurnSteer(turnID, c.sessionPath, steerAdmissionStrict)
	c.mu.Unlock()
	if !liveL.Injectable || liveL.Reason != steerAdmitOK {
		t.Fatalf("lenient active-turn verdict = %+v, want injectable", liveL)
	}
	if !liveS.Injectable || liveS.Reason != steerAdmitOK {
		t.Fatalf("strict active-turn verdict = %+v, want injectable", liveS)
	}

	// ② 退出窗口（任务461-P9 显式分歧面）：running=false 而 agent 仍在消费
	//    引导（provider 阻塞中 ⇒ SteerRunActive=true）。lenient 凭 live 信号
	//    放行；strict 只认 running 闸，归因 not_running。
	c.mu.Lock()
	c.running = false
	windowL := c.admitExactTurnSteer(turnID, "", steerAdmissionLenient)
	windowS := c.admitExactTurnSteer(turnID, c.sessionPath, steerAdmissionStrict)
	c.mu.Unlock()
	if !windowL.Injectable {
		t.Fatalf("lenient exit-window verdict = %+v, want injectable (SteerRunActive tolerance, 任务461-P9)", windowL)
	}
	if windowS.Injectable || windowS.Reason != steerRejectNotRunning {
		t.Fatalf("strict exit-window verdict = %+v, want %v", windowS, steerRejectNotRunning)
	}
	// 还原 running：后续步骤仍依赖这条真轮。
	c.mu.Lock()
	c.running = true
	c.mu.Unlock()

	// ③ strict 专属拆毁闸（finishing）：lenient 不设此闸（running 仍在），
	//    strict 一律拒绝——拆毁中的轮不允许跨端注入。
	c.mu.Lock()
	c.finishing = true
	finL := c.admitExactTurnSteer(turnID, "", steerAdmissionLenient)
	finS := c.admitExactTurnSteer(turnID, c.sessionPath, steerAdmissionStrict)
	c.finishing = false
	c.mu.Unlock()
	if !finL.Injectable {
		t.Fatalf("lenient finishing verdict = %+v, want injectable (no tear-down gate in lenient mode)", finL)
	}
	if finS.Injectable || finS.Reason != steerRejectFinishing {
		t.Fatalf("strict finishing verdict = %+v, want %v", finS, steerRejectFinishing)
	}

	// ④ 换轮归因共享：替换轮启动后，旧 turnID 在两模式下同归因 turn_ended
	//    （失败归因一份实现；出口语义差异由入口层兑现——lenient 降级 / strict
	//    coded 拒收，见 TestSteerDegradePairedSemanticsTL2652）。
	releaseOnce()
	waitForDone(t, done)
	waitIdle(t, c)
	*prov = inboxSteerProvider{started: make(chan struct{}), release: make(chan struct{})}
	releaseOnce = sync.OnceFunc(func() { close(prov.release) })
	t.Cleanup(releaseOnce)
	replacement := tl2652HoldActiveTurn(t, c, prov)
	if replacement == turnID {
		t.Fatalf("turn was not replaced: %q", replacement)
	}
	c.mu.Lock()
	staleL := c.admitExactTurnSteer(turnID, "", steerAdmissionLenient)
	staleS := c.admitExactTurnSteer(turnID, c.sessionPath, steerAdmissionStrict)
	freshL := c.admitExactTurnSteer(replacement, "", steerAdmissionLenient)
	freshS := c.admitExactTurnSteer(replacement, c.sessionPath, steerAdmissionStrict)
	c.mu.Unlock()
	if staleL.Injectable || staleL.Reason != steerRejectTurnEnded {
		t.Fatalf("lenient stale-turn verdict = %+v, want %v", staleL, steerRejectTurnEnded)
	}
	if staleS.Injectable || staleS.Reason != steerRejectTurnEnded {
		t.Fatalf("strict stale-turn verdict = %+v, want %v", staleS, steerRejectTurnEnded)
	}
	if !freshL.Injectable || !freshS.Injectable {
		t.Fatalf("fresh-turn verdicts = %+v / %+v, want both injectable", freshL, freshS)
	}
}

// TestSteerDegradePairedSemanticsTL2652 drives both public entries against the
// same controller state and pins the paired failure semantics: lenient
// degrades to queued_followup and the words still get delivered (never loses
// them), strict rejects coded and leaves no durable work behind (never guesses
// the intent). Flipping either side's degrade semantics must turn this red.
func TestSteerDegradePairedSemanticsTL2652(t *testing.T) {
	t.Run("turn_replaced", func(t *testing.T) {
		c, prov, releaseOnce, done := tl2652SteerTestController(t)
		staleTurnID := tl2652HoldActiveTurn(t, c, prov)
		// 暂停 inbox 阻住降级条目的空闲派发（保持条目可检视），再放行轮退出；
		// 降级收据仍须 queued_followup（任务1094 缺陷B 的确定性降级面）。
		if err := c.SetInboxPaused(true); err != nil {
			t.Fatal(err)
		}
		releaseOnce()
		waitForDone(t, done)
		waitIdle(t, c)

		lenientRec, err := c.TryEnqueueAndSteerForTurn(staleTurnID, InboxRequest{
			Submit: "lenient-stale-guidance", Idempotency: "tl2652-lenient-stale"})
		if err != nil {
			t.Fatalf("lenient stale turn = %v, want degrade not error", err)
		}
		if lenientRec.Disposition != sessioninbox.DispositionQueuedFollowup || lenientRec.Idempotent {
			t.Fatalf("lenient stale disposition = %+v, want non-idempotent queued_followup", lenientRec)
		}
		if !lenientRec.Paused {
			t.Fatalf("lenient stale receipt = %+v, want Paused=true", lenientRec)
		}
		items := c.InboxSnapshot().Items
		if len(items) != 1 || items[0].State != sessioninbox.StateQueued {
			t.Fatalf("degraded item = %+v, want exactly one queued row (the words are kept)", items)
		}

		strictRec, strictErr := c.TryEnqueueStrictSteerForTurn(staleTurnID, InboxRequest{
			ExpectedSessionPath: c.SessionPath(), Submit: "strict-stale-guidance",
			Idempotency: "tl2652-strict-stale", Source: "gateway-inbox:test"})
		if !errors.Is(strictErr, ErrInboxSessionChanged) {
			t.Fatalf("strict stale turn = %v, want coded ErrInboxSessionChanged", strictErr)
		}
		if strictRec.Idempotent || strictRec.ItemID != "" {
			t.Fatalf("strict stale receipt = %+v, want no durable record", strictRec)
		}
		if got := c.InboxSnapshot().Items; len(got) != 1 || got[0].ID != lenientRec.ItemID {
			t.Fatalf("strict stale turn must not enqueue work: %+v", got)
		}
		// 不丢字实证：恢复派发后，降级条目作为下一轮输入送达模型。
		if err := c.SetInboxPaused(false); err != nil {
			t.Fatal(err)
		}
		waitForDone(t, done)
		waitIdle(t, c)
		if !tl2652SessionContains(t, c, "lenient-stale-guidance") {
			t.Fatal("degraded guidance was never delivered as the next turn input")
		}
		if got := c.InboxSnapshot().Items; len(got) != 0 {
			t.Fatalf("delivered item was not acknowledged: %+v", got)
		}
	})

	t.Run("exit_window", func(t *testing.T) {
		c, prov, releaseOnce, done := tl2652SteerTestController(t)
		turnID := tl2652HoldActiveTurn(t, c, prov)
		// 同一退出窗口状态（running=false、SteerRunActive=true）下两入口对照：
		// lenient 注入当轮（不丢字）；strict coded 拒收（不猜意图）。
		c.mu.Lock()
		c.running = false
		c.mu.Unlock()

		lenientRec, err := c.TryEnqueueAndSteerForTurn(turnID, InboxRequest{
			Submit: "window lenient guidance", Idempotency: "tl2652-window-lenient"})
		if err != nil {
			t.Fatalf("lenient exit-window = %v", err)
		}
		if lenientRec.Disposition != sessioninbox.DispositionSteerAccepted {
			t.Fatalf("lenient exit-window disposition = %+v, want steer_accepted (任务461-P9)", lenientRec)
		}

		_, strictErr := c.TryEnqueueStrictSteerForTurn(turnID, InboxRequest{
			ExpectedSessionPath: c.SessionPath(), Submit: "window strict guidance",
			Idempotency: "tl2652-window-strict", Source: "gateway-inbox:test"})
		if !errors.Is(strictErr, ErrInboxSessionChanged) {
			t.Fatalf("strict exit-window = %v, want coded ErrInboxSessionChanged", strictErr)
		}
		if got := c.InboxSnapshot().Items; len(got) != 1 || got[0].ID != lenientRec.ItemID {
			t.Fatalf("strict exit-window must not enqueue: %+v", got)
		}
		// 注入面实证：lenient 的引导文本进了会话（当轮消费或落位本地记录），
		// strict 的文本绝无踪迹。
		releaseOnce()
		waitForDone(t, done)
		waitIdle(t, c)
		if !tl2652SessionContains(t, c, "window lenient guidance") {
			t.Fatal("exit-window lenient guidance never reached the session")
		}
		for _, msg := range c.executor.Session().Snapshot() {
			if strings.Contains(msg.Content, "window strict guidance") {
				t.Fatal("strict exit-window guidance leaked into the session")
			}
		}
	})

	t.Run("session_fence", func(t *testing.T) {
		c, prov, releaseOnce, done := tl2652SteerTestController(t)
		turnID := tl2652HoldActiveTurn(t, c, prov)
		// 断轮绑定变更：strict 的会话围栏（目标围栏③）逐层拒收；本地 lenient
		// 同进程同标签自证会话身份，不设重复围栏（契约见
		// inbox_steer_admission.go admitExactTurnSteer 注释）。
		_, strictErr := c.TryEnqueueStrictSteerForTurn(turnID, InboxRequest{
			ExpectedSessionPath: filepath.Join(t.TempDir(), "other-session.jsonl"),
			Submit:              "fence guidance", Idempotency: "tl2652-fence", Source: "gateway-inbox:test"})
		if !errors.Is(strictErr, ErrInboxSessionChanged) {
			t.Fatalf("strict session fence = %v, want ErrInboxSessionChanged", strictErr)
		}
		if got := c.InboxSnapshot().Items; len(got) != 0 {
			t.Fatalf("session fence must not enqueue: %+v", got)
		}
		releaseOnce()
		waitForDone(t, done)
		waitIdle(t, c)
	})
}
