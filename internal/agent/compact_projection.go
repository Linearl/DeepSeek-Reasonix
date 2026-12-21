package agent

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

const (
	maxCompressAnchorBytes = 512
	maxCompressFocusBytes  = 2000
)

var errCompressStaleContext = errors.New("compress: conversation changed while compression was running; retry with the current context")

// errCompactionSessionReplaced names the tl2105 缺陷3 face inside the stale
// family: not an append racing the pass (the commit CAS's classic input) but
// the CONTROL-PLANE session-object swap — the 20261208 instance was the
// snapshot-conflict recovery ladder's adoptDiskSession (LoadSession+repair →
// SetSession) landing while a 13-request chunked pass was in flight. The
// pass's request-boundary liveness check wraps it with errCompressStaleContext
// so every downstream lane (summaryFailed block, latch non-arming, receipt
// text) keeps the stale-context semantics while the reason text stays honest
// about who moved.
var errCompactionSessionReplaced = errors.New("compress: live session lineage was replaced while compression was running")

// CompressContext implements the context-bound compress tool. It resolves the
// anchor against the current model-visible view and installs a projection only;
// the canonical transcript and checkpoint lineage remain untouched.
// explicitCompressFloorRatio is how full the context must be before a
// model-driven fold is allowed (task 60, point 2). A fold only pays for itself
// once re-reading the history costs more than the detail it discards, so the
// floor tracks the hard threshold instead of being a fixed size: at the default
// ratio this is half the compaction threshold.
const explicitCompressFloorRatio = 0.5

// minExplicitFoldInterval is the minimum gap between two model-driven folds.
// The hard-threshold path is deliberately not rate-limited: it exists to keep a
// session inside its window, so it must always be able to fire.
// var, not const: tests that exercise consecutive folds collapse the window.
var minExplicitFoldInterval = 10 * time.Minute

// foldCooldownInterval resolves the effective fold cooldown (task 318.2): the
// configured minutes when experimental_proactive_compact is on (live read),
// otherwise the hard-coded default — the off path is today's behavior.
func foldCooldownInterval() time.Duration {
	if minutes := config.ProactiveCompactCooldownLive(); minutes > 0 {
		return time.Duration(minutes) * time.Minute
	}
	return minExplicitFoldInterval
}

// visibleContextTokens is the compress tool's floor-gate read. tl1395: it
// prices the view on the SAME calibrated ruler the trigger line, the install
// gate and the SourceTokens report of this very flow speak
// (estimatedVisibleRequestTokens). The old charsOfMessages×tokPerChar census
// was blind to images: a screenshot-heavy session read "too short to fold" on
// the gate while its billed size sat far above the floor, so the fold the
// model asked for was refused and image pressure went back to waiting for the
// 400 rescue (the 压前反升 entry lane).
func (a *Agent) visibleContextTokens(snap explicitCompressionSnapshot) int {
	return a.estimatedVisibleRequestTokens(snap.visible)
}

func (a *Agent) CompressContext(ctx context.Context, req tool.CompressRequest) (tool.CompressResult, error) {
	direction := strings.TrimSpace(req.Direction)
	anchor := strings.TrimSpace(req.Anchor)
	focus := strings.TrimSpace(req.Focus)
	if direction != "before" && direction != "after" {
		return tool.CompressResult{}, fmt.Errorf("compress: direction must be before or after")
	}
	if anchor == "" {
		return tool.CompressResult{}, fmt.Errorf("compress: anchor must not be empty")
	}
	if len(anchor) > maxCompressAnchorBytes {
		return tool.CompressResult{}, fmt.Errorf("compress: anchor exceeds %d bytes", maxCompressAnchorBytes)
	}
	if len(focus) > maxCompressFocusBytes {
		return tool.CompressResult{}, fmt.Errorf("compress: focus exceeds %d bytes", maxCompressFocusBytes)
	}

	// A fold rewrites the prompt prefix, so it costs the cache for every later
	// turn: hold model-driven folds to one per interval (task 60, point 2).
	// Task 318.2: with the experiment on, the configured cooldown minutes
	// apply (live read, no restart); with it off — the default — the
	// hard-coded interval below governs exactly as before.
	if last := a.lastExplicitFoldAt.Load(); a.traceAsState && last != 0 {
		interval := foldCooldownInterval()
		if elapsed := time.Since(time.Unix(0, last)); elapsed < interval {
			wait := (interval - elapsed).Round(time.Second)
			return tool.CompressResult{
				Status: "rejected",
				Reason: fmt.Sprintf("a fold already ran %s ago; folding again within %s would keep invalidating the prompt cache, try again in about %s", elapsed.Round(time.Second), interval, wait),
			}, nil
		}
	}

	snap := a.snapshotExplicitCompression()

	// Guard: refuse a fold on a short context. Re-reading a short history is
	// cheaper than losing its detail, and this is the failure mode a model
	// reaching for the tool on its own will hit (task 60, point 2).
	if threshold := a.compactTrigger(); a.traceAsState && threshold > 0 {
		if used := a.visibleContextTokens(snap); used > 0 && used < int(float64(threshold)*explicitCompressFloorRatio) {
			return tool.CompressResult{
				Status: "rejected",
				Reason: fmt.Sprintf("context is about %d tokens, below the %d-token floor for folding; read the material directly instead of compressing", used, int(float64(threshold)*explicitCompressFloorRatio)),
			}, nil
		}
	}

	matches := make([]int, 0, 2)
	for i, msg := range snap.visible {
		if !compressAnchorCandidate(msg) {
			continue
		}
		if strings.Contains(UserMessageText(msg), anchor) {
			matches = append(matches, i)
		}
	}
	if len(matches) == 0 {
		return tool.CompressResult{}, fmt.Errorf("compress: anchor did not match any current user message; retry with an exact excerpt from a visible user turn")
	}
	if len(matches) > 1 {
		return tool.CompressResult{}, fmt.Errorf("compress: anchor matched %d user messages; retry with a longer unique excerpt", len(matches))
	}

	result, err := a.compressVisibleRange(ctx, snap, CompactionTriggerTool, direction, matches[0], anchorPreview(UserMessageText(snap.visible[matches[0]])), focus)
	if err == nil && result.Status != "rejected" {
		a.lastExplicitFoldAt.Store(time.Now().UnixNano())
	}
	return result, err
}

type explicitCompressionSnapshot struct {
	canonical         []provider.Message
	visible           []provider.Message
	transcriptVersion uint64
	coveredHash       string
	projectionVersion uint64
	generation        uint64
	promptCacheKey    string
	// summaryHash carries the installed projection's summary digest so a
	// tl1378 curate install can preserve it — curation replaces tool results
	// and must not read as a new summary generation downstream.
	summaryHash string
}

func (a *Agent) snapshotExplicitCompression() explicitCompressionSnapshot {
	canonical, version := a.sess.conversation.snapshotMessagesVersion()
	cacheKey := a.currentPromptCacheKey()
	a.sess.compactionMu.Lock()
	state := a.sess.compactionState
	a.sess.compactionMu.Unlock()
	visible := canonical
	// tl2128 part 2: the view follows the projection body whenever its
	// geometry is self-consistent — the valid state keeps the projected view,
	// and a stale-but-aligned body (0 < CoveredCount ≤ len(canonical), the
	// chain-hash-mismatch family) anchors the tool's view on the same
	// bookmark splice the model sees (回退态 visible 的 abcd 原文不进 fold).
	// Overflow/foreign shapes prove the geometry broken and keep the
	// canonical fallback.
	if n := state.Projection.CoveredCount; n > 0 && n <= len(canonical) {
		if projected := modelVisibleFromProjection(state.Projection, canonical); len(projected) > 0 {
			visible = projected
		}
	}
	return explicitCompressionSnapshot{
		canonical:         canonical,
		visible:           compressionVisibleMessages(visible),
		transcriptVersion: version,
		coveredHash:       coveredPrefixHash(canonical, len(canonical)),
		projectionVersion: state.Projection.ProjectionVersion,
		generation:        state.Generation,
		promptCacheKey:    cacheKey,
		summaryHash:       state.Projection.SummaryHash,
	}
}

func compressionVisibleMessages(msgs []provider.Message) []provider.Message {
	out := make([]provider.Message, 0, len(msgs)+1)
	for _, msg := range msgs {
		if !msg.LocalOnly {
			summary, user, split := splitLegacyCoalescedSummary(msg)
			if split {
				out = append(out, summary, user)
			} else {
				out = append(out, msg)
			}
		}
	}
	return out
}

// Older schema-v1 sidecars may have persisted a strict-role merge of the
// summary and its following user turn. Split that legacy shape for range
// planning; new sidecars keep the logical messages separate and coalesce only
// on the provider request copy.
func splitLegacyCoalescedSummary(msg provider.Message) (provider.Message, provider.Message, bool) {
	if !isCompactionSummary(msg) {
		return provider.Message{}, provider.Message{}, false
	}
	separator := summaryTagClose + "\n\n"
	i := strings.Index(msg.Content, separator)
	if i < 0 || i+len(separator) >= len(msg.Content) {
		return provider.Message{}, provider.Message{}, false
	}
	summary := msg
	summary.Origin = provider.MessageOriginHost
	summary.Content = msg.Content[:i+len(summaryTagClose)]
	summary.RawContent = ""
	summary.Images = nil
	summary.ToolCalls = nil
	summary.ResponsesItems = nil
	summary.ServerSearch = nil
	summary.CreatedAt = 0
	user := msg
	// The legacy coalesced record did not retain the following turn's
	// provenance. Empty keeps old-session fallback available instead of
	// asserting that an old host continuation was user-authored.
	user.Origin = ""
	user.Content = msg.Content[i+len(separator):]
	user.RawContent = ""
	return summary, user, true
}

func compressAnchorCandidate(msg provider.Message) bool {
	if msg.Role != provider.RoleUser || msg.LocalOnly || isCompactionSummary(msg) {
		return false
	}
	return IsUserAuthoredTurnMessage(msg)
}

func anchorPreview(text string) string {
	return truncatePreview(previewProse(text))
}

type visibleCompressionPlan struct {
	result    tool.CompressResult
	foldMask  []bool
	dropMask  []bool
	fold      []provider.Message
	firstFold int
}

type preparedVisibleCompression struct {
	fold         []provider.Message
	instructions string
	inputMode    string
}

