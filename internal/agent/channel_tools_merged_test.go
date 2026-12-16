package agent

// tl2178 破坏即红对偶（验收标准 2）：channel 七个 action 各自经「聚合件新
// 路径」与「旧名弃用别名」两条路径执行，结果在剥离注入的 deprecated 三字段
// 与各 fixture 的生成性 id（contact id / group id / message id / 时间戳）后
// 必须 JSON 深度相等——任一路径行为漂移即红。
//
// 每条路径各起一个独立 fixture（同构状态），避免同 fixture 内两次执行的副
// 作用耦合（channel_read 的按成员已读、channel_send 的 fan-out 队列都是
// 一次性状态）。别名侧额外断言 deprecated 注入存在（useInstead 指向正确的
// action）——提示缺失即红（过渡期模型可见面）。

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"sort"
	"testing"

	"reasonix/internal/collabchannel"
)

// replaceStrings recursively replaces every string equal to a key of m with
// its mapped placeholder, so two fixtures' generated ids normalize to the
// same shapes.
func replaceStrings(v any, m map[string]string) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = replaceStrings(val, m)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = replaceStrings(val, m)
		}
		return out
	case string:
		if repl, ok := m[t]; ok {
			return repl
		}
		return t
	default:
		return v
	}
}

// stripDeprecatedKeys removes the three injected deprecation keys plus any
// extra volatile keys from a decoded payload.
func stripDeprecatedKeys(payload map[string]any, extra ...string) map[string]any {
	for _, k := range append([]string{"deprecated", "useInstead", "deprecationNote"}, extra...) {
		delete(payload, k)
	}
	return payload
}

// volatileTimeKeys are timestamp fields the store generates per write; two
// isomorphic fixtures can never agree on them.
var volatileTimeKeys = map[string]bool{"createdAt": true, "joinedAt": true, "cancelledAt": true, "at": true}

var (
	chanIDRe   = regexp.MustCompile(`^chan_[0-9a-f]+$`)
	contactRe  = regexp.MustCompile(`^sc_[0-9a-f]{16,}$`)
	tempPathRe = regexp.MustCompile(`.*[\\/](?:Test[A-Za-z0-9_]+)[\\/](\d+)[\\/]([^\\/]+\.jsonl)$`)
)

// normalizeVolatile recursively rewrites generation-variant values to stable
// placeholders: timestamps keyed by volatileTimeKeys are dropped, generated
// chan_/sc_ ids become CHAN_ID/CONTACT_ID, and temp-dir session paths collapse
// to TMPPATH/<basename>. Structural shape is preserved — a real divergence in
// any non-volatile field still fails the comparison.
func normalizeVolatile(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			if volatileTimeKeys[k] {
				continue
			}
			if k == "members" {
				// Roster is set semantics: the store's enumeration order is not
				// stable across fixtures (it sorts by generated contact id), so
				// sort the string members before comparing. Content still
				// matters — a missing/extra member fails the equality below.
				if list, ok := val.([]any); ok {
					sorted := make([]string, 0, len(list))
					homogeneous := true
					for _, e := range list {
						if s, ok := e.(string); ok {
							sorted = append(sorted, s)
						} else {
							homogeneous = false
							break
						}
					}
					if homogeneous {
						sort.Strings(sorted)
						out2 := make([]any, len(sorted))
						for i, s2 := range sorted {
							out2[i] = normalizeVolatile(s2)
						}
						out[k] = out2
						continue
					}
				}
			}
			out[k] = normalizeVolatile(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = normalizeVolatile(val)
		}
		return out
	case string:
		if chanIDRe.MatchString(t) {
			return "CHAN_ID"
		}
		if contactRe.MatchString(t) {
			return "CONTACT_ID"
		}
		if m := tempPathRe.FindStringSubmatch(t); m != nil {
			return "TMPPATH/" + m[2]
		}
		return t
	default:
		return v
	}
}

// assertChannelEquivalent decodes both outputs, strips the deprecation keys
// and the volatile fields, normalizes fixture-generated ids and requires deep
// equality. A divergence on any action is the red state of the merger.
func assertChannelEquivalent(t *testing.T, action, mergedOut, aliasOut string, idsA, idsB map[string]string, volatile ...string) {
	t.Helper()
	var pa, pb map[string]any
	if err := json.Unmarshal([]byte(mergedOut), &pa); err != nil {
		t.Fatalf("action %s: merged output not JSON: %v", action, err)
	}
	if err := json.Unmarshal([]byte(aliasOut), &pb); err != nil {
		t.Fatalf("action %s: alias output not JSON: %v", action, err)
	}
	if pa["deprecated"] != nil || pb["deprecated"] == nil {
		t.Fatalf("action %s: alias must carry the deprecated marker, merged must not (merged=%v alias=%v)", action, pa["deprecated"], pb["deprecated"])
	}
	wantUse := "channel(action=" + action + ")"
	if pb["useInstead"] != wantUse {
		t.Fatalf("action %s: alias useInstead = %v, want %q", action, pb["useInstead"], wantUse)
	}
	na := normalizeVolatile(replaceStrings(stripDeprecatedKeys(pa, volatile...), idsA))
	nb := normalizeVolatile(replaceStrings(stripDeprecatedKeys(pb, volatile...), idsB))
	if !reflect.DeepEqual(na, nb) {
		t.Fatalf("action %s: merged and alias paths diverged (破坏即红对偶失败)\nmerged: %#v\nalias:  %#v", action, na, nb)
	}
}

