package agent

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"log/slog"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"time"
)

// Chunked session recovery summarizes an over-length transcript in
// exponentially decaying fragments and tree-reduces their digests.
// It powers the #9082 in-place compaction fallback.

const (
	// tl2120 单位对齐：全链 tokens 口径（拍板①「max(窗口/8, 64K) tokens」逐
	// 字一致；bytes 只在换算边界出现，显式 ÷4=ASCII bytes/token 基准）。
	// Legacy chunk budgets (design doc 2026-08-18) 原 bytes 表 ÷4 换算成
	// tokens 后作为未知窗口 fallback 与 splitter 机制 fixture 的表。
	extractChunkNewestTokens = 16 << 10
	extractChunkNextTokens   = 32 << 10
	extractChunkThirdTokens  = 64 << 10
	extractChunkFourthTokens = 128 << 10
	extractChunkOldestTokens = 192 << 10
	// tl2105b 增量1（用户 20261208 16:2x 拍板）→ tl2120 单位对齐：阶梯随窗
	// 口缩放——最小（最新）档 = max(窗口/8, 64K) **tokens**（1M→128K tokens），
	// ×2 递增，cap = min(窗口×3/4, 2^n×最小档)（1M→768K tokens）。小窗缩最
	// 细档防请求风暴；多 MB fold 不再被 64KB bytes 语义错位砍成 31 段。
	extractChunkBaseWindowDiv = 8
	extractChunkMinBaseTokens = 64 << 10
	// Adjacent chunks share this much near their boundary so a fact spanning
	// the cut is not lost between digests. 语义=16（bytes，拍板非目标不动）；
	// 消费端显式换算 ÷4 → extractChunkOverlapTokens。
	extractChunkOverlapBytes  = 16 << 10
	extractChunkOverlapTokens = extractChunkOverlapBytes / 4

	// extractFragmentConcurrency bounds the parallel fragment summaries.
	// Fragments are independent LLM calls; running a few concurrently cuts the
	// wall time of a 2M-token fold from tens of minutes to minutes while
	// staying under provider rate limits (same 3-4 in-flight budget the
	// subagent dispatch discipline uses).
	extractFragmentConcurrency = 4
	minMergeInputTokens        = 400
	// A chunked recovery owns the compaction lock and can issue multiple paid
	// requests. Keep the exceptional path finite even when a provider repeatedly
	// truncates a digest without making it smaller.
	maxChunkedSummaryCalls = 64
	maxChunkedMergeDepth   = 8

	// tl2105 缺陷2: a fragment whose digest cannot fit the summarizer output
	// budget fails finish_reason=length, half-splits, re-summarizes both halves
	// and merges them — the 20261208 incident burned four such cycles (14:40/
	// 14:42/14:44/14:45) on the 256-768KB tail chunks. The byte-budget table
	// above never talked to the output budget; the digest ceiling does. A chunk
	// may carry at most bound× the output budget in guarded tokens — 8× is a
	// compression ratio terse bullets comfortably reach, so the digest lands
	// inside the budget without a split-retry cycle. The ceiling tightens the
	// chunk shape; it never blocks one (an unsplittable atomic unit over the
	// ceiling keeps its chunk and the resilient half-split lane stays as the
	// backstop), and it stops splitting past maxDigestSafeChunks so a huge fold
	// cannot multiply past the maxChunkedSummaryCalls budget.
	chunkDigestCompressionBound = 8
)

const extractFragmentInstructionTmpl = `This is fragment %d/%d of an over-length session being recovered after its context exceeded the model window. Compact the preceding fragment into a durable briefing under these exact headings, omitting a heading only if it has no content:

## Standing facts & constraints
## Goal
## Decisions & rationale
## Files & code
## Commands & outcomes
## Errors & fixes
## Pending & next step

Rules: be terse - bullet points and fragments, not prose. Preserve identifiers, paths, and numbers exactly. This fragment sits earlier in the session than newer ones will, so capture everything this fragment establishes even if it may be refined later. Do NOT invent anything not present in the messages; if something is unknown, leave it out rather than guessing. Output only the structured Markdown briefing. Do not call tools. Do not output reasoning.`

const extractMergeInstruction = `The following are sequential fragment briefings of one over-length session, ordered oldest to newest. Merge them into the session's final resume briefing under the same exact headings (## Standing facts & constraints / ## Goal / ## Decisions & rationale / ## Files & code / ## Commands & outcomes / ## Errors & fixes / ## Pending & next step). Later fragments supersede earlier ones - keep the final state of every fact, drop superseded entries, and preserve identifiers, paths, and numbers exactly. Output only the structured Markdown briefing. Do not call tools. Do not output reasoning.`

type extractMessageSpan struct{ lo, hi int }

// extractMessageUnits returns replay-safe units. An assistant tool-call message
// and all of its contiguous results are indivisible because every provider
// adapter sanitizes that pairing immediately before serialization.
func extractMessageUnits(msgs []provider.Message) []extractMessageSpan {
	units := make([]extractMessageSpan, 0, len(msgs))
	for i := 0; i < len(msgs); {
		j := i + 1
		switch {
		case msgs[i].Role == provider.RoleAssistant && len(msgs[i].ToolCalls) > 0:
			for j < len(msgs) && msgs[j].Role == provider.RoleTool {
				j++
			}
		case msgs[i].Role == provider.RoleTool:
			// Keep malformed/orphan result runs together too. Sanitization may drop
			// them, but chunking must never create additional orphan boundaries.
			for j < len(msgs) && msgs[j].Role == provider.RoleTool {
				j++
			}
		}
		units = append(units, extractMessageSpan{lo: i, hi: j})
		i = j
	}
	return units
}

func extractUnitWireBytes(msgs []provider.Message, unit extractMessageSpan, policy provider.SharedWindowInputPolicy) int {
	total := 0
	for _, msg := range msgs[unit.lo:unit.hi] {
		total += messageWireBytes(msg, policy)
	}
	return total
}

func extractInstructionWithFocus(base, instructions string) string {
	if strings.TrimSpace(instructions) == "" {
		return base
	}
	return base + "\n\nAdditional focus for this compaction (prioritize keeping this):\n" + strings.TrimSpace(instructions)
}

func extractFragmentInstruction(index, total int, instructions string) string {
	return extractInstructionWithFocus(fmt.Sprintf(extractFragmentInstructionTmpl, index, total), instructions)
}

func extractMergeInstructionWithFocus(instructions string) string {
	return extractInstructionWithFocus(extractMergeInstruction, instructions)
}

