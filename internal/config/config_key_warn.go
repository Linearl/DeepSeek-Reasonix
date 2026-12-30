package config

import (
	"log/slog"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"
)

// deprecatedConfigKeys lists dotted TOML keys that once existed in config.toml
// but are retired: they either no longer decode (removed from the struct) or
// decode only so old files keep loading and are normalized away afterwards
// (see normalizeRetiredAutoPlan and the other legacy normalizers). Each entry
// maps the key to a short hint about where the behavior went.
//
// The list is sensing only: warnUnknownConfigKeys surfaces these keys at warn
// level so a leftover is visible instead of silently ignored. Loading never
// blocks and never rewrites a file because of it.
var deprecatedConfigKeys = map[string]string{
	"agent.auto_plan":              "automatic plan mode was removed; planning now starts explicitly (e.g. Shift+Tab)",
	"agent.auto_plan_classifier":   "the automatic plan classifier was removed together with auto_plan",
	"agent.max_steps":              "retired step limits; the adaptive progress policy replaced them",
	"agent.planner_max_steps":      "retired step limits; the adaptive progress policy replaced them",
	"agent.soft_compact_ratio":     "retired multi-threshold compaction key; agent.compact_ratio is the single knob",
	"agent.tool_result_snip_ratio": "retired multi-threshold compaction key; agent.compact_ratio is the single knob",
	"agent.compact_force_ratio":    "retired multi-threshold compaction key; agent.compact_ratio is the single knob",
	// tl1995（20261204）：会话回放缓存三键随 dag 命名清理改名 dag_graph_cache_*
	// → session_graph_cache_*（语义不变）；旧键按退役键惯例承接：加载不阻断、
	// 值回落默认，应用下一次保存配置即写出新键。
	"agent.dag_graph_cache_capacity":     "renamed key (tl1995): use agent.session_graph_cache_capacity (same semantics, same range)",
	"agent.dag_graph_cache_max_mb":       "renamed key (tl1995): use agent.session_graph_cache_max_mb (same semantics, same default)",
	"agent.dag_graph_cache_entry_max_mb": "renamed key (tl1995): use agent.session_graph_cache_entry_max_mb (same semantics, clamped to the total cap)",
	"agent.cold_resume_prune":            "retired key; stale tool results are no longer elided through a config switch",
	"agent.context_editing":              "retired key; native tool clearing is no longer an auto path",
	// tl1487 四组：OpenCode Go 用量「不提供开关、始终打开」——用量查询不再
	// 有门，本键退役（agent 段 task-163 键）。
	"agent.experimental_opencode_go_usage": "retired key (tl1487): the OpenCode Go usage query is now always on — the switch was removed",
	// tl1487 七组③：路径规则（task-134）整卡移除——过时技术，生产沿用
	// confine + allow_write + 写入审批；机制存档 docs/archive/。
	"desktop.experimental_path_rules": "retired key (tl1487): the task-134 path-scope rules card was removed (never wired; confine + allow_write + approval unchanged)",
	// tl1741 实验室瘦身（用户 20261121 三拍）→ tl1901（用户 20261130 四拍）：
	// 其余 7 项稳定功能维持撤开关常开（非写死 true：false 分支与 config 读取项
	// 一并清）；cdpDebugPort 因有本机攻击面且非普遍需求，由 tl1901 恢复开关
	// （默认关、归位「本地服务」页），不再列入 deprecated 清单；
	// fullAccess 保留（外部目录访问控制有真实需求，手写 false 仍生效）；
	// session_storage 是 916 特例：键保留（宽容往返防替升级用户做降级决定），
	// 只撤实验室 UI 行，不在此登记。
	"desktop.autopilot":                   "retired key (tl1741): new desktop sessions always default to autopilot (requires autopilot_max_runtime); per-session autopilot state is unaffected",
	"agent.experimental_session_collab":   "retired key (tl1741): multi-session collaboration is now always on — the switch was removed",
	"desktop.experimental_session_collab": "retired key (tl1741): [desktop] mirror of the collaboration switch; the [agent] key retired with it",
	// tl2493：「本地服务」入口常显，入口可见性开关退役（键消亡）。旧值不写
	// 任何真实开关——网关/ACP/CDP 各有独立键，与本键从无读写关系。
	"desktop.experimental_local_server": "retired key (tl2493): the Settings → Local services page is now always shown — the visibility switch was removed (gateway/ACP/CDP keep their own real switches)",
	// tl2594（宪法 D13 判据一）：「表格按栏宽换行」开关退役，对话表格恒换行，键消亡。
	// 存量手写键（true/false 皆然）由本清单承接：WARN 不阻断，旧值不写任何真实开关，
	// fixed-key-set 渲染下次保存清行。
	"desktop.experimental_table_wrap": "retired key (tl2594): transcript tables now always wrap to the pane width — the switch was removed (the old true/false value is ignored)",
	// tl2595（宪法 D13 退役）：「运行中编辑重发」实验退役，回合运行中编辑入口
	// 恒为拒绝现状，键消亡。存量手写键（true/false 皆然）由本清单承接：WARN
	// 不阻断，旧值不写任何真实开关，fixed-key-set 渲染下次保存清行。
	"agent.experimental_edit_resend": "retired key (tl2595): editing a historical user message while a turn is running now always stays refused — the experiment switch was removed (the old true/false value is ignored)",
	// tl2179（实验室开关转正批）：能力组披露+session_hub 聚合三件常开，键消亡。
	"agent.experimental_capability_groups":    "retired key (tl2179): capability-group disclosure + session_hub aggregation are always on and the nine collab tools are hub-fronted — the switch was removed",
	"desktop.experimental_collab_hub":         "retired key (tl1741): the collaboration-hub entry is now always shown — the switch was removed",
	"desktop.experimental_workflow_panel":     "retired key (tl1741): the workflow panel is now always available — the switch was removed",
	"desktop.experimental_workflow_templates": "retired key (tl1741): workflow templates are now always available — the switch was removed",
	"agent.experimental_runtime_reuse":        "retired key (tl1741): the runtime assembly reuse pool is now always on — the switch was removed",
	"desktop.experimental_runtime_reuse":      "retired key (tl1741): [desktop] mirror of the runtime-reuse switch; the [agent] key retired with it",
	// tl1796 r2（装机实测打回）：一期 opt-in 键随撤开关退役——composer 模式条
	// autopilot 档恒显（用户口径「任何时候都应该出现」），存量手写键
	// （true/false 皆然）由本清单承接：WARN 可见不阻断，fixed-key-set 渲染
	// 下次保存清行。
	"desktop.experimental_autopilot_composer": "retired key (tl1796 r2): the composer mode bar always offers the autopilot tier — the opt-in switch was removed",
	// tl1855（用户 20261127 实验室清理令件①）：启动遮罩开关退役——遮罩恒显。
	"desktop.experimental_startup_splash": "retired key (tl1855): the DSH-style startup splash is now always shown — the switch was removed",
	// tl2041 实验开关清理批（3 真死键）：task-244 B9 legacy 键双侧删（task 551
	// 已移除 gate，读入不渲染无消费面）+ task-677 群聊入口 legacy 键（collabHub
	// 改名退役 task856）。加载不阻断，fixed-key-set 渲染下次保存清行。
	"agent.experimental_model_capability_filter":   "retired key (tl2041): the task-244 B9 gate was removed (task 551) and the key had no consumer — the line is inert and vanishes on the next save",
	"desktop.experimental_model_capability_filter": "retired key (tl2041): [desktop] mirror of the task-244 B9 legacy key; both struct fields are gone",
	"desktop.experimental_collab_group_view":       "retired key (tl2041): the task-677 group-chat entry switch was retired by the collabHub rename (task 856); the hub entry is always shown",
	// tl2041 B 段（墓碑窗口已过批）：6 个 decode-only 墓碑字段自 struct 退役
	// （tl1453/tl1933/tl1954/tl2002/tl1816 退役均数周以上，保存掉行机制已
	// 验证）。加载不阻断、值不再承接；行为面去向见各 hint。
	"agent.experimental_dream":               "retired key (tl1453): the dream/distill memory-curation tools were removed — scheduled tasks serve the periodic-reflection goal; the line is inert and vanishes on the next save",
	"desktop.experimental_dream":             "retired key (tl1453): [desktop] mirror of the dream/distill switch; both struct fields are gone",
	"agent.experimental_subagent_policy":     "retired key (tl1933): the three-tier delegation policy was removed — delegation guidance lives in the Task tool description and concurrency/budget guardrails are separate knobs",
	"agent.experimental_compact_model":       "retired key (tl2002): compaction dispatches by request shape — set agent.compact_model (冷压缩模型) for the miss/cold-batch destination",
	"agent.experimental_live_compact":        "retired key (tl1954): the turn-end local live-compact lane was removed; plain compaction covers the same goal",
	"agent.experimental_safety_cost_control": "retired key (tl1816/tl2041): the master switch is gone — set safety_idle_terminate / safety_loop_streak_note / safety_event_wait_recheck individually (absent reads off)",
	// tl2041 C 段：[desktop] 旧拼写镜像随写实序列收尾退役（task-473 折算运行
	// 数周）；语义开关=[agent] trace_as_state，设置面板照常读写新键。
	"desktop.experimental_trace_as_state": "retired key (tl2041): the [desktop] mirror spelling is gone — use [agent] trace_as_state (the task-473 fold already migrated the value)",
	// tl2053 B1（用户图4「移除子代理页，相当于常开」）：子代理三键随实验室页
	// 整页移除退役——任务面板/详情视图/进度吞吐恒开（详情视图删保底形态分支
	// 只留增强形态；吞吐读数恒显），旧配置值忽略（加载不阻断，fixed-key-set
	// 渲染下次保存清行）。
	"desktop.experimental_subagent_panel":  "retired key (tl2053 B1): the subagent panel is now always on — the switch was removed (the dock tab visibility still follows the sidebar tab wall)",
	"desktop.experimental_subagent_detail": "retired key (tl2053 B1): the subagent detail view is now always on (row click opens the read-only detail view) — the switch was removed",
	"desktop.experimental_subagent_tps":    "retired key (tl2053 B1): sub-agent tok/s readouts are now always shown — the switch was removed",
	// tl2053 B2（用户图6「所有选项常开」）：输入与选区两键随实验室页整页移除
	// 退役——草稿恒持久化落盘（存储异常自动降级纯内存的保底保留）、划选悬浮
	// 卡恒开；旧配置值忽略（加载不阻断，保存清行）。
	"agent.experimental_composer_draft":    "retired key (tl2053 B2): composer drafts are now always persisted across restarts — the switch was removed (storage failures still degrade to memory-only drafts)",
	"agent.experimental_selection_actions": "retired key (tl2053 B2): the selection quick-actions floating card is now always shown — the switch was removed",
	// tl2053 B3（用户图7「相当于常开」）：会话图墙键随撤开关退役——图墙恒开
	// （命令面板「跳转会话」入口常在，这个特性开着对不适用它的用户也无困扰）；
	// 旧配置值忽略（加载不阻断，保存清行）。
	"desktop.experimental_session_wall": "retired key (tl2053 B3): the session graph wall is now always on (the command-palette jump entries are permanent) — the switch was removed",
	// tl2279（实验室开关转正批）：events 老化 lane（tl2059）随 idle sweep tick
	// 恒开——达判据（>30d 未活跃 ∧ events 超 auto cap）自动走 zstd 归档原语，
	// 两级开关（观察档 scan/动作档 archive）随转正删键。护栏原样保留：归档
	// 白名单保护位（tl1885）、每 tick 归档动作上限、busy/地板/park 让位、
	// 归档动作打点。存量手写键（true/false 皆然）由本清单承接：WARN 可见
	// 不阻断，fixed-key-set 渲染下次保存清行。
	"experimental_events_aging_scan":    "retired key (tl2279): the events aging lane now auto-archives stale over-cap sessions under auto rotation with a cap — the two-stage switches were removed",
	"experimental_events_aging_archive": "retired key (tl2279): the aging archive action is now automatic under the same gate (whitelist guard + per-pass budget kept) — the switch was removed",
	// tl2462（2026-12-24 拍板「保持常开、清分支」）：两开关及 limit 旋钮退役，
	// 存量手写键 WARN 可见不阻断。
	"agent.stalled_intent_nudge":       "retired key (tl2462): the stalled-intent repair is now always on via the same-Run continuation gate — the switch was removed",
	"agent.standard_continuation":      "retired key (tl2462): the Standard-flow same-Run continuation gate is now always on — the switch was removed (dedicated ExplicitFlow runs unaffected)",
	"agent.stalled_intent_nudge_limit": "retired key (tl2462): the per-run nudge bound is fixed at the built-in default (1) — the configurable knob was removed",
}

