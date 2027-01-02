package control

import (
	"bytes"
	"context"
	"log"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/permission"
)

// tl2681 (tl2678 R1-R3) approval-forwarding route matrix (style of
// approval_mode_matrix_test.go): posture × mode × answer surface, one cell per
// historical defect, driving the real askApprovalSource entry.

// tl2681Fixture builds a controller with a fully legal stub delegate so ONLY
// the cell's screen decides the outcome. The counter watches the
// cascade_ask_wait notice — markCascadeWaitBegin's forwarding record, which
// acceptance 3 requires to be absent on gated cells.
func tl2681Fixture(t *testing.T, mode string, autopilot bool) (*Controller, *cascadeStubAsker, *atomic.Int32) {
	t.Helper()
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-use_capability", Selected: []string{"Allow"}}}}
	var cascadeWaitRecords atomic.Int32
	opts := Options{Sink: event.FuncSink(func(e event.Event) {
		if e.Kind == event.Notice && e.Code == "cascade_ask_wait" {
			cascadeWaitRecords.Add(1)
		}
	}), SessionDir: t.TempDir(), ApprovalTimeout: 120 * time.Millisecond}
	if autopilot {
		opts.Autopilot, opts.AutopilotMaxRuntime = true, time.Minute
	}
	c := New(opts)
	c.SetToolApprovalMode(mode)
	wireCascadeStub(c, stub)
	return c, stub, &cascadeWaitRecords
}

// TestTL2681ApprovalRouteMatrix walks the forwarding screen gate by gate.
// use_capability is the A-3 tool name on purpose: it is not on the fresh-
// approval list, so pre-tl2681 every non-fresh approval reached the cascade
// first.
func TestTL2681ApprovalRouteMatrix(t *testing.T) {
	enableCascadeApproval(t)
	cells := []struct {
		name          string
		mode          string
		autopilot     bool
		delegated     bool
		liveResponder bool
		undeclared    bool
		wantHops      int
	}{
		// A-3 主闸：ask 模式下审批永不转发——即使本回合就是协作派遣
		// （delegated sender 命中）。「询问模式=执行前请求用户确认」优先于
		// cascade 代答。
		{name: "delegated+ask: the dispatch's own approval stays local (A-3 D1 gate)", mode: ToolApprovalAsk, delegated: true, liveResponder: true, wantHops: 0},
		// tl2602 对偶：attended 会话（无 autopilot 档位、本回合非协作派遣）
		// 的审批留在本地面板——与 routeAskDecision 第 3 步同语义。
		{name: "attended+ask: local panel (acceptance 1 posture)", mode: ToolApprovalAsk, delegated: false, liveResponder: true, wantHops: 0},
		{name: "attended+auto: local panel (tl2602 symmetry)", mode: ToolApprovalAuto, delegated: false, liveResponder: true, wantHops: 0},
		// task 225 原始意图保留：delegated + 非 ask 模式 + source 有活应答面
		// → 转发成立。
		{name: "delegated+auto+live surface: the sanctioned hop still forwards", mode: ToolApprovalAuto, delegated: true, liveResponder: true, wantHops: 1},
		// D2 fail-closed：source 无挂载应答面（bot 哨兵空闲 / desktop 后台
		// tab / detached runtime）→ 不转发。宿主未声明（nil capability）的
		// 既有 fail-closed 格一并钉住。
		{name: "delegated+auto+idle surface: fail-closed local", mode: ToolApprovalAuto, delegated: true, liveResponder: false, wantHops: 0},
		{name: "delegated+auto+undeclared: capability nil keeps local", mode: ToolApprovalAuto, delegated: true, liveResponder: true, wantHops: 0, undeclared: true},
		// unattended 姿态受同一组闸约束：ask 模式拦、无应答面拦。
		{name: "autopilot+ask: never forwards", mode: ToolApprovalAsk, autopilot: true, delegated: true, liveResponder: true, wantHops: 0},
		{name: "autopilot+auto+live surface: forwards", mode: ToolApprovalAuto, autopilot: true, delegated: true, liveResponder: true, wantHops: 1},
		{name: "autopilot+auto+idle surface: fail-closed local (acceptance 2)", mode: ToolApprovalAuto, autopilot: true, delegated: true, liveResponder: false, wantHops: 0},
	}
	for _, tc := range cells {
		t.Run(tc.name, func(t *testing.T) {
			c, stub, cascadeWaitRecords := tl2681Fixture(t, tc.mode, tc.autopilot)
			ctx := context.Background()
			if tc.delegated {
				// delegatedApprovalContext 也重设 capability（全声明活面），
				// 必须先于格子自己的 capability 覆盖执行。
				ctx = delegatedApprovalContext(ctx, c, "src-contact")
			}
			if tc.undeclared {
				// 宿主对 source 一无所知：capability 声明缺席（tl 1022 形状）。
				c.onCascadeSourceCapability = func(string) *CascadeSource { return nil }
			} else {
				base := cascadeStubSource()
				base.LiveResponder = tc.liveResponder
				c.onCascadeSourceCapability = func(string) *CascadeSource { return base }
			}
			// 验收 1 的日志面：转发链路的可观测残留是 cascade_ask_wait
			// notice（markCascadeWaitBegin）与 [cascade-approval]/[ask-route]
			// 标准日志。修复态下零命中。
			var logs bytes.Buffer
			log.SetOutput(&logs)
			defer log.SetOutput(log.Writer())
			source, allow, err := c.askApprovalSource(ctx, "use_capability", "session_hub collaboration session", "", nil)
			if err != nil {
				t.Fatalf("the gate must fall through silently (no hop attempted), got err=%v", err)
			}
			if tc.wantHops == 0 {
				if source != "" || allow || stub.calls.Load() != 0 {
					t.Fatalf("gate leaked: source=%q allow=%v hops=%d", source, allow, stub.calls.Load())
				}
				if n := cascadeWaitRecords.Load(); n != 0 {
					t.Fatalf("markCascadeWaitBegin recorded %d cascade_ask_wait record(s) on a gated cell", n)
				}
			} else {
				if source != "src-contact" || !allow || stub.calls.Load() != 1 {
					t.Fatalf("sanctioned hop lost: source=%q allow=%v hops=%d", source, allow, stub.calls.Load())
				}
			}
			for _, needle := range []string{"[ask-route]", "[cascade-approval]", "cascade_ask_wait"} {
				if tc.wantHops == 0 && strings.Contains(logs.String(), needle) {
					t.Fatalf("forwarding residue %q in the log of a non-forwarded cell: %s", needle, logs.String())
				}
			}
		})
	}
}

