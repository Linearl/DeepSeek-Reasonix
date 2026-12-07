package main

// binds_settings.go — tl2065 binds 收拢卷1（settings 域示范段）。
// settings_preferences.go 144 方法物理收拢：字节级 cut&paste，零行为变更。
// 原文件搬空删除；shell pins（settings_shell_pins_test.go）与 integrity 锚随卷改指针，语义不变。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 1 文件 / 144 方法，字节级搬运（cut&paste）。

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/applog"
	"reasonix/desktop/internal/desktop/gctune"
	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/outputstyle"
	"reasonix/internal/pluginpkg"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/sentinel"
	"runtime"
	"strings"
	"time"
)

// SetCloseBehavior updates desktop-only window close behavior without rebuilding
// the active controller. It must stay out of provider-visible prompt/request data.
func (a *App) SetCloseBehavior(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopCloseBehavior(mode) })
}

// SetStatusBarStyle updates the desktop status bar metric label style. UI-only,
// no rebuild needed.
func (a *App) SetStatusBarStyle(style string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopStatusBarStyle(style) })
}

// SetStatusBarItems updates the ordered visible desktop status bar items.
// UI-only, no rebuild needed.
func (a *App) SetStatusBarItems(items []string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopStatusBarItems(items) })
}

// SetQuickCommands replaces the composer's quick-command snippets (task 18).
// UI-only: the composer reads them from the settings snapshot, so no rebuild is
// required the way provider or effort changes need one.
func (a *App) SetQuickCommands(entries []config.QuickCommandEntry) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetQuickCommands(entries) })
}

// SetDesktopLanguage updates the desktop UI language and the user-level response
// language preference used by model-facing desktop sessions.
func (a *App) SetDesktopLanguage(lang string) error {
	responseLanguage := ""
	mutate := func(c *config.Config) error {
		if err := c.SetDesktopLanguage(lang); err != nil {
			return err
		}
		if err := c.SetLanguage(lang); err != nil {
			return err
		}
		responseLanguage = c.ResponseLanguage()
		return nil
	}
	err := a.applyConfigOnly(mutate)
	if err != nil {
		return err
	}
	if strings.TrimSpace(lang) != "" && !strings.EqualFold(strings.TrimSpace(lang), "auto") {
		a.setDesktopLocale(lang)
	}
	refreshBackendNoticeLocale(lang)
	a.updateTrayLocale(lang)
	a.applyResponseLanguageToLiveControllers(responseLanguage)
	return nil
}

// SetDesktopCurrency persists a display-only preference and re-selects the
// occurrence-time valuations already stored in each tab. Provider price tables
// and live controllers are intentionally untouched.
func (a *App) SetDesktopCurrency(currency string) error {
	err := a.applyConfigOnly(func(c *config.Config) error {
		return c.SetDesktopCurrency(currency)
	})
	if err != nil {
		return err
	}

	a.sessionRemovalMu.Lock()
	defer a.sessionRemovalMu.Unlock()
	a.mu.RLock()
	tabs := append([]*WorkspaceTab(nil), a.runtimeTabsLocked()...)
	a.mu.RUnlock()
	for _, tab := range tabs {
		a.repriceTabUsageForCurrentCurrency(tab)
	}
	return nil
}

func (a *App) desktopEffectivePricingCurrency(cfg *config.Config) string {
	// Display currency only — never the provider list-price region.
	if cfg == nil {
		return ""
	}
	if pref := cfg.DisplayCurrencyPref(); pref != "" {
		return pref
	}
	return cfg.ExplicitDisplayCurrency()
}

func (a *App) desktopOfficialPricingLanguage(cfg *config.Config) string {
	// Used only for display-language adjacent UI; list prices use billing_currency.
	if a.desktopEffectivePricingCurrency(cfg) == "CNY" {
		return "zh"
	}
	return "en"
}

// SetTrayLocale mirrors the resolved desktop UI language into the native tray
// menu. It is runtime-only; the persisted preference remains [desktop].language.
func (a *App) SetTrayLocale(locale string) error {
	a.setDesktopLocale(locale)
	trayLocale := "en"
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(locale)), "zh") {
		trayLocale = "zh"
	}
	a.updateTrayLocale(trayLocale)
	a.emitProjectTreeChanged()
	return nil
}

// SetDesktopAppearance updates only desktop theme preferences. It does not
// rebuild the active controller and must stay out of provider-visible requests.
func (a *App) SetDesktopAppearance(theme, style string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopAppearance(theme, style) })
}

// SetDesktopTerminalTheme updates only the integrated terminal colours. It is
// applied live by the frontend and does not rebuild the active controller.
func (a *App) SetDesktopTerminalTheme(theme string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopTerminalTheme(theme) })
}

// SetDesktopLayoutStyle updates only the desktop layout style. It does not
// rebuild the active controller and must stay out of provider-visible requests.
func (a *App) SetDesktopLayoutStyle(style string) error {
	normalized := ""
	if err := a.applyConfigOnly(func(c *config.Config) error {
		if err := c.SetDesktopLayoutStyle(style); err != nil {
			return err
		}
		normalized = c.DesktopLayoutStyle()
		return nil
	}); err != nil {
		return err
	}
	// tl2064: the theme-mode usage signal rides the existing beacon counters
	// channel (no second channel): one bounded count per committed switch, the
	// bucket naming the mode switched TO. It persists in the counters state
	// file and ships with the next launch's counters payload.
	recordBeaconCounter("layout_switch", normalized, 1)
	if singleSurfaceLayoutStyle(normalized) {
		return a.applySingleSurfaceTabPolicy()
	}
	return nil
}

// SetDesktopCheckUpdates updates only the desktop startup update-check
// preference. Manual checks in Settings are unaffected.
func (a *App) SetDesktopCheckUpdates(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopCheckUpdates(enabled) })
}

// SetDesktopBeaconTelemetry updates only the anonymous install beacon switch
// (tl1998). The beacon round re-reads the config when its jitter window ends,
// so flipping the switch off mid-window stops the pending send too.
func (a *App) SetDesktopBeaconTelemetry(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopBeaconTelemetry(enabled) })
}

// SetDesktopUpdateChannel is retained for older Wails clients. The config layer
// clears the retired preference and every updater request uses Stable.
func (a *App) SetDesktopUpdateChannel(channel string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopUpdateChannel(channel) })
}

// SetSessionStorage selects the conversation store mode (task 155: v3_only,
// dual_write_read_v3, dual_write_read_v4, v4_only). The write side is fixed when
// the process boots - modes 2/3/4 are created at boot and v3_only runs without a
// mirror - so enabling or retiring the mirror takes a restart and the settings
// view flags that. Moving between the two dual-write modes only changes which
// copy history prefers, so it is applied to the live controllers immediately.
func (a *App) SetSessionStorage(mode string) error {
	previous, effective, err := a.setSessionStorageMode(mode)
	if err != nil {
		return err
	}
	if previous != effective && !config.SessionStorageNeedsRestart(previous, effective) {
		a.applySessionStorageReadSide(effective)
	}
	return nil
}

// SetExperimentalRestartUpdate toggles the restart-and-update action (task 81). The
// Settings switch and the restart_update tool's set_target+execute path read the same
// preference (the host's swap refuses while it is off), so the error the tool returns
// stays true: what enables one enables the other.
func (a *App) SetExperimentalRestartUpdate(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalRestartUpdate(enabled) })
}

// SetExperimentalAutonomousUpdate toggles the agent-facing restart_update tool
// (task 254). Tool registration reads the boot snapshot, so the flip applies on
// the next restart — the settings pane says so next to the switch.
func (a *App) SetExperimentalAutonomousUpdate(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalAutonomousUpdate(enabled) })
}

// SetUpdateChime toggles the update-complete chime (task 277). The frontend
// owns the one-shot gate (last-chimed version), so this is a live config flip
// with no restart.
func (a *App) SetUpdateChime(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetUpdateChime(enabled) })
}

// SetUpdateChimeTune picks the update-chime melody (task 512): "nokia" or
// "mario". The frontend owns playback, so this is a live config flip — the
// next chime reads the new tune.
func (a *App) SetUpdateChimeTune(tune string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetUpdateChimeTune(tune) })
}

// SetDesktopForkNotice toggles the fork first-launch notice switch (task 670;
// default on per user ruling). A pure frontend gate, so this is a live config
// flip; re-enabling also clears the 「下次不提醒」 mute (the switch is the only
// UI path back from a stored mute).
func (a *App) SetDesktopForkNotice(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopForkNotice(enabled) })
}

