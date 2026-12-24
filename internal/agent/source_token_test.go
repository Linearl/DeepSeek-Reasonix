package agent

import (
	"context"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func sourceTokenGate(a *Agent, path, token string) evidenceCheck {
	call := provider.ToolCall{Name: "write_file", Arguments: `{"path":"` + path + `","source_token":"` + token + `"}`}
	writer, _ := a.svc.tools.Get("write_file")
	return a.checkOperationEvidence(context.Background(), call, writer, a.task.ledger.ObservationBoundary())
}

func recordTokenObservation(ledger *evidence.Ledger, token, path, snapshot string, lines ...string) {
	ledger.RecordTextObservation(evidence.TextObservation{
		Path: path, StartLine: 1, Snapshot: snapshot, LineHashes: hashesFor(lines...), Token: token,
	})
}

func TestSourceTokenProvesTheVersionBeingReplaced(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordTokenObservation(ledger, "r_read1", "/w/a.go", "ss1", "alpha", "beta")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); !check.Satisfied {
		t.Fatalf("a token covering the exact current content was rejected: %+v", check)
	}
}

func TestSourceTokenFromAnotherVersionIsRejectedOnce(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss2", WholeFile: true, Hashes: hashesFor("alpha", "changed"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordTokenObservation(ledger, "r_read1", "/w/a.go", "ss1", "alpha", "beta")

	check := sourceTokenGate(a, "/w/a.go", "r_read1")
	if check.Satisfied {
		t.Fatal("a stale token must not authorize overwriting newer content")
	}
	if check.Reason != "stale_or_partial_evidence" {
		t.Fatalf("reason = %q, want stale_or_partial_evidence", check.Reason)
	}
	if check.Recovery == "" {
		t.Fatal("a stale token must name the concrete recovery, not invite another attempt")
	}
}

func TestSourceTokenForAnotherFileProvesNothing(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordTokenObservation(ledger, "r_read1", "/w/other.go", "ss1", "alpha", "beta")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); check.Satisfied {
		t.Fatal("a token issued for a different file authorized this write")
	}
}

func TestInventedSourceTokenIsRejected(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordTokenObservation(ledger, "r_read1", "/w/a.go", "ss1", "alpha", "beta")

	check := sourceTokenGate(a, "/w/a.go", "r_made_up")
	if check.Satisfied {
		t.Fatal("a token the host never issued must prove nothing")
	}
	if check.Reason != "source_token_unknown" {
		t.Fatalf("reason = %q, want source_token_unknown", check.Reason)
	}
}

func TestPartialSourceTokenCannotCoverAWholeFileReplace(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta", "gamma"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordTokenObservation(ledger, "r_read1", "/w/a.go", "ss1", "alpha", "beta")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); check.Satisfied {
		t.Fatal("a partial window must not authorize replacing the whole file")
	}
}

func TestSatisfiedSourceTokenBindsToTheOperation(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordTokenObservation(ledger, "r_read1", "/w/a.go", "ss1", "alpha", "beta")
	sourceTokenGate(a, "/w/a.go", "r_read1")

	id := evidence.OperationID("write_file", []byte(`{"path":"/w/a.go","source_token":"r_read1"}`))
	op, ok := a.operations().Get(id)
	if !ok || len(op.SourceTokens) != 1 || op.SourceTokens[0] != "r_read1" {
		t.Fatalf("operation = %+v, want the source token recorded against it", op)
	}
}

func TestFileReadsPublishASourceTokenAndOtherReadsDoNot(t *testing.T) {
	if got := appendReceiptCitation("1→alpha", evidence.Receipt{ID: "r_1", Success: true, Read: true, ToolName: "read_file"}); got != "1→alpha\n[source_token r_1]" {
		t.Fatalf("read_file result = %q, want a source token trailer", got)
	}
	if got := appendReceiptCitation("a done", evidence.Receipt{ID: "r_2", Success: true, Read: true, ToolName: "list_dir"}); got != "a done" {
		t.Fatalf("a read with no versioned window must not carry a token: %q", got)
	}
}

// tl2470: the verification contract requires a sign-off to name the operation
// its receipts belong to, so the citation the model reads must carry that id —
// a contract the host enforces but never exposes made every receipt citation
// fail with VERIFICATION_RECEIPT_MISMATCH and looped real sign-offs.
func TestReceiptCitationCarriesTheOperationID(t *testing.T) {
	got := appendReceiptCitation("ok", evidence.Receipt{ID: "r_ab12cd34", Success: true, ToolName: "bash", Command: "node --test", OperationID: "op_5f6e7d8c"})
	if got != "ok\n[receipt r_ab12cd34 operation op_5f6e7d8c]" {
		t.Fatalf("citation = %q, want the operation id beside the receipt id", got)
	}
	if got := appendReceiptCitation("ok", evidence.Receipt{ID: "r_ab12cd34", Success: true, ToolName: "bash", Command: "node --test"}); got != "ok\n[receipt r_ab12cd34]" {
		t.Fatalf("citation without an operation = %q, want the bare receipt form", got)
	}
}

// tl2418 R2/R3 (A4): a valid-but-partial token rejection must offer the second
// exit — omit source_token — both in the prose recovery and in the
// machine-readable allowed_recovery set, so a multi-range write can recover by
// resending without the token instead of looping on reread-and-cite.
func TestPartialTokenRecoveryNamesTheOmitExit(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta", "gamma"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordTokenObservation(ledger, "r_read1", "/w/a.go", "ss1", "alpha", "beta")

	plan := &toolCallPlan{call: provider.ToolCall{Name: "write_file", Arguments: `{"path":"/w/a.go","source_token":"r_read1"}`}}
	out, blocked := a.applyEvidenceGates(context.Background(), plan)
	if !blocked || !out.blocked {
		t.Fatalf("fixture: a partial token must still block: %+v (blocked=%v)", out, blocked)
	}
	if !strings.Contains(out.output, "omit source_token") {
		t.Fatalf("recovery must name the omit-source_token exit (tl2418 R2): %q", out.output)
	}
	if out.diagnostic == nil {
		t.Fatal("expected a diagnosed block")
	}
	if !slices.Contains(out.diagnostic.AllowedRecovery, tool.RecoveryOmitSourceToken) {
		t.Fatalf("allowed_recovery must offer %q, got %v", tool.RecoveryOmitSourceToken, out.diagnostic.AllowedRecovery)
	}
}

// tl2418 R3 (对偶): omit_source_token is a real exit only for a token that
// was valid but covered part of the write. The other evidence codes have no
// token to drop; offering the action there would point the model at a move
// that cannot lift the rejection.
func TestOmitSourceTokenOnlyOfferedForStaleEvidence(t *testing.T) {
	stale := allowedRecoveryFor(tool.WriteEvidenceStale, evidence.RecoveryDecision{Retryable: true})
	if !slices.Contains(stale, tool.RecoveryOmitSourceToken) {
		t.Fatalf("stale evidence must offer the omit exit: %v", stale)
	}
	for _, code := range []string{tool.WriteEvidenceMissing, tool.ReadSourceChanged} {
		actions := allowedRecoveryFor(code, evidence.RecoveryDecision{Retryable: true})
		if slices.Contains(actions, tool.RecoveryOmitSourceToken) {
			t.Fatalf("%s has no token to drop, must not offer the omit exit: %v", code, actions)
		}
		if !slices.Contains(actions, tool.RecoveryRereadTarget) || !slices.Contains(actions, tool.RecoveryAbandonEdit) {
			t.Fatalf("%s keeps the plain reread/abandon pair: %v", code, actions)
		}
	}
}
