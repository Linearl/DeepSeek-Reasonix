package config

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"reasonix/internal/billing"
	"reasonix/internal/provider"
)

type RenderScope string

const (
	RenderScopeFull    RenderScope = "full"
	RenderScopeUser    RenderScope = "user"
	RenderScopeProject RenderScope = "project"
)

// ─── 实验室档位徽章注册表（任务 562，落点 A：与渲染表同文件同源）──────────
//
// 权威数据：workspace xlsx 表A「实验室特性-档位与图墙-20261006」推荐等级列
// （46 项：推荐 15 / 可选 20 / 未稳定 10 / 已退役 1）。用户口径：稳定 = 经
// 发布验证的默认能力（任务 1005 新增第四档，徽章权威口径随之升级）；推荐 =
// 核心特性，不开启会有体验缺口；可选 = 非核心，不开启只小幅影响；未稳定 =
// 开发测试中，开启可能不稳定；已退役 = 开关已退役（只读展示，见任务
// 551/564）。
//
// 与 81/123 渲染表防线同源：每个条目的 renderKeys 必须覆盖该特性在渲染表
// 中的全部开关键。渲染表新出现一个未在本表登记（也未列入 labNonFeatureKeys
// 豁免）的实验室键 ⇒ 测试失败，即「新增实验项必须标档位」（原
// render_lab_tiers_test.go 已不存在，该语义现由
// experimental_ledger_gate_test.go 的宪法 IV 门禁承接——源码定义的每个
// experimental_* 键必须落三表之一，tl1598）。
type LabTier string

const (
	// LabTierStable 稳定：经发布验证的默认能力（任务 1005 批1 转档）。进徽章
	// 权威口径；桌面端默认开启且开关呈禁用态（开发者模式单项解锁，作用域仅
	// 稳定档），config 手写显式 false 仍生效（C4 kill switch，见 config.Default）。
	LabTierStable      LabTier = "stable"
	LabTierRecommended LabTier = "recommended" // 推荐：不开启致体验缺口
	LabTierOptional    LabTier = "optional"    // 可选：不开启只小幅影响
	LabTierUnstable    LabTier = "unstable"    // 未稳定：开启可能不稳定
	LabTierRetired     LabTier = "retired"     // 已退役：开关只读展示
)

type labFeatureTier struct {
	id         string   // 表A id（与前端镜像 desktop/frontend/src/lib/experimentTiers.ts 同名）
	tier       LabTier  // 推荐等级（表A「推荐等级」列）
	renderKeys []string // 该特性在渲染表中的全部开关键（含家族子键与镜像键）
	owner      string   // tl2041 D 段：owner 列=登记域（automation/efficiency/ui/…），宪法判据 D13 的结构化落点，gate 断言缺 owner 即红
}

var labFeatureTiers = []labFeatureTier{
	// ── automation（自动化，6 项；任务 650：optimisticParallel 迁提效；
	// tl1569 第4轮：stalledIntentNudge/standardContinuation 两键出表）──
	// tl1569 第4轮拍板：stalledIntentNudge 条目出表（[agent] 正式键恒开摘徽章）。
	// tl2462：两键常开收口全链退役（见 config_key_warn.go）。
	// tl1741：autopilot / sessionCollab 条目随撤开关退役（用户 20261121 三拍：
	// 稳定档不再提供开关，1005 C4 kill switch 口径对二者废止）——条目与
	// renderKeys 全部出表，功能常开；ask-timeout/authorize_*/ask_round_limit
	// 家族子键仍为活键（config 手写可调，无实验室 UI 入口）。fullAccess 保留。
	{"fullAccess", LabTierStable, []string{"experimental_full_access", "experimental_parallel_full_access"}, "automation"}, // parallel_full_access 为 task 127 家族子键
	// tl2448 段3（2026-12-23 拍板家族子键层）：sessionCollab 档位登记随「家族
	// 子键无徽章」缺口回归——主开关退役不变（tl1741：无开关无批量面），
	// renderKeys 仅收拍板两子键（其余家族键仍为手写活键无实验室入口）。
	{"sessionCollab", LabTierStable, []string{"session_collab_background", "session_collab_reply_nudge"}, "automation"},
	// 任务 801：决策模式自动提取（提取链+固化链，默认关）。归自动化组——产物
	// 服务于 autopilot 的决策边界（决策模式文件+注入）；档位按 550 口径可选
	// （不开启零行为）。三个键同卡渲染：文件位置/阈值/跳过人工批准为 801
	// 家族子键（477 ask-timeout 先例）。tl1453：同族的 dream 卡随
	// experimental_dream 实验退役（宪法 Q1），出表。
	{"decisionPatterns", LabTierOptional, []string{"experimental_decision_patterns", "decision_pattern_file_path", "decision_pattern_threshold", "decision_pattern_auto_approve"}, "automation"},
	// tl1772：决策模式注入分层（decisionPatterns 档位族伴生开关，可选档，
	// 默认关）。开=注入只带索引行（编号 场景→决策，18 条 ≈1.5KB）+ 按需读
	// 全文硬指令；关=原全量注入逐字节一致（回退路径）。注入面现读 config，
	// 拨动对下一条 autopilot 消息生效（无 boot 快照）。
	{"decisionPatternsLayered", LabTierOptional, []string{"experimental_decision_patterns_layered"}, "automation"},
	// 任务 1070：Standard 流续跑总闸——tl1569 第4轮出表，tl2462 常开收口
	// 全链退役（键/setter/render 行/deprecatedConfigKeys 承接，恒开无条目）。
	// tl 1105：中断自动续轮（outcome_unknown 中断→一次宿主续轮，默认关，
	// 与 standardContinuation 同族不同触发源——后者管续跑通道可达性，本项
	// 管中断停轮后是否有兜底触发源消费恢复摘要）。
	{"interruptedAutoResume", LabTierOptional, []string{"interrupted_auto_resume"}, "automation"},
	// 任务 517：B1/B2/B3 三开关合并为「安全 / 成本控制」单键；三个 legacy 键
	// 仍渲染（迁移后读 false），归入本特性 renderKeys（task 449 先例）。
	// 任务 722：三个细粒度子开关（条件渲染，nil=跟随总开关不落盘）同归本卡。
	// tl1816：总开关键退役出 renderKeys；tl2041：合并键 decode-only 字段亦退役
	// （迁移链收编进 migrateSafetyCostControlMasterRetire 单函数），三子开关+
	// 三 legacy 键仍归本卡。
	// tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：主键退役随动挂
	// 已退役档（数据一致性修复；卡徽章由成员聚合面承载，UI 不变）。
	{"safetyCostControl", LabTierRetired, []string{"safety_idle_terminate", "safety_loop_streak_note", "safety_event_wait_recheck", "experimental_autonomous_idle_terminate", "experimental_loop_streak_note", "experimental_event_wait_recheck"}, "automation"},
	// tl1835：goalMode 激活确认弹窗（goal_budget_confirm，默认关）——弹窗行
	// 为挂「安全 / 成本控制」卡成员行（用户 20261127 指定归属）；关闭=激活
	// 直通现状（tl1312 默认 2M 不变）。可选档（不开启零行为）。
	{"goalBudgetConfirm", LabTierOptional, []string{"goal_budget_confirm"}, "automation"},
	// tl1933: subagentPolicy (experimental_subagent_policy) retired with the
	// three-tier delegation policy (constitution subtraction-first ruling).
	// ── memory-context（记忆/上下文，1 项；tl1193b 增 pinnedIndex）──────
	// tl-1193b：pinned 常驻层索引化（plan E，环境变量通道退役后落 config 实
	// 验段+实验室卡）。档位=未稳定——开启即换掉常驻层的注入契约（body 退
	// 出常驻转按需召回、预算换成条数上限），默认关=常驻注入与引入前逐字节
	// 一致（铁律 2）。boot 快照消费（capabilityGroups 先例），重启生效。
	// tl1487 八组：置顶记忆索引化未稳定→可选（用户 20261107 八组清单；前端同步）。
	// tl2039：可选→推荐（用户 20261205 图8 指令「设置为推荐」；前端注册表同步
	// 翻，562 双侧一致门禁；默认关语义不变——档位只表达成熟度）。
	// tl2041 D 段随件：owner 列补齐（memory 域，pinnedIndex 归置顶记忆索引化）。
	{"pinnedIndex", LabTierRecommended, []string{"experimental_pinned_index"}, "memory"},
	// ── efficiency（提效，11 项；任务 517 B3 并入 safetyCostControl；────
	//    任务 650：optimisticParallel 自自动化组迁入——减少写锁等待属提效）
	{"optimisticParallel", LabTierRecommended, []string{"optimistic_write", "experimental_bash_heavy_guard"}, "efficiency"}, // bash_heavy_guard 为 task 575 家族子键（815 补实验室入口：optimistic-parallel 卡成员行）
	{"budgetControl", LabTierRecommended, []string{"experimental_context_budget", "experimental_research_budget"}, "efficiency"},
	// tl1741→tl2002: compressOpt 卡承接 compact_model 家族子键（477 先例：
	// 同族键入条目键表，条目数不变）——compactModel 卡随 experimental_compact_model
	// 开关退役（tl2002 常驻化：冷压缩模型=模型偏好恒显项，键值 compact_model
	// 存续由本表登记保证，渲染面在 [agent] 固定键段）。
	{"compressOpt", LabTierRecommended, []string{"experimental_proactive_compact", "experimental_cold_cache_compact", "compact_model"}, "efficiency"},
	{"messageMerge", LabTierRecommended, []string{"collab_inbox_merge", "collab_guidance_merge"}, "efficiency"},
	{"quickCommands", LabTierRecommended, []string{"experimental_quick_commands"}, "efficiency"},
	{"highSpeedModel", LabTierOptional, []string{"experimental_high_speed_model"}, "efficiency"},
	{"compactionParallel", LabTierOptional, []string{"experimental_compaction_parallel"}, "efficiency"},
	// traceAsState 条目出表——tl1569 第4轮（2026-12-11 拍板）：[agent] 正式键
	// （trace_as_state，tl2041 迁移写实已 verified），摘实验徽章；键仍由
	// labSpecialKeys 登记（门禁扫描范围不变）。
	// 任务 707：压缩模型指定（经济模型压缩）。上下文治理卡内 compressOpt 下方；
	// 档位按任务书建议可选——不开启不影响体验，只影响成本。
	// tl2002：compactModel 卡随开关退役（experimental_compact_model 出表，
	// decode-only tombstone 保存掉行；compact_model 家族子键迁 compressOpt，
	// 冷压缩模型=模型偏好恒显项）。
	// tl1397（迭代一）：ranges 小段增量压缩——开启后压力事务改走
	// 「追加式小摘要」路径，近因细节从逐字退为摘要级，且高频小折的前缀缓存
	// 收益依赖 provider 缓存行为（tl1396 态③红线运行时兜底，破线回退全量）。
	// 默认关=压缩路径逐字节一致（铁律 2）。tl1957 收编阈值与 veto 两家族
	// 子键（477 先例：同族键入条目键表，条目数不变）。
	// 20261206（包141 随件）：徽章未稳定→推荐（用户 20261205 拍板「主动局部
	// 压缩的徽章等级提高到推荐」；仅展示档位，开关默认关与运行时门禁不变）。
	{"rangesCompact", LabTierRecommended, []string{"experimental_ranges_compact", "ranges_fold_threshold_tokens", "ranges_veto_cooldown_turns"}, "efficiency"},
	// tl1733：记忆注入瘦身总闸（提效组，可选档）。默认关=默认瘦身注入管线
	// （短行+零召回裁条带数据成熟期门槛+20K 字符预算，裁剪不落 IndexFrom 本
	// 体）；开启=应急旁路——背景索引段整体停注仅留 pinned，按需层（memory
	// search/read）不受影响。boot 快照消费（pinnedIndex 先例），重启生效。
	{"memoryIndexSlim", LabTierOptional, []string{"experimental_memory_index_slim"}, "efficiency"},
	// tl1419（迭代三）：模型驱动 ranges 折叠，未稳定档——ranges 通道上叠加
	// 新触发「发起源」（compress_ranges 工具，boot 门控注入，铁律 2 默认关
	// =模型可见面逐字节一致）；折叠仍走 tl1397 事务，判据硬闸不变，冷却由
	// 「单次收益限+滑动窗口」替代（约束①②）。窗口两键为家族子键（477
	// 先例）：参数化预留，调参等 tl1397 观测面出数。
	{"modelRangesCompact", LabTierUnstable, []string{"experimental_model_ranges_compact", "model_ranges_fold_window_minutes", "model_ranges_fold_window_max"}, "efficiency"},
	// tl1691：recall 回读工具注册（boot 门控注入，铁律 2 默认关=模型可见面
	// 逐字节一致）——折叠区按 #n 地址/关键词取回原文，每代预算 max(2000,
	// 窗口×10%)。摘要道下也可独立使用（tl1679 灰度①），未稳定档。
	{"recallTool", LabTierUnstable, []string{"experimental_recall_tool"}, "efficiency"},
	// tl1691：零摘要折叠道（live read at fold time，铁律 2 默认关=摘要路径
	// 逐字节一致）——折叠装 fold-<sha6> 指针+折叠工索引替代摘要请求，省
	// 全量 prefill 摘要调用（tl1679 实测 8~12万 in/次）；回读出口即上条
	// recall 工具。未稳定档（与 rangesCompact 同族不同道）。
	{"zeroSummaryCompact", LabTierUnstable, []string{"experimental_zero_summary_compact"}, "efficiency"},
	// tl1487 一组②：回答风格可选→推荐（用户 20261107 八组清单；前端同步）。
	{"outputStyle", LabTierRecommended, []string{"experimental_output_style_ui"}, "efficiency"},
	// tl1817：朗读 MiMo TTS 传输层（交互与呈现卡成员行，可选档，默认关=
	// 系统 TTS 逐字节一致；配 key+开开关才走 MiMo，失败自动降级回系统链）。
	{"mimoTts", LabTierOptional, []string{"experimental_mimo_tts"}, "efficiency"},
	// tl2473：对话内生图工具 generate_image 注册门（交互与呈现卡成员行，
	// 可选档，默认关=模型可见工具面逐字节一致；boot 快照，拨动重启生效）。
	{"imageGen", LabTierOptional, []string{"experimental_image_gen"}, "efficiency"},
	// tl2528：对话内语音合成工具 generate_speech 注册门（同卡成员行，可选档，
	// 默认关=模型可见工具面逐字节一致；boot 快照，拨动重启生效）。
	{"tts", LabTierOptional, []string{"experimental_tts"}, "efficiency"},
	{"cacheTuning", LabTierOptional, []string{"experimental_cache_tuning", "experimental_active_tab_resident"}, "efficiency"}, // resident 为 task 192/347 家族子键
	// tl1741：collabHub 条目随撤开关退役（用户 20261121 三拍）——协作中心
	// 入口常显，decode 侧 legacy 继承（task-856③）一并删除，deprecated 清单
	// 承接存量手写键。
	// 任务 705：超长跨会话消息自动折叠（默认关=全量展示）。展示类开关归提效
	// 组（同 messageMerge 的跨会话展示族先例）；原按 550 口径建议可选。
	// tl1741 注：宿主 sessionCollab 卡随撤开关移除，本成员行随之失去展示面
	// （键保持活键，config 手写可调；tl1741r2 卡体回归后恢复展示）。
	// 案C/tl1265 级升档（2026-11-27 用户拍板 A1 同意、A2 highSpeedModel 不升）：
	// 可选→推荐——长跨会话消息刷屏是协作高频痛点，关闭即体验缺口（前端同步）。
	{"sessionCollabAutoFold", LabTierRecommended, []string{"experimental_session_collab_auto_fold"}, "efficiency"},
	// ── ui（界面，16 项）────────────────────────────────────────
	// 任务 704：轨迹视图（DSH 同款可观测性视图，纯前端投影）。展示类开关按
	// 550 口径定档可选——不开启时标题栏与转录视图与引入前完全一致（铁律 2，
	// 默认关）。
	// tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：可选→推荐——第3轮
	// 「数据源未终态」前提解除（tl1173/tl1227 闭环），≥49 天零报障（前端同步）。
	{"trajectoryView", LabTierRecommended, []string{"experimental_trajectory_view"}, "ui"},
	// 任务 1165：流式滚动跟随改原生平滑动画（对齐 DSH ScrollFollow）。
	// tl1487 二组④：可选→推荐（用户 20261107 八组清单；前端同步）。
	{"smoothScrollFollow", LabTierRecommended, []string{"experimental_smooth_scroll_follow"}, "ui"},
	{"tabCompress", LabTierRecommended, []string{"experimental_tab_compress"}, "ui"},
	// 任务 826：左右边栏 hover 展开（300ms 防误触）+ 离开 15s 延时折叠（只回收
	// hover 自动展开，手动展开不回收）。两键左右独立（各写各的 setter），按 550
	// 口径定档可选——不开启时不渲染任何热区、不挂任何事件，左右栏行为与引入前
	// 完全一致（铁律 2，默认关）。
	// tl1487 二组②：左/右边栏悬停展开、对话权限下拉框、表格按栏宽换行
	// 可选→推荐（用户 20261107 八组清单；前端同步）。
	{"sidebarHoverLeft", LabTierRecommended, []string{"experimental_sidebar_hover_left"}, "ui"},
	{"sidebarHoverRight", LabTierRecommended, []string{"experimental_sidebar_hover_right"}, "ui"},
	// 任务 940：对话权限选择器形态二选一（composer 权限档位：按钮组 vs 下拉框，
	// zcode 同款下拉省空间）。
	{"approvalSelect", LabTierRecommended, []string{"experimental_approval_select"}, "ui"},
	// 任务 959 ①：对话 markdown 表格按栏宽自动换行（分栏拖窄后随新宽度
	// 重排，不再横向溢出）。
	{"tableWrap", LabTierRecommended, []string{"experimental_table_wrap"}, "ui"},
	// 任务 959 ②：composer 分栏发送目标选择器形态二选一（按钮组 vs 下拉框，
	// 复用 940 形态机制）。展示形态开关按 550 口径定档可选——不开启时
	// composer 发送目标区与引入前逐字节一致（铁律 2，默认关）。
	// tl1487 二组③：开启态下拉框位置改分栏下方（渲染面 Composer.tsx）。
	{"sendTargetSelect", LabTierOptional, []string{"experimental_send_target_select"}, "ui"},
	// tl1718：composer 工具组默认折叠（宽窗口同样折叠为单图标，工具全集在
	// 既有「⋯ 工具」二级菜单查看——复用窄宽折叠形态与入口，菜单本体零改动）。
	// 推荐档（工具栏常态占宽是 composer 宽度痛点，关闭即缺口持续存在）；
	// 默认关=宽度驱动的折叠行为与引入前逐字节一致（铁律 2）。纯前端门，
	// 设置保存即换态免重启。
	{"composerToolsFold", LabTierRecommended, []string{"experimental_composer_tools_fold"}, "ui"},
	// tl1855：startupSplash 条目随撤开关退役（用户 20261127 实验室清理令件①）
	// ——遮罩恒显，deprecated 清单承接存量手写键。
	// 任务 742：心跳任务后台化（默认关）。开启后心跳触发不进标签栏（复用 264
	// detached 语义，提交成功后 park）；原按 550 口径可选。
	// tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐——
	// 关闭则心跳 tab 常驻堆积，tab 拥挤痛点（tl264）复发，属体验缺口（前端同步）。
	{"heartbeatBackground", LabTierRecommended, []string{"experimental_heartbeat_background"}, "ui"},
	{"todoSidebar", LabTierRecommended, []string{"experimental_todo_sidebar"}, "ui"},
	{"promptHistoryPicker", LabTierRecommended, []string{"experimental_prompt_history_picker"}, "ui"},
	{"restartUpdate", LabTierRecommended, []string{"experimental_restart_update", "experimental_autonomous_update"}, "ui"}, // autonomous_update 为 task 254 家族子键
	// tl2053 B3：sessionWall 条目随撤开关退役——图墙恒开（命令面板「跳转会话」
	// 入口常在；前端注册表标注保留=图墙 pick 徽章面，feOnly 豁免）。
	// tl1741：workflowPanel 条目随撤开关退役（用户 20261121 三拍；工作流模板
	// 家族子键随之）——面板/模板常显，deprecated 清单承接存量键。
	// tl2053 B1（用户图4）：subagentPanel/subagentDetail 条目随「子代理」页
	// 整页移除退役——任务面板恒开、详情视图恒走增强形态，deprecated 清单
	// 承接存量键。
	// tl1487 二组⑤/⑥：任务完成摘要、自动加载更早消息可选→推荐（用户
	// 20261107 八组清单；前端同步）。
	{"completionSummary", LabTierRecommended, []string{"experimental_completion_summary"}, "ui"},
	{"autoLoadOlder", LabTierRecommended, []string{"experimental_auto_load_older"}, "ui"},
	// tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐——
	// 分栏是核心视图能力，关闭即能力缺失（recommended 定义），≥21 天零报障（前端同步）。
	{"splitView", LabTierRecommended, []string{"experimental_split_view"}, "ui"},
	// tl1487 三组②：草稿持久化、选区快捷操作可选→推荐（用户 20261107 八组
	// 清单；前端同步）。
	// tl2053 B2（用户图6）：draftPersistence/selectionActions 条目随「输入与
	// 选区」页整页移除退役——草稿持久化/选区快捷操作恒开，deprecated 清单
	// 承接存量键。
	{"questionSearch", LabTierRecommended, []string{"experimental_question_search"}, "ui"},
	// tl1487 四组：opencodeGoUsage 渲染表条目随「不提供开关、始终打开」移除
	// （config 键整链退役，存量键走 deprecated 清单）；前端注册表保留
	// recommended 展示行（783 成员行同 glmPlanUsage 口径，562 ③ feOnly 豁免）。
	// tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：可选→推荐——
	// 关闭即失去 submit_feedback 工具+意见箱面板，反馈闭环入口缺失；≥21 天零报障
	// （邻近 1494 属独立键 feedback_nudge，已 verified；前端同步）。
	{"feedback", LabTierRecommended, []string{"experimental_feedback", "experimental_feedback_nudge"}, "ui"}, // nudge 为 task 172 家族子键
	// 任务 1024：composer 草稿优化（改写按钮）。
	// tl1487 二组④：可选→推荐（用户 20261107 八组清单；前端同步）。
	{"draftRewrite", LabTierRecommended, []string{"experimental_draft_rewrite"}, "ui"},
	// tl1544：运行中编辑历史消息回溯重发（EditAndResend 原子编排的运行中入口）。
	// tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：可选→推荐——11-24
	// 采样点确证开启 17 天 ≥14，三面零报障（前端同步）。
	{"editResend", LabTierRecommended, []string{"experimental_edit_resend"}, "ui"},
	// ── observability（可观测性，2 项）───────────────────────────
	{"monitoring", LabTierRecommended, []string{"experimental_session_monitor", "experimental_perf_monitor", "experimental_heap_high_profile"}, "observability"}, // heap_high_profile 为 task 501 家族子键（rides perf_monitor）
	// tl2053 B1：subagentTps 条目随页移除退役——吞吐读数恒显（原「关闭只
	// 隐藏读数」分支删除）。
	// tl1746：任务面板（桌面内嵌只读直读 tasklist.db；铁律 2 默认关=命令面
	// 板/实验室两入口零渲染，tl serve/export/tl.py 三件套照常）。路径覆盖为
	// 家族子键（decision_pattern_file_path 先例）；未稳定档——一期纯只读
	// 无写路径，二期（项目分库+工具内嵌）候拍板。
	// tl1746 撤开关常开（1870）：面板无开关，卡仅保留 dbPath 家族子键（路径配置非开关）。
	{"tasklistPanel", LabTierUnstable, []string{"tasklist_db_path"}, "observability"},
	// ── dev-debug（开发调试，1 项）───────────────────────────────
	// tl1901（用户 20261130 四拍 / 宪法判据 D13）：恢复 CDP 调试端口开关——
	// 有本机攻击面且非普遍需求，默认关、归位「设置 → 本地服务」页（不进实验
	// 室），标识等级稳定（loopback-only 随机端口姿态不变）。
	// tl2054（用户 20261205 拍板删除档）：task-377 噪音门开关随功能整体退役出
	// 注册表（847 修法①③独立保留，报告行为与门无关）。
	// tl2061：cdp_debug_port 为家族子键（任务 790 acp_listen_port 先例）——
	// 0 = 随机回环端口（默认=现行为），1-65535 = 固定回环端口。
	{"cdpDebugPort", LabTierStable, []string{"experimental_cdp_debug_port", "cdp_debug_port"}, "dev-debug"},
	// ── storage（存储，4 项；846 增 homePointer，tl-1174 增 jsonlZstd，
	// tl1875 增 attachmentDetach 已随特性退役（tl1904 方案B彻底删，20261201）；
	// tl1569 第4轮：eventsRotation 出表）。
	// tl 1172：experimental_events_slim_oversize 以家族子键并入本卡（477
	// ask-timeout / 575 bash_heavy_guard 先例）——events 超限三级降级瘦身
	// （L1 折叠保留 10% 门槛；L2 整文件 zstd 归档无损可逆；L3 超大 tool 结果
	// 确定性裁剪头尾+标记），档位可选，默认关=超限且 fold 不回本的会话维持
	// 现状（left in place + WARN），铁律 2。
	// tl2059 曾把 experimental_events_aging_scan / _archive 两键随本卡家族
	// 子键登记（scan=观察档打点标记、archive=动作档 L2 zstd 归档，config-only
	// 手写键无实验室 tab 独立入口）；tl2279 转正批（用户 20261216 拍板 2B）
	// 两键随开关消亡出表——aging lane 达判据自动归档（挂 auto+cap 主门），
	// 存量手写键由 config_key_warn deprecated 清单承接。
	// tl1569 第4轮（2026-12-11 拍板）：eventsRotation 条目出表——
	// events_auto_rotation 参数驱动正式键恒开零报障，摘实验徽章；主键仍由
	// labSpecialKeys 登记，三 experimental_ 家族子键迁 labNonFeatureKeys 豁免表
	// （config-only 手写键，原即无实验室独立入口）。
	// tl1787 续作：pre-repair 分叉的后台元信息拼接（未稳定档，铁律 2 默认
	// 关=登记面与引入前逐字节一致）。挂在 events idle sweep tick 上的独立
	// pass（Task 945 后台机制族），故与 eventsRotation 同域相邻登记。
	{"prepairAutosplice", LabTierUnstable, []string{"experimental_prepair_autosplice"}, "storage"},
	// tl2024：checkpoint 外部改动漂移检测（读侧防线，未稳定档，铁律 2 默认
	// 关=load 路径零新增 IO）。storage 域相邻登记（与 eventsRotation/
	// prepairAutosplice 同为会话存储面）：判中只上浮提示不阻断任何行为，
	// 写路径零触碰。判据=形态层（checkpoint 解码 vs 事件重放 + mtime 联用），
	// 不含内容亲缘判断（tl2003 亲缘闸判例 #8294/#8457/tl1459）。
	{"checkpointDrift", LabTierUnstable, []string{"experimental_checkpoint_drift"}, "storage"},
	// tl1338（用户 2026-11-01 拍板）：未稳定→稳定。fork 已锁定 v3（916），卡内
	// 余项（v4/v5 迁移、扫描清理）皆迁移工具非实验能力。
	// tl1741：sessionStorage 档位条目随「稳定档不再提供开关」撤出实验室 UI
	// （sessionStore 卡内档位行移除，916 面板锁语义由迁移工具面延续）；键与
	// 四模式机制保留（916 宽容往返：已存 v4 档升级用户配置原样渲染，不替用户
	// 做降级决定），REASONIX_SESSION_STORAGE env override 语义不变。
	// 任务 846：配置数据目录可更改（home-pointer.json + 事务化迁移向导）。
	// 开关只守写路径（设置页入口+向导）；默认关=无入口、无指针文件=零行为。
	{"homePointer", LabTierUnstable, []string{"experimental_home_pointer"}, "storage"},
	// tl-1174：冷会话主转录整文件 zstd 压缩（热会话保持明文，冷读透明解压、
	// 恢复活跃时物化回明文）。存储优化型实验开关，档位=可选（用户 20261026 定：
	// 未来稳定后再考虑提升到推荐）——不开启时会话文件与引入前逐字节一致
	// （铁律 2，默认关）：不压、不建归档、无额外文件，空闲 sweep 每 tick
	// 现读开关（921 先例），翻转免重启。
	// tl1487 六组：冷会话 zstd 归档可选→推荐（用户 20261107 八组清单；前端同步）。
	{"jsonlZstd", LabTierRecommended, []string{"experimental_jsonl_zstd"}, "storage"},
	// ── infra（基础设施，5 项；785 退役 S1 常驻底座开关，790 增 acpListen，tl-1048 退役 zcodeTaskBus）──────
	// tl1741：runtimeReuse 条目随撤开关退役（用户 20261121 三拍）——复用池
	// 无条件启用，deprecated 清单承接存量手写键。
	// tl-1048：zcodeTaskBus 卡随 8787 任务总线退役（原 unstable，键 experimental_zcode_task_bus）。
	{"acpListen", LabTierUnstable, []string{"experimental_acp_listen", "acp_listen_port"}, "infra"}, // 任务 790：ACP 常驻监听（端口键为家族子键，仅开关开时生效）
	{"sessionCwdFollow", LabTierUnstable, []string{"experimental_session_cwd_follow"}, "infra"},     // 任务 545：会话 cwd 跟随，默认关新实验
	// tl1487 二组①：标签权限指示未稳定→可选（用户 20261107 八组清单；前端同步）。
	// tl1569 第4轮（2026-12-11 拍板 dec-63c3c85b04a1e611）：legacy key 随动挂
	// 已退役档（superseded by tab_permission_indicator，tl2041/tl1816 已
	// verified；新键落地前旧键仍生效，行为零变化）。
	{"tabModeTint", LabTierRetired, []string{"tab_permission_indicator", "experimental_tab_mode_tint"}, "infra"},                                                         // 任务 651：标签权限指示三档（badge|off|background），后者为 504 legacy 别名键
	{"orphanHandling", LabTierRecommended, []string{"experimental_orphan_handling", "experimental_orphan_lease_reclaim", "experimental_recovery_orphan_sweep"}, "infra"}, // 后两个为 task 449 迁移遗留键；任务 992：随复用池升推荐（用户 1018）
	// tl2493：localServer 条目随「本地服务」入口常显退役出表A（键消亡，
	// deprecated 承接；前端档位注册表同步退役，562 双侧门禁）。

	// ── tool-opt（工具优化，4 项；815 登记窗口：789 证据门宽松转正入表；
	//    943 族拆两卡：multiEditInjection 独立入表；979 capabilityGroups
	//    自 labNonFeatureKeys 豁免表转正入表）──
	{"toolOptimizations", LabTierRecommended, []string{"experimental_tool_optimizations"}, "tool-opt"}, // 任务 603：「工具优化」族首件（edit readBack + evidence gate 联动）；任务 783④：编辑读回（readBack）随 22.5 交付转正，未稳定→推荐（前端注册表同步升档，562 两侧一致断言守护）；任务 943：族拆两键后本键只管 readBack 面
	// 任务 789/815：编辑证据门宽松模式（工具优化卡成员行，未稳定档默认关）。
	// 789 先行（Go 侧开关+前端登记半程），815 登记窗口补齐设置页入口后转正入表。
	// tl1487 七组②：工具优化五项全部可选→推荐（用户 20261107 八组清单；前端同步）。
	{"editEvidenceRelaxed", LabTierRecommended, []string{"experimental_edit_evidence_relaxed"}, "tool-opt"},
	// 任务 943：multi_edit 直注独立卡（原族键第二效果拆出，可选档——550 口径：
	// 不开启只小幅影响，multi_edit 仍可经 use_capability 调用）。
	{"multiEditInjection", LabTierRecommended, []string{"experimental_multi_edit_injection"}, "tool-opt"},
	// tl2179：capabilityGroups（任务 979 入表条目）随开关退役出表——
	// experimental_capability_groups 键消亡（宪法 D13 判据一：稳定功能→删
	// 开关强制常开），能力组披露/session_hub 聚合/九件撤下三件全常开，无键
	// 可渲染。
	// tl-1218：multi_edit 三条增强（工具优化聚合页成员行，可选档，默认关
	// 重启生效）。①错误详情增强 ②证据门连坐收窄 ③跳过失败项模式。
	{"multiEditErrorDetail", LabTierRecommended, []string{"experimental_multi_edit_error_detail"}, "tool-opt"},
	{"multiEditEvidenceNarrow", LabTierRecommended, []string{"experimental_multi_edit_evidence_narrow"}, "tool-opt"},
	{"multiEditSkipFailed", LabTierRecommended, []string{"experimental_multi_edit_skip_failed"}, "tool-opt"},
	// ── network（网络，1 项）────────────────────────────────────
	// 任务 1056：网络重试预算分级（dial 短超时快退避 + MaxRetries/DialTimeout
	// 配置化 + 强制重解析 DNS + turn 级 wall-clock 上限）。未稳定档默认关——
	// 涉及全 provider 共享路径语义变更（retry.go 是 anthropic/openai/responses
	// 共用的 SendWithRetry  chokepoint），铁律 2：不开启时请求序列与失败语义
	// 与现状一致（[network.retry_budget] 默认不渲染任何非默认值）。
	{"networkRetryBudget", LabTierUnstable, []string{"network_retry_budget"}, "network"},
}

