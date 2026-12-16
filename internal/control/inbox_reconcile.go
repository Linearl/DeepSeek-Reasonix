package control

import (
	"log/slog"

	"reasonix/internal/sessioninbox"
)

// inbox_reconcile.go — tl2260 统一恢复对账钩子。
//
// 证据链（tl2260 任务书）：每种恢复形态各挂一个 settle 入口，恢复/重启/
// promote/停摆每加一种形态就漏一种未清扫路径（复发 4 波：tl300/1004/1007/
// 1303）。本文件把「未 settle 项对账清扫」收拢为一个入口：形态只注册触发
// 条件（stage + 是否计划内重启），清扫步骤固定为——
//
//	① RecoverOrphanedInFlightOwnedBy   跨进程孤儿 → Uncertain + settled 探针
//	② SettleConsumedByDelivery         按 id 清扫（tl2260 新面：delivery 戳
//	                                   证明已消费的行，无 blob 读无文本匹配）
//	③ residueMatcher 两步              P15 uncertain 残留 + 1004 consumed 副本
//	                                   （旧条目无字段降级走此路 + 戳→提交崩溃
//	                                   窗口的兜底；residueMatcher 退役观察期，
//	                                   不在本件删）
//	④ SettlePlannedRestartResidue      仅 plannedRestart 形态（840：准入可证
//	                                   的 review park × 交付回执）
//
// 注册形态（stage 即触发条件，wire-stable 常量）：
//   - open           重启（store open；promote 经 adoptDiskSession 换路径后由
//                    ensureInbox 惰性重绑落进本形态——同一钩子，无需独立入口）
//   - rebind         会话换绑 / resume
//   - close          停摆恢复（close 前的进程内最后清扫，1004 面）
//   - edit_resend    编辑重发前置清扫
//   - planned_restart 840 roster 消费点（更新重启）
//
// tl1747：每笔清扫结果按 delivery_decision 结构化打点族落一条（cancel 来源
// 与重试序号已在其自有落点：inbox_cancel.go cancel_source、投递泵
// retry_attempt），reconcile 记录用同族字段键，统计脚本同一 grep 面可并扫。

// Registered reconcile stages. Wire-stable: never rename or reuse one once
// shipped — the structured records and the delivery report both key on them.
const (
	reconcileStageOpen           = "open"
	reconcileStageRebind         = "rebind"
	reconcileStageClose          = "close"
	reconcileStageEditResend     = "edit_resend"
	reconcileStagePlannedRestart = "planned_restart"
)

// inboxReconcileReport is one reconcile pass's outcome, per step.
type inboxReconcileReport struct {
	// deliverySettled lists the rows the id-keyed sweep removed (tl2260).
	deliverySettled []sessioninbox.InboxItemMeta
	// matcherUncertain / matcherConsumed count the P15 / 1004 matcher drops
	// (legacy rows and the stamp→commit crash-window backstop).
	matcherUncertain int
	matcherConsumed  int
	// plannedSettled counts the 840 planned-restart drops (planned form only).
	plannedSettled int
}

// totalSettled is the whole-pass settled-row count for callers that report a
// single number (840 desktop log, edit-resend log).
func (r inboxReconcileReport) totalSettled() int {
	return len(r.deliverySettled) + r.matcherUncertain + r.matcherConsumed + r.plannedSettled
}

