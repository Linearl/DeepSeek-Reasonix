package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/gctune"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/errgroup"

	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/bot"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/netclient"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/sentinel"
)

// settings_app.go is the desktop Settings panel's command surface: it reads the
// resolved config and applies edits through internal/config/edit.go (the
// purpose-built mutation API), then rebuilds the controller so the change takes
// effect live — the same snapshot→reload→resume pattern as SetModel. Secrets are
// the exception: they go to Reasonix's global .env (upsertDotEnv), since config
// stores only the env-var name, not the key.

// read

// sentinelPenetrationGuardForView 解析任务 895 穿透封堵开关的生效值供设置
// 快照回读：显式 [sentinel] penetration_guard 优先，缺省跟随
// sentinel.PenetrationGuardDefault（与 boot 装配同一事实源）。
func sentinelPenetrationGuardForView(cfg *config.Config) bool {
	if cfg.Sentinel.PenetrationGuard != nil {
		return *cfg.Sentinel.PenetrationGuard
	}
	return sentinel.PenetrationGuardDefault
}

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

const (
	providerPresetStatusAvailable         = "available"
	providerPresetStatusInstalled         = "installed"
	providerPresetStatusPartial           = "partial"
	providerPresetStatusInstalledModified = "installed_modified"
	providerPresetStatusNameConflict      = "name_conflict"
	providerPresetStatusSimilarExisting   = "similar_existing"
)

type ProviderModelOverrideView struct {
	Model             string   `json:"model"`
	ReasoningProtocol string   `json:"reasoningProtocol"`
	Thinking          string   `json:"thinking"`
	SupportedEfforts  []string `json:"supportedEfforts"`
	DefaultEffort     string   `json:"defaultEffort"`
	Vision            *bool    `json:"vision"`
	Audio             *bool    `json:"audio"`
	Video             *bool    `json:"video"`
	ContextWindow     int      `json:"contextWindow,omitempty"`
	MaxOutputTokens   int      `json:"maxOutputTokens,omitempty"`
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
	// Task 495: subagent panel package (dock tab + ended-card collapse);
	// boot snapshot, restart to apply.
	ExperimentalSubagentPanel bool `json:"experimentalSubagentPanel"`
	// Task 505: session graph wall (palette 跳转会话 entry + grid wall);
	// boot snapshot, restart to apply.
	ExperimentalSessionWall bool `json:"experimentalSessionWall"`
	// Task 261: composer history-navigation safety (clock picker + narrowed
	// ArrowUp); boot snapshot, restart to apply.
	ExperimentalPromptHistoryPicker bool `json:"experimentalPromptHistoryPicker"`
	// Task 506: tab-strip adaptive compression (tiered width once >8 tabs);
	// the settings save re-applies the snapshot, no restart needed.
	ExperimentalTabCompress bool `json:"experimentalTabCompress"`
	// Task 742: heartbeat background mode (default false); the engine reads
	// the switch at call time, so the next scheduled run applies it.
	ExperimentalHeartbeatBackground bool `json:"experimentalHeartbeatBackground"`
	// Task 507: subagent detail view (row click → read-only in-dock detail +
	// back); off keeps the inline preview + widen affordance; the settings
	// save re-applies the snapshot, no restart needed.
	ExperimentalSubagentDetail bool `json:"experimentalSubagentDetail"`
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
	ExperimentalSubagentTps        bool `json:"experimentalSubagentTps"`
	ExperimentalCompletionSummary  bool `json:"experimentalCompletionSummary"`
	ExperimentalQuickCommands      bool `json:"experimentalQuickCommands"`
	// tl1787 件⑤/A: tl1397/tl1419 ranges 主动局部压缩族的设置面读数（此前只有
	// config 键与 Go 渲染表登记，无 desktop 快照字段=设置页无处读值）。
	ExperimentalRangesCompact bool `json:"experimentalRangesCompact"`
	// tl1787 续作: pre-repair 分叉后台元信息拼接开关读数（实验档默认关）。
	ExperimentalPrepairAutosplice  bool `json:"experimentalPrepairAutosplice"`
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
	// 页承载设置行，experimentalCDPDebugPort）。双视图同载（81/123 教训：
	// 缺任一视图的 readback 都会把该行钉死在关）。
	// Task 385a: lab 「回答风格」 gate (default false; 铁律 2) plus the persisted
	// [agent] output_style value the selector reads back.
	ExperimentalCDPDebugPort  bool   `json:"experimentalCDPDebugPort"`
	ExperimentalOutputStyleUI bool   `json:"experimentalOutputStyleUI"`
	OutputStyle               string `json:"outputStyle"`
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
	// ExperimentalLifecycleNoiseGate is the task-377 crash-report noise
	// triage; the gate is read once at startup diagnostics, restart to apply.
	ExperimentalLifecycleNoiseGate bool `json:"experimentalLifecycleNoiseGate"`
	ExperimentalLocalServer        bool `json:"experimentalLocalServer"`
	ExperimentalTraceAsState       bool `json:"experimentalTraceAsState"`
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
	// 任务 1069：模型提前结束判定器续轮提醒（stalled_intent_nudge，117 首落地，
	// 本件补实验室设置页入口）。
	StalledIntentNudge      bool `json:"stalledIntentNudge"`
	ExperimentalPerfMonitor bool `json:"experimentalPerfMonitor"`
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
	// 任务 1070: Standard 流续跑总闸 readback. Boot snapshot; the settings save
	// re-applies it (config + live controller mirror), so a flip shows without
	// a restart.
	StandardContinuation bool `json:"standardContinuation"`
	// tl 1105: 中断自动续轮 readback. Same snapshot shape: the settings save
	// re-applies it (config + live controller mirror), so a flip shows without
	// a restart.
	InterruptedAutoResume bool `json:"interruptedAutoResume"`
	// Task 979: capability-group disclosure layer readback (tasks 953/954/955
	// shared switch: use_capability group rows + group cards, session_hub L0
	// aggregation entry, standing-directory group attribution). Boot snapshot.
	ExperimentalCapabilityGroups bool `json:"experimentalCapabilityGroups"`
	// Task 501: threshold-triggered heap snapshot switch readback.
	ExperimentalHeapHighProfile bool `json:"experimentalHeapHighProfile"`
	PerfMonitorIntervalSeconds  int  `json:"perfMonitorIntervalSeconds"`
	// Task 528: heap-high trigger threshold readback (MiB; 0 = built-in
	// default 6GB) for the settings-panel numeric input. Boot snapshot.
	PerfMonitorHeapHighThresholdMB int `json:"perfMonitorHeapHighThresholdMB"`
	SessionCollabHopLimit          int `json:"sessionCollabHopLimit"`
	DetachedIdleReleaseMinutes     int `json:"detachedIdleReleaseMinutes"`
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
	ExperimentalComposerDraft       bool `json:"experimentalComposerDraft"`
	ExperimentalSelectionActions    bool `json:"experimentalSelectionActions"`
	// tl1817: read-aloud MiMo TTS transport gate (interactionPresentation lab
	// member; default off = system speechSynthesis unchanged).
	ExperimentalMimoTts bool `json:"experimentalMimoTts"`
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
	// ExperimentalSubagentPanel gates the subagent panel package (task 495);
	// the frontend snapshots it at boot, so a change needs a restart.
	ExperimentalSubagentPanel bool `json:"experimentalSubagentPanel"`
	// ExperimentalSessionWall gates the session graph wall (task 505);
	// the frontend snapshots it at boot, so a change needs a restart.
	ExperimentalSessionWall bool `json:"experimentalSessionWall"`
	// ExperimentalPromptHistoryPicker gates the composer history picker plus
	// the narrowed ArrowUp trigger (task 261); boot snapshot - restart to apply.
	ExperimentalPromptHistoryPicker bool `json:"experimentalPromptHistoryPicker"`
	// ExperimentalTabCompress gates the tab-strip adaptive compression (task
	// 506); the frontend re-applies it on settings save, no restart needed.
	ExperimentalTabCompress bool `json:"experimentalTabCompress"`
	// ExperimentalHeartbeatBackground is the heartbeat background mode (task
	// 742, default false); the engine reads the switch at call time.
	ExperimentalHeartbeatBackground bool `json:"experimentalHeartbeatBackground"`
	// ExperimentalSubagentDetail gates the subagent detail view (task 507);
	// the frontend re-applies it on settings save, no restart needed.
	ExperimentalSubagentDetail bool `json:"experimentalSubagentDetail"`
	// TabPermissionIndicator is the resolved tab permission indicator setting
	// (task 651): badge (default) | off | background. The frontend re-applies
	// it on settings save, no restart needed.
	TabPermissionIndicator string `json:"tabPermissionIndicator"`
	// tl1901：Task 342 CDP endpoint 开关读数随开关恢复回归（ships off；boot
	// 条件武装——desktop/cdp_debug_port.go 承载安全姿态，「设置 → 本地服务」
	// 页承载设置行，experimentalCDPDebugPort）。双视图同载（81/123 教训：
	// 缺任一视图的 readback 都会把该行钉死在关）。
	// Task 385a: lab 「回答风格」 gate (default false; 铁律 2) plus the persisted
	// [agent] output_style value the selector reads back.
	ExperimentalCDPDebugPort  bool   `json:"experimentalCDPDebugPort"`
	ExperimentalOutputStyleUI bool   `json:"experimentalOutputStyleUI"`
	OutputStyle               string `json:"outputStyle"`
	// Task 265 lab intake: nil-means-on switches, resolved server-side.
	ExperimentalCompactionParallel bool `json:"experimentalCompactionParallel"`
	ExperimentalContextBudget      bool `json:"experimentalContextBudget"`
	ExperimentalResearchBudget     bool `json:"experimentalResearchBudget"`
	ExperimentalQuestionSearch     bool `json:"experimentalQuestionSearch"`
	ExperimentalSubagentTps        bool `json:"experimentalSubagentTps"`
	ExperimentalCompletionSummary  bool `json:"experimentalCompletionSummary"`
	ExperimentalQuickCommands      bool `json:"experimentalQuickCommands"`
	// tl1787 件⑤/A: ranges 主动局部压缩族读数（与上一个 struct 同字段集）。
	ExperimentalRangesCompact bool `json:"experimentalRangesCompact"`
	// tl1787 续作: pre-repair 分叉后台元信息拼接开关读数（实验档默认关）。
	ExperimentalPrepairAutosplice  bool `json:"experimentalPrepairAutosplice"`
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
	// 任务 1069：模型提前结束判定器续轮提醒（stalled_intent_nudge）readback。
	// 该键原为纯 TOML（117），本件补实验室设置页入口后纳入 SettingsView。
	StalledIntentNudge      bool `json:"stalledIntentNudge"`
	ExperimentalPerfMonitor bool `json:"experimentalPerfMonitor"`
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
	SessionCollabHopLimit          int `json:"sessionCollabHopLimit"`
	DetachedIdleReleaseMinutes     int `json:"detachedIdleReleaseMinutes"`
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
	ExperimentalComposerDraft       bool `json:"experimentalComposerDraft"`
	// Task 514: selection quick-actions gate (task 369) rides the same boot
	// snapshot. This view missing the field is the "开不了" root cause: every
	// restart fed the frontend store an undefined flag (= off) while the
	// settings switch — reading the full Settings() view — still showed on.
	ExperimentalSelectionActions bool `json:"experimentalSelectionActions"`
	// tl1817: MiMo TTS gate rides the boot snapshot like task 514 — without
	// it the frontend speak gate resets to off on every restart while the
	// settings switch keeps reading on.
	ExperimentalMimoTts bool `json:"experimentalMimoTts"`
	// Task 297: cold-cache compact pass knobs (lab storage cost card).
	ExperimentalColdCacheCompact bool  `json:"experimentalColdCacheCompact"`
	ColdCacheCompactMinBytes     int64 `json:"coldCacheCompactMinBytes"`
	ColdCacheCompactIdleMinutes  int   `json:"coldCacheCompactIdleMinutes"`
	// tl1378: curate_context fine-grained tier (boot snapshot).
	ExperimentalCurateContext bool `json:"experimentalCurateContext"`
	// tl1378: review-hint prompt layer (boot snapshot).
	ExperimentalReviewHint bool `json:"experimentalReviewHint"`
	// ExperimentalLocalServer exposes the Settings → 本地服务 page (task 130).
	ExperimentalLocalServer bool `json:"experimentalLocalServer"`
	// ExperimentalLifecycleNoiseGate is the task-377 crash-report noise
	// triage; the gate is read once at startup diagnostics, restart to apply.
	ExperimentalLifecycleNoiseGate bool `json:"experimentalLifecycleNoiseGate"`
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

// shadowingConfigPath returns the config file that outranks writePath for the
// workspace at root, or "" when writePath is the one in effect. A project
// reasonix.toml beats the user config, so settings written here would otherwise
// look ignored (#4333).
func shadowingConfigPath(writePath, root string) string {
	effective := config.SourcePathForRoot(root)
	if effective == "" || samePath(effective, writePath) {
		return ""
	}
	if abs, err := filepath.Abs(effective); err == nil {
		return abs
	}
	return effective
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	if runtime.GOOS == "windows" {
		return strings.EqualFold(filepath.Clean(absA), filepath.Clean(absB))
	}
	return filepath.Clean(absA) == filepath.Clean(absB)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func nonNilStringMap(m map[string]string) map[string]string {
	if m == nil {
		return map[string]string{}
	}
	return m
}

func nonNilAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}

func providerCredentialsRevision() string {
	return config.CredentialStoreRevision()
}

var providerStateFingerprintKey = func() []byte {
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		panic(fmt.Sprintf("initialize provider state fingerprint key: %v", err))
	}
	return key
}()

func providerModelCatalogFingerprint(p config.ProviderEntry) string {
	return providerModelCatalogFingerprintForCredentials(p, providerCredentialsRevision())
}

