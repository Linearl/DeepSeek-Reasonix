package agent

// tl2625 — sub-agent default background execution, bounded foreground, and the
// receipts/dispatch plumbing behind them. Lives beside task.go so the
// repolint budgets of the older file stay untouched.

import (
	"context"
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"time"

	"reasonix/internal/checkpoint"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/jobs"
	"reasonix/internal/textutil"
)

// subagentDispatchDefaults groups the tl2625 knobs so TaskTool stays within
// its scalar-state budget. defaultBackground routes dispatches without an
// explicit run_in_background into background jobs (boot wires it from
// agent.subagent_background_default); fgAutoBackgroundRounds bounds an
// explicitly foreground dispatch by child tool rounds before it detaches into
// a background job — 0 (tests, direct construction) keeps the synchronous
// shape.
type subagentDispatchDefaults struct {
	defaultBackground      bool
	fgAutoBackgroundRounds int
}

// WithDefaultBackground arms the tl2625 default: dispatches without an
// explicit run_in_background start as background jobs, but only in contexts
// that carry a jobs manager — nested/headless runs keep the synchronous path.
func (t *TaskTool) WithDefaultBackground(on bool) *TaskTool {
	if t != nil {
		t.dispatch.defaultBackground = on
	}
	return t
}

// WithForegroundAutoBackgroundRounds sets the tl2625 ⑥ bounded-foreground
// budget. 0 (the zero value) disables the detach so direct constructions keep
// today's unbounded synchronous shape.
func (t *TaskTool) WithForegroundAutoBackgroundRounds(n int) *TaskTool {
	if t != nil {
		t.dispatch.fgAutoBackgroundRounds = n
	}
	return t
}

// resolveRunBackground decides background/foreground for one delegation call.
// explicit carries the call's run_in_background argument (nil = absent). An
// explicit value always wins: true starts a background job (the caller errors
// when the context cannot host one — the pre-tl2625 behavior), false forces
// the synchronous path. An absent argument follows the session default, which
// itself only engages where the result can actually be collected: a jobs
// manager to host the job AND a persisted parent session whose turns the
// wake/drain channel can return the result to — nested (manager-stripped) and
// headless one-shot runs fall back to foreground.
func (t *TaskTool) resolveRunBackground(ctx context.Context, explicit *bool, allow bool) bool {
	if explicit != nil {
		if *explicit {
			return allow || t.dispatch.defaultBackground
		}
		return false
	}
	if !t.dispatch.defaultBackground {
		return false
	}
	if strings.TrimSpace(ParentSession(ctx)) == "" {
		return false
	}
	_, jmOK := jobs.FromContext(ctx)
	return jmOK
}

// runInBackgroundSchemaProperty renders the run_in_background property for the
// task/read_only_task schemas. The text depends on the session default
// (boot-fixed, so the schema stays stable within a session): default-on
// sessions make background the absence-of-argument behavior, so the property
// documents the explicit false opt-out; default-off sessions keep the
// historical opt-in text.
func (t *TaskTool) runInBackgroundSchemaProperty() string {
	if t != nil && t.dispatch.defaultBackground {
		return `{"type":"boolean","description":"Defaults to true in this session: the sub-agent starts as a background job and the call returns immediately with its agentId, status, and result file paths; you'll be notified when it finishes and can collect with wait. Pass false to run synchronously in this turn (bounded: a child past subagent_foreground_max_rounds auto-backgrounds)."}`
	}
	return `{"type":"boolean","description":"Run the sub-agent asynchronously: returns a job id immediately and keeps working across turns. Collect its final answer with wait, and you'll be notified when it finishes. Use for long, independent sub-tasks you don't need to block on right now."}`
}

