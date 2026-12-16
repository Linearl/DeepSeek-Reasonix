package agent

// tl2257 写口对账断言——helper 级用例（打点形态/静默/降级三态）。
// 逐路径 wiring 红证见 projection_write_audit_wiring_tl2257_test.go。

import (
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// auditCapture 是 slog.Default 的记录捕获器。
type auditCapture struct {
	mu      sync.Mutex
	records []auditRecord
}

type auditRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

func (c *auditCapture) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (c *auditCapture) WithAttrs(attrs []slog.Attr) slog.Handler { return c }

func (c *auditCapture) WithGroup(name string) slog.Handler { return c }

func (c *auditCapture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := auditRecord{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	c.records = append(c.records, rec)
	return nil
}

func (c *auditCapture) snapshot() []auditRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]auditRecord(nil), c.records...)
}

func (c *auditCapture) count(level slog.Level, msgPart string) int {
	n := 0
	for _, r := range c.snapshot() {
		if r.level == level && strings.Contains(r.msg, msgPart) {
			n++
		}
	}
	return n
}

// find 返回第一条 level+msgPart 匹配的记录；没有则 fatal。
func (c *auditCapture) find(t *testing.T, level slog.Level, msgPart string) auditRecord {
	t.Helper()
	for _, r := range c.snapshot() {
		if r.level == level && strings.Contains(r.msg, msgPart) {
			return r
		}
	}
	t.Fatalf("no %v record containing %q; records=%+v", level, msgPart, c.snapshot())
	return auditRecord{}
}

// installAuditCapture 换装捕获 handler，返回还原函数（t.Cleanup 挂靠）。
func installAuditCapture(t *testing.T) *auditCapture {
	t.Helper()
	cap := &auditCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(cap))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return cap
}

// installAuditProbe 注入写口探针，返回 (记录切片访问器, 还原函数)。
func installAuditProbe(t *testing.T) (func() []auditProbeHit, func()) {
	t.Helper()
	var mu sync.Mutex
	var hits []auditProbeHit
	prev := projectionWriteAuditProbe
	projectionWriteAuditProbe = func(writePath, failReason string) {
		mu.Lock()
		defer mu.Unlock()
		hits = append(hits, auditProbeHit{writePath: writePath, failReason: failReason})
	}
	restore := func() { projectionWriteAuditProbe = prev }
	t.Cleanup(restore)
	return func() []auditProbeHit {
		mu.Lock()
		defer mu.Unlock()
		return append([]auditProbeHit(nil), hits...)
	}, restore
}

type auditProbeHit struct {
	writePath  string
	failReason string
}

// newAuditFoldFixture 走一次真实 CompactNow，得到「已折叠」的 agent + 副本
// canonical，供注入与静默断言共用。
func newAuditFoldFixture(t *testing.T) (a *Agent, canonical []provider.Message, path string) {
	t.Helper()
	prov := &fakeProvider{reply: "audit fixture digest"}
	sess := &Session{Messages: []provider.Message{
		{Role: provider.RoleSystem, Content: "sys"},
		{Role: provider.RoleUser, Content: "task"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("work line\n", 800)},
		{Role: provider.RoleUser, Content: "continue"},
		{Role: provider.RoleAssistant, Content: strings.Repeat("more work\n", 800)},
		{Role: provider.RoleUser, Content: "tail"},
		{Role: provider.RoleAssistant, Content: "ok"},
	}}
	path = filepath.Join(t.TempDir(), "session.jsonl")
	a = New(prov, tool.NewRegistry(), sess, Options{
		ContextWindow: 20_000, CompactRatio: 0.5, RecentKeep: 2,
		SessionPath: path, WorkspaceID: "ws", ModelRef: "p/m",
	}, event.Discard)
	if err := a.CompactNow(context.Background(), ""); err != nil {
		t.Fatalf("CompactNow: %v", err)
	}
	a.sess.compactionMu.Lock()
	st := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	if len(st.Projection.Messages) == 0 {
		t.Fatal("fixture produced no fold body")
	}
	canonical, _ = sess.snapshotMessagesVersion()
	return a, canonical, path
}

// TestTL2257AuditFiresOnInjectedMissedSync：注入「漏同步 hash」——sidecar
// 封存的折叠体对应的 canonical 在覆盖区内被改写（恰为 repair/diet 漏同步的
// 形态）——断言 ERROR 必打点且字段齐全（写路径名+会话+lineage+诊断证据）。
func TestTL2257AuditFiresOnInjectedMissedSync(t *testing.T) {
	cap := installAuditCapture(t)
	_, canonical, path := newAuditFoldFixture(t)

	// 复刻写口形态：折叠体封存在 canonical 之上；注入=覆盖区内一条用户消息
	// 被改写（相当于某写路径改写 canonical 后漏同步 hash）。
	poisoned := append([]provider.Message(nil), canonical...)
	poisoned[1] = provider.Message{Role: provider.RoleUser, Content: "tampered below covered"}

	st, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("load sidecar: ok=%v err=%v", ok, err)
	}
	auditProjectionWriteExit(path, "injected_test_path", st, poisoned)

	if got := cap.count(slog.LevelError, "tl2257"); got != 1 {
		t.Fatalf("ERROR audit records = %d, want 1; records=%+v", got, cap.snapshot())
	}
	rec := cap.find(t, slog.LevelError, "tl2257")
	for _, key := range []string{
		"write_path", "session", "transcript", "fail_reason",
		"prompt_cache_key", "generation", "transcript_version", "projection_version", "covered_count",
		"stored_prefix_hash", "current_prefix_hash",
		"evidence_source", "diff_pipeline_index", "diff_canonical_index",
		"diff_role", "diff_origin", "stored_msg_hash", "current_msg_hash",
	} {
		if _, ok := rec.attrs[key]; !ok {
			t.Fatalf("audit record missing %q; attrs=%v", key, rec.attrs)
		}
	}
	if rec.attrs["write_path"] != "injected_test_path" {
		t.Fatalf("write_path = %q", rec.attrs["write_path"])
	}
	if rec.attrs["fail_reason"] != projectionFailHashMismatch {
		t.Fatalf("fail_reason = %q, want %q", rec.attrs["fail_reason"], projectionFailHashMismatch)
	}
	if rec.attrs["evidence_source"] != "persisted_hashes" {
		t.Fatalf("evidence_source = %q, want persisted_hashes", rec.attrs["evidence_source"])
	}
	if rec.attrs["diff_pipeline_index"] == "-1" {
		t.Fatalf("diff_pipeline_index = -1, want a located slot; attrs=%v", rec.attrs)
	}
}

