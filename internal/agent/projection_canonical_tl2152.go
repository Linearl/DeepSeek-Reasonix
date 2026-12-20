package agent

// tl2152 摘要持久化权威迁移——canonical 恢复道（权威半边）。
//
// 方案 SSOT：docs/reasonix/report/摘要持久化权威迁移方案-20261209.html §三/§四③/
// §七。权威划分：canonical=权威（全量压缩摘要尾部追加落主记录，写入侧见
// compact_commit.go canonicalSummary）、侧车=投影缓存。本文件是读取侧的权威
// 消费面：侧车缺失/损坏/失配时，从 canonical 自带的摘要链重建合法投影——
// 回退全量重算路径消失（新17 941K 全价形态的根治半边），events 重建、
// pre-repair 分叉恢复不丢摘要。
//
// 分工（与 tl2128 书签道共存不取代，§五-3）：canonical 有摘要链走本道
// （新路）；canonical 无摘要（存量会话——迁移前写入的 canonical 零摘要，
// 不回填历史·注意项⑥）走 tl2128 书签道兜底。canonical 链的自足性由
// covered 元数据行（summaryCoveredOf）保证——它是侧车 CoveredCount 在主
// 记录里的投影，没有它 canonical 无法分辨「摘要已覆盖区」与「未摘要尾部」，
// 重建会把最新未摘要原文静默丢弃（fold 边界之后的活尾巴）。
//
// 拼装语义（对照 tl2128 recoverBookmarkProjection 的已验证形态）：
//
//	body' = canonical leading system + canonical 摘要链（canonical 序）
//	        + canonical[covered:] 剥链上同键副本    with covered = len(canonical)
//
// covered 取最新全量锚的 coverage 元数据——旧摘要链成员与未摘要尾部各自的
// 语义由此对齐：链成员都在 covered 之下（被更新摘要代表或按序保留），尾部
// 副本剥除防双份（与 modelVisibleFromProjection 的按键去重同一键口径）。

import (
	"fmt"
	"log/slog"
	"time"

	"reasonix/internal/provider"
)

// canonicalSummaryChain scans canonical for its summary chain (tl2152 判据:
// Origin==host AND 摘要身份成立 — identity implies well-formed, the judge
// embeds summaryBookmarkWellFormed). Summary-wrapped messages WITHOUT host
// provenance (or malformed wrappers) are third-party content, not chain
// members: the rebuild leaves them verbatim in the transcript splice (never
// delete canonical content on suspicion) and never lets them anchor.
func canonicalSummaryChain(canonical []provider.Message) (chain []int, ok bool) {
	for i, m := range canonical {
		if !canonicalSummaryIdentity(m) {
			continue
		}
		chain = append(chain, i)
	}
	return chain, len(chain) > 0
}

// recoverCanonicalSummaryProjection rebuilds a valid projection from the
// canonical transcript's own summary chain. Called from the sidecar-missing /
// corrupt branches and the hash-mismatch drop branch (canonical 优先，书签道
// 兜底). CALLER HOLDS compactionMu (the lineage key reads the Locked variant —
// the non-locked twin would self-deadlock inside the mismatch-drop lock
// window). ok=false when canonical carries no usable full anchor with coverage
// metadata (存量会话 → the tl2128 bookmark lane / existing drop semantics).
func (a *Agent) recoverCanonicalSummaryProjection(canonical []provider.Message) (CompactionState, bool) {
	if len(canonical) == 0 {
		return CompactionState{}, false
	}
	chain, ok := canonicalSummaryChain(canonical)
	if !ok {
		return CompactionState{}, false
	}
	// The anchor is the NEWEST full-kind summary with coverage metadata (the
	// writer stamps both lines); kind-less legacy wrappers cannot anchor here.
	anchor := -1
	anchorCovered := 0
	for _, idx := range chain {
		kind := explicitSummaryKind(canonical[idx])
		covered := summaryCoveredOf(canonical[idx])
		if kind == SummaryKindFull && covered > 0 && covered <= idx {
			anchor, anchorCovered = idx, covered
		}
	}
	if anchor < 0 {
		return CompactionState{}, false
	}
	sysCount := 0
	for sysCount < len(canonical) && canonical[sysCount].Role == provider.RoleSystem {
		sysCount++
	}
	body, ok := canonicalRecoveryView(a, canonical, chain, anchor, anchorCovered, sysCount)
	if !ok {
		return CompactionState{}, false
	}
	covered := len(canonical)
	projected, _, err := rebasePinnedContextProjection(projectionMessagesPreservingPinnedContext(body), canonical, covered)
	if err != nil {
		return CompactionState{}, false
	}
	if len(projected) == 0 {
		return CompactionState{}, false
	}
	return a.canonicalRecoveredState(canonical, projected, anchor, anchorCovered, chain)
}