// planBoundedForeground decides whether this foreground dispatch will be
// hosted by a session job with a bounded collect (tl2625 ⑥). It runs before
// the lifecycle emit so a bounded run is marked job-owned from its first event
// (task 557: job-owned children never enter the desktop foreground-subagent
// registry).
func (t *TaskTool) planBoundedForeground(ctx context.Context, runInBackground bool) (bool, context.Context) {
	if runInBackground || t.dispatch.fgAutoBackgroundRounds <= 0 || boundedForegroundDisabled(ctx) {
		return false, ctx
	}
	if _, ok := jobs.FromContext(ctx); !ok {
		return false, ctx
	}
	return true, withBackgroundOwnedLifecycle(ctx)
}

// noBoundedForegroundKey opts one dispatch context out of the tl2625
// bounded-foreground detach.
type noBoundedForegroundKey struct{}

// WithBoundedForegroundDisabled marks a dispatch context whose foreground
// children must run to completion synchronously. Workflow nodes use it: a
// node's return value feeds its downstream edges, so an over-budget child may
// not detach into a receipt.
func WithBoundedForegroundDisabled(ctx context.Context) context.Context {
	return context.WithValue(ctx, noBoundedForegroundKey{}, true)
}

func boundedForegroundDisabled(ctx context.Context) bool {
	v, _ := ctx.Value(noBoundedForegroundKey{}).(bool)
	return v
}

// runForegroundProfileSpec is the foreground half of runProfileSpec (tl2625:
// extracted so the parent function keeps its size/complexity budgets, and so
// the bounded-foreground routing lives next to the background plumbing).
//
// Plain foreground acquires a slot, then runs the child synchronously on a
// per-ref cancel so the desktop can stop one child without tearing down the
// turn. Bounded foreground instead hosts the same run inside a session job
// and waits bounded: a child that finishes in budget returns the exact
// synchronous shape; a child that crosses the tool-round budget detaches —
// the job keeps running across turns and this call returns the
// auto-background receipt so the parent model moves on instead of blocking.
func (t *TaskTool) runForegroundProfileSpec(boundedForeground bool, ctx context.Context, spec ProfileExecSpec, run *SubagentRun, trk *subagentProgressTracker, parentID string, parentSink event.Sink, usageModelRef, effortRef string,
	runSession func(context.Context, event.Sink, bool) (string, error), acquireReq AcquireRequest, mutationObserver *checkpoint.MutationObserver, backgroundWriter bool, recoveryTaskID string, dispatchMeta subagentDispatchMeta,
) (string, subagentDispatchMeta, error) {
	if boundedForeground {
		if jm, ok := jobs.FromContext(ctx); ok {
			job, handedOff, failResult, failErr := t.startBackgroundSubagentJob(ctx, jm, spec, run, trk, parentID, parentSink, usageModelRef, effortRef, runSession, acquireReq, mutationObserver, backgroundWriter, recoveryTaskID)
			if !handedOff {
				return failResult, dispatchMeta, failErr
			}
			dispatchMeta.JobID = job.ID
			result, collectErr := t.collectBoundedForeground(ctx, jm, spec, run, trk, job.ID)
			return result, dispatchMeta, collectErr
		}
	}
	releaseSlot, claimID, err := t.acquireSlot(ctx, acquireReq)
	if err != nil {
		res, failErr := t.failedSubagentResult(run, err)
		return res, dispatchMeta, failErr
	}
	if openTr := subagentOpenTraceFromContext(ctx); openTr != nil {
		openTr.mark("slot")
	}
	defer releaseSlot()
	defer run.Release()
	ctx = WithSubagentClaimID(ctx, claimID)
	emitSubagentLifecycle(parentSink, "child_running", parentID, spec.Worker.Name, usageModelRef, effortRef, run, nil, BackgroundOwnedLifecycle(ctx))
	// tl1209: the child runs on a cancel derived from the turn ctx and armed in
	// the per-ref registry (CancelSubagentRun) without cancelling the whole
	// turn; the unregister's trailing cancel releases the derived context.
	runCtx := ctx
	if run.Ref != "" {
		var runCancel context.CancelFunc
		runCtx, runCancel = context.WithCancel(ctx)
		t.registerForegroundRun(run.Ref, run.ExecutionID, runCancel)
		defer func() {
			t.unregisterForegroundRun(run.Ref, run.ExecutionID)
			runCancel()
		}()
	}
	answer, err := runSession(runCtx, trk.wrap(), false)
	if err != nil {
		result, runErr := t.resolveAmbiguousSubagentFailureWithUsage(ctx, run, spec.Task.Objective, usageModelRef, parentSink, formatSubagentUsageLine(trk.usageSummary()), err)
		phase, outcome := terminalSubagentLifecycle(runErr)
		emitSubagentLifecycle(parentSink, phase, parentID, spec.Worker.Name, usageModelRef, effortRef, run, outcome, BackgroundOwnedLifecycle(ctx))
		return result, dispatchMeta, runErr
	}
	if t.transcripts != nil && run.Ref != "" {
		if err := t.transcripts.SaveCompleted(run); err != nil {
			result, runErr := t.failedSubagentResultWithUsage(run, err, formatSubagentUsageLine(trk.usageSummary()))
			phase, outcome := terminalSubagentLifecycle(runErr)
			emitSubagentLifecycle(parentSink, phase, parentID, spec.Worker.Name, usageModelRef, effortRef, run, outcome, BackgroundOwnedLifecycle(ctx))
			return result, dispatchMeta, runErr
		}
		emitSubagentLifecycle(parentSink, "child_completed", parentID, spec.Worker.Name, usageModelRef, effortRef, run, &SubagentOutcome{Status: SubagentOutcomeCompleted, FinalAnswer: answer}, BackgroundOwnedLifecycle(ctx))
		return FormatSubagentRunResult(answer, run, false, formatSubagentUsageLine(trk.usageSummary())), dispatchMeta, nil
	}
	return GuardSubagentHostDecisionText(answer), dispatchMeta, nil
}

