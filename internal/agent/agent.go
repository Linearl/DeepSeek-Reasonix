package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"mvdan.cc/sh/v3/syntax"

	"reasonix/internal/ablation"
	"reasonix/internal/capability"
	"reasonix/internal/checkpoint"
	"reasonix/internal/diff"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/extension/dispatch"
	"reasonix/internal/hook"
	"reasonix/internal/i18n"
	"reasonix/internal/imageinput"
	"reasonix/internal/instruction"
	"reasonix/internal/jobs"
	"reasonix/internal/mcpinteraction"
	"reasonix/internal/memory"
	"reasonix/internal/nilutil"
	"reasonix/internal/plancontract"
	"reasonix/internal/planmode"
	"reasonix/internal/provider"
	"reasonix/internal/runtimepolicy"
	"reasonix/internal/sandbox"
	"reasonix/internal/secrets"
	"reasonix/internal/sessiontemp"
	"reasonix/internal/shellparse"
	"reasonix/internal/subagentmailbox"
	"reasonix/internal/taskcontract"
	"reasonix/internal/tool"
	"reasonix/internal/workspacelease"
)

// tl1561 分层截断阈值（用户拍板定稿：关键 100K / 常规 40K / 流式 8K）。RawContent
// retains the complete local result for explicit session-scoped paging, and a
// truncated marker points at the archived original file.
//
// 三档映射依据（报告「竞品对照-工具返回截断处理-tl1561参考-20261111」+ 本仓通道现实）：
//   - 关键（criticalToolOutputBytes）：返回即任务对象本身，截断后模型大概率需要
//     全文——read_file（文件内容）、web_fetch（抓取内容）、use_capability
//     （capability 执行结果，tl 现场 heartbeat_task_list 78KB 即经此调用）、
//     heartbeat_task_list（任务列表直调形态）。
//   - 流式（streamingToolOutputBytes）：后台任务的增量轮询输出（bash_output）——
//     旧增量已被上次轮询消费，单帧恢复价值低，对齐 OpenClaw 的
//     LIVE_EXEC_OUTPUT_MAX_CHARS=8000。
//   - 常规（regularToolOutputBytes）：其余全部工具（bash/grep/ls/task/…），
//     过程性输出从预览即可判断下一步；默认档 fail-safe——新工具不意外放大。
const (
	criticalToolOutputBytes  = 100 * 1024
	regularToolOutputBytes   = 40 * 1024
	streamingToolOutputBytes = 8 * 1024
)

// toolOutputBudgetBytes resolves the provider-visible truncation budget for one
// tool result. Critical tools keep byte-identical far larger payloads; the
// streaming poller keeps each incremental frame small; everything else is the
// regular tier.
func toolOutputBudgetBytes(toolName string) int {
	switch toolName {
	case "read_file", "web_fetch", "use_capability", "heartbeat_task_list":
		return criticalToolOutputBytes
	case "bash_output":
		return streamingToolOutputBytes
	default:
		return regularToolOutputBytes
	}
}

// maxToolOutputBytes is the widest budget any single tool result may occupy
// after tiering (the critical tier). Upstream safety bounds that only need one
// number — history-write capping, cache-contract assertions — use it as the
// global upper bound; per-tool budgeting goes through toolOutputBudgetBytes.
const maxToolOutputBytes = criticalToolOutputBytes

var deprecatedContextRetentionWarning sync.Once

const maxEmptyFinalBlocks = 3

// maxReadinessAdvisories bounds how many times an unattended run is restarted
// with the same unmet readiness contract. Two attempts let the model actually
// close a gap it merely forgot to cite; beyond that the gap is real and the run
// should stop rather than loop.
const maxReadinessAdvisories = 2

// maxAutopilotGraceTurns bounds how many grace-round pauses an unattended run
// converts into another round. A grace pause exists to ask a human whether to
// keep going; autopilot has no human, so it answers "yes" - but only a few times,
// because a run that lands here repeatedly is not making progress.
const maxAutopilotGraceTurns = 3

// maxStreamRecoveries is the number of body-phase stream retries after the
// initial sampling attempt (Pi-style default: 1 + 3 = 4 attempts total).
const maxStreamRecoveries = 3
const maxSamplingAttempts = maxStreamRecoveries + 1
const maxExecutorHandoffNudges = 1

// maxStalledIntentNudges bounds the "you announced the next step instead of
// taking it" repair to one nudge per run.
const maxStalledIntentNudges = 1

// maxStalledIntentNudgeHardCap is the absolute ceiling for the configurable
// stalled-intent nudge limit (task 117). Prevents a runaway loop when the
// user sets an unreasonably high value.
const maxStalledIntentNudgeHardCap = 3

// maxReadinessCatchUps is the default number of visible catch-up rounds an
// ordinary turn may spend on an unmet delivery contract before the host pauses
// it with the recovery card (task 117 P1). One round is enough to cite a gap
// the model forgot; the pause stays the fallback, not the exception.
const maxReadinessCatchUps = 1

// maxReadinessCatchUpHardCap is the absolute ceiling for the configurable
// catch-up limit (task 117 P1), matching maxReadinessAdvisories: past two
// attempts a still-unsatisfied contract is a real gap, not a citation miss.
const maxReadinessCatchUpHardCap = 2

// stalledIntentPhrases catch the shape where the model narrates the next step
// and stops. Only the answer tail is inspected: a final answer may legitimately
// quote such phrasing earlier in its text. (Task 1069: English entries keep the
// original tail-scan semantics; the Chinese entries below are sentence-scoped.)
var stalledIntentPhrases = []string{
	"i will now ", "i'll now ", "i am going to ", "next, i ", "next i ", "let me now ",
	"i will ", "i'll ", "about to ",
}

var stalledIntentVerbs = []string{
	"check", "run", "verify", "implement", "update", "fix", "edit", "add", "write",
	"test", "apply", "install", "review", "build", "patch", "investigate", "examine", "look",
}

// 任务 1069：中文会话的「宣布下一步就停」形状。英文侧只需短语+动词双命中，
// 中文里单字词（看/改/做/查）做 contains 必然误伤正常叙述，所以动词表只收
// 双字词；短语表收「未来时标记」——这些词单独出现（尤其在句首/句中转述）
// 不构成承诺，只有与双字动词落在同一句、且该句本身不带完成态/转述否定标记
// 时才算「承诺句」。承诺句必须落在答案尾部（最后一句），因为正文中部出现
// 再正常不过（复述计划、引用他人说法），只有收尾处的承诺句才说明模型把
// 「宣布」当成了「收工」。
var stalledIntentCNPromptPhrases = []string{
	"将", "要", "接下来", "现在", "先", "我来", "接着",
}

var stalledIntentCNVerbs = []string{
	"检查", "验证", "修复", "更新", "测试", "安装", "审查", "编写", "调整",
	"排查", "实现", "补充", "优化",
}

// stalledIntentCNNegations双向排除承诺句：完成态（这件事其实已经做完，
// 无需再做）+ 主语排除（「你需要…」是转述要求用户，不是模型自己的承诺）。
var stalledIntentCNNegations = []string{
	"已", "已经", "完成", "完毕", "不需要", "无需", "不必", "此前", "刚才",
	"你需要", "用户需",
}

// isStalledIntentCNSentence 判断单个中文句是否构成「承诺句」：未来时标记 ∧
// 双字动词 ∧ 否定排除，三条件必须同句成立。
func isStalledIntentCNSentence(sent string) bool {
	hasPhrase := false
	for _, phrase := range stalledIntentCNPromptPhrases {
		if strings.Contains(sent, phrase) {
			hasPhrase = true
			break
		}
	}
	if !hasPhrase {
		return false
	}
	hasVerb := false
	for _, verb := range stalledIntentCNVerbs {
		if strings.Contains(sent, verb) {
			hasVerb = true
			break
		}
	}
	if !hasVerb {
		return false
	}
	for _, neg := range stalledIntentCNNegations {
		if strings.Contains(sent, neg) {
			return false
		}
	}
	return true
}

// lastCNSentence 取尾部最后一个非空中文句（按 。！？\n 切分，任务 1069）。
func lastCNSentence(tail string) string {
	seps := strings.FieldsFunc(tail, func(r rune) bool {
		return r == '。' || r == '！' || r == '？' || r == '\n'
	})
	for i := len(seps) - 1; i >= 0; i-- {
		if s := strings.TrimSpace(seps[i]); s != "" {
			return s
		}
	}
	return ""
}

func shouldNudgeStalledIntent(text string) bool {
	tail := text
	if len(tail) > 400 {
		tail = tail[len(tail)-400:]
	}
	lower := strings.ToLower(tail)
	// 英文路径：保留原「短语 contains ∧ 动词 contains」双命中语义，不做同句
	// 切分（英文短语自带明确句法边界，误伤面已由历史行为实证收窄）。
	for _, phrase := range stalledIntentPhrases {
		if !strings.Contains(lower, phrase) {
			continue
		}
		for _, verb := range stalledIntentVerbs {
			if strings.Contains(lower, verb) {
				return true
			}
		}
	}
	// 中文路径（任务 1069）：承诺句必须落在尾部最后一句，句内三条件同句判定。
	return isStalledIntentCNSentence(lastCNSentence(tail))
}

func stalledIntentRetryMessage() string {
	return "[host] You described the next step instead of taking it. Do the work now with the " +
		"appropriate tools in this turn, then report what happened. If you are genuinely blocked, " +
		"say exactly what you need from the user."
}

// defaultReasoningByteLimit caps stored hidden reasoning for one stream.
// It does not cancel generation; official DeepSeek may emit up to 384K tokens.
const defaultReasoningByteLimit = 8 << 20

// DeliveryRuntimeMarker is the delivery-mode contract block appended to user
// turns (withTurnPreferences). Exported as the single source of truth for the
// byte-exact suffix strip in preview derivation and for cross-package tests;
// its text is cache-frozen — changing it breaks steer replay matching and the
// prefix stability of every live delivery session.
const DeliveryRuntimeMarker = `<delivery-runtime>
This session is in delivery-first mode. Before any state-changing tool call,
establish concrete, verifiable acceptance criteria with todo_write. After the
change, inspect the result, run relevant verification, and sign off each step
with complete_step citing the successful verification command. The host enforces
these gates and will reject mutation or finalization when evidence is missing.
</delivery-runtime>`

// Renderer redraws the assistant's final-answer text as styled output. It is
// applied only after a turn's text stream completes, so the user sees raw
// markdown stream live, then a single redraw replaces it with formatted
// output. The renderer is intentionally interface-shaped so the agent stays
// independent of the cli's markdown library choice. Consumed by TextSink.
type Renderer interface {
	Render(text string) string
}

// Asker puts structured multiple-choice questions to the user and blocks for the
// answers. The agent consults it for the `ask` tool. It is interface-shaped so
// the agent stays independent of the frontend; a nil asker means no interactive
// user (headless runs), where `ask` returns a "decide for yourself" result. The
// interactive frontends wire the controller in as the Asker.
type Asker interface {
	Ask(ctx context.Context, questions []event.AskQuestion) ([]event.AskAnswer, error)
}

// callContextKey carries the executing tool call's identity into Execute.
type callContextKey struct{}
type parentSessionContextKey struct{}
type subagentDepthContextKey struct{}
type userImagesContextKey struct{}

type userAudioContextKey struct{}

type userVideoContextKey struct{}

// callContext is the per-call context a tool can read. parentID is the call being
// executed and sink is the agent's event sink (the `task` tool uses both to nest
// a sub-agent's events under this call); asker lets the `ask` tool reach the user.
type callContext struct {
	parentID string
	sink     event.Sink
	asker    Asker
	planMode bool
}

// withCallContext stamps ctx with the executing call's ID, the agent's sink, and
// the asker. executeOne sets this before every Execute; `task` reads it (via
// CallContext) to nest sub-agent events, and `ask` reads the asker to prompt.
// The plan-mode flag is mirrored onto the leaf planmode key so tools that must
// not import this package (for example internal/tool/builtin) can still read it.
func withCallContext(ctx context.Context, parentID string, sink event.Sink, asker Asker, planMode bool) context.Context {
	ctx = planmode.WithActive(ctx, planMode)
	return context.WithValue(ctx, callContextKey{}, callContext{parentID: parentID, sink: sink, asker: asker, planMode: planMode})
}

// WithToolCallContext stamps ctx as a host-initiated top-level tool call.
// Normal model-selected tools receive this context from executeOne; controller
// entry points that deliberately invoke the same tool machinery (for example a
// user typing /<subagent-skill>) use this exported wrapper so nested sub-agent
// activity still reaches the parent event stream and plan-mode policy remains
// visible to the invoked runner.
func WithToolCallContext(ctx context.Context, parentID string, sink event.Sink, asker Asker, planMode bool) context.Context {
	return withCallContext(ctx, parentID, sink, asker, planMode)
}

// CallContext returns the executing call's ID, the agent's sink, and the asker,
// if the context was set by an agent's executeOne. ok is false for a plain
// context (headless tool tests, calls made outside the run loop).
func CallContext(ctx context.Context) (parentID string, sink event.Sink, asker Asker, ok bool) {
	cc, ok := ctx.Value(callContextKey{}).(callContext)
	if !ok {
		return "", nil, nil, false
	}
	return cc.parentID, cc.sink, cc.asker, true
}

// PlanModeFromContext reports whether the tool call is executing during the
// plan-first workflow. Tools may use it for phase-specific behavior, but it is
// not a permission or read-only boundary.
func PlanModeFromContext(ctx context.Context) bool {
	cc, ok := ctx.Value(callContextKey{}).(callContext)
	return ok && cc.planMode
}

// withAgentContext establishes the agent-owned workflow capabilities for a
// model round and for tool availability checks. Missing capabilities shadow
// inherited values so child agents cannot reach parent Goal, Jobs, or memory
// state accidentally.
func (a *Agent) withAgentContext(ctx context.Context) context.Context {
	if a == nil {
		return ctx
	}
	if a.svc.jobs != nil {
		ctx = jobs.WithManager(ctx, a.svc.jobs)
	} else {
		ctx = jobs.WithoutManager(ctx)
	}
	if a.svc.memQueue != nil {
		ctx = memory.WithQueue(ctx, a.svc.memQueue)
	} else {
		ctx = memory.WithoutQueue(ctx)
	}
	return planmode.WithActive(ctx, a.planMode.Load())
}

// WithParentSession stamps the active parent session ID onto a turn context so
// persisted sub-agents can record and enforce their owning conversation.
func WithParentSession(ctx context.Context, parentSession string) context.Context {
	return context.WithValue(ctx, parentSessionContextKey{}, strings.TrimSpace(parentSession))
}

// askRoundContextKey 承载本 turn 的 ask 轮次计数器（任务 1084）。计数器为
// *int，跨多次 Execute 共享；Run 入口注入，turn 结束随 ctx 丢弃。
type askRoundContextKey struct{}

// WithAskRoundCounter 注入本 turn 的 ask 轮次计数器（任务 1084）。nil 或
// 非 *int 时 Execute 不做轮次检查（向后兼容）。
func WithAskRoundCounter(ctx context.Context, counter *int) context.Context {
	return context.WithValue(ctx, askRoundContextKey{}, counter)
}

// AskRoundCounterFromContext 取回本 turn 的 ask 轮次计数器。
func AskRoundCounterFromContext(ctx context.Context) *int {
	counter, _ := ctx.Value(askRoundContextKey{}).(*int)
	return counter
}

// ParentSession returns the active parent session ID carried by a turn context.
func ParentSession(ctx context.Context) string {
	parentSession, _ := ctx.Value(parentSessionContextKey{}).(string)
	return strings.TrimSpace(parentSession)
}

// WithSubagentDepth carries the current subagent depth through nested tool calls.
// The root agent runs at depth 0; each spawned subagent increments by one.
func WithSubagentDepth(ctx context.Context, depth int) context.Context {
	if depth < 0 {
		depth = 0
	}
	// Mirror the depth into the hook package so `applies_to: main` hooks skip
	// delegated runs. A broad hook that blocks every tool must not be able to
	// freeze a sub-agent's entire tool surface (whole-domain declaration defect).
	ctx = hook.WithSubagentContext(ctx, depth > 0)
	return context.WithValue(ctx, subagentDepthContextKey{}, depth)
}

// SubagentDepth returns the current subagent depth carried by a turn context.
func SubagentDepth(ctx context.Context) int {
	depth, _ := ctx.Value(subagentDepthContextKey{}).(int)
	if depth < 0 {
		return 0
	}
	return depth
}

// WithUserImages carries the data URLs of images the user attached to this turn,
// resolved by the controller (which owns attachments) since the agent must not
// depend on it. Run embeds them on the user message; the provider sends them only
// when the model is vision-capable.
func WithUserImages(ctx context.Context, images []string) context.Context {
	return context.WithValue(ctx, userImagesContextKey{}, images)
}

func userImages(ctx context.Context) []string {
	images, _ := ctx.Value(userImagesContextKey{}).([]string)
	return images
}

// WithUserAudio carries the inline audio data URLs the user attached to this
// turn (task 1008). Same contract as WithUserImages: the controller resolves
// and capability-gates them; the agent just embeds them on the user message
// and the provider decides the wire shape.
func WithUserAudio(ctx context.Context, audio []string) context.Context {
	return context.WithValue(ctx, userAudioContextKey{}, audio)
}

func userAudio(ctx context.Context) []string {
	audio, _ := ctx.Value(userAudioContextKey{}).([]string)
	return audio
}

// WithUserVideo carries the inline video data URLs the user attached to this
// turn (tl1767). Same contract as WithUserAudio: the controller resolves and
// capability-gates them; the agent just embeds them on the user message and
// the provider decides the wire shape (including the fail-closed textify for
// protocols without a video part).
func WithUserVideo(ctx context.Context, video []string) context.Context {
	return context.WithValue(ctx, userVideoContextKey{}, video)
}

func userVideo(ctx context.Context) []string {
	video, _ := ctx.Value(userVideoContextKey{}).([]string)
	return video
}

// Gate decides, per tool call, whether it may run. The agent consults it at
// execute time after any explicit planning-phase opt-out. It is interface-shaped so the agent
// stays independent of the permission package and of how "ask" is resolved
// (silently in headless runs, interactively in the chat TUI). A nil gate means
// no gating — every call runs, preserving behaviour for callers that don't wire
// one in. reason is fed back to the model when allow is false; a non-nil err
// (e.g. ctx cancelled awaiting approval) is treated as a block for that call.
type Gate interface {
	Check(ctx context.Context, toolName string, args json.RawMessage, readOnly bool) (allow bool, reason string, err error)
}

// ExplicitDenyGate exposes the only global permission decision that applies to
// an already-authorized MCP server. Installing or approving a server is the
// user's authorization boundary; ordinary ask/fallback posture must not add a
// second per-call prompt, while explicit deny rules remain authoritative.
type ExplicitDenyGate interface {
	ExplicitlyDenies(toolName string, args json.RawMessage) bool
}

const PlanModeReadOnlyCommandApprovalTool = "plan_mode_read_only_command"

// PlanModeReadOnlyTrustRequest describes a bash command that is safe enough to
// ask the user to accept as read-only during planning. Command is the concrete
// attempted command and Prefix is the reusable prefix to trust.
type PlanModeReadOnlyTrustRequest struct {
	ToolName string
	Command  string
	Prefix   string
	Args     json.RawMessage
}

// PlanModeReadOnlyTrustGate is the legacy Plan bash trust bridge. It remains in
// the internal API for controller compatibility, but ordinary Plan execution no
// longer invokes it; bash calls use the normal permission gate.
type PlanModeReadOnlyTrustGate interface {
	CheckPlanModeReadOnlyTrust(ctx context.Context, req PlanModeReadOnlyTrustRequest) (allow bool, reason string, err error)
}

const DefaultMaxSubagentDepth = 2

// NormalizeMaxSubagentDepth applies the public config contract: values below 1
// preserve the old single-delegation boundary.
func NormalizeMaxSubagentDepth(depth int) int {
	if depth < 1 {
		return 1
	}
	return depth
}

// ToolHooks fires user-configured shell hooks around each tool call. PreToolUse
// runs before the call and may block it (block=true; message is the reason fed
// back to the model); PostToolUse runs after and only surfaces output to the
// user (it can't block). It is interface-shaped so the agent stays independent
// of the hook package — a nil hooks field disables hook firing entirely.
type ToolHooks interface {
	PreToolUse(ctx context.Context, name string, args json.RawMessage) (block bool, message string)
	PostToolUse(ctx context.Context, name string, args json.RawMessage, result string)
	PostToolUseFailure(ctx context.Context, name string, args json.RawMessage, result string, err error)
	// PostLLMCall fires after each model turn completes (streaming finishes)
	// but before reasoning_content is stored. It returns the (possibly
	// translated) reasoning string — the original when no hook is configured.
	// HasPostLLMCall reports whether such a hook exists, so the agent keeps
	// streaming reasoning live when none is wired up.
	PostLLMCall(ctx context.Context, reasoning string, turn int) string
	HasPostLLMCall() bool
	// SubagentStop fires when a `task` sub-agent finishes (foreground). PreCompact
	// fires just before a compaction pass and returns extra summary guidance (its
	// hooks' stdout) to fold into the summary prompt; "" when no hook contributes.
	SubagentStop(ctx context.Context, last string)
	PreCompact(ctx context.Context, trigger string) string
}

