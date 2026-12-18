package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/tool"
)

// tl2328 (issue#128): the Execute-path WRITE_EVIDENCE_STALE rejections (the
// exact card shape issue#128 shows a weak model escaping only by trial and
// error) must carry the numbered step-form recovery section, not just the
// one-clause guidance. Reverting to pure-conceptual copy fails here (破坏即红).

func requireBuiltinRecoverySteps(t *testing.T, msg string) {
	t.Helper()
	if !strings.Contains(msg, "recovery steps:") {
		t.Fatalf("error message carries no step-form recovery section (tl2328): %q", msg)
	}
	for _, marker := range []string{"\n1. ", "\n2. ", "\n3. "} {
		if !strings.Contains(msg, marker) {
			t.Fatalf("recovery steps block is missing %q: %q", marker, msg)
		}
	}
}

// The issue#128 first-card form: the stale read-evidence preflight rejection
// the edit tools surface while reading their source ("source differs from the
// read-evidence preflight; re-read the file, then retry this operation").
func TestEditSourceStalePreflightCarriesRecoverySteps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("alpha\nbeta\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := tool.WithExpectedWriteSource(context.Background(), tool.EvidenceTargetInfo{
		Path: path, SourceTextDigest: digestText("stale expectation"),
	})
	_, err := readEditSource(ctx, nil, path)
	if err == nil {
		t.Fatal("fixture: expected a stale preflight rejection")
	}
	requireBuiltinRecoverySteps(t, err.Error())
}

// assertUnchanged (publish.go) re-checks the source identity on every
// structured write; its stale rejection must carry steps too.
func TestAssertUnchangedCarriesRecoverySteps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte("current\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src := editSource{id: overlayIdentity("stale content")}
	err := src.assertUnchanged(context.Background(), nil, path)
	if err == nil {
		t.Fatal("fixture: expected a stale rejection")
	}
	requireBuiltinRecoverySteps(t, err.Error())
}

// move_file's changed-source rejection must carry steps as well.
func TestMoveSourceStaleCarriesRecoverySteps(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source")
	if err := os.WriteFile(src, []byte{0, 1, 2, 3}, 0o600); err != nil {
		t.Fatal(err)
	}
	m := moveFile{workDir: dir}
	args := json.RawMessage(`{"source_path":"source","destination_path":"dest"}`)
	info, err := m.DeclareEvidenceTarget(context.Background(), args)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte{3, 2, 1, 0}, 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = m.Execute(tool.WithExpectedWriteSource(context.Background(), info), args)
	var opErr *tool.OperationError
	if !errors.As(err, &opErr) || opErr.Diagnostic.Code != tool.WriteEvidenceStale {
		t.Fatalf("fixture: expected a stale move rejection: %v", err)
	}
	requireBuiltinRecoverySteps(t, err.Error())
}
