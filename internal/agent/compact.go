package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"reasonix/internal/ablation"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// Compaction is a low-frequency cache-reset point: the prompt grows append-only
// until compactRatio of the window is crossed, then pressure-time tool pruning
// and up to two cache-aligned summary checkpoints restore headroom.
const (
	defaultCompactRatio    = 0.80 // sole automatic maintenance trigger (new configs)
	recentTailBudgetRatio  = 0.16 // recent verbatim tail as a fraction of the window
	summaryOutputMaxTokens = 8192 // max digest output; further clipped by remaining candidate space

	// 任务 812: the 16%-of-window tail budget clamps to a cap. Above the cap
	// threshold the ratio no longer scales (a 1M window once carried a 160K
	// tail after compaction). The floor stays defensive instead of studio's
	// absolute floor: fork serves arbitrarily small windows, where an absolute
	// floor swallows the whole foldable region and compaction can never
	// trigger (measured at a 10K window). The ratio itself is the small-window
	// protection — it shrinks with the window.
	// 任务 812: an output-truncated summary gets exactly one retry at twice
	// the output budget (studio summaryRetryOutputMaxTokens semantics) before
	// the failure escapes to the chunked ladder.
	// 任务 819: studio's absolute tail floor, gated to large windows. Studio
	// clamps the tail at (window×10%, 32K, 96K); the fork's 16% ratio already
	// yields ≥41K at the 256K gate, so the floor stays dormant at current
	// constants — it completes the studio clamp envelope (it binds if the
	// ratio is ever tuned down) and must never reach smaller windows, where
	// an absolute floor lifts the tail over the whole context and compaction
	// can never trigger (任务 812 measured this at a 10K window).
	// 任务 1717（用户拍板 20261119）: the cap drops 96K → 32K — a 1M window no
	// longer carries a 96K verbatim tail (4.8× Codex's 20K budget); with the
	// 16% ratio the cap binds from every window above 200K, so the tail is a
	// flat 32K there and unchanged 16% below it. The 819 floor stays: for
	// windows ≥256K the floor and the cap now coincide (clamp envelope upper
	// and lower edges meet at 32K), and it keeps guarding a future ratio
	// retune. Small windows (≤200K) read the identical pre-1717 budget.
	// 合并线定案（per 819 报告）: tail = max(1, recentTailFloor(clamp(window×16%), window)) —
	// 1717 的 32K cap 与 819 的 32K@≥256K floor 组成 studio clamp 包络上下两段。
	recentTailBudgetFloorTokens    = 32 * 1024
	recentTailBudgetFloorMinWindow = 256 * 1024
	recentTailBudgetCapTokens      = 32 * 1024
	summaryRetryBudgetMultiplier   = 2

	// 任务 1717: the verbatim tail also carries a TURN ceiling, the second
	// half of opencode's dual constraint (token budget + tail_turns) — a tail
	// of tiny turns can fit the 32K budget many times over yet still bury the
	// digest under stale verbatim exchanges. At most recentTailMaxTurns
	// user-authored turns stay verbatim after a fold; older turns are foldable
	// (按 user turn 边界截断, 第 4 回合起可折).
	recentTailMaxTurns = 3

	// summaryReasoningMaxBytes clamps a surfaced reasoning-only summary
	// (~8k tokens of bytes), matching the summaryOutputMaxTokens envelope.
	summaryReasoningMaxBytes = 32768

	minRecentKeep         = 2    // never keep fewer recent messages than this
	minCompactMessages    = 2    // skip compaction below this many compactable messages
	fallbackTokPerChar    = 0.25 // ~4 chars/token, used before any usage is available to calibrate
	protocolReserveTokens = 256  // provider framing and control fields not represented by message estimates
)

var (
	errSummaryOutputTruncated = errors.New("summarizer output truncated")
	// tl1714: the empty-output verdict at the end of a drained summary stream —
	// no digest material in the text (and none usable from reasoning when the
	// turn also reached for tools). out>0 with this error bills tool-call
	// arguments or reasoning only (the 20261119 现场: out=41~1026, cache=warm,
	// mimo-v2.6-flash). summarizeOnce replays the same request exactly once
	// before failing upward.
	errSummaryEmptyOutput = errors.New("summarizer returned empty output")
	errCheckpointRejected = errors.New("checkpoint candidate rejected")
	// Task 307 classification for a candidate at or above the physical input
	// ceiling. Task 516: the acceptance path no longer produces it — a
	// candidate that still shrinks the view is installed as partial progress —
	// so this remains only as defensive classification in summaryFailed (and
	// for tests synthesizing the legacy rejection). It wraps
	// errCheckpointRejected, so existing errors.Is checks keep working.
	errCheckpointCeiling = fmt.Errorf("checkpoint candidate above physical ceiling: %w", errCheckpointRejected)
	// tl2157: the fragment-merge stage of a chunked pass failed (mergeFragments
	// wraps with `errCompactionMergeStage: err`, so the visible string keeps
	// its "merge: " head and the chain is errors.Is-checkable). The 20261210
	// 08:39 incident's err_type=merge class token derives from this sentinel.
	errCompactionMergeStage = errors.New("merge")
)

// summaryTag wraps the compaction summary so the model can distinguish it from
// live user input and later strip or skip it when reasoning about the current turn.
const (
	summaryTagOpen  = "<compaction-summary>"
	summaryTagClose = "</compaction-summary>"
)

