package main

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

var (
	errTopicHasActiveWork = errors.New("wait for the session to finish, answer pending prompts, and stop background jobs before archiving this topic")
	errTopicArchiveBusy   = errors.New("Reasonix is finishing another session change — wait a moment and retry archiving")
)

var topicArchiveCleanupHookForTest func() error

type topicArchiveTrace struct {
	phase        string
	targetCount  int
	runtimeCount int
}



// tl 1103: the only errors TrashTopicForce can actually clear are the
// active-work gate and a held session lease (it skips the gate and reclaims
// self-held leases). Those failures are marked with a stable machine code over
// the Wails boundary (same "reasonix_error:" channel as inbox_app.go) so the
// frontend can offer the force path — every other failure (file locked by a
// scanner, disk full, …) passes through unmarked and must never be steered
// toward force. The human-readable cause stays in the message: an older
// frontend that only toasts the text loses nothing.
const topicArchiveForceablePrefix = "reasonix_error:topic_archive_forceable: "

type topicArchiveForceableError struct{ cause error }

func (e *topicArchiveForceableError) Error() string {
	return topicArchiveForceablePrefix + e.cause.Error()
}
func (e *topicArchiveForceableError) Unwrap() error { return e.cause }

func markTopicArchiveForceable(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errTopicHasActiveWork) || errors.Is(err, errSessionBusyElsewhere) || errors.Is(err, errSessionBusyZombie) || errors.Is(err, errSessionBusyUnidentifiedHolder) || errors.Is(err, agent.ErrSessionLeaseHeld) {
		return &topicArchiveForceableError{cause: err}
	}
	return err
}











// forceRetireStaleLeaseRecord retires one stale lease record during a force
// archive and logs the retired holder identity (tl1367 line 1 discipline: a
// destructive unlock leaves a traceable record). Logged values name the holder
// process, never the session path.
func forceRetireStaleLeaseRecord(key string, info *agent.SessionLeaseInfo) {
	cleared, err := agent.ClearStaleSessionLeaseInfo(key)
	if err != nil {
		slog.Warn("desktop: force archive could not retire a stale lease record",
			"holder_pid", holderPIDForLog(info), "err", err)
		return
	}
	if cleared {
		slog.Info("desktop: force archive retired a stale lease record",
			"holder_pid", holderPIDForLog(info))
	}
}











// topicArchiveMetadataDeleteSettleAttempts / Interval bound the in-process
// settle chain for a topic-archive metadata delete that lost both in-place
// attempts (tl1429b-2).
var (
	topicArchiveMetadataDeleteSettleAttempts = 4
	topicArchiveMetadataDeleteSettleInterval = 2 * time.Second
)





// retryTopicMetadataDeleteUntilSettled runs delete(topicID) up to attempts
// times, sleeping interval between tries. It reports whether some attempt
// succeeded (no success → the caller keeps the metadata-pending marker).
func retryTopicMetadataDeleteUntilSettled(delete func(string) error, topicID string, attempts int, interval time.Duration) bool {
	if delete == nil || attempts <= 0 {
		return false
	}
	for i := 0; i < attempts; i++ {
		if i > 0 {
			time.Sleep(interval)
		}
		if err := delete(topicID); err == nil {
			return true
		}
	}
	return false
}

func markTopicArchiveCleanupPending(topicID string, targets []topicTrashTarget) (func(), error) {
	if err := markTopicArchiveMetadataPending(topicID, targets); err != nil {
		return nil, err
	}
	marked := make([]string, 0, len(targets))
	rollback := func() {
		for _, path := range marked {
			if err := agent.ClearCleanupPending(path); err != nil {
				slog.Warn("desktop: rollback topic archive marker failed")
			}
		}
		if err := clearTopicArchiveMetadataPending(topicID); err != nil {
			slog.Warn("desktop: rollback topic archive metadata marker failed")
		}
	}
	for _, target := range targets {
		if err := agent.MarkCleanupPending(target.sessionPath, "delete"); err != nil {
			rollback()
			return rollback, err
		}
		marked = append(marked, target.sessionPath)
	}
	return rollback, nil
}

