package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/provider"
)

// tl2120r3 L2（拍板 A「护栏 5min 过期后 stale 失败→增量重试折叠尾部增量，
// 不再整轮作废」）：分段跑 7~12 分钟 ≫ compactionAwaitBound（5min），窗口内
// 任何写入（切 tab/steer/心跳）都会让 commit CAS 失配 → errCompressStaleContext
// → 整轮作废（20261210 07:54 现场：16 段烧完 7.5 分钟后整体丢弃）。携带面把
// 已完成的段摘要连同其消息切片留在内存；下一个分段 pass 用 tl2128 书签面同款
// 内容锚（coveredPrefixHash + 全窗指纹核对）验证后，只补摘要「缺失段+尾部增量」
// 再合并——已花的请求不重烧。仅内存态：进程重启即失（下一个 pass 全量重跑，
// non-goal: 持久化）；sidecar 零触碰（读路径多形态兼容纪律）。
//
// 破坏面边界：carry fold 是死 pass 的 plan 视图切片（不可变引用，消息内容全
// 库约定不改写）；resume 装的摘要覆盖面 ⊇ 新 plan 的 fold（头部/尾部保留语义
// 在 stale 重试下放宽为「全量覆盖」，代价=把本应 verbatim 保留的尾部也折进
// 摘要——比整轮作废便宜一个量级）。

// segmentedCarryTTL bounds how long a stashed carry stays eligible. A carry
// older than this describes a session the user has likely reworked — the
// fresh pass runs full instead. A var so tests can shrink it.
var segmentedCarryTTL = 30 * time.Minute

// segmentedCarryScanBack caps the backward canonical scan when locating the
// carry fold's tail: the delta between stash and resume is minutes of writes,
// not thousands of messages. Past the cap the locate gives up (carry dropped).
const segmentedCarryScanBack = 4096

// segmentedCarryItem is one chunk of the carried fold: its message slice
// (in-memory reference) and, when the fragment request landed before the
// stale verdict, its digest.
type segmentedCarryItem struct {
	chunk  []provider.Message
	digest string
	done   bool
}

// segmentedRunCarry is the stash: the fold the digests collectively describe,
// one item per chunk (oldest first), the content seal of the canonical prefix
// the fold covered, and per-message fingerprints of the fold for the resume
// verification.
type segmentedRunCarry struct {
	// fold is the model-input form fold the digests describe. Message slices
	// are shared references into the dead pass's plan — never mutated.
	fold []provider.Message
	// foldFP[i] fingerprints fold[i] through the coveredPrefixHash pipeline.
	foldFP []string
	// items are the chunks oldest-first with their digests when complete.
	items []segmentedCarryItem
	// anchorEnd is the canonical index (exclusive) the fold reached at stash
	// time; anchorHash seals canonical[:anchorEnd] (coveredPrefixHash).
	anchorEnd  int
	anchorHash string
	at         time.Time
	// tl2369: the verified merged digest when every carried segment finished
	// and the tree-reduce landed (empty = segment-level stash only). A commit
	// conflict after the merge keeps this so the next pass retries the INSTALL
	// without re-summarizing; cleared once the install is confirmed.
	merged string
	// mergedDegraded reports that merged carries the provider-truncation tail
	// marker (tl2120r3 L3①) — the reuse keeps the marker visible.
	mergedDegraded bool
	// instructionsFP is the summary instructions the carried digests/merged
	// text were produced under; a changed instruction re-merges instead of
	// installing the stale-shape digest verbatim.
	instructionsFP string
}

// singleMessageFingerprint prices one message through the exact
// coveredPrefixHash pipeline (modelInputMessages → SanitizeToolPairing).
func singleMessageFingerprint(msg provider.Message) string {
	return providerVisibleFingerprint(provider.SanitizeToolPairing(modelInputMessages([]provider.Message{msg})))
}

