package agent

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
)

// tl2168 验收矩阵（验收标准 1/2 对应件；事故=20261211 调研员1 会话 repair-on-load
// 误伤活回合，pre=109→post=111 正对 2 个在途工具）：
//
//	#     验收项                                                                                          钉
//	T1    活回合在途（marker 在手）load：占位保留在视图（并发读者契约，control 包同名钉）+ 降级 view-only：    TestTL2168InFlightLoadKeepsViewOnlyPlaceholders
//	      dirty/rawMessages 照记（保存侧 raw-fallback 依赖）+ normalizedViewOnly=true + 专打点在场
//	T2    在途视图 unchanged 快照必须 no-op（毒根=把占位写上盘的 mode=1 重写；拆 repairPending 豁免即红）：   TestTL2168UnchangedViewOnlySaveIsNoOp
//	T3    真实 result 以 raw 形态追加 → raw-fallback 超脱视图 → 盘上只有真 result 零占位：                    TestTL2168RealResultsAppendSupersedeView
//	T4    真崩溃残留（无 marker）照旧持久化修复（拆降级判定、把残留也降级即红）：                             TestTL2168CrashResidueStillPersistsRepair
//	T5    恢复×修复组合（总纲⑤一等公民）：recovery 清 marker 后下一 load 恢复为持久化修复并收敛：            TestTL2168AfterMarkerClearRepairPersistsAgain
//
// 判定口径：载入时刻 marker 尚在 = 有写者声明回合在途，占位只服务读者视图；
// 超龄悬挂 marker 的终止/清理由 tl1500 刀③ recovery 负责（本件只读 marker
// 状态，不改生命周期），清掉后 T5 钉住持久化修复语义恢复。

// tl2168IncidentFile writes the incident damage shape: the live turn's last
// assistant message carries two in-flight tool calls with no results yet
// (the desktop.log.2 00:34:50 pre=109→post=111 form, reduced to the same
// structure). NormalizeSession fabricates one placeholder result per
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

func countTL2168ViewOnly(log string) int {
	return strings.Count(log, "load-time repair kept view-only")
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

// tl2168TranscriptFiles lists the on-disk transcript files (event log and
// checkpoint) whose bytes a full rewrite would change; a no-op save must leave
// every one of them untouched.
func tl2168TranscriptFiles(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int64{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = info.Size()
	}
	if len(out) == 0 {
		t.Fatal("fixture broken: no transcript files on disk")
	}
	return out
}

func TestTL2168InFlightLoadKeepsViewOnlyPlaceholders(t *testing.T) {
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
	if got := len(sess.Messages); got != 5 {
		t.Fatalf("in-flight load must keep the placeholder view for concurrent readers (control contract), got %d messages, want 5\nlog:\n%s", got, buf.String())
	}
	for _, m := range sess.Messages {
		if m.Role == provider.RoleTool && provider.ToolResultRunState(m) != provider.ToolRunUnknown {
			t.Fatalf("fabricated placeholder must read as unknown-state for the reader, got %q", provider.ToolResultRunState(m))
		}
	}
	if !sess.normalizedDirty {
		t.Fatal("view≠disk bookkeeping must stay on: rawMessages feeds the save-path raw fallback")
	}
	if !sess.normalizedViewOnly {
		t.Fatal("in-flight load repair must be classified view-only: repairPending would force the full rewrite that wedged the live turn (tl2168 acceptance 1)")
	}
	if len(sess.rawMessages) != 3 {
		t.Fatalf("rawMessages must preserve the on-disk transcript for the save fallback, got %d entries, want 3", len(sess.rawMessages))
	}
	if got := countTL2168ViewOnly(buf.String()); got != 1 {
		t.Fatalf("the view-only classification must be visible exactly once per load (silent recovery paths are forbidden), got %d:\n%s", got, buf.String())
	}
	if got := countRepairLines(buf.String()); got != 0 {
		t.Fatalf("a view-only repair is not a persist-worthy repair: no 'repaired on load' line and no breaker feed expected, got %d:\n%s", got, buf.String())
	}
}

func TestTL2168UnchangedViewOnlySaveIsNoOp(t *testing.T) {
	path := tl2168IncidentFile(t)
	if _, err := BeginSessionInFlightTurn(path, 2, false); err != nil {
		t.Fatal(err)
	}
	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sess.normalizedViewOnly {
		t.Fatal("fixture broken: in-flight load must classify view-only before the save below means anything")
	}
	before := tl2168TranscriptFiles(t, filepath.Dir(path))
	// The incident's poison: the loaded view's own save (autosave, tab switch)
	// treated the fabricated view as persist-worthy and rewrote the file,
	// landing the placeholders over the live writer's appends (mode=1 storm).
	// An unchanged snapshot of a view-only load must be a no-op.
	if err := sess.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}
	after := tl2168TranscriptFiles(t, filepath.Dir(path))
	if len(before) != len(after) {
		t.Fatalf("transcript file set changed across a view-only no-op save: before=%v after=%v", before, after)
	}
	for name, size := range before {
		if after[name] != size {
			t.Fatalf("file %s changed across a view-only no-op save (before=%d after=%d): the fabricated view persisted — repairPending came back (tl2168 acceptance 1)", name, size, after[name])
		}
	}
	// The disk still holds the raw in-flight shape; a fresh load re-derives the
	// same view-only classification.
	sess2, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sess2.normalizedViewOnly {
		t.Fatal("re-loaded view must classify view-only again while the marker stands")
	}
	if got := len(sess2.Messages); got != 5 {
		t.Fatalf("re-loaded view must carry the placeholders again, got %d messages, want 5", got)
	}
}

