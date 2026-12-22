// Package event defines the typed event stream the agent emits as it runs a
// turn, and the Sink it emits to. It decouples "what happened" (the model
// produced reasoning, a tool was dispatched, a turn used N tokens) from "how to
// show it" (ANSI scrollback in a terminal, a card in a webview).
//
// The agent depends only on Sink; each frontend implements one. The chat TUI
// renders events to its scrollback; a headless run renders them to plain ANSI
// on stdout; a future GUI/serve transport forwards them to a webview or
// websocket. This replaces the old io.Writer contract, where the agent wrote
// pre-formatted ANSI and the consumer had to re-derive structure by matching
// line prefixes — fragile, and lossy for any frontend richer than a terminal.
package event

import (
	"encoding/json"

	"reasonix/internal/billing"
	"reasonix/internal/evidence"
	"reasonix/internal/nilutil"
	"reasonix/internal/provider"
)

// Kind tags an Event. Read the field(s) documented for that kind.
type Kind int

const (
	// TurnStarted marks the start of one top-level Run (one user turn). Sinks
	// reset any per-turn rendering state on it. Carries no payload.
	TurnStarted Kind = iota
	// Reasoning is a thinking-mode reasoning delta (Text). Streamed before the
	// visible answer; sinks typically render it muted under a "thinking" header.
	Reasoning
	// Text is an answer-text delta (Text).
	Text
	// Message marks the assistant turn's text as complete: Text holds the full
	// answer and Reasoning the full chain-of-thought (both already streamed via
	// the deltas above). A sink may use it to re-render the streamed raw text as
	// styled markdown; a plain sink can ignore it.
	Message
	// ToolDispatch announces a tool call is about to run (Tool: ID/Name/Args/ReadOnly).
	ToolDispatch
	// ToolResult reports a finished tool call (Tool: Output/Err/Truncated set).
	ToolResult
	// Usage carries per-turn token telemetry (Usage; Pricing optional, for cost).
	Usage
	// Notice is an out-of-band message — a warning, truncation, block, or
	// compaction notice (Level + Text).
	Notice
	// Phase marks a coordinator boundary, e.g. planner→executor handoff (Text =
	// label such as "deepseek · planning").
	Phase
	// ApprovalRequest asks the frontend to approve a pending tool call
	// (Approval: ID/Tool/Subject). The run blocks until the controller's
	// Approve(ID, …) resolves it; a frontend shows a prompt and answers.
	ApprovalRequest
	// AskRequest asks the frontend to put one or more structured multiple-choice
	// questions to the user (Ask: ID + Questions). The run blocks until the
	// controller's AnswerQuestion(ID, …) resolves it. Powers the `ask` tool.
	AskRequest
	// TurnDone marks the end of one top-level Run (Err non-nil on failure;
	// nil also for a user cancellation, which is not an error). Always the
	// last event of a turn.
	TurnDone
	// CompactionStarted marks the start of a context-compaction pass (Compaction
	// payload: Trigger). A frontend shows a "compacting…" placeholder while the
	// summarizer runs; CompactionDone replaces it. Mirrors ToolDispatch/ToolResult.
	CompactionStarted
	// CompactionDone reports a finished compaction pass (Compaction payload:
	// Trigger/Messages/Summary/Archive). An aborted pass emits this with an empty
	// Summary so the placeholder still resolves. Replaces the older plain Notice
	// so a sink can render a distinct, expandable card.
	CompactionDone
	// ToolProgress streams a chunk of a still-running tool's combined output
	// (Tool: ID + Output = the new chunk). Emitted between ToolDispatch and
	// ToolResult for long tools like bash so a frontend can show live progress.
	// Appended last to keep the Kind values before it wire-stable.
	ToolProgress
	// MCPSurfaceReady fires once per server when its background-loaded surface
	// (prompts or resources) finishes after startup. Lets UIs refresh /mcp
	// status without polling. Text carries "<server>: <surface> ready (<count>
	// items)". Appended last to keep the Kind values before it wire-stable.
	MCPSurfaceReady
	// Retrying fires before each backoff sleep while the provider re-attempts the
	// connection+header phase after a transient failure (RetryAttempt of RetryMax).
	// A frontend shows a transient "retrying (n/m)" indicator that the next stream
	// event — or TurnDone — clears. Appended last to keep the Kind values before
	// it wire-stable.
	Retrying
	// Steer fires when a mid-turn steer message is consumed from the queue and
	// injected as a user message. Text carries the raw steer content (without the
	// wrapper prefix), so a frontend can display it to the user as confirmation.
	// Frontends use Steer to know a queued message has been delivered.
	Steer
	// GuardianAssessment reports the outcome of a guardian sub-agent safety review.
	// Carries GuardianResult payload (Outcome, RiskLevel, Rationale, etc.).
	GuardianAssessment
	// ExtensionSurface carries a structured UI surface published by an extension
	// sidecar (Extension payload with one of the Card/Form/Notification
	// sub-structs set). Appended last to keep the Kind values before it
	// wire-stable.
	ExtensionSurface
	// ExtensionStatus carries a one-line status contribution published by an
	// extension sidecar (Extension payload with Status set). Appended last to
	// keep the Kind values before it wire-stable.
	ExtensionStatus
	// StreamAttempt marks the local lifecycle of one sampling attempt within a
	// model round (StreamAttempt payload: begin | discard | commit). IDs are
	// host-local only — never persisted or sent to the model. Appended last to
	// keep earlier Kind values wire-stable; older clients ignore unknown kinds.
	StreamAttempt
	// ContextMaintenance reports a free tool-result maintenance or a durable
	// blocked/noop outcome. It is separate from CompactionStarted/Done so UIs do
	// not render a paid-summary card for a cache-preserving view update.
	ContextMaintenanceEvent
	// WorkspaceChanged reports a debounced host-side workspace mutation.
	WorkspaceChanged
	// TurnPhase reports a host-side work phase for the active turn (working |
	// checking | verifying | reviewing). Content-free; Text holds the phase.
	TurnPhase
	// CompletionSummary reports a content-free end-of-turn quality summary for
	// role-setting strategies (preset, verdict, check counts, review status).
	CompletionSummary
	// ToolResultPreview reports that a tool has finished locally before its
	// provider-ordered ToolResult can be emitted. Upsert-capable frontends may
	// render the successful state early; append-only consumers should ignore it.
	// The later ToolResult remains the call's only terminal event.
	ToolResultPreview
	// TurnStatusChanged is a content-free lifecycle transition such as
	// waiting_user, cancelling, or returning to in_progress after an answer.
	TurnStatusChanged
	// PromptAnswered records that a durable Ask/approval item was answered and the same turn resumed; ItemID carries the stable prompt id and answer content remains in its purpose-built decision receipt.
	PromptAnswered
	// MCPInteractionRequest carries a server-initiated MCP elicitation (form
	// or URL) for the frontend to answer via the MCP interaction resolve call.
	// Appended last to keep the Kind values before it wire-stable.
	MCPInteractionRequest
	// SessionChanged is a content-free Serve routing barrier for all-session clients.
	SessionChanged
	// CompactionProgress streams the chunked-summary fold progress during a
	// /compact fallback (Compaction payload: Done/Total = fragments finished vs
	// total). Emitted between CompactionStarted and CompactionDone so the UI can
	// show "compacting fragment N/M" instead of a silent spinner.
	CompactionProgress
	// ReadStatus upserts one logical read's delivery state instead of per page.
	ReadStatus
	ToolStarted // Persisted after policy/validation and before execution.
	// PromptClosed records that a pending prompt was dropped backend-side
	// without an answer (user cancel, prompt timeout, controller teardown).
	// ItemID carries the prompt id and PromptKind the surface ("ask",
	// "approval", "mcp", ...). A frontend must close any panel it still shows
	// for that id: further submissions are refused with "prompt is not
	// pending". Frontends that answer first never see it — the answered path
	// emits PromptAnswered instead. Appended last to keep the Kind values
	// before it wire-stable; older clients ignore unknown kinds.
	PromptClosed
	// UserInput announces that a durable queue item was consumed as the input
	// of a newly admitted turn (task 580). Text carries the display text the
	// session transcript persists for that user message and ItemID the durable
	// inbox item id. Interactive composer submissions do not emit it — those
	// rows are rendered optimistically by the frontend — so a frontend can
	// append the user row the moment an externally triggered turn (collab
	// mail, idle-turn bridge, bot/ACP RunInboxTurn) starts instead of waiting
	// for a history reload. Appended last to keep the Kind values before it
	// wire-stable; older clients ignore unknown kinds.
	UserInput
	// WorkflowNode reports one workflow node state transition (task 685).
	// Carries WorkflowNodeInfo (run/node ids, six-state value, phase/round/
	// detail). The 686 visualization panel subscribes to this kind to light
	// up DAG nodes. Appended last to keep the Kind values before it
	// wire-stable; older clients ignore unknown kinds.
	WorkflowNode
	// Connecting fires the moment one HTTP attempt starts (task 1055-A1): the
	// request is initiated but the connection has not completed, so the UI can
	// show "connecting (attempt N)" immediately instead of leaving the dial
	// silence unnamed until the first failure. RetryAttempt carries the
	// 1-based request ordinal from the turn's request-attempt counter;
	// RetryScope is "connect". A zero attempt is the phase-end clear frame —
	// headers arrived or the start failed — so frontends drop the label
	// instead of letting it name the header-wait or prefill silence (the
	// three silence stages stay mutually exclusive, task 1055-A3). Appended
	// last to keep the Kind values before it wire-stable; older clients
	// ignore unknown kinds.
	Connecting
	// ProviderUnreachable (task 1056 方案 C) fires once a provider request's
	// whole retry budget is exhausted — every attempt failed with a transient
	// network error and the turn is about to fail anyway. It is a "why the
	// turn is dying" notice, not a recoverable retry: Text carries the last
	// error, RetryAttempt/RetryMax the attempt count and cap. The desktop
	// frontend already consumes kind "provider_unreachable" (the credential-
	// channel notice reused the same wire name); this kind re-uses that wire
	// name so the pre-existing consumer renders it with zero frontend change.
	// Appended last to keep the Kind values before it wire-stable; older
	// clients ignore unknown kinds.
	ProviderUnreachable
	KindCount // Follows all real event kinds.
)

