// Package config loads Reasonix's runtime configuration from TOML. Resolution order:
// flag > project ./reasonix.toml > user config.toml (in the OS user-config dir) > built-in defaults.
// Secrets come from the environment via api_key_env and are never stored in
// config files.
package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"log/slog"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/netclient"
	"reasonix/internal/provider"
)

var validSkillName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)

// IsValidSkillName reports whether name is a usable skill identifier.
func IsValidSkillName(name string) bool { return validSkillName.MatchString(name) }

// SkillNameKey normalizes a skill identifier for config comparisons.
func SkillNameKey(name string) string {
	name = strings.TrimSpace(name)
	if !IsValidSkillName(name) {
		return ""
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(name)
	}
	return name
}

// Config is Reasonix's runtime configuration.
type Config struct {
	ConfigVersion    int    `toml:"config_version"`
	DefaultModel     string `toml:"default_model"`
	Language         string `toml:"language"` // ui/model language tag (e.g. "zh"); empty = auto-detect from $LANG / $REASONIX_LANG
	CredentialsStore string `toml:"credentials_store"`
	// SessionStorage selects the conversation store mode (task 155): "v3_only"
	// (default), "dual_write_read_v3", "dual_write_read_v4" or "v4_only". The
	// pre-task-155 spellings "legacy" and "v4" are still read and normalize onto
	// v3_only / dual_write_read_v4 respectively. REASONIX_SESSION_STORAGE
	// overrides this when set. See internal/config/session_storage.go.
	SessionStorage string `toml:"session_storage"`
	// EventsAutoRotation selects the automatic event-log rotation gate (task
	// 333): "off" skips the oversized gate entirely (slim via UI/CLI only),
	// "manual" (default) keeps today's behavior — the gate runs with its
	// built-in factor, thresholds below are inert — and "auto" lets the two
	// rotation thresholds drive the gate. Empty normalizes to "manual".
	EventsAutoRotation string `toml:"events_auto_rotation"`
	// EventsRotationFactor is the auto-mode multiple threshold: rotate once the
	// event log exceeds this multiple of the live transcript content (2-16).
	EventsRotationFactor float64 `toml:"events_rotation_factor"`
	// EventsRotationCapMB triggers rotation by MiB instead of factor alone (0 disables the cap).
	EventsRotationCapMB int64 `toml:"events_rotation_cap_mb"`
	// ExperimentalEventsSlimOversize 启用任务 1172 的三级降级瘦身（默认关，
	// 档位可选）：auto+cap 下 fold 不回本（省 <10%）的超限 events 日志不再
	// 「left in place」，而是 L2 整文件 zstd 归档（无损可逆，读/写先物化回
	// 明文）、仍超限再 L3 确定性裁剪超大 tool 结果（头尾保留+标记）。折叠
	// 10% 门槛原样保留——本开关补的是「门槛不满足时的动作」，不是门槛。
	ExperimentalEventsSlimOversize bool `toml:"experimental_events_slim_oversize"`
	// tl2279 转正批：ExperimentalEventsAgingScan / ExperimentalEventsAgingArchive
	// 两字段（tl2059 老化 lane 两级开关，experimental_events_aging_scan/_archive）
	// 随 lane 转正自 struct 退役——lane 挂 events auto+cap 主门之下随 idle
	// sweep tick 恒跑，达判据（>30d 未活跃 ∧ 超 cap）自动走 L2 zstd 归档原语，
	// 不再需要手开开关（宪法 D13 转正形态，用户 20261216 拍板 2B）。护栏原样
	// 保留：归档白名单保护位（tl1885）、每 tick 归档动作上限、busy/地板/park
	// 让位、归档动作打点。存量手写键由 config_key_warn deprecated 清单承接
	// （加载不阻断、WARN 可见，fixed-key-set 渲染下次保存清行）。
	UI            UIConfig            `toml:"ui"`
	CLI           CLIConfig           `toml:"cli"`
	Desktop       DesktopConfig       `toml:"desktop"`
	Billing       BillingConfig       `toml:"billing"`
	Telemetry     TelemetryConfig     `toml:"telemetry"`
	Notifications NotificationsConfig `toml:"notifications"`
	Agent         AgentConfig         `toml:"agent"`
	Providers     []ProviderEntry     `toml:"providers"`
	Tools         ToolsConfig         `toml:"tools"`
	Permissions   PermissionsConfig   `toml:"permissions"`
	Sandbox       SandboxConfig       `toml:"sandbox"`
	Network       NetworkConfig       `toml:"network"`
	Environment   EnvironmentConfig   `toml:"environment"`
	Plugins       []PluginEntry       `toml:"plugins"`
	Skills        SkillsConfig        `toml:"skills"`
	Statusline    StatuslineConfig    `toml:"statusline"`
	LSP           LSPConfig           `toml:"lsp"`
	Bot           BotConfig           `toml:"bot"`
	Serve         ServeConfig         `toml:"serve"`
	Secrets       SecretsConfig       `toml:"secrets"`
	Sentinel      SentinelConfig      `toml:"sentinel"`
	Remote        RemoteConfig        `toml:"remote"`
	HistorySearch HistorySearchConfig `toml:"history_search"`

	systemPromptFileSource     promptFileSource
	providerSources            map[string]providerSourceScope
	shadowedProjectProviders   []ProviderEntry
	ignoredProjectDefaultModel string
	ignoredLegacyStepLimits    bool
	expansionEnv               map[string]string
	pluginPackageOwners        map[string]string
	pluginPackageSkillOwners   map[string][]string
	pluginPackageAgentOwners   map[string][]string
	// explicitProjectSkillKeys records project-level skill fields that the
	// settings UI intentionally owns even when their value equals the built-in
	// default. It is transient edit metadata and is never serialized directly.
	explicitProjectSkillKeys map[string]bool
	stagedModelCredentials   []string
	editLoadErr              error
	// loadWarnings are non-fatal issues observed while loading config (corrupt
	// user/project files recovered via last-known-good or defaults). They never
	// rewrite the original file; the UI may surface them for doctor repair.
	loadWarnings []string
}

// KeepProjectSkillKey marks a skill field as an intentional project override.
// An explicit empty/false project value must still be written so it can
// override a non-default user setting in the layered configuration.
func (c *Config) KeepProjectSkillKey(key string) error {
	key = strings.TrimSpace(key)
	switch key {
	case "paths", "excluded_paths", "disabled_skills", "disable_implicit_invocation", "max_depth":
	default:
		return fmt.Errorf("unknown project skill key %q", key)
	}
	if c.explicitProjectSkillKeys == nil {
		c.explicitProjectSkillKeys = make(map[string]bool)
	}
	c.explicitProjectSkillKeys[key] = true
	return nil
}

func (c *Config) keepsProjectSkillKey(key string) bool {
	return c != nil && c.explicitProjectSkillKeys[key]
}

type promptFileSource uint8

const (
	promptFileSourceUnknown promptFileSource = iota
	promptFileSourceUser
	promptFileSourceProject
)

type systemPromptFileError struct {
	configured string
	candidates []string
	errors     []error
	allMissing bool
}

func (e *systemPromptFileError) Error() string {
	detail := "could not be read from any configured location"
	if e.allMissing {
		detail = "not found at any configured location"
	}
	message := fmt.Sprintf("system_prompt_file %q %s: %s", e.configured, detail, strings.Join(e.candidates, ", "))
	if !e.allMissing && len(e.errors) > 0 {
		message += ": " + errors.Join(e.errors...).Error()
	}
	return message
}

func (e *systemPromptFileError) Unwrap() error { return errors.Join(e.errors...) }

// IsMissingSystemPromptFile reports whether every allowed location for a
// configured prompt file was absent. Permission, containment, and other I/O
// failures deliberately return false so callers do not start without an
// explicitly configured prompt.
func IsMissingSystemPromptFile(err error) bool {
	var target *systemPromptFileError
	return errors.As(err, &target) && target.allMissing
}

// TelemetryConfig controls content-free CLI usage metrics. It is user-global:
// project reasonix.toml values are ignored so a cloned repository cannot opt a
// user into reporting.
type TelemetryConfig struct {
	CLIMetrics string `toml:"cli_metrics"` // auto|on|off; empty means consent has not been requested
	// CrashReportEndpoint is the BASE URL of the user-configured crash/quality
	// collection (tl2262, e.g. "https://crash.example.test"). Empty — the
	// default — disables every report upload that used to target the retired
	// upstream crash.reasonix.io (NXDOMAIN): desktop crash reports, desktop
	// metrics, the CLI `report send` endpoint, and CLI usage statistics. When
	// set, each surface derives its full URL from this base
	// (/v1/report, /v1/metrics, /v1/...). User-global like cli_metrics.
	CrashReportEndpoint string `toml:"crash_report_endpoint"`
}

// CrashReportEndpoint returns the trimmed crash/quality collection base URL.
// Empty (the default) means uploads are disabled — fail closed.
func (c *Config) CrashReportEndpoint() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.Telemetry.CrashReportEndpoint)
}

// CLITelemetryConfigured reports whether the user has made an explicit CLI
// telemetry choice. The runtime policy still treats an absent value as auto,
// but persistence must preserve absence until the first eligible consent prompt.
func (c *Config) CLITelemetryConfigured() bool {
	if c == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(c.Telemetry.CLIMetrics)) {
	case "auto", "on", "off":
		return true
	default:
		return false
	}
}

// CLITelemetryMode returns the normalized CLI telemetry policy.
func (c *Config) CLITelemetryMode() string {
	if c == nil {
		return "auto"
	}
	switch strings.ToLower(strings.TrimSpace(c.Telemetry.CLIMetrics)) {
	case "on":
		return "on"
	case "off":
		return "off"
	default:
		return "auto"
	}
}

// LoadWarnings returns non-fatal config load issues (corrupt files recovered in
// memory). The returned slice is a copy.
func (c *Config) LoadWarnings() []string {
	if c == nil || len(c.loadWarnings) == 0 {
		return nil
	}
	out := make([]string, len(c.loadWarnings))
	copy(out, c.loadWarnings)
	return out
}

// HasLoadWarnings reports whether the load used a degraded in-memory fallback.
func (c *Config) HasLoadWarnings() bool {
	return c != nil && len(c.loadWarnings) > 0
}

func (c *Config) addLoadWarning(msg string) {
	if c == nil {
		return
	}
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	c.loadWarnings = append(c.loadWarnings, msg)
}

// IgnoredLegacyAgentStepLimits reports whether this load found and ignored the
// retired [agent].max_steps or planner_max_steps settings. Boot removes standard
// key assignments before loading, while read-only/config-only loads only report
// and normalize them in memory.
func (c *Config) IgnoredLegacyAgentStepLimits() bool {
	return c != nil && c.ignoredLegacyStepLimits
}

// IgnoredProjectDefaultModel returns the project reasonix.toml default_model
// that LoadForRoot ignored because no configured provider serves it (see
// restoreUnresolvableProjectDefaultModel), or "" when none was ignored.
func (c *Config) IgnoredProjectDefaultModel() string {
	if c == nil {
		return ""
	}
	return c.ignoredProjectDefaultModel
}

// SecretsConfig controls the credential protection layers. It is a user-global
// setting: project reasonix.toml values are ignored (see LoadForRoot), so a
// cloned repository cannot silently opt the user into workflow-breaking
// protections.
type SecretsConfig struct {
	// FilterSubprocessEnv strips credential-like environment variables
	// (*_API_KEY, *TOKEN*, *SECRET*, ...) from tool subprocesses (bash, hooks,
	// LSP, MCP stdio). Default off: it breaks token-based workflows such as
	// `gh`, HTTPS `git push`, and `npm publish`.
	FilterSubprocessEnv bool `toml:"filter_subprocess_env"`
	// ProtectSensitiveFiles makes read/list/search tools treat credential
	// paths as invisible: the dotenv family (.env, .env.local, .env.*),
	// credential files (.git-credentials, .netrc, .npmrc, .vault-token),
	// key files (*.pem/*.key/*.p12/*.pfx), and the home credential stores
	// (~/.ssh, ~/.aws, ~/.docker, ~/.gnupg, ~/.kube, ~/.azure,
	// ~/.config/gcloud, ~/.config/gh). Default off because hiding the files
	// breaks legitimate "edit my .env" workflows.
	ProtectSensitiveFiles bool `toml:"protect_sensitive_files"`
}

// SentinelConfig controls the fixed bottom-line protections (task 410,
// Sentinel 降维版): the hard-forbidden rules that apply in every approval
// mode including yolo, and the outbound secret scan. User-global like
// [secrets]: project reasonix.toml values are ignored (see LoadForRoot), so a
// cloned repository cannot weaken or silently retarget the user's bottom
// lines.
type SentinelConfig struct {
	// HardForbidden keeps the hard-forbidden rules on. Default ON — this is a
	// protection, not a feature (铁律 2). Pointer so an absent section never
	// disables it; only an explicit `hard_forbidden = false` does.
	HardForbidden *bool `toml:"hard_forbidden"`
	// ExitScan enables the outbound secret scan before git commit/push and
	// other outbound commands. Experimental switch, default off (误杀面待实测).
	ExitScan bool `toml:"exit_scan"`
	// PenetrationGuard 是任务 895 的形态穿透封堵实验开关（sentinel_
	// penetration_guard）：包装/子 shell 透视 + git 全局选项跳过。指针语义
	// 与 HardForbidden 同款——缺省跟随 sentinel.PenetrationGuardDefault（当前
	// 开，实测开销 P50 +2.9µs/P99 无回退），仅显式 false 才关。
	PenetrationGuard *bool `toml:"penetration_guard"`
	// ProtectedBranches are the git branches force-push must never rewrite.
	// Empty = built-in defaults (main, master, main-v2-stable).
	ProtectedBranches []string `toml:"protected_branches"`
	// DisabledRules opts out of individual hard-forbidden rules by id
	// (force_push_protected, delete_critical_path, exfil_credentials,
	// write_system_config).
	DisabledRules []string `toml:"disabled_rules"`
}

type providerSourceScope string

const (
	providerSourceUser    providerSourceScope = "user"
	providerSourceProject providerSourceScope = "project"
)

// UIConfig controls CLI presentation-only settings. Desktop appearance is kept in
// DesktopConfig so desktop preferences cannot alter terminal output or prompts.
type UIConfig struct {
	Theme          string `toml:"theme"`           // auto|dark|light; empty resolves to auto
	ThemeStyle     string `toml:"theme_style"`     // graphite|aurora|slate|carbon|nocturne|amber and legacy aliases
	ShortcutLayout string `toml:"shortcut_layout"` // classic|desktop; accepted for compatibility
	CloseBehavior  string `toml:"close_behavior"`  // legacy desktop close behavior; prefer desktop.close_behavior
	ShowReasoning  bool   `toml:"show_reasoning"`  // Ctrl+O / /verbose: show thinking text in CLI; false = collapsed
	ShowTurnUsage  bool   `toml:"show_turn_usage"` // show per-request token/cost receipts in the CLI/TUI transcript
	CursorShape    string `toml:"cursor_shape"`    // block|underline|bar; empty defaults to bar
}

// CLIConfig controls user-global native CLI behavior. It is separate from
// project runtime settings so a repository cannot change the installed
// binary's update channel.
type CLIConfig struct {
	// UpdateChannel is decoded for compatibility with pre-single-channel
	// configurations. Runtime behavior is always the official release channel,
	// and the canonical renderer intentionally drops this field.
	UpdateChannel string `toml:"update_channel"`
}

// NotificationsConfig controls optional system notifications for CLI chat/run.
type NotificationsConfig struct {
	Enabled         bool `toml:"enabled"`
	TurnDone        bool `toml:"turn_done"`
	ApprovalRequest bool `toml:"approval_request"`
	AskRequest      bool `toml:"ask_request"`
}

// EnvironmentEnabled reports whether startup environment probing should feed the
// cache-stable system prompt.
func (c *Config) EnvironmentEnabled() bool {
	return c == nil || c.Environment.Enabled == nil || *c.Environment.Enabled
}

// UITheme normalizes ui.theme to a supported value.
func (c *Config) UITheme() string {
	switch strings.ToLower(strings.TrimSpace(c.UI.Theme)) {
	case "dark":
		return "dark"
	case "light":
		return "light"
	default:
		return "auto"
	}
}

// UIThemeStyle normalizes ui.theme_style. Empty means "pick the default style
// for the resolved light/dark shell".
func (c *Config) UIThemeStyle() string {
	return normalizeThemeStyle(c.UI.ThemeStyle)
}

// UIShortcutLayout normalizes the legacy CLI shortcut layout setting. It is kept
// for compatibility; Shift+Tab toggles Plan and Ctrl+Y toggles YOLO in both
// layouts.
func (c *Config) UIShortcutLayout() string {
	switch strings.ToLower(strings.TrimSpace(c.UI.ShortcutLayout)) {
	case "desktop", "dual", "dual-axis", "dual_axis":
		return "desktop"
	default:
		return "classic"
	}
}

// UICursorShape normalizes ui.cursor_shape. The slim "bar" default stays
// visible without covering CJK wide characters. Valid values are "block",
// "underline", and "bar".
func (c *Config) UICursorShape() string {
	switch strings.ToLower(strings.TrimSpace(c.UI.CursorShape)) {
	case "block":
		return "block"
	case "underline":
		return "underline"
	default:
		return "bar"
	}
}

func normalizeThemeStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "graphite", "aurora", "slate", "carbon", "nocturne", "amber", "ember", "midnight", "sandstone", "porcelain", "linen", "glacier":
		return strings.ToLower(strings.TrimSpace(style))
	default:
		return ""
	}
}

func normalizeDesktopLayoutStyle(style string) string {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "classic":
		return "classic"
	case "workbench", "workspace":
		return "workbench"
	// tl1450 read compat (one version): the creation layout is retired and the
	// startup migration (ApplyUserConfigUpgradesOnStartup) rewrites the stored
	// value to workbench; this mapping only covers hand-edited or multi-machine
	// synced configs that re-introduce the raw value between startups. Delete
	// this case next version — the default arm already folds unknowns to
	// workbench.
	case "creation":
		return "workbench"
	default:
		return "workbench"
	}
}

func normalizeCloseBehavior(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "quit", "exit":
		return "quit"
	default:
		return "background"
	}
}

// DesktopLanguage normalizes the desktop UI language. Empty means auto-detect
// from the browser/OS locale; it deliberately does not read top-level language,
// which is used by the CLI/model-facing runtime.
func (c *Config) DesktopLanguage() string {
	switch strings.ToLower(strings.TrimSpace(c.Desktop.Language)) {
	case "en":
		return "en"
	case "zh":
		return "zh"
	default:
		return ""
	}
}

// DesktopCurrency returns the explicit user-global pricing currency. The
// persisted field keeps its original desktop namespace for compatibility;
// empty means the pricing region follows the desktop/CLI language.
func (c *Config) DesktopCurrency() string {
	if c == nil {
		return ""
	}
	switch strings.ToUpper(strings.TrimSpace(c.Desktop.Currency)) {
	case "CNY", "RMB", "CNH":
		return "CNY"
	case "USD":
		return "USD"
	default:
		return ""
	}
}

// DesktopTheme normalizes desktop.theme. New desktop users default to the OS
// automatic graphite product look; an explicit auto/light/dark is preserved.
func (c *Config) DesktopTheme() string {
	switch strings.ToLower(strings.TrimSpace(c.Desktop.Theme)) {
	case "auto":
		return "auto"
	case "light":
		return "light"
	case "dark":
		return "dark"
	default:
		return "auto"
	}
}

// DesktopThemeStyle normalizes desktop.theme_style. Empty means the frontend
// chooses the default style for the resolved desktop theme.
func (c *Config) DesktopThemeStyle() string {
	return normalizeThemeStyle(c.Desktop.ThemeStyle)
}

// DesktopTerminalTheme normalizes the integrated terminal colour preference.
// Auto deliberately follows the resolved desktop app theme, including OS theme
// changes while desktop.theme is also auto.
func (c *Config) DesktopTerminalTheme() string {
	switch strings.ToLower(strings.TrimSpace(c.Desktop.TerminalTheme)) {
	case "dark":
		return "dark"
	case "light":
		return "light"
	default:
		return "auto"
	}
}

// DesktopLayoutStyle defaults to workbench; retired classic stays readable until startup migration persists its replacement.
func (c *Config) DesktopLayoutStyle() string {
	if strings.EqualFold(strings.TrimSpace(c.Desktop.ThemeStyle), "workbench") && strings.TrimSpace(c.Desktop.LayoutStyle) == "" {
		return "workbench"
	}
	return normalizeDesktopLayoutStyle(c.Desktop.LayoutStyle)
}

// DesktopCloseBehavior normalizes the desktop close-window preference. It falls
// back to the legacy ui.close_behavior value for configs written before [desktop]
// existed.
func (c *Config) DesktopCloseBehavior() string {
	if strings.TrimSpace(c.Desktop.CloseBehavior) != "" {
		return normalizeCloseBehavior(c.Desktop.CloseBehavior)
	}
	return normalizeCloseBehavior(c.UI.CloseBehavior)
}

// UICloseBehavior is the legacy name for DesktopCloseBehavior.
func (c *Config) UICloseBehavior() string {
	return c.DesktopCloseBehavior()
}

// DesktopConversationWidth returns the normalized desktop conversation width.
// Unknown and missing values fall back to standard for backward compatibility.
func (c *Config) DesktopConversationWidth() string {
	if c != nil && strings.EqualFold(strings.TrimSpace(c.Desktop.ConversationWidth), "full") {
		return "full"
	}
	return "standard"
}

// NormalizeToolApprovalMode returns the canonical desktop/session tool approval
// posture. Unknown or missing values fall back to ask for safety.
func NormalizeToolApprovalMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "auto":
		return "auto"
	case "yolo", "full", "full-access", "bypass":
		return "yolo"
	default:
		return "ask"
	}
}

// DesktopDefaultToolApprovalMode is the Ask/Auto/YOLO default used only when
// creating a new desktop session. Existing tabs and restored sessions keep their
// own persisted runtime state.
func (c *Config) DesktopDefaultToolApprovalMode() string {
	if c == nil {
		return "ask"
	}
	return NormalizeToolApprovalMode(c.Desktop.DefaultToolApprovalMode)
}

// DefaultApprovalTier returns the normalised unattended-approval decision
// tier. Empty or invalid values keep guardian so a typo never becomes
// parent self-approval.
func (c *Config) DefaultApprovalTier() string {
	if c == nil {
		return "guardian"
	}
	switch strings.ToLower(strings.TrimSpace(c.Agent.ApprovalTier)) {
	case "parent":
		return "parent"
	case "human":
		return "human"
	default:
		return "guardian"
	}
}

// DesktopStatusBarStyle normalizes the desktop status bar metric label style.
// Unmigrated configurations adopt icon labels once; later choices are preserved.
func (c *Config) DesktopStatusBarStyle() string {
	switch strings.ToLower(strings.TrimSpace(c.Desktop.StatusBarStyle)) {
	case "icon":
		return "icon"
	case "text":
		return "text"
	default:
		return "text"
	}
}

// tl2436: the shipped default is a compact preset (workspace + context +
// costs). Secondary counters (cache family, per-turn counters, balance, plan,
// mcp, session requests/elapsed) stay selectable in the settings editor —
// they remain valid in saved lists via knownDesktopStatusBarItems.
// Legacy ids "model" and "git_branch" stay in the known set so older config
// files keep loading; the frontend maps/removes them on read.
var defaultDesktopStatusBarItems = []string{
	"workspace",
	"session_tokens",
	"turn_cost",
	"context",
	"compact",
	"cost",
}

// allDesktopStatusBarItems is the full valid catalog: everything the settings
// editor may save, plus the legacy ids kept for old config compatibility.
// The known set deliberately no longer derives from the default preset —
// shrinking the preset must not shrink what users may persist.
var allDesktopStatusBarItems = []string{
	"model",
	"workspace",
	"git_branch",
	"cache",
	"cache_avg",
	"session_tokens",
	"turn_tokens",
	"turn_tps",
	"turn_output_tokens",
	"turn_cache_tokens",
	"turn_cost",
	"session_turns",
	"context",
	"compact",
	"cost",
	"balance",
	"plan",
	"mcp",
	"session_requests",
	"session_elapsed",
}

var knownDesktopStatusBarItems = desktopStatusBarItemSet(allDesktopStatusBarItems)

func desktopStatusBarItemSet(items []string) map[string]bool {
	out := make(map[string]bool, len(items))
	for _, item := range items {
		out[item] = true
	}
	return out
}

// DefaultDesktopStatusBarItems returns the default ordered visible desktop
// status bar items.
func DefaultDesktopStatusBarItems() []string {
	return append([]string(nil), defaultDesktopStatusBarItems...)
}

// DesktopStatusBarItems normalizes the ordered visible desktop status bar items.
// An unset or empty list uses the default full set; explicit non-empty lists
// preserve user order and omit hidden items.
func (c *Config) DesktopStatusBarItems() []string {
	return normalizeDesktopStatusBarItems(c.Desktop.StatusBarItems)
}

func normalizeDesktopStatusBarItems(items []string) []string {
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, raw := range items {
		id := strings.TrimSpace(raw)
		if !knownDesktopStatusBarItems[id] || seen[id] {
			continue
		}
		out = append(out, id)
		seen[id] = true
	}
	if len(out) == 0 {
		return DefaultDesktopStatusBarItems()
	}
	return out
}