// compactionInstruction is appended as the only new message after an otherwise
// byte-stable sampling prefix. This lets providers reuse the ordinary request's
// system, tools and message-prefix KV cache.
const compactionInstruction = `Compact the preceding conversation prefix into a durable resume briefing.
Write under these exact headings, omitting a heading only if it has no content:

## Standing facts & constraints
Everything the user stated that still governs the work — names, paths, IDs, versions, tokens, preferences, and hard "never do X" rules — in their own words. Be exhaustive; this is the durable contract, so prefer over- to under-including.

## Goal
The user's request and intent.

## Task tree
If the prefix contains todo_write calls, reproduce the latest task tree as a checklist with every item's exact status (pending / in_progress / completed / abandoned / archived) and step_id — subtasks indented under their parent. This snapshot is what keeps task progress intact across the compaction boundary: the folded todo_write calls leave the model-visible view, so an omitted item looks like it never existed (task 152). Omit the heading only when no todo_write appears in the prefix.

## Decisions & rationale
Key choices made so far and why — so they are not re-litigated or reversed.

## Files & code
Files read or modified, with the specific facts that matter: signatures, line locations, data shapes, and exact edits applied. Be concrete; this is what lets the agent act without re-reading everything.

## Commands & outcomes
Commands run (builds, tests, git) and their relevant results — what passed, what failed, and the error text that matters.

## Errors & fixes
Problems hit and how they were resolved (or not), so the same dead ends are not repeated.

## Pending & next step
What is still in progress or unstarted, and the single most concrete next action to take.

Rules: be terse — bullet points and fragments, not prose. Preserve identifiers, paths, and numbers exactly. Merge valid facts from any existing <compaction-summary> and remove facts superseded by later messages. Do NOT invent anything not present in the messages; if something is unknown, leave it out rather than guessing. Output only the structured Markdown briefing. Do not call tools. Do not output reasoning. The transcript may carry the assistant's own thinking, labelled as a draft hint. Where it shows why a direction was chosen, a dead end that was abandoned, or a correction the user made, keep that substance in one short line so the summary stays actionable — but never promote a hint into a fact.`

// compactTrigger is the sole automatic context-maintenance boundary. Output
// budgets are intentionally absent: they are clipped against the final request
// at send time and must never make compaction happen earlier than the user's
// configured compact_ratio.
func (a *Agent) compact(ctx context.Context, trigger, instructions string, force bool) error {
	_, err := a.compactToProjectionWithChunked(ctx, trigger, instructions, foldRequest{
		force: force, allowChunked: IsManualClassTrigger(trigger),
	})
	return err
}

func (a *Agent) compactToProjection(ctx context.Context, trigger, instructions string, force, mustFree bool) (CompactionOutcome, error) {
	return a.compactToProjectionWithChunked(ctx, trigger, instructions, foldRequest{force: force, mustFree: mustFree})
}

func (a *Agent) compactToProjectionWithChunked(ctx context.Context, trigger, instructions string, req foldRequest) (CompactionOutcome, error) {
	a.sess.compactionRunMu.Lock()
	defer a.sess.compactionRunMu.Unlock()
	return a.compactToProjectionLocked(ctx, trigger, instructions, req)
}

func (a *Agent) compactTrigger() int {
	window := a.effectiveContextWindow()
	if a == nil || window <= 0 {
		return 0
	}
	ratio := a.compactRatio
	if ratio <= 0 {
		ratio = defaultCompactRatio
	}
	if a.ablation.Off(ablation.Compaction) {
		ratio = 0.5
	}
	return max(1, int(float64(window)*ratio))
}

// hardInputCeiling is a physical input-safety boundary, not another user
// compaction threshold. Reply budgets are resolved independently at send time.
func (a *Agent) hardInputCeiling() int {
	window := a.effectiveContextWindow()
	if a == nil || window <= 0 {
		return 0
	}
	return max(1, window-protocolReserveTokens)
}

// recentTailBudget is the content-construction budget for the recent verbatim
// tail. Harness-style compaction retains 16% of the model window, capped at
// recentTailBudgetCapTokens (任务 812, 32K since 任务 1717); windows from
// recentTailBudgetFloorMinWindow additionally carry studio's absolute floor
// (任务 819).
func (a *Agent) recentTailBudget() int {
	window := a.effectiveContextWindow()
	if a == nil || window <= 0 {
		return 1
	}
	return max(1, recentTailFloor(clampRecentTailBudget(int(float64(window)*recentTailBudgetRatio)), window))
}

// clampRecentTailBudget caps oversized windows — a 1M window no longer carries
// a 160K tail after compaction (96K since 任务 812, 32K since 任务 1717) —
// leaving every window at or below the 200K cap threshold at the raw 16%
// ratio. The floor only guards degenerate ratios, not small windows: see the
// constant comment for why studio's absolute 32K floor does not transfer.
func clampRecentTailBudget(budget int) int {
	if budget > recentTailBudgetCapTokens {
		return recentTailBudgetCapTokens
	}
	return budget
}

// recentTailFloor lifts the ratio-derived budget to the studio floor for
// large windows only. Below the gate the raw ratio stands: an absolute floor
// on a small window swallows the whole foldable region and compaction never
// triggers.
func recentTailFloor(budget, window int) int {
	if window >= recentTailBudgetFloorMinWindow && budget < recentTailBudgetFloorTokens {
		return recentTailBudgetFloorTokens
	}
	return budget
}

// minFoldTokens is the fold-economics floor: a region worth fewer billed
// tokens than this cannot beat the digest's own size, so compacting it would
// raise the projection (压前反升's small-region half).
const minFoldTokens = 400

// compactNoViableSourceFloorTokens is the tl2216 R2 no-viable-fold gate's
// arming floor on the view size: a SMALL session's sliver fold still nets a
// positive return (fold 1K → digest ~200), so the gate only arms on large
// views where the digest's structural overhead can match or exceed the folded
// content (the 20261215 incident: source 63812, fold ≈1030 → digest 4344).
// The 16K anchor is the same family/value as tl1713's parkRetryGrowthFloorTokens
// ("the minimum growth worth waiting for").
const compactNoViableSourceFloorTokens = 16 * 1024

// tl1713 低收益拒绝门阈值（阈值与判据候拍板标注：docs/reasonix/report/
// tl1713-1714 报告，现场 16 轮全表反演 20261119）：
//
//   - 收纳量（本轮真正折掉的新原文；旧摘要并入新摘要、不产生视图收益，不计入）
//     低于 max(绝对下限, source×比率)，且
//
//   - 预计残留（source − 收纳量）高于 source 的 maxRoundResidualRatio
//
//     ⇒ 本次自动压缩放弃（宁不压也不产出高残留投影，tl1644 F2 锚门同思想：
//     判据不达就不武装），停车等新增长。现场反演：21:34→22:28 八轮 folded=1
//     （fold_tokens≈旧摘要重写 14-17K，source≈850K）收纳比 1.7-2%、残留
//     78-81%，全部落进门内；21:02/21:25（收纳 25K/50K）同在门内；22:51
//     manual（165K/693K=24%）在门外（manual 旁路）。
const (
	minRoundFoldYieldRatio     = 0.10 // 收纳量需 ≥ source 的 10% 才值得打断用户
	minRoundFoldYieldTokens    = 8192 // 收纳量绝对下限（窗口 ≥64K 时生效）
	maxRoundResidualRatio      = 0.60 // 预计残留 > source 的 60% 视为高残留
	parkRetryGrowthFloorTokens = 16 * 1024
)

