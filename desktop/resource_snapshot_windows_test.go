//go:build windows

package main

import (
	"testing"
	"time"
)

// tl1900 Windows 进程树递归后代收集测试：
//  1. 默认深度=2 收集直接子进程（kind="child"）与孙进程（kind="grandchild"），
//     完整覆盖 WebView2（browser -> renderer/gpu/utility/crashpad），同时拒绝
//     depth>=3 进程及其他应用的同名 WebView2 进程（纯父子关系判定，绝不按名硬编码）；
//  2. 可配置深度（0/1/2/3）逐档生效；
//  3. 中途退出/不可读的进程保留行且 Measured=false（含父进程不可读不阻断孙进程），
//     下个 tick 消失后自然收敛；
//  4. 防环/自指/PID=0/重复 PID 边界防御（破坏即红）；
//  5. 单次采样只拍一次 Toolhelp 快照，活体耗时实测护栏。

func stubWindowsResourceSeams(
	t *testing.T,
	selfPID int,
	snapshotFn func() []resourceChildEntry,
	probeFn func(pid int) resourceChildProbeResult,
) {
	t.Helper()
	origPID := resourceCurrentPID
	origSnap := resourceChildSnapshot
	origProbe := resourceChildProbe
	t.Cleanup(func() {
		resourceCurrentPID = origPID
		resourceChildSnapshot = origSnap
		resourceChildProbe = origProbe
	})
	resourceCurrentPID = func() int { return selfPID }
	resourceChildSnapshot = snapshotFn
	resourceChildProbe = probeFn
}

func TestListChildProcessesDefaultCollectsWebView2Grandchildren(t *testing.T) {
	const hostPID = 48280
	const mb = 1024 * 1024
	now := time.Now().Unix()
	snapshotCalls := 0

	entries := []resourceChildEntry{
		{name: "reasonix-launcher.exe", pid: 47568, parentPID: 14196},
		{name: "reasonix-desktop.exe", pid: hostPID, parentPID: 47568},
		// depth=1 direct children
		{name: "msedgewebview2.exe", pid: 38644, parentPID: hostPID},
		{name: "cmd.exe", pid: 47556, parentPID: hostPID},
		// depth=2 grandchildren under WebView2 browser + cmd
		{name: "msedgewebview2.exe", pid: 39696, parentPID: 38644}, // renderer
		{name: "msedgewebview2.exe", pid: 33648, parentPID: 38644}, // utility
		{name: "msedgewebview2.exe", pid: 32472, parentPID: 38644}, // gpu-process
		{name: "msedgewebview2.exe", pid: 47680, parentPID: 38644}, // crashpad-handler
		{name: "conhost.exe", pid: 35352, parentPID: 47556},
		// depth=3 great-grandchild: excluded at default maxDepth=2
		{name: "node.exe", pid: 49660, parentPID: 35352},
		// unrelated app's WebView2: same exe name, different parent tree -> must be excluded
		{name: "other-app.exe", pid: 90001, parentPID: 1000},
		{name: "msedgewebview2.exe", pid: 90002, parentPID: 90001},
	}

	memByPID := map[int]uint64{
		38644: 54 * mb,
		47556: 4 * mb,
		39696: 612 * mb,
		33648: 98 * mb,
		32472: 40 * mb,
		47680: 16 * mb,
		35352: 8 * mb,
		49660: 200 * mb,
		90002: 500 * mb,
	}
	probedPIDs := map[int]int{}

	stubWindowsResourceSeams(
		t,
		hostPID,
		func() []resourceChildEntry {
			snapshotCalls++
			return entries
		},
		func(pid int) resourceChildProbeResult {
			probedPIDs[pid]++
			mem, ok := memByPID[pid]
			if !ok {
				return resourceChildProbeResult{}
			}
			return resourceChildProbeResult{
				memoryBytes:   mem,
				createTimeUTC: now - 120,
				measured:      true,
			}
		},
	)

	raw := listChildProcesses()
	if snapshotCalls != 1 {
		t.Fatalf("snapshot called %d times, want 1", snapshotCalls)
	}
	if len(raw) != 7 {
		t.Fatalf("got %d rows, want 7 (2 children + 5 grandchildren): %+v", len(raw), raw)
	}
	if probedPIDs[49660] != 0 {
		t.Fatalf("depth-3 process 49660 must not be probed at default depth")
	}
	if probedPIDs[90002] != 0 {
		t.Fatalf("unrelated WebView2 process 90002 must not be probed (must filter by parent tree, not exe name)")
	}

	sorted := sortResourceChildren(raw)
	if len(sorted) != 7 {
		t.Fatalf("sorted len = %d, want 7", len(sorted))
	}
	// Renderer (612MB grandchild) must surface first after sortResourceChildren.
	if sorted[0].PID != 39696 || sorted[0].Kind != "grandchild" || sorted[0].MemoryBytes != 612*mb || !sorted[0].Measured {
		t.Fatalf("top row = %+v, want renderer grandchild 39696 @ 612MB", sorted[0])
	}

	kindByPID := make(map[int]string, len(sorted))
	for _, row := range sorted {
		kindByPID[row.PID] = row.Kind
		if !row.Measured || row.UptimeSeconds <= 0 {
			t.Fatalf("row %d missing measured/uptime: %+v", row.PID, row)
		}
	}
	wantKinds := map[int]string{
		38644: "child",
		47556: "child",
		39696: "grandchild",
		33648: "grandchild",
		32472: "grandchild",
		47680: "grandchild",
		35352: "grandchild",
	}
	for pid, want := range wantKinds {
		if got := kindByPID[pid]; got != want {
			t.Fatalf("pid %d kind = %q, want %q", pid, got, want)
		}
	}
}

