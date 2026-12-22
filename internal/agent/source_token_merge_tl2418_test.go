package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2418: token-path coverage merges eligible windows; 对偶防线覆盖 B1-B5.

// recordWindowObservation files one window with full control over start line,
// token, snapshot, and the WindowOnly flag (tl2250).
func recordWindowObservation(ledger *evidence.Ledger, token, path, snapshot string, startLine int, windowOnly bool, lines ...string) {
	ledger.RecordTextObservation(evidence.TextObservation{
		Path: path, StartLine: startLine, Snapshot: snapshot,
		LineHashes: hashesFor(lines...), Token: token, WindowOnly: windowOnly,
	})
}

// twoRangeTarget is the evidence target a multi_edit over disjoint ranges
// declares: 1-based lines 1-6 and 24-27 of a 30-line file (ReadRange is
// 0-based [Start, End)).
func twoRangeTarget(path string) tool.EvidenceTargetInfo {
	return tool.EvidenceTargetInfo{
		Path:     path,
		Snapshot: "ss1",
		Ranges:   []tool.ReadRange{{Start: 0, End: 6}, {Start: 23, End: 27}},
		Hashes:   append(hashesFor("l1", "l2", "l3", "l4", "l5", "l6"), hashesFor("l24", "l25", "l26", "l27")...),
	}
}

// A1 (unit): a token covering one range passes once the other range's window
// (same path, same snapshot, eligible) is merged in; the cited token still
// binds to the operation.
func TestMergeFallbackCompletesAPartialTokenCoveringOneRange(t *testing.T) {
	writer := evidenceWriter{target: twoRangeTarget("/w/a.go")}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(ledger, "r_read1", "/w/a.go", "ss1", 1, false, "l1", "l2", "l3", "l4", "l5", "l6")
	recordWindowObservation(ledger, "", "/w/a.go", "ss1", 24, false, "l24", "l25", "l26", "l27")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); !check.Satisfied {
		t.Fatalf("a valid token plus the other read window must pass after the merge: %+v", check)
	}
	id := evidence.OperationID("write_file", []byte(`{"path":"/w/a.go","source_token":"r_read1"}`))
	op, ok := a.operations().Get(id)
	if !ok || !containsString(op.SourceTokens, "r_read1") {
		t.Fatalf("the cited token must bind to the operation: %+v", op)
	}
}

// A1 (unit, whole-file face): a partial token over a whole-file target passes
// when the remaining lines were read through real reads (never WindowOnly —
// that face is pinned by the B5 test below).
func TestMergeFallbackWorksForWholeFileWhenRemainingLinesWereReallyRead(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta", "gamma"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(ledger, "r_read1", "/w/a.go", "ss1", 1, false, "alpha", "beta")
	recordWindowObservation(ledger, "", "/w/a.go", "ss1", 3, false, "gamma")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); !check.Satisfied {
		t.Fatalf("whole-file merge over genuinely-read windows must pass: %+v", check)
	}
}

// 调用方实参形态 (empty snapshot): when the target carries no snapshot the
// merge skips snapshot filtering, mirroring the generic path's expression.
func TestMergeFallbackHandlesEmptySnapshotForm(t *testing.T) {
	target := twoRangeTarget("/w/a.go")
	target.Snapshot = ""
	writer := evidenceWriter{target: target}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(ledger, "r_read1", "/w/a.go", "", 1, false, "l1", "l2", "l3", "l4", "l5", "l6")
	recordWindowObservation(ledger, "", "/w/a.go", "", 24, false, "l24", "l25", "l26", "l27")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); !check.Satisfied {
		t.Fatalf("empty-snapshot target must merge unbounded observations like the generic path: %+v", check)
	}
}