// TestTL2681AttendedApprovalReachesLocalPanel is acceptance 1 end to end: the
// A-3 isomorphic posture (desktop session dispatching via
// use_capability(session_hub), attended, ask mode) must surface the approval
// on the session's OWN panel immediately — no cascade wait, nothing stuck,
// zero forwarding log lines.
func TestTL2681AttendedApprovalReachesLocalPanel(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-use_capability", Selected: []string{"Allow"}}}}
	var cascadeNotices atomic.Int32
	cards := make(chan event.Approval, 4)
	c := New(Options{
		Sink: event.FuncSink(func(e event.Event) {
			switch {
			case e.Kind == event.ApprovalRequest:
				cards <- e.Approval
			case e.Kind == event.Notice && e.Code == "cascade_ask_wait":
				cascadeNotices.Add(1)
			}
		}),
		SessionDir: t.TempDir(), ApprovalTimeout: 2 * time.Second,
	})
	c.SetToolApprovalMode(ToolApprovalAsk)
	wireCascadeStub(c, stub)
	var logs bytes.Buffer
	log.SetOutput(&logs)
	defer log.SetOutput(log.Writer())

	// attended ctx：无 delegation sender——普通桌面会话手动回合的形状。
	done := make(chan error, 1)
	go func() {
		_, _, err := c.newInteractiveGate().Check(context.Background(), "use_capability", []byte(`{"capability":"session_hub"}`), false)
		done <- err
	}()
	// 审批面板收到即答（本地面板可达 = 工具不卡）；channel 同步保证断言面
	// 无数据竞态。
	var approvalSeen bool
	deadline := time.After(3 * time.Second)
	for !approvalSeen {
		select {
		case ap := <-cards:
			c.Approve(ap.ID, true, true, false)
			approvalSeen = true
		case <-deadline:
			t.Fatal("the local approval panel never surfaced — the tool is stuck")
		}
	}
	if err := waitForValue(t, "gate decision", done); err != nil {
		t.Fatalf("attended approval failed after the local decision: %v", err)
	}
	if stub.calls.Load() != 0 || cascadeNotices.Load() != 0 || len(cards) != 0 {
		t.Fatalf("forwarding leaked into the A-3 posture: hops=%d notices=%d extraCards=%d", stub.calls.Load(), cascadeNotices.Load(), len(cards))
	}
	for _, needle := range []string{"[ask-route]", "[cascade-approval]"} {
		if strings.Contains(logs.String(), needle) {
			t.Fatalf("forwarding log %q present in the acceptance-1 scenario: %s", needle, logs.String())
		}
	}
}

