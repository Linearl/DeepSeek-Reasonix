package config

import (
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// TestRenderTOMLRoundTripsLabSwitches pins the 81/123 lost-save rule for the
// whole lab surface (task 561): every experimental switch the settings page
// can write must survive RenderTOML → decode. A key missing from the render
// table is silently dropped on the next save — the renderer writes a fixed
// key set, so an unlisted key flips straight back to its default. The lab
// grouping/merging (task 561 M1-M8) is entry-level only and never changes
// these keys, so this test must stay green across UI regroupings.
func TestRenderTOMLRoundTripsLabSwitches(t *testing.T) {
	orig := Default()

	// automation（自动化）
	orig.Agent.ExperimentalFullAccess = true // fullAccess (M8 standalone)
	orig.Sandbox.OptimisticWrite = true      // optimisticParallel (M8 standalone)
	// tl1453：experimental_dream 随 dream/distill 实验退役，不再入往返面。
	// tl1816：experimental_safety_cost_control 总开关键退役出渲染面（渲染表
	// 不再输出该行；字段 decode-only 供一次性迁移），三子开关承载状态——
	// 往返面只钉子开关（真值各半）+ legacy 三键（迁移后读 false）。
	// 任务 722：细粒度子开关显式覆盖往返（true/false 各半，nil 键不落盘）。
	orig.Agent.SafetyIdleTerminate = boolPtr(true)
	orig.Agent.SafetyLoopStreakNote = boolPtr(false)
	orig.Agent.SafetyEventWaitRecheck = boolPtr(true)
	// tl1933：experimental_subagent_policy 随子代理三档整体退役，不再入往返面。

	// memory-context（记忆/上下文）
	// tl1193b：pinned 常驻层索引化（未稳定档）。memory-context 组第 1 项——
	// 本断言缺席 ⇒ 渲染表漏键 ⇒ 下一次设置保存把开关静默翻回默认（81/123 教训）。
	orig.Agent.ExperimentalPinnedIndex = true // pinnedIndex

	// efficiency（提效）
	orig.Agent.ExperimentalCompactionParallel = boolPtr(true) // M3 (*bool, nil means on)
	orig.Agent.ExperimentalContextBudget = boolPtr(true)      // M3
	orig.Agent.ExperimentalResearchBudget = boolPtr(true)     // M3
	orig.Agent.ExperimentalProactiveCompact = true            // M3
	orig.Agent.ExperimentalColdCacheCompact = true            // M3
	orig.Agent.ExperimentalCurateContext = true               // tl1378（curate 细粒度档）
	orig.Agent.ExperimentalReviewHint = true                  // tl1378（review hint 提示层）
	orig.Desktop.ExperimentalCacheTuning = true               // M3
	orig.Agent.ExperimentalHighSpeedModel = true              // M2
	orig.Agent.CollabInboxMerge = "same_sender"               // messageMerge light half 1
	orig.Agent.CollabGuidanceMerge = true                     // messageMerge light half 2
	orig.Desktop.ExperimentalQuickCommands = true             // quickCommands
	orig.Agent.TraceAsState = true                            // traceAsState ([agent] authoritative; task-60 field has no Experimental prefix)
	orig.Desktop.ExperimentalOutputStyleUI = true             // outputStyle
	orig.Desktop.ExperimentalMimoTts = true                   // mimoTts (tl1817: read-aloud MiMo TTS transport)
	orig.Desktop.ExperimentalImageGen = true                  // imageGen (tl2473: generate_image registration gate)
	orig.Desktop.ExperimentalTTS = true                       // tts (tl2528: generate_speech registration gate)

	// ui（界面）
	orig.Desktop.ExperimentalTabCompress = true         // tabCompress
	orig.Desktop.ExperimentalTodoSidebar = true         // todoSidebar
	orig.Desktop.ExperimentalPromptHistoryPicker = true // promptHistoryPicker
	// tl2053 B1：subagentPanel/subagentDetail fixture 行随页移除退役（字段已删）。
	// 任务 826：左右边栏 hover 展开（默认关，两键独立）。
	orig.Desktop.ExperimentalSidebarHoverLeft = true  // sidebarHoverLeft
	orig.Desktop.ExperimentalSidebarHoverRight = true // sidebarHoverRight
	// 任务 940：composer 权限选择器形态二选一（默认关=按钮组）。
	orig.Desktop.ExperimentalApprovalSelect = true // approvalSelect
	// 任务 959 ①：对话表格按栏宽自动换行（默认关=宽表横滚不变）。
	orig.Desktop.ExperimentalTableWrap = true // tableWrap
	// 任务 959 ②：发送目标选择器形态（默认关=三按钮组）。
	orig.Desktop.ExperimentalSendTargetSelect = true // sendTargetSelect
	// tl 1165：流式滚动平滑跟随（默认关=瞬移定位不变）。
	orig.Desktop.ExperimentalSmoothScrollFollow = true // smoothScrollFollow
	// tl1855：startupSplash 随撤开关退役（遮罩恒显），测试行同步移除。
	// 任务 686：工作流可视化面板（默认关）。
	orig.Desktop.ExperimentalCompletionSummary = boolPtr(true) // completionSummary (*bool, nil means on)
	orig.Agent.ExperimentalAutoLoadOlder = true                // autoLoadOlder ([agent] authoritative after task 473)
	orig.Desktop.ExperimentalSplitView = true                  // splitView
	orig.Desktop.ExperimentalQuestionSearch = boolPtr(true)    // questionSearch (*bool, nil means on)
	// tl1487 四组：opencodeGoUsage fixture 行随键退役移除。
	orig.Desktop.ExperimentalRestartUpdate = true // M6
	orig.Desktop.ExperimentalFeedback = true      // M6

	// observability（可观测性）/ dev-debug（开发调试）
	orig.Desktop.ExperimentalSessionMonitor = true // monitoring (M8 standalone, member 1)
	orig.Agent.ExperimentalPerfMonitor = true      // monitoring (M8 standalone, member 2)
	orig.Agent.ExperimentalPerfMonitor = true      // monitoring ([agent] authoritative after task 473)
	// tl1787 续作：pre-repair 分叉后台元信息拼接开关（未稳定档）——登记面
	// 无条件渲染往返（fixed-key-set rule）。
	orig.Agent.ExperimentalPrepairAutosplice = true // prepairAutosplice
	// tl1746 撤开关常开（1870）：panel 开关往返面随字段退役；tasklist_db_path
	// 为家族子键（条件渲染：非空才落盘，fixture 给非空值验证往返面）。
	orig.Desktop.TasklistDBPath = "D:/tmp/tasklist.db" // tasklistPanel family key
	orig.Desktop.ExperimentalCDPDebugPort = true       // M5 (tl1901 restored)
	orig.Desktop.CDPDebugPort = 18234                  // tl2061 family sub-key (fixed loopback port)

	// storage（存储）
	orig.SessionStorage = "dual_write_read_v4" // M7 (sessionStorage)
	orig.EventsAutoRotation = "auto"           // M7 (eventsRotation)
	// 任务 846：数据目录向导入口（unstable）。
	orig.Desktop.ExperimentalHomePointer = true // homePointer
	// tl-1174：冷会话转录 zstd 归档（可选档）。storage 组第 4 项——本断言
	// 缺席 ⇒ 渲染表漏键 ⇒ 下一次设置保存把开关静默翻回默认（81/123 教训）。
	orig.Desktop.ExperimentalJsonlZstd = true // jsonlZstd

	// infra（基础设施；785 退役 S1 常驻底座开关条目）
	orig.Desktop.ExperimentalACPListen = true // acpListen (task 790)
	orig.Desktop.ACPListenPort = 8791         // acpListen family key
	// tl1487 七组③：pathRules fixture 行随键退役移除。
	orig.Agent.ExperimentalOrphanHandling = true // orphanHandling
	// (localServer absent: tl2493 retired the entry-visibility switch.)
	// (modelCapabilityFilter absent: tl2041 retired both struct fields — task 551
	// removed the gate, the key never rendered, deprecated warn carries leftovers.)

	rendered := RenderTOML(orig)

	// Render-table presence: every lab key must be physically emitted (the
	// fixed-key-set rule). Conditional blocks (autopilot, optimistic_write)
	// must light up because the fields above are set.
	for _, key := range []string{
		// (autopilot absent: tl1741 retired the switch from the render face.)
		"optimistic_write = true",
		"session_storage = \"dual_write_read_v4\"",
		"events_auto_rotation = \"auto\"",
		// 任务 846：数据目录入口键无条件渲染（fixed-key-set rule）。
		"experimental_home_pointer = true",
		// tl-1174：冷压缩开关键无条件渲染（fixed-key-set rule）。
		"experimental_jsonl_zstd = true",
		"collab_inbox_merge = \"same_sender\"",
		"collab_guidance_merge = true",
		"trace_as_state = true",
		"experimental_restart_update = true",
		"experimental_session_monitor = true",
		"experimental_split_view = true",
		// tl1746 撤开关常开（1870）：面板开关键随字段退役不再渲染（存量键
		// deprecated 承接）；路径家族子键条件渲染，fixture 非空值须原样往返。
		"tasklist_db_path = \"D:/tmp/tasklist.db\"",
		"experimental_feedback = true",
		"experimental_todo_sidebar = true",
		// tl2053 B1：subagent_panel/detail 期望行随字段退役移除（保存掉行）。
		"experimental_prompt_history_picker = true",
		// tl2053 B3：session_wall 期望行随字段退役移除（图墙恒开，保存掉行）。
		"experimental_tab_compress = true",
		// 任务 826：左右边栏 hover 展开两键无条件渲染（fixed-key-set rule）。
		"experimental_sidebar_hover_left = true",
		"experimental_sidebar_hover_right = true",
		// 任务 940：composer 权限选择器形态键无条件渲染（fixed-key-set rule）。
		"experimental_approval_select = true",
		// 任务 959 ①：表格换行键无条件渲染（fixed-key-set rule）。
		"experimental_table_wrap = true",
		// 任务 959 ②：发送目标形态键无条件渲染（fixed-key-set rule）。
		"experimental_send_target_select = true",
		// tl 1165：流式滚动平滑跟随键无条件渲染（fixed-key-set rule）。
		"experimental_smooth_scroll_follow = true",
		// tl1855：startup_splash 键随撤开关退役（遮罩恒显），期望行同步移除。
		// 任务 686：工作流可视化面板键无条件渲染（fixed-key-set rule）。
		// (workflow_panel/templates absent: tl1741 retired the switches.)
		"experimental_question_search = true",
		// tl1787 续作：pre-repair 自愈拼接开关键无条件渲染（fixed-key-set）。
		"experimental_prepair_autosplice = true",
		// tl2053 B1：subagent_tps 期望行随字段退役移除（读数恒显，保存掉行）。
		"experimental_completion_summary = true",
		"experimental_quick_commands = true",
		"experimental_cdp_debug_port = true",
		"cdp_debug_port = 18234", // tl2061 family sub-key renders unconditionally (fixed-key-set)
		"experimental_output_style_ui = true",
		// tl1817：朗读 MiMo TTS 传输层键无条件渲染（fixed-key-set rule）。
		"experimental_mimo_tts = true",
		// tl2473：生图工具注册门键无条件渲染（fixed-key-set rule）。
		"experimental_image_gen = true",
		// tl2528：语音合成工具注册门键无条件渲染（fixed-key-set rule）。
		"experimental_tts = true",
		"experimental_acp_listen = true",
		"acp_listen_port = 8791",
		// tl1487 七组③：experimental_path_rules 键随整卡移除退役，渲染表
		// 不再输出（fixed-key-set 集合随键收缩）。tl2493：experimental_local_server
		// 渲染行随入口常显退役，期望行同步移除（保存掉行）。
		"experimental_cache_tuning = true",
		"trace_as_state = true", // task 473: [agent] spelling (renamed from experimental_trace_as_state)
		// (session_collab absent: tl1741 retired the key from the render face.)
		"experimental_auto_load_older = true",
		"experimental_perf_monitor = true",
		// (tl1816: experimental_safety_cost_control retired from the render face —
		// the three sub-switches below carry the state.)
		// 任务 722：子开关条件渲染——非 nil 才落盘，true/false 逐键往返。
		"safety_idle_terminate = true",
		"safety_loop_streak_note = false",
		"safety_event_wait_recheck = true",
		// 任务 517：legacy B1/B2/B3 键保持渲染（迁移后读 false），旧配置往返面不缩。
		"experimental_autonomous_idle_terminate = false",
		"experimental_loop_streak_note = false",
		"experimental_event_wait_recheck = false",
		"experimental_orphan_handling = true",
		// (task 551: experimental_model_capability_filter retired from the render
		// face — accepted on read, never rendered; see render_coverage_test.)
		// (runtime_reuse absent: tl1741 retired the key from the render face.)
		"experimental_full_access = true",
		// (experimental_subagent_policy absent: tl1933 retired the key from the render face.)
		// tl1193b：pinned 索引化开关键无条件渲染（fixed-key-set rule）。
		"experimental_pinned_index = true",
		"experimental_compaction_parallel = true",
		"experimental_context_budget = true",
		"experimental_research_budget = true",
		"experimental_high_speed_model = true",
		"experimental_proactive_compact = true",
		"experimental_cold_cache_compact = true",
		// tl1378：curate 细粒度档（效率组 contextGovernance 卡附属行）。
		"experimental_curate_context = true",
		// tl1378：review hint 提示层（同卡附属行，只提示不代劳）。
		"experimental_review_hint = true",
		// tl2053 B2：composer_draft 期望行随字段退役移除（保存掉行）。
		// tl2053 B2：selection_actions 期望行随字段退役移除（保存掉行）。
		// tl1487 四组：experimental_opencode_go_usage 键随「不提供开关、始终
		// 打开」退役，渲染表不再输出（fixed-key-set 集合随键收缩）。
	} {
		if !strings.Contains(rendered, key) {
			t.Errorf("render table lost %q — a settings save would silently drop it (81/123 lesson)\n---\n%s", key, rendered)
		}
	}

	var got Config
	if _, err := toml.Decode(rendered, &got); err != nil {
		t.Fatalf("rendered TOML does not parse: %v\n---\n%s", err, rendered)
	}

	// Round-trip: each switch reads back with the value we stored.
	if !got.Sandbox.OptimisticWrite {
		t.Error("sandbox.optimistic_write did not round-trip")
	}
	if SessionStorageMode(&got) != "dual_write_read_v4" {
		t.Errorf("session_storage = %q, want dual_write_read_v4", SessionStorageMode(&got))
	}
	if EventsAutoRotationMode(&got) != "auto" {
		t.Errorf("events_auto_rotation = %q, want auto", EventsAutoRotationMode(&got))
	}
	// 任务 846 + tl-1174：storage 组后两键往返。
	if !got.Desktop.ExperimentalHomePointer {
		t.Error("desktop.experimental_home_pointer did not round-trip")
	}
	if !got.Desktop.ExperimentalJsonlZstd {
		t.Error("desktop.experimental_jsonl_zstd did not round-trip")
	}
	if NormalizeCollabInboxMerge(got.Agent.CollabInboxMerge) != "same_sender" {
		t.Errorf("collab_inbox_merge = %q, want same_sender", got.Agent.CollabInboxMerge)
	}
	if !got.Agent.CollabGuidanceMerge {
		t.Error("collab_guidance_merge did not round-trip")
	}
	if !got.Agent.TraceAsState {
		t.Error("trace_as_state (agent, post-473 single key) did not round-trip")
	}
	for name, ok := range map[string]bool{
		"agent.experimental_pinned_index": got.Agent.ExperimentalPinnedIndex, // tl1193b：memory-context 组往返
		// tl1787 续作：pre-repair 自愈拼接开关往返。
		"agent.experimental_prepair_autosplice": got.Agent.ExperimentalPrepairAutosplice,
		// tl1746 撤开关常开（1870）：panel 开关往返面随字段退役——路径家族
		// 子键 tasklist_db_path 往返仍在下方（路径配置非开关）。
		"agent.experimental_full_access": got.Agent.ExperimentalFullAccess,
		// tl1816：总开关键退役——往返面改钉三子开关显式值。
		"agent.safety_idle_terminate":           got.Agent.SafetyIdleTerminate != nil && *got.Agent.SafetyIdleTerminate,
		"agent.safety_loop_streak_note":         got.Agent.SafetyLoopStreakNote != nil && !*got.Agent.SafetyLoopStreakNote,
		"agent.safety_event_wait_recheck":       got.Agent.SafetyEventWaitRecheck != nil && *got.Agent.SafetyEventWaitRecheck,
		"agent.experimental_proactive_compact":  got.Agent.ExperimentalProactiveCompact,
		"agent.experimental_cold_cache_compact": got.Agent.ExperimentalColdCacheCompact,
		"agent.experimental_high_speed_model":   got.Agent.ExperimentalHighSpeedModel,
		// tl2053 B2：composer_draft/selection_actions 往返行随字段退役移除。
		"agent.experimental_orphan_handling":         got.Agent.ExperimentalOrphanHandling,
		"desktop.experimental_cache_tuning":          got.Desktop.ExperimentalCacheTuning,
		"desktop.experimental_quick_commands":        got.Desktop.ExperimentalQuickCommands,
		"desktop.experimental_output_style_ui":       got.Desktop.ExperimentalOutputStyleUI,
		// tl2473：生图工具注册门往返。
		"desktop.experimental_image_gen":             got.Desktop.ExperimentalImageGen,
		// tl2528：语音合成工具注册门往返。
		"desktop.experimental_tts":                   got.Desktop.ExperimentalTTS,
		"desktop.experimental_tab_compress":          got.Desktop.ExperimentalTabCompress,
		"desktop.experimental_todo_sidebar":          got.Desktop.ExperimentalTodoSidebar,
		"desktop.experimental_prompt_history_picker": got.Desktop.ExperimentalPromptHistoryPicker,
		// tl2053 B3：session_wall 往返行随字段退役移除。
		// tl2053 B1：subagent_panel/detail 往返行随字段退役移除。
		// 任务 826：左右边栏 hover 展开两键往返。
		"desktop.experimental_sidebar_hover_left":  got.Desktop.ExperimentalSidebarHoverLeft,
		"desktop.experimental_sidebar_hover_right": got.Desktop.ExperimentalSidebarHoverRight,
		// 任务 940：composer 权限选择器形态键往返。
		"desktop.experimental_approval_select": got.Desktop.ExperimentalApprovalSelect,
		// tl 1165：流式滚动平滑跟随键往返。
		"desktop.experimental_smooth_scroll_follow": got.Desktop.ExperimentalSmoothScrollFollow,
		// (retired from render — task 473 single-key fold.)
		"desktop.experimental_split_view":      got.Desktop.ExperimentalSplitView,
		"desktop.experimental_session_monitor": got.Desktop.ExperimentalSessionMonitor,
		"agent.experimental_perf_monitor":      got.Agent.ExperimentalPerfMonitor,
		// (retired from render — task 473 single-key fold.)
		"desktop.experimental_restart_update": got.Desktop.ExperimentalRestartUpdate,
		"desktop.experimental_feedback":       got.Desktop.ExperimentalFeedback,
		"desktop.experimental_cdp_debug_port": got.Desktop.ExperimentalCDPDebugPort,
		// (the task-377 noise-gate key retired from render — tl2054 removed the
		// gate; 847 fixes ①/③ stand on their own.)
		"desktop.experimental_acp_listen": got.Desktop.ExperimentalACPListen,
		// (desktop.experimental_local_server retired from render — tl2493: the
		// Local services page is always shown, the visibility switch is gone.)
		// (desktop.experimental_model_capability_filter retired from render — task 551.)
	} {
		if !ok {
			t.Errorf("%s did not round-trip through the render table (81/123 lesson)", name)
		}
	}
	// Nil-means-on switches: the pointer must come back set to true.
	for name, ptr := range map[string]*bool{
		"agent.experimental_compaction_parallel":  got.Agent.ExperimentalCompactionParallel,
		"agent.experimental_context_budget":       got.Agent.ExperimentalContextBudget,
		"agent.experimental_research_budget":      got.Agent.ExperimentalResearchBudget,
		"desktop.experimental_question_search":    got.Desktop.ExperimentalQuestionSearch,
		"desktop.experimental_completion_summary": got.Desktop.ExperimentalCompletionSummary,
	} {
		if ptr == nil || !*ptr {
			t.Errorf("%s did not round-trip (nil or false)", name)
		}
	}
	// Helper agreement: the nil-means-on readers must see "on".
	if !got.CompactionParallelEnabled() || !got.ContextBudgetEnabled() || !got.ResearchBudgetEnabled() {
		t.Error("nil-means-on helpers disagree with the round-tripped pointers")
	}
	// tl2053 B1：DesktopSubagentTpsEnabled 助手随字段退役删除，判定随之收缩。
	if !got.DesktopQuestionSearchEnabled() || !got.DesktopCompletionSummaryEnabled() {
		t.Error("desktop nil-means-on helpers disagree with the round-tripped pointers")
	}
	// tl1746：路径家族子键往返（条件渲染的字符串键）。
	if got.Desktop.TasklistDBPath != "D:/tmp/tasklist.db" {
		t.Errorf("desktop.tasklist_db_path did not round-trip: %q", got.Desktop.TasklistDBPath)
	}
	// tl2061：CDP 端口偏好家族子键往返（cdpDebugPort 卡 dev-debug 域，
	// acp_listen_port 同形态；0=随机 1-65535=固定）。
	if got.Desktop.CDPDebugPort != 18234 {
		t.Errorf("desktop.cdp_debug_port did not round-trip: %d", got.Desktop.CDPDebugPort)
	}
}