func (a *Agent) compressVisibleRange(
	ctx context.Context,
	snap explicitCompressionSnapshot,
	trigger string,
	direction string,
	anchorIndex int,
	preview string,
	instructions string,
) (tool.CompressResult, error) {
	a.sess.compactionRunMu.Lock()
	defer a.sess.compactionRunMu.Unlock()
	if !a.explicitCompressionSnapshotCurrent(snap) {
		return tool.CompressResult{}, errCompressStaleContext
	}
	plan, ok := a.planVisibleCompression(snap, direction, anchorIndex, preview)
	if !ok {
		return plan.result, nil
	}
	result := plan.result
	inputMode := SummaryInputNonPrefix
	if direction == "before" && foldMatchesVisiblePrefix(snap.visible, plan.fold) {
		inputMode = SummaryInputCachePrefix
	}

	// 任务 1021: pass counter rides the Started event (see compactToProjectionLocked).
	pass := a.sess.compactionSessionPass.Add(1)
	a.svc.sink.Emit(event.Event{Kind: event.CompactionStarted, Compaction: event.Compaction{Trigger: trigger, Pass: int(pass)}})
	// 任务 556: meter the pass from Started to every exit (defer covers Done,
	// aborts, panics) so live readout events never outlive the pending card.
	// tl1657: the meter carries the pass so Progress emissions and the
	// CompactionLiveState query face match the card the frontend opened.
	a.compactionLiveBegin(trigger, int(pass))
	defer a.compactionLiveStop()
	prepared, reason, err := a.prepareVisibleCompression(ctx, trigger, plan.fold, instructions, inputMode)
	if err != nil {
		a.emitCompactionAborted(trigger)
		return tool.CompressResult{}, err
	}
	if reason != "" {
		a.emitCompactionAborted(trigger)
		result.Reason = reason
		return result, nil
	}

	res, err := a.foldToSummaryMode(ctx, prepared.fold, prepared.instructions, prepared.inputMode, nil)
	summary := res.Text
	tele := compactionTelemetryFromSummary(trigger, a.CacheState(), result.SourceTokens, res)
	if err != nil {
		// 任务 867: the spent summary request becomes a visible failed outcome
		// instead of the silent abort.
		a.emitCompactionFailed(trigger, err)
		return tool.CompressResult{}, err
	}
	summary, err = a.interceptCompactionComplete(ctx, summary)
	if err != nil {
		tele.Error = err.Error()
		a.emitCompactionTelemetry(tele)
		a.emitCompactionFailed(trigger, err)
		return tool.CompressResult{}, err
	}

	// 任务 1025 ③: collapse the retained carrier chain into one fresh snapshot so
	// a stale full snapshot's memory block does not ride alongside the delta
	// that superseded it.
	// tl2152: the builder returns the digest message it embedded; the commit
	// below carries the SAME object for the canonical tail append (the
	// explicit tool always covers the whole canonical — covered=len(canonical)
	// — so the coverage metadata rides that count). The tl1691 zero-summary
	// POINTER lane is exempt — a pointer fold is not a summary.
	projection, summaryMsg := buildVisibleCompressionProjection(snap.visible, plan, summary, len(snap.canonical))
	projection = collapseSessionContextChain(projection, snap.visible)
	var canonicalSummary *provider.Message
	if res.Mode != CompactionModePointer {
		canonicalSummary = &summaryMsg
	}
	projection, pinnedCheckpoint, err := rebasePinnedContextProjection(projection, snap.canonical, len(snap.canonical))
	if err != nil {
		a.emitCompactionAborted(trigger)
		return tool.CompressResult{}, err
	}
	projectionTokens := a.estimatedVisibleRequestTokens(projection)
	tele.ProjectionTokens = projectionTokens
	result.Messages = len(plan.fold)
	result.ProjectionTokens = projectionTokens
	result.Mode = res.Mode
	if projectionTokens >= result.SourceTokens {
		if pinnedCheckpoint {
			result.Reason = "pinned-context-too-large: checkpoint prevents compaction from reducing context"
			a.emitCompactionTelemetry(tele)
			a.emitCompactionAborted(trigger)
			return result, nil
		}
		result.Reason = "compressed context would not be smaller"
		a.emitCompactionTelemetry(tele)
		a.emitCompactionAborted(trigger)
		return result, nil
	}

	inputHash := providerVisibleFingerprint(modelInputMessages(snap.visible))
	outputHash := providerVisibleFingerprint(projection)
	state, err := a.commitSummaryProjection(summaryProjectionCommit{
		canonical: snap.canonical, fold: prepared.fold, projected: projection, result: res,
		transcriptVersion: snap.transcriptVersion, projectionVersion: snap.projectionVersion, generation: snap.generation,
		activeTurn: a.activeTurnCreatedAt.Load(), trigger: trigger, summary: summary,
		inputHash: inputHash, outputHash: outputHash, sourceTokens: result.SourceTokens, projectionTokens: projectionTokens,
		covered:          len(snap.canonical),
		canonicalSummary: canonicalSummary,
	})
	if err != nil {
		tele.Error = err.Error()
		a.emitCompactionTelemetry(tele)
		a.emitCompactionFailed(trigger, err)
		return tool.CompressResult{}, err
	}
	a.emitCompactionTelemetry(tele)
	// The transcript was rewritten, so repeating a pre-compaction tool result is
	// no longer a duplicate (#39 / upstream #10023).
	a.turn.loop.clearResultFingerprints()
	a.emitCompactionSucceeded(trigger, len(plan.fold), summary, state.LastReceipt.Archive, tele)
	// Task 317: the explicit compress tool is the manual "second compaction"
	// a user reaches for after a network error — its zero-hit round must
	// attribute its miss exactly like the automatic fold does.
	a.logCompactionMissAttribution(trigger, tele, result.SourceTokens)
	result.Status = "ok"
	result.Reason = ""
	return result, nil
}

func foldMatchesVisiblePrefix(visible, fold []provider.Message) bool {
	head := 0
	if len(visible) > 0 && visible[0].Role == provider.RoleSystem {
		head = 1
	}
	if len(fold) == 0 || head+len(fold) > len(visible) {
		return false
	}
	return providerVisibleFingerprint(modelInputMessages(fold)) ==
		providerVisibleFingerprint(modelInputMessages(visible[head:head+len(fold)]))
}

// explicitCompressionSnapshotCurrent reports whether the live conversation,
// projection lineage, and cache lineage still match the snapshot the explicit
// compress tool captured.
//
// tl2126: a system-only rewrite (memory/instruction refresh landing mid-pass,
// outside the tl1669 await funnel) is no longer a stale verdict — the same
// shared system-refresh lane semantics the projection validator uses
// (prefixMatchesIgnoringLeadingSystems). Content equality is the verdict
// input; the transcript version retired from the check (it cannot tell a
// system rewrite from a conversation edit, and a same-version tamper is still
// caught by the hash gate). Conversation-role edits, appends, and truncations
// all still fail closed.
func (a *Agent) explicitCompressionSnapshotCurrent(snap explicitCompressionSnapshot) bool {
	current, _ := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	projectionVersion := a.sess.compactionState.Projection.ProjectionVersion
	generation := a.sess.compactionState.Generation
	a.sess.compactionMu.Unlock()
	if len(current) != len(snap.canonical) ||
		projectionVersion != snap.projectionVersion || generation != snap.generation ||
		a.currentPromptCacheKey() != snap.promptCacheKey {
		return false
	}
	if coveredPrefixHash(current, len(current)) == snap.coveredHash {
		return true
	}
	return prefixMatchesIgnoringLeadingSystems(snap.canonical, current, len(current), snap.coveredHash)
}

func (a *Agent) planVisibleCompression(snap explicitCompressionSnapshot, direction string, anchorIndex int, preview string) (visibleCompressionPlan, bool) {
	sourceTokens := a.estimatedVisibleRequestTokens(snap.visible)
	plan := visibleCompressionPlan{result: tool.CompressResult{
		Status:           "noop",
		Direction:        direction,
		Anchor:           preview,
		SourceTokens:     sourceTokens,
		ProjectionTokens: sourceTokens,
	}}
	if anchorIndex < 0 || anchorIndex >= len(snap.visible) {
		plan.result.Reason = "anchor is no longer present in the model context"
		return plan, false
	}
	head := 0
	if len(snap.visible) > 0 && snap.visible[0].Role == provider.RoleSystem {
		head = 1
	}
	completedEnd := len(snap.visible)
	if active := a.activeTurnStart(snap.visible); active >= 0 {
		completedEnd = active
	}
	start, end := head, anchorIndex
	if direction == "after" {
		start, end = anchorIndex, completedEnd
	}
	if start < head {
		start = head
	}
	if end > completedEnd {
		end = completedEnd
	}
	if start >= end {
		plan.result.Reason = "selected range is empty"
		return plan, false
	}

	plan.foldMask = make([]bool, len(snap.visible))
	plan.dropMask = make([]bool, len(snap.visible))
	plan.firstFold = len(snap.visible)
	// Task 969: a section-delta snapshot only supersedes the sections it
	// carries, so compaction must retain the carrier of every section rather
	// than only the newest envelope.
	carriers := make(map[int]bool)
	for _, idx := range sessionContextCarrierIndexes(snap.visible) {
		carriers[idx] = true
	}
	for i, msg := range snap.visible {
		selected := i >= start && i < end
		mergeSummary := i < completedEnd && isCompactionSummary(msg)
		if isSessionContextMessage(msg) {
			// Context never enters the summarizer. Once an older snapshot falls
			// inside the explicitly compressed range, remove it from the
			// projection; the section carriers remain byte-identical.
			plan.dropMask[i] = selected && !carriers[i]
			continue
		}
		if msg.Role == provider.RoleSystem || i < head || (!selected && !mergeSummary) {
			continue
		}
		plan.foldMask[i] = true
		plan.fold = append(plan.fold, msg)
		if i < plan.firstFold {
			plan.firstFold = i
		}
	}
	if len(plan.fold) == 0 {
		plan.result.Reason = "selected range has no model-visible messages"
		return plan, false
	}
	return plan, true
}

func (a *Agent) prepareVisibleCompression(ctx context.Context, trigger string, fold []provider.Message, instructions, inputMode string) (preparedVisibleCompression, string, error) {
	// tl1875 fold 前剥离随特性退役（tl1904 方案B彻底删，20261201 用户拍板）。
	if a.svc.hooks != nil {
		if hookInstructions := a.svc.hooks.PreCompact(ctx, trigger); hookInstructions != "" {
			if instructions != "" {
				instructions += "\n"
			}
			instructions += hookInstructions
		}
	}
	filteredFold, removedPinned := withoutPinnedContextRevisions(fold)
	if len(filteredFold) == 0 {
		return preparedVisibleCompression{}, "selected range contains no summarizable messages", nil
	}
	if removedPinned {
		inputMode = SummaryInputNonPrefix
	}
	originalHash := providerVisibleFingerprint(modelInputMessages(filteredFold))
	preparedFold, preparedInstructions, err := a.interceptCompactionPrepare(ctx, filteredFold, instructions)
	if err != nil {
		return preparedVisibleCompression{}, "", err
	}
	preparedFold = modelInputMessages(preparedFold)
	if len(preparedFold) == 0 {
		return preparedVisibleCompression{}, "compaction hook removed the selected range", nil
	}
	if !removedPinned && providerVisibleFingerprint(modelInputMessages(preparedFold)) != originalHash {
		inputMode = SummaryInputExtensionRewritten
	}
	return preparedVisibleCompression{fold: preparedFold, instructions: preparedInstructions, inputMode: inputMode}, "", nil
}

// visibleCompressionSummaryKind labels the fresh digest by the SAME structural
// rule the kind-less judge uses (one logic source, a label can never disagree
// with the judge): a fold region starting at the system prefix covers the
// whole older history (full); a mid-view region leaves uncovered raw in front
// (range — the explicit compress tool's direction=after shape).
func visibleCompressionSummaryKind(visible []provider.Message, plan visibleCompressionPlan) string {
	kind := SummaryKindFull
	if plan.firstFold > headSystemPrefixLen(visible) {
		kind = SummaryKindRange
	}
	return kind
}

// buildVisibleCompressionProjection freezes the explicit-tool projection body
// and returns the digest message it embedded, so the caller can hand the SAME
// object to the commit tail's canonical append (tl2152: one construction, two
// destinations — body copy and canonical copy byte-identical). covered >= 0
// stamps the canonical coverage metadata line; pass -1 to keep the legacy
// wrapper shape (tests, sidecar-only shapes).
func buildVisibleCompressionProjection(visible []provider.Message, plan visibleCompressionPlan, summary string, covered int) ([]provider.Message, provider.Message) {
	summaryMsg := formatSummaryMessageCovered(visibleCompressionSummaryKind(visible, plan), summary, covered)
	projection := make([]provider.Message, 0, len(visible)-len(plan.fold)+1)
	for i, msg := range visible {
		if i == plan.firstFold {
			projection = append(projection, summaryMsg)
		}
		if !plan.foldMask[i] && (len(plan.dropMask) <= i || !plan.dropMask[i]) {
			projection = append(projection, msg)
		}
	}
	return projectionMessagesPreservingPinnedContext(projection), summaryMsg
}

func compactionTelemetryFromSummary(trigger, cacheState string, sourceTokens int, res foldSummary) CompactionTelemetry {
	tele := CompactionTelemetry{
		Trigger: trigger, CacheState: cacheState, Mode: res.Mode,
		SourceTokens:      sourceTokens,
		ProviderRequestID: res.RequestID,
		FoldTokens:        res.FoldTokens,
		Spans:             res.Spans,
		SummaryInputMode:  res.InputMode,
	}
	if tele.Spans <= 0 {
		tele.Spans = 1
	}
	usage := res.Usage
	if usage == nil {
		return tele
	}
	tele.InputTokens = usage.PromptTokens
	tele.OutputTokens = usage.CompletionTokens
	tele.CacheHitTokens = usage.CacheHitTokens
	tele.CacheMissTokens = usage.CacheMissTokens
	tele.CacheWriteTokens = usage.CacheWriteTokens
	tele.RequestCount = usage.RequestCount
	if tele.RequestCount <= 0 {
		tele.RequestCount = 1
	}
	return tele
}

