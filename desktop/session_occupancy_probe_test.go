package main

// 迁移说明（tl2011 S2）：本测试驱动 App.ProbeSessionOccupancy（App 缝，方法留根
// session_occupancy_probe.go），故留 main 包；纯 lease 判读测试随包
// （internal/desktop/session/session_lease_holder_test.go）。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
)

// ProbeSessionOccupancy: a real in-process lease makes the probe answer busy
// with the self class; after release it answers not busy.
func TestProbeSessionOccupancySelfHeldLease(t *testing.T) {
	app := &App{}
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "probe-target.jsonl")
	if err := os.WriteFile(sessionPath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if app.ProbeSessionOccupancy(sessionPath).Busy {
		t.Fatal("a fresh session must probe not busy")
	}
	lease, err := agent.TryAcquireSessionLease(sessionPath)
	if err != nil {
		t.Fatalf("lease acquire failed: %v", err)
	}
	defer lease.Release()
	probe := app.ProbeSessionOccupancy(sessionPath)
	if !probe.Busy || probe.Class != "self" || probe.PID == 0 {
		t.Fatalf("self-held probe = %+v, want busy self with pid", probe)
	}
	// tl1367-fix defect B: the self guidance names THIS window and the real
	// next step (close the session tab / stop the run) — never "another
	// runtime/window".
	if probe.Detail == "" || !strings.Contains(probe.Detail, "running in this Reasonix window") {
		t.Fatalf("probe detail = %q, want the self-holder sentence", probe.Detail)
	}
	if strings.Contains(probe.Detail, "another runtime") || strings.Contains(probe.Detail, "another Reasonix window") {
		t.Fatalf("probe detail = %q, must not misdirect to another runtime/window", probe.Detail)
	}
	lease.Release()
	if app.ProbeSessionOccupancy(sessionPath).Busy {
		t.Fatal("after release the probe must answer not busy")
	}
}
