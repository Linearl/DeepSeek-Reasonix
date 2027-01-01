package control

import "strings"

// AskState is one ask's lifecycle position (issue #150 / tl995 994 方案三).
// 提出→等待→(回答|取消|超时), with 重路由 (forwarded) as the in-flight hop
// position. Every transition goes through askMachine.apply — the table there
// is the single source of truth this issue asks for.
type AskState string

const (
	// AskStateProposed 提出: entered, no decision surface live yet (queued
	// behind another prompt, routing, or a delegate lookup in progress).
	AskStateProposed AskState = "proposed"
	// AskStateWaiting 等待: the panel was emitted and a verdict is awaited.
	AskStateWaiting AskState = "waiting"
	// AskStateForwarded 重路由: rerouted to the cascade delegate; the
	// bounded hop is in flight and no local panel exists.
	AskStateForwarded AskState = "forwarded"
	// AskStateAnswered 回答: an answering party (human / cascade delegate)
	// adopted answers. Terminal.
	AskStateAnswered AskState = "answered"
	// AskStateCancelled 取消: the wait was abandoned unanswered (turn/ctx
	// cancellation, surface invalidate). Terminal.
	AskStateCancelled AskState = "cancelled"
	// AskStateTimedOut 超时: a wait regime issued its policy verdict —
	// 806 auto-decide, 477 refusal, 109 stop, or the 1062 zero-wait
	// backstop (decider disambiguates). Terminal.
	AskStateTimedOut AskState = "timed_out"
)

// askEventKind names one lifecycle event in the transition matrix.
type askEventKind string

const (
	askEvEmit              askEventKind = "emit"
	askEvAnswer            askEventKind = "answer"
	askEvPolicyTimeout     askEventKind = "policy_timeout"
	askEvCancel            askEventKind = "cancel"
	askEvRerouteForward    askEventKind = "reroute_forward"
	askEvRerouteFallback   askEventKind = "reroute_fallback"
	askEvRerouteFollow     askEventKind = "reroute_follow"
	askEvRerouteInvalidate askEventKind = "reroute_invalidate"
)

// askMove is one legal cell of the lifecycle matrix. to == "" means the
// event is refused in that state (state unchanged, verdict untouched).
type askMove struct {
	from AskState
	kind askEventKind
	to   AskState
}

// askMoves is THE transition matrix: every (state, event) cell the machine
// accepts. Absent cells are refused — the matrix test pins both halves.
var askMoves = []askMove{
	{AskStateProposed, askEvEmit, AskStateWaiting},
	{AskStateProposed, askEvAnswer, AskStateAnswered},
	{AskStateProposed, askEvPolicyTimeout, AskStateTimedOut},
	{AskStateProposed, askEvCancel, AskStateCancelled},
	{AskStateProposed, askEvRerouteForward, AskStateForwarded},
	{AskStateProposed, askEvRerouteFollow, AskStateProposed},
	{AskStateProposed, askEvRerouteInvalidate, AskStateCancelled},

	{AskStateWaiting, askEvAnswer, AskStateAnswered},
	{AskStateWaiting, askEvPolicyTimeout, AskStateTimedOut},
	{AskStateWaiting, askEvCancel, AskStateCancelled},
	{AskStateWaiting, askEvRerouteFollow, AskStateWaiting},
	{AskStateWaiting, askEvRerouteInvalidate, AskStateCancelled},

	{AskStateForwarded, askEvAnswer, AskStateAnswered},
	{AskStateForwarded, askEvCancel, AskStateCancelled},
	{AskStateForwarded, askEvRerouteFallback, AskStateProposed},
	{AskStateForwarded, askEvRerouteFollow, AskStateForwarded},
	{AskStateForwarded, askEvRerouteInvalidate, AskStateCancelled},
}

// askStateForDecider maps the decidedBy vocabulary onto the terminal state —
// the second half of the single source: a decider may only settle the state
// its class owns (human/cascade → answered, clock policies → timedOut,
// cancellation → cancelled).
func askStateForDecider(decider string) AskState {
	switch {
	case decider == AskDeciderHuman || strings.HasPrefix(decider, AskDeciderCascadePrefix):
		return AskStateAnswered
	case decider == AskDeciderCancelled:
		return AskStateCancelled
	case decider == AskDeciderAutopilotAutoDecide,
		decider == AskDeciderAutopilotTimeoutRefusal,
		decider == AskDeciderAutopilotTimeoutStop,
		decider == AskDeciderHeartbeatRefusal:
		return AskStateTimedOut
	}
	return ""
}

// askOutcomeForDecider derives the default decision-ledger outcome for a
// decider. The answer family overrides it ("dismissed" when no selection was
// adopted); policy/cancellation families always use these.
func askOutcomeForDecider(decider string) string {
	switch {
	case decider == AskDeciderHuman || strings.HasPrefix(decider, AskDeciderCascadePrefix):
		return "answered"
	case decider == AskDeciderAutopilotAutoDecide:
		return "auto_answered"
	case decider == AskDeciderAutopilotTimeoutRefusal:
		return "timeout_refused"
	case decider == AskDeciderAutopilotTimeoutStop:
		return "timeout_stopped"
	case decider == AskDeciderHeartbeatRefusal:
		return "refused"
	case decider == AskDeciderCancelled:
		return askUnansweredOutcome
	}
	return ""
}

