package devtools

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/testenv"
)

// isolateDesktopUserDirs 是 main 包同名测试助手的 devtools 包内副本（tl1942 批次A）：
// 窗口状态/缩放/启动配置测试只读写 config.MemoryUserDir() 下的 JSON，不触
// 共享 catalog，因此只隔离环境目录、不做主包的进程级资源清理。
// 任务 1032 的铁律同样适用：必须设 REASONIX_HOME，否则会写开发者真实用户目录。
func isolateDesktopUserDirs(t *testing.T) string {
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
	t.Setenv("REASONIX_HOME", filepath.Join(home, "reasonix"))
	t.Setenv("AppData", appData)
	return home
}
