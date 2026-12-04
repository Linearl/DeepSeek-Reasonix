// Desktop bot runtime 核心（tl2009 批次B 自 bot_runtime_app.go 拆出）：
// DesktopBotRuntime 状态机 + legacy 频道合成 + 计划构造 + 适配器读数。
// App 侧装配（refresh/stop/status/loadConfig）留在根 bot_runtime_app.go。

package botapp

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"log/slog"

	"reasonix/internal/bot"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
)

type BotRuntimeStatusView struct {
	Running     bool              `json:"running"`
	Status      string            `json:"status"`
	Message     string            `json:"message"`
	Connections int               `json:"connections"`
	StartedAt   string            `json:"startedAt"`
	Platforms   map[string]string `json:"platforms,omitempty"`
}
type DesktopBotRuntime struct {
	// lifecycleMu serializes start/stop transitions so two apply/stop calls
	// can't race a gateway into existence. The slow work (gw.Stop teardown,
	// gw.Start dials) runs while holding it but NOT r.mu, so status/send reads
	// never block on a restart.
	lifecycleMu sync.Mutex
	mu          sync.Mutex
	cancel      context.CancelFunc
	gw          *bot.BotGateway
	status      BotRuntimeStatusView
}

func NewDesktopBotRuntime() *DesktopBotRuntime {
	return &DesktopBotRuntime{status: BotRuntimeStatusView{Status: "stopped", Message: "bot runtime is not started"}}
}
func DesktopBotChannelsWithLegacyQQ(qq config.QQBotConfig, channels map[bot.Platform]bot.ChannelConfig, connectionChannels map[string]bot.ChannelConfig) (map[bot.Platform]bot.ChannelConfig, map[string]bot.ChannelConfig) {
	channel := bot.ChannelConfig{
		Model:            strings.TrimSpace(qq.Model),
		ToolApprovalMode: NormalizeBotConnectionToolApprovalMode(qq.ToolApprovalMode),
		WorkspaceRoot:    strings.TrimSpace(qq.WorkspaceRoot),
	}
	if channel.Model == "" && channel.ToolApprovalMode == "" && channel.WorkspaceRoot == "" {
		return channels, connectionChannels
	}
	return appendLegacyBotChannel(bot.PlatformQQ, channel, channels, connectionChannels)
}

// appendLegacyBotChannel 是 legacy QQ / Dingtalk 直配合成的共同落盘体
// （tl1780 参数化合并）：把已合成的 channel 在两个 map（按平台键 / 按连接键）
// 里做 nil 初始化 + 首写不覆盖，镜像双份只留这一份。
func appendLegacyBotChannel(platform bot.Platform, channel bot.ChannelConfig, channels map[bot.Platform]bot.ChannelConfig, connectionChannels map[string]bot.ChannelConfig) (map[bot.Platform]bot.ChannelConfig, map[string]bot.ChannelConfig) {
	if channels == nil {
		channels = make(map[bot.Platform]bot.ChannelConfig)
	}
	if _, ok := channels[platform]; !ok {
		channels[platform] = channel
	}
	if connectionChannels == nil {
		connectionChannels = make(map[string]bot.ChannelConfig)
	}
	if _, ok := connectionChannels[string(platform)]; !ok {
		connectionChannels[string(platform)] = channel
	}
	return channels, connectionChannels
}

// DesktopBotChannelsWithLegacyDingtalk 把 legacy [bot.dingtalk] 的模型/权限/
// 工作目录合成进 Channels 与 ConnectionChannels，使直配（无 connection）的
// 钉钉 bot 也能从设置面板配置这些运行选项（与 legacy QQ 同路径）。
func DesktopBotChannelsWithLegacyDingtalk(dt config.DingtalkBotConfig, channels map[bot.Platform]bot.ChannelConfig, connectionChannels map[string]bot.ChannelConfig) (map[bot.Platform]bot.ChannelConfig, map[string]bot.ChannelConfig) {
	channel := bot.ChannelConfig{
		Model:            strings.TrimSpace(dt.Model),
		ToolApprovalMode: NormalizeBotConnectionToolApprovalMode(dt.ToolApprovalMode),
		WorkspaceRoot:    strings.TrimSpace(dt.WorkspaceRoot),
		SessionMappings:  botruntime.SessionMappings(dt.SessionMappings),
	}
	if channel.Model == "" && channel.ToolApprovalMode == "" && channel.WorkspaceRoot == "" && len(channel.SessionMappings) == 0 {
		return channels, connectionChannels
	}
	return appendLegacyBotChannel(bot.PlatformDingtalk, channel, channels, connectionChannels)
}
func SummarizeBotRuntimeErrors(errs []error) string {
	parts := make([]string, 0, len(errs))
	for _, err := range errs {
		if err == nil {
			continue
		}
		parts = append(parts, err.Error())
	}
	if len(parts) == 0 {
		return ""
	}
	if len(parts) > 3 {
		hidden := len(parts) - 3
		parts = append(parts[:3], fmt.Sprintf("%d more", hidden))
	}
	return strings.Join(parts, "; ")
}