// SetExperimentalFullAccess toggles the full-access (yolo) lab switch
// (task 257). Boot resolves it into the writable-root set and the bash spec,
// so the flip applies on the next restart — the settings pane says so.
func (a *App) SetExperimentalFullAccess(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalFullAccess(enabled) })
}

// SetExperimentalToolOptimizations toggles the 工具优化 family (task 603).
// 任务 943：族拆两键后本 setter 只管 readBack 面。
func (a *App) SetExperimentalToolOptimizations(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalToolOptimizations(enabled) })
}

// SetExperimentalMultiEditInjection toggles the multi_edit injection face
// (task 943 split of the 工具优化 family): on, multi_edit joins the
// model-visible tools. Boot snapshot — restart to apply.
func (a *App) SetExperimentalMultiEditInjection(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalMultiEditInjection(enabled) })
}

// SetExperimentalCapabilityGroups toggles the capability-group disclosure
// layer (tasks 953/954/955, one shared switch): use_capability group rows +
// group cards, the session_hub L0 aggregation entry, and the standing
// directory's group attribution. Boot snapshot — restart (or a new session)
// to apply. Task 979 wires the settings-page entry that 953 deferred.
func (a *App) SetExperimentalCapabilityGroups(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCapabilityGroups(enabled) })
}

// SetAutonomousUpdateResume sets the auto-resume scope dial (task 254): off
// resumes nothing, goal_autopilot resumes goal runs and autopilot sessions
// that asked for the update, all additionally resumes every mid-turn session.
// Unlike the tool toggle this takes effect live — execute reads it when it
// fires, restore reads it when the new process boots.
func (a *App) SetAutonomousUpdateResume(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetAutonomousUpdateResume(mode) })
}

// SetExperimentalSessionMonitor toggles the left-rail session monitor board (task
// 123): the diagnostics surface for transcript-cache residency and switch cost.
func (a *App) SetExperimentalSessionMonitor(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalSessionMonitor(enabled) })
}

// SetExperimentalCascadeApproval toggles task 225: a dispatched session
// forwards its approval prompts to its autopilot parent's Ask channel.
func (a *App) SetExperimentalCascadeApproval(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCascadeApproval(enabled) })
}

// SetExperimentalFallbackModel toggles task 242's quota fallback switch
// (iron rule 2: off by default; settings → 实验特性 → 备用模型).
func (a *App) SetExperimentalFallbackModel(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalFallbackModel(enabled) })
}

// SetFallbackModel writes the task 242 fallback target ("provider/model";
// bare model ids are rejected by the config setter so identity stays
// unambiguous). Empty clears the target.
func (a *App) SetFallbackModel(model string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetFallbackModel(model) })
}

// SetCompactModel writes the compression target ("provider/model"; bare model
// ids are rejected by the config setter so identity stays unambiguous) — the
// tl2002 冷压缩模型, the model serving miss-shaped summary requests. Empty
// clears the target (compaction entirely on the conversation model). Boot
// snapshot + model-settings fingerprint: a change re-applies at the next run
// like the other model preferences.
func (a *App) SetCompactModel(model string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetCompactModel(model) })
}

// SetColdBatchCompactIdleHours writes the tl2001 cold-batch cooldown threshold
// in hours (1..720; 0 = built-in default of 144h = 7 days). Read live at each
// batch start — no restart, no controller rebuild.
func (a *App) SetColdBatchCompactIdleHours(hours int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetColdBatchCompactIdleHours(hours) })
}

// SetColdBatchCompactMinBytes writes the tl2001 cold-batch size floor
// (1 KiB .. 64 MiB; 0 = built-in default of 400 KiB). Same live-read contract
// as the hours dial above.
func (a *App) SetColdBatchCompactMinBytes(bytes int64) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetColdBatchCompactMinBytes(bytes) })
}

// SetSessionCollabGates writes the task-173 collaboration panel gates in one
// call, so the panel cannot half-apply (settings → 实验特性 → 跨会话通信).
func (a *App) SetSessionCollabGates(allowDelete, allowRequireReply, allowReadTail, allowCreate, allowSteer bool, dailySendLimit int) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetSessionCollabGates(&allowDelete, &allowRequireReply, &allowReadTail, &allowCreate, &allowSteer, &dailySendLimit)
	})
}

// SetSessionCollabMailDefaults writes the task-309 mailbox defaults in one
// call (settings → 实验特性 → 跨会话通信): idempotency default, read-receipt
// default, and the default delivery channel.
func (a *App) SetSessionCollabMailDefaults(idempotent, receiptDefault bool, defaultDelivery string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetSessionCollabMailDefaults(&idempotent, &receiptDefault, &defaultDelivery)
	})
}

// SetSessionCollabBackground toggles task-264 background mode: on, pump
// stand-ups build a detached runtime with no visible tab; off is the baseline.
// A regular panel setting — read live per drain pass, no restart needed.
func (a *App) SetSessionCollabBackground(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetSessionCollabBackground(enabled)
	})
}

// SetSessionCollabReplyNudge toggles the task-530 turn-closure reply reminder
// (settings → 实验特性 → 跨会话通信). The runtime reads it as a boot snapshot
// (agent construction), so a change shows up after a restart — same contract
// as the other agent-behavior dials.
func (a *App) SetSessionCollabReplyNudge(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetSessionCollabReplyNudge(enabled)
	})
}

// SetExperimentalSplitView toggles the tab-bar split view (task 70-1): with it off the
// right-click menu keeps exactly the pre-split item list.
func (a *App) SetExperimentalSplitView(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalSplitView(enabled) })
}

// SetExperimentalSessionCollabAutoFold toggles the transcript fold for
// over-long cross-session messages (task 705): off (default) renders every
// cross-session message in full.
func (a *App) SetExperimentalSessionCollabAutoFold(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalSessionCollabAutoFold(enabled) })
}

// SetTasklistDBPath sets the tasklist database path override (tl1746 phase 1;
// empty = the built-in default under the global workspace). The panel resolves
// the path at query time, so a change applies without a restart.
func (a *App) SetTasklistDBPath(path string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetTasklistDBPath(path) })
}

// SetExperimentalTrajectoryView toggles the topicbar "transcript | trajectory"
// view switch and the trajectory surface (task 704): off (default) keeps the
// transcript as the only surface, exactly as before the feature existed.
func (a *App) SetExperimentalTrajectoryView(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalTrajectoryView(enabled) })
}

// SetExperimentalFeedback toggles the agent submit_feedback tool surface and the
// desktop feedback inbox panel (task 121).
func (a *App) SetExperimentalFeedback(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalFeedback(enabled) })
}

// SetExperimentalFeedbackNudge toggles the feedback touchpoint dial (task 172).
// The runtime reads it as a boot snapshot (agent construction), so a change
// shows up after a restart — same contract as the other agent-behavior dials.
func (a *App) SetExperimentalFeedbackNudge(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalFeedbackNudge(enabled) })
}

// SetExperimentalTodoSidebar toggles the right-dock todo tab with its tab
// visibility and wrap settings (task 259). The frontend snapshots the flag at
// boot, so the change shows up after a restart.
func (a *App) SetExperimentalTodoSidebar(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalTodoSidebar(enabled) })
}

// SetExperimentalSidebarHoverLeft toggles the left-sidebar hover-to-expand
// with its 300ms mis-touch guard and 15s delayed re-collapse (task 826).
// Pure frontend gate: the settings save re-applies the boot snapshot, so the
// change is visible without a restart.
func (a *App) SetExperimentalSidebarHoverLeft(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalSidebarHoverLeft(enabled) })
}

// SetExperimentalSidebarHoverRight toggles the right-dock hover-to-expand
// (task 826) — the left switch's counterpart, fully independent. Pure
// frontend gate, visible without a restart.
func (a *App) SetExperimentalSidebarHoverRight(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalSidebarHoverRight(enabled) })
}

// SetExperimentalApprovalSelect toggles the composer permission-tier picker
// form (任务 940): off (default) keeps the segmented button group, on swaps it
// for a compact dropdown. Pure frontend gate: the settings save re-applies the
// boot snapshot, so the change is visible without a restart.
func (a *App) SetExperimentalApprovalSelect(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalApprovalSelect(enabled) })
}

// SetExperimentalTableWrap toggles transcript markdown-table re-flow (任务
// 959 ①): off (default) keeps the wide-table layout with horizontal scroll,
// on wraps cells to the current pane width. Pure frontend gate: the settings
// save re-applies the boot snapshot, so the change is visible without a
// restart.
func (a *App) SetExperimentalTableWrap(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalTableWrap(enabled) })
}