// B2 (对偶): the merged window comes from an OLD snapshot (the file was
// rewritten after that read, though these lines happen to hash identically).
// Only the same-snapshot filter keeps it out — a merge that skipped snapshot
// matching would stitch it in and pass, so this test would go green if the
// defense is dropped.
func TestMergeFallbackRejectsWindowsFromAnOldSnapshot(t *testing.T) {
	writer := evidenceWriter{target: twoRangeTarget("/w/a.go")}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(ledger, "r_read1", "/w/a.go", "ss1", 1, false, "l1", "l2", "l3", "l4", "l5", "l6")
	recordWindowObservation(ledger, "", "/w/a.go", "ss-old", 24, false, "l24", "l25", "l26", "l27")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); check.Satisfied {
		t.Fatal("a window from an old snapshot must not complete the coverage")
	}
}

// B3 (对偶): the CITED token itself is stale (its snapshot differs from the
// current file) — the other windows matching the current snapshot must not
// rescue it. The rejection keeps the changed-since copy.
func TestStaleCitedTokenIsNotRescuedByFreshOtherWindows(t *testing.T) {
	writer := evidenceWriter{target: twoRangeTarget("/w/a.go")}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(ledger, "r_read1", "/w/a.go", "ss-stale", 1, false, "l1", "l2", "l3", "l4", "l5", "l6")
	recordWindowObservation(ledger, "", "/w/a.go", "ss1", 24, false, "l24", "l25", "l26", "l27")

	check := sourceTokenGate(a, "/w/a.go", "r_read1")
	if check.Satisfied {
		t.Fatal("a stale cited token must not be rescued by fresh other windows")
	}
	if !strings.Contains(check.Recovery, "changed since") {
		t.Fatalf("recovery must keep the changed-since copy: %q", check.Recovery)
	}
}

// B5 (对偶): a whole-file replace must not gain authorization for its missing
// lines from WindowOnly windows (bash backfill / edit read-back) via the
// merge — tl2250's bar is unchanged. Without the WindowOnly filter in the
// merge this test would go green, so it pins the defense.
func TestMergeFallbackDoesNotAuthorizeWholeFileFromWindowOnlyWindows(t *testing.T) {
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: "/w/a.go", Snapshot: "ss1", WholeFile: true, Hashes: hashesFor("alpha", "beta", "gamma"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(ledger, "r_read1", "/w/a.go", "ss1", 1, false, "alpha", "beta")
	recordWindowObservation(ledger, "", "/w/a.go", "ss1", 3, true, "gamma")

	if check := sourceTokenGate(a, "/w/a.go", "r_read1"); check.Satisfied {
		t.Fatal("a WindowOnly window must not complete a whole-file replace via the merge (tl2250)")
	}
}

// B1/B6 regression anchors for the merge path: a token naming another file or
// an invented handle still proves nothing even when other windows cover the
// target. (B4 — a merged window that does not exist yet because the read runs
// after the write — is pinned end-to-end in
// TestMergeFallbackDoesNotCountAReadThatHasNotRunYet.)
func TestUnknownAndForeignTokensStillProveNothingWithOtherWindowsPresent(t *testing.T) {
	writer := evidenceWriter{target: twoRangeTarget("/w/a.go")}
	a, ledger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(ledger, "", "/w/a.go", "ss1", 24, false, "l24", "l25", "l26", "l27")

	check := sourceTokenGate(a, "/w/a.go", "r_made_up")
	if check.Satisfied || check.Reason != "source_token_unknown" {
		t.Fatalf("an invented token must stay source_token_unknown: %+v", check)
	}

	b, foreignLedger := newEvidenceAgent(t, writer, true)
	recordWindowObservation(foreignLedger, "r_other", "/w/other.go", "ss1", 1, false, "l1", "l2", "l3", "l4", "l5", "l6")
	recordWindowObservation(foreignLedger, "", "/w/a.go", "ss1", 24, false, "l24", "l25", "l26", "l27")
	if check := sourceTokenGate(b, "/w/a.go", "r_other"); check.Satisfied {
		t.Fatal("a token for another file must not be completed by this file's windows")
	}
}

// tl2418 A2/A6 fixture: a real 30-line file and the three real file tools, so
// the disjoint-range scenarios below run the production DeclareEvidenceTarget
// (multi-range synthesized target + disk snapshot) end to end.
func newMultiEditMergeAgent(t *testing.T, path string) *Agent {
	t.Helper()
	lines := make([]string, 0, 30)
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("l%02d", i))
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reg := tool.NewRegistry()
	for _, name := range []string{"read_file", "multi_edit", "edit_file", "write_file"} {
		tl, ok := tool.LookupBuiltin(name)
		if !ok {
			t.Fatalf("%s builtin missing", name)
		}
		reg.Add(tl)
	}
	a := New(&userInputCaptureProvider{}, reg, NewSession("system"), Options{}, event.Discard)
	// Mirror the production run loop's read-shadow state (same as the tl1762
	// harness); a direct executeBatch harness without it exercises the legacy
	// owner by accident.
	a.turn.readShadow = newReadShadowState(true)
	a.task.ledger = evidence.NewLedger()
	return a
}

func mergeArgsJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A1+A6 (端到端): two disjoint range reads, then multi_edit citing the HEAD
// token passes on the FIRST attempt — and the cited token binds to the
// operation. This is the 20261221 reproduction (A6, ×1) and the A1 ledger
// assertion in one.
func TestMultiEditAcrossDisjointRangesPassesCitingTheHeadToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.md")
	a := newMultiEditMergeAgent(t, path)

	head := mergeArgsJSON(t, map[string]any{"path": path, "offset": 0, "limit": 6})
	tail := mergeArgsJSON(t, map[string]any{"path": path, "offset": 23, "limit": 4})
	results := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r1", Name: "read_file", Arguments: head},
		{ID: "r2", Name: "read_file", Arguments: tail},
	})
	token := sourceTokenFromResult(results[0])
	if token == "" {
		t.Fatalf("head read carries no source_token citation: %q", results[0])
	}

	edit := mergeArgsJSON(t, map[string]any{
		"path": path,
		"edits": []map[string]string{
			{"old_string": "l03", "new_string": "l03-edited"},
			{"old_string": "l26", "new_string": "l26-edited"},
		},
		"source_token": token,
	})
	relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "w1", Name: "multi_edit", Arguments: edit},
	})
	// Hard evidence the write actually landed (a blocked multi_edit writes
	// nothing).
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "l03-edited") || !strings.Contains(string(data), "l26-edited") {
		t.Fatalf("multi_edit must apply both edits citing the head token only:\n%s", data)
	}

	id := evidence.OperationID("multi_edit", json.RawMessage(edit))
	op, ok := a.operations().Get(id)
	if !ok || !containsString(op.SourceTokens, token) {
		t.Fatalf("the cited head token must bind to the operation: %+v", op)
	}
}

// A2 (端到端回归): the same scenario WITHOUT a token keeps passing — the
// generic path is untouched.
func TestMultiEditAcrossDisjointRangesPassesWithoutToken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.md")
	a := newMultiEditMergeAgent(t, path)

	head := mergeArgsJSON(t, map[string]any{"path": path, "offset": 0, "limit": 6})
	tail := mergeArgsJSON(t, map[string]any{"path": path, "offset": 23, "limit": 4})
	relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r1", Name: "read_file", Arguments: head},
		{ID: "r2", Name: "read_file", Arguments: tail},
	})

	edit := mergeArgsJSON(t, map[string]any{
		"path": path,
		"edits": []map[string]string{
			{"old_string": "l03", "new_string": "l03-edited"},
			{"old_string": "l26", "new_string": "l26-edited"},
		},
	})
	relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "w1", Name: "multi_edit", Arguments: edit},
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "l03-edited") || !strings.Contains(string(data), "l26-edited") {
		t.Fatalf("generic-path multi_edit must still apply:\n%s", data)
	}
}