func (t *TaskTool) runBackgroundProfileSpec(ctx context.Context, spec ProfileExecSpec, run *SubagentRun, trk *subagentProgressTracker, parentID string, parentSink event.Sink, usageModelRef, effortRef string,
	runSession func(context.Context, event.Sink, bool) (string, error), acquireReq AcquireRequest, mutationObserver *checkpoint.MutationObserver, backgroundWriter bool, recoveryTaskID string,
) (string, string, error, bool) {
	jm, ok := jobs.FromContext(ctx)
	if !ok {
		result, err := t.failBeforeSubagentRelease(run, fmt.Errorf("background execution is not available in this context"))
		return result, "", err, false
	}
	job, handedOff, failResult, failErr := t.startBackgroundSubagentJob(ctx, jm, spec, run, trk, parentID, parentSink, usageModelRef, effortRef, runSession, acquireReq, mutationObserver, backgroundWriter, recoveryTaskID)
	if !handedOff {
		return failResult, "", failErr, false
	}
	// tl2625 ②: the immediate receipt carries the stable agentId, the task
	// summary, the current status, and the checkable result/progress file paths
	// alongside the historical job id + reference guidance.
	receipt := formatBackgroundStartReceipt(backgroundStartReceipt{
		JobID:          job.ID,
		Label:          textutil.First(spec.Task.Description, spec.Worker.Name, "task"),
		Queued:         t.scheduler != nil,
		AgentID:        run.effectiveAgentID(),
		TranscriptPath: run.transcriptPath(),
		JobLogPath:     jm.JobArtifactPathForSession(jobs.SessionFromContext(ctx), job.ID),
		RefLine:        FormatSubagentReference(run),
	})
	markSubagentDetached(ctx)
	return receipt, job.ID, nil, true
}

