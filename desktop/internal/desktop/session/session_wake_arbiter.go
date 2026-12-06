package session

import (
	"time"

	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/control"
)

// wake_arbiter.go — 任务1206 开轮仲裁层（tl2011 波4 R1 迁移自根 session_wake_arbiter.go；
// 分层归属=域服务）。形态=草案④「注册表函数显式参数化」：
//   - 状态面 a.wake（appstate.WakeArbiter，C 批已下沉、字段全导出）以指针入参；
//     arbiter.Mu 为状态对象自有锁（迁移前方法体即在此获取），锁纪律铁律（评估
//     报告 §6-2）针对 App.mu，不适用本件；
//   - tab 注册表面（a.tabs/a.detachedSessions 快照）经 main 壳在其 RLock 内取拷贝
//     传入（WakeHost），锁获取点留 main；
//   - sessionRuntimeKey 经波2 hook（SetSessionRuntimeKeyFn）复用；
//   - TabMatchesSessionKey 包内私有副本（源自 session_collab_dormant_wake.go，双份
//     同改义务登记 handoff §波4——先例 unixMilliOrZero tl2009）。
// tl1206/579 族 SSOT 注释随符号走（任务 1185 种子判据/887 幂等短路/验收④账本可查）。

// WakeHost 是仲裁层对 App 侧 tab 注册表快照的取数面（main 壳在其 RLock 内装配）。
type WakeHost struct {
	Tabs     map[string]*tabcore.WorkspaceTab
	Detached map[string]*tabcore.WorkspaceTab
}

type WakeOwner string

const (
	// WakeOwnerNone 本进程没有任何机制负责——触发源可以按需拉起。
	WakeOwnerNone WakeOwner = "none"
	// WakeOwnerLiveTab 可见 tab 的活 runtime 负责（Ctrl 已发布）。
	WakeOwnerLiveTab WakeOwner = "live_tab"
	// WakeOwnerDetached detached runtime 负责（tab 关了工作还在）。
	WakeOwnerDetached WakeOwner = "detached"
	// WakeOwnerBuilding 构建在飞（buildCancel != nil）——机制已运行，重复拉起
	// 会竞争出第二次构建（1185 反向判据：表现为偶发双份回答）。
	WakeOwnerBuilding WakeOwner = "building"
)

// WakeVerdict 是 CanWakeSession 的裁定：tab/runtime/lease 三态快照 + 责任方。
// 字段全部是只读快照，调用方不得据以修改任何状态。
type WakeVerdict struct {
	// Owner 是本进程当前的开轮责任方（none = 无人负责，可拉起）。
	Owner WakeOwner
	// Unaddressable：会话路径为空/无法建立运行时键——fail-closed，永不可拉起。
	Unaddressable bool
	// HasSurface：tab 态——本进程存在绑定该会话的表面（含 skeleton，含 detached）。
	HasSurface bool
	// RuntimeLive：runtime 态——Ctrl 已发布或构建在飞（任务 1185 判据，本文件
	// 是该判据的唯一出处；SessionHasLiveRuntimeForPath 是它的薄委托）。
	RuntimeLive bool
	// LeaseHeldElsewhere：lease 态——某绑定表面记着 StartupErrLeaseHeld（上次
	// 构建因会话租约被他处持有而失败）。此时拉起只会撞锁空转，仲裁层否。
	LeaseHeldElsewhere bool
	// ReadOnly / Spectator：任一活 runtime 表面的只读/旁观标记（记账与归因用；
	// 投递面本就排除它们，见 WakeSurfaceLive）。
	ReadOnly  bool
	Spectator bool
}

// OwnedLive 报告本进程已有活机制负责该会话——触发源应当让位（covered），
// 不得再拉起。这正是 1185 收窄后的判据。

// WakeSurfaceLive 是「这个表面能否承接投递/开轮」的唯一判据：活 runtime
// （Ctrl 已发布）+ 可写 + 非旁观 + 未移除。1185 的 skeleton 语义（Ctrl=nil
// 不算活）由此单点定义——四个触发源的投递面扫描全部经它判定。
func WakeSurfaceLive(tab *tabcore.WorkspaceTab) bool {
	return tab != nil && !tab.Removed && tab.Ctrl != nil && !tab.ReadOnly && !tab.Takeover.Spectator
}

// WakeTabRuntimeLive 是仲裁层的 per-tab 臂：这张表面（非 removed）是否持有活
// runtime（Ctrl 已发布或构建在飞）。恢复链③作用在具体 tab 上（tab 可以还没有
// SessionPath），问的是「这张表面的 runtime 活不活」，与路径臂同判据（1185
// 语义），同在本文件单点定义。
func WakeTabRuntimeLive(tab *tabcore.WorkspaceTab) bool {
	return tab != nil && !tab.Removed && (tab.Ctrl != nil || tab.BuildCancel != nil)
}

