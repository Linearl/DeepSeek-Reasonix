package config

import (
	"fmt"
	"strings"
)

// DesktopConfig controls desktop-only UI preferences. It is intentionally
// separate from top-level language and [ui] so desktop choices do not affect CLI
// language, terminal colours, or provider-visible prompt/request data.
type DesktopConfig struct {
	Language                  string   `toml:"language"`                     // auto|en|zh; empty/auto = browser/OS auto-detect
	Currency                  string   `toml:"currency"`                     // legacy display currency; migrated to [billing].display_currency
	LayoutStyle               string   `toml:"layout_style"`                 // workbench|classic; retired creation (tl1450) reads as workbench and is rewritten on startup
	Theme                     string   `toml:"theme"`                        // auto|dark|light; empty resolves to auto
	ThemeStyle                string   `toml:"theme_style"`                  // graphite|aurora|slate|carbon|nocturne|amber and legacy aliases
	TerminalTheme             string   `toml:"terminal_theme"`               // auto|dark|light; auto follows the desktop app theme
	ExternalOpener            string   `toml:"external_opener"`              // preferred installed app used by the desktop Open control
	CloseBehavior             string   `toml:"close_behavior"`               // quit|background; desktop window close behavior
	DisplayMode               string   `toml:"display_mode"`                 // standard|compact (legacy "minimal" maps to compact); transcript display mode
	StatusBarStyle            string   `toml:"status_bar_style"`             // icon|text; desktop status bar metric labels
	StatusBarStyleInitialized bool     `toml:"status_bar_style_initialized"` // one-time icon default upgrade; later choices are user-owned
	StatusBarItems            []string `toml:"status_bar_items"`             // ordered visible desktop status bar items
	DefaultToolApprovalMode   string   `toml:"default_tool_approval_mode"`   // ask|auto|yolo; defaults to auto for newly-created desktop sessions
	// tl1741：autopilot 实验室开关随「稳定档不再提供开关」退役（用户 20261121
	// 三拍：清理 false 分支，非写死 true）——新会话一律按 autopilot 默认开走
	// （desktopAutopilotDefaults 不再读本键），会话级 autopilot 状态不受影响。
	// AutopilotMaxRuntime / AutopilotApprovalGrace 是运行护栏键，保留（无 UI
	// 入口，config 手写可调）。存量手写 autopilot 键由 config_key_warn 的
	// deprecated 清单承接（WARN 可见、不阻断，fixed-key-set 渲染下次保存清行）。
	// Task 381: configurable fast-switch staging directory (task 81 family).
	// Empty = the historical default (<installRoot>/staging). Behavior config,
	// not a new capability — no experimental_ prefix.
	StagingDir string `toml:"staging_dir"`
	// ExperimentalRestartUpdate exposes the "restart and update" action (task 81).
	// It ships off: the action swaps the active install version, so it stays behind an
	// explicit opt-in until it has been exercised in the field.
	ExperimentalRestartUpdate bool `toml:"experimental_restart_update"`
	// ExperimentalAutonomousUpdate exposes the agent-facing "autonomous update"
	// surface (task 254): with it on, the restart_update tool is registered so the
	// model can list versions, set an update target, and execute the swap itself.
	// It ships off (fork rule 2) and, like every tool registration, reads the boot
	// snapshot — a flip applies on the next restart.
	ExperimentalAutonomousUpdate bool `toml:"experimental_autonomous_update"`
	// AutonomousUpdateResume scopes the auto-resume after an autonomous-update
	// restart (task 254, user ruling): "off" resumes nothing, "goal_autopilot"
	// (the default; empty or unknown values normalize to it) resumes sessions
	// whose goal was running plus autopilot sessions that asked for the update,
	// and "all" additionally resumes every session that was mid-turn at the
	// restart. The task-49 goal resume rides the same dial: "off" turns the
	// whole auto-resume family off, which is what a conservative user opting
	// out is asking for.
	AutonomousUpdateResume string `toml:"autonomous_update_resume"`
	// Task 388: autopilot proxy-approval scope — "related" (default; empty or
	// unknown reads as it) approves only requests serving this session's own
	// task, "all" also proxy-approves loosely-related requests from other
	// sessions. Behavior dial, not a capability switch.
	AutopilotProxyScope string `toml:"autopilot_proxy_scope"`
	// Task 388: natural-language allow/deny manifest for the proxy reviewer.
	// Absent path = model self-judgment with no manifest section.
	AutopilotProxyManifest string `toml:"autopilot_proxy_manifest"`
	// UpdateChime plays a short sound on the first launch after an update swaps
	// versions (task 277). Opt-in (fork rule 2); the frontend gates one-shot
	// playback by the last-chimed version, so an off switch is zero-behaviour.
	UpdateChime bool `toml:"update_chime"`
	// UpdateChimeTune picks the update-chime melody (task 512): "nokia" or
	// "mario". Reads via UpdateChimeTuneMode, which normalizes empty/unknown
	// values to "nokia"; the frontend additionally falls back from "mario" to
	// "nokia" in public builds, where the Nintendo-owned asset is compiled out.
	UpdateChimeTune string `toml:"update_chime_tune"`
	// ForkNotice gates the "you are on the fork build" first-launch dialog
	// (task 670, user instruction 20261009). It ships ON by explicit user
	// ruling: a pure UI notice with no behaviour change, so the 铁律 2 default
	// does not apply (same nil-means-on shape as task 265 — absent = on, so
	// configs written before the switch existed keep the notice).
	ForkNotice *bool `toml:"fork_notice"`
	// ForkNoticeMuted is the dialog's 「下次不提醒」 user preference (task
	// 670). NOT an experimental switch — it is a stored user answer: once
	// true, future version swaps never raise the fork notice again until the
	// user turns the fork-notice switch off and back on (which clears it).
	ForkNoticeMuted bool `toml:"fork_notice_muted"`
	// ForkNoticeLastVersion records the version tree the notice last fired
	// for (task 670). The first launch after a swap shows the dialog; the
	// same version never shows it twice, no matter how the dialog was closed.
	ForkNoticeLastVersion string `toml:"fork_notice_last_version"`
	// ExperimentalSessionMonitor exposes the left-rail "session monitor" board
	// (task 123). It ships off: the board is a diagnostics surface for cache
	// residency and switch cost, so it stays behind an explicit opt-in.
	ExperimentalSessionMonitor bool `toml:"experimental_session_monitor"`
	// ExperimentalSplitView exposes the tab-bar "split view" action (task 70-1). It
	// ships off: with it off the tab context menu looks exactly as it did before the
	// split existed (zero regression), and the split stays an opt-in experiment.
	ExperimentalSplitView bool `toml:"experimental_split_view"`
	// tl2041：ExperimentalCollabGroupView（task-677 群聊入口 legacy 键，
	// collabHub 改名退役 task856，decode-only 迁移源）自 struct 退役——无
	// setter 调用方、无渲染面、无消费面；宪法 IV 三表对账的 2 个未登记欠账
	// 键之二，删除即清账。存量手写键由 config_key_warn deprecated 清单承接。
	// tl1741：collabHub 实验室开关随「稳定档不再提供开关」退役（用户 20261121
	// 三拍）——协作中心入口常显，decode 侧 legacy 键继承（task-856③）随之退役。
	// 存量手写 experimental_collab_hub 键由 deprecated 清单承接。
	// ExperimentalSessionCollabAutoFold folds over-long cross-session messages
	// in the transcript into a summary bar (task 705). It ships off per 铁律 2:
	// off = every cross-session message renders in full, exactly as before the
	// feature existed. Pure display preference — message bodies are never
	// truncated or mutated, only visually collapsed.
	ExperimentalSessionCollabAutoFold bool `toml:"experimental_session_collab_auto_fold"`
	// ExperimentalTrajectoryView exposes the topicbar "transcript | trajectory"
	// view switch and the DSH-style trajectory surface (task 704). It ships off
	// per 铁律 2: with it off the topicbar renders exactly the pre-704 layout
	// and the trajectory view is unreachable — the transcript path is untouched.
	// Pure projection preference: the view only consumes the existing read
	// projections (no storage reads, no backend writes; 597 调研纪律).
	ExperimentalTrajectoryView bool `toml:"experimental_trajectory_view"`
	// TasklistDBPath overrides which tasklist database the panel reads (tl1746
	// phase 1, read-only; decision_pattern_file_path family-key precedent).
	// Empty = the built-in default under %APPDATA%/reasonix/global-workspace.
	// Resolved at query time (no restart needed), and the panel opens it
	// mode=ro regardless of the value — never a write surface.
	TasklistDBPath string `toml:"tasklist_db_path"`
	// tl1796 r2：ExperimentalAutopilotComposer（tl1796 一期的 composer 模式条
	// autopilot 档显隐 opt-in 键）随撤开关退役——装机实测打回（开关默认关=
	// 选项默认缺失，「任何时候都应该出现」）；autopilot 档恒显，键自 struct
	// 退役，deprecated 清单承接存量手写键（tl1741 collab_hub 同款先例）。
	// Task 473: the [desktop] boolean mirrors of [agent] lab switches are
	// retired. These fields are READ-ONLY legacy inputs: migrateLabMirrorKeysToAgent
	// folds any leftover true into the [agent] key at load and the setters only
	// clear them, so the [agent] key is the single source of truth and the
	// settings view derives from it. They are never rendered back to disk.
	//
	// ExperimentalPerfMonitor mirrored Agent.ExperimentalPerfMonitor (task 184).
	ExperimentalPerfMonitor bool `toml:"experimental_perf_monitor"`
	// ExperimentalHeapHighProfile mirrored Agent.ExperimentalHeapHighProfile
	// (task 501).
	ExperimentalHeapHighProfile bool `toml:"experimental_heap_high_profile"`
	// PerfMonitorIntervalSeconds is the settings-view mirror for the sampler
	// interval (task 184). 0 = default 5s.
	PerfMonitorIntervalSeconds int `toml:"perf_monitor_interval_seconds"`
	// PerfMonitorHeapHighThresholdMB is the settings-view mirror for
	// Agent.PerfMonitorHeapHighThresholdMB (task 528): the settings panel's
	// numeric input reads this copy, while the monitor itself keeps reading the
	// [agent] value at boot. 0 = built-in default 6GB.
	PerfMonitorHeapHighThresholdMB int `toml:"perf_monitor_heap_high_threshold_mb"`
	// PerfMonitorHeapKept is the settings-view mirror for
	// Agent.PerfMonitorHeapKept (tl2164): the settings panel's numeric input
	// reads this copy, while the prune loop keeps reading the [agent] value at
	// boot. 0 = built-in default 15.
	PerfMonitorHeapKept int `toml:"perf_monitor_heap_kept"`
	// ExperimentalFeedback exposes the agent submit_feedback tool and the desktop
	// "意见箱" panel (task 121). It ships off: feedback is a local inbox, not a
	// product surface, so both the tool and the viewer stay behind an opt-in.
	ExperimentalFeedback bool `toml:"experimental_feedback"`
	// ExperimentalFeedbackNudge is the feedback touchpoint dial (task 172): with
	// it on, the host appends one feedback-inbox invitation after a completed
	// turn (T1) and one short guidance note after a mid-turn user steer (T2).
	// It ships off (铁律 2): every T1 trigger costs one extra model round, and
	// it only means anything with the feedback feature itself on, so the
	// runtime gate ANDs it with ExperimentalFeedback (FeedbackNudgeEnabled).
	ExperimentalFeedbackNudge bool `toml:"experimental_feedback_nudge"`
	// tl2493：ExperimentalLocalServer 字段随「本地服务」入口常显退役（键
	// 消亡，deprecated 清单承接）。它只管入口可见性：网关/ACP/CDP 各有真实
	// 开关，退役不受影响。

	// ExperimentalParallelFullAccess trusts product-managed worktree roots as
	// write surfaces for the parent session and sub-agent write_paths (task 127).
	// It ships off so production confinement is unchanged. Env
	// REASONIX_PARALLEL_FULL_ACCESS=1 is a process-local override.
	ExperimentalParallelFullAccess bool `toml:"experimental_parallel_full_access"`
	// ExperimentalTodoSidebar moves the live todo list into the right dock as a
	// fifth tab (task 259). It ships off: with it off the todo list stays pinned
	// above the composer and the dock tabs look exactly as they did before, and
	// the extra tab plus the tab-visibility and wrap settings stay opt-in. The
	// flag is snapshotted at boot, so changes take effect after a restart.
	// tl2053 B1（用户图4）：ExperimentalSubagentPanel 字段随「子代理」页整页
	// 移除退役——任务面板恒开（dock 标签+转录已结束卡折叠语义保留），旧配置
	// 值由 deprecated 清单承接（加载 WARN、保存掉行）。
	ExperimentalTodoSidebar bool `toml:"experimental_todo_sidebar"`
	// ExperimentalPromptHistoryPicker gates the composer history-navigation
	// safety rework (task 261, upstream #10425): the clock-icon history picker
	// plus the narrowed plain-ArrowUp trigger (up enters history only from an
	// empty composer or while already browsing). It ships off: with it off the
	// composer keeps the exact legacy ArrowUp/ArrowDown behaviour. The flag is
	// snapshotted at boot, so changes take effect after a restart.
	ExperimentalPromptHistoryPicker bool `toml:"experimental_prompt_history_picker"`
	// tl2053 B3（用户图7）：ExperimentalSessionWall 字段随撤开关退役——会话
	// 图墙恒开（命令面板「跳转会话」入口常在），旧配置值由 deprecated 清单承接。
	// ExperimentalTabCompress gates the tab-strip adaptive compression (task
	// 506): once more than 8 tabs are open the tab width steps down in tiers
	// (9→148px, 13→122px, 17→100px with mode badges hidden, ≥21→84px floor) so
	// the strip keeps fitting instead of scrolling, and hover keeps carrying
	// the full annotated title. It ships off: with it off every tab keeps the
	// exact fixed width (176px, 148px on narrow windows). Pure frontend gate:
	// the settings save re-applies the boot snapshot, so a change is visible
	// without a restart.
	ExperimentalTabCompress bool `toml:"experimental_tab_compress"`
	// tl2053 B1（用户图4）：ExperimentalSubagentDetail 字段随页移除退役——
	// 详情视图恒走增强形态（行点击开只读详情视图，保底形态分支已删）。
	// ExperimentalSidebarHoverLeft enables hover-to-expand for the left
	// sidebar (task 826): with it on and the sidebar collapsed, resting the
	// pointer on the slim left-edge hover zone for 300ms (the mis-touch
	// guard, borrowed from the dev_13 reference) expands the sidebar; after
	// the pointer leaves, the sidebar folds back in after 15s (user ruling —
	// the reference collapsed immediately) — and only an expansion the hover
	// itself performed is reclaimed, a manual toggle never is. It ships off
	// (铁律 2): with the zero value no hover zone renders and no handler is
	// armed, so the sidebar behaves exactly as before the feature existed.
	// Pure frontend gate: the settings save re-applies the boot snapshot, so
	// a change is visible without a restart.
	ExperimentalSidebarHoverLeft bool `toml:"experimental_sidebar_hover_left"`
	// ExperimentalSidebarHoverRight is the task-826 right-dock counterpart of
	// ExperimentalSidebarHoverLeft: hover-to-expand for the right dock plus
	// the same 300ms mis-touch guard and the 15s delayed re-collapse that
	// reclaims only hover-performed expansions. The two switches are fully
	// independent (separate keys, separate timers) so either side can be on
	// without the other. It ships off (铁律 2) for the same zero-regression
	// reason; pure frontend gate, no restart needed.
	ExperimentalSidebarHoverRight bool `toml:"experimental_sidebar_hover_right"`
	// ExperimentalApprovalSelect switches the composer's conversation-permission
	// (tool-approval tier) picker between the two forms (任务 940): zero value
	// (default) keeps the segmented ask/auto/yolo(/autopilot) button group
	// byte-for-byte as before; on swaps it for a compact dropdown (zcode-style,
	// saves composer-row space — permission tiers rarely switch, the space is
	// not worth a permanent 264px bar). It ships off (铁律 2); pure frontend
	// gate: the settings save re-applies the boot snapshot, no restart.
	ExperimentalApprovalSelect bool `toml:"experimental_approval_select"`
	// ExperimentalTableWrap switches markdown-table layout in transcripts
	// (任务 959 ①): zero value (default) keeps the wide-table behaviour —
	// the table lays out at max-content width and the wrapper scrolls
	// horizontally; on re-flows every table to the current pane width with
	// cells wrapping instead of overflowing (分栏拖窄后随新宽度重排). It
	// ships off (铁律 2): with the zero value the transcript renders exactly
	// the pre-959 table layout. Pure frontend gate: the settings save
	// re-applies the boot snapshot, no restart.
	ExperimentalTableWrap bool `toml:"experimental_table_wrap"`
	// ExperimentalSendTargetSelect switches the composer's split-pane send
	// target picker between the two forms (任务 959 ②): zero value (default)
	// keeps the three-button group (left / right / both) byte-for-byte as
	// before; on swaps it for a compact dropdown (the task-940 permission
	// picker's form mechanism, reused — send targets switch rarely, the
	// buttons cost a whole meta slot). It ships off (铁律 2); pure frontend
	// gate: the settings save re-applies the boot snapshot, no restart.
	ExperimentalSendTargetSelect bool `toml:"experimental_send_target_select"`
	// ExperimentalSmoothScrollFollow switches streaming scroll follow from the
	// instant per-write jump to the DSH ScrollFollow animated follow (tl 1165):
	// with the zero value (default) every streaming tail write keeps the exact
	// pre-1165 `scrollTop = scrollHeight` assignment — same element writes, no
	// extra listeners, byte-identical scrollTop trajectory (铁律 2); on, tail
	// follow issues native smooth scrollTo requests behind the four DSH
	// guards (outstanding-target gate, reader-gesture cancel, reduced-motion
	// fallback to instant, near-bottom immediate positioning). Pure frontend
	// gate: the settings save re-applies the boot snapshot, no restart.
	ExperimentalSmoothScrollFollow bool `toml:"experimental_smooth_scroll_follow"`
	// ExperimentalComposerToolsFold makes the composer "⋯ 工具" fold the
	// default state regardless of width (tl1718): with it on, the emoji /
	// screenshot / history / rewrite buttons stay folded into the existing
	// overflow menu even when the meta row is wide enough to show them, so the
	// toolbar keeps the same single-icon shape as the narrow-width fold (the
	// menu itself is untouched — same entry, same items). It ships off (铁律
	// 2): the zero value leaves the width-driven fold byte-for-byte as before —
	// narrow folds at ≤559px exactly as today, wide windows never fold. Pure
	// frontend gate: the settings save re-applies the boot snapshot, no restart.
	ExperimentalComposerToolsFold bool `toml:"experimental_composer_tools_fold"`
	// tl1855：ExperimentalStartupSplash 字段随撤开关退役（用户 20261127 实验
	// 室清理令件①）——遮罩恒显，不再有键面；存量手写
	// experimental_startup_splash 由 deprecated 清单承接（tl1741 同款）。
	// tl1741：workflowPanel（任务 686 可视化面板）+ workflowTemplates（tl1454
	// 家族子键）两实验室开关随「稳定档不再提供开关」退役（用户 20261121 三拍）
	// ——面板入口/模板视图常显。存量手写两键由 deprecated 清单承接。
	// ExperimentalTabModeTint is the task-504 tab-mode-tint switch, retired to
	// a legacy alias by task 651: it only applies while the replacement
	// TabPermissionIndicator key is still empty (true = "background", false or
	// absent = "badge"), so pre-651 configs keep their exact behaviour across
	// upgrades. The settings UI writes only the new key; this one stays
	// rendered (449 precedent) so an older binary reading a new config still
	// sees its state.
	ExperimentalTabModeTint bool `toml:"experimental_tab_mode_tint"`
	// TabPermissionIndicator selects how a tab announces its permission tier
	// (task 651): "badge" (default) keeps the plan/goal/auto/yolo text badges,
	// "off" hides the per-tab permission indicator entirely, "background"
	// paints a low-opacity (10%) per-mode tab background instead of the badges
	// — same per-tier authoritative colour tokens as the badges (614 palette:
	// autopilot orange > yolo red > auto blue > goal teal > plan purple),
	// ask+normal stays untinted, and hovering keeps the full annotated title.
	// Empty (or any unknown value) resolves to "badge" with the legacy
	// experimental_tab_mode_tint bool still honoured — see
	// TabPermissionIndicatorResolved. Pure frontend gate: the settings save
	// re-applies the boot snapshot, so a change is visible without a restart.
	TabPermissionIndicator string `toml:"tab_permission_indicator"`
	// ExperimentalHeartbeatBackground keeps scheduled heartbeat runs out of the
	// tab strip (task 742): with it on, a run opens its topic inactive, submits
	// the prompt, then parks the tab into the detached-session pool (task 264
	// semantics — the runtime keeps running, nothing appears in the tab bar);
	// a topic the user already has open is left alone. It ships off (铁律 2):
	// with it off every run keeps the exact pre-742 behaviour (the tab stays
	// visible in the strip). The heartbeat engine reads the switch at call time
	// (task 244 B1 S4 precedent), so a settings toggle applies to the next run
	// without a restart.
	ExperimentalHeartbeatBackground bool `toml:"experimental_heartbeat_background"`
	// Task 265 (lab intake): three render-surface features ship ON via
	// nil-means-on pointers — existing behaviour getting an off switch, so the
	// default must not regress anyone. Each is a pure frontend gate.
	// ExperimentalQuestionSearch keeps the topic-bar "search my questions"
	// button and panel (jump-to-turn, not re-ask). Off hides the entry.
	ExperimentalQuestionSearch *bool `toml:"experimental_question_search"`
	// tl2053 B1（用户图4）：ExperimentalSubagentTps 字段随页移除退役——吞吐
	// 读数恒显（原「关闭只隐藏读数」分支删除，后端事件本就不受影响）。
	// ExperimentalCompletionSummary keeps the per-turn "本轮结果" notice on the
	// desktop transcript. Off silences the notice; the dock entry points and
	// the CLI receipt card are unaffected.
	ExperimentalCompletionSummary *bool `toml:"experimental_completion_summary"`
	// tl1487 七组③：ExperimentalPathRules（task-134 结构化路径作用域判定）
	// 随实验室整卡移除退役——过时技术（从未接线，生产走 confine+allow_write+
	// 写入审批），用户 20261107 裁决；存量键走 config_key_warn deprecated 清单。
	// tl2041 C 段（迁移写实收尾）：ExperimentalTraceAsState（task-60 [desktop]
	// 旧拼写镜像）自 struct 删除——task-473 起的 load 折算（旧拼写 true→[agent]
	// trace_as_state，编辑路径持久化）已运行数周=写实通道验证完毕，本删除为
	// 写实序列收尾；存量 [desktop] 旧拼写行由 deprecated 清单承接（WARN 可见，
	// 保存掉行）。设置视图镜像字段 experimentalTraceAsState（json）不受影响
	// ——源头是 [agent] TraceAsState（settings_app.go）。
	// tl2041 B 段（墓碑删除）：ExperimentalDream 的 [desktop] 镜像墓碑随
	// [agent] 主墓碑一并删除（tl1453 退役；deprecated 清单承接存量键）。
	// tl1741：ExperimentalSessionCollab 的 [desktop] 镜像随撤开关退役——
	// [agent] 主键一并退役（跨会话协作常开），load.go 的 fold 迁移逻辑随之
	// 删除。存量 [desktop]/[agent] 两段手写键均由 deprecated 清单承接。
	// SessionCollabHopLimit caps how many hops a cross-session chain may take
	// (task 204). 0 keeps the package default (5); values are clamped into
	// [MinHop, MaxHopCeiling] on write, so a stored value is always legal.
	SessionCollabHopLimit int `toml:"session_collab_hop_limit"`
	// DetachedIdleReleaseMinutes is the settings-view mirror for the [agent]
	// runtime value of task 308-O4 (idle threshold in minutes, 0 = never
	// release).
	DetachedIdleReleaseMinutes int `toml:"detached_idle_release_minutes"`
	// Deprecated: the settings-view mirror of the task-308-O3 soft memory
	// limit, retired with the key itself by tl1286 (a soft limit below
	// steady-state residency drove GC into a full-throttle spin). Kept only so
	// old configs still decode and the one-shot migration hint can name the
	// retired value; never rendered, never applied. The replacement knob is
	// [agent] gc_percent (no mirror — single source of truth).
	GoMemLimitMB int `toml:"go_mem_limit_mb"`
	// DesktopAlertLogRetentionDays is the settings-view mirror for the tl-1097
	// alert-log retention dial (0 = built-in default 7 days; -1 = forever).
	DesktopAlertLogRetentionDays int `toml:"alert_log_retention_days"`
	// DesktopAlertLogMaxTotalMB is the settings-view mirror for the tl-1097
	// alert-log size ceiling (0 = built-in default 100MB; -1 = unlimited).
	DesktopAlertLogMaxTotalMB int `toml:"alert_log_max_total_mb"`
	// ExperimentalAutoLoadOlder mirrored Agent.ExperimentalAutoLoadOlder
	// (fork task 160).
	ExperimentalAutoLoadOlder bool `toml:"experimental_auto_load_older"`

	// Legacy task-244 B1/B2/B3 [desktop] mirrors: READ-ONLY. The task-473
	// fold still folds a stale [desktop] true into the [agent] legacy field,
	// task 517's migrateSafetyCostControlMerge then carries it into the
	// merged master, and tl1816's migrateSafetyCostControlMasterRetire finally
	// materializes it into the three fine-grained sub-switches; never written
	// back.
	ExperimentalAutonomousIdleTerminate bool `toml:"experimental_autonomous_idle_terminate"`
	ExperimentalLoopStreakNote          bool `toml:"experimental_loop_streak_note"`
	ExperimentalEventWaitRecheck        bool `toml:"experimental_event_wait_recheck"`

	// ExperimentalOrphanHandling mirrored the [agent] merged orphan switch
	// (task 449; folds task 244 B5 lease reclaim + B4 recovery sweep into one).
	ExperimentalOrphanHandling bool `toml:"experimental_orphan_handling"`
	// Legacy task-244 keys: READ-ONLY, migrated into
	// experimental_orphan_handling at load (task 449), never written back.
	ExperimentalOrphanLeaseReclaim  bool `toml:"experimental_orphan_lease_reclaim"`
	ExperimentalRecoveryOrphanSweep bool `toml:"experimental_recovery_orphan_sweep"`

	// tl2041：ExperimentalModelCapabilityFilter 的 [desktop] 镜像随 [agent]
	// legacy 键一并退役（task-244 B9，task 551 gate 已移除）；存量手写键由
	// deprecated 清单承接。
	// tl1741：ExperimentalRuntimeReuse 的 [desktop] 镜像随撤开关退役——
	// [agent] 主键一并退役，load fold 迁移删除，deprecated 清单承接存量键。
	// CollabInboxMerge is the settings-view mirror for Agent.CollabInboxMerge
	// (task 221): off | same_sender | all.
	CollabInboxMerge string `toml:"collab_inbox_merge"`
	// CollabGuidanceMerge mirrored Agent.CollabGuidanceMerge (task 153): the
	// manual "merge next" button in the guidance shelf.
	CollabGuidanceMerge    bool   `toml:"collab_guidance_merge"`
	AutopilotMaxRuntime    string `toml:"autopilot_max_runtime"`    // Go duration; required when autopilot is on
	AutopilotApprovalGrace string `toml:"autopilot_approval_grace"` // wait for a human before the reviewer decides; empty = 15s
	// ExperimentalAutopilotAskTimeout is the task-477 ask-timeout sub-option
	// (user ruling 2026-10-05, 铁律 2 default off): when on AND the run is
	// autopilot, a high-risk `ask` that sits unanswered for
	// AutopilotAskWaitSeconds is answered with an explicit refusal and the run
	// continues (the goal loop keeps going), instead of the task-109 B4
	// terminal stop. Off keeps that stop byte-for-byte; attended sessions are
	// never touched by either state.
	ExperimentalAutopilotAskTimeout bool `toml:"experimental_autopilot_ask_timeout"`
	// AutopilotAskWaitSeconds is the ask-timeout sub-option's wait in seconds.
	// 0 = the built-in default (15s); explicit values are clamped into
	// 1..3600 by the reader and refused outside that range by the setter, so
	// a hand-edited config can neither spin the timeout down to zero nor
	// stretch it past an hour.
	AutopilotAskWaitSeconds int `toml:"autopilot_ask_wait_seconds"`
	// ExperimentalAutopilotAskAutoContinue is the task-544 ask
	// auto-continue sub-option (铁律 2 default off): when on, a turn that
	// stops on a terminal error right after one of its asks was answered —
	// a human reply or a host auto-answer — gets exactly one host
	// continuation turn carrying the recorded decision, instead of idling
	// until the user sends "continue". Off keeps that idle stop
	// byte-for-byte. Independent of the task-477 pair above: 477 owns when a
	// timed-out ask counts as a refusal, this owns what happens after an
	// answer.
	ExperimentalAutopilotAskAutoContinue bool `toml:"experimental_autopilot_ask_auto_continue"`

	// ── 任务 1084：高风险操作授权清单 + 决策模式二级授权 + ask 轮次上限 ──
	//
	// 一句话口径（用户定稿）：「遇到对外发送类/高风险操作时，先查授权；授权过就
	// 可以做。」授权只有两级由硬到软：①实验室勾选（最硬）②决策模式条目（次
	// 硬）。记忆不算授权源。默认不勾 = 出厂五类全要问（保守）。
	//
	// 高风险五类判定可靠性分级（诚实声明，必须写进代码注释与文档）：
	//   对外发送 高 / 数据迁移删除 高 / 破坏性变更 中 / 新技术路线 低 / 付费额度 低。
	// 本机制实质靠模型理解规则判断「动作属哪类」，不是字符串硬匹配。允许工具
	// 名/命令特征辅助初筛，不得简化为 strings.Contains 白名单就宣称覆盖完备。
	// 后两类（新技术路线/付费额度）必然存在漏判误判，漏判兜底是轮次上限+复盘
	// 而非宣称零漏判。

	// AuthorizeOutboundSend (对外发送) — 邮件发送、公开发布、对外消息。
	// 勾选 = 授权 = 该类高风险动作可直接执行（输出「依据：你勾选了…」）。
	AuthorizeOutboundSend bool `toml:"authorize_outbound_send"`
	// AuthorizeDataMigrationDelete (数据迁移与删除) — 批量删除、schema 迁移、
	// git reset --hard、清空会话。
	AuthorizeDataMigrationDelete bool `toml:"authorize_data_migration_delete"`
	// AuthorizeDestructiveChange (破坏性变更) — 覆盖未提交内容、强推、
	// git checkout -- 丢改动。
	AuthorizeDestructiveChange bool `toml:"authorize_destructive_change"`
	// AuthorizeNewTechRoute (新技术路线选择) — 判定可靠性「低」，语义判断，
	// 无可靠机械判据。勾选前用户应知情必然漏判误判。
	AuthorizeNewTechRoute bool `toml:"authorize_new_tech_route"`
	// AuthorizePaidQuotaAlloc (付费额度分配) — 判定可靠性「低」，计费 API
	// 调用可判但「分配决策」是语义的。
	AuthorizePaidQuotaAlloc bool `toml:"authorize_paid_quota_alloc"`

	// ExperimentalAskRoundLimit (ask 轮次上限开关) — 开启后 ask 工具在单
	// turn 内被调用的次数受 AskRoundLimit 限制；信息补充类 ask 到达上限后
	// 返回耗尽提示，高风险确认类 ask 不计入上限（必须问的不该被次数拦）。
	ExperimentalAskRoundLimit bool `toml:"experimental_ask_round_limit"`
	// AskRoundLimit 是 ask 轮次上限数值（任务 1084）。⚠️语义陷阱：本处的 0
	// = 「无限制」，与 AutopilotAskWaitSecondsEffective 里 0 读「默认 15s」
	// 语义相反，不可照抄。有效值 0 或 2~100；1 非法（具名拒绝不静默 clamp）。
	AskRoundLimit int `toml:"ask_round_limit"`

	// ExperimentalAutopilotBatchContext is the task-394 batch-round context
	// dial (铁律 2 default off): "" / "off" injects nothing — every round
	// opens byte-for-byte as before; "minimal" makes an unattended (autopilot)
	// round that opens a new batch round carry a compact header with the batch
	// id, the previous round's hash-chain tail, and the open threads; "full"
	// additionally carries the plan file's conventions and acceptance
	// reminders plus the plan path pointer. Attended sessions are never
	// touched in any state.
	ExperimentalAutopilotBatchContext string `toml:"experimental_autopilot_batch_context"`
	// AutopilotBatchPlan points at the batch plan file whose
	// reasonix-batch-manifest section (batch id / open / in-flight / done,
	// entries annotated with @thread ids) feeds the header. Empty = no plan
	// file: the header degrades to the in-process chain tail only. The file
	// is read at injection time and never cached — no new state storage
	// (task 394).
	AutopilotBatchPlan string `toml:"autopilot_batch_plan"`
	// MaxCachedTabs bounds how many tab states the frontend keeps resident
	// (task 161). Under the workbench single-surface layout a switch used to
	// prune every other tab's cached state, so each switch back re-parsed the
	// full transcript (measured 6.8 s on a 243-turn session). 0 = unlimited.
	MaxCachedTabs int `toml:"max_cached_tabs"`
	// HistoryBodyBudgetMb / MarkdownBudgetMb override the transcript resource
	// budgets (task 161, user 2026-09-17). Defaults 192/256 MiB match
	// resourceBudgets.ts; 0 keeps the default. Applied on startup only.
	HistoryBodyBudgetMb int `toml:"history_body_budget_mb"`
	MarkdownBudgetMb    int `toml:"markdown_budget_mb"`
	// ExperimentalCacheTuning exposes the Settings → 缓存大小调整 controls
	// (task 161). Ships off: budget mis-tuning degrades switch latency and
	// memory in ways that are hard to diagnose remotely.
	ExperimentalCacheTuning bool  `toml:"experimental_cache_tuning"`
	CheckUpdates            *bool `toml:"check_updates"` // startup update checks; nil keeps the default enabled
	// UpdateChannel is a legacy compatibility field. It is accepted on read but
	// ignored and omitted from future canonical writes.
	UpdateChannel string `toml:"update_channel"`
	// Telemetry/Metrics are read-only compatibility keys (tl1665): the fork's
	// product decision is「我们不做遥测」, so the desktop never sends the
	// anonymous launch ping nor aggregate desktop metrics. Old config files
	// that still carry these keys keep loading; nothing writes them any more
	// and nothing honours them (see Config.DesktopTelemetry/DesktopMetrics).
	Telemetry *bool `toml:"telemetry"` // retired: anonymous launch ping + scrubbed next-launch native crash diagnostics; parsed for compatibility only
	Metrics   *bool `toml:"metrics"`   // retired: aggregate desktop metrics (anonymous signal/bucket counts); parsed for compatibility only
	// BeaconTelemetry gates the fork's own anonymous install beacon (tl1998,
	// 2026-12-04 user decision A: default on). It is a different channel from
	// the retired Telemetry/Metrics keys above: boot/daily/counters POSTs to
	// the fork's beacon endpoint carrying a random install id, version,
	// platform, surface and timestamp — never conversation, keys, paths, or
	// host identity. The switch lives in Settings → Updates inside the
	// collapsed "update preferences" section (tl1665 governance: never a
	// prominent flat control).
	BeaconTelemetry *bool `toml:"beacon_telemetry"` // anonymous install beacon (boot/daily/counters; content-free); nil keeps the default enabled
	// ExperimentalBeaconUsageSignals gates the tl2122 three anonymous usage
	// signals riding the existing beacon counters channel (panel_open, dock_tab,
	// lab_nondefault_group). Ships OFF (铁律 2 新特性默认关; experimental tier
	// to be assigned by rx). When off, zero usage signals are recorded or
	// shipped and the beacon channel is byte-identical to tl2064. Also gated by
	// BeaconTelemetry and all tl1998 fail-closed opt-out channels.
	ExperimentalBeaconUsageSignals bool     `toml:"experimental_beacon_usage_signals"`
	// ExperimentalDevNotifications gates the tl2116 NAS developer notifications
	// and polls randomized polling channel. Ships OFF (铁律 2 新特性默认关;
	// experimental tier to be assigned by rx). When off, zero polling requests
	// are scheduled or issued.
	ExperimentalDevNotifications bool `toml:"experimental_dev_notifications"`
	ProviderAccess                 []string `toml:"provider_access"`    // desktop-only list of provider entries shown in Settings > Model > Access
	SessionExperience              string   `toml:"session_experience"` // standard|deep; canonical desktop transcript experience
	ExpandThinking                 bool     `toml:"expand_thinking"`    // deprecated compatibility alias: true maps to auto
	ReasoningDisplayMode           string   `toml:"reasoning_display_mode"`
	ConversationWidth              string   `toml:"conversation_width"` // standard|full; max transcript width; empty = standard
	// QuickCommands are user-defined snippets offered by the desktop composer's
	// + menu (task 18). Array order is the display order; entries with an empty
	// Title or Text are dropped on save.
	QuickCommands []QuickCommandEntry `toml:"quick_commands"`
	// ExperimentalQuickCommands gates the whole quick-commands surface (task
	// 262). It ships off (new-capability rule): with it off the composer menu,
	// the general-page entry and the lab pane all hide, and nothing about the
	// stored snippets changes.
	ExperimentalQuickCommands bool `toml:"experimental_quick_commands"`
	// ExperimentalCDPDebugPort is the task-342 / tl1901 switch for the embedded
	// WebView2 CDP (Chrome DevTools Protocol) debug endpoint. It ships OFF
	// (铁律 2 / 宪法判据 D13): with the zero value no browser argument is passed
	// and no endpoint file is written — browser arguments and network behaviour
	// stay byte-for-byte unchanged. When ON, desktop boot exports
	// `--remote-debugging-port=0` (loopback 127.0.0.1 only, ephemeral random
	// port) and writes the resolved endpoint to logs/desktop/cdp-endpoint.txt.
	// Read once at desktop boot (restart to apply); the switch lives in
	// Settings → Local server (below ACP resident listener), not in Lab.
	ExperimentalCDPDebugPort bool `toml:"experimental_cdp_debug_port"`
	// CDPDebugPort is the tl2061 port preference for the WebView2 CDP debug
	// endpoint (family sub-key of experimental_cdp_debug_port, task-790
	// acp_listen_port precedent). 0 (the default) keeps the shipped posture:
	// Chromium picks a free ephemeral loopback port every boot. 1-65535 arms a
	// fixed loopback port: desktop boot pre-checks the port is bindable on
	// 127.0.0.1 and passes `--remote-debugging-port=<port>`; an occupied port
	// falls back to the random posture with a WARN log (startup never blocks).
	// Out-of-range hand-written values read as 0 (random). Read once at
	// desktop boot (restart to apply); the input lives in Settings → Local
	// server, CDP debug endpoint card.
	CDPDebugPort int `toml:"cdp_debug_port"`
	// ExperimentalOutputStyleUI gates the lab's 「回答风格」 section (task 385a).
	// It ships OFF (铁律 2): with the zero value the desktop exposes no
	// output-style UI at all. It gates the UI surface only — prompt injection
	// keeps reading [agent] output_style, so a hand-written toml entry still
	// applies without this switch.
	ExperimentalOutputStyleUI bool `toml:"experimental_output_style_ui"`
	// ExperimentalMimoTts gates the read-aloud MiMo TTS transport (tl1817).
	// Ships OFF (铁律 2): with the zero value the selection read-aloud path is
	// byte-for-byte the system speechSynthesis chain (tl1709/tl1815). When ON
	// AND a MiMo credential exists (config providers carrying MIMO_API_KEY /
	// MIMO_TOKEN_PLAN_API_KEY, tp- or sk- prefix), read-aloud synthesizes via
	// the MiMo TTS chat/completions transport; any failure degrades back to
	// the system chain with a visible notice — the system path remains the
	// standing fallback either way. Live read: the speak path resolves the
	// gate and the credential at click time, so a flip applies without restart.
	ExperimentalMimoTts bool `toml:"experimental_mimo_tts"`
	// ExperimentalImageGen gates the generate_image tool (tl2473). Ships OFF
	// (铁律 2): with the zero value the tool is never registered — the
	// model-visible tool surface is byte-identical to a build without the
	// feature. When ON, boot registers generate_image for conversations; the
	// tool resolves an image-generation connection from config providers
	// (entries whose models are all image models, first in config order) and
	// errors with a readable "not configured" guidance when none exists.
	// Registration is a boot snapshot: a flip applies on the next restart;
	// the key VALUE re-resolves per call, so rotated credentials are seen
	// without one (tl1817 precedent).
	ExperimentalImageGen bool `toml:"experimental_image_gen"`
	// ExperimentalTTS gates the generate_speech tool (tl2528), the TTS twin of
	// ExperimentalImageGen. Ships OFF (铁律 2): with the zero value the tool is
	// never registered — the model-visible tool surface is byte-identical to a
	// build without the feature. When ON, boot registers generate_speech; the
	// tool resolves a speech connection from config providers (entries with a
	// model the user declared 输出=音频 on, first in config order —
	// capability-driven, never name-based) and errors with a readable "not
	// configured" guidance when none exists. Registration is a boot snapshot:
	// a flip applies on the next restart; the key VALUE re-resolves per call.
	ExperimentalTTS bool `toml:"experimental_tts"`
	// ExperimentalACPListen is the task-790 lab switch for the resident ACP
	// listener. It ships OFF (铁律 2): with the zero value the desktop starts
	// no listener at all — no port bound, no goroutine, byte-for-byte the
	// behaviour of a build without the feature; the stdio `reasonix acp`
	// command stays the only ACP surface. When ON, the desktop arms a
	// loopback-only TCP listener (127.0.0.1 is hardcoded; never exposed as a
	// bind-to-any-interface option) and every accepted connection becomes an
	// independent ACP client surface with the same protocol stack and session
	// persistence as the stdio command. The listener is armed at boot: a flip
	// applies on the next restart, and the lab card says so.
	ExperimentalACPListen bool `toml:"experimental_acp_listen"`
	// ACPListenPort is the TCP port the resident ACP listener binds on
	// 127.0.0.1 when ExperimentalACPListen is on. 0 (the default) means 8790.
	ACPListenPort int `toml:"acp_listen_port"`
	// ExperimentalHomePointer is the task-846 lab switch for changing the
	// Reasonix data home through the settings wizard (home-pointer.json +
	// transactional copy→verify→swap-pointer migration). It ships OFF
	// (铁律 2 / 验收 1): with the zero value the settings page shows no entry
	// and the wizard cannot start. The switch gates the WRITE path only — the
	// startup honours an existing home-pointer.json regardless, because the
	// pointer only ever exists after the user walked the gated wizard (or
	// flipped the switch on earlier), and hiding the entry must not strand a
	// migrated home behind an unreachable reset control. Reset-to-default
	// lives behind the same switch.
	ExperimentalHomePointer bool `toml:"experimental_home_pointer"`
	// ExperimentalJsonlZstd is the tl-1174 lab switch for cold-session
	// whole-file zstd compression of the primary session transcript
	// (.jsonl -> .jsonl.zst; 机制照 tl-1172 events 归档与 codex rollout 的
	// .jsonl.zst 同款). It ships OFF (铁律 2 / 验收 1): with the zero value no
	// transcript is ever compressed and no archive file is created — session
	// files stay byte-for-byte identical to a build without the feature. The
	// hot/cold tiering contract (unsimplifiable): hot sessions (active within
	// the cold threshold) keep plaintext append-shaped storage; cold sessions
	// are archived whole-file; reads materialize transparently; the next
	// append/rewrite materializes back to plaintext. The desktop idle sweep
	// reads the switch live per tick, so a flip applies on the next tick
	// without a restart (task 921 precedent).
	ExperimentalJsonlZstd bool `toml:"experimental_jsonl_zstd"`
}

