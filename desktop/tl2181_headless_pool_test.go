package main

// tl2181（根因 a 定谳）：headless 冷缓存压缩腿原先走裸 boot.Build——不接
// 363A 装配复用池。20261211 22:08-22:15 desktop.log 实证：一次 tick 对全部
// 合格会话逐个全额冷建（`boot: assembly reuse prompt=false memory=false
// shell=false`、无 `runtime assembly hit/stored` 行），8 分钟 121 轮——
// 任务书「切 tab 25 秒 5 轮完整 boot + 装配复用全 miss」的读数即此风暴。
//
// 修复后 headlessCompactWithTrigger 必须：①构建前 acquire（池冷时退化为
// 原同形构建）；②构建后 store（后续同 root 构建——含 tab 懒构建与下一轮
// headless pass——转 hit）。本测试用 sentinel skill 当命中探针（复用 build
// 的返回 assembly 与池内对象同源，model_switch_reuse_test.go 同法）。

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/boot"
	"reasonix/internal/event"
	"reasonix/internal/skill"
)

func TestTL2181HeadlessCompactJoinsAssemblyPool(t *testing.T) {
	rebuildFallbackTestConfig(t)
	t.Cleanup(DropRuntimeAssemblyPools)
	DropRuntimeAssemblyPools()

	app := NewApp()
	app.ctx = context.Background()

	root := t.TempDir()
	sessionDir := filepath.Join(root, "sessions")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}
	sessionPath := filepath.Join(sessionDir, "tl2181-headless.jsonl")

	assemblyKey := runtimeAssemblyKeyForTab(root)
	sentinel := &boot.ReusedAssembly{
		Skills:                  []skill.Skill{{Name: "tl2181-headless-sentinel"}},
		ImplicitSkillInvocation: true,
	}
	runtimeAssemblies.mu.Lock()
	runtimeAssemblies.entries[assemblyKey] = sentinel
	runtimeAssemblies.mu.Unlock()

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	// 空会话的 CompactForTrigger 本身返回什么不重要（空转录多半
	// ErrNoFoldableRegion/无会话错）——本测试钉的是构建链的池行为：
	// hit 探针 + store 回填。compact 错误如实忽略。
	_ = app.headlessCompactWithTrigger(sessionPath, root, event.Discard, agent.CompactionTriggerColdCache)

	logs := logBuf.String()
	if !strings.Contains(logs, "desktop: runtime assembly hit") {
		t.Fatalf("headless 构建必须命中池（sentinel 已预置同键条目），日志缺 hit 行：\n%s", logs)
	}
	if !strings.Contains(logs, "desktop: runtime assembly stored") {
		t.Fatalf("headless 构建完成后必须回存池，日志缺 stored 行：\n%s", logs)
	}

	// 回存的条目必须是本轮构建自己的 assembly（skills 与池内 sentinel 同源
	// 即证明复用链真的走过），而不是 sentinel 原样——原样=构建没跑。
	runtimeAssemblies.mu.Lock()
	stored := runtimeAssemblies.entries[assemblyKey]
	runtimeAssemblies.mu.Unlock()
	if stored == nil {
		t.Fatal("headless 构建未回存池：下一轮同 root 构建（tab 懒构建/下一 pass）将继续全额冷建")
	}
	if len(stored.Skills) == 0 || stored.Skills[0].Name != "tl2181-headless-sentinel" {
		t.Fatalf("stored assembly skills = %+v, want sentinel 同源——复用链未消费池条目（acquire 键或 reuse plan 断裂）", stored.Skills)
	}
}

// TestTL2181HeadlessCompactSecondRoundHitsPool：第二轮 pass 必须直接命中
// 第一轮回存的条目——风暴形态（同 root 会话逐个全额冷建）在池接入后必须
// 收敛为逐 pass 复用。
func TestTL2181HeadlessCompactSecondRoundHitsPool(t *testing.T) {
	rebuildFallbackTestConfig(t)
	t.Cleanup(DropRuntimeAssemblyPools)
	DropRuntimeAssemblyPools()

	app := NewApp()
	app.ctx = context.Background()

	root := t.TempDir()
	sessionDir := filepath.Join(root, "sessions")
	if err := os.MkdirAll(sessionDir, 0o755); err != nil {
		t.Fatalf("mkdir session dir: %v", err)
	}
	sessionPath := filepath.Join(sessionDir, "tl2181-headless-2.jsonl")

	var logBuf bytes.Buffer
	prevLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, nil)))
	t.Cleanup(func() { slog.SetDefault(prevLogger) })

	// 第一轮：池冷（acquire nil，行为与原 boot.Build 同形），完成后 store。
	_ = app.headlessCompactWithTrigger(sessionPath, root, event.Discard, agent.CompactionTriggerColdCache)
	logBuf.Reset()

	// 第二轮：池热——必须出现 hit 行。
	_ = app.headlessCompactWithTrigger(sessionPath, root, event.Discard, agent.CompactionTriggerColdCache)

	logs := logBuf.String()
	if !strings.Contains(logs, "desktop: runtime assembly hit") {
		t.Fatalf("第二轮 headless 构建必须命中第一轮回存的条目，日志缺 hit 行：\n%s", logs)
	}
	runtimeAssemblies.mu.Lock()
	stored := runtimeAssemblies.entries[runtimeAssemblyKeyForTab(root)]
	runtimeAssemblies.mu.Unlock()
	if stored == nil {
		t.Fatal("第二轮构建未回存池")
	}
}
