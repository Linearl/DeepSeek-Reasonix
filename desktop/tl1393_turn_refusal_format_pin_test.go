package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl1393: the frontend degrade chain classifies running-turn refusals by these
// exact message forms (desktop/frontend/src/lib/controllerNotices.ts
// isTurnAlreadyRunningRejection / isNotActiveTurnRejection). The forms are
// load-bearing contract, not prose: a rewording silently breaks the takeover
// and the user's message bounces with the raw Go error again. This pin turns
// any drift (or a NEW unclassified rejection site) red on the Go side first;
// extend the FE predicates AND the FE mocks together when the forms change.

const tl1393NotActiveTurnFormat = `turn %q is not the active turn for tab %q`

func TestTL1393TurnRefusalFormsStayPinned(t *testing.T) {
	// ErrTurnRunning — the admission-raced form the 461-P6 degrade gate takes
	// over ("turn already running").
	controllerSrc, err := os.ReadFile(filepath.Join("..", "internal", "control", "controller.go"))
	if err != nil {
		t.Fatalf("read controller.go: %v", err)
	}
	if !strings.Contains(string(controllerSrc), `errors.New("turn already running")`) {
		t.Fatalf("internal/control/controller.go no longer defines ErrTurnRunning as %q; update the FE predicate isTurnAlreadyRunningRejection and the tl1393/tl1303 FE mocks together", "turn already running")
	}

	// Five exact-turn rejection sites, separate from ErrTurnRunning above:
	//   turn_runtime_api.go: validatePromptIdentity, AnswerPromptForTab
	//   inbox_app.go: EnqueueInboxSteerForTurn, SteerInboxItemForTurn,
	//   EnqueueInboxSteerForTurnWithInvocations (added in tl2485).
	// Check each file separately so changes across files cannot cancel out.
	for _, tc := range []struct {
		name string
		want int
	}{
		{"turn_runtime_api.go", 2},
		{"inbox_app.go", 3},
	} {
		src, err := os.ReadFile(tc.name)
		if err != nil {
			t.Fatalf("read %s: %v", tc.name, err)
		}
		if got := strings.Count(string(src), tl1393NotActiveTurnFormat); got != tc.want {
			t.Fatalf("%s emits %q %d times, want exactly %d. Review isNotActiveTurnRejection and the tl1393/tl2485 FE mocks", tc.name, tl1393NotActiveTurnFormat, got, tc.want)
		}
	}
}
