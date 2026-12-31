// Package boot assembles a ready-to-drive control.Controller from configuration:
// it loads config, resolves the model(s), builds the tool registry (built-ins +
// plugins), wires the permission gate, and constructs the executor — optionally
// wrapping it in a two-model Coordinator. It is the one place that turns "what the
// user configured" into "a Controller a frontend can drive", so every frontend —
// the terminal TUI, the HTTP/SSE server, the desktop webview — shares the exact
// same assembly instead of each re-deriving it. Frontends pass only a sink and a
// couple of run knobs; everything else comes from config.
package boot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/ablation"
	"reasonix/internal/agent"
	"reasonix/internal/agentpreset"
	"reasonix/internal/billing"
	"reasonix/internal/capability"
	"reasonix/internal/command"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/environment"
	"reasonix/internal/event"
	"reasonix/internal/extension"
	"reasonix/internal/extension/dispatch"
	"reasonix/internal/extension/protocol"
	"reasonix/internal/extension/providerext"
	"reasonix/internal/extension/sidecar"
	"reasonix/internal/extension/uihub"
	"reasonix/internal/guardian"
	"reasonix/internal/history"
	"reasonix/internal/hook"
	"reasonix/internal/imageinput"
	"reasonix/internal/installsource"
	"reasonix/internal/instruction"
	"reasonix/internal/iostate"
	"reasonix/internal/jobs"
	"reasonix/internal/lsp"
	"reasonix/internal/mcplaunch"
	"reasonix/internal/memory"
	"reasonix/internal/migration"
	"reasonix/internal/netclient"
	"reasonix/internal/outputstyle"
	"reasonix/internal/permission"
	"reasonix/internal/plugin"
	"reasonix/internal/productdocs"
	"reasonix/internal/provider"
	"reasonix/internal/recovery"
	"reasonix/internal/reminder"
	"reasonix/internal/rules"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/sentinel"
	"reasonix/internal/sessioncontext"
	"reasonix/internal/sessiontemp"
	"reasonix/internal/skill"
	"reasonix/internal/stats"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/taskmonitor"
	"reasonix/internal/tool"
	"reasonix/internal/tool/builtin"
	"reasonix/internal/tool/sessiontool"
	"reasonix/internal/workflow"
	"reasonix/internal/workspacelease"
)

// ErrUnknownModel is returned by Build when the configured model can't be
// resolved to a provider — e.g. a default_model left over from a renamed or
// removed provider. Callers can detect it (errors.Is) to re-run setup.
var ErrUnknownModel = errors.New("unknown model")

func agentKeepPolicy(keep []string) agent.KeepPolicy {
	if keep == nil {
		return agent.KeepErrors | agent.KeepUserMarked
	}
	var p agent.KeepPolicy
	for _, k := range keep {
		switch strings.TrimSpace(k) {
		case "errors":
			p |= agent.KeepErrors
		case "user_marked":
			p |= agent.KeepUserMarked
		}
	}
	return p
}

// Options carries the per-run knobs a frontend chooses; everything else is
// read from configuration. Model "" falls back to default_model; MaxSteps 0
// uses automatic execution; RequireKey fails fast on a missing key.
type Options struct {
	// ModelSettings supplies an immutable desktop credential-proxy resolver.
	// The bundle contains virtual tunnel credentials only and stays in memory.
	ModelSettings *config.ModelRuntimeSettings
	Model         string
	MaxSteps      int
	MaxStepsKey   string
	// Autopilot runs unattended: no human is available to answer prompts, and
	// MaxRuntime is the hard wall-clock bound. A non-positive MaxRuntime with
	// Autopilot set is refused rather than silently running unbounded.
	Autopilot bool
	// AutonomousUpdateController carries the restart_update tool's host side
	// (task 254); nil in a host without a versions/ install. Registration is
	// gated by experimental_autonomous_update in the boot code.
	AutonomousUpdateController tool.AutonomousUpdateController
	// WorktreeProjectOpener carries the host's project-registration capability
	// (task 128): open_isolated_worktree_project uses it to register a freshly
	// created worktree as a visible project (desktop: topic + background tab).
	// nil in hosts without project registration — the tool then returns the
	// worktree path only, which is the documented degraded boundary.
	WorktreeProjectOpener tool.WorktreeProjectOpener
	// AutopilotApprovalGrace is how long an unattended run waits for a human on an
	// approval prompt before the reviewer decides. Zero uses the control default.
	AutopilotApprovalGrace time.Duration
	// AutopilotAskTimeoutEnabled is the task-477 experimental ask-timeout
	// sub-option: when on together with Autopilot, an expired high-risk ask
	// wait answers with an explicit refusal and the run continues, instead of
	// the task-109 B4 terminal stop. Zero (off) keeps that stop verbatim
	// (default-off experimental, 铁律 2).
	AutopilotAskTimeoutEnabled bool
	// AutopilotAskWait is the sub-option's wait. Zero lets the controller pick
	// its default (the 15s sub-option default when enabled, else the 10m
	// task-109 B4 default).
	AutopilotAskWait time.Duration
	// AutopilotAskAutoContinue is the task-544 experimental ask
	// auto-continue sub-option: when on, a turn that stops on a terminal
	// error right after one of its asks was answered gets exactly one host
	// continuation turn carrying the recorded decision. Zero (off) keeps the
	// idle stop verbatim (default-off experimental, 铁律 2).
	AutopilotAskAutoContinue bool
	// ApprovalTier selects who decides reversible unattended approvals
	// (task 52): guardian | parent | human. Empty uses cfg.Agent.approval_tier,
	// which itself defaults to guardian.
	ApprovalTier string
	MaxRuntime   time.Duration
	RequireKey   bool
	Sink         event.Sink
	// EffortOverride is a session-local reasoning effort override. Nil means use
	// the resolved provider config; a non-nil empty string means provider default.
	EffortOverride *string
	// PermissionAllow adds process-local allow rules (for example CLI
	// --allowed-tools). They override configured ask rules but never deny rules
	// and are not persisted.
	PermissionAllow []string
	// AdditionalDirs grants this session's file writers and sandboxed shell
	// access to extra directories without changing persisted sandbox config.
	AdditionalDirs []string
	// Stderr is the writer for diagnostic warnings and plugin subprocess
	// stderr output. When nil, defaults to os.Stderr. Interactive terminal
	// frontends must provide a private diagnostic writer (or io.Discard) so
	// background output cannot corrupt the TUI's terminal raw mode.
	Stderr io.Writer
	// WorkspaceRoot is the project root directory for config, skills, memory,
	// commands, hooks, and tool confinement. When empty, the current working
	// directory is used (CLI default). Desktop tabs pass their project root here
	// so each tab loads its own config/skills/hooks without changing the process
	// cwd — enabling concurrent multi-project sessions.
	WorkspaceRoot string
	// StatsSource labels this frontend's usage records (desktop/cli/serve).
	// Empty disables usage recording for this controller.
	StatsSource string
	// FileBranchesOnly keeps fork/branch/switch/rewind on separate session
	// files instead of heads inside a schema-2 log.
	FileBranchesOnly bool
	TaskStore        taskmonitor.WriteStore // Authoritative store, never a SQLite catalog.
	// OnConfigLoadWarnings accepts resilient-loader warnings. Returning true
	// lets boot suppress the duplicate migration diagnostic.
	OnConfigLoadWarnings func([]string) bool
	// ExtraPlugins are session-scoped MCP servers supplied by a host transport
	// (for example ACP session/new). They are connected eagerly for this
	// controller but are not persisted to reasonix.toml.
	ExtraPlugins []plugin.Spec
	// AgentPreset and TokenMode seed the session quality floor. Delivery (or
	// its aliases) raises it to delivery; light and its aliases fold to
	// standard; unknown values keep the standard default.
	AgentPreset string
	TokenMode   string
	// SessionDir overrides where persisted chat transcripts are written. When
	// empty, the shared CLI/global session directory is used.
	SessionDir string
	// SharedHost is an optional plugin.Host shared across controllers for the
	// same workspace root. When set, boot.Build reuses its running clients
	// instead of creating new subprocesses, and the caller manages the host's
	// lifecycle. When nil, Build creates and owns a new host as before.
	SharedHost *plugin.Host
	// MCPHostProfile is the capability surface for hosts Build creates;
	// ignored when SharedHost is set (it fixed its own profile).
	MCPHostProfile plugin.HostProfile
	// CleanupPendingReconciler retries delayed physical cleanup for session
	// artifacts left by a previous process. Nil uses the core physical-delete
	// reconciler; frontends with different deletion semantics can override it.
	CleanupPendingReconciler func(sessionDir string) error
	// ApprovalTimeout bounds how long a tool-approval or ask prompt blocks for a
	// user decision. Zero (default) waits forever — correct for an interactive
	// terminal. Headless/bot frontends pass a positive value so an unanswered
	// prompt can't wedge the session indefinitely (#4626, #4402).
	ApprovalTimeout time.Duration
	// HeadlessApprovalMode selects the non-interactive tool-approval contract
	// (control.ToolApprovalAuto/DontAsk/Yolo) applied to every headless-only gate
	// this boot constructs: the top-level executor, task/read_only_task,
	// writer-capable skill sub-agents, and the planner runner. Empty (or "ask")
	// keeps the default fail-closed headless gate. Callers that later call
	// Controller.ApplyHeadlessApprovalMode with a
	// different mode than they passed here should also pass it here, or
	// sub-agent gates will not match the parent executor's mode.
	HeadlessApprovalMode string
	// Session recovery and transition hooks let frontends keep local ownership metadata aligned.
	SessionRecoveryMeta func(control.SessionRecoveryRequest) agent.BranchMeta
	OnSessionRecovered  func(control.SessionRecoveryInfo) error
	OnSessionTransition func(control.SessionTransitionInfo) error
	OnSessionPromoted   func(control.SessionPromotionInfo) error
	BeforeInboxDispatch func(*control.Controller) (func(), error)
	// OnInboxDispatchExhausted (任务579) rides the same chain as
	// BeforeInboxDispatch: the host surfaces the bounded-retry exhaustion of a
	// stuck inbox item (desktop: a 570 delivery receipt).
	OnInboxDispatchExhausted func(control.InboxDispatchExhausted)
	// OnSessionTitleChanged lets a host project the canonical BranchMeta title
	// into compatibility indexes and refresh notifications after the current
	// conversation renames itself through set_session_title.
	OnSessionTitleChanged sessiontool.TitleChangedFunc
	// OnCreateCollabSession lets a host create a collaborating session on the
	// agent's behalf and file it into a group (task 19 / 144). The engine cannot
	// create sessions itself — that is a host capability — so nil omits the
	// create_collab_session tool entirely rather than exposing a broken one.
	OnCreateCollabSession agent.CreateCollabSessionFunc
	// OnSessionStatus lets a host answer the in-process running/idle truth for
	// a contact (task 218). pending counts the controller's own session-inbox
	// backlog (degraded steers included). Nil leaves every reported state
	// unknown — honest, never a guessed idle.
	OnSessionStatus func(contactID string) (running bool, lastTurnAtMS int64, pending int, known bool)
	// OnSessionWorkDetail (任务 667) exposes one contact's runtime work detail
	// — the background-job rows and running-foreground-subagent rows the
	// desktop running panel (task 440) and capsule badge (task 557) already
	// render — to get_session_status's opt-in include_tasks_and_subagents
	// flag. Nil keeps that flag answering known=false (CLI/tests), never a
	// guessed empty set.
	OnSessionWorkDetail agent.SessionWorkDetailFunc
	// OnSessionInfo (task 274 ①) exposes a contact's current model to the
	// collaboration directory: modelRef as the switcher shows it, provider as
	// its catalog prefix. Nil omits the fields from every row (CLI/tests).
	OnSessionInfo     func(contactID string) (modelRef string, provider string, known bool)
	OnSessionMetadata func(contactID string) (effort string, approvalMode string, known bool)
	// OnSessionStop / OnSessionSetModel (task 274 ②③) carry the host's
	// controller hooks for the two mutating verbs. Nil keeps every call a
	// refusal (CLI/tests build configs without a host runtime).
	OnSessionStop     func(contactID string) (stopped, wasRunning, known bool, err error)
	OnSessionSetModel func(contactID, model string) (applied, wasRunning, known bool, newRef string, err error)
	// OnSessionReopen (tl1311) is the agent-side reopen hook: it re-runs the
	// target's resource remount (the manual tab-reopen path) for a session
	// wedged no-longer-writable. Nil keeps every reopen a refusal (CLI/tests).
	OnSessionReopen func(contactID string) (reopened, known bool, err error)
	// OnSessionRelease (tl2004) is the session_release tool's host hook: the
	// open-tab precondition (an open tab refuses — its controller holds the
	// live message state). Nil keeps the tool on the agent-local path
	// (CLI/tests: no tabs exist to check).
	OnSessionRelease func(sessionPath string) error
	// OnSessionTurnStatus (task 319) exposes a peer's authoritative turn
	// lifecycle to the subscription verdict (abnormal-end detection). Nil
	// keeps every status unknown so the detector never guesses a death.
	OnSessionTurnStatus func(contactID string) (status string, known bool)
	// 任务 285（会话信息面）三个宿主探针：侧栏分组归属、recovery 版本谱系
	// （与 UI「查看版本」同源）、版本切换（宿主既有 recovery 选择路径）。
	// Nil keeps the info fields absent and the version tools refusing
	// actionably (CLI/tests).
	OnSessionGroup func(topicID string) (group string, known bool)
	// 任务 454: id 拼法的分组归属探针——目录行只带组 title，group 参数传
	// 侧栏组 id（如 collab-reasonix）时靠它判定成员归属；nil 退回仅 title
	// 匹配（task 285 行为）。
	OnSessionGroupMatch   func(topicID, group string) bool
	OnSessionVersions     func(scope, workspaceRoot, topicID, sessionPath string) (members []agent.SessionVersionInfo, ok bool)
	OnAdoptSessionVersion func(scope, workspaceRoot, topicID, sessionPath, versionID string) error
	// OnCascadeDelegate (task 225) resolves the task-source parent's Ask
	// channel for THIS session's approval prompts — the host owns the
	// contact-bound grant registry (24h). Nil keeps every prompt local.
	OnCascadeDelegate func(selfPath string) (delegate agent.Asker, source string, ok bool)
	// AskApprovalRecorder (tl2081) turns ask chain events into approval-bucket
	// mail in the collaboration mail center (发起信 + 裁决留痕). The desktop
	// wires one over the shared mail dir; nil (CLI/serve) keeps every ask
	// byte-identical to the baseline — no mail, no calls.
	AskApprovalRecorder control.AskApprovalRecorder
	// OnCascadeSourceCapability (task 1022) reports a task source's declared
	// ask-responder capability so routeAsk can screen the hop before it
	// happens (tl 994: heartbeat sources and undeclared sources never take a
	// forwarded ask). Nil declares nothing → every prompt stays local.
	OnCascadeSourceCapability func(source string) *control.CascadeSource
	// OnFallbackSwitch (task 242) executes the model swap to the configured
	// fallback after a quota-class error exhausts the sampling retries (the
	// host swaps exactly the session identified by selfPath). Nil keeps quota
	// errors surfacing exactly as before.
	OnFallbackSwitch func(selfPath, target string) error
	// OnDeleteSession lets a host move a collaborating session to trash on the
	// agent's behalf (task 154 sub-item A). Nil omits the delete_session tool.
	OnDeleteSession func(contactID, sessionPath string, dryRun bool) (agent.DeleteSessionImpact, agent.DeleteSessionResult, error)
	// OnTrashList / OnTrashRestore (tl1710) are the trash-side companions of
	// OnDeleteSession: list the trash buckets and restore one through the same
	// channel the desktop Trash page uses — the two faces the 20261119
	// incident (a hasTurn=true conversation trashed with no agent-side
	// recovery) lacked. Both ride the SessionCollabAllowDelete gate: they only
	// exist where delete_session exists (能删即能列/能还原，不新增开关). Nil
	// omits the respective tool.
	OnTrashList    agent.TrashListFunc
	OnTrashRestore agent.TrashRestoreFunc
	// OnRegistryShellProbe / OnRegistryShellTrash (task 1145) give
	// delete_session reach into registry shells (registered in the desktop
	// tree, no main transcript on disk) so a tree-visible entry stops
	// dead-ending on "not in the contact directory". The host closure decides
	// shell-ness (and the iron-rule-2 switch) at call time; nil — every CLI
	// host and any host that declines — keeps the tool's behavior identical
	// to the pre-1145 versions.
	OnRegistryShellProbe func(ref string) (topicID, title string, ok bool)
	OnRegistryShellTrash func(topicID string, dryRun bool) error
	// OnRenameSession lets a host retitle a collaborating session on the agent's
	// behalf (task 170). Metadata only, so a running session is safe to rename.
	// Nil omits the rename_session tool.
	OnRenameSession agent.RenameSessionFunc
	// OnMoveTopicToGroup lets a host file a collaborating session into a sidebar
	// group (task 170), removing it from the group it was in. Nil omits the
	// move_topic_to_group tool.
	OnMoveTopicToGroup agent.MoveTopicToGroupFunc
	// OnManageSessions (task 892) is the single dispatch face behind the
	// manage_sessions tool: list/rename/move/reorder sessions, nested group
	// CRUD and proposal-first group deletion, for both grouping systems
	// (sidebar session groups + the project-group catalog). Nil omits the tool.
	OnManageSessions agent.ManageSessionsFunc
	// SubagentParentLive reports whether this process currently owns or is
	// building the parent session. Desktop uses it to avoid probing a live tab's
	// lease during stale-subagent cleanup. Nil preserves lease-only cleanup.
	SubagentParentLive func(sessionPath string) bool
	// FileOverlay and TerminalRunner let a host transport (ACP) serve file
	// content from editor buffers and run foreground bash in a host terminal.
	// Both only change where tool I/O happens — tool names, descriptions, and
	// schemas stay byte-identical, so the provider-visible surface is unchanged.
	FileOverlay    builtin.FileOverlay
	TerminalRunner builtin.TerminalRunner
	// ProviderResolver routes every model role through a caller-owned provider
	// catalog. Nil preserves local behavior.
	ProviderResolver provider.Resolver
	// Ablation switches subsystems off for a benchmark arm, and is also the
	// process-local hard override supervised ACP workers use to force the planner
	// off. It wins over user/project configuration without mutating config or
	// changing the provider-visible prompt/tool surface. The zero value runs
	// everything.
	Ablation ablation.Set
	// SandboxNetworkOverride and WorkspaceOnly are process-local hard bounds for
	// supervised ACP workers. Nil/false preserve normal Reasonix config.
	SandboxNetworkOverride *bool
	SandboxBashOverride    string
	WorkspaceOnly          bool
	PinnedContextLoader    control.PinnedContextLoader
	SessionTemp            *sessiontemp.Manager // session-private temp manager; Rebuild reuses old's
	// Jobs and WorkspaceLease carry a hot model/settings swap's handoff (task
	// 890): when both are set, build() reuses them instead of creating a fresh
	// manager and lease, so the outgoing controller's background jobs survive
	// the swap. Both or neither — the manager's job-start observer retains the
	// lease it was created with, so supplying one without the other is
	// rejected rather than silently rebinding half of the pair.
	Jobs           *jobs.Manager
	WorkspaceLease *workspacelease.Owner
	RuntimeReload
	// OnStageTiming (任务 824) receives the one-line stage summary
	// ("total=…ms config=…ms …") that build() already renders for its own
	// "boot: stage timings" log. Observation only: the callback runs after the
	// build succeeded, must not mutate anything, and nil keeps the exact
	// previous behavior.
	OnStageTiming func(summary string)
	// deferPublish keeps a replacement generation private until migration and
	// commit succeed. Cold BuildRuntime leaves this false and publishes at boot.
	deferPublish bool
}

func recoveryHeadlessMode(opts Options) bool {
	return strings.TrimSpace(opts.HeadlessApprovalMode) != ""
}

