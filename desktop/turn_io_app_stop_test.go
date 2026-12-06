package main

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/control"
)

// tl1931 档①（停止请求送达失败不再静默哑）：CancelStopForTab 在目标 tab 无
// 控制器时必须返回非 nil error（由调用方/Composer 弹出可见反馈），而不是静默
// 无返回值地吞掉点击。
func TestCancelStopForTabReturnsErrorWhenControllerMissing(t *testing.T) {
	app := &App{
		registry: desktopremote.NewRegistry(),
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

// tl1999 (CodeQL go/clear-text-logging #347): controllerFamilyForLog must map
// the controller to a CONSTANT family string without deriving any value from
// it (the controller object graph is sensitive-tainted for that query), so
// the degradation log loses the dynamic type name but keeps the operationally
// meaningful three-way split. The standard *control.Controller never reaches
// the fallback (it implements CancelStop), but the mapping still pins it.
func TestControllerFamilyForLogMapping(t *testing.T) {
	type noEscalation struct{ control.SessionAPI }
	cases := []struct {
		name string
		ctrl control.SessionAPI
		want string
	}{
		{"nil", nil, "session_api_nil"},
		{"standard controller", &control.Controller{}, "control_controller"},
		{"non-standard session api", noEscalation{}, "session_api_other"},
	}
	for _, tc := range cases {
		if got := controllerFamilyForLog(tc.ctrl); got != tc.want {
			t.Fatalf("controllerFamilyForLog(%s) = %q; want %q", tc.name, got, tc.want)
		}
	}
}

// tl1999 (CodeQL go/clear-text-logging #347) 破坏即红: the degradation log
// must carry the constant controller_family attribute and must NOT contain a
// dynamic type name derived from the controller. Reverting the log call to
// `"controller", fmt.Sprintf("%T", ctrl)` makes this red twice over: the
// controller_family attribute disappears and %T prints the fake's dynamic
// type into the line.
func TestCancelStopForTabDegradationLogUsesConstantFamily(t *testing.T) {
	type noEscalationFake struct{ control.SessionAPI }
	var cancelCalls int
	fake := degradationFake{SessionAPI: noEscalationFake{}, onCancel: func() { cancelCalls++ }}

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer slog.SetDefault(prev)

	app := &App{
		registry: desktopremote.NewRegistry(),
		tabs: map[string]*WorkspaceTab{
			"tab-degrade": {ID: "tab-degrade", Scope: "global", Ready: true, Ctrl: fake},
		},
		activeTabID: "tab-degrade",
	}
	if err := app.CancelStopForTab("tab-degrade"); err != nil {
		t.Fatalf("CancelStopForTab returned error on a present controller: %v", err)
	}
	if cancelCalls != 1 {
		t.Fatalf("Cancel called %d times; want exactly 1 (fallback must still cancel)", cancelCalls)
	}
	line := buf.String()
	if !strings.Contains(line, "controller_family=session_api_other") {
		t.Fatalf("degradation log %q lacks controller_family=session_api_other; the constant-family attribute must not be dropped", line)
	}
	if strings.Contains(line, "main.noEscalationFake") || strings.Contains(line, "*main.") {
		t.Fatalf("degradation log %q leaks a dynamic type name derived from the controller", line)
	}
}

// degradationFake is a SessionAPI whose only live method is Cancel: enough
// for CancelStopForTab's fallback path (interface assertion on CancelStop
// fails, warn is logged, plain Cancel runs).
type degradationFake struct {
	control.SessionAPI
	onCancel func()
}

func (f degradationFake) Cancel() { f.onCancel() }
