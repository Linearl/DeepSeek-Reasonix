package main

import (
	"errors"
	"strings"
	"testing"
)

// tl1931 档①（停止请求送达失败不再静默哑）：CancelStopForTab 在目标 tab 无
// 控制器时必须返回非 nil error（由调用方/Composer 弹出可见反馈），而不是静默
// 无返回值地吞掉点击。
func TestCancelStopForTabReturnsErrorWhenControllerMissing(t *testing.T) {
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"tab-starting": {ID: "tab-starting", Scope: "global", Ready: false, Ctrl: nil},
		},
		activeTabID: "tab-starting",
	}

	// 未就绪 tab（Ctrl==nil）：必须返回可诊断 error，绝不静默成功。
	if err := app.CancelStopForTab("tab-starting"); err == nil {
		t.Fatal("CancelStopForTab on nil-controller tab returned nil; silent swallow breaks tl1931 tier 1")
	}
	// 未知 tab：同样必须返回 error。
	if err := app.CancelStopForTab("tab-nonexistent"); err == nil {
		t.Fatal("CancelStopForTab on missing tab returned nil; silent swallow breaks tl1931 tier 1")
	}
}

// tl1931 档①对偶：owner_elsewhere 编码错误保持 machine-stable 前缀，前端
// inboxError.ts 才能精准解码为「该会话正被其它进程运行」而非通用报错。
func TestCancelStopOwnerElsewhereErrorShape(t *testing.T) {
	err := &inboxCodedError{code: "owner_elsewhere", cause: errors.New("session is running in another process")}
	if !strings.HasPrefix(err.Error(), inboxWailsErrorPrefix) || err.Error() != "reasonix_error:owner_elsewhere" {
		t.Fatalf("coded error = %q, want reasonix_error:owner_elsewhere", err.Error())
	}
}
