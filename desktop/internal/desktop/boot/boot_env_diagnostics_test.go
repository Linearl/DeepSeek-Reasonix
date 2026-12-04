package boot

import (
	"strings"
	"testing"
	"time"
)

// tl1977 steer① 验收测试。全部走注入 seam（不碰真实盘/服务/内存 API），
// 对齐 resource_snapshot_windows.go 的 seam 惯例；本文件全平台可跑。

// swapBootEnvSeams swaps every probe seam for the test's fakes and restores
// them afterwards.
func swapBootEnvSeams(t *testing.T, seeds []bootEnvDiagDrive, probe func(string) error, defender func() string, mem func() bootEnvDiagMemory) {
	t.Helper()
	oldEnum, oldProbe, oldDef, oldMem := bootEnvEnumerateDrives, bootEnvDriveProbe, bootEnvDefenderProbe, bootEnvMemoryProbe
	bootEnvEnumerateDrives = func() []bootEnvDiagDrive { return seeds }
	if probe != nil {
		bootEnvDriveProbe = probe
	}
	if defender != nil {
		bootEnvDefenderProbe = defender
	}
	if mem != nil {
		bootEnvMemoryProbe = mem
	}
	t.Cleanup(func() {
		bootEnvEnumerateDrives, bootEnvDriveProbe = oldEnum, oldProbe
		bootEnvDefenderProbe, bootEnvMemoryProbe = oldDef, oldMem
	})
}

// TestBootEnvDiagnosticsNeeded：触发判定——wall 或 main_enter 任一过阈值即
// 触发；main_enter 缺打点（0）不得自行触发；正常启动读数必须远离阈值。
func TestBootEnvDiagnosticsNeeded(t *testing.T) {
	cases := []struct {
		name      string
		wallMs    int64
		mainEnter int64
		want      bool
	}{
		{"normal boot (16:48 baseline)", 14885, 135, false},
		{"crash boot (17:42)", 38541, 7464, true},
		{"main_enter alone past 5x", 5000, 1200, true},
		{"wall alone past 5x", 100001, 100, true},
		{"missing main_enter mark never triggers", 5000, 0, false},
		{"exactly at threshold is not past it", 100000, 1000, false},
	}
	for _, tc := range cases {
		if got := bootEnvDiagnosticsNeeded(tc.wallMs, tc.mainEnter); got != tc.want {
			t.Fatalf("%s: needed=%v, want %v", tc.name, got, tc.want)
		}
	}
}

// 对偶用例（验收 4b / 公共约束 B1）：探测阻塞超过盘窗 → 标 timeout 而不是
// 挂死；收集总耗时有界（远小于假探测的睡眠时长）——不可达网络盘不得把
// 启动（哪怕汇总之后的诊断）再拖慢。
func TestBootEnvDiagProbeTimeoutMarksTimeoutAndDoesNotBlock(t *testing.T) {
	seeds := []bootEnvDiagDrive{
		{Letter: "V:", Kind: "remote", RemotePath: `\\fast\share`},
		{Letter: "W:", Kind: "remote", RemotePath: `\\dead\share`},
		{Letter: "C:", Kind: "fixed"},
	}
	swapBootEnvSeams(t, seeds,
		func(string) error { time.Sleep(3 * time.Second); return nil }, // 模拟死 SMB：探测永不及时返回
		func() string { return "stopped" },
		func() bootEnvDiagMemory { return bootEnvDiagMemory{OK: true, LoadPct: 92} })

	started := time.Now()
	d := collectBootEnvDiagnostics(time.Now().Add(bootEnvDiagCollectBudget))
	elapsed := time.Since(started)

	if elapsed >= 2500*time.Millisecond {
		t.Fatalf("collect must not wait out the blocking probe, took %v", elapsed)
	}
	for _, drive := range d.Drives {
		if drive.Kind == "remote" && drive.Reachability != "timeout" {
			t.Fatalf("remote drive %s reachability = %q, want timeout", drive.Letter, drive.Reachability)
		}
	}
	if d.Drives[2].Reachability != "" {
		t.Fatalf("fixed drive must stay unprobed, got %q", d.Drives[2].Reachability)
	}
	if d.DeadlineHit {
		t.Fatalf("overall budget was not exhausted (defender arrived in time); DeadlineHit must be false")
	}
	if d.Defender != "stopped" {
		t.Fatalf("defender = %q, want stopped", d.Defender)
	}
}

