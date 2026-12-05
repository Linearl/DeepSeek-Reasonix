package agent

import (
	"log/slog"
	"os"
	"strconv"
	"strings"

	"reasonix/internal/provider"
)

// 任务 707: the economic compaction model. Compaction digests are long
// outputs billed at the conversation model's rate; when the host arms
// Options.CompactModel (the lab switch + "provider/model" target, resolved
// boot-side by config.CompactModelLive), every summary request is served by
// that destination instead.
//
// Scope discipline (task book): only the *serving destination* switches. The
// summary request's safety caps, admission and chunking keep sizing against
// the conversation model's window (the fold plan is model-independent of who
// writes the digest), and the installed projection stays valid across later
// conversation-model switches — task 638 made projection validity a
// content-hash question (CoveredPrefixHash, model-independent) and demoted
// the promptCacheKey lineage to a pure cache namespace with rebind, so a
// digest written by an economic model under the conversation model's lineage
// key survives switching back and forth exactly as before.

// summaryDestination names the provider serving a summary request, the
// billable ref its usage events carry, and the pricing those events price
// against. The zero-prov shape never occurs: every constructor falls back to
// the conversation destination.
type summaryDestination struct {
	prov    provider.Provider
	ref     string
	pricing *provider.Pricing
}

// compactionDestination resolves the summary request's destination. With no
// compact model armed (the default, and the whole pre-707 surface) this is
// byte-for-byte the conversation destination. An armed ref resolves once
// through the same resolver seam the session model override uses (task 148);
// a successful resolution is cached for the agent's lifetime (a settings
// change rebuilds the agent, so no invalidation path is needed). Resolution
// failures are NOT cached: the next summary retries, and until one succeeds
// every summary falls back to the conversation model — compaction must never
// block on the economic model being misconfigured.
func (a *Agent) compactionDestination() summaryDestination {
	conversation := summaryDestination{
		prov:    a.providerForRequest(),
		ref:     a.destinationModelRef(),
		pricing: a.destinationPricing(),
	}
	ref := strings.TrimSpace(a.compactModel)
	if ref == "" {
		return conversation
	}
	// tl1083 §5.2: a compact model that rejected the key (401) is blocked for
	// the agent's lifetime — the summary lane switched to the conversation
	// destination the moment the rejection was seen (summarizeFold), and
	// later passes must not re-walk the backoff ladder against the same dead
	// key. The flag clears on the next agent rebuild, so fixing the key plus
	// any settings change re-arms the economic model.
	if a.compactModelAuthBlocked.Load() {
		return conversation
	}
	if cached, ok := a.compactModelDestination.Load().(*summaryDestination); ok && cached != nil {
		return *cached
	}
	if a.svc.modelResolver == nil {
		slog.Warn("agent: compact model unavailable — resolver not wired; summary served by the conversation model",
			"ref", ref, "conversation_ref", conversation.ref)
		return conversation
	}
	prov, err := a.svc.modelResolver.Resolve(provider.Selection{Ref: ref})
	if err != nil {
		slog.Warn("agent: compact model unresolved — summary served by the conversation model",
			"ref", ref, "err", err.Error(), "conversation_ref", conversation.ref)
		return conversation
	}
	dest := &summaryDestination{prov: prov, ref: ref, pricing: a.compactModelPricing}
	a.compactModelDestination.Store(dest)
	slog.Info("agent: compaction summary served by the configured compact model", "ref", ref)
	return *dest
}

// tl2002 模型分派口径: dispatch by REQUEST SHAPE (任务书「请求形态分派」,
// 动态命中率切换候二期). summaryLaneHot is the shape half of the rule: the
// aligned single-shot replay form (SummaryInputCachePrefix — tl1770 fullSend
// or the fold-region replay, both "历史原样前缀 + 末尾压缩指令") CAN hit the
// conversation model's prefix cache the preceding conversation requests just
// wrote, so it is served by the CONVERSATION destination — where a hit bills
// the cheap cached-input rate. Every miss-shaped request (slim transcript,
// chunked fragments/merges, segmented lane, ranges folds, extension-rewritten
// / non-prefix forms) and every cold_batch pass (structurally stale prefix)
// goes to the COLD lane — the armed 冷压缩模型 — whose full-price miss is ~4x
// cheaper than the conversation model's. Conservative by construction: an
// uncertain shape dispatches cold (losing at most the hit discount), never
// hot. The trigger half (which label forces cold regardless of shape) is
// triggerForcesColdLane below, applied by the callers —
// foldSummaryWithTelemetry for the pass lane, foldToSummaryLane(false) for
// the chunked lane.
func summaryLaneHot(inputMode string) bool {
	return inputMode == SummaryInputCachePrefix
}