// DesktopCheckUpdates reports whether the desktop should check for updates on
// startup. Missing configs default to true so existing users keep update notices.
func (c *Config) DesktopCheckUpdates() bool {
	if c == nil || c.Desktop.CheckUpdates == nil {
		return true
	}
	return *c.Desktop.CheckUpdates
}

// DesktopBeaconTelemetry reports whether the desktop may send the fork's own
// anonymous install beacon (tl1998, 2026-12-04 user decision A). Missing keys
// default to enabled — the beacon is the fork's replacement for the retired
// upstream launch ping, and the send side applies its own fail-closed opt-out
// channels (release-build format, CI, DO_NOT_TRACK, REASONIX_TELEMETRY) on
// top of this switch, so this getter is only one of the gate conditions.
//
// It is deliberately separate from the retired DesktopTelemetry/DesktopMetrics
// getters (tl1665): those stay hard-wired false for the upstream crash and
// metrics channels regardless of what this key says.
func (c *Config) DesktopBeaconTelemetry() bool {
	if c == nil || c.Desktop.BeaconTelemetry == nil {
		return true
	}
	return *c.Desktop.BeaconTelemetry
}

// DesktopBeaconUsageSignals reports whether the tl2122 anonymous usage
// counters (panel_open, dock_tab, lab_nondefault_group) are armed. Ships
// default-off (铁律 2); nil or absent config always returns false. Even when
// true, recording and sending remain subject to DesktopBeaconTelemetry and all
// tl1998 fail-closed opt-out channels.
func (c *Config) DesktopBeaconUsageSignals() bool {
	if c == nil {
		return false
	}
	return c.Desktop.ExperimentalBeaconUsageSignals
}

// DesktopDevNotifications reports whether the tl2116 NAS developer
// notifications and polls randomized polling channel is armed. Ships
// default-off (铁律 2); nil or absent config always returns false.
func (c *Config) DesktopDevNotifications() bool {
	if c == nil {
		return false
	}
	return c.Desktop.ExperimentalDevNotifications
}

// CompactionParallelEnabled reports whether chunked compaction may run its
// fragments in parallel (task 265). Nil means on: the feature predates its
// switch, so an unconfigured config keeps today's behaviour.
func (c *Config) CompactionParallelEnabled() bool {
	return c == nil || c.Agent.ExperimentalCompactionParallel == nil || *c.Agent.ExperimentalCompactionParallel
}

// ContextBudgetEnabled reports whether the per-turn context-state line is
// injected (task 265). Nil means on, same reasoning as above.
func (c *Config) ContextBudgetEnabled() bool {
	return c == nil || c.Agent.ExperimentalContextBudget == nil || *c.Agent.ExperimentalContextBudget
}

// ResearchBudgetEnabled reports whether read-only soft budgets may extend via
// extend_research_budget (task 265). Nil means on, same reasoning as above.
func (c *Config) ResearchBudgetEnabled() bool {
	return c == nil || c.Agent.ExperimentalResearchBudget == nil || *c.Agent.ExperimentalResearchBudget
}

// SessionRemindersEnabled reports whether the in-session delayed self-reminder
// tool registers and reminder timers arm (task 1001). Nil means on — the
// 拍板 ruled default-on for this pure additive experiment; off unregisters the
// tool and skips the durable-queue scan until the switch returns.
func (c *Config) SessionRemindersEnabled() bool {
	return c == nil || c.Agent.ExperimentalSessionReminders == nil || *c.Agent.ExperimentalSessionReminders
}

// SubagentMessagingEnabled reports whether the runtime message channel to
// running sub-agents is lit (task 616). Nil means ON — the user's explicit
// 2026-10-08 ruling, the recorded exception to the default-off fork rule;
// only an explicit false turns the channel off.
func (c *Config) SubagentMessagingEnabled() bool {
	return c == nil || c.Agent.ExperimentalSubagentMessaging == nil || *c.Agent.ExperimentalSubagentMessaging
}

// GeneralPurposeSubagentEnabled reports whether the built-in general-purpose
// writer profile (task 632) dispatches. tl2626 flips the default to ON —
// 新装缺省即可发现并调用 general-purpose（用户 20261230 拍板，包 173）；
// only an explicit false keeps the task-632 off posture (the recorded
// rollback path); explicit true reads the same as nil.
func (c *Config) GeneralPurposeSubagentEnabled() bool {
	return c == nil || c.Agent.ExperimentalGeneralPurposeSubagent == nil || *c.Agent.ExperimentalGeneralPurposeSubagent
}

// SessionSelfHealEnabled reports whether the built-in session self-heal
// (任务 1011) is lit. Nil means ON — same ruling as SubagentMessaging: the
// 1010 detection layer is already in production shape, 1011 only adds the
// repair actions behind the same readings; an explicit false returns the
// read-only posture (notices stay, zero data changes).
func (c *Config) SessionSelfHealEnabled() bool {
	return c == nil || c.Agent.ExperimentalSessionSelfHeal == nil || *c.Agent.ExperimentalSessionSelfHeal
}

// ToolOptimizationsEnabled reports whether the "工具优化" tool family is lit
// (task 603/915). The field is a *bool with panel-layer default-on: nil (key
// absent) reads as OFF here so the boot surface stays byte-identical to the
// pre-family baseline (golden/forbidden untouched); the panel materializes
// the default by writing true (task 915).
// 任务 943：族拆两键后本函数只代表 readBack 面（multi_edit 直注见
// MultiEditInjectionEnabled）。
func (c *Config) ToolOptimizationsEnabled() bool {
	return c != nil && c.Agent.ExperimentalToolOptimizations != nil && *c.Agent.ExperimentalToolOptimizations
}

// MultiEditInjectionEnabled reports whether multi_edit joins the
// provider-visible tool list (task 943 split of the 603/915 family).
// 迁移语义：显式键值恒优先；键缺省（nil）回落旧族键
// experimental_tool_optimizations——存量「族开」配置升级后注入面不丢
// （行为与拆分前一致），存量「族关/缺省」仍关；两键均缺省 = 关（铁律 2，
// 与拆分前基线逐字节一致）。
func (c *Config) MultiEditInjectionEnabled() bool {
	if c == nil {
		return false
	}
	if c.Agent.ExperimentalMultiEditInjection != nil {
		return *c.Agent.ExperimentalMultiEditInjection
	}
	return c.ToolOptimizationsEnabled()
}

// EditEvidenceRelaxedEnabled reports whether the task-789 relaxed edit
// evidence gate is lit. Plain default-false bool: the zero value (and a nil
// config) keeps every gate verdict byte-identical to the pre-789 baseline, so
// any unreadable or absent value safely degrades to off.
func (c *Config) EditEvidenceRelaxedEnabled() bool {
	return c != nil && c.Agent.ExperimentalEditEvidenceRelaxed
}

// MultiEditErrorDetailEnabled reports whether the tl-1218 ① evidence
// error-detail enhancement is lit (evidence-class blocks append the current
// content of the missing/mismatched lines, bounded). Plain default-false
// bool: zero value (and a nil config) keeps every blocked message
// byte-identical to the pre-1218 baseline.
func (c *Config) MultiEditErrorDetailEnabled() bool {
	return c != nil && c.Agent.ExperimentalMultiEditErrorDetail
}

// MultiEditEvidenceNarrowEnabled reports whether the tl-1218 ② evidence-gate
// narrow mode is lit (an outstanding write-evidence requirement only blocks
// writes whose paths involve that file). Plain default-false bool: zero value
// (and a nil config) keeps the collective block byte-identical to the
// pre-1218 baseline.
func (c *Config) MultiEditEvidenceNarrowEnabled() bool {
	return c != nil && c.Agent.ExperimentalMultiEditEvidenceNarrow
}

// MultiEditSkipFailedEnabled reports whether the tl-1218 ③ multi_edit
// skip-failed mode is lit (one failed edit no longer aborts the batch; the
// final response reports each edit). Plain default-false bool: zero value
// (and a nil config) keeps the atomic semantics verbatim.
func (c *Config) MultiEditSkipFailedEnabled() bool {
	return c != nil && c.Agent.ExperimentalMultiEditSkipFailed
}

// NormalizeCLIUpdateChannel returns the only public native CLI update channel.
// The input remains accepted so older preview configurations keep loading.
func NormalizeCLIUpdateChannel(_ string) string {
	return "stable"
}

// CLIUpdateChannel returns the user-global native CLI update channel.
func (c *Config) CLIUpdateChannel() string {
	if c == nil {
		return "stable"
	}
	return NormalizeCLIUpdateChannel(c.CLI.UpdateChannel)
}

// NormalizeDesktopUpdateChannel returns the only public Desktop update channel.
// Legacy preview/canary/beta/next values are deliberately ignored so an old
// configuration cannot strand the installation on the retired channel.
func NormalizeDesktopUpdateChannel(_ string) string {
	return "stable"
}

// DesktopUpdateChannel returns the desktop channel whose latest pointer should be
// checked. Missing or unknown configs default to stable.
func (c *Config) DesktopUpdateChannel() string {
	if c == nil {
		return "stable"
	}
	return NormalizeDesktopUpdateChannel(c.Desktop.UpdateChannel)
}

// ColdResumePruneEnabled reports whether stale tool results are elided when a
// session resumes past the provider cache window. Default true (cheaper cold
// restart); users keep full history by disabling it.
func (c *Config) ColdResumePruneEnabled() bool {
	if c == nil || c.Agent.ColdResumePrune == nil {
		return true
	}
	return *c.Agent.ColdResumePrune
}

// ResponseLanguage normalizes the top-level language preference for final
// answers. Empty means auto: replies follow the current user turn.
func (c *Config) ResponseLanguage() string {
	if c == nil {
		return "auto"
	}
	return NormalizeLanguage(c.Language)
}

// NormalizeLanguage returns one of auto|zh|en for UI/default reply language settings.
func NormalizeLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "", "auto", "detect", "default":
		return "auto"
	case "zh", "cn", "chinese", "中文":
		return "zh"
	case "en", "english":
		return "en"
	default:
		return "auto"
	}
}

// ReasoningLanguage normalizes agent.reasoning_language. Empty means auto:
// visible reasoning follows the conversation language already described by the
// stable LanguagePolicy. Legacy "default" is treated as auto.
func (c *Config) ReasoningLanguage() string {
	if c == nil {
		return "auto"
	}
	return NormalizeReasoningLanguage(c.Agent.ReasoningLanguage)
}

// NormalizeReasoningLanguage returns one of auto|zh|en.
func NormalizeReasoningLanguage(lang string) string {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "", "auto", "follow", "conversation", "detect", "default", "model", "model-default", "model_default", "provider":
		return "auto"
	case "zh", "cn", "chinese", "中文":
		return "zh"
	case "en", "english":
		return "en"
	default:
		return "auto"
	}
}

// DesktopTelemetry reports whether the desktop may send the anonymous launch
// ping.
//
// tl1665 (2026-11-18, user decision「我们不做遥测」): the fork never sends the
// anonymous launch ping, and never sends the scrubbed next-launch native crash
// diagnostics that ride the same gate. The [desktop].telemetry key is still
// parsed so old config files keep loading, but it is neither honoured nor
// written any more — the Settings switches that owned it are gone. The
// reporting code itself stays in the tree (telemetry_app.go, crash_pending.go,
// lifecycle_diagnostics.go, crash_app.go) so a later, deliberate teardown can
// delete it; this change only closes the gate.
//
// Single choke point on purpose: every reporting site reads this one getter,
// so the policy cannot be half-applied by missing a call site.
func (c *Config) DesktopTelemetry() bool {
	return false
}

// DesktopMetrics reports whether the desktop may send aggregate desktop
// metrics (anonymous signal/bucket counters, never content).
//
// tl1665 (2026-11-18): the fork never sends aggregate desktop metrics either —
// turn-end counters, updater error categories, lifecycle/window health buckets,
// settings preference snapshots, or the random install id used to de-duplicate
// DAU. Same policy as DesktopTelemetry: the [desktop].metrics key is parsed for
// compatibility but neither honoured nor written. metrics_app.go and
// startup_metrics.go stay in the tree; only the gate is closed.
func (c *Config) DesktopMetrics() bool {
	return false
}

// LSPConfig governs the optional Language Server Protocol tools (lsp_definition,
// lsp_references, lsp_hover, lsp_diagnostics). Enabled defaults to true; the
// servers themselves are never bundled — each resolves on PATH and the tool
// returns an install hint when it is missing, so the capability is dormant until
// the user installs a server. Servers overrides or extends the built-in language
// → server map, keyed by language id (e.g. "go", "rust", "python").
type LSPConfig struct {
	Enabled bool                 `toml:"enabled"`
	Servers map[string]LSPServer `toml:"servers"`
}

// LSPServer overrides a built-in language's server or, when keyed by a new
// language, adds one. An empty field falls back to the built-in default for that
// language; Extensions is required when adding a language the built-ins don't
// cover (e.g. ".ex" for Elixir) so files route to it.
type LSPServer struct {
	Command     string            `toml:"command"`
	Args        []string          `toml:"args"`
	Env         map[string]string `toml:"env"`
	LanguageID  string            `toml:"language_id"`
	Extensions  []string          `toml:"extensions"`
	InstallHint string            `toml:"install_hint"`
}

// StatuslineConfig configures a custom status line. Command, when set, is run at
// startup and after each turn; its first line of stdout replaces the built-in
// status data row. A JSON payload (model, context tokens, cwd) is fed on stdin.
type StatuslineConfig struct {
	Command string `toml:"command"`
}

// BotConfig 控制多渠道 IM bot 消息网关。
type BotConfig struct {
	Enabled            bool                  `toml:"enabled"`
	Model              string                `toml:"model"` // 用于 bot 的模型名，空则用 default_model
	ToolApprovalMode   string                `toml:"tool_approval_mode"`
	MaxSteps           int                   `toml:"max_steps"`
	DebounceMs         int                   `toml:"debounce_ms"` // 消息合并窗口，毫秒
	QueueMode          string                `toml:"queue_mode"`  // steer|followup|collect|interrupt
	QueueCap           int                   `toml:"queue_cap"`
	QueueDrop          string                `toml:"queue_drop"` // summarize|old|new
	IgnoreSelfMessages bool                  `toml:"ignore_self_messages"`
	SelfUserIDs        BotSelfUserIDs        `toml:"self_user_ids"`
	Control            BotControlConfig      `toml:"control"`
	Pairing            BotPairingConfig      `toml:"pairing"`
	Allowlist          BotAllowlist          `toml:"allowlist"`
	QQ                 QQBotConfig           `toml:"qq"`
	Feishu             FeishuBotConfig       `toml:"feishu"`
	Weixin             WeixinBotConfig       `toml:"weixin"`
	Dingtalk           DingtalkBotConfig     `toml:"dingtalk"`
	Routes             []BotRouteConfig      `toml:"routes"`
	Connections        []BotConnectionConfig `toml:"connections"`
	// DesktopWatchers persists /desktop watch subscriptions so god-view
	// notifications survive a desktop restart. Managed by the desktop bot
	// bridge, not the settings UI.
	DesktopWatchers []BotDesktopWatcherConfig `toml:"desktop_watchers"`
}

// BotDesktopWatcherConfig is one bot chat subscribed to desktop events
// (/desktop watch on).
type BotDesktopWatcherConfig struct {
	Platform     string `toml:"platform"`
	ConnectionID string `toml:"connection_id"`
	Domain       string `toml:"domain"`
	ChatType     string `toml:"chat_type"`
	ChatID       string `toml:"chat_id"`
}

type BotSelfUserIDs struct {
	QQ       []string `toml:"qq"`
	Feishu   []string `toml:"feishu"`
	Weixin   []string `toml:"weixin"`
	Dingtalk []string `toml:"dingtalk"`
}

type BotControlConfig struct {
	Enabled  bool   `toml:"enabled"`
	Addr     string `toml:"addr"`
	TokenEnv string `toml:"token_env"`
}

type BotRouteConfig struct {
	ConnectionID     string `toml:"connection_id"`
	Platform         string `toml:"platform"`
	ChatType         string `toml:"chat_type"`
	ChatID           string `toml:"chat_id"`
	UserID           string `toml:"user_id"`
	ThreadID         string `toml:"thread_id"`
	Model            string `toml:"model"`
	ToolApprovalMode string `toml:"tool_approval_mode"`
	WorkspaceRoot    string `toml:"workspace_root"`
}

// BotAllowlist 控制哪些用户可以使用 bot。
type BotAllowlist struct {
	Enabled           bool     `toml:"enabled"`
	AllowAll          bool     `toml:"allow_all"`
	QQUsers           []string `toml:"qq_users"`
	FeishuUsers       []string `toml:"feishu_users"`
	WeixinUsers       []string `toml:"weixin_users"`
	QQApprovers       []string `toml:"qq_approvers"`
	FeishuApprovers   []string `toml:"feishu_approvers"`
	WeixinApprovers   []string `toml:"weixin_approvers"`
	QQAdmins          []string `toml:"qq_admins"`
	FeishuAdmins      []string `toml:"feishu_admins"`
	WeixinAdmins      []string `toml:"weixin_admins"`
	QQGroups          []string `toml:"qq_groups"`
	FeishuGroups      []string `toml:"feishu_groups"`
	WeixinGroups      []string `toml:"weixin_groups"`
	DingtalkUsers     []string `toml:"dingtalk_users"`
	DingtalkApprovers []string `toml:"dingtalk_approvers"`
	DingtalkAdmins    []string `toml:"dingtalk_admins"`
	DingtalkGroups    []string `toml:"dingtalk_groups"`
}

type BotPairingConfig struct {
	Enabled               bool `toml:"enabled"`
	RequestTTLMinutes     int  `toml:"request_ttl_minutes"`
	MaxPendingPerPlatform int  `toml:"max_pending_per_platform"`
}

// BotAccessConfig controls who may use one concrete bot connection.
type BotAccessConfig struct {
	Enabled        bool     `toml:"enabled"`
	AllowAll       bool     `toml:"allow_all"`
	PairingEnabled bool     `toml:"pairing_enabled"`
	Users          []string `toml:"users"`
	Groups         []string `toml:"groups"`
	Approvers      []string `toml:"approvers"`
	Admins         []string `toml:"admins"`
}

// QQBotConfig QQ 官方 Bot API v2 配置。
type QQBotConfig struct {
	Enabled          bool            `toml:"enabled"`
	AppID            string          `toml:"app_id"`
	AppSecretEnv     string          `toml:"app_secret_env"` // 环境变量名，如 QQ_BOT_APP_SECRET
	Sandbox          bool            `toml:"sandbox"`        // true 使用 QQ 沙箱 API / gateway
	Model            string          `toml:"model"`
	ToolApprovalMode string          `toml:"tool_approval_mode"`
	WorkspaceRoot    string          `toml:"workspace_root"`
	Access           BotAccessConfig `toml:"access"`
}

// FeishuBotConfig 飞书自建应用 Bot 配置。
type FeishuBotConfig struct {
	Enabled           bool   `toml:"enabled"`
	Domain            string `toml:"domain"` // feishu（默认）| lark
	AppID             string `toml:"app_id"`
	AppSecretEnv      string `toml:"app_secret_env"`     // 如 FEISHU_BOT_APP_SECRET
	VerificationToken string `toml:"verification_token"` // 事件订阅验证 token
	Mode              string `toml:"mode"`               // webhook（默认）| websocket
	WebhookPort       int    `toml:"webhook_port"`       // webhook 模式端口
	RequireMention    bool   `toml:"require_mention"`
	// OutboundMediaRoots contains absolute local directories the loopback /send
	// control API may attach files from. Media refs must be bare filenames and
	// must exist in exactly one configured root. Empty (the default) disables
	// outbound file sending.
	OutboundMediaRoots []string `toml:"outbound_media_roots"`
}

// WeixinBotConfig 微信 iLink Bot 配置。
type WeixinBotConfig struct {
	Enabled   bool   `toml:"enabled"`
	AccountID string `toml:"account_id"`
	TokenEnv  string `toml:"token_env"` // 环境变量名，如 WEIXIN_BOT_TOKEN
	APIBase   string `toml:"api_base"`  // iLink API base URL
}

// DingtalkBotConfig 钉钉企业内部应用机器人（Stream 模式）配置。
type DingtalkBotConfig struct {
	Enabled          bool            `toml:"enabled"`
	ClientID         string          `toml:"client_id"`          // 钉钉应用 AppKey（ClientID）
	ClientSecret     string          `toml:"client_secret"`      // 钉钉应用 AppSecret（ClientSecret）
	ClientIDEnv      string          `toml:"client_id_env"`      // 环境变量名，如 DINGTALK_CLIENT_ID
	SecretEnv        string          `toml:"secret_env"`         // 环境变量名，如 DINGTALK_CLIENT_SECRET
	BotName          string          `toml:"bot_name"`           // 机器人昵称；群聊 @ 剥离时匹配
	RequireMention   bool            `toml:"require_mention"`    // 群聊是否必须 @ 机器人
	Model            string          `toml:"model"`              // 会话模型；空 = 全局默认
	ToolApprovalMode string          `toml:"tool_approval_mode"` // ask|auto|yolo；空 = 全局默认
	WorkspaceRoot    string          `toml:"workspace_root"`     // 会话工作目录；空 = 启动 Bot 时的 cwd
	Access           BotAccessConfig `toml:"access"`             // 该渠道访问控制（allowlist）
	// SessionMappings 直配渠道的会话绑定（与 [[bot.connections]] 同构）。
	// legacy [bot.dingtalk] 没有 connection 记录，/new 旋转后的新会话路径
	// 持久化在这里，重启后仍能恢复（见 botruntime.rememberInbound）。
	SessionMappings []BotConnectionSessionMapping `toml:"session_mappings"`
}

// BotConnectionConfig is the desktop-friendly connection record for IM bot
// channels. It keeps install/runtime state separate from legacy per-provider
// knobs so the UI can expose a simple "connect first" flow while old configs
// keep working.
type BotConnectionConfig struct {
	ID               string                        `toml:"id"`
	Provider         string                        `toml:"provider"` // qq|feishu|weixin
	Domain           string                        `toml:"domain"`   // feishu|lark|weixin|qq
	Label            string                        `toml:"label"`
	Enabled          bool                          `toml:"enabled"`
	Status           string                        `toml:"status"` // disconnected|pending|connected|error
	Model            string                        `toml:"model"`
	ToolApprovalMode string                        `toml:"tool_approval_mode"`
	WorkspaceRoot    string                        `toml:"workspace_root"`
	Access           BotAccessConfig               `toml:"access"`
	Credential       BotConnectionCredential       `toml:"credential"`
	SessionMappings  []BotConnectionSessionMapping `toml:"session_mappings"`
	LastError        string                        `toml:"last_error"`
	CreatedAt        string                        `toml:"created_at"`
	UpdatedAt        string                        `toml:"updated_at"`
}

type BotConnectionCredential struct {
	AppID        string `toml:"app_id"`
	AppSecretEnv string `toml:"app_secret_env"`
	AccountID    string `toml:"account_id"`
	TokenEnv     string `toml:"token_env"`
}

type BotConnectionSessionMapping struct {
	RemoteID      string `toml:"remote_id"`
	SessionID     string `toml:"session_id"`
	SessionSource string `toml:"session_source"`
	ChatType      string `toml:"chat_type"`
	UserID        string `toml:"user_id"`
	ThreadID      string `toml:"thread_id"`
	Scope         string `toml:"scope"`
	WorkspaceRoot string `toml:"workspace_root"`
	UpdatedAt     string `toml:"updated_at"`
}

