package settingsview

import (
	"reasonix/internal/config"
)

type ProviderView struct {
	DisplayName                 *string                       `json:"displayName,omitempty"`
	Hidden                      *bool                         `json:"hidden,omitempty"`
	Name                        string                        `json:"name"`
	PresetID                    string                        `json:"presetId,omitempty"`
	Catalog                     *config.ProviderCatalog       `json:"catalog,omitempty"`
	BuiltIn                     bool                          `json:"builtIn"`
	Added                       bool                          `json:"added"`
	Kind                        string                        `json:"kind"`
	BaseURL                     string                        `json:"baseUrl"`
	ChatURL                     string                        `json:"chatUrl"`
	RequestURL                  string                        `json:"requestUrl"`
	Models                      []string                      `json:"models"`
	VisionModels                []string                      `json:"visionModels"`           // legacy capability projection for old frontends
	VisionModelsSet             bool                          `json:"visionModelsConfigured"` // legacy explicit-list marker
	VisionCapability            string                        `json:"visionCapability,omitempty"`
	ModelsURL                   string                        `json:"modelsUrl"`
	Default                     string                        `json:"default"`
	APIKeyEnv                   string                        `json:"apiKeyEnv"`
	Headers                     map[string]string             `json:"headers"`
	ExtraBody                   map[string]any                `json:"extraBody"`
	AuthHeader                  bool                          `json:"authHeader"`
	NoProxy                     bool                          `json:"noProxy"`
	KeySet                      bool                          `json:"keySet"` // the env var currently resolves to a non-empty value
	RequiresKey                 bool                          `json:"requiresKey"`
	Configured                  bool                          `json:"configured"` // selectable: either key is present or no key is required
	KeySource                   string                        `json:"keySource,omitempty"`
	KeySourcePath               string                        `json:"keySourcePath,omitempty"`
	BalanceURL                  string                        `json:"balanceUrl"`
	ContextWindow               int                           `json:"contextWindow"`
	ReasoningProtocol           string                        `json:"reasoningProtocol"`
	Thinking                    string                        `json:"thinking"`
	WebSearch                   bool                          `json:"webSearch"`
	ServerWebSearchCapability   bool                          `json:"serverWebSearchCapability"`
	SupportedEfforts            []string                      `json:"supportedEfforts"`
	DefaultEffort               string                        `json:"defaultEffort"`
	ModelOverrides              []ProviderModelOverrideView   `json:"modelOverrides"`
	ModelCapabilities           []ProviderModelCapabilityView `json:"modelCapabilities"`
	RecommendedUpgradeAvailable bool                          `json:"recommendedUpgradeAvailable,omitempty"`
	HighSpeedModels             []string                      `json:"highSpeedModels"`
	// ModelCatalogFingerprint is an opaque digest of the provider identity and
	// current model selection. Background discovery must compare it while holding
	// the config edit lock before applying a narrow catalog-only update.
	ModelCatalogFingerprint string `json:"modelCatalogFingerprint"`
}
type ProviderModelCapabilityView struct {
	Model                   string   `json:"model"`
	InputModalities         []string `json:"inputModalities"`
	State                   string   `json:"state"`
	Source                  string   `json:"source"`
	AutomaticState          string   `json:"automaticState"`
	AutomaticSource         string   `json:"automaticSource"`
	ImageInputEnableAllowed bool     `json:"imageInputEnableAllowed"`
	ImageInputBlockReason   string   `json:"imageInputBlockReason,omitempty"`
	// Task 1008: protocol-level audio gate (false hard-blocks the checkbox,
	// e.g. the Anthropic protocol) plus the reason for the block.
	AudioInputEnableAllowed bool   `json:"audioInputEnableAllowed"`
	AudioInputBlockReason   string `json:"audioInputBlockReason,omitempty"`
	// tl1767: protocol-level video gate (false hard-blocks the checkbox, e.g.
	// the Anthropic protocol) plus the reason for the block.
	VideoInputEnableAllowed bool   `json:"videoInputEnableAllowed"`
	VideoInputBlockReason   string `json:"videoInputBlockReason,omitempty"`
}
type ProviderModelCatalogUpdate struct {
	Name                string                          `json:"name"`
	ExpectedFingerprint string                          `json:"expectedFingerprint"`
	Models              []string                        `json:"models"`
	Default             string                          `json:"default"`
	VisionModels        []string                        `json:"visionModels"`
	ModelCapabilities   []ProviderModelCapabilityUpdate `json:"modelCapabilities,omitempty"`
}
type ProviderModelCapabilityUpdate struct {
	Model           string   `json:"model"`
	InputModalities []string `json:"inputModalities"`
}
type ProviderPresetView struct {
	Catalog              config.ProviderCatalog `json:"catalog"`
	ID                   string                 `json:"id"`
	Label                string                 `json:"label"`
	Description          string                 `json:"description"`
	KeyEnv               string                 `json:"keyEnv"`
	Recommended          bool                   `json:"recommended,omitempty"`
	BillingMode          string                 `json:"billingMode,omitempty"`
	DisplayGroup         string                 `json:"displayGroup,omitempty"`
	DisplaySection       string                 `json:"displaySection,omitempty"`
	DisplayTier          string                 `json:"displayTier,omitempty"`
	RouteKind            string                 `json:"routeKind,omitempty"`
	Optional             bool                   `json:"optional,omitempty"`
	DisplayOrder         int                    `json:"displayOrder,omitempty"`
	ProviderNames        []string               `json:"providerNames"`
	Models               []string               `json:"models"`
	Added                bool                   `json:"added"`
	Status               string                 `json:"status"`
	StatusProviderNames  []string               `json:"statusProviderNames"`
	MissingProviderNames []string               `json:"missingProviderNames,omitempty"`
	KeySet               bool                   `json:"keySet"`
	RequiresKey          bool                   `json:"requiresKey"`
	Configured           bool                   `json:"configured"`
	KeySource            string                 `json:"keySource,omitempty"`
	KeySourcePath        string                 `json:"keySourcePath,omitempty"`
}
type ProviderModelOverrideView struct {
	Model             string   `json:"model"`
	ReasoningProtocol string   `json:"reasoningProtocol"`
	Thinking          string   `json:"thinking"`
	SupportedEfforts  []string `json:"supportedEfforts"`
	DefaultEffort     string   `json:"defaultEffort"`
	Vision            *bool    `json:"vision"`
	Audio             *bool    `json:"audio"`
	Video             *bool    `json:"video"`
	// OutputText/OutputImage/OutputAudio are the declared OUTPUT capabilities
	// (tl2526 capability-driven): nil = not declared, the dialog shows defaults.
	OutputText      *bool `json:"outputText"`
	OutputImage     *bool `json:"outputImage"`
	OutputAudio     *bool `json:"outputAudio"`
	ContextWindow   int   `json:"contextWindow,omitempty"`
	MaxOutputTokens int   `json:"maxOutputTokens,omitempty"`
}
type PermissionsView struct {
	Mode  string   `json:"mode"`
	Allow []string `json:"allow"`
	Ask   []string `json:"ask"`
	Deny  []string `json:"deny"`
}
type NetworkProxyView struct {
	Type     string `json:"type"`
	Server   string `json:"server"`
	Port     int    `json:"port"`
	Username string `json:"username"`
	Password string `json:"password"`
}
type NetworkView struct {
	ProxyMode string           `json:"proxyMode"`
	ProxyURL  string           `json:"proxyUrl"`
	NoProxy   string           `json:"noProxy"`
	Proxy     NetworkProxyView `json:"proxy"`
}
type AgentView struct {
	Temperature            float64 `json:"temperature"`
	MaxSteps               int     `json:"maxSteps"`
	PlannerMaxSteps        int     `json:"plannerMaxSteps"`
	MaxSubagentDepth       int     `json:"maxSubagentDepth"`
	MaxSubagentConcurrency int     `json:"maxSubagentConcurrency"`
	MaxParallelWriters     int     `json:"maxParallelWriters"`
	SystemPrompt           string  `json:"systemPrompt"`
	ReasoningLanguage      string  `json:"reasoningLanguage"`
	CompactRatio           float64 `json:"compactRatio,omitempty"`
	EffectiveCompactRatio  float64 `json:"effectiveCompactRatio,omitempty"`
	CompactRatioOverridden bool    `json:"compactRatioOverridden,omitempty"`
}
type BotAllowlistView struct {
	Enabled           bool     `json:"enabled"`
	AllowAll          bool     `json:"allowAll"`
	QQUsers           []string `json:"qqUsers"`
	FeishuUsers       []string `json:"feishuUsers"`
	WeixinUsers       []string `json:"weixinUsers"`
	QQApprovers       []string `json:"qqApprovers"`
	FeishuApprovers   []string `json:"feishuApprovers"`
	WeixinApprovers   []string `json:"weixinApprovers"`
	QQAdmins          []string `json:"qqAdmins"`
	FeishuAdmins      []string `json:"feishuAdmins"`
	WeixinAdmins      []string `json:"weixinAdmins"`
	QQGroups          []string `json:"qqGroups"`
	FeishuGroups      []string `json:"feishuGroups"`
	WeixinGroups      []string `json:"weixinGroups"`
	DingtalkUsers     []string `json:"dingtalkUsers"`
	DingtalkApprovers []string `json:"dingtalkApprovers"`
	DingtalkAdmins    []string `json:"dingtalkAdmins"`
	DingtalkGroups    []string `json:"dingtalkGroups"`
}
type BotAccessView struct {
	Enabled        bool     `json:"enabled"`
	AllowAll       bool     `json:"allowAll"`
	PairingEnabled bool     `json:"pairingEnabled"`
	Users          []string `json:"users"`
	Groups         []string `json:"groups"`
	Approvers      []string `json:"approvers"`
	Admins         []string `json:"admins"`
}
type BotSelfUserIDsView struct {
	QQ       []string `json:"qq"`
	Feishu   []string `json:"feishu"`
	Weixin   []string `json:"weixin"`
	Dingtalk []string `json:"dingtalk"`
}
type BotPairingView struct {
	Enabled               bool `json:"enabled"`
	RequestTTLMinutes     int  `json:"requestTtlMinutes"`
	MaxPendingPerPlatform int  `json:"maxPendingPerPlatform"`
}
type BotControlView struct {
	Enabled  bool   `json:"enabled"`
	Addr     string `json:"addr"`
	TokenEnv string `json:"tokenEnv"`
}
type BotRouteView struct {
	ConnectionID     string `json:"connectionId"`
	Platform         string `json:"platform"`
	ChatType         string `json:"chatType"`
	ChatID           string `json:"chatId"`
	UserID           string `json:"userId"`
	ThreadID         string `json:"threadId"`
	Model            string `json:"model"`
	ToolApprovalMode string `json:"toolApprovalMode"`
	WorkspaceRoot    string `json:"workspaceRoot"`
}
type QQBotView struct {
	Enabled          bool          `json:"enabled"`
	AppID            string        `json:"appId"`
	AppSecretEnv     string        `json:"appSecretEnv"`
	SecretSet        bool          `json:"secretSet"`
	Sandbox          bool          `json:"sandbox"`
	Model            string        `json:"model"`
	ToolApprovalMode string        `json:"toolApprovalMode"`
	WorkspaceRoot    string        `json:"workspaceRoot"`
	Access           BotAccessView `json:"access"`
}
type FeishuBotView struct {
	Enabled           bool   `json:"enabled"`
	Domain            string `json:"domain"`
	AppID             string `json:"appId"`
	AppSecretEnv      string `json:"appSecretEnv"`
	SecretSet         bool   `json:"secretSet"`
	VerificationToken string `json:"verificationToken"`
	Mode              string `json:"mode"`
	WebhookPort       int    `json:"webhookPort"`
	RequireMention    bool   `json:"requireMention"`
}
type WeixinBotView struct {
	Enabled   bool   `json:"enabled"`
	AccountID string `json:"accountId"`
	TokenEnv  string `json:"tokenEnv"`
	TokenSet  bool   `json:"tokenSet"`
	APIBase   string `json:"apiBase"`
}
type DingtalkBotView struct {
	Enabled          bool          `json:"enabled"`
	ClientID         string        `json:"clientId"`
	ClientSecretEnv  string        `json:"clientSecretEnv"`
	SecretSet        bool          `json:"secretSet"`
	BotName          string        `json:"botName"`
	RequireMention   bool          `json:"requireMention"`
	Model            string        `json:"model"`
	ToolApprovalMode string        `json:"toolApprovalMode"`
	WorkspaceRoot    string        `json:"workspaceRoot"`
	Access           BotAccessView `json:"access"`
}
type BotSettingsView struct {
	Enabled            bool                `json:"enabled"`
	Model              string              `json:"model"`
	ToolApprovalMode   string              `json:"toolApprovalMode"`
	MaxSteps           int                 `json:"maxSteps"`
	DebounceMs         int                 `json:"debounceMs"`
	QueueMode          string              `json:"queueMode"`
	QueueCap           int                 `json:"queueCap"`
	QueueDrop          string              `json:"queueDrop"`
	IgnoreSelfMessages bool                `json:"ignoreSelfMessages"`
	SelfUserIDs        BotSelfUserIDsView  `json:"selfUserIds"`
	Control            BotControlView      `json:"control"`
	Pairing            BotPairingView      `json:"pairing"`
	Routes             []BotRouteView      `json:"routes"`
	Allowlist          BotAllowlistView    `json:"allowlist"`
	QQ                 QQBotView           `json:"qq"`
	Feishu             FeishuBotView       `json:"feishu"`
	Weixin             WeixinBotView       `json:"weixin"`
	Dingtalk           DingtalkBotView     `json:"dingtalk"`
	Connections        []BotConnectionView `json:"connections"`
}

