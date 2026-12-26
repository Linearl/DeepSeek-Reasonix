package main

// tl2515 桌面半：/tabs/<id>/inbox 定向提交与回执查询的应用层实现。
// 本文件当前只含脚手架桩（返回 not_implemented），实现随后一提交落地；
// 契约见 internal/servepool/gateway_tabs.go 的 TabBridge 注释。

import (
	"net/http"

	"reasonix/internal/servepool"
)

// gatewayTabInboxSubmit answers POST /tabs/<id>/inbox (tl2515).
func (a *App) gatewayTabInboxSubmit(tabID, deviceID string, body []byte) servepool.TabBridgeResponse {
	return gatewayInboxCoded(http.StatusNotImplemented, "not_implemented", "tl2515 wiring pending")
}

// gatewayTabInboxReceipt answers GET /tabs/<id>/inbox/receipt (tl2515).
func (a *App) gatewayTabInboxReceipt(tabID, key, session string) servepool.TabBridgeResponse {
	return gatewayInboxCoded(http.StatusNotImplemented, "not_implemented", "tl2515 wiring pending")
}

// gatewayInboxCoded renders one coded TabBridgeResponse in the inbox family.
func gatewayInboxCoded(status int, code, message string) servepool.TabBridgeResponse {
	return servepool.TabBridgeResponse{Status: status, Code: code, Message: message}
}
