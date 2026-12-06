package main

// settingsview_shims.go — settings 视图投影域迁包后的根侧别名层（tl2058 S2）。
//
// 24 个视图类型 + 6 个 preset 状态常量以 `=` 别名保根：绑定方法签名（wails 桥
// 契约）、跨域消费文件与根测试继续用裸名，类型同一性由别名保证。wails 生成的
// models.ts 命名空间随源包变为 settingsview——本次漂移已按拍板 1b 在
// scripts/check-bridge-signatures.mjs 的 SETTINGSVIEW_NAMESPACE_REGISTRY 登记；
// 登记清单之外的新漂移仍然红灯（豁免不可复用为永久口子）。
//
// 84 个投影函数与 providerStateFingerprintKey 不设转发垫片：根侧调用点已直接
// 改用 settingsview.<名>(…)。本文件禁止新增实现体；只允许别名与登记注释。

import "reasonix/desktop/internal/desktop/settingsview"

// Wire view types (source: internal/desktop/settingsview/views.go).
type ProviderView = settingsview.ProviderView

type ProviderModelCapabilityView = settingsview.ProviderModelCapabilityView

type ProviderModelCatalogUpdate = settingsview.ProviderModelCatalogUpdate

type ProviderModelCapabilityUpdate = settingsview.ProviderModelCapabilityUpdate

type ProviderPresetView = settingsview.ProviderPresetView

type ProviderModelOverrideView = settingsview.ProviderModelOverrideView

type PermissionsView = settingsview.PermissionsView

type NetworkProxyView = settingsview.NetworkProxyView

type NetworkView = settingsview.NetworkView

type AgentView = settingsview.AgentView

type BotAllowlistView = settingsview.BotAllowlistView

type BotAccessView = settingsview.BotAccessView

type BotSelfUserIDsView = settingsview.BotSelfUserIDsView

type BotPairingView = settingsview.BotPairingView

type BotControlView = settingsview.BotControlView

type BotRouteView = settingsview.BotRouteView

type QQBotView = settingsview.QQBotView

type FeishuBotView = settingsview.FeishuBotView

type WeixinBotView = settingsview.WeixinBotView

type DingtalkBotView = settingsview.DingtalkBotView

type BotSettingsView = settingsview.BotSettingsView

type SettingsView = settingsview.SettingsView

type DesktopStartupSettingsView = settingsview.DesktopStartupSettingsView

type AlertLogUsageView = settingsview.AlertLogUsageView

// Provider preset status constants (values preserved verbatim from the
// original settings_app.go const block; root tests and root callers keep
// the bare names).
const (
	providerPresetStatusAvailable         = settingsview.ProviderPresetStatusAvailable
	providerPresetStatusInstalled         = settingsview.ProviderPresetStatusInstalled
	providerPresetStatusPartial           = settingsview.ProviderPresetStatusPartial
	providerPresetStatusInstalledModified = settingsview.ProviderPresetStatusInstalledModified
	providerPresetStatusNameConflict      = settingsview.ProviderPresetStatusNameConflict
	providerPresetStatusSimilarExisting   = settingsview.ProviderPresetStatusSimilarExisting
)

// Same-mechanism additions surfaced by the compiler in rounds 2-3 (tl2058 S2):
// sandbox/bot-connection view types referenced by moved projection code, and
// two shared helpers kept reachable under bare names.
type SandboxView = settingsview.SandboxView

type BotConnectionView = settingsview.BotConnectionView

type BotConnectionCredentialView = settingsview.BotConnectionCredentialView

type BotConnectionSessionMappingView = settingsview.BotConnectionSessionMappingView

// modelProviderAccessAllowed keeps a root forwarder because remote-domain
// root files consume it and are conflict-isolated for this batch.
func modelProviderAccessAllowed(access []string, name string) bool {
	return settingsview.ModelProviderAccessAllowed(access, name)
}

// firstNonEmptyBot keeps a root forwarder: ~20 install-orchestration call
// sites in bot_connection_app.go stay bare under conflict isolation.
func firstNonEmptyBot(values ...string) string {
	return settingsview.FirstNonEmptyBot(values...)
}

// Shell support wire views referenced by the moved SandboxView struct.
type ShellCapabilityView = settingsview.ShellCapabilityView

type ShellInstallActionView = settingsview.ShellInstallActionView

type RepairGuidanceView = settingsview.RepairGuidanceView
