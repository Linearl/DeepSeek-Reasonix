package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
)

// tl2250: the three A-tier alignment paths (edit read-back whole-file
// evidence, bash conservative read backfill, write_file read-back) must
// survive the red-evidence discipline: an OUTSIDE change to the file after
// any of them still fails the write gate (WRITE_EVIDENCE_STALE / missing) —
// none of the relaxations touches stale detection. The write authorization
// face (#9994/#9995) stays closed too: WindowOnly evidence never authorizes a
// whole-file overwrite.

func tl2250Workspace(t *testing.T, dir string) (bash, edit, write tool.Tool) {
	t.Helper()
	tools := builtin.Workspace{Dir: dir, ToolOptimizations: true}.Tools("bash", "edit_file", "write_file")
	if len(tools) != 3 {
		t.Fatalf("Workspace assembly returned %d tools, want 3", len(tools))
	}
	byName := map[string]tool.Tool{}
	for _, tl := range tools {
		byName[tl.Name()] = tl
	}
	return byName["bash"], byName["edit_file"], byName["write_file"]
}

func tl2250Fixture(t *testing.T, lines int) string {
	t.Helper()
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "line-%02d original\n", i)
	}
	path := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func recordBackfill(a *Agent, callID, name, arguments string, o toolOutcome, obs *tool.ReadBackObservation) {
	if obs != nil {
		o.readBackObs = obs
	}
	a.storeBatchToolResult(context.Background(), provider.ToolCall{ID: callID, Name: name, Arguments: arguments}, o)
}

// 1. The whole-file evidence face authorizes edits OUTSIDE the rendered ±20
// window — the gap this ticket closes.
func TestReadBackFullFaceAuthorizesEditOutsideRenderedWindow(t *testing.T) {
	path := tl2250Fixture(t, 60) // window for an edit on line 2 is lines 1-22
	e := readBackEditTool(t, filepath.Dir(path))
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := e.Execute(ctx, json.RawMessage(fmt.Sprintf(`{"path":%q,"old_string":"line-02 original","new_string":"line-02 REPLACED"}`, path))); err != nil {
		t.Fatal(err)
	}
	if sink.EvidenceStartLine != 1 || len(sink.EvidenceLineHashes) != 60 {
		t.Fatalf("evidence face = start %d, %d hashes; want the whole 60-line file", sink.EvidenceStartLine, len(sink.EvidenceLineHashes))
	}
	a, ledger := newEvidenceAgent(t, e, true)
	a.task.ledger = ledger
	recordBackfill(a, "c1", "edit_file", "{}", toolOutcome{executed: true}, &tool.ReadBackObservation{
		Path: sink.Path, StartLine: sink.StartLine, LineHashes: sink.LineHashes,
		Snapshot: sink.Snapshot, EvidenceStartLine: sink.EvidenceStartLine, EvidenceLineHashes: sink.EvidenceLineHashes, WindowOnly: sink.WindowOnly,
	})
	// Line 50 sits far outside the rendered window of the line-2 edit.
	call := provider.ToolCall{Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"old_string":"line-50 original","new_string":"x"}`, path)}
	if check := a.checkOperationEvidence(context.Background(), call, e, ledger.ObservationBoundary()); !check.Satisfied {
		t.Fatalf("an edit outside the rendered window must pass on the whole-file evidence face: %+v", check)
	}
}

// 2. RED EVIDENCE (core): an outside change after the read-back still fails,
// including for an edit inside the previously rendered window.
func TestReadBackFullFaceCannotSurviveAnOutsideChange(t *testing.T) {
	path := tl2250Fixture(t, 60)
	e := readBackEditTool(t, filepath.Dir(path))
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := e.Execute(ctx, json.RawMessage(fmt.Sprintf(`{"path":%q,"old_string":"line-02 original","new_string":"line-02 REPLACED"}`, path))); err != nil {
		t.Fatal(err)
	}
	a, ledger := newEvidenceAgent(t, e, true)
	a.task.ledger = ledger
	recordBackfill(a, "c1", "edit_file", "{}", toolOutcome{executed: true}, &tool.ReadBackObservation{
		Path: sink.Path, StartLine: sink.StartLine, LineHashes: sink.LineHashes,
		Snapshot: sink.Snapshot, EvidenceStartLine: sink.EvidenceStartLine, EvidenceLineHashes: sink.EvidenceLineHashes, WindowOnly: sink.WindowOnly,
	})
	// The file changes OUTSIDE the session after the read-back.
	if err := os.WriteFile(path, []byte(strings.Replace(tl2250FixtureText(60), "line-50 original", "line-50 EXTERNAL", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"line-50 original", "line-02 REPLACED"} {
		call := provider.ToolCall{Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"old_string":%q,"new_string":"x"}`, path, target)}
		if check := a.checkOperationEvidence(context.Background(), call, e, ledger.ObservationBoundary()); check.Satisfied {
			t.Fatalf("stale detection must stay after the whole-file evidence face for target %q", target)
		}
	}
}

func tl2250FixtureText(lines int) string {
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		fmt.Fprintf(&b, "line-%02d original\n", i)
	}
	return b.String()
}

