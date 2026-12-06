package main

import (
	"strings"
	"sync"

	"reasonix/internal/agent"
)





// takeoverPromptTimeout bounds one desktop prompt. It aligns with the 539
// T2 window (SessionTakeoverYieldWindow): the user can watch the notice at
// leisure because accepting no longer interrupts the running turn. Serve's
// takeover poll waits the same window for the yield.
var takeoverPromptTimeout = agent.SessionTakeoverYieldWindow

// takeoverPromptTimeoutForTest lets tests shrink the blocking window.
var takeoverPromptTimeoutForTest = takeoverPromptTimeout

// takeoverDecisionReq is one pending remote-takeover prompt handed to the
// App-owned sink (task 36 Phase 1). Reply receives the user's verdict.
// VetoWindowMs (tl1854 R3) carries the gate's veto window so the frontend
// countdown matches the Go deadline exactly — the deadline means ALLOW now,
// so the dialog's auto-resolution must never race the gate as a rejection.
type takeoverDecisionReq struct {
	Marker       string
	Path         string
	From         string
	VetoWindowMs int
	Reply        chan bool
}

var (
	takeoverBridgeMu   sync.Mutex
	takeoverPromptSink func(req takeoverDecisionReq)
	takeoverPending    = map[string]chan bool{}
)

// RegisterTakeoverPromptSink installs the App-owned emitter. Call once at
// startup; a nil sink keeps the historical immediate-yield fallback for
// headless/test processes.
func RegisterTakeoverPromptSink(fn func(req takeoverDecisionReq)) {
	takeoverBridgeMu.Lock()
	takeoverPromptSink = fn
	takeoverBridgeMu.Unlock()
}

// SubmitTakeoverDecision answers a pending request from the frontend. It
// returns false when no request is waiting (stale dialog, double click).
func SubmitTakeoverDecision(marker string, accept bool) bool {
	takeoverBridgeMu.Lock()
	reply, ok := takeoverPending[marker]
	delete(takeoverPending, marker)
	takeoverBridgeMu.Unlock()
	if !ok {
		return false
	}
	select {
	case reply <- accept:
	default:
	}
	return true
}

func registerTakeoverPending(marker string) chan bool {
	takeoverBridgeMu.Lock()
	defer takeoverBridgeMu.Unlock()
	reply := make(chan bool, 1)
	takeoverPending[marker] = reply
	return reply
}

func unregisterTakeoverPending(marker string) {
	takeoverBridgeMu.Lock()
	delete(takeoverPending, marker)
	takeoverBridgeMu.Unlock()
}

// yieldSessionLeaseToTakeover was the interrupt-style handoff (cancel the
// turn, wait ≤3s, release immediately). Task 539 replaced it with the
// yielding state machine in session_yielding.go: the lease is kept until the
// turn finishes, then released with a handoff reservation — see
// beginSessionYieldToTakeover.



// remoteHeldSessions mirrors serve's SESSION-scope device lease into this
// process (tl1854 R5/S5, narrowing task 36's device-level flag): each entry
// is a canonical session path a remote device currently holds write
// authority for. Runtime-only state — never persisted; enforcement itself is
// serve's session-scoped submit rejection, this map only drives UI state.
// The old global remoteDeviceReadOnly flag (and its RemoteDeviceReadOnly
// accessor) died here: it had no consumer left and its all-app read-only
// effect contradicts the session-level semantics (a takeover must leave the
// desktop's other sessions untouched).
var (
	remoteHeldSessionsMu sync.Mutex
	remoteHeldSessions   = map[string]bool{}
)

// RemoteDeviceHoldsSession reports whether a remote device currently holds
// the named session's write authority (runtime-only UI state).
func RemoteDeviceHoldsSession(session string) bool {
	session = strings.TrimSpace(session)
	if session == "" {
		return false
	}
	remoteHeldSessionsMu.Lock()
	defer remoteHeldSessionsMu.Unlock()
	return remoteHeldSessions[agent.CanonicalSessionPath(session)]
}






