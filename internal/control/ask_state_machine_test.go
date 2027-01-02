package control

import "testing"

// tl995 状态机钉：全态迁移矩阵逐格钉（issue #150 验收①）。期望表在测试内
// 独立写出，生产表 askMoves 任一格增删改 → 本表对应格红；终态不可变与
// decider 族校验另钉。取消/超时/重路由各态全覆盖。

type askMatrixCell struct {
	from    AskState
	kind    askEventKind
	decider string
	outcome string
	want    AskState
	adopted bool
}

func askMatrixCells() []askMatrixCell {
	const cancelled = AskDeciderCancelled
	return []askMatrixCell{
		// proposed 提出
		{AskStateProposed, askEvEmit, "", "", AskStateWaiting, true},
		{AskStateProposed, askEvAnswer, AskDeciderHuman, "answered", AskStateAnswered, true},
		{AskStateProposed, askEvAnswer, AskDeciderHuman, "dismissed", AskStateAnswered, true},
		{AskStateProposed, askEvPolicyTimeout, AskDeciderHeartbeatRefusal, "", AskStateTimedOut, true},
		{AskStateProposed, askEvCancel, cancelled, "", AskStateCancelled, true},
		{AskStateProposed, askEvRerouteForward, "", "", AskStateForwarded, true},
		{AskStateProposed, askEvRerouteFallback, "", "", AskStateProposed, false},
		{AskStateProposed, askEvRerouteFollow, "", "", AskStateProposed, true},
		{AskStateProposed, askEvRerouteInvalidate, cancelled, "", AskStateCancelled, true},

		// waiting 等待
		{AskStateWaiting, askEvEmit, "", "", AskStateWaiting, false},
		{AskStateWaiting, askEvAnswer, AskDeciderHuman, "answered", AskStateAnswered, true},
		{AskStateWaiting, askEvAnswer, AskDeciderCascadePrefix + "src-contact", "answered", AskStateAnswered, true},
		{AskStateWaiting, askEvPolicyTimeout, AskDeciderAutopilotAutoDecide, "", AskStateTimedOut, true},
		{AskStateWaiting, askEvPolicyTimeout, AskDeciderAutopilotTimeoutRefusal, "", AskStateTimedOut, true},
		{AskStateWaiting, askEvPolicyTimeout, AskDeciderAutopilotTimeoutStop, "", AskStateTimedOut, true},
		{AskStateWaiting, askEvCancel, cancelled, "", AskStateCancelled, true},
		{AskStateWaiting, askEvRerouteForward, "", "", AskStateWaiting, false},
		{AskStateWaiting, askEvRerouteFallback, "", "", AskStateWaiting, false},
		{AskStateWaiting, askEvRerouteFollow, "", "", AskStateWaiting, true},
		{AskStateWaiting, askEvRerouteInvalidate, cancelled, "", AskStateCancelled, true},

		// forwarded 重路由（级联在途）
		{AskStateForwarded, askEvEmit, "", "", AskStateForwarded, false},
		{AskStateForwarded, askEvAnswer, AskDeciderCascadePrefix + "src-contact", "answered", AskStateAnswered, true},
		{AskStateForwarded, askEvPolicyTimeout, AskDeciderAutopilotTimeoutRefusal, "", AskStateForwarded, false},
		{AskStateForwarded, askEvCancel, cancelled, "", AskStateCancelled, true},
		{AskStateForwarded, askEvRerouteForward, "", "", AskStateForwarded, false},
		{AskStateForwarded, askEvRerouteFallback, "", "", AskStateProposed, true},
		{AskStateForwarded, askEvRerouteFollow, "", "", AskStateForwarded, true},
		{AskStateForwarded, askEvRerouteInvalidate, cancelled, "", AskStateCancelled, true},
	}
}

func TestAskStateTransitionMatrix(t *testing.T) {
	for _, tc := range askMatrixCells() {
		t.Run(string(tc.from)+"/"+string(tc.kind)+"/"+tc.decider+"/"+tc.outcome, func(t *testing.T) {
			m := askMachineAt(t, tc.from)
			got, adopted := m.apply(tc.kind, tc.decider, tc.outcome)
			if adopted != tc.adopted || got != tc.want {
				t.Fatalf("apply(%s) from %s = (%s, %v), want (%s, %v)", tc.kind, tc.from, got, adopted, tc.want, tc.adopted)
			}
			if tc.adopted && isTerminalAskState(tc.want) {
				state, decider, outcome := m.Verdict()
				if state != tc.want || decider != tc.decider {
					t.Fatalf("verdict = (%s, %s), want (%s, %s)", state, decider, tc.want, tc.decider)
				}
				wantOutcome := tc.outcome
				if wantOutcome == "" {
					wantOutcome = askOutcomeForDecider(tc.decider)
				}
				if outcome != wantOutcome {
					t.Fatalf("outcome = %q, want %q", outcome, wantOutcome)
				}
			}
		})
	}
}

// askMachineAt builds a machine in the requested state via legal cells.
func askMachineAt(t *testing.T, state AskState) askMachine {
	t.Helper()
	m := newAskMachine()
	switch state {
	case AskStateProposed:
	case AskStateWaiting:
		mustApply(t, &m, askEvEmit, "", "")
	case AskStateForwarded:
		mustApply(t, &m, askEvRerouteForward, "", "")
	case AskStateAnswered:
		mustApply(t, &m, askEvEmit, "", "")
		mustApply(t, &m, askEvAnswer, AskDeciderHuman, "answered")
	case AskStateCancelled:
		mustApply(t, &m, askEvCancel, AskDeciderCancelled, "")
	case AskStateTimedOut:
		mustApply(t, &m, askEvEmit, "", "")
		mustApply(t, &m, askEvPolicyTimeout, AskDeciderAutopilotTimeoutStop, "")
	}
	if got := m.state(); got != state {
		t.Fatalf("machineAt(%s) = %s", state, got)
	}
	return m
}

