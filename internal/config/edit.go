package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"reasonix/internal/extension/protocol"
	"reasonix/internal/fileutil"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/mcpdiag"
	"reasonix/internal/netclient"
	"reasonix/internal/permission"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/tool"
)

var validDesktopExternalOpenerID = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

// echoedSettingName renders a model-supplied setting name (model id, theme)
// for %q echo in an error line (tl1554). The config tool is model-invokable,
// so these echoes land in per-turn tool output: the cleaned form is what the
// model reads; a polluted name is never confirmed back. Setting names are a
// name domain — real control bytes and the literal backslash-r escape text
// are stripped via the shared tool.SanitizeNameToken; a name that cleans to
// empty falls back to the raw form for the caller's %q render
// (capabilityQuotedID fallback discipline, tl1553).
func echoedSettingName(name string) string {
	if cleaned, _ := tool.SanitizeNameToken(name); cleaned != "" {
		return cleaned
	}
	return name
}

// edit.go is the programmatic mutation surface a settings UI drives: change the
// default model, add/remove a provider, set the planner, edit permission rules,
// add/remove an MCP server — each validated, then persisted with SaveTo. It is
// separate from the `reasonix setup` wizard (cli) so a GUI can apply one setting at a
// time without replaying the whole interactive flow. Every mutator works on the
// in-memory *Config; nothing writes to disk until SaveTo/Save is called, so a UI
// can stage several changes and commit once. Mutations round-trip through
// RenderTOML → Load (the wizard relies on the same guarantee).

// permission rule list names accepted by the rule mutators.
const (
	listAllow = "allow"
	listAsk   = "ask"
	listDeny  = "deny"

	// CompactRatioMin and CompactRatioMax are the bounds shared by the
	// programmatic config editor and all CLI/Desktop callers.
	CompactRatioMin = 0.30
	CompactRatioMax = 0.85
)

// SetDefaultModel points default_model at an existing model. It accepts both
// forms used by the runtime resolver:
//   - "provider"          — the provider's own default model;
//   - "provider/model"    — that specific model under that provider.
//
// Either is rejected when the target does not exist, so a UI can't strand
// the config on a model that doesn't exist. Plugin-namespaced refs
// (plugin/<plugin>/<provider>/<model>) are the exception: they belong to
// extension sidecars, so the config catalog cannot vouch for them — boot's
// merged resolver gates them at the next launch instead.
func (c *Config) SetDefaultModel(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("set default: empty name")
	}
	if _, ok := c.ResolveModel(name); !ok && protocol.PluginRefOwner(name) == "" {
		return fmt.Errorf("set default: no such model %q (configured: %s)", echoedSettingName(name), c.providerNames()) // tl1554 echo clean
	}
	c.DefaultModel = name
	return nil
}

// SetPlannerModel sets (or, with "", clears) agent.planner_model for two-model
// collaboration. A non-empty name must be a configured provider.
func (c *Config) SetPlannerModel(name string) error {
	if name == "" {
		c.Agent.PlannerModel = ""
		return nil
	}
	if _, ok := c.Provider(name); !ok {
		return fmt.Errorf("set planner: no provider %q (configured: %s)", name, c.providerNames())
	}
	c.Agent.PlannerModel = name
	return nil
}

// SetVisionModel sets (or clears) the optional image-understanding fallback.
// "auto" is resolved by the runtime within the active provider; an explicit
// value must be a configured vision-capable model.
func (c *Config) SetVisionModel(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		c.Agent.VisionModel = ""
		return nil
	}
	if strings.EqualFold(name, "auto") {
		c.Agent.VisionModel = "auto"
		return nil
	}
	entry, ok := c.ResolveModel(name)
	if !ok {
		return fmt.Errorf("set vision model: no such model %q (configured: %s)", echoedSettingName(name), c.providerNames()) // tl1554 echo clean
	}
	if NewModelCapabilityResolver().Resolve(entry).State != CapabilitySupported {
		return fmt.Errorf("set vision model: %q does not support image input", echoedSettingName(name)) // tl1554 echo clean
	}
	if !entry.Configured() {
		return fmt.Errorf("set vision model: provider %q has no key", entry.Name)
	}
	c.Agent.VisionModel = entry.Name + "/" + entry.Model
	return nil
}

// SetAutoPlan is retained for source compatibility with older desktop clients.
// Automatic plan mode is retired: "off" is an idempotent compatibility write,
// while every attempt to enable it is rejected explicitly.
func (c *Config) SetAutoPlan(mode string) error {
	if strings.EqualFold(strings.TrimSpace(mode), "off") {
		c.Agent.AutoPlan = "off"
		c.Agent.AutoPlanClassifier = ""
		return nil
	}
	return fmt.Errorf("automatic plan mode has been retired; use Plan Mode explicitly")
}

// SetDesktopDefaultToolApprovalMode sets the Ask/Auto/YOLO posture used only
// for newly-created desktop sessions.
func (c *Config) SetDesktopDefaultToolApprovalMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ask":
		c.Desktop.DefaultToolApprovalMode = "ask"
	case "auto":
		c.Desktop.DefaultToolApprovalMode = "auto"
	case "yolo", "full", "full-access", "bypass":
		c.Desktop.DefaultToolApprovalMode = "yolo"
	default:
		return fmt.Errorf("default_tool_approval_mode %q: must be ask|auto|yolo", mode)
	}
	return nil
}

// SetUIShortcutLayout selects the CLI keyboard shortcut layout. "classic" keeps
// historical behavior; "desktop" enables the two-axis desktop-style shortcuts.
func (c *Config) SetUIShortcutLayout(layout string) error {
	switch strings.ToLower(strings.TrimSpace(layout)) {
	case "", "classic", "default", "legacy", "off":
		c.UI.ShortcutLayout = "classic"
	case "desktop", "dual", "dual-axis", "dual_axis":
		c.UI.ShortcutLayout = "desktop"
	default:
		return fmt.Errorf("shortcut_layout %q: must be classic|desktop", layout)
	}
	return nil
}

// UpsertProvider adds e, or replaces an existing provider with the same name
// (preserving its position). Required fields (name, kind, base_url, model/models)
// are validated; whether the kind is actually registered and the key resolves is
// checked later by provider.New / Validate, which give actionable errors.
func (c *Config) UpsertProvider(e ProviderEntry) error {
	normalizeProviderEffortFields(&e)
	if err := validateProvider(e); err != nil {
		return err
	}
	for i := range c.Providers {
		if c.Providers[i].Name == e.Name {
			c.Providers[i] = e
			return nil
		}
	}
	c.Providers = append(c.Providers, e)
	return nil
}

// UpsertProviderPreservingRuntime applies persisted provider fields while
// retaining process-only state derived by the latest config load. It is used
// when replaying an optimistic edit log onto fresh state.
func (c *Config) UpsertProviderPreservingRuntime(e ProviderEntry) error {
	if current, ok := c.Provider(e.Name); ok {
		e.persistedOfficialCurrency = current.persistedOfficialCurrency
		if strings.TrimSpace(current.APIKeyEnv) == strings.TrimSpace(e.APIKeyEnv) {
			e.resolvedAPIKey = current.resolvedAPIKey
			e.resolvedSource = current.resolvedSource
			e.visionOverride = current.visionOverride
		}
	}
	return c.UpsertProvider(e)
}

// ProviderEntryConfigSnapshot strips process-only state from a provider copy so
// optimistic edit logs contain only persisted configuration.
func ProviderEntryConfigSnapshot(entry ProviderEntry) ProviderEntry {
	entry.resolvedAPIKey = ""
	entry.resolvedSource = CredentialSource{}
	entry.visionOverride = nil
	entry.persistedOfficialCurrency = ""
	return entry
}

// ProviderEntriesConfigEqual compares persisted provider configuration while
// ignoring credentials and capability state resolved only for the current
// process. Setup uses it for optimistic conflict detection during replay.
func ProviderEntriesConfigEqual(a, b ProviderEntry) bool {
	return reflect.DeepEqual(ProviderEntryConfigSnapshot(a), ProviderEntryConfigSnapshot(b))
}

// SetProviderEffort updates a provider's provider-specific thinking effort knob.
func (c *Config) SetProviderEffort(name, effort string) error {
	for i := range c.Providers {
		if c.Providers[i].Name == name {
			c.Providers[i].Effort = normalizeStoredEffort(effort)
			return nil
		}
	}
	return fmt.Errorf("set provider effort: no provider %q", name)
}

// SetLanguage pins the CLI UI/model language; empty/auto clears the override so runtime detection falls back to REASONIX_LANG / locale.
func (c *Config) SetLanguage(lang string) error {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "", "auto":
		c.Language = ""
	case "en":
		c.Language = "en"
	case "zh":
		c.Language = "zh"
	default:
		return fmt.Errorf("language %q: must be auto|en|zh", lang)
	}
	c.ApplyDeepSeekOfficialDefaultPricing()
	return nil
}

// SetReasoningLanguage pins the preferred language for visible reasoning text.
// Empty/auto follows the conversation language.
func (c *Config) SetReasoningLanguage(lang string) error {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "", "auto", "follow", "conversation", "detect", "default", "model", "model-default", "model_default", "provider":
		c.Agent.ReasoningLanguage = ""
	case "zh", "cn", "chinese", "中文":
		c.Agent.ReasoningLanguage = "zh"
	case "en", "english":
		c.Agent.ReasoningLanguage = "en"
	default:
		return fmt.Errorf("reasoning language %q: must be auto|zh|en", lang)
	}
	return nil
}

// SetDesktopLanguage pins the desktop UI language. It intentionally does not
// modify Config.Language, which is used by the CLI/model-facing runtime.
func (c *Config) SetDesktopLanguage(lang string) error {
	switch strings.ToLower(strings.TrimSpace(lang)) {
	case "", "auto":
		c.Desktop.Language = ""
	case "en":
		c.Desktop.Language = "en"
	case "zh":
		c.Desktop.Language = "zh"
	default:
		return fmt.Errorf("desktop language %q: must be auto|en|zh", lang)
	}
	c.ApplyDeepSeekOfficialDefaultPricing()
	return nil
}

// SetDesktopAppearance sets desktop-only theme preferences. It must not affect
// CLI theme settings or provider-visible request data.
func (c *Config) SetDesktopAppearance(theme, style string) error {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "auto":
		c.Desktop.Theme = "auto"
	case "light":
		c.Desktop.Theme = "light"
	case "", "dark":
		c.Desktop.Theme = "dark"
	default:
		return fmt.Errorf("desktop theme %q: must be auto|dark|light", echoedSettingName(theme)) // tl1554 echo clean
	}
	if strings.TrimSpace(style) == "" {
		c.Desktop.ThemeStyle = ""
		return nil
	}
	normalized := normalizeThemeStyle(style)
	if normalized == "" {
		return fmt.Errorf("desktop theme style %q: must be graphite|aurora|slate|carbon|nocturne|amber", style)
	}
	c.Desktop.ThemeStyle = normalized
	return nil
}

// SetDesktopTerminalTheme sets the integrated terminal colour preference.
// This is desktop-only UI state and never rebuilds or changes model requests.
func (c *Config) SetDesktopTerminalTheme(theme string) error {
	switch strings.ToLower(strings.TrimSpace(theme)) {
	case "", "auto":
		c.Desktop.TerminalTheme = "auto"
	case "dark":
		c.Desktop.TerminalTheme = "dark"
	case "light":
		c.Desktop.TerminalTheme = "light"
	default:
		return fmt.Errorf("desktop terminal theme %q: must be auto|dark|light", echoedSettingName(theme)) // tl1554 echo clean
	}
	return nil
}

// SetDesktopLayoutStyle sets the desktop layout style. UI-only; it must not
// affect CLI output or provider-visible request data. The creation layout is
// retired (tl1450) and is no longer writable; reads of a legacy raw value map
// to workbench (normalizeDesktopLayoutStyle, one-version compat).
func (c *Config) SetDesktopLayoutStyle(style string) error {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "classic":
		c.Desktop.LayoutStyle = "classic"
	case "", "workbench", "workspace":
		c.Desktop.LayoutStyle = "workbench"
	default:
		return fmt.Errorf("desktop layout style %q: must be classic|workbench", style)
	}
	return nil
}

// SetDesktopExternalOpener stores the stable id selected by the desktop Open
// control. Availability is deliberately checked by the native desktop shell,
// because config is shared across operating systems and installations.
func (c *Config) SetDesktopExternalOpener(id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		c.Desktop.ExternalOpener = ""
		return nil
	}
	if !validDesktopExternalOpenerID.MatchString(id) {
		return fmt.Errorf("external opener %q: invalid id", id)
	}
	c.Desktop.ExternalOpener = id
	return nil
}

// SetDesktopCloseBehavior sets the desktop close-window preference. It is
// intentionally UI-only and must not affect model prompts or provider-visible
// request data.
func (c *Config) SetDesktopCloseBehavior(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "quit", "exit":
		c.Desktop.CloseBehavior = "quit"
	case "", "background", "hide":
		c.Desktop.CloseBehavior = "background"
	default:
		return fmt.Errorf("close behavior %q: must be quit|background", mode)
	}
	return nil
}

// SetDesktopDisplayMode sets the transcript display mode. UI-only.
func (c *Config) SetDesktopDisplayMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "compact", "minimal":
		c.Desktop.DisplayMode = "compact"
	case "", "standard":
		c.Desktop.DisplayMode = "standard"
	default:
		return fmt.Errorf("display mode %q: must be standard|compact", mode)
	}
	return nil
}

// SetDesktopStatusBarStyle sets the desktop status bar metric label style.
// UI-only; it must not affect CLI output or provider-visible request data.
func (c *Config) SetDesktopStatusBarStyle(style string) error {
	switch strings.ToLower(strings.TrimSpace(style)) {
	case "icon", "icons":
		c.Desktop.StatusBarStyle = "icon"
	case "", "text", "label", "labels":
		c.Desktop.StatusBarStyle = "text"
	default:
		return fmt.Errorf("status bar style %q: must be icon|text", style)
	}
	c.Desktop.StatusBarStyleInitialized = true
	return nil
}

// SetDesktopStatusBarItems sets the ordered visible desktop status bar items.
// UI-only; it must not affect CLI output or provider-visible request data.
func (c *Config) SetDesktopStatusBarItems(items []string) error {
	out := make([]string, 0, len(items))
	seen := map[string]bool{}
	for _, raw := range items {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		if !knownDesktopStatusBarItems[id] {
			return fmt.Errorf("status bar item %q: unknown item", id)
		}
		out = append(out, id)
		seen[id] = true
	}
	if len(out) == 0 {
		out = DefaultDesktopStatusBarItems()
	}
	c.Desktop.StatusBarItems = out
	return nil
}

// SetDesktopCheckUpdates sets whether the desktop app checks for updates on
// startup. Manual checks remain available in Settings regardless of this value.
func (c *Config) SetDesktopCheckUpdates(enabled bool) error {
	c.Desktop.CheckUpdates = &enabled
	return nil
}

// SetDesktopBeaconTelemetry sets whether the desktop sends the fork's own
// anonymous install beacon (tl1998). The change takes effect on the next
// beacon scheduling check; the beacon fires asynchronously after startup, so
// a switch flipped during the jitter window is re-checked before sending
// (fail-closed double check).
func (c *Config) SetDesktopBeaconTelemetry(enabled bool) error {
	c.Desktop.BeaconTelemetry = &enabled
	return nil
}

// SetDesktopUpdateChannel is retained for pre-single-channel Wails clients.
// Clearing the legacy field keeps the next canonical write channel-free.
func (c *Config) SetDesktopUpdateChannel(_ string) error {
	c.Desktop.UpdateChannel = ""
	return nil
}

// SetCLIUpdateChannel is retained for older CLI scripts. Every recognized
// historical value migrates to the official channel and is omitted on save.
func (c *Config) SetCLIUpdateChannel(channel string) error {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "", "stable", "preview", "canary", "beta", "next":
		c.CLI.UpdateChannel = ""
	default:
		return fmt.Errorf("CLI update channel %q is unsupported; Reasonix now uses the official release channel", channel)
	}
	return nil
}

// SetColdResumePrune toggles auto-elision of stale tool results on cold resume.
func (c *Config) SetColdResumePrune(enabled bool) error {
	c.Agent.ColdResumePrune = &enabled
	return nil
}

// SetCompactRatio updates the sole user-controlled automatic compaction
// threshold. Allowed range is CompactRatioMin–CompactRatioMax; presets are
// 0.70 / 0.80 / 0.85.
func (c *Config) SetCompactRatio(ratio float64) error {
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < CompactRatioMin || ratio > CompactRatioMax {
		return fmt.Errorf("compact ratio %v: must be between %.2f and %.2f", ratio, CompactRatioMin, CompactRatioMax)
	}
	c.Agent.CompactRatio = ratio
	return nil
}

// SetSessionStorage selects the conversation store mode (task 155): v3_only,
// dual_write_read_v3, dual_write_read_v4 or v4_only. The legacy spellings
// "legacy" and "v4" are accepted and normalized, so an old settings.toml
// migrates onto the four-mode scale the first time it is written. Unknown values
// are refused rather than written: the mode drives which directory a session is
// read from, so a typo must not silently look like a successful switch.
func (c *Config) SetSessionStorage(mode string) error {
	normalized, ok := NormalizeSessionStorageMode(mode)
	if !ok {
		return fmt.Errorf("session storage: %q is not a mode (use %s)",
			mode, strings.Join(SessionStorageModes, ", "))
	}
	c.SessionStorage = normalized
	return nil
}

// SetExperimentalPerfMonitor toggles the host performance monitor (task 184). It is
// opt-in because, although it only observes, it appends to a file for as long as
// it runs. Single-writes the [agent] key (task 473); the [desktop] mirror is
// retired and only cleared here.
func (c *Config) SetExperimentalPerfMonitor(enabled bool) error {
	c.Agent.ExperimentalPerfMonitor = enabled
	c.Desktop.ExperimentalPerfMonitor = false
	return nil
}

// SetPerfMonitorIntervalSeconds sets the sampler interval (task 184). A typo must
// not turn the sampler into a busy loop, so the value is clamped rather than
// accepted as-is.
func (c *Config) SetPerfMonitorIntervalSeconds(seconds int) error {
	if seconds < 1 {
		seconds = 1
	}
	if seconds > 300 {
		seconds = 300
	}
	c.Desktop.PerfMonitorIntervalSeconds = seconds
	c.Agent.PerfMonitorIntervalSeconds = seconds
	return nil
}

// SetPerfMonitorHeapIntervalSeconds sets the perf monitor's heap-profile dump
// interval. 0 means "back to the built-in default (60s)" and is stored as-is;
// any explicit value is clamped into 10..3600 — a hand-edited config must not
// turn the ~0.7MB-per-dump churn into a busy loop, nor stretch the gap past an
// hour. Single-writes Agent: the knob has no settings-view mirror (see the
// config comment), so a Desktop copy would be a value nobody reads.
func (c *Config) SetPerfMonitorHeapIntervalSeconds(seconds int) error {
	if seconds > 0 {
		if seconds < 10 {
			seconds = 10
		}
		if seconds > 3600 {
			seconds = 3600
		}
	}
	c.Agent.PerfMonitorHeapIntervalSeconds = seconds
	return nil
}

// SetExperimentalHeapHighProfile toggles the threshold-triggered heap snapshot
// (task 501). It is opt-in because it writes a profile file whenever the host
// crosses the configured watermark. Single-writes the [agent] key (task 473);
// the [desktop] mirror is retired and only cleared here. Restart-scoped like
// the perf monitor itself: the trigger rides its sampling loop, which is built
// once at boot.
func (c *Config) SetExperimentalHeapHighProfile(enabled bool) error {
	c.Agent.ExperimentalHeapHighProfile = enabled
	c.Desktop.ExperimentalHeapHighProfile = false
	return nil
}

// SetPerfMonitorHeapHighThresholdMB sets the heap-high trigger threshold
// (task 501). 0 means "back to the built-in default (6GB)" and is stored
// as-is; any explicit value is clamped into 1GB..128GB — a hand-edited config
// must not arm a trigger that fires on every sample, nor set a bar no
// realistic working set reaches. Task 528: the settings panel gained a numeric
// input for this knob, so the setter now also maintains the settings-view
// mirror under [desktop]; the monitor itself keeps reading the [agent] copy.
func (c *Config) SetPerfMonitorHeapHighThresholdMB(mb int) error {
	if mb > 0 {
		if mb < PerfMonitorHeapHighMinThresholdMB {
			mb = PerfMonitorHeapHighMinThresholdMB
		}
		if mb > PerfMonitorHeapHighMaxThresholdMB {
			mb = PerfMonitorHeapHighMaxThresholdMB
		}
	}
	c.Desktop.PerfMonitorHeapHighThresholdMB = mb
	c.Agent.PerfMonitorHeapHighThresholdMB = mb
	return nil
}

// SetSessionCollabHopLimit sets the cross-session chain ceiling (task 204). The value is
// clamped rather than trusted: a hand-edited config must not leave an out-of-range
// ceiling on disk, and the settings view writes through here.
func (c *Config) SetSessionCollabHopLimit(limit int) error {
	clamped := sessioncollab.ClampHopLimit(limit)
	c.Desktop.SessionCollabHopLimit = clamped
	c.Agent.SessionCollabHopLimit = clamped
	return nil
}

