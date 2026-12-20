package agent

// tl2383 读侧缓存边界 fail-open（包165 事故机制修复①）：预层/缓存读路径内
// 任何 panic 一律降级为一次全量重放（或诚实 miss）+ 响亮 ERROR + 计数，绝不
// 上抛；降级用的全量重放自身是数据真相源，其 panic 照常传播（fail-fast 保留）。

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"strings"

	"reasonix/internal/fileutil"
)

// sessionReplayCachePanicHook is the tl2383 test seam: production keeps it nil
// (a nil check is the whole cost); tests install it to panic at a named point.
// Points: wrapper_entry / cursor_after_restore / prefix_after_hasher.
var sessionReplayCachePanicHook func(point string)

// sessionReplayCachePanicHookCall fires the seam; one line per call site keeps
// the cache files' lint budgets at baseline.
func sessionReplayCachePanicHookCall(point string) {
	if sessionReplayCachePanicHook != nil {
		sessionReplayCachePanicHook(point)
	}
}

// replaySessionEventLogReadGuarded wraps the tl2169/tl2171 decision body in the
// fail-open boundary; the full replay below stays uncovered (data truth source).
func replaySessionEventLogReadGuarded(ctx context.Context, logPath string, limits sessionReplayLimits, hasher *sessionTranscriptHasher, obs *sessionReplayCacheLoadObs) (res sessionEventReplay, err error) {
	defer func() {
		if r := recover(); r != nil {
			if ci, ok := r.(fileutil.CrashInjection); ok {
				panic(ci.Inner) // 崩溃注入 ≠ 缓存缺陷：穿透 fail-open（durability 通道）
			}
			sessionReplayCacheFailOpen("wrapper_read", logPath, hasher, r)
			obs.path = logPath
			obs.reason = replayLoadOther
			obs.detail = "panic_full_replay"
			// hasher 已复位干净空态 → 从零累积，与单次全量重放逐位一致。
			res, err = replaySessionEventLogWithContext(ctx, logPath, limits, hasher)
		}
	}()
	sessionReplayCachePanicHookCall("wrapper_entry")
	return replaySessionEventLogForReadObserved(ctx, logPath, limits, hasher, obs)
}

// sessionReplayCacheFailOpen is the recover sink shared by both cache read
// boundaries; must be called from the deferred function that ran recover().
func sessionReplayCacheFailOpen(point, logPath string, hasher *sessionTranscriptHasher, r any) {
	sessionReplayCachePanics.Add(1)
	slog.Error("cache: read panic; degraded to the full-replay miss path",
		"point", point, "path", logPath, "panic", fmt.Sprint(r),
		"stack_top", sessionReplayPanicStackTop())
	// 预层可能已向调用方 hasher 写入半截状态（restoreState/add），降级重放
	// 必须从零累积（CAS 红线）。
	hasher.rehash(nil)
}

// sessionReplayPanicStackTop renders up to three frames from the panicking
// chain; the boundary's own frames and runtime machinery carry no locating
// value and are skipped.
func sessionReplayPanicStackTop() string {
	pc := make([]uintptr, 16)
	n := runtime.Callers(2, pc)
	if n == 0 {
		return "stack_unavailable"
	}
	frames := runtime.CallersFrames(pc[:n])
	picked := make([]string, 0, 3)
	for len(picked) < 3 {
		f, more := frames.Next()
		name := f.Function
		if !strings.HasPrefix(name, "runtime.") &&
			!strings.Contains(name, "sessionReplayPanicStackTop") &&
			!strings.Contains(name, "replaySessionEventLogReadGuarded") &&
			!strings.Contains(name, "cachedSessionReplayResult") {
			picked = append(picked, fmt.Sprintf("%s:%d %s", f.File, f.Line, name))
		}
		if !more {
			break
		}
	}
	if len(picked) == 0 {
		return "stack_unavailable"
	}
	return strings.Join(picked, " | ")
}
