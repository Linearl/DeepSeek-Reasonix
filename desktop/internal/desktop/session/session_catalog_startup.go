package session

// session_catalog_startup.go — 包143 ①catalog 簇 C1c：启动对账波的纯调度
// （迁自根 session_catalog_lifecycle.go；分层归属=域服务）。全参数化：预算、目标、
// 对账回调与延后回调都由调用方注入，本件只做「预算内四路并发 + 预算外恰好一次延后」的
// 调度语义；App 编排（runSessionCatalog 组装回调）留根。tl1526：预算耗尽降级为移交
// 异步对账队列，绝不拖慢启动链（131s 单目录判例）。

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"reasonix/internal/sessioncatalog"
)

// RunStartupReconcileWave reconciles each target under one shared budget with
// a 4-way scan concurrency. Targets the budget never reached, and targets
// whose scan ended on the budget, go through onDeferred exactly once so the
// caller can hand them to the async reconcile queue; the return value is the
// deferred count. Budget-out degrades instead of blocking: a scan interrupted
// by the deadline resumes from its stored scan_cursor on the queued pass.
func RunStartupReconcileWave(ctx context.Context, budget time.Duration, targets []sessioncatalog.DirectoryTarget,
	reconcile func(context.Context, sessioncatalog.DirectoryTarget) error,
	onDeferred func(sessioncatalog.DirectoryTarget)) int {
	waveCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var wave errgroup.Group
	wave.SetLimit(4)
	deferred := 0
	var deferredMu sync.Mutex
	countDeferred := func(target sessioncatalog.DirectoryTarget) {
		deferredMu.Lock()
		deferred++
		deferredMu.Unlock()
		onDeferred(target)
	}
	for _, target := range targets {
		if ctx.Err() != nil || waveCtx.Err() != nil {
			countDeferred(target)
			continue
		}
		target := target
		wave.Go(func() error {
			err := reconcile(waveCtx, target)
			if err == nil {
				return nil
			}
			// Only budget-caused termination defers: a scan that reports its own
			// deadline while the wave budget is still alive keeps the pre-budget
			// semantics (debug-only, no re-queue).
			if waveCtx.Err() != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
				countDeferred(target)
				return nil
			}
			if !errors.Is(err, context.Canceled) {
				slog.Debug("desktop: reconcile session catalog directory", "dir", target.Path, "err", err)
			}
			return nil
		})
	}
	_ = wave.Wait()
	if deferred > 0 {
		slog.Warn("desktop: startup session catalog reconcile budget exhausted; remaining directories deferred to the async reconcile queue",
			"budget", budget.String(), "deferred", deferred,
			"mode", "deferred_to_async_queue")
	}
	return deferred
}
