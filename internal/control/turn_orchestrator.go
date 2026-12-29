package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/jobs"
	"reasonix/internal/provider"
	"reasonix/internal/skill"
	"reasonix/internal/textutil"
	"reasonix/internal/tool"
)

// turnOrchestrator owns foreground turn execution while Controller keeps the
// public ports, run-state guard, and session-scoped dependencies.
type turnOrchestrator struct {
	c *Controller
}

type orchestratedTurn struct {
	input            string
	raw              string
	imageRefs        string
	userImages       []string
	userAudio        []string // task 1008: resolved with the images, same @-reference line
	userVideo        []string // tl1767: resolved with the images/audio, same @-reference line
	imageCandidates  []string
	imagesResolved   bool
	display          string
	editedOriginal   string
	synthetic        bool
	goalContinuation *goalContinuationSnapshot
}

func newTurnOrchestrator(c *Controller) *turnOrchestrator {
	return &turnOrchestrator{c: c}
}

func (o *turnOrchestrator) runTurnWithRawDisplay(ctx context.Context, input, raw, display string) error {
	// tl1460: this entry bypasses continueGoal, so the default stop review
	// hooks at its clean end. tl2462 常开收口：runStopReviewContinuations 对
	// 普通会话恒让位（StandardFlow 续跑引擎恒在位，两引擎绝不交错）——本
	// 调用恒返回 nil；Goal/synthetic/errored 出口的既有路径不变。
	err := o.runOrchestratedTurn(ctx, orchestratedTurn{input: input, raw: raw, display: display})
	if err != nil {
		return err
	}
	return o.runStopReviewContinuations(ctx, nil)
}

func (o *turnOrchestrator) runTurnWithImageRefsRawDisplay(ctx context.Context, input, raw, imageRefs, display string) error {
	return o.runOrchestratedTurn(ctx, orchestratedTurn{input: input, raw: raw, imageRefs: imageRefs, display: display})
}

func (o *turnOrchestrator) runSyntheticTurnWithRawDisplay(ctx context.Context, input, raw, display string) error {
	return o.runOrchestratedTurn(ctx, orchestratedTurn{input: input, raw: raw, display: display, synthetic: true})
}

func (o *turnOrchestrator) runGoalContinuationTurnWithRawDisplay(
	ctx context.Context,
	input, raw, display string,
	res goalAdvanceResult,
) (bool, error) {
	snapshot, ok := o.c.goals.admitContinuation(res)
	if !ok {
		return false, nil
	}
	err := o.runOrchestratedTurn(ctx, orchestratedTurn{
		input:            input,
		raw:              raw,
		display:          display,
		synthetic:        true,
		goalContinuation: &snapshot,
	})
	return true, err
}

func (o *turnOrchestrator) runComposedSyntheticTurn(ctx context.Context, text string) error {
	c := o.c
	ctx = agent.WithRawUserInput(ctx, text)
	ctx = withTurnInputOrigin(ctx, true)
	ctx = c.withTurnContext(ctx, false)
	ctx = c.withPlannerTurnMetadata(ctx, text, true, c.messageCount())
	return c.runModelTurn(ctx, c.ComposeSynthetic(text))
}

// runSubagentSkillGoalLoop executes a slash-invoked runAs=subagent skill as a
// real isolated child turn, then lets an active goal continue just as an inline
// skill turn did before.
func (o *turnOrchestrator) runSubagentSkillGoalLoop(ctx context.Context, sk skill.Skill, task, raw, display string, runner skill.SubagentRunner, planMode bool) error {
	return o.runSubagentSkillTurnsGoalLoop(ctx, []skill.Skill{sk}, task, raw, display, runner, planMode)
}

func (o *turnOrchestrator) runSubagentSkillTurnsGoalLoop(ctx context.Context, skills []skill.Skill, task, raw, display string, runner skill.SubagentRunner, planMode bool) error {
	expectedContinuationEpoch := o.c.goals.continuationToken()
	userImages, imageCandidates := o.c.resolveTurnImages(raw)
	ctx = agent.WithSubagentImageCandidates(ctx, imageCandidates)
	// The skill turn's model requests count against the active goal's token
	// budget, so bind a recorder for the span even though the sub-agent cannot
	// call update_goal itself.
	if scopeID, goal, ok := o.c.goals.deliveryScope(); ok {
		ctx = agent.WithDeliveryExecutionScope(ctx, agent.DeliveryExecutionScope{ID: scopeID, TaskText: goal})
		recorder := o.c.goals.newTurnRecorder(scopeID, o.c.goals.continuationToken())
		o.c.goalUsageTee.setActiveRecorder(recorder)
	}
	startMessages := o.c.sessionMessageCount()
	err := o.runSubagentSkillTurns(ctx, skills, task, raw, display, runner, planMode, userImages, imageCandidates)
	o.c.captureGoalRunWorkDuration(startMessages)
	if err != nil {
		if ctx.Err() != nil {
			o.traceGoalTurnExit(o.c.goalUsageTee.activeRecorder(), goalExitTurnCancelled, goalSiteSkill, expectedContinuationEpoch, err)
			o.c.goalUsageTee.setActiveRecorder(nil)
			o.c.stopGoalForCancelledTurn()
		}
		if !o.goalTurnErrorAbsorbableFor(err) || !o.c.goals.active() {
			o.c.goalUsageTee.setActiveRecorder(nil)
			return err
		}
		return o.continueGoal(ctx, expectedContinuationEpoch, err)
	}
	return o.continueGoal(ctx, expectedContinuationEpoch, nil)
}

