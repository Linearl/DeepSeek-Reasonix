package main

import (
	"reflect"
	"testing"

	"reasonix/desktop/internal/desktop/settingsview"
)

// tl2594（2026-12-29 用户指定，宪法 D13 判据一）：「表格按栏宽换行」开关
// 退役——对话表格恒按栏宽换行，开关键 experimental_table_wrap 随键消亡。
// desktop 桥接面与双视图 readback 面的退役钉（破坏即红，反射面零依赖）：
//   - App.SetExperimentalTableWrap 桥接方法已随退役链删除，回潮即红
//     （前端半的负钉见 frontend tl2594-table-wrap-always-on.test.tsx）；
//   - SettingsView / DesktopStartupSettingsView 双视图均不再携带
//     ExperimentalTableWrap（81/123 两视图教训的对偶面：两视图同时消失
//     才是退役；只删一边会留下半份假 readback，旧 false 会经半份快照回灌）。
func TestRetiredTableWrapBridgeAndViewFieldStayGone(t *testing.T) {
	typ := reflect.TypeFor[*App]()
	if m, ok := typ.MethodByName("SetExperimentalTableWrap"); ok {
		t.Fatalf("tl2594: retired bridge SetExperimentalTableWrap must not come back (found %s)", m.Name)
	}
	for _, vt := range []reflect.Type{
		reflect.TypeFor[settingsview.SettingsView](),
		reflect.TypeFor[settingsview.DesktopStartupSettingsView](),
	} {
		if _, ok := vt.FieldByName("ExperimentalTableWrap"); ok {
			t.Fatalf("tl2594: %s must drop the retired ExperimentalTableWrap field (键消亡；旧 false 不得经视图回灌)", vt.Name())
		}
	}
}