type chunkedSummaryRun struct {
	a     *Agent
	mu    sync.Mutex
	calls int
	usage *provider.Usage
	// tl2105b 增量3 + tl2370: per-fragment states in SOURCE order (children
	// insert at the parent's position); a retired parent stays as history.
	segments []event.CompactionSegment
	segSeq   int
	// tl2370: the pass's request accounting + stage for the progress card.
	// Segment/Merge count ACTUAL wire dispatches; Retry is a declared subset.
	stats event.CompactionRunStats
	stage string
	// tl2120r3 L2: per-chunk digests, oldest first, mirrored under mu so a
	// stale-context failure can stash the finished fragments for the
	// incremental retry (segmentedRunCarry) instead of voiding the run.
	parts []string
}

// Chunked-pass stage tokens (tl2370). Forward-only inside one pass; the
// frontend localizes them (分段中/分段完成/合并中/待提交). "" = no stage
// carried (legacy sender / single-summary pass).
const (
	compactionStageSegments     = "segments"
	compactionStageSegmentsDone = "segments_done"
	compactionStageMerging      = "merging"
	compactionStageCommitting   = "committing"
)

// initParts sizes the digest mirror for one chunked round.
func (r *chunkedSummaryRun) initParts(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.parts = make([]string, n)
}

// setPart records one chunk digest by index.
func (r *chunkedSummaryRun) setPart(i int, digest string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= 0 && i < len(r.parts) {
		r.parts[i] = digest
	}
}

// completedParts returns a copy of the digest mirror.
func (r *chunkedSummaryRun) completedParts() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.parts...)
}

// initSegments seeds one entry per chunk, oldest first; tokens ride the SPLIT
// planner ruler (estimatedPromptTokens — the caliber splitExtractChunks priced
// with). The old estimateMessagesTokens census diverges with content
// (诊断 §4.6) — restoring it fails TestSegmentTokensMatchPlanningCaliber.
func (r *chunkedSummaryRun) initSegments(chunks [][]provider.Message) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.segments = make([]event.CompactionSegment, 0, len(chunks))
	for _, chunk := range chunks {
		r.segSeq++
		r.segments = append(r.segments, event.CompactionSegment{
			Index:    r.segSeq,
			Status:   "pending",
			Messages: len(chunk),
			Tokens:   r.a.estimatedPromptTokens(modelInputMessages(chunk)),
		})
	}
	r.stats = event.CompactionRunStats{PlannedSegments: len(chunks)}
	r.stage = compactionStageSegments
	r.pushSegmentsLocked()
	r.pushStatsLocked()
}

// pushSegmentsLocked hands the current snapshot to the pass meter (caller
// holds r.mu; the meter has its own lock and its own emit gate).
func (r *chunkedSummaryRun) pushSegmentsLocked() {
	if len(r.segments) > 0 {
		cp := make([]event.CompactionSegment, len(r.segments))
		copy(cp, r.segments)
		r.a.compactionLiveSetSegments(cp)
	}
}

// pushStatsLocked hands the current run stats + stage to the pass meter
// (caller holds r.mu).
func (r *chunkedSummaryRun) pushStatsLocked() {
	r.a.compactionLiveSetRunStats(r.stats, r.stage)
}

// segmentRunning marks fragment id in flight.
func (r *chunkedSummaryRun) segmentRunning(id int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if seg := r.segmentLocked(id); seg != nil {
		seg.Status = "running"
		r.pushSegmentsLocked()
	}
}

// segmentDone records a finished fragment's digest output (dual-density
// estimate — the same unit the meter's token readout uses).
func (r *chunkedSummaryRun) segmentDone(id int, outputTokens int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if seg := r.segmentLocked(id); seg != nil {
		seg.Status = "done"
		seg.OutputTokens = outputTokens
		r.pushSegmentsLocked()
	}
}

// segmentSplit retires fragment id and inserts its halves AT the parent's
// position, returning the two child indexes assigned under the SAME lock as
// the insert (tl2370① — the old lastSegmentID()−1 back-derivation ran outside
// that lock and swapped/miss-attributed under the parallel pool; restoring it
// fails TestSegmentSplitConcurrentOwnership). The parent stays as "split"
// history; segmentLocked refuses it, so it can never take a completion event.
func (r *chunkedSummaryRun) segmentSplit(id int, leftMessages, rightMessages int, leftTokens, rightTokens int) (leftID, rightID int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seg := r.segmentLocked(id)
	if seg == nil {
		return 0, 0
	}
	seg.Status = "split"
	leftID, rightID = r.segSeq+1, r.segSeq+2
	children := []event.CompactionSegment{
		{Index: leftID, Messages: leftMessages, Tokens: leftTokens, Status: "pending", Parent: id},
		{Index: rightID, Messages: rightMessages, Tokens: rightTokens, Status: "pending", Parent: id},
	}
	// Insert at the parent's position (source order), parent row first.
	at := r.indexOfSegmentLocked(id)
	out := make([]event.CompactionSegment, 0, len(r.segments)+2)
	out = append(out, r.segments[:at+1]...)
	out = append(out, children...)
	out = append(out, r.segments[at+1:]...)
	r.segments = out
	r.segSeq += 2
	r.stats.SplitCount++
	r.pushSegmentsLocked()
	r.pushStatsLocked()
	return leftID, rightID
}

// indexOfSegmentLocked returns the list position of segment id (-1 when
// absent). Caller holds r.mu.
func (r *chunkedSummaryRun) indexOfSegmentLocked(id int) int {
	for i := range r.segments {
		if r.segments[i].Index == id {
			return i
		}
	}
	return -1
}

func (r *chunkedSummaryRun) segmentLocked(id int) *event.CompactionSegment {
	for i := range r.segments {
		if r.segments[i].Index == id && r.segments[i].Status != "split" {
			return &r.segments[i]
		}
	}
	return nil
}

func newChunkedSummaryRun(a *Agent) *chunkedSummaryRun {
	return &chunkedSummaryRun{a: a}
}

func (r *chunkedSummaryRun) requireCalls(required int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.requireCallsLocked(required)
}

func (r *chunkedSummaryRun) requireCallsLocked(required int) error {
	if required < 0 {
		return fmt.Errorf("invalid chunked summary call reservation (%d)", required)
	}
	if r.calls+required > maxChunkedSummaryCalls {
		return fmt.Errorf("chunked summary call budget exhausted (%d): %d used, %d required", maxChunkedSummaryCalls, r.calls, required)
	}
	return nil
}