// TurnPhaseName is the machine-readable phase on TurnPhase events.
type TurnPhaseName string

const (
	TurnPhaseWorking   TurnPhaseName = "working"
	TurnPhaseChecking  TurnPhaseName = "checking"
	TurnPhaseVerifying TurnPhaseName = "verifying"
	TurnPhaseReviewing TurnPhaseName = "reviewing"
)

// CompletionSummaryInfo is the content-free quality summary on CompletionSummary
// events. It never carries user prompts, file contents, command args, or
// reviewer reasoning.
type CompletionSummaryInfo struct {
	Preset             string // deprecated wire-compat label; pinned to "balanced"
	Verdict            string // complete | partial | blocked | continue
	Mutations          int
	ChangedFiles       int
	ChecksPassed       int
	ChecksFailed       int
	ChecksSuppressed   int
	Review             string // none | passed | warned | failed | unavailable
	GapKinds           []string
	ConstraintDegraded bool
	Floor              string // standard | delivery; empty on legacy events
	Attention          bool   // authoritative when Floor is non-empty
}

// StreamAttemptAction is the lifecycle phase of a local sampling attempt.
type StreamAttemptAction string

const (
	StreamAttemptBegin   StreamAttemptAction = "begin"
	StreamAttemptDiscard StreamAttemptAction = "discard"
	StreamAttemptCommit  StreamAttemptAction = "commit"
)

// StreamAttemptInfo carries host-local bookkeeping for one sampling attempt.
// Reason is a fixed enum (connection_reset | premature_eof | idle_timeout).
type StreamAttemptInfo struct {
	ID      string
	Action  StreamAttemptAction
	Attempt int // 1-based attempt number
	Max     int // total attempts including the first (typically 6)
	Reason  string
}

// Level classifies a Notice so sinks can style or filter it.
type Level int

const (
	LevelInfo Level = iota
	LevelWarn
)

// NoticeAudience separates a notice's recipient from its severity. The empty
// default preserves the existing contract: ordinary notices are eligible for
// every frontend. Operator notices describe local runtime maintenance and must
// not be forwarded as end-user chat messages. Local frontends and diagnostics
// remain free to surface or quietly record them under their own policy.
type NoticeAudience string

const (
	NoticeAudienceDefault  NoticeAudience = ""
	NoticeAudienceOperator NoticeAudience = "operator"
)

// Profile carries the subagent model/effort resolved for this call.
type Profile struct {
	Model  string
	Effort string
}

