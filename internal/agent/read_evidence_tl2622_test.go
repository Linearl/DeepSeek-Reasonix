package agent

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

func TestTL2622LargeRange(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		t.Run(fmt.Sprintf("EOL%d", len(eol)), func(t *testing.T) {
			a, path := newSourceTokenGateAgent(t)
			head := strings.Repeat(".pad {}"+eol, 49846)
			body := "alpha\nbeta\ngamma\ndelta"
			tail := eol + "outside" + eol
			if err := os.WriteFile(path, []byte(head+strings.ReplaceAll(body, "\n", eol)+tail), 0600); err != nil {
				t.Fatal(err)
			}
			for i := range 3 {
				read := provider.ToolCall{ID: fmt.Sprintf("r%d", i), Name: "read_file", Arguments: fmt.Sprintf(`{"path":%q,"offset":49846,"limit":4}`, path)}
				result := relaxedEvidenceRound(t, a, []provider.ToolCall{read})[0]
				token := sourceTokenFromResult(result)
				if token == "" {
					t.Fatalf("read %d: %s", i, result)
				}
				body = fmt.Sprintf("first%d\nsecond%d\nthird%d\nlast%d", i, i, i, i)
				edit := provider.ToolCall{ID: fmt.Sprintf("e%d", i), Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"line_range":"49847-49850","source_token":%q,"new_string":%q}`, path, token, body)}
				out := relaxedEvidenceRound(t, a, []provider.ToolCall{edit})[0]
				got, err := os.ReadFile(path)
				if err != nil || string(got) != head+strings.ReplaceAll(body, "\n", eol)+tail {
					t.Fatalf("edit %d: %v, result %s", i, err, out)
				}
			}
		})
	}
}

func TestTL2622SameBatchLargeRange(t *testing.T) {
	a, path := newSourceTokenGateAgent(t)
	head := strings.Repeat("padding\n", 49846)
	if err := os.WriteFile(path, []byte(head+"alpha\nbeta\ngamma\ndelta\n"), 0600); err != nil {
		t.Fatal(err)
	}
	results := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r", Name: "read_file", Arguments: fmt.Sprintf(`{"path":%q,"offset":49846,"limit":2}`, path)},
		{ID: "e", Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"old_string":"beta","new_string":"changed"}`, path)},
	})
	got, err := os.ReadFile(path)
	if err != nil || string(got) != head+"alpha\nchanged\ngamma\ndelta\n" {
		t.Fatalf("same-batch edit: %v, result %s", err, results[1])
	}
}

