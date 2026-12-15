package builtin

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/sandbox"
	"reasonix/internal/tool"
)

// tl2250: the bash read backfill files read evidence only for the conservative
// read list (cat / head / tail / sed -n print / grep exit 0) as a single
// static, untruncated command. Every refusal is silent: a missed backfill just
// costs one read_file, while a wrongful one would authorize an edit the model
// never based on real content. The red evidence (an outside change still
// fails the write gate on every backfilled path) lives in
// internal/agent/readback_gate_tl2250_test.go.

func bashShellForReadBack(t *testing.T) sandbox.Shell {
	t.Helper()
	sh := sandbox.ResolveShell("bash", "", nil)
	if sh.Kind != sandbox.ShellBash {
		t.Skipf("bash read-back tests require bash, got %s", sh.Kind.String())
	}
	path := sh.Path
	if path == "" {
		path = "bash"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, path, "-c", "true").Run(); err != nil {
		t.Skipf("bash read-back tests require a runnable bash: %v", err)
	}
	sh.Path = path
	return sh
}

func TestClassifyBashReadWhitelist(t *testing.T) {
	full := bashReadWindow{full: true}
	cases := []struct {
		name   string
		argv   []string
		want   bashReadWindow
		wantOK bool
	}{
		{"cat", []string{"cat", "f.txt"}, full, true},
		{"cat -n", []string{"cat", "-n", "f.txt"}, full, true},
		{"cat --number", []string{"cat", "--number", "f.txt"}, full, true},
		{"cat two files", []string{"cat", "a.txt", "b.txt"}, bashReadWindow{}, false},
		{"cat stdin dash", []string{"cat", "-"}, bashReadWindow{}, false},
		{"cat no file", []string{"cat"}, bashReadWindow{}, false},
		{"cat bytes flag", []string{"cat", "-A", "f.txt"}, bashReadWindow{}, false},
		{"head -n 2", []string{"head", "-n", "2", "f.txt"}, bashReadWindow{headLines: 2}, true},
		{"head -2", []string{"head", "-2", "f.txt"}, bashReadWindow{headLines: 2}, true},
		{"head --lines=3", []string{"head", "--lines=3", "f.txt"}, bashReadWindow{headLines: 3}, true},
		{"head --lines 3", []string{"head", "--lines", "3", "f.txt"}, bashReadWindow{headLines: 3}, true},
		{"head -n 0", []string{"head", "-n", "0", "f.txt"}, bashReadWindow{}, false},
		{"head bytes", []string{"head", "-c", "8", "f.txt"}, bashReadWindow{}, false},
		{"head bytes long", []string{"head", "--bytes", "8", "f.txt"}, bashReadWindow{}, false},
		{"head two paths", []string{"head", "-n", "1", "a", "b"}, bashReadWindow{}, false},
		{"tail -n 4", []string{"tail", "-n", "4", "f.txt"}, bashReadWindow{tailLines: 4}, true},
		{"tail -4", []string{"tail", "-4", "f.txt"}, bashReadWindow{tailLines: 4}, true},
		// tail -n +5 means "from line 5 on" — a different anchor. Refuse.
		{"tail plus offset", []string{"tail", "-n", "+5", "f.txt"}, bashReadWindow{}, false},
		{"tail -n+5 glued", []string{"tail", "-n+5", "f.txt"}, bashReadWindow{}, false},
		{"sed print range", []string{"sed", "-n", "2,3p", "f.txt"}, bashReadWindow{spanStart: 2, spanEnd: 3}, true},
		{"sed print single", []string{"sed", "-n", "7p", "f.txt"}, bashReadWindow{spanStart: 7, spanEnd: 7}, true},
		{"sed without -n", []string{"sed", "2,3p", "f.txt"}, bashReadWindow{}, false},
		{"sed in-place", []string{"sed", "-i", "s/a/b/", "f.txt"}, bashReadWindow{}, false},
		{"sed -e script", []string{"sed", "-n", "-e", "2p", "f.txt"}, bashReadWindow{}, false},
		{"sed two paths", []string{"sed", "-n", "2p", "a", "b"}, bashReadWindow{}, false},
		{"sed regex address", []string{"sed", "-n", "/foo/p", "f.txt"}, bashReadWindow{}, false},
		{"sed d verb", []string{"sed", "-n", "2d", "f.txt"}, bashReadWindow{}, false},
		{"grep plain", []string{"grep", "needle", "f.txt"}, full, true},
		{"egrep plain", []string{"egrep", "needle", "f.txt"}, full, true},
		{"grep with flag", []string{"grep", "-n", "needle", "f.txt"}, bashReadWindow{}, false},
		{"grep recursive", []string{"grep", "-r", "needle", "."}, bashReadWindow{}, false},
		{"grep no path", []string{"grep", "needle"}, bashReadWindow{}, false},
		{"unknown command", []string{"python", "f.txt"}, bashReadWindow{}, false},
		{"bare path", []string{"f.txt"}, bashReadWindow{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := classifyBashRead(tc.argv)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("classifyBashRead(%v) = %+v,%v want %+v,%v", tc.argv, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

func TestBashBackfillSpanAnchors(t *testing.T) {
	cases := []struct {
		name          string
		w             bashReadWindow
		total         int
		wantStart     int
		wantEnd       int
		wantEmptySpan bool // plan outside the file: no observation at all
	}{
		{"full", bashReadWindow{full: true}, 5, 1, 5, false},
		{"head inside", bashReadWindow{headLines: 2}, 5, 1, 2, false},
		{"head past eof", bashReadWindow{headLines: 9}, 5, 1, 5, false},
		{"tail inside", bashReadWindow{tailLines: 2}, 5, 4, 5, false},
		{"tail past eof", bashReadWindow{tailLines: 9}, 5, 1, 5, false},
		{"sed inside", bashReadWindow{spanStart: 2, spanEnd: 4}, 5, 2, 4, false},
		{"sed past eof", bashReadWindow{spanStart: 2, spanEnd: 9}, 5, 2, 5, false},
		{"sed beyond file", bashReadWindow{spanStart: 40, spanEnd: 50}, 5, 40, 5, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start, end := bashBackfillSpan(tc.w, tc.total)
			if tc.wantEmptySpan {
				if !(start < 1 || end < start || end > tc.total) {
					t.Fatalf("plan %+v on %d lines = %d-%d, want it rejected as empty", tc.w, tc.total, start, end)
				}
				return
			}
			if start != tc.wantStart || end != tc.wantEnd {
				t.Fatalf("plan %+v on %d lines = %d-%d, want %d-%d", tc.w, tc.total, start, end, tc.wantStart, tc.wantEnd)
			}
		})
	}
}

// backfillFromCommand runs the real bash tool and returns the observation it
// filed for command (nil when nothing was filed).
func backfillFromCommand(t *testing.T, dir, command string) *tool.ReadBackObservation {
	t.Helper()
	sh := bashShellForReadBack(t)
	ctx, sink := tool.WithReadBackCollector(context.Background())
	// A read command resolves in milliseconds; the generous cap only absorbs
	// slow bash spawns on a loaded Windows host (a 5s cap turned into flaky
	// timeouts under load).
	b := bash{shell: sh, workDir: dir, timeout: 30 * time.Second}
	if _, err := b.Execute(ctx, argsJSON(t, map[string]any{"command": command})); err != nil {
		// The caller decides which commands may fail; report it.
		t.Fatalf("bash %q: %v", command, err)
	}
	if sink.Path == "" {
		return nil
	}
	return sink
}

func writeReadBackFixture(t *testing.T) string {
	t.Helper()
	body := strings.Repeat("line\n", 12) // 12 lines, last one "line"
	path := filepath.Join(t.TempDir(), "fixture.txt")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBashCatBackfillsWholeFile(t *testing.T) {
	path := writeReadBackFixture(t)
	obs := backfillFromCommand(t, filepath.Dir(path), "cat fixture.txt")
	if obs == nil {
		t.Fatal("cat of an untruncated file must file a read observation")
	}
	if obs.Path != path || obs.StartLine != 1 {
		t.Fatalf("observation = %+v, want the whole file at %s", obs, path)
	}
	if len(obs.LineHashes) != 12 || !obs.WindowOnly {
		t.Fatalf("observation hashes=%d windowOnly=%v, want 12 line hashes marked WindowOnly", len(obs.LineHashes), obs.WindowOnly)
	}
	if obs.EvidenceStartLine != 0 || len(obs.EvidenceLineHashes) != 0 {
		t.Fatalf("bash backfill must use the rendered window face, not the whole-content evidence face: %+v", obs)
	}
	if obs.Snapshot == "" {
		t.Fatal("backfilled evidence must bind a content snapshot for stale detection")
	}
}

func TestBashRangeReadsBackfillTheirWindow(t *testing.T) {
	path := writeReadBackFixture(t)
	dir := filepath.Dir(path)
	cases := []struct {
		name      string
		command   string
		wantStart int
		wantEnd   int
	}{
		{"head", "head -n 2 fixture.txt", 1, 2},
		{"head glued", "head -2 fixture.txt", 1, 2},
		{"tail", "tail -n 2 fixture.txt", 11, 12},
		{"sed", "sed -n '2,3p' fixture.txt", 2, 3},
		{"grep exit zero", "grep line fixture.txt", 1, 12},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			obs := backfillFromCommand(t, dir, tc.command)
			if obs == nil {
				t.Fatalf("%q must file a read observation", tc.command)
			}
			if obs.StartLine != tc.wantStart || obs.StartLine+len(obs.LineHashes)-1 != tc.wantEnd {
				t.Fatalf("%q filed lines %d..%d, want %d..%d", tc.command, obs.StartLine, obs.StartLine+len(obs.LineHashes)-1, tc.wantStart, tc.wantEnd)
			}
			if !obs.WindowOnly {
				t.Fatalf("%q observation must stay WindowOnly", tc.command)
			}
		})
	}
}

func TestBashNonReadCommandsFileNothing(t *testing.T) {
	path := writeReadBackFixture(t)
	dir := filepath.Dir(path)
	cases := []struct {
		name    string
		command string
		fails   bool // exit != 0: the Execute error itself already blocks filing
	}{
		{"pipe", "cat fixture.txt | head -n 2", false},
		{"redirect out", "cat fixture.txt > out.txt", false},
		{"two files", "cat fixture.txt fixture.txt", false},
		{"glob", "cat *.txt", false},
		{"bytes cut", "head -c 5 fixture.txt", false},
		{"subshell", "echo x; cat fixture.txt", false},
		{"assignment prefix", "T=1 cat fixture.txt", false},
		{"grep no match exits one", "grep absent-string fixture.txt", true},
		{"missing file", "cat missing.txt", true},
		{"writer command", "sed -i 's/line/line/' fixture.txt", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sh := bashShellForReadBack(t)
			ctx, sink := tool.WithReadBackCollector(context.Background())
			b := bash{shell: sh, workDir: dir, timeout: 30 * time.Second}
			_, err := b.Execute(ctx, argsJSON(t, map[string]any{"command": tc.command}))
			if tc.fails {
				if err == nil {
					t.Fatalf("%q was expected to fail", tc.command)
				}
			} else if err != nil {
				t.Fatalf("%q: %v", tc.command, err)
			}
			if sink.Path != "" {
				t.Fatalf("%q filed read evidence (%s lines %d), want nothing", tc.command, sink.Path, sink.StartLine)
			}
		})
	}
}

func TestBashBackfillRefusesTruncatedOutput(t *testing.T) {
	ctx, sink := tool.WithReadBackCollector(context.Background())
	// The 10 MiB collector marker: the model never saw the whole stdout, so
	// nothing about the file is proven regardless of the command shape.
	out := "line\n" + "\n\n...[shell output truncated at 10 MiB; showing the final 64 KiB]...\n\n"
	backfillBashReadEvidence(ctx, "cat f.txt", t.TempDir(), out)
	if sink.Path != "" {
		t.Fatal("truncated stdout must not become read evidence")
	}
}

func TestBashBackfillSkipsAbsentFile(t *testing.T) {
	ctx, sink := tool.WithReadBackCollector(context.Background())
	backfillBashReadEvidence(ctx, "cat gone.txt", t.TempDir(), "")
	if sink.Path != "" {
		t.Fatal("a missing file must not be backfilled")
	}
}
