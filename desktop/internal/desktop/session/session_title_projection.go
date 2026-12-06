package session

// 迁移自根（tl2011 波2 S3a 纯叶簇：分支 meta→标题投影）；分层归属=域服务。

import (
	"fmt"
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
)

// SyncSessionTitleFromBranchMeta projects the current canonical custom title
// while holding the legacy map lock, so a delayed callback observes a newer
// rename instead of publishing the stale title value it originally received.
func SyncSessionTitleFromBranchMeta(dir, sessionPath string) error {
	sessionPath, _, err := ValidateSessionPath(dir, sessionPath)
	if err != nil {
		return err
	}
	key := filepath.Base(sessionPath)
	var loadErr error
	err = UpdateSessionTitles(dir, func(m map[string]string) bool {
		meta, ok, err := agent.LoadBranchMeta(sessionPath)
		if err != nil {
			loadErr = err
			return false
		}
		title := ""
		if ok {
			title = strings.TrimSpace(meta.CustomTitle)
		}
		if title == "" {
			if _, exists := m[key]; !exists {
				return false
			}
			delete(m, key)
			return true
		}
		if m[key] == title {
			return false
		}
		m[key] = title
		return true
	})
	if err != nil {
		return err
	}
	if loadErr != nil {
		return fmt.Errorf("load canonical session title: %w", loadErr)
	}
	return nil
}
