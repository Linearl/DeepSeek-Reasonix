package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"reasonix/internal/ablation"
	"reasonix/internal/checkpoint"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/imageinput"
	"reasonix/internal/jobs"
	"reasonix/internal/memory"
	"reasonix/internal/permission"
	"reasonix/internal/planmode"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/textutil"
	"reasonix/internal/turntrace"
	"reasonix/internal/tool"
	"reasonix/internal/workspacelease"
)

// DefaultTaskSystemPrompt steers a sub-agent toward focused, terse delivery —
// it doesn't see the parent's conversation so it must self-contain. The
// answer-structure sentence (task 632, from the 631 attribution) names what a
// final answer must contain so the parent can relay it without re-reading the
// child's transcript. The read-only default below keeps its historical text.
const DefaultTaskSystemPrompt = `You are a sub-agent invoked by a parent coding agent to carry out one focused task.
Use the provided tools to investigate or act. For MCP, use the stable use_capability
proxy (list → inspect → call); do not expect direct mcp__* tool schemas. Return a
single final answer that is concise and self-contained — the parent will see only
that answer, not your tool calls or reasoning — covering what you did, what changed
(absolute paths), what you verified, and anything you assumed but did not verify.
If you need to ask for clarification, fail with a precise question instead of guessing.`

// DefaultReadOnlyTaskSystemPrompt steers read-only sub-agents toward isolated
// research. They never receive writer tools, persisted transcript controls, or
// background process controls, so their final answer is the only handoff.
const DefaultReadOnlyTaskSystemPrompt = `You are a read-only research sub-agent invoked by a parent coding agent.
Use only the provided read-only tools to inspect code, docs, history, and safe shell output.
For MCP, use use_capability only for authorized tools that declare readOnly and are
not destructive; never treat missing readOnlyHint as permission to call. Do not
attempt to write files, install capabilities, mutate memory, control long-lived
processes, or delegate to writer-capable agents. If a read-only delegation tool is
available and genuinely useful, you may use it within the configured depth limit.
Return a concise, self-contained final answer with the evidence the parent needs.`

// maxConcurrentBackgroundTasks is the legacy writer-background fallback used
// only when a TaskTool has no session scheduler (tests). Production boots
// inject MaxParallelWriters via SubagentScheduler.
const maxConcurrentBackgroundTasks = DefaultMaxParallelWriters

func (b foregroundOnlyBash) Name() string { return "bash" }

func (b foregroundOnlyBash) Description() string {
	desc := strings.TrimSpace(b.inner.Description())
	if desc == "" {
		desc = "Execute a command in the shell and return combined stdout/stderr."
	}
	desc = strings.Replace(desc, "Execute a command in the shell", "Execute a foreground command in the shell", 1)
	return desc + " Background execution is unavailable inside subagents."
}

func (foregroundOnlyBash) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","description":"Shell command to execute in the foreground"}},"required":["command"]}`)
}

func (b foregroundOnlyBash) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p struct {
		RunInBackground bool `json:"run_in_background"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if p.RunInBackground {
		return "", tool.Blocked("blocked: background bash is unavailable in subagents; run a foreground command or ask the parent agent to start a background job")
	}
	return b.inner.Execute(ctx, args)
}

func (b foregroundOnlyBash) ReadOnly() bool { return b.inner.ReadOnly() }

func (b readOnlyBash) Name() string { return "bash" }

func (b readOnlyBash) Description() string {
	desc := strings.TrimSpace(b.inner.Description())
	if desc == "" {
		desc = "Execute a command in the shell and return combined stdout/stderr."
	}
	desc = strings.Replace(desc, "Execute a command in the shell", "Execute a foreground read-only command in the shell", 1)
	return desc + " Only permission-classified read-only commands are allowed; shell operators, background execution, process preservation, and write-capable arguments are blocked."
}

func (readOnlyBash) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","description":"Read-only shell command to execute in the foreground. Must match the permission-layer read-only command policy."}},"required":["command"]}`)
}

func (b readOnlyBash) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if !permission.BashCommandIsReadOnly(args) {
		return "", tool.Blocked("blocked: read-only subagents can run only permission-classified foreground read-only commands")
	}
	return b.inner.Execute(ctx, args)
}

func (readOnlyBash) ReadOnly() bool { return true }

// TaskTool spawns a sub-agent in its own session for a focused sub-task. The
// sub-agent runs with a filtered tool whitelist and the same step budget shape
// as the parent (see Execute); its tool calls are forwarded to the parent's
// event stream nested under this call, while only its final assistant message is
// returned to the parent model. Use cases: keep noisy tool sequences (multi-file
// exploration, repeated grep / read_file) out of the parent's context budget, or
// parallel research across independent areas (the parallel-dispatch path picks
// these up only when readOnly, which task is not).
type TaskTool struct {
	imageInput                    *imageinput.Config
	prov                          provider.Provider
	pricing                       *provider.Pricing
	quoteContext                  *event.QuoteContext
	parentReg                     *tool.Registry
	maxSteps                      int
	reviewMaxSteps                int
	defaultSteps                  int
	contextWindow                 int
	compactRatio                  float64
	recentKeep                    int
	temperature                   float64
	archiveDir                    string
	keepPolicy                    KeepPolicy
	sysPrompt                     string
	gate                          Gate
	subagentModel, subagentEffort string
	resolveProvider               func(modelRef, effort string) (provider.Provider, *provider.Pricing, int, error)
	transcripts                   *SubagentStore
	workspaceRoot                 string
	baseModel                     string
	baseEffort                    string
	identityProfile               func(modelRef, effort string) (string, string)
	maxSubagentDepth              int
	ablation                      ablation.Set
	workspaceLease                *workspacelease.Owner
	// scheduler is the session-scoped concurrency + write-claim controller.
	// nil falls back to the legacy jobs.ReserveStart cap for background tasks.
	scheduler *SubagentScheduler
	// profileLookup resolves profile= names from the live Skill store without
	// embedding the name list in the tool schema (cache stability).
	profileLookup ProfileLookup
	// profileConfigModel/Effort look up persistent per-profile overrides
	// (agent.subagent_models / subagent_efforts).
	profileConfigModel  func(profile string) string
	profileConfigEffort func(profile string) string
	// bashSandboxEnforced reports whether OS sandbox can honour write roots
	// for bash inside path-bound writer sub-agents.
	bashSandboxEnforced func() bool
	// parallelWriterReadOnlyBash is the task-573 experimental fallback: when
	// BindWritePaths drops bash from a path-bound writer's registry (OS sandbox
	// cannot confine bash writes to the claim roots), re-admit the parent bash
	// wrapped in the read-only command classifier (readOnlyBash) so the child
	// regains read-only self-verification (timestamps, inspections) without any
	// write capability. Off (default) keeps the exact current behavior.
	parallelWriterReadOnlyBash bool
	// Task 265 audit-3 M2: the fork-only agent behaviours children inherit.
	compactionParallel bool
	contextBudget      bool
	researchBudget     bool

	// mailboxes is the session's running-subagent message channel (task 616):
	// persisted per-ref mailboxes under the subagents dir plus the process
	// steer registry. nil (switch off, or no persisted transcripts) keeps
	// send_message unregistered, publishes no handles, and drains nothing.
	mailboxes *subagentmailbox.Hub

	// fgRuns is the per-tool registry of running FOREGROUND (synchronous)
	// sub-agent cancels, keyed by transcript ref (tl1209). A foreground child
	// blocks inside the parent turn on the parent's ctx, which only the whole
	// turn's stop can cancel — this registry gives each run its own
	// context.WithCancel derived from that ctx so the desktop terminate button
	// can stop one child without tearing down the turn. Background children
	// never register here: their cancel channel is the jobs manager (Kill →
	// jobCtx), the same run-level ctx-cancel shape.
	fgRunsMu sync.Mutex
	fgRuns   map[string]foregroundRunEntry

	// mutationObserver is shared with spawned sub-agents for checkpoint capture.
	mutationObserver *checkpoint.MutationObserver
	// recoveryGate is the shared Auto Guard boundary for
	// this session (root + sub-agents). nil disables recovery in children.
	recoveryGate RecoveryGate
	writeRoots   *sandbox.WritableRootSet
	// capabilityRuntime is the session-shared MCP Host/specs substrate. Each
	// sub-agent gets its own use_capability frontend so ledger state stays
	// isolated while connections reuse the parent Host.
	capabilityRuntime *MCPCapabilityRuntime
}

