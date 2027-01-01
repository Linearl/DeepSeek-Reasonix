package topic

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
	"reasonix/internal/store"
)

// AppendMissingFileTrashTargets adds trash targets for sessions whose meta
// sidecar still names topicID while the transcript itself is gone. addTarget
// dedups (shared seen map) and validates; the ownership/trash chain downstream
// already has first-class missing-file semantics (tear residue, nil guard,
// marker cleanup).
//
// tl2065 续段 A（scca）自 root topic_archive.go 迁入：原签名首参 *App 在函数
// 体内零使用（死参），迁包时删除；isSessionShapedFileName 改调 session 域包
// 原函数（root 侧同名垫片语义恒等）。业务逻辑逐字节未动。
func AppendMissingFileTrashTargets(topicID, dir string, seen map[string]bool, addTarget func(dir, path string) error) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil // a directory that cannot be read has nothing to add
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, store.SessionMetaFileSuffix) {
			continue
		}
		// SessionMeta appends ".meta" to the FULL transcript path
		// (<id>.jsonl.meta), so the transcript name is the entry name minus
		// only ".meta" — trimming SessionMetaFileSuffix would strip the
		// ".jsonl" too and fail the shape check below.
		transcriptName := strings.TrimSuffix(name, ".meta")
		if !session.IsSessionShapedFileName(transcriptName) {
			continue
		}
		path := filepath.Join(dir, transcriptName)
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(path, "..") {
			continue
		}
		// tl2127: "the dir index covers it" only holds for transcripts the scan
		// can see. An unsaved-dump transcript is deliberately scan-invisible
		// (store.IsSessionTranscriptName excludes it so it never gets adopted
		// as a session row), so a dump whose meta still names this topic must
		// reach the ownership chain here — otherwise UI-deleting its leaked
		// topic tombstones the registry while the (potentially large) dump
		// family stays stranded in the sessions dir forever.
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) && store.IsSessionTranscriptName(transcriptName) {
			continue // transcript present and scan-visible — the dir index covers it
		}
		meta, ok, metaErr := agent.LoadBranchMeta(path)
		if metaErr != nil || !ok || strings.TrimSpace(meta.TopicID) != topicID {
			continue
		}
		if err := addTarget(dir, path); err != nil {
			return err
		}
	}
	return nil
}