type topicTrashTarget struct {
	dir         string
	sessionPath string
	key         string
}





// appendMissingFileTrashTargets adds trash targets for sessions whose meta
// sidecar still names topicID while the transcript itself is gone. addTarget
// dedups (shared seen map) and validates; the ownership/trash chain downstream
// already has first-class missing-file semantics (tear residue, nil guard,
// marker cleanup).
func appendMissingFileTrashTargets(a *App, topicID, dir string, seen map[string]bool, addTarget func(dir, path string) error) error {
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
		if !isSessionShapedFileName(transcriptName) {
			continue
		}
		path := filepath.Join(dir, transcriptName)
		if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
			continue // transcript present — the dir index covers it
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



func topicIndexedInRegistry(scope, workspaceRoot, topicID string) bool {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return false
	}
	if strings.TrimSpace(loadTopicTitles(topicTitleRoot(scope, workspaceRoot))[topicID]) != "" {
		return true
	}
	f := loadProjectsFile()
	if scope != "project" {
		return containsDesktopString(f.GlobalTopics, topicID)
	}
	if i := projectIndexByRoot(f.Projects, workspaceRoot); i >= 0 {
		return containsDesktopString(f.Projects[i].Topics, topicID)
	}
	return false
}



func unusedTransientBlankSession(dir, path string) bool {
	resolved, ok := pinnedTabSessionPath(dir, path)
	if !ok {
		return false
	}
	info, err := os.Stat(resolved)
	if err != nil || info.IsDir() || info.Size() != 0 {
		return false
	}
	meta, ok, err := agent.LoadBranchMeta(resolved)
	if err != nil || !ok {
		return true
	}
	topicID := strings.TrimSpace(meta.TopicID)
	if topicID == "" {
		return true
	}
	if !isDefaultTopicTitle(meta.TopicTitle) && strings.TrimSpace(meta.TopicTitle) != "" {
		return false
	}
	// A zero-byte default sidecar stays transient after registry projection.
	// The caller's keep set protects every visible or detached runtime; registry
	// presence alone cannot prove user content.
	return true
}

func transientTopicHasSibling(dirs []string, excludedPath string, target agent.BranchMeta) bool {
	seen := make(map[string]bool, len(dirs))
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		key := projectRootKey(dir)
		if dir == "" || seen[key] {
			continue
		}
		seen[key] = true
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || !store.IsSessionTranscriptName(entry.Name()) {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			if sameDesktopPath(path, excludedPath) {
				continue
			}
			meta, ok, err := agent.LoadBranchMeta(path)
			if err != nil || !ok || strings.TrimSpace(meta.TopicID) != strings.TrimSpace(target.TopicID) {
				continue
			}
			sameRoot := meta.DefaultScope() != "project" || sameProjectRoot(meta.WorkspaceRoot, target.WorkspaceRoot)
			if meta.DefaultScope() == target.DefaultScope() && sameRoot {
				return true
			}
		}
	}
	return false
}

func cleanupTransientBlankTopicRegistration(meta agent.BranchMeta) {
	topicID := strings.TrimSpace(meta.TopicID)
	if topicID == "" {
		return
	}
	scope, root := meta.DefaultScope(), normalizeProjectRoot(meta.WorkspaceRoot)
	// tl1208: 瞬时空壳的注册清理走写口收点——只摘自己 scope（onlyScope
	// 保留原语义）、不写墓碑（原语义：瞬时空壳可被后续合法登记复活）。
	_ = unregisterTopic(topicID, topicUnregisterOpts{
		Tombstone: false,
		OnlyScope: &topicScopeRef{Scope: scope, Root: root},
	})
	titleRoot := topicTitleRoot(scope, root)
	_ = deleteTopicState(titleRoot, topicID)
}