// lowYieldRound reports whether one automatic compaction round fails the
// tl1713 low-yield gate: too little would actually fold AND the post-fold
// view would still carry most of the source. The residual condition protects
// tiny sessions, where a small absolute yield is still most of the view.
// floorTokens comes from roundFoldYieldFloor so small windows shrink the
// absolute bound instead of letting it swallow their whole yield scale.
func lowYieldRound(yieldTokens, sourceTokens, floorTokens int) bool {
	if sourceTokens <= 0 {
		return false
	}
	if yieldTokens >= max(floorTokens, int(float64(sourceTokens)*minRoundFoldYieldRatio)) {
		return false
	}
	return float64(sourceTokens-yieldTokens) > float64(sourceTokens)*maxRoundResidualRatio
}

// roundFoldYieldFloor scales the tl1713 absolute yield floor to the window:
// 8192 tokens on today's production windows, shrinking below a 64K window so
// the floor cannot price a small window's entire fold scale as "low yield"
// (a 5K window's whole view is smaller than the flat floor).
func (a *Agent) roundFoldYieldFloor() int {
	if w := a.effectiveContextWindow(); w > 0 {
		return min(minRoundFoldYieldTokens, max(1, w/8))
	}
	return minRoundFoldYieldTokens
}

// parkRetryGrowthTokens is the tl1713 retry step: after a declined round the
// automatic lane waits for the view to grow this many billed tokens before
// re-evaluating, so a parked session does not re-attempt (and re-decline) on
// every check.
func (a *Agent) parkRetryGrowthTokens() int {
	return max(parkRetryGrowthFloorTokens, a.effectiveContextWindow()/16)
}

// foldEconomics estimates whether compacting the given region saves enough
// tokens to justify the summarization API call. It returns false when the
// region is too small for the savings to outweigh the extra round-trip cost
// and latency of calling the summarizer.
//
// tl1395: the region is priced on the SAME calibrated ruler the wire bills
// with (estimatedPromptTokens), not the coarse char census. estimateMessagesTokens
// cannot see images or tokenizer drift, so a region it calls "small" can
// dominate the window on the wire — image pressure then waits for the 400
// rescue instead of folding at pressure time. The savings verdict and the
// candidate acceptance (acceptCheckpointCandidate) now read one ruler.
func (a *Agent) foldEconomics(region []provider.Message) bool {
	return a.estimatedPromptTokens(region) >= minFoldTokens
}

func estimateMessagesTokens(msgs []provider.Message) int {
	total := 0
	for _, m := range msgs {
		if m.LocalOnly || IsPinnedContextRevision(m) {
			continue
		}
		total += 4 // chat-message framing overhead
		total += estimateTextTokens(m.Content)
		total += estimateTextTokens(m.ReasoningContent)
		total += estimateTextTokens(m.Name)
		total += estimateTextTokens(m.ToolCallID)
		for _, tc := range m.ToolCalls {
			total += 8
			total += estimateTextTokens(tc.ID)
			total += estimateTextTokens(tc.Name)
			total += estimateTextTokens(tc.Arguments)
		}
		for _, item := range m.ResponsesItems {
			total += estimateTextTokens(string(item))
		}
		for _, search := range m.ServerSearch {
			provider.WalkServerSearchEstimate(search, func(s string) {
				total += estimateTextTokens(s)
			})
		}
		// tl1882：Video 零计量修复——60MB 视频 payload 此前对 fold 预算/
		// tail 边界/prompt 拆分全盲（字节启发式量级计价，同图片族）。
		for _, v := range m.Video {
			total += videoEstimateTokens(v)
		}
	}
	return total
}

func estimateTextTokens(s string) int {
	if s == "" {
		return 0
	}
	// A conservative cross-language approximation: English-ish text trends near
	// four bytes per token, while CJK-heavy text is closer to one rune per token.
	bytes := len(s)
	runes := utf8.RuneCountInString(s)
	byBytes := (bytes + 3) / 4
	if runes > byBytes {
		return runes
	}
	return byBytes
}

// estimateTailMessagesTokens prices a tail candidate with the decomposed
// estimator 任务 1717 requires for the verbatim-tail ledger: text rides the
// existing estimateMessagesTokens census unchanged, while every image adds the
// 任务 1025/tl1656 resolution caliber (imageEstimateTokens) on top —
//
//	tokens = ceil(w×h / 750) after the 1568-long-side downscale,
//	         ×1.15 conservative uplift, floor 256,
//	         flat 2048 when the header cannot be sniffed.
//
// estimateMessagesTokens cannot see the Images field (tl1656: canonical text
// and imageTokens are metered separately), so a screenshot tail reads nearly
// free there — and the old pre-1025 alternative of pricing the base64 payload
// as characters would read a single 1080p screenshot at hundreds of thousands
// of census tokens, blowing any budget in one message. Neither half may
// account the tail alone: text through the census, images by pixels, one
// number per message for the tail walk's budget ledger.
func estimateTailMessagesTokens(msgs []provider.Message) int {
	total := estimateMessagesTokens(msgs)
	for _, m := range msgs {
		if m.LocalOnly || IsPinnedContextRevision(m) {
			continue
		}
		for _, img := range m.Images {
			total += imageEstimateTokens(img)
		}
		// tl1882：tail 台账同补 Video（与 Images 同族计价）。
		for _, v := range m.Video {
			total += videoEstimateTokens(v)
		}
	}
	return total
}

// tailTurnBoundary returns the smallest tail start that keeps at most
// recentTailMaxTurns user-authored turns verbatim: the index of the
// recentTailMaxTurns-newest user turn's opening message (任务 1717 — older
// turns are foldable even when they still fit the token budget). Sessions
// with fewer turns (or nothing after head) return head, leaving the token
// walk in charge.
func tailTurnBoundary(msgs []provider.Message, head int) int {
	seen := 0
	for i := len(msgs) - 1; i > head; i-- {
		if IsUserAuthoredTurnMessage(msgs[i]) {
			seen++
			if seen == recentTailMaxTurns {
				return i
			}
		}
	}
	return head
}

// SummarizeFrom keeps the compatibility index contract while installing a
// projection that compresses from that user-turn boundary onward.
func (a *Agent) SummarizeFrom(ctx context.Context, fromIdx int) error {
	return a.summarizeAtProjectionBoundary(ctx, fromIdx, "after")
}

