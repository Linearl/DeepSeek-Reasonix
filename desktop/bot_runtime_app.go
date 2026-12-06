// Bot runtime 的 main 侧装配与绑定面（tl2009 批次B；runtime 核心在
// internal/desktop/botapp）。本文件只留 App 方法壳与 wails 别名。

package main

import (
	"reasonix/desktop/internal/desktop/settingsview"
	"strings"
	"time"

	"reasonix/desktop/internal/desktop/botapp"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/bot"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
)

// ── 类型别名（wails 模型名与既有引用零变更，tl2009）───────────────────────

type BotRuntimeStatusView = botapp.BotRuntimeStatusView

type desktopBotRuntime = botapp.DesktopBotRuntime

type botBridgeHub = botapp.BridgeHub

type botBridgeDeps = botapp.BridgeDeps

type botEventForwarder = botapp.BotEventForwarder

type botForwardTarget = botapp.ForwardTarget

func (a *App) refreshBotRuntimeAsync() {
	if a.ctx == nil {
		return
	}
	procutil.GoSafe("refreshBotRuntime", a.refreshBotRuntime, a.panicSink)
}

func (a *App) refreshBotRuntime() {
	// NewApp always pre-fills botRuntime; a nil here means a test-constructed
	// App with no bot runtime, which must not lazily create one from a
	// background goroutine (that would race a concurrent refresh).
	if a.botRuntime == nil {
		return
	}
	var watcherVersion uint64
	if a.botBridge != nil {
		watcherVersion = a.botBridge.WatcherVersion()
	}
	cfg, err := a.loadDesktopBotConfig()
	if err != nil {
		a.botRuntime.Stop("error", err.Error())
		return
	}
	// Assign through a typed local so a nil *botBridgeHub never becomes a
	// non-nil bot.DesktopBridge interface inside the gateway config.
	var bridge bot.DesktopBridge
	if a.botBridge != nil {
		// 配置是订阅的持久化事实源：每次运行时重算前重新种子，桌面重启后
		// /desktop watch 的订阅继续生效。
		a.botBridge.SeedWatchers(bridgeRoutesFromConfig(cfg.Bot.DesktopWatchers), watcherVersion)
		bridge = a.botBridge
	}
	_ = a.botRuntime.Apply(a.bootContext(), cfg, globalTabWorkspaceRoot(), a.persistRemoteBotToolApprovalMode, bridge)
}

func (a *App) loadDesktopBotConfig() (*config.Config, error) {
	// Read-only load feeding the bot runtime and connection diagnostics. It
	// must load credentials: the runtime resolves app secrets and control
	// tokens from the process env (AppSecretEnv, Control.TokenEnv), which the
	// credential-free view load would leave unset on a fresh process.
	cfg, _, err := a.loadDesktopUserConfigForViewWithCredentials()
	if err != nil {
		return nil, err
	}
	return cfg, nil
}

func (a *App) stopBotRuntime() {
	if a.botRuntime != nil {
		a.botRuntime.Stop("stopped", "bot runtime stopped")
	}
}

func (a *App) BotRuntimeStatus() BotRuntimeStatusView {
	if a.botRuntime == nil {
		return BotRuntimeStatusView{Status: "stopped", Message: "bot runtime is not started"}
	}
	return a.botRuntime.Snapshot()
}

func (a *App) persistRemoteBotToolApprovalMode(msg bot.InboundMessage, mode string) error {
	mode = settingsview.NormalizeBotConnectionToolApprovalMode(mode)
	if mode == "" {
		return nil
	}
	return a.applyConfigOnly(func(c *config.Config) error {
		id := strings.TrimSpace(msg.ConnectionID)
		now := time.Now().UTC().Format(time.RFC3339)
		if id != "" {
			for i := range c.Bot.Connections {
				if c.Bot.Connections[i].ID == id || botruntime.ConnectionRuntimeID(c.Bot.Connections[i]) == id {
					c.Bot.Connections[i].ToolApprovalMode = mode
					c.Bot.Connections[i].UpdatedAt = now
					return nil
				}
			}
		}
		c.Bot.ToolApprovalMode = mode
		return nil
	})
}
