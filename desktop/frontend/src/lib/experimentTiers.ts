// 任务 562 — 实验室档位徽章注册表（前端展示镜像）。
//
// 权威源是 Go 侧 `labFeatureTiers`（internal/config/render.go，xlsx 表A
// 「实验室特性-档位与图墙-20261006」推荐等级列：推荐 15 / 可选 20 / 未稳定
// 10 / 已退役 1 = 46）。Go 侧有门禁（render.go 条目对账：渲染表新出现
// 未标档位的实验室键 ⇒ 测试失败）；本模块是唯一的展示事实源——设置页实验室
// tab（rail + 详情卡）与会话图墙（ForkFeaturesIntroDialog 精选区）两视图都
// 从这里取档位，徽章在两个视图间不可能失配。
//
// 用户口径（任务 1005 增第四档）：稳定 = 经发布验证的默认能力（默认开启，
// 桌面开关禁用态+开发者模式单项解锁，config 手写 false 仍生效）；推荐 =
// 核心特性，不开启会有体验缺口；可选 = 非核心，不开启只小幅影响；未稳定 =
// 开发测试中，开启可能不稳定；已退役 = 开关已退役。

import type { DictKey } from "./i18n";

export type LabTier = "stable" | "recommended" | "optional" | "unstable" | "retired";

/** Badge display order: strongest first. 任务 1005：稳定档为最强档
 * （经发布验证的默认能力压过一切「建议开启」类档位）。 */
export const LAB_TIER_ORDER: readonly LabTier[] = ["stable", "recommended", "optional", "unstable", "retired"];

/** Every 表A feature id (78 items as of tl 1165 — the register mirrors the Go
 * labFeatureTiers registry; see the LAB_TIER_COUNTS note for the items
 * 562's original 46 missed). The union is the type-level gate: a badge
 * can only ever reference a feature that carries a tier. */