// Agent drives a single task: a Provider, a tool Registry, and a Session wired
// into the main loop.
type Agent struct {
	imageInput agentImageInput
	agentConfig
	// reads groups the run-scoped read registry and its generation: both are
	// replaced at each run start so cursors from an earlier run never continue.
	reads      readState
	stragglers runStragglers
	// softBudgetMutationSeen records that this session ever produced (or
	// tried to produce) a write (task 240, direction 1): once an
	// implementation session has written, later read-only-looking turns must
	// not be nudged as "read-only planning/analysis" — the per-turn ledger
	// resets between turns, so receipts alone forget the implementation
	// work. Session-lived runtime state, deliberately not on the frozen
	// agentConfig (guarded by TestAgentConfigIsNeverAssignedAfterConstruction).
	softBudgetMutationSeen bool
	// turnTimedOutPendingContinue marks a Run that ended on a deadline so the
	// NEXT turn can log recovery-timeout-continued when it starts (task 406):
	// a session that timed out and kept going must be distinguishable in logs
	// from one stuck on the recovery fence. Log-only state, deliberately not on
	// the frozen agentConfig; no decision reads it.
	turnTimedOutPendingContinue bool
	// toolStats accumulates per-tool call/error counters for the session
	// sidecar (task 227 phase 1: observe only; aggregate counts, no args).
	// toolStatsMu guards it: record runs on parallel tool goroutines.
	toolStats   *toolErrorStats
	toolStatsMu sync.Mutex
	// Task 801 decision-pattern extraction runtime state: the turn-interval
	// fallback counter, and a re-entrancy flag so a compact trigger and a
	// fallback trigger landing together run one extraction, not two. The flag
	// is cleared in maybeExtractDecisionPatterns' goroutine defer.
	decisionMu      sync.Mutex
	decisionTurns   int
	decisionRunning bool
	// zeroSummaryOverride (tl1691) pins the zero-summary lane for tests and
	// harnesses: nil defers to the live config read, a value forces the lane
	// regardless of the user config file, so compaction tests stay hermetic.
	zeroSummaryOverride *bool
	// svc are the collaborators this agent talks to; see services.go.
	svc agentServices
	// sess is the state one conversation owns; SetSession restarts it. See
	// sessionstate.go.
	sess sessionRuntime
	// executorHandoffGuard is enabled by Coordinator only for the executor agent.
	executorHandoffGuard bool
	responseLanguage     atomic.Value // string: auto|zh|en
	reasoningLanguage    atomic.Value // string: auto|zh|en
	sessionEffort        sessionEffortOverride
	// sessionModel holds the per-request model destination override (task 148,
	// model_override.go): *sessionModelOverride when armed, nil otherwise.
	sessionModel atomic.Value
	// compactModelDestination caches the resolved task-707 compaction
	// destination (compact_model.go): *summaryDestination after the first
	// successful resolve of Options.CompactModel, nil until then (failed
	// resolves are not cached — each summary retries the seam).
	compactModelDestination atomic.Value
	// compactModelAuthBlocked latches a key rejection on the armed compact
	// model (tl1083 §5.2): once set, every summary serves from the
	// conversation destination instead of re-walking the backoff ladder
	// against a dead key. Cleared by the next agent rebuild — a settings
	// change, the same lifecycle the destination cache assumes.
	compactModelAuthBlocked atomic.Bool

	requireVisibleFinal bool // internal callers require final Content
	continuationPolicy  ContinuationPolicy
	// standardContinuation (task 1070) arms the Standard-flow continuation
	// total gate: runs tagged ContinuationStandardFlow then reach the bounded
	// host-continuation helpers (executor-handoff nudge, Standard todo
	// continuation, stalled-intent repair, todo-progress nudge). Lab switch
	// standard_continuation, default off; boot snapshot. ExplicitFlow runs are
	// unaffected either way.
	standardContinuation bool
	// stalledIntentNudge enables the stalled-intent repair outside
	// ContinuationExplicitFlow (task 117). stalledIntentNudgeLimit bounds it.
	stalledIntentNudge      bool
	stalledIntentNudgeLimit int
	// readinessCatchUp lets an ordinary (non-autopilot) turn cite missing
	// delivery evidence in a visible round before the host pauses it with the
	// recovery card (task 117 P1). Off by default; readinessCatchUpLimit bounds
	// the rounds per run.
	readinessCatchUp      bool
	readinessCatchUpLimit int
	// toolFloodLimit (task 243 A1) enables the per-turn tool-call cap in
	// executeBatch — experimental_tool_flood_limit, default off (fork rule 2).
	toolFloodLimit bool
	// streamRetryBudget (task 243 A4) is the kind-aware bounded budget for
	// provider stream retries: 4xx terminal by matrix, transient kinds
	// consume a sliding 8/15min window. Constructed in New; nil fails closed.
	// Task 845: rate-limit kinds are exempt (the 429 queue lane is bounded by
	// retryWaitBudget/retryQueueMax instead of the cross-turn window).
	streamRetryBudget *RetryBudget
	// Task 845 retry knobs (see the Options comment); zero values fall back
	// to the package defaults inside sampling_recovery.go.
	retryWaitBudget   time.Duration
	retryQueueMax     int
	quotaWaitBudget   time.Duration
	quotaWaitInterval time.Duration
	// Task 202: when set, the engine appends batch collaboration status
	// events (turn start/end, tool failures, commits) to the shared stream
	// file. Empty keeps the engine fully silent.
	collabStatusPath string
	// planResearchGate requires a read-only investigation before a plan-mode
	// turn presents a plan (task 118). Off by default; planResearchGateLimit
	// bounds the asks per run.
	planResearchGate      bool
	planResearchGateLimit int

	// unwrittenResolve is the resolve watermark a failed state write still owes.
	// It outlives the conversation, which is why it is not in sessionRuntime.
	unwrittenResolve unwrittenResolve
	// compactionLive (任务 556) meters the in-flight compaction pass so the
	// frontend sees live tokens/throughput instead of a static placeholder.
	// Active only between the CompactionStarted emit and the pass's deferred
	// stop; see compact_live.go. Zero value is ready.
	compactionLive compactionLiveMeter
	// lastExplicitFoldAt is when the model last folded the context on its own. A
	// fold rewrites the prompt prefix, so it invalidates the cache for every later
	// turn; the interval keeps a model from folding its way through a session
	// (task 60, point 2). Zero means it has not folded yet.
	lastExplicitFoldAt atomic.Int64
	// tl1397: ranges 小段增量折叠的会话内序号(第几次 ranges 折叠,0 = 还没折
	// 过)。观测面预留(用户三约束③「压缩频次×缓存抖动」联合观测的频次半边):
	// 内存态,重启归零,只作观测不作决策。
	rangesFoldIndex atomic.Int64
	// lastRangesFoldAt 是上一次 ranges 折叠的时间(UnixNano;0 = 没折过),
	// 与 rangesFoldIndex 一起构成联合观测的间隔读数。内存态,同上。
	lastRangesFoldAt atomic.Int64
	// rangesSwitchCached/Until 是 ranges 实验开关的活读缓存(TTL 见
	// rangesSwitchCacheTTL):armed 检查挂在每轮低于触发线的 Prepare 上,
	// 不能每轮都走一次配置读取;缓存让改动在 ≤TTL 内生效(重启会话立即可见)。
	rangesSwitchCached atomic.Bool
	rangesSwitchUntil  atomic.Int64
	// tl1992 (E3/E10/E11): 合并式征询冷却与内部 turn 标记(内存态,重启即复位):
	//   rangesVetoCooldownLeft: 模型拒绝(KEEP)或连续不规范输出后的剩余冷却轮数
	//     (默认 3 轮,配置键 ranges_veto_cooldown_turns);
	//   rangesVetoRejections: 累计拒绝次数(veto-rejected 打点的冷却计数);
	//   rangesInternalTurn: 追加式合并征询在途标记(E3 系统内部 turn 语义)。
	rangesVetoCooldownLeft atomic.Int64
	rangesVetoRejections   atomic.Int64
	rangesInternalTurn     atomic.Bool
	// tl2045: 回合尾部 gap fold 的两个内存标志(重启归零)。
	//   rangesGapFolding — gap fold 全程持有 compactionRunMu 期间的在飞标记;
	//     请求路径读到它且视图低于全量触发线时直接用当前视图发请求(消息先到
	//     不等折叠),不排队等锁。它刻意**不**抬 maintaining——任务920 的三族
	//     消费方(控制器准入 park / 写入漏斗 await / steer 注入门)对
	//     maintaining 的语义都是「等它 settle」,而 gap fold 是可让路的空闲
	//     工作,等待者一律放行;单飞由 compactionRunMu.TryLock 承担。
	//   rangesGapFoldInstalledAt — 最近一次 gap fold 安装时刻(UnixNano),下一
	//     回合 start 消费出「相对下一回合 start 的时延」计价读数(验收⑤)。
	rangesGapFolding         atomic.Bool
	rangesGapFoldInstalledAt atomic.Int64
	// tl1419: 模型驱动 ranges 折叠(model_ranges 触发源)在洪水闸滑动窗口
	// 内的安装时刻表(UnixNano)。窗口参数与上限由配置活读
	// (config.ModelRangesFoldWindowLive);并发安全由 compactionRunMu 承担
	// (每个折叠事务全程持有它)。只记安装、不记拒约——洪水闸防的是「安装
	// 抖前缀缓存」,失败的尝试不改缓存面。内存态,重启归零,同上。
	modelRangesFoldTimes []int64
	// lastCurateAt is when the model last ran the fine-grained curate_context
	// pass (tl1378 增量1). A curate also rewrites part of the prefix, so it
	// carries its own lighter rate limit (minCurateInterval) instead of
	// sharing the fold cooldown it exists to complement. Zero means no curation
	// has run yet.
	lastCurateAt atomic.Int64
	// reviewHintBatches counts tool batches since the last review hint (tl1378
	// 增量2); reviewHintTokenWatermark is the estimated visible context at the
	// last hint (0 = never hinted). In-memory only: the hint is advisory, so a
	// restart simply re-arms it from zero.
	reviewHintBatches        atomic.Int64
	reviewHintTokenWatermark atomic.Int64

	// planMode enables planning workflow instructions and explicit phase opt-outs.
	// It does not replace the permission or sandbox boundary. The system prompt and
	// tool list never change with the toggle, preserving the provider-cache prefix.
	planMode atomic.Bool

	// readOnlyExecution is a construction-time defense for planner/research
	// agents. Unlike planMode it is not a collaboration toggle: it remains on
	// for the agent's lifetime and validates proxy calls after resolution.
	readOnlyExecution bool

	// mutationDependencyBarrier records the first durable-state write that
	// failed or was blocked in the current provider tool batch. executeOne
	// re-checks it after proxy resolution so use_capability cannot bypass the
	// barrier by advertising schema-level ReadOnly()==true. The pointed-to
	// cause is immutable and contains no arguments, paths, or remote addresses.
	mutationDependencyBarrier atomic.Pointer[mutationBarrierCause]

	// plannerMCPExecution relaxes the strict read-only MCP boundary for the
	// two-model Planner only: authorized, non-destructive MCP targets may run
	// through use_capability even without readOnlyHint. Ordinary writers, bash,
	// and destructive MCP stay blocked. Strict read-only sub-agents leave this
	// false and still require readOnlyHint.
	plannerMCPExecution bool

	// recovery is who this agent is to the shared gate above.
	recovery recoveryIdentity

	// writeWorkspaceRoot is the workspace used to normalize parent write
	// reservations when writeScheduler is set.

	// steerQueue holds mid-turn guidance admitted while the agent is running.
	// Entries keep a durable inbox item ID plus a loader so full bodies are not
	// retained in the agent heap beyond need. Cache miss for the next API call
	// is unavoidable but limited to one call — the prefix stays stable otherwise.
	steerMu        sync.Mutex
	steerQueue     []steerEntry
	steerConsumed  bool
	steerUnapplied bool
	// steerRunActive is true while Run is executing. Steer only queues while
	// it is set; once the turn's exit flush has drained the queue, later
	// steers are rejected so the caller can deliver them as a regular turn
	// instead of leaving them in a queue no loop will ever consume.
	steerRunActive bool
	// toolRoundGap fires at the tool-round gap (任务461-P9: 工具执行完成→结果
	// 回灌) — the one moment durable queued guidance can be pulled into the
	// turn without interrupting a running tool. The host registers it
	// (SetToolRoundGapHook) to extend the guidance injection point from the
	// turn boundary to every round gap; nil = no host hook (no extra work).
	toolRoundGap func()
	// compactionSettled (任务920 压缩单飞门) fires on the agent goroutine right
	// after a real maintenance transaction releases its single-flight slot
	// (deferred clear covers every exit: prune-only, fold ladder, rescue,
	// failure, panic). The host controller uses it to release turns parked
	// behind the in-flight compaction gate. Bind-time only, same discipline
	// as toolRoundGap: nil = no host hook.
	compactionSettled func()
	// hostStateRebuild (tl-1194 压缩后宿主状态刷新) fires on the agent goroutine
	// inside endMaintenance, immediately BEFORE compactionSettled, from the same
	// deferred single-flight release — so every maintenance exit (prune-only,
	// fold ladder, rescue, failure, panic) refreshes host-owned state (memory
	// region, live snapshot) and parked turns are only released after the
	// refresh has landed. Bind-time only, same nil discipline as
	// compactionSettled: nil = no host hook.
	hostStateRebuild func()
	// unappliedSteerDock (tl1357b) fires for guidance recorded unapplied with
	// NO durable inbox row behind it (empty itemID faces: the in-memory Steer
	// fallback, flushSteerQueue legacy entries). The host controller docks a
	// manifest row so the guidance survives a process exit as retrievable,
	// resendable work instead of dying with the transcript archive. Bind-time
	// only, same nil discipline as the other hooks.
	unappliedSteerDock func(text string)
	// maintaining (任务920) counts real maintenance transactions in flight —
	// set once prepareOnce commits past the below-trigger fast path, cleared
	// on return. Fast paths (below trigger, blocked/stuck views) never touch
	// it, so ordinary sampling rounds carry zero gate cost (验收②).
	maintaining atomic.Int32
	// compactionWakeMu guards compactionWake, the channel closed on the next
	// maintenance release. tl1669 (同步 await 压缩执行模型): writers waiting
	// for an in-flight compaction park on it instead of polling, so a turn
	// resumes the moment the pass settles (US1: 压缩完成后自动继续).
	compactionWakeMu sync.Mutex
	compactionWake   chan struct{}

	// feedbackNudgeTurn counts Run entries (user message rounds) and
	// feedbackNudgeLastTurn stores the round of the last task-172 nudge
	// injection (0 = never nudged). Session-lived cooldown state for the
	// shared T1/T2 throttle; atomics because Steer and Run race on it.
	feedbackNudgeTurn     atomic.Int64
	feedbackNudgeLastTurn atomic.Int64

	// task is the state shared by every Run continuing one delivery scope: the
	// receipt ledger complete_step validates citations against, the spend that
	// outlives a single Run, and the guards keyed to the task rather than the
	// turn. See taskstate.go.
	task taskRuntime

	planContract *plancontract.Plan // approved plan this turn executes, if any

	// hostAdvanceSeq guarantees unique tool IDs across turns: every
	// emitTodoState call increments it so the frontend always sees a fresh
	// dispatch even when the same panel index is signed off in different turns.
	hostAdvanceSeq atomic.Int64

	// projectChecks are structured project instructions that complete_step can
	// verify against same-turn bash receipts after a write-backed completion.
	projectChecks []instruction.VerifyCheck

	// closedLoop gates come from Goal/Plan scope and strict contract
	// obligations. Host state only; never enters the provider-cached prefix.

	// inheritedExec is the writer parent's host execution context.
	inheritedExec *runtimepolicy.InheritedExecutionContext

	// turn is the state of the Run currently executing; beginRunTurn replaces
	// it wholesale. See turnruntime.go.
	turn turnRuntime

	// ablation names the subsystems a benchmark arm switched off. The zero value
	// is the control arm.
	ablation ablation.Set

	// pending is what an external caller arms before the next Run; see
	// turnruntime.go.
	pending pendingTurn

	// capabilityLedger tracks require/prefer outcomes for this user turn only.
	// Never serialized into prompts or session state.
	capabilityLedger *capability.Ledger
	// capabilityAudit accumulates non-persisted routing/proxy counters.
	capabilityAudit *capability.Audit
	// capabilityGate is the turn's gate memory across final-answer retries.
	capabilityGate capabilityGateState

	// subagentDepth tracks the current agent's nesting depth. maxSubagentDepth
	// caps delegation; when reached, recursive agent/skill tools are excluded.

	// Context management keeps the canonical transcript immutable and installs
	// at most one provider-visible checkpoint each time compactRatio is crossed.
	keepPolicy             KeepPolicy
	strictAlternatingRoles bool   // coalesce adjacent user turns on provider request copies
	cacheSessionIdentity   string // optional stable cache-session routing header when SessionPath is empty (tl1950)
	// activeTurnCreatedAt identifies the real/synthetic user message that began
	// the currently running turn. Compaction may rewrite older history while a
	// tool loop is active, but it must keep this message and everything after it
	// verbatim so cancellation/crash recovery can retain completed tool pairs.
	activeTurnCreatedAt atomic.Int64
	// tl2017 (B leg): fold installs parked for the turn gap — a manual-class /
	// model_ranges pass that finished its summary while a turn was visibly
	// streaming holds its prepared commit here until the turn boundary (the
	// turn-end defer and beginRunTurn are the flush points; see
	// fold_turn_gap_tl2017.go). Session switches drop parked entries via the
	// conversation-identity check at flush.
	parkedFoldsMu sync.Mutex
	parkedFolds   []parkedFoldInstall
	// Pinned revisions are staged after admission and appended with the user turn.
	pinned pinnedContextRuntime
}

type repeatFailureRecord struct {
	count        int
	errClass     string
	paths        []string
	stateRecheck bool
}

// KeepPolicy is a bitmask controlling which messages are preserved beyond the
// recent tail during compaction.
type KeepPolicy int

const (
	KeepErrors KeepPolicy = 1 << iota
	KeepUserMarked
)

// SetPlanMode toggles the plan-first workflow flag. Ordinary calls still use
// Permissions/Sandbox; only explicit phase opt-outs are refused. The system
// prompt and tool schemas stay untouched, while the caller supplies the
// model-facing Marker in a user turn.
func (a *Agent) SetPlanMode(v bool) { a.planMode.Store(v) }

// SetTools replaces the agent's tool registry. The next API call picks up the
// new tool schema; tools already cached in the provider prefix are unaffected
// until the prefix is invalidated. Safe to call between turns.
func (a *Agent) SetTools(tools *tool.Registry) {
	if a == nil {
		return
	}
	a.svc.tools = tools
}

// SubagentRunCanceler is implemented by the sub-agent dispatch tools whose
// runs can be cancelled individually by transcript ref (tl1209).
type SubagentRunCanceler interface {
	CancelSubagentRun(ref string) bool
}

// SubagentExecutionCanceler extends SubagentRunCanceler with executionId
// generational matching so stale cancel requests cannot kill a newer run
// (tl1950).
type SubagentExecutionCanceler interface {
	CancelSubagentRunExecution(ref, expectedExecutionID string) bool
}

// CancelSubagentRun cancels one running foreground (synchronous) sub-agent by
// transcript ref (tl1209): it reaches the task/read-only-task dispatch tool
// through the agent's current registry — the same registry a hot rebuild
// replaces — so the cancel always lands on the tool instance the turn is
// actually executing, with no static reference to go stale. Background
// children cancel through the jobs manager instead and are untouched.
func (a *Agent) CancelSubagentRun(ref string) bool {
	return a.CancelSubagentRunExecution(ref, "")
}

// CancelSubagentRunExecution cancels one running foreground sub-agent only if
// its active generation matches expectedExecutionID (when non-empty).
func (a *Agent) CancelSubagentRunExecution(ref, expectedExecutionID string) bool {
	if a == nil || a.svc.tools == nil {
		return false
	}
	for _, name := range []string{tool.HostTask, tool.HostReadOnlyTask} {
		tl, ok := a.svc.tools.Get(name)
		if !ok {
			continue
		}
		if expectedExecutionID != "" {
			if canceler, ok := tl.(SubagentExecutionCanceler); ok && canceler.CancelSubagentRunExecution(ref, expectedExecutionID) {
				return true
			}
			continue
		}
		if canceler, ok := tl.(SubagentRunCanceler); ok && canceler.CancelSubagentRun(ref) {
			return true
		}
	}
	return false
}

// SubagentMessageDeliverer is implemented by TaskTool to route a message to a
// running sub-agent (steer) or wake a terminal sub-agent in the background
// (tl1950).
type SubagentMessageDeliverer interface {
	DeliverOrWake(ctx context.Context, req SubagentWakeRequest) (SubagentDeliveryReceipt, error)
}

// DeliverSubagentMessage routes one message through the session's live TaskTool
// (running → steered; stopping → ErrSubagentStopping; terminal →
// resumed_background). Returns handled=false when no TaskTool is registered in
// this agent's current tool registry.
func (a *Agent) DeliverSubagentMessage(ctx context.Context, req SubagentWakeRequest) (SubagentDeliveryReceipt, bool, error) {
	if a == nil || a.svc.tools == nil {
		return SubagentDeliveryReceipt{}, false, nil
	}
	tl, ok := a.svc.tools.Get(tool.HostTask)
	if !ok {
		return SubagentDeliveryReceipt{}, false, nil
	}
	deliverer, ok := tl.(SubagentMessageDeliverer)
	if !ok {
		return SubagentDeliveryReceipt{}, false, nil
	}
	receipt, err := deliverer.DeliverOrWake(ctx, req)
	return receipt, true, err
}

// SetReasoningLanguage updates the visible reasoning language preference for
// subsequent user-role messages emitted by this agent.
func (a *Agent) SetReasoningLanguage(lang string) {
	if a == nil {
		return
	}
	a.reasoningLanguage.Store(NormalizeReasoningLanguage(lang))
}

// SetResponseLanguage updates the final-answer language preference for
// subsequent user-role messages emitted by this agent.
func (a *Agent) SetResponseLanguage(lang string) {
	if a == nil {
		return
	}
	a.responseLanguage.Store(NormalizeResponseLanguage(lang))
}

// SetGate installs the per-call permission gate. Interactive frontends also use
// it to switch approval modes while a turn is running, so readers take an
// atomic snapshot through agentServices. nil disables gating.
func (a *Agent) SetGate(g Gate) {
	if nilutil.IsNil(g) {
		g = nil
	}
	a.svc.setGate(g)
}

// SetExtensions installs the extension dispatcher after construction. Boot
// uses it because sidecars — and therefore the dispatcher — only exist after
// snapshot assembly, which runs after the agent is built. Safe to call before
// the run loop starts; nil disables interception.
func (a *Agent) SetExtensions(d *dispatch.Dispatcher) {
	if a == nil {
		return
	}
	a.svc.extensions = d
}

// SetRecoveryGate installs Auto Guard. Safe to call before the run loop starts;
// nil disables its checks.
func (a *Agent) SetRecoveryGate(g RecoveryGate) {
	if a == nil {
		return
	}
	if nilutil.IsNil(g) {
		g = nil
	}
	a.svc.recoveryGate = g
}

// SetRecoveryIdentity sets the agent/task labels used on recovery cards.
func (a *Agent) SetRecoveryIdentity(agentID, taskID string) {
	if a == nil {
		return
	}
	a.recovery.agentID = strings.TrimSpace(agentID)
	a.recovery.taskID = strings.TrimSpace(taskID)
}

// RecoveryGate returns the attached Auto Guard (may be nil).
func (a *Agent) RecoveryGate() RecoveryGate {
	if a == nil {
		return nil
	}
	return a.svc.recoveryGate
}

// SetPlanModeReadOnlyTrustGate retains the legacy confirmation bridge for old
// controller/session data. Main Plan execution no longer calls it.
func (a *Agent) SetPlanModeReadOnlyTrustGate(g PlanModeReadOnlyTrustGate) {
	if nilutil.IsNil(g) {
		g = nil
	}
	a.svc.planTrust = g
}

// SetSandboxEscapeApprover installs the optional one-shot approval path used by
// the bash tool when an enforced OS sandbox fails to start.
func (a *Agent) SetSandboxEscapeApprover(g sandbox.EscapeApprover) {
	if nilutil.IsNil(g) {
		g = nil
	}
	a.svc.sandboxEscape = g
}

func (a *Agent) withTurnPreferences(input string) string {
	if a == nil {
		return input
	}
	// Task 664: the clock anchor rides innermost — closest to the user text —
	// so the established outer order of the other blocks is untouched and the
	// timestamp stays immediately visible after the block cluster.
	input = WithCurrentTime(input, time.Now())
	responseLang := "auto"
	if v := a.responseLanguage.Load(); v != nil {
		if s, ok := v.(string); ok {
			responseLang = s
		}
	}
	input = WithResponseLanguage(input, responseLang)

	lang := "auto"
	if v := a.reasoningLanguage.Load(); v != nil {
		if s, ok := v.(string); ok {
			lang = s
		}
	}
	input = WithReasoningLanguage(input, lang)
	input = WithExecSpeedMode(input, a.destinationModelRef(), a.destinationHighSpeedModels())
	// #9520: the budget line rides every turn so the model can plan against
	// the real limit instead of guessing; kept last so it lands outermost.
	return a.WithContextBudget(input)
}

// SetAsker installs the asker the `ask` tool uses to question the user.
// Interactive frontends wire one in; headless runs leave it nil.
func (a *Agent) SetAsker(as Asker) { a.svc.asker = as }

// SetInteractionBroker installs the broker that carries MCP server-initiated
// elicitations to the user. Headless runs leave it nil so requests cancel.
func (a *Agent) SetInteractionBroker(b mcpinteraction.Broker) { a.svc.interactionBroker = b }

// SetMemoryQueue installs the sink the remember/forget tools use to apply a
// memory change in the current session. The controller wires itself in.
func (a *Agent) SetMemoryQueue(q memory.Queue) { a.svc.memQueue = q }

