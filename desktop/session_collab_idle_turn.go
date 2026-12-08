package main

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/sessioninbox"
)

// 任务 569：空闲开轮桥（desktop 侧接上 Bot/ACP 已有的 inbox 开轮链路，「接桥」非「造桥」）。
// 任务 579：三合一修订——①桥去开关，始终打开（用户口径「不需要做成可以开关的
// 特性」）；②③开轮失败不再无限重试：每个卡住的队首 item 至多 3 次尝试，
// 用尽后保留队列、写 570 回执（open_retry_exhausted）并留 Error 日志——旧行为
// 是每 4s 一个 pump tick 无限重开且只写 log，永不终止。
//
// 问题（568 诊断 + 2026-10-07 调研核实）：desktop pump 每 4s 只做投递——MailStore →
// 目标会话 inbox 落箱 → Ack，不含任何开轮；消费锚定在「目标会话的 turn 内」。steer
// 在目标空闲时无法注入当轮，降级为排队 follow-up 后，controller 内建调度器对
// detached runtime 失效：（568 时代诊断）desktop/turn_admission.go 的
// beforeInboxDispatch 当时只在可见 tab 里找 owner，detached runtime 找不到 →
// 返回 ErrInboxRuntimeUnpublished → dispatchInboxOnce 把这次 kick 当 idle 丢弃
// （579 已改为留痕 + 有界重试）→ 消息永远躺在持久信箱（实测 21 会话 600+ 条、
// 单会话最高 233 条，夜间无人值守时段损失约 5 小时产能）。
// ★2026-10-27 更正（tl 1185）：上一段「只在可见 tab 里找 owner」是 568 时代现场，
// 现状 owner 查找已遍历 runtimeTabsLocked（tabs+detachedSessions，见
// turn_admission.go beforeInboxDispatch）——真正的残留盲区改为「重启后 Ctrl=nil
// 的 skeleton tab 三条 target 路径全部拒绝」，由 dormant 反查收窄守卫修复。历史
// 因果链保留于此，勿再拿旧文当现状引用。→
//
// Bot/ACP 有现成开轮链路：Controller.RunInboxTurn（internal/control/inbox_run.go，
// 注释原文 "Bot and ACP use this path"），调用方在 internal/acp/inbox_drain.go:38 与
// internal/bot/gateway.go:2271；desktop 此前无调用。本文件把该链路接到 pump 上。
//
// 四条硬边界（任务书 + 579 补充件，逐条落点）：
//  1. 触发 = 目标会话空闲持续 sessionCollabIdleTurnDelay（N 秒）+ inbox 存在排队
//     follow-up。N 常量取 45s（任务书给 30-60s 区间，取中位）：短于它容易抢在用户
//     两次输入之间开轮，长于它削弱消除静默死锁的时效。pump 周期 4s 是测量分辨率，
//     实际消费延迟 = max(N - 已空闲时长, 0) + 至多一个 pump 周期。
//  2. 不打断用户 = 仅非 active tab 开轮；detached runtime 无可见 tab，天然满足。
//  3. guard 对齐 = 走 Bot/ACP 同一条 RunInboxTurn：轮内动作服从该会话既有的审批/
//     guard 机制（ToolApprovalMode、guard 轮约束），本桥不新增任何能力面、不传任何
//     额外指令——消费的就是已落箱的那条 follow-up 原文。
//  4. 与 experimental_collab_background_delivery（task 224）互斥：该开关开启时 pump
//     本就退出投递（drain_inbox 是唯一消费者），桥随 sweep 门整体停用，两条消费
//     模式不叠加。579 移除的是本桥自己的开关，这条互斥守卫原样保留。
//
// 另一处保守约束（任务709 细化）：inbox 处于 paused 时——
//   - 用户显式暂停（UserPaused）：绝不开轮——暂停是用户意志，桥不越；
//   - 自动暂停（重启恢复 / 重开带遗留队列 / 错误防护，Paused&&!UserPaused）：
//     桥在开轮前先解除该暂停再开轮。579 之前的实现把一切 paused 都当用户
//     持有，长期闲置（stale）会话在重开时被自动暂停后，新投递的协作消息
//     永远静默（708 派单实测 10+ 分钟不开轮，人工唤醒才消费）——盲区即此。
//     自动暂停不是用户意志，且只有存在可认领的排队工作（queuedID != ""）
//     时桥才会走到唤醒，纯待人工检视的架子（Uncertain）不会被打扰。