func providerModelCatalogFingerprintForCredentials(p config.ProviderEntry, credentialsRevision string) string {
	// This token crosses the Wails boundary, so key the digest instead of exposing
	// a reusable hash of header or credential-store metadata to the frontend.
	h := hmac.New(sha256.New, providerStateFingerprintKey)
	write := func(value string) {
		_, _ = fmt.Fprintf(h, "%d:", len(value))
		_, _ = h.Write([]byte(value))
	}
	write("provider-model-catalog-v1")
	write("name")
	write(p.Name)
	write("kind")
	write(p.Kind)
	write("base_url")
	write(p.BaseURL)
	write("models_url")
	write(p.ModelsURL)
	write(p.ChatURL)
	write(p.RequestURL)
	write(fmt.Sprintf("%t", p.NoProxy))
	write("api_key_env")
	write(p.APIKeyEnv)
	write("credentials_revision")
	write(credentialsRevision)
	write("auth_header")
	write(fmt.Sprintf("%t", p.AuthHeader))
	keys := make([]string, 0, len(p.Headers))
	for key := range p.Headers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	write("headers")
	write(fmt.Sprintf("%d", len(keys)))
	for _, key := range keys {
		write(key)
		write(p.Headers[key])
	}
	write("model")
	write(p.Model)
	write("models")
	write(fmt.Sprintf("%d", len(p.Models)))
	for _, model := range p.Models {
		write(model)
	}
	write("default")
	write(p.Default)
	write("vision")
	write(fmt.Sprintf("%t", p.Vision))
	write("vision_models")
	write(fmt.Sprintf("%d", len(p.VisionModels)))
	for _, model := range p.VisionModels {
		write(model)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func providerModelOverridesForView(overrides map[string]config.ProviderModelOverride, models []string) []ProviderModelOverrideView {
	if len(overrides) == 0 {
		return []ProviderModelOverrideView{}
	}
	modelSet := map[string]bool{}
	for _, model := range models {
		modelSet[model] = true
	}
	keys := make([]string, 0, len(overrides))
	for model := range overrides {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if len(modelSet) > 0 && !modelSet[model] {
			continue
		}
		keys = append(keys, model)
	}
	sort.Strings(keys)
	out := make([]ProviderModelOverrideView, 0, len(keys))
	for _, model := range keys {
		ov := overrides[model]
		out = append(out, ProviderModelOverrideView{
			Model:             model,
			ReasoningProtocol: ov.ReasoningProtocol,
			SupportedEfforts:  nonNil(ov.SupportedEfforts),
			DefaultEffort:     ov.DefaultEffort,
			Vision:            ov.Vision,
			Audio:             ov.Audio,
			Video:             ov.Video,
			ContextWindow:     ov.ContextWindow,
			MaxOutputTokens:   ov.MaxOutputTokens,
		})
	}
	return out
}

func providerModelOverridesForSave(overrides []ProviderModelOverrideView, models []string) map[string]config.ProviderModelOverride {
	if len(overrides) == 0 {
		return nil
	}
	modelSet := map[string]bool{}
	for _, model := range models {
		modelSet[model] = true
	}
	out := map[string]config.ProviderModelOverride{}
	for _, item := range overrides {
		model := strings.TrimSpace(item.Model)
		if model == "" || (len(modelSet) > 0 && !modelSet[model]) {
			continue
		}
		contextWindow := max(item.ContextWindow, 0)
		// tl1313（20261022 实锤）：输出上限 > 模型上下文窗口 ⇒ 每笔请求超窗
		// 400 ⇒ 回退全量投影。设置写入是最后一道闸：弹窗校验挡得住 UI 路径，
		// 直改配置/API 路径由这里按窗口钳制（-1 = 不下发可选限制，不钳）。
		maxOutputTokens := item.MaxOutputTokens
		if maxOutputTokens > 0 && contextWindow > 0 && maxOutputTokens > contextWindow {
			maxOutputTokens = contextWindow
		}
		ov := config.ProviderModelOverride{
			ReasoningProtocol: strings.TrimSpace(item.ReasoningProtocol),
			SupportedEfforts:  nonNil(item.SupportedEfforts),
			DefaultEffort:     strings.TrimSpace(item.DefaultEffort),
			Vision:            item.Vision,
			Audio:             item.Audio,
			Video:             item.Video,
			ContextWindow:     contextWindow,
			MaxOutputTokens:   maxOutputTokens,
		}
		if strings.TrimSpace(ov.ReasoningProtocol) == "" && len(ov.SupportedEfforts) == 0 && strings.TrimSpace(ov.DefaultEffort) == "" && ov.Vision == nil && ov.Audio == nil && ov.Video == nil && ov.ContextWindow == 0 && ov.MaxOutputTokens == 0 {
			continue
		}
		out[model] = ov
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func desktopModelRefsProvider(c *config.Config, ref, name string) bool {
	if config.ModelRefsProvider(ref, name) {
		return true
	}
	if e, ok := c.ResolveModel(ref); ok {
		return e.Name == name
	}
	return false
}

func officialProviderHost(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func officialProviderKindFromEntry(p config.ProviderEntry) string {
	host := officialProviderHost(p.BaseURL)
	switch config.CanonicalDesktopOfficialProviderName(p.Name) {
	case "deepseek":
		if host == "api.deepseek.com" {
			return "deepseek"
		}
	}
	return ""
}

func isOfficialBuiltInProvider(p config.ProviderEntry) bool {
	return officialProviderKindFromEntry(p) != ""
}

func providerAccessSet(names []string) map[string]bool {
	out := map[string]bool{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name != "" {
			out[name] = true
		}
	}
	return out
}

func addProviderAccess(c *config.Config, names ...string) {
	seen := providerAccessSet(c.Desktop.ProviderAccess)
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		c.Desktop.ProviderAccess = append(c.Desktop.ProviderAccess, name)
		seen[name] = true
	}
}

func removeProviderAccess(c *config.Config, names ...string) {
	remove := providerAccessSet(names)
	if len(remove) == 0 {
		return
	}
	out := c.Desktop.ProviderAccess[:0]
	for _, name := range c.Desktop.ProviderAccess {
		if !remove[name] {
			out = append(out, name)
		}
	}
	c.Desktop.ProviderAccess = out
}

// tl1780: 原 providerViewFromEntry → ForRoot → ForRootWithResolver →
// AndCredentials 四级直筒链压平——ForRootWithResolver 全仓零调用者（仅链内
// 上一级引用），ForRoot 唯一调用者即首层 providerViewFromEntry，两级中间层
// 均为纯转发（每层只补默认值 root="."、nil resolver、providerCredentials-
// Revision()），首层直调终层，语义逐层等价。终层保留（officialProviderViews
// 与 settings 主读路径直接使用）。
func providerViewFromEntry(p config.ProviderEntry, builtIn, added bool) ProviderView {
	return providerViewFromEntryForRootWithResolverAndCredentials(p, builtIn, added, ".", nil, providerCredentialsRevision())
}

func providerViewFromEntryForRootWithResolverAndCredentials(p config.ProviderEntry, builtIn, added bool, root string, resolver *config.CredentialResolver, credentialsRevision string) ProviderView {
	models := p.ChatModelList()
	visionModels := p.VisionModels
	visionModelsSet := p.Vision || p.VisionModels != nil
	if p.Vision {
		visionModels = models
	}
	if resolver == nil {
		resolver = config.NewCredentialResolverForRoot(root)
	}
	key := resolver.ResolveGlobalFirst(p.APIKeyEnv)
	requiresKey := p.RequiresAPIKey()
	visionCapability := "configurable"
	if !config.CanConfigureVision(&p) {
		visionCapability = "unsupported"
	}
	modelCapabilities := providerModelCapabilitiesForView(p, models)
	presetID, catalog, hasCatalog := config.CatalogForProviderEntry(&p)
	var catalogView *config.ProviderCatalog
	if hasCatalog {
		catalogView = &catalog
	}
	return ProviderView{
		DisplayName: &p.DisplayName, Hidden: &p.Hidden, Name: p.Name, PresetID: presetID, Catalog: catalogView, BuiltIn: builtIn, Added: added, Kind: p.Kind, BaseURL: p.BaseURL, ChatURL: p.ChatURL, RequestURL: p.RequestURL,
		Models: nonNil(models), VisionModels: nonNil(providerVisionModels(models, visionModels)), VisionModelsSet: visionModelsSet, VisionCapability: visionCapability, ModelsURL: p.ModelsURL, Default: p.DefaultModel(),
		HighSpeedModels:             nonNil(p.HighSpeedModels),
		APIKeyEnv:                   p.APIKeyEnv,
		Headers:                     nonNilStringMap(p.Headers),
		ExtraBody:                   nonNilAnyMap(p.ExtraBody),
		AuthHeader:                  p.AuthHeader,
		NoProxy:                     p.NoProxy,
		KeySet:                      key.Set,
		RequiresKey:                 requiresKey,
		Configured:                  !requiresKey || key.Set,
		KeySource:                   key.Source.Label,
		KeySourcePath:               key.Source.Path,
		BalanceURL:                  p.BalanceURL,
		ContextWindow:               p.ContextWindow,
		ReasoningProtocol:           p.ReasoningProtocol,
		Thinking:                    providerThinkingForSettings(p.Thinking),
		WebSearch:                   config.EffectiveIndependentWebSearch(&p),
		ServerWebSearchCapability:   (config.IsOfficialDeepSeekSearchEndpoint(&p) || config.HasServerWebSearchCapability(&p)),
		SupportedEfforts:            nonNil(p.SupportedEfforts),
		DefaultEffort:               p.DefaultEffort,
		ModelOverrides:              providerModelOverridesForView(p.ModelOverrides, models),
		ModelCapabilities:           modelCapabilities,
		RecommendedUpgradeAvailable: false, // Chat Completions is the default again; retain the legacy Wails field.
		ModelCatalogFingerprint:     providerModelCatalogFingerprintForCredentials(p, credentialsRevision),
	}
}

func providerModelCapabilitiesForView(p config.ProviderEntry, models []string) []ProviderModelCapabilityView {
	resolver := config.NewModelCapabilityResolver()
	out := make([]ProviderModelCapabilityView, 0, len(models))
	for _, model := range models {
		entry := p
		entry.Model = model
		capability := resolver.Resolve(&entry)
		out = append(out, modelCapabilityView(capability))
	}
	return out
}

func modelCapabilityView(capability config.ResolvedModelCapability) ProviderModelCapabilityView {
	modalities := make([]string, len(capability.InputModalities))
	for i, modality := range capability.InputModalities {
		modalities[i] = string(modality)
	}
	return ProviderModelCapabilityView{
		Model: capability.Model, InputModalities: modalities,
		State: string(capability.State), Source: string(capability.Source),
		AutomaticState: string(capability.AutomaticState), AutomaticSource: string(capability.AutomaticSource),
		ImageInputEnableAllowed: capability.ImageInputEnableAllowed, ImageInputBlockReason: capability.ImageInputBlockReason,
		AudioInputEnableAllowed: capability.AudioInputEnableAllowed, AudioInputBlockReason: capability.AudioInputBlockReason,
		VideoInputEnableAllowed: capability.VideoInputEnableAllowed, VideoInputBlockReason: capability.VideoInputBlockReason,
	}
}

func providerThinkingForSettings(thinking string) string {
	normalized := strings.ToLower(strings.TrimSpace(thinking))
	switch normalized {
	case "enabled", "disabled", "adaptive":
		return normalized
	default:
		return ""
	}
}

func officialProviderViews(added map[string]bool, pricingLanguage string) []ProviderView {
	return officialProviderViewsForRoot(added, pricingLanguage, ".")
}

func officialProviderViewsForRoot(added map[string]bool, pricingLanguage, root string) []ProviderView {
	return officialProviderViewsForRootWithResolver(added, pricingLanguage, root, nil)
}

func officialProviderViewsForRootWithResolver(added map[string]bool, pricingLanguage, root string, resolver *config.CredentialResolver) []ProviderView {
	var out []ProviderView
	if resolver == nil {
		resolver = config.NewCredentialResolverForRoot(root)
	}
	credentialsRevision := providerCredentialsRevision()
	for _, kind := range []string{"deepseek"} {
		entries, _, err := officialProviderTemplate(kind, pricingLanguage)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			out = append(out, providerViewFromEntryForRootWithResolverAndCredentials(entry, true, added[entry.Name], root, resolver, credentialsRevision))
		}
	}
	return out
}

func providerPresetViewsForRootWithResolver(cfg *config.Config, root string, resolver *config.CredentialResolver) []ProviderPresetView {
	if cfg == nil {
		cfg = &config.Config{}
	}
	if resolver == nil {
		resolver = config.NewCredentialResolverForRoot(root)
	}
	presets := config.CuratedProviderPresets()
	out := make([]ProviderPresetView, 0, len(presets))
	for _, preset := range presets {
		keyEnv := strings.TrimSpace(preset.KeyEnv)
		names := make([]string, 0, len(preset.Entries))
		models := make([]string, 0)
		modelSeen := map[string]bool{}
		requiresKey := false
		credentialRefs := map[string]bool{}
		for _, entry := range preset.Entries {
			if existing, ok := cfg.Provider(entry.Name); ok && (providerEntryCoreMatches(*existing, entry) || providerEntryBelongsToPreset(*existing, preset, entry)) {
				entry.APIKeyEnv = existing.APIKeyEnv
			}
			credentialRefs[entry.APIKeyEnv] = entry.RequiresAPIKey()
			if keyEnv == "" {
				keyEnv = strings.TrimSpace(entry.APIKeyEnv)
			}
			if entry.RequiresAPIKey() {
				requiresKey = true
			}
			name := strings.TrimSpace(entry.Name)
			if name != "" {
				names = append(names, name)
			}
			for _, model := range chatProviderModels(entry.ChatModelList()) {
				if modelSeen[model] {
					continue
				}
				modelSeen[model] = true
				models = append(models, model)
			}
		}
		key := config.CredentialResolution{}
		keysSet, configured := true, true
		for _, entry := range preset.Entries {
			if existing, ok := cfg.Provider(entry.Name); ok && (providerEntryCoreMatches(*existing, entry) || providerEntryBelongsToPreset(*existing, preset, entry)) {
				keyEnv = existing.APIKeyEnv
				break
			}
		}
		if keyEnv != "" {
			key = resolver.ResolveGlobalFirst(keyEnv)
		}
		for env, required := range credentialRefs {
			resolution := resolver.ResolveGlobalFirst(env)
			keysSet = keysSet && resolution.Set
			configured = configured && (!required || resolution.Set)
		}
		status, statusNames, missingNames := classifyProviderPresetStatus(cfg, preset)
		added := status == providerPresetStatusInstalled || status == providerPresetStatusInstalledModified || status == providerPresetStatusNameConflict
		out = append(out, ProviderPresetView{
			ID:                   preset.ID,
			Catalog:              config.CatalogForProviderPreset(preset),
			Label:                preset.Label,
			Description:          preset.Description,
			KeyEnv:               keyEnv,
			Recommended:          preset.Recommended,
			BillingMode:          preset.BillingMode,
			DisplayGroup:         preset.DisplayGroup,
			DisplaySection:       preset.DisplaySection,
			DisplayTier:          preset.DisplayTier,
			RouteKind:            preset.RouteKind,
			Optional:             preset.Optional,
			DisplayOrder:         preset.DisplayOrder,
			ProviderNames:        nonNil(names),
			Models:               nonNil(models),
			Added:                added,
			Status:               status,
			StatusProviderNames:  nonNil(statusNames),
			MissingProviderNames: nonNil(missingNames),
			KeySet:               keysSet,
			RequiresKey:          requiresKey,
			Configured:           configured,
			KeySource:            key.Source.Label,
			KeySourcePath:        key.Source.Path,
		})
	}
	return out
}

func classifyProviderPresetStatus(cfg *config.Config, preset config.ProviderPreset) (string, []string, []string) {
	if cfg == nil {
		return providerPresetStatusAvailable, nil, nil
	}
	installed := make([]string, 0)
	missing := make([]string, 0)
	modified := make([]string, 0)
	conflicts := make([]string, 0)
	similar := make([]string, 0)
	presetID := strings.TrimSpace(preset.ID)
	for _, entry := range preset.Entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		existing, ok := cfg.Provider(name)
		if !ok {
			missing = append(missing, name)
			continue
		}
		if providerEntryCoreMatches(*existing, entry) {
			installed = append(installed, name)
		} else if providerEntryBelongsToPreset(*existing, preset, entry) {
			modified = append(modified, name)
		} else {
			conflicts = append(conflicts, name)
		}
	}
	if len(conflicts) > 0 {
		return providerPresetStatusNameConflict, uniqueNonEmptyStrings(conflicts), uniqueNonEmptyStrings(missing)
	}
	if len(modified) > 0 {
		return providerPresetStatusInstalledModified, uniqueNonEmptyStrings(modified), uniqueNonEmptyStrings(missing)
	}
	if len(installed) > 0 && len(missing) > 0 {
		return providerPresetStatusPartial, uniqueNonEmptyStrings(installed), uniqueNonEmptyStrings(missing)
	}
	if len(installed) > 0 {
		return providerPresetStatusInstalled, uniqueNonEmptyStrings(installed), nil
	}
	for i := range cfg.Providers {
		existing := cfg.Providers[i]
		existingName := strings.TrimSpace(existing.Name)
		if existingName == "" {
			continue
		}
		for _, entry := range preset.Entries {
			if existingName == strings.TrimSpace(entry.Name) {
				continue
			}
			if providerEntrySimilarToPreset(existing, entry, presetID) {
				similar = append(similar, existingName)
				break
			}
		}
	}
	if len(similar) > 0 {
		return providerPresetStatusSimilarExisting, uniqueNonEmptyStrings(similar), nil
	}
	return providerPresetStatusAvailable, nil, nil
}

func providerEntrySimilarToPreset(existing, preset config.ProviderEntry, presetID string) bool {
	if providerEntryUsesPresetID(existing, presetID) {
		return true
	}
	return providerEntryCoreMatches(existing, preset)
}

func providerEntryUsesPresetID(existing config.ProviderEntry, presetID string) bool {
	presetID = strings.TrimSpace(presetID)
	return presetID != "" && strings.TrimSpace(existing.PresetID) == presetID
}

func providerEntryBelongsToPreset(existing config.ProviderEntry, preset config.ProviderPreset, entry config.ProviderEntry) bool {
	if providerEntryUsesPresetID(existing, preset.ID) {
		return true
	}
	// The recommended OpenCode Go bundle was introduced after the individual
	// route presets. Treat a modified legacy route as part of the bundle so the
	// one-step installer can preserve it and add only the missing routes.
	return strings.TrimSpace(preset.ID) == "opencode-go-recommended" &&
		strings.TrimSpace(existing.PresetID) == strings.TrimSpace(entry.Name)
}

func providerEntryCoreMatches(existing, preset config.ProviderEntry) bool {
	return strings.EqualFold(strings.TrimSpace(existing.Kind), strings.TrimSpace(preset.Kind)) &&
		normalizeProviderURL(existing.BaseURL) == normalizeProviderURL(preset.BaseURL) &&
		strings.TrimSpace(existing.ChatURL) == strings.TrimSpace(preset.ChatURL) &&
		strings.TrimSpace(existing.RequestURL) == strings.TrimSpace(preset.RequestURL) &&
		existing.AuthHeader == preset.AuthHeader
}

func normalizeProviderURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err == nil && u.Scheme != "" && u.Host != "" {
		u.Scheme = strings.ToLower(u.Scheme)
		u.Host = strings.ToLower(u.Host)
		u.Path = strings.TrimRight(u.Path, "/")
		u.RawPath = ""
		u.RawQuery = ""
		u.Fragment = ""
		return strings.TrimRight(u.String(), "/")
	}
	return strings.TrimRight(raw, "/")
}

func uniqueNonEmptyStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func officialProviderAddedSet(cfg *config.Config) map[string]bool {
	out := map[string]bool{}
	if cfg == nil {
		return out
	}
	access := providerAccessSet(cfg.Desktop.ProviderAccess)
	for i := range cfg.Providers {
		p := cfg.Providers[i]
		if !access[p.Name] {
			continue
		}
		if kind := officialProviderKindFromEntry(p); kind != "" {
			out[kind] = true
		}
	}
	return out
}

// DesktopStartupSettings returns startup chrome preferences without provider/key state.
func (a *App) DesktopStartupSettings() (view DesktopStartupSettingsView) {
	revision := a.nextConfigLoadWarningsRevision()
	defer func() { view.ConfigWarningsRevision = revision }()
	// Prefer the resilient workspace load so config warnings surface on first paint.
	if cfg, err := config.LoadForRootReadOnly(a.activeWorkspaceRoot()); err == nil {
		view = desktopStartupSettingsFromConfig(cfg)
		// Layout style is a user preference (fork: classic persistence fix):
		// an explicit user-config value overrides the root/project default,
		// otherwise switching to classic in Settings would not survive restart.
		if userCfg, uerr := config.LoadForEditReadOnlyStrict(config.UserConfigPath()); uerr == nil {
			if us := userCfg.DesktopLayoutStyle(); strings.TrimSpace(us) != "" {
				view.DesktopLayoutStyle = us
			}
		}
		view.ConfigWarnings = cfg.LoadWarnings()
		view.ConfigPath = config.UserConfigPath()
		view.ExperimentalRestartUpdate = cfg.Desktop.ExperimentalRestartUpdate
		view.ForkNotice = cfg.DesktopForkNoticeEnabled()
		view.ExperimentalAutonomousUpdate = cfg.Desktop.ExperimentalAutonomousUpdate
		view.AutonomousUpdateResume = cfg.AutonomousUpdateResumeMode()
		view.UpdateChime = cfg.Desktop.UpdateChime
		view.UpdateChimeTune = cfg.UpdateChimeTuneMode()
		view.ExperimentalSessionMonitor = cfg.Desktop.ExperimentalSessionMonitor
		view.ExperimentalSplitView = cfg.Desktop.ExperimentalSplitView
		// tl1817: the speak-path gate rides the boot snapshot (task 514 rule).
		view.ExperimentalMimoTts = cfg.Desktop.ExperimentalMimoTts
		view.TasklistDBPath = cfg.Desktop.TasklistDBPath
		// Task 705: cross-session message auto-fold readback.
		view.ExperimentalSessionCollabAutoFold = cfg.Desktop.ExperimentalSessionCollabAutoFold
		// Task 704: trajectory view switch readback (boot snapshot).
		view.ExperimentalTrajectoryView = cfg.Desktop.ExperimentalTrajectoryView
		view.SessionStorage = config.SessionStorageMode(cfg)
		view.SessionStorageEffective = a.sessionStorageBootMode(view.SessionStorage)
		view.SessionStorageRestartPending = view.SessionStorageEffective != view.SessionStorage
		view.ExperimentalFeedback = cfg.Desktop.ExperimentalFeedback
		view.ExperimentalFeedbackNudge = cfg.Desktop.ExperimentalFeedbackNudge
		view.ExperimentalTodoSidebar = cfg.Desktop.ExperimentalTodoSidebar
		// Task 826: hover-to-expand readback (both sides, two-view lesson).
		view.ExperimentalSidebarHoverLeft = cfg.Desktop.ExperimentalSidebarHoverLeft
		view.ExperimentalSidebarHoverRight = cfg.Desktop.ExperimentalSidebarHoverRight
		// 任务 940: composer permission-tier picker form readback (two-view lesson).
		view.ExperimentalApprovalSelect = cfg.Desktop.ExperimentalApprovalSelect
		// 任务 959 ①: transcript table re-flow readback (two-view lesson).
		view.ExperimentalTableWrap = cfg.Desktop.ExperimentalTableWrap
		// 任务 959 ②: send-target picker form readback (two-view lesson).
		view.ExperimentalSendTargetSelect = cfg.Desktop.ExperimentalSendTargetSelect
		// tl 1165: smooth streaming scroll follow readback (two-view lesson) —
		// the boot snapshot gates the streaming tail-write path itself.
		view.ExperimentalSmoothScrollFollow = cfg.Desktop.ExperimentalSmoothScrollFollow
		// tl1855：startup splash readback 随撤开关退役（遮罩恒显，件①）。
		// 任务 1024: composer 草稿优化 readback（双视图教训，tl 1067 根因——
		// 缺此行时启动快照恒为 false，前端 applyDesktopPreferences 用
		// `?? false` 把已开的 flag 覆盖成 false，按钮消失）。
		view.ExperimentalDraftRewrite = cfg.Agent.ExperimentalDraftRewrite
		// tl1544: 运行中编辑回溯重发 readback（双视图同款）。
		view.ExperimentalEditResend = cfg.Agent.ExperimentalEditResend
		// tl1718: composer tools fold readback（双视图同款——启动快照喂
		// applyLabFlags，缺此行折叠开关永远读 false）。
		view.ExperimentalComposerToolsFold = cfg.Desktop.ExperimentalComposerToolsFold
		// 任务 686: workflow visualization panel readback (two-view lesson).
		view.ExperimentalSubagentPanel = cfg.Desktop.ExperimentalSubagentPanel
		view.ExperimentalSessionWall = cfg.Desktop.ExperimentalSessionWall
		view.ExperimentalPromptHistoryPicker = cfg.Desktop.ExperimentalPromptHistoryPicker
		// Task 506: tab-strip adaptive compression readback.
		view.ExperimentalTabCompress = cfg.Desktop.ExperimentalTabCompress
		// Task 742: heartbeat background mode readback.
		view.ExperimentalHeartbeatBackground = cfg.Desktop.ExperimentalHeartbeatBackground
		// Task 507: subagent detail view readback.
		view.ExperimentalSubagentDetail = cfg.Desktop.ExperimentalSubagentDetail
		// Task 651: tab permission indicator readback (resolved — legacy
		// experimental_tab_mode_tint folds in server-side).
		view.TabPermissionIndicator = cfg.TabPermissionIndicatorResolved()
		// Task 265 lab intake: nil-means-on switches resolved here.
		view.ExperimentalCompactionParallel = cfg.CompactionParallelEnabled()
		view.ExperimentalContextBudget = cfg.ContextBudgetEnabled()
		view.ExperimentalResearchBudget = cfg.ResearchBudgetEnabled()
		view.ExperimentalQuestionSearch = cfg.DesktopQuestionSearchEnabled()
		view.ExperimentalSubagentTps = cfg.DesktopSubagentTpsEnabled()
		view.ExperimentalCompletionSummary = cfg.DesktopCompletionSummaryEnabled()
		view.ExperimentalQuickCommands = cfg.Desktop.ExperimentalQuickCommands
		// tl1787 件⑤/A: ranges 主动局部压缩族读数（tl1397 迭代一开关 +
		// tl1419 模型驱动开关 + 滑动窗口两家族子键；0=内置默认）。
		view.ExperimentalRangesCompact = cfg.Agent.ExperimentalRangesCompact
		view.ExperimentalPrepairAutosplice = cfg.Agent.ExperimentalPrepairAutosplice
		view.ExperimentalCheckpointDrift = cfg.Agent.ExperimentalCheckpointDrift
		view.ExperimentalModelRangesCompact = cfg.Agent.ExperimentalModelRangesCompact
		view.ModelRangesFoldWindowMinutes = cfg.Agent.ModelRangesFoldWindowMinutes
		view.ModelRangesFoldWindowMax = cfg.Agent.ModelRangesFoldWindowMax
		// tl1957/tl1992: 阈值 + 拒绝冷却轮数读数（组卡两控件的②③；veto 开关
		// 退役——模型始终有选择权，合并式征询常开）。
		view.RangesFoldThresholdTokens = cfg.Agent.RangesFoldThresholdTokens
		view.RangesVetoCooldownTurns = cfg.Agent.RangesVetoCooldownTurns
		// Task 385a: lab 回答风格 gate + persisted output_style readback.
		// tl1901: CDP debug-port switch readback (two-view lesson — omitting
		// this line pins the Local-server row at 关 even when the endpoint is
		// armed).
		view.ExperimentalCDPDebugPort = cfg.Desktop.ExperimentalCDPDebugPort
		view.ExperimentalOutputStyleUI = cfg.Desktop.ExperimentalOutputStyleUI
		view.OutputStyle = cfg.Agent.OutputStyle
		// Task 231: managed-path pre-approval readback (five default-false flags).
		view.ExperimentalPreapproveManagedPaths = cfg.Agent.ExperimentalPreapproveManagedPaths
		view.PreapproveSkills = cfg.Agent.PreapproveManagedSkills
		view.PreapproveHooks = cfg.Agent.PreapproveManagedHooks
		view.PreapproveSessionStores = cfg.Agent.PreapproveManagedStores
		view.PreapproveBashEscape = cfg.Agent.PreapproveManagedBashEscape
		// Task 192: residency policy readback.
		view.ExperimentalActiveTabResident = cfg.Agent.ExperimentalActiveTabResident
		// Task 575: heavy-bash write guard readback (task 815 lab entry).
		view.ExperimentalBashHeavyGuard = cfg.Sandbox.ExperimentalBashHeavyGuard
		// tl-1166: resolved readback (nil config key reads as on).
		view.ReasoningOnlyContinuation = cfg.ReasoningOnlyContinuationEnabled()
		// Task 163: usage card switch readback.
		view.ExperimentalFullAccess = cfg.Agent.ExperimentalFullAccess
		// Task 603: 工具优化 family readback. 任务 943：族拆两键（readBack 面
		// + multi_edit 直注独立键，后者缺省回落族键由 Go 侧解析）。
		view.ExperimentalToolOptimizations = cfg.Agent.ExperimentalToolOptimizations
		view.ExperimentalMultiEditInjection = cfg.Agent.ExperimentalMultiEditInjection
		// Task 789: relaxed edit evidence gate readback (task 815 registration window).
		view.ExperimentalEditEvidenceRelaxed = cfg.Agent.ExperimentalEditEvidenceRelaxed
		// tl-1218: three multi_edit enhancement switch readbacks.
		view.ExperimentalMultiEditErrorDetail = cfg.Agent.ExperimentalMultiEditErrorDetail
		view.ExperimentalMultiEditEvidenceNarrow = cfg.Agent.ExperimentalMultiEditEvidenceNarrow
		view.ExperimentalMultiEditSkipFailed = cfg.Agent.ExperimentalMultiEditSkipFailed
		view.ExperimentalTraceAsState = cfg.Agent.TraceAsState
		// 任务 1069：模型提前结束判定器续轮提醒 readback（stalled_intent_nudge）。
		view.StalledIntentNudge = cfg.Agent.StalledIntentNudge
		// tl1835：goalMode 激活确认弹窗开关 + 默认预算 readback。
		view.GoalBudgetConfirm = cfg.Agent.GoalBudgetConfirm
		view.GoalTokenBudget = cfg.Agent.GoalTokenBudget
		// tl1816: master-switch readback retired — the three sub-switch readbacks
		// below are the only surface (load materializes every nil).
		// Task 722: sub-switch override readback (nil stays nil = inherit).
		view.SafetyIdleTerminate = cfg.Agent.SafetyIdleTerminate
		view.SafetyLoopStreakNote = cfg.Agent.SafetyLoopStreakNote
		view.SafetyEventWaitRecheck = cfg.Agent.SafetyEventWaitRecheck
		// 任务 895: 穿透封堵开关生效值（缺省跟随 sentinel.PenetrationGuardDefault）。
		view.SentinelPenetrationGuard = sentinelPenetrationGuardForView(cfg)
		// tl1923: sentinel 禁用硬规则集合只读回读——设置页常驻指示的数据源
		// （tl896「静默关底线最危险」的知情诉求移设置页被动可见；本视图不改
		// 配置语义，集合增删仍走 user-global config.toml）。
		view.SentinelDisabledRules = append([]string(nil), cfg.Sentinel.DisabledRules...)
		view.ExperimentalOrphanHandling = cfg.Agent.ExperimentalOrphanHandling

		view.ExperimentalPerfMonitor = cfg.Desktop.ExperimentalPerfMonitor || cfg.Agent.ExperimentalPerfMonitor
		view.ExperimentalHeapHighProfile = cfg.Desktop.ExperimentalHeapHighProfile || cfg.Agent.ExperimentalHeapHighProfile
		view.PerfMonitorIntervalSeconds = cfg.Desktop.PerfMonitorIntervalSeconds
		// Task 528: read the settings-view mirror, falling back to the
		// hand-edited [agent] value so a manual config.toml edit still shows
		// the threshold the monitor will actually arm with.
		view.PerfMonitorHeapHighThresholdMB = perfMonitorHeapHighThresholdForView(cfg)
		view.SessionCollabHopLimit = cfg.Desktop.SessionCollabHopLimit
		view.DetachedIdleReleaseMinutes = cfg.Desktop.DetachedIdleReleaseMinutes
		view.GCPercent = gctune.GCPercentForView(cfg)
		// tl 1097: 告警日志时间/大小档位 readback（读到的是原始配置值；
		// 0 = 内置默认，前端据此渲染「7 天 / 100 MB」选中态）。
		view.DesktopAlertLogRetentionDays = cfg.Desktop.DesktopAlertLogRetentionDays
		view.DesktopAlertLogMaxTotalMB = cfg.Desktop.DesktopAlertLogMaxTotalMB
		view.ExperimentalAutoLoadOlder = cfg.Agent.ExperimentalAutoLoadOlder
		view.CollabInboxMerge = config.NormalizeCollabInboxMerge(cfg.Agent.CollabInboxMerge)
		view.CollabGuidanceMerge = cfg.Agent.CollabGuidanceMerge
		view.ExperimentalLocalServer = cfg.Desktop.ExperimentalLocalServer
		// Task 377: noise-triage readback (boot snapshot).
		view.ExperimentalLifecycleNoiseGate = cfg.Desktop.ExperimentalLifecycleNoiseGate
		return view
	}
	cfg, path, err := a.loadDesktopUserConfigForView()
	if err != nil {
		view = desktopStartupSettingsFromConfig(nil)
		view.ConfigWarnings = []string{
			"user configuration could not be loaded; using built-in defaults. Run: reasonix doctor repair",
		}
		view.ConfigPath = config.UserConfigPath()
		return view
	}
	view = desktopStartupSettingsFromConfig(cfg)
	view.ConfigPath = path
	return view
}

// OpenUserConfigPath reveals the user config file in the system file manager.
func (a *App) OpenUserConfigPath() error {
	path := config.UserConfigPath()
	if path == "" {
		return fmt.Errorf("user config path is unavailable")
	}
	// Reveal the parent directory when the file does not exist yet so the user
	// can still find where config.toml should live.
	if _, err := os.Stat(path); err != nil {
		return a.RevealPath(filepath.Dir(path))
	}
	return a.RevealPath(path)
}

// ReloadUserConfig reloads configuration for the active workspace after the
// user fixes a broken file. Non-fatal load warnings remain visible when present.
func (a *App) ReloadUserConfig() (DesktopStartupSettingsView, error) {
	return a.DesktopStartupSettings(), nil
}

// BuildTime reports when this binary was built (build-script injected).
func (a *App) BuildTime() string {
	if buildTime == "" {
		return "unknown"
	}
	return buildTime
}

// mergedSandboxWriteRoots computes the Settings panel's project write-directory
// list and the effective write roots the same way boot does (task 634): the
// merged config (project reasonix.toml shadows the user config for
// [sandbox] allow_write) plus the user-global allow dirs injected into the
// baseline. userCfg is the read-only user config already loaded for the view
// and doubles as the fallback when the merged load fails.
//
// Task 693: the merged load must be the credential-free variant. This is a
// display-only path (sandbox write roots); loading credentials here would
// force-repin global credentials into the process environment via the
// Credentials-source dotenv loader, overwriting the workspace .env values the
// runtime already pinned, and would break the ForView "Credentials are not
// loaded" contract.
func (a *App) mergedSandboxWriteRoots(userCfg *config.Config, root string) (allowWrite, effectiveRoots []string) {
	cfg := userCfg
	if root != "" {
		if merged, err := config.LoadForRootWithoutCredentialsReadOnly(root); err == nil && merged != nil {
			cfg = merged
		}
	}
	allowWrite = nonNilSlice(cfg.AllowWriteRoots())
	effectiveRoots = appendUniq(cfg.WriteRootsForRoot(root), cfg.GlobalAllowRoots())
	return allowWrite, effectiveRoots
}

// itoaCount / boolLabel: tiny formatting helpers for the task-1098 settings
// timing log lines (avoid pulling strconv into call sites just for counts).
func itoaCount(n int) string { return fmt.Sprintf("%d", n) }

func boolLabel(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// Settings returns the current configuration for the Settings panel.
//
// tl 1307 治本向前置记录（本 wt 只做了前端自动退避重试，未动本链路）：
// 「锁压力下优先返回缓存视图」评估为暂不落地——失效面 = 本文件 40 个 Set*
// 加磁盘侧外部变更（手改 config/credential .env），漏一处即设置页显示旧值，
// 用户基于错值保存比「慢一点」更糟；且实测锁窗口单段 ≤336ms，前端
// （frontend/src/lib/settingsLoadRetry.ts）400/1200ms 退避重试已覆盖该量级。
// 若未来锁窗口量级变化（单段秒级）要重启此方案，前置：①全部 Set* 与外部
// 变更路径的失效审计（逐项配测试，验收矩阵式）；②缓存命中路径必须可观测
// （hit/stale 标记，不得吞掉本函数与 stage 打点）；③staleness 设 TTL 上限，
// 超限宁可慢读。
func (a *App) Settings() SettingsView {
	// 任务 739：设置面板此前在这条链路上零日志——「点了设置但一直加载中」时
	// 无法从 desktop.log 区分「前端没发请求」还是「后端慢」。现在每次读取都
	// 落一条耗时记录（含 err 提前返回），配合前端「点击即发」预取，下一例
	// 可直接判读：点击后 <1s 有本行=请求已到后端且健康，问题在前端渲染侧。
	started := time.Now()
	defer func() {
		slog.Info("desktop: settings view loaded", "ms", time.Since(started).Milliseconds())
	}()
	// 任务 1090：分段计时——此前这条链只有总耗时，3-5s 的慢例无法区分
	// 「用户配置解码慢」「项目合并慢」还是「provider 视图逐 key 读 .env
	// 慢」。每次读取落四段耗时，desktop.log 直接回答慢在哪一步；快路径
	// （各段 <50ms）静默。
	cfgStarted := time.Now()
	// 任务 1098（阶段 1 补打点）：实验室页「一直加载中」此前查不出原因——这条
	// 链路上只有上面一条总数，分不清「哪一块慢」。下面对各数据块单独计时落
	// 一条 slog（块名恒定，可 grep：desktop: settings step），并把「等锁」与
	// 「纯计算」分开记（lock_wait_ms 表示阻塞等待，ms 表示拿到后本块自身的
	// 执行时长）。计时只是 time.Now/Since + 每块一条日志，开销可忽略，不做
	// 采样开关（打点本身不能成为新的性能负担）。
	settingsBlock := func(name string, lockWait, since time.Duration, detail string) {
		slog.Info("desktop: settings step",
			"block", name,
			"lock_wait_ms", lockWait.Milliseconds(),
			"ms", since.Milliseconds(),
			"detail", detail)
	}
	cfg, cfgPath, err := a.loadDesktopUserConfigForView()
	if err != nil {
		settingsBlock("config_load", 0, time.Since(cfgStarted), "err="+err.Error())
		return a.defaultSettingsView()
	}
	settingsBlock("config_load", 0, time.Since(cfgStarted), "path="+cfgPath)
	logSettingsStage("user-config", cfgStarted)
	root := a.activeWorkspaceRoot()
	// 任务 634：写目录面板的项目列与「实际可写根」必须显示运行时真正生效的
	// 列表。此前两处都从用户级配置计算——项目 reasonix.toml 定义
	// [sandbox] allow_write 时整表遮蔽用户级，且 boot 还会把全局 allow 目录
	// 注入基线（boot.go appendUniquePaths(cfg.GlobalAllowRoots())），面板
	// 因此显示失真（用户加了全局允许目录也看不见）。这里按 boot 同源读
	// merged 配置；读不到时退回用户级（无项目配置时两者本就一致）。
	mergedStarted := time.Now()
	allowWrite, writeRoots := a.mergedSandboxWriteRoots(cfg, root)
	logSettingsStage("merged-write-roots", mergedStarted)
	// ② merged 写目录加载（项目遮蔽配置的第二次磁盘加载 + .env 合并）。
	settingsBlock("write_roots_load", 0, time.Since(mergedStarted), "roots="+itoaCount(len(writeRoots)))
	effectiveWorkspaceRoot := ""
	if len(writeRoots) > 0 {
		effectiveWorkspaceRoot = writeRoots[0]
	}
	// ③ activeCtrl（a.mu.RLock；session 保存族长时持锁会在此排队）。
	activeCtrlStart := time.Now()
	ctrl := a.activeCtrl()
	settingsBlock("active_ctrl_lock", time.Since(activeCtrlStart), 0, "ctrl_present="+boolLabel(ctrl != nil))
	storageMode := config.SessionStorageMode(cfg)
	storageEffective := a.sessionStorageBootMode(storageMode)
	// Task 1151: the subagent effort row renders the wire-legal menu of the
	// model the setting applies to (explicit subagent model, else the main
	// model), computed from the same capability mapping dispatch validates
	// against — never from a static preset list.
	defaultEffortLevels, defaultEffortFold := desktopDefaultModelEffortDomain(cfg)
	subEffortLevels, subEffortFold, subEffortApplies := desktopSubagentEffortDomain(cfg, "", cfg.Agent.SubagentEffort)
	v := SettingsView{
		ModelSettingsFingerprint:             modelSettingsEditFingerprint(cfg),
		DefaultModel:                         cfg.DefaultModel,
		DefaultEffort:                        desktopDefaultModelEffort(cfg),
		DefaultEffortLevels:                  defaultEffortLevels,
		DefaultEffortAliasFold:               defaultEffortFold,
		ModelEfforts:                         desktopModelEfforts(cfg),
		PlannerModel:                         cfg.Agent.PlannerModel,
		GuardianModel:                        cfg.Agent.GuardianModel,
		AutopilotMaxRuntime:                  cfg.Desktop.AutopilotMaxRuntime,
		AutopilotApprovalGrace:               cfg.Desktop.AutopilotApprovalGrace,
		ExperimentalAutopilotAskTimeout:      cfg.Desktop.ExperimentalAutopilotAskTimeout,
		AutopilotAskWaitSeconds:              cfg.AutopilotAskWaitSecondsEffective(),
		ExperimentalAutopilotAskAutoContinue: cfg.Desktop.ExperimentalAutopilotAskAutoContinue,
		// 任务 1084：高风险操作授权清单 + ask 轮次上限。
		AuthorizeOutboundSend:      cfg.Desktop.AuthorizeOutboundSend,
		AuthorizeDataMigrationDel:  cfg.Desktop.AuthorizeDataMigrationDelete,
		AuthorizeDestructiveChange: cfg.Desktop.AuthorizeDestructiveChange,
		AuthorizeNewTechRoute:      cfg.Desktop.AuthorizeNewTechRoute,
		AuthorizePaidQuotaAlloc:    cfg.Desktop.AuthorizePaidQuotaAlloc,
		ExperimentalAskRoundLimit:  cfg.Desktop.ExperimentalAskRoundLimit,
		AskRoundLimit:              cfg.AskRoundLimitEffective(),
		// The Settings panel reads these switches from this view (see the struct note).
		ExperimentalRestartUpdate: cfg.Desktop.ExperimentalRestartUpdate,
		ForkNotice:                cfg.DesktopForkNoticeEnabled(),
		StagingDir:                strings.TrimSpace(cfg.Desktop.StagingDir),

		ExperimentalAutonomousUpdate: cfg.Desktop.ExperimentalAutonomousUpdate,
		AutonomousUpdateResume:       cfg.AutonomousUpdateResumeMode(),
		UpdateChime:                  cfg.Desktop.UpdateChime,
		UpdateChimeTune:              cfg.UpdateChimeTuneMode(),
		ExperimentalSessionMonitor:   cfg.Desktop.ExperimentalSessionMonitor,
		ExperimentalSplitView:        cfg.Desktop.ExperimentalSplitView,
		TasklistDBPath:               cfg.Desktop.TasklistDBPath,             // tl1746 db-path family key
		ExperimentalTrajectoryView:   cfg.Desktop.ExperimentalTrajectoryView, // task 704 trajectory view switch
		// Task 705, readback fixed by 759: the field was mapped only in
		// DesktopStartupSettings, so the panel read the Go zero value and the
		// switch rendered "off" even with the feature running (the 81/123
		// two-view lesson, again).
		ExperimentalSessionCollabAutoFold: cfg.Desktop.ExperimentalSessionCollabAutoFold,
		SessionStorage:                    storageMode,
		SessionStorageEffective:           storageEffective,
		SessionStorageRestartPending:      storageEffective != storageMode,
		EventsAutoRotation:                config.EventsAutoRotationMode(cfg),
		EventsRotationFactor:              config.EventsRotationFactor(cfg),
		EventsRotationCapMB:               config.EventsRotationCapMB(cfg),
		ExperimentalFeedback:              cfg.Desktop.ExperimentalFeedback,
		ExperimentalFeedbackNudge:         cfg.Desktop.ExperimentalFeedbackNudge,
		ExperimentalTodoSidebar:           cfg.Desktop.ExperimentalTodoSidebar,
		// Task 826: hover-to-expand readback (both views, two-view lesson).
		ExperimentalSidebarHoverLeft:  cfg.Desktop.ExperimentalSidebarHoverLeft,
		ExperimentalSidebarHoverRight: cfg.Desktop.ExperimentalSidebarHoverRight,
		// 任务 940: composer permission-tier picker form readback (two-view lesson).
		ExperimentalApprovalSelect: cfg.Desktop.ExperimentalApprovalSelect,
		// 任务 959 ①: transcript table re-flow readback (two-view lesson).
		ExperimentalTableWrap: cfg.Desktop.ExperimentalTableWrap,
		// 任务 959 ②: send-target picker form readback (two-view lesson).
		ExperimentalSendTargetSelect: cfg.Desktop.ExperimentalSendTargetSelect,
		// tl 1165: smooth streaming scroll follow readback (two-view lesson).
		ExperimentalSmoothScrollFollow: cfg.Desktop.ExperimentalSmoothScrollFollow,
		// tl1855：startup splash 快照 readback 随撤开关退役（遮罩恒显，件①）。
		ExperimentalSubagentPanel:       cfg.Desktop.ExperimentalSubagentPanel,
		ExperimentalSessionWall:         cfg.Desktop.ExperimentalSessionWall,
		ExperimentalPromptHistoryPicker: cfg.Desktop.ExperimentalPromptHistoryPicker,
		// Task 506: tab-strip adaptive compression readback.
		ExperimentalTabCompress: cfg.Desktop.ExperimentalTabCompress,
		// Task 742: heartbeat background mode readback.
		ExperimentalHeartbeatBackground: cfg.Desktop.ExperimentalHeartbeatBackground,
		// Task 507: subagent detail view readback.
		ExperimentalSubagentDetail: cfg.Desktop.ExperimentalSubagentDetail,
		// Task 651: tab permission indicator readback (resolved).
		TabPermissionIndicator: cfg.TabPermissionIndicatorResolved(),
		// Task 265 lab intake: nil-means-on switches resolved here.
		ExperimentalCompactionParallel: cfg.CompactionParallelEnabled(),
		ExperimentalContextBudget:      cfg.ContextBudgetEnabled(),
		ExperimentalResearchBudget:     cfg.ResearchBudgetEnabled(),
		ExperimentalQuestionSearch:     cfg.DesktopQuestionSearchEnabled(),
		ExperimentalSubagentTps:        cfg.DesktopSubagentTpsEnabled(),
		ExperimentalCompletionSummary:  cfg.DesktopCompletionSummaryEnabled(),
		ExperimentalQuickCommands:      cfg.Desktop.ExperimentalQuickCommands,
		// tl1787 件⑤/A: ranges 主动局部压缩族读数（与 view 装配点同字段集）。
		ExperimentalRangesCompact:      cfg.Agent.ExperimentalRangesCompact,
		ExperimentalPrepairAutosplice:  cfg.Agent.ExperimentalPrepairAutosplice,
		ExperimentalCheckpointDrift:    cfg.Agent.ExperimentalCheckpointDrift,
		ExperimentalModelRangesCompact: cfg.Agent.ExperimentalModelRangesCompact,
		ModelRangesFoldWindowMinutes:   cfg.Agent.ModelRangesFoldWindowMinutes,
		ModelRangesFoldWindowMax:       cfg.Agent.ModelRangesFoldWindowMax,
		// tl1957/tl1992: 阈值 + 拒绝冷却轮数读数（与 view 装配点同字段集）。
		RangesFoldThresholdTokens: cfg.Agent.RangesFoldThresholdTokens,
		RangesVetoCooldownTurns:   cfg.Agent.RangesVetoCooldownTurns,
		// Task 385a: lab 回答风格 gate + persisted output_style readback.
		// tl1901: CDP debug-port switch readback rides the same block (ships
		// off; the Local-server section renders the stored value verbatim).
		ExperimentalCDPDebugPort:  cfg.Desktop.ExperimentalCDPDebugPort,
		ExperimentalOutputStyleUI: cfg.Desktop.ExperimentalOutputStyleUI,
		OutputStyle:               cfg.Agent.OutputStyle,
		// Task 231: managed-path pre-approval readback (five default-false flags).
		ExperimentalPreapproveManagedPaths: cfg.Agent.ExperimentalPreapproveManagedPaths,
		PreapproveSkills:                   cfg.Agent.PreapproveManagedSkills,
		PreapproveHooks:                    cfg.Agent.PreapproveManagedHooks,
		PreapproveSessionStores:            cfg.Agent.PreapproveManagedStores,
		PreapproveBashEscape:               cfg.Agent.PreapproveManagedBashEscape,
		// Task 192: residency policy readback.
		ExperimentalActiveTabResident: cfg.Agent.ExperimentalActiveTabResident,
		// Task 575: heavy-bash write guard readback (task 815 lab entry).
		ExperimentalBashHeavyGuard: cfg.Sandbox.ExperimentalBashHeavyGuard,
		// tl-1166: resolved readback (nil config key reads as on).
		ReasoningOnlyContinuation:      cfg.ReasoningOnlyContinuationEnabled(),
		ExperimentalFullAccess:         cfg.Agent.ExperimentalFullAccess,
		ExperimentalToolOptimizations:  cfg.Agent.ExperimentalToolOptimizations,
		ExperimentalMultiEditInjection: cfg.Agent.ExperimentalMultiEditInjection,
		// Task 789: relaxed edit evidence gate readback (task 815 registration window).
		ExperimentalEditEvidenceRelaxed: cfg.Agent.ExperimentalEditEvidenceRelaxed,
		// tl-1218: three multi_edit enhancement switch readbacks.
		ExperimentalMultiEditErrorDetail:    cfg.Agent.ExperimentalMultiEditErrorDetail,
		ExperimentalMultiEditEvidenceNarrow: cfg.Agent.ExperimentalMultiEditEvidenceNarrow,
		ExperimentalMultiEditSkipFailed:     cfg.Agent.ExperimentalMultiEditSkipFailed,
		ExperimentalTraceAsState:            cfg.Agent.TraceAsState,
		// 任务 1069：模型提前结束判定器续轮提醒 readback。
		StalledIntentNudge: cfg.Agent.StalledIntentNudge,
		// tl1835：goalMode 激活确认弹窗开关 + 默认预算 readback。
		GoalBudgetConfirm: cfg.Agent.GoalBudgetConfirm,
		GoalTokenBudget:   cfg.Agent.GoalTokenBudget,
		// Task 801: decision-pattern readback (empty path resolves to default).
		ExperimentalDecisionPatterns: cfg.Agent.ExperimentalDecisionPatterns,
		DecisionPatternFilePath:      decisionPatternPathForView(cfg),
		BackgroundJobWakeIdleSession: cfg.BackgroundJobWakeIdleSession(),
		DecisionPatternThreshold:     cfg.Agent.DecisionPatternThreshold,
		DecisionPatternAutoApprove:   cfg.Agent.DecisionPatternAutoApprove,
		// tl1772: injection-layering lab switch readback (live-read, no snapshot).
		ExperimentalDecisionPatternsLayered: cfg.Agent.ExperimentalDecisionPatternsLayered,
		// tl1193b: plan-E pinned index mode readback.
		ExperimentalPinnedIndex: cfg.Agent.ExperimentalPinnedIndex,
		// tl1733: 记忆注入瘦身 lab switch readback.
		ExperimentalMemoryIndexSlim: cfg.Agent.ExperimentalMemoryIndexSlim,
		// 任务 1024: composer 草稿优化（改写按钮）lab switch readback.
		ExperimentalDraftRewrite: cfg.Agent.ExperimentalDraftRewrite,
		// tl1544: 运行中编辑回溯重发 lab switch readback.
		ExperimentalEditResend: cfg.Agent.ExperimentalEditResend,
		// tl1718: composer tools fold lab switch readback.
		ExperimentalComposerToolsFold: cfg.Desktop.ExperimentalComposerToolsFold,
		// 任务 1070: Standard 流续跑总闸 readback.
		StandardContinuation: cfg.Agent.StandardContinuation,
		// tl 1105: 中断自动续轮 readback.
		InterruptedAutoResume: cfg.Agent.InterruptedAutoResume,
		// Task 979: capability-group disclosure lab switch readback (953/954/955 shared).
		ExperimentalCapabilityGroups: cfg.Agent.ExperimentalCapabilityGroups,
		// tl1816: master-switch readback retired — the three sub-switch readbacks
		// below are the only surface (load materializes every nil).
		// Task 722: sub-switch override readback (nil stays nil = absent).
		SafetyIdleTerminate:    cfg.Agent.SafetyIdleTerminate,
		SafetyLoopStreakNote:   cfg.Agent.SafetyLoopStreakNote,
		SafetyEventWaitRecheck: cfg.Agent.SafetyEventWaitRecheck,
		// 任务 895: 穿透封堵开关生效值（缺省跟随 sentinel.PenetrationGuardDefault）。
		SentinelPenetrationGuard: sentinelPenetrationGuardForView(cfg),
		// tl1923: sentinel 禁用硬规则集合只读回读（both-views 纪律：启动快照
		// 与设置快照同字段，与 SentinelPenetrationGuard 同款）。
		SentinelDisabledRules: append([]string(nil), cfg.Sentinel.DisabledRules...),
		// Task 449: merged orphan switch readback (folds task 244 B5 + B4).
		ExperimentalOrphanHandling:     cfg.Desktop.ExperimentalOrphanHandling || cfg.Agent.ExperimentalOrphanHandling,
		ExperimentalPerfMonitor:        cfg.Desktop.ExperimentalPerfMonitor || cfg.Agent.ExperimentalPerfMonitor,
		ExperimentalHeapHighProfile:    cfg.Desktop.ExperimentalHeapHighProfile || cfg.Agent.ExperimentalHeapHighProfile,
		PerfMonitorIntervalSeconds:     cfg.Desktop.PerfMonitorIntervalSeconds,
		PerfMonitorHeapHighThresholdMB: perfMonitorHeapHighThresholdForView(cfg),
		SessionCollabHopLimit:          cfg.Desktop.SessionCollabHopLimit,
		DetachedIdleReleaseMinutes:     cfg.Desktop.DetachedIdleReleaseMinutes,
		GCPercent:                      gctune.GCPercentForView(cfg),
		// tl 1097: 告警日志时间/大小档位 readback（启动快照）。
		DesktopAlertLogRetentionDays: cfg.Desktop.DesktopAlertLogRetentionDays,
		DesktopAlertLogMaxTotalMB:    cfg.Desktop.DesktopAlertLogMaxTotalMB,
		ExperimentalAutoLoadOlder:    cfg.Desktop.ExperimentalAutoLoadOlder || cfg.Agent.ExperimentalAutoLoadOlder,
		CollabInboxMerge:             config.NormalizeCollabInboxMerge(cfg.Agent.CollabInboxMerge),
		CollabGuidanceMerge:          cfg.Desktop.CollabGuidanceMerge || cfg.Agent.CollabGuidanceMerge,
		// Task 173: the collaboration panel gates (single source = [agent]).
		SessionCollabAllowDelete:       cfg.Agent.SessionCollabAllowDelete,
		SessionCollabAllowRequireReply: cfg.Agent.SessionCollabAllowRequireReply,
		SessionCollabAllowReadTail:     cfg.Agent.SessionCollabAllowReadTail,
		SessionCollabAllowCreate:       cfg.Agent.SessionCollabAllowCreate,
		SessionCollabAllowSteer:        cfg.Agent.SessionCollabAllowSteer,
		SessionCollabBackground:        cfg.Agent.SessionCollabBackground,
		SessionCollabDailySendLimit:    cfg.Agent.SessionCollabDailySendLimit,
		// Task 530: the turn-closure reply reminder dial (single source = [agent]).
		SessionCollabReplyNudge: cfg.Agent.SessionCollabReplyNudge,
		// Task 309: mailbox defaults for talk_to_session.
		SessionCollabMailIdempotentDefault: cfg.Agent.SessionCollabMailIdempotentDefault,
		SessionCollabMailReceiptDefault:    cfg.Agent.SessionCollabMailReceiptDefault,
		SessionCollabDefaultDelivery:       cfg.Agent.SessionCollabDefaultDelivery,
		// Task 225: cascade approval to the autopilot parent.
		ExperimentalCascadeApproval: cfg.Agent.ExperimentalCascadeApproval,
		// Task 242: fallback model switch + provider/model target.
		ExperimentalFallbackModel: cfg.Agent.ExperimentalFallbackModel,
		FallbackModel:             cfg.Agent.FallbackModel,
		// 任务 707/tl2002: compact model target (retired switch 常驻化,不装配).
		CompactModel: cfg.Agent.CompactModel,
		// tl2001: cold-batch thresholds shown as the effective values (the
		// settings field never shows a bare 0 — same convention as task 297).
		ColdBatchCompactIdleHours: config.ColdBatchCompactEffectiveIdleHours(cfg),
		ColdBatchCompactMinBytes:  config.ColdBatchCompactEffectiveMinBytes(cfg),
		// Task 318: lab internal optimizations (three switches default off).
		ExperimentalHighSpeedModel:      cfg.Agent.ExperimentalHighSpeedModel,
		ExperimentalProactiveCompact:    cfg.Agent.ExperimentalProactiveCompact,
		ExperimentalColdCacheCompact:    cfg.Agent.ExperimentalColdCacheCompact,
		ColdCacheCompactMinBytes:        config.ColdCacheCompactEffectiveMinBytes(cfg),
		ColdCacheCompactIdleMinutes:     config.ColdCacheCompactEffectiveIdleMinutes(cfg),
		ExperimentalCurateContext:       cfg.Agent.ExperimentalCurateContext,
		ExperimentalReviewHint:          cfg.Agent.ExperimentalReviewHint,
		ProactiveCompactCooldownMinutes: cfg.Agent.ProactiveCompactCooldownMinutes,
		ExperimentalComposerDraft:       cfg.Agent.ExperimentalComposerDraft,
		ExperimentalSelectionActions:    cfg.Agent.ExperimentalSelectionActions,
		// tl1817: MiMo TTS transport gate readback (click-time live read).
		ExperimentalMimoTts:            cfg.Desktop.ExperimentalMimoTts,
		ExperimentalLocalServer:        cfg.Desktop.ExperimentalLocalServer,
		ExperimentalLifecycleNoiseGate: cfg.Desktop.ExperimentalLifecycleNoiseGate,
		ExperimentalHomePointer:        cfg.Desktop.ExperimentalHomePointer,
		ExperimentalJsonlZstd:          cfg.Desktop.ExperimentalJsonlZstd,
		MaxCachedTabs:                  cfg.Desktop.MaxCachedTabs,
		SessionGraphCacheCapacity:      config.SessionGraphCacheCapacity(cfg),
		HistoryBodyBudgetMb:            cfg.Desktop.HistoryBodyBudgetMb,
		MarkdownBudgetMb:               cfg.Desktop.MarkdownBudgetMb,
		ExperimentalCacheTuning:        cfg.Desktop.ExperimentalCacheTuning,
		VisionModel:                    cfg.Agent.VisionModel,
		WebSearchModel:                 cfg.Agent.WebSearchModel,
		WebSearchModels:                []string{},
		SubagentModel:                  cfg.Agent.SubagentModel,
		SubagentEffort:                 cfg.Agent.SubagentEffort,
		SubagentEffortLevels:           subEffortLevels,
		SubagentEffortAliasFold:        subEffortFold,
		SubagentEffortApplies:          subEffortApplies,
		AutoPlan:                       "off", // deprecated JSON compatibility for older frontends
		Providers:                      []ProviderView{},
		OfficialProviders:              []ProviderView{},
		ProviderPresets:                []ProviderPresetView{},
		Permissions: PermissionsView{
			Mode:  orDefault(cfg.Permissions.Mode, "ask"),
			Allow: nonNil(cfg.Permissions.Allow),
			Ask:   nonNil(cfg.Permissions.Ask),
			Deny:  nonNil(cfg.Permissions.Deny),
		},
		Sandbox: a.sandboxViewFor(cfg, ctrl, writeRoots, effectiveWorkspaceRoot, allowWrite),
		Network: NetworkView{
			ProxyMode: cfg.NetworkProxyMode(),
			ProxyURL:  cfg.Network.ProxyURL,
			NoProxy:   cfg.Network.NoProxy,
			Proxy: NetworkProxyView{
				Type:     orDefault(cfg.Network.Proxy.Type, "socks5"),
				Server:   cfg.Network.Proxy.Server,
				Port:     cfg.Network.Proxy.Port,
				Username: cfg.Network.Proxy.Username,
				Password: cfg.Network.Proxy.Password,
			},
		},
		Agent: AgentView{
			Temperature:            cfg.Agent.Temperature,
			MaxSteps:               cfg.Agent.MaxSteps,
			PlannerMaxSteps:        cfg.Agent.PlannerMaxSteps,
			MaxSubagentDepth:       desktopMaxSubagentDepth(cfg.Agent.MaxSubagentDepth),
			MaxSubagentConcurrency: desktopSubagentConcurrency(cfg.Agent.MaxSubagentConcurrency),
			MaxParallelWriters:     desktopParallelWriters(cfg.Agent.MaxParallelWriters, cfg.Agent.MaxSubagentConcurrency),
			SystemPrompt:           cfg.Agent.SystemPrompt,
			ReasoningLanguage:      cfg.ReasoningLanguage(),
			CompactRatio:           cfg.Agent.CompactRatio,
			EffectiveCompactRatio:  cfg.Agent.CompactRatio,
		},
		Bot:                          botSettingsView(cfg.Bot),
		DesktopLanguage:              cfg.DesktopLanguage(),
		QuickCommands:                cfg.DesktopQuickCommands(),
		DesktopCurrency:              cfg.DesktopCurrency(),
		DesktopLayoutStyle:           cfg.DesktopLayoutStyle(),
		DesktopTheme:                 cfg.DesktopTheme(),
		DesktopThemeStyle:            cfg.DesktopThemeStyle(),
		DesktopTerminalTheme:         cfg.DesktopTerminalTheme(),
		CloseBehavior:                cfg.DesktopCloseBehavior(),
		DisplayMode:                  cfg.DesktopDisplayMode(),
		SessionExperience:            cfg.DesktopSessionExperience(),
		ReasoningDisplayMode:         cfg.DesktopReasoningDisplayMode(),
		ReasoningDisplayModeExplicit: cfg.DesktopReasoningDisplayModeExplicit(),
		StatusBarStyle:               cfg.DesktopStatusBarStyle(),
		StatusBarItems:               cfg.DesktopStatusBarItems(),
		DefaultToolApprovalMode:      cfg.DesktopDefaultToolApprovalMode(),
		CheckUpdates:                 cfg.DesktopCheckUpdates(),
		UpdateChannel:                cfg.DesktopUpdateChannel(),
		BeaconTelemetry:              cfg.DesktopBeaconTelemetry(),
		ExpandThinking:               cfg.Desktop.ExpandThinking,
		ConversationWidth:            cfg.DesktopConversationWidth(),
		ConfigPath:                   cfgPath,
		ShadowedByPath:               shadowingConfigPath(cfgPath, root),
		ProviderKinds:                nonNil(provider.Kinds()),
		AutoApproveTools:             ctrl != nil && ctrl.AutoApproveTools(),
		Bypass:                       ctrl != nil && ctrl.AutoApproveTools(),
	}
	// view_build 计时从 activeCtrl 结束起算（与 ②③④⑤⑥⑦同为单调递增分段），
	// 覆盖上面这整段结构体字面量赋值（纯内存读取 + 求值，无 IO）。
	settingsBlock("view_build", 0, time.Since(activeCtrlStart), "")
	if ctrl != nil {
		if effective := ctrl.CompactRatio(); effective > 0 {
			v.Agent.EffectiveCompactRatio = effective
			v.Agent.CompactRatioOverridden = math.Abs(effective-v.Agent.CompactRatio) > 0.0001
		}
	}
	// ④ web-search 模型设置填充（模型能力缓存/发现）。
	webSearchStart := time.Now()
	a.populateWebSearchSettings(&v, cfg, root)
	providersStarted := time.Now()
	settingsBlock("web_search", 0, time.Since(webSearchStart), "")

	// ⑤ 凭据仓库 revision（读取凭据文件并做 sha256；文件大或慢盘时可观）。
	credentialsStart := time.Now()
	added := providerAccessSet(cfg.Desktop.ProviderAccess)
	resolver := config.NewCredentialResolverForRoot(root)
	credentialsRevision := providerCredentialsRevision()
	settingsBlock("credentials_revision", 0, time.Since(credentialsStart), "len="+itoaCount(len(credentialsRevision)))

	// ⑥ 三段 provider 视图（官方 + 预设 + 已配置；含模型能力解析）。
	providersStart := time.Now()
	v.OfficialProviders = officialProviderViewsForRootWithResolver(officialProviderAddedSet(cfg), a.desktopOfficialPricingLanguage(cfg), root, resolver)
	v.ProviderPresets = providerPresetViewsForRootWithResolver(cfg, root, resolver)
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		providerView := providerViewFromEntryForRootWithResolverAndCredentials(*p, isOfficialBuiltInProvider(*p), added[p.Name], root, resolver, credentialsRevision)
		providerView.RecommendedUpgradeAvailable = providerView.RecommendedUpgradeAvailable && config.CanUpgradeDeepSeekProviderProtocolUserConfig(p.Name)
		v.Providers = append(v.Providers, providerView)
	}
	logSettingsStage("provider-views", providersStarted)
	settingsBlock("providers", 0, time.Since(providersStart), "official="+itoaCount(len(v.OfficialProviders))+" presets="+itoaCount(len(v.ProviderPresets))+" configured="+itoaCount(len(v.Providers)))

	// ⑦ sandbox shell 能力探测（首次走 exec.LookPath/注册表/安装根扫描，之后
	// 进程内缓存；冷缓存时是本链路已知的少数真·磁盘/进程探测步骤之一）。
	sandboxStart := time.Now()
	v.Sandbox = a.sandboxViewFor(cfg, ctrl, writeRoots, effectiveWorkspaceRoot, allowWrite)
	settingsBlock("sandbox_shell_scan", 0, time.Since(sandboxStart), "shells="+itoaCount(len(v.Sandbox.ShellCapabilities)))
	return v
}

// logSettingsStage is 任务 1090's per-stage timing probe on the Settings()
// chain: fast paths stay silent so desktop.log only gains lines on slow reads.
// 任务 1090 diagnosis traced the recurring 3-5s "settings stuck loading" case
// to the provider-views stage below (credential .env re-read + parse per
// provider key), so the log must be able to attribute any future slow read to
// a stage without a rebuild.
func logSettingsStage(stage string, started time.Time) {
	if ms := time.Since(started).Milliseconds(); ms >= 50 {
		slog.Info("desktop: settings stage slow", "stage", stage, "ms", ms)
	}
}

func botSettingsView(b config.BotConfig) BotSettingsView {
	mode := strings.TrimSpace(b.Feishu.Mode)
	if mode == "" {
		mode = "webhook"
	}
	return BotSettingsView{
		Enabled:            b.Enabled,
		Model:              b.Model,
		ToolApprovalMode:   normalizeBotConnectionToolApprovalMode(b.ToolApprovalMode),
		MaxSteps:           b.MaxSteps,
		DebounceMs:         b.DebounceMs,
		QueueMode:          b.QueueMode,
		QueueCap:           b.QueueCap,
		QueueDrop:          b.QueueDrop,
		IgnoreSelfMessages: b.IgnoreSelfMessages,
		SelfUserIDs: BotSelfUserIDsView{
			QQ:       nonNil(b.SelfUserIDs.QQ),
			Feishu:   nonNil(b.SelfUserIDs.Feishu),
			Weixin:   nonNil(b.SelfUserIDs.Weixin),
			Dingtalk: nonNil(b.SelfUserIDs.Dingtalk),
		},
		Control: BotControlView{
			Enabled:  b.Control.Enabled,
			Addr:     b.Control.Addr,
			TokenEnv: b.Control.TokenEnv,
		},
		Pairing: BotPairingView{
			Enabled:               b.Pairing.Enabled,
			RequestTTLMinutes:     b.Pairing.RequestTTLMinutes,
			MaxPendingPerPlatform: b.Pairing.MaxPendingPerPlatform,
		},
		Routes: botRouteViews(b.Routes),
		Allowlist: BotAllowlistView{
			Enabled:           b.Allowlist.Enabled,
			AllowAll:          b.Allowlist.AllowAll,
			QQUsers:           nonNil(b.Allowlist.QQUsers),
			FeishuUsers:       nonNil(b.Allowlist.FeishuUsers),
			WeixinUsers:       nonNil(b.Allowlist.WeixinUsers),
			QQApprovers:       nonNil(b.Allowlist.QQApprovers),
			FeishuApprovers:   nonNil(b.Allowlist.FeishuApprovers),
			WeixinApprovers:   nonNil(b.Allowlist.WeixinApprovers),
			QQAdmins:          nonNil(b.Allowlist.QQAdmins),
			FeishuAdmins:      nonNil(b.Allowlist.FeishuAdmins),
			WeixinAdmins:      nonNil(b.Allowlist.WeixinAdmins),
			QQGroups:          nonNil(b.Allowlist.QQGroups),
			FeishuGroups:      nonNil(b.Allowlist.FeishuGroups),
			WeixinGroups:      nonNil(b.Allowlist.WeixinGroups),
			DingtalkUsers:     nonNil(b.Allowlist.DingtalkUsers),
			DingtalkApprovers: nonNil(b.Allowlist.DingtalkApprovers),
			DingtalkAdmins:    nonNil(b.Allowlist.DingtalkAdmins),
			DingtalkGroups:    nonNil(b.Allowlist.DingtalkGroups),
		},
		QQ: QQBotView{
			Enabled:          b.QQ.Enabled,
			AppID:            b.QQ.AppID,
			AppSecretEnv:     b.QQ.AppSecretEnv,
			SecretSet:        strings.TrimSpace(b.QQ.AppSecretEnv) != "" && os.Getenv(b.QQ.AppSecretEnv) != "",
			Sandbox:          b.QQ.Sandbox,
			Model:            b.QQ.Model,
			ToolApprovalMode: normalizeBotConnectionToolApprovalMode(b.QQ.ToolApprovalMode),
			WorkspaceRoot:    b.QQ.WorkspaceRoot,
			Access:           botAccessViewFromConfig(b.QQ.Access),
		},
		Feishu: FeishuBotView{
			Enabled:           b.Feishu.Enabled,
			Domain:            orDefault(strings.TrimSpace(b.Feishu.Domain), "feishu"),
			AppID:             b.Feishu.AppID,
			AppSecretEnv:      b.Feishu.AppSecretEnv,
			SecretSet:         strings.TrimSpace(b.Feishu.AppSecretEnv) != "" && os.Getenv(b.Feishu.AppSecretEnv) != "",
			VerificationToken: b.Feishu.VerificationToken,
			Mode:              mode,
			WebhookPort:       b.Feishu.WebhookPort,
			RequireMention:    b.Feishu.RequireMention,
		},
		Weixin: WeixinBotView{
			Enabled:   b.Weixin.Enabled,
			AccountID: b.Weixin.AccountID,
			TokenEnv:  b.Weixin.TokenEnv,
			TokenSet:  strings.TrimSpace(b.Weixin.TokenEnv) != "" && os.Getenv(b.Weixin.TokenEnv) != "",
			APIBase:   b.Weixin.APIBase,
		},
		Dingtalk: DingtalkBotView{
			Enabled:          b.Dingtalk.Enabled,
			ClientID:         b.Dingtalk.ClientID,
			ClientSecretEnv:  b.Dingtalk.SecretEnv,
			SecretSet:        (strings.TrimSpace(b.Dingtalk.SecretEnv) != "" && os.Getenv(b.Dingtalk.SecretEnv) != "") || strings.TrimSpace(b.Dingtalk.ClientSecret) != "",
			BotName:          b.Dingtalk.BotName,
			RequireMention:   b.Dingtalk.RequireMention,
			Model:            strings.TrimSpace(b.Dingtalk.Model),
			ToolApprovalMode: normalizeBotConnectionToolApprovalMode(b.Dingtalk.ToolApprovalMode),
			WorkspaceRoot:    strings.TrimSpace(b.Dingtalk.WorkspaceRoot),
			Access:           botAccessViewFromConfig(b.Dingtalk.Access),
		},
		Connections: botConnectionViews(b.Connections),
	}
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

func botRouteViews(routes []config.BotRouteConfig) []BotRouteView {
	if len(routes) == 0 {
		return []BotRouteView{}
	}
	out := make([]BotRouteView, 0, len(routes))
	for _, route := range routes {
		out = append(out, BotRouteView{
			ConnectionID:     route.ConnectionID,
			Platform:         route.Platform,
			ChatType:         route.ChatType,
			ChatID:           route.ChatID,
			UserID:           route.UserID,
			ThreadID:         route.ThreadID,
			Model:            route.Model,
			ToolApprovalMode: normalizeBotConnectionToolApprovalMode(route.ToolApprovalMode),
			WorkspaceRoot:    route.WorkspaceRoot,
		})
	}
	return out
}

func botRouteConfigs(routes []BotRouteView) []config.BotRouteConfig {
	if len(routes) == 0 {
		return nil
	}
	out := make([]config.BotRouteConfig, 0, len(routes))
	for _, route := range routes {
		cfg := config.BotRouteConfig{
			ConnectionID:     strings.TrimSpace(route.ConnectionID),
			Platform:         strings.TrimSpace(route.Platform),
			ChatType:         strings.TrimSpace(route.ChatType),
			ChatID:           strings.TrimSpace(route.ChatID),
			UserID:           strings.TrimSpace(route.UserID),
			ThreadID:         strings.TrimSpace(route.ThreadID),
			Model:            strings.TrimSpace(route.Model),
			ToolApprovalMode: normalizeBotConnectionToolApprovalMode(route.ToolApprovalMode),
			WorkspaceRoot:    strings.TrimSpace(route.WorkspaceRoot),
		}
		if cfg.ConnectionID == "" && cfg.Platform == "" && cfg.ChatType == "" && cfg.ChatID == "" && cfg.UserID == "" && cfg.ThreadID == "" &&
			cfg.Model == "" && cfg.ToolApprovalMode == "" && cfg.WorkspaceRoot == "" {
			continue
		}
		out = append(out, cfg)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func botAccessViewFromConfig(access config.BotAccessConfig) BotAccessView {
	return BotAccessView{
		Enabled:        access.Enabled,
		AllowAll:       access.AllowAll,
		PairingEnabled: access.PairingEnabled,
		Users:          nonNil(access.Users),
		Groups:         nonNil(access.Groups),
		Approvers:      nonNil(access.Approvers),
		Admins:         nonNil(access.Admins),
	}
}

func botAccessConfigFromView(access BotAccessView) config.BotAccessConfig {
	return config.BotAccessConfig{
		Enabled:        access.Enabled,
		AllowAll:       access.AllowAll,
		PairingEnabled: access.PairingEnabled,
		Users:          trimList(access.Users),
		Groups:         trimList(access.Groups),
		Approvers:      trimList(access.Approvers),
		Admins:         trimList(access.Admins),
	}
}

func botDomainOrDefault(domain string) string {
	if strings.EqualFold(strings.TrimSpace(domain), "lark") {
		return "lark"
	}
	return "feishu"
}

// apply (write config, then rebuild the controller so it's live)

// applyConfigChange mutates the user-global config and rebuilds the controller so
// the change takes effect this session. Desktop settings such as providers and
// keys are account-level, not per-project: writing them to the global config
// rather than the cwd's reasonix.toml is what lets them survive a workspace switch.
func (a *App) applyConfigChange(mutate func(*config.Config) error) error {
	_, err := a.applyConfigChangeWithWarning("settings", mutate)
	return err
}

// applySkillConfigChange edits the config file that owns the selected [skills]
// field. Project skill settings shadow the global setting at runtime, so
// writing only the user config would make the UI appear to save while the
// active project continued using its old value.
func (a *App) applySkillConfigChange(field, setting string, mutate func(*config.Config) error) error {
	return a.applySkillConfigChangeForFields([]string{field}, setting, mutate)
}

func (a *App) applySkillConfigChangeForFields(fields []string, setting string, mutate func(*config.Config) error) error {
	workspaceRoot := a.activeWorkspaceRoot()
	projectPath := config.SourcePathForRoot(workspaceRoot)
	projectOwned := strings.TrimSpace(projectPath) != "" && !config.IsUserConfigPath(projectPath)
	if projectOwned {
		projectOwned = slices.ContainsFunc(fields, func(field string) bool {
			return config.ConfigFileDefinesSkillKey(projectPath, field)
		})
	}
	if !projectOwned {
		return a.applyConfigChange(mutate)
	}
	if err := a.ensureActiveTabRebuildAllowed(setting); err != nil {
		return err
	}
	if err := func() error {
		unlock, err := config.LockConfigFileEdits(projectPath)
		if err != nil {
			return err
		}
		defer unlock()
		cfg, err := config.LoadForEditWithoutCredentialsReadOnlyStrict(projectPath)
		if err != nil {
			return err
		}
		if err := mutate(cfg); err != nil {
			return err
		}
		for _, field := range fields {
			if err := cfg.KeepProjectSkillKey(field); err != nil {
				return err
			}
		}
		return cfg.SaveTo(projectPath)
	}(); err != nil {
		return err
	}
	if err := a.rebuildSetting(setting); err != nil {
		// Same post-save downgrade as applyConfigChangeWithSave (task 382):
		// the project-side save already landed, so a refresh failure warns
		// instead of bouncing the form back.
		if _, ok := a.downgradePostSaveRebuildFailure(setting, err); ok {
			return nil
		}
		return err
	}
	return nil
}

func (a *App) applyConfigChangeWithWarning(setting string, mutate func(*config.Config) error) (string, error) {
	return a.applyConfigChangeWithSave(setting, mutate, func(c *config.Config, path string) error { return c.SaveTo(path) })
}

func (a *App) applyConfigChangeWithSave(setting string, mutate func(*config.Config) error, save func(*config.Config, string) error) (string, error) {
	if err := a.ensureActiveTabRebuildAllowed(setting); err != nil {
		return "", err
	}
	if err := func() error {
		// Serialize the load-modify-save against other in-process config editors
		// (bot auto-session persistence, applyConfigOnly) so neither drops the
		// other's fields. rebuild() runs after unlocking — it does slow work and
		// must not hold the config edit lock.
		unlock := config.LockUserConfigEdits()
		defer unlock()
		cfg, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		if err := mutate(cfg); err != nil {
			return err
		}
		return save(cfg, path)
	}(); err != nil {
		return "", err
	}
	if err := a.rebuildSetting(setting); err != nil {
		if warning, ok := a.downgradePostSaveRebuildFailure(setting, err); ok {
			a.refreshActiveTabMetaExtras()
			return warning, nil
		}
		a.refreshActiveTabMetaExtras()
		return "", err
	}
	a.refreshActiveTabMetaExtras()
	return "", nil
}

// downgradePostSaveRebuildFailure classifies a rebuild failure that happened
// AFTER the config already landed on disk (task 382, 374fix 方案 B泛化). The
// save stands in every case, so the UI must not bounce back as if the write
// failed — that is the 「保存成功但 UI 假失败」 pattern. Three recovery paths:
//
//   - session lease held elsewhere → the deferred-rebuild loop replays the
//     refresh once the holder releases it (existing behavior, unchanged);
//   - the active turn started mid-save (rebuildBusyError) → queue the same
//     loop, which keeps waiting while the turn runs — never kill a turn;
//   - any other build failure → the old runtime keeps running; say so and
//     hand the user the restart path (the save is already durable).
//
// Every branch surfaces the warning as a tab notice (warnForTab), so the
// message is visible even for setters whose wails signature returns only
// error. Returns downgraded=false only for err==nil.
func (a *App) downgradePostSaveRebuildFailure(setting string, err error) (string, bool) {
	if err == nil {
		return "", false
	}
	if warning, ok := a.deferredRebuildWarning(setting, err); ok {
		return warning, true
	}
	if tab := a.activeTab(); tab != nil {
		var busy *rebuildBusyError
		if errors.As(err, &busy) {
			a.scheduleDeferredRebuild(tab.ID, setting)
			warning := fmt.Sprintf("%s saved; it will apply when the current turn finishes", setting)
			a.warnForTab(tab.ID, warning)
			return warning, true
		}
	}
	// err 链可引入 provider 回显文本，日志与 UI 文案边界统一脱敏（418 同一纪律；
	// codeql[go/clear-text-logging]）。
	slog.Warn("desktop: settings rebuild failed after save", "setting", setting, "err", secrets.RedactError(err))
	warning := fmt.Sprintf("%s saved, but the current session could not refresh: %s — restart the desktop to apply", setting, secrets.RedactError(err))
	if tab := a.activeTab(); tab != nil {
		a.warnForTab(tab.ID, warning)
	}
	return warning, true
}

// refreshActiveTabMetaExtras invalidates the cached model capability snapshot
// after a settings rebuild. In particular, changing Agent.VisionModel should
// immediately suppress the text-only image warning in the composer instead of
// waiting for the normal metadata cache TTL.
func (a *App) refreshActiveTabMetaExtras() {
	if tab := a.activeTab(); tab != nil {
		a.scheduleTabMetaExtrasRefresh(tab.ID)
	}
}

func (a *App) applyConfigOnly(mutate func(*config.Config) error) error {
	unlock := config.LockUserConfigEdits()
	defer unlock()
	cfg, path, err := a.loadDesktopUserConfigForEdit()
	if err != nil {
		return err
	}
	if err := mutate(cfg); err != nil {
		return err
	}
	return cfg.SaveTo(path)
}

func (a *App) ensureActiveTabRebuildAllowed(setting string) error {
	tab := a.activeTab()
	if tab == nil {
		if a.ctx == nil {
			return nil
		}
		return fmt.Errorf("no active tab")
	}
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), setting); err != nil {
		return err
	}
	return nil
}

func (a *App) ensureLiveControllersRuntimeMutationAllowed(setting string) error {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, tab := range a.tabs {
		if tab == nil {
			continue
		}
		if err := rebuildControllerActiveWorkErrorFor(tab.Ctrl, setting); err != nil {
			return err
		}
	}
	return nil
}

func (a *App) deferredRebuildWarning(setting string, err error) (string, bool) {
	return a.deferredRebuildWarningForTab(setting, err, a.activeTab())
}

func (a *App) deferredRebuildWarningForTab(setting string, err error, tab *WorkspaceTab) (string, bool) {
	if err == nil || !errors.Is(err, agent.ErrSessionLeaseHeld) {
		return "", false
	}
	setting = strings.TrimSpace(setting)
	if setting == "" {
		setting = "settings"
	}
	userErr := userFacingSessionLeaseError(setting, err)
	warning := fmt.Sprintf("%s saved, but the current session could not refresh yet: %s", setting, userErr.Error())
	// codeql[go/clear-text-logging] the flagged chain only carries the provider
	// env-var NAME from config validation errors, never the key value;
	// RedactError also strips any provider-echoed key text.
	slog.Warn("desktop: deferred settings rebuild", "setting", setting, "err", secrets.RedactError(err))
	// Bind both the warning and the retry to the tab whose refresh failed, so a
	// tab switch or a multi-tab mutation cannot misroute either one.
	if tab != nil {
		a.warnForTab(tab.ID, warning)
		a.scheduleDeferredRebuild(tab.ID, setting)
	}
	return warning, true
}

// loadDesktopUserConfigForEdit loads the user config for a write path. Pending
// legacy migrations are assembled in memory and reach disk through the locked
// user-config save, never by rewriting a project file as a side effect.
//
// Contract: the caller must already hold config.LockUserConfigEdits() across
// its whole load→mutate→SaveTo cycle, so the migration write-back cannot race
// other in-process config editors. This helper must never acquire that lock
// itself: applyConfigChange/applyConfigOnly (and every other caller) invoke it
// with the lock held, so an inner acquire would self-deadlock. Read-only
// callers must use loadDesktopUserConfigForView (or its WithCredentials
// variant), which never writes to disk.
func (a *App) loadDesktopUserConfigForEdit() (*config.Config, string, error) {
	return a.loadDesktopUserConfigForEditForRoot(a.activeWorkspaceRoot())
}

func (a *App) loadDesktopUserConfigForEditForRoot(root string) (*config.Config, string, error) {
	userPath := config.UserConfigPath()
	if userPath == "" {
		return nil, "", fmt.Errorf("cannot resolve user config directory")
	}
	if _, err := os.Stat(userPath); err == nil {
		cfg, err := config.LoadForEditReadOnlyStrict(userPath)
		if err != nil {
			return nil, "", err
		}
		if err := normalizeLegacyDesktopProviderAccessForSettings(cfg, userPath); err != nil {
			return nil, "", err
		}
		if err := a.migrateLegacyBotConfigToUserForRoot(root, cfg, userPath); err != nil {
			return nil, "", err
		}
		return cfg, userPath, nil
	}
	cfg, err := config.LoadForEditReadOnlyStrict(userPath)
	if err != nil {
		return nil, "", err
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || sameConfigPath(legacyPath, userPath) {
		if err := normalizeLegacyDesktopProviderAccessForSettings(cfg, userPath); err != nil {
			return nil, "", err
		}
		return cfg, userPath, nil
	}
	legacyCfg, err := config.LoadForEditReadOnlyStrict(legacyPath)
	if err != nil {
		return nil, "", err
	}
	normalizeLegacyDesktopProviderAccessInMemory(legacyCfg, legacyPath)
	legacyCfg.ConfigVersion = config.Default().ConfigVersion
	if err := migrateLegacyBotConfigToUser(cfg, legacyCfg, userPath); err != nil {
		return nil, "", err
	}
	return legacyCfg, userPath, nil
}

// loadDesktopUserConfigForView loads the user config for read-only callers.
// Contract: it never writes to disk, so it is safe without
// config.LockUserConfigEdits(). Legacy migrations (provider-access normalize,
// legacy bot-config merge) are applied to the returned copy in memory only;
// the on-disk file migrates the first time a locked write path runs
// loadDesktopUserConfigForEdit. Credentials (Reasonix global .env) are not
// loaded; callers that hand the config to a runtime resolving secrets from the
// process env must use loadDesktopUserConfigForViewWithCredentials.
func (a *App) loadDesktopUserConfigForView() (*config.Config, string, error) {
	return a.loadDesktopUserConfigForViewForRoot(a.activeWorkspaceRoot())
}

func (a *App) loadDesktopUserConfigForViewForRoot(root string) (*config.Config, string, error) {
	return a.loadDesktopUserConfigReadOnlyForRoot(root, config.LoadForEditWithoutCredentialsReadOnlyStrict)
}

// loadDesktopUserConfigForViewWithCredentials is loadDesktopUserConfigForView
// plus credential resolution: like config.LoadForEdit it loads Reasonix's
// global .env into the process env. Use it for read-only loads whose result
// feeds a runtime that resolves env-based secrets — the bot runtime
// (app-secret/control-token envs) and MCP server connects. It still never
// writes to disk.
func (a *App) loadDesktopUserConfigForViewWithCredentials() (*config.Config, string, error) {
	return a.loadDesktopUserConfigForViewWithCredentialsForRoot(a.activeWorkspaceRoot())
}

func (a *App) loadDesktopUserConfigForViewWithCredentialsForRoot(root string) (*config.Config, string, error) {
	return a.loadDesktopUserConfigReadOnlyForRoot(root, config.LoadForEditReadOnlyStrict)
}

// loadDesktopUserConfigReadOnlyForRoot is the shared pure-read loader behind
// the View variants: same shape as loadDesktopUserConfigForEdit, but every
// legacy migration stays in memory (zero SaveTo) and resolves from root.
func (a *App) loadDesktopUserConfigReadOnlyForRoot(root string, load func(string) (*config.Config, error)) (*config.Config, string, error) {
	userPath := config.UserConfigPath()
	if userPath == "" {
		return nil, "", fmt.Errorf("cannot resolve user config directory")
	}
	if _, err := os.Stat(userPath); err == nil {
		cfg, err := load(userPath)
		if err != nil {
			return nil, "", err
		}
		normalizeLegacyDesktopProviderAccessInMemory(cfg, userPath)
		legacyPath := config.SourcePathForRoot(root)
		if legacyPath != "" && !sameConfigPath(legacyPath, userPath) {
			legacyCfg, err := load(legacyPath)
			if err != nil {
				return nil, "", err
			}
			mergeLegacyBotConfigInMemory(cfg, legacyCfg)
		}
		return cfg, userPath, nil
	}
	cfg, err := load(userPath)
	if err != nil {
		return nil, "", err
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || sameConfigPath(legacyPath, userPath) {
		normalizeLegacyDesktopProviderAccessInMemory(cfg, userPath)
		return cfg, userPath, nil
	}
	// The user config does not exist yet: serve the legacy config as the view.
	// It already carries any legacy bot config, so no merge is needed; the
	// write path creates the migrated user file later.
	legacyCfg, err := load(legacyPath)
	if err != nil {
		return nil, "", err
	}
	normalizeLegacyDesktopProviderAccessInMemory(legacyCfg, legacyPath)
	legacyCfg.ConfigVersion = config.Default().ConfigVersion
	return legacyCfg, userPath, nil
}

// migrateLegacyBotConfigToUserForRoot is the write-path legacy bot-config
// migration against an explicit workspace's legacy config file. Callers must
// hold config.LockUserConfigEdits() (see loadDesktopUserConfigForEdit).
func (a *App) migrateLegacyBotConfigToUserForRoot(root string, userCfg *config.Config, userPath string) error {
	if userCfg == nil {
		return nil
	}
	legacyPath := config.SourcePathForRoot(root)
	if legacyPath == "" || sameConfigPath(legacyPath, userPath) {
		return nil
	}
	legacyCfg, err := config.LoadForEditReadOnlyStrict(legacyPath)
	if err != nil {
		return err
	}
	return migrateLegacyBotConfigToUser(userCfg, legacyCfg, userPath)
}

// migrateLegacyBotConfigToUser is the write-path variant: it merges the legacy
// bot config in memory and persists the result to userPath. Callers must hold
// config.LockUserConfigEdits() (see loadDesktopUserConfigForEdit). Read paths
// use mergeLegacyBotConfigInMemory instead.
func migrateLegacyBotConfigToUser(userCfg, legacyCfg *config.Config, userPath string) error {
	if !mergeLegacyBotConfigInMemory(userCfg, legacyCfg) {
		return nil
	}
	if err := userCfg.SaveTo(userPath); err != nil {
		return fmt.Errorf("migrate legacy bot config: %w", err)
	}
	return nil
}

// mergeLegacyBotConfigInMemory copies the legacy bot config onto userCfg when
// the user config has none of its own. It never touches disk; it reports
// whether userCfg changed (i.e. whether a write path should persist it).
func mergeLegacyBotConfigInMemory(userCfg, legacyCfg *config.Config) bool {
	if userCfg == nil || legacyCfg == nil || desktopBotConfigConfigured(userCfg.Bot) {
		return false
	}
	if !desktopBotConfigConfigured(legacyCfg.Bot) {
		return false
	}
	userCfg.Bot = legacyCfg.Bot
	return true
}

func desktopBotConfigConfigured(bot config.BotConfig) bool {
	defaults := config.Default().Bot
	if bot.Enabled || strings.TrimSpace(bot.Model) != "" || len(bot.Connections) > 0 {
		return true
	}
	if (bot.MaxSteps != 0 && bot.MaxSteps != defaults.MaxSteps) ||
		(bot.DebounceMs != 0 && bot.DebounceMs != defaults.DebounceMs) ||
		(strings.TrimSpace(bot.QueueMode) != "" && bot.QueueMode != defaults.QueueMode) ||
		(bot.QueueCap != 0 && bot.QueueCap != defaults.QueueCap) ||
		(strings.TrimSpace(bot.QueueDrop) != "" && bot.QueueDrop != defaults.QueueDrop) ||
		bot.IgnoreSelfMessages != defaults.IgnoreSelfMessages ||
		bot.Pairing.Enabled != defaults.Pairing.Enabled ||
		(bot.Pairing.RequestTTLMinutes != 0 && bot.Pairing.RequestTTLMinutes != defaults.Pairing.RequestTTLMinutes) ||
		(bot.Pairing.MaxPendingPerPlatform != 0 && bot.Pairing.MaxPendingPerPlatform != defaults.Pairing.MaxPendingPerPlatform) ||
		bot.Control.Enabled != defaults.Control.Enabled ||
		(strings.TrimSpace(bot.Control.Addr) != "" && bot.Control.Addr != defaults.Control.Addr) ||
		(strings.TrimSpace(bot.Control.TokenEnv) != "" && bot.Control.TokenEnv != defaults.Control.TokenEnv) ||
		len(bot.Routes) > 0 ||
		len(bot.SelfUserIDs.QQ)+len(bot.SelfUserIDs.Feishu)+len(bot.SelfUserIDs.Weixin)+len(bot.SelfUserIDs.Dingtalk) > 0 {
		return true
	}
	if bot.Allowlist.AllowAll ||
		len(bot.Allowlist.QQUsers)+len(bot.Allowlist.FeishuUsers)+len(bot.Allowlist.WeixinUsers)+len(bot.Allowlist.DingtalkUsers) > 0 ||
		len(bot.Allowlist.QQApprovers)+len(bot.Allowlist.FeishuApprovers)+len(bot.Allowlist.WeixinApprovers)+len(bot.Allowlist.DingtalkApprovers) > 0 ||
		len(bot.Allowlist.QQAdmins)+len(bot.Allowlist.FeishuAdmins)+len(bot.Allowlist.WeixinAdmins)+len(bot.Allowlist.DingtalkAdmins) > 0 ||
		len(bot.Allowlist.QQGroups)+len(bot.Allowlist.FeishuGroups)+len(bot.Allowlist.WeixinGroups)+len(bot.Allowlist.DingtalkGroups) > 0 {
		return true
	}
	if bot.QQ.Enabled ||
		strings.TrimSpace(bot.QQ.AppID) != "" ||
		bot.QQ.AppSecretEnv != defaults.QQ.AppSecretEnv ||
		bot.QQ.Sandbox != defaults.QQ.Sandbox ||
		strings.TrimSpace(bot.QQ.Model) != "" ||
		strings.TrimSpace(bot.QQ.ToolApprovalMode) != "" ||
		strings.TrimSpace(bot.QQ.WorkspaceRoot) != "" ||
		botruntime.BotAccessActive(bot.QQ.Access) {
		return true
	}
	if bot.Feishu.Enabled ||
		strings.TrimSpace(bot.Feishu.AppID) != "" ||
		bot.Feishu.Domain != defaults.Feishu.Domain ||
		bot.Feishu.AppSecretEnv != defaults.Feishu.AppSecretEnv ||
		strings.TrimSpace(bot.Feishu.VerificationToken) != "" ||
		bot.Feishu.Mode != defaults.Feishu.Mode ||
		bot.Feishu.WebhookPort != defaults.Feishu.WebhookPort ||
		bot.Feishu.RequireMention != defaults.Feishu.RequireMention {
		return true
	}
	if bot.Weixin.Enabled ||
		bot.Weixin.AccountID != defaults.Weixin.AccountID ||
		bot.Weixin.TokenEnv != defaults.Weixin.TokenEnv ||
		bot.Weixin.APIBase != defaults.Weixin.APIBase {
		return true
	}
	if bot.Dingtalk.Enabled ||
		strings.TrimSpace(bot.Dingtalk.ClientID) != "" ||
		strings.TrimSpace(bot.Dingtalk.ClientSecret) != "" ||
		strings.TrimSpace(bot.Dingtalk.ClientIDEnv) != "" ||
		strings.TrimSpace(bot.Dingtalk.SecretEnv) != "" ||
		strings.TrimSpace(bot.Dingtalk.BotName) != "" ||
		bot.Dingtalk.RequireMention != defaults.Dingtalk.RequireMention {
		return true
	}
	return false
}

// normalizeLegacyDesktopProviderAccessForSettings is the write-path variant:
// it normalizes in memory and persists the migrated form to path. Callers must
// hold config.LockUserConfigEdits() (see loadDesktopUserConfigForEdit). Read
// paths use normalizeLegacyDesktopProviderAccessInMemory instead.
func normalizeLegacyDesktopProviderAccessForSettings(cfg *config.Config, path string) error {
	if !normalizeLegacyDesktopProviderAccessInMemory(cfg, path) {
		return nil
	}
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return cfg.SaveTo(path)
}

// normalizeLegacyDesktopProviderAccessInMemory seeds cfg.Desktop.ProviderAccess
// from configs written before Settings tracked explicit provider access. It
// never touches disk; it reports whether cfg now carries a normalized list
// that the file at path does not declare (i.e. whether a write path should
// persist it).
func normalizeLegacyDesktopProviderAccessInMemory(cfg *config.Config, path string) bool {
	if cfg == nil || len(cfg.Desktop.ProviderAccess) > 0 || configDeclaresProviderAccess(path) {
		return false
	}
	config.NormalizeLegacyDesktopProviderAccess(cfg)
	return len(cfg.Desktop.ProviderAccess) > 0 && strings.TrimSpace(path) != ""
}

func configDeclaresProviderAccess(path string) bool {
	if strings.TrimSpace(path) == "" {
		return false
	}
	body, err := readFileUTF8(path)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(body), "\n") {
		if before, _, ok := strings.Cut(line, "#"); ok {
			line = before
		}
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, "provider_access"); ok {
			rest := strings.TrimSpace(after)
			return strings.HasPrefix(rest, "=")
		}
	}
	return false
}

// tl1500 刀①: snapshot read. This is the root step of loadDesktopUserConfigForView
// — the lock taken HERE sits before config parsing on every settings/usage
// read (诊断报告 §2.1 的车队点), so under a write-lock holder it must answer
// from the binding snapshot instead of queueing: fresh (uncontended) keeps the
// old semantics verbatim — activeTab + reconcile + live-field read; stale
// serves the snapshot root without the reconcile (which would take a.mu again).
func (a *App) activeWorkspaceRoot() string {
	snap, fresh := a.bindingSnapshotNow()
	if snap != nil && snap.present && snap.tab != nil {
		if fresh {
			a.reconcileTabWithPinnedSessionMeta(snap.tab)
			// Lock-free field read: the uncontended pattern this function always
			// had (reconcile publishes binding updates under a.mu, the read here
			// mirrors the pre-existing post-reconcile read).
			if root := strings.TrimSpace(snap.tab.WorkspaceRoot); root != "" {
				return root
			}
			return "."
		}
		if snap.root != "" {
			return snap.root
		}
	}
	return "."
}

func providerCredentialSourceNotice(apiKeyEnv, value string) string {
	return ""
}

func sameConfigPath(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return false
	}
	aAbs, aErr := filepath.Abs(a)
	bAbs, bErr := filepath.Abs(b)
	if aErr == nil && bErr == nil {
		return filepath.Clean(aAbs) == filepath.Clean(bAbs)
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// rebuild builds a replacement controller from the (just-changed) config and
// swaps it in only after the target session lease is available. The old
// controller stays usable if the rebuild fails.
func (a *App) rebuild() error {
	return a.rebuildSetting("settings")
}

func (a *App) rebuildSetting(setting string) error {
	if a.ctx == nil {
		return nil
	}
	// Serialize with SetModelForTab and the deferred-rebuild retry loop: two
	// concurrent build+swap sequences on the same tab leak the first-swapped
	// controller and double-close the old one.
	a.runtimeRebuildMu.Lock()
	err := a.rebuildSettingLocked(setting)
	a.runtimeRebuildMu.Unlock()
	return err
}

// rebuildSettingLocked is rebuildSetting's body; callers must already hold
// runtimeRebuildMu. The deferred-rebuild retry loop calls this directly because
// it takes the lock across its lease probe.
func (a *App) rebuildSettingLocked(setting string) error {
	if a.ctx == nil {
		return nil
	}
	tab := a.activeTab()
	if tab == nil {
		return fmt.Errorf("no active tab")
	}
	tab.turnStartMu.Lock()
	defer tab.turnStartMu.Unlock()
	return a.rebuildSettingTurnLocked(setting, tab, false, false)
}

// rebuildSettingTurnLocked is rebuildSettingLocked's body; callers must hold
// runtimeRebuildMu and the passed tab's turnStartMu. admissionHeld is true for
// MCP lifecycle callers that also hold runtimeAdmissionMu's write side.
// reload selects the stage-3b runtime-reload build path (boot.Rebuild migrates
// the session) instead of the legacy boot.Build + manual migration; everything
// else — active-work guards, workspace prep, lease moves, swap, close-after-
// swap, fence — is shared.
func (a *App) rebuildSettingTurnLocked(setting string, tab *WorkspaceTab, admissionHeld bool, reload bool) error {
	return a.rebuildSettingTurnLockedWithModel(setting, tab, "", admissionHeld, reload)
}

// rebuildSettingTurnLockedWithModel optionally builds the replacement for a
// target model without changing tab.model before the swap. Provider removal
// uses this to remain failure-atomic: a failed fallback build leaves both the
// old controller and its visible model identity untouched.
func (a *App) rebuildSettingTurnLockedWithModel(setting string, tab *WorkspaceTab, modelOverride string, admissionHeld bool, reload bool) error {
	if a.ctx == nil {
		return nil
	}
	pendingSequence := a.deferredRebuildSequence(tab.ID)
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), setting); err != nil {
		return err
	}
	if !admissionHeld {
		if err := a.ensureTabControllerWorkspace(tab); err != nil {
			return err
		}
	}
	prevPath := a.reconciledSessionPathForTab(tab)
	if prevPath == "" {
		prevPath = a.currentSessionPathFor(tab)
	}
	if a.controllerForTab(tab) == nil && prevPath != "" && a.attachExistingSessionRuntime(tab, prevPath, a.ctx) {
		prevPath = a.reconciledSessionPathForTab(tab)
		if prevPath == "" {
			prevPath = a.currentSessionPathFor(tab)
		}
	}
	if err := rebuildControllerActiveWorkErrorFor(a.controllerForTab(tab), setting); err != nil {
		return err
	}

	var carried []provider.Message
	oldCtrl := a.controllerForTab(tab)
	if oldCtrl != nil {
		if prevPath == "" {
			prevPath = oldCtrl.SessionPath()
		}
		if err := a.snapshotSettingsRebuildSource(tab, oldCtrl, prevPath, setting); err != nil {
			return err
		}
		prevPath = sessionPathAfterSnapshot(oldCtrl, prevPath)
		carried = oldCtrl.History()
	}
	snap := a.tabRuntimeSnapshot(tab)
	runtime := snap.normalizedRuntime()
	model := snap.model
	if override := strings.TrimSpace(modelOverride); override != "" {
		model = override
	}
	if cfg, err := config.LoadForRoot(snap.workspaceRoot); err == nil {
		if setting == "saved model settings" {
			model, err = resolveModelSettingsRuntime(cfg, model)
			if err != nil {
				return err
			}
		} else {
			if resolved, fallback, ok := cfg.ResolveModelWithFallback(model); ok {
				if fallback && strings.TrimSpace(model) != "" {
					a.noticeForTab(tab.ID, fmt.Sprintf("model %q is no longer available; switched to %s", model, resolved))
				}
				model = resolved
			}
		}
	}
	ctrl, restoredRuntime, path, err := a.buildSettingReplacementController(tab, snap, runtime, model, prevPath, setting, oldCtrl, carried, reload)
	if err != nil {
		if oldCtrl == nil {
			a.mu.Lock()
			leaseHeld, save := a.markTabStartupFailureLocked(tab, err, keepStartupRestore)
			a.mu.Unlock()
			a.writeTabsSaveRequest(save)
			if leaseHeld {
				a.scheduleDeferredStartupBuild(tab.ID)
			}
			a.emitReady(a.ctx)
		}
		return err
	}
	if err := validateModelSettingsReplacement(ctrl, oldCtrl); err != nil {
		return err
	}
	if err := a.runRebindCandidateHook("settings_before_authority"); err != nil {
		ctrl.Close()
		return err
	}
	a.mu.Lock()
	if err := a.authorizeTabReplacementLocked(tab, ctrl, "rebuilding settings", "rebuilt"); err != nil {
		a.mu.Unlock()
		ctrl.Close()
		tab.releaseSessionLease()
		return err
	}
	tab.Ctrl = ctrl
	tab.modelApplication.failure = nil
	tab.model = model
	tab.Label = ctrl.Label()
	applyNormalizedRuntimeToTabLocked(tab, restoredRuntime)
	clearTabStartupError(tab)
	tab.Ready = true
	// Supersede any in-flight startup build: it would otherwise finish later,
	// pass its generation check, and overwrite the controller just installed.
	a.supersedeTabBuildLocked(tab)
	a.saveTabsLocked()
	a.mu.Unlock()
	// True subgraph rebuilds reuse the same controller pointer — never Close it.
	// Task 890: a handoff-built replacement adopts the outgoing job manager
	// first, then the outgoing close keeps its background jobs running.
	if oldCtrl != nil && oldCtrl != ctrl {
		closeReplacedControllerAfterHandoff(ctrl, oldCtrl)
	}
	a.persistTabSessionPath(tab, path)
	a.clearDeferredRebuildVersion(tab.ID, pendingSequence)
	a.notifyTabRuntimeRebuilt(tab)
	a.emitReady(a.ctx)
	return nil
}

// buildSettingReplacementController builds and migrates the replacement for rebuildSettingTurnLocked, returning the controller, restored runtime, and session path it
// bound. reload=false is the legacy settings path (boot.Build plus the
// desktop's manual migration); reload=true is the stage-3b runtime reload,
// routing build and migration through boot.Rebuild so history, approval mode
// and grants, plan/goal state, and lifecycle move inside the boot layer. The
// caller owns the swap, closing the old controller after the swap, and the
// post-swap persistence.
func (a *App) buildSettingReplacementController(tab *WorkspaceTab, snap tabRuntimeSnapshot, runtime normalizedTabRuntime, model, prevPath, setting string, oldCtrl control.SessionAPI, carried []provider.Message, reload bool) (control.SessionAPI, normalizedTabRuntime, string, error) {
	opts := boot.Options{
		Model: model, RequireKey: false,
		RuntimeReload:             boot.RuntimeReload{ForceFullRebuild: reload},
		StatsSource:               "desktop",
		TaskStore:                 a.taskStore(),
		WorktreeProjectOpener:     appWorktreeProjectOpener{app: a}, // 任务128：注册为项目并开后台 tab
		OnConfigLoadWarnings:      a.configLoadWarningsHandler(),
		Sink:                      snap.sink,
		WorkspaceRoot:             snap.workspaceRoot,
		SessionDir:                sessionDirForSnapshot(snap),
		EffortOverride:            cloneStringPtr(snap.effort),
		SharedHost:                a.lookupSharedHost(snap.sharedHostKey),
		CleanupPendingReconciler:  a.reconcileDesktopCleanupPending,
		SubagentParentLive:        a.subagentParentProbeForBuild(tab),
		SessionRecoveryMeta:       a.tabSessionRecoveryMeta(tab),
		PinnedContextLoader:       pinnedContextLoader(snap.workspaceRoot),
		OnSessionRecovered:        a.handleTabSessionRecovered(tab),
		OnSessionTransition:       a.handleTabSessionTransition(tab),
		OnSessionPromoted:         a.handleTabSessionPromoted(tab),
		BeforeInboxDispatch:       a.beforeInboxDispatch,
		OnInboxDispatchExhausted:  a.inboxDispatchExhausted,
		OnSessionTitleChanged:     a.onSessionTitleChanged,
		OnCreateCollabSession:     a.createCollabSession,
		OnSessionStatus:           a.collabSessionStatus,
		OnSessionWorkDetail:       a.collabSessionWorkDetail,
		OnSessionInfo:             a.collabSessionInfo,
		OnSessionGroup:            a.collabSessionGroup,
		OnSessionGroupMatch:       a.collabSessionGroupMatch,
		OnSessionVersions:         a.collabSessionVersions,
		OnAdoptSessionVersion:     a.collabAdoptSessionVersion,
		OnSessionStop:             a.collabSessionStop,
		OnSessionSetModel:         a.collabSessionSetModel,
		OnSessionReopen:           a.collabSessionReopen,
		OnSessionRelease:          a.collabSessionRelease,
		OnSessionTurnStatus:       a.collabSessionTurnStatus,
		OnCascadeDelegate:         cascadeDelegateFor,
		OnCascadeSourceCapability: cascadeSourceCapabilityFor,
		OnDeleteSession:           a.deleteCollabSession,
		OnTrashList:               a.agentTrashList,
		OnTrashRestore:            a.agentTrashRestore,
		OnRegistryShellProbe:      a.resolveRegistryShell,
		OnRegistryShellTrash:      a.trashRegistryShell,
		OnRenameSession:           a.renameCollabSession,
		OnMoveTopicToGroup:        a.moveCollabTopicToGroup,
		OnManageSessions:          a.AgentManageSessions,
	}
	// Task 890: hand the outgoing controller's background-job manager and
	// write lease to the replacement — both branches below (boot.Rebuild
	// reload and legacy boot.Build) consume the same opts, and nil/nil falls
	// back to a fresh pair (pre-890 behavior).
	handoffJobs, handoffLease := jobsHandoffFrom(oldCtrl)
	opts.Jobs = handoffJobs
	opts.WorkspaceLease = handoffLease
	if reload && oldCtrl != nil {
		old, ok := oldCtrl.(*control.Controller)
		if !ok {
			return nil, normalizedTabRuntime{}, "", fmt.Errorf("reload runtime: controller does not support model snapshots")
		}
		res, err := rebuildTabRuntime(a, tab, old, opts)
		if err != nil {
			return nil, normalizedTabRuntime{}, "", err
		}
		ctrl := res.Controller
		a.bindControllerDisplayRecorder(ctrl)
		// boot.Rebuild migrated history (same session file, fresh system
		// prompt spliced), approval mode and grants, plan/goal state, and
		// lifecycle. The interactive approval gate and the plan/yolo tab
		// mode are desktop wiring Rebuild deliberately leaves out — the
		// mode re-apply also restores yolo, which Rebuild does not carry.
		ctrl.EnableInteractiveApproval()
		applyTabModeToController(ctrl, runtime.tabMode())
		// Same path Rebuild pinned internally (identical inputs), recomputed
		// for the lease move and the post-swap persistence.
		path := agent.ContinueSessionPath(prevPath, ctrl.SessionDir(), ctrl.Label())
		if err := a.ensureTabSessionLeaseForRebuild(tab, path, setting); err != nil {
			ctrl.Close()
			return nil, normalizedTabRuntime{}, "", err
		}
		restoredRuntime, err := normalizeRestoredControllerRuntime(ctrl, runtime)
		if err != nil {
			ctrl.Close()
			return nil, normalizedTabRuntime{}, "", err
		}
		return ctrl, restoredRuntime, path, nil
	}
	// Same-session rebuild without the full boot.Rebuild path still must keep
	// the private temporary directory (Issue #7575).
	if old, ok := oldCtrl.(*control.Controller); ok && old != nil && opts.SessionTemp == nil {
		opts.SessionTemp = old.SessionTemp()
	}
	ctrl, err := boot.Build(a.bootContext(), opts)
	if err != nil {
		return nil, normalizedTabRuntime{}, "", err
	}
	a.bindControllerDisplayRecorder(ctrl)
	configureControllerRuntime(ctrl, oldCtrl, runtime)
	path := agent.ContinueSessionPath(prevPath, ctrl.SessionDir(), ctrl.Label())
	if err := a.ensureTabSessionLeaseForRebuild(tab, path, setting); err != nil {
		ctrl.Close()
		return nil, normalizedTabRuntime{}, "", err
	}
	restoredRuntime, err := resumeControllerRuntimeWithMessages(ctrl, carried, path, runtime)
	if err != nil {
		ctrl.Close()
		return nil, normalizedTabRuntime{}, "", err
	}
	return ctrl, restoredRuntime, path, nil
}

// runtimeReloadSettingLabel is the settings-style label used in busy/lease
// error text and notices for an explicit runtime reload.
const runtimeReloadSettingLabel = "runtime reload"

// ReloadRuntime rebuilds the tab's agent runtime in place — tools, skills,
// commands, hooks, providers, and MCP servers are re-discovered from the
// current config — while the session carries over (transcript, approval
// grants, goal/recovery state, shared plugin Host) via boot.Rebuild. Active
// work or a held lease queues exactly one reload on the deferred-rebuild
// loop, which runs it once the tab is idle; a failure keeps the old
// controller fully usable.
func (a *App) ReloadRuntime(tabID string) error {
	if a.ctx == nil {
		return nil
	}
	tab := a.tabByID(tabID)
	if tab == nil || tab.ID != tabID {
		return fmt.Errorf("unknown tab %q", tabID)
	}
	// Same serialization as rebuildSetting: two build+swap sequences on the
	// same tab must not interleave.
	a.runtimeRebuildMu.Lock()
	err := a.reloadRuntimeTurnLocked(tab)
	a.runtimeRebuildMu.Unlock()
	if err == nil {
		return nil
	}
	var busy *rebuildBusyError
	if errors.As(err, &busy) || errors.Is(err, agent.ErrSessionLeaseHeld) {
		// Queue exactly one reload per tab (the pending map coalesces
		// duplicates); the loop retries once the work finishes or the lease
		// clears.
		a.scheduleDeferredRebuild(tab.ID, deferredRuntimeReloadLabel)
		a.noticeForTab(tab.ID, "runtime reload queued: will run when the current work finishes")
		return nil
	}
	return err
}

// reloadRuntimeTurnLocked runs the in-place runtime reload for tab; callers
// hold runtimeRebuildMu (the deferred-rebuild retry loop also drives it).
func (a *App) reloadRuntimeTurnLocked(tab *WorkspaceTab) error {
	if a.ctx == nil {
		return nil
	}
	tab.turnStartMu.Lock()
	defer tab.turnStartMu.Unlock()
	return a.rebuildSettingTurnLocked(runtimeReloadSettingLabel, tab, false, true)
}

// SetDefaultModel changes the default for NEW sessions only.
func (a *App) SetDefaultModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setDefaultModelConfig(c, ref) })
}