export type TierFeatureId =
  | "autopilot"
  | "sessionCollab"
  | "fullAccess"
  | "optimisticParallel"
  // tl1453："dream" 随 dream/distill 实验退役（宪法 Q1），出类型与档位表。
  // 任务 801：决策模式自动提取+固化（提取链+固化链，默认关）。
  | "decisionPatterns"
  // tl1772：决策模式注入分层（decisionPatterns 伴生开关，可选档，默认关=
  // 原全量注入逐字节一致；开=索引行+按需读全文硬指令）。
  | "decisionPatternsLayered"
  // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：stalledIntentNudge
  // 出表出类型——[agent] 正式键（stalled_intent_nudge，非 experimental_ 前缀
  // 实验开关），恒开 ≥49 天零报障，摘实验徽章（labLabel 调用随件删）。
  // 任务 1024：composer 草稿优化（改写按钮，默认关）。
  | "draftRewrite"
  // tl2596：草稿优化改写风格四选一单选（draftRewrite 成员行附属旋钮；默认=
  // 逐字沿用 tl1024 拼装，三风格各附一种扩展稿）。两侧共享（Go 渲染表同名
  // 条目，562 双侧一致门禁）；档位随宿主行推荐。
  | "draftRewriteStyle"
  // tl2595：editResend 随「运行中编辑重发」实验退役出类型与档位表（运行中
  // 编辑恒拒绝，键消亡）。
  // tl1718：composer 工具组默认折叠（宽窗口同样折叠为单图标，工具全集在既有
  // 「⋯ 工具」二级菜单查看；默认关=折叠仍只由宽度驱动，铁律 2）。界面组
  // 「视图布局」卡成员（940/959 先例）。
  | "composerToolsFold"
  // tl1855：startupSplash / startupLoading 双 id 随撤开关退役出表出类型
  // （用户 20261127 实验室清理令件①）——遮罩恒显，「启动与加载」卡整体
  // 移除（页内仅此一项，实施核实）；Go 渲染表条目同步退役，存量手写键走
  // deprecated 清单。
  // 任务 517:「安全 / 成本控制」单键卡（吸收 561 的 autonomousIdleTerminate +
  // loopStreakNote 与 standalone eventWaitRecheck 三个表A id → 一个 id）。
  // tl2039（用户 20261205 图6 指令「3条设置为推荐」）：三条安全行为子开关
  // 各自独立登记推荐档——档位只表达成熟度裁决，默认关语义不变（铁律 2）。
  // Go 渲染表无条目（517 键级合并后三子键随 safetyCostControl 族，562 测试
  // ③ 前端独有豁免清单收录）。
  | "safetyCostControl"
  | "autonomousIdleTerminate"
  | "loopStreakNote"
  | "eventWaitRecheck"
  // tl1933: subagentPolicy retired with the three-tier delegation policy.
  // tl1193b: plan-E pinned standing-tier index mode (实验室「记忆与上下文」
  // 新组首卡；未稳定档，默认关——关时常驻注入与引入前逐字节一致)。
  // tl1816：卡移组安全/成本控制卡成员行（tl1772 memoryIndexSlim 同款），
  // 注册表标注保留（562 展示面），档位不动。
  // tl2039（用户 20261205 图8 指令「设置为推荐」）：可选→推荐，默认关不变
  // （档位只表达成熟度，不动铁律 2）；Go 渲染表同步翻（562 双侧一致门禁）。
  | "pinnedIndex"
  // tl2039（用户 20261205 图5 指令「设置徽章等级为推荐」）：仅思考无正文续写
  // （tl-1166 reasoning-only 终局修复，默认开 nil=ON）独立登记推荐档。Go
  // 渲染表无条目（键在 labNonFeatureKeys 豁免表，config-only 逃生阀——562
  // 测试 ③ 前端独有豁免清单收录）。
  | "reasoningOnlyContinuation"
  // tl1835：goalMode 激活确认弹窗（安全/成本控制卡成员行，可选档默认关；
  // 开=激活 goalMode 先弹预算确认，取消=不激活）+ 默认预算数值行（M 兆
  // token 显示层换算，键保持裸 token 语义向后兼容）。
  | "goalBudgetConfirm"
  | "goalTokenBudgetM"
  // tl1733: 记忆注入瘦身（实验室「提效」组新卡；可选档，默认关——关=默认
  // 瘦身注入管线；开=应急旁路仅注入 pinned）。boot 快照消费，重启生效。
  | "memoryIndexSlim"
  | "budgetControl"
  | "compressOpt"
  | "messageMerge"
  | "quickCommands"
  | "highSpeedModel"
  // tl1816：备用模型开关行（722 点1 迁入模型策略卡；键 experimental_fallback_model）
  // 挂独立「可选」徽章——三档徽章体系对齐任务书③。Go 渲染表无条目（前端
  // 独有，562 测试 ③ feOnly 豁免清单收录——模型目标行在设置→模型偏好）。
  | "fallbackModel"
  | "compactionParallel"
  | "outputStyle"
  // tl1817: 朗读 MiMo TTS 传输层（「交互与呈现」卡成员行，可选档，默认关=
  // 系统 TTS 逐字节一致；配 key+开开关才走 MiMo，失败自动降级回系统链）。
  | "mimoTts"
  // tl2473: 对话内生图工具注册门（同卡成员行，可选档，默认关=工具面逐字节一致）。
  | "imageGen"
  // tl2528: 对话内语音合成工具注册门（同卡成员行，可选档，默认关=工具面逐字节一致）。
  | "tts"
  | "cacheTuning"
  // tl1487 一组④：冷缓存压缩（compressOpt 主开关的附属开关行，pane 内
  // 冷缓存压缩+触发上下文下限+闲置触发时长三行并一卡；本件起主行挂独立
  // 可选徽章——用户 20261107 八组清单「冷缓存压缩→可选」）。Go 渲染表无
  // 条目（附属键随 compressOpt 族，562 测试 ③ 前端独有豁免清单收录）。
  | "coldCacheCompact"
  | "tabCompress"
  | "todoSidebar"
  | "promptHistoryPicker"
  | "restartUpdate"
  | "sessionWall"
  // tl2053 B1：subagentPanel/subagentDetail/subagentTps 三 id 随「子代理」页
  // 整页移除出表出类型（用户图4「相当于常开」）——3 能力恒开，Go 渲染表条目
  // 同步退役，存量手写键走 deprecated 清单（tl1855 startupSplash 先例）。
  | "completionSummary"
  | "autoLoadOlder"
  | "splitView"
  // tl2053 B2：draftPersistence/selectionActions 两 id 随「输入与选区」页整页
  // 移除出表出类型（用户图6「所有选项常开」）——两能力恒开，存储异常降级
  // 纯内存的保底保留；Go 渲染表条目同步退役。随 B2 commit 摘除。
  | "questionSearch"
  // tl2465：opencodeGoUsage 随「用量监测」卡壳移除出表出类型（任务 783 壳
  // 纯展示死重，tl1487 已无开关键；用户 20261224 拍板）——展示本体在右栏
  // 侧栏卡（OpenCodeGoUsageSidebarCard）与 statusBar，不属实验室档位面。
  | "feedback"
  | "tabModeTint"
  | "monitoring"
  | "cdpDebugPort"
  | "sessionStorage"
  // 任务 846: 配置数据目录可更改（home-pointer.json + 事务化迁移向导）。
  | "homePointer"
  // tl 1174: 冷会话 transcript zstd 归档（可选档，默认关——关时保存/加载
  // 行为与引入前一致；Go 渲染表同步登记 LabTierOptional）。
  | "jsonlZstd"
  // tl1855：runtimeReuse 随展示行下架出表出类型（件③——复用池常开实现与
  // 键保留，仅撤实验室展示行；主键 tl1741 已退役，此处收展示面尾巴）。
  // 任务 790: ACP 常驻监听（loopback TCP，每连接独立 client 面，默认关）。
  // tl1855：移组「本地服务」页（件②，仅归组——键/语义/重启要求不动），
  // 注册表标注保留（562 ⑤ 徽章随 LocalServerPage 自带，opencodeGoUsage
  // 先例），lab 行不再承载。
  | "acpListen"
  // tl1487 一组③：modelCapabilityFilter（模型能力过滤）随只读展示行一并
  // 出表出类型——用户 20261107 八组清单「移除（不展示）」；Go 配置键仍存在
  // （退役面，render 表早已无条目），本件只摘前端展示与档位登记。
  // tl1487 七组③：pathRules 随 tl134 整卡移除出表出类型（未稳定档；配置键
  // 整链退役，存量键走 deprecated 清单）。
  | "orphanHandling"
  // tl2493：localServer 随入口常显退役出表出类型（配置键消亡，deprecated
  // 清单承接存量手写键；设置 → 集成与连接 → 本地服务 恒显，
  // 网关/ACP/CDP 各有真实开关；Go 渲染表条目同步退役，562 双侧一致门禁）。
  // 任务 603:「工具优化」族首件 (edit readBack + evidence gate linkage).
  // 任务 943：族拆两卡——本 id 收窄为 readBack 面；multi_edit 直注独立 id。
  | "toolOptimizations"
  // 任务 943: multi_edit 直注（原工具优化族第二效果拆出独立卡，可选档——
  // 不开启只小幅影响：multi_edit 仍可经 use_capability 调用）。
  | "multiEditInjection"
  // 任务 979: 能力组披露+session_hub 聚合件+常驻目录组归属（953/954/955
  // 共用一键，默认关=零行为，用户拍板提效类可选档）。toolOptimizations
  // 聚合页成员行。
  // tl-1218: multi_edit 三条增强（①错误详情增强 ②证据门连坐收窄 ③跳过
  // 失败项模式——三个独立开关，默认关重启生效）。toolOptimizations 聚合页
  // 成员行（与 multi_edit 直注成组成员行）。
  | "multiEditErrorDetail"
  | "multiEditEvidenceNarrow"
  | "multiEditSkipFailed"
  // 任务 677→856 ③: 协作中心入口总开关（信件中心+群聊两图标合一；原
  // 「群聊入口」开关 collabGroupView 随语义一次性迁移为 collabHub，未稳定档
  // 沿用）。tl1487 一组①：升稳定档（用户 20261107 八组清单；前置依赖
  // sessionCollab 不变——稳定档语义「默认开启」在此特例豁免：collabHub 默认
  // 关+开有关前置门控，档位只表达成熟度，pane 开关不接 labStableLocked）。
  | "collabHub"
  // 任务 705: 超长跨会话消息自动折叠（默认关=全量展示，可选档）。
  | "sessionCollabAutoFold"
  // tl2448 段3（2026-12-23 拍板家族子键层）：跨会话协作两家族子键入注册表
  // ——后台会话不进标签栏（task 264）/未回信时回合结束提醒（task 530），
  // tier=stable 跟家族（sessionCollab 卡）；Go 渲染表无同名条目（键挂
  // sessionCollab 档位族 renderKeys，562 ③ feOnly 豁免清单收录）。
  | "sessionCollabBackground"
  | "sessionCollabReplyNudge"
  // tl2002: compactModel 随开关退役（冷压缩模型=模型偏好恒显项，不再入实验室档位）。
  // 任务 704: 轨迹视图开关（DSH 同款可观测性视图，纯前端投影，默认关=仅转录，可选档）。
  | "trajectoryView"
  // 任务 727: 心跳会话轮换开关（桥接 heartbeat-rotation.json 的 enabled，
  // 不落 config.toml——前端独有注册项，无 Go 渲染表条目）。
  | "heartbeatRotation"
  // 任务 742: 「标签页管理」合并卡（506 自适应压缩 + 651 权限指示的条目级
  // 合并容器）。纯前端 rail 卡 id——没有自有配置键，卡内两行各写各的键；
  // Go 渲染表无条目（562 测试 ③ 的前端独有豁免）。
  | "tabManagement"
  // 任务 742: 心跳任务后台化（默认关；开启后心跳触发不进标签栏，复用
  // 264 detached 语义）。落 config.toml，Go 渲染表同档登记。
  | "heartbeatBackground"
  // 任务 1070: Standard 流续跑总闸（默认关；开启后普通对话续跑通道可达，
  // 有界上限/无进展即停/planMode 只读等边界不变）。
  // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：standardContinuation
  // 出表出类型——[agent] 正式键（standard_continuation，非 experimental_ 前缀），
  // 恒开 ≥49 天零报障，摘实验徽章（labLabel 调用随件删）。
  // 任务 782: 界面组三张条目级合并卡（742 tabManagement 先例）——
  // searchHistory（检索与历史：promptHistoryPicker+questionSearch+autoLoadOlder）、
  // inputSelection（输入与选区：draftPersistence+selectionActions）、
  // viewLayout（视图布局：splitView+trajectoryView）。纯前端 rail 容器
  // id——没有自有配置键，卡内各行各写各的键；Go 渲染表无条目（562 测试 ③
  // 的前端独有豁免，同 tabManagement）。
  | "searchHistory"
  | "viewLayout"
  // tl2465：usageMonitoring（容器）+ glmPlanUsage（子项）两 id 随「用量监测」
  // 卡壳移除出表出类型（任务 783 壳：三块全无开关恒开，纯展示死重；用户
  // 20261224 拍板）——GLM Plan 用量展示本体在右栏 PlanUsageCard 常开，
  // 不属实验室档位面。
  // tl 1097: 可观测性组「日志管理」参数卡容器 id（纯前端，无配置键）——
  // 两个 segment 档位 + 当前占用 + 打开目录按钮，Go 渲染表无条目（同
  // tabManagement 豁免）。
  | "logManagement"
  // tl1746 撤开关常开（1870）：任务面板卡保留（仅 dbPath 配置载体），
  // 徽章仍按 Go 渲染表同名条目（unstable 档位语义不再影响开关——无开关）。
  | "tasklistPanel"
  // 任务 789: 编辑证据门宽松模式（toolOptimizations 卡成员；默认关=严格
  // 行为逐字节一致）。lab-layout.yaml members + 本表双登记（562 口径）。
  | "editEvidenceRelaxed"
  // 任务 826: 左右边栏 hover 展开（默认关=不渲染热区不挂事件，可选档）。
  // 左右独立两键两行，均归界面组「视图布局」卡（782 合并卡先例）。
  | "sidebarHoverLeft"
  | "sidebarHoverRight"
  // 任务 940: composer 权限选择器形态二选一（默认关=现按钮组，开=下拉框
  // zcode 同款省空间）。界面组「视图布局」卡成员（782/826 先例）。
  | "approvalSelect"
  // 任务 959 ①（tableWrap）：tl2594 随开关退役出表出类型（换行恒开）。
  // 任务 959 ②: composer 发送目标选择器形态二选一（默认关=三按钮组，开=
  // 下拉框，复用 940 形态机制）。界面组「视图布局」卡成员。
  | "sendTargetSelect"
  // tl 1165: 流式滚动平滑跟随（DSH ScrollFollow 同款：smooth 跟随+未完成
  // 目标不发新请求+手势取消+reduced-motion 退化；默认关=瞬移定位逐字节
  // 不变）。界面组「视图布局」卡成员。
  | "smoothScrollFollow"
  // 任务 686: 工作流可视化面板（DAG 流程图 + 运行进展点亮，palette 入口；
  // 后端 685 编排引擎未落地，当前为前端 fixture 预览）。
  // tl1487 二组⑤：未稳定→稳定（用户 20261107 八组清单；默认关与 fixture
  // 预览语义不变，档位只表达成熟度裁决）。
  | "workflowPanel"
  // tl1487 二组⑤：工作流模板（tl1454 工作流面板家族子键的 pane 附属行）升
  // 独立登记推荐档——用户 20261107 八组清单「工作流模板→推荐」（与面板主键
  // 分档：面板稳定、模板推荐）。Go 渲染表无独立条目（键仍为 workflowPanel
  // 家族子键，562 ③ 前端独有豁免清单收录）。
  | "workflowTemplates"
  // 任务 961: automation/efficiency 两张条目级合并卡容器 id（742/782 先例，
  // 纯前端容器、无自有配置键，卡内各行各写各的键；Go 渲染表无条目，同
  // tabManagement 豁免）——smartAutomation（智能自动化：梦境整理+决策模式
  // 提取+心跳任务后台化）、interactionPresentation（交互与呈现：快捷指令+
  // 轨迹状态+回答风格）。
  | "smartAutomation"
  | "interactionPresentation"
  // tl1309 卡②：「运行可观测」合并卡容器 id（可观测性组，961 先例纯前端
  // 容器、无自有配置键）——监控（monitoring，会话+性能数据面）+ events 瘦身
  // （eventsRotation，事件日志轮转面）+ 轨迹观测（trajectoryView，轨迹投影
  // 面）三散条/迁出成员并卡（任务书②：同属 events/perf 数据面）。Go 渲染
  // 表无条目，同 tabManagement 豁免。
  | "runtimeObservability"
  // tl1309 卡③：「资源治理」合并卡容器 id（基础设施组，同 tabManagement
  // 纯前端容器豁免）——运行时复用池/孤儿回收/ACP 常驻监听/本地服务/GC 策略/
  // 闲置释放六成员并卡（任务书③：同为内存/资源生命周期面）。
  | "resourceGovernance"
  // tl1309 卡④：「会话与任务面板」合并卡容器 id（界面组，同 tabManagement
  // 纯前端容器豁免）——会话图墙/工作流面板/任务完成摘要三散条并卡（任务书④
  // 按先例归卡，三面板同属运行状态可视化面）。
  | "sessionTaskPanels"
  // tl1309 卡③：GC 策略旋钮（tl1286 参数卡）入表——原 kind:param 独立卡，
  // 档位可选随迁（rail 徽章与并入前一致）。本件起以「资源治理」卡成员行
  // 承载（字段绑定仍在 labParamFields，值语义单源）。Go 渲染表无条目（775
  // 参数卡同款豁免）。
  | "gcPercent"
  // tl1309 卡③：后台会话闲置释放（775 首批参数卡）入表——推荐档随迁，同上。
  | "idleReleaseMinutes"
  // tl1787 件⑤/A：tl1397 ranges 主动局部压缩（Go 渲染表既有条目转两侧共享
  // ——此前 Go-only config-only 豁免，设置页入口落地时收回）。
  | "rangesCompact"
  // tl1419 模型驱动 ranges 折叠（同上口径转两侧共享；窗口两键为家族子键，
  // 不另计条目）。
  | "modelRangesCompact"
  // tl1787 续作：pre-repair 分叉后台元信息拼接（Go 渲染表新条目两侧共享，
  // 未稳定档）。
  | "prepairAutosplice"
  // tl2024：checkpoint 外部改动漂移检测（Go 渲染表新条目两侧共享，storage
  // 组相邻登记，未稳定档，默认关=load 路径零新增 IO）。
  | "checkpointDrift";

