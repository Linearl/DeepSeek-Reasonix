package agent

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/provider"
)

// tl2128: summary bookmark anchoring — the projection-invalidation recovery
// and the fallback-state fold increment.
//
// 现场（新17 20261208，941K/3.25M 全价重算事故族根治件）：首载 covered-prefix
// 哈希失配 → preflight drop 分支把投影体整块丢弃（st.Projection = {}）→ 视图
// 回退全量 canonical → 后续每条请求全价发送、背景重建对全量原文跑 LLM 摘要。
// 而投影体里躺着的滚动摘要本身是自描述的 host 产物（<compaction-summary>
// 包装，compact.go summaryTag）——哈希失配否决的是「体与 canonical 的对齐」，
// 不是「摘要文本描述的旧史」。本文件提供两层轻路径：
//
//  1. 书签恢复道（recoverBookmarkProjection，仅 hash_mismatch 丢弃分支）：
//     扫投影体找摘要书签链（首个必须是全量锚），重建合法投影 =
//     canonical system + 摘要链 + canonical[C:]，covered=len(canonical)——
//     只花本地拼装，不花 LLM 钱。校验：标签闭合+内容完整，不过才退全量
//     （既有丢弃语义原样保留）。
//  2. 回退态 fold 增量（visibleInputForFold / snapshotExplicitCompression）：
//     体在而校验不过（n ≤ len(canonical)）时，fold 视图与 tl1203 服务拼接
//     同源（stale splice）——书签前 abcd 原文不进 fold（D 已代表它们）。
//
// 全量/局部摘要区分（a 先 b 后，不双验）：formatSummaryMessage 带 kind
// 参数，全量摘要写 full、ranges 笔记写 range；带 kind 的消息直接按 kind
// 认定（kind=full→锚，kind=range→非锚）；无 kind 存量走结构判别 b——
// 其前除 system/载体/pinned/更旧摘要链外无原文=全量锚，有未覆盖原文=局部
// 笔记。sidecar 零变化：kind 是消息 Content 内的一行自描述文本，不触
// schema；哈希口径不变（kind 行在包装层，不进裸摘要文本）。

// Summary kinds (tl2128 part 3a). A kind line inside the summary wrapper
// names what the digest covers, so a recovery/fold anchor scan can trust the
// writer's own label instead of re-deriving structure.
const (
	SummaryKindFull  = "full"
	SummaryKindRange = "range"
)

// summaryKindMarkerPrefix + summaryKindLine render and recognize the marker
// line. It sits on the first line after <compaction-summary> so the
// isCompactionSummary prefix match (compact.go) stays byte-identical for old
// and new summaries alike.
const summaryKindMarkerPrefix = "compaction-summary-kind:"

// summaryMetadataLinePrefix (tl2152) is the shared family prefix of every
// self-describing metadata line inside the summary wrapper (tl2128 kind line,
// tl2152 coverage line). unwrapSummaryText drops the whole family before the
// lead header, so future metadata lines cannot corrupt raw-text extraction.
const summaryMetadataLinePrefix = "compaction-summary-"

// canonicalSummaryIdentity is the tl2152 摘要判据 for canonical-side summary
// messages: Origin==host AND 摘要身份成立（isCompactionSummary 前缀 + 包装
// 闭合 + 内容完整）。不能单用 Origin（host 盖所有宿主注入——memory 块、
// context-state 快照等会误判），也不能只靠文本前缀（tl2130 前缀被改写失守
// 现案）——两条同时成立才认。入口：canonical 恢复道、导出过滤。
func canonicalSummaryIdentity(m provider.Message) bool {
	return m.Origin == provider.MessageOriginHost && summaryBookmarkWellFormed(m)
}

func summaryKindLine(kind string) string {
	return summaryKindMarkerPrefix + " " + kind
}