// SetDetachedIdleReleaseMinutes sets the task-308-O4 idle threshold (minutes).
// Clamped into [0, 10080] (a week) — 0 disables the release loop entirely.
func (c *Config) SetDetachedIdleReleaseMinutes(minutes int) error {
	if minutes < 0 {
		minutes = 0
	}
	if minutes > 10080 {
		minutes = 10080
	}
	c.Desktop.DetachedIdleReleaseMinutes = minutes
	c.Agent.DetachedIdleReleaseMinutes = minutes
	return nil
}

// SetGCPercent sets the tl1286 GC-strategy dial (debug.SetGCPercent). 0
// (default) means "follow the Go default (equivalent to 100)" and leaves the
// runtime untouched at startup, so a GOGC env override keeps working.
// Explicit values are clamped into [0, 1000]: below ~10 the collector would
// run nearly continuously, and above 1000 the dial has no practical meaning
// for a desktop. Lives in [agent] only — no [desktop] mirror (single source
// of truth; the retired go_mem_limit mirror is the counter-example tl1286
// removes).
func (c *Config) SetGCPercent(p int) error {
	if p < 0 {
		p = 0
	}
	if p > 1000 {
		p = 1000
	}
	c.Agent.GCPercent = p
	return nil
}

// SetDesktopAlertLogRetentionDays sets the tl-1097 alert-log retention dial
// (0 = built-in default 7 days; -1 = keep forever; explicit values clamped
// into [1, 90]). Written to [desktop] only — the CLI [agent] config has no
// alert-log writer, so there is no mirror to keep in sync.
func (c *Config) SetDesktopAlertLogRetentionDays(days int) error {
	if days < -1 {
		days = -1
	}
	if days > 90 {
		days = 90
	}
	c.Desktop.DesktopAlertLogRetentionDays = days
	return nil
}

// SetDesktopAlertLogMaxTotalMB sets the tl-1097 alert-log size ceiling in MB
// (0 = built-in default 100MB; -1 = unlimited; explicit values clamped into
// [1, 10240]). Written to [desktop] only (see the retention setter above).
func (c *Config) SetDesktopAlertLogMaxTotalMB(mb int) error {
	if mb < -1 {
		mb = -1
	}
	if mb > 10240 {
		mb = 10240
	}
	c.Desktop.DesktopAlertLogMaxTotalMB = mb
	return nil
}

// SetSessionCollabBackground toggles the task-264 background mode: on,
// pump stand-ups build a detached runtime instead of a visible tab (delivery
// semantics unchanged); off is the byte-for-byte baseline. A regular panel
// setting — unlike the task-224 consumption switch, delivery never stops.
func (c *Config) SetSessionCollabBackground(enabled bool) error {
	c.Agent.SessionCollabBackground = enabled
	return nil
}

// SessionCollabHopLimitLive resolves the ceiling currently in force (task 204): the
// configured value when set, the package default otherwise. Read per call so a settings
// change applies to newly arriving messages without a restart; chains already in flight
// are never migrated.
func SessionCollabHopLimitLive() int {
	cfg, err := Load()
	if err != nil || cfg == nil {
		return sessioncollab.MaxHop
	}
	return sessioncollab.ClampHopLimit(cfg.Agent.SessionCollabHopLimit)
}

// SessionCollabMailIdempotentEnabled reports the task-309 mailbox idempotency
// default from [agent] config: same-content redeliveries dedup onto the
// original mail. Load errors degrade to the ON default.
func SessionCollabMailIdempotentEnabled() bool {
	cfg, err := Load()
	if err != nil || cfg == nil {
		return true
	}
	return cfg.Agent.SessionCollabMailIdempotentDefault
}

// SetExperimentalRestartUpdate toggles the restart-and-update action (task 81). It is
// opt-in because it swaps the running install for a staged one - a path that has no
// verification step, by design, since the update itself comes from a trusted release.
// SetStagingDir sets the fast-switch staging directory override (task 381).
// Empty (after trimming) restores the default <installRoot>/staging. The value
// is stored as given; a missing directory surfaces later as a named error on
// the restart-and-update path instead of failing the save silently.
func (c *Config) SetStagingDir(dir string) error {
	c.Desktop.StagingDir = strings.TrimSpace(dir)
	return nil
}

func (c *Config) SetExperimentalRestartUpdate(enabled bool) error {
	c.Desktop.ExperimentalRestartUpdate = enabled
	return nil
}

// SetExperimentalAutonomousUpdate toggles the agent-facing restart_update tool
// (task 254). It is opt-in because it lets the model swap the running install
// by itself; registration reads the boot snapshot, so a flip applies on restart.
func (c *Config) SetExperimentalAutonomousUpdate(enabled bool) error {
	c.Desktop.ExperimentalAutonomousUpdate = enabled
	return nil
}

// SetUpdateChime toggles the update-complete chime (task 277): when an update
// swaps versions, the new version's first launch plays a short notification
// sound. Opt-in (iron-rule 2); the frontend owns the one-shot gate, so a flip
// applies on the next launch check.
func (c *Config) SetUpdateChime(enabled bool) error {
	c.Desktop.UpdateChime = enabled
	return nil
}

// SetDesktopForkNotice toggles the fork first-launch notice switch (task 670).
// Default on (user ruling 20261009 — pure UI notice, 铁律 2 not applicable).
// Re-enabling also clears the 「下次不提醒」 preference: the lab switch is the
// only UI path back from a stored mute, so ON must mean the notice actually
// comes back on the next version swap.
func (c *Config) SetDesktopForkNotice(enabled bool) error {
	on := enabled
	c.Desktop.ForkNotice = &on
	if enabled {
		c.Desktop.ForkNoticeMuted = false
	}
	return nil
}

// SetDesktopForkNoticeMuted stores the dialog's 「下次不提醒」 answer (task
// 670). A user preference, not an experimental switch: once stored, the
// notice stays down across future version swaps until the lab switch is
// toggled off and back on (SetDesktopForkNotice(true) clears it).
func (c *Config) SetDesktopForkNoticeMuted(muted bool) error {
	c.Desktop.ForkNoticeMuted = muted
	return nil
}

// AcknowledgeForkNoticeVersion records which version tree the fork notice
// last fired for (task 670). Written when the dialog is raised — before the
// user touches anything — so the same version never prompts twice, however
// the dialog was closed (same write-before-show shape as the task-277 chime).
func (c *Config) AcknowledgeForkNoticeVersion(version string) error {
	c.Desktop.ForkNoticeLastVersion = strings.TrimSpace(version)
	return nil
}

// SetUpdateChimeTune picks the update-chime melody (task 512). Only the two
// known values are accepted so a typo cannot silently flip the tune.
func (c *Config) SetUpdateChimeTune(tune string) error {
	switch tune {
	case "nokia", "mario":
		c.Desktop.UpdateChimeTune = tune
		return nil
	default:
		return fmt.Errorf("update_chime_tune must be nokia or mario (got %q)", tune)
	}
}

// UpdateChimeTuneMode returns the normalized chime tune. Empty and unknown
// values read as "nokia": the task-277 behavior before the tune picker existed.
func (c *Config) UpdateChimeTuneMode() string {
	switch c.Desktop.UpdateChimeTune {
	case "mario":
		return "mario"
	default:
		return "nokia"
	}
}

// SetExperimentalFullAccess toggles the full-access (yolo) lab switch
// (task 257). Boot resolves it into the writable-root set and the bash spec,
// so the flip applies on the next restart — the settings pane says so.
func (c *Config) SetExperimentalFullAccess(enabled bool) error {
	c.Agent.ExperimentalFullAccess = enabled
	return nil
}

// SetExperimentalToolOptimizations toggles the 工具优化 family (task 603):
// edit_file/multi_edit accept readBack and file the returned window as read
// evidence. Restart to apply — the boot assembly lights the tool surface.
// Task 915: the stored field is a *bool (nil = key absent = panel default-on
// display, boot off); an explicit click always writes a non-nil value.
// 任务 943：族拆两键后本 setter 只管 readBack 面。
func (c *Config) SetExperimentalToolOptimizations(enabled bool) error {
	c.Agent.ExperimentalToolOptimizations = &enabled
	return nil
}

// SetExperimentalMultiEditInjection toggles the multi_edit injection face
// (task 943 split of the 603/915 family): on, multi_edit joins the
// provider-visible tools. Restart to apply. Same *bool materialization rule
// as the family key — an explicit click always writes a non-nil value, so an
// absent key (which falls back to the family key) becomes an explicit one.
func (c *Config) SetExperimentalMultiEditInjection(enabled bool) error {
	c.Agent.ExperimentalMultiEditInjection = &enabled
	return nil
}

// SetExperimentalCapabilityGroups toggles the capability-group disclosure
// layer (tasks 953/954/955, one shared switch per the 用户拍板 in config.go):
// use_capability group rows + group cards, the session_hub L0 aggregation
// entry, and the standing-directory group attribution. Restart to apply —
// boot resolves the flag into the catalog options, the session_hub
// registration and the provider-surface extras. Off by default (铁律 2): off
// = zero behaviour, the nine collab tools stay direct-mounted byte-for-byte.
func (c *Config) SetExperimentalCapabilityGroups(enabled bool) error {
	c.Agent.ExperimentalCapabilityGroups = enabled
	return nil
}

// SetAutonomousUpdateResume scopes the auto-resume family (task 254). Only the
// three known values are accepted so a typo cannot silently disable resuming.
func (c *Config) SetAutonomousUpdateResume(mode string) error {
	switch mode {
	case "off", "goal_autopilot", "all":
		c.Desktop.AutonomousUpdateResume = mode
		return nil
	default:
		return fmt.Errorf("autonomous_update_resume must be off, goal_autopilot, or all (got %q)", mode)
	}
}

// SetAutopilotProxyScope sets the proxy-approval scope dial (task 388). Only
// the two known values are accepted so a typo cannot silently widen approval.
func (c *Config) SetAutopilotProxyScope(scope string) error {
	switch scope {
	case "related", "all":
		c.Desktop.AutopilotProxyScope = scope
		return nil
	default:
		return fmt.Errorf("autopilot_proxy_scope must be related or all (got %q)", scope)
	}
}

// SetAutopilotProxyManifest sets the natural-language manifest path (task
// 388). Empty clears the override; existence is checked at read time.
func (c *Config) SetAutopilotProxyManifest(path string) error {
	c.Desktop.AutopilotProxyManifest = strings.TrimSpace(path)
	return nil
}

// AutopilotProxyScopeLevel returns the normalized proxy scope: empty and
// unknown values read as "related" (level 1) — the pre-task-388 behavior plus
// the explicit dial, never a silent widening.
func (c *Config) AutopilotProxyScopeLevel() string {
	switch c.Desktop.AutopilotProxyScope {
	case "all":
		return "all"
	default:
		return "related"
	}
}

// AutopilotBatchContextLevel returns the normalized task-394 batch-context
// injection level: "" for off (the default, and the read for a nil config or
// any unrecognized value — a typo must never silently turn injection on),
// "minimal", or "full".
func (c *Config) AutopilotBatchContextLevel() string {
	if c == nil {
		return ""
	}
	switch c.Desktop.ExperimentalAutopilotBatchContext {
	case "minimal", "full":
		return c.Desktop.ExperimentalAutopilotBatchContext
	default:
		return ""
	}
}

// SetExperimentalAutopilotBatchContext sets the task-394 injection level. Only
// the three known values are accepted so a typo cannot silently enable
// injection (or silently widen minimal to full).
func (c *Config) SetExperimentalAutopilotBatchContext(level string) error {
	switch level {
	case "off", "minimal", "full":
		c.Desktop.ExperimentalAutopilotBatchContext = level
		return nil
	default:
		return fmt.Errorf("experimental_autopilot_batch_context must be off, minimal, or full (got %q)", level)
	}
}

// SetAutopilotBatchPlan sets the task-394 batch plan file path. Empty clears
// the override; readability is checked at injection time, not here, so a
// not-yet-created plan file is a valid configuration.
func (c *Config) SetAutopilotBatchPlan(path string) error {
	c.Desktop.AutopilotBatchPlan = strings.TrimSpace(path)
	return nil
}

// AutopilotAskWaitDefaultSeconds is the task-477 ask-timeout sub-option's wait
// when the switch is on but desktop.autopilot_ask_wait_seconds is unset (user
// ruling 2026-10-05: default 15s).
const AutopilotAskWaitDefaultSeconds = 15

// AutopilotAskWaitMinSeconds / AutopilotAskWaitMaxSeconds bound the
// sub-option's wait: 1s keeps the timeout real (0 would disable waiting
// entirely), 3600s is the approved ceiling (an hour covers a
// nearby-human-answering-by-phone run without reopening the indefinite-hang
// shape the sub-option exists to close).
const (
	AutopilotAskWaitMinSeconds = 1
	AutopilotAskWaitMaxSeconds = 3600
)

// AskRoundLimitDefault 是 ask 轮次上限的默认值（任务 1084）。0 = 无限制
// （语义与 AutopilotAskWaitSecondsEffective 里 0 读「默认 15s」相反，不可
// 照抄）；有效配置值为 0 或 2~100；1 非法。
const AskRoundLimitDefault = 3

// SetExperimentalAutopilotAskTimeout toggles the task-477 ask-timeout
// sub-option. The flag alone changes nothing unless the run is autopilot; the
// off state keeps the task-109 B4 terminal stop byte-for-byte.
func (c *Config) SetExperimentalAutopilotAskTimeout(enabled bool) error {
	c.Desktop.ExperimentalAutopilotAskTimeout = enabled
	return nil
}

// SetExperimentalAutopilotAskAutoContinue toggles the task-544 ask
// auto-continue sub-option. The flag alone changes nothing; the off state
// keeps the idle stop after an answered ask byte-for-byte. It is independent
// of the task-477 timeout pair: that pair owns when a timed-out ask counts as
// a refusal, this owns what happens after an answer.
func (c *Config) SetExperimentalAutopilotAskAutoContinue(enabled bool) error {
	c.Desktop.ExperimentalAutopilotAskAutoContinue = enabled
	return nil
}

// SetAutopilotAskWaitSeconds sets the sub-option's wait in seconds. Values
// outside 1..3600 are refused rather than clamped — the settings input allows
// an honest retry, and a silently rewritten number is harder to notice than a
// named rejection.
func (c *Config) SetAutopilotAskWaitSeconds(seconds int) error {
	if seconds < AutopilotAskWaitMinSeconds || seconds > AutopilotAskWaitMaxSeconds {
		return fmt.Errorf("autopilot_ask_wait_seconds must be between %d and %d, got %d", AutopilotAskWaitMinSeconds, AutopilotAskWaitMaxSeconds, seconds)
	}
	c.Desktop.AutopilotAskWaitSeconds = seconds
	return nil
}

// AutopilotAskWaitSecondsEffective returns the sub-option's wait in seconds.
// 0 and negative values read as the default (15s); anything above the ceiling
// clamps down to it so a hand-edited config cannot reopen the hang shape. Only
// meaningful while ExperimentalAutopilotAskTimeout is on.
func (c *Config) AutopilotAskWaitSecondsEffective() int {
	if c == nil || c.Desktop.AutopilotAskWaitSeconds <= 0 {
		return AutopilotAskWaitDefaultSeconds
	}
	if c.Desktop.AutopilotAskWaitSeconds > AutopilotAskWaitMaxSeconds {
		return AutopilotAskWaitMaxSeconds
	}
	return c.Desktop.AutopilotAskWaitSeconds
}

// ── 任务 1084：高风险操作授权清单 + 决策模式二级授权 + ask 轮次上限 ──
//
// 五类授权 setter：勾选 = 授权 = 该类高风险动作可直接执行（输出依据）。
// 默认全不勾 = 出厂五类全要问（保守）。全勾 = 机制失效（用户选择）。
// 高风险五类判定可靠性分级（诚实声明）：对外发送 高/数据迁移删除 高/破坏
// 性变更 中/新技术路线 低/付费额度 低。本机制实质靠模型理解规则判断动作
// 属哪类，不是字符串硬匹配；后两类必然存在漏判误判，漏判兜底是轮次上限
// 与复盘而非宣称零漏判。

// SetAuthorizeOutboundSend 勾选/取消「对外发送」授权（邮件/公开发布/对外
// 消息）。勾选 = 该类高风险动作免 ask 直接执行（输出「依据：你勾选了…」）。
func (c *Config) SetAuthorizeOutboundSend(enabled bool) error {
	c.Desktop.AuthorizeOutboundSend = enabled
	return nil
}

// SetAuthorizeDataMigrationDelete 勾选/取消「数据迁移与删除」授权。
func (c *Config) SetAuthorizeDataMigrationDelete(enabled bool) error {
	c.Desktop.AuthorizeDataMigrationDelete = enabled
	return nil
}

// SetAuthorizeDestructiveChange 勾选/取消「破坏性变更」授权（覆盖未提交/
// 强推）。
func (c *Config) SetAuthorizeDestructiveChange(enabled bool) error {
	c.Desktop.AuthorizeDestructiveChange = enabled
	return nil
}

// SetAuthorizeNewTechRoute 勾选/取消「新技术路线选择」授权。判定可靠性
// 「低」，用户勾选前应知情必然漏判误判。
func (c *Config) SetAuthorizeNewTechRoute(enabled bool) error {
	c.Desktop.AuthorizeNewTechRoute = enabled
	return nil
}

// SetAuthorizePaidQuotaAlloc 勾选/取消「付费额度分配」授权。判定可靠性
// 「低」。
func (c *Config) SetAuthorizePaidQuotaAlloc(enabled bool) error {
	c.Desktop.AuthorizePaidQuotaAlloc = enabled
	return nil
}

// SetExperimentalAskRoundLimit 开关 ask 轮次上限实验功能。开启后 ask 工具
// 在单 turn 内被调用的次数受 AskRoundLimit 限制；高风险确认类 ask 不计入
// 上限；信息补充类 ask 受上限约束，耗尽后返回耗尽提示。
func (c *Config) SetExperimentalAskRoundLimit(enabled bool) error {
	c.Desktop.ExperimentalAskRoundLimit = enabled
	return nil
}

// SetAskRoundLimit 设置 ask 轮次上限数值。⚠️语义陷阱：0 = 「无限制」（不是
// 回落默认 3）；有效值 0 或 2~100；1 非法（具名拒绝不静默改写配置）。
func (c *Config) SetAskRoundLimit(limit int) error {
	if limit != 0 && (limit < 2 || limit > 100) {
		return fmt.Errorf("ask_round_limit must be 0 (unlimited) or 2..100, got %d", limit)
	}
	c.Desktop.AskRoundLimit = limit
	return nil
}

// AskRoundLimitEffective 返回 ask 轮次上限的有效值。0 原样返回 0（无限制，
// 不回落默认 3）；负值按 0 处理。默认（配置未设置时）为 3。
func (c *Config) AskRoundLimitEffective() int {
	if c == nil {
		return AskRoundLimitDefault
	}
	if c.Desktop.AskRoundLimit <= 0 {
		return c.Desktop.AskRoundLimit // 0 原样返回（无限制），不回落
	}
	return c.Desktop.AskRoundLimit
}

// AutonomousUpdateResumeMode returns the normalized resume scope. Empty and
// unknown values read as "goal_autopilot": the pre-task-254 behavior plus the
// autopilot marker chain, never a silent opt-out.
func (c *Config) AutonomousUpdateResumeMode() string {
	switch c.Desktop.AutonomousUpdateResume {
	case "off", "all":
		return c.Desktop.AutonomousUpdateResume
	default:
		return "goal_autopilot"
	}
}

// SetExperimentalSessionMonitor toggles the left-rail session monitor board
// (task 123). It is opt-in because the board is an experimental diagnostics
// surface, not part of the daily transcript UI.
func (c *Config) SetExperimentalSessionMonitor(enabled bool) error {
	c.Desktop.ExperimentalSessionMonitor = enabled
	return nil
}

// SetExperimentalLocalServer toggles the Settings → 本地服务 page (task 130).
// It is opt-in because the serve-pool gateway binds 0.0.0.0 on the LAN.
func (c *Config) SetExperimentalLocalServer(enabled bool) error {
	c.Desktop.ExperimentalLocalServer = enabled
	return nil
}

// SetExperimentalSplitView toggles the tab-bar split view (task 70-1). It is opt-in
// because the split is an experiment: two live panes change how the transcript, the
// composer and the status bar behave, so it stays behind an explicit switch.
func (c *Config) SetExperimentalSplitView(enabled bool) error {
	c.Desktop.ExperimentalSplitView = enabled
	return nil
}

// SetExperimentalCollabGroupView toggles the sidebar group-chat entry (task 677:
// the task-409 group-chat view entered without its lab switch). Pure frontend
// gate: the sidebar reads the flag from the settings snapshot, so a flip is
// visible without a restart.
//
// 任务 856 起此键为 legacy 迁移源（tl1741x 注：承接新键
// SetExperimentalCollabHub 的 setter 已随 tl1741 撤开关退役——两键现均无
// 面板调用方，本 setter 仅为旧绑定保留，decode 继承把存量值搬进新键）。
func (c *Config) SetExperimentalCollabGroupView(enabled bool) error {
	c.Desktop.ExperimentalCollabGroupView = enabled
	return nil
}

// tl1741：SetExperimentalCollabHub 随撤开关退役——协作中心入口常显
// （键自 struct 退役，deprecated 清单承接存量手写键）。

// tl1796 r2：SetExperimentalAutopilotComposer 随撤开关退役——composer 模式条
// autopilot 档恒显（装机实测打回：opt-in 默认关=选项默认缺失），键自 struct
// 退役，deprecated 清单承接存量手写键。

