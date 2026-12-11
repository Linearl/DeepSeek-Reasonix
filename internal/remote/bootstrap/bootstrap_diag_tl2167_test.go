package bootstrap

// tl2167 diagnostic-path tests: the NAS "permission denied" report could not
// be located because (a) desktop.log had zero bootstrap lines and (b) the
// background-fork launch command always exits 0, so a remote-side exec
// failure surfaced only as an opaque 20s port-file timeout. These tests pin
// the recovery: the serve log tail is mined for the original failure line,
// and a command-level permission denied never masquerades as an auth error.

import (
	"log/slog"
	"strings"
	"testing"
)

// TestPickDiagnosticLinesExtractsPermissionDenied pins the mining contract on
// the exact failure shape reported from the NAS: the remote shell writes
// "Permission denied" into the redirected serve log when the binary or its
// working directory is inaccessible.
func TestPickDiagnosticLinesExtractsPermissionDenied(t *testing.T) {
	tail := []byte(`bash: line 1: /home/yjc121/reasonix/reasonix: Permission denied
mkdir: cannot create directory '/home/yjc121/work': File exists
2026/12/11 10:00:00 serve listening on 127.0.0.1:12345
`)
	got := pickDiagnosticLines(tail)
	if got == "" {
		t.Fatal("expected diagnostic lines, got empty")
	}
	if !strings.Contains(got, "Permission denied") {
		t.Fatalf("permission denied line not extracted: %q", got)
	}
	if !strings.Contains(got, "cannot create directory") {
		t.Fatalf("cannot-execute line not extracted: %q", got)
	}
	if strings.Contains(got, "listening on") {
		t.Fatalf("benign line leaked into diagnostics: %q", got)
	}
	if len(strings.Split(got, " | ")) > 5 {
		t.Fatalf("diagnostic lines not capped: %q", got)
	}
}

func TestPickDiagnosticLinesEmptyAndBenign(t *testing.T) {
	if got := pickDiagnosticLines(nil); got != "" {
		t.Fatalf("nil tail should mine nothing, got %q", got)
	}
	if got := pickDiagnosticLines([]byte("all clear\nnothing wrong here\n")); got != "" {
		t.Fatalf("benign tail should mine nothing, got %q", got)
	}
}

// TestLaunchDiagnosticsSuffixOnlyWhenServeLogHasContent keeps the error string
// free of a dangling marker when the serve log is missing or benign.
func TestLaunchDiagnosticsSuffixOnlyWhenServeLogHasContent(t *testing.T) {
	if suffix := (launchDiagnostics{}).serveLogSuffix(); suffix != "" {
		t.Fatalf("empty diagnostics should produce no suffix, got %q", suffix)
	}
	d := launchDiagnostics{serveLogTail: "bash: /x/reasonix: Permission denied"}
	if suffix := d.serveLogSuffix(); !strings.Contains(suffix, "Permission denied") {
		t.Fatalf("suffix should carry the serve log line, got %q", suffix)
	}
}

// TestEnsureLogFields pins the log-line field contract: host first, plus the
// caller-supplied key/values.
func TestEnsureLogFields(t *testing.T) {
	var buf strings.Builder
	oldDefault := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(oldDefault) })

	opts := Options{LogTag: "nas-box"}
	opts.ensureLog(slog.LevelWarn, "bootstrap: launch exec failed", "cmd", "nohup", "exit_code", 1)
	out := buf.String()
	for _, want := range []string{"host=nas-box", "cmd=nohup", "exit_code=1", "bootstrap: launch exec failed"} {
		if !strings.Contains(out, want) {
			t.Fatalf("log line missing %q in: %s", want, out)
		}
	}

	buf.Reset()
	(Options{}).ensureLog(slog.LevelWarn, "bootstrap: uname exec failed", "cmd", "uname -sm")
	if !strings.Contains(buf.String(), "host=host") {
		t.Fatalf("empty LogTag should fall back to host=host, got: %s", buf.String())
	}
}