export const EXPERIMENT_FEATURE_TIERS: Readonly<Record<TierFeatureId, LabTier>> = {
  // ── automation（自动化，6 项；任务 650：optimisticParallel 迁提效）──
  // 任务 1005 批1 转档：autopilot / sessionCollab / fullAccess（及 infra 段
  // runtimeReuse）升「稳定」——镜像 Go labFeatureTiers（562 双侧一致门禁）。
  autopilot: "stable",
  sessionCollab: "stable",
  fullAccess: "stable",
  // tl1453：dream 出表（原可选档）——dream/distill 实验退役（宪法 Q1）。
  // 任务 801：决策模式（提取链+固化链）。归自动化组，档位可选。
  decisionPatterns: "optional",
  // tl1772：注入分层伴生开关（decisionPatterns 行下方，可选档，默认关）。
  decisionPatternsLayered: "optional",
  // 任务 1069：模型提前结束判定器续轮提醒——tl1569 第4轮出表（见上类型区史注）。
  // tl1569 第4轮（2026-12-11 拍板）：safetyCostControl 主键退役随动——tl1816
  // 已移除总开关（子键写实恒开），挂已退役档（数据一致性修复；卡徽章仍由
  // 成员聚合面承载，UI 不变）。
  safetyCostControl: "retired",
  // tl2039（用户 20261205 图6 三条→推荐）：心跳空转自终止 / 循环中性继续注记 /
  // 等待返回前复查——安全/成本控制卡成员行（pane 顶部三行），推荐档，默认关
  // 语义逐字节不变（档位只表达成熟度裁决；hint 内「默认关闭」保持默认关闭）。
  autonomousIdleTerminate: "recommended",
  loopStreakNote: "recommended",
  eventWaitRecheck: "recommended",
  // tl1933：subagentPolicy 出表（原可选档）——子代理三档整体退役。
  // ── memory-context（记忆/上下文，1 项；tl1193b 增 pinnedIndex）──────
  // tl1193b: pinned 常驻层索引化——boot 快照消费，重启生效。
  // tl1487 八组：未稳定→可选（用户 20261107 八组清单；默认关=铁律 2 不变，
  // Go 渲染表同步翻）。
  // tl2039（用户 20261205 图8）：可选→推荐（Go 渲染表同步翻 LabTierRecommended，
  // 562 双侧一致门禁）；默认关不变，档位只表达成熟度。
  pinnedIndex: "recommended",
  // tl1835：goalMode 激活确认弹窗 + 默认预算行——安全/成本控制卡成员行，
  // 均可选档（不开启零行为：弹窗不弹、预算跟随 tl1312 默认 2M）。
  goalBudgetConfirm: "optional",
  goalTokenBudgetM: "optional",
  // ── efficiency（提效，11 项；任务 517 B3 并入 safetyCostControl；────
  //    任务 650：optimisticParallel 自自动化组迁入——减少写锁等待属提效。
  //    tl1733：memoryIndexSlim 记忆注入瘦身入组，可选档）
  optimisticParallel: "recommended",
  budgetControl: "recommended",
  compressOpt: "recommended",
  messageMerge: "recommended",
  quickCommands: "recommended",
  highSpeedModel: "optional",
  // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：备用模型——第3轮
  // 指定复核项通过：≥49 天持续开启零报障（tl242/752/815 全闭环）+ tl1816
  // 徽章已挂 verified；保护型机制，关闭则配额耗尽即中断无兜底。
  fallbackModel: "recommended",
  compactionParallel: "optional",
  // traceAsState 出表——tl1569 第4轮（2026-12-11 拍板）：[agent] 正式键
  // （trace_as_state，tl2041 迁移写实已 verified），非 experimental_ 前缀
  // 实验开关，摘实验徽章（labLabel 调用随件删）。
  // tl1487 一组②：回答风格可选→推荐（用户 20261107 八组清单）。
  outputStyle: "recommended",
  // tl1817: 朗读 MiMo TTS 传输层（可选档，默认关）。
  mimoTts: "optional",
  // tl2473: 对话内生图工具注册门（可选档，默认关）。
  imageGen: "optional",
  // tl2528: 对话内语音合成工具注册门（可选档，默认关）。
  tts: "optional",
  cacheTuning: "optional",
  // tl1733：记忆注入瘦身（默认关=默认瘦身注入管线；开=应急旁路仅 pinned）。
  memoryIndexSlim: "optional",
  // tl1787 件⑤/A：tl1397 ranges 小段增量压缩（镜像 Go 渲染表——
  // Go-only config-only 豁免随设置页入口落地收回）。
  // 20261206（包141 随件）：未稳定→推荐（用户 20261205 拍板，Go 渲染表同步翻
  // LabTierRecommended；开关默认关不变，562③ 两侧一致门照守）。
  rangesCompact: "recommended",
  // tl1419：模型驱动 ranges 折叠（未稳定档，同上）。
  modelRangesCompact: "unstable",
  // tl1787 续作：pre-repair 分叉后台元信息拼接（未稳定档，镜像 Go 渲染表）。
  prepairAutosplice: "unstable",
  // tl2039（用户 20261205 图5）：仅思考无正文续写——上下文治理卡成员行
  // （tl1309 卡尾家族伴生行），推荐档。默认开（nil=ON）不变——档位只表达
  // 成熟度，不动开关语义。
  reasoningOnlyContinuation: "recommended",
  // tl2024：checkpoint 外部改动漂移检测（未稳定档，镜像 Go 渲染表——读侧
  // 提示不阻断，写路径零触碰）。
  checkpointDrift: "unstable",
  // tl1487 一组④：冷缓存压缩独立可选档（compressOpt 附属行起挂自己的徽章；
  // 用户 20261107 八组清单「冷缓存压缩→可选」）。
  coldCacheCompact: "optional",
  // 任务 677→856 ③：协作中心入口总开关（677 群聊入口开关随两图标合一迁移
  // 改名）。tl1487 一组①：未稳定→稳定（用户 20261107 八组清单；默认关+
  // 开有关前置门控不变，档位只表达成熟度，pane 开关不接 labStableLocked）。
  collabHub: "stable",
  // 任务 705：超长跨会话消息自动折叠（默认关=全量展示）。展示类开关原按 550
  // 口径定档可选——不开启只影响长消息的阅读密度，不动任何协作行为。
  // 案C/tl1265 级升档（2026-11-27 用户拍板 A1 升档、A2 highSpeedModel 不升）：
  // 可选→推荐——长跨会话消息刷屏是协作高频痛点，关闭即体验缺口（recommended
  // 定义）；≥21 天零报障。默认关语义不变（档位只表达成熟度，不动铁律 2）。
  sessionCollabAutoFold: "recommended",
  // tl2448 段3：两家族子键 tier=stable 跟家族（sessionCollab 卡）——默认关
  // 语义不变（档位只表达成熟度裁决，行级开关不接 labStableLocked，collabHub
  // 特例豁免同口径）。
  sessionCollabBackground: "stable",
  sessionCollabReplyNudge: "stable",
  // tl2002: compactModel 档位随开关退役（见 union 处注释）。
  // 任务 704：轨迹视图（DSH 同款可观测性视图，纯前端投影）。展示类开关按
  // 550 口径定档可选——不开启时标题栏与转录视图与引入前完全一致（铁律 2，
  // 默认关）。
  // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：轨迹视图——第3轮
  // 「数据源未终态」前提解除（tl1173 全案 verified/tl1227 done），≥49 天
  // 持续开启零报障；关闭则轨迹观测面失去入口。
  trajectoryView: "recommended",
  // ── ui（界面，14 项）────────────────────────────────────────
  // 任务 1024：composer 草稿优化。tl1487 二组④：可选→推荐（用户 20261107
  // 八组清单；镜像 Go 档位同步翻）。
  draftRewrite: "recommended",
  // tl2596：改写风格单选行（draftRewrite 附属旋钮，草稿优化正下方）。镜像
  // Go 渲染表 draftRewriteStyle 条目（recommended，两侧共享）。
  draftRewriteStyle: "recommended",
  // tl2595：editResend 条目随「运行中编辑重发」实验退役出表（运行中编辑恒
  // 拒绝，键消亡；镜像 Go 渲染表同步 -1）。
  // tl1718：composer 工具组默认折叠（推荐档——工具栏常态占宽是 composer 宽度
  // 痛点，关闭即缺口持续存在；默认关=宽度驱动的折叠行为零变化，铁律 2；
  // 镜像 Go 渲染表同步 +1）。
  composerToolsFold: "recommended",
  // tl1855：startupSplash/startupLoading 条目随撤开关退役出表（件①，
  // 注见 union 处）。
  tabCompress: "recommended",
  todoSidebar: "recommended",
  promptHistoryPicker: "recommended",
  restartUpdate: "recommended",
  sessionWall: "recommended",
  // 任务 686：工作流可视化面板（palette 入口开 DAG 流程图；685 引擎未落地
  // 为前端 fixture 预览）。tl1487 二组⑤：未稳定→稳定（Go 渲染表同步翻）。
  workflowPanel: "stable",
  // tl1487 二组⑤：工作流模板（面板家族子键的 pane 附属行）独立登记推荐档。
  workflowTemplates: "recommended",
  // tl2053 B1：subagentPanel/subagentDetail 出表（原推荐档，随页整页移除——
  // 3 能力恒开）；subagentTps 出表（原可选档，同批）。Go 渲染表同步退役。
  // tl1487 二组⑤：任务完成摘要可选→推荐（用户 20261107 八组清单）。
  completionSummary: "recommended",
  // tl1487 二组⑥：自动加载可选→推荐（用户 20261107 八组清单）。
  autoLoadOlder: "recommended",
  // tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐——
  // 分栏是核心视图能力，关闭即能力缺失（recommended 定义）。
  splitView: "recommended",
  // tl1487 三组②：草稿持久化、选区快捷操作可选→推荐（用户 20261107 八组
  // 清单；Go 渲染表同步翻）。tl2053 B2：两 id 出表（随页整页移除——两能力
  // 恒开），条目随 B2 commit 摘除。
  questionSearch: "recommended",
  // tl2465：opencodeGoUsage 档位条目随「用量监测」卡壳移除退役（出表出类型，
  // 见 union 处注）——562 feOnly 豁免清单随件收缩。
  // tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐——
  // 关闭即失去 submit_feedback 工具 + 意见箱面板，反馈闭环入口缺失；
  // ≥21 天零报障（邻近 1494 属独立键 feedback_nudge，已 verified）。
  feedback: "recommended",
  // 任务 621：tabModeTint（任务 504 标签模式色调）在 Go labFeatureTiers 一直
  // 有档（unstable），但前端注册表漏收——实验室页渲染却无徽章，621 验收
  // 「每项特性有且仅有一个徽章」不允许。档位镜像 Go 侧。
  // tl1487 二组①：标签权限指示未稳定→可选（用户 20261107 八组清单
  // 「标签页管理/标签权限指示→可选」；Go 渲染表同步翻）。
  // tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：legacy key 随动——
  // superseded by tab_permission_indicator（tl2041/tl1816 已 verified），挂
  // 已退役档（数据一致性修复；新键落地前旧键仍生效，行为零变化）。
  tabModeTint: "retired",
  // ── observability（可观测性，2 项；tl 1097 增 logManagement 参数卡）──
  // tl2053 B1：subagentTps 出表（原可选档，进度吞吐读数恒显——读数随子代理
  // 页移除恒开，Go 渲染表条目同步退役）。
  monitoring: "recommended",
  // tl1746 撤开关常开（1870）：任务面板卡保留（仅 dbPath 配置载体），
  // 徽章仍按 Go 渲染表同名条目（unstable 档位语义不再影响开关——无开关）。
  tasklistPanel: "unstable",
  // tl 1097: 日志管理（logManagement）——告警日志时间/大小档位参数卡（纯前端
  // rail 容器 id，无配置键，同 tabManagement 豁免口径）。档位
  // 按任务书建议 optional（不开启只影响日志留存，不影响主流程）。
  logManagement: "optional",
  // tl2465：usageMonitoring/glmPlanUsage 档位条目随「用量监测」卡壳移除退役
  // （出表出类型，见 union 处注）。
  // ── dev-debug（开发调试，1 项）───────────────────────────────
  // tl1487 五组：CDP 调试端口未稳定→稳定（默认关语义不变）。
  // tl2054：task-377 噪音门开关（unstable）随功能整体退役出档位表。
  cdpDebugPort: "stable",
  // ── storage（存储，4 项；846 增 homePointer，tl-1174 增 jsonlZstd）────
  // eventsRotation 出表——tl1569 第4轮（2026-12-11 拍板）：events_auto_rotation
  // 参数驱动的正式配置键（非 experimental_ 前缀实验开关），恒开零报障，
  // 摘实验徽章（labLabel 调用随件删）。
  // tl1338（用户 2026-11-01 拍板）：未稳定→稳定。fork 已锁定 v3（916），会话
  // 存储卡内其余条目（v4/v5 迁移、扫描清理）均为迁移操作工具而非实验能力，
  // 不该挂未稳定徽章。Go 渲染表 render.go 同步 LabTierStable（562 双侧门禁）。
  // 模式键非布尔：进批量范围后由 lab_bulk.go labBulkExcluded 挂 not_bool_switch
  // 原因码（与 messageMerge/eventsRotation 同机制），永不盲写。
  sessionStorage: "stable",
  homePointer: "unstable",
  // tl 1174: 冷会话 transcript zstd 归档——档位与 Go 渲染表双侧一致（562
  // 门禁）。tl1487 六组：可选→推荐（用户 20261107 八组清单）。
  jsonlZstd: "recommended",
  // ── infra（基础设施，4 项；785 退役 S1 常驻底座开关，790 增 acpListen，
  //    tl-1048 退役 zcodeTaskBus，tl1855 退役 runtimeReuse 展示行）──────
  // tl1855：runtimeReuse 展示行随件③下架出表（复用池常开实现/键保留）。
  acpListen: "unstable",
  // 任务 789: 编辑证据门宽松模式（放宽 evidence gate 属行为变更；
  // toolOptimizations 卡成员）。tl1487 七组②：可选→推荐（用户 20261107
  // 八组清单「工具优化五项→全部推荐」）。
  editEvidenceRelaxed: "recommended",
  // tl1487 一组③：modelCapabilityFilter 出表（原 retired 档独苗）——只读
  // 展示行随清单移除（不展示），档位登记同步退役。
  // 任务 992：orphanHandling 随复用池升推荐（用户 1018）——本注册表
  // 2026-10-19 随 1005 一并补同步（992 漏同步 drift 收口）。
  orphanHandling: "recommended",
  // tl2493：localServer 档位条目随入口常显退役出表（原 tl1265 第2轮
  // 未稳定→可选、tl1569 第4轮 可选→推荐——面位职责已由服务页三卡承载）。
  // ── tool-opt（工具优化，2 项；任务 943 拆分；tl2179：979 capabilityGroups
  // 随开关退役出表，能力组披露/session_hub 聚合常开）──
  // 任务 783④：编辑读回（readBack）随 22.5 交付转正——未稳定→推荐
  // （Go 渲染表同步升档，562 两侧一致断言守护）。任务 943：本 id 收窄
  // 为 readBack 面（含 789 证据门联动成员）。
  toolOptimizations: "recommended",
  // tl1487 七组②：multi_edit 直注可选→推荐（用户 20261107 八组清单）。
  multiEditInjection: "recommended",
  // 任务 979：能力组披露+session_hub 聚合件（953/954/955 共用一键）。
  // tl1487 七组②：可选→推荐。默认关=零行为（铁律 2）不变，重启生效。
  // tl-1218：multi_edit 三条增强（①错误详情增强 ②证据门连坐收窄 ③跳过
  // 失败项模式）。tl1487 七组②：可选→推荐。默认关=与基线逐字节一致
  // （铁律 2），重启生效。
  multiEditErrorDetail: "recommended",
  multiEditEvidenceNarrow: "recommended",
  multiEditSkipFailed: "recommended",
  // 任务 727：心跳会话轮换（自动化/成本域）。桥接 heartbeat-rotation.json
  // 的 enabled 字段（缺文件=内置默认开）——「不开启只小幅影响」定可选档。
  heartbeatRotation: "optional",
  // 任务 742：「标签页管理」合并卡（条目级合并 506+651）。合并是入口层
  // 组织，不降级任何成员特性（tabCompress 仍推荐、tabModeTint 仍未稳定，
  // 见各自条目）；容器卡本身按任务书定可选档。
  // tl 1125：标签页管理合并卡升「推荐」（用户 2026-10-24 指令：标签管理/
  // 视图布局两特性徽章档位提升为推荐——推荐 = 核心特性，不开启体验有缺口）。
  tabManagement: "recommended",
  // 任务 742：心跳任务后台化（默认关）。原 550 口径定可选。
  // tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐——
  // 关闭则心跳 tab 常驻堆积，tab 拥挤痛点（tl264）复发，属体验缺口。
  heartbeatBackground: "recommended",
  // 任务 1070：Standard 流续跑总闸（默认关）。不开启=续跑通道维持现状
  // （普通对话永不自动续跑）；开启后才有界续跑。可选档。
  // standardContinuation 出表——tl1569 第4轮（2026-12-11 拍板）：[agent] 正式
  // 键（standard_continuation），摘实验徽章（labLabel 调用随件删）。
  // 任务 782：界面组三张条目级合并卡的容器档 = 卡内成员最高档（774 聚合
  // 语义同源：searchHistory 三成员 两推荐一可选 → 推荐；viewLayout 推荐
  // 容器压过可选成员 → 推荐）。tl1487 三组②：inputSelection 两成员升推荐，
  // 容器档=成员最高档随之升推荐。合并是入口层组织，不降级任何成员特性。
  searchHistory: "recommended",
  // tl 1125：视图布局合并卡升「推荐」（tl 1125 同指令，与 tabManagement 一并）。
  viewLayout: "recommended",
  // 任务 826：左右边栏 hover 展开（左右各一行，独立开关，默认关）。
  // tl1487 二组②：可选→推荐（用户 20261107 八组清单「左/右边栏悬停展开→
  // 推荐」；Go 渲染表同步翻）。
  sidebarHoverLeft: "recommended",
  sidebarHoverRight: "recommended",
  // 任务 940：composer 权限选择器形态二选一（默认关=现按钮组）。
  // tl1487 二组②：可选→推荐（用户 20261107 八组清单「对话权限下拉框→
  // 推荐」；Go 渲染表同步翻）。
  approvalSelect: "recommended",
  // 任务 959 ①（tableWrap）：tl2594 随开关退役出表（换行恒开，562 双侧同步）。
  // 任务 959 ②：composer 发送目标形态二选一（默认关=三按钮组）。展示形态
  // 开关按 550 口径定可选——不开启时发送目标区与引入前逐字节一致（铁律 2）。
  sendTargetSelect: "optional",
  // tl 1165：流式滚动平滑跟随（DSH ScrollFollow 同款四条防线）。
  // tl1487 二组④：可选→推荐（用户 20261107 八组清单「流式滚动平滑跟随→
  // 推荐」；Go 渲染表同步翻）。
  smoothScrollFollow: "recommended",
  // 任务 961：automation/efficiency 两张条目级合并卡容器档 = 成员最高档
  // （782 合并卡语义同源：smartAutomation 三成员全可选 → 可选；
  // interactionPresentation 快捷指令推荐压过两可选 → 推荐）。合并是入口层
  // 组织，不降级任何成员特性。
  smartAutomation: "optional",
  interactionPresentation: "recommended",
  // tl1309 卡②：「运行可观测」合并卡容器档 = 成员最高档（监控推荐压过
  // events 瘦身/轨迹观测两可选 → 推荐）。
  runtimeObservability: "recommended",
  // tl1309 卡③：「资源治理」合并卡容器档 = 成员最高档。合并是入口层组织，
  // 不降级成员。tl1855：复用池展示行下架+ACP 移组后成员最高档=推荐（孤儿/
  // GC/闲置三推荐压过本地服务可选）——容器随聚合规则 稳定→推荐。
  resourceGovernance: "recommended",
  // tl1309 卡③：两参数卡成员档随迁（与原独立参数卡 rail 徽章一致）。
  // tl1487 七组①：gcPercent 可选→推荐，建议值 100（用户 20261107 八组清单）。
  gcPercent: "recommended",
  idleReleaseMinutes: "recommended",
  // tl1309 卡④：「会话与任务面板」合并卡容器档 = 成员最高档（图墙推荐压过
  // 工作流未稳定 → 推荐）。
  sessionTaskPanels: "recommended",
};

