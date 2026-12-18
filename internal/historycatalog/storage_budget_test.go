package historycatalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestTL2342SharedBudget(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[history_search]\nmax_mb=960\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var c *Catalog
	if configured, active, usage := c.DiskBudget(); configured != 960 || active != 0 || usage != nil {
		t.Fatal("wrong unavailable budget")
	}
	path := filepath.Join(home, "history.sqlite")
	c, err := Open(ctx, Options{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("[history_search]\nmax_mb=512\n"), 0600); err != nil {
		t.Fatal(err)
	}
	configured, active, size := c.DiskBudget()
	if configured != 512 || active != 960 || size == nil || *size <= 0 || *size != historyDBFileSize(path) {
		t.Fatalf("wrong snapshot %v/%v/%v", configured, active, size)
	}
}