// SetPlannerModel sets (or, with "", clears) the two-model planner.
func (a *App) SetPlannerModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setPlannerModelConfig(c, ref) })
}

// SetGuardianModel sets (or clears) the reviewer model used to guard an autopilot
// run: it answers approval prompts nobody is there for, and screens risky actions
// before they reach a human. Empty falls back to the conversation model.
func (a *App) SetGuardianModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setGuardianModelConfig(c, ref) })
}

// SetVisionModel sets (or clears) the optional image-understanding fallback.
func (a *App) SetVisionModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setVisionModelConfig(c, ref) })
}

// SetSubagentModel sets (or clears) the default model used by subagent entry points.
func (a *App) SetSubagentModel(ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentModelConfig(c, ref) })
}

func selectableDesktopModelRef(c *config.Config, ref string) (string, error) {
	entry, ok := c.ResolveModel(ref)
	if !ok {
		return "", fmt.Errorf("unknown model %q", ref)
	}
	if !modelProviderAccessAllowed(c.Desktop.ProviderAccess, entry.Name) {
		return "", fmt.Errorf("model %q is not available because provider %q is not added", ref, entry.Name)
	}
	if !entry.Configured() {
		return "", fmt.Errorf("model %q is not available because provider %q has no key", ref, entry.Name)
	}
	return entry.Name + "/" + entry.Model, nil
}