// build is the assembly body behind BuildRuntime (and the Build compat
// wrapper): it loads config, resolves the model(s), wires the full runtime,
// and freezes the extension kernel snapshot from the objects it just
// assembled. The returned controller owns plugin subprocesses; call Close
// (via Controller.Close) to release them.
func build(ctx context.Context, opts Options) (*BuildResult, error) {
	bootTime := newBootTiming()
	ctx, opts, owner, fileWriteReceipt := bindRuntimeOwner(ctx, opts)
	stderr := opts.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	root := resolveWorkspaceRoot(opts.WorkspaceRoot)
	additionalDirs, err := normalizeAdditionalDirs(root, opts.AdditionalDirs)
	if err != nil {
		return nil, err
	}
	// tl1860 方案B：config 段三层缓存。用户级迁移并入 L1（每 user-config
	// 内容版本一次），项目级退役键迁移并入 L2（每 root），锁与冻结契约与
	// LoadModelRuntimeSnapshot 完全一致。迁移结果经 info.Migrations 供通知面。
	cfg, assemblyInfo, err := config.LoadBootRuntimeSnapshotForRoot(root)
	if err != nil {
		return nil, err
	}
	mig := &assemblyInfo.Migrations
	migrated, migErr := mig.LegacyResult, mig.LegacyErr
	deepSeekProtocolMigrated, deepSeekProtocolMigErr := mig.UserUpgradesChanged, mig.UserUpgradesErr
	stepLimitsMigrated, stepLimitMigErr := mig.StepLimitsChanged, mig.StepLimitsErr
	redactToolOutputMigrated, redactToolOutputMigErr := mig.RedactChanged, mig.RedactErr
	memoryCompilerMigrated, memoryCompilerMigErr := mig.MemoryCompilerChanged, mig.MemoryCompilerErr
	multiThresholdMigrated, multiThresholdMigErr := mig.MultiThresholdChanged, mig.MultiThresholdErr
	if err := opts.ModelSettings.Apply(cfg, root); err != nil {
		return nil, err
	}
	// Task 127: resolve the parallel full-access experiment once so confine,
	// write-claims, and write-access share one decision for this process.
	config.ApplyParallelFullAccess(cfg.ParallelFullAccessEnabled())
	bootTime.mark("config")
	deepSeekProtocolMigErr = deepSeekProtocolMigrationNoticeError(handleConfigLoadWarnings(opts, cfg), deepSeekProtocolMigErr)
	// Arm the credential-protection layers from the user-global [secrets]
	// section before any tool, hook, or plugin subprocess can spawn. Package
	// globals are correct here because [secrets] is user-global (project
	// reasonix.toml cannot override it), so concurrent workspaces agree.
	secrets.SetFilterSubprocessEnv(cfg.Secrets.FilterSubprocessEnv)
	secrets.SetProtectSensitiveFiles(cfg.Secrets.ProtectSensitiveFiles)
	secrets.RegisterCredentialEnvKeys(cfg.CredentialEnvNames())

	// Arm the Sentinel bottom lines (task 410) from the user-global [sentinel]
	// section, same scoping rationale as [secrets]: hard-forbidden defaults ON
	// (protection is not a feature), the exit scan starts behind an
	// experimental switch, and the protected system paths resolve here so the
	// rules stay pure string matching at call time. Interception records land
	// beside the other per-user state (stats/archive) as JSONL.
	hardForbiddenDefault := true
	if cfg.Sentinel.HardForbidden != nil {
		hardForbiddenDefault = *cfg.Sentinel.HardForbidden
	}
	sentinel.SetHardForbidden(hardForbiddenDefault)
	sentinel.SetExitScan(cfg.Sentinel.ExitScan)
	// 任务 895 穿透封堵实验开关（sentinel_penetration_guard）：缺省跟随
	// sentinel.PenetrationGuardDefault（与包 init、设置快照同一事实源），
	// 显式 `penetration_guard = false` 才关。
	penetrationDefault := sentinel.PenetrationGuardDefault
	if cfg.Sentinel.PenetrationGuard != nil {
		penetrationDefault = *cfg.Sentinel.PenetrationGuard
	}
	sentinel.SetPenetrationGuard(penetrationDefault)
	sentinel.SetProtectedBranches(cfg.Sentinel.ProtectedBranches)
	sentinel.SetDisabledRules(cfg.Sentinel.DisabledRules)
	// 852 调研改进建议 #2：disabled_rules 关掉硬底线过去零 WARN——一行配置
	// 即可静默关掉「yolo 下也拦」的安全底线，是配置面最危险的静默态。装配期
	// 即发日志；会话内通知一条在 sink 就绪后补发（见 GoalUsageTee 之后）。
	if rules := cfg.Sentinel.DisabledRules; len(rules) > 0 {
		slog.Warn("boot: sentinel: disabled_rules opts out of hard-forbidden rules",
			"rules", strings.Join(rules, ", "))
	}
	sentinel.SetHomeDir(config.ReasonixHomeDir())
	sentinelPaths := append([]string(nil), config.ReasonixManagedConfigPaths()...)
	if creds := config.UserCredentialsPath(); creds != "" {
		sentinelPaths = append(sentinelPaths, creds)
	}
	sentinel.SetProtectedPaths(sentinelPaths)
	if stateRoot := config.MemoryUserDir(); stateRoot != "" {
		sentinel.SetAuditPath(filepath.Join(stateRoot, "sentinel", "intercepts.jsonl"))
	}

	// Serialize the frontend's sink once: background jobs (below) emit from their
	// own goroutines, which can overlap a running turn's emission, so every emitter
	// shares this synchronized sink. It is created before extension preflight so
	// sidecar warnings and host/ui/* publishes land on the same channel as every
	// later notice. The job manager is session-scoped — its jobs outlive a turn
	// and are cancelled by Controller.Close.
	//
	// CostQuote must run before every host consumer (stats recorder, CLI
	// metrics via opts.Sink, ACP/eventwire bridges, Desktop) so all see the
	// same occurrence-time quote. Order from the agent:
	//   GoalUsageTee → Sync → CostQuote → [Recorder] → frontend
	// The controller coalesces before its ledger so every consumer shares boundaries.
	quoteCtx := &event.QuoteContext{
		DisplayRequest: billing.DisplayRequest{
			Currency: cfg.ExplicitDisplayCurrency(),
			Source:   billing.DisplaySourceExplicit,
		},
		BillingModeForModel: func(modelRef string) string {
			entry, ok := cfg.ResolveModel(modelRef)
			if !ok {
				return ""
			}
			return entry.ProviderBillingMode()
		},
		PricingContextForModel: func(modelRef string) billing.PricingContext {
			entry, ok := cfg.ResolveModel(modelRef)
			if !ok {
				return billing.PricingContext{}
			}
			return entry.PricingContextForModel(entry.Model)
		},
	}
	// Innermost: frontend sink (CLI metrics/ACP/Desktop bridge live here).
	quoted := opts.Sink
	// Record billable usage after quoting so history JSONL can store CostQuote.
	if source := strings.TrimSpace(opts.StatsSource); source != "" {
		quoted = stats.NewRecorder(quoted, config.StatsDir(), source)
	}
	quoted = event.NewCostQuoteSink(quoted, quoteCtx)
	sink := event.Sync(quoted)

	// Both sink wraps must complete BEFORE the extension UI hub closes over the
	// sink variable: a sidecar publish during preflight lands on this closure
	// from a wire-handler goroutine, and any later reassignment races it.
	// Goal token-budget accounting: the controller detects this tee and
	// attributes billable usage to the active goal turn's recorder. Both the
	// tee must ride the shared sink agents emit into directly.
	sink = control.NewGoalUsageTee(sink)

	// 852 调研改进建议 #2：装配期 WARN（上方 sentinel 装配处）之后，这里补
	// 会话内通知一条，让用户在会话里看见「哪些硬底线被配置关掉了」——静默
	// 关底线是配置面最危险的态。只在非空时发；内容与 WARN 同源。
	// tl1400：通知按进程去重——同一 disabled_rules 集合只在首次装配发一条
	// 会话 Notice，集合变化（增/删 id）或非空→空（恢复保护）才再发；装配期
	// WARN 不去重，日志可检索性不受影响。机制见 sentinel_disabled_rules.go。
	emitSentinelDisabledRulesNotice(sink, cfg.Sentinel.DisabledRules)

	// Extension preflight (stages 5b/7): start the installed, enabled v2 runtime
	// packages ONCE, here, before model resolution, so plugin-namespaced refs
	// (plugin/<plugin>/<provider>/<model>) resolve on the very first boot and the
	// same sidecar generation feeds the executor, planner, guardian, sub-agents,
	// the snapshot assembly, and the frontend catalog. With no runtime package
	// installed preflight is a no-op and the whole build below takes the
	// untouched pre-sidecar path. The generation moves up with it: the sidecar
	// handshake's session context carries this build's generation, and a fresh
	// controller has no session path yet, so the session ID is generation-scoped
	// (the handshake only requires a stable, non-empty identity).
	generation := nextRuntimeGeneration()
	sessionID := fmt.Sprintf("boot-%d", generation)
	proxySpec := cfg.NetworkProxySpec()
	extWarn := func(msg string) {
		redacted := secrets.RedactCredentials(msg)
		slog.Warn("boot: extension runtime: "+redacted, "root", root)
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: redacted})
	}
	// Stage 8a: the host extension UI hub serves every sidecar's host/ui/* calls
	// for this generation — publications become frontend events through the
	// controller sink, blocking prompts ride the controller's Ask channel. The
	// controller only exists after control.New below, so both seams indirect
	// through ctrlRef; traffic before that (a sidecar publishing during its
	// handshake) falls back to the same sink directly, matching the emission the
	// controller would have made.
	var ctrlRef atomic.Pointer[control.Controller]
	// Readiness signals for gateExtensionUIRequest: a sidecar may legally
	// issue host/ui/request right after extension/initialized, before the
	// controller exists. ready closes at ctrlRef.Store; failed closes on any
	// build error before the RuntimeSet takes ownership (the pendingMgr defer
	// below), so a startup request never hangs a dying build.
	controllerReady := make(chan struct{})
	controllerBuildFailed := make(chan struct{})
	extUIHub := uihub.New(uihub.Options{
		SessionID:  sessionID,
		Generation: generation,
		Owner:      owner,
		Emit: func(ev event.Event) {
			if c := ctrlRef.Load(); c != nil {
				c.EmitExtensionEvent(ev)
				return
			}
			sink.Emit(ev)
		},
		Request: func(reqCtx context.Context, req uihub.HubRequest) (map[string]any, bool, error) {
			return gateExtensionUIRequest(reqCtx, ctrlRef.Load, controllerReady, controllerBuildFailed,
				func(c *control.Controller) (map[string]any, bool, error) {
					return uihub.AskRequestFunc(c.Ask)(reqCtx, req)
				})
		},
		Warn: func(msg string) {
			slog.Warn("boot: extension UI hub: "+msg, "root", root)
		},
	})
	extensionMgr, err := preflightExtensionRuntimes(ctx, config.ReasonixHomeDir(), extensionBoot{
		session:   protocol.SessionContext{SessionID: sessionID, WorkspaceRoot: root, Generation: generation},
		ui:        extUIHub,
		onWarning: extWarn,
	}, opts.Extensions, planForPreflight(opts, generation))
	if err != nil {
		return nil, fmt.Errorf("boot: %w", err)
	}
	bootTime.mark("extensions")
	// Until the RuntimeSet takes ownership at snapshot assembly, every error
	// path between here and there must retire the preflighted sidecars — no
	// process may outlive a failed build.
	pendingMgr := extensionMgr
	defer func() {
		if pendingMgr != nil {
			close(controllerBuildFailed)
			_ = pendingMgr.Close()
		}
	}()

	// The build's provider resolution base: the caller-owned broker when
	// injected, the local config-backed resolver otherwise. When a started
	// sidecar declares providers, fold them in NOW (stage 7) with the
	// provider:<ref> slot claims from the same manifest data the kernel's
	// ReplaceClaims pass uses, so first-boot model resolution sees them. A
	// conflict with the base catalog that lacks the plugin's claim is fatal,
	// the same class as a required runtime that cannot start: booting without
	// the declared provider would silently change what the session is.
	modelCapabilities := config.NewModelCapabilityResolver()
	baseResolver := opts.ProviderResolver
	if baseResolver == nil {
		baseResolver = NewLocalProviderResolverWithCapabilities(cfg, proxySpec, modelCapabilities)
	}
	effectiveResolver := opts.ProviderResolver
	if effectiveResolver == nil {
		effectiveResolver = baseResolver
	}
	var extensionResolver provider.Resolver
	if extensionMgr != nil {
		declares := false
		for _, client := range extensionMgr.Clients() {
			if len(client.Handshake().Providers) > 0 {
				declares = true
				break
			}
		}
		if declares {
			claims, claimsErr := resolveReplacementClaims(extensionMgr.Contributions())
			if claimsErr != nil {
				return nil, fmt.Errorf("boot: %w", claimsErr)
			}
			merged, mergeErr := mergeSidecarProviders(baseResolver, extensionMgr, claims, owner)
			if mergeErr != nil {
				return nil, fmt.Errorf("boot: %w", mergeErr)
			}
			installSidecarStreamRouters(extensionMgr, merged)
			effectiveResolver = merged
			extensionResolver = merged
		}
	}

	// Fall through a keyless default_model to the next configured chat model
	// instead of hard-failing every command on "missing env X_API_KEY" (issue
	// #6996). The fallback only kicks in when the caller did not pass an
	// explicit opts.Model; explicit choices still fail loudly.
	modelName := opts.Model
	if modelName == "" {
		if resolved, _, ok := cfg.ResolveNewSessionChatModel(); ok {
			modelName = resolved
		}
	}
	// opts.AgentPreset/opts.TokenMode now seed the session quality floor (see
	// the SetQualityFloor call after control.New); light folds to standard.
	keepPolicy := agentKeepPolicy(cfg.Agent.Keep)
	// Entry resolution: the caller-owned broker is authoritative for every
	// ref; the extension-merged resolver only owns plugin refs — a config ref
	// keeps the full config entry (kind, endpoint, credentials, balance URL,
	// missing-key notice), exactly as without extensions installed.
	entryResolver := opts.ProviderResolver
	if entryResolver == nil && extensionResolver != nil && providerext.PluginRefOwner(modelName) != "" {
		entryResolver = extensionResolver
	}
	entry, modelRef, err := resolveModelEntry(entryResolver, cfg, modelName)
	if err != nil {
		return nil, err
	}
	if opts.EffortOverride != nil {
		// Task 1042 (issue #62): EffortOverride can arrive as persisted residue
		// (a desktop-tabs.json tab.effort restored onto a model whose current
		// config declares no effort vocabulary, or a level outside a declared
		// list) — it never passed through a live /effort command's
		// NormalizeEffort gate. Passing it through raw hard-failed the whole
		// session build (resolver.go's NormalizeEffort → errEffortNotConfigurable)
		// and blocked every subsequent turn; the same-session model switch
		// (app_model.go's SetModelForTab) already silently drops such a value.
		// Mirror that contract here so every residual-effort path — startup,
		// settings-apply, runtime reload, rebind — degrades to provider default
		// instead of refusing to boot. Plugin-namespaced refs keep their
		// residue untouched: their effort vocabulary is owned by the sidecar
		// adapter, not by a config entry this layer can validate.
		if providerext.PluginRefOwner(modelName) == "" {
			if normalized, nerr := config.NormalizeEffort(entry, *opts.EffortOverride); nerr != nil {
				sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn,
					Text:   "Ignoring the saved reasoning-effort override: this model cannot configure it.",
					Detail: fmt.Sprintf("saved effort %q is not supported by model %q; the session runs at the model's default depth instead.", *opts.EffortOverride, modelRef)})
				opts.EffortOverride = nil
			} else {
				entry.Effort = normalized
				opts.EffortOverride = &normalized
			}
		} else {
			entry.Effort = *opts.EffortOverride
		}
		if opts.EffortOverride != nil && entry.Kind == "anthropic" && strings.TrimSpace(entry.Effort) != "" && strings.TrimSpace(entry.Thinking) == "" {
			entry.Thinking = "adaptive"
		}
	}
	// RequireKey fails fast on a missing credential (run/serve); plugin-
	// namespaced refs carry no config credential — the extension provider holds
	// its own keys — so the merged resolver's resolution is their only gate.
	if opts.RequireKey && opts.ProviderResolver == nil && providerext.PluginRefOwner(modelName) == "" {
		if err := cfg.Validate(modelName); err != nil {
			return nil, err
		}
	}

	if migErr != nil {
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "Config migration did not complete.", Detail: "config migration from ~/.reasonix failed: " + migErr.Error()})
	} else if migrated != nil {
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: migrated.Notice()})
	}
	if deepSeekProtocolMigrated {
		sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelInfo,
			Text:   "User configuration was upgraded.",
			Detail: "Legacy built-in DeepSeek defaults now use Chat Completions with independent web search. Explicit custom routes remain unchanged. Protocol changes start a new provider cache prefix; later requests rebuild normal prefix-cache reuse.",
		})
	} else if deepSeekProtocolMigErr != nil {
		sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelWarn,
			Text:   "DeepSeek protocol migration did not complete.",
			Detail: deepSeekProtocolMigErr.Error(),
		})
	}
	if stepLimitsMigrated || cfg.IgnoredLegacyAgentStepLimits() {
		level := event.LevelInfo
		text := "Deprecated agent step limits were removed."
		detail := "[agent].max_steps and planner_max_steps are no longer used; Reasonix now manages interactive progress automatically. " +
			"Use the CLI --max-steps flag for a one-off run or [bot].max_steps for unattended bot sessions."
		if stepLimitMigErr != nil {
			level = event.LevelWarn
			text = "Deprecated agent step limits were ignored."
			detail += " The old keys were ignored but could not be removed: " + stepLimitMigErr.Error()
		}
		sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  level,
			Text:   text,
			Detail: detail,
		})
	} else if stepLimitMigErr != nil {
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "Deprecated agent step-limit migration did not complete.", Detail: stepLimitMigErr.Error()})
	}
	if redactToolOutputMigrated || redactToolOutputMigErr != nil {
		level := event.LevelInfo
		text := "Deprecated redact_tool_output setting was removed."
		detail := "[secrets].redact_tool_output no longer has any effect: ordinary model/tool content and local session/job artifacts now preserve their original text. Explicit diagnostics and reasonix doctor redact-sessions still redact credential values."
		if redactToolOutputMigErr != nil {
			level = event.LevelWarn
			text = "Deprecated redact_tool_output setting was ignored."
			detail += " The old key could not be removed: " + redactToolOutputMigErr.Error()
		}
		sink.Emit(event.Event{Kind: event.Notice, Level: level, Text: text, Detail: detail})
	}
	if memoryCompilerMigrated || memoryCompilerMigErr != nil {
		level := event.LevelInfo
		text := "Deprecated memory_compiler setting was removed."
		detail := "The Memory v5 execution compiler has been removed from Reasonix: [agent].memory_compiler no longer has any effect, user turns are never replaced by compiled execution contracts, and no compiler state is written. Old transcripts containing compiled turns still display normally."
		if memoryCompilerMigErr != nil {
			level = event.LevelWarn
			text = "Deprecated memory_compiler setting was ignored."
			detail += " The old key could not be removed: " + memoryCompilerMigErr.Error()
		}
		sink.Emit(event.Event{Kind: event.Notice, Level: level, Text: text, Detail: detail})
	}
	if multiThresholdMigrated || multiThresholdMigErr != nil {
		level := event.LevelInfo
		text := "上下文维护已简化为单一自动压缩阈值。"
		detail := "Context maintenance now uses a single automatic compact_ratio (default 0.80). soft_compact_ratio, tool_result_snip_ratio, compact_force_ratio, cold_resume_prune, and context_editing were removed from config."
		if multiThresholdMigErr != nil {
			level = event.LevelWarn
			text = "Deprecated multi-threshold compaction keys were ignored."
			detail += " The old keys could not be removed: " + multiThresholdMigErr.Error()
		}
		sink.Emit(event.Event{Kind: event.Notice, Level: level, Text: text, Detail: detail})
	}
	migration.MigrateLegacyMemorySources(sink)
	migration.MigrateLegacySessionSources(sink)
	if ignored := cfg.IgnoredProjectDefaultModel(); ignored != "" {
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "Ignored the project config's default_model.", Detail: fmt.Sprintf("./reasonix.toml sets default_model = %q but no configured provider serves it; using %q from your user config instead. Edit or remove that default_model line to silence this notice.", ignored, cfg.DefaultModel)})
	}

	// A resolvable model whose API key env is unset would otherwise build fine
	// (RequireKey is false so the UI stays reachable) and then fail silently on the
	// first request, showing as an empty/dead model. Surface the cause up front.
	if !opts.RequireKey && entry.RequiresAPIKey() && entry.APIKey() == "" {
		sink.Emit(event.Event{Kind: event.Notice, Text: "Selected model is missing its API key.", Detail: fmt.Sprintf("model %q is selected but its API key %s is not set — requests will fail until you set it", modelName, entry.APIKeyEnv)})
	}
	// Every role setting lazily acquires a workspace write lease on the first
	// real writer. Read-only turns never take the lease. A hot model/settings
	// swap hands the outgoing controller's pair over instead (task 890): the
	// manager's job-start observer already retains that same lease, and a
	// fresh manager would kill the background jobs still running while a
	// fresh lease would orphan their retains. Both or neither.
	if (opts.Jobs == nil) != (opts.WorkspaceLease == nil) {
		return nil, fmt.Errorf("jobs handoff requires boot.Options.Jobs and boot.Options.WorkspaceLease together")
	}
	var workspaceLease *workspacelease.Owner
	var jm *jobs.Manager
	if opts.Jobs != nil {
		workspaceLease = opts.WorkspaceLease
		jm = opts.Jobs
	} else {
		jobOptions := []jobs.Option{
			jobs.WithStalledWarningAfter(time.Duration(cfg.BackgroundJobStalledWarningSeconds()) * time.Second),
			jobs.WithSessionOwnershipProbe(agent.SessionLeaseHeldByCurrentRuntime),
		}
		workspaceLease, err = workspacelease.New(root, config.WorkspaceLeaseDir(), func() {
			sink.Emit(event.Event{
				Kind:   event.Notice,
				Level:  event.LevelInfo,
				Code:   event.NoticeCodeWorkspaceLease,
				Text:   "Another session is writing to this workspace; this session will continue automatically when it is safe.",
				Detail: "workspace write lease is busy; read-only work remains concurrent",
			})
		})
		if err != nil {
			return nil, fmt.Errorf("initialize workspace write lease: %w", err)
		}
		jobOptions = append(jobOptions, jobs.WithJobStartObserver(workspaceLease.RetainUntil))
		jm = jobs.NewManager(sink, jobOptions...)
	}
	sessionDir := opts.SessionDir
	if sessionDir == "" {
		sessionDir = config.SessionDir()
	}
	// Task 155: the conversation store is a four-stage path (v3_only ->
	// dual_write_read_v3 -> dual_write_read_v4 -> v4_only). A hand-edited
	// settings.toml that jumps straight to v4_only is clamped to the staged
	// mode first: the read side must not trust v4 before a dual-write stage
	// actually ran. Write side is fixed for the process lifetime (the bridge is
	// created here); the read side is live-switchable through SetReadsV4.
	storageMode, storageClamped := config.ResolveSafeSessionStorageMode(
		config.SessionStorageMode(cfg), config.SessionStorageHistoryModes())
	if storageClamped {
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn,
			Text: "session storage mode clamped to " + storageMode + ": v4_only needs a completed dual-write stage first"})
	}
	var sessionV4 *control.SessionV4Bridge
	if config.SessionV4WritesEnabledForMode(storageMode) {
		bridge, bridgeErr := control.NewSessionV4Bridge(config.SessionStoreDir())
		if bridgeErr != nil {
			sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "session v4 bridge disabled: " + bridgeErr.Error()})
		} else {
			bridge.SetReadsV4(config.SessionV4ReadsEnabledForMode(storageMode))
			bridge.SetV3Frozen(config.SessionV3FrozenForMode(storageMode))
			sessionV4 = bridge
		}
	}
	reconcileCleanupPending := opts.CleanupPendingReconciler
	if reconcileCleanupPending == nil {
		reconcileCleanupPending = control.ReconcileCleanupPending
	}
	if err := reconcileCleanupPending(sessionDir); err != nil {
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "cleanup-pending reconciliation failed: " + err.Error()})
	}
	bootTime.mark("session")

	// proxySpec was computed during extension preflight (the merged resolver's
	// local base needs it); validate it before any provider construction.
	if err := netclient.Validate(proxySpec); err != nil {
		return nil, err
	}
	balanceClient, err := netclient.NewHTTPClient(proxySpec, netclient.TransportOptions{})
	if err != nil {
		return nil, err
	}
	execProv, err := resolveProvider(effectiveResolver, cfg, proxySpec, provider.Selection{Ref: modelRef, Effort: opts.EffortOverride})
	if err != nil {
		return nil, err
	}
	bootTime.mark("provider")
	// tl1229: prompt-stage internal segments (pure timing + one log line at
	// the stage close; no behavior or prompt-content change).
	promptSegs := newPromptSegments()
	// tl1683 ①/④: the 363A reuse decision is taken BEFORE the prompt phase
	// runs. The reuse branch serves the previous assembly's system prompt
	// verbatim, so every prompt-phase work item below (shell probe, memory
	// migrate/pin/load/compose) produces a result that is thrown away — yet
	// it was all paid for. That is why a "hot path" boot still showed a 35s
	// prompt phase (tl1683 归因报告 §4.4: the 363A reuse covered
	// skills/commands/hooks only; the memory segments ran unconditionally).
	implicitSkillInvocation := cfg.ImplicitSkillInvocationEnabled()
	canReuseDiscovery := opts.ReuseAssembly != nil && shouldReuseDiscovery(opts.PreviousPlan)
	canReuseSkills := canReuseDiscovery &&
		opts.ReuseAssembly.ImplicitSkillInvocation == implicitSkillInvocation
	// The stored prompt replaces the assembled one only when it carries
	// content; an empty stored prompt must not drop the fresh assembly.
	reusePrompt := canReuseSkills && strings.TrimSpace(opts.ReuseAssembly.SystemPrompt) != ""
	// tl1683 ④: the shell resolution runs subprocess health probes
	// (`bash -c true`, a 3s budget per candidate on Windows) and the reuse
	// branch serves the previous prompt anyway — so a reused build reuses
	// the previous resolution instead of paying the probe again.
	//
	// tl1771: point shell probe persistence at the per-user cache root before
	// the first resolution, so this boot's discovery verifies last boot's
	// successful bash path first instead of re-walking all three routes. Must
	// precede ResolveShell below; empty CacheDir keeps persistence disabled
	// (best-effort like every cache-root consumer).
	sandbox.SetShellProbeCacheDir(config.CacheDir())
	shell := sandbox.Shell{}
	shellReused := false
	if reusePrompt && opts.ReuseAssembly.Shell.Path != "" {
		shell = opts.ReuseAssembly.Shell
		shellReused = true
	} else {
		shell = sandbox.ResolveShell(cfg.Tools.Shell.Prefer, cfg.Tools.Shell.Path, stderr)
	}
	promptSegs.mark("shell")

	sysPrompt, err := cfg.ResolveSystemPromptForRoot(root)
	if err != nil {
		if !config.IsMissingSystemPromptFile(err) {
			return nil, err
		}
		// A stale missing prompt file must not block startup: warn and fall back
		// to the inline (or built-in default) system prompt. Other read failures
		// stay fatal so Reasonix never runs without explicitly configured policy.
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: err.Error() + "; falling back to inline/default system prompt"})
		sysPrompt = cfg.InlineSystemPrompt()
	}
	// Output style: fold the selected persona/tone block into the base prompt
	// before language/memory/skills append, so a "replace" style (keep-coding
	// false) still keeps those. Applied once, into the cache-stable prefix.
	if st, ok := outputstyle.Resolve(cfg.Agent.OutputStyle, outputstyle.Dirs()); ok {
		sysPrompt = outputstyle.Apply(sysPrompt, st)
	}
	sysPrompt = appendCorePolicies(sysPrompt)
	// Path-scoped rules (#9886): the project .reasonix/rules plus the user's
	// shared rules, filtered by what the workspace actually contains. Folded into
	// the cache-stable prefix, so a change takes effect from the next session.
	if section, warnings := loadRulesSection(root); section != "" {
		sysPrompt += "\n\n" + section
		for _, warning := range warnings {
			slog.Warn("boot: rules", "warning", warning)
		}
	} else if len(warnings) > 0 {
		for _, warning := range warnings {
			slog.Warn("boot: rules", "warning", warning)
		}
	}
	sysPrompt += "\n\n" + sessioncontext.PolicyBlock()
	promptSegs.mark("base_prompt")
	sessionContextStatic := sessioncontext.Sections{Workspace: currentWorkspacePromptLine(root)}
	// Execution modes no longer exist. Host obligations are fact-driven and
	// never rewrite the cache-stable system prefix or tool schemas.
	if cfg.EnvironmentEnabled() {
		// tl1614: the label is debounce-persisted like the probes below it —
		// first boot pins it, later boots keep serving the persisted value
		// until [tools.shell] config changes (see shell_label_snapshot.go).
		shellLabel := stableShellLabel(shell, cfg.Tools.Shell.Prefer, cfg.Tools.Shell.Path, config.CacheDir(), sink)
		envSection := environment.FormatSection(
			environment.RunProbesWithOptions(ctx, environment.DefaultProbes(), environment.ProbeOptions{
				Overrides: cfg.Environment.Tools,
				DenyRoots: []string{root},
				// Persist probe results across restarts so transient probe flaps do
				// not generate needless session-context replacements.
				SnapshotDir: config.CacheDir(),
			}),
			runtime.GOOS+"/"+runtime.GOARCH,
			shellLabel,
			cfg.Environment.Tools,
		)
		sessionContextStatic.Environment = envSection
	}
	sessionContextStatic.Environment = appendOfflineEnvironmentNote(sessionContextStatic.Environment, cfg.Environment.Offline)
	promptSegs.mark("env_probes")

	// Stable memory policy and REASONIX.md / AGENTS.md standing instructions
	// enter the system prompt. Pinned facts and the background index remain in
	// the controller-owned session-context snapshot.
	//
	// tl1683 ①: the three memory segments (migrate / pinned / load) were the
	// boot hot path's dominant cost — the migrate segment alone was 98.9% of
	// the P95 growth (21–29s against a 295ms hot / 1240ms cold own workload).
	// A 363A reuse build serves the previous prompt verbatim, so this work
	// was pure waste there. When the store is unchanged (cheap stat
	// fingerprint, no file content read) the previous snapshot is reused.
	memOptions := memory.Options{CWD: root, UserDir: config.MemoryUserDir()}
	memReused := false
	var mem *memory.Set
	if reusePrompt && opts.ReuseAssembly.Memory != nil {
		if fingerprint := opts.ReuseAssembly.MemoryFingerprint; fingerprint != "" &&
			fingerprint == memory.FingerprintFor(memOptions) {
			mem = opts.ReuseAssembly.Memory
			memReused = true
		}
	}
	// tl1876 断言②③：memory 指纹失配（standing docs/facts 任一变更）时整个
	// prompt 复用作废——否则下方 !reusePrompt 恒跳过 Compose，回写「新指纹+
	// 旧 prompt」黏性（1022 只看 reusePrompt 的三断言实锤）。置 false 后走
	// 全新组装（Load 重载 + Compose 重组），新 prompt 自然含新文档内容。
	// Memory==nil（首建/禁用）不在此列——原语义 prompt 自带段照常复用。
	if reusePrompt && opts.ReuseAssembly.Memory != nil && !memReused {
		reusePrompt = false
	}
	if !memReused {
		if _, err := memory.StoreFor(config.MemoryUserDir(), root).MigrateV2(); err != nil {
			sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "Memory metadata migration did not complete.", Detail: err.Error()})
		}
	}
	promptSegs.mark("memory_migrate")
	// Record activation: pinned on facts that only pin through the legacy
	// default, so the pinned budget and /memory act on explicit choices.
	// Injection is unchanged; each rewrite keeps a rollback revision, and the
	// budget check passes by construction — a body-for-body replacement never
	// grows the total.
	if !memReused {
		if _, err := memory.StoreFor(config.MemoryUserDir(), root).MaterializeLegacyPinned(); err != nil {
			sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: "Legacy pinned-memory materialization did not complete.", Detail: err.Error()})
		}
	}
	promptSegs.mark("memory_pinned")
	// tl1193b: resolve the plan-E pinned-index lab switch (agent
	// experimental_pinned_index) into the memory package gate once before the
	// first Load — capabilityGroups boot-snapshot precedent, restart to apply.
	// Default off keeps the legacy full-body pinned injection byte-for-byte.
	memory.SetPinnedIndexMode(cfg.Agent.ExperimentalPinnedIndex)
	// tl1733: resolve the injection-slimming lab switch (agent
	// experimental_memory_index_slim) the same way — ON is the emergency
	// bypass (background index stops injecting, pinned only), OFF keeps the
	// default slimmed injection pipeline. Restart to apply.
	memory.SetMemoryIndexSlimMode(cfg.Agent.ExperimentalMemoryIndexSlim)
	// tl2024: resolve the checkpoint external-change drift detector gate
	// (agent experimental_checkpoint_drift) the same way — the load path reads
	// one atomic word instead of re-parsing config on every load/save
	// classify; the desktop flip re-stores the gate live so the banner path
	// applies without a restart. Default off keeps the load path
	// byte-identical (iron rule 2).
	agent.SetCheckpointDriftGate(cfg.Agent.ExperimentalCheckpointDrift)
	if !memReused {
		mem = memory.Load(memOptions)
	}
	promptSegs.mark("memory_load")
	projectChecks := instruction.ExtractHostChecks(mem.Docs)
	promptSegs.mark("host_checks")
	// sysPromptBase is the assembled prefix up to (but not including) the memory
	// region: base prompt + core policies + workspace + environment. A
	// post-compaction memory reload reuses it so only the # Memory region is
	// regenerated from the latest on-disk memory.
	sysPromptBase := sysPrompt
	// tl1683 ①: a reused prompt already carries its own memory region, so
	// composing again would only produce a string that is discarded below.
	if !reusePrompt {
		sysPrompt = memory.Compose(sysPrompt, mem)
	}
	promptSegs.mark("memory_compose")

	// Skills: rediscovery skipped on no-op/interceptor/UI rebuilds when
	// ReuseAssembly is retained from the previous BuildResult.
	var skillStore *skill.Store
	var skills []skill.Skill
	var allSkillStore *skill.Store
	var allSkills []skill.Skill
	if canReuseSkills {
		skills = opts.ReuseAssembly.Skills
		allSkills = skills
		// tl1224 禁用仍注入修复：the reuse branch used to build the live store
		// with NO config filters — a no-op/provider/MCP-only rebuild swapped in
		// an unfiltered store, so config-disabled skills and excluded roots
		// re-entered the per-turn injection (skills catalog + capability
		// directory) even though the reused enabled list was filtered. The
		// store mirrors the fresh path's filters; List() itself re-scans lazily
		// so reuse keeps its rediscovery-free cost. The management store stays
		// disabled-name-free (it must list hidden skills), same as the fresh
		// path — two stores, one filter delta.
		skillStore = skill.New(skill.Options{
			ProjectRoot: root, CustomPaths: cfg.SkillCustomPaths(), PluginPaths: cfg.PluginPackageSkillOwners(),
			PluginAgentPaths: cfg.PluginPackageAgentOwners(), ExcludedPaths: cfg.SkillExcludedPaths(),
			DisabledNames: collabDisabledSkillNames(cfg), DisableBuiltinNames: featureGatedBuiltinNames(cfg),
			MaxDepth: cfg.SkillMaxDepth(), Stderr: io.Discard,
		})
		allSkillStore = skill.New(skill.Options{
			ProjectRoot: root, CustomPaths: cfg.SkillCustomPaths(), PluginPaths: cfg.PluginPackageSkillOwners(),
			PluginAgentPaths: cfg.PluginPackageAgentOwners(), ExcludedPaths: cfg.SkillExcludedPaths(),
			MaxDepth: cfg.SkillMaxDepth(), Stderr: io.Discard,
		})
		if reusePrompt {
			sysPrompt = opts.ReuseAssembly.SystemPrompt
		}
	} else {
		// Task 919: both stores read the same on-disk skill tree and differ only
		// in disabled-name filters, so they share one parse cache — the second
		// List() reuses the first's parses instead of re-reading every file.
		parseCache := skill.NewParseCache()
		skillStore = skill.New(skill.Options{
			ProjectRoot: root, CustomPaths: cfg.SkillCustomPaths(), PluginPaths: cfg.PluginPackageSkillOwners(),
			PluginAgentPaths: cfg.PluginPackageAgentOwners(), ExcludedPaths: cfg.SkillExcludedPaths(),
			DisabledNames: collabDisabledSkillNames(cfg), DisableBuiltinNames: featureGatedBuiltinNames(cfg),
			MaxDepth: cfg.SkillMaxDepth(), Stderr: opts.Stderr, ParseCache: parseCache,
		})
		skillStore.ConfigureInvocationPolicy("", nil)
		skills = skillStore.List()
		allSkillStore = skill.New(skill.Options{ProjectRoot: root, CustomPaths: cfg.SkillCustomPaths(), PluginPaths: cfg.PluginPackageSkillOwners(), PluginAgentPaths: cfg.PluginPackageAgentOwners(), ExcludedPaths: cfg.SkillExcludedPaths(), MaxDepth: cfg.SkillMaxDepth(), Stderr: io.Discard, ParseCache: parseCache})
		allSkills = allSkillStore.List()
		if implicitSkillInvocation {
			sysPrompt += "\n\n" + skill.InvocationPolicyBlock()
		}
	}
	promptSegs.mark("skills")
	// tl1741：跨会话协作撤开关——通讯录索引段无条件进 prompt（原默认开=
	// 已在集，provider-visible 面零变化）。
	// Name the directory in the prompt itself, in the words the user is
	// likely to say. Tool schemas alone do not teach the model that
	// 「通讯录」 maps to list_addressable_sessions / talk_to_session, and the
	// first package shipped without this line — the model answered "no such
	// tool" even with the tools registered.
	// tl1859（撞面修复）：追加点幂等化——池里存的 assembly.SystemPrompt 是
	// 最终版（已含本段），复用轮 serve 后若再裸追加，每复用一次多一份
	// （多轮累积，provider-visible 前缀漂移）。strip 旧段再追加，恰一份。
	// 冷建路径输入无旧段，TrimSuffix 为 no-op，行为逐字节等价。
	// tl1963：官方 DeepSeek-V4-Pro persona 拼接层已整体移除（上游遗留特性，
	// 用户 20261203 拍板清理），system prompt 不再含任何 per-model 分支。
	// tl2136（方案 B 三点拍板）：决策模式注入块从 desktop 消息尾状态机
	// （arm/pending/CAS/rearm）整体迁到 system prompt 尾部追加点——恒注入
	// 无状态机，局部压缩只折叠消息区、system 前缀天然免疫（问题 A 根治）。
	// 两个门是 boot 快照（restart-to-apply，与 boot 档位族一致）；固化文件
	// 路径此处解析一次，文件【内容】由追加点每次重组现读（旧会话一次全量
	// 压缩后 memoryReload 即拼出块，无需重启）。旧块剥离与追加次序见
	// applyPromptTailBlocks。
	dpBlockOpts := agent.DecisionPatternsSystemOptions{
		Enabled: cfg.Agent.ExperimentalDecisionPatterns,
		Layered: cfg.Agent.ExperimentalDecisionPatternsLayered,
		Path:    decisionPatternFilePath(cfg),
	}
	sysPrompt = applyPromptTailBlocks(sysPrompt, dpBlockOpts)
	// tl2450: strip-only — boot assembly runs before the executor exists (no
	// conversation path is resolvable); this removes a stale duty section from
	// a pooled assembly (root-scoped last-writer-wins, never per conversation).
	sysPrompt = agent.ApplySessionDutySection(sysPrompt, "")
	promptSegs.mark("collab_block")
	// tl1229: one greppable line for the prompt stage's internal segments —
	// the before-data the 1193 family optimizes against. Emitted before the
	// stage-close mark so "prompt" stays the whole-window number.
	slog.Info("boot: prompt segments", "summary", promptSegs.summary())
	// tl1683 ⑤: the reuse facts of THIS build, as one greppable line. The
	// bench used to call a boot "hot path" purely because a pool hit line
	// sat near it — but a pool hit only means the pool HAD an entry, not
	// that the build took the reuse branch. Before tl1683 the memory
	// segments ran unconditionally, so every hit-paired boot re-ran the
	// full prompt assembly and the 363① gate measured a path that does not
	// exist (tl1683 归因报告 §4.4: 111/111 hot samples came from the hit
	// pairing, 0 from the phase-budget heuristic — a constant-FAIL gate).
	// This line is the boot's own evidence of what it actually reused.
	slog.Info("boot: assembly reuse",
		"prompt", reusePrompt,
		"memory", memReused,
		"shell", shellReused,
	)
	bootTime.mark("prompt")

	// tl2450: live resolver for the current conversation's transcript path —
	// nil until bound right after the executor is created below; the method
	// value resolves the LIVE session path at call time, so every reload()
	// reads the conversation actually being served.
	var dutySessionPath func() string

	// memoryReload regenerates only the memory (# Memory) region of the system
	// prompt from the latest on-disk memory, keeping the assembled prefix
	// (base + policies + workspace + environment) and the skills policy block
	// identical to boot time. The controller invokes it after
	// a compaction — a low-frequency cache-reset point — so a long-running
	// session does not keep serving stale memory in its system prefix.
	//
	// tl2181（根因 d 定谳）：rebuildHostState 在每次 Resume / 每次维护收尾都会
	// 调这个闭包（tl1735：Resume 无条件跑），而闭包每次都全额 memory.Load+
	// Compose——20261211 现场每轮 resume 的 host state rebuild 1.0-2.2s、
	// prompt_changed=false（结果与上次逐字节相同，工作全废）。指纹（与
	// tl1683/assembly reuse 同一 memory.FingerprintFor 机制：facts+standing
	// docs 的 stat，无文件内容读）没变即原样复用上次重组结果，存储真变更才
	// 重读盘。闭包内变量即缓存，一个 controller 一个 lineage，无跨会话共享面。
	// tl2450（收紧）：withDuty 门控职责段——压缩收尾面之外 strip-only。
	var reloadMemoMu sync.Mutex // tl2181：resume 与维护收尾两链可能并发进闭包
	var reloadMemoFingerprint string
	var reloadMemoBase string
	var reloadMemoDutyPath string
	var reloadMemoDutySection string
	var reloadMemoDuty string
	var memoryReload = func(withDuty bool) string {
		reloadMemoMu.Lock()
		defer reloadMemoMu.Unlock()
		reloadOpts := memory.Options{CWD: root, UserDir: config.MemoryUserDir()}
		fingerprint := memory.FingerprintFor(reloadOpts)
		if fingerprint != reloadMemoFingerprint || reloadMemoBase == "" {
			rebuilt := memory.Compose(sysPromptBase, memory.Load(reloadOpts))
			// Mirror the boot-time assembly exactly: base + memory + skills
			// policy block. This used to append the skills index instead, which
			// boot never puts in the system prompt (the catalog travels in the
			// session-context snapshot), so the first compaction of every session
			// shifted the provider-visible prefix and dropped the policy block.
			if implicitSkillInvocation {
				rebuilt += "\n\n" + skill.InvocationPolicyBlock()
			}
			// 任务 1005 C4 → tl1741：sessionCollab 撤开关常开，boot 在 skills policy
			// 之后追加通讯录索引段。压缩后的 memory 重建必须与 boot 同构，否则
			// 会话在首次压缩后就丢掉该段教学（模型会对「通讯录」答 no such tool）。
			// tl1859：与 boot 主路径共用幂等追加点（输入来自 sysPromptBase，无旧
			// 段时行为与裸追加逐字节等价）。
			// tl2136：同构硬要求扩到决策模式块——boot 闭包旧底稿（sysPromptBase）
			// 不含动态追加段，若块只拼进 boot 主路径，旧会话压缩后块不长出（要等
			// 重启）。走同一个 applyPromptTailBlocks，块从固化文件现读现拼：旧会话
			// 一次全量压缩后注入即生效（方案 B 拍板第 3 点）。
			rebuilt = applyPromptTailBlocks(rebuilt, dpBlockOpts)
			reloadMemoBase = rebuilt
			reloadMemoFingerprint = fingerprint
		}
		if !withDuty {
			// tl2450: strip-only — non-compaction face (A2 red line); base
			// itself carries none, the strip keeps that literal.
			return agent.ApplySessionDutySection(reloadMemoBase, "")
		}
		dutyPath := ""
		if dutySessionPath != nil {
			dutyPath = dutySessionPath()
		}
		dutySection := agent.SessionDutySection(dutyPath)
		// tl2450: duty memo keys on the live path+section — a rebind or a
		// set_session_purpose must recompose (sub-ms sidecar read).
		if dutyPath == reloadMemoDutyPath && dutySection == reloadMemoDutySection && reloadMemoDuty != "" {
			return reloadMemoDuty
		}
		rebuilt := agent.ApplySessionDutySection(reloadMemoBase, dutySection)
		reloadMemoDutyPath = dutyPath
		reloadMemoDutySection = dutySection
		reloadMemoDuty = rebuilt
		return rebuilt
	}

	reg := tool.NewRegistry()
	writeRoots := cfg.WriteRootsForRoot(root)
	// User-global [sandbox] allow_global common dirs are honored for every
	// project/session without approval (including subdirectories). Inject them
	// before conditional overrides so each project boots with them pre-granted.
	writeRoots = appendUniquePaths(writeRoots, cfg.GlobalAllowRoots()...)
	writeRoots = appendUniquePaths(writeRoots, additionalDirs...)
	if opts.WorkspaceOnly {
		writeRoots = appendUniquePaths([]string{root}, cfg.GlobalAllowRoots()...)
	}
	networkEnabled := cfg.Sandbox.Network
	if opts.SandboxNetworkOverride != nil {
		networkEnabled = *opts.SandboxNetworkOverride
	}
	bashMode := cfg.BashMode()
	if override := strings.TrimSpace(opts.SandboxBashOverride); override != "" {
		bashMode = override
	}
	forbidReadRoots := RuntimeForbidReadRoots(cfg, root)
	// managedConfig names the Reasonix-owned config FILES (config.toml,
	// compatibility TOMLs, legacy v0.x config.json) the file-writers may repair
	// outside the workspace after a fresh per-write human approval. The bash
	// OS-sandbox write roots deliberately stay unwidened: config repair goes
	// through the approval-gated file tools, not raw shell writes.
	managedConfig := builtin.NewManagedConfigPaths(config.ReasonixManagedConfigPaths())
	bashSpec := sandbox.Spec{Mode: bashMode, WriteRoots: writeRoots, ForbidReadRoots: forbidReadRoots, Network: networkEnabled}
	bashSpec.Shell = shell
	// The session-data guard blocks agent writes into Reasonix's own session
	// stores (they race the app's saves and surface as conflict-copy loops);
	// explicit allow_write entries stay a sanctioned escape hatch.
	allowWriteRoots := cfg.AllowWriteRoots()
	if opts.WorkspaceOnly {
		allowWriteRoots = nil
	}
	sessionGuard := builtin.NewSessionDataGuard(config.MemoryUserDir(), allowWriteRoots)
	writeRootSet := sandbox.NewWritableRootSet(writeRoots)
	// Full access (task 257): the lab switch is resolved into the boot
	// snapshot — coverage checks pass any declared directory and bash runs
	// unwrapped. The session-data guard and ProtectedWriteRoots stay in place:
	// they defend Reasonix's own stores, not third-party authorization.
	writeRootSet.SetUnbounded(cfg.Agent.ExperimentalFullAccess)
	// An explicit CLI --sandbox-bash override outranks the lab switch: the
	// escape hatch stays an escape hatch in both directions.
	if cfg.Agent.ExperimentalFullAccess && opts.SandboxBashOverride == "" && bashSpec.Mode == "enforce" {
		bashSpec.Mode = "off"
	}
	bashSpec.ProtectedWriteRoots = sandbox.ProtectedWriteRoots(config.MemoryUserDir())
	if bashSpec.Mode == "enforce" && !sandbox.Available() {
		fmt.Fprintln(stderr, "warning: "+sandbox.UnavailableMessage())
	}
	if autoShellPrefer(cfg.Tools.Shell.Prefer) && shell.Kind == sandbox.ShellPowerShell {
		fmt.Fprintln(stderr, "warning: bash not found on PATH; the shell tool will run commands under Windows PowerShell. Install Git for Windows or WSL to use bash, or set [tools.shell] prefer=\"powershell\" to silence this.")
	}
	searchSpec := builtin.ResolveSearch(cfg.Tools.Search.Engine, cfg.Tools.Search.RgPath, stderr)
	bashTimeout := time.Duration(cfg.BashTimeoutSeconds()) * time.Second
	enabledBuiltins := cfg.Tools.Enabled
	readPathResolver := builtin.NewPathResolver()
	// Session-private temporary directory manager for Bash/grep. Rebuild
	// reuses the previous Controller's Manager; a fresh build creates one
	// here so tools and the Controller share the same instance from boot.
	sessionTemp := opts.SessionTemp
	if sessionTemp == nil {
		sessionTemp = sessiontemp.New()
	}
	// Register the full built-in inventory for use_capability dispatch. The
	// provider-visible surface is narrowed later via SetProviderVisibleTools.
	// Task 413: everything between the prompt mark and the mcp mark bills to
	// the mcp stage's wall clock, but builtin registration is invisible in
	// the per-spec lines — time it so a 21s stage decomposes.
	builtinsStart := time.Now()
	// tl1746 撤开关常开（用户 20261129 拍板，1870）：tasklist 读工具无条件
	// 注册——关闭态分支连同条件量一并拆除（双通道定稿：rx=工具或技能脚本）。
	reg.Add(builtin.TasklistTool{})
	addBuiltins(reg, enabledBuiltins, writeRoots, writeRootSet, bashSpec, bashTimeout, searchSpec, stderr, root, proxySpec, forbidReadRoots, readPathResolver, sessionGuard, managedConfig, opts.FileOverlay, opts.TerminalRunner, sessionTemp, fileWriteReceipt, cfg.ToolOptimizationsEnabled(), cfg.MultiEditSkipFailedEnabled())
	// Task 233 batch 2: controlled UI driving, gated by iron-rule-2 config —
	// with the switch off the tool does not exist in the registry at all.
	if cfg.Agent.ExperimentalUIDriver {
		reg.Add(builtin.NewUIInteractTool(builtin.UIInteractConfig{WorkDir: root}))
	}
	// tl1378 增量1: the curate_context fine-grained tier, same gating shape —
	// off (the default) keeps the model-visible tool surface byte-identical to
	// the pre-tl1378 baseline.
	if cfg.Agent.ExperimentalCurateContext {
		reg.Add(builtin.CurateContextTool{})
	}
	// tl1419 (迭代三): model-driven ranges folds, same gating shape — off (the
	// default) keeps compress_ranges out of the registry entirely, so the
	// model-visible surface stays byte-identical to the pre-tl1419 baseline.
	// Tool add/remove needs a restart; at run time the fold still requires the
	// ranges lane switch (live read inside RangesFoldCompact) and the flood
	// gate, so a mid-session switch-off can never install a fold.
	if cfg.Agent.ExperimentalModelRangesCompact {
		reg.Add(builtin.CompressRangesTool{})
	}
	// tl1691: the recall readback tool, same gating shape — off (the default)
	// keeps the model-visible tool surface byte-identical to the pre-tl1691
	// baseline. Tool add/remove needs a restart; the budget ledger is
	// per-compaction-generation and lives in the context sidecar.
	if cfg.Agent.ExperimentalRecallTool {
		reg.Add(builtin.RecallTool{})
	}
	// tl2473: generate_image, same gating shape — off (the default) keeps the
	// tool surface byte-identical (iron rule 2); registration is a boot
	// snapshot (restart applies), the key re-resolves per call, and the
	// generated- attachment saver is injected here (builtin may not import
	// control — repolint layering).
	if cfg.Desktop.ExperimentalImageGen {
		reg.Add(builtin.NewGenerateImageTool(builtin.GenerateImageConfig{
			WorkDir:    root,
			Providers:  cfg.Providers,
			ResolveKey: config.RefreshProviderCredential,
			Proxy:      proxySpec,
			SaveImage: func(declaredMime string, raw []byte) (string, error) {
				return control.SaveGeneratedImageBytesInRoot(root, declaredMime, raw)
			},
		}))
	}
	// tl2528: generate_speech, the TTS twin of the block above — same gating
	// shape (off = not registered, iron rule 2), same boot-snapshot semantics,
	// and the generated- audio saver injected here (builtin may not import
	// control — repolint layering).
	if cfg.Desktop.ExperimentalTTS {
		reg.Add(builtin.NewGenerateSpeechTool(builtin.GenerateSpeechConfig{
			WorkDir:    root,
			Providers:  cfg.Providers,
			ResolveKey: config.RefreshProviderCredential,
			Proxy:      proxySpec,
			SaveAudio: func(declaredMime string, raw []byte) (string, error) {
				return control.SaveGeneratedAudioBytesInRoot(root, declaredMime, raw)
			},
		}))
	}
	addWebSearch(reg, cfg, entry, proxySpec, sink)
	builtinsMs := time.Since(builtinsStart).Milliseconds()
	// Task 413: the mcp pre-enumeration segment (host pick, enabled-plugin
	// disk read, tier partition) — the segment the 15:41:52 window's
	// unaccounted 21.3s lives in (spec detail was only 5ms).
	prepStart := time.Now()
	// Use the caller-supplied shared host when set, so controllers for the same
	// workspace root reuse running MCP processes (e.g. one CodeGraph daemon
	// instead of one per tab). Otherwise construct a private host per controller.
	pluginHost := opts.SharedHost
	if opts.SharedHost != nil && os.Getenv("REASONIX_MCP_NO_REUSE") != "" {
		// Task 334 (iron law 1): escape hatch — ignore the shared host so this
		// build gets a private host and handshakes every enabled server from
		// scratch, matching pre-reuse builds for A/B comparison.
		slog.Warn("boot: MCP shared-host reuse disabled by REASONIX_MCP_NO_REUSE")
		pluginHost = nil
	}
	if pluginHost == nil {
		pluginHost = plugin.NewHostWithProfile(opts.MCPHostProfile)
	}

	// Enabled MCP servers enter the tool catalog at boot. Cached schemas
	// register placeholders without starting processes; cache-miss servers get
	// a single background catalog discovery. First real tool call uses
	// EnsureConnected so parent/child/tab runtimes share one process.
	pluginSpecOptions := PluginSpecOptions{
		DefaultStartupTimeout: time.Duration(cfg.MCPStartupTimeoutSeconds()) * time.Second,
		DefaultCallTimeout:    time.Duration(cfg.MCPCallTimeoutSeconds()) * time.Second,
		LaunchManager:         mcplaunch.ForWorkspace(config.ReasonixHomeDir(), root),
		ConfigSource:          "workspace_config",
		StateHome:             config.ReasonixHomeDir(),
		WriterRoots:           writeRoots,
		ForbidReadRoots:       forbidReadRoots,
		Network:               networkEnabled,
		PackageOwners:         pluginPackageOwners(cfg),
		OAuthHTTPClient:       balanceClient,
		// Overseas http MCP servers (e.g. mcp.exa.ai) must share the user's
		// proxy; a direct dial without one hangs at TCP level (task 168).
		NetworkProxy: proxySpec,
	}
	autoStartEntries := cfg.EnabledPlugins(root, config.DefaultMCPActivationStore())
	enabledMCPNames := make(map[string]bool, len(autoStartEntries))
	for _, enabled := range autoStartEntries {
		if name := strings.TrimSpace(enabled.Name); name != "" {
			enabledMCPNames[name] = true
		}
	}
	// Legacy eager/background tiers are still parsed for config compatibility
	// but no longer change process start timing. Keep the partition only so
	// demotion notices remain meaningful for chronically slow eager configs.
	eagerEntries, bgEntries := partitionByTier(autoStartEntries)
	extraSpecs := applyDefaultMCPStartupTimeout(
		applyDefaultMCPCallTimeout(
			applyKnownPluginOverrides(opts.ExtraPlugins, root),
			pluginSpecOptions.DefaultCallTimeout,
		),
		pluginSpecOptions.DefaultStartupTimeout,
	)
	for i := range extraSpecs {
		if strings.TrimSpace(extraSpecs[i].WorkspaceRoot) == "" {
			extraSpecs[i].WorkspaceRoot = root
		}
		if extraSpecs[i].LaunchManager == nil {
			extraSpecs[i].LaunchManager = pluginSpecOptions.LaunchManager
		}
		if strings.TrimSpace(extraSpecs[i].ConfigSource) == "" {
			extraSpecs[i].ConfigSource = "host_session"
		}
		if !extraSpecs[i].RequireLaunchApproval {
			// Session-scoped MCP specs arrive through an explicit host/user action
			// (for example ACP session/new), so they follow installed-server
			// authorization without another per-tool or per-session prompt.
			extraSpecs[i].Authorized = true
		}
		applyMCPIsolation(&extraSpecs[i], root, pluginSpecOptions)
	}
	// Auto-demote: any eager plugin that has been chronically slow (recent
	// samples repeatedly hit the blocking startup budget) drops to background
	// for this session. The user keeps eager intent, just doesn't pay for it
	// on a server that's been misbehaving. A notice surfaces the demotion.
	var demoteMessages []string
	budget := plugin.DefaultStartupBudget()
	kept := eagerEntries[:0]
	for _, e := range eagerEntries {
		rec := plugin.Recommend(e.Name, budget, 0)
		if rec.Demote {
			demoteMessages = append(demoteMessages, rec.Reason)
			bgEntries = append(bgEntries, e)
			continue
		}
		kept = append(kept, e)
	}
	eagerEntries = kept

	eagerSpecs := PluginSpecsForRootWithOptions(eagerEntries, root, pluginSpecOptions)
	bgSpecs := PluginSpecsForRootWithOptions(bgEntries, root, pluginSpecOptions)

	eagerSpecs = append(eagerSpecs, extraSpecs...)

	// Apply caller-supplied stderr override to every spec across tiers.
	if opts.Stderr != nil {
		for i := range eagerSpecs {
			eagerSpecs[i].Stderr = opts.Stderr
		}
		for i := range bgSpecs {
			bgSpecs[i].Stderr = opts.Stderr
		}
	}

	// Host-session ExtraPlugins (for example ACP session servers) are explicit
	// for this controller and still take a short readiness probe so recovery and
	// session-scoped servers are deterministic. User/project config MCP stays
	// catalog-first and process-idle until first real tool call.
	// Task 413: close the pre-enumeration segment (host pick, enabled-plugin
	// disk read, tier partition, spec option application).
	mcpPrepMs := time.Since(prepStart).Milliseconds()
	specsStart := time.Now()
	// Task 334: count what this stage actually did — connect_fresh is the
	// handshake count (config-unchanged rebuilds must show 0 here), cache_hits
	// is the HasClient reuse path, kick_fresh counts lazily started processes.
	var connectFresh, cacheHits, kickFresh int
	// Task 413: the extraSpecs loop had ZERO instrumentation — a failing or
	// slow EnsureConnectedWithLifecycle (5s timeout each) could silently
	// accumulate tens of seconds inside the mcp stage while connect_fresh
	// stays 0 (failures are not connects). Time each spec and surface every
	// non-cache path so the 21s class decomposes into named specs.
	var extraConnectMs, extraFailMs int64
	if len(extraSpecs) > 0 {
		for _, s := range extraSpecs {
			extraStart := time.Now()
			if pluginHost.HasClient(s.Name) {
				if tools, err := pluginHost.ToolsFor(ctx, s.Name); err == nil {
					cacheHits++
					for _, t := range tools {
						reg.Add(t)
					}
					continue
				}
			}
			addCtx, addCancel := context.WithTimeout(ctx, 5*time.Second)
			tools, err := pluginHost.EnsureConnectedWithLifecycle(ctx, addCtx, s, 0)
			addCancel()
			spent := time.Since(extraStart).Milliseconds()
			if err != nil {
				extraFailMs += spent
				if plugin.IsServerAlreadyConnected(err) {
					if tools, err2 := pluginHost.ToolsFor(ctx, s.Name); err2 == nil {
						cacheHits++
						for _, t := range tools {
							reg.Add(t)
						}
						continue
					}
				}
				// Leave a catalog entry for diagnostics; failures surface in /mcp.
				cs, _ := plugin.LoadCachedSchemaForSpec(s)
				for _, t := range plugin.LazyToolset(s, cs, pluginHost, reg, ctx, false) {
					reg.Add(t)
				}
				sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn,
					Text: "An MCP server failed to start.", Detail: fmt.Sprintf("mcp %s: %v", s.Name, err)})
				continue
			}
			connectFresh++
			extraConnectMs += spent
			for _, t := range tools {
				reg.Add(t)
			}
		}
	}

	// Configured enabled MCP: cache-hit placeholders without starting processes;
	// cache-miss servers get one background catalog discovery.
	registerEnabledMCP := func(specs []plugin.Spec) {
		for _, s := range specs {
			// Task 363B: per-spec timing so a slow mcp stage decomposes into
			// named specs from desktop.log. Observation only; the loop body is
			// unchanged apart from clock reads and the two slog lines.
			specStart := time.Now()
			if pluginHost.HasClient(s.Name) {
				claimStart := time.Now()
				tools, err := pluginHost.ToolsFor(ctx, s.Name)
				claimMs := time.Since(claimStart).Milliseconds()
				if err == nil {
					cacheHits++
					for _, t := range tools {
						reg.Add(t)
					}
					slog.Info("boot: mcp spec", "name", s.Name, "path", "host_tools",
						"claim_ms", claimMs, "spec_ms", time.Since(specStart).Milliseconds())
					continue
				}
			}
			csStart := time.Now()
			cs, _ := plugin.LoadCachedSchemaForSpec(s)
			// Only kick a process for catalog discovery when no usable schema is
			// cached. Cache-hit sessions stay process-idle until first tool call.
			kick := cs == nil || len(cs.Tools) == 0
			if kick {
				kickFresh++
			}
			toolsetStart := time.Now()
			for _, t := range plugin.LazyToolset(s, cs, pluginHost, reg, ctx, kick) {
				reg.Add(t)
			}
			slog.Info("boot: mcp spec", "name", s.Name, "path", "lazy",
				"kick", kick, "schema_ms", time.Since(csStart).Milliseconds(),
				"toolset_ms", time.Since(toolsetStart).Milliseconds(),
				"spec_ms", time.Since(specStart).Milliseconds())
		}
	}
	// eagerSpecs already includes extraSpecs; avoid double
	// registration of host-session servers that connected above.
	configSpecs := append(append([]plugin.Spec{}, eagerSpecs...), bgSpecs...)
	if len(extraSpecs) > 0 {
		extraNames := map[string]bool{}
		for _, s := range extraSpecs {
			extraNames[s.Name] = true
		}
		filtered := configSpecs[:0]
		for _, s := range configSpecs {
			if extraNames[s.Name] {
				continue
			}
			filtered = append(filtered, s)
		}
		configSpecs = filtered
	}
	registerEnabledMCP(configSpecs)
	mcpSpecsMs := time.Since(specsStart).Milliseconds()
	bootTime.mark("mcp")
	// Task 363 ⑦: the agent:tools stage is the current wall-clock leader in
	// field desktop.log (1.1-1.9s floor on fast cold boots, 15.9s worst
	// sample) and the stage-timings line cannot say which face is slow. The
	// sub-timers below decompose the segment into named faces, summarized by
	// the "boot: agent:tools stage" line at the mark — same pattern as the
	// "boot: mcp stage" line above. Observation only.
	agentToolsStart := time.Now()
	// Task 334: the reuse proof the bench reads — a rebuild with an unchanged
	// MCP config and a shared host must log connect_fresh=0; any connect here
	// names a reuse miss (host/key/spec) instead of inferring it later.
	// Task 413: extra_connect_ms/extra_fail_ms decompose the previously
	// un-instrumented extraSpecs loop (a 5s-timeout connect attempt per spec
	// can hide there while connect_fresh stays 0); stage_ms is the wall clock
	// the summary line can be diffed against the per-spec lines.
	// Task 413 step 2: the 15:41:52 window localized the 21.3s to BEFORE spec
	// enumeration (spec detail was 5ms) — builtins_ms (builtin registration
	// also bills to this stage's wall clock) and prep_ms (host pick +
	// enabled-plugin disk read + tier partition) now close that gap.
	slog.Info("boot: mcp stage", "shared_host_reused", opts.SharedHost != nil,
		"connect_fresh", connectFresh, "cache_hits", cacheHits, "kick_fresh", kickFresh,
		"specs", len(configSpecs),
		"extra_specs", len(extraSpecs), "extra_connect_ms", extraConnectMs,
		"extra_fail_ms", extraFailMs,
		"builtins_ms", builtinsMs, "prep_ms", mcpPrepMs, "specs_ms", mcpSpecsMs,
		"stage_ms", bootTime.stageMs("mcp"))

	for _, msg := range demoteMessages {
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: msg})
	}

	cleanup := pluginHost.Close
	if opts.SharedHost != nil {
		// The caller owns the shared host's lifecycle; the controller must not
		// close it. A no-op cleanup keeps Controller.Close happy without
		// shutting down MCP processes that other controllers still use.
		cleanup = func() {}
	}

	// addTools registers tools on reg and returns the names that were added.
	addTools := func(reg *tool.Registry, tools []tool.Tool) []string {
		names := make([]string, 0, len(tools))
		for _, t := range tools {
			if t == nil {
				continue
			}
			reg.Add(t)
			names = append(names, t.Name())
		}
		return names
	}

	// LSP tools resolve their servers on PATH and spawn lazily on first query, so
	// registering them is cheap even when no server is installed (a query then
	// returns an install hint). The manager is session-scoped; chain its shutdown
	// into the controller's cleanup so servers stop with the session, not the turn.
	var lspMgr *lsp.Manager
	lspToolsAdded := false
	addLSPTools := func() []string {
		if lspMgr == nil || lspToolsAdded {
			return nil
		}
		lspToolsAdded = true
		return addTools(reg, lsp.Tools(lspMgr))
	}
	if cfg.LSP.Enabled {
		lspMgr = lsp.NewManager(root, LSPSpecs(cfg.LSP))
		addLSPTools()
		prev := cleanup
		cleanup = func() { prev(); lspMgr.Close() }
	}

	maxSteps := max(opts.MaxSteps, 0)
	subagentStore, err := newSubagentStore(sessionDir, opts.SubagentParentLive)
	if err != nil {
		return nil, err
	}
	if subagentStore != nil {
		subagentStore.WithDestroyedChecker(jm.IsDestroying)
	}

	// Permission policy gates every tool call. With no HeadlessApprovalMode
	// (interactive bootstrap), the temporary gate preserves the legacy behavior
	// until chat/desktop installs an interactive gate. A real headless caller
	// such as `reasonix run` always supplies a mode: Ask fails closed, Auto
	// allows ordinary writer fallbacks, and DontAsk denies them (#6927).
	// The selected contract is also applied to sub-agents, so they cannot be a
	// weaker path around the parent gate.
	// Sub-agents always run headless: they have no UI to answer a prompt, so they
	// inherit this same gate.
	policy := permission.New(cfg.Permissions.Mode, cfg.Permissions.Allow, cfg.Permissions.Ask, cfg.Permissions.Deny).
		WithAllowDynamicBashFallback(cfg.Permissions.AllowDynamicBash).
		WithSessionAllow(opts.PermissionAllow)
	headlessGate := control.NewSharedHeadlessGate(policy, opts.HeadlessApprovalMode)

	var resolvedHooks []hook.ResolvedHook
	if opts.ReuseAssembly != nil && shouldReuseDiscovery(opts.PreviousPlan) {
		resolvedHooks = opts.ReuseAssembly.Hooks
	} else {
		resolvedHooks = hook.Load(hook.LoadOptions{ProjectRoot: root})
	}
	hookRuntime := hook.RuntimeOptions{}
	if shell.Kind == sandbox.ShellBash {
		hookRuntime.BashPath = shell.Path
	}
	hookRunner := hook.NewRunner(
		resolvedHooks, root, hook.NewDefaultSpawner(hookRuntime),
		func(msg string) { sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn, Text: msg}) },
	)
	// The `task` tool spawns sub-agents that reuse the parent's provider and
	// tool registry. Wired here after the built-ins / plugins are loaded so
	// sub-agents inherit the full tool set (minus `task` itself, to keep
	// nesting out of the picture). It registers into the same reg the
	// executor uses, so the model surfaces it like any other tool.
	resolveSubagentProvider := func(modelRef, effort string) (provider.Provider, *provider.Pricing, int, error) {
		me := *entry
		selectedRef := modelRefFromEntry(entry)
		if strings.TrimSpace(modelRef) != "" {
			if resolved, ok := cfg.ResolveModel(modelRef); ok {
				me = *resolved
				selectedRef = modelRefFromEntry(resolved)
			} else if effectiveResolver != nil {
				me = *syntheticEntryFromResolver(effectiveResolver, modelRef)
				selectedRef = modelRef
			} else {
				return nil, nil, 0, fmt.Errorf("unknown model %q", modelRef)
			}
		}
		var effortOverride *string
		if strings.TrimSpace(effort) != "" {
			normalized, err := config.NormalizeEffort(&me, effort)
			if err != nil {
				if effectiveResolver == nil {
					return nil, nil, 0, err
				}
				normalized = effort
			}
			me.Effort = normalized
			effortOverride = &normalized
			if me.Kind == "anthropic" && strings.TrimSpace(me.Effort) != "" && strings.TrimSpace(me.Thinking) == "" {
				me.Thinking = "adaptive"
			}
		}
		p, err := resolveProvider(effectiveResolver, cfg, proxySpec, provider.Selection{Ref: selectedRef, Effort: effortOverride})
		if err != nil {
			return nil, nil, 0, err
		}
		return p, me.Price, me.ContextWindow, nil
	}
	subagentIdentity := func(modelRef, effort string) (string, string) {
		return subagentEffectiveIdentity(cfg, opts.ProviderResolver, modelName, entry, modelRef, effort)
	}
	taskModel := firstNonEmpty(cfg.Agent.SubagentModels["task"], cfg.Agent.SubagentModel)
	// upstream #10503: agent.subagent_effort is a cross-model default. Decide
	// once, from the execution model's reasoning capability, whether the
	// persisted global value applies — Build feeds the answer to the task tool,
	// the skill runners and the profile display so what preflight-equivalent
	// validation would allow is exactly what the runtime sends. An unsupported
	// inherited value is dropped for this build only (a warning notice names
	// it); the persisted setting is untouched and applies again on a model
	// that supports it.
	subagentEffort := subagentEffortDefault(cfg, entry, sink)
	taskEffort := firstNonEmpty(cfg.Agent.SubagentEfforts["task"], subagentEffort)
	maxSubagentDepth := agent.NormalizeMaxSubagentDepth(cfg.Agent.MaxSubagentDepth)
	maxSubagentConcurrency, maxParallelWriters := agent.NormalizeConcurrencyLimits(
		cfg.Agent.MaxSubagentConcurrency, cfg.Agent.MaxParallelWriters,
	)
	subagentScheduler := agent.NewSubagentScheduler(maxSubagentConcurrency, maxParallelWriters)
	// Task 315: optimistic_write (#9213 / task 280) also lifts the parent-claim
	// dispatch gate — with the parallel-write safety check disabled, a parent
	// write must not fail-fast any subagent. Boot snapshot, same lifecycle as
	// the tool-layer optimisticWrite flag (config change applies on restart).
	subagentScheduler.SetOptimistic(cfg.Sandbox.OptimisticWrite)
	// Task 115 dispatch wiring: .reasonix/agent/*.md definitions become
	// additional task profile= candidates. Skills win on a name collision so a
	// workspace md file cannot shadow an installed runAs=subagent playbook.
	customAgents, customAgentsErr := agent.LoadCustomAgents(filepath.Join(root, ".reasonix", "agent"))
	if customAgentsErr != nil {
		slog.Warn("boot: custom agents", "err", customAgentsErr)
	}
	profileLookup := agent.CustomAgentProfileLookup(func(name string) (agent.ProfileDefinition, bool) {
		sk, ok := skillStore.Read(name)
		if !ok || sk.RunAs != skill.RunSubagent {
			return agent.ProfileDefinition{}, false
		}
		return agent.ProfileFromSkill(skillStore.Prepare(sk)), true
	}, customAgents)
	profileConfigModel := func(profile string) string {
		for _, key := range SubagentModelKeys(profile) {
			if m := strings.TrimSpace(cfg.Agent.SubagentModels[key]); m != "" {
				return m
			}
		}
		return ""
	}
	profileConfigEffort := func(profile string) string {
		for _, key := range SubagentModelKeys(profile) {
			if e := strings.TrimSpace(cfg.Agent.SubagentEfforts[key]); e != "" {
				return e
			}
		}
		return ""
	}
	bashSandboxEnforced := bashSpec.Enforce
	taskToolAdded := false
	readOnlyTaskToolAdded := false
	agentToolAdded := false
	var taskTool *agent.TaskTool
	var readOnlyTaskTool *agent.ReadOnlyTaskTool
	// 任务616: the running-subagent message channel. The hub points at the
	// same subagents dir the transcript store persists into (mailbox dirs are
	// siblings of <ref>.jsonl / <ref>.meta.json). nil — the switch resolved
	// off, or a headless build without a session dir — keeps send_message
	// unregistered, publishes no steer handles, and drains no mailboxes.
	var subagentMailboxHub *subagentmailbox.Hub
	if cfg.SubagentMessagingEnabled() && strings.TrimSpace(sessionDir) != "" {
		subagentMailboxHub = &subagentmailbox.Hub{Dir: filepath.Join(sessionDir, "subagents")}
	}
	// capRuntime is assigned after MCP specs load; closures capture the variable
	// so task tools created later still receive the session-shared substrate.
	var capRuntime *agent.MCPCapabilityRuntime
	visionProviderResolver := func(ref string) (provider.Provider, error) {
		ve, ok := resolveOptionalEntry(effectiveResolver, cfg, strings.TrimSpace(ref))
		if !ok || ve == nil || strings.TrimSpace(ve.Model) == "" {
			return nil, fmt.Errorf("unknown vision model %q", ref)
		}
		return resolveProvider(effectiveResolver, cfg, proxySpec, provider.Selection{Ref: modelRefFromEntry(ve)})
	}
	visionModelSelector := func(currentRef, _ string) (string, bool) {
		current, ok := resolveOptionalEntry(effectiveResolver, cfg, strings.TrimSpace(currentRef))
		if !ok || current == nil {
			return "", false
		}
		for i := range cfg.Providers {
			p := &cfg.Providers[i]
			if p.Name != current.Name || !p.Configured() {
				continue
			}
			models := p.ModelList()
			ordered := make([]string, 0, len(models))
			if d := p.DefaultModel(); d != "" {
				ordered = append(ordered, d)
			}
			for _, model := range models {
				if model != "" && model != p.DefaultModel() {
					ordered = append(ordered, model)
				}
			}
			for _, model := range ordered {
				candidate, found := cfg.ResolveModel(p.Name + "/" + model)
				if found && candidate.Configured() && modelCapabilities.Resolve(candidate).State == config.CapabilitySupported {
					return candidate.Name + "/" + candidate.Model, true
				}
			}
		}
		return "", false
	}

	imageConfig := &imageinput.Config{Model: cfg.Agent.VisionModel, Resolve: visionProviderResolver, Select: visionModelSelector}
	newTaskTool := func() *agent.TaskTool {
		return agent.NewTaskToolWithOptions(agent.TaskToolOptions{
			ImageInput:           imageConfig,
			Provider:             execProv,
			Pricing:              entry.Price,
			QuoteContext:         quoteCtx,
			ParentRegistry:       reg,
			MaxSteps:             maxSteps,
			ReviewMaxSteps:       cfg.Agent.ReviewMaxSteps,
			SubagentDefaultSteps: cfg.Agent.SubagentDefaultSteps,
			ContextWindow:        entry.ContextWindow,
			RecentKeep:           cfg.Agent.RecentKeep,
			CompactRatio:         cfg.Agent.CompactRatio,
			Temperature:          cfg.Agent.Temperature,
			ArchiveDir:           config.ArchiveDir(),
			SysPrompt:            "",
			Gate:                 headlessGate,
			KeepPolicy:           keepPolicy,
			SubagentModel:        taskModel,
			SubagentEffort:       taskEffort,
			ResolveProvider:      resolveSubagentProvider,
			// Task 265 audit-3 M2: children inherit the three fork-only
			// behaviours with the same resolved (nil-means-on) values as the
			// parent agent assembled above.
			CompactionParallel: cfg.CompactionParallelEnabled(),
			ContextBudget:      cfg.ContextBudgetEnabled(),
			ResearchBudget:     cfg.ResearchBudgetEnabled(),
		}).
			WithTranscripts(subagentStore, root, modelName, entry.Effort).
			WithTranscriptIdentityResolver(subagentIdentity).
			WithMaxSubagentDepth(maxSubagentDepth).
			WithAblation(opts.Ablation).
			WithWorkspaceLease(workspaceLease).
			WithScheduler(subagentScheduler).
			WithProfileLookup(profileLookup).
			WithProfileConfigResolvers(profileConfigModel, profileConfigEffort).
			WithBashSandboxEnforced(bashSandboxEnforced).
			WithParallelWriterReadOnlyBash(cfg.Sandbox.ExperimentalParallelWriterReadOnlyBash).
			WithCapabilityRuntime(capRuntime).
			WithSubagentMailbox(subagentMailboxHub).
			WithWriteRoots(writeRootSet)
	}
	addTaskTool := func() string {
		if opts.Ablation.Off(ablation.Subagent) {
			return "task tool is disabled for this run."
		}
		if taskToolAdded {
			return "task tool is already enabled."
		}
		taskToolAdded = true
		if taskTool == nil {
			taskTool = newTaskTool().WithDefaultBackground(cfg.AgentSubagentBackgroundDefault()).WithForegroundAutoBackgroundRounds(cfg.AgentSubagentForegroundMaxRounds()) // tl2625
		}
		// The registry exports schemas in stable name order. Keep this surface
		// static: profile names and result refs never enter provider-visible
		// schemas, and the result reader does not change between turns.
		reg.Add(taskTool)
		// 任务419: run journal 注入（fleet/parallel_tasks 组运行记录）——空
		// sessionDir 时路径为空串，工具侧关闭记录，行为与 419 前逐字节一致。
		runJournalPath := agent.RunJournalDBPath(sessionDir)
		reg.Add(agent.NewParallelTasksTool(taskTool, reg).WithRunJournalPath(runJournalPath))
		reg.Add(agent.NewFleetTool(taskTool).WithRunJournalPath(runJournalPath))
		reg.Add(agent.NewSubagentResultTool(taskTool))
		// 任务616: the parent-only messaging tool rides the same ablation and
		// switch gates as the task tool itself (a run without delegation has
		// nobody to message). Sub-agents never inherit it.
		if subagentMailboxHub != nil {
			reg.Add(agent.NewSendMessageTool(subagentMailboxHub).WithTaskTool(taskTool))
		}
		return "enabled task."
	}
	addReadOnlyTaskTool := func() string {
		if opts.Ablation.Off(ablation.Subagent) {
			return "read_only_task tool is disabled for this run."
		}
		if readOnlyTaskToolAdded {
			return "read_only_task tool is already enabled."
		}
		readOnlyTaskToolAdded = true
		if taskTool == nil {
			taskTool = newTaskTool().WithDefaultBackground(cfg.AgentSubagentBackgroundDefault()).WithForegroundAutoBackgroundRounds(cfg.AgentSubagentForegroundMaxRounds()) // tl2625
		}
		readOnlyTaskTool = agent.NewReadOnlyTaskTool(taskTool).WithBackgroundExecution(cfg.Agent.ReadOnlyTaskBackground)
		reg.Add(readOnlyTaskTool)
		return "enabled read_only_task."
	}
	// tl2623: agent 类型目录与一等入口注册——目录实现见 agent_directory.go
	//（boot 期快照名单 + 查询时活解析，不进 provider schema）。
	agentTypesSource := agentTypeEntries(skillStore, customAgents)
	addAgentTool := func() string {
		if opts.Ablation.Off(ablation.Subagent) {
			return "agent tool is disabled for this run."
		}
		if agentToolAdded {
			return "agent tool is already enabled."
		}
		agentToolAdded = true
		if taskTool == nil {
			taskTool = newTaskTool()
		}
		if readOnlyTaskTool == nil {
			readOnlyTaskTool = agent.NewReadOnlyTaskTool(taskTool).WithBackgroundExecution(cfg.Agent.ReadOnlyTaskBackground)
		}
		// Provider-visible first-class entry (tl2623): the routing shell rides
		// the SAME task/read_only_task instances — one visible face, the hidden
		// pair keeps its exact behavior (compat surface unchanged).
		reg.Add(agent.NewAgentTool(taskTool, readOnlyTaskTool).WithAgentTypes(agentTypesSource))
		return "enabled agent."
	}
	addTaskTool()
	addReadOnlyTaskTool()
	addAgentTool()

	// Product documentation, session, and memory tools are always present on the
	// unified host registry for every role setting. Provider-visible surface stays
	// lean via use_capability; these tools are dispatchable without schema growth.
	docsToolAdded := false
	addDocsTool := func() string {
		if docsToolAdded {
			return "docs is already enabled."
		}
		docsToolAdded = true
		reg.Add(productdocs.NewTool())
		return "enabled docs."
	}
	sessionToolsAdded := false
	addSessionTools := func() string {
		if sessionToolsAdded {
			return "sessions are already enabled."
		}
		sessionToolsAdded = true
		// history and memory are the BM25-backed surfaces; the ablation arm drops
		// only those two and leaves the direct-access tools alone, so a lost solve
		// is attributable to retrieval and not to a missing session reader.
		if opts.Ablation.Off(ablation.Retrieval) {
			reg.Add(sessiontool.NewListSessionsTool(sessionDir))
			reg.Add(sessiontool.NewReadSessionTool(sessionDir))
			return "enabled list_sessions, read_session."
		}
		reg.Add(history.NewIndexedTool(history.Options{SessionDir: sessionDir, GlobalSessionDir: config.SessionDir(), ArchiveDir: config.ArchiveDir()}))
		reg.Add(sessiontool.NewListSessionsTool(sessionDir))
		reg.Add(sessiontool.NewReadSessionTool(sessionDir))
		return "enabled history, list_sessions, read_session."
	}
	memoryToolsAdded := false
	addMemoryTools := func() string {
		if memoryToolsAdded {
			return "memory tools are already enabled."
		}
		memoryToolsAdded = true
		if opts.Ablation.Off(ablation.Retrieval) {
			reg.Add(memory.NewRememberTool(mem.Store))
			reg.Add(memory.NewForgetTool(mem.Store))
			return "enabled remember, forget."
		}
		reg.Add(memory.NewRecallTool(mem.Store))
		reg.Add(memory.NewRememberTool(mem.Store))
		reg.Add(memory.NewForgetTool(mem.Store))
		return "enabled memory, remember, forget."
	}
	addDocsTool()
	addSessionTools()
	addMemoryTools()
	agentToolsPrepMs := time.Since(agentToolsStart).Milliseconds()

	// 任务 801（决策模式固化链 Phase 2）：实验室开关默认关；关闭时工具不注册，
	// 心跳对话里调用会得到「不可用」说明而不是半失败。文件位置可指定（修订七，
	// 空=默认 global-workspace/docs/decision-patterns.md）；阈值默认 5；数据源
	// 经窄接口适配 memory.Store（builtin 不能 import memory，会与 tool 成环）。
	if cfg.Agent.ExperimentalDecisionPatterns {
		solidifyPath := strings.TrimSpace(cfg.Agent.DecisionPatternFilePath)
		if solidifyPath == "" {
			solidifyPath = config.DefaultDecisionPatternFilePath()
		}
		reg.Add(builtin.NewDecisionSolidifyTool(decisionSolidifySource{store: mem.Store}, solidifyPath, cfg.Agent.DecisionPatternThreshold, cfg.Agent.DecisionPatternAutoApprove))
	}

	// The `ask` tool puts structured multiple-choice questions to the user. It
	// reaches them through the Asker on the call context, which interactive
	// frontends wire to the controller (EnableInteractiveApproval); a headless run
	// has none, so ask resolves to "decide for yourself".
	// 任务 1084：注入 ask 轮次上限配置（ExperimentalAskRoundLimit + AskRoundLimit）。
	registerInteractiveAgentToolsWithConfig(reg, cfg)

	// Skill tools: read_only_skill is a narrow explicitly read-only entry point; the
	// full skills source adds run_skill / install_skill plus the dedicated
	// subagent wrappers (explore / research / review / security_review). Read-only
	// subagent skills run ephemerally with the same registry boundary as
	// read_only_task, so they cannot write, install, mutate memory, resume/fork
	// transcripts, or delegate further.
	//
	subagentSkillOptions := newSubagentSkillOptionsFactory(cfg.Agent, quoteCtx, headlessGate, keepPolicy, maxSubagentDepth, opts.Ablation, workspaceLease, writeRootSet)
	readOnlySkillRunner := func(sctx context.Context, sk skill.Skill, task string, runOpts skill.SubagentRunOptions) (string, error) {
		if strings.TrimSpace(runOpts.ContinueFrom) != "" || strings.TrimSpace(runOpts.ForkFrom) != "" {
			return "", fmt.Errorf("read_only_skill does not support continue_from/fork_from")
		}
		releaseSlot, err := subagentScheduler.Acquire(sctx, agent.AcquireRequest{
			Writer: false,
			Nested: agent.SubagentDepth(sctx) > 0,
			Label:  sk.Name,
		})
		if err != nil {
			return "", err
		}
		defer releaseSlot()
		sk = skill.WithCodeGraphTools(sk, skill.CodeGraphReadTools(reg))
		prov, price, ctxWin := execProv, entry.Price, entry.ContextWindow
		modelRef := subagentModelRef(cfg, sk)
		effortRef := subagentEffortRef(cfg, sk, subagentEffort)
		if modelRef != "" || effortRef != "" {
			p, pr, cw, err := resolveSubagentProvider(modelRef, effortRef)
			if err != nil {
				return "", fmt.Errorf("read-only subagent skill %q profile: %w", sk.Name, err)
			}
			prov, price, ctxWin = p, pr, cw
		}
		childDepth := agent.SubagentDepth(sctx) + 1
		if childDepth > maxSubagentDepth {
			return "", fmt.Errorf("subagent delegation depth limit reached (max_subagent_depth=%d)", maxSubagentDepth)
		}
		subReg := agent.ReadOnlySubagentToolRegistryForDepthWithRuntime(reg, sk.AllowedTools, childDepth, maxSubagentDepth, capRuntime)
		if subReg.Len() == 0 {
			return "", fmt.Errorf("read_only_skill: skill %q has no read-only tools available", sk.Name)
		}
		switch sk.Name {
		case "review", "security-review", "security_review":
			agent.AttachReviewReportTool(subReg)
		}
		steps := maxSteps
		if steps > 0 {
			if steps /= 2; steps < 5 {
				steps = 5
			}
		}
		// Custom and named built-in profiles fully control their system prompt
		// (no implicit concise/DefaultReadOnlyTaskSystemPrompt overlay).
		sysPrompt := strings.TrimSpace(sk.Body)
		if sysPrompt == "" {
			sysPrompt = agent.DefaultReadOnlyTaskSystemPrompt
		}
		task, runOptions := reviewSubagentSkillOptions(sctx, sk.Name, task, steps, price, ctxWin, childDepth, cfg.Agent.ReviewMaxSteps, subagentSkillOptions)
		usageModelRef, _ := subagentIdentity(modelRef, effortRef)
		runOptions.ModelRef = usageModelRef
		// Review gates consume typed, host-verifiable reports so a review
		// cannot end in unverifiable prose. Review skills run only for
		// mid/high-risk work under the standard policy.
		runOptions.RequireReviewReportKind = agent.ReviewReportKindForSkill(sk.Name)
		// Provider serializers decide whether these images are wire-visible from
		// the child model's own vision capability. Text-only children retain the
		// attachment metadata locally but never receive image parts on the wire.
		childCtx := agent.WithUserImages(sctx, agent.SubagentImageCandidates(sctx))
		return runReadOnlySkillSession(childCtx, prov, subReg, task, runOptions, agent.NestedSink(sctx, event.Discard), sysPrompt, agent.RunReadOnlySubAgentWithSession)
	}
	// Writer-capable subagent skills reuse the sub-agent machinery via this
	// runner: an isolated loop with the skill body as system prompt, a tool set
	// scoped to the skill's allowed-tools (minus recursive meta-tools), optional
	// per-skill model, and resumable transcripts when the parent session supports
	// them. Its tool activity nests under the invoking call, like `task`.
	skillRunner := func(sctx context.Context, sk skill.Skill, task string, runOpts skill.SubagentRunOptions) (string, error) {
		// Writer skills without write_paths claim the whole workspace so they
		// cannot race fleet/task writers that declared disjoint paths.
		acq := agent.AcquireRequest{
			Writer: !sk.ReadOnly,
			Nested: agent.SubagentDepth(sctx) > 0,
			Label:  sk.Name,
		}
		if !sk.ReadOnly {
			whole, werr := agent.WholeWorkspaceWriteClaim(root)
			if werr != nil {
				return "", fmt.Errorf("subagent skill %q write claim: %w", sk.Name, werr)
			}
			acq.WritePaths = whole
		}
		releaseSlot, err := subagentScheduler.Acquire(sctx, acq)
		if err != nil {
			return "", err
		}
		defer releaseSlot()
		sk = skill.WithCodeGraphTools(sk, skill.CodeGraphReadTools(reg))
		prov, price, ctxWin := execProv, entry.Price, entry.ContextWindow
		modelRef := subagentModelRef(cfg, sk)
		effortRef := subagentEffortRef(cfg, sk, subagentEffort)
		if modelRef != "" || effortRef != "" {
			p, pr, cw, err := resolveSubagentProvider(modelRef, effortRef)
			if err != nil {
				return "", fmt.Errorf("subagent skill %q profile: %w", sk.Name, err)
			}
			prov, price, ctxWin = p, pr, cw
		}
		childDepth := agent.SubagentDepth(sctx) + 1
		if childDepth > maxSubagentDepth {
			return "", fmt.Errorf("subagent delegation depth limit reached (max_subagent_depth=%d)", maxSubagentDepth)
		}
		// A read-only skill (builtin review/security-review, or frontmatter
		// `read-only: true`) gets its promise enforced at the tool boundary:
		// writer tools are stripped and bash runs under the read-only
		// command policy. Transcripts recorded against the writer-capable
		// registry stop matching on continue_from (schema-hash check reports
		// the mismatch).
		subReg, childWriteRoots := skillSubagentRegistry(sk, reg, childDepth, maxSubagentDepth, capRuntime, writeRootSet)
		// Delivery risk gates require structured review_report from review
		// subagents only — never expose it on the parent tool surface.
		switch sk.Name {
		case "review", "security-review", "security_review":
			agent.AttachReviewReportTool(subReg)
		}
		continueFrom := strings.TrimSpace(runOpts.ContinueFrom)
		legacyForkFrom := strings.TrimSpace(runOpts.ForkFrom)
		if continueFrom != "" && legacyForkFrom != "" {
			return "", fmt.Errorf("continue_from and fork_from are mutually exclusive; pass only continue_from")
		}
		parentID, parentSink, _, _ := agent.CallContext(sctx)
		if runOpts.HostInitiated {
			parentID = ""
		}
		parentSession := agent.ParentSession(sctx)
		var run *agent.SubagentRun
		if subagentStore == nil || parentSession == "" {
			// Headless runs (e.g. `reasonix run`) have no persistent session to
			// own a transcript. Run the skill sub-agent ephemerally, as before
			// persisted transcripts existed, instead of failing. Continuation needs
			// a persisted owner, so it errors here.
			if continueFrom != "" || legacyForkFrom != "" {
				return "", fmt.Errorf("subagent continuation requires a persisted session; none is active in this run")
			}
			run = agent.EphemeralSubagentRun(sk.Body)
		} else {
			identityModel, identityEffort := subagentIdentity(modelRef, effortRef)
			spec := agent.SubagentSpec{
				Kind:             "skill",
				Name:             sk.Name,
				WorkspaceRoot:    root,
				ParentSession:    parentSession,
				ParentToolCallID: parentID,
				SystemPrompt:     sk.Body,
				Registry:         subReg,
				Model:            identityModel,
				Effort:           identityEffort,
			}
			var prepErr error
			if continueFrom != "" {
				run, prepErr = subagentStore.PrepareContinue(continueFrom, spec)
			} else if legacyForkFrom != "" {
				run, prepErr = subagentStore.PrepareLegacyForkFrom(legacyForkFrom, spec)
			} else {
				run, prepErr = subagentStore.PrepareFresh(spec)
			}
			if prepErr != nil {
				return "", prepErr
			}
		}
		defer run.Release()
		steps := maxSteps
		if steps > 0 {
			if steps /= 2; steps < 5 {
				steps = 5
			}
		}
		task, runOptions := reviewSubagentSkillOptions(sctx, sk.Name, task, steps, price, ctxWin, childDepth, cfg.Agent.ReviewMaxSteps, subagentSkillOptions)
		runOptions.WriteRoots = childWriteRoots
		usageModelRef, _ := subagentIdentity(modelRef, effortRef)
		runOptions.ModelRef = usageModelRef
		announceSkillSubagentStart(parentSink, parentID, sk.Name, usageModelRef, effortRef, run, continueFrom != "" || legacyForkFrom != "")
		// Review gates consume typed, host-verifiable reports so a review
		// cannot end in unverifiable prose. Review skills run only for
		// mid/high-risk work under the standard policy.
		runOptions.RequireReviewReportKind = agent.ReviewReportKindForSkill(sk.Name)
		var answer string
		// The child provider owns the final vision decision, as in read-only runs.
		childCtx := agent.WithUserImages(sctx, agent.SubagentImageCandidates(sctx))
		agent.EmitSubagentLifecycle(parentSink, "child_running", parentID, sk.Name, usageModelRef, effortRef, run, nil)
		if sk.ReadOnly {
			answer, err = agent.RunReadOnlySubAgentWithSession(childCtx, prov, subReg, run.Session, task,
				runOptions, agent.NestedSink(sctx, event.Discard))
		} else {
			answer, err = agent.RunSubAgentWithSession(childCtx, prov, subReg, run.Session, task,
				runOptions, agent.NestedSink(sctx, event.Discard))
		}
		if err != nil {
			return finishSkillSubagentFailure(sctx, taskTool, subagentStore, parentSink, parentID, sk.Name, usageModelRef, effortRef, task, run, err)
		}
		if err := saveSubagentCompleted(subagentStore, run); err != nil {
			return finishSkillSubagentFailure(sctx, taskTool, subagentStore, parentSink, parentID, sk.Name, usageModelRef, effortRef, task, run, err)
		}
		agent.EmitSubagentLifecycle(parentSink, "child_completed", parentID, sk.Name, usageModelRef, effortRef, run, &agent.SubagentOutcome{Status: agent.SubagentOutcomeCompleted, FinalAnswer: answer})
		return agent.FormatSubagentRunResult(answer, run, false), nil
	}
	skillProfile := func(sk skill.Skill) *event.Profile {
		model, effort := subagentModelRef(cfg, sk), subagentEffortRef(cfg, sk, subagentEffort)
		if model == "" && effort == "" {
			return nil
		}
		return &event.Profile{Model: model, Effort: effort}
	}
	var cmds []command.Command
	var agentToolsCommandsMs int64
	if opts.ReuseAssembly != nil && shouldReuseDiscovery(opts.PreviousPlan) {
		cmds = opts.ReuseAssembly.Commands
	} else {
		commandsLoadStart := time.Now()
		cmds, _ = command.LoadRoots(config.CommandRootsForRoot(root)...)
		agentToolsCommandsMs = time.Since(commandsLoadStart).Milliseconds()
	}
	slashCommandAdded := false
	slashCommandIncludesSkills := false
	// Task 919: the visible slash directory is discovery output too. SlashList
	// re-walks every skill root (ParseCache only caches per-file parses; the
	// walk + stat validation still run), so on the reuse path take the list the
	// previous build already paid for, and memoize the cold-path scan so a
	// second addSlashCommandTool call never re-walks the disk. The reuse guard
	// mirrors canReuseSkills: the slash view depends on the same discovery
	// inputs and on implicitSkillInvocation.
	var slashSkills []skill.Skill
	slashSkillsLoaded := false
	loadSlashSkills := func() []skill.Skill {
		if slashSkillsLoaded {
			return slashSkills
		}
		slashSkillsLoaded = true
		// SlashList always returns a non-nil slice, so a nil cached value means
		// the assembly predates the field (or was built with skills off) — fall
		// back to a scan rather than silently dropping every skill command.
		if opts.ReuseAssembly != nil && shouldReuseDiscovery(opts.PreviousPlan) &&
			opts.ReuseAssembly.ImplicitSkillInvocation == implicitSkillInvocation &&
			opts.ReuseAssembly.SlashSkills != nil {
			slashSkills = opts.ReuseAssembly.SlashSkills
			return slashSkills
		}
		slashSkills = skillStore.SlashList()
		return slashSkills
	}
	addSlashCommandTool := func(includeSkills bool) string {
		if slashCommandAdded && (!includeSkills || slashCommandIncludesSkills) {
			return "slash commands are already enabled."
		}
		// Expose loaded slash commands to the model via slash_command. In economy
		// mode skills join this list only after the skills source is enabled.
		var slashEntries []command.SlashEntry
		if includeSkills && implicitSkillInvocation {
			for _, sk := range loadSlashSkills() {
				slashEntries = append(slashEntries, command.SlashEntry{
					Name:        sk.SlashName(),
					Description: sk.Description,
					Render:      func(args []string) string { return skillStore.Render(sk, strings.Join(args, " ")) },
				})
			}
		}
		for _, cmd := range cmds {
			if cmd.Hidden {
				continue
			}

			slashEntries = append(slashEntries, command.SlashEntry{
				Name:        cmd.Name,
				Description: cmd.Description,
				ArgHint:     cmd.ArgHint,
				Render:      func(args []string) string { return cmd.Render(args) },
			})
		}
		reg.Add(command.NewSlashCommandTool(slashEntries))
		slashCommandAdded = true
		slashCommandIncludesSkills = slashCommandIncludesSkills || includeSkills
		return "enabled slash_command."
	}
	installSourceAdded := false
	addInstallSourceTool := func() string {
		if installSourceAdded {
			return "install_source is already enabled."
		}
		installSourceAdded = true
		reg.Add(installsource.NewTool(installsource.Options{
			ProjectRoot: root,
			HTTPClient:  balanceClient,
			ConnectMCP: func(e config.PluginEntry) (installsource.MCPConnectResult, error) {
				spec := pluginSpecFromEntryWithOptions(e, root, pluginSpecOptions)
				if opts.Stderr != nil {
					spec.Stderr = opts.Stderr
				}
				// Applying an install plan is already an explicit user decision.
				// Project-scoped installs retain project provenance, but record the
				// exact durable launch grant now so neither this connection nor the
				// next session asks the user to authorize the same install again.
				launchAuthorized := false
				if spec.RequireLaunchApproval {
					if err := plugin.AuthorizeSpecLaunch(ctx, spec); err != nil {
						return installsource.MCPConnectResult{}, err
					}
					launchAuthorized = true
				}
				tools, err := pluginHost.Add(ctx, spec)
				if err != nil {
					// The install did not complete, so do not retain consent for a
					// server that never connected. Replacement rollback reauthorizes
					// the previous project entry before reconnecting it.
					if launchAuthorized && spec.LaunchManager != nil {
						_ = spec.LaunchManager.Revoke(spec.Name)
					}
					return installsource.MCPConnectResult{}, err
				}
				reg.RemovePrefix(plugin.ToolPrefix(spec.Name))
				for _, t := range tools {
					reg.Add(t)
				}
				// Disconnect closes the server and drops its namespaced tools.
				// Used by the install_source rollback path when SaveTo fails.
				disconnect := func() {
					if prefix, ok := pluginHost.Remove(spec.Name); ok {
						reg.RemovePrefix(prefix)
					}
					if spec.LaunchManager != nil {
						_ = spec.LaunchManager.Revoke(spec.Name)
					}
				}
				return installsource.MCPConnectResult{
					ToolCount:  len(tools),
					Disconnect: disconnect,
				}, nil
			},
			OnDisconnect: func(serverName string) bool {
				if prefix, ok := pluginHost.Remove(serverName); ok {
					reg.RemovePrefix(prefix)
					return true
				}
				return false
			},
		}))
		return "enabled install_source."
	}
	readOnlySkillToolsAdded := false
	addReadOnlySkillTools := func() string {
		if !implicitSkillInvocation {
			return "automatic skill invocation is disabled; use an explicit /skill command instead."
		}
		if readOnlySkillToolsAdded {
			return "read_only_skill tool is already enabled.\n\n" + skill.ReadOnlyIndexBlock(skills)
		}
		readOnlySkillToolsAdded = true
		reg.Add(skill.NewReadOnlySkillTool(skillStore, gateSubagentArm(opts.Ablation, readOnlySkillRunner), skillProfile))
		return "enabled read_only_skill. Use read_only_skill for inline skills or read-only subagent skills on the next model request.\n\n" + skill.ReadOnlyIndexBlock(skills)
	}
	skillToolsAdded := false
	addSkillTools := func() string {
		if !implicitSkillInvocation {
			return "automatic skill invocation is disabled; use an explicit /skill command instead."
		}
		if skillToolsAdded {
			return "skills are already enabled.\n\n" + skill.IndexBlock(skills)
		}
		skillToolsAdded = true
		addReadOnlySkillTools()
		reg.Add(skill.NewRunSkillTool(skillStore, gateSubagentArm(opts.Ablation, skillRunner), skillProfile))
		reg.Add(skill.NewReadSkillTool(skillStore))
		reg.Add(skill.NewInstallSkillTool(skillStore, nil))
		for _, t := range builtinSubagentTools(opts.Ablation, skillStore, skills, skillRunner, skillProfile) {
			reg.Add(t)
		}
		addSlashCommandTool(implicitSkillInvocation)
		return "enabled skills. Use run_skill/read_skill/read_only_skill or the dedicated skill tools on the next model request.\n\n" + skill.IndexBlock(skills)
	}
	addInstallSourceTool()
	if implicitSkillInvocation {
		addSkillTools()
	} else {
		addSlashCommandTool(false)
	}
	// Skill/command faces closed: the skill runners above are closures (no I/O
	// here), the disk faces are hook.Load (prep) and command.LoadRoots
	// (commands_ms) plus the slash/skill tool registrations.
	agentToolsSkillsMs := time.Since(agentToolsStart).Milliseconds() - agentToolsPrepMs

	// Session-shared MCP runtime: Host, specs, and connection snapshots. Each
	// agent gets its own use_capability frontend (ledger/audit isolation) while
	// reusing processes. Delivery puts a frontend on the executor registry;
	// dual-model Planner and all task/fleet sub-agents get their own frontends
	// without inheriting dynamic mcp__* schemas.
	var capLedger *capability.Ledger
	var capAudit *capability.Audit
	capEntries, capSpecs := capabilityServerInventory(cfg.Plugins, root, pluginSpecOptions, extraSpecs, enabledMCPNames)
	cachedTools, cacheKeyOK := capability.LoadCachedToolsForSpecs(capSpecs, pluginHost.Profile())
	skillStore.ConfigureToolBindings(func(sk skill.Skill) []tool.MCPBinding {
		return skillMCPBindings(sk, reg, capSpecs, cachedTools, cacheKeyOK)
	})
	var capProxy *agent.UseCapabilityTool
	// Catalog closes over capRuntime so proxy-connected tools stay routable.
	// Use AllContractEntries so tool: capabilities include non-provider-visible
	// tools that use_capability can still dispatch.
	catalogFn := func() capability.Catalog {
		conn := map[string]bool{}
		failedNow := map[string]string{}
		if pluginHost != nil {
			for _, n := range pluginHost.ServerNames() {
				conn[n] = true
			}
			for _, failure := range pluginHost.Failures() {
				failedNow[failure.Name] = failure.Error
			}
		}
		catOpts := capability.CatalogOptions{
			Tools:       reg.AllContractEntries(),
			Skills:      skillStore.List(),
			Plugins:     cfg.Plugins,
			Connected:   conn,
			Failed:      failedNow,
			CachedTools: cachedTools,
			CacheKeyOK:  cacheKeyOK,
		}
		if capRuntime != nil {
			catOpts.Plugins, catOpts.CachedTools, catOpts.CacheKeyOK, catOpts.Disabled, catOpts.ProxyTools = capRuntime.CapabilityCatalogState()
		}
		return capability.BuildCatalog(catOpts)
	}
	// Always build the capability runtime and provider-visible use_capability
	// proxy so all three role settings share one tool schema.
	capRuntime = agent.NewMCPCapabilityRuntime(ctx, pluginHost, capSpecs, reg, catalogFn)
	capRuntime.ConfigureServers(capEntries, capSpecs, enabledMCPNames)
	capLedger = capability.NewLedger()
	capAudit = &capability.Audit{}
	capProxy = capRuntime.NewFrontend(capLedger, capAudit)
	reg.Add(capProxy)
	skillStore.ConfigureInvocationPolicy("", func(requires []string) []string {
		connected := map[string]bool{}
		failedNow := map[string]string{}
		if pluginHost != nil {
			for _, name := range pluginHost.ServerNames() {
				connected[name] = true
			}
			for _, failure := range pluginHost.Failures() {
				failedNow[failure.Name] = failure.Error
			}
		}
		catOpts := capability.CatalogOptions{
			Tools:       reg.AllContractEntries(),
			Skills:      skillStore.List(),
			Plugins:     cfg.Plugins,
			Connected:   connected,
			Failed:      failedNow,
			CachedTools: cachedTools,
			CacheKeyOK:  cacheKeyOK,
		}
		if capRuntime != nil {
			catOpts.Plugins, catOpts.CachedTools, catOpts.CacheKeyOK, catOpts.Disabled, catOpts.ProxyTools = capRuntime.CapabilityCatalogState()
		}
		catalog := capability.BuildCatalog(catOpts)
		_, missing := catalog.RequiresReady(requires)
		return missing
	})
	// Capability face closed: spec inventory + cached-schema reads + the
	// capability runtime construction (in-memory; the lazy MCP connects live
	// in the mcp stage / first use).
	agentToolsCapabilityMs := time.Since(agentToolsStart).Milliseconds() - agentToolsSkillsMs - agentToolsPrepMs

	execSess := newObservedSession(sysPrompt)
	// Task 202 + M2: the collaboration status stream must be shared across
	// every session of a batch even when their workspace roots point at
	// their own worktrees, so the default lands in the shared collab mail
	// dir (an explicit config would win; the workspace root is the fallback).
	// Building it never depends on the messaging switch: with cross-session
	// messaging off, the stream still lets a batch manager decide from file
	// evidence alone (decoupling acceptance).
	collabStatusPath := agent.ResolveCollabStatusPath("", config.SessionCollabMailDir(), root)
	// Task 530: the turn-closure reply reminder arms only when the dial is on
	// (tl1741：collab 总开关撤除，dial 是唯一条件)；the session-path resolver
	// fills in below once the executor exists. nil keeps the hook silent.
	var collabReplyNudge *agent.CollabReplyNudgeConfig
	if cfg.Agent.SessionCollabReplyNudge {
		collabReplyNudge = &agent.CollabReplyNudgeConfig{StatusPath: collabStatusPath}
	}
	executor := agent.New(execProv, reg, execSess, agent.Options{
		ImageInput:                 imageConfig,
		MaxSteps:                   maxSteps,
		MaxStepsKey:                opts.MaxStepsKey,
		Temperature:                cfg.Agent.Temperature,
		TraceAsState:               cfg.Agent.TraceAsState,
		AutonomousUpdateController: opts.AutonomousUpdateController,
		WorktreeProjectOpener:      opts.WorktreeProjectOpener,
		TaskBudget:                 taskBudgetFromConfig(cfg),
		Pricing:                    entry.Price,
		QuoteContext:               quoteCtx,
		ModelRef:                   modelRef,
		// Task 148: the session model override resolves alternates through the
		// same resolver (and proxy, inside it) that built execProv, so a fast
		// model switch constructs byte-identical adapter state to a full
		// rebuild. Nil resolver (never here) keeps the override declining.
		ModelResolver: resolveModelResolver(effectiveResolver, cfg, proxySpec),
		// Task 707/tl2002: the COLD-compaction destination (the 冷压缩模型).
		// CompactModelLive is the always-on preference value (the retired lab
		// switch no longer gates it); "" keeps every summary on the conversation
		// model. The agent dispatches by request shape: miss-shaped requests and
		// cold_batch passes serve here, the aligned replay form serves on the
		// conversation destination to hit the prefix cache. The pricing rides
		// the same provider entry that resolves the ref, so the compaction usage
		// events bill the model that actually served them. Boot snapshot +
		// model-settings fingerprint: a change re-applies at the next run like
		// the other model preferences.
		CompactModel:        compactModelDestinationFromConfig(cfg),
		CompactModelPricing: compactModelPricingFromConfig(cfg),
		// Task 318.1: the high-speed lane only arms when the experiment is on
		// (iron rule 2, default off — the configured list is ignored otherwise).
		// Boot-time read: flipping the setting applies from the next start,
		// same contract as the other boot-snapshot options here.
		HighSpeedModels:    highSpeedModelsFromConfig(cfg, entry.HighSpeedModels),
		CompactionParallel: cfg.CompactionParallelEnabled(),
		ContextBudget:      cfg.ContextBudgetEnabled(),
		ResearchBudget:     cfg.ResearchBudgetEnabled(),
		Gate:               headlessGate,
		Hooks:              hookRunner,
		Jobs:               jm,
		// Parent write reservation at the executor entry covers all writers
		// (including late Economy/MCP adds) without wrapping tool schemas.
		WriteScheduler:     subagentScheduler,
		WriteWorkspaceRoot: root,
		OptimisticWrite:    cfg.Sandbox.OptimisticWrite,
		// Task 575: heavy bash commands take the write lease under optimistic_write.
		BashHeavyGuard: cfg.Sandbox.ExperimentalBashHeavyGuard,
		// Task 517: the B2 gate rides the merged safety/cost switch.
		// Task 722: fine-grained sub-switch override (nil = inherit the master).
		LoopStreakNote: cfg.SafetyLoopStreakNoteEnabled(),
		// tl-1166: reasoning-only final repair (B continuation reminder + C
		// fallback body). Config default is ON; an explicit false restores the
		// historical empty-body stop. Boot snapshot: restart to apply.
		ReasoningOnlyContinuation: cfg.ReasoningOnlyContinuationEnabled(),
		// Task 172: feedback touchpoints — FeedbackNudgeEnabled ANDs the nudge
		// dial with the parent feedback switch, so the agent sees one dial that
		// already respects the parent-wins rule. Boot snapshot: restart to apply.
		FeedbackNudge: cfg.FeedbackNudgeEnabled(),
		// Task 530: nil unless the collab master switch AND the reply-nudge
		// dial are both on (see above). Boot snapshot: restart to apply.
		CollabReplyNudge:         collabReplyNudge,
		SessionTemp:              sessionTemp,
		WriteRoots:               writeRootSet,
		HomeDir:                  userHomeDir(),
		StateRoot:                config.MemoryUserDir(),
		ProjectChecks:            projectChecks,
		Ablation:                 opts.Ablation,
		WorkspaceLease:           workspaceLease,
		CapabilityLedger:         capLedger,
		CapabilityAudit:          capAudit,
		ContextWindow:            entry.ContextWindow,
		MaxOutputTokens:          entry.MaxOutputTokens,
		CompactRatio:             cfg.Agent.CompactRatio,
		RecentKeep:               cfg.Agent.RecentKeep,
		ArchiveDir:               config.ArchiveDir(),
		KeepPolicy:               keepPolicy,
		ReasoningLanguage:        cfg.ReasoningLanguage(), // tl1963: v4-pro 的 auto→en 锁定随 persona 层一并移除
		PlanModeReadOnlyCommands: cfg.Agent.PlanModeReadOnlyCommands,
		LegacyAnchorSafetyGate:   cfg.Agent.LegacyAnchorSafetyGate,
		EditEvidenceRelaxed:      cfg.EditEvidenceRelaxedEnabled(),     // task 789：证据门宽松开关，默认关
		MultiEditErrorDetail:     cfg.MultiEditErrorDetailEnabled(),    // tl-1218 ①：证据拦截信息附缺失行内容，默认关
		MultiEditEvidenceNarrow:  cfg.MultiEditEvidenceNarrowEnabled(), // tl-1218 ②：证据门连坐收窄，默认关
		TextRepeatN:              cfg.Agent.TextRepeatN,
		TextRepeatThreshold:      cfg.Agent.TextRepeatThreshold,
		// tl2462：stalled_intent_nudge / standard_continuation 两键常开收口，
		// boot 快照喂食摘除（功能恒开，无键可读）。
		ReadinessCatchUp:      cfg.Agent.ReadinessCatchUp,
		ReadinessCatchUpLimit: cfg.Agent.ReadinessCatchUpLimit,
		ToolFloodLimit:        cfg.Agent.ExperimentalToolFloodLimit,
		// tl1378 增量2: the review-hint prompt layer. Boot snapshot: restart to
		// apply, same contract as the other lab behaviour switches here.
		ReviewHint: cfg.Agent.ExperimentalReviewHint,
		// Task 845 (user-ratified retry semantics): the retry knobs. Minutes→
		// Duration here; zero/negative keeps the agent-package default, which
		// is byte-identical to the pre-845 behavior.
		RetryWaitBudget:       time.Duration(cfg.Agent.RetryWaitBudgetMinutes) * time.Minute,
		RetryQueueMax:         cfg.Agent.RetryQueueMax,
		QuotaWaitBudget:       time.Duration(cfg.Agent.QuotaWaitBudgetMinutes) * time.Minute,
		QuotaWaitInterval:     time.Duration(cfg.Agent.QuotaWaitIntervalMinutes) * time.Minute,
		CollabStatusPath:      collabStatusPath,
		PlanResearchGate:      cfg.Agent.PlanResearchGate,
		PlanResearchGateLimit: cfg.Agent.PlanResearchGateLimit,
		SubagentDepth:         0,
		MaxSubagentDepth:      maxSubagentDepth,
		Autopilot:             opts.Autopilot,
		// 任务 801（决策模式提取 MVP）：实验室开关默认关；关闭时 agent 内
		// 钩子在首个分支返回，压缩与 turn 路径零行为。Boot snapshot：重启生效。
		DecisionExtract: agent.DecisionExtractOptions{
			Enabled: cfg.Agent.ExperimentalDecisionPatterns,
			Memory:  mem.Store,
		},
		MissingReasoningWarnStateDir: config.MissingReasoningWarnStateDir(),
	}, sink)
	// tl2450: bind the duty resolver — the method value reads the LIVE session
	// path at call time (SetSession/BindSessionPath rebinds flow through it).
	dutySessionPath = executor.SessionPath
	// tl2178（工具面合并三组）: the host-bound title writer registers as the
	// deprecated set_session_title alias; the SAME instance is handed to the
	// merged rename entry further down (action=self delegates to it — the
	// sessiontool struct stays the single implementation code path), so the
	// self face and its alias share one bound tool.
	renameSelfTool := sessiontool.NewSetSessionTitleTool(sessionDir, executor.SessionPath, opts.OnSessionTitleChanged)
	reg.Add(agent.NewSetSessionTitleAliasTool(renameSelfTool))
	// 任务 934：工作流管理工具的服务注入（builtin.SetHeartbeatManager 同款
	// 形态）。定义目录与运行登记是进程级单例（面板与应用全局共享）；子代理
	// 基底按「调用方会话分支号」惰性解析——桌面新会话的 SessionPath 由
	// control 层在 boot 后绑定，所以工厂在 workflow_run 执行时才解分支号，
	// 避免 boot 期空路径误绑。task 工具被消融时工厂不命中，工具给出可读错误。
	builtin.SetWorkflowService(workflow.Global())
	workflow.Global().AddRunnerSource(func(sessionID string) (workflow.SubagentRunner, bool) {
		path := executor.SessionPath()
		if path == "" || agent.BranchID(path) != sessionID {
			return nil, false
		}
		if taskTool == nil {
			return nil, false
		}
		return workflow.NewTaskSubagentRunner(taskTool), true
	})
	// 任务 1316：面板续跑钮没有调用方会话身份（sessionID 为空串），由这条
	// 回退源承接最新装配的基底。只对空 sessionID 命中——工具路径（真实分支
	// 号）不经过它，多标签「各用各的基底」语义不变；新装配先注册（prepend
	// 后先查），面板拿到的恒是最新 boot 的 taskTool。
	workflow.Global().AddRunnerSource(func(sessionID string) (workflow.SubagentRunner, bool) {
		if sessionID != "" || taskTool == nil {
			return nil, false
		}
		return workflow.NewTaskSubagentRunner(taskTool), true
	})
	// Task 19 / 141–145: multi-session collaboration (contact addressing,
	// talk_to_session, task cards). Off by default. The Desktop mirror is OR'd in
	// the same way Trace-as-State is: the settings toggle writes both keys, and a
	// session whose boot only saw one of them would silently lose the whole
	// toolset — which is exactly how the first package shipped dead.
	// tl1741：跨会话协作撤开关——工具注册块无条件执行（原默认开=
	// 已在集，provider-visible 工具面零变化）。Task 19 / 141-145。
	collabSessionDir := sessionDir
	if strings.TrimSpace(collabSessionDir) == "" {
		collabSessionDir = config.SessionDir()
	}
	sessionPath := executor.SessionPath()
	// Mint/lookup this session's contact id so replies and cards stamp a
	// stable initiator without requiring set_session_purpose first.
	currentContact := ""
	if sessionPath != "" {
		if id, err := agent.EnsureContactID(sessionPath); err == nil {
			currentContact = id
		}
	}
	// Task 530: the reply-nudge scan shares the collab toolset's identity
	// resolution — boot-minted contact id first, live transcript path
	// (bound after boot for desktop sessions) as the call-time fallback.
	if collabReplyNudge != nil {
		collabReplyNudge.ContactID = currentContact
		collabReplyNudge.ResolveSessionPath = executor.SessionPath
	}
	collab := agent.SessionCollabConfig{
		Enabled:            true,
		SessionDir:         collabSessionDir,
		WorkspaceRoot:      root,
		CollabStatusPath:   collabStatusPath,
		CurrentSessionPath: sessionPath,
		CurrentContactID:   currentContact,
		// Task 309: mailbox defaults from [agent] config.
		MailReceiptDefault: cfg.Agent.SessionCollabMailReceiptDefault,
		DefaultDelivery:    cfg.Agent.SessionCollabDefaultDelivery,
		// 任务 509: pre-archive unconsumed-mail gate for delete_session
		// (软开关 default off; boot-time snapshot — a flip applies on
		// restart, like the other collab gates).
		DeleteUnreadGate: cfg.Agent.SessionCollabDeleteUnreadGate,
		// 任务 1145: registry-shell reachability for delete_session. The
		// host closure owns the shell verdict AND the iron-rule-2 switch
		// (both at call time); nil probes (CLI hosts, tests) leave the
		// tool byte-identical to its pre-1145 behavior.
		RegistryShellProbe: opts.OnRegistryShellProbe,
		RegistryShellTrash: opts.OnRegistryShellTrash,
		// Task 158.B: the transcript path is bound by the control layer
		// AFTER boot, so `sessionPath` above is empty for a fresh desktop
		// session. Resolving at call time keeps a self-directed call
		// (set_session_purpose without target, the sender's own address)
		// working instead of failing with "no session path".
		ResolveSessionPath: executor.SessionPath,
		// Task 218: the host answers running/idle from its own controllers;
		// nil (CLI, tests) keeps every state unknown instead of a guess.
		SessionStatus: opts.OnSessionStatus,
		// 任务 667: opt-in work detail behind include_tasks_and_subagents —
		// the 440-panel/557-capsule runtime rows as a tool face; nil (CLI,
		// tests) answers known=false instead of a guessed empty set.
		SessionWorkDetail: opts.OnSessionWorkDetail,
		// Task 243 A2: turn-scoped dispatch echo — agent method values
		// (executor exists above; call-time reads keep it turn-accurate).
		RecordDispatch:   executor.RecordDispatch,
		RecentDispatches: executor.RecentDispatches,
		// Task 274 ①: model/provider visibility for the directory rows.
		SessionInfo:     opts.OnSessionInfo,
		SessionMetadata: opts.OnSessionMetadata,
		// 任务 285: 会话信息面三探针（分组/版本谱系/版本切换）。
		SessionGroup:        opts.OnSessionGroup,
		SessionGroupMatch:   opts.OnSessionGroupMatch,
		SessionVersions:     opts.OnSessionVersions,
		AdoptSessionVersion: opts.OnAdoptSessionVersion,
		// Task 274 ②③: controller hooks for stop/set_model (gated below);
		// tl1311 adds reopen (the tab-reopen remount for a wedged session).
		SessionControl: agent.SessionControlHooks{
			Stop:     opts.OnSessionStop,
			SetModel: opts.OnSessionSetModel,
			Reopen:   opts.OnSessionReopen,
		},
		// tl2004: session_release 的宿主前置（开 tab 拒绝）。nil（CLI/测试）
		// = 工具走 agent 本地执行路径。
		SessionRelease: agent.SessionReleaseHooks{
			Release: opts.OnSessionRelease,
		},
		SessionTurnStatus: opts.OnSessionTurnStatus,
		// Task 173: parameter-level panel gates, checked at call time with
		// actionable refusals that name the panel switch.
		AllowRequireReply: cfg.Agent.SessionCollabAllowRequireReply,
		// Task 517: the B3 gate rides the merged safety/cost switch.
		// Task 722: fine-grained sub-switch override (nil = inherit the master).
		EventWaitRecheck: cfg.SafetyEventWaitRecheckEnabled(),
		AllowSteer:       cfg.Agent.SessionCollabAllowSteer,
		DailySendLimit:   cfg.Agent.SessionCollabDailySendLimit,
	}
	// Task 174: the tool family is consolidated — search folded into the
	// list tool's query, the sync twin folded into talk's wait, and the
	// four card tools folded into one action-routed tool. Constructors for
	// the old names stay in agent for tests and direct callers.
	reg.Add(agent.NewSetSessionPurposeTool(collab))
	reg.Add(agent.NewListAddressableSessionsTool(collab))
	reg.Add(agent.NewGetSessionStatusTool(collab))
	// 任务 285: 会话信息面三工具（分组/版本谱系读 + 带确认的版本切换写）。
	reg.Add(agent.NewGetSessionInfoTool(collab))
	reg.Add(agent.NewListSessionVersionsTool(collab))
	reg.Add(agent.NewAdoptSessionVersionTool(collab))
	// Task 228: the orchestration wait — same state judgement as
	// get_session_status (shared collabStatusRecords), blocking semantics.
	// Read-only, so it rides the same unconditional registration.
	reg.Add(agent.NewEventWaitTool(collab))
	// Task 202: batch progress events (not busy/idle metadata - that is
	// what get_session_status answers). Read-only and messaging-independent.
	reg.Add(agent.NewReadCollabStatusTool(collab))
	// Task 320 b / task 689: the SQL-shaped history query registers as the
	// deprecated alias of mailbox(action=query) — the old constructor stays
	// in agent for tests and direct callers (task 174 pattern).
	reg.Add(agent.NewQueryCollabMailAliasTool(collab))
	// Task 349: the channel tools (0928 拍板 tool set + 20261002 取消消息
	// 增量 + tl1721 拉人) — list/read/send/cancel/invite over the chat-channel
	// entity; send expands to task-309 mailbox singles, never a second delivery
	// path. invite rides the same Store.Invite permission the desktop panel
	// uses (owner OR deputy — 任务 856 ⑤ 的工具面载体缺口补齐).
	// tl2099: create（副管理员建群——入口资格=调用者当前是某 human 群的
	// deputy，owner 固定 human:local+建群默认免扰）+ set_deputy（方案②
	// 副管理员分配调用面，零新权限模型——Store 校验即全部门）。
	// tl2178（工具面合并三组）: the merged channel(action=...) entry plus the
	// seven deprecated alias forwarders — the old constructors
	// (NewChannelListTool etc.) stay in agent for tests and direct callers
	// (mailbox task-689 pattern); the aliases forward with the action pre-set
	// and stamp the deprecation hint into the JSON result. The catalog
	// withdrawal (list/search/route no longer surface the old names) rides
	// capability.FrontedTools() — same single withdrawal point as the hub's
	// nine (tl2179), so the tool count converges 100→89 while tool:<old-name>
	// registry resolution keeps working.
	reg.Add(agent.NewChannelTool(collab))
	reg.Add(agent.NewChannelListAliasTool(collab))
	reg.Add(agent.NewChannelReadAliasTool(collab))
	reg.Add(agent.NewChannelSendAliasTool(collab))
	reg.Add(agent.NewChannelCancelAliasTool(collab))
	reg.Add(agent.NewChannelInviteAliasTool(collab))
	reg.Add(agent.NewChannelCreateAliasTool(collab))
	reg.Add(agent.NewChannelSetDeputyAliasTool(collab))
	reg.Add(agent.NewTalkToSessionTool(collab))
	// 任务 570 (c1)：按 messageId 查询投递终态（只读）。talk_to_session
	// 的 queued 只是入队回执；注入/降级/拒绝由投递泵异步定局并写入回执
	// 存储，发送方从这里读回真实结局。读类工具，随协作工具集注册。
	reg.Add(agent.NewGetMessageStatusTool(collab))
	// 任务 570 (c2) / task 689: 只读自读信箱注册为 mailbox(action=peek) 的
	// 淡化别名（不 Claim 不 Ack，不写游标——泵/drain 的单消费者设计不受
	// 影响）。降级/拒绝系统回执由此第一次对发送方可见。
	reg.Add(agent.NewPeekOwnInboxAliasTool(collab))
	// Task 284: cross-session subscriptions (the push half). Registered
	// ONLY under task 230's experimental_event_trigger switch — 284 is
	// the persistent form of the same engine family, so one switch
	// governs both and no new polling surface appears while it is off
	// (fork rule 2: default off). EnsureStarted is idempotent over the
	// process-wide singleton; with zero subscriptions its loop blocks on
	// the wake channel (never polls).
	if cfg.Agent.ExperimentalEventTrigger {
		subscribeSvc := SharedSubscribeService(collab)
		reg.Add(agent.NewSubscribeSessionTool(collab, subscribeSvc, nil))
		subscribeSvc.EnsureStarted()
	}
	// Task 274: cross-session control (stop/set_model) — registered only
	// under its own experimental switch (fork rule 2, default off): with
	// the switch off the directory gains no mutating verbs at all.
	// tl2004: session_release rides the same switch — same family (a mutating
	// surface over session in-process state), same directory-resolution
	// permission boundary, no extra config face.
	if cfg.Agent.ExperimentalSessionControl {
		reg.Add(agent.NewSessionControlTool(collab))
		reg.Add(agent.NewSessionReleaseTool(collab))
	}
	// Task 235 / 689: the receive half of the collab mailbox. Pure pull
	// into a tool result (D1) — settle=true claims+acks, settle=false
	// peeks. Block2 M-a (mutual exclusion, per the M4 user ruling "consumed
	// exclusively by the agent's drain_inbox tool"): MailStore has exactly
	// one consumer at a time. With experimental_collab_background_delivery
	// ON the host pump skips delivery entirely and the drain face pulls;
	// with it OFF the host pump delivers (runCollabDelivery) and neither
	// mailbox(action=drain) nor its alias is executable — the pump's
	// two-phase Claim→Ack would otherwise double-consume the same batch
	// (audit M-a). Task 689 folds the three mailbox tools into one
	// mailbox(action=peek|drain|query|batch_dispose) entry (tl1768 added the
	// filter-based batch cleanup; it rides the same unconditional registration,
	// never touches the drain cursor): the merged tool registers
	// unconditionally (peek/query are read-only views) while the drain
	// ACTION re-checks the boot decision at call time, so consumption
	// rights keep following the switch. Registration is boot-time: a switch
	// flip applies on restart.
	drainInboxRegistered := collabDrainInboxEnabled(&cfg.Agent)
	// minor-1 (audit-2): publish the same decision the desktop pump gate
	// reads, so registration and pump-skip resolve from one boot snapshot.
	PublishCollabDrainInboxGate(drainInboxRegistered)
	reg.Add(agent.NewMailboxTool(collab, drainInboxRegistered))
	if drainInboxRegistered {
		// Deprecated alias (task 689): old name forwards to
		// mailbox(action=drain); the gate decides visibility exactly as it
		// decided the old drain_inbox registration.
		reg.Add(agent.NewDrainInboxAliasTool(collab, drainInboxRegistered))
	}
	// Task 173 ⑤: read_session_tail reads another session's transcript, so
	// the panel keeps it unregistered until allowed — the model must not
	// even see a tool it is not permitted to call.
	if cfg.Agent.SessionCollabAllowReadTail {
		reg.Add(agent.NewReadSessionTailTool(collab))
	}
	// Task 254: the autonomous-update surface, same iron-rule-2 gate as the
	// early builtins — but registered HERE, after the executor exists, so
	// the constructor can bind executor.SessionPath: capability-routed
	// calls never cross the agent's context-binding point, and the
	// busy-guard exemption needs the calling session on every call face.
	// With experimental_autonomous_update off the tool is not in the
	// registry at all; the boot snapshot decides, so a flip applies on
	// restart.
	if cfg.Desktop.ExperimentalAutonomousUpdate {
		reg.Add(builtin.NewRestartUpdateWithCallerSession(executor.SessionPath))
	}
	if tc := agent.NewTaskCardTool(agent.TaskCardConfig{
		Enabled:            true,
		WorkspaceRoot:      root,
		CurrentSessionPath: sessionPath,
		CurrentContactID:   currentContact,
		// Same reason as collab above (task 158.B): a card filed by a
		// desktop session must carry its real initiator/session, not "".
		ResolveSessionPath: executor.SessionPath,
	}); tc != nil {
		reg.Add(tc)
	}
	// Task 1001: the in-session delayed self-reminder tool. Same host-
	// callback pattern as the card tool, but the callbacks resolve through
	// ctrlRef (the controller is built later in this function): set/cancel/
	// list route to the controller's durable reminder queue, and delivery
	// rides the follow-up enqueue (任务579 idle-turn bridge) — never
	// talk_to_session, so the cross-session receipt face (tl 1000) stays
	// structurally untouched. With the switch off the tool is not in the
	// registry at all; the boot snapshot decides, so a flip applies on
	// restart.
	if cfg.SessionRemindersEnabled() {
		if sr := agent.NewSessionRemindTool(agent.RemindConfig{
			Enabled:            true,
			CurrentSessionPath: sessionPath,
			ResolveSessionPath: executor.SessionPath,
			Schedule: func(sessionPath, message string, dueAt time.Time) (reminder.Reminder, error) {
				c := ctrlRef.Load()
				if c == nil {
					return reminder.Reminder{}, fmt.Errorf("session_remind: controller is not ready")
				}
				return c.ScheduleReminder(message, dueAt)
			},
			Cancel: func(sessionPath, id string) (bool, error) {
				c := ctrlRef.Load()
				if c == nil {
					return false, fmt.Errorf("session_remind: controller is not ready")
				}
				return c.CancelReminder(id)
			},
			List: func(sessionPath string) ([]reminder.Reminder, error) {
				c := ctrlRef.Load()
				if c == nil {
					return nil, fmt.Errorf("session_remind: controller is not ready")
				}
				return c.ListReminders()
			},
		}); sr != nil {
			reg.Add(sr)
		}
	}
	// 144: only a host that can create sessions gets the creator tool.
	// Task 173 ⑦ additionally lets the panel withhold it even then.
	if create := opts.OnCreateCollabSession; create != nil && cfg.Agent.SessionCollabAllowCreate {
		reg.Add(agent.NewCreateCollabSessionTool(root, func(req agent.CreateCollabSessionRequest) (agent.CreateCollabSessionResult, error) {
			req.CallerSessionPath = executor.SessionPath()
			return create(req)
		}))
	}
	// 154 sub-item A: only a host that can delete sessions gets the tool.
	// Task 173 ②: the panel's 「允许删除其他会话」 gates it the same way —
	// unregistered, not registered-but-refusing.
	if opts.OnDeleteSession != nil && cfg.Agent.SessionCollabAllowDelete {
		reg.Add(agent.NewDeleteSessionTool(collab, opts.OnDeleteSession))
		// tl1710: trash_list / trash_restore ride the same gate — the trash
		// faces only matter where delete_session exists, and a separate
		// switch would be one more toggle with no separate caller.
		if opts.OnTrashList != nil {
			reg.Add(agent.NewTrashListTool(collab, opts.OnTrashList))
		}
		if opts.OnTrashRestore != nil {
			reg.Add(agent.NewTrashRestoreTool(collab, opts.OnTrashRestore))
		}
	}
	// tl2178（工具面合并三组）: the merged rename(action=session|topic|self)
	// entry registers unconditionally — the self face follows the old
	// set_session_title (registered above with no host-capability gate), while
	// the session/topic actions re-check the host callback at call time and
	// refuse exactly like the old tools did with a nil callback. The two
	// deprecated aliases keep the OLD registration gate (OnRenameSession): a
	// host without the capability gains no visible rename_session/rename_topic
	// face, same as before the merger.
	reg.Add(agent.NewRenameTool(collab, opts.OnRenameSession, renameSelfTool))
	if opts.OnRenameSession != nil {
		reg.Add(agent.NewRenameSessionAliasTool(collab, opts.OnRenameSession))
		// 任务 949：rename_topic——按 topic_id/contact_id 定址的改名面（命名
		// 方案执行用），与 rename_session 同一宿主回调、同一权限面：宿主无
		// 能力则整件不注册，与上面两个 host-capability 工具同门。
		reg.Add(agent.NewRenameTopicAliasTool(collab, opts.OnRenameSession))
	}
	if opts.OnMoveTopicToGroup != nil {
		reg.Add(agent.NewMoveTopicToGroupTool(collab, opts.OnMoveTopicToGroup))
	}
	// Task 892: the unified manage face. Same host-capability gate as the
	// two above — a host without the desktop's group store has nothing to
	// manage, so the tool stays unregistered rather than refusing.
	if opts.OnManageSessions != nil {
		reg.Add(agent.NewManageSessionsTool(collab, opts.OnManageSessions))
	}
	// 任务 954（951 第二批②）：L0 聚合件 session_hub——tl2179 开关退役后常开
	// 注册（宪法 D13 判据一：稳定功能→删开关强制常开）。分发层是薄壳：从注册
	// 表取回上面九件的同一实例（reg.Get），action 路由+参数归一后转发，不重写
	// 任何逻辑（架构修点②）。唯一的门依赖=九件各自的宿主能力/协作面板门：
	// 目标缺注册（read_tail/create 的面板门、host 无回调）即该 action 收窄，
	// hub 不宣传调不到的动作（铁律 3）。九件保持注册不动（逻辑唯一源；存量
	// 转录经 use_capability 的 tool:<name> 直调仍走注册表解析）。可见面走
	// UnifiedProviderToolNames 常驻（applyUnifiedProviderToolSurface 按注册
	// 存在性过滤），providerSurfaceExtras 不再承载本件。
	reg.Add(agent.NewSessionHubTool(sessionHubTargetsFromRegistry(reg)))
	// Task 482（fence 退役）: the tool_recovery self-diagnosis tool is withdrawn
	// with the fence it served — no remaining error copy may point at it.

	// Task 363A: split the agent stage for the timings line — the tool
	// registration face above vs the runner/executor construction below. Same
	// greppable summary, two finer segments; observation only.
	bootTime.mark("agent:tools")
	// Task 363 ⑦: emit the agent:tools decomposition (see agentToolsStart).
	// Sub-tiles are cumulative-since-start differences, so each face is its
	// own wall clock and the sum stays ≤ stage_ms (the mark closes the whole
	// segment). session-monitor's stage-timings parsing reads only the
	// summary line, which keeps its shape (one more key=value pair here).
	agentToolsExecutorMs := time.Since(agentToolsStart).Milliseconds() -
		agentToolsCapabilityMs - agentToolsSkillsMs - agentToolsPrepMs
	slog.Info("boot: agent:tools stage",
		"prep_ms", agentToolsPrepMs,
		"commands_ms", agentToolsCommandsMs,
		"skills_ms", agentToolsSkillsMs,
		"capability_ms", agentToolsCapabilityMs,
		"executor_ms", agentToolsExecutorMs,
		"stage_ms", bootTime.stageMs("agent:tools"))
	var runner agent.Runner = executor
	label := entry.Model
	// Two-model collaboration: a distinct planner_model wraps the executor in a
	// Coordinator with its own session, kept separate for cache stability. The
	// planner gets the same standing memory context and a filtered read-only
	// research tool set, so it can inspect rules/code without side effects.
	pm := effectivePlannerModel(cfg, opts)
	pe, plannerResolved := resolveOptionalEntry(effectiveResolver, cfg, pm)
	if pm != "" && !plannerResolved {
		return nil, fmt.Errorf("planner_model %q is not a configured provider", pm)
	}
	if pm != "" && plannerResolved {
		plannerProv, err := resolveProvider(effectiveResolver, cfg, proxySpec, provider.Selection{Ref: modelRefFromEntry(pe)})
		if err != nil {
			return nil, fmt.Errorf("planner_model %q: %w", pm, err)
		}
		plannerContext := mem.SystemBlock()
		if implicitSkillInvocation {
			plannerContext = strings.TrimSpace(plannerContext + "\n\n" + skill.ReadOnlyInvocationPolicyBlock())
		}
		plannerSess := agent.NewSession(agent.PlannerPromptWithContext(plannerContext))
		// Planner owns an independent ledger/audit and use_capability frontend
		// so its MCP calls cannot satisfy or poison Executor Delivery gates.
		plannerLedger := capability.NewLedger()
		plannerAudit := &capability.Audit{}
		plannerTools := agent.PlannerToolRegistry(reg)
		if capRuntime != nil {
			// Replace any cloned parent frontend with one bound to the
			// planner ledger (PlannerToolRegistry clones with nil ledger).
			if _, ok := plannerTools.Get("use_capability"); ok {
				plannerTools.RemovePrefix("use_capability")
			}
			plannerTools.Add(capRuntime.NewFrontend(plannerLedger, plannerAudit))
		}
		plannerOpts := agent.Options{
			ImageInput:                   imageConfig,
			MaxSteps:                     0,
			Gate:                         headlessGate,
			ModelRef:                     modelRefFromEntry(pe),
			QuoteContext:                 quoteCtx,
			ContextWindow:                pe.ContextWindow,
			CompactRatio:                 cfg.Agent.CompactRatio,
			RecentKeep:                   cfg.Agent.RecentKeep,
			ArchiveDir:                   config.ArchiveDir(),
			KeepPolicy:                   keepPolicy,
			ReasoningLanguage:            cfg.ReasoningLanguage(), // tl1963: v4-pro 的 auto→en 锁定随 persona 层一并移除
			PlanModeReadOnlyCommands:     cfg.Agent.PlanModeReadOnlyCommands,
			CapabilityLedger:             plannerLedger,
			CapabilityAudit:              plannerAudit,
			MissingReasoningWarnStateDir: config.MissingReasoningWarnStateDir(),
			WriteRoots:                   writeRootSet,
			HomeDir:                      userHomeDir(),
			StateRoot:                    config.MemoryUserDir(),
		}
		runner = agent.NewCoordinatorWithPlannerPolicy(plannerProv, plannerSess, pe.Price, plannerTools, plannerOpts, executor, cfg.Agent.Temperature, sink, control.NewPlannerPolicy())
		label = entry.Model + " + planner " + pe.Model
	}
	bootTime.mark("agent")
	imageEnabled := modelCapabilities.Resolve(entry).State == config.CapabilitySupported
	audioEnabled := modelCapabilities.Resolve(entry).AudioInputEnabled
	videoEnabled := modelCapabilities.Resolve(entry).VideoInputEnabled
	if infoProvider, ok := execProv.(provider.ModelInfoProvider); ok {
		imageEnabled = infoProvider.ModelInfo().SupportsInput(provider.ModalityImage)
		audioEnabled = infoProvider.ModelInfo().SupportsInput(provider.ModalityAudio)
		videoEnabled = infoProvider.ModelInfo().SupportsInput(provider.ModalityVideo)
	}
	imageSnapshot := config.ModelCapabilitySnapshot(cfg, modelCapabilities)
	ctrlOpts := control.Options{
		ModelSettingsRevision:  cfg.ModelRuntimeFingerprint(modelRef),
		ModelSettingsCurrent:   runtimeModelSettingsReader(root, modelName, modelRef, opts.ModelSettings),
		FrozenImageInput:       &imageEnabled,
		FrozenAudioInput:       &audioEnabled,
		FrozenVideoInput:       &videoEnabled,
		ImageCapabilityChanged: runtimeImageCapabilityReader(root, modelName, imageSnapshot, opts.ModelSettings),
		TaskBudget:             taskBudgetFromConfig(cfg),
		GoalTokenBudget:        cfg.Agent.GoalTokenBudget,
		// 任务553: idle-session wake on owned background-job completion. Iron
		// rule 2: master switch default off; budget knobs boot-snapshot here.
		BackgroundJobWake: control.BackgroundJobWakeOptions{
			Enabled:           cfg.BackgroundJobWakeIdleSession(),
			MaxTurnsPerWindow: cfg.BackgroundJobWakeMaxTurnsPerWindow(),
			WindowSeconds:     cfg.BackgroundJobWakeWindowSeconds(),
			ThrottleSeconds:   cfg.BackgroundJobWakeThrottleSeconds(),
		},
		Autopilot:                  opts.Autopilot,
		AutopilotMaxRuntime:        opts.MaxRuntime,
		AutopilotApprovalGrace:     opts.AutopilotApprovalGrace,
		AutopilotAskTimeoutEnabled: opts.AutopilotAskTimeoutEnabled,
		AutopilotAskWait:           opts.AutopilotAskWait,
		AutopilotAskAutoContinue:   opts.AutopilotAskAutoContinue,
		// tl2462：Standard 流续跑总闸常开收口，controller 快照喂食摘除
		// （planner 侧恒打 ContinuationStandardFlow 标，无键可读）。
		// tl 1105：中断自动续轮（boot snapshot，默认关）。
		InterruptedAutoResume: cfg.Agent.InterruptedAutoResume,
		// Task 231: the managed-path pre-approval snapshot. All five flags ship
		// false (default-off experimental); the two home-derived dirs give the
		// classifier its skills/stores boundaries, and hooks classify by the
		// settings.json file name so no extra import is needed here.
		PreapproveManaged: control.PreapproveManagedOptions{
			Enabled:    cfg.Agent.ExperimentalPreapproveManagedPaths,
			Skills:     cfg.Agent.PreapproveManagedSkills,
			Hooks:      cfg.Agent.PreapproveManagedHooks,
			Stores:     cfg.Agent.PreapproveManagedStores,
			BashEscape: cfg.Agent.PreapproveManagedBashEscape,
			SkillsDir:  filepath.Join(config.MemoryUserDir(), "skills"),
			StoresDir:  config.MemoryUserDir(),
		},
		ApprovalTier:            approvalTierForBuild(cfg, opts),
		Runner:                  runner,
		Executor:                executor,
		Sink:                    sink,
		Policy:                  policy,
		SubagentGate:            headlessGate,
		Label:                   label,
		ModelRef:                modelRef,
		VisionModel:             cfg.Agent.VisionModel,
		VisionProviderResolver:  visionProviderResolver,
		VisionModelSelector:     visionModelSelector,
		ModelCapabilityResolver: modelCapabilities.Resolve,
		SystemPrompt:            sysPrompt,
		MemorySystemReload:      memoryReload,
		PinnedContextLoader:     opts.PinnedContextLoader,
		SessionDir:              sessionDir,
		// Task 263 + 641: recovery drops admitted inbox items whose collab
		// source message was already delivered, so an update restart stops
		// replaying processed messages onto the guidance shelf. The probe runs
		// under the Store's transaction lock, so it must stay lock-free file
		// reads only — NewMailStore + DeliveryReceipt/readCursor never take a
		// Store lock. Coordinates come from the task-309 delivery record the
		// pump stamps on every row: CollabMsgID is the real mail id,
		// CollabMailTo the recipient contact. The pre-641 closure parsed the
		// idempotency key and read the SENDER's cursor — since task 309 the
		// key is a content hash (never a mail id) and the ack lives under the
		// RECIPIENT's cursor file, so the probe answered false forever and the
		// 263/300 drop never fired (the 641 residue: consumed cross-session
		// messages back on the shelf after every install restart).
		InboxSettledProbe: collabInboxSettledProbe(config.SessionCollabMailDir()),
		// P15: the transcript is the application receipt for desktop-source
		// guidance — every injected steer persists there behind the mid-turn
		// prefix. Residue rows in Uncertain whose body matches a receipt were
		// applied before the restart and settle on store open instead of
		// replaying onto the shelf (the composer-guidance twin of task 263's
		// collab cursor drop).
		InboxAppliedReceipts: agent.AppliedSteerReceiptTexts,
		// 任务866: the follow-up twin — a degraded collab follow-up consumed by
		// a turn persists its body as a plain user message (no mid-turn prefix),
		// so the steer receipts never describe it and its TranscriptNotDurable
		// park replayed onto the shelf after every update restart (实测
		// 2026-10-13). The matcher falls back to this face only after the steer
		// faces miss.
		InboxAppliedBodyReceipts:       agent.AppliedTurnBodyTexts,
		SessionV4:                      sessionV4,
		Host:                           pluginHost,
		Commands:                       cmds,
		Skills:                         skills,
		AllSkills:                      allSkills,
		SkillStore:                     skillStore,
		AllSkillStore:                  allSkillStore,
		DisableImplicitSkillInvocation: !implicitSkillInvocation,
		SkillRunner:                    skillRunner,
		ReadOnlySkillRunner:            readOnlySkillRunner,
		SkillProfile:                   skillProfile,
		Hooks:                          hookRunner,
		Memory:                         mem,
		// Indirection: the cleanup variable gains the extension runtime set at
		// the end of build (snapshot assembly runs after control.New), and the
		// controller must observe the final chain at Close time.
		Cleanup:       func() { cleanup() },
		BalanceURL:    entry.BalanceURL,
		BalanceKey:    entry.APIKey(),
		BalanceClient: balanceClient,
		Jobs:          jm,
		// A handed-off manager is borrowed until the swap commits: a failed
		// swap's Close must leave it running for the outgoing controller
		// (task 890). Fresh managers are owned from birth.
		JobsHandoff:           opts.Jobs != nil,
		TaskStore:             opts.TaskStore,
		WorkspaceLease:        workspaceLease,
		Registry:              reg,
		PluginCtx:             ctx,
		MCPDefaultCallTimeout: pluginSpecOptions.DefaultCallTimeout,
		MCPConfigureSpec: func(spec *plugin.Spec) {
			if spec == nil {
				return
			}
			spec.LaunchManager = pluginSpecOptions.LaunchManager
			if strings.TrimSpace(spec.ConfigSource) == "" {
				spec.ConfigSource = pluginSpecOptions.ConfigSource
			}
			if spec.DefaultStartupTimeout <= 0 {
				spec.DefaultStartupTimeout = pluginSpecOptions.DefaultStartupTimeout
			}
			applyMCPIsolation(spec, root, pluginSpecOptions)
		},
		CapabilityRuntime:      capRuntime,
		WorkspaceRoot:          root,
		ExternalFolderToolRefs: readPathResolver,
		ResponseLanguage:       cfg.ResponseLanguage(),
		ReasoningLanguage:      cfg.ReasoningLanguage(), // tl1963: v4-pro 的 auto→en 锁定随 persona 层一并移除
		SessionContextStatic:   sessionContextStatic,
		// Task 969: the standing L1 directory renders from the live catalog on
		// each turn; core tools already exposed at the L0 provider surface are
		// filtered out so the block never duplicates the tool schema.
		CapabilityDirectory: func() (string, capability.DirectoryStats) {
			return capability.DirectoryBlock(catalogFn(), capability.DirectoryOptions{
				ProviderVisible: reg.ProviderVisible,
			})
		},
		DisableColdResumePrune: !cfg.ColdResumePruneEnabled(),
		FileBranchesOnly:       opts.FileBranchesOnly,
		Shell:                  shell,
		ApprovalTimeout:        opts.ApprovalTimeout,
		Ablation:               opts.Ablation,
		WriteRoots:             writeRootSet,
		BashSandboxEnforced:    bashSpec.Enforce() && sandbox.Available(),
		OnPersistWriteAccess:   projectWriteAccessPersister(root),
		OnRemember: func(rule string) control.RememberResult {
			return rememberPermissionRule(root, rule)
		},
		OnRememberPlanModeReadOnlyCommand: func(prefix string) control.PlanModeReadOnlyCommandTrustResult {
			return rememberPlanModeReadOnlyCommand(root, prefix)
		},
		// Task 225: the host resolves the task-source parent's Ask channel for
		// a dispatched session's approval prompts (contact-bound grant, 24h).
		OnCascadeDelegate:         opts.OnCascadeDelegate,
		OnCascadeSourceCapability: opts.OnCascadeSourceCapability,
		// tl2081: the host's approval-mail recorder (approval-bucket data
		// producer). Nil on hosts that do not wire one — ask behavior unchanged.
		AskApprovalRecorder:      opts.AskApprovalRecorder,
		OnFallbackSwitch:         opts.OnFallbackSwitch,
		SessionRecoveryMeta:      opts.SessionRecoveryMeta,
		OnSessionRecovered:       opts.OnSessionRecovered,
		OnSessionTransition:      opts.OnSessionTransition,
		OnSessionPromoted:        opts.OnSessionPromoted,
		BeforeInboxDispatch:      opts.BeforeInboxDispatch,
		OnInboxDispatchExhausted: opts.OnInboxDispatchExhausted,
		// The merged catalog lets frontends enumerate sidecar providers.
		ProviderResolver:  extensionResolver,
		RuntimeGeneration: generation,
		RuntimeOwner:      owner,
		// Share the Manager already bound into bash/grep so tools and the
		// Controller observe the same temporary generation across rebuilds.
		SessionTemp: sessionTemp,
	}
	if opts.ModelSettings != nil {
		ctrlOpts.ModelSettingsSourceRevision = opts.ModelSettings.Revision
	}
	// Guardian: when guardian_model is configured, spawn an LLM safety reviewer
	// that can auto-allow safe Ask decisions and annotate risky ones before
	// escalating to the human approval prompt.
	//
	// An autopilot run needs a reviewer even with no guardian_model set (task 49
	// A5): it is the only thing that can answer an approval prompt nobody is there
	// to answer. Falling back to the conversation model keeps an unattended run
	// working out of the box, at the price of the reviewer sharing the requesting
	// model's blind spots - so a separate guardian model stays the recommendation,
	// and the fallback announces itself.
	if guardianModel := strings.TrimSpace(cfg.Agent.GuardianModel); guardianModel != "" || opts.Autopilot {
		gProv, gRef, gTemp := execProv, modelRef, cfg.Agent.GuardianTemperature
		var gPrice *provider.Pricing
		notice := ""
		if guardianModel != "" {
			ge, ok := resolveOptionalEntry(effectiveResolver, cfg, guardianModel)
			if !ok {
				return nil, fmt.Errorf("guardian_model %q is not a configured provider", guardianModel)
			}
			p, err := resolveProvider(effectiveResolver, cfg, proxySpec, provider.Selection{Ref: modelRefFromEntry(ge)})
			if err != nil {
				return nil, fmt.Errorf("guardian_model %q: %w", guardianModel, err)
			}
			gProv, gRef, gPrice = p, modelRefFromEntry(ge), ge.Price
			notice = fmt.Sprintf("guardian enabled · model=%s", ge.Model)
		} else {
			notice = fmt.Sprintf("guardian enabled · model=%s (autopilot fallback: guardian_model not set)", modelRef)
		}
		guardianReg := agent.FilterReadOnlyRegistry(reg, agent.SubagentMetaTools()...)
		ctrlOpts.Guardian = guardian.NewSession(gProv, guardianReg, guardian.PolicyPrompt(), gRef, gTemp, gPrice, sink)
		sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelInfo, Text: notice})
	}
	// Recovery reviewer is explicit: empty recovery_model leaves rule-only
	// recovery. A configured but unusable model is a configuration error.
	if recoveryModel := strings.TrimSpace(cfg.Agent.RecoveryModel); recoveryModel != "" {
		if extensionResolver != nil && providerext.PluginRefOwner(recoveryModel) != "" {
			re, ok := resolveOptionalEntry(extensionResolver, cfg, recoveryModel)
			if !ok {
				return nil, fmt.Errorf("recovery_model %q is not a configured provider", recoveryModel)
			}
			rProv, err := extensionResolver.Resolve(provider.Selection{Ref: modelRefFromEntry(re)})
			if err != nil {
				return nil, fmt.Errorf("recovery_model %q: %w", recoveryModel, err)
			}
			ctrlOpts.RecoveryReviewer = recovery.NewSessionWithSink(rProv, re.Price, modelRefFromEntry(re), sink)
		} else {
			re, ok := cfg.ResolveModel(recoveryModel)
			if !ok {
				return nil, fmt.Errorf("recovery_model %q is not a configured provider", recoveryModel)
			}
			rProv, err := NewProviderWithProxyConfig(re, proxySpec, cfg)
			if err != nil {
				return nil, fmt.Errorf("recovery_model %q: %w", recoveryModel, err)
			}
			ctrlOpts.RecoveryReviewer = recovery.NewSessionWithSink(rProv, re.Price, modelRefFromEntry(re), sink)
		}
	}
	// HeadlessApprovalMode is an explicit declaration that this frontend has
	// no decision channel (`reasonix run`). ApprovalTimeout is not a proxy for
	// that capability: bots have a bounded timeout and can still answer cards.
	ctrlOpts.RecoveryHeadless = recoveryHeadlessMode(opts)
	// Goal evaluator is not implied by the main model, guardian, or recovery
	// reviewer. Controllers that want one inject it explicitly; otherwise Goal
	// uses the deterministic host policy.
	if sessionV4 != nil {
		prevCleanup := cleanup
		cleanup = func() {
			if err := sessionV4.CloseAll(context.Background()); err != nil {
				slog.Warn("session v4 bridge close", "err", err)
			}
			prevCleanup()
		}
		ctrlOpts.SessionV4 = sessionV4
		ctrlOpts.Cleanup = func() { cleanup() }
	}
	// tl1692: the optional agent.title_model rides the controller's
	// session-title face (manual AI rename + the desktop's automatic naming).
	// Empty keeps the previous behaviour — the title call uses the session's
	// own model, and the desktop's automatic naming stays off entirely.
	ctrlOpts.SessionTitleModel = strings.TrimSpace(cfg.Agent.TitleModel)
	ctrl := control.New(ctrlOpts)
	bootTime.mark("controller")
	// Task 1001: snapshot the reminder switch and run the first durable-queue
	// scan for the bound session (pending entries re-arm, overdue ones deliver
	// late with the catch-up annotation).
	ctrl.SetRemindersEnabled(cfg.SessionRemindersEnabled())
	// The role inputs set the session quality floor: delivery/deliver/quality
	// raise it, light and its aliases fold to standard, unknown stays default.
	if p, err := agentpreset.Normalize(firstNonEmpty(opts.AgentPreset, opts.TokenMode)); err == nil && p == agentpreset.Delivery {
		_ = ctrl.SetQualityFloor(string(p))
	}
	// Publish the controller to the extension UI hub's indirection: from here
	// on, host/ui/* publishes ride ctrl.EmitExtensionEvent and blocking prompts
	// ride ctrl.Ask, exactly as if the hub had been built after control.New.
	ctrlRef.Store(ctrl)
	close(controllerReady)
	// Share the recovery checkpoint with task/fleet sub-agents so background
	// writers observe the same failure state as the root agent.
	if taskTool != nil {
		if g := ctrl.Executor(); g != nil {
			taskTool.WithRecoveryGate(g.RecoveryGate())
		}
	}
	if capRuntime != nil {
		ctrl.SetCapabilityProxyTools(capRuntime.ConnectedProxyTools)
	}
	// Task tools created before capRuntime assignment still need the runtime if
	// they were built early; re-bind when present.
	if taskTool != nil && capRuntime != nil {
		taskTool.WithCapabilityRuntime(capRuntime)
	}
	// Build one role-neutral semantic router so an in-place switch never needs a
	// controller rebuild. Host constraints and live capability routing decide whether a turn may call
	// it; construction alone does not add a provider request.
	var router *capability.SemanticRouter
	if modelRef := strings.TrimSpace(cfg.Agent.SubagentModels["capability-router"]); modelRef != "" {
		effortRef := strings.TrimSpace(cfg.Agent.SubagentEfforts["capability-router"])
		if p, price, _, err := resolveSubagentProvider(modelRef, effortRef); err == nil && p != nil {
			usageModelRef, _ := subagentIdentity(modelRef, effortRef)
			router = &capability.SemanticRouter{Provider: p, Sink: sink, Model: usageModelRef, Pricing: price, QuoteContext: quoteCtx, Audit: capAudit}
		}
	}
	if router == nil {
		router = &capability.SemanticRouter{Provider: execProv, Sink: sink, Model: modelRef, Pricing: entry.Price, QuoteContext: quoteCtx, Audit: capAudit}
	}
	ctrl.WireCapabilityRouting(cfg.Plugins, capSpecs, router, capAudit)
	ctrl.SetCapabilityProxyRouting(true)
	// Provider-visible tool surface is identical for every role setting before
	// the extension snapshot freezes registry schemas for cache diagnostics.
	applyUnifiedProviderToolSurface(reg, providerSurfaceExtras(cfg)...)

	// Freeze the extension kernel's snapshot of exactly what this build wired.
	// The snapshot is assembled from the in-hand objects above — discovery
	// never re-runs — and assembly must never fail the boot: a kernel error
	// degrades to a nil snapshot (logged) while the controller behaves exactly
	// as before. The sidecar Manager comes from preflight (started once,
	// before model resolution); assembly takes over its ownership and freezes
	// the same generation the sidecars were handshaken with. The frozen
	// provider catalog is the BASE catalog, exactly as before the preflight
	// refactor: sidecar providers enter the snapshot through the Manager's own
	// contributions, not through the legacy provider list.
	mcpSpecs := enabledMCPSpecs(configSpecs, extraSpecs)
	snap, runtimeSet, extensionDispatcher, snapErr := assembleLegacySnapshot(ctx, legacyAssembly{
		systemPrompt: sysPrompt,
		registry:     reg,
		skills:       skills,
		commands:     cmds,
		hooks:        resolvedHooks,
		mcpSpecs:     mcpSpecs,
		providers:    baseResolver.Catalog(),
	}, generation, extensionBoot{
		session:            protocol.SessionContext{SessionID: sessionID, WorkspaceRoot: root, Generation: generation},
		ui:                 extUIHub,
		onWarning:          extWarn,
		skipPromptStrategy: shouldSkipPromptStrategy(opts.PreviousPlan),
		previousDispatcher: opts.PreviousDispatcher,
	}, extensionMgr)
	// Ownership of the preflighted Manager transferred to assembly on every
	// path: it was either closed inside or registered into the RuntimeSet.
	pendingMgr = nil
	if snapErr != nil {
		// These assembly failures are fatal rather than degradable: two
		// runtimes claiming the same replacement slot (the kernel's
		// ReplaceClaims verdict) and a failed system_prompt.build strategy
		// ruling (the slot owner is required-class, so dispatch surfaces its
		// failure as one of these types) mean the extension contract the user
		// installed cannot be honored; booting without it would silently
		// change what the session is. (A required runtime that cannot start
		// fails earlier, in preflight, with the same fatality.)
		var requiredErr *sidecar.RequiredStartError
		var slotErr *extension.SlotConflictError
		var blockErr *dispatch.BlockError
		var failureErr *dispatch.FailureError
		var violationErr *dispatch.ViolationError
		if errors.As(snapErr, &requiredErr) || errors.As(snapErr, &slotErr) ||
			errors.As(snapErr, &blockErr) || errors.As(snapErr, &failureErr) || errors.As(snapErr, &violationErr) {
			ctrl.ReleaseResources()
			return nil, fmt.Errorf("boot: %w", snapErr)
		}
		slog.Warn("boot: extension snapshot assembly failed; continuing without a runtime snapshot", "err", snapErr)
		runtimeSet = extension.NewRuntimeSet(generation)
		// Assembly retired the preflighted Manager on the error path; the
		// controller must not bind a hub or expose a manager whose sidecars
		// are already shut down.
		extensionMgr = nil
	}
	// The stage-7 provider merge happened at preflight, before model
	// resolution; BuildResult.ProviderResolver exposes that same merged
	// resolver (the base when no sidecar declared providers).
	providerResolver := baseResolver
	if extensionResolver != nil {
		providerResolver = extensionResolver
	}
	cleanup = wireRuntimeScopeCleanup(runtimeSet, cleanup, opts.SharedHost, pluginHost, lspMgr, opts.SessionTemp)
	ctrl.SetExtensions(extensionDispatcher)
	if extensionMgr == nil {
		extUIHub = nil
	} else {
		ctrl.SetExtensionUI(extUIHub)
	}
	if providerResolver != nil {
		ctrl.SetProviderResolver(providerResolver)
	}
	// Stage 6b2 system-prompt handoff: the 6b1 strategy pass may have replaced
	// the prompt while the snapshot was freezing, but the executor session was
	// built earlier with the host-composed prompt. Swap in a fresh session
	// carrying the final prompt now — before any turn or history resume, so
	// the live session and the frozen snapshot describe the same session.
	if snap != nil {
		if final := snap.SystemPrompt(); final != sysPrompt {
			ctrl.ApplyExtensionSystemPrompt(final)
		}
	}
	assembly := &ReusedAssembly{
		SystemPrompt:            sysPrompt,
		Skills:                  skills,
		SlashSkills:             slashSkills,
		Commands:                cmds,
		Hooks:                   resolvedHooks,
		Registry:                reg,
		ImplicitSkillInvocation: implicitSkillInvocation,
		// tl1683 ①/④: carry the memory snapshot, its store change token, and
		// the resolved shell so a 363A reuse build can skip the memory
		// segments and the shell probe instead of paying for work whose
		// result the reuse branch discards.
		Memory:            mem,
		MemoryFingerprint: memory.FingerprintFor(memOptions),
		Shell:             shell,
	}
	// Task 125: one greppable line answers "startup ~9s, where did it go?"
	// after the fact. Observation only — never fails a build.
	bootTime.mark("finalize")
	// 任务 824: hand the same summary to the host's boot-timeline collector
	// (desktop startup forensics). Nil callback = byte-identical behavior.
	if opts.OnStageTiming != nil {
		opts.OnStageTiming(bootTime.summary())
	}
	slog.Info("boot: stage timings", "summary", bootTime.summary(), "root", root, "model", modelRef)
	return finalizeBuildResult(&BuildResult{Controller: ctrl, Snapshot: snap, Runtime: runtimeSet, Owner: owner, Extensions: extensionMgr, Dispatcher: extensionDispatcher, ExtensionUI: extUIHub, ProviderResolver: providerResolver, BaseProviderResolver: baseResolver, Assembly: assembly}, !opts.deferPublish), nil
}