func (r *chunkedSummaryRun) summarize(ctx context.Context, fold []provider.Message, instructions string, reserveAfter int, merge, retry bool) (foldSummary, error) {
	if err := ctx.Err(); err != nil {
		return foldSummary{}, err
	}
	// Parallel fragment workers share one run: reserve, count, and usage
	// accounting must be atomic or the maxChunkedSummaryCalls budget can be
	// races past and usage entries lost.
	r.mu.Lock()
	if err := r.requireCallsLocked(1 + reserveAfter); err != nil {
		r.mu.Unlock()
		return foldSummary{}, err
	}
	r.calls++
	r.mu.Unlock()
	res, err := r.a.foldToSummary(ctx, fold, instructions)
	// tl2370: account this attempt's sends on return (a 429'd attempt still
	// reached the wire; its usage is discarded when the resume overwrites res).
	r.accountDispatch(res, merge, retry)
	// Task 330: a mid-chain 429 waits THIS fragment out and resumes it - the
	// already-summarized siblings are not redone (per-fragment wait, not a
	// whole-chain restart). The resume call passes the shared budget like any
	// other, so a rate-limited wait can't silently double-spend the run.
	if err != nil && summaryRateLimited(err) && ctx.Err() == nil {
		wait := summaryRateLimitWait(err)
		slog.Info("agent: summary fragment rate limited — waiting to resume",
			"messages", len(fold), "wait_s", int(wait/time.Second), "err", err)
		r.mu.Lock()
		budgetErr := r.requireCallsLocked(1)
		if budgetErr == nil {
			r.calls++
		}
		r.mu.Unlock()
		if budgetErr != nil {
			return res, err
		}
		select {
		case <-ctx.Done():
			return res, ctx.Err()
		case <-time.After(wait):
		}
		res, resumeErr := r.a.foldToSummary(ctx, fold, instructions)
		if resumeErr == nil {
			slog.Info("agent: summary fragment resumed after rate-limit wait",
				"messages", len(fold))
		}
		// The resume re-sends the SAME content: it counts as a retry (a
		// declared subset of the merge/segment category, tl2370).
		r.accountDispatch(res, merge, true)
		return res, resumeErr
	}
	return res, err
}

// summarizeSegment is the fragment-summary entry (kind: segment).
func (r *chunkedSummaryRun) summarizeSegment(ctx context.Context, fold []provider.Message, instructions string, reserveAfter int) (foldSummary, error) {
	return r.summarize(ctx, fold, instructions, reserveAfter, false, false)
}

// summarizeMerge is the merge entry (kind: merge); retry marks the
// input-shrunk re-send of the same group (tl2120r3 L3②).
func (r *chunkedSummaryRun) summarizeMerge(ctx context.Context, fold []provider.Message, instructions string, reserveAfter int, retry bool) (foldSummary, error) {
	return r.summarize(ctx, fold, instructions, reserveAfter, true, retry)
}

