package builtin

import (
	"context"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/jobs"
	"reasonix/internal/sandbox"
)

// capturingSink records emitted events so tests can assert the completion
// notification rode the same channel as explicit background jobs.
type capturingSink struct {
	events []event.Event
}

func (s *capturingSink) Emit(ev event.Event) {
	s.events = append(s.events, ev)
}

func (s *capturingSink) backgroundJobFinished() bool {
	for _, ev := range s.events {
		if ev.Code == event.NoticeCodeBackgroundJobFinished {
			return true
		}
	}
	return false
}

func migrationTestShell(t *testing.T) sandbox.Shell {
	t.Helper()
	return sandbox.ResolveShell("", "", nil)
}

func migrationSleepCommand(sh sandbox.Shell, echo string) string {
	if sh.Kind == sandbox.ShellPowerShell {
		return "Start-Sleep -Seconds 8; Write-Output " + echo
	}
	return "sleep 8; echo " + echo
}

func waitForMigrationJob(t *testing.T, jm *jobs.Manager, session, jobID string) (string, jobs.Status) {
	t.Helper()
	// OutputForSession is an incremental read (it consumes the offset), so the
	// polls must accumulate like repeated bash_output calls would.
	var acc strings.Builder
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		text, status, ok := jm.OutputForSession(session, jobID)
		if ok {
			acc.WriteString(text)
			if status != jobs.Running {
				return acc.String(), status
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("job %s did not finish within 60s", jobID)
	return "", ""
}

// tl1982 acceptance 1 + 3 + 5: the budget elapses while the command still
// runs, the call returns the zcode-shaped message with the timeout and job ID
// immediately, and the command is NOT killed — it finishes later and the job
// captures its full output. One budget means one migration: a second
// timeout kill would lose the tail output.
func TestBashTimeoutMigratesToBackground(t *testing.T) {
	sh := migrationTestShell(t)
	jm := jobs.NewManager(event.Discard)
	ctx := jobs.WithSession(jobs.WithManager(context.Background(), jm), "sess-migration")
	b := byName(Workspace{Dir: t.TempDir()}.Tools())["bash"]

	start := time.Now()
	out, err := b.Execute(ctx, argsJSON(t, map[string]any{
		"command": migrationSleepCommand(sh, "migrated-ok"),
		"timeout": 2000,
	}))
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("migration must not surface an error: %v (out=%q)", err, out)
	}
	if !strings.Contains(out, "did not complete within its 2s timeout") {
		t.Fatalf("message must carry the effective timeout, got %q", out)
	}
	if !strings.Contains(out, "(ID: bash-") {
		t.Fatalf("message must carry the background job ID, got %q", out)
	}
	jobID := betweenIDs(t, out)
	if elapsed > 8*time.Second {
		t.Fatalf("foreground call must return at the budget, took %v", elapsed)
	}

	text, status := waitForMigrationJob(t, jm, "sess-migration", jobID)
	if status != jobs.Done {
		t.Fatalf("migrated job status = %s, want done (text=%q)", status, text)
	}
	if !strings.Contains(text, "migrated-ok") {
		t.Fatalf("migrated job output lost the command tail (second kill?): %q", text)
	}
}

// tl1982 acceptance 2: the migrated job's output is readable through the same
// bash_output channel (OutputForSession) and the completion notice is emitted
// on the manager's event sink exactly like explicit background jobs.
func TestBashTimeoutMigrationCompletesWithNotice(t *testing.T) {
	sh := migrationTestShell(t)
	sink := &capturingSink{}
	jm := jobs.NewManager(sink)
	ctx := jobs.WithSession(jobs.WithManager(context.Background(), jm), "sess-notice")
	b := byName(Workspace{Dir: t.TempDir()}.Tools())["bash"]

	out, err := b.Execute(ctx, argsJSON(t, map[string]any{
		"command": migrationSleepCommand(sh, "notice-ok"),
		"timeout": 2000,
	}))
	if err != nil {
		t.Fatalf("migration must not surface an error: %v", err)
	}
	jobID := betweenIDs(t, out)

	text, status := waitForMigrationJob(t, jm, "sess-notice", jobID)
	if status != jobs.Done || !strings.Contains(text, "notice-ok") {
		t.Fatalf("job status=%s text=%q, want done with notice-ok", status, text)
	}
	if !sink.backgroundJobFinished() {
		t.Fatalf("completion notice missing on the event sink (events=%d)", len(sink.events))
	}
}

// tl1982 acceptance 6: a cd-mutating command carries the cwd note in the
// migration message, aligned with zcode's semantics.
func TestBashTimeoutMigrationNotesCwdForDirectoryChanges(t *testing.T) {
	if sandbox.ResolveShell("", "", nil).Kind != sandbox.ShellBash {
		t.Skip("cd detection analyzes POSIX syntax only (listed platform skip)")
	}
	jm := jobs.NewManager(event.Discard)
	ctx := jobs.WithSession(jobs.WithManager(context.Background(), jm), "sess-cwd")
	b := byName(Workspace{Dir: t.TempDir()}.Tools())["bash"]

	out, err := b.Execute(ctx, argsJSON(t, map[string]any{
		"command": "cd . ; sleep 8 ; echo cd-ok",
		"timeout": 2000,
	}))
	if err != nil {
		t.Fatalf("migration must not surface an error: %v", err)
	}
	if !strings.Contains(out, "Session cwd remains") {
		t.Fatalf("cd command must carry the cwd note, got %q", out)
	}
	jobID := betweenIDs(t, out)
	waitForMigrationJob(t, jm, "sess-cwd", jobID)
}

// 破坏即红对偶 (tl1982 acceptance 6): a command that does not change directory
// must not carry the cwd note.
func TestBashTimeoutMigrationNoCwdNoteWithoutCd(t *testing.T) {
	jm := jobs.NewManager(event.Discard)
	ctx := jobs.WithSession(jobs.WithManager(context.Background(), jm), "sess-nocwd")
	b := byName(Workspace{Dir: t.TempDir()}.Tools())["bash"]

	out, err := b.Execute(ctx, argsJSON(t, map[string]any{
		"command": migrationSleepCommand(migrationTestShell(t), "plain-ok"),
		"timeout": 2000,
	}))
	if err != nil {
		t.Fatalf("migration must not surface an error: %v", err)
	}
	if strings.Contains(out, "Session cwd remains") {
		t.Fatalf("non-cd command must not carry the cwd note, got %q", out)
	}
	jobID := betweenIDs(t, out)
	waitForMigrationJob(t, jm, "sess-nocwd", jobID)
}

// tl1982 acceptance 4 (破坏即红对偶): an explicit run_in_background call is a
// background job from the first millisecond — the timeout argument must not
// kill it at the budget and its result must still be collected normally.
func TestExplicitBackgroundIgnoresTimeoutBudget(t *testing.T) {
	sh := migrationTestShell(t)
	jm := jobs.NewManager(event.Discard)
	ctx := jobs.WithSession(jobs.WithManager(context.Background(), jm), "sess-explicit")
	b := byName(Workspace{Dir: t.TempDir()}.Tools())["bash"]

	out, err := b.Execute(ctx, argsJSON(t, map[string]any{
		"command":           migrationSleepCommand(sh, "explicit-ok"),
		"timeout":           500,
		"run_in_background": true,
	}))
	if err != nil {
		t.Fatalf("explicit background start failed: %v", err)
	}
	if !strings.Contains(out, "Started background job") {
		t.Fatalf("explicit background start message changed, got %q", out)
	}
	jobID := betweenIDs(t, out)

	text, status := waitForMigrationJob(t, jm, "sess-explicit", jobID)
	if status != jobs.Done || !strings.Contains(text, "explicit-ok") {
		t.Fatalf("explicit background job status=%s text=%q, want done with explicit-ok (timeout must not kill it)", status, text)
	}
}

// betweenIDs extracts the bash-N job ID from a migration or background-start
// message.
func betweenIDs(t *testing.T, msg string) string {
	t.Helper()
	marker := "(ID: "
	if i := strings.Index(msg, marker); i >= 0 {
		rest := msg[i+len(marker):]
		if j := strings.Index(rest, ")"); j >= 0 {
			return strings.TrimSpace(rest[:j])
		}
	}
	if i := strings.Index(msg, "bash-"); i >= 0 {
		rest := msg[i:]
		end := strings.IndexFunc(rest, func(r rune) bool {
			return r != '-' && (r < '0' || r > '9') && (r < 'a' || r > 'z')
		})
		if end >= 0 {
			return rest[:end]
		}
	}
	t.Fatalf("no job id in message: %q", msg)
	return ""
}

func TestCommandChangesDirectory(t *testing.T) {
	cases := []struct {
		command string
		want    bool
	}{
		{"cd /tmp && sleep 5", true},
		{"pushd /tmp; sleep 5", true},
		{"popd", true},
		{"chdir /tmp", true},
		{"command cd /tmp", true},
		{"sleep 5", false},
		{"echo cd", false},
		{"grep cd file.txt", false},
		{"mkdir -p x && cp a b", false},
	}
	for _, c := range cases {
		if got := commandChangesDirectory(c.command); got != c.want {
			t.Fatalf("commandChangesDirectory(%q) = %v, want %v", c.command, got, c.want)
		}
	}
}