// SettingsView is the whole Settings panel payload.
type SettingsView struct {
	ModelSettingsFingerprint string `json:"modelSettingsFingerprint"`
	DefaultModel             string `json:"defaultModel"`
	// DefaultEffort is the reasoning-effort level assigned to the default
	// model (task 1042) — empty means "auto"/model default. Levels offered by
	// the panel come from the connection's declared supported_efforts, the
	// same ProviderView round-trip the subagent effort row already uses.
	DefaultEffort string `json:"defaultEffort"`
	// tl1925 I4-1: wire-legal effort menu domain of the default model from
	// config.EffortMenuDomain (same authority as Composer and subagent effort),
	// so built-in protocol-default providers are selectable in Settings.
	DefaultEffortLevels    []string `json:"defaultEffortLevels"`
	DefaultEffortAliasFold bool     `json:"defaultEffortAliasFold"`
	// ModelEfforts maps every configured "provider/model" ref (the same refs
	// the panel's model pickers offer) to its per-model default effort level
	// (task 1053 — the model-level sibling of DefaultEffort). "" / a missing
	// entry means "auto"; the vocabulary each row offers still rides the
	// ProviderView.modelOverrides round-trip.
	ModelEfforts  map[string]string `json:"modelEfforts"`
	PlannerModel  string            `json:"plannerModel"`
	GuardianModel string            `json:"guardianModel"`
	// tl1741：Autopilot 偏好键随撤开关退役（新会话恒默认 unattended）；
	// MaxRuntime/ApprovalGrace 是运行护栏键，保留展示（config 手写可调）。
	AutopilotMaxRuntime    string `json:"autopilotMaxRuntime"`
	AutopilotApprovalGrace string `json:"autopilotApprovalGrace"`
	// Task 477: the experimental ask-timeout sub-option — the switch (default
	// off) and its wait in seconds (effective value, so the panel never shows
	// a bare 0; unset reads as the built-in 15).
	ExperimentalAutopilotAskTimeout bool `json:"experimentalAutopilotAskTimeout"`
	AutopilotAskWaitSeconds         int  `json:"autopilotAskWaitSeconds"`
	// Task 544: the experimental ask auto-continue sub-option (default off) —
	// after an ask was answered, a turn that stops anyway is resumed once with
	// the recorded decision instead of waiting for the user's "continue".
	ExperimentalAutopilotAskAutoContinue bool `json:"experimentalAutopilotAskAutoContinue"`

	// 任务 1084：高风险操作授权清单（5 checkbox，默认全不勾）+ 决策模式二级
	// 授权 + ask 轮次上限。授权两级由硬到软：①实验室勾选（最硬）②决策模式
	// 条目（次硬）；记忆不算授权源。默认不勾 = 出厂五类全要问（保守）。
	AuthorizeOutboundSend      bool `json:"authorizeOutboundSend"`
	AuthorizeDataMigrationDel  bool `json:"authorizeDataMigrationDelete"`
	AuthorizeDestructiveChange bool `json:"authorizeDestructiveChange"`
	AuthorizeNewTechRoute      bool `json:"authorizeNewTechRoute"`
	AuthorizePaidQuotaAlloc    bool `json:"authorizePaidQuotaAlloc"`

	// ExperimentalAskRoundLimit 是 ask 轮次上限实验开关；AskRoundLimit 是数值
	// （0=无限制，有效值 0 或 2..100，1 非法）。
	ExperimentalAskRoundLimit bool `json:"experimentalAskRoundLimit"`
	AskRoundLimit             int  `json:"askRoundLimit"`
	// Task 81 / 123: the Settings panel renders these two experiment switches from
	// this view; carrying them only on DesktopStartupSettingsView left both switches
	// permanently reading "off" and impossible to turn on (fixed 2026-09-15).
	ExperimentalRestartUpdate bool `json:"experimentalRestartUpdate"`
	// Task 670: the fork first-launch notice switch, resolved (nil-means-on
	// collapsed). The lab 「更新与反馈」 card reads it; default on per user ruling.
	ForkNotice bool `json:"forkNotice"`
	// Task 381: fast-switch staging directory override; empty = the default
	// staging directory under the install root. A missing directory surfaces
	// as a named error on the restart-and-update path (never silent).
	StagingDir                   string `json:"stagingDir"`
	ExperimentalAutonomousUpdate bool   `json:"experimentalAutonomousUpdate"`
	AutonomousUpdateResume       string `json:"autonomousUpdateResume"`
	// UpdateChime exposes the update-complete chime switch (task 277) — same
	// render-table rule as the switches above (a missing entry silently reads off).
	UpdateChime                bool   `json:"updateChime"`
	UpdateChimeTune            string `json:"updateChimeTune"`
	ExperimentalSessionMonitor bool   `json:"experimentalSessionMonitor"`
	ExperimentalSplitView      bool   `json:"experimentalSplitView"`
	// tl1741：ExperimentalCollabGroupView（task-677 legacy 迁移源）与
	// ExperimentalCollabHub（856③）两 view 字段随撤开关退役——协作中心
	// 入口常显，无状态可展示。
	// ExperimentalSessionCollabAutoFold folds over-long cross-session messages
	// into a summary bar (task 705); rendered in both views for the same
	// permanently-off lesson.
	ExperimentalSessionCollabAutoFold bool `json:"experimentalSessionCollabAutoFold"`
	// ExperimentalTrajectoryView gates the topicbar "transcript | trajectory"
	// view switch (task 704); rendered in both views for the same
	// permanently-off lesson.
	ExperimentalTrajectoryView bool `json:"experimentalTrajectoryView"`
	// tl1746: tasklist-panel lab switch + db-path family key readback (the
	// lab card's 数据库路径 sub-item; rendered in both views for the same
	// permanently-off lesson).
	TasklistDBPath string `json:"tasklistDbPath"`
	// tl1796 r2：ExperimentalAutopilotComposer 读回字段随撤开关退役——
	// autopilot 档恒显，无键可读（tl1741 撤 Autopilot 镜像同款收场）。
	SessionStorage string `json:"sessionStorage"`
	// Task 155: the four-mode conversation store switch. sessionStorage is the
	// configured mode, sessionStorageEffective the mode this process started
	// with, and sessionStorageRestartPending flags a change that still needs a
	// restart (only the read side moves under a live runtime).
	SessionStorageEffective      string `json:"sessionStorageEffective"`
	SessionStorageRestartPending bool   `json:"sessionStorageRestartPending"`
	// Task 333: the event-log rotation gate (off | manual | auto) and its
	// auto-mode thresholds; the settings panel reads all three from this view.
	EventsAutoRotation   string  `json:"eventsAutoRotation"`
	EventsRotationFactor float64 `json:"eventsRotationFactor"`
	EventsRotationCapMB  int64   `json:"eventsRotationCapMB"`
	ExperimentalFeedback bool    `json:"experimentalFeedback"`
	// Task 172: feedback touchpoint dial (T1 completion + T2 steer invite).
	// Rendered in both views for the same reason the switches above are: a
	// view that omits it would read the sub-switch as permanently off.
	ExperimentalFeedbackNudge bool `json:"experimentalFeedbackNudge"`
	ExperimentalTodoSidebar   bool `json:"experimentalTodoSidebar"`
	// Task 826: left-sidebar / right-dock hover-to-expand (300ms mis-touch
	// guard, 15s delayed re-collapse of hover-made expansions only). Rendered
	// in both views for the 81/123 two-view lesson — a view that omits a
	// switch reads it as permanently off.
	ExperimentalSidebarHoverLeft  bool `json:"experimentalSidebarHoverLeft"`
	ExperimentalSidebarHoverRight bool `json:"experimentalSidebarHoverRight"`
	// 任务 940: composer permission-tier picker form (button group vs compact
	// dropdown). Rendered in both views for the 81/123 two-view lesson; pure
	// frontend gate, settings save re-applies.
	ExperimentalApprovalSelect bool `json:"experimentalApprovalSelect"`
	// 任务 959 ①: transcript markdown-table re-flow gate (off = wide-table
	// horizontal scroll unchanged, on = cells wrap to the pane width).
	// Rendered in both views for the 81/123 two-view lesson; pure frontend
	// gate, settings save re-applies.
	ExperimentalTableWrap bool `json:"experimentalTableWrap"`
	// 任务 959 ②: composer split-pane send-target picker form gate (button
	// group vs compact dropdown). Rendered in both views for the 81/123
	// two-view lesson; pure frontend gate, settings save re-applies.
	ExperimentalSendTargetSelect bool `json:"experimentalSendTargetSelect"`
	// tl 1165: smooth streaming scroll follow gate (off = instant per-write
	// tail positioning unchanged, on = native smooth scrollTo behind the DSH
	// ScrollFollow guards). Rendered in both views for the 81/123 two-view
	// lesson; pure frontend gate, settings save re-applies.
	ExperimentalSmoothScrollFollow bool `json:"experimentalSmoothScrollFollow"`
	// tl1855：ExperimentalStartupSplash 视图字段随撤开关退役（遮罩恒显，件①）。
	// 任务 686: the workflow visualization panel (command-palette entry opening
	// the DAG flow view). Rendered in both views for the 81/123 two-view
	// lesson; pure frontend gate, settings save re-applies.
	// tl1454: user workflow templates (workflowPanel family sub-key; live-read).
	// tl2053 B1：experimentalSubagentPanel 视图字段随页移除退役（面板恒开）。
	// tl2053 B3：experimentalSessionWall 视图字段随撤开关退役（图墙恒开）。
	// Task 261: composer history-navigation safety (clock picker + narrowed
	// ArrowUp); boot snapshot, restart to apply.
	ExperimentalPromptHistoryPicker bool `json:"experimentalPromptHistoryPicker"`
	// Task 506: tab-strip adaptive compression (tiered width once >8 tabs);
	// the settings save re-applies the snapshot, no restart needed.
	ExperimentalTabCompress bool `json:"experimentalTabCompress"`
	// Task 742: heartbeat background mode (default false); the engine reads
	// the switch at call time, so the next scheduled run applies it.
	ExperimentalHeartbeatBackground bool `json:"experimentalHeartbeatBackground"`
	// tl2053 B1：experimentalSubagentDetail 视图字段随页移除退役（恒走增强形态）。
	// Task 651: tab permission indicator three-mode setting (badge | off |
	// background); the settings save re-applies the snapshot, no restart
	// needed. Resolved server-side: a legacy experimental_tab_mode_tint = true
	// reads back as "background" until the new key is written.
	TabPermissionIndicator string `json:"tabPermissionIndicator"`
	// Task 265 lab intake: nil-means-on switches resolved server-side.
	ExperimentalCompactionParallel bool `json:"experimentalCompactionParallel"`
	ExperimentalContextBudget      bool `json:"experimentalContextBudget"`
	ExperimentalResearchBudget     bool `json:"experimentalResearchBudget"`
	ExperimentalQuestionSearch     bool `json:"experimentalQuestionSearch"`
	// tl2053 B1：experimentalSubagentTps 视图字段随页移除退役（读数恒显）。
	ExperimentalCompletionSummary bool `json:"experimentalCompletionSummary"`
	ExperimentalQuickCommands     bool `json:"experimentalQuickCommands"`
	// tl1787 件⑤/A: tl1397/tl1419 ranges 主动局部压缩族的设置面读数（此前只有
	// config 键与 Go 渲染表登记，无 desktop 快照字段=设置页无处读值）。
	ExperimentalRangesCompact bool `json:"experimentalRangesCompact"`
	// tl1787 续作: pre-repair 分叉后台元信息拼接开关读数（实验档默认关）。
	ExperimentalPrepairAutosplice bool `json:"experimentalPrepairAutosplice"`
	// tl2024: checkpoint 外部改动漂移检测开关读数（实验档默认关，读侧提示）。
	ExperimentalCheckpointDrift    bool `json:"experimentalCheckpointDrift"`
	ExperimentalModelRangesCompact bool `json:"experimentalModelRangesCompact"`
	ModelRangesFoldWindowMinutes   int  `json:"modelRangesFoldWindowMinutes"`
	ModelRangesFoldWindowMax       int  `json:"modelRangesFoldWindowMax"`
	// tl1957/tl1992: ranges 组卡两控件读数——折叠阈值（0=内置默认 50K，存储值
	// 钳 [20K,100K]）与拒绝冷却轮数（0=内置默认 3，钳 [1,20]）。
	// tl1992: rangesFoldReminderVeto 退役（模型始终有选择权），读数键由
	// rangesVetoCooldownTurns 接替。
	RangesFoldThresholdTokens int `json:"rangesFoldThresholdTokens"`
	RangesVetoCooldownTurns   int `json:"rangesVetoCooldownTurns"`
	// tl1901：Task 342 CDP endpoint 开关读数随开关恢复回归（ships off；boot
	// 条件武装——desktop/cdp_debug_port.go 承载安全姿态，「设置 → 本地服务」
	// 页承载设置行，experimentalCDPDebugPort）。双视图同载（81/123 教训）。
	// Task 385a: lab 「回答风格」 gate + persisted [agent] output_style readback.
	ExperimentalCDPDebugPort  bool   `json:"experimentalCDPDebugPort"`
	ExperimentalOutputStyleUI bool   `json:"experimentalOutputStyleUI"`
	OutputStyle               string `json:"outputStyle"`
	// tl2061：CDP 端口偏好读数（0=随机回环端口（默认=现行为），1-65535=固定
	// 回环端口；重启生效）。双视图同载（81/123；包143 拆包丢失补回判例）。
	CDPDebugPort int `json:"cdpDebugPort"`
	// tl2493：resident ACP listener 配置读数（ships off；重启生效）。enabled=
	// 配置意图（药丸回显），running=本进程是否真在监听（ACPListenStatus 承载，
	// 两者分开表达）；双视图同载（81/123）。
	ExperimentalACPListen bool `json:"experimentalACPListen"`
	ACPListenPort         int  `json:"acpListenPort"`
	// Task 231: managed-path pre-approval — master switch + four independent
	// checkboxes (all default false; autopilot-only effect, 铁律 2).
	ExperimentalPreapproveManagedPaths bool `json:"experimentalPreapproveManagedPaths"`
	PreapproveSkills                   bool `json:"preapproveSkills"`
	PreapproveHooks                    bool `json:"preapproveHooks"`
	PreapproveSessionStores            bool `json:"preapproveSessionStores"`
	PreapproveBashEscape               bool `json:"preapproveBashEscape"`
	// Task 192: active-tab residency policy (default false; 铁律 2).
	ExperimentalActiveTabResident bool `json:"experimentalActiveTabResident"`
	// Task 575: heavy-bash write guard under optimistic_write (default false;
	// 铁律 2). Task 815: settings-view mirror for the lab optimistic-parallel
	// card entry.
	ExperimentalBashHeavyGuard bool `json:"experimentalBashHeavyGuard"`
	// tl-1166: reasoning-only final repair (B continuation reminder + C
	// fallback body). Readback is the RESOLVED gate (config nil = on), so the
	// toggle always writes an explicit value.
	ReasoningOnlyContinuation bool `json:"reasoningOnlyContinuation"`
	// ExperimentalFullAccess is the full-access (yolo) lab switch (task 257).
	ExperimentalFullAccess bool `json:"experimentalFullAccess"`
	// ExperimentalToolOptimizations is the task-603 工具优化 family switch
	// (edit readBack + evidence gate linkage + task-915 multi_edit injection);
	// boot snapshot, restart to apply. Task 915: *bool — nil (key absent)
	// reaches the panel as null so the frontend shows the default-on state
	// (?? true) and materializes it by writing true; explicit false stays false.
	// 任务 943：族拆两键后本键只管 readBack 面。
	ExperimentalToolOptimizations *bool `json:"experimentalToolOptimizations"`
	// ExperimentalMultiEditInjection is the task-943 split of the 工具优化
	// family: alone decides whether multi_edit joins the model-visible tools.
	// *bool — nil (key absent) falls back to the family key on the Go side
	// (migration: legacy family-on configs keep the injection face) and the
	// panel renders the same fallback chain.
	ExperimentalMultiEditInjection *bool `json:"experimentalMultiEditInjection"`
	// Task 789: relaxed edit evidence gate, 工具优化 family companion (default
	// false; 铁律 2). Task 815: settings-view mirror for the unified
	// registration window.
	ExperimentalEditEvidenceRelaxed bool `json:"experimentalEditEvidenceRelaxed"`
	// tl-1218: the three multi_edit enhancement switches, 工具优化 family
	// members (all default false; restart to apply).
	ExperimentalMultiEditErrorDetail    bool `json:"experimentalMultiEditErrorDetail"`
	ExperimentalMultiEditEvidenceNarrow bool `json:"experimentalMultiEditEvidenceNarrow"`
	ExperimentalMultiEditSkipFailed     bool `json:"experimentalMultiEditSkipFailed"`
	ExperimentalTraceAsState            bool `json:"experimentalTraceAsState"`
	// Task 846: change-data-home lab switch; gates the wizard's write path.
	ExperimentalHomePointer bool `json:"experimentalHomePointer"`
	// tl-1174: cold-session transcript zstd archive lab switch (storage group,
	// optional tier, default off).
	ExperimentalJsonlZstd bool `json:"experimentalJsonlZstd"`
	// Task 161: cache tuning mirrors (Settings panel reads these from this view).
	MaxCachedTabs int `json:"maxCachedTabs"`
	// Task 347: effective replayed-graph cache LRU capacity (task 196fix2
	// tunable). The view reports the EFFECTIVE value: a 0 in the file is
	// the built-in default, never shown as 0.
	SessionGraphCacheCapacity int  `json:"sessionGraphCacheCapacity"`
	HistoryBodyBudgetMb       int  `json:"historyBodyBudgetMb"`
	MarkdownBudgetMb          int  `json:"markdownBudgetMb"`
	ExperimentalCacheTuning   bool `json:"experimentalCacheTuning"`
	ExperimentalPerfMonitor   bool `json:"experimentalPerfMonitor"`
	// tl1835：goalMode 激活确认弹窗开关 + 默认 goal token 预算（裸 token；
	// UI 层按 M 换算显示）。弹窗与安全/成本控制卡两行都读这两个 readback。
	GoalBudgetConfirm bool `json:"goalBudgetConfirm"`
	GoalTokenBudget   int  `json:"goalTokenBudget"`
	// Task 801: decision-pattern extraction + solidification readback. The
	// file path resolves to the default global-workspace/docs location when
	// the config leaves it empty, so the panel shows the effective path.
	ExperimentalDecisionPatterns bool   `json:"experimentalDecisionPatterns"`
	DecisionPatternFilePath      string `json:"decisionPatternFilePath"`
	// tl1688: 实验室 UI 读面——后台任务完成时唤醒空闲会话续轮（默认关）。
	BackgroundJobWakeIdleSession bool `json:"backgroundJobWakeIdleSession"`
	DecisionPatternThreshold     int  `json:"decisionPatternThreshold"`
	DecisionPatternAutoApprove   bool `json:"decisionPatternAutoApprove"`
	// tl1772: injection-layering lab switch readback. The injection face reads
	// config live per submission (no boot snapshot), so a flip applies on the
	// next autopilot message; off = legacy full-content injection byte-for-byte.
	ExperimentalDecisionPatternsLayered bool `json:"experimentalDecisionPatternsLayered"`
	// tl1193b: plan-E pinned standing-tier index mode readback. Boot snapshot —
	// boot resolves the saved switch into the memory gate before the first
	// Load, so the desktop flip writes config and applies on restart.
	ExperimentalPinnedIndex bool `json:"experimentalPinnedIndex"`
	// tl1733: 记忆注入瘦身 lab switch readback. Boot snapshot — boot resolves
	// the saved switch into the memory gate before the first Load, so the
	// desktop flip writes config and applies on restart.
	ExperimentalMemoryIndexSlim bool `json:"experimentalMemoryIndexSlim"`
	// 任务 1024: composer 草稿优化（改写按钮）lab switch readback. Boot snapshot;
	// the settings save re-applies it, so a flip shows without a restart.
	ExperimentalDraftRewrite bool `json:"experimentalDraftRewrite"`
	// tl1544: 运行中编辑历史消息回溯重发 lab switch readback. Config-only flip
	// (the frontend reads the live readback; no boot-snapshot gate), so it
	// applies immediately.
	ExperimentalEditResend bool `json:"experimentalEditResend"`
	// tl1718: composer tools fold as the default state readback. Config-only
	// flip riding the boot snapshot; the settings save re-applies it, so it
	// applies immediately. Must be rendered in this view too (81/123 two-view
	// lesson).
	ExperimentalComposerToolsFold bool `json:"experimentalComposerToolsFold"`
	// tl 1105: 中断自动续轮 readback. Same snapshot shape: the settings save
	// re-applies it (config + live controller mirror), so a flip shows without
	// a restart.
	InterruptedAutoResume bool `json:"interruptedAutoResume"`
	// Task 501: threshold-triggered heap snapshot switch readback.
	ExperimentalHeapHighProfile bool `json:"experimentalHeapHighProfile"`
	PerfMonitorIntervalSeconds  int  `json:"perfMonitorIntervalSeconds"`
	// Task 528: heap-high trigger threshold readback (MiB; 0 = built-in
	// default 6GB) for the settings-panel numeric input. Boot snapshot.
	PerfMonitorHeapHighThresholdMB int `json:"perfMonitorHeapHighThresholdMB"`
	// tl2164: 60s heap-pool rolling size readback (0 = built-in default 15)
	// for the settings-panel numeric input. Boot snapshot.
	PerfMonitorHeapKept        int `json:"perfMonitorHeapKept"`
	SessionCollabHopLimit      int `json:"sessionCollabHopLimit"`
	DetachedIdleReleaseMinutes int `json:"detachedIdleReleaseMinutes"`
	// tl1286: GC-strategy dial readback (0 config renders as the effective 100).
	GCPercent int `json:"gcPercent"`
	// tl 1097: 告警日志（WARN/ERROR）时间/大小档位读数（0 = 内置默认 7 天 /
	// 100MB；-1 = 永久 / 无限制）。全量日志不受此两项影响。
	DesktopAlertLogRetentionDays int  `json:"desktopAlertLogRetentionDays"`
	DesktopAlertLogMaxTotalMB    int  `json:"desktopAlertLogMaxTotalMB"`
	ExperimentalAutoLoadOlder    bool `json:"experimentalAutoLoadOlder"`
	// Task 449: merged orphan switch (settings-view mirror of [agent]; folds
	// the task 244 B5 lease reclaim + B4 recovery sweep into one key).
	ExperimentalOrphanHandling bool `json:"experimentalOrphanHandling"`
	// tl1816: the task-517 master switch retired — the settings view no longer
	// carries it; the three task-722 sub-switches below are the only surface
	// (load materializes every nil with the retired master's value, so a
	// non-null JSON value here is always the explicit effective state).
	// Task 722: fine-grained sub-switch overrides. nil (= JSON null) means
	// "absent from config" (reads off after the tl1816 master retirement).
	SafetyIdleTerminate    *bool `json:"safetyIdleTerminate"`
	SafetyLoopStreakNote   *bool `json:"safetyLoopStreakNote"`
	SafetyEventWaitRecheck *bool `json:"safetyEventWaitRecheck"`
	// 任务 895: sentinel 穿透封堵实验开关（[sentinel] penetration_guard），
	// 快照给的是解析后的生效值（缺省 = sentinel.PenetrationGuardDefault）。
	SentinelPenetrationGuard bool `json:"sentinelPenetrationGuard"`
	// tl1923: [sentinel].disabled_rules 集合只读回读——设置页「已禁用 N 条
	// 硬规则」常驻指示的数据源（知情面移设置页；只读，不提供 setter，配置
	// 增删仍走 user-global config.toml）。
	SentinelDisabledRules []string `json:"sentinelDisabledRules,omitempty"`
	CollabInboxMerge      string   `json:"collabInboxMerge"`
	CollabGuidanceMerge   bool     `json:"collabGuidanceMerge"`
	// Task 173: the collaboration panel gates (settings → 实验特性 → 跨会话通信).
	SessionCollabAllowDelete       bool `json:"sessionCollabAllowDelete"`
	SessionCollabAllowRequireReply bool `json:"sessionCollabAllowRequireReply"`
	SessionCollabAllowReadTail     bool `json:"sessionCollabAllowReadTail"`
	SessionCollabAllowCreate       bool `json:"sessionCollabAllowCreate"`
	SessionCollabAllowSteer        bool `json:"sessionCollabAllowSteer"`
	SessionCollabBackground        bool `json:"sessionCollabBackground"`
	SessionCollabDailySendLimit    int  `json:"sessionCollabDailySendLimit"`
	// Task 530: the turn-closure reply reminder dial (single source = [agent];
	// boot snapshot, restart to apply).
	SessionCollabReplyNudge bool `json:"sessionCollabReplyNudge"`
	// Task 309: mailbox defaults for talk_to_session.
	SessionCollabMailIdempotentDefault bool   `json:"sessionCollabMailIdempotentDefault"`
	SessionCollabMailReceiptDefault    bool   `json:"sessionCollabMailReceiptDefault"`
	SessionCollabDefaultDelivery       string `json:"sessionCollabDefaultDelivery"`
	// Task 225: cascade approval to the autopilot parent (config lands in the
	// same panel; the checkbox ships with it).
	ExperimentalCascadeApproval bool `json:"experimentalCascadeApproval"`
	// Task 242: fallback model switch + target (model-preference companion).
	ExperimentalFallbackModel bool   `json:"experimentalFallbackModel"`
	FallbackModel             string `json:"fallbackModel"`
	// 任务 707/tl2002: the cold-compaction target (model-preference companion).
	// The retired experimentalCompactModel switch no longer ships (常驻化).
	CompactModel string `json:"compactModel"`
	// tl2001: cold-batch thresholds (advanced run settings under the compact
	// model row). Reported as the effective values (defaults 144h / 400 KiB).
	ColdBatchCompactIdleHours int   `json:"coldBatchCompactIdleHours"`
	ColdBatchCompactMinBytes  int64 `json:"coldBatchCompactMinBytes"`
	// Task 318: lab internal optimizations (three switches default off).
	ExperimentalHighSpeedModel      bool `json:"experimentalHighSpeedModel"`
	ExperimentalProactiveCompact    bool `json:"experimentalProactiveCompact"`
	ProactiveCompactCooldownMinutes int  `json:"proactiveCompactCooldownMinutes"`
	// tl2053 B2：experimentalComposerDraft/SelectionActions 视图字段随页移除退役
	// （草稿恒持久化、悬浮卡恒开）。
	// tl1817: read-aloud MiMo TTS transport gate (interactionPresentation lab
	// member; default off = system speechSynthesis unchanged).
	ExperimentalMimoTts bool `json:"experimentalMimoTts"`
	// tl2473: generate_image tool registration gate (boot snapshot).
	ExperimentalImageGen bool `json:"experimentalImageGen"`
	// tl2528: generate_speech tool registration gate (boot snapshot).
	ExperimentalTTS bool `json:"experimentalTts"`
	// Task 297: cold-cache compact pass knobs (lab storage cost card).
	ExperimentalColdCacheCompact bool  `json:"experimentalColdCacheCompact"`
	ColdCacheCompactMinBytes     int64 `json:"coldCacheCompactMinBytes"`
	ColdCacheCompactIdleMinutes  int   `json:"coldCacheCompactIdleMinutes"`
	// tl1378: curate_context fine-grained tier (boot snapshot).
	ExperimentalCurateContext bool `json:"experimentalCurateContext"`
	// tl1378: review-hint prompt layer (boot snapshot).
	ExperimentalReviewHint bool `json:"experimentalReviewHint"`

	VisionModel              string   `json:"visionModel"`
	WebSearchModel           string   `json:"webSearchModel"`
	WebSearchModels          []string `json:"webSearchModels"`
	WebSearchModelStatus     string   `json:"webSearchModelStatus"`
	WebSearchModelReason     string   `json:"webSearchModelReason"`
	EffectiveWebSearchModel  string   `json:"effectiveWebSearchModel"`
	WebSearchModelOverridden bool     `json:"webSearchModelOverridden"`
	SubagentModel            string   `json:"subagentModel"`
	SubagentEffort           string   `json:"subagentEffort"`
	// Task 1151: the effort menu domain of the model agent.subagent_effort
	// applies to (an explicit subagent model, else the main model) — the same
	// capability mapping the dispatch path validates against, pre-filtered to
	// levels that reach the wire. An empty list means the model offers no
	// effort knob; the row then offers only the inherit option.
	SubagentEffortLevels    []string `json:"subagentEffortLevels"`
	SubagentEffortAliasFold bool     `json:"subagentEffortAliasFold"`
	// SubagentEffortApplies reports whether the persisted SubagentEffort level
	// survives dispatch for the effective model (auto/empty is always true).
	// False = the runtime drops it with a boot warning; the row keeps the raw
	// value visible as a disabled option plus an explanatory hint.
	SubagentEffortApplies        bool                       `json:"subagentEffortApplies"`
	AutoPlan                     string                     `json:"autoPlan"`
	Providers                    []ProviderView             `json:"providers"`
	OfficialProviders            []ProviderView             `json:"officialProviders"`
	ProviderPresets              []ProviderPresetView       `json:"providerPresets"`
	Permissions                  PermissionsView            `json:"permissions"`
	Sandbox                      SandboxView                `json:"sandbox"`
	Network                      NetworkView                `json:"network"`
	Agent                        AgentView                  `json:"agent"`
	Bot                          BotSettingsView            `json:"bot"`
	DesktopLanguage              string                     `json:"desktopLanguage"`
	DesktopCurrency              string                     `json:"desktopCurrency"`
	DesktopLayoutStyle           string                     `json:"desktopLayoutStyle"`
	DesktopTheme                 string                     `json:"desktopTheme"`
	DesktopThemeStyle            string                     `json:"desktopThemeStyle"`
	DesktopTerminalTheme         string                     `json:"desktopTerminalTheme,omitempty"`
	CloseBehavior                string                     `json:"closeBehavior"`
	SessionExperience            string                     `json:"sessionExperience"`
	DisplayMode                  string                     `json:"displayMode"`
	ReasoningDisplayMode         string                     `json:"reasoningDisplayMode"`
	ReasoningDisplayModeExplicit bool                       `json:"reasoningDisplayModeExplicit"`
	StatusBarStyle               string                     `json:"statusBarStyle"`
	StatusBarItems               []string                   `json:"statusBarItems"`
	QuickCommands                []config.QuickCommandEntry `json:"quickCommands"`
	DefaultToolApprovalMode      string                     `json:"defaultToolApprovalMode"`

	CheckUpdates  bool   `json:"checkUpdates"`
	UpdateChannel string `json:"updateChannel"`
	// BeaconTelemetry mirrors [desktop].beacon_telemetry (tl1998, default on):
	// the settings switch for the fork's anonymous install beacon.
	BeaconTelemetry   bool   `json:"beaconTelemetry"`
	ExpandThinking    bool   `json:"expandThinking"`
	ConversationWidth string `json:"conversationWidth,omitempty"`
	ConfigPath        string `json:"configPath"`
	// ShadowedByPath is the workspace reasonix.toml that outranks the file this
	// panel writes, so an edit here can be overridden with nothing on screen to
	// explain it (#4333). Empty when the panel's file is the one in effect.
	ShadowedByPath string `json:"shadowedByPath,omitempty"`
	// ProviderKinds lists the provider implementations the kernel actually
	// registered (provider.Kinds()), so the editor's "kind" picker offers only
	// kinds that resolve — selecting an unregistered one would fail the rebuild.
	ProviderKinds []string `json:"providerKinds"`
	// AutoApproveTools is the live YOLO/full-access state (runtime-only, not from
	// config), so the panel's toggle reflects whether tool approvals are currently
	// being skipped this session.
	AutoApproveTools bool `json:"autoApproveTools"`
	// Bypass is the legacy JSON key for the same live state.
	Bypass bool `json:"bypass"`
}

