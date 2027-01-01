package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func timingNow() time.Time                { return time.Now() }
func timingSinceMS(start time.Time) int64 { return time.Since(start).Milliseconds() }

// tl1860 收益校准面。三条读数对照：
//   - BenchmarkBootAssemblyLegacy：旧路径（7 迁移 + LoadModelRuntimeSnapshot）
//   - BenchmarkBootAssemblyCold：新路径冷建（=L1 build + L3 落盘）
//   - BenchmarkBootAssemblyL1Warm：新路径 L1 命中（同进程多项目稳态）
//   - BenchmarkBootAssemblyL3Warm：新进程首启的磁盘命中形态
// 真机 8.2s 基线的对照由打点行（"config: boot assembly"）在装机验收时读。

// benchUserConfig 生成 ~76KB 量级的多 provider 配置（贴近真实 config 体量：
// 20261205 实测用户 config.toml ≈76KB）。
func benchUserConfig(providerCount int) string {
	var b strings.Builder
	b.WriteString("config_version = 9\n")
	b.WriteString("default_model = \"deepseek-flash\"\n\n[agent]\ncompact_ratio = 0.8\n\n")
	for i := 0; i < providerCount; i++ {
		fmt.Fprintf(&b, `[[providers]]
name = "bench-provider-%03d"
kind = "openai"
base_url = "https://bench-%03d.example.invalid/v1"
model = "bench-model-%03d"
api_key_env = "BENCH_KEY_%03d"
context_window = 1000000
billing_currency = "USD"
billing_mode = "payg"
supported_efforts = ["low", "high"]
default_effort = "high"

[providers.extra_body]
max_tokens = 8192
temperature = 0.7

`, i, i, i, i)
	}
	return b.String()
}

func benchReset(t *testing.T) {
	t.Helper()
	InvalidateUserConfigAssemblyCache()
	if dir := userAssemblyDiskPath(); dir != "" {
		_ = os.RemoveAll(dir)
	}
	t.Cleanup(func() {
		InvalidateUserConfigAssemblyCache()
		if dir := userAssemblyDiskPath(); dir != "" {
			_ = os.RemoveAll(dir)
		}
	})
}

func benchSetup(b *testing.B, providerCount int) string {
	b.Helper()
	// 独立 home（同 assemblyTestReset 口径）：基准写真实 UserConfigPath 会
	// 污染同二进制内其他测试。
	b.Setenv("REASONIX_HOME", b.TempDir())
	path := UserConfigPath()
	if path == "" {
		b.Fatal("user config path unavailable")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(benchUserConfig(providerCount)), 0o600); err != nil {
		b.Fatal(err)
	}
	root := b.TempDir()
	return root
}

func BenchmarkBootAssemblyLegacy(b *testing.B) {
	root := benchSetup(b, 40)
	InvalidateUserConfigAssemblyCache()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		InvalidateUserConfigAssemblyCache()
		if _, err := MigrateLegacyIfNeededForRoot(root); err != nil {
			b.Fatal(err)
		}
		if _, err := ApplyUserConfigUpgradesOnStartup(UserConfigPath()); err != nil {
			b.Fatal(err)
		}
		for _, migrate := range []func(string) (bool, error){
			MigrateLegacyAgentStepLimitsForRoot,
			MigrateLegacyRedactToolOutputForRoot,
			MigrateLegacyMemoryCompilerForRoot,
			MigrateLegacyMultiThresholdCompactionForRoot,
		} {
			if _, err := migrate(root); err != nil {
				b.Fatal(err)
			}
		}
		MigrateLegacyMCPTiersForRoot(root)
		if _, err := LoadModelRuntimeSnapshot(root); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBootAssemblyCold(b *testing.B) {
	root := benchSetup(b, 40)
	clearAssemblyCacheAll()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// 真冷口径：池与 L3 磁盘槽都清（首次装升级后的形态）。
		clearAssemblyCacheAll()
		if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
			b.Fatal(err)
		}
	}
}

func clearAssemblyCacheAll() {
	InvalidateUserConfigAssemblyCache()
	if dir := userAssemblyDiskPath(); dir != "" {
		_ = os.RemoveAll(dir)
	}
}

func BenchmarkBootAssemblyL1Warm(b *testing.B) {
	root := benchSetup(b, 40)
	if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBootAssemblyL3Warm(b *testing.B) {
	root := benchSetup(b, 40)
	if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		InvalidateUserConfigAssemblyCache() // 模拟新进程：池冷，走 L3
		if _, _, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
			b.Fatal(err)
		}
	}
}

// TestBootAssemblyTimingProbe 真机校准探针：REASONIX_BENCH_CONFIG 指向真实
// config 时输出旧/新路径对照读数（CI 未设 env 时跳过——同
// bench_settings_load_test.go 口径，非静默 SKIP）。
func TestBootAssemblyTimingProbe(t *testing.T) {
	if os.Getenv("REASONIX_BENCH_CONFIG") == "" {
		t.Skip("REASONIX_BENCH_CONFIG not set")
	}
	root := "."
	start := timingNow()
	InvalidateUserConfigAssemblyCache()
	old := bootAssemblyLegacyPath(t, root)
	legacyMS := timingSinceMS(start)

	start = timingNow()
	InvalidateUserConfigAssemblyCache()
	if _, info, err := LoadBootRuntimeSnapshotForRoot(root); err != nil {
		t.Fatal(err)
	} else {
		t.Logf("cold: build=%dms l2=%dms creds=%dms total=%dms key=%s", info.BuildMS, info.L2MS, info.CredsMS, info.TotalMS, info.KeyPrefix)
	}
	coldMS := timingSinceMS(start)

	start = timingNow()
	warm, info, err := LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	warmMS := timingSinceMS(start)
	_ = old
	_ = warm
	t.Logf("legacy=%dms cold=%dms l1_warm=%dms (l1_hit=%v)", legacyMS, coldMS, warmMS, info.L1Hit)
}