// SummarizeUpTo keeps the compatibility index contract while installing a
// projection that compresses everything before that user-turn boundary.
func (a *Agent) SummarizeUpTo(ctx context.Context, toIdx int) error {
	return a.summarizeAtProjectionBoundary(ctx, toIdx, "before")
}

func (a *Agent) summarizeAtProjectionBoundary(ctx context.Context, canonicalIndex int, direction string) error {
	snap := a.snapshotExplicitCompression()
	if canonicalIndex < 0 || canonicalIndex >= len(snap.canonical) {
		return nil
	}
	anchor := snap.canonical[canonicalIndex]
	if !compressAnchorCandidate(anchor) {
		return nil
	}
	visibleIndex := -1
	for i, msg := range snap.visible {
		if !compressAnchorCandidate(msg) {
			continue
		}
		if anchor.CreatedAt != 0 && msg.CreatedAt == anchor.CreatedAt {
			visibleIndex = i
			break
		}
		if anchor.CreatedAt == 0 && UserMessageText(msg) == UserMessageText(anchor) {
			if visibleIndex >= 0 {
				return fmt.Errorf("summarize boundary is ambiguous in the current model context")
			}
			visibleIndex = i
		}
	}
	if visibleIndex < 0 {
		return fmt.Errorf("context compression unavailable: selected turn is no longer present in the model context")
	}
	result, err := a.compressVisibleRange(ctx, snap, CompactionTriggerManual, direction, visibleIndex, anchorPreview(UserMessageText(anchor)), "")
	if err != nil {
		return err
	}
	if result.Status != "ok" {
		reason := strings.TrimSpace(result.Reason)
		if reason == "" {
			reason = "selected range did not reduce the model context"
		}
		return fmt.Errorf("context compression skipped: %s", reason)
	}
	return nil
}

// IsCompactionSummary reports whether m is a rolling digest inserted by a
// prior compaction fold. Exported for session owners outside this package
// (e.g. the guardian) whose turn rollback must not treat a digest as a
// disposable user message.
func IsCompactionSummary(m provider.Message) bool { return isCompactionSummary(m) }

func (a *Agent) activeTurnStart(msgs []provider.Message) int {
	createdAt := a.activeTurnCreatedAt.Load()
	if createdAt == 0 {
		return -1
	}
	for i, m := range msgs {
		if m.Role == provider.RoleUser && m.CreatedAt == createdAt {
			return i
		}
	}
	return -1
}

// isCompactionSummary reports whether m is a rolling summary from a prior fold.
func isCompactionSummary(m provider.Message) bool {
	return m.Role == provider.RoleUser &&
		strings.HasPrefix(strings.TrimLeft(m.Content, "\n "), summaryTagOpen)
}

// containsUnrecognizedSummaryText reports whether any user-role message
// carries the summary wrapper pair without being recognized by the prefix
// predicate — the tl2130 candidate-5 shape (a rewritten prefix defeats
// isCompactionSummary, so the chain scan misses the note and the segment
// start lands on an OLDER anchor). Warn/decline-only input for the local
// lane: the fold must not silently fold from a possibly-wrong start
// (tl1419 失败可见性). Quoted literals in user text can false-positive it;
// the cost is one declined local fold (fail closed), never wrong-history
// compression.
func containsUnrecognizedSummaryText(msgs []provider.Message) bool {
	for _, m := range msgs {
		if m.Role != provider.RoleUser || isCompactionSummary(m) || m.LocalOnly {
			continue
		}
		if strings.Contains(m.Content, summaryTagOpen) && strings.Contains(m.Content, summaryTagClose) {
			return true
		}
	}
	return false
}

// pinnedPrefixLen keeps only the system message. All older user turns,
// failures, and [[keep]] markers enter the Harness-style summary prefix.
func (a *Agent) pinnedPrefixLen(msgs []provider.Message) int {
	if len(msgs) > 0 && msgs[0].Role == provider.RoleSystem {
		return 1
	}
	return 0
}

// recentTailStart composes the 任务 1717 verbatim-tail boundary: the token
// walk (tailStart on the billing ruler, 32K-capped budget) tightened by the
// turn ceiling (tailTurnBoundary). It is the ONE boundary the full-compaction
// path (planCompaction) plans its fold against, so the dual constraint —
// recentTailBudget tokens AND recentTailMaxTurns user turns — can never drift
// apart into two half-gated selections. The ranges lane
// (compactRangesFoldLocked) complies with the same policy by construction: it
// folds every completed exchange up to the active turn, so its installed
// projection retains fewer verbatim user turns than this ceiling allows (≤1
// completed turn) — pinned equal by TestRangesFoldRetainsAtMostTailTurns
// rather than by sharing this boundary (clamping its fold end to this tail
// would strand the kept turns behind the appended note and structurally fail
// the tl1396 95% partial-cache line: prefix/(prefix+note+tail) < 0.95 whenever
// the tail exceeds prefix/19).
func (a *Agent) recentTailStart(msgs []provider.Message, head, budget int) int {
	start := tailStart(msgs, head, budget, a.messageTokens, a.tailFloor())
	if turnStart := tailTurnBoundary(msgs, head); turnStart > start {
		return turnStart
	}
	return start
}