// SetPreEditHook installs the pre-edit snapshot hook (see onPreEdit). The
// controller wires it to its per-session checkpoint store; nil disables capture.
// Prefer SetMutationObserver for v2 capture (before+after fingerprints).
func (a *Agent) SetPreEditHook(fn func(diff.Change)) { a.svc.preEdit = fn }

// SetMutationObserver installs the unified mutation observer. When set, it
// supersedes onPreEdit for capture and also records after-mutation fingerprints.
// When a task tool is already registered it inherits the observer for sub-agents.
func (a *Agent) SetMutationObserver(obs *checkpoint.MutationObserver) {
	a.svc.mutationObserver = obs
	if a.svc.tools == nil || obs == nil {
		return
	}
	if t, ok := a.svc.tools.Get("task"); ok {
		if task, ok := t.(*TaskTool); ok {
			task.WithMutationObserver(obs)
		}
	}
}

// MutationObserver returns the installed observer (may be nil).
func (a *Agent) MutationObserver() *checkpoint.MutationObserver {
	if a == nil {
		return nil
	}
	return a.svc.mutationObserver
}

// LastUsage returns the most recent per-turn token telemetry the provider
// reported (nil if no turn has run yet). The TUI uses it to show a context
// gauge alongside the prompt; ContextManager.Prepare owns cache-breaking
// maintenance decisions.
func (a *Agent) LastUsage() *provider.Usage { return a.sess.output.lastUsage.Load() }

// SessionCache returns the cumulative cache hit/miss prompt tokens across every
// API call this session — the basis for the status line's aggregate hit-rate.
func (a *Agent) SessionCache() (hit, miss int) {
	return int(a.sess.cacheHit.Load()), int(a.sess.cacheMiss.Load())
}

// ContextWindow returns the context-window denominator every gauge shares
// (tl1726 归一化#5): the trigger's own effective window — destination config
// min the learned window (effectiveContextWindow), the same value
// compactTrigger divides — not the construction-time config field. 0 means
// compaction is disabled for this agent. Serving the raw configured field let
// the serve/desktop gauge disagree with the slash report and the trigger after
// a hot model switch: three windows for one session.
func (a *Agent) ContextWindow() int { return a.effectiveContextWindow() }

// mid-turn steer marker.
// MidTurnSteerPrefix marks user messages that were injected mid-turn as
// guidance (via Steer). The model sees them as instructions; frontends
// display them as a notice, not a regular user bubble.
const MidTurnSteerPrefix = "[Mid-turn steer queued by the user. Do not treat this as a new task; use it only as additional guidance for the current task after completing the current step.]"

func midTurnSteerMessage(text string) string {
	return MidTurnSteerPrefix + "\n" + text
}

// SteerText checks whether content is a mid-turn steer message and, if so,
// returns the original user text without the wrapper prefix. The returned
// text preserves the user's exact input — it only strips the prefix and the
// "\n" separator that midTurnSteerMessage inserts between the prefix and the
// user text; it does not trim spaces so the history replay matches the live
// Steer event rendering character-for-character.
//
// Steers are persisted through withTurnPreferences, which can prepend
// transient language blocks (for Chinese text even in auto mode) and append
// the delivery-runtime marker. Both are transport framing, not steer text:
// leading blocks are skipped before matching the prefix and a trailing
// marker is cut from the returned text, so replay recognizes steers
// regardless of the session's language and profile settings.
func SteerText(content string) (string, bool) {
	s := content
	for {
		if after, found := strings.CutPrefix(s, MidTurnSteerPrefix); found {
			// Strip only the "\n" separator, preserving the user's original text.
			after = strings.TrimPrefix(after, "\n")
			if trimmed, cut := strings.CutSuffix(after, "\n\n"+DeliveryRuntimeMarker); cut {
				after = trimmed
			}
			return after, true
		}
		next, ok := trimLeadingSteerWrapper(s)
		if !ok {
			return "", false
		}
		s = next
	}
}

// trimLeadingSteerWrapper removes one leading transient preference block that
// withTurnPreferences may have placed ahead of the steer prefix. It reports
// false when content does not start with such a block. It walks the shared
// TransientUserBlockTags registry rather than a list of its own — a private
// list missing a tag the wrapper actually injects (current-time rides every
// turn; exec-speed-mode and context-state ride gated ones) reads the block as
// user prose and breaks steer recognition for exactly those turns.
func trimLeadingSteerWrapper(content string) (string, bool) {
	s := strings.TrimLeft(content, " \t\r\n")
	for _, tag := range TransientUserBlockTags {
		if !hasOpenTag(s, tag) {
			continue
		}
		if rest, ok := trimLeadingTransientBlock(s, tag); ok {
			return rest, true
		}
	}
	return content, false
}

// SteerPayload is the consumed body of one mid-turn guidance admission: the
// instruction text plus optional image attachments (data URLs) that ride on
// the injected user message so the next provider request sees them. 任务870.
//
// At (tl1611) is the guidance's durable enqueue wall clock (unix ms) — the
// inbox item's CreatedAt, the same domain time UserInput events carry under
// the tl1152 contract. The run loop stamps it onto the injected provider
// message (history replay then shows the real time, not the consume instant)
// and onto the visible Steer event. 0 = unstamped (legacy in-memory face);
// the run loop falls back to the injection instant so every persisted steer
// carries a usable time.
type SteerPayload struct {
	Text   string
	Images []string
	At     int64
}

// steerEntry is one mid-turn guidance admission.
type steerEntry struct {
	itemID string
	load   func() (SteerPayload, error)
	// text is a fallback when load is nil (legacy Steer(string) path).
	text string
}

// ErrSteerWithdrawn tells the agent that a durable steer was intentionally
// removed by a concurrent user cancellation. It must not be recorded as an
// unapplied failure in the transcript.
var ErrSteerWithdrawn = errors.New("steer withdrawn")

// SteerBodyError is a steer load failure that still knows the user-authored
// body it tried to deliver (tl1347). A durable blob can be unreadable for
// reasons that leave the body intact — reference materialization failed, the
// frozen block was unavailable, the consume transition errored — and the
// unapplied-steer notice must show the user's original guidance ("原文可见
// 可复制"), not a placeholder. Loaders wrap the underlying error; consumers
// extract the body via steerBodyFromLoadError.
type SteerBodyError struct {
	Body string
	Err  error
}

func (e *SteerBodyError) Error() string {
	if e.Err == nil {
		return "steer body load failed"
	}
	return e.Err.Error()
}

func (e *SteerBodyError) Unwrap() error { return e.Err }

// steerBodyFromLoadError extracts the user-authored body a loader carried
// alongside a load failure. Empty when the loader could not read a body at
// all (store read error, empty envelope) — callers keep their placeholder.
func steerBodyFromLoadError(err error) string {
	var bodyErr *SteerBodyError
	if errors.As(err, &bodyErr) {
		return strings.TrimSpace(bodyErr.Body)
	}
	return ""
}

// Steer queues a message for mid-turn injection. It reports whether an active
// turn accepted the text; on false nothing was queued and the caller must
// deliver it another way (typically as a new turn). Without the active check,
// a steer landing in the window between the turn's exit flush and the
// controller observing running=false would sit in the queue unconsumed and
// unpersisted — invisible to both the model and history.
func (a *Agent) Steer(text string) bool {
	return a.SteerItem("", func() (SteerPayload, error) { return SteerPayload{Text: text}, nil })
}

// SteerItem queues durable-inbox guidance identified by itemID. load is called
// only when the entry is consumed so the agent does not retain every body.
func (a *Agent) SteerItem(itemID string, load func() (SteerPayload, error)) bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if !a.steerRunActive {
		return false
	}
	a.steerQueue = append(a.steerQueue, steerEntry{itemID: itemID, load: load})
	a.steerConsumed = false
	return true
}

// SetToolRoundGapHook registers the host callback fired at every tool-round
// gap (任务461-P9). Called on the run goroutine between rounds — never inside
// a running tool — and must stay cheap; the durable queue's own gates decide
// whether anything is pulled.
func (a *Agent) SetToolRoundGapHook(fn func()) {
	if a == nil {
		return
	}
	a.toolRoundGap = fn
}

// SetCompactionSettledHook registers the host callback fired when a real
// compaction pass closes its Started→Done window (任务920 压缩单飞门). The
// controller parks new turn bodies while CompactionInFlight reports true and
// drains them from this hook — the only path that reliably fires on every
// pass exit (success, failure, abort, panic) because the meter's stop is
// deferred next to the pass itself.
func (a *Agent) SetCompactionSettledHook(fn func()) {
	if a == nil {
		return
	}
	a.compactionSettled = fn
}

// SetHostStateRebuildHook registers the host callback fired when a real
// maintenance transaction closes (tl-1194 压缩后宿主状态刷新). It runs on the
// agent goroutine from the same deferred release as the 920 settle hook, but
// strictly BEFORE it: the controller rebuilds host-owned state (memory region
// of the system prompt, live memory snapshot) while the gate is still closed,
// so a parked turn released by compactionSettled observes the refreshed state.
// Same discipline as SetCompactionSettledHook: bind-time only, nil = no host
// hook (benchmarks and compaction-only paths pay nothing).
func (a *Agent) SetHostStateRebuildHook(fn func()) {
	if a == nil {
		return
	}
	a.hostStateRebuild = fn
}

// SetUnappliedSteerDockHook registers the host callback fired when guidance is
// recorded unapplied with NO durable inbox row behind it (tl1357b). The hook
// receives the raw guidance text (not the localized warning) so the docked row
// carries exactly what the user authored; the host decides the dock face
// (control parks it uncertain + resendable, never auto-dispatched). Bind-time
// only; nil keeps the pre-tl1357b face.
func (a *Agent) SetUnappliedSteerDockHook(fn func(text string)) {
	if a == nil {
		return
	}
	a.unappliedSteerDock = fn
}

// CompactionInFlight reports whether a real maintenance transaction is in
// flight (任务920 压缩单飞门). The gate source is the maintaining counter set
// past the below-trigger fast path, not compactionRunMu: the mutex is also
// held for sub-millisecond no-op paths, so gating admission on it would add
// false-park noise to every sampling round. False = zero extra admission cost.
func (a *Agent) CompactionInFlight() bool {
	if a == nil {
		return false
	}
	return a.maintaining.Load() > 0
}

// endMaintenance releases one in-flight maintenance slot and, on the last
// release, refreshes host-owned state (tl-1194) and fires the host settle hook
// so the controller drains turns parked behind the compaction gate. Deferred in
// prepareOnce, so every exit path (prune-only, fold ladder, rescue, failure,
// panic) pays it — a parked turn can never outlive its gate (任务920 S3:
// 失败/超时后队列放行不卡死). The rebuild hook runs strictly before the settle
// hook: parked turns are only released after the refresh has landed (候选 B
// 顺序保证，同步串行，无独立 goroutine).
func (a *Agent) endMaintenance() {
	remaining := a.maintaining.Add(-1)
	// tl1669: wake every writer parked behind this pass — on EVERY release,
	// not only the last one (a session can hold several maintenance slots).
	// The waiters re-read `maintaining` and either resume or re-park.
	a.releaseCompactionWaiters()
	if remaining > 0 || a.maintaining.Load() < 0 {
		return
	}
	if a.hostStateRebuild != nil {
		a.hostStateRebuild()
	}
	if a.compactionSettled != nil {
		a.compactionSettled()
	}
}

// SteerRunActive reports whether a run is executing and accepting steers.
// 任务461-P9: the host's tool-gap injection uses it as the "a live turn can
// consume guidance" signal — precise across every admission path (guarded,
// synchronous, orchestrator), not just the ones that set the controller flag.
func (a *Agent) SteerRunActive() bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	return a.steerRunActive
}

// SteerConsumed returns true when the steer queue became empty after the last consume.
func (a *Agent) SteerConsumed() bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	return a.steerConsumed
}

// HasUnappliedSteer reports whether the last Run ended with user guidance that
// arrived too late to be consumed. Hosts use it to yield before starting an
// automatic synthetic continuation.
func (a *Agent) HasUnappliedSteer() bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	return a.steerUnapplied
}

// SetSink replaces the agent's event sink. Controllers use this to wrap the
// sink after construction (e.g. durable inbox observation) without rebuilding
// the agent.
func (a *Agent) SetSink(sink event.Sink) {
	if a == nil {
		return
	}
	if nilutil.IsNil(sink) {
		sink = event.Discard
	}
	a.svc.sink = sink
}

func (a *Agent) consumeSteer() (payload SteerPayload, itemID string, ok bool) {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	// tl1648 压缩中注入门：一条真实维护事务（任务920 的 maintaining 计数）
	// 在飞时不得把 steer 落进 transcript——注入会让压缩 commit 的 CAS
	// （compact_commit.go transcriptVersion 比对）必然失配，整条 pass 被丢
	// （errCompressStaleContext，20261116 14:50 现场 user_dropped=6 的实证
	// 形态）。排队语义：条目原封不动留在队首，压缩 settle 后由 run loop 的
	// 下一个轮间隙自然消费（同步路径：压缩本身在 run loop 内，返回后下一轮
	// 即达；并发路径：后台 rebuild/guardian/手动压缩期间 gate 挡住，结束后
	// 恢复）。turn 收尾不受影响——closeSteerIntakeIfIdle 看到队列非空会让
	// turn 继续一轮，排队条目因此总能等到注入点，绝不静默丢失。
	// tl1650 注：未来注入通道归一化时，此门语义应并入统一入口；现维持
	// consumeSteer 单点实现。
	if a.maintaining.Load() > 0 {
		return SteerPayload{}, "", false
	}
	if len(a.steerQueue) == 0 {
		return SteerPayload{}, "", false
	}
	e := a.steerQueue[0]
	a.steerQueue = a.steerQueue[1:]
	a.steerConsumed = len(a.steerQueue) == 0
	if e.load != nil {
		p, err := e.load()
		if err != nil {
			if errors.Is(err, ErrSteerWithdrawn) {
				return SteerPayload{}, "", false
			}
			// tl1347: ok=false, but surface the body the loader carried (when
			// it did) on the payload so the run loop's unapplied notice shows
			// the user's original guidance instead of a placeholder. The
			// payload is otherwise unused on this path.
			return SteerPayload{Text: steerBodyFromLoadError(err)}, e.itemID, false
		}
		return p, e.itemID, true
	}
	return SteerPayload{Text: e.text}, e.itemID, true
}

// closeSteerIntakeIfIdle atomically closes the normal-completion race between
// the final queue check and Run returning. A steer accepted before this check
// keeps the loop alive; one arriving after it is rejected so the host can keep
// the user's draft and retry it as a regular follow-up.
func (a *Agent) closeSteerIntakeIfIdle() bool {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	if len(a.steerQueue) > 0 {
		return false
	}
	a.steerRunActive = false
	return true
}

// flushSteerQueue ends the turn's steer intake. Guidance that arrived too late
// to be consumed is persisted for transcript visibility but marked local-only:
// replaying it to the model on the next unrelated user turn can execute a stale
// historical task (#7045). An explicit warning keeps the transcript honest
// without presenting the text as successfully applied guidance (#6238).
// tl1303 防风暴: a batch of N unapplied items surfaces as ONE counted
// user-facing notice; each durable entry additionally emits a restore-only
// signal (Detail marker, operator audience) so control's inbox sink still
// parks every ItemID as uncertain + resendable — none of them may ack as
// consumed when the turn-done acknowledgement runs.
func (a *Agent) flushSteerQueue() {
	a.steerMu.Lock()
	pending := a.steerQueue
	a.steerQueue = nil
	a.steerUnapplied = false
	if len(pending) > 0 {
		a.steerConsumed = true
	}
	a.steerRunActive = false
	a.steerMu.Unlock()
	type droppedSteer struct {
		text   string
		itemID string
	}
	dropped := make([]droppedSteer, 0, len(pending))
	for _, e := range pending {
		text := e.text
		if e.load != nil {
			if p, err := e.load(); errors.Is(err, ErrSteerWithdrawn) {
				continue
			} else if err == nil {
				text = p.Text
			} else if body := steerBodyFromLoadError(err); body != "" {
				// tl1347: same load-failure window as the run loop's consume
				// path — keep the user's original body visible instead of an
				// empty notice.
				text = body
			}
		}
		dropped = append(dropped, droppedSteer{text: text, itemID: e.itemID})
	}
	if len(dropped) == 0 {
		return
	}
	// Archive every dropped item first (#7045): per-item LocalOnly records
	// keep the transcript honest across reloads (history re-renders them).
	if a != nil && a.sess.conversation != nil {
		for _, d := range dropped {
			a.recordUnappliedSteerArchive(d.text)
			// tl1357b: legacy entries (no itemID) have NO durable row — dock
			// each one so the batch survives a process exit as resendable work.
			// Durable entries keep their existing row (the per-item restore-only
			// signal below parks it via control's inbox sink); the merged
			// summary never docks anything (it aggregates the items above).
			if d.itemID == "" {
				a.dockUnappliedSteer(d.text)
			}
		}
		if len(dropped) == 1 {
			// Single item: the pre-tl1303 face — one warning carrying the
			// guidance, ItemID wired straight to the durable-inbox restore.
			a.emitUnappliedSteerNotice(dropped[0].text, dropped[0].itemID, "")
		} else {
			// Batch: per-item restore-only signals keep every durable entry
			// resendable; ONE counted notice carries the user-facing facts.
			texts := make([]string, len(dropped))
			for i, d := range dropped {
				texts[i] = d.text
			}
			for _, d := range dropped {
				a.emitUnappliedSteerNotice(d.text, d.itemID, unappliedSteerRestoreDetail)
			}
			var merged strings.Builder
			fmt.Fprintf(&merged, "×%d\n", len(dropped))
			merged.WriteString(strings.Join(texts, "\n"))
			a.emitUnappliedSteerNotice(merged.String(), "", "")
		}
	}
	a.steerMu.Lock()
	a.steerUnapplied = true
	a.steerMu.Unlock()
}

// UnappliedSteerNotice returns the durable warning shown for guidance that was
// accepted during an abnormal turn exit but never reached a provider request.
// The user's guidance rides the format's trailing %s so fronts can split it
// back out at the first newline.
func UnappliedSteerNotice(text string) string {
	return fmt.Sprintf(i18n.M.UnappliedSteerFmt, text)
}

// readonlyTurnNotice is the visible head of a turn whose own input carries a
// mutation ban (task 220 P2). It exists so a silent ConstraintGuard freeze can
// never read as a malfunction: the model knows why writes are refused and can
// say so, instead of burning turns misdiagnosing — talk is blocked too, so the
// freeze used to survive until the next unrelated user message. tl1621
// removed the read-only wording trigger; only a negated mutation in the input
// ("不要修改…", "do not modify anything") still binds, so the notice speaks of
// a mutation ban rather than read-only.
func readonlyTurnNotice() string {
	return "[系统提示] 本轮输入包含变更禁令（ForbidMutation 生效）：变更类工具（写入/编辑/投递等）会被拦截。这是用户本轮指令的约束而非故障；如需改动，请在回复中说明，并在用户下一轮不包含变更禁令的指令下执行。\n\n"
}

// unappliedSteerRestoreDetail rides the Detail of a per-item unapplied-steer
// notice inside a merged flush batch (tl1303). The event exists to drive
// control's durable-inbox restore (uncertain + resendable, via the ItemID) and
// nothing else: the batch's single counted notice already carries the
// user-facing facts, so desktop frontends keep restore-only events out of the
// transcript. Failing open (rendering them) reproduces the pre-tl1303
// per-item warnings, which is safe — just noisier.
const unappliedSteerRestoreDetail = "unapplied_steer:restore-only"

// recordUnappliedSteerArchive persists the LocalOnly transcript record for
// guidance that could not affect its intended in-flight turn (#7045): the
// orphan-tool sentinel makes older readers drop the record during wire
// normalization, while current readers use LocalOnly to exclude it before
// every provider request.
func (a *Agent) recordUnappliedSteerArchive(text string) {
	// tl1669: canonical write → the compaction-await funnel.
	a.appendTurnMessage(nil, provider.Message{
		Role:       provider.RoleTool,
		Content:    a.withTurnPreferences(midTurnSteerMessage(text)),
		ToolCallID: provider.LocalOnlyToolID,
		Name:       provider.LocalOnlyToolName,
		LocalOnly:  true,
	})
}

// emitUnappliedSteerNotice warns about guidance that never reached a provider
// request. itemID correlates the notice with the durable session inbox entry
// when one exists (control's inbox sink parks that entry as uncertain +
// resendable); detail carries the restore-only marker for merged batches.
func (a *Agent) emitUnappliedSteerNotice(text, itemID, detail string) {
	a.svc.sink.Emit(event.Event{
		Kind:     event.Notice,
		Level:    event.LevelWarn,
		Code:     event.NoticeCodeUnappliedSteer,
		Text:     UnappliedSteerNotice(text),
		Detail:   detail,
		Audience: audienceForDetail(detail),
		ItemID:   itemID,
	})
}

// audienceForDetail keeps restore-only signals away from end-user chat
// forwarding (the IM bot sink drops operator-audience notices); ordinary
// notices keep the empty audience and render everywhere.
func audienceForDetail(detail string) event.NoticeAudience {
	if detail == unappliedSteerRestoreDetail {
		return event.NoticeAudienceOperator
	}
	return event.NoticeAudienceDefault
}

// RecordUnappliedSteer stores guidance that could not affect its intended
// in-flight turn and emits the standalone user-facing warning. itemID
// correlates the notice with the durable session inbox entry when one exists.
// flushSteerQueue batches its items instead (one counted notice + per-item
// restore-only signals) so a dead run holding several guidance messages
// cannot spam one transcript warning per message (tl1303).
//
// tl1357b: an empty itemID means NO durable row exists behind the guidance
// (the in-memory Steer face) — the archive is a transcript record and the
// notice a warning, both volatile across a process exit. The host hook docks
// a manifest row so the guidance stays retrievable and resendable.
func (a *Agent) RecordUnappliedSteer(text string, itemID ...string) {
	if a == nil || a.sess.conversation == nil {
		return
	}
	id := ""
	if len(itemID) > 0 {
		id = itemID[0]
	}
	a.recordUnappliedSteerArchive(text)
	a.emitUnappliedSteerNotice(text, id, "")
	if id == "" {
		a.dockUnappliedSteer(text)
	}
}

// dockUnappliedSteer fires the host dock hook for guidance with no durable
// row behind it (tl1357b). Best-effort by contract: a nil hook or a host-side
// failure leaves the pre-tl1357b face (transcript archive + warning only).
func (a *Agent) dockUnappliedSteer(text string) {
	if a == nil || a.unappliedSteerDock == nil {
		return
	}
	a.unappliedSteerDock(text)
}

func (a *Agent) steerQueueLen() int {
	a.steerMu.Lock()
	defer a.steerMu.Unlock()
	return len(a.steerQueue)
}

// CompactRatio returns the fraction of the window at which auto-compaction
// fires (e.g. 0.8). The status line uses it to show headroom to the next compact.
func (a *Agent) CompactRatio() float64 { return a.compactRatio }

// CompactNow forces one projection compaction (canonical transcript untouched).
func (a *Agent) CompactNow(ctx context.Context, instructions string) error {
	return a.CompactNowWithTrigger(ctx, instructions, CompactionTriggerManual)
}