func selectableDesktopVisionModelRef(c *config.Config, ref string) (string, error) {
	entry, ok := c.ResolveModel(strings.TrimSpace(ref))
	if !ok {
		return "", fmt.Errorf("unknown vision model %q", ref)
	}
	if !modelProviderAccessAllowed(c.Desktop.ProviderAccess, entry.Name) {
		return "", fmt.Errorf("vision model %q is not available because provider %q is not added", ref, entry.Name)
	}
	if !entry.Configured() {
		return "", fmt.Errorf("vision model %q is not available because provider %q has no key", ref, entry.Name)
	}
	if !config.EffectiveVision(entry) {
		return "", fmt.Errorf("model %q does not support image input", ref)
	}
	return entry.Name + "/" + entry.Model, nil
}

// desktopDefaultModelEffort reads the reasoning-effort level assigned to the
// default model (task 1042). It resolves the same way the panel's picker does
// — default_model, falling back to the first configured chat model when
// unset. Config.ResolveModel already folds the per-model override onto the
// returned entry (applyModelOverride), so entry.DefaultEffort is the
// effective level with the override applied — matching the subagent effort
// row's level source. A provider with no declared vocabulary contributes ""
// (auto), which is exactly what the panel renders as the disabled fallback
// row.
func desktopDefaultModelEffort(c *config.Config) string {
	if c == nil {
		return ""
	}
	ref := strings.TrimSpace(c.DefaultModel)
	if ref == "" {
		if resolved, _, ok := c.ResolveNewSessionChatModel(); ok {
			ref = resolved
		}
	}
	if ref == "" {
		return ""
	}
	entry, ok := c.ResolveModel(ref)
	if !ok {
		return ""
	}
	return strings.TrimSpace(entry.DefaultEffort)
}

