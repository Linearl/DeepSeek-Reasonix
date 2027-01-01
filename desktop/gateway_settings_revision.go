package main

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"

	"reasonix/internal/control"
	"reasonix/internal/event"
)

var (
	errSettingsChanged    = errors.New("session settings changed, refresh before retrying")
	gatewayPolicySequence atomic.Uint64
)

// A new tab incarnation gets a fresh revision even if a restored row reuses
// its ID, transcript path and session generation. Reissuing ASK is a write
// too: it must invalidate any outstanding permission upgrade.
func rotateApprovalRevision(tab *WorkspaceTab) {
	tab.ApprovalWrite.ApprovalRevision = strconv.FormatUint(gatewayPolicySequence.Add(1), 10)
}

// Caller holds TurnStartMu. Never call a controller method with App.mu held.
func (a *App) gatewaySettingsSnapshot(owner localReceiptOwner, live bool, effort *string) (int, string, string) {
	if !live {
		return 0, "", ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !owner.matchesTabLocked(a) {
		return 0, "", ""
	}
	if owner.tab.ApprovalWrite.ApprovalRevision == "" {
		rotateApprovalRevision(owner.tab)
	}
	return 2, owner.tab.ApprovalWrite.ApprovalRevision, gatewayEffortState(effort)
}

func gatewayEffortState(level *string) string {
	if level == nil {
		return "inherit"
	}
	return "explicit"
}

func expectedSetting(q url.Values, key string) string {
	value := q.Get(key)
	if len(q[key]) != 1 || strings.TrimSpace(value) != value {
		return ""
	}
	return value
}

// Both the desktop and phone go through this check under the turn gate and
// App.mu. The phone must prove the revision it observed, including for ASK.
func acceptPolicyWriteLocked(a *App, tab *WorkspaceTab, owner *localReceiptOwner) error {
	if owner != nil {
		if !owner.matchesTabLocked(a) || owner.boundTabID == "" {
			return errVirtualBindingChanged
		}
		if owner.approvalRevision == "" || tab.ApprovalWrite.ApprovalRevision != owner.approvalRevision {
			return errSettingsChanged
		}
	}
	if a.tabs[tab.ID] != tab {
		return errors.New("tab is no longer available")
	}
	rotateApprovalRevision(tab)
	return nil
}

// An explicit autopilot selection has the desktop tier semantics (tl2380).
// Reject missing bounds before changing either axis, outside App.mu.
func prepareGatewayPosture(tab *WorkspaceTab, approval string) error {
	on, runtime, grace, enabled, wait, auto := desktopAutopilotDefaults()
	on, runtime, grace, enabled, wait, auto = gateRestoredAutopilotDefaults(on, runtime, grace, enabled, wait, auto, approval)
	if !on || runtime <= 0 {
		return errors.New("电脑端未启用有时限的自动驾驶")
	}
	tab.Autopilot, tab.AutopilotMaxRuntime, tab.AutopilotApprovalGrace = true, runtime, grace
	tab.AutopilotAskTimeoutEnabled, tab.AutopilotAskWait, tab.AutopilotAskAutoContinue = enabled, wait, auto
	return nil
}

// The caller holds the runtime admission barrier and TurnStartMu. Read
// preferences before committing a revision. A refused arm or an intervening
// identity change must never drain approvals on the captured controller.
func startGatewayAutopilot(a *App, owner *localReceiptOwner, requested *string, goal string) ([]string, error) {
	if requested != nil && !autopilotGateAllowed(*requested) {
		return nil, errors.New("自动驾驶与所选审批模式冲突")
	}
	tab, ctrl, id := owner.tab, owner.ctrl, owner.boundTabID
	var config WorkspaceTab
	if err := prepareGatewayPosture(&config, control.ToolApprovalYolo); err != nil {
		return nil, err
	}
	if !owner.controllerPathMatches() {
		return nil, errVirtualBindingChanged
	}
	a.mu.Lock()
	err := acceptPolicyWriteLocked(a, tab, owner)
	revision := tab.ApprovalWrite.ApprovalRevision
	a.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if !armAutopilotLivePosture(ctrl, &config) {
		return nil, errors.New("电脑端未能启用自动驾驶")
	}
	samePath := owner.controllerPathMatches()
	a.mu.Lock()
	if !samePath || !owner.matchesTabLocked(a) || tab.ApprovalWrite.ApprovalRevision != revision {
		a.mu.Unlock()
		dropAutopilotLivePosture(ctrl)
		return nil, errVirtualBindingChanged
	}
	tab.Autopilot = true
	tab.AutopilotMaxRuntime, tab.AutopilotApprovalGrace = config.AutopilotMaxRuntime, config.AutopilotApprovalGrace
	tab.AutopilotAskTimeoutEnabled, tab.AutopilotAskWait = config.AutopilotAskTimeoutEnabled, config.AutopilotAskWait
	tab.AutopilotAskAutoContinue = config.AutopilotAskAutoContinue
	tab.Mode = tabModeFromAxes(tabModeHasPlan(tab.Mode), true)
	tab.ToolApprovalMode = control.ToolApprovalYolo
	if goal != "" {
		tab.Goal = goal
	}
	goal = tab.Goal
	a.mu.Unlock()
	a.noticeCodeForTab(id, event.LevelInfo, NoticeCodeAutopilotAssumedYolo, autopilotAssumedYoloText)
	drained := applyTabToolApprovalModeToController(ctrl, control.ToolApprovalYolo)
	syncTabGoalToController(ctrl, goal)
	a.mu.Lock()
	if a.tabs[id] == tab {
		a.saveTabsLocked()
	}
	a.mu.Unlock()
	return drained, nil
}
