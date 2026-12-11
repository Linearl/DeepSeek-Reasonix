package agent

import (
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2168 验收矩阵（验收标准 1/2 对应件；事故=20261211 调研员1 会话 repair-on-load
// 误伤活回合，pre=109→post=111 正对 2 个在途工具）：
//
//	#     验收项                                                                                        钉
//	T1    活回合在途（in-flight marker 在手）load 不得捏占位、不得转 repairPending——破坏即红：           TestTL2168InFlightLoadSkipsPlaceholderFabrication
//	      拆掉 marker 判定（revert session_load.go tl2168 分支）即红
//	T2    在途回合真 result 回来经追加写落盘 → 再 load 零 repair 收敛（不收敛形态根除）：                TestTL2168RealResultAppendsConverge
//	T3    真崩溃残留（无 marker）占位防丢行为保持（旧功能不回退，验收 2）：                              TestTL2168CrashResidueStillFabricates
//	T4    恢复×修复组合（总纲⑤一等公民）：recovery 清 marker 后下一 load 照旧修复收敛：                 TestTL2168AfterMarkerClearNextLoadRepairs
//
// 判定口径：载入时刻 marker 尚在 = 有写者声明回合在途，载入视图不与其抢转录；
// 超龄悬挂 marker 的终止/清理由 tl1500 刀③ recovery 负责（本件只读 marker 状态，
// 不改生命周期），清掉后 T4 钉住修复语义恢复。

// tl2168IncidentFile writes the incident damage shape: the live turn's last
// assistant message carries two in-flight tool calls with no results yet
// (the desktop.log.2 00:34:50 pre=109→post=111 form, reduced to the same
// structure). NormalizeSession would fabricate one placeholder result per
// unanswered call (+2 messages, the exact misfire under test).
func tl2168IncidentFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "s.jsonl")
	msgs := []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: "", ToolCalls: []provider.ToolCall{
			{ID: "call1", Name: "use_capability", Arguments: "{}"},
			{ID: "call2", Name: "use_capability", Arguments: "{}"},
		}},
	}
	if err := writeSessionMessages(path, msgs); err != nil {
		t.Fatal(err)
	}
	return path
}

func countTL2168Defers(log string) int {
	return strings.Count(log, "load-time repair deferred to in-flight turn")
}

// mustTL2168Marker reads the marker back the way recovery does, so the CAS
// clears below exercise the real compare-and-clear path instead of the legacy
// unconditional one.
func mustTL2168Marker(t *testing.T, path string) InFlightTurnMeta {
	t.Helper()
	meta, ok, err := LoadBranchMeta(path)
	if err != nil || !ok || meta.InFlightTurn == nil {
		t.Fatalf("fixture broken: no in-flight marker on file (err=%v ok=%v)", err, ok)
	}
	return *meta.InFlightTurn
}

func TestTL2168InFlightLoadSkipsPlaceholderFabrication(t *testing.T) {
	path := tl2168IncidentFile(t)
	// The live turn declared itself: a marker is on file while the two tool
	// calls above are in flight (call recorded, result not yet returned).
	if _, err := BeginSessionInFlightTurn(path, 2, false); err != nil {
		t.Fatal(err)
	}
	buf, restore := tl1651TestCapture(t, slog.LevelInfo)
	defer restore()

	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(sess.Messages); got != 3 {
		t.Fatalf("in-flight turn load fabricated placeholders: got %d messages, want the 3 on-disk ones (tl2168 acceptance 1)\nlog:\n%s", got, buf.String())
	}
	if sess.normalizedDirty {
		t.Fatal("in-flight turn load must not flag normalizedDirty: repairPending would force the full rewrite that wedged the live turn (tl2168 acceptance 1)")
	}
	if sess.rawMessages != nil {
		t.Fatal("skipped repair must keep rawMessages nil: repaired and raw views are identical here")
	}
	if got := countTL2168Defers(buf.String()); got != 1 {
		t.Fatalf("the deferred repair must be visible exactly once per load (silent recovery paths are forbidden), got %d:\n%s", got, buf.String())
	}
	if got := countRepairLines(buf.String()); got != 0 {
		t.Fatalf("a deferred repair is not an applied repair: no 'repaired on load' line expected, got %d:\n%s", got, buf.String())
	}
}

