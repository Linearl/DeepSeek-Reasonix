package heartbeat

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/testenv"
)

// isolateDesktopUserDirs 是 main 包同名测试助手的 heartbeat 包精简版（tl2009
// 批次B，模板=internal/desktop/window 同名助手）：心跳引擎的配置/轮换/sidecar
// 读写都在 config.MemoryUserDir() 下，不触共享 catalog，因此只隔离环境目录、
// 不做主包的进程级资源清理。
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
