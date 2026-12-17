package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tl2323 接线证明：虚拟 "global" scope 的 AllowedDirsFn 必须供出
// 「global 会话目录 + 每个注册项目根的会话目录」的 live 集——GC 代理模式把
// /p/global/resume 当统一读取入口，真实项目会话路径不在 global 目录，
// 单 AllowedDir 会把它们 403 挡死（桌面日志 20261218 00:08:10 实测）。
// 放行面=桌面托管会话目录集；未注册目录不得混入（gateway 侧按集合精确判 Dir）。
func TestVirtualGlobalAllowedDirsTL2323(t *testing.T) {
	isolateDesktopUserDirs(t)
	app := NewApp()

	globalDir := desktopSessionDir("")
	if globalDir == "" {
		t.Fatal("setup: global session dir unresolved")
	}

	registeredRoot := t.TempDir()
	unregisteredRoot := t.TempDir()
	if err := saveProjectsFile(desktopProjectFile{Projects: []desktopProject{
		{Root: registeredRoot},
	}}); err != nil {
		t.Fatalf("save projects file: %v", err)
	}

	dirs := app.virtualGlobalAllowedDirs()
	if len(dirs) == 0 {
		t.Fatal("virtualGlobalAllowedDirs returned empty set")
	}

	findDir := func(want string) bool {
		for _, d := range dirs {
			if strings.EqualFold(filepath.Clean(d), filepath.Clean(want)) {
				return true
			}
		}
		return false
	}

	// global 会话目录必须在集合内（PC 端现行 204 链路的地基）。
	if !findDir(globalDir) {
		t.Fatalf("allowed dirs missing global session dir %q: %v", globalDir, dirs)
	}
	// 注册项目根的会话目录必须在集合内（手机端 403 修复的放行面）。
	registeredSessionDir := desktopSessionDir(registeredRoot)
	if registeredSessionDir == "" {
		t.Fatal("setup: registered project session dir unresolved")
	}
	if !findDir(registeredSessionDir) {
		t.Fatalf("allowed dirs missing registered project session dir %q: %v", registeredSessionDir, dirs)
	}
	// 未注册目录不得混入（鉴权矩阵不放松）。
	unregisteredSessionDir := desktopSessionDir(unregisteredRoot)
	if findDir(unregisteredSessionDir) {
		t.Fatalf("allowed dirs contain unregistered project session dir %q: %v", unregisteredSessionDir, dirs)
	}
	// 逐请求 live 性：注册表增删即时反映（不冻结启动时快照）。
	if err := saveProjectsFile(desktopProjectFile{Projects: []desktopProject{
		{Root: registeredRoot},
		{Root: unregisteredRoot},
	}}); err != nil {
		t.Fatalf("save projects file (second): %v", err)
	}
	dirs = app.virtualGlobalAllowedDirs()
	found := false
	for _, d := range dirs {
		if strings.EqualFold(filepath.Clean(d), filepath.Clean(unregisteredSessionDir)) {
			found = true
		}
	}
	if !found {
		t.Fatalf("allowed dirs not live: newly registered dir %q absent: %v", unregisteredSessionDir, dirs)
	}

	// 目录真实存在性兜底感知：desktopSessionDir 只做路径解析（不 mkdir），
	// 集合成员是路径字符串——这里只断言集合没有空串（gateway 侧会跳过空项，
	// 但桌面侧就不该产空）。
	for _, d := range dirs {
		if strings.TrimSpace(d) == "" {
			t.Fatalf("allowed dirs contain empty entry: %v", dirs)
		}
	}
	if _, err := os.Stat(globalDir); err != nil {
		// global 目录可能尚未创建（新装机）——集合仍是路径集，存在性由
		// gateway 侧 resume/history 的文件级判定兜底；这里仅记录不判红。
		t.Logf("global session dir not created yet (fresh install shape): %v", err)
	}
}