/** 表A distribution — tl1844 起由活注册表 EXPERIMENT_FEATURE_TIERS 归并导出
 * （tl1829 themePackIDRe 同源化先例；自洽钉=task704-switch⑦ tl1309 同款，守在
 * 562①/1005①）：升档/登记窗口只改注册表条目一处，计数自动跟随——常量与注册
 * 表不再双源人肉同步（案C 第 10 处漏跟的常量面根因，tl1831d2 报告候选 B）。
 * 数值一致性由 562①/1005①/704-switch⑦「LAB_TIER_COUNTS ≡ 活注册表实分布」
 * 自洽断言把守；原逐件计数史注（562→案C 50 余步）由 git 历史与 task562/
 * task1005 测试头注承载，不再随升档手写追加（史注漏写零红灯，d2 报告序4）。
 */
function deriveLabTierCounts(): Readonly<Record<LabTier, number>> {
  const counts = LAB_TIER_ORDER.reduce((acc, tier) => {
    acc[tier] = 0;
    return acc;
  }, {} as Record<LabTier, number>);
  for (const id of Object.keys(EXPERIMENT_FEATURE_TIERS) as TierFeatureId[]) {
    counts[EXPERIMENT_FEATURE_TIERS[id]] += 1;
  }
  return counts;
}

