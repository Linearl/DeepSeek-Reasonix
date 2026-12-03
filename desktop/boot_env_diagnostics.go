package main

import (
	"log/slog"
	"os"
	"strings"
	"time"
)

// tl1977 steer①：boot summary 慢启动（wall 或 main_enter > 基线 5 倍）自动附
// 一条环境诊断行——映射盘列表（盘符+类型+UNC）+ 可达性探测 + Defender 实时
// 保护状态 + 内存/页面文件读数。当前 boot:summary 只有读数没有归因，20261203
// crash 后 wall_ms=38541 / main_enter=7464ms（正常 135ms 的 55 倍）那次，操作
// 者只能从零散 WARN 自己拼「系统级 IO 慢态」的结论；本行让归因直接落在汇总旁。
//
// 纪律（公共约束：探测代码本身不能变成新的慢源）：
//   - 收集只在 boot:summary 已发出之后的后台 goroutine 里跑——启动关键路径
//     已过，收集慢一秒也不占启动墙钟；
//   - 单盘探测共享一个 goroutine 级等待窗（bootEnvDiagDriveProbeTimeout，探测
//     同刻并发起跑），全收集有总预算（bootEnvDiagCollectBudget）；到点即渲染
//     已到手的部分，缺项如实标 timeout / deadline_exceeded，绝不空等——不可达
//     网络盘的 SMB 超时不能把启动再拖慢一次（对偶用例钉死：探测阻塞超过窗口
//     → 标 timeout，收集总耗时有界）；
//   - 纯观测零行为：诊断失败/超时只影响这一行日志的完整度，绝不反噬调用方。
//
// 平台面：真实探测器在 boot_env_diagnostics_windows.go；非 Windows 桩在
// boot_env_diagnostics_other.go。本文件只管触发判定、编排与渲染（全平台可测）。

const (
	// 基线 ×5（steer① 判据「> 基线 5 倍」）。基线取 20261203 实测正常启动：
	// main_enter=135ms / wall_ms=14885ms（16:48 用户手动重启对照）。取整留
	// 裕量后基线 = main_enter 200ms / wall 20s，×5 即下方阈值。回归锚：
	// 17:42 crash 后慢启动 main_enter=7464ms 命中触发；16:48 正常启动两值
	// 都远离阈值——阈值只滤常态、不漏事故。误报代价 = 多一行日志，宁松勿紧。
	bootEnvDiagMainEnterThresholdMs = int64(1000)
	bootEnvDiagWallThresholdMs      = int64(100000)

	// bootEnvDiagDriveProbeTimeout bounds one drive's reachability wait (all
	// probes launch together, so the window is shared). The deadline is
	// enforced by the collector: a probe goroutine that finishes late is
	// simply no longer awaited — it writes to a buffered channel and touches
	// nothing else, so a late SMB answer leaks nothing.
	bootEnvDiagDriveProbeTimeout = 1500 * time.Millisecond

	// bootEnvDiagCollectBudget bounds the whole collection pass.
	bootEnvDiagCollectBudget = 6 * time.Second

	// bootEnvDiagForceEnv forces one diagnostics pass on the next emit
	// regardless of thresholds — the manual verification handle (a real slow
	// boot is not reproducible on demand). Unset in production; a no-op on
	// empty.
	bootEnvDiagForceEnv = "REASONIX_BOOT_ENV_DIAG_FORCE"
)

// bootEnvDiagDrive is one drive row of the diagnostics line.
type bootEnvDiagDrive struct {
	Letter       string // "V:"
	Kind         string // fixed / remote / cdrom / removable / ramdisk / unknown
	RemotePath   string // UNC target of a persistent mapping ("" when none)
	Reachability string // "" (not probed) / reachable / unreachable / timeout
}

// bootEnvDiagMemory mirrors the machine-level memory/pagefile readings.
type bootEnvDiagMemory struct {
	OK             bool
	LoadPct        uint32
	PhysTotalBytes uint64
	PhysAvailBytes uint64
	PageTotalBytes uint64
	PageAvailBytes uint64
}

// bootEnvDiagnostics is one collection pass's payload.
type bootEnvDiagnostics struct {
	ElapsedMs   int64
	Drives      []bootEnvDiagDrive
	Defender    string
	Mem         bootEnvDiagMemory
	DeadlineHit bool
}

// Probe seams: production never reassigns; tests swap them (the same seam
// convention resource_snapshot_windows.go keeps).
var (
	bootEnvEnumerateDrives = bootEnvEnumerateDrivesRaw
	bootEnvDriveProbe      = bootEnvDriveProbeRaw
	bootEnvDefenderProbe   = bootEnvDefenderProbeRaw
	bootEnvMemoryProbe     = bootEnvMemoryProbeRaw
)

// bootEnvDiagForceEnabled reports the forced-verification env (checked once
// per boot at the emit trigger; unset/empty = off).
func bootEnvDiagForceEnabled() bool {
	_, ok := os.LookupEnv(bootEnvDiagForceEnv)
	return ok
}

// bootEnvDiagnosticsNeeded is the trigger decision: wall or main_enter past
// the 5x-baseline threshold (steer① wording). A missing main_enter mark
// reads 0 and can never trigger on its own.
func bootEnvDiagnosticsNeeded(wallMs, mainEnterMs int64) bool {
	return wallMs > bootEnvDiagWallThresholdMs || mainEnterMs > bootEnvDiagMainEnterThresholdMs
}

