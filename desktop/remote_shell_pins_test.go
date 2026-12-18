package main

// remote_shell_pins_test.go — tl2070 波1 壳-域分离结构钉（破坏即红），
// settings_shell_pins_test.go（tl2058 S2 先例）同款三钉形态：
//
//  1. remote 根包壳文件不得再声明已 ①a 漂移的 wire 视图类型——
//     4 类（RemoteTabOpenOptions/RemoteAskAnswer/RemoteTabSnapshot/
//     RemoteSessionView）已随波1 迁 internal/desktop/remote；在根包重新
//     长出 `type X struct`（同批漂移类型）即红。后续族②/族③漂移批次
//     按登记制扩本钉钉面。
//  2. remote_shims.go 只许别名与单行转发：不得出现实现体（for/if/switch），
//     垫片层腐化为第二真相源即红（纪律一：锁 var 不可值别名，同文件头注）。
//  3. 类型身份钉：根别名必须与包内类型可互换（wails 绑定消费根名）。

import (
	"bufio"
	"os"
	"regexp"
	"testing"

	desktopremote "reasonix/desktop/internal/desktop/remote"
)

func readRemotePinLines(t *testing.T, path string) []string {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		lines = append(lines, sc.Text())
	}
	return lines
}

func TestRemoteShellFilesDeclareNoDriftedWireViewTypes(t *testing.T) {
	// 波1 已漂移 4 类+波2 已漂移 13 类+两波已迁的域内类型；在根包重声明即红。
	// （RemoteProjectView 留 main 属族③候选漂移，不在本钉面——漂移批次按
	// 登记制逐批扩钉。）
	typeRe := regexp.MustCompile(`^type\s+(RemoteTabOpenOptions|RemoteAskAnswer|RemoteTabSnapshot|RemoteSessionView|RemoteTabStateView|serveSessionEntry|remoteTabStatusPayload|desktopremote.TabProvisionalResume|remoteRuntimeTarget|remoteRuntimeConnection|RemoteHostView|RemoteHostInput|RemoteFingerprintView|RemoteConnectionStatusView|RemoteSecretPromptView|RemoteKnownHostLocationView|RemoteConnectionErrorDetailsView|RemoteDirEntry|RemoteFilePreview|RemoteWriteResult|RemoteForwardInput|RemoteForwardView|RemoteServerView|remoteEventSink|remoteKernel|desktopRemoteManager|desktopremote.ManagedHost|desktopremote.ServeEntry|desktopremote.SecretAnswer|desktopremote.SSHClient|remoteModelSettingsStatus|remoteModelSettingsRejection)\s+(struct|interface)\b`)
	for _, file := range []string{"remote_projects.go", "binds_remote_host.go", "binds_remote_files.go", "binds_remote_workspace.go", "binds_remote_serve.go", "binds_remote_model_settings.go", "binds_remote_tab_open.go", "binds_remote_tab_runtime.go", "binds_remote_tab_commands.go", "binds_remote_tab_lifecycle.go", "binds_remote_tab_snapshot.go", "binds_remote_window.go", "remote_credproxy_seam.go", "remote_shims.go", "remote_model_settings.go", "remote_model_ownership.go"} {
		for i, ln := range readRemotePinLines(t, file) {
			if typeRe.MatchString(ln) {
				t.Fatalf("%s:%d re-declares a drifted wire view type in the root package: %s — drifted view types live in internal/desktop/remote (tl2070 波1/波2)", file, i+1, ln)
			}
		}
	}
}

func TestRemoteShimsFileIsAliasesOnly(t *testing.T) {
	bodyRe := regexp.MustCompile(`^\s*(for\s|if\s|switch\s)`)
	for i, ln := range readRemotePinLines(t, "remote_shims.go") {
		if bodyRe.MatchString(ln) && !regexp.MustCompile(`^\s*//`).MatchString(ln) {
			t.Fatalf("remote_shims.go:%d contains an implementation statement: %s — the shim layer must stay aliases + single-line forwarders (tl2070 波1)", i+1, ln)
		}
	}
}

// Type-identity pin: the root aliases must keep the drifted types
// interchangeable (Wails bridge consumes the root names).
func TestRemoteShellAliasesKeepDriftedTypeIdentity(t *testing.T) {
	var _ RemoteTabOpenOptions = desktopremote.RemoteTabOpenOptions{}
	var _ RemoteAskAnswer = desktopremote.RemoteAskAnswer{}
	var _ RemoteTabSnapshot = desktopremote.RemoteTabSnapshot{}
	var _ RemoteSessionView = desktopremote.RemoteSessionView{}
	var _ serveSessionEntry = desktopremote.ServeSessionEntry{}
	var _ desktopremote.TabProvisionalResume = desktopremote.TabProvisionalResume{}
	var _ remoteTabStatusPayload = desktopremote.TabStatusPayload{}
	var _ remoteRuntimeTarget = desktopremote.RuntimeTarget{}
	var _ remoteRuntimeConnection = desktopremote.RuntimeConnection{}
}
