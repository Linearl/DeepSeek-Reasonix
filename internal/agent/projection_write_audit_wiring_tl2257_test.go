package agent

// tl2257 写口对账断言——逐路径 wiring 红证 + 真实流注入。
//
// 每条写路径一个用例：真实流跑通后断言
//  1. probe 在该路径出口命中（wiring 证明：去掉该路径挂点 → 本用例红）；
//  2. 正常流零 ERROR 打点（验收矩阵「正常写路径」行）。
//
// 另含两条可注入路径（recall_ledger / receipt_blocked）的真实流「漏同步
// hash」注入用例：篡改活状态覆盖区 hash 后走真实写流，断言 ERROR 必打点且
// write_path 正确（验收矩阵「注入必打点」行）。其余 8 条写路径的 CAS/有效
// 门使失配态在结构上进不了落盘出口（见交付报告枚举表），注入只能在出口
// helper 层做——由 projection_write_audit_tl2257_test.go 的
// TestTL2257AuditFiresOnInjectedMissedSync 承载。

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// newAuditWiringFoldFixture：auditFoldFixture 的带探针版本——先跑真实
// CompactNow（fold_commit 出口在探针装上前先打一发，属既有写流），再装探针
// 返回命中读取器，让每条用例只观察自己的目标流。
func newAuditWiringFoldFixture(t *testing.T) (*Agent, []provider.Message, string, func() []auditProbeHit) {
	t.Helper()
	a, canonical, path := newAuditFoldFixture(t)
	hits, _ := installAuditProbe(t)
	return a, canonical, path, hits
}

// assertWiringHit 断言探针命中目标 label 且全程零 ERROR。
func assertWiringHit(t *testing.T, cap *auditCapture, hits func() []auditProbeHit, label string) {
	t.Helper()
	found := false
	for _, h := range hits() {
		if h.writePath == label {
			found = true
			if h.failReason != "" {
				t.Fatalf("normal %s flow must not fail reconciliation, got reason=%q", label, h.failReason)
			}
		}
	}
	if !found {
		t.Fatalf("probe did not observe write_path=%q — hook missing at that exit (破坏即红) or flow did not persist; hits=%+v", label, hits())
	}
	if got := cap.count(slog.LevelError, "tl2257"); got != 0 {
		t.Fatalf("normal %s flow logged %d ERROR audit records (正常写路径必须零打点)", label, got)
	}
}

// TestTL2257WiringFoldCommit：fold 落盘出口（真实 CompactNow）。
func TestTL2257WiringFoldCommit(t *testing.T) {
	cap := installAuditCapture(t)
	prov := &fakeProvider{reply: "wiring fold digest"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	a := New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "ws", ModelRef: "p/m",
	}, event.Discard)
	hits, _ := installAuditProbe(t)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	assertWiringHit(t, cap, hits, "fold_commit")
}

// TestTL2257WiringCurateCommit：curate 落盘出口（真实 CurateContext）。
func TestTL2257WiringCurateCommit(t *testing.T) {
	cap := installAuditCapture(t)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "old request"},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-1", Name: "read_file", Arguments: `{"path":"a"}`}}},
		{Role: provider.RoleTool, ToolCallID: "call-1", Name: "read_file", Content: strings.Repeat("large tool output ", 120)},
		{Role: provider.RoleUser, Content: "active request", CreatedAt: 99},
		{Role: provider.RoleAssistant, ToolCalls: []provider.ToolCall{{ID: "call-active", Name: "bash", Arguments: `{}`}}},
	}}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	a := New(&fakeProvider{reply: "unused"}, tool.NewRegistry(), sess, Options{SessionPath: path}, event.Discard)
	a.activeTurnCreatedAt.Store(99)
	rec1 := a.task.ledger.Record(evidence.Receipt{ToolCallID: "call-1", ToolName: "read_file", Success: true})
	hits, _ := installAuditProbe(t)
	got, err := a.CurateContext(context.Background(), tool.CurateRequest{Drop: []tool.CurateDrop{
		{ID: rec1.ID, Note: "file a listed 3 modules, all current"},
	}})
	if err != nil || got.Status != "ok" {
		t.Fatalf("CurateContext: err=%v result=%+v", err, got)
	}
	assertWiringHit(t, cap, hits, "curate_commit")
}

