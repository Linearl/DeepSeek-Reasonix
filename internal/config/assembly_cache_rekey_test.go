package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// tl2390 复现窗口的确定性时序件:窗口=构建段「模板字节消费完成 → 再次
// 取键」区间,构建段在快照锁外跑(迁移取同一把 userEditMu,不能加锁)。

// 修复前:保存落在该窗口时旧模板被重挂到新内容键下,同进程复用与下次启
// 动(L3)都把 A 当 B 读,保存被静默吞掉且跨重启持续。修复:键与模板共享
// 同一输入快照,发布门不一致即放弃条目;时序由 tl2390BuildHook 注入。

// tl2390ConfigBody 生成只差 default_model 的 A/B 配置体。
func tl2390ConfigBody(model string) string {
	return fmt.Sprintf("config_version = 9\ndefault_model = %q\n", model)
}

// tl2390SaveInWindow 用原保存入口(writeConfigFileResolved:原子写+失效广播,
// 与生产写回同一链路)写 body。
func tl2390SaveInWindow(t *testing.T, path, body string) {
	t.Helper()
	if err := writeConfigFileResolved(path, body, configFilePerm(path)); err != nil {
		t.Errorf("save inside the rekey window: %v", err)
	}
}

// tl2390ThreeWayProbe 三方对照(任务书查法 3)。
//
// reuse:同进程复用,L1 装配池读;restarted:模拟新进程——池是装配链路唯
// 一跨调用的进程内状态,清池保盘后磁盘槽(L3)成为唯一可见缓存,等价重启
// 后的首次 boot;direct:绕过装配缓存直读(LoadModelRuntimeSnapshot,全程
// 持写锁、无缓存),作为真值基准。
func tl2390ThreeWayProbe(t *testing.T, root string) (reuse, restarted, direct string, reuseInfo, restartInfo BootAssemblyInfo) {
	t.Helper()
	reuseCfg, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	reuse, reuseInfo = reuseCfg.DefaultModel, info
	InvalidateUserConfigAssemblyCache() // 清池保盘 = 新进程视角
	restartCfg, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	restarted, restartInfo = restartCfg.DefaultModel, info
	directCfg, err := LoadModelRuntimeSnapshot(root)
	if err != nil {
		t.Fatal(err)
	}
	return reuse, restarted, directCfg.DefaultModel, reuseInfo, restartInfo
}

// tl2390DiskUserModelForKey 读 L3 单槽条目记录的 user default_model;该键无
// 磁盘快照时返回 ok=false。
func tl2390DiskUserModelForKey(t *testing.T, key string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(userAssemblyDiskPath(), key+".json"))
	if err != nil {
		return "", false
	}
	var disk userAssemblyDisk
	if err := json.Unmarshal(data, &disk); err != nil {
		t.Fatalf("disk snapshot %s… unreadable: %v", key[:8], err)
	}
	return disk.UserDefaultModel, true
}

// TestTl2390SaveInRekeyWindowMustNotMisalignCache(破坏即红对偶,同条件×3):
// 窗口内保存 A→B 后,任何缓存层不得把 A 的装配发布到 B 的内容键下;保存
// 完成后的新请求(同进程与重启后)必须与直读一致。
//
// 本次 boot 返回 A 的装配(保存完成前构建已消费 A)是允许形态,等价任何缓
// 存系统的旧快照;禁止的是错挂条目进入缓存层并被后续读取。修复前本测试
// 红:同进程复用与重启后 L3 都读回 A;修复后绿:键与模板不同源即放弃缓存。
func TestTl2390SaveInRekeyWindowMustNotMisalignCache(t *testing.T) {
	for round := 1; round <= 3; round++ {
		t.Run(fmt.Sprintf("round%d", round), func(t *testing.T) {
			assemblyTestReset(t)
			path := assemblyTestWriteUserConfig(t, tl2390ConfigBody("model-a"))
			root := assemblyTestRoot(t)

			tl2390BuildHook = func() { tl2390SaveInWindow(t, path, tl2390ConfigBody("model-b")) }
			t.Cleanup(func() { tl2390BuildHook = nil })

			first, _, err := LoadBootRuntimeSnapshotForRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			if first.DefaultModel != "model-a" {
				t.Fatalf("round%d: first build consumed A, got default_model %q", round, first.DefaultModel)
			}

			reuse, restarted, direct, reuseInfo, restartInfo := tl2390ThreeWayProbe(t, root)
			t.Logf("round%d reuse:   model=%q info=%+v", round, reuse, reuseInfo)
			t.Logf("round%d restart: model=%q info=%+v", round, restarted, restartInfo)
			t.Logf("round%d direct:  model=%q", round, direct)
			if reuse != direct {
				t.Fatalf("round%d: in-process reuse after the save diverged from direct read: reuse=%q direct=%q", round, reuse, direct)
			}
			if restarted != direct {
				t.Fatalf("round%d: post-restart (L3) read diverged from direct read: l3=%q direct=%q — misaligned entry persisted across restarts", round, restarted, direct)
			}
		})
	}
}

