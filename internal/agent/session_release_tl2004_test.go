package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// tl2004 方案二：agent 会话解锁工具 session_release。
//   - TestTl2004SessionReleaseEnablesExternalEdit   验收③主链：release → 外部改盘 →
//     快照重读反映新内容（缓存不回旧值）+ 孤儿 lease 被清；
//   - TestTl2004SessionReleaseRefusesForeignLease   保守读数：别的进程持有写租约 →
//     unlocked=false，盘上持有者记录与锁一字不动（锁永不越权抢）；
//   - TestTl2004SessionReleaseToolRefusals          工具面破坏即红：宿主开 tab 前置
//     拒绝（hooks 报错即整笔拒绝，本地释放不得执行）；
//   - TestTl2004SessionReleaseToolHappyPath         工具面主链：hooks 通过 →
//     unlocked 回执。

func tl2004ReleaseSeed(t *testing.T, name, firstUser string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".jsonl")
	s := NewSession("sys-rel")
	s.Add(provider.Message{Role: provider.RoleUser, Content: firstUser})
	s.Add(provider.Message{Role: provider.RoleAssistant, Content: "answer"})
	if err := s.Save(path); err != nil {
		t.Fatalf("seed: %v", err)
	}
	return path
}

// TestTl2004SessionReleaseEnablesExternalEdit 验收③：release 之后外部修改磁
// 盘文件是安全的——内容快照缓存被显式失效（重读走磁盘），孤儿进程内租约被
// 清（重开 tab 重新 acquire 不被残影挡住）。「重开 tab 不被内存态回写覆盖」
// 的进程内前提由此保证：无活动 tab（desktop hook 前置）+ 无缓存回读 + 无租
// 账残留。
func TestTl2004SessionReleaseEnablesExternalEdit(t *testing.T) {
	path := tl2004ReleaseSeed(t, "20260608-082735-rel", "before release")

	// 预热内容快照缓存（任何读道都会 memoize）。
	if _, ok := LoadSessionContentSnapshot(path); !ok {
		t.Fatal("snapshot warm-up read failed")
	}

	// 制造孤儿进程内租约（tl1429b 现场形态：活注册对象 + 身份记录被撕掉）。
	holder, err := TryAcquireSessionLease(path)
	if err != nil {
		t.Fatalf("acquire lease: %v", err)
	}
	key := canonicalSessionSavePath(path)
	if err := os.Remove(store.SessionLeaseLock(key)); err != nil {
		t.Fatalf("tear lock file: %v", err)
	}
	_ = os.Remove(sessionLeaseInfoPath(key))

	// 释放。
	state, err := ReleaseSessionInProcessState(path)
	if err != nil {
		t.Fatalf("ReleaseSessionInProcessState: %v", err)
	}
	if !state.Unlocked {
		t.Fatalf("release verdict locked (otherRuntime=%v): %+v", state.OtherRuntimeHoldsLease, state)
	}
	if state.OrphanLeasesCleared == 0 {
		t.Fatal("orphan lease was not cleared by the release")
	}
	if !state.SnapshotCacheDropped {
		t.Fatal("snapshot cache was not invalidated")
	}
	if liveSessionLeaseFor(key) != nil {
		t.Fatal("orphan holder still registered after release")
	}

	// 外部改盘（模拟 agent/用户文件级修复：追加一条历史）。改写 .jsonl 的
	// 同时必须重写事件日志——events.jsonl 是权威转录源，只改 .jsonl 会被
	// 读道遮蔽（tl2003 15:03 案教训）。
	msgs := loadSnapshot(t, path)
	msgs = append(msgs, provider.Message{Role: provider.RoleUser, Content: "external repair message", ID: "external-1"})
	if err := writeSessionMessages(path, msgs); err != nil {
		t.Fatalf("external edit: %v", err)
	}
	digest, err := digestSessionMessages(msgs)
	if err != nil {
		t.Fatal(err)
	}
	if err := appendSessionReplaceEvent(path, msgs, digest, 0, "tl2004-external-repair"); err != nil {
		t.Fatal(err)
	}

	// 重读必须反映磁盘新内容（验收③的「重开 tab 自然从磁盘重载」读道形态）。
	fresh, ok := LoadSessionContentSnapshot(path)
	if !ok {
		t.Fatal("post-release reread failed")
	}
	if len(fresh.messages) != len(msgs) {
		t.Fatalf("post-release reread messages = %d, want %d (stale cache shadowed the external edit)", len(fresh.messages), len(msgs))
	}
	if fresh.messages[len(fresh.messages)-1].ID != "external-1" {
		t.Fatalf("post-release reread lost the external edit tail: %+v", fresh.messages[len(fresh.messages)-1])
	}
	_ = holder // 已被 sweep 释放；不得再 Release
}

