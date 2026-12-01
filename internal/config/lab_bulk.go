package config

import (
	"fmt"
	"strings"
)

// 任务 1006 — 实验室批量开关：范围×行为两轴（用户 2026-10-19 设计）。
//
// 范围三档（无「全部」档——未稳定项不进批量，仅可单项手动）：
//   - stable      = 仅稳定档（tl 1037 后集合从 labFeatureTiers 派生，恒非空）
//   - recommended = 稳定 + 推荐
//   - optional    = 稳定 + 推荐 + 可选
// 行为两轴：on / off。
//
// 护栏（与 tl 1005 矩阵联动）：
//   ① 批量关含稳定档时带警示 —— 计划暴露 StableInScope，前端在确认前警示
//      （与单点关闭口径一致）；
//   ② 开发者模式关时批量关自动跳过稳定档并提示 —— 计划把稳定档从 Targets
//      移入 SkippedStable（开发者模式占位：1005 落地后接真值）。
//
// 批量只写「有布尔主开关且有既有 setter」的特性；三态键 / 需前置门控 /
// 需危险确认的特性不进批量，逐项列入 Skipped（原因码），由单项手动设置——
// 防止批量绕过 fullAccess 危险确认门（task 257）或 autopilot 的 yolo 前置。

// LabBulkScope 范围档（字符串值即前端传参，写错 = 0 目标 + 错误返回）。
type LabBulkScope string

const (
	LabBulkScopeStable      LabBulkScope = "stable"
	LabBulkScopeRecommended LabBulkScope = "recommended"
	LabBulkScopeOptional    LabBulkScope = "optional"
)

// LabBulkSkipReason 不进批量的原因码（前端按码映射文案）。
const (
	LabBulkSkipDangerGate   = "danger_gate"     // 需单项危险确认（fullAccess，task 257）
	LabBulkSkipPrecondition = "precondition"    // 有前置条件门（autopilot 需 yolo 审批模式）
	LabBulkSkipNotBool      = "not_bool_switch" // 主开关非布尔（三态/模式键），批量盲写会破坏语义
	LabBulkSkipNoSetter     = "no_bulk_setter"  // 未登记批量写入器（参数卡/家族键/纯展示行），需单项设置
	// 稳定档不在所选范围（tier=stable 不落 recommended/optional 的 tier 分支）。
	// tl 1037：此前走静默 continue，特性既不在 Targets 也不在任何 Skipped ⇒
	// 「范围内却看不到该项」；补记录后弹窗按码给文案，不再无声消失。
	LabBulkSkipStableScope = "stable_out_of_scope"
	// 开发者模式关 + 批量关 → 稳定档自动跳过（护栏②），记入 Skipped 使
	// skipCount 汇总含它（与 SkippedStable 并列，前端两处各司其职）。
	LabBulkSkipDevMode = "dev_mode_off"
)

// LabStableFeatureIDs —— 稳定档集合，**从 labFeatureTiers 派生**（tl 1037）。
//
// 1005 批1 把 autopilot / sessionCollab / fullAccess / runtimeReuse 升到
// LabTierStable 后，档位声明的唯一权威就是 labFeatureTiers；这里若再手写
// 一份集合就是双源（1037 缺陷根因：占位空 map 从未接线 ⇒ stable/recommended
// 范围恒不含稳定档，四项批量不可达且被静默 continue 吞掉）。派生后声明与
// 批量可达性同源，新条目升 stable 档自动进集合；一致性由
// TestLabStableFeatureIDsMatchesTierRegistry 守卫断言。
func LabStableFeatureIDs() map[string]bool {
	stable := make(map[string]bool, 4)
	for _, f := range labFeatureTiers {
		if f.tier == LabTierStable {
			stable[f.id] = true
		}
	}
	return stable
}

// LabDeveloperModeOn —— 开发者模式占位（tl 1005「允许关闭稳定能力」单项
// toggle 落地后改读该配置键；当前恒 false = 护栏②默认生效）。
func (c *Config) LabDeveloperModeOn() bool {
	return false
}

