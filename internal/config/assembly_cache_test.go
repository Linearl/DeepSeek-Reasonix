package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// tl1860 方案B 三层缓存测试面：
//   - golden 等价：新 boot loader 与旧路径（7 迁移 + LoadModelRuntimeSnapshot）
//     逐字段一致（含非导出状态，同包 DeepEqual）；
//   - L1：跨 root 共享 + 消费者隔离（对偶：人为原地改共享字段，断言必须红）；
//   - L2：project toml 合并/退役键迁移/全局键保护与旧路径一致；
//   - L3：键变自动重算 + 磁盘快照往返 + 损坏回退；
//   - 硬边界：resolvedAPIKey 等凭据绝不落盘。

// assemblyTestReset 清空 L1 池与 L3 磁盘槽，保证用例互不串味。
// assemblyTestReset binds THIS test to its own REASONIX_HOME and clears both
// cache layers. Call it ONCE per test (t.TempDir() mints a fresh directory per
// call — a second call would strand the test on an empty home); mid-test cache
// flushes use assemblyTestFlush.
func assemblyTestReset(t *testing.T) string {
	t.Helper()
	// 每用例独立 REASONIX_HOME：包级共享隔离 home 会被本组测试写入的
	// user config/LKG/凭据文件污染后续假设空配置的测试（TestLoadMergesMCPJSON
	// 判例）。独立 home 同时让装配缓存键天然按用例隔离。
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	assemblyTestFlush(t)
	t.Cleanup(func() {
		InvalidateUserConfigAssemblyCache()
	})
	return home
}

// assemblyTestFlush clears the L1 pool and the L3 disk slot without touching
// the test's REASONIX_HOME binding.
func assemblyTestFlush(t *testing.T) {
	t.Helper()
	InvalidateUserConfigAssemblyCache()
	if dir := userAssemblyDiskPath(); dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func assemblyTestWriteUserConfig(t *testing.T, body string) string {
	t.Helper()
	path := UserConfigPath()
	if path == "" {
		t.Fatal("user config path unavailable in isolated test state")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func assemblyTestRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		resolved = dir
	}
	return resolved
}

// bootAssemblyLegacyPath 是改动前的 boot config 段（boot.go:407-414 原样），
// 作为 golden 对照基准。
func bootAssemblyLegacyPath(t *testing.T, root string) *Config {
	t.Helper()
	// 迁移报错是旧 boot 的合法形态（坏配置 → 警告通知 + 继续跑），不 fatal。
	if _, err := MigrateLegacyIfNeededForRoot(root); err != nil {
		t.Logf("legacy migration error (boot would warn): %v", err)
	}
	if _, err := ApplyUserConfigUpgradesOnStartup(UserConfigPath()); err != nil {
		t.Logf("user upgrades error (boot would warn): %v", err)
	}
	for _, migrate := range []func(string) (bool, error){
		MigrateLegacyAgentStepLimitsForRoot,
		MigrateLegacyRedactToolOutputForRoot,
		MigrateLegacyMemoryCompilerForRoot,
		MigrateLegacyMultiThresholdCompactionForRoot,
	} {
		if _, err := migrate(root); err != nil {
			t.Logf("retired-key migration error (boot would warn): %v", err)
		}
	}
	MigrateLegacyMCPTiersForRoot(root)
	cfg, err := LoadModelRuntimeSnapshot(root)
	if err != nil {
		t.Fatalf("LoadModelRuntimeSnapshot: %v", err)
	}
	return cfg
}

func bootAssemblyDiff(t *testing.T, oldCfg, newCfg *Config) string {
	t.Helper()
	oldJSON, _ := json.Marshal(oldCfg)
	newJSON, _ := json.Marshal(newCfg)
	return fmt.Sprintf("exported state differs:\nold: %s\nnew: %s", oldJSON, newJSON)
}

// TestBootAssemblyGoldenEquivalentToLegacyPath：新三层路径与旧 boot 路径
// 在「user-only」「user+project」「project 带 providers/plugins」三态下
// 逐字段一致（含非导出字段）。
func TestBootAssemblyGoldenEquivalentToLegacyPath(t *testing.T) {
	scenarios := []struct {
		name        string
		userTOML    string
		projectTOML string
	}{
		{
			name: "user only",
			userTOML: `config_version = 9
default_model = "deepseek-flash"

[agent]
compact_ratio = 0.8
`,
		},
		{
			name: "user plus project overrides",
			userTOML: `config_version = 9
default_model = "deepseek-flash"

[[plugins]]
name = "user-mcp"
type = "stdio"
command = "echo"
`,
			projectTOML: `[agent]
compact_ratio = 0.9

[[plugins]]
name = "project-mcp"
type = "stdio"
command = "echo"

[[providers]]
name = "project-only"
kind = "openai"
base_url = "https://example.invalid"
model = "test-model"
api_key_env = "PROJECT_TEST_KEY"
`,
		},
		{
			name: "project shadows user provider",
			userTOML: `config_version = 9

[[providers]]
name = "shared"
kind = "openai"
base_url = "https://user.example.invalid"
model = "user-model"
api_key_env = "USER_TEST_KEY"

[[plugins]]
name = "shared-mcp"
type = "stdio"
command = "user-echo"
`,
			projectTOML: `[[providers]]
name = "shared"
kind = "openai"
base_url = "https://project.example.invalid"
model = "project-model"
api_key_env = "PROJECT_TEST_KEY"

[[plugins]]
name = "shared-mcp"
type = "stdio"
command = "project-echo"

[desktop]
provider_access = ["shared"]
`,
		},
	}

	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			assemblyTestReset(t)
			assemblyTestWriteUserConfig(t, scenario.userTOML)
			root := assemblyTestRoot(t)
			if scenario.projectTOML != "" {
				if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte(scenario.projectTOML), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			// 旧路径先行：迁移会重写文件（退役键剥离），新路径在剥离后的
			// 内容上重建——与真实 boot 升级后的稳态一致。
			oldCfg := bootAssemblyLegacyPath(t, root)
			assemblyTestFlush(t)
			newCfg, info, err := LoadBootRuntimeSnapshotForRoot(root)
			if err != nil {
				t.Fatalf("LoadBootRuntimeSnapshotForRoot: %v", err)
			}
			if info.L1Hit || info.L3Hit {
				t.Fatalf("expected cold build after reset, got l1_hit=%v l3_hit=%v", info.L1Hit, info.L3Hit)
			}
			if !reflect.DeepEqual(oldCfg, newCfg) {
				t.Fatalf("boot assembly diverged from legacy path: %s", bootAssemblyDiff(t, oldCfg, newCfg))
			}

			// 同内容二次装配（L1 命中）必须与旧路径仍逐字段一致。
			hitCfg, info2, err := LoadBootRuntimeSnapshotForRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			if !info2.L1Hit {
				t.Fatalf("expected L1 hit on identical rebuild, got %+v", info2)
			}
			if !reflect.DeepEqual(oldCfg, hitCfg) {
				t.Fatalf("L1-hit assembly diverged from legacy path: %s", bootAssemblyDiff(t, oldCfg, hitCfg))
			}
		})
	}
}