// runSubagentSkillTurns records the composed user task and distilled child
// answers only. Child reasoning and tool chatter stay out of the
// provider-visible parent context while their UI events nest under synthetic
// top-level run_skill cards.
func (o *turnOrchestrator) runSubagentSkillTurns(ctx context.Context, skills []skill.Skill, task, raw, display string, runner skill.SubagentRunner, planMode bool, images, imageCandidates []string) (err error) {
	c := o.c
	turnStartedAt := time.Now()
	c.maybeSessionStart(ctx)
	parentSession := c.parentSessionID()
	ctx = agent.WithParentSession(ctx, parentSession)
	ctx = jobs.WithSession(ctx, parentSession)
	ctx = agent.WithUserImages(ctx, images)
	ctx = agent.WithSubagentImageCandidates(ctx, imageCandidates)
	ctx = agent.WithResponseLanguagePreference(ctx, c.responseLanguage)
	ctx = agent.WithReasoningLanguagePreference(ctx, c.reasoningLanguage)
	ctx = c.withTurnContext(ctx, true)

	input := c.compose(task, raw, true)
	startMessages := c.messageCount()
	var marker agent.InFlightTurnMeta
	defer func() { c.finishInFlightTurn(startMessages, marker) }()
	defer c.recordDisplayForNewUser(startMessages, display)
	// The checkpoint prompt labels the turn in the rewind picker (and is
	// prefilled into the composer after a conversation rewind), so it must be
	// the user's own text — never the composed provider input with its
	// transient <response-language>/<reasoning-language>/memory/hook blocks.
	c.beginCheckpoint(ctx, textutil.First(raw, task))
	if c.guardianSess != nil {
		c.guardianSess.ResetTurn()
	}
	if c.hooks.Enabled() {
		c.mu.Lock()
		c.turn++
		turn := c.turn
		c.mu.Unlock()
		if block, _ := c.hooks.PromptSubmit(ctx, input, turn); block {
			return nil
		}
		defer func() { c.hooks.StopResult(context.Background(), lastAssistantText(c.History()), turn, err) }()
	}

	marker = c.markInFlightTurn(startMessages, true)
	c.sink.Emit(event.Event{Kind: event.TurnStarted})
	if c.executor == nil {
		return fmt.Errorf("subagent slash invocation requires an active session")
	}
	c.executor.AppendTurnContextAndUser(ctx, persistedUserTurn(input, textutil.First(raw, task), images, nil, nil, time.Now().UnixMilli()))

	for _, sk := range skills {
		sk = c.skills.prepare(sk)
		callID := fmt.Sprintf("slash-skill-%d", c.slashSkillSeq.Add(1))
		args, _ := json.Marshal(map[string]string{"name": sk.Name, "arguments": task})
		toolEvent := event.Tool{
			ID:       callID,
			Name:     "run_skill",
			Args:     string(args),
			ReadOnly: sk.ReadOnly,
		}
		if c.skillProfile != nil {
			toolEvent.Profile = c.skillProfile(sk)
		}
		if err := event.EmitChecked(c.sink, event.Event{Kind: event.ToolDispatch, Tool: toolEvent}); err != nil {
			return fmt.Errorf("persist skill dispatch: %w", err)
		}
		runCtx := agent.WithToolCallContext(ctx, callID, c.sink, c, planMode)
		runCtx = agent.WithSubagentDepth(runCtx, 0)
		answer, err := runner(runCtx, sk, input, skill.SubagentRunOptions{HostInitiated: true})
		if err != nil {
			toolEvent.Err = err.Error()
			c.sink.Emit(event.Event{Kind: event.ToolResult, Tool: toolEvent})
			return err
		}
		answer = tool.GuardSubagentHostDecisionText(answer)
		toolEvent.Output = answer
		c.sink.Emit(event.Event{Kind: event.ToolResult, Tool: toolEvent})
		workDurationMs := max(int64(1), time.Since(turnStartedAt).Milliseconds())
		// tl1669: canonical write → the compaction-await funnel (the host
		// answer must not land inside an in-flight compaction window).
		c.executor.AppendTurnMessage(ctx, provider.Message{Role: provider.RoleAssistant, Content: answer, WorkDurationMs: workDurationMs})
		display := agent.DisplayAssistantText(answer)
		c.sink.Emit(event.Event{Kind: event.Text, Text: display})
		c.sink.Emit(event.Event{Kind: event.Message, Text: display})
	}

	return nil
}

