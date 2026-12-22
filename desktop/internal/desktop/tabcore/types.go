// Code moved verbatim from package main tabs.go (tl2010d 原子相 stage1).
// Fields/idents referenced from main are exported by the converge loop.
package tabcore

import (
	"context"
	crand "crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"reasonix/desktop/internal/desktop/appruntime"
	"reasonix/desktop/internal/desktop/applog"
	"reasonix/desktop/internal/desktop/silenttrace"
	"reasonix/internal/agent"
	"reasonix/internal/fileutil"
	fileencoding "reasonix/internal/fileutil/encoding"
	"reasonix/internal/gitcmd"
	"reasonix/internal/iostate"
	"reasonix/internal/turnevent"
	"reasonix/internal/turntrace"
	"reasonix/internal/worktree"

	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/internal/billing"
	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/eventwire"
	"reasonix/internal/evidence"
	"reasonix/internal/provider"
)

// ---- tl2010d stage1: moved from tabs.go ----

const displayPersistRetryLimit = 4

// TabDisplayState follows one live runtime across visible, detached, and
// reattached WorkspaceTab wrappers. Keeping one shared state pointer closes the
// handoff window where an event already routed to the old wrapper could append
// after a clone copied its buffers.
type TabDisplayState struct {
	Mu             sync.Mutex
	planner        DisplayTurnBuffer
	executor       DisplayTurnBuffer
	PendingWrites  []*PendingDisplayWrite
	PersistRunning bool
}

type PendingDisplayWrite struct {
	Dir         string
	SessionPath string
	UserContent string
	Messages    []HistoryMessage
	Persist     func(string, string, string, []HistoryMessage) error
	OnPersisted func()
	OnRetry     func()
}

// WorkspaceTab is one open conversation tab in the desktop. Each tab owns an
// independent controller (its own agent, session, tool registry, plugin host,
// memory, permissions) scoped to a workspace root, so multiple projects and
// topics can be active concurrently without interfering.
type WorkspaceTab struct {
	ID                string // stable random id
	Scope             string // "project" | "global"
	WorkspaceRoot     string // project root dir (empty for global)
	SharedHostKey     string // opaque key for the shared plugin host (set by buildTabController)
	TopicID           string // topic within the project
	TopicTitle        string // display title
	TopicTitleSource  string // auto or manual; controls localization at API boundaries
	SessionPath       string // exact .jsonl file this tab continues
	SessionGeneration uint64 // bumps on session rotation (clear/new); frontend hydrate identity
	// restoredMissingPath (tl 1266) 记录「恢复时点实体查无」的那条声明路径：
	// restorePersistedTabs 在还原持久化 tab 布局时对 entry.SessionPath 做一次
	// 存在性判定，查无则存路径本身。这是唯一能安全区分「重启后恢复的旧会话
	// （文件该在而不在）」与「本进程新建会话（文件尚未首轮落盘）」的时刻——
	// 新建 tab 不带标记。存路径而非布尔是有意的：标记只对同一路径生效
	// （sessionRuntimeKey 归一比对），tab 轮换到新会话（/new、clear、rebind、
	// 换绑历史会话）后自动失活，无需在每个路径变更点清除；实体重新出现则由
	// 实时 Stat 自愈（见 tabSessionDisconnected）。
	RestoredMissingPath string
	ReadOnly            bool                     // true for external channel transcripts opened for browsing
	Takeover            struct{ Spectator bool } // handoff state grouped by its cross-runtime lifetime
	Ctrl                control.SessionAPI       // nil while booting / on error
	Label               string                   // model label (for the tab badge)
	Ready               bool                     // true once boot.Build completes
	StartupErr          string                   // build error, surfaced to the frontend
	StartupErrLeaseHeld bool                     // true when StartupErr can be retried after a session lease releases
	ModelApplication    TabModelApplicationState // guarded by App.Mu; never persisted
	RuntimeID           string                   // process-local SessionRuntime registry identity
	SessionLease        *agent.SessionLease
	SessionLeaseMu      sync.Mutex
	TakeoverWatchStopCh chan struct{}
	SessionLeaseKey     atomic.Pointer[string] // lock-free mirror; updated with SessionLease under SessionLeaseMu
	Sink                *TabEventSink          // routes events with this tab's ID
	// TakeoverWatchStart/Stop 是 main 侧接管桥的钩子（tl2010e：域控制留 main，
	// 构造点注入；nil 安全）。storeSessionLeaseRuntimeKey 收敛点经此驱动。
	TakeoverWatchStart func(key string)
	TakeoverWatchStop  func()
	BuildCancel        context.CancelFunc // cancels in-flight boot for tabs removed before Ready
	BuildGeneration    uint64             // identifies the current in-flight build
	// buildDone is closed exactly once when the build that owns buildDoneGen
	// terminates (success, failure, or superseded abandon). Topic-activation
	// completions wait on it to learn that the controller build finished
	// without polling. Guarded by App.Mu alongside buildGeneration; always
	// nil-ed after close so a replacement build can install a fresh channel.
	BuildDone    chan struct{}
	BuildDoneGen uint64
	Removed      bool       // set when the visible tab is pruned/closed before build completes
	ReconcileMu  sync.Mutex // serializes stale controller workspace repair for this tab
	TurnStartMu  sync.Mutex // serializes foreground turn admission for this tab
	// reconcileMemo is the task-639 fingerprint (tab_reconcile_memo.go),
	// task 691 extended to every reconcileTabWithPinnedSessionMeta caller:
	// when it matches the live inputs the reconcile is skipped and its stored
	// (path, ok) outcome served. Guarded by App.Mu; never persisted.
	ReconcileMemo TabReconcileMemo

	ActivityStatus string // transient project-tree status for the in-flight turn

	// RemoteOpenedBy (tl2222) marks a tab opened through the gateway's
	// POST /tabs/open ("gateway", plus the requesting device id when the
	// X-Reasonix-Device-Id header carried one). Only such tabs may be
	// closed remotely — the remote close endpoint refuses anything else —
	// and the marker clears the moment the desktop user submits input into
	// the tab (the same grab-back gesture the takeover bridge honors on
	// local submissions). Process-local, never persisted: after a desktop
	// restart a restored tab belongs to the desktop until it is re-opened
	// remotely. Guarded by App.Mu alongside the other tab fields.
	RemoteOpenedBy string
	// OpenedAtUnix (tl2222) stamps when THIS desktop process opened the tab
	// (unix seconds). Restore paths stamp their restore time; process-local,
	// never persisted. Guarded by App.Mu.
	OpenedAtUnix int64

	SaveMu       sync.Mutex
	Saving       bool
	SaveAgain    bool
	SaveFailures int
	// lastAutosaveWarnAt debounces the user-facing autosave-failure notice:
	// a persistently failing disk (AV hold, full volume) otherwise emits a
	// chat warning for every completed turn. Logs are never debounced.
	LastAutosaveWarnAt time.Time

	// closing is set under saveMu when the tab is being torn down. Once set,
	// tabSnapshotLoop stops taking new snapshot work and CloseTab waits on
	// saveCond until any in-flight snapshot finishes - so no background
	// snapshot can write a session file back to disk after CloseTab returns.
	// Without this, deleting a just-closed session races that write and the
	// session "resurrects" (#4384).
	Closing  bool
	SaveCond *sync.Cond

	// ReadTelemetry tracks files read during this tab's session.
	ReadTelemetry  []ReadFileRecord
	UsageTelemetry SessionUsageStats
	// RuntimeCostQuote is an automatic wallet-currency hint for the live tab.
	// It is deliberately outside UsageTelemetry so it cannot be persisted into
	// telemetry/history or become configuration. Guarded by TelemMu.
	RuntimeCostDisplayCurrency string
	RuntimeCostQuote           *billing.CostQuote
	RuntimeCostGeneration      uint64 // invalidates stale wallet responses
	// TelemetrySessionKey is the sessionRuntimeKey the telemetry above belongs
	// to. Controller-side session rotations (typed /new, bot /reset) bypass the
	// App bindings, so telemetry writers and readers re-key through
	// syncTelemetryToSession before trusting the in-memory totals — otherwise a
	// previous session's cost keeps accumulating under the new session and gets
	// persisted into its sidecar (#5850).
	TelemetrySessionKey string
	TelemMu             sync.Mutex

	// Display-only output belongs to the live runtime, not a particular visible
	// tab wrapper. detach/reattach paths share this state before rebinding the
	// event sink so output cannot fall into a discarded wrapper.
	DisplayStateMu sync.Mutex
	DisplayState   *TabDisplayState

	Model            string // active model ref (for meta)
	Effort           *string
	QualityFloor     string // standard|delivery; see desktop/quality_floor.go
	Mode             string // "normal" | "plan" | "yolo" | "plan-yolo"; yolo/full access is runtime-only
	Goal             string
	ToolApprovalMode string
	// Autopilot runs this tab unattended (task 49): the goal machine bounds it by
	// wall clock and the reviewer answers approval prompts nobody is there for.
	Autopilot              bool
	AutopilotMaxRuntime    time.Duration
	AutopilotApprovalGrace time.Duration
	// Task 477: the experimental ask-timeout sub-option this tab runs with —
	// the switch plus its wait, fixed at toggle/creation time like the triple
	// above so a rebuild cannot silently change the run's semantics.
	AutopilotAskTimeoutEnabled bool
	AutopilotAskWait           time.Duration
	// Task 544: the experimental ask auto-continue sub-option this tab runs
	// with, fixed at toggle/creation time for the same reason.
	AutopilotAskAutoContinue bool
	DisabledMCP              map[string]ServerView
	McpOrder                 []string
	LastBuildResult          *boot.BuildResult // incremental extension reload

	PinnedFiles              []string
	PendingLegacyPinnedFiles []string // round-tripped until the session sidecar publishes
	PinnedFilesMu            sync.RWMutex

	// metaExtras caches the expensive MetaForTab fields (git branch, image
	// input capability) computed off the request path by
	// refreshTabMetaExtras. Lock-free reads keep MetaForTab synchronous and
	// cheap; refresh dedup goes through metaExtrasRefreshing.
	MetaExtras           atomic.Pointer[TabMetaExtras]
	MetaExtrasRefreshing atomic.Bool
}

type TabTelemetrySnapshot struct {
	Version   int               `json:"version"`
	ReadFiles []ReadFileRecord  `json:"readFiles"`
	Usage     SessionUsageStats `json:"usage"`
	// Trace 是 tl1979 的 turn 观测块（bounded 32 回合计数 + iostate 进程级
	// 累计）；可选且 omitempty——旧文件/旧读端零影响，Version 维持 3。
	Trace *turnTraceSnapshotBlock `json:"turnTrace,omitempty"`
}

func CloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func CloneServerViewMap(in map[string]ServerView) map[string]ServerView {
	out := make(map[string]ServerView, len(in))
	for name, view := range in {
		view.EnvKeys = append([]string(nil), view.EnvKeys...)
		view.HeaderKeys = append([]string(nil), view.HeaderKeys...)
		out[name] = view
	}
	return out
}

func (t *WorkspaceTab) HasActiveRuntimeWork() bool {
	if t == nil || t.Ctrl == nil {
		return false
	}
	status := t.Ctrl.RuntimeStatus()
	return status.Running || status.PendingPrompt || status.BackgroundJobs > 0
}

func (t *WorkspaceTab) ReleaseSessionLease() {
	if t == nil {
		return
	}
	t.SessionLeaseMu.Lock()
	lease := t.SessionLease
	t.SessionLease = nil
	t.StoreSessionLeaseRuntimeKey("")
	t.SessionLeaseMu.Unlock()
	if lease != nil {
		lease.Release()
	}
}

// takeSessionLease removes and returns the tab's current lease WITHOUT
// releasing it, so ownership can transfer to another holder. All access to
// t.SessionLease must go through SessionLeaseMu; never read or assign the
// field directly outside these helpers.
func (t *WorkspaceTab) TakeSessionLease() *agent.SessionLease {
	if t == nil {
		return nil
	}
	t.SessionLeaseMu.Lock()
	lease := t.SessionLease
	t.SessionLease = nil
	t.StoreSessionLeaseRuntimeKey("")
	t.SessionLeaseMu.Unlock()
	return lease
}

func (t *WorkspaceTab) StoreSessionLeaseRuntimeKey(key string) {
	if t == nil || key == "" {
		if t != nil {
			t.SessionLeaseKey.Store(nil)
		}
		if t.TakeoverWatchStop != nil {
			t.TakeoverWatchStop()
		}
		// Task 485: every lease mutation funnels through here, so the leak
		// sweeper's tracker converges at the same point. Callers hold
		// SessionLeaseMu (see syncSessionLeaseTracker's contract).
		syncSessionLeaseTracker(t, key)
		return
	}
	// Single convergence point: every lease path (acquire, handoff, swap,
	// adopt, deferred rebuild) funnels through here, so the takeover watcher
	// always tracks whichever session lease the tab currently holds.
	if t.TakeoverWatchStart != nil {
		t.TakeoverWatchStart(key)
	}
	stored := key
	t.SessionLeaseKey.Store(&stored)
	syncSessionLeaseTracker(t, key)
}

// sessionLeaseRuntimeKey reports the runtime key of the currently held lease,
// or "" when no lease is held. The mirror is lock-free so callers holding
// App.Mu never wait on a concurrent lease acquisition (whose test hook and
// platform file operations run under SessionLeaseMu).
func (t *WorkspaceTab) SessionLeaseRuntimeKey() string {
	if t == nil {
		return ""
	}
	key := t.SessionLeaseKey.Load()
	if key == nil {
		return ""
	}
	return *key
}

func DetachedRuntimeTabID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "detached_" + hex.EncodeToString(sum[:8])
}

func (t *WorkspaceTab) RecordReadFile(rec ReadFileRecord) {
	t.TelemMu.Lock()
	t.ReadTelemetry = append(t.ReadTelemetry, rec)
	t.TelemMu.Unlock()
}

// contextTelemetryFromUsage returns the latest-attempt Context shape for
// rebind-surviving Last* telemetry fields. Prefer Context* when set (multi-
// attempt sampling recovery); otherwise fall back to billable totals / the
// per-event cache delta already computed for this Usage event.
//
// When a Context shape is present, ContextCacheHit/Miss are kept even if both
// are zero — many providers omit cache splits, and falling back to the
// event's aggregated cache would re-inflate multi-attempt totals.
func contextTelemetryFromUsage(u *provider.Usage, eventCacheHit, eventCacheMiss int) (prompt, completion, reasoning, hit, miss int) {
	if u == nil {
		return 0, 0, 0, eventCacheHit, eventCacheMiss
	}
	if u.ContextPromptTokens > 0 || u.ContextCompletionTokens > 0 {
		return u.ContextPromptTokens, u.ContextCompletionTokens, u.ContextReasoningTokens,
			u.ContextCacheHitTokens, u.ContextCacheMissTokens
	}
	return u.PromptTokens, u.CompletionTokens, u.ReasoningTokens, eventCacheHit, eventCacheMiss
}

func (t *WorkspaceTab) RecordUsage(e event.Event) {
	if e.Usage == nil {
		return
	}
	u := e.Usage
	source := strings.TrimSpace(e.UsageSource)
	if source == "" {
		source = event.UsageSourceExecutor
	}
	t.TelemMu.Lock()
	t.UsageTelemetry.PromptTokens += u.PromptTokens
	t.UsageTelemetry.CompletionTokens += u.CompletionTokens
	t.UsageTelemetry.TotalTokens += u.TotalTokens
	t.UsageTelemetry.ReasoningTokens += u.ReasoningTokens
	cacheHitTokens, cacheMissTokens := t.UsageTelemetry.CacheTokenDelta(source, u, e.SessionHit, e.SessionMiss)
	t.UsageTelemetry.CacheHitTokens += cacheHitTokens
	t.UsageTelemetry.CacheMissTokens += cacheMissTokens
	t.UsageTelemetry.CacheWriteTokens += u.CacheWriteTokens
	t.UsageTelemetry.CacheWriteBilledTokens += u.CacheWriteBilledTokens
	t.UsageTelemetry.Estimated = t.UsageTelemetry.Estimated || u.Estimated
	requestCount := u.RequestCount
	if requestCount <= 0 {
		requestCount = 1
	}
	t.UsageTelemetry.RequestCount += requestCount
	if source == event.UsageSourceExecutor {
		// Persist the latest-attempt Context shape for rebind fallback — never
		// the multi-attempt billable aggregate (PromptTokens/CompletionTokens
		// after stream recovery). ContextSnapshot semantics are latest
		// prompt+completion; Context* fields carry that shape.
		prompt, completion, reasoning, hit, miss := contextTelemetryFromUsage(u, cacheHitTokens, cacheMissTokens)
		t.UsageTelemetry.LastUsedTokens = prompt + completion
		t.UsageTelemetry.LastPromptTokens = prompt
		t.UsageTelemetry.LastCompletionTokens = completion
		t.UsageTelemetry.LastReasoningTokens = reasoning
		t.UsageTelemetry.LastCacheHitTokens = hit
		t.UsageTelemetry.LastCacheMissTokens = miss
		t.UsageTelemetry.LastEstimated = u.Estimated
	}
	if t.UsageTelemetry.Sources == nil {
		t.UsageTelemetry.Sources = map[string]UsageSourceStats{}
	}
	src := t.UsageTelemetry.Sources[source]
	src.PromptTokens += u.PromptTokens
	src.CompletionTokens += u.CompletionTokens
	src.TotalTokens += u.TotalTokens
	src.ReasoningTokens += u.ReasoningTokens
	src.CacheHitTokens += cacheHitTokens
	src.CacheMissTokens += cacheMissTokens
	src.CacheWriteTokens += u.CacheWriteTokens
	src.CacheWriteBilledTokens += u.CacheWriteBilledTokens
	src.Estimated = src.Estimated || u.Estimated
	src.RequestCount += requestCount
	// Prefer the middleware CostQuote; fall back only when older emitters omit it.
	q := e.CostQuote
	if q == nil && e.Pricing != nil {
		q = event.EnsureCostQuote(e, nil)
	}
	if q != nil {
		if t.UsageTelemetry.CostLedger == nil {
			t.UsageTelemetry.CostLedger = billing.NewLedger()
		}
		tokens := billing.UsageTokens{
			PromptTokens:           u.PromptTokens,
			CompletionTokens:       u.CompletionTokens,
			CacheHitTokens:         cacheHitTokens,
			CacheMissTokens:        cacheMissTokens,
			CacheWriteTokens:       u.CacheWriteTokens,
			CacheWriteBilledTokens: u.CacheWriteBilledTokens,
			Estimated:              u.Estimated,
		}
		t.UsageTelemetry.CostLedger.Add(*q, tokens, time.Now().UTC())
		persistedDisplay := billing.NormalizeCurrency(t.UsageTelemetry.SessionCurrency)
		if persistedDisplay == "" && q.Selected != nil {
			persistedDisplay = billing.NormalizeCurrency(q.Selected.Currency)
		}
		if persistedDisplay == "" {
			persistedDisplay = billing.NormalizeCurrency(q.Original.Currency)
		}
		display := billing.NormalizeCurrency(t.RuntimeCostDisplayCurrency)
		if display == "" {
			display = persistedDisplay
		}
		total := t.UsageTelemetry.CostLedger.Total(display)
		if t.RuntimeCostDisplayCurrency != "" {
			t.RuntimeCostQuote = &total
		} else {
			t.UsageTelemetry.SessionCostQuote = &total
			t.UsageTelemetry.SessionCostComplete = total.Complete
		}
		if total.Selected != nil {
			if t.RuntimeCostDisplayCurrency == "" {
				t.UsageTelemetry.SessionCost = total.Selected.Float64()
				t.UsageTelemetry.SessionCurrency = total.LegacyCurrencyCode()
				t.UsageTelemetry.SessionCostUsd = t.UsageTelemetry.SessionCost
			}
		} else {
			// tl1379: zero-priced (partial_priced) totals arrive here with
			// Selected set, so this branch now only fires for true anomalies
			// (unrecoverable records). Keep the last-known amounts — wiping
			// them would erase accrued history — and mark the quote incomplete
			// so surfaces render「不可估算」instead of a stale number.
			if t.RuntimeCostDisplayCurrency == "" {
				t.UsageTelemetry.SessionCostComplete = false
			}
		}
		t.UsageTelemetry.Sources[source] = src
		// tl1922 (Cost-B): derive per-source cost stats from CostLedger via
		// EntriesBySource() instead of raw float64 addition + currency symbol.
		RebindSourcesFromLedger(&t.UsageTelemetry, persistedDisplay)
	} else {
		t.UsageTelemetry.Sources[source] = src
	}
	t.TelemMu.Unlock()
}

func ensureDisplayAssistant(buffer *DisplayTurnBuffer) *bufferedHistoryMessage {
	if n := len(buffer.Messages); n > 0 && buffer.Messages[n-1].Message.Role == "assistant" {
		return buffer.Messages[n-1]
	}
	message := &bufferedHistoryMessage{Message: HistoryMessage{Role: "assistant"}}
	buffer.Messages = append(buffer.Messages, message)
	return message
}