// SetExperimentalSendTargetSelect toggles the composer split-pane send-target
// picker form (任务 959 ②): off (default) keeps the three-button group, on
// swaps it for a compact dropdown (task-940 form mechanism reused). Pure
// frontend gate: the settings save re-applies the boot snapshot, so the
// change is visible without a restart.
func (a *App) SetExperimentalSendTargetSelect(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalSendTargetSelect(enabled) })
}

// SetExperimentalSmoothScrollFollow toggles smooth streaming scroll follow
// (tl 1165): off (default) keeps every streaming tail write instant — the
// exact pre-1165 behaviour with no extra listeners or animations; on switches
// tail follow to native smooth scrollTo behind the DSH ScrollFollow guards.
// Pure frontend gate: the settings save re-applies the boot snapshot, so the
// change is visible without a restart.
func (a *App) SetExperimentalSmoothScrollFollow(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalSmoothScrollFollow(enabled) })
}

// SetExperimentalDraftRewrite toggles the composer 草稿优化 lab switch
// (任务 1024): off (default) renders no rewrite button and no layout change; on
// adds it to the composer toolbar, left of the send button. Pure frontend gate:
// the settings save re-applies the boot snapshot, no restart needed.
func (a *App) SetExperimentalDraftRewrite(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalDraftRewrite(enabled) })
}

// SetExperimentalEditResend toggles the tl1544 lab switch: while a turn is
// RUNNING, the message-history edit entry stays usable and routes through the
// EditAndResend atomic orchestration. Off (default) = running edits refused
// exactly as today; the post-turn rewind chain is untouched either way.
// Config-only flip, no restart needed.
func (a *App) SetExperimentalEditResend(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalEditResend(enabled) })
}

// SetExperimentalComposerToolsFold toggles the tl1718 lab switch: the composer
// "⋯ 工具" fold becomes the default state regardless of width (the four
// buttons stay folded into the existing overflow menu, same entry and items as
// the narrow-width fold). Off (default) = the width-driven fold byte-for-byte
// unchanged. Pure frontend gate, config-only flip, no restart needed.
func (a *App) SetExperimentalComposerToolsFold(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalComposerToolsFold(enabled) })
}

// SetStandardContinuation (任务 1070) toggles the Standard-flow same-Run
// continuation total gate (lab switch standard_continuation). The config save
// is the durable half; the live half mirrors the flag into every running
// controller so the next run of an already-open session applies it without a
// restart. The agent side still requires its own boot snapshot (kill switch),
// so an off snapshot keeps the pre-1070 behaviour regardless of this flag.
func (a *App) SetStandardContinuation(enabled bool) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetStandardContinuation(enabled) }); err != nil {
		return err
	}
	a.mirrorStandardContinuationToControllers(enabled)
	return nil
}

// mirrorStandardContinuationToControllers pushes the task-1070 flag into every
// live controller (same snapshot-mirror shape as applyResponseLanguageToLiveControllers).
func (a *App) mirrorStandardContinuationToControllers(enabled bool) {
	a.mu.RLock()
	tabs := append([]*WorkspaceTab(nil), a.runtimeTabsLocked()...)
	a.mu.RUnlock()
	for _, tab := range tabs {
		if tab == nil {
			continue
		}
		if setter, ok := a.controllerForTab(tab).(interface{ SetStandardContinuation(bool) }); ok {
			setter.SetStandardContinuation(enabled)
		}
	}
}

// SetExperimentalPromptHistoryPicker toggles the composer history-navigation
// safety rework (task 261, upstream #10425): clock-icon history picker plus
// the narrowed plain-ArrowUp trigger. Boot snapshot, restart to apply.
func (a *App) SetExperimentalPromptHistoryPicker(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalPromptHistoryPicker(enabled) })
}

// SetExperimentalTabCompress toggles the tab-strip adaptive compression (task
// 506): tiered tab-width reduction once more than 8 tabs are open. The
// frontend re-applies the snapshot on settings save, so the change is visible
// without a restart.
func (a *App) SetExperimentalTabCompress(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalTabCompress(enabled) })
}

// SetExperimentalHeartbeatBackground toggles the heartbeat background mode
// (task 742): scheduled runs park their tab detached (task 264 semantics)
// after a successful submit so nothing appears in the tab strip. The engine
// reads the switch at call time, so the next scheduled run applies the change
// without a restart.
func (a *App) SetExperimentalHeartbeatBackground(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalHeartbeatBackground(enabled) })
}

// SetTabPermissionIndicator stores the tab permission indicator setting
// (task 651): "badge" keeps the plan/goal/auto/yolo text badges, "off" hides
// the per-tab permission indicator, "background" paints a low-opacity (10%)
// per-mode tab background instead of the badges; the background face shares
// the badge colour tokens so one tier never shows two different hues. The
// frontend re-applies the snapshot on settings save, so the change is visible
// without a restart.
func (a *App) SetTabPermissionIndicator(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetTabPermissionIndicator(mode) })
}

// SetExperimentalQuickCommands toggles the whole quick-commands surface (262).
func (a *App) SetExperimentalQuickCommands(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalQuickCommands(enabled) })
}

// SetExperimentalACPListen toggles the resident ACP listener (task 790).
// Ships off; the listener arms at desktop boot, so a flip needs a restart —
// the lab card communicates that.
func (a *App) SetExperimentalACPListen(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalACPListen(enabled) })
}

// SetExperimentalCDPDebugPort toggles the WebView2 CDP debug endpoint
// (task 342 / tl1901). Ships off (zero behaviour — browser arguments stay
// byte-for-byte unchanged); the endpoint arms at desktop boot before WebView2
// initializes, so a flip needs a restart — the Local-server section carries
// the restart banner.
func (a *App) SetExperimentalCDPDebugPort(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCDPDebugPort(enabled) })
}

// SetCDPDebugPort records the tl2061 CDP debug endpoint port preference.
// 0 = random ephemeral loopback port (shipped default), 1-65535 = fixed
// loopback port. Read once at desktop boot; the Local-server section carries
// the restart banner.
func (a *App) SetCDPDebugPort(port int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetCDPDebugPort(port) })
}

// SetACPListenPort records the resident ACP listener's loopback port (task
// 790). Read once at desktop boot; 0 keeps the 8790 default.
func (a *App) SetACPListenPort(port int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetACPListenPort(port) })
}

// SetExperimentalCompactionParallel toggles parallel chunked compaction (265).
func (a *App) SetExperimentalCompactionParallel(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCompactionParallel(enabled) })
}

// SetExperimentalHighSpeedModel toggles the high-speed model lane (task 318.1,
// iron rule 2: default off; applies from the next boot — boot-snapshot read).
func (a *App) SetExperimentalHighSpeedModel(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalHighSpeedModel(enabled) })
}

// SetProviderModelHighSpeed marks or unmarks one model of one provider as
// high-throughput (task 468). The panel's model dialog writes the list through
// the provider save chain (SaveProvider → saveProviderConfig carries
// HighSpeedModels); this is the direct provider-level setter for programmatic
// callers. Goes through the model-settings apply path like every provider
// write so the runtime picks up the new effective snapshot.
func (a *App) SetProviderModelHighSpeed(provider, model string, enabled bool) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return c.SetProviderModelHighSpeed(provider, model, enabled) })
}

// SetExperimentalProactiveCompact toggles the configurable fold cooldown
// (task 318.2; live-read on the next fold, no restart).
func (a *App) SetExperimentalProactiveCompact(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalProactiveCompact(enabled) })
}

// SetProactiveCompactCooldownMinutes stores the fold cooldown in minutes
// (task 318.2; 0/negative normalize to 10).
func (a *App) SetProactiveCompactCooldownMinutes(minutes int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetProactiveCompactCooldownMinutes(minutes) })
}

// SetExperimentalRangesCompact toggles tl1397's ranges small-segment
// incremental compression (iron rule 2: default off — off keeps the
// compression path byte-for-byte identical). Live read at fold time; the
// lab card communicates the unstable tier.
func (a *App) SetExperimentalRangesCompact(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalRangesCompact(enabled) })
}

// SetExperimentalPrepairAutosplice toggles tl1787 续作's idle-time pre-repair
// fork metadata splice (iron rule 2: default off — off keeps the sweep without
// the splice pass). Live read per sweep tick; the lab card communicates the
// unstable tier.
func (a *App) SetExperimentalPrepairAutosplice(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalPrepairAutosplice(enabled) })
}

// SetExperimentalCheckpointDrift toggles tl2024's checkpoint external-change
// drift detection (iron rule 2: default off — off keeps the detector out of
// the load path entirely). Advisory only, nothing is ever blocked or
// rewritten; the lab card communicates the unstable tier. The config write
// rides applyConfigOnly and the package gate re-stores on success, so the
// banner path applies without a restart (boot covers the restart case).
func (a *App) SetExperimentalCheckpointDrift(enabled bool) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCheckpointDrift(enabled) }); err != nil {
		return err
	}
	agent.SetCheckpointDriftGate(enabled)
	return nil
}

