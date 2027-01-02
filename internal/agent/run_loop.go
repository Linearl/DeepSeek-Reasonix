package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/i18n"
	"reasonix/internal/provider"
	"reasonix/internal/runtimepolicy"
	"reasonix/internal/tool"
)

// streamedTurn is one provider completion collected by stream. Keeping the
// result together makes the missing-reasoning recovery path explicit: the
// first, malformed completion is never committed before a safe replacement is
// available, and a failed recovery can still fall back to the complete first
// response without re-running any tool.
type streamedTurn struct {
	text               string
	reasoning          string
	signature          string
	reasoningID        string
	reasoningStatus    string
	reasoningComplete  bool
	reasoningState     provider.ReasoningState
	thinkingBlocks     []provider.ThinkingBlock
	calls              []provider.ToolCall
	responsesItems     []json.RawMessage
	serverSearch       []provider.ServerSearchCall
	usage              *provider.Usage
	interrupted        bool
	partialToolStarted bool
	partialCalls       []provider.ToolCall
	maxArgChars        int // peak streaming tool-arg size for failed-attempt estimates
	err                error
}

func (s streamedTurn) assistantMessage() provider.Message {
	return provider.Message{
		Role: provider.RoleAssistant, Content: s.text, ReasoningContent: s.reasoning,
		ReasoningState: s.reasoningState, ThinkingBlocks: s.thinkingBlocks,
		ReasoningSignature: s.signature, ReasoningID: s.reasoningID, ReasoningStatus: s.reasoningStatus,
		ToolCalls: s.calls, ResponsesItems: s.responsesItems, ServerSearch: s.serverSearch,
	}
}

// beginRunTurn handles evidence scope, delivery classification, background-job
// evidence re-lease, and the initial user-turn persistence. Callers still own
// all Run-level defers (workspace lease, evidence commit, delivery checkpoint,
// steer queue, active-turn timestamp).
func (a *Agent) beginRunTurn(ctx context.Context, input string, pinned pinnedRevisionPlan) (rawInput string, state *turnRuntime) {
	rawInput = RawUserInput(ctx, input)
	providerInput := input
	// A fresh user turn starts from zeroed per-turn host state; the new turn's
	// values are computed below. Cross-turn state (checkpoint, scope, failure
	// budgets) lives in taskRuntime and is reconciled there.
	a.stragglers.drain(ctx, parallelStragglerGrace)
	a.turn = turnRuntime{}
	a.resetTodoCancelBaseline()
	// Task 406: the previous Run ended on a deadline and this one is starting
	// anyway - log the continuation so "fence blocked" and "timeout-then-
	// continued" are distinguishable in the log, not guessed from a static tail.
	if a.turnTimedOutPendingContinue {
		a.turnTimedOutPendingContinue = false
		slog.Info("agent: recovery-timeout-continued",
			"session", a.recoveryLogSessionName(),
			"mode", a.toolRecoveryModeLabel(ctx),
			"pending_fences", len(a.PendingToolRecovery()))
	}
	a.turn.readShadow = newReadShadowState(a.readCoordinatorShadow)
	a.turn.incompleteReads.legacyImplicitFullReads = a.legacyImplicitFullReads
	// Task 283: snapshot the turn's unattended posture once — the readiness
	// gate (readiness_gate.go) consults it instead of re-reading ctx, so every
	// later check judges the same value the tool-recovery fence saw (107/299).
	a.turn.unattended = a.autopilot || toolRecoveryExempt(ctx)
	a.reads.runGen++
	a.reads.tasks = newReadTasks(a.sess.path, a.reads.runGen)
	a.reads.deliveries = make(map[string]readDelivery)
	a.reads.visible = nil
	a.resetStructuralRunGuards()
	scope, scoped := DeliveryExecutionScopeFromContext(ctx)
	preserveEvidence, readinessRecovered := a.beginFinalReadinessRecovery()
	a.turn.readinessRecovered = readinessRecovered
	if a.task.ledger != nil {
		switch {
		case preserveEvidence:
			a.task.ledger.ResetBackgroundLeases()
		case scoped && a.task.scopeID == scope.ID:
			a.task.ledger.ResetBackgroundLeases()
		default:
			a.resetTurnEvidence()
		}
	}
	if scoped {
		a.task.scopeID = scope.ID
	} else if !preserveEvidence {
		a.task.scopeID = ""
	}
	a.turn.deliveryScopeActive = scoped
	if scoped && a.task.checkpoint.ScopeID != scope.ID {
		a.task.checkpoint = evidence.DeliveryCheckpoint{ScopeID: scope.ID}
	}
	a.leasePendingBackgroundEvidence(ctx)
	a.turn.deliveryCriteriaEstablished = a.hasIncompleteCanonicalCriteria() ||
		(a.task.ledger != nil && a.task.ledger.HasSuccessfulTodoWrite()) ||
		(scoped && a.task.checkpoint.CriteriaEstablished)
	// Classify delivery expectations from the task text. Sub-agent spawners
	// pass the pristine task through Options.ClassifierTaskText (a trusted
	// host channel) because their Run input carries host framing whose
	// incidental verbs — "file tools resolve relative paths" — once classified
	// every workspace-wrapped subagent prompt as a mutation request and
	// deadlocked read-only subagents. Without the override the raw input is
	// classified verbatim: stripping user-controllable markup here would let
	// input dressed up as host framing disarm the delivery gates.
	a.turn.turnInput = a.classifierTaskText
	if scoped && strings.TrimSpace(scope.TaskText) != "" {
		a.turn.turnInput = scope.TaskText
	} else if strings.TrimSpace(a.turn.turnInput) == "" {
		a.turn.turnInput = rawInput
	}
	a.turn.recoveryTaskSummary = boundedRecoveryTaskSummary(a.turn.turnInput)
	if constraints, ok := runtimepolicy.FromContext(ctx); ok {
		a.turn.constraints = constraints
	} else {
		a.turn.constraints = runtimepolicy.ParseConstraints(runtimepolicy.StripQuotedConstraints(a.turn.turnInput))
		if a.planMode.Load() {
			a.turn.constraints.PlanModeReadOnly = true
			a.turn.constraints.ForbidMutation = true
		}
	}
	if inherited, ok := runtimepolicy.InheritedFromContext(ctx); ok && !a.readOnlyExecution {
		a.turn.constraints = mergeInheritedConstraints(a.turn.constraints, inherited.Constraints)
		if inherited.PlanReadOnly {
			a.turn.constraints.PlanModeReadOnly = true
			a.turn.constraints.ForbidMutation = true
		}
	} else if a.inheritedExec != nil && !a.readOnlyExecution {
		a.turn.constraints = mergeInheritedConstraints(a.turn.constraints, a.inheritedExec.Constraints)
		if a.inheritedExec.PlanReadOnly {
			a.turn.constraints.PlanModeReadOnly = true
			a.turn.constraints.ForbidMutation = true
		}
	}
	a.recordRebuildAuthorization()
	// Task 220 (P2), narrowed by tl1621: when the user's own words carry a
	// mutation ban (negated phrasing only — read-only wording no longer
	// binds), say so in the provider input. A silent guard reads as a
	// malfunction — the model cannot even tell the user through the blocked
	// talk tool, and the freeze then survives until the next unrelated user
	// message.
	if a.turn.constraints.ForbidMutation && !a.turn.constraints.PlanModeReadOnly {
		providerInput = readonlyTurnNotice() + providerInput
	}
	a.turn.engine = runtimepolicy.NewEngine(a.turn.constraints)
	a.rebuildTurnContract()
	// A cancelled/error turn leaves a provider-excluded recovery record at the
	// transcript tail. Fold its bounded facts into this new user turn exactly
	// once; the user's raw text remains the source above.
	a.ensureUnreplayableHistoryRecovery()
	providerInput = withInterruptedRecovery(providerInput, a.verifyInterruptedWrites(ctx, a.pendingInterruptedRecovery()))
	a.task.prepareScope(scoped, scope.ID)
	// tl2256/tl2355: take the pre-minted transcript id exactly once — the
	// TurnStarted frame (tl2355 userMessage), the announce-side identity and
	// the appended transcript row below must surface ONE id. Take-once: goal
	// continuation turns land here with an empty slot and mint fresh via
	// AddBatch below (their frames carry no id, matching the row).
	turnUserMessageID := TakeTurnUserMessageID(ctx)
	userCreatedAt := time.Now().UnixMilli()
	rawContent := rawInput
	if rawContent == "" {
		rawContent = a.turn.turnInput
	}
	// tl2355: ride the opening user message on TurnStarted so frontends render
	// the user's row the moment the turn starts (this chain has no admission
	// frame — synchronous inbox/bot/ACP turns and bare agent runs — so this is
	// the only turn_started that reaches the wire). Blank text keeps the
	// legacy payload-free frame. The controller admission chain (serve
	// submissions) suppresses this frame as a duplicate transition, its own
	// admission frame carries the payload there.
	startUserMessage := &event.TurnUserMessage{
		ID: turnUserMessageID, Role: string(provider.RoleUser), Content: rawContent, Timestamp: userCreatedAt,
	}
	if strings.TrimSpace(rawContent) == "" {
		startUserMessage = nil
	}
	a.svc.sink.Emit(event.Event{Kind: event.TurnStarted, UserMessage: startUserMessage})
	a.emitTurnPhase(event.TurnPhaseWorking)
	input = a.prepareProviderTurn(ctx, providerInput)
	// tl2017 (B leg)：回合间隙 flush 点②——新回合的 user 消息尚未落盘
	//（append 在其后），canonical 静默；上回合遗留的 parked fold 安装在此
	// 补落地（覆盖回合结束 flush 因并发 pass 在飞而回队的情形）。
	a.flushParkedFoldInstalls("turn-start")
	// tl2045 (计价半边)：本回合 start 相对上一回合尾 gap fold 安装点的时延
	// 读数落 compactmetrics（规格 §五 F「实测差值计价」，验收⑤）；无未消费
	// 安装戳时零成本返回。
	a.recordRangesGapFoldTurnStart()
	a.activeTurnCreatedAt.Store(userCreatedAt)
	userMessage := provider.Message{
		Role: provider.RoleUser, Origin: inputMessageOrigin(ctx), Content: input, RawContent: rawContent,
		Images: userImages(ctx), Audio: userAudio(ctx), Video: userVideo(ctx), VisionSummary: VisionSummaryFromContext(ctx), CreatedAt: userCreatedAt,
		// tl2256: the id the admission-time announce already carried (wire
		// `messageId`). Taken once above and shared with the TurnStarted frame
		// (tl2355): goal continuation turns land here with an empty slot and
		// mint fresh via AddBatch below. AddBatch keeps a preset id
		// (mintMessageIDs only fills empty), so live announce, ledger replay
		// and hydrate pages all surface this one identity.
		ID: turnUserMessageID,
	}
	a.appendPinnedRevisionAndUser(ctx, pinned, userMessage)

	// The loop fields join the classification computed above rather than
	// opening a second object: one turn, one turnRuntime. The zero values the
	// old literal spelled out are already there from the reset at the top.
	state = &a.turn
	state.seenTodoProgress = make(map[string]struct{})
	// tl1514: the loop breaker's steer-boost window keys off the consuming
	// step index; -1 = no steer consumed yet this turn.
	state.loopBreakerSteerStep = -1
	state.executorHandoff = a.executorHandoffGuard && strings.Contains(input, executorHandoffMarker)
	state.input = input
	state.budget = runBudget{started: time.Now()}
	state.todoProgress, state.trackingTodoProgress = a.canonicalTodoProgress()
	if a.task.ledger != nil {
		for _, sig := range a.task.ledger.SuccessfulProgressSignaturesSince(0) {
			state.seenTodoProgress[sig] = struct{}{}
		}
	}
	return rawInput, state
}