// TestBootAssemblyL1SharedAcrossRoots：同 user config、两个 root——第二个
// root 命中 L1；两个消费者深度隔离（对偶用例：人为原地改 A 的共享字段，
// B 的装配必须仍是原值——若实现共享了可变对象，本断言即红）。
func TestBootAssemblyL1SharedAcrossRoots(t *testing.T) {
	assemblyTestReset(t)
	assemblyTestWriteUserConfig(t, `config_version = 9

[[providers]]
name = "iso"
kind = "openai"
base_url = "https://iso.example.invalid"
model = "iso-model"
api_key_env = "ISO_TEST_KEY"
[providers.extra_body]
max_tokens = 4096
ratio = 0.5
nested = { deep = 7 }
`)
	rootA := assemblyTestRoot(t)
	rootB := assemblyTestRoot(t)

	cfgA, infoA, err := LoadBootRuntimeSnapshotForRoot(rootA)
	if err != nil {
		t.Fatal(err)
	}
	if infoA.L1Hit {
		t.Fatalf("first assembly must be a cold build: %+v", infoA)
	}
	genAfterBuild := UserConfigAssemblyGeneration()

	cfgB, infoB, err := LoadBootRuntimeSnapshotForRoot(rootB)
	if err != nil {
		t.Fatal(err)
	}
	if !infoB.L1Hit {
		t.Fatalf("second root must hit L1: %+v", infoB)
	}
	if UserConfigAssemblyGeneration() != genAfterBuild {
		t.Fatalf("L1 hit must not bump generation")
	}

	// 对偶（突变验证）：A 的深度字段原地改毒，B 必须零污染。
	cfgA.Providers[0].Name = "poisoned"
	cfgA.Providers[0].ExtraBody["max_tokens"] = "poisoned"
	cfgA.Agent.CompactRatio = 0.11
	if got := cfgB.Providers[0].Name; got != "iso" {
		t.Fatalf("B polluted through shared template: provider name = %q", got)
	}
	if got := cfgB.Providers[0].ExtraBody["max_tokens"]; got != int64(4096) {
		t.Fatalf("B polluted through shared template: extra_body.max_tokens = %v (%T)", got, got)
	}
	if cfgB.Agent.CompactRatio != 0.8 {
		t.Fatalf("B polluted through shared template: compact_ratio = %v", cfgB.Agent.CompactRatio)
	}
}

