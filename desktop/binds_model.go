package main

// binds_model.go — tl2065 binds 收拢卷9（model/bot/effort/terminal/collab 域）。
// 字节级 cut&paste，零行为变更。登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 15 文件 / 74 方法，字节级搬运（cut&paste）。

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/botapp"
	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/desktop/internal/desktop/settingsview"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/boot"
	"reasonix/internal/bot"
	"reasonix/internal/bot/feishu"
	"reasonix/internal/bot/weixin"
	"reasonix/internal/botruntime"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/sessioncollab"
	"strconv"
	"strings"
	"time"
)

func (a *App) newBotBridge() *botBridgeHub {
	return botapp.NewBridgeHub(botapp.BridgeDeps{
		Sessions:   a.bridgeSessions,
		ApproveTab: a.bridgeApprove,
		AnswerTab: func(tabID, id string, answers []botapp.Answer) {
			a.bridgeAnswer(tabID, id, botAnswersFromBridge(answers))
		},
		Notify:          a.botRuntime.SendToAdapter,
		Drive:           a.bridgeDrive,
		Announce:        a.bridgeAnnounce,
		PersistWatchers: a.bridgePersistWatchers,
		TakeoverChanged: a.emitProjectTreeChanged,
		Logger:          slog.Default(),
	})
}

// bridgeSessions 枚举所有 live 会话：可见 tab 用完整 TabMeta，后台 detached
// 会话补一份轻量快照（controller 仍存活，审批/问答仍可路由）。
func (a *App) bridgeSessions() []bot.DesktopSessionInfo {
	tabs := a.ListTabs()
	out := make([]bot.DesktopSessionInfo, 0, len(tabs)+4)
	seen := make(map[string]bool, len(tabs))
	for _, t := range tabs {
		seen[t.ID] = true
		out = append(out, bot.DesktopSessionInfo{
			TabID:         t.ID,
			Label:         t.Label,
			Workspace:     t.WorkspaceName,
			Topic:         t.TopicTitle,
			Ready:         t.Ready,
			Running:       t.Running,
			PendingPrompt: t.PendingPrompt,
		})
	}
	a.mu.RLock()
	for _, tab := range a.detachedSessions {
		if tab == nil || seen[tab.ID] {
			continue
		}
		seen[tab.ID] = true
		out = append(out, bot.DesktopSessionInfo{
			TabID:    tab.ID,
			Label:    tab.TopicTitle,
			Topic:    tab.TopicTitle,
			Ready:    tab.Ctrl != nil,
			Running:  strings.TrimSpace(tab.ActivityStatus) != "",
			Detached: true,
		})
	}
	a.mu.RUnlock()
	return out
}

// bridgeCtrlByTabID 解析可见与后台 detached 两张表（区别于 ctrlByTabID：
// 那是前端语义，空 tabID 落到活跃 tab，且不看 detached）。
func (a *App) bridgeCtrlByTabID(tabID string) control.SessionAPI {
	a.mu.RLock()
	defer a.mu.RUnlock()
	if tab := a.tabByEventSinkIDLocked(tabID); tab != nil {
		return tab.Ctrl
	}
	return nil
}

func (a *App) bridgeApprove(tabID, id string, allow, session, persist bool) {
	if ctrl := a.bridgeCtrlByTabID(tabID); ctrl != nil {
		ctrl.Approve(id, allow, session, persist)
	}
}

func (a *App) bridgeAnswer(tabID, id string, answers []QuestionAnswer) {
	ctrl := a.bridgeCtrlByTabID(tabID)
	if ctrl == nil {
		return
	}
	out := make([]event.AskAnswer, len(answers))
	for i, an := range answers {
		out[i] = event.AskAnswer{QuestionID: an.QuestionID, Selected: an.Selected}
	}
	ctrl.AnswerQuestion(id, out)
}

// bridgeAnnounce 往会话 transcript 发一条 Notice，桌面用户在聊天流里可见。
func (a *App) bridgeAnnounce(tabID, text string) {
	a.mu.RLock()
	tab := a.tabByEventSinkIDLocked(tabID)
	var sink *tabEventSink
	if tab != nil {
		sink = tab.Sink
	}
	a.mu.RUnlock()
	if sink == nil {
		return
	}
	sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: text})
}

// bridgeDrive 把远程文本提交为可见 tab 的新 turn，并为这一轮挂上事件转发器,
// 让输出流回接管聊天（转发器在 TurnDone 自动卸载）。
func (a *App) bridgeDrive(tabID, text string, route bot.DesktopWatchRoute) error {
	admission, ctrl, err := a.beginTabTurn(tabID, false)
	if err != nil {
		if errors.Is(err, control.ErrTurnRunning) {
			return botapp.ErrDriveBusy
		}
		return err
	}
	defer admission.abort()
	tab := admission.tab
	if tab.Sink == nil {
		return fmt.Errorf("会话事件通道不可用，无法驱动")
	}
	// A local submission may have reclaimed the tab while this drive was waiting
	// for the per-tab admission gate. Revalidate ownership only after the gate is
	// held, immediately before attaching the route-specific forwarder.
	if a.botBridge == nil || a.botBridge.TakeoverTab(route) != tabID {
		return fmt.Errorf("接管已解除，请重新接管会话")
	}
	target := botForwardTarget{
		ConnID:   route.ConnectionID,
		Domain:   route.Domain,
		ChatID:   route.ChatID,
		ChatType: route.ChatType,
	}
	generation := tab.Sink.SetBotSink(botapp.NewBotEventForwarder(a.botRuntime, []botForwardTarget{target}))
	a.ensureTabTopicIndexedForUserTurn(tab)
	ctrl.SubmitDisplay(text, text)
	// Confirm the submit actually started a turn. If nothing is running now, the
	// controller was rotating and the submit no-oped — detach this exact
	// generation so a later turn's output does not leak.
	if !admission.finish(ctrl) {
		tab.Sink.ClearBotSink(generation)
		return botapp.ErrDriveBusy
	}
	return nil
}

// bridgePersistWatchers 把订阅全集回写用户配置（bot.desktop_watchers），
// 桌面重启后由 refreshBotRuntime 重新种子。
func (a *App) bridgePersistWatchers(routes []bot.DesktopWatchRoute) error {
	return a.applyConfigOnly(func(c *config.Config) error {
		watchers := make([]config.BotDesktopWatcherConfig, 0, len(routes))
		for _, r := range routes {
			watchers = append(watchers, config.BotDesktopWatcherConfig{
				Platform:     string(r.Platform),
				ConnectionID: r.ConnectionID,
				Domain:       r.Domain,
				ChatType:     string(r.ChatType),
				ChatID:       r.ChatID,
			})
		}
		c.Bot.DesktopWatchers = watchers
		return nil
	})
}

func (a *App) StartBotConnectionInstall(provider, domain string) (BotInstallStartResult, error) {
	provider, domain = normalizeBotInstallTarget(provider, domain)
	if provider == "weixin" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		session, err := weixin.StartLogin(ctx)
		if err != nil {
			return BotInstallStartResult{OK: false, Provider: provider, Domain: domain, Message: err.Error()}, nil
		}
		installID := randomInstallID()
		a.mu.Lock()
		if a.botInstalls == nil {
			a.botInstalls = map[string]*botInstallSession{}
		}
		a.botInstalls[installID] = &botInstallSession{
			Provider:   provider,
			Domain:     domain,
			DeviceCode: session.QRCode,
			StartedAt:  session.StartedAt,
			ExpireAt:   time.Now().Add(2 * time.Minute),
			Weixin:     session,
		}
		a.mu.Unlock()
		return BotInstallStartResult{
			OK: true, Provider: provider, Domain: domain, InstallID: installID, URL: firstNonEmptyBot(session.QRCodeURL, session.QRCode),
			DeviceCode: session.QRCode, Interval: 3, ExpireIn: 120, Message: "请使用微信扫码完成连接。",
		}, nil
	}
	if provider != "feishu" {
		return BotInstallStartResult{OK: false, Provider: provider, Domain: domain, Message: "unsupported bot provider"}, nil
	}
	return a.startFeishuConnectionInstall(domain)
}

