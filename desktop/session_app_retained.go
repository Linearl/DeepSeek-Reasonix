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
	"strings"
	"time"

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