export const LAB_TIER_COUNTS: Readonly<Record<LabTier, number>> = deriveLabTierCounts();

// 任务 722/724：合并卡的成员表（card id → 表A member ids）移交实验室布局
// 数据（src/lab/labLayoutDefault.ts，yaml 化的内置默认）——徽章档位、分组
// 归属、排序都从同一份布局数据来，不再双源维护。本文件保留档位注册表、
// 图墙清单与墙位图。

/** 任务 563 图墙收录清单（xlsx 表B W1：推荐 12 + 可选 4 = 16 项）。562 先
 * 挂档位徽章；卡片三要素/详情弹窗/建议开启角标由 563 落地。生长规则：新增
 * 实验项默认不进图墙，人工决定收录（改此清单即改图墙）。`as const` keeps
 * the tuple literal-typed so consumers can index per-pick records. */
export const LAB_WALL_PICKS = [
  "sessionWall",
  "tabCompress",
  "todoSidebar",
  "promptHistoryPicker",
  "monitoring",
  "restartUpdate",
  "budgetControl",
  "compressOpt",
  "messageMerge",
  "autopilot",
  "sessionCollab",
  "fullAccess",
  "splitView",
  // tl2053 B1：subagentPanel pick 随「子代理」页移除出图墙（实验室页已无其
  // 设置面，LAB_SETTINGS_LOCATION 会悬空指向已退役的 subagentSuite 页；任务
  // 面板恒开后「发现并开启」的收录目的已尽——16→15，fork-features.yaml
  // labPicks 条目随件摘除）。tl2053 B2：selectionActions pick 同口径随 B2
  // commit 摘除。
  "completionSummary",
] as const;

