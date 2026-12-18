package contracts

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"reasonix/internal/crashreport"
	"reasonix/internal/filelock"
	"reasonix/internal/gitcmd"
	"reasonix/internal/projectiondb"
	"reasonix/internal/secrets"
)

func TestCLIInfrastructureFacadeDelegates(t *testing.T) {
	ctx := context.Background()
	projectionPath := filepath.Join(t.TempDir(), "projection.db")
	if got, want := InspectProjection(ctx, projectionPath), projectiondb.Inspect(ctx, projectionPath); !reflect.DeepEqual(got, want) {
		t.Fatalf("InspectProjection = %#v, want %#v", got, want)
	}

	if got, want := Redact("token=secret-value"), secrets.Redact("token=secret-value"); got != want {
		t.Fatalf("Redact = %q, want %q", got, want)
	}
	if got, want := ProcessEnv(), secrets.ProcessEnv(); !reflect.DeepEqual(got, want) {
		t.Fatal("ProcessEnv differs from secrets.ProcessEnv")
	}

	gitDir := t.TempDir()
	gotCmd := GitCommand(ctx, gitDir, "status", "--short")
	wantCmd := gitcmd.Command(ctx, gitDir, "status", "--short")
	if !reflect.DeepEqual(gotCmd.Args, wantCmd.Args) || gotCmd.Dir != wantCmd.Dir {
		t.Fatalf("GitCommand = (%v, %q), want (%v, %q)", gotCmd.Args, gotCmd.Dir, wantCmd.Args, wantCmd.Dir)
	}

	lockPath := filepath.Join(t.TempDir(), "test.lock")
	unlock, err := AcquireFileLock(ctx, lockPath)
	if err != nil {
		t.Fatalf("AcquireFileLock: %v", err)
	}
	unlock()
	if _, err := os.Stat(lockPath); err != nil && !os.IsNotExist(err) {
		t.Fatalf("lock path stat: %v", err)
	}

	if got, want := ErrNoCrashReports, crashreport.ErrNoReports; got != want {
		t.Fatal("ErrNoCrashReports differs from implementation sentinel")
	}
	if got, want := ErrCrashReportEndpointUnset, crashreport.ErrEndpointUnconfigured; got != want {
		t.Fatal("ErrCrashReportEndpointUnset differs from implementation sentinel")
	}

	home := t.TempDir()
	gotReports, gotErr := ListCrashReports(home)
	wantReports, wantErr := crashreport.List(home)
	if !reflect.DeepEqual(gotReports, wantReports) || (gotErr == nil) != (wantErr == nil) {
		t.Fatalf("ListCrashReports = (%#v, %v), want (%#v, %v)", gotReports, gotErr, wantReports, wantErr)
	}
	if gotErr != nil {
		t.Fatalf("ListCrashReports on empty temporary home: %v", gotErr)
	}
	unlockDirect, err := filelock.Acquire(ctx, lockPath)
	if err != nil {
		t.Fatalf("implementation filelock sanity: %v", err)
	}
	unlockDirect()
}