// DesktopQuestionSearchEnabled reports whether the topic-bar question-search
// entry renders (task 265). Nil means on: the entry predates its switch.
func (c *Config) DesktopQuestionSearchEnabled() bool {
	return c == nil || c.Desktop.ExperimentalQuestionSearch == nil || *c.Desktop.ExperimentalQuestionSearch
}

// tl2053 B1：DesktopSubagentTpsEnabled 随字段退役删除（读数恒显，无门可判）。

// DesktopCompletionSummaryEnabled reports whether the per-turn result notice
// renders on the desktop transcript (task 265). Nil means on.
func (c *Config) DesktopCompletionSummaryEnabled() bool {
	return c == nil || c.Desktop.ExperimentalCompletionSummary == nil || *c.Desktop.ExperimentalCompletionSummary
}

// DesktopForkNoticeEnabled reports whether the fork first-launch notice may
// render (task 670). Nil means on: the notice is the feature's default per
// explicit user ruling, so a config written before the switch existed keeps
// it. Flipping the switch off and back on also clears the muted preference —
// a re-enable is an explicit ask to see the notice again.
func (c *Config) DesktopForkNoticeEnabled() bool {
	if c == nil {
		return false
	}
	if c.Desktop.ForkNotice != nil {
		return *c.Desktop.ForkNotice
	}
	return true
}