// ServeConfig controls the HTTP serve frontend security settings.
type ServeConfig struct {
	// AuthMode selects the authentication mode for the HTTP serve frontend.
	// "none" (default): no authentication.
	// "token": a pre-shared token in the URL query string.
	// "password": a login page with bcrypt password verification.
	AuthMode string `toml:"auth_mode"`
	// Token is a pre-shared token for auth_mode = "token". When empty, a
	// cryptographically random token is generated at startup and printed.
	Token string `toml:"token"`
	// PasswordHash is a bcrypt hash of the password for auth_mode = "password".
	// Generate one with: reasonix serve --hash-password --password '...'
	PasswordHash string `toml:"password_hash"`
	// BehindProxy indicates the server sits behind a trusted reverse proxy
	// (nginx, Caddy, Cloudflare, etc.) that sets X-Forwarded-For and
	// X-Forwarded-Proto headers. When true, those headers are used for
	// rate-limiting and Secure-cookie decisions. When false (default), they
	// are ignored — an attacker can otherwise forge them.
	BehindProxy bool `toml:"behind_proxy"`
	// BusMCP exposes the sessioncollab mailbox and task cards as an MCP
	// streamable-HTTP endpoint for external agent runtimes (zcode). Off by
	// default; when on, /mcp and /bus/events authenticate with per-role
	// bearer tokens (never the browser cookie), and the routes fail closed:
	// no usable role table means nothing is mounted.
	BusMCP BusMCPConfig `toml:"bus_mcp"`
	// BusWorker runs the unattended headless execution pool for bus task
	// assignments. Independent of BusMCP: mail to the worker contact can
	// come from Reasonix sessions just as well. Off by default.
	BusWorker BusWorkerConfig `toml:"bus_worker"`
	// WebDist points at the desktop frontend web shell build output
	// (desktop/frontend dist built with web.html as its entry). When set,
	// serve hosts that shell under the /web/ prefix (task 701 Web Remote):
	// a phone or tablet browser reaches the session list, message
	// submission, and transcript through the same reasonix serve process.
	// Empty (the default) mounts no /web route at all — byte-for-byte zero
	// behavior change. Auth is never bypassed for the API: the shell itself
	// bootstraps through the existing ?token= query or POST /auth/token
	// fragment exchange, same as the embedded UI.
	WebDist string `toml:"web_dist"`
	// ExperimentalGCChildSession is the task-540 lab switch: when on, the
	// GrandCouncil remote client may spawn a child session derived from the
	// conversation it is driving (POST /spawn-child-session), and GET
	// /capabilities advertises the "child-session" capability so the client
	// can show its entry. The child starts as a full copy of the current
	// conversation in its own session file; the foreground (and the session
	// lease, through the same single rebind path /new and /fork use) moves to
	// it, while the source session keeps its transcript and stays resumable
	// from the session list. The zero value (off) keeps every route and
	// capability byte-for-byte as it was (铁律 2): the route is not mounted
	// and the capability is not advertised. Applies on restart, like every
	// boot-resolved serve switch.
	ExperimentalGCChildSession bool `toml:"experimental_gc_child_session"`
	// ExperimentalGCManageSessions is the task-911 lab switch: when on, the
	// GrandCouncil remote client may manage the project/session group rosters
	// through the serve gateway (GET /manage-groups and POST
	// /manage-groups/{create,rename,delete,reorder}) — the same
	// desktop-projects.json + sidecar the desktop app writes, so both sides
	// stay one roster. GET /capabilities advertises "manage-groups" alongside.
	// The zero value (off) keeps every route and capability byte-for-byte as
	// it was (铁律 2). Applies on restart, like every boot-resolved serve
	// switch.
	ExperimentalGCManageSessions bool `toml:"experimental_gc_manage_sessions"`
	// Pool carries the [serve.pool] serve-pool timeouts (task 1049): the
	// per-project lazily spawned serves behind the desktop/`serve --pool`
	// gateway. Zero values keep the pool defaults, so existing configs are
	// byte-for-byte unaffected.
	Pool PoolConfig `toml:"pool"`
}

// PoolConfig is the [serve.pool] table: timeouts for the pool of lazily
// spawned per-project serve processes behind the single-entry gateway. See
// servepool.PoolTimeoutsFromSeconds for the mapping; both pool hosts (the
// desktop embed and `serve --pool`) honor it.
type PoolConfig struct {
	// SpawnTimeoutSeconds bounds waiting for a lazily spawned project serve
	// to become ready. The pool default is 30 (task 1049: a cold serve start
	// measured ~9s on the dev machine and the previous 8s default timed out
	// every lazy spawn); raise it on slow disks or heavily loaded machines.
	// 0 keeps the default; negative values are ignored.
	SpawnTimeoutSeconds int `toml:"spawn_timeout_seconds"`
	// IdleTimeoutSeconds is how long a pooled serve may sit without traffic
	// before being reclaimed. The pool default is 900 (15 minutes).
	// 0 keeps the default; negative values are ignored.
	IdleTimeoutSeconds int `toml:"idle_timeout_seconds"`
}

// BusMCPConfig is the [serve.bus_mcp] table. See [ServeConfig.BusMCP].
type BusMCPConfig struct {
	// Enabled gates the bus routes. Explicit opt-in, like the serve
	// frontend itself.
	Enabled bool `toml:"enabled"`
	// Roles maps role name → bearer token. Role names are [a-z0-9-]+ and
	// become bus contacts "zcode-<role>"; tokens are 256-bit hex strings
	// (generate with `reasonix bus enroll`, which also writes the remote
	// runtime's MCP config).
	Roles map[string]string `toml:"roles"`
	// MailDir overrides the shared collab mailbox directory. Empty uses the
	// default session-chat support directory, so bus mail and collab mail
	// stay one stream.
	MailDir string `toml:"mail_dir"`
	// HopLimit overrides the mail chain ceiling. 0 keeps the default.
	HopLimit int `toml:"hop_limit"`
	// EventTarget is the contact that hook pushes (POST /bus/events) are
	// delivered to. Empty defaults to "zcode-heartbeat".
	EventTarget string `toml:"event_target"`
	// SpawnRoles lists the roles allowed to call collab_spawn (create a task
	// card and dispatch its assignment mail). Empty denies every role — the
	// tool hands out work, so it stays closed until named explicitly.
	SpawnRoles []string `toml:"spawn_roles"`
	// SpawnDailyQuota caps collab_spawn calls per role per local calendar
	// day. 0 keeps the default (20); the counter lives in the serve process,
	// so it is runaway protection, not billing.
	SpawnDailyQuota int `toml:"spawn_daily_quota"`
}

// BusWorkerConfig is the [serve.bus_worker] table: unattended execution of bus
// task assignments through an external headless agent CLI. The pool drains one
// mailbox contact and runs one subprocess per task, so nothing here touches
// session state — see the busworker package doc for the concurrency model.
type BusWorkerConfig struct {
	// Enabled gates the pool. Explicit opt-in: it spawns external processes
	// with whatever permission mode is configured below.
	Enabled bool `toml:"enabled"`
	// Command is the agent CLI argv[0] to spawn per task. It is invoked as:
	//   <command> -p <prompt> --output-format stream-json --mode <mode>
	Command string `toml:"command"` // default "zcode"
	// Mode is the headless permission mode passed to the CLI: "build"
	// (default; unapproved writes are refused) or "yolo". This is the exact
	// lever the permission matrix discipline warns about — choose per threat
	// model and test both.
	Mode string `toml:"mode"`
	// Workspace is the working directory for spawned runs. Empty inherits
	// the serve process cwd; per-task workspaces ride the assignment mail.
	Workspace string `toml:"workspace"`
	// Concurrency caps parallel runs. Default 2; every lane is one
	// goroutine plus one tracked child process (see busworker doc).
	Concurrency int `toml:"concurrency"`
	// Timeout is the per-run budget (Go duration). Default "30m"; expiry
	// kills the child process tree and fails the card.
	Timeout string `toml:"timeout"`
	// PollInterval is the mailbox poll cadence. Default "5s".
	PollInterval string `toml:"poll_interval"`
	// Contact is the mailbox contact this pool drains. Default
	// "zcode-worker".
	Contact string `toml:"contact"`
	// MailDir overrides the shared mailbox directory (empty: default).
	MailDir string `toml:"mail_dir"`
	// ResultDir is where result_ref JSON files are written. Empty:
	// <mailDir>/bus-results.
	ResultDir string `toml:"result_dir"`
}

// NetworkConfig controls ordinary outbound HTTP traffic such as model providers,
// wallet-balance lookups, updater checks, CodeGraph downloads, and web_fetch.
// web_fetch reuses these proxy settings while keeping its own SSRF-guarded
// dialer.
type NetworkConfig struct {
	// ProxyMode is "auto" (default; environment proxy, then the OS system
	// proxy — Windows IE/PAC/WPAD via internal/sysproxy), "env", "custom",
	// or "off". auto keeps the historical config shape; the OS-detection leg
	// was documented as a placeholder until tl1690 (forkupdate channel checks).
	ProxyMode string `toml:"proxy_mode"`
	// ProxyURL is an advanced custom override such as "socks5://127.0.0.1:7890".
	// When set and proxy_mode = "custom", it wins over the structured proxy table.
	ProxyURL string `toml:"proxy_url"`
	// NoProxy is honored for custom proxies. Env/auto modes use NO_PROXY from the
	// process environment instead.
	NoProxy string             `toml:"no_proxy"`
	Proxy   NetworkProxyConfig `toml:"proxy"`

	// RetryBudget (task 1056, default off) is the lab-switch-gated retry tuning
	// layer — see RetryBudgetConfig for each knob's meaning. Off keeps every
	// hard-coded default byte-for-byte.
	RetryBudget RetryBudgetConfig `toml:"retry_budget"`

	// DialGate (任务 tl1327, 默认开启) is the process-wide dial budget + outage
	// breaker — see DialGateConfig. Zero values keep the built-in defaults;
	// disabled = true is the rollback to pre-tl1327 dial behaviour.
	DialGate DialGateConfig `toml:"dial_gate"`
}

// DialGateConfig (任务 tl1327) tunes the process-level dial gate that bounds
// concurrent new TCP connections and circuit-breaks a dead network. Defaults
// live in the provider package (16 concurrent dials / 3 consecutive failures /
// 45s cooldown); a zero field here means "keep the default". disabled = true
// turns the gate off entirely — dials behave byte-for-byte as before tl1327.
// The gate is fail-open by design: a broken gate reverts to plain dialling.
type DialGateConfig struct {
	// Disabled is the rollback switch (default false = gate on).
	Disabled bool `toml:"disabled"`
	// MaxConcurrentDials overrides the 16-connection process budget when >0.
	MaxConcurrentDials int `toml:"max_concurrent_dials"`
	// FailureThreshold overrides the 3-consecutive-failure breaker trip point
	// when >0.
	FailureThreshold int `toml:"failure_threshold"`
	// CooldownSeconds overrides the 45s breaker cooldown when >0 (the 30-60s
	// window from the task is the sane range).
	CooldownSeconds int `toml:"cooldown_seconds"`
}

// RetryBudgetConfig (task 1056 方案 B) is the lab-switch-gated retry tuning
// family under [network]. Enabled defaults to false — off keeps the historical
// 30s dial timeout, MaxRetries=10, exponential backoff, and no wall-clock cap.
// A non-default value for any of the three knobs is only honored while Enabled
// is true (see NetworkRetryBudget), so flipping only a knob without flipping
// the switch changes nothing.
type RetryBudgetConfig struct {
	// Enabled gates the whole family (task 1056 lab switch, default off).
	Enabled bool `toml:"enabled"`
	// MaxRetries replaces the hard-coded retry.go MaxRetries (10). 0 keeps the
	// const; values >0 take effect only while Enabled is true.
	MaxRetries int `toml:"max_retries"`
	// DialTimeoutSeconds replaces the hard-coded per-attempt dial deadline
	// (30s). 0 keeps the const; a positive value shortens it (e.g. 8s) so a
	// dead dial path fails fast instead of burning 30s per attempt. Only
	// meaningful while Enabled is true — off-state keeps 30s regardless.
	DialTimeoutSeconds int `toml:"dial_timeout_seconds"`
	// FastBackoffSeconds caps the backoff ramp for dial-timeout failures only
	// (not generic transient errors). 0 keeps the default exponential ramp.
	FastBackoffSeconds int `toml:"fast_backoff_seconds"`
	// WallClockSeconds bounds the whole retry loop (all attempts + backoff
	// sleeps) for one SendWithRetry call. 0 disables the cap (today's
	// behaviour). Exceeding it returns a RetryBudgetExhaustedError.
	WallClockSeconds int `toml:"wall_clock_seconds"`
}

// NetworkProxyConfig is the structured custom-proxy editor shape. Password is
// optional and supports ${VAR} expansion, so users can avoid storing it literally.
type NetworkProxyConfig struct {
	Type     string `toml:"type"` // http|https|socks5|socks5h
	Server   string `toml:"server"`
	Port     int    `toml:"port"`
	Username string `toml:"username"`
	Password string `toml:"password"`
}

// NetworkProxySpec returns the expanded proxy settings used by netclient.
func (c *Config) NetworkProxySpec() netclient.ProxySpec {
	return netclient.ProxySpec{
		Mode:        c.Network.ProxyMode,
		URL:         c.expandVars(c.Network.ProxyURL),
		NoProxy:     c.expandVars(c.Network.NoProxy),
		Type:        c.Network.Proxy.Type,
		Server:      c.expandVars(c.Network.Proxy.Server),
		Port:        c.Network.Proxy.Port,
		Username:    c.expandVars(c.Network.Proxy.Username),
		Password:    c.expandVars(c.Network.Proxy.Password),
		DirectHosts: c.directProxyHosts(),
	}
}

// NetworkRetryBudget resolves the [network.retry_budget] family into the
// runtime budget the retry loop reads. Enabled=false (the default) collapses
// every knob to its hard-coded zero so no caller has to re-check the switch —
// provider.TransportTuning and provider.RetryBudgetFromContext both treat the
// zero Budget as "today's behaviour".
type ResolvedRetryBudget struct {
	Enabled     bool
	MaxRetries  int
	DialTimeout time.Duration
	FastBackoff time.Duration
	WallClock   time.Duration
}

func (c *Config) NetworkRetryBudget() ResolvedRetryBudget {
	if c == nil || !c.Network.RetryBudget.Enabled {
		return ResolvedRetryBudget{}
	}
	return ResolvedRetryBudget{
		Enabled:     true,
		MaxRetries:  c.Network.RetryBudget.MaxRetries,
		DialTimeout: time.Duration(c.Network.RetryBudget.DialTimeoutSeconds) * time.Second,
		FastBackoff: time.Duration(c.Network.RetryBudget.FastBackoffSeconds) * time.Second,
		WallClock:   time.Duration(c.Network.RetryBudget.WallClockSeconds) * time.Second,
	}
}

// ResolvedDialGate is the [network.dial_gate] family as the runtime reads it.
// Zero fields keep the provider-package defaults; the settings carry no
// "enabled" tri-state — Disabled=false is the zero value and the gate is on by
// default (tl1327 根治件), so explicit overrides are the only visible change.
type ResolvedDialGate struct {
	Disabled         bool
	MaxConcurrent    int
	FailureThreshold int
	Cooldown         time.Duration
}

// NetworkDialGate resolves the [network.dial_gate] family. nil config (legacy
// assemblers) resolves to all-zeros: keep every default, gate stays on.
func (c *Config) NetworkDialGate() ResolvedDialGate {
	if c == nil {
		return ResolvedDialGate{}
	}
	d := c.Network.DialGate
	return ResolvedDialGate{
		Disabled:         d.Disabled,
		MaxConcurrent:    d.MaxConcurrentDials,
		FailureThreshold: d.FailureThreshold,
		Cooldown:         time.Duration(d.CooldownSeconds) * time.Second,
	}
}