// planCompaction returns [head:start] to fold while retaining the newest 16%
// of the model window (任务 1717: capped at 32K and at recentTailMaxTurns user
// turns) and keeping tool-call/result groups balanced.
func (a *Agent) planCompaction(msgs []provider.Message, min int, force bool) (head, start int, ok bool) {
	head = a.pinnedPrefixLen(msgs)
	if a.destinationContextWindow() > 0 {
		budget := a.recentTailBudget()
		if force {
			// 任务 1717: the halving ledger prices images by resolution too —
			// the base-blind census read screenshot sessions as nearly free and
			// handed the halved budget to a tail the wire would bill far over.
			if half := estimateTailMessagesTokens(modelInputMessages(msgs)) / 2; half > 0 && half < budget {
				budget = half
			}
		}
		// tl1395: the PREFERRED boundary walks the billing ruler (messageTokens
		// prices images and drifts with the session calibration). The old
		// msgChars×tokPerChar census could not see images: it left whole
		// screenshot batches in the verbatim tail, the installed projection
		// crossed the window, and the next request paid the 400 → rescue →
		// 压前反升 chain.
		start = a.recentTailStart(msgs, head, budget)
		// Conservative second opinion (kept from the pre-tl1395 shape): the
		// estimateTextTokens census errs HIGH (~1 token per rune — 4x the real
		// ASCII rate, ~right for CJK), so a tail the cheap walk admits can still
		// be trimmed further when the session drifts from the cold estimate.
		// It only ever advances start — over-folding, never under-folding — and
		// the install gate (acceptCheckpointCandidate) keeps an over-fold from
		// raising the projection. tailStart already bounds the tail at the
		// budget on the billing ruler; this census is pure extra safety.
		// 任务 1717: the census prices images by resolution now — a screenshot
		// tail the old census read as nearly free can trim here too.
		floor := max(head, len(msgs)-a.tailFloor())
		remeasure := force || !a.strictAlternatingRoles
		for remeasure && start < floor && estimateTailMessagesTokens(provider.ModelMessages(msgs[start:])) > budget {
			start++
			for start < floor && start < len(msgs) && msgs[start].Role == provider.RoleTool {
				start++
			}
		}
	} else {
		// No window: keep a fixed recent count, aligned off tool results.
		start = len(msgs) - a.tailFloor()
		for start > head && start < len(msgs) && msgs[start].Role == provider.RoleTool {
			start--
		}
	}
	start = max(start, head)
	if start-head < min {
		return head, start, false
	}
	return head, start, true
}

func (a *Agent) tailFloor() int {
	return 0
}

// tailStart walks newest→oldest, growing the verbatim tail until the next
// message would push its token estimate past budgetTokens (but never below
// minKeep messages), then aligns the boundary back off any tool result so the
// tail never begins with an orphan whose assistant tool_calls were summarized
// away. msgTokens is the per-message pricing ruler; callers pass the billing
// ruler (messageTokens) so the planned tail fits the window-derived budget in
// the same unit the wire bills with (tl1395 — the old char census was blind
// to images and priced the budget in a different caliber).
func tailStart(msgs []provider.Message, head, budgetTokens int, msgTokens func(provider.Message) int, minKeep int) int {
	start := len(msgs)
	acc := 0
	for i := len(msgs) - 1; i > head; i-- {
		c := msgTokens(msgs[i])
		if len(msgs)-i > minKeep && acc+c > budgetTokens {
			break
		}
		acc += c
		start = i
	}
	// start == len(msgs) when nothing fit the tail (a session too small to have a
	// message after head); there is no msgs[start] to align off, and the caller's
	// minCompactMessages check then no-ops the pass.
	for start > head && start < len(msgs) && msgs[start].Role == provider.RoleTool {
		start--
	}
	return start
}

// tokPerChar derives a tokens-per-character ratio from the last turn's real
// usage so per-message estimates track the provider's tokenizer without a local
// one. Reasoning content is excluded from the char count to match the prompt
// actually sent (the provider strips it), and so are image tokens (任务 1025):
// compactChars is text-only, so the numerator must be too, or an image session
// inflates the ratio and over-prices every later text turn. Falls back to
// ~4 chars/token before any usage is known, and ignores absurd ratios.
func (a *Agent) tokPerChar() float64 {
	if cal := a.sess.output.promptCalibration.Load(); cal != nil && cal.compactChars > 0 {
		if textTokens := cal.promptTokens - cal.imageTokens; textTokens > 0 {
			if r := float64(textTokens) / float64(cal.compactChars); r > 0.05 && r < 2 {
				return r
			}
		}
	}
	return fallbackTokPerChar
}

// msgChars counts the characters that ride to the provider for one message —
// content plus tool-call names and arguments, but not reasoning (stripped on
// send).
func msgChars(m provider.Message) int {
	if m.LocalOnly {
		return 0
	}
	n := len(m.Content)
	for _, tc := range m.ToolCalls {
		n += len(tc.Name) + len(tc.Arguments)
	}
	return n
}

func charsOfMessages(msgs []provider.Message) int {
	n := 0
	for _, m := range msgs {
		n += msgChars(m)
	}
	return n
}

// summarize asks the executor's own provider to distill a replayed prefix into
// a briefing. instructions is optional /compact focus + PreCompact text.
// Named returns so defer can attach RequestCount and still return usage.
// tl2120 r2（包146 现场 B）：分段道的 fragment/merge 请求各自携带一份完整的
// 简报规格（extractFragmentInstruction / extractMergeInstruction——自带标题
// 结构、terse 规则与收尾约束）。它们经由共享的 summaryRequest 落地时曾被再
// 叠一层单发基底：compactionInstruction 的「Be exhaustive … prefer over- to
// under-including」+「## Task tree 全量 reproduce every item's exact status」
// 与 fragment 模板的「capture everything this fragment establishes」合流后，
// 模型被要求同时满足两份 spec——密段（新17 2.3M 会话的最新段）的 digest 直接
// 写穿 8192 输出预算（finish=length，r2 装机现场 prompt≈8.3 万 out=8192；
// 对照段 3534 收住）。识别键=两份模板各自的稳定首行（与 compactionBriefingLead
// 同机制）：完整规格原样放行，不再叠加单发基底；单发路径与自由 focus 不受影响。
const (
	fragmentBriefingLead = "This is fragment "
	mergeBriefingLead    = "The following are sequential fragment briefings"
)

// standaloneBriefingInstruction reports whether instructions is already a
// complete chunked-lane briefing spec that must ride the request verbatim.
func standaloneBriefingInstruction(instructions string) bool {
	t := strings.TrimSpace(instructions)
	return strings.HasPrefix(t, fragmentBriefingLead) || strings.HasPrefix(t, mergeBriefingLead)
}

func compactionInstructionWithFocus(instructions string) string {
	if standaloneBriefingInstruction(instructions) {
		return instructions
	}
	instruction := compactionInstruction
	if strings.TrimSpace(instructions) != "" {
		instruction += "\n\nAdditional focus for this compaction (prioritize keeping this):\n" + strings.TrimSpace(instructions)
	}
	return instruction
}

// compactionBriefingLead is the stable first line of compactionInstruction: the
// recognition key that keeps the briefing out of transcripts even though it shares the
// host origin with user-visible guidance (see IsHostProtocolMessage).
var compactionBriefingLead = func() string {
	if idx := strings.IndexByte(compactionInstruction, '\n'); idx >= 0 {
		return compactionInstruction[:idx]
	}
	return compactionInstruction
}()