// SetExperimentalModelRangesCompact toggles tl1419's model-driven ranges
// folds (iron rule 2: default off — off keeps compress_ranges out of the
// registry entirely, boot-gated injection). Run-time folding additionally
// requires the ranges lane switch on.
func (a *App) SetExperimentalModelRangesCompact(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalModelRangesCompact(enabled) })
}

// SetModelRangesFoldWindowMinutes stores the flood-gate sliding window
// length (0 = built-in default, otherwise 1..1440 minutes; config clamps).
func (a *App) SetModelRangesFoldWindowMinutes(minutes int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetModelRangesFoldWindowMinutes(minutes) })
}

// SetModelRangesFoldWindowMax stores the flood-gate per-window fold cap
// (0 = built-in default, otherwise 1..50; config clamps).
func (a *App) SetModelRangesFoldWindowMax(maxFolds int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetModelRangesFoldWindowMax(maxFolds) })
}

// SetRangesFoldThresholdTokens stores the tl1957 fold trigger threshold
// (0 = built-in default 50000, otherwise clamped into [20000, 100000]).
func (a *App) SetRangesFoldThresholdTokens(tokens int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetRangesFoldThresholdTokens(tokens) })
}

// SetRangesVetoCooldownTurns stores the tl1992 refusal cooldown turns for the
// merged ranges consult (0 = built-in default 3, otherwise clamped into [1, 20]).
func (a *App) SetRangesVetoCooldownTurns(turns int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetRangesVetoCooldownTurns(turns) })
}

// SetExperimentalColdCacheCompact toggles the task-297 cold-cache pass
// (the desktop tick live-reads it; off by default).
func (a *App) SetExperimentalColdCacheCompact(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalColdCacheCompact(enabled) })
}

// SetColdCacheCompactMinBytes stores the context size floor for the pass
// (task 297; 0 = built-in 600 KiB, clamped band rejected outside range).
func (a *App) SetColdCacheCompactMinBytes(bytes int64) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetColdCacheCompactMinBytes(bytes) })
}

// SetColdCacheCompactIdleMinutes stores the idle floor for the pass
// (task 297; 0 = built-in 300 minutes).
func (a *App) SetColdCacheCompactIdleMinutes(minutes int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetColdCacheCompactIdleMinutes(minutes) })
}

// SetExperimentalCurateContext toggles the tl1378 curate_context fine-grained
// tier (tool registration is a boot snapshot; restart to apply).
func (a *App) SetExperimentalCurateContext(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCurateContext(enabled) })
}

// SetExperimentalReviewHint toggles the tl1378 review-hint prompt layer
// (boot snapshot; restart to apply).
func (a *App) SetExperimentalReviewHint(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalReviewHint(enabled) })
}

// SetExperimentalMimoTts toggles the tl1817 read-aloud MiMo TTS transport.
// The speak path re-reads the gate and re-resolves the MiMo credential at
// every click, so this is a live config flip — the next read-aloud follows
// the new state with no restart.
func (a *App) SetExperimentalMimoTts(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalMimoTts(enabled) })
}

// SetExperimentalContextBudget toggles the per-turn context-state line (265).
func (a *App) SetExperimentalContextBudget(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalContextBudget(enabled) })
}

// SetExperimentalResearchBudget toggles the read-only budget extension (265).
func (a *App) SetExperimentalResearchBudget(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalResearchBudget(enabled) })
}

// SetPreapproveManagedPaths stores the task-231 master switch plus its four
// checkboxes in one write (so a settings save can never land half-applied).
// All five ship false; the bypass itself only ever arms under autopilot.
func (a *App) SetPreapproveManagedPaths(enabled, skills, hooks, sessionStores, bashEscape bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetPreapproveManagedPaths(enabled, skills, hooks, sessionStores, bashEscape)
	})
}

// SetExperimentalActiveTabResident toggles the task-192 residency policy
// (ships off; applied to the transcript store through the preferences sync).
func (a *App) SetExperimentalActiveTabResident(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalActiveTabResident(enabled)
	})
}

// SetExperimentalBashHeavyGuard toggles the task-575 heavy-bash write guard
// (ships off; the guard reads the config at write time, no rebuild needed —
// task 815 adds the lab entry in the optimistic-parallel card).
func (a *App) SetExperimentalBashHeavyGuard(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalBashHeavyGuard(enabled)
	})
}

// SetExperimentalReasoningOnlyContinuation toggles the tl-1166 reasoning-only
// final repair (ships ON; restart to apply — the gate rides the agent Options
// boot snapshot).
func (a *App) SetExperimentalReasoningOnlyContinuation(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalReasoningOnlyContinuation(enabled)
	})
}

// SetExperimentalEditEvidenceRelaxed toggles the task-789 relaxed edit
// evidence gate (ships off; restart to apply — the tool surface is composed
// per session; task 815 lands the settings-page entry for the unified
// registration window).
func (a *App) SetExperimentalEditEvidenceRelaxed(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalEditEvidenceRelaxed(enabled)
	})
}

// SetExperimentalMultiEditErrorDetail toggles the tl-1218 ① evidence
// error-detail enhancement (ships off; restart to apply — the switch is read
// once per boot snapshot).
func (a *App) SetExperimentalMultiEditErrorDetail(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalMultiEditErrorDetail(enabled)
	})
}

// SetExperimentalMultiEditEvidenceNarrow toggles the tl-1218 ② evidence-gate
// narrow mode (ships off; restart to apply).
func (a *App) SetExperimentalMultiEditEvidenceNarrow(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalMultiEditEvidenceNarrow(enabled)
	})
}

// SetExperimentalMultiEditSkipFailed toggles the tl-1218 ③ multi_edit
// skip-failed mode (ships off; restart to apply — the tool surface is
// composed per session).
func (a *App) SetExperimentalMultiEditSkipFailed(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalMultiEditSkipFailed(enabled)
	})
}

// SetExperimentalQuestionSearch toggles the topic-bar question-search entry (265).
func (a *App) SetExperimentalQuestionSearch(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalQuestionSearch(enabled) })
}

// SetExperimentalCompletionSummary toggles the per-turn result notice (265).
func (a *App) SetExperimentalCompletionSummary(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCompletionSummary(enabled) })
}

// SetExperimentalLocalServer toggles the Settings → 本地服务 page (task 130).
func (a *App) SetExperimentalLocalServer(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalLocalServer(enabled) })
}

// SetExperimentalHomePointer toggles the task-846 change-data-home lab card.
// Ships off (铁律 2); the wizard's write path re-checks the switch.
func (a *App) SetExperimentalHomePointer(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalHomePointer(enabled) })
}

// SetExperimentalJsonlZstd toggles the tl-1174 cold-session transcript zstd
// archive lab card (storage group, optional tier). Ships off (铁律 2); the
// idle sweep reads the saved switch per tick, so the flip applies without a
// restart.
func (a *App) SetExperimentalJsonlZstd(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalJsonlZstd(enabled) })
}

// SetExperimentalCacheTuning toggles the transcript cache-size controls (task 161).
func (a *App) SetExperimentalCacheTuning(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalCacheTuning(enabled) })
}

// SetTranscriptCacheTuning persists the three cache-tuning values (task 161).
func (a *App) SetTranscriptCacheTuning(maxCachedTabs, historyBodyBudgetMb, markdownBudgetMb int) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetTranscriptCacheTuning(maxCachedTabs, historyBodyBudgetMb, markdownBudgetMb)
	})
}

// SetExperimentalTraceAsState toggles Trace-as-State compaction (task 60).
func (a *App) SetExperimentalTraceAsState(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalTraceAsState(enabled) })
}

// SetExperimentalDecisionPatterns toggles the task-801 decision-pattern
// extraction + solidification lab switch. Applies on restart (boot snapshot).
func (a *App) SetExperimentalDecisionPatterns(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalDecisionPatterns(enabled) })
}

// SetExperimentalDecisionPatternsLayered toggles the tl1772 injection-layering
// lab switch (decisionPatterns 档位族伴生开关). Config-only write: the
// injection face reads config live per submission, so a flip applies on the
// next autopilot message; off = legacy full-content injection byte-for-byte.
func (a *App) SetExperimentalDecisionPatternsLayered(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalDecisionPatternsLayered(enabled) })
}

// SetExperimentalPinnedIndex toggles the tl1193 plan-E lab card (记忆与上下文
// group, unstable tier). Ships off (铁律 2). Boot resolves the saved switch
// into the memory package gate before the first Load, so the flip applies on
// restart; off keeps the legacy full-body pinned injection byte-for-byte.
func (a *App) SetExperimentalPinnedIndex(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalPinnedIndex(enabled) })
}