// SetTasklistDBPath sets the tasklist database path override (tl1746 phase 1;
// decision_pattern_file_path family-key precedent). Empty string = the
// built-in default under the global workspace. The value is trimmed; the
// panel resolves it at query time, so a change applies without a restart.
func (c *Config) SetTasklistDBPath(path string) error {
	c.Desktop.TasklistDBPath = strings.TrimSpace(path)
	return nil
}

// SetExperimentalSessionCollabAutoFold folds over-long cross-session messages
// into a summary bar (task 705). Pure display preference: off (default) keeps
// the transcript rendering every cross-session message in full.
func (c *Config) SetExperimentalSessionCollabAutoFold(enabled bool) error {
	c.Desktop.ExperimentalSessionCollabAutoFold = enabled
	return nil
}

// SetExperimentalTrajectoryView toggles the topicbar "transcript | trajectory"
// view switch and the trajectory surface (task 704). Pure frontend gate: the
// shell reads the flag from the settings snapshot, so a flip is visible
// without a restart; with it off the transcript renders exactly as before.
func (c *Config) SetExperimentalTrajectoryView(enabled bool) error {
	c.Desktop.ExperimentalTrajectoryView = enabled
	return nil
}

// SetExperimentalFeedback toggles the agent submit_feedback tool and the desktop
// feedback inbox panel (task 121). Opt-in: feedback is a local product-inbox
// experiment, not part of the default tool surface or settings chrome.
func (c *Config) SetExperimentalFeedback(enabled bool) error {
	c.Desktop.ExperimentalFeedback = enabled
	return nil
}

// SetExperimentalFeedbackNudge toggles the feedback touchpoint dial (task 172):
// one feedback-inbox invitation after a completed turn (T1) plus one short
// guidance note after a mid-turn user steer (T2). Opt-in: every T1 trigger
// costs one extra model round. The parent feedback switch still wins at read
// time (FeedbackNudgeEnabled ANDs both), so flipping this alone never arms the
// nudge while the feature itself is off.
func (c *Config) SetExperimentalFeedbackNudge(enabled bool) error {
	c.Desktop.ExperimentalFeedbackNudge = enabled
	return nil
}

// SetExperimentalTodoSidebar moves the live todo list into the right dock as a
// fifth tab, with the dock tab visibility and wrap behaviour under the same
// switch (task 259). Opt-in: with it off the todo list stays above the composer
// and the dock is untouched. The desktop snapshots the flag at boot, so a
// change needs a restart to be seen.
func (c *Config) SetExperimentalTodoSidebar(enabled bool) error {
	c.Desktop.ExperimentalTodoSidebar = enabled
	return nil
}

// SetExperimentalSubagentPanel toggles the subagent panel package (task 495):
// the "子代理" right-dock tab plus default-collapsed ended subagent cards in
// deep mode. Opt-in: with it off the transcript and dock keep the exact legacy
// behaviour. The desktop snapshots the flag at boot, so a change needs a
// restart to be seen.
func (c *Config) SetExperimentalSubagentPanel(enabled bool) error {
	c.Desktop.ExperimentalSubagentPanel = enabled
	return nil
}

// SetExperimentalSidebarHoverLeft toggles the left-sidebar hover-to-expand
// with the 300ms mis-touch guard and the 15s delayed re-collapse (task 826).
// Opt-in: with it off no hover zone renders and the sidebar keeps the exact
// legacy behaviour. Pure frontend gate: the settings save re-applies the boot
// snapshot, so a change is visible without a restart.
func (c *Config) SetExperimentalSidebarHoverLeft(enabled bool) error {
	c.Desktop.ExperimentalSidebarHoverLeft = enabled
	return nil
}

// SetExperimentalSidebarHoverRight toggles the right-dock hover-to-expand
// (task 826) — the left switch's counterpart, fully independent (separate key,
// separate timers). Opt-in: with it off the dock keeps the exact legacy
// behaviour; pure frontend gate, visible without a restart.
func (c *Config) SetExperimentalSidebarHoverRight(enabled bool) error {
	c.Desktop.ExperimentalSidebarHoverRight = enabled
	return nil
}

// SetExperimentalApprovalSelect toggles the composer conversation-permission
// (tool-approval tier) picker form (任务 940): off (default) keeps the
// segmented ask/auto/yolo(/autopilot) button group, on swaps it for a compact
// dropdown. Opt-in: with it off the composer meta row renders exactly the
// pre-940 button group. Pure frontend gate: the settings save re-applies the
// boot snapshot, so a change is visible without a restart.
func (c *Config) SetExperimentalApprovalSelect(enabled bool) error {
	c.Desktop.ExperimentalApprovalSelect = enabled
	return nil
}

// SetExperimentalTableWrap toggles transcript markdown-table re-flow (任务
// 959 ①): off (default) keeps the max-content width + horizontal scroll of a
// wide table, on wraps cells to the current pane width so a narrowed split
// column re-flows instead of overflowing. Opt-in: with it off the transcript
// table renders exactly the pre-959 layout (铁律 2). Pure frontend gate: the
// settings save re-applies the boot snapshot, so a change is visible without
// a restart.
func (c *Config) SetExperimentalTableWrap(enabled bool) error {
	c.Desktop.ExperimentalTableWrap = enabled
	return nil
}

// SetExperimentalSendTargetSelect toggles the composer split-pane send-target
// picker form (任务 959 ②): off (default) keeps the three-button group (left
// / right / both), on swaps it for a compact dropdown reusing the task-940
// permission picker's form mechanism. Opt-in: with it off the composer meta
// row renders exactly the pre-959 button group (铁律 2). Pure frontend gate:
// the settings save re-applies the boot snapshot, so a change is visible
// without a restart.
func (c *Config) SetExperimentalSendTargetSelect(enabled bool) error {
	c.Desktop.ExperimentalSendTargetSelect = enabled
	return nil
}

// SetExperimentalSmoothScrollFollow toggles smooth streaming scroll follow
// (tl 1165): off (default) keeps every streaming tail write instant — the
// exact pre-1165 `scrollTop = scrollHeight` assignment with no extra
// listeners or animations (铁律 2); on switches tail follow to native smooth
// scrollTo requests behind the DSH ScrollFollow guards (an outstanding smooth
// target finishes before another is issued, a reader gesture cancels the
// animation, reduced motion falls back to instant positioning). Pure frontend
// gate: the settings save re-applies the boot snapshot, so a change is
// visible without a restart.
func (c *Config) SetExperimentalSmoothScrollFollow(enabled bool) error {
	c.Desktop.ExperimentalSmoothScrollFollow = enabled
	return nil
}

// SetExperimentalComposerToolsFold toggles the tl1718 lab switch: the
// composer "⋯ 工具" fold becomes the default state regardless of width, so
// the emoji/screenshot/history/rewrite buttons stay folded into the existing
// overflow menu even on wide windows (same single-icon shape and entry as the
// narrow-width fold; the menu itself is untouched). Pure frontend gate riding
// the boot snapshot — the settings save re-applies it, so a flip shows without
// a restart; off = the width-driven fold byte-for-byte unchanged (铁律 2).
func (c *Config) SetExperimentalComposerToolsFold(enabled bool) error {
	c.Desktop.ExperimentalComposerToolsFold = enabled
	return nil
}

// tl1855：SetExperimentalStartupSplash 随撤开关退役（遮罩恒显，件①）。

// SetExperimentalPromptHistoryPicker gates the composer history-navigation
// safety rework (task 261): clock-icon history picker + narrowed ArrowUp
// trigger. Opt-in: with it off the composer keeps the legacy behaviour. The
// desktop snapshots the flag at boot, so a change needs a restart to be seen.
func (c *Config) SetExperimentalPromptHistoryPicker(enabled bool) error {
	c.Desktop.ExperimentalPromptHistoryPicker = enabled
	return nil
}

// SetExperimentalSessionWall toggles the session graph wall (task 505): the
// command-palette "跳转会话" entry plus the grid wall it opens. Opt-in: with
// it off the palette keeps the exact legacy item list. The desktop snapshots
// the flag at boot, so a change needs a restart to be seen.
func (c *Config) SetExperimentalSessionWall(enabled bool) error {
	c.Desktop.ExperimentalSessionWall = enabled
	return nil
}

// tl1741：SetExperimentalWorkflowPanel / SetExperimentalWorkflowTemplates /
// WorkflowTemplatesLive 随撤开关退役——工作流面板入口与模板视图常显（键自
// struct 退役，deprecated 清单承接存量手写键）。

// SetExperimentalTabCompress toggles the tab-strip adaptive compression (task
// 506): tiered tab-width reduction once more than 8 tabs are open, floor 84px,
// with hover keeping the full annotated title. Opt-in: with it off the strip
// keeps the exact fixed tab widths. Pure frontend gate: the settings save
// re-applies the boot snapshot, so a change is visible without a restart.
func (c *Config) SetExperimentalTabCompress(enabled bool) error {
	c.Desktop.ExperimentalTabCompress = enabled
	return nil
}

// SetExperimentalSubagentDetail toggles the subagent detail view (task 507):
// off keeps the plan-C fallback (row click expands the inline preview plus
// the widen/narrow dock-width affordance), on switches a row click to the
// read-only in-dock detail view with a back button. Opt-in: with it off the
// dock keeps the plan-C interaction. Pure frontend gate: the settings save
// re-applies the boot snapshot, so a change is visible without a restart.
func (c *Config) SetExperimentalSubagentDetail(enabled bool) error {
	c.Desktop.ExperimentalSubagentDetail = enabled
	return nil
}

// SetTabPermissionIndicator stores the tab permission indicator setting
// (task 651): "badge" keeps the plan/goal/auto/yolo text badges, "off" hides
// the per-tab permission indicator, "background" paints a low-opacity (10%)
// per-mode tab background instead of the badges. The ladder autopilot >
// yolo > auto > goal > plan, ask+normal stays untinted, hover keeps the full
// annotated title. Pure frontend gate: the settings save re-applies the boot
// snapshot, so a change is visible without a restart.
func (c *Config) SetTabPermissionIndicator(mode string) error {
	if !TabPermissionIndicatorValid(mode) {
		return fmt.Errorf("tab_permission_indicator: unknown mode %q (want badge | off | background)", mode)
	}
	c.Desktop.TabPermissionIndicator = mode
	return nil
}

// SetExperimentalHeartbeatBackground toggles the heartbeat background mode
// (task 742): scheduled runs open their topic inactive and park the tab into
// the detached-session pool (task 264 semantics) after a successful submit, so
// the tab strip stays clean. Opt-in, default off: with it off every run keeps
// the exact pre-742 visible-tab behaviour. The engine reads the switch at call
// time, so a change applies to the next run without a restart.
func (c *Config) SetExperimentalHeartbeatBackground(enabled bool) error {
	c.Desktop.ExperimentalHeartbeatBackground = enabled
	return nil
}

// SetExperimentalCompactionParallel toggles the parallel chunked-compaction
// fragments (task 265). It ships on (existing behaviour given an off switch);
// off falls back to the upstream serial summarizer.
func (c *Config) SetExperimentalCompactionParallel(enabled bool) error {
	c.Agent.ExperimentalCompactionParallel = &enabled
	return nil
}

// SetExperimentalContextBudget toggles the per-turn context-state line (task
// 265). It ships on; off returns the model to guessing its window. The
// compress tool is a separate surface and is not gated here.
func (c *Config) SetExperimentalContextBudget(enabled bool) error {
	c.Agent.ExperimentalContextBudget = &enabled
	return nil
}

// SetExperimentalResearchBudget toggles the read-only soft-budget extension
// path (task 265). It ships on; off falls back to the plain 10-round nudge.
func (c *Config) SetExperimentalResearchBudget(enabled bool) error {
	c.Agent.ExperimentalResearchBudget = &enabled
	return nil
}

// SetPreapproveManagedPaths stores the task-231 master switch plus its four
// independently checked categories in one write, so a settings save can never
// land half-applied. All five ship false: the zero value keeps every approval
// prompt exactly where it is today (铁律 2 — default-off experimental).
func (c *Config) SetPreapproveManagedPaths(enabled, skills, hooks, sessionStores, bashEscape bool) error {
	c.Agent.ExperimentalPreapproveManagedPaths = enabled
	c.Agent.PreapproveManagedSkills = skills
	c.Agent.PreapproveManagedHooks = hooks
	c.Agent.PreapproveManagedStores = sessionStores
	c.Agent.PreapproveManagedBashEscape = bashEscape
	return nil
}

// SetExperimentalActiveTabResident toggles the task-192 residency policy.
// Ships off: the zero value keeps today's singleSurface-prune behavior.
func (c *Config) SetExperimentalActiveTabResident(enabled bool) error {
	c.Agent.ExperimentalActiveTabResident = enabled
	return nil
}

// SetExperimentalBashHeavyGuard toggles the task-575 heavy-bash write guard
// (task 815: lab entry in the efficiency group's optimistic-parallel card).
// Ships off: the zero value keeps byte-for-byte the pre-575 write behavior —
// heavy bash commands never take the workspace hold under optimistic_write.
func (c *Config) SetExperimentalBashHeavyGuard(enabled bool) error {
	c.Sandbox.ExperimentalBashHeavyGuard = enabled
	return nil
}

// SetExperimentalEditEvidenceRelaxed toggles the task-789 relaxed edit
// evidence gate (task 815 lands the settings-page entry promised for the
// unified registration window). Ships off: the zero value keeps the gate
// byte-identical to the pre-789 baseline.
func (c *Config) SetExperimentalEditEvidenceRelaxed(enabled bool) error {
	c.Agent.ExperimentalEditEvidenceRelaxed = enabled
	return nil
}

// SetExperimentalMultiEditErrorDetail toggles the tl-1218 ① evidence
// error-detail enhancement. Ships off: the zero value keeps every evidence
// block message byte-identical to the pre-1218 baseline. Restart to apply —
// the switch is read once per boot snapshot.
func (c *Config) SetExperimentalMultiEditErrorDetail(enabled bool) error {
	c.Agent.ExperimentalMultiEditErrorDetail = enabled
	return nil
}

// SetExperimentalMultiEditEvidenceNarrow toggles the tl-1218 ② evidence-gate
// narrow mode. Ships off: the zero value keeps the collective block
// byte-identical to the pre-1218 baseline. Restart to apply.
func (c *Config) SetExperimentalMultiEditEvidenceNarrow(enabled bool) error {
	c.Agent.ExperimentalMultiEditEvidenceNarrow = enabled
	return nil
}

// SetExperimentalMultiEditSkipFailed toggles the tl-1218 ③ multi_edit
// skip-failed mode. Ships off: the zero value keeps the atomic
// all-or-nothing semantics verbatim. Restart to apply — the tool surface is
// composed per session.
func (c *Config) SetExperimentalMultiEditSkipFailed(enabled bool) error {
	c.Agent.ExperimentalMultiEditSkipFailed = enabled
	return nil
}

// SetExperimentalQuestionSearch toggles the topic-bar question-search entry
// (task 265). It ships on; off hides the entry and the panel.
func (c *Config) SetExperimentalQuestionSearch(enabled bool) error {
	c.Desktop.ExperimentalQuestionSearch = &enabled
	return nil
}

// SetExperimentalSubagentTps toggles the sub-agent tok/s readouts (task 265).
// It ships on; off hides the readouts only.
func (c *Config) SetExperimentalSubagentTps(enabled bool) error {
	c.Desktop.ExperimentalSubagentTps = &enabled
	return nil
}

// SetExperimentalCompletionSummary toggles the desktop per-turn result notice
// (task 265). It ships on; off silences the notice only.
func (c *Config) SetExperimentalCompletionSummary(enabled bool) error {
	c.Desktop.ExperimentalCompletionSummary = &enabled
	return nil
}

// SetExperimentalQuickCommands toggles the whole quick-commands surface (task
// 262). It ships off (new-capability rule); off hides every entry point.
func (c *Config) SetExperimentalQuickCommands(enabled bool) error {
	c.Desktop.ExperimentalQuickCommands = enabled
	return nil
}

// SetExperimentalCDPDebugPort toggles the task-342 / tl1901 WebView2 CDP debug
// endpoint. It ships off (铁律 2): the zero value leaves browser arguments and
// network behaviour byte-for-byte unchanged. The endpoint is armed once at
// desktop boot before WebView2 initializes, so a flip applies on the next
// restart — the Local server settings section communicates that.
func (c *Config) SetExperimentalCDPDebugPort(enabled bool) error {
	c.Desktop.ExperimentalCDPDebugPort = enabled
	return nil
}

// SetExperimentalOutputStyleUI toggles the lab's 「回答风格」 section (task
// 385a). It ships off (new-capability rule); off hides the selector and every
// entry point, and changes nothing about how [agent] output_style is read.
func (c *Config) SetExperimentalOutputStyleUI(enabled bool) error {
	c.Desktop.ExperimentalOutputStyleUI = enabled
	return nil
}

// SetExperimentalACPListen toggles the task-790 resident ACP listener. It
// ships off (铁律 2): the zero value starts no listener. The listener is
// armed at desktop boot, so the flip applies on the next restart — the lab
// card communicates that.
func (c *Config) SetExperimentalACPListen(enabled bool) error {
	c.Desktop.ExperimentalACPListen = enabled
	return nil
}

// SetExperimentalHomePointer toggles the task-846 lab entry for changing the
// Reasonix data home. It ships off (铁律 2 / 验收 1): off hides the settings
// entry and blocks the migration wizard. It gates the WRITE path only — the
// startup honours an existing home-pointer.json regardless, so hiding the
// entry cannot strand an already-migrated home behind an unreachable reset
// control.
func (c *Config) SetExperimentalHomePointer(enabled bool) error {
	c.Desktop.ExperimentalHomePointer = enabled
	return nil
}

// SetExperimentalJsonlZstd toggles the tl-1174 cold-session transcript zstd
// archive. It ships off (铁律 2): off = no sweep pass ever compresses, and no
// archive file is ever created — session files stay byte-for-byte identical
// to a build without the feature. The sweep reads the saved switch per tick
// (task 921 precedent), so a flip applies on the next tick without a restart.
// Already-archived sessions keep opening normally while off: transparent
// materialization is deliberately switch-independent (an archive written
// while the switch was on must stay readable after it is turned off).
func (c *Config) SetExperimentalJsonlZstd(enabled bool) error {
	c.Desktop.ExperimentalJsonlZstd = enabled
	return nil
}

// SetACPListenPort records the resident ACP listener's loopback port (task
// 790). 0 keeps the 8790 default; the value is read once at desktop boot.
func (c *Config) SetACPListenPort(port int) error {
	if port < 0 || port > 65535 {
		return fmt.Errorf("acp_listen_port: %d out of range 0-65535", port)
	}
	c.Desktop.ACPListenPort = port
	return nil
}

// SetOutputStyle records the chosen output style in [agent] output_style (task
// 385a). Empty and "default" both mean the unmodified system prompt, so
// "default" is normalized to the empty string — one canonical on-disk value
// for "no style". Existence of the named style is the caller's check (the
// desktop App validates against outputstyle.List before calling).
func (c *Config) SetOutputStyle(name string) error {
	name = strings.TrimSpace(name)
	if strings.EqualFold(name, "default") {
		name = ""
	}
	c.Agent.OutputStyle = name
	return nil
}

// SetExperimentalParallelFullAccess toggles trusted write access to managed
// worktree roots (task 127). Off by default so production confinement is
// unchanged; on only widens confine to those roots, never globally.
func (c *Config) SetExperimentalParallelFullAccess(enabled bool) error {
	c.Desktop.ExperimentalParallelFullAccess = enabled
	return nil
}

// SetExperimentalLifecycleNoiseGate toggles the task-377 lifecycle noise
// triage. Off by default: every dead-process lifecycle record keeps writing
// its crash-pending report; on skips only the clean-shutdown phases
// (shutting_down/healthy) - wedged and unknown phases always report.
func (c *Config) SetExperimentalLifecycleNoiseGate(enabled bool) error {
	c.Desktop.ExperimentalLifecycleNoiseGate = enabled
	return nil
}

// SetExperimentalCacheTuning toggles the transcript cache-size controls
// (task 161). Off by default: user values in MaxCachedTabs /
// HistoryBodyBudgetMb / MarkdownBudgetMb are ignored until this is on.
func (c *Config) SetExperimentalCacheTuning(enabled bool) error {
	c.Desktop.ExperimentalCacheTuning = enabled
	return nil
}

// SetTranscriptCacheTuning persists the three cache-tuning values (task 161).
// Go is storage-only: the frontend applies them to resourceBudgets on boot.
func (c *Config) SetTranscriptCacheTuning(maxCachedTabs, historyBodyBudgetMb, markdownBudgetMb int) error {
	c.Desktop.MaxCachedTabs = maxCachedTabs
	c.Desktop.HistoryBodyBudgetMb = historyBodyBudgetMb
	c.Desktop.MarkdownBudgetMb = markdownBudgetMb
	return nil
}

// SetExperimentalTraceAsState toggles Trace-as-State compaction (task 60).
// Single-writes the [agent] key (task 473); the [desktop] mirror is retired
// and only cleared here.
func (c *Config) SetExperimentalTraceAsState(enabled bool) error {
	c.Agent.TraceAsState = enabled
	c.Desktop.ExperimentalTraceAsState = false
	return nil
}

// SetExperimentalDecisionPatterns toggles the task-801 decision-pattern
// extraction + solidification lab switch. Applies on restart (boot snapshot),
// like every boot-resolved switch.
func (c *Config) SetExperimentalDecisionPatterns(enabled bool) error {
	c.Agent.ExperimentalDecisionPatterns = enabled
	return nil
}

