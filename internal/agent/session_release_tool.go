package agent

// tl2004 方案二：agent 会话解锁工具 session_release——文件级恢复/修复的自助
// 前置（tl1708「退出整个 Reasonix 进程」的轻量化替代）。
//
// 语义（任务书）：释放目标会话的进程内状态，返回「已解锁，磁盘可安全修改」；
// 修改后打开 tab 自然从磁盘重载。进程内状态的三处出口与各自的清道：
//  1. 写租约（lease）：tab 关闭即释放；异常路径的孤儿（注册未绑定/无主残留）
//     由 SweepOrphanInProcessSessionLease 清（tl1429b 语义原样继承——活持有
//     者永远不动）；别的进程持有则如实报告「未解锁」，绝不越权抢锁。
//  2. 内容快照 RAM 缓存（recovery_gc.go contentSnapshotCache）：显式失效，
//     释放后的任何读道（dry-run/分类器/预览）都从磁盘重读。
//  3. controller 内存消息态：前置检测（无活动 tab）保证 controller 已随 tab
//     销毁——tab 开着时本工具直接拒绝并提示先关闭，不做内存态剥离（那是要
//     造新机制的活，且 tl2003 验收④的排查已证明分类器层拦不住这种形态）。
//
// 「takeover watcher」：调研结论（20261204）——desktop 无会话文件 watcher；
// stale-disk takeover（save_takeover.go）是 save 冲突时的判定语义而非驻留
// watcher，tab 关闭即停，无需释放。
//
// hooks 模式与 session_control 同款（task 274 先例）：desktop 注入带 tab 前置
// 检测的 Release；nil（CLI/测试）时 agent 本地执行（CLI 无 tab 概念，本地执行
// 就是全量语义）。注册面挂 experimental_session_control（同一族：会话进程内
// 状态的可写操作面，权限边界一致，不新增配置面——fork rule 2 默认关）。

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"reasonix/internal/tool"
)

// SessionReleaseHooks carries the host's release hook. nil Release keeps the
// tool on the agent-local path (CLI/tests): the sweep and cache invalidation
// run without a tab check because there are no tabs to check.
type SessionReleaseHooks struct {
	// Release runs the host-side preconditions (an open tab on the target
	// session refuses with "close the tab first") and then performs the same
	// ReleaseSessionInProcessState the agent-local path uses. called=false
	// with a nil error is not a success shape: hosts return an error instead.
	Release func(sessionPath string) error
}

// SessionReleaseState is the receipt for one release: what was cleared and
// whether the disk is now safe to edit.
type SessionReleaseState struct {
	// Unlocked is the headline verdict: no live runtime holds the write lease
	// after the release, so external edits to the session files will not be
	// shadowed or overwritten by this process's in-memory state.
	Unlocked bool `json:"unlocked"`
	// OrphanLeasesCleared counts in-process lease residues the sweep released
	// (registered-but-unbound holders, leftover owner entries, stale disk
	// records behind a free lock).
	OrphanLeasesCleared int `json:"orphanLeasesCleared"`
	// OtherRuntimeHoldsLease reports a write lease held by another process.
	// Unlocked is false in that case; the disk is NOT safe to edit until that
	// runtime closes the session (this tool never steals a foreign lock).
	OtherRuntimeHoldsLease bool `json:"otherRuntimeHoldsLease,omitempty"`
	// SnapshotCacheDropped reports the content snapshot RAM cache entry was
	// invalidated: every later read re-loads from disk.
	SnapshotCacheDropped bool `json:"snapshotCacheDropped"`
}

// ReleaseSessionInProcessState releases the in-process state held for the
// session at path: orphan in-process leases (SweepOrphanInProcessSessionLease,
// live holders untouched), the content snapshot RAM cache, and reports the
// cross-process lease verdict. The caller decides whether that verdict is a
// refusal (desktop: open tab) or the headline (CLI: no tabs exist).
func ReleaseSessionInProcessState(path string) (SessionReleaseState, error) {
	state := SessionReleaseState{Unlocked: true}
	if strings.TrimSpace(path) == "" {
		return state, fmt.Errorf("session_release: empty session path")
	}
	cleared, err := SweepOrphanInProcessSessionLease(path)
	if err != nil {
		// 残留清扫失败不阻断其余步骤：快照缓存照常失效，租约读数照常给出
		// （清扫失败只影响孤儿，不影响「有没有活持有者」的判定）。
		slog.Warn("session_release: orphan lease sweep failed", "path", path, "err", err)
	} else {
		state.OrphanLeasesCleared = cleared
	}
	invalidateContentSnapshotCache(path)
	state.SnapshotCacheDropped = true
	// SessionLeaseHeld（任意活 runtime，含本进程）：本进程活持有者不在前置
	// 检测面内（CLI 没有活 controller；desktop 路径先被 tab 检测拦下），走到
	// 这里仍 held 的即外部进程——如实报未解锁。
	if SessionLeaseHeld(path) {
		state.Unlocked = false
		state.OtherRuntimeHoldsLease = true
	}
	if cleared > 0 || !state.Unlocked {
		slog.Info("session_release: in-process state released", "path", path,
			"orphan_leases_cleared", cleared, "other_runtime_holds_lease", state.OtherRuntimeHoldsLease)
	}
	return state, nil
}

