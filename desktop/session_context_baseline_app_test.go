package main

import (
	"path/filepath"
	"testing"
	"time"

	"reasonix/internal/agent"
)

// tl2033 Go 面验收：hover 卡「上次实测上下文长度」读口。钉四件事——
// ① sidecar 有 context_baseline → 读口原样带回（promptTokens/sampledAt 时间戳）；
// ② 无 sidecar / 有 sidecar 无该字段 / 锚被清（字段为 nil）→ (nil, nil)，
//   「无实测」是正常态不是错误（前端据此显示「暂无实测数据」，不冒充 0）；
// ③ 读口纯读——写完读再读，meta 的其他字段（purpose 等）原样保留；
// ④ 空路径被拒绝（与 GetSessionPurpose 同纪律）。
//
// 破坏即红对偶：若读口开始做 24h 有效期门或 provider 匹配门（超窗判定的
// 消费语义），TestGetSessionContextBaselineAnswersStaleAnchor 会红——
// 展示面要的正是陈旧值+时间戳自明，两个消费者口径不得互相传染。

func newBaselineTestSession(t *testing.T) (*App, string) {
	t.Helper()
	isolateDesktopUserDirs(t)
	root := t.TempDir()
	if err := addProject(root, "Project"); err != nil {
		t.Fatal(err)
	}
	app := NewApp()
	sessionPath, err := createEmptySessionFile(desktopSessionDir(root), "collab")
	if err != nil {
		t.Fatal(err)
	}
	return app, sessionPath
}

func TestGetSessionContextBaselineAnswersPersistedAnchor(t *testing.T) {
	app, sessionPath := newBaselineTestSession(t)

	sampled := time.Date(2026, 12, 5, 3, 27, 0, 0, time.UTC)
	m, _, err := agent.LoadBranchMeta(sessionPath)
	if err != nil {
		t.Fatalf("LoadBranchMeta: %v", err)
	}
	m.Purpose = "职责不受读口影响"
	m.ContextBaseline = &agent.ContextBaselineMeta{
		ProviderName:     "deepseek",
		ModelRef:         "deepseek-chat",
		PromptTokens:     941000,
		CompletionTokens: 1200,
		CoveredChars:     3_700_000,
		ImageTokens:      800,
		SampledAt:        sampled,
	}
	if err := agent.SaveBranchMeta(sessionPath, m); err != nil {
		t.Fatalf("SaveBranchMeta: %v", err)
	}

	got, err := app.GetSessionContextBaseline(sessionPath)
	if err != nil {
		t.Fatalf("GetSessionContextBaseline: %v", err)
	}
	if got == nil {
		t.Fatal("GetSessionContextBaseline = nil, want the persisted anchor")
	}
	if got.PromptTokens != 941000 || got.CompletionTokens != 1200 || got.CoveredChars != 3_700_000 || got.ImageTokens != 800 {
		t.Fatalf("counts = %+v, want the persisted measurement", got)
	}
	if got.ProviderName != "deepseek" || got.ModelRef != "deepseek-chat" {
		t.Fatalf("destination = %s/%s, want deepseek/deepseek-chat", got.ProviderName, got.ModelRef)
	}
	if got.SampledAtMs != sampled.UnixMilli() {
		t.Fatalf("SampledAtMs = %d, want %d (测量时间戳必须原样带回)", got.SampledAtMs, sampled.UnixMilli())
	}

	// ③ 纯读：purpose 等其他字段不被读口扰动。
	if stored, ok, _ := agent.LoadBranchMeta(sessionPath); !ok || stored.Purpose != "职责不受读口影响" {
		t.Fatalf("read path mutated the sidecar: ok=%v purpose=%q", ok, stored.Purpose)
	}
}

func TestGetSessionContextBaselineAnswersNilWithoutMeasurement(t *testing.T) {
	app, sessionPath := newBaselineTestSession(t)

	// ②a 无 sidecar（新会话，一次网络调用都没发生过）。
	got, err := app.GetSessionContextBaseline(sessionPath)
	if err != nil {
		t.Fatalf("no sidecar: %v", err)
	}
	if got != nil {
		t.Fatalf("no sidecar: got %+v, want nil (不冒充实测)", got)
	}

	// ②b 有 sidecar（写个 purpose 造出来）但无 context_baseline 字段。
	m, _, err := agent.LoadBranchMeta(sessionPath)
	if err != nil {
		t.Fatalf("LoadBranchMeta: %v", err)
	}
	m.Purpose = "sidecar 存在但无实测"
	if err := agent.SaveBranchMeta(sessionPath, m); err != nil {
		t.Fatalf("SaveBranchMeta: %v", err)
	}
	got, err = app.GetSessionContextBaseline(sessionPath)
	if err != nil {
		t.Fatalf("sidecar without baseline: %v", err)
	}
	if got != nil {
		t.Fatalf("sidecar without baseline: got %+v, want nil", got)
	}
}

func TestGetSessionContextBaselineAnswersStaleAnchor(t *testing.T) {
	app, sessionPath := newBaselineTestSession(t)

	// 超窗判定的消费者对 >24h 的锚按过期丢弃；展示面不得跟这个门——
	// 用户要的正是「上一次实测值+测量时刻」。本用例钉住口径不互染。
	stale := time.Now().Add(-72 * time.Hour)
	m, _, err := agent.LoadBranchMeta(sessionPath)
	if err != nil {
		t.Fatalf("LoadBranchMeta: %v", err)
	}
	m.ContextBaseline = &agent.ContextBaselineMeta{
		ProviderName: "deepseek",
		PromptTokens: 500_000,
		CoveredChars: 2_000_000,
		SampledAt:    stale,
	}
	if err := agent.SaveBranchMeta(sessionPath, m); err != nil {
		t.Fatalf("SaveBranchMeta: %v", err)
	}
	got, err := app.GetSessionContextBaseline(sessionPath)
	if err != nil {
		t.Fatalf("stale anchor: %v", err)
	}
	if got == nil || got.PromptTokens != 500_000 || got.SampledAtMs != stale.UnixMilli() {
		t.Fatalf("stale anchor: got %+v, want the stale measurement with its own timestamp (展示面无有效期门)", got)
	}
}

func TestGetSessionContextBaselineRejectsBlankPath(t *testing.T) {
	app := NewApp()
	if _, err := app.GetSessionContextBaseline("   "); err == nil {
		t.Fatal("blank path must be rejected")
	}
	if _, err := app.GetSessionContextBaseline(filepath.Join(t.TempDir(), "missing.jsonl")); err != nil {
		t.Fatalf("a missing session file is a no-measurement state, not an error: %v", err)
	}
}
