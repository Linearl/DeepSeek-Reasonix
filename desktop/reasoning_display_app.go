package main

import (
	"reasonix/desktop/internal/desktop/settingsview"
	"runtime"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
)

func desktopStartupSettingsFromConfig(cfg *config.Config) DesktopStartupSettingsView {
	if cfg == nil {
		return DesktopStartupSettingsView{
			Bot: settingsview.BotSettingsViewFromConfig(config.BotConfig{}), DesktopLayoutStyle: "workbench",
			DesktopTheme: "auto", DesktopThemeStyle: "graphite", DesktopTerminalTheme: "auto",
			DisplayMode: "standard", SessionExperience: "standard", ReasoningDisplayMode: "auto", StatusBarStyle: "icon",
			StatusBarItems: config.DefaultDesktopStatusBarItems(), CheckUpdates: true,
			UpdateChannel: "stable", ConversationWidth: "standard",
		}
	}
	return DesktopStartupSettingsView{
		Bot: settingsview.BotSettingsViewFromConfig(cfg.Bot), DesktopLanguage: cfg.DesktopLanguage(),
		DesktopLayoutStyle: cfg.DesktopLayoutStyle(), DesktopTheme: cfg.DesktopTheme(),
		DesktopThemeStyle: cfg.DesktopThemeStyle(), DesktopTerminalTheme: cfg.DesktopTerminalTheme(),
		DisplayMode: cfg.DesktopDisplayMode(), SessionExperience: cfg.DesktopSessionExperience(), ReasoningDisplayMode: cfg.DesktopReasoningDisplayMode(),
		ReasoningDisplayModeExplicit: cfg.DesktopReasoningDisplayModeExplicit(), StatusBarStyle: cfg.DesktopStatusBarStyle(),
		StatusBarItems: cfg.DesktopStatusBarItems(), CheckUpdates: cfg.DesktopCheckUpdates(),
		UpdateChannel: cfg.DesktopUpdateChannel(), ConversationWidth: cfg.DesktopConversationWidth(),
		// tl1741：Autopilot 偏好镜像随撤开关退役（新会话恒默认 unattended）。
		ExperimentalAutoLoadOlder: cfg.Agent.ExperimentalAutoLoadOlder,
		// Task 318.3: the draft-persistence gate is read at startup so a
		// restart with the switch off never rehydrates old drafts.
		// tl2053 B2：composerDraft 快照装配随字段退役删除（草稿恒持久化）。
		// Task 514: the task-369 selection quick-actions gate must ride the
		// same boot snapshot — without it the frontend store resets to off on
		// every restart while the settings switch keeps reading on.
		// tl2053 B2：selectionActions 快照装配随字段退役删除（悬浮卡恒开）。
		// tl1817: the MiMo TTS speak gate rides the same boot snapshot (task
		// 514 rule — off-by-default, settings switch stays authoritative).
		ExperimentalMimoTts: cfg.Desktop.ExperimentalMimoTts,
		// Task 588: the quick-command snippets ride the boot snapshot with the
		// gate; DesktopQuickCommands returns nil (omitted in JSON) when unset.
		QuickCommands:  cfg.DesktopQuickCommands(),
		ConfigWarnings: cfg.LoadWarnings(), ConfigPath: config.UserConfigPath(),
	}
}

func (a *App) defaultSettingsView() SettingsView {
	defaults := config.Default()
	return SettingsView{
		WebSearchModels: []string{},
		// Task 1151: keep the effort-domain shape stable even when the config
		// itself failed to load — the subagent effort row renders "inherit only".
		SubagentEffortLevels: []string{},
		Providers:            []ProviderView{}, OfficialProviders: settingsview.OfficialProviderViews(map[string]bool{}, ""),
		ProviderPresets: settingsview.ProviderPresetViewsForRootWithResolver(nil, a.activeWorkspaceRoot(), nil),
		ProviderKinds:   settingsview.NonNil(provider.Kinds()),
		Permissions:     PermissionsView{Mode: "ask", Allow: []string{}, Ask: []string{}, Deny: []string{}},
		Sandbox: SandboxView{Bash: defaults.BashMode(), AllowWrite: []string{}, EffectiveWriteRoots: []string{}, Shell: "auto",
			// tl1257: 兜底视图同属设置展示面，shell 读数走 ForView（stale-ok），
			// 避免 config 加载失败分支再叠加一次同步 shell 发现阻塞。
			EffectiveShell:      sandboxEffectiveShellView(sandbox.ResolveShellForView("", "", nil)),
			ResolvedShell:       sandboxEffectiveShellView(sandbox.ResolveShellForView("", "", nil)),
			ShellCapabilities:   sandboxCapabilityViews("", ""),
			GitCapability:       gitCapabilityView("", ""),
			ShellInstallAction:  shellInstallActionViewForGOOS(runtime.GOOS),
			ShellRepairGuidance: shellRepairGuidanceForGOOS(runtime.GOOS),
			GitRepairGuidance:   gitRepairGuidanceForGOOS(runtime.GOOS)},
		Agent: AgentView{
			PlannerMaxSteps: 0, MaxSubagentDepth: agent.DefaultMaxSubagentDepth,
			MaxSubagentConcurrency: agent.DefaultMaxSubagentConcurrency, MaxParallelWriters: agent.DefaultMaxParallelWriters,
			ReasoningLanguage: "auto",
			CompactRatio:      defaults.Agent.CompactRatio, EffectiveCompactRatio: defaults.Agent.CompactRatio,
		},
		Bot: settingsview.BotSettingsViewFromConfig(config.BotConfig{}), AutoPlan: "off", DesktopLayoutStyle: "workbench",
		DesktopTheme: "auto", DesktopThemeStyle: "graphite", DesktopTerminalTheme: "auto",
		CloseBehavior: "background", DisplayMode: "standard", ReasoningDisplayMode: "auto",
		StatusBarStyle: "icon", StatusBarItems: config.DefaultDesktopStatusBarItems(), SessionExperience: "standard",
		DefaultToolApprovalMode: "auto", CheckUpdates: true, UpdateChannel: "stable",
		// tl1998: the beacon switch mirrors the config default (decision A: on).
		BeaconTelemetry:    true,
		EventsAutoRotation: config.EventsAutoRotationManual, EventsRotationFactor: config.EventsRotationFactorDefault,
		ExpandThinking: false, ConversationWidth: "standard",
	}
}

// SetReasoningDisplayMode persists presentation only; no controller rebuild is needed.
func (a *App) SetReasoningDisplayMode(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		if mode == "expanded" {
			return c.SetDesktopSessionExperience(string(config.SessionExperienceDeep))
		}
		return c.SetDesktopSessionExperience(string(config.SessionExperienceStandard))
	})
}

// SetSessionExperience persists the canonical desktop presentation (standard|deep|concise).
func (a *App) SetSessionExperience(mode string) error {
	return a.applyConfigOnly(func(c *config.Config) error { return c.SetDesktopSessionExperience(mode) })
}

// SetDisplayMode preserves the legacy density setter for one release.
func (a *App) SetDisplayMode(string) error {
	return a.SetSessionExperience(string(config.SessionExperienceStandard))
}

// SetExpandThinking preserves the legacy reasoning boolean for one release.
func (a *App) SetExpandThinking(bool) error {
	return a.SetSessionExperience(string(config.SessionExperienceStandard))
}