// triggerForcesColdLane is the TRIGGER half of the dispatch rule (tl2036 R1
// 语义拆分, revising tl2002's "cold_batch only" blanket): the ONLY label that
// forces the cold lane regardless of request shape is cold_batch — the tl2001
// project-menu batch compacts sessions whose prefix has long gone stale, so
// even the aligned replay form cannot hit and the full-price miss belongs on
// the cheap 冷压缩模型. The task-297 desktop loop (cold_cache) deliberately
// does NOT force cold: it compacts before the session cools, so its aligned
// replay form can still hit the warm conversation prefix — dispatching it to
// another model would burn the very prefix the pass exists to save
// (promptCacheKey carries modelRef). Every other label — manual/ui/slash/
// serve, cold_cache, unknown future labels — reads false and lets the SHAPE
// rule decide (an aligned form rides hot, a miss shape rides cold). The
// paired trigger→lane mapping is pinned by
// TestTriggerForcesColdLaneMappingTl2036 (破坏即红: flipping either half of
// the mapping turns the pair red).
func triggerForcesColdLane(trigger string) bool {
	return trigger == CompactionTriggerColdBatch
}

// compactionDestinationFor resolves the summary request's destination for one
// lane. The hot lane is byte-for-byte the pre-707 conversation destination —
// the compact arm, its resolver cache and its auth-block flag never enter the
// decision (a hot request must not consume or poison the compact model's
// resolution state). The cold lane is compactionDestination(), the task-707
// serving rule unchanged.
func (a *Agent) compactionDestinationFor(hot bool) summaryDestination {
	if hot {
		return summaryDestination{
			prov:    a.providerForRequest(),
			ref:     a.destinationModelRef(),
			pricing: a.destinationPricing(),
		}
	}
	return a.compactionDestination()
}

// summaryDestinationRefFor is summaryDestinationRef under a lane: the hot lane
// always reports the conversation ref, the cold lane the armed compact ref
// (with the same pre-707 fallback when unset or auth-blocked).
func (a *Agent) summaryDestinationRefFor(hot bool) string {
	if hot {
		return a.destinationModelRef()
	}
	return a.summaryDestinationRef()
}

// summaryLaneLabel names the lane in log fields: hot = the aligned replay form
// served by the conversation model (prefix-cache hit expected), cold = every
// miss-shaped request served by the 冷压缩模型 when armed.
func summaryLaneLabel(hot bool) string {
	if hot {
		return "hot"
	}
	return "cold"
}

// hotCompactHitWarnThreshold is the tl2002 fallback alert threshold: a hot
// compaction whose cache-hit ratio lands under it signals a broken prefix
// alignment. Env-tunable (REASONIX_HOT_COMPACT_HIT_WARN_RATIO, a 0..1 float)
// without adding a settings key; unset or invalid reads the default 0.80
// (任务书「<80%，阈值可配」).
const hotCompactHitWarnDefault = 0.80

func hotCompactHitWarnThreshold() float64 {
	raw := strings.TrimSpace(os.Getenv("REASONIX_HOT_COMPACT_HIT_WARN_RATIO"))
	if raw == "" {
		return hotCompactHitWarnDefault
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v <= 0 || v > 1 {
		return hotCompactHitWarnDefault
	}
	return v
}

// hotCompactHitRatioWarn reports whether a successful hot summary request's
// usage measurement is a low-hit signal worth the WARN. Only measurable,
// cache-carrying rounds count: unknown/estimated usage (provider reported no
// cache surface) and rounds with no miss denominator stay silent — they are
// "no measurement", not "alignment failure" (任务317 zero-usage attribution
// precedent).
func hotCompactHitRatioWarn(hit, miss int) bool {
	if hit+miss <= 0 {
		return false
	}
	return float64(hit)/float64(hit+miss) < hotCompactHitWarnThreshold()
}

// summaryDestinationRef is the billable ref the NEXT summary request reaches:
// the armed compact ref when set and not auth-blocked (whether or not it
// currently resolves — the usage event follows the destination, and the
// 任务635 lane compares this ref across attempts so a mid-flight
// conversation-model switch cannot trick it into blindly resending a
// deterministic 400 the compact model produced), else the conversation ref.
// With the switch off this is exactly destinationModelRef(), byte-for-byte
// the pre-707 lane. The tl1083 auth-block reads here too so every retry-lane
// comparison stays anchored to the ref that will actually serve.
func (a *Agent) summaryDestinationRef() string {
	if ref := strings.TrimSpace(a.compactModel); ref != "" && !a.compactModelAuthBlocked.Load() {
		return ref
	}
	return a.destinationModelRef()
}

// compactModelResolvedForTest exposes the cached resolution for assertions.
func (a *Agent) compactModelResolvedForTest() (string, bool) {
	if cached, ok := a.compactModelDestination.Load().(*summaryDestination); ok && cached != nil {
		return cached.ref, true
	}
	return "", false
}

// compactModelServingNow reports whether the armed compact model is the
// currently-serving summary destination: armed AND already resolved through
// the task-707 cache. The tl1083 401 lane-switch may only fire on this shape
// — an unresolved arm already falls back to the conversation destination,
// whose auth failure has no alternative lane to switch to.
func (a *Agent) compactModelServingNow() bool {
	if strings.TrimSpace(a.compactModel) == "" || a.compactModelAuthBlocked.Load() {
		return false
	}
	cached, ok := a.compactModelDestination.Load().(*summaryDestination)
	return ok && cached != nil
}