func ensureDisplayAssistantForTool(buffer *DisplayTurnBuffer) *bufferedHistoryMessage {
	if n := len(buffer.Messages); n > 0 && buffer.Messages[n-1].Message.Role == "assistant" && !buffer.Messages[n-1].content.hasNonWhitespace() {
		return buffer.Messages[n-1]
	}
	message := &bufferedHistoryMessage{Message: HistoryMessage{Role: "assistant"}}
	buffer.Messages = append(buffer.Messages, message)
	return message
}

func updateBufferedHistoryToolCallSummary(messages []*bufferedHistoryMessage, callID, output string) {
	if callID == "" {
		return
	}
	for _, v := range slices.Backward(messages) {
		for j := range v.Message.ToolCalls {
			call := &v.Message.ToolCalls[j]
			if call.ID != callID {
				continue
			}
			if call.Summary == "" {
				call.Summary = HistoryToolSummary(call.Name, call.Arguments, output)
			}
			return
		}
	}
}

func plannerToolResultDisplay(content string, failed bool) (display, errPreview string) {
	if strings.TrimSpace(content) == "" {
		return "", ""
	}
	if failed || HistoryToolResultFailed(content) {
		display = ClipHistoryToolPreview(strings.TrimSpace(content))
		return display, display
	}
	return "", ""
}

func enqueuePendingDisplayWrite(state *TabDisplayState, write *PendingDisplayWrite) {
	if state == nil || write == nil || write.Persist == nil {
		return
	}
	state.Mu.Lock()
	state.PendingWrites = append(state.PendingWrites, write)
	if state.PersistRunning {
		state.Mu.Unlock()
		return
	}
	state.PersistRunning = true
	state.Mu.Unlock()
	go retryPendingDisplayWrites(state)
}

func PersistOrEnqueueDisplayWrite(state *TabDisplayState, write *PendingDisplayWrite) bool {
	if state == nil || write == nil || write.Persist == nil {
		return true
	}
	state.Mu.Lock()
	hasPending := len(state.PendingWrites) > 0
	state.Mu.Unlock()
	if hasPending {
		enqueuePendingDisplayWrite(state, write)
		return false
	}
	if err := write.Persist(write.Dir, write.SessionPath, write.UserContent, write.Messages); err != nil {
		slog.Warn("desktop: persist display-only turn history; queued for retry", "err", err)
		if write.OnRetry != nil {
			write.OnRetry()
		}
		enqueuePendingDisplayWrite(state, write)
		return false
	}
	if write.OnPersisted != nil {
		write.OnPersisted()
	}
	return true
}

func retryPendingDisplayWrites(state *TabDisplayState) {
	failures := 0
	for {
		state.Mu.Lock()
		if len(state.PendingWrites) == 0 {
			state.PersistRunning = false
			state.Mu.Unlock()
			return
		}
		write := state.PendingWrites[0]
		state.Mu.Unlock()

		if failures > 0 {
			time.Sleep(time.Duration(failures*failures) * 50 * time.Millisecond)
		}
		if err := write.Persist(write.Dir, write.SessionPath, write.UserContent, write.Messages); err != nil {
			if write.OnRetry != nil {
				write.OnRetry()
			}
			failures++
			if failures < displayPersistRetryLimit {
				continue
			}
			state.Mu.Lock()
			state.PersistRunning = false
			state.Mu.Unlock()
			slog.Warn("desktop: display-only turn history remains pending after retries", "err", err)
			return
		}

		state.Mu.Lock()
		if len(state.PendingWrites) > 0 && state.PendingWrites[0] == write {
			state.PendingWrites[0] = nil
			state.PendingWrites = state.PendingWrites[1:]
		}
		state.Mu.Unlock()
		if write.OnPersisted != nil {
			write.OnPersisted()
		}
		failures = 0
	}
}

// TabEventSink wraps a parent event.Sink and prepends a tabId to every wire
// event so the frontend can route it to the correct tab's reducer.
//
// tabID and app are rebound while the controller keeps emitting when a running
// session is detached to the background or reattached to another tab, so they
// live under mu like ctx does (a bare field write would data-race Emit). Read
// them via binding(), write via setBinding().
type TabEventSink struct {
	TabID             string
	Host              Host
	Mu                sync.RWMutex
	Ctx               context.Context
	RuntimeEpoch      string
	SessionGeneration uint64 // source session binding generation
	RuntimeEvents     AsyncRuntimeEmitter
	BotSink           event.Sink // optional: when set, events are also forwarded here
	BotSinkGen        uint64
	Turn              turnSubmissionState // stays reserved through the end of TurnDone fan-out
	// #9601: runtime events emitted while ctx is still nil (a tab sink is
	// created before setContext installs the wails Context) were previously
	// dropped by emitRuntimeEvent, but the same Emit still set the
	// awaiting_delivery badge via setTabActivityStatus — leaving a "badge yes,
	// frame no" state. Buffer these envelopes here and flush on setContext so
	// the frontend never misses a turn_done it already accounted for.
	PendingRuntimeEvents []RuntimeEventEnvelope
	// TakeoverMirror, when set, forwards every event to the serve that used to
	// own this session so the remote tab keeps rendering after a local
	// takeover. Atomic so Emit reads it without the sink lock.
	TakeoverMirror atomic.Pointer[EventMirrorHolder]
	// tl2010e：event.Sink 接口实现要求 Emit 留在类型上；touch 域函数的兄弟步骤
	// 经 main 构造点注入的钩子执行（nil 安全=跳过，与 TakeoverWatchStart 同款）。
	HookRecordTurnStarted    func() int64
	HookRecordUsageTelemetry func(e event.Event)
	HookRecordTurnDone       func()
	HookFlushDisplay         func(turnID string, cancelled bool)
	HookRecordReadTelemetry  func(e event.Event)
}

// Host is the composition-root callback surface (tl2010c 拍板②): main
// implements it with *App; lock acquisition stays main-side (D14).
type Host interface {
	TabByEventSinkID(sinkID string) *WorkspaceTab
	ReconcileWorkspaceForTab(tabID string)
	ClearForegroundSubagents(tabID string)
	NoteSubagentActivity(tabID, subagentRef string)
	ObserveAutopilotResumeTurnStarted(tabID string)
	ObserveAutopilotResumeTurnDone(tabID string, e event.Event)
	NoteGoTurnTrace(tabID string, e event.Event)
	ObserveMetrics(tabID string, e event.Event)
	NoteBackgroundAskToast(tabID string, e event.Event, emit func(context.Context, string, ...any))
	ScheduleTabSnapshot(tabID string)
	SetTabActivityStatus(tabID, status string) bool
	EmitProjectTreeRuntimeChangedWithLegacy()
	NoteSubagentLifecycle(tabID string, info event.SubagentLifecycleInfo)
	BotBridge() BotBridgeView
}

// BotBridgeView is the sink-facing slice of the bot god-view bridge.
type BotBridgeView interface {
	Observe(tabID string, e event.Event)
}

// SetTakeoverMirror installs (or clears) the session-takeover frame mirror.
// tl2010e：镜像子系统整体回归 main（域执行体），tabcore 只留事件转发接口。
func (s *TabEventSink) SetTakeoverMirror(m EventMirror) {
	if s == nil {
		return
	}
	if m == nil {
		s.TakeoverMirror.Store(nil)
		return
	}
	s.TakeoverMirror.Store(&EventMirrorHolder{Mirror: m})
}

type closeableEventSink interface {
	Close()
}

// binding snapshots the sink's current tab routing under the sink lock.
// Binding is the exported accessor for main-side rebind orchestration.
func (s *TabEventSink) Binding() (string, Host) { return s.binding() }

func (s *TabEventSink) binding() (string, Host) {
	if s == nil {
		return "", nil
	}
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.TabID, s.Host
}

func (s *TabEventSink) RuntimeEpochSnapshot() string {
	if s == nil {
		return ""
	}
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.RuntimeEpoch
}

// SetBotSink atomically sets or clears the bot event forwarder on this sink.
// It is safe to call concurrently with Emit.
func (s *TabEventSink) SetBotSink(sink event.Sink) uint64 {
	s.Mu.Lock()
	old := s.BotSink
	s.BotSink = sink
	s.BotSinkGen++
	generation := s.BotSinkGen
	s.Mu.Unlock()
	if old != nil && old != sink {
		if closer, ok := old.(closeableEventSink); ok {
			closer.Close()
		}
	}
	return generation
}

func (s *TabEventSink) BotSinkSnapshot() (event.Sink, uint64) {
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.BotSink, s.BotSinkGen
}

// clearBotSink clears only the forwarder generation observed by the finishing
// turn. A delayed TurnDone must not detach a replacement installed meanwhile.
func (s *TabEventSink) ClearBotSink(generation uint64) {
	s.Mu.Lock()
	if s.BotSinkGen != generation {
		s.Mu.Unlock()
		return
	}
	old := s.BotSink
	s.BotSink = nil
	s.BotSinkGen++
	s.Mu.Unlock()
	if closer, ok := old.(closeableEventSink); ok {
		closer.Close()
	}
}

// tryBeginTurn reserves the tab until its TurnDone has finished fan-out. The
// controller clears RuntimeStatus().Running before it emits TurnDone, so the
// controller status alone leaves a window where a new turn can inherit the old
// turn's forwarder or have its replacement cleared by the old completion.
func (s *TabEventSink) TryBeginTurn(submissionID ...string) bool {
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if s.Turn.inFlight {
		return false
	}
	s.Turn = turnSubmissionState{inFlight: true, submissionID: FirstSubmissionID(submissionID)}
	return true
}

func (s *TabEventSink) CancelTurnStart() {
	s.Mu.Lock()
	s.Turn = turnSubmissionState{}
	s.Mu.Unlock()
}

// clearInFlightIfHeld releases a held turn reservation and reports whether it
// did, returning the reserved submissionID for observability (任务922, 886
// 机制①). Distinct from cancelTurnStart, which clears unconditionally: the
// residue self-heal must log only when it actually found and removed a
// stranded reservation.
func (s *TabEventSink) clearInFlightIfHeld() (bool, string) {
	if s == nil {
		return false, ""
	}
	s.Mu.Lock()
	defer s.Mu.Unlock()
	if !s.Turn.inFlight {
		return false, ""
	}
	submissionID := s.Turn.submissionID
	s.Turn = turnSubmissionState{}
	return true, submissionID
}

// ClearStaleTurnReservation (任务922, 886 机制① 接续协议) releases a
// re-attached sink's turn reservation when the owning controller is provably
// idle. The reservation contract is TurnStarted sets inFlight and that turn's
// TurnDone clears it (Emit above), but a rebind/epoch window can lose that
// TurnDone for the sink — RuntimeStatus().Running merges running||finishing
// and finishGuardedTurn only drops finishing AFTER the TurnDone fan-out
// completes, so Running==false with inFlight still held is unambiguous
// residue: every later Submit/dispatch on this tab would fail tryBeginTurn →
// ErrTurnRunning, dispatchInboxOnce stays silently idle BY DESIGN, and the
// durable queue head is never claimed (886 新6 现场：12:22 后 4 次 drain 全部
// 空转，消息未丢但无人能消费). A genuinely running turn keeps its
// reservation — its own TurnDone will clear it.
func ClearStaleTurnReservation(ctrl control.SessionAPI, sink *TabEventSink, tabID string) {
	if ctrl == nil || sink == nil {
		return
	}
	if ctrl.RuntimeStatus().Running {
		return
	}
	if cleared, submissionID := sink.clearInFlightIfHeld(); cleared {
		slog.Warn("desktop: cleared stale sink turn reservation after runtime attach — TurnDone never returned to this sink, queued follow-ups can be claimed again (922/886)",
			"tab", tabID, "submission", submissionID)
	}
}

func (s *TabEventSink) SetContext(ctx context.Context) {
	s.Mu.Lock()
	s.Ctx = ctx
	pending := s.PendingRuntimeEvents
	s.PendingRuntimeEvents = nil
	s.Mu.Unlock()
	// Flush any envelopes buffered while ctx was nil (#9601). Fill each with
	// the freshly-installed wails ctx; emit outside the sink lock so the async
	// emitter can enqueue without re-entering s.Mu.
	for i := range pending {
		pending[i].Ctx = ctx
	}
	for _, env := range pending {
		s.RuntimeEvents.Emit(env.Ctx, env.Name, env.Payload...)
	}
}

func (s *TabEventSink) Context() context.Context {
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.Ctx
}

func (s *TabEventSink) EmitRuntimeEvent(name string, payload ...any) {
	if s == nil {
		return
	}
	// tl1979: bridge-enqueue span（wire 桥入队边界，tl1970 盲区一侧）——独立
	// 打点行，非 turn 通道载荷零开销路过。
	ObserveBridgeEnqueueSpan(payload)
	ctx := s.Context()
	if ctx == nil {
		// #9601: buffer until setContext installs the ctx instead of silently
		// dropping — the same Emit already recorded the awaiting_delivery badge.
		// ctx is left nil here and filled in at flush time with the real wails
		// Context passed to setContext, so wailsruntime.EventsEmit always gets a
		// valid Context that can address the webview.
		env := RuntimeEventEnvelope{
			Name:    name,
			Payload: append([]any(nil), payload...),
			At:      time.Now(),
		}
		s.Mu.Lock()
		s.PendingRuntimeEvents = append(s.PendingRuntimeEvents, env)
		s.Mu.Unlock()
		return
	}
	s.RuntimeEvents.Emit(ctx, name, payload...)
}

type runtimeEventEmitFunc func(context.Context, string, ...any)

type RuntimeEventEnvelope struct {
	Ctx     context.Context
	Name    string
	Payload []any
	// at stamps the enqueue (or #9601 buffer) time so the drain loop can
	// report queue lag — 任务461-P16: the backend half of the ask-delivery
	// latency trail (emit log → queue → webview post).
	At time.Time
}

type AsyncRuntimeEmitter struct {
	Mu                     sync.Mutex
	EmitFn                 runtimeEventEmitFunc
	queue                  []RuntimeEventEnvelope
	head                   int
	Running                bool
	ConfigWarningsRevision atomic.Uint64
}

func (e *AsyncRuntimeEmitter) Emit(ctx context.Context, name string, payload ...any) {
	if ctx == nil {
		return
	}
	item := RuntimeEventEnvelope{
		Ctx:     ctx,
		Name:    name,
		Payload: append([]any(nil), payload...),
		At:      time.Now(),
	}
	e.Mu.Lock()
	e.queue = append(e.queue, item)
	if !e.Running {
		e.Running = true
		go e.run()
	}
	e.Mu.Unlock()
}

func (e *AsyncRuntimeEmitter) Clear() {
	e.Mu.Lock()
	clear(e.queue)
	e.queue = nil
	e.head = 0
	e.Mu.Unlock()
}

func (e *AsyncRuntimeEmitter) run() {
	lagWarned := false
	for {
		e.Mu.Lock()
		if e.head >= len(e.queue) {
			clear(e.queue)
			e.queue = nil
			e.head = 0
			e.Running = false
			e.Mu.Unlock()
			return
		}
		item := e.queue[e.head]
		var zero RuntimeEventEnvelope
		e.queue[e.head] = zero
		e.head++
		if e.head > 64 && e.head*2 >= len(e.queue) {
			e.queue = append([]RuntimeEventEnvelope(nil), e.queue[e.head:]...)
			e.head = 0
		}
		emit := e.EmitFn
		if emit == nil {
			emit = RuntimeEventsEmitFallback
		}
		queued := len(e.queue) - e.head
		e.Mu.Unlock()

		// 任务461-P16: an event that sat in the queue past the threshold means
		// the single webview event channel is the delivery bottleneck (all
		// tabs share it). Warn once per congestion episode, not per item.
		if age := time.Since(item.At); age >= RuntimeEventLagWarnThreshold {
			if !lagWarned {
				lagWarned = true
				RuntimeEventLagWarnFunc(item.Name, age, queued)
			}
		} else {
			lagWarned = false
		}

		emit(item.Ctx, item.Name, item.Payload...)
	}
}

func TopicActivityStatusFromEvent(e event.Event) (string, bool) {
	switch e.Kind {
	case event.TurnStarted, event.Reasoning, event.ToolDispatch, event.ToolProgress, event.ToolResultPreview, event.ToolResult, event.CompactionStarted, event.Retrying:
		return TopicStatusThinking, true
	case event.Connecting:
		// 任务1055-A1: an in-flight attempt counts as activity (the project
		// tree stays "thinking" through the dial silence); the zero-attempt
		// clear frame is not activity.
		if e.RetryAttempt > 0 {
			return TopicStatusThinking, true
		}
		return "", false
	// CompactionDone is an ending state: the pass finished (successfully or was
	// aborted). Reset the topic to idle instead of leaving it in "thinking",
	// which would otherwise stay until a later TurnDone (manual /compact turns
	// don't always fire one) — #9230.
	case event.CompactionDone:
		return "", true
	case event.Text, event.Message:
		return TopicStatusStreaming, true
	case event.ApprovalRequest, event.AskRequest:
		return TopicStatusWaitingConfirmation, true
	case event.PromptAnswered:
		// tl1384: the settlement event itself must drive the badge. The user
		// answered, so the turn resumed — advance to thinking (the face the
		// tab bar already shows) instead of leaving "待确认" hanging until a
		// follow-up Reasoning/TurnDone that an interrupt may never deliver.
		return TopicStatusThinking, true
	case event.PromptClosed:
		// tl1384: a prompt dropped backend-side without an answer (cancel,
		// timeout, controller teardown) kills its badge with it — the
		// event-driven form of the task-730 rule: waiting_confirmation must
		// never outlive the prompt it is anchored to.
		return "", true
	case event.TurnDone:
		if status, ok := TopicStatusFromTurnDone(e.Outcome); ok {
			return status, true
		}
		if e.Err != nil {
			return TopicStatusError, true
		}
		return "", true
	case event.Notice:
		if IsBackgroundJobLifecycleNotice(e) {
			return "", true
		}
		return "", false
	default:
		return "", false
	}
}

func IsBackgroundJobLifecycleNotice(e event.Event) bool {
	if e.Kind != event.Notice {
		return false
	}
	text := strings.TrimSpace(e.Text)
	return strings.HasPrefix(text, "background ") &&
		(strings.Contains(text, " started: ") ||
			strings.Contains(text, " finished: ") ||
			strings.Contains(text, " failed: ") ||
			strings.Contains(text, " killed: "))
}

func ObserveProjectionRetryForController(ctrl control.SessionAPI) {
	if ctrl == nil {
		return
	}
	if observer, ok := ctrl.(interface{ ObserveTurnProjectionRetry() }); ok {
		observer.ObserveTurnProjectionRetry()
	}
}

func AcknowledgeProjectionForController(ctrl control.SessionAPI, turnID string) {
	if ctrl == nil || strings.TrimSpace(turnID) == "" {
		return
	}
	if ack, ok := ctrl.(interface{ AcknowledgeTurnProjection(string) error }); ok {
		if err := ack.AcknowledgeTurnProjection(turnID); err != nil {
			slog.Warn("desktop: acknowledge turn display projection", "err", err)
		}
	}
}

func LastHistoryMessageIsUser(history []provider.Message) bool {
	return len(history) > 0 && agent.IsUserAuthoredTurnMessage(history[len(history)-1])
}

func HasPendingInterruptedRecovery(history []provider.Message) bool {
	for _, v := range slices.Backward(history) {
		m := v
		if m.LocalOnly && m.InterruptedTurn != nil {
			return m.InterruptedTurn.Pending
		}
		if agent.IsUserAuthoredTurnMessage(m) {
			return false
		}
	}
	return false
}

func (s *TabEventSink) EventTabAndController() (*WorkspaceTab, control.SessionAPI) {
	tabID, app := s.binding()
	if app == nil {
		return nil, nil
	}
	tab := app.TabByEventSinkID(tabID)
	if tab == nil {
		return nil, nil
	}
	return tab, tab.Ctrl
}

func LastUserMessageContent(msgs []provider.Message) string {
	for _, v := range slices.Backward(msgs) {
		if agent.IsUserAuthoredTurnMessage(v) {
			return agent.UserMessageText(v)
		}
	}
	return ""
}

func (s *TabEventSink) TelemetryTab() (*WorkspaceTab, string) {
	tabID, app := s.binding()
	if app == nil {
		return nil, ""
	}
	tab := app.TabByEventSinkID(tabID)
	var ctrl control.SessionAPI
	if tab != nil {
		ctrl = tab.Ctrl
	}
	if tab == nil {
		return nil, ""
	}
	if ctrl == nil {
		return tab, ""
	}
	sp := ctrl.SessionPath()
	if sp == "" {
		return tab, ""
	}
	return tab, sp
}

func ToWireTab(e event.Event, tabID string, runtimeEpoch ...string) WireEventTab {
	w := eventwire.ToWire(e)
	epoch := ""
	if len(runtimeEpoch) > 0 {
		epoch = runtimeEpoch[0]
	}
	return WireEventTab{
		Event:             w,
		TabID:             tabID,
		RuntimeEpoch:      epoch,
		EmittedAt:         time.Now().UnixMilli(),
		SessionHitTokens:  e.SessionHit,
		SessionMissTokens: e.SessionMiss,
		SessionCost:       0, // filled by frontend accumulator per tab
		SessionCurrency:   "",
		SessionCostUsd:    0, // deprecated compatibility alias
	}
}