// LabBulkPlan 批量计划（纯计算，不写配置）。
type LabBulkPlan struct {
	Scope         LabBulkScope
	On            bool
	Targets       []string      // 实际要写的特性 id（布尔主开关，档位在范围内）
	StableInScope []string      // 目标中的稳定档 id（护栏①警示依据；dev-mode 跳过前）
	SkippedStable []string      // 护栏②：开发者模式关 + 批量关 → 自动跳过的稳定档 id
	Skipped       []LabBulkSkip // 范围内但不进批量的特性（逐项给原因码）
}

// LabBulkSkip 不进批量的单项记录。
type LabBulkSkip struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// labBulkSetters 批量写注册表：特性 id → 布尔主开关写入器。
//
// 只登记「主开关是纯布尔、单次写入无副作用、setter 语义与单项 toggle 完全
// 一致」的特性。家族子键（ask-timeout / nudge / perf_monitor 等）一律不动
// ——批量只翻主开关，细粒度选项保持用户现值。新增实验项入批量 = 加一行
// （前提：主开关布尔且无门控）。
var labBulkSetters = map[string]func(*Config, bool) error{
	// ── automation ──
	// tl1741："sessionCollab" 随撤开关出表（键退役，功能常开，无批量面）。
	// tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：subagentPolicy 自
	// unstable 升 optional 后进入批量范围——布尔主开关，有现成 setter，随批量面。
	"subagentPolicy": func(c *Config, on bool) error { return c.SetExperimentalSubagentPolicy(on) },
	// optimistic_parallel：master = sandbox.optimistic_write。桌面单项 toggle
	// 会尝试 rebuild；批量走 config-only（重启选项兜底），字段直写。
	"optimisticParallel": func(c *Config, on bool) error { c.Sandbox.OptimisticWrite = on; return nil },
	// ── efficiency ──
	"budgetControl":      func(c *Config, on bool) error { return c.SetExperimentalContextBudget(on) },
	"compressOpt":        func(c *Config, on bool) error { return c.SetExperimentalProactiveCompact(on) },
	"quickCommands":      func(c *Config, on bool) error { return c.SetExperimentalQuickCommands(on) },
	"highSpeedModel":     func(c *Config, on bool) error { return c.SetExperimentalHighSpeedModel(on) },
	"compactionParallel": func(c *Config, on bool) error { return c.SetExperimentalCompactionParallel(on) },
	"traceAsState":       func(c *Config, on bool) error { return c.SetExperimentalTraceAsState(on) },
	"compactModel":       func(c *Config, on bool) error { return c.SetExperimentalCompactModel(on) },
	// tl1397: ranges 小段增量压缩（未稳定档，默认关）。
	"rangesCompact": func(c *Config, on bool) error { return c.SetExperimentalRangesCompact(on) },
	// tl1899: 轮末本地切割 live compact（未稳定档，默认关）。
	"liveCompact": func(c *Config, on bool) error { return c.SetExperimentalLiveCompact(on) },
	// tl1691: 零摘要折叠道（未稳定档，默认关）。
	"zeroSummaryCompact": func(c *Config, on bool) error { return c.SetExperimentalZeroSummaryCompact(on) },
	// tl1691: recall 回读工具注册（boot 门控，默认关）。
	"recallTool":            func(c *Config, on bool) error { return c.SetExperimentalRecallTool(on) },
	"outputStyle":           func(c *Config, on bool) error { return c.SetExperimentalOutputStyleUI(on) },
	"cacheTuning":           func(c *Config, on bool) error { return c.SetExperimentalCacheTuning(on) },
	"sessionCollabAutoFold": func(c *Config, on bool) error { return c.SetExperimentalSessionCollabAutoFold(on) },
	// tl1817: 朗读 MiMo TTS 传输层（interactionPresentation 卡成员行）。
	"mimoTts": func(c *Config, on bool) error { return c.SetExperimentalMimoTts(on) },
	// ── ui ──
	"trajectoryView":      func(c *Config, on bool) error { return c.SetExperimentalTrajectoryView(on) },
	"tabCompress":         func(c *Config, on bool) error { return c.SetExperimentalTabCompress(on) },
	"todoSidebar":         func(c *Config, on bool) error { return c.SetExperimentalTodoSidebar(on) },
	"promptHistoryPicker": func(c *Config, on bool) error { return c.SetExperimentalPromptHistoryPicker(on) },
	"restartUpdate":       func(c *Config, on bool) error { return c.SetExperimentalRestartUpdate(on) },
	"sessionWall":         func(c *Config, on bool) error { return c.SetExperimentalSessionWall(on) },
	"subagentPanel":       func(c *Config, on bool) error { return c.SetExperimentalSubagentPanel(on) },
	"subagentDetail":      func(c *Config, on bool) error { return c.SetExperimentalSubagentDetail(on) },
	"completionSummary":   func(c *Config, on bool) error { return c.SetExperimentalCompletionSummary(on) },
	"autoLoadOlder":       func(c *Config, on bool) error { return c.SetExperimentalAutoLoadOlder(on) },
	"splitView":           func(c *Config, on bool) error { return c.SetExperimentalSplitView(on) },
	"draftPersistence":    func(c *Config, on bool) error { return c.SetExperimentalComposerDraft(on) },
	"selectionActions":    func(c *Config, on bool) error { c.Agent.ExperimentalSelectionActions = on; return nil },
	"questionSearch":      func(c *Config, on bool) error { return c.SetExperimentalQuestionSearch(on) },
	"feedback":            func(c *Config, on bool) error { return c.SetExperimentalFeedback(on) },
	"sidebarHoverLeft":    func(c *Config, on bool) error { return c.SetExperimentalSidebarHoverLeft(on) },
	"sidebarHoverRight":   func(c *Config, on bool) error { return c.SetExperimentalSidebarHoverRight(on) },
	"approvalSelect":      func(c *Config, on bool) error { return c.SetExperimentalApprovalSelect(on) },
	"tableWrap":           func(c *Config, on bool) error { return c.SetExperimentalTableWrap(on) },
	"sendTargetSelect":    func(c *Config, on bool) error { return c.SetExperimentalSendTargetSelect(on) },
	// tl 1165：流式滚动平滑跟随（默认关；纯布尔展示开关，无护栏/前置，随批量面）。
	"smoothScrollFollow": func(c *Config, on bool) error { return c.SetExperimentalSmoothScrollFollow(on) },
	"draftRewrite":       func(c *Config, on bool) error { return c.SetExperimentalDraftRewrite(on) },
	// tl1265：editResend（tl1544 入表时漏登记，本轮随批量卫生门禁补齐）——
	// 布尔主开关有现成 setter，随批量面（预存红修复）。
	"editResend": func(c *Config, on bool) error { return c.SetExperimentalEditResend(on) },
	// tl1718：composer 工具组默认折叠（推荐档；布尔主开关，纯前端门），
	// 随批量面。
	"composerToolsFold": func(c *Config, on bool) error { return c.SetExperimentalComposerToolsFold(on) },
	// tl1835：goalMode 激活确认弹窗（可选档；纯布尔开关，无护栏/前置，保存
	// 即生效免重启，随批量面）。tl1855 随件收口预存红：tl1835 入表窗口漏登
	// 记批量面（TestLabBulkSettersRegistryHygiene 门禁，基点 a70a178928 实红）。
	"goalBudgetConfirm": func(c *Config, on bool) error { return c.SetGoalBudgetConfirm(on) },
	// tl1855：startupSplash 批量条目随撤开关退役（遮罩恒显，件①）。
	// 任务 1056：网络重试预算分级（[network.retry_budget] 总开关；family 子键
	// （max_retries/dial_timeout_seconds 等）不进批量——批量只翻 enabled，
	// 细粒度旋钮保持用户现值）。
	"networkRetryBudget": func(c *Config, on bool) error {
		b := c.Network.RetryBudget
		b.Enabled = on
		return c.SetNetworkRetryBudget(b)
	},
	// ── observability ──
	"monitoring":  func(c *Config, on bool) error { return c.SetExperimentalSessionMonitor(on) },
	"subagentTps": func(c *Config, on bool) error { return c.SetExperimentalSubagentTps(on) },
	// ── automation（自动化族；tl1453：dream 随 experimental_dream 实验退役出批量面）──
	"decisionPatterns": func(c *Config, on bool) error { return c.SetExperimentalDecisionPatterns(on) },
	// tl1772：决策模式注入分层（可选档，默认关=原全量注入逐字节一致）。注入
	// 面每次提交现读 config（无 boot 快照依赖），批量翻档对下一条 autopilot
	// 消息即生效，无护栏冲突。
	"decisionPatternsLayered": func(c *Config, on bool) error { return c.SetExperimentalDecisionPatternsLayered(on) },
	// 任务 1070：Standard 流续跑总闸（默认关；见 render.go lab 表注释）。
	"standardContinuation": func(c *Config, on bool) error { return c.SetStandardContinuation(on) },
	// tl 1105：中断自动续轮（默认关；outcome_unknown 中断→一次宿主续轮）。
	"interruptedAutoResume": func(c *Config, on bool) error { return c.SetInterruptedAutoResume(on) },
	// tl1816：safetyCostControl 总开关注销出批量面（setter 随总开关退役）——
	// 「安全 / 成本控制」批量面由三子开关成员行承载（722 细粒度口径）。
	"stalledIntentNudge": func(c *Config, on bool) error { return c.SetStalledIntentNudge(on) },
	// ── memory-context（记忆/上下文）──
	// tl-1193b：pinned 常驻层索引化（未稳定档，默认关）。批量开=允许 plan E
	// 的索引行形态+按需召回随重启生效——关态逐字节一致（铁律 2），写入面
	// 预算/召回不变式随态切换自洽，批量面无护栏冲突（重启生效类开关同
	// capabilityGroups 口径）。
	"pinnedIndex": func(c *Config, on bool) error { return c.SetExperimentalPinnedIndex(on) },
	// tl1733：记忆注入瘦身（提效组，可选档，默认关）。批量开=应急旁路生效
	// （背景索引停注仅留 pinned）——按需层不受影响，裁剪面不落 IndexFrom 本
	// 体，随重启生效（pinnedIndex 同款批量面口径）。
	"memoryIndexSlim": func(c *Config, on bool) error { return c.SetMemoryIndexSlim(on) },
	// ── infra / storage ──
	// tl1741："runtimeReuse" 随撤开关出表（键退役，复用池常开，无批量面）。
	"orphanHandling":      func(c *Config, on bool) error { return c.SetExperimentalOrphanHandling(on) },
	"heartbeatBackground": func(c *Config, on bool) error { return c.SetExperimentalHeartbeatBackground(on) },
	// tl1265 第2轮（2026-11-13 拍板 dec-73872eee136e22de）：localServer 自
	// unstable 升 optional 后进入批量范围——布尔主开关，有现成 setter，随批量面。
	"localServer": func(c *Config, on bool) error { return c.SetExperimentalLocalServer(on) },
	// tl-1174：冷会话转录 zstd 归档（可选档，默认关）。批量开=允许空闲 sweep
	// 开始压冷会话——无损可逆（解压即逐字节还原）且 sweep 每 pass 限流，随
	// 批量面无护栏冲突。
	"jsonlZstd": func(c *Config, on bool) error { return c.SetExperimentalJsonlZstd(on) },
	// tl1787 续作：pre-repair 分叉的后台元信息拼接（未稳定档，默认关）。
	// 批量开=events idle sweep 开始登记拼接档案袋——纯元信息写（投影零改
	// 动）且每 pass 限流+幂等闸，随批量面无护栏冲突。
	"prepairAutosplice": func(c *Config, on bool) error { return c.SetExperimentalPrepairAutosplice(on) },
	// ── tool-opt ──
	"toolOptimizations":   func(c *Config, on bool) error { return c.SetExperimentalToolOptimizations(on) },
	"editEvidenceRelaxed": func(c *Config, on bool) error { return c.SetExperimentalEditEvidenceRelaxed(on) },
	"multiEditInjection":  func(c *Config, on bool) error { return c.SetExperimentalMultiEditInjection(on) },
	"capabilityGroups":    func(c *Config, on bool) error { return c.SetExperimentalCapabilityGroups(on) },
	// tl-1218：multi_edit 三条增强（可选档，默认关，重启生效）——普通布尔
	// 主开关，批量面无护栏冲突。
	"multiEditErrorDetail":    func(c *Config, on bool) error { return c.SetExperimentalMultiEditErrorDetail(on) },
	"multiEditEvidenceNarrow": func(c *Config, on bool) error { return c.SetExperimentalMultiEditEvidenceNarrow(on) },
	"multiEditSkipFailed":     func(c *Config, on bool) error { return c.SetExperimentalMultiEditSkipFailed(on) },
}

