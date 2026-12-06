// session_app_retained.go — tl2011 S2 留根件（分层=绑定壳/装配侧）。
//
// sessions.go 域实现迁 internal/desktop/session 后，App 触点面留 main：
//   - desktopSessionDir：空 root → globalWorkspaceRoot()（App 全局工作区状态，
//     tabs.go 锚定）递归解析；非空 root 解析为纯函数已随包。
//   - lockSessionRemovalMuBounded / reconcileDesktopCleanupPending /
//     reconcileDesktopCleanupPendingLocked：sessionRemovalMu 锁纪律面
//     （tl1429b-2 串行化语义），锁获取点留 main（评估报告 §6-2 铁律）。
//     Locked 变体依赖的两个 trash 兄弟（reconcileDesktopTrashSessionArtifacts /
//     removeDesktopSessionArtifacts）尚在 main（后续段随迁），故本件暂留根。
//   - sessionRemovalMuWaitBudget/PollInterval：锁等待参数，随锁纪律面留根。
package main

import (
	"log/slog"
	"path/filepath"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/config"
)

func desktopSessionDir(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		// Task 156.B (audit §R6): an empty root means "global scope". Global
		// sessions live under the global-workspace project dir — the same
		// directory every other desktop component uses for global scope
		// (session_catalog_targets.go, topic_archive.go, tabs.go). Resolving
		// via os.Getwd() made the target depend on the process launch dir,
		// which silently scattered global sessions (or errored) depending on
		// how the app was started.
		return desktopSessionDir(globalWorkspaceRoot())
	}
	if dir := config.ProjectSessionDir(root); dir != "" {
		return dir
	}
	return config.SessionDir()
}

// sessionRemovalMuWaitBudget bounds how long a background reconcile waits for
// the session-removal mutex before giving this pass up (tl1429b-2). The mutex
// holders are bounded operations (an archive's trash phase, a restore
// preflight), so a short wait almost always succeeds; on timeout the
// cleanup-pending markers simply persist and the next boot/reconcile retries.
// Var: tests shorten it (same seam convention as deferredRebuildRetryInterval).
var sessionRemovalMuWaitBudget = 5 * time.Second

// sessionRemovalMuPollInterval paces the bounded mutex wait the same way the
// terminal archive paces its gate waits.
const sessionRemovalMuPollInterval = 25 * time.Millisecond

// lockSessionRemovalMuBounded takes a.sessionRemovalMu, waiting up to
// sessionRemovalMuWaitBudget. It reports false when the mutex stayed busy for
// the whole budget — callers skip their pass instead of racing the in-flight
// removal flow. Lock order note: callers may already hold runtimeRebuildMu
// (controller boot reconciles run under it), which matches the documented
// runtimeRebuildMu → sessionRemovalMu order; nothing takes runtimeRebuildMu
// while holding sessionRemovalMu.
func (a *App) lockSessionRemovalMuBounded() bool {
	deadline := time.Now().Add(sessionRemovalMuWaitBudget)
	for {
		if a.sessionRemovalMu.TryLock() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(sessionRemovalMuPollInterval)
	}
}

// reconcileDesktopCleanupPending is the controller-boot reconciler entry
// (CleanupPendingReconciler). tl1429b-2: the reconcile takes the session's
// removal guard per pending session, so it MUST serialize with the archive /
// restore / delayed-trash flows on a.sessionRemovalMu — an unserialized
// reconcile raced an in-flight removal guard, got refused, healed past it by
// evicting the LIVE guard's handles (the sweep treated an in-flight removal
// guard as an orphan), and trashed the same session concurrently — the
// 2026-11-06 08:26 refuse→heal(cleared=1)→refuse loop with double trash
// records. Busy for the whole budget: skip this pass; the markers persist and
// the next reconcile point retries.
func (a *App) reconcileDesktopCleanupPending(dir string) error {
	if !a.lockSessionRemovalMuBounded() {
		slog.Warn("desktop: cleanup-pending reconcile skipped this pass; a removal flow holds the session mutex",
			"dir_base", filepath.Base(dir))
		return nil
	}
	defer a.sessionRemovalMu.Unlock()
	return session.ReconcileDesktopCleanupPendingLocked(dir)
}