// TestBootEnvDiagReachableUnreachableStates：探测成功/失败 → reachable /
// unreachable 两态如实渲染。
func TestBootEnvDiagReachableUnreachableStates(t *testing.T) {
	seeds := []bootEnvDiagDrive{
		{Letter: "V:", Kind: "remote"},
		{Letter: "W:", Kind: "remote"},
	}
	swapBootEnvSeams(t, seeds,
		func(letter string) error {
			if letter == "V:" {
				return nil
			}
			return errBootEnvFakeProbe
		},
		func() string { return "running" },
		nil)

	d := collectBootEnvDiagnostics(time.Now().Add(bootEnvDiagCollectBudget))
	if d.Drives[0].Reachability != "reachable" || d.Drives[1].Reachability != "unreachable" {
		t.Fatalf("reachability states = %q / %q", d.Drives[0].Reachability, d.Drives[1].Reachability)
	}
	if d.DeadlineHit {
		t.Fatalf("all probes answered in time; DeadlineHit must be false")
	}
}

var errBootEnvFakeProbe = errBootEnvProbe{}

type errBootEnvProbe struct{}

func (errBootEnvProbe) Error() string { return "fake probe failure" }

// TestBootEnvDiagOverallDeadlineExceeded：总预算耗尽 → DeadlineHit=true、
// 未决盘标 timeout、defender 如实报 deadline_exceeded、立即返回。
func TestBootEnvDiagOverallDeadlineExceeded(t *testing.T) {
	seeds := []bootEnvDiagDrive{{Letter: "W:", Kind: "remote"}}
	swapBootEnvSeams(t, seeds,
		func(string) error { time.Sleep(3 * time.Second); return nil },
		func() string { time.Sleep(3 * time.Second); return "running" },
		nil)

	started := time.Now()
	d := collectBootEnvDiagnostics(started.Add(-time.Second)) // 预算已然耗尽
	if elapsed := time.Since(started); elapsed >= time.Second {
		t.Fatalf("expired deadline must return immediately, took %v", elapsed)
	}
	if !d.DeadlineHit {
		t.Fatal("DeadlineHit must be true")
	}
	if d.Drives[0].Reachability != "timeout" {
		t.Fatalf("drive reachability = %q, want timeout", d.Drives[0].Reachability)
	}
	if d.Defender != "deadline_exceeded" {
		t.Fatalf("defender = %q, want deadline_exceeded", d.Defender)
	}
}

// TestBootEnvDiagAttrsAndDriveListRendering：诊断行的渲染契约（一行可 grep，
// 盘列表分号分隔、UNC 带括号、状态后缀）。
func TestBootEnvDiagAttrsAndDriveListRendering(t *testing.T) {
	d := bootEnvDiagnostics{
		ElapsedMs: 1523,
		Drives: []bootEnvDiagDrive{
			{Letter: "V:", Kind: "remote", RemotePath: `\\host\media`, Reachability: "reachable"},
			{Letter: "W:", Kind: "remote", RemotePath: `\\dead\share`, Reachability: "timeout"},
			{Letter: "C:", Kind: "fixed"},
		},
		Defender: "stopped policy_disable_key_present",
		Mem:      bootEnvDiagMemory{OK: true, LoadPct: 88, PhysTotalBytes: 34 << 30, PhysAvailBytes: 3 << 30, PageTotalBytes: 40 << 30, PageAvailBytes: 9 << 30},
	}
	list := renderBootEnvDriveList(d.Drives)
	for _, want := range []string{
		`V:=remote(\\host\media) reachable`,
		`W:=remote(\\dead\share) timeout`,
		"C:=fixed",
	} {
		if !strings.Contains(list, want) {
			t.Fatalf("drive list missing %q:\n%s", want, list)
		}
	}

	attrs := kvMap(bootEnvDiagnosticsAttrs(d))
	if attrs["defender"] != "stopped policy_disable_key_present" {
		t.Fatalf("defender attr = %v", attrs["defender"])
	}
	if attrs["deadline_exceeded"] != false {
		t.Fatalf("deadline_exceeded attr = %v", attrs["deadline_exceeded"])
	}
	if attrs["phys_avail_gb"].(float64) < 2.9 || attrs["phys_avail_gb"].(float64) > 3.1 {
		t.Fatalf("phys_avail_gb = %v", attrs["phys_avail_gb"])
	}

	// 内存读数不可用时必须显式报 unavailable，不得静默缺字段。
	d.Mem = bootEnvDiagMemory{}
	attrs = kvMap(bootEnvDiagnosticsAttrs(d))
	if attrs["mem"] != "unavailable" {
		t.Fatalf("mem attr = %v, want unavailable", attrs["mem"])
	}
}

// TestBootEnvDiagForceEnv：强制验证开关——环境变量在场即触发一次诊断。
func TestBootEnvDiagForceEnv(t *testing.T) {
	t.Setenv(bootEnvDiagForceEnv, "1")
	if !bootEnvDiagForceEnabled() {
		t.Fatal("force env set must enable")
	}
}
