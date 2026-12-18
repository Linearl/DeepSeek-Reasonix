package tool

import (
	"strings"
	"testing"
)

func TestStepRecoveryNumbersSteps(t *testing.T) {
	got := StepRecovery("read the file", "rebuild the call", "resend")
	want := "recovery steps:\n1. read the file\n2. rebuild the call\n3. resend"
	if got != want {
		t.Fatalf("StepRecovery = %q, want %q", got, want)
	}
}

func TestRereadRecoveryStepsNamesReadFileAndPath(t *testing.T) {
	got := RereadRecoverySteps("/w/a.go")
	for _, want := range []string{
		"recovery steps:",
		"\n1. call read_file on /w/a.go",
		"\n2. rebuild the call from what that read_file returned",
		"\n3. re-send the corrected call",
		"receipt string the host prints at the end of every read_file result",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("RereadRecoverySteps is missing %q: %q", want, got)
		}
	}
}