// Tool describes a tool call for ToolDispatch / ToolResult events. On dispatch
// ID/Name/Args/ReadOnly and optional preview metadata are set; on result
// Output/Err/Truncated are filled in. Args is the raw JSON arguments — a sink
// compacts it for display.
type Tool struct {
	RunState   provider.ToolRunState
	Diagnostic json.RawMessage `json:"diagnostic,omitempty"`
	// Verifying is emitted only once an authorized check actually enters execution.
	Verifying bool
	ID        string
	Name      string
	Args      string
	// ResolvedName/CapabilityID describe the real target behind a stable proxy
	// while Name/Args remain the provider-visible call. They are optional local
	// display metadata and never enter provider requests.
	ResolvedName string
	CapabilityID string
	Output       string // ToolResult: the result text fed to the model
	Err          string // ToolResult: non-empty when the call failed or was blocked
	ReadOnly     bool
	// RiskLevel/Destructive carry the tool's registered static safety metadata
	// (task 426 single source: tool.SafetyOf) for frontend display — the UI
	// consumer of the same declaration that drives concurrency grouping and
	// permission rule matching. Empty/false for unregistered dynamic tools.
	// Optional display metadata only; never enters provider requests.
	RiskLevel   string
	Destructive bool
	Truncated   bool  // ToolResult: Output was head+tailed before display/model
	DurationMs  int64 // ToolResult: wall-clock execution time in milliseconds
	// StartedAt/EndedAt are unix-millisecond execution bounds (ToolResult).
	// Zero when the call never ran (dependency-skipped, cancelled, synthetic).
	StartedAt int64
	EndedAt   int64
	// Partial marks an early ToolDispatch emitted when a call begins (ID/Name set,
	// Args still streaming) so a frontend can show the card immediately; a second,
	// full ToolDispatch (Partial false, Args set) follows when the call completes.
	Partial bool
	// ArgChars is the cumulative argument characters received so far for a
	// Partial dispatch — a liveness signal while a large payload streams. Zero
	// on the initial start dispatch and on full dispatches.
	ArgChars int
	// ArgsPreview is a bounded head+tail excerpt (provider.ArgsPreviewExcerpt)
	// of a Partial dispatch's still-streaming arguments (tl1475), sampled for
	// a live pending-card preview. Display-only: frontends must not parse it
	// as complete JSON, never persist it as tool input, and drop it when the
	// full dispatch arrives. Empty on the initial start dispatch and on full
	// dispatches.
	ArgsPreview string
	// TokensPerSec is the sub-agent progress heartbeat: estimated streaming
	// output tokens per second over a rolling window, sampled when the
	// SubagentProgress status event was emitted. Zero means no measurable
	// output in the window (tool phases legitimately produce none); only set
	// on SubagentProgress* progress events, never on results.
	TokensPerSec int
	// Refreshed marks a repeated full ToolDispatch for the same ID whose file
	// preview or resolved proxy metadata changed after the initial dispatch.
	// Frontends that can upsert by ID should replace the existing card;
	// append-only sinks should ignore it to avoid duplicate tool cards.
	Refreshed bool
	// ParentID, when set, is the ID of the tool call that spawned this one — a
	// sub-agent's calls carry the parent `task` call's ID so a frontend can nest
	// them under it. Empty for top-level calls.
	ParentID string
	// AttemptID is the host-local stream_attempt id that produced a speculative
	// partial ToolDispatch. Empty for committed/full dispatches and for nested
	// sub-agent tools. Frontends must only journal partial events whose
	// AttemptID matches the active stream_attempt begin.
	AttemptID string
	FileDiff
	Profile *Profile // ToolDispatch: subagent model/effort (set for task/skill calls)
	// Subagent outcome metadata is host/UI-only and never enters provider requests.
	SubagentRef       string
	SubagentStatus    string
	SubagentErrorCode string
	SubagentRetryable bool
	// Execution is optional local shell metadata (ToolResult). Never sent to
	// model providers; omitempty keeps old wire readers compatible.
	Execution *ShellExecution
	// Workspace mutation metadata is host-only and is omitted from eventwire.
	WorkspaceMutation bool
	WorkspacePaths    []string
	WorkspaceAllPaths bool
}

// ShellExecution mirrors tool.ShellExecution for event sinks without importing
// the tool package (event is a lower-level dependency of tool consumers).
type ShellExecution struct {
	Kind           string `json:"kind,omitempty"`
	Shell          string `json:"shell,omitempty"`
	ShellVersion   string `json:"shellVersion,omitempty"`
	Platform       string `json:"platform,omitempty"`
	SupportsAndAnd bool   `json:"supportsAndAnd"`
	State          string `json:"state,omitempty"`
	FailurePhase   string `json:"failurePhase,omitempty"`
	ExitCode       *int   `json:"exitCode,omitempty"`
	OutputTail     string `json:"outputTail,omitempty"`
	MutationRisk   string `json:"mutationRisk,omitempty"`
	Verification   string `json:"verification,omitempty"`
	DurationMs     int64  `json:"durationMs,omitempty"`
}

// FileDiff is a previewed change carried on a writer tool's full ToolDispatch
// and on its ApprovalRequest, so a frontend can render +/- lines before the
// call runs. Diff is the unified diff (empty for read-only tools, binary files,
// or no-op changes); Added/Removed are its line tallies.
type FileDiff struct {
	Diff    string
	Added   int
	Removed int
}

// AskOption is one choice the user can pick for an AskQuestion.
type AskOption struct {
	Label       string
	Description string // optional one-line explanation shown under the label
}

// AskQuestion is one structured question the `ask` tool puts to the user.
type AskQuestion struct {
	ID      string // stable per-question id, so answers correlate back
	Header  string // short label (the tab title)
	Prompt  string // the question text
	Options []AskOption
	Multi   bool // allow selecting more than one option
}

// Ask carries an AskRequest: a batch of questions and the ID that correlates the
// controller's AnswerQuestion(ID, …) reply.
type Ask struct {
	ID        string
	Questions []AskQuestion
	TurnID    string
	// AutoDecideWaitMs (task 991) is the auto-decide window this ask will be
	// timed with, in milliseconds; 0 means the ask waits attended (no timer).
	// The controller stamps it from the same autopilotAskWaitFor() value that
	// arms its own timer, so a frontend reminder toast for a background tab
	// expires with the decision instead of counting a hardcoded copy of the
	// window — hover resets on either side keep both in step.
	AutoDecideWaitMs int64
}

// MCPInteraction carries one MCPInteractionRequest: a server-initiated
// elicitation the frontend must answer with accept/decline/cancel. Mode is
// "form" (RequestedSchema is a flat primitive JSON schema) or "url" (URL is a
// credential-free HTTP(S) target the user opens explicitly).
type MCPInteraction struct {
	ID              string
	Server          string
	Mode            string
	Message         string
	RequestedSchema json.RawMessage
	URL             string
	ElicitationID   string
	TurnID          string
}