// SetExperimentalMimoTts toggles the tl1817 read-aloud MiMo TTS transport.
// The speak path resolves the gate and the credential at click time (no boot
// snapshot), so the flip applies to the next read-aloud without restart.
func (c *Config) SetExperimentalMimoTts(enabled bool) error {
	c.Desktop.ExperimentalMimoTts = enabled
	return nil
}

// SetExperimentalDecisionPatternsLayered toggles the tl1772 injection-layering
// lab switch (decisionPatterns 档位族伴生开关). ON = autopilot 注入只带索引
// 行 + 按需读全文硬指令（解析不出索引行时静默回退全文形态）；OFF = 原全量
// 注入逐字节一致。注入面每次提交现读 config（无 boot 快照），拨动对下一条
// autopilot 消息即生效。
func (c *Config) SetExperimentalDecisionPatternsLayered(enabled bool) error {
	c.Agent.ExperimentalDecisionPatternsLayered = enabled
	return nil
}

// SetExperimentalPinnedIndex toggles the tl1193 plan-E lab switch (pinned
// standing tier renders index lines, bodies go on-demand recall). Ships off
// (铁律 2): off = legacy full-body injection byte-for-byte. Boot resolves the
// saved switch into the memory package gate once before the first Load
// (capabilityGroups boot-snapshot precedent), so a flip applies on restart;
// the memory side keeps its pre-1193 budget/recall invariants while off.
func (c *Config) SetExperimentalPinnedIndex(enabled bool) error {
	c.Agent.ExperimentalPinnedIndex = enabled
	return nil
}

// SetMemoryIndexSlim toggles the tl1733 injection-slimming lab switch (ON =
// emergency bypass: background index stops injecting, pinned only; OFF =
// default slimmed injection pipeline). Boot resolves the saved switch into the
// memory package gate (pinnedIndex 先例), so a flip applies on restart; the
// desktop flip writes config only.
func (c *Config) SetMemoryIndexSlim(enabled bool) error {
	c.Agent.ExperimentalMemoryIndexSlim = enabled
	return nil
}

// SetStalledIntentNudge toggles the task-1069 stalled-intent nudge lab switch
// (模型提前结束判定器续轮提醒). Key semantics unchanged from task 117's
// hand-written `stalled_intent_nudge = true`: the agent reads the boot
// snapshot, so a flip applies on the next restart.
func (c *Config) SetStalledIntentNudge(enabled bool) error {
	c.Agent.StalledIntentNudge = enabled
	return nil
}

// SetGoalBudgetConfirm toggles the tl1835 goalMode activation confirm dialog
// (goal_budget_confirm, default off). Config-only write: the frontend gates
// the dialog off the live readback, so a flip applies to the very next
// activation without a restart. Off = the pre-tl1835 direct path verbatim.
func (c *Config) SetGoalBudgetConfirm(enabled bool) error {
	c.Agent.GoalBudgetConfirm = enabled
	return nil
}

// SetGoalTokenBudget writes the goal token ceiling (goal_token_budget). The
// key keeps its raw-token semantics — the M (mega-token) unit exists only in
// the dialog/settings display layer, so pre-tl1835 hand-written values stay
// valid without migration. 0 restores the unset semantics (heartbeat loops
// fall back to the tl1312 default ceiling); negative is not a budget and is
// rejected with the stored value untouched.
func (c *Config) SetGoalTokenBudget(tokens int) error {
	if tokens < 0 {
		return fmt.Errorf("goal_token_budget: 负数不是合法预算 (got %d)", tokens)
	}
	c.Agent.GoalTokenBudget = tokens
	return nil
}

// SetExperimentalDraftRewrite toggles the task-1024 草稿优化 lab switch. Pure
// frontend gate riding the boot snapshot — the settings save re-applies it, so
// a flip shows without a restart; off = no button and no layout change.
func (c *Config) SetExperimentalDraftRewrite(enabled bool) error {
	c.Agent.ExperimentalDraftRewrite = enabled
	return nil
}

// SetExperimentalEditResend toggles the tl1544 lab switch: the RUNNING-state
// message-history edit entry routes through the EditAndResend atomic
// orchestration. Config-only write (the frontend reads the live readback —
// no boot snapshot involved), so a flip applies immediately; off = the
// existing post-turn rewind chain byte-for-byte.
func (c *Config) SetExperimentalEditResend(enabled bool) error {
	c.Agent.ExperimentalEditResend = enabled
	return nil
}

// SetStandardContinuation toggles the task-1070 Standard-flow continuation
// total gate (lab switch standard_continuation, default off). Boot snapshot:
// the agent reads it once at construction, so a flip applies to the next
// session (new tab / restart). Off keeps the pre-1070 behaviour verbatim.
func (c *Config) SetStandardContinuation(enabled bool) error {
	c.Agent.StandardContinuation = enabled
	return nil
}

// SetInterruptedAutoResume toggles the tl-1105 interrupted-turn auto-resume
// gate (lab switch interrupted_auto_resume, default off). When on, a turn that
// stops with a genuine outcome-unknown interruption gets one host continuation
// turn carrying the already-persisted bounded recovery summary instead of
// idling. Off keeps the pre-1105 idle stop byte-for-byte.
func (c *Config) SetInterruptedAutoResume(enabled bool) error {
	c.Agent.InterruptedAutoResume = enabled
	return nil
}

// SetDecisionPatternFilePath overrides the solidified decision-patterns file
// location (task 801 修订七). Empty restores the default
// global-workspace/docs/decision-patterns.md. A non-empty value must name a
// .md path; the heartbeat solidification, its backups, and the autopilot
// injection all follow it.
func (c *Config) SetDecisionPatternFilePath(path string) error {
	path = strings.TrimSpace(path)
	if path != "" && !strings.EqualFold(filepath.Ext(path), ".md") {
		return fmt.Errorf("decision_pattern_file_path must point at a .md file, got %q", path)
	}
	c.Agent.DecisionPatternFilePath = path
	return nil
}

// SetDecisionPatternThreshold sets how many new decision memories trigger the
// heartbeat consolidation (task 801 修订六). Bounds 1..500; anything else is
// rejected so a typo cannot silently disable the gate (0 in config = default 5).
func (c *Config) SetDecisionPatternThreshold(n int) error {
	if n < 1 || n > 500 {
		return fmt.Errorf("decision_pattern_threshold must be 1..500, got %d", n)
	}
	c.Agent.DecisionPatternThreshold = n
	return nil
}

// SetDecisionPatternAutoApprove toggles the skip-approval option (task 801
// 修订六). Off by default: the heartbeat reports patterns and waits for the
// user before writing.
func (c *Config) SetDecisionPatternAutoApprove(enabled bool) error {
	c.Agent.DecisionPatternAutoApprove = enabled
	return nil
}

// SetExperimentalAutoLoadOlder toggles the scroll-driven history trigger (fork
// task 160). Single-writes the [agent] key (task 473); the [desktop] mirror is
// retired and only cleared here.
func (c *Config) SetExperimentalAutoLoadOlder(enabled bool) error {
	c.Agent.ExperimentalAutoLoadOlder = enabled
	c.Desktop.ExperimentalAutoLoadOlder = false
	return nil
}

// SetBackgroundJobWakeIdleSession toggles the idle-session wake for owned
// background jobs (tl553 mechanism, tl1688 exposes it in the lab UI).
// Off by default (铁律 2: the self-drive budget is bound to it) — a nil
// pointer means off, so an unset key keeps the default.
func (c *Config) SetBackgroundJobWakeIdleSession(enabled bool) error {
	if c.Tools.BackgroundJobs.WakeIdleSession == nil {
		c.Tools.BackgroundJobs.WakeIdleSession = &enabled
		return nil
	}
	*c.Tools.BackgroundJobs.WakeIdleSession = enabled
	return nil
}

// tl1741：SetExperimentalSessionCollab 随撤开关退役——协作工具/信件泵无条件
// 启用（键自 struct 退役，deprecated 清单承接存量手写键）。
// tl1816：SetExperimentalSafetyCostControl 随总开关退役——「安全 / 成本控制」
// 的唯一控制面=三个细粒度子开关（SetSafetyIdleTerminate/SetSafetyLoopStreakNote/
// SetSafetyEventWaitRecheck）；总开关键 decode-only 承接一次性迁移（方案A），
// load 时写实到 nil 子键，此后渲染面不再写该行。

// SafetyIdleTerminateEnabled reports the effective B1 gate (task 722): the
// explicit safety_idle_terminate sub-switch wins. tl1816 retired the task-517
// master (plan A: load materializes every nil with the master's last value),
// so an absent key reads off — the retired master's own default — keeping
// hand-edited configs and fresh defaults on the pre-retirement all-off
// baseline.
func (c *Config) SafetyIdleTerminateEnabled() bool {
	if c.Agent.SafetyIdleTerminate != nil {
		return *c.Agent.SafetyIdleTerminate
	}
	return false
}

// SafetyLoopStreakNoteEnabled reports the effective B2 gate (task 722);
// absent key reads off after the tl1816 master retirement (see B1).
func (c *Config) SafetyLoopStreakNoteEnabled() bool {
	if c.Agent.SafetyLoopStreakNote != nil {
		return *c.Agent.SafetyLoopStreakNote
	}
	return false
}

// SafetyEventWaitRecheckEnabled reports the effective B3 gate (task 722);
// absent key reads off after the tl1816 master retirement (see B1).
func (c *Config) SafetyEventWaitRecheckEnabled() bool {
	if c.Agent.SafetyEventWaitRecheck != nil {
		return *c.Agent.SafetyEventWaitRecheck
	}
	return false
}

// SetSafetyIdleTerminate writes the B1 sub-switch explicitly (task 722). The
// value is explicit: it is the only control surface since tl1816 retired the
// master. Clearing back to "absent" is a hand-edit of config.toml (delete the
// line; reads off).
func (c *Config) SetSafetyIdleTerminate(enabled bool) error {
	c.Agent.SafetyIdleTerminate = &enabled
	return nil
}

// ReasoningOnlyContinuationEnabled reports the tl-1166 gate. nil (the key
// absent from config.toml) means ENABLED — the repair only alters turns that
// already end with a blank answer, so the default-on cannot touch healthy
// turns; an explicit false restores the historical empty-body stop.
func (c *Config) ReasoningOnlyContinuationEnabled() bool {
	if c.Agent.ExperimentalReasoningOnlyContinuation != nil {
		return *c.Agent.ExperimentalReasoningOnlyContinuation
	}
	return true
}

// SetExperimentalReasoningOnlyContinuation writes the tl-1166 switch
// explicitly. The value is an override: once written it no longer follows the
// default-on; clearing back to "follow" is a hand-edit of config.toml (delete
// the line).
func (c *Config) SetExperimentalReasoningOnlyContinuation(enabled bool) error {
	c.Agent.ExperimentalReasoningOnlyContinuation = &enabled
	return nil
}

// SetSafetyLoopStreakNote writes the B2 sub-switch explicitly (task 722).
func (c *Config) SetSafetyLoopStreakNote(enabled bool) error {
	c.Agent.SafetyLoopStreakNote = &enabled
	return nil
}

// SetSafetyEventWaitRecheck writes the B3 sub-switch explicitly (task 722).
func (c *Config) SetSafetyEventWaitRecheck(enabled bool) error {
	c.Agent.SafetyEventWaitRecheck = &enabled
	return nil
}

// SetSentinelPenetrationGuard 写任务 895 穿透封堵实验开关（[sentinel]
// penetration_guard，用户全局段，项目 reasonix.toml 不可覆盖）。显式值落盘
// 后渲染回环不丢；nil 缺省态由 boot 按 sentinel.PenetrationGuardDefault 解析。
func (c *Config) SetSentinelPenetrationGuard(enabled bool) error {
	c.Sentinel.PenetrationGuard = &enabled
	return nil
}

// SetExperimentalOrphanHandling toggles the merged orphan switch (task 449):
// both the task-244 B5 lease reclaim and the B4 recovery-store sweep follow
// this one key. Single-writes the [agent] key (task 473); the [desktop]
// mirror and the task-244 legacy keys are only cleared here so an explicit
// off can never be resurrected.
func (c *Config) SetExperimentalOrphanHandling(enabled bool) error {
	c.Agent.ExperimentalOrphanHandling = enabled
	c.Desktop.ExperimentalOrphanHandling = false
	c.Desktop.ExperimentalOrphanLeaseReclaim = false
	c.Agent.ExperimentalOrphanLeaseReclaim = false
	c.Desktop.ExperimentalRecoveryOrphanSweep = false
	c.Agent.ExperimentalRecoveryOrphanSweep = false
	return nil
}

// SetExperimentalOrphanLeaseReclaim is the pre-449 API kept as a delegate so
// the generated wails binding surface stays valid; it toggles the whole
// merged orphan switch (task 449).
func (c *Config) SetExperimentalOrphanLeaseReclaim(enabled bool) error {
	return c.SetExperimentalOrphanHandling(enabled)
}

// SetExperimentalRecoveryOrphanSweep is the pre-449 API kept as a delegate so
// the generated wails binding surface stays valid; it toggles the whole
// merged orphan switch (task 449).
func (c *Config) SetExperimentalRecoveryOrphanSweep(enabled bool) error {
	return c.SetExperimentalOrphanHandling(enabled)
}

// tl1741：SetExperimentalRuntimeReuse 随撤开关退役——运行时复用池无条件
// 启用（键自 struct 退役，deprecated 清单承接存量手写键）。

// SetSessionCollabGates writes the task-173 collaboration panel gates in one
// call so the settings view cannot half-apply a panel. Nil pointers keep the
// current value; the master switch is retired (tl1741, always on).
// SetSessionCollabMailDefaults writes the task-309 mailbox defaults (settings
// → 实验特性 → 跨会话通信): idempotency default, read-receipt default, and the
// default delivery channel used when a talk_to_session call omits delivery.
func (c *Config) SetSessionCollabMailDefaults(idempotent, receiptDefault *bool, defaultDelivery *string) error {
	if idempotent != nil {
		c.Agent.SessionCollabMailIdempotentDefault = *idempotent
	}
	if receiptDefault != nil {
		c.Agent.SessionCollabMailReceiptDefault = *receiptDefault
	}
	if defaultDelivery != nil {
		switch strings.ToLower(strings.TrimSpace(*defaultDelivery)) {
		case "", "steer":
			c.Agent.SessionCollabDefaultDelivery = "steer"
		case "followup":
			c.Agent.SessionCollabDefaultDelivery = "followup"
		default:
			return fmt.Errorf("session_collab_default_delivery must be steer|followup, got %q", *defaultDelivery)
		}
	}
	return nil
}

func (c *Config) SetSessionCollabGates(allowDelete, allowRequireReply, allowReadTail, allowCreate, allowSteer *bool, dailySendLimit *int) error {
	if allowDelete != nil {
		c.Agent.SessionCollabAllowDelete = *allowDelete
	}
	if allowRequireReply != nil {
		c.Agent.SessionCollabAllowRequireReply = *allowRequireReply
	}
	if allowReadTail != nil {
		c.Agent.SessionCollabAllowReadTail = *allowReadTail
	}
	if allowCreate != nil {
		c.Agent.SessionCollabAllowCreate = *allowCreate
	}
	if allowSteer != nil {
		c.Agent.SessionCollabAllowSteer = *allowSteer
	}
	if dailySendLimit != nil {
		if *dailySendLimit < 0 {
			return fmt.Errorf("session_collab_daily_send_limit: negative values are invalid (0 = no cap)")
		}
		c.Agent.SessionCollabDailySendLimit = *dailySendLimit
	}
	return nil
}

// SetSessionCollabReplyNudge toggles the task-530 turn-closure reply reminder
// (settings → 实验特性 → 跨会话通信). The runtime reads it as a boot snapshot
// (agent construction), so a change shows up after a restart — same contract
// as the other agent-behavior dials (task 172 shape).
func (c *Config) SetSessionCollabReplyNudge(enabled bool) error {
	c.Agent.SessionCollabReplyNudge = enabled
	return nil
}

// SetExperimentalCascadeApproval toggles task 225: a dispatched session
// forwards its approval prompts to its autopilot parent's Ask channel. Off by
// default; the settings-panel checkbox lands with the 173 panel.
func (c *Config) SetExperimentalCascadeApproval(enabled bool) error {
	c.Agent.ExperimentalCascadeApproval = enabled
	return nil
}

// CascadeApprovalLive resolves whether task 225's cascade is currently
// enabled. Read per call (mirroring SessionCollabHopLimitLive) so a settings
// change applies to newly arriving prompts without a restart.
func CascadeApprovalLive() bool {
	cfg, err := Load()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Agent.ExperimentalCascadeApproval
}

// DefaultPendingCardTTL is the built-in card expiry (task 408): a pending card
// whose decision point died with a restart still closes as timeout after half
// an hour instead of accumulating forever.
const DefaultPendingCardTTL = 30 * time.Minute

// SetExperimentalPendingCards toggles the task-408 durable pending-decision
// card queue (default off).
func (c *Config) SetExperimentalPendingCards(enabled bool) error {
	c.Agent.ExperimentalPendingCards = enabled
	return nil
}

// SetPendingCardTTLMinutes stores the card expiry in minutes (0 = built-in
// default; explicit values clamped to 1..7 days so a fat-fingered value can
// neither expire instantly nor pin cards for a year).
func (c *Config) SetPendingCardTTLMinutes(minutes int) error {
	if minutes == 0 {
		c.Agent.PendingCardTTLMinutes = 0
		return nil
	}
	if minutes < 1 || minutes > 7*24*60 {
		return fmt.Errorf("pending_card_ttl_minutes %d: must be 0 (default) or between 1 and %d", minutes, 7*24*60)
	}
	c.Agent.PendingCardTTLMinutes = minutes
	return nil
}

// PendingCardsLive resolves the task-408 switch and its TTL. Read per call
// (mirroring CascadeApprovalLive) so a settings change applies to newly
// arriving prompts without a restart. ttl is the built-in default unless an
// explicit value is configured.
func PendingCardsLive() (enabled bool, ttl time.Duration) {
	cfg, err := Load()
	if err != nil || cfg == nil {
		return false, 0
	}
	if !cfg.Agent.ExperimentalPendingCards {
		return false, 0
	}
	ttl = DefaultPendingCardTTL
	if cfg.Agent.PendingCardTTLMinutes > 0 {
		ttl = time.Duration(cfg.Agent.PendingCardTTLMinutes) * time.Minute
	}
	return true, ttl
}

// SetExperimentalColdCacheCompact toggles the task-297 cold-cache pass
// (live-read by the desktop tick; off by default).
func (c *Config) SetExperimentalColdCacheCompact(enabled bool) error {
	c.Agent.ExperimentalColdCacheCompact = enabled
	return nil
}

// SetExperimentalCurateContext toggles the tl1378 curate_context fine-grained
// tier (boot-snapshot registration; off by default — restart to apply).
func (c *Config) SetExperimentalCurateContext(enabled bool) error {
	c.Agent.ExperimentalCurateContext = enabled
	return nil
}

// SetExperimentalZeroSummaryCompact toggles tl1691's zero-summary compaction
// lane (live read at fold time; off by default). On: a fold installs a
// content-hash pointer + folded-work index instead of a model-written digest.
func (c *Config) SetExperimentalZeroSummaryCompact(enabled bool) error {
	c.Agent.ExperimentalZeroSummaryCompact = enabled
	return nil
}

// SetExperimentalRecallTool toggles tl1691's recall readback tool
// (boot-snapshot registration; off by default — restart to apply).
func (c *Config) SetExperimentalRecallTool(enabled bool) error {
	c.Agent.ExperimentalRecallTool = enabled
	return nil
}

// ZeroSummaryCompactLive is the fold-time live read of the tl1691 zero-summary
// lane. Same discipline as RangesCompactLive: a mid-session switch-off can
// never un-install a pointer fold that already landed, but the next fold goes
// back through the summary path (the projection rebuilds on the summary lane).
func ZeroSummaryCompactLive() bool {
	cfg, err := LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Agent.ExperimentalZeroSummaryCompact
}

// SetExperimentalReviewHint toggles the tl1378 review-hint prompt layer
// (boot snapshot; off by default — restart to apply).
func (c *Config) SetExperimentalReviewHint(enabled bool) error {
	c.Agent.ExperimentalReviewHint = enabled
	return nil
}

// SetColdCacheCompactMinBytes stores the size floor. Values are clamped into
// the sane band (1 KiB .. 64 MiB) instead of refused: the settings field
// shows the stored number, so a silently-clamped store would make the UI
// lie about what is saved — 0 is reserved for "built-in default".
func (c *Config) SetColdCacheCompactMinBytes(bytes int64) error {
	if bytes == 0 {
		c.Agent.ColdCacheCompactMinBytes = 0
		return nil
	}
	if bytes < 1024 || bytes > 64<<20 {
		return fmt.Errorf("cold_cache_compact_min_bytes %d: must be 0 (default) or between 1024 and %d", bytes, int64(64<<20))
	}
	c.Agent.ColdCacheCompactMinBytes = bytes
	return nil
}

// SetColdCacheCompactIdleMinutes stores the idle floor (1 minute .. 7 days;
// 0 = built-in default).
func (c *Config) SetColdCacheCompactIdleMinutes(minutes int) error {
	if minutes == 0 {
		c.Agent.ColdCacheCompactIdleMinutes = 0
		return nil
	}
	if minutes < 1 || minutes > 7*24*60 {
		return fmt.Errorf("cold_cache_compact_idle_minutes %d: must be 0 (default) or between 1 and %d", minutes, 7*24*60)
	}
	c.Agent.ColdCacheCompactIdleMinutes = minutes
	return nil
}

