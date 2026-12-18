package main

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/config"
)

func TestTL2342StorageHistoryBudget(t *testing.T) {
	home := t.TempDir()
	t.Setenv("REASONIX_HOME", home)
	p := filepath.Join(home, "config.toml")
	if err := os.WriteFile(p, []byte("[history_search]\nmax_mb=640\n"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &App{}
	if a.StorageSettings().HistorySearchMaxMB != 640 {
		t.Fatal("missing existing setting")
	}
	if err := a.SetHistorySearchMaxMB(1024); err != nil {
		t.Fatal(err)
	}
	if a.StorageSettings().HistorySearchMaxMB != 1024 || config.HistorySearchMaxMB() != 1024 {
		t.Fatal("disk and view do not agree")
	}
	if err := a.SetTranscriptCacheTuning(20, 512, 512); err != nil {
		t.Fatal(err)
	}
	if a.StorageSettings().HistorySearchMaxMB != 1024 {
		t.Fatal("memory settings overwrote disk budget")
	}
	for _, bad := range []int{-1, 1048577} {
		if a.SetHistorySearchMaxMB(bad) == nil || config.HistorySearchMaxMB() != 1024 {
			t.Fatal("invalid budget changed the setting")
		}
	}
	if err := a.SetHistorySearchMaxMB(0); err != nil {
		t.Fatal(err)
	}
	if a.StorageSettings().HistorySearchMaxMB != 256 || config.HistorySearchMaxMB() != 0 {
		t.Fatal("default must remove the override")
	}
}