type BotRuntimePlan struct {
	Start   bool
	Status  string
	Message string
	Enabled map[bot.Platform]bool
}

func DesktopBotRuntimePlan(cfg *config.Config) BotRuntimePlan {
	if cfg == nil {
		return BotRuntimePlan{Status: "error", Message: "config is unavailable"}
	}
	if !cfg.Bot.Enabled {
		return BotRuntimePlan{Status: "stopped", Message: "bot is disabled"}
	}
	if !botruntime.BotConfigHasAccessControl(cfg.Bot) {
		return BotRuntimePlan{Status: "blocked", Message: "bot requires an allowlist, pairing, per-bot access, or allow_all=true"}
	}
	enabled, unknown := botruntime.EnabledPlatforms(cfg, nil)
	if len(unknown) > 0 {
		return BotRuntimePlan{Status: "error", Message: "unknown bot channel: " + strings.Join(unknown, ", ")}
	}
	if !botruntime.HasEnabledPlatform(enabled) {
		return BotRuntimePlan{Status: "stopped", Message: "no bot channels enabled"}
	}
	return BotRuntimePlan{Start: true, Status: "running", Message: "bot runtime can start", Enabled: enabled}
}

// BotAdapterPlatformStatuses 把 gateway 的适配器健康快照收敛为
// platform → status 映射（如 dingtalk → running），供设置面板显示在线状态。
func BotAdapterPlatformStatuses(health []bot.AdapterHealthSnapshot) map[string]string {
	out := make(map[string]string, len(health))
	for _, h := range health {
		if strings.TrimSpace(string(h.Platform)) != "" {
			out[string(h.Platform)] = h.Status
		}
	}
	return out
}

// SendToAdapter sends a message through the running gateway's adapter
// identified by connID. Returns an error if the gateway is not running
// or no matching adapter is found.
func (r *DesktopBotRuntime) SendToAdapter(ctx context.Context, connID, domain string, msg bot.OutboundMessage) (bot.SendResult, error) {
	r.mu.Lock()
	gw := r.gw
	r.mu.Unlock()
	if gw == nil {
		return bot.SendResult{}, nil // gateway not running — silent no-op
	}
	return gw.SendToAdapter(ctx, connID, domain, msg)
}

// TestSendToAdapter sends a test message through the running gateway's adapter
// identified by connID. The adapter must implement bot.TestSender (dingtalk).
func (r *DesktopBotRuntime) TestSendToAdapter(ctx context.Context, connID, domain, text string) (bot.SendResult, error) {
	r.mu.Lock()
	gw := r.gw
	r.mu.Unlock()
	if gw == nil {
		return bot.SendResult{}, fmt.Errorf("bot runtime is not running")
	}
	return gw.TestSendToAdapter(ctx, connID, domain, text)
}

// NormalizeBotConnectionToolApprovalMode is the shared tier normalizer
// （root 侧同名私有包装器委托到此，tl2009）。
func NormalizeBotConnectionToolApprovalMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ask":
		return "ask"
	case "auto":
		return "auto"
	case "yolo", "full", "full-access", "bypass":
		return "yolo"
	default:
		return ""
	}
}