// accountDispatch folds one logical call's ACTUAL wire sends into the pass
// stats (tl2370): the provider layer's HTTP attempt count (≥1 once the wire
// was reached, 0 = never left, e.g. admission rejection). 逻辑调用(r.calls)
// 与实际发送分开计数. Caller does NOT hold r.mu (takes it).
func (r *chunkedSummaryRun) accountDispatch(res foldSummary, merge, retry bool) {
	sends := 0
	if res.Usage != nil && res.Usage.RequestCount > 0 {
		sends = res.Usage.RequestCount
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// tl2370: the run usage aggregate keeps the pre-refactor behavior — every
	// attempt's usage folds in here (the refactor had dropped this line and
	// voided the fold telemetry's RequestCount aggregate; caught by
	// TestChunkedFallbackPreservesFocusAndAggregatesTelemetry).
	r.usage = mergeSamplingUsage(r.usage, res.Usage)
	if merge {
		r.stats.MergeRequests += sends
	} else {
		r.stats.SegmentRequests += sends
	}
	if retry && sends > 0 {
		r.stats.RetryRequests += sends
	}
	r.pushStatsLocked()
}

// setStage advances the pass stage (tl2370). Forward-only by convention;
// late setStage calls after the meter stopped are no-ops (the meter gates).
func (r *chunkedSummaryRun) setStage(stage string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stage == stage {
		return
	}
	r.stage = stage
	r.pushStatsLocked()
}

// setReusedSegments records how many digests the incremental carry served
// without a re-send (tl2370 复用不重发).
func (r *chunkedSummaryRun) setReusedSegments(n int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.ReusedSegments = n
	r.pushStatsLocked()
}

// legacyExtractChunkSizes is the pre-tl2105b fixed table, unchanged: the
// unknown-window fallback and the splitter-mechanics fixture table.
func legacyExtractChunkSizes() []int {
	return []int{
		extractChunkNewestTokens,
		extractChunkNextTokens,
		extractChunkThirdTokens,
		extractChunkFourthTokens,
		extractChunkOldestTokens,
	}
}

// extractChunkSizes returns the per-chunk **token** budgets from newest to
// oldest, scaled to the effective window (tl2105b 增量1 → tl2120 单位对齐，
// 拍板①逐字): smallest tier max(窗口/8, 64K tokens), doubling, capped at
// min(窗口×3/4, 2^n×最小档). Chunks older than the ladder stay at the cap —
// coarse folding is fine for ancient history. Unknown windows keep the
// legacy table (原 bytes 表 ÷4 显式换算). 消费端计量=tokens 可加尺
// (estimatedPromptTokens，tl2120r3 L1)——档位语义是「每段内容量」，每请求
// 常数（tool schema/输出预算）不在档位语义内，由 pre-send admission 管。
func (a *Agent) extractChunkSizes() []int {
	window := a.effectiveContextWindow()
	if window <= 0 {
		return legacyExtractChunkSizes()
	}
	base := max(extractChunkMinBaseTokens, window/extractChunkBaseWindowDiv)
	capTokens := window * 3 / 4
	if capTokens <= base {
		return []int{base}
	}
	tiers := make([]int, 0, 4)
	for cur := base; cur < capTokens; cur *= 2 {
		tiers = append(tiers, cur)
	}
	return append(tiers, capTokens)
}

func minimumChunkedSummaryCalls(chunkCount int) int {
	if chunkCount <= 0 {
		return 0
	}
	if chunkCount == 1 {
		return 1
	}
	return chunkCount + 1
}

// messageWireBytes approximates the provider-visible transcript footprint of
// one message. chunkedFoldSummary first removes local-only/raw fields through
// modelInputMessages, so local storage metadata cannot distort boundaries.
func messageWireBytes(msg provider.Message, policy provider.SharedWindowInputPolicy) int {
	chars, _, _ := requestCalibrationTextShape(provider.Request{Messages: []provider.Message{msg}}, policy)
	n := int(chars) + len(msg.ReasoningID) + len(msg.ReasoningStatus) + len(msg.ReasoningSignature)
	for _, tc := range msg.ToolCalls {
		n += len(tc.ThoughtSignature)
	}
	for _, img := range msg.Images {
		n += len(img)
	}
	return n
}

// splitExtractChunks splits messages newest-tail-first into chunks following
// the exponential size table, with adjacent chunks sharing `overlapTokens`
// around their boundary. Boundaries never split a replay-safe message unit:
// tool calls and their contiguous results stay together even when that
// overshoots the budget. Returns chunks oldest-first. A transcript smaller
// than the newest chunk yields a single chunk covering everything. sizes
// comes from (a.)extractChunkSizes — the window-scaled **token** ladder
// (tl2120 单位对齐，拍板①) or the legacy converted table; 单元计量=
// estimatedPromptTokens（tl2120 r3 L1）：同一校准尺的**可加**形态——
// guardedSummaryInputTokens 每次计量都把整份 tool schema 与输出预算打包进
// 请求形状（estimatedVisibleRequestTokens），逐单元求和系统性虚高
// (U−1)×schema ≈ 10×（包147 装机现场：909K fold 被「看成」10.4M，ladder
// 4 段被切成 16 段乱排 12.5K~223.7K）。切分尺只量内容；schema 是每请求
// 常数，归 pre-send admission 管。两把尺同源（estimatedShapeTokens），
// 语义分工不同，非双真相源。
func (a *Agent) splitExtractChunks(msgs []provider.Message, overlapTokens int, sizes []int) [][]provider.Message {
	if len(msgs) == 0 {
		return nil
	}
	if len(sizes) == 0 {
		sizes = legacyExtractChunkSizes()
	}
	units := extractMessageUnits(msgs)
	unitTokens := make([]int, len(units))
	for i, u := range units {
		unitTokens[i] = a.estimatedPromptTokens(msgs[u.lo:u.hi])
	}
	var spans []extractMessageSpan // unit indexes, newest -> oldest
	end := len(units)
	for i := 0; end > 0; i++ {
		size := sizes[min(i, len(sizes)-1)]
		if i > 0 {
			size -= overlapTokens // the shared boundary region is counted by the newer chunk
		}
		lo := end
		acc := 0
		for lo > 0 && acc < size {
			lo--
			acc += unitTokens[lo]
		}
		spans = append(spans, extractMessageSpan{lo: lo, hi: end})
		end = lo
	}
	// Widen every older chunk's right edge into its newer neighbor's head so
	// the shared overlap region is summarized twice, keeping boundary facts
	// in both digests.
	for j := 1; j < len(spans); j++ {
		hi := spans[j].hi // the older chunk ends where the newer one begins
		acc := 0
		for hi < spans[j-1].hi && acc < overlapTokens {
			acc += unitTokens[hi]
			hi++
		}
		spans[j].hi = hi
	}
	chunks := make([][]provider.Message, 0, len(spans))
	for _, current := range slices.Backward(spans) { // oldest first
		lo := units[current.lo].lo
		hi := units[current.hi-1].hi
		chunks = append(chunks, msgs[lo:hi])
	}
	return chunks
}

// chunkedFoldSummary summarizes a fold too large for one summarizer request:
// byte-budgeted fragments (exponentially decaying, newest finest), each
// summarized with the resilient half-split retry, and the digests merged via
// tree-reduce. It is the compaction fallback for over-length folds (#9082
// #9572 follow-up): the projection still installs in the same session, so
// work continues in place. progress, when non-nil, reports (chunks
// summarized, total chunks); the total grows when a fragment splits.
func (a *Agent) chunkedFoldSummary(ctx context.Context, fold []provider.Message, instructions string, progress func(done, total int)) (result foldSummary, err error) {
	fold = modelInputMessages(fold)
	result = foldSummary{
		Mode: CompactionModeChunked,
		// 任务 988 对账切片（随 1025 落地）: same calibrated ruler as src/proj.
		FoldTokens: a.guardedSummaryInputTokens(fold),
		InputMode:  SummaryInputChunked,
		// tl2002: every fragment and merge request in the run rides the cold
		// lane (middle slices cannot share the conversation prefix). The stamp
		// anchors the retry ladder's ref comparison to the compact arm.
		ServingRef: a.summaryDestinationRefFor(false),
		ServingHot: false,
	}
	if len(fold) == 0 {
		return result, fmt.Errorf("fold is empty")
	}
	run := newChunkedSummaryRun(a)
	defer func() {
		result.Usage = run.usage
		result.Spans = run.calls
	}()
	// tl2120r3 L2: a stashed stale-carry resumes the incremental chain — the
	// missing chunks + the planned delta only, carried digests merge
	// verbatim. Consumed even on failure (the failure re-stashes progressed
	// state), so a fresh full run only happens without a valid carry.
	// tl2369: the resume validates against THIS pass's planned fold (the
	// carried window must be its content prefix) and, on success, promotes
	// the verified merged digest into the stash — the install confirmation
	// clears it, a commit conflict keeps it for a zero-request retry.
	if text, consumed, resumeErr := a.tryResumeSegmentedCarry(ctx, fold, instructions, progress, run); consumed {
		if resumeErr != nil {
			return result, resumeErr
		}
		result.Text = text
		return result, nil
	}
	ladder := a.extractChunkSizes()
	chunks := a.splitExtractChunks(fold, extractChunkOverlapTokens, ladder)
	if len(chunks) == 0 {
		return result, fmt.Errorf("fold is empty")
	}
	// tl2120r3 四读数打点：真实会话分段判定链的一次性读数（复压验收面）——
	// window（effectiveContextWindow 实际返回）、ladder（切分用的表）、
	// fold_guarded_tokens（整 fold 校准尺）、chunk_content_tokens（各段可加尺
	// 实测，与 ladder 档位对照=长度估计假说的直接证据）、digest_ceiling_tokens。
	chunkTokens := make([]int, len(chunks))
	for i, chunk := range chunks {
		chunkTokens[i] = a.estimatedPromptTokens(chunk)
	}
	slog.Info("agent: extract chunk plan",
		"window", a.effectiveContextWindow(),
		"ladder", ladder,
		"units", len(extractMessageUnits(fold)),
		"fold_guarded_tokens", result.FoldTokens,
		"chunk_content_tokens", chunkTokens,
		"chunks", len(chunks),
		"digest_ceiling_tokens", a.chunkDigestTokenCeiling(),
		"max_digest_safe_chunks", a.maxDigestSafeChunks())
	// tl2105 缺陷2: bound every chunk's digest to the summarizer output budget
	// before any fragment request leaves, so the run stops paying the
	// length-failure → half-split → re-summarize → merge cycle at the source.
	if bounded := a.splitChunksToDigestCeiling(chunks); len(bounded) != len(chunks) {
		slog.Info("agent: chunked summary chunks split to the digest ceiling",
			"chunks_before", len(chunks), "chunks_after", len(bounded),
			"digest_ceiling_tokens", a.chunkDigestTokenCeiling())
		chunks = bounded
	}
	text, err := a.summarizeExtractChunks(ctx, chunks, instructions, progress, run)
	if err != nil {
		// tl2120r3 L2: a stale verdict must not void the finished fragments —
		// stash them for the next pass's incremental retry.
		if errors.Is(err, errCompressStaleContext) {
			a.stashSegmentedCarry(fold, chunks, run.completedParts(), "", instructions)
		}
		return result, err
	}
	// tl2369 故障①：分段+合并全部完成后、提交链跑完之前，摘要产物就以
	// complete carry 形态留驻（全段 digests+已验证合并文本）。提交冲突/
	// 保存异常不经过这里——它们发生在 install 层——所以这份暂存正好覆盖
	// 「合并成功后至最终提交前」的窗口；确认安装后由
	// clearSegmentedCarry 释放。
	a.stashSegmentedCarry(fold, chunks, run.completedParts(), text, instructions)
	// tl2370: the digest is complete and only the install/commit chain lies
	// ahead — the card reads 待提交, not 压缩中.
	run.setStage(compactionStageCommitting)
	result.Text = text
	return result, nil
}

// chunkDigestTokenCeiling is the per-chunk guarded-token ceiling (tl2105 缺陷2
// → tl2120 拍板②「ceiling 与指数表同口径，两把尺同方向不再半路接管」)：
// max(digest 需求 budget×8, **最大档×2**)。r1 曾取 min(tiers)——那只保证
// ceiling ≥ 最小档，250K/500K/750K 粗档全部高于它，splitChunksToDigestCeiling
// 照旧把每个粗档剁回最小档碎段（tl2120 r2 包146 现场：2.3M fold 切 16 段均
// ~150K，ladder 形同虚设）。取最大档本身仍不够：cap 档段经 overlap 加宽
// （每越界一段补一整个消息单元，实测 750K→800K）会被 750K 的线误伤二次切
// （2.3M fold 切出 6 段）。×2=ladder 自身的几何步长：合法 ladder 段（档位+
// 单边界越界+overlap 加宽，验收口径「误差≤1 条消息边界」）一律放行；超出
// 下一档的段已无法用越界解释，才做裁剪（巨型原子单元不可切，照旧整段放行
// 由恢复道兜底）。digest 装不装得下由恢复道（summarizeOnce 双倍预算重试 +
// extractFragmentResilient 半分裂）兜底，不再用第二把尺抢拍板①的切分权。
func (a *Agent) chunkDigestTokenCeiling() int {
	tiers := a.extractChunkSizes()
	return max(a.summaryOutputBudget()*chunkDigestCompressionBound, tiers[len(tiers)-1]*2)
}

// maxDigestSafeChunks 与窗口挂钩（tl2120 拍板②「32 封顶与窗口挂钩」）：满窗
// 最小段数（ceil(窗口/最小档)——几何常数）×2（ceiling 接管分裂余量）；固定
// 32 退役（31 段过细现场的封顶元凶）。未知窗 16（=1M 同式）。
func (a *Agent) maxDigestSafeChunks() int {
	window := a.effectiveContextWindow()
	if window <= 0 {
		return 16
	}
	tiers := a.extractChunkSizes()
	return max(8, (window+tiers[0]-1)/tiers[0]*2)
}

// splitChunksToDigestCeiling splits every over-ceiling chunk at replay-safe
// unit boundaries (oldest half first — time order preserved) until each
// emitted chunk prices within the digest ceiling, or the run reaches
// maxDigestSafeChunks (past that the resilient half-split lane owns the
// remainder, keeping the whole run inside the maxChunkedSummaryCalls budget).
// An atomic unit over the ceiling cannot split and stays whole — the same
// backstop the byte table relies on for a giant first message.
func (a *Agent) splitChunksToDigestCeiling(chunks [][]provider.Message) [][]provider.Message {
	ceiling := a.chunkDigestTokenCeiling()
	if ceiling <= 0 {
		return chunks
	}
	out := make([][]provider.Message, 0, len(chunks))
	for _, chunk := range chunks {
		out = a.appendChunkWithinDigestCeiling(out, chunk, ceiling)
	}
	return out
}

func (a *Agent) appendChunkWithinDigestCeiling(out [][]provider.Message, chunk []provider.Message, ceiling int) [][]provider.Message {
	if len(out) >= a.maxDigestSafeChunks() || a.guardedSummaryInputTokens(chunk) <= ceiling {
		return append(out, chunk)
	}
	left, right, ok := splitExtractFragment(chunk)
	if !ok {
		return append(out, chunk)
	}
	out = a.appendChunkWithinDigestCeiling(out, left, ceiling)
	return a.appendChunkWithinDigestCeiling(out, right, ceiling)
}

// compactionConcurrency resolves the fragment pool width (task 265): the
// 4-way pool while the lab switch is on, serial (1) — the upstream baseline —
// when the user turned the experiment off.
func (a *Agent) compactionConcurrency() int {
	if a.compactionParallel {
		return extractFragmentConcurrency
	}
	return 1
}

func (a *Agent) summarizeExtractChunks(ctx context.Context, chunks [][]provider.Message, instructions string, progress func(done, total int), run *chunkedSummaryRun) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if len(chunks) == 0 {
		return "", fmt.Errorf("no extract chunks to summarize")
	}
	digests, err := a.summarizeChunksToDigests(ctx, chunks, instructions, progress, run)
	if err != nil {
		return "", err
	}
	run.setStage(compactionStageSegmentsDone)
	run.setStage(compactionStageMerging)
	mergeInstructions := extractMergeInstructionWithFocus(instructions)
	text, err := a.mergeFragmentsWithRun(ctx, digests, mergeInstructions, run, 0)
	if err != nil {
		return "", err
	}
	return text, nil
}