// runToolLoop owns the main tool-round budget and dispatches each streamed
// assistant turn into final-response or tool-round handling.
func (a *Agent) runToolLoop(ctx context.Context, state *turnRuntime) (runErr error) {
	defer func() { a.finishReadRun(runErr) }()
	releaseMCPListObserver := a.activateMCPListObserver()
	defer func() {
		a.recordReadonlySoftBudgetSample(state, runErr)
		releaseMCPListObserver()
	}()
	ctx = a.withAgentContext(ctx)
	truncatedRounds := 0
	for step := 0; state.runMaxSteps <= 0 || step < state.runMaxSteps || state.graceRound || state.recoveryGraceRound || state.incompleteReads.hasPending(); step++ {
		// 任务461-P9: the guidance injection point extends from the turn
		// boundary to THIS gap (工具执行完成→结果回灌). The host hook pulls the
		// durable queue's head into the steer queue here, and the consumeSteer
		// right below lands it in this very gap — the model sees it in the
		// next round's context, within one tool cycle. Only runs between
		// rounds (never inside a running tool); cancellation unwinds the loop
		// before the next gap, so the cancel/stop semantics are untouched.
		if a.toolRoundGap != nil {
			a.toolRoundGap()
		}
		// Consume a queued steer and persist it to the session so it
		// survives tab switches and history replay. The model sees it as
		// guidance (with a prefix), not a new task. One cache miss per
		// steer is unavoidable — the model must see the new instruction.
		// 任务870: frozen image attachments ride the injected user message
		// (same field a regular user turn embeds), so the very next provider
		// request carries them; admission is capability-gated upstream.
		if payload, itemID, ok := a.consumeSteer(); ok {
			// tl1611: the injected steer message carries a real wall clock.
			// The durable enqueue time (payload.At, tl1152 contract) outranks
			// the injection instant; the in-memory face has neither, so the
			// injection instant is the floor. Without it the persisted record
			// had CreatedAt=0 — history replay dropped the field (omitempty)
			// and every surface fell back to its own processing clock
			// (rebuild-moment bubbles, timestamp-less user rows).
			steerAt := payload.At
			if steerAt <= 0 {
				steerAt = time.Now().UnixMilli()
			}
			// tl1608: the steer_cache_key pair brackets the injection so the
			// log alone confirms or refutes "steer rewrites the prompt prefix
			// → provider cache invalidated → full prefill". Observation only.
			steerKeyBefore := a.logSteerCacheKeyBefore()
			// tl1669: the steer landing is a canonical write — it queues behind
			// an in-flight compaction instead of invalidating the pass's commit
			// CAS (the tl1648 consumeSteer gate already keeps the ENTRY queued
			// while the pass runs; this closes the window between dequeue and
			// landing).
			// tl2256 R4: mint once before the append — persisted row, live
			// event, ledger replay and the hydrate page share ONE steer
			// identity (local metadata only; folded out of every digest).
			steerMessageID := NewMessageID()
			// tl2680: persisted body = model-side composition; SteerDisplay pins
			// the user-authored slash form as local metadata so the replayed
			// notice renders the badge (模型侧展开、用户侧徽章).
			a.appendTurnMessage(ctx, provider.Message{
				Role: provider.RoleUser, Origin: provider.MessageOriginUser,
				Content: a.withTurnPreferences(midTurnSteerMessage(payload.Text)), RawContent: payload.Text,
				Images: payload.Images, CreatedAt: steerAt, ID: steerMessageID,
				SteerDisplay: payload.steerDisplay(),
			})

			a.logSteerCacheKeyAfter(steerKeyBefore)
			// tl2680: the event keeps the user-side slash face — the SteerCard
			// badge extractor's input contract and task 723's consume pairing
			// both compare against the queued display.
			a.svc.sink.Emit(event.Event{Kind: event.Steer, Text: payload.steerDisplay(), ItemID: itemID, MessageID: steerMessageID, At: steerAt})
			// tl1514 验收④: a fresh steer is the direction change the user just
			// asked for. The loop breaker's counting restarts here and its
			// threshold tightens to the ≤2-boundary window: if the next two tool
			// rounds are still the same shape with zero new evidence, the
			// breaker interrupts instead of letting a weak model ignore the
			// guidance for the rest of the turn.
			state.loopBreakerSig = ""
			state.loopBreakerStreak = 0
			state.loopBreakerSteerStep = step
			// Task 172 T2: a user steering mid-turn is the high-signal moment —
			// append one optional inbox mention to the correction round. The
			// shared cooldown consumed here keeps T1 from stacking onto the
			// same turn.
			a.maybeNudgeFeedbackSteer(state, payload.Text)
		} else if itemID != "" {
			// Loader failed after dequeue: durable entry stays for inspection
			// (unapplied path marks uncertain + pause via the notice sink).
			// tl1347: the loader may have carried the user's original body on
			// the payload (SteerBodyError); the literal covers the windows
			// where no body could be read (store error, empty envelope) so
			// the notice never presents a blank guidance.
			text := payload.Text
			if strings.TrimSpace(text) == "" {
				text = "(body load failed)"
			}
			a.RecordUnappliedSteer(text, itemID)
		}
		schemas := a.providerToolSchemas()
		prefixShape := a.capturePrefixShape(schemas)
		prevPrefixShape := a.sess.lastPrefixShape
		if !a.sess.haveLastPrefixShape {
			prevPrefixShape = prefixShape
		}
		// Drain reasons queued since the previous capture (compaction,
		// snip/prune, rewind, guardian merge) so CompareShape can attribute
		// any prefix change to the operation that actually caused it, instead
		// of a generic rewrite signal that also fires on local-only metadata
		// edits.
		contentReasons := a.sess.conversation.DrainContentRewriteReasons()

		// Prefix shape is captured once before sampling and frozen for the
		// whole attempt lifecycle — stream retries must not rewrite session
		// history mid-round, so the shape stays stable across body replays.
		streamed := a.streamWithSamplingRecovery(ctx, step+1)
		text, reasoning, signature, calls, responsesItems, serverSearch, usage := streamed.text, streamed.reasoning, streamed.signature, streamed.calls, streamed.responsesItems, streamed.serverSearch, streamed.usage
		partialCalls, err := streamed.partialCalls, streamed.err
		cacheDiagnostics := CompareShape(prevPrefixShape, prefixShape, usage, contentReasons)
		a.attachSessionContextDiagnostics(&cacheDiagnostics)
		if err != nil {
			quote := a.emitTurnUsage(usage, &cacheDiagnostics)
			a.observeRunBudget(state, usage, quote)
			// tl1562 G3: notice + structured log line share one surface.
			a.emitFinishReasonNotice(usage)
			// Task 110: first text-loop interrupt becomes a one-shot host
			// reminder so the model can pick a new path; a second hit pauses.
			if errors.Is(err, ErrModelTextRepeat) {
				if state.terminal.textRepeatNudges < 1 {
					state.terminal.textRepeatNudges++
					a.svc.sink.Emit(event.Event{
						Kind:   event.Notice,
						Level:  event.LevelInfo,
						Code:   event.NoticeCodeExecutorHandoff,
						Text:   "Your last answer repeated the same text in a loop. Continue with a different approach; do not restate what you already wrote.",
						Detail: "text repeat 1/1",
					})
					a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(
						"Your previous reply was interrupted because it repeated the same text. Continue the task with a new approach and do not repeat prior wording.",
					)))
					a.contextManager().ObserveUsage(usage)
					continue
				}
				a.recordInterruptedDisplay(text, reasoning, partialCalls, true, err, state.workDurationMs())
				// Task 244 B2: with the experiment on, a second strike injects a
				// bounded neutral "Continue." note instead of pausing — the note
				// carries no repetition wording, so the loop pattern is never
				// written back into the context (MiMo neutral-note semantics);
				// after maxLoopStreakNotes the pause below applies unchanged.
				if a.svc.loopStreakNote && state.terminal.loopStreakNotes < maxLoopStreakNotes {
					state.terminal.loopStreakNotes++
					a.svc.sink.Emit(event.Event{
						Kind:   event.Notice,
						Level:  event.LevelInfo,
						Code:   event.NoticeCodeExecutorHandoff,
						Text:   fmt.Sprintf("Loop-streak note %d/%d injected; the run continues without a pause (task 244 B2).", state.terminal.loopStreakNotes, maxLoopStreakNotes),
						Detail: "loop streak neutral note",
					})
					a.addHostGuidance(HostGeneratedUserMessage("Continue."))
					a.contextManager().ObserveUsage(usage)
					continue
				}
				return &RecoveryPauseError{
					Message:    "Stopped: the assistant repeated the same output. Completed work is kept; send \"continue\" to try a different approach.",
					StopReason: "text_repeat",
				}
			}
			// Exhausted stream retries (or a non-retryable error): persist one
			// bounded LocalOnly recovery record for the next real user message.
			// Intermediate failed attempts never wrote session state.
			a.recordInterruptedDisplay(text, reasoning, partialCalls, true, err, state.workDurationMs())
			// Task 317: the turn-level failure line closes the per-attempt
			// trail (waitSamplingRetry) so an incident can be grepped end to
			// end: final classification, then the session cache surface the
			// failed turn leaves behind (304 error-path rule). A cancellation
			// is the user's own action, not a provider failure — ClassifyRecovery
			// excludes it from recovery, so it must not be logged as one either.
			// tl1562 G2: the line moved into logTurnProviderFailure so it also
			// names the session and reconciles the local view against the
			// provider usage on the same line.
			if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				a.logTurnProviderFailure(err, usage)
			}
			// A broken provider stream can otherwise look like a silent hang
			// followed only by the generic interrupted-turn notice (#9560).
			if code, msg := streamInterruptNotice(err); msg != "" {
				a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Code: code, Text: msg})
			}
			return err
		}
		a.sess.lastPrefixShape = prefixShape
		a.sess.haveLastPrefixShape = true
		quote := a.emitTurnUsage(usage, &cacheDiagnostics)
		a.observeRunBudget(state, usage, quote)
		// tl1562 G3: notice + structured log line share one surface.
		a.emitFinishReasonNotice(usage)

		// Commit boundary: only a clean terminal attempt reaches here.
		// A server-side output-limit truncation (finish_reason="length", e.g.
		// MiMo's 128K cap vs DeepSeek's 384K) ends the SSE stream cleanly, so
		// the assembled tool calls are committed even when the stream cut one
		// off mid-arguments. The stored fragment is illegal JSON, and the next
		// request replays it inside the assistant message — strict
		// OpenAI-compatible backends (MiMo) reject the whole body with
		// HTTP 400 "Invalid request parameters" (#9566). Repair the arguments
		// before the commit so the replayed body stays legal.
		calls = repairTruncatedToolCallArgs(calls)
		// tl-1166 C (fallback): once B's single continuation reminder is spent,
		// a further reasoning-only final is converted into a visible body that
		// carries BOTH thinking segments (the original turn's and the
		// continuation round's, chronological order) — B failing must not cost
		// the user the only answer they can see. Shape-gated: a round with tool
		// calls / Responses items / server search did real work and is never
		// rewritten.
		if reasoningOnlyFinalShape(text, reasoning, calls, responsesItems, serverSearch) {
			if synthesized, ok := a.maybeSynthesizeReasoningOnlyDisplay(state, text, reasoning); ok {
				text = synthesized
			}
		}
		// Keep reasoning_content on the assistant turn for display and session
		// archive. Most OpenAI-compatible backends do not replay it; providers
		// with an explicit round-trip contract retain the raw provider text.
		calls = a.withPreviewFileDiffs(ctx, calls)
		// tl1669: the assistant round is the turn's own canonical write — it
		// queues behind an in-flight compaction (the 18:30/20:34 incident
		// shape: the round landed while the compression was still running and
		// burned the whole pass). The turn pauses here and continues by itself
		// once the pass settles (US1).
		a.appendTurnMessage(ctx, provider.Message{
			Role:               provider.RoleAssistant,
			Content:            text,
			ReasoningContent:   reasoning,
			ReasoningSignature: signature,
			ReasoningID:        streamed.reasoningID,
			ReasoningStatus:    streamed.reasoningStatus,
			ReasoningState:     streamed.reasoningState,
			ThinkingBlocks:     streamed.thinkingBlocks,
			ToolCalls:          calls,
			ResponsesItems:     responsesItems,
			ServerSearch:       serverSearch,
			WorkDurationMs:     state.workDurationMs(),
		})

		if len(calls) == 0 {
			cont, ferr := a.handleFinalResponse(ctx, state, text, reasoning, usage, responsesItems, serverSearch)
			if !cont {
				return ferr
			}
			continue
		}

		if usage != nil && usage.FinishReason == "length" {
			truncatedRounds++
			if err := a.recordTruncatedToolResults(ctx, calls); err != nil {
				return err
			}
			if truncatedRounds > maxStreamRecoveries {
				return fmt.Errorf("tool arguments remained truncated after three recovery rounds")
			}
			continue
		}
		truncatedRounds = 0

		// Invariant: executeBatch only ever receives tool calls from a
		// committed sampling attempt (clean terminal + response intercept).
		mark := 0
		if a.task.ledger != nil {
			mark = a.task.ledger.Len()
		}
		cont, terr := a.handleToolRound(ctx, state, step, text, reasoning, calls, usage)
		if !cont {
			return terr
		}
		// tl1514 面二: the in-running loop breaker judges at every tool-round
		// boundary — the same seam 任务461-P9's guidance gap fires on. A run of
		// same-shape rounds with zero new host evidence trips the breaker and
		// interrupts the turn with a visible cause (the steer case tightens the
		// window to ≤2 boundaries). ctx cancellation owns the exit when it has
		// fired; the breaker never fights the stop ladder.
		if pause := a.loopBreakerCheck(ctx, state, step, calls, mark); pause != nil {
			return pause
		}
	}
	// Only reached when a positive maxSteps guard is configured. The work so far
	// is already in the session, so the user can just send another message to pick
	// up where it left off.
	return a.gracePause(state)
}