// foldSummaryWithChunkedFallback retries summary size failures through the
// resilient fragment/tree-reduce path used for over-length sessions.
func (a *Agent) foldSummaryWithChunkedFallback(ctx context.Context, trigger string, fold []provider.Message, instructions string, sourceTokens int, inputMode string, fullSend []provider.Message) (foldSummary, CompactionTelemetry, error) {
	res, tele, err := a.foldSummaryWithTelemetry(ctx, trigger, fold, instructions, sourceTokens, inputMode, fullSend)
	if err == nil || !chunkedFallbackApplies(err, inputMode) {
		return res, tele, err
	}
	// tl1675: this fallback decision was a silent channel. When the chunked
	// path recovered, the single request's failure reason reached no log and
	// no event — the pass finished green and nothing explained why it went
	// through fragments (the 20261117 20:34 "0.4s 进分块" review). The pass-1
	// failure is now recorded here and surfaced on the UI; when the chunked
	// path ALSO fails, summarizeFold's terminal "summary request failed" line
	// still carries the whole trail, and this line is its first entry.
	slog.Warn("agent: summary single request failed — falling back to the chunked fragment path",
		"trigger", trigger, "session", a.sessionLogRef(),
		"model_ref", a.summaryDestinationRef(),
		"source_tokens", sourceTokens, "fold_tokens", tele.FoldTokens,
		"summary_input_mode", inputMode,
		"reason", compactionFailureReason(err), "err", err)
	a.notifyChunkedDegradation(trigger, compactionFailureReason(err), sourceTokens, tele.FoldTokens)
	// 任务 556: stream the fragment progress (and the live token readout) to
	// the frontend. The #9082 wiring was lost when the chunked path moved to
	// session_extract.go — the callback went back to nil and the live card
	// regressed to a bare "compacting…". Feed the pass meter instead of
	// emitting directly: fold transitions emit on every change (bounded by
	// maxChunkedSummaryCalls), chunk deltas go through the 1s throttle gate.
	chunked, chunkedErr := a.chunkedFoldSummary(ctx, fold, instructions, func(done, total int) {
		a.compactionLiveFoldProgress(done, total)
	})
	chunked.Usage = mergeSamplingUsage(res.Usage, chunked.Usage)
	chunked.Spans += res.Spans
	if chunked.FoldTokens <= 0 {
		chunked.FoldTokens = res.FoldTokens
	}
	if chunked.RequestID == "" {
		chunked.RequestID = res.RequestID
	}
	if chunkedErr != nil {
		tele = compactionTelemetryFromSummary(trigger, a.CacheState(), sourceTokens, chunked)
		tele.Error = fmt.Sprintf("%v (chunked fallback: %v)", err, chunkedErr)
		return chunked, tele, chunkedErr
	}
	return chunked, compactionTelemetryFromSummary(trigger, a.CacheState(), sourceTokens, chunked), nil
}

// chunkedFallbackApplies reports a size failure the fragment path can fix. A
// provider overflow qualifies only once the transcript form has failed too;
// before that a re-planned replay is one request instead of many.
func chunkedFallbackApplies(err error, inputMode string) bool {
	if provider.AsContextLimitError(err) != nil {
		return inputMode == SummaryInputSlim
	}
	return summarySizeFailure(err)
}

// foldSummarySegmented is the tl1587 segment-only leg: it skips the
// single-request rung entirely and runs the fragment/tree-reduce path with the
// same live-progress wiring the size-failure fallback uses. Callers are the
// failure escalation (one failed single request) and the cross-pass latch.
func (a *Agent) foldSummarySegmented(ctx context.Context, trigger string, fold []provider.Message, instructions string, sourceTokens int, inputMode string) (foldSummary, CompactionTelemetry, error) {
	chunked, chunkedErr := a.chunkedFoldSummary(ctx, fold, instructions, func(done, total int) {
		a.compactionLiveFoldProgress(done, total)
	})
	tele := compactionTelemetryFromSummary(trigger, a.CacheState(), sourceTokens, chunked)
	if chunkedErr != nil {
		tele.Error = chunkedErr.Error()
		return chunked, tele, chunkedErr
	}
	return chunked, tele, nil
}

// summarySegmentEscalatable reports whether a failed single summary request is
// the shape a segmented (smaller-request) input can still land: empty provider
// responses and transport/unknown failures — the 包92 three-shape family's ②③
// minus every family that already owns a dedicated path. A provider overflow
// belongs to the replan→slim ladder (one re-planned request instead of many
// fragments), size failures to the existing chunked fallback, rate limits and
// dead keys to their wait / lane-switch paths.
func summarySegmentEscalatable(err error) bool {
	if err == nil {
		return false
	}
	// tl2105 缺陷3: a swapped session lineage says nothing about the single
	// rung's viability on the NEXT (new-lineage) pass — escalating into the
	// fragment path would only re-burn fragments against the same doomed
	// object. Same exclusion the commit CAS's own error already gets.
	if errors.Is(err, errCompressStaleContext) {
		return false
	}
	if provider.AsContextLimitError(err) != nil || summarySizeFailure(err) {
		return false
	}
	return !summaryRateLimited(err) && !summaryAuthExpired(err)
}

// segmentLatchArmable reports whether a failed compaction pass may arm the
// tl1587 cross-pass segment latch. The latch's premise is "the single summary
// REQUEST failed in a shape smaller requests can fix" — a size failure (the
// chunked fallback's own class) or a segment-escalatable empty/transport
// failure. Everything else says nothing about the single rung's viability on
// the NEXT pass, whose fold differs: a stale-context race discarded a pass
// whose request already landed, a cancellation is the user's own action, a
// checkpoint rejection is a planning verdict, a model rejection and rate
// limits and dead keys have their own lanes. Arming on those chunked every
// later pass for free — the 20261117 20:34 incident: a 18:30 stale-context
// failure armed the latch, and the 20:34 pressure pass chunked a 111K fold on
// a ~1.2M window at 65% cache miss without ever attempting the single request.
func segmentLatchArmable(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errCompressStaleContext) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, errCheckpointRejected) || summaryModelRejected(err) {
		return false
	}
	return summarySizeFailure(err) || summarySegmentEscalatable(err)
}

// summaryTransientMaxAttempts bounds Task 303's automatic retry for transient
// provider stream failures (the mimo-api INTERNAL_ERROR mid-stream sample).
// Size/limit failures are excluded — those belong to the chunked fallback.
const summaryTransientMaxAttempts = 2

// 任务912 P0-a: the slow backoff ladder for a compaction whose failure is the
// provider's, not the request's. Task 303's transient lane waits 1–3 seconds
// and only for stream hiccups; the incident (desktop.log.8, 2026-10-15
// 14:51–14:55) showed the three shapes it never retried — `context canceled`
// from an inner scope, an expired key's 401, and a rate limit — each failing
// the pass on its FIRST attempt (`attempts=1 transient=false`). A compaction
// is worth waiting for: its input is already paid for and re-planning it is
// the expensive part. The schedule is a var so tests can shrink it; production
// waits 30s → 2m → 5m, three times, then parks on the task-867 failure card.
var summaryBackoffSteps = defaultSummaryBackoffSteps()

// defaultSummaryBackoffSteps returns the production schedule (a fresh slice,
// so a test that mutates the package var cannot corrupt the pinned values).
// 30s covers a short gateway hiccup, 2m a rolling TPM window, 5m a plan-window
// rollover.
func defaultSummaryBackoffSteps() []time.Duration {
	return []time.Duration{30 * time.Second, 2 * time.Minute, 5 * time.Minute}
}

// Task 330: a 429 is not a stream hiccup - the 10M TPM window needs roughly
// a minute, so the generic short backoff (303) would just re-trip the limit.
// Rate-limited summaries get their own lane: wait out the provider's
// Retry-After when it states one, otherwise wait a default minute, then
// resume the same request once. The wait is not a blind retry: the request
// is identical, only the window has to roll over.
var summaryRateLimitWaitDefault = 60 * time.Second

// summaryRateLimitWaitDefaultCap bounds a provider-supplied Retry-After so a
// hostile or buggy value cannot park the compaction goroutine for hours.
const summaryRateLimitWaitCap = 300 * time.Second

// summaryRateLimited reports the rate-limit shape: a stated 429 status or a
// rate-limit message. It is deliberately separate from
// summaryTransientRetryable (task 330): 429 waits, it does not fast-retry.
func summaryRateLimited(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	// 任务912 P0-b: the shared open markers (provider.RateLimitText) cover the
	// underscore/连字符 forms the old `Contains(low, "rate limit")` missed.
	// tl1716: the bare "429" probe matches a STANDALONE status number only —
	// a substring hit inside a larger number once classified a context-overflow
	// 400 ("requested 42953 tokens ...") as a rate limit and parked the summary
	// lane on a 60s wait instead of the overflow ladder (field case: the tool
	// description grew past the 42565→42953 substring window and the
	// EffectSummaryOverflow test burned its whole 120s deadline on two waits).
	if provider.RateLimitText(low) || containsStatusNumber(low, "429") {
		return true
	}
	return httpStatusOf(err.Error()) == 429
}

// containsStatusNumber reports whether needle appears in text as a
// standalone number: at least one hit whose preceding and following
// characters are not ASCII digits ("HTTP 429" and "\"code\":429" hit;
// "requested 42953 tokens" does not).
func containsStatusNumber(text, needle string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], needle)
		if j < 0 {
			return false
		}
		start := i + j
		end := start + len(needle)
		before := byte(' ')
		if start > 0 {
			before = text[start-1]
		}
		after := byte(' ')
		if end < len(text) {
			after = text[end]
		}
		if !isASCIIDigit(before) && !isASCIIDigit(after) {
			return true
		}
		i = start + 1
	}
}

func isASCIIDigit(c byte) bool { return c >= '0' && c <= '9' }

// summaryRateLimitWait returns how long to wait before resuming: the
// provider's Retry-After when the error text carries one (numeric seconds -
// the form our providers emit), otherwise the default minute, both capped.
func summaryRateLimitWait(err error) time.Duration {
	low := strings.ToLower(err.Error())
	for _, marker := range []string{"retry-after:", "retry after:", "retry-after ", "retry after "} {
		if i := strings.Index(low, marker); i >= 0 {
			rest := strings.TrimSpace(low[i+len(marker):])
			n := 0
			for _, c := range rest {
				if c < '0' || c > '9' {
					break
				}
				n = n*10 + int(c-'0')
			}
			if n > 0 {
				return min(time.Duration(n)*time.Second, summaryRateLimitWaitCap)
			}
		}
	}
	return summaryRateLimitWaitDefault
}

// summaryModelRejected reports the status-400 shape: the upstream answer when
// the request's model (or another request-side fact) is refused — the 切模型
// incident's "status 400: {\"model\":…}" echo carried no reason at all. The
// typed APIError is preferred; free-text status extraction keeps the task-243
// A4 shape discipline for providers that flatten the error. Distinct from
// summaryTransientRetryable: a 400 never heals by waiting, only by changing
// what the request is — the 任务635 lane retries it on the current model.
func summaryModelRejected(err error) bool {
	if err == nil {
		return false
	}
	var api *provider.APIError
	// tl1675: the nil guard is load-bearing, not cosmetic — a wrapped
	// *ContextLimitError whose embedded *APIError is nil Unwraps to a typed-nil
	// pointer, errors.As matches it, and the field read below used to crash
	// the classification chain (the pass1 failure path this piece hardens).
	if errors.As(err, &api) && api != nil {
		return api.Status == 400
	}
	return httpStatusOf(err.Error()) == 400
}

