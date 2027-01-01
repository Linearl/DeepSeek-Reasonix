package agent

import (
	"crypto/sha256"
	"os"
	"strings"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// classifySnapshotWrite decides the write shape for a save. Writer-bound
// sessions try the event-log-tail CAS first and only fall back to a full
// disk classification when that tail no longer matches this writer's baseline.
//
// tl2616 写侧复用（调研报告 §3 步骤 3）：rewrite 保存若只是放宽口径下的纯追
// 加候选，不再进尾 CAS 捷径——旧捷径在任何前缀比较之前就选定整份 replace，
// 把旧消息连同一批内嵌图整轮重带（抽样 9 条此类 replace 累计 33.8MB，新增
// 载荷约 41KB）。候选改走全量磁盘分类器，由它对刚读出的磁盘转写做严格一致
// 判定后授予 append。真改写（前缀扫描早早失败）与 rewrite-compact（必须整
// 份重写以抹除旧字节）保持原捷径，不多付一次全量读盘。
func (s *Session) classifySnapshotWrite(path string, next []provider.Message, nextDigest [sha256.Size]byte, nextVersion uint64, allowOwnedRewrite bool, mode sessionSaveMode) (snapshotWriteDecision, error) {
	if mode == sessionSaveRewrite && s.ownedRewriteAppendCandidate(path, next, nextDigest) {
		return s.checkSnapshotWrite(path, next, nextDigest, nextVersion, true)
	}
	if decision, ok := s.writerTailDecision(path, next, nextDigest, allowOwnedRewrite); ok {
		return decision, nil
	}
	return s.checkSnapshotWrite(path, next, nextDigest, nextVersion, allowOwnedRewrite)
}

// writerTailDecision is the event-log-tail CAS for writer-bound saves.
// ok is false unless a live SessionWriter authority, a paired persist view,
// and an unchanged event-log tail (size + index revision/digest) all agree.
func (s *Session) writerTailDecision(path string, next []provider.Message, nextDigest [sha256.Size]byte, allowOwnedRewrite bool) (snapshotWriteDecision, bool) {
	// tl2296 path-injection barrier: no decision = normal writer path (conservative).
	if strings.Contains(path, "..") {
		return snapshotWriteDecision{}, false
	}
	s.mu.RLock()
	auth := s.writeAuth
	normalizedDirty := s.normalizedDirty
	damaged := s.eventLogDamaged
	persisted := s.persistedMessages
	viewPath := s.persistedViewPath
	s.mu.RUnlock()
	if auth == nil || auth.writer == nil {
		return snapshotWriteDecision{}, false
	}
	if normalizedDirty || damaged || !auth.Valid() {
		return snapshotWriteDecision{}, false
	}
	key := canonicalSessionSavePath(path)
	if viewPath != key {
		return snapshotWriteDecision{}, false
	}
	base, ok := auth.writer.Baseline(path)
	if !ok || !base.RevisionKnown || base.LogTail == 0 {
		return snapshotWriteDecision{}, false
	}
	idx, err := readSessionEventIndex(path)
	if err != nil || idx == nil ||
		idx.LogSize != base.LogTail || idx.Revision != base.Revision || idx.ContentDigest != base.ContentDigest {
		return snapshotWriteDecision{}, false
	}
	info, err := os.Stat(store.SessionEventLog(path))
	if err != nil || info.Size() != base.LogTail {
		return snapshotWriteDecision{}, false
	}
	ledgerRevision, ledgerDigest, err := sessionContentRevision(path)
	if err != nil || ledgerRevision != base.Revision || ledgerDigest != base.ContentDigest {
		// A failed commit can reserve the next metadata revision before its WAL
		// record lands. Treat that reservation as a changed tail identity so the
		// full disk classifier adopts it as the next commit's base.
		return snapshotWriteDecision{}, false
	}

	nextDigestHex := digestString(nextDigest)
	if base.ContentDigest == nextDigestHex {
		return snapshotWriteDecision{revision: base.Revision, upToDate: true}, true
	}
	if allowOwnedRewrite {
		return snapshotWriteDecision{revision: base.Revision}, true
	}
	if messagesHavePrefix(next, persisted) {
		if len(persisted) < len(next) {
			return snapshotWriteDecision{revision: base.Revision, appendOnly: true, appendFrom: len(persisted)}, true
		}
		return snapshotWriteDecision{revision: base.Revision}, true
	}
	if messagesHavePrefixWithCompatibleSystem(next, persisted) {
		return snapshotWriteDecision{revision: base.Revision}, true
	}
	return snapshotWriteDecision{}, false
}