// reconcileInboxOnRecovery runs the fixed sweep steps against an open store.
// It never mutates pause state itself — the store passes own their pause
// semantics — and never fails the caller: every step logs and continues, the
// next open's pass remains the backstop.
func (c *Controller) reconcileInboxOnRecovery(st *sessioninbox.Store, stage string, plannedRestart bool) inboxReconcileReport {
	var report inboxReconcileReport
	// ① Cross-restart orphans → Uncertain + settled-probe drop. Same call and
	// ordering every open/rebind ran before the hook existed (task 263/641/589b
	// criteria untouched).
	if _, err := st.RecoverOrphanedInFlightOwnedBy(c.inbox.ownsItem, c.inbox.settled); err != nil {
		slog.Warn("controller: recover inbox on reconcile", "stage", stage, "err", err)
	}
	// ② Id-keyed sweep (tl2260): rows whose durable delivery stamp proves
	// application settle by id — no blob read, no text matching.
	if dropped, err := st.SettleConsumedByDelivery(); err != nil {
		slog.Warn("controller: settle inbox rows by delivery stamp", "stage", stage, "err", err)
	} else if len(dropped) > 0 {
		report.deliverySettled = dropped
		logInboxReconcileDecision(stage, "settled_delivery", dropped)
	}
	// ③ Matcher steps: legacy rows (no stamp) take the content-matching path
	// exactly as before this field existed; stamped rows that fell inside the
	// stamp→commit crash window keep the same backstop. Both faces are
	// disjoint, idempotent, and cheap on an empty residue set.
	if matcher := c.inbox.residueMatcher(st.SessionPath()); matcher != nil {
		if dropped, err := st.SettleAppliedResidue(matcher); err != nil {
			slog.Warn("controller: settle applied inbox residue", "stage", stage, "err", err)
		} else {
			report.matcherUncertain = dropped
		}
		if dropped, err := st.SettleConsumedGuidanceResidue(matcher); err != nil {
			slog.Warn("controller: settle consumed guidance residue", "stage", stage, "err", err)
		} else {
			report.matcherConsumed = dropped
		}
	}
	// ④ Planned-restart sweep: only the registered planned form supplies the
	// admission evidence (the roster consumption point) — 840's contract is
	// unchanged, it just runs as a hook step now.
	if plannedRestart && c.inbox.settledItem != nil {
		if dropped, err := st.SettlePlannedRestartResidue(c.inbox.settledItem); err != nil {
			slog.Warn("controller: planned-restart guidance settle", "stage", stage, "err", err)
		} else {
			report.plannedSettled = dropped
		}
	}
	if total := report.totalSettled(); total > 0 {
		slog.Info("controller: inbox reconcile pass",
			"stage", stage,
			"settled", total,
			"by_delivery_id", len(report.deliverySettled),
			"by_matcher_uncertain", report.matcherUncertain,
			"by_matcher_consumed", report.matcherConsumed,
			"planned_restart", report.plannedSettled,
		)
	}
	return report
}

// reconcileInboxOnRecoverySnapshot is the snapshot tail of the hook: the
// sweep runs before the snapshot so the recovered notice counts only
// surviving work (the ordering contract ensureInbox/rebindInbox already
// pinned). Callers emit the notice in their own style — ensureInbox inline,
// rebindInbox via goroutine — because the two sites' sink-readiness differs.
func (c *Controller) reconcileInboxOnRecoverySnapshot(st *sessioninbox.Store, stage string, plannedRestart bool) (sessioninbox.InboxSnapshot, inboxReconcileReport) {
	report := c.reconcileInboxOnRecovery(st, stage, plannedRestart)
	return st.Snapshot(), report
}

// reconcileInboxStageSweep is the registered-form entry for in-process
// stages: close（停摆恢复）and edit_resend route through here, so their sweep
// is the same hook the open/rebind forms run — adding a recovery form means
// registering a stage, never copying a settle chain again.
func (c *Controller) reconcileInboxStageSweep(stage string) inboxReconcileReport {
	st, err := c.ensureInbox()
	if err != nil {
		slog.Warn("controller: inbox reconcile sweep", "stage", stage, "err", err)
		return inboxReconcileReport{}
	}
	_, report := c.reconcileInboxOnRecoverySnapshot(st, stage, false)
	return report
}

// logInboxReconcileDecision emits one structured record per row the id-keyed
// sweep settled, in the tl1747 delivery-decision record family
// (delivery_decision / decision_reason / session / msg_id) so the cancel,
// delivery and recovery record sets stay grep-able with one shape.
func logInboxReconcileDecision(stage, decision string, dropped []sessioninbox.InboxItemMeta) {
	for _, item := range dropped {
		slog.Info("session-collab delivery decision",
			"delivery_decision", decision,
			"decision_reason", stage,
			"session", item.CollabMailTo,
			"topic", "",
			"msg_id", item.ID,
			"source", item.Source,
			"item_state", string(item.State),
			"delivery_state", string(item.Delivery),
		)
	}
}