/** The 16 pick ids, narrowed from the tuple. */
export type LabWallPickId = (typeof LAB_WALL_PICKS)[number];

/** 任务 604 — 图墙详情弹窗「设置位置」。wall pick → 实验室 rail 位置（两组标签
 * 键：[组, 卡]）。与 LAB_WALL_PICKS / LAB_RAIL_ENTRY_MEMBERS 同源同文件——561 式
 * 分组重组时在同一处同步，不会出现「rail 改了、提示没改」的双源漂移。卡标签键
 * 与 SettingsPanel features 渲染表的条目一致；561 合并卡成员（restartUpdate →
 * updateFeedback、budgetControl / compressOpt → contextGovernance）指向合并卡
 * 本身（卡内即各成员独立开关）。两组键都是 DictKey 字面量：typo 是编译错，
 * 不是空路径。不在表内的 pick（纯展示特性，无实验室开关）⇒ 弹窗不显示设置
 * 位置行。 */
export const LAB_SETTINGS_LOCATION: Readonly<Partial<Record<LabWallPickId, readonly [DictKey, DictKey]>>> = {
  // ── automation（自动化）──────────────────────────────────────
  autopilot: ["settings.labGroup.automation", "settings.autopilot"],
  sessionCollab: ["settings.labGroup.automation", "settings.sessionCollab"],
  fullAccess: ["settings.labGroup.automation", "settings.fullAccess"],
  // ── efficiency（提效）────────────────────────────────────────
  budgetControl: ["settings.labGroup.efficiency", "settings.contextGovernance"],
  compressOpt: ["settings.labGroup.efficiency", "settings.contextGovernance"],
  // 任务 722：消息合并并入「安全 / 成本控制」卡（卡随 722 归提效组）。
  messageMerge: ["settings.labGroup.efficiency", "settings.safetyCostControl"],
  // ── ui（界面）───────────────────────────────────────────────
  // 任务 742：自适应压缩并入「标签页管理」卡——设置位置指到新卡。
  tabCompress: ["settings.labGroup.ui", "settings.tabManagement"],
  // 任务 782：检索与历史合并卡——历史提问选择器成员的设置位置指到新卡
  // （742 tabCompress → tabManagement 同款）。
  promptHistoryPicker: ["settings.labGroup.ui", "settings.searchHistory"],
  restartUpdate: ["settings.labGroup.ui", "settings.updateFeedback"],
  // tl1309 卡④：会话图墙/任务完成摘要并入「会话与任务面板」卡——设置位置
  // 指到新卡；侧栏增强并入「标签页管理」卡（同款）。
  todoSidebar: ["settings.labGroup.ui", "settings.tabManagement"],
  sessionWall: ["settings.labGroup.ui", "settings.sessionTaskPanels"],
  completionSummary: ["settings.labGroup.ui", "settings.sessionTaskPanels"],
  // 任务 782：分栏并入「视图布局」卡——设置位置指到新卡。
  splitView: ["settings.labGroup.ui", "settings.viewLayout"],
  // tl2053 B1/B2：subagentPanel/selectionActions location 随 pick 摘除
  // （页已退役，防悬空指向）。
  // ── observability（可观测性）─────────────────────────────────
  // tl1309 卡②：监控并入「运行可观测」合并卡——设置位置指到新卡（742
  // tabCompress → tabManagement 同款）。
  monitoring: ["settings.labGroup.observability", "settings.runtimeObservability"],
};

