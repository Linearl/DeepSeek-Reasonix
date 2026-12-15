package builtin

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/tool"
)

// TestWriteFileDeclaresWholeFileEvidenceOnlyForOverwrites pins the rule that a
// brand-new file needs no prior-content evidence while an overwrite does.
func TestWriteFileDeclaresWholeFileEvidenceOnlyForOverwrites(t *testing.T) {
	dir := t.TempDir()
	existing := filepath.Join(dir, "a.txt")
	if err := os.WriteFile(existing, []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := writeFile{workDir: dir}

	info, err := w.DeclareEvidenceTarget(context.Background(), json.RawMessage(`{"path":"a.txt","content":"y"}`))
	if err != nil {
		t.Fatalf("overwrite declaration: %v", err)
	}
	if !info.WholeFile || info.Path != existing {
		t.Fatalf("overwrite target = %+v, want whole-file at %s", info, existing)
	}

	info, err = w.DeclareEvidenceTarget(context.Background(), json.RawMessage(`{"path":"new.txt","content":"y"}`))
	if err != nil {
		t.Fatalf("creation declaration: %v", err)
	}
	if info.WholeFile {
		t.Fatalf("creating a new file must not require prior content: %+v", info)
	}
	if info.Path != filepath.Join(dir, "new.txt") {
		t.Fatalf("creation target path = %q", info.Path)
	}
}

func TestWriteFileDeclareEvidenceTargetRejectsMissingPath(t *testing.T) {
	w := writeFile{workDir: t.TempDir()}
	if _, err := w.DeclareEvidenceTarget(context.Background(), json.RawMessage(`{"content":"y"}`)); err == nil {
		t.Fatal("a write without a path must not declare a target")
	}
}

// tl2250: a successful write_file files the WHOLE content it just wrote as
// fresh read evidence (not WindowOnly — the model authored every line), so
// the next same-file edit or overwrite passes the gate without a re-read. A
// no-op write (identical content) and a failed write file nothing.
func TestWriteFileSuccessFilesWholeContentEvidence(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	w := writeFile{workDir: dir}
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := w.Execute(ctx, argsJSON(t, map[string]any{"path": path, "content": "alpha\nbeta\ngamma\n"})); err != nil {
		t.Fatal(err)
	}
	if sink.Path != path {
		t.Fatalf("observation path = %q, want %q", sink.Path, path)
	}
	if sink.EvidenceStartLine != 1 || len(sink.EvidenceLineHashes) != 3 {
		t.Fatalf("evidence face = start %d, %d hashes; want the whole 3-line content", sink.EvidenceStartLine, len(sink.EvidenceLineHashes))
	}
	if sink.WindowOnly {
		t.Fatal("write_file authored the whole content — its evidence must not be WindowOnly")
	}
	if sink.Snapshot == "" {
		t.Fatal("the write evidence must bind the post-write snapshot for stale detection")
	}

	// A no-op write changes nothing and files nothing.
	ctx2, sink2 := tool.WithReadBackCollector(context.Background())
	if _, err := w.Execute(ctx2, argsJSON(t, map[string]any{"path": path, "content": "alpha\nbeta\ngamma\n"})); err != nil {
		t.Fatal(err)
	}
	if sink2.Path != "" {
		t.Fatal("a no-op write must not file evidence")
	}

	// A failed write never becomes evidence. write_file creates parent
	// directories by design, so the failure shape here is a target that is an
	// existing directory.
	failing := filepath.Join(dir, "sub")
	if err := os.Mkdir(failing, 0o755); err != nil {
		t.Fatal(err)
	}
	ctx3, sink3 := tool.WithReadBackCollector(context.Background())
	if _, err := w.Execute(ctx3, argsJSON(t, map[string]any{"path": failing, "content": "x\n"})); err == nil {
		t.Fatal("write onto an existing directory must fail")
	}
	if sink3.Path != "" {
		t.Fatal("a failed write must not file evidence")
	}
}

func TestWriteFileEvidenceFaceMatchesFollowUpDeclaration(t *testing.T) {
	// The snapshot derivation must match what a follow-up edit's evidence
	// declaration computes, otherwise the filed evidence never satisfies the
	// gate. Same invariant as readback_test.go, on the write_file route.
	dir := t.TempDir()
	path := filepath.Join(dir, "a.txt")
	w := writeFile{workDir: dir}
	ctx, sink := tool.WithReadBackCollector(context.Background())
	if _, err := w.Execute(ctx, argsJSON(t, map[string]any{"path": path, "content": "alpha\nbeta\n"})); err != nil {
		t.Fatal(err)
	}
	info, err := w.DeclareEvidenceTarget(context.Background(), argsJSON(t, map[string]any{"path": path, "content": "alpha\nCHANGED\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if info.Snapshot == "" || info.Snapshot != sink.Snapshot {
		t.Fatalf("declaration snapshot %q != filed evidence snapshot %q", info.Snapshot, sink.Snapshot)
	}
}