// summaryTransientRetryable reports whether a summary request failed in a way
// that a short backoff can fix: the provider broke the stream or the transport
// mid-response, not a semantic rejection of the input.
func summaryTransientRetryable(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	for _, marker := range []string{
		"stream error", "internal_error", "read stream", "connection reset",
		"broken pipe", "unexpected eof", "server disconnected",
		"429", "502", "503", "504", "deadline exceeded",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	// 任务912 P0-b: the marker table above only knew the status token "429", so
	// a gateway that names the limit in words ("Request rate limited", no
	// status) classified transient=false and the summary gave up after its one
	// dedicated wait. Same open markers the provider's recovery classifier
	// reads — the two judgments must not disagree.
	return provider.RateLimitText(msg)
}

// summaryResilientRetryable reports whether a failed summary request deserves
// the 任务912 backoff ladder (summaryBackoffSteps) instead of an immediate
// park: the shapes whose cause is the provider or its credentials, never the
// request's input — a cancel from an inner scope, an expired key, a rate
// limit. Distinct from summaryTransientRetryable (task 303): those are
// millisecond stream hiccups that deserve a fast retry; these need a WINDOW.
func summaryResilientRetryable(err error) bool {
	if err == nil {
		return false
	}
	return summaryRateLimited(err) || summaryAuthExpired(err) || summaryUpstreamCanceled(err)
}

// summaryAuthExpired reports the key-rejection shape. Task 912 P1-d fires the
// global alert from the same recognition surface; the retry here exists
// because a gateway can answer 401 transiently under load (provider/retry.go's
// maxAuthRetries rationale) and because a user who fixes the key mid-wait is
// unblocked by the next attempt instead of a fresh manual compact.
func summaryAuthExpired(err error) bool {
	if err == nil {
		return false
	}
	var auth *provider.AuthError
	// tl1675: same typed-nil guard as summaryModelRejected — a wrapper whose
	// embedded *AuthError is nil Unwraps to a typed-nil pointer here.
	if errors.As(err, &auth) && auth != nil {
		return auth.Status == 401
	}
	if httpStatusOf(err.Error()) == 401 {
		return true
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "unauthorized") || strings.Contains(low, "invalid api key")
}

// summaryUpstreamCanceled reports a cancel that did NOT come from this
// request's own context — summarizeFold checks ctx before consulting this, so
// a live ctx with a canceled error means an upstream gateway or an inner scope
// dropped the stream, which heals on a fresh request.
func summaryUpstreamCanceled(err error) bool {
	if err == nil {
		return false
	}
	low := strings.ToLower(err.Error())
	return strings.Contains(low, "canceled") || strings.Contains(low, "cancelled")
}

// promptCacheTTLEstimate is the observation-only TTL assumption for cache-miss
// attribution (task 317): providers do not publish their prompt-cache window;
// the industry range is 5–10 minutes, so the lower bound is used. Nothing
// gates on this value — it only labels a log line.
const promptCacheTTLEstimate = 5 * time.Minute

// compactionMissAttribution names why a compaction round measured zero cache
// hit (task 317, cache-查证 §④ candidates; tl1640 adds the no-error TTL
// branch from the 20261116 全miss 根因报告's O1). Pure for testing:
//   - zero_usage_no_request: the summary request never carried usage — the
//     server never reported (or never wrote) a cache surface;
//   - prefix_ttl_expired: no recent error, but the last CONVERSATION request
//     is older than the TTL estimate, so the server-side prefix has likely
//     been evicted by TTL (the tl1638 13:04 case: 30.3min of silence read as
//     "prefix_or_model_shape" and looked unreasonable). EST, not fact: the
//     threshold is promptCacheTTLEstimate — the industry lower bound, not a
//     measured provider window — so this label means "TTL eviction is the
//     leading INFERENCE", never a verified cause;
//   - error_gap_over_ttl: the last provider error is older than the TTL
//     estimate, so the server-side prefix has likely been evicted (candidate B);
//   - error_gap_within_ttl: a recent error sits inside the window — the miss
//     more likely comes from a never-written prefix (zero-usage error round,
//     candidate A) than from TTL;
//   - prefix_or_model_shape: no recent error AND either no conversation
//     request stamp (fresh/resumed session — gap unknown, must not claim TTL)
//     or a stamp inside the window.
func compactionMissAttribution(tele CompactionTelemetry, errorGap time.Duration, hadError bool, turnGap time.Duration, haveTurn bool) string {
	if tele.InputTokens == 0 && tele.RequestCount == 0 {
		return "zero_usage_no_request"
	}
	if !hadError {
		// tl1640 O1: the error-TTL branch was only reachable with a provider
		// error, so a quiet-but-stale session fell through to the shape family
		// — the observation blind spot behind the 20261116 misread. haveTurn
		// keeps the inference honest: without a stamp the gap is UNKNOWN and
		// the label must stay with the old family.
		if haveTurn && turnGap >= promptCacheTTLEstimate {
			return "prefix_ttl_expired"
		}
		return "prefix_or_model_shape"
	}
	if errorGap >= promptCacheTTLEstimate {
		return "error_gap_over_ttl"
	}
	return "error_gap_within_ttl"
}

// lastConversationTurnGap reports how long ago the last conversation-lane
// request completed (tl1640, the stamp Commit 1 places at ChunkUsage). have
// is false when no conversation request has completed yet — fresh or resumed
// session — which reads as UNKNOWN, never as zero.
func (a *Agent) lastConversationTurnGap() (gap time.Duration, have bool) {
	last := a.sess.lastConversationRequestAt.Load()
	if last <= 0 {
		return 0, false
	}
	return time.Since(time.UnixMilli(last)), true
}

// lastTurnGapMinutes renders the same gap as the shared log field value: minutes
// since the last conversation request, -1 when unknown. The "compaction done"
// lines and the miss-attribution line carry it identically (tl1640 O2).
func (a *Agent) lastTurnGapMinutes() float64 {
	gap, have := a.lastConversationTurnGap()
	if !have {
		return -1
	}
	return gap.Minutes()
}

// logCompactionMissAttribution emits the miss-attribution line for a
// successful compaction round that measured zero cache hit (task 317, cache
// 保全 面 b). Both compaction entry points call it — the explicit compress
// tool and the automatic projection fold — so a manual "second compaction"
// after an outage ships the same evidence as an auto fold. Observation only:
// no behavior decision reads this line.
func (a *Agent) logCompactionMissAttribution(trigger string, tele CompactionTelemetry, sourceTokens int) {
	if tele.CacheHitTokens != 0 || sourceTokens <= 0 {
		return
	}
	lastErr := a.sess.lastProviderErrorAt.Load()
	hadError := lastErr > 0
	var gap time.Duration
	gapMs := int64(-1)
	if hadError {
		gap = time.Since(time.UnixMilli(lastErr))
		gapMs = gap.Milliseconds()
	}
	// tl1640: the no-error TTL branch reads the conversation stamp — derive
	// the log field from the SAME single read the label used, so the line
	// never contradicts itself.
	turnGap, haveTurn := a.lastConversationTurnGap()
	turnGapMin := -1.0
	if haveTurn {
		turnGapMin = turnGap.Minutes()
	}
	slog.Warn("agent: compaction cache miss attribution",
		"trigger", trigger,
		"attribution", compactionMissAttribution(tele, gap, hadError, turnGap, haveTurn),
		"error_gap_ms", gapMs,
		"last_turn_gap_min", turnGapMin,
		"model_ref", a.destinationModelRef(),
		"input_tokens", tele.InputTokens,
		"cache_miss_tokens", tele.CacheMissTokens,
		"source_tokens", sourceTokens)
}

// summarizeFold runs the summary request, retrying transient stream failures
// with backoff (Task 303). Every attempt and the final outcome carry their
// reason in slog, so a "summary failed" report always ships its retry trail
// plus the cache readout that explains a slow full-prefill round.
func (a *Agent) summarizeFold(ctx context.Context, trigger string, fold []provider.Message, instructions string, sourceTokens int, inputMode string, req foldRequest) (foldSummary, CompactionTelemetry, error) {
	var res foldSummary
	var tele CompactionTelemetry
	var err error
	rateWaits := 0
	// 任务912 P0-a: how many slow backoff steps (summaryBackoffSteps) this pass
	// already spent. Bounded across error classes, so a class-hopping failure
	// chain (401 → 429 → canceled) cannot multiply its retries.
	backoffStep := 0
	// 任务635 P0: the summary request destination resolves live per attempt
	// (runSummaryRequest → providerForRequest), so a model switch landing while
	// a summary is in flight changes what the next attempt reaches. The 切模型
	// 上下文窗口异常 incident (根因诊断 20261008) deadlocked because a
	// status-400 aimed at the projection-era model left the input hash parked
	// with no alternative exit. modelRefRetried bounds that escape hatch to one
	// retry, mirroring the 429 lane's wait-once discipline.
	// 任务707: the compared ref is the SUMMARY destination (summaryDestinationRef)
	// — with an armed compact model the serving ref is stable across attempts,
	// so a conversation-model switch no longer reads as "destination changed"
	// and cannot trigger a blind resend of a deterministic 400.
	modelRefRetried := false
	// tl1083 §5.2-P1: an expired key on the ARMED compact model must not walk
	// every fold down the 30s/2m/5m backoff ladder into the prune-only exit
	// (实例①: mimo key 401 ×3, the fold never lands, the session sits at 3.7M).
	// authFallbackTried bounds the lane switch to once per pass; the
	// agent-level compactModelAuthBlocked flag (cleared by the next agent
	// rebuild, mirroring the destination cache) keeps later passes off the
	// dead key until the user fixes it. When the conversation destination is
	// the one that 401'd there is no alternative lane — this branch cannot
	// fire, and the 任务912 P1-d alert still surfaces the dead key.
	authFallbackTried := false
	// tl1587 分段道：满窗会话（分段机制生效的窗口）的单发摘要请求失败一次即
	// 进 fragment/tree-reduce 道不再按原尺寸重试；跨 pass 由
	// segmentSummaryLatched 记忆（pass 1 失败 → pass 2 直进分段）。「估算超窗
	// 应走分段压缩，不应失败多次」——包92 现场同一近整窗请求连刷 31 行失败链
	// 的根治面之二。溢出/尺寸失败各有既有专用道，不经此闩。
	segBudget, segEnforced := a.summarySegmentInputBudget()
	foldTokens := a.guardedSummaryInputTokens(fold)
	segmentEngaged := segEnforced && foldTokens > summarySegmentInputFloorTokens
	// tl1675: the cross-pass latch may only SKIP the single rung when the fold
	// estimate exceeds the single-request input budget — the same ruler the
	// pre-send pre-fold prices with (summaryInputBudget). A fold that fits one
	// request still rides the single rung first: the latch's premise is "the
	// same oversized request will fail again", and a fitting fold is not that
	// request (the 20261117 20:34 incident: a 111K fold on a ~1.2M window went
	// straight to fragments at 65% cache miss because a stale-context race two
	// hours earlier had armed the latch). The in-loop escalation below keeps
	// its own route — there the single request has already run and failed.
	singleBudget := a.summaryInputBudget(instructions)
	latched := segmentEngaged && a.sess.compaction.segmentSummaryLatched.Load()
	// tl2105b 增量2（用户 20261208 16:2x 拍板）：估算超单发预算的 fold 不再
	// 试单发 rung——singleBudget≈窗口，fold>预算即 fold>窗口，digest 结构性
	// 装不下输出预算，直接进分段道（supersedes tl1889 对超大 fold 的全量送
	// 单发放行；tl1889 的「850K 视图单发正常完成」形态仍在预算内不受影响）。
	// pressure 道的预判在规划位点（req.oversizedFold，封顶前区域）——此处
	// post-cap 判定对被钳到 94% 窗的 pressure fold 永不触发；manual 道不封
	// 顶，本地判定仍然咬合。tl2368：req.segmentPlan=规划位点「完整折叠区超
	// 单发预算且不收窄」的统一规划判定，与 oversizedFold 同向直达分段道。
	// tl1675 纪律：道口决策必须落日志，不静默。
	// slim（转写梯级）是「单请求替代形态」——它的输入按转写尺自带边界，与
	// chunkedFallbackApplies「先转写后分块」的既有次序同源：预判不得抢跑。
	// overflow 道豁免同上（规划点）；mustFree 的 est≥hard pressure 入口不豁免。
	// tl2105b 满载拦截修正①②：①道口面（warn+notice）只发一次——python
	// 重写曾把块重复成两份，latched 同 pass 再叠 latch notice，tl1675 守卫
	// 数出 3 条（want 1）；②latched 同现时只发 latch 那条（同一道口决策的
	// 第二理由不重复播报，且 tl1675 断言 notices[0] 必须是 latch 理由）。
	oversized := !req.slim && trigger != CompactionTriggerOverflow && (req.oversizedFold || req.segmentPlan || (segmentEngaged && singleBudget > 0 && foldTokens > singleBudget && foldTokens > a.effectiveContextWindow()))
	if oversized {
		slog.Warn("agent: summary pass entering the segmented lane — the fold exceeds one summary request budget",
			"trigger", trigger, "session", a.sessionLogRef(),
			"model_ref", a.summaryDestinationRef(),
			"fold_tokens", foldTokens, "single_budget", singleBudget,
			"segment_budget", segBudget, "source_tokens", sourceTokens,
			"summary_input_mode", inputMode)
		if !latched {
			a.notifyChunkedDegradation(trigger, "the fold exceeds one summary request budget", sourceTokens, foldTokens)
		}
	}
	// tl2105b 增量2：本 pass 的「超单发预算」形态交给 emitCompactionSucceeded
	// 做闩的条件复位（超预算成功保闩、未超成功清闩）。compactionRunMu 全程
	// 持有，普通字段写读同 pass 闭环。
	a.sess.compaction.segmentLatchKeepOnSuccess = oversized
	// tl2105 缺陷1: the "fits one request" verdict above prices the fold with
	// the local ruler — the ruler that drifted 16% under the provider's bill on
	// the 20261208 incident (est ~90 万 vs billed 1,048,570) and let the armed
	// latch re-run the single rung four passes in a row (14:15/14:21/14:29/
	// 14:38). When the window-saturation fingerprint names this fold's regime
	// (a prior attempt's provider bill proved input ≈ window), the estimate
	// loses: the latch route stands and the pass goes to fragments directly.
	if latched && foldTokens <= singleBudget && !a.summaryWindowSaturatedFor(foldTokens) {
		slog.Info("agent: segmented latch armed but the fold fits one summary request — running the single rung first",
			"trigger", trigger, "session", a.sessionLogRef(),
			"fold_tokens", foldTokens, "single_budget", singleBudget,
			"segment_budget", segBudget, "source_tokens", sourceTokens)
		latched = false
	}
	segmented := latched || oversized
	// Snapshot of the latch-routed entry: only the FIRST attempt entering the
	// segmented branch via the latch logs the skip; the oversized pre-check has
	// its own warn line above, and the in-loop escalation sets segmented itself
	// and its own "segmenting the fold" line covers that.
	segmentViaLatch := latched
	latchEntryLogged := false
	for attempt := 0; ; attempt++ {
		attemptRef := a.summaryDestinationRef()
		// 任务 1010 需求 2 + tl1083 §5.2: the overflow lane (the one-shot
		// physical recovery an inadmissible sampling request triggers) and the
		// pressure lane both may finish on the fragment/tree-reduce path when
		// the capped single summary still fails on size — a physically
		// inadmissible request (overflow) and an invalidated projection over a
		// multi-window canonical (tl1083 实例①: 3.7M/1M) must be able to make
		// chunked progress instead of parking on a blocked receipt while the
		// canonical keeps growing ("越大越压不动" loop). The happy path is
		// unchanged either way: the chunked lane only starts after the single
		// summary (plus its one doubled-budget retry) already failed on size,
		// and the maxChunkedSummaryCalls budget bounds the whole run.
		allowChunked := req.allowChunked ||
			trigger == CompactionTriggerOverflow || trigger == CompactionTriggerPressure
		// tl1770 拍板②: the regular lane's single-request legs carry the whole
		// view (req.fullSend, admitted at the planning site); the segmented
		// lane keeps fragmenting the FOLD region — fragments stay the
		// over-length recovery shape the 拍板 did not touch.
		fullSend := req.fullSend
		switch {
		case allowChunked && segmented:
			if segmentViaLatch && !latchEntryLogged {
				latchEntryLogged = true
				// tl1675: the latch-routed entry used to be a silent channel —
				// pass 1 never ran and nothing in the log or the UI said why
				// the pass went straight to fragments (the 20261117 20:34
				// "0.4s 进分块" review: start → chunked run in 0.4s, zero
				// err/fail lines). The skip is now a recorded decision.
				slog.Warn("agent: summary pass entering the segmented lane on the cross-pass latch — single rung skipped",
					"trigger", trigger, "session", a.sessionLogRef(),
					"model_ref", a.summaryDestinationRef(),
					"fold_tokens", foldTokens, "segment_budget", segBudget,
					"source_tokens", sourceTokens,
					"summary_input_mode", inputMode)
				a.notifyChunkedDegradation(trigger,
					"a previous pass failed; the cross-pass segment latch is armed",
					sourceTokens, foldTokens)
			}
			res, tele, err = a.foldSummarySegmented(ctx, trigger, fold, instructions, sourceTokens, inputMode)
		case allowChunked:
			res, tele, err = a.foldSummaryWithChunkedFallback(ctx, trigger, fold, instructions, sourceTokens, inputMode, fullSend)
		default:
			res, tele, err = a.foldSummaryWithTelemetry(ctx, trigger, fold, instructions, sourceTokens, inputMode, fullSend)
		}
		if err == nil {
			if rateWaits > 0 {
				slog.Info("agent: summary request resumed after rate-limit wait",
					"waits", rateWaits, "attempts", attempt+1, "trigger", trigger,
					"source_tokens", sourceTokens)
			}
			if attempt > 0 && rateWaits == 0 {
				if segmented {
					// tl1562 验收④的读取面之一：分段道命中的成功落点也必须可观测。
					slog.Info("agent: summary request succeeded on the segmented path",
						"attempts", attempt+1, "trigger", trigger,
						"fold_tokens", foldTokens, "segment_budget", segBudget,
						"spans", tele.Spans, "summary_input_mode", tele.SummaryInputMode,
						"session", a.sessionLogRef(),
						"source_tokens", sourceTokens,
						"cache_hit_tokens", tele.CacheHitTokens, "cache_miss_tokens", tele.CacheMissTokens)
				} else if modelRefRetried {
					slog.Info("agent: summary request succeeded after model-ref retry",
						"attempts", attempt+1, "trigger", trigger,
						"model_ref", res.ServingRef,
						"source_tokens", sourceTokens,
						"cache_hit_tokens", tele.CacheHitTokens, "cache_miss_tokens", tele.CacheMissTokens)
				} else if backoffStep > 0 {
					slog.Info("agent: summary request succeeded after backoff retry",
						"attempts", attempt+1, "trigger", trigger,
						"backoff_steps", backoffStep,
						"source_tokens", sourceTokens,
						"cache_hit_tokens", tele.CacheHitTokens, "cache_miss_tokens", tele.CacheMissTokens)
				} else {
					slog.Info("agent: summary request succeeded after transient retry",
						"attempts", attempt+1, "trigger", trigger,
						"source_tokens", sourceTokens,
						"cache_hit_tokens", tele.CacheHitTokens, "cache_miss_tokens", tele.CacheMissTokens)
				}
			}
			return res, tele, nil
		}
		// tl2002: the lane the failed attempt actually rode, stamped at dispatch
		// (res.ServingRef/ServingHot). A leg that failed before dispatching has
		// no stamp — fall back to the loop-top snapshot (the cold-lane
		// approximation, the pre-tl2002 behavior).
		servingRef, servingHot := res.ServingRef, res.ServingHot
		if servingRef == "" {
			servingRef, servingHot = attemptRef, false
		}
		// 任务635 P0: a status-400 rejection is the shape the upstream answers
		// with when the request's model is refused (the incident's
		// "status 400: {\"model\":…}" echo). When the destination ref changed
		// since the failed attempt, one retry on the CURRENT model is the
		// alternative exit — the rejection is not deterministic input shape.
		// When the ref is unchanged the same 400 would fire again, so no blind
		// duplicate spend; the failure then parks as before. tl2002: both sides
		// of the comparison read the SERVING lane — a hot attempt is compared
		// against the conversation ref it actually used, not the cold-lane arm.
		if !modelRefRetried && summaryModelRejected(err) {
			if ref := a.summaryDestinationRefFor(servingHot); ref != servingRef {
				modelRefRetried = true
				slog.Warn("agent: summary request rejected — retrying once on the current model",
					"trigger", trigger, "failed_ref", servingRef, "current_ref", ref, "err", err)
				continue
			}
		}
		// tl1083 §5.2-P1: the armed compact model rejected the key — switch the
		// summary lane to the conversation destination so this fold can land
		// (§6.2 acceptance: 401 ⇒ fold, not the prune-only loop). The lane may
		// only fire when the armed model actually served (a resolved task-707
		// cache); an unresolved arm already serves the conversation model,
		// whose 401 has no alternative to switch to. tl2002: a HOT attempt is
		// served by the conversation destination by construction, so its 401
		// must not block the compact arm — the serving-lane stamp gates it.
		if !authFallbackTried && summaryAuthExpired(err) && !servingHot && a.compactModelServingNow() {
			a.compactModelAuthBlocked.Store(true)
			authFallbackTried = true
			slog.Warn("agent: compaction model auth expired — summary lane switched to the conversation destination",
				"trigger", trigger, "failed_ref", attemptRef,
				"fallback_ref", a.destinationModelRef(), "err", err)
			continue
		}
		// Task 330: 429 gets its own lane ahead of the generic transient
		// backoff - wait the window out (Retry-After when the provider states
		// it, default a minute), then resume this identical request once.
		// The wait is logged with its duration for the acceptance readout, and
		// a successful resume logs separately from the generic transient one.
		if summaryRateLimited(err) && rateWaits < 1 {
			wait := summaryRateLimitWait(err)
			slog.Info("agent: summary rate limited — waiting to resume",
				"trigger", trigger, "wait_s", int(wait/time.Second),
				"attempt", attempt+1, "err", err)
			select {
			case <-ctx.Done():
				return res, tele, ctx.Err()
			case <-time.After(wait):
			}
			rateWaits++
			continue
		}
		// 任务912 P0-a: a cancel of our own context is the turn ending — never
		// wait, never retry, hand it straight back so the caller stops.
		if ctx.Err() != nil {
			return res, tele, ctx.Err()
		}
		// tl1587: 单发摘要请求失败一次即换分段道——空响应/传输中断这类小请求
		// 能落地的形态（包92 三形态之②③）不允许按原尺寸再烧一轮（4 次 retry
		// 全空、backoff 阶梯原样重放）。只换道一次；分段道自身的失败照走下方
		// 既有阶梯。闸门：分段机制生效的窗口 + allowChunked 道；provider 溢出
		// （replan→slim 阶梯所有）、尺寸失败（chunked fallback 所有）、限流与
		// 鉴权（专用等待/换道）不进。
		if allowChunked && segmentEngaged && !segmented && summarySegmentEscalatable(err) {
			segmented = true
			a.sess.compaction.segmentSummaryLatched.Store(true)
			slog.Warn("agent: summary single request failed — segmenting the fold",
				"trigger", trigger, "session", a.sessionLogRef(),
				"model_ref", attemptRef,
				"fold_tokens", foldTokens, "segment_budget", segBudget,
				"source_tokens", sourceTokens,
				"summary_input_mode", inputMode,
				"err", err)
			continue
		}
		// 任务912 P0-a: the slow backoff ladder for provider-side failures
		// (upstream cancel / expired key / rate limit). It runs AFTER the
		// 429's dedicated Retry-After wait — that wait is the window itself —
		// and BEFORE the task-303 terminal check, which is where all three of
		// these shapes used to park on their first appearance. Exhausting the
		// ladder falls through to the terminal branch below, and its caller
		// then closes the pass with the task-867 failed card.
		if backoffStep < len(summaryBackoffSteps) && summaryResilientRetryable(err) {
			wait := summaryBackoffSteps[backoffStep]
			slog.Warn("agent: summary request backing off before retry",
				"trigger", trigger, "attempt", attempt+1,
				"backoff_step", backoffStep+1, "max_steps", len(summaryBackoffSteps),
				"wait_s", int(wait/time.Second),
				"rate_limited", summaryRateLimited(err),
				"auth_expired", summaryAuthExpired(err),
				"upstream_cancel", summaryUpstreamCanceled(err),
				"err", err)
			select {
			case <-ctx.Done():
				return res, tele, ctx.Err()
			case <-time.After(wait):
			}
			backoffStep++
			continue
		}
		if attempt >= summaryTransientMaxAttempts || !summaryTransientRetryable(err) {
			// Task 317: a failed summary is a provider error too — stamp it so
			// the NEXT compaction round can attribute its miss against the
			// error→compact gap (same stamp the sampling trail writes).
			a.sess.lastProviderErrorAt.Store(time.Now().UnixMilli())
			slog.Warn("agent: summary request failed",
				"trigger", trigger, "attempts", attempt+1, "err", err,
				"model_ref", attemptRef,
				"transient", summaryTransientRetryable(err),
				"resilient", summaryResilientRetryable(err),
				"backoff_steps", backoffStep,
				"rate_limited", summaryRateLimited(err),
				"source_tokens", sourceTokens,
				"cache_hit_tokens", tele.CacheHitTokens, "cache_miss_tokens", tele.CacheMissTokens)
			return res, tele, err
		}
		slog.Warn("agent: summary request transient failure — retrying",
			"attempt", attempt+1, "max_attempts", summaryTransientMaxAttempts+1,
			"trigger", trigger, "err", err)
		select {
		case <-ctx.Done():
			return res, tele, ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Second):
		}
	}
}