// Extension surface kind values carried by ExtensionSurfacePayload.Kind. They
// mirror the extension protocol's structured surface kinds; "request" is
// reserved for stage-8b request surfaces (stage 8a routes blocking prompts
// through the ordinary AskRequest channel instead).
const (
	ExtensionSurfaceStatus       = "status"
	ExtensionSurfaceCard         = "card"
	ExtensionSurfaceForm         = "form"
	ExtensionSurfaceNotification = "notification"
	ExtensionSurfaceRequest      = "request"
)

// ExtensionSurfacePayload carries one extension sidecar's structured UI
// contribution for the ExtensionSurface / ExtensionStatus kinds. The structs
// mirror the Extension Protocol v2 UI payload DTOs field-for-field so any
// frontend can render them with native widgets; the protocol stays
// structured-only (no HTML/CSS/JS/URLs). All user-visible strings are already
// credential-redacted by the host UI hub before the event is emitted. Exactly
// one sub-struct is set, selected by Kind.
type ExtensionSurfacePayload struct {
	PluginID     string
	SurfaceID    string
	SessionID    string
	Generation   uint64
	Kind         string // status | card | form | notification (request reserved)
	Status       *ExtensionStatusView
	Card         *ExtensionCardView
	Form         *ExtensionFormView
	Notification *ExtensionNotificationView
}

// ExtensionStatusView is a one-line status contribution (mirrors the
// protocol's UIStatusPayload).
type ExtensionStatusView struct {
	Label    string
	Detail   string
	Severity string // info | warn | error
	Progress *float64
}

// ExtensionKeyValue is one labelled value row in a card (mirrors UIKeyValue).
type ExtensionKeyValue struct {
	Key   string
	Value string
}

// ExtensionActionRef renders a button invoking a declared extension action
// (mirrors UIActionRef).
type ExtensionActionRef struct {
	ActionID string
	Label    string
}

// ExtensionCardView is a rich read-only surface (mirrors UICardPayload).
type ExtensionCardView struct {
	Title    string
	Markdown string
	Text     string
	Fields   []ExtensionKeyValue
	Progress *float64
	Actions  []ExtensionActionRef
}

// ExtensionFormField is one input row of a form surface (mirrors UIFormField).
type ExtensionFormField struct {
	Key      string
	Label    string
	Kind     string // confirm | input | select | multiselect
	Options  []string
	Default  any
	Required bool
}

// ExtensionFormView is an editable surface; submissions return to the
// extension through the UI hub (mirrors UIFormPayload).
type ExtensionFormView struct {
	Title   string
	Message string
	Fields  []ExtensionFormField
}

// ExtensionNotificationView is a transient toast-style message (mirrors
// UINotificationPayload).
type ExtensionNotificationView struct {
	Title    string
	Body     string
	Severity string // info | warn | error
}

// Compaction carries a context-compaction pass for the CompactionStarted /
// CompactionDone events. On CompactionStarted only Trigger is set. On
// CompactionDone, Messages/Summary/Archive are filled in (an aborted pass leaves
// Summary empty). Trigger is "auto" (the prompt reached the window threshold) or
// "manual" (the user ran /compact).
type Compaction struct {
	Trigger  string // "auto" | "manual"
	Messages int    // Done: how many messages were folded into the summary
	Summary  string // Done: the briefing the agent keeps relying on
	Archive  string // Done: path the dropped originals were archived to ("" if none)
	Done     int    // Progress: fragments summarized so far
	Total    int    // Progress: total fragments in the chunked pass
	// Tokens/TokensPerSec are Progress-only (任务 556): the live summarizer
	// output estimate and cumulative throughput since the pass began. Tokens is
	// a chars÷4 estimate aligned with the frontend run-strip fallback, not the
	// provider-reported usage that lands in CompactionTelemetry on Done. 0
	// means "not emitted yet" — frontends hide the readout until nonzero.
	Tokens       int // Progress: estimated summarizer output tokens so far
	TokensPerSec int // Progress: cumulative tokens/second since the pass began
	// 任务 867: Done-only outcome ("ok"|"failed"|"aborted"; "" = legacy
	// sender). Failed passes were slog-only and vanished from the UI while
	// the watermark climbed; Attempt counts consecutive failures.
	Outcome string // Done: "" | "ok" | "failed" | "aborted"
	Attempt int    // Done(failed): 1-based consecutive-failure counter for the session
	Reason  string // Done(failed): short failure classification for display
	// 任务 1021: 1-based pass counter WITHIN one compression session. A
	// pressure episode over a very large transcript runs several back-to-back
	// passes (the ladder plus follow-up Prepare rounds); every Started
	// carries the pass number and every Done echoes it, so a frontend can
	// hold ONE in-progress card until the session's LAST pass resolves
	// instead of flipping to the「已压缩」terminal card after the first.
	// A successful pass closes the session (the next Started restarts at
	// 1); failed/aborted passes leave it open so the retry keeps the same
	// card. 0 = legacy sender / not part of a tracked session.
	Pass int
	// tl1648 (Done-failed only): whether a valid projection is already
	// serving the wire. False means THIS pass installed nothing — the token
	// reading will not drop until a later pass succeeds. True means the
	// reading reflects a previously installed fold.
	FoldInstalled bool
	// tl1648 (Done-failed only): unix millis of the last successful fold
	// install in this session; 0 = unknown (no success recorded since the
	// lineage started). Lets the failed card answer "上次成功压缩是什么时候".
	LastSuccessAt int64
	// tl2157 (Done-failed only): closed failure-class token the failed card's
	// expandable err_type line renders ("merge" | "compress" | …; the same
	// class prefix the compaction-failed telemetry line prints after
	// err_type=). "" = legacy sender / class unknown — frontends hide the
	// line. Display-safe by construction: a fixed token, never transcript
	// content (same no-content contract as Reason).
	ErrType string
	// tl1689 补强 (Done-ok only): the release figures the terminal card's
	// hover metrics card states. SourceTokens/ProjectionTokens are the
	// billed-token read before vs after the pass (释放量 821.8K→215.6K 式);
	// SummaryHit/SummaryMissTokens split the summarizer request's input by
	// cache outcome; DurationMs is the pass's begin→Done wall time. 0 =
	// not carried (legacy sender / unknown) — frontends hide the row.
	SourceTokens      int
	ProjectionTokens  int
	SummaryHitTokens  int
	SummaryMissTokens int
	// tl1914 (Done-ok only): provider-reported completion tokens of the
	// summarizer request (tele.OutputTokens). 0 = provider did not report
	// usage or legacy sender — frontend degrades to estimate-only (~N).
	SummaryOutputTokens int
	DurationMs          int64
	// tl2105b 增量3 (Progress + Done-failed): per-fragment state of the
	// chunked pass — the pending card's hover popover renders 分几段/几段在压/
	// 每段长度/每段进度 from it; tl2157 lets the failed Done carry the same
	// final snapshot so the failed card keeps the 15/15 完成分段可见 (the
	// pass's per-fragment facts outlive the pending state). Empty = legacy
	// sender or a single-summary pass (no popover). Transcript content never
	// rides this — counts and statuses only (the meter's no-content contract).
	Segments []CompactionSegment
	// tl2370 (Progress + Done): the chunked pass's stage — "segments" |
	// "segments_done" | "merging" | "committing" (分段中/分段完成/合并中/
	// 待提交). "" = legacy sender / single-summary pass. Forward-only latch;
	// late events after Done cannot resurrect a terminal card.
	Stage string
	// tl2370 (Progress + Done): THIS pass's request accounting. nil = legacy
	// sender / single-summary pass — rows hide (未知), never inferred from the
	// segment count. Actual dispatches only.
	Stats *CompactionRunStats
	// tl2370 (Progress + Done): the SESSION's cumulative accounting (failed
	// and aborted passes included) — absolute values, replaced on every event
	// (replay-safe). nil = legacy sender.
	SessionStats *CompactionRunStats
	// tl2370 (Done-ok only): the digest carries the provider truncation tail
	// marker (tl2120r3 L3①) — the terminal card states 摘要缺尾, not fully
	// applied. false = complete digest or legacy sender.
	SummaryTruncated bool
}