// summarizeChunksToDigests runs the bounded fragment pool over the chunks and
// returns their digests oldest-first — no merge. tl2120r3 L2 split this out of
// summarizeExtractChunks so the stale-carry resume can summarize ONLY the
// missing chunks + the tail delta and merge them with the carried digests.
func (a *Agent) summarizeChunksToDigests(ctx context.Context, chunks [][]provider.Message, instructions string, progress func(done, total int), run *chunkedSummaryRun) ([]string, error) {
	if len(chunks) == 0 {
		return nil, fmt.Errorf("no extract chunks to summarize")
	}
	if err := run.requireCalls(minimumChunkedSummaryCalls(len(chunks))); err != nil {
		return nil, err
	}
	// The run shape is what explains a slow compaction, or a budget-exhausted one, after the
	// fact - and it is fork-only (upstream summarizes serially). One line per run, never per
	// fragment: the pool is the whole point of the divergence, so its shape is the thing worth
	// recording.
	concurrency := a.compactionConcurrency()
	slog.Info("compaction: chunked summary run",
		"feature", "compaction-parallel", "chunks", len(chunks),
		"concurrency", concurrency,
		"minCalls", minimumChunkedSummaryCalls(len(chunks)),
		"budget", maxChunkedSummaryCalls)
	run.initSegments(chunks)
	report := orNoopProgress(progress)
	// Fragments may split in half on summarizer failure (see
	// extractFragmentResilient), so the progress total grows as splits happen.
	var progressMu sync.Mutex
	done, total := 0, len(chunks)
	advance := func(grown bool) {
		progressMu.Lock()
		defer progressMu.Unlock()
		if grown {
			total++
		} else {
			done++
		}
		report(done, total)
	}
	mergeInstructions := extractMergeInstructionWithFocus(instructions)
	run.initParts(len(chunks))
	// Fragments are independent LLM calls: summarize them with a bounded
	// worker pool so a 2M-token fold stops paying N × per-fragment latency
	// serially. Results are written by index to keep the merge order stable
	// (oldest first); the first fragment failure cancels its siblings and
	// becomes the returned error. The shared run budget stays exact: each
	// worker reserves under the run lock with the same worst-case reserveAfter
	// the serial loop used.
	{
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		var errMu sync.Mutex
		var firstErr error
		fail := func(i int, err error) {
			errMu.Lock()
			defer errMu.Unlock()
			if firstErr == nil {
				firstErr = fmt.Errorf("fragment %d/%d: %w", i+1, len(chunks), err)
			}
			cancel() // stop sibling fragments early
		}
		sem := make(chan struct{}, concurrency)
		var wg sync.WaitGroup
		for i, chunk := range chunks {
			wg.Add(1)
			go func(i int, chunk []provider.Message) {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return // a sibling already failed; firstErr is recorded
				}
				fragInstructions := extractFragmentInstruction(i+1, len(chunks), instructions)
				// The serial loop reserved the whole future plan per fragment
				// (remaining fragments + merge), which is meaningless once
				// fragments run out of order: a late-starting worker would find
				// its reserve already spent by finished siblings. Each fragment
				// reserves only itself here; half-split recursion and every
				// merge step still reserve their own calls, and the
				// maxChunkedSummaryCalls budget keeps the worst case finite.
				run.segmentRunning(i + 1)
				res, exactOut, err := a.extractFragmentResilient(ctx, chunk, fragInstructions, mergeInstructions, advance, run, 0, i+1)
				if err == nil {
					run.segmentDone(i+1, segmentDoneOutTokens(res, exactOut))
				}
				if err != nil {
					fail(i, err)
					return
				}
				run.setPart(i, res)
			}(i, chunk)
		}
		wg.Wait()
		if firstErr != nil {
			// tl2369 故障③：失败也返回索引对齐的部分 digests——续跑链的
			// restash 收回本轮已完成的段，不因某段失败抹去其他段（诊断
			// §4.4.2：旧实现返回 nil，续跑中新完成的部分未被收回）。
			return run.completedParts(), firstErr
		}
	}
	return run.completedParts(), nil
}