// maybeEmitBootEnvDiagnostics spawns the post-summary collection when the
// boot was slow (or forced). Called from bootTimelineEmitSummary after the
// summary line is out; the goroutine is fire-and-forget — the summary emit
// must never wait on probes.
func maybeEmitBootEnvDiagnostics(wallMs, mainEnterMs int64) {
	if !bootEnvDiagnosticsNeeded(wallMs, mainEnterMs) && !bootEnvDiagForceEnabled() {
		return
	}
	go emitBootEnvDiagnostics()
}

// emitBootEnvDiagnostics collects (bounded) and emits the one diagnostics
// line. Best effort by construction: every probe failure degrades to a less
// complete line, never an error.
func emitBootEnvDiagnostics() {
	d := collectBootEnvDiagnostics(time.Now().Add(bootEnvDiagCollectBudget))
	slog.Info("boot: env diagnostics",
		append([]any{"reason", "boot past 5x baseline (wall or main_enter)"},
			bootEnvDiagnosticsAttrs(d)...)...)
}

// collectBootEnvDiagnostics runs all probes concurrently under one deadline.
// Probes that pass their shared window stop being awaited and are marked
// "timeout"; the overall budget caps everything and stamps deadline_exceeded.
func collectBootEnvDiagnostics(deadline time.Time) bootEnvDiagnostics {
	started := time.Now()
	out := bootEnvDiagnostics{}
	seeds := bootEnvEnumerateDrives()
	out.Drives = seeds

	type probeOutcome struct {
		idx   int
		state string
	}
	probeCh := make(chan probeOutcome, len(seeds))
	defenderCh := make(chan string, 1)

	pending := make(map[int]bool)
	for i, seed := range seeds {
		if !bootEnvDriveNeedsProbe(seed.Kind) {
			continue
		}
		pending[i] = true
		go func(idx int, letter string) {
			err := bootEnvDriveProbe(letter)
			state := "reachable"
			if err != nil {
				state = "unreachable"
			}
			probeCh <- probeOutcome{idx, state}
		}(i, seed.Letter)
	}
	go func() { defenderCh <- bootEnvDefenderProbe() }()

	probeWindow := started.Add(bootEnvDiagDriveProbeTimeout)
	gotDefender := false
	for len(pending) > 0 || !gotDefender {
		now := time.Now()
		if !now.Before(deadline) {
			out.DeadlineHit = true
			break
		}
		if len(pending) > 0 && !now.Before(probeWindow) {
			// Drive window exhausted: stop awaiting the stragglers, mark
			// them timeout, keep waiting only for the (cheap) defender read.
			for idx := range pending {
				out.Drives[idx].Reachability = "timeout"
			}
			pending = nil
		}
		if len(pending) == 0 && gotDefender {
			break
		}
		wait := deadline.Sub(now)
		if len(pending) > 0 {
			if d := probeWindow.Sub(now); d < wait {
				wait = d
			}
		}
		if wait <= 0 {
			continue
		}
		timer := time.NewTimer(wait)
		select {
		case r := <-probeCh:
			out.Drives[r.idx].Reachability = r.state
			delete(pending, r.idx)
		case s := <-defenderCh:
			out.Defender = s
			gotDefender = true
		case <-timer.C:
		}
		timer.Stop()
	}
	if len(pending) > 0 {
		// Overall budget gone while drives were still awaited.
		for idx := range pending {
			out.Drives[idx].Reachability = "timeout"
		}
		out.DeadlineHit = true
	}
	if !gotDefender {
		out.DeadlineHit = true
	}
	out.Defender = bootEnvDefenderFallback(out.Defender)
	out.Mem = bootEnvMemoryProbe()
	out.ElapsedMs = time.Since(started).Milliseconds()
	return out
}

// bootEnvDefenderFallback names an unanswered defender probe honestly instead
// of rendering an empty field (the field is always emitted).
func bootEnvDefenderFallback(state string) string {
	if state == "" {
		return "deadline_exceeded"
	}
	return state
}

// bootEnvDiagnosticsAttrs renders the slog attrs for the diagnostics line
// (shared with tests; drives go out as one quoted ;-joined string, the same
// marks= precedent).
func bootEnvDiagnosticsAttrs(d bootEnvDiagnostics) []any {
	attrs := make([]any, 0, 12)
	attrs = append(attrs, "elapsed_ms", d.ElapsedMs)
	if len(d.Drives) > 0 {
		attrs = append(attrs, "drives", renderBootEnvDriveList(d.Drives))
	}
	attrs = append(attrs, "defender", d.Defender)
	if d.Mem.OK {
		attrs = append(attrs,
			"mem_load_pct", d.Mem.LoadPct,
			"phys_total_gb", bytesToGB(d.Mem.PhysTotalBytes),
			"phys_avail_gb", bytesToGB(d.Mem.PhysAvailBytes),
			"page_total_gb", bytesToGB(d.Mem.PageTotalBytes),
			"page_avail_gb", bytesToGB(d.Mem.PageAvailBytes))
	} else {
		attrs = append(attrs, "mem", "unavailable")
	}
	attrs = append(attrs, "deadline_exceeded", d.DeadlineHit)
	return attrs
}

// renderBootEnvDriveList renders "V:=remote reachable; W:=remote(\\host\share)
// timeout; C:=fixed". Probed-but-unanswered rows carry the timeout state the
// collector stamped, so the line never contains a pending row.
func renderBootEnvDriveList(drives []bootEnvDiagDrive) string {
	parts := make([]string, 0, len(drives))
	for _, d := range drives {
		part := d.Letter + "=" + d.Kind
		if d.RemotePath != "" {
			part += "(" + d.RemotePath + ")"
		}
		if d.Reachability != "" {
			part += " " + d.Reachability
		}
		parts = append(parts, part)
	}
	return strings.Join(parts, "; ")
}

func bytesToGB(b uint64) float64 {
	return float64(b) / (1 << 30)
}