// canonicalRecoveryView 拼装 canonical 恢复视图（system + 前插块 + 摘要链 +
// 活尾），并执行 tl2366 的两道前插声明门。ok=false 时拒绝候选（记录原因），
// 调用方走既有 drop/kick 安全恢复。
//
// tl2366 前插声明恢复：graft/promote 前插族写口在同一个原子重写事务里把摘要
// wrapper 的 covered 声明平移 N → N+K，并在 full-kind wrapper 上累计写入
// compaction-summary-prepended: K（写入时点可证明的结构映射）。恢复侧读声明
// 行：前插块 canonical[sysCount : sysCount+P] 以原文放回视图（诊断三组冷启的
// "新增两条都缺"正源于它被旧覆盖声明吞掉）。covered 行值此时已是平移后的代表
// 区终点 — 活尾从它起拼（现状读数），**不得**再加 P（双重平移会把平移后活尾
// 的首条原文切掉）。声明缺失（从未前插的会话）保持现状拼装零行为变化。
func canonicalRecoveryView(a *Agent, canonical []provider.Message, chain []int, anchor, anchorCovered, sysCount int) ([]provider.Message, bool) {
	prepended := summaryPrependedOf(canonical[anchor])
	if prepended == 0 && a != nil && a.sess.conversation != nil && sessionHasPrependGraftTrace(a.sess.path) {
		// tl2366 历史样本门：主记录没有前插声明，但事件日志记录过前插族写口
		// — 本修复之前发生的 graft。covered 声明指旧坐标，按它拼装会吞前插块
		// +重放旧段且校验假绿。证明不足则拒绝候选、保留原文，转既有 kick 全量
		// 重算（任务书边界④）。
		slog.Warn("agent: canonical summary carries no prepend declaration but the event log records a prepend family write; recovery refused as a pre-tl2366 sample (tl2366)",
			"writer", SessionWriterID(),
			"anchor_index", anchor,
			"anchor_covered", anchorCovered,
			"path", a.sess.path)
		return nil, false
	}
	if prepended > 0 && sysCount+prepended > anchorCovered {
		// 前插块越过平移后的代表区终点：声明自洽性破坏，任何拼装都无法证明
		// 覆盖 — 拒绝候选（边界④ fail-closed）。
		slog.Warn("agent: canonical summary prepend declaration overruns its own coverage; recovery refused (tl2366)",
			"writer", SessionWriterID(),
			"anchor_index", anchor,
			"anchor_covered", anchorCovered,
			"prepended", prepended,
			"sys_count", sysCount)
		return nil, false
	}
	chainKeys := make(map[string]bool, len(chain))
	for _, idx := range chain {
		chainKeys[summaryContentKey(canonical[idx])] = true
	}
	body := make([]provider.Message, 0, sysCount+len(chain)+len(canonical)-anchorCovered)
	body = append(body, canonical[:sysCount]...)
	// The grafted block re-enters the view as verbatim originals — the summary
	// was written before they existed and must not pretend to cover them.
	body = append(body, canonical[sysCount:sysCount+prepended]...)
	for _, idx := range chain {
		body = append(body, canonical[idx])
	}
	// Tail splice drops chain members; anchorCovered is the SHIFTED covered
	// boundary (the graft transaction re-anchored it) — the stale pre-graft
	// value would replay already-covered old turns, and adding prepended here
	// would double-shift and drop the first live-tail message.
	for _, m := range canonical[anchorCovered:] {
		if isCompactionSummary(m) && chainKeys[summaryContentKey(m)] {
			continue
		}
		body = append(body, m)
	}
	return body, true
}

