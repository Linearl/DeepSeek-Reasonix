package session

// session_catalog_watch_pure_test.go — 包143 ①catalog 簇 C1c 随件：监视集合同步的
// 机制钉随实现迁入（原根 session_catalog_watch_test.go 第 1 条逐字；源码级钉
// TestRefreshLoopIsWatchDriven 留根文件——它读的是根侧编排文件）。

import (
	"path/filepath"
	"testing"

	"github.com/fsnotify/fsnotify"
	"reasonix/internal/sessioncatalog"
)

// TestRefreshCatalogWatchTargetsTracksAddsAndRemovals pins: (a) new targets
// register as dirty so the first batch reconciles them, (b) removed targets
// leave the watch set and the dirty set.
func TestRefreshCatalogWatchTargetsTracksAddsAndRemovals(t *testing.T) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		t.Skipf("fsnotify watcher unavailable: %v", err)
	}
	defer watcher.Close()
	dir := t.TempDir()
	targets := []sessioncatalog.DirectoryTarget{{Path: dir}}
	watched := map[string]bool{}
	dirty := map[string]bool{}
	current := map[string]sessioncatalog.DirectoryTarget{}

	next := RefreshCatalogWatchTargets(watcher, current, targets, watched, dirty)
	key := filepath.Clean(dir)
	if len(next) != 1 {
		t.Fatalf("one target must be tracked, got %d", len(next))
	}
	if !dirty[key] {
		t.Fatal("a newly tracked target must be marked dirty for the first reconcile")
	}
	next = RefreshCatalogWatchTargets(watcher, next, nil, watched, dirty)
	if len(next) != 0 {
		t.Fatalf("removed target must be untracked, got %d", len(next))
	}
	if dirty[key] {
		t.Fatal("removed target must leave the dirty set")
	}
}