// explicitSummaryKind parses the marker line of a wrapped summary message:
// SummaryKindFull / SummaryKindRange, or "" when no (or an unknown) marker is
// present — the legacy shape that falls through to the structural judge.
func explicitSummaryKind(m provider.Message) string {
	if !isCompactionSummary(m) {
		return ""
	}
	content := m.Content
	if !strings.HasPrefix(content, summaryTagOpen) {
		return ""
	}
	rest := content[len(summaryTagOpen):]
	rest = strings.TrimPrefix(rest, "\n")
	line := rest
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		line = rest[:i]
	}
	line = strings.TrimSpace(line)
	kind, ok := strings.CutPrefix(line, summaryKindMarkerPrefix)
	if !ok {
		return ""
	}
	kind = strings.TrimSpace(kind)
	switch kind {
	case SummaryKindFull, SummaryKindRange:
		return kind
	}
	return ""
}

// summaryBookmarkCoveredRaw reports whether any message before idx is
// conversation verbatim (原文) that the summary at idx does not represent:
// anything except leading-system, session-context carriers, pinned revisions,
// local-only records, and older compaction summaries. This is the tl2128 part
// 3b structural judge, and it is also the LABELING rule for a freshly built
// summary (compact_projection buildVisibleCompressionProjection) — one logic
// source so a label can never disagree with the judge.
func summaryBookmarkCoveredRaw(body []provider.Message, idx int) bool {
	for i := 0; i < idx && i < len(body); i++ {
		m := body[i]
		switch {
		case m.Role == provider.RoleSystem, m.LocalOnly:
			continue
		case isCompactionSummary(m):
			continue
		case isSessionContextMessage(m):
			continue
		case IsPinnedContextRevision(m):
			continue
		}
		return true
	}
	return false
}

// structuralSummaryKind classifies a kind-less summary message structurally:
// no uncovered raw text before it = the full anchor (its coverage reaches the
// conversation beginning); raw text still in front = a range note that only
// represents its own segment.
func structuralSummaryKind(body []provider.Message, idx int) string {
	if idx < 0 || idx >= len(body) || !isCompactionSummary(body[idx]) {
		return ""
	}
	if summaryBookmarkCoveredRaw(body, idx) {
		return SummaryKindRange
	}
	return SummaryKindFull
}

// summaryKindOf is the a-then-b judge (不双验): an explicit marker is
// authoritative — structural disagreement never overturns it; only kind-less
// (legacy) messages fall through to the structural judge.
func summaryKindOf(body []provider.Message, idx int) string {
	if idx < 0 || idx >= len(body) {
		return ""
	}
	if kind := explicitSummaryKind(body[idx]); kind != "" {
		return kind
	}
	return structuralSummaryKind(body, idx)
}

// summaryBookmarkWellFormed validates one bookmark candidate: the wrapper
// tags must close and the digest content between them must be non-empty
// (校验：标签闭合+内容完整).
func summaryBookmarkWellFormed(m provider.Message) bool {
	if !isCompactionSummary(m) {
		return false
	}
	open := strings.Index(m.Content, summaryTagOpen)
	if open < 0 {
		return false
	}
	close := strings.Index(m.Content[open:], summaryTagClose)
	if close <= 0 {
		return false
	}
	return strings.TrimSpace(m.Content[open+len(summaryTagOpen):open+close]) != ""
}

// headSystemPrefixLen counts the leading system messages of a view — the
// free-function twin of pinnedPrefixLen for pure projection builders.
func headSystemPrefixLen(msgs []provider.Message) int {
	n := 0
	for n < len(msgs) && msgs[n].Role == provider.RoleSystem {
		n++
	}
	return n
}

// summaryBookmarkChain scans a projection body for its summary chain and the
// newest full anchor (a first, b fallback). The chain keeps body order so a
// recovery rebuild preserves every digest's segment coverage. ok=false when
// the chain is empty, any member is malformed, or no full anchor exists —
// the caller must keep the fail-closed path (局部笔记误当锚点=丢历史).
func summaryBookmarkChain(body []provider.Message) (chain []int, anchor int, ok bool) {
	anchor = -1
	for i, m := range body {
		if !isCompactionSummary(m) {
			continue
		}
		if !summaryBookmarkWellFormed(m) {
			return nil, -1, false
		}
		chain = append(chain, i)
		if summaryKindOf(body, i) == SummaryKindFull {
			anchor = i
		}
	}
	if len(chain) == 0 || anchor < 0 {
		return nil, -1, false
	}
	return chain, anchor, true
}