// TestTl2390MigrationRewritePlusWindowSaveAbandonsCache(同条件×3):迁移改
// 写(A→A′,构建内 strip 先跑)与窗口内保存(A′→B)叠加时,A′ 模板既不
// 能挂 KB(内容≠B)也不能挂 KA′(文件已是 B)——唯一自洽选择是放弃缓存,
// 下次启动按文件现状(B)重算。
func TestTl2390MigrationRewritePlusWindowSaveAbandonsCache(t *testing.T) {
	for round := 1; round <= 3; round++ {
		t.Run(fmt.Sprintf("round%d", round), func(t *testing.T) {
			assemblyTestReset(t)
			path := assemblyTestWriteUserConfig(t, "config_version = 9\ndefault_model = \"model-a\"\n\n[agent]\nmax_steps = 12\ncompact_ratio = 0.8\n")
			root := assemblyTestRoot(t)

			tl2390BuildHook = func() { tl2390SaveInWindow(t, path, tl2390ConfigBody("model-b")) }
			t.Cleanup(func() { tl2390BuildHook = nil })

			migrated, _, err := LoadBootRuntimeSnapshotForRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			if migrated.DefaultModel != "model-a" {
				t.Fatalf("round%d: migration build consumed A′, got default_model %q", round, migrated.DefaultModel)
			}

			// B 的键名下不得存在 B 以外的装配(磁盘层直接读快照验内容)。
			keyB, _, err := userAssemblyCacheKey()
			if err != nil {
				t.Fatal(err)
			}
			if userModel, ok := tl2390DiskUserModelForKey(t, keyB); ok && userModel != "model-b" {
				t.Fatalf("round%d: disk snapshot under B's key carries foreign content (default_model %q)", round, userModel)
			}

			reuse, restarted, direct, _, _ := tl2390ThreeWayProbe(t, root)
			t.Logf("round%d reuse=%q restart=%q direct=%q", round, reuse, restarted, direct)
			if reuse != direct {
				t.Fatalf("round%d: reuse diverged from direct read: reuse=%q direct=%q", round, reuse, direct)
			}
			if restarted != direct {
				t.Fatalf("round%d: post-restart read diverged from direct read: l3=%q direct=%q", round, restarted, direct)
			}
		})
	}
}

// TestTl2390MigrationRewriteKeepsFirstBuildCache(S5 回归护栏):纯迁移改写
// (A→A′,无并发保存)的「升级首建即缓存」必须保留——第二次 boot 命中
// L1,清池保盘后第三次命中 L3;修复不得把合法迁移当成并发写而放弃缓存。
func TestTl2390MigrationRewriteKeepsFirstBuildCache(t *testing.T) {
	assemblyTestReset(t)
	assemblyTestWriteUserConfig(t, "config_version = 9\ndefault_model = \"model-a\"\n\n[agent]\nmax_steps = 12\ncompact_ratio = 0.8\n")
	root := assemblyTestRoot(t)

	if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
		t.Fatal(err)
	}
	second, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L1Hit {
		t.Fatalf("migration first-build cache must serve the next boot from L1: %+v", info)
	}
	if second.DefaultModel != "model-a" {
		t.Fatalf("L1 hit must serve the migrated content, got default_model %q", second.DefaultModel)
	}
	InvalidateUserConfigAssemblyCache()
	third, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L3Hit {
		t.Fatalf("migration first-build cache must persist to the disk slot: %+v", info)
	}
	if third.DefaultModel != "model-a" {
		t.Fatalf("L3 hit must serve the migrated content, got default_model %q", third.DefaultModel)
	}
}

// TestTl2390WindowSaveBackToOriginalStaysConsistent(A→B→A 对照,同条件×3):
// 窗口内保存 B 又恢复 A——再次取键回到原键,与构建消费键一致,缓存自洽
// (A 内容配 A 键),L1/L3 照常命中,内容必须是 A。
func TestTl2390WindowSaveBackToOriginalStaysConsistent(t *testing.T) {
	for round := 1; round <= 3; round++ {
		t.Run(fmt.Sprintf("round%d", round), func(t *testing.T) {
			assemblyTestReset(t)
			path := assemblyTestWriteUserConfig(t, tl2390ConfigBody("model-a"))
			root := assemblyTestRoot(t)

			tl2390BuildHook = func() {
				tl2390SaveInWindow(t, path, tl2390ConfigBody("model-b"))
				tl2390SaveInWindow(t, path, tl2390ConfigBody("model-a"))
			}
			t.Cleanup(func() { tl2390BuildHook = nil })

			if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
				t.Fatal(err)
			}

			reuse, restarted, direct, _, _ := tl2390ThreeWayProbe(t, root)
			t.Logf("round%d reuse=%q restart=%q direct=%q", round, reuse, restarted, direct)
			if reuse != "model-a" || restarted != "model-a" || direct != "model-a" {
				t.Fatalf("round%d: A→B→A must converge on A: reuse=%q l3=%q direct=%q", round, reuse, restarted, direct)
			}
		})
	}
}