// labBulkExcluded 范围内但明确不进批量的特性：id → 原因码。
//
//   - fullAccess：单项开关带一次性危险确认（task 257「写入不再逐项批准」），
//     批量开若绕过该门等于静默放开全量写权限——护栏级回归，必须单项手动；
//   - messageMerge：主开关是三态键 collab_inbox_merge（off|same_sender|all），
//     「开」没有唯一布尔语义；
//   - eventsRotation：主开关是三态键 events_auto_rotation（off|manual|…）；
//   - tabModeTint（tl1487 二组① 自 unstable 升可选后进入批量范围）：主开关
//     是模式键 tab_permission_indicator（badge|off|background），「开」没有
//     唯一布尔语义，批量盲写会破坏语义（messageMerge/eventsRotation 同款）。
//   - tl1487 四组：opencodeGoUsage 排除条目随键退役移除（Go 渲染表无条目，
//     前端转 feOnly 展示行，无批量面）。
//   - tl1741：autopilot / collabHub / sessionStorage 排除条目随撤开关移除
//     （键退役或档位行撤出实验室 UI，无批量面）。
//   - tl1816：safetyCostControl 总开关退役（setter 随之撤销，卡片唯一控制
//     面=722 三细粒度子开关）——排除条目登记退役原因（批面无总闸可翻）。
//   - tl1901：cdpDebugPort 开关恢复（归位「本地服务」页，不进实验室）——本机
//     loopback 调试端口具备本地攻击面且非普遍需求，必须默认关并单项手动开启，
//     绝不可被实验室批量开（stable/recommended/optional 档）静默打开。
var labBulkExcluded = map[string]string{
	"fullAccess":        LabBulkSkipDangerGate,
	"cdpDebugPort":      LabBulkSkipDangerGate,
	"tabModeTint":       LabBulkSkipNotBool,
	"messageMerge":      LabBulkSkipNotBool,
	"eventsRotation":    LabBulkSkipNotBool,
	"safetyCostControl": LabBulkSkipNoSetter,
}