// fixturePair is two isomorphic channel fixtures for one action's two paths.
type fixturePair struct {
	cfgA, cfgB             SessionCollabConfig
	memberCfgA, memberCfgB SessionCollabConfig
	storeA, storeB         *collabchannel.Store
	groupA, groupB         string
	depIDA, depIDB         string
	memIDA, memIDB         string
}

// newChannelPair builds two channelFixture stores; newHumanPair builds two
// createFixture stores (deputy/member identities over a human-owned group).
func newChannelPair(t *testing.T) *fixturePair {
	t.Helper()
	cfgA, storeA := channelFixture(t)
	cfgB, storeB := channelFixture(t)
	return &fixturePair{cfgA: cfgA, cfgB: cfgB, storeA: storeA, storeB: storeB}
}

func newHumanPair(t *testing.T) *fixturePair {
	t.Helper()
	depA, memA, groupA, depIDA, memIDA := createFixture(t)
	depB, memB, groupB, depIDB, memIDB := createFixture(t)
	return &fixturePair{
		cfgA: depA, cfgB: depB,
		memberCfgA: memA, memberCfgB: memB,
		groupA: groupA, groupB: groupB,
		depIDA: depIDA, depIDB: depIDB, memIDA: memIDA, memIDB: memIDB,
	}
}

// ids normalizes the pair's generated identities to shared placeholders.
func (p *fixturePair) ids() (map[string]string, map[string]string) {
	a := map[string]string{}
	b := map[string]string{}
	if p.depIDA != "" {
		a[p.depIDA], b[p.depIDB] = "DEPUTY", "DEPUTY"
	}
	if p.memIDA != "" {
		a[p.memIDA], b[p.memIDB] = "MEMBER", "MEMBER"
	}
	if p.groupA != "" {
		a[p.groupA], b[p.groupB] = "GROUP", "GROUP"
	}
	return a, b
}