// desktopModelEfforts reads every configured model's per-model default effort
// level (task 1053). Keys are canonical "provider/model" refs so the panel's
// effort rows can look a level up without re-deriving the ref; a model whose
// model_overrides entry carries no default_effort contributes nothing (auto).
// Config.ResolveModel applies the per-model override to the returned entry
// (applyModelOverride), so entry.DefaultEffort is the effective level with the
// model-level declaration winning over the connection-level one — the same
// precedence the runtime resolver uses.
func desktopModelEfforts(c *config.Config) map[string]string {
	if c == nil {
		return nil
	}
	out := map[string]string{}
	for _, p := range c.Providers {
		for _, model := range p.ModelList() {
			ref := p.Name + "/" + model
			entry, ok := c.ResolveModel(ref)
			if !ok {
				continue
			}
			if level := strings.TrimSpace(entry.DefaultEffort); level != "" {
				out[ref] = level
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// SetSubagentEffort sets (or clears) the default effort used by subagent entry points.
func (a *App) SetSubagentEffort(level string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentEffortConfig(c, level) })
}

// deleteSubagentOverrideAliases removes every underscore/hyphen alias entry
// for name (boot.SubagentModelKeys — the same key set runtime dispatch
// reads). Deleting only the exact key would leave a legacy alias entry (e.g.
// `security_review` for the security-review skill) silently active.
func deleteSubagentOverrideAliases(overrides map[string]string, name string) {
	for _, key := range boot.SubagentModelKeys(name) {
		delete(overrides, key)
	}
}

// SetSubagentProfileModel sets (or clears) a per-name model override for a
// subagent — the only way to influence a built-in subagent's model in the
// Subagents settings page, since built-ins have no editable frontmatter file
// to carry a `model:` line. Writes into the same cfg.Agent.SubagentModels map
// internal/boot's subagentModelRef already reads at dispatch time. Set and
// clear both sweep the underscore/hyphen alias keys so a legacy alias entry
// can neither shadow the new value nor survive a clear.
func (a *App) SetSubagentProfileModel(name, ref string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentProfileModelConfig(c, name, ref) })
}