// WireEventTab extends the shared event wire with tab routing info. The frontend reducer
// uses tabId to dispatch to the correct per-tab state.
type WireEventTab struct {
	eventwire.Event
	TabID             string `json:"tabId"`
	RuntimeEpoch      string `json:"runtimeEpoch,omitempty"`
	SessionGeneration uint64 `json:"sessionGeneration,omitempty"`
	TurnStartedAt     int64  `json:"turnStartedAt,omitempty"`
	// EmittedAt is the backend wall clock (unix ms) stamped at wire
	// serialization — 任务461-P16: the anchor the frontend subtracts from its
	// own receive time to quantify the backend→webview delivery lag behind
	// every event kind (ask 不弹窗 / ask 弹窗延迟 / 用户消息不渲染 share this
	// one channel). Additive omitempty field: older frontends ignore it; a
	// replayed prompt carries its own (re)emit time.
	EmittedAt int64 `json:"emittedAt,omitempty"`
	// Session-cumulative tokens per tab.
	SessionHitTokens  int `json:"sessionHitTokens,omitempty"`
	SessionMissTokens int `json:"sessionMissTokens,omitempty"`
	// SessionCost is filled by the frontend's per-tab accumulator.
	SessionCost     float64 `json:"sessionCost,omitempty"`
	SessionCurrency string  `json:"sessionCurrency,omitempty"`
	// SessionCostUsd is a deprecated compatibility alias. It mirrors
	// SessionCost and does not imply USD.
	SessionCostUsd float64 `json:"sessionCostUsd,omitempty"`
}

func CreateEmptySessionFile(dir, model string) (string, error) {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return "", fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", fmt.Errorf("session dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for range 3 {
		path := agent.NewSessionPath(dir, model)
		// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
		if strings.Contains(path, "..") {
			return "", fmt.Errorf("invalid path %q: traversal not allowed", path)
		}
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			if closeErr := f.Close(); closeErr != nil {
				return "", closeErr
			}
			// Ensure branch meta exists for topic ownership; Auto Guard no longer
			// stores a per-session toggle (it is built into Auto).
			_, _ = agent.EnsureBranchMeta(path)
			return path, nil
		}
		if os.IsExist(err) {
			continue
		}
		return "", err
	}
	return "", fmt.Errorf("create empty session file: exhausted filename retries")
}

// PinSessionToolApprovalMode stamps the approval mode into an existing
// session's branch meta (tl1298). Heartbeat uses it at set time so a
// fresh-conversation session keeps the task's tier across reopen, detach
// re-promote, and app restart, instead of re-deriving ask from an empty
// meta field. Ask resolves to the absent key — a no-op on sessions that
// never carried one — so this never widens what is stored.
func PinSessionToolApprovalMode(sessionPath, toolApprovalMode string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	mode := PersistedToolApprovalMode(toolApprovalMode)
	if mode == "" {
		return nil
	}
	unlock, err := agent.LockSessionMetaPath(sessionPath)
	if err != nil {
		return err
	}
	defer unlock()
	m, err := agent.EnsureBranchMetaLocked(sessionPath)
	if err != nil {
		return err
	}
	if m.ToolApprovalMode == mode {
		return nil
	}
	m.ToolApprovalMode = mode
	return agent.SaveBranchMetaPreserveUpdatedLocked(sessionPath, m)
}

// OrderTabsActiveFirst returns toBuild with the active tab moved to the
// front, preserving the relative order of everything else (stable). The
// active tab is what the user sees first, so its boot — and therefore its
// sendable state — should not queue behind background restores.
func OrderTabsActiveFirst(tabs []*WorkspaceTab, activeTabID string) []*WorkspaceTab {
	ordered := make([]*WorkspaceTab, 0, len(tabs))
	rest := make([]*WorkspaceTab, 0, len(tabs))
	for _, tab := range tabs {
		if tab != nil && tab.ID == activeTabID {
			ordered = append(ordered, tab)
		} else {
			rest = append(rest, tab)
		}
	}
	return append(ordered, rest...)
}

// StartupBuildSet returns the subset of restored tabs (already active-first
// ordered) whose controller builds at startup — 任务 619 ②. The first entry
// (the previously-active tab the user is looking at) always builds; an
// autopilot tab builds too because its unattended run resumes across the
// restart (task 49/465 restore gates re-check yolo inside the build). Every
// other tab stays a published skeleton: listed with its sidecar title, no
// controller, transcript still readable cold; SetActiveTab builds it on
// click.
func StartupBuildSet(restored []*WorkspaceTab) []*WorkspaceTab {
	selected := make([]*WorkspaceTab, 0, 1)
	foregroundDone := false
	for _, tab := range restored {
		if tab == nil {
			continue
		}
		if !foregroundDone || tab.Autopilot {
			selected = append(selected, tab)
			foregroundDone = true
		}
	}
	return selected
}

// LazyTabNeedsBuildLocked reports whether a restored skeleton tab (published
// without a controller — 任务 619 ②) still needs its build kicked. Guards:
// a build already in flight (buildCancel covers the queued and running
// generation) is left alone; a tab with a recorded StartupErr keeps its
// explicit retry surface instead of silently rebuilding. The caller holds
// a.Mu.
func LazyTabNeedsBuildLocked(tab *WorkspaceTab) bool {
	return tab != nil && tab.Ctrl == nil &&
		tab.BuildCancel == nil && strings.TrimSpace(tab.StartupErr) == ""
}

// BuildSlot is the throttled-build semaphore handle. A nil slot (non-startup
// paths) builds unthrottled, exactly as before task 405.
type BuildSlot struct{ Sem chan struct{} }

func (s BuildSlot) Acquire() {
	if s.Sem != nil {
		s.Sem <- struct{}{}
	}
}

func (s BuildSlot) Release() {
	if s.Sem != nil {
		<-s.Sem
	}
}

type LoadedTabSession struct {
	Path    string
	Session *agent.Session
}

type SessionBinding struct {
	Path          string
	Scope         string
	WorkspaceRoot string
	TopicID       string
	TopicTitle    string
	HasMeta       bool
	Meta          agent.BranchMeta
}

func SessionBindingWorkspaceNotice(oldScope, oldWorkspaceRoot, scope, workspaceRoot string) string {
	return "Session belongs to " + DescribeSessionBindingWorkspace(scope, workspaceRoot) +
		"; switched tab from " + DescribeSessionBindingWorkspace(oldScope, oldWorkspaceRoot) +
		" to match the saved session."
}

func DescribeSessionBindingWorkspace(scope, workspaceRoot string) string {
	if strings.TrimSpace(scope) == "project" && strings.TrimSpace(workspaceRoot) != "" {
		// %q escapes Windows separators, which turns a user-facing path into
		// C:\\Users\\... in the notice. Preserve native separators while escaping
		// only the delimiters that can appear in a Unix path.
		root := strings.ReplaceAll(strings.TrimSpace(workspaceRoot), `"`, `\"`)
		return `project workspace "` + root + `"`
	}
	return "global workspace"
}

func TabSnapshotRetryDelay(failures int) time.Duration {
	switch {
	case failures <= 1:
		return 100 * time.Millisecond
	case failures == 2:
		return 250 * time.Millisecond
	default:
		return 500 * time.Millisecond
	}
}

type AutoTopicTitleProposal struct {
	Title     string
	Stage     int
	UserTurns int
	BasisHash string
}

func TopicTitleUserTurnsFromSession(path string) []string {
	// Event-log aware: decoding the .jsonl checkpoint directly would stop
	// seeing user turns after the first save, silently disabling the ≥3-turn
	// title upgrade.
	tr := silenttrace.BeginSilentLoader("topic_title_from_session", path)
	msgs, err := agent.LoadSessionUserMessages(path)
	if err != nil {
		tr.Finish(err, -1)
		return nil
	}
	tr.Finish(nil, len(msgs))
	var users []string
	for _, msg := range msgs {
		// Host-injected synthetic turns (readiness nudges, recovery retries) and
		// mid-turn steers are persisted as role "user" but are not user-authored:
		// counting them inflated userTurns past the stage-3 threshold and let
		// "Host final-answer readiness check failed…" become a topic title.
		if !agent.IsUserAuthoredTurnMessage(msg.Message) {
			continue
		}
		// UserPreviewText is the canonical user-authored view: it unwraps
		// memory-compiler execution contracts and strips transient blocks
		// (and runs HandoffTask), so internal wrappers can never become a
		// title basis (#5666).
		content := control.StripComposePrefixes(agent.UserPreviewText(agent.UserMessageText(msg.Message)))
		content = agent.StripNumberedReferenceEntryLines(control.StripReferencedContextPrefix(content))
		if strings.TrimSpace(content) != "" {
			users = append(users, content)
		}
	}
	return users
}

func LowSignalTopicTitle(title string) bool {
	normalized := strings.ToLower(strings.TrimSpace(title))
	normalized = strings.Trim(normalized, " \t\r\n，。！？；：、,.!?;:\"'`“”‘’()（）[]【】")
	switch normalized {
	case "", "好", "好的", "好啊", "可以", "嗯", "对", "是的", "继续", "继续吧", "采纳建议", "采用建议", "收到", "明白", "ok", "okay", "yes", "yep", "go on", "continue", "thanks", "thank you":
		return true
	default:
		return false
	}
}

func DesktopConfigDir() string {
	return config.ReasonixHomeDir()
}

func ExistingDirectory(path string) bool {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func WriteLegacyProjectSidebarRecoveryMarker(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("ok\n"), 0o644)
}

// ScopeForTopicRoot 由项目根推导注册 scope（空根 = global）。tl1208 收点
// 调用侧共用，避免各处重复推导。
func ScopeForTopicRoot(workspaceRoot string) string {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "global"
	}
	return "project"
}

func SameProjectOrder(a, b []DesktopProject) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Root != b[i].Root {
			return false
		}
	}
	return true
}

func UniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func PrependUniqueString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return UniqueStrings(values)
	}
	return UniqueStrings(append([]string{value}, values...))
}

func RemoveString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return UniqueStrings(values)
	}
	out := make([]string, 0, len(values))
	for _, item := range UniqueStrings(values) {
		if item != value {
			out = append(out, item)
		}
	}
	return out
}

func ContainsDesktopString(values []string, value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	return slices.Contains(UniqueStrings(values), value)
}

func PinnedTopicIDs(topicIDs []string, pinned []string) []string {
	if len(topicIDs) == 0 || len(pinned) == 0 {
		return topicIDs
	}
	available := make(map[string]bool, len(topicIDs))
	for _, tid := range topicIDs {
		available[tid] = true
	}
	out := make([]string, 0, len(topicIDs))
	seen := make(map[string]bool, len(topicIDs))
	for _, tid := range UniqueStrings(pinned) {
		if available[tid] && !seen[tid] {
			out = append(out, tid)
			seen[tid] = true
		}
	}
	for _, tid := range topicIDs {
		if !seen[tid] {
			out = append(out, tid)
		}
	}
	return out
}

// OrderedTopicIDs orders the registered sidebar list: trim, drop empties,
// dedupe, preserving registration order.
//
// tl1331 (G10 喂入侧收口): the title map is no longer consulted to EXPAND the
// set. The feed set must equal the registered set — a topic that only has a
// title-table entry is either a leak (global root carrying a project-owned
// topic) or a not-yet-registered race, and surfacing either in the sidebar
// made the title table a shadow SSOT (tl1302 深查报告 W10). Title lookups for
// registered ids happen at the call sites via the same map. The registered
// surfaces are the scope's Topics ∪ PinnedTopics (tl1283 归属面同款:
// PinnedTopics is a registration list of its own — 仅置顶 topic 照常喂入,
// call sites concat the two lists before ordering).
//
// Guard: TestOrderedTopicIDsCallSitesGuardTL1331 pins the full call-site set;
// a new reader must be reviewed against this contract before the allowlist
// grows.
func OrderedTopicIDs(explicit []string) []string {
	seen := make(map[string]bool, len(explicit))
	out := make([]string, 0, len(explicit))
	for _, tid := range explicit {
		tid = strings.TrimSpace(tid)
		if tid == "" || seen[tid] {
			continue
		}
		seen[tid] = true
		out = append(out, tid)
	}
	return out
}

func NormalizeProjectColor(color string) string {
	switch strings.TrimSpace(strings.ToLower(color)) {
	case "red", "orange", "amber", "green", "teal", "blue", "purple", "pink":
		return strings.TrimSpace(strings.ToLower(color))
	default:
		return ""
	}
}