/**
 * 任务 856 ③ — 实验室开关前置依赖表（键=依赖者，值=被依赖的前置开关）。
 *
 * demo v2 交互稿口径：跨会话协作（sessionCollab）关闭时，协作中心开关呈
 * 禁用态并提示「需先开启跨会话协作」。声明在此而非散在设置页——后续其他
 * 开关要挂前置时加一行即可，渲染侧统一处理禁用态（856 计划文档 ③）。
 * 单前置一期够用（与一期单副管理员同一简化原则）；多条依赖再演进为数组。
 *
 * tl1741：collabHub→sessionCollab 依赖随双卡撤开关退役（跨会话协作常开，
 * 前置门永真），表暂空；机制保留（后续开关挂前置时直接加行）。
 */
export const LAB_FEATURE_DEPS: Readonly<Partial<Record<TierFeatureId, TierFeatureId>>> = {};

export function isTierFeatureId(id: string): id is TierFeatureId {
  return Object.prototype.hasOwnProperty.call(EXPERIMENT_FEATURE_TIERS, id);
}

/** 任务 563 — 「建议开启」badge rule (xlsx 表B W4): ONLY a recommended-tier
 * pick that is currently off. Optional/unstable never nag; an on pick never
 * nags. Pure so both card and dialog call the one rule. */
