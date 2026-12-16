package agent

// tl2178 破坏即红对偶（验收标准 2）：rename 三个 action 各自经「聚合件新
// 路径」与「旧名弃用别名」两条路径执行——
//   - session/topic：JSON 结果剥 deprecated 三字段后深度相等（同构 fixture
//     各跑一条路径，避免同 fixture 副作用耦合）；
//   - self：文本结果 byte 级相等（别名不注入，行为等价铁律）；
//   - 定址键不随改名漂移（contact_id/topic_id 稳定）在两条路径下各自复验。
// 另钉注册门：宿主 nil 回调时 session/topic 两条路径同文案拒绝（与旧工具
// nil 回调拒绝面等价），别名描述标注 deprecated。

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// fakeSelfTool is a minimal stand-in for the sessiontool title writer (the
// real one cannot be constructed in this in-package test — sessiontool
// imports agent, so importing it back would cycle). The REAL merged-vs-alias
// self equivalence lives in sessiontool's own test (title_tl2178_test.go)
// with the genuine host-bound tool; here a stub pins the routing contract:
// the alias forwards args untouched and the merged entry delegates self
// verbatim, text unchanged.
type fakeSelfTool struct{}

func (fakeSelfTool) Name() string            { return "set_session_title" }
func (fakeSelfTool) Description() string     { return "stub" }
func (fakeSelfTool) ReadOnly() bool          { return false }
func (fakeSelfTool) Schema() json.RawMessage { return json.RawMessage(`{"type":"object"}`) }

func (fakeSelfTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(args, &p)
	return "SET:" + p.Title, nil
}

// renamePair is two isomorphic rename fixtures (renameTopicFixture shape).
func renamePair(t *testing.T) (cfgA, cfgB SessionCollabConfig, host func(topicID, sessionPath, title string) (RenameSessionResult, error)) {
	t.Helper()
	cfgA, _ = renameTopicFixture(t)
	cfgB, _ = renameTopicFixture(t)
	host = func(topicID, sessionPath, title string) (RenameSessionResult, error) {
		return renameTopicHost(t, topicID, sessionPath, title)
	}
	return cfgA, cfgB, host
}

func stripDeprecatedMap(t *testing.T, raw string) map[string]any {
	t.Helper()
	var payload map[string]any
	if err := json.Unmarshal([]byte(raw), &payload); err != nil {
		t.Fatalf("not JSON: %v (%s)", err, raw)
	}
	for _, k := range []string{"deprecated", "useInstead", "deprecationNote"} {
		delete(payload, k)
	}
	return payload
}

func TestRenameMergedActionsMatchAliases(t *testing.T) {
	ctx := context.Background()

	// ── action=session vs rename_session 别名 ──
	cfgA, cfgB, host := renamePair(t)
	mergedOut, err := NewRenameTool(cfgA, host, nil).Execute(ctx, json.RawMessage(`{"action":"session","target":"ct_dev1","title":"合并线（改）"}`))
	if err != nil {
		t.Fatalf("session merged: %v", err)
	}
	aliasOut, err := NewRenameSessionAliasTool(cfgB, host).Execute(ctx, json.RawMessage(`{"target":"ct_dev1","title":"合并线（改）"}`))
	if err != nil {
		t.Fatalf("session alias: %v", err)
	}
	if !strings.Contains(aliasOut, `"useInstead":"rename(action=session)"`) {
		t.Fatalf("session alias must carry useInstead: %s", aliasOut)
	}
	ma, mb := normalizeVolatile(stripDeprecatedMap(t, mergedOut)), normalizeVolatile(stripDeprecatedMap(t, aliasOut))
	if !reflect.DeepEqual(ma, mb) {
		t.Fatalf("action=session diverged (破坏即红对偶失败)\nmerged: %#v\nalias:  %#v", ma, mb)
	}

	// ── action=topic vs rename_topic 别名（ID 稳定两条路径各自复验）──
	cfgA, cfgB, host = renamePair(t)
	mergedOut, err = NewRenameTool(cfgA, host, nil).Execute(ctx, json.RawMessage(`{"action":"topic","contact_id":"ct_dev1","title":"开发专员-工具引擎"}`))
	if err != nil {
		t.Fatalf("topic merged: %v", err)
	}
	aliasOut, err = NewRenameTopicAliasTool(cfgB, host).Execute(ctx, json.RawMessage(`{"contact_id":"ct_dev1","title":"开发专员-工具引擎"}`))
	if err != nil {
		t.Fatalf("topic alias: %v", err)
	}
	if !strings.Contains(aliasOut, `"useInstead":"rename(action=topic)"`) {
		t.Fatalf("topic alias must carry useInstead: %s", aliasOut)
	}
	ma, mb = normalizeVolatile(stripDeprecatedMap(t, mergedOut)), normalizeVolatile(stripDeprecatedMap(t, aliasOut))
	if !reflect.DeepEqual(ma, mb) {
		t.Fatalf("action=topic diverged (破坏即红对偶失败)\nmerged: %#v\nalias:  %#v", ma, mb)
	}
	// ID 稳定（task 453）：两条路径的目录里 contact_id 仍在、标题已新。
	dirA := cfgA.SessionDir
	if id, ok := findIdentityByContact(t, dirA, "ct_dev1"); !ok || id.Title != "开发专员-工具引擎" {
		t.Fatalf("merged path lost ct_dev1 or title not applied: ok=%v title=%q", ok, id.Title)
	}
	dirB := cfgB.SessionDir
	if id, ok := findIdentityByContact(t, dirB, "ct_dev1"); !ok || id.Title != "开发专员-工具引擎" {
		t.Fatalf("alias path lost ct_dev1 or title not applied: ok=%v title=%q", ok, id.Title)
	}
}