// sweepIdleInboxTurns is the App-facing adapter: flatten the live collab
// targets (visible non-active tabs + detached runtimes) and run one bridge
// pass. Called from the pump's drainOnce so the bridge rides the existing 4s
// tick and the existing sessionCollabEnabled gate. 任务579①: the bridge has no
// switch of its own any more — the only gate left is the drain_inbox mutual
// exclusion (守卫④).
func (p *sessionCollabPump) sweepIdleInboxTurns(now time.Time) {
	if !idleTurnSweepActive(collabBackgroundDelivery()) {
		// drain_inbox 模式（task 224）：pump 不投递、降级不产生，桥不叠加。
		return
	}
	var targets []idleTurnTargetView
	// 任务887: contacts covered by a live runtime this pass — the dormant
	// reverse lookup must never stand up a session the live half already owns.
	covered := map[string]bool{}
	targets = append(targets, p.idleTurnTargetViews(p.app.sessionCollabLiveTargets(nil), covered, now)...)
	// 任务887: 第三态——durable inbox 有排队 follow-up、本进程却没有任何
	// runtime 的会话（从未打开/重启后不落盘）。反查出的候选注入同一趟
	// sweepTargets：空闲窗口、579 三振、in-flight 去重、570 回执、709 唤醒
	// 全部复用；唯一新增是 run 前按需拉起 runtime（wakeDormantRuntime）。
	targets = append(targets, p.dormantIdleTurnTargets(now, covered)...)
	p.idleTurns.SweepTargets(targets, now)
}

// foregroundHealer is the heal seam a tab controller must expose for the
// foreground pass; real *control.Controller satisfies both. Kept as a narrow
// interface so fakes can record the calls without a live runtime.
type foregroundHealer interface {
	HealStuckFinishing(maxAge time.Duration) (healed bool, stalledFor time.Duration)
	HealStalledRunning(maxQuiet time.Duration) (healed bool, stalledFor time.Duration)
	// tl2094 third shape: canceling held with no live turn (the 20261208
	// 17.8-minute badge-stuck scene).
	HealStuckCanceling(maxAge time.Duration) (healed bool, stalledFor time.Duration)
}

// sweepForegroundTurnHeals is the tl1304 ④ 最小扩面: the 796/1288 heal seams
// were reachable only through the collab sweep — a plain (non-collab) tab
// wedged into the same phantom-busy shapes had NO unattended self-heal at all
// (sweep 只扫 collab targets/dormant，session_collab_idle_turn.go 原 791-821
// 边界), and even a collab target sitting on the ACTIVE tab was skipped
// (边界 2 的 continue 在 heal 判定之前). This pass walks every tab-registry
// surface — active or not, collab or not — and offers the controller the same
// two heals with the same thresholds (idleTurnFinishingStuckTimeout /
// idleTurnRunningStuckTimeout). All protective conditions stay inside the
// heal methods (closed/rotating/parked/compaction/background jobs/ledger
// quiet): a healthy long turn with fresh ledger activity is never abandoned,
// a finishing window younger than the threshold is never touched, and the
// 796 queued-follow-up precondition deliberately does NOT apply here — the
// phantom projection must clear even when nothing is queued (same rationale
// as the 1288 seam). Runs on the pump tick BEFORE the collab gates: the
// shapes it heals are collab-independent. Double coverage with the collab
// sweep is harmless — both seams are guarded no-ops once healed.
func (p *sessionCollabPump) sweepForegroundTurnHeals(now time.Time) {
	type foregroundTarget struct {
		tabID string
		ctrl  control.SessionAPI
	}
	p.app.mu.RLock()
	targets := make([]foregroundTarget, 0, len(p.app.tabs))
	for tabID, tab := range p.app.tabs {
		if tab == nil || tab.Ctrl == nil {
			continue
		}
		targets = append(targets, foregroundTarget{tabID: tabID, ctrl: tab.Ctrl})
	}
	p.app.mu.RUnlock()
	for _, target := range targets {
		healer, ok := target.ctrl.(foregroundHealer)
		if !ok {
			continue // controller without the heal seams (older builds, fakes)
		}
		st := target.ctrl.RuntimeStatus()
		// 796 shape: finishing-only window held past the threshold (wedged
		// TurnDone fan-out). The controller re-verifies every precondition.
		if st.Finishing && st.FinishingSinceUnix != 0 &&
			now.Sub(time.Unix(st.FinishingSinceUnix, 0)) >= idleTurnFinishingStuckTimeout {
			if healed, stuck := healer.HealStuckFinishing(idleTurnFinishingStuckTimeout); healed {
				log.Printf("[idle-turn-sweep] tab=%s healed finishing-only gate (foreground pass, wedged %s >= %s; tl1304 ④)",
					target.tabID, stuck.Round(time.Second), idleTurnFinishingStuckTimeout)
			}
			continue
		}
		// 1288 shape: running held by a wedged body (no finishing window).
		// The controller-side check re-verifies parked/compaction/background
		// jobs/ledger quiet, so a long-but-alive foreground tool is never
		// abandoned here.
		if st.Running && !st.Finishing {
			if healed, stuck := healer.HealStalledRunning(idleTurnRunningStuckTimeout); healed {
				log.Printf("[idle-turn-sweep] tab=%s healed stalled-running turn (foreground pass, no turn activity for %s, threshold %s; tl1304 ④)",
					target.tabID, stuck.Round(time.Second), idleTurnRunningStuckTimeout)
			}
		}
		// tl2094 third shape: canceling held past the threshold with no live
		// turn (running=false + finishing=false). Mutually exclusive with both
		// shapes above by construction. A live stop (running=true while
		// canceling) is the NORMAL canceling face and never reaches here; the
		// age anchor comes from RuntimeStatus.CancelRequestedSinceUnix (the
		// Stop press stamped it), so the heal judges held time, not vibes.
		if st.CancelRequested && !st.Running && !st.Finishing && st.CancelRequestedSinceUnix != 0 {
			held := now.Sub(time.Unix(st.CancelRequestedSinceUnix, 0))
			if held >= idleTurnCancelingStuckTimeout {
				if healed, stuck := healer.HealStuckCanceling(idleTurnCancelingStuckTimeout); healed {
					log.Printf("[idle-turn-sweep] tab=%s healed wedged canceling flag (foreground pass, held %s >= %s; tl2094)",
						target.tabID, stuck.Round(time.Second), idleTurnCancelingStuckTimeout)
				}
			}
		}
	}
}

