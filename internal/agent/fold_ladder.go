package agent

import "reasonix/internal/provider"

// foldRequest is what one fold attempt asks of the summarizer. force shrinks
// the verbatim tail, mustFree caps the summary input to the safe prefix, and
// allowChunked permits the multi-request fragment path after a size failure.
type foldRequest struct {
	force, mustFree, allowChunked bool
	// slim renders the fold as one bounded transcript instead of the
	// cache-aligned replay. It is a rung on the overflow ladder, never a default.
	slim bool
	// tl1770 拍板②（用户 20261123 15:05）: fullSend is the regular lane's
	// summary input — the WHOLE model-visible view (system + fold region +
	// verbatim D tail) plus the appended instruction, shaped like the
	// conversation request itself so the provider's prefix-based cache covers
	// it end to end (codex compact.rs sends history + appended instruction
	// the same way). The region arrives already admitted — preFoldFullSendInput
	// priced it at the planning site and head-trimmed it to the safe budget
	// when it overflowed (拍板③). nil keeps the fold-region request: the focus
	// 选段道, the slim ladder rung and the chunked fragments are unchanged.
	fullSend []provider.Message
	// tl2105b 增量2（用户 20261208 16:2x 拍板）: the planning site judged the
	// fold region (BEFORE the #9572 safe-prefix cap, which pins every pressure
	// fold under singleBudget and would make a post-cap check vacuous) larger
	// than one summary request budget — the pass enters the segmented lane
	// directly instead of burning a single rung that structurally cannot
	// produce an in-budget digest. summarizeFold ORs this with its own
	// post-plan check (manual lanes skip the cap, so the local check still
	// bites there).
	oversizedFold bool
	// tl2368 分段保底①（统一规划）：规划位点判定「本次必须分段」——完整折叠
	// 区（未截短）装不进一次摘要请求预算（summaryInputBudget），且该道原本会
	// 被单发安全前缀收窄。置位时收窄被跳过、完整折叠区直达分段道（一次交阶
	// 梯/并发池/合并），单发 rung、validateSafeSummaryRequest 与 fullSend
	// admission 同步跳过——逐段真实请求由分段管线的 pre-send admission 逐次
	// 校验。此前收窄在前、分段判定在后，分段道只见局部前缀：每轮从最小档重
	// 切、同一折叠区被多轮分别规划（诊断 20261219 §3.2/§3.3）。
	segmentPlan bool
}

// summaryInputModeFor labels the summarizer input for telemetry and the
// chunked-fallback gate. The slim rung overrides the replay-shape labels.
func summaryInputModeFor(req foldRequest, pinned, rewritten bool) string {
	switch {
	case req.slim:
		return SummaryInputSlim
	case pinned:
		return SummaryInputNonPrefix
	case rewritten:
		return SummaryInputExtensionRewritten
	default:
		return SummaryInputCachePrefix
	}
}

// Overflow ladder for one maintenance transaction: replay-form summaries first
// (each re-planned on the calibration a provider overflow just corrected),
// then one transcript-form summary, then the fragment path when allowed.
const maxSummaryReplans = 2

// summaryLadder paces the fold attempts of one maintenance transaction and
// absorbs provider overflows by moving to the next rung instead of failing.
type summaryLadder struct {
	remaining int // successful summaries still allowed by the trigger's policy
	replans   int // overflow re-plans consumed
	slim      bool
}

func newSummaryLadder(maxSummaries int) *summaryLadder {
	return &summaryLadder{remaining: maxSummaries}
}

// next reports whether another fold attempt may start and consumes one slot.
func (l *summaryLadder) next() bool {
	if l.remaining <= 0 {
		return false
	}
	l.remaining--
	return true
}

func (l *summaryLadder) request(force, mustFree, allowChunked bool) foldRequest {
	return foldRequest{force: force, mustFree: mustFree, allowChunked: allowChunked, slim: l.slim}
}

// absorbOverflow moves to the next rung after a provider overflow and returns
// the slot it consumed, so the caller retries without spending a summary. A
// re-plan is only worth a request when the reply carried the prompt count
// that recalibrates it; otherwise the transcript form is the next rung.
func (l *summaryLadder) absorbOverflow(err error) bool {
	limit := provider.AsContextLimitError(err)
	if limit == nil {
		return false
	}
	switch {
	case limit.PromptTokens > 0 && l.replans < maxSummaryReplans && !l.slim:
		l.replans++
	case !l.slim:
		l.slim = true
	default:
		return false
	}
	l.remaining++
	return true
}