// SetSubagentProfileEffort sets (or clears) a per-name effort override. See
// SetSubagentProfileModel.
func (a *App) SetSubagentProfileEffort(name, level string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setSubagentProfileEffortConfig(c, name, level) })
}

func desktopMaxSubagentDepth(depth int) int {
	if depth <= 0 {
		return agent.DefaultMaxSubagentDepth
	}
	if depth == 1 {
		return 1
	}
	return agent.DefaultMaxSubagentDepth
}

// SetMaxSubagentDepth controls whether first-layer subagents may delegate once more.
func (a *App) SetMaxSubagentDepth(depth int) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setMaxSubagentDepthConfig(c, depth) })
}

func desktopSubagentConcurrency(n int) int {
	total, _ := agent.NormalizeConcurrencyLimits(n, 0)
	return total
}

func desktopParallelWriters(writers, total int) int {
	_, w := agent.NormalizeConcurrencyLimits(total, writers)
	return w
}

// SetMaxSubagentConcurrency sets the session-wide sub-agent concurrency cap (1–32).
func (a *App) SetMaxSubagentConcurrency(n int) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setMaxSubagentConcurrencyConfig(c, n) })
}

// SetMaxParallelWriters sets the concurrent writer cap (1–32, ≤ total concurrency).
func (a *App) SetMaxParallelWriters(n int) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return setMaxParallelWritersConfig(c, n) })
}

// SetAutoPlan is retained for older frontend bundles. Automatic plan mode is
// retired, so "off" is an idempotent compatibility call and enabling it is
// rejected without mutating user configuration or live controllers.
func (a *App) SetAutoPlan(mode string) error {
	return config.Default().SetAutoPlan(mode)
}

// SetDefaultToolApprovalMode updates the global Ask/Auto/YOLO default used only
// for newly-created desktop sessions. Existing tabs keep their persisted mode.
func (a *App) SetDefaultToolApprovalMode(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetDesktopDefaultToolApprovalMode(mode)
	})
}

// tl1741：SetDesktopAutopilot（新会话 autopilot 偏好三键 setter）随撤开关
// 退役——新会话恒默认 unattended（护栏：无有效 max_runtime 仍拒绝降级为关）；
// AutopilotMaxRuntime / AutopilotApprovalGrace 护栏键保留，config 手写可调。

// SetDesktopAutopilotAskTimeout configures the task-477 ask-timeout
// sub-option for newly-created desktop sessions. Off (the default) keeps the
// task-109 B4 terminal stop on the built-in 10-minute wait; on answers a
// timed-out high-risk ask with a refusal after `seconds` (1..3600, 0 = the
// built-in 15s) and lets the run continue. Existing tabs keep their persisted
// mode, exactly like the rest of the autopilot dials.
func (a *App) SetDesktopAutopilotAskTimeout(enabled bool, seconds int) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		if err := c.SetExperimentalAutopilotAskTimeout(enabled); err != nil {
			return err
		}
		if enabled && seconds != 0 {
			return c.SetAutopilotAskWaitSeconds(seconds)
		}
		return nil
	})
}

// SetDesktopAutopilotAskAutoContinue configures the task-544 ask
// auto-continue sub-option for newly-created desktop sessions. Off (the
// default) keeps the idle stop after an answered ask byte-for-byte; on resumes
// a turn that stopped right after the answer with exactly one host
// continuation turn carrying the recorded decision. It is independent of the
// task-477 timeout pair, and existing tabs keep their persisted mode, exactly
// like the rest of the autopilot dials.
func (a *App) SetDesktopAutopilotAskAutoContinue(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalAutopilotAskAutoContinue(enabled)
	})
}

// 任务 1084：高风险操作授权清单（5 checkbox）+ ask 轮次上限。授权两级由硬
// 到软：①实验室勾选（最硬）②决策模式条目（次硬）；记忆不算授权源。默认
// 全不勾 = 出厂五类全要问（保守）；勾选 = 该类高风险动作免 ask 直接执行。

// SetAuthorizeOutboundSend 勾选/取消「对外发送」授权。
func (a *App) SetAuthorizeOutboundSend(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeOutboundSend(enabled)
	})
}

// SetAuthorizeDataMigrationDelete 勾选/取消「数据迁移与删除」授权。
func (a *App) SetAuthorizeDataMigrationDelete(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeDataMigrationDelete(enabled)
	})
}

// SetAuthorizeDestructiveChange 勾选/取消「破坏性变更」授权。
func (a *App) SetAuthorizeDestructiveChange(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeDestructiveChange(enabled)
	})
}

// SetAuthorizeNewTechRoute 勾选/取消「新技术路线选择」授权。
func (a *App) SetAuthorizeNewTechRoute(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizeNewTechRoute(enabled)
	})
}

// SetAuthorizePaidQuotaAlloc 勾选/取消「付费额度分配」授权。
func (a *App) SetAuthorizePaidQuotaAlloc(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAuthorizePaidQuotaAlloc(enabled)
	})
}