// WakeTabLiveCtrl 是 per-tab 臂的取用器：触发源从仲裁层拿已发布控制器，
// 不直接读 tab.Ctrl（源码守卫钉住）。
func WakeTabLiveCtrl(tab *tabcore.WorkspaceTab) control.SessionAPI {
	if !WakeTabRuntimeLive(tab) {
		return nil
	}
	return tab.Ctrl
}

// CanWakeSession 回答唯一问题：「此会话是否可开轮、谁负责、排除原因」。
// tab/runtime/lease 三态判定全部收口在这里；空路径 fail-closed（无人负责也
// 不可拉起——无路径的会话无法建立运行时键）。
func CanWakeSession(wake *appstate.WakeArbiter, host *WakeHost, sessionPath string) WakeVerdict {
	want := callSessionRuntimeKey(sessionPath)
	if want == "" || wake == nil {
		return WakeVerdict{Owner: WakeOwnerNone, Unaddressable: true}
	}
	v := WakeVerdict{Owner: WakeOwnerNone}
	promote := func(owner WakeOwner) {
		// 责任方优先级：可见 tab > detached > 构建在飞（人在哪个面前，谁负责
		// 的可读性最高）；构建在飞只在没有已发布 runtime 时显露。
		switch v.Owner {
		case WakeOwnerNone, WakeOwnerBuilding:
			v.Owner = owner
		}
	}
	scan := func(tab *tabcore.WorkspaceTab, liveOwner WakeOwner) {
		if tab == nil || !TabMatchesSessionKey(tab, want) {
			return
		}
		if liveOwner != WakeOwnerDetached && tab.Removed {
			return
		}
		v.HasSurface = true
		switch {
		case tab.Ctrl != nil:
			v.RuntimeLive = true
			promote(liveOwner)
			if tab.ReadOnly {
				v.ReadOnly = true
			}
			if tab.Takeover.Spectator {
				v.Spectator = true
			}
		case tab.BuildCancel != nil:
			v.RuntimeLive = true
			promote(WakeOwnerBuilding)
		}
		if tab.StartupErrLeaseHeld {
			v.LeaseHeldElsewhere = true
		}
	}
	for _, tab := range host.Tabs {
		scan(tab, WakeOwnerLiveTab)
	}
	for _, tab := range host.Detached {
		scan(tab, WakeOwnerDetached)
	}
	return v
}

// SessionHasLiveRuntimeForPath 是任务 1185 的种子判据，现为仲裁层 runtime 态
// 的薄委托（判定本体在 CanWakeSession）。保留原名：dormant 反查的 seam 注入
// 与 build-time 复查两处接线由 TestDormantWiringUsesLiveRuntimeGuard 钉住。
func SessionHasLiveRuntimeForPath(wake *appstate.WakeArbiter, host *WakeHost, sessionPath string) bool {
	return CanWakeSession(wake, host, sessionPath).RuntimeLive
}

// ClaimWake 认领一次会话拉起：同一会话同一时刻至多一个认领在飞。并发触发
// （桥+drain 同窗）时后到者拿到 ok=false，全路短路——这就是 887「桥+drain
// 双开、双份回答」的幂等闸。认领方必须在动作结束后调用 release（defer 安全：
// 重复调用是空操作）。空路径 fail-closed：永远认领失败。
func ClaimWake(wake *appstate.WakeArbiter, sessionPath string, claimant appstate.WakeClaimant) (release func(), ok bool) {
	noop := func() {}
	if wake == nil {
		return noop, false
	}
	key := callSessionRuntimeKey(sessionPath)
	if key == "" {
		return noop, false
	}
	wake.Mu.Lock()
	defer wake.Mu.Unlock()
	if wake.Claims == nil {
		wake.Claims = map[string]appstate.WakeClaim{}
	}
	if _, held := wake.Claims[key]; held {
		return noop, false
	}
	wake.Claims[key] = appstate.WakeClaim{Claimant: claimant, Since: time.Now()}
	released := false
	return func() {
		wake.Mu.Lock()
		defer wake.Mu.Unlock()
		if released {
			return
		}
		released = true
		// 只撤自己的认领：release 与后续他人认领竞态时不误删。
		if claim, held := wake.Claims[key]; held && claim.Claimant == claimant {
			delete(wake.Claims, key)
		}
	}, true
}

// RecordWakeOutcome 回写一行开轮结果（同一会话保留最近一行：账本回答的是
// 「现在谁在负责、为什么」，历史归因由日志与 570 回执承载）。
func RecordWakeOutcome(wake *appstate.WakeArbiter, entry appstate.WakeLedgerEntry) {
	if wake == nil {
		return
	}
	key := callSessionRuntimeKey(entry.SessionPath)
	if key == "" {
		return
	}
	if entry.At.IsZero() {
		entry.At = time.Now()
	}
	wake.Mu.Lock()
	defer wake.Mu.Unlock()
	if wake.Ledger == nil {
		wake.Ledger = map[string]appstate.WakeLedgerEntry{}
	}
	wake.Ledger[key] = entry
}