// startBackgroundSubagentJob registers the child run as a session background
// job and hands execution to the jobs manager. Shared by the pure-background
// path and the bounded-foreground path, which build different receipts after
// the same handoff. handedOff=false carries the failure handback in
// failResult/failErr and leaves nothing running.
func (t *TaskTool) startBackgroundSubagentJob(ctx context.Context, jm *jobs.Manager, spec ProfileExecSpec, run *SubagentRun, trk *subagentProgressTracker, parentID string, parentSink event.Sink, usageModelRef, effortRef string,
	runSession func(context.Context, event.Sink, bool) (string, error), acquireReq AcquireRequest, mutationObserver *checkpoint.MutationObserver, backgroundWriter bool, recoveryTaskID string,
) (*jobs.Job, bool, string, error) {
	var releaseStart func()
	if t.scheduler == nil {
		var running int
		var okReserve bool
		releaseStart, running, okReserve = jm.ReserveStartForSession(jobs.SessionFromContext(ctx), "task", maxConcurrentBackgroundTasks)
		if !okReserve {
			result, err := t.failBeforeSubagentRelease(run, fmt.Errorf("%d background tasks are already running for this session (limit %d); collect their results with wait — or run this sub-task in the foreground — before starting more", running, maxConcurrentBackgroundTasks))
			return nil, false, result, err
		}
		defer releaseStart()
	} else {
		releaseStart = func() {}
	}
	label := textutil.First(spec.Task.Description, spec.Worker.Name, "task")
	if t.transcripts != nil && run != nil && run.Ref != "" {
		if err := t.transcripts.MarkRunning(run); err != nil {
			releaseStart()
			result, saveErr := t.failBeforeSubagentRelease(run, err)
			return nil, false, result, saveErr
		}
	}
	writerRegistered := false
	if mutationObserver != nil && backgroundWriter {
		turn := mutationObserver.OwnershipTurn()
		if err := mutationObserver.RegisterWriter(recoveryTaskID, "background_subagent", turn); err != nil {
			releaseStart()
			result, saveErr := t.failBeforeSubagentRelease(run, err)
			return nil, false, result, saveErr
		}
		writerRegistered = true
	}
	parentSession := ParentSession(ctx)
	backgroundEvidence := evidence.NewLedger()
	slotReq := acquireReq
	trk.queued()
	// tl1387 二轮 / tl1950: stamp the dispatch call id, subagent ref, and
	// execution id onto the background job so the dock projects live work
	// processes and merges woken runs accurately by ref across generations.
	job := jm.StartForSessionWithMeta(jobs.SessionFromContext(ctx), "task", label, jobs.StartMeta{
		ParentToolCallID:   parentID,
		SubagentRef:        runRef(run),
		ExecutionID:        runExecutionID(run),
		SuppressParentWake: spec.Sched.SuppressParentWake,
	}, func(jobCtx context.Context, _ io.Writer) (result string, err error) {
		jobCtx, usage := spec.Worker.SkillOrigin.Resume(ctx, jobCtx)
		defer usage.End(&err)
		if writerRegistered {
			defer mutationObserver.UnregisterWriter(recoveryTaskID)
		}
		jobCtx = WithParentSession(jobCtx, parentSession)
		jobCtx = withInheritedHostConstraints(ctx, jobCtx)
		// tl1537: job ctx 派生自 jobs 管理器 root（start.go WithCancel(m.root)，
		// 不经派发 ctx），RunProfileSpec 装的 autosave 标记不会自然流入——后台
		// 子代理与前台同权装载（验收 b 的写侧；前台/工作流路径各只装一次）。
		jobCtx = WithSubagentTranscriptAutosave(jobCtx)
		jobCtx = evidence.WithLedger(jobCtx, backgroundEvidence)
		// Task 557: this child is job-owned; its lifecycle events must never
		// enter the desktop foreground-subagent registry (the job row already
		// represents it).
		jobCtx = withBackgroundOwnedLifecycle(jobCtx)
		defer run.Release()
		defer publishBackgroundEvidence(jobCtx, backgroundEvidence, t.workspaceRoot)
		defer func() {
			if r := recover(); r != nil {
				panicErr := fmt.Errorf("internal error: panic: %v\n%s", r, debug.Stack())
				result, err = t.failedSubagentResultWithUsage(run, panicErr, formatSubagentUsageLine(trk.usageSummary()))
			}
			phase, outcome := terminalSubagentLifecycle(err)
			emitSubagentLifecycle(parentSink, phase, parentID, spec.Worker.Name, usageModelRef, effortRef, run, outcome, true)
			trk.finish(jobCtx.Err(), err)
		}()
		releaseSlot, claimID, slotErr := t.acquireSlot(jobCtx, slotReq)
		if slotErr != nil {
			return t.failedSubagentResult(run, slotErr)
		}
		// tl1293: the background slot wait (queue + admission) closes here.
		if openTr := subagentOpenTraceFromContext(ctx); openTr != nil {
			openTr.mark("slot")
		}
		defer releaseSlot()
		jobCtx = WithSubagentClaimID(jobCtx, claimID)
		trk.running()
		emitSubagentLifecycle(parentSink, "child_running", parentID, spec.Worker.Name, usageModelRef, effortRef, run, nil, true)
		answer, err := runSession(jobCtx, trk.wrap(), writerRegistered)
		if err != nil {
			return t.resolveAmbiguousSubagentFailureWithUsage(jobCtx, run, spec.Task.Objective, usageModelRef, parentSink, formatSubagentUsageLine(trk.usageSummary()), err)
		}
		if err := t.transcripts.SaveCompleted(run); err != nil {
			return t.failedSubagentResultWithUsage(run, err, formatSubagentUsageLine(trk.usageSummary()))
		}
		return FormatSubagentRunResult(answer, run, false, formatSubagentUsageLine(trk.usageSummary())), nil
	})
	releaseStart()
	// Publish the sampled streaming rate into the jobs entry so the
	// status-bar jobs popover shows a live "~N tok/s" heartbeat (tl1912 / #9521).
	trk.attachJobRate(func(tps int) { jm.SetJobRate(job.ID, tps) })
	return job, true, "", nil
}