func (o *turnOrchestrator) runOrchestratedTurn(ctx context.Context, turn orchestratedTurn) (err error) {
	c := o.c
	// Task 544: the answered-ask marker covers exactly one turn — clear it at
	// every turn start so a marker left by a previous turn can never fire a
	// continuation for this one.
	c.clearTurnAskAnswered()
	// tl1472: the same one-turn lifetime for the create_goal marker — a stale
	// marker from an errored create turn must not fire a later continuation.
	c.consumeGoalCreatedByModel()
	// tl1472: and for the armed stint's user-turn grant — the goal-command
	// start turn consumes it so later interjections disarm per ①.
	c.goals.armForUserTurnGrant()
	c.maybeSessionStart(ctx)
	parentSession := c.parentSessionID()
	ctx = agent.WithParentSession(ctx, parentSession)
	ctx = jobs.WithSession(ctx, parentSession)
	userImages, imageCandidates := c.imagesForOrchestratedTurn(ctx, turn)
	userAudio := c.audioForOrchestratedTurn(ctx, turn)
	userVideo := c.videoForOrchestratedTurn(ctx, turn)
	ctx = agent.WithUserImages(ctx, userImages)
	ctx = agent.WithUserAudio(ctx, userAudio)
	ctx = agent.WithUserVideo(ctx, userVideo)
	ctx = agent.WithSubagentImageCandidates(ctx, imageCandidates)
	ctx = agent.WithRawUserInput(ctx, turn.raw)
	ctx = withTurnInputOrigin(ctx, turn.synthetic)
	continuation := turn.goalContinuation
	var input string
	if continuation != nil {
		input = c.composeWithGoal(
			turn.input,
			turn.raw,
			false,
			continuation.goal,
			GoalStatusRunning,
			// Continuation turns are admitted only while armed (admitContinuation),
			// so the prompt states the armed contract.
			GoalActivationArmed,
		)
	} else {
		input = c.compose(turn.input, turn.raw, !turn.synthetic)
	}
	// input.receive: the composed text crosses the extension chain before it
	// enters the session (checkpoint, hooks, and the model all see the final
	// text). A block ruling aborts the turn with the redacted reason surfaced,
	// mirroring the PromptSubmit hook's abort path; a required-class extension
	// failure fails the turn.
	input, blocked, interceptErr := c.interceptInputReceive(ctx, input)
	if interceptErr != nil {
		return interceptErr
	}
	if blocked {
		return nil
	}
	startMessages := c.messageCount()
	var marker agent.InFlightTurnMeta
	defer func() { c.finishInFlightTurn(startMessages, marker) }()
	defer c.recordDisplayForNewUser(startMessages, turn.display)
	if turn.editedOriginal != "" {
		defer c.markEditedForNewUser(startMessages, turn.editedOriginal)
	}
	// Open a checkpoint only for visible user turns before the user message is
	// appended, so the recorded message boundary precedes it and pre-edit
	// snapshots land here. Synthetic continuations stay attached to the visible
	// turn that spawned them; otherwise hidden user-role messages would advance
	// backend checkpoint turns without a matching frontend turn. The label is
	// the user's own text (raw, falling back to the expanded input) — the
	// composed provider input carries transient prefab blocks that must never
	// surface in the rewind picker or be prefilled into the composer.
	if !turn.synthetic {
		c.beginCheckpoint(ctx, textutil.First(turn.raw, turn.input))
	}
	if c.guardianSess != nil {
		c.guardianSess.ResetTurn()
	}
	// UserPromptSubmit / Stop hooks bracket the whole turn (incl. the plan
	// research + approved-execution sub-turns below): a gating UserPromptSubmit
	// aborts before any model call; Stop fires once when the turn returns.
	if c.hooks.Enabled() {
		c.mu.Lock()
		c.turn++
		turn := c.turn
		c.mu.Unlock()
		if block, _ := c.hooks.PromptSubmit(ctx, input, turn); block {
			return nil // the hook's notify callback already surfaced the reason
		}
		defer func() { c.hooks.StopResult(context.Background(), lastAssistantText(c.History()), turn, err) }()
	}
	marker = c.markInFlightTurn(startMessages, !turn.synthetic)
	if continuation != nil {
		ctx = agent.WithDeliveryExecutionScope(ctx, agent.DeliveryExecutionScope{
			ID:       continuation.scopeID,
			TaskText: continuation.goal,
		})
	} else if scopeID, task, ok := c.goals.deliveryScope(); ok {
		ctx = agent.WithDeliveryExecutionScope(ctx, agent.DeliveryExecutionScope{ID: scopeID, TaskText: task})
	}
	// Goal turns bind a scope+epoch recorder for update_goal and observational
	// usage. It stays active through FSM/evaluator work; error paths clear it.
	ctx = c.withTurnContext(c.bindTurnScope(ctx, continuation), !turn.synthetic)
	ctx = c.withPlannerTurnMetadata(ctx, turn.raw, turn.synthetic, startMessages)
	modelInput := input
	if !turn.synthetic {
		modelInput = c.withCapabilityRoute(ctx, input, turn.raw)
	}
	modelInput, ctx, err = c.prepareVisionTurn(ctx, modelInput, imageCandidates)
	if err != nil {
		return err
	}
	// Real user turns open a fresh Recovery Episode. Goal auto-continues and
	// other synthetic turns inherit the current Episode so budgets accumulate
	// only within one host-owned execution round.
	if !turn.synthetic {
		c.beginRecoveryEpisode()
		// tl1460: a real user turn always opens a fresh work segment — the
		// stop-review continuation streak must never leak across it.
		c.resetStopReviewStreak()
	}
	err = c.runModelTurn(ctx, modelInput)
	c.captureGoalRunWorkDuration(startMessages)
	c.persistGoalDeliveryCheckpoint()
	if err != nil {
		// Task 242: a quota-class error that qualifies (switch on, target
		// configured, not already on the fallback) swaps the model and recovers
		// the turn. Goal loops continue into a fresh turn that already runs on
		// the fallback; a non-goal turn ends with the visible switch notice so
		// the next user message runs on the fallback — the notice, never a
		// silent empty answer, tells the user what happened. Anything the
		// switch cannot handle falls through to the normal error path below.
		if absorbQuotaForFallback(c, err) == nil {
			return nil
		}
		// When the user explicitly cancels, keep the real prompt and any fully
		// paired tool work. Partial reasoning/output remains durable for display
		// but is marked local-only, and a bounded recovery summary is folded into
		// the next real user turn (#5499, #6680).
		if errors.Is(err, context.Canceled) && c.CancelRequested() {
			// Stream interruption and startup recovery share the transcript cleanup
			// below. Only an explicit cancellation revokes completed todo writes.
			c.executor.RollbackCancelledTodoWrite()
			if turn.synthetic {
				c.stripInterruptedSyntheticTurnMessagesAfter(startMessages)
			} else {
				c.stripCancelledVisibleTurnMessagesAfterWithFallback(startMessages,
					persistedUserTurn(input, turn.raw, userImages, userAudio, userVideo, time.Now().UnixMilli()))
			}
		} else if !turn.synthetic && c.hasInterruptedDisplayAfter(startMessages,
			persistedUserTurn(input, turn.raw, nil, nil, nil, 0)) {
			// Provider/API failures use the same safe recovery path as an explicit
			// stop once the agent has recorded a partial stream. Completed tool
			// pairs survive; unsafe stream fragments stay local-only.
			c.stripCancelledVisibleTurnMessagesAfterWithFallback(startMessages,
				persistedUserTurn(input, turn.raw, userImages, userAudio, userVideo, time.Now().UnixMilli()))
		}
		return err
	}
	c.mu.Lock()
	plan := c.sessionSettings.planMode
	c.mu.Unlock()
	if !plan {
		return nil
	}
	proposal := lastAssistantText(c.History())
	if proposal == "" {
		return nil // no substantive proposal to gate
	}
	// The plan is already visible as the assistant's answer, so the request
	// carries no subject — it's purely the gate.
	allow, _, _, err := c.requestApproval(ctx, planApprovalTool, "", nil)
	if err != nil {
		return err
	}
	if !allow {
		// The host decides whether denial means "revise and keep planning" or
		// "exit without executing" by leaving plan mode on or switching it off.
		return nil
	}
	c.SetPlanMode(false)
	todoArgs := c.seedPlanTodos(proposal)
	execStart := c.sessionMessageCount()
	// Starting plan execution is a real Recovery Episode boundary even though
	// the follow-up turn is synthetic.
	c.beginRecoveryEpisode()
	// The plan is the go-ahead: don't re-prompt for each write of the approved
	// work. Auto-approve writers for the duration of this execution turn only; a
	// later turn (even "continue") falls back to the normal per-tool approval.
	c.approval.setPlanAutoApprove(true)
	defer c.approval.setPlanAutoApprove(false)
	err = func() error {
		marker := c.markInFlightTurn(execStart, false)
		defer c.finishInFlightTurn(execStart, marker)
		return o.runComposedSyntheticTurn(ctx, planApprovedMessage)
	}()
	if err != nil {
		if errors.Is(err, context.Canceled) && c.CancelRequested() {
			c.executor.RollbackCancelledTodoWrite()
			c.stripInterruptedSyntheticTurnMessagesAfter(execStart)
		}
		return err
	}
	if todoArgs != "" && !c.hasTodoUpdateSince(execStart) {
		c.completePlanTodos(todoArgs)
	}
	return nil
}

