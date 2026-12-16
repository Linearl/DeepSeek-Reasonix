package control

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/sessioninbox"
)

// tl2260 统一恢复对账钩子——验收矩阵（任务书）control 层逐形态用例：
//   - open（重启）/ rebind（换绑）/ close（停摆恢复）/ edit_resend /
//     planned_restart（840）逐形态注入未 settle 项，断言清零（A2）；
//   - promote 形态 = adoptDiskSession 换路径后的 ensureInbox 惰性重绑，落
//     open 钩子，用 SetSessionPath 换路径模拟同一分支（A2 promote 腿）；
//   - 破坏即红（A5）：close 停摆恢复走真实 Close()，摘除钩子该用例必红。

// seedDeliveryResidue plants one parked row carrying the tl2260 consumed
// stamp — the crash-window shape a reconcile sweep must settle by id. The
// store is closed again so the controller under test reaches it via its own
// open/transaction path.
func seedDeliveryResidue(t *testing.T, session, text, idem string) string {
	t.Helper()
	st, err := sessioninbox.Open(session, sessioninbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec, err := st.Enqueue(sessioninbox.EnqueueRequest{Envelope: sessioninbox.PromptEnvelope{SubmitText: text}, Idempotency: idem})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimItem(rec.ItemID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MarkDeliveryConsumed([]string{rec.ItemID}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetState(rec.ItemID, sessioninbox.StateUncertain, sessioninbox.BlockReasonRestartOrphan); err != nil {
		t.Fatal(err)
	}
	return rec.ItemID
}

// seedLiveQueue plants a plain queued row that must survive every sweep.
func seedLiveQueue(t *testing.T, session, text, idem string) string {
	t.Helper()
	st, err := sessioninbox.Open(session, sessioninbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	rec, err := st.Enqueue(sessioninbox.EnqueueRequest{Envelope: sessioninbox.PromptEnvelope{SubmitText: text}, Idempotency: idem})
	if err != nil {
		t.Fatal(err)
	}
	return rec.ItemID
}

func writeStubSession(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A2 open 形态：重启（store open）清扫 delivery=consumed 残留，活队列不动，
// 纯残留清扫不弹恢复横幅。
func TestReconcileOpenSweepsDeliveryResidue(t *testing.T) {
	dir := t.TempDir()
	session := writeStubSession(t, dir, "s.jsonl")
	residue := seedDeliveryResidue(t, session, "consumed before the restart", "k-residue")
	live := seedLiveQueue(t, session, "genuinely pending work", "k-live")

	c := New(Options{SessionPath: session, SessionDir: dir, Sink: event.Discard})
	snap := c.InboxSnapshot()
	if len(snap.Items) != 1 {
		t.Fatalf("items after open sweep = %+v, want only the live queued row", snap.Items)
	}
	if snap.Items[0].ID != live || snap.Items[0].State != sessioninbox.StateQueued {
		t.Fatalf("surviving row = %+v, want the queued live row", snap.Items[0])
	}
	_ = residue
	if snap.Paused || snap.Recovered || snap.RecoveredN != 0 {
		t.Fatalf("metadata = %+v, want no pause/banner for an applied-residue drop", snap)
	}
}

// A2 promote 腿：adoptDiskSession 换路径后的惰性重绑 = ensureInbox 的
// 换路径分支，同一 open 钩子。SetSessionPath 换路径模拟同分支。
func TestReconcilePathSwapRunsOpenHookOnAdoptedPath(t *testing.T) {
	dir := t.TempDir()
	copyPath := writeStubSession(t, dir, "copy.jsonl")
	mainPath := writeStubSession(t, dir, "main.jsonl")
	residue := seedDeliveryResidue(t, mainPath, "consumed on the promoted main", "k-promote")

	c := New(Options{SessionPath: copyPath, SessionDir: dir, Sink: event.Discard})
	if snap := c.InboxSnapshot(); len(snap.Items) != 0 {
		t.Fatalf("copy-path inbox should be empty, got %+v", snap.Items)
	}
	c.SetSessionPath(mainPath)
	snap := c.InboxSnapshot()
	if len(snap.Items) != 0 {
		t.Fatalf("adopted-path residue %+v must be swept by the open hook after the path swap", snap.Items)
	}
	_ = residue
}

// A2 rebind 形态：Resume/NewSession 走的 rebindInbox 同一钩子。
func TestReconcileRebindSweepsDeliveryResidue(t *testing.T) {
	dir := t.TempDir()
	pathA := writeStubSession(t, dir, "a.jsonl")
	pathB := writeStubSession(t, dir, "b.jsonl")
	residue := seedDeliveryResidue(t, pathB, "consumed before the reopen", "k-rebind")
	live := seedLiveQueue(t, pathB, "still pending", "k-rebind-live")

	c := New(Options{SessionPath: pathA, SessionDir: dir, Sink: event.Discard})
	if snap := c.InboxSnapshot(); len(snap.Items) != 0 {
		t.Fatalf("path A inbox should be empty, got %+v", snap.Items)
	}
	c.SetSessionPath(pathB)
	c.rebindInbox()
	snap := c.InboxSnapshot()
	if len(snap.Items) != 1 || snap.Items[0].ID != live {
		t.Fatalf("items after rebind sweep = %+v, want only the live row %s", snap.Items, live)
	}
	_ = residue
}

// A5 破坏即红（对偶）：停摆恢复 = 真实 Close() 触发的 close 形态钩子。把
// 统一钩子从 close 摘除（回到 matcher-only）后本用例必红：注入的行只带
// 投递戳、无 transcript 凭证，matcher 路摘不掉它。
func TestStallRecoveryCloseSweepsDeliveryResidue(t *testing.T) {
	dir := t.TempDir()
	session := writeStubSession(t, dir, "s.jsonl")

	c := New(Options{SessionPath: session, SessionDir: dir, Sink: event.Discard})
	if snap := c.InboxSnapshot(); len(snap.Items) != 0 {
		t.Fatalf("inbox should start empty, got %+v", snap.Items)
	}
	// 停摆现场：进程内越过 consume 边界的行（steer_consumed + consumed 戳），
	// 没有 transcript 凭证文本——只有按 id 的投递清扫能摘它。
	residue := seedDeliveryResidue(t, session, "stall abandoned by cancel", "k-stall")
	live := seedLiveQueue(t, session, "genuinely pending work", "k-stall-live")

	c.Close()

	st, err := sessioninbox.Open(session, sessioninbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	snap := st.Snapshot()
	for _, item := range snap.Items {
		if item.ID == residue {
			t.Fatalf("stall-recovery close must sweep the consumed residue by id, still present: %+v", item)
		}
	}
	found := false
	for _, item := range snap.Items {
		if item.ID == live {
			found = true
		}
	}
	if !found {
		t.Fatalf("live queued work must survive close, items = %+v", snap.Items)
	}
}

// A2 edit_resend 形态：同一钩子的注册 stage（edit_resend 触发点调用同一入口）。
func TestReconcileEditResendStageSweep(t *testing.T) {
	dir := t.TempDir()
	session := writeStubSession(t, dir, "s.jsonl")
	residue := seedDeliveryResidue(t, session, "consumed before the edit", "k-edit")

	c := New(Options{SessionPath: session, SessionDir: dir, Sink: event.Discard})
	if snap := c.InboxSnapshot(); len(snap.Items) != 0 {
		t.Fatalf("inbox should start empty, got %+v", snap.Items)
	}
	// 进程内制造停摆残留（open 已过，随后的清扫必须由 stage sweep 摘除）。
	seedDeliveryResidue(t, session, "stall during edit resend", "k-edit-stall")

	report := c.reconcileInboxStageSweep(reconcileStageEditResend)
	if len(report.deliverySettled) != 1 {
		t.Fatalf("edit_resend sweep settled = %+v, want the one stamped residue row", report.deliverySettled)
	}
	_ = residue
}

// A2 planned_restart 形态（840 经钩子）：准入可证的 park × 交付回执照旧销账，
// 未准入的 queued 行不动。
func TestPlannedRestartGuidanceSweepsViaHook(t *testing.T) {
	dir := t.TempDir()
	session := writeStubSession(t, dir, "s.jsonl")
	st, err := sessioninbox.Open(session, sessioninbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	parked, err := st.Enqueue(sessioninbox.EnqueueRequest{
		Envelope:    sessioninbox.PromptEnvelope{SubmitText: "guidance admitted before the restart"},
		Source:      "collab:sc_x",
		Idempotency: "k-840",
	})
	if err != nil {
		t.Fatal(err)
	}
	// SteerUnapplied 是 840 的目标 park 原因，也是 open 钩子 settled-drop 的
	// 豁免原因（589b：accept ≠ injection）——只有 planned 形态能摘它，恰好
	// 钉住 840 步经钩子仍然可达。（RestartOrphan+probe=true 的行在 open 钩子
	// 就被 settled-drop 清掉——同钩子全覆盖的另一证。）
	if err := st.SetState(parked.ItemID, sessioninbox.StateUncertain, sessioninbox.BlockReasonSteerUnapplied); err != nil {
		t.Fatal(err)
	}
	live, err := st.Enqueue(sessioninbox.EnqueueRequest{
		Envelope:    sessioninbox.PromptEnvelope{SubmitText: "never admitted"},
		Source:      "collab:sc_x",
		Idempotency: "k-840-live",
	})
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	c := New(Options{
		SessionPath: session,
		SessionDir:  dir,
		Sink:        event.Discard,
		InboxSettledProbe: func(meta sessioninbox.InboxItemMeta) bool {
			return meta.Source == "collab:sc_x"
		},
	})
	dropped := c.SettlePlannedRestartGuidance()
	if dropped != 1 {
		t.Fatalf("planned-restart settle = %d, want the one admission-proven park", dropped)
	}
	snap := c.InboxSnapshot()
	if len(snap.Items) != 1 || snap.Items[0].ID != live.ItemID {
		t.Fatalf("items after planned-restart sweep = %+v, want only the queued row", snap.Items)
	}
}

// 消费侧兼容（A3 的 control 面）：无探针宿主（matcher == nil）+ 无戳行 =
// 原始行为，无任何自动销账；带戳行仍按 id 清扫（不依赖 matcher）。
func TestReconcileWithoutProbeKeepsLegacyRowsSweepsStamped(t *testing.T) {
	dir := t.TempDir()
	session := writeStubSession(t, dir, "s.jsonl")
	st, err := sessioninbox.Open(session, sessioninbox.Limits{})
	if err != nil {
		t.Fatal(err)
	}
	legacyRec, err := st.Enqueue(sessioninbox.EnqueueRequest{Envelope: sessioninbox.PromptEnvelope{SubmitText: "legacy applied guidance"}, Idempotency: "k-legacy"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetState(legacyRec.ItemID, sessioninbox.StateUncertain, sessioninbox.BlockReasonRestartOrphan); err != nil {
		t.Fatal(err)
	}
	st.Close()
	stamped := seedDeliveryResidue(t, session, "stamped residue", "k-stamped")

	c := New(Options{SessionPath: session, SessionDir: dir, Sink: event.Discard})
	snap := c.InboxSnapshot()
	if len(snap.Items) != 1 || snap.Items[0].ID != legacyRec.ItemID {
		t.Fatalf("legacy row must stay without any probe/stamp, items = %+v", snap.Items)
	}
	_ = stamped
	// 带戳残留已被 open 钩子按 id 清扫（不依赖 matcher）——上面单行断言即证。
}