func TestListChildProcessesConfigurableDepth(t *testing.T) {
	const hostPID = 100
	entries := []resourceChildEntry{
		{name: "child.exe", pid: 200, parentPID: hostPID},
		{name: "grand.exe", pid: 300, parentPID: 200},
		{name: "great.exe", pid: 400, parentPID: 300},
	}
	stubWindowsResourceSeams(
		t,
		hostPID,
		func() []resourceChildEntry { return entries },
		func(pid int) resourceChildProbeResult {
			return resourceChildProbeResult{memoryBytes: uint64(pid) << 20, measured: true}
		},
	)

	if got := listChildProcessesWithMaxDepth(0); len(got) != 0 {
		t.Fatalf("maxDepth=0 returned %d rows, want 0", len(got))
	}

	d1 := listChildProcessesWithMaxDepth(1)
	if len(d1) != 1 || d1[0].PID != 200 || d1[0].Kind != "child" {
		t.Fatalf("maxDepth=1 got %+v, want only child 200", d1)
	}

	d2 := listChildProcessesWithMaxDepth(2)
	if len(d2) != 2 || d2[0].Kind != "child" || d2[1].PID != 300 || d2[1].Kind != "grandchild" {
		t.Fatalf("maxDepth=2 got %+v, want child 200 + grandchild 300", d2)
	}

	d3 := listChildProcessesWithMaxDepth(3)
	if len(d3) != 3 || d3[2].PID != 400 || d3[2].Kind != "descendant" {
		t.Fatalf("maxDepth=3 got %+v, want child + grandchild + descendant 400", d3)
	}
}