// SetMemoryIndexSlim toggles the tl1733 记忆注入瘦身 lab card (提效 group,
// optional tier). ON = emergency bypass: background index stops injecting,
// pinned only; the on-demand memory tools stay complete. Applies on restart
// (boot snapshot), like every boot-resolved switch.
func (a *App) SetMemoryIndexSlim(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetMemoryIndexSlim(enabled) })
}

// SetStalledIntentNudge toggles the task-1069 stalled-intent nudge lab switch
// (模型提前结束判定器续轮提醒). Applies on restart (boot snapshot), like every
// boot-resolved switch.
func (a *App) SetStalledIntentNudge(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetStalledIntentNudge(enabled) })
}

// SetGoalBudgetConfirm toggles the tl1835 goalMode activation confirm dialog
// (goal_budget_confirm, default off). Config-only write: the frontend gates
// the dialog off the live readback, so a flip lands on the very next
// activation without a restart. Off = the pre-tl1835 direct path verbatim.
func (a *App) SetGoalBudgetConfirm(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetGoalBudgetConfirm(enabled) })
}

// SetGoalTokenBudget writes the default goal token ceiling (goal_token_budget,
// raw tokens — the M unit lives only in the UI layer). Config-only: future
// sessions (new tabs, heartbeat runs) pick it up at controller construction;
// the settings page uses this, the activation dialog uses the ForTab variant
// so the current tab also mirrors it live.
func (a *App) SetGoalTokenBudget(tokens int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetGoalTokenBudget(tokens) })
}

// SetDecisionPatternFilePath overrides the solidified decision-patterns file
// location (task 801 修订七). Empty restores the default global-workspace/docs
// path. The heartbeat solidification, its backups, and the autopilot injection
// all read this config.
func (a *App) SetDecisionPatternFilePath(path string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDecisionPatternFilePath(path) })
}

// SetDecisionPatternThreshold sets the consolidation trigger threshold (task
// 801 修订六; 1..500, default 5 in config).
func (a *App) SetDecisionPatternThreshold(n int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDecisionPatternThreshold(n) })
}

// SetDecisionPatternAutoApprove toggles the skip-approval option (task 801
// 修订六; default off = heartbeat reports and waits for the user).
func (a *App) SetDecisionPatternAutoApprove(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDecisionPatternAutoApprove(enabled) })
}

// SetSafetyIdleTerminate writes the B1 sub-switch override (task 722).
// Effective at the next heartbeat run — the B1 gate reads the saved config at
// call time, so no restart is needed.
func (a *App) SetSafetyIdleTerminate(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetSafetyIdleTerminate(enabled) })
}

// SetSafetyLoopStreakNote writes the B2 sub-switch override (task 722).
// B2 rides the boot snapshot — sessions pick it up on restart.
func (a *App) SetSafetyLoopStreakNote(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetSafetyLoopStreakNote(enabled) })
}

// SetSafetyEventWaitRecheck writes the B3 sub-switch override (task 722).
// B3 rides the boot snapshot — sessions pick it up on restart.
func (a *App) SetSafetyEventWaitRecheck(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetSafetyEventWaitRecheck(enabled) })
}

// SetSentinelPenetrationGuard 写任务 895 穿透封堵实验开关（[sentinel]
// penetration_guard，用户全局段）。落盘后同步拨运行期原子变量——判定路径
// 每次调用都读该开关，新旧工具调用即时跟随，无需重启。
func (a *App) SetSentinelPenetrationGuard(enabled bool) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetSentinelPenetrationGuard(enabled) }); err != nil {
		return err
	}
	sentinel.SetPenetrationGuard(enabled)
	return nil
}

// SetExperimentalOrphanHandling toggles the merged orphan switch (task 449):
// both the lease reclaim (task 244 B5) and the recovery-store sweep (B4)
// follow this one key. Read at call time — no restart needed.
func (a *App) SetExperimentalOrphanHandling(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalOrphanHandling(enabled) })
}

// SetExperimentalOrphanLeaseReclaim is the pre-449 binding kept as a delegate
// (the generated wails surface still exports it); it toggles the merged
// orphan switch now.
func (a *App) SetExperimentalOrphanLeaseReclaim(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalOrphanLeaseReclaim(enabled) })
}

// SetExperimentalRecoveryOrphanSweep is the pre-449 binding kept as a delegate
// (the generated wails surface still exports it); it toggles the merged
// orphan switch now.
func (a *App) SetExperimentalRecoveryOrphanSweep(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalRecoveryOrphanSweep(enabled) })
}

// SetExperimentalPerfMonitor toggles the host performance monitor (task 184).
// Restart-scoped: interval and file table are read while the app starts.
func (a *App) SetExperimentalPerfMonitor(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalPerfMonitor(enabled) })
}

// SetPerfMonitorIntervalSeconds sets the sampler interval (task 184); the config
// layer clamps it to 1..300 and 0 restores the 5s default.
func (a *App) SetPerfMonitorIntervalSeconds(seconds int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetPerfMonitorIntervalSeconds(seconds) })
}

// SetExperimentalHeapHighProfile toggles the threshold-triggered heap snapshot
// (task 501). Restart-scoped like the perf monitor itself: the trigger rides
// its sampling loop, which is built once at boot.
func (a *App) SetExperimentalHeapHighProfile(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalHeapHighProfile(enabled) })
}

// SetPerfMonitorHeapHighThresholdMB sets the heap-high trigger threshold in MiB
// (task 528 UI); the config layer clamps explicit values into 1024..131072 and
// 0 restores the built-in 6GB default. Restart-scoped: the trigger is built
// once at monitor boot.
func (a *App) SetPerfMonitorHeapHighThresholdMB(mb int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetPerfMonitorHeapHighThresholdMB(mb) })
}

// SetSessionCollabHopLimit sets the cross-session chain ceiling (task 204); the config
// layer clamps it, so an out-of-range entry never reaches the file.
func (a *App) SetSessionCollabHopLimit(limit int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetSessionCollabHopLimit(limit) })
}

// SetDetachedIdleReleaseMinutes sets the task-308-O4 idle threshold; the config
// layer clamps it (0..10080). Applied live by the release loop's next tick.
func (a *App) SetDetachedIdleReleaseMinutes(minutes int) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDetachedIdleReleaseMinutes(minutes) })
}

// SetGCPercent sets the tl1286 GC-strategy dial and re-applies it to the live
// runtime immediately: p>0 installs debug.SetGCPercent(p), p==0 reverts to the
// Go default (100). The slog line inside gctune.ApplyGCPercentLive is the
// user-visible evidence — the change is never silent, and it is always
// revertible (setting 100 restores the stock runtime behavior).
func (a *App) SetGCPercent(p int) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetGCPercent(p) }); err != nil {
		return err
	}
	// Re-read through the same view the startup path uses so the live
	// percentage always matches what a restart would install.
	if cfg, _, err := a.loadDesktopUserConfigForView(); err == nil {
		gctune.ApplyGCPercentLive(cfg.Agent.GCPercent)
	}
	return nil
}

// SetDesktopAlertLogRetentionDays sets the tl-1097 alert-log retention dial
// (0 = built-in default 7 days; -1 = forever; explicit values clamped into
// [1, 90]). After the config write it triggers an immediate prune so the next
// tick of the alert-log writer (or this call, for a shrink) already reflects
// the new policy.
func (a *App) SetDesktopAlertLogRetentionDays(days int) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopAlertLogRetentionDays(days) }); err != nil {
		return err
	}
	applog.PruneAlertLogNow()
	return nil
}

// SetDesktopAlertLogMaxTotalMB sets the tl-1097 alert-log size ceiling
// (0 = built-in default 100MB; -1 = unlimited; explicit values clamped into
// [1, 10240]). Same immediate-prune behaviour as the retention setter.
func (a *App) SetDesktopAlertLogMaxTotalMB(mb int) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopAlertLogMaxTotalMB(mb) }); err != nil {
		return err
	}
	applog.PruneAlertLogNow()
	return nil
}

// AlertLogUsage reports the current on-disk usage of the WARN/ERROR alert log
// family (desktop-alerts.log + rolled .N files) in bytes and file count, for
// the 「当前占用：X MB（N 个文件）」 display row.
func (a *App) AlertLogUsage() AlertLogUsageView {
	bytes, count := applog.AlertLogDirUsage(applog.AlertLogDirPath())
	return AlertLogUsageView{Bytes: bytes, Files: count, Dir: applog.AlertLogDirPath()}
}