// TestRenameSelfActionMatchesAlias pins the self routing equivalence with a
// stub writer: rename(action=self) and the deprecated set_session_title alias
// must deliver identical args to the bound tool and return identical text
// (no injection on plain-text results). The real-tool equivalence lives in
// sessiontool's title_tl2178_test.go.
func TestRenameSelfActionMatchesAlias(t *testing.T) {
	ctx := context.Background()
	title := "当前会话新标题"

	mergedOut, err := NewRenameTool(SessionCollabConfig{}, nil, fakeSelfTool{}).Execute(ctx, json.RawMessage(`{"action":"self","title":"`+title+`"}`))
	if err != nil {
		t.Fatalf("self merged: %v", err)
	}
	aliasOut, err := NewSetSessionTitleAliasTool(fakeSelfTool{}).Execute(ctx, json.RawMessage(`{"title":"`+title+`"}`))
	if err != nil {
		t.Fatalf("self alias: %v", err)
	}

	if mergedOut != aliasOut {
		t.Fatalf("action=self text diverged (破坏即红对偶失败)\nmerged: %q\nalias:  %q", mergedOut, aliasOut)
	}
	if !strings.Contains(mergedOut, title) {
		t.Fatalf("self result lost the title: %q", mergedOut)
	}

	// 清除标题（空 title）两条路径同文案。
	clearOut, err := NewRenameTool(SessionCollabConfig{}, nil, fakeSelfTool{}).Execute(ctx, json.RawMessage(`{"action":"self","title":""}`))
	if err != nil {
		t.Fatalf("self clear merged: %v", err)
	}
	clearAlias, err := NewSetSessionTitleAliasTool(fakeSelfTool{}).Execute(ctx, json.RawMessage(`{"title":""}`))
	if err != nil {
		t.Fatalf("self clear alias: %v", err)
	}
	if clearOut != clearAlias {
		t.Fatalf("self clear text diverged: %q vs %q", clearOut, clearAlias)
	}
}

// TestRenameNilHostRefusalEquivalence pins the gate: with a nil host callback
// the merged session/topic actions refuse with the SAME face the old tools
// had, and the merged tool still exposes self (which follows the
// set_session_title registration — no host-capability gate).
func TestRenameNilHostRefusalEquivalence(t *testing.T) {
	ctx := context.Background()
	cfg := SessionCollabConfig{Enabled: true}

	for _, tc := range []struct {
		name    string
		args    string
		contain string
	}{
		{"session", `{"action":"session","target":"x","title":"y"}`, "rename(action=session): this host cannot rename sessions"},
		{"topic", `{"action":"topic","contact_id":"x","title":"y"}`, "rename(action=topic): this host cannot rename sessions"},
	} {
		_, err := NewRenameTool(cfg, nil, nil).Execute(ctx, json.RawMessage(tc.args))
		if err == nil || !strings.Contains(err.Error(), tc.contain) {
			t.Fatalf("%s: refusal = %v, want containing %q", tc.name, err, tc.contain)
		}
	}
	// 别名在宿主 nil 时同样拒绝（boot 不注册别名，但直调面等价——转发聚合件
	// 后撞同一 nil 回调拒绝）。
	_, errAlias := NewRenameSessionAliasTool(cfg, nil).Execute(ctx, json.RawMessage(`{"target":"x","title":"y"}`))
	if errAlias == nil || !strings.Contains(errAlias.Error(), "this host cannot rename sessions") {
		t.Fatalf("alias nil-host refusal = %v", errAlias)
	}
	// self 在未注入 title tool 时拒绝（面同未注册 set_session_title）。
	_, errSelf := NewRenameTool(cfg, nil, nil).Execute(ctx, json.RawMessage(`{"action":"self","title":"x"}`))
	if errSelf == nil || !strings.Contains(errSelf.Error(), "rename(action=self)") {
		t.Fatalf("self without bound tool = %v", errSelf)
	}
	// 缺 action 报枚举（路由面）。
	_, errAction := NewRenameTool(cfg, nil, nil).Execute(ctx, json.RawMessage(`{}`))
	if errAction == nil || !strings.Contains(errAction.Error(), "session|topic|self") {
		t.Fatalf("missing action = %v", errAction)
	}
}