func mustApply(t *testing.T, m *askMachine, kind askEventKind, decider, outcome string) {
	t.Helper()
	if _, ok := m.apply(kind, decider, outcome); !ok {
		t.Fatalf("setup apply(%s) from %s refused", kind, m.state())
	}
}

// 终态不可变：answered/cancelled/timedOut 后任何事件不得改写状态或裁决。
func TestAskStateTerminalImmutability(t *testing.T) {
	for _, state := range []AskState{AskStateAnswered, AskStateCancelled, AskStateTimedOut} {
		base := askMachineAt(t, state)
		wantState, wantDecider, wantOutcome := base.Verdict()
		for _, ev := range []askEventKind{
			askEvEmit, askEvAnswer, askEvPolicyTimeout, askEvCancel,
			askEvRerouteForward, askEvRerouteFallback, askEvRerouteFollow, askEvRerouteInvalidate,
		} {
			m := base
			got, adopted := m.apply(ev, AskDeciderHuman, "answered")
			if adopted {
				t.Fatalf("terminal %s adopted %s", state, ev)
			}
			if s, d, o := m.Verdict(); got != wantState || s != wantState || d != wantDecider || o != wantOutcome {
				t.Fatalf("terminal %s rewrote verdict via %s: (%s,%s,%s)", state, ev, s, d, o)
			}
		}
	}
}

// decider 族校验：终态迁移只接受自己族的裁决者，跨族拒绝且状态不动。
func TestAskStateDeciderFamilyFence(t *testing.T) {
	for _, tc := range []struct {
		kind    askEventKind
		decider string
	}{
		{askEvAnswer, AskDeciderCancelled},
		{askEvAnswer, AskDeciderAutopilotAutoDecide},
		{askEvPolicyTimeout, AskDeciderHuman},
		{askEvPolicyTimeout, AskDeciderCancelled},
		{askEvCancel, AskDeciderHuman},
		{askEvRerouteInvalidate, AskDeciderHuman},
	} {
		m := askMachineAt(t, AskStateWaiting)
		got, adopted := m.apply(tc.kind, tc.decider, "")
		if adopted || got != AskStateWaiting {
			t.Fatalf("apply(%s, %s) = (%s, %v), want refused from waiting", tc.kind, tc.decider, got, adopted)
		}
		if d := m.decider(); d != AskDeciderCancelled {
			t.Fatalf("decider rewritten to %q by refused cell", d)
		}
	}
}

// 空 decider 不得进入终态（裁决者必须记录，task 320 d）。
func TestAskStateTerminalRequiresDecider(t *testing.T) {
	for _, ev := range []askEventKind{askEvAnswer, askEvPolicyTimeout, askEvCancel, askEvRerouteInvalidate} {
		m := askMachineAt(t, AskStateWaiting)
		if got, adopted := m.apply(ev, "", ""); adopted || got != AskStateWaiting {
			t.Fatalf("apply(%s, empty decider) = (%s, %v), want refused", ev, got, adopted)
		}
	}
}

// window.askTimers 吸收：tier 由 noteTimers 定格，806 交互/2644 吊销转
// attended，849 接管与 844 hover 计数入 posture。
func TestAskMachineAbsorbsTimerPosture(t *testing.T) {
	m := newAskMachine()
	for _, tc := range []struct {
		name              string
		reversible, grant bool
		revoked           bool
		want              askTimerTier
	}{
		{"reversible", true, false, false, askTierReversible},
		{"highRisk", false, false, false, askTierHighRisk},
		{"grant exempts reversible", true, true, false, askTierNone},
		{"revoked window", false, false, true, askTierNone},
	} {
		ch := make(chan struct{})
		w := autopilotWindow{revoked: ch}
		if tc.revoked {
			close(ch)
		}
		m.noteTimers(w, tc.reversible, tc.grant)
		if m.tier() != tc.want {
			t.Fatalf("%s: tier = %s, want %s", tc.name, m.tier(), tc.want)
		}
	}
	m.noteInteraction()
	if m.tier() != askTierNone || !m.timer.attended {
		t.Fatal("interaction must stop the clock")
	}
	ch := make(chan struct{})
	m.noteTimers(autopilotWindow{revoked: ch}, false, false)
	m.noteWindowRevoked()
	if m.tier() != askTierNone || !m.timer.attended {
		t.Fatal("revoked window must not keep a timer tier")
	}
	m.noteTimers(autopilotWindow{revoked: make(chan struct{})}, true, false)
	m.noteTakeover(true)
	if !m.timer.held {
		t.Fatal("takeover hold not recorded")
	}
	m.noteTakeover(false)
	if m.timer.held {
		t.Fatal("takeover release not recorded")
	}
	if n := m.noteHover(); n != 1 {
		t.Fatalf("hoverResets = %d, want 1", n)
	}
	if m.tier() != askTierReversible {
		t.Fatalf("hover must not change the tier, got %s", m.tier())
	}
}

// tl2081 收编：mail 关联只记一次，重复 surface 幂等。
func TestAskMachineMailBookIdempotent(t *testing.T) {
	m := newAskMachine()
	m.noteMail("mail_1")
	m.noteMail("mail_2")
	if m.mail.id != "mail_1" || !m.mail.initiated {
		t.Fatalf("mail book = %+v, want mail_1 once", m.mail)
	}
}