func (a *Agent) compactToProjectionLocked(ctx context.Context, trigger, instructions string, req foldRequest) (CompactionOutcome, error) {
	// tl2105 缺陷3: stamp the conversation epoch this pass commits against.
	// Every summary request boundary inside the pass re-reads it and fails the
	// pass fast when the control plane swapped the live session (the commit
	// CAS at the end stays as the backstop; this moves the verdict from
	// "after every request burned" to "at the next dispatch").
	ctx = withCompactionEpoch(ctx, a.conversationEpoch())
	activeTurn := a.activeTurnCreatedAt.Load()
	canonical, transcriptVersion := a.sess.conversation.snapshotMessagesVersion()
	a.sess.compactionMu.Lock()
	stateSnapshot := a.sess.compactionState
	startProjectionVersion := a.sess.compactionState.Projection.ProjectionVersion
	startGeneration := a.sess.compactionState.Generation
	a.sess.compactionMu.Unlock()
	msgs, onProjection := a.visibleInputForFold(stateSnapshot, canonical, transcriptVersion)
	viewInputHash := providerVisibleFingerprint(modelInputMessages(msgs))
	// tl1695（tl1600 主根因修复）：压力触发与 overflow rescue 同样允许分割
	// 活跃轮的较早已完成轮次（activeTurnFoldBoundary 保最新
	// activeTurnKeepRounds 个 assistant 轮逐字，fold 只覆盖 prompt+较早
	// 轮次）。此前 active turn 排除把折叠区钳到 active——长回合大会话只
	// 收走旧前缀小尾巴，压后视图仍过半（tl1600 ②：533,877/1M=53.4%），
	// 压缩追着回合跑且每次装成都断一次 provider 前缀缓存（tl1600 ⑤）。
	// 放开后单次折叠覆盖 prompt+较早轮次，压后视图收敛到健康水位，压缩
	// 频次随单次收益变大自然下降——断缓存频次同源收敛（tl1396 态①的全量
	// 重写必然仍在，收窄的是它的触发频次）。manual/tool 保持用户指定范围
	// 不动；overflow 语义原样（mustFree 已含）。
	splitActive := req.mustFree || trigger == CompactionTriggerPressure
	// tl1713fix（用户 20261120 00:4x 裁定候选乙）：压力自动道（非 mustFree）
	// 用完整轮内分割替换砍区分支——分割域=完整活跃轮、折旧轮全折、保最新
	// activeTurnKeepRounds 个 assistant 轮逐字+replay-safe 单元边界；轮数不
	// 足分割时保持外层规划边界，不再把折叠上界砍到活跃轮边界。mustFree
	//（overflow/超硬顶物理回收）的活跃轮内折叠保护原样保留——100% 超窗唯一
	// 兜底；并发不一致防线已由 tl1669 await 接管，砍区不再必要。
	fullSplitActive := trigger == CompactionTriggerPressure && !req.mustFree
	head, start, ok := a.planFoldRegion(msgs, req.force, splitActive, fullSplitActive)
	if !ok {
		return CompactionNoop, nil
	}
	latestContext := sessionContextCarrierSet(msgs)
	preliminaryKept, preliminaryFold, _ := a.partitionFoldForProjectionAt(msgs[head:start], head, latestContext)
	// tl2105b 增量2（用户 20261208 16:2x 拍板）：fail-fast 预判在「封顶前」
	// 的折叠区上做——#9572 safe cap 把每个 pressure fold 钳到 ≈94% 窗（低于
	// singleBudget ≈99% 窗），post-cap 的 foldTokens>singleBudget 判定对
	// pressure 道永远不触发。这里用未封顶区域定价，超单发预算即标记，让
	// summarizeFold 直进分段道（fold>窗口即分块的字面语义）。未知窗口
	// （singleBudget=0）不判——没有尺就没有「超预算」。
	// slim（转写梯级）不预判：转写形态自带边界，让它的梯级先跑（同上）。
	// tl2105b 满载拦截修正③：判据收紧为拍板字面「fold>窗口即分块」——原
	// >singleBudget（≈99% 窗）在小窗+校准漂移下误伤 cap 后完全能单发的道
	// （50K 窗现场：校准尺 fold 45K > 本地尺 budget 40.8K，TestRangesFold…Scaling 红）。
	// 道域：overflow（CompactionTriggerOverflow）豁免——溢出物理恢复道的
	// fold 在规划时已按 #9572 safe prefix 收纳成「装得下的最大前缀」，单发
	// 契约由 TestOverflowSummarizesLargestAdmissibleContiguousPrefix/
	// TestIncidentOutputReservationRecoversByCompaction 守卫钉住；mustFree
	// 的另一入口（est≥hard 的 pressure 物理超顶）不豁免——拍板本意正是让
	// 超窗大 fold 直进分块。slim 转写梯级照旧豁免。
	if !req.slim && trigger != CompactionTriggerOverflow {
		if window := a.effectiveContextWindow(); window > 0 && a.guardedSummaryInputTokens(preliminaryFold) > window {
			req.oversizedFold = true
			slog.Warn("agent: fold plan exceeds the model window — the pass will start on the segmented lane",
				"trigger", trigger, "session", a.sessionLogRef(),
				"fold_tokens", a.guardedSummaryInputTokens(preliminaryFold), "window", window)
		}
	}
	// tl2368 分段保底①（统一规划判定，收窄之前）：先判需要压缩（上方经济性
	// 门已过），再判能否安全单发——完整折叠区（未截短）装不进一次摘要请求预
	// 算（summaryInputBudget = 窗口−输出预算−指令−协议余量，#9572 同族安全线）
	// 时本次必须分段。分段形态下【不再用单发安全前缀收窄折叠区】：完整折叠
	// 区一次交给 session_extract 的阶梯规划/并发池/合并函数，逐段真实请求由
	// 分段管线的 pre-send admission 逐次校验。此前收窄在前、分段判定在后——
	// 分段道只能看见局部前缀，每轮从最小档重切、同一折叠区被多轮分别规划
	// （诊断 20261219 §3.2/§3.3：手动 3 轮 12 段+3 合并；压力 2 轮后转裁剪、
	// 17 个标记漏段）。
	// 道域：只在「会被安全前缀收窄」的道（mustFree 或非 manual 族）且分段道
	// 可达（allowChunked/pressure）时武装；overflow（物理恢复道的最大可纳前
	// 缀单发契约原样）、slim（转写形态自带边界）、manual 族非 mustFree（本就
	// 不收窄，summarizeFold 本地判定照旧咬合）均不变。窗口未知（无尺）不判
	// ——没有尺就没有「超预算」（与收窄豁免同源）。
	planSegmented := false
	if !req.slim && trigger != CompactionTriggerOverflow &&
		(req.mustFree || !IsManualClassTrigger(trigger)) &&
		(req.allowChunked || trigger == CompactionTriggerPressure) {
		if singleBudget := a.summaryInputBudget(instructions); singleBudget > 0 {
			if fullFoldTokens := a.guardedSummaryInputTokens(preliminaryFold); fullFoldTokens > singleBudget {
				planSegmented = true
				// tl1675 纪律：道口决策落日志。计划范围=完整折叠区、安全前缀
				// =不适用，是本轮（统一规划后一轮即本次操作全部）的范围读数。
				slog.Warn("agent: fold operation plans the segmented lane over the complete fold region — the single-shot safe prefix does not apply",
					"trigger", trigger, "session", a.sessionLogRef(),
					"planned_start", start, "fold_messages", len(preliminaryFold),
					"fold_tokens", fullFoldTokens, "single_budget", singleBudget,
					"safe_prefix_applied", false)
			}
		}
	}
	req.segmentPlan = planSegmented
	// tl1713 打点定案（协调线 20261120）：折叠边界与砍区分支的常驻观测面。
	// active=-1 时砍区分支（activeTurnFoldBoundary）不可达——压力触发若发生
	// 在活跃轮内（四条触发面：turn 内 / 发送前 preflight / 回合后观察者 /
	// 后台投影重建 goroutine），本行读数可把 folded 塌陷归到【甲】砍区（fold
	// 只剩 head..active 零头）或【乙】safe-prefix/载体墙推进（零头只剩旧摘
	// 要），pressure 与 manual 同视图对照读数同源。
	planActiveTurn := a.activeTurnStart(msgs)
	slog.Info("agent: fold plan", "trigger", trigger, "session", a.sessionLogRef(),
		"head", head, "start", start, "view_messages", len(msgs), "on_projection", onProjection,
		"active_turn", planActiveTurn, "split_active", splitActive,
		"kept_messages", len(preliminaryKept), "fold_messages", len(preliminaryFold),
		"tail_messages", len(msgs)-start) // tl2368: 受保护尾部（不参加摘要的逐字尾）读数
	// tl1837：计划半边落侧车——desktop.log 轮转后 fold 计划读数（案B「计划
	// 1384」）不再丢失。
	a.recordCompactMetrics(foldPlanMetricsRecord(trigger, head, start, len(msgs), onProjection,
		planActiveTurn, splitActive, len(preliminaryKept), len(preliminaryFold)))
	if len(preliminaryFold) == 0 || (!req.force && !a.foldEconomics(preliminaryFold)) {
		a.recordCompactMetrics(foldDeclinedMetricsRecord(trigger, "fold_economics"))
		return CompactionNoop, nil
	}
	// tl2216 R2 B-1（必拒候选不出）：fold 区计费 tokens 连摘要输出预算都不到
	// 时，摘要在最坏情形（吃满输出预算）必然 ≥ 被折内容，checkpoint 门卫
	// （acceptCheckpointCandidate）必然拒绝——这次摘要请求注定白烧。20261215
	// 16:26 现场：cold cache 对 63812-token 视图只折出 1 条 ≈1030-token 消息，
	// 却产出 4344-token digest（67126 >= 63812），每 10 分钟重烧一轮 ~60s 的
	// 摘要请求（16:06/16:16/16:26 三轮实锤）。在 CompactionStarted/摘要请求
	// 之前判「本次无可行折叠」：零请求、零候选事件（前端根本没有机会画出
	// 候选预览）、零门卫拒绝计数。
	//
	// 旁路：用户显式 manual 家族（manual/ui/slash/serve——用户裁决优先）与
	// mustFree（物理回收不容拒绝）、slim（转写形态自带边界、图真删的收益结构
	// 不同）。force 不旁路——cold_cache 借道 Force:true 但仍是系统自动触发，
	// 正是现场风暴的骑手。
	//
	// 武装下限（source_tokens ≥ compactNoViableSourceFloorTokens）：小会话的
	// 零头折叠仍有正收益（fold 1K 摘要 ~200 净赚 800），止损门只对大会话武装
	// ——锚 16K 与 tl1713 的 parkRetryGrowthFloorTokens 同族同值（「值得停下
	// 等增长的最小步长」），20261215 现场 source=63812 远超锚，锚内会话零行为
	// 变化。
	//
	// 误伤评估：正常 checkpoint 折叠的 fold 区在尾部预算之外、动辄数万~数十万
	// tokens，远超输出预算（独立窗 8192 / 共享窗 window/4），不受影响；ranges
	// 小折不经过此处（自有 floor 与追加式语义）；落入判据的 2-8K 边缘小折正是
	// 「尾部预算把可折区压到零头」的病态形态（20261215 现场：视图 27 条被尾部
	// 预算压到只折 1 条 ≈1030 tokens 却产出 4344-token 摘要）——放弃本次折叠、
	// 不烧请求，正是该形态的正确决策（冷缓存省冷启动费的前提是摘要本身有净
	// 收益，负收益折叠不如不折）。
	if !req.mustFree && !req.slim && !userExplicitManualTrigger(trigger) {
		if viewTokens := a.estimatedVisibleRequestTokens(msgs); viewTokens >= compactNoViableSourceFloorTokens {
			if foldTokens := a.guardedSummaryInputTokens(preliminaryFold); foldTokens > 0 && foldTokens < a.summaryOutputBudget() {
				a.recordCompactMetrics(foldDeclinedMetricsRecord(trigger, "no_viable_fold"))
				slog.Info("agent: compaction declined — fold region is smaller than the digest budget; the candidate cannot reduce the view (tl2216 R2 no-viable-fold gate)",
					"trigger", trigger, "session", a.sessionLogRef(),
					"fold_tokens", foldTokens, "digest_budget", a.summaryOutputBudget(),
					"source_tokens", viewTokens)
				return CompactionNoop, nil
			}
		}
	}
	fixedPrefixTokens := a.estimatedVisibleRequestTokens(msgs[:head])
	if a.destinationContextWindow() > 0 && fixedPrefixTokens >= a.compactTrigger() {
		return CompactionNoop, fmt.Errorf("%w: fixed prefix (%d tokens) already exceeds trigger (%d)", errCheckpointRejected, fixedPrefixTokens, a.compactTrigger())
	}

	// tl1713 低收益拒绝门（只在自动压力道武装）：收纳量过低 × 预计残留过高
	// 的轮次在花费任何摘要请求、发出任何压缩事件之前放弃——宁不压也不产出
	// 高残留投影（tl1644 F2 锚门同思想：判据不达就不武装）。塌陷现场
	// （20261119 21:34→22:28）：投影体首部是巨型 session-context 载体链，
	// tl1587 段预算的二分前缀搜索把边界钉死在载体墙内侧，折叠区只剩旧摘要
	// 一条（folded_messages=1，fold_tokens≈旧摘要重写 14-17K），残留恒
	// 77-81%，pressure 高频复压恶性循环。拒绝即停车：同水位（增长 <
	// parkRetryGrowthTokens）的后续自动尝试直接 noop；增长跨过步长、视图
	// 缩水或任何成功安装后清场重评。manual（用户裁决）/force/mustFree
	// （物理回收）旁路；阈值反演与候拍板标注见 tl1713 报告。
	if trigger == CompactionTriggerPressure && !req.force && !req.mustFree {
		if a.lowYieldParkBlocks(msgs) {
			return CompactionNoop, nil
		}
		// tl1889：判定区与实际 fold 裁剪同源（maximumSafe，#9572 only）——
		// 段预算退役后不再有 1/4 前缀可供判定。tl2368：分段形态（segmentPlan）
		// 不收窄，实际处理区=完整折叠区，判定区同源跟进。
		gateStart := start
		if !planSegmented {
			gateStart = a.maximumSafeSummaryPrefixEnd(msgs, head, start, instructions)
		}
		if gateStart > head {
			if yieldTokens, sourceTokens := a.roundFoldYield(msgs, head, gateStart, latestContext); lowYieldRound(yieldTokens, sourceTokens, a.roundFoldYieldFloor()) {
				a.sess.compaction.lowYieldParkEst.Store(int64(sourceTokens))
				slog.Warn("agent: compaction declined — fold yield too low for this view",
					"trigger", trigger, "session", a.sessionLogRef(),
					"fold_yield_tokens", yieldTokens, "source_tokens", sourceTokens,
					"min_yield_tokens", max(a.roundFoldYieldFloor(), int(float64(sourceTokens)*minRoundFoldYieldRatio)),
					"residual_tokens", sourceTokens-yieldTokens, "max_residual_ratio", maxRoundResidualRatio,
					"park_est", sourceTokens, "retry_growth_tokens", a.parkRetryGrowthTokens())
				a.recordCompactMetrics(foldDeclinedMetricsRecord(trigger, "fold_yield_too_low"))
				return CompactionNoop, nil
			}
		}
	}

	// 任务 1021: the Started event names its pass inside the ongoing
	// compression session so the frontend keeps ONE in-progress card across
	// back-to-back pressure rounds instead of showing an early round's
	// terminal「已压缩」card while a later round still runs.
	pass := a.sess.compactionSessionPass.Add(1)
	a.svc.sink.Emit(event.Event{Kind: event.CompactionStarted, Compaction: event.Compaction{Trigger: trigger, Pass: int(pass)}})
	// 任务 556: meter the pass from Started to every exit (defer covers Done,
	// aborts, panics) so live readout events never outlive the pending card.
	// tl1657: the meter carries the pass so Progress emissions and the
	// CompactionLiveState query face match the card the frontend opened.
	a.compactionLiveBegin(trigger, int(pass))
	defer a.compactionLiveStop()
	// Task 303: phase 1/3 of the compaction slog trail (start → fold/summary →
	// done). Token fields live in the done log where the counters exist.
	slog.Info("agent: compaction started", "trigger", trigger, "stage", "start")
	if a.svc.hooks != nil {
		if hookInstr := a.svc.hooks.PreCompact(ctx, trigger); hookInstr != "" {
			if instructions != "" {
				instructions += "\n"
			}
			instructions += hookInstr
		}
	}
	// Cap every automatic summary input (#9572), including pressure folds after
	// projection invalidation. mustFree also covers the over-ceiling manual rescue
	// merged in #9474; ordinary manual compaction keeps its requested range.
	// tl1889（用户 20261130 拍板）：tl1587 的 1/4 段预算从 fold 规划退役——
	// tl1770 全量送后摘要请求本身已安全（实测 850K 视图 input=851K 正常完成），
	// fold 仍被 0.25 裁死只会留下 middle/tail 逐字投影（压不到位+park 循环）。
	// 保留 #9572 safe 预算（防真超模型窗口的物理边界）；分块恢复道的段预算
	// （summarySegmentInputBudget）不动，仅超长摘要请求才进。
	if !planSegmented && (req.mustFree || !IsManualClassTrigger(trigger)) {
		beforeShorten := start
		start = a.maximumSafeSummaryPrefixEnd(msgs, head, start, instructions)
		if start != beforeShorten {
			// tl2368 逐轮读数：安全前缀收窄量（「安全前缀（或不适用）」半边；
			// 分段形态在规划位点已记 safe_prefix_applied=false）。
			slog.Info("agent: fold region narrowed to the single-shot safe prefix",
				"trigger", trigger, "session", a.sessionLogRef(),
				"planned_start", beforeShorten, "safe_prefix_start", start,
				"narrowed_messages", beforeShorten-start)
		}
		if start <= head {
			a.emitCompactionAborted(trigger)
			return CompactionNoop, fmt.Errorf("%w: no balanced prefix leaves enough room for a summary response", errCheckpointRejected)
		}
	}

	covered, bodySuffix := projectionCoverageForFold(stateSnapshot, canonical, msgs, start, onProjection)
	regionHadPinnedRevision := containsPinnedContextRevision(msgs[head:start])
	kept, fold, retention := a.partitionFoldForProjectionAt(msgs[head:start], head, latestContext)
	if len(fold) == 0 {
		a.emitCompactionAborted(trigger)
		return CompactionNoop, nil
	}
	originalFoldHash := providerVisibleFingerprint(modelInputMessages(fold))
	// tl1770 拍板②: one compaction.prepare dispatch per pass, on the region the
	// summarizer will actually read — the whole view on the full-send lane (the
	// 拍板 sends the view, so a hook's replacement must shape the view's
	// request), the fold region otherwise (byte-identical to the pre-1770
	// dispatch). The rewritten label reads that same region; the fold-form
	// consumers below (safe guard, fold sizing, chunked fragments) keep
	// reading the fold.
	hookRegion, hookOriginalHash := fold, originalFoldHash
	if !req.slim {
		hookRegion = msgs
		hookOriginalHash = providerVisibleFingerprint(modelInputMessages(msgs))
	}
	var err error
	var hooked []provider.Message
	hooked, instructions, err = a.interceptCompactionPrepare(ctx, hookRegion, instructions)
	if err != nil {
		a.emitCompactionAborted(trigger)
		return CompactionNoop, err
	}
	if len(hooked) == 0 {
		a.emitCompactionAborted(trigger)
		return CompactionNoop, nil
	}
	rewritten := providerVisibleFingerprint(modelInputMessages(hooked)) != hookOriginalHash
	if req.slim {
		fold = hooked
	}
	// 任务719/#9572 防线在 tl1770 全量送下的保留形态: a hook-inflated summary
	// input on the AUTOMATIC lane is rejected before any spend — an extension
	// cannot force a near-window prefill (the pre-1770 guard contract). Only
	// the natural view gets the 拍板③ head-trim; manual keeps trimming the
	// replacement (its pre-1770 behavior too). tl2368：分段形态（segmentPlan）
	// 的摘要素材=完整折叠区分段后的逐段真实请求，hooked/fullSend 不出门、
	// 单发折叠区校验无对象——逐段校验由分段管线的 pre-send admission 承担。
	if !req.slim && !planSegmented && rewritten && (req.mustFree || !IsManualClassTrigger(trigger)) {
		if err := a.validateSafeSummaryRequest(hooked, instructions, false); err != nil {
			a.emitCompactionAborted(trigger)
			return CompactionNoop, err
		}
	}
	if !planSegmented && (req.mustFree || !IsManualClassTrigger(trigger)) {
		if err := a.validateSafeSummaryRequest(fold, instructions, req.slim); err != nil {
			a.emitCompactionAborted(trigger)
			return CompactionNoop, err
		}
	}

	sourceTokens := a.estimatedVisibleRequestTokens(msgs)
	inputMode := summaryInputModeFor(req, regionHadPinnedRevision, rewritten)
	// tl1770 拍板②③（用户 20261123 15:05）: the regular lane's summary request
	// carries the WHOLE view (system + fold region + verbatim D tail) — the
	// conversation request's own shape, so the provider's prefix cache covers
	// it end to end (竞品实证 codex=history+追加指令 / opencode=conversation+
	// prior-summary). The region is admitted HERE, before any spend:
	// preFoldFullSendInput prices it on the calibrated ruler against the safe
	// prompt budget and head-trims oldest units when it overflows (拍板③,
	// codex compact.rs remove_first_item — 保前缀缓存、保最新内容). A provider
	// billing denser than the session ruler rejects the first shot once; the
	// recalibration lane (任务 1003) re-plans with the learned factor and the
	// retry lands. inputMode may flip to Slim (image-only view); the slim
	// ladder rung (req.slim) keeps the fold-region transcript form, and the
	// focus 选段道 never reaches this lane at all.
	// validateSafeSummaryRequest above keeps guarding the FOLD form — the fold
	// stays inside the segment cap the guard already admits; the SEND form's
	// admission is preFoldFullSendInput's contract.
	if !req.slim && !planSegmented {
		req.fullSend = a.preFoldFullSendInput(hooked, instructions, &inputMode)
	}
	// tl1691: the canonical span this fold newly hides — [pointerFrom, covered)
	// — is what the zero-summary lane's index lines address. On the projected
	// view the prior covered count is the span's start; on the raw transcript
	// the fold begins after the pinned head.
	pointerFrom := head
	if onProjection {
		pointerFrom = stateSnapshot.Projection.CoveredCount
	}
	res, tele, err := a.foldProduct(ctx, trigger, canonical, pointerFrom, covered, fold, instructions, sourceTokens, inputMode, req)
	if err != nil {
		a.emitCompactionTelemetry(tele)
		// 任务912 P1-d: a rejected key needs the USER, and compaction is the
		// place it hides worst — a burned 1.8M-token fold that never
		// authenticates. Raise the global banner before the failure card so
		// the fix is visible while the retry ladder is still running.
		a.alertCredentialExpired(err)
		// 任务 867: the burned full-prompt summary request becomes a visible
		// failed outcome instead of a silently dropped pending card.
		a.emitCompactionFailed(trigger, err)
		return CompactionNoop, err
	}
	summary := res.Text
	if res.Mode != CompactionModePointer {
		// The pointer document is host-minted and deterministic; the completion
		// interceptor reviews model output, and running it on the pointer would
		// break the hash-addressed determinism for no review value.
		summary, err = a.interceptCompactionComplete(ctx, res.Text)
		if err != nil {
			tele.Error = err.Error()
			a.emitCompactionTelemetry(tele)
			a.emitCompactionFailed(trigger, err)
			return CompactionNoop, err
		}
	}
	// tl1695: mark the split on the telemetry the done line reads — the fold
	// boundary crossing the active-turn start means the fold covered the
	// turn's older completed rounds instead of clamping to them.
	if idx := a.activeTurnStart(msgs); idx >= 0 && idx >= head && start > idx {
		tele.SplitActive = true
	}
	return a.installFoldProjection(foldProjectionInstall{
		trigger: trigger, msgs: msgs, canonical: canonical, fold: fold,
		kept: kept, retention: retention, bodySuffix: bodySuffix, summary: summary,
		head: head, covered: covered, sourceTokens: sourceTokens,
		// tl2017 (B leg): the region end and the view kind ride along so a
		// turn-gap flush can re-derive covered/bodySuffix after the rebase.
		foldStart: start, onProjection: onProjection,
		transcriptVersion: transcriptVersion, startProjectionVersion: startProjectionVersion,
		startGeneration: startGeneration,
		activeTurn:      activeTurn, viewInputHash: viewInputHash, res: res, tele: tele,
	})
}