// idleTurnTargetViews flattens one sweep pass's live collab targets into sweep
// views. 任务922（886 机制②）: sessionCollabTargets builds visible-tab targets
// WITHOUT the ctrl field, so the previous unconditional `t.Ctrl == nil`
// skip made the bridge blind to every visible tab — including an over-limit
// long session left sitting on one (2026-10-14 新6 现场：reattach 后会话在
// 可见 tab，桥全程看不见，queued_followup 4 次 drain 空转无人接续；佐证是
// 生产日志 decision=skip:active_tab 0 条——该分支当时不可达）。Resolve the
// controller through the tab registry — the same tabByID.Ctrl fallback
// collabSessionWorkDetail (任务667) already uses — so visible tabs rejoin the
// 569 设计内的桥可见性（「仅非 active tab 开轮」的边界 2 仍在 sweepTargets
// 内判定，active tab 照旧不开）。filled marks which contacts received a view
// (887 dormant reverse lookup must not stand up a session the live half owns).
func (p *sessionCollabPump) idleTurnTargetViews(live []sessionCollabTarget, filled map[string]bool, now time.Time) []idleTurnTargetView {
	var views []idleTurnTargetView
	for _, t := range live {
		if t.contactID != "" {
			filled[t.contactID] = true
		}
		// 任务1206：ctrl 解析收口仲裁层——扫描器（sessionCollabTargets/LiveTargets，
		// 均在 session_wake_arbiter.go）已在扫描时验活并回填 ctrl。此处只剩
		// 「快照与 sweep 之间 runtime 消失」的竞态留痕（886 形态），不再经
		// tabByID 二次判定。
		ctrl := t.ctrl
		if ctrl == nil {
			// 留痕不再静默：target 快照与 sweep 之间 runtime 消失正是 886
			// 隐蔽盲区的形状，一行日志让下一次现场可直接读出。
			log.Printf("[idle-turn-sweep] contact=%s tab=%s skip:no_ctrl_resolvable (target snapshot lost its runtime before the sweep)", t.contactID, t.tabID)
			continue
		}
		view := idleTurnTargetView{ ContactID: t.contactID,  TabID: t.tabID,  ActiveTab: t.activeTab}
		st := ctrl.RuntimeStatus()
		view.Running = st.Running
		// 任务796: the raw TurnDone fan-out window and its age. RuntimeStatus.
		// Running merges running||finishing, so a wedged fan-out is invisible
		// in view.Running — the sweep classifies the leak from these two.
		view.Finishing = st.Finishing
		if st.FinishingSinceUnix != 0 {
			view.FinishingFor = now.Sub(time.Unix(st.FinishingSinceUnix, 0))
		}
		snap := ctrl.InboxSnapshot()
		// 任务709: pause provenance — only a user-held pause mutes the bridge;
		// an automatic pause (restart recovery / reopen backlog) becomes a
		// wake at open time. paused and autoPaused are mutually exclusive.
		view.Paused = snap.Paused && snap.UserPaused
		view.AutoPaused = snap.Paused && !snap.UserPaused
		view.Resume = func() error {
			_, err := ctrl.ResumeInboxAutoPause()
			return err
		}
		// 任务796: durable state summary for the sweep observability line.
		view.ItemsSummary = summarizeInboxItems(snap.Items)
		view.Heal = func() (bool, time.Duration) {
			return ctrl.HealStuckFinishing(idleTurnFinishingStuckTimeout)
		}
		// tl1288: the running-turn body wedged seam — same discipline as the
		// finishing heal above, for the shape that holds running=true.
		view.HealStalledRunning = func() (bool, time.Duration) {
			return ctrl.HealStalledRunning(idleTurnRunningStuckTimeout)
		}
		// tl1311: the pump-side reopen seam. Visible and detached tabs both
		// resolve through the registry scan inside the App helper, so one
		// closure covers both surfaces; tabID-less targets (none today among
		// live targets) keep the nil seam.
		if t.tabID != "" {
			tabID := t.tabID
			view.HealWriteAuthority = func() bool {
				return p.app.healCollabTargetWriteAuthority(tabID)
			}
		}
		for _, item := range snap.Items {
			if item.State == sessioninbox.StateQueued {
				view.QueuedID = item.ID
				view.QueuedCollabMsgID = item.CollabMsgID
				view.QueuedCollabMailTo = item.CollabMailTo
				view.QueuedSource = item.Source
				break
			}
		}
		view.Run = ctrl.RunInboxTurn
		exhausted := p.recordIdleTurnExhausted
		if t.tabID != "" {
			// 任务731 S2 (收信后异常态无法开轮的合并线形态): the bridge has
			// spent its opening budget on this queue head — escalate one
			// session-level wake through the autopilot watchdog. The
			// watchdog re-checks the autopilot master switch at fire time,
			// so non-autopilot targets stay exactly as today (receipt only).
			tabID := t.tabID
			exhausted = func(contactID, itemID, collabMsgID, collabMailTo, source string, attempts int, lastErr error) {
				p.recordIdleTurnExhausted(contactID, itemID, collabMsgID, collabMailTo, source, attempts, lastErr)
				p.app.escalateStuckInboxForTab(tabID, attempts, lastErr)
			}
		}
		view.Exhausted = exhausted
		view.Retrying = p.recordIdleTurnRetrying
		views = append(views, view)
	}
	return views
}

