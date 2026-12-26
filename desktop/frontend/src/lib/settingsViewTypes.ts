import type { ProviderPresetView } from "./providerCatalogTypes";
import type { AgentView, BotSettingsView, NetworkView, PermissionsView, ProviderView, SandboxView, ToolApprovalMode } from "./types";

export interface SettingsView {
  modelSettingsFingerprint?: string;
  defaultModel: string;
  /** Task 1042: reasoning-effort level assigned to the default model; "" = auto. */
  defaultEffort?: string;
  /** tl1925 I4-1: wire-legal effort menu domain of the default model (config.EffortMenuDomain). */
  defaultEffortLevels?: string[];
  defaultEffortAliasFold?: boolean;
  /** Task 1053: per-model default effort levels, keyed by "provider/model" ref; missing/"" = auto. */
  modelEfforts?: Record<string, string>;
  plannerModel: string;
  guardianModel: string;
  // tl1741：autopilot 偏好随撤开关退役；MaxRuntime/ApprovalGrace 护栏键保留。
  autopilotMaxRuntime: string;
  autopilotApprovalGrace: string;
  /** Task 477: the experimental ask-timeout sub-option switch (default off). */
  experimentalAutopilotAskTimeout?: boolean;
  /** Task 477: the ask-timeout wait in seconds (effective value; unset = built-in 15). */
  autopilotAskWaitSeconds?: number;
  /** Task 544: the experimental ask auto-continue sub-option switch (default off). */
  experimentalAutopilotAskAutoContinue?: boolean;
  /** Task 1084: 高风险操作授权清单（5 checkbox，默认全不勾）+ ask 轮次上限。
   *  高风险五类判定可靠性分级：对外发送 高/数据迁移删除 高/破坏性变更 中/
   *  新技术路线 低/付费额度 低。本机制靠模型理解规则判断动作属哪类，非字符串
   *  硬匹配；后两类必然漏判误判，漏判兜底是轮次上限+复盘。 */
  authorizeOutboundSend?: boolean;
  authorizeDataMigrationDelete?: boolean;
  authorizeDestructiveChange?: boolean;
  authorizeNewTechRoute?: boolean;
  authorizePaidQuotaAlloc?: boolean;
  /** Task 1084: ask 轮次上限实验开关 + 数值（0=无限制，有效 0 或 2..100）。 */
  experimentalAskRoundLimit?: boolean;
  askRoundLimit?: number;
  // Task 81: exposes the restart-and-update action. Same preference the restart_update tool's set_target+execute path reads.
  experimentalRestartUpdate?: boolean;
  // Task 670: fork first-launch notice switch, resolved (nil-means-on; default on per user ruling).
  forkNotice?: boolean;
  /** Task 381: fast-switch staging directory override; empty = the default. */
  stagingDir?: string;
  // Task 254: registers the agent-facing restart_update tool (boot snapshot).
  experimentalAutonomousUpdate?: boolean;
  // Task 254: auto-resume scope after an update restart (off | goal_autopilot | all).
  autonomousUpdateResume?: string;
  // Task 277: update-complete chime (first launch after a version swap).
  updateChime?: boolean;
  // Task 512: update-chime melody dial ("nokia" | "mario", normalized server-side).
  updateChimeTune?: string;
  // Task 123: exposes the left-rail session monitor board (experimental).
  experimentalSessionMonitor?: boolean;
  // Task 70-1: exposes the tab-bar split view (experimental).
  experimentalSplitView?: boolean;
  // tl1741：experimentalCollabGroupView（task-677 legacy）与 experimentalCollabHub
  // （856③）随撤开关退役——协作中心入口常显。
  // Task 705: folds over-long cross-session messages into a summary bar (experimental; off = render in full).
  experimentalSessionCollabAutoFold?: boolean;
  // Task 704: gates the topicbar transcript|trajectory switch and the trajectory surface (experimental; off = transcript only).
  experimentalTrajectoryView?: boolean;
  // tl1746: gates the embedded read-only tasklist panel (lab switch, default off).
  experimentalTasklistPanel?: boolean;
  // tl1746 phase 2: gates the agent tasklist READ tool (default off; boot
  // snapshot — a flip applies on the next restart).
  experimentalTasklistTools?: boolean;
  // tl1796 r2：experimentalAutopilotComposer 读回字段随撤开关退役——
  // autopilot 档恒显，无键可读。
  // tl1746: tasklist database path override (empty = built-in default; the panel resolves at query time).
  tasklistDbPath?: string;
  // Conversation store mode in use (task 155): "v3_only" | "dual_write_read_v3" |
  // "dual_write_read_v4" | "v4_only"; switched from Settings > Experimental.
  sessionStorage?: string;
  // Mode this process actually started with, and whether the configured mode is
  // still waiting for a restart to take effect.
  sessionStorageEffective?: string;
  sessionStorageRestartPending?: boolean;
  // Task 333: event-log rotation gate (off | manual | auto) and its auto-mode
  // thresholds — read by the storage panel's detail card.
  eventsAutoRotation?: string;
  eventsRotationFactor?: number;
  eventsRotationCapMB?: number;
  // Task 121: exposes the agent submit_feedback tool and feedback inbox panel.
  experimentalFeedback?: boolean;
  // Task 172: feedback touchpoint dial (T1 completion + T2 steer); boot snapshot.
  experimentalFeedbackNudge?: boolean;
  // Task 259: exposes the right-dock todo tab plus tab visibility/wrap settings.
  experimentalTodoSidebar?: boolean;
  // tl2053 B1：experimentalSubagentPanel 视图字段随子代理页移除退役（恒开）。
  // Task 505: session graph wall (palette 跳转会话 entry + grid wall).
  experimentalSessionWall?: boolean;
  // Task 261: composer history picker + narrowed ArrowUp trigger; boot snapshot.
  experimentalPromptHistoryPicker?: boolean;
  // Task 506: tab-strip adaptive compression (tiered width once >8 tabs).
  experimentalTabCompress?: boolean;
  // Task 826: left-sidebar / right-dock hover-to-expand (300ms mis-touch
  // guard; folds back 15s after the pointer leaves, reclaiming only
  // hover-made expansions). Two independent switches; pure frontend gates —
  // the settings save re-applies the snapshot, no restart.
  experimentalSidebarHoverLeft?: boolean;
  experimentalSidebarHoverRight?: boolean;
  // 任务 940: composer permission-tier picker form (button group vs compact
  // dropdown); default off, pure frontend gate — settings save re-applies.
  experimentalApprovalSelect?: boolean;
  // 任务 959 ①: transcript markdown-table re-flow (off = wide-table
  // horizontal scroll unchanged, on = cells wrap to the pane width);
  // default off, pure frontend gate — settings save re-applies.
  experimentalTableWrap?: boolean;
  // 任务 959 ②: composer split-pane send-target picker form (button group
  // vs dropdown, task-940 mechanism reused); default off, pure frontend
  // gate — settings save re-applies.
  experimentalSendTargetSelect?: boolean;
  // tl 1165: smooth streaming scroll follow (DSH ScrollFollow guards);
  // default off, pure frontend gate — settings save re-applies.
  experimentalSmoothScrollFollow?: boolean;
  // tl1855：experimentalStartupSplash 随撤开关退役（遮罩恒显，件①）。
  // tl1741：experimentalWorkflowPanel / experimentalWorkflowTemplates 随撤开关
  // 退役——工作流面板/模板常显。
  // 任务 742: heartbeat background mode (runs park their tab detached after
  // submit; default off). The engine reads the switch at call time.
  experimentalHeartbeatBackground?: boolean;
  // tl2053 B1：experimentalSubagentDetail 视图字段随页移除退役（恒走增强形态）。
  // Task 651: tab permission indicator (badge | off | background), resolved server-side
  // (legacy 504 tint bool folds in).
  tabPermissionIndicator?: string;
  // Task 265 lab intake: nil-means-on switches, resolved server-side.
  experimentalCompactionParallel?: boolean;
  experimentalContextBudget?: boolean;
  experimentalResearchBudget?: boolean;
  experimentalQuestionSearch?: boolean;
  // tl2053 B1：experimentalSubagentTps 视图字段随页移除退役（读数恒显）。
  experimentalCompletionSummary?: boolean;
  // tl1787 件⑤/A: tl1397/tl1419 ranges 主动局部压缩族读数（此前仅 config 键，
  // 无设置面读数）。两开关默认关；窗口两键 0 = 内置默认。
  experimentalRangesCompact?: boolean;
  experimentalModelRangesCompact?: boolean;
  modelRangesFoldWindowMinutes?: number;
  modelRangesFoldWindowMax?: number;
  // tl1957/tl1992: ranges 组卡两控件读数——折叠阈值（0=内置默认 50K，存储
  // 值钳 [20K,100K]）与拒绝冷却轮数（0=内置默认 3，钳 [1,20]）。tl1992:
  // rangesFoldReminderVeto 退役（模型始终有选择权）。
  rangesFoldThresholdTokens?: number;
  rangesVetoCooldownTurns?: number;
  // tl1787 续作: pre-repair 分叉后台元信息拼接开关读数（默认关）。
  experimentalPrepairAutosplice?: boolean;
  // tl2024: checkpoint 外部改动漂移检测开关读数（默认关，读侧提示）。
  experimentalCheckpointDrift?: boolean;
  // Task 262: gates the whole quick-commands surface (ships off).
  experimentalQuickCommands?: boolean;
  // tl1901：experimentalCDPDebugPort 随开关恢复回归——ships off，endpoint 在
  // 桌面启动时武装，「本地服务」页承载设置行（重启生效）。
  // Task 790: resident ACP listener (ships off; the listener arms at desktop
  // boot — restart to apply).
  experimentalCDPDebugPort?: boolean;
  // tl2061：CDP 端口偏好读数——0 = 随机回环端口（默认=现行为），1-65535 =
  // 固定回环端口（占用回退随机+WARN）；重启生效。
  cdpDebugPort?: number;
  experimentalACPListen?: boolean;
  // Task 385a: lab 回答风格 gate (ships off) + the persisted [agent]
  // output_style the selector reads back ("" = default, no style).
  experimentalOutputStyleUI?: boolean;
  outputStyle?: string;
  // Task 231: managed-path pre-approval — master switch + four checkboxes
  // (all ship off; the bypass only arms under autopilot).
  experimentalPreapproveManagedPaths?: boolean;
  preapproveSkills?: boolean;
  preapproveHooks?: boolean;
  preapproveSessionStores?: boolean;
  preapproveBashEscape?: boolean;
  // Task 192: active-tab residency policy (ships off; keeps the running tab resident across switches).
  experimentalActiveTabResident?: boolean;
  // Task 575: heavy-bash write guard under optimistic_write (ships off).
  // Task 815: settings-view mirror for the lab optimistic-parallel card entry.
  experimentalBashHeavyGuard?: boolean;
  // tl-1166: reasoning-only final repair (B continuation reminder + C
  // fallback body). Readback is the resolved gate (config nil = on), so the
  // toggle always writes an explicit value. Restart to apply.
  reasoningOnlyContinuation?: boolean;
  // tl1487 四组：OpenCode Go 用量「不提供开关、始终打开」——快照字段随键退役
  // 移除（用量数据仍经 GetOpenCodeGoUsage 拉取，侧栏卡常显）。
  // Task 257: full access (yolo) — all declared write dirs pass, bash unwrapped (ships off; restart to apply).
  experimentalFullAccess?: boolean;
  // 任务 603: 工具优化 family (edit readBack + evidence gate linkage + 任务
  // 915 multi_edit 直注; restart to apply). 任务 915：Go 侧 *bool——键未写入
  // 时 JSON 报 null，面板按默认开渲染并自动写入 true（显式关恒为 false）。
  // 任务 943：族拆两卡——本键收窄为 readBack 面。
  experimentalToolOptimizations?: boolean | null;
  // 任务 943: multi_edit 直注独立键（原族键第二效果拆出）。Go 侧 *bool——
  // 键缺省回落族键 experimental_tool_optimizations（迁移兼容），面板显示
  // 同一条回落链。
  experimentalMultiEditInjection?: boolean | null;
  // Task 789: relaxed edit evidence gate (工具优化 companion; ships off;
  // restart to apply). Task 815: settings-page entry for the registration window.
  experimentalEditEvidenceRelaxed?: boolean;
  // tl-1218: multi_edit 三条增强（①错误详情增强 ②证据门连坐收窄 ③跳过
  // 失败项模式；工具优化卡成员行；全部默认关，重启生效）。
  experimentalMultiEditErrorDetail?: boolean;
  experimentalMultiEditEvidenceNarrow?: boolean;
  experimentalMultiEditSkipFailed?: boolean;
  // tl2493：experimentalLocalServer 视图字段随入口常显退役（页面恒显，
  // 键消亡，Go 双视图字段同步退役）。
  /** Task 846: change-data-home lab switch; gates the migration wizard write path. */
  experimentalHomePointer?: boolean;
  /** tl-1174: cold-session transcript zstd archive (storage group, optional tier, default off). */
  experimentalJsonlZstd?: boolean;
  // Task 161: transcript cache tuning (experimental; user values ignored while off).
  maxCachedTabs?: number;
  // Task 347: effective replayed-graph cache LRU capacity (task 196fix2;
  // 0-in-file reports as the built-in 3, range 1-16).
  sessionGraphCacheCapacity?: number;
  historyBodyBudgetMb?: number;
  markdownBudgetMb?: number;
  experimentalCacheTuning?: boolean;
  // Task 60: Trace-as-State compaction experiment.
  experimentalTraceAsState?: boolean;
  // tl1453: experimentalDream removed with the retired dream/distill experiment.
  // tl2462：stalledIntentNudge readback 随常开收口退役（功能恒开，无 readback）。
  // tl1835：goalMode 激活确认弹窗开关（goal_budget_confirm，默认关）+ 默认
  // goal token 预算（goal_token_budget，裸 token；UI 显示/编辑按 M 换算，
  // 0/缺省 = 未配置 = tl1312 默认 2M 语义）。
  goalBudgetConfirm?: boolean;
  goalTokenBudget?: number;
  // Task 801: decision-pattern extraction + solidification (default off).
  experimentalDecisionPatterns?: boolean;
  /** tl1772: injection-layering companion switch (default off = legacy
   * full-content injection byte-for-byte; live-read per submission). */
  experimentalDecisionPatternsLayered?: boolean;
  /** tl1193b: plan-E pinned standing-tier index mode (memory-context group,
   * unstable tier, default off, restart to apply). */
  experimentalPinnedIndex?: boolean;
  /** tl1733: 记忆注入瘦身 (efficiency group, optional tier, default off,
   * restart to apply; ON = background index stops injecting, pinned only). */
  experimentalMemoryIndexSlim?: boolean;
  // Task 801: resolved solidified decision-patterns file path (empty config
  // value renders as the default global-workspace/docs path).
  decisionPatternFilePath?: string;
  // Task 801: heartbeat consolidation threshold (0 = default 5).
  decisionPatternThreshold?: number;
  // Task 801: skip the human approval gate before the heartbeat writes
  // decision-patterns.md (default off).
  decisionPatternAutoApprove?: boolean;
  /** tl1688: 后台任务完成时唤醒空闲会话续轮（tl553 机制；默认关，铁律 2 反循环预算绑定）。 */
  backgroundJobWakeIdleSession?: boolean;
  // 任务 1024: composer 草稿优化（改写按钮）lab switch (default off; 铁律 2
  // —— off = 无按钮、布局零变化)。
  experimentalDraftRewrite?: boolean;
  // tl1544: 运行中编辑历史消息回溯重发 lab switch (default off; off = 运行中
  // 编辑入口维持现状拒绝，回合后链零变化)。
  experimentalEditResend?: boolean;
  // tl1718: composer 工具组默认折叠 lab switch (default off; off = 折叠仍只由
  // 宽度驱动——窄折宽不折，与引入前逐字节一致)。
  experimentalComposerToolsFold?: boolean;
  // tl2462：standardContinuation readback 随常开收口退役（功能恒开）。
  // Task 979: capability-group disclosure layer (tasks 953/954/955 shared
  // switch: use_capability group rows + group cards, session_hub L0
  // aggregation entry, standing-directory group attribution; default off).
  // Task 184: host performance monitor — 5s samples of memory/IO/key files plus
  // periodic heap profiles. Off by default.
  experimentalPerfMonitor?: boolean;
  perfMonitorIntervalSeconds?: number;
  // Task 501: threshold-triggered heap snapshot (experimental, default off).
  experimentalHeapHighProfile?: boolean;
  // Task 528: heap-high trigger threshold in MiB (0 = built-in default 6144;
  // explicit values clamped into 1024..131072 by the config layer).
  perfMonitorHeapHighThresholdMB?: number;
  // tl2164: 60s heap-pool rolling size (0 = built-in default 15; explicit
  // values clamped into 1..180 by the config layer).
  perfMonitorHeapKept?: number;
  // Task 204: cross-session chain ceiling (3..1000, default 5).
  sessionCollabHopLimit?: number;
  // Task 308-O4: detached idle runtime release threshold (minutes; 0 = never).
  detachedIdleReleaseMinutes?: number;
  // tl1286: GC-strategy dial (0 config renders as the effective 100).
  gcPercent?: number;
  // tl 1097: WARN/ERROR alert-log retention dial (days; 0 = built-in default
  // 7 days; -1 = forever). Full log is unaffected.
  desktopAlertLogRetentionDays?: number;
  // tl 1097: WARN/ERROR alert-log total size ceiling in MB (0 = built-in
  // default 100MB; -1 = unlimited).
  desktopAlertLogMaxTotalMB?: number;
  // Fork task 160: scroll-driven "load older" trigger at the transcript top.
  experimentalAutoLoadOlder?: boolean;
  // Task 221: inbox drain merge tri-state (off | same_sender | all).
  collabInboxMerge?: string;
  // Task 153: guidance shelf manual "merge next" button.
  collabGuidanceMerge?: boolean;