export function suggestEnable(tier: LabTier, on: boolean): boolean {
  return tier === "recommended" && !on;
}

/** Locale keys for tier labels (DictKey-checked literals — a typo here is a
 * compile error once the keys exist in locales/*). */
export const LAB_TIER_LABEL_KEYS: Readonly<Record<LabTier, "settings.labTier.stable" | "settings.labTier.recommended" | "settings.labTier.optional" | "settings.labTier.unstable" | "settings.labTier.retired">> = {
  stable: "settings.labTier.stable",
  recommended: "settings.labTier.recommended",
  optional: "settings.labTier.optional",
  unstable: "settings.labTier.unstable",
  retired: "settings.labTier.retired",
};

/** 任务 621 — tooltip text keys: one line per tier saying what the tier means
 * (口径出处 2026-10-06 用户定：推荐 = 核心特性、不开启会有体验缺口；可选 =
 * 非核心增强；未稳定 = 开发测试中、开启可能不稳定；任务 1005：稳定 = 经
 * 发布验证的默认能力). Same DictKey-checked literal discipline as
 * LAB_TIER_LABEL_KEYS. */
export const LAB_TIER_DESC_KEYS: Readonly<Record<LabTier, `settings.labTier.${LabTier}.desc`>> = {
  stable: "settings.labTier.stable.desc",
  recommended: "settings.labTier.recommended.desc",
  optional: "settings.labTier.optional.desc",
  unstable: "settings.labTier.unstable.desc",
  retired: "settings.labTier.retired.desc",
};