// NewTaskToolWithOptions is the internal standard constructor for TaskTool.
// An empty SysPrompt still resolves to DefaultTaskSystemPrompt. No extra
// validation or default overrides are applied beyond the historical NewTaskTool
// behavior.
func NewTaskToolWithOptions(opts TaskToolOptions) *TaskTool {
	sysPrompt := opts.SysPrompt
	if sysPrompt == "" {
		sysPrompt = DefaultTaskSystemPrompt
	}
	return &TaskTool{
		imageInput:         opts.ImageInput,
		prov:               opts.Provider,
		pricing:            opts.Pricing,
		quoteContext:       opts.QuoteContext,
		parentReg:          opts.ParentRegistry,
		maxSteps:           opts.MaxSteps,
		reviewMaxSteps:     opts.ReviewMaxSteps,
		defaultSteps:       opts.SubagentDefaultSteps,
		contextWindow:      opts.ContextWindow,
		recentKeep:         opts.RecentKeep,
		compactRatio:       opts.CompactRatio,
		temperature:        opts.Temperature,
		archiveDir:         opts.ArchiveDir,
		keepPolicy:         opts.KeepPolicy,
		sysPrompt:          sysPrompt,
		gate:               opts.Gate,
		subagentModel:      opts.SubagentModel,
		subagentEffort:     opts.SubagentEffort,
		resolveProvider:    opts.ResolveProvider,
		maxSubagentDepth:   DefaultMaxSubagentDepth,
		compactionParallel: opts.CompactionParallel,
		contextBudget:      opts.ContextBudget,
		researchBudget:     opts.ResearchBudget,
	}
}

// NewTaskTool wires a task tool to the parent agent's environment so its
// sub-agents can use the same provider and tools. sysPrompt is the system
// prompt every sub-agent starts with; pass "" for DefaultTaskSystemPrompt. gate
// is the permission gate sub-agents inherit — pass the headless variant so
// deny rules still bite while autonomous sub-agents are never blocked on an
// interactive prompt (there is no UI to answer one).
//
// Compatibility wrapper: new call sites should prefer NewTaskToolWithOptions.
// The positional form is kept for at least one full iteration cycle.
//
// tl1666: the retired softCompactRatio / toolResultSnipRatio / compactForceRatio
// positions are gone — they carried no consumer since the multi-threshold
// compaction was replaced by the single CompactRatio knob.
func NewTaskTool(prov provider.Provider, pricing *provider.Pricing, parentReg *tool.Registry,
	maxSteps, contextWindow, recentKeep int, compactRatio, temperature float64, archiveDir, sysPrompt string, gate Gate,
	keepPolicy KeepPolicy, subagentModel, subagentEffort string, resolveProvider func(string, string) (provider.Provider, *provider.Pricing, int, error)) *TaskTool {
	return NewTaskToolWithOptions(TaskToolOptions{
		Provider:        prov,
		Pricing:         pricing,
		ParentRegistry:  parentReg,
		MaxSteps:        maxSteps,
		ContextWindow:   contextWindow,
		RecentKeep:      recentKeep,
		CompactRatio:    compactRatio,
		Temperature:     temperature,
		ArchiveDir:      archiveDir,
		SysPrompt:       sysPrompt,
		Gate:            gate,
		KeepPolicy:      keepPolicy,
		SubagentModel:   subagentModel,
		SubagentEffort:  subagentEffort,
		ResolveProvider: resolveProvider,
	})
}

// WithTranscripts enables persisted sub-agent transcript continuation for this
// task tool. The base model/effort are the parent provider identity used when no
// subagent override is configured.
func (t *TaskTool) WithTranscripts(store *SubagentStore, workspaceRoot, baseModel, baseEffort string) *TaskTool {
	t.transcripts = store
	t.workspaceRoot = strings.TrimSpace(workspaceRoot)
	t.baseModel = strings.TrimSpace(baseModel)
	t.baseEffort = strings.TrimSpace(baseEffort)
	return t
}

func (t *TaskTool) WithTranscriptIdentityResolver(resolve func(modelRef, effort string) (string, string)) *TaskTool {
	t.identityProfile = resolve
	return t
}

func (t *TaskTool) WithMaxSubagentDepth(depth int) *TaskTool {
	t.maxSubagentDepth = NormalizeMaxSubagentDepth(depth)
	return t
}

// WithAblation propagates the parent's benchmark arm so a sub-agent runs with
// the same subsystems switched off.
func (t *TaskTool) WithAblation(set ablation.Set) *TaskTool {
	t.ablation = set
	return t
}

// WithWorkspaceLease shares the parent's workspace-wide delivery write lease
// with every spawned sub-agent. A shared owner is required: independent owners
// in one session would deadlock when a child tries to write while its parent
// already retains the lease.
func (t *TaskTool) WithWorkspaceLease(owner *workspacelease.Owner) *TaskTool {
	t.workspaceLease = owner
	return t
}

// WithScheduler attaches the session-scoped concurrency and write-claim
// controller used by task, fleet, parallel_tasks, and profile skill runners.
func (t *TaskTool) WithScheduler(s *SubagentScheduler) *TaskTool {
	t.scheduler = s
	return t
}

// Scheduler returns the attached session scheduler (may be nil in unit tests).
func (t *TaskTool) Scheduler() *SubagentScheduler {
	if t == nil {
		return nil
	}
	return t.scheduler
}

type foregroundRunEntry struct {
	executionID string
	cancel      context.CancelFunc
}

// registerForegroundRun arms the per-ref cancel for one foreground sub-agent
// run (tl1209). Empty refs (ephemeral runs) are not addressable and stay
// unregistered; executionID isolates generations (tl1950) so a stale
// unregister or cancel request can never disturb a newer run of the same ref.
func (t *TaskTool) registerForegroundRun(ref, executionID string, cancel context.CancelFunc) {
	if t == nil || ref == "" || cancel == nil {
		return
	}
	t.fgRunsMu.Lock()
	if t.fgRuns == nil {
		t.fgRuns = make(map[string]foregroundRunEntry)
	}
	t.fgRuns[ref] = foregroundRunEntry{
		executionID: strings.TrimSpace(executionID),
		cancel:      cancel,
	}
	t.fgRunsMu.Unlock()
}

// unregisterForegroundRun disarms the per-ref cancel when it still belongs to
// executionID (empty executionID matches unconditionally for legacy callers)
// and releases the derived context. If a newer execution already replaced the
// entry, the newer entry is left untouched.
func (t *TaskTool) unregisterForegroundRun(ref, executionID string) {
	if t == nil || ref == "" {
		return
	}
	executionID = strings.TrimSpace(executionID)
	t.fgRunsMu.Lock()
	entry, ok := t.fgRuns[ref]
	matched := ok && (executionID == "" || entry.executionID == "" || entry.executionID == executionID)
	if matched {
		delete(t.fgRuns, ref)
	}
	t.fgRunsMu.Unlock()
	if matched && entry.cancel != nil {
		entry.cancel()
	}
}

// CancelSubagentRun cancels ONE running foreground (synchronous) sub-agent by
// transcript ref (tl1209): the child unwinds through the same cancelled
// outcome path a background job's Kill uses (SaveOutcome(cancelled) +
// child_cancelled lifecycle + cancelled tool result), while the parent turn
// keeps running. Background children are not reachable here — they cancel
// through the jobs manager, which is the existing async terminate channel.
// Reports whether a live foreground run was armed for the ref.
func (t *TaskTool) CancelSubagentRun(ref string) bool {
	return t.CancelSubagentRunExecution(ref, "")
}

// CancelSubagentRunExecution cancels one running foreground sub-agent only if
// its active generation matches expectedExecutionID (when non-empty). A stale
// cancel request from an earlier round returns false without touching the
// newer running generation (tl1950).
func (t *TaskTool) CancelSubagentRunExecution(ref, expectedExecutionID string) bool {
	ref = strings.TrimSpace(ref)
	expectedExecutionID = strings.TrimSpace(expectedExecutionID)
	if t == nil || ref == "" {
		return false
	}
	t.fgRunsMu.Lock()
	entry, ok := t.fgRuns[ref]
	t.fgRunsMu.Unlock()
	if !ok {
		return false
	}
	if expectedExecutionID != "" && entry.executionID != "" && entry.executionID != expectedExecutionID {
		return false
	}
	entry.cancel()
	return true
}

// WithProfileLookup enables task/fleet profile= resolution from the Skill store.
func (t *TaskTool) WithProfileLookup(lookup ProfileLookup) *TaskTool {
	t.profileLookup = lookup
	return t
}

// WithProfileConfigResolvers supplies persistent per-profile model/effort
// overrides (agent.subagent_models / subagent_efforts).
func (t *TaskTool) WithProfileConfigResolvers(model, effort func(profile string) string) *TaskTool {
	t.profileConfigModel = model
	t.profileConfigEffort = effort
	return t
}

// WithBashSandboxEnforced tells path-bound writer runs whether bash can keep
// the same write roots under the OS sandbox.
func (t *TaskTool) WithBashSandboxEnforced(fn func() bool) *TaskTool {
	t.bashSandboxEnforced = fn
	return t
}

