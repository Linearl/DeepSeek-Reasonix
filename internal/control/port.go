package control

import (
	"context"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/billing"
	"reasonix/internal/checkpoint"
	"reasonix/internal/command"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/hook"
	"reasonix/internal/jobs"
	"reasonix/internal/memory"
	"reasonix/internal/pendingcards"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
	"reasonix/internal/sandbox"
	"reasonix/internal/skill"
)

// This file defines the driving port: the typed, segregated interface surface
// that frontends (cli, desktop, bot, acp, serve) consume instead of coupling to
// the concrete *Controller. That concrete surface is large and still growing —
// 597 methods as of 2026-10-02 (main-v2-stable, task 328 baseline; an earlier
// revision of this comment claimed ~99, which has been stale for a long time).
// Re-count before quoting it anywhere:
//
//	grep -h "^func (c \*Controller)" $(ls internal/control/*.go | grep -v _test) | wc -l
//
// Each frontend depends only on the sub-ports it actually uses (interface
// segregation), so e.g. the bot never sees checkpoint or memory methods.
//
// The sub-ports are also the intended decomposition boundary for Controller
// itself: the port comes first and gives the later collaborator splits a spec to
// follow. *Controller implements every sub-port (asserted below). The full
// SessionAPI composition will accrete here as the remaining frontends migrate.
//
// Migration status at the same baseline, facts only (the split itself is
// architecture item B1): the eleven sub-ports below plus Inbox (inbox.go) carry
// 187 methods, about a third of the concrete surface. All five frontends still
// build *Controller at their factory boundaries; bot and acp then narrow to
// sub-port slices (botController / acpController) with occasional
// type-assertions back to the concrete type, while cli, desktop and serve also
// reference the concrete type directly — desktop additionally imports
// internal/agent in 74 non-test files.

// Lifecycle covers a session's identity and lifecycle: minting, resuming,
// clearing, and locating the active session.
type Lifecycle interface {
	NewSession() error
	ClearSession() error
	Resume(s *agent.Session, path string)
	SetSessionPath(p string)
	SessionPath() string
	SessionDir() string
	Label() string
	ModelRef() string
	WorkspaceRoot() string
	Close()
}

// TurnControl covers driving a model turn and observing its run state: the
// various submit/run entry points, cancellation, steering, and status reads.
type TurnControl interface {
	Submit(input string)
	SubmitDisplay(display, input string)
	SubmitFinalReadinessRecovery(display, input string)
	SubmitDeliveryRecovery(display, input string)
	SubmitInvocationDisplay(display, input string, invocations []InvocationRequest)
	SubmitEditedDisplay(display, input, original string)
	// EditAndResend is the tl1544 atomic edit-resend (tl1375 plan B): cancel a
	// running turn if any (three-level escalation), treat parked/guidance
	// queues, fork the conversation at the historical turn, and resubmit the
	// edited prompt. turn uses the same checkpoint numbering the rewind
	// picker shows.
	EditAndResend(turn int, display, input, original string) error
	SubmitHTTP(input string)
	SubmitHTTPFormat(input, format string)
	SubmitUserTurn(input, display string)
	// SubmitHeartbeatTurn is the task-1062 scheduled-run entry: identical to
	// SubmitUserTurn except the turn context carries the heartbeat-turn
	// marker, arming the short unattended ask backstop (DefaultHeartbeatAskWait).
	SubmitHeartbeatTurn(input, display string)
	Send(input string)
	SendWithRaw(input, raw string)
	Run(ctx context.Context, input string) error
	RunTurn(ctx context.Context, input string) error
	RunFinalReadinessRecovery(ctx context.Context, input string) error
	RunShell(command string)
	Cancel()
	// Notice (task 274 ②) surfaces an information line on this session's
	// transcript through the same sink the session's own notices use — the
	// cross-session stop hook writes its "remotely stopped" trace here before
	// cancelling, so the target's history records who ended the turn.
	Notice(text string)
	Steer(text string)
	SteerConsumed() bool
	Running() bool
	CancelRequested() bool
	RuntimeStatus() RuntimeStatus
	// 任务796: reopen an admission gate wedged in the finishing-only window
	// (a TurnDone fan-out that never returns keeps Running merged-true and
	// every idle observer — the desktop idle-turn bridge first among them —
	// skipping the target forever). The bridge sweep calls this with
	// FinishingStuckTimeout; it returns (healed, wedged-for).
	HealStuckFinishing(maxAge time.Duration) (healed bool, stalledFor time.Duration)
	// tl1288: abandon a RUNNING turn whose body wedged (ledger quiet past the
	// threshold — no TurnDone will ever arrive, so the 303 submit-triggered
	// self-heal can never reach it). The bridge sweep calls this with
	// RunningStallQuietTimeout; it returns (healed, quiet-for). Same trigger
	// discipline as HealStuckFinishing: re-checks every precondition inside,
	// never opens a turn itself.
	HealStalledRunning(maxQuiet time.Duration) (healed bool, stalledFor time.Duration)
	Turn() int
	History() []provider.Message
	ToolResult(toolID string) *ToolResultData
}

