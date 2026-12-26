package main

import (
	"reasonix/desktop/internal/desktop/settingsview"

	"reasonix/internal/config"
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
		// tl2473: the generate_image registration gate rides the same snapshot.
		ExperimentalImageGen: cfg.Desktop.ExperimentalImageGen,
		// tl2528: the generate_speech registration gate rides the same snapshot.
		ExperimentalTTS: cfg.Desktop.ExperimentalTTS,
		// Task 588: the quick-command snippets ride the boot snapshot with the
		// gate; DesktopQuickCommands returns nil (omitted in JSON) when unset.
		QuickCommands:  cfg.DesktopQuickCommands(),
		ConfigWarnings: cfg.LoadWarnings(), ConfigPath: config.UserConfigPath(),
	}
}