// OpenLogDir opens the logs directory (logs/desktop) in the system file
// manager, non-blocking: revealPath launches explorer via a detached command
// (see workspace_files_app.go defaultRevealPath — it never Waits on the child),
// so this returns immediately and never hangs the frontend bridge call.
func (a *App) OpenLogDir() error {
	dir := applog.AlertLogDirPath()
	if dir == "" {
		return fmt.Errorf("log directory is unavailable")
	}
	// Create the directory if it does not exist yet (fresh install) so the
	// file manager opens a real folder instead of erroring.
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return a.RevealPath(dir)
}

// SetExperimentalAutoLoadOlder toggles the scroll-driven history trigger (fork
// task 160). The explicit "load older" button stays available either way.
func (a *App) SetExperimentalAutoLoadOlder(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetExperimentalAutoLoadOlder(enabled) })
}

// SetBackgroundJobWakeIdleSession toggles the background-job idle wake
// (tl1688: exposes the tl553 switch in the lab UI; default stays off).
func (a *App) SetBackgroundJobWakeIdleSession(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetBackgroundJobWakeIdleSession(enabled) })
}

// GetCollabInboxMergeMode exposes the drain-merge tri-state (task 221:
// off | same_sender | all) to the composer, which needs it for the task-366
// cross-hint: the guidance shelf can only explain "manual merge-next is
// unavailable under the merge-all tier" when it knows the tier.
func (a *App) GetCollabInboxMergeMode() string {
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		return "off"
	}
	mode := strings.TrimSpace(cfg.Agent.CollabInboxMerge)
	if mode == "" {
		return "off"
	}
	return mode
}

// SetStagingDir stores the fast-switch staging directory override (task 381).
// Light path on purpose: the key is read at restart-and-update time, not by
// the running tab runtime, so no rebuild is attempted and the save cannot be
// bounced by one. Empty restores the default staging directory. A missing
// directory is not an error here — the restart-and-update path names the
// exact path in its error when the artifacts are absent.
func (a *App) SetStagingDir(dir string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetStagingDir(dir)
	})
}

// SetCollabInboxMerge sets the inbox drain merge tri-state (task 221):
// off | same_sender | all. The config layer normalizes unknown values to off.
func (a *App) SetCollabInboxMerge(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetCollabInboxMerge(mode) })
}

// SetCollabGuidanceMerge toggles the guidance shelf's manual merge-next button
// (task 153). Off keeps the shelf exactly as before the feature existed.
func (a *App) SetCollabGuidanceMerge(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetCollabGuidanceMerge(enabled) })
}

// CreateDecisionPatternHeartbeatTask ensures the task-801 consolidation
// heartbeat exists (修订六：开关联动「自动创建自动化任务」按钮). Returns
// created=true when a new task was appended; an existing task is re-enabled
// instead of duplicated. This one reuses one
// conversation across runs (ReuseSession, 修订六第 4 条) so历次检查/汇报/批准
// 在同一会话内连续承载.
func (a *App) CreateDecisionPatternHeartbeatTask() (created bool, err error) {
	cfg, _, lerr := a.loadDesktopUserConfigForView()
	if lerr != nil {
		return false, lerr
	}
	if cfg != nil && !cfg.Agent.ExperimentalDecisionPatterns {
		return false, errors.New("enable the decision-pattern experiment in Settings → Experimental first")
	}
	if a.heartbeat == nil {
		return false, errors.New("heartbeat engine is not running")
	}
	view := a.heartbeat.ReloadConfig()
	const title = "决策模式整合"
	const prompt = "决策模式整合检查（任务 801）：调用 decision_pattern_solidify(action=\"list\") 查看上次固化后的新增决策记忆。" +
		"未达阈值：简短说明「本轮无整合（x/阈值 y 条）」后直接结束，不要写任何文件。" +
		"达标：通读条目归纳稳定决策模式（去偶发、留共性），按「场景→决策→理由→来源」四段式在对话中完整汇报；" +
		"list 结果 autoApprove=false（默认）时等待用户在本对话中明确批准后，再调用 decision_pattern_solidify(action=\"write\", patterns=[...]) 固化；" +
		"autoApprove=true 时可直接写入。若此前你已汇报且用户已明确批准 → 直接执行写入。" +
		"工具不可用或实验未开启：说明原因后结束。"
	for i, task := range view.Tasks {
		if task.Title == title || strings.Contains(strings.ToLower(task.ID), "decision-pattern") {
			if !task.Enabled {
				view.Tasks[i].Enabled = true
				if _, serr := a.heartbeat.ReplaceConfig(HeartbeatConfigUpdate{
					Revision: view.Revision,
					ETag:     view.ETag,
					Tasks:    view.Tasks,
				}); serr != nil {
					return false, serr
				}
			}
			return false, nil
		}
	}
	root := a.activeWorkspaceRoot()
	scope, workspaceRoot := "global", ""
	if root != "" {
		scope, workspaceRoot = "project", root
	}
	view.Tasks = append(view.Tasks, HeartbeatTask{
		ID:            a.HeartbeatGenerateID(),
		Title:         title,
		Prompt:        prompt,
		Interval:      "24h",
		Enabled:       true,
		Scope:         scope,
		WorkspaceRoot: workspaceRoot,
		// 修订六第 4 条：整合心跳固定复用同一对话——首个 run 创建并绑定
		// TopicID，此后每 run 在其中追加，历次检查/汇报/批准上下文连贯。
		ReuseSession: true,
		ApprovalMode: "auto",
		CreatedAt:    time.Now().UnixMilli(),
	})
	if _, serr := a.heartbeat.ReplaceConfig(HeartbeatConfigUpdate{
		Revision: view.Revision,
		ETag:     view.ETag,
		Tasks:    view.Tasks,
	}); serr != nil {
		return false, serr
	}
	return true, nil
}

// SetDesktopConversationWidth sets the max transcript width preference.
// standard = 960px fixed; full = 90% of the parent, with a 960px floor. Pure config-only.
func (a *App) SetDesktopConversationWidth(width string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopConversationWidth(width) })
}

// MigrateDesktopPreferences imports old browser-local desktop preferences into
// the user config once. Existing [desktop] values win so stale localStorage never
// overwrites an explicit config edit.
func (a *App) MigrateDesktopPreferences(language, theme, style string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		if strings.TrimSpace(c.Desktop.Language) == "" {
			if err := c.SetDesktopLanguage(language); err != nil {
				return err
			}
		}
		if strings.TrimSpace(c.Desktop.Theme) == "" && strings.TrimSpace(c.Desktop.ThemeStyle) == "" {
			if err := c.SetDesktopAppearance(theme, style); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetEventsAutoRotation selects the task-333 event-log rotation gate mode
// (off | manual | auto). Unlike the restart-scoped switches above this takes
// effect on the very next save: the config write is followed by a push into
// the agent save path, so no restart is involved.
func (a *App) SetEventsAutoRotation(mode string) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetEventsAutoRotation(mode) }); err != nil {
		return err
	}
	a.pushEventsRotationSettings()
	return nil
}

// SetEventsRotation stores the task-333 auto-mode thresholds (factor 2-16,
// cap in MiB with 0 disabling it) and pushes them live like the mode setter.
func (a *App) SetEventsRotation(factor float64, capMB int64) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetEventsRotation(factor, capMB) }); err != nil {
		return err
	}
	a.pushEventsRotationSettings()
	return nil
}

// pushEventsRotationSettings forwards the normalized gate settings to the
// agent layer after a successful write (task 333). A config-load failure
// leaves the agent on its last pushed value and logs the miss: manual (the
// pre-push default) is today's rotating gate, so if the file says "off" and
// this push fails the gate keeps rotating — the WARN is what makes that
// divergence greppable instead of silent (review finding, 2026-09-28).
func (a *App) pushEventsRotationSettings() {
	cfg, err := config.Load()
	if err != nil {
		slog.Warn("desktop: events rotation settings push skipped (config load failed)", "err", err)
		return
	}
	agent.SetEventsAutoRotation(
		config.EventsAutoRotationMode(cfg),
		config.EventsRotationFactor(cfg),
		config.EventsRotationCapMB(cfg),
	)
}

// SetSessionGraphCacheCapacity stores the tunable replayed-graph cache LRU
// capacity (task 196fix2) and pushes it into the agent save path immediately
// — no restart: the next save already judges with the new capacity. The
// config layer refuses out-of-range values (1..16), so the settings UI (task
// 347, cache-tuning page) and the file can never disagree about what is
// stored. A failed load after the write is logged rather than silently
// leaving the agent on the old capacity (same pattern as the 333 push).
func (a *App) SetSessionGraphCacheCapacity(capacity int) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetSessionGraphCacheCapacity(capacity) }); err != nil {
		return err
	}
	if cfg, err := config.Load(); err == nil {
		agent.SetSessionGraphCacheCapacity(config.SessionGraphCacheCapacity(cfg))
	} else {
		slog.Warn("desktop: session graph cache capacity push skipped (config load failed)", "err", err)
	}
	return nil
}

