// 任务 722/724 — 实验室布局内置默认数据（yaml 化第一版定义的编译期镜像）。
//
// 双角色：
//  ① 安全网——lab-layout.yaml 缺失或损坏时回退到这份数据（与 yaml 内容
//     同构同值，回退后界面与正常态完全一致，不白屏）；
//  ② 编译期门禁——成员 id 用 TierFeatureId 字面量类型、组 key 用
//     LabGroupKey 字面量、labelKey 用 DictKey 字面量，写错是编译错不是运行时。
//
// 内容 = 现状全量设置分组 + 任务 722 六点调整 + 727 登记 + 任务 742：
//   点1 备用模型行迁「提效-模型策略」卡（行级迁移在 SettingsPanel，本文件
//       只登记卡片结构）；
//   点2 modelStrategy 成员去掉 modelCapabilityFilter（已退役徽章不再上 rail；
//       只读展示行留在卡内）；
//   点3 sessionCollabAutoFold 由提效组独立入口并入 sessionCollab 卡成员；
//   点5 compactModel 自 contextGovernance 并入 safetyCostControl 卡成员；
//   点6 messageMerge 并入 safetyCostControl；safetyCostControl 整卡自
//       automation 迁 efficiency，排 contextGovernance 之后；
//   727 heartbeatRotation 登记为 safetyCostControl 成员（桥接
//       heartbeat-rotation.json，不参与卡片灯——默认开，参与会让卡常亮）；
//   742 tabCompress + tabModeTint 合并为「标签页管理」单卡（条目级合并，
//       两键语义/setter 不变，行级徽章保留在 SettingsPanel）；新增
//       heartbeatBackground（automation 独立卡，默认关，可选）。
//   775 参数迁移基建+首批迁移（设计《实验室布局可调设计》§4.1/4.2）：
//       存储组登记 idleReleaseMinutes / goMemLimit 两张 kind:param 参数卡
//       （后台会话闲置释放 308-O4 + Go 软内存上限 308-O3），自跨会话协作卡
//       硬编码行迁出——数据驱动渲染，配置键/setter 零变化。
//   tl1286 goMemLimit 卡退役换新：软内存上限（308-O3，低设即 GC 满跑）替换
//       为 GC 策略旋钮 gcPercent 卡（debug.SetGCPercent；0=跟随默认等效
//       100），id/键/setter 同步换（goMemLimitMB→gcPercent）。
//   961 条目级收编三处（742/782 合并卡先例，配置键零变化）：
//       automation 组 dream+decisionPatterns+heartbeatBackground 三散条
//       并「智能自动化」卡（smartAutomation）；efficiency 组 quickCommands+
//       traceAsState+outputStyle 三散条并「交互与呈现」卡
//       （interactionPresentation）；ui 组 renderArtifact 并入「视图布局」
//       （viewLayout）卡成员行。
//   tl1193b 新增「记忆与上下文」组（实验室第 8 活跃组）：pinnedIndex 卡
//       （plan E pinned 常驻层索引化，未稳定档，默认关，boot 快照重启生效）。
//   tl1256 调序：「记忆与上下文」组移基础设施组之后（原 automation 后
//       efficiency 前，用户 20261029 令；yaml 同步移动）。
//   tl1816 五子项①：pinnedIndex 卡自「记忆与上下文」组移入「安全/成本控制」
//       卡成员行（tl1772 memoryIndexSlim 同款三件套）——组内仅此一卡，该组
//       退役（组键保留词表）；档位与键不动，只移组。
//   tl1309 卡②：可观测性组 monitoring 散卡 + eventsRotation（自存储组
//       sessionStore 卡迁出）+ trajectoryView（自界面组 viewLayout 卡迁出）
//       三成员并「运行可观测」卡（runtimeObservability，容器档=成员最高档
//       推荐；配置键/setter/徽章零变化）。
//   tl2039（20261205 用户 8 截图逐条指派·纯 UI 布局与徽章批，yaml 同步）：
//       contextGovernance 卡补 reasoningOnlyContinuation 成员行（图5→推荐）；
//       safetyCostControl 卡头部补 autonomousIdleTerminate/loopStreakNote/
//       eventWaitRecheck 三成员行（图6 三条→推荐）；pinnedIndex 可选→推荐
//       （图8，Go 渲染表同步翻）。全部新成员不进 onKeys（卡灯口径不变）；
//       铁律=不改任何默认值/行为，徽章只改等级。

import type { DictKey } from "../locales/en";
import type { LabTier, TierFeatureId } from "../lib/experimentTiers";
import type { LabLightKey } from "./labLightKeys";
import type { LabParamInput } from "./labLayoutTypes";
import type { LabParamFieldId } from "./labParamFields";
import type { LabGroupKey, LabLayoutData } from "./labLayoutTypes";

/** Compile-checked shape of the default data: group keys, labelKeys, light
 * key refs and member ids are literal-typed — a typo here is a tsc error,
 * not a silent runtime fallback. Structurally assignable to LabLayoutData.
 * 任务 775：参数卡字段 id 用注册表键字面量（LabParamFieldId）、形态用
 * LabParamInput——default 与注册表漂移是编译错。 */
interface StrictLabLayoutEntry {
  id: string;
  labelKey: DictKey;
  /** tl2069 — 搜索别名（DictKey 字面量门禁；写错是编译错）。 */
  searchKeys?: DictKey[];
  kind?: "param" | "action";
  tier?: LabTier;
  onKeys: LabLightKey[];
  /** tl1741r2 尾项：无主开关常开卡标记（缺省 false；见 labLayoutTypes）。 */
  alwaysOn?: boolean;
  members?: Array<{ id: TierFeatureId; labelKey: DictKey; tier: LabTier }>;
  fields?: Array<{ id: LabParamFieldId; input: LabParamInput }>;
}

interface StrictLabLayout {
  version: 1;
  groups: Array<{ key: LabGroupKey; labelKey: DictKey; entries: StrictLabLayoutEntry[] }>;
}

