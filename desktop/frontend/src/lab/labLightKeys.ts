// 任务 724 — 卡片灯的配置键引用注册表（「配置键引用」的 TS 侧白名单）。
//
// yaml / 内置默认里的 entry.onKeys 只能引用本表里的 id——未知 id 在
// resolveLabLayout 校验时打回（安全网回退默认布局）。每个 id 是一个对
// SettingsView 快照的纯谓词：键语义（缺省值、非布尔键的判亮规则）全部
// 收拢在这一处，yaml 改分组/排序/徽章永远碰不到键语义（硬约束①）。
//
// 读的是桌面设置快照（进设置页时一次 app.Settings() 拉全量——任务 724
// 性能附录③：读路径本来就是单次批量注入，不存在逐开关同步 IPC）。

import type { SettingsView } from "../lib/settingsViewTypes";

export type LabLightKey = keyof typeof LAB_LIGHT_KEYS;

/** id → light predicate. Referenced by entry.onKeys in the layout data. */
export const LAB_LIGHT_KEYS = {
  // ── plain boolean SettingsView fields（一字段一谓词）────────────
  // tl1741 返修（20261122 用户裁定「stable 清主选项、子选项保留配置」）：
  // autopilot / experimentalSessionCollab 两主键谓词随撤开关摘除不回——
  // 宿主卡回归为无主开关卡；experimentalCascadeApproval 谓词恢复（Task 225
  // 审批回投行级开关键与功能保留，sessionCollab 卡灯=回投开即亮）。
  experimentalFullAccess: (s: SettingsView) => Boolean(s.experimentalFullAccess),
  // tl1453：experimentalDream 谓词随 dream/distill 实验退役摘除。
  // 任务 801：决策模式自动提取+固化（默认关）。
  experimentalDecisionPatterns: (s: SettingsView) => Boolean(s.experimentalDecisionPatterns),
  // tl1772：决策模式注入分层伴生开关（默认关=原全量注入逐字节一致；注入面
  // 现读 config，保存即生效）。
  experimentalDecisionPatternsLayered: (s: SettingsView) => Boolean(s.experimentalDecisionPatternsLayered),
  // 任务 1069：模型提前结束判定器续轮提醒（stalled_intent_nudge，默认关）。
  stalledIntentNudge: (s: SettingsView) => Boolean(s.stalledIntentNudge),
  // 任务 1024：composer 草稿优化（改写按钮，默认关）。
  experimentalDraftRewrite: (s: SettingsView) => Boolean(s.experimentalDraftRewrite),
  // tl1544：运行中编辑历史消息回溯重发（默认关）。
  experimentalEditResend: (s: SettingsView) => Boolean(s.experimentalEditResend),
  // tl1718：composer 工具组默认折叠（默认关——宽窗口折叠行为零变化）。
  experimentalComposerToolsFold: (s: SettingsView) => Boolean(s.experimentalComposerToolsFold),
  // tl1855：experimentalStartupSplash 谓词随撤开关摘除（遮罩恒显，件①）。
  // 任务 1070：Standard 流续跑总闸（默认关）。
  standardContinuation: (s: SettingsView) => Boolean(s.standardContinuation),
  // tl1816：experimentalSafetyCostControl 灯键随总开关退役——「安全 / 成本
  // 控制」卡灯=家族非默认键并集（三子键读数走成员行态，master 不再参与）。
  // 任务 815：cascade_approval 是 sessionCollab 卡内行级开关（Task 225 交付，
  // 甄别确认非缺口）——补灯：审批回投开 = 卡亮（tl1741 返修随卡恢复）。
  experimentalCascadeApproval: (s: SettingsView) => Boolean(s.experimentalCascadeApproval),
  experimentalSessionCollabAutoFold: (s: SettingsView) => Boolean(s.experimentalSessionCollabAutoFold),
  experimentalCompactionParallel: (s: SettingsView) => Boolean(s.experimentalCompactionParallel),
  experimentalContextBudget: (s: SettingsView) => Boolean(s.experimentalContextBudget),
  experimentalResearchBudget: (s: SettingsView) => Boolean(s.experimentalResearchBudget),
  experimentalProactiveCompact: (s: SettingsView) => Boolean(s.experimentalProactiveCompact),
  // tl1787 件⑤/A：tl1397/tl1419 ranges 主动局部压缩族灯（此前 Go 渲染表已
  // 登记而前端灯键缺位——设置页入口落地补齐）。
  experimentalRangesCompact: (s: SettingsView) => Boolean(s.experimentalRangesCompact),
  experimentalModelRangesCompact: (s: SettingsView) => Boolean(s.experimentalModelRangesCompact),
  // tl1787 续作：pre-repair 分叉后台元信息拼接灯（events idle sweep 独立
  // pass；默认关）。
  experimentalPrepairAutosplice: (s: SettingsView) => Boolean(s.experimentalPrepairAutosplice),
  experimentalColdCacheCompact: (s: SettingsView) => Boolean(s.experimentalColdCacheCompact),
  experimentalCurateContext: (s: SettingsView) => Boolean(s.experimentalCurateContext),
  experimentalReviewHint: (s: SettingsView) => Boolean(s.experimentalReviewHint),
  experimentalCacheTuning: (s: SettingsView) => Boolean(s.experimentalCacheTuning),
  experimentalCompactModel: (s: SettingsView) => Boolean(s.experimentalCompactModel),
  // 任务 815：三键补灯（半缺口收口——pane 行级开关早已交付、卡片灯漏接，
  // 开了卡不亮；家族/卡内伴生行不挂独立徽章，621 附属行口径）：
  //   - experimentalFallbackModel：modelStrategy 卡行级开关（722 点1 迁入）；
  //   - experimentalActiveTabResident：contextGovernance 卡 cacheTuning 附属行
  //     （Task 347；Go 侧早已登记 cacheTuning renderKeys 家族子键）；
  //   - experimentalBashHeavyGuard：optimisticParallel 卡成员行（575 本尊，
  //     815 全链路补卡；Go 侧同步自豁免表迁 optimisticParallel renderKeys）。
  experimentalHighSpeedModel: (s: SettingsView) => Boolean(s.experimentalHighSpeedModel),
  experimentalFallbackModel: (s: SettingsView) => Boolean(s.experimentalFallbackModel),
  experimentalBashHeavyGuard: (s: SettingsView) => Boolean(s.experimentalBashHeavyGuard),
  experimentalActiveTabResident: (s: SettingsView) => Boolean(s.experimentalActiveTabResident),
  experimentalQuickCommands: (s: SettingsView) => Boolean(s.experimentalQuickCommands),
  experimentalTraceAsState: (s: SettingsView) => Boolean(s.experimentalTraceAsState),
  // tl1817：朗读 MiMo TTS 传输层（默认关=系统 TTS 不变；灯=开关开即亮）。
  experimentalMimoTts: (s: SettingsView) => Boolean(s.experimentalMimoTts),
  experimentalOutputStyleUI: (s: SettingsView) => Boolean(s.experimentalOutputStyleUI),
  // tl1746：任务面板灯——实验开关开即亮（命令面板入口与实验室卡同源）。
  tasklistPanel: (s: SettingsView) => Boolean(s.experimentalTasklistPanel),
  // tl1746 phase 2：agent 任务列表读工具灯（同源开关，重启生效）。
  tasklistTools: (s: SettingsView) => Boolean(s.experimentalTasklistTools),
  experimentalTabCompress: (s: SettingsView) => Boolean(s.experimentalTabCompress),
  // 任务 826：左右边栏 hover 展开（300ms 防误触 + 离开 15s 延时折叠）。
  // 左右独立两键一字段一谓词，默认关=不渲染热区不挂事件（铁律 2）。
  experimentalSidebarHoverLeft: (s: SettingsView) => Boolean(s.experimentalSidebarHoverLeft),
  experimentalSidebarHoverRight: (s: SettingsView) => Boolean(s.experimentalSidebarHoverRight),
  // 任务 940：composer 权限选择器形态二选一（默认关=现按钮组）。
  experimentalApprovalSelect: (s: SettingsView) => Boolean(s.experimentalApprovalSelect),
  // 任务 959 ①：对话表格按栏宽自动换行（默认关=宽表横滚不变）。
  experimentalTableWrap: (s: SettingsView) => Boolean(s.experimentalTableWrap),
  // 任务 959 ②：composer 发送目标选择器形态二选一（默认关=三按钮组）。
  experimentalSendTargetSelect: (s: SettingsView) => Boolean(s.experimentalSendTargetSelect),
  // tl 1165：流式滚动平滑跟随（DSH ScrollFollow 同款；默认关=瞬移定位不变）。
  experimentalSmoothScrollFollow: (s: SettingsView) => Boolean(s.experimentalSmoothScrollFollow),
  // 任务 742：心跳任务后台化（默认关；开启后心跳触发不进标签栏）。
  experimentalHeartbeatBackground: (s: SettingsView) => Boolean(s.experimentalHeartbeatBackground),
  experimentalTrajectoryView: (s: SettingsView) => Boolean(s.experimentalTrajectoryView),
  experimentalTodoSidebar: (s: SettingsView) => Boolean(s.experimentalTodoSidebar),
  experimentalPromptHistoryPicker: (s: SettingsView) => Boolean(s.experimentalPromptHistoryPicker),
  experimentalSessionWall: (s: SettingsView) => Boolean(s.experimentalSessionWall),
  // tl1741：experimentalWorkflowPanel / experimentalWorkflowTemplates 谓词随撤开关摘除。
  experimentalSubagentPanel: (s: SettingsView) => Boolean(s.experimentalSubagentPanel),
  experimentalSubagentDetail: (s: SettingsView) => Boolean(s.experimentalSubagentDetail),
  experimentalSubagentPolicy: (s: SettingsView) => Boolean(s.experimentalSubagentPolicy),
  experimentalSubagentTps: (s: SettingsView) => Boolean(s.experimentalSubagentTps),
  experimentalCompletionSummary: (s: SettingsView) => Boolean(s.experimentalCompletionSummary),
  experimentalAutoLoadOlder: (s: SettingsView) => Boolean(s.experimentalAutoLoadOlder),
  experimentalSplitView: (s: SettingsView) => Boolean(s.experimentalSplitView),
  experimentalComposerDraft: (s: SettingsView) => Boolean(s.experimentalComposerDraft),
  experimentalSelectionActions: (s: SettingsView) => Boolean(s.experimentalSelectionActions),
  experimentalQuestionSearch: (s: SettingsView) => Boolean(s.experimentalQuestionSearch),
  // tl1487 四组：experimentalOpenCodeGoUsage 谓词随「不提供开关、始终打开」
  // 退役摘除（usageMonitoring 卡灯键随之清空）。
  experimentalRestartUpdate: (s: SettingsView) => Boolean(s.experimentalRestartUpdate),
  experimentalFeedback: (s: SettingsView) => Boolean(s.experimentalFeedback),
  forkNotice: (s: SettingsView) => Boolean(s.forkNotice),
  experimentalSessionMonitor: (s: SettingsView) => Boolean(s.experimentalSessionMonitor),
  experimentalPerfMonitor: (s: SettingsView) => Boolean(s.experimentalPerfMonitor),
  // tl1741：experimentalCDPDebugPort / experimentalRuntimeReuse 谓词随撤开关摘除。
  // tl1855：experimentalACPListen 谓词随行移组「本地服务」页摘除（本页不再
  // 有卡灯面；本地服务页开关行直读 SettingsView，不实验室灯）。
  experimentalLifecycleNoiseGate: (s: SettingsView) => Boolean(s.experimentalLifecycleNoiseGate),
  experimentalOrphanHandling: (s: SettingsView) => Boolean(s.experimentalOrphanHandling),
  experimentalLocalServer: (s: SettingsView) => Boolean(s.experimentalLocalServer),
  // 任务 915：键未写入（null/undefined）按面板层默认开判亮——与卡片开态
  // 渲染（?? true）同源；首载写入 true 后即按显式值判。
  experimentalToolOptimizations: (s: SettingsView) => s.experimentalToolOptimizations ?? true,
  // 任务 943：multi_edit 直注独立键——回落链与 Go 侧 MultiEditInjectionEnabled
  // 一致（键缺省跟随旧族键 experimental_tool_optimizations，族键也缺省按面板
  // 层默认开）：存量族键开的用户灯不灭，拆分前后显示不跳变。
  experimentalMultiEditInjection: (s: SettingsView) => s.experimentalMultiEditInjection ?? (s.experimentalToolOptimizations ?? true),
  // 任务 979：能力组披露+session_hub 聚合件+目录组归属（953/954/955 共用一键，
  // 默认关；开了卡亮——工具优化聚合页成员行）。
  experimentalCapabilityGroups: (s: SettingsView) => Boolean(s.experimentalCapabilityGroups),
  collabGuidanceMerge: (s: SettingsView) => Boolean(s.collabGuidanceMerge),
  // ── derived / non-boolean reads（判亮规则收拢在谓词里）──────────
  /** sandbox.optimistic_write（嵌套字段）。 */
  optimisticWrite: (s: SettingsView) => Boolean(s.sandbox?.optimisticWrite),
  /** 消息合并灯：收件箱归并三态 ≠ off（task 221）。 */
  collabInboxMergeOn: (s: SettingsView) => (s.collabInboxMerge || "off") !== "off",
  /** 回答风格灯：开关开 或 已配置任一风格（task 385a）。 */
  outputStyleActive: (s: SettingsView) => Boolean(s.experimentalOutputStyleUI) || (s.outputStyle ?? "") !== "",
  /** 标签权限指示灯：三档非默认档（徽章）即亮（task 651）。 */
  tabModeTintNonDefault: (s: SettingsView) => (s.tabPermissionIndicator ?? "badge") !== "badge",
  /** 会话存储灯半：存储模式非 v3_only（task 155）。 */
  sessionStorageNonDefault: (s: SettingsView) => (s.sessionStorage ?? "v3_only") !== "v3_only",
  /** 会话存储灯半：事件日志轮转非 off（task 333）。 */
  eventsRotationNonDefault: (s: SettingsView) => (s.eventsAutoRotation ?? "manual") !== "off",
  /** 数据目录灯：实验开关开（向导入口可见）即亮（task 846）。 */
  homePointer: (s: SettingsView) => Boolean(s.experimentalHomePointer),
  /** tl-1174 冷压缩灯：实验开关开即亮（空闲 sweep 读活开关，免重启）。 */
  experimentalJsonlZstd: (s: SettingsView) => Boolean(s.experimentalJsonlZstd),
  /** tl1193b 索引化灯：实验开关开即亮（boot 快照消费，重启生效）。 */
  experimentalPinnedIndex: (s: SettingsView) => Boolean(s.experimentalPinnedIndex),
  /** tl1733 注入瘦身灯：实验开关开即亮（boot 快照消费，重启生效）。 */
  experimentalMemoryIndexSlim: (s: SettingsView) => Boolean(s.experimentalMemoryIndexSlim),
  /** tl1835 激活确认弹窗灯：开关开即亮（保存即生效免重启）。 */
  goalBudgetConfirm: (s: SettingsView) => Boolean(s.goalBudgetConfirm),
  /** tl1835 默认预算灯：非默认 ≠2M 即亮（未配置 0 = tl1312 默认 2M 语义，
   *  手写显式 2000000 与缺省等价，同样不亮）。 */
  goalTokenBudgetM: (s: SettingsView) => {
    const tokens = s.goalTokenBudget ?? 0;
    return tokens > 0 && tokens !== 2_000_000;
  },
} as const;

/** The validation whitelist: every id a layout document may reference. */
export const LAB_LIGHT_KEY_IDS: ReadonlySet<string> = new Set(Object.keys(LAB_LIGHT_KEYS));