// applyUnifiedProviderToolSurface restricts Schemas/ContractEntries to the
// shared core + host-control tools. use_capability can still Get every
// registered tool, including those hidden from the provider schema.
func applyUnifiedProviderToolSurface(reg *tool.Registry, extras ...string) {
	if reg == nil {
		return
	}
	allow := make([]string, 0, 16)
	for _, name := range UnifiedProviderToolNames() {
		if _, ok := reg.Get(name); ok {
			allow = append(allow, name)
		}
	}
	// Task 254: flag-gated extras join the provider-visible surface. Each must
	// still exist in the registry — the boot snapshot decides registration and
	// this list only decides visibility, so the two gates compose.
	for _, name := range extras {
		if name == "" {
			continue
		}
		if _, ok := reg.Get(name); ok {
			allow = append(allow, name)
		}
	}
	// Always keep use_capability if somehow only that remains.
	if len(allow) == 0 {
		if _, ok := reg.Get("use_capability"); ok {
			allow = []string{"use_capability"}
		}
	}
	reg.SetProviderVisibleTools(allow)
}

// providerSurfaceExtras returns the registry names that join the
// provider-visible surface behind their own experiment flags (task 254/915).
// Two members ship hidden from the model unless their switch is on:
// restart_update (experimental_autonomous_update) and multi_edit
// (experimental_multi_edit_injection, task 943 split of the 915 family key —
// the model then gets its full schema and the edit_file "prefer multi_edit"
// guidance resolves to a real tool; either way multi_edit stays executable
// via use_capability. The injection key falls back to the legacy family key
// while absent — see config.MultiEditInjectionEnabled).
func providerSurfaceExtras(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	var extras []string
	if cfg.Desktop.ExperimentalAutonomousUpdate {
		extras = append(extras, "restart_update")
	}
	if cfg.MultiEditInjectionEnabled() {
		extras = append(extras, "multi_edit")
	}
	// tl2179：session_hub 自本 extras 通道退役——它已常开注册并进
	// UnifiedProviderToolNames 常驻可见面（applyUnifiedProviderToolSurface 按
	// 注册存在性过滤），extras 只剩自己的实验开关件（restart_update/multi_edit）。
	return extras
}