// TestTL2257WiringMaintenanceInstall：免费投影重写落盘出口（truncate 道）。
func TestTL2257WiringMaintenanceInstall(t *testing.T) {
	cap := installAuditCapture(t)
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("long assistant line ", 400)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more long line ", 400)},
	}}
	path := filepath.Join(t.TempDir(), "session.jsonl")
	a := New(&fakeProvider{reply: "unused"}, tool.NewRegistry(), sess, Options{SessionPath: path}, event.Discard)
	hits, _ := installAuditProbe(t)
	installed, err := a.truncateToProjectionLocked("test_trigger", 200)
	if err != nil {
		t.Fatalf("truncateToProjectionLocked: %v", err)
	}
	if !installed {
		t.Fatal("truncate installed nothing — flow did not reach the persist exit")
	}
	assertWiringHit(t, cap, hits, "maintenance_install")
}

// TestTL2257WiringRecallLedger：recall 预算回写出口（真实 RecallContext）。
func TestTL2257WiringRecallLedger(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, _, hits := newAuditWiringFoldFixture(t)
	res, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{1}})
	if err != nil {
		t.Fatalf("RecallContext: %v", err)
	}
	if res.Tokens <= 0 {
		t.Fatalf("recall spent nothing: %+v", res)
	}
	assertWiringHit(t, cap, hits, "recall_ledger")
}

// TestTL2257WiringReceiptBlocked：blocked 回执落盘出口（真实 record 流）。
func TestTL2257WiringReceiptBlocked(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, _, hits := newAuditWiringFoldFixture(t)
	a.recordContextMaintenanceBlocked("input-hash-x", "pressure", "summary", "injected blocked reason")
	assertWiringHit(t, cap, hits, "receipt_blocked")
}

// TestTL2257WiringLineageRebind：lineage 键重写重发布出口（真实 rebind 流）。
func TestTL2257WiringLineageRebind(t *testing.T) {
	cap := installAuditCapture(t)
	a, canonical, path, hits := newAuditWiringFoldFixture(t)
	st, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("load sidecar: ok=%v err=%v", ok, err)
	}
	st.PromptCacheKey = "old-workspace|legacy-branch|old-model"
	a.rebindProjectionLineage(st, canonical)
	assertWiringHit(t, cap, hits, "lineage_rebind")
}

// TestTL2257WiringLoadNormalize：load 侧 migrate/规范化重发布出口。盘上
// sidecar 的 lineage 键写成 legacy 形态（current+"|context-editing-native"），
// LoadProjectionSidecar 走键规范化道 → needsNormalization → persist。
func TestTL2257WiringLoadNormalize(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, path, hits := newAuditWiringFoldFixture(t)

	b, err := os.ReadFile(ContextStatePath(path))
	if err != nil {
		t.Fatalf("read sidecar: %v", err)
	}
	var disk map[string]any
	if err := json.Unmarshal(b, &disk); err != nil {
		t.Fatalf("decode sidecar: %v", err)
	}
	key, _ := disk["prompt_cache_key"].(string)
	if key == "" {
		t.Fatalf("sidecar has empty prompt_cache_key: %s", string(b))
	}
	disk["prompt_cache_key"] = key + "|context-editing-native"
	nb, err := json.Marshal(disk)
	if err != nil {
		t.Fatalf("encode sidecar: %v", err)
	}
	if err := os.WriteFile(ContextStatePath(path), nb, 0o644); err != nil {
		t.Fatalf("write sidecar: %v", err)
	}

	a.LoadProjectionSidecar(path)
	assertWiringHit(t, cap, hits, "load_normalize")
}

// TestTL2257WiringTakeoverRepublish：takeover 重写后重发布出口（活折叠有效形态）。
func TestTL2257WiringTakeoverRepublish(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, _, hits := newAuditWiringFoldFixture(t)
	a.onStaleDiskTakeoverCommitted()
	assertWiringHit(t, cap, hits, "takeover_republish")
}