// DesktopStartupSettingsView is the lightweight Settings subset needed during
// frontend startup. It deliberately excludes providers and credential state so
// slow keychain/env resolution stays off the first-render path.
type DesktopStartupSettingsView struct {
	Bot                          BotSettingsView `json:"bot"`
	DesktopLanguage              string          `json:"desktopLanguage"`
	DesktopLayoutStyle           string          `json:"desktopLayoutStyle"`
	DesktopTheme                 string          `json:"desktopTheme"`
	DesktopThemeStyle            string          `json:"desktopThemeStyle"`
	DesktopTerminalTheme         string          `json:"desktopTerminalTheme,omitempty"`
	DisplayMode                  string          `json:"displayMode"`
	SessionExperience            string          `json:"sessionExperience"`
	ReasoningDisplayMode         string          `json:"reasoningDisplayMode"`
	ReasoningDisplayModeExplicit bool            `json:"reasoningDisplayModeExplicit"`
	StatusBarStyle               string          `json:"statusBarStyle"`
	StatusBarItems               []string        `json:"statusBarItems"`
	// ExperimentalRestartUpdate exposes the "restart and update" button (task 81).
	ExperimentalRestartUpdate bool `json:"experimentalRestartUpdate"`
	// Task 670: the fork first-launch notice switch, resolved (nil-means-on
	// collapsed). Startup reads it from this view; default on per user ruling.
	ForkNotice bool `json:"forkNotice"`
	// ExperimentalAutonomousUpdate exposes the agent-facing restart_update tool toggle (task 254).
	ExperimentalAutonomousUpdate bool `json:"experimentalAutonomousUpdate"`
	// AutonomousUpdateResume is the auto-resume scope dial (task 254): off | goal_autopilot | all.
	AutonomousUpdateResume string `json:"autonomousUpdateResume"`
	// UpdateChime exposes the update-complete chime switch (task 277).
	UpdateChime bool `json:"updateChime"`
	// UpdateChimeTune is the chime melody dial (task 512): nokia | mario (normalized).
	UpdateChimeTune            string `json:"updateChimeTune"`
	ExperimentalSessionMonitor bool   `json:"experimentalSessionMonitor"`
	ExperimentalSplitView      bool   `json:"experimentalSplitView"`
	// tl1741：ExperimentalCollabGroupView（task-677 legacy 迁移源）与
	// ExperimentalCollabHub（856③）两 view 字段随撤开关退役——协作中心
	// 入口常显，无状态可展示。
	// ExperimentalSessionCollabAutoFold folds over-long cross-session messages
	// into a summary bar (task 705); rendered in both views for the same
	// permanently-off lesson.
	ExperimentalSessionCollabAutoFold bool `json:"experimentalSessionCollabAutoFold"`
	// ExperimentalTrajectoryView gates the topicbar "transcript | trajectory"
	// view switch (task 704); rendered in both views for the same
	// permanently-off lesson.
	ExperimentalTrajectoryView bool `json:"experimentalTrajectoryView"`
	// tl1746: tasklist-panel lab switch + db-path family key readback (the
	// lab card's 数据库路径 sub-item; rendered in both views for the same
	// permanently-off lesson).
	TasklistDBPath string `json:"tasklistDbPath"`
	// tl1796 r2：ExperimentalAutopilotComposer 读回字段随撤开关退役——
	// autopilot 档恒显，无键可读（tl1741 撤 Autopilot 镜像同款收场）。
	SessionStorage string `json:"sessionStorage"`
	// Task 155: the four-mode conversation store switch. sessionStorage is the
	// configured mode, sessionStorageEffective the mode this process started
	// with, and sessionStorageRestartPending flags a change that still needs a
	// restart (only the read side moves under a live runtime).
	SessionStorageEffective      string `json:"sessionStorageEffective"`
	SessionStorageRestartPending bool   `json:"sessionStorageRestartPending"`
	// ExperimentalFeedback exposes the agent submit_feedback tool and feedback
	// inbox panel (task 121).
	ExperimentalFeedback bool `json:"experimentalFeedback"`
	// ExperimentalFeedbackNudge is the feedback touchpoint dial (task 172);
	// boot snapshot — the agent reads it at construction, restart to apply.
	ExperimentalFeedbackNudge bool `json:"experimentalFeedbackNudge"`
	// ExperimentalTodoSidebar moves the todo list into the right dock (task 259);
	// the frontend snapshots it at boot, so a change needs a restart.
	ExperimentalTodoSidebar bool `json:"experimentalTodoSidebar"`
	// Task 826: the two hover-to-expand switches, rendered in this view too —
	// a view that omits a switch reads it as permanently off (81/123 lesson).
	ExperimentalSidebarHoverLeft  bool `json:"experimentalSidebarHoverLeft"`
	ExperimentalSidebarHoverRight bool `json:"experimentalSidebarHoverRight"`
	// 任务 940: composer permission-tier picker form gate, rendered in this
	// view too (81/123 two-view lesson); pure frontend gate, no restart needed.
	ExperimentalApprovalSelect bool `json:"experimentalApprovalSelect"`
	// 任务 959 ①: transcript markdown-table re-flow gate (off = wide-table
	// horizontal scroll unchanged, on = cells wrap to the pane width).
	// Rendered in both views for the 81/123 two-view lesson; pure frontend
	// gate, settings save re-applies.
	ExperimentalTableWrap bool `json:"experimentalTableWrap"`
	// 任务 959 ②: composer split-pane send-target picker form gate (button
	// group vs compact dropdown). Rendered in both views for the 81/123
	// two-view lesson; pure frontend gate, settings save re-applies.
	ExperimentalSendTargetSelect bool `json:"experimentalSendTargetSelect"`
	// tl 1165: smooth streaming scroll follow gate; the frontend reads this
	// snapshot on every streaming tail write, so omitting it here would pin
	// the smooth follow off forever (two-view lesson). Pure frontend gate,
	// settings save re-applies.
	ExperimentalSmoothScrollFollow bool `json:"experimentalSmoothScrollFollow"`
	// tl1855：启动快照面 ExperimentalStartupSplash 字段随撤开关退役（遮罩恒
	// 显，件①；splash 不再读任何开关）。
	// 任务 1024: composer 草稿优化（改写按钮）lab switch, rendered in this view
	// too (81/123 two-view lesson, tl 1067 root cause). The field was missing
	// here, so every boot snapshot read serialized experimentalDraftRewrite as
	// JSON zero (false) and applyDesktopPreferences overwrote the true flag
	// with `?? false` — the wand button vanished even though the switch (full
	// Settings() view) read on. Pure frontend gate, settings save re-applies.
	ExperimentalDraftRewrite bool `json:"experimentalDraftRewrite"`
	// tl1544: 运行中编辑回溯重发 readback, rendered in this view too (81/123
	// two-view lesson); config-only flip, no restart needed.
	ExperimentalEditResend bool `json:"experimentalEditResend"`
	// tl1718: composer tools fold readback, rendered in this view too (81/123
	// two-view lesson) — the boot snapshot feeds applyLabFlags, so omitting it
	// here would pin the fold off forever.
	ExperimentalComposerToolsFold bool `json:"experimentalComposerToolsFold"`
	// 任务 686: the workflow visualization panel gate, rendered in this view
	// too (81/123 two-view lesson); pure frontend gate, no restart needed.
	// tl1454: user workflow templates, rendered in this view too (81/123).
	// tl2053 B1：experimentalSubagentPanel 视图字段随页移除退役（面板恒开）。
	// tl2053 B3：experimentalSessionWall 视图字段随撤开关退役（图墙恒开）。
	// ExperimentalPromptHistoryPicker gates the composer history picker plus
	// the narrowed ArrowUp trigger (task 261); boot snapshot - restart to apply.
	ExperimentalPromptHistoryPicker bool `json:"experimentalPromptHistoryPicker"`
	// ExperimentalTabCompress gates the tab-strip adaptive compression (task
	// 506); the frontend re-applies it on settings save, no restart needed.
	ExperimentalTabCompress bool `json:"experimentalTabCompress"`
	// ExperimentalHeartbeatBackground is the heartbeat background mode (task
	// 742, default false); the engine reads the switch at call time.
	ExperimentalHeartbeatBackground bool `json:"experimentalHeartbeatBackground"`
	// tl2053 B1：experimentalSubagentDetail 视图字段随页移除退役（恒走增强形态）。
	// TabPermissionIndicator is the resolved tab permission indicator setting
	// (task 651): badge (default) | off | background. The frontend re-applies
	// it on settings save, no restart needed.
	TabPermissionIndicator string `json:"tabPermissionIndicator"`
	// tl1901：Task 342 CDP endpoint 开关读数随开关恢复回归（ships off；boot
	// 条件武装——desktop/cdp_debug_port.go 承载安全姿态，「设置 → 本地服务」
	// 页承载设置行，experimentalCDPDebugPort）。双视图同载（81/123 教训）。
	// Task 385a: lab 「回答风格」 gate + persisted [agent] output_style readback.
	ExperimentalCDPDebugPort  bool   `json:"experimentalCDPDebugPort"`
	ExperimentalOutputStyleUI bool   `json:"experimentalOutputStyleUI"`
	OutputStyle               string `json:"outputStyle"`
	// tl2061：CDP 端口偏好读数（0=随机回环端口（默认=现行为），1-65535=固定
	// 回环端口；重启生效）。双视图同载（81/123；包143 拆包丢失补回判例）。
	CDPDebugPort int `json:"cdpDebugPort"`
	// tl2493：resident ACP listener 配置读数（双视图同载，注释见根视图）。
	ExperimentalACPListen bool `json:"experimentalACPListen"`
	ACPListenPort         int  `json:"acpListenPort"`
	// Task 265 lab intake: nil-means-on switches, resolved server-side.
	ExperimentalCompactionParallel bool `json:"experimentalCompactionParallel"`
	ExperimentalContextBudget      bool `json:"experimentalContextBudget"`
	ExperimentalResearchBudget     bool `json:"experimentalResearchBudget"`
	ExperimentalQuestionSearch     bool `json:"experimentalQuestionSearch"`
	// tl2053 B1：experimentalSubagentTps 视图字段随页移除退役（读数恒显）。
	ExperimentalCompletionSummary bool `json:"experimentalCompletionSummary"`
	ExperimentalQuickCommands     bool `json:"experimentalQuickCommands"`
	// tl1787 件⑤/A: ranges 主动局部压缩族读数（与上一个 struct 同字段集）。
	ExperimentalRangesCompact bool `json:"experimentalRangesCompact"`
	// tl1787 续作: pre-repair 分叉后台元信息拼接开关读数（实验档默认关）。
	ExperimentalPrepairAutosplice bool `json:"experimentalPrepairAutosplice"`
	// tl2024: checkpoint 外部改动漂移检测开关读数（实验档默认关，读侧提示）。
	ExperimentalCheckpointDrift    bool `json:"experimentalCheckpointDrift"`
	ExperimentalModelRangesCompact bool `json:"experimentalModelRangesCompact"`
	ModelRangesFoldWindowMinutes   int  `json:"modelRangesFoldWindowMinutes"`
	ModelRangesFoldWindowMax       int  `json:"modelRangesFoldWindowMax"`
	// tl1957/tl1992: 与上一个 struct 同字段集（双视图同载，81/123 教训）。
	RangesFoldThresholdTokens int `json:"rangesFoldThresholdTokens"`
	RangesVetoCooldownTurns   int `json:"rangesVetoCooldownTurns"`
	// Task 588: the snippets ride the boot snapshot alongside the gate —
	// without them applyDesktopPreferences re-filled the composer state with
	// an empty list on every restart (gate on, entry gone) until a settings
	// save happened to refill it from the full Settings view.
	QuickCommands []config.QuickCommandEntry `json:"quickCommands,omitempty"`
	// Task 231: managed-path pre-approval — master switch + four independent
	// checkboxes (all default false; autopilot-only effect, 铁律 2).
	ExperimentalPreapproveManagedPaths bool `json:"experimentalPreapproveManagedPaths"`
	PreapproveSkills                   bool `json:"preapproveSkills"`
	PreapproveHooks                    bool `json:"preapproveHooks"`
	PreapproveSessionStores            bool `json:"preapproveSessionStores"`
	PreapproveBashEscape               bool `json:"preapproveBashEscape"`
	// Task 192: active-tab residency policy (default false; 铁律 2).
	ExperimentalActiveTabResident bool `json:"experimentalActiveTabResident"`
	// Task 575: heavy-bash write guard under optimistic_write (default false;
	// 铁律 2). Task 815: settings-view mirror for the lab optimistic-parallel
	// card entry.
	ExperimentalBashHeavyGuard bool `json:"experimentalBashHeavyGuard"`
	// tl-1166: reasoning-only final repair (B continuation reminder + C
	// fallback body). Readback is the RESOLVED gate (config nil = on), so the
	// toggle always writes an explicit value.
	ReasoningOnlyContinuation bool `json:"reasoningOnlyContinuation"`
	// ExperimentalFullAccess is the full-access (yolo) lab switch (task 257).
	ExperimentalFullAccess bool `json:"experimentalFullAccess"`
	// ExperimentalToolOptimizations is the task-603 工具优化 family switch
	// (edit readBack + evidence gate linkage + task-915 multi_edit injection);
	// boot snapshot, restart to apply. Task 915: *bool — nil (key absent)
	// reaches the panel as null so the frontend shows the default-on state
	// (?? true) and materializes it by writing true; explicit false stays false.
	// 任务 943：族拆两键后本键只管 readBack 面。
	ExperimentalToolOptimizations *bool `json:"experimentalToolOptimizations"`
	// ExperimentalMultiEditInjection is the task-943 split of the 工具优化
	// family: alone decides whether multi_edit joins the model-visible tools.
	// *bool — nil (key absent) falls back to the family key on the Go side
	// (migration: legacy family-on configs keep the injection face) and the
	// panel renders the same fallback chain.
	ExperimentalMultiEditInjection *bool `json:"experimentalMultiEditInjection"`
	// Task 789: relaxed edit evidence gate, 工具优化 family companion (default
	// false; 铁律 2). Task 815: settings-view mirror for the unified
	// registration window.
	ExperimentalEditEvidenceRelaxed bool `json:"experimentalEditEvidenceRelaxed"`
	// tl-1218: the three multi_edit enhancement switches, 工具优化 family
	// members (all default false; restart to apply).
	ExperimentalMultiEditErrorDetail    bool `json:"experimentalMultiEditErrorDetail"`
	ExperimentalMultiEditEvidenceNarrow bool `json:"experimentalMultiEditEvidenceNarrow"`
	ExperimentalMultiEditSkipFailed     bool `json:"experimentalMultiEditSkipFailed"`
	// ExperimentalTraceAsState exposes Trace-as-State compaction (task 60).
	ExperimentalTraceAsState bool `json:"experimentalTraceAsState"`
	ExperimentalPerfMonitor  bool `json:"experimentalPerfMonitor"`
	// tl1835：goalMode 激活确认弹窗开关 + 默认 goal token 预算 readback
	// （裸 token；UI 层按 M 换算显示，0=未配置=tl1312 默认 2M 语义）。
	GoalBudgetConfirm bool `json:"goalBudgetConfirm"`
	GoalTokenBudget   int  `json:"goalTokenBudget"`
	// Task 501: threshold-triggered heap snapshot switch readback.
	ExperimentalHeapHighProfile bool `json:"experimentalHeapHighProfile"`
	PerfMonitorIntervalSeconds  int  `json:"perfMonitorIntervalSeconds"`
	// Task 528: heap-high trigger threshold readback (MiB; 0 = built-in
	// default 6GB). Boot snapshot: the trigger is built once at monitor boot.
	PerfMonitorHeapHighThresholdMB int `json:"perfMonitorHeapHighThresholdMB"`
	// tl2164: 60s heap-pool rolling size readback (0 = built-in default 15).
	// Boot snapshot: the prune loop is built once at monitor boot.
	PerfMonitorHeapKept        int `json:"perfMonitorHeapKept"`
	SessionCollabHopLimit      int `json:"sessionCollabHopLimit"`
	DetachedIdleReleaseMinutes int `json:"detachedIdleReleaseMinutes"`
	// GCPercent is the tl1286 GC-strategy dial readback (0 config renders as
	// the effective 100; hot-applied by SetGCPercent).
	GCPercent int `json:"gcPercent"`
	// tl 1097: 告警日志（WARN/ERROR）时间/大小档位读数（0 = 内置默认 7 天 /
	// 100MB；-1 = 永久 / 无限制）。全量日志不受此两项影响。
	DesktopAlertLogRetentionDays int `json:"desktopAlertLogRetentionDays"`
	DesktopAlertLogMaxTotalMB    int `json:"desktopAlertLogMaxTotalMB"`
	// ExperimentalAutoLoadOlder exposes the scroll-driven history trigger (fork
	// task 160). The runtime flag lives on [agent]; this view mirrors it.
	ExperimentalAutoLoadOlder bool `json:"experimentalAutoLoadOlder"`
	// Task 449: merged orphan switch (mirror of [agent]; folds the task 244
	// B5 lease reclaim + B4 recovery sweep into one key).
	ExperimentalOrphanHandling bool `json:"experimentalOrphanHandling"`
	// tl1816: the task-517 master switch retired — the settings view no longer
	// carries it (see the startup view twin above).
	// Task 722: fine-grained sub-switch overrides (nil = JSON null = absent
	// from config, reads off after the tl1816 master retirement; both-views
	// lesson applies to the override face too).
	SafetyIdleTerminate    *bool `json:"safetyIdleTerminate"`
	SafetyLoopStreakNote   *bool `json:"safetyLoopStreakNote"`
	SafetyEventWaitRecheck *bool `json:"safetyEventWaitRecheck"`
	// 任务 895: sentinel 穿透封堵实验开关的生效值（both-views：启动快照与
	// 设置快照同字段，缺 UI 读到 undefined=关 是「开不了」根因）。
	SentinelPenetrationGuard bool `json:"sentinelPenetrationGuard"`
	// tl1923: [sentinel].disabled_rules 集合只读回读（both-views 同款：启动
	// 快照与设置快照同字段；空集合 = 未禁用任何硬底线规则）。
	SentinelDisabledRules []string `json:"sentinelDisabledRules,omitempty"`
	// CollabInboxMerge exposes the inbox drain merge tri-state (task 221):
	// off | same_sender | all. The runtime value lives on [agent].
	CollabInboxMerge string `json:"collabInboxMerge"`
	// CollabGuidanceMerge exposes the guidance shelf's manual merge-next
	// button (task 153). The runtime flag lives on [agent].
	CollabGuidanceMerge bool `json:"collabGuidanceMerge"`
	// Task 173: the collaboration panel gates (settings → 实验特性 → 跨会话通信).
	SessionCollabAllowDelete       bool `json:"sessionCollabAllowDelete"`
	SessionCollabAllowRequireReply bool `json:"sessionCollabAllowRequireReply"`
	SessionCollabAllowReadTail     bool `json:"sessionCollabAllowReadTail"`
	SessionCollabAllowCreate       bool `json:"sessionCollabAllowCreate"`
	SessionCollabAllowSteer        bool `json:"sessionCollabAllowSteer"`
	SessionCollabBackground        bool `json:"sessionCollabBackground"`
	SessionCollabDailySendLimit    int  `json:"sessionCollabDailySendLimit"`
	// Task 530: the turn-closure reply reminder dial (single source = [agent];
	// boot snapshot, restart to apply).
	SessionCollabReplyNudge bool `json:"sessionCollabReplyNudge"`
	// Task 309: mailbox defaults for talk_to_session.
	SessionCollabMailIdempotentDefault bool   `json:"sessionCollabMailIdempotentDefault"`
	SessionCollabMailReceiptDefault    bool   `json:"sessionCollabMailReceiptDefault"`
	SessionCollabDefaultDelivery       string `json:"sessionCollabDefaultDelivery"`
	// Task 225: cascade approval to the autopilot parent (config lands in the
	// same panel; the checkbox ships with it).
	ExperimentalCascadeApproval bool `json:"experimentalCascadeApproval"`
	// Task 242: fallback model switch + target.
	ExperimentalFallbackModel bool   `json:"experimentalFallbackModel"`
	FallbackModel             string `json:"fallbackModel"`
	// 任务 707/tl2002: the cold-compaction target (switch retired, 常驻化).
	CompactModel string `json:"compactModel"`
	// Task 318: lab internal optimizations (three switches default off).
	ExperimentalHighSpeedModel      bool `json:"experimentalHighSpeedModel"`
	ExperimentalProactiveCompact    bool `json:"experimentalProactiveCompact"`
	ProactiveCompactCooldownMinutes int  `json:"proactiveCompactCooldownMinutes"`
	// tl2053 B2：experimentalComposerDraft/SelectionActions 视图字段随页移除
	// 退役（草稿恒持久化、悬浮卡恒开——task 514 的「开不了」教训面随键退役）。
	// tl1817: MiMo TTS gate rides the boot snapshot like task 514 — without
	// it the frontend speak gate resets to off on every restart while the
	// settings switch keeps reading on.
	ExperimentalMimoTts bool `json:"experimentalMimoTts"`
	// tl2473: generate_image tool registration gate (boot snapshot).
	ExperimentalImageGen bool `json:"experimentalImageGen"`
	// tl2528: generate_speech tool registration gate (boot snapshot).
	ExperimentalTTS bool `json:"experimentalTts"`
	// Task 297: cold-cache compact pass knobs (lab storage cost card).
	ExperimentalColdCacheCompact bool  `json:"experimentalColdCacheCompact"`
	ColdCacheCompactMinBytes     int64 `json:"coldCacheCompactMinBytes"`
	ColdCacheCompactIdleMinutes  int   `json:"coldCacheCompactIdleMinutes"`
	// tl1378: curate_context fine-grained tier (boot snapshot).
	ExperimentalCurateContext bool `json:"experimentalCurateContext"`
	// tl1378: review-hint prompt layer (boot snapshot).
	ExperimentalReviewHint bool `json:"experimentalReviewHint"`
	// tl2493：ExperimentalLocalServer 视图字段随入口常显退役（页面恒显）。

	// Task 161: transcript cache tuning (max resident tab states + the two
	// transcript budgets). Applied by the frontend on startup; changes take
	// effect after a restart.
	MaxCachedTabs           int    `json:"maxCachedTabs"`
	HistoryBodyBudgetMb     int    `json:"historyBodyBudgetMb"`
	MarkdownBudgetMb        int    `json:"markdownBudgetMb"`
	ExperimentalCacheTuning bool   `json:"experimentalCacheTuning"`
	CheckUpdates            bool   `json:"checkUpdates"`
	UpdateChannel           string `json:"updateChannel"`
	ConversationWidth       string `json:"conversationWidth,omitempty"`
	// tl1741：Autopilot 偏好镜像随撤开关退役——会话级自动驾驶状态走
	// tab 会话态，不再读 [desktop] 偏好。
	// ConfigWarnings report in-memory recovery without rewriting user/project files.
	ConfigWarnings         []string `json:"configWarnings,omitempty"`
	ConfigWarningsRevision uint64   `json:"configWarningsRevision"`
	ConfigPath             string   `json:"configPath,omitempty"`
}