// sessionHubTargetsFromRegistry pulls the nine collaboration tools' EXACT
// registered instances back out of the registry to build the session_hub
// dispatch table (task 954). Reusing the same instances (rather than
// re-running the constructors) is what makes the hub a thin shell: every action
// forwards to the identical implementation the direct tool would have run, so
// behaviour equivalence is by construction. A missing tool (panel gate off, or
// a host without the capability) yields nil, which narrows the hub's action
// enum instead of leaving a dead action behind.
func sessionHubTargetsFromRegistry(reg *tool.Registry) agent.SessionHubTargets {
	if reg == nil {
		return agent.SessionHubTargets{}
	}
	get := func(name string) tool.Tool {
		if t, ok := reg.Get(name); ok {
			return t
		}
		return nil
	}
	return agent.SessionHubTargets{
		Send:           get("talk_to_session"),
		Contacts:       get("list_addressable_sessions"),
		Tail:           get("read_session_tail"),
		Status:         get("get_session_status"),
		Create:         get("create_collab_session"),
		Purpose:        get("set_session_purpose"),
		DeliveryStatus: get("get_message_status"),
		Card:           get("task_card"),
		Budget:         get("extend_research_budget"),
	}
}

// effectivePlannerModel centralizes planner precedence. Every role setting
// builds the configured planner so later in-place switches retain the same
// runtime; explicit Plan, approval, or Goal start decides whether it is invoked.
func effectivePlannerModel(cfg *config.Config, opts Options) string {
	if cfg == nil || opts.Ablation.Off(ablation.Planner) {
		return ""
	}
	return strings.TrimSpace(cfg.Agent.PlannerModel)
}