// TestBootAssemblyInvalidationBroadcast：失效广播递增 generation 并清池。
func TestBootAssemblyInvalidationBroadcast(t *testing.T) {
	assemblyTestReset(t)
	before := UserConfigAssemblyGeneration()
	InvalidateUserConfigAssemblyCache()
	if after := UserConfigAssemblyGeneration(); after != before+1 {
		t.Fatalf("invalidation must bump generation: %d -> %d", before, after)
	}
}

// TestBootAssemblyKeyChangeRebuilds：user config 内容变 → 新键 → 冷重建，
// 新内容可见。
func TestBootAssemblyKeyChangeRebuilds(t *testing.T) {
	assemblyTestReset(t)
	path := assemblyTestWriteUserConfig(t, `config_version = 9
default_model = "deepseek-flash"
`)
	root := assemblyTestRoot(t)
	first, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if first.DefaultModel != "deepseek-flash" {
		t.Fatalf("unexpected first default_model %q", first.DefaultModel)
	}
	keyBefore, _, err := userAssemblyCacheKey()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(`config_version = 9
default_model = "deepseek-pro"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	keyAfter, _, err := userAssemblyCacheKey()
	if err != nil {
		t.Fatal(err)
	}
	if keyBefore == keyAfter {
		t.Fatal("content change must change the assembly cache key")
	}

	second, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if info.L1Hit || info.L3Hit {
		t.Fatalf("content change must rebuild: %+v", info)
	}
	if second.DefaultModel != "deepseek-pro" {
		t.Fatalf("rebuilt config must observe new content, got default_model %q", second.DefaultModel)
	}
}

// TestBootAssemblyL3DiskRoundTripAndRecovery：L3 落盘 → 清池 → 磁盘命中
// 等价冷建；磁盘快照损坏 → 静默回退冷建。
func TestBootAssemblyL3DiskRoundTripAndRecovery(t *testing.T) {
	assemblyTestReset(t)
	assemblyTestWriteUserConfig(t, `config_version = 9
default_model = "deepseek-flash"
`)
	root := assemblyTestRoot(t)
	cold, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := userAssemblyCacheKey()
	if err != nil {
		t.Fatal(err)
	}
	diskPath := filepath.Join(userAssemblyDiskPath(), key+".json")
	if _, err := os.Stat(diskPath); err != nil {
		t.Fatalf("L3 snapshot must be written on cold build: %v", err)
	}

	// 清池 → 磁盘命中。
	InvalidateUserConfigAssemblyCache()
	fromDisk, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L3Hit || info.L1Hit {
		t.Fatalf("expected disk hit after pool clear: %+v", info)
	}
	if !reflect.DeepEqual(cold, fromDisk) {
		t.Fatalf("disk-hit assembly diverged from cold build: %s", bootAssemblyDiff(t, cold, fromDisk))
	}

	// 损坏快照 → 回退冷建不报错。
	if err := os.WriteFile(diskPath, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	InvalidateUserConfigAssemblyCache()
	recovered, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatalf("corrupt disk snapshot must fall back to rebuild: %v", err)
	}
	if info.L3Hit {
		t.Fatalf("corrupt snapshot must not report disk hit: %+v", info)
	}
	if !reflect.DeepEqual(cold, recovered) {
		t.Fatalf("rebuild after corrupt snapshot diverged: %s", bootAssemblyDiff(t, cold, recovered))
	}
}

// TestBootAssemblyCredentialsNeverOnDisk（硬边界）：凭据值出现在解析结果
// 里、但绝不出现在 L1 模板与 L3 磁盘快照中。
func TestBootAssemblyCredentialsNeverOnDisk(t *testing.T) {
	assemblyTestReset(t)
	secret := "sk-boundary-test-7f3a9c2e1d"
	// 凭据解析源是 Reasonix 全局凭据文件（storedCredentialValue 只读该文件，
	// 不读进程 env），与生产形态一致。
	credsPath := UserCredentialsPath()
	if credsPath == "" {
		t.Fatal("credentials path unavailable in isolated test state")
	}
	if err := os.MkdirAll(filepath.Dir(credsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(credsPath, []byte("BOUNDARY_TEST_KEY="+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assemblyTestWriteUserConfig(t, `config_version = 9

[[providers]]
name = "boundary"
kind = "openai"
base_url = "https://boundary.example.invalid"
model = "boundary-model"
api_key_env = "BOUNDARY_TEST_KEY"
`)
	root := assemblyTestRoot(t)
	cfg, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Providers) != 1 {
		t.Fatalf("expected exactly the boundary provider, got %d", len(cfg.Providers))
	}
	if got := cfg.Providers[0].APIKey(); got != secret {
		t.Fatalf("credential must resolve at boot for the consumer, got %q", got)
	}
	if !cfg.Providers[0].credentialsFrozen {
		t.Fatal("boot snapshot must freeze provider credentials")
	}

	// L3 磁盘快照零凭据。
	key, _, err := userAssemblyCacheKey()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(userAssemblyDiskPath(), key+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), secret) {
		t.Fatal("HARD BOUNDARY VIOLATION: resolved credential leaked into the disk snapshot")
	}

	// L1 模板零凭据：清池→磁盘命中→新消费者仍现场解析，而模板再消费链上
	// 的另一实例凭据独立解析（不依赖落盘值）。
	InvalidateUserConfigAssemblyCache()
	again, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L3Hit {
		t.Fatalf("expected disk hit: %+v", info)
	}
	if got := again.Providers[0].APIKey(); got != secret {
		t.Fatalf("credential must re-resolve on the disk-hit path, got %q", got)
	}

	// 凭据撤销后（凭据文件移除），磁盘命中路径不再持有旧值——证明凭据
	// 从未随缓存走。
	if err := os.Remove(credsPath); err != nil {
		t.Fatal(err)
	}
	revoked, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := revoked.Providers[0].APIKey(); got == secret {
		t.Fatal("revoked credential must not survive via any cache layer")
	}
}

// TestBootAssemblyExtraBodyInt64RoundTrip：ExtraBody 数字经 L1/L3 往返保持
// TOML 解码形态（int64 不是 float64/json.Number）。
func TestBootAssemblyExtraBodyInt64RoundTrip(t *testing.T) {
	assemblyTestReset(t)
	assemblyTestWriteUserConfig(t, `config_version = 9

[[providers]]
name = "numbers"
kind = "openai"
base_url = "https://numbers.example.invalid"
model = "numbers-model"
api_key_env = "NUMBERS_TEST_KEY"
[providers.extra_body]
max_tokens = 4096
big = 9223372036854775807
ratio = 0.5
nested = { deep = 3 }
`)
	root := assemblyTestRoot(t)
	cfg, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	extra := cfg.Providers[0].ExtraBody
	if got := extra["max_tokens"]; got != int64(4096) {
		t.Fatalf("max_tokens must round-trip as int64, got %v (%T)", got, got)
	}
	if got := extra["big"]; got != int64(9223372036854775807) {
		t.Fatalf("int64 max must round-trip exactly, got %v (%T)", got, got)
	}
	if got, ok := extra["ratio"].(float64); !ok || got != 0.5 {
		t.Fatalf("float must round-trip as float64, got %v (%T)", extra["ratio"], extra["ratio"])
	}
	nested, ok := extra["nested"].(map[string]any)
	if !ok {
		t.Fatalf("nested table must stay a map, got %T", extra["nested"])
	}
	if got := nested["deep"]; got != int64(3) {
		t.Fatalf("nested int must round-trip as int64, got %v (%T)", got, got)
	}

	// L3 往返后同样保持。
	InvalidateUserConfigAssemblyCache()
	fromDisk, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := fromDisk.Providers[0].ExtraBody["max_tokens"]; got != int64(4096) {
		t.Fatalf("disk round-trip must keep int64, got %v (%T)", got, got)
	}
}

// TestBootAssemblyCredentialsStoreEnvOverride：环境强制 credentials_store
// 在 L1 命中路径上也生效（进程环境状态不进模板）。
func TestBootAssemblyCredentialsStoreEnvOverride(t *testing.T) {
	assemblyTestReset(t)
	assemblyTestWriteUserConfig(t, "config_version = 9\n")
	root := assemblyTestRoot(t)
	if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_CREDENTIALS_STORE", "keyring")
	cfg, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L1Hit {
		t.Fatalf("expected L1 hit: %+v", info)
	}
	if cfg.CredentialsStore != CredentialsStoreKeyring {
		t.Fatalf("env override must win on cached path, got %q", cfg.CredentialsStore)
	}
}

// TestBootAssemblyRetiredKeysMigratedOncePerVersion：退役键在 user 文件由
// L1 迁移剥离、在 project 文件由 L2 剥离；文件落盘形态与旧路径一致。
func TestBootAssemblyRetiredKeysMigratedOncePerVersion(t *testing.T) {
	assemblyTestReset(t)
	userPath := assemblyTestWriteUserConfig(t, `config_version = 9

[agent]
max_steps = 12
compact_ratio = 0.8
`)
	root := assemblyTestRoot(t)
	projectPath := filepath.Join(root, "reasonix.toml")
	if err := os.WriteFile(projectPath, []byte(`[secrets]
redact_tool_output = true
`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
		t.Fatal(err)
	}
	userAfter, err := os.ReadFile(userPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(userAfter), "max_steps") {
		t.Fatalf("user file must be stripped of retired keys, got:\n%s", userAfter)
	}
	projectAfter, err := os.ReadFile(projectPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(projectAfter), "redact_tool_output") {
		t.Fatalf("project file must be stripped by the L2 pass, got:\n%s", projectAfter)
	}

	// 迁移改写文件 → 键变；首启已按改写后的内容缓存（entry 按新键落位），
	// 下一次 boot 命中新键——升级首启即完成预热，不再多付一次重建。
	_, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if !info.L1Hit {
		t.Fatalf("second boot after migration must hit the L1 entry cached under the post-strip key: %+v", info)
	}
}

// TestBootAssemblyProjectDefaultModelRestore：project default_model 不可解
// 析时回退 user 值并告警（键覆盖语义与旧路径一致）。
func TestBootAssemblyProjectDefaultModelRestore(t *testing.T) {
	assemblyTestReset(t)
	assemblyTestWriteUserConfig(t, `config_version = 9
default_model = "deepseek-flash"
`)
	root := assemblyTestRoot(t)
	if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte(`default_model = "missing-provider/missing-model"
`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DefaultModel != "deepseek-flash" {
		t.Fatalf("unresolvable project default_model must restore the user value, got %q", cfg.DefaultModel)
	}
	if cfg.IgnoredProjectDefaultModel() == "" {
		t.Fatal("ignored project default model must be reported")
	}
}

// TestBootAssemblyLKGFallbackEquivalent：user config 损坏时走 LKG 快照回退，
// 新旧路径逐字段一致；原始坏文件保持不动。
func TestBootAssemblyLKGFallbackEquivalent(t *testing.T) {
	assemblyTestReset(t)
	home := ReasonixHomeDir()
	if home == "" {
		t.Fatal("isolated home unavailable")
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[broken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lkgDir := filepath.Join(home, "repair")
	if err := os.MkdirAll(lkgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LastKnownGoodConfigPath(), []byte("default_model = \"from-lkg\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := assemblyTestRoot(t)

	oldCfg := bootAssemblyLegacyPath(t, root)
	assemblyTestFlush(t)
	newCfg, _, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatalf("LoadBootRuntimeSnapshotForRoot: %v", err)
	}
	if !reflect.DeepEqual(oldCfg, newCfg) {
		t.Fatalf("LKG fallback diverged from legacy path: %s", bootAssemblyDiff(t, oldCfg, newCfg))
	}
	if newCfg.DefaultModel != "from-lkg" {
		t.Fatalf("LKG default_model = %q, want from-lkg", newCfg.DefaultModel)
	}
	if !newCfg.HasLoadWarnings() {
		t.Fatal("LKG fallback must carry a load warning")
	}
	// 原始坏文件不动。
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil || string(raw) != "[broken\n" {
		t.Fatalf("original broken config was rewritten: %q err=%v", raw, err)
	}
}