// SetExperimentalAskRoundLimit 开关 ask 轮次上限实验功能。
func (a *App) SetExperimentalAskRoundLimit(enabled bool) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetExperimentalAskRoundLimit(enabled)
	})
}

// SetAskRoundLimit 设置 ask 轮次上限数值（0=无限制，有效值 0 或 2..100；1 非法）。
func (a *App) SetAskRoundLimit(limit int) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		return c.SetAskRoundLimit(limit)
	})
}

// SetDefaultAutoRecoveryCheckpoint is retained as a no-op Wails surface for
// older generated frontends. Auto Guard is always built into Auto.
func (a *App) SetDefaultAutoRecoveryCheckpoint(_ bool) error { return nil }

func officialProviderTemplate(kind, pricingLanguage string) ([]config.ProviderEntry, string, error) {
	_ = pricingLanguage // display language no longer selects list-price tables
	webSearchEnabled := true
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "deepseek", "deepseek-official":
		// Freeze the official USD regional table; display currency is independent.
		return []config.ProviderEntry{{
			Name:            "deepseek",
			Kind:            "openai",
			BaseURL:         "https://api.deepseek.com",
			Models:          []string{"deepseek-v4-flash", "deepseek-v4-pro"},
			Default:         "deepseek-v4-flash",
			APIKeyEnv:       "DEEPSEEK_API_KEY",
			BalanceURL:      "https://api.deepseek.com/user/balance",
			Thinking:        "enabled",
			WebSearch:       &webSearchEnabled,
			ContextWindow:   1_000_000,
			BillingCurrency: "USD",
			BillingMode:     "payg",
			Prices:          config.DeepSeekV4PricesForCurrency("USD"),
			ModelOverrides: map[string]config.ProviderModelOverride{
				"deepseek-v4-flash": {SupportedEfforts: []string{"disabled", "low", "high", "max"}, DefaultEffort: "high"},
				"deepseek-v4-pro":   {SupportedEfforts: []string{"disabled", "low", "high", "max"}, DefaultEffort: "high"},
			},
		}}, "DEEPSEEK_API_KEY", nil
	default:
		return nil, "", fmt.Errorf("unknown official provider template %q", kind)
	}
}

func chatProviderModels(models []string) []string {
	out := make([]string, 0, len(models))
	seen := map[string]bool{}
	for _, model := range models {
		model = strings.TrimSpace(model)
		if model == "" || seen[model] || !config.IsLikelyChatModel(model) {
			continue
		}
		seen[model] = true
		out = append(out, model)
	}
	return out
}

func providerVisionModels(models, visionModels []string) []string {
	enabled := map[string]bool{}
	for _, model := range models {
		enabled[model] = true
	}
	out := make([]string, 0, len(visionModels))
	for _, model := range chatProviderModels(visionModels) {
		if enabled[model] {
			out = append(out, model)
		}
	}
	return out
}

func providerDefaultForModels(currentDefault string, models []string) string {
	currentDefault = strings.TrimSpace(currentDefault)
	if currentDefault != "" {
		if slices.Contains(models, currentDefault) {
			return currentDefault
		}
	}
	if len(models) > 0 {
		return models[0]
	}
	return ""
}

func saveProviderConfig(c *config.Config, p ProviderView) error {
	if c == nil {
		return fmt.Errorf("config is nil")
	}
	e := config.ProviderEntry{Name: p.Name}
	existing := false
	for i := range c.Providers {
		if c.Providers[i].Name == p.Name {
			e = c.Providers[i]
			existing = true
			break
		}
	}
	original := e
	e.Name = p.Name
	if p.DisplayName != nil {
		e.DisplayName = strings.TrimSpace(*p.DisplayName)
	}
	// nil keeps the stored flag: an older frontend that sends no `hidden` field must
	// not silently unhide a connection on save.
	if p.Hidden != nil {
		e.Hidden = *p.Hidden
	}
	e.Kind = p.Kind
	e.BaseURL = p.BaseURL
	e.ChatURL = strings.TrimSpace(p.ChatURL)
	e.RequestURL = strings.TrimSpace(p.RequestURL)
	if strings.EqualFold(strings.TrimSpace(e.Kind), "openai") && e.RequestURL != "" {
		e.ChatURL = e.RequestURL
	}
	e.ModelsURL = strings.TrimSpace(p.ModelsURL)
	e.APIKeyEnv = p.APIKeyEnv
	e.Headers = p.Headers
	e.ExtraBody = p.ExtraBody
	e.AuthHeader = p.AuthHeader
	e.NoProxy = p.NoProxy
	e.BalanceURL = strings.TrimSpace(p.BalanceURL)
	e.ContextWindow = p.ContextWindow
	e.ReasoningProtocol = p.ReasoningProtocol
	e.Thinking = providerThinkingForSettings(p.Thinking)
	// Settings exposes this switch only for verified endpoints. Preserve an
	// existing advanced override, but never carry an official default to a new URL.
	if config.IsOfficialDeepSeekSearchEndpoint(&e) {
		enabled := p.WebSearch
		e.WebSearch = &enabled
	} else if !config.SupportsServerWebSearch(&e) || !existing || config.IsOfficialDeepSeekSearchEndpoint(&original) {
		e.WebSearch = nil
	}
	e.SupportedEfforts = p.SupportedEfforts
	e.DefaultEffort = p.DefaultEffort
	e.Model = ""
	e.Models = nil
	e.Default = ""
	e.VisionModels = nil
	models := chatProviderModels(p.Models)
	if len(models) > 0 {
		e.Model = models[0] // also satisfies validateProvider's model requirement
		e.Models = models
		e.VisionModels = providerVisionModels(models, original.VisionModels)
		e.ModelOverrides = providerModelOverridesForSave(p.ModelOverrides, models)
		if p.VisionModelsSet || len(p.VisionModels) > 0 {
			e.Vision = false
			e.VisionModels = providerVisionModels(models, p.VisionModels)
		}
		e.HighSpeedModels = providerVisionModels(models, p.HighSpeedModels)
		if len(models) > 1 {
			e.Default = providerDefaultForModels(p.Default, models)
		}
	} else {
		e.Vision = false
		e.VisionModels = nil
		e.ModelOverrides = nil
	}
	if err := config.ValidateProviderEndpoint(&e); err != nil {
		return err
	}
	if err := c.UpsertProvider(e); err != nil {
		return err
	}
	addProviderAccess(c, p.Name)
	return nil
}

// RenameProviderConnections updates display metadata only; route identities and
// other settings are read from the latest configuration under the edit lock.
func (a *App) RenameProviderConnections(names []string, displayName string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return renameProviderConnections(c, names, displayName) })
}

func renameProviderConnections(c *config.Config, names []string, displayName string) error {
	for _, name := range names {
		if _, ok := c.Provider(name); !ok {
			return fmt.Errorf("provider %q not found", name)
		}
	}
	for _, name := range names {
		p, _ := c.Provider(name)
		p.DisplayName = strings.TrimSpace(displayName)
	}
	return nil
}

// SaveProvider adds or updates a provider. Enabled models are persisted through
// `models` even when only one model is selected, while `model` remains populated
// in-memory for validation/back-compat. The shared key/endpoint live on the entry.
func (a *App) SaveProvider(p ProviderView) error {
	return a.applyModelConfigChange(func(c *config.Config) error {
		return saveProviderConfig(c, p)
	})
}

// SetProviderWebSearch updates every provider represented by one Settings
// access card in a single config transaction. Legacy DeepSeek aliases can
// remain separate when their custom transport fields differ, so changing only
// the first profile would leave the grouped control in a contradictory state.
func (a *App) SetProviderWebSearch(names []string, enabled bool) error {
	return a.applyModelConfigChange(func(c *config.Config) error {
		return setProviderWebSearchConfig(c, names, enabled)
	})
}

func setProviderWebSearchConfig(c *config.Config, names []string, enabled bool) error {
	seen := make(map[string]bool, len(names))
	providers := make([]*config.ProviderEntry, 0, len(names))
	for _, rawName := range names {
		name := strings.TrimSpace(rawName)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		entry, ok := c.Provider(name)
		if !ok {
			return fmt.Errorf("provider %q not found", name)
		}
		if !config.IsOfficialDeepSeekSearchEndpoint(entry) {
			return fmt.Errorf("provider %q does not support configurable server-side web search", name)
		}
		providers = append(providers, entry)
	}
	if len(providers) == 0 {
		return fmt.Errorf("provider list is empty")
	}
	for _, entry := range providers {
		value := enabled
		entry.WebSearch = &value
	}
	return nil
}

func providerModelOverridesForCatalog(overrides map[string]config.ProviderModelOverride, models []string) map[string]config.ProviderModelOverride {
	if len(overrides) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(models))
	for _, model := range models {
		allowed[model] = true
	}
	filtered := make(map[string]config.ProviderModelOverride, len(overrides))
	for model, override := range overrides {
		if allowed[model] {
			filtered[model] = override
		}
	}
	if len(filtered) == 0 {
		return nil
	}
	return filtered
}

func applyProviderModelCatalogUpdate(c *config.Config, update ProviderModelCatalogUpdate, credentialsRevision string) (bool, error) {
	if c == nil {
		return false, fmt.Errorf("config is nil")
	}
	current, ok := c.Provider(strings.TrimSpace(update.Name))
	if !ok || strings.TrimSpace(update.ExpectedFingerprint) == "" ||
		providerModelCatalogFingerprintForCredentials(*current, credentialsRevision) != strings.TrimSpace(update.ExpectedFingerprint) {
		return false, nil
	}
	models := chatProviderModels(update.Models)
	if len(models) == 0 {
		return false, fmt.Errorf("provider %q model catalog is empty", update.Name)
	}

	next := *current
	visionConfigured := next.Vision || next.VisionModels != nil
	next.Model = models[0] // keep validation/back-compat populated
	next.Models = models
	next.Default = ""
	if len(models) > 1 {
		next.Default = providerDefaultForModels(update.Default, models)
	}
	next.Vision = false
	if visionConfigured {
		next.VisionModels = providerVisionModels(models, update.VisionModels)
	} else {
		next.VisionModels = nil
	}
	next.ModelOverrides = providerModelOverridesForCatalog(next.ModelOverrides, models)
	if config.ProviderEntriesConfigEqual(*current, next) {
		return false, nil
	}
	if err := c.UpsertProvider(next); err != nil {
		return false, err
	}
	return true, nil
}

// SaveProviderModelCatalogs applies only model-catalog fields. Each update is
// compared against the provider snapshot that launched discovery while the
// config edit lock is held, so an older async completion cannot overwrite newer
// provider edits. Stale updates are skipped rather than treated as failures.
func (a *App) SaveProviderModelCatalogs(updates []ProviderModelCatalogUpdate) ([]string, error) {
	if len(updates) == 0 {
		return []string{}, nil
	}
	applied := make([]string, 0, len(updates))
	if err := func() error {
		unlock := config.LockUserConfigEdits()
		defer unlock()
		cfg, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		observedCredentialsRevision := providerCredentialsRevision()
		if a.providerCatalogBeforeCredentialLockHook != nil {
			a.providerCatalogBeforeCredentialLockHook(observedCredentialsRevision)
		}
		unlockCredentials, err := config.LockUserCredentialEdits()
		if err != nil {
			return err
		}
		defer unlockCredentials()
		// Re-read while holding the same lock as every Reasonix credential
		// writer, then keep that lock through the config commit. A rotation that
		// won the race therefore invalidates the request fingerprint.
		credentialsRevision := providerCredentialsRevision()
		baseline := cfg.ModelSettingsBaseline()
		for _, update := range updates {
			changed, err := applyProviderModelCatalogUpdate(cfg, update, credentialsRevision)
			if err != nil {
				return err
			}
			if changed {
				applied = append(applied, strings.TrimSpace(update.Name))
			}
		}
		if len(applied) == 0 {
			return nil
		}
		return cfg.SaveModelSettingsTo(path, baseline)
	}(); err != nil {
		return []string{}, err
	}
	if len(applied) == 0 {
		return applied, nil
	}
	a.modelSettingsSaved("provider model catalogs")
	return applied, nil
}

// SaveProviderWithKey saves a custom provider and its credential as one settings
// transaction, then rebuilds once after both are visible to the runtime.
func (a *App) SaveProviderWithKey(p ProviderView, key string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider", func(c *config.Config) error {
		if err := saveProviderConfig(c, p); err != nil {
			return err
		}
		env, err := c.StageModelCredentialLocked(key)
		if err != nil {
			return err
		}
		for i := range c.Providers {
			if c.Providers[i].Name == p.Name {
				c.Providers[i].APIKeyEnv = env
			}
		}
		return nil
	})
}

// UpgradeDeepSeekProviderAccess applies the explicit Settings action for an
// official legacy OpenAI entry. The config package performs a narrow raw-TOML
// edit so unrelated and future fields are not lost to a full config render.
func (a *App) UpgradeDeepSeekProviderAccess(name string) (string, error) {
	changed, err := config.UpgradeDeepSeekProviderProtocolUserConfig(name)
	if err != nil {
		return "", err
	}
	if !changed {
		return "", fmt.Errorf("DeepSeek provider %q is not eligible for the recommended protocol upgrade", name)
	}
	a.modelSettingsSaved("DeepSeek provider protocol")
	return "", nil
}

// AddProviderPresetAccess installs one editable custom-provider preset. Unlike
// official built-ins, these entries are saved as normal providers so users can
// tweak endpoints, model lists, and capability overrides after the one-click
// setup path.
func (a *App) AddProviderPresetAccess(id, key string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider access", func(c *config.Config) error { return addProviderPresetConfig(c, id, key) })
}

func addProviderPresetConfig(c *config.Config, id, key string) error {
	preset, ok := config.CuratedProviderPreset(id)
	if !ok {
		return fmt.Errorf("unknown provider preset %q", id)
	}
	if len(preset.Entries) == 0 {
		return fmt.Errorf("provider preset %q has no provider entries", id)
	}
	keyEnv := strings.TrimSpace(preset.KeyEnv)
	if keyEnv == "" {
		for _, e := range preset.Entries {
			if keyEnv = strings.TrimSpace(e.APIKeyEnv); keyEnv != "" {
				break
			}
		}
	}
	missing, _, conflicts := providerPresetInstallPlan(c, preset)
	if len(conflicts) > 0 {
		return providerPresetAlreadyAddedError(preset.ID, conflicts)
	}
	if len(missing) == 0 {
		return nil
	}
	names := make([]string, 0, len(missing))
	for _, e := range missing {
		if strings.TrimSpace(key) != "" {
			e.APIKeyEnv = keyEnv
		}
		if e.DisplayName == "" {
			e.DisplayName = preset.Label
		}
		if err := c.UpsertProvider(e); err != nil {
			return err
		}
		names = append(names, e.Name)
	}
	addProviderAccess(c, names...)
	if preset.ID == "opencode-go-recommended" && providerDefaultNeedsReplacement(c) {
		if err := c.SetDefaultModel("opencode-go/glm-5.3"); err != nil {
			return err
		}
	}
	if strings.TrimSpace(key) != "" {
		env, err := c.StageModelCredentialLocked(key)
		if err != nil {
			return err
		}
		for _, route := range preset.Entries {
			if entry, ok := c.Provider(route.Name); ok {
				entry.APIKeyEnv = env
			}
		}
	}
	return nil
}

func providerDefaultNeedsReplacement(c *config.Config) bool {
	if c == nil || strings.TrimSpace(c.DefaultModel) == "" {
		return true
	}
	entry, ok := c.ResolveModel(c.DefaultModel)
	return !ok || !entry.Configured()
}

// ResetProviderPresetAccess intentionally overwrites same-name provider entries
// with the curated preset template. It only mutates config; provider secrets stay
// in Reasonix home .env under whichever api_key_env the resulting preset uses.
func (a *App) ResetProviderPresetAccess(id string) error {
	return a.applyModelConfigChange(func(c *config.Config) error { return resetProviderPresetConfig(c, id) })
}

func resetProviderPresetConfig(c *config.Config, id string) error {
	preset, ok := config.CuratedProviderPreset(id)
	if !ok {
		return fmt.Errorf("unknown provider preset %q", id)
	}
	if len(preset.Entries) == 0 {
		return fmt.Errorf("provider preset %q has no provider entries", id)
	}
	if existing := existingProviderNames(c, preset.Entries); len(existing) == 0 {
		return providerPresetNoExistingProviderError(preset.ID)
	}
	names := make([]string, 0, len(preset.Entries))
	for _, e := range preset.Entries {
		if existing, ok := c.Provider(e.Name); ok {
			e.APIKeyEnv = existing.APIKeyEnv
		}
		if err := c.UpsertProvider(e); err != nil {
			return err
		}
		names = append(names, e.Name)
	}
	addProviderAccess(c, names...)
	return nil
}

func existingProviderNames(c *config.Config, entries []config.ProviderEntry) []string {
	if c == nil || len(entries) == 0 {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		if _, ok := c.Provider(name); ok {
			names = append(names, name)
		}
	}
	return names
}

// providerPresetInstallPlan makes preset installation idempotent while still
// refusing to overwrite a same-name provider that belongs to another route.
// Existing entries that match the preset's provider identity are preserved;
// modified entries are reported separately, and only missing entries are
// returned for installation.
func providerPresetInstallPlan(c *config.Config, preset config.ProviderPreset) (missing, modified []config.ProviderEntry, conflicts []string) {
	if c == nil {
		return append([]config.ProviderEntry(nil), preset.Entries...), nil, nil
	}
	for _, entry := range preset.Entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" {
			continue
		}
		existing, ok := c.Provider(name)
		if !ok {
			missing = append(missing, entry)
			continue
		}
		if providerEntryCoreMatches(*existing, entry) {
			continue
		}
		if providerEntryBelongsToPreset(*existing, preset, entry) {
			modified = append(modified, entry)
			continue
		}
		conflicts = append(conflicts, name)
	}
	return missing, modified, conflicts
}

func providerPresetAlreadyAddedError(id string, names []string) error {
	return fmt.Errorf("provider preset %q cannot be added because provider name(s) already exist: %s; edit, rename, or remove the existing provider before adding it again", id, strings.Join(names, ", "))
}

func providerPresetNoExistingProviderError(id string) error {
	return fmt.Errorf("provider preset %q cannot be reset because no same-name provider exists; add the preset instead", id)
}

// FetchProviderModels probes the provider's OpenAI-compatible model-list
// endpoint and returns the available model IDs. This is a settings-only helper:
// it never touches chat request serialization or provider-visible prompt data.
// The probe rides the configured network proxy so a broken proxy path fails
// here, at setup time, instead of succeeding and stalling chat later (#9560).
func (a *App) FetchProviderModelCatalog(p ProviderView) ([]ProviderModelCapabilityView, error) {
	return a.FetchProviderModelCatalogDraft(p, "")
}

// FetchProviderModels is the legacy ID-only wrapper retained for older
// frontends and callers.
func (a *App) FetchProviderModels(p ProviderView) ([]string, error) {
	catalog, err := a.FetchProviderModelCatalog(p)
	if err != nil {
		return []string{}, err
	}
	models := make([]string, 0, len(catalog))
	for _, model := range catalog {
		models = append(models, model.Model)
	}
	return nonNil(chatProviderModels(models)), nil
}

// networkProxySpecForRoot resolves the effective proxy policy chat requests use
// for this workspace. The load includes project reasonix.toml and project .env
// expansion but never pins provider credentials into the process environment.
// A missing or unreadable config falls back to the default policy rather than
// blocking model discovery.
func (a *App) networkProxySpecForRoot(root string) netclient.ProxySpec {
	cfg, err := config.LoadForRootWithoutCredentialsReadOnly(root)
	if err != nil || cfg == nil {
		return netclient.ProxySpec{}
	}
	return cfg.NetworkProxySpec()
}

// withProbeDirectHost mirrors the runtime's per-provider no_proxy bypass for the
// unsaved editor state: when the edited provider is marked no_proxy, its
// endpoint must also be probed directly. Custom proxy mode wins over provider
// no_proxy, matching NetworkProxySpec's behavior.
func withProbeDirectHost(spec netclient.ProxySpec, baseURL string, noProxy bool) netclient.ProxySpec {
	if !noProxy || netclient.NormalizeMode(spec.Mode) == netclient.ModeCustom {
		return spec
	}
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return spec
	}
	host := u.Hostname()
	if host == "" || slices.Contains(spec.DirectHosts, host) {
		return spec
	}
	spec.DirectHosts = append([]string{host}, spec.DirectHosts...)
	return spec
}

// FetchAllProviderModels fetches model lists for all providers in a single
// batch. Models are fetched concurrently (up to 4 parallel requests) and
// returned as a map keyed by provider name. Errors for individual providers
// are recorded as nil entries; callers should handle missing keys.
func (a *App) FetchAllProviderModels(providers []ProviderView) map[string][]string {
	results := make(map[string][]string, len(providers))
	var mu sync.Mutex
	g, ctx := errgroup.WithContext(a.reqCtx())
	g.SetLimit(4)
	root := a.activeWorkspaceRoot()
	proxy := a.networkProxySpecForRoot(root)
	for i := range providers {
		p := providers[i]
		g.Go(func() error {
			e := config.ProviderEntry{
				Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, ChatURL: p.ChatURL, RequestURL: p.RequestURL,
				ModelsURL:  strings.TrimSpace(p.ModelsURL),
				APIKeyEnv:  p.APIKeyEnv,
				Headers:    p.Headers,
				AuthHeader: p.AuthHeader, NoProxy: p.NoProxy,
			}
			e.ResolveAPIKeyForRoot(root)
			ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			models, err := e.FetchModelsWithProxy(ctx, withProbeDirectHost(proxy, e.BaseURL, e.NoProxy))
			if err != nil {
				// Omit failed providers so the frontend can retry them through
				// the cached single-provider path without emitting JSON null.
				return nil
			}
			mu.Lock()
			defer mu.Unlock()
			results[p.Name] = nonNil(chatProviderModels(models))
			return nil
		})
	}
	_ = g.Wait()
	return results
}

// FetchAllProviderModelCatalogs is the metadata-preserving batch companion to
// FetchAllProviderModels. Individual provider failures are omitted so callers
// can retry them through the single-provider path.
func (a *App) FetchAllProviderModelCatalogs(providers []ProviderView) map[string][]ProviderModelCapabilityView {
	results := make(map[string][]ProviderModelCapabilityView, len(providers))
	var mu sync.Mutex
	g, ctx := errgroup.WithContext(a.reqCtx())
	sem := make(chan struct{}, 4)
	for _, p := range providers {
		g.Go(func() error {
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return ctx.Err()
			}
			defer func() { <-sem }()
			catalog, err := a.FetchProviderModelCatalog(p)
			if err != nil {
				return nil
			}
			mu.Lock()
			if catalog == nil {
				catalog = []ProviderModelCapabilityView{}
			}
			results[p.Name] = catalog
			mu.Unlock()
			return nil
		})
	}
	_ = g.Wait()
	return results
}

