package collab

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/collabinbox"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/testenv"
)

// tl2222p3 tests —— 网关透传审批/作答留痕的宿主半边（tl2081 同款通道全链）。
//
// 契约：GatewayPassThroughMail 写出的信必须
// ① kind=approval 显式戳（审批桶命中，与桌面 ask 留痕同桶）
// ② 落在 ask-audit 专用信箱（无会话认领 ⇒ 泵不可认领/注入）
// ③ 落库即结算（不占未读角标）
// ④ 裁决者=gateway[:设备id]（与桌面 human / 自动策略 vocabulary 可区分）
// 对偶：摘掉本生产者（桥侧 trace 摘除）→ 桥侧测试红；摘掉 Kind 戳 → ①红。
// 失败边界：不可寻址会话（无 branch meta）诚实缺席，不猜身份。

func TestGatewayPassThroughMailWritesApprovalBucketRecord(t *testing.T) {
	home := testenv.RobustTempDir(t)
	t.Setenv("REASONIX_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix"))

	sessionPath := filepath.Join(t.TempDir(), "worker.jsonl")
	contact, err := agent.SetSessionPurpose(sessionPath, "GC 联调会话")
	if err != nil {
		t.Fatalf("seed session meta: %v", err)
	}

	GatewayPassThroughMail(sessionPath, "approve", "7", "dev-pixel-9", "approval approved via gateway")

	store := InboxStore()
	ctx := collabInboxCtx()
	rows, degraded := store.Mail().History(ctx)
	if degraded {
		t.Fatal("history read degraded in an isolated test dir")
	}
	var found *sessioncollab.MailMessage
	var rowRead bool
	for _, r := range rows {
		if r.Mail.To == AskApprovalMailbox && strings.Contains(r.Mail.Body, "网关透传：approve") {
			copy := r.Mail
			found = &copy
			rowRead = r.Read
		}
	}
	if found == nil {
		t.Fatalf("gateway pass-through record missing from any inbox (rows=%d) — 每次透传必须留痕", len(rows))
	}
	if found.Kind != AskApprovalKind {
		t.Fatalf("kind = %q, want %q — 显式戳缺失会落 mention 桶 (对偶: 删戳即红)", found.Kind, AskApprovalKind)
	}
	if found.From != contact || found.FromSession != sessionPath {
		t.Fatalf("from/fromSession = %q/%q, want %q/%q", found.From, found.FromSession, contact, sessionPath)
	}
	for _, needle := range []string{"approve", "7", "dev-pixel-9", sessionPath, "留痕视图"} {
		if !strings.Contains(found.Body, needle) {
			t.Fatalf("body missing %q — 记录必须自含动作/请求/设备/会话/时间; body=%q", needle, found.Body)
		}
	}
	if !rowRead {
		t.Fatal("record not settled at write time — 落库即结算 keeps the view out of the unread badge (对偶: 删 Ack 即红)")
	}

	// ④ 裁决者：gateway:<设备id>，与 human/auto vocabulary 可区分。
	snap, err := store.List(ctx, collabinbox.Query{Bucket: collabinbox.BucketApproval, State: collabinbox.StateDecided, Viewer: contact}, false)
	if err != nil {
		t.Fatalf("list approval bucket: %v", err)
	}
	var entry *collabinbox.Entry
	for i := range snap.Entries {
		if snap.Entries[i].ID == found.ID {
			entry = &snap.Entries[i]
		}
	}
	if entry == nil {
		t.Fatal("decided approval-bucket entry missing — the record must land decided (不占 待我审 池)")
	}
	if entry.DecidedBy != "gateway:dev-pixel-9" {
		t.Fatalf("decidedBy = %q, want gateway:dev-pixel-9 (裁决者必须记录，task 320 d)", entry.DecidedBy)
	}
}

// TestGatewayPassThroughMailUnknownDeviceAndUnaddressableSession pins the two
// honest edges: a session without branch meta still leaves its record but
// with the explicit "gateway" sender token (NOT a guessed contact id —
// 「每次透传写信件留痕」是硬要求，诚实缺席只适用于身份字段), and the device
// line reads "unknown" when the transport carried no device id.
func TestGatewayPassThroughMailUnknownDeviceAndUnaddressableSession(t *testing.T) {
	home := testenv.RobustTempDir(t)
	t.Setenv("REASONIX_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix"))

	// Unaddressable session (no meta seeded): record exists, sender is the
	// explicit gateway token — never a fabricated contact id.
	bare := filepath.Join(t.TempDir(), "bare.jsonl")
	GatewayPassThroughMail(bare, "deny", "3", "dev-1", "x")
	store := InboxStore()
	ctx := collabInboxCtx()
	rows, degraded := store.Mail().History(ctx)
	if degraded {
		t.Fatal("history read degraded in an isolated test dir")
	}
	var bareRecord *sessioncollab.MailMessage
	for _, r := range rows {
		if r.Mail.To == AskApprovalMailbox && strings.Contains(r.Mail.Body, "网关透传：deny") {
			copy := r.Mail
			bareRecord = &copy
		}
	}
	if bareRecord == nil {
		t.Fatal("unaddressable session left no record — 每次透传必须留痕")
	}
	if bareRecord.From != GatewayPassthroughDeciderPrefix {
		t.Fatalf("unaddressable sender = %q, want the explicit %q token (身份诚实缺席≠记录缺席)", bareRecord.From, GatewayPassthroughDeciderPrefix)
	}

	// Addressable session, no device id: the record exists and the device
	// line is the explicit "unknown" (never silently omitted).
	sessionPath := filepath.Join(t.TempDir(), "with-meta.jsonl")
	if _, err := agent.SetSessionPurpose(sessionPath, "无设备头联调"); err != nil {
		t.Fatalf("seed session meta: %v", err)
	}
	GatewayPassThroughMail(sessionPath, "answer", "12", "", "ask answered via gateway")
	rows, degraded = store.Mail().History(ctx)
	if degraded {
		t.Fatal("history read degraded in an isolated test dir")
	}
	var found *sessioncollab.MailMessage
	for _, r := range rows {
		if r.Mail.To == AskApprovalMailbox && strings.Contains(r.Mail.Body, "网关透传：answer") {
			copy := r.Mail
			found = &copy
		}
	}
	if found == nil {
		t.Fatal("device-less pass-through left no record — 每次透传必须留痕")
	}
	if !strings.Contains(found.Body, "设备: unknown") {
		t.Fatalf("device line = %q, want the explicit unknown", found.Body)
	}
}