// collectBoundedForeground waits for the handed-off job within the tl2625 ⑥
// round budget. A child that finishes in budget returns the exact synchronous
// shape the plain-foreground path would have produced; a child that crosses
// the budget (or a parent turn that stops waiting) detaches — the job keeps
// running across turns and this call returns the auto-background receipt so
// the parent model moves on instead of blocking.
func (t *TaskTool) collectBoundedForeground(ctx context.Context, jm *jobs.Manager, spec ProfileExecSpec, run *SubagentRun, trk *subagentProgressTracker, jobID string) (string, error) {
	session := jobs.SessionFromContext(ctx)
	finished, st, output := waitForegroundBounded(ctx, jm, session, jobID, trk, t.dispatch.fgAutoBackgroundRounds)
	if finished {
		if st != jobs.Done {
			return output, fmt.Errorf("subagent task job %s finished with status %s", jobID, st)
		}
		return output, nil
	}
	receipt := formatAutoBackgroundReceipt(autoBackgroundReceipt{
		JobID:          jobID,
		Label:          textutil.First(spec.Task.Description, spec.Worker.Name, "task"),
		Rounds:         trk.toolCallCount(),
		AgentID:        run.effectiveAgentID(),
		TranscriptPath: run.transcriptPath(),
		JobLogPath:     jm.JobArtifactPathForSession(session, jobID),
		RefLine:        FormatSubagentReference(run),
	})
	markSubagentDetached(ctx)
	return receipt, nil
}

// backgroundStartReceipt is the immediate receipt for a dispatch routed to the
// background (tl2625 ②).
type backgroundStartReceipt struct {
	JobID          string
	Label          string
	Queued         bool // session scheduler present: the child may wait for a slot
	AgentID        string
	TranscriptPath string
	JobLogPath     string
	RefLine        string // the "Subagent reference: ..." continuation guidance
}