func (a *Agent) emitProtocolRetry(attempt int, hasFallback bool) {
	maxAttempts := 1
	if hasFallback {
		maxAttempts = 2
	}
	a.svc.sink.Emit(event.Event{
		Kind: event.Retrying, RetryAttempt: attempt, RetryMax: maxAttempts,
		RetryScope: event.RetryScopeProtocol,
	})
}

func (a *Agent) emitStreamAttempt(id string, action event.StreamAttemptAction, attempt int, reason string, err error) {
	if reason == "" && err != nil {
		reason = provider.StreamInterruptReason(err)
	}
	a.svc.sink.Emit(event.Event{
		Kind: event.StreamAttempt,
		StreamAttempt: event.StreamAttemptInfo{
			ID: id, Action: action, Attempt: attempt, Max: maxSamplingAttempts, Reason: reason,
		},
	})
}

func newStreamAttemptID(attempt int) string {
	// Host-local only: never persisted, never sent to the model.
	return fmt.Sprintf("sa-%d-%d", attempt, time.Now().UnixNano())
}

// streamRetrySleep is the body-retry backoff. Tests replace it with a no-op so
// recovery suites stay fast while production keeps the Codex-shaped delays.
var streamRetrySleep = sleepStreamRetryBackoff

// sleepStreamRetryBackoff waits ~0.5s, 1s, 2s, 4s, 8s with small jitter.
// Returns false when ctx is cancelled during the wait.
func sleepStreamRetryBackoff(ctx context.Context, attempt int) bool {
	return recoverySleep(ctx, time.Duration(1<<min(max(attempt-1, 0), 2))*2*time.Second)
}

