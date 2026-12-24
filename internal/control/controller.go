// Package control is the transport-agnostic session driver. A Controller owns
// the agent run loop and session lifecycle, takes commands (Send/Cancel/Approve/
// SetPlanMode/Compact/NewSession/…), and emits everything that happens —
// reasoning, tool calls, approvals, turn completion — as a typed event stream to
// a single event.Sink.
//
// The point is one orchestration layer behind every frontend: a terminal TUI, a
// desktop webview, or an HTTP/SSE server each drive the Controller identically
// (issue commands, render events) and none of them re-implement turn lifecycle,
// cancellation, or approval. The Controller depends on no frontend.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/ablation"
	"reasonix/internal/agent"
	"reasonix/internal/agentpreset"
	"reasonix/internal/autoresearch"
	"reasonix/internal/billing"
	"reasonix/internal/capability"
	"reasonix/internal/checkpoint"
	"reasonix/internal/command"
	"reasonix/internal/config"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/extension"
	"reasonix/internal/extension/dispatch"
	"reasonix/internal/extension/uihub"
	"reasonix/internal/goaleval"
	"reasonix/internal/guardian"
	"reasonix/internal/hook"
	"reasonix/internal/i18n"
	"reasonix/internal/jobs"
	"reasonix/internal/mcpinteraction"
	"reasonix/internal/memory"
	"reasonix/internal/nilutil"
	"reasonix/internal/pendingcards"
	"reasonix/internal/permission"
	"reasonix/internal/plugin"
	"reasonix/internal/provider"
	"reasonix/internal/recovery"
	"reasonix/internal/sandbox"
	"reasonix/internal/session"
	"reasonix/internal/sessioncontext"
	"reasonix/internal/sessioninbox"
	"reasonix/internal/sessiontemp"
	"reasonix/internal/shellrun"
	"reasonix/internal/skill"
	"reasonix/internal/store"
	"reasonix/internal/taskmonitor"
	"reasonix/internal/textutil"
	"reasonix/internal/tool"
	"reasonix/internal/workflow"
	"reasonix/internal/workspacelease"
)

// ErrTurnRunning reports that a caller tried to start a second foreground turn
// while one is already active in the same Controller.
var ErrTurnRunning = errors.New("turn already running")

// ErrNoFinalReadinessRecovery means an explicit continuation did not match the
// immediately preceding paused readiness check (for example, an old card after
// a newer user turn). It must not silently become an ordinary turn.
var ErrNoFinalReadinessRecovery = errors.New("no pending final-readiness check to continue")

// ErrRuntimeDraining reports that a caller targeted a controller generation
// superseded by a successful rebuild.
var ErrRuntimeDraining = errors.New("runtime is draining after rebuild")

// errTurnRunningRotation and errRotationInProgress are returned by the
// session-rotation gate (beginRotation) when a rotation cannot proceed: a turn
// is in flight, or another rotation already holds the gate.
var (
	errTurnRunningRotation = errors.New("cannot start a new session while a turn is running")
	errRotationInProgress  = errors.New("cannot start a new session while another session change is in progress")
)

// errNoSessionPath is returned by snapshot when a session has content to persist
// but no resolved session path — a misconfiguration (e.g. an unresolvable data
// dir in a bot deployment) that previously dropped conversations silently
// (#4414). Callers log it and continue; it must never be swallowed quietly.
var errNoSessionPath = errors.New("session has content but no session path; conversation cannot be persisted")

// Controller drives one chat session. Construct with New; drive with the command
// methods; observe through the Sink passed in Options.
type Controller struct {
	runtimeState controllerRuntimeState
	// promptResolveMu serializes exact prompt decisions on one controller. It
	// prevents two UI submissions from racing through separate prompt managers.
	promptResolveMu    sync.Mutex
	promptRuntimeEpoch string
	promptOwner        PendingPromptOwner
	runner             agent.Runner
	executor           *agent.Agent
	// ctxSnapshotMemo (tl2255) memoizes whole ContextMaintenanceSnapshot
	// results per invalidation key (executor identity + session path + the
	// tl1670 version triple) and singleflights concurrent same-key computes,
	// so unchanged-transcript gauge polls stop re-walking the transcript.
	// See context_snapshot_memo.go.
	ctxSnapshotMemo contextSnapshotMemo
	guardianSess    *guardian.Session // nil when guardian is disabled
	guardianPath       string            // persisted guardian session file ("" when disabled)
	// lastSnapshotForkAt records when this controller last forked a recovery
	// branch after a snapshot conflict. A second conflict inside the brake
	// window means another writer keeps racing us (the repeated_in_process
	// forks that split one conversation across copies), so the controller
	// adopts the disk transcript instead of forking again.
	lastSnapshotForkAt time.Time
	forkObs            forkObservation // tl1443 observe-only recovery counters; guarded by mu
	// tl1383 追加面：同一冲突指纹（path+kind+base+disk）连续复燃是「账本与
	// 内容互不相认」的错代形态签名——真分歧的指纹每次保存都会变化。 strikes
	// 计连续同指纹次数；达到阈值先做一次 meta 身份/账位对齐（具名升级路径，
	// 不再无限 15s 刷冲突），healedFingerprint 保证每个指纹串只自愈一次，
	// 自愈不奏效就照旧走 fork/adopt 梯子。
	conflictFingerprint       string
	conflictStrikes           int
	conflictHealedFingerprint string
	// pendingRecoveryPromotions carries armed fork promotions (tl1352 A) in
	// FIFO order: the fork isolated the local transcript onto a recovery copy;
	// the oldest copy folds back onto its main file at a later save cycle once
	// the main file has stayed quiet since the fork (the other writer is gone).
	// Empty when no promotion is pending. tl1390: a fork off an already-forked
	// copy must not silently drop the earlier promotion — the 2026-11-04
	// incident overwrote the pending pointer (copy1→trueMain replaced by
	// copy2→copy1), abandoning the true main and keeping two live copies with
	// the ledger bound to the stale one. The queue settles oldest-first and
	// retargets later entries whose mainPath was just settled.
	pendingRecoveryPromotions []*recoveryPromotion
	// recoveryGate is the shared Auto Guard state for this controller.
	// nil when the feature is not wired for this controller.
	recoveryGate *recovery.Gate

	// taskBudget is the configured spend gate, as passed at construction.
	taskBudget agent.TaskBudget
	// goalTokenBudget bounds an unattended Goal loop; 0 leaves it unbounded.
	goalTokenBudget int
	// autopilot marks an unattended run: nobody can answer a prompt, so the run
	// answers reversible questions itself and pauses on the dangerous ones (A3).
	// tl1795: construction-time set like before, but now clearable on a live
	// controller (ClearAutopilotPosture) — the desktop tier switch leaves the
	// autopilot tier while turns keep running, so the ask chain must observe
	// the leave without waiting for a rebuild. atomic.Bool because the store
	// races turn-goroutine reads by design; Load() first in every predicate so
	// a cleared posture is observed no later than the sync edge it creates.
	autopilot atomic.Bool
	// autopilotApprovalGrace is how long an unattended run waits for a human on an
	// approval prompt before the reviewer decides instead (A5).
	autopilotApprovalGrace time.Duration
	// approvalTier is the normalized decision-maker for reversible unattended
	// approvals (task 52): guardian | parent | human.
	approvalTier string
	// autopilotAskWait is how long an unattended run waits for a human on a
	// high-risk question before stopping (task 109 B4). 0 uses the default.
	autopilotAskWait time.Duration
	// autopilotAskTimeoutEnabled is the task-477 experimental sub-option: when
	// on, an unattended run whose high-risk ask wait expires answers the ask
	// with an explicit refusal and keeps going, instead of the task-109 B4
	// terminal stop. Off (the zero value) keeps that stop byte-for-byte.
	autopilotAskTimeoutEnabled bool
	// autopilotAskAutoContinue is the task-544 experimental sub-option: when
	// on, a turn that stops on a terminal error right after one of its asks
	// was answered gets exactly one host continuation turn carrying the
	// recorded decision, instead of idling until the user sends "continue".
	// Off (the zero value) keeps the idle stop byte-for-byte.
	autopilotAskAutoContinue bool
	// standardContinuation (task 1070) mirrors the lab switch
	// standard_continuation: on = every Standard turn is tagged
	// ContinuationStandardFlow so the bounded host-continuation helpers are
	// reachable (agent side still requires its own boot snapshot). Off = zero
	// tag = pre-1070 behaviour verbatim.
	standardContinuation bool
	// interruptedAutoResume (tl 1105, default off) mirrors the lab switch
	// interrupted_auto_resume: when on, a turn that stops with a genuine
	// interruption (outcome unknown — the 2026-10-23 装机链 shape: the
	// restart_update execute killed the in-flight verification call) gets
	// exactly ONE host continuation turn carrying the already-persisted
	// bounded recovery summary, instead of idling until the user manually
	// sends a message to open the next round. Off (the zero value) keeps the
	// pre-1105 idle stop byte-for-byte.
	interruptedAutoResume bool
	// stopReview (tl1460) carries the default stop-review layer's boot
	// posture: master switch + continuation ceiling. Fixed at construction
	// (restart to apply); the rules and the iron law live in stop_review.go.
	stopReview StopReviewOptions
	// stopReviewStreak (tl1460, guarded by mu) counts consecutive
	// review-driven continuations in the current work segment. Reset on every
	// real user turn, on a released stop, and on the capped stop.
	stopReviewStreak int
	// explicitAskGranted is the task-806b explicit ask grant: the user said,
	// in this session, that the run must ask them instead of deciding alone —
	// revoking the unattended premise every autopilot auto-answer rests on.
	// While set, a reversible ask under autopilot waits attended; the
	// high-risk tier is untouched. Atomic because Ask reads it on the turn
	// goroutine while the grant signal may land at any moment.
	explicitAskGranted atomic.Bool
	// turnAskAnsweredSummary is the per-turn marker (guarded by mu) that an
	// ask of the running turn was answered, carrying the one-line decision
	// summary for the task-544 continuation prompt. Cleared at orchestrated
	// turn start; consumed one-shot by the task-544 continuation trigger.
	turnAskAnsweredSummary string
	// goalCreatedByModelThisTurn (tl1472, guarded by mu) marks that the running
	// turn installed a model-authored goal via create_goal; the goal loop's
	// advance step consumes it one-shot to treat that turn as the goal's first
	// turn instead of a recorder-less gate exit.
	goalCreatedByModelThisTurn bool
	// preapproveManaged is the task-231 snapshot (master switch + four
	// checkboxes + home paths) fixed at construction; see preapprove_managed.go.
	preapproveManaged PreapproveManagedOptions
	// evaluator is the bounded Goal completion evaluator consulted when the
	// working model submits no update_goal report. nil fails closed: the goal
	// pauses instead of defaulting to continue.
	evaluator goaleval.Evaluator
	// goalUsageTee accounts billable usage events into the active goal turn's
	// observational token total. It wraps the public sink when the caller didn't provide one.
	goalUsageTee *goalUsageTee
	sink         event.Sink
	policy       permission.Policy
	// subagentGate is the shared gate every headless-only sub-agent surface
	// reads from (see Options.SubagentGate). Nil when the caller didn't build
	// one — sub-agents then keep whatever gate they were constructed with.
	subagentGate *SharedHeadlessGate

	label    string
	modelRef string
	// modelIdentitySwap is the task-602 hot-switch rebind of the identity
	// fields above (SetModelIdentity); the active* accessors prefer it per
	// field. Written rarely (an explicit switch), read on every status path.
	modelIdentitySwap       atomic.Pointer[controllerModelIdentity]
	visionModel             string
	visionProviderResolver  func(string) (provider.Provider, error)
	visionModelSelector     func(string, string) (string, bool)
	modelCapabilityResolver func(*config.ProviderEntry) config.ResolvedModelCapability
	frozenImageInput        *bool
	frozenAudioInput        *bool
	frozenVideoInput        *bool
	imageCapabilityChanged  func() bool
	modelSettings           controllerModelSettings
	prompt                  controllerPromptState
	pinnedContextLoader     PinnedContextLoader
	sessionContextStatic    sessioncontext.Sections
	capabilityDirectory     func() (string, capability.DirectoryStats)
	// directoryPressureWarned latches the over-warning-line log warn (task
	// 1224): one warn per climb past the warn thresholds, reset when the
	// catalog shrinks back under them so the next climb warns again.
	directoryPressureWarned atomic.Bool
	// contextDirectoryBytes records the last rendered capability directory
	// block's byte size (tl1224 阶段二): the quantity whose 64KB hard cap was
	// retired, now the warning line the composer gauge's over-line visual
	// state compares against. Zero before the first render or when the
	// model-facing discovery gate hides the directory.
	contextDirectoryBytes atomic.Int64
	sessionDir            string
	// sessionV4 mirrors transcripts into the experimental v4 store when set.
	sessionV4 *SessionV4Bridge
	commands  atomic.Pointer[[]command.Command]
	// skills owns the session's discovered skills (enabled subset, full set, and
	// the reloadable stores) — the skills slice of the Capabilities concern. See
	// skill.go.
	skills                         skillSet
	skillRunner                    skill.SubagentRunner
	readOnlySkillRunner            skill.SubagentRunner
	skillProfile                   skill.ProfileResolver
	disableImplicitSkillInvocation bool
	slashSkillSeq                  atomic.Uint64
	hooks                          *hook.Runner // session hook runner; nil-safe (no hooks configured)
	// hookContexts carries one-shot lifecycle hook context into the next real
	// user turn without changing the cache-stable system prompt.
	hookContexts []string
	// memory owns the loaded memory snapshot, the pending turn-tail notes queue,
	// and write serialization behind its own locks, off c.mu — so a memory-panel
	// save never stalls an approval or status poll. See memory.go.
	memory                 memoryManager
	cleanup                func()
	responseLanguage       string
	reasoningLanguage      string
	disableColdResumePrune bool // legacy; rewrite elision removed, still gates cold notice
	headPolicy             sessionHeadPolicy
	// testCacheColdAfter overrides cacheColdAfter() in tests. Zero uses the
	// vendor-aware resolution from config.
	testCacheColdAfter time.Duration

	shell                             sandbox.Shell                    // interpreter for user-invoked "!" commands; zero = auto
	startedOnce                       bool                             // guards the one-shot SessionStart hook on first turn
	closeOnce                         sync.Once                        // makes close idempotent under racing teardown paths
	onRemember                        func(rule string) RememberResult // set via Options; invoked when user picks "always allow"
	onRememberPlanModeReadOnlyCommand func(prefix string) PlanModeReadOnlyCommandTrustResult
	writeAccess                       controllerWriteAccess
	sessionRecoveryMeta               func(SessionRecoveryRequest) agent.BranchMeta
	onSessionRecovered                func(SessionRecoveryInfo) error
	onSessionTransition               func(SessionTransitionInfo) error
	onSessionPromoted                 func(SessionPromotionInfo) error
	// onCascadeDelegate (task 225): resolves the task-source parent's Ask
	// channel for approval forwarding. nil keeps every prompt local.
	onCascadeDelegate func(selfPath string) (delegate agent.Asker, source string, ok bool)
	// askApproval (tl2081): the host-injected approval-mail recorder — an ask
	// surfacing on the panel (or resolved by an auto policy) writes a
	// kind=approval record into the collaboration mail center. nil keeps the
	// ask chain byte-identical (no mail, no calls).
	askApproval AskApprovalRecorder
	// onCascadeSourceCapability (task 1022): reports what the host knows
	// about a task source's declared ask-responder capability — the tl 994
	// routeAsk screen (heartbeat source / undeclared capability → local
	// panel fail-closed). nil declares nothing, which fails closed local.
	onCascadeSourceCapability func(source string) *CascadeSource
	// cascadeAskWait (task 1022): the cascade hop's own wait semantic —
	// deliberately separate from the autopilot high-risk wait. 0 = default
	// (cascadeAskWaitFor: env override or DefaultCascadeAskWait).
	cascadeAskWait time.Duration
	// onFallbackSwitch (task 242) swaps the session's model to the configured
	// fallback after a quota-class error exhausts the sampling retries. The
	// controller only decides WHEN (quota + target live + not already on the
	// fallback); the host executes the swap (SetModelForTab's rebuild shape),
	// because model replacement is a host-layer rebuild, not an agent write.
	// selfPath identifies WHICH session to swap so the host never touches an
	// unrelated tab; nil or an error keeps pre-242 behavior (quota surfaces).
	onFallbackSwitch func(selfPath, target string) error

	// balanceURL/balanceKey target the active provider's optional wallet-balance
	// endpoint (empty when the provider declares none). Captured at build so a
	// model/key switch — which rebuilds the controller — refreshes them.
	balanceURL    string
	balanceKey    string
	balanceClient *http.Client

	// jobs is the session-scoped background-job manager. The agent's background
	// tools spawn into it; Compose drains its completion notes into the next turn;
	// Close cancels its still-running jobs — unless the manager is borrowed
	// (jobsBorrowed, task 890 hot-swap handoff) or is being handed off
	// (closeJobsKeep), in which case this controller must leave it running.
	jobs *jobs.Manager
	// jobsBorrowed marks jobs as borrowed from an outgoing controller (task
	// 890): a failed swap closes this controller without touching the shared
	// manager. AdoptJobs clears it once the swap has committed.
	jobsBorrowed bool
	// wake owns task 553's idle-session wake bookkeeping (completion observer,
	// coalesce timer, self-drive budget, throttle, per-job dedupe). Guarded by
	// c.mu; see job_wake.go.
	wake jobWakeState
	// workspaceLease is the Delivery writer owner shared with the executor.
	// It is exposed only through a sanitized state snapshot for Desktop recovery.
	workspaceLease *workspacelease.Owner

	// mcp owns the session's live tool/plugin surface behind its own lock, off
	// c.mu; the Controller keeps config-facing orchestration. See mcp.go.
	mcp                   mcpManager
	mcpDefaultCallTimeout time.Duration
	mcpConfigureSpec      func(*plugin.Spec)
	capabilityRuntime     *agent.MCPCapabilityRuntime

	runtimeGeneration  uint64 // PublishGate gen; 0 disables
	runtimeOwner       *extension.RuntimeOwner
	lastResumeDecision extension.ResumeDecision
	// extensions is the frozen extension dispatcher for this controller
	// generation, or nil when no v2 runtime packages are installed (the
	// universal pre-dispatch fast path). It is installed before the controller
	// starts serving (Options.Extensions or SetExtensions) and never swapped
	// afterwards, so wiring points read it without locking.
	extensions *dispatch.Dispatcher
	// extensionUI is the host extension UI hub for this controller generation
	// (stage 8a), or nil when no v2 runtime packages started. Installed via
	// SetExtensionUI before serving and never swapped; readers take c.mu.
	extensionUI *uihub.Hub
	// providerResolver is the build's merged provider catalog (extension
	// sidecar providers over the config/broker base), or nil when no sidecar
	// declared providers. Immutable after New; ProviderCatalog reads it.
	providerResolver provider.Resolver
	// sessionTitleModel is the optional title-model override (tl1692),
	// snapshotted from Options at New and never swapped.
	sessionTitleModel string

	// Capability routing (Delivery hybrid route + dual-model Planner proxy).
	// Not part of the provider-visible prefix; only seeds the turn-scoped ledger
	// and optional semantic router.
	pluginCfg       []config.PluginEntry
	capCachedTools  map[string][]plugin.CachedTool
	capCacheKeyOK   map[string]bool
	semanticRouter  *capability.SemanticRouter
	capabilityAudit *capability.Audit
	// capabilityProxy directs unready MCP candidates to use_capability in the
	// transient route block (Delivery and dual-model Planner).
	capabilityProxy bool
	// proxyToolsFn returns live tools observed through use_capability without
	// entering the provider-visible registry (dual-model Planner).
	proxyToolsFn func() map[string][]plugin.CachedTool
	ablation     ablation.Set

	// goals owns the active goal's FSM (status, intercepts, idle/turn counters)
	// and its persistence, behind its own mutex so a per-turn goal save never
	// stalls an approval or status poll on c.mu. See goal.go.
	goals goalMachine
	// legacyResearchArchive reads explicit pre-unification task paths. It never
	// creates or mutates archive state. See
	// autoresearch_manager.go.
	legacyResearchArchive legacyResearchArchive
	legacyRestoreMu       sync.Mutex
	legacyRestore         legacyGoalRestore

	// workspaceRoot is the workspace root: the base for resolving @-refs and slash
	// path refs, the working directory for user "!" shell commands and custom
	// command discovery, and the guard root for checkpoint restore writes. It is
	// surfaced to frontends via WorkspaceRoot().
	workspaceRoot string

	// externalFolderRefs maps session-generated @ tokens to user-dropped
	// directories outside workspaceRoot. It is intentionally per-controller:
	// dragging a folder authorizes that folder for this chat session only, without
	// widening scoped @ resolution to arbitrary absolute paths.
	externalFolderRefsMu   sync.RWMutex
	externalFolderRefs     map[string]string
	externalFolderToolRefs externalFolderToolRefs

	// checkpoints owns the snapshot-based rewind bookkeeping (the per-session
	// store, the monotonic turn counter, and the conversation-rewind boundary map)
	// behind its own lock, off c.mu — so a boundary read for a rewind/fork never
	// contends on the run-state lock. The Controller keeps the rewind/fork/summarize
	// orchestration (truncating the session, restoring code, emitting events). See
	// checkpoint.go.
	checkpoints checkpointManager
	// mutationObserver is the host-side file mutation observer for v2 checkpoints.
	mutationObserver *checkpoint.MutationObserver
	// sessionRevision increments on successful rewind/undo and is used as a
	// prepare/commit freshness token.
	sessionRevision int64

	// approval owns the approval/ask prompt bookkeeping and the runtime approval
	// posture (ask/auto/yolo, session grants, the just-approved-plan window)
	// behind its own locks, off c.mu. The Controller keeps the I/O orchestration
	// (requestApproval/Ask emit events + fire hooks + rebuild the executor gate).
	// See approval.go.
	approval approvalManager

	// pendingCards owns 任务 408's durable pending-decision card queue (nil
	// queue until the experimental switch turns on and a session path exists).
	// See pending_cards.go.
	pendingCards pendingCardState

	// mu guards the run state; every critical section under it is short and
	// non-blocking.
	mu     sync.Mutex
	cancel context.CancelFunc
	// 任务461-P7 三级终止: the force half of the running turn (independent of
	// cancel — firing it arms the executor's abandon watchdog) plus the stop
	// escalation state (L1 normal → L2 force grace → L3 force).
	forceCancel       context.CancelFunc
	stopLevel         int
	stopDeadline      time.Time
	stopTimers        []*time.Timer
	running           bool
	finishing         bool // TurnDone is still being delivered; park a replacement turn
	finishingBoundary turnFinishingBoundary
	// finishingSince stamps when the current finishing window opened (任务796).
	// A healthy TurnDone fan-out clears it within milliseconds; a fan-out that
	// blocks forever leaves finishing=true with running=false — the "幽灵
	// running" that makes RuntimeStatus().Running report busy to every idle
	// observer (579 bridge skips the target, S1 sees no TurnDone event) while
	// nothing actually runs. HealStuckFinishing consumes this stamp;
	// RuntimeStatus publishes it for observability.
	finishingSince time.Time
	canceling      bool
	// tl2094: when canceling flipped true (Stop press / turn-event failure /
	// close-path cancel). The wedged shape the field exists to expose is
	// "canceling held while running=false and finishing=false" — without an
	// anchor that shape is undetectable (the 20261208 field scene held the
	// badge for 17.8 minutes). HealStuckCanceling consumes this stamp;
	// RuntimeStatus publishes it for observability.
	cancelingSince time.Time
	// interrupting is set when the user submits a new message during tool
	// execution. Unlike canceling (which kills everything), interrupting
	// lets tools with InterruptBehaviorContinue (bash) keep running in the
	// background while ending the turn gracefully.
	interrupting bool
	// interruptDeferred (任务920) records that a park-path interrupt arrived
	// while a compaction pass was in flight. Firing cancel() then would kill
	// the summary mid-stream (the context-canceled burn 912 repaired), so the
	// interrupt is held until onCompactionSettled — which fires cancel and
	// starts the stall clock together, keeping the Task 303 self-heal honest.
	interruptDeferred bool
	// interruptRequestedAt stamps the park-path interrupt (Task 303): a turn
	// body that ignores ctx cancellation keeps running=true forever, silently
	// dropping every later submit. admitGuardedTurn self-heals once the
	// interrupt is staler than turnInterruptStaleTimeout; finishGuardedTurn
	// clears the stamp on the normal exit path.
	interruptRequestedAt time.Time
	// turnGeneration increments only on a deadlock self-heal to invalidate the
	// abandoned turn's late completion — its finishGuardedTurn must not clear
	// the freshly reopened gate or emit TurnDone over the new turn.
	turnGeneration uint64
	// preflightStallAbort (tl-1213) binds one watchdog fire to the turn
	// generation it aborted. finishGuardedTurn consumes it to rewrite the
	// terminal from "interrupted by cancel" to failed-with-cause, so an
	// automatic abort is never recorded as a user stop or a silent finish.
	preflightStallAbort *preflightStallAbort
	memorySystemReload  func(withDuty bool) string
	// closed marks the controller as terminally torn down (close() ran). It
	// seals turn admission: without it, a submit arriving AFTER close cleared
	// the parked queue — but while a still-running turn's TurnDone delivery
	// was in flight — would park again and then start against freed resources
	// when the window closed.
	closed bool
	// parkedTurns holds turn bodies that arrived during the finishing window,
	// FIFO. finishGuardedTurn starts the oldest one as it closes the window
	// (see runGuarded/finishGuardedTurn); close() discards any remainder.
	// tl1357b: each entry may carry a durable replay record (parkedTurnReplay)
	// persisted at park time so a process exit during the parked window leaves
	// a retrievable row instead of losing the user's words.
	parkedTurns []parkedTurnEntry
	// rotating is set under mu while NewSession/ClearSession swap the executor
	// session out. Checking running once and then swapping later leaves a
	// TOCTOU window: a turn can start (running=false at check time) during the
	// intervening Snapshot() and then have its live session replaced. running
	// and rotating are mutually exclusive gates — a turn refuses to start while
	// a rotation is in progress, and a rotation refuses to start while a turn
	// runs — so the run loop's session reference cannot change under it.
	rotating   bool
	autosaveWG sync.WaitGroup
	// midTurnCompact / midTurnCompactFocus hold a `/compact [focus]` steer that
	// was accepted while a turn is running. Instead of injecting the command
	// text as mid-turn guidance for the model to interpret, the control layer
	// runs the manual-class compaction directly at the next tool-round gap
	// (dispatchQueuedAtToolGap) or when the turn closes (finishGuardedTurn).
	// Both fields are guarded by mu.
	midTurnCompact      bool
	midTurnCompactFocus string

	// sessionSettings groups the per-session posture knobs that share one
	// lifetime: swapped together on session rotation.
	sessionSettings sessionSettings
	sessionPath     string
	// persistenceDetached records a deliberate persistence unbind
	// (SetSessionPath("")) — the desktop close/evict/delete sequences all call
	// it with the documented intent "future snapshots become no-ops". Before
	// tl2127 the no-path snapshot branch still classified those cycles as
	// refusals and crashed out an unsaved-dump beside the session dir: any late
	// write racing the close (the 20261209 field scene had a failing segmented
	// compaction still appending) produced an unsaved-*.unsaved-dump.jsonl that
	// the desktop legacy adoption then leaked into the session list as a
	// legacy_unsaved-* row. A detached controller genuinely no-ops its save
	// cycles instead: no WARN, no dump, no error. The genuinely-pathless family
	// (bot #4414, headless without a session dir) never passes through
	// SetSessionPath("") and keeps the refusal + crash-safety dump. Guarded by
	// mu (set under snapshotMu inside setSessionPath, read under snapshotMu in
	// the save boundary); a non-empty rebind clears it.
	persistenceDetached bool
	// checkpointDrift carries the tl2024 read-side verdict from the session
	// load that most recently bound this controller (captured in Resume; see
	// session_checkpoint_drift.go). Advisory only — the desktop meta probe
	// surfaces it as a banner; no save path consults it. Guarded by mu like
	// sessionPath, whose swaps set/clear it.
	checkpointDrift *agent.SessionCheckpointDrift
	// sessionTemp owns the logical-session private temporary directory shared
	// by Bash calls. Retained for this Controller's lifetime; rotated on
	// /new, /clear, resume of another session, and branch switches.
	sessionTemp *sessiontemp.Manager
	// snapshotMu serializes the whole save/recovery handoff for this controller.
	// Agent-level path locks protect individual files, but recovery also moves
	// controller-owned state (sessionPath, guardianPath, checkpoints, rewrite
	// baseline). Letting a second snapshot observe that migration halfway through
	// can turn one conflict into a recovery cascade. Session/path swaps
	// (new/clear/fork/branch/switch/resume/SetSessionPath) hold it for the same
	// reason: a save that reads the old path but the new session would write one
	// transcript's messages into another's file, or manufacture a bogus conflict.
	// Not reentrant — never call snapshot (or anything that snapshots, such as
	// recoverInterruptedTurn or maybeColdResumePrune) while holding it.
	snapshotMu sync.Mutex
	// tl1407: bounded logging + one-shot crash dump for snapshot-refusal
	// branches (content without a system message after a failed repair; content
	// without a session path). Both branches run under snapshotMu, which guards
	// these counters. Before the bound, each autosave cycle (30s) re-logged the
	// anomaly — the 20261105 field storm logged 471 WARNs across sessions while
	// the conversation lived only in memory.
	refusalWarnCount int
	refusalDumpPath  string
	// 任务 710: coalesces redundant snapshot-mode saves. Redundant savers
	// (desktop TurnDone autosave, action-time snapshotTab) consult the gate
	// before queueing behind a full save; durability-boundary callers (turn
	// end, shutdown, forced rewrite) bypass it and keep the record fresh.
	saveCoalesce saveCoalesceState
	// turn counts model turns this session, passed to hooks in their payload.
	turn       int
	turnEvents turnEventState
	liveness   turnLiveness

	displayRecorder func(content, display string)

	// inbox is the durable session-level instruction queue. Disk I/O never
	// runs under c.mu; the store owns its own lock.
	inbox inboxState

	// reminders is the durable in-session delayed self-reminder wiring
	// (task 1001). Same lock discipline as inbox: timer/queue state keeps its
	// own mutex, never c.mu.
	reminders reminderState
}

type approvalReply struct {
	allow    bool
	session  bool
	persist  bool // true = write "always allow" rule to config
	onceDirs []string
	// feedback is the tl1480 optional deny reason typed on the card; empty =
	// pure deny (legacy byte-identical). Composition happens at each deny
	// text site via withUserFeedback / permission.UserDeclinedFeedback.
	feedback   string
	persistErr error
}

type pendingApproval struct {
	id           string
	tool         string
	subject      string
	reason       string
	rawInput     json.RawMessage
	fresh        bool
	requireHuman bool
	autoDrain    bool
	kind         string // tool | plan | recovery | write_access; empty = tool
	recovery     *event.RecoveryApproval
	writeAccess  *event.WriteAccessApproval
	reply        chan approvalReply
}

// pendingAsk is an in-flight ask question batch. questions is retained so the
// AskRequest can be re-emitted to a frontend that reconnected after the original
// event (see ReplayPendingPrompts).
type pendingAsk struct {
	questions []event.AskQuestion
	reply     chan []event.AskAnswer
	queued    bool // registered but not yet shown; replay must skip it
	// interact carries the task-806 "the user touched the panel" signal for a
	// reversible ask under autopilot. Non-nil only for the batch class that
	// arms the interaction-aware timer; closing it stops that timer (要素①),
	// after which the ask waits for the user like any attended ask.
	interact chan struct{}
	// activity carries the task-844 "the user is at the panel" hover signal
	// (mousemove on the panel area). Unlike interact it is repeatable: each
	// delivery resets the auto-decide window instead of stopping it, bounded
	// by the controller's absolute hover budget. Buffered size 1 so a
	// mousemove burst costs one pending signal and never blocks the caller.
	activity chan struct{}
	// takeover carries the task-849 "I am here, stop the clock" toggle: the
	// panel button declares the user present far more strongly than hover,
	// so the timed wait parks the auto-decide entirely (timer and hover
	// budget suspended) until the user releases the takeover. Each delivery
	// carries the next state (true = hold, false = release). Buffered size 1
	// with a drain-on-send so rapid toggles collapse to the last click.
	// Non-nil for the reversible-timed class (with interact/activity) and,
	// since tl1408, for the autopilot high-risk tier — registerAskTakeover
	// arms only this channel there, so the panel's 接管 button can park the
	// 109 B4 / 477 window while the user is present.
	takeover chan bool
	// reattach carries the 任务178 "the session was reopened and the panel is
	// back on screen" signal (NotifyAskReattached). Buffered size 1; sent
	// once per tab reopen from the desktop attach-replay hook, consumed by
	// Ask's wait loops to re-arm a fresh window — 打开后才计时: closing the
	// tab into the background must not spend the answer window the user
	// never saw. Every ask carries it (the getter is nil-safe), but only the
	// timed waits read it; attended asks ignore it.
	reattach chan struct{}
}

type plannerSessionResetter interface {
	ResetPlannerSession()
}

// RuntimeStatus is the frontend-facing snapshot of foreground turn state. It is
// intentionally more explicit than the legacy Running bool so UI code can
// distinguish a cancellable foreground turn from pending prompts and background
// jobs.
type RuntimeStatus struct {
	Running bool
	// 任务796 observability: the raw TurnDone fan-out window, separate from
	// the running||finishing merge above (see RuntimeStatus).
	Finishing          bool
	FinishingSinceUnix int64
	PendingPrompt      bool
	BackgroundJobs     int
	CancelRequested    bool
	// tl2094: when CancelRequested flipped true (unix seconds, 0 = not set).
	// The desktop foreground heal sweep reads this to age the third wedged
	// shape (canceling held with no live turn).
	CancelRequestedSinceUnix int64
	Cancellable              bool
	TurnID                   string
	Status                   event.TurnStatus
	TurnEventSeq             uint64
	ReplayAfterSeq           uint64
	// 任务461-P7 三级终止: the stop escalation mirror for the UI (L1 normal →
	// L2 force grace with a countdown deadline → L3 force).
	StopLevel        int
	StopDeadlineUnix int64
}

const (
	ToolApprovalAsk     = "ask"
	ToolApprovalAuto    = "auto"
	ToolApprovalDontAsk = "dontAsk"
	ToolApprovalYolo    = "yolo"
)

const (
	memoryRememberTool = "remember"
	memoryForgetTool   = "forget"
)

// RememberResult describes what happened when an approval rule was persisted.
type RememberResult struct {
	Rule      string
	Path      string
	Saved     bool
	CoveredBy string
	Err       error
}

// PlanModeReadOnlyCommandTrustResult describes what happened when a trusted bash
// command prefix was persisted for plan-mode research.
type PlanModeReadOnlyCommandTrustResult struct {
	Prefix    string
	Path      string
	Saved     bool
	CoveredBy string
	Err       error
}

type SessionRecoveryRequest struct {
	OriginalPath string
	Reason       string
	Mode         string
}

type SessionRecoveryInfo struct {
	OriginalPath string
	RecoveryPath string
	Existing     bool
	Reason       string
	BaseRevision int64
	DiskRevision int64
	Meta         agent.BranchMeta
	commit       *sessionRecoveryCommit
}

func snapshotConflictRevisions(err error) (base, disk int64) {
	var conflict *agent.SessionSnapshotConflictError
	if errors.As(err, &conflict) && conflict != nil {
		return conflict.BaseRevision, conflict.DiskRevision
	}
	return 0, 0
}

// OnCommit defers publication work until the controller has installed the
// recovery path and rebound all path-scoped state.
func (i SessionRecoveryInfo) OnCommit(fn func()) {
	if i.commit != nil && fn != nil {
		i.commit.hooks = append(i.commit.hooks, fn)
	}
}

// SessionPromotionInfo carries the deferred recovery-fork promotion outcome to
// the host (tl1403). CopyPath is the recovery fork the host surface may still
// be bound to; MainPath is the session file the controller now lives on after
// the copy's bytes were promoted back. An error from the handler does not roll
// the promotion back (the bytes already moved); it surfaces in the log only.
type SessionPromotionInfo struct {
	CopyPath string
	MainPath string
}

type sessionRecoveryCommit struct {
	hooks []func()
}

func (c *sessionRecoveryCommit) publish() {
	for _, hook := range c.hooks {
		hook()
	}
	c.hooks = nil
}

type externalFolderToolRefs interface {
	RegisterReadRoot(token, root string)
}

// Options carries the already-built pieces setup assembles. Lifecycle metadata
// lets the controller mint and rotate session files; Host/Commands are surfaced
// to frontends that resolve MCP prompts and slash commands.
type Options struct {
	Runner   agent.Runner
	Executor *agent.Agent
	Guardian *guardian.Session
	// RecoveryReviewer is the optional independent recovery reviewer (nil =
	// rule-only path with fail-closed human confirmation for ambiguous cases).
	RecoveryReviewer recovery.Reviewer
	// RecoveryHeadless blocks mutations that need confirmation instead of
	// waiting forever when no human decision channel exists.
	RecoveryHeadless bool
	// InboxSettledProbe reports whether an in-flight inbox item's source
	// message was already consumed (task 263): recovery then drops it along
	// the completion path instead of resurrecting consumed work onto the
	// guidance shelf after an update restart. nil keeps the old behaviour.
	InboxSettledProbe func(sessioninbox.InboxItemMeta) bool
	// InboxAppliedReceipts (P15) reports the guidance texts the session
	// transcript already injected as mid-turn steers — the durable application
	// receipt for desktop-source inbox rows, which carry no collab mailbox
	// cursor. On every store open, Uncertain residue rows whose body matches a
	// receipt are settled instead of replaying onto the shelf. nil keeps the
	// raw behaviour (nothing is auto-settled).
	InboxAppliedReceipts func(sessionPath string) map[string]struct{}
	// InboxAppliedBodyReceipts (任务866) reports the bodies of every plain
	// user turn the transcript durably holds — the application receipt for
	// follow-up rows, which no steer receipt ever describes (a degraded collab
	// follow-up parked as TranscriptNotDurable had no face left to settle it
	// and replayed onto the shelf after every restart). The residue matcher
	// consults it only after the steer faces miss. nil keeps the P15-only
	// behaviour.
	InboxAppliedBodyReceipts func(sessionPath string) map[string]struct{}
	// SessionTitleModel is the optional canonical provider/model ref the
	// session-title face (GenerateSessionTitle, tl1692) resolves before the
	// session's own model. Empty keeps the previous behaviour: the title call
	// rides the session's configured provider. Immutable after New.
	SessionTitleModel string
	// TaskBudget is the configured spend gate; unset leaves a turn unbounded.
	TaskBudget agent.TaskBudget
	// GoalTokenBudget bounds an unattended Goal loop by cumulative tokens.
	GoalTokenBudget int
	// Autopilot marks the run as unattended (task 49 A1): nobody can answer a
	// prompt. AutopilotMaxRuntime is the wall-clock bound and must be positive
	// whenever Autopilot is set - the CLI refuses that combination otherwise.
	Autopilot           bool
	AutopilotMaxRuntime time.Duration
	// AutopilotApprovalGrace is how long an unattended run waits for a human on an
	// approval prompt before the reviewer decides instead. Zero uses
	// DefaultAutopilotApprovalGrace; a negative value disables the fallback.
	AutopilotApprovalGrace time.Duration
	// AutopilotAskWait is how long an unattended run waits for a human on a
	// high-risk question before it stops with a terminal failure. Zero uses
	// DefaultAutopilotAskWait; tests set it short to exercise that path.
	AutopilotAskWait time.Duration
	// AutopilotAskTimeoutEnabled is the task-477 experimental ask-timeout
	// sub-option (default off, 铁律 2): when on together with Autopilot, an
	// expired ask wait answers the questions with an explicit refusal and the
	// run continues (the goal loop keeps going), and a zero AutopilotAskWait
	// means DefaultAutopilotAskTimeoutWait (15s). Off keeps the task-109 B4
	// terminal stop on DefaultAutopilotAskWait byte-for-byte.
	AutopilotAskTimeoutEnabled bool
	// AutopilotAskAutoContinue is the task-544 experimental ask
	// auto-continue sub-option (default off, 铁律 2): when on, a turn that
	// stops on a terminal error right after one of its asks was answered —
	// a human reply, the 477 timeout refusal, or the reversible
	// self-answer — gets exactly one host continuation turn carrying the
	// recorded decision, instead of idling until the user sends "continue".
	// Off keeps that idle stop byte-for-byte. Independent of
	// AutopilotAskTimeoutEnabled: that sub-option owns when a timeout counts
	// as a refusal, this one owns what happens after an answer.
	AutopilotAskAutoContinue bool
	// StandardContinuation (task 1070) mirrors the lab switch
	// standard_continuation (default off, 铁律 2): when on, every Standard
	// turn of this session is tagged ContinuationStandardFlow so the bounded
	// host-continuation helpers (executor-handoff nudge, Standard todo
	// continuation, stalled-intent repair, todo-progress nudge) become
	// reachable. The agent side still requires its own boot snapshot, so an
	// off snapshot keeps the pre-1070 behaviour regardless.
	StandardContinuation bool
	// InterruptedAutoResume (tl 1105, default off, 铁律 2) mirrors the lab
	// switch interrupted_auto_resume: when on, a turn that stops with a
	// genuine interruption (outcome unknown — the restart_update-execute
	// shape) gets exactly ONE host continuation turn carrying the
	// already-persisted bounded recovery summary, instead of idling until
	// the user manually opens the next round. Off keeps the pre-1105 idle
	// stop byte-for-byte.
	InterruptedAutoResume bool
	// StopReview (tl1460) carries the default stop-review layer's posture:
	// master switch + continuation ceiling (see stop_review.go for the
	// layered rules and the one-way iron law). The zero value keeps the
	// review ON — this is a defect remedy for the diagnosed silent
	// early-stop family, not an opt-in feature; Disabled flips it off and
	// MaxContinuations overrides the placeholder ceiling (候校准, tl1469).
	StopReview StopReviewOptions
	// PreapproveManaged carries the task-231 master switch, its four category
	// checkboxes, and the three home-derived paths the classifier matches on.
	// Boot resolves it from config; the zero value keeps every approval prompt
	// exactly where it is today (default-off experimental, 铁律 2).
	PreapproveManaged PreapproveManagedOptions
	// ApprovalTier selects who decides reversible unattended approvals
	// (task 52): "guardian" (default, A5), "parent" (parent session
	// self-approves low-risk with an audit notice), or "human" (never
	// auto-decide). High-risk approvals always refuse on every tier.
	ApprovalTier string
	// GoalEvaluator is the optional bounded Goal completion evaluator consulted
	// when the working model submits no update_goal report. nil fails closed:
	// the goal pauses instead of defaulting to continue.
	GoalEvaluator goaleval.Evaluator
	Sink          event.Sink
	Policy        permission.Policy
	// SubagentGate is the shared, mutable gate every headless-only sub-agent
	// surface (task, writer-capable skill sub-agents, planner) reads from. Nil
	// disables gating for those surfaces same as before this field existed.
	// SetToolApprovalMode and ApplyHeadlessApprovalMode call Update on it so a
	// runtime approval-mode switch reaches sub-agents, not just the parent
	// executor's own gate.
	SubagentGate *SharedHeadlessGate
	Label        string
	ModelRef     string
	// VisionModel is empty (off), "auto", or a canonical provider/model ref.
	// The resolver and selector are assembled by boot so the controller remains
	// transport-agnostic and tests can inject deterministic fake providers.
	VisionModel            string
	VisionProviderResolver func(string) (provider.Provider, error)
	VisionModelSelector    func(string, string) (string, bool)
	// MemorySystemReload regenerates only the memory (# Memory) region of the
	// system prompt from the latest on-disk memory. When set, the controller
	// calls it after each compaction and replaces the session's leading
	// system message, refreshing durable memory. nil disables it.
	// tl2450: withDuty=true ONLY from the compaction face, else strip-only.
	MemorySystemReload func(withDuty bool) string
	// ModelCapabilityResolver returns the adapter/config-resolved metadata for
	// the exact active model. Nil keeps the legacy config-only behavior.
	ModelCapabilityResolver func(*config.ProviderEntry) config.ResolvedModelCapability
	// FrozenImageInput belongs to the provider instance built for this runtime.
	FrozenImageInput *bool
	// FrozenAudioInput is the task-1008 counterpart: the audio-input decision
	// (protocol gate + modality + override) frozen for this runtime.
	FrozenAudioInput *bool
	// FrozenVideoInput is the tl1767 counterpart: the video-input decision
	// (protocol gate + modality + override) frozen for this runtime.
	FrozenVideoInput            *bool
	ImageCapabilityChanged      func() bool
	ModelSettingsRevision       string
	ModelSettingsSourceRevision string
	ModelSettingsCurrent        func() (string, error)
	// BeforeInboxDispatch lets the owner reserve runtime admission before a
	// queued message becomes a new turn. The returned release runs after claim
	// and synchronous turn admission, outside every controller lock.
	BeforeInboxDispatch func(*Controller) (func(), error)
	// OnInboxDispatchExhausted (任务579) fires without any controller lock when
	// the bounded runtime-unpublished retry budget is spent for one item —
	// the host's chance to surface the stuck message (desktop: a 570 delivery
	// receipt). Nil keeps the slog-only behaviour.
	OnInboxDispatchExhausted func(InboxDispatchExhausted)
	SystemPrompt             string
	// PinnedContextLoader snapshots the current session sidecar at turn
	// admission. The Agent persists changes as append-only user-role revisions.
	PinnedContextLoader PinnedContextLoader
	SessionDir          string
	SessionPath         string
	// SessionV4 optionally mirrors transcripts into sessions-v4 for the
	// session_storage=v4 experiment. Nil disables mirroring.
	SessionV4 *SessionV4Bridge
	Host      *plugin.Host
	// MCPHostProfile is the surface lazily created hosts declare; injected
	// hosts keep their own profile.
	MCPHostProfile plugin.HostProfile
	Commands       []command.Command
	Skills         []skill.Skill
	AllSkills      []skill.Skill
	SkillStore     *skill.Store
	AllSkillStore  *skill.Store
	// DisableImplicitSkillInvocation controls model-facing discovery only;
	// explicit /skill commands and management remain host-side capabilities.
	DisableImplicitSkillInvocation bool
	// SkillRunner executes a runAs=subagent skill in an isolated child loop.
	// ReadOnlySkillRunner is reserved for explicitly read-only entry points;
	// Plan itself is a workflow instruction and uses SkillRunner with the shared
	// Permissions/Sandbox gate. SkillProfile supplies model/effort display
	// metadata for the synthetic top-level run_skill event.
	SkillRunner         skill.SubagentRunner
	ReadOnlySkillRunner skill.SubagentRunner
	SkillProfile        skill.ProfileResolver
	Hooks               *hook.Runner
	Memory              *memory.Set
	Cleanup             func()
	// BalanceURL/BalanceKey wire the active provider's optional wallet-balance
	// endpoint and bearer key; empty when the provider declares no balance_url.
	BalanceURL    string
	BalanceKey    string
	BalanceClient *http.Client
	// Jobs is the session-scoped background-job manager (nil disables background jobs).
	Jobs *jobs.Manager
	// JobsHandoff marks Jobs as borrowed from an outgoing controller during a
	// hot model/settings swap (task 890): the replacement must not close the
	// shared manager when its own swap fails — the outgoing controller still
	// owns it. Ownership transfers only through AdoptJobs after the swap
	// commits; until then every close path leaves the manager running.
	JobsHandoff bool
	// BackgroundJobWake opts in to idle-session wake turns when an owned
	// background job finishes (task 553). Iron rule 2: default off; boot
	// snapshot — restart to apply.
	BackgroundJobWake BackgroundJobWakeOptions
	// TaskStore remains a FileStore-compatible authority. Desktop injects one
	// observed instance so recorder and task-control APIs share post-commit
	// projection hints; nil preserves the ordinary FileStore.
	TaskStore taskmonitor.WriteStore
	// WorkspaceLease is the Delivery writer owner shared with the executor.
	WorkspaceLease *workspacelease.Owner
	// Registry is the executor's live tool set, and PluginCtx the session-scoped
	// context; both are needed for hot-adding MCP servers via AddMCPServer.
	Registry  *tool.Registry
	PluginCtx context.Context
	// MCPDefaultCallTimeout is the global MCP call cap used by hot-connected
	// servers when they do not declare a server- or tool-specific override.
	MCPDefaultCallTimeout time.Duration
	// MCPConfigureSpec injects host-local launch and isolation policy into every
	// hot-connected server without persisting that state in project config.
	MCPConfigureSpec func(*plugin.Spec)
	// CapabilityRuntime is the controller-local authoritative MCP inventory used
	// by stable use_capability frontends. It shares Host processes with sibling
	// tabs but never shares their enabled/disabled state.
	CapabilityRuntime *agent.MCPCapabilityRuntime
	RuntimeGeneration uint64 // PublishGate generation for admission
	// RuntimeOwner isolates publish/drain gates and receipts to one
	// controller/session rebuild lineage. Nil preserves compatibility behavior.
	RuntimeOwner *extension.RuntimeOwner
	// WorkspaceRoot is the project root checkpoint restores are confined to ("" =
	// no confinement). Frontends pass the cwd they launched the session in.
	WorkspaceRoot          string
	ExternalFolderToolRefs externalFolderToolRefs
	// ResponseLanguage controls final-answer language preference. Empty/auto
	// means no transient injection because the stable language policy follows the
	// current user turn.
	ResponseLanguage string
	// ReasoningLanguage controls visible reasoning language preference. Empty/auto
	// means no transient injection because the stable language policy already
	// follows the conversation language.
	ReasoningLanguage string
	// SessionContextStatic carries boot-observed runtime facts that belong in a
	// host user-turn snapshot rather than the cache-stable system prompt. Only
	// Environment and Workspace are consumed; memory and skills stay live.
	SessionContextStatic sessioncontext.Sections
	// CapabilityDirectory renders the standing L1 capability directory block
	// (task 969) from the live catalog on each real user turn. Nil keeps the
	// session-context Capability catalog section empty.
	CapabilityDirectory func() (string, capability.DirectoryStats)
	// FileBranchesOnly keeps fork, branch, switch, and conversation rewind on
	// separate session files even for schema-2 logs. The desktop sets it until
	// its tabs bind to heads; every other frontend branches inside the log.
	FileBranchesOnly bool
	// DisableColdResumePrune suppresses the cold-resume cache-state notice.
	// Resume never rewrites history regardless of this flag.
	DisableColdResumePrune bool
	// Shell is the interpreter user-invoked "!" commands run under, so /shell
	// matches the agent's configured [tools.shell] choice. Zero value = auto.
	Shell sandbox.Shell
	// OnRemember, when set, is invoked with a new allow rule the user chose to
	// persist to disk (e.g. "Bash(go test:*)"). The callback is wired into the
	// permission Gate on EnableInteractiveApproval.
	OnRemember func(rule string) RememberResult
	// OnRememberPlanModeReadOnlyCommand persists a bash command prefix as trusted
	// read-only when the user chooses "always allow" from the plan-mode trust
	// prompt.
	OnRememberPlanModeReadOnlyCommand func(prefix string) PlanModeReadOnlyCommandTrustResult
	// OnCascadeDelegate (task 225) answers where — if anywhere — THIS
	// session's approval prompts should be forwarded to: the host resolves the
	// TASK SOURCE parent from selfPath (contact-bound grant, 24h) and hands
	// back its Ask channel. The parent's own semantics then decide (autopilot
	// answers; otherwise its user is asked). nil or ok=false keeps every
	// prompt local.
	OnCascadeDelegate func(selfPath string) (delegate agent.Asker, source string, ok bool)
	// AskApprovalRecorder (tl2081) turns ask chain events into approval-bucket
	// mail in the collaboration mail center (发起信 + 裁决留痕, task 320 d
	// 「裁决者必须记录」). The desktop wires one over the shared mail dir; nil
	// (CLI/serve, tests) keeps every ask byte-identical to the baseline.
	AskApprovalRecorder AskApprovalRecorder
	// OnCascadeSourceCapability (task 1022) reports a task source's declared
	// ask-responder capability so routeAsk can screen the hop before it
	// happens (tl 994: heartbeat sources and undeclared sources never take a
	// forwarded ask). nil declares nothing → every prompt stays local.
	OnCascadeSourceCapability func(source string) *CascadeSource
	// CascadeAskWait (task 1022) overrides the cascade hop's wait. 0 keeps
	// the cascadeWait default (env REASONIX_CASCADE_ASK_WAIT_SECONDS or
	// DefaultCascadeAskWait) — the cascade's own semantic, never the
	// autopilot high-risk wait.
	CascadeAskWait time.Duration
	// OnFallbackSwitch (task 242) executes the model swap to the fallback
	// target when the controller has decided a quota error qualifies. Host-
	// injected because the swap is a host-layer rebuild; selfPath says WHICH
	// session to swap (never an unrelated tab); nil keeps quota errors
	// surfacing exactly as before (default-off switch anyway).
	OnFallbackSwitch func(selfPath, target string) error
	// OnPersistWriteAccess writes sandbox.allow_write and an optional permission
	// rule to the workspace reasonix.toml as one transaction.
	OnPersistWriteAccess PersistWriteAccessFunc
	// WriteRoots is the session-scoped writable directory manager shared with
	// built-in file tools and bash.
	WriteRoots *sandbox.WritableRootSet
	// BashSandboxEnforced is true when this session's bash tool actually wraps
	// commands in an OS sandbox. Windows and bash=off leave this false so
	// directory prompts are not implied for unisolated shell writes.
	BashSandboxEnforced bool
	// SessionRecoveryMeta lets a frontend attach scope/topic/profile metadata to
	// an automatic recovery branch before it is written.
	SessionRecoveryMeta func(SessionRecoveryRequest) agent.BranchMeta
	// OnSessionRecovered is called after a stale runtime's transcript has been
	// saved as a recovery branch, before the controller commits to that branch.
	OnSessionRecovered func(SessionRecoveryInfo) error
	// OnSessionTransition transfers write ownership before an intentional
	// fork, branch, or switch publishes a different Session.
	OnSessionTransition func(SessionTransitionInfo) error
	// OnSessionPromoted is called after a deferred recovery-fork promotion has
	// moved the controller back onto the main session file (tl1352/tl1403).
	// Hosts keep their tab surface and lease on the fork copy until this fires;
	// it is the only notification that the writer returned to the main path.
	OnSessionPromoted func(SessionPromotionInfo) error
	// ApprovalTimeout bounds how long a tool-approval or ask prompt blocks waiting
	// for a user decision. Zero (default) waits forever — right for an interactive
	// terminal. Bot/headless frontends set a positive value so an unanswered
	// prompt can't wedge the session indefinitely (#4626, #4402).
	ApprovalTimeout time.Duration
	// Extensions is the frozen extension dispatcher for this controller
	// generation (Extension Protocol v2, stage 6b1). Nil means no v2 runtime
	// packages are installed: every extension wiring point takes an untouched
	// fast path. Boot installs it through SetExtensions because sidecars (and
	// therefore the dispatcher) only exist after snapshot assembly, which runs
	// after New.
	Extensions *dispatch.Dispatcher
	// ProviderResolver is the build's merged provider catalog — extension
	// sidecar providers folded over the config/broker base (stage 7). Nil when
	// no v2 runtime sidecar declared providers; ProviderCatalog then returns
	// nil and frontends enumerate providers from config alone, as before.
	ProviderResolver provider.Resolver
	// Ablation switches subsystems off for a benchmark arm. The zero value runs
	// everything.
	Ablation ablation.Set
	// SessionTemp is the logical-session private temporary directory manager
	// shared by sandboxed Bash calls. Nil creates a fresh Manager owned by this
	// Controller. Hot rebuilds pass the previous Controller's Manager so the
	// temporary directory survives model/settings swaps.
	SessionTemp *sessiontemp.Manager
}

// New builds a Controller. A nil Sink becomes event.Discard; unless the caller
// already provided a goalUsageTee (NewGoalUsageTee), the sink is wrapped in one
// so billable usage can be accounted to Goal budgets.
func controllerSessionTemp(existing *sessiontemp.Manager) *sessiontemp.Manager {
	if existing != nil {
		return existing
	}
	return sessiontemp.New()
}

func New(opts Options) *Controller {
	sink := opts.Sink
	if nilutil.IsNil(sink) {
		sink = event.Discard
	}
	usageTee, ok := sink.(*goalUsageTee)
	if !ok {
		usageTee = NewGoalUsageTee(sink).(*goalUsageTee)
		sink = usageTee
	}
	pluginCtx := opts.PluginCtx
	if pluginCtx == nil {
		pluginCtx = context.Background()
	}
	runtimeOwner := runtimeOwnerOrDefault(opts.RuntimeOwner)
	pluginCtx = extension.ContextWithRuntimeOwner(pluginCtx, runtimeOwner)
	if opts.Hooks != nil {
		opts.Hooks.SetSessionID(agent.BranchID(opts.SessionPath))
	}
	c := &Controller{
		inbox: inboxState{
			// Task 263: the host injects the mailbox-cursor probe so recovery
			// can drop already-consumed in-flight items.
			settledItem: opts.InboxSettledProbe,
			// P15: the host injects the transcript steer receipts so residue
			// rows that were already applied settle on store open instead of
			// replaying onto the shelf.
			appliedReceipts: opts.InboxAppliedReceipts,
			// 任务866: the follow-up twin — plain user-turn bodies back the
			// residue matcher for rows that already applied settle
			// instead of replaying onto the shelf.
			appliedBodies: opts.InboxAppliedBodyReceipts,
		},
		taskBudget:                 opts.TaskBudget,
		goalTokenBudget:            opts.GoalTokenBudget,
		sessionTitleModel:          strings.TrimSpace(opts.SessionTitleModel),
		autopilotApprovalGrace:     autopilotApprovalGrace(opts),
		approvalTier:               NormalizeApprovalTier(opts.ApprovalTier),
		autopilotAskWait:           opts.AutopilotAskWait,
		autopilotAskTimeoutEnabled: opts.AutopilotAskTimeoutEnabled,
		autopilotAskAutoContinue:   opts.AutopilotAskAutoContinue,
		standardContinuation:       opts.StandardContinuation,
		interruptedAutoResume:      opts.InterruptedAutoResume,
		stopReview:                 normalizeStopReviewOptions(opts.StopReview),
		preapproveManaged:          opts.PreapproveManaged,
		goals: goalMachine{
			tokenBudget: opts.GoalTokenBudget,
			autopilot:   opts.Autopilot && opts.AutopilotMaxRuntime > 0,
			deadline:    autopilotDeadline(opts.Autopilot, opts.AutopilotMaxRuntime),
		},
		runner:                            opts.Runner,
		executor:                          opts.Executor,
		guardianSess:                      opts.Guardian,
		guardianPath:                      guardian.PathFor(opts.SessionPath),
		evaluator:                         opts.GoalEvaluator,
		goalUsageTee:                      usageTee,
		sink:                              sink,
		policy:                            opts.Policy,
		subagentGate:                      opts.SubagentGate,
		label:                             opts.Label,
		modelRef:                          opts.ModelRef,
		visionModel:                       strings.TrimSpace(opts.VisionModel),
		visionProviderResolver:            opts.VisionProviderResolver,
		visionModelSelector:               opts.VisionModelSelector,
		memorySystemReload:                opts.MemorySystemReload,
		modelCapabilityResolver:           opts.ModelCapabilityResolver,
		frozenImageInput:                  opts.FrozenImageInput,
		frozenAudioInput:                  opts.FrozenAudioInput,
		frozenVideoInput:                  opts.FrozenVideoInput,
		imageCapabilityChanged:            opts.ImageCapabilityChanged,
		modelSettings:                     newControllerModelSettings(opts),
		prompt:                            newControllerPromptState(opts.SystemPrompt, opts.Executor),
		pinnedContextLoader:               opts.PinnedContextLoader,
		sessionContextStatic:              opts.SessionContextStatic,
		capabilityDirectory:               opts.CapabilityDirectory,
		sessionDir:                        opts.SessionDir,
		sessionV4:                         opts.SessionV4,
		sessionPath:                       opts.SessionPath,
		commands:                          atomic.Pointer[[]command.Command]{},
		skills:                            newSkillSet(opts.Skills, opts.AllSkills, opts.SkillStore, opts.AllSkillStore),
		disableImplicitSkillInvocation:    opts.DisableImplicitSkillInvocation,
		skillRunner:                       opts.SkillRunner,
		readOnlySkillRunner:               opts.ReadOnlySkillRunner,
		skillProfile:                      opts.SkillProfile,
		hooks:                             opts.Hooks,
		memory:                            newMemoryManager(opts.Memory),
		cleanup:                           opts.Cleanup,
		responseLanguage:                  config.NormalizeLanguage(opts.ResponseLanguage),
		reasoningLanguage:                 config.NormalizeReasoningLanguage(opts.ReasoningLanguage),
		disableColdResumePrune:            opts.DisableColdResumePrune,
		headPolicy:                        sessionHeadPolicy{fileBranchesOnly: opts.FileBranchesOnly},
		shell:                             opts.Shell,
		onRemember:                        opts.OnRemember,
		onRememberPlanModeReadOnlyCommand: opts.OnRememberPlanModeReadOnlyCommand,
		onCascadeDelegate:                 opts.OnCascadeDelegate,
		askApproval:                       opts.AskApprovalRecorder,
		onCascadeSourceCapability:         opts.OnCascadeSourceCapability,
		cascadeAskWait:                    opts.CascadeAskWait,
		onFallbackSwitch:                  opts.OnFallbackSwitch,
		writeAccess:                       newControllerWriteAccess(opts),
		sessionRecoveryMeta:               opts.SessionRecoveryMeta,
		onSessionRecovered:                opts.OnSessionRecovered,
		onSessionTransition:               opts.OnSessionTransition,
		onSessionPromoted:                 opts.OnSessionPromoted,
		balanceURL:                        opts.BalanceURL,
		balanceKey:                        opts.BalanceKey,
		balanceClient:                     opts.BalanceClient,
		jobs:                              opts.Jobs,
		jobsBorrowed:                      opts.JobsHandoff,
		workspaceLease:                    opts.WorkspaceLease,
		mcp:                               newMcpManager(opts.Host, opts.Registry, pluginCtx, opts.MCPHostProfile),
		mcpDefaultCallTimeout:             opts.MCPDefaultCallTimeout,
		mcpConfigureSpec:                  opts.MCPConfigureSpec,
		capabilityRuntime:                 opts.CapabilityRuntime,
		ablation:                          opts.Ablation,
		workspaceRoot:                     opts.WorkspaceRoot,
		externalFolderToolRefs:            opts.ExternalFolderToolRefs,
		providerResolver:                  opts.ProviderResolver,
		runtimeGeneration:                 opts.RuntimeGeneration,
		runtimeOwner:                      runtimeOwner,
		approval:                          newApprovalManager(opts.Policy, ToolApprovalAsk, opts.ApprovalTimeout),
	}
	// tl1795: the unattended flag left the struct literal with its atomic.Bool
	// conversion — construction-time value, live-clearable later (see
	// ClearAutopilotPosture).
	c.autopilot.Store(opts.Autopilot && opts.AutopilotMaxRuntime > 0)
	// Session-private temporary directory: reuse a shared Manager on hot
	// rebuild, otherwise create one. Retain so ReleaseResources/Close drop the
	// owner reference without racing a replacement Controller.
	c.sessionTemp = controllerSessionTemp(opts.SessionTemp)
	c.sessionTemp.Retain()
	if strings.TrimSpace(opts.WorkspaceRoot) != "" {
		c.legacyResearchArchive = legacyResearchArchive{store: autoresearch.NewStore(opts.WorkspaceRoot)}
	}
	if opts.Extensions != nil {
		c.extensions = opts.Extensions
		c.sink = newFrontendEventSink(c.sink, opts.Extensions)
		if c.executor != nil {
			c.executor.SetExtensions(opts.Extensions)
		}
	}
	// Checkpoints: bind a store to the session and route writer pre-edits into it.
	c.rebindCheckpoints(opts.SessionPath)
	c.setActiveJobSession(opts.SessionPath)
	c.initBackgroundJobWake(opts.BackgroundJobWake)
	// Observe Steer / unapplied-steer for durable inbox state transitions.
	// Must wrap both the controller sink and the executor sink: agent.Steer
	// emits on the executor path, TurnDone on the controller path.
	// 748 race-B: this wrap MUST land before rebindInbox — the inbox OnChange
	// callback (bindInboxStoreNotifications) and rebind's recovered-notice
	// goroutine read c.sink from the sessioninbox pump goroutine, so
	// registering them ahead of the final wrap let those reads race this write.
	c.sink = &inboxEventSink{inner: newTurnEventSink(c.sink, c), c: c}
	if c.executor != nil {
		c.executor.SetSink(c.sink)
	}
	c.rebindInbox()
	c.rebindReminders()
	cmdsInit := opts.Commands
	c.commands.Store(&cmdsInit)
	if c.executor != nil {
		c.wireMutationObserver()
		c.executor.SetMemoryQueue(c)
		// 任务461-P9: durable guidance injection at every tool-round gap.
		c.bindAgentToolRoundGap()
		// 任务920 压缩单飞门: release turns parked behind an in-flight
		// compaction the moment the pass settles (agent goroutine, every exit
		// path). Without this the parked FIFO strands until the next submit.
		c.executor.SetCompactionSettledHook(c.onCompactionSettled)
		// tl-1194 压缩后宿主状态刷新: rebuild host-owned state (memory region,
		// live snapshot) from the same deferred release, strictly BEFORE the
		// settle hook (tl2450: these releases ARE compaction exits, withDuty=true).
		c.executor.SetHostStateRebuildHook(func() { c.rebuildHostState(true) })
		// tl1357b 必做2: guidance recorded unapplied with no durable row behind
		// it (in-memory Steer face / flush legacy entries) docks a manifest row
		// so it survives a process exit as resendable work.
		c.executor.SetUnappliedSteerDockHook(c.dockUnappliedSteerRow)
	}
	// Auto Guard is built into Auto. Ask and YOLO bypass it through the mode
	// provider, so no separate enablement state is needed.
	c.initRecoveryGate(opts.RecoveryReviewer, opts.RecoveryHeadless)
	// Task monitoring: record background-job lifecycle into the project-local
	// task store so CLI, Desktop, scripts, and future clients observe the same
	// state/event evidence. The recorder swallows its own failures — monitoring
	// must never affect the agent pipeline. The session id is resolved lazily
	// because the session path is only fixed once the first turn begins.
	c.initializeTaskRecorder(opts.TaskStore)
	c.initializeRuntimeState()
	return c
}

func (c *Controller) initializeTaskRecorder(store taskmonitor.WriteStore) {
	if c.jobs == nil || c.workspaceRoot == "" {
		return
	}
	if store == nil {
		store = taskmonitor.NewFileStore(filepath.Join(".reasonix", "tasks"))
	}
	recorder := taskmonitor.NewTaskRecorder(
		store, c.workspaceRoot, func() string { return c.parentSessionID() },
	)
	c.jobs.SetTaskRecorder(recorder)
	// 工作流子代理节点（tl1324 G6）共用这同一个 recorder：任务面板对 jobs
	// 后台任务与 workflow 节点看到同一份 store/实例。★不得在 workflow 侧再
	// NewTaskRecorder——双实例 runtimeOwnerID 互斥守卫互拒对方条目，heartbeat
	// lease 也是 per-instance。
	workflow.SetTaskMonitorRecorder(recorder)
}

// SetDisplayRecorder installs an optional hook used by frontends that persist a
// shorter user-facing transcript than the fully composed model prompt.
func (c *Controller) SetDisplayRecorder(fn func(content, display string)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.displayRecorder = fn
}

// SetExtensions installs the extension dispatcher after construction. Boot
// uses it because sidecars — and therefore the dispatcher — only exist after
// snapshot assembly, which runs after New. First non-nil install wins for the
// cold-start path; use ReplaceExtensions for generation-safe rebuild swaps.
// Nil is a no-op. The executor agent receives the same dispatcher (stage 6b2).
func (c *Controller) SetExtensions(d *dispatch.Dispatcher) {
	if d == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.extensions != nil {
		return
	}
	c.installExtensionsLocked(d)
}

// ReplaceExtensions atomically swaps the dispatcher for a reused controller
// after a narrow rebuild. Updates sink strategy owner and executor together.
func (c *Controller) ReplaceExtensions(d *dispatch.Dispatcher) {
	if c == nil || d == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.installExtensionsLocked(d)
}

func (c *Controller) installExtensionsLocked(d *dispatch.Dispatcher) {
	c.extensions = d
	// Keep the inbox observer as the outermost sink so Steer/unapplied events
	// always update durable state, while still installing/updating the
	// frontendEventSink wrapper underneath for extension rulings.
	switch sink := c.sink.(type) {
	case *inboxEventSink:
		if lifecycle, ok := sink.inner.(*turnEventSink); ok {
			current := lifecycle.innerSnapshot()
			if existing, ok := current.(*frontendEventSink); ok {
				existing.setDispatcher(d)
			} else {
				lifecycle.setInner(newFrontendEventSink(current, d))
			}
		} else if existing, ok := sink.inner.(*frontendEventSink); ok {
			existing.setDispatcher(d)
		} else {
			sink.inner = newTurnEventSink(newFrontendEventSink(sink.inner, d), c)
		}
	case *frontendEventSink:
		sink.setDispatcher(d)
		// Ensure inbox observer stays outer.
		c.sink = &inboxEventSink{inner: newTurnEventSink(sink, c), c: c}
	default:
		c.sink = &inboxEventSink{inner: newTurnEventSink(newFrontendEventSink(c.sink, d), c), c: c}
	}
	if c.executor != nil {
		c.executor.SetExtensions(d)
		c.executor.SetSink(c.sink)
	}
}

// SetProviderResolver replaces the session's merged provider catalog (narrow
// rebuild after sidecar Manager roll). Nil clears extension-hosted providers.
func (c *Controller) SetProviderResolver(r provider.Resolver) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.providerResolver = r
	c.mu.Unlock()
}

// SetOnSessionRecovered installs the ownership handoff invoked before the
// controller commits to an automatically created recovery branch. Frontends
// that acquire their session owner after controller construction (for example
// reasonix serve) use this before publishing the controller.
func (c *Controller) SetOnSessionRecovered(fn func(SessionRecoveryInfo) error) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onSessionRecovered = fn
}

func (c *Controller) sessionRecoveredHandler() func(SessionRecoveryInfo) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.onSessionRecovered
}

// SetOnSessionPromoted installs the deferred-promotion notification (tl1403).
// The promotion fires on a save cycle after the fork went quiet on the main
// file, so a host that acquired its lease at fork time is still bound to the
// copy path until this hands the ownership facts over.
func (c *Controller) SetOnSessionPromoted(fn func(SessionPromotionInfo) error) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onSessionPromoted = fn
}

func (c *Controller) sessionPromotedHandler() func(SessionPromotionInfo) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.onSessionPromoted
}

func (c *Controller) recordDisplay(content, display string) {
	if strings.TrimSpace(display) == "" || content == display {
		return
	}
	c.mu.Lock()
	record := c.displayRecorder
	c.mu.Unlock()
	if record != nil {
		record(content, display)
	}
}

// ToolContractEntries returns a stable snapshot of the executor's live tool
// contract: provider-visible names, descriptions, canonical schemas, and
// read-only flags. It is intended for diagnostics and regression tests.
func (c *Controller) ToolContractEntries() []tool.ContractEntry {
	if c == nil {
		return nil
	}
	reg := c.mcp.registry()
	if reg == nil {
		return nil
	}
	return reg.ContractEntries()
}

// AllToolContractEntries returns every registered tool, including those hidden
// from the provider-visible schema and only reachable via use_capability.
func (c *Controller) AllToolContractEntries() []tool.ContractEntry {
	if c == nil {
		return nil
	}
	reg := c.mcp.registry()
	if reg == nil {
		return nil
	}
	return reg.AllContractEntries()
}

// ProviderCatalog returns the session's merged provider catalog: the config
// (or broker) base plus every provider a live extension sidecar declared,
// keyed by ref — extension refs carry their plugin/<plugin>/<provider>/<model>
// namespace. Nil when no sidecar declared providers, so frontends can tell
// "enumerate config only" apart from "the extension catalog is empty".
func (c *Controller) ProviderCatalog() []provider.Descriptor {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	r := c.providerResolver
	c.mu.Unlock()
	if r == nil {
		return nil
	}
	return r.Catalog()
}

func (c *Controller) recordDisplayForNewUser(startMessages int, display string) {
	if strings.TrimSpace(display) == "" {
		return
	}
	msgs := c.History()
	if startMessages > len(msgs) {
		startMessages = len(msgs)
	}
	for _, m := range msgs[startMessages:] {
		if agent.IsUserAuthoredTurnMessage(m) {
			c.recordDisplay(m.Content, display)
			return
		}
	}
}

// SetSessionEffortOverride applies a session-scoped reasoning-depth override
// to the running agent (no rebuild) and reports whether the provider honors
// per-request depth; false means the caller must fall back to the rebuild
// path instead of writing an override the endpoint would ignore.
func (c *Controller) SetSessionEffortOverride(level string) bool {
	if c.executor == nil {
		return false
	}
	return c.executor.SetSessionEffortOverride(level)
}

// SetSessionModelOverride arms a session-scoped model override on the running
// agent (no rebuild; task 148) and reports acceptance; false means the caller
// must fall back to the rebuild path (unresolvable targets, recovery forks,
// hosts without a resolver seam). Mirrors SetSessionEffortOverride; task 602
// carried the entry-derived extras so a hot switch rebinds pricing and the
// window scalars exactly as a rebuild would.
func (c *Controller) SetSessionModelOverride(ref string, extras agent.ModelOverrideExtras) bool {
	if c.executor == nil {
		return false
	}
	return c.executor.SetSessionModelOverride(ref, extras)
}

// SetSessionModelOverrideWithEffort arms the destination together with the
// host-folded effort (task 1161b): the folded level feeds the destination's
// construction and is adopted through its per-request vocabulary, so a
// cross-vocabulary switch (deepseek max → MiMo high) lands the depth the
// destination actually expresses instead of declining the arm or carrying a
// stale depth the next request would reject.
func (c *Controller) SetSessionModelOverrideWithEffort(ref string, extras agent.ModelOverrideExtras, effort string) bool {
	if c.executor == nil {
		return false
	}
	return c.executor.SetSessionModelOverrideWithEffort(ref, extras, effort)
}

// controllerModelIdentity is the model-identity surface a hot model switch
// rebinds (task 602). A full rebuild derives every field from the new entry;
// the fast path rebinds them atomically through SetModelIdentity, and the
// active* accessors fall back to the construction identity per zero field.
type controllerModelIdentity struct {
	modelRef   string
	label      string
	balanceURL string
	balanceKey string
	// imageInput rebinds the frozen image-input gate; nil keeps the
	// construction snapshot.
	imageInput *bool
	// audioInput rebinds the task-1008 frozen audio gate on the same seam.
	audioInput *bool
	// videoInput rebinds the tl1767 frozen video gate on the same seam.
	videoInput *bool
}

// SetModelIdentity atomically rebinds the construction-time model identity:
// the canonical ref (cache TTL, listing projections, vision resolution), the
// human label (future branch file names), the wallet-balance endpoint, and
// the frozen image-input gate. Zero/nil fields keep the construction value.
func (c *Controller) SetModelIdentity(ref, label, balanceURL, balanceKey string, imageInput, audioInput, videoInput *bool) {
	c.modelIdentitySwap.Store(&controllerModelIdentity{
		modelRef:   strings.TrimSpace(ref),
		label:      strings.TrimSpace(label),
		balanceURL: balanceURL,
		balanceKey: balanceKey,
		imageInput: imageInput,
		audioInput: audioInput,
		videoInput: videoInput,
	})
}

// activeModelRef returns the canonical provider/model ref serving the session.
func (c *Controller) activeModelRef() string {
	if id := c.modelIdentitySwap.Load(); id != nil && id.modelRef != "" {
		return id.modelRef
	}
	return c.modelRef
}

// activeLabel returns the human-readable model label.
func (c *Controller) activeLabel() string {
	if id := c.modelIdentitySwap.Load(); id != nil && id.label != "" {
		return id.label
	}
	return c.label
}

// activeBalance returns the wallet-balance endpoint of the active provider.
func (c *Controller) activeBalance() (url, key string) {
	if id := c.modelIdentitySwap.Load(); id != nil {
		if id.balanceURL != "" || id.balanceKey != "" {
			return id.balanceURL, id.balanceKey
		}
	}
	return c.balanceURL, c.balanceKey
}

// activeImageInput returns the frozen image-input gate, falling back to the
// construction snapshot when the swap carries none.
func (c *Controller) activeImageInput() *bool {
	if id := c.modelIdentitySwap.Load(); id != nil && id.imageInput != nil {
		return id.imageInput
	}
	return c.frozenImageInput
}

// activeAudioInput mirrors activeImageInput for the task-1008 audio gate.
func (c *Controller) activeAudioInput() *bool {
	if id := c.modelIdentitySwap.Load(); id != nil && id.audioInput != nil {
		return id.audioInput
	}
	return c.frozenAudioInput
}

// activeVideoInput mirrors activeImageInput for the tl1767 video gate.
func (c *Controller) activeVideoInput() *bool {
	if id := c.modelIdentitySwap.Load(); id != nil && id.videoInput != nil {
		return id.videoInput
	}
	return c.frozenVideoInput
}

func (c *Controller) markEditedForNewUser(startMessages int, original string) {
	if strings.TrimSpace(original) == "" || c.executor == nil {
		return
	}
	s := c.executor.Session()
	msgs := s.Snapshot()
	if startMessages > len(msgs) {
		startMessages = len(msgs)
	}
	for i := startMessages; i < len(msgs); i++ {
		if !agent.IsUserAuthoredTurnMessage(msgs[i]) {
			continue
		}
		if agent.UserMessageText(msgs[i]) == original {
			return
		}
		msgs[i].Edited = true
		msgs[i].Original = original
		// A periodic autosave may already contain this user message without its
		// local edit metadata. Classify the mutation atomically so the turn-end
		// save performs an owned rewrite instead of forking a bogus
		// same-revision recovery branch. Edited/Original are local-only display
		// metadata (provider requests ignore them), so this must not report a
		// cache-prefix change — ReplaceLocalMetadata, not Rewrite.
		s.ReplaceLocalMetadata(msgs)
		return
	}
}

// ckptDir derives a session's checkpoint directory from its file path
// (…/<id>.jsonl → …/<id>.ckpt). Empty path → empty (in-memory checkpoints).
func ckptDir(sessionPath string) string {
	return store.SessionCheckpointDir(sessionPath)
}

// rebindCheckpoints points the store at the (possibly new) session, loading any
// checkpoints already on disk, and resets the turn boundaries. Called on
// construction and whenever the session path changes (NewSession/Resume/SetSessionPath).
// Also re-wires the mutation observer so capture targets the new store.
func (c *Controller) rebindCheckpoints(sessionPath string) {
	c.goals.setStatePath(goalStatePath(sessionPath))
	c.checkpoints.rebind(ckptDir(sessionPath), c.workspaceRoot)
	c.rebindTurnEvents(sessionPath)
	if c.executor != nil {
		c.wireMutationObserver()
	}
}

// commands (frontend → controller)

// spawnGuardedTurn launches an admitted turn body plus its autosave companion.
// The caller must already have claimed admission (running=true) under c.mu.
// userMessage (tl2355) rides the admission turn_started frame with the user
// message that opens the turn so remote frontends can render it immediately;
// callers without the text at hand pass nil and the frame keeps the legacy
// shape.
//
// tl2256 R4 (B1): mint the transcript id once HERE, before the admission
// frame is emitted, and bridge it to the run ctx (WithTurnUserMessageID —
// announce id == transcript id), the frame (existing frame stamped; a nil
// frame upgrades to an id-only payload for desktop direct submits) and the
// submission→message ledger record (SubmitResult.MessageID receipt). Inbox
// paths that pre-minted reach this point pre-stamped and stay untouched.
func (c *Controller) spawnGuardedTurn(ctx context.Context, cancel context.CancelFunc, body func(ctx context.Context) error, userMessage *event.TurnUserMessage) {
	preMinted := userMessage != nil && strings.TrimSpace(userMessage.ID) != ""
	if !preMinted {
		msgID := agent.NewMessageID()
		innerBody := body
		body = func(turnCtx context.Context) error { return innerBody(agent.WithTurnUserMessageID(turnCtx, msgID)) }
		if userMessage != nil {
			userMessage.ID = msgID
		} else if c.turnEventRoutingSubmissionID() != "" {
			// Desktop direct submit: no display text reached the admission
			// chain (the optimistic row lives on the frontend), so the frame
			// carries the identity only. The ledger record below is what the
			// submit receipt reads back.
			userMessage = &event.TurnUserMessage{ID: msgID, Role: "user"}
		}
		if ledger := c.turnEventLedger(); ledger != nil {
			ledger.RecordMessageIDForPendingSubmission(msgID)
		}
	}
	body = c.prepareTurnAdmission(body, userMessage)
	ctx, completion := withGuardedTurnCompletion(ctx)
	// Task 303: stamp the generation this completion belongs to, so a late
	// finish from a turn abandoned by the deadlock self-heal is recognized as
	// stale instead of clearing the freshly reopened gate.
	c.mu.Lock()
	completion.generation = c.turnGeneration
	c.mu.Unlock()
	c.liveness.reset(time.Now())
	c.autosaveWG.Go(func() {
		c.autosaveWhileRunning(ctx)
	})
	go func() {
		defer cancel()
		defer func() {
			if r := recover(); r != nil {
				// Task 371 (A1): a turn panic must never lose its call stack —
				// the recover site is the only place the stack still exists.
				// Log with the stack and keep the original error contract
				// (finishGuardedTurn still receives the same internal error).
				stack := debug.Stack()
				slog.Error("controller: turn goroutine panic", "panic", r, "stack", string(stack))
				c.finishGuardedTurn(fmt.Errorf("internal error: %v", r), completion)
			}
		}()
		err := body(ctx)
		c.finishGuardedTurn(explainError(err), completion)
	}()
}

// finishGuardedTurn keeps admission closed while TurnDone is delivered. The
// sink fan-out may detach per-turn transports; allowing a replacement turn in
// after running=false but before that fan-out completed let the old completion
// clear or inherit the replacement turn's transport.
//
// When the window closes, the oldest parked turn (if any) is started under the
// SAME critical section that clears finishing: opening the gate first and then
// re-admitting would let an unrelated submit slip in ahead and bounce the
// parked turn back to a drop. Remaining parked turns drain one per
// finishGuardedTurn, preserving FIFO order. Rotation cannot interleave here:
// beginRotation refuses while running or finishing, and the drain flips
// finishing directly into running.
func (c *Controller) finishGuardedTurn(err error, completion *guardedTurnCompletion) {
	c.memory.clearAutoRemember()
	c.mu.Lock()
	// Task 303: a completion from an abandoned (deadlock-self-healed) turn must
	// not touch the gate the current turn now owns — no state flip, no TurnDone
	// over the replacement turn's stream. Only slog: the turn is already gone.
	if completion != nil && completion.generation != c.turnGeneration {
		staleGen, current := completion.generation, c.turnGeneration
		c.mu.Unlock()
		slog.Warn("control: stale turn completion ignored after deadlock self-heal",
			"completion_generation", staleGen, "current_generation", current, "err", err)
		return
	}
	cancelRequested := c.canceling
	c.running = false
	// A live controller keeps admission closed until TurnDone fan-out finishes.
	// Close has already sealed admission permanently, so a late completion must
	// not resurrect a finishing state after teardown.
	c.finishing = !c.closed
	c.finishingBoundary.begin(c.finishing)
	if c.finishing {
		c.finishingSince = time.Now()
	} else {
		c.finishingSince = time.Time{}
	}
	c.cancel = nil
	c.forceCancel = nil
	// 任务461-P7: the stop escalation state dies with its turn — the next stop
	// starts fresh at L1 (a completed turn must not inherit a live countdown).
	c.resetStopEscalationLocked()
	// Task 303: the interrupt state dies with its turn — previously
	// interrupting had no clear point at all, so any later stall check would
	// have inherited a stale interrupt from a finished turn.
	c.interrupting = false
	c.interruptRequestedAt = time.Time{}
	// 任务920: a deferred park-interrupt dies with its turn too — the turn is
	// already finished, there is nothing left to cancel at compaction settle.
	c.interruptDeferred = false
	// Keep cancelling visible through TurnDone fan-out; clearing it here creates
	// a finishing-only window before Stop reaches its durable terminal event.
	// A closed controller has no live surface and may clear immediately.
	if c.closed {
		c.canceling = false
		c.cancelingSince = time.Time{}
	}
	c.mu.Unlock()

	c.refreshRuntimeState(event.Event{})
	defer func() {
		c.mu.Lock()
		// 任务796: the same stale-completion logic as the entry check above,
		// but for a finisher that was stuck INSIDE the fan-out (e.g. Emit
		// blocked) while HealStuckFinishing reopened the gate. Its deferred
		// cleanup must neither clear the current window's finishing flag nor
		// spawn a parked body over a live replacement turn — bail entirely.
		if completion != nil && completion.generation != c.turnGeneration {
			staleGen, current := completion.generation, c.turnGeneration
			c.mu.Unlock()
			slog.Warn("control: stale finisher cleanup skipped after gate heal",
				"completion_generation", staleGen, "current_generation", current, "err", err)
			return
		}
		c.finishing = false
		c.finishingSince = time.Time{}
		// tl2094 诊断锚（fence 生命周期·正常清除）: the completion clear is
		// the counterpart of "cancel requested" — held_for reconstructs the
		// stop→clear loop, and a MISSING line here is the wedged shape's
		// fingerprint (the 20261208 scene held the flag for 17.8 minutes).
		if !c.cancelingSince.IsZero() {
			slog.Info("control: turn completion cleared canceling",
				"held_for", time.Since(c.cancelingSince).Round(time.Millisecond),
				"generation", c.turnGeneration)
		}
		c.canceling = false
		c.cancelingSince = time.Time{}
		c.finishingBoundary.end()
		if c.closed {
			c.mu.Unlock()
			c.refreshRuntimeState(event.Event{})
			return
		}
		if len(c.parkedTurns) == 0 || (c.executor != nil && c.executor.CompactionInFlight()) {
			// 任务920: with a compaction pass still in flight the parked bodies
			// stay queued even when non-empty — spawning one now would inject
			// into the pass's snapshot→install window (the very hole the gate
			// closes). onCompactionSettled drains them when the pass settles.
			compacting := len(c.parkedTurns) > 0
			c.mu.Unlock()
			// A mid-turn /compact that arrived too late for a tool-round gap (the
			// turn ended without another one): run it now that the turn gate is
			// clear. An in-flight compaction keeps the request parked for the
			// next turn's gap instead of blocking here.
			if c.executor == nil || !c.executor.CompactionInFlight() {
				if focus, ok := c.takeMidTurnCompact(); ok {
					c.runMidTurnCompact(focus)
				}
			}
			// 任务807: the gate just closed — reconcile window-era unowned
			// claims before the kick below, so a stray whose claiming pipeline
			// died requeues and is re-consumed in the same breath.
			c.releaseUnownedInboxClaims("finish_close")
			// No parked compatibility body: admit the next durable inbox item.
			c.maybeDispatchInbox()
			// 任务553: the gate just reopened — re-arm the idle-session wake in
			// case completion notes queued while a turn was running. All wake
			// guards (yield/budget/throttle) re-checked at fire time.
			c.wakeKickAfterTurnFinished()
			c.refreshRuntimeState(event.Event{})
			if compacting {
				slog.Info("control: parked turns held behind in-flight compaction at turn close")
			}
			return
		}
		next := c.parkedTurns[0]
		c.parkedTurns = c.parkedTurns[1:]
		ctx, cancel := context.WithCancel(extension.ContextWithRuntimeOwner(context.Background(), c.runtimeOwner))
		forceCtx, forceCancel := context.WithCancel(extension.ContextWithRuntimeOwner(context.Background(), c.runtimeOwner))
		ctx = agent.WithStopForce(ctx, forceCtx.Done())
		c.cancel = cancel
		c.forceCancel = forceCancel
		c.running = true
		c.canceling = false
		c.cancelingSince = time.Time{}
		c.mu.Unlock()
		// 任务807: same reconciliation as the no-parked close — the drain keeps
		// the gate busy, so a window-era stray would strand through every
		// window until the final one without this pass.
		c.releaseUnownedInboxClaims("finish_close_parked")
		// tl1357b: the entry's wrapper settles its replay row (核销) at body
		// start — see runGuardedOrParkReplay / settleParkReplay.
		c.spawnGuardedTurn(ctx, cancel, next.run, next.replay.turnUserMessage())
		c.refreshRuntimeState(event.Event{})
	}()
	c.inbox.mu.Lock()
	// Prefer a single representative id for the wire event (first active).
	// Full multi-item ack happens in onInboxTurnDone via activeItemIDs.
	activeInboxID := ""
	for id := range c.inbox.activeItemIDs {
		activeInboxID = id
		break
	}
	c.inbox.mu.Unlock()
	done := event.Event{
		Kind:           event.TurnDone,
		Err:            err,
		Cancelled:      cancelRequested,
		Outcome:        turnOutcome(err),
		CheckpointTurn: c.validatedCheckpointTurn(completion),
		Receipt:        c.executor.CompletionReceipt(),
		ItemID:         activeInboxID,
	}
	if done.CheckpointTurn != nil {
		changes := completion.checkpoint.store.FreezeTurnChanges(*done.CheckpointTurn)
		if done.Receipt == nil && (len(changes.Files) > 0 || len(changes.Reasons) > 0) {
			done.Receipt = &event.CompletionReceipt{Verdict: "unknown"}
		}
		if done.Receipt != nil {
			// Detach the executor's receipt before adding host-owned file facts.
			receipt := *done.Receipt
			receipt.Diff = changes.Summary()
			receipt.Interrupted = cancelRequested
			done.Receipt = &receipt
		}
	}
	done.Receipt = bindCompletionLogSources(done.Receipt, c.History())
	done = c.applyTurnDoneProtocol(done, cancelRequested)
	// tl-1213: a watchdog-aborted turn must not present as a user stop. The
	// cancel machinery unwinds it as a cancellation, so the cause is rewritten
	// to the stall abort — the ledger records failed-with-cause, the notice
	// already told the user why, and terminalTurnStatus lands on TurnFailed
	// instead of a silent interrupted.
	if armed := c.takePreflightStallAbort(completion); armed != nil && errors.Is(err, context.Canceled) {
		done.Err = &TurnPreflightStallAbortError{ToolName: armed.cause.toolName, CallID: armed.cause.callID, Silence: armed.silence}
		done.Cancelled = false
	}
	c.applyToolRecoveryTurnStatus(&done, completion)
	var readErr *agent.IncompleteReadError
	if errors.As(err, &readErr) {
		done.ReadPause = readErr.Pause
	}
	done.Diagnostic = provider.DiagnoseFailure(err)
	done.Detail = provider.FailureDiagnosticDetail(done.Diagnostic)
	if !cancelRequested {
		done.ProtocolRecovery = c.executor.PendingProtocolRecovery()
	}
	var readinessErr *agent.FinalReadinessError
	if errors.As(err, &readinessErr) {
		done.Readiness = &event.FinalReadiness{Attempts: readinessErr.Attempts, Missing: append([]string(nil), readinessErr.Missing...)}
	}
	// Ack active durable items before exposing TurnDone. Frontends commonly
	// refresh the inbox from that event and must not observe already-consumed
	// steers in the completed turn. Dispatch still waits for finishing to clear.
	generation := uint64(0)
	if completion != nil {
		generation = completion.generation
	}
	c.onInboxTurnDone(generation)
	c.sink.Emit(done)
}

// Send starts a turn with an uncomposed message. The controller applies
// plan-mode, memory, and background-job framing inside the async turn path.
func (c *Controller) Send(input string) {
	c.SendWithRaw(input, input)
}

// SendWithRaw starts a turn with separate model input and raw prompt text.
func (c *Controller) SendWithRaw(input, raw string) {
	c.runGuarded(func(ctx context.Context) error { return c.runGoalLoopWithRaw(ctx, input, raw) })
}

// planApprovalTool is the Tool name on the ApprovalRequest the controller emits
// to gate a proposed plan. Frontends key their plan-approval UI on it (the
// desktop renders a plan card; the chat TUI a plan banner).
const planApprovalTool = "exit_plan_mode"

// PlanDecisionAction preserves the three user-owned meanings of the Plan card.
// Revise and exit both deny execution at the approval gate, but they are not the
// same product decision and must remain distinguishable in durable receipts.
type PlanDecisionAction string

const (
	PlanDecisionStartExecution PlanDecisionAction = "start_execution"
	PlanDecisionRevisePlan     PlanDecisionAction = "revise_plan"
	PlanDecisionExitPlan       PlanDecisionAction = "exit_plan"
)

// SandboxEscapeApprovalTool is the internal Tool name used for one-shot approval
// to rerun a shell command without the OS sandbox after the sandbox failed.
const SandboxEscapeApprovalTool = "sandbox_escape"

// ManagedConfigWriteApprovalTool is the internal Tool name used for per-write
// approval when a file tool targets a Reasonix-managed config file outside the
// workspace write roots. It is a fresh human decision: config files control
// providers, sandbox rules, permissions, and MCP servers for future sessions,
// so YOLO/auto approval must never answer it.
const ManagedConfigWriteApprovalTool = "config_write"

// planApprovedMessage is the follow-up turn sent once the user approves a plan —
// the in-context nudge to execute and keep the (already-seeded) task list honest.
const planApprovedMessage = "Plan approved — plan mode is off. Implement the plan now. The ordinary writer fallback is approved for this execution turn; explicit ask/deny rules and forced fresh reviews still apply. Use this workflow: 1) mark the first sub-step in_progress with todo_write (this establishes the task list); 2) execute the sub-step; 3) call complete_step with evidence — the host then marks that sub-step completed and moves the next one to in_progress for you. You may call complete_step for multiple sub-steps in one tool-call round when their work and evidence already exist, but keep calls in Todo order; the host processes them sequentially and rejects skipped or out-of-order sign-offs. You don’t need another todo_write to mark steps completed; each complete_step advances the list."

// runTurn runs one model turn, then applies the plan-approval gate. This is the
// single, frontend-agnostic plan flow: in Plan the model is instructed to
// research and write its plan as a normal answer, while any tool calls still use
// the active Permissions/Sandbox path.
// When the turn ends with a text proposal, the controller asks the user to
// approve (reusing the ApprovalRequest channel both frontends already render);
// on approval it exits plan mode, seeds the task list from the plan, and
// continues straight into execution; on rejection it stays in plan mode so the
// next turn can revise. Plan mode is only ever set interactively, so the headless
// `Run` path (which doesn't call this) never blocks on a prompt.
func (c *Controller) runTurn(ctx context.Context, input string) error {
	return c.runGoalLoopWithRaw(ctx, input, input)
}

// RunTurn executes one foreground turn synchronously through the same lifecycle
// used by interactive frontends: transient memory/background-job
// composition, checkpoints, hooks, and plan approval. It is for transports that
// need a blocking request/response boundary, such as ACP session/prompt.
func (c *Controller) RunTurn(ctx context.Context, input string) error {
	return c.runSynchronousTurn(ctx, nil, func(runCtx context.Context) error {
		return c.runTurn(runCtx, input)
	})
}

func (c *Controller) runTurnWithRaw(ctx context.Context, input, raw string) error {
	return c.runTurnWithRawDisplay(ctx, input, raw, "")
}

func (c *Controller) runGoalLoopWithRaw(ctx context.Context, input, raw string) error {
	return c.runGoalLoopWithRawDisplay(ctx, input, raw, "")
}

// withTurnFormat binds a structured-output format to the turn context
// (empty is a no-op). Extracted from the runGoalLoop closure so tests can
// assert the format actually reaches the agent request path.
func (c *Controller) withTurnFormat(ctx context.Context, format string) context.Context {
	if format == "" {
		return ctx
	}
	return agent.WithResponseFormat(ctx, format)
}

func (c *Controller) runGoalLoopWithRawDisplay(ctx context.Context, input, raw, display string) error {
	// Structured-output format is bound to the submitted turn (passed via
	// submitHTTPWithFormat → submitCommandOrTurn → runGoalLoop closure);
	// no global one-shot slot to race across concurrent requests.
	// Task 107 P0-0 + task 299: the agent's recovery fence exempts auto/yolo
	// sessions and unattended runs (nobody can press the panel). Task 299
	// moved the binding into withRecoveryFenceBindings because a plain
	// foreground turn under autopilot reached the fence unbound and was
	// stranded again. The claim "every entry wraps it" is now exhaustive and
	// mechanically enforced: all 8 newTurnOrchestrator call sites bind
	// (controller entries, subagent-skill/prepared turns, the three
	// turn_images wrappers), each guarded by
	// TestEveryOrchestratorCallSiteBindsRecoveryFence's dynamic package scan —
	// no exclusion list.
	ctx = c.withRecoveryFenceBindings(ctx)
	return newTurnOrchestrator(c).runGoalLoopWithRawDisplay(ctx, input, raw, display)
}

// withRecoveryFenceBindings carries the session's tool-approval mode and the
// autopilot/unattended flag into agent turns so the recovery fence (task 107
// P0-0, task 299) can exempt the runs nobody can answer a panel for. Every
// turn entry wraps its orchestrator call with it; agent reads both from the
// turn context because it must not import control.
func (c *Controller) withRecoveryFenceBindings(ctx context.Context) context.Context {
	ctx = agent.WithToolApprovalMode(ctx, c.ToolApprovalMode())
	if c.autopilot.Load() {
		ctx = agent.WithUnattendedRun(ctx)
	}
	// Task 242: every turn also carries the live fallback target ("" when the
	// experimental switch is off or unconfigured — pre-242 quota behavior).
	// Read per turn so a settings change applies without a restart, same
	// pattern as CascadeApprovalLive.
	ctx = agent.WithModelFallback(ctx, config.FallbackModelLive())
	return ctx
}

func (c *Controller) runEditedGoalLoopWithRawDisplay(ctx context.Context, input, raw, display, original string) error {
	return newTurnOrchestrator(c).runEditedGoalLoopWithRawDisplay(c.withRecoveryFenceBindings(ctx), input, raw, display, original)
}

func (c *Controller) runTurnWithRawDisplay(ctx context.Context, input, raw, display string) error {
	return newTurnOrchestrator(c).runTurnWithRawDisplay(c.withRecoveryFenceBindings(ctx), input, raw, display)
}

func (c *Controller) runSubagentSkillSlash(sk skill.Skill, task, raw, display string) {
	sk = c.skills.prepare(sk)
	c.runGuarded(func(ctx context.Context) error {
		// Task 299: the guarded closure's ctx comes from runGuarded, not from
		// another turn entry, so this subagent-skill turn binds the recovery
		// fence itself or autopilot slips back into the barrier.
		ctx = c.withRecoveryFenceBindings(ctx)
		planMode := c.PlanMode()
		runner := c.skillRunner
		if runner == nil {
			return fmt.Errorf("subagent skill runner is unavailable for /%s", sk.Name)
		}
		return newTurnOrchestrator(c).runSubagentSkillGoalLoop(ctx, sk, task, raw, display, runner, planMode)
	})
}

// stopGoal lives in goal_notice.go (tl1459: a host stop requires a cause and
// emits a goal_stopped notice).

// lastAssistantText returns the content of the most recent assistant message with
// non-empty text — the model's final answer for the turn (its plan, in plan mode).
func lastAssistantText(msgs []provider.Message) string {
	for _, msg := range slices.Backward(msgs) {
		if msg.Role == provider.RoleAssistant && strings.TrimSpace(msg.Content) != "" {
			return msg.Content
		}
	}
	return ""
}

// Submit is the one-call entry for a simple frontend: it takes raw user input
// and does everything — slash-command dispatch, @-reference expansion, plan-mode
// composition — emitting all output as events. The HTTP/SSE server uses this so
// a browser client only POSTs the typed line.
//
// Slash commands route to the matching primitive: /compact, /new, and /clear
// run their session op and emit a Notice; /mcp__server__prompt and custom /commands
// resolve to a turn; an unknown slash emits a Notice. Anything else is a normal
// turn with its @-references resolved first.
func (c *Controller) Submit(input string) {
	c.submit(input, "", "")
}

// SubmitHTTP accepts input from the unauthenticated localhost HTTP frontend. It
// deliberately omits the trusted TUI-only "!cmd" shell shortcut and resolves file
// references only through the controller's workspace root.
func (c *Controller) SubmitHTTP(input string) {
	c.submitHTTP(input, "")
}

// SubmitHTTPFormat is SubmitHTTP with an optional structured-output format
// ("json_object") applied to the turn's completion requests. Empty format
// behaves exactly like SubmitHTTP. A format attached to a slash command,
// or other non-turn input is discarded; @reference turns preserve it because
// the format is bound to every submitted turn rather than a global slot.
func (c *Controller) SubmitHTTPFormat(input, format string) {
	// format 绑定到本次提交的 turn（随请求参数传递），不再写入 Controller
	// 全局一次性槽——评审 #7234 第 2 点：全局槽存在跨请求串用的逻辑竞态
	// （后提交的 JSON 请求先写槽，更早的普通请求先启动消费掉）。
	f := strings.TrimSpace(format)
	if f != "" && isNonTurnHTTPInput(input) {
		f = "" // 非 turn 输入（slash 命令/! 前缀）不携带 format
	}
	// @ 引用 turn（FileRefLine/SlashPathLineRef 等）同样绑定 format——
	// runRefTurnWithFormat 族 wrapper 注入 ctx（review fix7234and7168：
	// format 是每个被接纳 turn 的属性，统一架构）。
	c.submitHTTPWithFormat(input, "", f)
}

// isNonTurnHTTPInput reports inputs that never reach the agent turn loop, so a
// structured-output request attached to them would otherwise leak into the
// next real turn (the format slot is consumed only by runGoalLoopWithRawDisplay).
func isNonTurnHTTPInput(input string) bool {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return true
	}
	// Memory quick-add / remember shortcuts and goal commands bypass turns.
	if _, ok := MemoryQuickAddNote(trimmed); ok {
		return true
	}
	if _, ok := RememberCommandNote(trimmed); ok {
		return true
	}
	// "!" shell commands are rejected by submitHTTP before the turn loop
	// (403 over HTTP); a format attached to them would never be consumed.
	// tl1274: "!!" (quick-command picker trigger, task 593) is admitted as a
	// normal turn, so a format attached to it must be kept.
	if strings.HasPrefix(trimmed, "!") && !strings.HasPrefix(trimmed, "!!") {
		return true
	}
	// Slash commands are management verbs (/compact /new /clear /model ...)
	// or notices, not completion turns.
	if strings.HasPrefix(trimmed, "/") {
		return true
	}
	return false
}

// SubmitDisplay runs input as a turn while remembering the user-facing display
// text for transcript replay when controller-side composition expands input.
func (c *Controller) SubmitDisplay(display, input string) {
	c.submit(input, display, "")
}

// SubmitInvocationDisplay executes composer-selected invocation entities
// independently of slash-command parsing. Plain string submit entry points keep
// their existing behavior for CLI, HTTP, and backward-compatible clients.
func (c *Controller) SubmitInvocationDisplay(display, input string, invocations []InvocationRequest) {
	c.submitInvocations(input, display, invocations)
}

func (c *Controller) submitInvocations(input, display string, requests []InvocationRequest) {
	if len(requests) == 0 {
		c.SubmitDisplay(display, input)
		return
	}
	prepared, err := c.prepareInvocationTurn(input, requests)
	if err != nil {
		c.notice(err.Error())
		return
	}
	c.runGuarded(func(ctx context.Context) error {
		return c.runPreparedInvocationTurn(ctx, prepared, input, input, display, nil)
	})
}

type preparedInvocationTurn struct {
	composed  string
	subagents []skill.Skill
}

func (c *Controller) prepareInvocationTurn(input string, requests []InvocationRequest) (preparedInvocationTurn, error) {
	ordered := append([]InvocationRequest(nil), requests...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Offset < ordered[j].Offset })
	inline := make([]skill.Skill, 0, len(ordered))
	subagents := make([]skill.Skill, 0, len(ordered))
	for _, request := range ordered {
		sk, _, ok := c.resolveSkillInvocation("/" + strings.TrimSpace(request.Name))
		if !ok {
			return preparedInvocationTurn{}, fmt.Errorf("unknown invocation: /%s", strings.TrimSpace(request.Name))
		}
		kind := "skill"
		if sk.RunAs == skill.RunSubagent {
			kind = "subagent"
		}
		if strings.TrimSpace(request.Kind) != "" && request.Kind != kind {
			return preparedInvocationTurn{}, fmt.Errorf("invocation /%s is %s, not %s", sk.SlashName(), kind, request.Kind)
		}
		if sk.RunAs == skill.RunSubagent {
			subagents = append(subagents, sk)
		} else {
			inline = append(inline, sk)
		}
	}

	parts := make([]string, 0, len(inline)+1)
	for _, sk := range inline {
		// Task 402 (upstream #11145/#11149): composer chips are a mid-message
		// skill invocation channel that already preserves the surrounding text
		// as the user's input. Render through the same pinned form as the
		// run_skill tool and the typed "/name args" path (task 395) so all
		// three entry points produce byte-identical products.
		parts = append(parts, c.skills.renderPinned(sk, ""))
	}
	if strings.TrimSpace(input) != "" {
		parts = append(parts, input)
	}
	composed := strings.Join(parts, "\n\n")
	if strings.TrimSpace(input) == "" {
		if len(subagents) > 0 {
			return preparedInvocationTurn{}, fmt.Errorf("subagent invocation requires a task")
		}
	}
	return preparedInvocationTurn{composed: composed, subagents: subagents}, nil
}

func (c *Controller) runPreparedInvocationTurn(
	ctx context.Context,
	prepared preparedInvocationTurn,
	input, raw, display string,
	frozenImages []string,
) error {
	// Task 299: both branches below run a turn — the frozen-image goal loop and
	// the subagent-skill loop — and neither ctx passed through another entry,
	// so the recovery fence binds here (idempotent if a caller already did).
	ctx = c.withRecoveryFenceBindings(ctx)
	if len(prepared.subagents) == 0 {
		return c.runGoalLoopWithFrozenImagesRawDisplay(ctx, prepared.composed, raw, display, frozenImages)
	}
	runner := c.skillRunner
	if runner == nil {
		return fmt.Errorf("subagent skill runner is unavailable")
	}
	return newTurnOrchestrator(c).runSubagentSkillTurnsGoalLoop(
		ctx,
		prepared.subagents,
		prepared.composed,
		input,
		display,
		runner,
		c.PlanMode(),
	)
}

// SubmitEditedDisplay is SubmitDisplay for an inline-edited prompt. The model
// sees input; the saved user message also keeps the pre-edit prompt as local UI
// metadata so the edit survives session rewrites.
func (c *Controller) SubmitEditedDisplay(display, input, original string) {
	c.submit(input, display, original)
}

// SubmitUserTurn starts a normal model turn without interpreting shell or slash
// commands. It still resolves references, so callers can submit trusted
// user-authored prompt text without expanding the command surface.
func (c *Controller) SubmitUserTurn(input, display string) {
	// tl1472 disarm 全集①: programmatic user turns are user messages too.
	c.disarmGoalForIncomingMessage("user_turn")
	c.runRefTurn(input, display)
}

func (c *Controller) submit(input, display, editedOriginal string) {
	trimmed := strings.TrimSpace(input)
	if note, ok := MemoryQuickAddNote(trimmed); ok {
		c.rememberProjectNote(note)
		return
	}
	if note, ok := RememberCommandNote(trimmed); ok {
		c.rememberProjectNote(note)
		return
	}
	if c.applyGoalCommand(trimmed, display) {
		return
	}
	// tl1472 disarm 全集①: a real user message withdraws the goal's
	// auto-continue permit before the turn runs (用户接管 ⇒ 旧目标不再自动续).
	// /goal commands return above — explicit goal control keeps its semantics.
	c.disarmGoalForIncomingMessage("composer")
	// tl1274: "!!" at the head is the desktop quick-command picker trigger
	// (task 593), not a shell command. When the picker did not consume the
	// token (no match, picker disabled, or the raw line sent as-is), the text
	// must reach the model as a normal turn — the shell branch below strips a
	// single "!" and used to execute the remainder as a shell command
	// (!!ls → RunShell("!ls")).
	if strings.HasPrefix(trimmed, "!") && !strings.HasPrefix(trimmed, "!!") {
		c.RunShell(trimmed[1:])
		return
	}
	c.submitCommandOrTurn(trimmed, input, display, false, editedOriginal, "")
}

func (c *Controller) submitHTTP(input, display string) {
	c.submitHTTPWithFormat(input, display, "")
}

func (c *Controller) submitHTTPWithFormat(input, display, format string) {
	trimmed := strings.TrimSpace(input)
	if note, ok := MemoryQuickAddNote(trimmed); ok {
		c.rememberProjectNote(note)
		return
	}
	if note, ok := RememberCommandNote(trimmed); ok {
		c.rememberProjectNote(note)
		return
	}
	if c.applyGoalCommand(trimmed, display) {
		return
	}
	// tl1472 disarm 全集①: same as the local composer path — remote/HTTP
	// submissions are user messages too (群聊/远程入口含在内).
	c.disarmGoalForIncomingMessage("remote_composer")
	// tl1274: "!!" is the quick-command picker trigger (task 593), not shell —
	// it goes through as a normal turn, matching the Submit path.
	if strings.HasPrefix(trimmed, "!") && !strings.HasPrefix(trimmed, "!!") {
		c.notice("shell commands are unavailable from this frontend")
		return
	}
	c.submitCommandOrTurn(trimmed, input, display, true, "", format)
}

func (c *Controller) submitCommandOrTurnReady(trimmed, input, display string, scopedRefsOnly bool, editedOriginal, format string) {
	runRefTurn := func(input, display string) {
		c.runRefTurnWithFormat(input, display, format)
	}
	runRefTurnWithRefs := func(input, refLine, display string) {
		c.runRefTurnWithRefsFormat(input, refLine, display, format)
	}
	runGoalLoop := func(ctx context.Context, input, raw, display string) error {
		return c.runGoalLoopWithRawDisplay(c.withTurnFormat(ctx, format), input, raw, display)
	}
	if scopedRefsOnly {
		runRefTurn = func(input, display string) {
			c.runScopedRefTurnWithFormat(input, display, format)
		}
		runRefTurnWithRefs = func(input, refLine, display string) {
			c.runScopedRefTurnWithRefsFormat(input, refLine, display, format)
		}
	}
	if strings.TrimSpace(editedOriginal) != "" {
		runRefTurn = func(input, display string) {
			c.runEditedRefTurnWithFormat(input, display, editedOriginal, format)
		}
		runRefTurnWithRefs = func(input, refLine, display string) {
			c.runEditedRefTurnWithRefsFormat(input, refLine, display, editedOriginal, format)
		}
		runGoalLoop = func(ctx context.Context, input, raw, display string) error {
			return c.runEditedGoalLoopWithRawDisplay(ctx, input, raw, display, editedOriginal)
		}
	}
	if id, guidance, ok := ParseProtocolRecoveryCommand(trimmed); ok {
		c.SubmitProtocolRecovery(id, guidance)
		return
	}
	if c.submitFinalReadinessCommand(trimmed, display) {
		return
	}
	switch {
	case trimmed == "/compact" || strings.HasPrefix(trimmed, "/compact "):
		focus := strings.TrimSpace(strings.TrimPrefix(trimmed, "/compact"))
		go func() {
			// tl1723: the post-compact SnapshotRewrite moved into
			// CompactForTrigger itself — this surface no longer carries its
			// own persistence tail.
			if err := c.CompactForTrigger(context.Background(), focus, agent.CompactionTriggerSlash); err != nil {
				c.notice("compaction failed: " + err.Error())
			} else {
				c.notice("compacted")
			}
		}()
	case trimmed == "/context":
		c.noticeDetail(c.ContextReport())
	case trimmed == "/new":
		c.runSessionVerb(c.NewSession, "new session", "new session failed: ")
	case trimmed == "/clear":
		c.runSessionVerb(c.ClearSession, "context cleared", "clear context failed: ")
	case strings.HasPrefix(trimmed, "/mcp__"):
		// 任务581: user-authored input parks behind a running turn instead of
		// being dropped (see the runRefTurnWithFormat note above). tl1357b: the
		// parked window keeps the user's line as a durable replay row; replay
		// fidelity note — the row carries the raw line (the resolved prompt is
		// only known inside the body), so a crash-replay runs it as a turn.
		c.runGuardedOrParkReplay(func(ctx context.Context) error {
			sent, found, err := c.MCPPrompt(ctx, trimmed)
			if err != nil {
				return err
			}
			if !found {
				c.notice("unknown command: " + trimmed)
				return nil
			}
			return runGoalLoop(ctx, sent, sent, display)
		}, newTurnParkReplay(trimmed, display, "mcp_prompt"))
	case SlashCodeCommentLine(trimmed):
		// Slash-prefixed code comments are prompt text, not slash commands.
		runRefTurn(input, display)
	case strings.HasPrefix(trimmed, "/"):
		if ref, ok := FileRefLine(trimmed); ok {
			runRefTurn(ref, display)
			return
		}
		if ref, ok := SlashPathLineRef(trimmed, c.workspaceRoot); ok {
			runRefTurnWithRefs(input, ref, display)
			return
		}
		if SlashPathLikeLine(trimmed) {
			runRefTurn(input, display)
			return
		}
		// Management verbs (/model /memory /skills /hooks /mcp) emit a Notice, so
		// Submit-based frontends (desktop, HTTP) get them with no extra wiring.
		// The chat TUI handles these itself with richer output.
		fields := strings.Fields(trimmed)
		switch fields[0] {
		case "/tree":
			c.notice(c.BranchTreeText())
			return
		case "/branch":
			args := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
			if turn, name, fromTurn, err := ParseBranchTarget(args); err != nil {
				c.notice(err.Error())
			} else if fromTurn {
				if _, err := c.ForkNamed(turn-1, name); err != nil {
					c.notice(err.Error())
				}
			} else {
				if _, err := c.Branch(name); err != nil {
					c.notice(err.Error())
				}
			}
			return
		case "/switch":
			ref := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
			if _, err := c.SwitchBranch(ref); err != nil {
				c.notice(err.Error())
			}
			return
		case "/rewind":
			args := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
			turn, scope, err := parseRewind(args, c.Checkpoints())
			if err != nil {
				c.notice("usage: /rewind [turn] [code|conversation|both]")
				return
			}
			if err := c.Rewind(turn, scope); err != nil {
				c.notice(err.Error())
			}
			return
		case "/plan-exec":
			c.applyPlanExec(trimmed, display)
			return
		case "/prometheus":
			c.applyPrometheus(trimmed, display)
			return
		}
		if c.managementNotice(trimmed) {
			return
		}
		if IsBuiltinDocsSlash(fields[0], c.Commands(), c.SlashSkills()) {
			query := strings.TrimSpace(strings.TrimPrefix(trimmed, fields[0]))
			if query == "" {
				text, err := DocsCommandOverviewFor(fields[0])
				if err != nil {
					c.notice("docs: " + err.Error())
				} else {
					c.notice(text)
				}
				return
			}
			c.runGuardedOrParkReplay(func(ctx context.Context) error {
				sent, err := docsCommandPrompt(ctx, query)
				if err != nil {
					return fmt.Errorf("docs: %w", err)
				}
				return runGoalLoop(ctx, sent, sent, display)
			}, newTurnParkReplay(trimmed, display, "docs_slash"))
			return
		}
		// A custom command wins over a skill of the same name; both resolve to a
		// turn. Built-ins and their explicit Reasonix namespace are handled above.
		if sent, ok := c.CustomCommand(trimmed); ok {
			// tl1357b: `sent` (the resolved command body) is known at admission
			// time — the replay row carries it, so a crash-replay runs the same
			// product the parked body would have.
			c.runGuardedOrParkReplay(func(ctx context.Context) error {
				return runGoalLoop(ctx, sent, sent, display)
			}, newTurnParkReplay(sent, display, "custom_command"))
			return
		}
		if sk, task, ok := c.resolveSkillInvocation(trimmed); ok {
			if sk.RunAs == skill.RunSubagent {
				if strings.TrimSpace(task) == "" {
					c.notice("usage: /" + sk.Name + " <task>")
					return
				}
				c.runSubagentSkillSlash(sk, task, trimmed, display)
				return
			}
			// Task 395 (upstream #11004/#11012): the pinned form matches the
			// run_skill tool product, and raw stays the user's typed "/name
			// args" line — require routing, memory recall, and the transcript's
			// raw content must not consume the rendered skill body.
			sent := c.skills.renderPinned(sk, task)
			// tl1357b: replay row carries the rendered skill body (submit) with
			// the user's raw line kept as raw — same triple the body would run.
			c.runGuardedOrParkReplay(func(ctx context.Context) error {
				return runGoalLoop(ctx, sent, trimmed, display)
			}, newTurnParkReplay(sent, display, "skill_slash"))
			return
		}
		// Unknown slash input is prose more often than a typo ("/etc/hosts
		// looks wrong", pasted paths, half-remembered commands) — send it as a
		// regular message instead of dead-ending the submission, with a notice
		// so real typos are still visible (#5756).
		c.notice("unknown command: " + trimmed + " — sent as a regular message")
		runRefTurn(input, display)
	default:
		runRefTurn(input, display)
	}
}

func (c *Controller) rememberProjectNote(note string) {
	if note == "" {
		c.notice("nothing to remember")
		return
	}
	if path, err := c.QuickAdd(memory.ScopeProject, note); err != nil {
		c.notice("memory: " + err.Error())
	} else {
		c.notice("remembered → " + path)
	}
}

func (c *Controller) applyGoalCommand(input, display string) bool {
	cmd, ok := ParseGoalCommand(input)
	if !ok {
		return false
	}
	if cmd.DeprecatedBudgetFlag {
		c.notice(GoalBudgetFlagDeprecatedNotice)
	}
	switch cmd.Action {
	case GoalCommandSet:
		c.SetPlanMode(false)
		c.SetGoalWithResearchMode(cmd.Text, cmd.ResearchMode)
		c.GoalStrict(cmd.Strict)
		c.startGoalCommandTurn(cmd, display)
	case GoalCommandClear:
		c.ClearGoal()
		c.notice(i18n.M.GoalCleared)
	case GoalCommandPause:
		if !c.PauseGoal() {
			c.notice(i18n.M.GoalNotRunning)
		}
	case GoalCommandResume:
		if !c.ResumeGoal() {
			c.notice(i18n.M.GoalNotPaused)
		}
	default:
		goal := c.Goal()
		if strings.TrimSpace(goal) == "" {
			c.notice(i18n.M.GoalEmpty)
			break
		}
		rt := c.GoalRuntime()
		c.notice(fmt.Sprintf(i18n.M.GoalCurrentFmt, goal))
		c.notice(fmt.Sprintf(i18n.M.GoalRuntimeFmt,
			rt.TurnsUsed, rt.RequestsUsed, rt.TokensUsed,
			GoalWorkDurationText(rt.WorkDurationMs)))
		if rt.LastReason != "" {
			c.noticeDetail(i18n.M.GoalRuntimeLastReason, rt.LastReason)
		}
		if rt.StopCause != "" {
			c.notice(fmt.Sprintf(i18n.M.GoalPausedFmt, rt.StopCause))
		}
	}
	return true
}

// applyPlanExec reads the current canonical todo list and starts a goal that
// analyzes and dispatches independent steps concurrently via parallel_tasks.
// Supports --strict flag: /plan-exec --strict enables strict goal mode.
func (c *Controller) applyPlanExec(input, display string) {
	todos := c.executor.CanonicalTodoState()
	if len(todos) == 0 {
		c.notice("no active plan with todos to execute")
		return
	}

	// Parse --strict flag.
	strict := slices.Contains(strings.Fields(input), "--strict")

	// Count completion status.
	total := len(todos)
	done := 0
	for _, t := range todos {
		if t.Status == "completed" {
			done++
		}
	}

	var b strings.Builder
	b.WriteString("You are the execution conductor. Route each step to the right sub-agent by module.\n\n")

	// Detect project structure for module-aware routing.
	modules := c.detectProjectModules()
	if len(modules) > 0 {
		b.WriteString("## Project modules detected\n\n")
		for _, m := range modules {
			fmt.Fprintf(&b, "- %s/", m)
		}
		b.WriteString("\n\nRoute steps to the module they belong to. Steps in different modules can run in parallel.\n\n")
	}

	b.WriteString("## Plan steps\n\n")
	for _, t := range todos {
		status := t.Status
		if status == "" {
			status = "pending"
		}
		mark := " "
		if status == "completed" {
			mark = "x"
		}
		fmt.Fprintf(&b, "- [%s] %s (%s)\n", mark, t.Content, status)
	}
	b.WriteString("\n## Routing rules\n")
	b.WriteString("1. Group steps by MODULE \u2014 same module = serial, different modules = parallel batches\n")
	b.WriteString("2. Research/exploration across modules = use parallel_tasks\n")
	b.WriteString("3. Dispatch each batch via parallel_tasks \u2014 each sub-agent gets one module\u2019s context\n")
	b.WriteString("4. Verify each batch before the next\n")
	b.WriteString("5. Failures: fix before moving on\n")
	b.WriteString("\nGoal: each sub-agent focuses on one module and does not carry irrelevant context.\n")
	if done > 0 {
		fmt.Fprintf(&b, "\nNote: %d/%d steps are already completed. Focus on the remaining %d steps.\n", done, total, total-done)
	}
	prompt := b.String()

	// Show module preview.
	if len(modules) > 0 {
		c.notice(fmt.Sprintf("plan-exec: detected %d modules — %s", len(modules), strings.Join(modules, ", ")))
	}

	c.SetPlanMode(false)
	c.SetGoal("execute plan: " + ShortGoalForNotice(todos[0].Content))
	c.GoalStrict(strict)
	c.notice(fmt.Sprintf("plan-exec: dispatching %d plan steps (strict=%v)", total, strict))
	if c.runner != nil {
		c.runGuarded(func(ctx context.Context) error {
			return c.runGoalLoopWithRawDisplay(ctx, prompt, prompt, display)
		})
	}
}

// prometheusPrompt is the strategic planner system prompt.
const prometheusPrompt = "You are Prometheus, a strategic planner. Interview the user one question at a time. Cover: scope, modules, files, constraints, tests. When ready, output a numbered plan with each step tagged by module. End by calling update_goal with status complete. Do not implement.\n\nFor independent research directions, use parallel_tasks before planning."

// applyPrometheus starts an interactive planning interview, inspired by OMO's
// Prometheus agent. It enters goal mode with a structured interview prompt.
func (c *Controller) applyPrometheus(input, display string) {
	args := strings.TrimSpace(strings.TrimPrefix(input, "/prometheus"))
	if args == "" || args == "--strict" {
		c.notice("usage: /prometheus <your task description>")
		return
	}
	strict := false
	if strings.HasPrefix(args, "--strict ") {
		strict = true
		args = strings.TrimPrefix(args, "--strict ")
	}
	prompt := prometheusPrompt + "\n\n## User request\n\n" + args + "\n\nBegin the interview by asking your first clarifying question."
	c.SetPlanMode(false)
	c.SetGoal("plan: " + ShortGoalForNotice(args))
	c.GoalStrict(strict)
	c.notice("prometheus: starting planning interview")
	if c.runner != nil {
		c.runGuarded(func(ctx context.Context) error {
			return c.runGoalLoopWithRawDisplay(ctx, prompt, prompt, display)
		})
	}
}

// shellTimeout is the maximum time a user-invoked "!command" may run. Matches
// the bash tool's timeout so behaviour is consistent across invocation paths.
const shellTimeout = 120 * time.Second

// shellWaitDelay bounds how long cmd.Run() waits after context cancellation for
// the child's pipes to drain, matching the bash tool's WaitDelay.
const shellWaitDelay = 5 * time.Second

func shellCommandPreview(command string) string {
	command = strings.TrimSpace(strings.ReplaceAll(command, "\n", " "))
	const max = 48
	r := []rune(command)
	if len(r) > max {
		return string(r[:max]) + "…"
	}
	return command
}

// RunShell executes a shell command directly (bypassing the model) and streams
// the output as ToolDispatch/ToolProgress/ToolResult events. It uses the same
// bash-tool infrastructure (shell resolution, timeout) and shares the runGuarded
// lock with model turns — only one can run at a time. User-invoked "!" commands
// run without the OS sandbox (the user typed the command explicitly).
func (c *Controller) RunShell(command string) {
	command = strings.TrimSpace(command)
	if command == "" {
		c.notice(i18n.M.ShellExecEmpty)
		return
	}
	c.runGuarded(func(ctx context.Context) error {
		sh := c.shell
		if sh.Path == "" {
			sh = sandbox.ResolveShell("", "", nil)
		}
		argv, _ := sandbox.Command(sandbox.Spec{}, sh, command) // false = unsandboxed (user invoked)

		preview := []rune(command)
		if len(preview) > 32 {
			preview = preview[:32]
		}
		id := "shell-" + string(preview)
		diagnosticPreview := shellCommandPreview(command)
		desc := shellrun.DescriptorFromShell(sh)

		if err := event.EmitChecked(c.sink, event.Event{
			Kind: event.ToolDispatch,
			Tool: event.Tool{
				ID:   id,
				Name: "bash",
				Args: fmt.Sprintf(`{"command":%q}`, command),
				Execution: &event.ShellExecution{
					Kind: desc.Kind, Shell: desc.Shell, ShellVersion: desc.ShellVersion,
					Platform: desc.Platform, SupportsAndAnd: desc.SupportsAndAnd,
					State: tool.ShellStateRunning,
				},
			},
		}); err != nil {
			return fmt.Errorf("persist shell dispatch: %w", err)
		}

		start := time.Now()
		res := shellrun.RunForeground(ctx, shellrun.Request{
			Argv:           argv,
			Dir:            c.workspaceRoot,
			Timeout:        shellTimeout,
			WaitDelay:      shellWaitDelay,
			CommandPreview: diagnosticPreview,
			ShellKind:      sh.Kind.String(),
			ShellPath:      sh.Path,
			Source:         "user_shell",
			Track:          true,
			Progress: func(chunk string) {
				c.sink.Emit(event.Event{
					Kind: event.ToolProgress,
					Tool: event.Tool{ID: id, Output: chunk},
				})
			},
		})
		durationMs := time.Since(start).Milliseconds()
		ex := &event.ShellExecution{
			Kind: desc.Kind, Shell: desc.Shell, ShellVersion: desc.ShellVersion,
			Platform: desc.Platform, SupportsAndAnd: desc.SupportsAndAnd,
			State: res.State, FailurePhase: res.FailurePhase,
			OutputTail: res.OutputTail, DurationMs: durationMs,
			MutationRisk: tool.ShellMutationNone,
			Verification: tool.ShellVerificationNotVerification,
		}
		if res.ExitCode != nil {
			code := *res.ExitCode
			ex.ExitCode = &code
		}
		switch res.State {
		case tool.ShellStateCompleted:
			ex.MutationRisk = tool.ShellMutationNone
		case tool.ShellStateNotRun:
			ex.MutationRisk = tool.ShellMutationNotStarted
		case tool.ShellStateFailed:
			if res.FailurePhase == tool.ShellPhaseLaunch {
				ex.MutationRisk = tool.ShellMutationNotStarted
			} else {
				ex.MutationRisk = tool.ShellMutationMayBePartial
			}
		case tool.ShellStateTimedOut, tool.ShellStateCancelled:
			ex.MutationRisk = tool.ShellMutationMayBePartial
		}

		errText := ""
		switch res.State {
		case tool.ShellStateCancelled:
			errText = i18n.M.TurnCancelled
		case tool.ShellStateTimedOut:
			errText = fmt.Sprintf(i18n.M.ShellExecTimeoutFmt, shellTimeout)
		case tool.ShellStateFailed, tool.ShellStateNotRun:
			if res.Err != nil {
				errText = fmt.Sprintf(i18n.M.ShellExecFailedFmt, res.Err)
			}
		}
		c.sink.Emit(event.Event{
			Kind: event.ToolResult,
			Tool: event.Tool{
				ID: id, Name: "bash", Output: res.Combined, Err: errText,
				DurationMs: durationMs, Execution: ex,
			},
		})
		return nil
	})
}

// runRefTurn resolves a line's @references into a context block and starts a
// turn with it prepended (or the raw line when nothing resolved).
func (c *Controller) runRefTurn(input, display string) {
	c.runRefTurnWithRefs(input, input, display)
}

// runRefTurnWithFormat runs a reference turn with a structured-output
// format bound to its context (symmetric with runGoalLoop's withTurnFormat
// injection — format is a property of every accepted turn, not just the
// plain-goal path; review #7234 binds format to the accepted turn).
// 任务581: every function below admits user-authored text. The running/finishing
// gate parks instead of dropping (runGuardedOrPark): a submission that arrives
// while another turn runs or finishes is queued FIFO and starts the moment the
// gate reopens, so the user's words always reach the transcript. The old
// deliberately-silent drop (runGuarded) silently evaporated the submission at
// exactly the boundary the 580 diagnosis could not see (受理 but never appended).

func (c *Controller) runRefTurnWithFormat(input, display, format string) {
	c.runGuardedOrParkReplay(func(ctx context.Context) error {
		return c.runRefTurnWithResolverSync(c.withTurnFormat(ctx, format), input, input, display, "", c.ResolveRefs)
	}, newTurnParkReplay(input, display, "ref_turn"))
}

func (c *Controller) runScopedRefTurnWithFormat(input, display, format string) {
	c.runGuardedOrParkReplay(func(ctx context.Context) error {
		return c.runRefTurnWithResolverSync(c.withTurnFormat(ctx, format), input, input, display, "", c.ResolveScopedRefs)
	}, newTurnParkReplay(input, display, "scoped_ref_turn"))
}

func (c *Controller) runRefTurnWithRefsFormat(input, refLine, display, format string) {
	c.runGuardedOrParkReplay(func(ctx context.Context) error {
		return c.runRefTurnWithResolverSync(c.withTurnFormat(ctx, format), input, refLine, display, "", c.ResolveRefs)
	}, newTurnParkReplay(input, display, "ref_turn"))
}

func (c *Controller) runScopedRefTurnWithRefsFormat(input, refLine, display, format string) {
	c.runGuardedOrParkReplay(func(ctx context.Context) error {
		return c.runRefTurnWithResolverSync(c.withTurnFormat(ctx, format), input, refLine, display, "", c.ResolveScopedRefs)
	}, newTurnParkReplay(input, display, "scoped_ref_turn"))
}

func (c *Controller) runEditedRefTurnWithFormat(input, display, original, format string) {
	c.runGuardedOrParkReplay(func(ctx context.Context) error {
		return c.runRefTurnWithResolverSync(c.withTurnFormat(ctx, format), input, input, display, original, c.ResolveRefs)
	}, newTurnParkReplay(input, display, "edited_ref_turn"))
}

func (c *Controller) runEditedRefTurnWithRefsFormat(input, refLine, display, original, format string) {
	c.runGuardedOrParkReplay(func(ctx context.Context) error {
		return c.runRefTurnWithResolverSync(c.withTurnFormat(ctx, format), input, refLine, display, original, c.ResolveRefs)
	}, newTurnParkReplay(input, display, "edited_ref_turn"))
}

// runRefTurnWithRefs resolves references from refLine while preserving input as
// the user's actual prompt text. This lets compiler diagnostics such as
// "/path/File.kt:12: error" attach @/path/File.kt without rewriting the error.
func (c *Controller) runRefTurnWithRefs(input, refLine, display string) {
	c.runRefTurnWithResolver(input, refLine, display, c.ResolveRefs)
}

func (c *Controller) runRefTurnWithResolver(input, refLine, display string, resolve func(context.Context, string) (string, []string)) {
	c.runGuarded(func(ctx context.Context) error {
		return c.runRefTurnWithResolverSync(ctx, input, refLine, display, "", resolve)
	})
}

func (c *Controller) runRefTurnWithResolverSync(ctx context.Context, input, refLine, display, original string, resolve func(context.Context, string) (string, []string)) error {
	// tl2214 (supersedes the tl2208 hint-only seam): resolver per-ref errors and
	// the coded unresolved-path notices go out as ONE warn-level turn-err
	// stream — warn level keeps them outside the desktop work-process fold,
	// so a bad path is a visible turn error instead of a folded-away info row.
	block, notices := c.refTurnEvents(ctx, resolve, refLine)
	for _, n := range notices {
		c.sink.Emit(n)
	}
	sent := input
	if block != "" {
		sent = "Referenced context:\n\n" + block + "\n\n" + input
	}
	if strings.TrimSpace(original) != "" {
		return c.runEditedGoalLoopWithImageRefsRawDisplay(ctx, sent, input, refLine, display, original)
	}
	return c.runGoalLoopWithImageRefsRawDisplay(ctx, sent, input, refLine, display)
}

// notice emits an informational Notice event.
func (c *Controller) notice(text string) {
	c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: text})
}

// Notice (task 274 ②) is the exported port surface over notice: the
// cross-session stop hook writes the remote-stop trace on the target's own
// transcript before cancelling, so who ended the turn is part of history.
func (c *Controller) Notice(text string) {
	c.notice(text)
}

func (c *Controller) noticeDetail(text, detail string) {
	c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: text, Detail: detail})
}

// Run executes a turn synchronously, returning the agent's error. Used by the
// headless `reasonix run` path, where the Sink renders to stdout and the caller
// just needs the exit status — no TurnDone event, no cancel bookkeeping.
func (c *Controller) runReady(ctx context.Context, input string) (err error) {
	ctx = extension.ContextWithRuntimeOwner(ctx, c.RuntimeOwner())
	if c.RuntimePhase() == RuntimePhaseDraining {
		c.emitDrainingNotice()
		return ErrRuntimeDraining
	}
	defer event.RecordTurnCompletion(c.sink)
	c.maybeSessionStart(ctx)
	parentSession := c.parentSessionID()
	ctx = agent.WithParentSession(ctx, parentSession)
	ctx = jobs.WithSession(ctx, parentSession)
	rawInput := input
	ctx = c.withTurnImages(ctx, rawInput)
	ctx = agent.WithRawUserInput(ctx, rawInput)
	input = c.Compose(input)
	// input.receive: same interception seam as the orchestrated turn — the
	// composed headless input crosses the extension chain before it enters
	// the session.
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
	c.beginCheckpoint(ctx, rawInput)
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
	ctx = c.withTurnContext(ctx, true)
	ctx = c.withPlannerTurnMetadata(ctx, rawInput, false, startMessages)
	modelInput := c.withCapabilityRoute(ctx, input, rawInput)
	modelInput, ctx, err = c.prepareVisionTurn(ctx, modelInput, agent.SubagentImageCandidates(ctx))
	if err != nil {
		return err
	}
	err = c.runModelTurn(ctx, modelInput)
	return err
}

// RunSubagentProfile executes one named runAs=subagent skill synchronously and
// returns only its final answer. It is the headless CLI counterpart to explicit
// slash invocation: the child keeps an isolated session, while the caller owns
// stdout rendering and exit status. readOnly selects the preview-safe runner
// used by `reasonix subagent try`.
func (c *Controller) RunSubagentProfile(ctx context.Context, name, task string, readOnly bool) (string, error) {
	name = strings.TrimSpace(name)
	task = strings.TrimSpace(task)
	if name == "" {
		return "", fmt.Errorf("subagent name is required")
	}
	if task == "" {
		return "", fmt.Errorf("subagent task is required")
	}
	sk, ok := c.skills.bySlashName(name)
	if !ok {
		return "", fmt.Errorf("unknown or disabled subagent profile %q", name)
	}
	if sk.RunAs != skill.RunSubagent {
		return "", fmt.Errorf("skill %q is not runAs=subagent", name)
	}
	sk = c.skills.prepare(sk)
	runner := c.skillRunner
	if readOnly {
		runner = c.readOnlySkillRunner
	}
	if runner == nil {
		return "", fmt.Errorf("subagent skill runner is unavailable for %q", name)
	}

	c.maybeSessionStart(ctx)
	parentSession := c.parentSessionID()
	ctx = agent.WithParentSession(ctx, parentSession)
	ctx = jobs.WithSession(ctx, parentSession)
	ctx = c.withTurnImages(ctx, task)
	ctx = agent.WithResponseLanguagePreference(ctx, c.responseLanguage)
	ctx = agent.WithReasoningLanguagePreference(ctx, c.reasoningLanguage)
	ctx = agent.WithSubagentDepth(ctx, 0)
	answer, err := runner(ctx, sk, task, skill.SubagentRunOptions{HostInitiated: true})
	if err != nil {
		return "", err
	}
	return tool.GuardSubagentHostDecisionText(answer), nil
}

// beginRotation claims the session-rotation gate. It fails if a turn is running
// or another rotation is already in progress, so the caller holds exclusive
// rights to swap the executor session from the check here through endRotation.
// This closes the TOCTOU window that a bare `if c.running` check left open:
// between that check and the actual SetSession, a turn could start and then be
// yanked out from under the run loop.
func (c *Controller) beginRotation() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.running || c.finishing {
		return errTurnRunningRotation
	}
	if c.rotating {
		return errRotationInProgress
	}
	c.rotating = true
	return nil
}

// CancelRequested reports whether Cancel has been requested for the active turn.
func (c *Controller) CancelRequested() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.canceling
}

// PendingPrompt reports whether the current turn is blocked waiting for a user
// approval, plan approval, memory approval, or ask-tool answer.
func (c *Controller) PendingPrompt() bool {
	return c.approval.hasPending()
}

// RuntimeStatus reports the active work owned by the foreground controller.
func (c *Controller) RuntimeStatus() RuntimeStatus {
	c.mu.Lock()
	running := c.running
	active := running || c.finishing
	finishing := c.finishing
	finishingSince := c.finishingSince
	canceling := c.canceling
	cancelingSince := c.cancelingSince
	stopLevel := c.stopLevel
	stopDeadline := c.stopDeadline
	c.mu.Unlock()
	pending := c.approval.hasPending()
	backgroundJobs := len(c.Jobs())
	turnID, status, turnEventSeq, replayAfterSeq := c.turnEventRuntimeStatus()
	var stopDeadlineUnix int64
	if !stopDeadline.IsZero() {
		stopDeadlineUnix = stopDeadline.Unix()
	}
	var finishingSinceUnix int64
	if !finishingSince.IsZero() {
		finishingSinceUnix = finishingSince.Unix()
	}
	return RuntimeStatus{
		Running: active,
		// 任务796 observability: Running merges running||finishing, so a wedged
		// TurnDone fan-out (finishing-only leak) is invisible to every idle
		// observer. Finishing/FinishingSinceUnix let the desktop bridge sweep
		// log (and any future watchdog) tell "a turn is really running" from
		// "the fan-out window never closed" and act on the difference.
		Finishing:                finishing,
		FinishingSinceUnix:       finishingSinceUnix,
		PendingPrompt:            pending,
		BackgroundJobs:           backgroundJobs,
		CancelRequested:          canceling,
		CancelRequestedSinceUnix: cancelRequestedSince(canceling, cancelingSince),
		Cancellable:              running || pending || canceling,
		TurnID:                   turnID,
		Status:                   status,
		TurnEventSeq:             turnEventSeq,
		ReplayAfterSeq:           replayAfterSeq,
		StopLevel:                stopLevel,
		StopDeadlineUnix:         stopDeadlineUnix,
	}
}

// cancelRequestedSince mirrors the canceling anchor for RuntimeStatus: unix
// seconds while the flag stands, 0 otherwise (tl2094).
func cancelRequestedSince(canceling bool, since time.Time) int64 {
	if !canceling || since.IsZero() {
		return 0
	}
	return since.Unix()
}

// Turn returns the current turn number (0 before the first submit).
func (c *Controller) Turn() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.turn
}

func (c *Controller) recordDecisionReceipt(pending pendingApproval, outcome string) {
	if c == nil || c.executor == nil || pending.reply == nil {
		return
	}
	kind := pending.kind
	if kind == "" {
		kind = "tool"
		if pending.tool == planApprovalTool {
			kind = "plan"
		}
	}
	receipt := &provider.DecisionReceipt{
		ID:      pending.id,
		Kind:    kind,
		Tool:    strings.TrimSpace(pending.tool),
		Subject: clipUTF8(strings.TrimSpace(pending.subject), 240),
		Outcome: strings.TrimSpace(outcome),
	}
	// Keep the receipt bounded and provider-excluded even when an older caller
	// omits optional approval metadata.
	c.executor.Session().AddDecisionReceipt(receipt)
	c.sink.Emit(event.Event{
		Kind:            event.Notice,
		Code:            event.NoticeCodeDecisionReceipt,
		Level:           event.LevelInfo,
		Text:            "Decision recorded: " + receipt.Outcome,
		DecisionReceipt: receipt,
	})
}

// EnableInteractiveApproval swaps the executor's gate for one that routes
// approval decisions to the frontend via ApprovalRequest events, and wires the
// controller in as the executor's Asker so the `ask` tool can question the user.
// Interactive frontends (chat, desktop) call this; the headless run keeps the
// silent gate and a nil asker from setup.
func (c *Controller) EnableInteractiveApproval() {
	trustGate := planModeReadOnlyTrustApprover{c}
	escapeApprover := sandboxEscapeApprover{c}
	configApprover := managedConfigWriteApprover{c}
	c.writeAccess.interactive = true
	if c.executor != nil {
		c.executor.SetGate(c.newInteractiveGate())
		c.executor.SetPlanModeReadOnlyTrustGate(trustGate)
		c.executor.SetSandboxEscapeApprover(escapeApprover)
		c.executor.SetConfigWriteApprover(configApprover)
		c.executor.SetWriteAccessGate(c)
		c.executor.SetWriteRoots(c.writeAccess.roots)
		c.executor.SetAsker(c)
		c.executor.SetInteractionBroker(c)
	}
	if setter, ok := c.runner.(interface {
		SetPlanModeReadOnlyTrustGate(agent.PlanModeReadOnlyTrustGate)
	}); ok {
		setter.SetPlanModeReadOnlyTrustGate(trustGate)
	}
	if setter, ok := c.runner.(interface {
		SetSandboxEscapeApprover(sandbox.EscapeApprover)
	}); ok {
		setter.SetSandboxEscapeApprover(escapeApprover)
	}
	if setter, ok := c.runner.(interface {
		SetConfigWriteApprover(tool.ConfigWriteApprover)
	}); ok {
		setter.SetConfigWriteApprover(configApprover)
	}
	if setter, ok := c.runner.(interface {
		SetWriteAccessGate(agent.WriteAccessGate)
	}); ok {
		setter.SetWriteAccessGate(c)
	}
	if setter, ok := c.runner.(interface {
		SetWriteRoots(*sandbox.WritableRootSet)
	}); ok {
		setter.SetWriteRoots(c.writeAccess.roots)
	}
	if setter, ok := c.runner.(interface {
		SetPlannerPlanApprover(agent.PlannerPlanApprover)
	}); ok {
		setter.SetPlannerPlanApprover(plannerPlanApprover{c: c})
	}
	// The planner holds the real ask tool, so it reaches the same approval
	// surface the executor does instead of a parallel prose-question path.
	if setter, ok := c.runner.(interface{ SetAsker(agent.Asker) }); ok {
		setter.SetAsker(c)
	}
	if setter, ok := c.runner.(interface{ SetInteractionBroker(mcpinteraction.Broker) }); ok {
		setter.SetInteractionBroker(c)
	}
}

type plannerPlanApprover struct {
	c *Controller
}

func (p plannerPlanApprover) RunWithPlannerApproval(ctx context.Context, plan string, run func(context.Context) error) error {
	c := p.c
	allow, _, _, err := c.requestApprovalWithReason(ctx, planApprovalTool, "", nil, "Planner requested host approval before execution.")
	if err != nil {
		return err
	}
	if !allow {
		return nil
	}
	todoArgs := c.seedPlanTodos(plan)
	execStart := c.sessionMessageCount()
	c.approval.setPlanAutoApprove(true)
	defer c.approval.setPlanAutoApprove(false)
	if err := run(ctx); err != nil {
		return err
	}
	if todoArgs != "" && !c.hasTodoUpdateSince(execStart) {
		c.completePlanTodos(todoArgs)
	}
	return nil
}

func (c *Controller) newInteractiveGate() *permission.Gate {
	policy := c.policy
	mode := c.approval.mode()
	// 任务 426：模式 → 写入兜底判定走 approvalModeFallback 单点（ask 态强制
	// Ask，与历史行为一致）。
	policy.Mode, _ = approvalModeFallback(mode)
	// SessionAllow must not cover fresh-human tools: it is checked before Ask,
	// so `--allowed-tools remember` would skip the prompt. Interactive Auto and
	// YOLO treat remember/forget as ordinary policy decisions; Auto still
	// preserves an explicit configured Ask rule, while YOLO bypasses it.
	policy.SessionAllow = rulesWithoutFreshHumanApproval(policy.SessionAllow)
	if mode != ToolApprovalAuto && mode != ToolApprovalYolo {
		policy.Ask = append(policy.Ask,
			permission.Rule{Tool: memoryRememberTool},
			permission.Rule{Tool: memoryForgetTool},
		)
	}
	var approver permission.Approver = gateApprover{c}
	if mode == ToolApprovalDontAsk {
		approver = denyPermissionApprover{}
	}
	gate := permission.NewGate(policy, approver)
	gate.OnRemember = func(rule string) {
		if c.onRemember != nil {
			_ = c.onRemember(rule)
		}
	}
	return gate
}

func (c *Controller) allowLowRiskRemember(args json.RawMessage) bool {
	mem := c.Memory()
	if mem != nil {
		if assessment := memory.AssessRememberWrite(mem.Store, args); assessment.AutoAllow {
			c.memory.authorizeAutoRemember(args)
			return true
		}
	}
	c.memory.revokeAutoRemember(args)
	return false
}

func (c *Controller) newHeadlessGate(mode string) *freshHumanHeadlessGate {
	gate := BuildHeadlessApprovalGate(c.policy, mode)
	gate.allowLowRiskFreshAction = func(toolName string, args json.RawMessage) bool {
		return toolName == memoryRememberTool && c.allowLowRiskRemember(args)
	}
	return gate
}

type denyPermissionApprover struct{}

func (denyPermissionApprover) Approve(context.Context, string, string, json.RawMessage) (bool, bool, error) {
	return false, false, nil
}

// rulesWithoutFreshHumanApproval drops any session-allow rule that targets a
// tool requiring fresh human approval, so an explicit allowlist cannot bypass
// the always-prompt contract for those tools.
func rulesWithoutFreshHumanApproval(rules []permission.Rule) []permission.Rule {
	if len(rules) == 0 {
		return rules
	}
	filtered := make([]permission.Rule, 0, len(rules))
	for _, r := range rules {
		if RequiresFreshHumanApprovalTool(r.Tool) {
			continue
		}
		filtered = append(filtered, r)
	}
	return filtered
}

// ApplyHeadlessApprovalMode configures the executor gate for a non-interactive
// (`reasonix run`) session from an explicit --permission-mode. Unlike
// EnableInteractiveApproval it installs no blocking approver, asker, or
// fresh-approval prompt: there is no key loop to answer them, and the default
// infinite approval timeout would wedge the run forever on an Ask rule, the
// `ask` tool, or a sandbox/config approval. Modes map straight onto a headless
// gate, and each preserves the interactive contract as closely as a run with no
// one to prompt allows:
//
//   - auto: auto-approve the writer fallback (Mode=Allow) but PRESERVE explicit
//     ask rules. Interactive auto prompts on those (it never auto-approves them);
//     headless can't prompt, so a would-ask decision fails closed (deny) rather
//     than running silently. Only bypass may run such a command unattended.
//   - yolo/bypassPermissions: skip ordinary approval-gated decisions (nil
//     approver); deny rules and fresh decisions still fail closed.
//   - dontAsk: deny anything that would ask, and deny the writer fallback too.
//
// Deny rules and fresh-human tools (memory, plan, sandbox, config) stay enforced
// by the gate for every mode. The only exception is a controller-assessed,
// create-only project/reference memory; every other memory write remains denied.
func (c *Controller) ApplyHeadlessApprovalMode(mode string) {
	mode = normalizeToolApprovalMode(mode)
	c.approval.setMode(mode)
	if c.subagentGate != nil {
		c.subagentGate.Update(mode)
	}
	c.writeAccess.interactive = false
	if c.executor != nil {
		c.executor.SetGate(c.newHeadlessGate(mode))
		c.executor.SetWriteAccessGate(c)
		c.executor.SetWriteRoots(c.writeAccess.roots)
	}
}

func (c *Controller) refreshInteractiveGate() {
	if c.executor != nil {
		c.executor.SetGate(c.newInteractiveGate())
	}
}

// TrySteer queues mid-turn guidance only when the active agent turn accepts it.
//
// tl1357 形态①（受理即落盘，根治令）：本入口受理的用户消息必须先落持久层
// 再返回受理——历史实现把文本直接推进 agent 的内存 steerQueue
// （agent.SteerItem），在「回合被 cancel/中断后 transcript 快照未落盘」的
// 窗口里消息蒸发：无 manifest 行、无 jsonl 记录、无 events，无法找回
// （20261102 实测三形态之一）。现在先走 TryEnqueueAndSteer 的持久化通道
// （blob+manifest 双提交，拒绝注入自动降级 queued follow-up 并由收尾 kick
// 派发，与 composer/ACP/bot 主路径同一语义），只有持久化本身失败（典型：
// 尚无 session path，此时也不存在任何持久层）才回退原内存 face。
// 返回值契约同步收紧：持久行成立（steer_accepted 或 queued_followup）一律
// true，否则调用方按「作为新回合投递」重试会把同一指令送成两份。
func (c *Controller) TrySteer(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	c.mu.Lock()
	exec := c.executor
	running := c.running
	c.mu.Unlock()
	if !running {
		return false
	}
	if c.SessionPath() != "" {
		if _, err := c.TryEnqueueAndSteer(InboxRequest{
			Intent:  sessioninbox.IntentSteer,
			Display: text,
			Raw:     text,
			Submit:  text,
			Source:  "steer",
		}); err == nil {
			// tl1472 disarm 全集①: an accepted steer is the user driving
			// mid-turn — the goal's auto-continue permit is withdrawn (turn
			// end honours it). Covers the durable face (incl. queued-followup
			// downgrade, which is still an acceptance).
			c.disarmGoalForIncomingMessage("steer")
			return true
		}
	}
	if exec != nil && exec.Steer(text) {
		// tl1472 disarm 全集①(内存 face 兜底,同语义)。
		c.disarmGoalForIncomingMessage("steer")
		return true
	}
	return false
}

// Steer is the compatibility path for callers that cannot observe admission.
// Interactive hosts should call TrySteer so a rejected steer remains in their
// draft/queue and can be retried as a regular follow-up.
func (c *Controller) Steer(text string) {
	if c.TrySteer(text) {
		return
	}
	// No active turn accepted the steer: the frontend's runningRef was stale,
	// the turn exited between our running check and the enqueue, or no
	// executor is bound yet. Deliver it as a regular turn instead.
	c.submitSteerFallback(text)
}

// submitSteerFallback records steer text that no active turn accepted as
// unapplied guidance, not as a new task. This compatibility path deliberately
// never opens a provider turn: replaying stale historical guidance as the
// user's current request caused unintended code changes (#7045).
//
// tl1357b: the body carries a dock-kind replay record — the parked window gets
// an uncertain (never auto-dispatched, resendable) manifest row at park time,
// and the body passes the row's id to RecordUnappliedSteer so the unapplied
// notice correlates with the EXISTING durable row instead of docking a second
// copy (empty id after a failed park write falls back to the sink-side dock
// face — see dockUnappliedSteerRow).
func (c *Controller) submitSteerFallback(text string) admissionResult {
	replay := newDockParkReplay(text, "steer_fallback")
	return c.runGuardedOrParkReplay(func(context.Context) error {
		if c.executor != nil {
			c.executor.RecordUnappliedSteer(text, replay.dockedRowID())
		}
		return nil
	}, replay)
}

// SteerConsumed returns true when the steer queue is empty after the last consume.
func (c *Controller) SteerConsumed() bool {
	c.mu.Lock()
	exec := c.executor
	c.mu.Unlock()
	if exec != nil {
		return exec.SteerConsumed()
	}
	return true
}

// promptQueueNoticeDelay is how long a prompt may wait behind another before
// the user is told why nothing has appeared. Short enough to beat "it's stuck",
// long enough that an approval answered promptly never emits a notice.
var promptQueueNoticeDelay = 3 * time.Second

// askAutoDecideHoverFactor bounds the task-844 hover resets: mousemove on the
// ask panel may defer the reversible-tier auto-decide by at most this many ask
// windows in total (10×15s = 150s at the default wait), after which the original
// expiry semantics fire even under continuous movement — a signal the user can
// keep producing forever must not hold an unattended run hostage. Task 991
// raised this from 3 (45s): the 45s ceiling misfired as "the run decided
// under my cursor" for a foreground reader who was slow but present; 150s
// covers reading a long question without reaching the unattended-hold bound.
const askAutoDecideHoverFactor = 10

// lockPromptFor acquires the prompt lock, emitting one notice if the wait is
// long enough to look like a hang. It reports false only when ctx ended first;
// the lock is held on true.
func (c *Controller) lockPromptFor(ctx context.Context, kind string) bool {
	// Task 567 read-only instrumentation: how long the prompt lock itself took
	// to acquire separates "queued behind an earlier prompt" from a slow emit
	// path. No locking or ordering change — one structured log line on acquire.
	lockStart := time.Now()
	logLockWait := func() {
		slog.Info("[ask-panel] ask chain checkpoint", "stage", "prompt_lock", "kind", kind,
			"waitMs", time.Since(lockStart).Milliseconds())
	}
	acquired := make(chan struct{})
	go func() {
		c.approval.promptMu.Lock()
		close(acquired)
	}()
	select {
	case <-acquired:
		logLockWait()
		return true
	case <-ctx.Done():
	case <-time.After(promptQueueNoticeDelay):
	}
	if ctx.Err() == nil {
		c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Code: event.NoticeCodePromptQueued,
			Text:   "A " + kind + " is waiting for you to answer the prompt ahead of it.",
			Detail: "the assistant asked something while an earlier approval or question was still open; it appears once that one is answered"})
	}
	select {
	case <-acquired:
		logLockWait()
		return true
	case <-ctx.Done():
		// The lock may still be handed to the goroutine above; release it so the
		// next prompt is not blocked by this abandoned wait.
		go func() {
			<-acquired
			c.approval.promptMu.Unlock()
		}()
		return false
	}
}

// autopilotAskWaitFor resolves the effective high-risk ask wait for this run:
// the configured duration, else the task-477 sub-option default (15s) when the
// sub-option is on, else the task-109 B4 terminal-stop default (10m). A method
// rather than inline logic so the resolution is unit-testable without sleeping
// on the timer; Ask() is its only caller.
func (c *Controller) autopilotAskWaitFor() time.Duration {
	if c.autopilotAskWait > 0 {
		return c.autopilotAskWait
	}
	if c.autopilotAskTimeoutEnabled {
		return DefaultAutopilotAskTimeoutWait
	}
	return DefaultAutopilotAskWait
}

// Ask implements agent.Asker: it emits an AskRequest and blocks until
// AnswerQuestion(ID, …) answers or ctx is cancelled. promptMu serialises it
// against tool-approval prompts so at most one user prompt is outstanding.
// Unlike tool-approval gates, Ask is NOT bypassed in YOLO mode — the `ask`
// tool exists to get a genuine user decision, and YOLO only auto-approves
// tool calls; it must not answer the user's questions for them.
// Task 1062 adds a third wait regime alongside attended and autopilot: an ask
// on a heartbeat-driven turn (SubmitHeartbeatTurn) runs unattended with no
// autopilot gear, so it is refused outright — zero wait, no panel — instead of
// hanging the scheduled run on a dialog nobody watches.
func (c *Controller) Ask(ctx context.Context, questions []event.AskQuestion) ([]event.AskAnswer, error) {
	// Registering after the lock left a queued question invisible everywhere:
	// no event, absent from the snapshot, unreachable by ReplayPendingPrompts.
	// Autopilot (task 49 A3, reworked by task 806): a reversible ask — one the
	// run may equally well decide alone — no longer answers itself instantly.
	// The panel is surfaced like any attended ask, and an interaction-aware
	// timer takes over only when the user does not touch it: any selection or
	// typed edit on the panel stops the timer (要素①), a silent expiry answers
	// "decide for yourself" on the user's behalf with the same decision trail
	// as before (要素②). Anything destructive, outward-facing, or
	// credential-touching still waits for a human, but not forever — after
	// DefaultAutopilotAskWait the run ends with a terminal error so the safety
	// valve is a real stop, not an invisible hang (task 109 B4). The task-477
	// experimental sub-option (default off) replaces that terminal stop with an
	// explicit refusal answer, so a goal-driven unattended run keeps going
	// after the timeout instead of dying on the dialog.
	// Task 567 read-only instrumentation: this entry stamp pairs with the
	// prompt_lock and ask_emit checkpoints below (same [ask-panel] tag) to
	// bisect a slow panel; it adds no locking and changes no ordering.
	slog.Info("[ask-panel] ask chain checkpoint", "stage", "entry", "questions", len(questions))
	askRisk := askRiskOfQuestions(askQuestionTexts(questions))
	reversibleAsk := askRisk == askRiskReversible
	// Task 806b: the user's explicit ask grant outranks every autopilot
	// auto-answer — it revokes the unattended premise the auto-decide rests
	// on, so a granted reversible ask surfaces the panel like any other and
	// then waits attended: no timer, no hover budget, no decide-for-yourself
	// expiry. The grant never reaches the high-risk tier: those asks keep the
	// 477/109 waits, because "ask me" cannot turn a destructive question into
	// one the run may answer itself.
	explicitAskGranted := c.explicitAskGranted.Load()
	reversibleTimedAsk := c.autopilot.Load() && reversibleAsk && !explicitAskGranted
	// tl1408: the high-risk tier's timer predicate, in the same shape as the
	// askTimer arming and the AutoDecideWaitMs stamp below. The explicit ask
	// grant deliberately does NOT exempt it — the grant never reaches the
	// high-risk tier (task 806b), those asks keep the 477/109 waits.
	autopilotHighRiskAsk := c.autopilot.Load() && !reversibleAsk

	// tl2081: ONE initiated approval-mail record per Ask call, written at the
	// first surfacing point (cascade forward / heartbeat refusal / panel
	// emit). Every decision exit below correlates by the returned mail id;
	// "" (recorder off / record failed) silences the decided calls too — an
	// inbox entry without its decider must never happen, and neither may a
	// decided call without its mail. Best-effort: failures log inside the
	// recorder and never break the ask chain.
	askMailID := ""
	askMailWritten := false
	ensureAskMail := func() string {
		if !askMailWritten {
			askMailWritten = true
			askMailID = c.recordAskApprovalInitiated(c.SessionPath(), questions)
		}
		return askMailID
	}
	if explicitAskGranted && c.autopilot.Load() && reversibleAsk {
		// 判据锚 (task 806b): the one grep-able line answering "why did this
		// reversible ask NOT auto-decide".
		slog.Info("[ask-panel] ask chain checkpoint", "stage", "explicit_grant",
			"questions", len(questions),
			"detail", "the user's explicit ask grant is active; the reversible ask waits attended, no auto-decide (task 806b)")
	}

	// Task 1022 (994 方案二): the routing decision is explicit — routeAsk
	// screens risk → grant → cascade legality → local panel in one place.
	// Before this task the cascade hop ran unconditionally on any resolved
	// task source, and a heartbeat/守护线 source (nobody watching) burned the
	// whole bounded wait before the local fallback surfaced the panel — the
	// tl 994 defect. routeAsk's screen makes that hop illegal: heartbeat
	// sources, undeclared ask-responder capability, and dead sources all keep
	// the prompt local fail-closed.
	//
	// Task 225: a session working on a task dispatched by an autopilot parent
	// forwards its prompts to that parent's Ask channel — the parent's own
	// semantics decide (its autopilot answers, or its user is asked), which is
	// exactly "delegate per the parent's policy". Every gate stays with the
	// host resolver (contact-bound grant, 24h expiry); a miss falls through to
	// the local prompt, and the delegation is logged for audit either way.
	//
	// Round-2 hardening (task 225): the delegate wait is bounded and the
	// chain is depth-limited. Without the deadline a source that is itself
	// unattended (or long-running) freezes the child forever — the 264 stall
	// shape; after the cascade wait we fall back to the local prompt instead.
	// Without the hop stamp two sessions granting each other would stack Ask
	// frames until the process died; maxCascadeHops terminates the cycle and
	// keeps the prompt local, again the pre-225 behavior.
	//
	// The wait below is the route's own cascadeWait semantic (task 1022) —
	// configurable per run, never borrowed from the autopilot high-risk timer.
	if c.onCascadeDelegate != nil && config.CascadeApprovalLive() {
		if delegate, source, ok := c.onCascadeDelegate(c.SessionPath()); ok && delegate != nil {
			route := routeAsk(askRouteInputs{
				risk:          askRisk,
				explicitGrant: explicitAskGranted,
				autopilot:     c.autopilot.Load(),
				// Task 1062: the hop strips the heartbeat-turn marker — the
				// parent's Ask must decide by the parent's own posture
				// (attended parent answers; autopilot parent applies its 477
				// waits), never inherit the child's scheduled-run backstop.
				// routeAsk screens the hop itself (hop bound, source
				// capability, heartbeat source, liveness — task 1022).
				heartbeatTurn: heartbeatTurnRequested(ctx),
				cascadeLive:   true,
				hopExhausted:  agent.CascadeHopExhausted(ctx),
				source:        c.cascadeSourceFor(ctx),
				cascadeWait:   c.cascadeAskWaitFromContext(),
			})
			if route.Channel == AskChannelCascade {
				// 验收 3 (task 1022): the user-visible escape hatch. The
				// forwarded wait is bounded by route.Deadline; this notice
				// names the bound and the cancel paths (Cancel / steer /
				// Esc — cancelling the turn aborts the bounded wait, and the
				// local panel is re-registered by the fall-through below).
				c.sink.Emit(event.Event{
					Kind:   event.Notice,
					Level:  event.LevelInfo,
					Code:   "cascade_ask_forwarded",
					Text:   route.CancelNotice,
					Detail: "问题已转发给任务源会话代答；如需亲自处理可在等待期内取消（取消回合 / steer / Esc），超时自动回退到本会话面板。取消入口在 " + route.Deadline.Round(time.Second).String() + " 兜底内始终可见（任务 1022 验收③）",
				})
				log.Printf("[cascade-approval] forwarding %d prompt(s) to task source %s (task 225; wait=%s task 1022)", len(questions), source, route.Deadline)
				// Task 732 (issue #40): the bounded wait can run the full
				// window with no local ask record, which the doctor read as a
				// hang. Stamp the wait window into the ledger.
				c.markCascadeWaitBegin(source, len(questions))
				// tl2081: the ask surfaced HERE (forwarded, not local) — write the
				// initiated record now so the local fall-through below cannot
				// double-write, and stamp the decider when the source answers.
				cascadeMailID := ensureAskMail()
				delegateCtx, cancelDelegate := context.WithTimeout(ctx, route.Deadline)
				answers, err := delegate.Ask(withoutHeartbeatTurn(agent.WithCascadeHop(delegateCtx)), questions)
				cancelDelegate()
				c.markCascadeWaitEnd()
				if err != nil {
					log.Printf("[cascade-approval] delegate %s failed (%v); falling back to the local prompt", source, err)
				} else {
					log.Printf("[cascade-approval] delegate %s answered %d prompt(s)", source, len(answers))
					c.recordAskApprovalDecided(cascadeMailID, AskDeciderCascadePrefix+source)
					return answers, nil
				}
			} else {
				// 判据锚 (task 1022): why this ask did NOT cascade — the same
				// grep-able shape as the explicit_grant anchor above.
				log.Printf("[cascade-approval] prompt kept local: %s (task 1022 route=%s)", route.Reason, route.Channel)
			}
		}
	}

	// Task 1062 (拍板变更 20261022：立即拒绝，零等待): a heartbeat-driven turn
	// runs unattended with no autopilot gear — without the backstop its asks
	// land in the attended unbounded wait and the scheduled run hangs on a
	// panel nobody watches (20261022 协调线实锤). The refusal is answered
	// BEFORE any panel is registered: no AskRequest is emitted, no lock is
	// taken, the scheduled run loses zero time (心跳 20 分钟一轮，等待纯属浪费
	// 回合预算). It arms ONLY where the autopilot branches did not take over —
	// an autopilot session woken by a guard run keeps its own 477/109 waits,
	// and a heartbeat ask with a task-225 parent was already offered the
	// delegation hop above. Both risk tiers take it: refusing (not deciding)
	// is the safe direction for a run nobody watches.
	if heartbeatTurnRequested(ctx) && !(c.autopilot.Load() && !reversibleAsk) {
		// 判据锚: one grep-able log line plus one notice, same shape as the
		// task-477 anchor — "did the heartbeat backstop fire and what did it
		// decide" is answerable from the log and the transcript alone.
		log.Printf("[heartbeat-ask] scheduled-run ask refused immediately, no panel emitted (task 1062) questions=%d", len(questions))
		c.sink.Emit(event.Event{
			Kind:  event.Notice,
			Level: event.LevelWarn,
			Code:  "heartbeat_ask_timeout",
			Text:  "heartbeat · ask — no human is watching this scheduled run; question refused immediately (no wait, no panel), the turn continues",
			Detail: "心跳会话无人值守，ask 不可用：已立即拒绝（零等待，面板未弹出），回合继续。" +
				"请改用 talk_to_session 或板面汇报，不要在定时回合里等待面板",
		})
		answers := heartbeatAskRefusalAnswers(questions)
		// tl2081: the ask surfaced (and was decided) without a panel — record
		// both halves so the entry never hangs in 待我审.
		c.recordAskApprovalDecided(ensureAskMail(), AskDeciderHeartbeatRefusal)
		// Task 544 twin: the refusal is a host auto-answer, so a terminal stop
		// later in the same turn can still be resumed.
		c.markTurnAskAnswered(askDecisionSummary(questions, answers))
		return answers, nil
	}

	// Task 806: a reversible ask under autopilot registers with the
	// interaction channel so the panel can stop the auto-decide timer, and
	// with the task-844 activity channel so hover can reset it; task 849 adds
	// the takeover channel so the panel button can park the timer outright.
	// tl1408: the autopilot high-risk tier arms the wait below too, so it now
	// registers with the takeover channel as well (registerAskTakeover) — the
	// panel's 接管 button on a high-risk ask must actually park that window.
	// The old contract armed no channel here, so the toggle answered false and
	// the button rolled back while the countdown expired under the user's
	// hands. interact/activity stay nil on this tier: a selection or a hover
	// must NOT stop or reset the high-risk window — only the explicit takeover
	// button may suspend the safety valve, and only while the user holds it.
	// Attended asks keep the plain registration verbatim.
	var interactCh chan struct{}
	var activityCh chan struct{}
	var takeoverCh chan bool
	var id string
	var reply chan []event.AskAnswer
	if reversibleTimedAsk {
		id, reply, interactCh, activityCh, takeoverCh = c.approval.registerAskInteractive(questions)
	} else if autopilotHighRiskAsk {
		id, reply, takeoverCh = c.approval.registerAskTakeover(questions)
	} else {
		id, reply = c.approval.registerAsk(questions)
	}
	// 任务178: the reopen signal rides alongside registration — a tab that
	// detaches mid-ask and re-attaches later delivers it via
	// NotifyAskReattached so the timed waits can re-arm a fresh window.
	reattachCh := c.approval.askReattachChannel(id)
	c.registerOwnedPrompt(id, PromptAsk)

	if !c.lockPromptFor(ctx, "question") {
		c.cancelOwnedPrompt(id)
		return nil, ctx.Err()
	}
	defer c.approval.promptMu.Unlock()

	c.approval.promptEmitMu.Lock()
	turnID, _, _, _ := c.turnEventRuntimeStatus()
	_, runtimeEpoch := c.promptIdentitySnapshot()
	if identity := c.bindOwnedPromptRouting(id, turnID, runtimeEpoch); identity.TurnID != "" {
		turnID = identity.TurnID
	}
	// Task 567 read-only instrumentation: AskRequest is a synchronous barrier
	// (coalescer → ledger persist), so this duration is where I/O contention
	// shows up. Logging after the emit keeps the timed section unmodified.
	emitStart := time.Now()
	// Task 991: stamp the window that will actually arm the timers below into
	// the wire event, from the same autopilotAskWaitFor() source — a background
	// tab's reminder toast counts this value down, so it expires with the
	// decision instead of a frontend copy of it. Attended asks carry 0 (no
	// timer, no toast deadline). Both timed tiers (reversible under autopilot,
	// high-risk under autopilot) arm from the same call below.
	var autoDecideWaitMs int64
	if reversibleTimedAsk || autopilotHighRiskAsk {
		autoDecideWaitMs = c.autopilotAskWaitFor().Milliseconds()
	}
	emitErr := event.EmitChecked(c.sink, event.Event{Kind: event.AskRequest, TurnID: turnID, ItemID: id, Ask: event.Ask{ID: id, Questions: questions, TurnID: turnID, AutoDecideWaitMs: autoDecideWaitMs}})
	slog.Info("[ask-panel] ask chain checkpoint", "stage", "ask_emit", "turnID", turnID, "itemID", id,
		"durationMs", time.Since(emitStart).Milliseconds())
	if emitErr != nil {
		c.approval.promptEmitMu.Unlock()
		c.cancelOwnedPrompt(id)
		// Task 428 instrumentation: the backend half of the ask-panel trail.
		// The frontend logs its ask_request verdict under feature=ask-panel and
		// the 406 recovery record closes the chain, all joinable by prompt id +
		// turn id — an ask that never showed a panel is now reconstructable
		// from desktop.log alone.
		log.Printf("[ask-panel] ask request emit failed turn=%s item=%s err=%v", turnID, id, emitErr)
		return nil, fmt.Errorf("persist ask request: %w", emitErr)
	}
	c.approval.markAskEmitted(id)
	c.approval.promptEmitMu.Unlock()
	log.Printf("[ask-panel] ask request emitted turn=%s item=%s questions=%d", turnID, id, len(questions))
	// 任务 408: the decision point is now durable — enqueue the pending card,
	// flag the session, and fire the notify hook (Ask previously had no
	// system-notification hop of its own).
	c.notePendingCard(pendingcards.KindAsk, id, turnID, pendingCardSummaryForAsk(questions))
	// tl2081 (AC1.1): the approval panel is out — the approval-bucket record
	// must exist from this moment. ensureAskMail is idempotent: a cascade hop
	// that fell back to the local panel already wrote the record.
	ensureAskMail()

	waitCtx, cancelWait := c.approval.waitContext(ctx)
	defer cancelWait()

	// High-risk ask under autopilot: still wait for a human, then fail closed.
	// A question only a human may answer has no unattended substitute, so
	// waiting for one forever is exactly the stall this run cannot afford: stop
	// with an explicit failure, which the Goal turns into a reported terminal
	// state (task 109 B4). The task-477 experimental sub-option trades that
	// terminal stop for an explicit refusal: after the (shorter) configured
	// wait the run answers "refused, continue another way" so a goal-driven
	// run keeps going instead of dying on one unanswered dialog.
	// Task 806: the timer below governs the HIGH-RISK wait only — the
	// reversible tier is timed by its own interaction-aware block right below,
	// so a touched panel never races this channel. Task 806b keeps that
	// boundary under the explicit ask grant too: the predicate tests the risk
	// tier itself, not reversibleTimedAsk — with the grant on, a reversible
	// ask falls out of the timed reversible block above, and testing
	// reversibleTimedAsk here would dump it into this 15s-refusal lane
	// instead of the attended wait the grant promises.
	// tl1408: this window is parkable. The takeover channel registered above
	// suspends it outright while the user holds the 接管 button (an infinite
	// wait — they declared themselves present), and releasing re-arms a fresh
	// window; the 109 B4 safety valve is real only while nobody has taken
	// over. Re-read the old contract as: "real when nobody is there" — a user
	// mid-incident must not watch the countdown expire beneath their click.
	var askTimeout <-chan time.Time
	var askWait time.Duration
	// askTimer stays in scope so the 任务178 reattach case below can re-arm the
	// high-risk window in place; nil means this ask carries no timer (attended
	// wait), and the reattach signal is then inert. Task 1062 heartbeat asks
	// never reach this point with a timer: the immediate refusal above answers
	// them before registration, so no heartbeat ask can park this loop.
	var askTimer *time.Timer
	if autopilotHighRiskAsk {
		askWait = c.autopilotAskWaitFor()
		askTimer = time.NewTimer(askWait)
		defer askTimer.Stop()
		askTimeout = askTimer.C
	}

	// Task 806 三要素 semantics for a reversible ask under autopilot: the panel
	// is already out (the shared emit above). ① Any panel interaction — a
	// selection or a typed edit, delivered via NotifyAskInteraction — stops the
	// timer, and the ask falls through to the plain attended wait: the user is
	// visibly present, so the run must not take the decision away mid-choice.
	// ② A silent expiry answers on the user's behalf with the same
	// decide-for-yourself reply the task-49 A3 instant path used, keeping the
	// decision_id 留痕链 (markTurnAskAnswered + decision receipt) unchanged.
	// Task 844: a mousemove on the panel (NotifyAskActivity) is the weaker
	// "the user is reading" signal — it resets the window instead of stopping
	// the timer, so a panel someone is merely looking at does not self-answer
	// under their eyes. The resets are bounded by an absolute hover budget
	// (askAutoDecideHoverFactor × askWait): continuous movement defers the
	// auto-decide at most that long, then the original expiry semantics fire
	// anyway — 防无限拖死.
	// Task 849: the panel's takeover button (NotifyAskTakeover) is the explicit
	// "the user is here" declaration — stronger than hover and unlike it
	// repeatable forever: holding the takeover parks both the window timer and
	// the absolute hover budget, so a user who needs more time to think is not
	// forced to keep moving the mouse; releasing re-arms a fresh window and a
	// fresh budget.
	if reversibleTimedAsk {
		askWait := c.autopilotAskWaitFor()
		hoverBudget := askAutoDecideHoverFactor * askWait
		hoverDeadline := time.Now().Add(hoverBudget)
		timer := time.NewTimer(askWait)
		defer timer.Stop()
		budgetTimer := time.NewTimer(hoverBudget)
		defer budgetTimer.Stop()
		hoverResets := 0
		// decideForUser is the single task-806 expiry path: cancel the prompt,
		// close the card, and answer "decide for yourself" with the unchanged
		// decision trail. The reason distinguishes a plain expiry from a hover
		// budget exhaustion so the log anchor says which one fired.
		decideForUser := func(reason string) []event.AskAnswer {
			c.cancelOwnedPrompt(id)
			c.expirePendingCard(id)
			answers := autopilotAnswers(questions)
			// tl2081 (AC1.2): the run decided on the user's behalf — the record
			// must name the policy, never stay pending.
			c.recordAskApprovalDecided(askMailID, AskDeciderAutopilotAutoDecide)
			summary := askDecisionSummary(questions, answers)
			// Task 544: this host auto-answer counts as an answered ask of the
			// running turn, so a terminal stop right after it can be resumed.
			c.markTurnAskAnswered(summary)
			// 任务925（代答可见提示）: the auto-answer used to leave no durable
			// trace — the notice died with a backgrounded tab's sink and the
			// session history had nothing to replay, so reopening showed no
			// evidence a question had ever been asked. Persist the decision
			// into the session's decision trail (replayed as a receipt row on
			// reopen) under the SAME dec-* id the ask tool hands the model in
			// its decision_id line, so notice, receipt and model record all
			// greppable to one id. Durable-only: the auto-decide notice below
			// stays the single live card (attended/human path unchanged).
			decisionID := agent.DecisionIDForQuestions(questions)
			c.addAskDecisionReceipt(id, clipUTF8(summary+" — decision "+decisionID, 240), "auto_answered")
			// 判据锚 (task 477 shape): one grep-able log line plus one notice,
			// so "did the auto-decide fire and what did it decide" is
			// answerable from the log and the transcript alone.
			if reason == "hover_budget" {
				log.Printf("[autopilot-ask] reversible question hover-resets exhausted the %s budget (%d reset(s)); decided for the user (task 844) turn=%s item=%s", hoverBudget, hoverResets, turnID, id)
			} else {
				log.Printf("[autopilot-ask] reversible question untouched for %s; decided for the user (task 806) turn=%s item=%s", askWait, turnID, id)
			}
			text := "本问题已自动回答（autopilot · ask，" + askWait.String() + " 无交互）：" + clipUTF8(summary, 160) + " — decision " + decisionID
			if reason == "hover_budget" {
				text = "本问题已自动回答（autopilot · ask，" + hoverBudget.String() + " 内仅鼠标移动）：" + clipUTF8(summary, 160) + " — decision " + decisionID
			}
			c.sink.Emit(event.Event{
				Kind:   event.Notice,
				Level:  event.LevelInfo,
				Code:   "autopilot_ask_auto_decide",
				Text:   text,
				Detail: "the unattended run surfaced this question and answered it itself only after the wait passed untouched; answering on the panel at any point stops the timer, and moving the mouse over it resets the wait up to a bounded budget (task 806, task 844)",
			})
			return answers
		}
		// extendOnHover arms the window afresh on a hover signal, draining a
		// concurrently-fired expiry first (the safe time.Timer.Reset dance).
		// Reports false when the absolute hover budget is gone and the caller
		// must take the expiry path instead.
		extendOnHover := func() bool {
			if !time.Now().Before(hoverDeadline) {
				return false
			}
			hoverResets++
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(askWait)
			return true
		}
		// takeover holds the task-849 panel-button state: true = the user
		// declared themselves present ("take over"), so the auto-decide timer
		// and the absolute hover budget are parked outright and the ask waits
		// indefinitely — "thinking but not moving the mouse" must not end in a
		// decide-for-you. false = released: the wait restarts from a fresh
		// window and a fresh hover budget, the same arming posture as the
		// registration above. A stronger declaration than hover (844): hover
		// says "the user is reading", takeover says "the user is deciding".
		takeover := false
		parkTimers := func() {
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			if !budgetTimer.Stop() {
				select {
				case <-budgetTimer.C:
				default:
				}
			}
		}
		attended := false
		for !attended {
			select {
			case ans := <-reply:
				// tl2081 (AC1.2): the user answered before the expiry — record
				// the human verdict (picked or dismissed both count: a dismissal
				// is the user's "don't decide" answer).
				c.recordAskApprovalDecided(askMailID, AskDeciderHuman)
				return ans, nil
			case <-interactCh:
				log.Printf("[ask-panel] ask interaction received; auto-decide timer stopped, waiting for the user (task 806) turn=%s item=%s", turnID, id)
				// fall through: no timer on the wait below — an attended wait
				// for an attended user.
				attended = true
			case <-activityCh:
				if takeover {
					// Held: the clock is parked, so a hover — "the user is
					// reading" — carries nothing new. Swallow and keep waiting.
					continue
				}
				if extendOnHover() {
					continue
				}
				// The budget is gone: "the user is reading" would otherwise
				// defer the run forever, so the expiry semantics take over.
				return decideForUser("hover_budget"), nil
			case taking := <-takeoverCh:
				if taking == takeover {
					continue
				}
				takeover = taking
				if takeover {
					parkTimers()
					log.Printf("[ask-panel] ask takeover held; auto-decide timer and hover budget parked, waiting for the user (task 849) turn=%s item=%s", turnID, id)
					continue
				}
				// Released: re-arm exactly like the initial registration — a
				// fresh window and a fresh absolute budget, so hover spent
				// before the takeover is not charged against the new one. Both
				// timers are drained (parkTimers on the way in), so Reset is
				// on a stopped, drained timer.
				hoverDeadline = time.Now().Add(hoverBudget)
				budgetTimer.Reset(hoverBudget)
				timer.Reset(askWait)
				log.Printf("[ask-panel] ask takeover released; auto-decide window re-armed for %s (task 849) turn=%s item=%s", askWait, turnID, id)
			case <-reattachCh:
				// tl1408: a held takeover parked the window and the budget; a
				// re-presented panel must not restart them — the user believes
				// the clock is suspended, and the same contract as the
				// high-risk tier below applies.
				if takeover {
					log.Printf("[ask-panel] ask re-presented while takeover held; the parked window and budget stay suspended (tl1408) turn=%s item=%s", turnID, id)
					continue
				}
				// 任务178（打开后才计时）: the session was reopened and the panel is
				// back on screen. The window this backgrounded ask silently spent
				// must not decide for a user who never saw it — park both timers
				// (draining any concurrent expiry exactly like a takeover
				// release) and re-arm a fresh window plus a fresh hover budget
				// from the moment of re-presentation. One signal per reopen; the
				// desktop attach hook sends at most one, so this cannot loop the
				// window (任务844 的有界性保持).
				parkTimers()
				hoverDeadline = time.Now().Add(hoverBudget)
				budgetTimer.Reset(hoverBudget)
				timer.Reset(askWait)
				log.Printf("[ask-panel] ask re-presented after session reopen; auto-decide window re-armed for %s (task 178) turn=%s item=%s", askWait, turnID, id)
			case <-timer.C:
				// A hover reset may have landed together with the expiry;
				// honor it rather than answering under the user's eyes.
				select {
				case <-activityCh:
					if extendOnHover() {
						continue
					}
					return decideForUser("hover_budget"), nil
				default:
				}
				return decideForUser("expiry"), nil
			case <-budgetTimer.C:
				return decideForUser("hover_budget"), nil
			case <-waitCtx.Done():
				c.cancelOwnedPrompt(id)
				c.expirePendingCardErr(id, waitCtx.Err())
				// tl2081: the ask died undecided — record it so the entry leaves
				// 待我审 honestly instead of hanging forever.
				c.recordAskApprovalDecided(askMailID, AskDeciderCancelled)
				return nil, waitCtx.Err()
			}
		}
	}

	// 任务178: looped so a session-reopen signal can re-arm askTimeout in place
	// (打开后才计时) before the wait continues; every non-reattach case returns,
	// so the loop is behavior-identical for callers that never reopen.
	// tl1408: the takeover toggle rides this loop on a high-risk ask, same as
	// the reversible tier above. Hold = park the window outright — an infinite
	// wait, not a single extension: the user declared themselves present, and
	// the 109 B4 safety valve is only real while nobody holds the takeover.
	// Release = re-arm a fresh window from now, the same arming posture as the
	// registration. Attended asks carry a nil channel (plain registration), so
	// the case never fires and their contract is untouched.
	takeoverHeld := false
	for {
		select {
		case ans := <-reply:
			// tl2081 (AC1.2): the human answered (this loop serves attended
			// asks and the reversible tier after its timer was stopped by an
			// interaction — both are human verdicts).
			c.recordAskApprovalDecided(askMailID, AskDeciderHuman)
			return ans, nil
		case taking := <-takeoverCh:
			if taking == takeoverHeld {
				continue
			}
			takeoverHeld = taking
			if askTimer == nil {
				continue // defensive: a takeover-capable ask always carries the timer
			}
			if takeoverHeld {
				// Park: stop and drain so a concurrently-fired expiry cannot
				// resurface as a stale askTimeout after the hold lands.
				if !askTimer.Stop() {
					select {
					case <-askTimer.C:
					default:
					}
				}
				log.Printf("[ask-panel] high-risk ask takeover held; the %s autopilot window parked, waiting for the user (tl1408) turn=%s item=%s", askWait, turnID, id)
				continue
			}
			// Released: the timer was stopped and drained at the hold, so
			// Reset is on a clean timer — a fresh window from this moment.
			askTimer.Reset(askWait)
			log.Printf("[ask-panel] high-risk ask takeover released; the autopilot window re-armed for %s (tl1408) turn=%s item=%s", askWait, turnID, id)
		case <-askTimeout:
			c.cancelOwnedPrompt(id)
			c.expirePendingCard(id)
			if c.autopilotAskTimeoutEnabled {
				// Task 477 判据锚: one grep-able log line plus one notice, so
				// "did the ask timeout fire and what did it decide" is answerable
				// from the log and the transcript alone. The refusal travels as
				// the ask's answers, so this turn ends like any other answered
				// ask and the goal loop keeps driving the run forward.
				log.Printf("[autopilot-ask] high-risk question unanswered after %s; refused and the run continues (task 477) turn=%s item=%s", askWait, turnID, id)
				c.sink.Emit(event.Event{
					Kind:   event.Notice,
					Level:  event.LevelWarn,
					Code:   "autopilot_ask_timeout",
					Text:   "autopilot · ask — no human answered within " + askWait.String() + "; high-risk question refused, run continues with the safe default",
					Detail: "the unattended run declines destructive/outward-facing/credential actions instead of deciding them; it keeps working on the rest of the goal (task 477)",
				})
				answers := autopilotAskTimeoutRefusalAnswers(questions, askWait)
				// tl2081 (AC1.2): the conservative timeout branch decided —
				// distinguishable from the 806 auto-decide by this id.
				c.recordAskApprovalDecided(askMailID, AskDeciderAutopilotTimeoutRefusal)
				// Task 544: the timeout refusal is a host auto-answer, so a
				// terminal stop later in the same turn can still be resumed.
				c.markTurnAskAnswered(askDecisionSummary(questions, answers))
				return answers, nil
			}
			c.sink.Emit(event.Event{
				Kind:   event.Notice,
				Level:  event.LevelWarn,
				Text:   "autopilot · ask — refused: high-risk question unanswered after " + askWait.String(),
				Detail: "the unattended run stopped instead of deciding destructive/outward-facing/credential actions for the user",
			})
			c.expirePendingCard(id)
			// tl2081 (AC1.2): the terminal-stop branch is its own decider — the
			// run stopped instead of answering, distinguishable from the 477
			// refusal answer.
			c.recordAskApprovalDecided(askMailID, AskDeciderAutopilotTimeoutStop)
			return nil, ErrAutopilotAskUnanswered
		case <-waitCtx.Done():
			c.cancelOwnedPrompt(id)
			c.expirePendingCardErr(id, waitCtx.Err())
			// tl2081: the ask died undecided — record it so the entry leaves
			// 待我审 honestly instead of hanging forever.
			c.recordAskApprovalDecided(askMailID, AskDeciderCancelled)
			return nil, waitCtx.Err()
		case <-reattachCh:
			// 任务178（打开后才计时）: the session was reopened with this panel back
			// on screen — give the high-risk wait a fresh window from the
			// re-presentation, draining a concurrently-fired expiry first (same
			// Timer.Reset dance as the timer cases above). Attended asks have no
			// timer (askTimer == nil) and simply keep waiting for the user.
			// tl1408: a held takeover keeps the window parked — a re-presented
			// panel must not secretly restart what the user believes is
			// suspended; only their release re-arms it.
			if askTimer == nil {
				continue
			}
			if takeoverHeld {
				log.Printf("[ask-panel] high-risk ask re-presented while takeover held; the parked window stays suspended (tl1408) turn=%s item=%s", turnID, id)
				continue
			}
			if !askTimer.Stop() {
				select {
				case <-askTimer.C:
				default:
				}
			}
			askTimer.Reset(askWait)
			log.Printf("[ask-panel] ask re-presented after session reopen; high-risk wait re-armed for %s (task 178) turn=%s item=%s", askWait, turnID, id)
		}
	}
}

// NotifyAskInteraction reports that the user started operating the ask panel
// for a pending ask (a selection or a typed edit; task 806 要素①). For a
// reversible ask under autopilot it stops the auto-decide timer so the run
// cannot take the decision away mid-choice; every other prompt class consumes
// it as a no-op, which is why callers may fire it for any ask ID without
// knowing the risk tier. Unknown/expired IDs are ignored.
func (c *Controller) NotifyAskInteraction(id string) {
	if c == nil || id == "" {
		return
	}
	c.approval.notifyAskInteraction(id)
}

// NotifyAskActivity reports that the user's pointer is moving over the ask
// panel (mousemove on the panel area; task 844). This is deliberately weaker
// than NotifyAskInteraction: hover says "the user is reading", not "the user
// is choosing", so for a reversible ask under autopilot it resets the
// auto-decide window instead of stopping the timer. The resets are bounded by
// the controller's absolute hover budget (askAutoDecideHoverFactor × the ask
// wait), after which the original expiry semantics fire — a continuous
// hover defers the decision at most a few windows, never forever. Every other
// prompt class consumes the signal as a no-op; unknown/expired IDs are
// ignored.
func (c *Controller) NotifyAskActivity(id string) {
	if c == nil || id == "" {
		return
	}
	c.approval.notifyAskActivity(id)
}

// NotifyAskTakeover applies the task-849 panel takeover toggle for a pending
// ask: taking=true parks the reversible ask's auto-decide timer and its
// absolute hover budget outright, and since tl1408 the autopilot high-risk
// window as well — the user explicitly declared themselves present, so the
// ask waits indefinitely no matter how long they think — and taking=false
// releases the takeover, re-arming a fresh window (and a fresh budget on the
// reversible tier). This is deliberately stronger than NotifyAskActivity:
// hover is the weak "the user is reading" signal, takeover is the explicit
// "the user is here" declaration. Reports whether a timed ask actually
// consumed the toggle — false is the expected answer for every other prompt
// class (attended asks have no timer to park; the 109 B4 safety valve on
// high-risk asks stays real whenever nobody has taken over), which is why
// callers may fire it for any ask ID without knowing the risk tier.
// Unknown/expired IDs are ignored.
func (c *Controller) NotifyAskTakeover(id string, taking bool) bool {
	if c == nil || id == "" {
		return false
	}
	return c.approval.notifyAskTakeover(id, taking)
}

// NotifyAskReattached (任务178) reports that the session was reopened and this
// pending ask's panel is back on screen: every timed wait — the reversible
// auto-decide window and its hover budget, the high-risk autopilot window —
// re-arms a fresh window from this moment (打开后才计时), so a tab closed into
// the background never spends an answer window the user never saw. Attended
// asks have no timer and consume the signal as a no-op, which is why the
// desktop attach hook may fire it for any ask ID without gating on risk tier.
// One re-arm per delivered signal (buffered slot, non-blocking send); unknown
// or expired IDs are ignored.
func (c *Controller) NotifyAskReattached(id string) {
	if c == nil || id == "" {
		return
	}
	c.approval.notifyAskReattached(id)
}

// SetExplicitAskGranted sets the task-806b explicit ask grant: the user's
// standing instruction that this session must ask them instead of deciding
// alone. While set, a reversible ask under autopilot waits attended — panel
// surfaced, no auto-decide timer, no hover budget — outranking the 806 expiry
// and the 844 budget alike; the high-risk tier is untouched either way. The
// grant is session-scoped and sticks until cleared. This is the gate-side
// entry the grant signal source (the 806 report's P4) calls once wired; like
// the 844 bridge entries the semantics are ready before the source lands.
func (c *Controller) SetExplicitAskGranted(granted bool) {
	if c == nil {
		return
	}
	c.explicitAskGranted.Store(granted)
}

// ExplicitAskGranted reports whether the task-806b explicit ask grant is
// currently set on this session.
func (c *Controller) ExplicitAskGranted() bool {
	return c != nil && c.explicitAskGranted.Load()
}

// AnswerQuestion resolves a pending AskRequest by ID with the user's selections.
// Unknown/expired IDs are ignored.
func (c *Controller) AnswerQuestion(id string, answers []event.AskAnswer) {
	_ = c.AnswerQuestionChecked(id, answers)
}

// AnswerQuestionChecked persists the prompt transition before releasing the
// agent loop. A failed ledger write leaves the prompt pending and retryable.
func (c *Controller) AnswerQuestionChecked(id string, answers []event.AskAnswer) error {
	defer c.refreshRuntimeState(event.Event{})
	c.promptResolveMu.Lock()
	defer c.promptResolveMu.Unlock()
	return c.answerQuestionCheckedLocked(id, answers)
}

func (c *Controller) answerQuestionCheckedLocked(id string, answers []event.AskAnswer) error {
	pending, ok, err := c.approval.resolveAskAfter(id, func(p pendingAsk) error {
		return c.emitTurnEventChecked(event.Event{Kind: event.PromptAnswered, ItemID: id, Status: event.TurnInProgress})
	})
	if err != nil {
		return err
	}
	if ok {
		c.promptOwner.Remove(id)
		// An answer batch with no selections is the explicit "skip and continue
		// chat" path. End the current turn instead of feeding a prose dismissal
		// back to the model and trusting it not to ask again (#6869).
		hasSelection := askAnswersHaveSelection(answers)
		// 任务 408: the durable card closes with the decision (批完 answered /
		// dismissed) — the resumed run below is the 断点续跑, no restart.
		if hasSelection {
			c.settlePendingCard(id, pendingcards.StateResolved, "answered")
		} else {
			c.settlePendingCard(id, pendingcards.StateResolved, "dismissed")
		}
		if !hasSelection {
			c.mu.Lock()
			activeTurn := c.cancel != nil
			c.mu.Unlock()
			if activeTurn {
				c.cancelLocked()
				return nil
			}
		}
		c.recordAskDecisionReceipt(id, pending, answers)
		if hasSelection {
			// Task 544: a human answer counts as an answered ask of the
			// running turn, so a terminal stop right after it can be resumed.
			c.markTurnAskAnswered(askDecisionSummary(pending.questions, answers))
		}
		pending.reply <- answers // buffered, never blocks
	}
	return nil
}

func (c *Controller) recordAskDecisionReceipt(id string, pending pendingAsk, answers []event.AskAnswer) {
	if c == nil || c.executor == nil {
		return
	}
	receipt := &provider.DecisionReceipt{
		ID:      id,
		Kind:    "ask",
		Subject: clipUTF8(askDecisionSummary(pending.questions, answers), 240),
		Outcome: "answered",
	}
	c.executor.Session().AddDecisionReceipt(receipt)
	c.sink.Emit(event.Event{
		Kind:            event.Notice,
		Code:            event.NoticeCodeDecisionReceipt,
		Level:           event.LevelInfo,
		Text:            "Decision recorded: answered",
		DecisionReceipt: receipt,
	})
}

// addAskDecisionReceipt (任务925) persists an ask decision into the session's
// durable decision trail WITHOUT an extra live notice: the auto-answer path's
// own auto-decide notice is the single live card, and reopening the session
// replays this receipt from history — the same attachment recordAskDecisionReceipt
// writes, minus its "Decision recorded" event. Outcome names the path
// ("answered" = the user, "auto_answered" = the host answered for them) so a
// later audit can tell the two apart.
func (c *Controller) addAskDecisionReceipt(id, subject, outcome string) {
	if c == nil || c.executor == nil {
		return
	}
	c.executor.Session().AddDecisionReceipt(&provider.DecisionReceipt{
		ID:      id,
		Kind:    "ask",
		Subject: subject,
		Outcome: outcome,
	})
}

func askAnswersHaveSelection(answers []event.AskAnswer) bool {
	for _, answer := range answers {
		if len(answer.Selected) > 0 {
			return true
		}
	}
	return false
}

// ReplayPendingPrompts re-emits the ApprovalRequest / AskRequest event for every
// prompt currently blocking the run loop. A frontend that reconnected or reloaded
// after the original event has no way to rebuild its approval/ask modal otherwise,
// so the blocked gate goroutine stays stuck forever while the session shows a
// "waiting" status with no actionable prompt. promptMu serialises Ask and
// requestApproval, so in practice at most one prompt is outstanding; the loops
// stay general so a future concurrent prompt would still replay correctly.
func (c *Controller) ReplayPendingPrompts() {
	c.approval.promptEmitMu.Lock()
	noApprovals := c.replayPendingPromptsTo(c.sink)
	c.approval.promptEmitMu.Unlock()
	if noApprovals {
		// Retained compatibility hook; live Auto Guard cards are ordinary approvals.
		c.ReplayUnresolvedRecoveries()
	}
}

// ReplayPendingPromptsTo re-emits pending prompts to one frontend sink. Serve
// uses this for a newly attached SSE client so existing browsers do not receive
// duplicate approval/ask cards when another client reconnects.
func (c *Controller) ReplayPendingPromptsTo(sink event.Sink) {
	c.approval.promptEmitMu.Lock()
	defer c.approval.promptEmitMu.Unlock()
	c.replayPendingPromptsTo(sink)
}

// ReplayPendingPromptsWith performs an SSE connection handoff while prompt
// registration and emission are paused. The factory must subscribe the new
// client and return a sink that targets it; this closes the attach race where
// the original prompt could otherwise land between Subscribe and replay.
func (c *Controller) ReplayPendingPromptsWith(sinkFactory func() event.Sink) {
	if sinkFactory == nil {
		return
	}
	c.approval.promptEmitMu.Lock()
	defer c.approval.promptEmitMu.Unlock()
	c.replayPendingPromptsTo(sinkFactory())
}

func (c *Controller) replayPendingPromptsTo(sink event.Sink) bool {
	approvals, asks := c.approval.snapshotPrompts()
	interactions := c.approval.snapshotMCPInteractions()
	c.emitPendingPrompts(sink, approvals, asks, interactions)
	return len(approvals) == 0
}

func (c *Controller) emitPendingPrompts(sink event.Sink, approvals []event.Approval, asks []event.Ask, interactions []event.MCPInteraction) {
	if sink == nil {
		return
	}
	for _, a := range approvals {
		if identity, ok := c.promptOwner.Identity(a.ID); ok {
			a.TurnID = identity.TurnID
		}
		sink.Emit(c.approvalRequestEvent(a))
	}
	for _, a := range asks {
		if identity, ok := c.promptOwner.Identity(a.ID); ok {
			a.TurnID = identity.TurnID
		}
		sink.Emit(event.Event{Kind: event.AskRequest, TurnID: a.TurnID, ItemID: a.ID, Ask: a})
	}
	for _, i := range interactions {
		if identity, ok := c.promptOwner.Identity(i.ID); ok {
			i.TurnID = identity.TurnID
		}
		sink.Emit(event.Event{Kind: event.MCPInteractionRequest, TurnID: i.TurnID, ItemID: i.ID, MCPInteraction: i})
	}
}

// SetPlanMode flips the executor's plan-first workflow flag without touching the
// cache-stable system/tool prefix, and remembers the state so Compose can prepend
// the plan-mode marker to outgoing user turns.
func (c *Controller) SetPlanMode(v bool) {
	c.applyPlanMode(v)
}

// SetStandardContinuation (task 1070) mirrors the lab switch
// standard_continuation into this session: when on, every Standard turn is
// tagged ContinuationStandardFlow so the bounded host-continuation helpers
// (executor-handoff nudge, Standard todo continuation, stalled-intent repair,
// todo-progress nudge) become reachable. The agent side still requires its own
// boot snapshot, so an off snapshot keeps the pre-1070 behaviour no matter
// what this flag says. The next run applies it.
func (c *Controller) SetStandardContinuation(v bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.sessionSettings.standardContinuation = v
	c.mu.Unlock()
}

// SetGoalTokenBudget (tl1835) mirrors a confirmed goal budget into this
// session: the desktop confirm dialog persists the config key AND calls this
// so the goal activated right after the dialog runs under the new ceiling
// without a restart. Two independent critical sections (controller field +
// goal machine) — no nesting, no lock-ordering hazard. Semantics identical to
// the boot-time Options.GoalTokenBudget (raw tokens; 0 = unset, which lets a
// heartbeat loop fall back to the tl1312 default ceiling again).
func (c *Controller) SetGoalTokenBudget(tokens int) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.goalTokenBudget = tokens
	c.mu.Unlock()
	c.goals.setTokenBudget(tokens)
}

// StandardContinuation reports the task-1070 Standard-flow continuation gate
// mirrored from the lab switch.
func (c *Controller) StandardContinuation() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionSettings.standardContinuation
}

// SetInterruptedAutoResume (tl 1105) mirrors the lab switch
// interrupted_auto_resume into this session: when on, a turn that stops with
// a genuine outcome-unknown interruption gets exactly ONE host continuation
// turn carrying the already-persisted bounded recovery summary. Off (the
// default) keeps the pre-1105 idle stop byte-for-byte.
func (c *Controller) SetInterruptedAutoResume(v bool) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.interruptedAutoResume = v
	c.sessionSettings.interruptedAutoResume = v
	c.mu.Unlock()
}

// InterruptedAutoResume reports the tl-1105 interrupted-turn auto-resume gate.
func (c *Controller) InterruptedAutoResume() bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// Read the boot-mirrored field first: New() seeds Controller.interruptedAutoResume
	// from Options (the boot path), while Set* writes both. A reader that only
	// consulted sessionSettings would see the off zero-value even when boot
	// turned the switch on — the 2026-10-24 返修 trap (TestInterruptedAutoResumeBootsFromOptions).
	if c.interruptedAutoResume {
		return true
	}
	return c.sessionSettings.interruptedAutoResume
}

// SetAgentPreset writes the role through to the session quality floor:
// delivery/deliver/quality set the delivery floor, everything valid folds to
// standard, unknown values are ignored for compat. It never rebuilds the
// agent and never changes tool schemas.
func (c *Controller) SetAgentPreset(preset string) {
	if c == nil {
		return
	}
	if p, err := agentpreset.Normalize(preset); err == nil {
		_ = c.SetQualityFloor(string(p))
	}
}

// AgentPreset returns the session role label derived from the quality floor.
func (c *Controller) AgentPreset() string {
	if c.QualityFloor() == QualityFloorDelivery {
		return string(agentpreset.Delivery)
	}
	return string(agentpreset.Standard)
}

func (c *Controller) applyPlanMode(v bool) {
	c.mu.Lock()
	c.sessionSettings.planMode = v
	c.mu.Unlock()
	if setter, ok := c.runner.(interface{ SetPlanMode(bool) }); ok {
		setter.SetPlanMode(v)
		return
	}
	if c.executor != nil {
		c.executor.SetPlanMode(v)
	}
}

// SetResponseLanguage updates the final-answer language preference for
// subsequent turns.
func (c *Controller) SetResponseLanguage(lang string) {
	mode := config.NormalizeLanguage(lang)
	c.mu.Lock()
	c.responseLanguage = mode
	c.mu.Unlock()
	if setter, ok := c.runner.(interface{ SetResponseLanguage(string) }); ok {
		setter.SetResponseLanguage(mode)
	} else if c.executor != nil {
		c.executor.SetResponseLanguage(mode)
	}
}

// SetReasoningLanguage updates the visible reasoning language preference for
// subsequent turns.
func (c *Controller) SetReasoningLanguage(lang string) {
	mode := config.NormalizeReasoningLanguage(lang)
	c.mu.Lock()
	c.reasoningLanguage = mode
	c.mu.Unlock()
	if setter, ok := c.runner.(interface{ SetReasoningLanguage(string) }); ok {
		setter.SetReasoningLanguage(mode)
	} else if c.executor != nil {
		c.executor.SetReasoningLanguage(mode)
	}
}

// PlanMode reports whether outgoing turns currently receive the plan-mode
// marker.
func (c *Controller) PlanMode() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionSettings.planMode
}

// GoalStrict enables or disables strict goal mode. Since the structured
// protocol, every complete claim is validated against host readiness and an
// incomplete-todo intercept can never be overridden, so the flag is persisted
// for compatibility with older frontends but no longer changes FSM behavior.
func (c *Controller) GoalStrict(strict bool) {
	path, data, ok := c.goals.setStrict(strict, c.goalTodos())
	c.persistGoalState(path, data, ok)
}

// SetGoal stores a session-scoped active goal. Compose injects it into outgoing
// user turns, not the system prompt or tool schema, so it does not disturb the
// cache-stable prefix.
func (c *Controller) SetGoal(goal string) {
	c.SetGoalWithResearchMode(goal, GoalResearchAuto)
}

// SetGoalDurable updates the Goal only when its sidecar can be replaced
// atomically.
func (c *Controller) SetGoalDurable(goal string) error {
	wasActive := c.goals.active()
	snapshot := c.goals.capture()
	legacySnapshot, hadLegacySnapshot := c.legacyRestoreSnapshot()
	resolved, setup := c.resolveGoalText(goal, GoalResearchAuto)
	var path string
	var data []byte
	var persist bool
	if setup.blockReason != "" {
		path, data, persist = c.goals.setLegacyArchiveBlockedWithTaskID(resolved, setup.budgetClass, setup.blockReason, setup.legacyTaskID, c.goalTodos())
		c.replaceLegacyRestore(legacyGoalRestore{taskID: setup.legacyTaskID, epoch: c.goals.continuationToken(), explicit: setup.explicit})
	} else {
		path, data, persist = c.goals.set(resolved, setup.budgetClass, c.goalTodos())
		c.replaceLegacyRestore(legacyGoalRestore{})
	}
	if persist {
		if err := c.goals.writeStateErr(path, data); err != nil {
			c.goals.restore(snapshot)
			if hadLegacySnapshot {
				legacySnapshot.epoch = c.goals.continuationToken()
				c.replaceLegacyRestore(legacySnapshot)
			} else {
				c.replaceLegacyRestore(legacyGoalRestore{})
			}
			return err
		}
	}
	if setup.notice != "" {
		c.notice(setup.notice)
	}
	if setup.blockReason != "" {
		c.notice("legacy research archive resume failed: " + setup.blockReason)
	}
	if wasActive && strings.TrimSpace(resolved) == "" {
		c.noticeGoalCleared()
	}
	return nil
}

func (c *Controller) SetGoalWithResearchMode(goal string, researchMode GoalResearchMode) {
	wasActive := c.goals.active()
	resolved, setup := c.resolveGoalText(goal, researchMode)
	if setup.notice != "" {
		c.notice(setup.notice)
	}
	var path string
	var data []byte
	var ok bool
	if setup.blockReason != "" {
		path, data, ok = c.goals.setLegacyArchiveBlockedWithTaskID(resolved, setup.budgetClass, setup.blockReason, setup.legacyTaskID, c.goalTodos())
		c.replaceLegacyRestore(legacyGoalRestore{taskID: setup.legacyTaskID, epoch: c.goals.continuationToken(), explicit: setup.explicit})
		c.notice("legacy research archive resume failed: " + setup.blockReason)
	} else {
		path, data, ok = c.goals.set(resolved, setup.budgetClass, c.goalTodos())
		c.replaceLegacyRestore(legacyGoalRestore{})
	}
	c.persistGoalState(path, data, ok)
	if wasActive && strings.TrimSpace(resolved) == "" {
		c.noticeGoalCleared()
	}
}

// goalSetSetup is the resolved objective and budget class after archive lookup.
type goalSetSetup struct {
	budgetClass  string
	notice       string
	blockReason  string
	legacyTaskID string
	explicit     bool
}

func (c *Controller) resolveGoalText(goal string, researchMode GoalResearchMode) (string, goalSetSetup) {
	setup := goalSetSetup{budgetClass: budgetClassForLegacyMode(goal, researchMode)}
	legacy := c.prepareLegacyResearchTask(goal)
	if !legacy.explicit {
		return goal, setup
	}
	setup.notice, setup.blockReason, setup.legacyTaskID, setup.explicit = legacy.notice, legacy.blockReason, legacy.taskID, legacy.explicit
	if legacy.blockReason != "" {
		return goal, setup
	}
	setup.budgetClass = budgetClassResearch
	return legacy.goal, setup
}

// ResumeGoal re-enters a recoverable blocked/stopped Goal without resetting its
// delivery evidence scope or accumulated usage statistics.
func (c *Controller) ResumeGoal() bool {
	if handled, resumed := c.retryBlockedLegacyGoal(); handled {
		return resumed
	}
	spentBudget := c.goals.runtimeView().StopCause == stopCauseBudgetSpend
	path, data, persist, resumed := c.goals.resume(c.goalTodos())
	if !resumed {
		return false
	}
	c.persistGoalState(path, data, persist)
	if c.executor != nil {
		if spentBudget {
			c.executor.ResetTaskBudget()
		}
		c.executor.RestoreDeliveryCheckpoint(c.goals.deliveryState())
	}
	return true
}

// PauseGoal suspends a running Goal without losing its todo list, Delivery
// checkpoint, or runtime history; ResumeGoal restores it. Returns false when no
// running Goal exists.
func (c *Controller) PauseGoal() bool {
	if !c.goals.active() {
		return false
	}
	path, data, ok := c.goals.pauseFor(stopCauseManual, i18n.M.GoalPausedReason, c.goalTodos())
	c.persistGoalState(path, data, ok)
	c.emitGoalNotice(event.NoticeCodeGoalPaused, event.LevelInfo, i18n.M.GoalPaused,
		goalNoticeDetail(stopCauseManual, GoalStatusBlocked, ""))
	c.traceGoalNotice(slog.LevelInfo, event.NoticeCodeGoalPaused, stopCauseManual, GoalStatusBlocked)
	return true
}

// GoalRuntime returns the active Goal's usage/runtime summary for frontends.
func (c *Controller) GoalRuntime() GoalRuntimeView {
	return c.goals.runtimeView()
}

// goalEvaluatorEvidence assembles the bounded evaluator's evidence: the goal
// contract, the current assistant final, a todo/readiness summary,
// turn/budget state, and the last
// continuation reason. Every field is treated as untrusted by the evaluator.
func (c *Controller) goalEvaluatorEvidence() goaleval.GoalEvidence {
	goal, _ := c.goals.snapshot()
	ev := goaleval.GoalEvidence{
		GoalContract:           goal,
		LastContinuationReason: c.goals.lastContinuationReasonText(),
	}
	if c.executor != nil {
		ev.AssistantFinal = lastAssistantText(c.History())
		todos := c.goalTodos()
		incomplete := 0
		for _, t := range todos {
			if t.Status != "completed" {
				incomplete++
			}
		}
		rr := c.executor.ReadinessResult()
		readinessText := "ready"
		if rr.Reason != "" {
			readinessText = rr.Reason
		}
		ev.TodoSummary = fmt.Sprintf("todos: %d total, %d incomplete; delivery readiness: %s", len(todos), incomplete, readinessText)
	}
	ev.TurnStatus = c.goals.budgetStatusText()
	return ev
}

func (c *Controller) persistGoalDeliveryCheckpoint() {
	if c.executor == nil {
		return
	}
	checkpoint := c.executor.DeliveryCheckpoint()
	path, data, ok := c.goals.setDeliveryCheckpoint(checkpoint, c.goalTodos())
	c.persistGoalState(path, data, ok)
}

func (c *Controller) ClearGoal() {
	c.SetGoal("")
}

func (c *Controller) Goal() string {
	return c.goals.goalText()
}

func (c *Controller) GoalStatus() string {
	return c.goals.statusForDisplay()
}

// Compact runs one compaction pass on the executor's session on demand.
// instructions is optional `/compact <focus>` guidance steering what to keep.
func (c *Controller) Compact(ctx context.Context, instructions string) error {
	return c.CompactForTrigger(ctx, instructions, agent.CompactionTriggerManual)
}

// CompactForTrigger is Compact with an explicit entry label (tl1719 压缩入口
// 归一化): the user-facing surfaces — desktop button (ui), slash /compact
// (slash), serve POST /compact (serve) — name themselves so the core's events
// and receipt attribute the pass to the exact entry. Labels outside the manual
// family normalize to manual; the fold behavior is identical for every label
// in the family (agent.IsManualClassTrigger branches).
//
// tl1723 持久化收口: a successful fold persists the session right here via
// SnapshotRewrite (the intentional-history-rewrite save, same face rewind
// uses) — one persistence closure for every manual-family entry instead of
// the slash/serve surfaces each rolling their own post-compact save and the
// ui / cold-cache surfaces relying on the next autosave tick. The call runs
// inside the rotation gate (same fold NewSession snapshots in), so by the
// time the gate releases the disk already holds the folded transcript. A
// persistence failure only warns: the fold itself took effect in memory and
// NeedsRewriteSave pins every later save path to the rewrite form.
func (c *Controller) CompactForTrigger(ctx context.Context, instructions, trigger string) error {
	if c.executor == nil {
		return nil
	}
	// The rotation gate keeps a turn from starting while a manual compaction is
	// building and installing a new model-visible projection.
	if err := c.beginRotation(); err != nil {
		if errors.Is(err, errTurnRunningRotation) {
			return fmt.Errorf("cannot compact while a turn is running")
		}
		return err
	}
	defer c.endRotation()
	if err := c.executor.CompactNowWithTrigger(ctx, instructions, trigger); err != nil {
		return err
	}
	// tl1723: the unified persistence closure. Same warn-only contract the
	// slash surface carried pre-tl1723 — a failed save must not fail the
	// compaction, the autosave tick still owes the rewrite.
	if err := c.SnapshotRewrite(); err != nil {
		slog.Warn("controller: snapshot after compact", "err", err)
	}
	return nil
}

// ExtractHighlightsToNewSession was removed: compaction now falls back to the
// chunked extract strategy in place (see agent.chunkedFoldSummary), so one
// /compact command covers over-length sessions without a session rotation.

// maybeSessionStart fires the SessionStart hook exactly once per session, lazily
// on the first turn — by then the sink/notify is wired, and a resumed session
// fires it too (its first post-resume turn).
func (c *Controller) maybeSessionStart(ctx context.Context) {
	c.hooks.SetSessionID(c.parentSessionID())
	c.mu.Lock()
	if c.startedOnce {
		c.mu.Unlock()
		return
	}
	c.startedOnce = true
	c.mu.Unlock()
	c.enqueueHookContexts(c.hooks.SessionStart(ctx))
	c.extensionSessionEvent(extension.PointSessionStart, dispatch.PhaseStart, c.SessionPath())
}

// NewSession snapshots the current conversation, rotates to a fresh file, and
// resets the executor to a clean session carrying the same base system prompt.
// Session-owned pinned context intentionally starts empty. It ends the old
// session and starts the new one for lifecycle hooks.
func (c *Controller) NewSession() error {
	if c.executor == nil {
		return nil
	}
	// Claim the rotation gate for the whole snapshot-then-swap sequence. A bare
	// `if c.running` check released before Snapshot() left a window where a turn
	// could start during the snapshot and then have its live session replaced by
	// the SetSession below. Submit ("/new") and the bot gateway call this
	// asynchronously, so the gate is load-bearing, not defensive.
	if err := c.beginRotation(); err != nil {
		return err
	}
	defer c.endRotation()
	// Retire asynchronous recovery writes before Snapshot publishes the final
	// old-session checkpoint. Otherwise an earlier write can outlive the path
	// rotation (or process teardown) and race cleanup of the old session.
	oldPath := c.SessionPath()
	c.flushRecoveryPersistence(oldPath)
	// 任务 710: uncoalesced on purpose. This snapshot is the old session's
	// final checkpoint before the path rotates away — a gate skip here would
	// strand the freshest tail on a path nothing will ever save again.
	if err := c.snapshot(false, false, false); err != nil {
		return err
	}
	// session.rotate: the session_policy owner rules on the rotation before
	// anything is torn down, so its failure (required-class) aborts the
	// rotation cleanly. SessionPath is the file being rotated away from; the
	// fresh path arrives with the session.start event below.
	if err := c.extensionSessionPhase(context.Background(), extension.PointSessionRotate, dispatch.PhaseRotate, oldPath); err != nil {
		return err
	}
	c.hooks.SessionEnd(context.Background(), "clear")
	c.extensionSessionEvent(extension.PointSessionEnd, dispatch.PhaseEnd, oldPath)
	freshPath := oldPath
	if c.sessionDir != "" {
		freshPath = agent.NewSessionPath(c.sessionDir, c.activeLabel())
	}
	// tl-1194: /new must serve the LATEST instruction files and memory, not the
	// boot-time base copy — same refresh contract as the post-compaction
	// rebuild (freshSessionBasePrompt falls back to the boot copy unwired).
	freshSession := agent.NewSession(c.freshSessionBasePrompt())
	commitTransition, err := c.prepareSessionTransition(freshPath, "new", freshSession)
	if err != nil {
		return fmt.Errorf("bind new session: %w", err)
	}
	// Hold snapshotMu across the swap so an in-flight save cannot pair the old
	// path with the fresh session (or the fresh path with the old session).
	c.snapshotMu.Lock()
	commitTransition.publish()
	c.bindExecutorProjection(c.SessionPath(), false)
	if c.guardianSess != nil {
		c.guardianSess.Reset()
	}
	c.ResetPlannerSession()
	c.rebindCheckpoints(freshPath)
	c.resetRecoveryForNewSession(freshPath)
	c.rotateSessionTemp()
	c.snapshotMu.Unlock()
	// Old session keeps its inbox (paused); the fresh session starts empty.
	c.pauseInboxOnRotate()
	c.rebindInbox()
	c.rebindReminders()
	// A new session starts with no active goal: without this, a running goal's
	// text kept injecting into the fresh session's first turns. The old
	// session's goal-state sidecar was persisted before the rotation and stays
	// intact, so resuming it restores its goal; the cleared state below lands
	// on the NEW path (rebindCheckpoints just moved it).
	c.ClearGoal()
	c.mu.Lock()
	c.startedOnce = true // NewSession fires SessionStart itself; don't re-fire on the next turn
	c.mu.Unlock()
	c.hooks.SetSessionID(c.parentSessionID())
	c.enqueueHookContexts(c.hooks.SessionStart(context.Background(), "clear"))
	c.extensionSessionEvent(extension.PointSessionStart, dispatch.PhaseStart, c.SessionPath())
	c.clearSessionWriteAccess()
	if c.sessionV4 != nil {
		if ref, bindErr := c.BindFreshSessionV4(context.Background(), ""); bindErr != nil {
			logSessionV4Bridge(bindErr, "new-session-bind", c.SessionPath())
		} else {
			slog.Info("session v4 experiment: fresh session bound", "sessionID", ref.SessionID, "path", c.SessionPath())
		}
	}
	return nil
}

// ClearSession discards the current conversation without preserving it in
// resume/history, then rotates to a clean session carrying the same base system
// prompt and no pinned context.
func (c *Controller) ClearSession() error {
	if c.executor == nil {
		return nil
	}
	// Same rotation gate as NewSession: hold it across the whole
	// destroy-then-swap so a turn cannot start during the sequence and have its
	// live session replaced.
	if err := c.beginRotation(); err != nil {
		if errors.Is(err, errTurnRunningRotation) {
			return fmt.Errorf("cannot clear while a turn is running: %w", err)
		}
		return err
	}
	defer c.endRotation()
	c.mu.Lock()
	oldPath := c.sessionPath
	c.mu.Unlock()
	preMarkedCleanup := c.hasUnfinishedSessionJobs(oldPath)
	if preMarkedCleanup {
		if err := agent.MarkCleanupPending(oldPath, "clear"); err != nil {
			return err
		}
	}
	// Retire the old recovery state before deleting its artifacts. Async gate
	// snapshots are path-bound, so wait for every already-scheduled old-path
	// write; otherwise one can recreate the sidecar after removeSessionArtifacts.
	c.loadRecoveryState("")
	c.flushRecoveryPersistence(oldPath)
	// session.rotate: the session_policy owner rules on the rotation before any
	// artifact is destroyed, so its failure (required-class) aborts the clear
	// with the old session fully intact. SessionPath is the file being rotated
	// away from; the fresh path arrives with the session.start event below.
	if err := c.extensionSessionPhase(context.Background(), extension.PointSessionRotate, dispatch.PhaseRotate, oldPath); err != nil {
		return err
	}
	// Hold snapshotMu from artifact removal through the swap: a save slipping
	// in between would resurrect the just-removed transcript, and one that
	// overlapped the swap could pair the old path with the fresh session.
	c.snapshotMu.Lock()
	destroy := c.BeginDestroySession(oldPath)
	if !destroy.Async {
		if err := removeSessionArtifacts(oldPath); err != nil {
			destroy.Finish()
			c.snapshotMu.Unlock()
			return err
		}
		destroy.Finish()
	}
	freshPath := oldPath
	if c.sessionDir != "" {
		freshPath = agent.NewSessionPath(c.sessionDir, c.activeLabel())
	}
	// tl-1194: /clear refreshes the base from the latest on-disk memory, same
	// contract as /new (freshSessionBasePrompt; extension-owned base passes
	// through untouched).
	freshSession := agent.NewSession(c.freshSessionBasePrompt())
	commitTransition, err := c.prepareSessionTransition(freshPath, "clear", freshSession)
	if err != nil {
		if destroy.Async {
			destroy.Finish()
		}
		c.snapshotMu.Unlock()
		return fmt.Errorf("bind cleared session: %w", err)
	}
	c.hooks.SessionEnd(context.Background(), "clear")
	c.extensionSessionEvent(extension.PointSessionEnd, dispatch.PhaseEnd, oldPath)
	commitTransition.publish()
	c.bindExecutorProjection(c.SessionPath(), false)
	if c.guardianSess != nil {
		c.guardianSess.Reset()
	}
	c.ResetPlannerSession()
	c.rebindCheckpoints(freshPath)
	c.resetRecoveryForNewSession(freshPath)
	c.rotateSessionTemp()
	c.snapshotMu.Unlock()
	c.rebindInbox()
	c.rebindReminders()
	// Same contract as NewSession: the fresh session starts with no active goal.
	c.ClearGoal()
	c.mu.Lock()
	c.startedOnce = true
	c.mu.Unlock()
	c.hooks.SetSessionID(c.parentSessionID())
	c.enqueueHookContexts(c.hooks.SessionStart(context.Background(), "clear"))
	c.extensionSessionEvent(extension.PointSessionStart, dispatch.PhaseStart, c.SessionPath())
	c.clearSessionWriteAccess()
	if c.sessionV4 != nil {
		if _, bindErr := c.BindFreshSessionV4(context.Background(), ""); bindErr != nil {
			logSessionV4Bridge(bindErr, "clear-session-bind", c.SessionPath())
		}
	}
	if destroy.Async {
		go func() {
			result := destroy.Wait()
			if result.HasTimedOut() && destroy.WaitAll != nil {
				if err := agent.MarkCleanupPending(oldPath, "clear"); err != nil {
					c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "mark cleanup pending failed: " + err.Error()})
				}
				destroy.WaitAll()
			}
			if err := removeSessionArtifacts(oldPath); err != nil {
				c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "clear session cleanup failed: " + err.Error()})
			}
			destroy.Finish()
		}()
	}
	return nil
}

func (c *Controller) hasUnfinishedSessionJobs(sessionPath string) bool {
	if c.jobs == nil {
		return false
	}
	return c.jobs.HasUnfinishedForSession(agent.BranchID(sessionPath))
}

func removeSessionArtifacts(path string) error {
	if path == "" {
		return nil
	}
	if err := jobs.RemoveArtifacts(path); err != nil {
		return err
	}
	remove := []string{path}
	// Sidecars include the event log — the authoritative transcript. Leaving
	// it behind would both leak the cleared conversation and let LoadSession
	// resurrect it on the recycled path. The guardian transcript saves through
	// the same session layer, so its sidecars are swept too.
	remove = append(remove, store.SessionSidecarFiles(path)...)
	remove = append(remove, guardian.PathFor(path), guardian.CursorPathFor(path))
	remove = append(remove, store.SessionSidecarFiles(guardian.PathFor(path))...)
	for _, p := range remove {
		if p == "" {
			continue
		}
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := sessioninbox.RemoveDir(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	if dir := ckptDir(path); dir != "" {
		if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := agent.DeleteSubagentsByParent(filepath.Dir(path), agent.BranchID(path)); err != nil {
		return err
	}
	if err := agent.ClearCleanupPending(path); err != nil {
		return err
	}
	return nil
}

// RemoveSessionArtifacts removes a transcript and every durable artifact owned
// by it. Remote runtimes use this when a newly-created fork fails before it can
// be registered as a live session.
func RemoveSessionArtifacts(path string) error {
	return removeSessionArtifacts(path)
}

// ReconcileCleanupPending retries physical cleanup for logically removed
// sessions that were left behind by a previous process.
func ReconcileCleanupPending(dir string) error {
	return agent.ReconcileCleanupPending(dir, func(item agent.CleanupPendingInfo) error {
		return removeSessionArtifacts(item.SessionPath)
	})
}

// RewindScope selects what a Rewind restores.
type RewindScope int

const (
	RewindCode         RewindScope = iota // files only
	RewindConversation                    // message log only
	RewindBoth                            // both
)

// Checkpoints lists the session's rewind points (one per user turn), oldest first.
//
// Each Meta.Prompt is reduced to what the user typed. A checkpoint opens with
// the composed turn, so the stored prompt can carry the plan-mode marker and
// transient blocks; every consumer of this list is a label (the rewind picker,
// the desktop change list, the workbench projection) and the picker also
// restores the prompt into the composer, so composed text must not reach them.
// Stripping on read rather than only on write keeps checkpoints already on disk
// readable — they were recorded composed.
func (c *Controller) Checkpoints() []checkpoint.Meta {
	metas := c.checkpoints.list()
	for i := range metas {
		metas[i].Prompt = StripComposePrefixes(metas[i].Prompt)
	}
	return metas
}

func (c *Controller) CheckpointFileState(path string) (checkpoint.FileState, bool) {
	return c.checkpoints.fileState(path)
}

func (c *Controller) CheckpointTurnsByMessageIndex() map[int]int {
	return c.checkpoints.turnsByMessageIndex()
}

// rewindFail emits the error as a Warn notice (so a frontend that swallows the
// returned error — e.g. the desktop bridge's .catch — still shows the user why
// the rewind did nothing) and returns it.
func (c *Controller) rewindFail(err error) error {
	c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: err.Error()})
	return err
}

// Rewind is implemented in rewind.go (transactional conversation+file restore).

// SummarizeFrom and SummarizeUpTo preserve the historical turn-index API while
// changing only the model-visible context projection. The canonical transcript
// and checkpoint boundaries remain available for rewind, undo, and fork.
func (c *Controller) SummarizeFrom(ctx context.Context, turn int) error {
	return c.summarizeAt(ctx, turn, true)
}

func (c *Controller) SummarizeUpTo(ctx context.Context, turn int) error {
	return c.summarizeAt(ctx, turn, false)
}

// RewriteDraft (任务 1024) hands the composer draft to the auxiliary model
// channel. The rewrite never enters the turn: no transcript message, no main
// context, and no admission beyond the auxiliary lane's own budget. budgetKB
// carries the user's context-length tier (任务 1052).
func (c *Controller) RewriteDraft(ctx context.Context, draft, contextTail string, budgetKB int) (string, error) {
	if c.executor == nil {
		return "", errors.New("rewrite unavailable: no executor")
	}
	return c.executor.RewriteDraft(ctx, draft, contextTail, budgetKB)
}

func (c *Controller) summarizeAt(ctx context.Context, turn int, from bool) error {
	if c.executor == nil {
		return c.rewindFail(fmt.Errorf("checkpoints unavailable"))
	}
	// Hold the rotation gate from the checkpoint-boundary lookup through
	// projection installation so a turn cannot start against an intermediate
	// context view.
	if err := c.beginRotation(); err != nil {
		if errors.Is(err, errTurnRunningRotation) {
			return c.rewindFail(fmt.Errorf("cannot summarize while a turn is running"))
		}
		return c.rewindFail(err)
	}
	defer c.endRotation()
	boundary, hasBound := c.checkpoints.boundary(turn)
	if !hasBound {
		return c.rewindFail(fmt.Errorf("summarize unavailable for turn %d (resumed session)", turn))
	}
	var err error
	if from {
		err = c.executor.SummarizeFrom(ctx, boundary)
	} else {
		err = c.executor.SummarizeUpTo(ctx, boundary)
	}
	if err != nil {
		return c.rewindFail(err)
	}
	return nil
}

// Resume seeds the session from a loaded transcript and pins the active file to
// its path so auto-save keeps appending there.
//
// When the controller already has a different non-empty session path, Resume
// rotates the private temporary generation so the loaded conversation cannot
// see the previous session's temporary files. Same-path Resume (hot rebuild
// migration via AdoptHistory) keeps the generation.
func (c *Controller) Resume(s *agent.Session, path string) {
	// See snapshotMu: the swap must not interleave with an in-flight save.
	// recoverInterruptedTurn and maybeColdResumePrune snapshot on their own,
	// so they stay outside the locked section (snapshotMu is not reentrant).
	tr := beginControllerResumeTrace(path)
	msgCount := 0
	if s != nil {
		msgCount = s.Len()
	}
	defer func() {
		if s != nil {
			msgCount = s.Len()
		}
		tr.finish(msgCount)
	}()
	prevPath := c.SessionPath()
	lockStart := resumeNow()
	c.snapshotMu.Lock()
	tr.record("lock_wait", resumeNow().Sub(lockStart))
	setSessStart := resumeNow()
	if c.executor != nil {
		c.executor.SetSession(s)
		c.repairHeadlessResumedSession(s)
	}
	c.mu.Lock()
	c.sessionPath = path
	// Resume is a deliberate session-identity rebind: whatever a previous
	// detach recorded no longer applies to the new lineage (an empty path here
	// is the genuinely-pathless family, not a teardown unbind).
	c.persistenceDetached = false
	c.guardianPath = guardian.PathFor(path)
	// tl2024: carry the load-side checkpoint-drift verdict into the controller.
	// A fresh disk load with a verdict sets it; a bind to a different session
	// without one clears any previous verdict; a same-path hot rebuild with an
	// in-memory session (AdoptHistory / prompt rewrap) keeps the verdict — the
	// disk state it describes has not changed.
	if s != nil && s.CheckpointDrift() != nil {
		c.checkpointDrift = s.CheckpointDrift()
	} else if prevPath != path {
		c.checkpointDrift = nil
	}
	c.mu.Unlock()
	tr.record("set_session", resumeNow().Sub(setSessStart))
	projStart := resumeNow()
	c.bindExecutorProjection(path, true)
	tr.record("projection_sidecar", resumeNow().Sub(projStart))
	stateStart := resumeNow()
	c.ResetPlannerSession()
	c.setActiveJobSession(path)
	c.rebindCheckpoints(path)
	migPath, migData, migrated, legacy := c.goals.restoreFromState(path)
	if !c.restorePendingLegacyGoal(legacy) && migrated {
		c.persistGoalState(migPath, migData, true)
	}
	if c.executor != nil {
		c.executor.RestoreDeliveryCheckpoint(c.goals.deliveryState())
	}
	c.restoreTerminalGoalTodos(path)
	c.loadGuardianSession()
	c.loadRecoveryState(path)
	if shouldRotateSessionTempOnResume(prevPath, path) {
		c.rotateSessionTemp()
	}
	c.snapshotMu.Unlock()
	tr.record("state_restore", resumeNow().Sub(stateStart))
	if c.sessionV4 != nil && path != "" && s != nil {
		v4Start := resumeNow()
		if _, importErr := c.sessionV4.ImportLegacy(context.Background(), path); importErr != nil {
			logSessionV4Bridge(importErr, "resume-import", path)
		}
		if syncErr := c.sessionV4.SyncAgentTranscript(context.Background(), path, s.Snapshot()); syncErr != nil {
			logSessionV4Bridge(syncErr, "resume-sync", path)
		}
		tr.record("session_v4", resumeNow().Sub(v4Start))
	}
	auxStart := resumeNow()
	c.rebindInbox()
	c.rebindReminders()
	c.recoverCheckpointTransactions()
	tr.record("rebind_aux", resumeNow().Sub(auxStart))
	recStart := resumeNow()
	c.recoverInterruptedTurn(path)
	tr.record("recover_turn", resumeNow().Sub(recStart))
	// 任务 1011: recoverInterruptedTurn 已在 emitHeadEvents 里完成 head 级
	// 自愈（更长且更新链的自动切换）；这里补跑剩余判据（投影超窗的本地饮
	// 食）。开关关闭时整个函数第一行就返回——现状（只提示）零变化。
	hostStart := resumeNow()
	c.selfHealAfterResume(path)
	tr.record("host_rebuild", resumeNow().Sub(hostStart))
	postStart := resumeNow()
	c.maybeColdResumePrune(path)
	// Task 67: another Reasonix instance holds this session's write lease.
	// Saving still uses last-writer-wins + recovery fork by design; surfacing
	// the fact up front prevents the later "unmerged session version" surprise.
	// Both sides of a dual-open see this: the resuming instance here, and the
	// original holder on its next save via HeadEventForkedConcurrent.
	if path != "" && agent.SessionLeaseHeldByOtherRuntime(path) {
		notice := sessionRecoveryNotice(event.NoticeCodeSessionAlsoOpen,
			"This session is also open in another Reasonix instance. Both may save; conflicts will fork a recovery copy.")
		notice.Detail = path
		c.sink.Emit(notice)
	}
	// session.load: Resume has no failure channel, so the session_policy
	// strategy is advisory this stage — a required-class failure is surfaced
	// as a warning and the load stands. The event still carries the final
	// (possibly owner-adjusted) phase payload.
	if err := c.extensionSessionPhase(context.Background(), extension.PointSessionLoad, dispatch.PhaseLoad, path); err != nil {
		c.extensionWarn("session policy failed at session.load", err)
	}
	tr.record("post_resume", resumeNow().Sub(postStart))
}

// repairHeadlessResumedSession is the tl1407 stock heal: transcripts written
// by pre-fix builds (the self-heal fold that swallowed the identity header,
// headless fork/branch lineages) load without a leading system message.
// Restoring it here gives the first model request its identity contract back
// and lets the very next autosave persist the whole transcript — no refusal,
// no in-memory-only accumulation. Runs once per Resume, off the save cycle,
// so there is no storm surface. Caller holds snapshotMu.
func (c *Controller) repairHeadlessResumedSession(s *agent.Session) {
	if s == nil || !s.HasContent() || s.HasSystemMessage() {
		return
	}
	if s.SetLeadingSystemPromptWithReason(c.identityRepairPrompt(), "resume_headless_repair") {
		slog.Warn("controller: resumed a session with content but no system message; identity header restored",
			"label", c.Label(), "session_dir", c.SessionDir(), "message_count", s.Len())
	}
}

func shouldRotateSessionTempOnResume(prevPath, nextPath string) bool {
	prevPath = strings.TrimSpace(prevPath)
	nextPath = strings.TrimSpace(nextPath)
	if prevPath == "" || nextPath == "" {
		return false
	}
	return filepath.Clean(prevPath) != filepath.Clean(nextPath)
}

func (c *Controller) loadGuardianSession() {
	if c.guardianSess == nil {
		return
	}
	c.guardianSess.Reset()
	path := c.guardianPath
	if path == "" {
		return
	}
	if err := c.guardianSess.Load(path); err != nil && !os.IsNotExist(err) {
		slog.Warn("controller: load guardian session", "err", err)
	}
}

// ResetPlannerSession clears the planner's conversation history so the next
// plan starts fresh. In dual-model (Plan+Execute) mode, this prevents stale
// planner output from a previous session or tab from contaminating the current
// executor's handoff. Safe to call on a single-model controller (no-op).
func (c *Controller) ResetPlannerSession() {
	runner, ok := c.runner.(plannerSessionResetter)
	if ok {
		runner.ResetPlannerSession()
	}
}

// cacheColdAfter resolves how long the active provider keeps a prompt prefix
// cached. A session idle longer than this resumes against a cold cache, so a
// history rewrite at that moment costs no extra cache misses — it only shrinks
// the full-price first request. The TTL is vendor-aware: DeepSeek/unknown
// 24h (legacy default deliberately preserved), DashScope 5m, Anthropic 5m.
// Users can override per-provider
// with cache_ttl_minutes in config.toml.
func (c *Controller) cacheColdAfter() time.Duration {
	if c.testCacheColdAfter != 0 {
		if c.testCacheColdAfter == -1 {
			return 0
		}
		return c.testCacheColdAfter
	}
	// 查询路径只读：LoadForRootReadOnly 不触发配置迁移写盘（评审 #7168
	// 第 4 点）；失败时保守回退 24h（DeepSeek/未知 vendor 默认），避免
	// 把 cache TTL 过期误当成历史改写信号（resume 只记录 warm/cold/unknown）。
	cfg, err := config.LoadForRootReadOnly(c.workspaceRoot)
	if err != nil {
		return 24 * time.Hour
	}
	ref := c.activeModelRef()
	if ref == "" {
		ref = cfg.DefaultModel
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return 24 * time.Hour
	}
	return entry.EffectiveCacheTTL()
}

// Snapshot writes the executor's conversation to the active session file. No-op
// when the executor is absent or the session has never been used (no user
// interaction). Returns errNoSessionPath when there IS content but no resolved
// path, so a misconfigured deployment surfaces instead of dropping data.
// Called after every turn so a crash loses at most one in-flight prompt.
//
// 任务 710: this is the redundant-saver entry (desktop TurnDone autosave,
// action-time snapshotTab, branch/serve maintenance). When a durable snapshot
// for this path just landed, it coalesces: the durability boundaries (turn
// end, shutdown, forced rewrite) do not come through here, so the crash
// window widens by at most one snapshotSaveMinGap — the same #3772 contract
// the mid-turn ticker already accepts.
func (c *Controller) Snapshot() error {
	if c.snapshotSaveRecentlyDurable(c.SessionPath()) {
		return nil
	}
	return c.snapshot(false, false, false)
}

// SnapshotDurable is the uncoalesced Snapshot: it always attempts the write
// and is for action-time and teardown boundaries that must not lean on the
// redundancy gate — pre-mutation saves (branch/fork/delete/model rebind),
// tab close, and workspace removal. 任务 710: the gate exists for the
// TurnDone/background fan-out; anything that is about to mutate or discard
// controller state persists first, deliberately.
func (c *Controller) SnapshotDurable() error {
	return c.snapshot(false, false, false)
}

// SnapshotForShutdown performs the final session snapshot. Only when the
// compatibility file lock stays held for the full bounded wait does it fall
// back: a schema-2 log takes the unsaved tail without the lock, a schema-1
// session gets a distinct recovery branch. Other snapshot errors retain their
// normal behavior and remain visible to the caller.
func (c *Controller) SnapshotForShutdown() error {
	return c.snapshot(false, false, true)
}

// errSavePathBusy marks a non-blocking snapshot that declined because the
// save path was busy; SnapshotIfSavePathFree converts it to attempted=false.
var errSavePathBusy = errors.New("session save path busy")

// SnapshotIfSavePathFree snapshots the session only when the session's save
// path is uncontended; it never queues on the save-path mutex. This is the
// form latency-sensitive foreground paths (desktop tab switching) use instead
// of Snapshot: same persistence semantics when the path is free, and a clean
// decline — nothing written, transcript untouched — when another goroutine
// holds it, so the caller can degrade to a background save. attempted is also
// true for the quiet no-op cases (nothing to persist); false strictly means
// "the save path was busy, the flush still owes the caller".
func (c *Controller) SnapshotIfSavePathFree() (attempted bool, err error) {
	_, err = c.snapshotWithDurability(false, false, false, true, false)
	if errors.Is(err, errSavePathBusy) {
		return false, nil
	}
	return true, err
}

// SnapshotActivity writes the active conversation and marks the session as
// recently active. Use it only after a real user/model turn changes the
// transcript; switch/close snapshots should call Snapshot so they do not reorder
// recent-session pickers.
func (c *Controller) SnapshotActivity() error {
	return c.snapshot(true, false, false)
}

// SnapshotRewrite persists an intentional history rewrite, such as rewind or
// manual compaction. Ordinary autosave paths should use Snapshot so stale
// controllers cannot overwrite a newer transcript.
func (c *Controller) SnapshotRewrite() error {
	return c.snapshot(false, true, false)
}

func (c *Controller) snapshot(markActivity, forceRewrite, shutdownRecovery bool) error {
	_, err := c.snapshotWithDurability(markActivity, forceRewrite, shutdownRecovery, false, false)
	return err
}

// snapshotWithDurability reports whether the canonical transcript reached disk
// even when a later sidecar update failed. Callers that guard a crash marker
// need this distinction: a metadata error must not make a complete transcript
// look like an in-memory-only turn.
//
// nonBlocking (SnapshotIfSavePathFree) declines the save with errSavePathBusy
// when the save path is busy instead of queueing on the save-path mutex; the
// pre-persist no-op branches above are unaffected and still count as done.
//
// deferConflictRecovery (tl1491) is the mid-turn autosave tick's flag: the
// tick runs while a turn body is executing, and conflict recovery resolves by
// adopting the disk transcript (executor.SetSession) or moving the session to
// a recovery branch — both are rotation-grade swaps that the turn boundary
// owns. On a conflict this form keeps the live session object, records the
// cause, and reports nil; the turn-end snapshot reruns the full ladder at the
// boundary, where the swap is legal.
func (c *Controller) snapshotWithDurability(markActivity, forceRewrite, shutdownRecovery, nonBlocking, deferConflictRecovery bool) (bool, error) {
	c.snapshotMu.Lock()
	defer c.snapshotMu.Unlock()

	c.mu.Lock()
	path := c.sessionPath
	modelRef := c.activeModelRef()
	c.mu.Unlock()
	if c.executor == nil {
		return false, nil
	}
	s := c.executor.Session()
	// tl1352 A：fork 副本延迟转正在每个保存周期开头结算（详见 recoveryPromotion）。
	// 结算换道后 s 重新取向（apply 内部已经 adoptDiskSession 换绑 executor）。
	if c.applyPendingRecoveryPromotion() {
		c.mu.Lock()
		path = c.sessionPath
		c.mu.Unlock()
	}
	s = c.executor.Session()
	if c.persistenceDetached {
		// tl2127: persistence was deliberately unbound (SetSessionPath("") from
		// the close/evict/delete sequences). The conversation's terminal state
		// is the transcript that already landed before the clear; late writes
		// racing the teardown (a still-appending compaction, a final autosave
		// tick) are not "content without a path" data loss — they are post-
		// teardown noise that must not mint an unsaved-dump (the leak generator
		// behind the 20261209 field scene). True no-op: nothing saved, nothing
		// logged, nothing dumped.
		return false, nil
	}
	if !s.HasContent() {
		// Nothing to persist yet (e.g. a fresh session with only a system
		// prompt) — staying quiet here is correct, not a data-loss path.
		return false, nil
	}
	if !s.HasSystemMessage() {
		// tl1407 终局:补头续跑,而非无限拒绝。The session has user/assistant/
		// tool messages but no leading system prompt — persisting that used to
		// be refused to protect the reload identity contract, but the refusal
		// never fixed anything: every autosave cycle re-logged the WARN (the
		// 20261105 storm), the turn kept running with the messages piling up
		// in memory only, and one crash lost the whole conversation. Restoring
		// the header satisfies exactly what the guard protected: the model
		// request and the persisted file both carry the identity contract
		// again, and this save proceeds. One ERROR, terminal.
		if s.SetLeadingSystemPromptWithReason(c.identityRepairPrompt(), "snapshot_guard_headless_repair") {
			slog.Error("controller: session had content but no system message; identity header restored, save proceeding",
				"label", c.Label(), "session_dir", c.SessionDir(), "message_count", s.Len())
		} else {
			// 终局拒绝形态(理论上不可达:回退文案恒非空)——保留防未来退化。
			c.noteSnapshotRefusal(s, path, "session with content but no system message")
			return false, nil
		}
	}
	if path == "" {
		// There IS content but nowhere to write it: this silently dropped whole
		// bot conversations (#4414). Surface it loudly, bound the per-cycle
		// WARN (tl1407: same storm family), and dump the transcript beside the
		// session dir so a crash cannot take the conversation with it.
		c.noteSnapshotRefusal(s, path, "session has content but no session path; conversation will not be persisted")
		return false, errNoSessionPath
	}
	// session.save: the session_policy owner rules on the impending save; a
	// failure (required-class) vetoes the write. The event goes out after a
	// successful save carrying the final payload. The early no-content and
	// no-path returns above are not saves and stay unobserved. Conflict
	// recovery below may rewrite the path; the phase payload reports the path
	// the save targeted.
	savePayload, strategyErr := c.extensionSessionStrategy(context.Background(), extension.PointSessionSave, dispatch.PhaseSave, path)
	if strategyErr != nil {
		return false, strategyErr
	}
	var err error
	if nonBlocking {
		attempted, persistErr := persistSessionSnapshotIfPathFree(s, path, forceRewrite)
		if !attempted {
			// Busy save path: nothing was written and the transcript is
			// untouched. Recovery and projection are skipped on purpose — the
			// caller's degraded path reruns a full-semantics save later.
			return false, errSavePathBusy
		}
		err = persistErr
	} else {
		err, forceRewrite = persistSessionSnapshot(s, path, forceRewrite)
	}
	if authoritySaveError(err) {
		// Missing/stale authority must not enter diverged/recovery. Frontends
		// rebind the lease or surface the typed error.
		return false, err
	}
	if err != nil {
		if shutdownRecovery && errors.Is(err, agent.ErrSessionFileLockHeld) {
			recoveredPath, recoverErr := c.recoverShutdownSave(s, path, err, forceRewrite)
			if recoverErr != nil {
				return false, recoverErr
			}
			path = recoveredPath
			s = c.executor.Session()
			err = nil
		}
	}
	if err != nil {
		if errors.Is(err, agent.ErrSessionExternallyRemoved) {
			recoveredPath, recoverErr := c.recoverExternallyRemovedSession(path, err)
			if recoverErr != nil {
				return false, recoverErr
			}
			path = recoveredPath
			s = c.executor.Session()
			err = nil
		}
	}
	if err != nil {
		if !errors.Is(err, agent.ErrSessionSnapshotConflict) {
			return false, err
		}
		// tl1491: the mid-turn autosave tick never resolves a conflict itself.
		// Every ladder verdict is a session swap (adopt: executor.SetSession) or
		// a rebind (fork: commitRecoveredSession moves path/checkpoints) — fine
		// at a turn boundary, but mid-turn it yanks the session out from under
		// the running turn and drops its unsaved tail. Keep the live object,
		// record the cause, let the turn-end snapshot rerun the ladder.
		if deferConflictRecovery {
			c.deferMidTurnConflictRecovery(path, err)
			return false, nil
		}
		recoveredPath, outcome, recoverErr := c.recoverSnapshotConflict(path, err, forceRewrite)
		if recoverErr != nil {
			if shutdownRecovery && errors.Is(recoverErr, agent.ErrSessionFileLockHeld) {
				recoveredPath, recoverErr = c.recoverShutdownSave(s, path, recoverErr, forceRewrite)
				if recoverErr != nil {
					return false, recoverErr
				}
				path = recoveredPath
				s = c.executor.Session()
			} else {
				return false, recoverErr
			}
		} else {
			if outcome == conflictDropped {
				return false, nil
			}
			// Whatever recovery did — adopted the disk transcript, isolated the
			// depth-capped copy, or forked — the rewrite baseline lives on
			// the session object and was advanced by the save that succeeded, so
			// there is nothing to re-anchor here.
			path = recoveredPath
			s = c.executor.Session()
		}
	}
	// Persist guardian session so the prefix cache stays warm after restart.
	if gp := c.guardianPath; c.guardianSess != nil && gp != "" {
		if gerr := c.guardianSess.Save(gp); gerr != nil {
			slog.Warn("controller: guardian snapshot", "err", gerr)
		}
	}
	c.emitHeadEvents()
	transcriptDurable := true
	// Persist recovery gate state so unresolved checkpoints survive restart.
	c.saveRecoveryState(path)
	// Record the listing-only sidecar fields (model, preview, user-turn count)
	// straight from the in-memory conversation, so the sidebar and resume picker
	// never have to decode the whole .jsonl just to show them. markActivity bumps
	// UpdatedAt exactly like the previous TouchBranchMeta did; false preserves it
	// like SetBranchModelPreserveUpdated. The single write subsumes the old
	// EnsureBranchMeta / SetBranchModel / TouchBranchMeta sequence.
	// 任务 831②: the transcript copy is taken once — the listing projection and
	// the v4 bridge sync used to call s.Snapshot() independently, doubling the
	// (shallow but O(messages)) copy on every defensive large-session save.
	finalMsgs := s.Snapshot()
	preview, turns := agent.SessionPreviewFromMessages(finalMsgs)
	if err := updateSessionListingProjection(s, path, modelRef, preview, turns, markActivity); err != nil && !listingDeferredAfterUnlockedAppend(s, path, err) {
		return transcriptDurable, err
	}
	if c.sessionV4 != nil {
		if syncErr := c.sessionV4.SyncAgentTranscript(context.Background(), path, finalMsgs); syncErr != nil {
			logSessionV4Bridge(syncErr, "snapshot-sync", path)
		}
	}
	// 任务 710: a durable snapshot just landed for path — record it so the
	// redundant-saver gate (Snapshot) can coalesce behind this write.
	c.recordDurableSnapshot(path, time.Now())
	c.extensionSessionPayloadEvent(extension.PointSessionSave, savePayload)
	return transcriptDurable, nil
}

func updateSessionListingProjection(s *agent.Session, path, modelRef, preview string, turns int, markActivity bool) error {
	persisted, ok := s.PersistedState(path)
	if !ok {
		return fmt.Errorf("session persistence baseline missing after save")
	}
	var err error
	if s.WriteAuthorityRequired() {
		_, err = agent.UpdateOwnedSessionListingProjectionIfCurrent(path, modelRef, preview, turns, markActivity, persisted, s.WriteAuthority())
	} else {
		_, err = agent.UpdateSessionListingProjectionIfCurrent(path, modelRef, preview, turns, markActivity, persisted)
	}
	return err
}

func (c *Controller) recoverExternallyRemovedSession(path string, saveErr error) (string, error) {
	trace := c.beginForkTrace(path, "external-removal", saveErr)
	recoveredPath, err := c.recoverExternallyRemovedSessionTraced(trace, path, saveErr)
	c.finishForkTrace(trace, conflictForkedBranch, err)
	return recoveredPath, err
}

func (c *Controller) recoverExternallyRemovedSessionTraced(trace *forkTrace, path string, saveErr error) (string, error) {
	if c.executor == nil || strings.TrimSpace(path) == "" {
		trace.decide(forkDecisionError, forkReasonNoTarget)
		return "", saveErr
	}
	const reason = "session removed while open"
	req := SessionRecoveryRequest{OriginalPath: path, Reason: reason, Mode: "external-removal"}
	meta := agent.BranchMeta{}
	if c.sessionRecoveryMeta != nil {
		meta = c.sessionRecoveryMeta(req)
	}
	info, err := c.executor.Session().SaveConflictRecoveryBranch(agent.RecoveryBranchOptions{
		OriginalPath: path,
		Reason:       reason,
		BranchMeta:   meta,
	})
	if err != nil {
		trace.decide(forkDecisionError, forkReasonSaveFailed)
		return "", fmt.Errorf("preserve externally removed session: %w", err)
	}
	if err := c.commitRecoveredSession(path, reason, info); err != nil {
		trace.decide(forkDecisionError, forkReasonCommitFailed)
		return "", err
	}
	trace.decide(forkDecisionFork, forkReasonExternalRemoval)
	trace.forked(info)
	appendTracedConflictDiagnostic(trace, path, "external-removal", "moved_to_stable_recovery", saveErr, info.Path, info.Existing)
	slog.Warn("controller: active session was removed externally; moved runtime to stable recovery path",
		"path", path, "recovery", info.Path, "existing", info.Existing)
	c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionRecoveryForked,
		"the open session file was removed outside Reasonix; your active conversation was preserved as one recovery copy"))
	return info.Path, nil
}

// snapshotConflictLogAttrs flattens a snapshot-conflict error into slog attrs.
// Field reports of #6069-class "session changed on disk" spam are only
// diagnosable when the logs say which trigger fired and what the revision
// ledger looked like, so every recoverSnapshotConflict outcome logs these.
func snapshotConflictLogAttrs(saveErr error, path, mode string) []any {
	attrs := []any{"path", path, "mode", mode}
	var conflict *agent.SessionSnapshotConflictError
	if errors.As(saveErr, &conflict) && conflict != nil {
		attrs = append(attrs,
			"kind", string(conflict.Kind),
			"disk_messages", conflict.ExistingMessages,
			"snapshot_messages", conflict.SnapshotMessages,
			"base_revision", conflict.BaseRevision,
			"disk_revision", conflict.DiskRevision,
		)
	}
	return attrs
}

// conflictOutcome is recoverSnapshotConflict's declared result. Callers act
// on it directly instead of re-deriving what happened from path or session
// pointer comparisons — the misclassification that broke the depth-cap
// rewrite baseline (#6120) hid in exactly that inference.
type conflictOutcome int

const (
	// conflictDropped: nothing was recovered and the disk transcript could
	// not be adopted; this snapshot was deliberately dropped.
	conflictDropped conflictOutcome = iota
	// conflictAdoptedDisk: the executor session object was replaced by the
	// newer disk transcript; adoptDiskSession already reset its baselines.
	conflictAdoptedDisk
	// conflictForkedBranch: the same in-memory session moved to a freshly
	// forked recovery branch path.
	conflictForkedBranch
	// conflictTookOver (tl1409): the live in-memory transcript was persisted
	// over a dead second writer's on-disk state; path and session are
	// unchanged and the disk ledger advanced past the stale revision.
	conflictTookOver
)

func sessionRecoveryNotice(code, text string) event.Event {
	return event.Event{
		Kind:     event.Notice,
		Level:    event.LevelWarn,
		Audience: event.NoticeAudienceOperator,
		Code:     code,
		Text:     text,
	}
}

// snapshotForkBrakeWindow bounds how soon a second recovery fork may happen
// for one controller. Two conflicts inside it come from a racing writer (the
// repeated_in_process forks seen in the field), not from two independent
// edits, and forking again would only chain recovery copies.
const snapshotForkBrakeWindow = 2 * time.Minute

func (c *Controller) withinSnapshotForkBrakeWindow() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.lastSnapshotForkAt.IsZero() && time.Since(c.lastSnapshotForkAt) < snapshotForkBrakeWindow
}

func (c *Controller) markSnapshotFork() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.lastSnapshotForkAt = time.Now()
}

// conflictReconcileStrikes is how many consecutive identical conflict
// fingerprints must fire before the wrong-generation meta reconciliation runs
// (two strikes = the third identical refusal). Genuine divergence changes the
// fingerprint on every save — only a ledger/content identity mismatch repeats
// verbatim — so the threshold stays low, and the per-fingerprint healed mark
// keeps this a one-shot escalation: if the reconciliation finds nothing to
// fix, the pre-existing fork/adopt ladder owns the conflict again.
const conflictReconcileStrikes = 2

// reconcileWrongGenerationMetaOnRepeat is the tl1383 named escalation for a
// repeating snapshot-conflict fingerprint: after conflictReconcileStrikes
// identical refusals it aligns the branch-meta sidecar to the session file's
// disk reality (agent.ReconcileBranchMetaIdentity) once, and on a real
// reconciliation adopts the disk transcript so the next save starts from the
// corrected ledger. It never widens what gets recovered: a no-op heal or a
// failed heal falls back to the existing ladder, and each fingerprint is
// healed at most once per streak.
func (c *Controller) reconcileWrongGenerationMetaOnRepeat(path string, saveErr error) bool {
	kind, _ := agent.SnapshotConflictKind(saveErr)
	base, disk := snapshotConflictRevisions(saveErr)
	fingerprint := fmt.Sprintf("%s|%s|%d|%d", path, kind, base, disk)
	c.mu.Lock()
	if c.conflictFingerprint != fingerprint {
		c.conflictFingerprint = fingerprint
		c.conflictStrikes = 1
		c.conflictHealedFingerprint = ""
		c.mu.Unlock()
		return false
	}
	c.conflictStrikes++
	strikes := c.conflictStrikes
	alreadyHealed := c.conflictHealedFingerprint == fingerprint
	c.mu.Unlock()
	if strikes < conflictReconcileStrikes || alreadyHealed {
		return false
	}
	changed, err := agent.ReconcileBranchMetaIdentity(path)
	c.mu.Lock()
	c.conflictHealedFingerprint = fingerprint
	c.mu.Unlock()
	if err != nil {
		slog.Warn("controller: repeated snapshot conflict; wrong-generation meta reconciliation failed; falling back to the recovery ladder",
			"strikes", strikes, "kind", kind, "base", base, "disk", disk, "err", err)
		return false
	}
	if !changed {
		slog.Warn("controller: repeated snapshot conflict; meta identity already consistent; falling back to the recovery ladder",
			"strikes", strikes, "kind", kind, "base", base, "disk", disk)
		return false
	}
	slog.Warn("controller: repeated snapshot conflict healed by reconciling a wrong-generation branch meta; adopting the disk transcript",
		"strikes", strikes, "kind", kind, "base", base, "disk", disk)
	appendSnapshotConflictDiagnostic(path, "snapshot", "meta_identity_reconciled", saveErr, "", true)
	c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionRecoveryAdopted,
		"the session's save ledger was stuck repeating the same conflict; the on-disk transcript was adopted after repairing its metadata"))
	if c.adoptDiskSession(path) {
		return true
	}
	return false
}

func (c *Controller) recoverSnapshotConflict(path string, saveErr error, forceRewrite bool) (string, conflictOutcome, error) {
	mode := "snapshot"
	if forceRewrite {
		mode = "rewrite"
	}
	trace := c.beginForkTrace(path, mode, saveErr)
	recoveredPath, outcome, err := c.recoverSnapshotConflictLadder(trace, path, saveErr, forceRewrite)
	c.finishForkTrace(trace, outcome, err)
	return recoveredPath, outcome, err
}

func (c *Controller) recoverSnapshotConflictLadder(trace *forkTrace, path string, saveErr error, forceRewrite bool) (string, conflictOutcome, error) {
	if c.executor == nil || strings.TrimSpace(path) == "" {
		trace.decide(forkDecisionError, forkReasonNoTarget)
		return "", conflictDropped, saveErr
	}
	// tl1383 追加面：同一冲突指纹连续复燃，先做一次错代 meta 对齐再走既有
	// 梯子——2026-11-04 9318b1f6 转正事故里 base/disk 指纹每 15s 原样复燃、
	// persist admission 循环拒绝、会话不可写；真分歧的指纹每次保存都会变化，
	// 原样复燃几乎总是账本与内容互不相认（转正/改名把别代 meta 搬了进来）。
	reconciled := c.reconcileWrongGenerationMetaOnRepeat(path, saveErr)
	c.noteConflictStrikes(trace)
	if reconciled {
		trace.decide(forkDecisionAdopt, forkReasonMetaReconciled)
		return path, conflictAdoptedDisk, nil
	}
	mode := "snapshot"
	if forceRewrite {
		mode = "rewrite"
	}
	logAttrs := snapshotConflictLogAttrs(saveErr, path, mode)
	// tl1409: rev-lag takeover. The existing ladder had no verdict for the
	// diverged shape where the disk revision ran AHEAD of the local base and
	// the live transcript ran ahead of disk — a second writer advanced the
	// ledger and then died (the 2026-11-05 field shape: disk 243 msgs at
	// revision 120 vs a live snapshot growing 244→248 from base 119). Before
	// this branch the only outcomes were a recovery fork (a new copy next to a
	// dead main file — the fork-storm class) or adopting the disk transcript
	// (discarding the live side that kept growing). The takeover persists the
	// live transcript over the dead writer's state instead; every precondition
	// and the disk-still-stale re-verification live inside
	// agent.SaveAdoptOverStaleDisk, so a shape it declines here falls through
	// to the pre-existing ladder unchanged.
	if c.takeoverDivergedRevLag(trace, path, saveErr, mode) {
		return path, conflictTookOver, nil
	}
	// Fork: avalanche brake. When this controller already forked a recovery
	// branch moments ago, the conflict is a racing writer (the
	// repeated_in_process forks observed in the field), not an independent
	// edit. Forking again only chains recovery copies and splits the history
	// further; adopt the disk transcript instead. The local snapshot that lost
	// the race is already preserved in the copy the first fork created.
	if c.withinSnapshotForkBrakeWindow() {
		if c.adoptDiskSession(path) {
			trace.decide(forkDecisionAdopt, forkReasonBrake)
			appendTracedConflictDiagnostic(trace, path, mode, "adopted_disk_within_fork_brake", saveErr, "", true)
			slog.Warn("controller: snapshot conflict inside the fork brake window; adopted disk transcript instead of forking again", logAttrs...)
			c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionRecoveryAdopted,
				"session changed on disk again right after a recovery copy was created; adopted the disk transcript to stop splitting the history"))
			return path, conflictAdoptedDisk, nil
		}
		trace.fall(forkFellBrakeAdoptFailed)
	}
	if kind, ok := agent.SnapshotConflictKind(saveErr); ok && kind == agent.SessionSnapshotConflictStalePrefix {
		if c.adoptDiskSession(path) {
			trace.decide(forkDecisionAdopt, forkReasonStalePrefix)
			appendTracedConflictDiagnostic(trace, path, mode, "adopted_newer_disk_transcript", saveErr, "", false)
			slog.Warn("controller: snapshot conflict; adopted newer disk transcript", logAttrs...)
			c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionRecoveryAdopted,
				"session changed on disk; adopted the newer transcript"))
			return path, conflictAdoptedDisk, nil
		}
		trace.fall(forkFellStaleAdoptFailed)
	}
	// tl1352 B：fork 总量闸。每个 logical topic（剥到非副本根 stem）生命周期内
	// 现存副本数到达 SnapshotForkQuotaPerTopic 即拒绝再 fork：强制 adopt 盘上
	// 转录并 fail-loud——20261031 现场 2 分钟刹车窗挡不住跨重启的副本风暴
	// （23:19/23:34/23:53/00:03/00:05 全部落在窗外），副本总数才是硬上限。
	forkCount := agent.RecoveryForkCountForTopic(path)
	trace.topicForks = forkCount
	if forkCount >= agent.SnapshotForkQuotaPerTopic {
		if c.adoptDiskSession(path) {
			trace.decide(forkDecisionAdopt, forkReasonQuota)
			appendTracedConflictDiagnostic(trace, path, mode, "adopted_disk_fork_quota_exhausted", saveErr, "", true)
			slog.Warn("controller: snapshot conflict; fork quota exhausted for this topic; adopted the disk transcript and dropped the unsaved local copy",
				append(logAttrs, "topic", agent.RecoveryTopicRootID(path), "fork_count", forkCount, "fork_quota", agent.SnapshotForkQuotaPerTopic)...)
			c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionRecoveryAdopted,
				"this conversation has hit its recovery-copy limit; the on-disk transcript was adopted and unsaved local changes were dropped so the copies stop growing"))
			return path, conflictAdoptedDisk, nil
		}
		trace.fall(forkFellQuotaAdoptFailed)
	}
	reason := "snapshot conflict"
	if forceRewrite {
		reason = "rewrite conflict"
	}
	req := SessionRecoveryRequest{OriginalPath: path, Reason: reason, Mode: mode}
	meta := agent.BranchMeta{}
	if c.sessionRecoveryMeta != nil {
		meta = c.sessionRecoveryMeta(req)
	}
	baseRevision, diskRevision := snapshotConflictRevisions(saveErr)
	info, err := c.executor.Session().SaveRecoveryBranch(agent.RecoveryBranchOptions{
		OriginalPath: path,
		Reason:       reason,
		BranchMeta:   meta,
		BaseRevision: baseRevision,
		DiskRevision: diskRevision,
	})
	if err != nil {
		if errors.Is(err, agent.ErrSessionRecoveryNotNeeded) {
			if c.adoptDiskSession(path) {
				trace.decide(forkDecisionAdopt, forkReasonCovered)
				appendTracedConflictDiagnostic(trace, path, mode, "recovery_not_needed_adopted_disk_transcript", saveErr, "", false)
				slog.Warn("controller: snapshot conflict; recovery not needed, adopted disk transcript", logAttrs...)
				c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionRecoveryAdoptedCovered,
					"session changed on disk; adopted the newer transcript (local changes already covered)"))
				return path, conflictAdoptedDisk, nil
			}
			// Nothing was recovered AND the disk transcript could not be
			// adopted: the snapshot is silently dropped. Leave a trace so
			// "my last turns vanished" reports can be tied to this path.
			trace.decide(forkDecisionDrop, forkReasonCoveredDropped)
			appendTracedConflictDiagnostic(trace, path, mode, "recovery_not_needed_adopt_failed", saveErr, "", false)
			slog.Warn("controller: snapshot conflict; recovery not needed but disk transcript could not be adopted", logAttrs...)
			return "", conflictDropped, nil
		}
		trace.decide(forkDecisionError, forkReasonSaveFailed)
		return "", conflictDropped, fmt.Errorf("recover stale session snapshot: %w", err)
	}
	if err := c.commitRecoveredSession(path, reason, info); err != nil {
		trace.decide(forkDecisionError, forkReasonCommitFailed)
		return "", conflictDropped, err
	}
	c.markSnapshotFork()
	trace.decide(forkDecisionFork, forkReasonDiverged)
	trace.forked(info)
	appendTracedConflictDiagnostic(trace, path, mode, "forked_recovery_branch", saveErr, info.Path, info.Existing)
	slog.Warn("controller: snapshot conflict; forked recovery branch",
		append(logAttrs, "recovery", info.Path, "existing", info.Existing, "topic", agent.RecoveryTopicRootID(path), "fork_count", forkCount+1)...)
	// tl1352 A：fork 先按既有契约隔离（另一写者可能仍在写主文件），同时登记
	// 延迟转正——之后的保存周期开头结算：主文件自 fork 起保持安静（另一写者
	// 已消失，20261031 现场主文件停更两天）即把副本整体 rename 回主文件名并
	// 回绑主路径，恢复「主文件即活跃写入」；主文件仍在被写则保留登记继续
	// 隔离，绝不与活跃写者抢盘。
	c.armPendingRecoveryPromotion(path, info)
	// tl2449: the forked branch is where the runtime continues, and the live
	// snapshot may hold fewer messages than the displaced disk transcript
	// (20261223 field shape) — attach counts for the missing-history disclosure.
	forkNotice := sessionRecoveryNotice(event.NoticeCodeSessionRecoveryForked,
		"session changed on disk; unsaved local transcript was saved as a conflict copy")
	var forkConflict *agent.SessionSnapshotConflictError
	if errors.As(saveErr, &forkConflict) && forkConflict != nil {
		forkNotice.Detail = fmt.Sprintf("snapshot_messages=%d disk_messages=%d conflict_kind=%s",
			forkConflict.SnapshotMessages, forkConflict.ExistingMessages, forkConflict.Kind)
	}
	c.sink.Emit(forkNotice)
	return info.Path, conflictForkedBranch, nil
}

func (c *Controller) recoverShutdownSnapshot(path string, saveErr error) (string, error) {
	trace := c.beginForkTrace(path, "shutdown", saveErr)
	recoveredPath, err := c.recoverShutdownSnapshotTraced(trace, path, saveErr)
	c.finishForkTrace(trace, conflictForkedBranch, err)
	return recoveredPath, err
}

func (c *Controller) recoverShutdownSnapshotTraced(trace *forkTrace, path string, saveErr error) (string, error) {
	if c.executor == nil || strings.TrimSpace(path) == "" {
		trace.decide(forkDecisionError, forkReasonNoTarget)
		return "", saveErr
	}
	const reason = "shutdown session file lock timeout"
	req := SessionRecoveryRequest{OriginalPath: path, Reason: reason, Mode: "shutdown"}
	meta := agent.BranchMeta{}
	if c.sessionRecoveryMeta != nil {
		meta = c.sessionRecoveryMeta(req)
	}
	info, err := c.executor.Session().SaveShutdownRecoveryBranch(agent.RecoveryBranchOptions{
		OriginalPath: path,
		Reason:       reason,
		BranchMeta:   meta,
	})
	if err != nil {
		trace.decide(forkDecisionError, forkReasonSaveFailed)
		return "", fmt.Errorf("save shutdown recovery branch: %w", err)
	}
	if err := c.commitRecoveredSession(path, reason, info); err != nil {
		trace.decide(forkDecisionError, forkReasonCommitFailed)
		return "", err
	}
	trace.decide(forkDecisionFork, forkReasonShutdownLock)
	trace.forked(info)
	appendTracedConflictDiagnostic(trace, path, "shutdown", "forked_file_lock_recovery", saveErr, info.Path, info.Existing)
	slog.Warn("controller: shutdown snapshot lock timed out; forked recovery branch",
		"path", path, "recovery", info.Path, "existing", info.Existing)
	c.sink.Emit(sessionRecoveryNotice(event.NoticeCodeSessionShutdownRecoveryForked,
		"session file stayed busy during shutdown; unsaved transcript was saved as a recovery copy"))
	return info.Path, nil
}

func (c *Controller) commitRecoveredSession(originalPath, reason string, info agent.RecoveryBranchInfo) error {
	commit := &sessionRecoveryCommit{}
	recoveryInfo := SessionRecoveryInfo{
		OriginalPath: originalPath,
		RecoveryPath: info.Path,
		Existing:     info.Existing,
		Reason:       reason,
		BaseRevision: info.Meta.BaseRevision,
		DiskRevision: info.Meta.DiskRevision,
		Meta:         info.Meta,
		commit:       commit,
	}
	if onSessionRecovered := c.sessionRecoveredHandler(); onSessionRecovered != nil {
		if err := onSessionRecovered(recoveryInfo); err != nil {
			return fmt.Errorf("commit recovered session: %w", err)
		}
	}
	c.mu.Lock()
	c.sessionPath = info.Path
	// Recovery promotes the conversation onto a new lineage path — persistence
	// is deliberately re-bound, any earlier detach is void (tl2127).
	c.persistenceDetached = false
	c.guardianPath = guardian.PathFor(info.Path)
	c.mu.Unlock()
	// Recovery branch is a new lineage path. Load an inherited projection
	// sidecar when present so the model view stays compressed across the fork.
	c.bindExecutorProjection(info.Path, true)
	c.setActiveJobSession(info.Path)
	c.rebindCheckpoints(info.Path)
	c.transplantInFlightTurnMarker(originalPath, info.Path)
	commit.publish()
	return nil
}

func (c *Controller) adoptDiskSession(path string) bool {
	loaded, err := agent.LoadSession(path)
	if err != nil || loaded == nil {
		return false
	}
	c.executor.SetSession(loaded)
	c.bindExecutorProjection(path, true)
	c.ResetPlannerSession()
	c.rebindCheckpoints(path)
	c.setActiveJobSession(path)
	return true
}

func (c *Controller) messageCount() int {
	if c.executor == nil {
		return 0
	}
	return c.executor.Session().Len()
}

// stripTurnMessagesAfter truncates the executor's session to keep only messages
// before the given index, discarding an incomplete synthetic turn (the synthetic
// user prompt plus every assistant/tool message that followed).
func (c *Controller) stripTurnMessagesAfter(idx int) {
	if c.executor == nil {
		return
	}
	msgs := c.executor.Session().Snapshot()
	if len(msgs) <= idx {
		return
	}
	c.replaceSessionAfterCancel(msgs[:idx])
}

// stripInterruptedSyntheticTurnMessagesAfter relocates a synthetic turn after
// an in-turn compaction has rewritten the pre-turn message index, then drops
// that whole controller-created turn.
func (c *Controller) stripInterruptedSyntheticTurnMessagesAfter(idx int) {
	if c.executor == nil {
		return
	}
	msgs := c.executor.Session().Snapshot()
	startedAt := c.inFlightTurnStartedAt()
	if start, ok := resolveInterruptedTurnStart(msgs, idx, false, startedAt, provider.Message{}); ok {
		idx = start
	}
	c.stripTurnMessagesAfter(idx)
}

// stripCancelledVisibleTurnMessagesAfterWithFallback preserves the real user
// prompt and fully paired tool rounds from a cancelled visible turn. Unsafe
// assistant/tool fragments are retained as provider-excluded display history.
// It also covers coordinator
// cancellation before the executor has appended the visible user message. The
// orchestrator owns that input, so it supplies the exact message rather than
// letting cancellation infer the current turn from older transcript history.
func (c *Controller) stripCancelledVisibleTurnMessagesAfterWithFallback(idx int, fallback provider.Message) {
	c.stripCancelledVisibleTurnMessagesAfterWithFallbackAt(idx, fallback, c.inFlightTurnStartedAt())
}

func (c *Controller) stripCancelledVisibleTurnMessagesAfterWithFallbackAt(idx int, fallback provider.Message, startedAt time.Time) {
	if c.executor == nil {
		return
	}
	msgs := c.executor.Session().Snapshot()
	if start, ok := resolveInterruptedTurnStart(msgs, idx, true, startedAt, fallback); ok {
		idx = start
	}
	if idx < 0 {
		idx = 0
	}
	if idx > len(msgs) {
		idx = len(msgs)
	}
	next := append([]provider.Message{}, msgs[:idx]...)
	keptUser := false
	userEnd := idx
	for i, m := range msgs[idx:] {
		if !agent.IsUserAuthoredTurnMessage(m) {
			continue
		}
		m.Content = StripComposePrefixes(m.Content)
		next = append(next, m)
		keptUser = true
		userEnd = idx + i + 1
		break
	}
	if !keptUser && agent.IsUserAuthoredTurnMessage(fallback) {
		fallback.Content = StripComposePrefixes(fallback.Content)
		if strings.TrimSpace(fallback.Content) != "" {
			fallback.Images = append([]string(nil), fallback.Images...)
			next = append(next, fallback)
			keptUser = true
			userEnd = idx
		}
	}
	if !keptUser && len(msgs) <= idx {
		return
	}
	recovery := &provider.InterruptedTurnRecovery{Pending: true}
	localIndexes := make([]int, 0, 1)
	for i := userEnd; i < len(msgs); {
		m := msgs[i]
		if m.LocalOnly {
			m.Role = provider.RoleTool
			m.ToolCallID = provider.LocalOnlyToolID
			m.Name = provider.LocalOnlyToolName
			previousRecovery := m.InterruptedTurn
			m.InterruptedTurn = nil
			next = append(next, m)
			localIndexes = append(localIndexes, len(next)-1)
			recovery.DroppedPartialText = recovery.DroppedPartialText || strings.TrimSpace(m.Content) != ""
			recovery.DroppedPartialReasoning = recovery.DroppedPartialReasoning || strings.TrimSpace(m.ReasoningContent) != ""
			if previousRecovery != nil {
				recovery.CompletedTools = append(recovery.CompletedTools, previousRecovery.CompletedTools...)
				recovery.InterruptedTools = append(recovery.InterruptedTools, previousRecovery.InterruptedTools...)
				recovery.NotStartedTools = append(recovery.NotStartedTools, previousRecovery.NotStartedTools...)
				recovery.UnknownTools = append(recovery.UnknownTools, previousRecovery.UnknownTools...)
				// tl1364: carry the terminal failure evidence across the merge.
				// recordInterruptedDisplay writes TerminalStatus plus the
				// credential-scrubbed FailureSummary/FailureDiagnostic (task 340);
				// dropping them here rewrote every provider-failure turn into a
				// bare {pending:true} sentinel, so a turn killed by e.g. an
				// HTTP 401 showed "interrupted" with no cause to the user, the
				// model, and every later reload. Newest record wins: the merge
				// walks chronologically, so the last failed attempt names the
				// state the turn actually stopped in.
				if previousRecovery.TerminalStatus != "" {
					recovery.TerminalStatus = previousRecovery.TerminalStatus
					recovery.FailureDiagnostic = previousRecovery.FailureDiagnostic
					recovery.FailureSummary = previousRecovery.FailureSummary
				}
			} else {
				for _, call := range m.ToolCalls {
					provider.RecordToolRecovery(recovery, interruptedToolSummary(call), provider.ToolRunUnknown)
				}
			}
			i++
			continue
		}
		// tl1602: guidance already injected mid-turn — a consumed steer (user
		// role, [Mid-turn steer…] prefix) and host-generated guidance — is
		// provider-visible history the model has already acted on. The loop
		// below only had LocalOnly/Assistant/Tool branches, so a user-role row
		// fell through the switch and was silently deleted from the
		// conversation; the post-cancel SaveRewrite then erased it from disk.
		// The model had steered on guidance that no transcript, replay, or
		// later prompt contained (2026-11-15 fatal, 580 family). Steers land
		// only at tool-round gaps (after a complete result batch), so keeping
		// them in place never breaks tool-call pairing. Host protocol messages
		// stay excluded, matching hostGuidanceRows' transcript contract.
		if m.Role == provider.RoleUser {
			_, isSteer := agent.SteerText(m.Content)
			if isSteer || (agent.IsHostGeneratedUserMessage(m) && !agent.IsHostProtocolMessage(m)) {
				next = append(next, m)
				i++
				continue
			}
		}
		// Auto-compaction can install a digest between the pinned current user
		// message and its recent tool tail. It summarizes pre-turn/current work
		// that is no longer present verbatim, so keep it provider-visible rather
		// than silently dropping context during recovery.
		if agent.IsCompactionSummary(m) {
			next = append(next, m)
			i++
			continue
		}
		if m.Role == provider.RoleAssistant {
			recordInterruptedAssistantRecovery(recovery, msgs, i, c.ledgerTailEvidence())
		}
		if end, ok := completeToolTurnEnd(msgs, i); ok && c.executor.CanReplayAssistantMessage(m) {
			next = append(next, msgs[i:end]...)
			i = end
			continue
		}
		switch m.Role {
		case provider.RoleAssistant:
			local := m
			local.Role = provider.RoleTool
			local.LocalOnly = true
			local.ToolCallID = provider.LocalOnlyToolID
			local.Name = provider.LocalOnlyToolName
			local.InterruptedTurn = nil
			next = append(next, local)
			localIndexes = append(localIndexes, len(next)-1)
			recovery.DroppedPartialText = recovery.DroppedPartialText || strings.TrimSpace(local.Content) != ""
			recovery.DroppedPartialReasoning = recovery.DroppedPartialReasoning || strings.TrimSpace(local.ReasoningContent) != ""
		case provider.RoleTool:
			local := m
			local.LocalOnly = true
			local.ToolCalls = []provider.ToolCall{{ID: m.ToolCallID, Name: m.Name}}
			local.ToolCallID = provider.LocalOnlyToolID
			local.Name = provider.LocalOnlyToolName
			next = append(next, local)
			localIndexes = append(localIndexes, len(next)-1)
		}
		i++
	}
	if len(localIndexes) == 0 {
		next = append(next, provider.Message{
			Role: provider.RoleTool, ToolCallID: provider.LocalOnlyToolID,
			Name: provider.LocalOnlyToolName, LocalOnly: true,
		})
		localIndexes = append(localIndexes, len(next)-1)
	}
	c.applyLedgerRecoveryFacts(recovery)
	next[localIndexes[len(localIndexes)-1]].InterruptedTurn = recovery
	c.replaceSessionAfterCancel(next)
}

func (c *Controller) inFlightTurnStartedAt() time.Time {
	path := c.SessionPath()
	if path == "" {
		return time.Time{}
	}
	meta, ok, err := agent.LoadBranchMeta(path)
	if err != nil || !ok || meta.InFlightTurn == nil {
		return time.Time{}
	}
	return meta.InFlightTurn.StartedAt
}

// resolveInterruptedTurnStart turns the pre-run array index into a stable
// boundary after compaction. New user messages carry a creation timestamp set
// after the marker, and graceful cleanup also has the exact composed prompt as
// a fallback. We only fall back to the legacy index when it still points at a
// plausible turn-start user message, keeping recovery data-safe for older
// sidecars without timestamps.
func resolveInterruptedTurnStart(msgs []provider.Message, idx int, preserveUser bool, startedAt time.Time, fallback provider.Message) (int, bool) {
	fallbackContent := ""
	if agent.IsUserAuthoredTurnMessage(fallback) {
		fallbackContent = StripComposePrefixes(fallback.Content)
	}
	matchesKind := func(m provider.Message) bool {
		if m.Role != provider.RoleUser || agent.IsPinnedContextRevision(m) {
			return false
		}
		if preserveUser {
			if !agent.IsUserAuthoredTurnMessage(m) {
				return false
			}
			if fallbackContent != "" && StripComposePrefixes(m.Content) != fallbackContent {
				return false
			}
		}
		return true
	}
	startedMillis := startedAt.UnixMilli()
	if !startedAt.IsZero() {
		for i, m := range msgs {
			if matchesKind(m) && m.CreatedAt >= startedMillis {
				return i, true
			}
		}
	}
	// Tests/headless runners may not persist an in-flight sidecar. The exact
	// graceful fallback still distinguishes the current visible turn; search
	// backward so a repeated prompt selects the newest occurrence.
	if fallbackContent != "" {
		for i, msg := range slices.Backward(msgs) {
			if matchesKind(msg) {
				return i, true
			}
		}
	}
	if idx >= 0 && idx < len(msgs) && matchesKind(msgs[idx]) {
		return idx, true
	}
	return 0, false
}

func (c *Controller) hasInterruptedDisplayAfter(idx int, fallback provider.Message) bool {
	if c.executor == nil {
		return false
	}
	msgs := c.executor.Session().Snapshot()
	if start, ok := resolveInterruptedTurnStart(msgs, idx, true, c.inFlightTurnStartedAt(), fallback); ok {
		idx = start
	}
	idx = max(0, min(idx, len(msgs)))
	for _, m := range msgs[idx:] {
		if m.LocalOnly && m.InterruptedTurn != nil {
			return true
		}
	}
	return false
}

func completeToolTurnEnd(msgs []provider.Message, i int) (int, bool) {
	if i < 0 || i >= len(msgs) {
		return i, false
	}
	m := msgs[i]
	if m.LocalOnly || m.Role != provider.RoleAssistant || len(m.ToolCalls) == 0 {
		return i, false
	}
	end := i + 1
	for end < len(msgs) && msgs[end].Role == provider.RoleTool && !msgs[end].LocalOnly {
		end++
	}
	results := msgs[i+1 : end]
	if len(results) != len(m.ToolCalls) {
		return i, false
	}
	for k, call := range m.ToolCalls {
		if strings.TrimSpace(call.Name) == "" || (call.Arguments != "" && !json.Valid([]byte(call.Arguments))) {
			return i, false
		}
		if results[k].ToolCallID != call.ID || results[k].Name != call.Name {
			return i, false
		}
	}
	return end, true
}

func interruptedToolSummary(call provider.ToolCall) provider.InterruptedToolSummary {
	summary := provider.InterruptedToolSummary{
		ID: call.ID, Name: strings.TrimSpace(call.Name), Added: call.Added, Removed: call.Removed,
	}
	addFile := func(path string) {
		path = strings.TrimSpace(path)
		if path == "" || path == "/dev/null" || len(summary.Files) >= 8 {
			return
		}
		if slices.Contains(summary.Files, path) {
			return
		}
		summary.Files = append(summary.Files, path)
	}
	var args map[string]any
	if json.Unmarshal([]byte(call.Arguments), &args) == nil {
		for _, key := range []string{"path", "file", "file_path", "filename"} {
			if value, ok := args[key].(string); ok && strings.TrimSpace(value) != "" {
				addFile(value)
			}
		}
	}
	for line := range strings.SplitSeq(call.Diff, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "+++ b/"):
			addFile(strings.TrimPrefix(line, "+++ b/"))
		case strings.HasPrefix(line, "--- a/"):
			addFile(strings.TrimPrefix(line, "--- a/"))
		case strings.HasPrefix(line, "*** Update File: "):
			addFile(strings.TrimPrefix(line, "*** Update File: "))
		case strings.HasPrefix(line, "*** Add File: "):
			addFile(strings.TrimPrefix(line, "*** Add File: "))
		case strings.HasPrefix(line, "*** Delete File: "):
			addFile(strings.TrimPrefix(line, "*** Delete File: "))
		}
	}
	return summary
}

func (c *Controller) replaceSessionAfterCancel(msgs []provider.Message) {
	// The whole cleanup is a save/recovery handoff like snapshot's: hold
	// snapshotMu from the in-memory truncation onward. Truncating outside the
	// lock would let an in-flight save capture the shortened transcript, read
	// the longer partial autosave on disk as a stale-prefix conflict, and
	// adopt it back into the executor — silently undoing the cancel cleanup
	// before the flush below could persist it.
	c.snapshotMu.Lock()
	defer c.snapshotMu.Unlock()
	c.executor.Session().Replace(append([]provider.Message(nil), msgs...))
	// tl1841（d1 扫描 G3）：截断后通知投影层，与同构路径 rewind
	// （rewind.go：Rewrite → InvalidateProjectionIfStale → persist）同一顺序。
	// 投影仍有效（cancel 只删 covered 之外的尾部）时零成本返回；回合中折叠
	// （compact_active_turn）把活跃轮前段冻进 covered 前缀后 cancel 回退进
	// 前缀即在此当场失效并退役盘上失配侧车——否则重启撞 covered_count_overflow
	// → 投影 drop → 全量回退重建（20261116/20261117 事故家族的非计划入口）。
	c.executor.InvalidateProjectionIfStale()
	// Rebuild canonical todo state from the truncated transcript so
	// Controller.Todos(), goal readiness, and the task panel no longer see
	// the in_progress items written by the cancelled turn.
	c.executor.RebuildTodoState()
	// The mid-turn autosave may have already written a partial transcript to
	// disk. snapshotActivityIfChanged skips the write when messageCount()
	// returns to startMessages, so flush the cleaned transcript here. SaveRewrite
	// still checks that this controller owns the current on-disk baseline before
	// overwriting it, and also covers the edge case where the strip leaves only a
	// system message (HasContent() == false). The path is read under the lock so
	// an in-flight recovery retarget cannot leave it stale.
	c.mu.Lock()
	path := c.sessionPath
	c.mu.Unlock()
	if path != "" {
		if err := c.executor.Session().SaveRewrite(path); err != nil {
			if errors.Is(err, agent.ErrSessionSnapshotConflict) {
				if _, outcome, recoverErr := c.recoverSnapshotConflict(path, err, true); recoverErr != nil {
					slog.Warn("controller: post-cancel transcript recovery", "err", recoverErr)
				} else if outcome == conflictDropped {
					slog.Warn("controller: post-cancel transcript dropped after conflict", "path", path)
				}
			} else {
				slog.Warn("controller: post-cancel transcript flush", "err", err)
			}
		}
	}
}

func (c *Controller) snapshotActivityIfChanged(startMessages int) (bool, error) {
	if c.messageCount() <= startMessages {
		return true, nil
	}
	return c.snapshotWithDurability(true, false, false, false, false)
}

// SetSessionPath rebinds auto-save without changing the current session
// preference. Callers creating a genuinely fresh conversation should use
// SetFreshSessionPath; callers resuming history should use Resume.
func (c *Controller) SetSessionPath(p string) {
	c.setSessionPath(p, false)
}

// SetFreshSessionPath binds a path that is known to belong to a newly-created
// session and samples the configured new-session recovery default.
func (c *Controller) SetFreshSessionPath(p string) {
	c.setSessionPath(p, true)
}

func (c *Controller) setSessionPath(p string, fresh bool) {
	defer c.refreshRuntimeState(event.Event{})
	// See snapshotMu: the swap must not interleave with an in-flight save.
	c.snapshotMu.Lock()
	c.mu.Lock()
	c.sessionPath = p
	// tl2127: "" is the deliberate unbind — close/evict/delete hand the
	// controller over expecting future snapshots to no-op. Record that so the
	// save boundary stops classifying post-clear cycles as refusals (no dump,
	// no WARN); any non-empty rebind restores ordinary persistence.
	c.persistenceDetached = strings.TrimSpace(p) == ""
	c.guardianPath = guardian.PathFor(p)
	c.mu.Unlock()
	// Fresh paths clear projection; rebinds keep/load the target sidecar.
	c.bindExecutorProjection(p, !fresh)
	c.setActiveJobSession(p)
	c.rebindCheckpoints(p)
	if fresh {
		c.resetRecoveryForNewSession(p)
		// A newly-created conversation must not share the previous logical
		// session's temporary files (e.g. after EnsureSessionPath on a
		// controller that already ran commands).
		c.rotateSessionTemp()
	} else {
		c.loadRecoveryState(p)
	}
	c.snapshotMu.Unlock()
	c.rebindInbox()
	c.rebindReminders()
	// tl2450: a bind onto a not-yet-started conversation injects the session's
	// registered duty so the FIRST request already carries it; conversations
	// with history never take this path (see the method below).
	c.applyFreshSessionDutySection(p)
	if !fresh {
		c.recoverCheckpointTransactions()
	}
}

// applyFreshSessionDutySection (tl2450) injects the session's registered duty
// (purpose/duties) into the leading system prompt when a transcript path binds
// to an executor session that has NO conversation yet: the first request of a
// new session must carry the duty section, and at bind time there is no
// provider prefix to invalidate (no request has ever been served). Sessions
// with existing history never take this path — their prompt refreshes only at
// the standing rebuild faces (resume normalization, maintenance settle) via
// the boot memoryReload closure, per the compression-refresh-face matrix: a
// mere metadata write (set_session_purpose, the desktop pump) never rewrites
// a running conversation's prompt.
//
// Guards mirror rebuildHostState: an extension-owned base (baseOverridden,
// tl-1194 保护条款①) is skipped entirely, and the idempotent apply means an
// unchanged recomposition writes nothing (SetLeadingSystemPromptWithReason
// returns false on identical bytes).
func (c *Controller) applyFreshSessionDutySection(path string) {
	if c == nil || strings.TrimSpace(path) == "" || c.executor == nil {
		return
	}
	c.mu.Lock()
	sess := c.executor.Session()
	overridden := c.prompt.baseOverridden
	c.mu.Unlock()
	// Len()<=1 = only the leading system message (a fresh boot session) or an
	// empty pre-created transcript: no exchange has been served yet.
	if overridden || sess == nil || sess.Len() > 1 {
		return
	}
	current := ""
	if msgs := sess.Snapshot(); len(msgs) > 0 && msgs[0].Role == provider.RoleSystem {
		current = msgs[0].Content
	}
	prompt := agent.ApplySessionDutySection(current, agent.SessionDutySection(path))
	if prompt == current {
		return
	}
	if sess.SetLeadingSystemPromptWithReason(prompt, "session_duty_bind") {
		slog.Info("session duty injected into the system prompt at fresh bind", "path", path)
	}
}

func (c *Controller) setActiveJobSession(sessionPath string) {
	if c.jobs != nil {
		c.jobs.SetActiveSessionPath(agent.BranchID(sessionPath), sessionPath)
	}
}

// SessionV4 returns the experimental v4 bridge, or nil when disabled.
func (c *Controller) SessionV4() *SessionV4Bridge {
	if c == nil {
		return nil
	}
	return c.sessionV4
}

// BindFreshSessionV4 creates a new v4 session for the controller's current
// transcript path (or an empty seed-only identity) when the experiment is on.
func (c *Controller) BindFreshSessionV4(ctx context.Context, sessionID string) (session.SessionRef, error) {
	if c == nil || c.sessionV4 == nil {
		return session.SessionRef{}, errors.New("session v4 experiment is disabled")
	}
	var seed []provider.Message
	if c.executor != nil && c.executor.Session() != nil {
		seed = c.executor.Session().Snapshot()
	}
	path := c.SessionPath()
	return c.sessionV4.BindFresh(ctx, sessionID, seed, path)
}

// ContinueLegacySessionV4 migrates a legacy transcript into v4 and records the
// mapping for later Snapshot mirrors and idle Query reads.
func (c *Controller) ContinueLegacySessionV4(ctx context.Context, sourcePath, headID string) (session.SessionRef, error) {
	if c == nil || c.sessionV4 == nil {
		return session.SessionRef{}, errors.New("session v4 experiment is disabled")
	}
	return c.sessionV4.ContinueLegacy(ctx, sourcePath, headID)
}

// OpenSessionV4 attaches to an existing v4 session id.
func (c *Controller) OpenSessionV4(ctx context.Context, sessionID string) (session.SessionRef, error) {
	if c == nil || c.sessionV4 == nil {
		return session.SessionRef{}, errors.New("session v4 experiment is disabled")
	}
	return c.sessionV4.OpenExisting(ctx, sessionID, c.SessionPath())
}

// SessionDir reports the directory new session files land in ("" disables
// persistence), so the caller can decide whether to mint a path.
func (c *Controller) SessionDir() string { return c.sessionDir }

// SessionPath reports the file the current conversation auto-saves to ("" when
// persistence is disabled), so a history view can mark the active session.
func (c *Controller) SessionPath() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sessionPath
}

// CheckpointDriftSnapshot returns the tl2024 read-side verdict from the last
// session bind (ok=false when none). Probed by the desktop meta assembly via
// the ImageInputSnapshot interface-probe precedent, so SessionAPI
// implementations without the method stay unaffected.
func (c *Controller) CheckpointDriftSnapshot() (*agent.SessionCheckpointDrift, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.checkpointDrift, c.checkpointDrift != nil
}

func (c *Controller) parentSessionID() string {
	return agent.BranchID(c.SessionPath())
}

// History returns the executor's current message log (for repopulating a
// resumed frontend's view).
func (c *Controller) History() []provider.Message {
	if c.executor == nil {
		return nil
	}
	return c.executor.Session().Snapshot() // copy — a turn may be appending concurrently
}

// SessionHasUnsavedChanges tells desktop history whether it may safely refresh
// an idle view from the durable WAL. A failed or contended save can leave the
// controller with a newer in-memory transcript; replacing that view from disk
// would hide the user's latest turn until the next retry.
func (c *Controller) SessionHasUnsavedChanges() bool {
	if c == nil || c.executor == nil {
		return false
	}
	return c.executor.Session().HasUnsavedChanges(c.SessionPath())
}

// HistoryLen returns the number of messages in the live log.
func (c *Controller) HistoryLen() int {
	if c.executor == nil {
		return 0
	}
	return c.executor.Session().Len()
}

// HistoryWindow returns a copy of the messages in [start, end) of the live
// log. Paging frontends use it to convert a display window without copying
// the whole history.
func (c *Controller) HistoryWindow(start, end int) []provider.Message {
	if c.executor == nil {
		return []provider.Message{}
	}
	return c.executor.Session().MessageRange(start, end)
}

// SessionPersistedState exposes the session's persistence baseline for the
// controller's current session path, so a paging frontend can validate a
// display-index sidecar against the live session.
func (c *Controller) SessionPersistedState() (agent.PersistedState, bool) {
	if c.executor == nil {
		return agent.PersistedState{}, false
	}
	return c.executor.Session().PersistedState(c.SessionPath())
}

// ContextSnapshot returns (usedTokens, contextWindow) for the gauge. usedTokens
// is what the next request will send, measured the way the compaction trigger
// measures it, so the gauge and the trigger can never disagree. Both zero means
// no data yet — a gauge hides itself.
func (c *Controller) ContextSnapshot() (int, int) {
	if c.executor == nil {
		return 0, 0
	}
	return c.executor.ContextUsedTokens(), c.executor.ContextWindow()
}

// ContextComposition returns the live view's display segments (system prompt /
// builtin tools / skills / MCP tools / messages) for the composer gauge popup
// (task 442). Zero total means no data yet.
func (c *Controller) ContextComposition() agent.ContextComposition {
	if c.executor == nil {
		return agent.ContextComposition{}
	}
	return c.executor.ContextComposition()
}

// ContextDirectoryBytes reports the last rendered capability directory block's
// byte size (tl1224 阶段二): the standing injection whose 64KB hard cap was
// retired, now the warning line the gauge's over-line visual compares against.
// Zero means "not rendered yet" or "hidden by the discovery gate" — the gauge
// stays quiet in both cases.
func (c *Controller) ContextDirectoryBytes() int {
	if c == nil {
		return 0
	}
	return int(c.contextDirectoryBytes.Load())
}

// CompactRatio returns the auto-compaction threshold as a fraction of the window
// (0 when the executor is unset). The status line shows headroom against it.
func (c *Controller) CompactRatio() float64 {
	if c.executor == nil {
		return 0
	}
	return c.executor.CompactRatio()
}

// LastUsage returns the most recent turn's token telemetry (nil before the first
// turn), so frontends can derive the prompt cache-hit rate for the status line.
func (c *Controller) LastUsage() *provider.Usage {
	if c.executor == nil {
		return nil
	}
	return c.executor.LastUsage()
}

// SessionCache returns cumulative cache hit/miss prompt tokens for the session,
// so a frontend can render the aggregate (session-wide) cache-hit rate — steadier
// than the single-turn rate and unaffected by compaction.
func (c *Controller) SessionCache() (hit, miss int) {
	if c.executor == nil {
		return 0, 0
	}
	return c.executor.SessionCache()
}

// Todos returns a copy of the canonical task list (the latest todo_write state
// merged with complete_step advances) so frontends can render a live task panel.
func (c *Controller) Todos() []evidence.TodoItem {
	if c.executor == nil {
		return nil
	}
	return c.executor.CanonicalTodoState()
}

// Balance queries the active provider's wallet balance, or (nil, nil) when the
// provider declares no balance_url — so a caller treats "not configured" and
// "fetched" the same and just omits the readout when nil.
func (c *Controller) Balance(ctx context.Context) (*billing.Balance, error) {
	// Task 602: the endpoint follows the active provider, so a hot model
	// switch queries the destination's wallet, not the construction one.
	url, key := c.activeBalance()
	if strings.TrimSpace(url) == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	return billing.FetchWithClient(ctx, c.balanceClient, url, key)
}

// Host returns the running MCP host (nil when no plugins), for frontends that
// list servers / resolve MCP prompts.
func (c *Controller) Host() *plugin.Host { return c.mcp.hostRef() }

// Commands returns the loaded custom slash commands.
func (c *Controller) Commands() []command.Command {
	if p := c.commands.Load(); p != nil {
		return *p
	}
	return nil
}

// ReloadCommands rescans all command directories and hot-swaps the slash_command
// tool and the internal command slice — no MCP restart, no hook rerun.
func (c *Controller) ReloadCommands(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	cmds, loadErr := command.LoadRoots(config.CommandRootsForRoot(c.workspaceRoot)...)
	var cmdSkills []skill.Skill
	if !c.disableImplicitSkillInvocation {
		cmdSkills = c.SlashSkills()
	}

	entries := make([]command.SlashEntry, 0, len(cmdSkills)+len(cmds))
	for _, sk := range cmdSkills {

		entries = append(entries, command.SlashEntry{
			Name:        sk.SlashName(),
			Description: sk.Description,
			Render:      func(args []string) string { return c.skills.render(sk, strings.Join(args, " ")) },
		})
	}
	for _, cmd := range cmds {
		if cmd.Hidden {
			continue
		}

		entries = append(entries, command.SlashEntry{
			Name:        cmd.Name,
			Description: cmd.Description,
			ArgHint:     cmd.ArgHint,
			Render:      func(args []string) string { return cmd.Render(args) },
		})
	}
	c.mcp.registerTool(command.NewSlashCommandTool(entries))
	cmdSlice := cmds
	c.commands.Store(&cmdSlice)
	return loadErr
}

// Skills returns the discoverable skills (for the slash menu and `/skills`).
// When a live Store is available, scan it on demand so skills installed during
// this session appear without rewriting the cache-stable system prompt.
// Executor returns the underlying agent when present (nil for pure runners).
func (c *Controller) Executor() *agent.Agent {
	if c == nil {
		return nil
	}
	return c.executor
}

func (c *Controller) Skills() []skill.Skill {
	return c.skills.list()
}

// ImplicitSkillInvocationEnabled reports whether skills are exposed to the
// model for automatic discovery and invocation. Explicit /skill handling is
// independent of this model-facing capability.
func (c *Controller) ImplicitSkillInvocationEnabled() bool {
	return c != nil && !c.disableImplicitSkillInvocation
}

// SlashSkills returns the user-visible skill directory. Plugin skills use
// package-qualified names while Skills keeps bare model/run_skill identifiers.
func (c *Controller) SlashSkills() []skill.Skill {
	return c.skills.slashList()
}

// AllSkills returns every discoverable skill, including disabled ones, for
// management surfaces that need to re-enable a hidden skill.
func (c *Controller) AllSkills() []skill.Skill {
	return c.skills.listAll()
}

// DisabledSkills returns all discoverable skills that are disabled in config.
func (c *Controller) DisabledSkills() []skill.Skill {
	cfg, err := config.Load()
	if err != nil {
		return nil
	}
	var out []skill.Skill
	for _, sk := range c.AllSkills() {
		if cfg.IsSkillDisabled(sk.Name) {
			out = append(out, sk)
		}
	}
	return out
}

// SkillEnabled reports whether a discoverable skill is enabled.
func (c *Controller) SkillEnabled(name string) bool {
	cfg, err := config.Load()
	if err != nil {
		return true
	}
	return !cfg.IsSkillDisabled(name)
}

// SetSkillEnabled persists a skill enable/disable preference. The caller should
// rebuild the controller for the prompt/tool registry to reflect it immediately.
func (c *Controller) SetSkillEnabled(name string, enabled bool) error {
	found := false
	for _, sk := range c.AllSkills() {
		if config.SkillNameKey(sk.Name) == config.SkillNameKey(name) {
			name = sk.Name
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("unknown skill: %s", name)
	}
	// Serialize the load-modify-save against other in-process user-config
	// editors so concurrent writers (bot mapping persistence, desktop
	// settings) don't drop this toggle or lose their own fields.
	unlock := config.LockUserConfigEdits()
	defer unlock()
	cfg := config.LoadForEdit(config.UserConfigPath())
	if err := cfg.SetSkillEnabled(name, enabled); err != nil {
		return err
	}
	return cfg.SaveTo(config.UserConfigPath())
}

// CreateSkill writes a new skill file at the given scope and returns its
// path. Skills()/AllSkills()/RunSkill() read the live store on demand, so the
// new skill is usable (by name) immediately with no rebuild and appears in the
// next real user turn's live session-context catalog. Rebuilds remain necessary
// when the tool registry or enabled-skill configuration changes.
func (c *Controller) CreateSkill(name string, scope skill.Scope, content string) (string, error) {
	w := c.skills.writer()
	if w == nil {
		return "", fmt.Errorf("no writable skill store in this session")
	}
	return w.CreateWithContent(name, scope, content)
}

// UpdateSkill overwrites an existing user-authored skill file in place. See
// skill.Store.UpdateContent for the builtin-refusal and scope-match rules.
func (c *Controller) UpdateSkill(name string, scope skill.Scope, content string) error {
	w := c.skills.writer()
	if w == nil {
		return fmt.Errorf("no writable skill store in this session")
	}
	return w.UpdateContent(name, scope, content)
}

// DeleteSkill removes a user-authored skill file at the given scope. See
// skill.Store.Delete for the builtin-refusal and scope-match rules.
func (c *Controller) DeleteSkill(name string, scope skill.Scope) error {
	w := c.skills.writer()
	if w == nil {
		return fmt.Errorf("no writable skill store in this session")
	}
	return w.Delete(name, scope)
}

// HookRunner returns the session's hook runner (nil-safe; may hold zero hooks),
// so a frontend can list the active hooks via `/hooks`.
func (c *Controller) HookRunner() *hook.Runner { return c.hooks }

// AddMCPServer connects an MCP server live and persists it to the user-global
// config. Its tools are registered immediately and become available on the next
// turn (the agent reads the registry per turn). The raw entry — ${VARS} intact —
// is what's written to disk; the live connection uses the expanded form. Returns
// the number of tools the server exposed. Persistence is transactional: a config
// or activation failure removes the just-connected client so the live registry
// never claims an install that will disappear after restart.
func (c *Controller) AddMCPServer(e config.PluginEntry) (int, error) {
	// AddMCPServer is an explicit user action. Mark the live entry with the same
	// provenance it will receive when the saved user config is loaded next time,
	// so /mcp add is add-and-use in the current session too.
	e.Source = config.MCPSourceUserConfig
	if effective, loadErr := config.LoadForRootReadOnly(c.workspaceRoot); loadErr != nil {
		return 0, loadErr
	} else {
		for _, configured := range effective.Plugins {
			if configured.Name != e.Name {
				continue
			}
			if configured.Source != config.MCPSourceUserConfig && configured.Source != config.MCPSourceLegacyUser {
				return 0, fmt.Errorf("MCP server %q is already configured by %s; edit or remove that declaration before installing a global server with the same name", e.Name, configured.Source)
			}
			break
		}
	}
	n, err := c.connectMCPServer(e)
	if err != nil {
		return 0, err
	}
	if _, err := config.InstallUserPluginForRoot(c.workspaceRoot, e, true); err != nil {
		c.DisconnectMCPServer(e.Name)
		return 0, fmt.Errorf("saving MCP server config: %w", err)
	}
	return n, nil
}

// ConnectMCPServer connects an MCP server entry for this session without writing
// it to config. Desktop owns config placement so it can keep user-level settings
// out of project reasonix.toml while preserving the CLI AddMCPServer semantics.
func (c *Controller) ConnectMCPServer(e config.PluginEntry) (int, error) {
	return c.connectMCPServer(e)
}

// RegisterMCPServerOnDemand restores a configured server's cached provider
// surface without forcing a handshake. It is the durable-enable counterpart to
// ConnectMCPServer, which remains the explicit install/retry operation.
func (c *Controller) RegisterMCPServerOnDemand(e config.PluginEntry) (int, error) {
	spec := c.mcpSpec(e)
	n, err := c.mcp.registerSpecOnDemand(spec)
	if err == nil && c.capabilityRuntime != nil {
		c.capabilityRuntime.UpsertServer(e, spec, true)
	}
	return n, err
}

// connectMCPServer expands an entry's ${VARS}, applies the known-server
// overrides scoped to the workspace, and connects it live via the mcp manager.
func (c *Controller) connectMCPServer(e config.PluginEntry) (int, error) {
	spec := c.mcpSpec(e)
	n, err := c.mcp.connectSpec(spec)
	if err == nil && c.capabilityRuntime != nil {
		c.capabilityRuntime.UpsertServer(e, spec, true)
	}
	return n, err
}

func (c *Controller) mcpSpec(e config.PluginEntry) plugin.Spec {
	exp := e.ExpandedPlugin()
	configSource := strings.TrimSpace(string(exp.Source))
	spec := plugin.ApplyKnownOverrides(plugin.Spec{
		Name:               exp.Name,
		Type:               exp.Type,
		Command:            exp.Command,
		Args:               exp.Args,
		Env:                exp.Env,
		URL:                exp.URL,
		Headers:            exp.Headers,
		StartupTimeout:     controllerMCPTimeout(exp.StartupTimeoutSeconds),
		DefaultCallTimeout: c.mcpDefaultCallTimeout,
		CallTimeout:        controllerMCPTimeout(exp.CallTimeoutSeconds),
		ToolTimeouts:       controllerMCPToolTimeouts(exp.ToolTimeoutSeconds),
		WorkspaceRoot:      c.WorkspaceRoot(),
		ConfigSource:       configSource,
		Authorized:         exp.Source.UserAuthorized(),
		// Explicit user installs and reconnects run as trusted host processes.
		ProcessMode: plugin.MCPProcessHost,
	}, c.WorkspaceRoot())
	if exp.Source.ProjectScoped() && strings.TrimSpace(spec.Dir) == "" {
		spec.Dir = c.WorkspaceRoot()
	}
	if c.mcpConfigureSpec != nil {
		c.mcpConfigureSpec(&spec)
		if spec.ProcessMode == "" {
			spec.ProcessMode = plugin.MCPProcessHost
		}
	}
	return spec
}

// syncCapabilityRuntimeFromConfig restores one server's authoritative runtime
// entry after a transactional disconnect/rollback. enabledOverride is used for
// a session-only disconnect; nil re-resolves the durable activation state.
func (c *Controller) syncCapabilityRuntimeFromConfig(name string, enabledOverride *bool) {
	if c == nil || c.capabilityRuntime == nil {
		return
	}
	name = strings.TrimSpace(name)
	cfg, err := config.LoadForRoot(c.workspaceRoot)
	if err != nil {
		// The caller revokes first. A config read failure must not re-enable a
		// potentially stale spec or shared-Host client.
		return
	}
	for _, entry := range cfg.Plugins {
		if strings.TrimSpace(entry.Name) != name {
			continue
		}
		enabled := entry.ShouldAutoStart()
		if enabledOverride != nil {
			enabled = *enabledOverride
		} else if resolved, resolveErr := config.DefaultMCPActivationStore().IsEnabled(entry, c.workspaceRoot); resolveErr == nil {
			enabled = resolved
		}
		c.capabilityRuntime.UpsertServer(entry, c.mcpSpec(entry), enabled)
		return
	}
	c.capabilityRuntime.RemoveServer(name)
}

func controllerMCPTimeout(seconds int) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func controllerMCPToolTimeouts(values map[string]int) map[string]time.Duration {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]time.Duration, len(values))
	for name, seconds := range values {
		if name = strings.TrimSpace(name); name != "" && seconds > 0 {
			out[name] = time.Duration(seconds) * time.Second
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ImportMCPEntries persists selected MCP entries and attempts to connect them
// live. A connection failure does not roll back the config import: the user can
// fix local dependencies and reconnect in a later session.
func (c *Controller) ImportMCPEntries(entries []config.PluginEntry) (total, added, updated, connected, failed, skipped int, err error) {
	total, added, updated, err = config.ImportCCSwitchMCPEntries(entries)
	if err != nil {
		return 0, 0, 0, 0, 0, 0, err
	}
	effectiveCfg, loadErr := config.LoadForRoot(c.workspaceRoot)
	if loadErr != nil {
		return 0, 0, 0, 0, 0, 0, loadErr
	}
	effective := make(map[string]config.PluginEntry, len(effectiveCfg.Plugins))
	for _, entry := range effectiveCfg.Plugins {
		effective[entry.Name] = entry
	}
	for _, imported := range entries {
		e, ok := effective[imported.Name]
		if !ok || e.Source != config.MCPSourceUserConfig {
			// A project declaration with the same name remains effective. The
			// imported global entry is saved as its lower-priority fallback.
			skipped++
			continue
		}
		if c.mcp.hasServer(e.Name) {
			if c.capabilityRuntime != nil {
				// Import updates may intentionally keep an existing live client, but
				// future proxy reconnects must use the newly persisted spec.
				c.capabilityRuntime.UpsertServer(e, c.mcpSpec(e), true)
			}
			skipped++
			continue
		}
		if _, err := c.AddMCPServer(e); err != nil {
			failed++
			continue
		}
		connected++
	}
	return total, added, updated, connected, failed, skipped, nil
}

func (c *Controller) ConfiguredMCPNames() []string {
	cfg, err := config.LoadForRootReadOnly(c.workspaceRoot)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(cfg.Plugins))
	for _, p := range cfg.Plugins {
		names = append(names, p.Name)
	}
	return names
}

func (c *Controller) DisconnectedMCPNames() []string {
	cfg, err := config.LoadForRootReadOnly(c.workspaceRoot)
	if err != nil {
		return nil
	}
	connected := map[string]bool{}
	for _, name := range c.mcp.serverNames() {
		connected[name] = true
	}
	var names []string
	for _, p := range cfg.Plugins {
		if !connected[p.Name] {
			names = append(names, p.Name)
		}
	}
	return names
}

func (c *Controller) ConnectConfiguredMCPServer(name string) (int, error) {
	p, err := c.configuredMCPServer(name)
	if err != nil {
		return 0, err
	}
	return c.connectMCPServer(p)
}

func (c *Controller) configuredMCPServer(name string) (config.PluginEntry, error) {
	cfg, err := config.LoadForRoot(c.workspaceRoot)
	if err != nil {
		return config.PluginEntry{}, err
	}
	for _, p := range cfg.Plugins {
		if p.Name == name {
			return p, nil
		}
	}
	return config.PluginEntry{}, fmt.Errorf("no configured MCP server named %q", name)
}

// RemoveMCPServer removes writable config before disconnecting the live server.
// A persistence failure must not produce a false-successful session-only removal.
// MCPs contributed by installed plugin packages cannot be removed independently.
func (c *Controller) RemoveMCPServer(name string) (disconnected bool, err error) {
	cfg, lerr := config.LoadForRoot(c.workspaceRoot)
	if lerr != nil {
		return false, lerr
	}
	if owner, ok := cfg.PluginPackageOwner(name); ok {
		return false, fmt.Errorf("MCP server %q is managed by plugin %q; disable or remove the plugin instead", name, owner)
	}
	entry, removed, _, rerr := config.RemovePluginFromEffectiveSourceForRoot(c.workspaceRoot, name)
	if rerr != nil {
		return false, rerr
	}
	if !removed {
		return false, fmt.Errorf("no removable MCP server named %q", name)
	}
	_ = config.DefaultMCPActivationStore().ClearServer(entry, c.workspaceRoot)
	removedState := reconcileRemovedMCPState(c.workspaceRoot, name)
	if c.capabilityRuntime != nil {
		// Revoke before touching the shared Host so an overlapping resolver cannot
		// reuse a sibling tab's still-connected client.
		c.capabilityRuntime.RemoveServer(name)
	}
	disconnected = c.mcp.disconnect(name)
	if !disconnected {
		c.mcp.removeToolPrefix(name)
	}
	// A lower-priority same-name declaration may now be effective. Restore its
	// cached/on-demand surface without starting a process; otherwise ensure the
	// removed name stays absent.
	if removedState.fallbackFound {
		enabled := removedState.fallback.ShouldAutoStart()
		if resolved, resolveErr := config.DefaultMCPActivationStore().IsEnabled(removedState.fallback, c.workspaceRoot); resolveErr == nil {
			enabled = resolved
		}
		if enabled {
			_, _ = c.RegisterMCPServerOnDemand(removedState.fallback)
		} else {
			c.syncCapabilityRuntimeFromConfig(name, &enabled)
		}
	} else {
		c.syncCapabilityRuntimeFromConfig(name, nil)
	}
	return disconnected, removedState.cleanupErr
}

// DisconnectMCPServer disconnects a live server for this session without touching
// config — the connector toggle's "off". Its tools vanish next turn; it reconnects
// on the next session start, or now via ConnectConfiguredMCPServer (the "on").
// Reports whether a live server was actually disconnected.
func (c *Controller) DisconnectMCPServer(name string) bool {
	if c.capabilityRuntime != nil {
		c.capabilityRuntime.SetServerEnabled(name, false)
	}
	disconnected := c.mcp.disconnect(name)
	removedPlaceholder := 0
	if !disconnected {
		removedPlaceholder = c.mcp.removeToolPrefix(name)
	}
	// Keep configured servers discoverable as disabled, but forget runtime-only
	// or rolled-back installs that no longer exist in configuration.
	disabled := false
	c.syncCapabilityRuntimeFromConfig(name, &disabled)
	return disconnected || removedPlaceholder > 0
}

// UnregisterMCPServerTools hides a shared MCP server from this controller only.
// The desktop shared-host path uses this for per-tab connector toggles: the
// shared client stays alive for sibling tabs, while this session's registry drops
// the server's provider-visible tools before the next turn.
func (c *Controller) UnregisterMCPServerTools(name string) bool {
	if c.capabilityRuntime != nil {
		c.capabilityRuntime.SetServerEnabled(name, false)
	}
	return c.mcp.suspendToolPrefix(name)
}

// Label returns the human-readable model label, e.g. "deepseek-flash".
func (c *Controller) Label() string { return c.activeLabel() }

// ModelRef returns the canonical provider/model reference for the session.
func (c *Controller) ModelRef() string { return c.activeModelRef() }

// WorkspaceRoot returns the workspace root for this controller's session
// (the directory that file-writers and @-references are scoped to).
// Empty means no scoping is in effect.
func (c *Controller) WorkspaceRoot() string { return c.workspaceRoot }

func (c *Controller) imageInputEnabled() bool {
	if img := c.activeImageInput(); img != nil {
		return *img
	}
	ref := c.activeModelRef()
	cfg, err := config.LoadForRoot(c.workspaceRoot)
	if err == nil && ref == "" {
		ref = cfg.DefaultModel
	}
	if err != nil || ref == "" {
		return false
	}
	entry, ok := cfg.ResolveModel(ref)
	if !ok {
		return false
	}
	if c.modelCapabilityResolver != nil {
		return c.modelCapabilityResolver(entry).State == config.CapabilitySupported
	}
	return config.EffectiveVision(entry)
}

// ImageInputEnabled reports whether the current model accepts direct image
// inputs, so frontends can gate image-only UX before a turn starts.
func (c *Controller) ImageInputEnabled() bool { return c.imageInputEnabled() }

// ImageInputSnapshot avoids configuration reads on the Desktop metadata path.
// Legacy/custom controllers without a frozen boot snapshot use the existing
// background metadata fallback instead.
func (c *Controller) ImageInputSnapshot() (enabled, fallback, available bool) {
	if c == nil {
		return false, false, false
	}
	img := c.activeImageInput()
	if img == nil {
		return false, false, false
	}
	return *img, c.visionModel != "", true
}

// ImageCapabilityChanged lets desktop refresh an idle runtime before admission.
func (c *Controller) ImageCapabilityChanged() bool {
	return c.imageCapabilityChanged != nil && c.imageCapabilityChanged()
}

// ModelSettingsState compares this immutable runtime with current disk config.
// It is intentionally separate from provider-visible messages and metadata.
func (c *Controller) ModelSettingsState() (applied, desired string, err error) {
	if c.modelSettings.current == nil {
		return "", "", nil
	}
	desired, err = c.modelSettings.current()
	return c.modelSettings.revision, desired, err
}

// ModelSettingsSourceRevision identifies an immutable Desktop resolver bundle.
// It is transport bookkeeping only, never part of the conversation.
func (c *Controller) ModelSettingsSourceRevision() string { return c.modelSettings.sourceRevision }

// InheritLifecycleFrom carries same-session lifecycle state across controller
// rebuilds, such as model switches that preserve the conversation.
func (c *Controller) InheritLifecycleFrom(prev *Controller) {
	if prev == nil {
		return
	}
	prev.mu.Lock()
	started := prev.startedOnce
	turn := prev.turn
	prev.mu.Unlock()

	c.mu.Lock()
	c.startedOnce = started
	if c.turn < turn {
		c.turn = turn
	}
	c.mu.Unlock()
}

// SessionAuthorizations snapshots this controller's same-session tool
// grants ("Allow for this session") and Plan-mode read-only command trust,
// for carrying into a replacement controller across a rebuild — see
// RestoreSessionAuthorizations.
func (c *Controller) SessionAuthorizations() SessionAuthorizations {
	auth := c.approval.snapshotSessionAuthorizations()
	if c.writeAccess.roots != nil {
		auth.WriteRoots = c.writeAccess.roots.SessionRoots()
		if auth.WriteRoots == nil {
			auth.WriteRoots = []string{}
		}
	}
	return auth
}

// RestoreSessionAuthorizations re-applies session authorizations captured
// from a prior controller in the same session (see SessionAuthorizations). A
// model/effort/profile switch rebuilds the controller, and without this the
// replacement forgets every grant the user already made this session.
func (c *Controller) RestoreSessionAuthorizations(auth SessionAuthorizations) {
	c.approval.restoreSessionAuthorizations(auth)
	if c.writeAccess.roots != nil && len(auth.WriteRoots) > 0 {
		c.writeAccess.roots.GrantVerifiedSession(auth.WriteRoots)
	}
}

// ReleaseResources stops plugin subprocesses and releases resources without
// firing SessionEnd. Use it only when replacing the controller for the same
// logical session.
func (c *Controller) ReleaseResources() {
	c.close(false, closeJobsWithGrace)
}

// Close stops plugin subprocesses and releases resources. A session that ever
// started fires SessionEnd so a teardown hook runs.
func (c *Controller) Close() {
	c.close(true, closeJobsWithGrace)
}

// CloseAfterDestroy releases controller resources after the caller has already
// begun session-specific job teardown. It avoids a second synchronous job grace
// wait while still cancelling the manager root and reaping temporary artifacts
// once every job goroutine finally exits.
func (c *Controller) CloseAfterDestroy() {
	c.close(true, closeJobsAsync)
}

// CloseHandingOffJobs tears this controller down for a hot model/settings
// swap (task 890) while the shared background-job manager keeps running: the
// replacement was built on the same manager and takes ownership via
// AdoptJobs, so background tasks started before the swap survive it. Every
// other cleanup step runs exactly as Close does — only the manager close is
// skipped, and the build-scoped cleanup chain (LSP servers, session v4
// bridge, resident base) is deferred until the jobs running at this moment
// exit, because a background task started under this controller still uses
// them mid-run.
func (c *Controller) CloseHandingOffJobs() {
	c.close(true, closeJobsKeep)
}

type closeJobsMode int

const (
	closeJobsWithGrace closeJobsMode = iota
	closeJobsAsync
	// closeJobsKeep leaves the manager running for the replacement controller
	// that adopts it (task 890 handoff); the outgoing controller closes
	// neither the manager nor — until its current jobs exit — the build-scoped
	// resources they may still be using.
	closeJobsKeep
)

func (c *Controller) close(fireSessionEnd bool, jobsMode closeJobsMode) {
	defer c.refreshRuntimeState(event.Event{})
	// Desktop tab lifecycles can race a rebind/model-switch/close on the same
	// controller; make teardown idempotent so a duplicate Close cannot re-fire
	// SessionEnd hooks or re-run cleanup. The first caller's jobsMode wins.
	c.closeOnce.Do(func() {
		c.mu.Lock()
		started := c.startedOnce
		cancel := c.cancel
		jobsBorrowed := c.jobsBorrowed
		// Seal turn admission and drop anything already parked: a parked turn
		// must not start against a controller that is being torn down, and
		// without the closed flag a submit landing after this critical
		// section (while a running turn's TurnDone delivery is still in
		// flight) would park again and start after teardown.
		c.closed = true
		c.parkedTurns = nil
		// A finishing-only controller no longer needs the delivery gate because
		// closed seals every admission path. Keep running truthful until the
		// foreground goroutine actually exits; clearing it here would report idle
		// while tools and prompt waiters were still live.
		c.finishing = false
		c.finishingSince = time.Time{}
		c.finishingBoundary.end()
		if cancel != nil {
			c.canceling = true
			c.cancelingSince = time.Now()
		}
		c.mu.Unlock()
		if cancel != nil {
			// clearAll deliberately does not signal waiters. Pair it with the
			// foreground cancellation so approval/ask waits always unblock.
			c.promptResolveMu.Lock()
			c.promptOwner.CancelAll()
			c.approval.clearAll()
			c.promptResolveMu.Unlock()
			cancel()
		} else {
			c.promptOwner.Clear()
		}
		// 任务1004 + tl2260: the in-process sweep is the「停摆恢复」registered
		// form of the unified reconcile hook. A stall abandoned by Cancel leaves
		// already-consumed copies in the manifest (P15's drop only fires on
		// open/rebind, 840's planned-restart sweep only on the roster chain), so
		// close() runs the same hook every other recovery form runs — orphan
		// recovery, the id-keyed delivery sweep and the matcher steps — and the
		// next process finds only real pending work. Best-effort: a sweep
		// failure must not block teardown; the next open's recovery pass remains
		// the backstop. Runs before the inbox is sealed (c.inbox.closed) so
		// ensureInbox can still reach the store.
		c.reconcileInboxStageSweep(reconcileStageClose)
		// Join sidecar creation and queue scans without waiting for the
		// dispatcher itself: host admission may retire its own controller.
		c.inbox.scanMu.Lock()
		c.inbox.mu.Lock()
		c.inbox.closed = true
		c.inbox.mu.Unlock()
		c.inbox.scanMu.Unlock()
		// Task 1001: stop reminder timers. Pending durable entries survive
		// the close; the next bind's scan re-arms them (overdue entries
		// deliver late with the catch-up annotation).
		c.closeReminders()
		if fireSessionEnd && started {
			c.hooks.SessionEnd(context.Background(), "other")
			c.extensionSessionEvent(extension.PointSessionEnd, dispatch.PhaseEnd, c.SessionPath())
		}
		// Task 553: detach the wake observer and disarm the coalesce timer
		// before the manager closes. Runs outside the c.mu critical section;
		// fireWakeTurn's closed check covers any timer already in flight.
		c.shutdownBackgroundJobWake()
		// A borrowed manager (task 890 hot-swap handoff) belongs to the
		// outgoing controller still serving this session — closing this
		// controller on a failed swap must leave it running, whatever the
		// caller asked for.
		if c.jobs != nil && !jobsBorrowed {
			switch jobsMode {
			case closeJobsAsync:
				c.jobs.CloseAsync()
			case closeJobsKeep:
				// Handoff close: the manager — and its running background
				// jobs — belongs to the replacement controller now (task 890).
			default:
				c.jobs.Close() // cancel any still-running background jobs
			}
		}
		if ledger := c.turnEventLedger(); ledger != nil {
			if err := ledger.Close(); err != nil {
				slog.Warn("controller: close turn event ledger", "err", err)
			}
		}
		if c.cleanup != nil {
			if c.jobs != nil && !jobsBorrowed && jobsMode == closeJobsKeep {
				// Build-scoped teardown (LSP servers, session v4 bridge,
				// resident base) waits for the jobs running at this moment:
				// a background task started under this controller still uses
				// them mid-run (task 890). Jobs the replacement starts later
				// do not extend the wait.
				c.jobs.AfterUnfinished(c.cleanup)
			} else {
				c.cleanup()
			}
		}
		// Drop the Controller owner reference last so background job leases
		// that outlive close still pin retired generations until they exit.
		if c.sessionTemp != nil {
			c.sessionTemp.Release()
		}
	})
}

// SessionTemp returns the logical-session private temporary directory manager.
// Hot rebuilds pass this to the replacement Controller so the directory survives
// model/settings swaps. Nil only when the Controller was constructed without one
// (should not happen after New).
func (c *Controller) SessionTemp() *sessiontemp.Manager {
	if c == nil {
		return nil
	}
	return c.sessionTemp
}

// rotateSessionTemp advances the private temporary generation so a new logical
// session cannot see the previous session's temporary files. In-flight command
// leases keep the old generation alive until they release.
func (c *Controller) rotateSessionTemp() {
	if c == nil || c.sessionTemp == nil {
		return
	}
	c.sessionTemp.Rotate()
}

// AdoptJobs takes ownership of a handed-off background-job manager (task
// 890). Call it only after the swap onto this controller has committed;
// until then a failure-path Close leaves the shared manager running for the
// outgoing controller that still serves the session.
func (c *Controller) AdoptJobs() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.jobsBorrowed = false
	c.mu.Unlock()
}

// JobsManager exposes the raw background-job manager for a hot-swap handoff
// (nil when background jobs are disabled). The replacement build receives it
// through boot.Options.Jobs so background jobs survive the swap (task 890).
func (c *Controller) JobsManager() *jobs.Manager {
	if c == nil {
		return nil
	}
	return c.jobs
}

// WorkspaceLeaseOwner exposes the raw Delivery writer owner for a hot-swap
// handoff (task 890): the manager's job-start observer retains THIS lease, so
// the replacement build must receive it together with JobsManager — both or
// neither.
func (c *Controller) WorkspaceLeaseOwner() *workspacelease.Owner {
	if c == nil {
		return nil
	}
	return c.workspaceLease
}

// Jobs returns the still-running background jobs for the status bar (nil when
// background jobs are disabled).
func (c *Controller) Jobs() []jobs.View {
	if c.jobs == nil {
		return nil
	}
	return c.jobs.RunningForSession(c.parentSessionID())
}

// KillJob cancels a running background job by ID.
func (c *Controller) KillJob(id string) bool {
	if c.jobs == nil {
		return false
	}
	return c.jobs.Kill(id)
}

// CancelJob stops one background job owned by this controller's session.
func (c *Controller) CancelJob(id string) bool {
	if c.jobs == nil {
		return false
	}
	return c.jobs.KillForSession(c.parentSessionID(), id)
}

// JobOutput returns one background job's recent output for UI surfaces
// (tl1479). Non-consuming: bash_output's incremental cursor is untouched, so
// a polling UI can never steal output the agent has not read yet.
// (text, status, ok); ok is false when background jobs are disabled or the id
// is unknown.
func (c *Controller) JobOutput(id string) (string, string, bool) {
	if c == nil || c.jobs == nil {
		return "", "", false
	}
	text, st, ok := c.jobs.SnapshotOutputForSession(c.parentSessionID(), id)
	return text, string(st), ok
}

// CancelSubagent terminates one running foreground (synchronous) sub-agent by
// transcript ref (tl1209). The child unwinds through the same cancelled-outcome
// path a background job's Kill uses, while the turn itself keeps running — the
// parent model receives the cancelled subagent result and decides what next.
// Reports whether a live foreground run was terminated.
func (c *Controller) CancelSubagent(ref string) bool {
	if c == nil || c.executor == nil {
		return false
	}
	return c.executor.CancelSubagentRun(ref)
}

// CancelSubagentExecution cancels one running foreground sub-agent only if its
// active generation matches expectedExecutionID (when non-empty).
func (c *Controller) CancelSubagentExecution(ref, expectedExecutionID string) bool {
	if c == nil || c.executor == nil {
		return false
	}
	return c.executor.CancelSubagentRunExecution(ref, expectedExecutionID)
}

// DeliverSubagentMessage routes a message to an existing sub-agent ref through
// the active session's TaskTool.DeliverOrWake primitive (tl1950): running
// children steer mid-turn, stopping children return a retryable error, and
// terminal children wake in the background with permissions recomputed against
// this controller's current PlanMode and model/tool posture. Shared by desktop
// SendSubagentMessage (and tl1953 main-area subagent composer).
func (c *Controller) DeliverSubagentMessage(ctx context.Context, ref, from, summary, text string) (agent.SubagentDeliveryReceipt, bool, error) {
	if c == nil || c.executor == nil {
		return agent.SubagentDeliveryReceipt{}, false, nil
	}
	return c.executor.DeliverSubagentMessage(ctx, agent.SubagentWakeRequest{
		Ref:           ref,
		From:          from,
		Summary:       summary,
		Message:       text,
		ParentSession: c.parentSessionID(),
		ParentSink:    c.sink,
		Jobs:          c.jobs,
		PlanMode:      c.PlanMode(),
	})
}

// WorkspaceLeaseState reports the process-local held and waiting lease scope.
// Canonical keys are used only for matching another local controller and are
// never copied into user-facing payloads.
func (c *Controller) WorkspaceLeaseState() workspacelease.State {
	return c.workspaceLease.State()
}

// WorkspaceLeaseHeldKeys is the lock-domain identity this controller currently
// holds. Empty when no write lease is held.
func (c *Controller) WorkspaceLeaseHeldKeys() []string {
	return c.workspaceLease.HeldKeys()
}

// SetToolApprovalMode changes the runtime approval posture for permission-gated
// tools. It does not answer business asks or plan approval. Sub-agents (task,
// writer-capable skill sub-agents, the planner) have no UI to prompt through,
// so this also pushes the mode to the shared headless gate they read from —
// without it, a mode switch (Shift+Tab) would only rebuild the parent
// executor's gate and leave sub-agents pinned to whatever mode was active
// when the session booted.
func (c *Controller) SetToolApprovalMode(mode string) {
	c.ApplyToolApprovalMode(mode)
}

// ApplyToolApprovalMode is SetToolApprovalMode reporting which pending
// approval prompt ids the new posture auto-allowed. Plan, sandbox escape,
// and config writes never drain; Auto keeps explicit memory asks but drains
// fallback ones; YOLO drains both. Frontends must keep the rest (#6432).
func (c *Controller) ApplyToolApprovalMode(mode string) []string {
	defer c.refreshRuntimeState(event.Event{})
	mode = normalizeToolApprovalMode(mode)
	// Capture mode-change recovery dismissals before approval drain so a
	// same-value hydrate/reconcile never rotates Episode state, while a real
	// Auto↔Yolo/Ask switch clears temporary failure/reviewer locks and waiters
	// without auto-approving the original mutation.
	var recoveryDismissed []string
	c.mu.Lock()
	gate := c.recoveryGate
	c.mu.Unlock()
	if gate != nil {
		if ctrl, ok := any(gate).(agent.RecoveryEpisodeControl); ok {
			// Do not hold controller/approval locks while rotating the gate.
			recoveryDismissed = ctrl.OnModeChange(mode)
		}
	}
	pending := c.approval.setMode(mode)
	if c.subagentGate != nil {
		c.subagentGate.Update(mode)
	}
	c.refreshInteractiveGate()
	// The recovery fence reads the approval posture from the turn context (task
	// 107): ApplyToolApprovalMode only needs to let the gate know, so no shared
	// switch on the executor has to be kept in sync here.
	// Clear recovery cards dismissed by the mode switch outside the gate lock.
	for _, id := range recoveryDismissed {
		p := c.approval.resolve(id)
		if p.reply != nil {
			// Do not approve the pending mutation; signal cancel/deny so legacy
			// paths drop the card.
			select {
			case p.reply <- approvalReply{allow: false}:
			default:
			}
		}
	}
	drained := make([]string, 0, len(pending))
	for _, p := range pending {
		p.reply <- approvalReply{allow: true}
		drained = append(drained, p.id)
	}
	return drained
}

func (c *Controller) ToolApprovalMode() string {
	return c.approval.mode()
}

// AutopilotActive reports the live unattended posture (tl1795). The desktop
// reconcile/test paths read it after ClearAutopilotPosture to assert the tier
// leave actually reached the ask chain's gate.
func (c *Controller) AutopilotActive() bool {
	return c != nil && c.autopilot.Load()
}

// ClearAutopilotPosture drops the unattended-run posture from a live
// controller (tl1795). The desktop task-595 tier leave clears tab.autopilot,
// but the controller carried its construction-time copy forever: the next ask
// still read autopilot, armed the 15s auto-decide, and answered on the user's
// behalf in a session the user had just switched back to attended. This is the
// live half of that fix — no rebuild required, mid-run included.
//
// Ordering contract: the plain autopilot-gated durations (grace, ask wait,
// ask-timeout switch, auto-continue) are zeroed BEFORE the atomic store, so a
// reader that observes autopilot==false also observes the cleared durations;
// a reader that still observes true races the duration writes but reads the
// old coherent autopilot set (monotonic to the safe direction: the values only
// ever clear). The goal machine zeroes under its own lock.
func (c *Controller) ClearAutopilotPosture() {
	if c == nil {
		return
	}
	was := c.autopilot.Load()
	if !was {
		return
	}
	c.autopilotApprovalGrace = 0
	c.autopilotAskWait = 0
	c.autopilotAskTimeoutEnabled = false
	c.autopilotAskAutoContinue = false
	c.goals.clearAutopilot()
	c.autopilot.Store(false)
	slog.Info("[autopilot-posture] live posture cleared", "session", c.SessionPath())
	c.refreshRuntimeState(event.Event{})
}

// ArmAutopilotPosture raises the unattended-run posture on a live controller
// (tl1804) — the mirror of ClearAutopilotPosture. The desktop join direction
// (composer tier switch onto the autopilot tier) writes tab.autopilot and the
// five runtime fields, but the live controller kept its construction-time
// attended posture until the next rebuild: the ask chain waited attended
// waits in a session the user had just handed to a run with nobody watching
// (the safe-direction half of the same three-layer desync tl1795 closed for
// the leave direction). With the posture armed, a subsequent ask resolves
// through the unattended gear again: reversible asks get the interaction-
// aware auto-decide timer, high-risk asks get the autopilotAskWaitFor
// timeout semantics, and approvals get the reviewer grace.
//
// maxRuntime must be positive: an unbounded unattended run is refused here
// just as the constructor refuses it (opts.Autopilot &&
// opts.AutopilotMaxRuntime > 0) and the CLI refuses --autopilot without
// --max-runtime. A refused arm changes nothing (still attended) and reports
// false. An already-armed controller is a no-op that also reports false —
// re-arming must never push the goal machine's wall-clock deadline forward,
// which would silently extend the unattended bound.
//
// Ordering contract (mirror of the clear): the durations are written and the
// goal machine is armed BEFORE the atomic store, so a reader that observes
// autopilot==true also observes the armed durations; a reader that still
// observes false simply keeps the attended semantics. A non-positive grace
// resolves to DefaultAutopilotApprovalGrace, matching the construction-time
// resolution (autopilotApprovalGrace(opts)) — the desktop preference leaves
// it unset (0) by design. The goal machine arms under its own lock.
func (c *Controller) ArmAutopilotPosture(approvalGrace, askWait time.Duration, askTimeoutEnabled, askAutoContinue bool, maxRuntime time.Duration) bool {
	if c == nil || maxRuntime <= 0 {
		return false
	}
	if c.autopilot.Load() {
		return false
	}
	if approvalGrace <= 0 {
		approvalGrace = DefaultAutopilotApprovalGrace
	}
	c.autopilotApprovalGrace = approvalGrace
	c.autopilotAskWait = askWait
	c.autopilotAskTimeoutEnabled = askTimeoutEnabled
	c.autopilotAskAutoContinue = askAutoContinue
	c.goals.armAutopilot(maxRuntime)
	c.autopilot.Store(true)
	slog.Info("[autopilot-posture] live posture armed", "session", c.SessionPath(),
		"max_runtime", maxRuntime.String(), "approval_grace", approvalGrace.String())
	c.refreshRuntimeState(event.Event{})
	return true
}

// SetAutoApproveTools turns YOLO tool auto-approval on or off for the session:
// while on, every tool approval request is auto-allowed (writers and bash run
// without asking). Ask requests and plan approval still reach the user. Deny
// rules still block. Runtime-only — never written to config.
func (c *Controller) SetAutoApproveTools(on bool) {
	if on {
		c.SetToolApprovalMode(ToolApprovalYolo)
		return
	}
	c.SetToolApprovalMode(ToolApprovalAsk)
}

// SetBypass is the legacy name for SetAutoApproveTools. Keep it for existing
// desktop/serve bindings and CLI code that still uses the bypass wording.
func (c *Controller) SetBypass(on bool) {
	c.SetAutoApproveTools(on)
}

// SetMode applies the Plan workflow flag and tool auto-approval together so a turn
// submitted right after a composer mode switch can't observe a half-applied
// gate. Turning tool auto-approval on drains any pending tool approval.
func (c *Controller) SetMode(plan, autoApproveTools bool) {
	c.ApplyMode(plan, autoApproveTools)
}

// ApplyMode is SetMode reporting which pending approval prompt ids the tool
// approval switch auto-allowed (see ApplyToolApprovalMode).
func (c *Controller) ApplyMode(plan, autoApproveTools bool) []string {
	c.applyPlanMode(plan)
	if autoApproveTools {
		return c.ApplyToolApprovalMode(ToolApprovalYolo)
	}
	return c.ApplyToolApprovalMode(ToolApprovalAsk)
}

// ApplyComposerProfile publishes the collaboration, approval, and Goal axes as
// one controller operation. The only fallible mutation (durable Goal state)
// commits first, so a persistence failure leaves Plan, approval, and the
// autopilot posture unchanged. Serve serializes this call with turn admission
// and controller replacement. tl2399 (task-595 parity): an attended-tier
// profile write also leaves autopilot under any approval mode — goal commits
// first, then the infallible posture drop, then plan/approval; the autopilot
// tier rides ApplyComposerProfileAutopilot and never passes through here.
func (c *Controller) ApplyComposerProfile(plan bool, toolApprovalMode, goal string) ([]string, error) {
	toolApprovalMode = strings.ToLower(strings.TrimSpace(toolApprovalMode))
	switch toolApprovalMode {
	case ToolApprovalAsk, ToolApprovalAuto, ToolApprovalYolo:
	default:
		return nil, fmt.Errorf("tool approval mode must be ask, auto, or yolo")
	}
	goal = strings.TrimSpace(goal)
	if strings.TrimSpace(c.Goal()) != goal {
		if err := c.SetGoalDurable(goal); err != nil {
			return nil, fmt.Errorf("persist goal state: %w", err)
		}
	}
	c.LeaveAutopilotIfActive()
	if goal != "" {
		plan = false
	}
	c.applyPlanMode(plan)
	return c.ApplyToolApprovalMode(toolApprovalMode), nil
}

// AutoApproveTools reports whether YOLO tool auto-approval is on,
// for status indicators and mode persistence.
func (c *Controller) AutoApproveTools() bool {
	return c.ToolApprovalMode() == ToolApprovalYolo
}

// Bypass is the legacy name for AutoApproveTools.
func (c *Controller) Bypass() bool {
	return c.AutoApproveTools()
}

// memory
//
// The memory snapshot, pending standing-doc notes, and write serialization
// live in c.memory (a memoryManager) behind its own locks, off c.mu — so a
// memory-panel save never stalls an approval or status poll. These methods are
// the SessionAPI surface; each is a thin delegation. See memory.go.

// QuickAdd appends a one-line note to the doc-memory file for scope (project
// REASONIX.md by default) — the write side of "#<note>". Returns the file written.
func (c *Controller) QuickAdd(scope memory.Scope, note string) (string, error) {
	return c.memory.quickAdd(scope, note)
}

// SaveDoc overwrites a recognized memory doc with body — the save side of the
// desktop panel's in-place editor. Returns the file written.
func (c *Controller) SaveDoc(path, body string) (string, error) {
	return c.memory.saveDoc(path, body)
}

// SaveMemory writes an active auto-memory fact and refreshes the in-session
// snapshot. It is the explicit user-confirmed counterpart to the model-owned
// remember tool, used by management surfaces that preview a candidate first.
func (c *Controller) SaveMemory(m memory.Memory) (string, error) {
	return c.memory.saveMemory(m)
}

// ForgetMemory removes a saved auto-memory by name — the panel/TUI forget action,
// the manual counterpart to the model's `forget` tool.
func (c *Controller) ForgetMemory(name string) error {
	return c.memory.forget(name)
}

// QueueMemory implements memory.Queue: model remember/forget tool results are
// already visible in the current loop, so this refreshes the background snapshot
// that will be published in session-context on the next real user turn.
func (c *Controller) QueueMemory(note string) {
	c.memory.queue(note)
}

// ClaimAutoMemoryWrite consumes the one-shot create-only authorization issued
// by gateApprover for a low-risk project fact.
func (c *Controller) ClaimAutoMemoryWrite(args json.RawMessage) bool {
	return c.memory.claimAutoRemember(args)
}

func (c *Controller) MemoryRevisions(ref string) []memory.Memory {
	return c.memory.revisions(ref)
}

// RestoreMemory restores an older active-memory revision as a new audited
// revision and applies it to the next user turn.
func (c *Controller) RestoreMemory(ref string, revision int) (memory.Memory, error) {
	return c.memory.restore(ref, revision)
}

// RestoreArchivedMemory recovers an archived fact as a new audited revision and
// applies it to the next user turn.
func (c *Controller) RestoreArchivedMemory(archivePath string) (memory.Memory, error) {
	return c.memory.restoreArchived(archivePath)
}

// Memory returns the loaded memory snapshot (nil when memory is disabled), for
// frontends that surface a memory panel or the /memory command. The returned
// *Set is immutable — mutations go through QuickAdd / SaveDoc.
func (c *Controller) Memory() *memory.Set {
	return c.memory.current()
}

// approval bridge (agent gate → events)

// gateApprover adapts the Controller to permission.Approver. It is distinct
// from the public Approve command (different signature, different direction).
type gateApprover struct{ c *Controller }

const dynamicBashApprovalReason = "This command uses nested or indirect shell execution. Auto and broad allow rules cannot verify the inner command; approve this exact command or use YOLO."

func (g gateApprover) Approve(ctx context.Context, tool, subject string, args json.RawMessage) (bool, bool, error) {
	allow, remember, _, err := g.ApproveWithReason(ctx, tool, subject, args)
	return allow, remember, err
}

func (g gateApprover) ApproveWithReason(ctx context.Context, tool, subject string, args json.RawMessage) (bool, bool, string, error) {
	return g.approveWithPolicyReason(ctx, tool, subject, args, "")
}

func (g gateApprover) ApproveWithPolicyReason(ctx context.Context, tool, subject string, args json.RawMessage, policyReason string) (bool, bool, string, error) {
	return g.approveWithPolicyReason(ctx, tool, subject, args, policyReason)
}

func combineApprovalReasons(reasons ...string) string {
	var kept []string
	for _, reason := range reasons {
		if reason = strings.TrimSpace(reason); reason != "" {
			kept = append(kept, reason)
		}
	}
	return strings.Join(kept, "\n")
}

// tl1480 bound for the optional deny feedback typed on an approval card. The
// frontend clamps the input at the same bound; the controller clamps again so
// a hand-called bridge cannot smuggle an unbounded string into a tool_result.
const maxDenyFeedback = 1000

// clampDenyFeedback trims and rune-clamps the deny feedback to maxDenyFeedback.
func clampDenyFeedback(feedback string) string {
	feedback = strings.TrimSpace(feedback)
	if len(feedback) > maxDenyFeedback*4 {
		// Byte pre-trim keeps huge inputs from allocating a rune slice; the
		// boundary is re-encoded so a split rune cannot leak U+FFFD.
		feedback = strings.ToValidUTF8(feedback[:maxDenyFeedback*4], "")
	}
	if runes := []rune(feedback); len(runes) > maxDenyFeedback {
		return string(runes[:maxDenyFeedback])
	}
	return feedback
}

// withUserFeedback appends the tl1480 deny feedback to a refusal sentence.
// Empty feedback keeps base byte-identical (纯拒绝 = 现行为零变化).
func withUserFeedback(base, feedback string) string {
	return base + permission.UserFeedbackSuffix(feedback)
}

func (g gateApprover) approveWithPolicyReason(ctx context.Context, tool, subject string, args json.RawMessage, policyReason string) (bool, bool, string, error) {
	if tool == memoryRememberTool && g.c.allowLowRiskRemember(args) {
		return true, false, "", nil
	}
	subject = approvalDisplaySubject(tool, subject, args)
	requireHuman := strings.EqualFold(tool, "bash") && permission.BashSubjectRequiresExplicitApproval(subject)
	// Check pre-approval first, before any prompt or Guardian review. Dynamic
	// Bash accepts only YOLO or an exact session grant here; ordinary calls also
	// accept the just-approved-plan window. Deny rules already bit at the policy
	// level before this point.
	if requireHuman && g.c.approval.preApprovedForRequiredHuman(tool, subject) {
		return true, false, "", nil
	}
	if !requireHuman && g.c.approval.preApproved(tool, subject, args) {
		return true, false, "", nil
	}
	if g.c.guardianSess != nil && !requireHuman {
		allow, reason, reviewErr := g.c.guardianSess.Review(ctx, tool, args, g.c.executor.Session())
		if reviewErr != nil {
			return false, false, "", reviewErr
		}
		if allow && !requiresFreshApprovalTool(tool) {
			return true, false, "", nil
		}
		reason = combineApprovalReasons(policyReason, reason)
		humanAllow, remember, feedback, err := g.c.requestApprovalWithReason(ctx, tool, subject, args, reason)
		if err != nil {
			return false, false, reason, err
		}
		if !humanAllow {
			// tl1480: a deny with card feedback folds it into the refusal the
			// model sees; no feedback keeps the legacy reason byte-identical.
			if feedback != "" {
				reason = combineApprovalReasons(reason, permission.UserDeclinedFeedback(feedback))
			}
			return false, false, reason, nil
		}
		return true, remember, "", nil
	}
	if requireHuman {
		reason := combineApprovalReasons(policyReason, dynamicBashApprovalReason)
		allow, _, feedback, err := g.c.requestApprovalWithReasonOptions(ctx, tool, subject, args, reason, approvalDecisionOptions{requireHuman: true})
		if err != nil {
			return false, false, "", err
		}
		if !allow {
			return false, false, permission.UserDeclinedFeedback(feedback), nil
		}
		return true, false, "", nil
	}
	allow, _, feedback, err := g.c.requestApprovalWithReason(ctx, tool, subject, args, policyReason)
	if err != nil {
		return false, false, "", err
	}
	if !allow {
		// tl1480: empty feedback returns UserDeclinedReason — the same sentence
		// Gate.Check would default to, so the no-feedback text is unchanged.
		return false, false, permission.UserDeclinedFeedback(feedback), nil
	}
	return true, false, "", nil
}

type planModeReadOnlyTrustApprover struct{ c *Controller }

type sandboxEscapeApprover struct{ c *Controller }

func (s sandboxEscapeApprover) ApproveSandboxEscape(ctx context.Context, req sandbox.EscapeRequest) (bool, string, error) {
	subject := sandboxEscapeApprovalSubject(req.Command)
	reason := sandboxEscapeApprovalReason(req.Reason)
	// Task 231: master switch + autopilot + the bash-escape checkbox let this
	// escape through without a prompt. The bypass logs its category and
	// subject for the audit trail; every other combination still reaches the
	// human prompt below, byte-for-byte as before.
	if s.c.preapproveManaged.allows(s.c.autopilot.Load(), managedKindBash) {
		auditPreapprove(string(managedKindBash), subject, s.c.autopilot.Load())
		return true, "", nil
	}
	reply, err := s.c.requestFreshApprovalDecision(ctx, SandboxEscapeApprovalTool, subject, req.Args, reason)
	if err != nil {
		return false, "approval aborted", err
	}
	if !reply.allow {
		return false, withUserFeedback(i18n.M.SandboxEscapeDeclined, reply.feedback), nil
	}
	if reply.session {
		s.c.approval.grantSession(SandboxEscapeApprovalTool, subject)
	}
	return true, "", nil
}

func (s sandboxEscapeApprover) SandboxEscapeSessionAllowed(_ context.Context, req sandbox.EscapeRequest) bool {
	return s.c.approval.preApprovedForDecision(SandboxEscapeApprovalTool, sandboxEscapeApprovalSubject(req.Command), nil, true)
}

func sandboxEscapeApprovalSubject(command string) string {
	subject := strings.TrimSpace(command)
	if subject == "" {
		return i18n.M.SandboxEscapeSubjectFallback
	}
	return i18n.M.SandboxEscapeSubjectPrefix + subject
}

func sandboxEscapeApprovalReason(reason string) string {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return i18n.M.SandboxEscapeRuntimeReason
	}
	return reason
}

// managedConfigWriteApprover routes a file tool's Reasonix-managed config write
// through the fresh-human approval prompt (see ManagedConfigWriteApprovalTool).
// A session grant is tool-wide (mirroring sandbox_escape): one "allow for this
// session" covers the rest of the repair flow across the handful of managed
// config files without re-prompting on every incremental edit.
type managedConfigWriteApprover struct{ c *Controller }

func (m managedConfigWriteApprover) ApproveManagedConfigWrite(ctx context.Context, req tool.ConfigWriteRequest) (bool, string, error) {
	subject := managedConfigWriteApprovalSubject(req.Path)
	// Task 231: a checked class under autopilot skips the prompt; unclassified
	// managed files (config.toml and friends) classify as "other" and always
	// keep asking, so the checkboxes never widen past their four classes.
	kind := classifyManagedWrite(req.Path, m.c.preapproveManaged)
	if kind != managedKindOther && m.c.preapproveManaged.allows(m.c.autopilot.Load(), kind) {
		auditPreapprove(string(kind), subject, m.c.autopilot.Load())
		return true, "", nil
	}
	args, _ := json.Marshal(map[string]string{"path": req.Path})
	reply, err := m.c.requestFreshApprovalDecision(ctx, ManagedConfigWriteApprovalTool, subject, args, i18n.M.ConfigWriteReason)
	if err != nil {
		return false, "approval aborted", err
	}
	if !reply.allow {
		return false, withUserFeedback(i18n.M.ConfigWriteDeclined, reply.feedback), nil
	}
	if reply.session {
		m.c.approval.grantSession(ManagedConfigWriteApprovalTool, subject)
	}
	return true, "", nil
}

func (m managedConfigWriteApprover) ManagedConfigWriteSessionAllowed(_ context.Context, req tool.ConfigWriteRequest) bool {
	return m.c.approval.preApprovedForDecision(ManagedConfigWriteApprovalTool, managedConfigWriteApprovalSubject(req.Path), nil, true)
}

func managedConfigWriteApprovalSubject(path string) string {
	return i18n.M.ConfigWriteSubjectPrefix + strings.TrimSpace(path)
}

func (p planModeReadOnlyTrustApprover) CheckPlanModeReadOnlyTrust(ctx context.Context, req agent.PlanModeReadOnlyTrustRequest) (bool, string, error) {
	prefix := normalizePlanModeReadOnlyCommandPrefix(req.Prefix)
	if prefix == "" {
		return false, "missing plan-mode read-only command prefix", nil
	}
	return p.checkBashReadOnlyCommandTrust(ctx, req, prefix)
}

func (p planModeReadOnlyTrustApprover) checkBashReadOnlyCommandTrust(ctx context.Context, req agent.PlanModeReadOnlyTrustRequest, prefix string) (bool, string, error) {
	if p.c.approval.planModeReadOnlyCommandTrusted(prefix) {
		return true, "", nil
	}
	command := strings.TrimSpace(req.Command)
	if command == "" {
		command = strings.TrimSpace(string(req.Args))
	}
	subject := fmt.Sprintf(i18n.M.PlanModeBashTrustSubjectFmt, prefix, command)
	reason := i18n.M.PlanModeBashTrustReason
	reply, err := p.c.requestFreshApprovalDecision(ctx, agent.PlanModeReadOnlyCommandApprovalTool, subject, req.Args, reason)
	if err != nil {
		return false, "approval aborted", err
	}
	if !reply.allow {
		return false, withUserFeedback(i18n.M.PlanModeBashTrustDeclined, reply.feedback), nil
	}
	if reply.session {
		p.c.approval.grantPlanModeReadOnlyCommand(prefix)
	}
	if reply.persist && p.c.onRememberPlanModeReadOnlyCommand != nil {
		p.c.emitPlanModeReadOnlyCommandTrustResult(p.c.onRememberPlanModeReadOnlyCommand(prefix))
		p.c.approval.grantPlanModeReadOnlyCommand(prefix)
	}
	return true, "", nil
}

func approvalDisplaySubject(tool, subject string, args json.RawMessage) string {
	switch tool {
	case memoryRememberTool:
		return rememberApprovalSubject(subject, args)
	case memoryForgetTool:
		return forgetApprovalSubject(subject, args)
	case "move_file":
		return moveApprovalSubject(subject, args)
	default:
		return subject
	}
}

func moveApprovalSubject(fallback string, args json.RawMessage) string {
	if len(args) == 0 {
		return fallback
	}
	var in struct {
		SourcePath      string `json:"source_path"`
		DestinationPath string `json:"destination_path"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return fallback
	}
	if in.SourcePath == "" || in.DestinationPath == "" {
		return fallback
	}
	return in.SourcePath + " -> " + in.DestinationPath
}

func rememberApprovalSubject(fallback string, args json.RawMessage) string {
	if len(args) == 0 {
		return fallback
	}
	var in struct {
		Name        string `json:"name"`
		Title       string `json:"title"`
		Description string `json:"description"`
		Type        string `json:"type"`
		Body        string `json:"body"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return fallback
	}
	name := approvalCompactText(textutil.First(in.Name, in.Title))
	desc := approvalTruncate(approvalCompactText(in.Description), 180)
	body := approvalTruncate(approvalCompactText(in.Body), 240)
	typ := string(memory.NormalizeType(in.Type))

	var b strings.Builder
	b.WriteString(i18n.M.MemoryApprovalSaveUpdate)
	baseLen := b.Len()
	if name != "" {
		fmt.Fprintf(&b, " %q", name)
	}
	if typ != "" {
		fmt.Fprintf(&b, " [%s]", typ)
	}
	if desc != "" {
		b.WriteString(": ")
		b.WriteString(desc)
	}
	if body != "" {
		if desc == "" {
			b.WriteString(": ")
		} else {
			b.WriteString(" | ")
		}
		b.WriteString(i18n.M.MemoryApprovalBodyLabel)
		b.WriteString(": ")
		b.WriteString(body)
	}
	if b.Len() == baseLen && fallback != "" {
		return fallback
	}
	return b.String()
}

func forgetApprovalSubject(fallback string, args json.RawMessage) string {
	if len(args) == 0 {
		return fallback
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return fallback
	}
	name := approvalCompactText(in.Name)
	if name == "" {
		return fallback
	}
	return fmt.Sprintf(i18n.M.MemoryApprovalArchiveFmt, name)
}

func approvalCompactText(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func approvalTruncate(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "..."
}

func (c *Controller) sessionMessageCount() int {
	if c.executor == nil {
		return 0
	}
	return c.executor.Session().Len()
}

// parseRewind parses the arguments after "/rewind". The user may provide:
//
//	/rewind              → latest checkpoint, both
//	/rewind <turn>       → that turn, both
//	/rewind <turn> <scope> → that turn, code|conversation|both
//
// If no turn is given, the latest checkpoint is used. If no scope is given, Both is assumed.
func parseRewind(args string, cps []checkpoint.Meta) (int, RewindScope, error) {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		if len(cps) == 0 {
			return 0, RewindBoth, fmt.Errorf("no checkpoints available")
		}
		return cps[len(cps)-1].Turn, RewindBoth, nil
	}
	turn, err := strconv.Atoi(fields[0])
	if err != nil {
		return 0, RewindBoth, fmt.Errorf("invalid turn: %w", err)
	}
	scope := RewindBoth
	if len(fields) >= 2 {
		switch strings.ToLower(fields[1]) {
		case "code":
			scope = RewindCode
		case "conversation":
			scope = RewindConversation
		case "both":
			scope = RewindBoth
		default:
			return 0, RewindBoth, fmt.Errorf("unknown scope %q", fields[1])
		}
	}
	return turn, scope, nil
}

// requestApproval emits an ApprovalRequest and blocks until Approve(ID, …)
// answers or ctx is cancelled. A prior session grant (or a bypass posture) for
// the same approval scope short-circuits. The approvalManager's promptMu
// serialises outstanding prompts; this method keeps the I/O (events, hooks,
// remember) that the manager deliberately stays out of.
func (c *Controller) requestApproval(ctx context.Context, tool, subject string, args json.RawMessage) (bool, bool, string, error) {
	return c.requestApprovalWithReason(ctx, tool, subject, args, "")
}

func (c *Controller) requestApprovalWithReason(ctx context.Context, tool, subject string, args json.RawMessage, reason string) (bool, bool, string, error) {
	return c.requestApprovalWithReasonOptions(ctx, tool, subject, args, reason, approvalDecisionOptions{})
}

func (c *Controller) requestApprovalWithReasonOptions(ctx context.Context, tool, subject string, args json.RawMessage, reason string, opts approvalDecisionOptions) (bool, bool, string, error) {
	r, err := c.requestApprovalDecisionWithOptions(ctx, tool, subject, args, reason, opts)
	if err != nil {
		return false, false, "", err
	}
	// Plan approvals are one-shot — never persist a session grant for them, or
	// every future plan would auto-approve.
	if r.allow && r.session && !requiresFreshApprovalTool(tool) {
		c.approval.grantSession(tool, subject)
	}
	if r.allow && r.persist && !requiresFreshApprovalTool(tool) && c.onRemember != nil {
		c.emitRememberResult(c.onRemember(permission.RememberRuleForScope(tool, subject)))
	}
	return r.allow, false, r.feedback, nil
}

func (c *Controller) requestFreshApprovalDecision(ctx context.Context, tool, subject string, args json.RawMessage, reason string) (approvalReply, error) {
	return c.requestApprovalDecisionWithOptions(ctx, tool, subject, args, reason, approvalDecisionOptions{fresh: true})
}

type approvalDecisionOptions struct {
	// fresh marks a user trust/business decision rather than an ordinary tool
	// permission. It may reuse an explicit session grant, but YOLO/auto approval
	// must not answer or drain the prompt.
	fresh bool
	// requireHuman marks an ordinary tool approval that Auto, an approved-plan
	// window, Guardian, or an allowing hook must not answer. Unlike fresh it
	// retains the ordinary four-choice UI and YOLO remains an explicit bypass.
	requireHuman bool
}

func (c *Controller) requestApprovalDecisionWithOptions(ctx context.Context, tool, subject string, args json.RawMessage, reason string, opts approvalDecisionOptions) (approvalReply, error) {
	// YOLO/full access and the just-approved-plan execution window auto-allow
	// approval-gated tools without prompting. Plan approval is a user decision,
	// not a tool permission, so it deliberately stays interactive.
	if c.approval.preApprovedForDecisionOptions(tool, subject, args, opts.fresh, opts.requireHuman) {
		return approvalReply{allow: true}, nil
	}

	c.approval.promptMu.Lock()
	defer c.approval.promptMu.Unlock()

	// Re-check: a session grant may have landed while we queued behind another
	// prompt for the same subject.
	if c.approval.preApprovedForDecisionOptions(tool, subject, args, opts.fresh, opts.requireHuman) {
		return approvalReply{allow: true}, nil
	}

	// Claude's PermissionRequest contract answers the dialog on the plugin's
	// behalf (auto-allow/auto-deny) instead of merely observing it, so a
	// decision here must preempt the prompt rather than just notify — this
	// runs synchronously and before the dialog is shown. Native Reasonix
	// PermissionRequest hooks stay advisory-only (see claudePermissionBlocking).
	//
	// Hook auto-allow cannot replace a fresh-human decision. Interactive
	// YOLO may already have skipped remember/forget via preApproved. Deny
	// still applies universally — refusing is always safe to honor.
	if hookSubject, hookArgs, ok := permissionRequestHookPayload(tool, subject, args); ok {
		if decision, _ := c.hooks.PermissionRequest(ctx, tool, hookSubject, hookArgs); decision != nil {
			switch {
			case !*decision:
				return approvalReply{}, nil
			case !opts.fresh && !opts.requireHuman && !requiresFreshApprovalTool(tool):
				return approvalReply{allow: true}, nil
			}
			// An "allow" opinion on a fresh-human-required decision is
			// ignored; fall through to the normal interactive prompt.
		}
	}

	// Task 225: an interactive decision cascades to the task source the same
	// way the Ask path does — the source's own semantics decide (its user
	// answers; its autopilot classifies the risk and may decline to auto-
	// answer). The hooks above ran first so locally auto-answerable prompts
	// never pay a cross-session round trip. The question carries tool,
	// subject and reason so the source's risk classifier judges exactly what
	// a local user would see; a dangerous request therefore stays human-only
	// there too. Answers map: "Allow" and an explicit "decide for yourself"
	// (the source's unattended judgment that this risk is self-decidable)
	// allow; anything else — Deny, silence, a timed-out or failing delegate —
	// refuses and falls back to the local prompt, the safe direction.
	if c.onCascadeDelegate != nil && config.CascadeApprovalLive() && !agent.CascadeHopExhausted(ctx) {
		if delegate, source, ok := c.onCascadeDelegate(c.SessionPath()); ok && delegate != nil {
			question := event.AskQuestion{
				ID:     "approval-" + tool,
				Header: tool,
				Prompt: approvalCascadePrompt(subject, reason),
				Options: []event.AskOption{
					{Label: "Allow", Description: "grant this one request"},
					{Label: "Deny", Description: "refuse and let the model find another way"},
				},
			}
			// Task 732 (issue #40): same ledger stamp as the Ask path — the
			// delegated approval wait is bounded the same way and would read
			// as a hang in the doctor otherwise.
			c.markCascadeWaitBegin(source, 1)
			delegateCtx, cancelDelegate := context.WithTimeout(ctx, DefaultAutopilotAskWait)
			// Task 1062: same marker strip as the ask cascade — the parent's
			// posture decides, the child's scheduled-run backstop must not
			// travel with the hop.
			answers, err := delegate.Ask(withoutHeartbeatTurn(agent.WithCascadeHop(delegateCtx)), []event.AskQuestion{question})
			cancelDelegate()
			c.markCascadeWaitEnd()
			if err != nil || len(answers) != 1 {
				reasonText := "no answer"
				if err != nil {
					reasonText = err.Error()
				}
				log.Printf("[cascade-approval] source %s could not decide %s (%s); falling back to the local prompt (task 225)", source, tool, reasonText)
			} else {
				selection := strings.Join(answers[0].Selected, " ")
				allow := strings.Contains(selection, "Allow") || strings.Contains(selection, "decide for yourself")
				// Task 367 C2: the parent-side decision must be auditable from
				// the log alone — one grep-able line per Allow/Deny, naming the
				// source contact and the tool. The source side already carries
				// its own notice (AutopilotApprovalNotice); this is the
				// previously missing parent half.
				verb := "denied"
				if allow {
					verb = "approved"
				}
				slog.Info(fmt.Sprintf("cascade %s by parent %s", verb, source), "tool", tool, "selection", selection, "task", "367/C2")
				log.Printf("[cascade-approval] source %s decided %s: allow=%v selection=%q (task 225)", source, tool, allow, selection)
				return approvalReply{allow: allow}, nil
			}
		}
	}

	c.approval.promptEmitMu.Lock()
	var id string
	var reply chan approvalReply
	kind := ""
	if opts.fresh || opts.requireHuman || tool == planApprovalTool {
		if tool == planApprovalTool {
			kind = "plan"
		}
		id, reply = c.approval.registerDecisionKindWithInput(tool, subject, reason, args, opts.fresh, opts.requireHuman, kind, nil)
		ownerKind := PromptApproval
		if kind == "plan" {
			ownerKind = PromptPlan
		}
		c.registerOwnedPrompt(id, ownerKind)
	} else {
		id, reply = c.approval.registerWithInput(tool, subject, reason, args)
		c.registerOwnedPrompt(id, PromptApproval)
	}

	if err := event.EmitChecked(c.sink, c.approvalRequestEvent(event.Approval{ID: id, Tool: tool, Subject: subject, Reason: reason, RawInput: append(json.RawMessage(nil), args...), Fresh: opts.fresh, Kind: kind})); err != nil {
		c.approval.promptEmitMu.Unlock()
		c.cancelOwnedPrompt(id)
		return approvalReply{}, fmt.Errorf("persist approval request: %w", err)
	}
	c.approval.promptEmitMu.Unlock()
	// 任务 408: durable pending card for the approval decision point.
	turnID, _, _, _ := c.turnEventRuntimeStatus()
	c.notePendingCard(pendingcards.KindApproval, id, turnID, pendingCardSummaryForApproval(tool, subject))
	// The agent now needs the user's attention; a Notification hook can ping an
	// external channel (desktop notice, phone) while the run blocks on the reply.
	go c.hooks.Notification(ctx, approvalNotificationText(tool, subject), "permission_prompt")

	waitCtx, cancelWait := c.approval.waitContext(ctx)
	defer cancelWait()

	// Autopilot (task 49 A5): nobody is at the keyboard. Give a human the grace
	// period to answer, then let the reviewer decide rather than blocking the run
	// forever. A dangerous request is REFUSED, not approved, so an unattended run
	// cannot delete, push, or spend on its own - the model is told why and can try
	// another way.
	var graceCh <-chan time.Time
	if c.autopilot.Load() && c.autopilotApprovalGrace > 0 {
		graceTimer := time.NewTimer(c.autopilotApprovalGrace)
		defer graceTimer.Stop()
		graceCh = graceTimer.C
	}

	select {
	case r := <-reply:
		return r, nil
	case <-graceCh:
		if decision, decided := c.reviewUnattendedApproval(ctx, tool, subject, reason, args); decided {
			c.cancelOwnedPrompt(id)
			c.expirePendingCard(id)
			return decision, nil
		}
		// Task 109 B6: nothing could decide on the absent user's behalf. Waiting
		// for a human is the safe direction in a session someone is watching,
		// but an unattended run has nobody to wait for - that inner select would
		// simply outlive the run. Refuse instead: the model learns why and can
		// look for another way, the same direction as every other unattended
		// refusal. Interactive runs keep the plain wait, having no grace at all.
		c.emitAutopilotApprovalNotice(tool, subject, "refused: no unattended reviewer could decide")
		c.cancelOwnedPrompt(id)
		c.expirePendingCard(id)
		return approvalReply{allow: false}, nil
	case <-waitCtx.Done():
		c.cancelOwnedPrompt(id)
		c.expirePendingCardErr(id, waitCtx.Err())
		return approvalReply{}, waitCtx.Err()
	}
}

func (c *Controller) approvalRequestEvent(approval event.Approval) event.Event {
	if approval.TurnID == "" {
		approval.TurnID, _, _, _ = c.turnEventRuntimeStatus()
	}
	_, runtimeEpoch := c.promptIdentitySnapshot()
	if identity := c.bindOwnedPromptRouting(approval.ID, approval.TurnID, runtimeEpoch); identity.TurnID != "" {
		approval.TurnID = identity.TurnID
	}
	return event.Event{Kind: event.ApprovalRequest, TurnID: approval.TurnID, ItemID: approval.ID, Approval: approval}
}

func (c *Controller) emitRememberResult(r RememberResult) {
	if r.Err != nil {
		c.sink.Emit(event.Event{
			Kind:  event.Notice,
			Level: event.LevelWarn,
			Text:  fmt.Sprintf(i18n.M.PermissionSaveFailedFmt, r.Rule, r.Err),
		})
		return
	}
	switch {
	case r.Saved:
		c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: fmt.Sprintf(i18n.M.PermissionSavedFmt, r.Path, r.Rule)})
	case strings.TrimSpace(r.CoveredBy) != "":
		c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: fmt.Sprintf(i18n.M.PermissionAlreadyAllowedFmt, r.Path, r.CoveredBy)})
	}
}

func (c *Controller) emitPlanModeReadOnlyCommandTrustResult(r PlanModeReadOnlyCommandTrustResult) {
	prefix := strings.TrimSpace(r.Prefix)
	if r.Err != nil {
		c.sink.Emit(event.Event{
			Kind:  event.Notice,
			Level: event.LevelWarn,
			Text:  fmt.Sprintf(i18n.M.PlanModeReadOnlyCommandTrustFailedFmt, prefix, r.Err),
		})
		return
	}
	switch {
	case r.Saved:
		c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: fmt.Sprintf(i18n.M.PlanModeReadOnlyCommandTrustSavedFmt, r.Path, prefix)})
	case strings.TrimSpace(r.CoveredBy) != "":
		c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: fmt.Sprintf(i18n.M.PlanModeReadOnlyCommandTrustAlreadyFmt, r.Path, r.CoveredBy)})
	}
}

func (c *Controller) MemorySystemReload() func(withDuty bool) string {
	if c == nil {
		return nil
	}
	return c.memorySystemReload
}

// rebuildHostState is the unified post-maintenance host-state rebuild (tl-1194,
// 触发点候选 B). The agent fires it from endMaintenance — the deferred
// single-flight release, so prune-only / fold-ladder / rescue / failure / panic
// exits all land here — strictly before the 920 settle hook, so parked turns
// are only released after the refresh. Steps 1 and 2 run at any time (the
// SetLeadingSystemPrompt write takes the session mutex; an in-flight request
// keeps its old snapshot and never tears): step 1 rebuilds the # Memory region
// of the leading system prompt from the boot-time clean base plus the latest
// on-disk memory (same assembly as boot: skills policy + sessionCollab index);
// step 2 re-reads the live memory snapshot so the per-turn
// session-context tracks edits that bypassed the controller's write paths.
//
// Hard guards (架构方案 §九/§十):
//   - whole-body recover: a panic keeps the previous prompt and never kills
//     the session; the settle hook still fires (parked turns drain);
//   - extension-owned base (baseOverridden) skips step 1 entirely — composing
//     the boot base over an extension prompt would wipe the extension segment;
//   - idempotent: an unchanged rebuild leaves the leading message byte-identical
//     (SetLeadingSystemPromptWithReason returns false) and the live snapshot
//     re-read is a pure disk refresh;
//   - no disk I/O under c.mu: the reload closure runs off-lock; c.mu is taken
//     once, briefly, to capture the session pointer and the override flag
//     together (closing the swap race with ApplyExtensionSystemPrompt — worst
//     case the write lands on an orphaned session about to be replaced).
//
// Step 3 (tool-surface two-layer swap, pendingToolRebuild + admission-entry
// drain, gated by rotating/running/finishing) remains tl-1195 scope (tl1735
// 拍板: no runtime re-surfacing scenario — explicit exception, FORK.md). Step
// 4 (resume normalization) landed in tl1735: selfHealAfterResume calls this
// function on every Resume, OUTSIDE the sessionSelfHealActive gate.
func (c *Controller) rebuildHostState(withDuty bool) {
	// tl1735 (B2-3): elapsed probe — refresh duration must be observable
	// (架构方案 验收⑥ p95 < 100ms 口径). The probe covers step 1 + step 2
	// (reload + compose + prompt swap + live-snapshot re-read); the panic
	// branch reports the elapsed time too.
	started := time.Now()
	defer func() {
		if r := recover(); r != nil {
			slog.Warn("host state rebuild panicked; keeping previous prompt", "panic", r, "elapsed_ms", time.Since(started).Milliseconds())
		}
	}()
	if c == nil {
		return
	}
	reload := c.memorySystemReload
	if reload == nil || c.executor == nil {
		return
	}
	// Step 1: # Memory region rebuild. One brief c.mu pass captures the
	// executor session and the extension-override flag together; the disk read
	// (reload) then runs off-lock.
	c.mu.Lock()
	sess := c.executor.Session()
	overridden := c.prompt.baseOverridden
	c.mu.Unlock()
	promptChanged := false
	if !overridden && sess != nil {
		if prompt := reload(withDuty); prompt != "" {
			promptChanged = sess.SetLeadingSystemPromptWithReason(prompt, compactMemoryRefreshReason)
			if promptChanged {
				slog.Info("memory region of the system prompt refreshed after maintenance", "reason", compactMemoryRefreshReason)
				if c.sink != nil {
					c.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo,
						Text: "Durable memory and instruction files were refreshed into the system prompt."})
				}
			}
		}
	}
	// Step 2: live memory snapshot re-read from disk. Runs even when an
	// extension owns the base prompt: session-context is transcript state and
	// benefits from the fresh snapshot regardless of who owns the prefix.
	c.memory.ReloadFromDisk()
	slog.Info("host state rebuild finished",
		"elapsed_ms", time.Since(started).Milliseconds(),
		"prompt_changed", promptChanged,
		"extension_skipped", overridden)
}

// compactMemoryRefreshReason is the rewrite-boundary reason recorded on the
// executor session when the post-maintenance memory refresh rewrites the
// leading system prompt.
const compactMemoryRefreshReason = "compact_memory_refresh"

// freshSessionBasePrompt assembles the leading system prompt for a same-tab
// fresh session (/new, /clear). The boot-time base copy carried in
// c.prompt.base goes stale the moment memory or an instruction file changes on
// disk, so when boot wired the memoryReload closure it is re-consulted here —
// the same assembly the post-maintenance rebuild uses, keeping /new and /clear
// identical to a rebuild (tl-1194 保护条款②: same constraints as clause ①).
// An extension-owned base passes through untouched, and a nil closure
// (tests/bench builds without boot wiring) falls back to the boot copy.
// tl2450: the duty section is composed withDuty=false here — at /new time the
// bound path is still the OUTGOING conversation's, so reading it would stamp
// the old session's duty onto the new one; the new conversation's duty enters
// via the fresh-bind hook once SetFreshSessionPath lands.
func (c *Controller) freshSessionBasePrompt() string {
	base := c.basePrompt()
	if c.promptBaseOverridden() {
		return base
	}
	if reload := c.MemorySystemReload(); reload != nil {
		if rebuilt := reload(false); rebuilt != "" {
			return rebuilt
		}
	}
	return base
}