// formatBackgroundStartReceipt keeps the historical first line byte-compatible
// (the QUOTED token is the job id; the parenthesized one is the label —
// extractors and the desktop match on that shape), and inserts the structured
// receipt block so the parent gets agentId/status/description plus the
// checkable file surfaces: the transcript path (progress and final result,
// read_subagent_result by ref) and the job artifact log (live output,
// bash_output by job id).
func formatBackgroundStartReceipt(r backgroundStartReceipt) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Started background task %q (%s).", r.JobID, r.Label)
	if r.Queued {
		b.WriteString(" It may wait in the session queue until a concurrency/write slot is free.")
	}
	b.WriteString("\n")
	if r.AgentID != "" {
		fmt.Fprintf(&b, "agentId: %s\n", r.AgentID)
	}
	status := "running"
	if r.Queued {
		status = "queued"
	}
	fmt.Fprintf(&b, "status: %s\n", status)
	if r.Label != "" {
		fmt.Fprintf(&b, "description: %s\n", r.Label)
	}
	if r.TranscriptPath != "" {
		fmt.Fprintf(&b, "transcript: %s   (progress and final result; read_subagent_result)\n", r.TranscriptPath)
	}
	if r.JobLogPath != "" {
		fmt.Fprintf(&b, "job log: %s   (live output; bash_output job_id=%s)\n", r.JobLogPath, r.JobID)
	}
	if r.RefLine != "" {
		b.WriteString(r.RefLine)
		b.WriteString("\n")
	}
	b.WriteString("It runs across turns; collect its final answer with wait (or wait will return it once done), and you'll be notified when it finishes.")
	return b.String()
}

// autoBackgroundReceipt is the detach receipt of the bounded-foreground path
// (tl2625 ⑥): the explicitly foreground child crossed the tool-round budget
// and continues as a session job.
type autoBackgroundReceipt struct {
	JobID          string
	Label          string
	Rounds         int
	AgentID        string
	TranscriptPath string
	JobLogPath     string
	RefLine        string
}

func formatAutoBackgroundReceipt(r autoBackgroundReceipt) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Auto-backgrounded foreground task %q (%s), child tool calls so far: %d. It keeps running in the background and this call no longer blocks on it.", r.JobID, r.Label, r.Rounds)
	b.WriteString("\n")
	if r.AgentID != "" {
		fmt.Fprintf(&b, "agentId: %s\n", r.AgentID)
	}
	b.WriteString("status: running\n")
	if r.TranscriptPath != "" {
		fmt.Fprintf(&b, "transcript: %s   (progress and final result; read_subagent_result)\n", r.TranscriptPath)
	}
	if r.JobLogPath != "" {
		fmt.Fprintf(&b, "job log: %s   (live output; bash_output job_id=%s)\n", r.JobLogPath, r.JobID)
	}
	if r.RefLine != "" {
		b.WriteString(r.RefLine)
		b.WriteString("\n")
	}
	b.WriteString("Collect its final answer with wait or bash_output; you'll be notified when it finishes.")
	return b.String()
}

// foregroundWaitPollInterval bounds how often the bounded-foreground wait
// samples the child's tool-round counter and the job's terminal state.
const foregroundWaitPollInterval = 200 * time.Millisecond

// waitForegroundBounded polls the handed-off job until it finishes or the
// child crosses maxRounds tool rounds. A cancelled parent ctx also detaches:
// the child keeps running as a session job (the same across-turn semantics a
// stop cannot revoke for any other background job). finished=true carries the
// terminal status and the full output (the FormatSubagentRunResult string the
// plain-foreground path would have returned).
func waitForegroundBounded(ctx context.Context, jm *jobs.Manager, session, jobID string, trk *subagentProgressTracker, maxRounds int) (finished bool, st jobs.Status, output string) {
	if jm == nil {
		return false, "", ""
	}
	ticker := time.NewTicker(foregroundWaitPollInterval)
	defer ticker.Stop()
	for {
		if done, status, out, ok := jm.TerminalOutputForSession(session, jobID); ok && done {
			return true, status, out
		}
		if maxRounds > 0 && trk.toolCallCount() >= maxRounds {
			return false, "", ""
		}
		select {
		case <-ctx.Done():
			return false, "", ""
		case <-ticker.C:
		}
	}
}

// toolCallCount snapshots the child's tool-dispatch count for the tl2625
// bounded-foreground budget check (safe to poll mid-run).
func (t *subagentProgressTracker) toolCallCount() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.toolCalls
}