func (c *Controller) captureGoalRunWorkDuration(startMessages int) {
	recorder := c.goalUsageTee.activeRecorder()
	if recorder == nil {
		return
	}
	recorder.addWorkDuration(maxRunWorkDuration(c.History(), startMessages))
	// Persist usage and duration even when the provider or host terminates this
	// Run before the FSM advances. Epoch checks reject replace/clear/resume races.
	_, _ = c.persistGoalStateAtEpoch(recorder.epoch, c.goalTodos())
}

func maxRunWorkDuration(messages []provider.Message, start int) int64 {
	if start < 0 {
		start = 0
	}
	if start > len(messages) {
		start = len(messages)
	}
	var maxDuration int64
	for _, message := range messages[start:] {
		if message.Role == provider.RoleAssistant && message.WorkDurationMs > maxDuration {
			maxDuration = message.WorkDurationMs
		}
	}
	return maxDuration
}

func (o *turnOrchestrator) runGoalLoopWithRawDisplay(ctx context.Context, input, raw, display string) error {
	return o.runGoalLoopWithImageRefsRawDisplay(ctx, input, raw, "", display)
}

func (o *turnOrchestrator) runGoalLoopWithImageRefsRawDisplay(ctx context.Context, input, raw, imageRefs, display string) error {
	turn := o.c.prepareOrchestratedTurnImages(orchestratedTurn{input: input, raw: raw, imageRefs: imageRefs, display: display})
	return o.runGoalLoopWithPreparedTurn(ctx, turn)
}