var recoverySleep = sleepRecovery

func sleepRecovery(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// handleFinalResponse processes a no-tool assistant turn: recovery pause,
// readiness boundary, empty-final retry, executor handoff nudge, steer drain,
// and final compaction. cont=true continues the tool loop; cont=false returns
// err from Run (err may be nil for a clean final answer).
// responsesItems/serverSearch ride along so the tl-1166 reasoning-only branch
// can prove the round did NO structured work before injecting anything.
func (a *Agent) handleFinalResponse(ctx context.Context, state *turnRuntime, text, reasoning string, usage *provider.Usage, responsesItems []json.RawMessage, serverSearch []provider.ServerSearchCall) (cont bool, err error) {
	if a.readPipelineActive() {
		instruction, pause := a.readContinuation(true)
		if pause != nil {
			// The legacy twin observes the same usage before returning its
			// pause; skipping it here would drop the final round's accounting.
			a.contextManager().ObserveUsage(usage)
			return false, pause
		}
		if instruction != "" {
			a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(instruction)))
			return true, nil
		}
	}
	// A partial read is a host-owned protocol state, not advisory prose. Refuse
	// a candidate final before every ordinary readiness/validator path so a
	// model cannot silently answer from the visible prefix alone.
	if instruction, pause := a.legacyReadFinal(state); pause != nil {
		a.contextManager().ObserveUsage(usage)
		return false, pause
	} else if instruction != "" {
		a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(instruction)))
		a.emitIncompleteReadNotice(
			event.NoticeCodeReadContinuationRequired,
			i18n.M.IncompleteReadFinishBlocked,
			"final answer blocked pending read continuation",
		)
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	// Recovery finalization produced a summary. Keep it in the session,
	// but still pause so Goal auto-continue cannot open another Run with
	// a fresh finalization round. turn_done reports recovery_paused.
	if state.recoveryGraceRound {
		a.contextManager().ObserveUsage(usage)
		reason := ""
		if ctrl := a.recoveryEpisodeControl(); ctrl != nil {
			_, _ = ctrl.ConsumeFinalization(a.recovery.taskID)
		}
		return false, &RecoveryPauseError{
			Message:    "Automatic retries paused. Reasonix stopped repeated attempts and kept completed work. Send \"continue\" to start a fresh attempt, or add instructions to change direction.",
			StopReason: reason,
		}
	}
	// Task 286 (upstream #10721): a fixed provider safety-rejection sentence
	// delivered over the normal content stream is not an answer. It used to
	// fall through as a visible final answer and end the turn silently — no
	// recognition, no retry, no notice. Recognize it BEFORE the readiness /
	// grace / empty-final paths (they would all happily deliver it), emit a
	// searchable notice, and end as an error once the recovery ladder is
	// exhausted. The counter is independent of emptyFinalBlocks (different
	// cause, different ceiling), and the pending rejection template itself is
	// never committed as the model's reply.
	//
	// Task 1314 turned the single generic replay into a two-round ladder
	// (hard cap maxRejectedRecoveryRounds = 2, no third replay exists):
	// rejection #1 injects a rewrite instruction (shorter + de-sensitized +
	// paraphrased), rejection #2 injects the degrade fallback (full content
	// into a workspace file, reply body reduced to a progress summary), and
	// rejection #3 ends the run — the 2026-10-31 incident showed the old
	// same-content replay loop stalling 1.5h against a fixed provider filter.
	if isKnownProviderRejection(text) {
		state.terminal.rejectedTemplateBlocks++
		// tl1742 side-channel capture: arm/extend the pending case file for
		// this rejection (A context digest + B rejected reply + C instruction
		// + metadata). Strictly passive — failures never reach this ladder.
		a.captureProviderRejection(state, text, usage)
		providerName := ""
		if dest := a.providerForRequest(); dest != nil {
			providerName = dest.Name()
		}
		a.svc.sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelWarn,
			Code:   event.NoticeCodeProviderRejection,
			Text:   providerRejectionNotice(),
			Detail: providerRejectionDetail(providerName, strings.TrimSpace(text)),
		})
		if state.terminal.rejectedTemplateBlocks > maxRejectedRecoveryRounds {
			// tl1742: flush the pending case (outcome=exhausted) before the
			// terminal error — a capped-out ladder is exactly the case worth
			// analyzing later.
			a.closeRejectionCaptureExhausted(state)
			return false, fmt.Errorf("provider rejected the request with a fixed safety sentence %d times; the rewrite replay and the file-dump fallback replay were both rejected too, so the answer was not delivered. Next: send a new request with the sensitive wording removed or the task split into smaller pieces", state.terminal.rejectedTemplateBlocks)
		}
		stage := state.terminal.rejectedTemplateBlocks
		recoveryMsg := providerRejectionRewriteMessage()
		recoveryCode := event.NoticeCodeProviderRejectionRewrite
		recoveryText := providerRejectionRewriteNotice()
		if stage >= 2 {
			recoveryMsg = providerRejectionDegradeMessage()
			recoveryCode = event.NoticeCodeProviderRejectionDegrade
			recoveryText = providerRejectionDegradeNotice()
		}
		a.svc.sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelInfo,
			Code:   recoveryCode,
			Text:   recoveryText,
			Detail: providerRejectionStageDetail(stage),
		})
		a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(recoveryMsg)))
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	// tl1742: a final that is NOT a rejection closes a pending rejection case
	// with its D segment (the rewritten reply that got through). Placed before
	// the malformed-markup branch so even a shape-broken recovery final still
	// lands its content in the case file.
	a.closeRejectionCaptureOnRecoveredFinal(state, text)
	// tl1707 (external issue #103): bare tool-call markup in the visible text
	// of a ZERO-tool-call round — the model believed it had called tools, but
	// nothing arrived through the structured channel and nothing was executed.
	// A round in this shape reports normal progress and ends the turn, so an
	// unattended run stops silently with no tool results to continue from.
	// Detection scans outside fenced code blocks and inline code spans, so
	// markup shown as an example cannot trip it. Same bounded-ladder
	// discipline as the rejection ladder above: one detection notice always,
	// one re-ask round at most, and the second malformed round recovers
	// nothing — never a loop.
	if tags := detectMalformedToolCallText(text); len(tags) > 0 {
		providerName := ""
		if dest := a.providerForRequest(); dest != nil {
			providerName = dest.Name()
		}
		a.svc.sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelWarn,
			Code:   event.NoticeCodeMalformedToolCall,
			Text:   malformedToolCallNotice(),
			Detail: malformedToolCallDetail(tags, providerName),
		})
		if state.terminal.malformedToolCallRecoveries < maxMalformedToolCallRecoveries {
			state.terminal.malformedToolCallRecoveries++
			a.svc.sink.Emit(event.Event{
				Kind:   event.Notice,
				Level:  event.LevelInfo,
				Code:   event.NoticeCodeMalformedToolCallRetry,
				Text:   malformedToolCallRetryNotice(),
				Detail: malformedToolCallStageDetail(state.terminal.malformedToolCallRecoveries),
			})
			a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(malformedToolCallRetryMessage())))
			a.contextManager().ObserveUsage(usage)
			return true, nil
		}
		// Budget spent: the detection notice above is the user-visible face of
		// the stop (never silent); the turn now ends as an ordinary final.
	}
	readiness := a.finalReadinessCheckFor()
	if state.graceRound && (readiness.reason != "" || !hasVisibleFinalAnswer(text)) {
		a.contextManager().ObserveUsage(usage)
		return false, a.gracePause(state)
	}
	if state.graceRound {
		// Explicit max_steps and spend budgets are user-selected boundaries.
		// Preserve the summary, then return a resumable pause so Goal does not
		// immediately open another Run and silently bypass the chosen limit.
		//
		// An unattended run has nobody to answer that pause, so it answers for
		// itself: keep working under the run's own runtime budget instead of
		// stopping with the work half done. Bounded, because landing here every
		// round means the run is not progressing and should stop for real.
		if a.autopilot && state.terminal.autopilotGraceTurns < maxAutopilotGraceTurns {
			state.terminal.autopilotGraceTurns++
			a.svc.sink.Emit(event.Event{
				Kind:   event.Notice,
				Level:  event.LevelInfo,
				Code:   event.NoticeCodeReadinessAdvisory,
				Text:   autopilotGraceContinuationNotice(),
				Detail: fmt.Sprintf("continue %d/%d", state.terminal.autopilotGraceTurns, maxAutopilotGraceTurns),
			})
			a.contextManager().ObserveUsage(usage)
			return true, nil
		}
		a.contextManager().ObserveUsage(usage)
		return false, a.gracePause(state)
	}
	if readiness.reason != "" {
		// Standard ends with its answer/quality summary. Delivery and Goal hand
		// the structured gap to the controller, which exposes an explicit recovery
		// action or lets the Goal FSM decide whether to continue.
		switch {
		case a.readinessPauseActive(readiness):
			// Task 117 P1 (opt-in): spend a bounded, transcript-visible catch-up
			// round naming the missing evidence before handing the user a
			// recovery card. Off by default - upstream ends the run on the first
			// unsatisfied delivery answer, and that remains the default contract.
			// The round is a host-generated user message, never a hidden model
			// message, so the transcript shows exactly what was asked for.
			if a.readinessCatchUp && state.terminal.readinessCatchUps < a.readinessCatchUpLimit {
				state.terminal.readinessCatchUps++
				event.RecordReadinessAudit(a.svc.sink, readiness.audit(evidence.ReadinessAdvised, a.turn.readinessRecovered))
				a.pending.finalReadinessRecovery = true
				a.persistFinalReadinessRecovery(readiness.missingIDs())
				a.svc.sink.Emit(event.Event{
					Kind:   event.Notice,
					Level:  event.LevelInfo,
					Code:   event.NoticeCodeReadinessAdvisory,
					Text:   readinessCatchUpNotice(),
					Detail: fmt.Sprintf("catch-up %d/%d: %s", state.terminal.readinessCatchUps, a.readinessCatchUpLimit, readinessAdvisoryDetail(readiness.missingIDs())),
				})
				a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(readinessAdvisoryRetryMessage(readiness.missingIDs()))))
				a.contextManager().ObserveUsage(usage)
				return true, nil
			}
			event.RecordReadinessAudit(a.svc.sink, readiness.audit(evidence.ReadinessErrored, false))
			a.pending.finalReadinessRecovery = true
			a.persistFinalReadinessRecovery(readiness.missingIDs())
			gaps := a.readinessOperationGaps()
			reason := readiness.reason
			if named := describeReadinessGaps(gaps); named != "" {
				reason += "; " + named
			}
			return false, &FinalReadinessError{
				Attempts:          1,
				Reason:            reason,
				Missing:           readiness.missingIDs(),
				ContinuationClass: readiness.continuationClass(),
				ProgressKey:       readiness.progressSignature(),
				Operations:        gaps,
			}
		case a.unattendedReadinessAdvisory(readiness):
			// Nobody is watching, so the run keeps going - but the gap is reported,
			// persisted and handed to the next turn rather than silently allowed.
			event.RecordReadinessAudit(a.svc.sink, readiness.audit(evidence.ReadinessAdvised, a.turn.readinessRecovered))
			a.pending.finalReadinessRecovery = true
			a.persistFinalReadinessRecovery(readiness.missingIDs())
			a.svc.sink.Emit(event.Event{
				Kind:   event.Notice,
				Level:  event.LevelInfo,
				Code:   event.NoticeCodeReadinessAdvisory,
				Text:   readinessAdvisoryNotice(),
				Detail: readinessAdvisoryDetail(readiness.missingIDs()),
			})
			// Advising is not enough on its own: reporting the gap and then ending
			// the turn still stops the run, which is what the user sees. Open
			// another turn with the gaps named, bounded so a real gap cannot spin.
			if state.terminal.readinessAdvisories < maxReadinessAdvisories {
				state.terminal.readinessAdvisories++
				a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(readinessAdvisoryRetryMessage(readiness.missingIDs()))))
				a.contextManager().ObserveUsage(usage)
				return true, nil
			}
		default:
			event.RecordReadinessAudit(a.svc.sink, readiness.audit(evidence.ReadinessAllowed, a.turn.readinessRecovered))
		}
	} else if state.terminal.readinessCatchUps > 0 && a.pending.finalReadinessRecovery {
		// Task 117 P1: the catch-up round closed the contract it was opened for,
		// so this turn is not unfinished after all. Clearing the pending bit - and
		// its durable marker - matters: without it a recovered turn looks exactly
		// like the paused turn the catch-up exists to avoid, and the recovery card
		// would offer to rescue work that already landed.
		a.pending.finalReadinessRecovery = false
		if a.sess.conversation != nil {
			a.sess.conversation.ConsumeFinalReadinessRecovery()
		}
	}
	// Task 118 (opt-in): a plan written without delegating any read-only
	// investigation can only restate the visible prefix. Ask once for the
	// investigation - or for the list of areas deliberately left unread - then
	// let the plan land. The gate adds a step, never a wall.
	if a.planResearchGateActive() && !a.dispatchedReadOnlyResearch() &&
		state.terminal.planResearchNudges < a.planResearchGateLimit {
		state.terminal.planResearchNudges++
		a.svc.sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelInfo,
			Code:   event.NoticeCodeReadinessAdvisory,
			Text:   planResearchNudgeNotice(),
			Detail: fmt.Sprintf("plan research gate %d/%d", state.terminal.planResearchNudges, a.planResearchGateLimit),
		})
		a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(planResearchNudgeMessage())))
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	if !hasVisibleFinalAnswer(text) {
		// tl-1166 B (primary repair): the model ended with ONLY reasoning —
		// the visible answer is empty while minutes of thinking carry the
		// actual answer. Inject ONE host reminder (established
		// HostGeneratedUserMessage channel) asking for a direct answer; the
		// reasoning stays durable on the committed assistant message. Plan A
		// (auto-retry the whole round via the empty-result判空 + retry
		// whitelist) is REJECTED by design (user ruling 2026-10-26) and must
		// not be reinstated here: reasoning is an attempt-level buffer that is
		// NOT durable until the commit boundary, so a full-round retry would
		// discard everything the model thought (5+ minutes of tokens and wall
		// clock) and the fresh round may reason-only again. B keeps the
		// thinking in history and pays one bounded continuation instead.
		if reasoningOnlyFinalShape(text, reasoning, nil, responsesItems, serverSearch) &&
			a.maybeInjectReasoningOnlyContinuation(state, reasoning, usage) {
			return true, nil
		}
		// Harness-style termination accepts a reasoning-only clean stop. Only
		// explicit internal callers that require visible output retain the
		// bounded synthetic retry below. A truly empty response is classified
		// before this function and retried with the frozen provider request.
		if a.requireVisibleFinal {
			state.terminal.emptyFinalBlocks++
			if state.terminal.emptyFinalBlocks >= maxEmptyFinalBlocks {
				return false, fmt.Errorf("model finished without a visible final answer %d times", state.terminal.emptyFinalBlocks)
			}
			a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Code: event.NoticeCodeEmptyFinal, Text: emptyFinalNotice(), Detail: emptyFinalNoticeDetail(a.providerForRequest().Name(), usage, len(reasoning))})
			a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(emptyFinalRetryMessage())))
			a.contextManager().ObserveUsage(usage)
			return true, nil
		}
	}
	if a.hostContinuationEnabled(ctx) && state.executorHandoff && !state.usedAnyTool && state.terminal.handoffNudges < maxExecutorHandoffNudges && shouldNudgeExecutorHandoff(state.input, text) {
		state.terminal.handoffNudges++
		a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Code: event.NoticeCodeExecutorHandoff, Text: executorHandoffNoticeText(), Detail: "executor answered without taking any action; nudging it to use its tools"})
		a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(executorHandoffRetryMessage())))
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	if a.continueStandardTodo(ctx, state) {
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	// The model announced the next step and stopped. Neither the executor-handoff
	// path (marker-scoped) nor the todo path (no todos here) catches it, so nudge
	// once before accepting this as a final answer (#6 P0-c, task 117).
	if a.stalledIntentNudgeEnabled(ctx) && state.terminal.intentNudges < a.stalledIntentNudgeCap() && shouldNudgeStalledIntent(text) {
		state.terminal.intentNudges++
		// 任务 1069：notice code 独立化——stalled-intent 提醒不再与
		// executor-handoff（run_loop 279/300/682 三处不变）复用同一 code，
		// 日志/前端可单独检索 stalled_intent。
		a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Code: event.NoticeCodeStalledIntent,
			Text: executorHandoffNoticeText(), Detail: "model announced the next step without taking it; nudged once"})
		a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(stalledIntentRetryMessage())))
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	if readiness.applies || a.turn.readinessRecovered {
		event.RecordReadinessAudit(a.svc.sink, readiness.audit(evidence.ReadinessAllowed, a.turn.readinessRecovered))
	}
	a.emitTurnShadows(a.turn.turnInput)
	if !a.closeSteerIntakeIfIdle() {
		return true, nil
	}
	// Task 530: a clean closure with settled-but-unanswered require_reply
	// cross-session mail injects ONE visible reply reminder round (mailbox
	// state decides; MarkNotified keeps it once per mail). An owed reply
	// outranks the feedback invitation for the extra round.
	if a.maybeNudgeCollabReply(state) {
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	// Task 172 T1: the turn reached a clean final answer with steer intake
	// closed — this is "AI completed work". Append ONE feedback-inbox
	// invitation round; the per-turn cap plus the shared cooldown make the
	// invitation turn itself unable to ask again (anti-loop gates 1+2).
	if a.maybeNudgeFeedbackCompletion(state, state.input) {
		a.contextManager().ObserveUsage(usage)
		return true, nil
	}
	// A final-answer turn skips compaction, so a large context
	// carries into the next turn un-folded and can overflow the model window.
	// No-op below the trigger, so normal turns keep their warm cache.
	a.contextManager().ObserveUsage(usage)
	return false, nil // model gave a final answer
}