// CompactNowWithTrigger is CompactNow with an explicit entry label (tl1719
// 压缩入口归一化): user-facing entries (ui/slash/serve) advertise which surface
// fired the pass so CompactionStarted/Done events and the maintenance receipt
// attribute it correctly. The label only flows through — the fold itself runs
// the same manual-class core for every entry (IsManualClassTrigger branches).
func (a *Agent) CompactNowWithTrigger(ctx context.Context, instructions, trigger string) error {
	if !IsManualClassTrigger(trigger) {
		// The manual family is the only class this face serves; pressure/overflow
		// have their own lanes. Normalize rather than execute a mislabelled pass.
		trigger = CompactionTriggerManual
	}
	_, err := a.contextManager().Prepare(ctx, ContextPreparePolicy{
		Trigger:              trigger,
		Instructions:         instructions,
		Force:                true,
		AllowChunkedFallback: true,
	})
	return err
}

// Options configures an Agent.
type Options struct {
	ImageInput *imageinput.Config
	MaxSteps   int
	// MaxStepsKey names the explicit runtime control shown when the MaxSteps guard
	// is hit. Empty defaults to the generic max_steps tool/runtime parameter.
	MaxStepsKey string
	// ReasoningByteLimit bounds a single stream's hidden reasoning bytes. Zero
	// uses the default guard; a negative value disables only this client guard.
	// Provider output budgets are a separate protocol/model capability.
	ReasoningByteLimit int
	// MaxOutputTokens overrides the provider's configured/default total output
	// budget. Zero delegates to the provider; a negative value asks optional
	// protocols to omit the budget (Anthropic still requires max_tokens).
	MaxOutputTokens int
	Temperature     float64
	// TaskBudget bounds a task's spend; zero uses DefaultTaskBudget.
	TaskBudget TaskBudget
	Pricing    *provider.Pricing // optional, for per-turn cost display
	// QuoteContext is shared with the host CostQuote sink so budget accounting
	// and emitted usage consume the exact same occurrence-time quote.
	QuoteContext *event.QuoteContext
	UsageSource  string // optional billable usage source; default executor
	// ModelRef names the canonical "provider/model" ref backing this agent's
	// provider instance. It is attached to emitted Usage events so downstream
	// usage accounting can attribute tokens to the exact model.
	ModelRef string
	// ModelResolver resolves an alternate "provider/model" ref into a live
	// provider for the session-scoped model override (task 148). Optional: nil
	// keeps SetSessionModelOverride declining, so the host's rebuild path stays
	// the only model switch. Boot wires the same resolver (and proxy, inside
	// it) that built the agent's own provider.
	ModelResolver provider.Resolver
	// CompactModel arms the economic-compaction destination (task 707): the
	// boot-resolved "provider/model" ref (config.CompactModelLive — already
	// switch-gated) that serves summary requests instead of the conversation
	// model. Empty (the default) keeps every summary on the conversation
	// destination, byte-for-byte the pre-707 behavior. A ref that fails to
	// resolve falls back per request — compaction never blocks on it.
	CompactModel string
	// CompactModelPricing prices the compact model's usage events (task 707);
	// nil keeps those events unpriced. The boot assembly derives it from the
	// same provider entry that resolves the ref.
	CompactModelPricing *provider.Pricing
	// HighSpeedModels lists the models of this agent's provider that the user
	// explicitly marked as high-throughput (Model panel checkbox). When ModelRef
	// matches one, each user turn is prefixed with the exec-speed-mode transient
	// block coaching async/parallel execution. Never inferred from the model id.
	HighSpeedModels []string
	// Task 265 lab intake: the three fork-only agent behaviours, each shipping
	// on. The boot assembly passes the resolved (nil-means-on) config values.
	CompactionParallel bool
	ContextBudget      bool
	ResearchBudget     bool
	// RequireVisibleFinal makes internal callers reject reasoning-only responses.
	RequireVisibleFinal bool
	// ContinuationPolicy is the internal host policy for synthetic same-Run
	// continuation. The zero value (ContinuationDisabled) is the product default.
	ContinuationPolicy ContinuationPolicy
	// StandardContinuation (task 1070) arms the lab switch standard_continuation
	// (default off, boot snapshot): the Standard run tagged
	// ContinuationStandardFlow reaches the bounded host-continuation helpers.
	// ExplicitFlow runs ignore it. Off keeps the pre-1070 behaviour verbatim.
	// The desktop never sets it: the controller owns the live toggle and tags
	// each turn; boot snapshots it here so a live flip on an already-running
	// agent still resolves (the tag is the authority, this is the kill switch).
	StandardContinuation bool
	// Gate is the per-call permission gate. nil disables gating.
	Gate Gate
	// ReadOnlyExecution enables a permanent host-side read-only boundary for
	// planner and research agents. It is intentionally independent of Plan mode
	// so a stale collaboration flag cannot authorize a dynamic writer target.
	ReadOnlyExecution bool
	// PlannerMCPExecution enables Planner-trusted MCP through use_capability:
	// authorized, non-destructive tools may run without readOnlyHint. Only
	// NewPlannerAgent sets this; strict read-only sub-agents must not.
	PlannerMCPExecution bool

	// PlanModeReadOnlyTrustGate is retained for legacy controller compatibility.
	// The main Plan execution path no longer invokes it.
	PlanModeReadOnlyTrustGate PlanModeReadOnlyTrustGate

	// SandboxEscapeApprover confirms a one-shot unconfined shell rerun after an
	// enforced OS sandbox fails. nil keeps fail-closed behavior.
	SandboxEscapeApprover sandbox.EscapeApprover

	// ConfigWriteApprover confirms file-tool writes to Reasonix-managed config
	// files outside the workspace roots. nil keeps fail-closed behavior.
	ConfigWriteApprover tool.ConfigWriteApprover

	// WorktreeProjectOpener lets open_isolated_worktree_project (task 128)
	// register a freshly created worktree as a visible host project (desktop:
	// project topic + background tab). nil in hosts without project
	// registration: the tool degrades to returning the path only. Stamped onto
	// every tool-call context in executeOne, so sub-agents inherit it through
	// the parent's call context.
	WorktreeProjectOpener tool.WorktreeProjectOpener

	// Context management. ContextWindow <= 0 disables compaction. CompactRatio
	// and RecentKeep fall back to defaults when unset. Automatic maintenance is
	// controlled only by CompactRatio.
	ContextWindow int
	CompactRatio  float64
	// RecentKeep / ArchiveDir / KeepPolicy are live inputs (read by the
	// projection retain policy), not deprecated compatibility fields.
	// tl1666: the retired soft/snip/force thresholds and the retired native
	// context-editing flag are gone from this struct — the config layer still
	// detects and warns about the old TOML keys (internal/config/load.go).
	RecentKeep             int
	ArchiveDir             string
	KeepPolicy             KeepPolicy
	SessionPath            string // projection sidecar path; empty = memory only
	CacheSessionIdentity   string // optional stable cache routing identity when SessionPath is empty (e.g. "subagent:" + ref); never activates .context.json
	WorkspaceID            string // prompt-cache lineage component
	StrictAlternatingRoles bool   // merge adjacent user turns for strict providers at request time

	// Hooks fires PreToolUse / PostToolUse shell hooks around tool calls. nil
	// disables hook firing.
	Hooks ToolHooks

	// MissingReasoningWarnStateDir, when non-empty, points at the shared
	// directory where missing tool-call thinking recovery retries are gated by
	// opaque provider-configuration fingerprint (#7059). The field name is kept
	// for source compatibility. Boot always supplies it; direct construction
	// with an empty value keeps in-memory gating.
	MissingReasoningWarnStateDir string

	// Jobs is the session's background-job manager (nil disables background tools).
	Jobs *jobs.Manager
	// MemoryQueue optionally gives a child agent an explicitly owned live-memory
	// queue. When nil, child construction shadows inherited queues.
	MemoryQueue memory.Queue

	// SubagentMailbox is the persisted inbox plus in-process steer handle
	// registry entry for ONE subagent run (task 616). RunSubAgentWithSession
	// publishes the run's steer handle for the exact run lifetime — defer
	// unpublish covers panic unwinding — so a parent-side send_message (or the
	// desktop send box) can inject guidance into this child mid-turn. Non-nil
	// only when the parent session persists transcripts and the
	// experimental_subagent_messaging switch is on; nil keeps every pre-616
	// behavior byte for byte (no mailbox files, no registry entries).
	SubagentMailbox *subagentmailbox.Mailbox

	// WriteScheduler is the session-scoped subagent concurrency/write-claim
	// controller. When set on the parent executor, write-capable tools reserve
	// paths for the duration of Execute so background writers cannot TOCTOU
	// race parent writes. Subagents leave this nil (or depth > 0 skips it).
	WriteScheduler *SubagentScheduler
	// WriteWorkspaceRoot normalizes parent write reservations.
	WriteWorkspaceRoot string
	// OptimisticWrite enables write-if-unchanged concurrency (#9213): when true,
	// path-bound file writers skip the whole-path serialization wait and rely on
	// the "expected" stale-content check for parallel safety. Default false.
	OptimisticWrite bool
	// BashHeavyGuard is the task-575 companion switch (config
	// [sandbox] experimental_bash_heavy_guard): under OptimisticWrite, bash
	// invocations matching the heavy-command whitelist
	// (bash_heavy_commands.go) take the workspace write lease again instead of
	// running lock-free. Off (default) keeps the exact current behavior.
	BashHeavyGuard bool

	// LoopStreakNote enables task 244 B2: after the first text-repeat nudge, a
	// repeated loop injects a bounded neutral "Continue." host note instead of
	// pausing. Off (default) keeps the nudge-then-pause contract untouched.
	LoopStreakNote bool

	// ReasoningOnlyContinuation enables tl-1166: a final that carries ONLY
	// reasoning (empty visible answer) gets one host reminder to answer
	// directly (B), and a still-reasoning-only follow-up is displayed as a
	// synthesized body holding both thinking segments (C). Boot passes the
	// config default (ON — the switch only alters turns that are already
	// broken); off restores the historical empty-body stop.
	ReasoningOnlyContinuation bool
	// FeedbackNudge enables the task-172 feedback touchpoints: one feedback-inbox
	// invitation after a completed turn (T1) and one short guidance note after a
	// mid-turn user steer (T2). Boot passes cfg.FeedbackNudgeEnabled(), which
	// already ANDs the nudge dial with the parent feedback switch. Off (default)
	// keeps turns byte-for-byte free of any extra host message or model round.
	FeedbackNudge bool
	// CollabReplyNudge, when non-nil, arms the task-530 turn-closure reply
	// reminder: at a clean final answer the host scans the session's collab
	// mailbox for settled-but-unanswered require_reply mail and injects ONE
	// visible reminder round (HostGeneratedUserMessage + status-stream audit
	// + Notice; never a hidden model message). Nil (default) keeps turns
	// byte-for-byte free — no mailbox read, no event, no extra round.
	CollabReplyNudge *CollabReplyNudgeConfig
	// SessionTemp owns the exact private scratch root for delivery accounting.
	SessionTemp *sessiontemp.Manager
	// WriteRoots is the session-scoped writable directory manager.
	WriteRoots *sandbox.WritableRootSet
	// WriteAccessGate authorizes extra writable directories. nil is fail-closed
	// for missing dirs when WriteRoots is set.
	WriteAccessGate WriteAccessGate
	// DisableWriteAccessExpand prevents this agent from requesting new write
	// directories. Sub-agents set this.
	DisableWriteAccessExpand bool
	// HomeDir and StateRoot are used to normalize and reject write directories.
	HomeDir   string
	StateRoot string

	// WorkspaceLease serializes writer mutations across sessions that target
	// the same workspace. nil preserves source compatibility for direct Agent
	// construction; boot always supplies it for writer-capable sessions.
	WorkspaceLease *workspacelease.Owner

	// ProjectChecks are host-observable structured checks extracted during boot.
	ProjectChecks []instruction.VerifyCheck

	// InheritedExecution is the writer parent's host execution context.
	InheritedExecution *runtimepolicy.InheritedExecutionContext

	// Ablation switches subsystems off for a benchmark arm. The zero value runs
	// everything, so ordinary callers leave it unset.
	Ablation ablation.Set

	// ClassifierTaskText, when non-empty, is the pristine task text, set by
	// sub-agent spawners before host framing is prepended. Delivery intent
	// classification judges it instead of the raw Run input, so framing verbs
	// cannot arm expectations; the delegation audit scores evidence origin
	// against it, so only locations the parent wrote itself count as hints.
	ClassifierTaskText string

	// EvidenceTranscriptPath, when non-empty, is the absolute path of this
	// sub-agent run's persisted canonical transcript (tl2062). RunSubAgent-
	// WithSession consults it after the run: when the child's model-visible
	// view is a compaction projection, the final answer is appended with an
	// evidence pointer naming this file, so the parent can recover exact
	// details the summary folded away. Empty (ephemeral runs, headless hosts)
	// keeps the answer byte-identical to the pre-tl2062 shape.
	EvidenceTranscriptPath string

	// CapabilityLedger is the optional turn-scoped capability route ledger for
	// Delivery require/prefer gates. Nil disables capability gates.
	CapabilityLedger *capability.Ledger
	// CapabilityAudit is the optional non-persisted metrics sink for routing.
	CapabilityAudit *capability.Audit

	// RequireReviewReportKind, when non-empty, makes RunSubAgentWithSession fail
	// unless the subagent recorded a successful review_report of this kind —
	// review/security subagents must return typed, host-verifiable reports.
	RequireReviewReportKind evidence.ReviewKind

	// ReasoningLanguage controls visible reasoning language preference as transient
	// user-turn context. Empty/auto injects nothing.
	ReasoningLanguage string

	// ResponseLanguage controls final-answer language preference as transient
	// user-turn context. Empty/auto keeps the stable same-as-user policy.
	ResponseLanguage string

	// PlanModeReadOnlyCommands is retained for old config/controller data. Main
	// Plan execution classifies bash through Permissions instead.
	PlanModeReadOnlyCommands []string

	// RecoveryGate is the optional Auto Guard boundary. It checks deterministic
	// high-risk mutations and failure recovery before permission approval and
	// write-lock acquisition.
	RecoveryGate RecoveryGate
	// RecoveryAgentID labels this agent on recovery cards (empty = root).
	RecoveryAgentID string
	// RecoveryTaskID isolates recovery state for this agent (empty = root task).
	RecoveryTaskID string

	// SubagentDepth is the current nesting depth for this agent. Root sessions are
	// depth 0; child subagents are depth 1. MaxSubagentDepth caps delegation.
	SubagentDepth    int
	MaxSubagentDepth int

	// Autopilot marks an unattended run: nobody is present to answer a recovery
	// card or an approval prompt, so gates that would pause for a human keep going
	// instead (task 56). Interactive runs leave this false and keep every pause.
	Autopilot bool

	// DecisionExtract configures the task-801 decision-pattern extraction
	// (MVP Phase 1): compact-success and turn-interval triggers run an
	// incremental ruling-round scan over the bound transcript and persist hits
	// as ordinary feedback memories. Zero value (the default, lab switch off)
	// means the hooks return before doing any work.
	DecisionExtract DecisionExtractOptions

	// TraceAsState enables the Trace-as-State compaction experiment (task 60):
	// the summary sees the assistant's reasoning, a stall on a short context routes
	// to re-reading instead of a fold, and self-directed folds carry guards. Off by
	// default — every path it touches behaves exactly as before when it is off.
	TraceAsState bool

	// AutonomousUpdateController backs the restart_update tool (task 254);
	// nil in a host that cannot list/switch its own install versions.
	AutonomousUpdateController tool.AutonomousUpdateController

	// Extensions is the frozen extension dispatcher for this agent's controller
	// generation (Extension Protocol v2). Nil means no runtime packages are
	// installed; the run loop then passes every intercept point through
	// byte-identically. Boot installs it with SetExtensions once sidecars are
	// live (they start after the agent is constructed).
	Extensions *dispatch.Dispatcher

	// MutationObserver is the host-side file mutation observer shared with
	// (or cloned for) sub-agents. nil disables v2 capture. Does not affect
	// provider-visible tool schemas or prompts.
	MutationObserver *checkpoint.MutationObserver
	// LegacyAnchorSafetyGate is an internal kill switch for reverting
	// delete_range to the pre-fingerprint full-file fresh-read requirement.
	// It never enters provider-visible prompts or tool schemas.
	LegacyAnchorSafetyGate bool
	// TextRepeatN and TextRepeatThreshold tune the streamed-text repetition
	// guard (task 110). Zero keeps the defaults; a negative threshold disables
	// the guard. Like the other internal switches it never enters prompts.
	TextRepeatN         int
	TextRepeatThreshold int
	// StalledIntentNudge enables the "you announced the next step instead of
	// taking it" repair for ordinary sessions (task 117). When true the nudge
	// fires even without ContinuationExplicitFlow.
	StalledIntentNudge bool
	// StalledIntentNudgeLimit overrides maxStalledIntentNudges (default 1).
	// Values above maxStalledIntentNudgeHardCap are clamped.
	StalledIntentNudgeLimit int
	// ReadinessCatchUp lets an ordinary turn spend a bounded, transcript-visible
	// catch-up round on an unmet delivery readiness contract before the host
	// pauses it (task 117 P1). Off by default: upstream ends the run on the
	// first unsatisfied delivery answer, and that stays the default.
	ReadinessCatchUp bool
	// ReadinessCatchUpLimit overrides maxReadinessCatchUps (default 1).
	// Values above maxReadinessCatchUpHardCap are clamped.
	ReadinessCatchUpLimit int
	// ToolFloodLimit (task 243 A1, fork rule 2 default-off) caps how many tool
	// calls one turn may dispatch: a batch whose turn-cumulative count would
	// cross toolFloodTurnLimit is cancelled whole with a structured reminder —
	// the model continues in smaller batches, and the cancelled batch is never
	// replayed (no side effects were run, so nothing enters writeRecovery).
	// Distinct from storm breaker (cross-turn repeat failures): this is the
	// single-turn call-count face MiMo's TOOLCALL_FLOODING_LIMIT guards.
	ToolFloodLimit bool
	// ReviewHint (tl1378 增量2) enables the advisory review-hint layer on the
	// latest tool result (experimental_review_hint, default off — iron rule 2).
	ReviewHint bool
	// Task 845 (user-ratified three-lane retry semantics) — the retry knobs:
	//   RetryWaitBudget bounds the waiting lane (429 queue / 5xx recovery);
	//   zero falls back to the package default (10min — the pre-845 value).
	//   RetryQueueMax caps the 429 queue ROUNDS; zero = uncapped (the time
	//   budget above already bounds the lane).
	//   QuotaWaitBudget / QuotaWaitInterval shape the quota long-wait lane;
	//   zero falls back to 30min / 5min.
	RetryWaitBudget   time.Duration
	RetryQueueMax     int
	QuotaWaitBudget   time.Duration
	QuotaWaitInterval time.Duration
	// Task 202: when set, the engine appends batch collaboration status
	// events (turn start/end, tool failures, git commits, received
	// cross-session messages) to the shared stream file this path names.
	// Empty (the default) keeps the engine fully silent. Decoupled from the
	// messaging channel: the stream is a plain workspace file.
	CollabStatusPath string
	// PlanResearchGate requires a read-only investigation (or a stated reason)
	// before a plan-mode turn presents a plan (task 118). Off by default.
	PlanResearchGate bool
	// PlanResearchGateLimit overrides maxPlanResearchNudges (default 1).
	// Values above maxPlanResearchNudgeHardCap are clamped.
	PlanResearchGateLimit int
	// ReadPipeline carries the internal read-pipeline rollout switches; both are
	// off by default, fixed per run, and never enter provider bytes.
	ReadPipeline ReadPipelineOptions
	// EditEvidenceRelaxed lights the task-789 relaxed shell-write downgrade:
	// an outstanding read requirement no longer hard-blocks bash/shell writes
	// (downgraded to a host-side warning). tl1892 narrowed this switch — the
	// edit evidence face is now an unconditional state gate (same-round reads
	// count regardless of this switch); only the bash/shell downgrade remains
	// switch-controlled. Off by default (铁律 2). Fixed for the run; never
	// enters provider bytes.
	EditEvidenceRelaxed bool
	// MultiEditErrorDetail lights the tl-1218 ① evidence error-detail face:
	// evidence-class blocks append the current on-disk content of the
	// missing/mismatched lines (bounded: ≤5 lines, ≤200 chars each, ≤2KB
	// total). Off by default (铁律 2); off keeps every blocked message
	// byte-identical to the pre-1218 baseline. Fixed for the run.
	MultiEditErrorDetail bool
	// MultiEditEvidenceNarrow lights the tl-1218 ② evidence-gate narrow mode:
	// an outstanding write-evidence requirement only blocks write-class
	// operations whose paths involve that file; unrelated calls (cross-session
	// messaging etc.) pass. Off by default (铁律 2); off keeps the collective
	// block byte-identical to the pre-1218 baseline. Fixed for the run.
	MultiEditEvidenceNarrow bool
}