// 3. bash cat backfill: it authorizes the follow-up edit, and dies on an
// outside change.
func TestBashCatBackfillAuthorizesEditThenDiesOnOutsideChange(t *testing.T) {
	path := tl2250Fixture(t, 30)
	dir := filepath.Dir(path)
	bashTool, editTool, _ := tl2250Workspace(t, dir)
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := bashTool.Execute(ctx, json.RawMessage(`{"command":"cat doc.txt"}`)); err != nil {
		t.Fatal(err)
	}
	if sink.Path == "" || !sink.WindowOnly {
		t.Fatalf("cat must backfill WindowOnly evidence for %s: %+v", path, sink)
	}
	a, ledger := newEvidenceAgent(t, editTool, true)
	a.task.ledger = ledger
	recordBackfill(a, "c1", "bash", `{"command":"cat doc.txt"}`, toolOutcome{executed: true}, sink)
	// PASS: the model may edit what it just cat'ed without a read_file.
	passCall := provider.ToolCall{Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"old_string":"line-07 original","new_string":"line-07 EDITED"}`, path)}
	if check := a.checkOperationEvidence(context.Background(), passCall, editTool, ledger.ObservationBoundary()); !check.Satisfied {
		t.Fatalf("an edit after bash cat must pass on the backfilled evidence: %+v", check)
	}
	// RED: the file changes outside the session — the backfilled evidence dies.
	if err := os.WriteFile(path, []byte(strings.Replace(tl2250FixtureText(30), "line-07 original", "line-07 EXTERNAL", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if check := a.checkOperationEvidence(context.Background(), passCall, editTool, ledger.ObservationBoundary()); check.Satisfied {
		t.Fatal("an outside change after bash cat must still fail the write gate (stale detection must not regress)")
	}
}

// 4. write_file read-back: it authorizes the follow-up edit, and dies on an
// outside change.
func TestWriteFileBackfillAuthorizesEditThenDiesOnOutsideChange(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.txt")
	dir := filepath.Dir(path)
	_, editTool, writeTool := tl2250Workspace(t, dir)
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := writeTool.Execute(ctx, json.RawMessage(fmt.Sprintf(`{"path":%q,"content":%q}`, path, tl2250FixtureText(30)))); err != nil {
		t.Fatal(err)
	}
	if sink.Path == "" || sink.WindowOnly || len(sink.EvidenceLineHashes) != 30 {
		t.Fatalf("write_file must file the whole authored content as non-WindowOnly evidence: %+v", sink)
	}
	a, ledger := newEvidenceAgent(t, editTool, true)
	a.task.ledger = ledger
	recordBackfill(a, "c1", "write_file", fmt.Sprintf(`{"path":%q}`, path), toolOutcome{executed: true}, sink)
	passCall := provider.ToolCall{Name: "edit_file", Arguments: fmt.Sprintf(`{"path":%q,"old_string":"line-11 original","new_string":"line-11 EDITED"}`, path)}
	if check := a.checkOperationEvidence(context.Background(), passCall, editTool, ledger.ObservationBoundary()); !check.Satisfied {
		t.Fatalf("an edit after write_file must pass on the filed evidence: %+v", check)
	}
	// RED: an outside change between the write and the edit still fails.
	if err := os.WriteFile(path, []byte(strings.Replace(tl2250FixtureText(30), "line-11 original", "line-11 EXTERNAL", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if check := a.checkOperationEvidence(context.Background(), passCall, editTool, ledger.ObservationBoundary()); check.Satisfied {
		t.Fatal("an outside change after write_file must still fail the write gate (stale detection must not regress)")
	}
}

// 5. The write authorization face does not widen (#9994/#9995): backfilled or
// read-back evidence is WindowOnly and can never authorize a whole-file
// overwrite of an existing file.
func TestWindowOnlyEvidenceNeverAuthorizesWholeFileOverwrite(t *testing.T) {
	path := tl2250Fixture(t, 30)
	dir := filepath.Dir(path)
	bashTool, _, writeTool := tl2250Workspace(t, dir)
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := bashTool.Execute(ctx, json.RawMessage(`{"command":"cat doc.txt"}`)); err != nil {
		t.Fatal(err)
	}
	a, ledger := newEvidenceAgent(t, writeTool, true)
	a.task.ledger = ledger
	recordBackfill(a, "c1", "bash", `{"command":"cat doc.txt"}`, toolOutcome{executed: true}, sink)
	call := provider.ToolCall{Name: "write_file", Arguments: fmt.Sprintf(`{"path":%q,"content":"totally new"}`, path)}
	if check := a.checkOperationEvidence(context.Background(), call, writeTool, ledger.ObservationBoundary()); check.Satisfied {
		t.Fatal("bash cat evidence must not authorize a whole-file overwrite (#9994/#9995)")
	}
}

// 6. A truncated bash result files nothing: the model never saw the whole
// stdout, so the read proves nothing.
func TestBashBackfillWithTruncatedResultFilesNothing(t *testing.T) {
	path := tl2250Fixture(t, 30)
	dir := filepath.Dir(path)
	bashTool, editTool, _ := tl2250Workspace(t, dir)
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := bashTool.Execute(ctx, json.RawMessage(`{"command":"cat doc.txt"}`)); err != nil {
		t.Fatal(err)
	}
	a, ledger := newEvidenceAgent(t, editTool, true)
	a.task.ledger = ledger
	recordBackfill(a, "c1", "bash", `{"command":"cat doc.txt"}`, toolOutcome{executed: true, truncated: true}, sink)
	if got := len(ledger.TextObservations()); got != 0 {
		t.Fatalf("observations = %d, want none: a truncated bash result never becomes read evidence", got)
	}
}

// 7. End-to-end (acceptance): read once, then five consecutive edits across
// the file with ZERO WRITE_EVIDENCE_MISSING — the read-back chain carries the
// gate between rounds.
func TestFiveConsecutiveEditsAfterOneReadNeedNoReRead(t *testing.T) {
	path := tl2250Fixture(t, 60)
	dir := filepath.Dir(path)
	editTool := readBackEditTool(t, dir)
	var turns [][]provider.Chunk
	turns = append(turns, []provider.Chunk{
		toolCallChunk("read", "read_file", fmt.Sprintf(`{"path":%q}`, path)), {Type: provider.ChunkDone},
	})
	targets := []string{"line-10 original", "line-20 original", "line-30 original", "line-40 original", "line-50 original"}
	for i, target := range targets {
		args, _ := json.Marshal(map[string]any{"path": path, "old_string": target, "new_string": strings.Replace(target, " original", " EDITED", 1)})
		turns = append(turns, []provider.Chunk{
			toolCallChunk(fmt.Sprintf("edit%d", i+1), "edit_file", string(args)), {Type: provider.ChunkDone},
		})
	}
	turns = append(turns, textTurn("Done."))
	a := newIncompleteReadTestAgent(&scriptedProvider{turns: turns}, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, editTool)
	if err := a.Run(withNoClosedLoop(context.Background()), "Edit the file five times."); err != nil {
		t.Fatal(err)
	}
	for i := range targets {
		id := fmt.Sprintf("edit%d", i+1)
		result := toolResultByID(a.Session(), id)
		if strings.Contains(result, "WRITE_EVIDENCE_MISSING") || strings.Contains(result, "evidence required") {
			t.Fatalf("%s was blocked by the evidence gate despite the read-back chain: %q", id, result)
		}
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "line-50 EDITED") {
		t.Fatalf("the fifth edit did not land: %q", got)
	}
}

// 8. End-to-end (acceptance): bash cat, then edit — no read_file in between.
func TestBashCatThenEditPassesTheGateEndToEnd(t *testing.T) {
	path := tl2250Fixture(t, 30)
	dir := filepath.Dir(path)
	bashTool, editTool, _ := tl2250Workspace(t, dir)
	p := &scriptedProvider{turns: [][]provider.Chunk{
		{toolCallChunk("cat", "bash", `{"command":"cat doc.txt"}`), {Type: provider.ChunkDone}},
		{toolCallChunk("edit", "edit_file", fmt.Sprintf(`{"path":%q,"old_string":"line-07 original","new_string":"line-07 EDITED"}`, path)), {Type: provider.ChunkDone}},
		textTurn("Done."),
	}}
	a := newIncompleteReadTestAgent(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, bashTool, editTool)
	if err := a.Run(withNoClosedLoop(context.Background()), "Cat then edit."); err != nil {
		t.Fatal(err)
	}
	result := toolResultByID(a.Session(), "edit")
	if strings.Contains(result, "WRITE_EVIDENCE_MISSING") || strings.Contains(result, "evidence required") {
		t.Fatalf("edit after bash cat was blocked: %q", result)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "line-07 EDITED") {
		t.Fatalf("the edit did not land: %q", got)
	}
}

// 9. End-to-end (acceptance): write_file, then edit — no read_file in between.
func TestWriteFileThenEditPassesTheGateEndToEnd(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc.txt")
	dir := filepath.Dir(path)
	_, editTool, writeTool := tl2250Workspace(t, dir)
	p := &scriptedProvider{turns: [][]provider.Chunk{
		{toolCallChunk("write", "write_file", fmt.Sprintf(`{"path":%q,"content":%q}`, path, tl2250FixtureText(30))), {Type: provider.ChunkDone}},
		{toolCallChunk("edit", "edit_file", fmt.Sprintf(`{"path":%q,"old_string":"line-11 original","new_string":"line-11 EDITED"}`, path)), {Type: provider.ChunkDone}},
		textTurn("Done."),
	}}
	a := newIncompleteReadTestAgent(p, incompleteReadBuiltin(t), NewSession("sys"), event.Discard, writeTool, editTool)
	if err := a.Run(withNoClosedLoop(context.Background()), "Write then edit."); err != nil {
		t.Fatal(err)
	}
	result := toolResultByID(a.Session(), "edit")
	if strings.Contains(result, "WRITE_EVIDENCE_MISSING") || strings.Contains(result, "evidence required") {
		t.Fatalf("edit after write_file was blocked: %q", result)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "line-11 EDITED") {
		t.Fatalf("the edit did not land: %q", got)
	}
}