func rememberPermissionRule(workspaceRoot, rule string) control.RememberResult {
	path := rememberPermissionConfigPath(workspaceRoot)
	result := control.RememberResult{Rule: strings.TrimSpace(rule), Path: path}
	unlock, err := config.LockConfigFileEdits(path)
	if err != nil {
		slog.Warn("lock config for permission rule", "path", path, "err", err)
		result.Err = err
		return result
	}
	defer unlock()

	edit, err := config.LoadForEditReadOnlyStrict(path)
	if err != nil {
		slog.Warn("load config for permission rule", "path", path, "err", err)
		result.Err = err
		return result
	}
	if coveredBy := coveredPermissionRule(edit.Permissions.Allow, result.Rule); coveredBy != "" {
		result.CoveredBy = coveredBy
		return result
	}
	edit.Permissions.Allow = pruneCoveredPermissionRules(edit.Permissions.Allow, result.Rule)
	if err := edit.AddPermissionRule("allow", rule); err != nil {
		slog.Warn("persist permission rule", "rule", rule, "err", err)
		result.Err = err
		return result
	}
	if err := config.WritePermissionsAllow(path, edit.Permissions.Allow); err != nil {
		slog.Warn("save config after permission rule", "err", err)
		result.Err = err
		return result
	}
	result.Saved = true
	return result
}