// IsCompactionBriefingInstruction reports whether text is a compaction briefing, with or
// without the focus section compactionInstructionWithFocus appends.
func IsCompactionBriefingInstruction(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), compactionBriefingLead)
}

// summaryRequest builds the exact cache-aligned request shape used by
// summarize. Keeping planning and execution on this shared builder prevents a
// supposedly safe overflow fold from being rejected only after it is selected.
func (a *Agent) summaryRequest(region []provider.Message, instructions string) provider.Request {
	prefix := append([]provider.Message(nil), region...)
	if len(prefix) == 0 || prefix[0].Role != provider.RoleSystem {
		visible := a.modelVisibleMessages()
		if len(visible) > 0 && visible[0].Role == provider.RoleSystem {
			prefix = append([]provider.Message{visible[0]}, prefix...)
		}
	}
	messages := a.normalizeModelRequestMessages(prefix)
	messages = append(messages, HostGeneratedUserMessage(compactionInstructionWithFocus(instructions)))
	var schemas []provider.ToolSchema
	if a.svc.tools != nil {
		schemas = a.providerToolSchemas()
	}
	return provider.Request{
		Messages:    messages,
		Tools:       schemas,
		MaxTokens:   a.summaryOutputBudget(),
		Temperature: provider.OptionalTemperature(a.temperature),
	}
}

// summarize asks the executor's own provider to distill a replayed prefix into
// a briefing. instructions is optional /compact focus + PreCompact text.
// tl2002: hot selects the serving lane — the aligned replay form rides the
// conversation destination (prefix-cache hit), miss-shaped callers pass false
// for the task-707 compact destination.
func (a *Agent) summarize(ctx context.Context, region []provider.Message, instructions string, hot bool) (string, *provider.Usage, error) {
	req := a.summaryRequest(region, instructions)
	summary, usage, err := a.runSummaryRequest(ctx, req, hot)
	a.observeSummaryOutcome(req, usage, err)
	return summary, usage, err
}

// runSummaryRequest admits, sends, and drains one summary request at the
// standard output budget. hot=false (the compact-lane default) keeps the
// task-707 destination rule for every miss-shaped caller.
func (a *Agent) runSummaryRequest(ctx context.Context, req provider.Request, hot bool) (summary string, usage *provider.Usage, err error) {
	return a.runSummaryRequestWithBudget(ctx, req, a.summaryOutputBudget(), hot)
}