// WithParallelWriterReadOnlyBash arms the task-573 experimental fallback: a
// path-bound (parallel) writer whose bash was dropped by BindWritePaths gets
// the parent bash re-admitted behind the readOnlyBash classifier. Off keeps
// bash absent exactly as before.
func (t *TaskTool) WithParallelWriterReadOnlyBash(on bool) *TaskTool {
	if t != nil {
		t.parallelWriterReadOnlyBash = on
	}
	return t
}

// WithCapabilityRuntime attaches the session-shared MCP runtime so ordinary and
// read-only sub-agents receive a stable use_capability frontend without
// inheriting dynamic mcp__* schemas.
func (t *TaskTool) WithCapabilityRuntime(rt *MCPCapabilityRuntime) *TaskTool {
	if t != nil {
		t.capabilityRuntime = rt
	}
	return t
}

// WithSubagentMailbox attaches the session's running-subagent message channel
// (task 616). nil (switch off / headless builds without persisted transcripts)
// keeps every pre-616 behavior: send_message stays unregistered, subagent
// runs publish no steer handles, and continue_from drains no mailboxes.
func (t *TaskTool) WithSubagentMailbox(hub *subagentmailbox.Hub) *TaskTool {
	if t != nil {
		t.mailboxes = hub
	}
	return t
}

// MailboxHub returns the attached message channel (nil when off).
func (t *TaskTool) MailboxHub() *subagentmailbox.Hub {
	if t == nil {
		return nil
	}
	return t.mailboxes
}

// mailboxForRun returns the mailbox for one prepared run: nil for ephemeral
// runs (empty ref), a disabled channel, or a nil run.
func (t *TaskTool) mailboxForRun(run *SubagentRun) *subagentmailbox.Mailbox {
	if t == nil || t.mailboxes == nil || run == nil || run.Ref == "" {
		return nil
	}
	return t.mailboxes.MailboxFor(run.Ref)
}

func (t *TaskTool) Name() string { return tool.HostTask }

// boundarySummary is the subagent tool-boundary summary embedded in the task
// tool description and schema. Task 572 (484-a): it must match the registry a
// sub-agent actually receives — when the host cannot enforce bash write roots
// (nil wiring fails closed the same way), BindWritePaths drops bash from
// explicit write_paths sub-agents, so the no-sandbox clause is appended;
// sandbox-enforcing hosts keep the historical text byte-identical.
func (t *TaskTool) boundarySummary() string {
	if t != nil && t.bashCanEnforceWriteRoots() {
		return subagentToolBoundarySummary
	}
	return subagentToolBoundarySummary + subagentToolBoundaryNoSandboxClause
}

func (t *TaskTool) Description() string {
	return "Spawn a sub-agent for a focused sub-task. Optional profile selects a runAs=subagent Skill whose body becomes the full system prompt (no implicit concise default). Optional write_paths declare non-overlapping write targets so background writers may run in parallel; omitting write_paths on a writer claims the whole workspace and serializes writers. The sub-agent runs in its own session with a filtered tool list (defaults to every parent tool, then applies the subagent boundary: " + t.boundarySummary() + "). Only its final answer is returned. When to dispatch: multi-file investigation or cross-module analysis that would flood this conversation with tool noise, research, review, or independent verification that deserves an independent perspective, and independent sub-tasks that can run in parallel. The bar is delegation benefit, not task weight — the sub-agent absorbs the tool noise and this conversation keeps only the conclusion. Dispatch these by default; do not do delegable sub-work inline, and do not judge a matching sub-task too small to delegate. Consolidate sub-tasks that share a reading surface into one sub-agent so shared input is read once, and dispatch independent domains in parallel. Once a search or investigation is dispatched here, do not run the same search yourself — wait for the result. Do not dispatch for single-file, single-step changes — do those yourself. Long sub-agents (roughly 40+ tool calls) compact their own session, which folds intermediate evidence into summaries — when the deliverable must stay exact (shas, paths, readings), have the sub-agent write_file its evidence to disk as it goes and end the final answer with that path."
}

func (t *TaskTool) Schema() json.RawMessage {
	return json.RawMessage(`{
"type":"object",
"properties":{
  "prompt":{"type":"string","description":"What the sub-agent should accomplish. Be specific about the deliverable — the sub-agent does not see this conversation."},
  "description":{"type":"string","description":"Short label for the sub-task (3-7 words), in the user's language, active voice. Surfaced in the dispatch line so the user sees what's running - and the user reads this label without seeing the prompt: say what the sub-agent will do (e.g. \"Survey compact chain tests\"), not the tool list it will use. Avoid words like \"complex\" or \"risk\"."},
  "profile":{"type":"string","description":"Optional runAs=subagent profile name. Resolved at runtime from the Skill store; explicit names may invoke invocation=manual profiles. The profile body becomes the full system prompt."},
  "write_paths":{"type":"array","items":{"type":"string"},"description":"Optional workspace-relative or absolute file/directory paths this writer may modify. Globs and workspace escapes are rejected. Writers without write_paths claim the whole workspace (serializing against every other writer claim). Non-overlapping paths allow parallel writers up to max_parallel_writers. In fleet, multiple whole-workspace claims fail preflight before any task starts."},
  "tools":{"type":"array","items":{"type":"string"},"description":"Optional tool whitelist. When profile sets allowed-tools, this list is intersected (call args cannot expand profile permissions). ` + t.boundarySummary() + `"},
  "max_steps":{"type":"integer","description":"Optional cap on tool-call rounds. Defaults to two-thirds of the parent's cap (min 12); a configured subagent_default_steps override wins.","minimum":1},
  "run_in_background":{"type":"boolean","description":"Run the sub-agent asynchronously: returns a job id immediately and keeps working across turns. Collect its final answer with wait, and you'll be notified when it finishes. Use for long, independent sub-tasks you don't need to block on right now."},
  "model":{"type":"string","description":"Optional model override for the sub-agent (a configured provider/model name). Precedence: persistent profile config, this argument, profile frontmatter, global subagent default, parent model."},
  "effort":{"type":"string","description":"Optional reasoning effort for the sub-agent (e.g. high, max). Same precedence as model."},
  "continue_from":{"type":"string","description":"Continue a prior compatible subagent transcript in the current conversation context. Pass only the 'sa_...' value from the prior result's 'Subagent reference: ...' line. If the ref belongs to an ancestor conversation, the framework continues a current-conversation copy."}
},
"required":["prompt"]
}`)
}

// ReadOnly is false: a sub-agent can invoke any whitelisted tool, including
// writers. Conservative classification keeps the parallel-dispatch path from
// running two sub-agents at once and letting their writes race.
func (t *TaskTool) ReadOnly() bool { return false }