// handleToolRound executes a tool batch, persists tool messages, handles
// cancellation, todo stall tracking, recovery finalization pause, and the
// max-steps grace round. cont=true continues the tool loop; cont=false returns
// err from Run.
// repairTruncatedToolCallArgs rewrites tool-call arguments that are not valid
// JSON before the assistant message is committed to the session. A
// server-side output-limit truncation (finish_reason="length") ends the SSE
// stream cleanly, so a tool_call cut off mid-arguments is assembled and
// committed verbatim; replaying that assistant message sends an illegal JSON
// fragment in the request body, which strict OpenAI-compatible backends (MiMo)
// reject with HTTP 400 "Invalid request parameters" (#9566). Rewriting the
// fragment to `{}` keeps the body legal: the tool then fails with a normal
// missing-parameter error result and the model can retry or the user can
// switch models, instead of every continuation failing with a malformed-body
// 400. Calls whose arguments are already valid (the overwhelmingly common
// case) are returned unchanged.
// repairTruncatedToolCallArgs rewrites tool-call arguments that are not valid
// JSON because the stream was cut mid-arguments, so a tool_call cut off
// mid-arguments still runs with the intent the model produced instead of a
// 400. Arguments that are structurally complete but invalid (a mid-token
// syntax error the model must correct) are left untouched so the host
// validation contract reports them verbatim.
//
// 任务 930: empty (or whitespace-only) arguments are normalized to "{}"
// before the assistant message is committed. All-optional tools such as wait
// legally emit arguments:"" from the model, and committing the empty string
// writes it into BOTH persistence layers (main jsonl and events.jsonl replay
// the same session messages), where the transcript gate rejected it on every
// later request — a permanent session poison pill once the call had executed.
// "{}" is the same no-argument call; the executed intent is unchanged.
func repairTruncatedToolCallArgs(calls []provider.ToolCall) []provider.ToolCall {
	for i := range calls {
		if strings.TrimSpace(calls[i].Arguments) == "" {
			calls[i].Arguments = "{}"
			continue
		}
		if json.Valid([]byte(calls[i].Arguments)) {
			continue
		}
		if repaired, ok := closeTruncatedJSON(calls[i].Arguments); ok {
			calls[i].Arguments = repaired
		}
	}
	return calls
}

