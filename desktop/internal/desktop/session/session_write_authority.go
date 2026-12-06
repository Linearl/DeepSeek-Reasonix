package session

import (
	"errors"
	"log/slog"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// session_write_authority.go — 写权受理域核（tl2011 波5 R3 迁移自根
// session_write_authority.go；分层归属=域服务）。迁出=3 纯函数+repair 自愈
// 双路径体；Locked 编排（authorize/validate/commit 三 App 方法）与锁内扫描
// 壳（restore/heal）留 main——锁获取点留 main（评估报告 §6-2 铁律），
// G 批壳收拢时随消费面走。tl1201/tl1311 纪律注释随符号走。

// BindTabWriteAuthority issues a generation-bound write authority from the
// tab's current session lease onto ctrl. Must run after the lease is adopted
// and before the controller is published as Ready/autosave-capable. Missing lease or a
// non-Controller SessionAPI is a no-op (tests and read-only tabs).
func BindTabWriteAuthority(tab *tabcore.WorkspaceTab, ctrl control.SessionAPI) error {
	if tab == nil || ctrl == nil {
		return nil
	}
	c, ok := ctrl.(*control.Controller)
	if !ok || c == nil {
		return nil
	}
	tab.SessionLeaseMu.Lock()
	lease := tab.SessionLease
	tab.SessionLeaseMu.Unlock()
	return c.BindSessionWriteAuthority(lease)
}

func BindCandidateWriteAuthority(ctrl control.SessionAPI, lease *agent.SessionLease) error {
	concrete, ok := ctrl.(*control.Controller)
	if !ok || concrete == nil {
		return nil
	}
	return control.IssueAndBindWriteAuthority(concrete, lease)
}

// IsSessionWriteAuthorityError reports whether err is the stale/missing
// authority family — the failure shape of a controller whose bound write
// generation no longer matches its session lease (tl 1201).
func IsSessionWriteAuthorityError(err error) bool {
	return errors.Is(err, agent.ErrSessionWriteAuthorityStale) ||
		errors.Is(err, agent.ErrSessionWriteAuthorityMissing)
}

// RepairTabWriteAuthority is the shared two-path repair core of the tl1201
// self-heal (and, since tl1311, of the pump reopen seam). The caller owns the
// residency/read-only/controller preconditions; this body is the actual
// remount:
func RepairTabWriteAuthority(tab *tabcore.WorkspaceTab, concrete *control.Controller) bool {
	key := tab.SessionLeaseRuntimeKey()
	if key == "" {
		key = callSessionRuntimeKey(concrete.SessionPath())
	}
	if key == "" {
		return false
	}

	// Fast path: the tab still holds a live lease — a fresh generation from
	// the same lease object is the whole repair.
	tab.SessionLeaseMu.Lock()
	held := tab.SessionLease
	tab.SessionLeaseMu.Unlock()
	if held != nil && callSessionRuntimeKey(held.Path()) == key &&
		control.IssueAndBindWriteAuthority(concrete, held) == nil {
		return true
	}

	// Takeover path. TryAcquireSessionLease refuses while any live holder
	// keeps the OS lock (in-process registry or foreign window) and takes
	// over a free lock, publishing fresh identity — zombie leases are
	// recovered here without touching the mutual-exclusion verdicts.
	fresh, err := agent.TryAcquireSessionLease(key)
	if err != nil {
		slog.Warn("desktop: stale write authority left un-repaired; lease still held",
			"tab", tab.ID, "holder", err.Error())
		return false
	}
	old := tab.TakeSessionLease()
	callTabAdoptSessionLease(tab, fresh)
	if old != nil {
		old.Release()
	}
	if err := control.IssueAndBindWriteAuthority(concrete, fresh); err != nil {
		slog.Warn("desktop: re-acquired session lease but write authority bind failed", "tab", tab.ID)
		return false
	}
	return true
}

// ── 宿主侧 hook（main init 装配；nil=降级跳过，仅包内裸测试路径）──

// tabAdoptSessionLeaseFn：租约收编（tabs_downgraded 降级函数，F1 批锚定）。
var tabAdoptSessionLeaseFn func(tab *tabcore.WorkspaceTab, lease *agent.SessionLease)

func callTabAdoptSessionLease(tab *tabcore.WorkspaceTab, lease *agent.SessionLease) {
	if tabAdoptSessionLeaseFn == nil {
		return
	}
	tabAdoptSessionLeaseFn(tab, lease)
}

// SetTabAdoptSessionLeaseFn main init 装配入口。
func SetTabAdoptSessionLeaseFn(fn func(tab *tabcore.WorkspaceTab, lease *agent.SessionLease)) {
	tabAdoptSessionLeaseFn = fn
}