// ResolveProfile extracts model/effort from task args (and optional profile
// overrides) for dispatch-line display. Runtime execution re-resolves with the
// full precedence chain.
func (t *TaskTool) ResolveProfile(args json.RawMessage) *event.Profile {
	var p struct {
		Model   string `json:"model"`
		Effort  string `json:"effort"`
		Profile string `json:"profile"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return nil
	}
	profileModel, profileEffort := "", ""
	configModel, configEffort := "", ""
	if name := strings.TrimSpace(p.Profile); name != "" {
		if def, err := ResolveProfileDefinition(t.profileLookup, name); err == nil {
			profileModel, profileEffort = def.Model, def.Effort
		}
		if t.profileConfigModel != nil {
			configModel = t.profileConfigModel(name)
		}
		if t.profileConfigEffort != nil {
			configEffort = t.profileConfigEffort(name)
		}
	}
	model, effort := ResolveModelEffort(
		configModel, configEffort,
		p.Model, p.Effort,
		profileModel, profileEffort,
		t.subagentModel, t.subagentEffort,
	)
	if model == "" && effort == "" {
		return nil
	}
	return &event.Profile{Model: model, Effort: effort}
}

// ReadOnlyTaskTool runs an isolated sub-agent with a strictly read-only tool
// registry. It intentionally omits transcript continuation/fork controls so the
// call has no durable host side effects.
//
// Task 118 (opt-in): with the read-only-background experiment on, the schema
// also offers run_in_background. Read-only dispatch was the last path that could
// only block the main chain: across the local session corpus 12/12 read-only
// dispatches ran in the foreground while 34/38 writer tasks already ran in the
// background, so research - the most delegable work - was the part that
// serialized. Off by default, because a background run is a durable host side
// effect and the tool's contract is that it has none.
type ReadOnlyTaskTool struct {
	task *TaskTool
	// allowBackground is written once during boot and read-only afterwards.
	allowBackground bool
}

func NewReadOnlyTaskTool(task *TaskTool) *ReadOnlyTaskTool {
	return &ReadOnlyTaskTool{task: task}
}

// WithBackgroundExecution exposes the optional run_in_background argument on the
// read-only path (task 118). Returns the tool so boot can chain it.
func (r *ReadOnlyTaskTool) WithBackgroundExecution(allow bool) *ReadOnlyTaskTool {
	if r != nil {
		r.allowBackground = allow
	}
	return r
}

func (*ReadOnlyTaskTool) Name() string { return tool.HostReadOnlyTask }

func (*ReadOnlyTaskTool) Description() string {
	return "Spawn a read-only research sub-agent for a focused investigation. The sub-agent runs in an isolated, ephemeral session with read-only tools only; bash is wrapped to allow only permission-classified foreground read-only commands. It cannot write files, install capabilities, mutate memory, run background jobs, continue/fork transcripts, or delegate to writer-capable agents. Read-only nested delegation may be available until max_subagent_depth is reached. Only its final answer is returned. When to dispatch: multi-file investigation or cross-module analysis that would flood this conversation with tool noise, research, review, or independent verification that deserves an independent perspective, and independent research sub-tasks that can run in parallel. The bar is delegation benefit, not task weight — the sub-agent absorbs the tool noise and this conversation keeps only the conclusion. Dispatch these by default; do not do delegable research inline, and do not judge a matching sub-task too small to delegate. Once a search or investigation is dispatched here, do not run the same search yourself — wait for the result. Do not dispatch for single-file, single-step lookups — read those yourself."
}

func (r *ReadOnlyTaskTool) Schema() json.RawMessage {
	background := ""
	if r != nil && r.allowBackground {
		background = `,
  "run_in_background":{"type":"boolean","description":"Run the read-only sub-agent asynchronously: returns a job id immediately and keeps researching across turns. Collect its final answer with wait, and you'll be notified when it finishes. Use for long investigations you don't need to block on right now — read-only research is the safest thing to run in the background."}`
	}
	return json.RawMessage(`{
"type":"object",
"properties":{
  "prompt":{"type":"string","description":"What the read-only sub-agent should investigate. Be specific about the evidence or summary to return — the sub-agent does not see this conversation."},
  "description":{"type":"string","description":"Short label for the read-only sub-task (3-7 words), in the user's language, active voice. Surfaced in the dispatch line so the user sees what's running - and the user reads this label without seeing the prompt: say what the sub-agent will investigate (e.g. \"Survey compact chain tests\"), not the tool list it will use. Avoid words like \"complex\" or \"risk\"."},
  "tools":{"type":"array","items":{"type":"string"},"description":"Optional read-only tool whitelist. Writer, installer, memory mutation, background job, and delegation tools are never exposed."},
  "max_steps":{"type":"integer","description":"Optional cap on tool-call rounds. Defaults to two-thirds of the parent's cap (min 12); a configured subagent_default_steps override wins.","minimum":1},
  "model":{"type":"string","description":"Optional model override for the sub-agent (a configured provider/model name)."},
  "effort":{"type":"string","description":"Optional reasoning effort for the sub-agent (e.g. high, max)."}` + background + `
},
"required":["prompt"]
}`)
}

func (*ReadOnlyTaskTool) ReadOnly() bool { return true }

// PlanModeSafe reports true: read_only_task spawns a strictly read-only research
// sub-agent (no writers, installers, memory mutation, background jobs, or
// delegation), so it is safe to run while planning.
func (*ReadOnlyTaskTool) PlanModeSafe() bool { return true }

func (r *ReadOnlyTaskTool) ResolveProfile(args json.RawMessage) *event.Profile {
	if r == nil || r.task == nil {
		return nil
	}
	return r.task.ResolveProfile(args)
}

func (r *ReadOnlyTaskTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if r == nil || r.task == nil {
		return "", fmt.Errorf("read_only_task is not configured")
	}
	var p struct {
		Prompt          string   `json:"prompt"`
		Description     string   `json:"description"`
		Tools           []string `json:"tools"`
		MaxSteps        int      `json:"max_steps"`
		Model           string   `json:"model"`
		Effort          string   `json:"effort"`
		RunInBackground bool     `json:"run_in_background"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	// Every entry point compiles to a spec and runs through RunProfileSpec, so a
	// boundary added there cannot be missed by one caller. read_only_task keeps
	// its own promise of no durable side effects through Ephemeral.
	// Task 118: run_in_background is honored only while the experiment is on, so
	// the default schema and behaviour stay exactly as they were.
	background := p.RunInBackground && r.allowBackground
	spec, err := r.task.buildTaskSpec(ctx, p.Prompt, p.Description, "", nil, p.Tools, p.MaxSteps, p.Model, p.Effort, "", "", background, true)
	if err != nil {
		return "", err
	}
	spec.Worker.SystemPrompt = DefaultReadOnlyTaskSystemPrompt
	// tl1950: persist read-only research sub-agent transcripts whenever a
	// persisted parent session (and transcript store) is active so the child
	// receives a sa_... ref and can be woken/reused via send_message instead of
	// re-spawning from scratch. Headless runs without a parent session stay
	// ephemeral; the strictly read-only tool boundary is untouched.
	hasPersistedParent := strings.TrimSpace(ParentSession(ctx)) != "" && r.task.transcripts != nil
	spec.Context.Ephemeral = !hasPersistedParent && !SubagentTranscriptPersistenceRequested(ctx)
	return r.task.RunProfileSpec(ctx, spec)
}

func (t *TaskTool) effectiveProfile(model, effort string) (string, string) {
	model = strings.TrimSpace(model)
	effort = strings.TrimSpace(effort)
	if model == "" {
		model = strings.TrimSpace(t.subagentModel)
	}
	if effort == "" {
		effort = strings.TrimSpace(t.subagentEffort)
	}
	return model, effort
}

func (t *TaskTool) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	var p struct {
		Prompt          string   `json:"prompt"`
		Description     string   `json:"description"`
		Profile         string   `json:"profile"`
		WritePaths      []string `json:"write_paths"`
		Tools           []string `json:"tools"`
		MaxSteps        int      `json:"max_steps"`
		RunInBackground bool     `json:"run_in_background"`
		Model           string   `json:"model"`
		Effort          string   `json:"effort"`
		ContinueFrom    string   `json:"continue_from"`
		ForkFrom        string   `json:"fork_from"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return "", fmt.Errorf("invalid args: %w", err)
	}
	if strings.TrimSpace(p.Prompt) == "" {
		return "", fmt.Errorf("prompt is required")
	}

	spec, err := t.buildTaskSpec(ctx, p.Prompt, p.Description, p.Profile, p.WritePaths, p.Tools, p.MaxSteps, p.Model, p.Effort, p.ContinueFrom, p.ForkFrom, p.RunInBackground, false)
	if err != nil {
		return "", err
	}
	return t.RunProfileSpec(ctx, spec)
}

// buildTaskSpec resolves profile, tools, model/effort, and write claims for a
// single task/fleet item. forceReadOnly forces the read-only registry.
func (t *TaskTool) buildTaskSpec(ctx context.Context, prompt, description, profile string, writePaths, tools []string, maxSteps int, model, effort, continueFrom, forkFrom string, background, forceReadOnly bool) (spec ProfileExecSpec, err error) {
	// tl1293: the spec build (profile lookup, claims) sits before the open
	// window's trace starts, so a slow dispatch needs its own guard line —
	// same slow-only convention as bootTimelineNoteSlotWait (threshold only
	// filters the common zero-cost case).
	specStart := time.Now()
	defer func() {
		if d := time.Since(specStart); d > 200*time.Millisecond {
			slog.Info("subagent: spec build slow", "profile", profile, "elapsed_ms", d.Milliseconds())
		}
	}()
	spec = ProfileExecSpec{
		Task:    TaskSpec{Objective: prompt, Description: description},
		Worker:  WorkerSpec{Kind: "task", Name: "task", SystemPrompt: t.sysPrompt},
		Grant:   CapabilityGrant{CallTools: tools},
		Context: ContextRequest{ContinueFrom: strings.TrimSpace(continueFrom), ForkFrom: strings.TrimSpace(forkFrom)},
		Sched:   SchedulerPolicy{MaxSteps: maxSteps, RunInBackground: background, Nested: SubagentDepth(ctx) > 0},
	}
	profile = strings.TrimSpace(profile)
	readOnly := forceReadOnly
	var profileTools []string
	var profileModel, profileEffort string
	if profile != "" {
		def, err := ResolveProfileDefinition(t.profileLookup, profile)
		if err != nil {
			return ProfileExecSpec{}, err
		}
		spec.Worker.Profile = def.Name
		spec.Worker.Name = def.Name
		spec.Worker.Kind = "skill"
		spec.Worker.SystemPrompt = def.Body
		spec.Worker.UseProfilePrompt = true
		profileTools = def.AllowedTools
		profileModel, profileEffort = def.Model, def.Effort
		if def.ReadOnly {
			readOnly = true
		}
	}
	spec.Grant.ReadOnly = readOnly
	spec.Grant.ProfileTools = profileTools

	configModel, configEffort := "", ""
	if profile != "" {
		if t.profileConfigModel != nil {
			configModel = t.profileConfigModel(profile)
		}
		if t.profileConfigEffort != nil {
			configEffort = t.profileConfigEffort(profile)
		}
	}
	spec.Worker.Model, spec.Worker.Effort = ResolveModelEffort(
		configModel, configEffort,
		model, effort,
		profileModel, profileEffort,
		t.subagentModel, t.subagentEffort,
	)

	if !readOnly {
		// Every writer carries a claim. Omitting write_paths conservatively claims
		// the whole workspace, including foreground task calls, so they cannot
		// bypass an already-running background/fleet writer claim. Direct legacy
		// TaskTool constructions without a workspace/scheduler keep their old
		// no-claim behavior; production boot always configures both.
		requireClaim := t.scheduler != nil || strings.TrimSpace(t.workspaceRoot) != "" || background || len(writePaths) > 0
		claims, err := t.resolveWriterClaims(writePaths, requireClaim)
		if err != nil {
			return ProfileExecSpec{}, err
		}
		spec.Grant.WritePaths = claims
		if requireClaim && claims.Empty() {
			return ProfileExecSpec{}, fmt.Errorf("writer claim resolved empty")
		}
	} else if len(writePaths) > 0 {
		return ProfileExecSpec{}, fmt.Errorf("write_paths is not valid for read-only tasks")
	}
	return spec, nil
}

func (t *TaskTool) resolveWriterClaims(writePaths []string, requireClaim bool) (WritePathSet, error) {
	if len(writePaths) > 0 {
		return NormalizeWritePaths(t.workspaceRoot, writePaths)
	}
	if !requireClaim {
		return WritePathSet{}, nil
	}
	return WholeWorkspaceWriteClaim(t.workspaceRoot)
}

type subagentDispatchMeta struct {
	Ref         string
	JobID       string
	ExecutionID string
}

// RunProfileSpec executes a unified profile/task specification. Shared by task,
// fleet items, and boot-wired skill runners so prompt, tools, claims, and
// scheduling cannot drift across entry points.
func (t *TaskTool) RunProfileSpec(ctx context.Context, spec ProfileExecSpec) (string, error) {
	res, _, err := t.runProfileSpec(ctx, spec)
	return res, err
}

func (t *TaskTool) runProfileSpec(ctx context.Context, spec ProfileExecSpec) (result string, dispatchMeta subagentDispatchMeta, err error) {
	if t == nil {
		return "", subagentDispatchMeta{}, fmt.Errorf("task tool is not configured")
	}
	// Per-child progress tracker: converts the child's reasoning/text/notice/
	// retrying into reserved ToolProgress previews and guarantees exactly one
	// terminal status (completed/cancelled/failed). The background job owns
	// finish after handoff; every other exit finishes here, including
	// validation errors and panics.
	trk := newSubagentProgressTracker(ctx, subSink(ctx))
	backgroundHandoff := false
	defer func() {
		if backgroundHandoff {
			return
		}
		RecordSubagentUsage(ctx, trk.usageSummary())
		if p := recover(); p != nil {
			trk.finish(nil, fmt.Errorf("panic: %v", p))
			panic(p)
		}
		trk.finish(ctx.Err(), err)
	}()
	if !spec.Sched.RunInBackground {
		trk.running()
	}
	if strings.TrimSpace(spec.Task.Objective) == "" {
		return "", subagentDispatchMeta{}, fmt.Errorf("prompt is required")
	}
	if strings.TrimSpace(spec.Worker.SystemPrompt) == "" {
		if spec.Worker.UseProfilePrompt {
			return "", subagentDispatchMeta{}, fmt.Errorf("profile system prompt is empty")
		}
		spec.Worker.SystemPrompt = t.sysPrompt
	}

	// tl1293: open-window instrumentation (pure timing, one summary line; see
	// subagent_open_trace.go). Runs at spec entry so the summary's total covers
	// registry/transcript/runtime/slot plus the first request phases.
	openMode := "fg"
	if spec.Sched.RunInBackground {
		openMode = "bg"
	}
	openTr := newSubagentOpenTrace(openMode)
	openTr.describe(spec.Worker.Name, "")
	ctx = withSubagentOpenTrace(ctx, openTr)

	// tl1537: 普通派发也装载运行中 transcript autosave——透明不只在工作流节点
	// （zcode 标杆全程可看）。门控语义保留：标记仍是 ctx opt-in 机制（工作流
	// runner tl1434 的装载点原样不动，已装则不重复包一层），此处只给普通派发
	// 补装；运行中快照仍受 run.Ref != "" 门（ephemeral 空 ref 照旧 preview-only）。
	if !subagentTranscriptAutosaveFrom(ctx) {
		ctx = WithSubagentTranscriptAutosave(ctx)
	}

	ctx, maxSteps := t.childMaxStepsForSpec(ctx, &spec)
	childDepth, err := t.nextSubagentDepth(ctx)
	if err != nil {
		return "", subagentDispatchMeta{}, err
	}

	toolNames, err := IntersectToolLists(t.parentReg, spec.Grant.ProfileTools, spec.Grant.CallTools)
	if err != nil {
		return "", subagentDispatchMeta{}, err
	}
	subReg, childWriteRoots, err := t.buildSubagentRegistry(spec, toolNames, childDepth)
	if err != nil {
		return "", subagentDispatchMeta{}, err
	}
	openTr.mark("registry")

	modelRef, effortRef := spec.Worker.Model, spec.Worker.Effort
	usageModelRef := t.usageModelRef(modelRef, effortRef)
	parentID, parentSink, _, _ := CallContext(ctx)
	var persistedWritePaths []string
	if !spec.Grant.ReadOnly && !spec.Grant.WritePaths.WholeWorkspace && len(spec.Grant.WritePaths.Paths) > 0 {
		persistedWritePaths = spec.Grant.WritePaths.Paths
	}
	run, err := t.prepareTranscriptRunWithSpec(ctx, subReg, modelRef, effortRef, spec.Context.parentSession(ctx), parentID, spec.Context.ContinueFrom, spec.Context.ForkFrom, spec.Worker.SystemPrompt, spec.Worker.Kind, spec.Worker.Name, spec.Task.Description, spec.Worker.Profile, spec.Grant.ReadOnly, spec.Grant.CallTools, persistedWritePaths)
	if err != nil {
		return "", subagentDispatchMeta{}, err
	}
	// tl1950 × tl1951 并集：ensureAgentID 必须在 run 就位之后——ref 非空（持久化/
	// 续跑）取 ref，ref 为空（ephemeral）回填 parentID 或随机 id。
	run.ensureAgentID(parentID)
	run.markRunStart()
	dispatchMeta.Ref = run.Ref
	dispatchMeta.ExecutionID = run.ExecutionID
	// tl1980 跨进程/跨身份 trace 关联：子代理派发落一行 link（parent=父 agent
	// 身份，trace_id=子 ref）——观测面「子代理 trace 与父会话 trace 关联展示」
	// 的关联边。一行/派发，频率有界；只携带 id，红线同 span。
	turntrace.Link("subagent", parentID, run.Ref)
	openTr.describe(spec.Worker.Name, run.Ref)
	openTr.mark("transcript")
	prov, pricing, ctxWin, err := t.resolveSubSessionRuntime(modelRef, effortRef)
	if err != nil {
		res, failErr := t.failBeforeSubagentRelease(run, fmt.Errorf("sub-agent profile: %w", err))
		return res, dispatchMeta, failErr
	}
	openTr.mark("runtime")
	// 任务616: the mailbox is keyed by this run's own ref. Ephemeral runs
	// (empty ref) get nil and publish nothing.
	mailbox := t.mailboxForRun(run)
	// 任务440: stamp the persisted transcript ref onto the progress preview
	// stream so the frontend can bind the live card to the on-disk transcript
	// (the dock live view reads through the ref). Empty for ephemeral runs.
	trk.setRef(run.Ref)
	// tl1434: 同一处把 ref 登记进派发方装的 ctx sink——工作流节点详情的
	// 「工作过程」只读回放靠它建立 nodeId→执行实例关联（ephemeral 空 ref
	// 为 no-op，legacy 无 sink 路径零成本）。
	RecordSubagentRef(ctx, run.Ref)
	lifecyclePhase := "child_created"
	if strings.TrimSpace(spec.Context.ContinueFrom) != "" || strings.TrimSpace(spec.Context.ForkFrom) != "" {
		lifecyclePhase = "child_resume"
	}
	// Task 557: the lifecycle payload carries background ownership so the
	// desktop foreground-subagent registry can skip job-owned children (they
	// are already represented by their job row). The flag comes from the spec
	// routing here, and from the background-job context marker for fleet
	// children running under a backgrounded fleet.
	emitSubagentLifecycle(parentSink, lifecyclePhase, parentID, spec.Worker.Name, usageModelRef, effortRef, run, nil, spec.Sched.RunInBackground || BackgroundOwnedLifecycle(ctx))

	isWriter := !spec.Grant.ReadOnly
	acquireReq := AcquireRequest{
		Writer:     isWriter,
		WritePaths: spec.Grant.WritePaths,
		Nested:     spec.Sched.Nested,
		Label:      textutil.First(spec.Task.Description, spec.Worker.Name, "task"),
	}
	// Defensive fallback for callers that manually construct a background spec
	// instead of going through buildTaskSpec.
	if isWriter && spec.Grant.WritePaths.Empty() && spec.Sched.RunInBackground {
		whole, werr := WholeWorkspaceWriteClaim(t.workspaceRoot)
		if werr != nil {
			res, failErr := t.failBeforeSubagentRelease(run, werr)
			return res, dispatchMeta, failErr
		}
		acquireReq.WritePaths = whole
		spec.Grant.WritePaths = whole
	}

	recoveryTaskID := subagentRecoveryTaskID(ctx, run.Ref)
	backgroundWriter := (spec.Sched.RunInBackground || spec.Sched.BackgroundWriter) && !spec.Grant.ReadOnly
	var mutationObserver *checkpoint.MutationObserver
	if t.mutationObserver != nil {
		turn := t.mutationObserver.OwnershipTurn()
		mutationObserver = t.mutationObserver.CloneForSubagent(recoveryTaskID, turn, backgroundWriter)
	}
	runSession := func(runCtx context.Context, sink event.Sink, writerAlreadyRegistered bool) (string, error) {
		// tl1293: close the dispatch segment (fg≈0ms; bg=job scheduling queue)
		// and observe the child's event stream until the first content event
		// emits the summary line; finish() covers error paths without output.
		openTr.mark("dispatch")
		defer openTr.finish()
		sink = openTr.wrapSink(sink)
		if mutationObserver != nil && backgroundWriter && !writerAlreadyRegistered {
			turn := mutationObserver.OwnershipTurn()
			if err := mutationObserver.RegisterWriter(recoveryTaskID, "background_subagent", turn); err != nil {
				return "", err
			}
			defer mutationObserver.UnregisterWriter(recoveryTaskID)
		}
		prompt := composeChildTaskPrompt(spec)
		// tl1434 追加：工作流派发（ctx 显式装载标记）在子代理运行期间周期快照
		// transcript——运行中节点的「工作过程」靠它做到已写盘部分即时可读。
		// stop 先于本闭包返回，因此终态 SaveOutcome（两个调用方都在 runSession
		// 返回之后）永远没有并发写者；普通委派无标记，落盘形态逐字节不变。
		if subagentTranscriptAutosaveFrom(runCtx) && run.Ref != "" && run.store != nil {
			stopAutosave := run.store.startTranscriptAutosave(run)
			defer stopAutosave()
		}
		// 任务616: a continued transcript receives everything that arrived in
		// the source ref's mailbox while the sub-agent was not running. The
		// drain happens at run start so messages sent in the park window are
		// delivered exactly once and marked delivered on disk.
		if block := t.mailboxes.DrainForContinue(spec.Context.ContinueFrom); block != "" {
			prompt = block + "\n\n" + prompt
		}
		if spec.Grant.ReadOnly {
			return t.runReadOnlySubSession(runCtx, prompt, subReg, sink, maxSteps, prov, pricing, ctxWin, run.Session, childDepth, recoveryTaskID, run.Ref, usageModelRef, mutationObserver, mailbox)
		}
		return t.runSubSession(WithSubagentWriteClaim(runCtx, spec.Grant.WritePaths), prompt, subReg, sink, maxSteps, prov, pricing, ctxWin, run.Session, childDepth, recoveryTaskID, run.Ref, usageModelRef, mutationObserver, childWriteRoots, mailbox)
	}

	if spec.Sched.RunInBackground {
		result, jobID, runErr, handedOff := t.runBackgroundProfileSpec(ctx, spec, run, trk, parentID, parentSink, usageModelRef, effortRef, runSession, acquireReq, mutationObserver, backgroundWriter, recoveryTaskID)
		dispatchMeta.JobID = jobID
		backgroundHandoff = handedOff
		return result, dispatchMeta, runErr
	}

	// Foreground: acquire a slot (queue if needed), then run synchronously.
	releaseSlot, claimID, err := t.acquireSlot(ctx, acquireReq)
	if err != nil {
		res, failErr := t.failedSubagentResult(run, err)
		return res, dispatchMeta, failErr
	}
	openTr.mark("slot")
	defer releaseSlot()
	defer run.Release()
	ctx = WithSubagentClaimID(ctx, claimID)
	emitSubagentLifecycle(parentSink, "child_running", parentID, spec.Worker.Name, usageModelRef, effortRef, run, nil, BackgroundOwnedLifecycle(ctx))
	// tl1209: the child runs on a cancel derived from the turn ctx and armed in
	// the per-ref registry, so a single foreground sub-agent can be terminated
	// (CancelSubagentRun) without cancelling the whole turn. The unregister's
	// trailing cancel releases the derived context on every exit path.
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
	var releaseStart func()
	if t.scheduler == nil {
		var running int
		var okReserve bool
		releaseStart, running, okReserve = jm.ReserveStartForSession(jobs.SessionFromContext(ctx), "task", maxConcurrentBackgroundTasks)
		if !okReserve {
			result, err := t.failBeforeSubagentRelease(run, fmt.Errorf("%d background tasks are already running for this session (limit %d); collect their results with wait — or run this sub-task in the foreground — before starting more", running, maxConcurrentBackgroundTasks))
			return result, "", err, false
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
			return result, "", saveErr, false
		}
	}
	writerRegistered := false
	if mutationObserver != nil && backgroundWriter {
		turn := mutationObserver.OwnershipTurn()
		if err := mutationObserver.RegisterWriter(recoveryTaskID, "background_subagent", turn); err != nil {
			releaseStart()
			result, saveErr := t.failBeforeSubagentRelease(run, err)
			return result, "", saveErr, false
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
	queuedNote := ""
	if t.scheduler != nil {
		queuedNote = " It may wait in the session queue until a concurrency/write slot is free."
	}
	if run != nil && run.Ref != "" {
		return fmt.Sprintf("Started background task %q (%s).%s\n%s\nIt runs across turns; collect its final answer with wait (or wait will return it once done), and you'll be notified when it finishes.", job.ID, label, queuedNote, FormatSubagentReference(run)), job.ID, nil, true
	}
	return fmt.Sprintf("Started background task %q (%s).%s It runs across turns; collect its final answer with wait (or wait will return it once done), and you'll be notified when it finishes.", job.ID, label, queuedNote), job.ID, nil, true
}

func (t *TaskTool) acquireSlot(ctx context.Context, req AcquireRequest) (func(), int64, error) {
	noop := func() {}
	if t.scheduler == nil {
		return noop, 0, nil
	}
	return t.scheduler.AcquireWithID(ctx, req)
}

func (t *TaskTool) bashCanEnforceWriteRoots() bool {
	if t != nil && t.bashSandboxEnforced != nil {
		return t.bashSandboxEnforced()
	}
	return false
}

func (t *TaskTool) prepareTranscriptRunWithPrompt(ctx context.Context, subReg *tool.Registry, modelRef, effortRef, parentSession, parentID, continueFrom, legacyForkFrom, systemPrompt, kind, name, description string) (*SubagentRun, error) {
	return t.prepareTranscriptRunWithSpec(ctx, subReg, modelRef, effortRef, parentSession, parentID, continueFrom, legacyForkFrom, systemPrompt, kind, name, description, "", false, nil, nil)
}

func (t *TaskTool) prepareTranscriptRunWithSpec(ctx context.Context, subReg *tool.Registry, modelRef, effortRef, parentSession, parentID, continueFrom, legacyForkFrom, systemPrompt, kind, name, description, profile string, readOnly bool, callTools, writePaths []string) (*SubagentRun, error) {
	continueFrom = strings.TrimSpace(continueFrom)
	legacyForkFrom = strings.TrimSpace(legacyForkFrom)
	parentSession = strings.TrimSpace(parentSession)
	if continueFrom != "" && legacyForkFrom != "" {
		return nil, fmt.Errorf("continue_from and fork_from are mutually exclusive; pass only continue_from")
	}
	if t.transcripts == nil {
		return nil, fmt.Errorf("subagent transcript store is required")
	}
	if systemPrompt == "" {
		systemPrompt = t.sysPrompt
	}
	if kind == "" {
		kind = "task"
	}
	if name == "" {
		name = "task"
	}
	if parentSession == "" {
		if continueFrom != "" || legacyForkFrom != "" {
			return nil, fmt.Errorf("subagent continuation requires a persisted session; none is active in this run")
		}
		return EphemeralSubagentRun(systemPrompt), nil
	}
	identityModel, identityEffort := t.effectiveIdentity(modelRef, effortRef)
	spec := SubagentSpec{
		Kind:             kind,
		Name:             name,
		Description:      description,
		WorkspaceRoot:    t.workspaceRoot,
		ParentSession:    parentSession,
		ParentToolCallID: parentID,
		SystemPrompt:     systemPrompt,
		Registry:         subReg,
		ToolContext:      childToolIdentityContext(ctx),
		Model:            identityModel,
		Effort:           identityEffort,
		Profile:          profile,
		ReadOnly:         readOnly,
		CallTools:        callTools,
		WritePaths:       writePaths,
		ResumedFrom:      textutil.First(continueFrom, legacyForkFrom),
	}
	if continueFrom != "" {
		return t.transcripts.PrepareContinue(continueFrom, spec)
	}
	if legacyForkFrom != "" {
		return t.transcripts.PrepareLegacyForkFrom(legacyForkFrom, spec)
	}
	return t.transcripts.PrepareFresh(spec)
}

func childToolIdentityContext(ctx context.Context) context.Context {
	ctx = tool.WithoutGoalTurnRecorder(ctx)
	// tl1472: a child session must not create goals for its parent.
	ctx = tool.WithoutGoalCreator(ctx)
	ctx = memory.WithoutQueue(ctx)
	ctx = jobs.WithoutManager(ctx)
	return planmode.WithActive(ctx, PlanModeFromContext(ctx))
}

func (t *TaskTool) effectiveIdentity(modelRef, effort string) (string, string) {
	if t.identityProfile != nil {
		model, eff := t.identityProfile(modelRef, effort)
		return strings.TrimSpace(model), strings.TrimSpace(eff)
	}
	return t.effectiveModelIdentity(modelRef), t.effectiveEffortIdentity(effort)
}

// usageModelRef returns the canonical provider/model identity of the runtime
// selected for a child. The resolver expands aliases and supplies the parent
// model when no child override is configured.
func (t *TaskTool) usageModelRef(modelRef, effort string) string {
	model, _ := t.effectiveIdentity(modelRef, effort)
	if model != "" {
		return model
	}
	return textutil.First(modelRef, t.baseModel, t.subagentModel)
}

func (t *TaskTool) effectiveModelIdentity(modelRef string) string {
	if strings.TrimSpace(modelRef) != "" {
		return strings.TrimSpace(modelRef)
	}
	return strings.TrimSpace(t.baseModel)
}

func (t *TaskTool) effectiveEffortIdentity(effort string) string {
	if strings.TrimSpace(effort) != "" {
		return strings.TrimSpace(effort)
	}
	return strings.TrimSpace(t.baseEffort)
}

// buildSubReg returns the sub-agent's tool set: the named whitelist (minus
// unavailable sub-agent tools), or every parent tool except those tools.
func (t *TaskTool) buildSubReg(names []string, childDepth int) *tool.Registry {
	return SubagentToolRegistryForDepthWithRuntime(t.parentReg, names, childDepth, t.maxDepth(), t.capabilityRuntime)
}

func (t *TaskTool) maxDepth() int {
	if t == nil {
		return DefaultMaxSubagentDepth
	}
	if t.maxSubagentDepth == 0 {
		return DefaultMaxSubagentDepth
	}
	return NormalizeMaxSubagentDepth(t.maxSubagentDepth)
}

func (t *TaskTool) nextSubagentDepth(ctx context.Context) (int, error) {
	current := SubagentDepth(ctx)
	next := current + 1
	maxDepth := t.maxDepth()
	if next > maxDepth {
		return 0, fmt.Errorf("subagent delegation depth limit reached (max_subagent_depth=%d)", maxDepth)
	}
	return next, nil
}

func (t *restrictedCapabilityProxy) ClassifyCall(args json.RawMessage) tool.CallClass {
	if t == nil || t.check(args) != nil {
		return tool.CallClass{}
	}
	classifier, ok := t.Tool.(tool.BatchClassifier)
	if !ok {
		return tool.CallClass{}
	}
	return classifier.ClassifyCall(args)
}

// Description is fixed: never embed dynamic capability IDs (they change with
// MCP install/tool-list and would break the stable provider tool prefix).
func (t *restrictedCapabilityProxy) Description() string {
	return t.Tool.Description()
}

func (t *restrictedCapabilityProxy) check(args json.RawMessage) error {
	var p struct {
		Action       string `json:"action"`
		CapabilityID string `json:"capability_id"`
	}
	if err := json.Unmarshal(args, &p); err != nil {
		return fmt.Errorf("invalid args: %w", err)
	}
	action := strings.ToLower(strings.TrimSpace(p.Action))
	if action == "list" || action == "search" {
		return nil
	}
	// Task 975: sanitize before the allowlist match — the underlying resolver
	// strips control characters too, so a dirty id must not be rejected here
	// as "outside the allowlist" and then succeed one layer down.
	id, _ := sanitizeCapabilityID(p.CapabilityID)
	if id == "" {
		// Task 996: accept the converged spelling aliases here too — the
		// underlying resolver resolves them, so rejecting at the allowlist
		// would contradict the layer below (same 975 disagreement risk).
		id, _ = capabilityIDFromEnvelopeAlias(args)
	}
	if id == "" {
		return fmt.Errorf("capability_id is required")
	}
	if id == sessionToolResultCapabilityID || id == sessionReadStrategyReceiptCapabilityID {
		return nil
	}
	if !t.allowed[id] {
		return fmt.Errorf("capability %q is outside this subagent's allowed-tools", id)
	}
	return nil
}

func (t *restrictedCapabilityProxy) ResolveCall(ctx context.Context, args json.RawMessage) (tool.ResolvedCall, error) {
	if err := t.check(args); err != nil {
		return tool.ResolvedCall{}, err
	}
	rc, err := t.resolver.ResolveCall(ctx, args)
	if err != nil {
		return rc, err
	}
	var p struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(args, &p)
	action := strings.ToLower(strings.TrimSpace(p.Action))
	if rc.SkipExecute {
		switch action {
		case "list":
			rc.Result = filterCapabilityListResult(rc.Result, t.servers)
		case "search":
			rc.Result = filterCapabilitySearchResult(rc.Result, t.allowed)
		}
	}
	return rc, nil
}

func (t *restrictedCapabilityProxy) Execute(ctx context.Context, args json.RawMessage) (string, error) {
	if err := t.check(args); err != nil {
		return "", err
	}
	out, err := t.Tool.Execute(ctx, args)
	if err != nil {
		return out, err
	}
	var p struct {
		Action string `json:"action"`
	}
	_ = json.Unmarshal(args, &p)
	switch strings.ToLower(strings.TrimSpace(p.Action)) {
	case "list":
		return filterCapabilityListResult(out, t.servers), nil
	case "search":
		return filterCapabilitySearchResult(out, t.allowed), nil
	}
	return out, nil
}

// forwardTurnAttachments opts the child in to the parent turn's resolved
// attachment candidates (task 551: the task-244 B9 rejection gate is removed —
// it judged the turn-level candidates instead of the subagent's own inputs and
// blocked every image-bearing dispatch with a misleading message). The child
// provider owns the final vision decision: text-only providers retain the
// attachment metadata but omit image parts during serialization. Because this
// opt-in rides an inherited ctx criterion, it is logged with structured fields
// — before task 551 nothing recorded who received which attachments, and the
// misattribution cost two wrong diagnoses. Standing rule: any branch that
// rejects or degrades on an inherited ctx criterion must slog.Warn with the
// same fields (criterion source, value, decision).
func forwardTurnAttachments(ctx context.Context, modelRef, session string) context.Context {
	candidates := SubagentImageCandidates(ctx)
	if len(candidates) == 0 {
		return ctx
	}
	slog.Info("subagent: forwarding turn attachments",
		"modelRef", modelRef,
		"count", len(candidates),
		"session", session)
	return WithUserImages(ctx, candidates)
}

func (t *TaskTool) resolveSubSessionRuntime(modelRef, effort string) (provider.Provider, *provider.Pricing, int, error) {
	prov, pricing, ctxWin := t.prov, t.pricing, t.contextWindow
	if t.resolveProvider != nil && (modelRef != "" || effort != "") {
		p, pr, cw, err := t.resolveProvider(modelRef, effort)
		if err != nil {
			return nil, nil, 0, err
		}
		prov, pricing, ctxWin = p, pr, cw
	}
	return prov, pricing, ctxWin, nil
}

func (t *TaskTool) runSubSession(ctx context.Context, prompt string, subReg *tool.Registry, sink event.Sink, maxSteps int, prov provider.Provider, pricing *provider.Pricing, ctxWin int, sess *Session, childDepth int, recoveryTaskID, subagentRef, modelRef string, mutationObserver *checkpoint.MutationObserver, writeRoots *sandbox.WritableRootSet, mailbox *subagentmailbox.Mailbox) (string, error) {
	opts := t.subagentOptions(ctx, maxSteps, pricing, ctxWin, childDepth, recoveryTaskID, mutationObserver)
	if writeRoots != nil {
		opts.WriteRoots = writeRoots
	}
	if ref := strings.TrimSpace(subagentRef); ref != "" {
		opts.CacheSessionIdentity = "subagent:" + ref
	}
	// tl2062: the persisted canonical transcript feeds the compaction evidence
	// pointer — a folded run's final answer carries the path so the parent can
	// recover details the summary folded away. Ephemeral runs stay empty.
	opts.EvidenceTranscriptPath = t.subagentTranscriptPath(subagentRef)
	opts.SubagentMailbox = mailbox
	opts.ModelRef = modelRef
	// Capture the pristine task before host framing is prepended: delivery
	// intent classification must judge the task, not the wrapper.
	opts.ClassifierTaskText = prompt
	prompt = t.withWorkspaceContext(prompt) + "\n\n" + completeSubtaskContract
	// The child provider owns the final vision decision (task 551: the B9
	// rejection gate is gone). Text-only providers retain the attachment
	// metadata but omit image parts during serialization.
	ctx = forwardTurnAttachments(ctx, modelRef, subagentSessionName(sess, recoveryTaskID))
	return RunSubAgentWithSession(ctx, prov, subReg, sess, prompt, opts, sink)
}

func (t *TaskTool) runReadOnlySubSession(ctx context.Context, prompt string, subReg *tool.Registry, sink event.Sink, maxSteps int, prov provider.Provider, pricing *provider.Pricing, ctxWin int, sess *Session, childDepth int, recoveryTaskID, subagentRef, modelRef string, mutationObserver *checkpoint.MutationObserver, mailbox *subagentmailbox.Mailbox) (string, error) {
	opts := t.subagentOptions(ctx, maxSteps, pricing, ctxWin, childDepth, recoveryTaskID, mutationObserver)
	if ref := strings.TrimSpace(subagentRef); ref != "" {
		opts.CacheSessionIdentity = "subagent:" + ref
	}
	// tl2062: same evidence pointer feed as the writer path.
	opts.EvidenceTranscriptPath = t.subagentTranscriptPath(subagentRef)
	opts.SubagentMailbox = mailbox
	opts.ModelRef = modelRef
	// Capture the pristine task before host framing is prepended: delivery
	// intent classification must judge the task, not the wrapper.
	opts.ClassifierTaskText = prompt
	prompt = t.withWorkspaceContext(prompt)
	ctx = forwardTurnAttachments(ctx, modelRef, subagentSessionName(sess, recoveryTaskID))
	return RunReadOnlySubAgentWithSession(ctx, prov, subReg, sess, prompt, opts, sink)
}

func subagentRecoveryTaskID(ctx context.Context, ref string) string {
	if ref = strings.TrimSpace(ref); ref != "" {
		return "subagent:" + ref
	}
	if callID, _, _, ok := CallContext(ctx); ok && strings.TrimSpace(callID) != "" {
		return "subagent:" + strings.TrimSpace(callID)
	}
	return "subagent"
}

// subagentTranscriptPath resolves the persisted canonical transcript path for a
// subagent ref (tl2062 evidence pointer feed). Empty for ephemeral runs (no
// ref) or hosts without persisted transcripts — the pointer then stays off and
// the answer keeps its pre-tl2062 shape.
func (t *TaskTool) subagentTranscriptPath(ref string) string {
	if t == nil || t.transcripts == nil {
		return ""
	}
	if ref = strings.TrimSpace(ref); ref == "" {
		return ""
	}
	return t.transcripts.sessionPath(ref)
}

// WithRecoveryGate shares Auto Guard with spawned sub-agents.
func (t *TaskTool) WithWriteRoots(set *sandbox.WritableRootSet) *TaskTool {
	if t == nil {
		return nil
	}
	t.writeRoots = set
	return t
}

func (t *TaskTool) WithRecoveryGate(g RecoveryGate) *TaskTool {
	if t == nil {
		return nil
	}
	t.recoveryGate = g
	return t
}

// WithMutationObserver shares the host mutation observer with spawned sub-agents.
// Foreground children inherit the parent ownership turn; background children
// keep the turn that spawned them (set via OwnershipTurn at Begin).
func (t *TaskTool) WithMutationObserver(obs *checkpoint.MutationObserver) *TaskTool {
	if t == nil {
		return nil
	}
	t.mutationObserver = obs
	return t
}

func (t *TaskTool) withWorkspaceContext(prompt string) string {
	if t == nil {
		return prompt
	}
	ctx := subagentWorkspaceContext(t.workspaceRoot)
	if ctx == "" {
		return prompt
	}
	return ctx + "\n\n" + prompt
}

func subagentWorkspaceContext(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	// Wording note: avoid incidental action verbs ("resolve", "fix", …) in this
	// host framing — it is prepended to every sub-agent prompt and must never
	// read as task intent (see classifierTaskText, which also strips it).
	return `<workspace-context event="SubagentWorkspace">
Current workspace: ` + strconv.Quote(root) + `
File tools interpret relative paths against this workspace. For project inspection, prefer "." or relative paths unless the user explicitly named another absolute path.
</workspace-context>`
}

func FormatSubagentReference(run *SubagentRun) string {
	if run == nil || run.Ref == "" {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Subagent reference: %s\n", run.Ref)
	if strings.TrimSpace(run.ForkedFrom) != "" {
		fmt.Fprintf(&b, "Forked from: %s\n", strings.TrimSpace(run.ForkedFrom))
		b.WriteString("The requested ref resolves to an ancestor conversation transcript, so the framework continues a copy owned by the current conversation. To continue this copied subagent transcript in a later call, pass ")
		b.WriteString(run.Ref)
		b.WriteString(" as `continue_from`. Start a fresh subagent when the next task is independent.")
		return b.String()
	}
	b.WriteString("To continue this same subagent transcript in a later call, pass this ref as `continue_from`. Start a fresh subagent when the next task is independent.")
	return b.String()
}

// GuardSubagentHostDecisionText appends a fixed boundary warning only when a
// child agent result appears to discuss host approval or user-owned decisions.
// The implementation lives in internal/tool so the skill tools share the exact
// same phrase list and notice.
func GuardSubagentHostDecisionText(answer string) string {
	return tool.GuardSubagentHostDecisionText(answer)
}

// EvidenceSummary exports this agent's turn-scoped receipts for parent merge.
func (a *Agent) EvidenceSummary() evidence.ChildEvidenceSummary {
	if a == nil || a.task.ledger == nil {
		return evidence.ChildEvidenceSummary{}
	}
	return a.task.ledger.Summary()
}

// NestedSink returns a sink that forwards a sub-agent's tool activity to the
// parent stream, nested under the tool call carried by ctx, so a frontend shows
// it beneath that call (the same nesting `task` uses). Falls back to the given
// sink when ctx carries no call context. Used by subagent skills.
func NestedSink(ctx context.Context, fallback event.Sink) event.Sink {
	parentID, parent, _, ok := CallContext(ctx)
	if !ok || parent == nil {
		return fallback
	}
	return subSinkFor(parentID, parent)
}

// subSink forwards a sub-agent's tool dispatch/result/progress events and
// billable usage to the parent's event stream. Only tool activity is nested
// visually; the sub-agent's text/reasoning stays isolated (progress previews
// travel as reserved ToolProgress channels, not as parent Text/Reasoning) and
// only its final answer is returned.
//
// The sub-agent's own turn/text/reasoning events are dropped — forwarding them
// would make the parent transcript noisy and could imply they belong to the
// parent model context, which they do not.
//
// Usage events are observability only, so forwarding them preserves billing
// totals without polluting the parent provider-visible prefix.
//
// Tool events are tagged with the parent task call's ID so a frontend nests them
// under it. The forwarded call IDs are namespaced with the parent ID so a
// sub-agent call can never collide with a parent call in the frontend's
// dispatch→result matching. ToolProgress covers both the sub-agent's real tool
// output and nested sub-agent progress previews, which ride the same sink so
// their IDs match the cards they belong to. Falls back to Discard when there's
// no parent stream (the headless run loop, or a direct Execute in tests).
func subSink(ctx context.Context) event.Sink {
	parentID, parent, _, ok := CallContext(ctx)
	if !ok || parent == nil {
		return event.Discard
	}
	return subSinkFor(parentID, parent)
}

// subSinkFor builds the nesting sink from an already-captured parent ID + stream,
// for the background path where the job runs under a context that no longer
// carries the call context. Falls back to Discard when there's no parent stream.
func subSinkFor(parentID string, parent event.Sink) event.Sink {
	if parent == nil {
		return event.Discard
	}
	return nestedSink{AuditForwarder: event.AuditForwarder{Inner: parent}, parentID: parentID, parent: parent}
}