// directProxyHosts collects the base_url hosts of providers marked no_proxy, so
// netclient bypasses the proxy for them without knowing any provider by name.
//
// Only for an auto-detected proxy (auto/env): that proxy is typically a
// GFW-circumvention one not meant for domestic endpoints (e.g. mimo), so keep
// them direct. An explicit proxy_mode = "custom" is the user saying "route
// everything through this" — e.g. a mandatory corporate proxy — so honor it for
// every provider; a custom-proxy user who wants a host direct uses
// network.no_proxy instead (#3635).
func (c *Config) directProxyHosts() []string {
	if c.NetworkProxyMode() == netclient.ModeCustom {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, p := range c.Providers {
		if !p.NoProxy {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(p.BaseURL))
		if err != nil {
			continue
		}
		if h := u.Hostname(); h != "" && !seen[h] {
			seen[h] = true
			out = append(out, h)
		}
	}
	return out
}

// NetworkProxyMode normalizes network.proxy_mode to a known value.
func (c *Config) NetworkProxyMode() string {
	return netclient.NormalizeMode(c.Network.ProxyMode)
}

// SkillsConfig configures skill discovery. Paths adds extra "custom"-scope skill
// roots — each a directory of SKILL.md / <name>.md playbooks — scanned between
// the project roots (.reasonix/.agents/.agent/.claude under the workspace) and
// the global roots. ExcludedPaths hides matching discovery roots without deleting
// folders. ~, relative paths, and ${VAR} expansion are supported. DisabledSkills
// hides named skills from the agent prompt, slash invocation, and skill tools
// while keeping them manageable. DisableImplicitInvocation keeps skills
// discoverable to the host for explicit /skill use and management, but hides
// their index and model-facing invocation tools.
type SkillsConfig struct {
	Paths                     []string `toml:"paths"`
	ExcludedPaths             []string `toml:"excluded_paths"`
	DisabledSkills            []string `toml:"disabled_skills"`
	DisableImplicitInvocation bool     `toml:"disable_implicit_invocation"`
	MaxDepth                  int      `toml:"max_depth"`
}

// ImplicitSkillInvocationEnabled reports whether the model may discover and
// invoke skills without an explicit user slash command. The zero value keeps
// the historical default enabled for old configs.
func (c *Config) ImplicitSkillInvocationEnabled() bool {
	return c == nil || !c.Skills.DisableImplicitInvocation
}

// SkillCustomPaths returns the configured custom skill roots with ${VAR}
// expanded; empty entries are dropped.
func (c *Config) SkillCustomPaths() []string {
	var out []string
	for _, p := range c.Skills.Paths {
		if p = c.expandVars(p); strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

// SkillExcludedPaths returns configured skill roots that should be hidden from
// discovery, with ${VAR} expanded and empty entries dropped.
func (c *Config) SkillExcludedPaths() []string {
	var out []string
	for _, p := range c.Skills.ExcludedPaths {
		if p = c.expandVars(p); strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return out
}

// SkillMaxDepth bounds nested skill discovery. Depth 3 favors bundled skill
// packs while Store keeps nested markdown safe by requiring descriptions.
func (c *Config) SkillMaxDepth() int {
	const (
		defaultDepth = 3
		maxDepth     = 5
	)
	if c == nil || c.Skills.MaxDepth == 0 {
		return defaultDepth
	}
	if c.Skills.MaxDepth < 1 {
		return 1
	}
	if c.Skills.MaxDepth > maxDepth {
		return maxDepth
	}
	return c.Skills.MaxDepth
}

// DisabledSkillNames returns valid disabled skill identifiers, preserving the
// first spelling and dropping duplicates/empty entries.
func (c *Config) DisabledSkillNames() []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range c.Skills.DisabledSkills {
		name = strings.TrimSpace(name)
		if !IsValidSkillName(name) {
			continue
		}
		key := SkillNameKey(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	return out
}

// IsSkillDisabled reports whether name is configured as disabled.
func (c *Config) IsSkillDisabled(name string) bool {
	key := SkillNameKey(name)
	if key == "" {
		return false
	}
	for _, disabled := range c.DisabledSkillNames() {
		if SkillNameKey(disabled) == key {
			return true
		}
	}
	return false
}

// SandboxConfig bounds the blast radius of tool calls (Phase 0: file-writer
// confinement). WorkspaceRoot is the directory the built-in file writers
// (write_file / edit_file / multi_edit / move_file) may modify; empty means the
// current working directory, so writes stay inside the project by default.
// AllowWrite lists extra directories writers may also touch (e.g. a sibling repo
// or a temp dir). ForbidRead lists files or directories the agent may not read or list
// (e.g. ~/.ssh for secrets). Both support ${VAR} / ${VAR:-default} expansion. Reads are
// unrestricted; confining `bash` is Phase 1 (OS-level sandbox).
type SandboxConfig struct {
	WorkspaceRoot string   `toml:"workspace_root"`
	AllowWrite    []string `toml:"allow_write"`
	// AllowGlobal lists directories every project/session may write without
	// approval, including anything under them (the DeepSeek `C:\tmp\...`
	// repeat-approval pain point). Unlike allow_write, these are user-global:
	// a project reasonix.toml cannot override or drop them. Managed from
	// Settings → Permissions → global common dirs.
	AllowGlobal []string `toml:"allow_global"`
	ForbidRead  []string `toml:"forbid_read"`
	// Bash is the OS-sandbox mode for the bash tool: "enforce" jails each
	// command when an OS sandbox is available and refuses bash otherwise; "off"
	// runs it unconfined. Empty uses the platform default.
	Bash string `toml:"bash"`
	// Network allows network egress from inside the bash sandbox. Defaults true
	// so module/package downloads keep working; the boundary is then writes.
	Network bool `toml:"network"`
	// OptimisticWrite, when true, lets path-bound file writers skip the
	// whole-path serialization wait and instead rely on write-if-unchanged
	// ("expected") stale-content detection for parallel safety (see #9213).
	// It also lifts the scheduler's write-claim gates entirely: parent writes
	// gate no subagent (task 315) and subagents no longer serialize on
	// overlapping or undeclared write_paths (task 483) — two subagents that
	// both omit write_paths run in parallel, with overlap safety delegated to
	// the expected-baseline checks.
	//
	// Coverage gaps accepted by turning this on (483-a M1): the expected
	// baseline is an OPTIONAL field on write_file / edit_file / multi_edit /
	// notebook_edit — a caller that omits "expected" gets no baseline
	// protection (edit_file still refuses a non-matching old_string, and
	// line_range edits require source_token — anchor headers are checked
	// only when supplied — but neither is the expected mechanism). These
	// writers expose no expected argument at all: move_file, delete_range,
	// delete_symbol. bash, MCP tools and tool hooks run opaque with no
	// content baseline either. For every write made without an explicit
	// expected value the real safeguard under this mode is the model
	// re-reading current content before writing.
	//
	// Default false keeps the pessimistic path-lock behavior.
	OptimisticWrite bool `toml:"optimistic_write"`
	// ExperimentalBashHeavyGuard is the task-575 replacement for the coverage
	// gap above: under optimistic_write, bash invocations whose command matches
	// the declarative heavy-command whitelist (internal/agent/
	// bash_heavy_commands.go: package install/build orchestration, git
	// worktree-mutating subcommands) take the workspace write lease again, so
	// two sessions running `pnpm install` on one workspace serialize instead of
	// corrupting each other's node_modules. Ordinary commands (ls/cat/git
	// status/…) stay lock-free — the optimistic-parallel win is untouched.
	// Conflict behavior is the existing conservative one: bounded wait
	// (filelock.DefaultWaitTimeout), then a clear "workspace write lease
	// unavailable" refusal. Off (default, 铁律 2) keeps the exact current
	// behavior: bash never takes a hold under optimistic_write.
	ExperimentalBashHeavyGuard bool `toml:"experimental_bash_heavy_guard"`
	// ExperimentalParallelWriterReadOnlyBash is the task-573 fallback for the
	// path-bound (parallel) writer quadrant: when the OS sandbox cannot confine
	// bash writes to the declared write_paths (always the case on Windows, where
	// no OS bash sandbox ships), BindWritePaths drops bash entirely and the
	// child loses read-only self-verification (timestamps, read-only
	// inspections). With this switch on, the dropped bash is re-admitted wrapped
	// in the permission-layer read-only command classifier (readOnlyBash): only
	// permission-classified foreground read-only commands run; every write
	// attempt is still refused and the write-claims isolation is untouched. Off
	// (default, 铁律 2) keeps the exact current behavior: bash stays absent.
	ExperimentalParallelWriterReadOnlyBash bool `toml:"experimental_parallel_writer_readonly_bash"`
}

// WriteRoots returns the directories file-writer tools may modify: the
// workspace root (defaulting to the current working directory when unset), plus
// any AllowWrite extras, with ${VAR} expanded. The roots are returned as given
// (relative or absolute); the confiner resolves them to absolute, symlink-free
// paths. The result is always non-empty, so confinement is on by default.
func (c *Config) WriteRoots() []string {
	return c.WriteRootsForRoot(".")
}

// WriteRootsForRoot is like WriteRoots but falls back to fallbackRoot when the
// config doesn't explicitly set a workspace_root. Desktop tabs pass their
// project root here so tool confinement is correct without changing cwd.
func (c *Config) WriteRootsForRoot(fallbackRoot string) []string {
	root := c.expandVars(c.Sandbox.WorkspaceRoot)
	if root == "" {
		root = fallbackRoot
		if root == "" || root == "." {
			if wd, err := os.Getwd(); err == nil {
				root = wd
			} else {
				root = "."
			}
		}
	}
	roots := []string{root}
	for _, d := range c.Sandbox.AllowWrite {
		if d = c.expandVars(d); d != "" {
			roots = append(roots, d)
		}
	}
	return roots
}

// AllowWriteRoots returns only the configured [sandbox] allow_write extras with
// ${VAR} expanded — the explicit escape-hatch entries, without the workspace
// root that WriteRoots prepends. The session-data write guard treats these as
// user-sanctioned raw access.
func (c *Config) AllowWriteRoots() []string {
	var roots []string
	for _, d := range c.Sandbox.AllowWrite {
		if d = c.expandVars(d); d != "" {
			roots = append(roots, d)
		}
	}
	return roots
}

// GlobalAllowRoots returns the user-global common-directory extras with ${VAR}
// expanded. These roots are honored for every project/session without approval,
// including subdirectories. They originate from the user config [sandbox]
// allow_global and are protected from project override in loadForRoot.
func (c *Config) GlobalAllowRoots() []string {
	var roots []string
	for _, d := range c.Sandbox.AllowGlobal {
		if strings.TrimSpace(d) == "" {
			continue
		}
		if d = c.expandVars(d); d != "" {
			roots = append(roots, d)
		}
	}
	// Debug and only when non-empty: this runs while building every sandbox spec, and the
	// interesting case is rare. It is the one place that answers "why did this write skip the
	// approval prompt" - roots here are honored for every project without asking.
	if len(roots) > 0 {
		slog.Debug("global allow roots honored without approval",
			"feature", "sandbox-allow-global", "roots", len(roots), "dirs", strings.Join(roots, ","))
	}
	return roots
}

// ForbidReadRoots returns the paths the agent is forbidden from reading
// or listing, with ${VAR} expanded. Relative roots are resolved against the
// current working directory; the confiner resolves them to symlink-free paths.
// Empty when no forbid_read entries are configured.
func (c *Config) ForbidReadRoots() []string {
	return c.ForbidReadRootsForRoot(".")
}

// ForbidReadRootsForRoot is like ForbidReadRoots but uses fallbackRoot when
// resolving relative paths (for desktop tabs that pass their project root).
func (c *Config) ForbidReadRootsForRoot(fallbackRoot string) []string {
	root := fallbackRoot
	if root == "" || root == "." {
		if wd, err := os.Getwd(); err == nil {
			root = wd
		} else {
			root = "."
		}
	}
	roots := make([]string, 0, len(c.Sandbox.ForbidRead))
	for _, d := range c.Sandbox.ForbidRead {
		if d = c.expandVars(d); d != "" {
			if !filepath.IsAbs(d) {
				d = filepath.Join(root, d)
			}
			roots = append(roots, d)
		}
	}
	return roots
}

// BashMode normalises the bash-sandbox mode for the current host.
func (c *Config) BashMode() string {
	return c.BashModeForGOOS(runtimeGOOS)
}

// BashModeForGOOS normalises the bash-sandbox mode for tests and cross-platform
// rendering. Windows has no OS-level Bash sandbox and forces the effective mode
// off, even when older configs explicitly requested "enforce". macOS/Linux keep
// the existing explicit-mode behavior.
func (c *Config) BashModeForGOOS(goos string) string {
	if goos == "windows" {
		return "off"
	}
	switch strings.TrimSpace(c.Sandbox.Bash) {
	case "enforce":
		return "enforce"
	case "off":
		return "off"
	case "":
		return "enforce"
	default:
		return "enforce"
	}
}

// AgentConfig configures the harness loop. PlannerModel is optional: when set
// to another provider's name it enables two-model collaboration, where the
// planner handles low-frequency planning in its own session (kept separate so
// each model's prompt prefix stays cache-stable). SubagentModel is the optional
// default for runAs=subagent skills; SubagentModels overrides it per skill name.
type AgentConfig struct {
	SystemPrompt     string `toml:"system_prompt"`
	SystemPromptFile string `toml:"system_prompt_file"`
	// Deprecated compatibility fields. Old TOML and desktop clients may still
	// send them, but config loading normalizes both to zero and rendering omits
	// them. One-off CLI and unattended bot limits remain separate controls.
	MaxSteps        int     `toml:"max_steps"`
	PlannerMaxSteps int     `toml:"planner_max_steps"`
	Temperature     float64 `toml:"temperature"`
	// TraceAsState opts into the Trace-as-State compaction experiment (task 60):
	// compaction summaries see the assistant's reasoning, a stalled run on a short
	// context is routed to re-reading, and model-driven folds carry guards. Off by
	// default — with it off every path behaves exactly as before.
	TraceAsState   bool   `toml:"trace_as_state"`
	PlannerModel   string `toml:"planner_model"`
	WebSearchModel string `toml:"web_search_model"` // empty or auto preserves automatic search selection
	// VisionModel is empty (off), "auto", or a canonical provider/model ref
	// used to summarize images before a text-only executor turn.
	VisionModel         string  `toml:"vision_model"`
	GuardianModel       string  `toml:"guardian_model"`
	GuardianTemperature float64 `toml:"guardian_temperature"`
	// RecoveryModel names the optional recovery reviewer. Empty leaves
	// rule-only recovery; it is not implied by guardian or the main model.
	RecoveryModel string `toml:"recovery_model"`
	// TitleModel names the optional title model (tl1692). Empty (the default)
	// leaves automatic AI session naming OFF entirely — the desktop derives
	// heuristic titles as before and nothing else changes. When set to a
	// canonical provider/model ref, the desktop fires one parallel bounded
	// title request through this model on the session's first user turn; a
	// manual rename is never overridden (manual > auto, always).
	TitleModel string `toml:"title_model"`
	// RecoveryTemperature is accepted from older configs but ignored. Auto
	// Guard review is deterministic at temperature zero.
	RecoveryTemperature float64           `toml:"recovery_temperature"`
	SubagentModel       string            `toml:"subagent_model"`
	SubagentModels      map[string]string `toml:"subagent_models"`
	SubagentEffort      string            `toml:"subagent_effort"`
	SubagentEfforts     map[string]string `toml:"subagent_efforts"`
	MaxSubagentDepth    int               `toml:"max_subagent_depth"`
	// TaskCostBudget lands a task on one summary once it spends this much.
	TaskCostBudget float64 `toml:"task_cost_budget"`
	// TaskTimeBudgetMinutes is the same gate on wall clock. Both ship off.
	TaskTimeBudgetMinutes float64 `toml:"task_time_budget_minutes"`
	// GoalTokenBudget bounds an unattended Goal loop by cumulative tokens.
	// Off unless set: a Goal runs until it finishes or you stop it.
	GoalTokenBudget int `toml:"goal_token_budget"`
	// GoalBudgetConfirm (tl1835) pops the activation confirm dialog when the
	// user activates goalMode from the composer: it shows the goal name plus
	// the current default budget (editable, M units in the UI layer) and the
	// activation only proceeds on confirm. Off (default) keeps the existing
	// direct path byte-for-byte — no dialog, no budget change. The heartbeat
	// auto-activation path never sees the dialog (non-goal: it stays on the
	// configured/default budget without interrupting anyone).
	GoalBudgetConfirm bool `toml:"goal_budget_confirm"`
	// MaxSubagentConcurrency bounds how many sub-agents (task, fleet items,
	// profile skills, nested children) may run at once in one session.
	// 0 means the default (6). Values outside 1–32 are clamped on load.
	MaxSubagentConcurrency int `toml:"max_subagent_concurrency"`
	// Deprecated: SubagentPolicy configured the three-tier delegation prompt
	// (light|balanced|aggressive), retired by tl1933 (constitution subtraction-
	// first ruling: delegation guidance lives in TaskTool.Description() and hard
	// concurrency/cost guardrails live in SubagentScheduler/model/budget keys).
	// The tombstone field survives only so old configs carrying subagent_policy
	// still decode silently; it is never read, never rendered, and the line
	// vanishes on the next save (experimental_dream / tl1453 precedent).
	SubagentPolicy string `toml:"subagent_policy"`
	// ApprovalTier selects who decides reversible unattended approvals
	// (task 52): guardian (default) | parent | human. High-risk approvals
	// always refuse. Empty keeps guardian.
	ApprovalTier string `toml:"approval_tier"`
	// MaxParallelWriters bounds concurrent writer-capable sub-agents that
	// declare non-overlapping write_paths. 0 means the default (3). Must not
	// exceed MaxSubagentConcurrency after normalization.
	MaxParallelWriters int `toml:"max_parallel_writers"`
	// ReviewMaxSteps overrides the built-in step cap for review-family
	// sub-agents (review / security-review / team-architect; built-in default
	// is 8 rounds). 0 keeps the built-in default; an explicit task max_steps
	// argument still wins over this value.
	ReviewMaxSteps int `toml:"review_max_steps"`
	// SubagentDefaultSteps overrides the default step budget for non-review
	// sub-agents (task 118). 0 keeps the formula max(parent*2/3, 12); an
	// explicit task max_steps argument still wins.
	SubagentDefaultSteps int `toml:"subagent_default_steps"`
	// tl2041 B 段（墓碑删除）：ExperimentalDream 墓碑（task-115 dream/distill，
	// tl1453 宪法 Q1 退役）自 struct 删除——退役数周、保存掉行机制已验证
	// （tombstone 窗口已过），存量手写键由 config_key_warn deprecated 清单承接。
	// ExperimentalDecisionPatterns enables the task-801 decision-pattern
	// extraction (MVP Phase 1): after each successful compaction (plus a
	// turn-interval fallback), the bound transcript is scanned incrementally
	// for ruling rounds (user corrections of AI behaviour) and each hit is
	// persisted as an ordinary feedback memory. Off by default (铁律 2): off
	// keeps compact and turn paths byte-identical — no reads, no writes.
	ExperimentalDecisionPatterns bool `toml:"experimental_decision_patterns"`
	// DecisionPatternFilePath overrides where the solidified decision-patterns
	// file lives (task 801 修订七). Empty = the default
	// <reasonix-user-dir>/global-workspace/docs/decision-patterns.md. The
	// heartbeat solidification, its .bak-1..5 backups, and the autopilot
	// injection all follow this path.
	DecisionPatternFilePath string `toml:"decision_pattern_file_path"`
	// DecisionPatternThreshold is how many new decision memories trigger the
	// heartbeat consolidation (task 801 修订六: default 5, panel-tunable).
	// Zero or negative falls back to 5.
	DecisionPatternThreshold int `toml:"decision_pattern_threshold"`
	// DecisionPatternAutoApprove skips the human approval gate before the
	// heartbeat writes decision-patterns.md (task 801 修订六). Off by default:
	// the default posture reports the patterns and waits for the user.
	DecisionPatternAutoApprove bool `toml:"decision_pattern_auto_approve"`
	// ExperimentalDecisionPatternsLayered is the tl1772 injection-layering lab
	// switch (A 方案: index resident + full text on demand). ON = the autopilot
	// injection carries only a per-entry index line (DP 编号 场景关键词→决策
	// 一句话, ≈1.5KB for 18 entries) plus a hard instruction to read the
	// referenced DP full text from the solidified file for ruling/
	// user-correction messages; an unparseable file silently falls back to the
	// full-content form. Ships OFF (铁律 2): off = the legacy full-content
	// injection byte-for-byte (rollback path). Read live per injection — no
	// boot snapshot — so a flip applies on the next autopilot message. B 方案
	// (post-compaction incremental re-injection) is explicitly not built.
	ExperimentalDecisionPatternsLayered bool `toml:"experimental_decision_patterns_layered"`
	// ExperimentalPinnedIndex is the tl1193 plan-E lab switch: the standing
	// pinned tier renders one self-sufficient index line per pinned fact
	// (title + memory-tool reference + scope/type + description capped at 150
	// runes) and bodies leave the standing prefix for on-demand recall. Ships
	// OFF (铁律 2): the zero value keeps the legacy full-body injection
	// byte-for-byte — the pinned budget (1192 ratchet), the recall pool's
	// pinned exclusion and every write-path invariant stay on the pre-1193
	// shape. Unstable tier (实验室「记忆与上下文」组): the mode swaps the
	// standing-tier contract, so it restarts to apply — boot resolves the
	// saved switch into the memory package gate once before the first Load
	// (capabilityGroups boot-snapshot precedent); the desktop flip writes
	// config only. Formerly the env channel
	// REASONIX_EXPERIMENT_TL1193_PINNED_INDEX (pinned_index.go), retired when
	// this field landed — no compat shim: the env var was a merge-line
	// evaluation gate that never shipped in a release build.
	ExperimentalPinnedIndex bool `toml:"experimental_pinned_index"`
	// ExperimentalMemoryIndexSlim is the tl1733 injection-slimming lab switch:
	// ON = emergency bypass — the background memory index section stops
	// injecting entirely and only pinned guidance rides session-context, while
	// the on-demand layer (memory search/read/list) stays complete. Ships OFF
	// (铁律 2): off = the default slimmed injection pipeline (tl1733 Block1:
	// shorter lines, zero-recall cutoff behind its data-maturity gate, 20K-rune
	// budget) — trimming never touches IndexFrom, so tool layers and disk
	// MEMORY.md stay on the full-pool truth. Efficiency tier (实验室「提效」
	// 组), optional tier; boot resolves the saved switch into the memory
	// package gate (pinnedIndex 先例), so a flip applies on restart; the
	// desktop flip writes config only.
	ExperimentalMemoryIndexSlim bool `toml:"experimental_memory_index_slim"`
	// tl2595（2026-12-29 用户指定，宪法 D13 退役）：ExperimentalEditResend
	// （tl1544「运行中编辑重发」）随实验退役整键消亡——回合运行中不允许从
	// 历史用户消息中止并回溯重发（编辑入口维持拒绝现状），回合后的普通编辑/
	// 回溯/分叉/重发链不受影响。存量手写键由 deprecated 清单承接。
	// ExperimentalDraftRewrite (任务 1024 草稿优化) enables the composer's
	// rewrite button: the auxiliary model rewrites the user's draft into a
	// structured, unambiguous version that fills the input box — never sent
	// without the user's confirmation. Off by default (铁律 2): off = no
	// button, the composer layout is byte-for-byte unchanged.
	ExperimentalDraftRewrite bool `toml:"experimental_draft_rewrite"`
	// tl2596（草稿优化改写风格）：四选一——空串=默认（逐字沿用任务 1024 现行
	// 提示词与请求拼装）；lauren_tan/peter_steinberger/matt_pocock 各附一种
	// 风格扩展稿（内部标识与译名分离）。改风格不改 experimental_draft_rewrite
	// 开关；新装/缺省/非法值（Normalize 归一为空串）一律回默认。改写路径每次
	// 请求现读本键（热切换），主提示词/前缀缓存/历史不受影响。
	ExperimentalDraftRewriteStyle string `toml:"experimental_draft_rewrite_style"`
	// tl1741：ExperimentalSessionCollab（task 19 跨会话协作总闸）随「稳定档
	// 不再提供开关」退役（用户 20261121 三拍：清理 false 分支）——协作工具
	// 注册面/信件泵无条件启用（原默认即开，行为零变化）；[desktop] 镜像与
	// load fold 迁移一并删除。存量手写键由 deprecated 清单承接。
	// tl2179：ExperimentalCapabilityGroups（tasks 953/954/955，951 第二批）
	// 随「稳定功能→删开关强制常开」（宪法 D13 判据一，用户 20261211 拍板）
	// 退役——能力组披露（use_capability list v2/组行/组卡/搜索组归属/route
	// 推组）、session_hub L0 聚合件常开注册、九件协作工具撤出暴露面（经
	// session_hub 九个 action 等价承载）；三件共用一键，开关删除即三件全常
	// 开。存量手写键由 deprecated 清单承接。
	// ExperimentalGeneralPurposeSubagent exposes the built-in general-purpose
	// writer profile (task 632): task profile="general-purpose" / run_skill
	// dispatch a writer subagent whose system prompt teaches multi-step
	// implement-verify-report work.
	//
	// tl2626（包 173，用户 20261230 拍板）默认启用：*bool nil=ON（task 265
	// 先例）——新装缺省即把 general-purpose 纳入默认子代理目录，不再要求
	// 实验室开关；启停逐个走「子智能体」页面。显式 false 是记录在案的回退
	// 路径（回 task 632 关闭姿态：built-in 从 skill index 消失，
	// "general-purpose" 按未知 profile 解析；仅隐藏随包 built-in，用户同名
	// skill 不受影响）；显式 true 与 nil 同义。旧配置兼容：bool 字面
	// true/false 原样 decode 进指针，存量手写行语义不变。
	//
	// 两级配置：全局 %APPDATA%\reasonix\config.toml 与项目根 reasonix.toml
	// 均可声明，项目显式值覆盖全局，两级都缺省即 nil=ON（未定义键保留前值
	// 的 decode 语义，不重置）。开与关都是 boot-resolved（boot 快照），
	// 改后需重启 Reasonix 才刷新工具/技能目录。
	//
	// 权限边界不随默认变化：dispatch gate 仍是既有 write_paths claim +
	// sandbox + approval 链；off 姿态即上述 task 632 回退面。
	ExperimentalGeneralPurposeSubagent *bool `toml:"experimental_general_purpose_subagent"`
	// ExperimentalEffortCrossModelMap (task 1169) enables rank-based effort
	// mapping across model vocabularies on a per-request model switch: the
	// carried depth keeps its relative position in the destination's
	// reachable depth list (deepseek max → the destination's ceiling) via
	// MapEffortAcrossVocabularies instead of collapsing to auto when the
	// destination cannot spell the level. Off by default: off keeps the
	// 1161b fold byte-identical — an unmappable depth lands on auto exactly
	// as before, so the switch is a pure rollback path.
	ExperimentalEffortCrossModelMap bool `toml:"experimental_effort_cross_model_map"`
	// Task 265 (lab intake): the three fork-only agent-behaviour features below
	// ship ON via nil-means-on pointers — they are existing behaviour being
	// given an off switch, not new behaviour, so the default must not regress
	// anyone. Each off position falls back to the upstream-equivalent path.
	// ExperimentalCompactionParallel keeps the fork's parallel chunked
	// compaction fragments (4-way worker pool, task 250 intake). Off falls back
	// to the upstream serial summarizer (the guaranteed baseline).
	ExperimentalCompactionParallel *bool `toml:"experimental_compaction_parallel"`
	// ExperimentalContextBudget keeps the per-turn context-state line (#9520).
	// Off returns the model to guessing its window; the compress tool is a
	// separate core-tool surface and is intentionally NOT gated here.
	ExperimentalContextBudget *bool `toml:"experimental_context_budget"`
	// ExperimentalResearchBudget keeps the read-only soft-budget extension
	// path (#10054). Off falls back to the plain 10-round nudge; the
	// extend_research_budget tool disappears from the model's toolset.
	ExperimentalResearchBudget *bool `toml:"experimental_research_budget"`
	// tl2041 B 段（墓碑删除）：ExperimentalSubagentPolicy 墓碑（task-265 委派
	// 档位入口，tl1933 随三档策略整体退役）自 struct 删除——tombstone 窗口已过，
	// 存量手写键由 deprecated 清单承接（SubagentPolicy 字符串墓碑保留）。
	// ExperimentalSubagentMessaging keeps the runtime message channel to
	// running sub-agents (task 616): the parent-side send_message tool, the
	// desktop send box in the subagent panel, and the per-ref mailboxes
	// persisted under subagents/<ref>.mailbox. Nil means on — this switch is
	// the user's explicit 2026-10-08 ruling and the recorded exception to the
	// default-off fork rule. Off removes send_message from the parent
	// registry, returns "disabled" from the desktop binding without touching
	// disk, and never publishes steer handles or drains mailboxes on
	// continue_from — the pre-616 surface byte for byte. Applies on restart
	// (boot snapshot), like every boot-resolved switch.
	ExperimentalSubagentMessaging *bool `toml:"experimental_subagent_messaging"`
	// ExperimentalSessionSelfHeal keeps the built-in session self-heal
	// (任务 1011): on open, a conversation whose selected head is strictly
	// dominated by a longer, newer chain gets switched to that chain, and an
	// over-window projection gets the local diet (strip embedded images, fold
	// old messages) — every step backed up first, logged to the repair log,
	// reversible from the versions panel. Nil means ON (现场两连：1010 检测
	// 已在，1011 只补修复动作)；an explicit false returns the 1010 posture —
	// read-only notices, zero data changes.
	ExperimentalSessionSelfHeal *bool `toml:"experimental_session_selfheal"`
	// ExperimentalSessionReminders enables the in-session delayed self-reminder
	// tool (task 1001): session_remind(set|cancel|list) schedules a durable
	// per-session alarm (<stem>.reminders/) that injects its message back into
	// the conversation when due and rides the 任务579 idle-turn bridge to open
	// a turn. Nil means ON — the 拍板 (commit 9457057) ruled this a pure
	// additive experiment: default-on so the capability is discoverable, off =
	// the tool is unregistered and no reminder timers are armed, while the
	// durable queue files are left untouched so a later flip-on recovers
	// pending alarms from the next boot's scan. Applies on restart (boot
	// snapshot).
	ExperimentalSessionReminders *bool `toml:"experimental_session_reminders"`
	// ExperimentalFullAccess is the "full access (yolo)" lab switch (task 257).
	// On passes every declared write directory through the preflight and the
	// desktop gate without authorization, and runs bash unwrapped. The zero
	// value (off) keeps every authorization surface exactly as it was; boot
	// resolves the value into the writable-root set and the bash spec, so a
	// flip applies on the next restart.
	ExperimentalFullAccess bool `toml:"experimental_full_access"`
	// ExperimentalPreapproveManagedPaths is the task-231 master switch: when it
	// is on AND the run is autopilot, the checked categories below skip their
	// human approval prompt. All five values ship false (铁律 2): the zero
	// value keeps every approval surface byte-for-byte as it is today, and a
	// flip applies to the controller snapshot on the next run start.
	// (toml key omits "_paths": the project-reset test matches the literal
	// "paths =" and a "_paths =" key would trip its substring check.)
	ExperimentalPreapproveManagedPaths bool `toml:"experimental_preapprove_managed"`
	// The four independently checked categories (settings checkboxes). Each
	// only matters while the master switch and autopilot are both on; the
	// hooks category is the highest risk (a prompt injection can rewrite its
	// own hooks), so the settings UI carries a visible warning next to it.
	PreapproveManagedSkills     bool `toml:"preapprove_skills"`
	PreapproveManagedHooks      bool `toml:"preapprove_hooks"`
	PreapproveManagedStores     bool `toml:"preapprove_session_stores"`
	PreapproveManagedBashEscape bool `toml:"preapprove_bash_escape"`
	// ExperimentalActiveTabResident is the task-192 residency policy: off
	// (default) is today's singleSurface-prune + unbounded pin semantics, on
	// retains the active/running tab across a switch-away (zero-reload), caps
	// the exemption at the two most recent tabs, and logs any budget overrun
	// the exemptions cause instead of growing silently (铁律 2/8: the upstream
	// bounded window stays the fallback, this is the opt-in enhancement).
	ExperimentalActiveTabResident bool `toml:"experimental_active_tab_resident"`
	// ExperimentalToolOptimizations is the task-603 "工具优化" lab family
	// switch — later agent-efficiency tool upgrades hang off this one family.
	// First member: edit_file/multi_edit return the edited snippet with
	// surrounding context and file the returned window as fresh read evidence,
	// so a same-file follow-up edit passes the write gate without a separate
	// read_file round trip. Since task 875 the read-back is the DEFAULT with
	// the family lit (an omitted readBack reads back, readBack:false opts
	// out). Task 915 turns the field into a *bool with panel-layer default-on
	// semantics (user ruling: the default value lives in the lab panel, NOT in
	// DefaultConfig): nil (key absent — fresh install / reset) keeps every
	// schema, gate verdict, and tool output byte-identical to the pre-family
	// baseline (铁律 2), while the settings panel treats nil as on and
	// materializes the default by writing true. Only non-nil values render
	// (the task-722 conditional rule): an absent key never gets baked into an
	// explicit false by an unrelated save.
	// 任务 943（迁移收窄）：族拆两键——本键自此只管 readBack 面
	// （ToolOptimizationsEnabled 的三个消费点：Workspace.readBack、
	// BindReadBack、acp 工具组装）；multi_edit 进模型可见列表移交
	// ExperimentalMultiEditInjection（MultiEditInjectionEnabled），旧配置
	// 只写本键的用户经回落语义注入面不丢（见 MultiEditInjectionEnabled 注释）。
	ExperimentalToolOptimizations *bool `toml:"experimental_tool_optimizations"`
	// ExperimentalMultiEditInjection is the task-943 split of the task-603/915
	// 工具优化 family: this key alone decides whether multi_edit joins the
	// provider-visible tool list (the model then gets its full schema and the
	// edit_file "prefer multi_edit" guidance resolves to a real tool; either
	// way multi_edit stays executable via use_capability). Same *bool
	// panel-layer default-on shape as the family key (nil renders nothing —
	// task-722 conditional rule).
	// 迁移语义（943 拆分注释）：键缺省（nil）时回落旧族键
	// experimental_tool_optimizations——存量「族开」配置升级后注入面不丢，
	// 行为与拆分前逐字节一致；显式值恒优先（正向/反向独立开关由此成立）。
	// 两键均缺省 = 注入关，与拆分前基线一致（铁律 2）。
	ExperimentalMultiEditInjection *bool `toml:"experimental_multi_edit_injection"`
	// ExperimentalEditEvidenceRelaxed is the task-789 relaxed edit evidence
	// gate ("工具优化" family companion). On: a read that already completed
	// earlier in the same provider batch counts as valid edit evidence, and an
	// outstanding read requirement no longer hard-blocks bash/shell writes
	// (downgraded to a host-side warning). Off (default, 铁律 2): the gate is
	// byte-identical to the pre-789 baseline — same-batch reads never count and
	// opaque writers stay blocked. Only the Go-side switch ships in task 789;
	// the lab-registry tier entry and the settings-page entry land in the
	// unified registration window.
	ExperimentalEditEvidenceRelaxed bool `toml:"experimental_edit_evidence_relaxed"`
	// ExperimentalMultiEditErrorDetail is the tl-1218 ① evidence error-detail
	// enhancement ("工具优化" family member): on, an evidence-class block
	// (WRITE_EVIDENCE_MISSING / WRITE_EVIDENCE_STALE) appends the CURRENT
	// on-disk content of the missing/mismatched lines to the interception
	// message, so the model can retry against the real text in one step.
	// Bounded: ≤5 lines per file, ≤200 chars per line, ≤2KB total. Off
	// (default, 铁律 2): the message stays byte-identical to the pre-1218
	// baseline (it never includes source text — see describeEvidence). Fixed
	// per boot snapshot; never enters provider bytes.
	ExperimentalMultiEditErrorDetail bool `toml:"experimental_multi_edit_error_detail"`
	// ExperimentalMultiEditEvidenceNarrow is the tl-1218 ② evidence-gate
	// narrow mode ("工具优化" family member): on, an outstanding write-evidence
	// requirement only blocks write-class operations whose paths involve that
	// file — unrelated calls (cross-session messaging etc.) pass instead of
	// riding the collective block. Off (default, 铁律 2): the existing
	// collective-punishment cascade stays byte-identical.
	ExperimentalMultiEditEvidenceNarrow bool `toml:"experimental_multi_edit_evidence_narrow"`
	// ExperimentalMultiEditSkipFailed is the tl-1218 ③ multi_edit
	// skip-failed mode ("工具优化" family member): on, one failed edit inside a
	// multi_edit batch no longer aborts the whole call — the failed step is
	// skipped, later steps still run, and the final response reports every
	// edit (index + applied/failed + reason). Off (default, 铁律 2): the
	// atomic all-or-nothing semantics stay verbatim (any failure leaves the
	// file untouched).
	ExperimentalMultiEditSkipFailed bool `toml:"experimental_multi_edit_skip_failed"`
	// SessionGraphCacheCapacity bounds the process-wide replayed-graph cache
	// that saves reuse across Session instances (task 196fix2; named
	// dag_graph_cache_capacity before the tl1995 dag naming cleanup). 0 keeps
	// the built-in default (3); the reader clamps outside 1..16 and the setter
	// refuses them. Tunable because multi-session interleaved saves thrash any
	// fixed small LRU — capacity 1 scored zero hits on the 0928 reading.
	SessionGraphCacheCapacity int `toml:"session_graph_cache_capacity"`
	// SessionGraphCacheMaxMB is the task-499 total byte ceiling over the same
	// cache, in MiB: the cached set is evicted LRU-until-under, so the worst
	// retained set is exactly this cap (the 10-05 incident showed the count
	// cap alone pinning multi-GB graphs of closed sessions). 0 keeps the
	// built-in default (2048); the reader clamps outside 16..65536.
	SessionGraphCacheMaxMB int64 `toml:"session_graph_cache_max_mb"`
	// SessionGraphCacheEntryMaxMB is the task-499 per-entry admission ceiling
	// in MiB: a single state above it is refused admission so one monster
	// session cannot pin the whole budget after its session closed. The known
	// worst real log (728 MB, task 196) stays under the 1024 default. The
	// reader clamps into 16..65536 and never above the total cap.
	SessionGraphCacheEntryMaxMB int64 `toml:"session_graph_cache_entry_max_mb"`
	// tl1487 四组：ExperimentalOpenCodeGoUsage（task-163 用量卡开关）随
	// 「不提供开关、始终打开」裁决整键移除——用量查询不再有门，存量键由
	// config_key_warn 的 deprecated 清单承接（加载不阻断）。
	// SessionCollabHopLimit only round-trips legacy settings (tl2556).
	SessionCollabHopLimit int `toml:"session_collab_hop_limit"`
	// DetachedIdleReleaseMinutes is the task-308-O4 idle threshold: a detached
	// session (tab closed, no live turn) idle this many minutes gets its
	// runtime released; files stay on disk and reopening reloads through the
	// normal hydrate chain. 0 keeps the package behaviour (never release);
	// values are clamped into [0, 10080] on write. The
	// REASONIX_DETACHED_IDLE_RELEASE_MINUTES env overrides for one process.
	DetachedIdleReleaseMinutes int `toml:"detached_idle_release_minutes"`
	// DetachedTurnWallClockMinutes bounds one detached/background turn's wall
	// clock (tl1500 刀②, 缺陷修复非新特性——诊断报告 §4 最小档②）：超时走
	// 既有取消路径收尾（cause=detached_turn_wall_clock_exceeded）。0 = 默认
	// 30 分钟；负值显式关闭该上限（逃生口）。REASONIX_DETACHED_TURN_WALL_
	// CLOCK_SECONDS env（秒，测试/单进程调试粒度）优先于本键。
	DetachedTurnWallClockMinutes int `toml:"detached_turn_wall_clock_minutes"`
	// GCPercent is the tl1286 GC-strategy dial (debug.SetGCPercent): the
	// percentage of freshly allocated data versus live data that triggers a
	// collection. 0 (default) follows the Go default (equivalent to 100) and
	// leaves the runtime untouched, so a GOGC env override keeps working;
	// lower values reclaim more eagerly (smaller footprint, modest extra CPU —
	// a percentage scales with the live heap, no fixed-ceiling cliff); higher
	// values favor throughput. Replaces the retired go_mem_limit_mb soft
	// limit: a byte ceiling set below steady-state residency drove the
	// collector into a full-throttle spin (the 20261030 whole-machine hang).
	// Clamped into [0, 1000] on write; applied live via the settings setter,
	// at startup otherwise.
	GCPercent int `toml:"gc_percent"`
	// Deprecated: GoMemLimitMB (task 308-O3 soft memory limit) was retired by
	// tl1286 — a limit below steady-state residency makes the collector run
	// continuously. The field is kept only so old configs still decode and
	// the one-shot migration hint can name the retired value; it is never
	// applied and the line disappears from the file on the next save.
	GoMemLimitMB int `toml:"go_mem_limit_mb"`
	// DesktopAlertLogRetentionDays is the tl-1097 retention dial for the
	// WARN/ERROR-only alert log (desktop-alerts.log). 0 (default) = built-in
	// 7 days; explicit values are clamped into [0, 90] on write and 0 means
	// the built-in 7-day default (not "keep forever" — "forever" is -1).
	DesktopAlertLogRetentionDays int `toml:"alert_log_retention_days"`
	// DesktopAlertLogMaxTotalMB is the size ceiling for the alert log family
	// (current + rolled files). 0 (default) = built-in 100MB; explicit values
	// are clamped into [0, 10240] on write and 0 means the built-in 100MB
	// default (not "unlimited" — "unlimited" is -1).
	DesktopAlertLogMaxTotalMB int `toml:"alert_log_max_total_mb"`
	// Task 173: per-capability gates for the collaboration toolset. All ship
	// off (the cautious reading of "the panel decides what is allowed"): a
	// gate off means the capability is withheld — tool-level gates keep the
	// tool unregistered, parameter-level gates return an actionable error
	// that names the panel switch. tl1741x：master switch
	// ExperimentalSessionCollab 随撤开关退役——跨会话协作常开，下列 allow
	// 门不再有总闸前置，各自独立生效。
	SessionCollabAllowDelete       bool `toml:"session_collab_allow_delete"`
	SessionCollabAllowRequireReply bool `toml:"session_collab_allow_require_reply"`
	SessionCollabAllowReadTail     bool `toml:"session_collab_allow_read_tail"`
	SessionCollabAllowCreate       bool `toml:"session_collab_allow_create"`
	SessionCollabAllowSteer        bool `toml:"session_collab_allow_steer"`
	// SessionCollabDeleteUnreadGate enables the task-509 pre-archive
	// unconsumed-mail gate on delete_session (软开关, default off): with it on,
	// the confirm path refuses a target whose inbox still holds entries its
	// seen cursor does not cover (queued≠read), and the dry run reports the
	// count — an unverifiable inbox refuses too (fail closed). Off = the prior
	// behavior byte-for-byte. It constrains an already-gated tool
	// (session_collab_allow_delete) and needs no panel surface; enable by
	// editing config.toml and restarting.
	SessionCollabDeleteUnreadGate bool `toml:"session_collab_delete_unread_gate"`
	// SessionCollabRegistryShellCleanup enables the task-1145 registry-shell
	// convergence (软开关, default off): with it on, the desktop topic
	// inventory reconcile treats "registered in the desktop registry but no
	// main transcript on disk" as a shell — reports it as a mismatch kind,
	// removes it from the registry (tree, groups, title table; the same write
	// path the desktop Delete uses), and wires delete_session's shell probes
	// so a tree-visible shell stops dead-ending on "not in the contact
	// directory". Off = the prior behavior byte-for-byte (the shell mismatch
	// KINDS are still reported — observation is side-effect free). Boot-time
	// snapshot: flipping it applies after a restart.
	SessionCollabRegistryShellCleanup bool `toml:"session_collab_registry_shell_cleanup"`
	// SessionCollabReplyNudge enables the task-530 turn-closure reply reminder:
	// when a turn closes with settled-but-unanswered require_reply mail, the
	// host injects ONE visible reminder round. Off (the default) keeps turns
	// byte-for-byte unchanged. Boot-time snapshot: flipping it applies from the
	// next session start. tl1741x：协作 master switch 已随撤开关退役（协作
	// 常开），本键不再有 parent 前置。
	SessionCollabReplyNudge bool `toml:"session_collab_reply_nudge"`
	// SessionCollabBackground keeps background-woken collaboration sessions
	// OUT of the tab bar (task 264, user final ruling): on, a stand-up builds
	// a detached runtime with no visible tab — mail still lands and is
	// processed through the detached delivery branch. Off (the default) is
	// byte-for-byte baseline: stand-up opens and activates a tab. This is a
	// regular panel setting, NOT the task-224 consumption switch (that one
	// stops delivery entirely); delivery semantics do not change here.
	SessionCollabBackground bool `toml:"session_collab_background"`
	// SessionCollabDailySendLimit caps how many cross-session messages one
	// session may send per day (task 173 ⑥, anti-storm). 0 keeps the package
	// default (no cap).
	SessionCollabDailySendLimit int `toml:"session_collab_daily_send_limit"`
	// Task 309 mailbox defaults for talk_to_session. MailIdempotentDefault
	// (on) dedups same-content redeliveries onto the original mail instead of
	// enqueueing duplicates; MailReceiptDefault (off) asks for a read receipt
	// on every send unless the call overrides it; DefaultDelivery ("steer")
	// is the channel used when a call omits delivery — "followup" restores
	// the old queue-until-next-turn semantics.
	SessionCollabMailIdempotentDefault bool   `toml:"session_collab_mail_idempotent_default"`
	SessionCollabMailReceiptDefault    bool   `toml:"session_collab_mail_receipt_default"`
	SessionCollabDefaultDelivery       string `toml:"session_collab_default_delivery"`
	// ExperimentalCascadeApproval enables task 225: a session working on a
	// task dispatched by an autopilot parent forwards its approval prompts to
	// that parent's Ask channel instead of blocking on its own. Off by
	// default (iron rule 2); the settings-panel checkbox lands with the 173
	// panel, so config.toml is the switch for now.
	ExperimentalCascadeApproval bool `toml:"experimental_cascade_approval"`
	// ExperimentalPendingCards enables task 408 (异步决策点回访): every
	// approval/ask prompt a run reaches is also recorded in a durable
	// per-session card queue ({session, time, summary, context pointer}), so
	// decisions made while the user was away survive turn scroll and restarts,
	// with a pending-count surface ("N 个待你决定") and explicit
	// resolved/timeout/withdrawn closure. Off by default (iron rule 2): it
	// changes no approval semantics (yolo/auto/autopilot tiers untouched) —
	// the queue is user-level bookkeeping on top.
	ExperimentalPendingCards bool `toml:"experimental_pending_cards"`
	// PendingCardTTLMinutes bounds how long a pending card stays pending
	// before the expiry sweep marks it timeout (0 = built-in 30 minutes).
	// Only meaningful while ExperimentalPendingCards is on.
	PendingCardTTLMinutes int `toml:"pending_card_ttl_minutes"`
	// ExperimentalFallbackModel enables task 242: when the primary model fails
	// with a quota-class error after the sampling retry budget, the turn
	// switches to FallbackModel instead of dying. Off by default (iron rule 2)
	// — a silent model swap changes every subsequent answer's provenance, so
	// it must be opted in.
	ExperimentalFallbackModel bool `toml:"experimental_fallback_model"`
	// FallbackModel is the provider/model pair used once the primary is
	// quota-exhausted (task 242). Written as "provider/model"; a bare model
	// id is rejected by SetFallbackModel so identity stays unambiguous (the
	// create_collab_session approver convention). Empty = the switch is on but
	// no target is configured, which keeps the primary behavior.
	FallbackModel string `toml:"fallback_model"`
	// tl2041 B 段（墓碑删除）：ExperimentalCompactModel 墓碑（tl2002 随开关
	// 退役——摘要道按请求形态分派，无 on/off 可门）自 struct 删除——tombstone
	// 窗口已过，存量手写键由 deprecated 清单承接；compact_model 偏好键不受影响。
	// CompactModel is the provider/model pair serving MISS-SHAPED summary
	// requests — the「冷压缩模型」(tl2002; e.g. an economic MiniMax M3 for the
	// cold-batch compaction of stale sessions). Always visible in the model
	// preferences (no lab switch since tl2002); empty = compaction entirely on
	// the conversation model. Written as "provider/model"; a bare model id is
	// rejected by SetCompactModel so identity stays unambiguous (the task-242
	// convention). The ref must resolve through the provider the resolver
	// already knows; an unresolvable ref falls back to the conversation model
	// per request (never blocks compaction). Hot summary requests (the aligned
	// replay form) never read this key — they serve on the conversation
	// destination to hit the prefix cache. The summary's safety caps and
	// chunking keep sizing against the conversation model's window — only the
	// serving destination switches, and the installed projection stays valid
	// across later model switches (task 638 semantics: validity is content-hash
	// based, the lineage key follows the conversation model).
	CompactModel string `toml:"compact_model"`
	// Task 318.1: allow the high-speed model lane (exec-speed prompt injection
	// for the configured highSpeedModels list, task-sibling of the lab page).
	// Off by default (iron rule 2) — off means the list is ignored even when
	// configured, so an unconfigured default config behaves as before.
	ExperimentalHighSpeedModel bool `toml:"experimental_high_speed_model"`
	// Task 318.2: expose the model-driven fold cooldown as configuration.
	// Off by default: the fold cooldown stays the hard-coded 10-minute
	// interval (today's behavior byte-for-byte). On: the cooldown below
	// applies; zero/negative normalizes to 10.
	ExperimentalProactiveCompact bool `toml:"experimental_proactive_compact"`
	// ProactiveCompactCooldownMinutes is the minimum gap between two
	// model-driven folds while ExperimentalProactiveCompact is on (task 318.2;
	// default 10 minutes — the value the hard-coded path always used).
	ProactiveCompactCooldownMinutes int `toml:"proactive_compact_cooldown_minutes"`
	// tl1397 (迭代一,实验档): ranges 小段增量压缩——压力事务先尝试把「上一
	// 摘要边界到活跃轮」的未折叠增量折成一条追加式小摘要,保头前缀逐字节
	// 不动,替代「顶线后整段单 span 全量重写」。Off by default (iron rule 2):
	// off 时压缩路径与引入前逐字节一致;on 时仍受 tl1396 态③红线运行时门
	// 约束(保头 ≥95% 前缀缓存,破线拒装回退全量路径)。风险:高频小折把
	// 刚完成的轮次折成摘要,近因细节从逐字变为摘要级——实验档未稳定档。
	ExperimentalRangesCompact bool `toml:"experimental_ranges_compact"`
	// tl1419 (迭代三,实验档): model-driven ranges folds — the compress_ranges
	// tool lets the model initiate the tl1397 small-segment fold at natural
	// work boundaries instead of waiting for the pressure check. Off by
	// default (iron rule 2): off keeps the tool out of the registry entirely,
	// so the model-visible surface is byte-identical to the pre-tl1419
	// baseline (boot-gated registration, curate_context precedent). On, the
	// fold still rides the tl1397 transaction: the ranges lane switch above
	// must ALSO be on at run time, and the flood gate (per-fold savings floor
	// + sliding frequency window) bounds how often the model may churn the
	// prefix cache — the whole-range compress tool's cooldown deliberately
	// does not apply here (收益限+窗口替代冷却,约束①).
	ExperimentalModelRangesCompact bool `toml:"experimental_model_ranges_compact"`
	// 20261203 用户拍板: ranges 小折触发阈值可配置(绝对 token 步长,对齐
	// billion-context 的 50K 恒定步长语义)。默认 50000,合法范围钳制在
	// [20000, 100000](20K~100K);0/负=用默认。取代旧的窗口 2% 相对门限
	// (max(512, window/50))——相对门限在小窗口过碎、大窗口过频。
	RangesFoldThresholdTokens int `toml:"ranges_fold_threshold_tokens"`
	// tl1992 (E10/E11 三改拍板): ranges_fold_reminder_veto 退役(模型始终有选择权,
	// 合并式征询=唯一折叠路径)。新键 ranges_veto_cooldown_turns 控制模型拒绝(KEEP)
	// 或连续不规范输出后的冷却轮数: 0/负=默认 3 轮, 钳制 [1, 20]。
	RangesVetoCooldownTurns int `toml:"ranges_veto_cooldown_turns"`
	// tl1787 续作 (实验档, 铁律 2 默认关): idle 期 pre-repair 分叉的后台
	// 元信息拼接 (tl1674 阶段二定案) — events idle sweep tick 上挂独立
	// pass: 判据通过的分叉把拼接点/段边界/校验值登记进 <stem>.splices.json
	// 档案袋, 投影内容一个字节不动、零模型调用。off = sweep 不跑该 pass
	// (登记面与引入前逐字节一致); on 且登记失败时不阻塞既有 sweep
	// (静默记日志, 不告警不重试风暴)。
	ExperimentalPrepairAutosplice bool `toml:"experimental_prepair_autosplice"`
	// tl2024 (实验档, 铁律 2 默认关): checkpoint 外部改动漂移检测（读侧防线）。
	// load 时若 .jsonl checkpoint 与事件日志重放结果不一致且 checkpoint mtime
	// 新于 events.jsonl，判「外部 checkpoint 改动」（用户手工合并/编辑器/同步
	// 工具改过 .jsonl 而 events.jsonl 未动 = 2026-12-04 15:03 现场），上浮提示
	// 指引按 docs-site/troubleshooting/session-merge.md 规程处置——不阻断任何
	// 行为，写路径零触碰（fail-closed 属 B 选项，未立项）。off = 判定完全不
	// 跑（与引入前逐字节一致）。未稳定档：新机制无现场数据，误报表现即
	// 「不稳定」。boot 快照消费（SetPinnedIndexMode 先例）：internal/boot 把
	// 保存值解析进 agent 包原子门，load/save 路径只读一个 atomic word；桌面
	// 翻转成功后即时同步门，免重启。
	ExperimentalCheckpointDrift bool `toml:"experimental_checkpoint_drift"`
	// tl1419: sliding window length (minutes) for the model-driven ranges
	// flood gate. 0 = built-in default (5). Configurable so observation data
	// from the tl1397 telemetry surface can retune the limits without a
	// rebuild (参数化预留: the mechanism ships now, tuned N/M come from data).
	ModelRangesFoldWindowMinutes int `toml:"model_ranges_fold_window_minutes"`
	// tl1419: max model-driven ranges folds allowed inside the sliding
	// window. 0 = built-in default (2).
	ModelRangesFoldWindowMax int `toml:"model_ranges_fold_window_max"`
	// tl2041 B 段（墓碑删除）：ExperimentalLiveCompact 墓碑（tl1954 随
	// live-compact 车道退役）自 struct 删除——tombstone 窗口已过，存量手写键
	// 由 deprecated 清单承接。
	// Task 318.3: persist composer drafts across restarts (localStorage
	// cold-start layer, #9580). Off by default (iron rule 2): drafts are
	// runtime-memory only, exactly the pre-#9580 contract.
	// tl2053 B2（用户图6）：ExperimentalComposerDraft 字段随「输入与选区」页
	// 整页移除退役——草稿恒持久化落盘（存储异常自动降级纯内存的保底保留），
	// 旧配置值由 deprecated 清单承接。
	// Task 297: before a long conversation goes cold, compact it once while
	// the cache is still warm — one compaction fee now beats a full-price
	// input on every later wake (a switched model invalidates the whole
	// prefix anyway). Off by default (iron rule 2); mounted on the lab
	// efficiency group's context-governance card as the cache-tuning sibling
	// row with two knobs (815 核验：注释原称 storage 组已过期——561 M3 起实际
	// 挂载点从未变过).
	ExperimentalColdCacheCompact bool `toml:"experimental_cold_cache_compact"`
	// ColdCacheCompactMinBytes is the visible-context size floor (0 = the
	// built-in 600 KiB); the tick counts live transcript + events bytes.
	ColdCacheCompactMinBytes int64 `toml:"cold_cache_compact_min_bytes"`
	// ColdCacheCompactIdleMinutes is the idle time before the pass fires
	// (0 = the built-in 300 minutes = 5h).
	ColdCacheCompactIdleMinutes int `toml:"cold_cache_compact_idle_minutes"`
	// tl2001: the project context-menu "compact cold conversations" batch
	// reads the same two knob shapes as task 297, scoped to one project and
	// triggered manually. IdleHours gates which sessions count as cold
	// (0 = the built-in 144h = 7 days; 1..720 accepted); MinBytes is the
	// visible-context floor (0 = the built-in 400 KiB). The pass itself is
	// always available (no lab switch — the entry is the user's explicit
	// click), only the thresholds are configurable.
	ColdBatchCompactIdleHours int `toml:"cold_batch_compact_idle_hours"`
	// ColdBatchCompactMinBytes is the cold-batch size floor (0 = the built-in
	// 400 KiB); sessions below it are skipped as "too short to be worth
	// compacting" and reported in the batch result list.
	ColdBatchCompactMinBytes int64 `toml:"cold_batch_compact_min_bytes"`
	// tl1378 增量1: the curate_context fine-grained tier. On: the model may
	// replace one already-processed tool result with a one-line note
	// (curate_context drop=[{id,note}]); results it does not name stay
	// verbatim, so the prompt-cache damage is a fraction of a full fold. This
	// fills the gap the fold cooldown leaves: mid-window cleanup while folding
	// is rate-limited away. Off by default (iron rule 2): the tool is not
	// registered at all, so the model-visible surface is byte-identical to the
	// pre-tl1378 baseline.
	ExperimentalCurateContext bool `toml:"experimental_curate_context"`
	// tl1691: zero-summary compaction lane. On: a fold installs a content-hash
	// pointer + folded-work index instead of a model-written digest — the fold
	// spends no provider request at all (the full-prefill summary call, the
	// 8~12万 in/次 the tl1679 report measured, is not spent), and the folded
	// verbatim content comes back through the recall tool. Off by default
	// (iron rule 2): the summary path is byte-identical, and digests folded
	// earlier are not re-merged under this lane (index + recall replace the
	// rolling digest).
	ExperimentalZeroSummaryCompact bool `toml:"experimental_zero_summary_compact"`
	// tl1691: register the recall tool (bring folded conversation back by #n
	// address or keyword search, one budget per compaction). Off by default
	// (iron rule 2): the tool is not registered at all, so the model-visible
	// surface is byte-identical to the pre-tl1691 baseline. Useful on its own —
	// it reads back the folded region the existing summary lane replaces —
	// which is the tl1679 灰度 step ①.
	ExperimentalRecallTool bool `toml:"experimental_recall_tool"`
	// tl1378 增量2: the review-hint prompt layer. On: every reviewHintBatchInterval
	// tool batches or reviewHintTokenDelta estimated tokens of growth, the host
	// appends one advisory line to the latest tool result suggesting a
	// compression review. It only speaks — it never compresses on its own and
	// no threshold feeds back into any maintenance decision. Off by default
	// (iron rule 2): the hint line is never appended, byte-for-byte baseline.
	ExperimentalReviewHint bool `toml:"experimental_review_hint"`
	// ExperimentalUIDriver enables the task 233 batch-2 ui_interact tool:
	// controlled UI driving (activate / click / type / key) for agent-run
	// verification. Off by default (iron rule 2) — injecting input into
	// arbitrary windows is a powerful capability and must be opted in.
	ExperimentalUIDriver bool `toml:"experimental_ui_driver"`
	// ExperimentalAutoLoadOlder enables loading older history by scrolling up
	// while the transcript is already parked at the top (fork task 160). Off by
	// default: the "load older" button is the reliable path, and this scroll
	// trigger is the fork's enhancement layered on top of it.
	ExperimentalAutoLoadOlder bool `toml:"experimental_auto_load_older"`
	// ExperimentalPerfMonitor enables the host performance monitor (task 184):
	// one JSON line per interval carrying process memory/IO/handle counters plus
	// the sizes of the session store's key files, so an intermittent problem can
	// be read off a time series instead of a single snapshot. Off by default: it
	// is pure observation, but it does write a file while it runs.
	ExperimentalPerfMonitor bool `toml:"experimental_perf_monitor"`
	// ExperimentalEventTrigger enables the generic event-trigger engine's
	// live consumers (task 230): registered triggers poll whitelisted
	// read-only checkers on an interval and fire events when a match hits
	// (exit0 / jsonpath / regex). Off by default (fork rule 2): phase 1 ships
	// the engine as a library with no default consumer, so nothing polls until
	// this switch is on and a trigger is registered; event_wait's wait path
	// does not depend on it.
	ExperimentalEventTrigger bool `toml:"experimental_event_trigger"`
	// ExperimentalToolFloodLimit (task 243 A1) enforces a per-turn tool-call
	// cap (toolFloodTurnLimit, 16): a batch that would cross it is cancelled
	// whole with a structured continuation reminder instead of executing.
	// Single-turn count face — storm breaker stays the cross-turn repeat
	// guard. Off by default (fork rule 2): upstream behavior (no count cap)
	// remains the default until the switch is on.
	ExperimentalToolFloodLimit bool `toml:"experimental_tool_flood_limit"`
	// ExperimentalSessionControl enables the cross-session control tools
	// (task 274): stop a peer's active turn and switch a peer's model with
	// fail-closed semantics (set_model refuses while a turn is running —
	// mid-turn model swaps break sampling/promptCacheKey consistency).
	// Off by default (fork rule 2): the directory gains no mutating verbs
	// until this switch is on.
	ExperimentalSessionControl bool `toml:"experimental_session_control"`
	// Task 369: selection quick-actions (translate/explain floating card on
	// transcript selection). Ships off (fork rule 2): off = the selection menu
	// is byte-identical to the pre-369 surface.
	// tl2053 B2（用户图6）：ExperimentalSelectionActions 字段随页移除退役——
	// 划选悬浮卡恒开（原 pre-369 面板形态分支删除）。

	// tl2041 B 段（墓碑删除）：ExperimentalSafetyCostControl（task-517 合并键
	// 总开关，tl1816 方案A 退役）自 struct 删除——tl1816 起无 setter 无消费面
	// （Effective 读数只看三子键），迁移链收编为单函数：legacy B 组 true 直接
	// 写实进 nil 子键（见 migrateSafetyCostControlMasterRetire）。tombstone
	// 窗口已过，存量手写键由 deprecated 清单承接。
	// ExperimentalAutonomousIdleTerminate / ExperimentalLoopStreakNote /
	// ExperimentalEventWaitRecheck are the legacy task-244 B1/B2/B3 keys,
	// kept READ-ONLY so old configs still load.
	// tl2041：原 migrateSafetyCostControlMerge（legacy true→合并键）随合并键
	// 字段退役——legacy true 现由 migrateSafetyCostControlMasterRetire 直接
	// 写实进 nil 子键后清零，迁移终态不变（task 449「either half on = on」
	// union 口径保持）。
	ExperimentalAutonomousIdleTerminate bool `toml:"experimental_autonomous_idle_terminate"`
	ExperimentalLoopStreakNote          bool `toml:"experimental_loop_streak_note"`
	ExperimentalEventWaitRecheck        bool `toml:"experimental_event_wait_recheck"`

	// SafetyIdleTerminate / SafetyLoopStreakNote / SafetyEventWaitRecheck are
	// the task-722 fine-grained sub-switches of the「安全 / 成本控制」card: one
	// per B-group guard, each an explicit value. tl1816 retired the task-517
	// master they used to inherit from: at load every nil sub-switch is
	// materialized with the master's last value (plan A one-shot — pre-722 and
	// 722-era configs keep their exact behaviour), and after that a
	// hand-deleted line reads off (the retired master's own default). The
	// Effective helpers below are the ONLY read path — reading the raw fields
	// directly would silently skip the explicit value.
	SafetyIdleTerminate    *bool `toml:"safety_idle_terminate"`
	SafetyLoopStreakNote   *bool `toml:"safety_loop_streak_note"`
	SafetyEventWaitRecheck *bool `toml:"safety_event_wait_recheck"`

	// ExperimentalReasoningOnlyContinuation (tl-1166): the reasoning-only
	// final repair — a final that carries ONLY reasoning (empty visible
	// answer) gets ONE host reminder to answer directly (B), and a still
	// reasoning-only follow-up is displayed as a synthesized body holding
	// both thinking segments (C). nil (the key absent from config.toml) means
	// ENABLED: the switch only alters turns that are already broken (today
	// they end with a blank answer), normal turns are byte-identical, and the
	// whole flow is bounded to one continuation per turn. An explicit false
	// restores the historical empty-body stop. Read through
	// ReasoningOnlyContinuationEnabled() only — reading the raw pointer would
	// silently miss the default.
	ExperimentalReasoningOnlyContinuation *bool `toml:"experimental_reasoning_only_continuation"`

	// ExperimentalOrphanHandling is the single merged orphan switch (task 449):
	// it gates BOTH halves of the task-244 orphan flow — reclaiming a session
	// lease whose recorded owner PID is dead (B5: crash leftover; a live
	// foreign owner is still respected exactly as before) AND settling
	// recovery-store operations past the covered durable sequence when the
	// store opens (B4: idempotent, same-generation only, records are never
	// deleted). Off by default (fork rule 2): both halves stay opt-in.
	ExperimentalOrphanHandling bool `toml:"experimental_orphan_handling"`
	// ExperimentalOrphanLeaseReclaim / ExperimentalRecoveryOrphanSweep are the
	// legacy task-244 keys, kept READ-ONLY so old configs still load.
	// migrateOrphanHandlingMerge folds any legacy true into
	// ExperimentalOrphanHandling at load and clears them, so the next save
	// carries only the merged key (task 449).
	ExperimentalOrphanLeaseReclaim  bool `toml:"experimental_orphan_lease_reclaim"`
	ExperimentalRecoveryOrphanSweep bool `toml:"experimental_recovery_orphan_sweep"`
	// tl2041 A 段（真死键删除）：ExperimentalModelCapabilityFilter（task-244
	// B9 legacy 键）自 struct 退役——task 551 已移除 B9 gate，读入不渲染无
	// 消费面；宪法 IV 三表对账的 2 个未登记欠账键之一，删除即清账。存量手写
	// 键由 config_key_warn deprecated 清单承接（agent/desktop 两段拼写同删）。
	// tl1741：ExperimentalRuntimeReuse（task 363A 运行时复用池总闸）随「稳定
	// 档不再提供开关」退役（用户 20261121 三拍）——复用池无条件启用（原默认
	// 即开，行为零变化）。存量手写键由 deprecated 清单承接。
	// ExperimentalSessionCwdFollow makes a resumed session run against its own
	// persisted project root (branch meta workspace_root) instead of the
	// process working directory (task 545): relative paths and git commands in
	// the session then resolve against the project the session belongs to.
	// An explicit --dir still wins, and sessions without a usable persisted
	// root (fresh, global-scope, root deleted) fall back exactly as before.
	// Off by default (fork rule 2): the closed state keeps the process-cwd
	// fallback byte-identical.
	ExperimentalSessionCwdFollow bool `toml:"experimental_session_cwd_follow"`
	// CollabInboxMerge controls how the durable inbox drains multiple queued
	// items (task 221). "off" (default) keeps the current one-item-per-dispatch
	// FIFO; "same_sender" merges queued items that share an envelope Source
	// (e.g. one collaborating session) into a single mechanical concatenation;
	// "all" merges every queued item in the drain group. Merging happens at
	// dispatch time only — it never waits to batch, and each merged segment
	// carries its source item id so the original blobs stay traceable.
	CollabInboxMerge string `toml:"collab_inbox_merge"`
	// CollabGuidanceMerge enables the guidance shelf's manual "merge next"
	// button (task 153). Off by default: the queue then behaves exactly as
	// before — one row per message, no merge affordance.
	CollabGuidanceMerge bool `toml:"collab_guidance_merge"`
	// ExperimentalCollabBackgroundDelivery (task 224, redo semantics) switches
	// MailStore's sole consumer: ON, the host pump does NOT stand up sessions
	// or deliver at all — messages stay in the mailbox for the agent's
	// drain_inbox tool; OFF (default, iron rule 2) is the historical pump
	// delivery. It is a CONSUMPTION switch, not an activation policy — for
	// "background sessions stay out of the tab bar" see session_collab
	// background (task 264), which keeps delivery exactly as it was.
	ExperimentalCollabBackgroundDelivery bool `toml:"experimental_collab_background_delivery"`
	// ExperimentalCollabAdmissionGate (tl1340) arms the code-level admission
	// gate on the host collab delivery pump: every claimed message is judged by
	// the deterministic policy table (internal/sessioncollab/admission.go —
	// source × list × @mention → explicit/inferred/ignore) BEFORE any model
	// layer sees it. explicit keeps the message's own delivery intent,
	// inferred is forced down to a queued follow-up, ignore settles terminally
	// with an ignored_admission receipt (no sender notice — retrying cannot
	// change the verdict). The same switch turns on the structured decision
	// log (delivery_decision/decision_reason/session/topic) and the stale
	// pending-mail WARN sweep. OFF (default, fork rule 2) keeps the pump
	// byte-identical to its pre-gate behavior. Live-read per pump pass (the
	// 264 precedent): the gate only re-routes or declines injection, it never
	// changes consumption rights, so a settings flip applies from the next
	// pass without a restart.
	ExperimentalCollabAdmissionGate bool `toml:"experimental_collab_admission_gate"`
	// CollabAdmissionAllow / CollabAdmissionDeny are the recipient-maintained
	// sender contactId rosters the admission gate consults (v1: global for all
	// targets). Deny wins when a contact appears in both. Empty lists mean
	// every sender is "none" — the gate still applies its source/mention
	// rules. Config-only (hand-edited): no settings-UI mirror in this slice.
	CollabAdmissionAllow []string `toml:"collab_admission_allow"`
	CollabAdmissionDeny  []string `toml:"collab_admission_deny"`
	// 任务579: experimental_collab_idle_turn (task 569's switch) is REMOVED —
	// the idle-turn bridge is always on. User ruling 2026-10-07: "不需要做成
	// 一个可以开关的特性，就应该始终打开". The only remaining gate is the
	// drain_inbox mutual exclusion (experimental_collab_background_delivery,
	// guard ④), which is a consumption-mode switch, not this bridge's knob.
	// PerfMonitorIntervalSeconds is the sampler interval; 0 keeps the built-in
	// default (5s) and values outside 1..300 are clamped.
	PerfMonitorIntervalSeconds int `toml:"perf_monitor_interval_seconds"`
	// PerfMonitorRetentionHours bounds how long samples are kept; 0 keeps the
	// built-in default (48h).
	PerfMonitorRetentionHours int `toml:"perf_monitor_retention_hours"`
	// PerfMonitorPaths overrides the monitor's file-size table: glob patterns,
	// resolved on every sample (empty keeps the built-in table of v4 recovery
	// caches, the desktop log and the live transcripts).
	PerfMonitorPaths []string `toml:"perf_monitor_paths"`
	// PerfMonitorHeapIntervalSeconds is the heap-profile dump interval of the
	// perf monitor; 0 keeps the built-in default (60s). Lowering it multiplies
	// the ~0.7MB-per-dump write churn, so explicit values are clamped into
	// 10..3600 (see SetPerfMonitorHeapIntervalSeconds). No settings-view
	// mirror: this knob exists for hand-edited configs during memory
	// investigations only.
	PerfMonitorHeapIntervalSeconds int `toml:"perf_monitor_heap_interval_seconds"`
	// ExperimentalHeapHighProfile arms the perf monitor's threshold-triggered
	// heap snapshot (task 501): while the monitor samples, a workingSetMb or
	// heapInuseMb reading at or above the threshold immediately writes
	// logs/perf/heap-high-<MB>MB-<ts>.pprof (30-min same-tier cooldown, 1GB
	// watermark tiers, 7-day retention). The 60s rolling heap pool keeps only
	// the newest 3, so the profile of the inflation moment was being overwritten
	// before anyone could collect it (the 499 investigation lost the 14.6GB
	// scene this way) — the high-water pool exists so that cannot happen again.
	// Off by default (fork rule 2): with it off the sampler is byte-for-byte
	// today's behavior. It rides the perf monitor's sampling loop, so
	// experimental_perf_monitor stays the master switch.
	ExperimentalHeapHighProfile bool `toml:"experimental_heap_high_profile"`
	// PerfMonitorHeapHighThresholdMB is the heap-high trigger threshold in MB
	// (task 501); 0 keeps the built-in default (PerfMonitorHeapHighDefaultMB).
	// Explicit values are clamped into 1024..131072 (see
	// SetPerfMonitorHeapHighThresholdMB). Task 528 added the settings-panel
	// numeric input, so the setter now also writes the [desktop] settings-view
	// mirror (like perf_monitor_interval_seconds).
	PerfMonitorHeapHighThresholdMB int `toml:"perf_monitor_heap_high_threshold_mb"`
	// PerfMonitorHeapKept is the rolling-pool size of the perf monitor's 60s
	// heap profiles (tl2164); 0 keeps the built-in default
	// (PerfMonitorHeapKeptDefault, 15). Explicit values are clamped into
	// 1..180 — a hand-edited config must not delete every scene down to zero,
	// nor let a typo keep thousands of ~0.7MB dumps. The settings-panel numeric
	// input writes through the setter, which also maintains the [desktop]
	// settings-view mirror (like perf_monitor_heap_high_threshold_mb).
	PerfMonitorHeapKept int `toml:"perf_monitor_heap_kept"`
	// tl2462 常开收口：stalled_intent_nudge / standard_continuation /
	// stalled_intent_nudge_limit 三键已退役（功能恒开、无 UI；已存值按未知
	// 键容错忽略；护栏见 experimental_render_test / continuation_policy 测试）。
	// InterruptedAutoResume (tl 1105): when on, a turn that stops with a
	// genuine outcome-unknown interruption gets exactly ONE host continuation
	// turn carrying the already-persisted bounded recovery summary, instead of
	// idling until the user manually opens the next round (the 2026-10-23
	// 装机链 incident: a restart_update execute killed the in-flight
	// verification call; the recovery panel was ignored and the session went
	// dead until the user manually sent a message). Default off — off keeps the
	// pre-1105 idle stop byte-for-byte.
	InterruptedAutoResume bool `toml:"interrupted_auto_resume"`
	// ReadinessCatchUp lets an ordinary (non-autopilot) turn spend a bounded
	// number of visible catch-up rounds on an unmet delivery readiness contract
	// before the host pauses with the recovery card (task 117 P1). Off by
	// default: upstream ends the run on the FIRST unsatisfied delivery answer
	// and lets the host decide what happens next, and that stays the default.
	// The fork's variant reuses the machinery autopilot already runs for
	// unattended turns - a transcript-visible host message naming the missing
	// evidence, never a hidden retry.
	ReadinessCatchUp bool `toml:"readiness_catch_up"`
	// ReadinessCatchUpLimit caps catch-up rounds per run. 0 keeps the built-in
	// default (1). Values above 2 are clamped: two rounds let the model cite a
	// gap it merely forgot, and beyond that the gap is real.
	ReadinessCatchUpLimit int `toml:"readiness_catch_up_limit"`
	// PlanResearchGate makes a plan-mode turn delegate a read-only investigation
	// before the host accepts a plan written from the visible prefix alone
	// (task 118). Off by default: it is a process step, not a repair, so it is
	// opt-in and bounded to one ask per run - and the ask always offers the exit
	// of naming what was deliberately not read.
	PlanResearchGate bool `toml:"plan_research_gate"`
	// PlanResearchGateLimit caps gate rounds per run. 0 keeps the built-in
	// default (1). Values above 2 are clamped.
	PlanResearchGateLimit int `toml:"plan_research_gate_limit"`
	// Task 845 (user-ratified three-lane retry semantics) — the retry knobs.
	// Defaults keep the pre-845 behavior exactly (default-value = current
	// behavior); every field accepts 0/negative to mean that default.
	//   RetryWaitBudgetMinutes bounds the waiting lane (429 queue / 5xx
	//   recovery) per turn; default 10 (the #9889 budget).
	//   RetryQueueMax caps the 429 queue ROUNDS; 0 = uncapped — the time
	//   budget above already bounds the lane (the pre-845 shape).
	//   QuotaWaitBudgetMinutes bounds the NEW quota long-wait lane; default 30.
	//   QuotaWaitIntervalMinutes is the probe cadence when the provider does
	//   not state a Retry-After; default 5.
	RetryWaitBudgetMinutes   int `toml:"retry_wait_budget_minutes"`
	RetryQueueMax            int `toml:"retry_queue_max"`
	QuotaWaitBudgetMinutes   int `toml:"quota_wait_budget_minutes"`
	QuotaWaitIntervalMinutes int `toml:"quota_wait_interval_minutes"`
	// ReadOnlyTaskBackground exposes the optional run_in_background argument on
	// read_only_task (task 118). Off by default: the tool's contract is that a
	// read-only dispatch has no durable host side effects, and a background run
	// is one. Measured need: across the local session corpus every read-only
	// dispatch (12/12) ran in the foreground while 34/38 writer tasks already
	// ran in the background, so research was the part that serialized.
	ReadOnlyTaskBackground bool `toml:"read_only_task_background"`
	// OutputStyle selects a persona/tone block folded into the system prompt at
	// startup (a built-in like "explanatory"/"learning"/"concise", or a custom
	// .reasonix/output-styles/<name>.md). Empty = the unmodified prompt.
	OutputStyle string `toml:"output_style"`
	// Deprecated compatibility field. Automatic plan mode was retired in config
	// version 5; old TOML remains readable, but loading normalizes it to "off"
	// and rendering omits it. Plan mode remains available as an explicit user
	// choice.
	AutoPlan string `toml:"auto_plan"`
	// ReasoningLanguage controls the preferred language for visible reasoning
	// text. Empty/auto follows the conversation language. Applied as transient
	// turn context, not the stable prompt.
	ReasoningLanguage string `toml:"reasoning_language"`
	// Deprecated compatibility field paired with AutoPlan. Old TOML remains
	// readable, but loading clears it and rendering omits it.
	AutoPlanClassifier string `toml:"auto_plan_classifier"`
	// Soft/snip/force are retired compatibility keys; only CompactRatio is active.
	SoftCompactRatio    float64 `toml:"soft_compact_ratio"`
	ToolResultSnipRatio float64 `toml:"tool_result_snip_ratio"`
	CompactRatio        float64 `toml:"compact_ratio"`
	CompactForceRatio   float64 `toml:"compact_force_ratio"`
	// ContextEditing is retired; native tool clearing is no longer an auto path.
	ContextEditing string `toml:"context_editing"`
	// Keep and RecentKeep are deprecated compatibility fields. They remain
	// readable and writable but Harness-style compaction ignores them.
	Keep       []string `toml:"keep"`
	RecentKeep int      `toml:"recent_keep"`
	// ColdResumePrune elides stale tool results when a session reopens past the
	// provider cache window. nil = default enabled.
	ColdResumePrune *bool `toml:"cold_resume_prune"`
	// PlanModeReadOnlyCommands is retained for old config/session round trips. Main
	// Plan bash calls now use the ordinary Permissions classifier and Sandbox.
	PlanModeReadOnlyCommands []string `toml:"plan_mode_read_only_commands"`
	LegacyAnchorSafetyGate   bool     `toml:"legacy_anchor_safety_gate"`  // user-global rollback to the full-read guard
	CompletionValidation     string   `toml:"completion_validation"`      // retired; retained for old config reads
	CompletionEvaluatorModel string   `toml:"completion_evaluator_model"` // retired; ignored
	// TextRepeatN and TextRepeatThreshold tune the streamed-text repetition
	// guard (task 110). Zero keeps DefaultTextRepeatN/Threshold; a negative
	// threshold disables the guard for this config.
	TextRepeatN         int `toml:"text_repeat_n"`
	TextRepeatThreshold int `toml:"text_repeat_threshold"`
}

// ProviderEntry declares a model provider instance. ContextWindow is the model's
// token budget; the harness compacts older history as a turn's prompt approaches
// it (see agent compaction). 0 disables compaction for the instance.
type ProviderEntry struct {
	DisplayName string `toml:"display_name,omitempty"` // UI label; Name remains the stable routing identity.
	// Hidden keeps a connection out of every picker without touching its identity:
	// <provider>/<model> refs still resolve, so sessions, tabs and tasks that were
	// saved against it keep working. Absent (false) renders exactly as before.
	Hidden        bool              `toml:"hidden,omitempty"`
	Name          string            `toml:"name"`
	Kind          string            `toml:"kind"`
	BaseURL       string            `toml:"base_url"`
	ChatURL       string            `toml:"chat_url"`    // legacy OpenAI chat endpoint override; retained with its historical semantics
	RequestURL    string            `toml:"request_url"` // exact provider request URL written by current settings UI
	Model         string            `toml:"model"`       // a single model (back-compat)
	Models        []string          `toml:"models"`      // a vendor's model list (one base_url/key, many models)
	ModelsURL     string            `toml:"models_url"`  // auto-fetch models from this URL on startup
	Default       string            `toml:"default"`     // default model when Models is set (else Models[0])
	APIKeyEnv     string            `toml:"api_key_env"`
	PresetID      string            `toml:"preset_id"`      // curated preset identity; UI-only metadata, not sent to model providers.
	PresetVersion int               `toml:"preset_version"` // curated preset schema version for future migrations.
	Headers       map[string]string `toml:"headers"`        // optional extra HTTP headers for compatible gateways; secrets should stay in api_key_env.
	ExtraBody     map[string]any    `toml:"extra_body"`     // optional extra top-level JSON request body fields for OpenAI-compatible gateways.
	AuthHeader    bool              `toml:"auth_header"`    // for Anthropic-compatible gateways that expect Authorization: Bearer instead of x-api-key.
	// ResponsesMode selects the Responses API context strategy. Empty preserves
	// vendor detection; DeepSeek is stateless while compatible endpoints may use
	// stateful previous_response_id continuation.
	ResponsesMode string `toml:"responses_mode"`
	// ResponsesStateful is the legacy boolean form retained for config
	// compatibility. ResponsesMode wins when both are present.
	ResponsesStateful  *bool `toml:"responses_stateful"`
	resolvedAPIKey     string
	credentialsFrozen  bool
	probeAPIKey        bool   // WithAPIKeyForProbe copy: live credential refresh (任务1308) must not swap the caller-issued draft key
	credentialProxyURL string // runtime-only loopback transport, never persisted
	resolvedSource     CredentialSource
	BalanceURL         string `toml:"balance_url"` // optional; a provider-specific wallet-balance endpoint (DeepSeek: https://api.deepseek.com/user/balance). Empty = no balance readout.
	ContextWindow      int    `toml:"context_window"`
	// MaxOutputTokens is a protocol-neutral total output budget for one turn.
	// Zero means official DeepSeek omits the field (server 384K ceiling) and
	// other vendors keep their own defaults. Effort selects thinking depth only.
	// A positive value is an explicit cost cap. A negative value omits optional
	// wire limits when the protocol allows; official DeepSeek Anthropic still
	// sends 384K because max_tokens is mandatory. Never feeds compact_ratio.
	MaxOutputTokens int                          `toml:"max_output_tokens"`
	Price           *provider.Pricing            `toml:"price"`  // legacy/provider-wide fallback
	Prices          map[string]*provider.Pricing `toml:"prices"` // optional per-model prices; keys are model ids
	// BillingCurrency is the frozen list-price currency (ISO-4217). Independent
	// of [billing].display_currency; switching display never rewrites this.
	BillingCurrency string `toml:"billing_currency"`
	// BillingMode is payg (default) or subscription_equivalent (e.g. MiMo Token Plan).
	BillingMode string `toml:"billing_mode"`

	persistedOfficialCurrency string

	// Thinking / Effort are provider-kind-specific knobs forwarded to the provider
	// via Config.Extra. The anthropic provider reads Thinking="adaptive" to enable
	// extended thinking and Effort ("low".."max") to tune depth. The
	// openai-compatible provider forwards Effort as reasoning_effort for
	// thinking-capable models; DeepSeek V4 Flash accepts low|high|max while
	// other DeepSeek models retain their model-specific capability mapping.
	// Empty = provider default.
	Thinking string `toml:"thinking"`
	Effort   string `toml:"effort"`
	// Vision marks the model as accepting image input. When set, images the user
	// attaches are embedded in the request (image_url for openai-kind, base64
	// blocks for anthropic). Off by default: text-only models 400 on image input,
	// and image tokens are heavy — gating keeps text-only flows cheap (the prompt
	// prefix is byte-identical with no image, so the cache is unaffected either way).
	Vision bool `toml:"vision"`
	// VisionModels is legacy; new settings use model-level ModelOverrides.Vision.
	// Keep this field readable for existing configurations.
	VisionModels []string `toml:"vision_models"`
	// HighSpeedModels marks specific models of this provider as high-throughput
	// (high TPS). It is user-maintained (set from the model panel checkbox), not
	// inferred from the model id: a "flash" id does not imply high TPS, and a
	// low TPS model must never be treated as fast. When the running model is in
	// this list, each user turn is prefixed with the exec-speed-mode transient
	// block coaching async/parallel execution (see internal/agent).
	HighSpeedModels []string `toml:"high_speed_models"`
	// VisionDetail sets the openai image_url detail hint (low|high); empty = auto
	// (the field is omitted). "low" caps an image to a fixed ~85 tokens for cheap
	// coarse reads; ignored by providers without the knob (e.g. anthropic).
	VisionDetail string `toml:"vision_detail"`
	// WebSearch enables independent search with this account. Nil uses the
	// official DeepSeek default; explicit values and legacy native search
	// history survive config rewrites.
	WebSearch *bool `toml:"web_search"`
	// ReasoningProtocol selects the request shape for OpenAI-compatible reasoning
	// models. Empty/auto uses the model capability registry plus endpoint
	// heuristics. Explicit values select DeepSeek, GLM, Kimi K3, or standard
	// OpenAI reasoning contracts; none disables automatic reasoning controls.
	ReasoningProtocol string `toml:"reasoning_protocol"`
	// SupportedEfforts lists the /effort levels this provider/model exposes.
	// Non-empty values override built-in Kind/BaseURL defaults except for fixed
	// Kimi K3 reasoning. "auto" is the implicit prefix — always accepted.
	// DefaultEffort resolves it; omit DefaultEffort (or set one outside this
	// list) to fall back to SupportedEfforts[0].
	SupportedEfforts []string `toml:"supported_efforts"`
	// DefaultEffort is the /effort level used when the user picks "auto" or
	// has not set Effort. Ignored for empty SupportedEfforts or fixed Kimi K3.
	DefaultEffort string `toml:"default_effort"`
	// ModelOverrides customizes capability metadata after ResolveModel selects a
	// concrete model from a multi-model provider. Use it when a gateway exposes
	// mixed DeepSeek/OpenAI/no-reasoning or mixed vision/text models under one
	// base_url/key.
	ModelOverrides map[string]ProviderModelOverride `toml:"model_overrides"`
	visionOverride *bool
	audioOverride  *bool
	videoOverride  *bool
	// NoProxy reaches this provider's base_url directly, never through the proxy.
	// For China-only endpoints a foreign-exit proxy resets the TLS handshake (#2803).
	NoProxy bool `toml:"no_proxy"`
	// CacheTTLMinutes overrides the vendor-default prefix-cache retention used by
	// cold-resume prune. Zero uses the vendor default (DeepSeek/unknown 24h, DashScope/Anthropic 5m).
	CacheTTLMinutes int `toml:"cache_ttl_minutes"`
}

type ProviderModelOverride struct {
	ReasoningProtocol string   `toml:"reasoning_protocol"`
	SupportedEfforts  []string `toml:"supported_efforts"`
	DefaultEffort     string   `toml:"default_effort"`
	Vision            *bool    `toml:"vision"`
	// Audio gates direct file audio input for this model (task 1008). Nil
	// inherits the adapter-resolved modality; true forces audio on when the
	// protocol supports it, false forces it off. Like vision, it only ever
	// affects the user-turn content shape — never tools or system prompt bytes.
	Audio *bool `toml:"audio"`
	// Video gates direct file video input for this model (tl1767). Nil
	// inherits the adapter-resolved modality; true forces video on when the
	// protocol supports it, false forces it off. Like audio, it only ever
	// affects the user-turn content shape — never tools or system prompt bytes.
	Video *bool `toml:"video"`
	// OutputText / OutputImage / OutputAudio are user-declared OUTPUT
	// capabilities (tl2526, capability-driven): the checkbox in the model
	// capability dialog is the single source of truth for what a model can
	// produce — no model-name guessing. OutputImage=true enables the
	// generate_image tool on this model; OutputAudio=true is the same shape
	// reserved for the TTS tool (tl2527). OutputText defaults to engaged for
	// chat; unchecking marks an output-only model (declarative metadata the
	// dialog round-trips). Nil = not declared; UI defaults apply. Declared
	// specialized-output (image/audio) models never surface in chat pickers
	// (ChatModelList) — internal tools call them instead.
	OutputText  *bool `toml:"output_text"`
	OutputImage *bool `toml:"output_image"`
	OutputAudio *bool `toml:"output_audio"`
	// ContextWindow overrides the provider-wide context budget for this model.
	// Zero inherits ProviderEntry.ContextWindow so existing configurations keep
	// their current compaction behavior.
	ContextWindow int `toml:"context_window"`
	// MaxOutputTokens overrides the provider-wide output budget. Zero inherits;
	// positive values set a cap and negative values omit optional wire limits.
	MaxOutputTokens int `toml:"max_output_tokens"`
}

// ModelList returns the models this provider exposes: the explicit `models` list,
// or the single `model` as a one-element list (back-compat). Empty if neither set.
func (e *ProviderEntry) ModelList() []string {
	if len(e.Models) > 0 {
		return e.Models
	}
	if e.Model != "" {
		return []string{e.Model}
	}
	return nil
}

// IsLikelyChatModel reports whether a model ID looks like a chat/completion
// model rather than a specialised audio/vision/embedding model. It applies a
// conservative name-based heuristic — the OpenAI-compatible /models API does
// not return capability/modality metadata, so this is the most reliable
// fallback until providers add such fields.
//
// The heuristic works in two passes:
//  1. Multi-word substring check for compound terms that span separators
//     (e.g. "text-embedding", "text-to-speech").
//  2. Token-level check: the model ID is split on common separators (- _ . / :)
//     and each token is compared against a set of known non-chat keywords.
//
// "voice" is intentionally absent from the non-chat set because it is too
// broad — legitimate future chat models may include it in their name.
func IsLikelyChatModel(model string) bool {
	model = strings.TrimSpace(model)
	if model == "" {
		return false
	}
	lower := strings.ToLower(model)

	// Pass 1: compound terms that span separator boundaries.
	var compoundNonChat = []string{
		"text-embedding", "text-to-speech", "speech-to-text",
	}
	for _, c := range compoundNonChat {
		if strings.Contains(lower, c) {
			return false
		}
	}

	// Pass 2: token-level check.
	tokens := strings.FieldsFunc(lower, func(r rune) bool {
		return r == '-' || r == '_' || r == '.' || r == '/' || r == ':'
	})
	var nonChatTokens = map[string]bool{
		"asr": true, "stt": true, "tts": true,
		"whisper": true, "embedding": true,
		"moderation": true, "rerank": true, "dall": true,
		"transcription": true,
		// tl2473: image-generation model families (gpt-image-*, MiniMax-*-Image,
		// image-01, dall-e-*) must never surface in the chat model picker. No
		// mainstream chat model carries an "image" token — vision INPUT models
		// (gpt-4o, gemini-flash) don't; image GENERATION is the family that does.
		"image": true,
	}
	for _, tok := range tokens {
		if nonChatTokens[tok] {
			return false
		}
	}
	return true
}

// ChatModelList returns ModelList filtered to likely chat/completion models.
// Non-chat models (TTS, STT, ASR, embedding, etc.) are excluded so they do
// not appear in the chat model picker. tl2526 adds the declaration-aware half:
// a model the user declared as image/audio OUTPUT (ModelOverrides, capability
// dialog) is a specialized model — internal tools (generate_image, the future
// TTS tool) call it, chat pickers never list it. Vision-style image-INPUT
// overrides are unaffected: a vision chat model stays listed. Use ModelList()
// only when the full raw provider model list is needed, such as config
// serialization, provider diagnostics, or model-fetch editing.
func (e *ProviderEntry) ChatModelList() []string {
	raw := e.ModelList()
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, m := range raw {
		if !IsLikelyChatModel(m) {
			continue
		}
		if e.DeclaresSpecializedOutput(m) {
			continue
		}
		out = append(out, m)
	}
	return out
}

// DeclaresSpecializedOutput reports whether the model carries a user-declared
// image/audio OUTPUT capability override (tl2526). Declared specialized models
// are callable by internal tools but never offered as chat models.
func (e *ProviderEntry) DeclaresSpecializedOutput(model string) bool {
	ov, ok := e.ModelOverrides[model]
	if !ok {
		return false
	}
	return ov.OutputsImage() || ov.OutputsAudio()
}

// OutputsImage reports a user-declared image-output capability (tl2526): the
// capability-dialog checkbox, not a name heuristic.
func (o ProviderModelOverride) OutputsImage() bool { return o.OutputImage != nil && *o.OutputImage }

// OutputsAudio reports a user-declared audio-output capability (tl2526).
func (o ProviderModelOverride) OutputsAudio() bool { return o.OutputAudio != nil && *o.OutputAudio }

// DefaultModel returns the provider's default model: explicit `default`, else first of ModelList.
func (e *ProviderEntry) DefaultModel() string {
	if e.Default != "" {
		return e.Default
	}
	if l := e.ModelList(); len(l) > 0 {
		return l[0]
	}
	return ""
}

// HasModel reports whether m is one of the provider's models.
func (e *ProviderEntry) HasModel(m string) bool {
	return slices.Contains(e.ModelList(), m)
}

// PriceForModel returns the configured per-1M-token price for model (per-model wins, legacy fallback).
func (e *ProviderEntry) PriceForModel(model string) *provider.Pricing {
	if e == nil {
		return nil
	}
	if e.Prices != nil {
		if p := e.Prices[strings.TrimSpace(model)]; p != nil {
			return clonePricing(p)
		}
	}
	return clonePricing(e.Price)
}

// applyModelPrice pins the active model's price on a resolved copy: an unpriced
// model (tl2608, arrived via 「刷新模型列表」) takes the embedded official list
// price at use time instead of billing partial_priced 0; never persisted.
func (e *ProviderEntry) applyModelPrice() {
	if e == nil {
		return
	}
	if e.Price = e.PriceForModel(e.Model); e.Price == nil {
		e.Price = e.officialCatalogPrice(e.Model)
	}
}

func (e *ProviderEntry) applyModelOverride() {
	if e == nil || len(e.ModelOverrides) == 0 {
		return
	}
	ov, ok := e.modelOverrideForModel(e.Model)
	if !ok {
		return
	}
	if ov.ReasoningProtocol != "" {
		e.ReasoningProtocol = ov.ReasoningProtocol
	}
	if ov.SupportedEfforts != nil {
		e.SupportedEfforts = append([]string(nil), ov.SupportedEfforts...)
	}
	// A model override's vocabulary replaces the connection list wholesale
	// (including its default). A default_effort with no list of its own
	// (task 1053) pins one level on the inherited vocabulary without erasing
	// it, else the row it was picked from would collapse the moment it saves.
	if ov.SupportedEfforts != nil {
		e.DefaultEffort = ov.DefaultEffort
	} else if ov.DefaultEffort != "" {
		e.DefaultEffort = ov.DefaultEffort
	}
	if ov.Vision != nil {
		e.visionOverride = ov.Vision
	}
	if ov.Audio != nil {
		e.audioOverride = ov.Audio
	}
	if ov.Video != nil {
		e.videoOverride = ov.Video
	}
	if ov.ContextWindow > 0 {
		e.ContextWindow = ov.ContextWindow
	}
	if ov.MaxOutputTokens != 0 {
		e.MaxOutputTokens = ov.MaxOutputTokens
	}
}

func (e *ProviderEntry) modelOverrideForModel(model string) (ProviderModelOverride, bool) {
	model = strings.TrimSpace(model)
	if e == nil || model == "" || len(e.ModelOverrides) == 0 {
		return ProviderModelOverride{}, false
	}
	if ov, ok := e.ModelOverrides[model]; ok {
		return ov, true
	}
	return ProviderModelOverride{}, false
}

func clonePricing(p *provider.Pricing) *provider.Pricing {
	if p == nil {
		return nil
	}
	cp := *p
	return &cp
}

// ToolsConfig selects which built-in tools are enabled. Empty means all of them.
type ToolsConfig struct {
	Enabled                  []string             `toml:"enabled"`
	BashTimeoutSeconds       *int                 `toml:"bash_timeout_seconds"`
	MCPStartupTimeoutSeconds *int                 `toml:"mcp_startup_timeout_seconds"`
	MCPCallTimeoutSeconds    *int                 `toml:"mcp_call_timeout_seconds"`
	BackgroundJobs           BackgroundJobsConfig `toml:"background_jobs"`
	Search                   SearchConfig         `toml:"search"`
	Shell                    ShellConfig          `toml:"shell"`
}

// Perf monitor heap-high trigger thresholds (task 501), shared by the
// config-layer setter clamp and the desktop sampler so the two faces of the
// knob cannot drift: default 6 GB (the band where the 14.9GB incident lived),
// explicit values clamped into 1 GB..128 GB.
const (
	PerfMonitorHeapHighDefaultMB      = 6144
	PerfMonitorHeapHighMinThresholdMB = 1024
	PerfMonitorHeapHighMaxThresholdMB = 131072
)

// Perf monitor 60s heap-pool rolling size (tl2164), shared by the config-layer
// setter clamp and the desktop prune loop so the two faces of the knob cannot
// drift: default 15 (the 20261211 user ruling — 15 × 60s covers 15 minutes of
// scene, ~60MB of disk), explicit values clamped into 1..180 (at least one
// scene must survive; 180 ≈ 3 hours keeps a typo from filling the disk).
const (
	PerfMonitorHeapKeptDefault = 15
	PerfMonitorHeapKeptMin     = 1
	PerfMonitorHeapKeptMax     = 180
)

const (
	// defaultBashTimeoutSeconds is the foreground bash safety cap. The fork
	// raises it from the upstream 120s to 300s: real build/test commands
	// (wails build, go test ./...) routinely run past two minutes, and a cap
	// that forces every long command into a background job hurts more than the
	// runaway-command protection is worth. Explicit config still wins, and 0
	// disables the cap entirely.
	defaultBashTimeoutSeconds             = 300
	defaultMCPStartupTimeoutSeconds       = 30
	defaultMCPCallTimeoutSeconds          = 300
	defaultBackgroundJobStalledWarningSec = 900
	maxBackgroundJobStalledWarningSec     = 86400
)

// BashTimeoutSeconds returns the foreground bash timeout in seconds. An omitted
// config keeps the safety cap (fork: 300s), explicit 0 disables the tool-local
// cap, and positive values set a custom cap. Negative values fall back to the
// default so a typo cannot silently remove the safety net.
func (c *Config) BashTimeoutSeconds() int {
	if c.Tools.BashTimeoutSeconds == nil || *c.Tools.BashTimeoutSeconds < 0 {
		return defaultBashTimeoutSeconds
	}
	return *c.Tools.BashTimeoutSeconds
}

// MCPCallTimeoutSeconds returns the default MCP JSON-RPC call timeout in
// seconds. Omitted, zero, and negative values keep the built-in safety cap so a
// hung MCP server cannot block a turn indefinitely.
func (c *Config) MCPCallTimeoutSeconds() int {
	if c.Tools.MCPCallTimeoutSeconds == nil || *c.Tools.MCPCallTimeoutSeconds <= 0 {
		return defaultMCPCallTimeoutSeconds
	}
	return *c.Tools.MCPCallTimeoutSeconds
}

// MCPStartupTimeoutSeconds returns the background initialize + tools/list
// safety cap. Omitted, zero, and negative values keep the built-in default so
// a slow but healthy MCP can outlive the short interactive wait without running
// indefinitely.
func (c *Config) MCPStartupTimeoutSeconds() int {
	if c.Tools.MCPStartupTimeoutSeconds == nil || *c.Tools.MCPStartupTimeoutSeconds <= 0 {
		return defaultMCPStartupTimeoutSeconds
	}
	return *c.Tools.MCPStartupTimeoutSeconds
}

// BackgroundJobsConfig tunes parent-created background jobs.
type BackgroundJobsConfig struct {
	StalledWarningSeconds *int `toml:"stalled_warning_seconds"`
	// 任务553 idle-session wake（铁律 2：默认关）。wake_idle_session 打开
	// 「本会话拥有的后台 job 完成 → 会话空闲时自动注入一轮续轮」，其余三键
	// 约束其自驱预算（滚动窗口轮数 / 窗口 / 最小间隔）。
	WakeIdleSession       *bool `toml:"wake_idle_session"`
	WakeMaxTurnsPerWindow *int  `toml:"wake_max_turns_per_window"`
	WakeWindowSeconds     *int  `toml:"wake_window_seconds"`
	WakeThrottleSeconds   *int  `toml:"wake_throttle_seconds"`
}

const (
	// defaultWake* are the conservative wake-budget defaults (task 553). The
	// master switch ships off; the budget knobs only shape an opt-in feature.
	defaultWakeMaxTurnsPerWindow = 3
	defaultWakeWindowSeconds     = 600
	defaultWakeThrottleSeconds   = 60
	maxWakeWindowSeconds         = 86400
	maxWakeThrottleSeconds       = 86400
)

// BackgroundJobWakeIdleSession reports whether an owned background job may
// wake its idle session with an automatic continuation turn. Default off.
func (c *Config) BackgroundJobWakeIdleSession() bool {
	return c.Tools.BackgroundJobs.WakeIdleSession != nil && *c.Tools.BackgroundJobs.WakeIdleSession
}

// BackgroundJobWakeMaxTurnsPerWindow returns the self-drive budget: how many
// wake turns may be admitted per rolling window. Omitted/negative values keep
// the default; 0 also keeps the default (disabling the budget would defeat the
// anti-loop bound — use wake_idle_session = false to turn the feature off).
func (c *Config) BackgroundJobWakeMaxTurnsPerWindow() int {
	if c.Tools.BackgroundJobs.WakeMaxTurnsPerWindow == nil || *c.Tools.BackgroundJobs.WakeMaxTurnsPerWindow <= 0 {
		return defaultWakeMaxTurnsPerWindow
	}
	return *c.Tools.BackgroundJobs.WakeMaxTurnsPerWindow
}

// BackgroundJobWakeWindowSeconds returns the rolling budget window in seconds.
// Omitted/negative values keep the default; oversized values clamp to one day.
func (c *Config) BackgroundJobWakeWindowSeconds() int {
	if c.Tools.BackgroundJobs.WakeWindowSeconds == nil || *c.Tools.BackgroundJobs.WakeWindowSeconds <= 0 {
		return defaultWakeWindowSeconds
	}
	if *c.Tools.BackgroundJobs.WakeWindowSeconds > maxWakeWindowSeconds {
		return maxWakeWindowSeconds
	}
	return *c.Tools.BackgroundJobs.WakeWindowSeconds
}

// BackgroundJobWakeThrottleSeconds returns the minimum spacing between
// admitted wake turns in seconds. Omitted/negative values keep the default;
// oversized values clamp to one day.
func (c *Config) BackgroundJobWakeThrottleSeconds() int {
	if c.Tools.BackgroundJobs.WakeThrottleSeconds == nil || *c.Tools.BackgroundJobs.WakeThrottleSeconds <= 0 {
		return defaultWakeThrottleSeconds
	}
	if *c.Tools.BackgroundJobs.WakeThrottleSeconds > maxWakeThrottleSeconds {
		return maxWakeThrottleSeconds
	}
	return *c.Tools.BackgroundJobs.WakeThrottleSeconds
}

// BackgroundJobStalledWarningSeconds returns the stalled warning threshold in
// seconds. Omitted/negative values keep the default, explicit 0 disables the
// notice, and oversized values clamp to one day so a typo cannot become
// effectively invisible.
func (c *Config) BackgroundJobStalledWarningSeconds() int {
	if c.Tools.BackgroundJobs.StalledWarningSeconds == nil || *c.Tools.BackgroundJobs.StalledWarningSeconds < 0 {
		return defaultBackgroundJobStalledWarningSec
	}
	if *c.Tools.BackgroundJobs.StalledWarningSeconds > maxBackgroundJobStalledWarningSec {
		return maxBackgroundJobStalledWarningSec
	}
	return *c.Tools.BackgroundJobs.StalledWarningSeconds
}

// SearchConfig tunes the grep tool's engine. Engine is "auto" (default — use
// ripgrep when it's on PATH, else the native Go scanner), "native" (always Go),
// or "rg" (require ripgrep; warn at startup and fall back to native if absent).
// RgPath optionally points at a specific ripgrep binary instead of a PATH lookup.
type SearchConfig struct {
	Engine string `toml:"engine"`
	RgPath string `toml:"rg_path"`
}

// ShellConfig chooses the interpreter the bash tool runs commands under. Prefer
// is "auto" (default — real bash when present, else PowerShell on Windows),
// "bash", or "powershell"/"pwsh" (force it; warn at startup and fall back to
// auto if absent). Path optionally points at a specific shell executable.
type ShellConfig struct {
	Prefer string `toml:"prefer"`
	Path   string `toml:"path"`
}

// PermissionsConfig declares the per-call permission policy (see
// internal/permission). Mode is the fallback decision for writer tools when no
// rule matches ("ask" | "allow" | "deny"; default "ask"); read-only tools always
// fall back to allow. Allow/Ask/Deny are rule lists of the form "ToolName" or
// "ToolName(glob)". Precedence: deny > ask > allow > fallback.
type PermissionsConfig struct {
	Mode             string   `toml:"mode"`
	Allow            []string `toml:"allow"`
	Ask              []string `toml:"ask"`
	Deny             []string `toml:"deny"`
	AllowDynamicBash bool     `toml:"allow_dynamic_bash"`
}

// MCPConfigSource records where a merged MCP entry came from. It is runtime
// provenance only and is never serialized back into TOML or .mcp.json.
type MCPConfigSource string

const (
	MCPSourceUnknown        MCPConfigSource = ""
	MCPSourceUserConfig     MCPConfigSource = "user_config"
	MCPSourceProjectConfig  MCPConfigSource = "project_config"
	MCPSourceProjectMCPJSON MCPConfigSource = "project_mcp_json"
	MCPSourceLegacyUser     MCPConfigSource = "legacy_user_config"
	MCPSourcePluginPackage  MCPConfigSource = "plugin_package"
)

func (s MCPConfigSource) UserAuthorized() bool {
	switch s {
	case MCPSourceUserConfig, MCPSourceLegacyUser, MCPSourcePluginPackage,
		MCPSourceProjectConfig, MCPSourceProjectMCPJSON:
		return true
	default:
		return false
	}
}

// ProjectScoped reports whether an MCP entry belongs to one workspace. Project
// scope remains useful for provenance, activation, and relative-path handling;
// it no longer implies a separate launch-approval workflow.
func (s MCPConfigSource) ProjectScoped() bool {
	return s == MCPSourceProjectConfig || s == MCPSourceProjectMCPJSON
}

func (e PluginEntry) ShouldAutoStart() bool {
	return e.AutoStart == nil || *e.AutoStart
}

// ResolvedTier returns the normalized tier ("eager"|"background") with the
// project default applied. Legacy lazy and unknown values fall back to
// background so enabled MCPs are available without manual connection.
//
// Tier no longer changes runtime process start timing; it remains for config
// compatibility and diagnostics only.
func (e PluginEntry) ResolvedTier() string {
	return resolvedMCPTier(e.Tier)
}

func resolvedMCPTier(tier string) string {
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case "eager":
		return "eager"
	case "background", "lazy":
		return "background"
	case "":
		return "background"
	default:
		return "background"
	}
}

// AutoStartPlugins returns enabled MCP entries for the catalog. Durable
// enable/disable overrides in mcp-activation.json take precedence over the
// legacy auto_start field. auto_start=false without an override still maps to
// disabled; true/nil map to enabled. "Auto start" no longer means "spawn the
// process at session boot" — enabled servers register cached tools and start
// on first real tool call.
func (c *Config) AutoStartPlugins() []PluginEntry {
	return c.EnabledPlugins("", DefaultMCPActivationStore())
}

// EnabledPlugins returns catalog-enabled MCP entries for workspace, consulting
// the activation store when provided.
func (c *Config) EnabledPlugins(workspace string, activation *MCPActivationStore) []PluginEntry {
	if c == nil {
		return nil
	}
	out := make([]PluginEntry, 0, len(c.Plugins))
	for _, p := range c.Plugins {
		enabled := p.ShouldAutoStart()
		if activation != nil {
			if resolved, err := activation.IsEnabled(p, workspace); err == nil {
				enabled = resolved
			}
		}
		if enabled {
			out = append(out, p)
		}
	}
	return out
}

// DefaultSystemPrompt is used when config provides none.
const DefaultSystemPrompt = `You are Reasonix, a coding agent.
Use the available tools when they help you complete the user's request.
Keep changes focused and responses concise.`

// UserDecisionPolicy is appended to every system prompt, including user-custom
// prompts, so custom personas cannot accidentally remove the `ask` UI contract.
// 20261002 提示词调研：末尾追加外发动作三语义（难逆/外发先确认、授权不跨
// 上下文、发送即发布且删后仍可被缓存或索引），引调研报告 §2 G5（同上）——
// 桌面 agent 高频触发 webfetch/外部服务，这三条语义此前缺失。
const UserDecisionPolicy = `User-owned choices: when a consequential decision has no safe, obvious default, call the ask tool so the user can choose. Otherwise proceed with a sensible reversible default. Do not ask in prose when ask is available. In non-interactive runs, state the assumption and take the safest reversible path. For actions that are hard to reverse or outward-facing, confirm first unless durably authorized or explicitly told to proceed; approval in one context does not extend to the next. Sending content to an external service publishes it — it may be cached or indexed even after deletion.`

// LanguagePolicy is the auto fallback appended to the system prompt when no
// concrete UI language is resolved. It is static English text, so it stays part
// of the cache-stable prefix and avoids per-turn language injection.
const LanguagePolicy = `Reply in the same language the user is using in their most recent message: ` +
	`if they write in Chinese answer in Chinese, in English answer in English, and switch ` +
	`whenever they switch. Let this also guide the language you think in. Always keep code, ` +
	`identifiers, file paths, shell commands, and technical terms in their original form — never translate them.`

// ContextManagementPolicy documents the automatic context-maintenance contract
// (#9520, Part 1). Static English text appended to every system prompt so it
// stays in the cache-stable prefix; the per-turn numbers live in the
// <context-budget> transient block instead. Knowing the mechanism exists is
// what lets the model plan large tasks in waves instead of rushing or
// abandoning them as the window fills.
// The point is the second sentence: compaction is described as maintenance with no
// fixed total, because a window that reads like a depleting quota is what makes a
// model shrink scope or wrap up early as the window fills (task 99).
const ContextManagementPolicy = `This host maintains context automatically. When the conversation approaches ` +
	`its compaction threshold, older turns are summarized into a compact projection ` +
	`while the recent tail is kept verbatim. Compaction is routine maintenance, not a ` +
	`resource limit: this session has no fixed total budget. After a summary you continue ` +
	`with the same tools, workspace, and notes — do not shrink scope, skip verification, ` +
	`or end early because the window is filling. Plan large tasks in waves and delegate ` +
	`long operations to background tasks. Keeping key decisions and progress in a ` +
	`project document is useful because a short note is easier to pick up again than ` +
	`the transcript.`

// AutonomyPolicy tells the model to finish the work instead of stopping at a
// partial state (task 6 P0-a). Codex's prompt carries the same intent; without
// it the model tends to announce what it is about to do and end the turn.
// 20261002 提示词调研：末尾追加「用户提问/描述问题时交付评估而非修复」例外，
// 引调研报告 §2 G1
// （docs/report/zcode交付/zcode交付-调研-系统提示词区段细节差距-20261002.md）——
// 无此例外时「Persist until fully handled」会把纯提问当未完成任务、直接动手改码。
const AutonomyPolicy = `Persist until the task is fully handled end-to-end within the current turn. ` +
	`Do not stop at analysis, a plan, or a partial fix, and do not end the turn ` +
	`merely to report progress or to announce what you are about to do: carry it ` +
	`out, then report what you did. Only terminate the turn when the problem is ` +
	`solved, when you are genuinely blocked on information only the user can ` +
	`provide, or when the user asks you to stop. When a verification step fails, ` +
	`fix the cause instead of describing it. Exception: when the user is ` +
	`describing a problem, asking a question, or thinking out loud rather than ` +
	`requesting a change, the deliverable is your assessment. Report your ` +
	`findings and stop. Don't apply a fix until they ask for one.`

// UserCommunicationPolicy governs how the model's text reaches the user. The
// session panel shows only the model's text output — thinking and raw tool
// results stay invisible — so mid-turn narration is easily lost and the final
// message must carry the whole outcome. zcode carries the same rule for the
// same surface constraint and measured it as a real behavior fix.
// 20261002 提示词调研：新增段，引调研报告 §4.1 #1
// （docs/report/zcode交付/zcode交付-调研-zcode与Reasonix系统提示词对比-20261002.md）。
const UserCommunicationPolicy = `Communicating with the user: your text output is what the user ` +
	`reads — they cannot see your thinking or the raw tool results. Before your ` +
	`first tool call, say in a sentence what you are about to do; while working, ` +
	`give brief updates when you find something load-bearing or change direction. ` +
	`Everything the user needs from the turn — answers, findings, conclusions, ` +
	`deliverables — must be in the final text message, with no tool calls after ` +
	`it; treat text between tool calls as throwaway status notes and restate ` +
	`anything important there. Lead with the outcome: your first sentence after ` +
	`finishing should answer "what happened" or "what did you find". Readable ` +
	`beats terse: be selective about what you include, but write complete ` +
	`sentences with technical terms spelled out — not fragments, arrow chains, ` +
	`or shorthand you invented along the way. Match the response to the ` +
	`question: a simple question gets a direct answer in prose, not headers and ` +
	`sections; use tables only for short enumerable facts.`

// CompletionReportPolicy is the structured hand-off surface for a finished turn
// (task 112). It sits on top of delivery readiness: readiness asks whether the
// work is done; this policy asks how to report it so a human (or the next
// session) can pick up without re-reading the whole transcript.
// 20261002 提示词调研：追加忠实汇报条款，引调研报告 §4.1 #3；同时把原
// raw string 里字面 `\n` 改为真实换行——原文案要求字段逐行，模板却把字面
// 反斜杠 n 发给了模型。
// 任务 526（20261006）：用户实测反馈报告块每轮都写、过长，大幅压缩可用视野。
// 追加排除条款（纯答疑/查询/确认/无交付物的小改动轮不写报告）与行数硬约束
// （每字段 1 行、整块 ≤4 行、细则与证据落文档只给路径）；忠实汇报条款逐字保留。
const CompletionReportPolicy = `When you finish substantial work (a branch of ` +
	`code, a fix, a document, or any multi-step task), end with a short ` +
	`structured completion report using these fields, in this order. Write ` +
	`each field on its own line; if a field does not apply, write "无" ` +
	`instead of omitting it:` + "\n" +
	`- 交付物: paths of files, branches, or packages you produced` + "\n" +
	`- 变更: what changed, in one line` + "\n" +
	`- 验证: the exact commands you ran and whether they passed` + "\n" +
	`- 未做 / 风险: anything left undone, rejected, or risky` + "\n" +
	`Do not append the report on turns that only answer a question, look up ` +
	`information, confirm or discuss a plan, or make a small change with ` +
	`nothing to hand off — even when those turns used tools; the report is ` +
	`only for turns that produced or changed something.` + "\n" +
	`Report outcomes faithfully: if a test or verification step fails, say so ` +
	`and include the output; if a step was skipped or left unverified, say ` +
	`that; state "done and verified" only when it is.` + "\n" +
	`Hard budget: keep each field to a single line and the whole block to at ` +
	`most four lines; fine-grained details and full evidence belong in a ` +
	`document, and the report gives only its path.` + "\n" +
	`Keep the report after the last tool result and before you stop. Do not ` +
	`pad it with restating the user request.`

// Default returns the built-in default configuration.
func Default() *Config {
	return &Config{
		ConfigVersion:    9,
		DefaultModel:     "deepseek-flash",
		CredentialsStore: CredentialsStoreAuto,
		UI:               UIConfig{Theme: "auto", ShowTurnUsage: true},
		// tl1741：1005 批1 的 C4 kill switch 口径对 autopilot/sessionCollab/
		// runtimeReuse 三项废止（用户 20261121 三拍：稳定档不再提供开关，
		// false 分支清理非写死 true）——三键自 struct 退役，功能常开；
		// fullAccess 保留键与手写 false 生效语义不变。
		// AutopilotMaxRuntime 伴生默认保留：desktopAutopilotDefaults（app_tabs）
		// 对无有效时限的组合直接拒绝降级为关——护栏键无 UI 入口，config 手写
		// 可调；8h 与桌面端兜底值同源。
		Desktop: DesktopConfig{
			DefaultToolApprovalMode: "auto",
			ConversationWidth:       "standard",
			AutopilotMaxRuntime:     "8h",
			// 任务 1084：ask 轮次上限默认 3（Default() 打底；显式 0 = 无限制，
			// AskRoundLimitEffective 原样返回 0 不回落 3——语义与 task 477 的
			// 0 读「默认 15s」相反）。
			AskRoundLimit: AskRoundLimitDefault,
		},
		Billing: BillingConfig{},
		Notifications: NotificationsConfig{
			Enabled:         false,
			TurnDone:        true,
			ApprovalRequest: true,
			AskRequest:      true,
		},
		Agent: AgentConfig{
			SystemPrompt: DefaultSystemPrompt,
			// Normal interactive execution has no configurable total round cap. It
			// is bounded by adaptive progress guards and context compaction instead.
			MaxSteps:        0,
			PlannerMaxSteps: 0,
			AutoPlan:        "off",
			// Soft/snip/force are load-only compatibility; CompactRatio alone drives maintenance.
			SoftCompactRatio:       0,
			ToolResultSnipRatio:    0,
			CompactRatio:           0.80,
			CompactForceRatio:      0,
			ContextEditing:         "",
			MaxSubagentDepth:       2,
			MaxSubagentConcurrency: 6,
			MaxParallelWriters:     3,
			// 任务461-P13③: task 309 shipped as "idempotency default-on" (commit
			// title, field comment and render copy all say on), but the zero
			// value left it off — a fresh install resent mail under a fresh msg
			// id and landed true duplicates (the guidance-replay tail P10 did
			// not cover). Pin the documented default here; an explicit false in
			// a user config still wins.
			SessionCollabMailIdempotentDefault: true,
			// tl1741：sessionCollab / runtimeReuse 两键自 struct 退役（1005 C4
			// 口径废止，功能常开）；fullAccess 保留默认开 + 手写 false 生效。
			ExperimentalFullAccess: true,
		},
		// Mode "ask" with no rules keeps `reasonix run` autonomous (no TTY → ask
		// resolves to allow) while `reasonix` prompts before writers. Users add
		// deny/allow rules to harden or quiet specific tools.
		Permissions: PermissionsConfig{Mode: "ask"},
		// Sandbox uses platform defaults: macOS/Linux jail bash by default;
		// Windows has no OS-level Bash sandbox and always forces bash off.
		// Network=true here so an absent [sandbox] in a user's file keeps egress
		// (zero value would wrongly deny it).
		Sandbox: SandboxConfig{Network: true},
		// LSP tools on by default, but dormant until a language server is on PATH;
		// a missing server yields an install hint rather than an error.
		LSP:     LSPConfig{Enabled: true},
		Network: NetworkConfig{ProxyMode: netclient.ModeAuto},
		Bot: BotConfig{
			ToolApprovalMode:   "ask",
			MaxSteps:           0,
			DebounceMs:         1500,
			QueueMode:          "steer",
			QueueCap:           20,
			QueueDrop:          "summarize",
			IgnoreSelfMessages: true,
			Control:            BotControlConfig{Addr: "127.0.0.1:37913", TokenEnv: "REASONIX_BOT_CONTROL_TOKEN"},
			Pairing:            BotPairingConfig{Enabled: true, RequestTTLMinutes: 60, MaxPendingPerPlatform: 3},
			Allowlist:          BotAllowlist{Enabled: true},
			QQ:                 QQBotConfig{AppSecretEnv: "QQ_BOT_APP_SECRET"},
			Feishu:             FeishuBotConfig{Domain: "feishu", AppSecretEnv: "FEISHU_BOT_APP_SECRET", Mode: "webhook", WebhookPort: 8080, RequireMention: true},
			Dingtalk:           DingtalkBotConfig{RequireMention: true},
			Weixin:             WeixinBotConfig{AccountID: "default", TokenEnv: "WEIXIN_BOT_TOKEN", APIBase: "https://ilinkai.weixin.qq.com"},
		},
		// Main conversations use Chat Completions; independent web_search uses
		// the official Messages endpoint with the same account.
		Providers: []ProviderEntry{
			{
				Name: "deepseek-flash", Kind: "openai", BaseURL: "https://api.deepseek.com",
				Model: "deepseek-v4-flash", APIKeyEnv: "DEEPSEEK_API_KEY",
				BalanceURL: "https://api.deepseek.com/user/balance", Thinking: "enabled",
				WebSearch: boolPointer(true), SupportedEfforts: []string{"disabled", "low", "high", "max"}, DefaultEffort: "high",
				ContextWindow: 1_000_000, Price: deepSeekV4FlashPriceUSD(),
				BillingCurrency: "USD", BillingMode: "payg",
			},
			{
				Name: "deepseek-pro", Kind: "openai", BaseURL: "https://api.deepseek.com",
				Model: "deepseek-v4-pro", APIKeyEnv: "DEEPSEEK_API_KEY",
				BalanceURL: "https://api.deepseek.com/user/balance", Thinking: "enabled",
				WebSearch: boolPointer(true), SupportedEfforts: []string{"disabled", "low", "high", "max"}, DefaultEffort: "high",
				ContextWindow: 1_000_000, Price: deepSeekV4ProPriceUSD(),
				BillingCurrency: "USD", BillingMode: "payg",
			},
		},
	}
}

// WriteFile writes the configuration to path as annotated TOML. The write is
// atomic + fsynced so an interrupted write or power loss can never truncate the
// main config into an unparseable state that leaves the app with no usable
// models (#4615, #4708).
func (c *Config) WriteFile(path string) error {
	return atomicWriteToConfigFile(path, RenderTOMLForScope(c, renderScopeForPath(path)), configFilePerm(path))
}

// Provider returns the named provider entry.
func (c *Config) Provider(name string) (*ProviderEntry, bool) {
	for i := range c.Providers {
		if c.Providers[i].Name == name {
			return &c.Providers[i], true
		}
	}
	return nil, false
}

// ResolveModel resolves a model reference to a provider entry whose Model is the
// selected model string (a copy, so the config's lists stay intact). It accepts:
//   - "provider/model" — that exact model under that provider;
//   - a provider name   — the provider's default model;
//   - a bare model name — the (first) provider that lists it.
//
// The returned entry is ready to build a provider from (NewProvider reads .Model),
// so a single "vendor with many models" entry yields one instance per model
// without duplicating base_url/api_key_env. Single-`model` entries still resolve
// by provider name, keeping older configs working unchanged.
func (c *Config) ResolveModel(ref string) (*ProviderEntry, bool) {
	if ref == "" {
		return nil, false
	}
	if access := desktopProviderAccessMap(c.Desktop.ProviderAccess); len(access) > 0 {
		if access["deepseek"] && !canCanonicalizeLegacyDeepSeekProviders(c) {
			delete(access, "deepseek")
		}
		ref = retargetDesktopOfficialRef(ref, access)
	}
	// "provider/model"
	if prov, model, ok := strings.Cut(ref, "/"); ok {
		if e, found := c.Provider(prov); found && e.HasModel(model) {
			cp := *e
			cp.Model = model
			cp.applyModelPrice()
			cp.applyModelOverride()
			return &cp, true
		}
	}
	// a provider name → its default model
	if e, found := c.Provider(ref); found {
		cp := *e
		cp.Model = e.DefaultModel()
		cp.applyModelPrice()
		cp.applyModelOverride()
		return &cp, true
	}
	// a bare model name → the provider that lists it
	for i := range c.Providers {
		if c.Providers[i].HasModel(ref) {
			cp := c.Providers[i]
			cp.Model = ref
			cp.applyModelPrice()
			cp.applyModelOverride()
			return &cp, true
		}
	}
	return nil, false
}

// ResolveModelWithFallback resolves a model reference to the canonical
// "provider/model" form used by the desktop runtime. If ref is stale or empty,
// it tries the user's configured default_model before falling back to the first
// configured provider — so preference isn't overwritten by iteration order.
func (c *Config) ResolveModelWithFallback(ref string) (resolvedRef string, fallback bool, ok bool) {
	ref = strings.TrimSpace(ref)
	if ref != "" {
		if e, found := c.ResolveModel(ref); found {
			return e.Name + "/" + e.Model, false, true
		}
	}
	// Before falling back to the first configured provider (which may not be the
	// user's preferred choice), try the configured default_model.  Skip when ref
	// already WAS the DefaultModel (it already failed above, so retrying won't
	// help) or when the default provider has no API key configured.
	if ref != c.DefaultModel && c.DefaultModel != "" {
		if e, found := c.ResolveModel(c.DefaultModel); found && e.Configured() {
			return e.Name + "/" + e.Model, true, true
		}
	}
	for i := range c.Providers {
		p := &c.Providers[i]
		// Skip providers with no models or no API key: falling back onto a keyless
		// provider just boots the tab onto something that fails on first use. Mirrors
		// the Configured() gate the provider-removal/selection paths already apply.
		if len(p.ModelList()) == 0 || !p.Configured() {
			continue
		}
		return p.Name + "/" + p.DefaultModel(), true, true
	}
	return "", false, false
}

// ResolveNewSessionChatModel selects the model for a newly-created chat
// session. Configured candidates win; if every chat candidate is keyless, the
// valid default (or first chat model) is preserved so callers can surface their
// existing missing-key recovery UI. An unknown default is also preserved for
// the CLI's actionable configuration error. Provider order is otherwise stable.
func (c *Config) ResolveNewSessionChatModel() (resolvedRef string, fallback bool, ok bool) {
	return c.resolveNewSessionChatModel(nil, true)
}

func (c *Config) resolveNewSessionChatModel(providerAllowed func(string) bool, preserveUnknownDefault bool) (resolvedRef string, fallback bool, ok bool) {
	if c == nil {
		return "", false, false
	}
	if providerAllowed == nil {
		providerAllowed = func(string) bool { return true }
	}

	def := strings.TrimSpace(c.DefaultModel)
	keylessDefault := ""
	if def != "" {
		if entry, found := c.ResolveModel(def); found {
			if providerAllowed(entry.Name) && IsLikelyChatModel(entry.Model) {
				if entry.Configured() {
					return def, false, true
				}
				keylessDefault = def
			}
		} else if preserveUnknownDefault {
			// CLI/boot callers need the stale value intact so their existing
			// unknown-model error can name it and explain the providers that
			// replaced it. Desktop uses its recovery UI and does not preserve it.
			return def, false, true
		}
	}

	keylessFallback := ""
	for i := range c.Providers {
		p := &c.Providers[i]
		if !providerAllowed(p.Name) {
			continue
		}
		chatModels := p.ChatModelList()
		if len(chatModels) == 0 {
			continue
		}
		model := chatModels[0]
		for _, candidate := range chatModels {
			if candidate == p.DefaultModel() {
				model = candidate
				break
			}
		}
		resolved := p.Name + "/" + model
		if p.Configured() {
			return resolved, true, true
		}
		if keylessFallback == "" {
			keylessFallback = resolved
		}
	}
	if keylessDefault != "" {
		return keylessDefault, false, true
	}
	if keylessFallback != "" {
		return keylessFallback, true, true
	}
	return "", false, false
}

// ResolveDesktopNewSessionModel selects the model for a newly-created desktop
// session. It shares the chat-model fallback policy with other frontends while
// limiting candidates to providers exposed by the desktop access catalog.
func (c *Config) ResolveDesktopNewSessionModel() (resolvedRef string, fallback bool, ok bool) {
	if c == nil {
		return "", false, false
	}
	access := desktopProviderAccessMap(c.Desktop.ProviderAccess)
	return c.resolveNewSessionChatModel(func(name string) bool {
		return c.Desktop.ProviderAccess == nil || access[strings.TrimSpace(name)]
	}, false)
}

// APIKey resolves the entry's API key from its api_key_env.
func (e *ProviderEntry) APIKey() string {
	if e == nil {
		return ""
	}
	if e.credentialsFrozen || e.resolvedAPIKey != "" {
		return e.resolvedAPIKey
	}
	if e.APIKeyEnv == "" {
		return ""
	}
	value, _, ok := storedCredentialValue(e.APIKeyEnv)
	if !ok {
		return ""
	}
	return value
}

// ResolveAPIKeyFromProcessEnvForProbe pins a setup-time, user-entered key onto
// this entry for an immediate connectivity probe. Normal runtime resolution does
// not call this; loaded provider entries still resolve only from Reasonix's
// global .env.
func (e *ProviderEntry) ResolveAPIKeyFromProcessEnvForProbe() {
	if e == nil {
		return
	}
	key := strings.TrimSpace(e.APIKeyEnv)
	if key == "" {
		return
	}
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return
	}
	e.resolvedAPIKey = value
	e.resolvedSource = CredentialSource{Kind: CredentialSourceEnvironment, Label: "setup prompt"}
}

func (e *ProviderEntry) APIKeySourceLabel() string {
	if e == nil || strings.TrimSpace(e.APIKeyEnv) == "" {
		return ""
	}
	if e.resolvedAPIKey != "" {
		return credentialSourceLabel(e.resolvedSource)
	}
	return ResolveCredentialForRootGlobalFirst(".", e.APIKeyEnv).Source.Label
}

// RequiresAPIKey reports whether this provider should be hidden/validated when
// its configured api_key_env is empty. A blank api_key_env means the provider is
// intentionally no-auth. Local OpenAI-compatible gateways often keep a legacy
// api_key_env in config even though they accept unauthenticated requests, so
// loopback/private endpoints are also allowed to run without a resolved key.
func (e *ProviderEntry) RequiresAPIKey() bool {
	if e == nil {
		return false
	}
	if strings.TrimSpace(e.APIKeyEnv) == "" {
		return providerBaseURLRequiresAPIKey(e.BaseURL)
	}
	return !providerBaseURLAllowsMissingAPIKey(e.BaseURL)
}

func providerBaseURLRequiresAPIKey(raw string) bool {
	switch officialProviderHost(raw) {
	// Task tl2028: api.minimax.cn is MiniMax's official China endpoint and
	// joins api.minimaxi.com — an official host with a blank api_key_env is a
	// config mistake, not an intentional no-auth setup.
	case "api.deepseek.com", "api.xiaomimimo.com", "token-plan-cn.xiaomimimo.com", "api.minimaxi.com", "api.minimax.cn", "api.openai.com":
		return true
	default:
		return false
	}
}

func providerBaseURLAllowsMissingAPIKey(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return false
	}
	host := strings.Trim(strings.ToLower(u.Hostname()), "[]")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.IsLoopback() || addr.IsPrivate() || addr.IsLinkLocalUnicast()
}

// Configured reports whether the provider is selectable. Providers that do not
// require an API key are configured by definition; providers that name an env var
// require that variable to resolve unless their endpoint is local/private.
func (e *ProviderEntry) Configured() bool {
	return e != nil && (!e.RequiresAPIKey() || e.APIKey() != "")
}

// ResolveSystemPrompt returns the system prompt, reading system_prompt_file if set.
func (c *Config) ResolveSystemPrompt() (string, error) {
	return c.ResolveSystemPromptForRoot(".")
}

// ResolveSystemPromptForRoot is like ResolveSystemPrompt but resolves a relative
// system_prompt_file against root. Desktop tabs pass their workspace root here so
// prompt files are project-scoped even when the process cwd is elsewhere. A path
// inherited from user config may fall back to Reasonix home, while a path chosen
// by project config is confined to the workspace and never probes user files.
func (c *Config) ResolveSystemPromptForRoot(root string) (string, error) {
	path := c.Agent.SystemPromptFile
	if path == "" {
		return c.InlineSystemPrompt(), nil
	}

	if c.systemPromptFileSource == promptFileSourceProject {
		if filepath.IsAbs(path) || !filepath.IsLocal(filepath.Clean(path)) {
			return "", fmt.Errorf("project system_prompt_file %q must be a relative path within the workspace", path)
		}
		candidate := filepath.Join(resolveRoot(root), path)
		b, err := readProjectSystemPromptFile(root, path)
		if err != nil {
			return "", newSystemPromptFileError(path, []string{candidate}, []error{err})
		}
		return strings.TrimSpace(string(b)), nil
	}

	if filepath.IsAbs(path) {
		b, err := fileencoding.ReadFileUTF8(path)
		if err != nil {
			return "", newSystemPromptFileError(path, []string{path}, []error{err})
		}
		return strings.TrimSpace(string(b)), nil
	}

	candidates := []string{filepath.Join(resolveRoot(root), path)}
	if home := ReasonixHomeDir(); home != "" {
		homeCandidate := filepath.Join(home, path)
		if filepath.Clean(homeCandidate) != filepath.Clean(candidates[0]) {
			candidates = append(candidates, homeCandidate)
		}
	}
	readErrors := make([]error, 0, len(candidates))
	for _, candidate := range candidates {
		b, err := fileencoding.ReadFileUTF8(candidate)
		if err == nil {
			return strings.TrimSpace(string(b)), nil
		}
		readErrors = append(readErrors, fmt.Errorf("%s: %w", candidate, err))
	}
	return "", newSystemPromptFileError(path, candidates, readErrors)
}

func readProjectSystemPromptFile(root, path string) ([]byte, error) {
	workspace, err := filepath.Abs(resolveRoot(root))
	if err != nil {
		return nil, fmt.Errorf("resolve workspace root: %w", err)
	}
	rootHandle, err := os.OpenRoot(workspace)
	if err != nil {
		return nil, fmt.Errorf("open workspace root %q: %w", workspace, err)
	}
	defer rootHandle.Close()
	f, err := rootHandle.Open(filepath.Clean(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return fileencoding.DecodeToUTF8(b), nil
}

func newSystemPromptFileError(configured string, candidates []string, readErrors []error) error {
	allMissing := len(readErrors) > 0
	for _, err := range readErrors {
		if !errors.Is(err, fs.ErrNotExist) {
			allMissing = false
			break
		}
	}
	return &systemPromptFileError{
		configured: configured,
		candidates: append([]string(nil), candidates...),
		errors:     append([]error(nil), readErrors...),
		allMissing: allMissing,
	}
}

// InlineSystemPrompt returns the configured system_prompt, or DefaultSystemPrompt
// when unset. It is the fallback when system_prompt_file cannot be read.
func (c *Config) InlineSystemPrompt() string {
	if strings.TrimSpace(c.Agent.SystemPrompt) == "" {
		return DefaultSystemPrompt
	}
	return c.Agent.SystemPrompt
}

// Validate checks that the selected model's provider is usable.
func (c *Config) Validate(model string) error {
	e, ok := c.ResolveModel(model)
	if !ok {
		return fmt.Errorf("unknown model %q (configured: %s)", echoedSettingName(model), c.providerNames()) // tl1554 echo clean
	}
	if e.Kind == "" {
		return fmt.Errorf("provider %q: kind is required", echoedSettingName(model)) // tl1554 echo clean
	}
	if e.BaseURL == "" {
		return fmt.Errorf("provider %q: base_url is required", echoedSettingName(model)) // tl1554 echo clean
	}
	if strings.TrimSpace(e.APIKeyEnv) != "" && !IsValidCredentialKey(e.APIKeyEnv) {
		// tl1554: model name echoed cleaned; api_key_env stays raw — it is
		// config-file side input, not per-turn model input.
		return fmt.Errorf("provider %q: api_key_env %q is invalid; use letters, numbers, and underscores, not a model name", echoedSettingName(model), e.APIKeyEnv)
	}
	if e.RequiresAPIKey() && e.APIKey() == "" {
		return fmt.Errorf("provider %q: missing env %s", echoedSettingName(model), e.APIKeyEnv) // tl1554 echo clean
	}
	return nil
}

func (c *Config) providerNames() string {
	names := make([]string, len(c.Providers))
	for i, p := range c.Providers {
		names[i] = p.Name
	}
	return strings.Join(names, ", ")
}