func (a *App) PollBotConnectionInstall(installID string) (BotInstallPollResult, error) {
	installID = strings.TrimSpace(installID)
	// Copy the session under a.Mu: overlapping polls of the same install can
	// race the locked PollDomain upgrade below with unlocked field reads.
	a.mu.RLock()
	sessionPtr := a.botInstalls[installID]
	var sessionCopy botInstallSession
	if sessionPtr != nil {
		sessionCopy = *sessionPtr
	}
	a.mu.RUnlock()
	if sessionPtr == nil {
		return BotInstallPollResult{Error: "install session not found"}, nil
	}
	session := &sessionCopy
	if time.Now().After(session.ExpireAt) {
		a.deleteBotInstall(installID)
		return BotInstallPollResult{Status: "expired", Error: "install session expired"}, nil
	}
	if session.Provider == "weixin" {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		result, status, err := weixin.PollLogin(ctx, session.Weixin)
		if err != nil {
			return BotInstallPollResult{Status: status, Error: err.Error()}, nil
		}
		if result == nil {
			return BotInstallPollResult{Status: status, Message: weixinInstallStatusMessage(status)}, nil
		}
		a.deleteBotInstall(installID)
		conn, err := a.upsertBotConnection(config.BotConnectionConfig{
			ID:         connectionID("weixin", "weixin"),
			Provider:   "weixin",
			Domain:     "weixin",
			Label:      "微信",
			Enabled:    true,
			Status:     "connected",
			Access:     botInstallAccess(result.UserID),
			Credential: config.BotConnectionCredential{AccountID: result.AccountID, TokenEnv: "WEIXIN_BOT_TOKEN"},
		}, func(c *config.Config) {
			c.Bot.Enabled = true
			c.Bot.Weixin.Enabled = true
			c.Bot.Weixin.AccountID = result.AccountID
			c.Bot.Weixin.APIBase = result.BaseURL
			if c.Bot.Weixin.TokenEnv == "" {
				c.Bot.Weixin.TokenEnv = "WEIXIN_BOT_TOKEN"
			}
			c.Bot.Allowlist.WeixinUsers = appendUniqueBotString(c.Bot.Allowlist.WeixinUsers, result.UserID)
		})
		if err != nil {
			return BotInstallPollResult{Status: "error", Error: err.Error()}, nil
		}
		a.refreshBotRuntimeAsync()
		return BotInstallPollResult{Done: true, Status: "connected", Connection: conn, Message: "微信已连接。"}, nil
	}
	return a.pollFeishuConnectionInstall(installID, session)
}

func (a *App) DiagnoseBotConnection(id string) (BotConnectionDiagnostic, error) {
	cfg, err := a.loadDesktopBotConfig()
	if err != nil {
		return botConnectionDiagnostic(nil, id, "error", "config", "config_load_failed", err.Error(), true), nil
	}
	for _, conn := range cfg.Bot.Connections {
		if conn.ID == id {
			status := "ok"
			message := "连接配置已保存。"
			phase := "config"
			code := "config_ok"
			reportable := false
			if !conn.Enabled {
				status = "disabled"
				message = "连接已保存但未启用。"
				code = "connection_disabled"
			} else if conn.Status != "connected" {
				status = firstNonEmptyBot(conn.Status, "pending")
				message = firstNonEmptyBot(conn.LastError, "连接还未完成。")
				phase = "install"
				code = "connection_not_connected"
				reportable = status == "error" || strings.TrimSpace(conn.LastError) != ""
			} else if conn.Credential.AppSecretEnv != "" && strings.TrimSpace(conn.Credential.AppSecretEnv) != "" && !settingsview.EnvIsSet(conn.Credential.AppSecretEnv) {
				status = "warning"
				message = conn.Credential.AppSecretEnv + " 未设置。"
				phase = "credential"
				code = "secret_missing"
				reportable = true
			} else if conn.Credential.TokenEnv != "" && strings.TrimSpace(conn.Credential.TokenEnv) != "" && !settingsview.BotCredentialSecretSet(conn) {
				status = "warning"
				message = conn.Credential.TokenEnv + " 未设置，且未找到已保存的登录凭据。"
				phase = "credential"
				code = "secret_missing"
				reportable = true
			} else if conn.Provider == "weixin" && !settingsview.BotCredentialSecretSet(conn) {
				status = "warning"
				message = "未找到已保存的微信登录凭据。"
				phase = "credential"
				code = "secret_missing"
				reportable = true
			}
			return botConnectionDiagnostic(&conn, conn.ID, status, phase, code, message, reportable), nil
		}
	}
	return botConnectionDiagnostic(nil, id, "missing", "config", "connection_missing", "未找到连接。", true), nil
}

