package control

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2127 面二：正常保存路径承接——deliberate 解绑后的保存周期必须真 no-op。
//
// 现场（20261209）：desktop 关 tab/驱逐/删除序列以 SetSessionPath("") 解绑
// 持久化（三处调用点注释原文「future snapshots become no-ops」），但快照边
// 界把「有内容+无路径」一律按拒绝处理：WARN+一次性 unsaved-dump。压缩失败
// 现场（16 段分段压缩整轮作废的 stale 风暴）恰有关闭后仍在追加的迟到写入，
// 每次都铸一枚 unsaved-*.unsaved-dump.jsonl，被 desktop legacy 迁移收养成
// legacy_unsaved-* 独立条目泄漏进会话列表。
//
// 修=setSessionPath("") 登记 persistenceDetached，快照边界对已解绑控制器
// 真 no-op（不 WARN 不 dump 不报错）；真正从无路径的家族（bot #4414、无
// sessionDir 的 headless）不走 SetSessionPath("")，拒绝+止损转储原样保留
// （TestTL1407PathlessRefusalDumpsAndLimitsWarns 继续钉那一面）。
//
// 破坏即红对偶：去掉快照边界的 persistenceDetached 早退 → 本用例红
// （解绑后拒绝回归，dump 文件重现）。

// TestTL2127DetachedSessionPathSnapshotsAreTrueNoOps pins the detach
// contract: after SetSessionPath("") the save cycle is silent and produces no
// dump, the pre-clear transcript stays intact on disk, and a later non-empty
// rebind restores ordinary persistence.
func TestTL2127DetachedSessionPathSnapshotsAreTrueNoOps(t *testing.T) {
	logs := tl1407CaptureLogs(t)
	dir := schemaOneTempDir(t)
	live := filepath.Join(dir, "live.jsonl")
	exec := agent.New(nil, nil, agent.NewSession("identity"), agent.Options{}, event.Discard)
	exec.Session().Add(provider.Message{Role: provider.RoleUser, Content: "turn before teardown"})
	c := New(Options{Executor: exec, SessionDir: dir, SessionPath: live, Label: "tl2127"})

	// 解绑前正常保存落盘（现场里「正常保存路径承接」过的部分）。
	if err := c.Snapshot(); err != nil {
		t.Fatalf("pre-teardown snapshot: %v", err)
	}
	if _, err := os.Stat(live); err != nil {
		t.Fatalf("pre-teardown transcript must persist: %v", err)
	}

	// deliberate 解绑（desktop 关闭/驱逐/删除序列同款调用）。
	c.SetSessionPath("")

	// 迟到写入 + 多个保存周期（压缩仍在追加的现场形态）。
	for i := 0; i < 5; i++ {
		exec.Session().Add(provider.Message{Role: provider.RoleUser, Content: "late write after teardown"})
		if err := c.Snapshot(); err != nil {
			t.Fatalf("detached cycle %d: snapshot must be a no-op, got error: %v", i, err)
		}
	}

	if storms := strings.Count(logs.String(), "refusing to snapshot"); storms > 0 {
		t.Fatalf("detached controller must not log refusals, got %d", storms)
	}
	dumps, err := filepath.Glob(filepath.Join(dir, "*"+store.SessionUnsavedDumpSuffix))
	if err != nil {
		t.Fatal(err)
	}
	if len(dumps) != 0 {
		t.Fatalf("detached controller must not mint unsaved dumps, got %v", dumps)
	}

	// 解绑前落盘的转录原样保留（终态=清除前已保存的那份）。
	loaded, err := agent.LoadSession(live)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range loaded.Snapshot() {
		if m.Content == "late write after teardown" {
			t.Fatal("post-teardown writes must not reach the retired transcript")
		}
	}

	// 非空重绑恢复普通持久化（模型/会话切换面同款 AdoptHistory 语义）。
	rebound := filepath.Join(dir, "rebound.jsonl")
	c.SetSessionPath(rebound)
	exec.Session().Add(provider.Message{Role: provider.RoleUser, Content: "after rebind"})
	if err := c.Snapshot(); err != nil {
		t.Fatalf("rebound snapshot: %v", err)
	}
	reloaded, err := agent.LoadSession(rebound)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range reloaded.Snapshot() {
		if m.Content == "after rebind" {
			found = true
		}
	}
	if !found {
		t.Fatal("a non-empty rebind must restore ordinary persistence")
	}
}

// TestTL2127GenuineNoPathStillRefusesAndDumps keeps the crash-safety face for
// controllers that never had a path (bot #4414 family): the detach no-op must
// not swallow the genuine "content without a path" data-loss signal.
func TestTL2127GenuineNoPathStillRefusesAndDumps(t *testing.T) {
	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	dir := schemaOneTempDir(t)
	exec := agent.New(nil, nil, agent.NewSession("identity"), agent.Options{}, event.Discard)
	exec.Session().Add(provider.Message{Role: provider.RoleUser, Content: "unsaved treasure"})
	c := New(Options{Executor: exec, SessionDir: dir, Label: "tl2127-no-path"}) // 从未有过路径

	if err := c.Snapshot(); err == nil {
		t.Fatal("a genuinely pathless controller must surface the refusal")
	}
	dumps, err := filepath.Glob(filepath.Join(dir, "*"+store.SessionUnsavedDumpSuffix))
	if err != nil {
		t.Fatal(err)
	}
	if len(dumps) != 1 {
		t.Fatalf("want exactly one crash-safety dump, got %v", dumps)
	}
	if !strings.Contains(logs.String(), "no session path") {
		t.Fatal("the genuine no-path refusal must stay loud")
	}
}