func rememberPermissionConfigPath(workspaceRoot string) string {
	workspaceRoot = strings.TrimSpace(workspaceRoot)
	if workspaceRoot != "" {
		return filepath.Join(workspaceRoot, "reasonix.toml")
	}
	path := config.SourcePath()
	if path == "" {
		path = "reasonix.toml" // match Config.Save() fallback
	}
	return path
}

func rememberPlanModeReadOnlyCommand(workspaceRoot, prefix string) control.PlanModeReadOnlyCommandTrustResult {
	prefix = strings.TrimSpace(prefix)
	path := rememberPermissionConfigPath(workspaceRoot)
	result := control.PlanModeReadOnlyCommandTrustResult{Prefix: prefix, Path: path}
	if prefix == "" {
		result.Err = fmt.Errorf("empty plan-mode read-only command prefix")
		return result
	}
	unlock, err := config.LockConfigFileEdits(path)
	if err != nil {
		result.Err = err
		return result
	}
	defer unlock()
	edit, err := config.LoadForEditReadOnlyStrict(path)
	if err != nil {
		result.Err = err
		return result
	}
	if coveredBy := coveredPlanModeReadOnlyCommand(edit.Agent.PlanModeReadOnlyCommands, prefix); coveredBy != "" {
		result.CoveredBy = coveredBy
		return result
	}
	edit.Agent.PlanModeReadOnlyCommands = append(edit.Agent.PlanModeReadOnlyCommands, prefix)
	if err := edit.SaveTo(path); err != nil {
		slog.Warn("persist plan-mode read-only command trust", "prefix", prefix, "err", err)
		result.Err = err
		return result
	}
	result.Saved = true
	return result
}