// Approvals covers tool-approval and ask prompts plus the runtime approval
// posture (ask/auto/yolo). It mirrors the approvalManager surface.
type Approvals interface {
	Approve(id string, allow, session, persist bool)
	ResolveApproval(id string, allow bool, scope sandbox.ApprovalScope) error
	ResolvePlanDecision(id string, action PlanDecisionAction) error
	ResolvePlanDecisionWithFeedback(id string, action PlanDecisionAction, feedback string) error
	// ResolveRecovery answers an Auto Guard card: continue|continue_task|revise. Revise
	// refuses the mutation and steers feedback.
	ResolveRecovery(id string, action agent.RecoveryAction, feedback string) error
	AnswerMCPInteraction(id, action string, content map[string]any)
	AnswerQuestion(id string, answers []event.AskAnswer)
	AnswerQuestionChecked(id string, answers []event.AskAnswer) error
	// NotifyAskInteraction forwards the ask panel's first selection/typed edit
	// (task 806 要素①): it stops the reversible-tier auto-decide timer. No-op
	// for every prompt class without a timer.
	NotifyAskInteraction(id string)
	// NotifyAskActivity forwards panel hover (mousemove; task 844): it resets
	// the reversible-tier auto-decide window, bounded by the controller's
	// absolute hover budget. No-op for every prompt class without a timer.
	NotifyAskActivity(id string)
	// NotifyAskTakeover forwards the ask panel's takeover toggle (task 849):
	// true parks the timed ask's wait outright (the reversible-tier auto-decide
	// timer and hover budget, and since tl1408 the autopilot high-risk window
	// too — the user explicitly declared themselves present), false releases
	// the takeover and re-arms a fresh window. Reports whether a timed ask
	// consumed the toggle; false for every prompt class without a timer
	// (attended asks; the high-risk valve stays real whenever nobody has taken
	// over), which is the frontend's cue to roll the button state back.
	NotifyAskTakeover(id string, taking bool) bool
	// AnswerMCPInteractionChecked resolves an mcp_interaction prompt after its
	// durable transition (serve /mcp-interaction, desktop bridge).
	AnswerMCPInteractionChecked(id, action string, content map[string]any) error
	Ask(ctx context.Context, questions []event.AskQuestion) ([]event.AskAnswer, error)
	ReplayPendingPrompts()
	ReplayPendingPromptsTo(sink event.Sink)
	ReplayPendingPromptsWith(sinkFactory func() event.Sink)
	PendingPrompt() bool
	EnableInteractiveApproval()
	ToolApprovalMode() string
	SetToolApprovalMode(mode string)
	AutoApproveTools() bool
	SetAutoApproveTools(on bool)
	Bypass() bool
	SetBypass(on bool)
	SetMode(plan, autoApproveTools bool)
	// PendingDecisionCards (任务 408 异步决策点回访) lists the durable
	// pending-decision cards awaiting the user ("N 个待你决定"); nil while the
	// experimental switch is off.
	PendingDecisionCards() []pendingcards.Card
	// WithdrawPendingCard is the 撤回 arm: the user declines to decide; the
	// underlying prompt resolves deny/dismiss and the card records withdrawn.
	WithdrawPendingCard(promptID string) error
}