// extractFragmentResilient summarizes one extract fragment, splitting it in
// half and extracting each half when the fragment cannot be summarized whole:
// a very large fragment makes the summarizer output run into the provider's
// output-token limit (the same failure that blocks in-place compaction on
// over-length sessions), and on small-window models the fragment itself can
// overflow the input window. Both are fixed by smaller fragments, so the
// halves are extracted and their digests merged. Replay-safe units and the
// shared call budget bound the recovery. report(true) grows the progress total
// (one fragment became two); report(false) marks one leaf fragment summarized.
// tl2156: the second return is the fragment's provider-billed completion
// tokens (foldSummary.Usage.CompletionTokens — the same out_tokens the
// summary readout log carries). Callers hand it to segmentDone so a done
// segment's popover figure is the actual, not the dual-density estimate
// (the frontend renders done rows without the「约」prefix — an estimate
// behind a dropped 约 would be a fake actual). 0 = usage absent → callers
// fall back to the estimate via segmentDoneOutTokens.
func (a *Agent) extractFragmentResilient(ctx context.Context, chunk []provider.Message, instructions, mergeInstructions string, report func(grown bool), run *chunkedSummaryRun, reserveAfter int, segmentID int) (string, int, error) {
	res, err := run.summarizeSegment(ctx, chunk, instructions, reserveAfter)
	if err == nil {
		// 任务 556: a leaf fragment finished — advance done/total. The #9082
		// callback documented this leg ("report(false) marks one leaf
		// fragment summarized") but never called it, so the live N/M stayed
		// at done=0 for the whole pass. Splits already report(true); leaves
		// report here, so done converges to total.
		report(false)
		outTokens := 0
		if res.Usage != nil {
			outTokens = res.Usage.CompletionTokens
		}
		return strings.TrimSpace(res.Text), outTokens, nil
	}
	leftChunk, rightChunk, splittable := splitExtractFragment(chunk)
	if !summarySizeFailure(err) || !splittable {
		return "", 0, err
	}
	// Task 330: one structured line per binary split — the round count the
	// convergence claim (fewer rounds than serial whole-fold retries) is
	// read straight from these lines plus the fragment-done lines below.
	slog.Info("agent: summary fragment split",
		"parent_messages", len(chunk), "left_messages", len(leftChunk), "right_messages", len(rightChunk))
	// tl2105b 增量3 + tl2370: parent retires as "split" history, halves join
	// at its position (source order); IDs come back under the insert lock.
	// Input readings ride the planner ruler (tl2370②).
	leftID, rightID := run.segmentSplit(segmentID, len(leftChunk), len(rightChunk),
		a.estimatedPromptTokens(modelInputMessages(leftChunk)), a.estimatedPromptTokens(modelInputMessages(rightChunk)))
	if leftID == 0 {
		// The parent already retired (a sibling's failure cancelled this
		// worker mid-split): nothing to track, the run is over anyway.
		return "", 0, err
	}
	report(true)
	left, leftOut, err := a.extractFragmentResilient(ctx, leftChunk, instructions, mergeInstructions, report, run, reserveAfter+2, leftID)
	if err != nil {
		return "", 0, err
	}
	run.segmentDone(leftID, segmentDoneOutTokens(left, leftOut))
	right, rightOut, err := a.extractFragmentResilient(ctx, rightChunk, instructions, mergeInstructions, report, run, reserveAfter+1, rightID)
	if err != nil {
		return "", 0, err
	}
	run.segmentDone(rightID, segmentDoneOutTokens(right, rightOut))
	merged, err := a.mergeFragmentsWithRun(ctx, []string{left, right}, mergeInstructions, run, reserveAfter)
	if err != nil {
		return "", 0, fmt.Errorf("merge split fragments: %w", err)
	}
	// The merged digest is not a segment (the parent retired on split and
	// the halves already reported), so its caller-side segmentDone is a
	// no-op — 0 keeps that leg estimate-shaped and harmless.
	return merged, 0, nil
}