// A3 (端到端回归): a single-range edit_file citing its read's token keeps
// passing — the pre-tl2418 contract (tl1762) is unchanged.
func TestEditFileSingleRangeCitingTokenStillPasses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.md")
	a := newMultiEditMergeAgent(t, path)

	read := mergeArgsJSON(t, map[string]any{"path": path, "offset": 0, "limit": 6})
	results := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r1", Name: "read_file", Arguments: read},
	})
	token := sourceTokenFromResult(results[0])
	if token == "" {
		t.Fatalf("read carries no token: %q", results[0])
	}

	edit := mergeArgsJSON(t, map[string]any{
		"path": path, "old_string": "l03", "new_string": "l03-edited", "source_token": token,
	})
	relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "w1", Name: "edit_file", Arguments: edit},
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "l03-edited") {
		t.Fatalf("single-range edit_file citing its token must still pass:\n%s", data)
	}
}

// B4 (端到端, 对偶): the completing read runs AFTER the write inside the same
// batch — at gate time it is not on the ledger, so the uncovered range must
// stay blocked while the covered range still applies.
func TestMergeFallbackDoesNotCountAReadThatHasNotRunYet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.md")
	a := newMultiEditMergeAgent(t, path)

	head := mergeArgsJSON(t, map[string]any{"path": path, "offset": 0, "limit": 6})
	results := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r1", Name: "read_file", Arguments: head},
	})
	token := sourceTokenFromResult(results[0])

	edit := mergeArgsJSON(t, map[string]any{
		"path": path,
		"edits": []map[string]string{
			{"old_string": "l03", "new_string": "l03-edited"},
			{"old_string": "l26", "new_string": "l26-edited"},
		},
		"source_token": token,
	})
	tail := mergeArgsJSON(t, map[string]any{"path": path, "offset": 23, "limit": 4})
	relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "w1", Name: "multi_edit", Arguments: edit},
		{ID: "r2", Name: "read_file", Arguments: tail},
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// multi_edit is atomic: with the second range uncovered at gate time the
	// whole write stays blocked, so NEITHER edit may land.
	if strings.Contains(string(data), "l26-edited") || strings.Contains(string(data), "l03-edited") {
		t.Fatal("a read scheduled after the write must not complete the coverage (B4): the write stays blocked whole")
	}
}

// 调用方实参形态 (write_file, 真实工具端到端): an overwrite citing a token
// whose window plus another real read's window covers the whole file passes
// via the merge; the cited token binds to the operation.
func TestWriteFileOverwriteCitingHeadTokenMergesTheTailRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.md")
	a := newMultiEditMergeAgent(t, path)

	head := mergeArgsJSON(t, map[string]any{"path": path, "offset": 0, "limit": 6})
	tail := mergeArgsJSON(t, map[string]any{"path": path, "offset": 6, "limit": 24})
	results := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r1", Name: "read_file", Arguments: head},
		{ID: "r2", Name: "read_file", Arguments: tail},
	})
	token := sourceTokenFromResult(results[0])
	if token == "" {
		t.Fatalf("head read carries no token: %q", results[0])
	}

	lines := make([]string, 0, 30)
	for i := 1; i <= 30; i++ {
		lines = append(lines, fmt.Sprintf("w%02d", i))
	}
	write := mergeArgsJSON(t, map[string]any{
		"path":         path,
		"content":      strings.Join(lines, "\n") + "\n",
		"source_token": token,
	})
	relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "w1", Name: "write_file", Arguments: write},
	})
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "w01") || !strings.Contains(string(data), "w30") {
		t.Fatalf("write_file overwrite citing the head token must apply:\n%s", data)
	}

	id := evidence.OperationID("write_file", json.RawMessage(write))
	op, ok := a.operations().Get(id)
	if !ok || !containsString(op.SourceTokens, token) {
		t.Fatalf("the cited head token must bind to the operation: %+v", op)
	}
}
