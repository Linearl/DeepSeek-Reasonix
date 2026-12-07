package agent

import (
	"path/filepath"
	"testing"
)

// tl2081（AC2.2 自愈）——ensureInbox pinned 命中路径的身份自愈。
//
// 契约：task-348 身份是可选注册，固定名会话多半铸于字段存在之前；pinned
// 命中原来不做注册，旧意见箱会话的 identityType 永远为空，邮件中心
// resolver 恒落兜底桶。自愈后：pinned 会话补上 identityType=system。
// 对偶：删掉自愈调用 → 旧会话身份恒空 → 本测试红（system 身份来信无法
// 命中 system 桶分支，只能靠显式 Kind 戳兜底）。

func TestEnsureInboxPinnedSessionSelfHealsSystemIdentity(t *testing.T) {
	mailDir := t.TempDir()
	sessionPath := filepath.Join(t.TempDir(), "feedback-session.jsonl")
	// 预置一个「铸于 task-348 之前」的意见箱会话：有 contact、无身份。
	if _, err := SetSessionPurpose(sessionPath, FeedbackInboxPurpose); err != nil {
		t.Fatalf("seed legacy inbox session: %v", err)
	}
	meta, ok, err := LoadBranchMeta(sessionPath)
	if err != nil || !ok || meta.ContactID == "" {
		t.Fatalf("seed meta: ok=%v err=%v contact=%q", ok, err, meta.ContactID)
	}
	legacyContact := meta.ContactID
	if meta.IdentityType != "" {
		t.Fatalf("precondition: legacy session must have no identity, got %q", meta.IdentityType)
	}

	// 注册表钉住该地址（mint-once 契约的既有锚），注册表路径指到隔离目录。
	// cleanup 还原默认闭包（与 feedback_mail_test.go 同约定）——还原成 nil 会
	// 毒化包级 var，后续测试经 contactRegistryPath 调用即 nil func panic。
	SetContactRegistryPath(func(string) string { return filepath.Join(mailDir, "contact-registry.json") })
	t.Cleanup(func() {
		SetContactRegistryPath(func(mailDir string) string {
			return filepath.Join(mailDir, "contact-registry.json")
		})
	})
	if err := registerContactByName(mailDir, FeedbackInboxRegistryName, legacyContact); err != nil {
		t.Fatalf("pin registry: %v", err)
	}

	cfg := FeedbackMailConfig{
		MailDir:        mailDir,
		ResolveSession: func(contactID string) (string, bool) { return sessionPath, contactID == legacyContact },
	}
	contactID, gotPath, title, err := cfg.ensureInbox()
	if err != nil {
		t.Fatalf("ensureInbox: %v", err)
	}
	if contactID != legacyContact || gotPath != sessionPath || title != FeedbackInboxTitle {
		t.Fatalf("ensureInbox = (%q, %q, %q), want pinned (%q, %q, %q)", contactID, gotPath, title, legacyContact, sessionPath, FeedbackInboxTitle)
	}

	healed, ok, err := LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		t.Fatalf("load healed meta: ok=%v err=%v", ok, err)
	}
	if healed.IdentityType != FeedbackInboxIdentityType {
		t.Fatalf("identityType = %q, want self-healed %q (AC2.2: system 身份来信落系统桶)", healed.IdentityType, FeedbackInboxIdentityType)
	}
	if healed.IdentityDomain != "feedback" {
		t.Fatalf("identityDomain = %q, want feedback (与创建路径同值)", healed.IdentityDomain)
	}
	if healed.Purpose != FeedbackInboxPurpose {
		t.Fatalf("purpose = %q mutated by the self-heal — it must be identity-only", healed.Purpose)
	}
}
