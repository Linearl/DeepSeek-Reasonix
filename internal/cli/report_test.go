package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/config"
	"reasonix/internal/contracts"
	"reasonix/internal/crashreport"
	"reasonix/internal/i18n"
)

func isolateCLIReports(t *testing.T) string {
	t.Helper()
	i18n.DetectLanguage("en")
	t.Cleanup(func() { i18n.DetectLanguage("en") })
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	t.Setenv("REASONIX_SAFE_MODE", "")
	t.Chdir(t.TempDir())
	return home
}

func captureCLIReport(t *testing.T, home string) crashreport.Pending {
	t.Helper()
	if err := crashreport.CapturePanic(home, "v1.20.0", "private panic value", []byte("goroutine 1 [running]:\nreasonix.run()\n\t/Users/alice/reasonix/main.go:12")); err != nil {
		t.Fatal(err)
	}
	pending, err := crashreport.Load(home, "")
	if err != nil {
		t.Fatal(err)
	}
	return pending
}

// writeReportEndpointConfig seeds the user config with a crash_report_endpoint
// base (tl2262). The default (empty) keeps every send path fail-closed, so
// tests that exercise the actual send/prompt flow must configure one first.
func writeReportEndpointConfig(t *testing.T, home, base string) {
	t.Helper()
	path := config.UserConfigPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	body := ""
	if base != "" {
		body = "[telemetry]\ncrash_report_endpoint = \"" + base + "\"\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestReportCommandPreviewDoesNotSendNonInteractive(t *testing.T) {
	home := isolateCLIReports(t)
	pending := captureCLIReport(t, home)
	previous := sendCLIReport
	t.Cleanup(func() { sendCLIReport = previous })
	sendCLIReport = func(context.Context, crashreport.Report, contracts.ProxySpec, string) error {
		t.Fatal("non-interactive preview attempted upload")
		return nil
	}

	var out, errOut bytes.Buffer
	if rc := reportCommandWithIO(nil, false, strings.NewReader("y\n"), &out, &errOut); rc != 0 {
		t.Fatalf("report rc=%d stderr=%q", rc, errOut.String())
	}
	if !strings.Contains(out.String(), pending.ID) || !strings.Contains(out.String(), "Preview only") || !strings.Contains(out.String(), "<path>/main.go:12") {
		t.Fatalf("preview output:\n%s", out.String())
	}
	if _, err := crashreport.Load(home, pending.ID); err != nil {
		t.Fatalf("preview removed report: %v", err)
	}
}

func TestReportCommandInteractiveConfirmationSendsAndDeletes(t *testing.T) {
	home := isolateCLIReports(t)
	writeReportEndpointConfig(t, home, "https://collect.example.test")
	pending := captureCLIReport(t, home)
	previous := sendCLIReport
	t.Cleanup(func() { sendCLIReport = previous })
	calls := 0
	sendCLIReport = func(_ context.Context, report crashreport.Report, _ contracts.ProxySpec, endpoint string) error {
		calls++
		if report.Source != "cli.go" {
			t.Fatalf("report=%+v", report)
		}
		if endpoint != "https://collect.example.test/v1/report" {
			t.Fatalf("endpoint = %q, want configured base + /v1/report", endpoint)
		}
		return nil
	}

	var out, errOut bytes.Buffer
	if rc := reportCommandWithIO(nil, true, strings.NewReader("y\n"), &out, &errOut); rc != 0 {
		t.Fatalf("report rc=%d stderr=%q", rc, errOut.String())
	}
	if calls != 1 || !strings.Contains(out.String(), "[y/N]") || !strings.Contains(out.String(), "Sent CLI crash report") {
		t.Fatalf("calls=%d output=%q", calls, out.String())
	}
	if _, err := crashreport.Load(home, pending.ID); !errors.Is(err, crashreport.ErrNoReports) {
		t.Fatalf("sent report remains: %v", err)
	}
}

func TestReportCommandFailedSendKeepsReport(t *testing.T) {
	home := isolateCLIReports(t)
	writeReportEndpointConfig(t, home, "https://collect.example.test")
	pending := captureCLIReport(t, home)
	previous := sendCLIReport
	t.Cleanup(func() { sendCLIReport = previous })
	sendCLIReport = func(context.Context, crashreport.Report, contracts.ProxySpec, string) error {
		return errors.New("offline")
	}

	var out, errOut bytes.Buffer
	if rc := reportCommandWithIO([]string{"send", pending.ID}, false, strings.NewReader(""), &out, &errOut); rc != 1 {
		t.Fatalf("send rc=%d", rc)
	}
	if !strings.Contains(errOut.String(), "kept") {
		t.Fatalf("stderr=%q", errOut.String())
	}
	if _, err := crashreport.Load(home, pending.ID); err != nil {
		t.Fatalf("failed send removed report: %v", err)
	}
}

func TestLegacySafeModeEnvDoesNotBlockReportSendOrDelete(t *testing.T) {
	home := isolateCLIReports(t)
	writeReportEndpointConfig(t, home, "https://collect.example.test")
	pending := captureCLIReport(t, home)
	t.Setenv("REASONIX_SAFE_MODE", "1")
	previous := sendCLIReport
	t.Cleanup(func() { sendCLIReport = previous })
	calls := 0
	sendCLIReport = func(context.Context, crashreport.Report, contracts.ProxySpec, string) error {
		calls++
		return nil
	}

	var out, errOut bytes.Buffer
	if rc := reportCommandWithIO([]string{"send", pending.ID}, false, strings.NewReader(""), &out, &errOut); rc != 0 {
		t.Fatalf("legacy-env send rc=%d stderr=%q", rc, errOut.String())
	}
	if calls != 1 {
		t.Fatalf("report upload calls=%d, want 1", calls)
	}
	pending = captureCLIReport(t, home)
	out.Reset()
	errOut.Reset()
	if rc := reportCommandWithIO([]string{"delete", pending.ID}, false, strings.NewReader(""), &out, &errOut); rc != 0 {
		t.Fatalf("legacy-env delete rc=%d stderr=%q", rc, errOut.String())
	}
}

// TestReportSendWithoutEndpointFailsClosedAndKeepsReport pins the tl2262 gate:
// with the default empty crash_report_endpoint the send subcommand must not
// build a client at all — it explains the missing endpoint, exits 0, and the
// local report survives.
func TestReportSendWithoutEndpointFailsClosedAndKeepsReport(t *testing.T) {
	home := isolateCLIReports(t)
	pending := captureCLIReport(t, home)
	previous := sendCLIReport
	t.Cleanup(func() { sendCLIReport = previous })
	sendCLIReport = func(context.Context, crashreport.Report, contracts.ProxySpec, string) error {
		t.Fatal("send attempted an upload without a configured endpoint")
		return nil
	}

	var out, errOut bytes.Buffer
	if rc := reportCommandWithIO([]string{"send", pending.ID}, false, strings.NewReader(""), &out, &errOut); rc != 0 {
		t.Fatalf("endpoint-less send rc=%d stderr=%q", rc, errOut.String())
	}
	if !strings.Contains(out.String(), i18n.M.ReportEndpointUnconfigured) {
		t.Fatalf("endpoint-less send output missing explanation: %q", out.String())
	}
	if _, err := crashreport.Load(home, pending.ID); err != nil {
		t.Fatalf("endpoint-less send removed report: %v", err)
	}
}

// TestReportPreviewSkipsPromptWithoutEndpoint: the interactive preview must
// never ask "send?" when there is no endpoint to send to.
func TestReportPreviewSkipsPromptWithoutEndpoint(t *testing.T) {
	home := isolateCLIReports(t)
	pending := captureCLIReport(t, home)
	previous := sendCLIReport
	t.Cleanup(func() { sendCLIReport = previous })
	sendCLIReport = func(context.Context, crashreport.Report, contracts.ProxySpec, string) error {
		t.Fatal("preview attempted an upload without a configured endpoint")
		return nil
	}

	var out, errOut bytes.Buffer
	if rc := reportCommandWithIO(nil, true, strings.NewReader("y\n"), &out, &errOut); rc != 0 {
		t.Fatalf("endpoint-less preview rc=%d stderr=%q", rc, errOut.String())
	}
	if strings.Contains(out.String(), i18n.M.ReportSendPrompt) {
		t.Fatalf("endpoint-less preview still asked the send prompt: %q", out.String())
	}
	if !strings.Contains(out.String(), i18n.M.ReportEndpointUnconfigured) {
		t.Fatalf("endpoint-less preview missing explanation: %q", out.String())
	}
	if _, err := crashreport.Load(home, pending.ID); err != nil {
		t.Fatalf("endpoint-less preview removed report: %v", err)
	}
}

func TestReportCommandListShowAndNoReports(t *testing.T) {
	home := isolateCLIReports(t)
	pending := captureCLIReport(t, home)
	var out, errOut bytes.Buffer
	if rc := reportCommandWithIO([]string{"list"}, false, strings.NewReader(""), &out, &errOut); rc != 0 || !strings.Contains(out.String(), pending.ID) {
		t.Fatalf("list rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	out.Reset()
	if rc := reportCommandWithIO([]string{"show", pending.ID}, false, strings.NewReader(""), &out, &errOut); rc != 0 || !strings.Contains(out.String(), `"source": "cli.go"`) {
		t.Fatalf("show rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
	if err := crashreport.Remove(home, pending.ID); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if rc := reportCommandWithIO(nil, false, strings.NewReader(""), &out, &errOut); rc != 0 || !strings.Contains(out.String(), "No pending") {
		t.Fatalf("empty rc=%d out=%q err=%q", rc, out.String(), errOut.String())
	}
}
