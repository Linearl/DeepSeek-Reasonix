package main

// tl2099 — 人类免扰开关 + 副管理员哨兵折叠的 Wails 桥面验收（API 级场景，
// 与 collab_channel_app_test.go 同一隔离模式）：
//
//   免扰：human 自建群默认未免扰（语义不变）→ ChannelSetHumanMuted 翻转 →
//         幂等；折叠哨兵：ChannelSetDeputy 空串=撤销（App 绑定壳收敛为
//         一个方法，human 任命/撤销权零回归）。

import (
	"testing"
)

func TestChannelSetHumanMutedBinding(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()

	ch, err := app.ChannelCreateForHuman("免扰桥面", "", 0)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if ch.HumanMuted {
		t.Fatal("a human-founded group must start unmuted (语义不变)")
	}

	// 开免扰（幂等双开）→ 关（恢复通知）。
	muted, err := app.ChannelSetHumanMuted(ch.ID, true)
	if err != nil {
		t.Fatalf("mute: %v", err)
	}
	if !muted.HumanMuted {
		t.Fatal("muting must set the flag")
	}
	muted, err = app.ChannelSetHumanMuted(ch.ID, true)
	if err != nil {
		t.Fatalf("idempotent mute: %v", err)
	}
	if !muted.HumanMuted {
		t.Fatal("double mute must stay muted")
	}
	unmuted, err := app.ChannelSetHumanMuted(ch.ID, false)
	if err != nil {
		t.Fatalf("unmute: %v", err)
	}
	if unmuted.HumanMuted {
		t.Fatal("un-muting must clear the flag")
	}
}

func TestChannelSetDeputyEmptySentinelClears(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()

	ch, err := app.ChannelCreateForHuman("哨兵桥面", "", 0)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if _, err := app.ChannelInvite(ch.ID, []string{"sc_dev6", "sc_merge"}); err != nil {
		t.Fatalf("invite: %v", err)
	}
	if _, err := app.ChannelSetDeputy(ch.ID, "sc_dev6"); err != nil {
		t.Fatalf("appoint: %v", err)
	}

	// tl2099 折叠：空串=撤销（同一 wire 面）；撤销后可再任命（human 任命权
	// 零回归——任命/撤销/再任命全链走通）。
	cleared, err := app.ChannelSetDeputy(ch.ID, "")
	if err != nil {
		t.Fatalf("clear via empty sentinel: %v", err)
	}
	if cleared.DeputyID != "" {
		t.Fatalf("deputy after sentinel clear = %q, want empty", cleared.DeputyID)
	}
	// 幂等：再清一次不报错。
	if _, err := app.ChannelSetDeputy(ch.ID, ""); err != nil {
		t.Fatalf("idempotent clear: %v", err)
	}
	// 再任命照常。
	reappointed, err := app.ChannelSetDeputy(ch.ID, "sc_merge")
	if err != nil {
		t.Fatalf("re-appoint after clear: %v", err)
	}
	if reappointed.DeputyID != "sc_merge" {
		t.Fatalf("deputy after re-appointment = %q, want sc_merge", reappointed.DeputyID)
	}
}
