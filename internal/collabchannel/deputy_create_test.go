package collabchannel

// tl2099 — 副管理员建群与人类免扰的数据层契约钉（用户方案三点）：
//
//   资格谓词（方案①）：ContactIsDeputyOfHumanChannel = 「当前是某 human 群
//            的 deputy」——正例（在任副管理员）与反例（普通成员/撤销后/换任
//            后的前任）逐态钉死；入口校验破坏即红的红面在此。
//   建群（方案①②）：CreateChannelAsDeputy 固定 owner=human:local、缺省
//            deputy=建群者自任、派他须为群内成员、人类群主是创始成员、
//            建群默认免扰开。
//   免扰（方案③）：SetHumanMuted 翻转往返 + 跨打开持久（SQLite 行=跨端
//            持久真相源）；v5→v6 additive 迁移——老群默认未免扰（语义不变）。

import (
	"path/filepath"
	"strings"
	"testing"
)

// 验收②（资格谓词钉）：在任副管理员=true；普通成员/空串=false；换任后前任
// 失格；撤销后全员失格；human 群无副管理员时无人合格。
func TestContactIsDeputyOfHumanChannel(t *testing.T) {
	s := testStore(t)
	g := humanGroup(t, s, "资格群")
	if err := s.Join(g.ID, "sc_dev"); err != nil {
		t.Fatal(err)
	}
	if err := s.Join(g.ID, "sc_peer"); err != nil {
		t.Fatal(err)
	}

	// 无副管理员：无人合格。
	for _, who := range []string{"sc_dev", "sc_peer", HumanLocal, ""} {
		ok, err := s.ContactIsDeputyOfHumanChannel(who)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			t.Fatalf("%q must not be eligible before any appointment", who)
		}
	}

	// 任命 sc_dev：只有 sc_dev 合格。
	if _, err := s.SetDeputy(g.ID, "sc_dev"); err != nil {
		t.Fatal(err)
	}
	ok, err := s.ContactIsDeputyOfHumanChannel("sc_dev")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("the sitting deputy must be eligible")
	}
	for _, who := range []string{"sc_peer", HumanLocal} {
		ok, err = s.ContactIsDeputyOfHumanChannel(who)
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			t.Fatalf("%q must not be eligible (not the deputy)", who)
		}
	}

	// 换任=替换（「当前是」口径）：前任失格，新任合格。
	if _, err := s.SetDeputy(g.ID, "sc_peer"); err != nil {
		t.Fatal(err)
	}
	ok, err = s.ContactIsDeputyOfHumanChannel("sc_dev")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("the replaced deputy must lose eligibility immediately")
	}
	ok, err = s.ContactIsDeputyOfHumanChannel("sc_peer")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("the new deputy must be eligible")
	}

	// 撤销：全员失格。
	if _, err := s.UnsetDeputy(g.ID); err != nil {
		t.Fatal(err)
	}
	ok, err = s.ContactIsDeputyOfHumanChannel("sc_peer")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("nobody is eligible after the deputy seat is cleared")
	}
}

