package main

import (
	"reasonix/internal/config"
)

// credentialProxyOwnership 是 credProxy 域的所有权在途记录
// （manifest tl1652 锚：credentialProxyOwnership.pending）。身份校验与
// pin 编排已随 tl2070 波2 迁 desktopremote.Manager.PinModelSettingsOwnership
// （App 段经 CredentialProxySeam.PinOwnership）。

type credentialProxyOwnership struct {
	config.ModelSettingsOwnership
	pending map[string]string
	latest  remoteModelSettingsStatus
}