  // Task 173: the collaboration panel gates (settings -> 实验特性 -> 跨会话通信).
  sessionCollabAllowDelete?: boolean;
  sessionCollabAllowRequireReply?: boolean;
  sessionCollabAllowReadTail?: boolean;
  sessionCollabAllowCreate?: boolean;
  sessionCollabAllowSteer?: boolean;
  sessionCollabBackground?: boolean;
  sessionCollabDailySendLimit?: number;
  // Task 530: the turn-closure reply reminder dial (boot snapshot).
  sessionCollabReplyNudge?: boolean;
  // Task 309: mailbox defaults for talk_to_session.
  sessionCollabMailIdempotentDefault?: boolean;
  sessionCollabMailReceiptDefault?: boolean;
  sessionCollabDefaultDelivery?: string;
  // Task 225: cascade approval to the autopilot parent.
  experimentalCascadeApproval?: boolean;
  // Task 242: quota fallback switch + provider/model target.
  experimentalFallbackModel?: boolean;
  fallbackModel?: string;
  // 任务 707/tl2002: the cold-compaction target (the retired lab switch no
  // longer ships — 常驻化).
  compactModel?: string;
  // tl2001: cold-batch thresholds (advanced run settings under the compact
  // model row). Effective values — defaults 144h / 400 KiB.
  coldBatchCompactIdleHours?: number;
  coldBatchCompactMinBytes?: number;
  // Task 318: lab internal optimizations (three switches default off).
  experimentalHighSpeedModel?: boolean;
  /** Task 561 M2: retired key (task 551/564) — read-only display inside the modelStrategy card, never written. */
  experimentalModelCapabilityFilter?: boolean;
  experimentalProactiveCompact?: boolean;
  proactiveCompactCooldownMinutes?: number;
  // tl2053 B2：experimentalComposerDraft 视图字段随页移除退役（草稿恒持久化）。
  /** Task 369: selection quick-actions floating card (translate/explain). */
  // tl2053 B2：experimentalSelectionActions 视图字段随页移除退役（悬浮卡恒开）。
  /** tl1817: read-aloud MiMo TTS transport (interactionPresentation lab member; off = system speechSynthesis). */
  experimentalMimoTts?: boolean;
  /** tl2473: generate_image tool registration gate (boot snapshot). */
  experimentalImageGen?: boolean;
  /** tl2528: generate_speech tool registration gate (boot snapshot). */
  experimentalTts?: boolean;
  // Task 297: cold-cache compact pass (lab storage cost card).
  experimentalColdCacheCompact?: boolean;
  coldCacheCompactMinBytes?: number;
  coldCacheCompactIdleMinutes?: number;
  // tl1378: curate_context fine-grained tier (boot snapshot).
  experimentalCurateContext?: boolean;
  // tl1378: review-hint prompt layer (boot snapshot).
  experimentalReviewHint?: boolean;
  // tl1741：experimentalSessionCollab 随撤开关退役（跨会话协作常开）。
  // tl1816：任务517 总开关键随总开关退役——「安全 / 成本控制」唯一控制面=
  // 三个细粒度子开关（Go 侧 load 已把 nil 全部写实，读数即显式态）。
  // 任务 722: fine-grained sub-switch overrides. null/absent = 缺席（tl1816
  // 后读 off）；显式值即生效值。
  safetyIdleTerminate?: boolean | null;
  safetyLoopStreakNote?: boolean | null;
  safetyEventWaitRecheck?: boolean | null;
  // 任务 895: sentinel 穿透封堵实验开关的生效值（缺省开）。
  sentinelPenetrationGuard?: boolean;
  // tl1923: [sentinel].disabled_rules 集合只读回读——设置页「已禁用 N 条硬
  // 规则」常驻指示的数据源（空/缺省 = 未禁用；只读，无 setter）。
  sentinelDisabledRules?: string[];
  // Task 449: merged orphan switch (folds task 244 B5 lease reclaim + B4
  // recovery sweep into one key).
  experimentalOrphanHandling?: boolean;
  // tl1741：experimentalRuntimeReuse 随撤开关退役（复用池常开）。
  visionModel: string;
  webSearchModel?: string;
  webSearchModels?: string[];
  webSearchModelStatus?: string;
  webSearchModelReason?: string;
  effectiveWebSearchModel?: string;
  webSearchModelOverridden?: boolean;
  subagentModel: string;
  subagentEffort: string;
  // 任务 1151：agent.subagent_effort 所作用模型（显式子代理模型，否则主模型）
  // 的 effort 合法档位域（含 auto，wire 非法档已过滤）；空数组=该模型无 effort
  // 旋钮。缺字段（旧夹具）时回退 config 声明词表链。
  subagentEffortLevels?: string[];
  subagentEffortAliasFold?: boolean;
  // false = 已保存档位会被运行时丢弃（boot 告警 + 模型默认强度兜底）。
  subagentEffortApplies?: boolean;
  autoPlan: string;
  providers: ProviderView[];
  officialProviders: ProviderView[];
  providerPresets: ProviderPresetView[];
  permissions: PermissionsView;
  sandbox: SandboxView;
  network: NetworkView;
  agent: AgentView;
  bot: BotSettingsView;
  desktopLanguage: string; // "" | "en" | "zh"; empty = auto
  desktopCurrency?: string; // "" | "CNY" | "USD"; absent/empty = follow language
  desktopLayoutStyle: string; // "classic" | "workbench" (tl1450: retired creation reads as workbench)
  desktopTheme: string; // "auto" | "dark" | "light"
  desktopThemeStyle: string;
  desktopTerminalTheme: string; // "auto" follows app | "dark" | "light"
  closeBehavior: string; // "background" | "quit"
  displayMode: string; sessionExperience?: "standard" | "deep" | "concise"; reasoningDisplayMode: string; reasoningDisplayModeExplicit?: boolean;
  statusBarStyle: string; // "icon" | "text"
  statusBarItems: string[]; // ordered visible status bar item ids
  quickCommands?: QuickCommandEntry[]; // user-defined composer snippets (#18)
  defaultToolApprovalMode: ToolApprovalMode | string; // default for newly-created sessions
  checkUpdates: boolean; // check for new versions on startup
  // tl1998: settings switch for the fork's anonymous install beacon
  // (boot/daily/counters; default on, decision A).
  beaconTelemetry: boolean;
  updateChannel: string; // compatibility field; always "stable"
  configPath: string;
  shadowedByPath?: string; // workspace reasonix.toml that outranks configPath, when one exists
  providerKinds: string[]; // provider implementations the kernel registered (for the kind picker)
  autoApproveTools: boolean;
  bypass: boolean; // legacy JSON key for live YOLO/full-access tool auto-approval
  conversationWidth?: string; // "standard" | "full"; absent from older Wails payloads
}

