package agent

// tl2099 — channel_create / channel_set_deputy 工具面契约钉（纯 Agent 协作群
// v2，用户方案三点）：
//
//   资格钉（验收②，破坏即红）：channel_create 只放行「当前是某 human 群
//            deputy」的调用方——普通成员/human/无身份逐一拒绝；拨除入口校验
//            即本文件红（破坏形态=拒绝消失）。
//   建群固化（验收①）：owner=human:local、deputy 缺省=建群者自任/入参指定、
//            成员正确、建群默认免扰开（humanMuted=true）。
//   分配面（验收③）：channel_set_deputy 换任/自任走 Store.SetDeputy 同一
//            语义（human 群主既有任命权零回归——desktop 桥共源）。

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/collabchannel"
)

// createFixture：一只 human 群（deputy 位=depID）+ 三个调用方身份。
func createFixture(t *testing.T) (deputyCfg, memberCfg SessionCollabConfig, humanGroupID, depID, memID string) {
	t.Helper()
	dir := t.TempDir()
	mailDir := filepath.Join(dir, "mail")

	cfgOf := func(selfPath, contact string) SessionCollabConfig {
		return SessionCollabConfig{
			Enabled:            true,
			SessionDir:         dir,
			WorkspaceRoot:      dir,
			MailDir:            mailDir,
			CurrentContactID:   contact,
			ResolveSessionPath: func() string { return selfPath },
		}
	}

	depPath := filepath.Join(dir, "deputy.jsonl")
	memPath := filepath.Join(dir, "member.jsonl")
	writeEmpty(t, depPath)
	writeEmpty(t, memPath)
	var err error
	depID, err = EnsureContactID(depPath)
	if err != nil {
		t.Fatal(err)
	}
	memID, err = EnsureContactID(memPath)
	if err != nil {
		t.Fatal(err)
	}
	deputyCfg = cfgOf(depPath, depID)
	memberCfg = cfgOf(memPath, memID)

	store, err := collabchannel.Open(mailDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	g, err := store.CreateChannelWithOwner("资格演练群", "", 0, collabchannel.MemberTypeHuman, collabchannel.HumanLocal)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{depID, memID} {
		if err := store.Join(g.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.SetDeputy(g.ID, depID); err != nil {
		t.Fatal(err)
	}
	return deputyCfg, memberCfg, g.ID, depID, memID
}

// 验收①正例：副管理员建群成功——owner 固定 human:local、deputy 缺省自任、
// 成员正确（建群者恒在列）、建群默认免扰开。
func TestChannelCreateAsDeputyFoundsMutedHumanOwnedGroup(t *testing.T) {
	deputyCfg, _, _, depID, _ := createFixture(t)
	ctx := context.Background()

	out, err := NewChannelCreateTool(deputyCfg).Execute(ctx, json.RawMessage(`{"name":"盯板小群","topic":"tl2099","members":["sc_peer1","sc_peer2"]}`))
	if err != nil {
		t.Fatalf("deputy founding must pass: %v", err)
	}
	var payload struct {
		Channel    string   `json:"channel"`
		OwnerID    string   `json:"ownerId"`
		DeputyID   string   `json:"deputyId"`
		Members    []string `json:"members"`
		HumanMuted bool     `json:"humanMuted"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("payload: %v %s", err, out)
	}
	if payload.OwnerID != collabchannel.HumanLocal {
		t.Fatalf("owner = %q, want the fixed human owner %s", payload.OwnerID, collabchannel.HumanLocal)
	}
	if payload.DeputyID != depID {
		t.Fatalf("deputy default = %q, want the creator self-appointment %q", payload.DeputyID, depID)
	}
	if !payload.HumanMuted {
		t.Fatal("an agent-founded group must start human-muted (方案③ 建群默认免扰开)")
	}
	for _, want := range []string{depID, "sc_peer1", "sc_peer2", collabchannel.HumanLocal} {
		if !containsString(payload.Members, want) {
			t.Fatalf("roster missing %s: %s", want, out)
		}
	}

	// 落库复核：owner 类型 human、免扰与 deputy 与工具回执一致。
	store, err := collabchannel.Open(deputyCfg.MailDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	c, err := store.Channel(payload.Channel)
	if err != nil {
		t.Fatal(err)
	}
	if c.OwnerType != collabchannel.MemberTypeHuman || c.OwnerID != collabchannel.HumanLocal {
		t.Fatalf("persisted owner = %s:%s, want human:%s", c.OwnerType, c.OwnerID, collabchannel.HumanLocal)
	}
	if !c.HumanMuted || c.DeputyID != depID {
		t.Fatalf("persisted mute/deputy = %v/%q, want true/%q", c.HumanMuted, c.DeputyID, depID)
	}
}

// 验收②正例+反例（资格钉）：入参指定 deputy（派他）成功；普通成员调用被拒；
// human 身份被拒；无身份被拒；派 human 被拒。
func TestChannelCreateEligibilityGate(t *testing.T) {
	deputyCfg, memberCfg, _, depID, _ := createFixture(t)
	ctx := context.Background()

	// 正例：派他——deputy 指定群内另一成员。
	out, err := NewChannelCreateTool(deputyCfg).Execute(ctx, json.RawMessage(`{"name":"派他小群","members":["sc_peer1","sc_peer2"],"deputy":"sc_peer2"}`))
	if err != nil {
		t.Fatalf("naming a member as deputy must pass: %v", err)
	}
	var payload struct {
		DeputyID string `json:"deputyId"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("payload: %v %s", err, out)
	}
	if payload.DeputyID != "sc_peer2" {
		t.Fatalf("named deputy = %q, want sc_peer2", payload.DeputyID)
	}

	// 反例①（验收② 资格钉，破坏即红的红面）：普通成员建群被拒，文案指明
	// 已存在的下一步（human 群主详情抽屉任命）。
	_, err = NewChannelCreateTool(memberCfg).Execute(ctx, json.RawMessage(`{"name":"越权小群"}`))
	if err == nil || !strings.Contains(err.Error(), "is not the deputy of any human-owned channel") {
		t.Fatalf("a non-deputy must be refused by the entry eligibility gate, got %v", err)
	}

	// 反例②：human 身份不走副管理员入口（human 从桌面 UI 建群）。
	humanCfg := deputyCfg
	humanCfg.CurrentContactID = collabchannel.HumanLocal
	if _, err := NewChannelCreateTool(humanCfg).Execute(ctx, json.RawMessage(`{"name":"人类小群"}`)); err == nil || !strings.Contains(err.Error(), "desktop UI") {
		t.Fatalf("the human must be refused at the deputy entry, got %v", err)
	}

	// 反例③：无身份（无活路径且无快照——身份链两级皆空才真正无身份；
	// 有活路径时身份链会首次铸造，故这里双空构造）。
	noIDCfg := deputyCfg
	noIDCfg.CurrentContactID = ""
	noIDCfg.ResolveSessionPath = func() string { return "" }
	if _, err := NewChannelCreateTool(noIDCfg).Execute(ctx, json.RawMessage(`{"name":"无身份小群"}`)); err == nil || !strings.Contains(err.Error(), "no session identity") {
		t.Fatalf("an identityless caller must be refused, got %v", err)
	}

	// 反例④：派 human 当 deputy（deputy 必须是会话）。
	if _, err := NewChannelCreateTool(deputyCfg).Execute(ctx, json.RawMessage(`{"name":"派human小群","deputy":"human:local"}`)); err == nil || !strings.Contains(err.Error(), "cannot be the deputy") {
		t.Fatalf("delegating to the human must be refused, got %v", err)
	}

	// 反例⑤：参数面——缺 name。
	if _, err := NewChannelCreateTool(deputyCfg).Execute(ctx, json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "name is required") {
		t.Fatalf("missing name must be refused, got %v", err)
	}

	_ = depID
}

// 验收③：channel_set_deputy 换任/自任（无 actor 校验的用户拍板口径——Store
// 校验即全部门）；普通成员也可调用（零新权限模型），换任=替换。
func TestChannelSetDeputyToolReassigns(t *testing.T) {
	deputyCfg, memberCfg, _, depID, memID := createFixture(t)
	ctx := context.Background()

	// 换任：把 deputy 位从 depID 换到 memID——调用方是普通成员（方案②：
	// SetDeputy 无 actor 校验，调用面暴露即用）。
	out, err := NewChannelSetDeputyTool(memberCfg).Execute(ctx, json.RawMessage(`{"channel":"资格演练群","contact":"`+memID+`"}`))
	if err != nil {
		t.Fatalf("set_deputy must pass without caller credential (user ruling): %v", err)
	}
	var payload struct {
		DeputyID string `json:"deputyId"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		t.Fatalf("payload: %v %s", err, out)
	}
	if payload.DeputyID != memID {
		t.Fatalf("deputy after re-assignment = %q, want %q", payload.DeputyID, memID)
	}
	// 换任生效：原 deputy 失去资格（「当前是」口径），新 deputy 获得建群资格。
	store, err := collabchannel.Open(deputyCfg.MailDir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	oldEligible, err := store.ContactIsDeputyOfHumanChannel(depID)
	if err != nil {
		t.Fatal(err)
	}
	newEligible, err := store.ContactIsDeputyOfHumanChannel(memID)
	if err != nil {
		t.Fatal(err)
	}
	if oldEligible || !newEligible {
		t.Fatalf("eligibility after re-assignment: old=%v new=%v, want false/true", oldEligible, newEligible)
	}

	// 反例：目标非群内成员 / human / 未知群 / 缺参。
	if _, err := NewChannelSetDeputyTool(memberCfg).Execute(ctx, json.RawMessage(`{"channel":"资格演练群","contact":"sc_stranger"}`)); err == nil {
		t.Fatal("appointing a non-member must be refused")
	}
	if _, err := NewChannelSetDeputyTool(memberCfg).Execute(ctx, json.RawMessage(`{"channel":"资格演练群","contact":"human:local"}`)); err == nil {
		t.Fatal("appointing the human must be refused")
	}
	if _, err := NewChannelSetDeputyTool(memberCfg).Execute(ctx, json.RawMessage(`{"channel":"不存在","contact":"`+memID+`"}`)); err == nil {
		t.Fatal("an unknown channel must be refused")
	}
	if _, err := NewChannelSetDeputyTool(memberCfg).Execute(ctx, json.RawMessage(`{"channel":"资格演练群"}`)); err == nil {
		t.Fatal("missing contact must be refused")
	}
}