func (o *turnOrchestrator) runGoalLoopWithFrozenImagesRawDisplay(ctx context.Context, input, raw, display string, images []string) error {
	turn := orchestratedTurn{
		input:           input,
		raw:             raw,
		display:         display,
		imageCandidates: append([]string(nil), images...),
		imagesResolved:  true,
	}
	if o.c.imageInputEnabled() {
		turn.userImages = append([]string(nil), images...)
	}
	return o.runGoalLoopWithPreparedTurn(ctx, turn)
}

func (o *turnOrchestrator) runGoalLoopWithPreparedTurn(ctx context.Context, turn orchestratedTurn) error {
	expectedContinuationEpoch := o.c.goals.continuationToken()
	ctx = agent.WithSubagentImageCandidates(ctx, turn.imageCandidates)
	err := o.runOrchestratedTurn(ctx, turn)
	if err != nil {
		// tl1459: a Goal turn is the one that bound a recorder; ordinary turns
		// share this wrapper and stay silent in the goal exit log.
		goalRecorder := o.c.goalUsageTee.activeRecorder()
		if ctx.Err() != nil {
			o.c.goalUsageTee.setActiveRecorder(nil)
			o.traceGoalTurnExit(goalRecorder, goalExitTurnCancelled, goalSiteFirstTurn, expectedContinuationEpoch, err)
			o.c.stopGoalForCancelledTurn()
			return err
		}
		if !o.goalTurnErrorAbsorbableFor(err) {
			// Terminal provider/host error: stop auto-continue. An interactive
			// Goal stays running so the next ordinary user message keeps the
			// scope; an unattended one only absorbs pauses nobody can lift.
			o.c.goalUsageTee.setActiveRecorder(nil)
			// Task 544: an answered ask followed by this stop is the one
			// shape the host resumes by itself (experimental, default off).
			if handled, contErr := o.maybeAskAutoContinueTurn(ctx, err); handled {
				return contErr
			}
			// tl 1105: a genuine outcome-unknown interruption is the second
			// shape the host resumes by itself (experimental, default off).
			if handled, contErr := o.maybeInterruptedAutoContinueTurn(ctx, err); handled {
				return contErr
			}
			o.traceGoalTurnExit(goalRecorder, goalExitTerminalError, goalSiteFirstTurn, expectedContinuationEpoch, err)
			o.noticeGoalAutoContinueHalted(goalRecorder, err)
			return err
		}
		if !o.c.goals.active() {
			// Standard and Delivery stop at the readiness boundary. The frontend
			// owns the explicit recovery action, matching the pre-auto-continuation
			// contract; only an active Goal may continue through its FSM below.
			o.c.goalUsageTee.setActiveRecorder(nil)
			// tl 1105: the same interrupted-turn auto-resume gate applies to the
			// Standard/Delivery boundary stop — an outcome-unknown interruption
			// is not the readiness boundary's contract.
			if handled, contErr := o.maybeInterruptedAutoContinueTurn(ctx, err); handled {
				return contErr
			}
			o.traceGoalTurnExit(goalRecorder, goalExitTerminalError, goalSiteFirstTurn, expectedContinuationEpoch, err)
			return err
		}
		// FinalReadinessError is absorbed below: the Goal FSM continues with
		// the missing requirements as the next turn's prompt.
	}
	return o.continueGoal(ctx, expectedContinuationEpoch, err)
}

func (o *turnOrchestrator) runEditedGoalLoopWithRawDisplay(ctx context.Context, input, raw, display, original string) error {
	return o.runEditedGoalLoopWithImageRefsRawDisplay(ctx, input, raw, "", display, original)
}

