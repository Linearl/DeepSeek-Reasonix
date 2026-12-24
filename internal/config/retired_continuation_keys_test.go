package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// tl2462 常开收口（2026-12-24 用户拍板；口径同 tl1741「清分支优于写死 true」）
// 破坏即红护栏③（config 面）+ 验收 A1：
//
//	TestRetiredContinuationKeysLoadWithoutError —— 旧 config 带键启动不报错
//	（未知键按现有容错惯例 WARN 不阻断），且三键已登记 deprecatedConfigKeys
//	（存量手写键拿得到「不再读」的提示）；
//	TestRetiredConfigSettersStayGone —— SetStalledIntentNudge /
//	SetStandardContinuation setter 回潮即红（反射面，零依赖）。
func TestRetiredContinuationKeysLoadWithoutError(t *testing.T) {
	body := `
[agent]
stalled_intent_nudge = true
standard_continuation = true
stalled_intent_nudge_limit = 3
`
	var c Config
	meta, err := toml.Decode(body, &c)
	if err != nil {
		t.Fatalf("a config carrying the retired tl2462 keys must still load (容错): %v", err)
	}
	for _, key := range []string{
		"agent.stalled_intent_nudge",
		"agent.standard_continuation",
		"agent.stalled_intent_nudge_limit",
	} {
		if hint, ok := deprecatedConfigKeys[key]; !ok || !strings.Contains(hint, "tl2462") {
			t.Fatalf("retired key %q must stay registered in deprecatedConfigKeys with a tl2462 hint (got %q, present=%v)", key, hint, ok)
		}
		if !meta.IsDefined(strings.Split(key, ".")...) {
			t.Fatalf("test body must actually define %q (guard is meaningless otherwise)", key)
		}
	}
}

func TestRetiredConfigSettersStayGone(t *testing.T) {
	typ := reflect.TypeFor[*Config]()
	for _, method := range []string{"SetStalledIntentNudge", "SetStandardContinuation"} {
		if m, ok := typ.MethodByName(method); ok {
			t.Fatalf("tl2462: retired setter %s must not come back (found %s)", method, m.Name)
		}
	}
}
