package main

// 任务 1206 — 开轮仲裁抽象层（579 族 SSOT，用户 2026-10-27 拍板：「四个触发源
// 没问题，中间有一个抽象层统一负责不就行了么」）。
//
// 病根：579 家族六件反复（579 重试 / 887 target 不含无 tab 会话 / 1007 已读
// 没开轮记账分叉 / 1185 skeleton 三处判定两说有一说否）共用同一个根——「没在
// 跑的会话收到消息后谁负责拉起来」没有唯一裁判。四个触发源（①信箱补位 drain
// ②579 空闲开轮桥 ③tab 恢复补链 ④恢复面板 resume）各自判断 tab/runtime/lease
// 状态，判定条件互不一致，每条路口各漏过一种形态。
//
// 本文件是唯一裁判（SSOT）：
//   - 三态判定 canWakeSession：tab（含 skeleton 语义）/runtime（含 detached 与
//     构建在飞 buildCancel）/lease（StartupErrLeaseHeld，租约在他处）一个函数
//     回答唯一问题——「此会话是否可开轮、谁负责、排除原因」（任务书原话
//     canWake(session) → {可开轮?, 责任方, 排除原因}）；
//   - 幂等 claimWake：同一会话同一时刻至多一个拉起认领在飞，并发触发（桥+drain
//     同窗）时后到者全路短路——防 887 双开、防双份回答；
//   - 记账单点 recordWakeOutcome / WakeLedgerFor：开轮成功/失败/跳过原因回写
//     单一状态位，四路共用一个可查询的账本——1007 的「已读没开轮、原因无处查」
//     分叉随之消（570 回执仍是发送方侧的持久通道，账本是进程内的归因单点）。
//
// 触发源只管「时机」（pump tick / 恢复点 / 面板点击），仲裁层管「条件与唯一性」。
// 四个触发源的源文件不允许再出现直接的 tab/runtime/lease 状态判定——由
// TestWakeArbiterSourcesAskArbiter 源码守卫钉住（含下限自证）。
//
// 范围护栏（任务书）：本件不动四触发源的时机逻辑——pump 周期、空闲窗口、579
// 三振预算、恢复点次序、面板交互全部原样；改的只是「谁来做状态判定」。

import (
	"maps"
	"reasonix/desktop/internal/desktop/appstate"
	"strings"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/control"
)