// labExemptKey：labNonFeatureKeys 的值结构——豁免理由 + 宪法 D13 owner。
// tl2041 D 段：owner=需要它的那类用户/维护域（判据 D13 口径），gate 断言
// 缺 owner 即红；reason 保留原豁免口径（为何非表A 46 项、无实验室卡）。
type labExemptKey struct {
	reason string
	owner  string
}

// labNonFeatureKeys：渲染表里存在、但不属于表A 46 项的实验室族键（豁免门禁，
// 逐键给理由；键消亡后应从此清单移除）。tl2041 D 段起每条目带 owner 列。
var labNonFeatureKeys = map[string]labExemptKey{
	"experimental_preapprove_managed":            {reason: "task 231/364 域：入口并入 autopilot 卡，非表A 46 项，不挂档位", owner: "autopilot 审批域（任务源消费方）"},
	"experimental_cascade_approval":              {reason: "task 225：派遣审批回投任务源（815 核验：sessionCollab 卡内行级开关已交付，非缺口；家族伴生行不挂独立徽章，621 附属行口径）", owner: "autopilot 派遣审批域"},
	"experimental_fallback_model":                {reason: "task 242：额度耗尽切 fallback_model（815 核验：722 点1 已迁 modelStrategy 卡行级开关+灯，非缺口；模型策略域伴生行不挂独立徽章）", owner: "模型策略域（额度耗尽切档用户）"},
	"experimental_collab_background_delivery":    {reason: "task 224：协作投递后台化——boot-resolved 服务端开关（collab_drain_gate.go：drain_inbox 注册与 pump 跳过均取 boot 快照，翻转重启才生效），config-only 是合理形态（815 定档不建卡）", owner: "协作投递泵（serve 域）"},
	"experimental_collab_admission_gate":         {reason: "tl1340：投递泵准入策略表代码门（来源×名单×@→三值确定性判定，先于模型语义层）+ 结构化决策日志 + 滞留 WARN——live 读每 pass 生效，判定只改路由不改消费权，config-only 手编键（默认关=泵逐字节旧行为）", owner: "协作投递泵路由（serve 域）"},
	"experimental_parallel_writer_readonly_bash": {reason: "task 573：并行 writer 只读 bash 回退（写隔离伴生开关，write_paths 象限自证能力，实验室 tab 无入口）", owner: "并行 writer 写隔离（自动化域）"},
	"experimental_gc_child_session":              {reason: "task 540：GC 远端派生子会话（serve 域开关，能力经 /capabilities 下发给 GrandCouncil 客户端，桌面实验室 tab 无入口）", owner: "GC/GrandCouncil 客户端（serve 域）"},
	"experimental_pending_cards":                 {reason: "task 408：异步决策点回访待批卡片（审批语义外的用户级记账，config.toml 开关，实验室 tab 无入口）", owner: "autopilot 异步决策回访域"},
	"experimental_general_purpose_subagent":      {reason: "task 632：通用型写者 profile 暴露开关（任务 632 交付，档位待用户定档后入表A；实验室 tab 暂无入口）", owner: "任务编排域（子代理 profile 用户）"},
	"experimental_effort_cross_model_map":        {reason: "tl 1169：切模型档位按相对位置映射（rank-based）的总闸——desktop 模型快路径消费，实验室 tab 暂无入口（手写 TOML 键；默认关=1161b 折叠行为不变）", owner: "desktop 模型快路径域（切模型用户）"},
	// ── tl1598 违宪审查 20261115 补账（违宪-1）：以下 11 键全部确立前引入、
	//    从未落任何登记表（三表并集对账 108-97=11，双周清账轮按表点名清不到）。
	//    逐键甄别后归本豁免表——全部为「无实验室设置页入口的手写 TOML /
	//    config-only 开关」（这正是它们此前漏账的原因：渲染表面看不到它们）。
	//    纯登记不动行为语义；7 个默认关键的转正/删除留双周清账轮按三终局裁。
	//    宪法 IV 门禁：TestExperimentalKeysAllRegisteredInLedgers——新增
	//    experimental_* 键不落三表之一即红；tl2041 D 段起缺 owner 同红。
	"experimental_ui_driver":                   {reason: "task 233：ui_interact 受控 UI 驱动工具（activate/click/type/key，agent 运行验证用）——高危能力须显式 opt-in，手写 TOML 键（无实验室 tab 入口）", owner: "自动化工具链（agent 运行验证）"},
	"experimental_event_trigger":               {reason: "task 230：事件触发引擎 live 消费者总闸（phase 1 引擎为库形态、无默认消费面，event_wait 不依赖它）——手写 TOML 键（无实验室 tab 入口）", owner: "事件引擎库消费者（phase 1 无默认面）"},
	"experimental_tool_flood_limit":            {reason: "task 243 A1：每回合工具调用上限（16，超限整批取消+结构化续跑提示）——单回合计数面（跨回合防重复归 storm breaker），手写 TOML 键（无实验室 tab 入口）", owner: "回合工具防刷（storm breaker 族）"},
	"experimental_session_control":             {reason: "task 274/tl1311：跨会话控制工具（stop/set_model fail-closed，中途回合拒绝换模型）——agent 工具注册面开关+能力组披露（capability/groups.go），手写 TOML 键（无实验室 tab 入口）", owner: "跨会话控制工具（自动化工具链）"},
	"experimental_gc_manage_sessions":          {reason: "task 911：GC 远端客户端分组名册管理（serve 域 boot-resolved 开关，能力经 /capabilities 下发给 GrandCouncil 客户端，桌面实验室 tab 无入口；gc_child_session 同族先例）", owner: "GC/GrandCouncil 客户端（serve 域）"},
	"experimental_curate_context":              {reason: "tl1378 增量1：curate_context 工具（模型把单条已处理工具结果置换为一行注记，prompt-cache 低温维护，补 fold 冷却窗空档）——模型可见面注册开关，手写 TOML 键（无实验室 tab 入口）", owner: "模型可见面（prompt-cache 维护）"},
	"experimental_review_hint":                 {reason: "tl1378 增量2：压缩审查提示层（按批量/增量阈值在工具结果后追加 advisory line，只提示不压缩）——宿主提示面开关，手写 TOML 键（无实验室 tab 入口）", owner: "宿主压缩审查提示面"},
	"experimental_subagent_messaging":          {reason: "task 616：子代理消息通道总闸（parent send_message 工具+桌面 subagent 面板 send box+mailbox 持久化）——默认开 nil=ON（用户 2026-10-08 裁定的 fork 默认关规则例外，见 config.go 字段注释），面板内嵌面无独立实验室卡", owner: "子代理消息通道（面板+mailbox 用户）"},
	"experimental_session_selfheal":            {reason: "task 1011：会话自愈修复动作（选中头被更长新链支配时切链+超窗投影本地瘦身，逐步备份可逆）——默认开 nil=ON（1010 检测常在、1011 只补修复），显式 false 回 1010 只读姿态；config-only 逃生阀键", owner: "会话自愈（投影修复）"},
	"experimental_session_reminders":           {reason: "task 1001：会话延时自提醒工具（session_remind set|cancel|list+到期注入+任务 579 空闲桥）——默认开 nil=ON（拍板 commit 9457057：纯增量实验默认开以便发现），工具注册面开关，无独立实验室卡", owner: "会话自提醒（定时注入用户）"},
	"experimental_reasoning_only_continuation": {reason: "tl1166：reasoning-only 终局修复（仅含推理的空答案回合一次提醒直答+双思考段合成展示，每回合有界）——默认开 nil=ON（只改已破回正常回合逐字节），经 ReasoningOnlyContinuationEnabled() helper 读；config-only 逃生阀键", owner: "推理空答案回合修复（长思考 provider 用户）"},
	"experimental_beacon_usage_signals":        {reason: "tl2122：既有 beacon counters 通道补采三匿名计数信号（panel_open / dock_tab / lab_nondefault_group），默认关（铁律 2），实验特性档位由 rx 拍板后入表A；零内容零路径仅 id+计数", owner: "可观测域（beacon 使用率遥测补采）"},
	"experimental_dev_notifications":           {reason: "tl2116：NAS 开发者通知+投票客户端（随机轮询+uuid 已读去重+动作闭集白名单+改票），默认关（铁律 2），实验特性档位与 DevNotificationsPanel 挂载入口均候 rx 拍板后入表A（UI 准则 9）；默认关=零轮询请求零调度", owner: "桌面开发者通知域（NAS 通知/投票用户）"},
	// tl1569 第4轮（2026-12-11 拍板）：eventsRotation 条目出表（摘实验徽章）——
	// 三 events 家族子键自 labFeatureTiers 迁入本豁免表（config-only 手写键，
	// 原即无实验室 tab 独立入口；键行为零变化）。
	"experimental_events_slim_oversize": {reason: "tl1172：events 超限三级降级瘦身 L1 门槛（fold 不回本的会话维持现状）——config-only 手写键，原随 eventsRotation 档位族，tl1569 出表后归位豁免", owner: "events 瘦身（会话存储域）"},
	// tl2041 墓碑清理批：experimental_safety_cost_control（tl1816）/
	// experimental_subagent_policy（tl1933）/ experimental_live_compact（tl1954）/
	// experimental_compact_model（tl2002）四键自 struct 退役（tombstone 窗口
	// 已过、保存掉行机制已验证）——豁免表条目随键消亡移除（表头口径「键消亡
	// 后应从此清单移除」），存量手写键由 config_key_warn deprecated 清单承接。
	// 任务 979：experimental_capability_groups 自本豁免表转正入表A——953/
	// 954/955 设置页入口补齐。tl2179：该键随开关退役整体消亡（表A 条目同批
	// 出表），存量手写键由 config_key_warn deprecated 清单承接。
	// tl2279 转正批：experimental_events_aging_scan/_archive 两键随 aging lane
	// 转正（达判据自动归档，用户 20261216 拍板 2B）自 struct 消亡——豁免表
	// 两行同批移除（同上口径），deprecated 清单承接存量手写键。
}

// labSpecialKeys：非 experimental_ 前缀、但属于实验室特性开关键的渲染键
// （连同 experimental_* 一起纳入门禁扫描范围）。tl2041 D 段起值为 owner 列
// （归属卡/域），gate 断言缺 owner 即红。
var labSpecialKeys = map[string]string{
	// tl1741："autopilot" 随撤开关出表（键退役，deprecated 清单承接）。
	"optimistic_write":      "optimisticParallel 卡（提效域）",
	"session_storage":       "sessionStorage（916 设置锁定，迁移工具面延续；storage 域）",
	"events_auto_rotation":  "已出表（tl1569 第4轮摘实验徽章；events 轮转参数键恒开，无实验室卡）",
	"collab_inbox_merge":    "messageMerge 卡（提效域）",
	"collab_guidance_merge": "messageMerge 卡（提效域）",
	"trace_as_state":        "已出表（tl1569 第4轮摘实验徽章；[agent] 正式键恒开，无实验室卡）",
	// 任务 707：compact_model 是压缩模型指定的偏好键（无 experimental_ 前缀的
	// 实验室特性键，随 compactModel 档位族登记）。
	"compact_model": "compressOpt 卡（提效域家族子键，tl2002 常驻化）",
	// 任务 722：安全/成本控制三个细粒度子开关（无 experimental_ 前缀的实验室
	// 特性键，随 safetyCostControl 档位族登记；条件渲染——nil=跟随总开关不落盘）。
	"safety_idle_terminate":     "safetyCostControl 卡（722 子开关）",
	"safety_loop_streak_note":   "safetyCostControl 卡（722 子开关）",
	"safety_event_wait_recheck": "safetyCostControl 卡（722 子开关）",
	// 任务 651：tab 权限指示三档键（无 experimental_ 前缀的实验室特性键，
	// 随 tabModeTint 档位族登记）。
	"tab_permission_indicator": "tabModeTint 卡（infra 域）",
	// 任务 790：ACP 常驻监听端口键（无 experimental_ 前缀的实验室特性键，
	// 随 acpListen 档位族登记；0 = 默认 8790）。
	"acp_listen_port": "acpListen 卡（infra 域家族子键）",
	// tl2061：CDP 调试端口偏好键（无 experimental_ 前缀的实验室特性键，随
	// cdpDebugPort 档位族登记；0 = 随机回环端口，1-65535 = 固定回环端口）。
	"cdp_debug_port": "cdpDebugPort 卡（dev-debug 域家族子键）",
	// 任务 801：决策模式固化链三键（无 experimental_ 前缀的实验室特性键，
	// 随 decisionPatterns 档位族登记：文件位置/整合阈值/跳过人工批准）。
	"decision_pattern_file_path":    "decisionPatterns 卡（自动化域家族子键）",
	"decision_pattern_threshold":    "decisionPatterns 卡（自动化域家族子键）",
	"decision_pattern_auto_approve": "decisionPatterns 卡（自动化域家族子键）",
	// tl2462：stalled_intent_nudge / standard_continuation 两登记条目随键
	// 退役摘除（恒开无 UI；deprecatedConfigKeys 承接存量手写键 WARN）。
	// tl 1105：interrupted_auto_resume 是中断自动续轮的实验室特性键
	// （无 experimental_ 前缀，随 interruptedAutoResume 档位族登记）。
	"interrupted_auto_resume": "interruptedAutoResume 卡（自动化域）",
	// tl2448 段3：sessionCollab 两家族子键（非 experimental_ 前缀，随
	// sessionCollab 档位族登记——task 264 后台化/task 530 回执提醒）。
	"session_collab_background":  "sessionCollab 卡（automation 域家族子键，task 264）",
	"session_collab_reply_nudge": "sessionCollab 卡（automation 域家族子键，task 530）",
	// 任务 1056：network_retry_budget 是 [network.retry_budget] 实验室特性键
	// （无 experimental_ 前缀，随 networkRetryBudget 档位族登记）。
	"network_retry_budget": "networkRetryBudget 卡（网络域）",
	// tl1835：goal_budget_confirm 是 goalMode 激活确认弹窗的实验室特性键
	// （无 experimental_ 前缀，随 goalBudgetConfirm 档位族登记）。
	"goal_budget_confirm": "goalBudgetConfirm 卡（自动化域）",
}

// RenderTOML renders the config as annotated TOML in the `reasonix setup` house style:
// comments preserved, system_prompt as a multi-line string, helpful hints. The
// output round-trips back through Load (see render_test.go).
func RenderTOML(c *Config) string {
	return RenderTOMLForScope(c, RenderScopeFull)
}