// unwrapSummaryText extracts the raw digest text (the exact string a
// formatSummaryMessage call wrapped) from a wrapped summary message, so the
// recovered projection's SummaryHash keeps the established
// summaryContentHash(raw) semantics. The wrapper is
// open + "\n" + [kind line + "\n"] + [covered line + "\n" (tl2152)] +
// lead + summary + "\n" + close; the lead line is the formatSummaryMessage
// header ending in ':'.
func unwrapSummaryText(m provider.Message) string {
	if !isCompactionSummary(m) {
		return ""
	}
	content := m.Content
	if !strings.HasPrefix(content, summaryTagOpen) {
		return ""
	}
	rest := content[len(summaryTagOpen):]
	rest = strings.TrimPrefix(rest, "\n")
	close := strings.Index(rest, summaryTagClose)
	if close < 0 {
		return ""
	}
	inner := rest[:close]
	inner = strings.TrimRight(inner, "\n")
	// Drop the self-describing metadata lines when present (tl2128 kind line,
	// tl2152 coverage line): every line sharing the "compaction-summary-"
	// marker family before the lead header is metadata, never digest text.
	for {
		line, remainder, ok := strings.Cut(inner, "\n")
		if !ok || !strings.HasPrefix(strings.TrimSpace(line), summaryMetadataLinePrefix) {
			break
		}
		inner = remainder
	}
	// Drop the lead header line.
	if _, body, ok := strings.Cut(inner, "\n"); ok && strings.Contains(inner, "Summary of earlier conversation") {
		inner = body
	}
	return strings.TrimRight(inner, "\n")
}