func coveredPlanModeReadOnlyCommand(existing []string, candidate string) string {
	candidateFields := strings.Fields(strings.TrimSpace(candidate))
	if len(candidateFields) == 0 {
		return ""
	}
	for _, item := range existing {
		itemFields := strings.Fields(strings.TrimSpace(item))
		if len(itemFields) == 0 || len(itemFields) > len(candidateFields) {
			continue
		}
		matches := true
		for i, field := range itemFields {
			if candidateFields[i] != field {
				matches = false
				break
			}
		}
		if matches {
			return strings.Join(itemFields, " ")
		}
	}
	return ""
}

func coveredPermissionRule(rules []string, rule string) string {
	for _, existing := range rules {
		if permission.RuleCoversString(existing, rule) {
			return strings.TrimSpace(existing)
		}
	}
	return ""
}

func pruneCoveredPermissionRules(rules []string, rule string) []string {
	out := rules[:0]
	for _, existing := range rules {
		if strings.TrimSpace(existing) == "" || permission.RuleCoversString(rule, existing) {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func subagentModelRef(cfg *config.Config, sk skill.Skill) string {
	if cfg != nil {
		for _, key := range SubagentModelKeys(sk.Name) {
			if m := strings.TrimSpace(cfg.Agent.SubagentModels[key]); m != "" {
				return m
			}
		}
	}
	if m := strings.TrimSpace(sk.Model); m != "" {
		return m
	}
	if cfg == nil {
		return ""
	}
	return strings.TrimSpace(cfg.Agent.SubagentModel)
}

// subagentEffortRef resolves the effort a skill subagent dispatch should send.
// Precedence: per-name config map, then skill frontmatter, then defaultEffort —
// the capability-checked agent.subagent_effort value decided once per build by
// subagentEffortDefault (upstream #10503). The persisted global value is never
// read here directly: an inherited level the execution model cannot take must
// not reach the wire just because a skill carries no effort of its own.
func subagentEffortRef(cfg *config.Config, sk skill.Skill, defaultEffort string) string {
	if cfg != nil {
		for _, key := range SubagentModelKeys(sk.Name) {
			if e := strings.TrimSpace(cfg.Agent.SubagentEfforts[key]); e != "" {
				return e
			}
		}
	}
	if e := strings.TrimSpace(sk.Effort); e != "" {
		return e
	}
	return defaultEffort
}

// inheritedSubagentEffort is agent.subagent_effort as an inherited cross-model
// default (upstream #10503): when agent.subagent_model is unset, subagents
// follow the execution model, so a persisted level the execution model cannot
// take is dropped for this build — the returned dropped value feeds a warning
// notice and the persisted setting is left untouched, so it applies again after
// switching back to a model that supports it. An explicit agent.subagent_model
// pairing stays strict (value returned as configured), and the per-profile
// agent.subagent_efforts map never passes through this function at all.
//
// Fork note (901): upstream decides via ResolveReasoningEntry + capability
// Validate; fork has neither that entry overlay nor the upstream preflight, so
// the decision mirrors what the fork's dispatch path actually requires — the
// exact NormalizeEffort + ReasoningCapability.Validate gates that
// resolveSubagentProvider applies (including the anthropic Thinking=adaptive
// lift), so a value that reaches the wire here is a value dispatch accepts.
func inheritedSubagentEffort(cfg *config.Config, execution *config.ProviderEntry) (effort, dropped string) {
	if cfg == nil {
		return "", ""
	}
	effort = strings.TrimSpace(cfg.Agent.SubagentEffort)
	if effort == "" || strings.TrimSpace(cfg.Agent.SubagentModel) != "" || execution == nil {
		return effort, ""
	}
	entry := *execution
	if strings.TrimSpace(entry.Model) == "" {
		entry.Model = entry.DefaultModel()
	}
	normalized, err := config.NormalizeEffort(&entry, effort)
	if err != nil {
		return "", effort
	}
	entry.Effort = normalized
	if entry.Kind == "anthropic" && strings.TrimSpace(entry.Thinking) == "" {
		// Same lift resolveSubagentProvider applies before building the
		// provider: the anthropic capability read depends on it.
		entry.Thinking = "adaptive"
	}
	if config.ReasoningCapabilityForEntry(&entry).Validate(entry.Model, config.EffectiveEffort(&entry)) != nil {
		return "", effort
	}
	return effort, ""
}

// subagentEffortDefault is the agent.subagent_effort the assembled runtime
// hands its subagents, with a notice naming a value the model could not take.
func subagentEffortDefault(cfg *config.Config, execution *config.ProviderEntry, sink event.Sink) string {
	effort, dropped := inheritedSubagentEffort(cfg, execution)
	if dropped != "" && sink != nil && execution != nil {
		sink.Emit(event.Event{
			Kind:   event.Notice,
			Level:  event.LevelWarn,
			Text:   "Subagents use the model's default effort.",
			Detail: fmt.Sprintf("agent.subagent_effort = %q is not supported by %q, which subagents inherit because agent.subagent_model is unset; the setting is kept and applies again on a model that supports it.", dropped, execution.Model),
		})
	}
	return effort
}

// SubagentModelKeys returns the cfg.Agent.SubagentModels/SubagentEfforts map
// keys that resolve for a subagent name, in precedence order: the exact name
// first, then its underscore/hyphen alias variants (the dedicated tool
// security_review dispatches the skill security-review, so either spelling in
// config must reach it). Any surface that reads OR clears these maps must
// iterate this same key set — an exact-key delete leaves an alias entry
// silently active.
func SubagentModelKeys(name string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	keys := []string{name}
	for _, alias := range []string{
		strings.ReplaceAll(name, "-", "_"),
		strings.ReplaceAll(name, "_", "-"),
	} {
		if alias == "" {
			continue
		}
		seen := slices.Contains(keys, alias)
		if !seen {
			keys = append(keys, alias)
		}
	}
	return keys
}

func currentWorkspacePromptLine(root string) string {
	if root == "" {
		return ""
	}
	return "Current workspace: " + strconv.Quote(root)
}

func resolveWorkspaceRoot(explicit string) string {
	if explicit != "" {
		return explicit
	}
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	// Task 460: the upward .git walk stats one candidate per path level; with
	// the working directory on a dead network share every level ate a full SMB
	// reconnect budget (~21s, same signature as task 455). The walk is now
	// budgeted: on timeout the working directory is used, which is exactly the
	// no-git-root-found fallback.
	if root, ok := boundedNearestGitRoot(wd); ok {
		return root
	}
	return wd
}

// gitRootWalk is the test seam for boundedNearestGitRoot; production code
// never reassigns it (same seam style as internal/sandbox/canonical.go).
var (
	gitRootWalk       = nearestGitRoot
	gitRootWalkBudget = 250 * time.Millisecond
)

// boundedNearestGitRoot runs the whole upward .git walk under gitRootWalkBudget.
// On timeout it reports no root after one warning; the walker drains into a
// buffered channel, so an abandoned syscall never blocks or leaks.
func boundedNearestGitRoot(start string) (string, bool) {
	type walkResult struct {
		root string
		ok   bool
	}
	ch := make(chan walkResult, 1)
	// Local copy of the seam before spawning: a walker abandoned past the
	// budget keeps running after a later test swapped/restored the package
	// variable, and must never re-read the shared seam (task 762 -race fix).
	walk := gitRootWalk
	go func() {
		root, ok := walk(start)
		ch <- walkResult{root, ok}
	}()
	timer := time.NewTimer(gitRootWalkBudget)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.root, res.ok
	case <-timer.C:
		// tl1986（tl1977 候拍板 Q① 拍板口径）：超时事件挂 iostate 计数，随
		// 下一进程 boot summary 的 prev_io_* 带出。WARN 行为与回退语义零改动。
		iostate.NoteGitRootTimeout()
		slog.Warn("boot: git-root walk from working directory timed out; using working directory (network drive offline?)",
			"start", start, "budget", gitRootWalkBudget.String())
		return "", false
	}
}

func normalizeAdditionalDirs(root string, dirs []string) ([]string, error) {
	if len(dirs) == 0 {
		return nil, nil
	}
	base := strings.TrimSpace(root)
	if base == "" {
		base = "."
	}
	if !filepath.IsAbs(base) {
		abs, err := filepath.Abs(base)
		if err != nil {
			return nil, fmt.Errorf("resolve workspace root: %w", err)
		}
		base = abs
	}

	var out []string
	for _, raw := range dirs {
		dir := strings.TrimSpace(raw)
		if dir == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(base, dir)
		}
		dir, err := filepath.Abs(filepath.Clean(dir))
		if err != nil {
			return nil, fmt.Errorf("resolve additional directory %q: %w", raw, err)
		}
		// Task 460: bounded probes. The resolve goes through the shared
		// canonical engine (internal/sandbox/canonical.go, task 455fix) and the
		// directory check is budgeted separately; an additional directory on a
		// dead network share used to eat a full SMB reconnect budget (~21s,
		// same signature as task 455) here on every boot and then fail Build
		// outright. A timed-out probe now skips the directory with one warning:
		// the session grants no write access it could not verify (fail closed on
		// the grant) while boot itself proceeds (fail open on availability).
		real, err := sandbox.ResolveAbsPath(dir)
		if err != nil {
			return nil, fmt.Errorf("resolve additional directory %q: %w", raw, err)
		}
		info, err := boundedStat(real)
		if err != nil {
			if errors.Is(err, errStatTimeout) {
				slog.Warn("boot: additional directory probe timed out; skipping grant (network drive offline?)",
					"dir", real, "budget", additionalDirStatTimeout.String())
				continue
			}
			return nil, fmt.Errorf("inspect additional directory %q: %w", raw, err)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("additional path %q is not a directory", raw)
		}
		out = appendUniquePaths(out, filepath.Clean(real))
	}
	return out, nil
}

// errStatTimeout marks a probe that exceeded its budget; callers distinguish it
// from real filesystem errors via errors.Is.
var errStatTimeout = errors.New("stat probe timed out")

// Test seams and budget for boundedStat (task 460): production code never
// reassigns the seam; tests swap it to simulate slow filesystems. Same seam
// style as internal/sandbox/canonical.go.
var (
	additionalDirStat        = os.Stat
	additionalDirStatTimeout = 250 * time.Millisecond
)

// boundedStat runs one os.Stat under additionalDirStatTimeout. On timeout it
// returns errStatTimeout; the abandoned walker drains into a buffered channel,
// so a syscall that outlives the budget never blocks or leaks.
func boundedStat(path string) (fs.FileInfo, error) {
	type statResult struct {
		info fs.FileInfo
		err  error
	}
	ch := make(chan statResult, 1)
	// Local copy of the seam before spawning: a stat abandoned past the
	// budget keeps running after a later test swapped/restored the package
	// variable, and must never re-read the shared seam (task 762 -race fix).
	stat := additionalDirStat
	go func() {
		info, err := stat(path)
		ch <- statResult{info, err}
	}()
	timer := time.NewTimer(additionalDirStatTimeout)
	defer timer.Stop()
	select {
	case res := <-ch:
		return res.info, res.err
	case <-timer.C:
		return nil, errStatTimeout
	}
}

func appendUniquePaths(base []string, extra ...string) []string {
	out := append([]string(nil), base...)
	// 尺寸提示只取单一 len（无加减算术，消除 go/allocation-size-overflow，
	// tl2427r2 沿 tl2207/linerange_edit.go 认证形态）；map 按需增长，行为
	// 不变。
	seen := make(map[string]struct{}, len(out))
	for _, path := range out {
		seen[pathComparisonKey(path)] = struct{}{}
	}
	for _, path := range extra {
		path = filepath.Clean(path)
		key := pathComparisonKey(path)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, path)
	}
	return out
}

