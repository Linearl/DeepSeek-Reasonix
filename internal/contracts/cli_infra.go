package contracts

import (
	"context"
	"os/exec"

	"reasonix/internal/crashreport"
	"reasonix/internal/filelock"
	"reasonix/internal/gitcmd"
	"reasonix/internal/projectiondb"
	"reasonix/internal/secrets"
)

type (
	ProjectionInspection = projectiondb.Inspection
	CrashReport          = crashreport.Report
	PendingCrashReport   = crashreport.Pending
)

var (
	ErrNoCrashReports           = crashreport.ErrNoReports
	ErrCrashReportEndpointUnset = crashreport.ErrEndpointUnconfigured
)

func InspectProjection(ctx context.Context, path string) ProjectionInspection {
	return projectiondb.Inspect(ctx, path)
}

func Redact(s string) string { return secrets.Redact(s) }

func ProcessEnv() []string { return secrets.ProcessEnv() }

func GitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	return gitcmd.Command(ctx, dir, args...)
}

func AcquireFileLock(ctx context.Context, path string) (func(), error) {
	return filelock.Acquire(ctx, path)
}

func ListCrashReports(home string) ([]PendingCrashReport, error) {
	return crashreport.List(home)
}

func LoadCrashReport(home, id string) (PendingCrashReport, error) {
	return crashreport.Load(home, id)
}

func PreviewCrashReport(report CrashReport) ([]byte, error) {
	return crashreport.Preview(report)
}

func SendCrashReport(ctx context.Context, report CrashReport, proxy ProxySpec, endpoint string) error {
	return crashreport.Send(ctx, report, proxy, endpoint)
}

func RemoveCrashReport(home, id string) error { return crashreport.Remove(home, id) }