func TestTL2168RealResultAppendsConverge(t *testing.T) {
	path := tl2168IncidentFile(t)
	if _, err := BeginSessionInFlightTurn(path, 2, false); err != nil {
		t.Fatal(err)
	}
	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if sess.normalizedDirty {
		t.Fatal("fixture broken: in-flight load must skip repair before the append below means anything")
	}
	// The real results come back and the live writer appends them; the saved
	// transcript becomes well-formed, so the next load needs no repair at all —
	// the non-convergence loop (placeholder vs real result) never starts.
	sess.Messages = append(sess.Messages,
		provider.Message{Role: provider.RoleTool, ToolCallID: "call1", Name: "use_capability", Content: "real result 1"},
		provider.Message{Role: provider.RoleTool, ToolCallID: "call2", Name: "use_capability", Content: "real result 2"},
	)
	if err := sess.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}
	if _, err := ClearSessionInFlightTurnIfMatch(path, mustTL2168Marker(t, path)); err != nil {
		t.Fatal(err)
	}
	sess2, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if sess2.normalizedDirty {
		t.Fatal("well-formed transcript with real results must load clean (tl2168 convergence)")
	}
	if got := len(sess2.Messages); got != 5 {
		t.Fatalf("appended real results must survive round trip, got %d messages, want 5", got)
	}
}

func TestTL2168CrashResidueStillFabricates(t *testing.T) {
	// Same damage, no marker: the process died before declaring anything, so
	// the crash-residue anti-loss placeholder behavior must stay exactly as it
	// was (tl2168 acceptance 2 — old behavior must not regress).
	path := tl2168IncidentFile(t)
	buf, restore := tl1651TestCapture(t, slog.LevelInfo)
	defer restore()

	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(sess.Messages); got != 5 {
		t.Fatalf("crash residue must still get one placeholder per unanswered call, got %d messages, want 5", got)
	}
	if !sess.normalizedDirty {
		t.Fatal("crash residue repair must keep flagging normalizedDirty so the next save persists the placeholders")
	}
	if got := countRepairLines(buf.String()); got != 1 {
		t.Fatalf("crash-residue repair must log as before, got %d repair lines:\n%s", got, buf.String())
	}
	if got := countTL2168Defers(buf.String()); got != 0 {
		t.Fatalf("no marker means no deferral, got %d defer lines:\n%s", got, buf.String())
	}
}

func TestTL2168AfterMarkerClearNextLoadRepairs(t *testing.T) {
	// Recovery × repair combination: while the marker stands the load defers,
	// and once recovery (here: the stale-marker terminate path) clears it, the
	// very next load resumes the crash-residue repair and converges.
	path := tl2168IncidentFile(t)
	if _, err := BeginSessionInFlightTurn(path, 2, false); err != nil {
		t.Fatal(err)
	}
	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if sess.normalizedDirty {
		t.Fatal("fixture broken: marker-in-hand load must defer repair")
	}
	// Recovery clears the dangling marker (CAS by ID, as recoverInterruptedTurn
	// does on every terminate/strip/preserve path).
	if _, err := ClearSessionInFlightTurnIfMatch(path, mustTL2168Marker(t, path)); err != nil {
		t.Fatal(err)
	}
	sess2, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sess2.normalizedDirty {
		t.Fatal("after the marker clears, the residue is a genuine crash leftover: the next load must repair it again (tl2168 acceptance 2)")
	}
	if got := len(sess2.Messages); got != 5 {
		t.Fatalf("post-clear load must fabricate the placeholders again, got %d messages, want 5", got)
	}
}