// WakeLedgerFor 查询某会话最近一次开轮结果（验收④：成功/跳过原因可查）。
func WakeLedgerFor(wake *appstate.WakeArbiter, sessionPath string) (appstate.WakeLedgerEntry, bool) {
	empty := appstate.WakeLedgerEntry{}
	if wake == nil {
		return empty, false
	}
	key := callSessionRuntimeKey(sessionPath)
	if key == "" {
		return empty, false
	}
	wake.Mu.Lock()
	defer wake.Mu.Unlock()
	entry, ok := wake.Ledger[key]
	return entry, ok
}

// WakeStandUpGate 是触发源①②「按需拉起」前的统一问询：先问 CanWakeSession
// （三态判定），可拉起再原子认领（幂等）。拒绝时调用方记账（Reason/Outcome
// 已备好）后让位即可。
func WakeStandUpGate(wake *appstate.WakeArbiter, host *WakeHost, sessionPath string, claimant appstate.WakeClaimant) (release func(), res WakeGateResult) {
	noop := func() {}
	verdict := CanWakeSession(wake, host, sessionPath)
	if !verdict.CanStandUp() {
		return noop, WakeGateResult{Verdict: verdict, Reason: verdict.BlockReason(), Outcome: verdict.skipOutcome()}
	}
	release, ok := ClaimWake(wake, sessionPath, claimant)
	if !ok {
		return noop, WakeGateResult{Verdict: verdict, Reason: WakeStandUpInFlightReason, Outcome: WakeSkipped}
	}
	return release, WakeGateResult{Granted: true, Verdict: verdict}
}

// WakeGateResult 是 WakeStandUpGate 的问询结果。
type WakeGateResult struct {
	// Granted：仲裁层放行且认领成功——调用方可以拉起，用完后必须调 release。
	Granted bool
	// Verdict 是三态快照（无论放行与否都带全）。
	Verdict WakeVerdict
	// Reason 在拒绝时非空：三态排除原因（BlockReason）或 wake_in_flight。
	Reason string
	// Outcome 是拒绝时的账本分类（owned = 责任方已在让位，skipped = 排除）。
	Outcome appstate.WakeOutcome
}

// appstate.WakeOutcome 是账本里的一次开轮结果分类。

const (
	WakeOpened  appstate.WakeOutcome = "opened"  // 拉起/开轮动作已发生
	WakeSkipped appstate.WakeOutcome = "skipped" // 仲裁层排除（原因见 Reason）
	WakeFailed  appstate.WakeOutcome = "failed"  // 动作尝试了但失败
	WakeOwned   appstate.WakeOutcome = "owned"   // 责任方已在，触发源让位
	WakeResumed appstate.WakeOutcome = "resumed" // 恢复动作（面板恢复/恢复链清门）已发生
)

// WakeStandUpInFlightReason 是认领竞争失败的账本原因：三态状态干净、但另一
// 触发源的拉起已在飞（887 桥+drain 同窗形态的幂等短路）。
const WakeStandUpInFlightReason = "wake_in_flight"

// TabMatchesSessionKey 包内私有副本（源 session_collab_dormant_wake.go 同名；
// 双份同改义务，见文件头）。
func TabMatchesSessionKey(tab *tabcore.WorkspaceTab, want string) bool {
	if tab == nil || want == "" {
		return false
	}
	if tp := tab.SessionPath; tp != "" && callSessionRuntimeKey(tp) == want {
		return true
	}
	if tab.Ctrl != nil {
		if sp := tab.Ctrl.SessionPath(); sp != "" && callSessionRuntimeKey(sp) == want {
			return true
		}
	}
	return false
}

// WakeOwner 回答「谁负责」：本进程内该会话的开轮责任方。
func (v WakeVerdict) OwnedLive() bool { return v.RuntimeLive }

// CanStandUp 报告仲裁层是否允许按需拉起：无任何活机制负责，租约不在他处，
// 且会话路径可寻址。
func (v WakeVerdict) CanStandUp() bool {
	return !v.Unaddressable && !v.RuntimeLive && !v.LeaseHeldElsewhere
}

// BlockReason 给出排除原因（记账用）；可拉起时返回空串。
func (v WakeVerdict) BlockReason() string {
	switch {
	case v.Unaddressable:
		return "no_session_path"
	case v.RuntimeLive:
		return "owned:" + string(v.Owner)
	case v.LeaseHeldElsewhere:
		return "lease_held_elsewhere"
	default:
		return ""
	}
}

// skipOutcome 把裁定映射成账本 outcome：责任方已在 = owned（让位而非失败），
// 其余排除 = skipped。
func (v WakeVerdict) skipOutcome() appstate.WakeOutcome {
	if v.RuntimeLive {
		return WakeOwned
	}
	return WakeSkipped
}