// RenderTOMLForScope renders an annotated TOML file for a specific persistence
// target. User configs can carry desktop and account-level preferences; project
// reasonix.toml stays focused on project behavior and intentionally excludes
// desktop-only preferences.
func RenderTOMLForScope(c *Config, scope RenderScope) string {
	if c == nil {
		c = Default()
	}
	switch scope {
	case RenderScopeUser, RenderScopeProject:
	default:
		scope = RenderScopeFull
	}
	if scope == RenderScopeProject {
		c = projectScopedConfigForRender(c)
	}
	defaults := Default()
	var b strings.Builder

	b.WriteString("# Reasonix configuration.\n")
	fmt.Fprintf(&b, "# Resolution order: flag > ./reasonix.toml > %s > built-in defaults.\n", userConfigDisplayPath())
	b.WriteString("# Fields marked user/global only are not overridden by ./reasonix.toml.\n")
	b.WriteString("# Secrets are named via api_key_env and stored in Reasonix's global .env; never put keys here.\n\n")

	fmt.Fprintf(&b, "config_version = %d   # schema marker for diagnostics; old versions may ignore it\n", configVersion(c))
	fmt.Fprintf(&b, "default_model = %q\n", c.DefaultModel)
	// Conversation store mode (task 155). Rendered unconditionally: it lives on
	// the top-level Config rather than [desktop], and a hand-added line used to be
	// dropped by the next settings save. 任务 916：设置面板锁定 v3_only（v4/v5
	// 档入口禁用），注释仍列全四档——已存 v4 档的配置必须原样渲染往返，
	// 不得因锁定被改写。
	fmt.Fprintf(&b, "session_storage = %q   # v3_only (default, settings-locked per task 916) | dual_write_read_v3 | dual_write_read_v4 | v4_only (needs a restart)\n", SessionStorageMode(c))
	// Automatic event-log rotation gate + thresholds (task 333). Rendered
	// unconditionally for the same reason as session_storage above: top-level
	// scalars dropped from this table are silently lost on the next save.
	fmt.Fprintf(&b, "events_auto_rotation = %q   # off | manual (default) | auto — oversized event-log rotation gate\n", EventsAutoRotationMode(c))
	fmt.Fprintf(&b, "events_rotation_factor = %.1f   # auto only: rotate above this multiple of live content (2-16)\n", EventsRotationFactor(c))
	fmt.Fprintf(&b, "events_rotation_cap_mb = %d   # auto only: rotate above this many MiB (0 = off); thresholds OR together\n", EventsRotationCapMB(c))
	if c.Language != "" {
		fmt.Fprintf(&b, "language      = %q   # ui/model language; empty = auto-detect from $LANG / $REASONIX_LANG\n", c.Language)
	} else {
		b.WriteString("# language      = \"zh\"   # ui/model language; empty = auto-detect from $LANG / $REASONIX_LANG\n")
	}
	if scope != RenderScopeProject {
		fmt.Fprintf(&b, "credentials_store = %q   # legacy compatibility; provider keys are saved in Reasonix's global .env\n", normalizeCredentialsStore(c.CredentialsStore))
	}
	renderHistorySearchConfig(&b, c, scope)
	b.WriteString("\n")
	if shouldRenderUI(c, defaults, scope) {
		b.WriteString("[ui]\n")
		fmt.Fprintf(&b, "theme = %q   # auto|dark|light; CLI colors only; REASONIX_THEME can override per run\n", c.UITheme())
		if style := c.UIThemeStyle(); style != "" {
			fmt.Fprintf(&b, "theme_style = %q   # CLI accent palette; REASONIX_THEME_STYLE can override per run\n", style)
		} else {
			b.WriteString("# theme_style = \"graphite\"   # graphite|aurora|slate|carbon|nocturne|amber and legacy aliases\n")
		}
		if layout := c.UIShortcutLayout(); layout != "classic" {
			fmt.Fprintf(&b, "shortcut_layout = %q   # classic|desktop; compatibility setting; Shift+Tab toggles Plan, Ctrl+Y toggles YOLO\n", layout)
		} else {
			b.WriteString("# shortcut_layout = \"desktop\"   # classic|desktop; compatibility setting; Shift+Tab toggles Plan, Ctrl+Y toggles YOLO\n")
		}
		if strings.TrimSpace(c.UI.CursorShape) != "" {
			fmt.Fprintf(&b, "cursor_shape = %q   # block|underline|bar; text input cursor shape\n", c.UICursorShape())
		} else {
			b.WriteString("# cursor_shape = \"bar\"   # block|underline|bar; text input cursor shape\n")
		}
		if strings.TrimSpace(c.UI.CloseBehavior) != "" && scope == RenderScopeProject {
			fmt.Fprintf(&b, "close_behavior = %q   # legacy desktop close behavior; prefer [desktop].close_behavior in user config\n", c.DesktopCloseBehavior())
		}
		if c.UI.ShowReasoning {
			b.WriteString("show_reasoning = true   # CLI: show thinking text by default; false = collapsed (toggle with Ctrl+O)\n")
		} else {
			b.WriteString("# show_reasoning = true   # CLI: show thinking text by default; false = collapsed (toggle with Ctrl+O)\n")
		}
		fmt.Fprintf(&b, "show_turn_usage = %v   # CLI/TUI: show per-request token and cost receipts in the transcript\n", c.UI.ShowTurnUsage)
		b.WriteString("\n")
	}

	if scope != RenderScopeProject {
		b.WriteString("[desktop]\n")
		if lang := c.DesktopLanguage(); lang != "" {
			fmt.Fprintf(&b, "language = %q   # desktop UI language; empty/auto = browser/OS auto-detect\n", lang)
		} else {
			b.WriteString("# language = \"zh\"   # desktop UI language; empty/auto = browser/OS auto-detect\n")
		}
		// Legacy desktop.currency is still emitted when set so older binaries keep
		// reading the preference; new writers also own [billing].display_currency.
		if currency := c.DesktopCurrency(); currency != "" {
			fmt.Fprintf(&b, "currency = %q   # legacy display currency; prefer [billing].display_currency\n", currency)
		}
		fmt.Fprintf(&b, "layout_style = %q   # desktop layout: workbench|classic; retired creation reads as workbench (tl1450)\n", c.DesktopLayoutStyle())
		fmt.Fprintf(&b, "theme = %q   # desktop only: auto|dark|light\n", c.DesktopTheme())
		fmt.Fprintf(&b, "terminal_theme = %q   # integrated terminal: auto|dark|light; auto follows the desktop app\n", c.DesktopTerminalTheme())
		if style := c.DesktopThemeStyle(); style != "" {
			fmt.Fprintf(&b, "theme_style = %q   # desktop accent palette\n", style)
		} else {
			b.WriteString("# theme_style = \"graphite\"   # graphite|aurora|slate|carbon|nocturne|amber and legacy aliases\n")
		}
		if opener := c.DesktopExternalOpener(); opener != "" {
			fmt.Fprintf(&b, "external_opener = %q   # desktop Open control: installed application id\n", opener)
		} else {
			b.WriteString("# external_opener = \"vscode\"   # desktop Open control: installed application id\n")
		}
		fmt.Fprintf(&b, "close_behavior = %q   # desktop: quit|background when the window close button is clicked\n", c.DesktopCloseBehavior())
		fmt.Fprintf(&b, "status_bar_style = %q   # desktop: icon|text metric labels in the bottom status bar\n", c.DesktopStatusBarStyle())
		b.WriteString("status_bar_style_initialized = true   # icon default upgrade applied; preserve later user choices\n")
		fmt.Fprintf(&b, "status_bar_items = %s   # desktop: ordered visible bottom status bar items\n", renderStringArray(c.DesktopStatusBarItems()))
		fmt.Fprintf(&b, "default_tool_approval_mode = %q   # desktop: Ask/Auto/YOLO default for newly-created sessions\n", c.DesktopDefaultToolApprovalMode())
		// tl1741：autopilot 主键随撤开关退役，渲染行删除——新会话一律默认
		// unattended（desktopAutopilotDefaults 护栏：无有效 max_runtime 仍拒绝
		// 降级为关）。子键块（ask-timeout / batch / authorize_* / ask_round_limit）
		// 保留：活键，条件渲染语义不变。
		if strings.TrimSpace(c.Desktop.AutopilotMaxRuntime) != "" || strings.TrimSpace(c.Desktop.AutopilotApprovalGrace) != "" || c.Desktop.ExperimentalAutopilotAskTimeout || c.Desktop.AutopilotAskWaitSeconds != 0 || c.Desktop.ExperimentalAutopilotAskAutoContinue || c.AutopilotBatchContextLevel() != "" || strings.TrimSpace(c.Desktop.AutopilotBatchPlan) != "" || c.Desktop.AuthorizeOutboundSend || c.Desktop.AuthorizeDataMigrationDelete || c.Desktop.AuthorizeDestructiveChange || c.Desktop.AuthorizeNewTechRoute || c.Desktop.AuthorizePaidQuotaAlloc || c.Desktop.ExperimentalAskRoundLimit || c.Desktop.AskRoundLimit != 0 {
			if runtime := strings.TrimSpace(c.Desktop.AutopilotMaxRuntime); runtime != "" {
				fmt.Fprintf(&b, "autopilot_max_runtime = %q   # desktop: wall-clock bound for an unattended run, e.g. 8h\n", runtime)
			}
			if grace := strings.TrimSpace(c.Desktop.AutopilotApprovalGrace); grace != "" {
				fmt.Fprintf(&b, "autopilot_approval_grace = %q   # desktop: wait for a human this long before the reviewer decides\n", grace)
			}
			// Task 477: the ask-timeout sub-option rides the same block — the
			// switch is opt-in (default off) and the seconds dial is only
			// meaningful while it is on; 0/absent keeps the built-in 15s.
			if c.Desktop.ExperimentalAutopilotAskTimeout || c.Desktop.AutopilotAskWaitSeconds != 0 {
				fmt.Fprintf(&b, "experimental_autopilot_ask_timeout = %v   # desktop: an unattended run answers a timed-out high-risk ask with a refusal and continues, instead of the terminal stop (task 477)\n", c.Desktop.ExperimentalAutopilotAskTimeout)
				if c.Desktop.AutopilotAskWaitSeconds != 0 {
					fmt.Fprintf(&b, "autopilot_ask_wait_seconds = %d   # desktop: ask-timeout wait in seconds, 1..3600; 0/absent = 15 (task 477)\n", c.Desktop.AutopilotAskWaitSeconds)
				}
			}
			// Task 544: the ask auto-continue sub-option rides the same block.
			// Opt-in (default off) and independent of the 477 pair: it renders
			// whenever it is on, even with the timeout pair absent.
			if c.Desktop.ExperimentalAutopilotAskAutoContinue {
				fmt.Fprintf(&b, "experimental_autopilot_ask_auto_continue = %v   # desktop: a turn that stops right after an ask was answered is resumed once with the recorded decision (task 544)\n", c.Desktop.ExperimentalAutopilotAskAutoContinue)
			}
			// 任务 1084：高风险操作授权清单 + 决策模式二级授权 + ask 轮次
			// 上限。默认全不勾（= 五类全要问，保守）；勾选 = 授权 = 该类免
			// ask 直接执行。
			if c.Desktop.AuthorizeOutboundSend {
				fmt.Fprintf(&b, "authorize_outbound_send = %v   # desktop: 对外发送（邮件/公开发布/对外消息）已授权，免 ask 直接执行（task 1084）\n", c.Desktop.AuthorizeOutboundSend)
			}
			if c.Desktop.AuthorizeDataMigrationDelete {
				fmt.Fprintf(&b, "authorize_data_migration_delete = %v   # desktop: 数据迁移与删除已授权，免 ask 直接执行（task 1084）\n", c.Desktop.AuthorizeDataMigrationDelete)
			}
			if c.Desktop.AuthorizeDestructiveChange {
				fmt.Fprintf(&b, "authorize_destructive_change = %v   # desktop: 破坏性变更（覆盖未提交/强推）已授权，免 ask 直接执行（task 1084）\n", c.Desktop.AuthorizeDestructiveChange)
			}
			if c.Desktop.AuthorizeNewTechRoute {
				fmt.Fprintf(&b, "authorize_new_tech_route = %v   # desktop: 新技术路线选择已授权，免 ask 直接执行（task 1084；判定可靠性低）\n", c.Desktop.AuthorizeNewTechRoute)
			}
			if c.Desktop.AuthorizePaidQuotaAlloc {
				fmt.Fprintf(&b, "authorize_paid_quota_alloc = %v   # desktop: 付费额度分配已授权，免 ask 直接执行（task 1084；判定可靠性低）\n", c.Desktop.AuthorizePaidQuotaAlloc)
			}
			if c.Desktop.ExperimentalAskRoundLimit {
				fmt.Fprintf(&b, "experimental_ask_round_limit = %v   # desktop: ask 轮次上限实验开关（task 1084）\n", c.Desktop.ExperimentalAskRoundLimit)
			}
			if c.Desktop.AskRoundLimit != 0 {
				fmt.Fprintf(&b, "ask_round_limit = %d   # desktop: ask 轮次上限，0=无限制，有效值 0 或 2..100；1 非法（task 1084）\n", c.Desktop.AskRoundLimit)
			}
			// Task 394: batch-round context injection rides the same block.
			// Off (the default) writes nothing — an untouched config stays
			// byte-identical; the plan path renders only while set.
			if level := c.AutopilotBatchContextLevel(); level != "" {
				fmt.Fprintf(&b, "experimental_autopilot_batch_context = %q   # desktop: unattended rounds carry a compact batch-context header: minimal (batch id + chain tail + open threads) | full (adds conventions and acceptance reminders); off/absent = no injection (task 394)\n", level)
			}
			if plan := strings.TrimSpace(c.Desktop.AutopilotBatchPlan); plan != "" {
				fmt.Fprintf(&b, "autopilot_batch_plan = %q   # desktop: batch plan file whose reasonix-batch-manifest section feeds the header (task 394)\n", plan)
			}
		}
		fmt.Fprintf(&b, "check_updates = %v   # desktop: check for new versions on startup\n", c.DesktopCheckUpdates())
		// Experimental switches are rendered unconditionally, for the same reason the
		// autopilot block above is explicit: this renderer writes a fixed key set, so a
		// key it does not list is dropped on save and the settings switch flips straight
		// back to off. Both experiment switches shipped broken until 2026-09-15 (task
		// 81's restart-and-update and task 123's session monitor could never be enabled).
		fmt.Fprintf(&b, "experimental_restart_update = %v   # desktop: show the restart-and-update action (task 81)\n", c.Desktop.ExperimentalRestartUpdate)
		// Task 514: the selection quick-actions key moved to the [agent] block
		// below. It used to render here under [desktop] while the field lives
		// on the Agent struct, so the decoder silently dropped the line and the
		// settings switch flipped straight back to off on every reload.
		if dir := strings.TrimSpace(c.Desktop.StagingDir); dir != "" {
			fmt.Fprintf(&b, "staging_dir = %q   # desktop: fast-switch staging override (task 381); empty = the default staging directory\n", dir)
		}
		fmt.Fprintf(&b, "experimental_autonomous_update = %v   # desktop: register the agent restart_update tool (task 254; boot snapshot)\n", c.Desktop.ExperimentalAutonomousUpdate)
		fmt.Fprintf(&b, "autonomous_update_resume = %q   # desktop: auto-resume after an update restart: off | goal_autopilot | all (task 254)\n", c.AutonomousUpdateResumeMode())
		fmt.Fprintf(&b, "autopilot_proxy_scope = %q   # desktop: autopilot proxy-approval scope: related (level 1) | all (level 2) (task 388)\n", c.AutopilotProxyScopeLevel())
		if p := strings.TrimSpace(c.Desktop.AutopilotProxyManifest); p != "" {
			fmt.Fprintf(&b, "autopilot_proxy_manifest = %q   # desktop: natural-language allow/deny manifest for the proxy reviewer (task 388)\n", p)
		}
		// Task 277: same fixed-key-set rule — a missing line would flip the
		// switch back to off on the next save (the 81/123 lesson).
		fmt.Fprintf(&b, "update_chime = %v   # desktop: play the update-complete chime on the first launch after a version swap (task 277; 10 s hard cap, cut on mouse movement — task 678)\n", c.Desktop.UpdateChime)
		// Task 512: same rule — an unlisted tune would reset to nokia on every
		// save. Normalized (empty/unknown reads nokia); the frontend falls back
		// from mario to nokia in public builds (Nintendo asset compiled out).
		fmt.Fprintf(&b, "update_chime_tune = %q   # desktop: update-chime melody: nokia | mario (task 512)\n", c.UpdateChimeTuneMode())
		// Task 670: fixed-key-set rule — unlisted fork-notice keys would be
		// dropped on every save, silently re-arming the dialog (muted lost)
		// or re-prompting the same version (last-version lost).
		fmt.Fprintf(&b, "fork_notice = %v   # desktop: fork first-launch notice dialog, on by default (task 670, user ruling)\n", c.DesktopForkNoticeEnabled())
		fmt.Fprintf(&b, "fork_notice_muted = %v   # desktop: fork notice 「下次不提醒」 user preference (task 670)\n", c.Desktop.ForkNoticeMuted)
		fmt.Fprintf(&b, "fork_notice_last_version = %q   # desktop: version tree the fork notice last fired for (task 670)\n", c.Desktop.ForkNoticeLastVersion)
		fmt.Fprintf(&b, "experimental_session_monitor = %v   # desktop: left-rail session monitor board (task 123)\n", c.Desktop.ExperimentalSessionMonitor)
		fmt.Fprintf(&b, "experimental_split_view = %v   # desktop: tab-bar split view (task 70-1)\n", c.Desktop.ExperimentalSplitView)
		// Task 856: fixed-key-set rule — an unlisted key would be dropped on
		// every save. The unified collaboration-hub switch (856 ③: mail-inbox +
		// tl1741：experimental_collab_hub 渲染行随撤开关退役（入口常显，
		// deprecated 清单承接存量键）。
		// Task 705: fixed-key-set rule (same as above) — the fold switch must
		// survive every settings save.
		fmt.Fprintf(&b, "experimental_session_collab_auto_fold = %v   # desktop: fold over-long cross-session messages into a summary bar (task 705; off = render in full)\n", c.Desktop.ExperimentalSessionCollabAutoFold)
		// Task 704: fixed-key-set rule (same as above) — the trajectory view
		// switch must survive every settings save.
		fmt.Fprintf(&b, "experimental_trajectory_view = %v   # desktop: topicbar transcript|trajectory view switch + trajectory surface (task 704; off = transcript only)\n", c.Desktop.ExperimentalTrajectoryView)
		// tl1746 撤开关常开（1870）：面板开关渲染行随撤——面板恒在（读库恒 mode=ro）；
		// 存量 experimental_tasklist_panel 键由 config_key_warn deprecated 承接。
		// tl1796 r2：experimental_autopilot_composer 渲染行随撤开关退役
		// （autopilot 档恒显，deprecated 清单承接存量键；tl1741 collab_hub 同款）。
		// tl1746: conditionally rendered — written only once the override is
		// set (staging_dir precedent); empty = the built-in default under the
		// global workspace. Read-only consumption regardless of the value.
		if p := c.Desktop.TasklistDBPath; p != "" {
			fmt.Fprintf(&b, "tasklist_db_path = %q   # desktop: tasklist database the panel reads (tl1746 phase 1, read-only; empty = built-in default)\n", p)
		}
		// tl1875: attachment detach lab switch 已随特性退役（tl1904 方案B，20261201）。
		fmt.Fprintf(&b, "experimental_feedback = %v   # desktop: agent submit_feedback tool + feedback inbox panel (task 121)\n", c.Desktop.ExperimentalFeedback)
		// Task 172: fixed-key-set rule — an unlisted key would be dropped on
		// every save and the touchpoint switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_feedback_nudge = %v   # desktop: feedback touchpoints — invite after a completed turn (T1) + steer note (T2); parent experimental_feedback wins (task 172)\n", c.Desktop.ExperimentalFeedbackNudge)
		fmt.Fprintf(&b, "experimental_parallel_full_access = %v   # desktop: trust managed worktree roots as write surfaces (task 127); env REASONIX_PARALLEL_FULL_ACCESS=1 also enables\n", c.Desktop.ExperimentalParallelFullAccess)
		fmt.Fprintf(&b, "experimental_todo_sidebar = %v   # desktop: right-dock todo tab + tab visibility/wrap settings (task 259; boot snapshot)\n", c.Desktop.ExperimentalTodoSidebar)
		// Task 495: fixed-key-set rule - an unlisted key would be dropped on every
		// save and the switch would flip itself back off (81/123 lesson).
		// tl2053 B1：本键写出行随字段退役删除——恒开/恒显，fixed-key-set 渲染下次保存掉行（deprecated 清单承接存量键）。
		// Task 261: fixed-key-set rule - an unlisted key would be dropped on every
		// save and the switch would flip itself back off (81/123 lesson).
		fmt.Fprintf(&b, "experimental_prompt_history_picker = %v   # desktop: composer clock-icon history picker + narrowed ArrowUp trigger (task 261; boot snapshot)\n", c.Desktop.ExperimentalPromptHistoryPicker)
		// Task 505: fixed-key-set rule - an unlisted key would be dropped on every
		// save and the switch would flip itself back off (81/123 lesson).
		// tl2053 B3：experimental_session_wall 写出行随字段退役删除——图墙恒开，保存掉行。
		// Task 506: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123 lesson).
		fmt.Fprintf(&b, "experimental_tab_compress = %v   # desktop: tiered tab-width reduction once >8 tabs are open, floor 84px (task 506; settings save re-applies, no restart)\n", c.Desktop.ExperimentalTabCompress)
		// Task 742: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123 lesson).
		fmt.Fprintf(&b, "experimental_heartbeat_background = %v   # desktop: heartbeat runs open the topic tab only to submit the prompt, then park it detached (task 264 semantics) — the tab is removed from the strip when the run finishes instead of staying (task 742; default off = pre-742 visible-tab behaviour; engine reads at call time, next run applies)\n", c.Desktop.ExperimentalHeartbeatBackground)
		// tl2053 B1：本键写出行随字段退役删除——恒开/恒显，fixed-key-set 渲染下次保存掉行（deprecated 清单承接存量键）。
		// Task 826: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123
		// lesson). Off renders no hover zone at all (铁律 2 zero regression).
		fmt.Fprintf(&b, "experimental_sidebar_hover_left = %v   # desktop: left-sidebar hover-to-expand (300ms mis-touch guard) + fold back 15s after the pointer leaves, reclaiming only hover-made expansions (task 826; settings save re-applies, no restart)\n", c.Desktop.ExperimentalSidebarHoverLeft)
		fmt.Fprintf(&b, "experimental_sidebar_hover_right = %v   # desktop: right-dock hover-to-expand, same guard and 15s delayed re-collapse; independent of the left switch (task 826; settings save re-applies, no restart)\n", c.Desktop.ExperimentalSidebarHoverRight)
		// 任务 940: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123
		// lesson). Off keeps the composer permission button group byte-for-byte.
		fmt.Fprintf(&b, "experimental_approval_select = %v   # desktop: composer permission-tier picker form — off (default) = segmented ask/auto/yolo(/autopilot) button group, on = compact dropdown (zcode-style, saves composer-row space) (task 940; settings save re-applies, no restart)\n", c.Desktop.ExperimentalApprovalSelect)
		// 任务 959 ①: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123
		// lesson). Off keeps the wide-table horizontal-scroll layout
		// byte-for-byte (铁律 2 zero regression).
		fmt.Fprintf(&b, "experimental_table_wrap = %v   # desktop: transcript markdown-table re-flow — off (default) = wide tables keep max-content width with horizontal scroll, on = tables wrap cells to the current pane width (narrowed split re-flows) (task 959; settings save re-applies, no restart)\n", c.Desktop.ExperimentalTableWrap)
		// 任务 959 ②: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123
		// lesson). Off keeps the three-button group byte-for-byte (铁律 2).
		fmt.Fprintf(&b, "experimental_send_target_select = %v   # desktop: composer split-pane send-target picker form — off (default) = segmented left/right/both button group, on = compact dropdown (task-940 form mechanism reused) (task 959; settings save re-applies, no restart)\n", c.Desktop.ExperimentalSendTargetSelect)
		// tl 1165: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123
		// lesson). Off keeps every streaming tail write byte-for-byte (铁律 2).
		fmt.Fprintf(&b, "experimental_smooth_scroll_follow = %v   # desktop: smooth streaming scroll follow — off (default) = instant per-write tail positioning exactly as before, on = native smooth scrollTo behind the DSH ScrollFollow guards (outstanding-target gate, reader-gesture cancel, reduced-motion instant fallback) (tl 1165; settings save re-applies, no restart)\n", c.Desktop.ExperimentalSmoothScrollFollow)
		// tl1718: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123
		// lesson). Off keeps the width-driven fold byte-for-byte (铁律 2).
		fmt.Fprintf(&b, "experimental_composer_tools_fold = %v   # desktop: composer tools fold as the default state — off (default) = fold driven by width only (narrow ≤559px folds, wide never folds), on = the four buttons (emoji/screenshot/history/rewrite) stay folded into the existing ⋯ menu at any width, same entry and items (tl1718; settings save re-applies, no restart)\n", c.Desktop.ExperimentalComposerToolsFold)
		// tl1855：experimental_startup_splash 渲染行随撤开关退役（遮罩恒显，
		// deprecated 清单承接存量键）。
		// tl1741：experimental_workflow_panel / experimental_workflow_templates
		// 渲染行随撤开关退役（面板/模板常显，deprecated 清单承接存量键）。
		// Task 651: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the setting would flip itself back (81/123 lesson).
		// The resolved indicator renders so the saved value round-trips even
		// when it came from the legacy alias below.
		fmt.Fprintf(&b, "tab_permission_indicator = %q   # desktop: how a tab announces its permission tier — badge (default) | off | background (10%% tint, same colour tokens as the badges) (task 651; settings save re-applies, no restart)\n", c.TabPermissionIndicatorResolved())
		// Task 504: same fixed-key-set rule — an unlisted key is dropped on
		// every save and the switch would flip itself back off (81/123 lesson).
		// Legacy alias since 651: only read while tab_permission_indicator is
		// unset, still rendered (449 precedent) so an older binary reading
		// this file keeps its state instead of a stale off.
		fmt.Fprintf(&b, "experimental_tab_mode_tint = %v   # desktop: legacy key (task 504), superseded by tab_permission_indicator (task 651; only read while the new key is empty)\n", c.Desktop.ExperimentalTabModeTint)
		// Task 265 lab intake: render-surface features, nil-means-on pointers.
		fmt.Fprintf(&b, "experimental_question_search = %v   # desktop: topic-bar search-my-questions entry (task 265; boot snapshot)\n", c.DesktopQuestionSearchEnabled())
		// tl2053 B1：本键写出行随字段退役删除——恒开/恒显，fixed-key-set 渲染下次保存掉行（deprecated 清单承接存量键）。
		fmt.Fprintf(&b, "experimental_completion_summary = %v   # desktop: per-turn result notice on the transcript (task 265; boot snapshot)\n", c.DesktopCompletionSummaryEnabled())
		fmt.Fprintf(&b, "experimental_quick_commands = %v   # desktop: gate the whole quick-commands surface (task 262; boot snapshot)\n", c.Desktop.ExperimentalQuickCommands)
		// Task 342 / tl1901: fixed-key-set rule — an unlisted key would be dropped
		// on every save and the switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_cdp_debug_port = %v   # desktop: WebView2 CDP debug endpoint (task 342 / tl1901; ships off; loopback-only random port; restart to apply)\n", c.Desktop.ExperimentalCDPDebugPort)
		// tl2061: fixed-key-set rule — the port preference rides the same
		// family set as the switch above (task-790 acp_listen_port precedent).
		fmt.Fprintf(&b, "cdp_debug_port = %d   # desktop: CDP debug endpoint port on 127.0.0.1 (tl2061; 0 = random ephemeral port, 1-65535 = fixed port, occupied falls back to random; restart to apply)\n", c.Desktop.CDPDebugPort)
		// Task 385a: fixed-key-set rule — an unlisted key would be dropped on
		// every save and the lab switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_output_style_ui = %v   # desktop: gate the lab 回答风格 (output style) section (task 385a; UI surface only)\n", c.Desktop.ExperimentalOutputStyleUI)
		// tl1817: fixed-key-set rule — an unlisted key would be dropped on
		// every save and the lab switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_mimo_tts = %v   # desktop: read-aloud MiMo TTS transport (tl1817; off = system speechSynthesis unchanged; click-time credential check)\n", c.Desktop.ExperimentalMimoTts)
		// tl2473: fixed-key-set rule — an unlisted key would be dropped on
		// every save and the lab switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_image_gen = %v   # desktop: generate_image tool registration gate (tl2473; off = tool not registered, tool surface byte-identical; restart to apply)\n", c.Desktop.ExperimentalImageGen)
		// tl2528: fixed-key-set rule — an unlisted key would be dropped on
		// every save and the lab switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_tts = %v   # desktop: generate_speech tool registration gate (tl2528; off = tool not registered, tool surface byte-identical; restart to apply)\n", c.Desktop.ExperimentalTTS)
		// Task 790: fixed-key-set rule — an unlisted key would be dropped on
		// every save and the lab switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_acp_listen = %v   # desktop: resident ACP listener (task 790; loopback-only TCP, one client surface per connection; restart to apply)\n", c.Desktop.ExperimentalACPListen)
		fmt.Fprintf(&b, "acp_listen_port = %d   # desktop: resident ACP listener port on 127.0.0.1 (task 790; 0 = default 8790)\n", c.Desktop.ACPListenPort)
		// tl2493：experimental_local_server 渲染行随入口常显退役（键消亡，保存掉行）。
		// Task 846: fixed-key-set rule — an unlisted key would be dropped on
		// every save and the lab switch would flip itself back off.
		fmt.Fprintf(&b, "experimental_home_pointer = %v   # desktop: expose the change-data-home lab card + transactional migration wizard (task 846; off = no entry, no pointer file, zero behaviour)\n", c.Desktop.ExperimentalHomePointer)
		// tl-1174: fixed-key-set rule (same as above) — cold-session transcript
		// zstd archive; off = no compression, no archive files, byte-identical.
		fmt.Fprintf(&b, "experimental_jsonl_zstd = %v   # desktop: cold-session transcript whole-file zstd archive (tl-1174; hot stays plaintext, cold reads materialize transparently, off = byte-identical)\n", c.Desktop.ExperimentalJsonlZstd)
		fmt.Fprintf(&b, "max_cached_tabs = %d   # desktop: resident tab-state limit for the LRU prune (0 = unlimited, task 161)\n", c.Desktop.MaxCachedTabs)
		fmt.Fprintf(&b, "history_body_budget_mb = %d   # desktop: transcript body cache ceiling in MiB (task 161; 0 = default 192)\n", c.Desktop.HistoryBodyBudgetMb)
		fmt.Fprintf(&b, "markdown_budget_mb = %d   # desktop: markdown parse-cache ceiling in MiB (task 161; 0 = default 256)\n", c.Desktop.MarkdownBudgetMb)
		fmt.Fprintf(&b, "experimental_cache_tuning = %v   # desktop: expose Settings → 缓存大小调整 (task 161); off = user values ignored, defaults apply\n", c.Desktop.ExperimentalCacheTuning)
		// Task 473: the [desktop] settings-view mirrors of the lab boolean
		// switches (trace_as_state / session_collab / auto_load_older /
		// perf_monitor / heap_high_profile / idle_terminate / loop_streak_note /
		// event_wait_recheck / orphan_handling / runtime_reuse /
		// collab_guidance_merge) are retired — the [agent] key
		// is the single source of truth and the [desktop] field folds into it
		// at load (migrateLabMirrorKeysToAgent), so no mirror row is rendered
		// here anymore. tl1453: experimental_dream left the set entirely (the
		// retired feature's tombstone field never renders). tl2041: the
		// model_capability_filter mirror fields are retired from the struct as
		// well. The two task-244
		// orphan legacy keys below stay rendered per task 449 so an older
		// binary sees the migrated-off state.

		// Task 449: legacy keys are read-only (folded into
		// experimental_orphan_handling at load) but still rendered so an older
		// binary reading this file sees the migrated-off state instead of a
		// stale on.
		fmt.Fprintf(&b, "experimental_orphan_lease_reclaim = %v   # desktop: legacy key (task 244 B5), migrated into experimental_orphan_handling (task 449)\n", c.Desktop.ExperimentalOrphanLeaseReclaim)

		fmt.Fprintf(&b, "experimental_recovery_orphan_sweep = %v   # desktop: legacy key (task 244 B4), migrated into experimental_orphan_handling (task 449)\n", c.Desktop.ExperimentalRecoveryOrphanSweep)
		fmt.Fprintf(&b, "perf_monitor_interval_seconds = %d   # desktop: settings-view mirror of [agent] perf_monitor_interval_seconds (task 184; 0 = 5s)\n", c.Desktop.PerfMonitorIntervalSeconds)
		fmt.Fprintf(&b, "perf_monitor_heap_high_threshold_mb = %d   # desktop: settings-view mirror of [agent] perf_monitor_heap_high_threshold_mb (task 528; 0 = built-in default 6144)\n", c.Desktop.PerfMonitorHeapHighThresholdMB)
		fmt.Fprintf(&b, "perf_monitor_heap_kept = %d   # desktop: settings-view mirror of [agent] perf_monitor_heap_kept (tl2164; 0 = built-in default 15)\n", c.Desktop.PerfMonitorHeapKept)
		fmt.Fprintf(&b, "session_collab_hop_limit = %d   # desktop: settings-view mirror of [agent] session_collab_hop_limit (task 204)\n", c.Desktop.SessionCollabHopLimit)
		fmt.Fprintf(&b, "detached_idle_release_minutes = %d   # desktop: settings-view mirror of [agent] detached_idle_release_minutes (task 308-O4; 0 = never release)\n", c.Desktop.DetachedIdleReleaseMinutes)
		// tl1286: the go_mem_limit_mb settings-view mirror line is gone — the
		// soft-limit key itself is retired. Old configs keep decoding (the
		// tombstone field survives), but the retired line never renders back.
		// tl 1097: alert-log retention dials. Unconditional render — omit-on-
		// default would let a hand-added line vanish on the next save.
		fmt.Fprintf(&b, "alert_log_retention_days = %d   # desktop: WARN/ERROR alert-log retention in days (0 = default 7, -1 = forever, clamped -1..90)\n", c.Desktop.DesktopAlertLogRetentionDays)
		fmt.Fprintf(&b, "alert_log_max_total_mb = %d   # desktop: WARN/ERROR alert-log total size ceiling in MB (0 = default 100, -1 = unlimited, clamped -1..10240)\n", c.Desktop.DesktopAlertLogMaxTotalMB)
		fmt.Fprintf(&b, "collab_inbox_merge = %q   # desktop: settings-view mirror of [agent] collab_inbox_merge (task 221; off | same_sender | all)\n", NormalizeCollabInboxMerge(c.Desktop.CollabInboxMerge))
		// tl1665: the fork does not do telemetry (user decision「我们不做遥测」),
		// so these two keys are always false and never written by the app. They
		// stay rendered so an old config's stale `telemetry = true` is rewritten
		// to the truth on the next save instead of lingering as a lie.
		fmt.Fprintf(&b, "telemetry = %v   # desktop: retired — this fork never sends the anonymous launch ping nor native crash diagnostics\n", c.DesktopTelemetry())
		fmt.Fprintf(&b, "metrics = %v   # desktop: retired — this fork never sends aggregate quality/lifecycle metrics\n", c.DesktopMetrics())
		// tl1998: the fork's own beacon (boot/daily/counters, content-free)
		// replaces the retired upstream ping above. Unconditional render, same
		// rule as check_updates — omit-on-default would drop the line on save.
		fmt.Fprintf(&b, "beacon_telemetry = %v   # desktop: anonymous install beacon (random id + version + platform only; off = zero reporting)\n", c.DesktopBeaconTelemetry())
		// tl2122: fixed-key-set rule — unconditional render in user scope so a
		// saved experimental_beacon_usage_signals toggle never drops on rewrite.
		fmt.Fprintf(&b, "experimental_beacon_usage_signals = %v   # desktop: tl2122 anonymous usage counters (panel_open/dock_tab/lab_nondefault_group, default off; ids + counts only)\n", c.DesktopBeaconUsageSignals())
		// tl2116: fixed-key-set rule — unconditional render in user scope so a
		// saved experimental_dev_notifications toggle never drops on rewrite.
		fmt.Fprintf(&b, "experimental_dev_notifications = %v   # desktop: tl2116 NAS developer notifications + polls randomized polling (default off)\n", c.DesktopDevNotifications())
		// A non-nil empty slice is intentional: provider_access = [] means the
		// user removed every desktop access entry. Omitting it would make the next
		// load treat the config as legacy and infer access again.
		if c.Desktop.ProviderAccess != nil {
			fmt.Fprintf(&b, "provider_access = %s   # desktop settings: providers shown on Settings > Model > Access\n", renderStringArray(c.Desktop.ProviderAccess))
		}
		renderDesktopSessionExperience(&b, c)
		renderDesktopReasoningDisplayMode(&b, c)
		fmt.Fprintf(&b, "display_mode = %q   # desktop: standard|compact transcript display mode\n", c.DesktopDisplayMode())
		if width := c.DesktopConversationWidth(); width == "full" {
			fmt.Fprintf(&b, "conversation_width = %q   # desktop: standard|full transcript width; empty = standard\n", width)
		}
		// This renderer writes a fixed set of keys, and an unlisted key is dropped on every save.
		// quick_commands was unlisted, so a snippet the user added lived in memory until the next
		// write and was then gone: the settings list read back empty, search found nothing, and
		// the composer's + menu (which renders its quick-command section only when the list is
		// non-empty) never showed it. Same failure the autopilot keys above are commented about.
		//
		// Written inline rather than as [[desktop.quick_commands]]: an array table switches the
		// TOML current table, so every key rendered after it would join the last entry.
		if len(c.Desktop.QuickCommands) > 0 {
			fmt.Fprintf(&b, "quick_commands = %s   # desktop: composer + menu snippets; title is the label, text is inserted verbatim\n",
				renderQuickCommandArray(c.Desktop.QuickCommands))
		}
		b.WriteString("\n")
		b.WriteString("[billing]\n")
		if pref := c.DisplayCurrencyPref(); pref != "" {
			fmt.Fprintf(&b, "display_currency = %q   # auto|CNY|USD; display only — does not rewrite provider list prices\n", pref)
		} else {
			b.WriteString("# display_currency = \"auto\"   # auto|CNY|USD; display only — does not rewrite provider list prices\n")
		}
		b.WriteString("\n")
	} else if c.Desktop.ProviderAccess != nil {
		// provider_access is intentionally mergeable across user and project
		// configs. It is the only desktop field written to reasonix.toml: local
		// providers then appear in that workspace's desktop model switcher without
		// copying user-global appearance or security preferences into the project.
		b.WriteString("[desktop]\n")
		fmt.Fprintf(&b, "provider_access = %s   # providers available to this workspace in the desktop model switcher\n\n", renderStringArray(c.Desktop.ProviderAccess))
	}

	if scope != RenderScopeProject {
		if c.CLITelemetryConfigured() || c.CrashReportEndpoint() != "" {
			b.WriteString("[telemetry]\n")
			if c.CLITelemetryConfigured() {
				fmt.Fprintf(&b, "cli_metrics = %q   # CLI content-free usage metrics: auto|on|off; auto requires a local interactive terminal\n", c.CLITelemetryMode())
			}
			// tl2262: rendered only when set — the default (empty) is fail-closed
			// and must round-trip as absence, not as an empty string.
			if base := c.CrashReportEndpoint(); base != "" {
				fmt.Fprintf(&b, "crash_report_endpoint = %q   # crash/quality collection base URL; empty (default) disables all report uploads\n", base)
			}
			b.WriteString("\n")
		}

		b.WriteString("[notifications]\n")
		fmt.Fprintf(&b, "enabled = %v   # system notifications for CLI and desktop turns; default off\n", c.Notifications.Enabled)
		fmt.Fprintf(&b, "turn_done = %v   # notify when a turn finishes\n", c.Notifications.TurnDone)
		fmt.Fprintf(&b, "approval_request = %v   # notify when a tool approval is waiting\n", c.Notifications.ApprovalRequest)
		fmt.Fprintf(&b, "ask_request = %v   # notify when a question is waiting\n", c.Notifications.AskRequest)
		b.WriteString("\n")
	}

	if shouldRenderNetwork(c, defaults, scope) {
		b.WriteString("[network]\n")
		fmt.Fprintf(&b, "proxy_mode = %q   # auto|env|custom|off; auto = env proxy, then OS system proxy\n", c.NetworkProxyMode())
		if c.Network.ProxyURL != "" {
			fmt.Fprintf(&b, "proxy_url  = %q   # custom override, e.g. socks5://127.0.0.1:7890\n", c.Network.ProxyURL)
		} else {
			b.WriteString("# proxy_url  = \"socks5://127.0.0.1:7890\"   # optional custom override\n")
		}
		if c.Network.NoProxy != "" {
			fmt.Fprintf(&b, "no_proxy   = %q   # honored for proxy_mode = \"custom\"\n", c.Network.NoProxy)
		} else {
			b.WriteString("# no_proxy   = \"localhost,127.0.0.1,.local\"   # honored for proxy_mode = \"custom\"\n")
		}
		b.WriteString("\n[network.proxy]\n")
		proxyType := c.Network.Proxy.Type
		if proxyType == "" {
			proxyType = "socks5"
		}
		fmt.Fprintf(&b, "type = %q   # http|https|socks5|socks5h\n", proxyType)
		if c.Network.Proxy.Server != "" {
			fmt.Fprintf(&b, "server = %q\n", c.Network.Proxy.Server)
		} else {
			b.WriteString("# server = \"127.0.0.1\"\n")
		}
		if c.Network.Proxy.Port > 0 {
			fmt.Fprintf(&b, "port = %d\n", c.Network.Proxy.Port)
		} else {
			b.WriteString("# port = 7890\n")
		}
		if c.Network.Proxy.Username != "" {
			fmt.Fprintf(&b, "username = %q\n", c.Network.Proxy.Username)
		} else {
			b.WriteString("# username = \"\"\n")
		}
		if c.Network.Proxy.Password != "" {
			fmt.Fprintf(&b, "password = %q   # supports ${VAR} expansion\n", c.Network.Proxy.Password)
		} else {
			b.WriteString("# password = \"${REASONIX_PROXY_PASSWORD}\"   # optional; supports ${VAR} expansion\n")
		}
		b.WriteString("\n[network.retry_budget]\n")
		rb := c.Network.RetryBudget
		fmt.Fprintf(&b, "enabled = %v   # task 1056: lab switch — off (default) keeps today's retry semantics byte-for-byte\n", rb.Enabled)
		if rb.MaxRetries > 0 {
			fmt.Fprintf(&b, "max_retries = %d   # 0 keeps the hard-coded default (10)\n", rb.MaxRetries)
		} else {
			b.WriteString("# max_retries = 0   # 0 keeps the hard-coded default (10)\n")
		}
		if rb.DialTimeoutSeconds > 0 {
			fmt.Fprintf(&b, "dial_timeout_seconds = %d   # 0 keeps the hard-coded default (30s); e.g. 8 for a short-dial fast-fail lane\n", rb.DialTimeoutSeconds)
		} else {
			b.WriteString("# dial_timeout_seconds = 0   # 0 keeps the hard-coded default (30s)\n")
		}
		if rb.FastBackoffSeconds > 0 {
			fmt.Fprintf(&b, "fast_backoff_seconds = %d   # caps backoff ramp for dial-timeout failures only; 0 keeps the default exponential ramp\n", rb.FastBackoffSeconds)
		} else {
			b.WriteString("# fast_backoff_seconds = 0   # 0 keeps the default exponential ramp\n")
		}
		if rb.WallClockSeconds > 0 {
			fmt.Fprintf(&b, "wall_clock_seconds = %d   # bounds the whole retry loop per request; 0 = uncapped (today's behaviour)\n", rb.WallClockSeconds)
		} else {
			b.WriteString("# wall_clock_seconds = 0   # 0 = uncapped (today's behaviour)\n")
		}
		b.WriteString("\n")
	}
	if shouldRenderEnvironment(c, defaults, scope) {
		renderEnvironmentConfig(&b, c.Environment)
	}

	b.WriteString("[agent]\n")
	if shouldRenderSystemPrompt(c, defaults, scope) {
		b.WriteString("system_prompt = \"\"\"\n")
		b.WriteString(c.Agent.SystemPrompt)
		b.WriteString("\"\"\"\n")
	} else {
		b.WriteString("# system_prompt = \"\"\"...\"\"\"   # omit to use the built-in prompt for this version\n")
	}
	if c.Agent.SystemPromptFile != "" {
		fmt.Fprintf(&b, "system_prompt_file = %q\n", c.Agent.SystemPromptFile)
	} else {
		b.WriteString("# system_prompt_file = \"prompts/system.md\"   # project paths stay in <workspace>; user paths may fall back to <reasonix home>\n")
	}
	fmt.Fprintf(&b, "temperature       = %s\n", formatFloat(c.Agent.Temperature))
	renderRecoveryAndCompletionValidation(&b, c)
	if lang := c.ReasoningLanguage(); lang != "auto" {
		fmt.Fprintf(&b, "reasoning_language = %q   # visible reasoning language: auto|zh|en\n", lang)
	} else {
		b.WriteString("# reasoning_language = \"zh\"   # visible reasoning language: auto|zh|en\n")
	}
	fmt.Fprintf(&b, "compact_ratio       = %s   # sole auto trigger; presets 0.70/0.80/0.85 (default 0.80)\n", formatFloat(c.Agent.CompactRatio))
	if c.Agent.Keep != nil {
		fmt.Fprintf(&b, "keep                = %s   # deprecated compatibility field; ignored at runtime\n", renderStringArray(c.Agent.Keep))
	} else {
		b.WriteString("# keep                = [\"errors\"]   # deprecated compatibility field; ignored at runtime\n")
	}
	if c.Agent.RecentKeep > 0 {
		fmt.Fprintf(&b, "recent_keep         = %d   # deprecated compatibility field; ignored at runtime\n", c.Agent.RecentKeep)
	} else {
		b.WriteString("# recent_keep         = 2   # deprecated compatibility field; ignored at runtime\n")
	}
	renderAgentSafetyControls(&b, c, scope)
	renderAgentModelAssignments(&b, c)
	if c.Agent.SubagentEffort != "" {
		fmt.Fprintf(&b, "subagent_effort = %q   # default effort for subagent entry points\n", c.Agent.SubagentEffort)
	} else {
		b.WriteString("# subagent_effort = \"high\"   # optional default effort for subagents\n")
	}
	if len(c.Agent.SubagentEfforts) > 0 {
		fmt.Fprintf(&b, "subagent_efforts = %s   # per-tool/skill effort overrides\n", renderStringMap(c.Agent.SubagentEfforts))
	} else {
		b.WriteString("# subagent_efforts = { review = \"max\", task = \"high\" }   # per-tool/skill effort overrides\n")
	}
	if c.Agent.MaxSubagentDepth != defaults.Agent.MaxSubagentDepth {
		fmt.Fprintf(&b, "max_subagent_depth = %d   # nested subagent delegation depth; 1 restores the old single-layer boundary\n", c.Agent.MaxSubagentDepth)
	} else {
		b.WriteString("# max_subagent_depth = 2   # nested subagent delegation depth; set 1 to disable nested delegation\n")
	}
	// tl1933: subagent_policy no longer renders — the three-tier delegation
	// policy was retired and the tombstone field is decode-only (tl1453
	// experimental_dream precedent), so any leftover line vanishes on save.
	if c.Agent.MaxSubagentConcurrency != defaults.Agent.MaxSubagentConcurrency {
		fmt.Fprintf(&b, "max_subagent_concurrency = %d   # session-wide sub-agent concurrency (task/fleet/skills)\n", c.Agent.MaxSubagentConcurrency)
	} else {
		b.WriteString("# max_subagent_concurrency = 6   # session-wide sub-agent concurrency (task/fleet/skills)\n")
	}
	if c.Agent.MaxParallelWriters != defaults.Agent.MaxParallelWriters {
		fmt.Fprintf(&b, "max_parallel_writers = %d   # concurrent writers with non-overlapping write_paths\n", c.Agent.MaxParallelWriters)
	} else {
		b.WriteString("# max_parallel_writers = 3   # concurrent writers with non-overlapping write_paths\n")
	}
	if tier := strings.TrimSpace(c.Agent.ApprovalTier); tier != "" {
		fmt.Fprintf(&b, "approval_tier = %q   # unattended approval decision-maker: guardian|parent|human\n", tier)
	} else {
		b.WriteString("# approval_tier = \"guardian\"   # unattended approval decision-maker: guardian|parent|human\n")
	}
	// tl1453: experimental_dream no longer renders — the dream/distill tools
	// were retired (constitution Q1) and the tombstone field is decode-only
	// (go_mem_limit_mb precedent), so a leftover line vanishes on the next
	// save instead of pinning a dead switch.
	// 任务 801：决策模式自动提取（MVP 提取链）。显式渲染——omit-on-off 会在
	// 下一次渲染时把已保存的开关静默弹回（81/123 丢档教训）。三个键同源渲染：
	// 固化文件位置（空=默认路径）、整合阈值（0=默认 5）、跳过人工批准（默认关）。
	fmt.Fprintf(&b, "experimental_decision_patterns = %v   # task 801: decision-pattern extraction — compact-triggered ruling-round scan persists feedback memories (off = zero behaviour)\n", c.Agent.ExperimentalDecisionPatterns)
	decisionPatternFile := strings.TrimSpace(c.Agent.DecisionPatternFilePath)
	if decisionPatternFile == "" {
		decisionPatternFile = DefaultDecisionPatternFilePath()
	}
	fmt.Fprintf(&b, "decision_pattern_file_path = %q   # task 801: solidified decision-patterns file (empty = default global-workspace/docs path; backups and injection follow it)\n", decisionPatternFile)
	fmt.Fprintf(&b, "decision_pattern_threshold = %d   # task 801: new decision memories needed before the heartbeat consolidation runs (0 = default 5)\n", c.Agent.DecisionPatternThreshold)
	fmt.Fprintf(&b, "decision_pattern_auto_approve = %v   # task 801: skip the human approval gate before the heartbeat writes decision-patterns.md (default off = report and wait)\n", c.Agent.DecisionPatternAutoApprove)
	// tl1772：注入分层开关。显式渲染——同 81/123 丢档教训。关=原全量注入
	// 逐字节一致（回退路径）；注入面现读 config，拨动对下一条消息生效。
	fmt.Fprintf(&b, "experimental_decision_patterns_layered = %v   # tl1772: ON = inject the per-entry index only (DP id + scene→decision, ≈1.5KB/18 entries) with a read-full-text hard instruction; OFF = legacy full-content injection byte-for-byte\n", c.Agent.ExperimentalDecisionPatternsLayered)
	// tl1193b：pinned 常驻层索引化总闸。显式渲染——omit-on-off 会在下一次
	// 渲染时把已保存的开关静默弹回（81/123 丢档教训）。boot 快照消费，重启
	// 生效；关=常驻层 body 全量注入与引入前逐字节一致。
	fmt.Fprintf(&b, "experimental_pinned_index = %v   # tl1193 plan E: standing pinned tier renders index lines, bodies go on-demand recall (off = legacy full-body injection byte-for-byte)\n", c.Agent.ExperimentalPinnedIndex)
	// tl1733：记忆注入瘦身总闸。显式渲染——同 81/123 丢档教训。boot 快照消
	// 费，重启生效；关=默认瘦身注入管线，开=背景索引停注仅留 pinned。
	fmt.Fprintf(&b, "experimental_memory_index_slim = %v   # tl1733: ON = emergency bypass (background index stops injecting, pinned only, on-demand memory tools unaffected); OFF = default slimmed injection pipeline (short lines + zero-recall cutoff behind its data gate + 20K budget)\n", c.Agent.ExperimentalMemoryIndexSlim)
	// 任务 1024：composer 草稿优化（改写按钮）。显式渲染——同 81/123 丢档教训。
	fmt.Fprintf(&b, "experimental_draft_rewrite = %v   # task 1024: composer rewrite button (auxiliary model rewrites the draft in place; off = no button, layout unchanged)\n", c.Agent.ExperimentalDraftRewrite)
	// tl1544：运行中编辑历史消息回溯重发（EditAndResend 原子编排的运行中入口）。
	// 显式渲染——同 81/123 丢档教训。
	fmt.Fprintf(&b, "experimental_edit_resend = %v   # tl1544: RUNNING-state message edit routes through the EditAndResend atomic orchestration (stop + fork truncation + edited resend; off = running edits refused, post-turn chain unchanged)\n", c.Agent.ExperimentalEditResend)
	// tl2179：experimental_capability_groups 渲染行随撤开关退役（组披露/
	// session_hub 聚合常开，deprecated 清单承接存量键）。
	// tl1741：experimental_session_collab 渲染行随撤开关退役（协作工具/信件泵
	// 无条件启用，deprecated 清单承接存量键）。
	// Task 632: explicit render — omit-on-off would silently spring a saved-on
	// switch back off on the next render (81/123 lost-save lesson).
	fmt.Fprintf(&b, "experimental_general_purpose_subagent = %v   # task 632: expose the built-in general-purpose writer profile (task profile=\"general-purpose\"; off = absent from the skill index, restart to apply)\n", c.Agent.ExperimentalGeneralPurposeSubagent)
	// tl 1169: explicit render — same lost-save lesson; the rank-based
	// cross-model effort map only arms behind this switch (default off keeps
	// the 1161b fold byte-identical).
	fmt.Fprintf(&b, "experimental_effort_cross_model_map = %v   # tl 1169: rank-map the carried effort onto the destination's relative depth slot on a per-request model switch (off = an unmappable depth lands on auto, the 1161b fold)\n", c.Agent.ExperimentalEffortCrossModelMap)
	// Task 265 lab intake: existing behaviour given an off switch, so the
	// pointers render through their nil-means-on helpers (an absent key and an
	// explicit true render identically, and turning one off stays recorded).
	fmt.Fprintf(&b, "experimental_compaction_parallel = %v   # task 265: parallel chunked-compaction fragments (off = upstream serial baseline)\n", c.CompactionParallelEnabled())
	fmt.Fprintf(&b, "experimental_context_budget = %v   # task 265: per-turn context-state line (#9520; compress tool not gated here)\n", c.ContextBudgetEnabled())
	fmt.Fprintf(&b, "experimental_research_budget = %v   # task 265: read-only soft-budget extension via extend_research_budget (#10054)\n", c.ResearchBudgetEnabled())
	// tl1933: experimental_subagent_policy no longer renders (tombstone field, decode-only).
	fmt.Fprintf(&b, "experimental_full_access = %v   # task 257: full access (yolo) — all declared write dirs pass preflight, bash runs unwrapped (restart to apply)\n", c.Agent.ExperimentalFullAccess)
	// Task 545: explicit render — omit-on-off would silently spring a saved-on
	// switch back off on the next render (81/123 lost-save lesson).
	fmt.Fprintf(&b, "experimental_session_cwd_follow = %v   # task 545: resuming a session without --dir runs it in the session's own project root (branch meta) instead of the process cwd (restart to apply)\n", c.Agent.ExperimentalSessionCwdFollow)
	// Task 231: the master switch and its four independent checkboxes all render
	// explicitly — omit-on-off would silently spring a saved checkmark back off
	// on the next render (the 81/123 lost-save lesson).
	fmt.Fprintf(&b, "experimental_preapprove_managed = %v   # task 231: master switch — under autopilot the checked classes below skip their approval prompt (restart to apply)\n", c.Agent.ExperimentalPreapproveManagedPaths)
	fmt.Fprintf(&b, "preapprove_skills = %v   # task 231: checkbox — skill-directory writes under autopilot skip approval\n", c.Agent.PreapproveManagedSkills)
	fmt.Fprintf(&b, "preapprove_hooks = %v   # task 231: checkbox — settings.json writes under autopilot (HIGHEST RISK: prompt injection can rewrite hooks)\n", c.Agent.PreapproveManagedHooks)
	fmt.Fprintf(&b, "preapprove_session_stores = %v   # task 231: checkbox — session-store writes under autopilot skip approval\n", c.Agent.PreapproveManagedStores)
	fmt.Fprintf(&b, "preapprove_bash_escape = %v   # task 231: checkbox — bash sandbox-escape approvals under autopilot\n", c.Agent.PreapproveManagedBashEscape)
	// Task 192: renders explicitly — omit-on-off would silently disable a
	// saved-on residency policy on the next render (81/123 lost-save lesson).
	fmt.Fprintf(&b, "experimental_active_tab_resident = %v   # task 192: keep the active/running tab resident across switches (zero-reload), exemption capped at 2, overruns logged (restart to apply)\n", c.Agent.ExperimentalActiveTabResident)
	// Task 196fix2: explicit render — 0 keeps the built-in 3; an omitted line
	// would let the next render drop a tuned value (81/123 lost-save lesson).
	fmt.Fprintf(&b, "session_graph_cache_capacity = %d   # task 196: replayed-graph cache LRU capacity across saves (named dag_graph_cache_capacity before tl1995; 0 = built-in 3, range 1-16)\n", c.Agent.SessionGraphCacheCapacity)
	// Task 499: explicit render of the byte ceilings — same lost-save lesson;
	// 0 keeps the built-in defaults (2048/1024 MiB).
	fmt.Fprintf(&b, "session_graph_cache_max_mb = %d   # task 499: replayed-graph cache total byte ceiling, MiB (0 = built-in 2048; closed-session graphs evict LRU above it)\n", c.Agent.SessionGraphCacheMaxMB)
	fmt.Fprintf(&b, "session_graph_cache_entry_max_mb = %d   # task 499: per-entry admission ceiling, MiB (0 = built-in 1024; a single graph above it is not cached)\n", c.Agent.SessionGraphCacheEntryMaxMB)
	// tl1487 四组：experimental_opencode_go_usage 键随「不提供开关、始终打开」
	// 裁决移除（用量查询不再有门）；存量键由 config_key_warn deprecated 清单
	// 承接，渲染表不再输出（键已不在 struct）。
	// Task 603: explicit render of a SET value — omit-on-off would silently
	// spring a saved-on switch back off on the next render (81/123 lost-save
	// lesson). Task 915: the field is a *bool; nil (key absent) renders
	// NOTHING so the panel-layer default-on can never be baked into an
	// explicit false by an unrelated save (the task-722 conditional rule).
	// 任务 943：族拆两键后本键只管 readBack 面（multi_edit 直注见
	// experimental_multi_edit_injection）。
	if c.Agent.ExperimentalToolOptimizations != nil {
		fmt.Fprintf(&b, "experimental_tool_optimizations = %v   # task 603/915/943: edit readBack face — edit_file/multi_edit return the edited snippet + context as fresh read evidence (task 875: default on when lit, readBack:false opts out); task 943 narrowed this key to the readBack face (multi_edit injection moved to experimental_multi_edit_injection, which falls back to this key while absent); absent = off keeps every schema/output byte identical (restart to apply)\n", *c.Agent.ExperimentalToolOptimizations)
	}
	// 任务 943：multi_edit 直注独立键（原族键第二效果拆出）。同一 *bool
	// 条件渲染规则（键缺省不渲染——回落语义在 MultiEditInjectionEnabled，
	// 渲染层永不把回落拍成显式值）。
	if c.Agent.ExperimentalMultiEditInjection != nil {
		fmt.Fprintf(&b, "experimental_multi_edit_injection = %v   # task 943: multi_edit joins the provider-visible tools while lit (the model gets its full schema; execution via use_capability stays available either way); nil falls back to experimental_tool_optimizations for migration, absent on both keys = off (restart to apply)\n", *c.Agent.ExperimentalMultiEditInjection)
	}
	// Task 789: same explicit-render rule — the Go-side switch ships first; the
	// lab tier entry and the settings-page entry land in the unified
	// registration window (labNonFeatureKeys exemption carries the reason).
	fmt.Fprintf(&b, "experimental_edit_evidence_relaxed = %v   # task 789: relaxed edit evidence gate — a read completed earlier in the same provider batch counts as edit evidence, and an outstanding read requirement no longer hard-blocks bash/shell writes (warning only); off keeps the gate byte-identical (restart to apply)\n", c.Agent.ExperimentalEditEvidenceRelaxed)
	// tl-1218: the three multi_edit enhancement switches render explicitly —
	// omit-on-off would silently spring a saved-on switch back off on the next
	// render (81/123 lost-save lesson). All three are "工具优化" family members
	// (default off, restart to apply).
	fmt.Fprintf(&b, "experimental_multi_edit_error_detail = %v   # tl-1218 ①: evidence-class blocks append the current on-disk content of the missing/mismatched lines (≤5 lines, ≤200 chars each, ≤2KB total); off keeps the message byte-identical (restart to apply)\n", c.Agent.ExperimentalMultiEditErrorDetail)
	fmt.Fprintf(&b, "experimental_multi_edit_evidence_narrow = %v   # tl-1218 ②: an outstanding write-evidence requirement only blocks writes whose paths involve that file (unrelated calls such as cross-session messaging pass); off keeps the collective block (restart to apply)\n", c.Agent.ExperimentalMultiEditEvidenceNarrow)
	fmt.Fprintf(&b, "experimental_multi_edit_skip_failed = %v   # tl-1218 ③: one failed multi_edit edit no longer aborts the batch — skip, continue, and report every edit (index + applied/failed + reason); off keeps the atomic all-or-nothing semantics verbatim (restart to apply)\n", c.Agent.ExperimentalMultiEditSkipFailed)
	fmt.Fprintf(&b, "experimental_auto_load_older = %v   # fork task 160: load older history by scrolling up at the transcript top\n", c.Agent.ExperimentalAutoLoadOlder)
	fmt.Fprintf(&b, "experimental_perf_monitor = %v   # task 184: host performance monitor (5s samples of memory/IO/key files)\n", c.Agent.ExperimentalPerfMonitor)

	// tl1816: the task-517 master switch is retired — the render face no longer
	// writes experimental_safety_cost_control. tl2041: the decode-only field is
	// retired too (the legacy B-group fold materializes straight into the
	// sub-switches; a leftover line warns via the deprecated-key list and
	// vanishes on the next save). The three task-722 sub-switches below are the
	// only control surface.

	// Task 517: legacy B1/B2/B3 keys stay rendered (post-migration they read
	// false) so the render face keeps the pinned task-244 round-trip and an
	// older binary never sees a stale on (task 449 precedent).
	fmt.Fprintf(&b, "experimental_autonomous_idle_terminate = %v   # task 244 B1: legacy key, migrated into experimental_safety_cost_control (task 517); master retired tl1816 (sub-switches carry the state)\n", c.Agent.ExperimentalAutonomousIdleTerminate)
	fmt.Fprintf(&b, "experimental_loop_streak_note = %v   # task 244 B2: legacy key, migrated into experimental_safety_cost_control (task 517); master retired tl1816 (sub-switches carry the state)\n", c.Agent.ExperimentalLoopStreakNote)
	fmt.Fprintf(&b, "experimental_event_wait_recheck = %v   # task 244 B3: legacy key, migrated into experimental_safety_cost_control (task 517); master retired tl1816 (sub-switches carry the state)\n", c.Agent.ExperimentalEventWaitRecheck)

	// Task 722 + tl1816: the fine-grained safety/cost sub-switches render
	// CONDITIONALLY — nil stays absent from the file. Pre-retirement nil meant
	// "follow the master"; tl1816 retires the master, so load materializes
	// every nil with the master's value (plan A one-shot — tl2041 收编后由
	// legacy B 组 true 直接写实) and a hand-deleted
	// line afterwards reads off (the retired master's own default). Keeping
	// the render conditional still honors an explicit hand-edit choice to
	// delete a line rather than pinning an unrequested value.
	if c.Agent.SafetyIdleTerminate != nil {
		fmt.Fprintf(&b, "safety_idle_terminate = %v   # task 722: B1 sub-switch (tl1816: master retired — absent reads off, load materializes the retired master value once)\n", *c.Agent.SafetyIdleTerminate)
	}
	if c.Agent.SafetyLoopStreakNote != nil {
		fmt.Fprintf(&b, "safety_loop_streak_note = %v   # task 722: B2 sub-switch (tl1816: master retired — absent reads off, load materializes the retired master value once)\n", *c.Agent.SafetyLoopStreakNote)
	}
	if c.Agent.SafetyEventWaitRecheck != nil {
		fmt.Fprintf(&b, "safety_event_wait_recheck = %v   # task 722: B3 sub-switch (tl1816: master retired — absent reads off, load materializes the retired master value once)\n", *c.Agent.SafetyEventWaitRecheck)
	}
	// tl1835: the goalMode activation confirm dialog renders CONDITIONALLY —
	// the default (off) keeps every pre-tl1835 rendered config byte-identical;
	// an explicit opt-in round-trips so the dialog survives re-renders.
	if c.Agent.GoalBudgetConfirm {
		fmt.Fprintf(&b, "goal_budget_confirm = true   # tl1835: pop the budget confirm dialog when goalMode activates (off = activate directly on the configured/default budget)\n")
	}

	// tl-1166: the reasoning-only continuation switch renders CONDITIONALLY —
	// nil means the default-on and must stay absent from the file (same
	// lost-save lesson as the task-722 sub-switches above: an unconditional
	// line would silently freeze the follower state).
	if c.Agent.ExperimentalReasoningOnlyContinuation != nil {
		fmt.Fprintf(&b, "experimental_reasoning_only_continuation = %v   # tl-1166: reasoning-only final repair (absent = on; explicit false restores the empty-body stop)\n", *c.Agent.ExperimentalReasoningOnlyContinuation)
	}

	fmt.Fprintf(&b, "experimental_orphan_handling = %v   # task 449: merged orphan switch — B5 reclaim a session lease whose recorded owner process is dead (live foreign owners still respected) + B4 settle recovery-store operations past the covered durable sequence at open\n", c.Agent.ExperimentalOrphanHandling)

	// Task 449: legacy keys stay rendered (post-migration they read false) so
	// the render face keeps the pinned task-244 round-trip and an older binary
	// never sees a stale on.
	fmt.Fprintf(&b, "experimental_orphan_lease_reclaim = %v   # task 244 B5: legacy key, migrated into experimental_orphan_handling (task 449)\n", c.Agent.ExperimentalOrphanLeaseReclaim)

	fmt.Fprintf(&b, "experimental_recovery_orphan_sweep = %v   # task 244 B4: legacy key, migrated into experimental_orphan_handling (task 449)\n", c.Agent.ExperimentalRecoveryOrphanSweep)
	// Task 551 + tl2041: the legacy experimental_model_capability_filter line
	// is gone and both toml struct fields are retired — the B9 gate was removed
	// (it misjudged turn-level attachment candidates as the subagent's own
	// inputs) and the key had no consumer. A leftover line warns via the
	// deprecated-key list and vanishes on the next save (fixed-key-set rule).
	// tl1741：experimental_runtime_reuse 渲染行随撤开关退役（复用池无条件
	// 启用，deprecated 清单承接存量手写键）。
	fmt.Fprintf(&b, "perf_monitor_interval_seconds = %d   # task 184: sampler interval in seconds (default 5, clamped 1..300)\n", c.Agent.PerfMonitorIntervalSeconds)
	// Unconditional render — omit-on-default would let a hand-added line vanish
	// on the next save (same rule as its sampler sibling above).
	fmt.Fprintf(&b, "perf_monitor_heap_interval_seconds = %d   # perf monitor heap-profile dump interval in seconds (0 = built-in default 60; explicit values clamped 10..3600)\n", c.Agent.PerfMonitorHeapIntervalSeconds)
	// Task 501: heap-high snapshot. Unconditional render — omit-on-default
	// would flip a hand-set switch back off on the next save (fixed-key-set rule).
	fmt.Fprintf(&b, "experimental_heap_high_profile = %v   # task 501: threshold-triggered heap snapshot (workingSet/heapInuse >= threshold -> logs/perf/heap-high-<MB>MB-<ts>.pprof, 7-day retention, 30-min same-tier cooldown; rides experimental_perf_monitor)\n", c.Agent.ExperimentalHeapHighProfile)
	fmt.Fprintf(&b, "perf_monitor_heap_high_threshold_mb = %d   # task 501: heap-high trigger threshold in MB (0 = built-in default 6144; explicit values clamped 1024..131072)\n", c.Agent.PerfMonitorHeapHighThresholdMB)
	// tl2164: 60s heap-pool rolling size. Unconditional render — omit-on-default
	// would let a hand-added line vanish on the next save (fixed-key-set rule).
	fmt.Fprintf(&b, "perf_monitor_heap_kept = %d   # tl2164: rolling-pool size of the 60s heap profiles (0 = built-in default 15; explicit values clamped 1..180)\n", c.Agent.PerfMonitorHeapKept)
	fmt.Fprintf(&b, "session_collab_hop_limit = %d   # task 204: cross-session chain ceiling (default 5, clamped 3..1000; 0 = default)\n", c.Agent.SessionCollabHopLimit)
	// Task 308-O4: detached idle runtime release threshold. Unconditional
	// render — omit-on-default would let a hand-added line vanish on the next save.
	fmt.Fprintf(&b, "detached_idle_release_minutes = %d   # task 308-O4: release a detached session's runtime after this many idle minutes (0 = never, clamped 0..10080; env REASONIX_DETACHED_IDLE_RELEASE_MINUTES overrides)\n", c.Agent.DetachedIdleReleaseMinutes)
	// tl1500 刀②: detached/background turn wall-clock cap. Unconditional
	// render (fixed-key-set rule) — 0 keeps the default cap on.
	fmt.Fprintf(&b, "detached_turn_wall_clock_minutes = %d   # tl1500 刀②: bound one detached/background heartbeat turn's wall clock; past it the turn is cancelled via the existing cancel path (cause=detached_turn_wall_clock_exceeded). 0 = default 30; negative disables the cap; env REASONIX_DETACHED_TURN_WALL_CLOCK_SECONDS (seconds) overrides\n", c.Agent.DetachedTurnWallClockMinutes)
	// tl1286: GC-strategy dial (debug.SetGCPercent), replacing the retired
	// 308-O3 soft memory limit. Unconditional render — omit-on-default would
	// let a hand-added line vanish on the next save.
	fmt.Fprintf(&b, "gc_percent = %d   # tl1286: GC strategy dial via debug.SetGCPercent (0 = Go default, equivalent to 100; lower = reclaim more eagerly, smaller footprint at a modest CPU cost; higher = favor throughput; clamped 0..1000; hot-applied by the settings setter)\n", c.Agent.GCPercent)
	// Task 309: mailbox defaults for talk_to_session. Unconditional render —
	// omit-on-default would let a hand-added line vanish on the next save.
	fmt.Fprintf(&b, "session_collab_mail_idempotent_default = %v   # task 309: same-content redeliveries dedup onto the original mail (default on)\n", c.Agent.SessionCollabMailIdempotentDefault)
	fmt.Fprintf(&b, "session_collab_mail_receipt_default = %v   # task 309: ask for a read receipt on every send unless the call overrides (default off)\n", c.Agent.SessionCollabMailReceiptDefault)
	fmt.Fprintf(&b, "session_collab_default_delivery = %q   # task 309: channel used when a call omits delivery (steer | followup; default steer)\n", c.Agent.SessionCollabDefaultDelivery)
	// Task 173: the collaboration panel gates. All default off, so the rendered
	// block states them explicitly (omit-on-off would spring them back to off).
	fmt.Fprintf(&b, "session_collab_allow_delete = %v   # task 173: expose delete_session (settings → 实验特性 → 跨会话通信)\n", c.Agent.SessionCollabAllowDelete)
	fmt.Fprintf(&b, "session_collab_allow_require_reply = %v   # task 173: allow require_reply on talk_to_session\n", c.Agent.SessionCollabAllowRequireReply)
	fmt.Fprintf(&b, "session_collab_allow_read_tail = %v   # task 173: expose read_session_tail\n", c.Agent.SessionCollabAllowReadTail)
	fmt.Fprintf(&b, "session_collab_allow_create = %v   # task 173: expose create_collab_session\n", c.Agent.SessionCollabAllowCreate)
	fmt.Fprintf(&b, "session_collab_allow_steer = %v   # task 173: allow delivery=steer on talk_to_session\n", c.Agent.SessionCollabAllowSteer)
	fmt.Fprintf(&b, "session_collab_reply_nudge = %v   # task 530: remind once at turn close when require_reply mail is still unanswered (default off; needs cross-session collaboration on)\n", c.Agent.SessionCollabReplyNudge)
	fmt.Fprintf(&b, "session_collab_background = %v   # task 264: background-woken sessions stay out of the tab bar (detached stand-up; delivery unchanged)\n", c.Agent.SessionCollabBackground)
	fmt.Fprintf(&b, "session_collab_daily_send_limit = %d   # task 173: per-session daily outgoing cap (0 = no cap)\n", c.Agent.SessionCollabDailySendLimit)
	// 任务 509: pre-archive unconsumed-mail gate (软开关 default off). Rendered
	// unconditionally like the gates above — omit-on-default would let a
	// hand-added line vanish on the next config rewrite (task 321's lesson).
	fmt.Fprintf(&b, "session_collab_delete_unread_gate = %v   # task 509: delete_session refuses while the target has unconsumed inbox mail (queued≠read; default off)\n", c.Agent.SessionCollabDeleteUnreadGate)
	// 任务 1145: registry-shell convergence (软开关 default off). Rendered
	// unconditionally like the gates above — omit-on-default would let a
	// hand-added line vanish on the next config rewrite (task 321's lesson).
	fmt.Fprintf(&b, "session_collab_registry_shell_cleanup = %v   # task 1145: reconcile removes registry topics with no session file on disk (shell) and lets delete_session clear them (default off)\n", c.Agent.SessionCollabRegistryShellCleanup)
	fmt.Fprintf(&b, "experimental_cascade_approval = %v   # task 225: forward a dispatched session's approvals to its task source (off by default)\n", c.Agent.ExperimentalCascadeApproval)
	// 任务 408: durable pending-decision cards. Rendered unconditionally like
	// the gates above — omit-on-default would let a hand-added line vanish on
	// the next config rewrite (task 321's lesson).
	fmt.Fprintf(&b, "experimental_pending_cards = %v   # task 408: record every approval/ask decision point in a durable per-session card queue with resolved/timeout/withdrawn closure (off by default)\n", c.Agent.ExperimentalPendingCards)
	fmt.Fprintf(&b, "pending_card_ttl_minutes = %d   # task 408: minutes before a pending card expires to timeout (0 = built-in 30; used only when the switch above is on)\n", c.Agent.PendingCardTTLMinutes)
	fmt.Fprintf(&b, "experimental_fallback_model = %v   # task 242: switch to fallback_model after quota-class exhaustion (off by default)\n", c.Agent.ExperimentalFallbackModel)
	fmt.Fprintf(&b, "fallback_model = %q   # task 242: provider/model pair used when the primary is quota-exhausted (empty = keep primary)\n", c.Agent.FallbackModel)
	// 任务 707/tl2002: fixed-key-set rule — the cold-compaction target renders
	// unconditionally; an unlisted key would be dropped on every settings save
	// (81/123 lost-save lesson). The retired experimental_compact_model switch
	// no longer renders (decode-only tombstone, dropped on save — tl1954
	// precedent); hot summary requests serve on the conversation model to hit
	// the prefix cache, this target is for miss-shaped requests only.
	fmt.Fprintf(&b, "compact_model = %q   # tl2002 冷压缩模型: provider/model pair serving miss-shaped (cold-batch) summary requests; hot compaction serves on the conversation model to hit the prefix cache (empty = conversation model everywhere)\n", c.Agent.CompactModel)
	fmt.Fprintf(&b, "experimental_high_speed_model = %v   # task 318.1: allow the high-speed model lane for highSpeedModels (off by default)\n", c.Agent.ExperimentalHighSpeedModel)
	// 任务 953：L0/L1 能力组披露面与 954/955 共用开关；渲染行已在上方
	// [agent] 开关群统一输出（task 953/955 合并文案），此处不重复渲染。
	fmt.Fprintf(&b, "experimental_proactive_compact = %v   # task 318.2: use proactive_compact_cooldown_minutes instead of the hard-coded 10min fold cooldown (off by default)\n", c.Agent.ExperimentalProactiveCompact)
	fmt.Fprintf(&b, "proactive_compact_cooldown_minutes = %d   # task 318.2: model-driven fold cooldown in minutes (default 10; used only when the switch above is on)\n", c.Agent.ProactiveCompactCooldownMinutes)
	// tl1397: ranges small-segment incremental compression. Experimental
	// (unstable tier): when on, a pressure transaction first tries an
	// append-only small summary over the un-folded delta, keeping the head
	// prefix byte-identical (tl1396 state-③ runtime gate; a line-breaking
	// fold is rejected and the full path takes over). Off = byte-for-byte
	// today's full-compression path. Risk: recent turns degrade from verbatim
	// to summary-grade detail, and the cache win depends on provider cache
	// behavior.
	fmt.Fprintf(&b, "experimental_ranges_compact = %v   # tl1397: ranges small-segment incremental compression, append-only summaries with a byte-stable head prefix (experimental, off by default; a pressure fold may keep less verbatim recent detail than the full path)\n", c.Agent.ExperimentalRangesCompact)
	// tl1419: model-driven ranges folds. Stacks a new trigger source on the
	// tl1397 lane (叠加不替代): the tool injects only while this switch is on,
	// the fold still rides the tl1397 transaction (savings floor + sliding
	// window flood gate replace the whole-range compress cooldown; the ranges
	// lane switch above must also be on at run time; the tl1396 state-③ red
	// line still gates every install). Tool add/remove needs a restart;
	// fold-time gates are live reads.
	fmt.Fprintf(&b, "experimental_model_ranges_compact = %v   # tl1419: let the model drive ranges folds via the compress_ranges tool (experimental, off by default; flood-gated by a per-fold savings floor + sliding frequency window; requires experimental_ranges_compact at run time; restart to add/remove the tool)\n", c.Agent.ExperimentalModelRangesCompact)
	fmt.Fprintf(&b, "model_ranges_fold_window_minutes = %d   # tl1419: sliding window length in minutes for model-driven ranges folds (0 = built-in 5)\n", c.Agent.ModelRangesFoldWindowMinutes)
	fmt.Fprintf(&b, "model_ranges_fold_window_max = %d   # tl1419: max model-driven ranges folds inside the sliding window (0 = built-in 2)\n", c.Agent.ModelRangesFoldWindowMax)
	// tl1957 (WIP c8b8616a8c 收编): the fold trigger threshold replaces the old
	// window/50 relative gate with a configurable absolute step (billion-context
	// 50K semantics). Render line is mandatory — the fixed-key-set render would
	// otherwise silently drop the key on the next save (WIP gap fixed here).
	fmt.Fprintf(&b, "ranges_fold_threshold_tokens = %d   # tl1957: ranges fold trigger threshold in billed tokens, an absolute step (0 = built-in 50000; values clamp into [20000, 100000])\n", c.Agent.RangesFoldThresholdTokens)
	// tl1992 (E10/E11): ranges_fold_reminder_veto retired (model always has
	// choice via merged consult); replaced by refusal cooldown turns.
	fmt.Fprintf(&b, "ranges_veto_cooldown_turns = %d   # tl1992: cooldown turns after the model declines a ranges fold consultation (0 = built-in 3; values clamp into [1, 20])\n", c.Agent.RangesVetoCooldownTurns)
	// tl1787 续作: idle-time pre-repair fork metadata splice (tl1674 phase-2
	// verdict; experimental, off by default). On, the events idle sweep tick
	// runs an extra pass that registers splice points/segment bounds/checksums
	// into the session's splice ledger — projection content is never touched.
	fmt.Fprintf(&b, "experimental_prepair_autosplice = %v   # tl1787: register pre-repair fork splices into the session's metadata ledger during the events idle sweep (pure metadata; the transcript and event log stay byte-for-byte unchanged; off by default)\n", c.Agent.ExperimentalPrepairAutosplice)
	// tl2024: checkpoint external-change drift detection (read-side guard,
	// experimental, off by default). At load, a .jsonl checkpoint that decodes
	// differently from the event-log replay AND carries a newer mtime than the
	// log is reported (banner + warning log) — nothing is blocked or rewritten.
	fmt.Fprintf(&b, "experimental_checkpoint_drift = %v   # tl2024: detect an externally edited .jsonl checkpoint at load (decodes differently from the event-log replay with a newer mtime) and surface a banner pointing at the session-merge runbook; advisory only, nothing is blocked; off by default\n", c.Agent.ExperimentalCheckpointDrift)
	fmt.Fprintf(&b, "experimental_cold_cache_compact = %v   # task 297: compact a long conversation once before it goes cold (off by default)\n", c.Agent.ExperimentalColdCacheCompact)
	fmt.Fprintf(&b, "cold_cache_compact_min_bytes = %d   # task 297: visible-context size floor in bytes (0 = built-in 614400 = 600 KiB)\n", c.Agent.ColdCacheCompactMinBytes)
	fmt.Fprintf(&b, "cold_cache_compact_idle_minutes = %d   # task 297: idle minutes before the cold-cache pass fires (0 = built-in 300 = 5h)\n", c.Agent.ColdCacheCompactIdleMinutes)
	fmt.Fprintf(&b, "experimental_curate_context = %v   # tl1378: register the curate_context tool (replace processed tool results with one-line notes; off by default)\n", c.Agent.ExperimentalCurateContext)
	fmt.Fprintf(&b, "experimental_zero_summary_compact = %v   # tl1691: zero-summary compaction — a fold installs a content-hash pointer + folded-work index instead of a digest, saving the full-prefill summary request; folded content comes back via the recall tool (experimental, off by default; live read at fold time)\n", c.Agent.ExperimentalZeroSummaryCompact)
	fmt.Fprintf(&b, "experimental_recall_tool = %v   # tl1691: register the recall tool (bring folded conversation back by #n address or keyword search; one budget per compaction; off by default; restart to add/remove the tool)\n", c.Agent.ExperimentalRecallTool)
	fmt.Fprintf(&b, "experimental_review_hint = %v   # tl1378: append an advisory review line to the latest tool result every 25 batches or +20k tokens (off by default)\n", c.Agent.ExperimentalReviewHint)
	// tl2053 B2：本键写出行随字段退役删除——恒开/恒显，fixed-key-set 渲染下次保存掉行（deprecated 清单承接存量键）。
	fmt.Fprintf(&b, "collab_inbox_merge = %q   # task 221: inbox drain merge mode (off | same_sender | all; default off)\n", NormalizeCollabInboxMerge(c.Agent.CollabInboxMerge))
	fmt.Fprintf(&b, "collab_guidance_merge = %v   # task 153: guidance shelf manual merge-next button\n", c.Agent.CollabGuidanceMerge)
	fmt.Fprintf(&b, "experimental_collab_background_delivery = %v   # task 224: collab delivery opens tabs inactive (woken conversation runs in background)\n", c.Agent.ExperimentalCollabBackgroundDelivery)
	fmt.Fprintf(&b, "experimental_collab_admission_gate = %v   # tl1340: pump-side admission policy table (source×list×@mention → explicit/inferred/ignore) ahead of the model layer, with the structured decision log; off = byte-identical pump\n", c.Agent.ExperimentalCollabAdmissionGate)
	if len(c.Agent.CollabAdmissionAllow) > 0 {
		quoted := make([]string, 0, len(c.Agent.CollabAdmissionAllow))
		for _, id := range c.Agent.CollabAdmissionAllow {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		fmt.Fprintf(&b, "collab_admission_allow = [%s]   # tl1340: sender contactIds the admission gate treats as allow-listed (deny wins)\n", strings.Join(quoted, ", "))
	}
	if len(c.Agent.CollabAdmissionDeny) > 0 {
		quoted := make([]string, 0, len(c.Agent.CollabAdmissionDeny))
		for _, id := range c.Agent.CollabAdmissionDeny {
			quoted = append(quoted, fmt.Sprintf("%q", id))
		}
		fmt.Fprintf(&b, "collab_admission_deny = [%s]   # tl1340: sender contactIds the admission gate refuses (terminal ignored_admission, no sender notice)\n", strings.Join(quoted, ", "))
	}
	fmt.Fprintf(&b, "perf_monitor_retention_hours = %d   # task 184: how long samples are kept (default 48h)\n", c.Agent.PerfMonitorRetentionHours)
	if len(c.Agent.PerfMonitorPaths) > 0 {
		quoted := make([]string, 0, len(c.Agent.PerfMonitorPaths))
		for _, pattern := range c.Agent.PerfMonitorPaths {
			quoted = append(quoted, fmt.Sprintf("%q", pattern))
		}
		fmt.Fprintf(&b, "perf_monitor_paths = [%s]   # task 184: glob patterns for the file-size table\n", strings.Join(quoted, ", "))
	}
	fmt.Fprintf(&b, "trace_as_state = %v   # task 60: Trace-as-State compaction (reasoning in summaries, re-read routing, guarded folds)\n", c.Agent.TraceAsState)
	fmt.Fprintf(&b, "interrupted_auto_resume = %v   # tl 1105: an outcome-unknown interrupted turn gets one host continuation turn instead of idling (default off)\n", c.Agent.InterruptedAutoResume)
	fmt.Fprintf(&b, "readiness_catch_up = %v   # task 117: let ordinary turns cite missing delivery evidence before pausing\n", c.Agent.ReadinessCatchUp)
	if c.Agent.ReadinessCatchUpLimit > 0 {
		fmt.Fprintf(&b, "readiness_catch_up_limit = %d   # max delivery catch-up rounds per run (1-2; default 1)\n", c.Agent.ReadinessCatchUpLimit)
	}
	fmt.Fprintf(&b, "plan_research_gate = %v   # task 118: require a read-only investigation (or a stated reason) before a plan lands\n", c.Agent.PlanResearchGate)
	if c.Agent.PlanResearchGateLimit > 0 {
		fmt.Fprintf(&b, "plan_research_gate_limit = %d   # max plan research-gate rounds per run (1-2; default 1)\n", c.Agent.PlanResearchGateLimit)
	}
	// Task 845 (user-ratified retry semantics): emitted only when non-default
	// — zero fields keep the agent-package defaults, which equal the pre-845
	// behavior, so the untouched config renders none of these keys.
	if c.Agent.RetryWaitBudgetMinutes > 0 {
		fmt.Fprintf(&b, "retry_wait_budget_minutes = %d   # task 845: 429-queue/5xx wait budget per turn (default 10)\n", c.Agent.RetryWaitBudgetMinutes)
	}
	if c.Agent.RetryQueueMax > 0 {
		fmt.Fprintf(&b, "retry_queue_max = %d   # task 845: max 429 queue rounds per turn (0 = uncapped, default)\n", c.Agent.RetryQueueMax)
	}
	if c.Agent.QuotaWaitBudgetMinutes > 0 {
		fmt.Fprintf(&b, "quota_wait_budget_minutes = %d   # task 845: quota long-wait budget per turn (default 30)\n", c.Agent.QuotaWaitBudgetMinutes)
	}
	if c.Agent.QuotaWaitIntervalMinutes > 0 {
		fmt.Fprintf(&b, "quota_wait_interval_minutes = %d   # task 845: quota probe cadence without Retry-After (default 5)\n", c.Agent.QuotaWaitIntervalMinutes)
	}
	fmt.Fprintf(&b, "read_only_task_background = %v   # task 118: offer run_in_background on read_only_task\n", c.Agent.ReadOnlyTaskBackground)
	if c.Agent.SubagentDefaultSteps > 0 {
		fmt.Fprintf(&b, "subagent_default_steps = %d   # task 118: override default non-review sub-agent step budget (0 = formula)\n", c.Agent.SubagentDefaultSteps)
	}
	if c.Agent.OutputStyle != "" {
		fmt.Fprintf(&b, "output_style = %q   # persona/tone folded into the prompt\n", c.Agent.OutputStyle)
	} else {
		b.WriteString("# output_style = \"explanatory\"   # explanatory | learning | concise | proactive | dual-track | custom; empty = default\n")
	}
	b.WriteString("\n")

	if shouldRenderProviders(c, defaults, scope) {
		for _, p := range c.Providers {
			b.WriteString("[[providers]]\n")
			fmt.Fprintf(&b, "name        = %q\n", p.Name)
			fmt.Fprintf(&b, "kind        = %q\n", p.Kind)
			fmt.Fprintf(&b, "base_url    = %q\n", p.BaseURL)
			if p.ChatURL != "" {
				fmt.Fprintf(&b, "chat_url    = %q   # legacy OpenAI chat endpoint override\n", p.ChatURL)
			}
			if p.RequestURL != "" {
				fmt.Fprintf(&b, "request_url = %q   # exact provider request URL; no path completion\n", p.RequestURL)
			}
			if len(p.Models) > 0 {
				fmt.Fprintf(&b, "models      = %s\n", renderStringArray(p.Models))
				if p.Default != "" {
					fmt.Fprintf(&b, "default     = %q\n", p.Default)
				}
			} else if p.Model != "" {
				fmt.Fprintf(&b, "model       = %q\n", p.Model)
			}
			if p.ModelsURL != "" {
				fmt.Fprintf(&b, "models_url  = %q   # auto-fetch models from this URL on startup\n", p.ModelsURL)
			}
			renderProviderIdentity(&b, p.APIKeyEnv, p.DisplayName)
			renderProviderHidden(&b, p.Hidden)
			if p.PresetID != "" {
				fmt.Fprintf(&b, "preset_id   = %q   # curated preset identity; settings UI uses it to avoid duplicate installs\n", p.PresetID)
			}
			if p.PresetVersion > 0 {
				fmt.Fprintf(&b, "preset_version = %d\n", p.PresetVersion)
			}
			if len(p.Headers) > 0 {
				fmt.Fprintf(&b, "headers     = %s   # extra static request headers; keep secrets in api_key_env\n", renderStringMap(p.Headers))
			}
			if len(p.ExtraBody) > 0 {
				fmt.Fprintf(&b, "extra_body  = %s   # extra top-level JSON request body fields for compatible gateways\n", renderAnyMap(p.ExtraBody))
			}
			if p.AuthHeader {
				b.WriteString("auth_header = true   # Anthropic-compatible: send Authorization: Bearer <api_key> instead of x-api-key\n")
			}
			if p.ResponsesMode != "" {
				fmt.Fprintf(&b, "responses_mode = %q   # responses provider: stateless|stateful\n", p.ResponsesMode)
			}
			if p.ResponsesStateful != nil {
				fmt.Fprintf(&b, "responses_stateful = %t   # legacy responses mode switch\n", *p.ResponsesStateful)
			}
			if p.BalanceURL != "" {
				fmt.Fprintf(&b, "balance_url = %q   # optional; wallet-balance endpoint shown in the status bar\n", p.BalanceURL)
			}
			if p.ContextWindow > 0 {
				fmt.Fprintf(&b, "context_window = %d   # tokens; compaction triggers near this limit\n", p.ContextWindow)
			}
			if p.MaxOutputTokens != 0 {
				fmt.Fprintf(&b, "max_output_tokens = %d   # per-turn total output; 0 = provider auto (official DeepSeek 384K, omit when safe); positive = cost cap; negative = force-omit; never affects compact_ratio\n", p.MaxOutputTokens)
			} else {
				b.WriteString("# max_output_tokens = 0       # recommended: official DeepSeek omits the field (server 384K ceiling)\n")
				b.WriteString("# max_output_tokens = 32768   # optional cost cap\n")
				b.WriteString("# max_output_tokens = 65536   # optional cost cap\n")
				b.WriteString("# max_output_tokens = 131072  # optional cost cap\n")
			}
			if p.Price != nil {
				fmt.Fprintf(&b, "price       = %s   # provider-wide fallback, per 1M tokens\n", renderPricingInline(p.Price))
			}
			if len(p.Prices) > 0 {
				fmt.Fprintf(&b, "prices      = %s   # per-model prices, per 1M tokens\n", renderPricingMap(p.Prices))
			}
			if cur := strings.TrimSpace(p.BillingCurrency); cur != "" {
				fmt.Fprintf(&b, "billing_currency = %q   # frozen list-price currency; independent of display_currency\n", billing.NormalizeCurrency(cur))
			}
			if mode := strings.TrimSpace(p.BillingMode); mode != "" && mode != "payg" {
				fmt.Fprintf(&b, "billing_mode = %q   # payg|subscription_equivalent\n", mode)
			}
			if p.Thinking != "" {
				fmt.Fprintf(&b, "thinking    = %q\n", p.Thinking)
			}
			if p.Effort != "" {
				fmt.Fprintf(&b, "effort      = %q\n", p.Effort)
			}
			if p.Vision {
				b.WriteString("vision      = true   # provider accepts image input for all listed models\n")
			}
			if p.VisionModels != nil {
				fmt.Fprintf(&b, "vision_models = %s   # models in this provider that accept image input\n", renderStringArray(p.VisionModels))
			}
			if len(p.HighSpeedModels) > 0 {
				fmt.Fprintf(&b, "high_speed_models = %s   # models in this provider marked high-throughput (task 318.1 exec-speed lane)\n", renderStringArray(p.HighSpeedModels))
			}
			if p.VisionDetail != "" {
				fmt.Fprintf(&b, "vision_detail = %q   # openai image detail hint: low|high; empty = auto\n", p.VisionDetail)
			}
			if p.WebSearch != nil {
				fmt.Fprintf(&b, "web_search  = %t   # independent web_search tool; omitted defaults on for supported official DeepSeek APIs\n", *p.WebSearch)
			}
			if p.ReasoningProtocol != "" {
				fmt.Fprintf(&b, "reasoning_protocol = %q   # auto|deepseek|glm|kimi-k3|openai|none; overrides model/endpoint reasoning detection\n", p.ReasoningProtocol)
			}
			if len(p.SupportedEfforts) > 0 {
				fmt.Fprintf(&b, "supported_efforts = %s   # custom /effort levels exposed by this provider; overrides the built-in Kind/BaseURL default\n", renderStringArray(p.SupportedEfforts))
			}
			if p.DefaultEffort != "" {
				fmt.Fprintf(&b, "default_effort    = %q   # used when /effort is auto or unset; must be one of supported_efforts\n", p.DefaultEffort)
			}
			if len(p.ModelOverrides) > 0 {
				fmt.Fprintf(&b, "model_overrides   = %s   # per-model context/output/reasoning/vision overrides for mixed gateways\n", renderModelOverrides(p.ModelOverrides))
			}
			if p.NoProxy {
				b.WriteString("no_proxy    = true   # reach this base_url directly, never via the proxy\n")
			}
			b.WriteString("\n")
		}
	}

	b.WriteString("[tools]\n")
	if len(c.Tools.Enabled) == 0 {
		b.WriteString("enabled = []   # empty = all built-in tools\n")
	} else {
		b.WriteString("enabled = [")
		for i, t := range c.Tools.Enabled {
			if i > 0 {
				b.WriteString(", ")
			}
			fmt.Fprintf(&b, "%q", t)
		}
		b.WriteString("]\n")
	}
	fmt.Fprintf(&b, "bash_timeout_seconds = %d   # foreground safety cap; set 0 for no tool-local cap\n", c.BashTimeoutSeconds())
	fmt.Fprintf(&b, "mcp_startup_timeout_seconds = %d   # background initialize + tools/list safety cap; per-plugin overrides may raise it\n", c.MCPStartupTimeoutSeconds())
	fmt.Fprintf(&b, "mcp_call_timeout_seconds = %d   # default MCP call safety cap; per-plugin/tool overrides may raise it\n\n", c.MCPCallTimeoutSeconds())

	b.WriteString("[tools.background_jobs]\n")
	fmt.Fprintf(&b, "stalled_warning_seconds = %d   # heads-up once per background job after this many quiet seconds; a quiet job is not necessarily stuck; 0 disables\n", c.BackgroundJobStalledWarningSeconds())
	// 任务553: idle-session wake — default off (iron rule 2). The budget keys
	// only shape the opt-in behavior and render their resolved defaults so the
	// full round-trip view stays explicit about what a session runs with.
	fmt.Fprintf(&b, "wake_idle_session = %t   # when an owned background job finishes and the session is idle, start one automatic continuation turn so the model handles the result; default false\n", c.BackgroundJobWakeIdleSession())
	fmt.Fprintf(&b, "wake_max_turns_per_window = %d   # anti self-drive budget: at most this many automatic wake turns per rolling window\n", c.BackgroundJobWakeMaxTurnsPerWindow())
	fmt.Fprintf(&b, "wake_window_seconds = %d   # rolling window for the wake budget\n", c.BackgroundJobWakeWindowSeconds())
	fmt.Fprintf(&b, "wake_throttle_seconds = %d   # minimum spacing between automatic wake turns\n\n", c.BackgroundJobWakeThrottleSeconds())

	b.WriteString("[tools.shell]\n")
	if c.Tools.Shell.Prefer != "" {
		fmt.Fprintf(&b, "prefer = %q   # auto|bash|powershell|pwsh; empty/default = auto-detect\n", c.Tools.Shell.Prefer)
	} else {
		b.WriteString("# prefer = \"auto\"   # auto|bash|powershell|pwsh; empty/default = auto-detect\n")
	}
	if c.Tools.Shell.Path != "" {
		fmt.Fprintf(&b, "path   = %q   # absolute path to the shell executable; empty = PATH lookup\n\n", c.Tools.Shell.Path)
	} else {
		b.WriteString("# path   = \"/opt/homebrew/bin/bash\"   # absolute path to the shell executable; empty = PATH lookup\n\n")
	}

	renderLSPConfig(&b, c.LSP)

	b.WriteString("[skills]\n")
	if len(c.Skills.Paths) > 0 {
		fmt.Fprintf(&b, "paths = %s   # extra custom skill roots\n", renderStringArray(c.Skills.Paths))
	} else {
		b.WriteString("# paths = [\"~/my-skills\", \"../shared/skills\"]   # extra custom skill roots\n")
	}
	if len(c.Skills.ExcludedPaths) > 0 {
		fmt.Fprintf(&b, "excluded_paths = %s   # skill roots hidden from discovery\n", renderStringArray(c.Skills.ExcludedPaths))
	} else {
		b.WriteString("# excluded_paths = [\"~/.agents/skills\"]   # hide convention roots without deleting folders\n")
	}
	if c.Skills.DisableImplicitInvocation {
		b.WriteString("disable_implicit_invocation = true   # keep /skill explicit; hide skill discovery and tools from the model\n")
	} else {
		b.WriteString("# disable_implicit_invocation = false   # keep skills available for automatic model invocation\n")
	}
	if c.Skills.MaxDepth != 0 {
		fmt.Fprintf(&b, "max_depth = %d   # nested scan depth; default 3, set 1 for legacy root-only discovery\n", c.SkillMaxDepth())
	} else {
		b.WriteString("# max_depth = 3   # nested scan depth; set 1 for legacy root-only discovery\n")
	}
	if disabled := c.DisabledSkillNames(); len(disabled) > 0 {
		fmt.Fprintf(&b, "disabled_skills = %s   # hidden from the prompt, slash invocation, and skill tools\n\n", renderStringArray(disabled))
	} else {
		b.WriteString("# disabled_skills = [\"review\"]   # hide noisy or unwanted skills\n\n")
	}

	b.WriteString("[permissions]\n")
	b.WriteString("# Per-call gating. mode = writer fallback when no rule matches: ask|allow|deny.\n")
	b.WriteString("# Readers always default to allow. Precedence: deny > ask > allow > fallback.\n")
	b.WriteString("# Rules are \"Tool\" or \"Tool(specifier)\"; e.g. Bash(go test:*), Edit(src/**).\n")
	mode := c.Permissions.Mode
	if mode == "" {
		mode = "ask"
	}
	fmt.Fprintf(&b, "mode  = %q\n", mode)
	if c.Permissions.AllowDynamicBash {
		b.WriteString("allow_dynamic_bash = true   # advanced: let mode=allow cover command substitution and interpreter -c/-e\n")
	} else {
		b.WriteString("# allow_dynamic_bash = false   # advanced opt-in; deny/ask and exact rules still take precedence\n")
	}
	b.WriteString(renderRuleList("deny", c.Permissions.Deny, `["Bash(rm -rf*)", "Bash(git push*)"]   # hard-blocked in every mode`))
	b.WriteString(renderRuleList("allow", c.Permissions.Allow, `["Bash(go test:*)", "Bash(git status:*)"]   # never prompted`))
	b.WriteString(renderRuleList("ask", c.Permissions.Ask, `["Edit(src/**)"]   # force a prompt even if otherwise allowed`))
	b.WriteString("\n")

	b.WriteString("[sandbox]\n")
	b.WriteString("# Confine tool blast radius. File-writers (write_file/edit_file/multi_edit/move_file)\n")
	b.WriteString("# may only write under workspace_root (empty = current dir) and allow_write extras.\n")
	b.WriteString("# bash = \"enforce\" jails each command in an OS sandbox when available;\n")
	b.WriteString("# without one, bash execution is refused. Empty defaults to enforce on macOS/Linux.\n")
	b.WriteString("# Windows has no OS-level Bash sandbox and fixes bash = \"off\".\n")
	b.WriteString("# network allows sandboxed bash egress.\n")
	if c.Sandbox.WorkspaceRoot != "" {
		fmt.Fprintf(&b, "workspace_root = %q\n", c.Sandbox.WorkspaceRoot)
	} else {
		b.WriteString("# workspace_root = \"\"            # default: current working directory\n")
	}
	if len(c.Sandbox.AllowWrite) > 0 {
		fmt.Fprintf(&b, "allow_write = %s\n", renderStringArray(c.Sandbox.AllowWrite))
	} else {
		b.WriteString("# allow_write = [\"/tmp\"]          # extra dirs writers may also modify\n")
	}
	if len(c.Sandbox.AllowGlobal) > 0 {
		fmt.Fprintf(&b, "allow_global = %s\n", renderStringArray(c.Sandbox.AllowGlobal))
	} else {
		b.WriteString("# allow_global = []              # user-global common dirs: every project may write\n")
		b.WriteString("#                                  # these and anything under them WITHOUT approval.\n")
		b.WriteString("#                                  # e.g. allow_global = [\"C:\\\\tmp\"] stops repeated\n")
		b.WriteString("#                                  # prompts for new subdirectories under it.\n")
	}
	if len(c.Sandbox.ForbidRead) > 0 {
		fmt.Fprintf(&b, "forbid_read = %s\n", renderStringArray(c.Sandbox.ForbidRead))
	} else {
		b.WriteString("# forbid_read = []                  # dirs the agent cannot read or list\n")
	}
	fmt.Fprintf(&b, "bash    = %q\n", c.BashMode())
	fmt.Fprintf(&b, "network = %v\n", c.Sandbox.Network)
	if c.Sandbox.OptimisticWrite {
		fmt.Fprintf(&b, "optimistic_write = %v\n", c.Sandbox.OptimisticWrite)
	} else {
		b.WriteString("# optimistic_write = false    # enable write-if-unchanged parallel writes (#9213)\n")
	}
	if c.Sandbox.ExperimentalBashHeavyGuard {
		fmt.Fprintf(&b, "experimental_bash_heavy_guard = %v\n", c.Sandbox.ExperimentalBashHeavyGuard)
	} else {
		b.WriteString("# experimental_bash_heavy_guard = false    # task 575: heavy bash commands (install/build) take the write lease under optimistic_write\n")
	}
	if c.Sandbox.ExperimentalParallelWriterReadOnlyBash {
		fmt.Fprintf(&b, "experimental_parallel_writer_readonly_bash = %v\n", c.Sandbox.ExperimentalParallelWriterReadOnlyBash)
	} else {
		b.WriteString("# experimental_parallel_writer_readonly_bash = false    # task 573: parallel writers keep a read-only bash when the OS sandbox cannot confine writes\n")
	}
	b.WriteString("\n")

	b.WriteString("[statusline]\n")
	b.WriteString("# A custom status line: a command whose first stdout line replaces the built-in\n")
	b.WriteString("# data row. It receives {\"model\",\"contextUsed\",\"contextWindow\",\"cwd\"} as JSON on stdin.\n")
	if c.Statusline.Command != "" {
		fmt.Fprintf(&b, "command = %q\n", c.Statusline.Command)
	} else {
		b.WriteString("# command = \"my-statusline.sh\"\n")
	}
	b.WriteString("\n")

	if shouldRenderBot(c, defaults, scope) {
		b.WriteString("# Bot gateway: multi-channel IM bot for QQ, Feishu/Lark, and WeChat.\n")
		b.WriteString("[bot]\n")
		fmt.Fprintf(&b, "enabled = %v\n", c.Bot.Enabled)
		if c.Bot.Model != "" {
			fmt.Fprintf(&b, "model = %q\n", c.Bot.Model)
		} else {
			b.WriteString("# model = \"\"   # empty = default_model\n")
		}
		if c.Bot.ToolApprovalMode != "" {
			fmt.Fprintf(&b, "tool_approval_mode = %q   # ask|auto|yolo; yolo skips tool approvals only\n", c.Bot.ToolApprovalMode)
		} else {
			b.WriteString("# tool_approval_mode = \"ask\"   # ask|auto|yolo; ask and plan decisions still wait\n")
		}
		fmt.Fprintf(&b, "max_steps = %d\n", c.Bot.MaxSteps)
		fmt.Fprintf(&b, "debounce_ms = %d\n", c.Bot.DebounceMs)
		if c.Bot.QueueMode != "" {
			fmt.Fprintf(&b, "queue_mode = %q   # steer|followup|collect|interrupt\n", c.Bot.QueueMode)
		} else {
			b.WriteString("# queue_mode = \"steer\"   # steer|followup|collect|interrupt\n")
		}
		if c.Bot.QueueCap > 0 {
			fmt.Fprintf(&b, "queue_cap = %d\n", c.Bot.QueueCap)
		} else {
			b.WriteString("# queue_cap = 20\n")
		}
		if c.Bot.QueueDrop != "" {
			fmt.Fprintf(&b, "queue_drop = %q   # summarize|old|new\n", c.Bot.QueueDrop)
		} else {
			b.WriteString("# queue_drop = \"summarize\"   # summarize|old|new\n")
		}
		fmt.Fprintf(&b, "ignore_self_messages = %v   # ignore bot echo by returned message_id and configured self user ids\n", c.Bot.IgnoreSelfMessages)
		b.WriteString("\n[bot.self_user_ids]\n")
		fmt.Fprintf(&b, "qq = %s\n", renderStringArray(c.Bot.SelfUserIDs.QQ))
		fmt.Fprintf(&b, "feishu = %s\n", renderStringArray(c.Bot.SelfUserIDs.Feishu))
		fmt.Fprintf(&b, "weixin = %s\n", renderStringArray(c.Bot.SelfUserIDs.Weixin))
		fmt.Fprintf(&b, "dingtalk = %s\n", renderStringArray(c.Bot.SelfUserIDs.Dingtalk))
		b.WriteString("\n[bot.control]\n")
		fmt.Fprintf(&b, "enabled = %v   # local loopback HTTP API for status/send; requires Bearer token\n", c.Bot.Control.Enabled)
		if strings.TrimSpace(c.Bot.Control.Addr) != "" {
			fmt.Fprintf(&b, "addr = %q\n", c.Bot.Control.Addr)
		} else {
			b.WriteString("# addr = \"127.0.0.1:37913\"\n")
		}
		if strings.TrimSpace(c.Bot.Control.TokenEnv) != "" {
			fmt.Fprintf(&b, "token_env = %q\n", c.Bot.Control.TokenEnv)
		} else {
			b.WriteString("# token_env = \"REASONIX_BOT_CONTROL_TOKEN\"\n")
		}
		if len(c.Bot.Routes) > 0 {
			for _, route := range c.Bot.Routes {
				b.WriteString("\n[[bot.routes]]\n")
				renderBotRoute(&b, route)
			}
		}
		if len(c.Bot.DesktopWatchers) > 0 {
			for _, watcher := range c.Bot.DesktopWatchers {
				b.WriteString("\n[[bot.desktop_watchers]]\n")
				renderBotDesktopWatcher(&b, watcher)
			}
		}
		b.WriteString("\n[bot.pairing]\n")
		fmt.Fprintf(&b, "enabled = %v\n", c.Bot.Pairing.Enabled)
		if c.Bot.Pairing.RequestTTLMinutes > 0 {
			fmt.Fprintf(&b, "request_ttl_minutes = %d\n", c.Bot.Pairing.RequestTTLMinutes)
		} else {
			b.WriteString("# request_ttl_minutes = 60\n")
		}
		if c.Bot.Pairing.MaxPendingPerPlatform > 0 {
			fmt.Fprintf(&b, "max_pending_per_platform = %d\n", c.Bot.Pairing.MaxPendingPerPlatform)
		} else {
			b.WriteString("# max_pending_per_platform = 3\n")
		}
		b.WriteString("\n[bot.allowlist]\n")
		fmt.Fprintf(&b, "enabled = %v\n", c.Bot.Allowlist.Enabled)
		fmt.Fprintf(&b, "allow_all = %v\n", c.Bot.Allowlist.AllowAll)
		fmt.Fprintf(&b, "qq_users = %s\n", renderStringArray(c.Bot.Allowlist.QQUsers))
		fmt.Fprintf(&b, "feishu_users = %s\n", renderStringArray(c.Bot.Allowlist.FeishuUsers))
		fmt.Fprintf(&b, "weixin_users = %s\n", renderStringArray(c.Bot.Allowlist.WeixinUsers))
		fmt.Fprintf(&b, "dingtalk_users = %s\n", renderStringArray(c.Bot.Allowlist.DingtalkUsers))
		fmt.Fprintf(&b, "qq_approvers = %s\n", renderStringArray(c.Bot.Allowlist.QQApprovers))
		fmt.Fprintf(&b, "feishu_approvers = %s\n", renderStringArray(c.Bot.Allowlist.FeishuApprovers))
		fmt.Fprintf(&b, "weixin_approvers = %s\n", renderStringArray(c.Bot.Allowlist.WeixinApprovers))
		fmt.Fprintf(&b, "dingtalk_approvers = %s\n", renderStringArray(c.Bot.Allowlist.DingtalkApprovers))
		fmt.Fprintf(&b, "qq_admins = %s\n", renderStringArray(c.Bot.Allowlist.QQAdmins))
		fmt.Fprintf(&b, "feishu_admins = %s\n", renderStringArray(c.Bot.Allowlist.FeishuAdmins))
		fmt.Fprintf(&b, "weixin_admins = %s\n", renderStringArray(c.Bot.Allowlist.WeixinAdmins))
		fmt.Fprintf(&b, "dingtalk_admins = %s\n", renderStringArray(c.Bot.Allowlist.DingtalkAdmins))
		fmt.Fprintf(&b, "qq_groups = %s\n", renderStringArray(c.Bot.Allowlist.QQGroups))
		fmt.Fprintf(&b, "feishu_groups = %s\n", renderStringArray(c.Bot.Allowlist.FeishuGroups))
		fmt.Fprintf(&b, "weixin_groups = %s\n", renderStringArray(c.Bot.Allowlist.WeixinGroups))
		fmt.Fprintf(&b, "dingtalk_groups = %s\n", renderStringArray(c.Bot.Allowlist.DingtalkGroups))
		b.WriteString("\n[bot.qq]\n")
		fmt.Fprintf(&b, "enabled = %v\n", c.Bot.QQ.Enabled)
		fmt.Fprintf(&b, "app_id = %q\n", c.Bot.QQ.AppID)
		fmt.Fprintf(&b, "app_secret_env = %q\n", c.Bot.QQ.AppSecretEnv)
		fmt.Fprintf(&b, "sandbox = %v\n", c.Bot.QQ.Sandbox)
		if strings.TrimSpace(c.Bot.QQ.Model) != "" {
			fmt.Fprintf(&b, "model = %q\n", strings.TrimSpace(c.Bot.QQ.Model))
		}
		if strings.TrimSpace(c.Bot.QQ.ToolApprovalMode) != "" {
			fmt.Fprintf(&b, "tool_approval_mode = %q\n", strings.TrimSpace(c.Bot.QQ.ToolApprovalMode))
		}
		if strings.TrimSpace(c.Bot.QQ.WorkspaceRoot) != "" {
			fmt.Fprintf(&b, "workspace_root = %q\n", strings.TrimSpace(c.Bot.QQ.WorkspaceRoot))
		}
		if parts := renderBotAccess(c.Bot.QQ.Access); parts != "" {
			fmt.Fprintf(&b, "access = %s\n", parts)
		}
		b.WriteString("\n[bot.feishu]\n")
		fmt.Fprintf(&b, "enabled = %v\n", c.Bot.Feishu.Enabled)
		fmt.Fprintf(&b, "app_id = %q\n", c.Bot.Feishu.AppID)
		fmt.Fprintf(&b, "domain = %q\n", c.Bot.Feishu.Domain)
		fmt.Fprintf(&b, "app_secret_env = %q\n", c.Bot.Feishu.AppSecretEnv)
		fmt.Fprintf(&b, "verification_token = %q\n", c.Bot.Feishu.VerificationToken)
		fmt.Fprintf(&b, "mode = %q\n", c.Bot.Feishu.Mode)
		fmt.Fprintf(&b, "webhook_port = %d\n", c.Bot.Feishu.WebhookPort)
		fmt.Fprintf(&b, "require_mention = %v\n", c.Bot.Feishu.RequireMention)
		if len(c.Bot.Feishu.OutboundMediaRoots) > 0 {
			fmt.Fprintf(&b, "outbound_media_roots = %s\n", renderStringArray(c.Bot.Feishu.OutboundMediaRoots))
		}
		b.WriteString("\n[bot.weixin]\n")
		fmt.Fprintf(&b, "enabled = %v\n", c.Bot.Weixin.Enabled)
		fmt.Fprintf(&b, "account_id = %q\n", c.Bot.Weixin.AccountID)
		fmt.Fprintf(&b, "token_env = %q\n", c.Bot.Weixin.TokenEnv)
		fmt.Fprintf(&b, "api_base = %q\n", c.Bot.Weixin.APIBase)
		b.WriteString("\n[bot.dingtalk]\n")
		fmt.Fprintf(&b, "enabled = %v\n", c.Bot.Dingtalk.Enabled)
		fmt.Fprintf(&b, "client_id = %q\n", c.Bot.Dingtalk.ClientID)
		fmt.Fprintf(&b, "client_secret = %q\n", c.Bot.Dingtalk.ClientSecret)
		fmt.Fprintf(&b, "client_id_env = %q\n", c.Bot.Dingtalk.ClientIDEnv)
		fmt.Fprintf(&b, "secret_env = %q\n", c.Bot.Dingtalk.SecretEnv)
		fmt.Fprintf(&b, "bot_name = %q\n", c.Bot.Dingtalk.BotName)
		fmt.Fprintf(&b, "require_mention = %v\n", c.Bot.Dingtalk.RequireMention)
		if strings.TrimSpace(c.Bot.Dingtalk.Model) != "" {
			fmt.Fprintf(&b, "model = %q\n", strings.TrimSpace(c.Bot.Dingtalk.Model))
		}
		if strings.TrimSpace(c.Bot.Dingtalk.ToolApprovalMode) != "" {
			fmt.Fprintf(&b, "tool_approval_mode = %q\n", strings.TrimSpace(c.Bot.Dingtalk.ToolApprovalMode))
		}
		if strings.TrimSpace(c.Bot.Dingtalk.WorkspaceRoot) != "" {
			fmt.Fprintf(&b, "workspace_root = %q\n", strings.TrimSpace(c.Bot.Dingtalk.WorkspaceRoot))
		}
		if parts := renderBotAccess(c.Bot.Dingtalk.Access); parts != "" {
			fmt.Fprintf(&b, "access = %s\n", parts)
		}
		if len(c.Bot.Dingtalk.SessionMappings) > 0 {
			fmt.Fprintf(&b, "session_mappings = %s\n", renderBotSessionMappings(c.Bot.Dingtalk.SessionMappings))
		}
		for _, conn := range c.Bot.Connections {
			b.WriteString("\n[[bot.connections]]\n")
			fmt.Fprintf(&b, "id = %q\n", conn.ID)
			fmt.Fprintf(&b, "provider = %q\n", conn.Provider)
			fmt.Fprintf(&b, "domain = %q\n", conn.Domain)
			fmt.Fprintf(&b, "label = %q\n", conn.Label)
			fmt.Fprintf(&b, "enabled = %v\n", conn.Enabled)
			fmt.Fprintf(&b, "status = %q\n", conn.Status)
			if conn.Model != "" {
				fmt.Fprintf(&b, "model = %q\n", conn.Model)
			}
			if conn.ToolApprovalMode != "" {
				fmt.Fprintf(&b, "tool_approval_mode = %q\n", conn.ToolApprovalMode)
			}
			if conn.WorkspaceRoot != "" {
				fmt.Fprintf(&b, "workspace_root = %q\n", conn.WorkspaceRoot)
			}
			if parts := renderBotAccess(conn.Access); parts != "" {
				fmt.Fprintf(&b, "access = %s\n", parts)
			}
			if conn.LastError != "" {
				fmt.Fprintf(&b, "last_error = %q\n", conn.LastError)
			}
			if conn.CreatedAt != "" {
				fmt.Fprintf(&b, "created_at = %q\n", conn.CreatedAt)
			}
			if conn.UpdatedAt != "" {
				fmt.Fprintf(&b, "updated_at = %q\n", conn.UpdatedAt)
			}
			if parts := renderBotCredential(conn.Credential); parts != "" {
				fmt.Fprintf(&b, "credential = %s\n", parts)
			}
			if len(conn.SessionMappings) > 0 {
				fmt.Fprintf(&b, "session_mappings = %s\n", renderBotSessionMappings(conn.SessionMappings))
			}
		}
		b.WriteString("\n")
	}

	// [secrets] is user/global only: LoadForRoot discards project values, so
	// the project scope never renders it. Rendering it here is what lets a
	// user's saved toggles survive config rewrites (WriteFile re-renders the
	// whole file from the struct).
	if scope != RenderScopeProject {
		b.WriteString("[secrets]   # credential protection; user/global only, ./reasonix.toml cannot override\n")
		if c.Secrets.FilterSubprocessEnv {
			b.WriteString("filter_subprocess_env = true   # strip credential-named env vars from tool/hook/LSP/MCP subprocesses\n")
		} else {
			b.WriteString("# filter_subprocess_env = false   # opt-in; stripping tokens breaks gh, HTTPS git push, npm publish\n")
		}
		if c.Secrets.ProtectSensitiveFiles {
			b.WriteString("protect_sensitive_files = true   # hide .env*/credential files/key files and ~/.ssh,~/.aws,~/.docker,etc from read tools\n")
		} else {
			b.WriteString("# protect_sensitive_files = false   # opt-in; hiding credential files can break legitimate edit workflows\n")
		}
		b.WriteString("\n")
	}

	// [sentinel] is user/global only, same class as [secrets] (task 410): the
	// bottom lines must not be weakenable by a project reasonix.toml, and
	// rendering the section here is what lets a user's saved toggles survive
	// config rewrites.
	if scope != RenderScopeProject {
		b.WriteString("[sentinel]   # 硬禁区底线 + 出口 secret 扫描；user/global only, ./reasonix.toml cannot override\n")
		if c.Sentinel.HardForbidden != nil && !*c.Sentinel.HardForbidden {
			b.WriteString("hard_forbidden = false   # 默认开（保护非功能）；仅显式关闭才渲染这一行\n")
		} else {
			b.WriteString("# hard_forbidden = false   # 默认开：force push 保护分支/删 .git/外发凭据/改系统配置，yolo 下也拦截\n")
		}
		if c.Sentinel.ExitScan {
			b.WriteString("exit_scan = true   # 实验开关：git commit/push 等外发内容做 secret 形态扫描，命中即阻断\n")
		} else {
			b.WriteString("# exit_scan = false   # opt-in 实验开关；默认关，误杀面待实测\n")
		}
		// 任务 895：穿透封堵开关显式值必须渲染出来，否则设置页写入的
		// `penetration_guard = false` 会在下一次 Save 时静默丢失（回环缺口）。
		if c.Sentinel.PenetrationGuard != nil {
			fmt.Fprintf(&b, "penetration_guard = %v   # 任务 895 实验开关：包装/子 shell/git 全局选项穿透封堵（sentinel_penetration_guard）\n",
				*c.Sentinel.PenetrationGuard)
		} else {
			b.WriteString("# penetration_guard = false   # 缺省开（sentinel.PenetrationGuardDefault，实测开销 P50 +2.9µs/P99 无回退）；穿透封堵实验开关\n")
		}
		if len(c.Sentinel.ProtectedBranches) > 0 {
			quoted := make([]string, 0, len(c.Sentinel.ProtectedBranches))
			for _, branch := range c.Sentinel.ProtectedBranches {
				quoted = append(quoted, fmt.Sprintf("%q", branch))
			}
			fmt.Fprintf(&b, "protected_branches = [%s]\n", strings.Join(quoted, ", "))
		}
		// disabled_rules 渲染（任务 896，852 调研改进建议 #2）：此前漏渲染，
		// cfg.Save() 重写配置时用户手写的禁用清单会静默丢失——一行配置关掉
		// 底线后连配置本身都留不下来。与 protected_branches 同形态：非空才渲染。
		if len(c.Sentinel.DisabledRules) > 0 {
			quoted := make([]string, 0, len(c.Sentinel.DisabledRules))
			for _, rule := range c.Sentinel.DisabledRules {
				quoted = append(quoted, fmt.Sprintf("%q", rule))
			}
			fmt.Fprintf(&b, "disabled_rules = [%s]   # 禁用的硬规则 id；装配时发 WARN+会话通知\n", strings.Join(quoted, ", "))
		}
		b.WriteString("\n")
	}

	// [serve] is user/global only: it carries the serve frontend auth settings
	// and the bus bearer tokens, which must never land in a shared project
	// reasonix.toml. Rendered via renderServeConfig (task 432): before that the
	// whole section was silently dropped on save — `reasonix bus enroll` set
	// [serve.bus_mcp] in memory, cfg.Save() rewrote the file without it, and
	// enroll reported success.
	renderServeConfig(&b, c, scope)

	renderRemoteConfig(&b, c, scope)

	b.WriteString("# External MCP servers. type: \"stdio\" (default, a subprocess) | \"http\" | \"sse\".\n")
	b.WriteString("# ${VAR} / ${VAR:-default} are expanded from the environment in command/args/env/url/headers.\n")
	plugins := tomlPluginsForScope(c.Plugins, scope)
	if len(plugins) == 0 {
		b.WriteString("# [[plugins]]\n")
		b.WriteString("# name    = \"example\"\n")
		b.WriteString("# command = \"reasonix-plugin-example\"\n")
		b.WriteString("# startup_timeout_seconds = 60    # optional initialize + tools/list cap\n")
		b.WriteString("# call_timeout_seconds = 600       # optional per-server MCP call timeout\n")
		b.WriteString("# tool_timeout_seconds = { \"generate_video\" = 1800 }   # raw MCP tool names\n")
		b.WriteString("# [[plugins]]                                  # a remote server over Streamable HTTP\n")
		b.WriteString("# name    = \"stripe\"\n")
		b.WriteString("# type    = \"http\"\n")
		b.WriteString("# url     = \"https://mcp.stripe.com\"\n")
		b.WriteString("# headers = { Authorization = \"Bearer ${STRIPE_KEY}\" }\n")
	} else {
		for _, pl := range plugins {
			b.WriteString("\n[[plugins]]\n")
			fmt.Fprintf(&b, "name    = %q\n", pl.Name)
			if pl.Type != "" {
				fmt.Fprintf(&b, "type    = %q\n", pl.Type)
			}
			if pl.Command != "" {
				fmt.Fprintf(&b, "command = %q\n", pl.Command)
			}
			if len(pl.Args) > 0 {
				fmt.Fprintf(&b, "args    = %s\n", renderStringArray(pl.Args))
			}
			if pl.URL != "" {
				fmt.Fprintf(&b, "url     = %q\n", pl.URL)
			}
			if len(pl.Headers) > 0 {
				fmt.Fprintf(&b, "headers = %s\n", renderStringMap(pl.Headers))
			}
			if len(pl.Env) > 0 {
				fmt.Fprintf(&b, "env     = %s\n", renderStringMap(pl.Env))
			}
			if pl.StartupTimeoutSeconds > 0 {
				b.WriteString("# Per-server MCP initialize + tools/list timeout; 0 keeps the global/default cap.\n")
				fmt.Fprintf(&b, "startup_timeout_seconds = %d\n", pl.StartupTimeoutSeconds)
			}
			if pl.CallTimeoutSeconds > 0 {
				b.WriteString("# Per-server MCP call timeout; 0 keeps the global/default cap.\n")
				fmt.Fprintf(&b, "call_timeout_seconds = %d\n", pl.CallTimeoutSeconds)
			}
			if hasPositiveIntMap(pl.ToolTimeoutSeconds) {
				b.WriteString("# Raw MCP tool names with per-tool call timeouts.\n")
				fmt.Fprintf(&b, "tool_timeout_seconds = %s\n", renderIntMap(pl.ToolTimeoutSeconds))
			}
			renderPluginPolicy(&b, pl)
		}
	}

	return b.String()
}

// tomlPluginsForScope keeps merged runtime entries in their owning config
// source. Unknown provenance is retained for callers that construct a Config
// directly before saving it to a specific target.
func tomlPluginsForScope(plugins []PluginEntry, scope RenderScope) []PluginEntry {
	if scope == RenderScopeFull {
		return plugins
	}
	out := make([]PluginEntry, 0, len(plugins))
	for _, pl := range plugins {
		switch pl.Source {
		case MCPSourceUnknown:
			out = append(out, pl)
		case MCPSourceUserConfig:
			if scope == RenderScopeUser {
				out = append(out, pl)
			}
		case MCPSourceProjectConfig:
			if scope == RenderScopeProject {
				out = append(out, pl)
			}
		}
	}
	return out
}

// RenderTOMLProjectDelta generates TOML containing only the sections and fields
// that differ from built-in defaults. Unlike RenderTOMLForScope (which renders
// the full config with comments), this emits clean TOML that can be surgically
// merged into an existing project config file via replaceTOMLSection.
func RenderTOMLProjectDelta(c *Config) string {
	if c == nil {
		return ""
	}
	d := Default()
	var b strings.Builder

	// Top-level scalar fields
	if v := configVersion(c); v != d.ConfigVersion {
		fmt.Fprintf(&b, "config_version = %d\n", v)
	}
	if c.DefaultModel != d.DefaultModel {
		fmt.Fprintf(&b, "default_model = %q\n", c.DefaultModel)
	}
	// Conversation store mode (task 155). Rendered unconditionally: it lives on
	// the top-level Config rather than [desktop], and a hand-added line used to be
	// dropped by the next settings save. (It used to sit inside the default_model
	// branch above, so a mode change on its own was silently dropped on save.)
	// 任务 916：面板锁定 v3_only；注释列全四档，v4 档存量配置原样渲染往返。
	fmt.Fprintf(&b, "session_storage = %q   # v3_only (default, settings-locked per task 916) | dual_write_read_v3 | dual_write_read_v4 | v4_only (needs a restart)\n", SessionStorageMode(c))
	// Event-log rotation gate/thresholds (task 333): rendered unconditionally
	// like session_storage above — mergeTOMLTopLevelFields only replaces keys
	// the delta carries, so a sparse rendering would leave a stale
	// events_auto_rotation = "auto" line behind after the setting reverts to
	// the default (the 81/123 lost-line class, inverted; review finding).
	fmt.Fprintf(&b, "events_auto_rotation = %q   # off | manual (default) | auto\n", EventsAutoRotationMode(c))
	fmt.Fprintf(&b, "events_rotation_factor = %.1f   # auto only (2-16)\n", EventsRotationFactor(c))
	fmt.Fprintf(&b, "events_rotation_cap_mb = %d   # auto only; 0 = off\n", EventsRotationCapMB(c))
	if c.Language != "" && c.Language != d.Language {
		fmt.Fprintf(&b, "language = %q\n", c.Language)
	}

	// [ui] section — whole-section comparison
	if !reflect.DeepEqual(c.UI, d.UI) {
		b.WriteString("[ui]\n")
		if c.UI.Theme != d.UI.Theme {
			fmt.Fprintf(&b, "theme = %q\n", c.UITheme())
		}
		if s := c.UIThemeStyle(); s != "" && s != d.UIThemeStyle() {
			fmt.Fprintf(&b, "theme_style = %q\n", s)
		}
		if l := c.UIShortcutLayout(); l != "classic" {
			fmt.Fprintf(&b, "shortcut_layout = %q\n", l)
		}
		if strings.TrimSpace(c.UI.CursorShape) != "" {
			fmt.Fprintf(&b, "cursor_shape = %q\n", c.UICursorShape())
		}
		if c.UI.CloseBehavior != d.UI.CloseBehavior {
			fmt.Fprintf(&b, "close_behavior = %q\n", c.DesktopCloseBehavior())
		}
		if c.UI.ShowReasoning != d.UI.ShowReasoning {
			fmt.Fprintf(&b, "show_reasoning = %v\n", c.UI.ShowReasoning)
		}
		if c.UI.ShowTurnUsage != d.UI.ShowTurnUsage {
			fmt.Fprintf(&b, "show_turn_usage = %v\n", c.UI.ShowTurnUsage)
		}
		b.WriteString("\n")
	}

	// [network] section
	if !reflect.DeepEqual(c.Network, d.Network) {
		b.WriteString("[network]\n")
		if c.Network.ProxyMode != d.Network.ProxyMode {
			fmt.Fprintf(&b, "proxy_mode = %q\n", c.NetworkProxyMode())
		}
		if c.Network.ProxyURL != "" {
			fmt.Fprintf(&b, "proxy_url = %q\n", c.Network.ProxyURL)
		}
		if c.Network.NoProxy != "" {
			fmt.Fprintf(&b, "no_proxy = %q\n", c.Network.NoProxy)
		}
		if c.Network.Proxy.Type != "" || c.Network.Proxy.Server != "" || c.Network.Proxy.Port > 0 || c.Network.Proxy.Username != "" || c.Network.Proxy.Password != "" {
			b.WriteString("[network.proxy]\n")
			pt := c.Network.Proxy.Type
			if pt == "" {
				pt = "socks5"
			}
			fmt.Fprintf(&b, "type = %q\n", pt)
			if c.Network.Proxy.Server != "" {
				fmt.Fprintf(&b, "server = %q\n", c.Network.Proxy.Server)
			}
			if c.Network.Proxy.Port > 0 {
				fmt.Fprintf(&b, "port = %d\n", c.Network.Proxy.Port)
			}
			if c.Network.Proxy.Username != "" {
				fmt.Fprintf(&b, "username = %q\n", c.Network.Proxy.Username)
			}
			if c.Network.Proxy.Password != "" {
				fmt.Fprintf(&b, "password = %q\n", c.Network.Proxy.Password)
			}
		}
		if c.Network.RetryBudget != d.Network.RetryBudget {
			rb := c.Network.RetryBudget
			b.WriteString("[network.retry_budget]\n")
			fmt.Fprintf(&b, "enabled = %v\n", rb.Enabled)
			if rb.MaxRetries != 0 {
				fmt.Fprintf(&b, "max_retries = %d\n", rb.MaxRetries)
			}
			if rb.DialTimeoutSeconds != 0 {
				fmt.Fprintf(&b, "dial_timeout_seconds = %d\n", rb.DialTimeoutSeconds)
			}
			if rb.FastBackoffSeconds != 0 {
				fmt.Fprintf(&b, "fast_backoff_seconds = %d\n", rb.FastBackoffSeconds)
			}
			if rb.WallClockSeconds != 0 {
				fmt.Fprintf(&b, "wall_clock_seconds = %d\n", rb.WallClockSeconds)
			}
		}
		b.WriteString("\n")
	}

	// [agent] section — per-field comparison
	var agentBuf strings.Builder
	anyAgent := false

	if sp := strings.TrimSpace(c.Agent.SystemPrompt); sp != "" && sp != d.Agent.SystemPrompt {
		agentBuf.WriteString("system_prompt = \"\"\"\n")
		agentBuf.WriteString(sp)
		agentBuf.WriteString("\"\"\"\n")
		anyAgent = true
	}
	if c.Agent.SystemPromptFile != "" && c.Agent.SystemPromptFile != d.Agent.SystemPromptFile {
		fmt.Fprintf(&agentBuf, "system_prompt_file = %q\n", c.Agent.SystemPromptFile)
		anyAgent = true
	}
	if c.Agent.Temperature != d.Agent.Temperature {
		fmt.Fprintf(&agentBuf, "temperature = %s\n", formatFloat(c.Agent.Temperature))
		anyAgent = true
	}
	diffRecoveryAndCompletionValidation(&agentBuf, *c, *d, &anyAgent)
	if c.Agent.ReasoningLanguage != d.Agent.ReasoningLanguage {
		if l := c.ReasoningLanguage(); l != "auto" {
			fmt.Fprintf(&agentBuf, "reasoning_language = %q\n", l)
			anyAgent = true
		}
	}
	if c.Agent.CompactRatio != d.Agent.CompactRatio {
		fmt.Fprintf(&agentBuf, "compact_ratio = %s\n", formatFloat(c.Agent.CompactRatio))
		anyAgent = true
	}
	if c.Agent.Keep != nil && !reflect.DeepEqual(c.Agent.Keep, d.Agent.Keep) {
		fmt.Fprintf(&agentBuf, "keep = %s\n", renderStringArray(c.Agent.Keep))
		anyAgent = true
	}
	if c.Agent.RecentKeep > 0 && c.Agent.RecentKeep != d.Agent.RecentKeep {
		fmt.Fprintf(&agentBuf, "recent_keep = %d\n", c.Agent.RecentKeep)
		anyAgent = true
	}
	if len(c.Agent.PlanModeReadOnlyCommands) > 0 && !reflect.DeepEqual(c.Agent.PlanModeReadOnlyCommands, d.Agent.PlanModeReadOnlyCommands) {
		fmt.Fprintf(&agentBuf, "plan_mode_read_only_commands = %s\n", renderStringArray(c.Agent.PlanModeReadOnlyCommands))
		anyAgent = true
	}
	if c.Agent.TextRepeatN != 0 && c.Agent.TextRepeatN != d.Agent.TextRepeatN {
		fmt.Fprintf(&agentBuf, "text_repeat_n = %d\n", c.Agent.TextRepeatN)
		anyAgent = true
	}
	if c.Agent.TextRepeatThreshold != 0 && c.Agent.TextRepeatThreshold != d.Agent.TextRepeatThreshold {
		fmt.Fprintf(&agentBuf, "text_repeat_threshold = %d\n", c.Agent.TextRepeatThreshold)
		anyAgent = true
	}
	renderAgentModelAssignmentDelta(&agentBuf, c, d, &anyAgent)
	if c.Agent.SubagentEffort != "" && c.Agent.SubagentEffort != d.Agent.SubagentEffort {
		fmt.Fprintf(&agentBuf, "subagent_effort = %q\n", c.Agent.SubagentEffort)
		anyAgent = true
	}
	if len(c.Agent.SubagentEfforts) > 0 && !reflect.DeepEqual(c.Agent.SubagentEfforts, d.Agent.SubagentEfforts) {
		fmt.Fprintf(&agentBuf, "subagent_efforts = %s\n", renderStringMap(c.Agent.SubagentEfforts))
		anyAgent = true
	}
	if c.Agent.MaxSubagentDepth != d.Agent.MaxSubagentDepth {
		fmt.Fprintf(&agentBuf, "max_subagent_depth = %d\n", c.Agent.MaxSubagentDepth)
		anyAgent = true
	}
	if c.Agent.OutputStyle != "" && c.Agent.OutputStyle != d.Agent.OutputStyle {
		fmt.Fprintf(&agentBuf, "output_style = %q\n", c.Agent.OutputStyle)
		anyAgent = true
	}

	if anyAgent {
		b.WriteString("[agent]\n")
		b.WriteString(agentBuf.String())
		b.WriteString("\n")
	}

	// [[providers]] — include user-defined providers that aren't built-in
	proj := projectScopedConfigForRender(c)
	if proj != nil && len(proj.Providers) > 0 && !reflect.DeepEqual(proj.Providers, d.Providers) {
		for _, p := range proj.Providers {
			b.WriteString("[[providers]]\n")
			fmt.Fprintf(&b, "name        = %q\n", p.Name)
			fmt.Fprintf(&b, "kind        = %q\n", p.Kind)
			fmt.Fprintf(&b, "base_url    = %q\n", p.BaseURL)
			if p.ChatURL != "" {
				fmt.Fprintf(&b, "chat_url    = %q\n", p.ChatURL)
			}
			if p.RequestURL != "" {
				fmt.Fprintf(&b, "request_url = %q\n", p.RequestURL)
			}
			if len(p.Models) > 0 {
				fmt.Fprintf(&b, "models      = %s\n", renderStringArray(p.Models))
				if p.Default != "" {
					fmt.Fprintf(&b, "default     = %q\n", p.Default)
				}
			} else if p.Model != "" {
				fmt.Fprintf(&b, "model       = %q\n", p.Model)
			}
			if p.ModelsURL != "" {
				fmt.Fprintf(&b, "models_url  = %q\n", p.ModelsURL)
			}
			renderProviderIdentity(&b, p.APIKeyEnv, p.DisplayName)
			renderProviderHidden(&b, p.Hidden)
			if p.PresetID != "" {
				fmt.Fprintf(&b, "preset_id   = %q\n", p.PresetID)
			}
			if p.PresetVersion > 0 {
				fmt.Fprintf(&b, "preset_version = %d\n", p.PresetVersion)
			}
			if len(p.Headers) > 0 {
				fmt.Fprintf(&b, "headers     = %s\n", renderStringMap(p.Headers))
			}
			if len(p.ExtraBody) > 0 {
				fmt.Fprintf(&b, "extra_body  = %s\n", renderAnyMap(p.ExtraBody))
			}
			if p.AuthHeader {
				b.WriteString("auth_header = true\n")
			}
			if p.ResponsesMode != "" {
				fmt.Fprintf(&b, "responses_mode = %q\n", p.ResponsesMode)
			}
			if p.ResponsesStateful != nil {
				fmt.Fprintf(&b, "responses_stateful = %t\n", *p.ResponsesStateful)
			}
			if p.BalanceURL != "" {
				fmt.Fprintf(&b, "balance_url = %q\n", p.BalanceURL)
			}
			if p.ContextWindow > 0 {
				fmt.Fprintf(&b, "context_window = %d\n", p.ContextWindow)
			}
			if p.MaxOutputTokens != 0 {
				fmt.Fprintf(&b, "max_output_tokens = %d\n", p.MaxOutputTokens)
			}
			if p.Price != nil {
				fmt.Fprintf(&b, "price       = %s\n", renderPricingInline(p.Price))
			}
			if len(p.Prices) > 0 {
				fmt.Fprintf(&b, "prices      = %s\n", renderPricingMap(p.Prices))
			}
			if cur := strings.TrimSpace(p.BillingCurrency); cur != "" {
				fmt.Fprintf(&b, "billing_currency = %q\n", billing.NormalizeCurrency(cur))
			}
			if mode := strings.TrimSpace(p.BillingMode); mode != "" && mode != "payg" {
				fmt.Fprintf(&b, "billing_mode = %q\n", mode)
			}
			if p.Thinking != "" {
				fmt.Fprintf(&b, "thinking    = %q\n", p.Thinking)
			}
			if p.Effort != "" {
				fmt.Fprintf(&b, "effort      = %q\n", p.Effort)
			}
			if p.Vision {
				b.WriteString("vision      = true\n")
			}
			if p.VisionModels != nil {
				fmt.Fprintf(&b, "vision_models = %s\n", renderStringArray(p.VisionModels))
			}
			if len(p.HighSpeedModels) > 0 {
				fmt.Fprintf(&b, "high_speed_models = %s\n", renderStringArray(p.HighSpeedModels))
			}
			if p.VisionDetail != "" {
				fmt.Fprintf(&b, "vision_detail = %q\n", p.VisionDetail)
			}
			if p.WebSearch != nil {
				fmt.Fprintf(&b, "web_search  = %t\n", *p.WebSearch)
			}
			if p.ReasoningProtocol != "" {
				fmt.Fprintf(&b, "reasoning_protocol = %q\n", p.ReasoningProtocol)
			}
			if len(p.SupportedEfforts) > 0 {
				fmt.Fprintf(&b, "supported_efforts = %s\n", renderStringArray(p.SupportedEfforts))
			}
			if p.DefaultEffort != "" {
				fmt.Fprintf(&b, "default_effort    = %q\n", p.DefaultEffort)
			}
			if len(p.ModelOverrides) > 0 {
				fmt.Fprintf(&b, "model_overrides   = %s\n", renderModelOverrides(p.ModelOverrides))
			}
			if p.NoProxy {
				b.WriteString("no_proxy    = true\n")
			}
			b.WriteString("\n")
		}
	}

	// [tools]
	if len(c.Tools.Enabled) > 0 ||
		(c.Tools.BashTimeoutSeconds != nil && *c.Tools.BashTimeoutSeconds != 0) ||
		(c.Tools.MCPStartupTimeoutSeconds != nil && *c.Tools.MCPStartupTimeoutSeconds > 0) ||
		(c.Tools.MCPCallTimeoutSeconds != nil && *c.Tools.MCPCallTimeoutSeconds > 0) {
		b.WriteString("[tools]\n")
		if len(c.Tools.Enabled) > 0 {
			fmt.Fprintf(&b, "enabled = %s\n", renderStringArray(c.Tools.Enabled))
		}
		if c.Tools.BashTimeoutSeconds != nil && *c.Tools.BashTimeoutSeconds != 0 {
			fmt.Fprintf(&b, "bash_timeout_seconds = %d\n", *c.Tools.BashTimeoutSeconds)
		}
		if c.Tools.MCPStartupTimeoutSeconds != nil && *c.Tools.MCPStartupTimeoutSeconds > 0 {
			fmt.Fprintf(&b, "mcp_startup_timeout_seconds = %d\n", *c.Tools.MCPStartupTimeoutSeconds)
		}
		if c.Tools.MCPCallTimeoutSeconds != nil && *c.Tools.MCPCallTimeoutSeconds > 0 {
			fmt.Fprintf(&b, "mcp_call_timeout_seconds = %d\n", *c.Tools.MCPCallTimeoutSeconds)
		}
		b.WriteString("\n")
	}

	// [tools.background_jobs]
	if c.Tools.BackgroundJobs != d.Tools.BackgroundJobs {
		// 任务553: per-key emission — the old shape gated the whole section on
		// StalledWarningSeconds, which would silently drop an explicitly-set
		// wake key when stalled_warning_seconds stayed at its default. The
		// header is written once, before any key line.
		bg := c.Tools.BackgroundJobs
		var lines []string
		if bg.StalledWarningSeconds != nil && *bg.StalledWarningSeconds > 0 {
			lines = append(lines, fmt.Sprintf("stalled_warning_seconds = %d\n", *bg.StalledWarningSeconds))
		}
		if bg.WakeIdleSession != nil && *bg.WakeIdleSession {
			lines = append(lines, "wake_idle_session = true\n")
		}
		if bg.WakeMaxTurnsPerWindow != nil && *bg.WakeMaxTurnsPerWindow > 0 {
			lines = append(lines, fmt.Sprintf("wake_max_turns_per_window = %d\n", *bg.WakeMaxTurnsPerWindow))
		}
		if bg.WakeWindowSeconds != nil && *bg.WakeWindowSeconds > 0 {
			lines = append(lines, fmt.Sprintf("wake_window_seconds = %d\n", *bg.WakeWindowSeconds))
		}
		if bg.WakeThrottleSeconds != nil && *bg.WakeThrottleSeconds > 0 {
			lines = append(lines, fmt.Sprintf("wake_throttle_seconds = %d\n", *bg.WakeThrottleSeconds))
		}
		if len(lines) > 0 {
			b.WriteString("[tools.background_jobs]\n")
			for _, line := range lines {
				b.WriteString(line)
			}
			b.WriteString("\n")
		}
	}

	// [tools.shell]
	if !reflect.DeepEqual(c.Tools.Shell, d.Tools.Shell) {
		b.WriteString("[tools.shell]\n")
		if c.Tools.Shell.Prefer != d.Tools.Shell.Prefer {
			fmt.Fprintf(&b, "prefer = %q\n", c.Tools.Shell.Prefer)
		}
		if c.Tools.Shell.Path != d.Tools.Shell.Path {
			fmt.Fprintf(&b, "path = %q\n", c.Tools.Shell.Path)
		}
		b.WriteString("\n")
	}

	// [lsp]
	if !reflect.DeepEqual(c.LSP, d.LSP) {
		renderLSPConfig(&b, c.LSP)
	}

	// [skills]
	if !reflect.DeepEqual(c.Skills, d.Skills) || len(c.explicitProjectSkillKeys) > 0 {
		b.WriteString("[skills]\n")
		if len(c.Skills.Paths) > 0 || c.keepsProjectSkillKey("paths") {
			fmt.Fprintf(&b, "paths = %s\n", renderStringArray(c.Skills.Paths))
		}
		if len(c.Skills.ExcludedPaths) > 0 || c.keepsProjectSkillKey("excluded_paths") {
			fmt.Fprintf(&b, "excluded_paths = %s\n", renderStringArray(c.Skills.ExcludedPaths))
		}
		if c.Skills.DisableImplicitInvocation || c.keepsProjectSkillKey("disable_implicit_invocation") {
			fmt.Fprintf(&b, "disable_implicit_invocation = %t\n", c.Skills.DisableImplicitInvocation)
		}
		if c.Skills.MaxDepth != 0 || c.keepsProjectSkillKey("max_depth") {
			depth := c.Skills.MaxDepth
			if depth != 0 {
				depth = c.SkillMaxDepth()
			}
			fmt.Fprintf(&b, "max_depth = %d\n", depth)
		}
		if disabled := c.DisabledSkillNames(); len(disabled) > 0 || c.keepsProjectSkillKey("disabled_skills") {
			fmt.Fprintf(&b, "disabled_skills = %s\n\n", renderStringArray(disabled))
		}
	}

	// [permissions]
	if !reflect.DeepEqual(c.Permissions, d.Permissions) {
		b.WriteString("[permissions]\n")
		mode := c.Permissions.Mode
		if mode == "" {
			mode = "ask"
		}
		if mode != "ask" {
			fmt.Fprintf(&b, "mode = %q\n", mode)
		}
		if c.Permissions.AllowDynamicBash {
			b.WriteString("allow_dynamic_bash = true\n")
		}
		if len(c.Permissions.Deny) > 0 {
			fmt.Fprintf(&b, "deny = %s\n", renderStringArray(c.Permissions.Deny))
		}
		if len(c.Permissions.Allow) > 0 {
			fmt.Fprintf(&b, "allow = %s\n", renderStringArray(c.Permissions.Allow))
		}
		if len(c.Permissions.Ask) > 0 {
			fmt.Fprintf(&b, "ask = %s\n", renderStringArray(c.Permissions.Ask))
		}
		b.WriteString("\n")
	}

	// [sandbox]
	if !reflect.DeepEqual(c.Sandbox, d.Sandbox) {
		var sandboxBuf strings.Builder
		if c.Sandbox.WorkspaceRoot != "" {
			fmt.Fprintf(&sandboxBuf, "workspace_root = %q\n", c.Sandbox.WorkspaceRoot)
		}
		if len(c.Sandbox.AllowWrite) > 0 {
			fmt.Fprintf(&sandboxBuf, "allow_write = %s\n", renderStringArray(c.Sandbox.AllowWrite))
		}
		// Only persist a bash mode when its effective value differs from the
		// platform default. On Windows, even explicit "enforce" currently
		// resolves to "off", so project configs should not imply otherwise.
		if strings.TrimSpace(c.Sandbox.Bash) != "" && c.BashMode() != d.BashModeForGOOS(runtimeGOOS) {
			fmt.Fprintf(&sandboxBuf, "bash = %q\n", c.BashMode())
		}
		if c.Sandbox.Network != d.Sandbox.Network {
			fmt.Fprintf(&sandboxBuf, "network = %v\n", c.Sandbox.Network)
		}
		if c.Sandbox.OptimisticWrite != d.Sandbox.OptimisticWrite {
			fmt.Fprintf(&sandboxBuf, "optimistic_write = %v\n", c.Sandbox.OptimisticWrite)
		}
		if sandboxBuf.Len() > 0 {
			b.WriteString("[sandbox]\n")
			b.WriteString(sandboxBuf.String())
			b.WriteString("\n")
		}
	}

	// [statusline]
	if !reflect.DeepEqual(c.Statusline, d.Statusline) {
		b.WriteString("[statusline]\n")
		if c.Statusline.Command != "" {
			fmt.Fprintf(&b, "command = %q\n", c.Statusline.Command)
		}
		b.WriteString("\n")
	}

	// [[plugins]] — always include when set; replaces all existing entries
	for _, pl := range tomlPluginsForScope(c.Plugins, RenderScopeProject) {
		b.WriteString("[[plugins]]\n")
		fmt.Fprintf(&b, "name    = %q\n", pl.Name)
		if pl.Type != "" {
			fmt.Fprintf(&b, "type    = %q\n", pl.Type)
		}
		if pl.Command != "" {
			fmt.Fprintf(&b, "command = %q\n", pl.Command)
		}
		if len(pl.Args) > 0 {
			fmt.Fprintf(&b, "args    = %s\n", renderStringArray(pl.Args))
		}
		if pl.URL != "" {
			fmt.Fprintf(&b, "url     = %q\n", pl.URL)
		}
		if len(pl.Headers) > 0 {
			fmt.Fprintf(&b, "headers = %s\n", renderStringMap(pl.Headers))
		}
		if len(pl.Env) > 0 {
			fmt.Fprintf(&b, "env     = %s\n", renderStringMap(pl.Env))
		}
		if pl.StartupTimeoutSeconds > 0 {
			fmt.Fprintf(&b, "startup_timeout_seconds = %d\n", pl.StartupTimeoutSeconds)
		}
		if pl.CallTimeoutSeconds > 0 {
			b.WriteString("# Per-server MCP call timeout; 0 keeps the global/default cap.\n")
			fmt.Fprintf(&b, "call_timeout_seconds = %d\n", pl.CallTimeoutSeconds)
		}
		if hasPositiveIntMap(pl.ToolTimeoutSeconds) {
			b.WriteString("# Raw MCP tool names with per-tool call timeouts.\n")
			fmt.Fprintf(&b, "tool_timeout_seconds = %s\n", renderIntMap(pl.ToolTimeoutSeconds))
		}
		renderPluginPolicy(&b, pl)
		b.WriteString("\n")
	}

	return b.String()
}

func renderPricingInline(p *provider.Pricing) string {
	if p == nil {
		return "{}"
	}
	return fmt.Sprintf("{ cache_hit = %v, input = %v, output = %v, currency = %q }",
		p.CacheHit, p.Input, p.Output, p.Symbol())
}

func renderPricingMap(prices map[string]*provider.Pricing) string {
	if len(prices) == 0 {
		return "{}"
	}
	keys := make([]string, 0, len(prices))
	for model := range prices {
		if strings.TrimSpace(model) != "" && prices[model] != nil {
			keys = append(keys, model)
		}
	}
	if len(keys) == 0 {
		return "{}"
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("{ ")
	for i, model := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s = %s", strconv.Quote(model), renderPricingInline(prices[model]))
	}
	b.WriteString(" }")
	return b.String()
}

func configVersion(c *Config) int {
	if c != nil && c.ConfigVersion > 0 {
		return c.ConfigVersion
	}
	return Default().ConfigVersion
}

func shouldRenderUI(c, defaults *Config, scope RenderScope) bool {
	if scope != RenderScopeProject {
		return true
	}
	return !reflect.DeepEqual(c.UI, defaults.UI)
}

func shouldRenderNetwork(c, defaults *Config, scope RenderScope) bool {
	if scope != RenderScopeProject {
		return true
	}
	return !reflect.DeepEqual(c.Network, defaults.Network)
}

func shouldRenderEnvironment(c, defaults *Config, scope RenderScope) bool {
	if scope != RenderScopeProject {
		return true
	}
	return !reflect.DeepEqual(c.Environment, defaults.Environment)
}

func renderEnvironmentConfig(b *strings.Builder, cfg EnvironmentConfig) {
	b.WriteString("[environment]\n")
	enabled := true
	if cfg.Enabled != nil {
		enabled = *cfg.Enabled
	}
	fmt.Fprintf(b, "enabled = %v   # inject a stable startup environment summary into the model prompt\noffline = %v   # declare that outbound network access is unavailable; prevents futile retries\n", enabled, cfg.Offline)
	if len(cfg.Tools) == 0 {
		b.WriteString("# [environment.tools]\n")
		b.WriteString("# go = \"/opt/homebrew/bin/go\"   # trusted executable path; workspace-local paths are not auto-executed\n\n")
		return
	}
	b.WriteString("\n[environment.tools]\n")
	names := make([]string, 0, len(cfg.Tools))
	for name := range cfg.Tools {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fmt.Fprintf(b, "%s = %q\n", renderTOMLKeyPart(name), cfg.Tools[name])
	}
	b.WriteString("\n")
}

func shouldRenderProviders(c, defaults *Config, scope RenderScope) bool {
	if scope != RenderScopeProject {
		return true
	}
	return !reflect.DeepEqual(c.Providers, defaults.Providers)
}

func projectScopedConfigForRender(c *Config) *Config {
	if c == nil || len(c.providerSources) == 0 {
		return c
	}
	cp := *c
	cp.Providers = make([]ProviderEntry, 0, len(c.Providers))
	for _, p := range c.Providers {
		if c.providerSources[providerMergeKey(p)] == providerSourceUser {
			continue
		}
		cp.Providers = append(cp.Providers, p)
	}
	cp.Providers = append(cp.Providers, c.shadowedProjectProviders...)
	return &cp
}

func shouldRenderBot(c, defaults *Config, scope RenderScope) bool {
	if scope != RenderScopeProject {
		return true
	}
	return !reflect.DeepEqual(c.Bot, defaults.Bot)
}

func shouldRenderSystemPrompt(c, defaults *Config, scope RenderScope) bool {
	if scope == RenderScopeFull {
		return true
	}
	return strings.TrimSpace(c.Agent.SystemPrompt) != "" && c.Agent.SystemPrompt != defaults.Agent.SystemPrompt
}

func renderLSPConfig(b *strings.Builder, cfg LSPConfig) {
	b.WriteString("[lsp]\n")
	fmt.Fprintf(b, "enabled = %v   # language server tools; servers launch lazily when used\n", cfg.Enabled)
	if len(cfg.Servers) == 0 {
		b.WriteString("# [lsp.servers.go]\n")
		b.WriteString("# command = \"gopls\"\n")
		b.WriteString("# args = []\n")
		b.WriteString("# extensions = [\".go\"]\n\n")
		return
	}
	b.WriteString("\n")

	langs := make([]string, 0, len(cfg.Servers))
	for lang := range cfg.Servers {
		langs = append(langs, lang)
	}
	sort.Strings(langs)
	for _, lang := range langs {
		srv := cfg.Servers[lang]
		fmt.Fprintf(b, "[%s]\n", renderTOMLTablePath("lsp", "servers", lang))
		if srv.Command != "" {
			fmt.Fprintf(b, "command = %q\n", srv.Command)
		}
		if len(srv.Args) > 0 {
			fmt.Fprintf(b, "args = %s\n", renderStringArray(srv.Args))
		}
		if len(srv.Env) > 0 {
			fmt.Fprintf(b, "env = %s\n", renderStringMap(srv.Env))
		}
		if srv.LanguageID != "" {
			fmt.Fprintf(b, "language_id = %q\n", srv.LanguageID)
		}
		if len(srv.Extensions) > 0 {
			fmt.Fprintf(b, "extensions = %s\n", renderStringArray(srv.Extensions))
		}
		if srv.InstallHint != "" {
			fmt.Fprintf(b, "install_hint = %q\n", srv.InstallHint)
		}
		b.WriteString("\n")
	}
}

// renderServeConfig writes the [serve] frontend section plus its bus
// sub-tables ([serve.bus_mcp], [serve.bus_worker]). User/global only: the bus
// roles table carries bearer tokens, so the project scope never renders any of
// it. House style throughout: a set field renders its actual value, a
// field at its zero value renders as a commented example so the key set stays
// visible without inventing config for people who never run `reasonix serve`.
func renderServeConfig(b *strings.Builder, c *Config, scope RenderScope) {
	if scope == RenderScopeProject {
		return
	}
	b.WriteString("[serve]\n")
	if c.Serve.AuthMode != "" {
		fmt.Fprintf(b, "auth_mode = %q   # none (default) | token | password\n", c.Serve.AuthMode)
	} else {
		b.WriteString("# auth_mode = \"token\"   # none (default) | token | password\n")
	}
	if c.Serve.Token != "" {
		fmt.Fprintf(b, "token = %q   # pre-shared token for auth_mode = \"token\"\n", c.Serve.Token)
	} else {
		b.WriteString("# token = \"...\"   # pre-shared token for auth_mode = \"token\"; empty = a random token is generated per startup and printed\n")
	}
	if c.Serve.PasswordHash != "" {
		fmt.Fprintf(b, "password_hash = %q   # bcrypt hash for auth_mode = \"password\"\n", c.Serve.PasswordHash)
	} else {
		b.WriteString("# password_hash = \"...\"   # generate with `reasonix serve --hash-password --password '...'\n")
	}
	if c.Serve.BehindProxy {
		b.WriteString("behind_proxy = true   # trusted reverse proxy in front; X-Forwarded-* headers are honored\n")
	} else {
		b.WriteString("# behind_proxy = false   # set true only behind a trusted reverse proxy\n")
	}
	// 任务701 (Web Remote): web shell dist directory mounted at /web. It is a
	// first-class [serve] key (config.go ServeConfig.WebDist), so render it or
	// a Load→Save cycle silently drops the user's configuration.
	if c.Serve.WebDist != "" {
		fmt.Fprintf(b, "web_dist = %q   # task 701 Web Remote: web shell build directory mounted at /web\n", c.Serve.WebDist)
	} else {
		b.WriteString("# web_dist = \"...\"   # task 701 Web Remote: directory of the web shell build mounted at /web\n")
	}
	// 任务540: GC child session — default off (iron rule 2). Boot-resolved:
	// the flip mounts POST /spawn-child-session and advertises the
	// "child-session" capability to the GrandCouncil client on the next
	// restart.
	if c.Serve.ExperimentalGCChildSession {
		b.WriteString("experimental_gc_child_session = true   # GrandCouncil may spawn a child session derived from the one it is driving; the source session stays resumable\n")
	} else {
		b.WriteString("# experimental_gc_child_session = false   # opt-in; lets the GrandCouncil client spawn a derived child session\n")
	}
	// 任务911: GC manage groups — default off (iron rule 2). Boot-resolved:
	// the flip mounts GET /manage-groups + POST /manage-groups/{create,rename,
	// delete,reorder} and advertises the "manage-groups" capability.
	if c.Serve.ExperimentalGCManageSessions {
		b.WriteString("experimental_gc_manage_sessions = true   # GrandCouncil may manage the project/session group rosters through the gateway\n")
	} else {
		b.WriteString("# experimental_gc_manage_sessions = false   # opt-in; lets the GrandCouncil client manage session/project groups\n")
	}
	b.WriteString("\n")

	b.WriteString("[serve.bus_mcp]\n")
	if c.Serve.BusMCP.Enabled {
		b.WriteString("enabled = true   # mount /mcp and /bus routes for external runtimes (`reasonix bus enroll` sets this)\n")
	} else {
		b.WriteString("# enabled = false   # opt-in; `reasonix bus enroll --role dev` creates and enables this section\n")
	}
	if len(c.Serve.BusMCP.Roles) > 0 {
		fmt.Fprintf(b, "roles = %s   # role name → bearer token (256-bit hex); managed by `reasonix bus enroll`\n", renderStringMap(c.Serve.BusMCP.Roles))
	} else {
		b.WriteString("# roles = { dev = \"64-hex-token\" }   # role → bearer token; keep in sync with the runtime's own config\n")
	}
	if c.Serve.BusMCP.MailDir != "" {
		fmt.Fprintf(b, "mail_dir = %q   # shared collab mailbox override; empty = the default session-chat support directory\n", c.Serve.BusMCP.MailDir)
	} else {
		b.WriteString("# mail_dir = \"\"   # empty = bus mail and collab mail stay one stream\n")
	}
	if c.Serve.BusMCP.HopLimit != 0 {
		fmt.Fprintf(b, "hop_limit = %d   # mail chain ceiling; 0 keeps the default\n", c.Serve.BusMCP.HopLimit)
	} else {
		b.WriteString("# hop_limit = 0   # 0 keeps the default\n")
	}
	if c.Serve.BusMCP.EventTarget != "" {
		fmt.Fprintf(b, "event_target = %q   # contact for hook pushes (POST /bus/events); empty = zcode-heartbeat\n", c.Serve.BusMCP.EventTarget)
	} else {
		b.WriteString("# event_target = \"zcode-heartbeat\"   # contact for hook pushes (POST /bus/events); empty = zcode-heartbeat\n")
	}
	if len(c.Serve.BusMCP.SpawnRoles) > 0 {
		fmt.Fprintf(b, "spawn_roles = %s   # roles allowed to call collab_spawn; empty denies every role\n", renderStringArray(c.Serve.BusMCP.SpawnRoles))
	} else {
		b.WriteString("# spawn_roles = [\"dev\"]   # roles allowed to call collab_spawn; empty denies every role\n")
	}
	if c.Serve.BusMCP.SpawnDailyQuota != 0 {
		fmt.Fprintf(b, "spawn_daily_quota = %d   # collab_spawn calls per role per day; 0 keeps the default (20)\n", c.Serve.BusMCP.SpawnDailyQuota)
	} else {
		b.WriteString("# spawn_daily_quota = 0   # 0 keeps the default (20)\n")
	}
	b.WriteString("\n")

	b.WriteString("[serve.bus_worker]\n")
	if c.Serve.BusWorker.Enabled {
		b.WriteString("enabled = true   # unattended headless execution pool for bus task assignments\n")
	} else {
		b.WriteString("# enabled = false   # opt-in; spawns external processes per bus task\n")
	}
	if c.Serve.BusWorker.Command != "" {
		fmt.Fprintf(b, "command = %q   # agent CLI spawned per task; empty/default = zcode\n", c.Serve.BusWorker.Command)
	} else {
		b.WriteString("# command = \"zcode\"   # agent CLI spawned per task; empty = zcode\n")
	}
	if c.Serve.BusWorker.Mode != "" {
		fmt.Fprintf(b, "mode = %q   # headless permission mode passed to the CLI: build (default) | yolo\n", c.Serve.BusWorker.Mode)
	} else {
		b.WriteString("# mode = \"build\"   # headless permission mode: build (default; unapproved writes refused) | yolo\n")
	}
	if c.Serve.BusWorker.Workspace != "" {
		fmt.Fprintf(b, "workspace = %q   # working directory for spawned runs; empty = serve process cwd\n", c.Serve.BusWorker.Workspace)
	} else {
		b.WriteString("# workspace = \"\"   # empty = the serve process cwd; per-task workspaces ride the assignment mail\n")
	}
	if c.Serve.BusWorker.Concurrency != 0 {
		fmt.Fprintf(b, "concurrency = %d   # parallel runs; 0 keeps the default (2)\n", c.Serve.BusWorker.Concurrency)
	} else {
		b.WriteString("# concurrency = 0   # 0 keeps the default (2)\n")
	}
	if c.Serve.BusWorker.Timeout != "" {
		fmt.Fprintf(b, "timeout = %q   # per-run budget (Go duration); empty keeps the default (30m)\n", c.Serve.BusWorker.Timeout)
	} else {
		b.WriteString("# timeout = \"30m\"   # per-run budget; expiry kills the child process tree and fails the card\n")
	}
	if c.Serve.BusWorker.PollInterval != "" {
		fmt.Fprintf(b, "poll_interval = %q   # mailbox poll cadence; empty keeps the default (5s)\n", c.Serve.BusWorker.PollInterval)
	} else {
		b.WriteString("# poll_interval = \"5s\"   # mailbox poll cadence\n")
	}
	if c.Serve.BusWorker.Contact != "" {
		fmt.Fprintf(b, "contact = %q   # mailbox contact this pool drains; empty = zcode-worker\n", c.Serve.BusWorker.Contact)
	} else {
		b.WriteString("# contact = \"zcode-worker\"   # mailbox contact this pool drains\n")
	}
	if c.Serve.BusWorker.MailDir != "" {
		fmt.Fprintf(b, "mail_dir = %q   # mailbox directory override; empty = default\n", c.Serve.BusWorker.MailDir)
	} else {
		b.WriteString("# mail_dir = \"\"   # empty = the default mailbox directory\n")
	}
	if c.Serve.BusWorker.ResultDir != "" {
		fmt.Fprintf(b, "result_dir = %q   # where result_ref JSON files are written; empty = <mail_dir>/bus-results\n", c.Serve.BusWorker.ResultDir)
	} else {
		b.WriteString("# result_dir = \"\"   # empty = <mail_dir>/bus-results\n")
	}
	b.WriteString("\n")

	// 任务1049: [serve.pool] — timeouts for the lazily spawned per-project
	// serves behind the desktop / `serve --pool` gateway. Zero keeps the
	// pool default, so the absent block behaves exactly like before.
	b.WriteString("[serve.pool]\n")
	if c.Serve.Pool.SpawnTimeoutSeconds != 0 {
		fmt.Fprintf(b, "spawn_timeout_seconds = %d   # base wait ceiling for a cold serve start; 0 keeps the default (120)\n", c.Serve.Pool.SpawnTimeoutSeconds)
	} else {
		b.WriteString("# spawn_timeout_seconds = 120  # base wait ceiling for a cold serve start; 0 keeps the default (120)\n")
	}
	if c.Serve.Pool.IdleTimeoutSeconds != 0 {
		fmt.Fprintf(b, "idle_timeout_seconds = %d   # idle serve reclaim window; 0 keeps the default (900 = 15min)\n", c.Serve.Pool.IdleTimeoutSeconds)
	} else {
		b.WriteString("# idle_timeout_seconds = 900   # idle serve reclaim window; 0 keeps the default (900 = 15min)\n")
	}
	b.WriteString("\n")
}

func renderTOMLKeyPart(key string) string {
	if isBareTOMLKey(key) {
		return key
	}
	return strconv.Quote(key)
}

func renderTOMLTablePath(parts ...string) string {
	rendered := make([]string, 0, len(parts))
	for _, part := range parts {
		rendered = append(rendered, renderTOMLKeyPart(part))
	}
	return strings.Join(rendered, ".")
}

func isBareTOMLKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range key {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// renderStringArray renders a []string as a TOML inline array.
// renderQuickCommandArray writes quick commands as a TOML inline array of inline tables.
// Inline because the keys are few and short, and because an array table would change which
// table the keys that follow it belong to.
func renderQuickCommandArray(entries []QuickCommandEntry) string {
	parts := make([]string, 0, len(entries))
	for _, entry := range entries {
		fields := []string{fmt.Sprintf("title = %q", entry.Title), fmt.Sprintf("text = %q", entry.Text)}
		// Enabled is a pointer: absent means enabled. Only the false case is written, so a
		// config that never touched the switch keeps its original shape on save.
		if entry.Enabled != nil && !*entry.Enabled {
			fields = append(fields, "enabled = false")
		}
		parts = append(parts, "{"+strings.Join(fields, ", ")+"}")
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func renderStringArray(ss []string) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, s := range ss {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%q", s)
	}
	b.WriteByte(']')
	return b.String()
}

// renderStringMap renders a map[string]string as a TOML inline table with keys
// in sorted order so output is deterministic (round-trips cleanly).
func renderStringMap(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("{ ")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%s = %q", renderTOMLKeyPart(k), m[k])
	}
	b.WriteString(" }")
	return b.String()
}

func renderAnyMap(m map[string]any) string {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if strings.TrimSpace(k) == "" {
			continue
		}
		if _, ok := renderAnyValue(v); ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("{ ")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		value, _ := renderAnyValue(m[k])
		fmt.Fprintf(&b, "%s = %s", strconv.Quote(k), value)
	}
	b.WriteString(" }")
	return b.String()
}

func renderAnyValue(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", false
	case string:
		return strconv.Quote(x), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	case int:
		return strconv.Itoa(x), true
	case int8:
		return strconv.FormatInt(int64(x), 10), true
	case int16:
		return strconv.FormatInt(int64(x), 10), true
	case int32:
		return strconv.FormatInt(int64(x), 10), true
	case int64:
		return strconv.FormatInt(x, 10), true
	case uint:
		return strconv.FormatUint(uint64(x), 10), true
	case uint8:
		return strconv.FormatUint(uint64(x), 10), true
	case uint16:
		return strconv.FormatUint(uint64(x), 10), true
	case uint32:
		return strconv.FormatUint(uint64(x), 10), true
	case uint64:
		return strconv.FormatUint(x, 10), true
	case float32:
		return formatFloat(float64(x)), true
	case float64:
		return formatFloat(x), true
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			part, ok := renderAnyValue(item)
			if !ok {
				return "", false
			}
			parts = append(parts, part)
		}
		return "[" + strings.Join(parts, ", ") + "]", true
	case []string:
		return renderStringArray(x), true
	case map[string]any:
		return renderAnyMap(x), true
	case map[string]string:
		return renderStringMap(x), true
	default:
		return "", false
	}
}