// locateCarryFoldTail finds the carry fold's window inside the CURRENT
// canonical by content: bounded backward scan for the last
// segmentedCarryTailSeq messages, then a full-window fingerprint comparison.
// Returns the exclusive end index. Append-only canonical makes the latest
// occurrence the right one.
func locateCarryFoldTail(canonical []provider.Message, foldFP []string) (int, bool) {
	const seq = 3
	m, n := len(foldFP), len(canonical)
	if m < seq || n < m {
		return 0, false
	}
	low := m - 1
	if n-segmentedCarryScanBack > low {
		low = n - segmentedCarryScanBack
	}
	tailFP := make([]string, seq)
	for i := 0; i < seq; i++ {
		tailFP[i] = foldFP[m-seq+i]
	}
	for end := n; end >= low+1; end-- {
		matched := true
		for i := 0; i < seq; i++ {
			if singleMessageFingerprint(canonical[end-seq+i]) != tailFP[i] {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		// Tail sequence hit — verify the WHOLE window before trusting it.
		start := end - m
		if start < 0 {
			continue
		}
		ok := true
		for i := 0; i < m; i++ {
			if singleMessageFingerprint(canonical[start+i]) != foldFP[i] {
				ok = false
				break
			}
		}
		if ok {
			return end, true
		}
	}
	return 0, false
}

// newSegmentedRunCarry assembles the stash: fold fingerprints for the resume
// verification and the coveredPrefixHash seal over the canonical prefix the
// fold covers.
func newSegmentedRunCarry(fold []provider.Message, items []segmentedCarryItem, canonical []provider.Message, end int) *segmentedRunCarry {
	foldFP := make([]string, len(fold))
	for i, msg := range fold {
		foldFP[i] = singleMessageFingerprint(msg)
	}
	return &segmentedRunCarry{
		fold:       fold,
		foldFP:     foldFP,
		items:      items,
		anchorEnd:  end,
		anchorHash: coveredPrefixHash(canonical, end),
		at:         time.Now(),
	}
}

// stashSegmentedCarry captures a dead segmented run on a stale-context
// failure (or, tl2369, a completed run whose digest has not installed yet):
// completed chunk digests + their slices, sealed at the fold's canonical
// tail. merged carries the verified tree-reduce output when the whole run
// finished (empty = segment-level stash only); instructions anchors the
// digest shape. Called from chunkedFoldSummary's error and success returns.
func (a *Agent) stashSegmentedCarry(fold []provider.Message, chunks [][]provider.Message, digests []string, merged, instructions string) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	if len(chunks) == 0 || len(digests) != len(chunks) {
		return
	}
	completed := 0
	for _, d := range digests {
		if d != "" {
			completed++
		}
	}
	if completed == 0 {
		return
	}
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	foldFP := foldFingerprints(fold)
	end, ok := locateCarryFoldTail(canonical, foldFP)
	if !ok {
		// The fold tail is not canonical-sourced (projection-body fold or
		// already-rewritten view) — no content anchor, no carry.
		return
	}
	items := make([]segmentedCarryItem, len(chunks))
	for i, chunk := range chunks {
		items[i] = segmentedCarryItem{chunk: chunk, digest: digests[i], done: digests[i] != ""}
	}
	carry := newSegmentedRunCarry(fold, items, canonical, end)
	carry.merged = merged
	carry.mergedDegraded = strings.Contains(merged, truncatedDigestTailMarker)
	carry.instructionsFP = instructions
	a.sess.compaction.segmentedCarry.Store(carry)
	if merged != "" {
		// tl2369 故障①：摘要产物在提交前就留有可复用形态——提交冲突/保存
		// 异常时下一轮零请求复用，确认安装后才清场（clearSegmentedCarry）。
		slog.Warn("agent: segmented digest carry stashed — the next pass retries the install without re-summarizing",
			"chunks", len(chunks), "completed", completed,
			"fold_messages", len(fold), "canonical_end", end,
			"degraded", carry.mergedDegraded)
		return
	}
	slog.Warn("agent: segmented carry stashed — the next pass folds only the missing chunks and the tail delta",
		"chunks", len(chunks), "completed", completed,
		"fold_messages", len(fold), "canonical_end", end)
}

// clearSegmentedCarry drops the stash at a named lifecycle point (tl2369
// 范围1「仅在确认应用后按原生命周期清理」): the install is confirmed (the
// digest is now the projection's own history), or the candidate was
// deterministically rejected (reusing the digest would loop the same
// rejection). Stale-commit conflicts do NOT clear it — that stash is the
// resume path.
func (a *Agent) clearSegmentedCarry(reason string) {
	if a == nil || a.sess.compaction.segmentedCarry.Load() == nil {
		return
	}
	a.sess.compaction.segmentedCarry.Store(nil)
	slog.Info("agent: segmented carry cleared", "reason", reason)
}

// tryResumeSegmentedCarry consumes the stash on the next segmented entry.
// tl2369 重写（保底②）：验证面三级——TTL、本轮 plan fold 的内容前缀对齐
// （「仅补本次允许折叠的新增部分」，受保护尾部由本轮规划排除，不再从旧
// 终点一直取到主记录末尾）、canonical 锚（改写面第二道闸）。消费分支：
//
//   - 无待处理段（全段完成且无新增）且有已验证合并文本、指令未变：直接
//     返回该文本，零模型请求（故障②的正面形态——提交冲突后的零请求重装）；
//   - 无待处理段但无合并文本（合并阶段被打断）或指令已变：只进必要的
//     合并，禁止调用空分段执行器（故障②）；
//   - 有缺失段/新增段：只补这些段再合并；补段中途再次失效时 restash 按
//     索引收回本轮已完成的段（故障③）。
//
// resume 成功不立即清场：摘要产物升级进 carry（merged 记录），由安装确认
// 点（commitAndAnnounceFoldInstall 成功）clearSegmentedCarry 释放——提交链
// 在此之间失败时下一轮零请求复用（故障①）。返回 (digest, consumed, error)；
// consumed=false keeps the fresh full run.
func (a *Agent) tryResumeSegmentedCarry(ctx context.Context, fold []provider.Message, instructions string, progress func(done, total int), run *chunkedSummaryRun) (string, bool, error) {
	if a == nil || len(fold) == 0 {
		return "", false, nil
	}
	carry := a.sess.compaction.segmentedCarry.Load()
	if carry == nil {
		return "", false, nil
	}
	clear := func(reason string) {
		a.clearSegmentedCarry(reason)
	}
	if time.Since(carry.at) > segmentedCarryTTL {
		clear("ttl expired")
		return "", false, nil
	}
	// tl2369 范围2：carry 的折叠窗必须是本轮 plan fold 的内容前缀。前缀
	// 不匹配=折叠区改写/规划边界移动——歧义即拒绝复用（全量重跑），绝不
	// 把旧摘要装进不同的折叠范围。
	newFP := make([]string, len(fold))
	for i, msg := range fold {
		newFP[i] = singleMessageFingerprint(msg)
	}
	if len(carry.foldFP) > len(newFP) {
		clear("planned fold shrank below the carried window")
		return "", false, nil
	}
	for i := 0; i < len(carry.foldFP); i++ {
		if newFP[i] != carry.foldFP[i] {
			clear("planned fold diverged from the carried window")
			return "", false, nil
		}
	}
	// canonical 锚验证保留（第二道闸）：折叠窗本身未在 canonical 中被改写。
	canonical, _ := a.sess.conversation.snapshotMessagesVersion()
	if len(canonical) < len(carry.foldFP) {
		clear("canonical shorter than the carried fold")
		return "", false, nil
	}
	end, ok := locateCarryFoldTail(canonical, carry.foldFP)
	if !ok || coveredPrefixHash(canonical, end) != carry.anchorHash {
		clear("fold window no longer matches the canonical prefix")
		return "", false, nil
	}
	// 新增部分=本轮 plan fold 超出携带窗的部分（受保护尾部天然不在其中）。
	delta := fold[len(carry.foldFP):]
	deltaChunks := a.splitExtractChunks(delta, extractChunkOverlapTokens, a.extractChunkSizes())
	reused, todo := 0, make([][]provider.Message, 0, len(carry.items))
	doneBase := 0
	for _, item := range carry.items {
		if item.done {
			reused++
			doneBase++
		} else {
			todo = append(todo, item.chunk)
		}
	}
	for _, chunk := range deltaChunks {
		todo = append(todo, chunk)
	}
	total := len(carry.items) + len(deltaChunks)
	slog.Info("agent: segmented carry resumed — folding only the missing chunks and the planned delta",
		"items", len(carry.items), "reused", reused, "missing", len(carry.items)-reused,
		"delta_messages", len(delta), "delta_chunks", len(deltaChunks),
		"delta_tokens", a.estimatedPromptTokens(delta),
		"merged_ready", carry.merged != "", "instructions_changed", carry.instructionsFP != instructions)

	// tl2370: the reuse fact rides the pass stats (复用不重发) — carried
	// digests never re-send a request, so ReusedSegments grows without
	// SegmentRequests.
	run.setReusedSegments(reused)

	// tl2369 故障②：无待处理段禁止进分段执行器——直接使用已验证结果或只
	// 进必要的合并。
	if len(todo) == 0 {
		return a.resumeSegmentedCarryWithoutPending(ctx, carry, fold, canonical, instructions, progress, run, total)
	}

	if err := run.requireCalls(minimumChunkedSummaryCalls(len(todo))); err != nil {
		return "", false, fmt.Errorf("segmented carry resume: %w", err)
	}
	wrapped := progress
	if progress != nil {
		wrapped = func(done, totalNow int) {
			progress(doneBase+done, total)
		}
	}
	// tl2369 故障③：summarizeChunksToDigests 失败也返回索引对齐的部分
	// digests——restash 收回本轮已完成的段，不因某段失败抹去其他段。
	newDigests, err := a.summarizeChunksToDigests(ctx, todo, instructions, wrapped, run)
	restash := func() {
		a.restashSegmentedCarry(carry, fold, deltaChunks, newDigests, canonical, instructions)
	}
	if err != nil {
		if errors.Is(err, errCompressStaleContext) {
			restash()
		}
		return "", true, err
	}
	// Fill the placeholders in order: missing carry chunks first (their
	// oldest-first positions), then the delta chunks.
	digests := make([]string, 0, total)
	k := 0
	for _, item := range carry.items {
		if item.done {
			digests = append(digests, item.digest)
			continue
		}
		digests = append(digests, newDigests[k])
		k++
	}
	digests = append(digests, newDigests[k:]...)
	// tl2370: segment pool complete — card reads 分段完成 → 合并中 → (after
	// the verified merge below) 待提交.
	run.setStage(compactionStageSegmentsDone)
	run.setStage(compactionStageMerging)
	mergeInstructions := extractMergeInstructionWithFocus(instructions)
	text, mergeErr := a.mergeFragmentsWithRun(ctx, digests, mergeInstructions, run, 0)
	if mergeErr != nil {
		if errors.Is(mergeErr, errCompressStaleContext) {
			restash()
		}
		return "", true, mergeErr
	}
	a.upgradeSegmentedCarry(carry, fold, canonical, text, instructions)
	run.setStage(compactionStageCommitting)
	return text, true, nil
}

// resumeSegmentedCarryWithoutPending is the all-done/no-delta branch (tl2369
// 故障②): reuse the verified merged digest verbatim when the instructions
// match (zero model requests), or run only the necessary merge — the empty
// segment executor is never called.
func (a *Agent) resumeSegmentedCarryWithoutPending(ctx context.Context, carry *segmentedRunCarry, fold, canonical []provider.Message, instructions string, progress func(done, total int), run *chunkedSummaryRun, total int) (string, bool, error) {
	if carry.merged != "" && carry.instructionsFP == instructions {
		if carry.mergedDegraded {
			slog.Warn("agent: segmented carry reuses a degraded (tail-truncated) digest — the truncation marker stays in the text",
				"items", len(carry.items))
		}
		if progress != nil {
			progress(total, total)
		}
		slog.Info("agent: segmented carry reused the verified merged digest — zero model requests",
			"items", len(carry.items), "degraded", carry.mergedDegraded)
		// tl2370: zero-request reuse — the card jumps straight to 待提交 (the
		// verified digest only waits for the install chain).
		run.setStage(compactionStageCommitting)
		return carry.merged, true, nil
	}
	mergeReason := "no merged digest carried"
	if carry.merged != "" {
		mergeReason = "summary instructions changed"
	}
	digests := carryDigests(carry)
	// tl2370: every carried segment is reused here — the merge-only resume
	// sends ZERO segment requests, and the card reads 分段完成 → 合并中.
	run.setStage(compactionStageSegmentsDone)
	run.setStage(compactionStageMerging)
	mergeInstructions := extractMergeInstructionWithFocus(instructions)
	text, mergeErr := a.mergeFragmentsWithRun(ctx, digests, mergeInstructions, run, 0)
	if mergeErr != nil {
		if errors.Is(mergeErr, errCompressStaleContext) {
			a.restashSegmentedCarry(carry, fold, nil, carryDigests(carry), canonical, instructions)
		}
		return "", true, fmt.Errorf("segmented carry merge-only resume (%s): %w", mergeReason, mergeErr)
	}
	a.upgradeSegmentedCarry(carry, fold, canonical, text, instructions)
	run.setStage(compactionStageCommitting)
	return text, true, nil
}

// carryDigests returns the completed digests of a carry, oldest-first.
func carryDigests(carry *segmentedRunCarry) []string {
	out := make([]string, 0, len(carry.items))
	for _, item := range carry.items {
		if item.done {
			out = append(out, item.digest)
		}
	}
	return out
}

// restashSegmentedCarry re-seals the progressed state after a failed resume
// so the NEXT pass continues the same incremental chain instead of restarting
// at zero. newDigests is the index-aligned partial digest list summarizeChunks
// ToDigests returned for the todo list (nil entries = segments that did not
// finish); deltaChunks is nil when the failure predates any delta work. The
// seal rides the NEW fold's canonical tail (tl2369：折叠窗=本轮 plan fold，
// 锚点同源)——a fold whose window is not canonical-sourced cannot anchor and
// the carry is dropped (the same conservative gate the fresh stash uses).
func (a *Agent) restashSegmentedCarry(carry *segmentedRunCarry, fold []provider.Message, deltaChunks [][]provider.Message, newDigests []string, canonical []provider.Message, instructions string) {
	items := mergeCarryItems(carry.items, deltaChunks, newDigests)
	end, ok := locateCarryFoldTail(canonical, foldFingerprints(fold))
	if !ok {
		a.clearSegmentedCarry("restash fold has no canonical anchor")
		return
	}
	next := newSegmentedRunCarry(fold, items, canonical, end)
	next.instructionsFP = instructions
	a.sess.compaction.segmentedCarry.Store(next)
	done := 0
	for _, item := range items {
		if item.done {
			done++
		}
	}
	slog.Warn("agent: segmented carry re-stashed after a stale resume failure",
		"items", len(items), "done", done, "total", len(items), "canonical_end", end)
}

// upgradeSegmentedCarry promotes a finished resume's verified merged digest
// into the stash: the segments are all done, the digest describes exactly the
// planned fold, and only the install confirmation (clearSegmentedCarry) or a
// content-invalidating verdict may retire it now (tl2369 故障①).
func (a *Agent) upgradeSegmentedCarry(carry *segmentedRunCarry, fold []provider.Message, canonical []provider.Message, merged, instructions string) {
	items := make([]segmentedCarryItem, len(carry.items))
	copy(items, carry.items)
	end, ok := locateCarryFoldTail(canonical, foldFingerprints(fold))
	if !ok {
		a.clearSegmentedCarry("upgraded fold has no canonical anchor")
		return
	}
	next := newSegmentedRunCarry(fold, items, canonical, end)
	next.merged = merged
	next.mergedDegraded = strings.Contains(merged, truncatedDigestTailMarker)
	next.instructionsFP = instructions
	a.sess.compaction.segmentedCarry.Store(next)
}

// foldFingerprints fingerprints a fold's messages through the coveredPrefix
// Hash pipeline, one per message.
func foldFingerprints(fold []provider.Message) []string {
	fp := make([]string, len(fold))
	for i, msg := range fold {
		fp[i] = singleMessageFingerprint(msg)
	}
	return fp
}

// mergeCarryItems zips the previous items and the delta chunks with the
// pool's digests back into one oldest-first item list. The pool digests are
// consumed in the exact order todo was built: missing carry chunks first
// (prev order), then the delta chunks.
func mergeCarryItems(prev []segmentedCarryItem, deltaChunks [][]provider.Message, newDigests []string) []segmentedCarryItem {
	k := 0
	take := func() segmentedCarryItem {
		if k < len(newDigests) && newDigests[k] != "" {
			d := newDigests[k]
			k++
			return segmentedCarryItem{digest: d, done: true}
		}
		if k < len(newDigests) {
			k++
		}
		return segmentedCarryItem{}
	}
	items := make([]segmentedCarryItem, 0, len(prev)+len(deltaChunks))
	for _, item := range prev {
		if item.done {
			items = append(items, item)
			continue
		}
		next := take()
		next.chunk = item.chunk
		items = append(items, next)
	}
	for _, chunk := range deltaChunks {
		next := take()
		next.chunk = chunk
		items = append(items, next)
	}
	return items
}