func (o *turnOrchestrator) runEditedGoalLoopWithImageRefsRawDisplay(ctx context.Context, input, raw, imageRefs, display, original string) error {
	expectedContinuationEpoch := o.c.goals.continuationToken()
	turn := o.c.prepareOrchestratedTurnImages(orchestratedTurn{
		input: input, raw: raw, imageRefs: imageRefs, display: display, editedOriginal: original,
	})
	ctx = agent.WithSubagentImageCandidates(ctx, turn.imageCandidates)
	err := o.runOrchestratedTurn(ctx, turn)
	if err != nil {
		goalRecorder := o.c.goalUsageTee.activeRecorder()
		if ctx.Err() != nil {
			o.c.goalUsageTee.setActiveRecorder(nil)
			o.traceGoalTurnExit(goalRecorder, goalExitTurnCancelled, goalSiteEditedTurn, expectedContinuationEpoch, err)
			o.c.stopGoalForCancelledTurn()
			return err
		}
		if !o.goalTurnErrorAbsorbableFor(err) {
			o.c.goalUsageTee.setActiveRecorder(nil)
			// Task 544: same resumed-after-answer shape as the plain loop.
			if handled, contErr := o.maybeAskAutoContinueTurn(ctx, err); handled {
				return contErr
			}
			// tl 1105: same interrupted-turn auto-resume shape as the plain loop.
			if handled, contErr := o.maybeInterruptedAutoContinueTurn(ctx, err); handled {
				return contErr
			}
			o.traceGoalTurnExit(goalRecorder, goalExitTerminalError, goalSiteEditedTurn, expectedContinuationEpoch, err)
			o.noticeGoalAutoContinueHalted(goalRecorder, err)
			return err
		}
		if !o.c.goals.active() {
			o.c.goalUsageTee.setActiveRecorder(nil)
			// tl 1105: same interrupted-turn auto-resume gate at the
			// Standard/Delivery boundary.
			if handled, contErr := o.maybeInterruptedAutoContinueTurn(ctx, err); handled {
				return contErr
			}
			o.traceGoalTurnExit(goalRecorder, goalExitTerminalError, goalSiteEditedTurn, expectedContinuationEpoch, err)
			return err
		}
	}
	return o.continueGoal(ctx, expectedContinuationEpoch, err)
}

