package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// newRelaxedEvidenceAgent is newEvidenceAgent with the task-789 relaxed edit
// evidence gate under test: relaxed controls the switch, gates stays on.
func newRelaxedEvidenceAgent(t *testing.T, relaxed bool, writers ...tool.Tool) (*Agent, *evidence.Ledger) {
	t.Helper()
	reg := tool.NewRegistry()
	for _, w := range writers {
		reg.Add(w)
	}
	a := New(&userInputCaptureProvider{}, reg, NewSession("system"), Options{EditEvidenceRelaxed: relaxed}, event.Discard)
	ledger := evidence.NewLedger()
	a.task.ledger = ledger
	return a, ledger
}

// relaxedEvidenceRound runs one provider batch through executeBatch, mirroring
// evidenceRound so the preflight + execution-time gates both participate.
func relaxedEvidenceRound(t *testing.T, a *Agent, calls []provider.ToolCall) []string {
	t.Helper()
	a.freezeVisibleReads(a.Session().Snapshot())
	a.sess.conversation.Add(provider.Message{Role: provider.RoleAssistant, ToolCalls: calls})
	b := a.executeBatch(context.Background(), &a.turn, calls)
	if len(b.results) != len(calls) {
		t.Fatalf("results: %v", b.results)
	}
	return b.results
}

// TestStateGateCountsSameBatchRead pins tl1892: evidence is state-gated —
// a read recorded earlier in this same batch counts as valid evidence
// regardless of the task-789 switch (which now only controls the shell-write
// downgrade in blockUndeclaredWriter).
func TestStateGateCountsSameBatchRead(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", WholeFile: true, Hashes: hashesFor("alpha"),
	}}
	a, ledger := newRelaxedEvidenceAgent(t, true, writer)
	boundary := ledger.ObservationBoundary()
	ledger.RecordTextObservation(evidence.TextObservation{
		Path: "/w/a.go", StartLine: 1, Snapshot: "ss2:1", LineHashes: hashesFor("alpha"),
	})
	ctx := withObservationBoundary(context.Background(), boundary)

	plan := &toolCallPlan{call: provider.ToolCall{Name: "write_file", Arguments: `{"path":"/w/a.go"}`}}
	if out, blocked := a.applyEvidenceGates(ctx, plan); blocked {
		t.Fatalf("state gate: a completed same-batch read must count as evidence: %+v", out)
	}

	// tl1892: the switch no longer changes this verdict — off counts too
	// (the boundary reads the live ledger, ignoring any frozen ctx value).
	b, strictLedger := newRelaxedEvidenceAgent(t, false, writer)
	boundary = strictLedger.ObservationBoundary()
	strictLedger.RecordTextObservation(evidence.TextObservation{
		Path: "/w/a.go", StartLine: 1, Snapshot: "ss2:1", LineHashes: hashesFor("alpha"),
	})
	plan = &toolCallPlan{call: provider.ToolCall{Name: "write_file", Arguments: `{"path":"/w/a.go"}`}}
	if out, blocked := b.applyEvidenceGates(withObservationBoundary(context.Background(), boundary), plan); blocked {
		t.Fatalf("state gate with the switch off must count the same-batch read (tl1892): %+v", out)
	}
}

// TestRelaxedGateIsNotAWaiver pins the boundary of scenario 1: relaxed mode
// widens WHICH reads count, it never waives the requirement. Without any read
// the overwrite stays blocked.
func TestRelaxedGateIsNotAWaiver(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", WholeFile: true, Hashes: hashesFor("alpha"),
	}}
	a, _ := newRelaxedEvidenceAgent(t, true, writer)
	out, blocked := a.applyEvidenceGates(context.Background(), &toolCallPlan{
		call: provider.ToolCall{Name: "write_file", Arguments: `{"path":"/w/a.go"}`},
	})
	if !blocked || !strings.Contains(out.output, "evidence required") {
		t.Fatalf("relaxed mode without any read must still block: %+v (blocked=%v)", out, blocked)
	}
}