// SetSessionGraphCacheMaxMB stores the task-499 total byte ceiling (MiB) and
// pushes it into the agent save path immediately — no restart. The config
// layer refuses out-of-range values (16..65536), same convention as the
// capacity setter above.
func (a *App) SetSessionGraphCacheMaxMB(maxMB int64) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetSessionGraphCacheMaxMB(maxMB) }); err != nil {
		return err
	}
	if cfg, err := config.Load(); err == nil {
		agent.SetSessionGraphCacheMaxBytes(config.SessionGraphCacheMaxMB(cfg) << 20)
	} else {
		slog.Warn("desktop: session graph cache byte cap push skipped (config load failed)", "err", err)
	}
	return nil
}

// SetSessionGraphCacheEntryMaxMB stores the task-499 per-entry admission ceiling
// (MiB) and pushes it live; the agent reader clamps it under the total.
func (a *App) SetSessionGraphCacheEntryMaxMB(maxMB int64) error {
	if err := a.applyConfigOnly(func(c *config.Config) error { return c.SetSessionGraphCacheEntryMaxMB(maxMB) }); err != nil {
		return err
	}
	if cfg, err := config.Load(); err == nil {
		agent.SetSessionGraphCacheEntryMaxBytes(config.SessionGraphCacheEntryMaxMB(cfg) << 20)
	} else {
		slog.Warn("desktop: session graph cache entry cap push skipped (config load failed)", "err", err)
	}
	return nil
}

func (a *App) NeedsOnboarding() bool {
	cfg, err := config.LoadForRootReadOnly(a.activeWorkspaceRoot())
	if err != nil {
		// Configuration errors already surface through the startup error banner.
		// Do not cover their recovery path with an onboarding gate.
		return false
	}
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, p.Name) || !p.Configured() || len(p.ChatModelList()) == 0 {
			continue
		}
		return false
	}
	return true
}

// ConnectKey validates apiKey against the balance endpoint, persists it to
// Reasonix's global .env, and rebuilds the controller so the new key takes effect.
func (a *App) ConnectKey(apiKey string) (string, error) {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return "", fmt.Errorf("key is required")
	}
	ctx, cancel := context.WithTimeout(a.reqCtx(), 8*time.Second)
	defer cancel()
	if _, err := connectKeyBalanceFetch(ctx, nil, onboardingBalanceURL, apiKey); err != nil {
		return "", fmt.Errorf("validate: %w", err)
	}
	return a.AddOfficialProviderAccess("deepseek", apiKey)
}

// saveProviderCredential writes only the credential store. Existing routes own
// their frozen upstream until the corresponding remote runtime is retired.
func (a *App) saveProviderCredential(apiKeyEnv, value string) (string, error) {
	apiKeyEnv = strings.TrimSpace(apiKeyEnv)
	value = strings.TrimSpace(value)
	if err := upsertDotEnv(apiKeyEnv, value); err != nil {
		return "", err
	}
	return settingsview.ProviderCredentialSourceNotice(apiKeyEnv, value), nil
}

// LabBulkPlan 返回范围×行为的批量计划（纯读，不写配置）——前端弹窗在
// 用户切换范围/行为时调用，用目标数与护栏输出驱动确认前的警示。
func (a *App) LabBulkPlan(scope string, on bool) (LabBulkPlanView, error) {
	parsed, err := config.ParseLabBulkScope(scope)
	if err != nil {
		return LabBulkPlanView{}, err
	}
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		cfg = config.Default()
	}
	plan := config.PlanLabBulk(parsed, on, config.LabStableFeatureIDs(), cfg.LabDeveloperModeOn())
	return labBulkPlanView(plan, nil, false), nil
}

// LabBulkApply 执行批量写：单次 applyConfigOnly 事务（一次读改写，非逐项
// 落盘）；成功后返回计划 + 已写清单，前端随即展示重启两选项。
func (a *App) LabBulkApply(scope string, on bool) (LabBulkPlanView, error) {
	parsed, err := config.ParseLabBulkScope(scope)
	if err != nil {
		return LabBulkPlanView{}, err
	}
	var plan config.LabBulkPlan
	var applied []string
	if err := a.applyConfigOnly(func(c *config.Config) error {
		var err error
		plan, applied, err = c.ApplyLabBulk(parsed, on)
		return err
	}); err != nil {
		return LabBulkPlanView{}, err
	}
	return labBulkPlanView(plan, applied, true), nil
}

// AddOfficialProviderAccess adds one curated desktop provider template to the
// Settings > Model > Access list. The runtime default providers still exist
// independently; this only records the user's explicit access setup.
func (a *App) AddOfficialProviderAccess(kind, key string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider access", func(c *config.Config) error { return addOfficialProviderAccessConfig(c, kind, key) })
}

// ListOutputStyles returns every loadable style via outputstyle.ListReport —
// integration only, no second loader — plus the persisted active value and the
// files that failed to load.
func (a *App) ListOutputStyles() (OutputStyleListView, error) {
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return OutputStyleListView{}, err
	}
	dirs := outputstyle.Dirs()
	styles, loadIssues := outputstyle.ListReport(dirs)
	active := strings.TrimSpace(cfg.Agent.OutputStyle)
	view := OutputStyleListView{
		Active:  active,
		Options: make([]OutputStyleOption, 0, len(styles)),
		Issues:  make([]OutputStyleIssue, 0, len(loadIssues)),
		Dirs:    dirs,
	}
	for _, st := range styles {
		// "default" is the no-style sentinel: Resolve() always refuses it, so
		// a file with that name could never be applied. Skip it instead of
		// offering a choice that cannot stick; the selector carries its own
		// synthetic "no style" entry.
		if strings.EqualFold(st.Name, "default") {
			continue
		}
		view.Options = append(view.Options, OutputStyleOption{
			Name:        st.Name,
			Description: st.Description,
			Builtin:     st.Builtin,
			KeepCoding:  st.KeepCoding,
			Path:        st.Path,
			Active:      active != "" && strings.EqualFold(st.Name, active),
		})
	}
	for _, is := range loadIssues {
		view.Issues = append(view.Issues, OutputStyleIssue{Path: is.Path, Name: is.Name, Reason: is.Reason})
	}
	return view, nil
}