// AlertLogUsageView is the JSON payload for AlertLogUsage.
type AlertLogUsageView struct {
	Bytes int64  `json:"bytes"`
	Files int    `json:"files"`
	Dir   string `json:"dir"`
}

type BotConnectionView struct {
	ID               string                            `json:"id"`
	Provider         string                            `json:"provider"`
	Domain           string                            `json:"domain"`
	Label            string                            `json:"label"`
	Enabled          bool                              `json:"enabled"`
	Status           string                            `json:"status"`
	Model            string                            `json:"model"`
	ToolApprovalMode string                            `json:"toolApprovalMode"`
	WorkspaceRoot    string                            `json:"workspaceRoot"`
	Access           BotAccessView                     `json:"access"`
	Credential       BotConnectionCredentialView       `json:"credential"`
	SessionMappings  []BotConnectionSessionMappingView `json:"sessionMappings"`
	LastError        string                            `json:"lastError"`
	CreatedAt        string                            `json:"createdAt"`
	UpdatedAt        string                            `json:"updatedAt"`
}

// SandboxView is the Settings panel's sandbox surface. The shell fields
// separate three states: the configured preference (Shell), what the live
// controller bound (EffectiveShell), and what a reload would pick now
// (ResolvedShell) — ShellReloadRequired marks the divergence.
type SandboxView struct {
	Bash                   string                  `json:"bash"`
	Network                bool                    `json:"network"`
	WorkspaceRoot          string                  `json:"workspaceRoot"`
	AllowWrite             []string                `json:"allowWrite"`
	OptimisticWrite        bool                    `json:"optimisticWrite"`
	EffectiveWorkspaceRoot string                  `json:"effectiveWorkspaceRoot"`
	EffectiveWriteRoots    []string                `json:"effectiveWriteRoots"`
	Shell                  string                  `json:"shell"` // [tools.shell] prefer: auto|bash|powershell|pwsh
	EffectiveShell         string                  `json:"effectiveShell,omitempty"`
	ResolvedShell          string                  `json:"resolvedShell,omitempty"`
	ShellReloadRequired    bool                    `json:"shellReloadRequired"`
	ShellCapabilities      []ShellCapabilityView   `json:"shellCapabilities"`
	GitCapability          *ShellCapabilityView    `json:"gitCapability,omitempty"`
	ShellInstallAction     *ShellInstallActionView `json:"shellInstallAction,omitempty"`
	ShellRepairGuidance    *RepairGuidanceView     `json:"shellRepairGuidance,omitempty"`
	GitRepairGuidance      *RepairGuidanceView     `json:"gitRepairGuidance,omitempty"`
}

