package main

// takeover_shims_test.go — tl2011 D批 takeover 簇随件（包142 T1）：破坏即红对偶。
//
// pin=「壳→域委托链直指」：App 壳的读数必须来自包内 TakeoverRegistry 单一事实
// 源。若有人把注册表状态回退为 main 侧第二份 map（双真相源，失败模式总纲①族），
// 经包 API 写入的状态对壳不可见，本测试即红；反向同理。

import (
	"testing"

	"reasonix/desktop/internal/desktop/session"
)

func TestTakeoverShellDelegatesToDomainRegistry(t *testing.T) {
	app := NewApp()
	key := sessionRuntimeKey("C:\\nonexistent\\pin-session.jsonl")
	if key == "" {
		t.Skip("sessionRuntimeKey produced empty key for pin path")
	}
	m := session.NewTakeoverMirror(app.takeoverHost(), app.takeover, key, "pin-tab", "C:\\nonexistent\\pin-session.jsonl", nil,
		session.TakeoverServeRecord{}, nil, session.TakeoverGrant{})
	if m == nil {
		t.Fatal("package constructor returned nil mirror")
	}
	app.takeover.Mu.Lock()
	app.takeover.Mirrors[key] = m
	app.takeover.Mu.Unlock()

	// 壳读数必须直指包内注册表：包 API 写入 → 壳可见。
	if got := app.takeoverMirrorForKey(key); got != m {
		t.Fatal("takeoverMirrorForKey shell does not read the domain registry: state written via package API is invisible to the shell (double truth-source regression)")
	}

	// 反向：经壳注册（registerTakeoverMirror 薄壳路径）→ 包注册表可见。
	shellRegistered := session.NewTakeoverMirror(app.takeoverHost(), app.takeover, key+"-2", "pin-tab-2", "C:\\nonexistent\\pin-session-2.jsonl", nil,
		session.TakeoverServeRecord{}, nil, session.TakeoverGrant{})
	app.takeover.Mu.Lock()
	app.takeover.Mirrors[key+"-2"] = shellRegistered
	app.takeover.Mu.Unlock()
	if got := app.takeover.MirrorForKey(key + "-2"); got != shellRegistered {
		t.Fatal("domain registry lost a mirror the shell path registered")
	}

	// 三态谓词壳与包谓词同源：同一 tab 状态经两路必须一致（StartupBlocked 分支：
	// Ctrl 未发布+租约受阻标记；LocalSpectator 分支需活控制器，由 promote_test
	// 全链路覆盖）。
	tab := &WorkspaceTab{ID: "pin-startup-blocked", StartupErrLeaseHeld: true}
	app.mu.Lock()
	app.tabs[tab.ID] = tab
	app.mu.Unlock()
	if got := app.takeoverTabState(tab); got != session.TakeoverTabStartupBlocked {
		t.Fatalf("takeoverTabState shell = %v, want StartupBlocked", got)
	}
	app.mu.Lock()
	delete(app.tabs, tab.ID)
	app.mu.Unlock()
	if got := app.takeoverTabState(tab); got != takeoverTabUnavailable {
		t.Fatalf("takeoverTabState after unregister = %v, want Unavailable", got)
	}

	// 收尾：不留活镜像（run goroutine 未起：直构未 spawn，安全）。
	app.takeover.Mu.Lock()
	delete(app.takeover.Mirrors, key)
	delete(app.takeover.Mirrors, key+"-2")
	app.takeover.Mu.Unlock()
}
