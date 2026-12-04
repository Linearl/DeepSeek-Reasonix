package boot

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/plugin"
)

// v1.20+ removes product Safe Mode. REASONIX_SAFE_MODE no longer changes boot
// behavior; these tests pin that the normal tool/plugin surface stays available.

func TestBuildIgnoresSafeModeEnvForTools(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	t.Setenv("REASONIX_SAFE_MODE", "1")

	ctrl, err := Build(context.Background(), Options{
		SessionDir: filepath.Join(t.TempDir(), "sessions"),
		TokenMode:  TokenModeFull,
		Sink:       event.Discard,
	})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range ctrl.AllToolContractEntries() {
		names[e.Name] = true
	}
	ctrl.Close()
	for _, name := range []string{"install_source", "run_skill", "read_skill", "use_capability"} {
		if !names[name] {
			t.Fatalf("REASONIX_SAFE_MODE must not strip %s from the capability registry", name)
		}
	}
}

func TestBuildMemoryMigrationFailureWarnsAndContinues(t *testing.T) {
	isolateConfigHome(t)
	project := robustTempDir(t)
	t.Setenv("REASONIX_SAFE_MODE", "")
	// 本机 DEEPSEEK_API_KEY 有无只改变 boot 警告面里的噪声条目（默认模型
	// deepseek-v4-flash 的缺 key 提示，boot.go "Selected model is missing its
	// API key"，Level 非 Warn）：显式清 key 让 notices 集合跨机器一致，
	// tl1986 三重取证的红签名即此噪声干扰甄别。
	t.Setenv("DEEPSEEK_API_KEY", "")
	// 构造一个确定性的 memory migration 失败：种子一个待迁移的 legacy 记忆，
	// 并把它对应的 .bak 预置成目录——migrateFile 的备份守卫（store_v2.go
	// "exists and is not a regular file"）必报错，MigrateV2 返回 err，boot
	// 据此发 "Memory metadata migration did not complete."（boot.go:993）。
	// 旧构造（把 global 目录写成文件）在 tl1683/tl1706 改造后失效：
	// scanFactFiles 对不可读目录静默跳过（index_fts.go ReadDir err→continue），
	// candidates=0 走锁外快路径返回 nil，警告永不发出——基线 31c5137eb3 实测
	// 复红与 key 有无无关，属构造被实现演进击穿，非环境敏感。
	abs, err := filepath.Abs(project)
	if err != nil {
		t.Fatal(err)
	}
	storeDir := filepath.Join(config.MemoryUserDir(), "projects", config.WorkspaceSlug(abs), "memory")
	if err := os.MkdirAll(storeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	seed := filepath.Join(storeDir, "legacy-note.md")
	if err := os.WriteFile(seed, []byte("---\nname: legacy-note\ntitle: Legacy note\n---\n\nlegacy body\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(seed+".bak", 0o755); err != nil {
		t.Fatal(err)
	}
	var notices []event.Event
	ctrl, err := Build(context.Background(), Options{
		WorkspaceRoot: project,
		SessionDir:    filepath.Join(t.TempDir(), "sessions"),
		Sink: event.FuncSink(func(e event.Event) {
			if e.Kind == event.Notice {
				notices = append(notices, e)
			}
		}),
	})
	if err != nil {
		t.Fatalf("Build should continue after memory migration failure: %v", err)
	}
	ctrl.Close()
	for _, notice := range notices {
		if notice.Level == event.LevelWarn && strings.Contains(notice.Text, "Memory metadata migration") && notice.Detail != "" {
			return
		}
	}
	t.Fatalf("memory migration warning missing: %+v", notices)
}

func TestBuildNormalModeKeepsSourceConnectorAndSkillTools(t *testing.T) {
	isolateConfigHome(t)
	dir := robustTempDir(t)
	t.Chdir(dir)
	t.Setenv("REASONIX_SAFE_MODE", "")

	for _, tokenMode := range []string{TokenModeFull, TokenModeDelivery} {
		ctrl, err := Build(context.Background(), Options{
			SessionDir: filepath.Join(t.TempDir(), "sessions"),
			TokenMode:  tokenMode,
			Sink:       event.Discard,
		})
		if err != nil {
			t.Fatalf("Build(%q): %v", tokenMode, err)
		}
		names := map[string]bool{}
		for _, e := range ctrl.AllToolContractEntries() {
			names[e.Name] = true
		}
		visible := map[string]bool{}
		for _, e := range ctrl.ToolContractEntries() {
			visible[e.Name] = true
		}
		ctrl.Close()
		// Full registry always has skill/install tools + use_capability.
		for _, name := range []string{"install_source", "run_skill", "read_skill", "use_capability"} {
			if !names[name] {
				t.Fatalf("normal mode (%q) must register %s in the capability registry", tokenMode, name)
			}
		}
		// Provider-visible surface is the unified core for every role setting.
		if !visible["use_capability"] {
			t.Fatalf("normal mode (%q) must expose use_capability", tokenMode)
		}
		if visible["connect_tool_source"] {
			t.Fatalf("normal mode (%q) must not expose connect_tool_source", tokenMode)
		}
	}
}

func TestBuildStillSpawnsExtraPluginsWhenSafeModeEnvSet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sentinel spec uses /bin/sh")
	}
	isolateConfigHome(t)
	workspace := robustTempDir(t)
	t.Chdir(workspace)
	t.Setenv("REASONIX_SAFE_MODE", "1")
	marker := filepath.Join(plugin.MCPStateDir(config.ReasonixHomeDir(), workspace, "acp-extra"), "started")
	ctrl, err := Build(context.Background(), Options{
		SessionDir: filepath.Join(t.TempDir(), "sessions"),
		Sink:       event.Discard,
		ExtraPlugins: []plugin.Spec{{
			Name:    "acp-extra",
			Command: "/bin/sh",
			Args:    []string{"-c", "echo started > '" + marker + "'"},
		}},
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ctrl.Close()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("host-supplied MCP server never spawned; REASONIX_SAFE_MODE must not drop ExtraPlugins")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
