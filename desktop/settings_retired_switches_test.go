package main

import (
	"reflect"
	"testing"
)

// tl2462 常开收口（破坏即红护栏③，desktop 桥接面）：App 的
// SetStalledIntentNudge / SetStandardContinuation 桥接方法（连同 controller
// mirror 接线）已随退役链删除——回潮即红（反射面，零依赖）。前端半的负钉
// 见 frontend task1099 测试 ⑨（bridge.ts/bridgeBrowserMock.ts 声明回潮钉）。
func TestRetiredNudgeContinuationBridgesStayGone(t *testing.T) {
	typ := reflect.TypeFor[*App]()
	for _, method := range []string{"SetStalledIntentNudge", "SetStandardContinuation"} {
		if m, ok := typ.MethodByName(method); ok {
			t.Fatalf("tl2462: retired bridge %s must not come back (found %s)", method, m.Name)
		}
	}
}