// Goals covers the active-goal FSM and plan mode.
type Goals interface {
	Goal() string
	GoalStatus() string
	SetGoal(goal string)
	// SetGoalWithResearchMode is retained for deprecated CLI budget flags. The
	// mode is translated at the boundary and is not stored in the Goal runtime.
	SetGoalWithResearchMode(goal string, researchMode GoalResearchMode)
	ResumeGoal() bool
	PauseGoal() bool
	GoalRuntime() GoalRuntimeView
	GoalStrict(strict bool)
	ClearGoal()
	ResetPlannerSession()
	PlanMode() bool
	SetPlanMode(v bool)
	// AgentPreset is the session role setting (standard|delivery), derived
	// from the quality floor.
	AgentPreset() string
	// SetAgentPreset updates the role setting for subsequent turns without
	// rebuilding the controller.
	SetAgentPreset(preset string)
	// QualityFloor is the session delivery floor (standard|delivery).
	QualityFloor() string
	// SetQualityFloor updates the session delivery floor for subsequent
	// turns without rebuilding the controller.
	SetQualityFloor(floor string) error
}

// SessionHistory covers checkpoint/rewind, branch/fork, and the log-restructuring
// operations (compact, summarize).
type SessionHistory interface {
	Checkpoints() []checkpoint.Meta
	// UnfiledInputs reconciles checkpoint prompts against the transcript's user
	// messages (task 1023 phase 0). Read-only; empty when everything filed.
	UnfiledInputs() []UnfiledInput
	CheckpointFileState(path string) (checkpoint.FileState, bool)
	CheckpointTurnChanges(turn int) *checkpoint.TurnChanges
	CheckpointTurnsByMessageIndex() map[int]int
	CheckpointHasBoundary(turn int) bool
	Rewind(turn int, scope RewindScope) error
	PrepareRewind(turn int, scope RewindScope) (checkpoint.RewindPlan, error)
	CommitRewind(planID string) (checkpoint.RewindResult, error)
	CommitRewindInPlace(planID string) (checkpoint.RewindResult, error)
	SessionHead() (agent.HeadRef, bool)
	UndoRewind(transactionID string) (checkpoint.RewindResult, error)
	PrepareFileRevert(path string) (checkpoint.RewindPlan, error)
	CommitFileRevert(planID string, resolution checkpoint.ConflictResolution) (checkpoint.RewindResult, error)
	Fork(turn int) (string, error)
	ForkNamed(turn int, name string) (string, error)
	ForkSession(turn int, name string) (string, error)
	Branch(name string) (string, error)
	// BranchToFile branches at the current tip into a separate session file
	// even when the live log is schema-2 and Branch would take an in-log head
	// (task 540): remote surfaces list and resume sessions by path, so the
	// serve child-session spawn needs a distinct file to switch back to.
	BranchToFile(name string) (string, error)
	Branches() ([]agent.BranchInfo, error)
	BranchTreeText() string
	CurrentBranchID() string
	SwitchBranch(ref string) (agent.BranchInfo, error)
	Compact(ctx context.Context, instructions string) error
	// CompactForTrigger is the tl1719 entry-labelled form of Compact: the
	// user-facing compaction surfaces (desktop button = "ui", slash /compact =
	// "slash", serve POST /compact = "serve") name themselves so the core's
	// events and receipt attribute the pass to the exact entry. The fold
	// behavior is identical for every manual-family label.
	// tl1723: a successful fold also persists the session right here
	// (SnapshotRewrite semantics) — implementers must not add their own
	// post-compact save on top.
	CompactForTrigger(ctx context.Context, instructions, trigger string) error
	CompactRatio() float64
	ContextReport() (summary, detail string)
	SummarizeFrom(ctx context.Context, turn int) error
	SummarizeUpTo(ctx context.Context, turn int) error
	// RewriteDraft (任务 1024 草稿优化) rewrites the composer draft through the
	// auxiliary model channel — no transcript messages, no main-turn context.
	// budgetKB is the context-length tier the user picked in the composer
	// dialog (任务 1052: 2/5/10/20; 0 = default 10KB). An error (or an empty
	// rewrite) means "keep the original"; the host degrades silently instead of
	// surfacing it.
	RewriteDraft(ctx context.Context, draft, contextTail string, budgetKB int) (string, error)
}

