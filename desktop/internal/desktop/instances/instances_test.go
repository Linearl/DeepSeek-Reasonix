package instances

// Task 1259 layer 2 tests: the pre-switch instance sweep. Pure-rule tests
// live here; the real-process end-to-end scenario (two spawned instances +
// switch + prune) lives in version_switch_scenario_test.go.

import (
	"strings"
	"testing"

	"reasonix/internal/installlayout"
)

func TestFilterOtherInstances(t *testing.T) {
	procs := []installlayout.OccupiedProcess{
		{PID: 111, Version: "v1.37.0"},
		{PID: 222, Version: "v1.38.0"},
		{PID: 333, Version: "v1.38.3-20261029-0900"},
		{PID: 444, Version: "v1.38.1"},
	}
	got := filterOtherInstances(procs, 222 /*self*/, "v1.38.1" /*running*/, "v1.38.3-20261029-0900" /*target*/)
	var out []string
	for _, p := range got {
		out = append(out, p.Version)
	}
	// Self (222) excluded, own running tree (444) excluded, target version
	// (333) excluded — the switch leaves the target current. Oldest first.
	if strings.Join(out, ",") != "v1.37.0" {
		t.Fatalf("filterOtherInstances = %v want only v1.37.0", out)
	}

	// With no running-tree exemption (flat caller), only self and target go.
	got = filterOtherInstances(procs, 222, "", "v1.38.3-20261029-0900")
	out = out[:0]
	for _, p := range got {
		out = append(out, p.Version)
	}
	if strings.Join(out, ",") != "v1.37.0,v1.38.1" {
		t.Fatalf("filterOtherInstances (no running tree) = %v want v1.37.0,v1.38.1 (oldest first)", out)
	}
}

func TestSwitchInstancesPromptMessage(t *testing.T) {
	others := []installlayout.OccupiedProcess{
		{PID: 62960, Version: "v1.38.3-20261024-2200"},
		{PID: 71000, Version: "v1.38.3-20261026-1130"},
	}
	msg := switchInstancesPromptMessage(others, "v1.38.3-20261029-0900")
	for _, want := range []string{
		"2 other Reasonix instance(s)",
		"v1.38.3-20261024-2200 (pid 62960)",
		"v1.38.3-20261026-1130 (pid 71000)",
		"Switching to v1.38.3-20261029-0900 leaves them running an old version",
		"graceful close, no force kill",
		"manual close",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("prompt message missing %q:\n%s", want, msg)
		}
	}
}

func TestUnclosedInstancesMessage(t *testing.T) {
	survivors := []installlayout.OccupiedProcess{{PID: 62960, Version: "v1.38.3-20261024-2200"}}
	msg := unclosedInstancesMessage(survivors)
	for _, want := range []string{
		"did not close gracefully",
		"v1.38.3-20261024-2200 (pid 62960)",
		"close them manually",
		"kept from pruning",
	} {
		if !strings.Contains(msg, want) {
			t.Fatalf("unclosed message missing %q:\n%s", want, msg)
		}
	}
}