func TestTL2622SameBatchCompletesOnlyTheCitedWindow(t *testing.T) {
	a, path := newSourceTokenGateAgent(t)
	head := strings.Repeat("padding\n", 49846)
	if err := os.WriteFile(path, []byte(head+"alpha\nbeta\ngamma\ndelta"), 0600); err != nil {
		t.Fatal(err)
	}
	result := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r1", Name: "read_file", Arguments: fmt.Sprintf(`{"path":%q,"offset":49846,"limit":2}`, path)},
	})[0]
	token := sourceTokenFromResult(result)
	if token == "" {
		t.Fatalf("read: %s", result)
	}
	edit := provider.ToolCall{ID: "e", Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"line_range":"49847-49850","source_token":%q,"new_string":"changed"}`, path, token)}
	writer := t2394Builtin(t, "edit_file")
	for range 3 {
		check := a.checkOperationEvidence(t.Context(), edit, writer, a.task.ledger.ObservationBoundary())
		if check.Satisfied || check.Reason != "stale_or_partial_evidence" || len(check.Missing) == 0 {
			t.Fatalf("two lines cannot pay for four: %+v", check)
		}
	}
	results := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r2", Name: "read_file", Arguments: fmt.Sprintf(`{"path":%q,"offset":49848,"limit":2}`, path)},
		edit,
	})
	got, err := os.ReadFile(path)
	if err != nil || string(got) != head+"changed" {
		t.Fatalf("adjacent windows: %v, result %s", err, results[1])
	}
}

func TestTL2622LargeRangeOutsideChange(t *testing.T) {
	a, path := newSourceTokenGateAgent(t)
	content := "alpha\nbeta\n" + strings.Repeat("padding\n", 49846) + "original\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	result := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r", Name: "read_file", Arguments: fmt.Sprintf(`{"path":%q,"limit":2}`, path)},
	})[0]
	token := sourceTokenFromResult(result)
	if token == "" {
		t.Fatalf("read: %s", result)
	}
	cited := fmt.Sprintf(`{"path":%q,"line_range":"2-2","source_token":%q,"new_string":"replace"}`, path, token)
	call := provider.ToolCall{Name: "edit_file", Arguments: cited}
	if check := a.checkOperationEvidence(t.Context(), call, t2394Builtin(t, "edit_file"), a.task.ledger.ObservationBoundary()); !check.Satisfied {
		t.Fatalf("unchanged source: %+v", check)
	}
	changed := strings.Replace(content, "original", "external", 1)
	if err := os.WriteFile(path, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	for i, args := range []string{
		fmt.Sprintf(`{"path":%q,"old_string":"beta","new_string":"replace"}`, path),
		cited,
	} {
		plan := &toolCallPlan{call: provider.ToolCall{Name: "edit_file", Arguments: args}}
		out, blocked := a.applyEvidenceGates(t.Context(), plan)
		if !blocked || out.diagnostic == nil || out.diagnostic.Code != tool.WriteEvidenceStale {
			t.Fatalf("same-size change after the visible range: %s", out.output)
		}
		if i == 1 && slices.Contains(out.diagnostic.AllowedRecovery, tool.RecoveryOmitSourceToken) {
			t.Fatal("line_range cannot recover by dropping the token")
		}
	}
}

func TestTL2622TokenSequence(t *testing.T) {
	const path = "/w/a.go"
	writer := evidenceWriter{target: tool.EvidenceTargetInfo{
		Path: path, Snapshot: "s", Ranges: []tool.ReadRange{{Start: 0, End: 1}}, Hashes: hashesFor("a"),
	}}
	a, ledger := newEvidenceAgent(t, writer, true)
	boundary := ledger.ObservationBoundary()
	recordTokenObservation(ledger, "r1", path, "s", "a")
	call := provider.ToolCall{Name: "write_file", Arguments: `{"path":"/w/a.go","source_token":"r1"}`}
	if a.checkOperationEvidence(t.Context(), call, writer, boundary).Satisfied {
		t.Error("a token recorded after the check boundary authorized a write")
	}
	ledger.Record(evidence.Receipt{Paths: []string{"/w/b.go"}, Write: true, Success: true})
	if !sourceTokenGate(a, path, "r1").Satisfied {
		t.Fatal("an unrelated write invalidated the token")
	}
	ledger.Record(evidence.Receipt{Paths: []string{path}, Write: true, Success: true})
	recordTokenObservation(ledger, "r2", path, "s", "a")
	if sourceTokenGate(a, path, "r1").Satisfied || !sourceTokenGate(a, path, "r2").Satisfied {
		t.Error("only the post-write token may authorize the same bytes")
	}
}

func TestTL2622ExplicitRangeDoesNotDrift(t *testing.T) {
	a, path := newSourceTokenGateAgent(t)
	if err := os.WriteFile(path, []byte("top\r\nsame\r\nsame\r\nsame\r\nend\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result := relaxedEvidenceRound(t, a, []provider.ToolCall{
		{ID: "r", Name: "read_file", Arguments: fmt.Sprintf(`{"path":%q,"offset":2,"limit":1}`, path)},
	})[0]
	token := sourceTokenFromResult(result)
	if token == "" {
		t.Fatalf("read: %s", result)
	}
	writer := t2394Builtin(t, "edit_file")
	for _, tokenArg := range []string{"", `,"source_token":" "`} {
		call := provider.ToolCall{Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"line_range":"3-3","new_string":""%s}`, path, tokenArg)}
		if check := a.checkOperationEvidence(t.Context(), call, writer, a.task.ledger.ObservationBoundary()); check.Satisfied || check.Reason != "source_token_unknown" {
			t.Fatalf("line_range requires a token even after reading the target: %+v", check)
		}
	}
	for _, line := range []int{2, 3, 4} {
		call := provider.ToolCall{Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"line_range":"%d-%d","source_token":%q,"new_string":""}`, path, line, line, token)}
		check := a.checkOperationEvidence(t.Context(), call, writer, a.task.ledger.ObservationBoundary())
		if check.Satisfied != (line == 3) || !slices.Equal(check.Target.Ranges, []tool.ReadRange{{Start: line - 1, End: line}}) {
			t.Errorf("deleting line %d with only line 3 visible: satisfied=%v, target=%v", line, check.Satisfied, check.Target.Ranges)
		}
	}
}
