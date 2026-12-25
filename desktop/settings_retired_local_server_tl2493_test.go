package main

import (
	"reflect"
	"testing"

	"reasonix/desktop/internal/desktop/settingsview"
)

// tl2493（2026-12-25 拍板）：「本地服务」设置入口常显——入口可见性开关
// experimental_local_server 随键消亡，desktop 桥接面与双视图 readback 面的
// 退役钉（破坏即红，反射面零依赖）：
//   - App.SetExperimentalLocalServer 桥接方法已随退役链删除，回潮即红
//     （前端半的负钉见 frontend tl2493 测试 bridge 声明钉）；
//   - SettingsView / DesktopStartupSettingsView 双视图均不再携带
//     ExperimentalLocalServer（81/123 两视图教训的对偶面：两视图同时消失
//     才是退役；只删一边会留下半份假 readback）。
func TestRetiredLocalServerBridgeAndViewFieldStayGone(t *testing.T) {
	typ := reflect.TypeFor[*App]()
	if m, ok := typ.MethodByName("SetExperimentalLocalServer"); ok {
		t.Fatalf("tl2493: retired bridge SetExperimentalLocalServer must not come back (found %s)", m.Name)
	}
	for _, vt := range []reflect.Type{
		reflect.TypeFor[settingsview.SettingsView](),
		reflect.TypeFor[settingsview.DesktopStartupSettingsView](),
	} {
		if _, ok := vt.FieldByName("ExperimentalLocalServer"); ok {
			t.Fatalf("tl2493: %s must drop the retired ExperimentalLocalServer field (键消亡)", vt.Name())
		}
	}
}
