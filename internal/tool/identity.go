package tool

// Host tool identities are shared with runtime Name methods. Recognition does not
// imply registration or permission in a particular session.
const (
	HostAgent           = "agent"
	HostAsk             = "ask"
	HostCompleteSubtask = "complete_subtask"
	HostDocs            = "docs"
	HostExplore         = "explore"
	HostFleet           = "fleet"
	HostForget          = "forget"
	HostHistory         = "history"
	HostInstallSkill    = "install_skill"
	HostInstallSource   = "install_source"
	HostListSessions    = "list_sessions"
	// tl2178（工具面合并三组）: merged entries rename/lsp/channel; the HostLspXxx
	// / HostSetSessionTitle / channel_* names below stay known — they remain
	// registered as deprecated alias forwarders during the transition window.
	HostLsp                        = "lsp"
	HostChannel                    = "channel"
	HostRename                     = "rename"
	HostLspDefinition              = "lsp_definition"
	HostLspDiagnostics             = "lsp_diagnostics"
	HostLspHover                   = "lsp_hover"
	HostLspReferences              = "lsp_references"
	HostMemory                     = "memory"
	HostParallelTasks              = "parallel_tasks"
	HostReadOnlySkill              = "read_only_skill"
	HostReadOnlyTask               = "read_only_task"
	HostReadSession                = "read_session"
	HostReadSkill                  = "read_skill"
	HostReadSubagentResult         = "read_subagent_result"
	HostRemember                   = "remember"
	HostResearch                   = "research"
	HostReview                     = "review"
	HostReviewReport               = "review_report"
	HostRunSkill                   = "run_skill"
	HostSecurityReview             = "security_review"
	HostSendMessage                = "send_message"
	HostSessionReadStrategyReceipt = "session_read_strategy_receipt"
	HostSessionToolResult          = "session_tool_result"
	HostSetSessionTitle            = "set_session_title"
	HostSlashCommand               = "slash_command"
	HostSubmitPlan                 = "submit_plan"
	HostTask                       = "task"
	// 任务482（fence 退役）: HostToolRecovery ("tool_recovery") is withdrawn —
	// the fence it served no longer exists. KnownToolNames must not keep
	// advertising a name with no implementation.
	HostUseCapability = "use_capability"
	HostWebSearch     = "web_search"
)

// Diagnostic identities include tools gated by host callbacks or startup settings.
// Only the live registry determines which tools exist in this session.
var forkCollabToolNames = []string{
	"adopt_session_version",
	// tl2178（20261216）：channel 七件合并为单入口 channel(action=...)——聚合
	// 件随注册进本名单（诊断身份门禁要求每个注册工具可查）；channel_* 七个
	// 旧名保留（过渡期弃用别名转发器仍注册，同 mailbox task-689 先例）。
	"channel",
	"channel_cancel",
	// tl2099（20261208）：副管理员建群+副管理员分配两面——随注册进
	// forkCollabToolNames（channel_invite tl1721 同款：新工具交付即须可查，
	// boot 诊断身份门禁全量首跑即报 missing）。
	"channel_create",
	"channel_set_deputy",
	// tl1721 补登记（20261129 预存红修复）：channel_invite 交付时漏进本清单，
	// boot 诊断身份门禁全量首跑即报 missing。
	"channel_invite",
	"channel_list",
	"channel_read",
	"channel_send",
	"event_wait",
	"get_message_status",
	"get_session_info",
	"get_session_status",
	"list_addressable_sessions",
	"list_session_versions",
	"mailbox",
	"peek_own_inbox",
	"query_collab_mail",
	"read_collab_status",
	// tl2178: rename 三件（rename_session/rename_topic/set_session_title）合并
	// 为单入口 rename(action=session|topic|self)——聚合件进本名单（同上 channel
	// 先例）；旧名三件过渡期保留为弃用别名转发器，仍须可查。
	"rename",
	"session_remind",
	"set_session_purpose",
	// tl1746 phase 2：agent tasklist 读工具（实验开关门控注册）——开关开时
	// 进 registry，身份必须可查（同 session_remind 先例）。
	"tasklist",
	"talk_to_session",
	"task_card",
	// tl2179：session_hub L0 聚合件随开关退役常开注册（九件协作工具的模型
	// 唯一入口）——随注册进本名单，诊断身份门禁全量可查。
	"session_hub",
	// tl2473：生图工具（experimental_image_gen 门控注册）——开关开时进
	// registry，身份必须可查（同 tasklist 先例）。
	"generate_image",
	// tl2528：语音合成工具（experimental_tts 门控注册）——开关开时进
	// registry，身份必须可查（同 generate_image 先例）。
	"generate_speech",
	"compress_ranges",
	"create_collab_session",
	"curate_context",
	"decision_pattern_solidify",
	"delete_session",
	"drain_inbox",
	"manage_sessions",
	"move_topic_to_group",
	"read_session_tail",
	"recall",
	"rename_session",
	"rename_topic",
	"restart_update",
	"session_control",
	"session_release",
	"subscribe_session",
	"trash_list",
	"trash_restore",
	"ui_interact",
}

// KnownToolNames combines compile-time built-ins with host-managed identities.
// Callers must import tool/builtin to initialize the compile-time inventory.
func KnownToolNames() []string {
	names := []string{
		HostAgent,
		HostAsk,
		HostChannel,
		HostCompleteSubtask,
		HostDocs,
		HostExplore,
		HostFleet,
		HostForget,
		HostHistory,
		HostInstallSkill,
		HostInstallSource,
		HostListSessions,
		HostLsp,
		HostLspDefinition,
		HostLspDiagnostics,
		HostLspHover,
		HostLspReferences,
		HostMemory,
		HostParallelTasks,
		HostReadOnlySkill,
		HostReadOnlyTask,
		HostRename,
		HostReadSession,
		HostReadSkill,
		HostReadSubagentResult,
		HostRemember,
		HostResearch,
		HostReview,
		HostReviewReport,
		HostRunSkill,
		HostSecurityReview,
		HostSendMessage,
		HostSessionReadStrategyReceipt,
		HostSessionToolResult,
		HostSetSessionTitle,
		HostSlashCommand,
		HostSubmitPlan,
		HostTask,
		HostUseCapability,
		HostWebSearch,
	}
	names = append(names, forkCollabToolNames...)
	for _, t := range Builtins() {
		names = append(names, t.Name())
	}
	return names
}