// unknownKeyWarned and deprecatedKeyWarned track which unrecognized / retired
// keys this process has already warned about, so a long-lived desktop process
// re-loading the same config file thousands of times (settings reads,
// heartbeat ticks, session rebuilds) emits one line per key instead of one
// line per load.
//
// History:
//   - tl 1113 deduplicated unknown keys (209,197 of 403,038 lines in 25 rotated
//     desktop logs) while keeping per-load WARNs for deprecated keys.
//   - tl 2213 extended the same process-level per-key dedupe to deprecated keys
//     (and closed the latent double-emit where a struct-removed deprecated key
//     fired once via meta.IsDefined and a second time via meta.Undecoded) after
//     tl2200 observed ~21k deprecated-key lines per rolling log file consuming
//     a 4MB window in half a day.
var (
	unknownKeyWarned    sync.Map // key string -> struct{}
	deprecatedKeyWarned sync.Map // key string -> struct{}
)

// resetUnknownKeyWarnDedupeForTest clears the process-level dedupe for both
// unknown and deprecated keys so tests can assert first-report and repeat-load
// behaviour independently.
func resetUnknownKeyWarnDedupeForTest() {
	unknownKeyWarned.Clear()
	deprecatedKeyWarned.Clear()
}

// warnDeprecatedConfigKeyOnce emits the deprecated-key WARN at most once per
// key per process without changing its level, message, or fields.
func warnDeprecatedConfigKeyOnce(path, key, hint string) {
	if _, loaded := deprecatedKeyWarned.LoadOrStore(key, struct{}{}); loaded {
		return
	}
	slog.Warn("config: deprecated key ignored (no longer read)", "path", path, "key", key, "hint", hint)
}