func (a *Agent) preparePinnedCheckpointCandidate(
	trigger string,
	projection, canonical []provider.Message,
	covered, sourceTokens int,
	tele *CompactionTelemetry,
) ([]provider.Message, []provider.Message, int, error) {
	projection, pinnedCheckpoint, err := rebasePinnedContextProjection(projection, canonical, covered)
	if err != nil {
		return nil, nil, 0, err
	}
	// tl2152: the estimation splice reads the same dedup'd tail the wire
	// serves — hidden canonical summary copies must not double into the
	// token estimate or the pinned view-output hash.
	spliced := append(append([]provider.Message(nil), projection...), spliceCanonicalTailDedupSummary(projection, canonical[covered:])...)
	projectionTokens := a.estimatedVisibleRequestTokens(spliced)
	tele.ProjectionTokens = projectionTokens
	a.emitCompactionTelemetry(*tele)
	if err := a.acceptCheckpointCandidate(trigger, sourceTokens, projectionTokens); err != nil {
		if pinnedCheckpoint {
			return nil, nil, 0, fmt.Errorf("pinned-context-too-large: checkpoint prevents compaction acceptance: %w", err)
		}
		return nil, nil, 0, err
	}
	return projection, spliced, projectionTokens, nil
}

// visibleCanonicalSlot maps a past-body VIEW slot offset to its canonical
// index: the k-th VISIBLE canonical slot at or after covered, where a slot is
// hidden when it is a summary copy whose key already rides the projection body
// (the tl2152 wire dedup at modelVisibleFromProjection). Without the skip the
// mapping under-counts by one slot per hidden canonical summary copy — covered
// shrinks behind reality and every ranges/ref translation skews (the TL1993 /
// TL2007 gate evidence). No hidden slots (存量会话) = identical to the legacy
// covered+k arithmetic.
func visibleCanonicalSlot(body, canonical []provider.Message, covered, k int) int {
	keys := summaryContentKeys(body)
	visible := 0
	for c := covered; c < len(canonical); c++ {
		if isCompactionSummary(canonical[c]) && keys[summaryContentKey(canonical[c])] {
			continue
		}
		if visible == k {
			return c
		}
		visible++
	}
	return covered + k
}