func (a *App) TestBotConnection(id, target string) (BotConnectionDiagnostic, error) {
	cfg, err := a.loadDesktopBotConfig()
	if err != nil {
		return botConnectionDiagnostic(nil, id, "error", "config", "config_load_failed", err.Error(), true), nil
	}
	var conn *config.BotConnectionConfig
	for i := range cfg.Bot.Connections {
		if cfg.Bot.Connections[i].ID == strings.TrimSpace(id) {
			conn = &cfg.Bot.Connections[i]
			break
		}
	}
	if conn == nil {
		return botConnectionDiagnostic(nil, id, "missing", "config", "connection_missing", "未找到连接。", true), nil
	}
	target = firstNonEmptyBot(strings.TrimSpace(target), firstSessionRemoteID(conn.SessionMappings))
	if conn.Provider != "feishu" && conn.Provider != "weixin" {
		return botConnectionDiagnostic(conn, conn.ID, "warning", "send", "test_send_unsupported", "当前渠道暂不支持桌面端主动发送测试消息，可使用诊断检查基础配置。", false), nil
	}
	if target == "" {
		return botConnectionDiagnostic(conn, conn.ID, "warning", "send", "test_target_missing", "请输入测试会话 ID 后再发送测试消息。", false), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var result bot.SendResult
	switch conn.Provider {
	case "feishu":
		feishuCfg := cfg.Bot.Feishu
		feishuCfg.Enabled = true
		feishuCfg.Domain = firstNonEmptyBot(conn.Domain, feishuCfg.Domain)
		feishuCfg.AppID = firstNonEmptyBot(conn.Credential.AppID, feishuCfg.AppID)
		feishuCfg.AppSecretEnv = firstNonEmptyBot(conn.Credential.AppSecretEnv, feishuCfg.AppSecretEnv)
		result, err = feishu.SendText(ctx, feishuCfg, target, "Reasonix bot 测试消息：连接和发送链路可用。")
	case "weixin":
		weixinCfg := cfg.Bot.Weixin
		weixinCfg.Enabled = true
		weixinCfg.AccountID = firstNonEmptyBot(conn.Credential.AccountID, weixinCfg.AccountID)
		weixinCfg.TokenEnv = firstNonEmptyBot(conn.Credential.TokenEnv, weixinCfg.TokenEnv)
		result, err = weixin.SendText(ctx, weixinCfg, target, "Reasonix bot 测试消息：连接和发送链路可用。")
	}
	if err != nil {
		return botConnectionDiagnostic(conn, conn.ID, "error", "send", "test_send_failed", err.Error(), true), nil
	}
	_ = a.rememberBotConnectionRemote(conn.ID, target)
	msg := "测试消息已发送。"
	if result.MessageID != "" {
		msg += " Message ID: " + result.MessageID
	}
	diag := botConnectionDiagnostic(conn, conn.ID, "ok", "send", "test_send_ok", msg, false)
	diag.MessageID = result.MessageID
	return diag, nil
}

// TestDingtalkBot 向最近交互过的钉钉会话发送测试消息，验证凭据与发送链路。
func (a *App) TestDingtalkBot() (BotConnectionDiagnostic, error) {
	cfg, err := a.loadDesktopBotConfig()
	if err != nil {
		return botConnectionDiagnostic(nil, "dingtalk", "error", "config", "config_load_failed", err.Error(), true), nil
	}
	conn, connID, connOK := dingtalkRuntimeConnection(cfg.Bot.Connections)
	clientID := strings.TrimSpace(cfg.Bot.Dingtalk.ClientID)
	if clientID == "" {
		clientID = os.Getenv(strings.TrimSpace(cfg.Bot.Dingtalk.ClientIDEnv))
	}
	secret := strings.TrimSpace(cfg.Bot.Dingtalk.ClientSecret)
	if secret == "" {
		secret = os.Getenv(strings.TrimSpace(cfg.Bot.Dingtalk.SecretEnv))
	}
	if connOK {
		if v := strings.TrimSpace(conn.Credential.AppID); v != "" {
			clientID = v
		}
		if v := strings.TrimSpace(conn.Credential.AppSecretEnv); v != "" {
			secret = os.Getenv(v)
		}
	}
	if clientID == "" || secret == "" {
		return botConnectionDiagnostic(nil, "dingtalk", "warning", "credential", "dingtalk_secret_missing", "钉钉凭据未配置完整（AppKey / AppSecret）。", false), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	// domain 传空：匹配任意 domain 的钉钉 adapter（空 domain 视为匹配任意）。
	result, err := a.botRuntime.TestSendToAdapter(ctx, connID, "", "Reasonix bot 测试消息：钉钉配置与发送链路可用。")
	if err != nil {
		if strings.Contains(err.Error(), "requires a known chat") {
			return botConnectionDiagnostic(nil, "dingtalk", "warning", "send", "dingtalk_test_send_no_chat", "还没有可发送的钉钉会话：请先在钉钉中给机器人发一条消息，之后即可发送测试消息。", false), nil
		}
		return botConnectionDiagnostic(nil, "dingtalk", "error", "send", "dingtalk_test_send_failed", err.Error(), true), nil
	}
	diag := botConnectionDiagnostic(nil, "dingtalk", "ok", "send", "dingtalk_test_send_ok", "测试消息已发送，请检查钉钉会话。", false)
	diag.MessageID = result.MessageID
	return diag, nil
}

func (a *App) startFeishuConnectionInstall(domain string) (BotInstallStartResult, error) {
	// The official registration SDK always begins on the Feishu accounts domain.
	// Lark tenants are detected from the first poll response, then polling moves
	// to the Lark accounts domain for the final credential exchange.
	beginDomain := "feishu"
	data, err := postFeishuInstallForm(feishuAccountsBase(beginDomain), map[string]string{
		"action": "begin", "archetype": "PersonalAgent", "auth_method": "client_secret", "request_user_info": "open_id",
	})
	if err != nil {
		return BotInstallStartResult{OK: false, Provider: "feishu", Domain: domain, Message: err.Error()}, nil
	}
	deviceCode := stringValue(data["device_code"])
	verifyURL := stringValue(data["verification_uri_complete"])
	userCode := stringValue(data["user_code"])
	if deviceCode == "" || verifyURL == "" {
		return BotInstallStartResult{OK: false, Provider: "feishu", Domain: domain, Message: "飞书/Lark 授权响应缺少 device_code 或二维码 URL。"}, nil
	}
	qrURL, err := feishuRegistrationQRCodeURL(verifyURL)
	if err != nil {
		return BotInstallStartResult{OK: false, Provider: "feishu", Domain: domain, Message: err.Error()}, nil
	}
	installID := randomInstallID()
	interval := intValue(data["interval"], 5)
	expireIn := intValue(firstAny(data["expire_in"], data["expires_in"]), 300)
	a.mu.Lock()
	if a.botInstalls == nil {
		a.botInstalls = map[string]*botInstallSession{}
	}
	a.botInstalls[installID] = &botInstallSession{
		Provider: "feishu", Domain: domain, PollDomain: beginDomain, DeviceCode: deviceCode, UserCode: userCode,
		StartedAt: time.Now(), ExpireAt: time.Now().Add(time.Duration(expireIn) * time.Second),
	}
	a.mu.Unlock()
	return BotInstallStartResult{OK: true, Provider: "feishu", Domain: domain, InstallID: installID, URL: qrURL, DeviceCode: deviceCode, UserCode: userCode, Interval: interval, ExpireIn: expireIn}, nil
}

func (a *App) pollFeishuConnectionInstall(installID string, session *botInstallSession) (BotInstallPollResult, error) {
	pollDomain := firstNonEmptyBot(session.PollDomain, session.Domain, "feishu")
	data, statusCode, err := postFeishuInstallFormResult(feishuAccountsBase(pollDomain), map[string]string{"action": "poll", "device_code": session.DeviceCode})
	if err != nil {
		return BotInstallPollResult{Status: "error", Error: err.Error()}, nil
	}
	if errText := stringValue(data["error"]); errText != "" {
		if errText == "authorization_pending" || errText == "slow_down" {
			return BotInstallPollResult{Status: "pending", Message: "等待扫码授权。"}, nil
		}
		a.deleteBotInstall(installID)
		return BotInstallPollResult{Status: "error", Error: firstNonEmptyBot(stringValue(data["error_description"]), errText)}, nil
	}
	if statusCode >= 400 {
		a.deleteBotInstall(installID)
		return BotInstallPollResult{Status: "error", Error: fmt.Sprintf("HTTP %d", statusCode)}, nil
	}
	if feishuInstallDomain(session.Domain, data) == "lark" && pollDomain != "lark" {
		a.mu.Lock()
		if current := a.botInstalls[installID]; current != nil {
			current.PollDomain = "lark"
		}
		a.mu.Unlock()
		return BotInstallPollResult{Status: "pending", Message: "已识别为 Lark 授权，继续等待授权完成。"}, nil
	}
	appID := stringValue(data["client_id"])
	appSecret := stringValue(data["client_secret"])
	if appID == "" || appSecret == "" {
		return BotInstallPollResult{Status: "pending", Message: "等待授权完成。"}, nil
	}
	a.deleteBotInstall(installID)
	domain := feishuInstallDomain(firstNonEmptyBot(pollDomain, session.Domain), data)
	userID := feishuInstallUserID(data)
	secretEnv := "FEISHU_BOT_APP_SECRET"
	if domain == "lark" {
		secretEnv = "LARK_BOT_APP_SECRET"
	}
	if err := upsertDotEnv(secretEnv, appSecret); err != nil {
		return BotInstallPollResult{Status: "error", Error: err.Error()}, nil
	}
	label := "飞书"
	if domain == "lark" {
		label = "Lark"
	}
	conn, err := a.upsertBotConnection(config.BotConnectionConfig{
		ID:         connectionID("feishu", domain),
		Provider:   "feishu",
		Domain:     domain,
		Label:      label,
		Enabled:    true,
		Status:     "connected",
		Access:     botInstallAccess(userID),
		Credential: config.BotConnectionCredential{AppID: appID, AppSecretEnv: secretEnv},
	}, func(c *config.Config) {
		c.Bot.Enabled = true
		c.Bot.Feishu.Enabled = true
		c.Bot.Feishu.Domain = domain
		c.Bot.Feishu.AppID = appID
		c.Bot.Feishu.AppSecretEnv = secretEnv
		c.Bot.Feishu.Mode = "websocket"
		c.Bot.Feishu.RequireMention = true
		c.Bot.Allowlist.FeishuUsers = appendUniqueBotString(c.Bot.Allowlist.FeishuUsers, userID)
	})
	if err != nil {
		return BotInstallPollResult{Status: "error", Error: err.Error()}, nil
	}
	a.refreshBotRuntimeAsync()
	return BotInstallPollResult{Done: true, Status: "connected", Connection: conn, Message: label + " 已连接。"}, nil
}

func (a *App) upsertBotConnection(conn config.BotConnectionConfig, updateLegacy func(*config.Config)) (BotConnectionView, error) {
	now := time.Now().UTC().Format(time.RFC3339)
	if conn.CreatedAt == "" {
		conn.CreatedAt = now
	}
	conn.UpdatedAt = now
	if conn.Status == "" {
		conn.Status = "connected"
	}
	if settingsview.NormalizeBotConnectionToolApprovalMode(conn.ToolApprovalMode) == "" {
		conn.ToolApprovalMode = "ask"
	}
	if conn.ID == "" {
		conn.ID = connectionID(conn.Provider, conn.Domain)
	}
	err := a.applyConfigOnly(func(c *config.Config) error {
		if updateLegacy != nil {
			updateLegacy(c)
		}
		replaced := false
		for i, existing := range c.Bot.Connections {
			if existing.ID == conn.ID {
				conn.CreatedAt = firstNonEmptyBot(existing.CreatedAt, conn.CreatedAt)
				if !botruntime.BotAccessActive(conn.Access) && botruntime.BotAccessActive(existing.Access) {
					conn.Access = existing.Access
				}
				c.Bot.Connections[i] = conn
				replaced = true
				break
			}
		}
		if !replaced {
			c.Bot.Connections = append(c.Bot.Connections, conn)
		}
		return nil
	})
	return settingsview.BotConnectionViewFromConfig(conn), err
}

func (a *App) rememberBotConnectionRemote(id, remoteID string) error {
	id = strings.TrimSpace(id)
	remoteID = strings.TrimSpace(remoteID)
	if id == "" || remoteID == "" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	return a.applyConfigOnly(func(c *config.Config) error {
		for i := range c.Bot.Connections {
			if c.Bot.Connections[i].ID != id {
				continue
			}
			for j := range c.Bot.Connections[i].SessionMappings {
				if c.Bot.Connections[i].SessionMappings[j].RemoteID == remoteID {
					workspaceRoot := firstNonEmptyBot(c.Bot.Connections[i].SessionMappings[j].WorkspaceRoot, c.Bot.Connections[i].WorkspaceRoot)
					scope := settingsview.BotMappingScope(c.Bot.Connections[i].SessionMappings[j].Scope, workspaceRoot)
					c.Bot.Connections[i].SessionMappings[j].Scope = scope
					c.Bot.Connections[i].SessionMappings[j].WorkspaceRoot = settingsview.BotMappingWorkspaceRoot(scope, workspaceRoot)
					c.Bot.Connections[i].SessionMappings[j].UpdatedAt = now
					c.Bot.Connections[i].UpdatedAt = now
					return nil
				}
			}
			scope := settingsview.BotMappingScope("", c.Bot.Connections[i].WorkspaceRoot)
			c.Bot.Connections[i].SessionMappings = append(c.Bot.Connections[i].SessionMappings, config.BotConnectionSessionMapping{
				RemoteID:      remoteID,
				SessionID:     "",
				Scope:         scope,
				WorkspaceRoot: settingsview.BotMappingWorkspaceRoot(scope, c.Bot.Connections[i].WorkspaceRoot),
				UpdatedAt:     now,
			})
			c.Bot.Connections[i].UpdatedAt = now
			return nil
		}
		return nil
	})
}

func (a *App) deleteBotInstall(installID string) {
	a.mu.Lock()
	delete(a.botInstalls, installID)
	a.mu.Unlock()
}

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

// watchCollabMailArrivals registers the process-wide delivery observer (once).
// startup calls it after a.Ctx is captured; the observer itself filters to this
// app's own mail directory before emitting.
func (a *App) watchCollabMailArrivals() {
	collabMailArrivalWatch.Do(func() {
		sessioncollab.OnMailDelivered(a.collabMailArrivalObserver())
	})
}

// collabMailArrivalObserver builds the emitting observer (extracted for tests:
// the event name/payload/dir-filter contract is pinned without the sync.Once).
func (a *App) collabMailArrivalObserver() func(msg sessioncollab.MailMessage, mailDir string) {
	return func(msg sessioncollab.MailMessage, mailDir string) {
		if a == nil || a.ctx == nil {
			return
		}
		if mailDir != config.SessionCollabMailDir() {
			return // 别处目录的投递与本窗口的信件角标无关
		}
		tabcore.RuntimeEventsEmitFallback(a.ctx, collabMailChangedEvent, map[string]string{
			"id":   msg.ID,
			"from": msg.From,
			"to":   msg.To,
		})
	}
}

// beginEffortReadPhase registers one attempt's trail (starting with "start",
// so a timeout before any phase mark still renders) and returns its token.
func (a *App) beginEffortReadPhase(tabID string) uint64 {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	if a.effortPhase.Trails == nil {
		a.effortPhase.Trails = map[string]*appstate.EffortPhaseTrail{}
	}
	a.effortPhase.Gen++
	tr := &appstate.EffortPhaseTrail{
		Gen:    a.effortPhase.Gen,
		Events: []appstate.EffortPhaseEvent{{Phase: "start", At: time.Now()}},
	}
	a.effortPhase.Trails[tabID] = tr
	return tr.Gen
}

// finishEffortReadPhase drops the attempt's trail when gen still owns it —
// after completion the breakdown line already has the full segment times.
func (a *App) finishEffortReadPhase(tabID string, gen uint64) {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	if tr := a.effortPhase.Trails[tabID]; tr != nil && tr.Gen == gen {
		delete(a.effortPhase.Trails, tabID)
	}
}

// effortPhaseMark appends one phase transition; no registered trail means
// no-op (a read not launched through EffortForTab, or one already finished).
func (a *App) effortPhaseMark(tabID, phase string) {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	tr := a.effortPhase.Trails[tabID]
	if tr == nil {
		return
	}
	tr.Events = append(tr.Events, appstate.EffortPhaseEvent{Phase: phase, At: time.Now()})
	if len(tr.Events) > effortPhaseTrailCap {
		tr.Events = append([]appstate.EffortPhaseEvent(nil), tr.Events[len(tr.Events)-effortPhaseTrailCap:]...)
	}
}

// markEffortReadTimedOut flags the attempt (generation-checked) so its
// eventual breakdown line emits after_timeout=true and pairs with the warn.
func (a *App) markEffortReadTimedOut(tabID string, gen uint64) {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	if tr := a.effortPhase.Trails[tabID]; tr != nil && tr.Gen == gen {
		tr.TimedOut = true
	}
}

// effortReadAfterTimeout reports whether the in-flight read for tabID has
// blown its cap so far (read right before the breakdown line is emitted).
func (a *App) effortReadAfterTimeout(tabID string) bool {
	a.effortPhase.Mu.Lock()
	defer a.effortPhase.Mu.Unlock()
	tr := a.effortPhase.Trails[tabID]
	return tr != nil && tr.TimedOut
}

// effortPhaseTrailString renders the trail for the timeout warn line:
// "start=2ms reconcile=1838ms snapshot.load=14ms" — each entry owns the time
// until the next, the last reports its current age. "" when gen no longer
// owns the tab's trail (a newer attempt replaced it): no attribution beats
// the wrong attempt's.
func (a *App) effortPhaseTrailString(tabID string, gen uint64) string {
	a.effortPhase.Mu.Lock()
	tr := a.effortPhase.Trails[tabID]
	if tr == nil || tr.Gen != gen || len(tr.Events) == 0 {
		a.effortPhase.Mu.Unlock()
		return ""
	}
	events := append([]appstate.EffortPhaseEvent(nil), tr.Events...)
	a.effortPhase.Mu.Unlock()
	now := time.Now()
	var b strings.Builder
	for i, ev := range events {
		if i > 0 {
			b.WriteByte(' ')
		}
		end := now
		if i+1 < len(events) {
			end = events[i+1].At
		}
		owned := end.Sub(ev.At)
		if owned < 0 {
			owned = 0
		}
		b.WriteString(ev.Phase)
		b.WriteByte('=')
		b.WriteString(strconv.FormatInt(owned.Milliseconds(), 10))
		b.WriteString("ms")
	}
	return b.String()
}

func (a *App) recordModelSwitchTiming(tabID string, timing *modelSwitchTiming, started time.Time, result *error) {
	timing.Total = time.Since(started)
	if *result != nil {
		timing.Outcome = "failed"
	} else {
		timing.Outcome = "ok"
	}
	slog.Debug(
		"desktop: model switch timing",
		"tab", tabID,
		"outcome", timing.Outcome,
		"total_ms", timing.Total.Milliseconds(),
		"lock_wait_ms", timing.LockWait.Milliseconds(),
		"prepare_ms", timing.Prepare.Milliseconds(),
		"config_ms", timing.Config.Milliseconds(),
		"snapshot_ms", timing.Snapshot.Milliseconds(),
		"build_ms", timing.Build.Milliseconds(),
		"lease_resume_ms", timing.LeaseAndResume.Milliseconds(),
		"swap_persist_ms", timing.SwapAndPersist.Milliseconds(),
	)
	if a.modelSwitchTimingHook != nil {
		a.modelSwitchTimingHook(*timing)
	}
}

func (a *App) ModelsForTab(tabID string) []ModelInfo {
	if cur, ok := a.registry.TabCurrentModel(tabID); ok {
		if !a.registry.RemoteTabLocalProxy(tabID) {
			if infos, err := a.remoteServeModelsForTab(tabID, cur); err == nil {
				return infos
			}
			return []ModelInfo{}
		}
		return a.remoteProxyModelCatalog(cur)
	}
	a.mu.RLock()
	curModel := ""
	workspaceRoot := ""
	var ctrl control.SessionAPI
	if tab := a.tabByIDLocked(tabID); tab != nil {
		curModel = tab.Model
		workspaceRoot = tab.WorkspaceRoot
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	return a.desktopModelCatalog(curModel, workspaceRoot, ctrl)
}

func (a *App) remoteProxyModelCatalog(curModel string) []ModelInfo {
	cfg, err := config.Load()
	if err != nil {
		return []ModelInfo{}
	}
	canonical := curModel
	if current, ok := cfg.ResolveModel(curModel); ok {
		canonical = current.Name + "/" + current.Model
	}
	out := []ModelInfo{}
	for i := range cfg.Providers {
		entry := &cfg.Providers[i]
		if !pickerProviderVisible(cfg, entry) {
			continue
		}
		for _, model := range entry.ChatModelList() {
			ref := entry.Name + "/" + model
			out = append(out, configuredModelInfo(cfg, entry.Name, model, ref == canonical))
		}
	}
	return out
}

func (a *App) desktopModelCatalog(curModel, workspaceRoot string, ctrl control.SessionAPI) []ModelInfo {
	// A cold extension catalog fetch can block on a sidecar RPC, so read it
	// before loading config and without holding App.Mu.
	var extensionCatalog []provider.Descriptor
	if ctrl != nil {
		extensionCatalog = ctrl.ProviderCatalog()
	}
	cfg, err := config.LoadForRoot(workspaceRoot)
	if err != nil {
		return []ModelInfo{}
	}
	if entry, ok := cfg.ResolveModel(curModel); ok {
		curModel = entry.Name + "/" + entry.Model
	}
	out := []ModelInfo{}
	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		if !pickerProviderVisible(cfg, p) {
			continue
		}
		for _, m := range p.ChatModelList() {
			ref := p.Name + "/" + m
			out = append(out, configuredModelInfo(cfg, p.Name, m, ref == curModel))
		}
	}
	return mergeExtensionModelInfos(out, extensionCatalog, curModel)
}

// Model writes own only persisted configuration. Runtime admission applies the
// latest effective snapshot before accepting the next run, including when the
// write came from another process. Saving never requires a visible session.
func (a *App) applyModelConfigChange(mutate func(*config.Config) error) error {
	_, err := a.applyModelConfigChangeWithWarning("model settings", mutate)
	return err
}

func (a *App) applyModelConfigChangeWithWarning(setting string, mutate func(*config.Config) error) (string, error) {
	return a.applyModelConfigChangeWithSave(setting, mutate, nil)
}

func (a *App) applyModelConfigChangeWithSave(setting string, mutate func(*config.Config) error, save func(*config.Config, string) error) (string, error) {
	err := func() error {
		unlock := config.LockUserConfigEdits()
		defer unlock()
		unlockCredentials, err := config.LockUserCredentialEdits()
		if err != nil {
			return err
		}
		defer unlockCredentials()
		cfg, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		baseline := cfg.ModelSettingsBaseline()
		defer cfg.CleanupStagedModelCredentialsLocked(path)
		if err := mutate(cfg); err != nil {
			return err
		}
		if save == nil {
			return cfg.SaveModelSettingsTo(path, baseline)
		}
		return save(cfg, path)
	}()
	if err != nil {
		return "", err
	}
	a.modelSettingsSaved(setting)
	return "", nil
}

func (a *App) modelSettingsSaved(setting string) {
	a.mu.RLock()
	count, active := len(a.tabs), a.activeTabID != ""
	var retry []*WorkspaceTab
	for _, tab := range a.tabs {
		if tab != nil && tab.Ctrl == nil && tab.ModelApplication.StartupRetry {
			retry = append(retry, tab)
		}
	}
	a.mu.RUnlock()
	slog.Debug("model settings persisted", "setting", setting, "visibleSessions", count, "hasActiveSession", active)
	a.refreshActiveTabMetaExtras()
	if a.ctx != nil {
		for _, tab := range retry {
			a.scheduleDeferredStartupBuild(tab.ID)
		}
	}
}

// refreshTabModelSettings runs outside the turn admission read lock. The
// existing rebuild owner protects build/swap; no second scheduling authority.
func (a *App) refreshTabModelSettings(tab *WorkspaceTab) error {
	a.runtimeRebuildMu.Lock()
	defer a.runtimeRebuildMu.Unlock()
	tab.TurnStartMu.Lock()
	defer tab.TurnStartMu.Unlock()
	for {
		if err := a.reqCtx().Err(); err != nil {
			return err
		}
		current := a.controllerForTab(tab)
		snapshot, ok := current.(modelSettingsSnapshot)
		if !ok {
			return nil
		}
		applied, attempted, err := snapshot.ModelSettingsState()
		if err != nil {
			return fmt.Errorf("read saved model settings: %w", err)
		}
		if applied == attempted {
			return nil
		}
		if err := a.rebuildSettingTurnLocked("saved model settings", tab, false, true); err != nil {
			if errors.Is(err, errModelSettingsSuperseded) {
				continue
			}
			if current != nil {
				a.mu.Lock()
				if a.ownsRuntimeTabLocked(tab) && tab.Ctrl == current {
					tab.ModelApplication.Failure = &modelSettingsApplyFailure{Controller: current, Revision: attempted, Message: modelSettingsIssue("apply_failed", err).Message}
				}
				a.mu.Unlock()
			}
			return fmt.Errorf("model settings were saved but this session could not apply them: %w", err)
		}
		return nil
	}
}

func (a *App) sessionPathForSettingsRebuild(tab *WorkspaceTab) string {
	if path := a.reconciledSessionPathForTab(tab); path != "" {
		return path
	}
	return a.currentSessionPathFor(tab)
}

// ApplyModelSettings checks the edit precondition under the SAME file lock as
// the mutation. Replaying an old request cannot silently overwrite newer state.
func (a *App) ApplyModelSettings(change ModelSettingsChange) (result ModelSettingsResult) {
	a.modelSettingsSubmitMu.Lock()
	defer a.modelSettingsSubmitMu.Unlock()
	result = emptyModelSettingsResult()
	result.RequestID = change.RequestID
	raw, marshalErr := json.Marshal(change)
	if marshalErr != nil {
		result.Issues = append(result.Issues, modelSettingsIssue("validation", marshalErr))
		return result
	}
	mac := hmac.New(sha256.New, settingsview.ProviderStateFingerprintKey)
	_, _ = mac.Write(raw)
	digest := hex.EncodeToString(mac.Sum(nil))
	if receipt, ok := a.modelSettingsReceipts[change.RequestID]; ok {
		if receipt.digest != digest {
			result.Issues = append(result.Issues, ModelSettingsIssue{Code: "request_conflict", Message: "requestId was already used for a different edit"})
			return result
		}
		return receipt.result
	}
	defer func() {
		if change.RequestID == "" {
			return
		}
		if a.modelSettingsReceipts == nil {
			a.modelSettingsReceipts = map[string]modelSettingsReceipt{}
		}
		a.modelSettingsReceipts[change.RequestID] = modelSettingsReceipt{digest, result}
		a.modelSettingsReceiptOrder = append(a.modelSettingsReceiptOrder, change.RequestID)
		if len(a.modelSettingsReceiptOrder) > 128 {
			delete(a.modelSettingsReceipts, a.modelSettingsReceiptOrder[0])
			a.modelSettingsReceiptOrder = a.modelSettingsReceiptOrder[1:]
		}
	}()
	if err := validateModelSettingsFields(change); err != nil {
		result.Issues = append(result.Issues, modelSettingsIssue("validation", err))
		return result
	}
	if strings.TrimSpace(change.RequestID) == "" || strings.TrimSpace(change.ExpectedFingerprint) == "" {
		result.Issues = append(result.Issues, modelSettingsIssue("validation", fmt.Errorf("requestId and expectedFingerprint are required; reload settings before saving")))
		return result
	}
	err := func() error {
		unlock := config.LockUserConfigEdits()
		defer unlock()
		// Every edit precondition includes credential state. Keep external
		// credential-only writers outside compare, stage and config commit.
		unlockCredentials, err := config.LockUserCredentialEdits()
		if err != nil {
			return err
		}
		defer unlockCredentials()
		c, path, err := a.loadDesktopUserConfigForEdit()
		if err != nil {
			return err
		}
		result.Revision = modelSettingsEditFingerprint(c)
		if result.Revision != change.ExpectedFingerprint {
			return fmt.Errorf("model settings changed; reload and review the current values before saving")
		}
		baseline := c.ModelSettingsBaseline()
		defer c.CleanupStagedModelCredentialsLocked(path)
		if err := applyModelSettingsChange(c, change, &result); err != nil {
			return err
		}
		if change.Kind == "protocol_upgrade" {
			var changed bool
			changed, err = config.UpgradeDeepSeekProviderProtocolLocked(path, change.Name)
			if err == nil && !changed {
				err = fmt.Errorf("provider is not eligible for protocol upgrade")
			}
		} else if change.Kind == "preference" && change.Field == "search" {
			err = c.SaveWebSearchModelTo(path)
		} else {
			err = c.SaveModelSettingsTo(path, baseline)
		}
		if err != nil {
			return err
		}
		result.Persisted = true
		if saved, _, readErr := a.loadDesktopUserConfigForView(); readErr == nil {
			result.Revision = modelSettingsEditFingerprint(saved)
		}
		return nil
	}()
	if err != nil {
		result.Issues = append(result.Issues, modelSettingsIssue("save_failed", err))
		return result
	}
	a.modelSettingsSaved(change.Kind)
	status := a.GetModelSettingsApplication()
	result.Application, result.Targets, result.Issues = status.Application, status.Targets, status.Issues
	return result
}

// GetModelSettingsRequest recovers a known result after a bridge interruption.
// No receipt after restart/eviction means unknown; callers must not infer that
// a write failed or automatically repeat it.
func (a *App) GetModelSettingsRequest(requestID string) ModelSettingsResult {
	a.modelSettingsSubmitMu.Lock()
	receipt, ok := a.modelSettingsReceipts[requestID]
	a.modelSettingsSubmitMu.Unlock()
	if !ok {
		result := emptyModelSettingsResult()
		result.RequestID = requestID
		result.Issues = append(result.Issues, ModelSettingsIssue{Code: "unknown_result", Message: "The save result could not be confirmed. Review the current settings before saving again."})
		return result
	}
	result := receipt.result
	if result.Persisted {
		status := a.GetModelSettingsApplication()
		result.Application, result.Targets, result.Issues = status.Application, status.Targets, status.Issues
	}
	return result
}

// Status is derived from the owning runtime and current disk config; it cannot
// be lost by an event race, app restart or changing the active tab.
func (a *App) GetModelSettingsApplication() ModelSettingsResult {
	result := emptyModelSettingsResult()
	result.Persisted = true
	if cfg, _, err := a.loadDesktopUserConfigForView(); err == nil {
		result.Revision = modelSettingsEditFingerprint(cfg)
	} else {
		result.Application = "failed"
		result.Issues = append(result.Issues, modelSettingsIssue("read_failed", err))
	}
	a.mu.RLock()
	tabs := append([]*WorkspaceTab(nil), a.runtimeTabsLocked()...)
	controllers := make([]modelSettingsSnapshot, len(tabs))
	failures := make([]*modelSettingsApplyFailure, len(tabs))
	titles := make([]string, len(tabs))
	for i, tab := range tabs {
		if tab != nil {
			controllers[i], _ = tab.Ctrl.(modelSettingsSnapshot)
			failures[i] = tab.ModelApplication.Failure
			titles[i] = tab.TopicTitle
			if titles[i] == "" {
				titles[i] = tab.Label
			}
		}
	}
	a.mu.RUnlock()
	for i, tab := range tabs {
		if tab == nil {
			continue
		}
		snapshot := controllers[i]
		if snapshot == nil {
			continue
		}
		applied, desired, err := snapshot.ModelSettingsState()
		state := "applied"
		if err != nil {
			state = "failed"
			result.Application = "failed"
			result.Issues = append(result.Issues, modelSettingsIssue("read_failed", err))
		} else if applied != desired {
			state = "pending"
			if failure := failures[i]; failure != nil && failure.Revision == desired {
				state = "failed"
				result.Application = "failed"
				result.Issues = append(result.Issues, ModelSettingsIssue{Code: "apply_failed", Message: failure.Message})
			}
			if result.Application != "failed" {
				result.Application = "pending"
			}
		}
		result.Targets = append(result.Targets, ModelSettingsTarget{TabID: tab.ID, Title: titles[i], Application: state, AppliedRevision: applied, DesiredRevision: desired})
	}
	a.appendRemoteModelSettingsStatus(&result)
	if result.Application == "not_required" && len(result.Targets) > 0 {
		result.Application = "applied"
	}
	return result
}

func (a *App) RetryModelSettingsApplication(tabID string) ModelSettingsResult {
	a.registry.Mu.Lock()
	remote := a.registry.Tabs[tabID] != nil
	a.registry.Mu.Unlock()
	if remote {
		_, _, err := a.ensureRemoteModelSettings(tabID)
		result := a.GetModelSettingsApplication()
		if err != nil {
			result.Application = "failed"
			result.Issues = append(result.Issues, modelSettingsIssue("apply_failed", err))
		}
		return result
	}
	a.mu.RLock()
	tab := a.tabByEventSinkIDLocked(tabID)
	a.mu.RUnlock()
	var err error
	if tab == nil || tab.ID != tabID {
		err = fmt.Errorf("session is no longer available")
	} else {
		err = a.refreshTabModelSettings(tab)
	}
	result := a.GetModelSettingsApplication()
	if err != nil {
		result.Application = "failed"
		result.Issues = append(result.Issues, modelSettingsIssue("apply_failed", err))
	}
	return result
}

// snapshotSettingsRebuildSource secures the outgoing runtime before migrating
// it. Callers hold runtimeRebuildMu and the tab's turn admission gate.
func (a *App) snapshotSettingsRebuildSource(tab *WorkspaceTab, old control.SessionAPI, path, setting string) error {
	if err := a.ensureTabSessionLeaseForRebuild(tab, path, setting); err != nil {
		return err
	}
	// A previous failed publication may have lost its lease. Reacquiring the
	// OS lock must also restore write authority before the migration snapshot;
	// otherwise every retry remains stale.
	if err := bindTabWriteAuthority(tab, old); err != nil {
		return err
	}
	return a.snapshotTabForAction(tab, "rebuilding settings")
}

// Runtime settings belong to the runtime owner, including a detached owner.
// Foreground actions still resolve their tab through tabByID/beginTabTurn.
func (a *App) ownsRuntimeTabLocked(tab *WorkspaceTab) bool {
	if tab == nil {
		return false
	}
	if a.tabs[tab.ID] == tab {
		return true
	}
	for _, detached := range a.detachedSessions {
		if detached == tab {
			return true
		}
	}
	return false
}

func (a *App) recordTabStartupFailure(tab *WorkspaceTab, buildGeneration uint64, wailsCtx context.Context, err error) {
	a.mu.Lock()
	if a.tabBuildSupersededLocked(tab, buildGeneration) {
		a.mu.Unlock()
		return
	}
	leaseHeld, save := a.markTabStartupFailureLocked(tab, err, keepStartupRestore)
	tab.ReleaseSessionLease()
	a.mu.Unlock()
	a.writeTabsSaveRequest(save)
	if leaseHeld {
		a.scheduleDeferredStartupBuild(tab.ID)
		tabID := tab.ID
		// The deferred loop retries every 2s and re-enters this path. Only the
		// first transition to lease_blocked needs the explicit meta push — a
		// repeated push would re-fetch the same list and churn the frontend.
		a.mu.RLock()
		rt := a.runtimeForTabLocked(tab)
		alreadyBlocked := rt != nil && rt.Phase == sessionRuntimeLeaseBlocked && rt.Issue != nil && rt.Issue.Code == "session_lease_held"
		a.mu.RUnlock()
		if alreadyBlocked {
			a.emitReady(wailsCtx, tab.ID)
			return
		}
		// Failed startup emits no agent events. Publish the lease-blocked meta
		// explicitly so the frontend can offer takeover.
		procutil.GoSafe("tab-meta-push-lease", func() {
			if a.tabs[tabID] == nil {
				return
			}
			a.emitRuntimeEvent(tabMetaRefreshEventChannel, TabMetaRefreshEvent{TabID: tabID, Meta: a.MetaForTab(tabID)})
		}, a.panicSink)
	}
	a.emitReady(wailsCtx, tab.ID)
}

func (a *App) rejectStaleStartupModelSettings(tab *WorkspaceTab, ctrl control.SessionAPI, generation uint64, ctx context.Context, abandon func()) bool {
	stale, err := modelSettingsNeedApply(ctrl)
	if err == nil && !stale {
		return false
	}
	abandon()
	if err == nil {
		err = errModelSettingsSuperseded
	}
	a.recordTabStartupFailure(tab, generation, ctx, err)
	if stale {
		a.scheduleDeferredStartupBuild(tab.ID)
	}
	return true
}

func (a *App) finishStartupPublication(tab *WorkspaceTab, ctrl control.SessionAPI, wailsCtx context.Context) {
	// A directly-opened session announces itself to a resident serve so the
	// remote side can watch it read-only and reclaim it (see
	// adoptSessionFromLocalServe). First-open path of the takeover flow.
	if path := strings.TrimSpace(tabCurrentSessionPath(tab)); path != "" && !tab.ReadOnly {
		a.attachTakeoverMirror(tab.ID, path)
		go a.adoptSessionFromLocalServe(tab.ID, path)
	}
	recoverPendingTurnProjections(tab, ctrl)
	a.emitReady(wailsCtx, tab.ID)
	if inbox, ok := ctrl.(interface{ NotifyInboxRuntimeReady() }); ok {
		go inbox.NotifyInboxRuntimeReady()
	}
}

// DeleteProvider commits removal; each runtime resolves its fallback next run.
func (a *App) DeleteProvider(name string) error {
	return a.deleteProviderAndRetargetTabs(name)
}

// RemoveProviderAccess hides one provider access card. The plural form keeps
// official provider profiles represented by a single card failure-atomic.
func (a *App) RemoveProviderAccess(name string) error {
	return a.RemoveProviderAccesses([]string{name})
}

func (a *App) RemoveProviderAccesses(rawNames []string) error {
	names := settingsview.UniqueNonEmptyStrings(rawNames)
	if len(names) == 0 {
		return fmt.Errorf("remove provider access: provider list is empty")
	}
	cfg, _, err := a.loadDesktopUserConfigForView()
	if err != nil {
		return err
	}
	if len(names) > 1 && isAtomicCustomProviderGroup(cfg, names) {
		return a.deleteProvidersAndRetargetTabs(names)
	}
	officialKind := ""
	for _, name := range names {
		p, ok := cfg.Provider(name)
		if !ok {
			return fmt.Errorf("remove provider access: provider %q not found", name)
		}
		kind := settingsview.OfficialProviderKindFromEntry(*p)
		if kind == "" {
			if len(names) == 1 {
				return a.deleteProviderAndRetargetTabs(name)
			}
			return fmt.Errorf("remove provider access: custom provider %q cannot be removed as part of a group", name)
		}
		if officialKind != "" && kind != officialKind {
			return fmt.Errorf("remove provider access: providers do not belong to one official group")
		}
		officialKind = kind
	}
	return a.removeBuiltInProviderAccessAndRetargetTabs(names)
}

func (a *App) loadProviderRemovalConfigForEdit(root string) (*config.Config, string, error) {
	cfg, path, err := a.loadDesktopUserConfigForEditForRoot(root)
	if err != nil {
		return nil, "", err
	}
	for i := range cfg.Providers {
		cfg.Providers[i].ResolveAPIKeyForRoot(root)
	}
	return cfg, path, nil
}

func (a *App) planProviderRemoval(names []string, official bool) (providerRemovalPlan, error) {
	root := a.activeWorkspaceRoot()
	unlock, err := lockProviderRemovalState()
	if err != nil {
		return providerRemovalPlan{}, err
	}
	defer unlock()
	cfg, _, err := a.loadProviderRemovalConfigForEdit(root)
	if err != nil {
		return providerRemovalPlan{}, err
	}
	if official {
		if err := validateOfficialProviderRemoval(cfg, names); err != nil {
			return providerRemovalPlan{}, err
		}
	} else {
		if len(names) > 1 && !isAtomicCustomProviderGroup(cfg, names) {
			return providerRemovalPlan{}, fmt.Errorf("remove provider: custom provider group is not supported")
		}
		for _, name := range names {
			p, ok := cfg.Provider(name)
			if !ok {
				return providerRemovalPlan{}, fmt.Errorf("remove provider: %q not found", name)
			}
			if settingsview.IsOfficialBuiltInProvider(*p) {
				return providerRemovalPlan{}, fmt.Errorf("remove provider: %q is now an official provider; retry", name)
			}
		}
	}
	targets := names
	fallbackRef := providerAccessFallbackRef(cfg, targets)
	if official {
		targets = officialProviderRemovalTargets(names)
		fallbackRef = providerAccessFallbackRef(cfg, targets)
	}
	return providerRemovalPlan{
		config: cfg, root: root, targets: targets, fallbackRef: fallbackRef,
		fingerprint: providerRemovalStateFingerprint(cfg, settingsview.ProviderCredentialsRevision()),
	}, nil
}

func (a *App) commitOfficialProviderRemoval(plan providerRemovalPlan, names []string) (string, error) {
	unlock, err := lockProviderRemovalState()
	if err != nil {
		return "", err
	}
	defer unlock()
	fresh, path, err := a.loadProviderRemovalConfigForEdit(plan.root)
	if err != nil {
		return "", err
	}
	if err := validateOfficialProviderRemoval(fresh, names); err != nil {
		return "", fmt.Errorf("provider configuration changed while removing access; retry: %w", err)
	}
	if err := validateProviderRemovalFingerprint(fresh, plan.fingerprint); err != nil {
		return "", err
	}
	baseline := fresh.ModelSettingsBaseline()
	fallbackRef := providerAccessFallbackRef(fresh, plan.targets)
	retargetProviderReferences(fresh, plan.targets, fallbackRef)
	settingsview.RemoveProviderAccess(fresh, plan.targets...)
	return fallbackRef, fresh.SaveModelSettingsTo(path, baseline)
}

func (a *App) commitCustomProviderRemovals(plan providerRemovalPlan) (string, error) {
	unlock, err := lockProviderRemovalState()
	if err != nil {
		return "", err
	}
	defer unlock()
	fresh, path, err := a.loadProviderRemovalConfigForEdit(plan.root)
	if err != nil {
		return "", err
	}
	for _, name := range plan.targets {
		p, ok := fresh.Provider(name)
		if !ok {
			return "", fmt.Errorf("provider configuration changed while removing %q; retry", name)
		}
		if settingsview.IsOfficialBuiltInProvider(*p) {
			return "", fmt.Errorf("provider configuration changed while removing %q; it is now an official provider; retry", name)
		}
	}
	if err := validateProviderRemovalFingerprint(fresh, plan.fingerprint); err != nil {
		return "", err
	}
	baseline := fresh.ModelSettingsBaseline()
	fallbackRef := providerAccessFallbackRef(fresh, plan.targets)
	// Config.RemoveProvider has a compatibility fallback across every configured
	// provider. Settings access removal is narrower: hidden providers must not
	// silently become the new default after restart. Retarget first so the
	// persisted config and every rebuilt tab use the same visible provider. Keep
	// the historical provider-only persisted form while the runtime uses the
	// exact provider/model reference returned below.
	persistedFallback := fallbackRef
	if providerName, _, ok := strings.Cut(fallbackRef, "/"); ok {
		persistedFallback = providerName
	}
	retargetProviderReferences(fresh, plan.targets, persistedFallback)
	for _, name := range plan.targets {
		if err := fresh.RemoveProvider(name); err != nil {
			return "", err
		}
	}
	settingsview.RemoveProviderAccess(fresh, plan.targets...)
	return fallbackRef, fresh.SaveModelSettingsTo(path, baseline)
}

func (a *App) removeBuiltInProviderAccessAndRetargetTabs(names []string) error {
	plan, err := a.planProviderRemoval(names, true)
	if err != nil {
		return err
	}
	if _, err := a.commitOfficialProviderRemoval(plan, names); err != nil {
		return err
	}
	a.modelSettingsSaved("provider access")
	return nil
}

func (a *App) deleteProviderAndRetargetTabs(name string) error {
	return a.deleteProvidersAndRetargetTabs([]string{name})
}

func (a *App) deleteProvidersAndRetargetTabs(rawNames []string) error {
	names := settingsview.UniqueNonEmptyStrings(rawNames)
	if len(names) == 0 {
		return fmt.Errorf("remove provider: empty provider name")
	}
	plan, err := a.planProviderRemoval(names, false)
	if err != nil {
		return err
	}
	if _, err := a.commitCustomProviderRemovals(plan); err != nil {
		return err
	}
	a.modelSettingsSaved("provider")
	return nil
}

// TestProviderModel sends a bounded, tool-free probe through the configured
// adapter. It does not create a session or change persisted settings.
func (a *App) TestProviderModel(p ProviderView, model, key string) error {
	root := a.activeWorkspaceRoot()
	cfg, err := config.LoadForRootWithoutCredentialsReadOnly(root)
	if err != nil {
		return err
	}
	if err := settingsview.SaveProviderConfig(cfg, p); err != nil {
		return err
	}
	entry, ok := cfg.ResolveModel(p.Name + "/" + strings.TrimSpace(model))
	if !ok {
		return fmt.Errorf("model is not in this provider's configured list")
	}
	entry.ResolveAPIKeyForRoot(root)
	if strings.TrimSpace(key) != "" {
		copied := entry.WithAPIKeyForProbe(key)
		entry = &copied
	}
	client, err := boot.NewProviderWithProxy(entry, settingsview.WithProbeDirectHost(a.networkProxySpecForRoot(root), entry.BaseURL, p.NoProxy))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.reqCtx(), 20*time.Second)
	defer cancel()
	chunks, err := client.Stream(ctx, provider.Request{Messages: []provider.Message{{Role: provider.RoleUser, Content: "Reply with OK."}}, MaxTokens: 16})
	if err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case chunk, open := <-chunks:
			if !open {
				return fmt.Errorf("provider closed the connection without a response")
			}
			if chunk.Err != nil {
				return chunk.Err
			}
			if chunk.Type == provider.ChunkText && strings.TrimSpace(chunk.Text) != "" {
				return nil
			}
			if chunk.Type == provider.ChunkDone {
				return nil
			}
		}
	}
}