// dormantWakeCtrlForSessionPath returns the published controller bound to
// sessionPath across visible tabs AND detached runtimes (controllerForSessionPath
// only scans a.tabs — a parked stand-up would otherwise read as "never
// published" and burn the whole wake timeout), plus the first build error of a
// bound tab so a failed build can fail the wake fast.
// 任务 1206：自 session_collab_dormant_wake.go 搬入仲裁层——这是 attach 探测
// 的状态扫描本体，四触发源共用。
func (a *App) dormantWakeCtrlForSessionPath(sessionPath string) (control.SessionAPI, string) {
	want := sessionRuntimeKey(sessionPath)
	if want == "" || a == nil {
		return nil, ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	var startupErr string
	for _, tab := range a.tabs {
		if tab == nil || tab.Removed {
			continue
		}
		if !tabMatchesSessionKey(tab, want) {
			continue
		}
		if tab.Ctrl != nil {
			return tab.Ctrl, ""
		}
		if startupErr == "" {
			startupErr = tab.StartupErr
		}
	}
	for _, tab := range a.detachedSessions {
		if tab == nil || tab.Ctrl == nil {
			continue
		}
		if tabMatchesSessionKey(tab, want) {
			return tab.Ctrl, ""
		}
	}
	return nil, startupErr
}

// appstate.WakeClaimant 是认领方（四个触发源各一个名字），记账归因用。

const (
	wakeClaimantDrain   appstate.WakeClaimant = "drain_standup"  // ① 信箱补位
	wakeClaimantBridge  appstate.WakeClaimant = "bridge_dormant" // ② 579 桥 dormant 拉起
	wakeClaimantRestore appstate.WakeClaimant = "restore_chain"  // ③ tab 恢复补链
	wakeClaimantPanel   appstate.WakeClaimant = "panel_resume"   // ④ 恢复面板
)

// sessionCollabLiveTargets is every place a message can land without first
// standing anything up: visible tabs bound to a session, plus detached runtimes
// whose tab was closed but whose work is still alive. Only the contacts in
// pendingContacts are considered, so an idle pass costs nothing.
// 任务 1206：自 session_collab.go 搬入仲裁层——投递面的表面判定收口到
// wakeSurfaceLive 单点；可见臂自本件起回填 ctrl（扫描时已验过 Ctrl != nil，
// 消费方无需再经 tabByID 二次解析）。
func (a *App) sessionCollabLiveTargets(pendingContacts []string) []sessionCollabTarget {
	want := map[string]bool{}
	for _, c := range pendingContacts {
		want[c] = true
	}
	out := append([]sessionCollabTarget(nil), a.sessionCollabTargets()...)
	seen := map[string]bool{}
	for _, t := range out {
		seen[t.contactID] = true
	}

	a.mu.Lock()
	detached := make([]*WorkspaceTab, 0, len(a.detachedSessions))
	for _, tab := range a.detachedSessions {
		if tab != nil {
			detached = append(detached, tab)
		}
	}
	a.mu.Unlock()

	for _, tab := range detached {
		if !wakeSurfaceLive(tab) {
			continue
		}
		path := strings.TrimSpace(tab.Ctrl.SessionPath())
		if path == "" {
			continue
		}
		contact := agent.SessionContactID(path)
		if contact == "" || seen[contact] {
			continue
		}
		if len(want) > 0 && !want[contact] {
			continue
		}
		seen[contact] = true
		out = append(out, sessionCollabTarget{
			tabID:     tab.ID,
			contactID: contact,
			detached:  true,
			topicID:   strings.TrimSpace(tab.TopicID),
			ctrl:      tab.Ctrl,
		})
	}
	return out
}

// sessionCollabTargets snapshots open tabs that own a registered contact_id.
// Sessions that never registered one are skipped: nothing can address them yet.
// 任务 1206：表面资格判定经仲裁层 wakeSurfaceLive（Ctrl/ReadOnly/Spectator/
// removed 单点语义），可见臂回填 ctrl。
func (a *App) sessionCollabTargets() []sessionCollabTarget {
	a.mu.Lock()
	tabs := make([]*WorkspaceTab, 0, len(a.tabs))
	for _, tab := range a.tabs {
		if tab != nil && !tab.Removed {
			tabs = append(tabs, tab)
		}
	}
	// Snapshot under the same lock as the tabs: a concurrent close could flip
	// the activeTabID between the read and the loop, and an unlocked read would be a
	// data race.
	activeTabID := a.activeTabID
	a.mu.Unlock()

	var out []sessionCollabTarget
	seen := map[string]bool{}
	for _, tab := range tabs {
		if !wakeSurfaceLive(tab) {
			continue
		}
		path := strings.TrimSpace(tab.Ctrl.SessionPath())
		if path == "" {
			continue
		}
		key := strings.ToLower(path)
		if seen[key] {
			continue
		}
		contact := agent.SessionContactID(path)
		if contact == "" {
			continue
		}
		seen[key] = true
		out = append(out, sessionCollabTarget{
			tabID:     tab.ID,
			contactID: contact,
			activeTab: tab.ID == activeTabID,
			topicID:   strings.TrimSpace(tab.TopicID),
			ctrl:      tab.Ctrl,
		})
	}
	return out
}

// ── 波4 R1b 薄壳与别名（仲裁核迁 internal/desktop/session 后的调用面保全）──
// 分层归属=绑定壳：App 方法签名保形（30+ 消费点零改动），体经包函数委托；
// 快照取数（tabs/detached）在本壳 a.mu.RLock 内完成——锁获取点留 main
// （评估报告 §6-2 铁律）。类型/常量/纯函数别名共享包内定义。

type wakeVerdict = session.WakeVerdict

// wakeHostOf 在 a.mu.RLock 内装配 tab 注册表快照（锁获取点留 main）。
func (a *App) wakeHostOf() *session.WakeHost {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return &session.WakeHost{
		Tabs:     maps.Clone(a.tabs),
		Detached: maps.Clone(a.detachedSessions),
	}
}

func (a *App) canWakeSession(sessionPath string) wakeVerdict {
	return session.CanWakeSession(&a.wake, a.wakeHostOf(), sessionPath)
}

func (a *App) sessionHasLiveRuntimeForPath(sessionPath string) bool {
	return session.SessionHasLiveRuntimeForPath(&a.wake, a.wakeHostOf(), sessionPath)
}

func (a *App) claimWake(sessionPath string, claimant appstate.WakeClaimant) (release func(), ok bool) {
	return session.ClaimWake(&a.wake, sessionPath, claimant)
}

func (a *App) recordWakeOutcome(entry appstate.WakeLedgerEntry) {
	session.RecordWakeOutcome(&a.wake, entry)
}

func (a *App) WakeLedgerFor(sessionPath string) (appstate.WakeLedgerEntry, bool) {
	return session.WakeLedgerFor(&a.wake, sessionPath)
}

func (a *App) wakeStandUpGate(sessionPath string, claimant appstate.WakeClaimant) (release func(), res session.WakeGateResult) {
	return session.WakeStandUpGate(&a.wake, a.wakeHostOf(), sessionPath, claimant)
}

func wakeSurfaceLive(tab *WorkspaceTab) bool { return session.WakeSurfaceLive(tab) }

func wakeTabRuntimeLive(tab *WorkspaceTab) bool { return session.WakeTabRuntimeLive(tab) }

func wakeTabLiveCtrl(tab *WorkspaceTab) control.SessionAPI { return session.WakeTabLiveCtrl(tab) }

func tabMatchesSessionKeyDispatch(tab *WorkspaceTab, want string) bool {
	return session.TabMatchesSessionKey(tab, want)
}

const (
	wakeOpened  = session.WakeOpened
	wakeSkipped = session.WakeSkipped
	wakeFailed  = session.WakeFailed
	wakeOwned   = session.WakeOwned
	wakeResumed = session.WakeResumed
)

const wakeStandUpInFlightReason = session.WakeStandUpInFlightReason

// wakeOwner* 常量别名（root 测试消费；包内 WakeOwner* 为权威名）。
const (
	wakeOwnerNone     = session.WakeOwnerNone
	wakeOwnerLiveTab  = session.WakeOwnerLiveTab
	wakeOwnerDetached = session.WakeOwnerDetached
	wakeOwnerBuilding = session.WakeOwnerBuilding
)

type wakeGateResult = session.WakeGateResult