// projectionCoverageForFold maps a working-view boundary to canonical
// coverage. A suffix inside an existing frozen body remains in the new body
// because it has no corresponding canonical tail to splice from.
func projectionCoverageForFold(state CompactionState, canonical, msgs []provider.Message, start int, onProjection bool) (int, []provider.Message) {
	if !onProjection {
		return start, nil
	}
	body := len(state.Projection.Messages)
	prior := state.Projection.CoveredCount
	if start < body {
		return prior, msgs[start:body]
	}
	// tl2152: past-body view slots map to VISIBLE canonical slots — the
	// canonical-authority summary copies the wire dedup hides do not occupy
	// view slots and must not occupy coverage slots either.
	return visibleCanonicalSlot(state.Projection.Messages, canonical, prior, start-body), nil
}

// visibleInputForFold prefers the prior projection + new history over full
// canonical. The second return reports whether the projection was used, so
// fold boundaries can be translated back to canonical indices.
//
// tl2128 part 2 (回退态 fold 只取增量 De): a body that is present but FAILED
// validation no longer hands the raw canonical transcript to the fold planner.
// While the covered geometry is self-consistent (0 < CoveredCount ≤
// len(canonical) — the chain-hash-mismatch family; overflow/foreign shapes
// prove the geometry broken and stay excluded), the fold consumes the same
// bookmark-anchored stale splice the wire serves (tl1203): system + summary
// bookmarks + the canonical tail past CoveredCount. The pre-bookmark abcd raw
// prefix never re-enters a summarizer request (D 已代表它们) — the 新17
// 3.25M full-price re-compression shape dies here. Boundaries translate back
// through projectionCoverageForFold's onProjection mapping, which is exact
// for this view (body length and CoveredCount are the stale state's own).
func (a *Agent) visibleInputForFold(state CompactionState, canonical []provider.Message, transcriptVersion uint64) ([]provider.Message, bool) {
	if projectionValid(state, canonical) {
		if projected := modelVisibleFromProjection(state.Projection, canonical); len(projected) > 0 {
			return projected, true
		}
	}
	if n := state.Projection.CoveredCount; n > 0 && n <= len(canonical) {
		if projected := modelVisibleFromProjection(state.Projection, canonical); len(projected) > 0 {
			return projected, true
		}
	}
	return canonical, false
}