// TestTl2004SessionReleaseRefusesForeignLease 保守读数：别的进程持有的写租
// 约不抢——unlocked=false + otherRuntimeHoldsLease，盘上持有者记录与锁原样。
func TestTl2004SessionReleaseRefusesForeignLease(t *testing.T) {
	path := tl2004ReleaseSeed(t, "20260608-082735-foreign", "held elsewhere")

	// 伪装外部持有者：带外部 writer id 的身份记录写进锁文件 payload（生产
	// 写者 publishSessionLeaseOwner 同一载体）+ 本进程持锁不释（释放后 probe
	// 拿不到锁 = 判外部持有）。
	key := canonicalSessionSavePath(path)
	lock, err := tryTakeSessionLeaseLock(path)
	if err != nil {
		t.Fatalf("hold lock as the foreign runtime: %v", err)
	}
	info := newSessionLeaseInfo(path)
	info.PID = os.Getpid() // pid 同进程但 writer id 不同 → SessionLeaseHeldByOtherRuntime 的外部 runtime 形态
	info.WriterID = "another-runtime-writer"
	if err := writeSessionLeaseInfo(lock, info); err != nil {
		t.Fatalf("publish foreign holder info into the lock payload: %v", err)
	}

	state, err := ReleaseSessionInProcessState(path)
	if err != nil {
		t.Fatalf("ReleaseSessionInProcessState: %v", err)
	}
	if state.Unlocked || !state.OtherRuntimeHoldsLease {
		t.Fatalf("foreign-held verdict = unlocked=%v otherRuntime=%v, want unlocked=false/otherRuntime=true", state.Unlocked, state.OtherRuntimeHoldsLease)
	}
	// 锁仍在（没被抢）：本进程再 probe 拿锁必失败。
	if _, lockErr := tryTakeSessionLeaseLock(path); lockErr == nil {
		t.Fatal("foreign lock was stolen by the release")
	}
	// 盘上持有者记录原样（payload 里的外部 writer id 原样可读）。
	published, err := LoadSessionLeaseInfo(path)
	if err != nil || published == nil || published.WriterID != "another-runtime-writer" {
		t.Fatalf("foreign holder record was touched: %v %+v", err, published)
	}
	lock.RemoveAndUnlock()
	_ = os.Remove(sessionLeaseInfoPath(key))
}

// tl2004ReleaseFixture 构造一个可寻址会话（transcript + meta sidecar 带
// contact id，session_control_test 的 controlFixture 同款），返回工具配置与
// contact。
func tl2004ReleaseFixture(t *testing.T, hook func(string) error) (SessionCollabConfig, string, string) {
	t.Helper()
	dir := t.TempDir()
	contact := "ct_release"
	sessionPath := filepath.Join(dir, "release-me.jsonl")
	if err := os.WriteFile(sessionPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	meta := `{"id":"b1","contact_id":"` + contact + `","custom_title":"Release Me"}`
	if err := os.WriteFile(sessionPath+".meta", []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := SessionCollabConfig{
		SessionDir:     dir,
		WorkspaceRoot:  t.TempDir(),
		SessionRelease: SessionReleaseHooks{Release: hook},
	}
	return cfg, contact, sessionPath
}

// TestTl2004SessionReleaseToolRefusals 工具面破坏即红：宿主开 tab 前置拒绝
// 必须整笔拒绝且 agent 本地释放不得执行——若本地释放绕过 hook（tab 开着也
// 清租约/缓存），本测试红。
func TestTl2004SessionReleaseToolRefusals(t *testing.T) {
	hookCalls := 0
	tabOpen := errors.New("tab is open: close the tab first")
	cfg, contact, _ := tl2004ReleaseFixture(t, func(sessionPath string) error {
		hookCalls++
		return tabOpen
	})
	tool := NewSessionReleaseTool(cfg)

	_, err := tool.Execute(context.Background(), json.RawMessage(fmt.Sprintf(`{"target":%q}`, contact)))
	if err == nil {
		t.Fatal("open-tab shape must refuse the whole release")
	}
	if !strings.Contains(err.Error(), "close the tab first") {
		t.Fatalf("refusal lost the host remedy text: %v", err)
	}
	if hookCalls != 1 {
		t.Fatalf("host hook calls = %d, want exactly 1 (refusal stops before the local release)", hookCalls)
	}
}

// TestTl2004SessionReleaseToolHappyPath 工具面主链：hooks 通过 → unlocked
// 回执（JSON 带会话路径与清了什么）。
func TestTl2004SessionReleaseToolHappyPath(t *testing.T) {
	var hooked string
	cfg, contact, sessionPath := tl2004ReleaseFixture(t, func(sessionPath string) error {
		hooked = sessionPath
		return nil
	})
	tool := NewSessionReleaseTool(cfg)

	out, err := tool.Execute(context.Background(), json.RawMessage(fmt.Sprintf(`{"target":%q}`, contact)))
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if hooked != sessionPath {
		t.Fatalf("hook saw %q, want the resolved session path %q", hooked, sessionPath)
	}
	var receipt struct {
		Unlocked    bool   `json:"unlocked"`
		SessionPath string `json:"sessionPath"`
	}
	if err := json.Unmarshal([]byte(out), &receipt); err != nil {
		t.Fatalf("receipt is not JSON: %v (%s)", err, out)
	}
	if !receipt.Unlocked || receipt.SessionPath != sessionPath {
		t.Fatalf("receipt = unlocked=%v path=%q, want true/%q", receipt.Unlocked, receipt.SessionPath, sessionPath)
	}
}