// GetOutputStylesDir returns the user-level output-styles directory for the
// style panel's "open directory" action (task 770): the highest-priority home
// convention dir that already exists on disk, else the home
// .reasonix/output-styles created on demand — so the reveal always lands on a
// real folder the loader actually reads, even before the first custom .md
// exists (GetFeedbackInboxPath pattern: create when missing). Project-relative
// convention dirs are deliberately not candidates: they resolve against the
// process working directory, which is no stable home for user styles.
func (a *App) GetOutputStylesDir() (string, error) {
	dirs := outputstyle.Dirs()
	// Home entries are the absolute prefix of Dirs(); walk that prefix in
	// reverse so the highest-priority home dir (.reasonix) wins when several
	// exist, matching the loader's later-wins order. Relative project dirs
	// are skipped, not a break: reverse iteration reaches them first.
	for i := len(dirs) - 1; i >= 0; i-- {
		if !filepath.IsAbs(dirs[i]) {
			continue // project-relative dir: not a candidate
		}
		if info, err := os.Stat(dirs[i]); err == nil && info.IsDir() {
			return dirs[i], nil
		}
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	fallback := filepath.Join(home, ".reasonix", "output-styles")
	if err := os.MkdirAll(fallback, 0o755); err != nil {
		return "", err
	}
	return fallback, nil
}

// SetOutputStyle persists the chosen style into [agent] output_style, then
// refreshes the ACTIVE tab's runtime so the new style takes effect in the
// current session (task 385b; 385a shipped the persistence half). The refresh
// goes through rebuildSetting — the same runtimeRebuildMu build+swap
// orchestration the model/effort switches use — so it is failure-atomic: a
// failed build leaves the old controller and its old-style system prompt
// running untouched, and the error is surfaced to the caller.
//
// Order is persist-first, never rebuild-first: a streaming turn must not lose
// the switch. When the active tab is mid-turn (rebuildBusyError) or another
// process holds the session lease, the choice is already on disk and the
// deferred-rebuild loop replays the refresh once the tab goes idle, announcing
// it with the usual "output style applied: session refreshed ..." notice — a
// streaming turn is never killed. Other tabs are never touched: only the
// active tab rebuilds, and every other runtime keeps the style it booted with
// (its own refresh comes from its next rebuild or next session).
//
// The returned string is a non-empty warning when the save landed but the
// refresh is deferred or unavailable; the settings banner renders it.
func (a *App) SetOutputStyle(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name != "" && !strings.EqualFold(name, "default") {
		if _, ok := outputstyle.Resolve(name, outputstyle.Dirs()); !ok {
			return "", fmt.Errorf("output style %q was not found in %s",
				name, strings.Join(outputstyle.Dirs(), ", "))
		}
	}
	if err := a.applyConfigOnly(func(c *config.Config) error {
		return c.SetOutputStyle(name)
	}); err != nil {
		return "", err
	}
	if a.ctx != nil && a.activeTab() == nil {
		// Frontend attached but no session yet: the save is the whole job —
		// the next session builds with the new style (same soft-warning shape
		// SetOptimisticWrite uses for its restart-only case).
		return "output style saved — it takes effect on the next session", nil
	}
	if err := a.rebuildSetting("output style"); err != nil {
		if warning, ok := a.deferredRebuildWarning("output style", err); ok {
			return warning, nil // foreign lease: saved + scheduled for replay
		}
		var busy *rebuildBusyError
		if errors.As(err, &busy) {
			if tab := a.activeTab(); tab != nil {
				// Streaming turn: never kill it. The retry loop keeps waiting
				// while controllerHasActiveRuntimeWork is set, then replays
				// this rebuild with the already-persisted value.
				a.scheduleDeferredRebuild(tab.ID, "output style")
				return "output style saved; it will apply when the current turn finishes", nil
			}
		}
		// Real build failure: atomic — the old runtime is still live with the
		// old style — so report it instead of pretending the switch happened.
		return "", err
	}
	return "", nil
}

// SetExperimentalOutputStyleUI toggles the lab's 回答风格 section (task 385a).
// It gates the UI surface only — prompt injection keeps reading [agent]
// output_style regardless, so a hand-written toml entry still applies with
// the switch off.
func (a *App) SetExperimentalOutputStyleUI(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalOutputStyleUI(enabled)
	})
}

func (a *App) defaultSettingsView() SettingsView {
	defaults := config.Default()
	return SettingsView{
		WebSearchModels: []string{},
		// Task 1151: keep the effort-domain shape stable even when the config
		// itself failed to load — the subagent effort row renders "inherit only".
		SubagentEffortLevels: []string{},
		Providers:            []ProviderView{}, OfficialProviders: settingsview.OfficialProviderViews(map[string]bool{}, ""),
		ProviderPresets: settingsview.ProviderPresetViewsForRootWithResolver(nil, a.activeWorkspaceRoot(), nil),
		ProviderKinds:   settingsview.NonNil(provider.Kinds()),
		Permissions:     PermissionsView{Mode: "ask", Allow: []string{}, Ask: []string{}, Deny: []string{}},
		Sandbox: SandboxView{Bash: defaults.BashMode(), AllowWrite: []string{}, EffectiveWriteRoots: []string{}, Shell: "auto",
			// tl1257: 兜底视图同属设置展示面，shell 读数走 ForView（stale-ok），
			// 避免 config 加载失败分支再叠加一次同步 shell 发现阻塞。
			EffectiveShell:      sandboxEffectiveShellView(sandbox.ResolveShellForView("", "", nil)),
			ResolvedShell:       sandboxEffectiveShellView(sandbox.ResolveShellForView("", "", nil)),
			ShellCapabilities:   sandboxCapabilityViews("", ""),
			GitCapability:       gitCapabilityView("", ""),
			ShellInstallAction:  shellInstallActionViewForGOOS(runtime.GOOS),
			ShellRepairGuidance: shellRepairGuidanceForGOOS(runtime.GOOS),
			GitRepairGuidance:   gitRepairGuidanceForGOOS(runtime.GOOS)},
		Agent: AgentView{
			PlannerMaxSteps: 0, MaxSubagentDepth: agent.DefaultMaxSubagentDepth,
			MaxSubagentConcurrency: agent.DefaultMaxSubagentConcurrency, MaxParallelWriters: agent.DefaultMaxParallelWriters,
			ReasoningLanguage: "auto",
			CompactRatio:      defaults.Agent.CompactRatio, EffectiveCompactRatio: defaults.Agent.CompactRatio,
		},
		Bot: settingsview.BotSettingsViewFromConfig(config.BotConfig{}), AutoPlan: "off", DesktopLayoutStyle: "workbench",
		DesktopTheme: "auto", DesktopThemeStyle: "graphite", DesktopTerminalTheme: "auto",
		CloseBehavior: "background", DisplayMode: "standard", ReasoningDisplayMode: "auto",
		StatusBarStyle: "icon", StatusBarItems: config.DefaultDesktopStatusBarItems(), SessionExperience: "standard",
		DefaultToolApprovalMode: "auto", CheckUpdates: true, UpdateChannel: "stable",
		// tl1998: the beacon switch mirrors the config default (decision A: on).
		BeaconTelemetry:    true,
		EventsAutoRotation: config.EventsAutoRotationManual, EventsRotationFactor: config.EventsRotationFactorDefault,
		ExpandThinking: false, ConversationWidth: "standard",
	}
}

// SetReasoningDisplayMode persists presentation only; no controller rebuild is needed.
func (a *App) SetReasoningDisplayMode(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		if mode == "expanded" {
			return c.SetDesktopSessionExperience(string(config.SessionExperienceDeep))
		}
		return c.SetDesktopSessionExperience(string(config.SessionExperienceStandard))
	})
}

// SetSessionExperience persists the canonical desktop presentation (standard|deep|concise).
func (a *App) SetSessionExperience(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopSessionExperience(mode) })
}

// SetDisplayMode preserves the legacy density setter for one release.
func (a *App) SetDisplayMode(string) error {
	return a.SetSessionExperience(string(config.SessionExperienceStandard))
}

// SetExpandThinking preserves the legacy reasoning boolean for one release.
func (a *App) SetExpandThinking(bool) error {
	return a.SetSessionExperience(string(config.SessionExperienceStandard))
}

// SetWebSearchModel uses the same admission, locking and rebuild lifecycle as
// other model assignments. A running controller is never mutated in place.
func (a *App) SetWebSearchModel(ref string) error {
	_, err := a.applyModelConfigChangeWithSave("web search model", func(c *config.Config) error {
		return setWebSearchModelConfig(c, ref)
	}, func(c *config.Config, path string) error { return c.SaveWebSearchModelTo(path) })
	return err
}

func (a *App) populateWebSearchSettings(v *SettingsView, cfg *config.Config, root string) {
	v.WebSearchModels = []string{}
	for _, p := range cfg.Providers {
		if !modelProviderAccessAllowed(cfg.Desktop.ProviderAccess, p.Name) {
			continue
		}
		for _, model := range p.ModelList() {
			ref := p.Name + "/" + model
			if _, err := cfg.ResolveWebSearchModel(ref); err == nil {
				v.WebSearchModels = append(v.WebSearchModels, ref)
			}
		}
	}
	effective := cfg
	path := config.SourcePathForRoot(root)
	if !config.IsUserConfigPath(path) && config.ConfigFileDefinesWebSearchModel(path) {
		// Task 693: display-only merged read — the credential-free variant keeps
		// Settings() from force-repinning global credentials into the process
		// environment (model resolution here never needs provider API keys).
		if loaded, err := config.LoadForRootWithoutCredentialsReadOnly(root); err == nil {
			effective = loaded
			v.WebSearchModelOverridden = true
		}
	}
	v.EffectiveWebSearchModel = effective.Agent.WebSearchModel
	current, _ := effective.ResolveModel(effective.DefaultModel)
	result := effective.ResolveWebSearch(current)
	v.WebSearchModelStatus, v.WebSearchModelReason = result.Status, result.Reason
	if ref := strings.TrimSpace(effective.Agent.WebSearchModel); ref != "" && !strings.EqualFold(ref, "auto") {
		name, _, _ := strings.Cut(ref, "/")
		if !modelProviderAccessAllowed(effective.Desktop.ProviderAccess, name) {
			v.WebSearchModelStatus = "invalid"
			v.WebSearchModelReason = "Search connection is not added"
		}
	}
}

func (a *App) StorageSettings() StorageSettingsView {
	return StorageSettingsView{
		DefaultWorkspace: storageDefaultWorkspace(),
		StatePath:        config.MemoryUserDir(),
		CachePath:        config.CacheDir(),
		ExtensionsPath:   pluginpkg.PluginsDir(config.ReasonixHomeDir()),
	}
}