func TestChannelMergedActionsMatchAliases(t *testing.T) {
	ctx := context.Background()

	// channelSpawn is a package seam: capture instead of racing the real
	// background drain (both fixtures must see exactly one kick per send).
	var captured int
	origSpawn := channelSpawn
	channelSpawn = func(job func()) { captured++ }
	defer func() { channelSpawn = origSpawn }()

	// ── list ──
	p := newChannelPair(t)
	mergedOut, err := NewChannelTool(p.cfgA).Execute(ctx, json.RawMessage(`{"action":"list"}`))
	if err != nil {
		t.Fatalf("list merged: %v", err)
	}
	aliasOut, err := NewChannelListAliasTool(p.cfgB).Execute(ctx, json.RawMessage(`{}`))
	if err != nil {
		t.Fatalf("list alias: %v", err)
	}
	assertChannelEquivalent(t, "list", mergedOut, aliasOut, nil, nil)

	// ── read（按成员记已读语义随路径等价：markedRead 一致）──
	p = newChannelPair(t)
	for _, s := range []*collabchannel.Store{p.storeA, p.storeB} {
		if _, err := s.Publish("dev", "sc_m1", "status report"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.DrainFanout(ctx); err != nil {
			t.Fatal(err)
		}
	}
	mergedOut, err = NewChannelTool(p.cfgA).Execute(ctx, json.RawMessage(`{"action":"read","channel":"dev"}`))
	if err != nil {
		t.Fatalf("read merged: %v", err)
	}
	aliasOut, err = NewChannelReadAliasTool(p.cfgB).Execute(ctx, json.RawMessage(`{"channel":"dev"}`))
	if err != nil {
		t.Fatalf("read alias: %v", err)
	}
	assertChannelEquivalent(t, "read", mergedOut, aliasOut, nil, nil, "messages")

	// ── send（fan-out 队列行为随路径等价）──
	p = newChannelPair(t)
	captured = 0
	mergedOut, err = NewChannelTool(p.cfgA).Execute(ctx, json.RawMessage(`{"action":"send","channel":"dev","message":"ship it"}`))
	if err != nil {
		t.Fatalf("send merged: %v", err)
	}
	aliasOut, err = NewChannelSendAliasTool(p.cfgB).Execute(ctx, json.RawMessage(`{"channel":"dev","message":"ship it"}`))
	if err != nil {
		t.Fatalf("send alias: %v", err)
	}
	assertChannelEquivalent(t, "send", mergedOut, aliasOut, nil, nil, "messageId", "at")
	if captured != 2 {
		t.Fatalf("each send path must kick one background drain, got %d kicks", captured)
	}
	rowsA, err := p.storeA.FanoutStates("dev")
	if err != nil || len(rowsA) != 1 || rowsA[0].State != "queued" {
		t.Fatalf("merged send fan-out not queued: %+v err=%v", rowsA, err)
	}
	rowsB, err := p.storeB.FanoutStates("dev")
	if err != nil || len(rowsB) != 1 || rowsB[0].State != "queued" {
		t.Fatalf("alias send fan-out not queued: %+v err=%v", rowsB, err)
	}

	// ── cancel（撤回语义随路径等价）──
	p = newChannelPair(t)
	msgA, err := p.storeA.Publish("dev", p.cfgA.CurrentContactID, "retract me")
	if err != nil {
		t.Fatal(err)
	}
	msgB, err := p.storeB.Publish("dev", p.cfgB.CurrentContactID, "retract me")
	if err != nil {
		t.Fatal(err)
	}
	mergedOut, err = NewChannelTool(p.cfgA).Execute(ctx, json.RawMessage(`{"action":"cancel","channel":"dev","messageId":"`+msgA.ID+`"}`))
	if err != nil {
		t.Fatalf("cancel merged: %v", err)
	}
	aliasOut, err = NewChannelCancelAliasTool(p.cfgB).Execute(ctx, json.RawMessage(`{"channel":"dev","messageId":"`+msgB.ID+`"}`))
	if err != nil {
		t.Fatalf("cancel alias: %v", err)
	}
	assertChannelEquivalent(t, "cancel", mergedOut, aliasOut, nil, nil, "messageId", "cancelledAt")

	// ── invite（owner/deputy 权限同源随路径等价；普通成员两条路径同拒）──
	hp := newHumanPair(t)
	idsA, idsB := hp.ids()
	mergedOut, err = NewChannelTool(hp.cfgA).Execute(ctx, json.RawMessage(`{"action":"invite","channel":"`+hp.groupA+`","contacts":["`+hp.memIDA+`"]}`))
	if err != nil {
		t.Fatalf("invite merged: %v", err)
	}
	aliasOut, err = NewChannelInviteAliasTool(hp.cfgB).Execute(ctx, json.RawMessage(`{"channel":"`+hp.groupB+`","contacts":["`+hp.memIDB+`"]}`))
	if err != nil {
		t.Fatalf("invite alias: %v", err)
	}
	assertChannelEquivalent(t, "invite", mergedOut, aliasOut, idsA, idsB)
	_, errMemberNew := NewChannelTool(hp.memberCfgA).Execute(ctx, json.RawMessage(`{"action":"invite","channel":"`+hp.groupA+`","contacts":["`+hp.memIDA+`"]}`))
	_, errMemberAlias := NewChannelInviteAliasTool(hp.memberCfgB).Execute(ctx, json.RawMessage(`{"channel":"`+hp.groupB+`","contacts":["`+hp.memIDB+`"]}`))
	if errMemberNew == nil || errMemberAlias == nil {
		t.Fatalf("member invite must be refused on both paths: %v / %v", errMemberNew, errMemberAlias)
	}

	// ── create（deputy 资格门+建群默认免扰随路径等价）──
	hp = newHumanPair(t)
	idsA, idsB = hp.ids()
	mergedOut, err = NewChannelTool(hp.cfgA).Execute(ctx, json.RawMessage(`{"action":"create","name":"对偶群","members":["`+hp.memIDA+`"]}`))
	if err != nil {
		t.Fatalf("create merged: %v", err)
	}
	aliasOut, err = NewChannelCreateAliasTool(hp.cfgB).Execute(ctx, json.RawMessage(`{"name":"对偶群","members":["`+hp.memIDB+`"]}`))
	if err != nil {
		t.Fatalf("create alias: %v", err)
	}
	assertChannelEquivalent(t, "create", mergedOut, aliasOut, idsA, idsB, "channel")

	// ── set_deputy（换任=替换随路径等价）──
	hp = newHumanPair(t)
	idsA, idsB = hp.ids()
	mergedOut, err = NewChannelTool(hp.cfgA).Execute(ctx, json.RawMessage(`{"action":"set_deputy","channel":"`+hp.groupA+`","contact":"`+hp.memIDA+`"}`))
	if err != nil {
		t.Fatalf("set_deputy merged: %v", err)
	}
	aliasOut, err = NewChannelSetDeputyAliasTool(hp.cfgB).Execute(ctx, json.RawMessage(`{"channel":"`+hp.groupB+`","contact":"`+hp.memIDB+`"}`))
	if err != nil {
		t.Fatalf("set_deputy alias: %v", err)
	}
	assertChannelEquivalent(t, "set_deputy", mergedOut, aliasOut, idsA, idsB)
}