// closeTruncatedJSON closes an unterminated string and any open brackets left
// by a truncated stream, dropping a dangling trailing comma first. It returns
// ok=false when the payload is structurally complete but invalid — a
// model-side syntax error rather than a truncation — so the caller leaves it
// for the host validation contract to report instead of guessing intent.
func closeTruncatedJSON(s string) (string, bool) {
	var brackets []byte
	inStr := false
	escaped := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inStr = false
			}
			continue
		}
		switch c {
		case '"':
			inStr = true
		case '{', '[':
			brackets = append(brackets, c)
		case '}', ']':
			want := byte('}')
			if c == ']' {
				want = '['
			}
			if len(brackets) == 0 || brackets[len(brackets)-1] != want {
				return "", false
			}
			brackets = brackets[:len(brackets)-1]
		}
	}
	trimmed := strings.TrimRight(s, " \t\r\n")
	if !inStr && strings.HasSuffix(trimmed, ",") {
		// A dangling trailing comma appears both when the stream cut right
		// after a pair and when the model emitted one before closing; dropping
		// it lets the bracket closure produce a valid object either way.
		trimmed = strings.TrimRight(trimmed[:len(trimmed)-1], " \t\r\n")
	}
	var tail []byte
	if inStr {
		if escaped {
			tail = append(tail, '\\')
		}
		tail = append(tail, '"')
	}
	for j := len(brackets) - 1; j >= 0; j-- {
		if brackets[j] == '{' {
			tail = append(tail, '}')
		} else {
			tail = append(tail, ']')
		}
	}
	if len(tail) == 0 {
		return "", false
	}
	candidate := trimmed + string(tail)
	if !json.Valid([]byte(candidate)) {
		return "", false
	}
	return candidate, true
}

