package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

func TestSetNetworkRejectsIncompleteCustomProxy(t *testing.T) {
	c := Default()
	if err := c.SetNetwork(NetworkConfig{ProxyMode: "custom"}); err == nil {
		t.Fatal("custom proxy without server/port should be rejected")
	}
}

func TestEffortCapabilityCustomSupportedEfforts(t *testing.T) {
	e := &ProviderEntry{
		Name:             "custom",
		Kind:             "openai",
		BaseURL:          "https://example.com",
		SupportedEfforts: []string{"low", "medium", "high"},
		DefaultEffort:    "high",
	}
	cap := EffortCapabilityForEntry(e)
	if !cap.Supported {
		t.Fatalf("expected supported, got %+v", cap)
	}
	wantLevels := []string{"auto", "low", "medium", "high"}
	if len(cap.Levels) != len(wantLevels) {
		t.Fatalf("levels = %v, want %v", cap.Levels, wantLevels)
	}
	for i, l := range wantLevels {
		if cap.Levels[i] != l {
			t.Errorf("levels[%d] = %q, want %q", i, cap.Levels[i], l)
		}
	}
	if cap.Default != "high" {
		t.Errorf("default = %q, want high", cap.Default)
	}
}

func TestEffortCapabilityUsesKnownModelRegistry(t *testing.T) {
	e := &ProviderEntry{
		Name:    "deepseek-proxy",
		Kind:    "openai",
		BaseURL: "https://proxy.example.com/v1",
		Model:   "deepseek-v4-flash",
	}
	cap := EffortCapabilityForEntry(e)
	if !cap.Supported {
		t.Fatalf("deepseek model behind proxy should expose effort, got %+v", cap)
	}
	wantLevels := []string{"auto", "disabled", "low", "high", "max"}
	if len(cap.Levels) != len(wantLevels) {
		t.Fatalf("levels = %v, want %v", cap.Levels, wantLevels)
	}
	for i, want := range wantLevels {
		if cap.Levels[i] != want {
			t.Fatalf("levels[%d] = %q, want %q", i, cap.Levels[i], want)
		}
	}
	if cap.Default != "high" {
		t.Fatalf("default = %q, want high", cap.Default)
	}
	if protocol := ReasoningProtocolForEntry(e); protocol != ReasoningProtocolDeepSeek {
		t.Fatalf("protocol = %q, want deepseek", protocol)
	}
	if got, err := NormalizeEffort(e, "max"); err != nil || got != "max" {
		t.Fatalf("NormalizeEffort(max) = %q/%v, want max/nil", got, err)
	}
	if got, err := NormalizeEffort(e, "low"); err != nil || got != "low" {
		t.Fatalf("NormalizeEffort(low) = %q/%v, want low/nil", got, err)
	}
}

func TestReasoningProtocolOverrideControlsEffortCapability(t *testing.T) {
	e := &ProviderEntry{
		Name:              "deepseek-proxy",
		Kind:              "openai",
		BaseURL:           "https://proxy.example.com/v1",
		Model:             "deepseek-v4-flash",
		ReasoningProtocol: "none",
	}
	if cap := EffortCapabilityForEntry(e); cap.Supported {
		t.Fatalf("reasoning_protocol=none should disable effort, got %+v", cap)
	}
	if protocol := ReasoningProtocolForEntry(e); protocol != ReasoningProtocolNone {
		t.Fatalf("protocol = %q, want none", protocol)
	}
	if _, err := NormalizeEffort(e, "max"); err == nil {
		t.Fatal("NormalizeEffort should reject effort when reasoning_protocol=none")
	}

	e.ReasoningProtocol = "openai"
	cap := EffortCapabilityForEntry(e)
	if !cap.Supported {
		t.Fatalf("reasoning_protocol=openai should expose OpenAI effort levels, got %+v", cap)
	}
	// tl1538: the generic OpenAI protocol exposes the documented union across
	// model generations instead of the old four-tier menu.
	wantLevels := []string{"auto", "none", "minimal", "low", "medium", "high", "xhigh", "max"}
	if len(cap.Levels) != len(wantLevels) {
		t.Fatalf("levels = %v, want %v", cap.Levels, wantLevels)
	}
	for i, want := range wantLevels {
		if cap.Levels[i] != want {
			t.Fatalf("levels[%d] = %q, want %q", i, cap.Levels[i], want)
		}
	}
	if _, err := NormalizeEffort(e, "max"); err != nil {
		t.Fatalf("OpenAI reasoning_protocol should accept max (tl1538 union), got %v", err)
	}
	// "ultra" stays MiMo-exclusive and outside the generic union.
	if _, err := NormalizeEffort(e, "ultra"); err == nil {
		t.Fatal("OpenAI reasoning_protocol should reject ultra")
	}
	if got, err := NormalizeEffort(e, "medium"); err != nil || got != "medium" {
		t.Fatalf("NormalizeEffort(medium) = %q/%v, want medium/nil", got, err)
	}
}