// continueGoal runs the goal auto-continuation loop. A FinalReadinessError
// from the last turn is absorbed into the FSM decision (the Goal continues
// with the missing requirements); any other terminal error stops the loop and
// is returned to the caller.
func (o *turnOrchestrator) continueGoal(ctx context.Context, expectedContinuationEpoch uint64, firstTurnErr error) error {
	c := o.c
	turnErr := firstTurnErr
	// tl1460: an ordinary turn binds no goal recorder and leaves no live goal —
	// its end is where the default stop review holds or releases the stop (非
	// Goal 会话也生效). Goal turns stay with the FSM loop below; a completed
	// or blocked goal left running=false, but it was still a goal turn, so the
	// recorder binding is what separates the two.
	ordinaryTurn := c.goalUsageTee.activeRecorder() == nil && !c.goals.active()
	for {
		res := o.advanceGoalAfterTurn(ctx, expectedContinuationEpoch, turnErr)
		if !res.cont {
			if ordinaryTurn {
				return o.runStopReviewContinuations(ctx, turnErr)
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			o.c.traceGoalExit(goalExitTurnCancelled, goalSiteContinuation, res.continuationEpoch, nil, o.goalCancelAttrs(err)...)
			c.stopGoalForCancelledTurn()
			return err
		}
		intercept, ok := c.goals.acceptContinuation(res)
		if !ok {
			o.c.traceGoalExit(goalExitAdmissionRefused, goalSiteContinuation, res.continuationEpoch, nil)
			return nil
		}
		turn := goalContinueTurn
		if intercept != "" {
			turn = intercept
			if res.interceptNotice != "" {
				c.noticeDetail(res.interceptNotice, intercept)
			}
		}
		// Task 394: an unattended (autopilot) round that continues a batch
		// carries the compact batch-context header — batch id, the previous
		// round's chain tail, open threads. Empty header (dial off, or an
		// attended session) leaves the input byte-for-byte as before.
		if header := c.autopilotBatchContextHeader(); header != "" {
			turn = header + "\n\n" + turn
		}
		admitted, err := o.runGoalContinuationTurnWithRawDisplay(ctx, turn, turn, "", res)
		if err != nil {
			goalRecorder := c.goalUsageTee.activeRecorder()
			if ctx.Err() != nil {
				o.traceGoalTurnExit(goalRecorder, goalExitTurnCancelled, goalSiteContinuation, res.continuationEpoch, err)
				c.stopGoalForCancelledTurn()
				return err
			}
			if !o.goalTurnErrorAbsorbableFor(err) {
				// Terminal provider/host error: stop auto-continue; an
				// interactive Goal stays running for the next user turn.
				c.goalUsageTee.setActiveRecorder(nil)
				o.traceGoalTurnExit(goalRecorder, goalExitTerminalError, goalSiteContinuation, res.continuationEpoch, err)
				o.noticeGoalAutoContinueHalted(goalRecorder, err)
				return err
			}
			turnErr = err
		} else {
			turnErr = nil
		}
		if !admitted {
			o.c.traceGoalExit(goalExitNotAdmitted, goalSiteContinuation, res.continuationEpoch, nil)
			return nil
		}
		expectedContinuationEpoch = res.continuationEpoch
	}
}

// unattendedRun reports whether nobody can answer a prompt for this run (task
// 49 A1 autopilot). An unattended run has no next user turn, so a pause only a
// human could lift is a stop, not a wait (task 109 B5).
func (c *Controller) unattendedRun() bool { return c != nil && c.autopilot.Load() }

// goalTurnErrorAbsorbable reports whether the Goal FSM owns this turn error.
func goalTurnErrorAbsorbable(err error) bool {
	var readinessErr *agent.FinalReadinessError
	if errors.As(err, &readinessErr) {
		return true
	}
	_, _, ok := goalPauseFromRunError(err)
	return ok
}

// goalTurnErrorAbsorbableFor is the orchestrator-aware absorb check. A recovery
// pause is absorbed only for an unattended run (task 109 B5): an interactive
// Goal must still return RecoveryPauseError so the next user "continue" resumes
// the same scope (TestRecoveryPauseKeepsGoalRunningAndDeliveryScope).
func (o *turnOrchestrator) goalTurnErrorAbsorbableFor(err error) bool {
	if goalTurnErrorAbsorbable(err) {
		return true
	}
	var pause *agent.RecoveryPauseError
	return o != nil && o.c != nil && o.c.unattendedRun() && errors.As(err, &pause)
}

func goalPauseFromRunError(err error) (cause, reason string, ok bool) {
	if errors.Is(err, ErrAutopilotAskUnanswered) {
		return stopCauseAskUnanswered, ErrAutopilotAskUnanswered.Error(), true
	}
	info, ok := agent.InspectRunPause(err)
	if !ok {
		return "", "", false
	}
	switch info.Kind {
	case "task_budget":
		if !info.HostOwned {
			return "", "", false
		}
		reason := strings.TrimSpace(info.Reason)
		if reason == "" {
			reason = "the Goal reached its spend budget"
		}
		return stopCauseBudgetSpend, reason, true
	}
	return "", "", false
}

// advanceGoalAfterTurn gathers every input the FSM needs off the goal lock —
// the turn's update_goal report, Delivery readiness, budget/usage state, and
// the evaluator verdict — then lets the FSM exclusively decide complete,
// continue, blocked, or pause. The usage span bound to this turn stays active
// until here so evaluator usage also counts against the goal budget.
func (o *turnOrchestrator) advanceGoalAfterTurn(ctx context.Context, expectedContinuationEpoch uint64, turnErr error) goalAdvanceResult {
	c := o.c
	recorder := c.goalUsageTee.activeRecorder()
	defer c.goalUsageTee.setActiveRecorder(nil)
	// tl1472: a turn that installed a model-authored goal (create_goal) had no
	// recorder bound at turn start — the goal did not exist yet. Consume the
	// one-shot marker and treat that turn as the goal's first turn.
	createdThisTurn := c.consumeGoalCreatedByModel()
	recorderValid := recorder != nil && recorder.epoch == expectedContinuationEpoch &&
		c.goals.turnActive(recorder.scopeID, recorder.epoch)
	// Only active Goal turns bind a recorder. Ordinary and edited non-Goal
	// turns still pass through the shared turn wrapper, but must not enter the
	// Goal FSM or pay for an isolated completion evaluation.
	if !recorderValid && !createdThisTurn {
		// tl1459 exit ①. A nil recorder on a machine with no running Goal is an
		// ordinary turn, not a Goal exit — it stays silent.
		if recorder != nil || c.goals.active() {
			c.traceGoalExit(goalExitGate, goalSiteAdvance, expectedContinuationEpoch, recorder,
				"gate_reason", goalGateReason(recorder, expectedContinuationEpoch),
				"created_this_turn", createdThisTurn)
		}
		return goalAdvanceResult{cont: false}
	}
	if createdThisTurn && !recorderValid {
		// The install moved the revision; judge against the goal's current one.
		expectedContinuationEpoch = c.goals.continuationToken()
	}

	var readiness agent.ReadinessResult
	var readinessErr *agent.FinalReadinessError
	pauseCause, pauseReason, runPaused := goalPauseFromRunError(turnErr)
	// tl1312: with no spend axis configured, the only budget that can pause a
	// Goal run is the default heartbeat continuation ceiling — say so and name
	// the knob, instead of a bare "budget reached" that reads like a misfire.
	if pauseCause == stopCauseBudgetSpend && !c.goalSpendBudgetConfigured() {
		pauseReason += " (continuation hit the default heartbeat goal ceiling; set [agent].goal_token_budget to configure or raise it)"
	}
	// Unattended RecoveryPause (task 109 B5): absorb into the FSM so autopilot
	// ends as Failed instead of a fake-Running goal. Interactive keeps the old
	// contract of returning the pause to the caller.
	var recoveryPause *agent.RecoveryPauseError
	if c.unattendedRun() && errors.As(turnErr, &recoveryPause) {
		pauseCause = stopCauseRecoveryPaused
		pauseReason = recoveryPause.Error()
		runPaused = true
	}
	if errors.As(turnErr, &readinessErr) {
		progressKey := readinessErr.ProgressKey
		if progressKey == "" {
			progressKey = readinessErr.Reason
		}
		readiness = agent.ReadinessResult{
			Ready:       false,
			Missing:     append([]string(nil), readinessErr.Missing...),
			Reason:      readinessErr.Reason,
			ProgressKey: progressKey,
		}
	} else if turnErr != nil && !runPaused {
		// Terminal provider/host error: stop auto-continue without an FSM
		// transition; the goal stays running for the next user turn.
		c.traceGoalExit(goalExitTerminalError, goalSiteAdvance, expectedContinuationEpoch, recorder, "err", goalTraceErr(turnErr))
		o.noticeGoalAutoContinueHalted(recorder, turnErr)
		return goalAdvanceResult{cont: false}
	} else if c.executor != nil {
		readiness = c.executor.ReadinessResult()
	}
	// The validated update_goal report for this turn, if any.
	var report *goalTurnReport
	if recorder != nil {
		report = recorder.validReport(expectedContinuationEpoch)
	}

	// The bounded evaluator (判定层③ LLM 复核) runs once, only when the rules
	// RELEASED the stop: no update_goal report, no readiness gap and — tl1460
	// — no incomplete canonical todos. 规则说继续就禁止 LLM 否决（单向
	// fail-open）：todos 未清时①层已裁决继续，评估器不介入，也就永远不会把
	// 一个「规则说继续」翻转成停。Failures fail closed in the FSM.
	// tl1472: the create-goal turn owes no evaluator verdict — the goal was
	// just installed mid-turn — and a disarmed goal is not under pursuit, so
	// no verdict is owed there either (the FSM's disarmed halt owns the exit).
	reviewTodos := c.goalTodos()
	var evaluator *goalEvaluatorVerdict
	var evaluatorFailed string
	if !runPaused && report == nil && len(readiness.Missing) == 0 &&
		len(evidence.IncompleteTodos(reviewTodos)) == 0 &&
		!(createdThisTurn && !recorderValid) && c.goals.armedForAutoContinue() {
		if c.evaluator == nil {
			evaluatorFailed = "goal evaluator unavailable"
		} else if verdict, err := c.evaluator.Evaluate(ctx, c.goalEvaluatorEvidence()); err != nil {
			evaluatorFailed = err.Error()
		} else {
			evaluator = &goalEvaluatorVerdict{outcome: verdict.Outcome, reason: verdict.Reason}
		}
	}

	var progressEvidence []string
	if c.executor != nil {
		progressEvidence = c.executor.HostProgressSignatures()
	}

	res := c.goals.advance(goalAdvanceInput{
		report:           report,
		readiness:        readiness,
		evaluator:        evaluator,
		evaluatorFailed:  evaluatorFailed,
		todos:            reviewTodos,
		progressEvidence: progressEvidence,
		pauseCause:       pauseCause,
		pauseReason:      pauseReason,
		expectedEpoch:    &expectedContinuationEpoch,
		createdThisTurn:  createdThisTurn && !recorderValid,
	})
	c.traceGoalAdvance(expectedContinuationEpoch, recorder, res, report, evaluator, evaluatorFailed, pauseCause)
	c.persistGoalState(res.path, res.data, res.ok)
	c.noticeGoalAdvance(res)
	if res.notice == goalCompleteNotice && c.executor != nil {
		c.completeRemainingGoalTodos()
	}
	return res
}

// completeRemainingGoalTodos force-completes any remaining incomplete canonical
// todos when the goal FSM transitions to completed and emits a synthetic
// todo_write event so the frontend panel reflects the final state. Handles the
// second [goal:complete] override (non-strict) where the model does not mark
// each todo individually.
func (c *Controller) completeRemainingGoalTodos() {
	todos := c.executor.CanonicalTodoState()
	if len(evidence.IncompleteTodos(todos)) == 0 {
		return
	}
	for i := range todos {
		todos[i].Status = "completed"
	}
	args, err := json.Marshal(map[string]any{"todos": todos})
	if err != nil {
		return
	}
	t := event.Tool{ID: "goal-final", Name: "todo_write", Args: string(args), ReadOnly: true}
	c.sink.Emit(event.Event{Kind: event.ToolDispatch, Tool: t})
	t.Output = "goal completed"
	c.sink.Emit(event.Event{Kind: event.ToolResult, Tool: t})
	c.executor.ReplaceTodoState(todos)
	// Persist the completed todo state so a session reload does not revert
	// to the old incomplete list — the synthetic todo_write events are not
	// part of the session transcript and rebuildTodoState would otherwise
	// reconstruct the stale pre-completion state.
	c.goals.persistWithTodos(todos)
}
