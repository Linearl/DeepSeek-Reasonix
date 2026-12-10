package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
// failure: completed chunk digests + their slices, sealed at the fold's
// canonical tail. Called from chunkedFoldSummary's error return.
func (a *Agent) stashSegmentedCarry(fold []provider.Message, chunks [][]provider.Message, digests []string) {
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
	foldFP := make([]string, len(fold))
	for i, msg := range fold {
		foldFP[i] = singleMessageFingerprint(msg)
	}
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
	a.sess.compaction.segmentedCarry.Store(newSegmentedRunCarry(fold, items, canonical, end))
	slog.Warn("agent: segmented carry stashed — the next pass folds only the missing chunks and the tail delta",
		"chunks", len(chunks), "completed", completed,
		"fold_messages", len(fold), "canonical_end", end)
}

// tryResumeSegmentedCarry consumes the stash on the next segmented entry:
// validate (TTL + content anchor), summarize only the missing chunks and the
// canonical tail delta, merge everything oldest-first. Returns
// (digest, consumed, error); consumed=false keeps the fresh full run.
func (a *Agent) tryResumeSegmentedCarry(ctx context.Context, instructions string, progress func(done, total int), run *chunkedSummaryRun) (string, bool, error) {
	if a == nil {
		return "", false, nil
	}
	carry := a.sess.compaction.segmentedCarry.Load()
	if carry == nil {
		return "", false, nil
	}
	clear := func(reason string) {
		a.sess.compaction.segmentedCarry.Store(nil)
		slog.Info("agent: segmented carry dropped", "reason", reason)
	}
	if time.Since(carry.at) > segmentedCarryTTL {
		clear("ttl expired")
		return "", false, nil
	}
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
	delta := canonical[end:]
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
	slog.Info("agent: segmented carry resumed — folding only the missing chunks and the tail delta",
		"items", len(carry.items), "reused", reused, "missing", len(carry.items)-reused,
		"delta_messages", len(delta), "delta_chunks", len(deltaChunks),
		"delta_tokens", a.estimatedPromptTokens(delta))
	if err := run.requireCalls(minimumChunkedSummaryCalls(len(todo))); err != nil {
		return "", false, fmt.Errorf("segmented carry resume: %w", err)
	}
	wrapped := progress
	if progress != nil {
		wrapped = func(done, totalNow int) {
			progress(doneBase+done, total)
		}
	}
	newDigests, err := a.summarizeChunksToDigests(ctx, todo, instructions, wrapped, run)
	// On a second stale verdict, re-stash the progressed state so the NEXT
	// pass continues the same incremental chain instead of restarting at zero.
	restash := func() {
		next := newSegmentedRunCarry(
			append(append([]provider.Message(nil), carry.fold...), delta...),
			mergeCarryItems(carry.items, deltaChunks, newDigests),
			canonical, len(canonical))
		a.sess.compaction.segmentedCarry.Store(next)
		slog.Warn("agent: segmented carry re-stashed after a stale resume failure",
			"items", len(next.items), "err", err)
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
	mergeInstructions := extractMergeInstructionWithFocus(instructions)
	text, err := a.mergeFragmentsWithRun(ctx, digests, mergeInstructions, run, 0)
	if err != nil {
		if errors.Is(err, errCompressStaleContext) {
			restash()
		}
		return "", true, err
	}
	a.sess.compaction.segmentedCarry.Store(nil)
	return text, true, nil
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