// recoverBookmarkProjection rebuilds a valid projection from the stale body's
// summary bookmarks (tl2128 part 1). Called from the first-load hash_mismatch
// drop branch, after every stricter migrate/keep lane has refused:
//
//	body' = canonical leading system + summary chain (body order)
//	        + canonical[C:]      with covered = len(canonical)
//
// The rebuilt state is valid by construction (covered hash/pinned hash/per-
// message corpus recomputed against the CURRENT canonical through the
// established helpers), so it serves the wire and survives restarts — the
// session skips the full-canonical fallback episode and the LLM rebuild pass
// entirely (对照新17 941K 全价重算). The summary chain is kept whole (not
// only the anchor): range notes' segment coverage between the anchor and C
// would otherwise vanish from the view. ok=false keeps the caller's drop.
func (a *Agent) recoverBookmarkProjection(st CompactionState, canonical []provider.Message) (CompactionState, bool) {
	if len(st.Projection.Messages) == 0 || len(canonical) == 0 {
		return CompactionState{}, false
	}
	n := st.Projection.CoveredCount
	if n <= 0 || n > len(canonical) {
		// Overflow/foreign shapes are not the chain-hash-mismatch family; the
		// stricter lanes and the fail-closed drop own them.
		return CompactionState{}, false
	}
	chain, anchor, ok := summaryBookmarkChain(st.Projection.Messages)
	if !ok {
		return CompactionState{}, false
	}
	sysCount := 0
	for sysCount < len(canonical) && canonical[sysCount].Role == provider.RoleSystem {
		sysCount++
	}
	// tl2366: 主记录 full anchor 带覆盖声明时，活尾边界以主记录为准 — 侧车
	// 旧 CoveredCount 是已被平移/拒绝的旧边界，书签链不得重新接受为拼装边界
	// （防旧段重放）。存量会话（无 usable anchor）时侧车 n 仍是唯一边界事实。
	if anchorCovered, anchorIdx, hasAnchor := canonicalFullAnchorCoverage(canonical); hasAnchor {
		if anchorCovered <= sysCount || anchorCovered > anchorIdx {
			// 主记录声明越过锚位/未覆盖对话：canonical lane 刚据此拒绝的异常
			// 形态，书签链同样拒绝（同门 fail-closed，不降格接受）。
			return CompactionState{}, false
		}
		if n < anchorCovered {
			slog.Warn("agent: bookmark lane re-anchored to the canonical coverage boundary (tl2366)",
				"writer", SessionWriterID(),
				"sidecar_covered", n,
				"canonical_covered", anchorCovered,
				"anchor_index", anchorIdx)
		}
		n = anchorCovered
	}
	body := make([]provider.Message, 0, sysCount+len(chain)+len(canonical)-n)
	body = append(body, canonical[:sysCount]...)
	for _, idx := range chain {
		body = append(body, st.Projection.Messages[idx])
	}
	body = append(body, canonical[n:]...)
	covered := len(canonical)
	projected, _, err := rebasePinnedContextProjection(projectionMessagesPreservingPinnedContext(body), canonical, covered)
	if err != nil {
		return CompactionState{}, false
	}
	if len(projected) == 0 {
		return CompactionState{}, false
	}
	now := time.Now().UTC()
	projectionVersion := st.Projection.ProjectionVersion + 1
	sourceTokens := 0
	projectionTokens := 0
	if a != nil {
		sourceTokens = a.estimatedVisibleRequestTokens(canonical)
		projectionTokens = a.estimatedVisibleRequestTokens(projected)
	}
	summaryHash := summaryContentHash(unwrapSummaryText(st.Projection.Messages[anchor]))
	recovered := CompactionState{
		SchemaVersion:     compactionStateSchemaCurrent,
		TranscriptVersion: st.TranscriptVersion,
		Generation:        st.Generation + 1,
		PromptCacheKey:    st.PromptCacheKey,
		FoldRanges:        st.FoldRanges,
		Recall:            inheritRecallLedger(st, st.Generation+1, coveredPrefixHash(canonical, covered)),
		Projection: ContextProjection{
			Messages:             projected,
			TranscriptVersion:    st.TranscriptVersion,
			ProjectionVersion:    projectionVersion,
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
			OperationID:       fmt.Sprintf("bookmark-recovery-%d-%s", projectionVersion, shortHash8(coveredPrefixHash(canonical, covered))),
			Status:            "applied",
			Action:            "summary",
			Trigger:           "bookmark_recovery",
			SourceProjection:  st.Projection.ProjectionVersion,
			ProjectionVersion: projectionVersion,
			CoveredCount:      covered,
			CoveredPrefixHash: coveredPrefixHash(canonical, covered),
			SummaryHash:       summaryHash,
			InputTokens:       sourceTokens,
			ResultTokens:      projectionTokens,
			SavedTokens:       max(0, sourceTokens-projectionTokens),
			Reason:            "bookmark-anchored projection recovery after a covered-prefix hash mismatch (tl2128)",
			CreatedAt:         now,
		},
		UpdatedAt: now,
	}
	if !projectionValid(recovered, canonical) {
		// Defensive: the rebuild is valid by construction; refuse rather than
		// install anything the validator would drop on the next read.
		return CompactionState{}, false
	}
	slog.Warn("agent: projection sidecar body recovered — bookmark-anchored rebuild (tl2128)",
		"writer", SessionWriterID(),
		"covered_count", n,
		"recovered_covered_count", covered,
		"anchor_index", anchor,
		"anchor_kind", summaryKindOf(st.Projection.Messages, anchor),
		"chain_length", len(chain),
		"canonical_messages", len(canonical),
		"stored_prefix_hash", shortHash8(st.Projection.CoveredPrefixHash),
		"recovered_prefix_hash", shortHash8(recovered.Projection.CoveredPrefixHash),
		"canonical_tokens", sourceTokens,
		"recovered_view_tokens", projectionTokens)
	return recovered, true
}