// TestTL2257WiringCanonicalRecovery：canonical 摘要链重建重发布出口
// （sidecar 缺失分支 → tl2152 权威道真实流）。
func TestTL2257WiringCanonicalRecovery(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, path, hits := newAuditWiringFoldFixture(t)
	if err := os.Remove(ContextStatePath(path)); err != nil {
		t.Fatalf("remove sidecar: %v", err)
	}
	a.LoadProjectionSidecar(path)
	assertWiringHit(t, cap, hits, "canonical_recovery")
}

// TestTL2257WiringProjectionGraft：fork/recovery 继承（graft）落盘出口。
func TestTL2257WiringProjectionGraft(t *testing.T) {
	cap := installAuditCapture(t)
	_, canonical, path, hits := newAuditWiringFoldFixture(t)
	forkPath := filepath.Join(t.TempDir(), "fork.jsonl")
	inherited, err := copyValidContextProjection(path, forkPath, canonical)
	if err != nil {
		t.Fatalf("copyValidContextProjection: %v", err)
	}
	if !inherited {
		t.Fatal("graft did not inherit — flow did not reach the persist exit")
	}
	assertWiringHit(t, cap, hits, "projection_graft")
}

// --- 真实流「漏同步 hash」注入（可注入路径） ---

// tamperLiveCoveredHash 篡活状态覆盖区 hash（模拟某写路径改写 canonical 后
// 漏同步 sidecar hash 的中间态）。
func tamperLiveCoveredHash(t *testing.T, a *Agent) {
	t.Helper()
	a.sess.compactionMu.Lock()
	a.sess.compactionState.Projection.CoveredPrefixHash = "deadbeefdeadbeefdeadbeefdeadbeef"
	a.sess.compactionMu.Unlock()
}

// TestTL2257InjectRecallLedgerMissedSync：篡改后走真实 recall 写流，出口
// 断言必打点且 write_path=recall_ledger。
func TestTL2257InjectRecallLedgerMissedSync(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, _, _ := newAuditWiringFoldFixture(t)
	tamperLiveCoveredHash(t, a)
	res, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{1}})
	if err != nil {
		t.Fatalf("RecallContext: %v", err)
	}
	_ = res
	rec := cap.find(t, slog.LevelError, "tl2257")
	if rec.attrs["write_path"] != "recall_ledger" {
		t.Fatalf("write_path = %q, want recall_ledger", rec.attrs["write_path"])
	}
	if rec.attrs["fail_reason"] != projectionFailHashMismatch {
		t.Fatalf("fail_reason = %q", rec.attrs["fail_reason"])
	}
}

// TestTL2257InjectReceiptBlockedMissedSync：篡改后走真实 blocked 回执写流，
// 出口断言必打点且 write_path=receipt_blocked。
func TestTL2257InjectReceiptBlockedMissedSync(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, _, _ := newAuditWiringFoldFixture(t)
	tamperLiveCoveredHash(t, a)
	a.recordContextMaintenanceBlocked("input-hash-y", "pressure", "summary", "injected blocked reason")
	rec := cap.find(t, slog.LevelError, "tl2257")
	if rec.attrs["write_path"] != "receipt_blocked" {
		t.Fatalf("write_path = %q, want receipt_blocked", rec.attrs["write_path"])
	}
}

// TestTL2257InjectedFlowKeepsWritePathReturn：验收矩阵第三行的写路径侧——
// 注入态下写路径行为与返回值不受断言影响（recall 正常返回结果且预算落账）。
func TestTL2257InjectedFlowKeepsWritePathReturn(t *testing.T) {
	cap := installAuditCapture(t)
	a, _, _, _ := newAuditWiringFoldFixture(t)
	tamperLiveCoveredHash(t, a)
	res, err := a.RecallContext(context.Background(), tool.RecallRequest{Positions: []int{1}})
	if err != nil {
		t.Fatalf("recall write flow disturbed by audit: %v", err)
	}
	if res.Text == "" {
		t.Fatalf("recall result disturbed: %+v", res)
	}
	a.sess.compactionMu.Lock()
	spent := a.sess.compactionState.Recall.SpentTokens
	a.sess.compactionMu.Unlock()
	if spent <= 0 {
		t.Fatalf("recall ledger not updated: spent=%d", spent)
	}
	if got := cap.count(slog.LevelError, "tl2257"); got == 0 {
		t.Fatal("expected the injected mismatch to be observed")
	}
}
