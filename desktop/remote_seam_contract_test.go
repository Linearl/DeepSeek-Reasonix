package main

// remote_seam_contract_test.go — tl2012 E 批破坏即红对偶用例。
// 钉住 main↔desktopremote 的类型身份契约：main 侧 remoteTab 别名必须与包内
// desktopremote.Tab 同型同字段。破坏形态：包侧改字段名/类型身份而 main 未
// 随迁 → 编译期本文件先红（已实测：改 Tab.State→States 全库 69 处即红）。
// 判据补记（tl2012 实测）：wails 绑定签名类型必须留在绑定包 main——d.ts 按
// 定义包限定类型名，视图 DTO 入包即漂移绑定面；故本契约只覆盖域内类型。

import (
	"testing"

	desktopremote "reasonix/desktop/internal/desktop/remote"
)

// 编译期对偶：别名与包类型可互换赋值。
var _ = func() {
	var t remoteTab
	var p *desktopremote.Tab = &t
	_ = p
	var rt remoteTabRuntimeState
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
