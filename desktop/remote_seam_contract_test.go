package main

// remote_seam_contract_test.go — tl2012 E 批破坏即红对偶用例。
// 钉住 main↔desktopremote 的类型身份契约：main 侧 remoteTab 别名必须与包内
// desktopremote.Tab 同型同字段。破坏形态：包侧改字段名/类型身份而 main 未
// 随迁 → 编译期本文件先红（已实测：改 Tab.State→States 全库 69 处即红）。
// 判据补记（tl2012 实测）：wails 绑定签名类型按定义包限定 models.ts 命名
// 空间，视图 DTO 入包即漂移绑定面。
// 判据再补记（tl2070 波1）：漂移已按 ①a 登记制收口（settingsview 先例，
// 用户已批）——已漂移 wire 类型（RemoteTabOpenOptions/RemoteAskAnswer/
// RemoteTabSnapshot/RemoteSessionView 等）入包 + 根别名保形 +
// check-bridge-signatures EXPECTED_NAMESPACE_CLASS_COUNTS 登记
// （main 268→264、desktopremote=4）；未漂移 wire 类型（RemoteProjectView、
// manager/serve 族视图 13 类等）仍留 main，漂移批次逐批登记扩钉。

import (
	"testing"

	desktopremote "reasonix/desktop/internal/desktop/remote"
)

// 编译期对偶：别名与包类型可互换赋值。
var _ = func() {
	var t remoteTab
	var p *desktopremote.Tab = &t
	_ = p
	var rt desktopremote.TabRuntimeState
	var p2 *desktopremote.TabRuntimeState = &rt
	_ = p2
}

func TestRemoteSeamContractTypeIdentity(t *testing.T) {
	tab := &remoteTab{}
	tab.State = "ready"
	var viaAlias *desktopremote.Tab = tab
	if viaAlias.State != "ready" {
		t.Fatalf("alias/type identity broken: state=%q", viaAlias.State)
	}
	if viaAlias.Ref.HostID != "" {
		t.Fatalf("zero value contract broken: hostID=%q", viaAlias.Ref.HostID)
	}
}