// TestTL2257AuditSilentOnValidAndSkips：验收矩阵「正常写路径零打点」+
// 三类跳过（空折叠体/空 canonical/空路径）都不打点。
func TestTL2257AuditSilentOnValidAndSkips(t *testing.T) {
	cap := installAuditCapture(t)
	a, canonical, path := newAuditFoldFixture(t)
	st, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("load sidecar: ok=%v err=%v", ok, err)
	}

	// 正常态（刚落盘的 sidecar × 落盘时点的 canonical）零打点。
	auditProjectionWriteExit(path, "valid_test_path", st, canonical)
	// 空折叠体：无折叠物可对账，跳过。
	auditProjectionWriteExit(path, "empty_body", CompactionState{SchemaVersion: compactionStateSchemaCurrent}, canonical)
	// 空 canonical：无可校验对象，跳过。
	auditProjectionWriteExit(path, "empty_msgs", st, nil)
	// 空路径：persist 同口径早退（未落盘），无可对账，跳过。
	auditProjectionWriteExit("", "empty_path", st, canonical)

	if got := cap.count(slog.LevelError, "tl2257"); got != 0 {
		t.Fatalf("valid/skip paths must not log, got %d ERROR records: %+v", got, cap.snapshot())
	}
	if got := cap.count(slog.LevelWarn, "tl2257"); got != 0 {
		t.Fatalf("valid/skip paths must not warn, got %d WARN records", got)
	}
	_ = a
}

// TestTL2257AuditDegradedOnProbePanic：验收矩阵「断言自身出错 → 降级为
// 打点，不影响写路径」。探针（断言链路上最易出错的外挂观测点）panic 被
// recover 收容为 WARN，函数正常返回；写路径结果不受任何影响。
func TestTL2257AuditDegradedOnProbePanic(t *testing.T) {
	cap := installAuditCapture(t)
	_, canonical, path := newAuditFoldFixture(t)
	st, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("load sidecar: ok=%v err=%v", ok, err)
	}
	prev := projectionWriteAuditProbe
	projectionWriteAuditProbe = func(string, string) { panic("injected probe fault") }
	t.Cleanup(func() { projectionWriteAuditProbe = prev })

	var returned bool
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("audit must contain probe panics, leaked: %v", r)
			}
		}()
		auditProjectionWriteExit(path, "degraded_test_path", st, canonical)
		returned = true
	}()
	if !returned {
		t.Fatal("audit did not return normally after probe panic")
	}
	if got := cap.count(slog.LevelWarn, "audit degraded"); got != 1 {
		t.Fatalf("degraded WARN records = %d, want 1; records=%+v", got, cap.snapshot())
	}
	rec := cap.find(t, slog.LevelWarn, "audit degraded")
	if rec.attrs["write_path"] != "degraded_test_path" {
		t.Fatalf("degraded record write_path = %q", rec.attrs["write_path"])
	}
}

// TestTL2257AuditProbeFiresOnEveryExit：探针在通过/失败两态都回调（wiring
// 红证的信号源），失败态同时保留 ERROR。
func TestTL2257AuditProbeFiresOnEveryExit(t *testing.T) {
	cap := installAuditCapture(t)
	_, canonical, path := newAuditFoldFixture(t)
	st, ok, err := LoadCompactionState(path)
	if err != nil || !ok {
		t.Fatalf("load sidecar: ok=%v err=%v", ok, err)
	}
	hits, restore := installAuditProbe(t)
	defer restore()

	auditProjectionWriteExit(path, "probe_valid", st, canonical)
	poisoned := append([]provider.Message(nil), canonical...)
	poisoned[1] = provider.Message{Role: provider.RoleUser, Content: "tampered below covered"}
	auditProjectionWriteExit(path, "probe_fail", st, poisoned)

	seen := map[string]string{}
	for _, h := range hits() {
		seen[h.writePath] = h.failReason
	}
	if r, ok := seen["probe_valid"]; !ok || r != "" {
		t.Fatalf("probe valid hit = (%q, %q), want reason empty", "probe_valid", r)
	}
	if r, ok := seen["probe_fail"]; !ok || r != projectionFailHashMismatch {
		t.Fatalf("probe fail hit = (%q, %q)", "probe_fail", r)
	}
	if got := cap.count(slog.LevelError, "tl2257"); got != 1 {
		t.Fatalf("ERROR records = %d, want 1", got)
	}
}
