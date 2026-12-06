package session

// session_catalog_watch_pure.go — 包143 ①catalog 簇 C1c：目录监视集合的纯同步
// （迁自根 session_catalog_watch.go；分层归属=域服务）。watcher 与三个集合状态都由
// 调用方注入；fsnotify 循环本体留根（ctx/事件选择的编排）。

import (
	"path/filepath"

	"github.com/fsnotify/fsnotify"
	"reasonix/internal/sessioncatalog"
)

// RefreshCatalogWatchTargets aligns the watch set with the target list: new
// targets are added (and marked dirty for the first reconcile), removed
// targets are untracked and leave the dirty set. An unwatchable target stays
// permanently dirty so the periodic fallback keeps it fresh.
func RefreshCatalogWatchTargets(watcher *fsnotify.Watcher, current map[string]sessioncatalog.DirectoryTarget, targets []sessioncatalog.DirectoryTarget, watched, dirty map[string]bool) map[string]sessioncatalog.DirectoryTarget {
	next := map[string]sessioncatalog.DirectoryTarget{}
	for _, target := range targets {
		key := filepath.Clean(target.Path)
		next[key] = target
		if _, known := current[key]; !known {
			dirty[key] = true
		}
		if watcher != nil && !watched[key] {
			watched[key] = watcher.Add(key) == nil
		}
		if !watched[key] {
			dirty[key] = true
		}
	}
	for key := range current {
		if _, exists := next[key]; !exists {
			if watcher != nil && watched[key] {
				_ = watcher.Remove(key)
			}
			delete(watched, key)
			delete(dirty, key)
		}
	}
	return next
}