func checkpointProjectionMessages(msgs []provider.Message, head int, kept []provider.Message, summaryMsg provider.Message) []provider.Message {
	projMsgs := make([]provider.Message, 0, head+1+len(kept))
	projMsgs = append(projMsgs, msgs[:head]...)
	projMsgs = append(projMsgs, kept...)
	// tl2128 part 3a: the fold plan always folds from the system prefix
	// (planCompaction's head = pinnedPrefixLen), so this digest's coverage
	// reaches the conversation beginning — a full anchor.
	// tl2152: the digest message arrives prebuilt by the install tail
	// (formatSummaryMessageCovered) — the SAME object the commit tail appends
	// to canonical, so the body copy and the canonical copy stay
	// byte-identical for the wire dedup (改从 canonical 取=同源同字节).
	projMsgs = append(projMsgs, summaryMsg)
	return provider.ProjectionMessages(projMsgs)
}

// acceptCheckpointCandidate requires real savings: a candidate that would not
// shrink the view is rejected because installing it cannot help. Task 516: a
// candidate below source but still at or above the physical input ceiling is
// real progress and is installed — the summary cost is already spent, the
// smaller view is what the next fold starts from, and the maintenance ladder
// keeps folding while the truncation rescue stays the below-ceiling guarantee.
// The old whole-candidate rejection here was a dead end: the #9572 summary
// input cap bounds one fold well below the window, so a view several times the
// window could never reach the ceiling in one fold, and the same oversized
// candidate was re-summarized and re-rejected every round (the 00:55 event:
// candidate 2.09M vs ceiling 999,744, fold_installed=false, loop).
func (a *Agent) acceptCheckpointCandidate(trigger string, sourceTokens, candidateTokens int) error {
	if candidateTokens >= sourceTokens {
		// tl2216 R2: the no-reduction sentinel rides inside the existing
		// errCheckpointRejected wrapping — existing errors.Is consumers keep
		// working; the cold-cache loop reads the new sentinel to park instead
		// of retrying the same doomed pass every tick (B-2).
		return fmt.Errorf("%w: %w: candidate would not reduce tokens (%d >= %d)", errCheckpointRejected, errCheckpointNoReduction, candidateTokens, sourceTokens)
	}
	hard := a.hardInputCeiling()
	if !IsManualClassTrigger(trigger) && hard > 0 && candidateTokens >= hard {
		slog.Warn("agent: checkpoint candidate still above physical ceiling — installing partial fold progress",
			"trigger", trigger, "source_tokens", sourceTokens,
			"candidate_tokens", candidateTokens, "ceiling", hard)
	}
	return nil
}

// planFoldRegion returns [head:start] to fold; force shrinks the recent tail.
// splitActive lets an overflow rescue fold the active turn's older completed
// rounds as well; otherwise the active turn stays verbatim.
// fullSplitActive (tl1713fix, pressure lane) plans the fold against the WHOLE
// active turn: the boundary counts assistant rounds across the entire turn
// instead of the budget-truncated tail, and a turn with too few rounds to
// split keeps the outer planning boundary instead of clamping the fold to the
// active turn — the clamp was the zero-head fold root (folded_messages=1 形
// 态：砍区在其后发生且无二次下限校验，砍完剩零头也照折；并发防线已由
// tl1669 await 接管，砍区存在理由消失）。
func (a *Agent) planFoldRegion(msgs []provider.Message, force, splitActive, fullSplitActive bool) (head, start int, ok bool) {
	head, start, ok = a.planCompaction(msgs, minCompactMessages, force)
	if !ok {
		head, start, ok = a.planCompaction(msgs, 1, force)
	}
	if !ok {
		return head, start, false
	}
	if active := a.activeTurnStart(msgs); active >= head && active < start {
		switch {
		case fullSplitActive:
			if boundary := activeTurnFullSplitBoundary(msgs, active); boundary > active && boundary-head >= minCompactMessages {
				start = boundary
			}
			// boundary == active（活跃轮内无 assistant 单元可作边界）或边界
			// 会留下低于 minCompactMessages 的零头折叠区：保持外层规划边界
			// ——不再砍区到活跃轮边界（下限已由 planCompaction 校验，尾部
			// 预算边界天然 replay-safe）。
		case splitActive:
			start = activeTurnFoldBoundary(msgs, active, start)
		default:
			start = active
		}
	}
	return head, start, start > head
}

type userTurnRetention struct {
	Kept    int
	Dropped int
}

func (a *Agent) partitionFoldForProjection(region []provider.Message) (kept, fold []provider.Message, retention userTurnRetention) {
	return a.partitionFoldForProjectionAt(region, 0, sessionContextCarrierSet(region))
}

// roundFoldYield sizes the tl1713 gate inputs for one automatic round: how
// much NEW verbatim content the [head:start] region would fold (previous
// digests merge into the new digest and yield no view benefit, so they do not
// count), and the billed size of the view the round would shrink. The region
// boundary is the same maximumSafe fold point the execution uses (tl1892's
// predecessor tl1889 made gate and execution share one planner; the tl1587
// segment cap this comment once pinned is retired).
func (a *Agent) roundFoldYield(msgs []provider.Message, head, start int, carriers map[int]bool) (yieldTokens, sourceTokens int) {
	_, fold, _ := a.partitionFoldForProjectionAt(msgs[head:start], head, carriers)
	fresh := make([]provider.Message, 0, len(fold))
	for _, m := range fold {
		if isCompactionSummary(m) {
			continue
		}
		fresh = append(fresh, m)
	}
	return a.estimatedVisibleRequestTokens(fresh), a.estimatedVisibleRequestTokens(msgs)
}

// lowYieldParkBlocks reports whether the tl1713 low-yield park suppresses this
// automatic attempt: the view grew less than the retry step since the last
// decline. A shrunken view (manual repair, rewind) or growth past the step
// clears the park and lets the round re-evaluate.
func (a *Agent) lowYieldParkBlocks(msgs []provider.Message) bool {
	park := a.sess.compaction.lowYieldParkEst.Load()
	if park <= 0 {
		return false
	}
	est := int64(a.estimatedVisibleRequestTokens(msgs))
	if est < park || est >= park+int64(a.parkRetryGrowthTokens()) {
		a.sess.compaction.lowYieldParkEst.Store(0)
		return false
	}
	return true
}

// partitionFoldForProjectionAt keeps every session-context message whose index
// is in carriers (task 969: one carrier per runtime section, not just the
// newest envelope) and folds the rest.
func (a *Agent) partitionFoldForProjectionAt(region []provider.Message, offset int, carriers map[int]bool) (kept, fold []provider.Message, retention userTurnRetention) {
	for i, m := range region {
		if m.LocalOnly || IsPinnedContextRevision(m) {
			continue
		}
		if isSessionContextMessage(m) {
			if carriers[offset+i] {
				kept = append(kept, m)
			}
			continue
		}
		fold = append(fold, m)
		if IsUserAuthoredTurnMessage(m) {
			retention.Dropped++
		}
	}
	return kept, fold, retention
}

func sessionContextCarrierSet(messages []provider.Message) map[int]bool {
	set := make(map[int]bool)
	for _, idx := range sessionContextCarrierIndexes(messages) {
		set[idx] = true
	}
	return set
}

// runCompactionSummary uses the single local summarizer path for every provider.
func (a *Agent) runCompactionSummary(ctx context.Context, fold []provider.Message, instructions string, hot bool) (summary, mode string, usage *provider.Usage, providerReqID string, err error) {
	summary, usage, err = a.summarizeOnce(ctx, fold, instructions, hot)
	if err != nil {
		// tl2120r3 L3①: a truncation still carries its partial text — pass it
		// through so singleCallSummary lands it on res.Text for the merge
		// lane's truncated-degrade level. summary is empty unless the failure
		// shape is exactly errSummaryOutputTruncated.
		return summary, CompactionModeSummarized, usage, "", err
	}
	return summary, CompactionModeSummarized, usage, "", nil
}