func TestNormalizeEffortCustomSupportedEfforts(t *testing.T) {
	e := &ProviderEntry{
		Name:             "custom",
		Kind:             "openai",
		BaseURL:          "https://example.com",
		SupportedEfforts: []string{"low", "medium", "high"},
	}
	for in, want := range map[string]string{"auto": "", "low": "low", "MEDIUM": "medium", "high": "high"} {
		got, err := NormalizeEffort(e, in)
		if err != nil || got != want {
			t.Fatalf("NormalizeEffort(%q) = %q/%v, want %q/nil", in, got, err, want)
		}
	}
	for _, bad := range []string{"max", "xhigh", "", "  "} {
		if _, err := NormalizeEffort(e, bad); err == nil {
			t.Errorf("NormalizeEffort(%q) should be rejected", bad)
		}
	}
}

func TestNormalizeEffortCustomDefaultEffort(t *testing.T) {
	e := &ProviderEntry{
		Name:             "custom",
		Kind:             "openai",
		BaseURL:          "https://example.com",
		SupportedEfforts: []string{"low", "medium", "high"},
		DefaultEffort:    "xhigh", // not in the list — must fall back to the first level
	}
	cap := EffortCapabilityForEntry(e)
	if cap.Default != "low" {
		t.Fatalf("default = %q, want low (first of supported_efforts)", cap.Default)
	}
	// Omitting DefaultEffort also falls back to the first level.
	e2 := *e
	e2.DefaultEffort = ""
	if cap := EffortCapabilityForEntry(&e2); cap.Default != "low" {
		t.Errorf("empty default = %q, want low", cap.Default)
	}
	// /effort auto still maps to "" regardless of DefaultEffort.
	if got, err := NormalizeEffort(e, "auto"); err != nil || got != "" {
		t.Fatalf("NormalizeEffort(auto) = %q/%v, want empty/nil", got, err)
	}
	e.Effort = "auto"
	if got := EffectiveEffort(e); got != "low" {
		t.Fatalf("stored auto should fall through to default_effort, got %q", got)
	}
	e.Effort = "high"
	if got := EffectiveEffort(e); got != "high" {
		t.Fatalf("explicit effort should win over default_effort, got %q", got)
	}
}

func TestNormalizeEffortCustomLevelsCaseInsensitive(t *testing.T) {
	e := &ProviderEntry{
		Name:             "custom",
		Kind:             "openai",
		BaseURL:          "https://example.com",
		SupportedEfforts: []string{"Low", "MEDIUM", "medium", "auto", " "},
		DefaultEffort:    "MEDIUM",
	}
	cap := EffortCapabilityForEntry(e)
	wantLevels := []string{"auto", "low", "medium"}
	if len(cap.Levels) != len(wantLevels) {
		t.Fatalf("levels = %v, want %v", cap.Levels, wantLevels)
	}
	for i, want := range wantLevels {
		if cap.Levels[i] != want {
			t.Fatalf("levels[%d] = %q, want %q", i, cap.Levels[i], want)
		}
	}
	if cap.Default != "medium" {
		t.Fatalf("default = %q, want medium", cap.Default)
	}
	got, err := NormalizeEffort(e, "MEDIUM")
	if err != nil || got != "medium" {
		t.Fatalf("NormalizeEffort(MEDIUM) = %q/%v, want medium/nil", got, err)
	}
	if got := EffectiveEffort(e); got != "medium" {
		t.Fatalf("EffectiveEffort = %q, want medium", got)
	}
}

func TestUpsertProviderNormalizesCustomEffortFields(t *testing.T) {
	c := &Config{}
	if err := c.UpsertProvider(ProviderEntry{
		Name:              "custom",
		Kind:              "openai",
		BaseURL:           "https://example.com",
		Model:             "m",
		Effort:            " HIGH ",
		ReasoningProtocol: " OPENAI ",
		SupportedEfforts:  []string{"Low", "MEDIUM", "medium", "auto"},
		DefaultEffort:     " LOW ",
	}); err != nil {
		t.Fatalf("UpsertProvider: %v", err)
	}
	got, _ := c.Provider("custom")
	if got.Effort != "high" || got.DefaultEffort != "low" {
		t.Fatalf("effort/default = %q/%q, want high/low", got.Effort, got.DefaultEffort)
	}
	if got.ReasoningProtocol != "openai" {
		t.Fatalf("reasoning_protocol = %q, want openai", got.ReasoningProtocol)
	}
	wantSupported := []string{"low", "medium"}
	if len(got.SupportedEfforts) != len(wantSupported) {
		t.Fatalf("supported_efforts = %v, want %v", got.SupportedEfforts, wantSupported)
	}
	for i, want := range wantSupported {
		if got.SupportedEfforts[i] != want {
			t.Fatalf("supported_efforts[%d] = %q, want %q", i, got.SupportedEfforts[i], want)
		}
	}
}