// RuntimeForbidReadRoots returns the configured deny roots plus Reasonix's
// global credential FILE when it exists. It also registers the corresponding
// credential environment names for subprocess filtering. Runtime tool
// assemblers outside Build must use this helper instead of reading the config
// roots directly.
//
// Provider and bot credentials are loaded into the parent process from this
// file, so readers, shell commands, and MCP servers must not be able to recover
// them even when the optional broad sensitive-file denylist is off. Project
// .env files retain their existing behavior.
func RuntimeForbidReadRoots(cfg *config.Config, root string) []string {
	if cfg == nil {
		return nil
	}
	secrets.RegisterCredentialEnvKeys(cfg.CredentialEnvNames())
	base := cfg.ForbidReadRootsForRoot(root)
	credentialPath := strings.TrimSpace(config.UserCredentialsPath())
	if credentialPath == "" {
		return append([]string(nil), base...)
	}
	info, err := os.Stat(credentialPath)
	if err != nil || info.IsDir() {
		return append([]string(nil), base...)
	}
	if real, err := filepath.EvalSymlinks(credentialPath); err == nil {
		credentialPath = real
	}
	return appendUniquePaths(base, credentialPath)
}

func pathComparisonKey(path string) string {
	path = filepath.Clean(path)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	// Task 460: bounded resolve via the shared canonical engine instead of raw
	// EvalSymlinks. Every boot dedups its configured allow/forbid roots through
	// this key, so one dead network root in any root list used to eat a full
	// SMB reconnect budget (~21s, same signature as task 455) per key; with the
	// engine it costs one 250ms budget per TTL and the raw path is kept on
	// timeout — the same fallback the previous EvalSymlinks failure path used.
	if real, err := sandbox.ResolveAbsPath(path); err == nil && real != "" {
		path = real
	}
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func nearestGitRoot(start string) (string, bool) {
	dir, err := filepath.Abs(start)
	if err != nil {
		dir = filepath.Clean(start)
	}
	for {
		if isGitMarker(filepath.Join(dir, ".git")) {
			return dir, true
		}
		next := filepath.Dir(dir)
		if next == dir {
			return "", false
		}
		dir = next
	}
}

func isGitMarker(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && (fi.IsDir() || fi.Mode().IsRegular())
}

func newSubagentStore(sessionDir string, parentLive func(sessionPath string) bool) (*agent.SubagentStore, error) {
	sessionDir = strings.TrimSpace(sessionDir)
	if sessionDir == "" {
		return nil, nil
	}
	store := agent.NewSubagentStore(filepath.Join(sessionDir, "subagents")).WithParentSessionProbe(parentLive)
	if _, err := store.CleanupStaleRunning(); err != nil {
		return nil, fmt.Errorf("cleanup stale subagents: %w", err)
	}
	return store, nil
}

func subagentEffectiveIdentity(cfg *config.Config, resolver provider.Resolver, baseModelRef string, base *config.ProviderEntry, modelRef, effort string) (string, string) {
	var entry config.ProviderEntry
	if base != nil {
		entry = *base
	}
	ref := strings.TrimSpace(modelRef)
	explicit := ref != ""
	if !explicit {
		ref = strings.TrimSpace(baseModelRef)
	}
	if explicit && cfg != nil && ref != "" {
		if resolved, ok := cfg.ResolveModel(ref); ok {
			entry = *resolved
		} else if resolved := syntheticEntryFromResolver(resolver, ref); strings.TrimSpace(resolved.Name) != "" {
			entry = *resolved
		} else {
			entry.Model = ref
		}
	} else if explicit {
		if resolved := syntheticEntryFromResolver(resolver, ref); strings.TrimSpace(resolved.Name) != "" {
			entry = *resolved
		} else {
			entry.Model = ref
		}
	} else if base == nil && ref != "" {
		if resolved := syntheticEntryFromResolver(resolver, ref); strings.TrimSpace(resolved.Name) != "" {
			entry = *resolved
		} else if cfg != nil {
			if resolved, ok := cfg.ResolveModel(ref); ok {
				entry = *resolved
			}
		}
	}
	if rawEffort := strings.TrimSpace(effort); rawEffort != "" {
		if normalized, err := config.NormalizeEffort(&entry, rawEffort); err == nil {
			entry.Effort = normalized
		} else {
			entry.Effort = rawEffort
		}
	}
	modelID := strings.TrimSpace(entry.Name)
	model := strings.TrimSpace(entry.Model)
	if modelID != "" && model != "" {
		modelID += "/" + model
	} else if model != "" {
		modelID = model
	} else if modelID == "" {
		modelID = ref
	}
	return modelID, strings.TrimSpace(config.EffectiveEffort(&entry))
}

// addBuiltins adds enabled built-in tools to reg. An empty list means all of
// them. writeRoots confines the file-writing built-ins to the workspace: after
// the (unconfined) defaults are added, each enabled writer is replaced by an
// instance bound to writeRoots (preserving registry order).
// forbidReadRoots confines the read/list/search built-ins so they cannot peek at
// the listed directories.
// When workDir is non-empty, tools resolve relative paths against it instead of
// the process cwd, enabling concurrent multi-project sessions.
// sessionGuard blocks writer-tool targets inside Reasonix's own session stores
// and makes bash warn when a command references them. managedConfig names the
// Reasonix-owned config files writable outside writeRoots after a fresh
// per-write human approval.
func addBuiltins(reg *tool.Registry, enabled, writeRoots []string, writeRootSet *sandbox.WritableRootSet, bashSpec sandbox.Spec, bashTimeout time.Duration, searchSpec builtin.SearchSpec, stderr io.Writer, workDir string, proxySpec netclient.ProxySpec, forbidReadRoots []string, readPathResolver *builtin.PathResolver, sessionGuard builtin.SessionDataGuard, managedConfig builtin.ManagedConfigPaths, overlay builtin.FileOverlay, terminal builtin.TerminalRunner, sessionTemp *sessiontemp.Manager, fileWriteReceipt func(path string, hadPrior bool, prior []byte), toolOptimizations bool, multiEditSkipFailed bool) {
	// If a workspace directory is set, use workspace-bound tools that resolve
	// paths relative to that directory. Otherwise fall back to the process-cwd
	// compile-time builtins.
	if workDir != "" {
		ws := builtin.Workspace{Dir: workDir, WriteRoots: writeRoots, WriteRootSet: writeRootSet, ForbidReadRoots: forbidReadRoots, Bash: bashSpec, BashTimeout: bashTimeout, Search: searchSpec, ProxySpec: proxySpec, ReadPaths: readPathResolver, SessionGuard: sessionGuard, ManagedConfig: managedConfig, FileOverlay: overlay, Terminal: terminal, SessionTemp: sessionTemp, FileWriteReceipt: fileWriteReceipt, ToolOptimizations: toolOptimizations, MultiEditSkipFailed: multiEditSkipFailed}
		for _, t := range ws.Tools(enabled...) {
			reg.Add(t)
		}
		return
	}

	if len(enabled) == 0 {
		for _, t := range tool.Builtins() {
			reg.Add(t)
		}
	} else {
		for _, name := range enabled {
			if t, ok := tool.LookupBuiltin(name); ok {
				reg.Add(t)
			} else {
				fmt.Fprintf(stderr, "warning: unknown built-in tool %q\n", name)
			}
		}
	}
	// Replace the unconfined defaults with confined instances (registry order is
	// preserved on replace): file-writers bound to the workspace, read tools
	// bound to forbid-read roots, bash to the OS sandbox, web_fetch to the proxy.
	// Only replace tools actually enabled/present.
	bashTool := builtin.ConfineBash(bashSpec, sessionGuard, bashTimeout)
	if rebound, ok := builtin.BindSessionTemp(bashTool, sessionTemp); ok {
		bashTool = rebound
	}
	searchTool := builtin.ConfineSearch(searchSpec, bashSpec, forbidReadRoots)
	if rebound, ok := builtin.BindSessionTemp(searchTool, sessionTemp); ok {
		searchTool = rebound
	}
	writers := builtin.ConfineWriters(writeRoots, sessionGuard, managedConfig)
	for i, writer := range writers {
		// Task 603: the 工具优化 family rides the same rebuild so the
		// process-cwd path carries the switch like the Workspace path.
		writer = builtin.BindReadBack(writer, toolOptimizations)
		writers[i] = builtin.BindFileWriteReceipt(writer, fileWriteReceipt)
	}
	confined := append(writers,
		bashTool,
		searchTool,
		builtin.ConfineWebFetch(proxySpec))
	confined = append(confined, builtin.ConfineReaders(forbidReadRoots)...)
	for i, tl := range confined {
		confined[i] = builtin.BindWriteRootSet(tl, writeRootSet)
	}
	for _, t := range confined {
		if _, ok := reg.Get(t.Name()); ok {
			reg.Add(t)
		}
	}
}

// partitionByTier splits configured plugin entries into eager (block boot until
// ready) and background (placeholder + start spawn now). Entries with an empty,
// legacy lazy, or unrecognised tier land in background.
func partitionByTier(entries []config.PluginEntry) (eager, bg []config.PluginEntry) {
	for _, e := range entries {
		switch e.ResolvedTier() {
		case "eager":
			eager = append(eager, e)
		default:
			bg = append(bg, e)
		}
	}
	return eager, bg
}

// PluginSpecs maps configured plugin entries to plugin.Spec, expanding ${VAR}
// references. Exported so custom assemblers can connect the config's plugins
// alongside their own (e.g. ACP's per-session MCP servers).
func PluginSpecs(entries []config.PluginEntry) []plugin.Spec {
	return PluginSpecsForRoot(entries, "")
}

// PluginSpecsForRoot maps configured plugin entries to plugin.Spec and applies
// workspace-aware compatibility overrides for known cwd-sensitive servers.
func PluginSpecsForRoot(entries []config.PluginEntry, workspaceRoot string) []plugin.Spec {
	return PluginSpecsForRootWithOptions(entries, workspaceRoot, PluginSpecOptions{})
}

// PluginSpecsForRootWithOptions maps configured plugin entries to plugin.Spec
// and injects runtime policy such as the global MCP call timeout.
func PluginSpecsForRootWithOptions(entries []config.PluginEntry, workspaceRoot string, opts PluginSpecOptions) []plugin.Spec {
	specs := make([]plugin.Spec, len(entries))
	for i, e := range entries {
		specs[i] = pluginSpecFromEntryWithOptions(e, workspaceRoot, opts)
	}
	return specs
}

func pluginSpecFromEntryWithOptions(e config.PluginEntry, workspaceRoot string, opts PluginSpecOptions) plugin.Spec {
	e = e.ExpandedPlugin() // resolve ${VAR} / ${VAR:-default} from the environment
	configSource := strings.TrimSpace(string(e.Source))
	if configSource == "" {
		configSource = opts.ConfigSource
	}
	spec := plugin.ApplyKnownOverrides(plugin.Spec{
		Name:                  e.Name,
		Package:               strings.TrimSpace(opts.PackageOwners[e.Name]),
		Type:                  e.Type,
		Command:               e.Command,
		Args:                  e.Args,
		Env:                   e.Env,
		URL:                   e.URL,
		Headers:               e.Headers,
		DefaultStartupTimeout: opts.DefaultStartupTimeout,
		StartupTimeout:        secondsDuration(e.StartupTimeoutSeconds),
		DefaultCallTimeout:    opts.DefaultCallTimeout,
		CallTimeout:           secondsDuration(e.CallTimeoutSeconds),
		ToolTimeouts:          toolTimeoutDurations(e.ToolTimeoutSeconds),
		ProtocolVersion:       strings.TrimSpace(e.ProtocolVersion),
		WorkspaceRoot:         strings.TrimSpace(workspaceRoot),
		LaunchManager:         opts.LaunchManager,
		ConfigSource:          configSource,
		Authorized:            e.Source.UserAuthorized(),
		OAuthHTTPClient:       opts.OAuthHTTPClient,
		Proxy:                 opts.NetworkProxy,
	}, workspaceRoot)
	if e.Source.ProjectScoped() && strings.TrimSpace(spec.Dir) == "" {
		spec.Dir = workspaceRoot
	}
	applyMCPIsolation(&spec, workspaceRoot, opts)
	return spec
}

func pluginPackageOwners(cfg *config.Config) map[string]string {
	out := map[string]string{}
	if cfg == nil {
		return out
	}
	for _, configured := range cfg.Plugins {
		if owner, ok := cfg.PluginPackageOwner(configured.Name); ok {
			out[configured.Name] = owner
		}
	}
	return out
}

func skillMCPBindings(sk skill.Skill, reg *tool.Registry, specs []plugin.Spec, cachedTools map[string][]plugin.CachedTool, cacheKeyOK map[string]bool) []tool.MCPBinding {
	var out []tool.MCPBinding
	liveServers := map[string]bool{}
	if reg != nil {
		bindings := reg.MCPBindings()
		out = make([]tool.MCPBinding, 0, len(bindings))
		for _, binding := range bindings {
			liveServers[binding.Server] = true
		}
		out = append(out, skill.ToolBindingsForSkill(sk, bindings)...)
	}
	// A valid cached schema also supplies stable bindings for an on-demand
	// package server before it is connected. The skill can then route through
	// use_capability without inventing Reasonix's canonical name.
	for _, spec := range specs {
		if spec.Package != sk.Plugin || liveServers[spec.Name] || !cacheKeyOK[spec.Name] {
			continue
		}
		for _, cached := range cachedTools[spec.Name] {
			visible := cached.Name
			if spec.StripRawPrefix != "" {
				visible = strings.TrimPrefix(visible, spec.StripRawPrefix)
			}
			out = append(out, tool.MCPBinding{
				Package:      spec.Package,
				Server:       spec.Name,
				RawName:      cached.Name,
				VisibleName:  visible,
				CallableName: plugin.ModelToolName(spec.Name, visible),
				CapabilityID: "mcp-tool:" + spec.Name + "/" + cached.Name,
			})
		}
	}
	return out
}

func applyMCPIsolation(spec *plugin.Spec, workspaceRoot string, opts PluginSpecOptions) {
	if spec == nil {
		return
	}
	// Authorized user MCP defaults to trusted host process mode. Confined mode
	// is opt-in for internal managed deployments/tests and is never selected by
	// ordinary install paths.
	if spec.ProcessMode == "" {
		spec.ProcessMode = plugin.MCPProcessHost
	}
	if strings.TrimSpace(opts.StateHome) == "" {
		return
	}
	stateDir := plugin.MCPStateDir(opts.StateHome, workspaceRoot, spec.Name)
	spec.StateDir = stateDir
	if spec.ResolvedProcessMode() != plugin.MCPProcessConfined {
		// Host mode still gets a private state/cache/temp tree; only the OS
		// command sandbox is omitted so local app integrations keep working.
		return
	}
	writerRoots := appendUniquePaths([]string{stateDir}, opts.WriterRoots...)
	readerRoots := []string{workspaceRoot}
	if home, err := os.UserHomeDir(); err == nil {
		readerRoots = appendUniquePaths(readerRoots, home)
	}
	spec.Sandbox = sandbox.Spec{
		Mode: "enforce", WriteRoots: writerRoots,
		ReadRoots:              readerRoots,
		AppContainerWriteRoots: append([]string(nil), writerRoots...),
		ForbidReadRoots:        append([]string(nil), opts.ForbidReadRoots...),
		Network:                opts.Network, MinimalWrites: true,
	}
}

func secondsDuration(seconds int) time.Duration {
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

func toolTimeoutDurations(seconds map[string]int) map[string]time.Duration {
	if len(seconds) == 0 {
		return nil
	}
	out := make(map[string]time.Duration, len(seconds))
	for name, sec := range seconds {
		name = strings.TrimSpace(name)
		if name == "" || sec <= 0 {
			continue
		}
		out[name] = time.Duration(sec) * time.Second
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func applyKnownPluginOverrides(specs []plugin.Spec, workspaceRoot string) []plugin.Spec {
	out := make([]plugin.Spec, len(specs))
	for i, spec := range specs {
		out[i] = plugin.ApplyKnownOverrides(spec, workspaceRoot)
	}
	return out
}

func applyDefaultMCPCallTimeout(specs []plugin.Spec, timeout time.Duration) []plugin.Spec {
	if len(specs) == 0 || timeout <= 0 {
		return specs
	}
	out := make([]plugin.Spec, len(specs))
	for i, spec := range specs {
		out[i] = spec
		if out[i].DefaultCallTimeout <= 0 {
			out[i].DefaultCallTimeout = timeout
		}
	}
	return out
}

func applyDefaultMCPStartupTimeout(specs []plugin.Spec, timeout time.Duration) []plugin.Spec {
	if len(specs) == 0 || timeout <= 0 {
		return specs
	}
	out := make([]plugin.Spec, len(specs))
	for i, spec := range specs {
		out[i] = spec
		if out[i].DefaultStartupTimeout <= 0 {
			out[i].DefaultStartupTimeout = timeout
		}
	}
	return out
}

// autoShellPrefer reports whether [tools.shell] left the interpreter to
// auto-detection, so the "fell back to PowerShell" hint is suppressed once the
// user has explicitly chosen a shell.
func autoShellPrefer(prefer string) bool {
	p := strings.ToLower(strings.TrimSpace(prefer))
	return p == "" || p == "auto"
}

// MCPStartupNotice formats the warning shown when configured MCP servers failed
// to connect, naming the first few; ok is false when none failed.
func MCPStartupNotice(failures []plugin.Failure) (text, detail string, ok bool) {
	if len(failures) == 0 {
		return "", "", false
	}
	names := make([]string, 0, min(len(failures), 3))
	details := make([]string, 0, len(failures))
	for i, f := range failures {
		if i >= 3 {
			continue
		}
		names = append(names, f.Name)
	}
	for _, f := range failures {
		line := f.Name
		if strings.TrimSpace(f.Error) != "" {
			line += ": " + strings.TrimSpace(f.Error)
		}
		details = append(details, line)
	}
	more := ""
	if len(failures) > len(names) {
		more = fmt.Sprintf(" (+%d more)", len(failures)-len(names))
	}
	return "Some MCP servers failed to start; run /mcp for details.", fmt.Sprintf("%d MCP server(s) failed to start: %s%s\n%s",
		len(failures), strings.Join(names, ", "), more, strings.Join(details, "\n")), true
}

func providerNames(cfg *config.Config) string {
	names := make([]string, len(cfg.Providers))
	for i, p := range cfg.Providers {
		names[i] = p.Name
	}
	return strings.Join(names, "/")
}

// loadRulesSection assembles the path-scoped rules section for a workspace.
func loadRulesSection(root string) (string, []string) {
	loaded, warnings, err := rules.Load(rules.Options{
		ProjectRoot: root,
		UserRoot:    filepath.Join(filepath.Dir(config.UserConfigPath()), "rules"),
	})
	if err != nil || len(loaded) == 0 {
		return "", warnings
	}
	section, _, truncated := rules.Assemble(loaded, workspaceFileInventory(root))
	if truncated {
		warnings = append(warnings, fmt.Sprintf("rules: section truncated at %d bytes", rules.MaxSectionBytes))
	}
	return section, warnings
}

// workspaceFileInventory lists workspace-relative paths for rule matching. The
// walk is bounded: rules care which extensions and directories a project uses,
// not about every file inside it.
func workspaceFileInventory(root string) []string {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if len(out) >= 4000 {
			return fs.SkipAll
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "vendor", "dist", "build", ".next", "target":
				return fs.SkipDir
			}
			return nil
		}
		if rel, relErr := filepath.Rel(root, path); relErr == nil {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

// collabDisabledSkillNames returns the user-disabled skill names. tl1741：跨
// 会话协作撤开关后工具/技能无条件注册，协作秘书协议不再需要 experiment-off
// 隐藏分支（原「开关关时隐藏 collab-secretary」分支删除）。
func collabDisabledSkillNames(cfg *config.Config) []string {
	return cfg.DisabledSkillNames()
}

// featureGatedBuiltinNames hides shipped built-ins whose feature switch is off
// (task 632; tl2626 flips the default to ON — nil means the built-in ships,
// only an explicit false keeps the recorded rollback posture). Unlike
// DisabledNames this never touches a user-authored skill sharing the name, so
// the off state keeps every existing surface — index, run_skill, task
// profile= — byte-identical. The allSkillStore inventory keeps listing gated
// built-ins: they exist in code, the switch only gates dispatch.
func featureGatedBuiltinNames(cfg *config.Config) []string {
	if cfg.GeneralPurposeSubagentEnabled() {
		return nil
	}
	return []string{skill.GeneralPurposeProfileName}
}

// tl1741：sessionCollabEnabled 门随撤开关删除——跨会话协作无条件启用
// （工具注册/prompt 段/信件泵不再读任何开关）。

// highSpeedModelsFromConfig arms the high-speed model lane only when the
// experiment is on (task 318.1). Off — the default — ignores the configured
// list entirely, so exec-speed injection stays dormant no matter what the
// provider entry declares.
func highSpeedModelsFromConfig(cfg *config.Config, models []string) []string {
	if cfg == nil || !cfg.Agent.ExperimentalHighSpeedModel {
		return nil
	}
	return models
}

// compactModelDestinationFromConfig resolves the tl2002 cold-compaction
// target: the always-on "provider/model" preference value, empty when unset
// (the agent then keeps the conversation model everywhere).
func compactModelDestinationFromConfig(cfg *config.Config) string {
	return cfg.CompactModelLive()
}

// compactModelPricingFromConfig prices the cold-compaction target's usage
// events from the same provider entry that resolves the ref. A nil result
// (ref unset or unknown to the provider table) keeps the events unpriced —
// the agent-side fallback logs and serves summaries with the conversation
// model either way.
func compactModelPricingFromConfig(cfg *config.Config) *provider.Pricing {
	ref := cfg.CompactModelLive()
	if ref == "" {
		return nil
	}
	if entry, ok := cfg.ResolveModel(ref); ok {
		return entry.Price
	}
	return nil
}

// HighSpeedModelsFor is the exported face of highSpeedModelsFromConfig for the
// desktop hot model switch (task 602): the fast path derives the same
// allowlist a rebuild would fold into agent.Options.HighSpeedModels.
func HighSpeedModelsFor(cfg *config.Config, models []string) []string {
	return highSpeedModelsFromConfig(cfg, models)
}

// sessionCollabIndexBlock is the system-prompt section that teaches the model
// the directory exists and what it is called in Chinese. Without it, a user
// saying 「通讯录」 gets "no such tool" even when every tool is registered.
func sessionCollabIndexBlock() string {
	return `# 通讯录 / contact directory

Multi-session collaboration is enabled. The contact directory (通讯录) is a
machine-wide list of every conversation session — global, each project, and
archive. Purpose is optional metadata; the title identifies the row.

Tools:
- list_addressable_sessions — list the directory (title, purpose, contact_id, topic_id).
  Newest first, limit (default 200). Live conversations only; pass archived=true for retired
  history. query filters by keyword (part of a name works). sent=true returns YOUR OWN
  outgoing log — check it after a batch dispatch to catch a misdirected send.
  include_stats=true adds per-row eventsBytes / turns / lastActivityAt (task 508): one call
  sizes sessions up for a rotation audit — primary event-log bytes only, sidecars excluded,
  still no transcript content.
- get_session_status(targets?) — check whether peers are busy before assigning work
  (running / queued / idle / unknown). No arguments sweeps every addressable session.
- talk_to_session(to, message, ...) — message another session. ` + "`to`" + ` accepts
  contact_id, topic_id, or the exact title. First contact mints a contact_id.
  wait=true (timeout_ms, default 30s max 120s) makes the same call wait for the
  reply; a ` + "`status=\"timeout\"`" + ` result is NOT a failure — do not retry.
- set_session_purpose(purpose, target?) — register a duty (own by default;
  pass target to register another session's). Later calls overwrite.
- rename_topic(topic_id | contact_id, title) — rename a session's display title
  (sidebar, search and the directory follow). Address it by id from the list
  tool above, never by the name you are about to change. A rename never alters
  the contact_id or topic_id, so existing references keep working — but update
  memories/documents that still quote the OLD title. (Older equivalent with a
  free-form target: rename_session(target, title).)
- read_session_tail(target, max_bytes?, mode?) — read another session's last
  10 KiB so you can judge its duty from what it actually did. mode=outline
  (tl1833) renders intent-summary lines instead of raw bytes — the same budget
  covers roughly 10x or more turns, so prefer it for a "what has this session
  been doing" check; default mode=full keeps raw transcript bytes.
- task_card(action: create|update|get|list, ...) — collaboration task cards,
  rendered in-chat via a ` + "```taskcard" + ` fence.
- create_collab_session(title, purpose, group?, group_id?) — create a session
  filed into a group (purpose required).

The user saying 「通讯录」, 「联系人」, 「找另一个会话」, or 「派给专家」 means these
tools. Prefer contact_id when you have one; the title is fine when you have not
met the conversation yet.`
}

// decisionPatternFilePath resolves the tl2136 solidified decision-patterns
// file path once at boot: config override wins, otherwise the default under
// the user memory dir. Empty when neither resolves (solidification then
// reports itself unavailable and the injection block renders nothing).
func decisionPatternFilePath(cfg *config.Config) string {
	if path := strings.TrimSpace(cfg.Agent.DecisionPatternFilePath); path != "" {
		return path
	}
	return config.DefaultDecisionPatternFilePath()
}

// applyPromptTailBlocks is the single tail-application point shared by the
// boot main path and the post-compaction memoryReload closure (tl1741/tl2136
// 同构硬要求：两条重组路径必须产出同构 system prompt，否则首次压缩即丢段).
// It keeps exactly one copy of each tail block across reuse generations
// (a pooled assembly's stored prompt already carries them — the store saves
// the final prompt).
//
// tl2136 剥离次序（关键）：决策模式块内容可漂移（用户编辑固化文件），只能
// 标签区域剥离，且它被追加后不再是 collab 段的精确后缀匹配形态——所以必须
// 先剥 collab（此刻它仍是 prompt 尾巴，tl1859 精确 TrimSuffix 命中）、再剥
// 旧 decision 块、追加新 decision 块，最后走 collab 的 strip+append 收尾
// （此刻其 strip 为 no-op）。次序颠倒会让 collab 的精确后缀剥离失配，
// 每次重组多一份 collab 段。
func applyPromptTailBlocks(prompt string, dp agent.DecisionPatternsSystemOptions) string {
	prompt = strings.TrimSuffix(prompt, "\n\n"+sessionCollabIndexBlock())
	prompt = agent.ApplyDecisionPatternsBlock(prompt, dp)
	return applySessionCollabIndexBlock(prompt)
}

// applySessionCollabIndexBlock keeps exactly one copy of the collab index
// block at the tail of the prompt: an older copy (a pooled assembly's stored
// prompt already carries the block — the store saves the final prompt) is
// stripped before the fresh one is appended, so reuse generations do not
// accumulate duplicates. tl1859（撞面修复）：strip 旧段再追加的幂等化先例；
// 冷建输入无旧段，行为与裸追加逐字节等价。tl2136 起由 applyPromptTailBlocks
// 作为最后一步调用（boot 主路径与 memoryReload 两处组装点共用）。
func applySessionCollabIndexBlock(prompt string) string {
	prompt = strings.TrimSuffix(prompt, "\n\n"+sessionCollabIndexBlock())
	if strings.TrimSpace(prompt) == "" {
		return sessionCollabIndexBlock()
	}
	return prompt + "\n\n" + sessionCollabIndexBlock()
}