// SetProviderKey writes a secret to Reasonix's global .env under the given
// env-var name (the one a provider's api_key_env points at) and rebuilds so it
// resolves immediately.
func (a *App) SetProviderKey(apiKeyEnv, value string) (string, error) {
	apiKeyEnv = strings.TrimSpace(apiKeyEnv)
	if apiKeyEnv == "" {
		return "", fmt.Errorf("this provider has no api_key_env set")
	}
	return a.applyModelConfigChangeWithWarning("provider key", func(c *config.Config) error {
		names := []string{}
		for _, p := range c.Providers {
			if p.APIKeyEnv == apiKeyEnv {
				names = append(names, p.Name)
			}
		}
		if len(names) == 0 {
			return fmt.Errorf("no connection uses this credential; edit the connection instead")
		}
		env, err := c.StageModelCredentialLocked(value)
		if err != nil {
			return err
		}
		for i := range c.Providers {
			if c.Providers[i].APIKeyEnv == apiKeyEnv {
				c.Providers[i].APIKeyEnv = env
				addProviderAccess(c, c.Providers[i].Name)
			}
		}
		return nil
	})
}

// SaveProviderKey writes a provider secret without rebuilding the chat runtime.
// It is used by settings probes that need credentials only for a model-list
// request; explicit "save key" actions still call SetProviderKey.
func (a *App) SaveProviderKey(apiKeyEnv, value string) (string, error) {
	if strings.TrimSpace(apiKeyEnv) == "" {
		return "", fmt.Errorf("this provider has no api_key_env set")
	}
	return a.SetProviderKey(apiKeyEnv, value)
}

// ClearProviderKey removes a provider secret from Reasonix's global .env
// and rebuilds so the provider immediately becomes unauthenticated.
func (a *App) ClearProviderKey(apiKeyEnv string) error {
	_, err := a.SetProviderKey(apiKeyEnv, "")
	return err
}

// SetPermissionMode sets the writer-fallback mode (ask|allow|deny).
func (a *App) SetPermissionMode(mode string) error {
	return a.applyConfigChange(func(c *config.Config) error { return c.SetPermissionMode(mode) })
}

// AddPermissionRule appends a rule to the allow/ask/deny list.
func (a *App) AddPermissionRule(list, rule string) error {
	return a.applyConfigChange(func(c *config.Config) error { return c.AddPermissionRule(list, rule) })
}

// RemovePermissionRule drops a rule from the allow/ask/deny list.
func (a *App) RemovePermissionRule(list, rule string) error {
	return a.applyConfigChange(func(c *config.Config) error {
		_, err := c.RemovePermissionRule(list, rule)
		return err
	})
}

// ReloadSettings rebuilds the active controller from the current config without
// changing any config file. It lets manual config.toml edits take effect.
func (a *App) ReloadSettings() error {
	if err := a.ensureActiveTabRebuildAllowed("settings"); err != nil {
		return err
	}
	// A manual Git Bash/Bash repair changes the host filesystem without a
	// config write. The explicit reload action is the user's request to re-check
	// that environment now rather than wait for the discovery TTL.
	sandbox.InvalidateShellInventory()
	if err := a.rebuild(); err != nil {
		// The on-disk config already diverged from the runtime; retry the
		// refresh once the other window releases the session lease.
		if _, ok := a.deferredRebuildWarning("settings", err); ok {
			return nil
		}
		return err
	}
	return nil
}

// SetSandbox updates the bash sandbox mode, network egress, and workspace root.
//
// 任务 634：allowWrite 参数保留（Wails 桥签名不变）但不再持久化。此前它把
// 面板传入的列表写进用户级 config.toml 的 [sandbox] allow_write，而运行时
// 读的是 merged 配置——项目 reasonix.toml 定义该键时整表遮蔽用户级，面板
// 改动既到不了运行时，也会把项目条目静默提升进用户级（其他工作区被放大授权）。
// 项目写目录列已改走 AddAuthorizedWriteDirForTab / RemoveAuthorizedWriteDirForTab
// （scope 0）：写它声明的层级（项目文件）并热更 live 基线，会话忙时也可用。
func (a *App) SetSandbox(bash string, network bool, workspaceRoot string, allowWrite []string, shell string) error {
	_ = allowWrite
	return a.applyConfigChange(func(c *config.Config) error {
		c.Sandbox.Bash = bash
		c.Sandbox.Network = network
		c.Sandbox.WorkspaceRoot = strings.TrimSpace(workspaceRoot)
		c.Tools.Shell.Prefer = strings.TrimSpace(shell)
		return nil
	})
}

// SetOptimisticWrite toggles the optimistic-concurrency write mode (#9213).
// When enabled, path-bound file writers skip the whole-path serialization wait
// and rely on write-if-unchanged ("expected") stale-content detection instead.
//
// Task 374fix: the flag takes effect after a restart (its own hint says so),
// so persistence must not be held hostage by the active-tab rebuild — a fresh
// machine with no sessions ("no active tab") or a busy runtime used to turn a
// successful save into a bounced checkbox. The value is saved through the
// light path first; the live rebuild is then attempted once, and any failure
// degrades to a warning string (returned to the frontend, which shows it
// instead of bouncing the checkbox) — the save has already landed.
func (a *App) SetOptimisticWrite(enabled bool) (string, error) {
	if err := a.applyConfigOnly(func(c *config.Config) error {
		c.Sandbox.OptimisticWrite = enabled
		return nil
	}); err != nil {
		return "", err
	}
	if err := a.rebuildSetting("optimistic parallel writes"); err != nil {
		if warning, ok := a.deferredRebuildWarning("optimistic parallel writes", err); ok {
			return warning, nil
		}
		slog.Warn("desktop: optimistic-write rebuild deferred; the saved change takes effect after a restart",
			"enabled", enabled, "err", secrets.RedactError(err))
		return "Optimistic parallel writes saved — the change takes effect after a restart.", nil
	}
	return "", nil
}

// SetNetwork updates ordinary outbound proxy settings.
func (a *App) SetNetwork(n NetworkView) error {
	return a.applyConfigChange(func(c *config.Config) error {
		return c.SetNetwork(config.NetworkConfig{
			ProxyMode: n.ProxyMode,
			ProxyURL:  n.ProxyURL,
			NoProxy:   n.NoProxy,
			Proxy: config.NetworkProxyConfig{
				Type:     n.Proxy.Type,
				Server:   n.Proxy.Server,
				Port:     n.Proxy.Port,
				Username: n.Proxy.Username,
				Password: n.Proxy.Password,
			},
		})
	})
}

func (a *App) SetBotSettings(b BotSettingsView) error {
	err := a.applyConfigOnly(func(c *config.Config) error {
		c.Bot.Enabled = b.Enabled
		c.Bot.Model = strings.TrimSpace(b.Model)
		c.Bot.ToolApprovalMode = normalizeBotConnectionToolApprovalMode(b.ToolApprovalMode)
		c.Bot.MaxSteps = b.MaxSteps
		c.Bot.DebounceMs = b.DebounceMs
		c.Bot.QueueMode = strings.TrimSpace(b.QueueMode)
		c.Bot.QueueCap = b.QueueCap
		c.Bot.QueueDrop = strings.TrimSpace(b.QueueDrop)
		c.Bot.IgnoreSelfMessages = b.IgnoreSelfMessages
		c.Bot.SelfUserIDs = config.BotSelfUserIDs{
			QQ:       trimList(b.SelfUserIDs.QQ),
			Feishu:   trimList(b.SelfUserIDs.Feishu),
			Weixin:   trimList(b.SelfUserIDs.Weixin),
			Dingtalk: trimList(b.SelfUserIDs.Dingtalk),
		}
		c.Bot.Control = config.BotControlConfig{
			Enabled:  b.Control.Enabled,
			Addr:     strings.TrimSpace(b.Control.Addr),
			TokenEnv: strings.TrimSpace(b.Control.TokenEnv),
		}
		c.Bot.Pairing = config.BotPairingConfig{
			Enabled:               b.Pairing.Enabled,
			RequestTTLMinutes:     b.Pairing.RequestTTLMinutes,
			MaxPendingPerPlatform: b.Pairing.MaxPendingPerPlatform,
		}
		c.Bot.Routes = botRouteConfigs(b.Routes)
		c.Bot.Allowlist = config.BotAllowlist{
			Enabled:           b.Allowlist.Enabled,
			AllowAll:          b.Allowlist.AllowAll,
			QQUsers:           trimList(b.Allowlist.QQUsers),
			FeishuUsers:       trimList(b.Allowlist.FeishuUsers),
			WeixinUsers:       trimList(b.Allowlist.WeixinUsers),
			QQApprovers:       trimList(b.Allowlist.QQApprovers),
			FeishuApprovers:   trimList(b.Allowlist.FeishuApprovers),
			WeixinApprovers:   trimList(b.Allowlist.WeixinApprovers),
			QQAdmins:          trimList(b.Allowlist.QQAdmins),
			FeishuAdmins:      trimList(b.Allowlist.FeishuAdmins),
			WeixinAdmins:      trimList(b.Allowlist.WeixinAdmins),
			QQGroups:          trimList(b.Allowlist.QQGroups),
			FeishuGroups:      trimList(b.Allowlist.FeishuGroups),
			WeixinGroups:      trimList(b.Allowlist.WeixinGroups),
			DingtalkUsers:     trimList(b.Allowlist.DingtalkUsers),
			DingtalkApprovers: trimList(b.Allowlist.DingtalkApprovers),
			DingtalkAdmins:    trimList(b.Allowlist.DingtalkAdmins),
			DingtalkGroups:    trimList(b.Allowlist.DingtalkGroups),
		}
		c.Bot.QQ = config.QQBotConfig{
			Enabled:          b.QQ.Enabled,
			AppID:            strings.TrimSpace(b.QQ.AppID),
			AppSecretEnv:     strings.TrimSpace(b.QQ.AppSecretEnv),
			Sandbox:          b.QQ.Sandbox,
			Model:            strings.TrimSpace(b.QQ.Model),
			ToolApprovalMode: normalizeBotConnectionToolApprovalMode(b.QQ.ToolApprovalMode),
			WorkspaceRoot:    strings.TrimSpace(b.QQ.WorkspaceRoot),
			Access:           botAccessConfigFromView(b.QQ.Access),
		}
		c.Bot.Feishu = config.FeishuBotConfig{
			Enabled:            b.Feishu.Enabled,
			Domain:             botDomainOrDefault(b.Feishu.Domain),
			AppID:              strings.TrimSpace(b.Feishu.AppID),
			AppSecretEnv:       strings.TrimSpace(b.Feishu.AppSecretEnv),
			VerificationToken:  strings.TrimSpace(b.Feishu.VerificationToken),
			Mode:               strings.TrimSpace(b.Feishu.Mode),
			WebhookPort:        b.Feishu.WebhookPort,
			RequireMention:     b.Feishu.RequireMention,
			OutboundMediaRoots: append([]string(nil), c.Bot.Feishu.OutboundMediaRoots...),
		}
		c.Bot.Weixin = config.WeixinBotConfig{
			Enabled:   b.Weixin.Enabled,
			AccountID: strings.TrimSpace(b.Weixin.AccountID),
			TokenEnv:  strings.TrimSpace(b.Weixin.TokenEnv),
			APIBase:   strings.TrimRight(strings.TrimSpace(b.Weixin.APIBase), "/"),
		}
		c.Bot.Dingtalk = dingtalkConfigFromView(b.Dingtalk, c.Bot.Dingtalk)
		c.Bot.Connections = botConnectionConfigs(b.Connections)
		return nil
	})
	if err == nil {
		a.refreshBotRuntimeAsync()
	}
	return err
}

// SetBotConnectionToolApprovalMode updates a single connection's tool approval
// mode without restarting the bot gateway. Only the connection's mode field is
// persisted; existing sessions on the running gateway are updated in-place.
func (a *App) SetBotConnectionToolApprovalMode(connID, mode string) error {
	connID = strings.TrimSpace(connID)
	mode = normalizeBotConnectionToolApprovalMode(mode)
	runtimeConnID := connID
	err := a.applyConfigOnly(func(c *config.Config) error {
		for i := range c.Bot.Connections {
			candidateRuntimeID := botruntime.ConnectionRuntimeID(c.Bot.Connections[i])
			if candidateRuntimeID == "" {
				candidateRuntimeID = strings.TrimSpace(c.Bot.Connections[i].ID)
			}
			if c.Bot.Connections[i].ID == connID || candidateRuntimeID == connID {
				c.Bot.Connections[i].ToolApprovalMode = mode
				c.Bot.Connections[i].UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				runtimeConnID = candidateRuntimeID
				return nil
			}
		}
		return fmt.Errorf("connection %q not found", connID)
	})
	if err != nil {
		return err
	}
	if a.botRuntime != nil {
		a.botRuntime.UpdateConnectionToolApprovalMode(runtimeConnID, mode)
	}
	return nil
}

// SetBotDingtalkToolApprovalMode 更新 legacy [bot.dingtalk] 的工具审批模式，
// 不重启 bot runtime：写入配置并热更新运行中 gateway 的
// ConnectionChannels["dingtalk"]（由 desktopBotChannelsWithLegacyDingtalk 注入），
// 已建会话同步生效。用于设置面板的权限选择（避免全量 SetBotSettings 的重启跳变）。
func (a *App) SetBotDingtalkToolApprovalMode(mode string) error {
	mode = normalizeBotConnectionToolApprovalMode(mode)
	err := a.applyConfigOnly(func(c *config.Config) error {
		c.Bot.Dingtalk.ToolApprovalMode = mode
		return nil
	})
	if err != nil {
		return err
	}
	if a.botRuntime != nil {
		a.botRuntime.UpdateConnectionToolApprovalMode(string(bot.PlatformDingtalk), mode)
	}
	return nil
}

func (a *App) SetBotSecret(envName, value string) error {
	envName = strings.TrimSpace(envName)
	if envName == "" {
		return fmt.Errorf("bot secret env name is empty")
	}
	if err := upsertDotEnv(envName, value); err != nil {
		return err
	}
	a.refreshBotRuntimeAsync()
	return nil
}

func (a *App) ClearBotSecret(envName string) error {
	envName = strings.TrimSpace(envName)
	if envName == "" {
		return fmt.Errorf("bot secret env name is empty")
	}
	if err := removeDotEnv(envName); err != nil {
		return err
	}
	a.refreshBotRuntimeAsync()
	return nil
}

// SetAgentParams updates sampling temperature and the base system prompt. The
// step arguments remain in the Wails contract for older frontends, but are
// retired and deliberately normalized to automatic execution.
func (a *App) SetAgentParams(temperature float64, maxSteps int, plannerMaxSteps int, systemPrompt string) error {
	return a.applyConfigChange(func(c *config.Config) error {
		c.Agent.Temperature = temperature
		c.Agent.MaxSteps = 0
		c.Agent.PlannerMaxSteps = 0
		c.Agent.SystemPrompt = systemPrompt
		return nil
	})
}

func (a *App) SetCompactRatio(ratio float64) error {
	_, err := a.applyConfigChangeWithWarning("context compaction threshold", func(c *config.Config) error {
		return c.SetCompactRatio(ratio)
	})
	return err
}

func (a *App) SetReasoningLanguage(lang string) error {
	if err := a.ensureLiveControllersRuntimeMutationAllowed("reasoning language"); err != nil {
		return err
	}
	var cfg *config.Config
	// Lock only the load-modify-save cycle; the live-controller fan-out below
	// must not hold the config edit lock.
	if err := func() error {
		unlock := config.LockUserConfigEdits()
		defer unlock()
		loaded, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		if err := loaded.SetReasoningLanguage(lang); err != nil {
			return err
		}
		if err := loaded.SaveTo(path); err != nil {
			return err
		}
		cfg = loaded
		return nil
	}(); err != nil {
		return err
	}
	a.applyReasoningLanguageToLiveControllers(cfg.ReasoningLanguage())
	return nil
}

func (a *App) applyReasoningLanguageToLiveControllers(fallback string) {
	type liveTab struct {
		root string
		ctrl control.SessionAPI
	}
	var tabs []liveTab
	a.mu.RLock()
	for _, tab := range a.tabs {
		if tab != nil && tab.Ctrl != nil {
			tabs = append(tabs, liveTab{root: tab.WorkspaceRoot, ctrl: tab.Ctrl})
		}
	}
	a.mu.RUnlock()
	for _, tab := range tabs {
		mode := fallback
		if cfg, err := config.LoadForRoot(tab.root); err == nil {
			mode = cfg.ReasoningLanguage()
		}
		tab.ctrl.SetReasoningLanguage(mode)
	}
}

func (a *App) applyResponseLanguageToLiveControllers(fallback string) {
	type liveTab struct {
		root string
		ctrl control.SessionAPI
	}
	var tabs []liveTab
	a.mu.RLock()
	for _, tab := range a.tabs {
		if tab != nil && tab.Ctrl != nil {
			tabs = append(tabs, liveTab{root: tab.WorkspaceRoot, ctrl: tab.Ctrl})
		}
	}
	a.mu.RUnlock()
	for _, tab := range tabs {
		mode := fallback
		if cfg, err := config.LoadForRoot(tab.root); err == nil {
			mode = cfg.ResponseLanguage()
		}
		tab.ctrl.SetResponseLanguage(mode)
	}
}

// trimList drops blank entries from a string slice (and returns a non-nil slice).
func trimList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if t := strings.TrimSpace(s); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// SetConnectionKey detaches a legacy shared credential before updating this connection.
// Empty values disable authentication for this connection without deleting another key.
func (a *App) SetConnectionKey(name, value string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider key", func(c *config.Config) error { return setConnectionCredentialConfig(c, name, value) })
}

// AddProviderConnection copies a preset or existing connection without sharing its credential.
func (a *App) AddProviderConnection(presetID, sourceName, key string) (string, error) {
	return a.addProviderConnection(presetID, sourceName, key, "", "")
}

// AddProviderConnectionWithURL overrides only the new connection, never the preset.
func (a *App) AddProviderConnectionWithURL(presetID, sourceName, key, baseURL string) (string, error) {
	baseURL = strings.TrimSpace(baseURL)
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
		return "", fmt.Errorf("invalid provider base URL")
	}
	return a.addProviderConnection(presetID, sourceName, key, baseURL, "")
}

// AddProviderConnectionWithOptions applies overrides to the new connection only.
func (a *App) AddProviderConnectionWithOptions(presetID, sourceName, key, baseURL, kind string) (string, error) {
	if kind != "" && kind != "openai" && kind != "responses" && kind != "anthropic" {
		return "", fmt.Errorf("invalid provider protocol")
	}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return "", fmt.Errorf("invalid provider base URL")
		}
	}
	return a.addProviderConnection(presetID, sourceName, key, baseURL, kind)
}

func (a *App) addProviderConnection(presetID, sourceName, key, baseURL, kind string) (string, error) {
	return a.applyModelConfigChangeWithWarning("provider access", func(c *config.Config) error {
		return addProviderConnectionConfig(c, presetID, sourceName, key, baseURL, kind)
	})
}

func addProviderConnectionConfig(c *config.Config, presetID, sourceName, key, baseURL, kind string) error {
	if kind != "" && kind != "openai" && kind != "responses" && kind != "anthropic" {
		return fmt.Errorf("invalid provider protocol")
	}
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" {
			return fmt.Errorf("invalid provider base URL")
		}
	}
	var connectionID [16]byte
	if _, err := rand.Read(connectionID[:]); err != nil {
		return err
	}
	entries, catalog, err := providerConnectionTemplate(c, presetID, sourceName)
	if err != nil {
		return err
	}
	endpoints := config.ProtocolEndpointsForCatalog(catalog)
	var prepared []config.ProviderEntry
	for _, entry := range entries {
		applyConnectionOverrides(&entry, kind, baseURL, endpoints)
		originalName := entry.Name
		entry.Name = fmt.Sprintf("%s-%x", originalName, connectionID)
		if entry.DisplayName == "" {
			entry.DisplayName = originalName
		}
		count := 1
		for _, existing := range c.Providers {
			if existing.DisplayName == entry.DisplayName || strings.HasPrefix(existing.DisplayName, entry.DisplayName+" · ") {
				count++
			}
			if existing.Name == entry.Name {
				return fmt.Errorf("connection identifier collision")
			}
		}
		if sourceName != "" || count > 1 {
			entry.DisplayName = fmt.Sprintf("%s · %d", entry.DisplayName, count)
		}
		if sourceName != "" {
			entry.Headers = nil
		} // Custom headers may contain credentials.
		entry.APIKeyEnv = fmt.Sprintf("REASONIX_CONNECTION_%X_%X_KEY", connectionID, []byte(originalName))
		if err := c.UpsertProvider(entry); err != nil {
			return err
		}
		addProviderAccess(c, entry.Name)
		prepared = append(prepared, entry)
	}
	// Validate every entry before the first credential write.
	for _, entry := range prepared {
		env, err := c.StageModelCredentialLocked(key)
		if err != nil {
			return err
		}
		p, _ := c.Provider(entry.Name)
		p.APIKeyEnv = env
	}
	return nil
}

func applyConnectionOverrides(entry *config.ProviderEntry, kind, baseURL string, endpoints map[string]config.ProviderProtocolEndpoint) {
	if kind != "" && kind != entry.Kind {
		entry.Kind = kind
		entry.RequestURL = ""
		entry.ChatURL = ""
		entry.ModelsURL = ""
		entry.ExtraBody = nil
		entry.AuthHeader = false
		entry.Thinking = ""
		entry.Effort = ""
		entry.ResponsesMode = ""
		entry.ResponsesStateful = nil
	}
	if baseURL != "" {
		entry.BaseURL = baseURL
		entry.RequestURL = ""
		entry.ChatURL = ""
		entry.ModelsURL = ""
	}
	if endpoint, ok := endpoints[entry.Kind]; ok && strings.TrimRight(entry.BaseURL, "/") == strings.TrimRight(endpoint.BaseURL, "/") {
		// Only set affirmative catalog options; don't erase preset defaults.
		if endpoint.AuthHeader {
			entry.AuthHeader = true
		}
		if endpoint.ResponsesMode != "" {
			entry.ResponsesMode = endpoint.ResponsesMode
		}
	}
}

func providerConnectionTemplate(c *config.Config, presetID, sourceName string) ([]config.ProviderEntry, config.ProviderCatalog, error) {
	var entries []config.ProviderEntry
	var catalog config.ProviderCatalog
	if presetID != "" {
		preset, ok := config.CuratedProviderPreset(presetID)
		if !ok {
			return nil, catalog, fmt.Errorf("unknown preset %q", presetID)
		}
		catalog = config.CatalogForProviderPreset(preset)
		entries = append(entries, preset.Entries...)
		for i := range entries {
			if entries[i].DisplayName == "" {
				entries[i].DisplayName = preset.Label
			}
		}
	} else {
		for _, p := range c.Providers {
			if p.Name == sourceName {
				entries = append(entries, p)
				break
			}
		}
	}
	if len(entries) == 0 && presetID == "" {
		for _, p := range config.Default().Providers {
			if p.Name == sourceName {
				entries = append(entries, p)
				break
			}
		}
	}
	if len(entries) == 0 {
		return nil, catalog, fmt.Errorf("connection template not found")
	}
	if presetID == "" {
		// The built-in official connection is the DeepSeek catalog.
		if sourceName == "deepseek-flash" || sourceName == "deepseek-pro" {
			catalog = config.ProviderCatalog{BrandID: "deepseek", Region: "global", Product: "api"}
		}
	}
	return entries, catalog, nil
}
