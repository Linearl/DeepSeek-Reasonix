package agent

import (
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"reasonix/internal/provider"
)

// ownsWritableBaseline reports whether this session may rewrite path at the
// current disk revision. Ownership requires either a digest match against the
// session's persisted baseline, or a live generation-bound write authority for
// the path at the same revision WITH content kinship to the session's own
// baseline view. Process-level "I hold a lease" alone is not enough: a stale
// controller after rebind must not rewrite under a successor.
//
// tl2003 验收④（20261204 15:03 盲写洞）：授权条款原形只看「同 revision +
// 活体写授权」，不看盘上字节与本会话基线是否同源——用户在进程外做的文件级
// 合并（只动主转录、.meta 未动 ⇒ 盘上 revision 不变）被活体授权判成
// owned rewrite，35 条内存态静默盖掉 277 行合并件（desktop.log 15:03:18
// messages=35 mode=1，无 conflict 无 fork）。收窄后的判据：授权只在本会话
// 持有基线视图、且盘上转录与该视图同源（前缀或兼容 system 前缀——工具
// 预览/load 归一这类「本会话自己的确定性整形」必同源）时成立；无视图或无
// 亲缘 = 外部改动未被本会话观察过，fail-closed 走 conflict 流程（两侧都
// 有备份），绝不盲写。
func (s *Session) ownsWritableBaseline(path string, existing []provider.Message, existingDigest, rawDigest [sha256.Size]byte, rawDiffers bool, existingRevision int64, existingLedgerDigest string, nextVersion uint64) bool {
	if s.ownsPersistedState(path, existingDigest, existingRevision, existingLedgerDigest, nextVersion) {
		return true
	}
	if rawDiffers && s.ownsPersistedState(path, rawDigest, existingRevision, existingLedgerDigest, nextVersion) {
		return true
	}
	state := s.persistState(path)
	if !state.ok || !state.revisionKnown || state.version > nextVersion {
		return false
	}
	if existingRevision != 0 && state.revision != existingRevision {
		return false
	}
	// Authority-bound same-revision reshape (tool preview, load normalize) —
	// only when the on-disk transcript descends from this session's own
	// baseline view (tl2003 acceptance 4 blind-write guard). A dirty load's
	// baseline view IS the pre-repair raw view, so the single kinship check
	// covers the rawDiffers shape too.
	baseline := s.persistedBaselineView(path)
	if len(baseline) == 0 {
		return false
	}
	if !messagesHavePrefix(existing, baseline) && !messagesHavePrefixWithCompatibleSystem(existing, baseline) {
		return false
	}
	return s.hasValidWriteAuthority(path)
}

// persistedBaselineView returns the message view this session recorded with
// its persisted baseline for path (nil when the baseline carries no view or
// points at another path).
func (s *Session) persistedBaselineView(path string) []provider.Message {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.persistedViewPath != canonicalSessionSavePath(path) {
		return nil
	}
	return s.persistedMessages
}

// fixedWriterRecoverySessionPath is the process-wide stable recovery path
// for originalPath. Nested -recovery- names peel back to the root branch.
func fixedWriterRecoverySessionPath(originalPath string) string {
	return stableRecoverySessionPath(originalPath, SessionWriterID())
}

func recoveryRootID(path string) string {
	if root, ok := RecoveryFilenameRootID(path); ok {
		return root
	}
	id := strings.TrimSpace(BranchID(path))
	if id == "" {
		return "session"
	}
	return id
}

// stableRecoverySessionPath is one recovery file per (root branch, generation).
// The 16-hex suffix stays so older desktop discovery still recognizes the file.
func stableRecoverySessionPath(originalPath, generation string) string {
	root := recoveryRootID(originalPath)
	if strings.TrimSpace(generation) == "" {
		generation = SessionWriterID()
	}
	sum := sha256.Sum256([]byte(root + "\x00" + generation))
	suffix := fmt.Sprintf("-recovery-%x", sum[:8])
	stem := recoveryParentStem(root)
	if stem+suffix == BranchID(originalPath) {
		return originalPath
	}
	return filepath.Join(filepath.Dir(originalPath), stem+suffix+".jsonl")
}

func (s *Session) recoveryGenerationKey() string {
	if s == nil {
		return SessionWriterID()
	}
	s.mu.Lock()
	if s.recoveryLane != "" {
		lane := s.recoveryLane
		s.mu.Unlock()
		return lane
	}
	s.mu.Unlock()
	candidate := ""
	if auth := s.WriteAuthority(); auth != nil && auth.Generation() != 0 {
		writerID := SessionWriterID()
		if writer := auth.Writer(); writer != nil && strings.TrimSpace(writer.WriterID()) != "" {
			writerID = writer.WriterID()
		}
		candidate = fmt.Sprintf("%s\x00gen-%d", writerID, auth.Generation())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recoveryLane == "" {
		if candidate == "" {
			candidate = newSessionWriterID()
		}
		s.recoveryLane = candidate
	}
	return s.recoveryLane
}

func (s *Session) isolatedRecoverySessionPath(originalPath string) (string, string) {
	gen := s.recoveryGenerationKey()
	return stableRecoverySessionPath(originalPath, gen), gen
}

func (s *Session) rotateRecoveryLane(current string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.recoveryLane == "" || s.recoveryLane == current {
		s.recoveryLane = newSessionWriterID()
	}
}

// writeRecoveryEventLog writes a recovery event log. Isolated writer lanes
// compact so repeated in-place rewrites stay bounded.

func writeRecoveryEventLog(path string, msgs []provider.Message, digest [sha256.Size]byte, revision int64, isolated bool) error {
	baseRevision := max(int64(0), revision-1)
	if isolated {
		return compactSessionEventLog(path, msgs, digest, baseRevision, "recovery")
	}
	// The append branch was bounded only by the fold check on the save paths, and
	// a recovery copy is exactly the session that stops taking them once its
	// writer lane is abandoned. Apply the same check here so such a copy cannot
	// grow its log without bound: an oversize log costs the whole session, because
	// the loader must not fall back to an older checkpoint and hide the newer
	// turns the log holds.
	if _, contentBytes, err := digestAndSizeSessionMessages(msgs); err == nil &&
		sessionEventLogOversized(path, sessionEventLogSize(path), contentBytes) {
		return compactSessionEventLog(path, msgs, digest, baseRevision, "recovery")
	}
	return appendSessionReplaceEvent(path, msgs, digest, baseRevision, "recovery")
}