// segmentDoneOutTokens picks a done segment's popover figure: the
// provider-billed completion tokens when the summary request reported
// usage, otherwise the dual-density text estimate. tl2156.
func segmentDoneOutTokens(text string, exactOut int) int {
	if exactOut > 0 {
		return exactOut
	}
	return estimateLiveTokensFromText(text)
}

// summarySizeFailure reports a failure that a smaller summarizer input fixes:
// output truncation, local admission, or the provider's own overflow reply.
func summarySizeFailure(err error) bool {
	return errors.Is(err, errSummaryOutputTruncated) || errors.Is(err, ErrCompactionRequired) ||
		provider.AsContextLimitError(err) != nil
}

func splitExtractFragment(chunk []provider.Message) (left, right []provider.Message, ok bool) {
	units := extractMessageUnits(chunk)
	if len(units) < 2 {
		return nil, nil, false
	}
	boundary := units[len(units)/2].lo
	return chunk[:boundary], chunk[boundary:], true
}

// mergeInputBudget is the merge-request input ceiling in tokens: half of the
// safe summarizer input, leaving room for the merge instruction and the
// digest output inside the same request. An unknown window disables the
// pre-splitting (the request fails into the provider's own error then).
func (a *Agent) mergeInputBudget() int {
	window := a.effectiveContextWindow()
	if window <= 0 {
		return math.MaxInt
	}
	return max(minMergeInputTokens, (window-a.summaryOutputBudget()-summaryPlanReserve(window))/2)
}

// truncatedDigestTailMarker marks a digest that was installed from a
// provider-truncated merge output (tl2120r3 L3①): the newest-fact sections a
// merge writes last may be missing, so the marker travels inside the text.
const truncatedDigestTailMarker = "\n\n[digest truncated by the provider output limit — entries the merge wrote last may be missing]"

// truncatedDegradedDigest reports the truncated-degrade verdict (tl2120r3
// L3①, 拍板 A): a merge request whose output hit the provider token limit
// still produced a usable partial briefing — the drain now returns that text
// with the truncation error. The degraded digest gets the tail marker so
// downstream consumers can tell; the warn line carries the shrink evidence.
func truncatedDegradedDigest(res foldSummary, err error, group []string) (string, bool) {
	if err == nil || !errors.Is(err, errSummaryOutputTruncated) {
		return "", false
	}
	text := strings.TrimSpace(res.Text)
	if text == "" {
		return "", false
	}
	slog.Warn("agent: merge output truncated — degrading to the truncated digest",
		"group", len(group),
		"group_tokens", estimateMessagesTokens(mergeDigestMessages(group)),
		"digest_tokens", estimateLiveTokensFromText(text))
	if strings.Contains(text, "[digest truncated by the provider output limit") {
		return text, true
	}
	return text + truncatedDigestTailMarker, true
}

// shrinkMergeGroup is the second degrade level (tl2120r3 L3②「收缩输入」):
// when a merge truncation produced no usable text, one retry merges a
// token-capped group — every digest keeps a floor share, older digests
// compress harder (newest facts matter most), so the merge input halves
// without changing the group count. Returns the shrunk group and whether
// anything changed.
func shrinkMergeGroup(group []string, target int) ([]string, bool) {
	if len(group) < 2 || target <= 0 {
		return group, false
	}
	partTokens := make([]int, len(group))
	total := 0
	for i, part := range group {
		partTokens[i] = estimateTextTokens(part)
		total += partTokens[i]
	}
	if total <= target {
		return group, false
	}
	const floorTokens = 200
	shrunk := make([]string, len(group))
	changed := false
	for i, part := range group {
		// oldest (i=0) compresses hardest; the newest part keeps its share of
		// the target plus its overflow headroom.
		cap := partTokens[i] * target / total
		if i == len(group)-1 {
			cap = partTokens[i] * target / total * 2
		}
		if cap < floorTokens {
			cap = floorTokens
		}
		if cap >= partTokens[i] {
			shrunk[i] = part
			continue
		}
		runes := []rune(part)
		if cap >= len(runes) {
			shrunk[i] = part
			continue
		}
		shrunk[i] = string(runes[:cap]) + "\n[...digest capped for the merge request...]"
		changed = true
	}
	return shrunk, changed
}

