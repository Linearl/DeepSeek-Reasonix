// Bot runtime 的 main 侧装配与绑定面（tl2009 批次B；runtime 核心在
// internal/desktop/botapp）。本文件只留 App 方法壳与 wails 别名。

package main

import (

	"reasonix/desktop/internal/desktop/botapp"
)

// ── 类型别名（wails 模型名与既有引用零变更，tl2009）───────────────────────

type BotRuntimeStatusView = botapp.BotRuntimeStatusView

type desktopBotRuntime = botapp.DesktopBotRuntime

type botBridgeHub = botapp.BridgeHub

type botBridgeDeps = botapp.BridgeDeps

type botEventForwarder = botapp.BotEventForwarder

type botForwardTarget = botapp.ForwardTarget