// QuickCommandEntry is one user-defined composer snippet: Title is the menu
// label, Text is inserted into the composer verbatim.
export interface QuickCommandEntry {
  title: string;
  text: string;
  enabled?: boolean; // absent means enabled (older configs)
}

// Task 385a: the lab 回答风格 selector payload — one round trip from
// App.ListOutputStyles(). Keys mirror the Go json tags of output_style_app.go.
export interface OutputStyleOption {
  name: string;
  description: string;
  builtin: boolean;
  keepCoding: boolean;
  path: string; // "" for built-ins
  active: boolean; // matches the persisted [agent] output_style
}

export interface OutputStyleIssue {
  path: string;
  name: string; // filename stem
  reason: string; // why the file did not load (surfaced, never silent)
}

export interface OutputStyleListView {
  active: string; // "" = default, no style
  options: OutputStyleOption[];
  issues: OutputStyleIssue[];
  dirs: string[]; // search path the list was built from
}

// Task 790: live state of the resident ACP listener, reported by the desktop
// App binding for the lab card.
export interface ACPListenStatusView {
  /** Config intent: the lab switch (a flip needs a restart to arm the listener). */
  enabled: boolean;
  /** The configured acp_listen_port (0 = the 8790 default). */
  port: number;
  /** Whether this process actually hosts the listener right now. */
  running: boolean;
  /** Actual bound loopback address (host:port), empty when not running. */
  addr: string;
  /** Bind failure surfaced to the card; empty when healthy. */
  err: string;
}