// TestRelaxedGateDoesNotBlockShellWrite pins scenario 2 (task 789): with the
// relaxed switch on, an outstanding read requirement no longer hard-blocks a
// bash write — the block degrades to a host-side warning and the call
// proceeds. Strict mode keeps the block.
func TestRelaxedGateDoesNotBlockShellWrite(t *testing.T) {
	build := func(relaxed bool) *Agent {
		reg := tool.NewRegistry()
		reg.Add(evidenceWriter{target: tool.EvidenceTargetInfo{
			Path: "/w/a.go", WholeFile: true, Hashes: hashesFor("alpha"),
		}})
		reg.Add(undeclaredWriter{name: "bash"})
		a := New(&userInputCaptureProvider{}, reg, NewSession("system"), Options{EditEvidenceRelaxed: relaxed}, event.Discard)
		a.task.ledger = evidence.NewLedger()
		return a
	}

	a := build(true)
	if out, blocked := runEvidenceGate(a, "/w/a.go"); !blocked {
		t.Fatalf("fixture: the declarer must be blocked first even relaxed: %+v", out)
	}
	plan := &toolCallPlan{call: provider.ToolCall{Name: "bash", Arguments: `{"command":"echo x > /w/a.go"}`}}
	if out, blocked := a.applyEvidenceGates(context.Background(), plan); blocked {
		t.Fatalf("relaxed mode: an outstanding requirement must not hard-block the shell write: %+v", out)
	}

	b := build(false)
	if out, blocked := runEvidenceGate(b, "/w/a.go"); !blocked {
		t.Fatalf("fixture: the declarer must be blocked first: %+v", out)
	}
	plan = &toolCallPlan{call: provider.ToolCall{Name: "bash", Arguments: `{"command":"echo x > /w/a.go"}`}}
	out, blocked := b.applyEvidenceGates(context.Background(), plan)
	if !blocked || !strings.Contains(out.output, "cannot declare which files it changes") {
		t.Fatalf("strict mode must keep blocking the unknown-scope writer: %+v (blocked=%v)", out, blocked)
	}
}

// TestStateGatePreflightNeverVerdicts pins the batch-face change (tl1892):
// preflight only reconciles and memoizes; every verdict lives at the
// execution-time gate, regardless of the task-789 switch.
func TestStateGatePreflightNeverVerdicts(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", WholeFile: true, Hashes: hashesFor("alpha"),
	}}
	relaxed, _ := newRelaxedEvidenceAgent(t, true, writer)
	calls := []provider.ToolCall{{ID: "c1", Name: "write_file", Arguments: `{"path":"/w/a.go"}`}}
	if blocked := relaxed.preflightEvidenceBatch(context.Background(), calls); len(blocked) != 0 {
		t.Fatalf("state gate preflight must not hard-block: %v", blocked)
	}

	// tl1892: switch off behaves the same — no batch-face verdict.
	strict, _ := newRelaxedEvidenceAgent(t, false, writer)
	if blocked := strict.preflightEvidenceBatch(context.Background(), calls); len(blocked) != 0 {
		t.Fatalf("state gate preflight with the switch off must not hard-block either: %v", blocked)
	}
}

// TestStateGateSameBatchReadPaysForEdit is the end-to-end tl1892 scenario:
// one provider batch [read_file, edit_file] — the read that ran earlier in
// the batch pays for the edit regardless of the task-789 switch.
func TestStateGateSameBatchReadPaysForEdit(t *testing.T) {
	build := func(relaxed bool) (*Agent, string) {
		path := filepath.Join(t.TempDir(), "script.sh")
		if err := os.WriteFile(path, []byte("alpha\nbeta\ngamma\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		read, ok := tool.LookupBuiltin("read_file")
		if !ok {
			t.Fatal("read_file builtin is not registered")
		}
		edit, ok := tool.LookupBuiltin("edit_file")
		if !ok {
			t.Fatal("edit_file builtin is not registered")
		}
		a, _ := newRelaxedEvidenceAgent(t, relaxed, read, edit)
		return a, path
	}
	args := func(path string) []provider.ToolCall {
		read, err := json.Marshal(map[string]any{"path": path})
		if err != nil {
			t.Fatal(err)
		}
		edit, err := json.Marshal(map[string]any{"path": path, "old_string": "beta", "new_string": "changed"})
		if err != nil {
			t.Fatal(err)
		}
		return []provider.ToolCall{
			{ID: "r1", Name: "read_file", Arguments: string(read)},
			{ID: "e1", Name: "edit_file", Arguments: string(edit)},
		}
	}

	for _, relaxed := range []bool{true, false} {
		a, path := build(relaxed)
		results := relaxedEvidenceRound(t, a, args(path))
		if strings.Contains(results[1], "blocked") {
			t.Fatalf("state gate (relaxed=%v): the same-batch read must pay for the edit: %q", relaxed, results[1])
		}
		content, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(content) != "alpha\nchanged\ngamma\n" {
			t.Fatalf("state gate (relaxed=%v): the edit must have applied, file = %q", relaxed, content)
		}
	}
}
