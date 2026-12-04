package instances

import (
	"reasonix/desktop/internal/instanceidentity"
	"reasonix/internal/config"
)

// SingleInstanceIDPrefix 是单实例锁/托盘签名共用的实例标识前缀。
// （tl1942 批次A：自 app_lifecycle.go 下沉，remote_window/tray_loop/单实例锁
// 三处共用同一来源。）
const SingleInstanceIDPrefix = instanceidentity.Prefix

// SingleInstanceID returns the per-install single-instance identity.
func SingleInstanceID() string { return instanceidentity.ForHome(config.ReasonixHomeDir()) }