// mergeGroup merges one group of fragment briefings. A group that cannot be
// summarized whole (output truncation, input overflow) walks the tl2120r3
// 拍板 A degrade ladder — ① install the truncated output (marker attached),
// ② one retry on a token-capped (input-shrunk) group, ③ the historical
// half-split recursion — before it may fail: the briefings are already in
// hand, so the merge must not fail with them discarded (#9082 follow-up;
// the 20261210 08:39 现场: 15/15 fragments succeeded, the root merge
// truncated, bisection bottomed out at "no progress" and voided the whole
// 12.5-minute run).
func (a *Agent) mergeGroup(ctx context.Context, group []string, instructions string, run *chunkedSummaryRun, depth, reserveAfter int) (string, error) {
	merged, err := run.summarizeMerge(ctx, mergeDigestMessages(group), instructions, reserveAfter, false)
	if err == nil {
		return strings.TrimSpace(merged.Text), nil
	}
	// tl2120r3 L3①: the truncated output is a usable digest — install it.
	if text, ok := truncatedDegradedDigest(merged, err, group); ok {
		return text, nil
	}
	mergeErr := err
	if !summarySizeFailure(err) || len(group) < 2 {
		return "", err
	}
	if depth >= maxChunkedMergeDepth {
		return "", fmt.Errorf("merge recovery depth exhausted (%d): %w", maxChunkedMergeDepth, err)
	}
	// tl2120r3 L3②: one input-shrunk retry before paying the bisection's
	// request multiplication.
	if shrunk, changed := shrinkMergeGroup(group, a.mergeInputBudget()/2); changed {
		slog.Warn("agent: merge input shrunk for the truncated retry",
			"group", len(group),
			"before_tokens", estimateMessagesTokens(mergeDigestMessages(group)),
			"after_tokens", estimateMessagesTokens(mergeDigestMessages(shrunk)))
		retried, retryErr := run.summarizeMerge(ctx, mergeDigestMessages(shrunk), instructions, reserveAfter, true)
		if retryErr == nil {
			return strings.TrimSpace(retried.Text), nil
		}
		if text, ok := truncatedDegradedDigest(retried, retryErr, shrunk); ok {
			return text, nil
		}
	}
	before := estimateMessagesTokens(mergeDigestMessages(group))
	mid := len(group) / 2
	left, err := a.mergeGroup(ctx, group[:mid], instructions, run, depth+1, reserveAfter+2)
	if err != nil {
		return "", err
	}
	right, err := a.mergeGroup(ctx, group[mid:], instructions, run, depth+1, reserveAfter+1)
	if err != nil {
		return "", err
	}
	next := []string{left, right}
	after := estimateMessagesTokens(mergeDigestMessages(next))
	if after >= before {
		// tl2369 范围4：相同条件无进展即停——错误链挂确定性哨兵，冷缓存
		// 定时扫描据此 park（与 tl2216 R2 B-2 的 no-reduction 同一停车语义），
		// 不再原样反复调用；同会话进程内的下一次 pass 由 carry 的 merge-only
		// 复用面兜住请求量（一次合并请求），但不宣称完整成功。
		return "", fmt.Errorf("%w: merge recovery made no progress (%d >= %d tokens): %w", errMergeNoProgress, after, before, mergeErr)
	}
	return a.mergeGroup(ctx, next, instructions, run, depth+1, reserveAfter)
}

// mergeFragments merges fragment briefings into one final briefing. When the
// whole set would overflow the merge request (many fragments, or a small
// provider window), it is grouped greedily first — the largest oldest prefix
// that fits one merge request merges, its digest prepends the remainder, and
// the loop converges — so the merge never fails with every fragment briefing
// already in hand.
func (a *Agent) mergeFragments(ctx context.Context, parts []string) (string, error) {
	run := newChunkedSummaryRun(a)
	return a.mergeFragmentsWithRun(ctx, parts, extractMergeInstruction, run, 0)
}

// greedyMergePrefixCount returns the largest prefix length (≥2) whose merge
// request body prices within budget — merging as much as one request can
// carry, oldest first (tl2105b 增量4). Prefix cost grows monotonically with
// the count, so the binary search is exact. A negative result means even the
// first two digests overflow the budget; the caller falls back to k=2 and
// mergeGroup's inner bisection owns the recovery.
func greedyMergePrefixCount(parts []string, budget int) int {
	lo, hi, best := 2, len(parts), -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if estimateMessagesTokens(mergeDigestMessages(parts[:mid])) <= budget {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}

// mergeFragmentsWithRun reduces fragment briefings to one final briefing.
// tl2105b 增量4（用户 20261208 16:2x 拍板）: when the whole set overflows the
// merge request, the pairwise layering (8→4→2→1 full layers, merging
// roughly-equal halves regardless of budget headroom) gives way to greedy
// oldest-prefix grouping — merge the largest prefix that fits one merge
// request, prepend its digest, recurse. Fewer, fuller merge requests than
// uniform layers, and the oldest content always merges first so the timeline
// stays ordered. Preserved unchanged: the fast path (the whole set fits one
// request), mergeGroup's inner bisection recovery (a group that still
// overflows after the greedy estimate splits in half), and the fragment
// chunk-level half-split.
func (a *Agent) mergeFragmentsWithRun(ctx context.Context, parts []string, instructions string, run *chunkedSummaryRun, reserveAfter int) (string, error) {
	if len(parts) == 0 {
		return "", fmt.Errorf("no fragment briefings to merge")
	}
	parts = append([]string(nil), parts...)
	for len(parts) > 1 && estimateMessagesTokens(mergeDigestMessages(parts)) > a.mergeInputBudget() {
		budget := a.mergeInputBudget()
		k := greedyMergePrefixCount(parts, budget)
		if k < 2 {
			// Even the oldest two digests overflow one request: merge them
			// anyway — mergeGroup's inner bisection recovery (保留语义) owns
			// the oversized pair instead of stalling the loop.
			k = 2
		}
		futureMerge := 0
		if len(parts)-k+1 > 1 {
			futureMerge = 1
		}
		if err := run.requireCalls(1 + futureMerge + reserveAfter); err != nil {
			return "", err
		}
		slog.Info("agent: merge fragments grouping greedily",
			"parts", len(parts), "grouping_prefix", k, "budget_tokens", budget)
		merged, err := a.mergeGroup(ctx, parts[:k], instructions, run, 0, 0)
		if err != nil {
			return "", err
		}
		next := append([]string{merged}, parts[k:]...)
		if len(next) >= len(parts) {
			break // defensive: cannot shrink further; try the plain merge
		}
		parts = next
	}
	if len(parts) == 1 {
		return parts[0], nil
	}
	merged, err := a.mergeGroup(ctx, parts, instructions, run, 0, reserveAfter)
	if err != nil {
		// tl2157: the "merge: " prefix stays the error's visible head (telemetry
		// err_type= merge reads it) while the sentinel makes the stage
		// errors.Is-checkable — compactionFailureErrType maps the chain to the
		// closed "merge" class for the failed Done's ErrType field. The
		// composed string is byte-identical to the pre-sentinel wrap.
		return "", fmt.Errorf("%w: %w", errCompactionMergeStage, err)
	}
	return merged, nil
}

// mergeDigestMessages builds the merge request body: one user message per
// fragment briefing, oldest first, so the summarizer sees the timeline.
func mergeDigestMessages(parts []string) []provider.Message {
	msgs := make([]provider.Message, 0, len(parts)+1)
	msgs = append(msgs, provider.Message{
		Role:    provider.RoleUser,
		Content: fmt.Sprintf("Session fragment briefings (%d fragments, oldest to newest):", len(parts)),
	})
	for i, part := range parts {
		msgs = append(msgs, provider.Message{
			Role:    provider.RoleUser,
			Content: fmt.Sprintf("<fragment index=%d>\n%s\n</fragment>", i+1, part),
		})
	}
	return msgs
}

func orNoopProgress(progress func(done, total int)) func(done, total int) {
	if progress != nil {
		return progress
	}
	return func(done, total int) {}
}