// CompactionSegment is one fragment's live state within a chunked compaction
// pass (tl2105b 增量3). tl2370: the list is kept in SOURCE order (children
// insert at the parent's position); Parent links a child to the segment it
// was split from (0 = plan root) — the retired parent stays traceable.
type CompactionSegment struct {
	Index        int    `json:"index"`                  // 1-based, oldest fragment = 1
	Status       string `json:"status"`                 // "pending" | "running" | "done" | "split"
	Messages     int    `json:"messages,omitempty"`     // fragment body message count
	Tokens       int    `json:"tokens,omitempty"`       // fragment body size, planner-ruler estimate (tl2370: estimatedPromptTokens — the same caliber the splitter priced the split with)
	OutputTokens int    `json:"outputTokens,omitempty"` // digest output: provider-billed actual when usage is reported, dual-density estimate otherwise (tl2156)
	Parent       int    `json:"parent,omitempty"`       // tl2370: index of the segment this one was split from; 0 = plan root
}

// CompactionRunStats is the per-pass (or per-session) request accounting of a
// chunked compaction pass (tl2370): SegmentRequests+MergeRequests = every
// summarizer request dispatched; RetryRequests is a DECLARED SUBSET of those
// two. PlannedSegments = the pre-run split plan; SplitCount = runtime half-
// splits; ReusedSegments = carry-served digests without a re-send. Counts only.
type CompactionRunStats struct {
	PlannedSegments int `json:"plannedSegments,omitempty"`
	SplitCount      int `json:"splitCount,omitempty"`
	SegmentRequests int `json:"segmentRequests,omitempty"`
	MergeRequests   int `json:"mergeRequests,omitempty"`
	RetryRequests   int `json:"retryRequests,omitempty"` // subset of SegmentRequests+MergeRequests
	ReusedSegments  int `json:"reusedSegments,omitempty"`
}

// ContextMaintenance is the typed wire-safe receipt for snip/prune/noop/
// blocked operations. Transcript bytes are represented by hashes and counts.
type ContextMaintenance struct {
	Status              string `json:"status,omitempty"`
	Action              string `json:"action,omitempty"`
	Trigger             string `json:"trigger,omitempty"`
	OperationID         string `json:"operationId,omitempty"`
	InputTokens         int    `json:"inputTokens,omitempty"`
	ResultTokens        int    `json:"resultTokens,omitempty"`
	SavedTokens         int    `json:"savedTokens,omitempty"`
	AffectedToolResults int    `json:"affectedToolResults,omitempty"`
	ProjectionVersion   uint64 `json:"projectionVersion,omitempty"`
	CacheBreak          bool   `json:"cacheBreak,omitempty"`
	Reason              string `json:"reason,omitempty"`
	// FoldInstalled marks a failed/blocked summary refresh that follows an
	// already-installed fold in the same maintenance pass: the compaction is
	// kept, only the refresh is missing. Clients must not render this state as
	// the compaction failing (task 633).
	FoldInstalled bool `json:"foldInstalled,omitempty"`
}

// GuardianResult carries the outcome of a guardian sub-agent safety review.
// Emitted with Kind=GuardianAssessment after each review completes.
type GuardianResult struct {
	ID                string            // unique review id
	Tool              string            // tool being reviewed (e.g. "bash")
	Subject           string            // call subject (e.g. "rm -rf /tmp/build")
	Outcome           string            // "allow" | "deny"
	RiskLevel         string            // "low" | "medium" | "high" | "critical"
	UserAuthorization string            // "unknown" | "low" | "medium" | "high"
	Rationale         string            // one-sentence reason
	DurationMs        int64             // wall-clock review time
	Usage             *provider.Usage   // guardian review token telemetry
	Pricing           *provider.Pricing // for cost display (nil = omit cost)
}

// AskAnswer is the user's reply to one AskQuestion: the chosen option label(s)
// (a free-typed answer is carried as a single Selected entry).
type AskAnswer struct {
	QuestionID string
	Selected   []string
}

// FinalReadiness carries machine-readable recovery requirements on TurnDone.
// Missing values are stable category ids; user-facing detail stays localized in
// the frontend instead of scraping the diagnostic error string.
type FinalReadiness struct {
	Attempts int      `json:"attempts,omitempty"`
	Missing  []string `json:"missing,omitempty"`
}

const (
	UsageSourceExecutor         = "executor"
	UsageSourcePlanner          = "planner"
	UsageSourceSubagent         = "subagent"
	UsageSourceCompaction       = "compaction"
	UsageSourceClassifier       = "classifier"
	UsageSourceTitle            = "title"
	UsageSourceCapabilityRouter = "capability-router"
	UsageSourceRecoveryReviewer = "recovery-reviewer"
	UsageSourceGoalEvaluator    = "goal-evaluator"
)

