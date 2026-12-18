package agent

import (
	"context"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2328 (issue#128): weak models recover from evidence-family rejections only
// when the model-visible message carries a numbered action sequence — issue#128
// shows a model recovering from WRITE_EVIDENCE_MISSING by trial and error
// instead of following the one-clause guidance. These tests lock the step
// block's presence on every reinforced interception surface; reverting any of
// them to a pure-conceptual one-liner fails here (破坏即红).

func requireRecoverySteps(t *testing.T, msg string) {
	t.Helper()
	if !strings.Contains(msg, "recovery steps:") {
		t.Fatalf("message carries no step-form recovery section (tl2328): %q", msg)
	}
	for _, marker := range []string{"\n1. ", "\n2. ", "\n3. "} {
		if !strings.Contains(msg, marker) {
			t.Fatalf("recovery steps block is missing %q: %q", marker, msg)
		}
	}
}

// WRITE_EVIDENCE_MISSING: an overwrite with no eligible read must carry the
// 1-2-3 sequence naming read_file, the concrete path, and the source_token
// glossary.
func TestEvidenceMissingBlockCarriesRecoverySteps(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", WholeFile: true, Hashes: hashesFor("alpha", "beta"),
	}}
	a, _ := newEvidenceAgent(t, writer, true)

	out, blocked := runEvidenceGate(a, "/w/a.go")
	if !blocked || !out.blocked {
		t.Fatalf("fixture: an overwrite without evidence must be blocked: %+v (blocked=%v)", out, blocked)
	}
	requireRecoverySteps(t, out.output)
	if !strings.Contains(out.output, "call read_file on /w/a.go") {
		t.Fatalf("step 1 must name read_file and the concrete path: %q", out.output)
	}
	if !strings.Contains(out.output, "receipt string") {
		t.Fatalf("source_token must be glossed for weak models: %q", out.output)
	}
}

// WRITE_EVIDENCE_STALE: content that differs from the read-evidence baseline
// must carry the same 1-2-3 sequence.
func TestEvidenceStaleBlockCarriesRecoverySteps(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", WholeFile: true, Hashes: hashesFor("alpha", "stale"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	ledger.RecordTextObservation(evidence.TextObservation{
		Path: "/w/a.go", StartLine: 1, Snapshot: "ss2:1", LineHashes: hashesFor("alpha", "beta"),
	})

	out, blocked := runEvidenceGate(a, "/w/a.go")
	if !blocked || !out.blocked {
		t.Fatalf("fixture: a stale overwrite must be blocked: %+v (blocked=%v)", out, blocked)
	}
	requireRecoverySteps(t, out.output)
}

// Undeclared writer (blockUndeclaredWriter): the opaque-writer rejection is a
// WRITE_EVIDENCE_MISSING face and must carry steps too.
func TestUndeclaredWriterBlockCarriesRecoverySteps(t *testing.T) {
	reg := tool.NewRegistry()
	reg.Add(evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", WholeFile: true, Hashes: hashesFor("alpha"),
	}})
	reg.Add(undeclaredWriter{name: "bash"})
	a := New(&userInputCaptureProvider{}, reg, NewSession("system"), Options{}, event.Discard)
	a.task.ledger = evidence.NewLedger()

	if out, blocked := runEvidenceGate(a, "/w/a.go"); !blocked {
		t.Fatalf("fixture: the declarer must be blocked first: %+v", out)
	}
	plan := &toolCallPlan{call: provider.ToolCall{Name: "bash", Arguments: `{"command":"echo x > /w/a.go"}`}}
	out, blocked := a.applyEvidenceGates(context.Background(), plan)
	if !blocked {
		t.Fatalf("fixture: expected the undeclared writer to be blocked: %+v", out)
	}
	requireRecoverySteps(t, out.output)
}

// Batch barrier (mutation barrier cause): the skipped-because message must
// carry steps in every variant, including the nil-cause fallback.
func TestMutationBarrierMessageCarriesRecoverySteps(t *testing.T) {
	requireRecoverySteps(t, (&mutationBarrierCause{reason: "workspace content write", blockingPhase: "failed"}).message())
	requireRecoverySteps(t, (&mutationBarrierCause{reason: "workspace content write", blockingPhase: "blocked"}).message())
	requireRecoverySteps(t, (&mutationBarrierCause{}).message())
	var nilCause *mutationBarrierCause
	requireRecoverySteps(t, nilCause.message())
}