// SetColdBatchCompactIdleHours stores the tl2001 cooldown threshold in hours
// (1..720; 0 = built-in default of 144h = 7 days). Out-of-band values are
// refused with an explicit error — the task book's "越界值钳制或显式报错"
// picks the loud branch, because a silently clamped store would make the
// settings field lie about what is saved (the task-297 setter convention).
func (c *Config) SetColdBatchCompactIdleHours(hours int) error {
	if hours == 0 {
		c.Agent.ColdBatchCompactIdleHours = 0
		return nil
	}
	if hours < ColdBatchCompactIdleHoursMin || hours > ColdBatchCompactIdleHoursMax {
		return fmt.Errorf("cold_batch_compact_idle_hours %d: must be 0 (default) or between %d and %d",
			hours, ColdBatchCompactIdleHoursMin, ColdBatchCompactIdleHoursMax)
	}
	c.Agent.ColdBatchCompactIdleHours = hours
	return nil
}

// SetColdBatchCompactMinBytes stores the tl2001 size floor (1 KiB .. 64 MiB;
// 0 = built-in default of 400 KiB). Same loud-refusal convention as the
// hours setter above.
func (c *Config) SetColdBatchCompactMinBytes(bytes int64) error {
	if bytes == 0 {
		c.Agent.ColdBatchCompactMinBytes = 0
		return nil
	}
	if bytes < 1024 || bytes > 64<<20 {
		return fmt.Errorf("cold_batch_compact_min_bytes %d: must be 0 (default) or between 1024 and %d", bytes, int64(64<<20))
	}
	c.Agent.ColdBatchCompactMinBytes = bytes
	return nil
}

// ProactiveCompactCooldownLive is the package-level read for the fold-cooldown
// policy (task 318.2). Returns 0 when the switch is off — callers treat 0 as
// "use the hard-coded default" so the off path keeps today's 10-minute
// behavior byte-for-byte. Loaded per fold request: the compress tool fires
// orders of magnitude less often than a turn, so the read cost never rides
// the hot path.
func ProactiveCompactCooldownLive() int {
	cfg, err := Load()
	if err != nil || cfg == nil {
		return 0
	}
	return cfg.ProactiveCompactCooldownMinutesLive()
}

// SetExperimentalRangesCompact toggles tl1397's ranges small-segment
// incremental compression (iron rule 2: default off — off keeps the
// compression path byte-for-byte identical to before).
func (c *Config) SetExperimentalRangesCompact(enabled bool) error {
	c.Agent.ExperimentalRangesCompact = enabled
	return nil
}

// RangesCompactLive is the package-level read for the ranges-compact switch
// (tl1397). READ-ONLY user-config read (LoadUserConfigReadOnly — the
// bus.go precedent): no on-disk migration, no credential pinning, no project
// file walk, because callers check it on maintenance transactions that can run
// every turn. The switch is a user-level lab key (registered in
// labFeatureTiers), so the project layer intentionally does not participate.
func RangesCompactLive() bool {
	cfg, err := LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Agent.ExperimentalRangesCompact
}

// Ranges veto cooldown defaults (tl1992 E10/E11).
const (
	// RangesVetoCooldownDefaultTurns is the default cooldown in turns after a
	// model KEEP refusal (0/negative config reads fall back to 3).
	RangesVetoCooldownDefaultTurns = 3
	// RangesVetoCooldownMinTurns / MaxTurns clamp hand-edited or UI values.
	RangesVetoCooldownMinTurns = 1
	RangesVetoCooldownMaxTurns = 20
)

// RangesVetoCooldownTurnsLive returns the effective cooldown turns for ranges
// merged-consult refusals (tl1992). 0/negative falls back to 3; clamped to [1, 20].
func RangesVetoCooldownTurnsLive() int {
	v := RangesVetoCooldownDefaultTurns
	if cfg, err := LoadUserConfigReadOnly(); err == nil && cfg != nil {
		if cfg.Agent.RangesVetoCooldownTurns > 0 {
			v = cfg.Agent.RangesVetoCooldownTurns
		}
	}
	if v < RangesVetoCooldownMinTurns {
		v = RangesVetoCooldownMinTurns
	}
	if v > RangesVetoCooldownMaxTurns {
		v = RangesVetoCooldownMaxTurns
	}
	return v
}

// Ranges fold threshold defaults (tl1957, WIP c8b8616a8c 收编). Vars, not
// consts, so tests can pin them independently of the config file.
const (
	// RangesFoldThresholdDefaultTokens is the 50K constant step (billion-context
	// 对齐); 0/negative config reads fall back to it at run time.
	RangesFoldThresholdDefaultTokens = 50000
	// RangesFoldThresholdMinTokens / MaxTokens 是合法钳制带 [20K, 100K]。
	RangesFoldThresholdMinTokens = 20000
	RangesFoldThresholdMaxTokens = 100000
)

// SetRangesFoldThresholdTokens stores the ranges fold trigger threshold
// (tl1957; 0 = built-in default 50000, otherwise clamped into [20000, 100000]).
// The run-time read (agent.rangesDeltaTriggerTokens) re-clamps as defense, so
// hand-written out-of-band configs degrade to the band instead of misfiring.
func (c *Config) SetRangesFoldThresholdTokens(tokens int) error {
	if tokens == 0 {
		c.Agent.RangesFoldThresholdTokens = 0
		return nil
	}
	if tokens < RangesFoldThresholdMinTokens {
		tokens = RangesFoldThresholdMinTokens
	}
	if tokens > RangesFoldThresholdMaxTokens {
		tokens = RangesFoldThresholdMaxTokens
	}
	c.Agent.RangesFoldThresholdTokens = tokens
	return nil
}

// SetRangesVetoCooldownTurns stores the refusal cooldown turns for ranges
// merged consultation (tl1992; 0 = built-in default 3, otherwise clamped into [1, 20]).
func (c *Config) SetRangesVetoCooldownTurns(turns int) error {
	if turns <= 0 {
		c.Agent.RangesVetoCooldownTurns = 0
		return nil
	}
	if turns < RangesVetoCooldownMinTurns {
		turns = RangesVetoCooldownMinTurns
	}
	if turns > RangesVetoCooldownMaxTurns {
		turns = RangesVetoCooldownMaxTurns
	}
	c.Agent.RangesVetoCooldownTurns = turns
	return nil
}

// ModelRangesCompact defaults (tl1419 flood-gate sliding window). Vars, not
// consts, so tests can pin them independently of the config file.
var (
	// modelRangesWindowDefaultMinutes mirrors the 前置评估's 5-minute window
	// proposal; the tuned value waits for tl1397 observation data.
	modelRangesWindowDefaultMinutes = 5
	// modelRangesWindowDefaultMax caps model-driven ranges folds per window.
	// Conservative by design: each fold rewrites the prompt prefix, so the
	// gate exists to bound cache churn, not to maximize folds.
	modelRangesWindowDefaultMax = 2
)

// SetExperimentalModelRangesCompact toggles tl1419's model-driven ranges
// folds (iron rule 2: default off — off keeps compress_ranges out of the
// registry entirely, boot-gated like curate_context). Run-time folding
// additionally requires the ranges lane switch on.
func (c *Config) SetExperimentalModelRangesCompact(enabled bool) error {
	c.Agent.ExperimentalModelRangesCompact = enabled
	return nil
}

// SetModelRangesFoldWindowMinutes sets the flood-gate sliding window length
// (0 = built-in default, otherwise 1..1440 minutes).
func (c *Config) SetModelRangesFoldWindowMinutes(minutes int) error {
	if minutes == 0 {
		c.Agent.ModelRangesFoldWindowMinutes = 0
		return nil
	}
	if minutes < 1 || minutes > 1440 {
		return fmt.Errorf("model_ranges_fold_window_minutes %d: must be 0 (default) or between 1 and 1440", minutes)
	}
	c.Agent.ModelRangesFoldWindowMinutes = minutes
	return nil
}

// SetModelRangesFoldWindowMax sets the flood-gate per-window fold cap
// (0 = built-in default, otherwise 1..50).
func (c *Config) SetModelRangesFoldWindowMax(maxFolds int) error {
	if maxFolds == 0 {
		c.Agent.ModelRangesFoldWindowMax = 0
		return nil
	}
	if maxFolds < 1 || maxFolds > 50 {
		return fmt.Errorf("model_ranges_fold_window_max %d: must be 0 (default) or between 1 and 50", maxFolds)
	}
	c.Agent.ModelRangesFoldWindowMax = maxFolds
	return nil
}

// ModelRangesCompactLive is the package-level read for the model-driven
// ranges switch (tl1419), same read-only live semantics as RangesCompactLive
// (the compress_ranges tool fires orders of magnitude less often than a
// turn, so the per-call read never rides a hot path).
func ModelRangesCompactLive() bool {
	cfg, err := LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Agent.ExperimentalModelRangesCompact
}

// SetExperimentalPrepairAutosplice toggles tl1787 续作's idle-time pre-repair
// fork metadata-splice pass (iron rule 2: default off — off keeps the sweep
// without the splice pass, byte-for-byte identical registration surface).
func (c *Config) SetExperimentalPrepairAutosplice(enabled bool) error {
	c.Agent.ExperimentalPrepairAutosplice = enabled
	return nil
}

// PrepairAutospliceLive is the package-level read for the pre-repair
// autosplice switch (tl1787 续作), same read-only live semantics as
// RangesCompactLive (the sweep tick reads it once per 30-minute pass).
func PrepairAutospliceLive() bool {
	cfg, err := LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Agent.ExperimentalPrepairAutosplice
}

// SetExperimentalCheckpointDrift toggles tl2024's checkpoint external-change
// drift detection (iron rule 2: default off — off keeps the detector entirely
// out of the load path, zero extra IO before the quick-reject would even run).
func (c *Config) SetExperimentalCheckpointDrift(enabled bool) error {
	c.Agent.ExperimentalCheckpointDrift = enabled
	return nil
}

// CheckpointDriftLive is the package-level read for the tl2024 detector
// switch, same read-only live semantics as PrepairAutospliceLive. The detector
// reads it once per load before any drift-specific IO; with the switch off the
// load path is byte-for-byte identical to the pre-tl2024 baseline.
func CheckpointDriftLive() bool {
	cfg, err := LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return false
	}
	return cfg.Agent.ExperimentalCheckpointDrift
}

// ModelRangesFoldWindowLive returns the effective flood-gate window
// parameters (minutes, max folds), resolving the 0 = built-in defaults so
// callers never see unset knobs. Invalid stored values (hand-edited TOML
// outside the setter validation) fall back to the defaults per key.
func ModelRangesFoldWindowLive() (minutes, maxFolds int) {
	minutes, maxFolds = modelRangesWindowDefaultMinutes, modelRangesWindowDefaultMax
	cfg, err := LoadUserConfigReadOnly()
	if err != nil || cfg == nil {
		return minutes, maxFolds
	}
	if m := cfg.Agent.ModelRangesFoldWindowMinutes; m >= 1 && m <= 1440 {
		minutes = m
	}
	if n := cfg.Agent.ModelRangesFoldWindowMax; n >= 1 && n <= 50 {
		maxFolds = n
	}
	return minutes, maxFolds
}

// SetExperimentalFallbackModel toggles task 242 (iron rule 2: default off).
func (c *Config) SetExperimentalFallbackModel(enabled bool) error {
	c.Agent.ExperimentalFallbackModel = enabled
	return nil
}

// SetExperimentalHighSpeedModel toggles the high-speed model lane (task 318.1,
// iron rule 2: default off — off ignores the configured highSpeedModels list).
func (c *Config) SetExperimentalHighSpeedModel(enabled bool) error {
	c.Agent.ExperimentalHighSpeedModel = enabled
	return nil
}

// SetProviderModelEffort writes (or clears) a per-model reasoning-effort
// default on the named provider's model_overrides entry (task 1053 — the
// model-level sibling of the entry-level SetProviderEffort). An empty level
// clears it back to the connection-level vocabulary; a declared level must be
// one the model actually supports (its own supported_efforts when declared,
// otherwise the connection-level list) so a doomed value never reaches disk.
// When neither level declares a vocabulary the edit is refused: there is no
// level list to validate against, and guessing one would silently pin a value
// the endpoint may reject.
func (c *Config) SetProviderModelEffort(provider, model, level string) error {
	provider = strings.TrimSpace(provider)
	model = strings.TrimSpace(model)
	if provider == "" || model == "" {
		return fmt.Errorf("set model effort: provider and model are required")
	}
	for i := range c.Providers {
		if c.Providers[i].Name != provider {
			continue
		}
		p := &c.Providers[i]
		if !p.HasModel(model) {
			return fmt.Errorf("set model effort: model %q is not configured on provider %q", model, provider)
		}
		ov := p.ModelOverrides[model]
		ov.DefaultEffort = normalizeEffortLevel(level)
		if ov.DefaultEffort == "auto" {
			ov.DefaultEffort = ""
		}
		if ov.DefaultEffort != "" {
			supported := normalizedEffortLevels(ov.SupportedEfforts)
			if len(supported) == 0 {
				supported = normalizedSupportedEfforts(p)
			}
			if len(supported) == 0 {
				return fmt.Errorf("set model effort: no effort vocabulary is declared for model %q; declare supported efforts first", model)
			}
			if !containsString(supported, ov.DefaultEffort) {
				return fmt.Errorf("set model effort: level %q is not supported by model %q (supported: %s)", ov.DefaultEffort, model, strings.Join(supported, "|"))
			}
		}
		if modelOverrideEmpty(ov) {
			delete(p.ModelOverrides, model)
		} else if p.ModelOverrides == nil {
			p.ModelOverrides = map[string]ProviderModelOverride{model: ov}
		} else {
			p.ModelOverrides[model] = ov
		}
		return nil
	}
	return fmt.Errorf("set model effort: no provider %q", provider)
}

// SetProviderModelHighSpeed marks (enabled) or unmarks (!enabled) a single
// model of the named provider as high-throughput (task 468 — the write side
// of the user-maintained HighSpeedModels list; the panel's model dialog saves
// it through the provider save chain, this is the direct setter). Marking
// requires the model to be on the provider's configured list so the list can
// never go stale; unmarking an unmarked model is a no-op. The list is dropped
// entirely once empty so renders stay clean.
func (c *Config) SetProviderModelHighSpeed(provider, model string, enabled bool) error {
	model = strings.TrimSpace(model)
	if model == "" {
		return fmt.Errorf("set provider high-speed model: empty model")
	}
	for i := range c.Providers {
		if c.Providers[i].Name != provider {
			continue
		}
		p := &c.Providers[i]
		idx := slices.Index(p.HighSpeedModels, model)
		if !enabled {
			if idx < 0 {
				return nil
			}
			p.HighSpeedModels = slices.Delete(p.HighSpeedModels, idx, idx+1)
			if len(p.HighSpeedModels) == 0 {
				p.HighSpeedModels = nil
			}
			return nil
		}
		if idx >= 0 {
			return nil
		}
		if !slices.Contains(p.Models, model) {
			return fmt.Errorf("set provider high-speed model: model %q is not configured on provider %q", model, provider)
		}
		p.HighSpeedModels = append(p.HighSpeedModels, model)
		return nil
	}
	return fmt.Errorf("set provider high-speed model: no provider %q", provider)
}

// SetExperimentalProactiveCompact toggles the configurable fold cooldown
// (task 318.2, iron rule 2: default off — off keeps the hard-coded 10-minute
// cooldown byte-for-byte).
func (c *Config) SetExperimentalProactiveCompact(enabled bool) error {
	c.Agent.ExperimentalProactiveCompact = enabled
	return nil
}

// SetProactiveCompactCooldownMinutes stores the fold cooldown in minutes
// (task 318.2). Zero/negative normalize to the historical 10 so an explicit
// "on with default" and a fresh config share one behavior.
func (c *Config) SetProactiveCompactCooldownMinutes(minutes int) error {
	if minutes <= 0 {
		minutes = 10
	}
	c.Agent.ProactiveCompactCooldownMinutes = minutes
	return nil
}

// ProactiveCompactCooldownMinutesLive returns the effective fold cooldown in
// minutes: the configured value when the switch is on (normalizing 0 to 10),
// or 0 meaning "the hard-coded default applies" when off. Read per use so a
// settings change applies without a restart (same live-read shape as
// FallbackModelLive, task 242).
func (c *Config) ProactiveCompactCooldownMinutesLive() int {
	if c == nil || !c.Agent.ExperimentalProactiveCompact {
		return 0
	}
	if c.Agent.ProactiveCompactCooldownMinutes <= 0 {
		return 10
	}
	return c.Agent.ProactiveCompactCooldownMinutes
}

// SetExperimentalComposerDraft toggles cross-restart composer draft
// persistence (task 318.3, iron rule 2: default off — off restores the
// pre-#9580 runtime-memory-only drafts).
func (c *Config) SetExperimentalComposerDraft(enabled bool) error {
	c.Agent.ExperimentalComposerDraft = enabled
	return nil
}

// SetFallbackModel stores the provider/model pair used after a quota
// exhaustion. A bare model id is rejected: without the provider half the
// identity is ambiguous across connections (the create_collab_session
// approver convention). Empty clears the target (switch may stay on, which
// then keeps primary behavior).
func (c *Config) SetFallbackModel(model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		c.Agent.FallbackModel = ""
		return nil
	}
	provider, id, ok := strings.Cut(model, "/")
	if !ok || strings.TrimSpace(provider) == "" || strings.TrimSpace(id) == "" || strings.Contains(id, "/") {
		return fmt.Errorf("fallback model must be \"provider/model\", got %q", model)
	}
	c.Agent.FallbackModel = strings.TrimSpace(provider) + "/" + strings.TrimSpace(id)
	return nil
}

// FallbackModelLive resolves task 242's current switch+target in one shot:
// read per call so a settings change applies without a restart. Returns ""
// when off or unconfigured — callers treat "" as "keep primary behavior".
func FallbackModelLive() string {
	cfg, err := Load()
	if err != nil || cfg == nil || !cfg.Agent.ExperimentalFallbackModel {
		return ""
	}
	return strings.TrimSpace(cfg.Agent.FallbackModel)
}

// SetCompactModel stores the compression target ("provider/model") — since
// tl2002 the「冷压缩模型」: the model serving MISS-SHAPED summary requests
// (cold-batch compaction of stale sessions). A bare model id is rejected:
// without the provider half the identity is ambiguous across connections (the
// task-242 SetFallbackModel convention). Empty clears the target (compaction
// entirely on the conversation model).
func (c *Config) SetCompactModel(model string) error {
	model = strings.TrimSpace(model)
	if model == "" {
		c.Agent.CompactModel = ""
		return nil
	}
	provider, id, ok := strings.Cut(model, "/")
	if !ok || strings.TrimSpace(provider) == "" || strings.TrimSpace(id) == "" || strings.Contains(id, "/") {
		return fmt.Errorf("compact model must be \"provider/model\", got %q", model)
	}
	c.Agent.CompactModel = strings.TrimSpace(provider) + "/" + strings.TrimSpace(id)
	return nil
}

// CompactModelLive resolves the cold-compaction target in one shot. tl2002
// retired the experimental_compact_model gate (常驻化): the value applies
// whenever configured — "" keeps every summary on the conversation model.
// The retired switch's stored value (if any) is ignored.
func (c *Config) CompactModelLive() string {
	if c == nil {
		return ""
	}
	return strings.TrimSpace(c.Agent.CompactModel)
}

// NormalizeCollabInboxMerge clamps a merge mode into the legal tri-state
// (task 221). Anything unknown reads as "off", so a hand-edited config can
// never arm a mode the dispatcher does not implement.
func NormalizeCollabInboxMerge(mode string) string {
	switch mode {
	case "same_sender", "all":
		return mode
	default:
		return "off"
	}
}

// SetCollabInboxMerge sets the inbox drain merge mode (task 221): off |
// same_sender | all. Desktop keeps a settings-view mirror; Agent is the value
// the host reads at boot to arm the dispatcher.
func (c *Config) SetCollabInboxMerge(mode string) error {
	mode = NormalizeCollabInboxMerge(mode)
	c.Desktop.CollabInboxMerge = mode
	c.Agent.CollabInboxMerge = mode
	return nil
}

// SetCollabGuidanceMerge toggles the guidance shelf's manual "merge next"
// button (task 153). Single-writes the [agent] key (task 473); the [desktop]
// mirror is retired and only cleared here. Off by default: the queue then
// behaves exactly as before.
func (c *Config) SetCollabGuidanceMerge(enabled bool) error {
	c.Agent.CollabGuidanceMerge = enabled
	c.Desktop.CollabGuidanceMerge = false
	return nil
}

// SetCLITelemetryMode sets the user-global content-free CLI metrics policy.
func (c *Config) SetCLITelemetryMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "", "auto":
		c.Telemetry.CLIMetrics = "auto"
	case "on":
		c.Telemetry.CLIMetrics = "on"
	case "off":
		c.Telemetry.CLIMetrics = "off"
	default:
		return fmt.Errorf("cli_metrics %q: must be auto|on|off", mode)
	}
	return nil
}

// SetDesktopConversationWidth sets the max transcript width preference.
// standard = 960px fixed; full = 90% of the parent, with a 960px floor.
// An empty value resets to standard.
func (c *Config) SetDesktopConversationWidth(width string) error {
	switch strings.ToLower(strings.TrimSpace(width)) {
	case "", "standard":
		c.Desktop.ConversationWidth = "standard"
	case "full":
		c.Desktop.ConversationWidth = "full"
	default:
		return fmt.Errorf("conversation width %q: must be standard|full", width)
	}
	return nil
}