type TopicAutoTitleMeta struct {
	Stage     int    `json:"stage,omitempty"`
	UserTurns int    `json:"userTurns,omitempty"`
	BasisHash string `json:"basisHash,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

func TopicIDCreatedAt(topicID string) int64 {
	topicID = strings.TrimSpace(topicID)
	for _, prefix := range []string{"topic_", "legacy_"} {
		if !strings.HasPrefix(topicID, prefix) {
			continue
		}
		stamp := strings.TrimPrefix(topicID, prefix)
		if len(stamp) < len("20060102-150405") {
			continue
		}
		stamp = stamp[:len("20060102-150405")]
		t, err := time.ParseInLocation("20060102-150405", stamp, time.UTC)
		if err != nil {
			continue
		}
		return t.UnixMilli()
	}
	return 0
}

func TopicCreatedAtForTree(createdAts map[string]int64, topicID string) int64 {
	if createdAt := createdAts[topicID]; createdAt > 0 {
		return createdAt
	}
	return TopicIDCreatedAt(topicID)
}

func TopicTitleRoot(scope, workspaceRoot string) string {
	if scope == "global" {
		return ""
	}
	return workspaceRoot
}

type SessionRecoveryEvent struct {
	ConversationID    string `json:"conversationId,omitempty"`
	ActiveVersionID   string `json:"activeVersionId,omitempty"`
	RecoveryVersionID string `json:"recoveryVersionId,omitempty"`
	OriginalPath      string `json:"originalPath,omitempty"`
	RecoveryPath      string `json:"recoveryPath"`
	Scope             string `json:"scope,omitempty"`
	WorkspaceRoot     string `json:"workspaceRoot,omitempty"`
	TopicID           string `json:"topicId,omitempty"`
	TopicTitle        string `json:"topicTitle,omitempty"`
	RecoveryReason    string `json:"recoveryReason,omitempty"`
	RecoveryDigest    string `json:"recoveryDigest,omitempty"`
	RecoveryParentID  string `json:"recoveryParentId,omitempty"`
	Existing          bool   `json:"existing,omitempty"`
	BaseRevision      int64  `json:"baseRevision,omitempty"`
	DiskRevision      int64  `json:"diskRevision,omitempty"`
	CanContinue       bool   `json:"canContinue"`
	RequiresChoice    bool   `json:"requiresChoice"`
}

type SessionRecoveryFailedEvent struct {
	Reason          string `json:"reason,omitempty"`
	ConversationID  string `json:"conversationId,omitempty"`
	TopicID         string `json:"topicId,omitempty"`
	RecoveryPath    string `json:"recoveryPath,omitempty"`
	WorkspaceRoot   string `json:"workspaceRoot,omitempty"`
	CanContinue     bool   `json:"canContinue"`
	RecoveryPending bool   `json:"recoveryPending"`
}

func SaveTelemetry(path string, snapshot TabTelemetrySnapshot) error {
	if snapshot.Version == 0 {
		snapshot.Version = 3
	}
	if snapshot.ReadFiles == nil {
		snapshot.ReadFiles = []ReadFileRecord{}
	}
	b, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, b, 0o644)
}

// ProjectNode is one node in the sidebar project tree (a project folder or a
// topic leaf).
type ProjectNode struct {
	Key         string `json:"key"`  // stable key for React
	Kind        string `json:"kind"` // "project" | "topic" | "session" | "global_folder" | "global_topic" | "global_session"
	Label       string `json:"label"`
	Root        string `json:"root,omitempty"` // project workspace root
	TopicID     string `json:"topicId,omitempty"`
	SessionPath string `json:"sessionPath,omitempty"`
	// Task 274 ①: the session's current model on the sidebar row — same probe
	// as the directory list (fillNodeModel), absent when the runtime is
	// invisible (no guessing). tl1547 (A2): the sibling Provider field is gone —
	// its only consumer (the retired inline model tag, then the
	// `provider || modelRef` full-ref fallback) died with tl1387's hover-only
	// model surface, and a full-ref fallback next to short provider ids is
	// exactly the row-width jitter the caliber review flagged. Display names
	// resolve through the FE registry instead.
	ModelRef string `json:"modelRef,omitempty"`
	// tl1387: the session sidecar's creation-time model (BranchMeta.Model),
	// stamped only when the runtime probe above could not see a live value.
	// The row hover renders the live modelRef first and annotates this one
	// 「创建时」 (user ruling 20261104 14:0x) — never inline.
	MetaModel                    string `json:"metaModel,omitempty"`
	Preview                      string `json:"preview,omitempty"`
	ProjectColor                 string `json:"projectColor,omitempty"`
	Turns                        int    `json:"turns,omitempty"`
	TurnsState                   string `json:"turnsState,omitempty"`
	Health                       string `json:"health,omitempty"`
	CreatedAt                    int64  `json:"createdAt,omitempty"`
	LastActivityAt               int64  `json:"lastActivityAt,omitempty"`
	Open                         bool   `json:"open,omitempty"`
	Running                      bool   `json:"running,omitempty"`
	Status                       string `json:"status,omitempty"`
	Pinned                       bool   `json:"pinned,omitempty"`
	SortOrder                    int    `json:"sortOrder"` // manual topic order index (0-based); -1 when unknown
	Recovered                    bool   `json:"recovered,omitempty"`
	RecoveryReason               string `json:"recoveryReason,omitempty"`
	RecoveryDigest               string `json:"recoveryDigest,omitempty"`
	RecoveryParentID             string `json:"recoveryParentId,omitempty"`
	RecoveryState                string `json:"recoveryState,omitempty"`
	RecoveryBranchCount          int    `json:"recoveryBranchCount,omitempty"`
	RecoveryUnresolvedCount      int    `json:"recoveryUnresolvedCount,omitempty"`
	RecoveryCleanupEligibleCount int    `json:"recoveryCleanupEligibleCount,omitempty"`
	// RecoveryCopyCount is retained for Wails compatibility with older desktop
	// frontends. Ordinary project-tree payloads intentionally leave it at zero:
	// physical recovery copies are an internal persistence detail.
	RecoveryCopyCount int           `json:"recoveryCopyCount,omitempty"`
	IsolatedWorktree  bool          `json:"isolatedWorktree,omitempty"`
	Remote            *RemoteTabRef `json:"remote,omitempty"`
	RuntimeOnly       bool          `json:"runtimeOnly,omitempty"`
	Children          []ProjectNode `json:"children,omitempty"`
}

func CleanDesktopPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return filepath.Clean(path)
}

func SameDesktopPath(a, b string) bool {
	a = CleanDesktopPath(a)
	b = CleanDesktopPath(b)
	if a == "" || b == "" {
		return false
	}
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// ProjectRootKey is the map-key form of a project root: cleaned, absolute,
// and case-folded on Windows — the same key form agent.CanonicalSessionPath
// uses for session paths, so equivalent spellings never split lookups.
func ProjectRootKey(root string) string {
	root = CleanDesktopPath(root)
	if os.PathSeparator == '\\' {
		return strings.ToLower(root)
	}
	return root
}

func LegacySessionTopicID(path string) string {
	id := agent.BranchID(path)
	id = strings.TrimSpace(id)
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(id))
	var b strings.Builder
	b.WriteString("legacy_")
	for _, r := range id {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			b.WriteRune(r)
		case r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	prefix := strings.TrimRight(b.String(), "_")
	if prefix == "legacy" {
		prefix = "legacy_session"
	}
	return prefix + "_" + hex.EncodeToString(sum[:])[:12]
}

// TopicMeta describes a topic for the project tree.
type TopicMeta struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	CreatedAt int64  `json:"createdAt"`
}

// ListProjectTree builds the sidebar tree: project folders each containing
// their topics, plus a Global section.
// TopicSummary is used by ListProjectTree and mergeSessionInfos to track
// per-topic turn count and last activity.
type TopicSummary struct {
	Turns                int
	AdoptedRecoveryTurns int
	LastActivityAt       int64
	HasNormalSession     bool
	HasRecoveryOnly      bool
	HasAdoptedRecovery   bool
}

// RuntimeSessionStatus is one open or detached runtime session, as shown in
// the sidebar tree.
type RuntimeSessionStatus struct {
	Open    bool
	Running bool
}

// ContextPanelInfo is the right-side panel's data for one tab.
type ContextPanelInfo struct {
	UsedTokens       int  `json:"usedTokens"`
	WindowTokens     int  `json:"windowTokens"`
	PromptTokens     int  `json:"promptTokens"`
	CompletionTokens int  `json:"completionTokens"`
	TotalTokens      int  `json:"totalTokens"`
	ReasoningTokens  int  `json:"reasoningTokens"`
	CacheHitTokens   int  `json:"cacheHitTokens"`
	CacheMissTokens  int  `json:"cacheMissTokens"`
	Estimated        bool `json:"estimated,omitempty"`
	// Session-cumulative token counts (from telemetry, atomic snapshot).
	// Separate from the per-turn fields above so existing consumers (status bar
	// turn tokens, donut chart) are unaffected. SessionReasoningTokens (task
	// 443) is the cumulative reasoning subset of SessionCompletionTokens: the
	// per-turn ReasoningTokens only reflects the latest attempt, so a 700K-
	// Context conversation otherwise reads as a few hundred "推理" tokens.
	SessionCacheHitTokens   int                         `json:"sessionCacheHitTokens"`
	SessionCacheMissTokens  int                         `json:"sessionCacheMissTokens"`
	SessionCompletionTokens int                         `json:"sessionCompletionTokens"`
	SessionReasoningTokens  int                         `json:"sessionReasoningTokens,omitempty"`
	SessionEstimated        bool                        `json:"sessionEstimated,omitempty"`
	RequestCount            int                         `json:"requestCount"`
	ElapsedMs               int64                       `json:"elapsedMs"`
	SessionCost             float64                     `json:"sessionCost"`
	SessionCurrency         string                      `json:"sessionCurrency,omitempty"`
	SessionCostUsd          float64                     `json:"sessionCostUsd,omitempty"`
	SessionCostComplete     bool                        `json:"sessionCostComplete,omitempty"`
	SessionCostEstimated    bool                        `json:"sessionCostEstimated,omitempty"`
	SessionBillingMode      string                      `json:"sessionBillingMode,omitempty"`
	SessionCostQuote        *billing.CostQuote          `json:"sessionCostQuote,omitempty"`
	Sources                 map[string]UsageSourceStats `json:"sources,omitempty"`
	Mock                    bool                        `json:"mock,omitempty"`
	ReadFiles               []ReadFileRecord            `json:"readFiles"`
	ChangedFiles            []ChangedFileInfo           `json:"changedFiles"`
	ContextBudget           *ContextBudgetInfo          `json:"contextBudget,omitempty"`
	// Task 442: live view composition segments for the gauge popup's
	// segmented bar. Nil when the controller predates the accessor — the
	// frontend then hides the bar instead of showing zeros.
	Composition *ContextCompositionInfo `json:"composition,omitempty"`
	// Task 442: the active session's provider name (the model ref's provider
	// half), so the popup can show provider-conditional quota cards
	// (opencode-go) without a lab switch.
	ProviderName string `json:"providerName,omitempty"`
}

// ContextCompositionInfo mirrors agent.ContextComposition for the frontend.
type ContextCompositionInfo struct {
	SystemPromptTokens int `json:"systemPromptTokens"`
	BuiltinToolTokens  int `json:"builtinToolTokens"`
	SkillTokens        int `json:"skillTokens"`
	McpToolTokens      int `json:"mcpToolTokens"`
	MessageTokens      int `json:"messageTokens"`
	ImageTokens        int `json:"imageTokens"` // 任务1040: resolution-derived image price bucket
	TotalTokens        int `json:"totalTokens"`
	// tl1224 阶段二三段式明细（协议三大段的子项归属；旧宿主省略=0）：
	// StandingMemoryTokens=跨会话记忆索引（session-Context BackgroundMemory），
	// CatalogTokens=技能目录+能力目录，RuntimeTokens=环境/工作区快照+信封帧，
	// RecallTokens=每轮召回尾部。四者从 MessageTokens 拆出单列，Σ仍=TotalTokens。
	StandingMemoryTokens int `json:"standingMemoryTokens,omitempty"`
	CatalogTokens        int `json:"catalogTokens,omitempty"`
	RuntimeTokens        int `json:"runtimeTokens,omitempty"`
	RecallTokens         int `json:"recallTokens,omitempty"`
	// DirectoryBytes is the last rendered capability directory block's byte
	// size — the standing injection whose 64KB hard cap tl1224 阶段二 retired;
	// the gauge compares it against the 64KB warning line for the over-line
	// visual state. Zero = not rendered yet / hidden by the discovery gate.
	DirectoryBytes int `json:"directoryBytes,omitempty"`
}

type ChangedFileInfo struct {
	Path         string   `json:"path"`
	OldPath      string   `json:"oldPath,omitempty"`
	Sources      []string `json:"sources"`
	GitStatus    string   `json:"gitStatus,omitempty"`
	Turns        []int    `json:"turns"`
	LatestPrompt string   `json:"latestPrompt,omitempty"`
	LatestTime   int64    `json:"latestTime,omitempty"`
}

func NormalizeTabMode(mode string) string {
	switch mode {
	case "plan", "yolo", "plan-yolo", "yolo-plan":
		if mode == "yolo-plan" {
			return "plan-yolo"
		}
		return mode
	default:
		return "normal"
	}
}

func TabModeFromAxes(plan, autoApproveTools bool) string {
	switch {
	case plan && autoApproveTools:
		return "plan-yolo"
	case plan:
		return "plan"
	case autoApproveTools:
		return "yolo"
	default:
		return "normal"
	}
}

func TabModeHasPlan(mode string) bool {
	switch NormalizeTabMode(mode) {
	case "plan", "plan-yolo":
		return true
	default:
		return false
	}
}

func TabModeHasAutoApproveTools(mode string) bool {
	switch NormalizeTabMode(mode) {
	case "yolo", "plan-yolo":
		return true
	default:
		return false
	}
}

func CurrentTabMode(tab *WorkspaceTab) string {
	if tab == nil {
		return "normal"
	}
	if tab.Ctrl != nil {
		return TabModeFromAxes(tab.Ctrl.PlanMode(), tab.Ctrl.AutoApproveTools())
	}
	return NormalizeTabMode(tab.Mode)
}

func CurrentTabGoal(tab *WorkspaceTab) string {
	if tab == nil {
		return ""
	}
	if tab.Ctrl != nil {
		return tab.Ctrl.Goal()
	}
	return strings.TrimSpace(tab.Goal)
}

func CurrentTabGoalStatus(tab *WorkspaceTab) string {
	if tab == nil {
		return control.GoalStatusStopped
	}
	if tab.Ctrl != nil {
		return tab.Ctrl.GoalStatus()
	}
	if strings.TrimSpace(tab.Goal) != "" {
		return control.GoalStatusRunning
	}
	return control.GoalStatusStopped
}

func CurrentTabCollaborationMode(tab *WorkspaceTab) string {
	if tab == nil {
		return "normal"
	}
	if TabModeHasPlan(CurrentTabMode(tab)) {
		return "plan"
	}
	if strings.TrimSpace(CurrentTabGoal(tab)) != "" && CurrentTabGoalStatus(tab) == control.GoalStatusRunning {
		return "goal"
	}
	// 任务 711: this helper feeds the tab-strip TabMeta (ListTabs and the tab
	// events), and it used to be structurally incapable of saying "autopilot" —
	// the same X4 断点 B hole the composer path fixed in
	// TabRuntimeSnapshot.CollaborationMode. An autopilot tab therefore reported
	// "normal" on the wire while the composer reported "autopilot" (the two
	// readers are NOT the same source), so the tab badge fell through to
	// toolApprovalMode=yolo (autopilot implies yolo) and showed red YOLO
	// instead of orange autopilot. Precedence mirrors the snapshot form:
	// plan > running goal > autopilot > normal.
	if tab.Autopilot {
		return "autopilot"
	}
	return "normal"
}

func CurrentTabToolApprovalMode(tab *WorkspaceTab) string {
	if tab == nil {
		return control.ToolApprovalAsk
	}
	if tab.Ctrl != nil {
		return tab.Ctrl.ToolApprovalMode()
	}
	return NormalizeToolApprovalMode(tab.ToolApprovalMode)
}

// TabRuntimeSnapshot is a consistent under-a.Mu copy of the per-tab fields
// that bound methods and rebuild paths need after releasing the lock. The
// build/rebuild goroutines write these fields under a.Mu, so lock-free reads
// from other goroutines are data races (same class as the SessionLease race
// fixed for #5955). Controller methods are invoked on the snapshot's ctrl
// AFTER unlocking, never while holding a.Mu.
type TabRuntimeSnapshot struct {
	Ctrl                          control.SessionAPI
	Sink                          *TabEventSink
	Label                         string
	Ready                         bool
	ReadOnly                      bool
	StartupErr                    string
	Scope                         string
	WorkspaceRoot                 string
	SessionPath                   string
	TopicID                       string
	TopicTitle                    string
	SharedHostKey                 string
	Model                         string
	Effort                        *string
	TokenMode, QualityFloor, Mode string
	Goal, ToolApprovalMode        string
	// Autopilot settings for this tab (task 49): unattended run bounds and the
	// grace period before the reviewer answers an approval prompt.
	Autopilot              bool
	AutopilotMaxRuntime    time.Duration
	AutopilotApprovalGrace time.Duration
	// Task 477: the ask-timeout sub-option travels with the snapshot so the
	// rebuild paths cannot drift from the toggle that set it.
	AutopilotAskTimeoutEnabled bool
	AutopilotAskWait           time.Duration
	// Task 544: the ask auto-continue switch travels with the snapshot too.
	AutopilotAskAutoContinue bool
}

// NormalizedTabRuntime is the internal, orthogonal runtime profile restored
// across controller rebuilds. Goal sidecars remain authoritative; legacyGoal is
// only a fallback for a running legacy Goal with no sidecar.
type NormalizedTabRuntime struct {
	CollaborationMode, ToolApprovalMode, TokenMode string
	QualityFloor, LegacyGoal                       string
}

func (s TabRuntimeSnapshot) CurrentMode() string {
	if s.Ctrl != nil {
		return TabModeFromAxes(s.Ctrl.PlanMode(), s.Ctrl.AutoApproveTools())
	}
	return NormalizeTabMode(s.Mode)
}

func (s TabRuntimeSnapshot) CurrentGoal() string {
	if s.Ctrl != nil {
		return s.Ctrl.Goal()
	}
	return strings.TrimSpace(s.Goal)
}

func (s TabRuntimeSnapshot) CurrentGoalStatus() string {
	if s.Ctrl != nil {
		return s.Ctrl.GoalStatus()
	}
	if strings.TrimSpace(s.Goal) != "" {
		return control.GoalStatusRunning
	}
	return control.GoalStatusStopped
}

func (s TabRuntimeSnapshot) CollaborationMode() string {
	if TabModeHasPlan(s.CurrentMode()) {
		return "plan"
	}
	if strings.TrimSpace(s.CurrentGoal()) != "" && s.CurrentGoalStatus() == control.GoalStatusRunning {
		return "goal"
	}
	// X4 断点 B（视图丢失）: this is the ONLY wire value the composer derives
	// its autopilot indicator from, and it used to be structurally incapable of
	// saying "autopilot" — a tab with the flag toggled on always rendered as
	// "normal" after the next meta refresh, so the user could never see the
	// state they had just switched on. A running goal still wins (autopilot
	// goal runs show as goal, the pre-existing trichotomy); the bare toggle —
	// the path SetCollaborationModeForTab("autopilot") creates, goal cleared —
	// now reports itself.
	if s.Autopilot {
		return "autopilot"
	}
	return "normal"
}

func (s TabRuntimeSnapshot) CurrentToolApprovalMode() string {
	if s.Ctrl != nil {
		return s.Ctrl.ToolApprovalMode()
	}
	return NormalizeToolApprovalMode(s.ToolApprovalMode)
}

func (r NormalizedTabRuntime) TabMode() string {
	return TabModeFromAxes(r.CollaborationMode == "plan", r.ToolApprovalMode == control.ToolApprovalYolo)
}

func ApplyNormalizedRuntimeToTabLocked(tab *WorkspaceTab, runtime NormalizedTabRuntime) {
	if tab == nil {
		return
	}
	tab.Mode = runtime.TabMode()
	tab.ToolApprovalMode = NormalizeToolApprovalMode(runtime.ToolApprovalMode)
	tab.QualityFloor = runtime.QualityFloor
	if runtime.CollaborationMode == "goal" {
		tab.Goal = strings.TrimSpace(runtime.LegacyGoal)
	} else {
		tab.Goal = ""
	}
}

func NormalizeToolApprovalMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case control.ToolApprovalAuto:
		return control.ToolApprovalAuto
	case control.ToolApprovalYolo, "full", "full-access", "bypass":
		return control.ToolApprovalYolo
	default:
		return control.ToolApprovalAsk
	}
}

func PersistedToolApprovalMode(mode string) string {
	switch NormalizeToolApprovalMode(mode) {
	case control.ToolApprovalAuto, control.ToolApprovalYolo:
		return NormalizeToolApprovalMode(mode)
	default:
		return ""
	}
}

// PersistedTabMode is the composer mode saved with a tab so it survives reload
// and app relaunch. plan, yolo, and plan-yolo are remembered (a restored yolo
// tab keeps its status-bar indicator); "normal" is the default and isn't
// persisted. (#3517)
func PersistedTabMode(mode string) string {
	switch NormalizeTabMode(mode) {
	case "plan", "yolo", "plan-yolo":
		return NormalizeTabMode(mode)
	}
	return ""
}

func NewTabID() string {
	var b [16]byte
	if _, err := crand.Read(b[:]); err != nil {
		now := time.Now().UTC()
		return "tab_" + now.Format("20060102150405") + "_" + fmt.Sprintf("%09d", now.Nanosecond())
	}
	return "tab_" + hex.EncodeToString(b[:])
}

func NewTopicID() string {
	var b [8]byte
	if _, err := crand.Read(b[:]); err != nil {
		now := time.Now().UTC()
		return "topic_" + now.Format("20060102-150405") + "_" + fmt.Sprintf("%09d", now.Nanosecond())
	}
	return "topic_" + time.Now().UTC().Format("20060102-150405") + "_" + hex.EncodeToString(b[:])
}

type TabSessionMetaSnapshot struct {
	Path             string
	Scope            string
	WorkspaceRoot    string
	TopicID          string
	TopicTitle       string
	TokenMode        string
	QualityFloor     string
	Mode             string
	ToolApprovalMode string
	Goal             string
}

type TabSessionProfile struct {
	TokenMode, QualityFloor, Mode string
	ToolApprovalMode, Goal        string
}

func DefaultTabSessionProfile() TabSessionProfile {
	return TabSessionProfile{
		TokenMode:        boot.TokenModeFull,
		Mode:             "normal",
		ToolApprovalMode: control.ToolApprovalAsk,
	}
}

func ApplyTabSessionProfile(tab *WorkspaceTab, profile TabSessionProfile) {
	if tab == nil {
		return
	}
	tab.QualityFloor = profile.QualityFloor
	tab.Mode = NormalizeTabMode(profile.Mode)
	tab.ToolApprovalMode = NormalizeToolApprovalMode(profile.ToolApprovalMode)
	if tab.ToolApprovalMode == control.ToolApprovalAsk && TabModeHasAutoApproveTools(tab.Mode) {
		tab.ToolApprovalMode = control.ToolApprovalYolo
	}
	tab.Mode = TabModeFromAxes(TabModeHasPlan(tab.Mode), tab.ToolApprovalMode == control.ToolApprovalYolo)
	tab.Goal = strings.TrimSpace(profile.Goal)
}

func PersistedTabGoal(tab *WorkspaceTab) string {
	goal := strings.TrimSpace(CurrentTabGoal(tab))
	if goal == "" || CurrentTabGoalStatus(tab) != control.GoalStatusRunning {
		return ""
	}
	return goal
}

type TabSessionGoalState struct {
	Goal   string `json:"goal,omitempty"`
	Status string `json:"status,omitempty"`
	// Autopilot is the flag the run itself was started with (task 49 A2). Resuming
	// reads it instead of the current preferences so a restart continues the run
	// that existed, not one the settings would choose today.
	Autopilot bool `json:"autopilot,omitempty"`
}

type DisplayTurnBuffer struct {
	Messages   []*bufferedHistoryMessage
	Tools      map[string]string
	Completion *eventwire.CompletionSummary
}

// HistoryMessage is one prior turn, for the frontend to repopulate its transcript
// after a reload.
type HistoryMessage struct {
	CompletionReceipt *eventwire.CompletionReceipt `json:"completionReceipt,omitempty"`
	CompletionSummary *eventwire.CompletionSummary `json:"completionSummary,omitempty"`
	TurnID            string                       `json:"turnId,omitempty"`
	// MessageID (tl2256) is the transcript message's durable id (provider
	// Message.ID) for the row. Hydrate pages carry the SAME id the live
	// user_input announce and the ledger replay did, so the frontend admission
	// gate adjudicates duplicates by identity, not content twins. Read-only
	// display passthrough: never provider-visible on the model request, never
	// part of any transcript digest (messageForSessionIdentity folds ID out).
	// Empty on legacy rows and pre-id backends — consumers fall back to the
	// existing heuristics (消费侧兼容，两形态读取).
	MessageID string `json:"messageId,omitempty"`
	Role      string `json:"role"`
	Content   string `json:"content"`
	Detail    string `json:"detail,omitempty"`
	Code      string `json:"code,omitempty"`
	// Suggestion (任务1079)：notice 的可选「怎么办」行；空值省略，历史重放
	// 与新 notice 同一条渲染路径。
	Suggestion         string                    `json:"suggestion,omitempty"`
	SubmitText         string                    `json:"submitText,omitempty"`
	CheckpointTurn     *int                      `json:"checkpointTurn,omitempty"`
	CreatedAt          int64                     `json:"createdAt,omitempty"`
	Reasoning          string                    `json:"reasoning,omitempty"`
	MemoryCitations    []provider.MemoryCitation `json:"memoryCitations,omitempty"`
	WorkDurationMs     int64                     `json:"workDurationMs,omitempty"`
	Level              string                    `json:"level,omitempty"`
	ToolCalls          []HistoryToolCall         `json:"toolCalls,omitempty"`
	ToolCallID         string                    `json:"toolCallId,omitempty"`
	ToolName           string                    `json:"toolName,omitempty"`
	ToolResultArchived bool                      `json:"toolResultArchived,omitempty"`
	ToolResultError    string                    `json:"toolResultError,omitempty"`
	// Execution is local shell metadata restored onto ToolCards after history
	// reload. Omitted when absent so older frontends ignore it safely.
	Execution *provider.ToolExecution `json:"execution,omitempty"`
	Pending   bool                    `json:"pending,omitempty"`
	Trigger   string                  `json:"trigger,omitempty"`
	Messages  int                     `json:"messages,omitempty"`
	Summary   string                  `json:"summary,omitempty"`
	Archive   string                  `json:"archive,omitempty"`
	// tl1648: compaction-card failure face (archived Done with outcome=failed).
	// Omitted when absent so older archived rows decode unchanged.
	Failed           bool                             `json:"failed,omitempty"`
	Attempt          int                              `json:"attempt,omitempty"`
	Reason           string                           `json:"reason,omitempty"`
	FoldInstalled    bool                             `json:"foldInstalled,omitempty"`
	LastSuccessAt    int64                            `json:"lastSuccessAt,omitempty"`
	DecisionReceipt  *provider.DecisionReceipt        `json:"decisionReceipt,omitempty"`
	Readiness        *event.FinalReadiness            `json:"readiness,omitempty"`
	ReadPause        *provider.ReadPause              `json:"readPause,omitempty"`
	ReadCompletion   *provider.ReadCompletion         `json:"readCompletion,omitempty"`
	ProtocolRecovery *provider.ProtocolRecoveryAction `json:"protocolRecovery,omitempty"`
	Diagnostic       *provider.FailureDiagnostic      `json:"diagnostic,omitempty"`
	ServerSearch     []provider.ServerSearchCall      `json:"serverSearch,omitempty"`
}

type TabModelApplicationState struct {
	StartupRetry bool
	Failure      *ModelSettingsApplyFailure
}

// TabReconcileMemo is the stored outcome of one full reconcile plus the
// input fingerprint it was true under.
type TabReconcileMemo struct {
	Key  TabReconcileMemoKey
	Path string
	Ok   bool
}

type turnSubmissionState struct {
	inFlight     bool
	submissionID string
}

type ModelSettingsApplyFailure struct {
	Controller control.SessionAPI
	Revision   string
	Message    string
}

type HistoryToolCall struct {
	ID                string `json:"id"`
	Name              string `json:"name"`
	Arguments         string `json:"arguments"`
	ResolvedName      string `json:"resolvedName,omitempty"`
	CapabilityID      string `json:"capabilityId,omitempty"`
	ResolvedReadOnly  *bool  `json:"resolvedReadOnly,omitempty"`
	Subject           string `json:"subject,omitempty"`
	Summary           string `json:"summary,omitempty"`
	Diff              string `json:"diff,omitempty"`
	Added             int    `json:"added,omitempty"`
	Removed           int    `json:"removed,omitempty"`
	ArgumentsArchived bool   `json:"argumentsArchived,omitempty"`
}

type bufferedHistoryMessage struct {
	Message   HistoryMessage
	content   displayTextAccumulator
	reasoning displayTextAccumulator
}

// ServerView is one MCP server for the drawer. Status is "connected" (with
// tool/prompt/resource counts), "deferred" (enabled but idle), "failed" (with
// the connection error), "initializing" (background startup in progress), or
// "disabled".
//
// Product fields for the simplified MCP panel are Enabled/Installed/
// Availability/RuntimeState/ToolCount/ToolList/Action. Legacy AutoStart, Tier,
// and StartIntent remain for one major as derived compatibility fields only.
type ServerView struct {
	Name                   string         `json:"name"`
	Transport              string         `json:"transport"`
	Status                 string         `json:"status"`
	HostProfile            string         `json:"hostProfile,omitempty"`
	ElicitationNegotiated  bool           `json:"elicitationNegotiated,omitempty"`
	AppsNegotiated         bool           `json:"appsNegotiated,omitempty"`
	StartIntent            string         `json:"startIntent,omitempty"` // deprecated: derived from Enabled
	RuntimeState           string         `json:"runtimeState,omitempty"`
	ProtocolVersion        string         `json:"protocolVersion,omitempty"`
	SessionState           string         `json:"sessionState,omitempty"`
	ReconnectAttempts      int            `json:"reconnectAttempts,omitempty"`
	ErrorKind              string         `json:"errorKind,omitempty"`
	Availability           string         `json:"availability,omitempty"`
	Enabled                bool           `json:"enabled"`
	Installed              bool           `json:"installed"`
	Action                 string         `json:"action,omitempty"`
	Source                 string         `json:"source,omitempty"`
	ConfigSource           string         `json:"configSource,omitempty"`
	BuiltIn                bool           `json:"builtIn,omitempty"`
	Configured             bool           `json:"configured,omitempty"`
	AutoStart              bool           `json:"autoStart"` // deprecated: same as Enabled
	Tier                   string         `json:"tier,omitempty"`
	Command                string         `json:"command,omitempty"`
	Args                   []string       `json:"args,omitempty"`
	URL                    string         `json:"url,omitempty"`
	EnvKeys                []string       `json:"envKeys,omitempty"`
	HeaderKeys             []string       `json:"headerKeys,omitempty"`
	Tools                  int            `json:"tools"`
	ToolCount              int            `json:"toolCount"`
	Prompts                int            `json:"prompts"`
	Resources              int            `json:"resources"`
	HasTools               bool           `json:"hasTools,omitempty"`
	Error                  string         `json:"error,omitempty"`
	ToolList               []ToolView     `json:"toolList"`
	CallTimeoutSeconds     int            `json:"callTimeoutSeconds,omitempty"`
	ToolTimeoutSeconds     map[string]int `json:"toolTimeoutSeconds,omitempty"`
	RequiresLaunchApproval bool           `json:"requiresLaunchApproval,omitempty"`
	AuthStatus             string         `json:"authStatus,omitempty"`
	AuthURL                string         `json:"authUrl,omitempty"`
	AuthConfigured         bool           `json:"authConfigured,omitempty"`
	ManagedByPlugin        string         `json:"managedByPlugin,omitempty"`
}

// TabMetaExtras is the per-tab cached snapshot of the MetaForTab fields that
// are too expensive to compute on the request path. It is keyed conservatively
// by the workspace root the values were computed for: a root mismatch serves
// empty values rather than another root's branch/capability. model keys the
// image-input computation so a model switch invalidates it without
// invalidating the (root-scoped) git branch or fallback setting.
type TabMetaExtras struct {
	WorkspaceRoot         string
	Model                 string
	GitBranch             string
	ImageInputEnabled     bool
	AudioInputEnabled     bool // task 1008: gates the composer audio attachment entry
	VideoInputEnabled     bool // tl1767: gates the composer video attachment entry
	VisionFallbackEnabled bool
	FetchedAt             time.Time
}

// TabReconcileMemoKey is the fingerprint of every input the session-binding
// reconcile can read on behalf of one tab. Field-for-field: the tab state
// reconcileTabWithPinnedSessionMeta mutates (and therefore proves current
// by matching), the build generation session rebinds bump, and the registry
// files knownSessionDirs/legacyMigrationTargetForDir read. Task 691 adds the
// session file and its branch-meta sidecar — the reconcile resolves the tab's
// session path against disk, so a moved, deleted, or externally rewritten
// session must re-heal. Task 1161: the session file's own stamp is
// existence-only (sessionTranscriptStampOf) — a live session appends to its
// transcript between reads, and that append moves no input the reconcile
// reads, so an mtime/size stamp here kept the memo permanently busted on
// active tabs (the 8-12s reconcile_walk behind the 2026-10-25 effort-read
// timeouts). The sidecar keeps its full fingerprint: its content IS binding
// truth.
type TabReconcileMemoKey struct {
	SessionPath     string
	Scope           string
	WorkspaceRoot   string
	TopicID         string
	BuildGeneration uint64
	ProjectsStamp   appstate.ConfigFileStamp
	OrgStamp        appstate.ConfigFileStamp
	SessionStamp    appstate.ConfigFileStamp
	MetaStamp       appstate.ConfigFileStamp
}

// displayTextAccumulator retains provider chunks without repeatedly copying
// the complete prefix. A turn only materializes the final string when its
// display-only history is persisted; successful executor turns are discarded
// without ever joining their chunks.
type displayTextAccumulator struct {
	parts []string
	size  int
}

type ToolView struct {
	Name            string `json:"name"`
	Description     string `json:"description"`
	ReadOnlyHint    bool   `json:"readOnlyHint,omitempty"`
	DestructiveHint bool   `json:"destructiveHint,omitempty"`
	SchemaError     string `json:"schemaError,omitempty"`
}

// ContextBudgetInfo is the optional send-time admission view. Older desktop
// builds ignore unknown fields; omission is the compatibility default.
type ContextBudgetInfo struct {
	WindowMode            string `json:"windowMode,omitempty"`
	LimitMode             string `json:"limitMode,omitempty"`
	Source                string `json:"source,omitempty"`
	WindowTokens          int    `json:"windowTokens,omitempty"`
	PromptTokens          int    `json:"promptTokens,omitempty"`
	AutoOutputTokens      int    `json:"autoOutputTokens,omitempty"`
	MaxOutputTokens       int    `json:"maxOutputTokens,omitempty"`
	RequestedOutputTokens int    `json:"requestedOutputTokens,omitempty"`
	EffectiveOutputTokens int    `json:"effectiveOutputTokens,omitempty"`
	ReserveTokens         int    `json:"reserveTokens,omitempty"`
	PhysicalRemaining     int    `json:"physicalRemaining,omitempty"`
	Clipped               bool   `json:"clipped,omitempty"`
	LastRecovery          string `json:"lastRecovery,omitempty"`
	ObservedWindow        int    `json:"observedWindow,omitempty"`
	ObservedPrompt        int    `json:"observedPrompt,omitempty"`
	ObservedCompletion    int    `json:"observedCompletion,omitempty"`
}

// RemoteTabRef marks a tab as remote and binds it to a host+workspace pair.
type RemoteTabRef struct {
	HostID    string `json:"hostId"`
	Workspace string `json:"workspace"`
}

// turnTraceSnapshotBlock 是 telemetry.json 的 turnTrace 块：bounded 回合计数
// + 进程级 IO 慢态累计（tl1977 iostate 的当前值快照）。
type turnTraceSnapshotBlock struct {
	Turns   []TurnTraceRecord `json:"turns,omitempty"`
	Iostate iostate.Snapshot  `json:"iostate"`
}

// TabMeta is the frontend-facing shape of one tab.
type TabMeta struct {
	ID               string        `json:"id"`
	Scope            string        `json:"scope"`
	WorkspaceRoot    string        `json:"workspaceRoot"`
	WorkspaceName    string        `json:"workspaceName"`
	WorkspacePath    string        `json:"workspacePath,omitempty"`
	GitBranch        string        `json:"gitBranch,omitempty"`
	IsolatedWorktree bool          `json:"isolatedWorktree,omitempty"`
	Remote           *RemoteTabRef `json:"remote,omitempty"`
	// RemoteState seeds restored remote shells before their first state event.
	RemoteState       string `json:"remoteState,omitempty"`
	TopicID           string `json:"topicId"`
	TopicTitle        string `json:"topicTitle"`
	SessionPath       string `json:"sessionPath,omitempty"`
	SessionRevision   int64  `json:"sessionRevision,omitempty"`
	SessionDigest     string `json:"sessionDigest,omitempty"`
	SessionGeneration uint64 `json:"sessionGeneration,omitempty"`
	ReadOnly          bool   `json:"readOnly,omitempty"`
	// TakenOver marks a local or remote tab spectating a session whose writer is
	// on the other side of a cooperative handoff.
	TakenOver        bool               `json:"takenOver,omitempty"`
	ProjectColor     string             `json:"projectColor,omitempty"`
	Label            string             `json:"label"`
	Ready            bool               `json:"ready"`
	Runtime          SessionRuntimeView `json:"runtime"`
	Running          bool               `json:"running"`
	TurnStartedAt    int64              `json:"turnStartedAt,omitempty"`
	PendingPrompt    bool               `json:"pendingPrompt,omitempty"`
	RemoteControlled bool               `json:"remoteControlled,omitempty"`
	BackgroundJobs   int                `json:"backgroundJobs,omitempty"`
	CancelRequested  bool               `json:"cancelRequested,omitempty"`
	// 任务461-P7 三级终止: the stop escalation mirror (1 normal / 2 force grace
	// with StopDeadlineUnix as the countdown's authoritative end / 3 force).
	StopLevel         int    `json:"stopLevel,omitempty"`
	StopDeadlineUnix  int64  `json:"stopDeadlineUnix,omitempty"`
	Cancellable       bool   `json:"cancellable"`
	TurnID            string `json:"turnId,omitempty"`
	TurnStatus        string `json:"turnStatus,omitempty"`
	TurnEventSeq      uint64 `json:"turnEventSeq,omitempty"`
	TurnReplayAfter   uint64 `json:"turnReplayAfterSeq,omitempty"`
	Mode              string `json:"mode"`
	CollaborationMode string `json:"collaborationMode"`
	ToolApprovalMode  string `json:"toolApprovalMode"`
	// Autopilot is the RAW first-axis flag (task 465 two-axis matrix) — the
	// synthesized CollaborationMode label never says "autopilot" on this wire
	// (plan>goal>normal), so the composer profile rebuild needs the flag to
	// keep a goal × autopilot tab's unattended state visible.
	Autopilot        bool   `json:"autopilot,omitempty"`
	TokenMode        string `json:"tokenMode"`
	AgentPreset      string `json:"agentPreset,omitempty"`
	QualityFloor     string `json:"qualityFloor,omitempty"`
	FloorInferred    bool   `json:"floorInferred,omitempty"`
	Goal             string `json:"goal,omitempty"`
	GoalStatus       string `json:"goalStatus,omitempty"`
	Recovered        bool   `json:"recovered,omitempty"`
	RecoveryReason   string `json:"recoveryReason,omitempty"`
	RecoveryDigest   string `json:"recoveryDigest,omitempty"`
	RecoveryParentID string `json:"recoveryParentId,omitempty"`
	VersionKind      string `json:"versionKind,omitempty"`
	VersionState     string `json:"versionState,omitempty"`
	ParentVersionID  string `json:"parentVersionId,omitempty"`
	StartupErr       string `json:"startupErr,omitempty"`
	Active           bool   `json:"active"`
	Cwd              string `json:"cwd"`
}

type DesktopProject struct {
	Root             string         `json:"root"`
	Title            string         `json:"title,omitempty"`
	Color            string         `json:"color,omitempty"`
	ProjectGroup     string         `json:"projectGroup,omitempty"`
	Topics           []string       `json:"topics"`
	PinnedTopics     []string       `json:"pinnedTopics,omitempty"`
	ManualTopicOrder bool           `json:"manualTopicOrder,omitempty"`
	Groups           []DesktopGroup `json:"groups,omitempty"`
	GroupsRevision   uint64         `json:"-"`
}

// TurnTraceRecord 是一个回合的观测计数行（无正文、无路径，仅计数与毫秒
// 边界——与 metrics 既有隐私口径一致）。
type TurnTraceRecord struct {
	TurnID string `json:"turnId"`

	// Go 侧两 stage（turntrace.Summary 摘要）。
	WireDeltas    int64   `json:"wireDeltas,omitempty"`
	BridgeDeltas  int64   `json:"bridgeDeltas,omitempty"`
	WireBeginMs   int64   `json:"wireBeginMs,omitempty"`
	WireLastMs    int64   `json:"wireLastMs,omitempty"`
	GapBuckets    []int64 `json:"gapBuckets,omitempty"` // lt50/lt200/lt1000/ge1000
	BridgeBeginMs int64   `json:"bridgeBeginMs,omitempty"`
	BridgeLastMs  int64   `json:"bridgeLastMs,omitempty"`

	// 前端三 stage（feature=turn-metrics 回传）。
	SubDeltas    int64 `json:"subDeltas,omitempty"`    // subscription-deliver
	CommitDeltas int64 `json:"commitDeltas,omitempty"` // reducer-commit
	FlushCount   int64 `json:"flushCount,omitempty"`   // render-flush

	// GoCounted（tl1980）：本回合的 Go 摘要已并入进程级趋势累计面——重复
	// TurnDone（tl1979r2 双落形态）不重复计趋势。不进 telemetry 快照。
	GoCounted bool `json:"-"`
	FenceDrops   int64 `json:"fenceDrops,omitempty"`   // stream-fence 丢弃
	ReplaySkips  int64 `json:"replaySkips,omitempty"`  // replay 已渲染跳过
}

type DesktopTabsFile struct {
	Tabs           []DesktopTabEntry       `json:"tabs"`
	ActiveTab      string                  `json:"activeTab"`
	RemoteTabs     []DesktopRemoteTabEntry `json:"remoteTabs,omitempty"`
	RemoteTabOrder []string                `json:"remoteTabOrder,omitempty"`
	TabOrder       []string                `json:"tabOrder,omitempty"`
}

type DesktopGroup struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	TopicIDs []string `json:"topicIds,omitempty"`
	// Parent (task 350) nests this group under another group of the same
	// workspace. Purely additive and optional: empty for flat data, and old
	// binaries ignore the unknown JSON key, so flat and hierarchical saves stay
	// interchangeable. HIERARCHY IS DISPLAY ONLY — it must never imply
	// permission or command semantics (层级≠指挥权); addressing keeps using the
	// flat group id.
	Parent string `json:"parent,omitempty"`
}

type SessionRuntimeView struct {
	Phase SessionRuntimePhase  `json:"phase"`
	Epoch string               `json:"epoch"`
	Issue *SessionRuntimeIssue `json:"issue,omitempty"`
}

type DesktopProjectFile struct {
	GlobalTitle            string         `json:"globalTitle,omitempty"`
	GlobalColor            string         `json:"globalColor,omitempty"`
	GlobalTopics           []string       `json:"globalTopics,omitempty"`
	GlobalPinnedTopics     []string       `json:"globalPinnedTopics,omitempty"`
	GlobalManualTopicOrder bool           `json:"globalManualTopicOrder,omitempty"`
	GlobalGroups           []DesktopGroup `json:"globalGroups,omitempty"`
	GlobalGroupsRevision   uint64         `json:"-"`
	DeletedTopics          []string       `json:"deletedTopics,omitempty"`
	PinnedProjects         []string       `json:"pinnedProjects,omitempty"`
	SidebarOrder           []string       `json:"sidebarOrder,omitempty"`
	// ProjectGroups (task 892) is the project-group catalog: the entities a
	// project's projectGroup field points at. Before 892 the frontend kept the
	// entity list in localStorage only; the backend just carried the pointer
	// string. Moving the roster into the catalog file makes nesting (parent)
	// and tool-managed CRUD durable and cross-window consistent. Flat/absent
	// data reads as an empty list — old saves never carried the key.
	ProjectGroups []DesktopProjectGroup `json:"projectGroups,omitempty"`
	// RelocatedRoots (tl2180) is the durable old→new mapping left behind by
	// completed RelocateProject runs. Every repair chain that still carries a
	// stale root (a sidecar the session pass missed, a remembered workspace,
	// another app instance started before the relocate) resolves it through
	// this map instead of re-registering a fresh entry at the dead root — the
	// resurrected duplicate that used to cost the project its color and split
	// its topic ownership. Additive field: old saves read as a nil map, and
	// entries are never pruned (one per relocate, bounded by user actions).
	RelocatedRoots map[string]string `json:"relocatedRoots,omitempty"`
	Projects       []DesktopProject  `json:"projects"`
}

// ResolveRelocatedRoot follows a recorded relocation chain starting at root.
// A cycle (relocate A→B then B→A) means conflicting history: the start root is
// returned unchanged, because redirecting through a loop would bounce
// registrations between two dead roots. Never mutates the map.
func (f *DesktopProjectFile) ResolveRelocatedRoot(root string) string {
	current := root
	for i, seen := 0, map[string]bool{}; i < len(f.RelocatedRoots)+1 && !seen[current]; i++ {
		seen[current] = true
		next, ok := f.RelocatedRoots[current]
		if !ok {
			break
		}
		current = next
	}
	return current
}

// RecordRelocatedRoot persists one completed relocation. Recording to→X after
// X→Y history clears X's own mapping first, so moving a project back to a
// root it once left never chains through the stale arrow (resolve must answer
// "the project lives here now", not replay the round trip).
func (f *DesktopProjectFile) RecordRelocatedRoot(from, to string) {
	if f.RelocatedRoots == nil {
		f.RelocatedRoots = map[string]string{}
	}
	delete(f.RelocatedRoots, to)
	f.RelocatedRoots[from] = to
}

type SessionRuntimeIssue struct {
	Code       string `json:"code"`
	Message    string `json:"message"`
	Retryable  bool   `json:"retryable"`
	HolderPID  int    `json:"holderPid,omitempty"`
	HolderHost string `json:"holderHost,omitempty"`
	AcquiredAt string `json:"acquiredAt,omitempty"`
}

type SessionRuntimePhase string

const (
	SessionRuntimeStarting     SessionRuntimePhase = "starting"
	SessionRuntimeReady        SessionRuntimePhase = "ready"
	SessionRuntimeLeaseBlocked SessionRuntimePhase = "lease_blocked"
	SessionRuntimeFailed       SessionRuntimePhase = "failed"
	SessionRuntimeClosing      SessionRuntimePhase = "closing"
)

// DesktopSessionRuntime is the process-local ownership record for one writable
// session. WorkspaceTab still carries compatibility projections of controller
// and lease fields while the desktop code migrates, but this registry is the
// authority that prevents a second local build from competing for the same
// session path.
//
// All fields are guarded by App.Mu.
type DesktopSessionRuntime struct {
	ID, Key, Epoch         string
	Phase                  SessionRuntimePhase
	Issue                  *SessionRuntimeIssue
	Owner                  *WorkspaceTab
	SuppressStartupRestore bool
	ReadyCh                chan struct{}
}

// DesktopProjectGroup is one project-group entity in the catalog, mirroring
// DesktopGroup's nesting contract: parent references another project group's
// id, empty = top level. Hierarchy is display organization only (层级≠指挥权);
// a project references its group through the DesktopProject.ProjectGroup id.
type DesktopProjectGroup struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Parent    string `json:"parent,omitempty"`
	SortOrder int    `json:"sortOrder,omitempty"`
}

type DesktopRemoteTabEntry struct {
	ID           string `json:"id"`
	HostID       string `json:"hostId"`
	Workspace    string `json:"workspace"`
	TopicTitle   string `json:"topicTitle,omitempty"`
	Model        string `json:"model,omitempty"`
	SessionName  string `json:"sessionName,omitempty"`
	SessionPath  string `json:"sessionPath,omitempty"`
	SessionReset bool   `json:"sessionReset,omitempty"`
}

type DesktopTabEntry struct {
	ID                string  `json:"id"`
	Scope             string  `json:"scope"`
	WorkspaceRoot     string  `json:"workspaceRoot"`
	TopicID           string  `json:"topicId"`
	SessionPath       string  `json:"sessionPath,omitempty"`
	ReadOnly          bool    `json:"readOnly,omitempty"`
	TakeoverSpectator bool    `json:"takeoverSpectator,omitempty"`
	Model             string  `json:"model,omitempty"`
	Effort            *string `json:"effort,omitempty"`
	TokenMode         string  `json:"tokenMode,omitempty"`
	AgentPreset       string  `json:"agentPreset,omitempty"`
	QualityFloor      string  `json:"qualityFloor,omitempty"`
	Mode              string  `json:"mode,omitempty"`
	Goal              string  `json:"goal,omitempty"`
	ToolApprovalMode  string  `json:"toolApprovalMode,omitempty"`
	// Autopilot persists the bare-tab unattended flag (task 465, X4 断点 C).
	// The goal-state sidecar only covers autopilot WITH a running goal; the
	// bare toggle (SetCollaborationModeForTab("autopilot") with no goal) had
	// no persistence at all, so every restart silently demoted the tab back
	// to attended. The restore path re-gates through the task-325 yolo
	// precondition, so a stale true can never resurrect unattended under
	// ask/auto.
	Autopilot bool `json:"autopilot,omitempty"`
	// PinnedFiles is read-only upgrade input from the unmerged tab-scoped
	// implementation. New writers persist pins beside the owning session.
	PinnedFiles []string `json:"pinnedFiles,omitempty"`
}

var SessionLeaseAcquireHookForTest func()

// ---- pinned_files.go recv methods ----
func (t *WorkspaceTab) SetPinnedFiles(files []string) {
	t.SetPinnedFilesState(files, nil)
}

func (t *WorkspaceTab) SetPinnedFilesState(files, pendingLegacy []string) {
	if t == nil {
		return
	}
	t.PinnedFilesMu.Lock()
	t.PinnedFiles = append([]string(nil), files...)
	t.PendingLegacyPinnedFiles = append([]string(nil), pendingLegacy...)
	t.PinnedFilesMu.Unlock()
}

func (t *WorkspaceTab) PinnedFilesState() ([]string, []string) {
	if t == nil {
		return []string{}, []string{}
	}
	t.PinnedFilesMu.RLock()
	defer t.PinnedFilesMu.RUnlock()
	return append([]string{}, t.PinnedFiles...), append([]string{}, t.PendingLegacyPinnedFiles...)
}

func (t *WorkspaceTab) PendingLegacyPinnedFilesForPersistence() []string {
	_, pending := t.PinnedFilesState()
	return pending
}

func (t *WorkspaceTab) ClearPendingLegacyPinnedFiles() {
	if t == nil {
		return
	}
	t.PinnedFilesMu.Lock()
	t.PendingLegacyPinnedFiles = nil
	t.PinnedFilesMu.Unlock()
}

func (t *WorkspaceTab) GetPinnedFiles() []string {
	if t == nil {
		return []string{}
	}
	t.PinnedFilesMu.RLock()
	defer t.PinnedFilesMu.RUnlock()
	return append([]string{}, t.PinnedFiles...)
}

func (t *WorkspaceTab) ReleaseSessionLeaseQuietly() {
	if t == nil {
		return
	}
	t.SessionLeaseMu.Lock()
	old := t.SessionLease
	t.SessionLease = nil
	// Task 611: clear the runtime key like every other release path
	// (releaseSessionLease / releaseSessionLeaseForKey) — this is the single
	// convergence point that stops the takeover-request watcher and syncs the
	// 485 leak-sweeper tracker. Skipping it leaked one 3s os.Stat poller per
	// quiet-released tab for the rest of the process lifetime (a long-lived
	// desktop process only grows; in the test binary the leaked pollers were
	// the "leftover watcher" population every full-package goroutine dump
	// pointed at — 327/439/611 dumps alike).
	t.StoreSessionLeaseRuntimeKey("")
	t.SessionLeaseMu.Unlock()
	if old != nil {
		old.Release()
		slog.Info("desktop: session lease released for remote device", "tab", t.ID)
	}
}

// ---- session_lease_leak_sweep.go recv methods ----

// Task 485 (P1): self-held orphan session lease sweeper.
//
// Background: every automatic lease cleanup path (TryReclaim,
// ClearStaleSessionLeaseInfo, SessionLeaseHeldByOtherRuntime) takes the OS
// lease lock as its first step, so all three are structurally blind to a lock
// held by a leaked handle INSIDE this process (LockFileEx is per-handle; a
// second handle in the same process gets ERROR_LOCK_VIOLATION). The 2026-10-05
// incident: releaseDetachedSession (task 308-O4) released a detached runtime
// but not its tab's lease — the session stayed "refusing session access"
// forever, 568 WARN lines in one morning.
//
// P0 fixes that release chain. P1 is the backstop for ANY future leak path:
// the desktop layer owns the one fact the lock cannot express — whether any
// in-process runtime still owns the session. A lease that (a) is registered
// active for this process, (b) names THIS process as holder, (c) has no live
// tab/detached runtime behind it, and (d) has sat in that state past a
// two-tick age threshold (absorbing the acquire middle window between
// TryAcquire and tab registration) is provably a leak: release it through the
// tracked lease object, so the real OS handle unlocks and the blessed Release
// path cleans registry, info file and lock file in the usual order.
//
// Deliberately NOT a TTL: only leases with no live in-process owner qualify.
// A long turn behind a visible tab is never a candidate, so long-turn
// double-write risk (the reason TTL was rejected) does not exist here.
//
// The tracker only records leases a desktop TAB bound through the standard
// helpers (every mutation funnels through storeSessionLeaseRuntimeKey).
// Serve-side or transient holders (cleanup, catalog persistence) never enter
// the tracker, so the sweeper cannot touch them.

// SessionLeaseLeakSweepInterval is the sweeper cadence; reusing the detached
// idle release tick keeps the two backstops phase-aligned.
const SessionLeaseLeakSweepInterval = DetachedIdleReleaseTick

// SessionLeaseLeakMinAge is how long a lease must sit orphaned before the
// sweeper acts: two release ticks, so an acquire still inside its
// registration middle window (acquired, not yet bound to a tab) can never be
// mistaken for a leak. Var only so tests can shrink the window; production
// keeps the two-tick buffer.
var SessionLeaseLeakMinAge = 2 * DetachedIdleReleaseTick

// trackedSessionLease is one tab-bound lease. Holding the lease object is the
// whole point: without it the leaked OS handle is unreachable and the lock
// could only be broken by deleting the file out from under it.
type TrackedSessionLease struct {
	Tab   *WorkspaceTab
	Lease *agent.SessionLease
}

var (
	sessionLeaseTrackerMu sync.Mutex
	sessionLeaseTracker   = map[string]TrackedSessionLease{}
)

// syncSessionLeaseTracker mirrors every tab lease mutation into the tracker.
// Callers are the storeSessionLeaseRuntimeKey sites, all of which hold
// t.SessionLeaseMu; reading t.SessionLease here is safe under that same lock.
// A tab owns at most one tracked entry: rebinding to a new key retires the
// old entry, clearing the key (release/take) drops the tab's entries.
// TrackedSessionLeaseEntry returns the tracked lease registration for key.
func TrackedSessionLeaseEntry(key string) (TrackedSessionLease, bool) {
	sessionLeaseTrackerMu.Lock()
	defer sessionLeaseTrackerMu.Unlock()
	entry, ok := sessionLeaseTracker[key]
	return entry, ok
}

// RemoveSessionLeaseTrackerEntry drops the registration for key iff it still
// names the same lease generation the caller observed.
func RemoveSessionLeaseTrackerEntry(key string, entry TrackedSessionLease) {
	sessionLeaseTrackerMu.Lock()
	defer sessionLeaseTrackerMu.Unlock()
	if current, ok := sessionLeaseTracker[key]; ok && current == entry {
		delete(sessionLeaseTracker, key)
	}
}

func syncSessionLeaseTracker(t *WorkspaceTab, key string) {
	sessionLeaseTrackerMu.Lock()
	defer sessionLeaseTrackerMu.Unlock()
	for k, entry := range sessionLeaseTracker {
		if entry.Tab == t && (key == "" || k != key) {
			delete(sessionLeaseTracker, k)
		}
	}
	if key == "" || t == nil || t.SessionLease == nil {
		return
	}
	sessionLeaseTracker[key] = TrackedSessionLease{Tab: t, Lease: t.SessionLease}
}

// PinnedFileInfo holds metadata about one pinned Context file.
type PinnedFileInfo struct {
	Path          string `json:"path"`
	SizeBytes     int64  `json:"sizeBytes"`
	TokenEstimate int    `json:"tokenEstimate"`
	Error         string `json:"error,omitempty"`
}

var AppTurnTraceHub = &TurnTraceHub{Sessions: map[string]*TurnTraceSession{}}

func RecordHistoryDisplayEvent(buffer *DisplayTurnBuffer, e event.Event) {
	switch e.Kind {
	case event.CompletionSummary:
		wire := eventwire.ToWire(e)
		buffer.Completion = wire.Completion
	case event.TurnDone:
		wire := eventwire.ToWire(e)
		if wire.Receipt != nil || buffer.Completion != nil {
			buffer.Messages = append(buffer.Messages, &bufferedHistoryMessage{Message: HistoryMessage{
				Role: "notice", Code: "turn_result", Level: "info", TurnID: e.TurnID,
				CompletionReceipt: wire.Receipt, CompletionSummary: buffer.Completion, CheckpointTurn: e.CheckpointTurn,
			}})
		}
	case event.Phase:
		if strings.TrimSpace(e.Text) != "" {
			buffer.Messages = append(buffer.Messages, &bufferedHistoryMessage{Message: HistoryMessage{Role: "phase", Content: e.Text}})
		}
	case event.Reasoning:
		if e.Text != "" {
			hm := ensureDisplayAssistant(buffer)
			hm.reasoning.append(e.Text)
		}
	case event.Text:
		if e.Text != "" {
			hm := ensureDisplayAssistant(buffer)
			hm.content.append(e.Text)
		}
	case event.Message:
		if e.Text != "" || e.Reasoning != "" || len(e.MemoryCitations) > 0 {
			hm := ensureDisplayAssistant(buffer)
			if e.Text != "" {
				hm.content.replace(e.Text)
			}
			if e.Reasoning != "" {
				hm.reasoning.replace(e.Reasoning)
			}
			if len(e.MemoryCitations) > 0 {
				hm.Message.MemoryCitations = append([]provider.MemoryCitation(nil), e.MemoryCitations...)
			}
		}
	case event.ToolDispatch:
		recordHistoryToolDispatch(buffer, e)
	case event.ToolResult:
		callID := strings.TrimSpace(e.Tool.ID)
		content := FirstNonEmpty(e.Tool.Output, e.Tool.Err)
		display, errPreview := plannerToolResultDisplay(content, e.Tool.Err != "")
		if callID != "" {
			updateBufferedHistoryToolCallSummary(buffer.Messages, callID, content)
		}
		toolName := e.Tool.Name
		if toolName == "" && buffer.Tools != nil {
			toolName = buffer.Tools[callID]
		}
		buffer.Messages = append(buffer.Messages, &bufferedHistoryMessage{Message: HistoryMessage{
			Role:            "tool",
			ToolCallID:      callID,
			ToolName:        toolName,
			Content:         display,
			ToolResultError: errPreview,
		}})
	case event.Notice:
		// tl1923: transient notices are live-only — the live wire event already
		// reached the frontend via emitRuntimeEvent; recording them here would
		// land them in the planner-display sidecar at flushDisplay and replay
		// on every reload of the session. Skip before the buffer ever sees it.
		if e.Transient {
			return
		}
		if strings.TrimSpace(e.Text) != "" {
			level := "info"
			if e.Level == event.LevelWarn {
				level = "warn"
			}
			buffer.Messages = append(buffer.Messages, &bufferedHistoryMessage{Message: HistoryMessage{
				Role:            "notice",
				Level:           level,
				Content:         e.Text,
				Detail:          e.Detail,
				Code:            e.Code,
				Suggestion:      e.Suggestion,
				DecisionReceipt: CloneDecisionReceipt(e.DecisionReceipt),
			}})
		}
	}
}

const DetachedIdleReleaseTick = 5 * time.Minute

func DisplayMessagesFromProjection(projection turnevent.PendingProjection) []HistoryMessage {
	var planner DisplayTurnBuffer
	var executor DisplayTurnBuffer
	for _, envelope := range projection.Events {
		e, ok := displayEventFromEnvelope(envelope)
		if !ok {
			continue
		}
		buffer := &executor
		if strings.TrimSpace(e.Source) == event.UsageSourcePlanner {
			buffer = &planner
		}
		RecordHistoryDisplayEvent(buffer, e)
	}
	out := planner.Materialize()
	interrupted := projection.Status == event.TurnInterrupted || projection.Status == event.TurnRecoveryRequired
	if !interrupted {
		out = append(out, executor.ResultMessages()...)
	}
	if interrupted {
		out = append(out, executor.Materialize()...)
		if len(out) > 0 {
			out = append(out, HistoryMessage{
				Role: "notice", Level: "info", Code: event.NoticeCodeCancelledTurn,
				Content: "This turn was interrupted. Partial output is kept for reference; only completed tool pairs and a bounded recovery summary enter the next model turn. Inspect the workspace before continuing or reverting changes.",
			})
		}
	}
	return out
}

func displayEventFromEnvelope(envelope turnevent.Envelope) (event.Event, bool) {
	w := envelope.Event
	e := event.Event{
		TurnID: envelope.TurnID, Sequence: envelope.Sequence, Status: envelope.Status,
		Text: w.Text, Detail: w.Detail, Reasoning: w.Reasoning, ItemID: envelope.ItemID, Source: envelope.Source,
	}
	switch envelope.Kind {
	case "phase":
		e.Kind = event.Phase
	case "reasoning":
		e.Kind = event.Reasoning
	case "text":
		e.Kind = event.Text
	case "message":
		e.Kind = event.Message
	case "tool_dispatch":
		e.Kind = event.ToolDispatch
	case "tool_result":
		e.Kind = event.ToolResult
	case "notice":
		e.Kind = event.Notice
	case "completion_summary":
		e.Kind = event.CompletionSummary
		if w.Completion != nil {
			c := w.Completion
			e.Completion = &event.CompletionSummaryInfo{Preset: c.Preset, Verdict: c.Verdict, Mutations: c.Mutations, ChecksPassed: c.ChecksPassed, ChecksFailed: c.ChecksFailed, ChecksSuppressed: c.ChecksSuppressed, Review: c.Review, GapKinds: c.GapKinds, ConstraintDegraded: c.ConstraintDegraded, Floor: c.Floor, Attention: c.Attention}
		}
	case "turn_done":
		e.Kind = event.TurnDone
		e.Receipt = eventwire.CompletionReceiptEvent(w.Receipt)
		e.CheckpointTurn = w.CheckpointTurn
	default:
		return event.Event{}, false
	}
	if w.Level == "warn" {
		e.Level = event.LevelWarn
	}
	e.Code = w.Code
	if w.Tool != nil {
		e.Tool = event.Tool{
			ID: w.Tool.ID, Name: w.Tool.Name, Args: w.Tool.Args, ResolvedName: w.Tool.ResolvedName,
			CapabilityID: w.Tool.CapabilityID, Output: w.Tool.Output, Err: w.Tool.Err,
			ReadOnly: w.Tool.ReadOnly, Truncated: w.Tool.Truncated, DurationMs: w.Tool.DurationMs,
			StartedAt: w.Tool.StartedAt, EndedAt: w.Tool.EndedAt, Partial: w.Tool.Partial,
			ArgChars: w.Tool.ArgChars, Refreshed: w.Tool.Refreshed, ParentID: w.Tool.ParentID,
			AttemptID: w.Tool.AttemptID, FileDiff: event.FileDiff{Diff: w.Tool.Diff, Added: w.Tool.Added, Removed: w.Tool.Removed},
			SubagentRef: w.Tool.SubagentRef, SubagentStatus: w.Tool.SubagentStatus,
			SubagentErrorCode: w.Tool.SubagentErrorCode, SubagentRetryable: w.Tool.SubagentRetryable,
		}
	}
	if len(w.MemoryCitations) > 0 {
		e.MemoryCitations = make([]provider.MemoryCitation, 0, len(w.MemoryCitations))
		for _, citation := range w.MemoryCitations {
			e.MemoryCitations = append(e.MemoryCitations, provider.MemoryCitation{
				ID: citation.ID, Source: citation.Source, LineStart: citation.LineStart,
				LineEnd: citation.LineEnd, Note: citation.Note, Kind: citation.Kind,
			})
		}
	}
	if w.DecisionReceipt != nil {
		e.DecisionReceipt = &provider.DecisionReceipt{
			ID: w.DecisionReceipt.ID, Kind: w.DecisionReceipt.Kind, Tool: w.DecisionReceipt.Tool,
			Subject: w.DecisionReceipt.Subject, Outcome: w.DecisionReceipt.Outcome,
		}
	}
	return e, true
}

func HistoryToolSummary(name, args, output string) string {
	if HistoryToolResultFailed(output) {
		return ""
	}
	a := ParseHistoryToolArgs(args)
	switch name {
	case "write_file":
		if content := HistoryArgString(a, "content"); content != "" {
			return fmt.Sprintf("%d lines", historyLineCount(content))
		}
	case "edit_file":
		oldText := HistoryArgString(a, "old_string")
		newText := HistoryArgString(a, "new_string")
		if oldText != "" || newText != "" {
			return fmt.Sprintf("%d -> %d lines", historyLineCount(oldText), historyLineCount(newText))
		}
	case "multi_edit":
		if edits, ok := a["edits"].([]any); ok && len(edits) > 0 {
			return fmt.Sprintf("%d edits", len(edits))
		}
	}
	if output == "" {
		return ""
	}
	switch name {
	case "read_file":
		if strings.HasPrefix(output, "(empty file)") {
			return "empty file"
		}
		if arrows := strings.Count(output, "→"); arrows > 0 {
			return fmt.Sprintf("%d lines", arrows)
		}
		return fmt.Sprintf("%d lines", historyLineCount(output))
	case "grep":
		return fmt.Sprintf("%d matches", historyNonEmptyLineCount(output))
	case "glob":
		return fmt.Sprintf("%d files", historyNonEmptyLineCount(output))
	case "ls":
		return fmt.Sprintf("%d entries", historyNonEmptyLineCount(output))
	case "web_fetch":
		return ClipSingleLine(strings.SplitN(output, "\n", 2)[0], 80)
	case "bash":
		if strings.TrimSpace(output) == "" {
			return "no output"
		}
		return fmt.Sprintf("%d lines", historyLineCount(output))
	default:
		return ""
	}
}

// historyTodoArgsState retains only the derived todo state needed to render a
// todo_write call. It lets windowed history compute the same result as the
// legacy full conversion while streaming messages in bounded chunks.
type historyTodoArgsState struct {
	successful   map[string]bool
	Out          map[string]string
	todos        []evidence.TodoItem
	latestTodoID string
}

func NewHistoryTodoArgsState(successful map[string]bool) *historyTodoArgsState {
	return &historyTodoArgsState{successful: successful, Out: map[string]string{}}
}

func (state *historyTodoArgsState) Consume(m provider.Message) {
	for _, tc := range m.ToolCalls {
		if tc.ID == "" || !state.successful[tc.ID] {
			continue
		}
		switch tc.Name {
		case "todo_write":
			rec := evidence.ReceiptFromToolCall(tc.Name, json.RawMessage(tc.Arguments), true, true)
			// Task 976: replay ops against the reconstructed base so history
			// renders ops-based writes instead of silently skipping them.
			rec = evidence.ExpandTodoOpsReceipt(rec, state.todos)
			if len(rec.Todos) == 0 {
				continue
			}
			state.todos = evidence.NormalizeSerialTodos(rec.Todos)
			state.latestTodoID = tc.ID
			if args, ok := todoArgsJSON(state.todos); ok {
				state.Out[state.latestTodoID] = args
			}
		case "complete_step":
			if state.latestTodoID == "" || len(state.todos) == 0 {
				continue
			}
			rec := evidence.ReceiptFromToolCall(tc.Name, json.RawMessage(tc.Arguments), true, true)
			match, ok := evidence.MatchStep(rec.Step, state.todos)
			if !ok || !evidence.AdvanceSerialTodo(state.todos, match.Index-1) {
				continue
			}
			if args, ok := todoArgsJSON(state.todos); ok {
				state.Out[state.latestTodoID] = args
			}
		}
	}
}

func SuccessfulHistoryToolCallIDs(msgs []provider.Message) map[string]bool {
	successful := map[string]bool{}
	for _, msg := range msgs {
		if msg.Role != provider.RoleTool || msg.ToolCallID == "" {
			continue
		}
		if !HistoryToolResultFailed(msg.Content) {
			successful[msg.ToolCallID] = true
		}
	}
	return successful
}

func HistoryToolResultFailed(content string) bool {
	content = strings.TrimSpace(content)
	return strings.HasPrefix(content, "error:") ||
		strings.HasPrefix(content, "blocked:") ||
		strings.HasPrefix(content, "Error:") ||
		strings.HasPrefix(content, "[error")
}

func ClipHistoryToolPreview(s string) string {
	if len(s) <= historyToolPreviewLimit {
		return s
	}
	return strings.TrimSpace(ClipStringBytes(s, historyToolPreviewLimit)) + "\n..."
}

// ---- display buffer recv methods ----
func (a *displayTextAccumulator) append(text string) {
	if text == "" {
		return
	}
	a.parts = append(a.parts, text)
	a.size += len(text)
}

func (a *displayTextAccumulator) replace(text string) {
	a.parts = nil
	a.size = 0
	a.append(text)
}

func (a *displayTextAccumulator) hasNonWhitespace() bool {
	for _, part := range a.parts {
		if strings.TrimSpace(part) != "" {
			return true
		}
	}
	return false
}

func (a *displayTextAccumulator) string() string {
	switch len(a.parts) {
	case 0:
		return ""
	case 1:
		return a.parts[0]
	}
	var out strings.Builder
	out.Grow(a.size)
	for _, part := range a.parts {
		out.WriteString(part)
	}
	return out.String()
}

func (m *bufferedHistoryMessage) materialize() HistoryMessage {
	out := m.Message
	if out.Role == "assistant" {
		out.Content = m.content.string()
		out.Reasoning = m.reasoning.string()
	}
	if len(out.MemoryCitations) > 0 {
		out.MemoryCitations = append([]provider.MemoryCitation(nil), out.MemoryCitations...)
	}
	if len(out.ToolCalls) > 0 {
		out.ToolCalls = append([]HistoryToolCall(nil), out.ToolCalls...)
	}
	return out
}

func (b *DisplayTurnBuffer) reset() {
	b.Messages = nil
	b.Tools = nil
	b.Completion = nil
}

func (b *DisplayTurnBuffer) ResultMessages() []HistoryMessage {
	var out []HistoryMessage
	for _, m := range b.Messages {
		if m.Message.Code == "turn_result" {
			out = append(out, m.materialize())
		}
	}
	return out
}

func (b *DisplayTurnBuffer) Materialize() []HistoryMessage {
	if len(b.Messages) == 0 {
		return nil
	}
	out := make([]HistoryMessage, 0, len(b.Messages))
	for _, message := range b.Messages {
		out = append(out, message.materialize())
	}
	return out
}

type TurnTraceSession struct {
	Order   []string // turnId 到达序，旧者先出窗
	ByTurn  map[string]*TurnTraceRecord
	Iostate iostate.Snapshot
}

// TurnTraceHub 是进程级 hub：sessionPath → 累计面。
type TurnTraceHub struct {
	Mu       sync.Mutex
	Sessions map[string]*TurnTraceSession

	// tl1980 metrics 趋势：进程级累计面 + 节流落盘出口（锁同 Mu）。
	trendAcc      TurnTraceTrend
	trendLog      *applog.TrendLog
	trendLastEmit int64
}

func (h *TurnTraceHub) SnapshotForSession(sessionPath string) *turnTraceSnapshotBlock {
	if sessionPath == "" {
		return nil
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	s := h.Sessions[sessionPath]
	if s == nil {
		return nil
	}
	block := &turnTraceSnapshotBlock{Iostate: iostate.CurrentSnapshot()}
	if len(s.Order) == 0 {
		return block
	}
	block.Turns = make([]TurnTraceRecord, 0, len(s.Order))
	for _, id := range s.Order {
		if rec := s.ByTurn[id]; rec != nil {
			block.Turns = append(block.Turns, *rec)
		}
	}
	return block
}

func (s *TabEventSink) SessionGenerationSnapshot() uint64 {
	if s == nil {
		return 0
	}
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.SessionGeneration
}

func (s *TabEventSink) SubmissionIDSnapshot() string {
	if s == nil {
		return ""
	}
	s.Mu.RLock()
	defer s.Mu.RUnlock()
	return s.Turn.submissionID
}

// 任务581: 事发（2026-10-07 11:42-11:43，580 诊断）用户提交在 desktop 受理链
// 某段卡死且全程零日志——turns ledger、会话 WAL、desktop.log 均无痕迹，事后只
// 能圈定区间无法定位段。这里给每条提交链的各段计时：超过 SubmitAdmissionSlowWarn
// 的段留一行 Warn（带 stage 名），把「卡在哪一段」变成下一次事故可以直接读出的
// 答案。纯观测：不改任何受理语义、不加锁、不设超时（有界失败模式是另一个决策）。

// SubmitAdmissionSlowWarn 是单段受理耗时留痕阈值。var 以便测试收窄。
var SubmitAdmissionSlowWarn = 2 * time.Second

func TimedSubmitStage(stage string, fn func()) {
	start := time.Now()
	fn()
	if elapsed := time.Since(start); elapsed >= SubmitAdmissionSlowWarn {
		slog.Warn("desktop: submit admission stage slow", "stage", stage, "ms", elapsed.Milliseconds())
	}
}

func (t *WorkspaceTab) TurnStartedAt() int64 {
	if t == nil {
		return 0
	}
	t.TelemMu.Lock()
	defer t.TelemMu.Unlock()
	return t.UsageTelemetry.TurnStartedAt()
}

// setBinding reroutes the sink while invalidating correlations that were
// created for a different frontend tab.
func (s *TabEventSink) SetBinding(tabID string, host Host, generation ...uint64) {
	s.Mu.Lock()
	previous := s.TabID
	if s.TabID != tabID {
		s.Turn.submissionID = ""
	}
	s.TabID = tabID
	if len(generation) > 0 {
		if s.SessionGeneration != generation[0] {
			s.Turn.submissionID = ""
		}
		s.SessionGeneration = generation[0]
	}
	if host != nil {
		s.Host = host
	}
	s.Mu.Unlock()
	_ = previous
}

func (s *TabEventSink) SetSessionGeneration(generation uint64) {
	if s == nil {
		return
	}
	s.Mu.Lock()
	if s.SessionGeneration != generation {
		s.Turn.submissionID = ""
	}
	s.SessionGeneration = generation
	s.Mu.Unlock()
}

func (s *TabEventSink) SetRuntimeEpoch(epoch string) {
	if s == nil {
		return
	}
	s.Mu.Lock()
	if s.RuntimeEpoch != epoch {
		s.Turn.submissionID = ""
	}
	s.RuntimeEpoch = epoch
	s.Mu.Unlock()
}

func (s *TabEventSink) ClearContext() {
	s.Mu.Lock()
	s.Ctx = nil
	// The #9601 Context-less buffer is the second resting place for the same
	// stale events the runtimeEvents.Clear() below drains: events that arrived
	// in the ctx=nil window sit in pendingRuntimeEvents, and a reused sink's
	// setContext flushes them onto the new Context — the small window of the
	// same #5352 "stale AI output bleeds into the visible session" shape this
	// method exists to prevent. Drop the buffer with the queue.
	s.PendingRuntimeEvents = nil
	s.Turn.submissionID = ""
	s.Mu.Unlock()
	s.RuntimeEvents.Clear()
}

func FirstSubmissionID(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

type CorrelatedWireEventTab struct {
	WireEventTab
	SubmissionID string `json:"submissionId,omitempty"`
}

func ToWireTabWithSubmission(e event.Event, tabID, runtimeEpoch, submissionID string, turnStartedAt int64, sessionGeneration ...uint64) any {
	wire := ToWireTab(e, tabID, runtimeEpoch)
	if len(sessionGeneration) > 0 {
		wire.SessionGeneration = sessionGeneration[0]
	}
	if e.Kind == event.TurnStarted {
		wire.TurnStartedAt = turnStartedAt
	}
	if submissionID == "" {
		return wire
	}
	return CorrelatedWireEventTab{WireEventTab: wire, SubmissionID: submissionID}
}

// ---- topicStatus constants (tl2010d) ----
const (
	TopicStatusThinking            = "thinking"
	TopicStatusStreaming           = "streaming"
	TopicStatusWaitingConfirmation = "waiting_confirmation"
	TopicStatusBackgroundJob       = "background_job"
	TopicStatusPaused              = "paused"
	TopicStatusError               = "error"
	// TopicStatusDivergedRecovery marks a topic holding two or more independent
	// recovery branches. It is informational: the user picks which to keep, so
	// it must not gate archiving the way live runtime states do.
	TopicStatusDivergedRecovery = "diverged_recovery"
)

// ---- runtime events infra (tl2010d) ----
// RuntimeEventLagWarnThreshold bounds how long an event may sit in the async
// emitter queue before the drain loop logs the lag (任务461-P16). A lag here
// means the single webview event channel backed up — every tab's events
// (ask cards included) queue behind it, which is the shared-channel shape
// behind "ask popup late / never". Var so tests can shrink it.
var RuntimeEventLagWarnThreshold = time.Second

// RuntimeEventLagWarnFunc is the lag report hook; production logs, tests
// observe. Swapped as a var alongside the threshold.
var RuntimeEventLagWarnFunc = func(name string, age time.Duration, queued int) {
	slog.Warn("desktop: runtime event lagged in the webview emit queue",
		"event", name, "age_ms", age.Milliseconds(), "queued", queued)
}

// AsyncRuntimeEmitter decouples Wails' runtime event bridge from agent emission.
// wailsruntime.EventsEmit can block when the single webview event channel backs up;
// callers enqueue in-order work and return without holding the agent event lock.
// RuntimeEventsEmitFallback is the emit used when no per-instance override is
// installed. Production keeps the real Wails bridge; the test binary swaps in
// a no-op via TestMain, because Wails EventsEmit log.Fatals outside a running
// Wails app and would kill the whole test process from any code path that
// emits a runtime event with a plain Background Context.
var RuntimeEventsEmitFallback runtimeEventEmitFunc = wailsruntime.EventsEmit

// ObserveBridgeEnqueueSpan 是 bridge-enqueue span 的打点入口：仅认 turn 通道
// 载荷（WireEventTab / CorrelatedWireEventTab），其余 runtime 事件名（InboxChanged
// 等）零开销路过。由 TabEventSink.emitRuntimeEvent 顶部的一行独立调用（只增不改）。
//
// tl2216 G8（观测补洞）: the type assertion used to only match bare WireEventTab,
// but every event inside a submit window is wrapped as CorrelatedWireEventTab
// (ToWireTabWithSubmission) — which is *every normal turn's entire event stream*.
// The bridge-enqueue span was therefore blind to the normal turn shape (the
// turn_ca1a1d77 wire-arrive=4888 vs bridge-enqueue=2429 mismatch in the tl2215
// evidence window). Match the correlated wrapper too (embedding type, so a
// type switch covers both) so the five-station instrumentation actually closes.
func ObserveBridgeEnqueueSpan(payload []any) {
	if len(payload) == 0 {
		return
	}
	var w WireEventTab
	switch p := payload[0].(type) {
	case WireEventTab:
		w = p
	case CorrelatedWireEventTab:
		w = p.WireEventTab
	default:
		return
	}
	if w.TurnID == "" {
		return
	}
	turntrace.Observe(turntrace.BridgeEnqueue, w.TurnID, w.Kind)
}

func WorkspaceGitHasHead(base string) bool {
	return WorkspaceGit("-C", base, "rev-parse", "--verify", "HEAD").Run() == nil
}

func WorkspaceGitDiffOutput(args ...string) ([]byte, bool, error) {
	cmd := WorkspaceGit(args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		return nil, false, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(stdout, WorkspaceChangeDetailLimit+1))
	if readErr != nil {
		_ = stdout.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil, false, readErr
	}
	if len(raw) > WorkspaceChangeDetailLimit {
		_ = stdout.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
		return nil, true, nil
	}
	waitErr := cmd.Wait()
	if waitErr != nil {
		return nil, false, waitErr
	}
	return raw, false, nil
}

func WorkspaceCurrentText(path string) (string, bool, bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return "", false, false, nil
	}
	if err != nil {
		return "", false, false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		return target, true, false, err
	}
	if !info.Mode().IsRegular() {
		return "", true, false, fmt.Errorf("workspace change path %q is not a regular file", path)
	}
	raw, truncated, err := readFileUTF8Limit(path, WorkspaceChangeDetailLimit)
	return string(raw), true, truncated, err
}

func TallyUnifiedPatch(patch string) (added, removed int) {
	inHunk := false
	for line := range strings.SplitSeq(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "@@"):
			inHunk = true
		case strings.HasPrefix(line, "diff --git "):
			inHunk = false
		case inHunk && strings.HasPrefix(line, "+"):
			added++
		case inHunk && strings.HasPrefix(line, "-"):
			removed++
		}
	}
	return added, removed
}

// WorkspaceGit builds a console-hidden git probe. gitcmd supplies the shared
// invocation baseline: CREATE_NO_WINDOW so git's own children inherit the
// invisible console, and the config overrides that keep a probe from spawning a
// background daemon that opens a console of its own (#3906).
func WorkspaceGit(args ...string) *exec.Cmd {
	return workspaceGitCommand(context.Background(), args...)
}

func workspaceGitCommand(ctx context.Context, args ...string) *exec.Cmd {
	return gitcmd.Command(ctx, "", args...)
}

func WorkspaceGitOutputWithTimeout(timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	return workspaceGitCommand(ctx, args...).Output()
}

func NormalizeWorkspaceRelPath(base, path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if filepath.IsAbs(path) {
		if rel, err := filepath.Rel(base, path); err == nil {
			path = rel
		}
	}
	path = filepath.Clean(path)
	if path == "." || path == ".." || strings.HasPrefix(path, ".."+string(filepath.Separator)) {
		return ""
	}
	return filepath.ToSlash(path)
}

func WorkspaceRelPathFromGitPrefix(base, prefix, path string) string {
	path = filepath.ToSlash(strings.TrimSpace(path))
	prefix = filepath.ToSlash(strings.TrimSpace(prefix))
	if path == "" {
		return ""
	}
	if prefix != "" {
		if !strings.HasPrefix(path, prefix) {
			return ""
		}
		path = strings.TrimPrefix(path, prefix)
	}
	return NormalizeWorkspaceRelPath(base, filepath.FromSlash(path))
}

func TopicStatusFromTurnDone(outcome string) (string, bool) {
	switch outcome {
	case event.TurnOutcomeFinalReadiness:
		return TopicStatusAwaitingDelivery, true
	case event.TurnOutcomeRecoveryPaused:
		return TopicStatusPaused, true
	case event.TurnOutcomeIncompleteRead:
		return TopicStatusPaused, true
	case event.TurnOutcomeCompletionUncertain:
		return TopicStatusPaused, true
	default:
		return "", false
	}
}

const TopicStatusAwaitingDelivery = "awaiting_delivery"

const DesktopProjectsFile = "desktop-projects.json"

const (
	TopicTitlesFile        = "desktop-topic-titles.json"
	TopicTitleSourcesFile  = "desktop-topic-title-sources.json"
	TopicCreatedAtsFile    = "desktop-topic-created-at.json"
	TopicAutoTitlesFile    = "desktop-topic-auto-title-meta.json"
	DefaultTopicTitle      = "新的会话"
	DefaultTopicTitleEn    = "New session"
	DefaultTopicTitleZhTW  = "新的會話"
	TopicTitleSourceAuto   = "auto"
	TopicTitleSourceManual = "manual"
)

var (
	AutoTitleIdentityMu   sync.Mutex
	AutoTitleIdentitySeen = map[string]string{}
	AutoTitleDerivations  atomic.Uint64
)

func ReadFileUTF8(path string) ([]byte, error) {
	return fileencoding.ReadFileUTF8(path)
}

// ---- tl2010e 纯助手迁入（main 域共用件导出，独占件自含；拍板①）----

func ParseHistoryToolArgs(args string) map[string]any {
	if args == "" {
		return map[string]any{}
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(args), &out); err != nil {
		return map[string]any{}
	}
	return out
}
func HistoryArgString(args map[string]any, key string) string {
	if v, ok := args[key].(string); ok {
		return v
	}
	return ""
}
func ClipSingleLine(s string, max int) string {
	s = strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
	if len(s) <= max {
		return s
	}
	if max <= 3 {
		return ClipStringBytes(s, max)
	}
	return ClipStringBytes(s, max-3) + "..."
}
func ClipStringBytes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}
func FirstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
func HistoryToolSubject(name, args string) string {
	a := ParseHistoryToolArgs(args)
	// tl1613: the model-filled description wins as the human title; a blank or
	// whitespace-only value never does (trim before the chain so an empty
	// description falls through instead of blanking the subject).
	desc := strings.TrimSpace(HistoryArgString(a, "description"))
	var subject string
	switch name {
	case "bash":
		// The raw command stays in the card's expandable command block
		// (frontend shellCommandOf reads it from args directly). Fall back to
		// the command when the description is absent so old sessions and
		// description-less calls render exactly as before.
		subject = FirstNonEmpty(desc, HistoryArgString(a, "command"))
	case "grep", "glob":
		subject = FirstNonEmpty(desc, HistoryArgString(a, "pattern"), HistoryArgString(a, "path"))
	case "read_file", "edit_file", "write_file", "multi_edit":
		subject = FirstNonEmpty(desc, HistoryArgString(a, "path"), HistoryArgString(a, "file_path"))
	case "web_fetch":
		subject = HistoryArgString(a, "url")
	case "task":
		subject = FirstNonEmpty(HistoryArgString(a, "description"), HistoryArgString(a, "prompt"))
	case "run_skill":
		subject = HistoryArgString(a, "name")
	case "move_file":
		src := HistoryArgString(a, "source_path")
		dst := HistoryArgString(a, "destination_path")
		if src != "" && dst != "" {
			subject = src + " -> " + dst
		} else {
			subject = FirstNonEmpty(src, dst)
		}
	case "remember":
		subject = FirstNonEmpty(HistoryArgString(a, "name"), HistoryArgString(a, "description"))
	case "todo_write", "exit_plan_mode":
		subject = ""
	default:
		subject = FirstNonEmpty(HistoryArgString(a, "path"), HistoryArgString(a, "file_path"))
	}
	return ClipSingleLine(subject, 240)
}
func CloneDecisionReceipt(in *provider.DecisionReceipt) *provider.DecisionReceipt {
	if in == nil {
		return nil
	}
	copy := *in
	return &copy
}

func historyLineCount(s string) int {
	if s == "" {
		return 0
	}
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return 0
	}
	return strings.Count(s, "\n") + 1
}
func historyNonEmptyLineCount(s string) int {
	count := 0
	for line := range strings.SplitSeq(s, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}
func todoArgsJSON(todos []evidence.TodoItem) (string, bool) {
	b, err := json.Marshal(map[string]any{"todos": todos})
	if err != nil {
		return "", false
	}
	return string(b), true
}
func readFileUTF8Limit(path string, limit int64) ([]byte, bool, error) {
	if limit < 0 {
		return nil, false, fmt.Errorf("invalid read limit %d", limit)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(raw)) > limit {
		return nil, true, nil
	}
	decoded := fileencoding.DecodeToUTF8(raw)
	if int64(len(decoded)) > limit {
		return nil, true, nil
	}
	return decoded, false, nil
}
func recordHistoryToolDispatch(buffer *DisplayTurnBuffer, e event.Event) {
	if e.Tool.Partial || strings.TrimSpace(e.Tool.Name) == "" {
		return
	}
	hm := ensureDisplayAssistantForTool(buffer)
	resolvedReadOnly := e.Tool.ReadOnly
	call := HistoryToolCall{
		ID:               e.Tool.ID,
		Name:             e.Tool.Name,
		Arguments:        e.Tool.Args,
		ResolvedName:     e.Tool.ResolvedName,
		CapabilityID:     e.Tool.CapabilityID,
		ResolvedReadOnly: &resolvedReadOnly,
		Subject:          HistoryToolSubject(e.Tool.Name, e.Tool.Args),
		Summary:          HistoryToolSummary(e.Tool.Name, e.Tool.Args, ""),
		Diff:             e.Tool.Diff,
		Added:            e.Tool.Added,
		Removed:          e.Tool.Removed,
	}
	replaced := false
	if call.ID != "" {
		for i := range hm.Message.ToolCalls {
			if hm.Message.ToolCalls[i].ID == call.ID {
				hm.Message.ToolCalls[i] = call
				replaced = true
				break
			}
		}
		if buffer.Tools == nil {
			buffer.Tools = map[string]string{}
		}
		buffer.Tools[call.ID] = call.Name
	}
	if !replaced {
		hm.Message.ToolCalls = append(hm.Message.ToolCalls, call)
	}
}

const historyToolPreviewLimit = 2_000

const WorkspaceChangeDetailLimit = 2 * 1024 * 1024

// ---- tl2010e B批：纯方法迁入导出（display/turn 状态面）----

func (t *WorkspaceTab) DisplayBufferState() *TabDisplayState {
	t.DisplayStateMu.Lock()
	defer t.DisplayStateMu.Unlock()
	if t.DisplayState == nil {
		t.DisplayState = &TabDisplayState{}
	}
	return t.DisplayState
}
func (t *WorkspaceTab) AdoptDisplayState(state *TabDisplayState) {
	if t == nil || state == nil {
		return
	}
	t.DisplayStateMu.Lock()
	t.DisplayState = state
	t.DisplayStateMu.Unlock()
}
func (t *WorkspaceTab) RecordDisplayEvent(e event.Event) {
	state := t.DisplayBufferState()
	state.Mu.Lock()
	defer state.Mu.Unlock()
	buffer := &state.executor
	if strings.TrimSpace(e.Source) == event.UsageSourcePlanner {
		buffer = &state.planner
	}
	RecordHistoryDisplayEvent(buffer, e)
}
func (t *WorkspaceTab) ResetDisplayTurn() {
	state := t.DisplayBufferState()
	state.Mu.Lock()
	if len(state.planner.Messages) == 0 {
		state.planner.Tools = nil
	}
	if len(state.executor.Messages) == 0 {
		state.executor.Tools = nil
	}
	state.Mu.Unlock()
}
func (t *WorkspaceTab) TakeDisplayTurn(cancelled bool) []HistoryMessage {
	state := t.DisplayBufferState()
	state.Mu.Lock()
	defer state.Mu.Unlock()
	out := state.planner.Materialize()
	if !cancelled {
		out = append(out, state.executor.ResultMessages()...)
	}
	if cancelled {
		out = append(out, state.executor.Materialize()...)
		if len(out) > 0 {
			out = append(out, HistoryMessage{
				Role:    "notice",
				Level:   "info",
				Code:    event.NoticeCodeCancelledTurn,
				Content: "This turn was interrupted. Partial output is kept for reference; only completed tool pairs and a bounded recovery summary enter the next model turn. Inspect the workspace before continuing or reverting changes.",
			})
		}
	}
	state.planner.reset()
	state.executor.reset()
	return out
}
func (t *WorkspaceTab) RecordTurnStarted(now int64) int64 {
	t.TelemMu.Lock()
	defer t.TelemMu.Unlock()
	return t.UsageTelemetry.BeginTurn(now)
}

// ---- telemetry/display method family reverted (tl2010e round2) ----
func (t *WorkspaceTab) RecordTurnDone(now int64) {
	t.TelemMu.Lock()
	t.UsageTelemetry.EndTurn(now)
	t.TelemMu.Unlock()
}
func (s *TabEventSink) ResetDisplayTurn() {
	tab, _ := s.EventTabAndController()
	if tab != nil {
		tab.ResetDisplayTurn()
	}
}
func (s *TabEventSink) RecordDisplay(e event.Event) {
	tab, _ := s.EventTabAndController()
	if tab != nil {
		tab.RecordDisplayEvent(e)
	}
}

// MarkTurnInFlight sets turn.inFlight under the sink lock (tl2010e: Emit 降级
// main 后经此原语维护 turn 状态面).
func (s *TabEventSink) MarkTurnInFlight() {
	if s == nil {
		return
	}
	s.Mu.Lock()
	s.Turn.inFlight = true
	s.Mu.Unlock()
}

// ResetTurnState clears the turn submission state under the sink lock.
func (s *TabEventSink) ResetTurnState() {
	if s == nil {
		return
	}
	s.Mu.Lock()
	s.Turn = turnSubmissionState{}
	s.Mu.Unlock()
}

// ---- tl2010e B批：Emit 回迁（event.Sink 接口实现必须在类型上；域兄弟经钩子字段）----

func (s *TabEventSink) Emit(e event.Event) {
	// Typed-nil sinks can appear as non-nil event.Sink interfaces when a tab
	// controller is built before the tab sink binding is installed.
	if s == nil {
		return
	}
	if e.Kind == event.TurnStarted {
		s.MarkTurnInFlight()
	}
	tabID, host := s.Binding()
	var turnStartedAt int64
	if host != nil {
		if e.Kind == event.TurnDone {
			// Keep the legacy completion as a cheap missed-event safety net. The
			// hub owns the actual resource invalidation and coalesces this probe.
			host.ReconcileWorkspaceForTab(tabID)
		}
		// Task 557: foreground sub-agents cannot outlive their parent turn, so
		// the turn boundary is the authoritative count-reset — TurnDone clears
		// normally (interrupted and abnormally ended turns included), and
		// TurnStarted clears defensively so residue from a turn whose TurnDone
		// was lost can never leak into the new turn's count.
		if e.Kind == event.TurnStarted || e.Kind == event.TurnDone {
			host.ClearForegroundSubagents(tabID)
		}
		// tl1447: 子代理活跃性——进度管道的每个事件（带 SubagentRef 的
		// ToolProgress）刷新前台登记行的 lastActivity，运行行静默时长由此
		// 可判（越阈值=心跳警示徽章）。仅刷新既有行：无主 ref 是 no-op，
		// 本钩子永远不凭活动事件造行。
		if e.Kind == event.ToolProgress && e.Tool.SubagentRef != "" {
			host.NoteSubagentActivity(tabID, e.Tool.SubagentRef)
		}
		switch e.Kind {
		case event.TurnStarted:
			s.ResetDisplayTurn()
			turnStartedAt = s.HookRecordTurnStarted()
		case event.Usage:
			s.HookRecordUsageTelemetry(e)
		case event.TurnDone:
			s.HookRecordTurnDone()
		}
		if e.Kind == event.TurnDone {
			s.RecordDisplay(e)
			s.HookFlushDisplay(e.TurnID, e.Cancelled)
		}
		// 任务731: the abnormal-stop auto-resume watchdog consumes the same
		// in-process turn plane (signal matrix in autopilot_resume.go). The
		// tap only classifies and schedules — real work runs on the
		// watchdog's own timer goroutine, never on the Emit path.
		switch e.Kind {
		case event.TurnStarted:
			host.ObserveAutopilotResumeTurnStarted(tabID)
		case event.TurnDone:
			host.ObserveAutopilotResumeTurnDone(tabID, e)
		}
		// tl2136：决策模式压缩后重注入钩子（RearmDecisionPatternsForTab）已
		// 拆——块在 system prompt 尾部恒注入，压缩后 memoryReload 重组时从
		// 固化文件现读现拼，桌面事件面不再承担注入职责。
		// tl1979: turn 关闭时收 Go 侧 span 摘要进 telemetry 累计面（独立
		// 打点行，不改变任何既有判定）。
		host.NoteGoTurnTrace(tabID, e)
		host.ObserveMetrics(tabID, e)
	}
	s.EmitRuntimeEvent(appruntime.EventChannel, ToWireTabWithSubmission(e, tabID, s.RuntimeEpochSnapshot(), s.SubmissionIDSnapshot(), turnStartedAt, s.SessionGenerationSnapshot()))
	if e.Kind == event.AskRequest && host != nil {
		// 任务991: the panel wire event above already reached every tab's
		// reducer; this second hop is only the UI hint for the case the
		// reducer cannot act on — the ask landed on a background tab, so the
		// panel is mounted where the user cannot see or touch it.
		host.NoteBackgroundAskToast(tabID, e, func(_ context.Context, name string, payload ...any) { s.EmitRuntimeEvent(name, payload...) })
	}
	if h := s.TakeoverMirror.Load(); h != nil {
		h.Mirror.ForwardEvent(e)
	}
	if host != nil {
		if status, update := TopicActivityStatusFromEvent(e); update {
			changed := host.SetTabActivityStatus(tabID, status)
			if changed || IsBackgroundJobLifecycleNotice(e) {
				// Runtime status is an in-memory projection, not catalog metadata.
				// Publish it directly so a turn never fans out into one catalog read
				// per expanded project folder.
				host.EmitProjectTreeRuntimeChangedWithLegacy()
			}
		}
	}
	// Record read_file successes in the tab's telemetry.
	if e.Kind == event.ToolResult && e.Tool.Name == "read_file" && e.Tool.Err == "" {
		s.HookRecordReadTelemetry(e)
	}
	if host != nil && e.Kind != event.TurnDone {
		s.RecordDisplay(e)
	}
	// Persist after each turn so a force-kill loses at most the in-flight prompt.
	if e.Kind == event.TurnDone && host != nil {
		host.ScheduleTabSnapshot(tabID)
	}
	// Forward event to bot channels when a bot forwarder is attached.
	// Read the sink under the read lock so SetBotSink can safely swap it
	// from another goroutine.
	bs, botSinkGen := s.BotSinkSnapshot()
	if bs != nil {
		bs.Emit(e)
		// Detach the forwarder after TurnDone so subsequent turns on the
		// same tab do not keep pushing to bot channels.
		if e.Kind == event.TurnDone {
			s.ClearBotSink(botSinkGen)
		}
	}
	// Unlike the transient botSink above, the bridge observes every tab for
	// its whole lifetime (god view: /desktop status, watch subscriptions,
	// remote approvals). observe only does in-memory bookkeeping and queueing.
	if host != nil {
		if bb := host.BotBridge(); bb != nil {
			bb.Observe(tabID, e)
		}
	}
	if e.Kind == event.TurnDone {
		s.ResetTurnState()
	}
}

// qualityFloorSafe reads the recorded floor; nil-safe for lookups.
func (t *WorkspaceTab) QualityFloorSafe() string {
	if t == nil {
		return ""
	}
	return t.QualityFloor
}

func (t *WorkspaceTab) ReplaceTelemetry(snapshot TabTelemetrySnapshot, sessionKey string) {
	if t == nil {
		return
	}
	t.TelemMu.Lock()
	t.ReadTelemetry = append([]ReadFileRecord(nil), snapshot.ReadFiles...)
	t.UsageTelemetry = CloneSessionUsageStats(snapshot.Usage)
	t.RuntimeCostDisplayCurrency = ""
	t.RuntimeCostQuote = nil
	t.RuntimeCostGeneration++
	t.TelemetrySessionKey = sessionKey
	t.TelemMu.Unlock()
}

// selectDisplayCurrency rebinds occurrence-time valuations without repricing.
func (t *WorkspaceTab) SelectDisplayCurrency(display string) bool {
	if t == nil {
		return false
	}
	t.TelemMu.Lock()
	defer t.TelemMu.Unlock()
	display = billing.NormalizeCurrency(display)
	t.RuntimeCostDisplayCurrency = ""
	t.RuntimeCostQuote = nil
	t.RuntimeCostGeneration++
	if t.UsageTelemetry.CostLedger == nil || len(t.UsageTelemetry.CostLedger.Entries) == 0 {
		if t.UsageTelemetry.SessionCost <= 0 {
			return true
		}
		occurred := time.Now().UTC()
		quote := billing.MigrateLegacyUsage(billing.LegacyUsageRecord{
			SessionCost:     t.UsageTelemetry.SessionCost,
			SessionCurrency: t.UsageTelemetry.SessionCurrency,
			EndedAt:         occurred,
		})
		t.UsageTelemetry.CostLedger = billing.NewLedger()
		t.UsageTelemetry.CostLedger.Add(quote, billing.UsageTokens{
			PromptTokens:     t.UsageTelemetry.PromptTokens,
			CompletionTokens: t.UsageTelemetry.CompletionTokens,
		}, occurred)
	}
	total := t.UsageTelemetry.CostLedger.SelectDisplay(display)
	t.UsageTelemetry.SessionCostQuote = &total
	t.UsageTelemetry.SessionCostComplete = total.Complete
	RebindSourcesFromLedger(&t.UsageTelemetry, display)
	if total.Selected == nil {
		// tl1379: only true anomalies land here now; keep accrued amounts and
		// let SessionCostComplete=false drive the「不可估算」rendering.
		t.UsageTelemetry.SessionCostComplete = false
		return true
	}
	t.UsageTelemetry.SessionCost = total.Selected.Float64()
	t.UsageTelemetry.SessionCurrency = total.LegacyCurrencyCode()
	t.UsageTelemetry.SessionCostUsd = t.UsageTelemetry.SessionCost
	return true
}

// selectRuntimeDisplayCurrency applies an automatic wallet hint only to the
// live tab/session. It never mutates the persisted telemetry or configuration.
func (t *WorkspaceTab) SelectRuntimeDisplayCurrency(display string) bool {
	if t == nil {
		return false
	}
	t.TelemMu.Lock()
	defer t.TelemMu.Unlock()
	return t.SelectRuntimeDisplayCurrencyLocked(display)
}

// selectRuntimeDisplayCurrencyAtGeneration applies an asynchronous wallet
// hint only if the tab/session display binding is still the one that started
// the balance request.
func (t *WorkspaceTab) SelectRuntimeDisplayCurrencyAtGeneration(display string, generation uint64) bool {
	if t == nil {
		return false
	}
	t.TelemMu.Lock()
	defer t.TelemMu.Unlock()
	if t.RuntimeCostGeneration != generation {
		return false
	}
	return t.SelectRuntimeDisplayCurrencyLocked(display)
}

func (t *WorkspaceTab) SelectRuntimeDisplayCurrencyLocked(display string) bool {
	display = billing.NormalizeCurrency(display)
	t.RuntimeCostDisplayCurrency = display
	t.RuntimeCostQuote = nil
	if t.UsageTelemetry.CostLedger != nil && len(t.UsageTelemetry.CostLedger.Entries) > 0 {
		total := t.UsageTelemetry.CostLedger.SelectDisplay(display)
		t.RuntimeCostQuote = &total
		return true
	}
	if t.UsageTelemetry.SessionCost > 0 {
		quote := billing.MigrateLegacyUsage(billing.LegacyUsageRecord{
			SessionCost:     t.UsageTelemetry.SessionCost,
			SessionCurrency: t.UsageTelemetry.SessionCurrency,
			EndedAt:         time.Now().UTC(),
		})
		total := billing.AggregateQuotes([]billing.CostQuote{quote}, display)
		t.RuntimeCostQuote = &total
	}
	return true
}

func (t *WorkspaceTab) RuntimeDisplayGeneration() uint64 {
	if t == nil {
		return 0
	}
	t.TelemMu.Lock()
	defer t.TelemMu.Unlock()
	return t.RuntimeCostGeneration
}

func (t *WorkspaceTab) ClearRuntimeDisplayCurrency() {
	if t == nil {
		return
	}
	t.TelemMu.Lock()
	t.RuntimeCostDisplayCurrency = ""
	t.RuntimeCostQuote = nil
	t.RuntimeCostGeneration++
	t.TelemMu.Unlock()
}

// repriceUsage preserves the legacy call shape as a display-only rebind.
func (t *WorkspaceTab) RepriceUsage(pricingBySource map[string]*provider.Pricing) bool {
	_ = pricingBySource
	display := ""
	if t != nil {
		display = billing.NormalizeCurrency(t.UsageTelemetry.SessionCurrency)
	}
	return t.SelectDisplayCurrency(display)
}

func (s *TopicSummary) DisplayTurns() int {
	if s.AdoptedRecoveryTurns > s.Turns {
		return s.AdoptedRecoveryTurns
	}
	return s.Turns
}

// ---- reverted (tl2010e converge) ----
// normalizedRuntime reads live Controller state only after the App snapshot has
// released a.Mu. Rebuild callers hold turnStartMu while invoking it, so all
// three axes and the legacy Goal fallback describe one admitted runtime state.
func (s TabRuntimeSnapshot) NormalizedRuntime() NormalizedTabRuntime {
	plan := TabModeHasPlan(NormalizeTabMode(s.Mode))
	approvalMode := NormalizeToolApprovalMode(s.ToolApprovalMode)
	goal := strings.TrimSpace(s.Goal)
	goalStatus := control.GoalStatusStopped
	if goal != "" {
		goalStatus = control.GoalStatusRunning
	}
	if s.Ctrl != nil {
		plan = s.Ctrl.PlanMode()
		approvalMode = NormalizeToolApprovalMode(s.Ctrl.ToolApprovalMode())
		goal = strings.TrimSpace(s.Ctrl.Goal())
		goalStatus = s.Ctrl.GoalStatus()
	}

	qualityFloor := s.QualityFloor
	if qualityFloor == "" {
		qualityFloor = TabQualityFloor(s.WorkspaceRoot, "")
	}
	rt := NormalizedTabRuntime{
		CollaborationMode: "normal",
		ToolApprovalMode:  approvalMode,
		TokenMode:         boot.NormalizeTokenMode(s.TokenMode),
		QualityFloor:      qualityFloor,
	}
	switch {
	case plan:
		rt.CollaborationMode = "plan"
	case goal != "" && goalStatus == control.GoalStatusRunning:
		rt.CollaborationMode = "goal"
		rt.LegacyGoal = goal
	}
	return rt
}

func (h *TurnTraceHub) sessionLocked(sessionPath string) *TurnTraceSession {
	s := h.Sessions[sessionPath]
	if s == nil {
		s = &TurnTraceSession{ByTurn: map[string]*TurnTraceRecord{}}
		h.Sessions[sessionPath] = s
	}
	return s
}

// noteGoSummary 并入 Go 侧摘要（TurnDone 时调用）；锁等待计数随快照随带。
func (h *TurnTraceHub) NoteGoSummary(sessionPath string, sum turntrace.Summary) {
	if sessionPath == "" || sum.TurnID == "" {
		return
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	s := h.sessionLocked(sessionPath)
	rec := s.ByTurn[sum.TurnID]
	if rec == nil {
		rec = &TurnTraceRecord{TurnID: sum.TurnID}
		s.ByTurn[sum.TurnID] = rec
		s.Order = append(s.Order, sum.TurnID)
		for len(s.Order) > MaxTraceTurnsPerSession {
			delete(s.ByTurn, s.Order[0])
			s.Order = s.Order[1:]
		}
	}
	// tl1980 趋势累计：每回合的 Go 摘要恰计一次（重复 TurnDone 双落形态
	// 不重复计——tl1979r2 判例），随后按节流落一行趋势快照。
	if !rec.GoCounted {
		rec.GoCounted = true
		h.noteTrendGoLocked(sum)
		h.maybeEmitTrendRowLocked()
	}
	rec.WireDeltas = sum.WireDeltas
	rec.BridgeDeltas = sum.BridgeDeltas
	rec.WireBeginMs = sum.WireBeginMs
	rec.WireLastMs = sum.WireLastMs
	rec.GapBuckets = sum.GapBuckets
	rec.BridgeBeginMs = sum.BridgeBeginMs
	rec.BridgeLastMs = sum.BridgeLastMs
	s.Iostate = iostate.CurrentSnapshot()
}

// noteFrontendMetrics 并入前端三 stage 计数（feature=turn-metrics 回传行）。
func (h *TurnTraceHub) NoteFrontendMetrics(sessionPath string, rec TurnTraceRecord) {
	if sessionPath == "" || rec.TurnID == "" {
		return
	}
	h.Mu.Lock()
	defer h.Mu.Unlock()
	s := h.sessionLocked(sessionPath)
	cur := s.ByTurn[rec.TurnID]
	if cur == nil {
		cur = &TurnTraceRecord{TurnID: rec.TurnID}
		s.ByTurn[rec.TurnID] = cur
		s.Order = append(s.Order, rec.TurnID)
		for len(s.Order) > MaxTraceTurnsPerSession {
			delete(s.ByTurn, s.Order[0])
			s.Order = s.Order[1:]
		}
	}
	cur.SubDeltas += rec.SubDeltas
	cur.CommitDeltas += rec.CommitDeltas
	cur.FlushCount += rec.FlushCount
	cur.FenceDrops += rec.FenceDrops
	cur.ReplaySkips += rec.ReplaySkips
	// tl1980 趋势累计：随回传行累加（与记录并入同语义），并尝试落一行
	// 趋势快照（节流内为空转；让前端晚到的计数不必等下一回合才可见）。
	h.noteTrendFrontendLocked(rec)
	h.maybeEmitTrendRowLocked()
}

// tabQualityFloor 迁入（纯函数，QualityFloorSafe 依赖）
func TabQualityFloor(workspaceRoot string, siblingExplicit string) string {
	if worktree.IsManagedPath(workspaceRoot, config.DeliveryWorktreeDir()) {
		return ""
	}
	if strings.TrimSpace(siblingExplicit) == control.QualityFloorDelivery {
		return control.QualityFloorDelivery
	}
	return control.QualityFloorStandard
}

const MaxTraceTurnsPerSession = 32

// RuntimeStateChanged 迁入（回调走 Host）
func (s *TabEventSink) RuntimeStateChanged(snapshot event.RuntimeStateSnapshot) {
	id, host := s.Binding()
	if host == nil {
		return
	}
	tab := host.TabByEventSinkID(id)
	if tab == nil || tab.Ctrl == nil {
		return
	}
	// 任务510: 落后修订/换纪元的事件曾在此被静默丢弃——若最新状态从未推给前端，
	// turn 开始态就只能等周期 sync 兜底（用户实测约 40s 才恢复，期间 composer 处于
	// unknown 降级态、停止按钮整个消失）。改为统一补发当前投影：
	// emitProjectTreeRuntimeChangedWithLegacy 重新采样控制器现状，事件本身过期与
	// 否不影响投影正确性；投影内容不变时后端 revision 不前移、前端 reducer 判
	// duplicate 不通知，重复事件不会形成风暴。上游合并器（event.coalescer）已把
	// 高频状态事件收敛过一轮，此处不再有额外放大。
	host.EmitProjectTreeRuntimeChangedWithLegacy()
}

// EventMirror is the sink-facing slice of the session-takeover frame mirror
// (main-side takeoverMirror implements it). tl2010e 接口反转：类型与全部域方法
// 留 main，sink 只经此接口转发事件。
type EventMirror interface {
	ForwardEvent(e event.Event)
}

// EventMirrorHolder 让 atomic.Pointer 持有接口值（atomic.Pointer 需具体指针类型）。
type EventMirrorHolder struct {
	Mirror EventMirror
}

// NewTabEventSink is the main-side constructor (tl2010e：字段经构造器注入，
// main 不再直接组合字面量；钩子在 main 侧 newTabSink 追加接线)。
func NewTabEventSink(tabID string, host Host, ctx context.Context) *TabEventSink {
	s := &TabEventSink{TabID: tabID, Host: host, Ctx: ctx}
	return s
}

// CloneHistoryMessages 深拷贝消息切片（MemoryCitations/ToolCalls 逐项复制）。
// tl2011 S2：sessions.go 基座簇迁 internal/desktop/session 后双方共用本件
// （main 侧 cloneHistoryMessages 为委托壳，session 包直调）；迁移前语义逐字保留。
func CloneHistoryMessages(in []HistoryMessage) []HistoryMessage {
	if len(in) == 0 {
		return nil
	}
	out := make([]HistoryMessage, len(in))
	copy(out, in)
	for i := range out {
		if len(in[i].MemoryCitations) > 0 {
			out[i].MemoryCitations = append([]provider.MemoryCitation(nil), in[i].MemoryCitations...)
		}
		if len(in[i].ToolCalls) > 0 {
			out[i].ToolCalls = append([]HistoryToolCall(nil), in[i].ToolCalls...)
		}
	}
	return out
}
