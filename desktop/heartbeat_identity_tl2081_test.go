package main

import (
	"path/filepath"
	"testing"

	"reasonix/desktop/internal/desktop/heartbeat"
	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/agent"
)

// tl2081 tests — 心跳回合提交点的身份注册（AC2.1 自动化桶数据生产者）。
//
// 契约：只有调度器自建的心跳话题（task-17 origin 戳）才注册
// identityType=heartbeat；复用模式绑定的用户会话（task 437）绝不改身份，
// 否则它的来信被误分拣进自动化桶、准入来源被翻成 system。
// 对偶①：删掉 isHeartbeatTopicSession 作用域判定 → 用户会话被误盖 → 红。
// 对偶②：删掉注册调用 → 心跳会话身份恒空 → classify 恒落 mention → 红
// （classify 链本身由 collabinbox 既有测试钉住）。

func TestHeartbeatSubmitRegistersIdentityForOwnedTopics(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()

	// 心跳自有话题：先盖 task-17 origin 戳（引擎在提交前必盖，同序）。
	hbTopic, err := app.CreateTopic("global", "", "Heartbeat: 清理轮")
	if err != nil {
		t.Fatalf("create heartbeat topic: %v", err)
	}
	if err := app.topicState.MarkTopicOrigin("", hbTopic.ID, heartbeat.HeartbeatTopicOrigin, "task-hb"); err != nil {
		t.Fatalf("stamp origin: %v", err)
	}
	hbSession := filepath.Join(t.TempDir(), "hb-session.jsonl")
	if _, err := agent.SetSessionPurpose(hbSession, "定时清理轮"); err != nil {
		t.Fatalf("seed heartbeat session meta: %v", err)
	}

	stampHeartbeatIdentityForSubmit(app, &tabcore.WorkspaceTab{TopicID: hbTopic.ID, SessionPath: hbSession})
	meta, ok, err := agent.LoadBranchMeta(hbSession)
	if err != nil || !ok {
		t.Fatalf("load heartbeat meta: ok=%v err=%v", ok, err)
	}
	if meta.IdentityType != "heartbeat" {
		t.Fatalf("identityType = %q, want heartbeat (对偶②: 注册调用被删则恒空，classify 恒落 mention)", meta.IdentityType)
	}
	if meta.Purpose != "定时清理轮" {
		t.Fatalf("purpose = %q mutated by the registration — it must be identity-only", meta.Purpose)
	}

	// 幂等：再次注册不改变语义（同值返回，身份不变）。
	stampHeartbeatIdentityForSubmit(app, &tabcore.WorkspaceTab{TopicID: hbTopic.ID, SessionPath: hbSession})
	meta2, _, err := agent.LoadBranchMeta(hbSession)
	if err != nil {
		t.Fatal(err)
	}
	if meta2.IdentityType != "heartbeat" || meta2.ContactID != meta.ContactID {
		t.Fatalf("second stamp drifted: identity=%q contact %q→%q", meta2.IdentityType, meta.ContactID, meta2.ContactID)
	}

	// 对偶①：无 origin 戳的话题（用户的复用绑定会话）绝不被盖 heartbeat。
	userTopic, err := app.CreateTopic("global", "", "用户工作会话")
	if err != nil {
		t.Fatal(err)
	}
	userSession := filepath.Join(t.TempDir(), "user-session.jsonl")
	if _, err := agent.SetSessionPurpose(userSession, "主线开发"); err != nil {
		t.Fatal(err)
	}
	stampHeartbeatIdentityForSubmit(app, &tabcore.WorkspaceTab{TopicID: userTopic.ID, SessionPath: userSession})
	userMeta, _, err := agent.LoadBranchMeta(userSession)
	if err != nil {
		t.Fatal(err)
	}
	if userMeta.IdentityType != "" {
		t.Fatalf("user-owned session identityType = %q, want untouched (对偶①: 作用域判定被删即红)", userMeta.IdentityType)
	}
	if userMeta.Purpose != "主线开发" {
		t.Fatalf("user session purpose = %q mutated", userMeta.Purpose)
	}
}