// runSummaryRequestWithBudget admits, sends, and drains one summary request,
// clipping its output to the given budget. 任务 812: the truncation retry
// passes a doubled budget; every other caller keeps summaryOutputBudget.
// Named returns so defer can attach RequestCount and still return usage.
// 任务 707: the cold lane (hot=false) serves from compactionDestination() —
// the armed economic model when it resolves, else the conversation destination
// exactly as before. tl2002: the hot lane (aligned replay form) serves from
// the conversation destination so the request can hit the conversation model's
// prefix cache. Admission and the output budget above stay sized against the
// conversation model (the fold plan is independent of who writes the digest).
func (a *Agent) runSummaryRequestWithBudget(ctx context.Context, req provider.Request, outputBudget int, hot bool) (summary string, usage *provider.Usage, err error) {
	summaryDest := a.compactionDestinationFor(hot)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ctx = provider.WithRequestAttemptCounter(ctx)
	// tl2105 缺陷3: request-boundary liveness check. A compaction pass stamps
	// its conversation epoch; a control-plane session swap (recovery-adopt,
	// SetSession) bumps it. Failing HERE — before admission, before the wire —
	// is what turns "13 requests / 52,588 output burned before the commit CAS
	// noticed" into "the pass dies at its next dispatch". Wrapped in
	// errCompressStaleContext so every downstream lane keeps the stale-context
	// semantics; errCompactionSessionReplaced keeps the reason honest.
	if a.compactionLineageStale(ctx) {
		return "", usage, fmt.Errorf("%w (%w): detected at the summary request boundary", errCompressStaleContext, errCompactionSessionReplaced)
	}
	defer func() {
		usage = provider.UsageWithRequestAttemptCount(ctx, usage)
		if usage != nil && (usage.TotalTokens > 0 || usage.RequestCount > 0) {
			a.svc.sink.Emit(event.Event{Kind: event.Usage, ModelRef: summaryDest.ref, Usage: usage, Pricing: summaryDest.pricing, UsageSource: event.UsageSourceCompaction})
		}
	}()
	defer trackPublishedHostStream(ctx, cancel)()
	if err := a.applySummaryAdmissionToRequest(&req); err != nil {
		return "", usage, err
	}
	if req.MaxTokens > outputBudget {
		req.MaxTokens = outputBudget
	}
	if req.MaxTokens < 256 {
		return "", usage, fmt.Errorf("summary output budget too small (%d tokens)", req.MaxTokens)
	}
	dest := summaryDest.prov
	if dest == nil {
		return "", usage, fmt.Errorf("summary unavailable")
	}
	// 任务 556/tl1751: the live compaction readout rides the StreamAuxiliary
	// progress bypass — chunks reach the meter as they ARRIVE on the wire, not
	// after the atomicity buffer drains post-terminal (the 20261122 现场: a
	// 130.8s compaction emitted 2 frames, the second draining 1884 tokens in
	// 112ms = 16838 tps fake average). runSummaryRequestWithBudget is the
	// single summary stream point shared by every summarizer shape (replay,
	// slim transcript, chunked fragments and merges), so this one hook covers
	// all compaction paths; with no active pass the meter no-ops.
	ch, err := provider.StreamAuxiliary(provider.WithRecoverySleeper(
		provider.WithStreamProgress(ctx, a.compactionLiveAddOutput), recoverySleep), dest, req)
	if err != nil {
		return "", usage, err
	}

	// tl1770 观测增强（用户拍板 20261123 14:43）: every summary request logs a
	// cache readout when its stream ends — cache_hit/cache_miss/ttft/
	// prompt_tokens. The compaction usage already rode the UsageSource=
	// compaction event with no log line, so an 800K full prefill that missed
	// the prefix cache (tens-to-hundreds times the cost of a hit) had no
	// per-request evidence to reconcile against. Observation only — no
	// behavior reads this line. Registered after the stream opens: failures
	// that never reach the wire (admission, no destination) have no readout
	// and stay with the retry ladder's own logs.
	streamStart := time.Now()
	var firstChunkAt time.Time
	defer func() {
		ttftMs := int64(-1)
		if !firstChunkAt.IsZero() {
			ttftMs = firstChunkAt.Sub(streamStart).Milliseconds()
		}
		var prompt, hit, miss, cacheWrite, out int
		var finish string
		if usage != nil {
			prompt = usage.PromptTokens
			hit = usage.CacheHitTokens
			miss = usage.CacheMissTokens
			cacheWrite = usage.CacheWriteTokens
			out = usage.CompletionTokens
			finish = usage.FinishReason
		}
		fields := []any{
			"session", a.sessionLogRef(), "model_ref", a.summaryDestinationRefFor(hot),
			"summary_lane", summaryLaneLabel(hot),
			"prompt_tokens", prompt, "cache_hit_tokens", hit, "cache_miss_tokens", miss,
			"cache_write_tokens", cacheWrite, "out_tokens", out,
			"ttft_ms", ttftMs, "duration_ms", time.Since(streamStart).Milliseconds(),
		}
		if finish != "" {
			fields = append(fields, "finish_reason", finish)
		}
		if err != nil {
			fields = append(fields, "err", err.Error())
			slog.Warn("agent: summary request cache readout", fields...)
			return
		}
		// tl2002 需求⑤ 兜底告警: a HOT request that measured a near-zero hit
		// ratio is the prefix-alignment-failure signature (the request was
		// supposed to share the conversation prefix byte-for-byte). Observation
		// only — no behavior reads this line; the threshold is env-tunable
		// (REASONIX_HOT_COMPACT_HIT_WARN_RATIO, default 0.80) without adding a
		// settings key (任务书 non-goals). Cold requests are exempt: a miss is
		// their expected shape.
		if hot && hotCompactHitRatioWarn(hit, miss) {
			ratio := 0.0
			if total := hit + miss; total > 0 {
				ratio = float64(hit) / float64(total)
			}
			slog.Warn("agent: hot compaction cache hit below threshold — prefix alignment suspect",
				"session", a.sessionLogRef(), "model_ref", a.summaryDestinationRefFor(hot),
				"cache_hit_tokens", hit, "cache_miss_tokens", miss,
				"hit_ratio", ratio, "warn_threshold", hotCompactHitWarnThreshold(),
				"prompt_tokens", prompt)
		}
		slog.Info("agent: summary request cache readout", fields...)
	}()

	// Unblock on timeout if the stream stalls while open.
	var b strings.Builder
	var reasoning strings.Builder
	toolCalls := 0
	for {
		select {
		case <-ctx.Done():
			return "", usage, ctx.Err()
		case chunk, ok := <-ch:
			if !ok {
				if usage != nil && usage.FinishReason == "length" {
					// tl2105 缺陷1: the single truncation verdict records the
					// window-saturation fingerprint (provider-billed input vs
					// window) — the one trusted signal for the fail-fast gate.
					a.noteSummaryWindowSaturation(usage)
					// tl2120r3 L3①: the partial text survives the truncation
					// verdict — returned alongside the error so the merge lane's
					// truncated-degrade level can use it. Every caller must keep
					// checking err first; the summary stays empty for every
					// non-truncation failure shape.
					return strings.TrimSpace(b.String()), usage, fmt.Errorf("%w: provider reached the output token limit", errSummaryOutputTruncated)
				}
				s := strings.TrimSpace(b.String())
				if s == "" {
					// Thinking providers may answer with reasoning_content only. Surface
					// it as the briefing unless the turn also reached for tools: that
					// reasoning is private chain-of-thought, not digest material.
					r := strings.TrimSpace(reasoning.String())
					if r == "" || toolCalls > 0 {
						// tl1714: the shape readout separates "billed nothing" from
						// "billed tool-call arguments / reasoning only" (out>0 判空
						// 现场形态) without touching transcript content.
						outTokens := 0
						if usage != nil {
							outTokens = usage.CompletionTokens
						}
						return "", usage, fmt.Errorf("%w (text=0 reasoning_bytes=%d tool_calls=%d out_tokens=%d)", errSummaryEmptyOutput, len(r), toolCalls, outTokens)
					}
					return truncateUTF8Bytes(r, summaryReasoningMaxBytes), usage, nil
				}
				return s, usage, nil
			}
			// tl1770 观测增强: TTFT reads the first chunk of ANY type that
			// arrives after the stream opened — a wire-level first-token read,
			// not a text-only one (usage-only streams still carry a latency
			// shape worth reading).
			if firstChunkAt.IsZero() {
				firstChunkAt = time.Now()
			}
			switch chunk.Type {
			case provider.ChunkText:
				// tl1751: no meter feed here — the text was already counted by
				// the WithStreamProgress bypass at arrival (above); feeding at
				// drain time too would double-count the readout.
				b.WriteString(chunk.Text)
			case provider.ChunkReasoning:
				reasoning.WriteString(chunk.Text)
			case provider.ChunkToolCall, provider.ChunkToolCallStart:
				toolCalls++
			case provider.ChunkUsage:
				usage = chunk.Usage
			case provider.ChunkError:
				return "", usage, chunk.Err
			}
		}
	}
}