// TestTl2390NoWriteBaselineKeepsNormalCaching(对照矩阵·无写入):不动文件
// 时冷建 → L1 命中 → 清池保盘后 L3 命中全链内容一致——修复不得伤既有正
// 常缓存路径。
func TestTl2390NoWriteBaselineKeepsNormalCaching(t *testing.T) {
	assemblyTestReset(t)
	assemblyTestWriteUserConfig(t, tl2390ConfigBody("model-a"))
	root := assemblyTestRoot(t)

	first, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if info.L1Hit || info.L3Hit {
		t.Fatalf("cold boot must build: %+v", info)
	}
	if first.DefaultModel != "model-a" {
		t.Fatalf("cold build must observe file content, got %q", first.DefaultModel)
	}
	second, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L1Hit {
		t.Fatalf("unchanged file must hit L1: %+v", info)
	}
	if second.DefaultModel != "model-a" {
		t.Fatalf("L1 hit content diverged, got %q", second.DefaultModel)
	}
	InvalidateUserConfigAssemblyCache()
	third, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L3Hit {
		t.Fatalf("unchanged file must hit L3 after pool clear: %+v", info)
	}
	if third.DefaultModel != "model-a" {
		t.Fatalf("L3 hit content diverged, got %q", third.DefaultModel)
	}
}

// TestTl2390DiskSaveFailureLeavesNoSilentStale(对照矩阵·写盘失败):L3 落盘
// 失败(cache 目录被同名普通文件占位 → MkdirAll 失败)不产生任何跨进程可
// 见的旧值——同进程 L1 照常命中;保存 B 后新值两条路径都可见,不存在静默
// 用旧模板覆盖新键。
func TestTl2390DiskSaveFailureLeavesNoSilentStale(t *testing.T) {
	assemblyTestReset(t)
	home := ReasonixHomeDir()
	blocker := filepath.Join(home, "cache", "config-assembly")
	if err := os.MkdirAll(filepath.Dir(blocker), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := assemblyTestWriteUserConfig(t, tl2390ConfigBody("model-a"))
	root := assemblyTestRoot(t)

	first, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if first.DefaultModel != "model-a" {
		t.Fatalf("build must observe file content, got %q", first.DefaultModel)
	}
	// 写盘失败 → 无磁盘快照;清池即重建,内容仍正确。
	InvalidateUserConfigAssemblyCache()
	second, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if info.L3Hit {
		t.Fatalf("disk save failed — no disk snapshot can exist: %+v", info)
	}
	if second.DefaultModel != "model-a" {
		t.Fatalf("rebuild after failed disk save diverged, got %q", second.DefaultModel)
	}
	// 保存 B(原入口)后,新值必须从两条路径都可见。
	if err := writeConfigFileResolved(path, tl2390ConfigBody("model-b"), configFilePerm(path)); err != nil {
		t.Fatal(err)
	}
	after, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if info.L1Hit || info.L3Hit {
		t.Fatalf("content change must rebuild even when disk save fails: %+v", info)
	}
	if after.DefaultModel != "model-b" {
		t.Fatalf("save must be visible after rebuild, got %q", after.DefaultModel)
	}
}

// TestTl2390ConsumedKeyMatchesFileKey(修复机制锚):「构建消费字节键」与
// 「文件当前字节键」对同一文件字节必须逐字节同源——键与模板共享同一输入
// 快照是发布门成立的机制基础。
func TestTl2390ConsumedKeyMatchesFileKey(t *testing.T) {
	assemblyTestReset(t)
	path := assemblyTestWriteUserConfig(t, tl2390ConfigBody("model-a"))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fileKey, _, err := userAssemblyCacheKey()
	if err != nil {
		t.Fatal(err)
	}
	consumedKey := userAssemblyCacheKeyForContent(userConfigLoadPath(), raw)
	if fileKey != consumedKey {
		t.Fatal("key(consumed bytes) must equal key(file bytes) for the same bytes")
	}
	if userAssemblyCacheKeyForContent(userConfigLoadPath(), append(raw, []byte("\n")...)) == fileKey {
		t.Fatal("changed bytes must change the consumed key")
	}
}