func renderModelOverrides(m map[string]ProviderModelOverride) string {
	keys := make([]string, 0, len(m))
	for k, ov := range m {
		if k == "" || modelOverrideEmpty(ov) {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("{ ")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%q = %s", k, renderModelOverride(m[k]))
	}
	b.WriteString(" }")
	return b.String()
}

func renderModelOverride(ov ProviderModelOverride) string {
	var parts []string
	if ov.ReasoningProtocol != "" {
		parts = append(parts, fmt.Sprintf("reasoning_protocol = %q", ov.ReasoningProtocol))
	}
	if len(ov.SupportedEfforts) > 0 {
		parts = append(parts, "supported_efforts = "+renderStringArray(ov.SupportedEfforts))
	}
	if ov.DefaultEffort != "" {
		parts = append(parts, fmt.Sprintf("default_effort = %q", ov.DefaultEffort))
	}
	if ov.Vision != nil {
		parts = append(parts, fmt.Sprintf("vision = %t", *ov.Vision))
	}
	// tl2526: declared output capabilities must survive the config.toml write —
	// an override carrying only 输出=图片 is exactly the generate_image
	// enablement, so dropping it here would break persistence silently.
	if ov.OutputText != nil {
		parts = append(parts, fmt.Sprintf("output_text = %t", *ov.OutputText))
	}
	if ov.OutputImage != nil {
		parts = append(parts, fmt.Sprintf("output_image = %t", *ov.OutputImage))
	}
	if ov.OutputAudio != nil {
		parts = append(parts, fmt.Sprintf("output_audio = %t", *ov.OutputAudio))
	}
	if ov.ContextWindow > 0 {
		parts = append(parts, fmt.Sprintf("context_window = %d", ov.ContextWindow))
	}
	if ov.MaxOutputTokens != 0 {
		parts = append(parts, fmt.Sprintf("max_output_tokens = %d", ov.MaxOutputTokens))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func modelOverrideEmpty(ov ProviderModelOverride) bool {
	return ov.ReasoningProtocol == "" && len(ov.SupportedEfforts) == 0 && ov.DefaultEffort == "" && ov.Vision == nil && ov.Audio == nil && ov.Video == nil && ov.OutputText == nil && ov.OutputImage == nil && ov.OutputAudio == nil && ov.ContextWindow <= 0 && ov.MaxOutputTokens == 0
}

func hasPositiveIntMap(m map[string]int) bool {
	for k, v := range m {
		if strings.TrimSpace(k) != "" && v > 0 {
			return true
		}
	}
	return false
}

// renderIntMap renders a map[string]int as a TOML inline table with positive
// values only, preserving deterministic key order.
func renderIntMap(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if strings.TrimSpace(k) != "" && v > 0 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("{ ")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%q = %d", k, m[k])
	}
	b.WriteString(" }")
	return b.String()
}

func renderBotCredential(cred BotConnectionCredential) string {
	parts := make(map[string]string)
	if cred.AppID != "" {
		parts["app_id"] = cred.AppID
	}
	if cred.AppSecretEnv != "" {
		parts["app_secret_env"] = cred.AppSecretEnv
	}
	if cred.AccountID != "" {
		parts["account_id"] = cred.AccountID
	}
	if cred.TokenEnv != "" {
		parts["token_env"] = cred.TokenEnv
	}
	if len(parts) == 0 {
		return ""
	}
	return renderStringMap(parts)
}

func renderBotAccess(access BotAccessConfig) string {
	hasList := len(access.Users) > 0 || len(access.Groups) > 0 || len(access.Approvers) > 0 || len(access.Admins) > 0
	if !access.Enabled && !access.AllowAll && !access.PairingEnabled && !hasList {
		return ""
	}
	var parts []string
	parts = append(parts, fmt.Sprintf("enabled = %v", access.Enabled))
	parts = append(parts, fmt.Sprintf("allow_all = %v", access.AllowAll))
	parts = append(parts, fmt.Sprintf("pairing_enabled = %v", access.PairingEnabled))
	if len(access.Users) > 0 {
		parts = append(parts, "users = "+renderStringArray(access.Users))
	}
	if len(access.Groups) > 0 {
		parts = append(parts, "groups = "+renderStringArray(access.Groups))
	}
	if len(access.Approvers) > 0 {
		parts = append(parts, "approvers = "+renderStringArray(access.Approvers))
	}
	if len(access.Admins) > 0 {
		parts = append(parts, "admins = "+renderStringArray(access.Admins))
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func renderBotSessionMappings(mappings []BotConnectionSessionMapping) string {
	var b strings.Builder
	b.WriteByte('[')
	for i, mapping := range mappings {
		if i > 0 {
			b.WriteString(", ")
		}
		parts := map[string]string{
			"remote_id":  mapping.RemoteID,
			"session_id": mapping.SessionID,
		}
		if mapping.SessionSource != "" {
			parts["session_source"] = mapping.SessionSource
		}
		if mapping.ChatType != "" {
			parts["chat_type"] = mapping.ChatType
		}
		if mapping.UserID != "" {
			parts["user_id"] = mapping.UserID
		}
		if mapping.ThreadID != "" {
			parts["thread_id"] = mapping.ThreadID
		}
		if mapping.Scope != "" {
			parts["scope"] = mapping.Scope
		}
		if mapping.WorkspaceRoot != "" {
			parts["workspace_root"] = mapping.WorkspaceRoot
		}
		if mapping.UpdatedAt != "" {
			parts["updated_at"] = mapping.UpdatedAt
		}
		b.WriteString(renderStringMap(parts))
	}
	b.WriteByte(']')
	return b.String()
}

func renderBotRoute(b *strings.Builder, route BotRouteConfig) {
	if strings.TrimSpace(route.ConnectionID) != "" {
		fmt.Fprintf(b, "connection_id = %q\n", strings.TrimSpace(route.ConnectionID))
	}
	if strings.TrimSpace(route.Platform) != "" {
		fmt.Fprintf(b, "platform = %q\n", strings.TrimSpace(route.Platform))
	}
	if strings.TrimSpace(route.ChatType) != "" {
		fmt.Fprintf(b, "chat_type = %q\n", strings.TrimSpace(route.ChatType))
	}
	if strings.TrimSpace(route.ChatID) != "" {
		fmt.Fprintf(b, "chat_id = %q\n", strings.TrimSpace(route.ChatID))
	}
	if strings.TrimSpace(route.UserID) != "" {
		fmt.Fprintf(b, "user_id = %q\n", strings.TrimSpace(route.UserID))
	}
	if strings.TrimSpace(route.ThreadID) != "" {
		fmt.Fprintf(b, "thread_id = %q\n", strings.TrimSpace(route.ThreadID))
	}
	if strings.TrimSpace(route.Model) != "" {
		fmt.Fprintf(b, "model = %q\n", strings.TrimSpace(route.Model))
	}
	if strings.TrimSpace(route.ToolApprovalMode) != "" {
		fmt.Fprintf(b, "tool_approval_mode = %q\n", strings.TrimSpace(route.ToolApprovalMode))
	}
	if strings.TrimSpace(route.WorkspaceRoot) != "" {
		fmt.Fprintf(b, "workspace_root = %q\n", strings.TrimSpace(route.WorkspaceRoot))
	}
}

func renderBotDesktopWatcher(b *strings.Builder, watcher BotDesktopWatcherConfig) {
	if strings.TrimSpace(watcher.Platform) != "" {
		fmt.Fprintf(b, "platform = %q\n", strings.TrimSpace(watcher.Platform))
	}
	if strings.TrimSpace(watcher.ConnectionID) != "" {
		fmt.Fprintf(b, "connection_id = %q\n", strings.TrimSpace(watcher.ConnectionID))
	}
	if strings.TrimSpace(watcher.Domain) != "" {
		fmt.Fprintf(b, "domain = %q\n", strings.TrimSpace(watcher.Domain))
	}
	if strings.TrimSpace(watcher.ChatType) != "" {
		fmt.Fprintf(b, "chat_type = %q\n", strings.TrimSpace(watcher.ChatType))
	}
	if strings.TrimSpace(watcher.ChatID) != "" {
		fmt.Fprintf(b, "chat_id = %q\n", strings.TrimSpace(watcher.ChatID))
	}
}

// renderRuleList emits a permission rule list. A populated list renders as an
// active TOML array; an empty one renders as a commented example so `reasonix setup`
// scaffolds discoverable guidance without imposing surprising rules.
func renderRuleList(key string, rules []string, example string) string {
	if len(rules) == 0 {
		return fmt.Sprintf("# %s = %s\n", key, example)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s = [", key)
	for i, r := range rules {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "%q", r)
	}
	b.WriteString("]\n")
	return b.String()
}

// formatFloat ensures a float renders with a decimal point so TOML types it as a
// float, not an integer (e.g. 0 -> "0.0").
func formatFloat(f float64) string {
	s := strconv.FormatFloat(f, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}
