package agent

import (
	"path/filepath"
	"testing"
)

// tl2081 tests — US-2 身份注册数据生产者（自动化桶/系统桶）。
//
// 契约（AC2.1/AC2.2）：heartbeat/system 会话注册 identityType 后，邮件中心
// resolver（collabinbox classify）才可能命中对应桶；注册必须
// ① 不动 purpose/duties（SetSessionDuty 会覆写 purpose，注册方不拥有它）
// ② 幂等（心跳回合每次运行都过这里，同值零语义变化）
// ③ 非法值先拒后写（五值枚举闸门与 SetSessionDuty 同源）。
// 对偶：注册被删/漏调 → identityType 留空 → classify 恒落兜底桶（mention）
// —— desktop 侧 classify 流测试钉住这条链，本文件钉注册侧本身。

func TestSetSessionIdentityTypeStampsWithoutTouchingPurpose(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if _, err := SetSessionPurpose(path, "记忆整理双周轮"); err != nil {
		t.Fatalf("seed purpose: %v", err)
	}
	contact, err := SetSessionIdentityType(path, "heartbeat", "")
	if err != nil {
		t.Fatalf("stamp identity: %v", err)
	}
	if contact == "" {
		t.Fatal("contact id must survive (or be minted) by the identity stamp")
	}
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok {
		t.Fatalf("load meta: ok=%v err=%v", ok, err)
	}
	if meta.IdentityType != "heartbeat" {
		t.Fatalf("identityType = %q, want heartbeat", meta.IdentityType)
	}
	if meta.Purpose != "记忆整理双周轮" {
		t.Fatalf("purpose = %q, want untouched %q — the registrar does not own purpose", meta.Purpose, "记忆整理双周轮")
	}
	if meta.ContactID != contact {
		t.Fatalf("contact id drifted: %q vs returned %q", meta.ContactID, contact)
	}
}

// 对偶①续：re-stamp 换身份是替换不是叠加；空 domain 清 domain。
func TestSetSessionIdentityTypeReplacesIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if _, err := SetSessionIdentityType(path, "sub", "research"); err != nil {
		t.Fatalf("seed identity: %v", err)
	}
	if _, err := SetSessionIdentityType(path, "system", ""); err != nil {
		t.Fatalf("re-stamp: %v", err)
	}
	meta, _, err := LoadBranchMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta.IdentityType != "system" || meta.IdentityDomain != "" {
		t.Fatalf("identity = %q/%q, want system/\"\" (replace semantics)", meta.IdentityType, meta.IdentityDomain)
	}
}

// 幂等：同值重复注册返回同一 contact（心跳每次运行都调用，语义必须稳定）。
func TestSetSessionIdentityTypeIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	first, err := SetSessionIdentityType(path, "heartbeat", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := SetSessionIdentityType(path, "heartbeat", "")
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("contact id drifted across idempotent stamps: %q vs %q", first, second)
	}
	meta, _, err := LoadBranchMeta(path)
	if err != nil {
		t.Fatal(err)
	}
	if meta.IdentityType != "heartbeat" {
		t.Fatalf("identityType = %q after re-stamp, want heartbeat", meta.IdentityType)
	}
}

// 非法值先拒后写：未知身份类型必须报错且不落盘（五值枚举闸门）。
func TestSetSessionIdentityTypeRejectsUnknownType(t *testing.T) {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if _, err := SetSessionPurpose(path, "既有用途"); err != nil {
		t.Fatalf("seed meta: %v", err)
	}
	if _, err := SetSessionIdentityType(path, "robot", ""); err == nil {
		t.Fatal("unknown identity type must be rejected before any write")
	}
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok {
		t.Fatalf("load meta after rejection: ok=%v err=%v", ok, err)
	}
	if meta.IdentityType != "" {
		t.Fatalf("identityType = %q after a rejected stamp — the enum gate must precede the write", meta.IdentityType)
	}
	if meta.Purpose != "既有用途" {
		t.Fatalf("purpose = %q mutated by a rejected stamp", meta.Purpose)
	}
}
