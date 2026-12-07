package collab

import (
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/collabinbox"
	"reasonix/internal/event"
	"reasonix/internal/sessioncollab"
	"reasonix/internal/testenv"
)

// askDeciderTimeoutRefusal mirrors control.askDeciderTimeoutRefusal
// (the vocabulary lives in internal/control; this package stays control-free
// by design, so the test pins the string literal the badge renders).
const askDeciderTimeoutRefusal = "autopilot:timeout-refusal"

// tl2081 tests — ask 审批信落库→审批桶视图→裁决留痕的宿主全链（AC1.1 +
// AC1.3 + AC1.4 的桌面半边）。
//
// 契约：recorder 写出的信必须
// ① kind=approval 显式戳（classify 优先级 1，审批桶命中）
// ② Approver=发起会话 contact（待我审 子态可判定）
// ③ 落在 human:local 信箱且落库即结算（泵不可认领 ⇒ 无注入；无未读角标）
// ④ Decide 后 DecidedBy 留痕、三子态翻转正确。
// 对偶：删掉 Kind 戳 → 信落 mention 桶（①红）；删掉 Ack → 结算断言红。

func askMailTestQuestions() []event.AskQuestion {
	return []event.AskQuestion{{
		ID:      "q1",
		Header:  "数据库",
		Prompt:  "选哪条迁移路线？",
		Options: []event.AskOption{{Label: "原地扩列", Description: "停机窗口内完成"}, {Label: "影子表双写"}},
	}}
}

func TestAskApprovalRecorderWritesApprovalBucketMail(t *testing.T) {
	home := testenv.RobustTempDir(t)
	t.Setenv("REASONIX_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix"))

	sessionPath := filepath.Join(t.TempDir(), "worker.jsonl")
	contact, err := agent.SetSessionPurpose(sessionPath, "迁移执行子对话")
	if err != nil {
		t.Fatalf("seed session meta: %v", err)
	}

	rec := AskApprovalMailRecorder()
	mailID := rec.AskApprovalInitiated(sessionPath, askMailTestQuestions())
	if mailID == "" {
		t.Fatal("recorder returned no mail id — the approval record must exist once the ask surfaces (AC1.1)")
	}

	// ①+③ 落库读数：审批桶命中、字段齐、已结算（无角标压力）。
	store := InboxStore()
	ctx := collabInboxCtx()
	rows, degraded := store.Mail().History(ctx)
	if degraded {
		t.Fatal("history read degraded in an isolated test dir")
	}
	var found *sessioncollab.MailMessage
	var rowRead bool
	for _, r := range rows {
		if r.Mail.ID == mailID {
			copy := r.Mail
			found = &copy
			rowRead = r.Read
		}
	}
	if found == nil {
		t.Fatalf("mail %s not in any inbox — the record must sit in the human:local mailbox", mailID)
	}
	if found.To != AskApprovalMailbox {
		t.Fatalf("recipient = %q, want the audit mailbox %q (no session owns it ⇒ pump can never claim/inject)", found.To, AskApprovalMailbox)
	}
	if !strings.EqualFold(found.Kind, AskApprovalKind) {
		t.Fatalf("kind = %q, want %q — without the explicit stamp the entry falls to the mention bucket (对偶: 删戳即红)", found.Kind, AskApprovalKind)
	}
	if found.Approver != contact {
		t.Fatalf("approver = %q, want the initiating session contact %q (待我审 判定依赖它)", found.Approver, contact)
	}
	if found.From != contact || found.FromSession != sessionPath {
		t.Fatalf("from/fromSession = %q/%q, want %q/%q (发起会话 must ride the record)", found.From, found.FromSession, contact, sessionPath)
	}
	for _, needle := range []string{"数据库", "迁移路线", "原地扩列", "影子表双写", sessionPath} {
		if !strings.Contains(found.Body, needle) {
			t.Fatalf("body missing %q — AC1.1 要求标题/选项摘要/发起会话都在信里; body=%q", needle, found.Body)
		}
	}
	if !rowRead {
		t.Fatal("record not settled at write time — 落库即结算 keeps the view out of the unread badge (对偶: 删 Ack 即红)")
	}

	// AC1.3 子态：裁决前 pendingMe/mine 亮；裁决后 decided 翻转、pendingMe 灭。
	snap, err := store.List(ctx, collabinbox.Query{Bucket: collabinbox.BucketApproval, Viewer: contact}, false)
	if err != nil {
		t.Fatalf("list approval bucket: %v", err)
	}
	var entry *collabinbox.Entry
	for i := range snap.Entries {
		if snap.Entries[i].ID == mailID {
			entry = &snap.Entries[i]
		}
	}
	if entry == nil {
		t.Fatal("approval-bucket list does not contain the ask record — 审批桶 UI 已接线但数据必须能进桶")
	}
	if !entry.PendingMe || !entry.Mine {
		t.Fatalf("sub-states before decide: pendingMe=%v mine=%v, want both true for the initiating viewer", entry.PendingMe, entry.Mine)
	}
	if entry.DecidedBy != "" {
		t.Fatalf("decidedBy = %q before any decision, want empty", entry.DecidedBy)
	}

	if _, err := store.Decide(ctx, mailID, askDeciderTimeoutRefusal); err != nil {
		t.Fatalf("decide: %v", err)
	}
	snap, err = store.List(ctx, collabinbox.Query{Bucket: collabinbox.BucketApproval, State: collabinbox.StateDecided, Viewer: contact}, false)
	if err != nil {
		t.Fatalf("list decided sub-state: %v", err)
	}
	var decided *collabinbox.Entry
	for i := range snap.Entries {
		if snap.Entries[i].ID == mailID {
			decided = &snap.Entries[i]
		}
	}
	if decided == nil || decided.DecidedBy != askDeciderTimeoutRefusal {
		t.Fatalf("decided sub-state entry = %+v, want the record with decidedBy=%q (裁决者必须记录, task 320 d)", decided, askDeciderTimeoutRefusal)
	}

	// recorder 的 Decide 半边走同一 store 路径：decidedBy 词汇直达徽章。
	rec.AskApprovalDecided(mailID, "")
	// 空 decider 必须是防御性 no-op（不能把留痕洗掉）。
	snap, err = store.List(ctx, collabinbox.Query{Bucket: collabinbox.BucketApproval, Viewer: contact}, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := range snap.Entries {
		if snap.Entries[i].ID == mailID && snap.Entries[i].DecidedBy == "" {
			t.Fatal("an empty-decider call wiped the recorded decider — no-op required")
		}
	}
}

// 对偶基线：非协作会话（无 contact）诚实不写——宁缺勿猜。
func TestAskApprovalRecorderSkipsUnaddressableSession(t *testing.T) {
	home := testenv.RobustTempDir(t)
	t.Setenv("REASONIX_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix"))

	rec := AskApprovalMailRecorder()
	if id := rec.AskApprovalInitiated(filepath.Join(t.TempDir(), "no-meta.jsonl"), askMailTestQuestions()); id != "" {
		t.Fatalf("session without a collab contact produced mail %s — honest absence required", id)
	}
}