func TestListChildProcessesVanishedKeepsRowUnmeasuredAndConverges(t *testing.T) {
	const hostPID = 500
	const mb = 1024 * 1024

	tick1Entries := []resourceChildEntry{
		{name: "msedgewebview2.exe", pid: 501, parentPID: hostPID}, // vanishes before probe
		{name: "msedgewebview2.exe", pid: 502, parentPID: 501},     // vanishes before probe
		{name: "msedgewebview2.exe", pid: 503, parentPID: 501},     // still alive & readable
	}
	tick2Entries := []resourceChildEntry{
		{name: "msedgewebview2.exe", pid: 501, parentPID: hostPID},
		{name: "msedgewebview2.exe", pid: 503, parentPID: 501},
	}

	currentEntries := tick1Entries
	stubWindowsResourceSeams(
		t,
		hostPID,
		func() []resourceChildEntry { return currentEntries },
		func(pid int) resourceChildProbeResult {
			if pid == 503 {
				return resourceChildProbeResult{memoryBytes: 64 * mb, measured: true}
			}
			// Simulate OpenProcess failure / vanished process.
			return resourceChildProbeResult{}
		},
	)

	// Tick 1: vanished child (501) and vanished grandchild (502) keep their rows with
	// Measured=false, MemoryBytes=0, and intact Kind; live grandchild (503) is still
	// discovered through snapshot parentPID and measured accurately.
	rows1 := sortResourceChildren(listChildProcesses())
	if len(rows1) != 3 {
		t.Fatalf("tick1 got %d rows, want 3: %+v", len(rows1), rows1)
	}
	byPID := map[int]ResourceProcessRow{}
	for _, r := range rows1 {
		byPID[r.PID] = r
	}
	if r := byPID[501]; r.Kind != "child" || r.Measured || r.MemoryBytes != 0 {
		t.Fatalf("vanished child row corrupted: %+v", r)
	}
	if r := byPID[502]; r.Kind != "grandchild" || r.Measured || r.MemoryBytes != 0 {
		t.Fatalf("vanished grandchild row corrupted: %+v", r)
	}
	if r := byPID[503]; r.Kind != "grandchild" || !r.Measured || r.MemoryBytes != 64*mb {
		t.Fatalf("live grandchild under unmeasured parent broken: %+v", r)
	}

	// Tick 2: vanished pid 502 is gone from the snapshot -> converges cleanly.
	currentEntries = tick2Entries
	rows2 := sortResourceChildren(listChildProcesses())
	if len(rows2) != 2 {
		t.Fatalf("tick2 got %d rows, want 2 after convergence: %+v", len(rows2), rows2)
	}
	for _, r := range rows2 {
		if r.PID == 502 {
			t.Fatalf("tick2 should drop pid 502 after it left the snapshot")
		}
	}
}

func TestCollectResourceDescendantsCycleAndDuplicateGuards(t *testing.T) {
	const hostPID = 700
	entries := []resourceChildEntry{
		{name: "idle", pid: 0, parentPID: 0},
		{name: "neg", pid: -1, parentPID: hostPID},
		{name: "self-loop", pid: 701, parentPID: 701},
		// Cycle: host -> 702 -> 703 -> 702, plus back-edge to host and duplicate 702.
		{name: "a.exe", pid: 702, parentPID: hostPID},
		{name: "a-dup.exe", pid: 702, parentPID: hostPID},
		{name: "b.exe", pid: 703, parentPID: 702},
		{name: "a-cycle.exe", pid: 702, parentPID: 703},
		{name: "host-back.exe", pid: hostPID, parentPID: 703},
	}

	got := collectResourceDescendants(entries, hostPID, 5)
	if len(got) != 2 {
		t.Fatalf("cycle/dup walk returned %d entries, want 2 (702, 703): %+v", len(got), got)
	}
	if got[0].entry.pid != 702 || got[0].depth != 1 {
		t.Fatalf("first descendant = %+v, want pid 702 @ depth 1", got[0])
	}
	if got[1].entry.pid != 703 || got[1].depth != 2 {
		t.Fatalf("second descendant = %+v, want pid 703 @ depth 2", got[1])
	}
}

func TestListChildProcessesLiveTimingOverhead(t *testing.T) {
	// Live Win32 Toolhelp snapshot + descendant walk smoke check: ensures default
	// sampling path runs cleanly and stays far below the 2-5s panel poll cadence.
	const runs = 5
	var total, maxElapsed time.Duration
	for i := 0; i < runs; i++ {
		start := time.Now()
		_ = listChildProcesses()
		elapsed := time.Since(start)
		total += elapsed
		if elapsed > maxElapsed {
			maxElapsed = elapsed
		}
	}
	t.Logf("live listChildProcesses x%d: avg=%v max=%v", runs, total/runs, maxElapsed)
	if maxElapsed > 500*time.Millisecond {
		t.Fatalf("single live listChildProcesses took %v (exceeds 500ms budget)", maxElapsed)
	}
}