// 验收①（建群固化）：owner=human:local（type human）、deputy 缺省自任/派他
// 须为群内成员、建群者恒在列、human 群主是创始成员、建群默认免扰开。
func TestCreateChannelAsDeputyFounding(t *testing.T) {
	s := testStore(t)

	// 正例①：缺省自任。
	c, err := s.CreateChannelAsDeputy("盯板小群", "tl2099", 0, "sc_dev", "")
	if err != nil {
		t.Fatal(err)
	}
	if c.OwnerType != MemberTypeHuman || c.OwnerID != HumanLocal {
		t.Fatalf("owner = %s:%s, want human:%s", c.OwnerType, c.OwnerID, HumanLocal)
	}
	if c.DeputyID != "sc_dev" {
		t.Fatalf("deputy default = %q, want the creator self-appointment", c.DeputyID)
	}
	if !c.HumanMuted {
		t.Fatal("an agent-founded group must start human-muted (方案③)")
	}
	if !c.MembersDelivered(t, HumanLocal) || !c.MembersDelivered(t, "sc_dev") {
		t.Fatalf("founding members must include the human owner and the creator: %v", c.Members)
	}
	// 成员类型：human 行=human，建群者行=session。
	details, err := s.Members(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, m := range details {
		types[m.Contact] = m.Type
	}
	if types[HumanLocal] != MemberTypeHuman || types["sc_dev"] != MemberTypeSession {
		t.Fatalf("member types = %v, want human for the owner and session for the creator", types)
	}

	// 正例②：派他（群内成员）。
	c2, err := s.CreateChannelAsDeputy("派他小群", "", 0, "sc_dev", "sc_peer", "sc_peer", "sc_x")
	if err != nil {
		t.Fatal(err)
	}
	if c2.DeputyID != "sc_peer" {
		t.Fatalf("named deputy = %q, want sc_peer", c2.DeputyID)
	}
	if !c2.MembersDelivered(t, "sc_peer") || !c2.MembersDelivered(t, "sc_x") {
		t.Fatalf("named members must land: %v", c2.Members)
	}

	// 反例：派他非群内成员 → 拒绝（错误文案给已存在的下一步=加入 members）。
	if _, err := s.CreateChannelAsDeputy("派错小群", "", 0, "sc_dev", "sc_stranger"); err == nil ||
		!strings.Contains(err.Error(), "must be a member of the new group") {
		t.Fatalf("a deputy outside members must be refused, got %v", err)
	}
	// 反例：deputy=human。
	if _, err := s.CreateChannelAsDeputy("派human小群", "", 0, "sc_dev", HumanLocal); err == nil {
		t.Fatal("the human cannot be the deputy")
	}
	// 反例：建群者为空 / 为 human。
	if _, err := s.CreateChannelAsDeputy("无主小群", "", 0, "", ""); err == nil {
		t.Fatal("an empty creator must be refused")
	}
	if _, err := s.CreateChannelAsDeputy("human建群", "", 0, HumanLocal, ""); err == nil {
		t.Fatal("the human does not found groups through the deputy entry")
	}
	// 反例：缺名。
	if _, err := s.CreateChannelAsDeputy("", "", 0, "sc_dev", ""); err == nil {
		t.Fatal("an empty name must be refused")
	}
}

// 验收③（免扰翻转）+ 跨打开持久：SetHumanMuted 幂等往返；重开 store 同一行
// 读回；human 自建群默认未免扰（语义不变）。
func TestSetHumanMutedRoundtripAndPersistence(t *testing.T) {
	dir := t.TempDir()
	mail := filepath.Join(dir, "mail")
	s, err := Open(mail)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.CreateChannelAsDeputy("免扰往返", "", 0, "sc_dev", "")
	if err != nil {
		t.Fatal(err)
	}
	// human 自建群默认未免扰。
	h, err := s.CreateChannelWithOwner("人类自建", "", 0, MemberTypeHuman, HumanLocal)
	if err != nil {
		t.Fatal(err)
	}
	hc, err := s.Channel(h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if hc.HumanMuted {
		t.Fatal("a human-founded group must start unmuted (语义不变)")
	}

	// 免扰开 → 关 → 开（幂等往返）。
	if _, err := s.SetHumanMuted(c.ID, false); err != nil {
		t.Fatal(err)
	}
	got, err := s.Channel(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.HumanMuted {
		t.Fatal("un-muting must clear the flag")
	}
	if _, err := s.SetHumanMuted(c.ID, true); err != nil {
		t.Fatal(err)
	}
	got, err = s.Channel(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HumanMuted {
		t.Fatal("re-muting must set the flag")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// 跨打开持久（SQLite 行=真相源；验收④ 开关状态跨端持久）。
	s2, err := Open(mail)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	got, err = s2.Channel(c.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.HumanMuted {
		t.Fatal("the mute flag must persist across a store reopen")
	}
}

// v5→v6 additive：老库存量行迁移后 human_muted=0（未免扰，语义不变），
// 既有行值零改动。
func TestSchemaV5MigratesToV6Additively(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.CreateChannelWithOwner("v5老群", "", 0, MemberTypeHuman, HumanLocal)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Join(g.ID, "sc_dev"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	c, err := s2.Channel(g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != g.ID || c.OwnerID != HumanLocal || c.DeputyID != "" || c.HumanMuted {
		t.Fatalf("reopened pre-v6 channel drifted: id=%s owner=%s deputy=%q muted=%v (want unchanged/false)",
			c.ID, c.OwnerID, c.DeputyID, c.HumanMuted)
	}
}
