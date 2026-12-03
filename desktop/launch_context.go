package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"reasonix/internal/config"
)

// tl1977 steer③：进程退出路径打点——boot 早期一条 launch context 行，把
// 「这次启动是怎么来的」钉进 desktop.log：
//   - launch 模式：update-restart marker 在场 = 上一次退出是更新重启
//     （update_restart_marker.go 的状态判据原文：存在即更新重启，不存在即
//     普通启动；本函数只读不消费——消费权仍归恢复点）；
//   - 上次退出码：launcher 的死亡留痕 last-abnormal-exit.json（只读不消费
//     ——消费权仍归 lifecycle 链 applyLauncherDeathEvidence）。
//
// 盲区实锤（20261203 17:40 crash）：pid=44124 没有 per-process lifecycle
// 记录，applyLauncherDeathEvidence 按 PID 配不上对 → 记录滞留 7 天、新 boot
// 的 desktop.log 里没有任何「上次退出码」行（launcher 17:40:07 的镜像行随
// 日志滚动很快与本 boot 分离）。本行把证据钉在新 boot 自己的开头。
//
// 纪律：只读，两个文件都不删不改；文件缺失/损坏 = 字段缺席，绝不报错。

const (
	// bootLaunchFreshWindow 内的死亡记录才标注「after_abnormal_exit」（疑
	// launcher 看门狗自动重启拉起）；更早的记录只报事实不猜模式。
	bootLaunchFreshWindow = 15 * time.Minute
	// bootLaunchRetention 对齐 lifecycle_diagnostics.go 的证据保留窗（7 天）：
	// 窗外记录不再随 boot 复述，lifecycle 链稍后自会清理。
	bootLaunchRetention = 7 * 24 * time.Hour
)

// Injectable paths (tests point them at temp dirs; production uses the
// canonical resolvers from update_restart_marker.go / lifecycle_diagnostics.go
// — single source of truth, no second path constant).
var (
	bootLaunchEvidencePath = func() string {
		return filepath.Join(config.MemoryUserDir(), "diagnostics", "lifecycle", "last-abnormal-exit.json")
	}
	bootLaunchMarkerPath = updateRestartMarkerPath
)

// bootLaunchEvidence is the read-only projection of the launcher's death
// record (schemaVersion 1 in internal/desktoplauncher/abnormal_exit_record.go
// — keep in lockstep). The 32KB stack dump is deliberately NOT read here:
// the attribution line only needs the classification, and the launcher
// already mirrored the full evidence into the log at death time.
type bootLaunchEvidence struct {
	SchemaVersion int    `json:"schemaVersion"`
	PID           int    `json:"pid"`
	ExitCode      int    `json:"exitCode"`
	ExitedAt      string `json:"exitedAt"`
	Reason        string `json:"reason"`
}

// bootLaunchContext is what the launch-context line says (pure, testable).
type bootLaunchContext struct {
	Mode  string // normal / update_restart / after_abnormal_exit
	Attrs []any
}

// buildBootLaunchContext assembles the line from the two read-only sources.
func buildBootLaunchContext(now time.Time) bootLaunchContext {
	ctx := bootLaunchContext{Mode: "normal"}
	if marker := readBootLaunchMarker(); marker != nil {
		ctx.Mode = "update_restart"
		ctx.Attrs = append(ctx.Attrs, "update_restart_reason", marker.Reason, "update_restart_version", marker.Version)
	}
	if ev, age := readBootLaunchEvidence(now); ev != nil {
		ctx.Attrs = append(ctx.Attrs,
			"prev_exit_pid", ev.PID,
			"prev_exit_code", ev.ExitCode,
			"prev_exit_reason", ev.Reason,
			"prev_exit_age_s", int64(age.Seconds()))
		if ctx.Mode == "normal" && age <= bootLaunchFreshWindow {
			ctx.Mode = "after_abnormal_exit"
		}
	}
	return ctx
}

// logBootLaunchContext emits the boot-context line. Called from main right
// after logging is installed — the line must predate every later boot event
// it contextualizes.
func logBootLaunchContext() {
	ctx := buildBootLaunchContext(time.Now())
	slog.Info("boot: launch context",
		append([]any{"mode", ctx.Mode, "pid", os.Getpid()}, ctx.Attrs...)...)
}

func readBootLaunchMarker() *updateRestartMarker {
	body, err := os.ReadFile(bootLaunchMarkerPath())
	if err != nil {
		return nil
	}
	var marker updateRestartMarker
	if json.Unmarshal(body, &marker) != nil {
		return nil
	}
	return &marker
}

// readBootLaunchEvidence returns the death record and its age; nil when the
// record is absent, unreadable, an unknown schema, or past the retention
// window (stale evidence is lifecycle's cleanup business, not this line's).
func readBootLaunchEvidence(now time.Time) (*bootLaunchEvidence, time.Duration) {
	body, err := os.ReadFile(bootLaunchEvidencePath())
	if err != nil {
		return nil, 0
	}
	var ev bootLaunchEvidence
	if json.Unmarshal(body, &ev) != nil || ev.SchemaVersion != 1 || ev.PID <= 0 || ev.ExitedAt == "" {
		return nil, 0
	}
	exitedAt, err := time.Parse(time.RFC3339Nano, ev.ExitedAt)
	if err != nil {
		return nil, 0
	}
	age := now.Sub(exitedAt)
	if age < 0 || age > bootLaunchRetention {
		return nil, 0
	}
	return &ev, age
}