func TestTL2168RealResultsAppendSupersedeView(t *testing.T) {
	path := tl2168IncidentFile(t)
	if _, err := BeginSessionInFlightTurn(path, 2, false); err != nil {
		t.Fatal(err)
	}
	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sess.normalizedViewOnly {
		t.Fatal("fixture broken: in-flight load must classify view-only")
	}
	// The real results come back and the live writer's snapshot carries the raw
	// prefix plus the real answers (no placeholders — the turn machinery never
	// fabricated them in the live view). The save must supersede the fabricated
	// view via rawMessages and land exactly the real results by append.
	sess.Messages = append(append([]provider.Message(nil), sess.rawMessages...),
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
	if got := len(sess2.Messages); got != 5 {
		t.Fatalf("real results must land without the fabricated placeholders, got %d messages, want 5", got)
	}
	if sess2.Messages[3].Content != "real result 1" || sess2.Messages[4].Content != "real result 2" {
		t.Fatalf("appended real results must be the only tool answers on disk, got %q / %q", sess2.Messages[3].Content, sess2.Messages[4].Content)
	}
	if sess2.normalizedDirty || sess2.normalizedViewOnly {
		t.Fatal("well-formed transcript with real results must load clean (tl2168 convergence)")
	}
}

func TestTL2168CrashResidueStillPersistsRepair(t *testing.T) {
	// Same damage, no marker: the process died before declaring anything, so
	// the crash-residue placeholder behavior must stay exactly as it was
	// (tl2168 acceptance 2 — old behavior must not regress): the repair keeps
	// driving persistence so the next save lands the placeholders.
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
	if !sess.normalizedDirty || sess.normalizedViewOnly {
		t.Fatal("crash residue repair must stay persist-worthy (dirty, NOT view-only) so the next save lands the placeholders")
	}
	if got := countRepairLines(buf.String()); got != 1 {
		t.Fatalf("crash-residue repair must log as before, got %d repair lines:\n%s", got, buf.String())
	}
	if got := countTL2168ViewOnly(buf.String()); got != 0 {
		t.Fatalf("no marker means no view-only classification, got %d lines:\n%s", got, buf.String())
	}
	if err := sess.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}
	sess2, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if sess2.normalizedDirty {
		t.Fatal("crash-residue repair did not converge: the saved transcript still needs repair on the next load")
	}
}

func TestTL2168AfterMarkerClearRepairPersistsAgain(t *testing.T) {
	// Recovery × repair combination: while the marker stands the repair is
	// view-only, and once recovery (here: the stale-marker terminate path)
	// clears it, the very next load classifies the residue as a genuine crash
	// leftover whose repair persists and converges.
	path := tl2168IncidentFile(t)
	if _, err := BeginSessionInFlightTurn(path, 2, false); err != nil {
		t.Fatal(err)
	}
	sess, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if !sess.normalizedViewOnly {
		t.Fatal("fixture broken: marker-in-hand load must classify view-only")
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
	if !sess2.normalizedDirty || sess2.normalizedViewOnly {
		t.Fatal("after the marker clears, the residue is a genuine crash leftover: the repair must be persist-worthy again (tl2168 acceptance 2)")
	}
	if got := len(sess2.Messages); got != 5 {
		t.Fatalf("post-clear load must fabricate the placeholders again, got %d messages, want 5", got)
	}
	if err := sess2.SaveSnapshot(path); err != nil {
		t.Fatal(err)
	}
	sess3, err := LoadSession(path)
	if err != nil {
		t.Fatal(err)
	}
	if sess3.normalizedDirty {
		t.Fatal("post-clear repair must converge once persisted")
	}
}