// MemoryControl covers session/project memory reads and mutations.
type MemoryControl interface {
	Memory() *memory.Set
	QuickAdd(scope memory.Scope, note string) (string, error)
	SaveDoc(path, body string) (string, error)
	SaveMemory(m memory.Memory) (string, error)
	ForgetMemory(name string) error
	QueueMemory(note string)
	MemoryRevisions(ref string) []memory.Memory
	RestoreMemory(ref string, revision int) (memory.Memory, error)
	RestoreArchivedMemory(archivePath string) (memory.Memory, error)
	LastMemoryRecall() memory.RecallResult
}

// Capabilities covers the session's pluggable surface — MCP servers, skills,
// slash commands, hooks — and resolving prompt/command/skill inputs.
type Capabilities interface {
	Host() *plugin.Host
	Commands() []command.Command
	ReloadCommands(ctx context.Context) error
	Skills() []skill.Skill
	SlashSkills() []skill.Skill
	AllSkills() []skill.Skill
	DisabledSkills() []skill.Skill
	SkillEnabled(name string) bool
	SetSkillEnabled(name string, enabled bool) error
	CreateSkill(name string, scope skill.Scope, content string) (string, error)
	UpdateSkill(name string, scope skill.Scope, content string) error
	DeleteSkill(name string, scope skill.Scope) error
	HookRunner() *hook.Runner
	CustomCommand(input string) (sent string, found bool)
	MCPPrompt(ctx context.Context, input string) (sent string, found bool, err error)
	// MCPCapabilityViews returns the host's four-layer capability matrix
	// (Protocol Connection, Core Host, Interactive Host, Apps Host) as
	// read-only diagnostics for MCP status surfaces.
	MCPCapabilityViews() []plugin.CapabilityView
	RunSkill(input string) (sent string, found bool)
	AddMCPServer(e config.PluginEntry) (int, error)
	ConnectMCPServer(e config.PluginEntry) (int, error)
	RegisterMCPServerOnDemand(e config.PluginEntry) (int, error)
	ConnectConfiguredMCPServer(name string) (int, error)
	DisconnectMCPServer(name string) bool
	RemoveMCPServer(name string) (disconnected bool, err error)
	ConfiguredMCPNames() []string
	DisconnectedMCPNames() []string
	UnregisterMCPServerTools(name string) bool
	ImportMCPEntries(entries []config.PluginEntry) (total, added, updated, connected, failed, skipped int, err error)
	// Extension UI (stage 8a): enumerate handshake-declared extension actions
	// and invoke one by its public /<plugin>:<action> name. Nil hub → empty /
	// error; the stage-8b slash dispatch resolves these.
	ExtensionActions() []ExtensionActionView
	InvokeExtensionAction(ctx context.Context, name string, args map[string]string) (string, error)
	// ProviderCatalog is the session's merged provider catalog — config/broker
	// base plus sidecar-declared extension providers (plugin/... refs). Nil
	// when no extension declared providers; frontends merge it into their
	// model pickers and skip nil.
	ProviderCatalog() []provider.Descriptor
}

// Status covers read-only run/usage/billing telemetry and task list state.
type Status interface {
	ContextSnapshot() (int, int)
	ContextMaintenanceSnapshot() agent.ContextMaintenanceSnapshot
	LastUsage() *provider.Usage
	// ContextComposition returns the live view's display segments (system
	// prompt / builtin tools / skills / MCP tools / messages) for the composer
	// gauge popup — task 442. Zero total means no data yet.
	ContextComposition() agent.ContextComposition
	// ContextDirectoryBytes reports the last rendered capability directory
	// block's byte size (tl1224 阶段二 64KB warning line); 0 = not rendered yet.
	ContextDirectoryBytes() int
	Balance(ctx context.Context) (*billing.Balance, error)
	Jobs() []jobs.View
	Todos() []evidence.TodoItem
	// BoundShell reports the interpreter this controller generation bound at
	// build time, so hosts can distinguish the live session's shell from what
	// a reload would resolve now.
	BoundShell() sandbox.Shell
}