// Event is one increment in a turn's event stream. Read the field(s) documented
// for Kind; the others are zero.
type Event struct {
	Kind       Kind
	PromptKind string     // interactive prompt kind for lifecycle events
	TurnID     string     // stable id of the owning top-level turn
	Sequence   uint64     // monotonic session-local event sequence
	Status     TurnStatus // lifecycle state after this event
	Text       string     // Reasoning / Text / Message / Notice / Phase
	ModelRef   string     // Usage: canonical "provider/model" ref that produced this usage
	Detail     string     // Notice: optional diagnostic text for expandable details
	Code       string     // Notice: stable id for frontend localization; empty = unmapped
	// Suggestion (任务 1079)：Notice 专属的可选「怎么办」行——「发生了什么」
	// 之外的下一步建议（切 tab / 换措辞 / 关窗口…）。为空时前端完全不渲染
	// 该行（默认关语义，与改动前逐字一致）。1079-b：文案不在 Go 侧回填，
	// 前端按 Code 从 locale 词典（notice.suggestion.*，三语）取；本字段仅供
	// 发射方显式硬指定。非 Notice 的 Kind 忽略此字段。
	Suggestion       string                    // Notice: optional "what to do next" line (tl1079)
	Reasoning        string                    // Message: the full reasoning chain
	MemoryCitations  []provider.MemoryCitation // Message: local memory references displayed by rich frontends
	Tool             Tool                      // ToolDispatch / ToolResult
	Usage            *provider.Usage           // Usage
	Pricing          *provider.Pricing         // Usage: rate card for quote middleware (nil = omit cost)
	CostQuote        *billing.CostQuote        // Usage: host-side quote; sinks must not reprice
	Source           string                    // optional display/event source (executor, planner, subagent, ...)
	UsageSource      string                    // Usage: billable call source; empty means executor for compatibility
	CacheDiagnostics *CacheDiagnostics         // Usage: cache-churn attribution (nil = N/A)
	// SessionHit/SessionMiss carry cumulative cache tokens across the whole
	// session (Usage events only), so a frontend can show the aggregate hit-rate
	// — which doesn't crater on a short turn or after compaction — alongside
	// Usage's single-turn numbers.
	SessionHit         int                      // Usage: cumulative cache-hit prompt tokens this session
	SessionMiss        int                      // Usage: cumulative cache-miss prompt tokens this session
	Level              Level                    // Notice
	Audience           NoticeAudience           // Notice: empty = ordinary frontend delivery; operator = no end-user chat forwarding
	Approval           Approval                 // ApprovalRequest
	Ask                Ask                      // AskRequest
	MCPInteraction     MCPInteraction           // MCPInteractionRequest
	Extension          *ExtensionSurfacePayload // ExtensionSurface / ExtensionStatus (nil for every other kind)
	Err                error                    // TurnDone: non-nil on failure
	Cancelled          bool                     // TurnDone: Cancel was requested while the turn was active
	Outcome            string                   // TurnDone: optional machine-readable recoverable outcome
	Readiness          *FinalReadiness          // TurnDone: structured final-readiness recovery state
	ProtocolRecovery   *provider.ProtocolRecoveryAction
	Diagnostic         *provider.FailureDiagnostic
	RecoveryCheckpoint bool                // local durable recovery checkpoint, not a notice
	Receipt            *CompletionReceipt  // TurnDone: what the host verified, and what it could not
	CheckpointTurn     *int                // TurnDone: authoritative checkpoint for this turn's visible user message
	Compaction         Compaction          // Compaction
	Maintenance        *ContextMaintenance // ContextMaintenanceEvent
	Guardian           GuardianResult
	DecisionReceipt    *provider.DecisionReceipt // Notice: durable user decision receipt
	WriteIntent        bool                      // local write-ahead checkpoint, not a user notice
	// Transient (tl1923) marks a Notice as in-memory only, following the
	// hostAnnounced in-memory-only precedent (tl1712): the sink still delivers
	// it live — frontends show it exactly once, now — but every persistence
	// and replay face skips it. The turn-event ledger does not append it
	// (control/turn_events.go) and the desktop display buffer does not record
	// it (display_turn_buffer.go), so it never lands in the transcript files
	// and never replays when a historical session is reopened. Emission and
	// dedup logic are unchanged; only the disk face is cut. Zero (default)
	// preserves the existing persist-and-replay contract.
	Transient     bool                // Notice: live-only, never persisted or replayed (tl1923)
	Recovery      *RecoveryStatus     // optional local recovery details
	RetryAttempt  int                 // Retrying/Connecting: 1-based attempt (0 on the Connecting clear frame)
	RetryMax      int                 // Retrying/Connecting: total attempts before giving up
	RetryScope    RetryScope          // Retrying/Connecting: "connect" | "headers" | "stream" | "protocol"; empty for older emitters
	StreamAttempt StreamAttemptInfo   // StreamAttempt lifecycle
	ReadStatus    *ReadStatusPayload  // ReadStatus: one logical read's delivery state
	ReadPause     *provider.ReadPause // TurnDone: durable display-only pause receipt
	ItemID        string              // correlates durable inbox events
	// MessageID (tl2256) is the transcript message's durable id for the message
	// row this event materializes (user_input announce: the id minted for the
	// user message the turn will append). Live emission, the turn-event ledger
	// replay and the hydrate page (HistoryMessage.MessageID) all carry the SAME
	// id, so the frontend admission gate can adjudicate duplicates by identity
	// instead of content twins. Never provider-visible; never part of any
	// transcript digest (messageForSessionIdentity folds it out). Empty on
	// emitters that cannot know the id yet (desktop direct-submission
	// announces) — consumers keep the legacy heuristics for those.
	MessageID     string              // transcript message id (tl2256, durable identity)
	// At (tl 1152) is the event's domain wall clock (unix milliseconds) — the
	// moment the payload's durable record was created, NOT the emit/serialize
	// instant. UserInput/Steer carry the inbox item's CreatedAt so a delayed or
	// replayed delivery (next-morning frontend startup reprojecting overnight
	// turns) stamps the bubble with the real send time instead of the replay
	// batch's processing time (many bubbles sharing one "09:34"). Zero means
	// "not stamped": consumers keep their existing fallback. The field rides
	// the turn-event ledger (ToWire → Envelope.Event), so replays return the
	// original time rather than re-stamping.
	At           int64                    // domain time (unix ms); 0 = unstamped
	// MergedSegments (tl2151) rides a merged user_input with the merge stamp's
	// structured per-segment metadata (the carrier envelope's
	// Extra["mergedSegmentsV1"] JSON verbatim). Empty on non-merged inputs,
	// steer notices and older emitters; consumers fall back to the existing
	// text-split path. Additive only - never mutated (只加不改).
	MergedSegments string
	SessionPath  string                   // routes Serve frames
	SessionReset bool                     // SessionChanged came from /new or /clear, not resume/recovery
	Workspace    *WorkspaceChangedPayload // WorkspaceChanged (host-local)
	// PhaseName is set on TurnPhase events (working|checking|verifying|reviewing).
	PhaseName TurnPhaseName
	// Completion is set on CompletionSummary events.
	Completion *CompletionSummaryInfo
	// Workflow is set on WorkflowNode events (task 685).
	Workflow *WorkflowNodeInfo
	// UserMessage (tl2355) rides TurnStarted with the user message that opens
	// the turn, so a remote frontend can render the user's own row the moment
	// the turn starts instead of waiting for a transcript hydrate. Emitters
	// that have the text at the emission point fill it; emitters that cannot
	// (the controller admission frame precedes the transcript append and the
	// serve submission path mints the durable id at append time) leave it nil
	// or carry an empty ID — consumers keep their existing behavior on
	// omission. Nil for every other kind.
	UserMessage *TurnUserMessage
}