type sessionReleaseTool struct{ cfg SessionCollabConfig }

// NewSessionReleaseTool builds the tl2004 session unlock tool. Registered only
// under experimental_session_control (same family: a mutating surface over
// session in-process state, same directory-resolution permission boundary).
func NewSessionReleaseTool(cfg SessionCollabConfig) tool.Tool {
	return sessionReleaseTool{cfg: cfg}
}

func (sessionReleaseTool) Name() string { return "session_release" }

func (sessionReleaseTool) Description() string {
	return "Release the in-process state held for a target session so its files on disk can be safely repaired or merged externally (tl2004; the lightweight alternative to restarting the whole app, tl1708). Actions: none — one call releases the orphan in-process write lease, drops the content snapshot RAM cache, and reports whether any other process still holds the lease. After a successful release the reply says the disk is safe to edit; reopen the session later and it reloads from disk. Refusals: the session has an open tab in this app (close the tab first — its controller holds the live message state), the target is archived, or the ref is unknown. Sessions held by ANOTHER process are reported unlocked=false with that fact — the lock is never stolen. Use before file-level recovery or manual merges so the app cannot rewrite your repair from stale memory."
}

func (sessionReleaseTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"target":{"type":"string","description":"Session to release: contact_id, topic_id, or exact title (directory resolution — bare refs refused)."}},"required":["target"]}`)
}

// ReadOnly is false: the release mutates in-process state (lease registry,
// RAM cache) even though it never writes session files.
func (sessionReleaseTool) ReadOnly() bool { return false }

func (t sessionReleaseTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Target string `json:"target"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &p); err != nil {
			return "", fmt.Errorf("invalid args: %w", err)
		}
	}
	target := strings.TrimSpace(p.Target)
	if target == "" {
		return "", fmt.Errorf("target is required (name the session: contact_id, topic_id, or exact title)")
	}
	// Directory resolution is the permission boundary (talk_to_session /
	// session_control precedent): an unknown or bare ref never reaches a
	// session path.
	ids := scanAddressable(t.cfg.SessionDir, t.cfg.WorkspaceRoot)
	resolved, err := ResolveTarget(ids, target)
	if err != nil {
		return "", err
	}
	if resolved.Archived {
		return "", fmt.Errorf("session %q is archived and holds no in-process state (restore it first if you mean to repair it)", target)
	}
	if resolved.SessionPath == "" {
		return "", fmt.Errorf("session %q has no session path in the directory — nothing to release", target)
	}
	// Host hook first (desktop): the open-tab precondition lives there — a
	// live controller cannot be released from under its own tab.
	if t.cfg.SessionRelease.Release != nil {
		if err := t.cfg.SessionRelease.Release(resolved.SessionPath); err != nil {
			return "", err
		}
	}
	state, err := ReleaseSessionInProcessState(resolved.SessionPath)
	if err != nil {
		return "", err
	}
	if !state.Unlocked {
		return "", fmt.Errorf(
			"not unlocked: the session's write lease is held by another process (pid differs from this runtime); close that runtime's session first, then call again — %s",
			resolved.SessionPath)
	}
	payload, err := json.Marshal(map[string]any{
		"unlocked":             state.Unlocked,
		"sessionPath":          resolved.SessionPath,
		"orphanLeasesCleared":  state.OrphanLeasesCleared,
		"snapshotCacheDropped": state.SnapshotCacheDropped,
		"message":              "已解锁：磁盘可安全修改；重新打开会话将从磁盘重载（external edits are now safe; the session reloads from disk on reopen）",
	})
	if err != nil {
		return "", err
	}
	return string(payload), nil
}