// FeedbackNudgeEnabled reports whether the host may append feedback-inbox
// nudges (task 172). The parent ExperimentalFeedback switch wins: with the
// feedback feature off the nudge dial reads as off no matter how it is set,
// so a stray sub-switch can never resurrect the surface it lives under.
func (c *Config) FeedbackNudgeEnabled() bool {
	return c != nil && c.Desktop.ExperimentalFeedback && c.Desktop.ExperimentalFeedbackNudge
}

// TabPermissionIndicatorValid reports whether mode is one of the three
// explicit tab permission indicator settings (task 651): "badge", "off" or
// "background".
func TabPermissionIndicatorValid(mode string) bool {
	return mode == "badge" || mode == "off" || mode == "background"
}

// TabPermissionIndicatorResolved normalizes the tab permission indicator
// setting (task 651) to one of "badge" | "off" | "background". An explicit
// valid TabPermissionIndicator wins; an empty (or invalid) one falls back to
// the legacy task-504 experimental_tab_mode_tint bool (true = "background")
// and finally to "badge", so pre-651 configs keep their exact behaviour and
// the settings default stays "badge" (lightest look per the task brief).
func (c *Config) TabPermissionIndicatorResolved() string {
	if c != nil && TabPermissionIndicatorValid(c.Desktop.TabPermissionIndicator) {
		return c.Desktop.TabPermissionIndicator
	}
	if c != nil && c.Desktop.ExperimentalTabModeTint {
		return "background"
	}
	return "badge"
}

