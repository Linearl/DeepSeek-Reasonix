package main

import (
	"reflect"
	"testing"

	"reasonix/desktop/internal/desktop/settingsview"
)

// tl2595（2026-12-29 用户指定，宪法 D13 退役）：「运行中编辑重发」实验退役
// ——回合运行中不允许从历史用户消息中止并回溯重发，键 experimental_edit_resend
// 整键消亡。desktop 桥接面与双视图 readback 面的退役钉（破坏即红，反射面零
// 依赖）：
//   - App.SetExperimentalEditResend 桥接方法已随退役链删除，回潮即红
//   - App.EditAndResendForTab 桥接方法已随退役链删除，回潮即红（旧桥接仍可
//     调用的反例钉；任务书验收 3 ②）。EditAndResendView 返回类型随
//     edit_resend_tab.go 整文件消亡——桥接方法被钉死，返回类型无从复活
//   - SettingsView / DesktopStartupSettingsView 双视图均不再携带
//     ExperimentalEditResend（81/123 两视图教训的对偶面：两视图同时消失
//     才是退役；只删一边会留下半份假 readback，旧 true 会经半份快照回灌）
//
// 前端半的负钉见 frontend tl2595-edit-resend-retired.test.tsx。
func TestRetiredEditResendBridgeAndViewFieldStayGone(t *testing.T) {
	typ := reflect.TypeFor[*App]()
	for _, name := range []string{"SetExperimentalEditResend", "EditAndResendForTab"} {
		if m, ok := typ.MethodByName(name); ok {
			t.Fatalf("tl2595: retired bridge %s must not come back (found %s)", name, m.Name)
		}
	}
	for _, vt := range []reflect.Type{
		reflect.TypeFor[settingsview.SettingsView](),
		reflect.TypeFor[settingsview.DesktopStartupSettingsView](),
	} {
		if _, ok := vt.FieldByName("ExperimentalEditResend"); ok {
			t.Fatalf("tl2595: %s must drop the retired ExperimentalEditResend field (键消亡；旧 true 不得经视图回灌)", vt.Name())
		}
	}
}
