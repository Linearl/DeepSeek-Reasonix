package settingsops

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/config"
)

// tl2058 S3 域钉（破坏即红）。

// 契约钉：LoadUserConfigReadOnly 是纯读——迁移只发生内存、绝不落盘。
// 破坏形态：只读路径偷偷 SaveTo/写 user 文件即红。
func TestLoadUserConfigReadOnlyNeverWritesUserFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfg, path, err := LoadUserConfigReadOnly(".", config.LoadForEditWithoutCredentialsReadOnlyStrict)
	if err != nil {
		t.Fatalf("LoadUserConfigReadOnly: %v", err)
	}
	if cfg == nil || path == "" {
		t.Fatal("expected config and path")
	}
	if _, err := os.Stat(filepath.Join(home, "config.toml")); !os.IsNotExist(err) {
		t.Fatalf("read-only load must not create the user config file on disk (err=%v)", err)
	}
}

// 契约钉：LoadUserConfigForEdit 编辑契约本体可运行——无锁场景下独立完成
// 加载+迁移；迁移写入由调用方的 SaveTo 承载，这里只验读取面行为。
func TestLoadUserConfigForEditLoadsFreshHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	cfg, path, err := LoadUserConfigForEdit(".")
	if err != nil {
		t.Fatalf("LoadUserConfigForEdit: %v", err)
	}
	if cfg == nil || path == "" || filepath.Dir(path) != home {
		t.Fatalf("unexpected path %q", path)
	}
	if cfg.ConfigVersion == 0 {
		t.Fatal("fresh load must carry the default config version for the migration write-back")
	}
}

func TestTL2342FirstSaveIgnoresProjectHistoryBudget(t *testing.T) {
	t.Setenv("REASONIX_HOME", t.TempDir())
	root := t.TempDir()
	// TOML decoding also accepts case variants even when metadata does not.
	if err := os.WriteFile(filepath.Join(root, "reasonix.toml"), []byte("[HISTORY_SEARCH]\nmax_mb=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, path, err := LoadUserConfigForEdit(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SaveTo(path); err != nil {
		t.Fatal(err)
	}
	if got := config.HistorySearchMaxMB(); got != 0 {
		t.Fatalf("inherited project limit %d on first user save", got)
	}
}

// 契约钉：migrate 短路——无 legacy 路径/同路径时零动作。
func TestMigrateLegacyBotConfigShortCircuits(t *testing.T) {
	if err := migrateLegacyBotConfigToUserForRoot("", nil, "x"); err != nil {
		t.Fatalf("nil cfg must be a no-op, got %v", err)
	}
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	if err := migrateLegacyBotConfigToUserForRoot(".", &config.Config{}, filepath.Join(home, "config.toml")); err != nil {
		t.Fatalf("same-path root must short-circuit, got %v", err)
	}
}