// SetUICloseBehavior is kept for callers compiled against the old edit API.
func (c *Config) SetUICloseBehavior(mode string) error {
	return c.SetDesktopCloseBehavior(mode)
}

// SetShowReasoning sets the CLI's default verbose-reasoning preference. When
// true, thinking text is shown in the chat TUI on startup; when false (the
// default), it stays collapsed until the user toggles it with Ctrl+O or
// /verbose.
func (c *Config) SetShowReasoning(on bool) error {
	c.UI.ShowReasoning = on
	return nil
}

// SetProviderThinking updates a provider's provider-specific thinking mode knob.
func (c *Config) SetProviderThinking(name, thinking string) error {
	for i := range c.Providers {
		if c.Providers[i].Name == name {
			c.Providers[i].Thinking = strings.ToLower(strings.TrimSpace(thinking))
			return nil
		}
	}
	return fmt.Errorf("set provider thinking: no provider %q", name)
}

// SetNetwork updates ordinary outbound network proxy settings. Invalid custom
// proxy settings are rejected here so the desktop panel cannot save a config that
// would break provider startup.
func (c *Config) SetNetwork(n NetworkConfig) error {
	n.ProxyMode = netclient.NormalizeMode(n.ProxyMode)
	n.ProxyURL = strings.TrimSpace(n.ProxyURL)
	n.NoProxy = strings.TrimSpace(n.NoProxy)
	n.Proxy.Type = strings.ToLower(strings.TrimSpace(n.Proxy.Type))
	n.Proxy.Server = strings.TrimSpace(n.Proxy.Server)
	n.Proxy.Username = strings.TrimSpace(n.Proxy.Username)
	c.Network = n
	return netclient.Validate(c.NetworkProxySpec())
}

// SetNetworkRetryBudget writes the task-1056 retry-budget lab switch family.
// Boot snapshot: the retry loop reads it once per provider construction, so a
// flip applies on the next session/restart — like every boot-resolved switch.
// Off (the default) keeps every hard-coded retry default byte-for-byte.
func (c *Config) SetNetworkRetryBudget(b RetryBudgetConfig) error {
	if b.MaxRetries < 0 {
		return fmt.Errorf("network.retry_budget.max_retries must be >= 0, got %d", b.MaxRetries)
	}
	if b.DialTimeoutSeconds < 0 {
		return fmt.Errorf("network.retry_budget.dial_timeout_seconds must be >= 0, got %d", b.DialTimeoutSeconds)
	}
	if b.FastBackoffSeconds < 0 {
		return fmt.Errorf("network.retry_budget.fast_backoff_seconds must be >= 0, got %d", b.FastBackoffSeconds)
	}
	if b.WallClockSeconds < 0 {
		return fmt.Errorf("network.retry_budget.wall_clock_seconds must be >= 0, got %d", b.WallClockSeconds)
	}
	c.Network.RetryBudget = b
	return nil
}

// SetNetworkDialGate writes the tl1327 dial-gate family. The gate is on by
// default with built-in defaults; zero fields keep those defaults, disabled
// = true is the full rollback. Bounds keep a mistyped config from either
// disarming the budget (huge caps) or starving normal traffic (tiny ones).
func (c *Config) SetNetworkDialGate(d DialGateConfig) error {
	if d.MaxConcurrentDials < 0 || d.MaxConcurrentDials > 128 {
		return fmt.Errorf("network.dial_gate.max_concurrent_dials must be 0..128 (0 = default), got %d", d.MaxConcurrentDials)
	}
	if d.FailureThreshold < 0 || d.FailureThreshold > 20 {
		return fmt.Errorf("network.dial_gate.failure_threshold must be 0..20 (0 = default), got %d", d.FailureThreshold)
	}
	if d.CooldownSeconds < 0 || d.CooldownSeconds > 600 {
		return fmt.Errorf("network.dial_gate.cooldown_seconds must be 0..600 (0 = default), got %d", d.CooldownSeconds)
	}
	c.Network.DialGate = d
	return nil
}

// ModelRefsProvider reports whether ref targets the named provider. It matches
// both bare provider names ("deepseek") and "provider/model" refs.
func ModelRefsProvider(ref, name string) bool {
	ref = strings.TrimSpace(ref)
	name = strings.TrimSpace(name)
	if ref == "" || name == "" {
		return false
	}
	if ref == name {
		return true
	}
	prov, _, ok := strings.Cut(ref, "/")
	return ok && prov == name
}

func (c *Config) modelRefTargetsProvider(ref, name string) bool {
	if ModelRefsProvider(ref, name) {
		return true
	}
	if e, ok := c.ResolveModel(ref); ok {
		return e.Name == name
	}
	return false
}

// RemoveProvider deletes the named provider. References to the removed provider
// are migrated to the first remaining configured provider when possible. The
// default model is required, so removal is refused when no fallback exists;
// optional planner/subagent refs are cleared instead of being left dangling.
func (c *Config) RemoveProvider(name string) error {
	name = strings.TrimSpace(name)
	idx := -1
	for i := range c.Providers {
		if c.Providers[i].Name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fmt.Errorf("remove provider: no provider %q", name)
	}

	defaultRefsProvider := c.modelRefTargetsProvider(c.DefaultModel, name)
	plannerRefsProvider := c.modelRefTargetsProvider(c.Agent.PlannerModel, name)
	subagentRefsProvider := c.modelRefTargetsProvider(c.Agent.SubagentModel, name)
	subagentModelRefsProvider := map[string]bool{}
	for skill, ref := range c.Agent.SubagentModels {
		if c.modelRefTargetsProvider(ref, name) {
			subagentModelRefsProvider[skill] = true
		}
	}

	fallback := ""
	visionRefsProvider := c.modelRefTargetsProvider(c.Agent.VisionModel, name)
	if defaultRefsProvider || plannerRefsProvider || visionRefsProvider || subagentRefsProvider || len(subagentModelRefsProvider) > 0 {
		fallback = c.providerRemovalFallback(name)
	}
	if defaultRefsProvider && fallback == "" {
		return fmt.Errorf("remove provider: %q is referenced by default_model and no other configured provider exists", name)
	}

	c.Providers = append(c.Providers[:idx], c.Providers[idx+1:]...)

	if defaultRefsProvider {
		c.DefaultModel = fallback
	}
	if plannerRefsProvider {
		c.Agent.PlannerModel = fallback
	}
	if visionRefsProvider {
		c.Agent.VisionModel = ""
	}
	if subagentRefsProvider {
		c.Agent.SubagentModel = fallback
	}
	for skill := range subagentModelRefsProvider {
		if fallback != "" {
			c.Agent.SubagentModels[skill] = fallback
		} else {
			delete(c.Agent.SubagentModels, skill)
		}
	}
	return nil
}

func (c *Config) providerRemovalFallback(name string) string {
	for i := range c.Providers {
		p := &c.Providers[i]
		if p.Name == name || !p.Configured() || len(p.ModelList()) == 0 {
			continue
		}
		return p.Name
	}
	return ""
}

// validateProvider checks the fields a provider can't function without.
func validateProvider(e ProviderEntry) error {
	switch {
	case strings.TrimSpace(e.Name) == "":
		return fmt.Errorf("provider: name is required")
	case strings.TrimSpace(e.Kind) == "":
		return fmt.Errorf("provider %q: kind is required", e.Name)
	case strings.TrimSpace(e.BaseURL) == "":
		return fmt.Errorf("provider %q: base_url is required", e.Name)
	case !providerHasAnyModel(e):
		return fmt.Errorf("provider %q: model is required", e.Name)
	case strings.TrimSpace(e.APIKeyEnv) != "" && !IsValidCredentialKey(e.APIKeyEnv):
		return fmt.Errorf("provider %q: api_key_env %q is not a valid environment variable name", e.Name, e.APIKeyEnv)
	}
	return nil
}

func providerHasAnyModel(e ProviderEntry) bool {
	if strings.TrimSpace(e.Model) != "" {
		return true
	}
	for _, m := range e.Models {
		if strings.TrimSpace(m) != "" {
			return true
		}
	}
	return false
}

// SetPermissionMode sets the writer-fallback mode. Accepts "ask", "allow", or
// "deny" (case-insensitive); anything else errors rather than silently
// defaulting, so a UI surfaces a typo instead of installing a surprising mode.
func (c *Config) SetPermissionMode(mode string) error {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ask", "allow", "deny":
		c.Permissions.Mode = strings.ToLower(strings.TrimSpace(mode))
		return nil
	default:
		return fmt.Errorf("permission mode %q: must be ask|allow|deny", mode)
	}
}

// AddPermissionRule appends a rule ("ToolName" or "ToolName(glob)") to the
// allow / ask / deny list. The rule is validated with the same parser the gate
// uses, and a duplicate is a no-op so a UI can call it idempotently.
func (c *Config) AddPermissionRule(list, rule string) error {
	target, err := c.ruleList(list)
	if err != nil {
		return err
	}
	rule = strings.TrimSpace(rule)
	if _, ok := permission.ParseRule(rule); !ok {
		return fmt.Errorf("invalid permission rule %q (want \"ToolName\" or \"ToolName(glob)\")", rule)
	}
	if slices.Contains(*target, rule) {
		return nil // already present
	}
	*target = append(*target, rule)
	return nil
}

// RemovePermissionRule drops the first exact match of rule from the named list,
// reporting whether anything was removed.
func (c *Config) RemovePermissionRule(list, rule string) (bool, error) {
	target, err := c.ruleList(list)
	if err != nil {
		return false, err
	}
	rule = strings.TrimSpace(rule)
	for i, existing := range *target {
		if existing == rule {
			*target = append((*target)[:i], (*target)[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

// ruleList returns a pointer to the named rule slice so mutators can append to
// it in place. An unknown list name errors.
func (c *Config) ruleList(list string) (*[]string, error) {
	switch strings.ToLower(strings.TrimSpace(list)) {
	case listAllow:
		return &c.Permissions.Allow, nil
	case listAsk:
		return &c.Permissions.Ask, nil
	case listDeny:
		return &c.Permissions.Deny, nil
	default:
		return nil, fmt.Errorf("unknown permission list %q (want allow|ask|deny)", list)
	}
}

// AddSkillPath appends a custom skill root, deduping by its expanded absolute
// path while preserving the caller's original spelling in the config file.
func (c *Config) AddSkillPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("skill path: empty path")
	}
	want := CanonicalSkillPath(path)
	c.removeExcludedSkillPath(want)
	for _, existing := range c.Skills.Paths {
		if CanonicalSkillPath(existing) == want {
			return nil
		}
	}
	c.Skills.Paths = append(c.Skills.Paths, path)
	return nil
}

// RemoveSkillPath removes the first custom skill root matching path after
// expansion and path cleaning. It reports whether anything changed.
func (c *Config) RemoveSkillPath(path string) (bool, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return false, fmt.Errorf("skill path: empty path")
	}
	want := CanonicalSkillPath(path)
	for i, existing := range c.Skills.Paths {
		if CanonicalSkillPath(existing) == want {
			c.Skills.Paths = append(c.Skills.Paths[:i], c.Skills.Paths[i+1:]...)
			return true, nil
		}
	}
	return false, nil
}

// RestoreSkillPath removes a pseudo-deleted skill source from excluded_paths.
func (c *Config) RestoreSkillPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("skill path: empty path")
	}
	want := CanonicalSkillPath(path)
	if want == "" {
		return fmt.Errorf("skill path: empty path")
	}
	c.removeExcludedSkillPath(want)
	return nil
}

// ExcludeSkillPath hides any skill discovery root matching path. This is used by
// UI "remove source" actions for convention roots that are not stored in paths.
func (c *Config) ExcludeSkillPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("skill path: empty path")
	}
	want := CanonicalSkillPath(path)
	if want == "" {
		return fmt.Errorf("skill path: empty path")
	}
	for _, existing := range c.Skills.ExcludedPaths {
		if CanonicalSkillPath(existing) == want {
			return nil
		}
	}
	c.Skills.ExcludedPaths = append(c.Skills.ExcludedPaths, path)
	return nil
}

// SetSkillPathEnabled enables or disables a skill discovery root without
// deleting its configured path. Disabled roots are recorded in excluded_paths
// and can be restored without asking the user to browse for the folder again.
func (c *Config) SetSkillPathEnabled(path string, enabled bool) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return fmt.Errorf("skill path: empty path")
	}
	want := CanonicalSkillPath(path)
	if want == "" {
		return fmt.Errorf("skill path: empty path")
	}
	if enabled {
		c.removeExcludedSkillPath(want)
		return nil
	}
	return c.ExcludeSkillPath(path)
}

func (c *Config) removeExcludedSkillPath(want string) {
	next := c.Skills.ExcludedPaths[:0]
	for _, existing := range c.Skills.ExcludedPaths {
		if CanonicalSkillPath(existing) != want {
			next = append(next, existing)
		}
	}
	c.Skills.ExcludedPaths = next
}

// SetSkillEnabled persists a per-skill enable/disable preference. Skills are
// enabled by default; disabling records the name, enabling removes it.
func (c *Config) SetSkillEnabled(name string, enabled bool) error {
	name = strings.TrimSpace(name)
	key := SkillNameKey(name)
	if key == "" {
		return fmt.Errorf("skill name %q: use letters, digits, '_', '-', '.', 1-64 chars, starting alphanumeric", name)
	}
	next := c.DisabledSkillNames()
	idx := -1
	for i, existing := range next {
		if SkillNameKey(existing) == key {
			idx = i
			break
		}
	}
	if enabled {
		if idx >= 0 {
			next = append(next[:idx], next[idx+1:]...)
		}
		c.Skills.DisabledSkills = next
		return nil
	}
	if idx < 0 {
		next = append(next, name)
	}
	c.Skills.DisabledSkills = next
	return nil
}

// SetSkillImplicitInvocation controls whether skills are exposed to the model
// for automatic discovery and invocation. Explicit /skill commands remain
// available regardless of this setting.
func (c *Config) SetSkillImplicitInvocation(enabled bool) {
	c.Skills.DisableImplicitInvocation = !enabled
}

// CanonicalSkillPath expands env vars, ~ and relative segments to an absolute
// cleaned path for comparing skill roots. On Windows it folds case so paths that
// differ only in casing dedupe. Use only for comparison, never as stored config.
func CanonicalSkillPath(path string) string {
	path = ExpandVars(strings.TrimSpace(path))
	if strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, path[2:])
		}
	} else if path == "~" {
		if home, err := os.UserHomeDir(); err == nil {
			path = home
		}
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	// Resolve existing paths before cleaning so Windows 8.3 short names and
	// long names compare identically. A missing configured path still falls
	// back to the absolute lexical form used for persistence and diagnostics.
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

// UpsertPlugin adds e, or replaces an MCP server with the same name (preserving
// position). The transport-specific required fields are validated: stdio needs
// a command, http/sse need a url.
func (c *Config) UpsertPlugin(e PluginEntry) error {
	e, _ = NormalizePluginCommandLine(e)
	if err := validatePlugin(e); err != nil {
		return err
	}
	for i := range c.Plugins {
		if c.Plugins[i].Name == e.Name {
			c.Plugins[i] = e
			return nil
		}
	}
	c.Plugins = append(c.Plugins, e)
	return nil
}

// RemovePlugin deletes the named MCP server, reporting whether it was present.
func (c *Config) RemovePlugin(name string) bool {
	for i := range c.Plugins {
		if c.Plugins[i].Name == name {
			c.Plugins = append(c.Plugins[:i], c.Plugins[i+1:]...)
			return true
		}
	}
	return false
}

// ClearPluginAuthentication removes locally stored auth-like material for one
// MCP server while keeping the server entry itself. It intentionally leaves
// non-auth config (command, URL host/path, ordinary env/header keys, tier) alone.
func (c *Config) ClearPluginAuthentication(name string) (PluginEntry, bool, error) {
	for i := range c.Plugins {
		if c.Plugins[i].Name != name {
			continue
		}
		headers, env, url, changed := mcpdiag.ClearAuthConfig(c.Plugins[i].Headers, c.Plugins[i].Env, c.Plugins[i].URL)
		c.Plugins[i].Headers = headers
		c.Plugins[i].Env = env
		c.Plugins[i].URL = url
		return c.Plugins[i], changed, nil
	}
	return PluginEntry{}, false, fmt.Errorf("clear plugin authentication: no plugin %q", name)
}

// ClearPluginAuthenticationInSource clears auth material in the file that actually
// owns the MCP server. Load() merges user/project TOML and project .mcp.json into
// one Config, so callers must not mutate that merged view and Save() it back: a
// .mcp.json-only server would otherwise be serialized into reasonix.toml or the
// user config. Source priority mirrors Load(): project TOML, user TOML, then the
// project .mcp.json entry if TOML did not define that server.
func ClearPluginAuthenticationInSource(name string) (PluginEntry, bool, string, error) {
	return ClearPluginAuthenticationInSourceForRoot(".", name)
}

// ClearPluginAuthenticationInSourceForRoot clears auth material in the source
// that owns name for the supplied workspace. The root is explicit so a desktop
// action cannot drift to another project's reasonix.toml or .mcp.json after the
// user switches tabs while the action is waiting on a lifecycle lock.
func ClearPluginAuthenticationInSourceForRoot(root, name string) (PluginEntry, bool, string, error) {
	resolvedRoot := resolveRoot(root)
	projectTOML := "reasonix.toml"
	projectMCPJSON := mcpJSONFile
	if resolvedRoot != "." {
		projectTOML = filepath.Join(resolvedRoot, "reasonix.toml")
		projectMCPJSON = filepath.Join(resolvedRoot, mcpJSONFile)
	}
	lockPaths := append([]string{}, userConfigCandidatePaths()...)
	lockPaths = append(lockPaths, projectTOML, projectMCPJSON)
	if legacy := legacyConfigPath(); strings.TrimSpace(legacy) != "" {
		lockPaths = append(lockPaths, legacy)
	}
	unlock, err := lockConfigFilesEdits(lockPaths...)
	if err != nil {
		return PluginEntry{}, false, "", fmt.Errorf("clear plugin authentication: %w", err)
	}
	defer unlock()

	cfg, err := LoadForRootReadOnly(root)
	if err != nil {
		return PluginEntry{}, false, "", err
	}
	entry, found := pluginEntryByName(cfg.Plugins, strings.TrimSpace(name))
	if !found {
		return PluginEntry{}, false, "", fmt.Errorf("clear plugin authentication: no plugin %q", name)
	}
	path := MCPConfigPathForEntry(root, entry)
	if entry.Source != MCPSourceProjectMCPJSON {
		cfg, err := LoadForEditReadOnlyStrict(path)
		if err != nil {
			return PluginEntry{}, false, path, err
		}
		updated, changed, err := cfg.ClearPluginAuthentication(name)
		if err != nil {
			return PluginEntry{}, false, path, err
		}
		if changed {
			if err := cfg.SaveTo(path); err != nil {
				return PluginEntry{}, false, path, err
			}
		}
		return updated, changed, path, nil
	}
	updated, changed, err := clearMCPJSONAuthentication(path, name)
	if err != nil {
		return PluginEntry{}, false, "", err
	}
	return updated, changed, path, nil
}

func pluginTOMLSourcePathForRoot(root, name string) string {
	projectTOML := "reasonix.toml"
	if resolved := resolveRoot(root); resolved != "." {
		projectTOML = filepath.Join(resolved, "reasonix.toml")
	}
	paths := append([]string{projectTOML}, userConfigCandidatePaths()...)
	for _, path := range paths {
		if strings.TrimSpace(path) == "" {
			continue
		}
		cfg := LoadForEdit(path)
		for _, p := range cfg.Plugins {
			if p.Name == name {
				return path
			}
		}
	}
	return ""
}

// MCPConfigPathForEntry returns the writable config file that owns entry.
// Runtime configuration is merged by name, so callers must use provenance
// instead of saving the merged Config back to whichever file happens to have
// the highest priority.
func MCPConfigPathForEntry(root string, entry PluginEntry) string {
	resolvedRoot := resolveRoot(root)
	projectTOML := "reasonix.toml"
	projectMCPJSON := mcpJSONFile
	if resolvedRoot != "." {
		projectTOML = filepath.Join(resolvedRoot, "reasonix.toml")
		projectMCPJSON = filepath.Join(resolvedRoot, mcpJSONFile)
	}
	switch entry.Source {
	case MCPSourceProjectConfig:
		return projectTOML
	case MCPSourceProjectMCPJSON:
		return projectMCPJSON
	case MCPSourceUserConfig:
		for _, path := range userConfigCandidatePaths() {
			cfg := LoadForEditWithoutCredentials(path)
			if _, ok := pluginEntryByName(cfg.Plugins, entry.Name); ok {
				return path
			}
		}
		return UserConfigPath()
	case MCPSourceLegacyUser:
		return legacyConfigPath()
	case MCPSourcePluginPackage:
		return ""
	}
	if path := pluginTOMLSourcePathForRoot(root, entry.Name); path != "" {
		return path
	}
	if _, found, err := LoadMCPJSONPlugin(projectMCPJSON, entry.Name); err == nil && found {
		return projectMCPJSON
	}
	return UserConfigPath()
}

// UpsertPluginInSourceForRoot writes entry back to its owning scope. New and
// legacy user entries are normalized into the current user-global config;
// project entries remain in their original project file.
func UpsertPluginInSourceForRoot(root string, entry PluginEntry) (string, error) {
	path := MCPConfigPathForEntry(root, entry)
	switch entry.Source {
	case MCPSourceProjectMCPJSON:
		unlock, err := LockConfigFileEdits(path)
		if err != nil {
			return path, err
		}
		defer unlock()
		if _, err := UpsertMCPJSONPlugin(path, entry); err != nil {
			return path, err
		}
		return path, nil
	case MCPSourcePluginPackage:
		return "", fmt.Errorf("MCP server %q is managed by an installed plugin package", entry.Name)
	case MCPSourceProjectConfig:
		// Keep the project path selected above.
	default:
		path = UserConfigPath()
		if strings.TrimSpace(path) == "" {
			return "", fmt.Errorf("cannot resolve user config path")
		}
		entry.Source = MCPSourceUserConfig
	}

	unlock, err := LockConfigFileEdits(path)
	if err != nil {
		return path, err
	}
	defer unlock()
	cfg, err := LoadForEditReadOnlyStrict(path)
	if err != nil {
		return path, err
	}
	if err := cfg.UpsertPlugin(entry); err != nil {
		return path, err
	}
	return path, cfg.SaveTo(path)
}

// InstallUserPluginForRoot persists an explicit global MCP install together
// with its durable activation state. All config sources that can shadow the
// global declaration stay locked through conflict detection, save, activation,
// and any rollback, so a failed activation write cannot remove or overwrite a
// concurrent config update.
func InstallUserPluginForRoot(root string, entry PluginEntry, forceEnable bool) (string, error) {
	entry.Source = MCPSourceUserConfig
	unlock, err := LockConfigFilesEdits(mcpConfigSourcePathsForRoot(root)...)
	if err != nil {
		return "", fmt.Errorf("install MCP server: %w", err)
	}
	defer unlock()

	effective, err := LoadForRootReadOnly(root)
	if err != nil {
		return "", err
	}
	for _, configured := range effective.Plugins {
		if configured.Name != entry.Name {
			continue
		}
		if configured.Source != MCPSourceUserConfig && configured.Source != MCPSourceLegacyUser {
			return "", fmt.Errorf(
				"MCP server %q is already configured by %s; edit or remove that declaration before installing a global server with the same name",
				entry.Name,
				configured.Source,
			)
		}
		break
	}

	path := UserConfigPath()
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("cannot resolve user config path")
	}
	cfg, err := LoadForEditReadOnlyStrict(path)
	if err != nil {
		return path, err
	}
	previous, hadPrevious := pluginEntryByName(cfg.Plugins, entry.Name)
	if err := cfg.UpsertPlugin(entry); err != nil {
		return path, err
	}
	if err := cfg.SaveTo(path); err != nil {
		return path, err
	}

	store := DefaultMCPActivationStore()
	var activationErr error
	if forceEnable {
		activationErr = store.SetServerEnabled(entry, root, true)
	} else {
		activationErr = store.ClearServer(entry, root)
	}
	if activationErr == nil {
		return path, nil
	}

	var restoreErr error
	if hadPrevious {
		restoreErr = cfg.UpsertPlugin(previous)
	} else {
		cfg.RemovePlugin(entry.Name)
	}
	if restoreErr == nil {
		restoreErr = cfg.SaveTo(path)
	}
	if restoreErr != nil {
		restoreErr = fmt.Errorf("restore MCP server config: %w", restoreErr)
	}
	return path, errors.Join(activationErr, restoreErr)
}