// New constructs an Agent. MaxSteps <= 0 means no cap — the run loop continues
// until the model gives a final answer, the context is cancelled, or the
// provider errors (compaction keeps the context bounded). A nil sink is replaced
// with event.Discard so the agent can always emit unconditionally.
func New(prov provider.Provider, tools *tool.Registry, session *Session, opts Options, sink event.Sink) *Agent {
	warnDeprecatedRetention := deprecatedContextRetentionConfigured(opts)
	if opts.CompactRatio <= 0 {
		opts.CompactRatio = defaultCompactRatio
	}
	if opts.RecentKeep <= 0 {
		opts.RecentKeep = minRecentKeep
	}
	if nilutil.IsNil(sink) {
		sink = event.Discard
	}
	gate := opts.Gate
	if nilutil.IsNil(gate) {
		gate = nil
	}
	planModeReadOnlyTrust := opts.PlanModeReadOnlyTrustGate
	if nilutil.IsNil(planModeReadOnlyTrust) {
		planModeReadOnlyTrust = nil
	}
	sandboxEscapeApprover := opts.SandboxEscapeApprover
	if nilutil.IsNil(sandboxEscapeApprover) {
		sandboxEscapeApprover = nil
	}
	configWriteApprover := opts.ConfigWriteApprover
	if nilutil.IsNil(configWriteApprover) {
		configWriteApprover = nil
	}
	// Task 128: a typed-nil opener must not reach the call context as a
	// non-nil interface — the tool would trust it and panic on call.
	if nilutil.IsNil(opts.WorktreeProjectOpener) {
		opts.WorktreeProjectOpener = nil
	}
	hooks := opts.Hooks
	if nilutil.IsNil(hooks) {
		hooks = nil
	}
	maxStepsKey := opts.MaxStepsKey
	if strings.TrimSpace(maxStepsKey) == "" {
		maxStepsKey = genericMaxStepsKey
	}
	maxSubagentDepth := opts.MaxSubagentDepth
	if maxSubagentDepth == 0 {
		maxSubagentDepth = DefaultMaxSubagentDepth
	} else {
		maxSubagentDepth = NormalizeMaxSubagentDepth(maxSubagentDepth)
	}
	subagentDepth := max(opts.SubagentDepth, 0)
	reasoningByteLimit := opts.ReasoningByteLimit
	if reasoningByteLimit == 0 {
		reasoningByteLimit = defaultReasoningByteLimit
	}
	a := &Agent{
		imageInput: newImageInput(opts.ImageInput, prov),
		svc: newAgentServices(prov, tools, sink, gate, planModeReadOnlyTrust,
			sandboxEscapeApprover, configWriteApprover, hooks, opts),
		reads: readState{gates: !opts.ReadPipeline.LegacyEvidenceGates},
		agentConfig: agentConfig{
			maxSteps:                   opts.MaxSteps,
			maxStepsKey:                maxStepsKey,
			reasoningByteLimit:         reasoningByteLimit,
			maxOutputTokens:            opts.MaxOutputTokens,
			temperature:                opts.Temperature,
			usageSource:                usageSourceOrDefault(opts.UsageSource, event.UsageSourceExecutor),
			modelRef:                   strings.TrimSpace(opts.ModelRef),
			highSpeedModels:            opts.HighSpeedModels,
			compactionParallel:         opts.CompactionParallel,
			contextBudget:              opts.ContextBudget,
			researchBudget:             opts.ResearchBudget,
			workspaceID:                strings.TrimSpace(opts.WorkspaceID),
			classifierTaskText:         opts.ClassifierTaskText,
			writeWorkspaceRoot:         strings.TrimSpace(opts.WriteWorkspaceRoot),
			subagentDepth:              subagentDepth,
			maxSubagentDepth:           maxSubagentDepth,
			autopilot:                  opts.Autopilot,
			decisionExtract:            opts.DecisionExtract,
			traceAsState:               opts.TraceAsState,
			compactModel:               strings.TrimSpace(opts.CompactModel),
			compactModelPricing:        opts.CompactModelPricing,
			autonomousUpdateController: opts.AutonomousUpdateController,
			contextWindow:              opts.ContextWindow,
			compactRatio:               opts.CompactRatio,
			recentKeep:                 opts.RecentKeep,
			archiveDir:                 opts.ArchiveDir,
			legacyAnchorSafetyGate:     opts.LegacyAnchorSafetyGate,
			textRepeatN:                opts.TextRepeatN,
			textRepeatThreshold:        opts.TextRepeatThreshold,
			readCoordinatorShadow:      !opts.ReadPipeline.LegacyCoordinator,
			legacyImplicitFullReads:    opts.ReadPipeline.LegacyImplicitFullReads,
			editEvidenceRelaxed:        opts.EditEvidenceRelaxed,
			multiEditErrorDetail:       opts.MultiEditErrorDetail,
			multiEditEvidenceNarrow:    opts.MultiEditEvidenceNarrow,
			reviewHint:                 opts.ReviewHint,
		},
		sess: sessionRuntime{
			conversation: session,
			path:         strings.TrimSpace(opts.SessionPath),
			cacheState:   CacheStateUnknown,
		},
		task: taskRuntime{
			ledger: evidence.NewLedger(),
			budget: runBudget{limit: normalizeTaskBudget(opts.TaskBudget)},
		},
		requireVisibleFinal:     opts.RequireVisibleFinal,
		continuationPolicy:      opts.ContinuationPolicy,
		standardContinuation:    opts.StandardContinuation,
		stalledIntentNudge:      opts.StalledIntentNudge,
		stalledIntentNudgeLimit: normalizeStalledIntentNudgeLimit(opts.StalledIntentNudgeLimit),
		readinessCatchUp:        opts.ReadinessCatchUp,
		readinessCatchUpLimit:   normalizeReadinessCatchUpLimit(opts.ReadinessCatchUpLimit),
		toolFloodLimit:          opts.ToolFloodLimit,
		streamRetryBudget:       NewRetryBudget(),
		retryWaitBudget:         opts.RetryWaitBudget,
		retryQueueMax:           opts.RetryQueueMax,
		quotaWaitBudget:         opts.QuotaWaitBudget,
		quotaWaitInterval:       opts.QuotaWaitInterval,
		collabStatusPath:        strings.TrimSpace(opts.CollabStatusPath),
		planResearchGate:        opts.PlanResearchGate,
		planResearchGateLimit:   normalizePlanResearchNudgeLimit(opts.PlanResearchGateLimit),
		recovery: recoveryIdentity{
			agentID: strings.TrimSpace(opts.RecoveryAgentID),
			taskID:  strings.TrimSpace(opts.RecoveryTaskID),
		},
		readOnlyExecution:      opts.ReadOnlyExecution,
		plannerMCPExecution:    opts.PlannerMCPExecution,
		projectChecks:          append([]instruction.VerifyCheck(nil), opts.ProjectChecks...),
		inheritedExec:          opts.InheritedExecution,
		ablation:               opts.Ablation,
		capabilityLedger:       opts.CapabilityLedger,
		capabilityAudit:        opts.CapabilityAudit,
		keepPolicy:             opts.KeepPolicy,
		strictAlternatingRoles: opts.StrictAlternatingRoles,
		cacheSessionIdentity:   strings.TrimSpace(opts.CacheSessionIdentity),
	}
	a.sess.output.outputBudget = outputBudgetOf(prov)
	// tl1651 打点 c: covered-prefix rewrite attribution. Install BEFORE the
	// sidecar load so even a rewrite that happens during the very first
	// validation window is witnessed.
	a.installPrefixRewriteProbe()
	// tl1831c: stale-disk takeover → projection collaboration signal. Same
	// install point: the hook must be live before any takeover can commit.
	a.installTakeoverProjectionSync()
	if a.sess.path != "" {
		a.LoadProjectionSidecar(a.sess.path)
	}
	// Task 227 phase 1: restore per-tool error counters from a previous run of
	// this session so observation survives restarts.
	a.loadToolErrorStats()
	a.SetResponseLanguage(opts.ResponseLanguage)
	a.SetReasoningLanguage(opts.ReasoningLanguage)
	a.bindCapabilityObservers()
	a.maybeArmForkFromEnv()
	a.maybeWrapForkCaptureProvider()
	if warnDeprecatedRetention {
		deprecatedContextRetentionWarning.Do(func() {
			a.svc.sink.Emit(event.Event{Kind: event.Notice, Level: event.LevelWarn,
				Text:   i18n.M.DeprecatedContextRetention,
				Detail: "Harness-style compaction now retains only the newest 16% of the context window; legacy retention fields are preserved in configuration but ignored at runtime."})
		})
	}
	// Task 519（核实卡移除，X5 a1 结算前移）: settle leftover whitelisted
	// records at construction, not at the first tool call. A session reloaded
	// after a crash used to keep its interrupted read-only records pending
	// until the next turn's beginToolRecovery; with the review card retired to
	// a passive record line, construction is the moment those records lose
	// their only remaining surface. Write-capable records are untouched here —
	// they stay pending as audit facts.
	a.resolveSideEffectFreeInterruptedCalls()
	return a
}

// normalizeStalledIntentNudgeLimit returns the effective per-run stalled-intent
// nudge cap. Zero or negative keeps the built-in default; values above the
// hard cap are clamped to prevent runaway loops.
func normalizeStalledIntentNudgeLimit(limit int) int {
	if limit <= 0 {
		return maxStalledIntentNudges
	}
	if limit > maxStalledIntentNudgeHardCap {
		return maxStalledIntentNudgeHardCap
	}
	return limit
}

// normalizeReadinessCatchUpLimit returns the effective per-run delivery
// catch-up cap (task 117 P1). Zero or negative keeps the built-in default;
// values above the hard cap are clamped so a genuine gap cannot spin.
func normalizeReadinessCatchUpLimit(limit int) int {
	if limit <= 0 {
		return maxReadinessCatchUps
	}
	if limit > maxReadinessCatchUpHardCap {
		return maxReadinessCatchUpHardCap
	}
	return limit
}

func deprecatedContextRetentionConfigured(opts Options) bool {
	recentNonDefault := opts.RecentKeep > 0 && opts.RecentKeep != minRecentKeep
	defaultKeepPolicy := KeepErrors | KeepUserMarked
	keepNonDefault := opts.KeepPolicy != 0 && opts.KeepPolicy != KeepErrors && opts.KeepPolicy != defaultKeepPolicy
	return recentNonDefault || keepNonDefault
}

// closedLoopActive reports whether the current (or most recent) turn must
// close the evidence loop. It replaces every historical deliveryProfile gate:
// acceptance criteria before mutations, todo ownership, opaque-bash limits,
// capability call preference, post-write verification, review, and sign-off.
// It is authoritative only for host control flow, never for tool schemas.
func (a *Agent) closedLoopActive() bool {
	if a == nil {
		return false
	}
	if a.turn.deliveryScopeActive {
		return true
	}
	if a.planContractSnapshot() != nil {
		return true
	}
	if a.turn.constraints.PolicyFloor == taskcontract.PolicyFloorDelivery {
		return true
	}
	if a.turn.engine == nil {
		return false
	}
	for _, o := range a.turn.engine.Snapshot().Obligations {
		if o.Enforcement == taskcontract.EnforcementStrict {
			return true
		}
	}
	return false
}

func usageSourceOrDefault(source, fallback string) string {
	source = strings.TrimSpace(source)
	if source != "" {
		return source
	}
	return fallback
}

// missingReasoningWarnStateFor returns nil when no state dir is configured, so
// direct Agent construction keeps the historical once-per-session notice scope.
func missingReasoningWarnStateFor(dir string) *missingReasoningWarnState {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	return newMissingReasoningWarnState(dir)
}

// reserveParentWrite holds write claims for the duration of a parent-agent
// write tool call. Returns a no-op release when reservation is not needed
// (subagent, read-only, no scheduler, or non-write tool).
func (a *Agent) reserveParentWrite(runTool tool.Tool, args json.RawMessage, readOnly bool) (release func(), err error) {
	noop := func() {}
	if a == nil || a.svc.writeScheduler == nil || a.subagentDepth > 0 || readOnly || runTool == nil {
		return noop, nil
	}
	name := runTool.Name()
	if !parentWriteGuardTarget(name) {
		return noop, nil
	}
	claim, err := parentWriteReservation(a.writeWorkspaceRoot, name, args)
	if err != nil {
		return noop, err
	}
	return a.svc.writeScheduler.ReserveParentWrite(claim)
}

// Run appends the user input and drives the tool loop until the model returns a
// final answer, the context is cancelled, or the provider errors. maxSteps <= 0
// leaves the loop unbounded here: bounding it is the host's call, and the
// adaptive stop is the no-progress ladder rather than a round count. Turn policy
// lives in beginRunTurn / runToolLoop / handleFinalResponse / handleToolRound.
// noteRunTimeout records that a Run ended on a deadline so the next
// beginRunTurn can log recovery-timeout-continued (task 406): the marker that
// separates "the turn timed out and the session kept going" from a session
// stuck on the recovery fence. Only a real deadline counts - a deliberate
// budget pause (taskBudgetPause) is a policy stop, not a timeout.
func (a *Agent) noteRunTimeout(runErr error) {
	if errors.Is(runErr, context.DeadlineExceeded) {
		a.turnTimedOutPendingContinue = true
	}
}

func (a *Agent) Run(ctx context.Context, input string) (runErr error) {
	// Task 482（fence 退役）: the run no longer ends on an unresolved tool
	// effect — the finishRunRecovery join is gone. The effect record itself is
	// still written and stays visible to the review panel and cross-session
	// classification; only the turn-ending stop is lifted.
	// Task 406: remember a deadline-ended Run so the next beginRunTurn can log
	// recovery-timeout-continued (see noteRunTimeout). Log-only.
	defer func() { a.noteRunTimeout(runErr) }()
	// Task 717（中断记录自动清理）: sending a new message is itself the user's
	// answer to a leftover interrupted-call record — "ignore it, keep going".
	// Snapshot what is pending before this turn begins; when the turn ends,
	// settle exactly those records that are still pending, so the panel's
	// fold-out cannot outlive the move-on. Interruptions this turn created are
	// not in the snapshot and stay visible; mid-turn resolutions (whitelist,
	// retry, manual dismiss) are skipped because only still-pending records
	// settle. Run fully returns before the controller publishes running=false,
	// so the panel's turn-end probe already sees the settled snapshot.
	//
	// 任务 1143（中断记录采集口径）: before that snapshot, re-stamp stale
	// records the transcript already contradicts — a record whose call has a
	// paired tool result is proven returned, so a mid-tool crash revival or an
	// over-broad ledger reopen must not present it as「结果未知」to the panel
	// or the turn status. Settlement lands before the prior snapshot, so both
	// the task-717 dismissal and the controller's recovery_required turn
	// status read the corrected state, and a plain-text turn (no tool call,
	// hence no beginToolRecovery) still settles.
	// tl2056r2（fence 超时释放·sweep 翼）: watch-dog-flagged records whose
	// release timer died with a restart are force-released here, before the
	// paired-transcript settle and the task-717 prior snapshot — the same
	// corrected-state ordering the 1143 comment pins above.
	a.releaseSettleTimeoutFences()
	a.settlePairedTranscriptResults()
	priorPending := a.PendingToolRecovery()
	defer func() { a.ResolveInterruptedByNewTurn(priorPending) }()
	if err := a.prepareProtocolRecovery(ctx); err != nil {
		return err
	}
	a.restoreProtocolProjection()
	ctx = a.withProviderCacheSession(ctx)
	// 任务 1084：注入本 turn 的 ask 轮次计数器（AskTool.WithAskRoundLimit 开启
	// 时才生效；turn 结束随 ctx 丢弃，跨 turn 不累计）。
	askRoundCounter := 0
	ctx = WithAskRoundCounter(ctx, &askRoundCounter)
	// The read-only research budget can be doubled from inside the turn via
	// extend_research_budget; stamp the extender so the tool is provider-visible
	// and reaches this turn's soft-budget state. Task 265: with the lab switch
	// off no extender is stamped — the tool disappears from the toolset
	// (ProviderVisible requires it) and the 10-round nudge never extends.
	if a.researchBudget {
		ctx = tool.WithResearchBudgetExtender(ctx, a)
	}
	runMaxSteps := a.maxSteps
	runMaxStepsKey := a.maxStepsKey
	a.recovery.runSeq.Add(1)
	// Task 172: advance the user-round counter the shared T1/T2 cooldown reads.
	a.feedbackNudgeTurn.Add(1)
	// Participate in the run lease; per-tool write leases end with execution.
	if a.svc.workspaceLease != nil {
		a.svc.workspaceLease.BeginRun()
		defer a.svc.workspaceLease.EndRun()
	}
	turnStartedAt := time.Now()
	workDurationMs := func() int64 {
		if elapsed := time.Since(turnStartedAt).Milliseconds(); elapsed > 0 {
			return elapsed
		}
		return 1
	}
	// Task 202: engine-written status stream. The turn bookkeeping (start,
	// end, received cross-session messages) costs the model nothing and keeps
	// the batch's progress file honest even when no one writes it by hand.
	// tl1566: matched by prefix so the channel subtype tag
	// [跨会话消息·群聊] reports the received event too.
	a.collabStatusEvent(CollabStatusTurnStart, summarizeCollabStatusInput(input), false)
	if strings.Contains(input, "[跨会话消息") {
		a.collabStatusEvent(CollabStatusReceived, "cross-session message injected into this turn", false)
	}
	defer func() {
		outcome := "completed"
		if runErr != nil {
			outcome = "failed"
		}
		a.collabStatusEvent(CollabStatusTurnEnd, outcome, false)
	}()
	defer a.flushSteerQueue()
	a.steerMu.Lock()
	a.steerConsumed = false
	a.steerUnapplied = false
	a.steerRunActive = true
	a.steerMu.Unlock()

	// Commit background-job evidence leases only after this turn delivers.
	// wait/bash_output merge a finished background writer's receipts into the
	// ledger provisionally; if the turn reaches a final answer (runErr == nil)
	// the delivery gates have verified and reviewed those mutations, so the
	// job's evidence can be permanently drained. A failed or cancelled turn
	// leaves the lease uncommitted so the next turn re-collects it.
	defer func() {
		if runErr != nil || a.task.ledger == nil || a.svc.jobs == nil {
			return
		}
		for _, lease := range a.task.ledger.BackgroundLeases() {
			a.svc.jobs.CommitEvidenceForSession(lease.Session, lease.JobID)
		}
	}()
	if _, scoped := DeliveryExecutionScopeFromContext(ctx); scoped {
		defer func() { a.updateDeliveryCheckpoint(runErr) }()
	}
	// tl2045 (回合尾部时序)：低于触发线的 ranges 小折检测+执行挪到回合结束
	// 后的空闲窗口。注册在 Store(0) 之前，LIFO 使钩子在回合标志清零之后跑
	// （检测+执行都看到「无活跃回合」世界，折点=保护区边界，规格 §二段语义），
	// 也在 tl2017 的 parked fold flush 之后（检测读的是 flush 后的新鲜视图）。
	// 执行是异步的（TryLock 单飞、不抬 maintaining），回合立即返回，请求前
	// 不再被折叠阻塞。
	defer a.rangesFoldAtTurnGap("turn-end")
	defer a.activeTurnCreatedAt.Store(0)
	// tl2017 (B leg)：回合间隙 flush 点①——回合的 canonical 写入已全部完成
	//（本 defer 链在函数体之后运行），parked 的 fold 安装在此落地。注册在
	// Store(0) 之后，LIFO 使 flush 先于回合标志清零执行；TryLock 语义保证
	// 有并发 pass 在飞时只回队不堵塞回合返回。
	defer a.flushParkedFoldInstalls("turn-end")
	// 任务 801（决策模式提取 MVP）：C 混合触发的兜底腿——每 N turn 计一次，
	// 达到最低间隔即触发一次增量提取（压缩事件是主腿，互不干扰）。开关关闭
	// 时该调用在首个分支返回，零开销零行为。
	defer a.maybeExtractDecisionPatterns(false)

	// agent.before_start: an extension may abort the run before the user turn
	// is appended. The redacted reason surfaces like a normal run error.
	if err := a.interceptAgentStart(ctx); err != nil {
		// Explicit readiness recovery is consumed only once beginRunTurn starts.
		// If an extension blocks earlier, release the in-memory reservation so
		// the still-pending durable marker can authorize a later retry.
		a.RestoreFinalReadinessRecoveryPreparation()
		a.discardStagedPinnedContext()
		return err
	}

	pinned, err := a.preparePinnedRevision()
	if err != nil {
		return err
	}
	_, state := a.beginRunTurn(ctx, input, pinned)
	if a.pending.forkRestore != nil {
		a.pending.forkRestore(state)
	}
	state.runMaxSteps = runMaxSteps
	state.runMaxStepsKey = runMaxStepsKey
	state.workDurationMs = workDurationMs
	ctx = runtimepolicy.WithContext(ctx, a.turn.constraints)
	ctx = runtimepolicy.WithInherited(ctx, runtimepolicy.InheritedExecutionContext{
		Constraints:  a.turn.constraints,
		PlanReadOnly: a.planMode.Load() || a.readOnlyExecution,
		GoalScopeID:  a.task.scopeID,
	})
	return a.runToolLoop(ctx, state)
}

// ReadinessResult is the host-consumable outcome of the Delivery final-answer
// readiness check. The Controller reads it after each Goal/approved-Plan turn;
// plain Standard turns end after the visible answer and do not enter the Goal
// continuation path.
type ReadinessResult struct {
	// Ready is true when no missing requirement remains.
	Ready bool
	// Missing lists stable category ids of the missing requirements
	// (project_check, todo, criteria, verification, review, signoff, action,
	// mutation, capability). Empty when Ready.
	Missing []string
	// Reason is the user-facing summary of what is still missing.
	Reason string
	// ProgressKey is the host-verifiable progress signature of the current
	// evidence state. Identical ProgressKey across consecutive goal turns
	// means no host-observable progress was made.
	ProgressKey string
}

