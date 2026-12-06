package topic

// topic_testhelpers_test.go — tl2013 波1 随件：包内测试环境隔离 helper。
//
// 随迁自根 isolateDesktopUserDirs（app_todo_mcp_test.go）的 topic 域裁剪版：
// env 全集照抄（DesktopConfigDir/状态目录解析读同一组变量，语义逐字一致），
// cleanup 只留 topic 域触达面（DesktopTopicState.Close）；history/stats/
// taskcatalog 共享句柄清理属 main 包组合面，不随迁（包内测试未触达）。

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/config"
	"reasonix/internal/testenv"
)

func isolateTopicTestDirs(t *testing.T) string {
	t.Helper()
	home := testenv.RobustTempDir(t)
	xdg := filepath.Join(home, ".config")
	appData := filepath.Join(home, "AppData")
	for _, dir := range []string{xdg, appData} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("REASONIX_CREDENTIALS_STORE", "file")
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("REASONIX_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("REASONIX_CACHE_HOME", filepath.Join(home, "cache"))
	// 任务 1032: UserConfigPath 只认 REASONIX_HOME，缺它会写开发者真实用户目录。
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix"))
	t.Setenv("AppData", appData)
	// Close process-local SQLite handles before TempDir cleanup for Windows.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = ctx
		DesktopTopicState.Close()
	})
	return home
}

// wireProbeHostHooks 包内裸测试宿主直装：探针需要真实全局会话目录解析，
// 而包内测试不经 main init（host 为 nil）。测试内直装两条 hook，退出还原。
// （tl2011 §2-3 nil 语义的包内白盒形态；desktopSessionDir 空根分支照抄
// session_app_retained.go 原实现语义，除 os.Getwd 弃路外零改动。）
func wireProbeHostHooks(t *testing.T) func(root string) string {
	t.Helper()
	desktopSessionDirFn := func(root string) string {
		if dir := config.ProjectSessionDir(root); dir != "" {
			return dir
		}
		return config.SessionDir()
	}
	prevDir, prevRoot := host.DesktopSessionDir, host.GlobalWorkspaceRoot
	host.DesktopSessionDir = desktopSessionDirFn
	host.GlobalWorkspaceRoot = func() string { return tabcore.DesktopConfigDir() }
	t.Cleanup(func() { host.DesktopSessionDir, host.GlobalWorkspaceRoot = prevDir, prevRoot })
	return desktopSessionDirFn
}

// writeLegacySession 与 tabs_topic_test.go 根侧同名 helper 双份同改（tl2011 §2-6 先例）：
// 写一条单行 user 消息 JSONL 并回压 mtime——marker 签名以首行+名字为指纹。
func writeLegacySession(t *testing.T, dir, name, prompt string, modTime time.Time) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(`{"role":"user","content":`+strconv.Quote(prompt)+`}`+"\n"), 0o644); err != nil {
		t.Fatalf("write legacy session: %v", err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("chtimes legacy session: %v", err)
	}
	return path
}