// RemovePluginFromSourceForRoot removes exactly the declaration represented by
// entry. Lower-priority same-name declarations are intentionally preserved so
// they can become effective after a project override is removed.
func RemovePluginFromSourceForRoot(root string, entry PluginEntry) (bool, string, error) {
	path := MCPConfigPathForEntry(root, entry)
	if entry.Source == MCPSourcePluginPackage {
		return false, "", fmt.Errorf("MCP server %q is managed by an installed plugin package", entry.Name)
	}
	if strings.TrimSpace(path) == "" {
		return false, "", nil
	}
	unlock, err := LockConfigFileEdits(path)
	if err != nil {
		return false, path, err
	}
	defer unlock()
	return removePluginFromSourceForRootLocked(entry, path)
}

// removePluginFromSourceForRootLocked removes exactly one source declaration
// while the caller holds that source's config edit lock.
func removePluginFromSourceForRootLocked(entry PluginEntry, path string) (bool, string, error) {
	switch entry.Source {
	case MCPSourceProjectMCPJSON:
		removed, err := RemoveMCPJSONPlugin(path, entry.Name)
		return removed, path, err
	case MCPSourcePluginPackage:
		return false, "", fmt.Errorf("MCP server %q is managed by an installed plugin package", entry.Name)
	case MCPSourceLegacyUser:
		edit, changed, err := planLegacyMCPDisable(path, entry.Name)
		if err != nil || !changed {
			return false, path, err
		}
		if err := applyConfigSourceEdits([]configSourceEdit{edit}); err != nil {
			return false, path, err
		}
		return true, path, nil
	}
	cfg, err := LoadForEditReadOnlyStrict(path)
	if err != nil {
		return false, path, err
	}
	if !cfg.RemovePlugin(entry.Name) {
		return false, path, nil
	}
	if err := cfg.SaveTo(path); err != nil {
		return false, path, err
	}
	return true, path, nil
}

// RemovePluginFromEffectiveSourceForRoot removes only the declaration currently
// selected by the project-over-global precedence rules.
func RemovePluginFromEffectiveSourceForRoot(root, name string) (PluginEntry, bool, string, error) {
	unlock, err := LockConfigFilesEdits(mcpConfigSourcePathsForRoot(root)...)
	if err != nil {
		return PluginEntry{}, false, "", fmt.Errorf("remove effective MCP server: %w", err)
	}
	defer unlock()

	cfg, err := LoadForRootReadOnly(root)
	if err != nil {
		return PluginEntry{}, false, "", err
	}
	entry, found := pluginEntryByName(cfg.Plugins, strings.TrimSpace(name))
	if !found {
		return PluginEntry{}, false, "", nil
	}
	path := MCPConfigPathForEntry(root, entry)
	removed, path, err := removePluginFromSourceForRootLocked(entry, path)
	return entry, removed, path, err
}

// mcpConfigSourcePathsForRoot returns every writable source whose precedence can
// decide which declaration is effective. A source-selection operation must lock
// all of them before loading, otherwise another process can add a higher-priority
// declaration after the load and turn a "remove effective" action into a removal
// of a now-shadowed source.
func mcpConfigSourcePathsForRoot(root string) []string {
	resolvedRoot := resolveRoot(root)
	projectTOML := "reasonix.toml"
	projectMCPJSON := mcpJSONFile
	if resolvedRoot != "." {
		projectTOML = filepath.Join(resolvedRoot, "reasonix.toml")
		projectMCPJSON = filepath.Join(resolvedRoot, mcpJSONFile)
	}
	paths := append([]string{}, userConfigCandidatePaths()...)
	paths = append(paths, projectTOML, projectMCPJSON)
	if legacy := legacyConfigPath(); strings.TrimSpace(legacy) != "" {
		paths = append(paths, legacy)
	}
	return paths
}

type configSourceEdit struct {
	path         string
	resolvedPath string
	before       []byte
	perm         os.FileMode
	write        func() error
}

func newConfigSourceEdit(path string, write func() error) (configSourceEdit, error) {
	userOwned := isUserConfigPath(path) || samePath(path, legacyConfigPath())
	resolved, err := resolveConfigAccessPath(path, userOwned)
	if err != nil {
		return configSourceEdit{}, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return configSourceEdit{}, err
	}
	before, err := os.ReadFile(resolved)
	if err != nil {
		return configSourceEdit{}, err
	}
	return configSourceEdit{
		path:         path,
		resolvedPath: resolved,
		before:       before,
		perm:         info.Mode().Perm(),
		write:        write,
	}, nil
}

func applyConfigSourceEdits(edits []configSourceEdit) error {
	for i := range edits {
		if err := edits[i].write(); err != nil {
			var rollbackErrs []error
			for j := i; j >= 0; j-- {
				if rollbackErr := fileutil.AtomicWriteFile(edits[j].resolvedPath, edits[j].before, edits[j].perm); rollbackErr != nil {
					rollbackErrs = append(rollbackErrs, fmt.Errorf("restore %s: %w", edits[j].path, rollbackErr))
				}
			}
			if rollbackErr := errors.Join(rollbackErrs...); rollbackErr != nil {
				return errors.Join(err, fmt.Errorf("roll back MCP config removal: %w", rollbackErr))
			}
			return err
		}
	}
	return nil
}

func planTOMLPluginRemoval(path, name string) (configSourceEdit, bool, error) {
	_, exists, err := statConfigPath(path)
	if err != nil {
		return configSourceEdit{}, false, err
	}
	if !exists {
		return configSourceEdit{}, false, nil
	}
	cfg := Default()
	if err := mergeFile(cfg, path); err != nil {
		return configSourceEdit{}, false, err
	}
	normalizeConfigForEdit(cfg)
	if !cfg.RemovePlugin(name) {
		return configSourceEdit{}, false, nil
	}
	edit, err := newConfigSourceEdit(path, func() error { return cfg.SaveTo(path) })
	return edit, err == nil, err
}

func planMCPJSONPluginRemoval(path, name string) (configSourceEdit, bool, error) {
	resolved, exists, err := statConfigPath(path)
	if err != nil {
		return configSourceEdit{}, false, err
	}
	if !exists {
		return configSourceEdit{}, false, nil
	}
	root, servers, err := readMCPJSONRaw(resolved)
	if err != nil {
		return configSourceEdit{}, false, err
	}
	if _, ok := servers[name]; !ok {
		return configSourceEdit{}, false, nil
	}
	delete(servers, name)
	edit, err := newConfigSourceEdit(path, func() error { return writeMCPJSONServers(resolved, root, servers) })
	return edit, err == nil, err
}

func planLegacyMCPDisable(path, name string) (configSourceEdit, bool, error) {
	if strings.TrimSpace(path) == "" {
		return configSourceEdit{}, false, nil
	}
	resolved, err := resolveConfigAccessPath(path, true)
	if err != nil {
		return configSourceEdit{}, false, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		if os.IsNotExist(err) {
			return configSourceEdit{}, false, nil
		}
		return configSourceEdit{}, false, err
	}
	data, err := fileencoding.ReadFileUTF8(resolved)
	if err != nil {
		return configSourceEdit{}, false, err
	}
	var root map[string]json.RawMessage
	var view struct {
		MCP         []string                   `json:"mcp"`
		MCPServers  map[string]json.RawMessage `json:"mcpServers"`
		MCPDisabled []string                   `json:"mcpDisabled"`
	}
	if err := json.Unmarshal(data, &root); err != nil {
		return configSourceEdit{}, false, nil
	}
	if err := json.Unmarshal(data, &view); err != nil {
		return configSourceEdit{}, false, nil
	}

	foundNamed := false
	changed := false
	filtered := make([]string, 0, len(view.MCP))
	for i, raw := range view.MCP {
		entry, ok := parseLegacyMCPSpec(raw)
		if !ok {
			filtered = append(filtered, raw)
			continue
		}
		effectiveName := entry.Name
		if effectiveName == "" {
			effectiveName = anonymousMCPName(i)
		}
		if effectiveName != name {
			filtered = append(filtered, raw)
			continue
		}
		if entry.Name == "" {
			changed = true
			continue
		}
		foundNamed = true
		filtered = append(filtered, raw)
	}
	if _, ok := view.MCPServers[name]; ok {
		foundNamed = true
	}
	if foundNamed && !containsString(view.MCPDisabled, name) {
		view.MCPDisabled = append(view.MCPDisabled, name)
		changed = true
	}
	if !changed {
		return configSourceEdit{}, false, nil
	}
	if len(filtered) != len(view.MCP) {
		raw, marshalErr := json.Marshal(filtered)
		if marshalErr != nil {
			return configSourceEdit{}, false, marshalErr
		}
		root["mcp"] = raw
	}
	disabledRaw, err := json.Marshal(view.MCPDisabled)
	if err != nil {
		return configSourceEdit{}, false, err
	}
	root["mcpDisabled"] = disabledRaw
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return configSourceEdit{}, false, err
	}
	out = append(out, '\n')
	edit, err := newConfigSourceEdit(path, func() error {
		return fileutil.AtomicWriteFile(resolved, out, info.Mode().Perm())
	})
	return edit, err == nil, err
}

// RemovePluginFromSourcesForRoot removes an MCP server from every writable
// config source that can contribute it for root. Removing all matching TOML
// declarations prevents a lower-priority duplicate from reappearing after the
// higher-priority entry is deleted. Every edit is planned before the first write,
// and legacy JSON receives a disable marker for older Reasonix versions.
func RemovePluginFromSourcesForRoot(root, name string) (bool, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return false, fmt.Errorf("remove MCP server: name is required")
	}

	userPaths := userConfigCandidatePaths()
	resolvedRoot := resolveRoot(root)
	projectTOML := "reasonix.toml"
	if resolvedRoot != "." {
		projectTOML = filepath.Join(resolvedRoot, "reasonix.toml")
	}
	isUserPath := false
	for _, path := range userPaths {
		if samePath(path, projectTOML) {
			isUserPath = true
			break
		}
	}
	mcpPath := mcpJSONFile
	if resolvedRoot != "." {
		mcpPath = filepath.Join(resolvedRoot, mcpJSONFile)
	}
	legacyPath := legacyConfigPath()
	lockPaths := append([]string{}, userPaths...)
	if !isUserPath {
		lockPaths = append(lockPaths, projectTOML)
	}
	lockPaths = append(lockPaths, mcpPath)
	if legacyPath != "" {
		lockPaths = append(lockPaths, legacyPath)
	}
	unlock, err := lockConfigFilesEdits(lockPaths...)
	if err != nil {
		return false, fmt.Errorf("remove MCP server: %w", err)
	}
	defer unlock()

	var edits []configSourceEdit
	planTOML := func(path string) error {
		edit, changed, err := planTOMLPluginRemoval(path, name)
		if err != nil {
			return err
		}
		if changed {
			edits = append(edits, edit)
		}
		return nil
	}
	for _, path := range userPaths {
		if err := planTOML(path); err != nil {
			return false, err
		}
	}
	if !isUserPath {
		if err := planTOML(projectTOML); err != nil {
			return false, err
		}
	}

	mcpEdit, changed, err := planMCPJSONPluginRemoval(mcpPath, name)
	if err != nil {
		return false, err
	}
	if changed {
		edits = append(edits, mcpEdit)
	}
	legacyEdit, changed, err := planLegacyMCPDisable(legacyPath, name)
	if err != nil {
		return false, err
	}
	if changed {
		edits = append(edits, legacyEdit)
	}
	if len(edits) == 0 {
		return false, nil
	}
	if err := applyConfigSourceEdits(edits); err != nil {
		return false, err
	}
	return true, nil
}

// validatePlugin checks a plugin entry by transport. An empty Type means stdio.
func validatePlugin(e PluginEntry) error {
	if strings.TrimSpace(e.Name) == "" {
		return fmt.Errorf("plugin: name is required")
	}
	if e.StartupTimeoutSeconds < 0 {
		return fmt.Errorf("plugin %q: startup_timeout_seconds must be >= 0", e.Name)
	}
	if e.CallTimeoutSeconds < 0 {
		return fmt.Errorf("plugin %q: call_timeout_seconds must be >= 0", e.Name)
	}
	for name, sec := range e.ToolTimeoutSeconds {
		if strings.TrimSpace(name) == "" {
			return fmt.Errorf("plugin %q: tool_timeout_seconds contains an empty tool name", e.Name)
		}
		if sec < 0 {
			return fmt.Errorf("plugin %q: tool_timeout_seconds[%q] must be >= 0", e.Name, name)
		}
	}
	switch strings.ToLower(strings.TrimSpace(e.Type)) {
	case "", "stdio":
		if strings.TrimSpace(e.Command) == "" {
			return fmt.Errorf("plugin %q: command is required for a stdio server", e.Name)
		}
	case "http", "sse", "streamable-http":
		if strings.TrimSpace(e.URL) == "" {
			return fmt.Errorf("plugin %q: url is required for a %s server", e.Name, e.Type)
		}
	default:
		return fmt.Errorf("plugin %q: unknown type %q (want stdio|http|sse)", e.Name, e.Type)
	}
	return nil
}

// SaveTo writes the configuration to path as annotated TOML, atomically: it
// writes a sibling temp file then renames, so a crash mid-write can't leave a
// half-written reasonix.toml that fails to parse on next load. Parent directories
// are created as needed.
//
// For project configs (./reasonix.toml) the write is incremental: only sections
// and fields that differ from built-in defaults are written, so the file never
// accumulates fields that override the user's global config. User configs still
// write the full annotated template since they are the user's own settings store.
func (c *Config) SaveTo(path string) error {
	if c == nil {
		return fmt.Errorf("save config: nil config")
	}
	if c.editLoadErr != nil {
		return fmt.Errorf("save config loaded from %q: %w", path, c.editLoadErr)
	}
	scope := renderScopeForPath(path)
	if scope == RenderScopeUser {
		if err := currentUserConfigEditLockError(); err != nil {
			return fmt.Errorf("save user config: %w", err)
		}
	}
	resolved, err := resolveConfigAccessPath(path, scope == RenderScopeUser)
	if err != nil {
		return err
	}
	if scope == RenderScopeProject {
		return c.saveProjectIncrementalResolved(path, resolved)
	}
	return writeConfigFileResolved(resolved, RenderTOMLForScope(c, scope), configFilePerm(path))
}

func (c *Config) SaveToScope(path string, scope RenderScope) error {
	if c == nil {
		return fmt.Errorf("save config: nil config")
	}
	if c.editLoadErr != nil {
		return fmt.Errorf("save config loaded from %q: %w", path, c.editLoadErr)
	}
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("save: empty config path")
	}
	userConfig := scope == RenderScopeUser || (scope == RenderScopeFull && isUserConfigPath(path))
	if userConfig {
		if err := currentUserConfigEditLockError(); err != nil {
			return fmt.Errorf("save user config: %w", err)
		}
	}
	resolved, err := resolveConfigAccessPath(path, userConfig)
	if err != nil {
		return err
	}
	return writeConfigFileResolved(resolved, RenderTOMLForScope(c, scope), configFilePerm(path))
}

func (c *Config) saveProjectIncrementalResolved(logicalPath, resolvedPath string) error {
	raw, err := fileencoding.ReadFileUTF8(resolvedPath)
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		raw = nil
	}

	body := string(raw)
	isNew := body == ""

	if isNew {
		return writeConfigFileResolved(resolvedPath, RenderTOMLForScope(c, RenderScopeProject), configFilePerm(logicalPath))
	}

	delta := RenderTOMLProjectDelta(c)
	if tomlBodyHasTopLevelKey(body, "config_version") && !tomlBodyHasTopLevelKey(delta, "config_version") {
		delta = fmt.Sprintf("config_version = %d\n", configVersion(c)) + delta
	}
	removePlugins := len(tomlPluginsForScope(c.Plugins, RenderScopeProject)) == 0 && tomlBodyHasSection(body, "plugins")
	removeSandboxBash := shouldRemoveIneffectiveProjectSandboxBash(body, c)
	removeSkills := projectSkillsKeysToRemove(body, c)
	_, hasLegacyDesktopAutoGuard := tomlSectionKeyValue(body, "desktop", "default_auto_recovery_checkpoint")
	_, hasRetiredAgentAutoGuard := tomlSectionKeyValue(body, "agent", "auto_recovery_checkpoint")
	removeRetiredAutoGuard := hasLegacyDesktopAutoGuard || hasRetiredAgentAutoGuard
	writeProviderAccess := c.Desktop.ProviderAccess != nil
	if strings.TrimSpace(delta) == "" && !removePlugins && !removeSandboxBash && !removeSkills && !removeRetiredAutoGuard && !writeProviderAccess {
		return nil // no changes to write
	}

	// Parse delta into section blocks and merge each into body
	if strings.TrimSpace(delta) != "" {
		body = mergeTOMLDelta(body, delta)
	}
	if removePlugins {
		body = removeTOMLSection(body, "plugins")
	}
	if removeSandboxBash {
		body = removeTOMLSectionKey(body, "sandbox", "bash")
	}
	if removeSkills {
		body = cleanupProjectSkillsKeys(body, c)
	}
	if removeRetiredAutoGuard {
		body = removeTOMLSectionKey(body, "desktop", "default_auto_recovery_checkpoint")
		body = removeTOMLSectionKey(body, "agent", "auto_recovery_checkpoint")
	}
	if writeProviderAccess {
		body = upsertTOMLSectionKey(body, "desktop", "provider_access", "provider_access = "+renderStringArray(c.Desktop.ProviderAccess))
	}
	return writeConfigFileResolved(resolvedPath, body, configFilePerm(logicalPath))
}

// projectSkillsKeysToRemove reports whether an existing project [skills]
// section contains a field whose current edit value is the built-in default.
// Project saves are incremental, so an empty RenderTOMLProjectDelta cannot
// remove a stale override without this explicit cleanup pass.
func projectSkillsKeysToRemove(body string, c *Config) bool {
	if c == nil || !tomlBodyHasSection(body, "skills") {
		return false
	}
	for _, key := range projectSkillKeys {
		if projectSkillKeyIsDefault(c, key) {
			if _, ok := tomlSectionKeyValue(body, "skills", key); ok {
				return true
			}
		}
	}
	return false
}

var projectSkillKeys = [...]string{"paths", "excluded_paths", "disabled_skills", "disable_implicit_invocation", "max_depth"}