// SessionPersistence covers snapshotting a session and tearing down its on-disk
// state.
type SessionPersistence interface {
	Snapshot() error
	SnapshotForShutdown() error
	SnapshotActivity() error
	// SessionHasUnsavedChanges reports whether the in-memory transcript is
	// newer than the durable session file. Frontends use this to avoid
	// replacing a failed/contended save with stale disk history.
	SessionHasUnsavedChanges() bool
	SessionCache() (hit, miss int)
	BeginDestroySession(sessionPath string) SessionDestroyHandle
	CloseAfterDestroy()
	IsDestroyingSession(sessionPath string) bool
	ReleaseResources()
}

// Input covers composing a turn's text (plan/goal/memory injection) and
// resolving @-references before submission.
type Input interface {
	Compose(text string) string
	ComposeSynthetic(text string) string
	ResolveRefs(ctx context.Context, line string) (block string, errs []string)
	HasRefs(line string) bool
	ImageInputEnabled() bool
	RegisterExternalFolderRef(path string) (token, displayPath string, err error)
}

// Settings covers runtime session settings that don't fit a richer domain.
type Settings interface {
	SetResponseLanguage(lang string)
	// SetGoalTokenBudget (tl1835) mirrors a confirmed goal budget into this
	// session: the desktop confirm dialog persists the config key AND calls
	// this so the goal activated right after the dialog runs under the new
	// ceiling without a restart. Semantics identical to the boot-time
	// Options.GoalTokenBudget (raw tokens; 0 = unset).
	SetGoalTokenBudget(tokens int)
	SetReasoningLanguage(lang string)
	SetDisplayRecorder(fn func(content, display string))
	ApplyComposerProfile(plan bool, toolApprovalMode, goal string) ([]string, error)
	// ApplyComposerProfileAutopilot (tl2382) is ApplyComposerProfile for the
	// autopilot tier: the serve /composer-profile entry reads the [desktop]
	// preference-derived bounds into posture and the controller applies the
	// task-465 two-axis semantics (implied yolo, dim-2 survives, live posture
	// arm/fallback). See composer_profile_autopilot.go.
	ApplyComposerProfileAutopilot(toolApprovalMode, goal string, posture AutopilotPosture) ([]string, error)
	SystemPrompt() string
}

// SessionAPI is the full driving port — the composition of every sub-port. A
// rich frontend (the HTTP server, the desktop app, the TUI) depends on this;
// leaner frontends (bot, acp) depend on just the sub-ports they use.
type SessionAPI interface {
	Lifecycle
	TurnControl
	Approvals
	Goals
	SessionHistory
	MemoryControl
	Capabilities
	Status
	SessionPersistence
	Input
	Settings
	Inbox
}

// Compile-time proof that the concrete controller satisfies each sub-port and
// the full port, so frontend migrations to the interfaces are mechanical and can
// never silently drift from the implementation.
var (
	_ Lifecycle          = (*Controller)(nil)
	_ TurnControl        = (*Controller)(nil)
	_ Approvals          = (*Controller)(nil)
	_ Goals              = (*Controller)(nil)
	_ SessionHistory     = (*Controller)(nil)
	_ MemoryControl      = (*Controller)(nil)
	_ Capabilities       = (*Controller)(nil)
	_ Status             = (*Controller)(nil)
	_ SessionPersistence = (*Controller)(nil)
	_ Input              = (*Controller)(nil)
	_ Settings           = (*Controller)(nil)
	_ Inbox              = (*Controller)(nil)
	_ SessionAPI         = (*Controller)(nil)
)