type BotConnectionCredentialView struct {
	AppID        string `json:"appId"`
	AppSecretEnv string `json:"appSecretEnv"`
	AccountID    string `json:"accountId"`
	TokenEnv     string `json:"tokenEnv"`
	SecretSet    bool   `json:"secretSet"`
}

type BotConnectionSessionMappingView struct {
	RemoteID      string `json:"remoteId"`
	SessionID     string `json:"sessionId"`
	SessionSource string `json:"sessionSource"`
	ChatType      string `json:"chatType"`
	UserID        string `json:"userId"`
	ThreadID      string `json:"threadId"`
	Scope         string `json:"scope"`
	WorkspaceRoot string `json:"workspaceRoot"`
	UpdatedAt     string `json:"updatedAt"`
}

// ShellCapabilityView is one discovered interpreter for the settings surface:
// whether it is usable, where it lives, how it was found, and why not when
// unavailable. Purely informational — resolution goes through ResolveShell.
type ShellCapabilityView struct {
	ID        string `json:"id"`
	Variant   string `json:"variant,omitempty"`
	Available bool   `json:"available"`
	Path      string `json:"path,omitempty"`
	Source    string `json:"source,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

// ShellInstallActionView describes Windows manual repair guidance. It remains
// shaped as an action for Wails compatibility, but Available is false and Mode
// is always "manual". Nil on macOS and Linux, which use repair guidance.
type ShellInstallActionView struct {
	ID        string `json:"id"`
	Mode      string `json:"mode"`
	Available bool   `json:"available"`
	ManualURL string `json:"manualUrl,omitempty"`
}

// RepairGuidanceView is a read-only repair hint for platforms where
// Reasonix must not run the system package manager. Command is an allowlisted,
// copy-only suggestion; it is never passed to a shell by the desktop backend.
type RepairGuidanceView struct {
	Manager string `json:"manager"`
	Command string `json:"command,omitempty"`
}