export const LAB_LAYOUT_DEFAULT: StrictLabLayout = {
  version: 1,
  groups: [
    {
      key: "automation",
      labelKey: "settings.labGroup.automation",
      entries: [
        // tl1741 返修（20261122 用户裁定「stable 清主选项、子选项保留配置」）：
        // autopilot / sessionCollab 两卡回归 rail，主开关行不回归（主键已退役，
        // deprecated 清单承接手写残留）；fullAccess 保留（外部目录访问控制有
        // 真实需求）。
        // autopilot：无主开关卡——pane 子项（ask_timeout 族/authorize_* 授权族/
        // askRoundLimit/preapprove 子块）在硬编码分支，键/setter 零变化；
        // max_runtime/approval_grace 护栏键保留 config 手写。
        {
          id: "autopilot",
          labelKey: "settings.autopilot",
          // tl2069：pane 子项（ask 超时族/ask 续跑/高风险授权/ask 轮次上限/
          // 管控路径预批）入设置搜索索引（别名不渲染）。
          searchKeys: [
            "settings.autopilotAskTimeout",
            "settings.autopilotAskWaitSeconds",
            "settings.autopilotAskAutoContinue",
            "settings.highRiskAuthorize",
            "settings.authorizeOutboundSend",
            "settings.authorizeDataMigrationDelete",
            "settings.authorizeDestructiveChange",
            "settings.authorizeNewTechRoute",
            "settings.authorizePaidQuotaAlloc",
            "settings.experimentalAskRoundLimit",
            "settings.askRoundLimit",
            "settings.preapproveManagedPaths",
            "settings.preapproveManagedPaths.skills",
            "settings.preapproveManagedPaths.hooks",
            "settings.preapproveManagedPaths.sessionStores",
            "settings.preapproveManagedPaths.bashEscape",
          ],
          tier: "stable",
          onKeys: [],
          alwaysOn: true,
        },
        // sessionCollab：无主开关卡——卡灯=审批回投开（815 补灯口径延续）；
        // 卡内 autoFold 成员行与 pane 子项恢复（722 点3）。
        {
          id: "sessionCollab",
          labelKey: "settings.sessionCollab",
          // tl2069：卡内 pane 硬编码行全量入搜索索引——「级联审批」（20261207
          // 用户报障：设置搜索无结果）在此，卡内行键零豁免（tl2069 测试⑥
          // 全量闭包守护）。
          searchKeys: [
            "settings.sessionCollab.hopLimit",
            "settings.sessionCollabBackground",
            "settings.sessionCollabGates",
            "settings.sessionCollabGates.allowDelete",
            "settings.sessionCollabGates.allowRequireReply",
            "settings.sessionCollabGates.allowReadTail",
            "settings.sessionCollabGates.allowCreate",
            "settings.sessionCollabGates.allowSteer",
            "settings.sessionCollabReplyNudge",
            "settings.sessionCollabDailySendLimit",
            "settings.sessionCollabMailDefaults",
            "settings.sessionCollabMailIdempotent",
            "settings.sessionCollabMailReceipt",
            "settings.sessionCollabDefaultDelivery",
            "settings.collabInbox",
            "settings.cascadeApproval",
            "settings.sessionCollabRoster",
            "settings.sessionCollabRosterRows",
          ],
          tier: "stable",
          onKeys: ["experimentalCascadeApproval"],
          members: [
            // 案C/tl1265 级升档（2026-11-27 拍板 A1）：可选→推荐，默认关语义不变。
            { id: "sessionCollabAutoFold", labelKey: "settings.sessionCollabAutoFold", tier: "recommended" },
          ],
          alwaysOn: true,
        },

        { id: "fullAccess", labelKey: "settings.fullAccess", tier: "stable", onKeys: ["experimentalFullAccess"] },
        {
          // 任务 961：智能自动化（合并卡，742/782 条目级合并先例）——
          // 梦境整理 + 决策模式提取 + 心跳任务后台化三散条并卡。容器档 =
          // 成员最高档（全可选 → 可选）；卡内三行各读各的键、各写各的
          // setter，配置键零变化，已存偏好零迁移。任务 1069：stalledIntentNudge
          // （模型提前结束判定器续轮提醒）作为第四成员行入卡——tl1569 第4轮
          // 随出表删除（见 members 尾注）。
          id: "smartAutomation",
          labelKey: "settings.smartAutomation",
          // tl2069b：后台唤醒空闲会话续轮行 + 决策模式组四子行（决策模式成员
          // 行本身已可搜，四子行补收录）。
          searchKeys: [
            "settings.backgroundJobWakeIdleSession",
            "settings.decisionPatternsCreateTask",
            "settings.decisionPatternsThreshold",
            "settings.decisionPatternsFilePath",
            "settings.decisionPatternsAutoApprove",
          ],
          tier: "optional",
          // 任务 1070：补第四行「Standard 流续跑总闸」（默认关）。
          // tl1453：experimentalDream 随 dream/distill 实验退役，onKeys/成员摘除。
          // tl1772：卡灯曾加分层伴生开关；tl1772r2：分层行移出本卡，灯键随迁
          // （灯=家族任一非默认口径不变，注入面现读 config，保存即生效）。
          onKeys: ["experimentalDecisionPatterns", "experimentalHeartbeatBackground", "stalledIntentNudge", "standardContinuation"],
          members: [
            // 任务 801→961：决策模式自动提取+固化——压缩触发提取裁决轮次
            // 写记忆，心跳定期整合固化 decision-patterns.md。默认关=零行为。
            { id: "decisionPatterns", labelKey: "settings.decisionPatterns", tier: "optional" },
            // tl1772r2：decisionPatternsLayered 成员行移出本卡——迁「安全/成本
            // 控制」卡（键/档位不动，只移组；tl1772 memoryIndexSlim 同款）。
            // 任务 742→961：心跳任务后台化——开启后心跳触发不进标签栏（264
            // detached 语义，提交成功后 park）。默认关=现状一致。
            // tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐。
            { id: "heartbeatBackground", labelKey: "settings.heartbeatBackground", tier: "recommended" },
            // tl1569 第4轮（2026-12-11 拍板）：stalledIntentNudge/standardContinuation
            // 两成员行随出表删除（[agent] 正式键恒开摘实验徽章；开关行仍在
            // pane，不再入成员位与实验室搜索；onKeys 灯键保留口径不变）。
          ],
        },
      ],
    },
    {
      key: "efficiency",
      labelKey: "settings.labGroup.efficiency",
      entries: [
        {
          id: "contextGovernance",
          labelKey: "settings.contextGovernance",
          // tl2069：卡内顶层附属开关行（只读轮次预算/细粒度注记/提示层/
          // 活跃会话驻留/重 bash 守护）入设置搜索索引（别名不渲染）。
          // tl2069b：压缩族子行+冷缓存压缩族（冷却分钟/拒绝冷却/折叠阈值/
          // 冷缓存压缩本体+两子行/缓存调优四子行——各自主行已为成员可搜，
          // 子行按调研清单 §2 补收录）。
          searchKeys: [
            "settings.researchBudget",
            "settings.curateContext",
            "settings.reviewHint",
            "settings.activeTabResident",
            "settings.bashHeavyGuard",
            "settings.proactiveCompact.cooldown",
            "settings.rangesVetoCooldown",
            "settings.rangesFoldThreshold",
            "settings.coldCacheCompact",
            "settings.coldCacheCompact.minBytes",
            "settings.coldCacheCompact.idleHours",
            "settings.cacheTuning.tabs",
            "settings.cacheTuning.body",
            "settings.cacheTuning.markdown",
            "settings.cacheTuning.dagCache",
          ],
          // 任务 815：active_tab_resident 补灯（Task 347 附属行，Go 侧
          // cacheTuning renderKeys 家族已含，前端灯漏接）。
          // tl1309：optimisticParallel 散条并入本卡（任务书①）——两键随迁
          // 入灯（optimistic_write + bash_heavy_guard 575 家族伴生）；pane
          // 三行（乐观并行主行 + 重 bash 守护 + 推理-only 续跑）迁卡尾，
          // 配置键/setter 零变化。容器档 = 成员最高档（推荐，与并入前一致）。
          onKeys: [
            "experimentalCompactionParallel",
            "experimentalContextBudget",
            "experimentalResearchBudget",
            "experimentalProactiveCompact",
            // tl1787 件⑤/A：tl1397/tl1419 ranges 主动局部压缩族灯。
            "experimentalRangesCompact",
            "experimentalModelRangesCompact",
            "experimentalColdCacheCompact",
            "experimentalCurateContext",
            "experimentalReviewHint",
            "experimentalCacheTuning",
            "experimentalActiveTabResident",
            "optimisticWrite",
            "experimentalBashHeavyGuard",
          ],
          members: [
            { id: "compactionParallel", labelKey: "settings.compactionParallel", tier: "optional" },
            { id: "budgetControl", labelKey: "settings.contextBudget", tier: "recommended" },
            { id: "compressOpt", labelKey: "settings.proactiveCompact", tier: "recommended" },
            // tl1787 件⑤/A：tl1397/tl1419 ranges 主动局部压缩两行（此前 Go
            // 渲染表已登记、前端无处挂——设置页入口落地）。
            // 20261206（包141 随件）：rangesCompact 升推荐（用户拍板，yaml≡default
            // 双登记同步翻，562 卡灯一致性门照守；modelRangesCompact 不动）。
            { id: "rangesCompact", labelKey: "settings.rangesCompact", tier: "recommended" },
            { id: "modelRangesCompact", labelKey: "settings.modelRangesCompact", tier: "unstable" },
            { id: "cacheTuning", labelKey: "settings.cacheTuning", tier: "optional" },
            // tl1309：乐观并行（原独立卡，推荐档，并入本卡尾部；pane 内
            // bash_heavy_guard / reasoning_only_continuation 为其家族伴生行，
            // 不挂独立徽章——621 附属行口径）。
            { id: "optimisticParallel", labelKey: "settings.optimisticParallel", tier: "recommended" },
            // tl2039（图5→推荐）：仅思考无正文续写（tl-1166 reasoning-only
            // 终局修复，默认开 nil=ON）——pane 卡尾家族伴生行转正为成员行
            // （键 experimental_reasoning_only_continuation 与 setter 零变化；
            // Go 渲染表无条目，562 ③ feOnly 豁免）。推荐档，徽章只改等级。
            { id: "reasoningOnlyContinuation", labelKey: "settings.reasoningOnlyContinuation", tier: "recommended" },
          ],
        },
        {
          // 任务 722 点6：整卡自 automation 迁入 efficiency（「安全 / 成本控制」
          // 本质是提效/成本域，且消息合并、压缩模型并入后语义更纯粹）。
          id: "safetyCostControl",
          labelKey: "settings.safetyCostControl",
          // tl2069b：引导「合并下条」按钮行 + 哨兵穿透封堵行（「哨兵」查询
          // 此前无命中，登记后落本卡——调研清单 #28/#29）。
          searchKeys: ["settings.collabGuidanceMerge", "settings.sentinelPenetrationGuard"],
          tier: "retired",
          // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：主键退役随动
          // 挂已退役档（tl1816 总开关已移、子键写实恒开；卡徽章由成员聚合面
          // 承载推荐档，UI 不变；724 双源同步）。
          onKeys: [
            // tl1816：experimentalSafetyCostControl 灯键随总开关退役出族
            //（722 点5/点6 并入成员的键仍是灯=家族任一非默认口径）。
            // 任务 722 点5/点6：并入成员的键跟随迁卡（灯=家族任一非默认）。
            // tl2002: experimentalCompactModel 灯键随开关退役出灯键族。
            "collabInboxMergeOn",
            "collabGuidanceMerge",
            // tl1772：memoryIndexSlim 并卡，灯键随迁（口径不变）。
            // tl1772r2：decisionPatternsLayered 行迁入，灯键随迁（口径不变）。
            "experimentalMemoryIndexSlim",
            "experimentalDecisionPatternsLayered",
            // tl1816：pinnedIndex 并卡，灯键随迁（口径不变）。
            "experimentalPinnedIndex",
            // tl1835：goalBudgetConfirm 灯键随行加入（默认关，开=卡亮）；
            // goalTokenBudgetM 非布尔走成员行态，非默认 ≠2M 即亮（谓词见
            // labLightKeys）。
            "goalBudgetConfirm",
            "goalTokenBudgetM",
          ],
          members: [
            // tl2039（图6 三条→推荐）：心跳空转自终止 / 循环中性继续注记 /
            // 等待返回前复查——任务 517 键级合并进本卡的三个安全行为子开关
            // （pane 顶部三行）转正为成员行。推荐档，各键各 setter 零变化；
            // 默认关语义逐字节不变（档位只表达成熟度，hint 内「默认关闭」保持
            // 默认关闭）；Go 渲染表无条目（562 ③ feOnly 豁免）。不进 onKeys
            // ——卡灯口径不变。
            { id: "autonomousIdleTerminate", labelKey: "settings.autonomousIdleTerminate", tier: "recommended" },
            { id: "loopStreakNote", labelKey: "settings.loopStreakNote", tier: "recommended" },
            { id: "eventWaitRecheck", labelKey: "settings.eventWaitRecheck", tier: "recommended" },
            // tl2002：compactModel 成员行随开关退役（冷压缩模型=模型偏好恒显项，
            // 见 SettingsPanel；experimental_compact_model 键 retired 出灯键族）。
            // 任务 722 点6：消息合并归安全/成本控制。
            { id: "messageMerge", labelKey: "settings.messageMerge", tier: "recommended" },
            // 任务 727：心跳会话轮换（桥接 heartbeat-rotation.json enabled；
            // 默认开故不参与卡片灯，见上）。
            { id: "heartbeatRotation", labelKey: "settings.heartbeatRotation", tier: "optional" },
            // tl1772（原 tl1733 独立卡移组）：记忆注入瘦身——安全/成本控制卡
            // 成员行（895 sentinel 追加行先例）。档位与键不动：可选档，
            // experimental_memory_index_slim。默认关=默认瘦身注入管线（短行+
            // 零召回裁条带数据成熟期门槛+20K 字符预算，裁剪不落 IndexFrom 本
            // 体）；开启=应急旁路——背景索引段整体停注仅留 pinned，按需层
            // （memory search/read）不受影响。boot 快照消费（pinnedIndex 先
            // 例），重启生效。
            { id: "memoryIndexSlim", labelKey: "settings.memoryIndexSlim", tier: "optional" },
            // tl1772r2（原 smartAutomation 卡成员行移组）：决策模式注入分层——
            // 安全/成本控制卡成员行（用户拍板归组；与上行「记忆注入瘦身」是
            // 两个不同开关：本行只动 autopilot 注入的决策模式段，不动背景记忆
            // 索引段）。可选档，experimental_decision_patterns_layered 键不动。
            // 两态语义：默认关=全量注入固化文件（12.8KB）逐字节一致/回退路径；
            // 开=索引行常驻（每条 DP 一行「编号 场景关键词→决策一句话」，18 条
            // ≈1.6KB，整块 ≈2.2KB 省 83%）+ 处理裁决类/用户纠正类消息先读对应
            // DP 全文的硬指令；解析不出索引行时静默回退全文形态。注入面现读
            // config，保存即生效。
            { id: "decisionPatternsLayered", labelKey: "settings.decisionPatternsLayered", tier: "optional" },
            // tl1816（原「记忆与上下文」组独立卡移组，tl1772 memoryIndexSlim
            // 同款三件套）：置顶记忆索引化——安全/成本控制卡成员行（用户拍板
            // 归组）。档位与键不动：可选档，experimental_pinned_index。
            // tl1193b：pinned 常驻层索引化（plan E）。默认关=常驻层 body 全量
            // 注入与引入前逐字节一致（铁律 2）；开启后常驻层一行一条索引，
            // body 转按需召回。boot 快照消费（capabilityGroups 先例），重启生效。
            // tl2039（图8→推荐）：可选→推荐（Go 渲染表同步翻
            // LabTierRecommended，562 双侧一致门禁）；默认关不变。
            { id: "pinnedIndex", labelKey: "settings.pinnedIndex", tier: "recommended" },
            // tl1835：goalMode 激活确认弹窗（用户 20261127 指定归属本卡）——
            // 开=激活 goalMode 先弹窗展示预算可调整再确认，取消=不激活；关
            // （默认）=激活直通现状。可选档，保存即生效免重启。
            { id: "goalBudgetConfirm", labelKey: "settings.goalBudgetConfirm", tier: "optional" },
            // tl1835：goalMode 默认预算（M 兆 token；弹窗预填值+心跳循环的
            // tl1312 上限来源）。UI 按 M 显示换算，键保持裸 token 语义向后兼
            // 容；未配置=tl1312 默认 2M。非开关数值行（idleReleaseMinutes 先例）。
            { id: "goalTokenBudgetM", labelKey: "settings.goalTokenBudgetM", tier: "optional" },
          ],
        },
        {
          // 任务 722 点2：成员表去掉 modelCapabilityFilter——「已退役」徽章
          // 不再出现在模型策略卡（只读展示行仍在卡内，无徽章）。
          id: "modelStrategy",
          labelKey: "settings.modelStrategy",
          // tl2069b：备用模型行（722 点1 迁入行，行键 labLabel 形态
          // fallbackModelSwitch 未入布局——调研清单 #30）。
          searchKeys: ["settings.fallbackModelSwitch"],
          // 任务 815：fallback_model 补灯（722 点1 迁入的行级开关）。
          onKeys: ["experimentalHighSpeedModel", "experimentalFallbackModel"],
          members: [
            { id: "highSpeedModel", labelKey: "settings.highSpeedModel", tier: "optional" },
          ],
        },
        {
          // 任务 961：交互与呈现（合并卡，742/782 条目级合并先例）——
          // 快捷指令 + 轨迹状态 + 回答风格三散条并卡。容器档 = 成员最高档
          // （快捷指令推荐 → 推荐）；卡内三行各读各的键、各写各的 setter，
          // 配置键零变化，已存偏好零迁移。
          id: "interactionPresentation",
          labelKey: "settings.interactionPresentation",
          tier: "recommended",
          onKeys: ["experimentalQuickCommands", "experimentalTraceAsState", "experimentalMimoTts", "experimentalOutputStyleUI", "outputStyleActive"],
          members: [
            // 快捷指令（原 efficiency 独立卡，推荐档，961 并卡）。
            { id: "quickCommands", labelKey: "settings.quickCommands", tier: "recommended" },
            // tl1569 第4轮（2026-12-11 拍板）：traceAsState 成员行随出表删除
            // （[agent] 正式键恒开摘实验徽章；开关行仍在 pane，onKeys 保留）。
            // tl1817：朗读 MiMo TTS 传输层（可选档，默认关=系统 TTS 零回退；
            // 配 key + 开开关才走 MiMo，失败自动降级回系统链）。
            { id: "mimoTts", labelKey: "settings.mimoTts", tier: "optional" },
            // 回答风格（原 efficiency 独立卡；灯=门控开或已选非默认风格，
            // 961 并卡）。tl1487 一组②：可选→推荐（用户 20261107 八组清单；
            // 容器档仍=成员最高档推荐）。
            { id: "outputStyle", labelKey: "settings.outputStyle", tier: "recommended" },
          ],
        },
        // tl1741 返修：collabHub 卡回归（无主开关行——协作中心入口常显，主键
        // experimental_collab_hub 已退役；LAB_FEATURE_DEPS 依赖不回归）。pane
        // 为常开展示行（glmPlanUsage 无开关展示行先例）。
        { id: "collabHub", labelKey: "settings.collabHub", tier: "stable", onKeys: [], alwaysOn: true },
        // tl1772：memoryIndexSlim 独立卡移出本组——并入上方「安全/成本控制」
        // 卡成员行（档位与键不动，只移组；tl1733 原条目随之退役）。
        // 并集解（20261124 补滚冲突）：alwaysOn 标记=tl1741r2 尾项去置灰保留。
      ],
    },
    {
      key: "ui",
      labelKey: "settings.labGroup.ui",
      entries: [
        // tl1855：startupLoading 卡随撤开关整体退役（用户 20261127 实验室
        // 清理令件①）——「启动与加载」页内仅启动遮罩一项（卡头+成员行），
        // 整卡移除；遮罩恒显，splash 不再读任何开关。
        // 任务 742：标签页管理（合并卡）。灯 = 自适应压缩开 或 权限指示离
        // 默认档；卡徽章可选。卡内两行各自读自己的键、写自己的 setter
        // （条目级合并，561/722 先例——配置键零变化，已存偏好零迁移）。
        // tl 1125：标签页管理合并卡升「推荐」（用户 2026-10-24 指令，与视图
        // 布局一并；配置键/默认值/卡内成员档位零变化，只动容器徽章档）。
        // tl1309 卡④：todoSidebar（侧栏增强）散条并入本卡成员行——侧栏标签
        // 显隐墙与标签栏压缩/权限指示同属标签页管理面（任务书④按先例归卡）；
        // 灯键随迁。容器档 仍推荐。
        {
          id: "tabManagement",
          labelKey: "settings.tabManagement",
          // tl2069b：742 合并卡后行键未入布局的三行（自适应压缩/权限指示/
          // 侧栏标签显示——各自主开关成员 todoSidebar 已可搜，行键补收录）。
          searchKeys: [
            "settings.tabCompress",
            "settings.tabModeTint",
            "settings.dockTabVisibility",
          ],
          tier: "recommended",
          onKeys: ["experimentalTabCompress", "tabModeTintNonDefault", "experimentalTodoSidebar"],
          members: [
            { id: "todoSidebar", labelKey: "settings.todoSidebar", tier: "recommended" },
          ],
        },
        // 任务 782：视图布局（合并卡，742 先例）——分栏 + 轨迹视图。容器档
        // =成员最高档（可选）；卡内两行各读各键各写各 setter，配置键零变化。
        // 任务 826：左右边栏 hover 展开两行入卡（左右独立两键两行，默认关；
        // 300ms 防误触 + 离开 15s 延时折叠，只回收 hover 自动展开的）。
        // 任务 940：composer 权限选择器形态二选一行入卡（默认关=现按钮组，
        // 开=zcode 同款下拉框省空间）。
        // 任务 959 ①：对话表格按栏宽自动换行入卡为成员行（940 先例，默认
        // 关=宽表横滚布局不变）。
        {
          id: "viewLayout",
          labelKey: "settings.viewLayout",
          // tl 1125：视图布局合并卡升「推荐」（与标签页管理一并，同指令）。
          tier: "recommended",
          // tl1309 卡②：trajectoryView（轨迹观测）迁出本卡成员表（入可观测
          // 性组「运行可观测」卡，704 定位即「可观测性视图」）；灯键随迁出。
          // tl1718：composerToolsFold（工具组默认折叠）键与成员行入卡
          // （940/959「版面占用形态」先例；与 yaml 同构同值）。
          onKeys: ["experimentalSplitView", "experimentalSidebarHoverLeft", "experimentalSidebarHoverRight", "experimentalApprovalSelect", "experimentalTableWrap", "experimentalSendTargetSelect", "experimentalSmoothScrollFollow", "experimentalDraftRewrite", "experimentalEditResend", "experimentalComposerToolsFold"],
          members: [
            // tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐。
            { id: "splitView", labelKey: "settings.splitView", tier: "recommended" },
            // tl1487 二组②：以下四行可选→推荐（用户 20261107 八组清单；
            // todoSidebar 已是推荐，无动作）。
            { id: "sidebarHoverLeft", labelKey: "settings.sidebarHoverLeft", tier: "recommended" },
            { id: "sidebarHoverRight", labelKey: "settings.sidebarHoverRight", tier: "recommended" },
            { id: "approvalSelect", labelKey: "settings.approvalSelect", tier: "recommended" },
            // 任务 959 ①：对话表格按栏宽自动换行（默认关=宽表横滚不变）。
            { id: "tableWrap", labelKey: "settings.tableWrap", tier: "recommended" },
            // 任务 959 ②：发送目标选择器形态二选一（默认关=三按钮组）。
            // tl1487 二组③：开启态下拉框位置改分栏下方（渲染面 Composer）。
            { id: "sendTargetSelect", labelKey: "settings.sendTargetSelect", tier: "optional" },
            // tl 1165：流式滚动平滑跟随（DSH ScrollFollow 同款四条防线；默认
            // 关=瞬移定位逐字节不变）。tl1487 二组④：可选→推荐。
            { id: "smoothScrollFollow", labelKey: "settings.smoothScrollFollow", tier: "recommended" },
            // 任务 1024：composer 草稿优化（默认关=改写按钮不出现、布局零变化）。
            // tl1487 二组④：可选→推荐。
            { id: "draftRewrite", labelKey: "settings.draftRewrite", tier: "recommended" },
            // tl1544：运行中编辑历史消息回溯重发（默认关=运行中编辑入口维持
            // 拒绝现状；回合后 rewind 链零变化）。
            // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：可选→推荐
            // （11-24 采样点确证开启 17 天 ≥14，三面零报障）。
            { id: "editResend", labelKey: "settings.editResend", tier: "recommended" },
            // tl1718：工具组默认折叠——宽窗口同样保持折叠为单图标，工具全集
            // 在既有「⋯ 工具」二级菜单查看（复用窄宽折叠形态与入口，菜单本体
            // 零改动）。默认关=折叠仍只由宽度驱动（铁律 2）；保存即换态免重启。
            { id: "composerToolsFold", labelKey: "settings.composerToolsFold", tier: "recommended" },
          ],
        },
        // tl1309 卡④：会话与任务面板（合并卡，742/782/961 条目级合并先例）——
        // 会话图墙 + 工作流面板 + 任务完成摘要三散条并卡：三者同为「运行状态/
        // 产出的可视化面板面」（任务书④按先例归卡）。容器档 = 成员最高档
        // （图墙推荐 → 推荐）；配置键零变化。
        {
          id: "sessionTaskPanels",
          labelKey: "settings.sessionTaskPanels",
          // tl2069b：工作流模板附属展示行（labLabel 行但 id/key 均未登记成
          // 成员——调研清单 #19）。
          searchKeys: ["settings.workflowTemplates"],
          tier: "recommended",
          // tl1741 返修：workflowPanel 成员行回归为无开关展示行——面板/模板
          // 常显（主键+家族子键 workflowTemplates 已退役）。
          // tl2053 B3：experimentalSessionWall 灯键随撤开关退役（图墙恒开）。
          onKeys: ["experimentalCompletionSummary"],
          members: [
            // tl2053 B3：sessionWall 成员行随撤开关退役（图墙恒开；档位注册表
            // 标注保留=图墙 pick 徽章面）。
            // 任务 686：工作流可视化面板（palette 入口开 DAG 流程图）。tl1741
            // 返修：稳定档无主开关——成员行保留档位展示（tl1487 二组⑤稳定档），
            // 面板/模板常开；workflowTemplates 为 pane 附属展示行。
            { id: "workflowPanel", labelKey: "settings.workflowPanel", tier: "stable" },
            // 任务 782 验收⑤曾钉「保持独立」——tl1309 分析结论按面板面归卡。
            { id: "completionSummary", labelKey: "settings.completionSummary", tier: "recommended" },
          ],
        },
        // 任务 782：检索与历史（合并卡）——历史提问选择器 + 搜索历史提问 +
        // 自动加载更早消息。容器档 =成员最高档（推荐）。
        {
          id: "searchHistory",
          labelKey: "settings.searchHistory",
          tier: "recommended",
          onKeys: ["experimentalPromptHistoryPicker", "experimentalQuestionSearch", "experimentalAutoLoadOlder"],
          members: [
            { id: "promptHistoryPicker", labelKey: "settings.promptHistoryPicker", tier: "recommended" },
            { id: "questionSearch", labelKey: "settings.questionSearch", tier: "recommended" },
            // tl1487 二组⑥：自动加载可选→推荐（用户 20261107 八组清单）。
            { id: "autoLoadOlder", labelKey: "settings.autoLoadOlder", tier: "recommended" },
          ],
        },
        // tl1309 卡④：sessionWall/workflowPanel/completionSummary 三散条迁出——
        // 并入上方「会话与任务面板」合并卡（sessionTaskPanels）。
        // tl2053 B1（用户图4）：subagentSuite 页整页移除——3 开关恒开（任务
        // 面板/详情视图/进度吞吐），旧配置值忽略（deprecated 清单承接）。
        // tl1309 卡④：completionSummary 散条迁出——并入「会话与任务面板」卡。
        // 任务 782：输入与选区（合并卡）——草稿持久化 + 选区快捷操作。容器
        // 档 =成员最高档。tl1487 三组②：两成员可选→推荐，容器随之升推荐。
        // tl2053 B2：本页整页移除（用户图6「所有选项常开」）——条目随 B2
        // commit 摘除。
        {
        // tl2053 B2（用户图6）：inputSelection 页整页移除——草稿持久化/选区
        // 快捷操作恒开（存储异常降级保底保留），旧配置值忽略。
          id: "updateFeedback",
          labelKey: "settings.updateFeedback",
          // tl2069b：卡内 pane 硬编码行入搜索索引（fork 首启提示/暂存目录/
          // 自主更新族/提示音族/意见箱触达策略；feedbackOpen 不登记——与
          // sessionMonitorOpen 同文「打开面板」同文竞争，调研清单 §3）。
          searchKeys: [
            "settings.forkNotice",
            "settings.stagingDir",
            "settings.autonomousUpdate",
            "settings.autonomousUpdateResume",
            "settings.updateChime",
            "settings.updateChimeTune",
            "settings.feedbackNudge",
          ],
          // 任务 971 曾迁 restartUpdate 至工具优化聚合页；任务 992（用户 1018 21:34）
          // 归位回本卡——重启更新放回原位置，工具优化处不再保留。
          onKeys: ["experimentalFeedback", "forkNotice", "experimentalRestartUpdate"],
          members: [
            // tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐。
            { id: "feedback", labelKey: "settings.feedback", tier: "recommended" },
            { id: "restartUpdate", labelKey: "settings.restartUpdate", tier: "recommended" },
          ],
        },
        // 任务 782④：opencodeGoUsage 迁出界面组（→任务 783 可观测性组
        // 「用量监测」卡成员；迁出瞬间 pane 分支保留，入口随 783 落卡恢复）。
      ],
    },
    {
      key: "observability",
      labelKey: "settings.labGroup.observability",
      entries: [
        // tl1309 卡②：运行可观测（合并卡，742/782/961 条目级合并先例）——
        // 监控（monitoring，会话+性能监控面）+ 轨迹观测（trajectoryView，
        // 自界面组 viewLayout 卡迁入）等成员并卡（任务书②：同属 events/perf
        // 数据面；eventsRotation 成员行 tl1569 第4轮随出表删除）。
        // 容器档 = 成员最高档（监控推荐 → 推荐）；配置键零变化。
        {
          id: "runtimeObservability",
          labelKey: "settings.runtimeObservability",
          // tl2069b：性能监控区锚键+四子行（组头 perfMonitor 即 #12 锚键，
          // 其余 7 组头不登记——调研清单 §3，查询已由成员/锚键子串承接）。
          searchKeys: [
            "settings.perfMonitor",
            "settings.perfMonitor.interval",
            "settings.perfMonitor.heap",
            "settings.perfMonitor.heapHigh",
            "settings.perfMonitor.heapHighThreshold",
          ],
          tier: "recommended",
          onKeys: ["experimentalSessionMonitor", "experimentalPerfMonitor", "eventsRotationNonDefault", "experimentalTrajectoryView",
            // tl1787 续作：pre-repair 分叉后台元信息拼接灯（同族后台维护面）。
            "experimentalPrepairAutosplice"],
          members: [
            // 监控（原 observability 独立卡，推荐档，本件并卡）。
            { id: "monitoring", labelKey: "settings.monitoring", tier: "recommended" },
            // tl1569 第4轮（2026-12-11 拍板）：eventsRotation 成员行随出表删除
            // （events_auto_rotation 参数键恒开摘实验徽章；onKeys 灯键保留）。
            // 轨迹观测（原界面组 viewLayout 卡成员，迁入本卡）。
            // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：可选→推荐
            // （数据源前提交付 tl1173/tl1227 闭环，≥49 天零报障）。
            { id: "trajectoryView", labelKey: "settings.trajectoryView", tier: "recommended" },
            // tl1787 续作：pre-repair 分叉后台元信息拼接（events idle sweep
            // 独立 pass；未稳定档，默认关）。
            { id: "prepairAutosplice", labelKey: "settings.prepairAutosplice", tier: "unstable" },
          ],
        },
        // 任务 783：「用量监测」合并卡（coding plan 用量架构）——GLM Plan
        // 用量（PlanUsageCard 已上线，provider 解析显示，无开关展示行）+
        // OpenCode Go 用量（自界面组迁入，782④ 同一动作的落卡半程）。
        // 扩展点：coding plan preset 家族（GLM CN / Z.AI Global / Qwen
        // CN·Global / Kimi 等 7+ 家）未来按需在 members 加行即成一子项，
        // 不改容器结构。tl1487 四组：OpenCode Go 用量「不提供开关、始终
        // 打开」——卡灯键清空（行同 glmPlanUsage 为无开关展示行）。
        {
          id: "usageMonitoring",
          labelKey: "settings.usageMonitoring",
          tier: "recommended",
          onKeys: [],
          members: [
            { id: "glmPlanUsage", labelKey: "settings.glmPlanUsage", tier: "recommended" },
            { id: "opencodeGoUsage", labelKey: "settings.opencodeGoUsage", tier: "recommended" },
          ],
        },
        // tl 1097：日志管理——kind:param 参数卡（无开关）。两个 segment 档位
        // （告警日志保留时间 + 空间上限）+ 当前占用行 + 打开日志目录按钮；
        // 全量日志不受此卡影响（固定 25 份 ≈ 2 天）。775 参数卡基建同款。
        {
          id: "logManagement",
          labelKey: "settings.logManagement",
          // tl2069b：param 字段绑定键（alertLogRetention/MaxTotal 的行级标签
          // 键≠布局键）+ 打开日志目录动作行。
          searchKeys: [
            "settings.alertLogRetention.label",
            "settings.alertLogMaxTotal.label",
            "settings.logManagement.openDirLabel",
          ],
          kind: "param",
          tier: "optional",
          onKeys: [],
          fields: [
            { id: "alertLogRetentionDays", input: "segment" },
            { id: "alertLogMaxTotalMB", input: "segment" },
          ],
        },
        // tl1746：任务面板——桌面内嵌只读直读 tasklist.db（与 lab-layout.yaml
        // 同步维护，561 对账钉两侧一致）。未稳定档默认关。
        {
          id: "tasklistPanel",
          labelKey: "settings.tasklistPanel",
          // tl2069b：全局任务库路径行（param 字段）。
          searchKeys: ["settings.tasklistPanel.dbPath"],
          tier: "unstable",
          // tl1746 撤开关常开（1870）：面板恒在，onKeys 清空=无开关行。
          onKeys: [],
        },
      ],
    },
    {
      key: "dev-debug",
      labelKey: "settings.labGroup.devDebug",
      entries: [
        {
          id: "devDebug",
          labelKey: "settings.devDebug",
          // tl2069b：模拟崩溃测试动作行（kind:action 卡唯一 pane 行——调研
          // 清单 #41）。
          searchKeys: ["settings.mockCrash"],
          // tl1901：CDP 展示行随开关恢复移出实验室（归位「设置 → 本地服务」
          // 页 ACP 常驻监听下方，默认关 + stable 徽章——默认关的开关不属
          // 实验室 stable 档「默认开+UI锁定」语义）。
          // tl2054：最后一个开关成员随 task-377 噪音门整体退役——本卡转
          // kind:action 动作卡（tl1227 先例），pane 内仅余 mock crash drill
          // 动作行（Task 642），无开关无字段无折叠成员。
          kind: "action",
          onKeys: [],
        },
      ],
    },
    {
      key: "storage",
      labelKey: "settings.labGroup.storage",
      // tl1337 返修口径（与 yaml 同步）：存储域=会话存储/数据目录/存储版本/
      // 迁移项——存储版本与迁移/备份清理是 sessionStore 卡内子项（pane 左文
      // 右操作行）；数据目录（homePointer）与冷压缩（jsonlZstd）维持域内
      // 独立卡。成员归属与 yaml 同构同值，无搬移。
      entries: [
        // tl1875：附件 base64 剥离（存储组独立卡·未稳定）——与 yaml 同构同值
        // （724 安全网约束）。
        {
          id: "sessionStore",
          labelKey: "settings.sessionStore",
          // tl2069b：迁移/备份两组头行（存储版本成员行已可搜，组头补收录）。
          searchKeys: [
            "settings.sessionStorage.migrationGroup",
            "settings.sessionStorage.backupGroup",
          ],
          // tl1309 卡②：eventsRotation（events 瘦身）迁出本卡成员表（入可
          // 观测性组「运行可观测」卡）；灯键随迁出。
          // tl1338：fork 已锁 v3（916），卡内余项皆迁移工具非实验能力。
          // tl1741 返修：sessionStorage 档位成员行回归（无开关——916 面板锁
          // 语义由迁移工具面延续）；session_storage 键与四模式机制保留（916
          // 宽容往返）。
          onKeys: ["sessionStorageNonDefault"],
          members: [
            { id: "sessionStorage", labelKey: "settings.sessionStorage", tier: "stable" },
          ],
        },
        // 任务 846：配置数据目录可更改（未稳定档，默认关）。独立卡——迁移
        // 向导有自己的 pane（HomePointerLabPane），不走 members 合并卡。
        {
          id: "homePointer",
          labelKey: "settings.homePointer",
          tier: "unstable",
          onKeys: ["homePointer"],
        },
        // tl-1174：冷会话主转录整文件 zstd 压缩（可选档，默认关）。热会话
        // 保持明文；冷读透明解压；恢复活跃时物化回明文；关=逐字节一致。
        // 空闲 sweep 每 tick 现读开关，保存即生效免重启。
        {
          id: "jsonlZstd",
          labelKey: "settings.jsonlZstd",
          // tl1487 六组：可选→推荐。
          tier: "recommended",
          onKeys: ["experimentalJsonlZstd"],
        },
        // tl2024：checkpoint 外部改动漂移检测（存储组独立卡·未稳定档·默认
        // 关）——load 时判定 .jsonl checkpoint 与权威事件日志重放的一致性，
        // 判中只上浮横幅（指引会话合并规程）不阻断任何行为、写路径零触碰；
        // 关=load 路径零新增 IO。与 yaml 同构同值（724 安全网约束）。
        {
          id: "checkpointDrift",
          labelKey: "settings.checkpointDrift",
          tier: "unstable",
          onKeys: ["experimentalCheckpointDrift"],
        },
        // tl1287：schema-2 迁移卡已转正迁出实验室——pane 与扫描/执行动作改宿主
        // 会话存储卡（sessionStore 分支内，EventLogMigrationSection），不再占
        // rail。rail 卡与 pane 白名单随之摘除 id（yaml 同步删除）。
        // tl1309 卡③：GC 策略（tl1286）与闲置释放（775）两参数卡迁出本组——
        // 入基础设施组「资源治理」卡成员行（同为内存/资源生命周期面；字段
        // 绑定仍在 labParamFields 注册表，配置键/setter 零变化）。
      ],
    },
    {
      key: "infra",
      labelKey: "settings.labGroup.infra",
      // 任务 785：S1 常驻底座开关条目已随底座退役移除。
      // tl1741 返修（20261122 用户裁定）：资源治理合并卡（tl1309 卡③）回归
      // ——runtimeReuse 撤开关（复用池常开，主键退役）。tl1855（用户 20261127
      // 实验室清理令）：卡头聚合说明行下架（件③①，组头已表达）；复用池
      // 无开关展示行下架（件③②，仅撤展示——实现与键保留、常开语义不变）；
      // ACP 常驻监听成员行移组「本地服务」页（件②，仅归组——键/语义/重启
      // 要求不动）。卡内余四成员（键/setter/档位零变化）。
      entries: [
        // tl1309 卡③：资源治理（合并卡，742/782/961 条目级合并先例）——孤儿
        // 回收 + 本地服务两散条，加 GC 策略与闲置释放两参数卡（自存储组迁入，
        // 字段绑定仍在 labParamFields，值语义单源）。tl1855：复用池展示行与
        // ACP 常驻监听行出卡（件③②/件②）。容器档 = 成员最高档（孤儿回收/
        // GC/闲置三推荐压过本地服务可选 → 推荐，原稳定源=复用池展示行已撤）；
        // 卡灯=三个活键家族减 ACP（移组后不再驱动本卡灯）。
        {
          id: "resourceGovernance",
          labelKey: "settings.resourceGovernance",
          tier: "recommended",
          onKeys: ["experimentalOrphanHandling", "experimentalLocalServer"],
          members: [
            // 孤儿资源回收清理（原 infra 独立卡，推荐档——992 随复用池升推荐）。
            { id: "orphanHandling", labelKey: "settings.orphanHandling", tier: "recommended" },
            // 后台会话闲置释放（原存储组 kind:param 参数卡，775 首批；推荐档）。
            { id: "idleReleaseMinutes", labelKey: "settings.detachedIdleRelease", tier: "recommended" },
            // GC 策略旋钮（原存储组 kind:param 参数卡，tl1286）。
            // tl1487 七组①：可选→推荐，建议值 100。
            { id: "gcPercent", labelKey: "settings.gcPercent", tier: "recommended" },
            // 本地服务（原 infra 独立卡；tl1265 第2轮：未稳定→可选；
            // tl1569 第4轮：可选→推荐——观察期满 28 天、≥49 天零报障）。
            { id: "localServer", labelKey: "settings.localServer", tier: "recommended" },
          ],
          alwaysOn: true,
        },
        // tl134/tl1487 七组③：路径规则整卡移除（过时技术，用户裁决；存档
        // docs/archive/路径作用域规则tl134-机制存档-20261107.md）。
        // 任务 992（用户 1018 21:34 拍板）：工具优化整体合并到基础设施组（原独立
        // tool-opt 组退役，labGroup.toolOpt 不再引用）；restartUpdate 归位回界面组
        // updateFeedback 卡（971 迁入撤销，onKeys/members 同步回迁）；宽松模式升可选。
        // 卡灯三键（readBack/直注/能力组），restartUpdate 不再入灯。
        // tl1487 七组②：工具优化五项全部可选→推荐（用户 20261107 八组清单）。
        // tl2069b：multi_edit 优化组头键（查询「multi_edit」id 归一化无下划线
        // 不中，组头键登记后落本卡——调研清单 #42）。
        { id: "toolOptimizations", labelKey: "settings.toolOptHub", searchKeys: ["settings.lab.family.multiEdit"], tier: "recommended", onKeys: ["experimentalToolOptimizations", "experimentalMultiEditInjection", "experimentalCapabilityGroups"], members: [
          { id: "editEvidenceRelaxed", labelKey: "settings.editEvidenceRelaxed", tier: "recommended" },
          { id: "multiEditInjection", labelKey: "settings.multiEditInjection", tier: "recommended" },
          { id: "capabilityGroups", labelKey: "settings.capabilityGroups", tier: "recommended" },
          // tl-1218：multi_edit 三条增强（各自独立开关，默认关重启生效）。
          { id: "multiEditErrorDetail", labelKey: "settings.multiEditErrorDetail", tier: "recommended" },
          { id: "multiEditEvidenceNarrow", labelKey: "settings.multiEditEvidenceNarrow", tier: "recommended" },
          { id: "multiEditSkipFailed", labelKey: "settings.multiEditSkipFailed", tier: "recommended" },
        ] },
      ],
    },
    // tl1816：「记忆与上下文」组随 pinnedIndex 移组安全/成本控制卡成员行而
    // 退役（组内仅此一卡；tl1772 memoryIndexSlim 移组同款三件套）。组键
    // memory-context 保留在 LAB_GROUP_KEYS 词表（旧词表兼容，992 tool-opt
    // 先例）。
  ],
};

// The default data doubles as the canonical LabLayoutData (the resolver's
// fallback value); the strict annotation above is the compile gate.
export const LAB_LAYOUT_DEFAULT_DATA: LabLayoutData = LAB_LAYOUT_DEFAULT;