func (a *Agent) handleToolRound(ctx context.Context, state *turnRuntime, step int, text, reasoning string, calls []provider.ToolCall, usage *provider.Usage) (cont bool, err error) {
	state.terminal.emptyFinalBlocks = 0
	// Task 286: like emptyFinalBlocks, the rejection budget is per consecutive
	// streak — new tool work starts a fresh streak; a pure replay round (no
	// tools) keeps counting, which is exactly the one-retry bound.
	state.terminal.rejectedTemplateBlocks = 0
	state.usedAnyTool = true
	unavailableContextTools := a.unavailableContextualToolCalls(ctx, calls)
	if len(unavailableContextTools) > 0 && state.terminal.contextToolRepairs > 0 {
		// Second violation ends the batch: every call is paired, none executes,
		// and same-turn answer text cannot bypass — it predates the host error.
		msg := fmt.Sprintf("blocked: context-unavailable tools were called again after the repair instruction: %s", strings.Join(unavailableContextTools, ", "))
		a.pairUnexecutedGraceCalls(ctx, calls, msg)
		a.contextManager().ObserveUsage(usage)
		return false, &CompletionUncertainError{
			Cause:  CompletionUncertainContextTool,
			Detail: strings.Join(unavailableContextTools, ", "),
		}
	}

	boundaryFinalizer := a.allowsBoundaryTurnFinalizer(ctx, state, calls)
	if boundaryErr, stop := a.stopUnexecutedBoundaryCalls(ctx, state, calls, usage); stop {
		return false, boundaryErr
	}

	receiptMark := 0
	if a.task.ledger != nil {
		receiptMark = a.task.ledger.Len()
	}
	batch := a.executeBatch(ctx, state, calls)
	if batch.err != nil {
		// Any completed results are already stored; a failed durability barrier
		// prevents starting the next tool.
		return false, batch.err
	}
	if cont, boundaryErr, handled := a.resolveIncompleteReadToolRoundBoundary(ctx, state, usage); handled {
		return cont, boundaryErr
	}
	if a.successfulTurnFinalizer(ctx, calls, batch) {
		// submit_plan is the planner's data-bearing final answer. Its paired tool
		// result is stored, so another acknowledgement adds no host value and can
		// turn a valid bounded plan into a max-steps pause.
		a.contextManager().ObserveUsage(usage)
		return false, nil
	}
	if boundaryFinalizer {
		// The one allowed boundary finalizer ran but was rejected or blocked.
		// Preserve the one-grace-round contract instead of opening an unbounded
		// loop of malformed terminal submissions.
		a.contextManager().ObserveUsage(usage)
		return false, a.gracePause(state)
	}
	if len(unavailableContextTools) > 0 {
		// First violation: legal tools already ran once. Co-streamed answer
		// text cannot skip repair; only a later clean round may validate.
		state.terminal.contextToolRepairs++
		nudge := fmt.Sprintf("The following tools are unavailable in the current workflow phase: %s. Do not call them again. Respond to the user's request with visible answer text now; call a different tool only if it is still needed to complete the request.", strings.Join(unavailableContextTools, ", "))
		a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(nudge)))
	}
	a.trackTodoProgress(ctx, state, receiptMark)

	// The prompt only grows from here; compact before the next turn so it
	// stays within the model's window.
	a.contextManager().ObserveUsage(usage)

	// When Auto recovery exhausts its Episode budget, offer exactly one
	// summarize-only finalization round. Successful summary ends cleanly;
	// further tool calls surface RecoveryPauseError.
	if batch.recoveryStopTurn && !state.recoveryGraceRound {
		state.recoveryGraceRound = true
		if ctrl := a.recoveryEpisodeControl(); ctrl != nil {
			ctrl.MarkFinalizationOffered(a.recovery.taskID)
		}
		nudge := "Auto recovery has reached its limit for this turn. Do not call any more tools. Summarize what was completed, what failed, and what the user should do next. The user can continue in the next message."
		a.addHostGuidance(HostGeneratedUserMessage(a.withTurnPreferences(nudge)))
		return true, nil
	}

	// Spend is checked before rounds: it is the axis a runaway is actually
	// reported in, so on the turns both would catch it should be the one named.
	if axis, detail := a.task.budget.exceeded(a.taskBudgetLimit(ctx)); axis != "" {
		if state.incompleteReads.hasPending() {
			return false, &IncompleteReadError{Reason: fmt.Sprintf("the %s budget ended while a required read_file continuation was still pending: %s", axis, detail)}
		}
		a.armFinalizationRound(ctx, state, landCause{kind: "task_budget", axis: axis, detail: detail})
		return true, nil
	}
	// A bounded read-recovery sequence is a correctness repair, so it may use
	// extra tool rounds beyond max_steps. Hard spend budgets above still win.
	if state.incompleteReads.hasPending() {
		return true, nil
	}
	if state.runMaxSteps > 0 && step+1 >= state.runMaxSteps {
		a.armFinalizationRound(ctx, state, landCause{kind: "max_steps", detail: fmt.Sprintf(
			"budget (%s=%d) exhausted: one grace round to finalize", state.runMaxStepsKey, state.runMaxSteps)})
	}
	return true, nil
}

func (a *Agent) pairUnexecutedGraceCalls(ctx context.Context, calls []provider.ToolCall, msg string) {
	for _, call := range calls {
		// tl1669: canonical write → the compaction-await funnel.
		a.appendTurnMessage(ctx, provider.Message{Role: provider.RoleTool, Content: msg, ToolCallID: call.ID, Name: call.Name})
	}
}

func (a *Agent) unavailableContextualToolCalls(ctx context.Context, calls []provider.ToolCall) []string {
	if len(calls) == 0 {
		return nil
	}
	if a == nil || a.svc.tools == nil {
		return nil
	}
	names := make([]string, 0, len(calls))
	seen := make(map[string]struct{}, len(calls))
	for _, call := range calls {
		t, canonical, ambiguous := a.svc.tools.ResolveCall(call.Name)
		if t == nil || len(ambiguous) > 0 {
			continue
		}
		contextual, ok := t.(tool.ContextualTool)
		if !ok || contextual.ProviderVisible(ctx) {
			continue
		}
		if _, ok := seen[canonical]; ok {
			continue
		}
		seen[canonical] = struct{}{}
		names = append(names, canonical)
	}
	return names
}