// summarizeOnce performs the application-layer summary request. 任务 812: an
// output truncation gets exactly one retry at twice the output budget (studio
// summaryRetryOutputMaxTokens semantics) before the failure escapes to the
// chunked ladder. tl1714: an empty-output verdict (including the out>0 shapes
// billed on tool-call arguments or reasoning-only) gets exactly ONE same-shape
// replay — the 20261119 现场 (three empty outputs, cache=warm, out=41~1026)
// was model-shape jitter, not a deterministic rejection; one bounded replay
// precedes the tl1587 segment escalation, which still owns the oversized
// regime. A replay that still comes back empty fails upward unchanged.
func (a *Agent) summarizeOnce(ctx context.Context, fold []provider.Message, instructions string, hot bool) (string, *provider.Usage, error) {
	summary, usage, err := a.summarize(ctx, fold, instructions, hot)
	if errors.Is(err, errSummaryEmptyOutput) && ctx.Err() == nil {
		slog.Warn("agent: summarizer returned empty output — replaying the same request once",
			"session", a.sessionLogRef(), "model_ref", a.summaryDestinationRefFor(hot),
			"fold_tokens", a.guardedSummaryInputTokens(fold), "err", err)
		retried, retryUsage, retryErr := a.summarize(ctx, fold, instructions, hot)
		// Both attempts ride one summary call's bill (812 precedent): merge the
		// usages so the fold telemetry sees the whole spend.
		merged := mergeSamplingUsage(usage, retryUsage)
		if retryErr == nil {
			return retried, merged, nil
		}
		return "", merged, retryErr
	}
	if err == nil || !errors.Is(err, errSummaryOutputTruncated) {
		return summary, usage, err
	}
	// tl2105 缺陷1: when THIS attempt's own usage proves the input saturated
	// the shared window (billed prompt ≥ window−budget/2), the doubled-budget
	// retry is structurally doomed — the provider enforces input+output ≤
	// window, so the wire output room is ~0 regardless of the budget we send
	// (the 20261208 14:38:12→14:38:38 pair: 230s prefill + a 26s cached
	// confirmation, both length). Fail straight into the chunked ladder.
	if summaryOutputSaturated(a.effectiveContextWindow(), a.summaryOutputBudget(), usage) {
		slog.Warn("agent: summary attempt saturated the shared window — skipping the doubled-budget retry",
			"session", a.sessionLogRef(), "model_ref", a.summaryDestinationRefFor(hot),
			"prompt_tokens", usage.PromptTokens, "output_budget", a.summaryOutputBudget(),
			"fold_tokens", a.guardedSummaryInputTokens(fold), "err", err)
		return "", usage, err
	}
	req := a.summaryRequest(fold, instructions)
	req.MaxTokens = a.summaryOutputBudget() * summaryRetryBudgetMultiplier
	retried, retryUsage, retryErr := a.runSummaryRequestWithBudget(ctx, req, req.MaxTokens, hot)
	a.observeSummaryOutcome(req, retryUsage, retryErr)
	// Both attempts ride on one summary call's bill: merge the usages so the
	// fold telemetry and the chunked run budget see the whole spend.
	merged := mergeSamplingUsage(usage, retryUsage)
	if retryErr == nil {
		return retried, merged, nil
	}
	// tl2120r3 L3①: a retry that truncated again still produced partial text —
	// surface it with the error so the merge lane's truncated-degrade level can
	// install it instead of voiding a finished fragment tree. retried is empty
	// for every non-truncation failure, so this cannot leak text into other
	// error shapes.
	if retried != "" {
		return retried, merged, retryErr
	}
	return "", merged, retryErr
}

// renderTranscript flattens messages into a bounded transcript for the
// transcript-form summary request. Tool bodies are the provider-visible
// Content cut to slimToolResultRunes; RawContent never enters a summary.
// The compaction summary is the one place a later turn can still see why the model
// chose a direction, and Trace-as-State (arXiv 2609.02702) puts that trace in front of
// the question because it is the highest-signal part of the history. Two knobs stop it
// from eating the budget the summary itself needs: reasoningTraceBudget is the total the
// summarizer will see, allocated newest-first (a reader needs the current direction, not
// the opening moves), and reasoningTraceChars is the tail window per assistant message,
// since a decision lands at the end of a reasoning block.
const (
	// 2 KiB keeps the trace inside the slim transcript contract (see
	// TestSlimSummaryRequestIsBoundedAndToolFree): the trace is a bounded part of the
	// summary input, not an addition on top of it.
	reasoningTraceBudget = 2 * 1024
	reasoningTraceChars  = 700
)

// reasoningTraceAllowance decides how many characters of reasoning ride into the
// summarizer for each message.
func reasoningTraceAllowance(msgs []provider.Message) []int {
	allowance := make([]int, len(msgs))
	left := reasoningTraceBudget
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != provider.RoleAssistant || m.LocalOnly || m.ReasoningContent == "" {
			continue
		}
		kept := len(m.ReasoningContent)
		if kept > reasoningTraceChars {
			kept = reasoningTraceChars
		}
		if kept > left {
			kept = left
		}
		if kept <= 0 {
			continue
		}
		allowance[i] = kept
		left -= kept
	}
	return allowance
}

// renderTranscript renders the messages a summarizer reads. With traceAsState on it
// also carries the assistant's own reasoning (see reasoningTraceAllowance); off, the
// render is exactly what it always was.
func (a *Agent) renderTranscript(msgs []provider.Message) string {
	var b strings.Builder
	var allowance []int
	if a != nil && a.traceAsState {
		allowance = reasoningTraceAllowance(msgs)
	}
	for i, m := range msgs {
		if m.LocalOnly {
			continue
		}
		switch m.Role {
		case provider.RoleUser:
			fmt.Fprintf(&b, "[user]\n%s\n\n", m.Content)
		case provider.RoleAssistant:
			// A trace is a draft, not a verified finding: label it so a summary never
			// promotes a guess into a fact.
			kept := 0
			if len(allowance) > i {
				kept = allowance[i]
			}
			if kept > 0 {
				trace := m.ReasoningContent
				if len(trace) > kept {
					trace = trace[len(trace)-kept:]
				}
				fmt.Fprintf(&b, "[assistant thinking — may be wrong, treat as a draft hint only]\n…%s\n", trace)
			}
			if m.Content != "" {
				fmt.Fprintf(&b, "[assistant]\n%s\n", m.Content)
			}
			for _, tc := range m.ToolCalls {
				fmt.Fprintf(&b, "[assistant calls %s] %s\n", tc.Name, summarizeToolArgs(tc.Arguments))
			}
			b.WriteString("\n")
		case provider.RoleTool:
			fmt.Fprintf(&b, "[tool %s result]\n%s\n\n", m.Name, slimToolResult(m.Content))
		case provider.RoleSystem:
			fmt.Fprintf(&b, "[system]\n%s\n\n", m.Content)
		}
	}
	return b.String()
}

// summarizeToolArgs returns a short summary of tool-call arguments instead of
// the full JSON. This prevents the summarizer from reproducing long argument
// text (like sub-agent task prompts) in the compaction summary, which would
// leak into the session as a user message (#4317).
func summarizeToolArgs(args string) string {
	if args == "" {
		return "(no arguments)"
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(args), &parsed); err != nil {
		// Not valid JSON — return a length hint instead of raw text.
		return fmt.Sprintf("(%d bytes)", len(args))
	}
	keys := make([]string, 0, len(parsed))
	for k := range parsed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return fmt.Sprintf("{%s} (%d keys)", strings.Join(keys, ", "), len(parsed))
}