// TestTL2681IdleSentinelFallsBackToAutopilotLocal is acceptance 2 end to end:
// an unattended delegate whose sentinel has NO answer surface must not
// forward — the local autopilot rules decide (the human tier refuses), the
// stub is never asked.
func TestTL2681IdleSentinelFallsBackToAutopilotLocal(t *testing.T) {
	enableCascadeApproval(t)
	stub := &cascadeStubAsker{answers: []event.AskAnswer{{QuestionID: "approval-use_capability", Selected: []string{"Allow"}}}}
	sink := &noticeSink{}
	c := New(Options{
		Sink: sink, SessionDir: t.TempDir(), ApprovalTimeout: 2 * time.Second,
		Autopilot: true, AutopilotMaxRuntime: time.Minute,
		AutopilotApprovalGrace: time.Millisecond, ApprovalTier: ApprovalTierHuman,
		// tl2681: the explicit ask rule keeps the write out of the auto drain,
		// so the unattended posture's tier machinery (here: the human tier's
		// fail-closed refusal) is what actually decides the local fallback.
		Policy: permission.New("ask", nil, []string{"use_capability"}, nil),
	})
	c.SetToolApprovalMode(ToolApprovalAuto)
	wireCascadeStub(c, stub)
	ctx := delegatedApprovalContext(context.Background(), c, "src-contact")
	// 哨兵空闲：宿主读到的是活 source（Liveness）但没有挂载的应答面。
	// delegatedApprovalContext 会重设 capability（全声明活面），必须先于本
	// 覆盖执行。
	idle := cascadeStubSource()
	idle.LiveResponder = false
	c.onCascadeSourceCapability = func(string) *CascadeSource { return idle }

	allow, _, _, err := c.requestApproval(ctx, "use_capability", "session_hub collaboration session", nil)
	if err != nil || allow {
		t.Fatalf("idle sentinel: err=%v allow=%v", err, allow)
	}
	if stub.calls.Load() != 0 {
		t.Fatalf("the idle sentinel was asked %d times; the approval must stay local", stub.calls.Load())
	}
	// 本地按 autopilot 规则处理：human tier 在 grace 到期后拒绝（fail-closed），
	// 且留下可审计的 autopilot notice。
	var refusal string
	sink.mu.Lock()
	for _, ev := range sink.events {
		if strings.Contains(ev.Text, "approval tier requires a human") {
			refusal = ev.Text
		}
	}
	sink.mu.Unlock()
	if refusal == "" {
		t.Fatalf("no autopilot-tier refusal audited: %+v", sink.events)
	}
}

// TestTL2681ApprovalWaitOwnLane pins the approval lane's wait bound (改动 2):
// the forwarded approval times out on DefaultCascadeApprovalWait (60s) — not
// on the ask lane's 10-minute DefaultCascadeAskWait — with option and env
// overrides, while the ask lane keeps its own resolution.
func TestTL2681ApprovalWaitOwnLane(t *testing.T) {
	enableCascadeApproval(t)
	t.Run("defaults: 60s, independent of the ask lane", func(t *testing.T) {
		if DefaultCascadeApprovalWait != 60*time.Second {
			t.Fatalf("DefaultCascadeApprovalWait = %s, want 60s", DefaultCascadeApprovalWait)
		}
		if got := cascadeApprovalWaitFor(0); got != DefaultCascadeApprovalWait {
			t.Fatalf("cascadeApprovalWaitFor(0) = %s", got)
		}
	})
	t.Run("env override", func(t *testing.T) {
		t.Setenv(CascadeApprovalWaitEnv, "7")
		if got := cascadeApprovalWaitFor(0); got != 7*time.Second {
			t.Fatalf("env override ignored: %s", got)
		}
		if got := cascadeApprovalWaitFor(3 * time.Second); got != 3*time.Second {
			t.Fatalf("explicit option must beat the env: %s", got)
		}
	})
	t.Run("the hop's deadline carries the approval wait", func(t *testing.T) {
		stub := &deadlineCaptureAsker{}
		c := cascadeAskFixture(t, nil)
		t.Cleanup(c.Close)
		c.onCascadeDelegate = func(string) (agent.Asker, string, bool) { return stub, "src-contact", true }
		c.cascadeAskWait = 10 * time.Minute // the ask lane's value must NOT leak into the approval hop
		ctx := delegatedApprovalContext(context.Background(), c, "src-contact")
		if _, _, err := c.askApprovalSource(ctx, "use_capability", "session_hub", "", nil); err != nil {
			t.Fatalf("hop failed: %v", err)
		}
		if stub.wait != DefaultCascadeApprovalWait {
			t.Fatalf("approval hop waited %s, want the approval lane's %s (ask lane set to 10m and must be ignored)", stub.wait, DefaultCascadeApprovalWait)
		}
	})
}

// deadlineCaptureAsker records the bounded wait the hop handed it, then
// answers Allow — the assertion target of the wait-own-lane cell.
type deadlineCaptureAsker struct {
	wait time.Duration
}

func (d *deadlineCaptureAsker) Ask(ctx context.Context, q []event.AskQuestion) ([]event.AskAnswer, error) {
	if dl, ok := ctx.Deadline(); ok {
		d.wait = time.Until(dl).Round(time.Second)
	}
	return []event.AskAnswer{{QuestionID: q[0].ID, Selected: []string{"Allow"}}}, nil
}
