package boottrace

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestTL2598Origin(t *testing.T) {
	now := time.Now()
	stamp := strings.TrimPrefix(LauncherStamp(now), launcherEnv+"=")
	c := launchClock(stamp, os.Getpid(), now.UnixMilli(), "desktop_boot_init")
	if !strings.HasPrefix(c.Source, "launcher_") || c.StartMS > now.UnixMilli() {
		t.Fatalf("lost real launcher origin: %+v", c)
	}
	for _, bad := range []string{"", "42,launcher_process,0", "41,launcher_run,1000", "42,launcher_run,2001",
		"42,launcher_run,NaN", "42,private/path,1500"} {
		c := launchClock(bad, 42, 2000, "desktop_process")
		if c.Source != "desktop_process" || c.StartMS != 2000 {
			t.Fatalf("untrusted origin accepted: %+v", c)
		}
	}
	if c := launchClock("42,launcher_process,1000", 42, 2000, "desktop_process"); c.StartMS != 1000 {
		t.Fatal("launcher span discarded")
	}
}

func TestTL2598SlowStagesHaveIndependentLimits(t *testing.T) {
	start := time.UnixMilli(1000)
	old := desktop.Swap(&Clock{StartMS: start.UnixMilli()})
	t.Cleanup(func() { desktop.Store(old) })
	late := start.Add(2 * time.Minute)
	if Sampling(late) || !Sampling(start.Add(time.Second)) {
		t.Fatal("ordinary sampling window changed")
	}
	for i := 0; i < 8; i++ {
		if !SampleStage(late, "history_index_reconcile") {
			t.Fatal("slow preload lost")
		}
	}
	if SampleStage(late, "history_index_reconcile") {
		t.Fatal("unbounded extension")
	}
	MarkInteractive(late.Add(time.Second).UnixMilli())
	if !SampleStage(late, "controller_resume") || SampleStage(late.Add(time.Minute), "controller_resume") {
		t.Fatal("resume must use start time, even when finishing after readiness")
	}
	if !SampleStage(late.Add(time.Minute), "session_health") || SampleStage(late.Add(time.Minute), "session_health") {
		t.Fatal("delayed startup health scan must have one independent slot")
	}
}