// recordIdleTurnRetrying persists the per-attempt intermediate state as a
// failed_retrying receipt (任务1017 批C-D), so get_message_status answers
// "retrying N/3" while the budget is not yet spent — the 2026-10-19 现场's
// silence (sender saw queued_followup forever, log-only attempts) is what
// this closes. Best-effort like the exhausted receipt: a failure only costs
// visibility. A later success or the terminal exhausted receipt overwrites it.
func (p *sessionCollabPump) recordIdleTurnRetrying(contactID, itemID, collabMsgID, collabMailTo, source string, attempts int, lastErr error) {
	if collabMsgID == "" {
		return // local queue entry: no mail message to answer
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	detail := fmt.Sprintf("目标空闲开轮第 %d/%d 次尝试未成功（%v）；消息保留在目标收件箱队列，未丢失，桥将自动重试", attempts, idleTurnMaxAttempts, lastErr)
	if err := store.RecordDeliveryReceipt(context.Background(), sessioncollab.DeliveryReceipt{
		MessageID: collabMsgID,
		From:      strings.TrimPrefix(source, "collab:"),
		To:        collabMailTo,
		Outcome:   sessioncollab.ReceiptFailedRetrying,
		Detail:    detail,
		Attempts:  attempts,
	}); err != nil {
		log.Printf("[session-collab] idle-turn retrying receipt for %s: %v", collabMsgID, err)
	}
}

// recordIdleTurnExhausted persists the spent opening budget as a 任务570
// delivery receipt (outcome open_retry_exhausted), so get_message_status can
// tell the sender the truth instead of leaving the queued_followup green light
// standing. Best-effort: the item itself is already durable in the target
// inbox; a receipt failure only costs visibility, never the message.
func (p *sessionCollabPump) recordIdleTurnExhausted(contactID, itemID, collabMsgID, collabMailTo, source string, attempts int, lastErr error) {
	if collabMsgID == "" {
		return // local queue entry: no mail message to answer
	}
	mailDir := config.SessionCollabMailDir()
	if mailDir == "" {
		return
	}
	store := sessioncollab.NewMailStoreWithHopLimit(mailDir, sessionCollabHopLimit())
	detail := fmt.Sprintf("目标空闲开轮尝试 %d 次未成功（%v）；消息仍保留在目标会话收件箱队列，未丢失，可人工重试", attempts, lastErr)
	if err := store.RecordDeliveryReceipt(context.Background(), sessioncollab.DeliveryReceipt{
		MessageID: collabMsgID,
		From:      strings.TrimPrefix(source, "collab:"),
		To:        collabMailTo,
		Outcome:   sessioncollab.ReceiptOpenRetryExhausted,
		Detail:    detail,
		Attempts:  attempts,
	}); err != nil {
		log.Printf("[session-collab] idle-turn exhaustion receipt for %s: %v", collabMsgID, err)
	}
}