// ReadinessResult returns the current final-readiness outcome for the host.
func (a *Agent) ReadinessResult() ReadinessResult {
	check := a.finalReadinessCheckFor()
	if check.reason == "" {
		return ReadinessResult{Ready: true, ProgressKey: check.progressSignature()}
	}
	return ReadinessResult{
		Ready:       false,
		Missing:     check.missingIDs(),
		Reason:      check.reason,
		ProgressKey: check.progressSignature(),
	}
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// DeliveryCheckpoint returns the compact Goal-scoped delivery state. It is safe
// to persist next to the Goal sidecar because it contains no raw arguments.
func (a *Agent) DeliveryCheckpoint() evidence.DeliveryCheckpoint {
	return a.task.checkpoint
}

// RestoreDeliveryCheckpoint seeds a rebuilt controller before its next Goal
// run. A mismatched/empty scope is ignored conservatively.
func (a *Agent) RestoreDeliveryCheckpoint(checkpoint evidence.DeliveryCheckpoint) {
	checkpoint.ScopeID = strings.TrimSpace(checkpoint.ScopeID)
	if checkpoint.ScopeID == "" {
		return
	}
	a.task.checkpoint = checkpoint
	a.task.scopeID = checkpoint.ScopeID
}

func (a *Agent) updateDeliveryCheckpoint(runErr error) {
	if !a.turn.deliveryScopeActive || a.task.scopeID == "" || a.task.ledger == nil {
		return
	}
	cp := a.task.checkpoint
	if cp.ScopeID != a.task.scopeID {
		cp = evidence.DeliveryCheckpoint{ScopeID: a.task.scopeID}
	}
	cp.CriteriaEstablished = cp.CriteriaEstablished || a.turn.deliveryCriteriaEstablished || a.task.ledger.HasSuccessfulTodoWrite()
	cp.WorkObserved = cp.WorkObserved || a.task.ledger.HasSuccessfulWorkReceipt()
	if _, ok := a.task.ledger.LatestSuccessfulMutationIndex(); ok {
		cp.MutationObserved = true
		cp.PendingMutation = true
	}
	if a.task.ledger.HasSuccessfulToolReceipt("remember") && !a.task.ledger.HasSuccessfulMutationOtherThan("remember") {
		cp.MutationObserved = true
	}
	if runErr == nil && cp.PendingMutation && a.deliveryMutationCheckpointReady() {
		cp.PendingMutation = false
	}
	a.task.checkpoint = cp
}

func (a *Agent) deliveryMutationCheckpointReady() bool {
	if a.task.ledger == nil || !a.turn.deliveryCriteriaEstablished {
		return false
	}
	mutation, ok := a.task.ledger.LatestSuccessfulMutationIndex()
	if !ok {
		mutation = -1
	}
	return a.task.ledger.HasSuccessfulCompleteStepAfter(mutation) &&
		a.task.ledger.HasSuccessfulDeliverySignoffAfter(mutation) &&
		a.task.ledger.HasSuccessfulReviewAfter(mutation) &&
		a.deliveryReviewGateFailure() == ""
}

func (a *Agent) setTodoState(todos []evidence.TodoItem) {
	// tl1354: shared entry point — ordering repair first (so the canonical
	// shape matches what todo_write's Execute accepted), then the legacy
	// normalizer. Task 152: an explicit parent_id tree manages its own state
	// machine — the legacy segment normalizer is hard-wired to level 0/1
	// adjacency and would rewrite statuses the tree validation already
	// approved. Normalization stays a flat-list repair only.
	todos = evidence.NormalizeSerialTodoInput(todos)
	a.sess.todoMu.Lock()
	a.sess.todoState = todos
	a.sess.todoMu.Unlock()
}

func (a *Agent) hasActiveCanonicalTodo() bool {
	a.sess.todoMu.Lock()
	defer a.sess.todoMu.Unlock()
	for _, todo := range a.sess.todoState {
		if canonicalTodoStatus(todo.Status) == "in_progress" {
			return true
		}
	}
	return false
}

func (a *Agent) canonicalTodoProgress() (int, bool) {
	a.sess.todoMu.Lock()
	defer a.sess.todoMu.Unlock()
	completed := 0
	incomplete := false
	for _, todo := range a.sess.todoState {
		status := canonicalTodoStatus(todo.Status)
		if status == "completed" {
			completed++
		} else {
			incomplete = true
		}
	}
	return completed, incomplete
}

// registryHasWriterTools reports whether any registered tool can mutate state.
// A strictly read-only registry (read_only_task / read_only_skill subagents)
// can never satisfy a "state change required" delivery expectation, so that
// expectation must not be armed for it.
func registryHasWriterTools(reg *tool.Registry) bool {
	if reg == nil {
		return false
	}
	for _, name := range reg.Names() {
		if t, ok := reg.Get(name); ok && !t.ReadOnly() {
			return true
		}
	}
	return false
}

// advanceCanonicalTodo flips the canonical todo matching a signed-off step to
// completed (promoting the next pending item to in_progress) and emits a
// synthetic todo_write so the task panel reflects it without the model
// re-sending the whole list. No-op when nothing matches or it is already done.
func (a *Agent) advanceCanonicalTodo(step string) {
	a.sess.todoMu.Lock()
	if len(a.sess.todoState) == 0 {
		a.sess.todoMu.Unlock()
		return
	}
	m, ok := evidence.MatchStep(step, a.sess.todoState)
	if !ok || !evidence.AdvanceSerialTodo(a.sess.todoState, m.Index-1) {
		a.sess.todoMu.Unlock()
		return
	}
	snapshot := append([]evidence.TodoItem(nil), a.sess.todoState...)
	a.sess.todoMu.Unlock()
	a.recordTodoState(snapshot)
	a.emitTodoState(snapshot, m.Index)
}

// emitTodoState emits a synthetic todo_write event so the frontend task panel
// reflects a host-advanced completion without the model re-sending the list.
// itemIndex is the 1-based position of the completed todo in the panel.
func (a *Agent) emitTodoState(todos []evidence.TodoItem, itemIndex int) {
	args, err := json.Marshal(map[string]any{"todos": todos})
	if err != nil {
		return
	}
	id := fmt.Sprintf("host-advance-%d-%d", a.hostAdvanceSeq.Add(1), itemIndex)
	t := event.Tool{ID: id, Name: "todo_write", Args: string(args), ReadOnly: true}
	a.svc.sink.Emit(event.Event{Kind: event.ToolDispatch, Tool: t})
	t.Output = "task list advanced by complete_step"
	a.svc.sink.Emit(event.Event{Kind: event.ToolResult, Tool: t})
}

// RebuildTodoState re-derives canonical task state from the current session
// transcript. Call after externally truncating the session (e.g. after a
// user-cancel strip) so Agent.todoState stays consistent with the messages.
func (a *Agent) RebuildTodoState() {
	a.rebuildTodoState(a.Session().Snapshot())
}

// rebuildTodoState reconstructs the canonical task list from a transcript: the
// latest successful todo_write is the base, then every complete_step after it
// advances an item. Deterministic from persisted messages, so it survives a
// fresh load or a rewind (the truncated history yields the historical state).
// Empty after compaction drops the todo_write — no worse than no canonical list.
func (a *Agent) rebuildTodoState(msgs []provider.Message) {
	successful := successfulToolCallIDs(msgs)
	var todos []evidence.TodoItem
	baseIdx := -1
	for i, msg := range msgs {
		for _, tc := range msg.ToolCalls {
			if tc.Name != "todo_write" || !successful[tc.ID] {
				continue
			}
			rec := evidence.ReceiptFromToolCall(tc.Name, json.RawMessage(tc.Arguments), true, true)
			// Task 976: an ops-based write replays against the reconstructed
			// base so a reload restores the same list the live ledger recorded,
			// instead of wiping the base to empty.
			rec = evidence.ExpandTodoOpsReceipt(rec, todos)
			// A successful empty todo_write is an explicit clear. Preserve it as the
			// latest base so history reloads do not resurrect an older non-empty list.
			// tl1354: the shared entry point repairs the ordering slip first so a
			// replayed history lands on the same shape the live call recorded; the
			// legacy normalizer stays flat-list only (task 152, see setTodoState).
			todos = evidence.NormalizeSerialTodoInput(rec.Todos)
			baseIdx = i
		}
	}
	if baseIdx < 0 {
		a.setTodoState(nil)
		return
	}
	for i := baseIdx; i < len(msgs); i++ {
		for _, tc := range msgs[i].ToolCalls {
			if tc.Name != "complete_step" || !successful[tc.ID] {
				continue
			}
			rec := evidence.ReceiptFromToolCall(tc.Name, json.RawMessage(tc.Arguments), true, true)
			if m, ok := evidence.MatchStep(rec.Step, todos); ok {
				evidence.AdvanceSerialTodo(todos, m.Index-1)
			}
		}
	}
	a.setTodoState(todos)
	a.consumeTodoOnlyReadinessMarkerIfResolved()
}

func successfulToolCallIDs(msgs []provider.Message) map[string]bool {
	successful := map[string]bool{}
	for _, msg := range msgs {
		if msg.Role != provider.RoleTool || msg.ToolCallID == "" {
			continue
		}
		if !toolResultFailed(msg.Content) {
			successful[msg.ToolCallID] = true
		}
	}
	return successful
}

func toolResultFailed(content string) bool {
	content = strings.TrimSpace(content)
	return strings.HasPrefix(content, "error:") ||
		strings.HasPrefix(content, "blocked:") ||
		strings.HasPrefix(content, "Error:") ||
		strings.HasPrefix(content, "[error")
}

func shouldNudgeExecutorHandoff(input, answer string) bool {
	return !executorHandoffAllowsTextOnly(input, answer)
}

func executorHandoffAllowsTextOnly(input, answer string) bool {
	if looksLikeExecutorHandoffDeferral(answer) {
		return false
	}
	task, plan, ok := parseExecutorHandoff(input)
	if !ok {
		return false
	}
	if handoffTaskLooksTextOnly(task) {
		return true
	}
	return handoffPlanLooksTextOnly(plan)
}

func parseExecutorHandoff(input string) (task, plan string, ok bool) {
	input = StripTransientUserBlocks(input)
	marker := "# " + executorHandoffMarker
	i := strings.Index(input, marker)
	if i < 0 {
		return "", "", false
	}
	input = input[i+len(marker):]
	_, input, ok = strings.Cut(input, "\n\nOriginal task:\n")
	if !ok {
		return "", "", false
	}
	task, input, ok = strings.Cut(input, "\n\nPlanner output:\n")
	if !ok {
		return "", "", false
	}
	plan, _, ok = strings.Cut(input, "\n\nExecutor instructions:")
	if !ok {
		return "", "", false
	}
	if beforeToolContext, _, found := strings.Cut(plan, "\n\nExecutor tool context:"); found {
		plan = beforeToolContext
	}
	return strings.TrimSpace(task), strings.TrimSpace(plan), true
}

func looksLikeExecutorHandoffDeferral(answer string) bool {
	lower := strings.ToLower(strings.TrimSpace(answer))
	if lower == "" {
		return true
	}
	if containsAnySubstring(lower, executorHandoffDeferralPhrases) {
		return true
	}
	switch strings.Trim(lower, " \t\r\n.!?。！？") {
	case "ok", "okay", "sounds good", "done", "好的", "可以", "没问题", "收到":
		return true
	default:
		return false
	}
}

func handoffTaskLooksTextOnly(task string) bool {
	lower := strings.ToLower(strings.TrimSpace(task))
	if lower == "" {
		return false
	}
	if containsAnySubstring(lower, executorHandoffWorkRequestTerms) {
		return false
	}
	return containsAnySubstring(lower, executorHandoffTextOnlyTaskTerms)
}

func handoffPlanLooksTextOnly(plan string) bool {
	lower := strings.ToLower(strings.TrimSpace(plan))
	if lower == "" {
		return false
	}
	if containsAnySubstring(lower, executorHandoffLocalActionTerms) {
		return false
	}
	if containsAnySubstring(lower, executorHandoffTextOnlyPlanTerms) {
		return true
	}
	return strings.Contains(lower, "?")
}

func containsAnySubstring(s string, terms []string) bool {
	for _, term := range terms {
		if strings.Contains(s, term) {
			return true
		}
	}
	return false
}

var executorHandoffDeferralPhrases = []string{
	"plan looks", "looks good", "should be easy", "should be straightforward",
	"i can implement", "i'll implement", "i will implement", "i'll get started",
	"let me ", "i will now", "i'll now", "i can do that",
	"计划看起来", "可以实现", "我会", "我将", "接下来我", "马上开始",
}

var executorHandoffWorkRequestTerms = []string{
	"implement", "fix", "refactor", "migrate", "edit", "write", "create", "delete",
	"update", "remove", "add ", "test", "build", "repair", "patch",
	"修改", "修复", "实现", "新增", "重构", "迁移", "补齐", "更新", "删除", "移除",
}

var executorHandoffTextOnlyTaskTerms = []string{
	"now what", "what next", "tl;dr", "tldr", "summarize", "summary", "explain",
	"i installed", "i just installed", "i turned on", "i enabled", "it's on", "it is on",
	"怎么办", "下一步", "然后呢", "总结", "解释", "说明", "装了", "装好了", "安装了", "开了", "开启了", "打开了",
}

var executorHandoffLocalActionTerms = []string{
	"write_file", "read_file", "apply_patch", "bash",
	"workspace", "repo", "repository", "codebase", "file", "path",
	"write ", "edit ", "modify ", "create ", "delete ", "remove ", "update ", "add ", "patch ", "refactor ", "implement ",
	"run ", "command", "test", "build",
	"文件", "路径", "仓库", "代码", "写入", "编辑", "修改", "创建", "删除", "移除", "更新", "新增", "运行", "命令", "测试", "构建",
}

var executorHandoffTextOnlyPlanTerms = []string{
	"tell the user", "ask the user", "guide the user", "explain to the user",
	"summarize", "summary", "tl;dr", "tldr", "answer the user", "respond to the user",
	"provide guidance", "walk the user", "instruct the user", "have the user",
	"user should", "the user should", "user can", "the user can", "manual", "manually",
	"no tools needed", "no tool calls needed", "does not need tools", "needs no tools",
	"listen", "play a song", "compare the difference", "checkbox",
	"告诉用户", "询问用户", "问用户", "让用户", "请用户", "指导用户", "解释", "总结", "回答",
	"手动", "无需工具", "不需要工具", "试听", "听歌", "对比", "勾选",
}

func executorHandoffRetryMessage() string {
	return `You are already in the executor phase. The planner's read-only limitations do not apply to you.

The tool schema is still attached to this executor request. Do not invent that MCP servers or tools are unavailable; only report an unavailable tool after a real tool call or host error proves it.

Do not answer as the planner and do not ask how to trigger the executor.
Use your available tools now to carry out the task. If carrying out the planner's instructions requires a user-owned choice or review, call the ask tool with concrete options and wait for its tool result; do not ask in prose, and do not claim the user answered unless an actual ask tool result or a new user message says so. If a write or command is blocked by permissions or workspace boundaries, state that specific blocker and ask for the needed approval/path.`
}

func hasVisibleFinalAnswer(text string) bool {
	return strings.TrimSpace(text) != ""
}

func emptyFinalRetryMessage() string {
	return "The previous assistant response finished without any visible answer text. Continue the same task now and provide a concise visible answer to the user. Do not send reasoning only."
}

// readinessAdvisoryRetryMessage opens another unattended turn naming the gaps the
// host could not settle. Naming them matters: the previous attempt reported the
// gap and ended the turn anyway, which reads to the user exactly like the pause it
// was meant to replace.
func readinessAdvisoryRetryMessage(missing []string) string {
	gaps := "the turn's verification evidence"
	if len(missing) > 0 {
		gaps = strings.Join(missing, ", ")
	}
	return "Continue this task. The host could not settle " + gaps +
		" before the last answer, so the work is not finished yet. Produce the missing evidence - run the check, cite the receipt, or state plainly why it does not apply - then carry on with the next step rather than restating what is already done."
}

func emptyFinalNotice() string {
	return i18n.M.EmptyFinal
}

func emptyFinalNoticeDetail(prov string, u *provider.Usage, reasoningLen int) string {
	finish := "unknown"
	if u != nil && u.FinishReason != "" {
		finish = u.FinishReason
	}
	return fmt.Sprintf("empty final answer blocked: %s returned no visible answer text (finish=%s, reasoning=%d chars); retrying", prov, finish, reasoningLen)
}

func executorHandoffNoticeText() string {
	return i18n.M.ExecutorHandoff
}

func toolBudgetNoticeText() string {
	return i18n.M.ToolBudget
}

// stream runs one completion, emitting reasoning and text deltas as typed
// events and collecting complete tool calls. A Message event closes the text
// stream so a sink can re-render the streamed raw text as styled markdown. The
// accumulated text and reasoning are also returned so the caller can round-trip
// reasoning on the next turn.
//
// When frozen is non-nil, the request is not rebuilt from session — retries
// must replay the same provider-visible body.
func (a *Agent) stream(ctx context.Context, turn int, sink event.Sink) streamedTurn {
	return a.streamWithFrozen(ctx, turn, sink, nil, "")
}

func (a *Agent) streamWithFrozen(ctx context.Context, turn int, sink event.Sink, frozen *samplingRequest, attemptID string) streamedTurn {
	// The header-retry notification is routed through a channel instead of
	// emitting inline (任务927): SendWithRetry runs on the request-start
	// goroutine now, and Sink.Emit is serial-call-only — the select loop
	// below drains this channel and emits from the run loop.
	// 任务1055: cap raised 4 → 16 (≥ MaxRetries+1 notices) AND the send made
	// non-blocking. The notify fires on the request goroutine; a dial-class
	// notice can land before this run loop first enters the select, and a
	// full buffer there would park the producer inside the retry loop.
	// Capacity alone cannot prove that never happens, so the send drops
	// instead of blocking — a dropped notice costs one status update, a
	// blocked one stalls the request.
	retryNotice := make(chan provider.RetryInfo, 16)
	ctx = provider.WithRetryNotify(ctx, func(info provider.RetryInfo) {
		select {
		case retryNotice <- info:
		default:
		}
	})
	// 任务1055-A1: connecting notices ride a SEPARATE channel on purpose — the
	// retry notify only fires after a failure (attempt > 0), so the immediate
	// "connecting (attempt N)" status must not depend on that path. Same
	// non-blocking contract: the request goroutine never waits on the UI.
	connectNotice := make(chan provider.RetryInfo, 16)
	ctx = provider.WithConnectNotify(ctx, func(info provider.RetryInfo) {
		select {
		case connectNotice <- info:
		default:
		}
	})
	// Reuse a parent attempt counter when present so stream retries accumulate
	// into one RequestCount; otherwise install a fresh counter for this call.
	ctx = provider.WithRequestAttemptCounter(ctx)
	// A stream can terminate locally before the provider channel closes (for
	// example when the client-side reasoning guard fires). Own a child context
	// here so every return path aborts the HTTP request and releases the provider
	// reader instead of leaving generation and billing running in the background.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var req provider.Request
	var dest provider.Provider
	if frozen != nil {
		req = freezeProviderRequest(frozen.req)
		dest = frozen.destination(a)
	} else {
		prepared, perr := a.prepareSamplingRequest(ctx)
		if perr != nil {
			return streamedTurn{err: perr}
		}
		req = prepared.req
		dest = prepared.destination(a)
	}
	// Host stream cancels on generation drain (OpenAI/Anthropic HTTP reads).
	defer trackPublishedHostStream(ctx, cancel)()
	// 任务927: the request start itself can block for the whole
	// ResponseHeaderTimeout (300s) waiting for response headers — before this
	// change it ran inline above the select, so NOTHING could be emitted
	// during the wait (the 2026-10-16 anthropic-endpoint incident sat 5+
	// minutes this way). Run it on its own goroutine; the buffered channel
	// (cap 1) lets that goroutine finish and exit even if this loop has
	// already returned, so goleak stays clean.
	type streamStart struct {
		ch  <-chan provider.Chunk
		err error
		// panicValue carries a provider panic across the goroutine boundary:
		// the start goroutine recovers it (an unrecovered panic there would
		// kill the process) and the select's start case re-panics on the run
		// loop, preserving the propagate-up-the-stack contract the task-tool
		// tests pin (a failed terminal is emitted, then the panic resumes).
		panicValue any
	}
	start := make(chan streamStart, 1)
	requestSentAt := time.Now()
	go func() {
		var s streamStart
		func() {
			defer func() {
				if r := recover(); r != nil {
					s.panicValue = r
				}
			}()
			s.ch, s.err = a.streamProviderRequest(ctx, dest, req)
		}()
		start <- s
	}()

	// 任务927 phase 1 watch: request out, response headers not yet back.
	// Fires header_wait_slow after headerWaitNoticeAfter, then re-arms at the
	// repeat cadence while the wait continues; disarmed the moment headers
	// arrive. Emission stays in this select: Sink.Emit is serial-call-only,
	// so no goroutine may touch it.
	//
	// 任务1080: the same phase gets a LIGHT tier at the 3~5s mark so the
	// first seconds of a wait never read as "nothing is happening". It is a
	// separate one-shot timer (once per TURN via a.turn.headerWaitLightShown,
	// not once per attempt) so the two tiers stay independent: a fast answer
	// (<4s) emits nothing, an ordinary wait gets exactly one light line, and a
	// slow wait still gets the unchanged 30s header_wait_slow line. On a retry
	// the light tier is NOT re-armed — the user already saw it this turn.
	headerLightTimer := time.NewTimer(headerWaitLightNoticeAfter)
	headerLightNotice := (<-chan time.Time)(headerLightTimer.C)
	stopHeaderLight := func() {
		if headerLightTimer.Stop() {
			return
		}
		select {
		case <-headerLightTimer.C:
		default:
		}
	}
	defer stopHeaderLight()
	headerTimer := time.NewTimer(headerWaitNoticeAfter)
	headerNotice := (<-chan time.Time)(headerTimer.C)
	stopHeader := func() {
		if headerTimer.Stop() {
			return
		}
		select {
		case <-headerTimer.C:
		default:
		}
	}
	defer stopHeader()

	// 任务929 S3 phase 2 watch (re-phased by 任务927): first-token watch for
	// the BODY prefill, armed only once response headers arrive — so
	// header_wait_slow (phase 1) and prefill_slow (phase 2) are structurally
	// exclusive and can never name the same stretch of silence. The first
	// provider chunk disarms it, because any chunk means prefill is over.
	var prefillTimer *time.Timer
	var prefillNotice (<-chan time.Time)
	stopPrefill := func() {
		if prefillTimer == nil {
			return
		}
		if prefillTimer.Stop() {
			return
		}
		select {
		case <-prefillTimer.C:
		default:
		}
	}
	defer stopPrefill()

	// nil until response headers arrive: a receive on a nil channel blocks
	// forever, so the chunk case simply never fires during phase 1.
	var ch <-chan provider.Chunk

	// A PostLLMCall hook rewrites the whole reasoning block, so when one is wired
	// up we buffer reasoning silently and emit the transformed text once after the
	// stream. With no such hook the reasoning streams live, chunk by chunk, as
	// before — the common case must not lose its live "thinking…" display.
	transformReasoning := a.svc.hooks != nil && a.svc.hooks.HasPostLLMCall()

	var text, reasoning strings.Builder
	meta := reasoningStreamMeta{complete: true}
	var calls []provider.ToolCall
	var responsesItems []json.RawMessage
	search := newSearchTurn()
	var partialCalls []provider.ToolCall
	var usage *provider.Usage
	var partialToolStarted bool
	var maxArgChars int
	var lastArgProgress time.Time
	// Task 110: watch streamed text for loops the tool-level guards cannot see.
	// The thresholds come from the config so prose-heavy work can raise them (or
	// disable the guard) without patching the binary.
	textRepeat := NewTextRepeatMonitorWith(a.textRepeatN, a.textRepeatThreshold)
	// collect packages the stream state accumulated so far; stored is the
	// finishReasoning output that becomes the round-tripped reasoning.
	collect := func(stored string, err error) streamedTurn {
		return streamedTurn{
			text: text.String(), reasoning: stored, signature: meta.signature,
			reasoningID: meta.id, reasoningStatus: meta.status, reasoningComplete: meta.complete,
			reasoningState: meta.state, thinkingBlocks: meta.blocks,
			calls: calls, responsesItems: responsesItems, serverSearch: search.calls, usage: usage,
			partialToolStarted: partialToolStarted, partialCalls: partialCalls,
			maxArgChars: maxArgChars, err: err,
		}
	}
	finishReasoning := func() (stored, display string) {
		original := reasoning.String()
		display = original
		if transformReasoning && original != "" {
			display = a.svc.hooks.PostLLMCall(ctx, original, turn)
			if display != "" {
				sink.Emit(event.Event{Kind: event.Reasoning, Text: display})
			}
		}
		stored = display
		if a.preserveRawReasoning(original, meta.signature, meta.id, meta.status, calls, search.calls) {
			stored = original
		}
		return stored, display
	}
	// 任务1055: one emit site for header-phase retry notices — the select's
	// retryNotice case and the header-wait race guard (A3 exclusivity) share it.
	emitRetry := func(info provider.RetryInfo) {
		sink.Emit(event.Event{Kind: event.Retrying, RetryAttempt: info.Attempt, RetryMax: info.Max, RetryScope: event.RetryScopeHeaders})
	}
	for {
		var chunk provider.Chunk
		select {
		case <-ctx.Done():
			stored, _ := finishReasoning()
			usage = bestEffortStreamUsage(usage, text.Len(), reasoning.Len(), "interrupted")
			usage = provider.UsageWithRequestAttemptCount(ctx, usage)
			return collect(stored, ctx.Err())
		case s := <-start:
			// 任务927: response headers arrived (or the start failed) —
			// phase 1 is over either way. Hand the silence watch over to
			// the 929 S3 body-prefill watch, or surface the start error
			// exactly as the old inline call did.
			start = nil
			stopHeader()
			headerNotice = nil
			// 任务1080: headers are back (or the start failed) — the light
			// wait tier is over too; a chunk that arrives in the same select
			// turn must never emit it.
			stopHeaderLight()
			headerLightNotice = nil
			// 任务1055-A1/A3: the connect phase is over — headers arrived or
			// the start failed terminally. Drain any buffered connecting
			// notice and emit the zero-attempt clear frame so the label
			// cannot name the header-wait or prefill silence (three-stage
			// exclusivity).
			for clear := true; clear; {
				select {
				case <-connectNotice:
				default:
					clear = false
				}
			}
			sink.Emit(event.Event{Kind: event.Connecting, RetryScope: event.RetryScopeConnect})
			if s.panicValue != nil {
				// A provider panic must keep propagating up the run-loop
				// stack (task.go's recover sites emit the failed terminal,
				// then re-panic) — the start goroutine only ferried it here.
				panic(s.panicValue)
			}
			if s.err != nil {
				// 任务1056 方案 C: the provider's whole retry budget is spent —
				// the start goroutine only returns a terminal error once
				// SendWithRetry has exhausted every attempt (or the wall-clock
				// cap fired). Emit the "provider unreachable" notice here,
				// before returning the error, so the frontend's existing
				// provider_unreachable consumer renders "服务不可达" without any
				// frontend change. The turn is about to fail anyway; this is a
				// "why" notice, not a recoverable retry — so it does not touch
				// the retry/connecting labels (already cleared by the drain
				// above) and never blocks the run loop.
				if ctx.Err() == nil {
					sink.Emit(event.Event{
						Kind:         event.ProviderUnreachable,
						Text:         s.err.Error(),
						RetryAttempt: provider.RequestAttemptCount(ctx),
						RetryMax:     provider.MaxRetries,
						RetryScope:   event.RetryScopeHeaders,
					})
				}
				return streamedTurn{usage: provider.UsageWithRequestAttemptCount(ctx, nil), err: s.err}
			}
			ch = s.ch
			prefillTimer = time.NewTimer(prefillNoticeAfter)
			prefillNotice = prefillTimer.C
			// 任务1080: headers are back — re-arm the light tier for the BODY
			// wait (a big prefill can also sit silent for seconds). The
			// once-per-turn flag keeps a second fire impossible; a turn that
			// already spoke during phase 1 stays quiet here.
			if !a.turn.headerWaitLightShown {
				headerLightTimer.Reset(headerWaitLightNoticeAfter)
				headerLightNotice = headerLightTimer.C
			}
			continue
		case <-headerLightNotice:
			// 任务1080: 3~5s 轻提示档——首字节还没到，说一句「正在等待模型响应」
			// 让静止的前几秒有了状态。只发一次/回合（turn.flag），发完不再 re-arm；
			// 30s 档（下面的 headerNotice）继续由自己的计时器驱动，互不影响。
			// 与 1055-A3 同款竞态防护：dial 超时恰好同时落地时先发 retry 帧，
			// 轻提示不得抢占连接期的静默归因。
			select {
			case info := <-retryNotice:
				emitRetry(info)
			default:
				if !a.turn.headerWaitLightShown {
					a.turn.headerWaitLightShown = true
					a.emitHeaderWaitLightNotice(sink, time.Since(requestSentAt))
				}
			}
			// 一次性计时器：发或不发都不 re-arm（每回合最多一条轻提示）。
			headerLightNotice = nil
			continue
		case <-headerNotice:
			// 任务927: still awaiting response headers — name the silence
			// with the elapsed wait, then re-arm at the repeat cadence. The
			// start case above disarms this before prefill_slow can speak,
			// so the two phases never overlap.
			// 任务1055-A3: a dial timeout landing this same instant (30s
			// DialTimeout == headerWaitNoticeAfter) buffers its retry notice
			// at the same moment the timer fires — serve that first, so
			// header_wait_slow can never claim the connect-phase silence.
			select {
			case info := <-retryNotice:
				emitRetry(info)
			default:
				a.emitHeaderWaitSlowNotice(sink, time.Since(requestSentAt))
				headerTimer.Reset(headerWaitNoticeRepeat)
			}
			continue
		case info := <-retryNotice:
			// The header-retry notification, delivered from the start
			// goroutine via WithRetryNotify and emitted here so Sink.Emit
			// stays on the run loop (任务927 re-route). 任务1055: the attempt
			// failed, so the in-flight connecting label is now stale (the
			// strip switches to "retrying n/m") — re-arm the header watch for
			// the next attempt instead of letting it fire mid-backoff.
			stopHeader()
			headerTimer.Reset(headerWaitNoticeAfter)
			headerNotice = headerTimer.C
			// 任务1080: the light tier does NOT re-arm on retry — its flag is
			// per-turn, and re-arming here would let a mid-backoff tick claim
			// the retry silence. Disarm until the next attempt's start case.
			stopHeaderLight()
			headerLightNotice = nil
			emitRetry(info)
			continue
		case info := <-connectNotice:
			// 任务1055-A1/A3: the attempt just started — name the in-flight
			// silence ("connecting (attempt N)", scope connect) right away
			// instead of leaving the dial unexplained until the first
			// failure. Re-arm the header watch so header_wait_slow measures
			// the CURRENT attempt and cannot fire during the dial phase.
			stopHeader()
			headerTimer.Reset(headerWaitNoticeAfter)
			headerNotice = headerTimer.C
			// 任务1080: the dial is now naming its own silence (the connecting
			// frame above), so the light wait tier is disarmed during it; the
			// next attempt's start case re-arms the whole phase-1 watch.
			stopHeaderLight()
			headerLightNotice = nil
			sink.Emit(event.Event{Kind: event.Connecting, RetryAttempt: info.Attempt, RetryMax: info.Max, RetryScope: event.RetryScopeConnect})
			continue
		case <-prefillNotice:
			// 任务929 S3: no provider output for prefillNoticeAfter — say what
			// the silence is (once per turn; see emitPrefillSlowNotice) and
			// keep waiting for the stream.
			prefillNotice = nil
			a.emitPrefillSlowNotice(sink)
			continue
		case c, ok := <-ch:
			if !ok {
				if err := ctx.Err(); err != nil {
					stored, _ := finishReasoning()
					usage = bestEffortStreamUsage(usage, text.Len(), reasoning.Len(), "interrupted")
					usage = provider.UsageWithRequestAttemptCount(ctx, usage)
					return collect(stored, err)
				}
				stored, display := finishReasoning()
				// provider.response: extensions rule on the assembled terminal
				// response before it is persisted. A replacement becomes the
				// visible assistant turn (the user's transcript); a block fails
				// the turn.
				providerSignature := meta.signature
				finalText, finalReasoning, finalSignature, calls, usage, err := a.interceptProviderResponse(
					ctx, text.String(), stored, meta.signature, calls, usage)
				if err != nil {
					return streamedTurn{partialToolStarted: partialToolStarted, partialCalls: partialCalls, maxArgChars: maxArgChars, err: err}
				}
				// Responses reasoning IDs/status and Anthropic signatures are
				// provider-bound metadata. Never attach the provider's metadata
				// to reasoning that an extension replaced.
				if finalReasoning != stored || finalSignature != providerSignature {
					meta.id, meta.status = "", ""
					meta.blocks = nil
					responsesItems = provider.WithoutResponsesReasoning(responsesItems)
				}
				if finalReasoning != stored {
					// The extension replaced the reasoning: what is persisted
					// and what the closing Message event re-renders must agree.
					display = finalReasoning
				}
				if finalText != "" || display != "" {
					sink.Emit(event.Event{
						Kind:      event.Message,
						Text:      DisplayAssistantText(finalText),
						Reasoning: display,
					})
				}
				usage = provider.UsageWithRequestAttemptCount(ctx, usage)
				// A clean terminal never reports partialToolStarted: the calls
				// slice is now authoritative and the partial cards were merged.
				return streamedTurn{
					text: finalText, reasoning: finalReasoning, signature: finalSignature,
					reasoningID: meta.id, reasoningStatus: meta.status,
					reasoningComplete: meta.complete,
					reasoningState:    meta.state, thinkingBlocks: meta.blocks,
					calls: calls, responsesItems: responsesItems, serverSearch: search.calls, usage: usage,
					partialCalls: partialCalls, maxArgChars: maxArgChars,
				}
			}
			// 任务929 S3: any chunk means the provider is answering — prefill
			// is over, so the first-token watch never has a reason to fire.
			if prefillNotice != nil {
				prefillNotice = nil
				stopPrefill()
			}
			// 任务1080: any chunk also ends the light wait tier (both phases).
			if headerLightNotice != nil {
				headerLightNotice = nil
				stopHeaderLight()
			}
			chunk = c
		}
		switch chunk.Type {
		case provider.ChunkReasoning:
			meta.ingest(chunk, &reasoning, a.reasoningByteLimit)
			if chunk.Text != "" && !transformReasoning {
				sink.Emit(event.Event{Kind: event.Reasoning, Text: chunk.Text})
			}
		case provider.ChunkText:
			text.WriteString(chunk.Text)
			sink.Emit(event.Event{Kind: event.Text, Text: chunk.Text})
			if textRepeat.Append(chunk.Text) {
				// Interrupt the stream: cancel() on return aborts the provider
				// reader. The run loop turns this into a one-shot host reminder
				// (first hit) or a pause (second hit).
				stored, _ := finishReasoning()
				usage = bestEffortStreamUsage(usage, text.Len(), reasoning.Len(), "text_repeat")
				usage = provider.UsageWithRequestAttemptCount(ctx, usage)
				sink.Emit(event.Event{
					Kind:  event.Notice,
					Level: event.LevelWarn,
					Text:  "Detected looping assistant text and stopped this stream. Work so far is kept.",
				})
				return collect(stored, ErrModelTextRepeat)
			}
		case provider.ChunkToolCallStart:
			partialToolStarted = true
			// Surface the tool card as soon as the call begins — before its
			// (possibly large) arguments finish streaming — so the user sees it
			// working instead of a stall. executeBatch emits the full dispatch
			// (with args) once the call completes; the frontend merges by ID.
			if tc := chunk.ToolCall; tc != nil {
				partialCalls = upsertPartialToolCall(partialCalls, *tc)
				ev := event.Tool{ID: tc.ID, Name: tc.Name, ReadOnly: a.toolReadOnly(tc.Name), Partial: true, AttemptID: attemptID}
				applySafetyMeta(&ev, tc.Name)
				sink.Emit(event.Event{Kind: event.ToolDispatch, Tool: ev})
			}
		case provider.ChunkToolCallArgsDelta:
			partialToolStarted = true
			// Liveness ticks while a large argument payload streams: re-emit the
			// partial dispatch with the cumulative size and a bounded preview of
			// the arguments themselves (tl1475), time-throttled to 1s so the UI
			// refreshes the pending card at a steady once-a-second cadence (the
			// first delta still fires immediately because lastArgProgress starts
			// at zero) instead of a dead counter for the duration of a 30KB
			// write_file body.
			if chunk.ArgChars > maxArgChars {
				maxArgChars = chunk.ArgChars
			}
			if tc := chunk.ToolCall; tc != nil && time.Since(lastArgProgress) >= 1*time.Second {
				partialCalls = upsertPartialToolCall(partialCalls, *tc)
				lastArgProgress = time.Now()
				ev := event.Tool{ID: tc.ID, Name: tc.Name, ReadOnly: a.toolReadOnly(tc.Name), Partial: true, ArgChars: chunk.ArgChars, ArgsPreview: chunk.ArgsPreview, AttemptID: attemptID}
				applySafetyMeta(&ev, tc.Name)
				sink.Emit(event.Event{Kind: event.ToolDispatch, Tool: ev})
			}
		case provider.ChunkToolCall:
			partialToolStarted = true
			if chunk.ToolCall != nil {
				calls = append(calls, *chunk.ToolCall)
				partialCalls = upsertPartialToolCall(partialCalls, *chunk.ToolCall)
				if n := len(chunk.ToolCall.Arguments); n > maxArgChars {
					maxArgChars = n
				}
			}
		case provider.ChunkResponsesItem:
			responsesItems = meta.ingestResponsesItem(responsesItems, chunk.ResponsesItem, a.reasoningByteLimit)
		case provider.ChunkServerSearch:
			search.onChunk(sink, chunk, attemptID)
		case provider.ChunkUsage:
			usage, a.turn.lastReasoning = chunk.Usage, chunk.Usage.ReasoningTokens
			a.storeLatestRequestUsage(chunk.Usage)
			a.sess.cacheHit.Add(int64(chunk.Usage.CacheHitTokens))
			a.sess.cacheMiss.Add(int64(chunk.Usage.CacheMissTokens))
			// tl1640: usage arrival proves this conversation request reached the
			// provider and refreshed the server-side prefix cache — the moment
			// the cache-TTL clock restarts. Observation only (prefix_ttl_expired
			// attribution + compaction done gap read it); summary requests ride
			// StreamAuxiliary and never stamp, so a compaction round does not
			// erase its own gap evidence.
			a.sess.lastConversationRequestAt.Store(time.Now().UnixMilli())
		case provider.ChunkError:
			if provider.IsStreamInterrupted(chunk.Err) {
				stored, _ := finishReasoning()
				usage = bestEffortStreamUsage(usage, text.Len(), reasoning.Len(), "interrupted")
				usage = provider.UsageWithRequestAttemptCount(ctx, usage)
				st := collect(stored, chunk.Err)
				st.interrupted = true
				return st
			}
			stored, _ := finishReasoning()
			if errors.Is(chunk.Err, context.Canceled) || errors.Is(chunk.Err, context.DeadlineExceeded) {
				usage = bestEffortStreamUsage(usage, text.Len(), reasoning.Len(), "interrupted")
			}
			usage = provider.UsageWithRequestAttemptCount(ctx, usage)
			return collect(stored, chunk.Err)
		}
	}
}

func boundReasoningReplay(reasoning *strings.Builder, latest string, byteLimit int, complete bool) bool {
	if byteLimit <= 0 || reasoning.Len() <= byteLimit {
		return complete
	}
	reasoning.Reset()
	reasoning.WriteString(snapToRuneBoundary(latest, 0, min(len(latest), byteLimit)))
	return false
}

func bestEffortStreamUsage(current *provider.Usage, textBytes, reasoningBytes int, finishReason string) *provider.Usage {
	if current == nil && textBytes == 0 && reasoningBytes == 0 {
		return nil
	}
	var usage provider.Usage
	usage.Unknown = current == nil
	if current != nil {
		usage = *current
	}
	if finishReason != "" {
		usage.FinishReason = finishReason
	}
	reasoningTokens := estimateTokensFromBytes(reasoningBytes)
	textTokens := estimateTokensFromBytes(textBytes)
	completionTokens := reasoningTokens + textTokens
	if usage.ReasoningTokens < reasoningTokens {
		usage.ReasoningTokens = reasoningTokens
		usage.Estimated = true
	}
	if usage.CompletionTokens < completionTokens {
		usage.CompletionTokens = completionTokens
		usage.Estimated = true
	}
	if minTotal := usage.PromptTokens + usage.CompletionTokens; usage.TotalTokens < minTotal {
		usage.TotalTokens = minTotal
		usage.Estimated = true
	}
	return &usage
}

func estimateTokensFromBytes(n int) int {
	if n <= 0 {
		return 0
	}
	tokens := n / 4
	if n%4 != 0 {
		tokens++
	}
	if tokens <= 0 {
		return 1
	}
	return tokens
}

func upsertPartialToolCall(calls []provider.ToolCall, call provider.ToolCall) []provider.ToolCall {
	for i := range calls {
		if call.ID != "" && calls[i].ID == call.ID {
			calls[i] = call
			return calls
		}
	}
	return append(calls, call)
}

func (a *Agent) recordInterruptedDisplay(text, reasoning string, calls []provider.ToolCall, pending bool, terminalErr error, workDurationMs int64) {
	displayCalls := make([]provider.ToolCall, 0, len(calls))
	interrupted := make([]string, 0, len(calls))
	notStarted := make([]provider.InterruptedToolSummary, 0, len(calls))
	seen := make(map[string]struct{}, len(calls))
	for _, call := range calls {
		name := strings.TrimSpace(call.Name)
		key := call.ID + "\x00" + name
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		displayCalls = append(displayCalls, provider.ToolCall{ID: call.ID, Name: name})
		if name != "" {
			interrupted = append(interrupted, name)
			notStarted = append(notStarted, provider.InterruptedToolSummary{ID: call.ID, Name: name})
		}
	}
	terminalStatus := "interrupted"
	var failureDiagnostic *provider.FailureDiagnostic
	var failureSummary string
	if terminalErr != nil && !errors.Is(terminalErr, context.Canceled) {
		terminalStatus = "failed"
		failureDiagnostic = provider.DiagnoseFailure(terminalErr)
		failureSummary = interruptedFailureSummary(terminalErr)
	}
	// tl1669: canonical write → the compaction-await funnel.
	a.appendTurnMessage(nil, provider.Message{
		Role:             provider.RoleTool,
		Content:          text,
		ReasoningContent: reasoning,
		ToolCalls:        displayCalls,
		ToolCallID:       provider.LocalOnlyToolID,
		Name:             provider.LocalOnlyToolName,
		WorkDurationMs:   workDurationMs,
		LocalOnly:        true,
		InterruptedTurn: &provider.InterruptedTurnRecovery{
			TerminalStatus:          terminalStatus,
			FailureDiagnostic:       failureDiagnostic,
			FailureSummary:          failureSummary,
			Pending:                 pending,
			InterruptedTools:        interrupted,
			NotStartedTools:         notStarted,
			DroppedPartialText:      strings.TrimSpace(text) != "",
			DroppedPartialReasoning: strings.TrimSpace(reasoning) != "",
		},
	})
}

// interruptedFailureSummary bounds and credential-scrubs the terminal error
// text for the durable interrupted-turn record (task 340, upstream #10778).
// History reloads rebuild their failure notice from this record, so the
// summary is the only place the real provider error - status line and
// response-body snippet - survives the reload; the scrub runs here, before
// anything durable is written, per the 418 RedactError discipline.
func interruptedFailureSummary(err error) string {
	if err == nil {
		return ""
	}
	summary := strings.TrimSpace(secrets.RedactError(err))
	const maxFailureSummaryBytes = 512
	if len(summary) <= maxFailureSummaryBytes {
		return summary
	}
	cut := summary[:maxFailureSummaryBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return strings.TrimRight(cut, " \t\n") + "…"
}

func (a *Agent) capturePrefixShape(schemas []provider.ToolSchema) PrefixShape {
	return captureTurnContextShape(a.systemPrompt(), schemas, a.sess.conversation.RewriteVersion(), a.modelVisibleMessages())
}

func (a *Agent) systemPrompt() string {
	var b strings.Builder
	for _, m := range a.sess.conversation.Messages {
		if m.Role != provider.RoleSystem {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(m.Content)
	}
	return b.String()
}

func toEventShellExecution(in *tool.ShellExecution, durationMs int64) *event.ShellExecution {
	if in == nil {
		return nil
	}
	out := &event.ShellExecution{
		Kind:           in.Kind,
		Shell:          in.Shell,
		ShellVersion:   in.ShellVersion,
		Platform:       in.Platform,
		SupportsAndAnd: in.SupportsAndAnd,
		State:          in.State,
		FailurePhase:   in.FailurePhase,
		OutputTail:     in.OutputTail,
		MutationRisk:   in.MutationRisk,
		Verification:   in.Verification,
		DurationMs:     in.DurationMs,
	}
	if out.DurationMs == 0 && durationMs > 0 {
		out.DurationMs = durationMs
	}
	if in.ExitCode != nil {
		code := *in.ExitCode
		out.ExitCode = &code
	}
	return out
}

func toProviderToolExecution(in *tool.ShellExecution) *provider.ToolExecution {
	if in == nil {
		return nil
	}
	out := &provider.ToolExecution{
		Kind:           in.Kind,
		Shell:          in.Shell,
		ShellVersion:   in.ShellVersion,
		Platform:       in.Platform,
		SupportsAndAnd: in.SupportsAndAnd,
		State:          in.State,
		FailurePhase:   in.FailurePhase,
		OutputTail:     in.OutputTail,
		MutationRisk:   in.MutationRisk,
		Verification:   in.Verification,
		DurationMs:     in.DurationMs,
	}
	if in.ExitCode != nil {
		code := *in.ExitCode
		out.ExitCode = &code
	}
	return out
}

func (a *Agent) emitFullToolDispatch(ctx context.Context, c provider.ToolCall, refreshed bool) error {
	t, _, ambiguous := a.svc.tools.ResolveCall(c.Name)
	ok := t != nil && len(ambiguous) == 0
	ev := event.Tool{ID: c.ID, Name: c.Name, Args: c.Arguments, ReadOnly: ok && t.ReadOnly(), Refreshed: refreshed, RunState: provider.ToolRunPending}
	applySafetyMeta(&ev, c.Name)
	ev.FileDiff = event.FileDiff{Diff: c.Diff, Added: c.Added, Removed: c.Removed}
	if ok && ev.Diff == "" && ev.Added == 0 && ev.Removed == 0 {
		if ch, ok := tool.PreviewChange(ctx, t, json.RawMessage(c.Arguments)); ok {
			ev.FileDiff = event.FileDiff{Diff: ch.Diff, Added: ch.Added, Removed: ch.Removed}
		}
	}
	if ok {
		if pr, ok := t.(interface {
			ResolveProfile(json.RawMessage) *event.Profile
		}); ok {
			ev.Profile = pr.ResolveProfile(json.RawMessage(c.Arguments))
		}
	}
	return event.EmitChecked(a.svc.sink, event.Event{Kind: event.ToolDispatch, Tool: ev})
}

// emitResolvedToolDispatch upserts the real target classification of a stable
// proxy call without changing the provider-visible Name/Args. Append-only sinks
// ignore Refreshed events; stateful frontends replace the existing card by ID.
func (a *Agent) emitResolvedToolDispatch(c provider.ToolCall) {
	if c.ResolvedReadOnly == nil {
		return
	}
	if c.ResolvedName != "" && c.ResolvedName != c.Name {
		EmitProxyAudit(a.svc.sink, tool.ResolvedCall{
			DisplayName:  c.Name,
			TargetName:   c.ResolvedName,
			CapabilityID: c.CapabilityID,
		})
	}
	a.svc.sink.Emit(event.Event{Kind: event.ToolDispatch, Tool: event.Tool{
		ID:           c.ID,
		Name:         c.Name,
		Args:         c.Arguments,
		ResolvedName: c.ResolvedName,
		CapabilityID: c.CapabilityID,
		ReadOnly:     *c.ResolvedReadOnly,
		Refreshed:    true,
		FileDiff: event.FileDiff{
			Diff: c.Diff, Added: c.Added, Removed: c.Removed,
		},
	}})
}

// refreshCurrentFileDiff recomputes a writer preview against the state left by
// earlier successful writers in the same provider batch. Preview failures clear
// any stale initial diff; a later Execute will then fail or ask for recovery
// without presenting the user with a preview that no longer describes disk.
func refreshCurrentFileDiff(ctx context.Context, t tool.Tool, call provider.ToolCall) (provider.ToolCall, bool) {
	pv, ok := t.(tool.Previewer)
	if !ok {
		return call, false
	}
	refreshed := call
	refreshed.Diff = ""
	refreshed.Added = 0
	refreshed.Removed = 0
	if change, err := pv.Preview(ctx, json.RawMessage(call.Arguments)); err == nil {
		refreshed.Diff = change.Diff
		refreshed.Added = change.Added
		refreshed.Removed = change.Removed
	}
	changed := refreshed.Diff != call.Diff || refreshed.Added != call.Added || refreshed.Removed != call.Removed
	return refreshed, changed
}

func (a *Agent) withPreviewFileDiffs(ctx context.Context, calls []provider.ToolCall) []provider.ToolCall {
	if len(calls) == 0 {
		return calls
	}
	out := make([]provider.ToolCall, len(calls))
	copy(out, calls)
	for i := range out {
		if out[i].Diff != "" || out[i].Added != 0 || out[i].Removed != 0 {
			continue
		}
		t, _, ambiguous := a.svc.tools.ResolveCall(out[i].Name)
		ok := t != nil && len(ambiguous) == 0
		if !ok {
			continue
		}
		if ch, ok := tool.PreviewChange(ctx, t, json.RawMessage(out[i].Arguments)); ok {
			out[i].Diff = ch.Diff
			out[i].Added = ch.Added
			out[i].Removed = ch.Removed
		}
	}
	return out
}

// completedMCPConnect recognizes a synthetic cache-miss connect call whose
// background discovery finished after the provider request was serialized. The
// connect placeholder is intentionally absent once real tools replace it, but
// the already-advertised call still completed its only job and must not surface
// as an unknown tool.
func completedMCPConnect(reg *tool.Registry, name string) (string, bool) {
	server, rawName, ok := tool.SplitMCPName(name)
	if !ok || rawName != "connect" {
		return "", false
	}
	prefix := tool.MCPNamePrefix + server + "__"
	for _, current := range reg.Names() {
		if current != name && strings.HasPrefix(current, prefix) {
			return server, true
		}
	}
	return "", false
}

// recoveryPlanTransition detects structural rewrites of an active canonical
// task list. Initial plans and progress-only status updates stay on the fast
// path; changing step identity, order, or hierarchy while work remains is a
// semantic transition for the independent Auto reviewer.
func (a *Agent) recoveryPlanTransition(toolName string, args json.RawMessage) (bool, string, string, string) {
	if a == nil || toolName != "todo_write" || a.planMode.Load() {
		return false, "", "", ""
	}
	before := a.CanonicalTodoState()
	if len(before) == 0 || len(evidence.IncompleteTodos(before)) == 0 {
		return false, "", "", ""
	}
	after := evidence.ReceiptFromToolCall("todo_write", args, true, true).Todos
	if evidence.ValidateSerialTodos(after) != nil {
		return false, "", "", ""
	}
	if len(after) == 0 {
		return true, planReviewText(before), planReviewText(after), planTransitionDiff(before, after)
	}
	if !evidence.PreservesCompletedTodoPositions(before, after) {
		// Let todo_write report malformed or invalid state directly; an invalid
		// task list is not a meaningful plan proposal for the reviewer.
		return false, "", "", ""
	}
	if samePlanStructure(before, after) {
		return false, "", "", ""
	}
	return true, planReviewText(before), planReviewText(after), planTransitionDiff(before, after)
}

// samePlanStructure reports whether two task lists still describe the same
// plan. Step identity -- hierarchy and wording -- must match as a multiset, and
// the unfinished steps must keep their relative order. What may change is where
// a finished step sits and whether a step has since finished, because both are
// progress rather than a new plan: task 23 P1-a legalised out-of-order
// completion (parallel subagents land whenever they land), so a rewrite that
// only gathers the finished steps somewhere else used to be escalated to the
// independent reviewer as if the plan itself had changed (#23 P1-d).
func samePlanStructure(a, b []evidence.TodoItem) bool {
	if len(a) != len(b) {
		return false
	}
	remaining := make(map[string]int, len(b))
	for _, todo := range b {
		remaining[planStepKey(todo)]++
	}
	for _, todo := range a {
		key := planStepKey(todo)
		if remaining[key] == 0 {
			return false
		}
		remaining[key]--
	}
	spineA := unfinishedPlanKeys(a)
	spineB := unfinishedPlanKeys(b)
	if len(spineB) > len(spineA) {
		return false
	}
	next := 0
	for _, key := range spineB {
		for next < len(spineA) && spineA[next] != key {
			next++
		}
		if next == len(spineA) {
			return false
		}
		next++
	}
	return true
}

// planStepKey identifies a plan step by its hierarchy and wording. Completion
// status is deliberately excluded: how far a step has got is progress, not
// identity.
func planStepKey(todo evidence.TodoItem) string {
	return fmt.Sprintf("%d|%s", todo.Level, normalizePlanStep(todo.Content))
}

// unfinishedPlanKeys returns the keys of the steps that are not completed, in
// list order -- the spine a plan is judged on.
func unfinishedPlanKeys(todos []evidence.TodoItem) []string {
	keys := make([]string, 0, len(todos))
	for _, todo := range todos {
		if canonicalTodoStatus(todo.Status) == "completed" {
			continue
		}
		keys = append(keys, planStepKey(todo))
	}
	return keys
}

func normalizePlanStep(s string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func planReviewText(todos []evidence.TodoItem) string {
	var b strings.Builder
	for i, todo := range todos {
		indent := ""
		if todo.Level == 1 {
			indent = "  "
		}
		fmt.Fprintf(&b, "%s%d. %s [%s]", indent, i+1, normalizePlanStep(todo.Content), canonicalTodoStatus(todo.Status))
		if i+1 < len(todos) {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func recoveryTaskScopeID(deliveryScopeID string, runSeq uint64) string {
	if scope := strings.TrimSpace(deliveryScopeID); scope != "" {
		return "goal:" + scope
	}
	return fmt.Sprintf("turn:%d", runSeq)
}

func (a *Agent) readOnlyExecutionBlock(visible tool.Tool, resolved *tool.ResolvedCall) (toolOutcome, bool) {
	if a == nil || !a.readOnlyExecution {
		return toolOutcome{}, false
	}
	block := func(reason string) (toolOutcome, bool) {
		return toolOutcome{
			output:  "blocked: read-only agent cannot " + reason,
			blocked: true,
			errMsg:  "blocked by read-only execution boundary",
		}, true
	}
	// Destructive MCP is left for the Executor; Planner must not misread this
	// as missing configuration or an unavailable MCP server.
	blockDestructiveForExecutor := func(name string) (toolOutcome, bool) {
		msg := "blocked: MCP capability " + name + " is destructive and is reserved for the Executor. Write the required operation into the plan/handoff so the Coordinator can hand it to the Executor; do not treat this as missing MCP configuration or an unavailable capability."
		return toolOutcome{
			output:  msg,
			blocked: true,
			errMsg:  "blocked: destructive MCP reserved for executor",
		}, true
	}
	if resolved == nil {
		if a.plannerMCPExecution && isMCPExecutionTarget(visible, "") {
			if !mcpServerAuthorized(visible) {
				return block("execute an MCP capability from an unauthorized server")
			}
			if readOnlyExecutionMCPDestructive(visible) {
				return blockDestructiveForExecutor(visible.Name())
			}
			return toolOutcome{}, false
		}
		if visible == nil || !visible.ReadOnly() {
			if reasoner, ok := visible.(tool.ReadOnlyExecutionBlockReason); ok && strings.TrimSpace(reasoner.ReadOnlyExecutionBlockReason()) != "" {
				return block(reasoner.ReadOnlyExecutionBlockReason())
			}
			return block("execute a state-changing tool")
		}
		if isInstalledMCPTool(visible) && !mcpServerAuthorized(visible) {
			return block("execute a reader from an unauthorized MCP server")
		}
		if readOnlyExecutionMCPDestructive(visible) {
			return block("execute a destructive MCP capability")
		}
		if h, ok := visible.(tool.ReadOnlyExecutionHostMutation); ok && h.ReadOnlyExecutionHostMutation() && !readOnlyExecutionAllowsMCPStartup(visible) {
			return block("start or mutate a host capability")
		}
		return toolOutcome{}, false
	}

	switch resolved.ProxyAction {
	// tl2453: search is discovery exactly like list/inspect — resolveDiscovery
	// returns it with SkipExecute set, no Target and ReadOnly set, so the same
	// three-condition guard covers it. Visibility stays scoped by the current
	// role's registry/catalog (searchCapabilities scans only currentCatalog),
	// and any resolved shape missing one of the three conditions stays blocked
	// below — only the action name moving here is not a pass.
	case "list", "search", "inspect":
		if !resolved.SkipExecute || resolved.Target != nil || !resolved.ReadOnly {
			return block("execute a malformed dynamic inspection")
		}
		return toolOutcome{}, false
	case "decline":
		return block("decline a capability decision")
	case "call":
		if resolved.Target == nil {
			if a.plannerMCPExecution && resolved.HostCompleted && resolved.SkipExecute && resolved.ReadOnly && !resolved.Unavailable {
				if _, ok := parseMCPServerCapabilityID(resolved.CapabilityID); ok {
					return toolOutcome{}, false
				}
			}
			return block("execute an unresolved dynamic capability")
		}
		if a.plannerMCPExecution && plannerAllowsMCPTarget(resolved.Target, resolved.TargetName) {
			if isMCPLifecycleConnectTarget(resolved.Target) {
				if !plannerMCPConnectAllowed(resolved.Target) {
					return block("start an unauthorized MCP server")
				}
			} else if !mcpServerAuthorized(resolved.Target) {
				return block("execute an MCP capability from an unauthorized server")
			}
			if readOnlyExecutionMCPDestructive(resolved.Target) {
				name := resolved.TargetName
				if name == "" {
					name = resolved.CapabilityID
				}
				return blockDestructiveForExecutor(name)
			}
			return toolOutcome{}, false
		}
		if !resolved.ReadOnly {
			if reasoner, ok := resolved.Target.(tool.ReadOnlyExecutionBlockReason); ok && strings.TrimSpace(reasoner.ReadOnlyExecutionBlockReason()) != "" {
				return block(reasoner.ReadOnlyExecutionBlockReason())
			}
			return block("execute a state-changing dynamic capability")
		}
		if isInstalledMCPTool(resolved.Target) && !mcpServerAuthorized(resolved.Target) {
			return block("execute a dynamic reader from an unauthorized MCP server")
		}
		if readOnlyExecutionMCPDestructive(resolved.Target) {
			return block("execute a destructive MCP capability")
		}
		if h, ok := resolved.Target.(tool.ReadOnlyExecutionHostMutation); ok && h.ReadOnlyExecutionHostMutation() && !readOnlyExecutionAllowsMCPStartup(resolved.Target) {
			return block("start or mutate a host capability")
		}
		return toolOutcome{}, false
	default:
		return block("execute an unknown dynamic capability action")
	}
}

func readOnlyExecutionMCPDestructive(t tool.Tool) bool {
	return mcpDestructiveHint(t)
}

func readOnlyExecutionAllowsMCPStartup(t tool.Tool) bool {
	if t == nil || !t.ReadOnly() || readOnlyExecutionMCPDestructive(t) {
		return false
	}
	if !mcpServerAuthorized(t) {
		return false
	}
	meta, ok := t.(tool.MCPMetadata)
	if !ok || strings.TrimSpace(meta.MCPServerName()) == "" || strings.TrimSpace(meta.MCPRawToolName()) == "" {
		return false
	}
	return true
}

// plannerAllowsMCPTarget reports whether a resolved use_capability target is an
// MCP tool or lifecycle connect that Planner may consider under
// PlannerMCPExecution (authorization and destructive checks run separately).
func plannerAllowsMCPTarget(t tool.Tool, targetName string) bool {
	if t == nil {
		return false
	}
	if isInstalledMCPTool(t) || isMCPLifecycleConnectTarget(t) {
		return true
	}
	return isMCPExecutionTarget(t, targetName)
}

// isMCPLifecycleConnectTarget identifies on-demand MCP connect-and-list targets
// (mcp_connect__<server>) used by use_capability action=call on mcp-server ids.
func isMCPLifecycleConnectTarget(t tool.Tool) bool {
	if t == nil {
		return false
	}
	if _, ok := t.(mcpLifecycleConnect); ok {
		return true
	}
	name := strings.TrimSpace(t.Name())
	return strings.HasPrefix(name, "mcp_connect__")
}

// mcpLifecycleConnect is implemented by deferred connect targets so Planner
// can authorize lifecycle actions without relying on name prefixes alone.
type mcpLifecycleConnect interface {
	MCPLifecycleConnect() bool
	MCPServerAuthorized() bool
}

func plannerMCPConnectAllowed(t tool.Tool) bool {
	if life, ok := t.(mcpLifecycleConnect); ok {
		return life.MCPServerAuthorized()
	}
	return mcpServerAuthorized(t)
}

func isInstalledMCPTool(t tool.Tool) bool {
	meta, ok := t.(tool.MCPMetadata)
	return ok && strings.TrimSpace(meta.MCPServerName()) != "" && strings.TrimSpace(meta.MCPRawToolName()) != ""
}

func isMCPExecutionTarget(t tool.Tool, name string) bool {
	return isInstalledMCPTool(t) || strings.HasPrefix(strings.TrimSpace(name), "mcp__")
}

func mcpServerAuthorized(t tool.Tool) bool {
	authority, ok := t.(tool.MCPServerAuthorization)
	return ok && authority.MCPServerAuthorized()
}

func mcpDestructiveHint(t tool.Tool) bool {
	annotations, ok := t.(tool.MCPAnnotations)
	return ok && annotations.MCPDestructiveHint()
}

func (a *Agent) planModeDecision(toolName string, safety planmode.PlanSafety) planmode.Decision {
	return (planmode.Policy{}).Decide(planmode.Call{
		Name:   toolName,
		Safety: safety,
	})
}

func (a *Agent) repeatedSuccessBlock(call provider.ToolCall, t tool.Tool) (string, bool) {
	sig, ok := repeatSuccessSignature(call, t)
	if !ok || a.turn.repeatSuccessCounts == nil {
		return "", false
	}
	count := a.turn.repeatSuccessCounts[sig]
	if count < repeatSuccessBreakThreshold {
		return "", false
	}
	if sig == "bash\x00sleep" {
		return fmt.Sprintf(
			"blocked: [loop guard] sleep has already run %d times in this user turn. Sleeping does not make progress and cannot outlast a foreground timeout — run the long command with run_in_background=true and collect it with bash_output (or wait) instead.",
			count), true
	}
	return fmt.Sprintf(
		"blocked: [loop guard] %q has already succeeded %d times with the same write-like arguments in this user turn. Re-running it is unlikely to help and may burn tokens or repeat file writes. Change approach: use edit_file or multi_edit for file changes, verify with a read/test command, or explain the blocker in your final answer.",
		call.Name, count), true
}

func (a *Agent) recordRepeatSuccess(call provider.ToolCall, t tool.Tool) {
	sig, ok := repeatSuccessSignature(call, t)
	if !ok {
		return
	}
	if a.turn.repeatSuccessCounts == nil {
		a.turn.repeatSuccessCounts = make(map[string]int)
	}
	a.turn.repeatSuccessCounts[sig]++
}

func repeatSuccessSignature(call provider.ToolCall, t tool.Tool) (string, bool) {
	if t.ReadOnly() {
		return "", false
	}
	switch call.Name {
	case "write_file", "edit_file", "multi_edit", "move_file", "notebook_edit":
		return call.Name + "\x00" + canonicalToolArgs(call.Arguments), true
	case "bash":
		var p struct {
			Command         string `json:"command"`
			RunInBackground bool   `json:"run_in_background"`
		}
		if err := json.Unmarshal([]byte(call.Arguments), &p); err != nil {
			return "", false
		}
		if p.RunInBackground {
			return "", false
		}
		// A sleep is a stall, not work: the model sits out a foreground
		// timeout it should have backgrounded (#26). Normalize the duration
		// away so the third sleep in a turn is blocked instead of hiding
		// behind a new number.
		if isSleepOnlyCommand(p.Command) {
			return "bash\x00sleep", true
		}
		if !isShellFileWriteCommand(p.Command) {
			return "", false
		}
		return "bash\x00" + normalizeShellCommand(p.Command), true
	default:
		return "", false
	}
}

func canonicalToolArgs(raw string) string {
	var v any
	if err := json.Unmarshal([]byte(raw), &v); err != nil {
		return strings.TrimSpace(raw)
	}
	b, err := json.Marshal(v)
	if err != nil {
		return strings.TrimSpace(raw)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, b); err != nil {
		return string(b)
	}
	return compact.String()
}

func normalizeShellCommand(command string) string {
	if fields, malformed := shellparse.StaticFields(command); malformed == "" && len(fields) > 0 {
		return strings.Join(fields, " ")
	}
	return strings.Join(strings.Fields(command), " ")
}

// isSleepOnlyCommand reports whether a shell command is a pure stall. The model
// uses these to sit out a foreground timeout it should have backgrounded
// (#26); the duration changes every time, which is exactly what defeats an
// argument-sensitive loop guard.
func isSleepOnlyCommand(command string) bool {
	fields := strings.Fields(strings.TrimSpace(command))
	if len(fields) < 2 || len(fields) > 3 || fields[0] != "sleep" {
		return false
	}
	duration := strings.TrimSuffix(strings.TrimSuffix(fields[1], "s"), "m")
	if duration == "" {
		return false
	}
	for _, r := range duration {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	return true
}

func isShellFileWriteCommand(command string) bool {
	lower := strings.ToLower(command)
	switch {
	case shellPythonOpenWrites(lower):
		return true
	case strings.Contains(lower, "set-content") || strings.Contains(lower, "add-content") || strings.Contains(lower, "out-file"):
		return true
	case strings.Contains(lower, "sed -i") || strings.Contains(lower, "perl -pi"):
		return true
	case hasShellWriteRedirect(command):
		return true
	default:
		return false
	}
}

func shellPythonOpenWrites(lower string) bool {
	if !strings.Contains(lower, "open(") {
		return false
	}
	if strings.Contains(lower, ".write(") {
		return true
	}
	for _, marker := range []string{", 'w", `, "w`, ", 'a", `, "a`, ", 'x", `, "x`, "mode='w", `mode="w`, "mode='a", `mode="a`, "mode='x", `mode="x`} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func hasShellWriteRedirect(command string) bool {
	file, err := shellparse.ParseBash(command)
	if err == nil {
		hasWrite := false
		syntax.Walk(file, func(node syntax.Node) bool {
			redir, ok := node.(*syntax.Redirect)
			if !ok {
				return true
			}
			if bashRedirectWritesFile(command, redir) {
				hasWrite = true
				return false
			}
			return true
		})
		return hasWrite
	}
	return hasShellWriteRedirectFallback(command)
}

func bashRedirectWritesFile(source string, redir *syntax.Redirect) bool {
	if redir == nil {
		return false
	}
	switch redir.Op {
	case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.AppClob,
		syntax.RdrAll, syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob,
		syntax.RdrInOut:
		return !redirectWordIsNullSink(source, redir.Word)
	default:
		return false
	}
}

func redirectWordIsNullSink(source string, word *syntax.Word) bool {
	if word == nil {
		return false
	}
	if value, ok := shellparse.StaticWord(word); ok {
		if isNullSinkWord(strings.TrimSpace(value)) {
			return true
		}
	}
	value := strings.TrimSpace(redirectWordSource(source, word))
	if isNullSinkWord(value) {
		return true
	}
	if len(value) >= 2 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
		return isNullSinkWord(value[1 : len(value)-1])
	}
	return false
}

func isNullSinkWord(value string) bool {
	if value == "/dev/null" {
		return true
	}
	return strings.EqualFold(value, "$null") || strings.EqualFold(value, "nul")
}

func redirectWordSource(source string, word *syntax.Word) string {
	if word == nil || !word.Pos().IsValid() || !word.End().IsValid() {
		return ""
	}
	start := int(word.Pos().Offset())
	end := int(word.End().Offset())
	if start < 0 || end < start || end > len(source) {
		return ""
	}
	return source[start:end]
}

func hasShellWriteRedirectFallback(command string) bool {
	var quote rune
	var prev rune
	for _, r := range command {
		if quote != 0 {
			if r == quote {
				quote = 0
			}
			prev = r
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			prev = r
			continue
		}
		if r == '>' {
			if prev == '2' {
				prev = r
				continue
			}
			return true
		}
		prev = r
	}
	return false
}

// isBackgroundTaskCall reports whether a `task` call set run_in_background, so a
// fire-and-return dispatch isn't mistaken for a sub-agent that has stopped.
func isBackgroundTaskCall(args string) bool {
	var p struct {
		RunInBackground bool `json:"run_in_background"`
	}
	_ = json.Unmarshal([]byte(args), &p)
	return p.RunInBackground
}

// toolReadOnly reports a tool's ReadOnly classification by name (false for an
// unknown tool), for stamping early ToolDispatch events.
func (a *Agent) toolReadOnly(name string) bool {
	t, _, ambiguous := a.svc.tools.ResolveCall(name)
	return t != nil && len(ambiguous) == 0 && t.ReadOnly()
}

// firstLine returns s up to its first newline — a one-line failure summary for
// the display Err, while the full error stays in the model-facing output.
func firstLine(s string) string {
	if before, _, ok := strings.Cut(s, "\n"); ok {
		return before
	}
	return s
}

// truncateToolOutput builds the stable provider-visible Content form for a tool
// result. Under-cap bodies are byte-identical; over-cap bodies keep a tool-aware
// preview while RawContent stores the full local original. read_file is special:
// its preview is a contiguous prefix so an exact recovery cursor can never skip
// source text that the model did not actually see.
func truncateToolOutput(s string) (string, string) {
	return truncateToolOutputFor(s, "", "")
}

// truncateToolOutputFor is the tool-aware provider-input limiter. toolName and
// toolCallID populate the recovery marker. The archive-aware variant carries
// the path a caller wrote the full original to (tl1561).
func truncateToolOutputFor(s, toolName, toolCallID string) (string, string) {
	return truncateToolOutputArchived(s, toolName, toolCallID, "")
}

func truncateToolOutputArchived(s, toolName, toolCallID, archivePath string) (string, string) {
	budget := toolOutputBudgetBytes(toolName)
	if len(s) <= budget {
		return s, ""
	}
	if toolName == "read_file" {
		return truncateReadFileOutputArchived(s, toolName, toolCallID, archivePath)
	}
	strategy := snipStrategy{head: 40, tail: 40, headChars: 8000, tailChars: 8000}
	switch {
	case toolName == "bash" || toolName == "shell" || strings.Contains(toolName, "bash"):
		strategy = snipStrategy{head: 40, tail: 40, headChars: 8000, tailChars: 8000}
	case toolName == "read_file" || toolName == "web_fetch" || strings.Contains(toolName, "read"):
		strategy = snipStrategy{head: 120, tail: 12, headChars: 12000, tailChars: 2000}
	case toolName == "grep" || toolName == "glob" || toolName == "ls" || toolName == "list_dir":
		strategy = snipStrategy{head: 80, tail: 8, headChars: 10000, tailChars: 1000}
	}
	// tl1561: the streaming tier's budget is itself small, so start from a
	// proportionally small preview; the marker-fit loop below still enforces
	// the hard bound if anything overflows.
	if budget <= streamingToolOutputBytes {
		strategy = snipStrategy{head: 40, tail: 40, headChars: 6000, tailChars: 1200}
	}
	headKeep := strategy.headChars
	tailKeep := strategy.tailChars
	if headKeep+tailKeep > budget-512 {
		headKeep = budget * 2 / 3
		tailKeep = budget - headKeep - 512
	}
	if headKeep < 1024 {
		headKeep = budget / 2
		tailKeep = budget / 2
	}
	// Prefer more tail when the body looks like a failure.
	lower := strings.ToLower(s)
	if strings.Contains(lower, "error:") || strings.Contains(lower, "panic:") || strings.Contains(lower, "fatal:") {
		tailKeep = max(tailKeep, budget/3)
		if headKeep+tailKeep > budget-512 {
			headKeep = budget - 512 - tailKeep
		}
	}
	head := snapToRuneBoundary(s, 0, headKeep)
	tail := snapToRuneBoundary(s, len(s)-tailKeep, len(s))
	marker := toolOutputRecoveryMarker(toolName, toolCallID, archivePath, len(s), len(head)+len(tail))
	for range 3 {
		bodyLen := len(head) + len(marker) + len(tail)
		if bodyLen <= budget {
			break
		}
		overflow := bodyLen - budget
		trimHead := overflow / 2
		trimTail := overflow - trimHead
		if trimHead < len(head) {
			head = snapToRuneBoundary(head, 0, len(head)-trimHead)
		}
		if trimTail < len(tail) {
			tail = snapToRuneBoundary(tail, trimTail, len(tail))
		}
		marker = toolOutputRecoveryMarker(toolName, toolCallID, archivePath, len(s), len(head)+len(tail))
	}
	notice := fmt.Sprintf(i18n.M.ToolOutputTruncatedFmt, len(s)-len(head)-len(tail), len(s))
	return head + marker + tail, notice
}

// finishReasonMessage maps an abnormal finish_reason to a one-line warning,
// returning ok=false for the normal terminations ("stop", "tool_calls") and a
// nil usage. The sink renders the message; the "! " prefix is presentation.
func finishReasonMessage(u *provider.Usage) (string, bool) {
	if u == nil {
		return "", false
	}
	switch u.FinishReason {
	case "length":
		return i18n.M.FinishReasonLength, true
	case "content_filter":
		return i18n.M.FinishReasonContentFilter, true
	case "repetition_truncation":
		return i18n.M.FinishReasonRepetition, true
	default:
		return "", false
	}
}

// streamInterruptNotice explains why a provider stream never reached a clean
// terminal, in words a user can act on. Only the closed StreamInterrupt* enum
// is rendered — the wrapped transport error can carry URLs or gateway bodies
// and must not reach the transcript (#9560).
func streamInterruptNotice(err error) (code, text string) {
	switch provider.StreamInterruptReason(err) {
	case provider.StreamInterruptIdleTimeout:
		return event.NoticeCodeStreamInterruptedIdleTimeout, i18n.M.StreamInterruptedIdleTimeout
	case provider.StreamInterruptPrematureEOF:
		return event.NoticeCodeStreamInterruptedPrematureEOF, i18n.M.StreamInterruptedPrematureEOF
	case provider.StreamInterruptConnectionReset:
		return event.NoticeCodeStreamInterruptedConnectionReset, i18n.M.StreamInterruptedConnectionReset
	case provider.StreamInterruptServerError:
		return event.NoticeCodeStreamInterruptedServerError, i18n.M.StreamInterruptedServerError
	default:
		return "", ""
	}
}