// TestProviderModelTimed probes connectivity and additionally measures the
// first-token latency and generation throughput. It keeps max_tokens small so
// the probe stays cheap, and clips the preview.
func (a *App) TestProviderModelTimed(p ProviderView, model, key string) ProviderModelProbeResult {
	root := a.activeWorkspaceRoot()
	cfg, err := config.LoadForRootWithoutCredentialsReadOnly(root)
	if err != nil {
		return ProviderModelProbeResult{Error: err.Error()}
	}
	if err := settingsview.SaveProviderConfig(cfg, p); err != nil {
		return ProviderModelProbeResult{Error: err.Error()}
	}
	entry, ok := cfg.ResolveModel(p.Name + "/" + strings.TrimSpace(model))
	if !ok {
		return ProviderModelProbeResult{Error: "model is not in this provider's configured list"}
	}
	entry.ResolveAPIKeyForRoot(root)
	if strings.TrimSpace(key) != "" {
		copied := entry.WithAPIKeyForProbe(key)
		entry = &copied
	}
	client, err := boot.NewProviderWithProxy(entry, settingsview.WithProbeDirectHost(a.networkProxySpecForRoot(root), entry.BaseURL, p.NoProxy))
	if err != nil {
		return ProviderModelProbeResult{Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(a.reqCtx(), 30*time.Second)
	defer cancel()

	started := time.Now()
	chunks, err := client.Stream(ctx, provider.Request{
		Messages:  []provider.Message{{Role: provider.RoleUser, Content: "Count from 1 to 20."}},
		MaxTokens: 128,
	})
	if err != nil {
		return ProviderModelProbeResult{Error: err.Error()}
	}

	var (
		firstDeltaAt time.Time
		lastDeltaAt  time.Time
		outputTokens int
		preview      strings.Builder
	)
	for {
		select {
		case <-ctx.Done():
			return ProviderModelProbeResult{Error: ctx.Err().Error()}
		case chunk, open := <-chunks:
			if !open {
				if firstDeltaAt.IsZero() {
					return ProviderModelProbeResult{Error: "provider closed the connection without a response"}
				}
				return buildProbeResult(started, firstDeltaAt, lastDeltaAt, outputTokens, preview.String())
			}
			if chunk.Err != nil {
				return ProviderModelProbeResult{Error: chunk.Err.Error()}
			}
			if chunk.Usage != nil && chunk.Usage.CompletionTokens > 0 {
				outputTokens = chunk.Usage.CompletionTokens
			}
			if chunk.Type == provider.ChunkText || chunk.Type == provider.ChunkReasoning {
				if chunk.Text == "" {
					continue
				}
				now := time.Now()
				if firstDeltaAt.IsZero() {
					firstDeltaAt = now
				}
				lastDeltaAt = now
				if chunk.Type == provider.ChunkText && preview.Len() < 120 {
					preview.WriteString(chunk.Text)
				}
			}
			if chunk.Type == provider.ChunkDone {
				return buildProbeResult(started, firstDeltaAt, lastDeltaAt, outputTokens, preview.String())
			}
		}
	}
}

// FetchProviderModelCatalogDraft discovers models using an unsaved credential.
// Draft secrets are request-local and never enter the settings response or cache.
func (a *App) FetchProviderModelCatalogDraft(p ProviderView, key string) ([]ProviderModelCapabilityView, error) {
	root := a.activeWorkspaceRoot()
	// Capture persisted identity separately from the editor draft. Draft routes
	// may differ legitimately; a saved provider changing during discovery may not.
	savedIdentity := func() string {
		cfg, err := config.LoadForRootWithoutCredentialsReadOnly(root)
		if err != nil {
			return ""
		}
		for _, entry := range cfg.Providers {
			if entry.Name == p.Name {
				return settingsview.ProviderModelCatalogFingerprint(entry)
			}
		}
		return ""
	}
	before := savedIdentity()
	e := config.ProviderEntry{
		Name:       p.Name,
		Kind:       p.Kind,
		BaseURL:    p.BaseURL,
		ModelsURL:  strings.TrimSpace(p.ModelsURL),
		APIKeyEnv:  p.APIKeyEnv,
		Headers:    p.Headers,
		AuthHeader: p.AuthHeader,
		NoProxy:    p.NoProxy,
		ChatURL:    p.ChatURL,
		RequestURL: p.RequestURL,
	}
	started := time.Now()
	credentialsRevision := config.CredentialStoreRevision()
	e.ResolveAPIKeyForRoot(root)
	if strings.TrimSpace(key) != "" {
		e = e.WithAPIKeyForProbe(key)
	}
	ctx, cancel := context.WithTimeout(a.reqCtx(), 15*time.Second)
	defer cancel()
	models, err := e.FetchModelCatalogWithProxy(ctx, settingsview.WithProbeDirectHost(a.networkProxySpecForRoot(root), e.BaseURL, p.NoProxy))
	if err != nil {
		return []ProviderModelCapabilityView{}, err
	}
	// Credential changes invalidate a result even when the endpoint stayed the same.
	unlockConfig := config.LockUserConfigEdits()
	defer unlockConfig()
	unlockCredentials, err := config.LockUserCredentialEdits()
	if err != nil {
		return []ProviderModelCapabilityView{}, err
	}
	defer unlockCredentials()
	if credentialsRevision != config.CredentialStoreRevision() || before != savedIdentity() {
		return []ProviderModelCapabilityView{}, fmt.Errorf("model discovery configuration changed; fetch again")
	}
	capabilities := config.NewModelCapabilityResolver()
	if strings.TrimSpace(key) != "" {
		capabilities = config.NewTransientModelCapabilityResolver()
	}
	capabilities.PutCatalogAt(e, models, started)
	// Only adapter facts enter the cache. User choices apply to the returned view.
	if cfg, err := config.LoadForRootWithoutCredentialsReadOnly(root); err == nil {
		for _, saved := range cfg.Providers {
			if saved.Name == p.Name {
				e.PresetID, e.Vision = saved.PresetID, saved.Vision
				break
			}
		}
	}
	e.VisionModels = p.VisionModels
	e.ModelOverrides = settingsview.ProviderModelOverridesForSave(p.ModelOverrides, nil)
	result := make([]ProviderModelCapabilityView, 0, len(models))
	for _, model := range models {
		entry := e
		entry.Model = model.ID
		resolved := capabilities.Resolve(&entry)
		result = append(result, settingsview.ModelCapabilityView(resolved))
	}
	return result, nil
}

// TerminalWorkspaceForTab returns the terminal state for the currently active
// tab. The backend owns workspace resolution; renderer-supplied filesystem roots
// are never accepted.
func (a *App) TerminalWorkspaceForTab(tabID string) (TerminalWorkspaceView, error) {
	view := emptyTerminalWorkspaceView()
	target, err := a.terminalTargetForTab(tabID, false)
	if err != nil {
		if errors.Is(err, errTerminalRemote) {
			view.Reason = err.Error()
			return view, nil
		}
		return view, err
	}
	view.ReadOnly = target.readOnly
	available, reason := terminalPlatformAvailable()
	view.Available = available
	view.Reason = reason
	view.Shells = terminalShellOptions()
	if a.terminals != nil {
		view.Sessions = a.terminals.list(target.workspaceKey)
	}
	return view, nil
}

// TerminalOutputForTab returns a bounded snapshot of the selected session's
// output. It is an explicit user action for adding terminal context to chat;
// terminal output is never injected into provider prompts automatically.
func (a *App) TerminalOutputForTab(tabID, sessionID string) (string, error) {
	target, err := a.terminalTargetForTab(tabID, false)
	if err != nil {
		return "", err
	}
	if a.terminals == nil {
		return "", errTerminalManagerOff
	}
	return a.terminals.snapshot(target.workspaceKey, sessionID), nil
}

// CreateTerminalForTab starts an interactive shell at a workspace-relative
// file or directory. Files resolve to their parent directory after an os.Stat;
// symlinked directories are checked against the canonical workspace root.
func (a *App) CreateTerminalForTab(tabID, rel, shellID string) (TerminalSessionView, error) {
	target, err := a.terminalTargetForTab(tabID, true)
	if err != nil {
		return TerminalSessionView{}, err
	}
	releaseAdmission, err := a.beginWorkspaceRuntimeAdmission(target.workspaceRoot)
	if err != nil {
		return TerminalSessionView{}, err
	}
	defer releaseAdmission()
	available, reason := terminalPlatformAvailable()
	if !available {
		return TerminalSessionView{}, errors.New(reason)
	}
	dir, err := resolveTerminalStartDir(target.workspaceRoot, rel)
	if err != nil {
		return TerminalSessionView{}, err
	}
	command, err := resolveTerminalCommand(target.workspaceRoot, shellID)
	if err != nil {
		return TerminalSessionView{}, err
	}
	if err := a.revalidateTerminalTarget(target, true); err != nil {
		return TerminalSessionView{}, err
	}
	if a.terminals == nil {
		return TerminalSessionView{}, errTerminalManagerOff
	}
	return a.terminals.create(target.tabID, target.workspaceKey, dir, command)
}

func (a *App) ResizeTerminalForTab(tabID, sessionID string, cols, rows int) error {
	target, err := a.terminalTargetForTab(tabID, true)
	if err != nil {
		return err
	}
	if a.terminals == nil {
		return errTerminalManagerOff
	}
	return a.terminals.resize(target.workspaceKey, sessionID, cols, rows)
}

func (a *App) CloseTerminalForTab(tabID, sessionID string) error {
	target, err := a.terminalTargetForTab(tabID, true)
	if err != nil {
		return err
	}
	if a.terminals == nil {
		return errTerminalManagerOff
	}
	return a.terminals.closeTerminal(target.workspaceKey, sessionID)
}

func (a *App) RenameTerminalForTab(tabID, sessionID, title string) error {
	target, err := a.terminalTargetForTab(tabID, true)
	if err != nil {
		return err
	}
	if a.terminals == nil {
		return errTerminalManagerOff
	}
	return a.terminals.rename(target.workspaceKey, sessionID, title)
}

func (a *App) terminalTargetForTab(tabID string, requireWritable bool) (terminalTarget, error) {
	tabID = strings.TrimSpace(tabID)
	a.mu.RLock()
	activeID := a.activeTabID
	if tabID == "" {
		tabID = activeID
	}
	if tabID == "" || tabID != activeID {
		a.mu.RUnlock()
		return terminalTarget{}, errTerminalStaleTab
	}
	tab := a.tabByIDLocked(tabID)
	if tab == nil {
		a.mu.RUnlock()
		return terminalTarget{}, errTerminalStaleTab
	}
	root := tab.WorkspaceRoot
	readOnly := tab.ReadOnly
	a.mu.RUnlock()

	if requireWritable && readOnly {
		return terminalTarget{}, readOnlyChannelErr()
	}
	base, err := workspaceBaseFromRoot(root)
	if err != nil {
		return terminalTarget{}, err
	}
	base, err = canonicalDirectory(base)
	if err != nil {
		return terminalTarget{}, fmt.Errorf("resolve terminal workspace: %w", err)
	}
	return terminalTarget{
		tabID:         tabID,
		workspaceRoot: base,
		workspaceKey:  tabID + "\x00" + filepath.Clean(base),
		readOnly:      readOnly,
	}, nil
}

func (a *App) revalidateTerminalTarget(target terminalTarget, requireWritable bool) error {
	a.mu.RLock()
	tab := a.tabByIDLocked(target.tabID)
	valid := tab != nil && a.activeTabID == target.tabID
	readOnly := valid && tab.ReadOnly
	root := ""
	if valid {
		root = tab.WorkspaceRoot
	}
	a.mu.RUnlock()
	if !valid {
		return errTerminalStaleTab
	}
	if requireWritable && readOnly {
		return readOnlyChannelErr()
	}
	base, err := workspaceBaseFromRoot(root)
	if err != nil {
		return err
	}
	base, err = canonicalDirectory(base)
	if err != nil || filepath.Clean(base) != target.workspaceRoot {
		return errTerminalStaleTab
	}
	return nil
}

// WriteTerminalForTab holds the project runtime admission through the process
// write so a merge reservation cannot begin between target resolution and the
// command becoming observable in the workspace.
func (a *App) WriteTerminalForTab(tabID, sessionID, data string) error {
	target, err := a.terminalTargetForTab(tabID, true)
	if err != nil {
		return err
	}
	releaseAdmission, err := a.beginWorkspaceRuntimeAdmission(target.workspaceRoot)
	if err != nil {
		return err
	}
	defer releaseAdmission()
	if a.terminals == nil {
		return errTerminalManagerOff
	}
	return a.terminals.write(target.workspaceKey, sessionID, []byte(data))
}

// startupRecoverFailedInstall kicks the recovery pass in the background. A
// method (not an inline goSafe call site) so tests can pin that the startup
// chain actually invokes the recovery.
func (a *App) startupRecoverFailedInstall() {
	procutil.GoSafe("recoverFailedInstall", runUpdateApplyFailureRecovery, a.panicSink)
}

// fallbackSwitch executes task 242's model swap for the session identified
// by selfPath: it finds that session's tab and hands the swap to the existing
// SetModelForTab (build+swap under the same locks a manual switch uses). The
// path check is the guard against collateral damage — a background collab
// session hitting quota must never retarget the user's active tab. Returning
// an error is safe by construction: absorbQuotaForFallback then surfaces the
// original quota error unchanged instead of swallowing it.
func (a *App) fallbackSwitch(selfPath, target string) error {
	if a == nil || target == "" {
		return fmt.Errorf("fallback switch: empty target")
	}
	a.mu.RLock()
	ids := append([]string(nil), a.tabOrder...)
	a.mu.RUnlock()
	for _, id := range ids {
		tab := a.tabByID(id)
		if tab == nil {
			continue
		}
		if a.currentSessionPathFor(tab) == selfPath {
			return a.SetModelForTab(tab.ID, target)
		}
	}
	return fmt.Errorf("fallback switch: no tab owns session %q", selfPath)
}