// canonicalRecoveredState 组装恢复 state（投影体已通过 rebase 与非空校验）。
func (a *Agent) canonicalRecoveredState(canonical, projected []provider.Message, anchor, anchorCovered int, chain []int) (CompactionState, bool) {
	covered := len(canonical)
	now := time.Now().UTC()
	version := uint64(0)
	if a != nil && a.sess.conversation != nil {
		version = a.sess.conversation.TranscriptVersion()
	}
	sourceTokens := 0
	projectionTokens := 0
	promptCacheKey := ""
	if a != nil {
		sourceTokens = a.estimatedVisibleRequestTokens(canonical)
		projectionTokens = a.estimatedVisibleRequestTokens(projected)
		promptCacheKey = a.currentPromptCacheKeyLocked()
	}
	summaryHash := summaryContentHash(unwrapSummaryText(canonical[anchor]))
	recovered := CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		TranscriptVersion: version,
		Generation:        1,
		PromptCacheKey:    promptCacheKey,
		Projection: ContextProjection{
			Messages:             projected,
			TranscriptVersion:    version,
			ProjectionVersion:    1,
			CoveredCount:         covered,
			CoveredPrefixHash:    coveredPrefixHash(canonical, covered),
			CoveredMessageHashes: coveredMessageFingerprints(canonical, covered),
			PinnedContextHash:    pinnedContextCoverageHash(canonical, covered),
			SummaryHash:          summaryHash,
			SourceTokens:         sourceTokens,
			ProjectionTokens:     projectionTokens,
			CreatedAt:            now,
		},
		LastReceipt: &ContextMaintenanceReceipt{
			OperationID:       fmt.Sprintf("canonical-recovery-%d-%s", 1, shortHash8(coveredPrefixHash(canonical, covered))),
			Status:            "applied",
			Action:            "summary",
			Trigger:           "canonical_recovery",
			ProjectionVersion: 1,
			CoveredCount:      covered,
			CoveredPrefixHash: coveredPrefixHash(canonical, covered),
			SummaryHash:       summaryHash,
			InputTokens:       sourceTokens,
			ResultTokens:      projectionTokens,
			SavedTokens:       max(0, sourceTokens-projectionTokens),
			Reason:            "projection rebuilt from the canonical summary chain after the sidecar was lost or mismatched (tl2152)",
			CreatedAt:         now,
		},
		UpdatedAt: now,
	}
	if !projectionValid(recovered, canonical) {
		// Defensive: the rebuild is valid by construction; refuse rather than
		// install anything the validator would drop on the next read.
		return CompactionState{}, false
	}
	if a != nil {
		slog.Warn("agent: projection rebuilt from the canonical summary chain (tl2152)",
			"writer", SessionWriterID(),
			"anchor_index", anchor,
			"anchor_covered", anchorCovered,
			"chain_length", len(chain),
			"canonical_messages", len(canonical),
			"canonical_tokens", sourceTokens,
			"recovered_view_tokens", projectionTokens)
	}
	return recovered, true
}

// tryInstallCanonicalSummaryRecovery runs the canonical-authority recovery for
// the sidecar-missing / corrupt / receipts-only load branches: rebuild from
// canonical, install under compactionMu, republish the sidecar through the
// established persist lane, and report whether the full-recompute kick is no
// longer needed (outcome ≠ 全量重算 — 无 LLM 请求).
func (a *Agent) tryInstallCanonicalSummaryRecovery(reason string) bool {
	if a == nil || a.sess.conversation == nil {
		return false
	}
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	// One lock window covers rebuild + install + republish: the rebuild reads
	// the lineage key through the Locked variant, and the state lands with the
	// same discipline as LoadProjectionSidecar's needsNormalization persist.
	a.sess.compactionMu.Lock()
	rec, ok := a.recoverCanonicalSummaryProjection(canonical)
	if !ok {
		a.sess.compactionMu.Unlock()
		return false
	}
	a.sess.compactionState = rec
	a.sess.checkpointState = "restored"
	err := a.persistCompactionStateLocked()
	// tl2257 写口对账断言（只观测）：canonical 摘要链重建后的 sidecar 重发布
	// 出口（重建已过 projectionValid 防御门，此处为出口侧双保险观测）。
	auditProjectionWriteExit(a.sess.path, "canonical_recovery", rec, canonical)
	a.sess.compactionMu.Unlock()
	if err != nil {
		// The in-memory state serves the wire either way; the republish
		// retries with the next normal save (same tolerance class as the
		// normalization republish in LoadProjectionSidecar).
		slog.Warn("agent: persist canonical-recovered projection", "err", err)
	}
	slog.Info("agent: context projection restored from the canonical summary chain",
		"writer", SessionWriterID(),
		"reason", reason,
		"projection_version", rec.Projection.ProjectionVersion,
		"covered_count", rec.Projection.CoveredCount,
		"canonical_msgs", len(canonical),
		"rebuild_llm_requests_saved", 1)
	return true
}