// TurnUserMessage (tl2355) is the user message payload TurnStarted carries so
// remote frontends can render the opening user row immediately (see
// Event.UserMessage). ID is the transcript message's durable id (tl2256 chain)
// when the emitter minted it before emission — the SAME id the announce, the
// appended transcript row and the hydrate page carry — and empty when the id
// only exists after append (serve submission path); consumers must treat an
// empty ID as "dedupe by content/time", not "no dedupe". Content is the
// user-authored text (display text, unexpanded references). Timestamp is unix
// milliseconds.
type TurnUserMessage struct {
	ID        string `json:"id,omitempty"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	Timestamp int64  `json:"timestamp,omitempty"`
}

type WorkspaceWatchState string

const (
	WorkspaceWatchActive      WorkspaceWatchState = "active"
	WorkspaceWatchDegraded    WorkspaceWatchState = "degraded"
	WorkspaceWatchUnavailable WorkspaceWatchState = "unavailable"
)

type WorkspaceRevision struct {
	Content     uint64 `json:"content"`
	Tree        uint64 `json:"tree"`
	WorkingTree uint64 `json:"workingTree"`
	GitMeta     uint64 `json:"gitMeta"`
	Session     uint64 `json:"session"`
}

type WorkspacePathChange struct {
	Path    string `json:"path"`
	OldPath string `json:"oldPath,omitempty"`
	Op      string `json:"op"`
}

type WorkspaceChangedPayload struct {
	Revisions  WorkspaceRevision
	Changes    []WorkspacePathChange
	AllPaths   bool
	Source     string
	WatchState WorkspaceWatchState
}

// ReadinessAuditSink is an optional sink capability. Sinks that do not care
// about readiness audit receipts can implement only Sink and will ignore them.
type ReadinessAuditSink interface {
	RecordReadinessAudit(evidence.ReadinessAudit)
}

// AnchorSafetyAudit is a content-free shadow decision for an anchor-based
// writer. It contains only bounded enums/counts; paths, anchors, source text,
// and digests never leave the host-side observation ledger.
type AnchorSafetyAudit struct {
	Mode                  string
	TaskMode              string
	RangeLines            int
	ObservationAge        int
	LegacyAllowed         bool
	ShadowAllowed         bool
	Reason                string
	SameBatchReadRejected bool
}

type AnchorSafetyAuditSink interface {
	RecordAnchorSafetyAudit(AnchorSafetyAudit)
}

func RecordAnchorSafetyAudit(s Sink, a AnchorSafetyAudit) {
	if nilutil.IsNil(s) {
		return
	}
	if as, ok := s.(AnchorSafetyAuditSink); ok {
		as.RecordAnchorSafetyAudit(a)
	}
}

// TurnCompletionSink is an optional sink capability for synchronous controller
// entry points that do not publish a TurnDone UI event. It keeps accounting
// independent from frontend event lifecycles without synthesizing an event that
// transports may mistake for an interactive completion.
type TurnCompletionSink interface {
	RecordTurnCompletion()
}

// RecordTurnCompletion records one successfully admitted top-level controller
// run on sinks that opt into completion accounting.
func RecordTurnCompletion(s Sink) {
	if nilutil.IsNil(s) {
		return
	}
	if ts, ok := s.(TurnCompletionSink); ok {
		ts.RecordTurnCompletion()
	}
}

// OperationAuditSink is an optional sink capability for operation-lifecycle
// counters. Implementations must keep it content-free: the audit carries host
// identifiers only, never paths, arguments, or tool output.
type OperationAuditSink interface {
	RecordOperationAudit(evidence.OperationAudit)
}

// RecordOperationAudit reports one operation transition to a sink that wants
// the counters; every other sink ignores it.
func RecordOperationAudit(s Sink, a evidence.OperationAudit) {
	if nilutil.IsNil(s) || a.Metric == "" {
		return
	}
	if os, ok := s.(OperationAuditSink); ok {
		os.RecordOperationAudit(a)
	}
}

// RecordReadinessAudit forwards a readiness audit receipt to sinks that opt in.
func RecordReadinessAudit(s Sink, a evidence.ReadinessAudit) {
	if nilutil.IsNil(s) {
		return
	}
	if rs, ok := s.(ReadinessAuditSink); ok {
		rs.RecordReadinessAudit(a)
	}
}

// ProtocolRecoveryKind is a content-free internal observation about a provider
// protocol repair. It is deliberately separate from Event/Notice so recovery
// stays invisible in chat transcripts and frontends do not need to understand
// provider implementation details.
type ProtocolRecoveryKind string

const (
	ProtocolRecoveryMissingReasoningDetected        ProtocolRecoveryKind = "missing_reasoning_detected"
	ProtocolRecoveryMissingReasoningRetryAttempted  ProtocolRecoveryKind = "missing_reasoning_retry_attempted"
	ProtocolRecoveryMissingReasoningRetryRecovered  ProtocolRecoveryKind = "missing_reasoning_retry_recovered"
	ProtocolRecoveryMissingReasoningRetryReplaced   ProtocolRecoveryKind = "missing_reasoning_retry_replaced_response"
	ProtocolRecoveryMissingReasoningRetrySuppressed ProtocolRecoveryKind = "missing_reasoning_retry_suppressed"
	ProtocolRecoveryMissingReasoningFallback        ProtocolRecoveryKind = "missing_reasoning_fallback_used"
	ProtocolRecoveryReasoningOverflowDetected       ProtocolRecoveryKind = "reasoning_overflow_detected"
	ProtocolRecoveryClientToolRejected              ProtocolRecoveryKind = "client_tool_rejected_unreplayable_reasoning"
	ProtocolRecoveryServerSearchSalvaged            ProtocolRecoveryKind = "server_search_history_salvaged"
	ProtocolRecoveryHistoryRepaired                 ProtocolRecoveryKind = "unreplayable_history_repaired"
	ProtocolRecoveryReasoningReplay400Detected      ProtocolRecoveryKind = "reasoning_replay_400_detected"
	ProtocolRecoveryReasoningReplay400Recovered     ProtocolRecoveryKind = "reasoning_replay_400_recovered"
)

type ProtocolRecoveryAudit struct {
	Kind ProtocolRecoveryKind
}

// ContractShadowAudit is the shadow task-contract's end-of-turn summary:
// counts and enums only, never requirement text. Shadow means observed, not
// enforced — the old control logic still decides behavior.
type ContractShadowAudit struct {
	Intent                string
	Requirements          int
	RequirementsSatisfied int
	Checks                int
	ChecksSatisfied       int
	Epoch                 uint64
	Verdict               string
	Complete              bool
	ReadyToFinalize       bool
}

// ContractShadowAuditSink is an optional sink capability; implementations
// must keep it content-free, like every other audit channel.
type ContractShadowAuditSink interface {
	RecordContractShadow(ContractShadowAudit)
}

// RecordContractShadow forwards the shadow contract summary only to sinks
// that explicitly opt in. Ordinary UI sinks receive nothing.
func RecordContractShadow(s Sink, a ContractShadowAudit) {
	if nilutil.IsNil(s) {
		return
	}
	if cs, ok := s.(ContractShadowAuditSink); ok {
		cs.RecordContractShadow(a)
	}
}

// CompletionReportAudit is the host-authored completion report's end-of-turn
// summary: counts, enums, and gap kinds only, never paths or command text.
// The gap counters carry the point — what the turn left unproven.
type CompletionReportAudit struct {
	Verdict             string
	Risk                string
	Criteria            int
	CriteriaSatisfied   int
	Changes             int
	ChangesUnreviewed   int
	Verifications       int
	VerificationsFailed int
	VerificationsStale  int
	Gaps                int
	GapKinds            []string
	// ClaimsVerified counts the turn's own asserted verifications;
	// ClaimsUnbacked is how many of them the ledger did not support.
	ClaimsVerified int
	ClaimsUnbacked int
}

// CompletionReportAuditSink is an optional sink capability; implementations
// must keep it content-free, like every other audit channel.
type CompletionReportAuditSink interface {
	RecordCompletionReport(CompletionReportAudit)
}

// RecordCompletionReport forwards the completion summary only to sinks that
// explicitly opt in. Ordinary UI sinks receive nothing.
func RecordCompletionReport(s Sink, a CompletionReportAudit) {
	if nilutil.IsNil(s) {
		return
	}
	if cs, ok := s.(CompletionReportAuditSink); ok {
		cs.RecordCompletionReport(a)
	}
}

// MemoryRecallAudit summarizes one automatic-recall decision: identifiers,
// scores, and budget numbers only — never the query or fact text.
type MemoryRecallAudit struct {
	Hits       []MemoryRecallHit
	UsedChars  int
	Omitted    int
	Suppressed string // reason recall stayed silent; "" when hits were injected
	// Shadow is the Retrieval V2 ranking (telemetry only, never served).
	Shadow []MemoryRecallHit
}

// MemoryRecallHit is one recalled fact's content-free fingerprint.
type MemoryRecallHit struct {
	ID        string
	Revision  int
	Scope     string
	Type      string
	Freshness string
	Score     float64
}

// MemoryRecallSink is an optional sink capability; implementations must keep
// it content-free, like every other audit channel.
type MemoryRecallSink interface {
	RecordMemoryRecall(MemoryRecallAudit)
}

// RecordMemoryRecall forwards a recall decision only to sinks that explicitly
// opt in. Ordinary UI sinks receive nothing.
func RecordMemoryRecall(s Sink, a MemoryRecallAudit) {
	if nilutil.IsNil(s) {
		return
	}
	if mr, ok := s.(MemoryRecallSink); ok {
		mr.RecordMemoryRecall(a)
	}
}

// DelegationAdmissionAudit is the shadow admission verdict for one expensive
// delegation call: tool name and enums only, never the query or prompt text.
// Shadow means observed, not enforced — no call is blocked.
type DelegationAdmissionAudit struct {
	Tool    string
	Verdict string // "allow" | "deny"
	Reason  string // e.g. "local_fix_no_external_need"
	Intent  string // compatibility field; no longer classified from prompt text
}

// DelegationAdmissionSink is an optional sink capability; implementations
// must keep it content-free, like every other audit channel.
type DelegationAdmissionSink interface {
	RecordDelegationAdmission(DelegationAdmissionAudit)
}

// RecordDelegationAdmission forwards a shadow admission verdict only to sinks
// that explicitly opt in. Ordinary UI sinks receive nothing.
func RecordDelegationAdmission(s Sink, a DelegationAdmissionAudit) {
	if nilutil.IsNil(s) {
		return
	}
	if da, ok := s.(DelegationAdmissionSink); ok {
		da.RecordDelegationAdmission(a)
	}
}

// OutcomeProgressSink is an optional sink capability for the shadow outcome
// scorer's per-round samples: counts only, never paths or commands. Shadow
// means observed, not enforced — the novelty guard still decides behavior.
type OutcomeProgressSink interface {
	RecordOutcomeProgress(evidence.OutcomeSample)
}

// RecordOutcomeProgress forwards a shadow outcome sample only to sinks that
// explicitly opt in. Ordinary UI sinks receive nothing.
func RecordOutcomeProgress(s Sink, sample evidence.OutcomeSample) {
	if nilutil.IsNil(s) {
		return
	}
	if op, ok := s.(OutcomeProgressSink); ok {
		op.RecordOutcomeProgress(sample)
	}
}

// ProtocolRecoveryAuditSink is an optional sink capability. Implementations
// must keep it content-free; prompts, responses, endpoints, model names, and
// tool arguments do not belong in this audit channel.
type ProtocolRecoveryAuditSink interface {
	RecordProtocolRecovery(ProtocolRecoveryAudit)
}

// RecordProtocolRecovery forwards a content-free recovery observation only to
// sinks that explicitly opt in. Ordinary UI sinks receive nothing.
func RecordProtocolRecovery(s Sink, a ProtocolRecoveryAudit) {
	if nilutil.IsNil(s) {
		return
	}
	if rs, ok := s.(ProtocolRecoveryAuditSink); ok {
		rs.RecordProtocolRecovery(a)
	}
}