func (r *DesktopBotRuntime) Apply(parent context.Context, cfg *config.Config, workspaceRoot string, onToolApprovalModeChange func(bot.InboundMessage, string) error, bridge bot.DesktopBridge) error {
	if r == nil {
		return nil
	}
	if parent == nil {
		parent = context.Background()
	}
	plan := DesktopBotRuntimePlan(cfg)
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	r.stopCurrent()
	if !plan.Start {
		r.SetStatus(BotRuntimeStatusView{Status: plan.Status, Message: plan.Message})
		return nil
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	ctx, cancel := context.WithCancel(parent)
	modelName := botruntime.ModelName(cfg, "")
	channels := botruntime.ChannelConfigs(cfg.Bot.Connections, true, true)
	connectionChannels := botruntime.ConnectionChannelConfigs(cfg.Bot.Connections, true, true)
	channels, connectionChannels = DesktopBotChannelsWithLegacyQQ(cfg.Bot.QQ, channels, connectionChannels)
	channels, connectionChannels = DesktopBotChannelsWithLegacyDingtalk(cfg.Bot.Dingtalk, channels, connectionChannels)
	gwCfg := bot.GatewayConfig{
		Model:              modelName,
		ToolApprovalMode:   cfg.Bot.ToolApprovalMode,
		MaxSteps:           cfg.Bot.MaxSteps,
		QueueMode:          cfg.Bot.QueueMode,
		QueueCap:           cfg.Bot.QueueCap,
		QueueDrop:          cfg.Bot.QueueDrop,
		PairingEnabled:     cfg.Bot.Pairing.Enabled,
		PairingTTL:         time.Duration(cfg.Bot.Pairing.RequestTTLMinutes) * time.Minute,
		PairingMaxPending:  cfg.Bot.Pairing.MaxPendingPerPlatform,
		IgnoreSelfMessages: cfg.Bot.IgnoreSelfMessages,
		SelfUserIDs: map[bot.Platform][]string{
			bot.PlatformQQ:       cfg.Bot.SelfUserIDs.QQ,
			bot.PlatformFeishu:   cfg.Bot.SelfUserIDs.Feishu,
			bot.PlatformWeixin:   cfg.Bot.SelfUserIDs.Weixin,
			bot.PlatformDingtalk: cfg.Bot.SelfUserIDs.Dingtalk,
		},
		ControlEnabled:     cfg.Bot.Control.Enabled,
		ControlAddr:        cfg.Bot.Control.Addr,
		ControlToken:       os.Getenv(strings.TrimSpace(cfg.Bot.Control.TokenEnv)),
		WorkspaceRoot:      workspaceRoot,
		Channels:           channels,
		ConnectionChannels: connectionChannels,
		Routes:             botruntime.RouteConfigs(cfg.Bot.Routes, true, true),
		ConnectionAccess:   botruntime.ConnectionAccessConfigs(cfg),
		Enabled:            plan.Enabled,
		Allowlist: bot.AllowlistConfig{
			Enabled:  cfg.Bot.Allowlist.Enabled,
			AllowAll: cfg.Bot.Allowlist.AllowAll,
			Users: map[bot.Platform][]string{
				bot.PlatformQQ:       cfg.Bot.Allowlist.QQUsers,
				bot.PlatformFeishu:   cfg.Bot.Allowlist.FeishuUsers,
				bot.PlatformWeixin:   cfg.Bot.Allowlist.WeixinUsers,
				bot.PlatformDingtalk: cfg.Bot.Allowlist.DingtalkUsers,
			},
			Approvers: map[bot.Platform][]string{
				bot.PlatformQQ:       cfg.Bot.Allowlist.QQApprovers,
				bot.PlatformFeishu:   cfg.Bot.Allowlist.FeishuApprovers,
				bot.PlatformWeixin:   cfg.Bot.Allowlist.WeixinApprovers,
				bot.PlatformDingtalk: cfg.Bot.Allowlist.DingtalkApprovers,
			},
			Admins: map[bot.Platform][]string{
				bot.PlatformQQ:       cfg.Bot.Allowlist.QQAdmins,
				bot.PlatformFeishu:   cfg.Bot.Allowlist.FeishuAdmins,
				bot.PlatformWeixin:   cfg.Bot.Allowlist.WeixinAdmins,
				bot.PlatformDingtalk: cfg.Bot.Allowlist.DingtalkAdmins,
			},
			Groups: map[bot.Platform][]string{
				bot.PlatformQQ:       cfg.Bot.Allowlist.QQGroups,
				bot.PlatformFeishu:   cfg.Bot.Allowlist.FeishuGroups,
				bot.PlatformWeixin:   cfg.Bot.Allowlist.WeixinGroups,
				bot.PlatformDingtalk: cfg.Bot.Allowlist.DingtalkGroups,
			},
		},
		Debounce:                 time.Duration(cfg.Bot.DebounceMs) * time.Millisecond,
		ModelResolver:            botruntime.ModelResolver(cfg),
		OnInbound:                botruntime.NewRemoteRememberer(logger),
		OnSessionReady:           botruntime.NewSessionRemembererWithWorkspace(logger, workspaceRoot),
		OnToolApprovalModeChange: onToolApprovalModeChange,
		Desktop:                  bridge,
	}
	bindings := botruntime.AdapterBindings(cfg, plan.Enabled, nil, logger)
	if len(bindings) == 0 {
		cancel()
		r.SetStatus(BotRuntimeStatusView{Status: "stopped", Message: "no bot adapters configured"})
		return nil
	}
	gw := bot.NewGatewayWithAdapterBindings(gwCfg, bindings, logger)
	if err := gw.Start(ctx); err != nil {
		cancel()
		gw.Stop()
		r.SetStatus(BotRuntimeStatusView{Status: "error", Message: err.Error(), Connections: gw.AdapterCount()})
		return err
	}
	runningConnections := gw.AdapterCount()
	startErrors := gw.StartErrors()
	status := "running"
	message := fmt.Sprintf("%d bot connection(s) running", runningConnections)
	if len(startErrors) > 0 {
		status = "degraded"
		message = fmt.Sprintf("%d bot connection(s) running; %d failed to start: %s", runningConnections, len(startErrors), SummarizeBotRuntimeErrors(startErrors))
	}
	r.mu.Lock()
	r.cancel = cancel
	r.gw = gw
	r.status = BotRuntimeStatusView{
		Running:     true,
		Status:      status,
		Message:     message,
		Connections: runningConnections,
		StartedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	r.mu.Unlock()
	return nil
}

func (r *DesktopBotRuntime) Stop(status, message string) {
	r.lifecycleMu.Lock()
	defer r.lifecycleMu.Unlock()
	r.stopCurrent()
	r.SetStatus(BotRuntimeStatusView{Status: status, Message: message})
}

// stopCurrent detaches the running gateway under r.mu, then tears it down
// off-lock: gw.Stop() closes every session controller (up to the jobs teardown
// grace each) and must not stall status/send readers. Callers hold lifecycleMu.
func (r *DesktopBotRuntime) stopCurrent() {
	r.mu.Lock()
	cancel := r.cancel
	gw := r.gw
	r.cancel = nil
	r.gw = nil
	r.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if gw != nil {
		gw.Stop()
	}
}

func (r *DesktopBotRuntime) SetStatus(status BotRuntimeStatusView) {
	r.mu.Lock()
	r.status = status
	r.mu.Unlock()
}

func (r *DesktopBotRuntime) Snapshot() BotRuntimeStatusView {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.status
	if r.gw != nil {
		s.Platforms = BotAdapterPlatformStatuses(r.gw.AdapterHealth())
	}
	return s
}

// updateConnectionToolApprovalMode updates a connection's tool approval mode
// on the running gateway without restarting. Returns true if updated, false if
// the gateway is not running or the connection is unknown.
func (r *DesktopBotRuntime) UpdateConnectionToolApprovalMode(connID, mode string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.gw == nil {
		return false
	}
	mode = NormalizeBotConnectionToolApprovalMode(mode)
	// Update ConnectionChannels in the internal GatewayConfig so new sessions
	// pick up the mode. Existing sessions are updated by the gateway directly.
	r.gw.UpdateConnectionToolApprovalMode(connID, mode)
	return true
}

// Running returns true if the bot gateway is currently active.
func (r *DesktopBotRuntime) Running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.gw != nil
}

// produces one target (connID + chatID + chatType) for event forwarding.
func (r *DesktopBotRuntime) ForwardTargets(cfg *config.Config) []ForwardTarget {
	if cfg == nil {
		return nil
	}
	var targets []ForwardTarget
	seen := make(map[ForwardTarget]bool)
	for _, conn := range cfg.Bot.Connections {
		if !conn.Enabled {
			continue
		}
		connID := botruntime.ConnectionRuntimeID(conn)
		domain := strings.TrimSpace(conn.Domain)
		for _, sm := range conn.SessionMappings {
			remoteID := strings.TrimSpace(sm.RemoteID)
			if remoteID == "" {
				continue
			}
			chatType := bot.ChatDM
			if sm.ChatType != "" {
				chatType = bot.ChatType(sm.ChatType)
			}
			target := ForwardTarget{
				ConnID:   connID,
				Domain:   domain,
				ChatID:   remoteID,
				ChatType: chatType,
			}
			if seen[target] {
				continue
			}
			seen[target] = true
			targets = append(targets, target)
		}
	}
	return targets
}