// askTimerTier names which wait regime the surface runs under. It absorbs the
// window.askTimers derivation (tl2644) so the tier is machine state instead of
// loose bools in the two wait loops.
type askTimerTier int

const (
	askTierNone askTimerTier = iota
	askTierReversible
	askTierHighRisk
)

func (t askTimerTier) String() string {
	switch t {
	case askTierReversible:
		return "reversible"
	case askTierHighRisk:
		return "highRisk"
	}
	return "attended"
}

// askVerdict is the terminal record of one ask: which state ended it, who
// decided, and the receipt-vocabulary outcome. One lifetime group.
type askVerdict struct {
	state   AskState
	decider string
	outcome string
}

// askTimerPosture is the wait-regime group: tier plus the panel-presence
// bookkeeping the timers derive from (tl1408/844/806/2644).
type askTimerPosture struct {
	tier        askTimerTier
	attended    bool // 806 要素① / tl2644 revoke: no clock runs
	held        bool // 849 takeover held (tl1408): window parked
	hoverResets int  // 844 budget accounting (bounded by the hover deadline)
}

// askMailBook is the tl2081 mail correlation group.
type askMailBook struct {
	id        string
	initiated bool
}

// askMachine is one ask's lifecycle state — the single source of truth
// (issue #150). Single-writer: the Ask() goroutine owns it; published reads
// (GC timer samples) go through askTimerWatch, not this type. Grouped by
// lifetime (verdict / timer / mail), never loose scalars.
type askMachine struct {
	verdict askVerdict
	timer   askTimerPosture
	mail    askMailBook
}

func newAskMachine() askMachine {
	return askMachine{verdict: askVerdict{state: AskStateProposed, decider: AskDeciderCancelled}}
}

// apply runs one lifecycle event through the matrix. It reports whether the
// cell was legal; terminal adoptions also record decider and outcome. An
// empty outcome is derived from the decider (policy/cancel families).
func (m *askMachine) apply(kind askEventKind, decider, outcome string) (AskState, bool) {
	to, ok := m.cell(m.verdict.state, kind)
	if !ok {
		return m.verdict.state, false
	}
	if isTerminalAskState(to) {
		if want := askStateForDecider(decider); want != to {
			return m.verdict.state, false
		}
		if outcome == "" {
			outcome = askOutcomeForDecider(decider)
		}
	}
	m.verdict.state = to
	if isTerminalAskState(to) {
		m.verdict.decider = decider
		m.verdict.outcome = outcome
	}
	return m.verdict.state, true
}

func (m *askMachine) cell(from AskState, kind askEventKind) (AskState, bool) {
	for _, mv := range askMoves {
		if mv.from == from && mv.kind == kind {
			return mv.to, true
		}
	}
	return from, false
}

func isTerminalAskState(s AskState) bool {
	return s == AskStateAnswered || s == AskStateCancelled || s == AskStateTimedOut
}

// noteTimers absorbs one window.askTimers derivation into the posture and
// returns the auto-decide wait for the emit payload. Called once at entry and
// once after the prompt-lock wait (the window may have been revoked in
// between) — both reads land here so the loops never own the tier.
func (m *askMachine) noteTimers(window autopilotWindow, reversibleAsk, explicitGrant bool) int64 {
	reversible, highRisk, autoDecideWaitMs := window.askTimers(reversibleAsk, explicitGrant)
	switch {
	case reversible:
		m.timer.tier = askTierReversible
	case highRisk:
		m.timer.tier = askTierHighRisk
	default:
		m.timer.tier = askTierNone
	}
	return autoDecideWaitMs
}

// noteInteraction stops the clock for a touched panel (806 要素①).
func (m *askMachine) noteInteraction() {
	m.timer.attended = true
	m.timer.tier = askTierNone
}

// noteWindowRevoked parks the clock after a revoked autopilot window
// (tl2644): the ask falls back to the attended wait, never auto-decides.
func (m *askMachine) noteWindowRevoked() {
	m.timer.attended = true
	m.timer.tier = askTierNone
}

// noteHover counts one hover reset (844) and reports the running total.
func (m *askMachine) noteHover() int {
	m.timer.hoverResets++
	return m.timer.hoverResets
}

// noteTakeover records the 849/1408 takeover hold (true) or release (false).
func (m *askMachine) noteTakeover(held bool) {
	m.timer.held = held
}

// noteMail records the tl2081 initiated correlation (idempotent).
func (m *askMachine) noteMail(id string) {
	if !m.mail.initiated {
		m.mail.initiated = true
		m.mail.id = id
	}
}

func (m *askMachine) state() AskState    { return m.verdict.state }
func (m *askMachine) decider() string    { return m.verdict.decider }
func (m *askMachine) outcome() string    { return m.verdict.outcome }
func (m *askMachine) tier() askTimerTier { return m.timer.tier }

// Verdict exposes the terminal record for a future transcript persister
// (sister #152 / tl2498 consumes this shape; this issue only supplies it).
func (m *askMachine) Verdict() (AskState, string, string) {
	return m.verdict.state, m.verdict.decider, m.verdict.outcome
}