// ParseLabBulkScope 校验范围串（未知值报错，前端传参 typo 不静默落空集）。
func ParseLabBulkScope(s string) (LabBulkScope, error) {
	switch LabBulkScope(strings.TrimSpace(s)) {
	case LabBulkScopeStable:
		return LabBulkScopeStable, nil
	case LabBulkScopeRecommended:
		return LabBulkScopeRecommended, nil
	case LabBulkScopeOptional:
		return LabBulkScopeOptional, nil
	default:
		return "", fmt.Errorf("unknown lab bulk scope %q (want stable | recommended | optional)", s)
	}
}

// labBulkScopeHas 判定 (id, tier) 是否落入范围档。
func labBulkScopeHas(scope LabBulkScope, id string, tier LabTier, stableIDs map[string]bool) bool {
	isStable := stableIDs[id]
	switch scope {
	case LabBulkScopeStable:
		return isStable
	case LabBulkScopeRecommended:
		return isStable || tier == LabTierRecommended
	case LabBulkScopeOptional:
		return isStable || tier == LabTierRecommended || tier == LabTierOptional
	default:
		return false
	}
}

// PlanLabBulk 纯计划：范围×行为 → 目标集 + 护栏输出。不写配置。
//
// 稳定档集合与开发者模式都经参数注入（LabStableFeatureIDs 从档位表派生 /
// LabDeveloperModeOn 占位恒 false），测试可用注入集合验证护栏。
// 任何不进 Targets 的特性都必须落在 Skipped / SkippedStable 之一并带原因
// —— tl 1037：杜绝「静默 continue」（范围判定不命中时原先无任何记录）。
func PlanLabBulk(scope LabBulkScope, on bool, stableIDs map[string]bool, devModeOn bool) LabBulkPlan {
	plan := LabBulkPlan{Scope: scope, On: on}
	for _, f := range labFeatureTiers {
		if !labBulkScopeHas(scope, f.id, f.tier, stableIDs) {
			// 范围外的推荐/可选项不进本范围是正常语义（不记）；但稳定档项
			// 在 stableIDs 里却未命中范围，只可能是「所选范围不含稳定档」
			// （stableIDs 注入与 scope 档位不一致的调用面）——记录并给原因，
			// 保证「选了范围却看不到该项」必定有提示。
			if stableIDs[f.id] {
				plan.Skipped = append(plan.Skipped, LabBulkSkip{ID: f.id, Reason: LabBulkSkipStableScope})
			}
			continue
		}
		if reason, excluded := labBulkExcluded[f.id]; excluded {
			plan.Skipped = append(plan.Skipped, LabBulkSkip{ID: f.id, Reason: reason})
			continue
		}
		if _, bulkable := labBulkSetters[f.id]; !bulkable {
			// 无批量写入器登记 = 参数卡 / 家族复合键 / 纯展示行 —— 需单项设置。
			plan.Skipped = append(plan.Skipped, LabBulkSkip{ID: f.id, Reason: LabBulkSkipNoSetter})
			continue
		}
		if stableIDs[f.id] {
			plan.StableInScope = append(plan.StableInScope, f.id)
			// 护栏②：开发者模式关 + 批量关 → 稳定档自动跳过并提示。
			if !on && !devModeOn {
				plan.SkippedStable = append(plan.SkippedStable, f.id)
				plan.Skipped = append(plan.Skipped, LabBulkSkip{ID: f.id, Reason: LabBulkSkipDevMode})
				continue
			}
		}
		plan.Targets = append(plan.Targets, f.id)
	}
	return plan
}

// ApplyLabBulk 执行批量写：单次 mutate 事务内逐目标调用其布尔 setter
// （与单项 toggle 完全同一写入路径，语义零漂移）。返回计划 + 已写 id 列表；
// 单个 setter 报错不中断其余目标，错误合并返回（配置在 SaveTo 前均为内存态，
// 失败目标仅缺写，不产生半写键）。
func (c *Config) ApplyLabBulk(scope LabBulkScope, on bool) (LabBulkPlan, []string, error) {
	plan := PlanLabBulk(scope, on, LabStableFeatureIDs(), c.LabDeveloperModeOn())
	var applied []string
	var errs []string
	for _, id := range plan.Targets {
		if err := labBulkSetters[id](c, on); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", id, err))
			continue
		}
		applied = append(applied, id)
	}
	if len(errs) > 0 {
		return plan, applied, fmt.Errorf("lab bulk partial failure: %s", strings.Join(errs, "; "))
	}
	return plan, applied, nil
}