// warnUnknownConfigKeys reports retired and unrecognized keys found in one
// config TOML file at warn level. It is diagnostic only: it never fails the
// load and never mutates the file, so a misspelled key, a leftover from an
// older release, or a key newly added upstream becomes visible without any
// behavioral change for configs that only use known keys.
func warnUnknownConfigKeys(meta toml.MetaData, path string) {
	if len(meta.Keys()) == 0 {
		return
	}
	deprecatedSeen := make(map[string]bool, len(deprecatedConfigKeys))
	for _, key := range slices.Sorted(maps.Keys(deprecatedConfigKeys)) {
		if !meta.IsDefined(strings.Split(key, ".")...) {
			continue
		}
		deprecatedSeen[key] = true
		warnDeprecatedConfigKeyOnce(path, key, deprecatedConfigKeys[key])
	}
	reportedUnknown := make(map[string]bool)
	for _, key := range meta.Undecoded() {
		name := key.String()
		if reportedUnknown[name] {
			continue
		}
		reportedUnknown[name] = true
		if hint, ok := deprecatedConfigKeys[name]; ok {
			if !deprecatedSeen[name] {
				warnDeprecatedConfigKeyOnce(path, name, hint)
			}
			continue
		}
		if _, loaded := unknownKeyWarned.LoadOrStore(name, struct{}{}); loaded {
			continue
		}
		slog.Warn("config: unknown key ignored (typo, leftover, or key added by a newer version?)", "path", path, "key", name)
	}
}