func projectSkillKeyIsDefault(c *Config, key string) bool {
	if c != nil && c.keepsProjectSkillKey(key) {
		return false
	}
	switch key {
	case "paths":
		return len(c.Skills.Paths) == 0
	case "excluded_paths":
		return len(c.Skills.ExcludedPaths) == 0
	case "disabled_skills":
		return len(c.Skills.DisabledSkills) == 0
	case "disable_implicit_invocation":
		return !c.Skills.DisableImplicitInvocation
	case "max_depth":
		return c.Skills.MaxDepth == 0
	default:
		return false
	}
}

func cleanupProjectSkillsKeys(body string, c *Config) string {
	if c == nil {
		return body
	}
	for _, key := range projectSkillKeys {
		if projectSkillKeyIsDefault(c, key) {
			body = removeTOMLSectionKey(body, "skills", key)
		}
	}
	return body
}

func shouldRemoveIneffectiveProjectSandboxBash(body string, c *Config) bool {
	if c == nil || runtimeGOOS != "windows" {
		return false
	}
	if c.BashMode() != "off" {
		return false
	}
	value, ok := tomlSectionKeyValue(body, "sandbox", "bash")
	return ok && tomlStringLiteralEquals(value, "enforce")
}

// mergeTOMLDelta parses delta into named TOML blocks and merges each into body
// via replaceTOMLSection. Consecutive array-of-tables entries ([[plugins]],
// [[providers]]) with the same name are merged into a single block so the
// replacement doesn't lose entries.
func mergeTOMLDelta(body, delta string) string {
	lines := strings.Split(delta, "\n")
	type section struct {
		name    string
		content string
		isArray bool
	}
	var topLevel strings.Builder
	var sections []section
	var curName string
	var curBuf strings.Builder
	curIsArray := false

	flush := func() {
		if curName == "" {
			return
		}
		content := curBuf.String()
		if curIsArray && len(sections) > 0 && sections[len(sections)-1].isArray && sections[len(sections)-1].name == curName {
			sections[len(sections)-1].content += content
		} else {
			sections = append(sections, section{curName, content, curIsArray})
		}
		curBuf.Reset()
	}

	for _, line := range lines {
		if name, isArray, ok := tomlEditSectionHeader(line); ok {
			flush()
			curName = name
			curIsArray = isArray
			curBuf.WriteString(line + "\n")
			continue
		}
		if curName != "" {
			curBuf.WriteString(line + "\n")
			continue
		}
		if strings.TrimSpace(line) != "" {
			topLevel.WriteString(line + "\n")
		}
	}
	flush()

	if top := strings.TrimSpace(topLevel.String()); top != "" {
		body = mergeTOMLTopLevelFields(body, top+"\n")
	}
	for _, s := range sections {
		body = replaceTOMLSection(body, s.name, s.content)
	}
	return body
}

func mergeTOMLTopLevelFields(body, fields string) string {
	for line := range strings.SplitSeq(fields, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, ok := tomlTopLevelKey(line)
		if !ok {
			continue
		}
		body = replaceTOMLTopLevelField(body, key, line+"\n")
	}
	return body
}

// SaveMinimalProjectReasoningLanguage writes a new project config that only
// overrides [agent].reasoning_language.
func SaveMinimalProjectReasoningLanguage(path, lang string) (string, error) {
	cfg := Default()
	if err := cfg.SetReasoningLanguage(lang); err != nil {
		return "", err
	}
	body := fmt.Sprintf(`# Reasonix project configuration.
# Project-local overrides are merged over the user config.

[agent]
reasoning_language = %q
`, cfg.ReasoningLanguage())
	return cfg.ReasoningLanguage(), writeConfigFile(path, body)
}

// SaveMinimalProjectCompactRatio writes a new project config that only
// overrides [agent].compact_ratio.
func SaveMinimalProjectCompactRatio(path string, ratio float64) (float64, error) {
	cfg := Default()
	if err := cfg.SetCompactRatio(ratio); err != nil {
		return 0, err
	}
	body := fmt.Sprintf(`# Reasonix project configuration.
# Project-local overrides are merged over the user config.

[agent]
compact_ratio = %s
`, formatFloat(cfg.Agent.CompactRatio))
	return cfg.Agent.CompactRatio, writeConfigFile(path, body)
}

func writeConfigFile(path, body string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("save: empty config path")
	}
	return atomicWriteToConfigFile(path, body, configFilePerm(path))
}

func writeConfigFileResolved(path, body string, perm os.FileMode) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("save: empty config path")
	}
	return fileutil.AtomicWriteFile(path, []byte(body), perm)
}

// atomicWriteToConfigFile resolves the path once and writes only the validated
// final target. This preserves valid links and fails closed for broken user
// links or project links that escape their project root.
func atomicWriteToConfigFile(path, body string, perm os.FileMode) error {
	resolved, err := resolveConfigReadPath(path)
	if err != nil {
		return err
	}
	if err := fileutil.AtomicWriteFile(resolved, []byte(body), perm); err != nil {
		return fmt.Errorf("write symlink target %q: %w", resolved, err)
	}
	return nil
}

func configFilePerm(path string) os.FileMode {
	if isUserConfigPath(path) {
		return 0o600
	}
	return 0o644
}

// WritePermissionsAllow updates only permissions.allow in a TOML file. All
// other permission policy fields and unrelated content remain byte-for-byte
// unchanged. Callers must validate and lock the latest file across their full
// read-modify-write transaction before calling this function.
func WritePermissionsAllow(path string, allow []string) error {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("write permissions: empty config path")
	}

	resolved, exists, err := statConfigPath(path)
	if err != nil {
		return err
	}
	var raw []byte
	if exists {
		raw, err = fileencoding.ReadFileUTF8(resolved)
		if err != nil {
			return err
		}
	} else {
		raw = nil
	}

	body := string(raw)
	if body == "" {
		body = fmt.Sprintf("[permissions]\nallow = %s\n", renderStringArray(allow))
	} else {
		body = upsertTOMLSectionKey(body, "permissions", "allow", "allow = "+renderStringArray(allow))
	}

	var candidate Config
	if _, err := toml.Decode(body, &candidate); err != nil {
		return fmt.Errorf("write permissions: validate updated config: %w", err)
	}
	if !slices.Equal(candidate.Permissions.Allow, allow) {
		return fmt.Errorf("write permissions: validate updated allow: got %v, want %v", candidate.Permissions.Allow, allow)
	}
	return writeConfigFileResolved(resolved, body, configFilePerm(path))
}

// replaceTOMLSection replaces the content of a named TOML section (including
// its header line) with newContent. It handles both [section] and [[section]]
// array-of-tables headers. If the section doesn't exist, newContent is appended
// at the end.
func replaceTOMLSection(body, sectionName, newContent string) string {
	spans := tomlLineSpans(body)
	structural := tomlStructuralLineMask(spans)
	arrayIdx := -1
	for i, span := range spans {
		if !structural[i] {
			continue
		}
		name, isArray, ok := tomlEditSectionHeader(span.text)
		if ok && isArray && name == sectionName {
			arrayIdx = i
			break
		}
	}
	if arrayIdx >= 0 {
		start := spans[arrayIdx].start
		end := len(body)
		for i := arrayIdx + 1; i < len(spans); i++ {
			if !structural[i] {
				continue
			}
			name, isArray, ok := tomlEditSectionHeader(spans[i].text)
			if !ok {
				continue
			}
			if (isArray && name == sectionName) || strings.HasPrefix(name, sectionName+".") {
				continue
			}
			end = spans[i].start
			break
		}
		return body[:start] + strings.TrimRight(newContent, "\n") + "\n" + body[end:]
	}

	for i, span := range spans {
		if !structural[i] {
			continue
		}
		name, isArray, ok := tomlEditSectionHeader(span.text)
		if !ok || isArray || name != sectionName {
			continue
		}
		end := len(body)
		for nextIdx, next := range spans {
			if !structural[nextIdx] {
				continue
			}
			if next.start <= span.start {
				continue
			}
			if _, _, ok := tomlEditSectionHeader(next.text); ok {
				end = next.start
				break
			}
		}
		return body[:span.start] + newContent + body[end:]
	}
	return strings.TrimRight(body, "\n") + "\n\n" + newContent
}

func upsertTOMLSectionKey(body, sectionName, key, line string) string {
	line = strings.TrimRight(line, "\r\n") + "\n"
	spans := tomlLineSpans(body)
	structural := tomlStructuralLineMask(spans)
	sectionIdx := -1
	sectionEnd := len(body)
	for i, span := range spans {
		if !structural[i] {
			continue
		}
		name, isArray, ok := tomlEditSectionHeader(span.text)
		if ok {
			if sectionIdx >= 0 {
				sectionEnd = span.start
				break
			}
			if !isArray && name == sectionName {
				sectionIdx = i
			}
			continue
		}
		if sectionIdx >= 0 {
			if got, _, ok := tomlKeyValue(span.text); ok && got == key {
				endIdx := tomlValueEndSpan(spans, i)
				end := spans[endIdx].end
				if endIdx > i {
					if comments := tomlCommentsInSpans(spans, i, endIdx); len(comments) > 0 {
						line = strings.Join(comments, "\n") + "\n" + line
					}
				} else if comment := tomlInlineComment(spans[endIdx].text); comment != "" {
					line = strings.TrimRight(line, "\r\n") + " " + comment + "\n"
				}
				return body[:span.start] + line + body[end:]
			}
		}
	}
	if sectionIdx < 0 {
		block := fmt.Sprintf("[%s]\n%s", sectionName, line)
		return replaceTOMLSection(body, sectionName, block)
	}
	prefix := body[:sectionEnd]
	if prefix != "" && !strings.HasSuffix(prefix, "\n") {
		prefix += "\n"
	}
	return prefix + line + body[sectionEnd:]
}

type tomlLexState struct {
	stringKind tomlStringKind
	escaped    bool
}

type tomlStringKind uint8

const (
	tomlStringNone tomlStringKind = iota
	tomlStringBasic
	tomlStringLiteral
	tomlStringMultilineBasic
	tomlStringMultilineLiteral
)

func (s tomlLexState) inMultilineString() bool {
	return s.stringKind == tomlStringMultilineBasic || s.stringKind == tomlStringMultilineLiteral
}

func scanTOMLLine(line string, state *tomlLexState, outsideString func(byte)) int {
	for i := 0; i < len(line); {
		ch := line[i]
		switch state.stringKind {
		case tomlStringBasic:
			if state.escaped {
				state.escaped = false
				i++
				continue
			}
			switch ch {
			case '\\':
				state.escaped = true
			case '"':
				state.stringKind = tomlStringNone
			}
			i++
			continue
		case tomlStringLiteral:
			if ch == '\'' {
				state.stringKind = tomlStringNone
			}
			i++
			continue
		case tomlStringMultilineBasic:
			if state.escaped {
				state.escaped = false
				i++
				continue
			}
			if ch == '\\' {
				state.escaped = true
				i++
				continue
			}
			if ch == '"' {
				run := tomlQuoteRun(line, i, '"')
				if run >= 3 {
					state.stringKind = tomlStringNone
				}
				i += run
				continue
			}
			i++
			continue
		case tomlStringMultilineLiteral:
			if ch == '\'' {
				run := tomlQuoteRun(line, i, '\'')
				if run >= 3 {
					state.stringKind = tomlStringNone
				}
				i += run
				continue
			}
			i++
			continue
		}

		switch ch {
		case '#':
			return i
		case '"':
			run := tomlQuoteRun(line, i, '"')
			switch {
			case run == 1:
				state.stringKind = tomlStringBasic
			case run >= 3 && run < 6:
				state.stringKind = tomlStringMultilineBasic
			}
			i += run
			continue
		case '\'':
			run := tomlQuoteRun(line, i, '\'')
			switch {
			case run == 1:
				state.stringKind = tomlStringLiteral
			case run >= 3 && run < 6:
				state.stringKind = tomlStringMultilineLiteral
			}
			i += run
			continue
		default:
			if outsideString != nil {
				outsideString(ch)
			}
		}
		i++
	}
	return -1
}

func tomlQuoteRun(line string, start int, quote byte) int {
	end := start
	for end < len(line) && line[end] == quote {
		end++
	}
	return end - start
}

func tomlStructuralLineMask(spans []tomlLineSpan) []bool {
	structural := make([]bool, len(spans))
	state := tomlLexState{}
	for i, span := range spans {
		structural[i] = !state.inMultilineString()
		scanTOMLLine(span.text, &state, nil)
	}
	return structural
}

func tomlValueEndSpan(spans []tomlLineSpan, start int) int {
	if start < 0 || start >= len(spans) {
		return start
	}
	_, value, ok := tomlKeyValue(spans[start].text)
	if !ok || !strings.HasPrefix(strings.TrimSpace(value), "[") {
		return start
	}
	depth := 0
	seenArray := false
	state := tomlLexState{}
	for i := start; i < len(spans); i++ {
		closed := false
		scanTOMLLine(spans[i].text, &state, func(ch byte) {
			switch ch {
			case '[':
				seenArray = true
				depth++
			case ']':
				if seenArray {
					depth--
					closed = depth == 0
				}
			}
		})
		if closed {
			return i
		}
	}
	return start
}

func tomlInlineComment(line string) string {
	state := tomlLexState{}
	if i := scanTOMLLine(line, &state, nil); i >= 0 {
		return strings.TrimRight(line[i:], "\r\n")
	}
	return ""
}

func tomlCommentsInSpans(spans []tomlLineSpan, start, end int) []string {
	state := tomlLexState{}
	var comments []string
	for i := start; i <= end; i++ {
		line := spans[i].text
		commentAt := scanTOMLLine(line, &state, nil)
		if commentAt < 0 {
			continue
		}
		indentEnd := 0
		for indentEnd < len(line) && (line[indentEnd] == ' ' || line[indentEnd] == '\t') {
			indentEnd++
		}
		comment := strings.TrimRight(line[commentAt:], "\r\n")
		comments = append(comments, line[:indentEnd]+comment)
	}
	return comments
}

func removeTOMLSection(body, sectionName string) string {
	spans := tomlLineSpans(body)
	for i, span := range spans {
		name, isArray, ok := tomlEditSectionHeader(span.text)
		if !ok || name != sectionName {
			continue
		}
		end := len(body)
		for j := i + 1; j < len(spans); j++ {
			nextName, nextIsArray, ok := tomlEditSectionHeader(spans[j].text)
			if !ok {
				continue
			}
			if (isArray && nextIsArray && nextName == sectionName) || strings.HasPrefix(nextName, sectionName+".") {
				continue
			}
			end = spans[j].start
			break
		}
		return strings.TrimRight(body[:span.start], "\n") + "\n" + body[end:]
	}
	return body
}

func removeTOMLSectionKey(body, sectionName, key string) string {
	spans := tomlLineSpans(body)
	sectionIdx := -1
	keyIdx := -1
	endIdx := len(spans)
	for i, span := range spans {
		name, isArray, ok := tomlEditSectionHeader(span.text)
		if ok {
			if sectionIdx >= 0 {
				endIdx = i
				break
			}
			if !isArray && name == sectionName {
				sectionIdx = i
			}
			continue
		}
		if sectionIdx >= 0 && keyIdx < 0 {
			if got, _, ok := tomlKeyValue(span.text); ok && got == key {
				keyIdx = i
			}
		}
	}
	if sectionIdx < 0 || keyIdx < 0 {
		return body
	}
	keyEndIdx := tomlValueEndSpan(spans, keyIdx)
	for i := sectionIdx + 1; i < endIdx; i++ {
		if i >= keyIdx && i <= keyEndIdx {
			continue
		}
		trimmed := strings.TrimSpace(spans[i].text)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		return body[:spans[keyIdx].start] + body[spans[keyEndIdx].end:]
	}
	sectionStart := spans[sectionIdx].start
	sectionEnd := len(body)
	if endIdx < len(spans) {
		sectionEnd = spans[endIdx].start
	}
	return strings.TrimRight(body[:sectionStart], "\n") + "\n" + body[sectionEnd:]
}

type tomlLineSpan struct {
	start int
	end   int
	text  string
}

func tomlLineSpans(body string) []tomlLineSpan {
	if body == "" {
		return nil
	}
	var spans []tomlLineSpan
	for start := 0; start < len(body); {
		end := len(body)
		if idx := strings.IndexByte(body[start:], '\n'); idx >= 0 {
			end = start + idx + 1
		}
		spans = append(spans, tomlLineSpan{start: start, end: end, text: body[start:end]})
		start = end
	}
	return spans
}

func tomlEditSectionHeader(line string) (string, bool, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", false, false
	}
	if before, _, ok := strings.Cut(trimmed, "#"); ok {
		trimmed = strings.TrimSpace(before)
	}
	if strings.HasPrefix(trimmed, "[[") && strings.HasSuffix(trimmed, "]]") {
		name := strings.TrimSpace(trimmed[2 : len(trimmed)-2])
		return name, true, name != ""
	}
	if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
		name := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
		return name, false, name != ""
	}
	return "", false, false
}

func replaceTOMLTopLevelField(body, key, newLine string) string {
	spans := tomlLineSpans(body)
	insertAt := len(body)
	for _, span := range spans {
		if _, _, ok := tomlEditSectionHeader(span.text); ok {
			insertAt = span.start
			break
		}
		if got, ok := tomlTopLevelKey(span.text); ok && got == key {
			return body[:span.start] + newLine + body[span.end:]
		}
	}
	return body[:insertAt] + newLine + body[insertAt:]
}

func tomlTopLevelKey(line string) (string, bool) {
	key, _, ok := tomlKeyValue(line)
	return key, ok
}

func tomlKeyValue(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" || strings.HasPrefix(trimmed, "#") {
		return "", "", false
	}
	if before, _, ok := strings.Cut(trimmed, "#"); ok {
		trimmed = strings.TrimSpace(before)
	}
	key, value, ok := strings.Cut(trimmed, "=")
	if !ok {
		return "", "", false
	}
	key = strings.TrimSpace(key)
	if key == "" || strings.Contains(key, ".") {
		return "", "", false
	}
	return key, strings.TrimSpace(value), true
}

func tomlSectionKeyValue(body, sectionName, key string) (string, bool) {
	inSection := false
	for _, span := range tomlLineSpans(body) {
		if name, isArray, ok := tomlEditSectionHeader(span.text); ok {
			inSection = !isArray && name == sectionName
			continue
		}
		if !inSection {
			continue
		}
		got, value, ok := tomlKeyValue(span.text)
		if ok && got == key {
			return value, true
		}
	}
	return "", false
}

func tomlStringLiteralEquals(value, want string) bool {
	value = strings.TrimSpace(value)
	if len(value) >= 2 {
		quote := value[0]
		if (quote == '"' || quote == '\'') && value[len(value)-1] == quote {
			return value[1:len(value)-1] == want
		}
	}
	return value == want
}

func tomlBodyHasTopLevelKey(body, key string) bool {
	for _, span := range tomlLineSpans(body) {
		if _, _, ok := tomlEditSectionHeader(span.text); ok {
			return false
		}
		if got, ok := tomlTopLevelKey(span.text); ok && got == key {
			return true
		}
	}
	return false
}

func tomlBodyHasSection(body, sectionName string) bool {
	for _, span := range tomlLineSpans(body) {
		name, _, ok := tomlEditSectionHeader(span.text)
		if ok && name == sectionName {
			return true
		}
	}
	return false
}

func renderScopeForPath(path string) RenderScope {
	if isUserConfigPath(path) {
		return RenderScopeUser
	}
	return RenderScopeProject
}

func isUserConfigPath(path string) bool {
	path = strings.TrimSpace(path)
	if path == "" {
		return false
	}
	for _, uc := range userConfigCandidatePaths() {
		uc = strings.TrimSpace(uc)
		if uc == "" {
			continue
		}
		pathAbs, pathErr := filepath.Abs(path)
		ucAbs, ucErr := filepath.Abs(uc)
		if pathErr == nil && ucErr == nil {
			if filepath.Clean(pathAbs) == filepath.Clean(ucAbs) {
				return true
			}
			continue
		}
		if filepath.Clean(path) == filepath.Clean(uc) {
			return true
		}
	}
	return false
}

// IsUserConfigPath reports whether path is one of Reasonix's current or legacy
// user-global config locations. Other paths use project-scoped rendering.
func IsUserConfigPath(path string) bool {
	return isUserConfigPath(path)
}

// Save writes the configuration back to the file it was loaded from
// (SourcePath), or to ./reasonix.toml when none exists yet — the conventional
// project-local target a fresh GUI session would create.
func (c *Config) Save() error {
	path := SourcePath()
	if path == "" {
		path = "reasonix.toml"
	}
	return c.SaveTo(path)
}

// SaveForRoot saves root's project config when it exists, falling back to the
// user's global config when root has no reasonix.toml. Existing project files
// are edited from their own TOML only, never from a runtime user+project merge.
func (c *Config) SaveForRoot(root string) error {
	root = resolveRoot(root)
	projectTOML := "reasonix.toml"
	if root != "." {
		projectTOML = filepath.Join(root, "reasonix.toml")
	}
	if _, err := os.Stat(projectTOML); err == nil {
		projectCfg := LoadForEditWithoutCredentials(projectTOML)
		return projectCfg.SaveTo(projectTOML)
	}
	if uc := userConfigPath(); uc != "" {
		if err := os.MkdirAll(filepath.Dir(uc), 0o755); err != nil {
			return err
		}
		return c.SaveTo(uc)
	}
	return c.SaveTo(projectTOML)
}