// QuickCommandEntry is one quick-command snippet. Title is the menu label, Text
// is inserted into the composer verbatim (the user still presses send).
type QuickCommandEntry struct {
	Title string `toml:"title" json:"title"`
	Text  string `toml:"text" json:"text"`
	// Enabled is a pointer so configs written before the switch existed keep
	// working: absent means enabled, and only an explicit false hides a snippet.
	Enabled *bool `toml:"enabled" json:"enabled,omitempty"`
}

// QuickCommandLimits bounds what the settings UI may store, so a runaway paste
// cannot bloat the user config or the menu.
const (
	QuickCommandMaxEntries  = 50
	QuickCommandMaxTitle    = 60
	QuickCommandMaxTextSize = 8 * 1024
)

// DesktopExternalOpener returns the selected opener id; unavailable ids fall
// back to the platform file manager in the desktop shell.
func (c *Config) DesktopExternalOpener() string {
	if c == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(c.Desktop.ExternalOpener))
}

// SetQuickCommands replaces the snippet list after validation. Blank entries are
// dropped; oversized entries are rejected so the failure is visible in the UI
// rather than silently truncated.
func (c *Config) SetQuickCommands(entries []QuickCommandEntry) error {
	if c == nil {
		return nil
	}
	if len(entries) > QuickCommandMaxEntries {
		return fmt.Errorf("too many quick commands: %d (max %d)", len(entries), QuickCommandMaxEntries)
	}
	out := make([]QuickCommandEntry, 0, len(entries))
	for _, entry := range entries {
		title := strings.TrimSpace(entry.Title)
		text := entry.Text
		if title == "" && strings.TrimSpace(text) == "" {
			continue
		}
		if title == "" {
			return fmt.Errorf("quick command text %q needs a title", firstLine(text))
		}
		if len([]rune(title)) > QuickCommandMaxTitle {
			return fmt.Errorf("quick command title %q is too long (max %d characters)", title, QuickCommandMaxTitle)
		}
		if len(text) > QuickCommandMaxTextSize {
			return fmt.Errorf("quick command %q is too large (%d bytes, max %d)", title, len(text), QuickCommandMaxTextSize)
		}
		out = append(out, QuickCommandEntry{Title: title, Text: text, Enabled: entry.Enabled})
	}
	c.Desktop.QuickCommands = out
	return nil
}

// QuickCommands returns a copy so callers cannot mutate config state in place.
func (c *Config) DesktopQuickCommands() []QuickCommandEntry {
	if c == nil || len(c.Desktop.QuickCommands) == 0 {
		return nil
	}
	out := make([]QuickCommandEntry, len(c.Desktop.QuickCommands))
	copy(out, c.Desktop.QuickCommands)
	return out
}

func firstLine(s string) string {
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		return s[:i]
	}
	return s
}