func TestEffortCapabilityEmptySupportedEffortsNotConfigurable(t *testing.T) {
	// A plain OpenAI-compatible gateway with no built-in heuristic and no
	// supported_efforts: /effort must reject. (MiMo/Zhipu etc. auto-detect by
	// host, so use a genuinely neutral endpoint.)
	e := &ProviderEntry{
		Name:    "custom-gateway",
		Kind:    "openai",
		BaseURL: "https://api.example-gateway.com/v1",
		Model:   "my-model",
	}
	if cap := EffortCapabilityForEntry(e); cap.Supported {
		t.Fatalf("neutral provider without SupportedEfforts should not be configurable, got %+v", cap)
	}
	if _, err := NormalizeEffort(e, "high"); err == nil {
		t.Fatal("NormalizeEffort should reject level for unsupported provider")
	}
	// `supported_efforts = []` (empty slice) is treated like nil — the v2 design
	// has no way to opt out of the built-in heuristic; users either configure
	// levels or leave the field unset.
	e2 := *e
	e2.SupportedEfforts = []string{}
	if cap := EffortCapabilityForEntry(&e2); cap.Supported {
		t.Fatalf("empty supported_efforts should also fall through to the heuristic, got %+v", cap)
	}
}

func TestWriteFilePreservesSymlinkToWritableTarget(t *testing.T) {
	home := t.TempDir()
	targetDir := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	target := filepath.Join(targetDir, "target.toml")
	link := UserConfigPath()
	if err := os.WriteFile(target, []byte("default_model = \"old\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	cfg := Default()
	cfg.DefaultModel = "deepseek-pro"
	if err := cfg.WriteFile(link); err != nil {
		t.Fatalf("WriteFile through symlink: %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("WriteFile replaced the config symlink")
	}
	var persisted Config
	if _, err := toml.DecodeFile(target, &persisted); err != nil {
		t.Fatalf("decode target: %v", err)
	}
	if persisted.DefaultModel != "deepseek-pro" {
		t.Fatalf("target default_model = %q, want deepseek-pro", persisted.DefaultModel)
	}
}

func TestSaveToPreservesMultiLevelSymlinkChain(t *testing.T) {
	home := t.TempDir()
	targetDir := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	target := filepath.Join(targetDir, "target.toml")
	first := filepath.Join(targetDir, "first.toml")
	second := UserConfigPath()
	if err := os.WriteFile(target, []byte("default_model = \"old\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, first); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if err := os.Symlink(first, second); err != nil {
		t.Skipf("symlink chains are unavailable: %v", err)
	}

	resolvedTarget, err := filepath.EvalSymlinks(target)
	if err != nil {
		t.Fatal(err)
	}
	got, err := resolveConfigAccessPath(second, true)
	if err != nil {
		t.Fatalf("resolveConfigAccessPath(second): %v", err)
	}
	if got != resolvedTarget {
		t.Fatalf("resolveConfigAccessPath(second) = %q, want %q", got, resolvedTarget)
	}

	cfg := Default()
	cfg.DefaultModel = "deepseek-pro"
	if err := cfg.SaveTo(second); err != nil {
		t.Fatalf("SaveTo through symlink chain: %v", err)
	}
	for name, path := range map[string]string{"first": first, "second": second} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatalf("Lstat(%s): %v", name, err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("SaveTo replaced the %s symlink", name)
		}
	}
	var persisted Config
	if _, err := toml.DecodeFile(target, &persisted); err != nil {
		t.Fatalf("decode target: %v", err)
	}
	if persisted.DefaultModel != "deepseek-pro" {
		t.Fatalf("target default_model = %q, want deepseek-pro", persisted.DefaultModel)
	}
}

// makeDirReadOnly makes a directory non-writable using the platform's real
// permission mechanism. Windows directory read-only attributes do not block
// writes, so the test must use an ACL there.
func makeDirReadOnly(dir string) (func(), error) {
	if runtime.GOOS == "windows" {
		const everyoneSID = "*S-1-1-0"
		if err := exec.Command("icacls", dir, "/deny", everyoneSID+":(W)").Run(); err != nil {
			return nil, fmt.Errorf("icacls /deny: %w", err)
		}
		return func() {
			_ = exec.Command("icacls", dir, "/remove:d", everyoneSID).Run()
		}, nil
	}

	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		return nil, err
	}
	return func() { _ = os.Chmod(dir, info.Mode().Perm()) }, nil
}

func TestSaveToUnwritableUserSymlinkTargetPreservesLink(t *testing.T) {
	home := t.TempDir()
	targetDir := filepath.Join(t.TempDir(), "readonly")
	t.Setenv("REASONIX_HOME", home)
	target := filepath.Join(targetDir, "target.toml")
	link := UserConfigPath()
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("default_model = \"old\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	cleanup, err := makeDirReadOnly(targetDir)
	if err != nil {
		t.Fatalf("make target directory read-only: %v", err)
	}
	t.Cleanup(cleanup)

	cfg := Default()
	cfg.DefaultModel = "deepseek-pro"
	if err := cfg.SaveTo(link); err == nil {
		t.Fatal("SaveTo through symlink with unwritable target unexpectedly succeeded")
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("failed target write replaced the user config symlink")
	}
	var persisted Config
	if _, err := toml.DecodeFile(target, &persisted); err != nil {
		t.Fatalf("decode unchanged target config: %v", err)
	}
	if persisted.DefaultModel != "old" {
		t.Fatalf("failed write changed target default_model to %q", persisted.DefaultModel)
	}
}

func TestSaveToBrokenUserSymlinkFailsAndPreservesLink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	link := UserConfigPath()
	missingTarget := filepath.Join(t.TempDir(), "missing", "target.toml")
	if err := os.Symlink(missingTarget, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	cfg := Default()
	cfg.DefaultModel = "deepseek-pro"
	if err := cfg.SaveTo(link); err == nil {
		t.Fatal("SaveTo through broken user symlink unexpectedly succeeded")
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("failed write replaced the broken user config symlink")
	}
}

func TestSaveToProjectSymlinkOutsideRootFailsWithoutReadingOrReplacing(t *testing.T) {
	project := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "target.toml")
	link := filepath.Join(project, "reasonix.toml")
	const sentinel = "private_token = \"must-not-be-copied\"\n"
	if err := os.WriteFile(target, []byte(sentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}
	if _, err := LoadForRootReadOnly(project); err == nil {
		t.Fatal("LoadForRootReadOnly accepted a project config symlink outside root")
	}

	cfg := Default()
	cfg.DefaultModel = "deepseek-pro"
	if err := cfg.SaveTo(link); err == nil {
		t.Fatal("SaveTo through project symlink outside root unexpectedly succeeded")
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("failed project config write replaced the external symlink")
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != sentinel {
		t.Fatalf("project config write changed outside target:\n%s", got)
	}
}

func TestProjectConfigSymlinkWithinRootLoadsAndSavesTarget(t *testing.T) {
	project := t.TempDir()
	targetDir := filepath.Join(project, "config")
	target := filepath.Join(targetDir, "reasonix.toml")
	link := filepath.Join(project, "reasonix.toml")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("default_model = \"deepseek-pro\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("config", "reasonix.toml"), link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	loaded, err := LoadForRootReadOnly(project)
	if err != nil {
		t.Fatalf("LoadForRootReadOnly through internal symlink: %v", err)
	}
	if loaded.DefaultModel != "deepseek-pro" {
		t.Fatalf("loaded default_model = %q, want deepseek-pro", loaded.DefaultModel)
	}
	loaded.Agent.Temperature = 0.42
	if err := loaded.SaveTo(link); err != nil {
		t.Fatalf("SaveTo through internal project symlink: %v", err)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("SaveTo replaced an internal project config symlink")
	}
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "temperature = 0.42") {
		t.Fatalf("internal symlink target was not updated:\n%s", raw)
	}
}

func TestBrokenProjectConfigSymlinkFailsLoadAndSave(t *testing.T) {
	project := t.TempDir()
	link := filepath.Join(project, "reasonix.toml")
	if err := os.Symlink(filepath.Join("missing", "reasonix.toml"), link); err != nil {
		t.Skipf("symlinks are unavailable: %v", err)
	}

	if _, err := LoadForRootReadOnly(project); err == nil {
		t.Fatal("LoadForRootReadOnly accepted a broken project config symlink")
	}
	cfg := Default()
	cfg.DefaultModel = "deepseek-pro"
	if err := cfg.SaveTo(link); err == nil {
		t.Fatal("SaveTo accepted a broken project config symlink")
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatal("failed operations replaced the broken project config symlink")
	}
}
