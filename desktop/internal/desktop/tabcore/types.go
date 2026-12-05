// Code moved verbatim from package main tabs.go (tl2010d 原子相 stage1).
// Fields/idents referenced from main are exported by the converge loop.
package tabcore

import (
	"maps"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/turnevent"
	"reasonix/internal/iostate"
	"reasonix/internal/remote/bootstrap"

	"reasonix/desktop/internal/desktop/appstate"
	"reasonix/desktop/internal/desktop/appruntime"
	"reasonix/internal/billing"
	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/evidence"
	"reasonix/internal/eventwire"
	"reasonix/internal/provider"
)


// ---- tl2010d stage1: moved from tabs.go ----

const displayPersistRetryLimit = 4

// tabDisplayState follows one live runtime across visible, detached, and
// reattached WorkspaceTab wrappers. Keeping one shared state pointer closes the
// handoff window where an event already routed to the old wrapper could append
// after a clone copied its buffers.
type tabDisplayState struct {
	mu             sync.Mutex
	planner        displayTurnBuffer
	executor       displayTurnBuffer
	pendingWrites  []*pendingDisplayWrite
	persistRunning bool
}

type pendingDisplayWrite struct {
	dir         string
	sessionPath string
	userContent string
	messages    []HistoryMessage
	persist     func(string, string, string, []HistoryMessage) error
	onPersisted func()
	onRetry     func()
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
	topicTitleSource  string // auto or manual; controls localization at API boundaries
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
	restoredMissingPath string
	ReadOnly            bool                     // true for external channel transcripts opened for browsing
	Takeover            struct{ Spectator bool } // handoff state grouped by its cross-runtime lifetime
	Ctrl                control.SessionAPI       // nil while booting / on error
	Label               string                   // model label (for the tab badge)
	Ready               bool                     // true once boot.Build completes
	StartupErr          string                   // build error, surfaced to the frontend
	StartupErrLeaseHeld bool                     // true when StartupErr can be retried after a session lease releases
	modelApplication    tabModelApplicationState // guarded by App.mu; never persisted
	runtimeID           string                   // process-local SessionRuntime registry identity
	sessionLease        *agent.SessionLease
	sessionLeaseMu      sync.Mutex
	takeoverWatchStop   chan struct{}
	sessionLeaseKey     atomic.Pointer[string] // lock-free mirror; updated with sessionLease under sessionLeaseMu
	sink                *tabEventSink          // routes events with this tab's ID
	buildCancel         context.CancelFunc     // cancels in-flight boot for tabs removed before Ready
	buildGeneration     uint64                 // identifies the current in-flight build
	// buildDone is closed exactly once when the build that owns buildDoneGen
	// terminates (success, failure, or superseded abandon). Topic-activation
	// completions wait on it to learn that the controller build finished
	// without polling. Guarded by App.mu alongside buildGeneration; always
	// nil-ed after close so a replacement build can install a fresh channel.
	buildDone    chan struct{}
	buildDoneGen uint64
	removed      bool       // set when the visible tab is pruned/closed before build completes
	reconcileMu  sync.Mutex // serializes stale controller workspace repair for this tab
	turnStartMu  sync.Mutex // serializes foreground turn admission for this tab
	// reconcileMemo is the task-639 fingerprint (tab_reconcile_memo.go),
	// task 691 extended to every reconcileTabWithPinnedSessionMeta caller:
	// when it matches the live inputs the reconcile is skipped and its stored
	// (path, ok) outcome served. Guarded by App.mu; never persisted.
	reconcileMemo tabReconcileMemo

	ActivityStatus string // transient project-tree status for the in-flight turn

	saveMu       sync.Mutex
	saving       bool
	saveAgain    bool
	saveFailures int
	// lastAutosaveWarnAt debounces the user-facing autosave-failure notice:
	// a persistently failing disk (AV hold, full volume) otherwise emits a
	// chat warning for every completed turn. Logs are never debounced.
	lastAutosaveWarnAt time.Time

	// closing is set under saveMu when the tab is being torn down. Once set,
	// tabSnapshotLoop stops taking new snapshot work and CloseTab waits on
	// saveCond until any in-flight snapshot finishes - so no background
	// snapshot can write a session file back to disk after CloseTab returns.
	// Without this, deleting a just-closed session races that write and the
	// session "resurrects" (#4384).
	closing  bool
	saveCond *sync.Cond

	// readTelemetry tracks files read during this tab's session.
	readTelemetry  []ReadFileRecord
	usageTelemetry SessionUsageStats
	// runtimeCostQuote is an automatic wallet-currency hint for the live tab.
	// It is deliberately outside usageTelemetry so it cannot be persisted into
	// telemetry/history or become configuration. Guarded by telemMu.
	runtimeCostDisplayCurrency string
	runtimeCostQuote           *billing.CostQuote
	runtimeCostGeneration      uint64 // invalidates stale wallet responses
	// telemetrySessionKey is the sessionRuntimeKey the telemetry above belongs
	// to. Controller-side session rotations (typed /new, bot /reset) bypass the
	// App bindings, so telemetry writers and readers re-key through
	// syncTelemetryToSession before trusting the in-memory totals — otherwise a
	// previous session's cost keeps accumulating under the new session and gets
	// persisted into its sidecar (#5850).
	telemetrySessionKey string
	telemMu             sync.Mutex

	// Display-only output belongs to the live runtime, not a particular visible
	// tab wrapper. detach/reattach paths share this state before rebinding the
	// event sink so output cannot fall into a discarded wrapper.
	displayStateMu sync.Mutex
	displayState   *tabDisplayState

	model            string // active model ref (for meta)
	effort           *string
	qualityFloor     string // standard|delivery; see desktop/quality_floor.go
	mode             string // "normal" | "plan" | "yolo" | "plan-yolo"; yolo/full access is runtime-only
	goal             string
	toolApprovalMode string
	// Autopilot runs this tab unattended (task 49): the goal machine bounds it by
	// wall clock and the reviewer answers approval prompts nobody is there for.
	autopilot              bool
	autopilotMaxRuntime    time.Duration
	autopilotApprovalGrace time.Duration
	// Task 477: the experimental ask-timeout sub-option this tab runs with —
	// the switch plus its wait, fixed at toggle/creation time like the triple
	// above so a rebuild cannot silently change the run's semantics.
	autopilotAskTimeoutEnabled bool
	autopilotAskWait           time.Duration
	// Task 544: the experimental ask auto-continue sub-option this tab runs
	// with, fixed at toggle/creation time for the same reason.
	autopilotAskAutoContinue bool
	// 任务 801（Phase 3）：决策模式块待注入标记——切到 autopilot 时置位，
	// 下一条用户消息注入后清除；autopilot 下压缩成功完成后重新置位（重注入，
	// 修订五③）。atomic：submit 路径（turnStartMu）与切档路径（App.mu）无共
	// 享锁，注入幂等，极端竞态下多/少一次无害（方案文档明示重复注入无害）。
	decisionPatternsPending atomic.Bool
	disabledMCP             map[string]ServerView
	mcpOrder                []string
	lastBuildResult         *boot.BuildResult // incremental extension reload

	PinnedFiles              []string
	pendingLegacyPinnedFiles []string // round-tripped until the session sidecar publishes
	pinnedFilesMu            sync.RWMutex

	// metaExtras caches the expensive MetaForTab fields (git branch, image
	// input capability) computed off the request path by
	// refreshTabMetaExtras. Lock-free reads keep MetaForTab synchronous and
	// cheap; refresh dedup goes through metaExtrasRefreshing.
	metaExtras           atomic.Pointer[tabMetaExtras]
	metaExtrasRefreshing atomic.Bool
}

type tabTelemetrySnapshot struct {
	Version   int                       `json:"version"`
	ReadFiles []ReadFileRecord  `json:"readFiles"`
	Usage     SessionUsageStats `json:"usage"`
	// Trace 是 tl1979 的 turn 观测块（bounded 32 回合计数 + iostate 进程级
	// 累计）；可选且 omitempty——旧文件/旧读端零影响，Version 维持 3。
	Trace *turnTraceSnapshotBlock `json:"turnTrace,omitempty"`
}

func cloneStringPtr(v *string) *string {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

func cloneServerViewMap(in map[string]ServerView) map[string]ServerView {
	out := make(map[string]ServerView, len(in))
	for name, view := range in {
		view.EnvKeys = append([]string(nil), view.EnvKeys...)
		view.HeaderKeys = append([]string(nil), view.HeaderKeys...)
		out[name] = view
	}
	return out
}

func (t *WorkspaceTab) currentSessionPath() string {
	if t == nil {
		return ""
	}
	tabPath := strings.TrimSpace(t.SessionPath)
	// Recovery handoff is two-phase: the desktop callback acquires the new
	// lease and updates SessionPath before Controller commits its own path. The
	// lease-backed tab path is authoritative during that window; otherwise a
	// concurrent, newer tab-layout save can overwrite the recovery anchor with
	// the controller's old path. Outside a handoff, keep the controller-first
	// behavior so an unleased/stale tab field cannot mask the live runtime.
	if tabPath != "" && sessionRuntimeKey(tabPath) == t.sessionLeaseRuntimeKey() {
		return tabPath
	}
	if t.Ctrl != nil {
		if path := strings.TrimSpace(t.Ctrl.SessionPath()); path != "" {
			return path
		}
	}
	return tabPath
}

func (t *WorkspaceTab) hasActiveRuntimeWork() bool {
	if t == nil || t.Ctrl == nil {
		return false
	}
	status := t.Ctrl.RuntimeStatus()
	return status.Running || status.PendingPrompt || status.BackgroundJobs > 0
}

// sessionRuntimeKey is the comparison/map key for "same session" checks. It
// layers agent.CanonicalSessionPath on top of the desktop path normalization
// so the key matches the form held by session leases (lowercased on Windows).
// Comparing a lease's Path() against a raw tab path without this fold made
// every rebuild on Windows look like a foreign holder (self-lock, #5999).
// Keys are identities only — never use them as display or file paths.
func sessionRuntimeKey(path string) string {
	return agent.CanonicalSessionPath(canonicalTabSessionPath(path))
}

func (t *WorkspaceTab) ensureSessionLease(path string) error {
	if t == nil || t.ReadOnly {
		return nil
	}
	key := sessionRuntimeKey(path)
	if key == "" {
		return nil
	}
	t.sessionLeaseMu.Lock()
	if t.sessionLease != nil && sessionRuntimeKey(t.sessionLease.Path()) == key {
		t.storeSessionLeaseRuntimeKey(key)
		t.sessionLeaseMu.Unlock()
		return nil
	}
	lease, err := agent.TryAcquireSessionLease(key)
	if err != nil {
		t.sessionLeaseMu.Unlock()
		return err
	}
	// tl1392 boot re-acquire diagnosis: a REAL acquire here means this tab
	// just took the cross-process lock (a fresh bind — restore after restart,
	// session switch, failed-lease rebuild). Leases reconfirmed on the same
	// key never reach the acquire, so the line stays rare and greppable; it
	// pairs with the acp session/load line to answer "who re-locked this
	// session after the restart" from desktop.log alone.
	slog.Info("desktop: session lease acquired on tab bind",
		"session_base", filepath.Base(key))
	if hook := sessionLeaseAcquireHookForTest; hook != nil {
		hook()
	}
	old := t.sessionLease
	t.sessionLease = lease
	t.storeSessionLeaseRuntimeKey(key)
	t.sessionLeaseMu.Unlock()
	if old != nil {
		old.Release()
	}
	return nil
}

func (t *WorkspaceTab) releaseSessionLease() {
	if t == nil {
		return
	}
	t.sessionLeaseMu.Lock()
	lease := t.sessionLease
	t.sessionLease = nil
	t.storeSessionLeaseRuntimeKey("")
	t.sessionLeaseMu.Unlock()
	if lease != nil {
		lease.Release()
	}
}

// takeSessionLease removes and returns the tab's current lease WITHOUT
// releasing it, so ownership can transfer to another holder. All access to
// t.sessionLease must go through sessionLeaseMu; never read or assign the
// field directly outside these helpers.
func (t *WorkspaceTab) takeSessionLease() *agent.SessionLease {
	if t == nil {
		return nil
	}
	t.sessionLeaseMu.Lock()
	lease := t.sessionLease
	t.sessionLease = nil
	t.storeSessionLeaseRuntimeKey("")
	t.sessionLeaseMu.Unlock()
	return lease
}

// adoptSessionLease installs lease as the tab's session lease, releasing any
// previously held lease unless it is the very same lease. A nil tab releases
// the lease immediately so ownership is never dropped on the floor.
func (t *WorkspaceTab) adoptSessionLease(lease *agent.SessionLease) {
	if t == nil {
		if lease != nil {
			lease.Release()
		}
		return
	}
	t.sessionLeaseMu.Lock()
	old := t.sessionLease
	t.sessionLease = lease
	key := ""
	if lease != nil {
		key = sessionRuntimeKey(lease.Path())
	}
	t.storeSessionLeaseRuntimeKey(key)
	t.sessionLeaseMu.Unlock()
	if lease != nil {
		t.startTakeoverRequestWatcher(key)
	} else {
		t.stopTakeoverRequestWatcher()
	}
	if old != nil && old != lease {
		old.Release()
	}
}

func (t *WorkspaceTab) storeSessionLeaseRuntimeKey(key string) {
	if t == nil || key == "" {
		if t != nil {
			t.sessionLeaseKey.Store(nil)
		}
		t.stopTakeoverRequestWatcher()
		// Task 485: every lease mutation funnels through here, so the leak
		// sweeper's tracker converges at the same point. Callers hold
		// sessionLeaseMu (see syncSessionLeaseTracker's contract).
		syncSessionLeaseTracker(t, key)
		return
	}
	// Single convergence point: every lease path (acquire, handoff, swap,
	// adopt, deferred rebuild) funnels through here, so the takeover watcher
	// always tracks whichever session lease the tab currently holds.
	t.startTakeoverRequestWatcher(key)
	stored := key
	t.sessionLeaseKey.Store(&stored)
	syncSessionLeaseTracker(t, key)
}

// sessionLeaseRuntimeKey reports the runtime key of the currently held lease,
// or "" when no lease is held. The mirror is lock-free so callers holding
// App.mu never wait on a concurrent lease acquisition (whose test hook and
// platform file operations run under sessionLeaseMu).
func (t *WorkspaceTab) sessionLeaseRuntimeKey() string {
	if t == nil {
		return ""
	}
	key := t.sessionLeaseKey.Load()
	if key == nil {
		return ""
	}
	return *key
}

// releaseSessionLeaseForKey releases the tab's lease only when it is bound to
// key. Superseded builds clean up with this instead of releaseSessionLease:
// on a removed tab the keys match and the lease is released as before, but
// when a session rebind superseded the build, the rebind's replacement build
// holds a lease for a *different* session key (rebind early-returns on equal
// keys), and releasing that here would strip the live session's protection.
func (t *WorkspaceTab) releaseSessionLeaseForKey(key string) {
	if t == nil || key == "" {
		return
	}
	t.sessionLeaseMu.Lock()
	lease := t.sessionLease
	if lease == nil || sessionRuntimeKey(lease.Path()) != key {
		t.sessionLeaseMu.Unlock()
		return
	}
	t.sessionLease = nil
	t.storeSessionLeaseRuntimeKey("")
	t.sessionLeaseMu.Unlock()
	lease.Release()
}

func detachedRuntimeTabID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "detached_" + hex.EncodeToString(sum[:8])
}

// cloneDetachedRuntimeTab copies a running tab's runtime state into a fresh
// detached tab. Callers must hold a.mu: the copied fields (Ctrl, Ready,
// ActivityStatus, disabledMCP, ...) are written under a.mu by bound methods
// and the event sink, and the disabledMCP map read would otherwise race those
// writers. The session lease is transferred separately by the caller through
// the sessionLeaseMu helpers. key is the runtime identity (map key / tab id
// hash); path is the real session path — keys are case-folded on Windows and
// must not leak into SessionPath, which is displayed and persisted.
func cloneDetachedRuntimeTab(tab *WorkspaceTab, key, path string) *WorkspaceTab {
	if tab == nil {
		return nil
	}
	tab.telemMu.Lock()
	readTelemetry := append([]ReadFileRecord(nil), tab.readTelemetry...)
	usageTelemetry := CloneSessionUsageStats(tab.usageTelemetry)
	telemetrySessionKey := tab.telemetrySessionKey
	tab.telemMu.Unlock()
	pinnedFiles, pendingLegacyPinnedFiles := tab.pinnedFilesState()

	return &WorkspaceTab{
		ID:                       detachedRuntimeTabID(key),
		Scope:                    tab.Scope,
		WorkspaceRoot:            tab.WorkspaceRoot,
		SharedHostKey:            tab.SharedHostKey,
		TopicID:                  tab.TopicID,
		TopicTitle:               tab.TopicTitle,
		topicTitleSource:         tab.topicTitleSource,
		SessionPath:              canonicalTabSessionPath(path),
		Ctrl:                     tab.Ctrl,
		Label:                    tab.Label,
		Ready:                    tab.Ready,
		StartupErr:               tab.StartupErr,
		StartupErrLeaseHeld:      tab.StartupErrLeaseHeld,
		modelApplication:         tab.modelApplication,
		lastBuildResult:          tab.lastBuildResult,
		runtimeID:                tab.runtimeID,
		sink:                     tab.sink,
		ActivityStatus:           tab.ActivityStatus,
		readTelemetry:            readTelemetry,
		usageTelemetry:           usageTelemetry,
		telemetrySessionKey:      telemetrySessionKey,
		displayState:             tab.displayBufferState(),
		model:                    tab.model,
		effort:                   cloneStringPtr(tab.effort),
		qualityFloor:             tab.qualityFloor,
		mode:                     tab.mode,
		goal:                     tab.goal,
		toolApprovalMode:         tab.toolApprovalMode,
		disabledMCP:              cloneServerViewMap(tab.disabledMCP),
		mcpOrder:                 append([]string(nil), tab.mcpOrder...),
		PinnedFiles:              pinnedFiles,
		pendingLegacyPinnedFiles: pendingLegacyPinnedFiles,
	}
}


func (t *WorkspaceTab) recordReadFile(rec ReadFileRecord) {
	t.telemMu.Lock()
	t.readTelemetry = append(t.readTelemetry, rec)
	t.telemMu.Unlock()
}

func (t *WorkspaceTab) recordTurnDone(now int64) {
	t.telemMu.Lock()
	t.usageTelemetry.EndTurn(now)
	t.telemMu.Unlock()
}

// contextTelemetryFromUsage returns the latest-attempt context shape for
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

func (t *WorkspaceTab) recordUsage(e event.Event) {
	if e.Usage == nil {
		return
	}
	u := e.Usage
	source := strings.TrimSpace(e.UsageSource)
	if source == "" {
		source = event.UsageSourceExecutor
	}
	t.telemMu.Lock()
	t.usageTelemetry.PromptTokens += u.PromptTokens
	t.usageTelemetry.CompletionTokens += u.CompletionTokens
	t.usageTelemetry.TotalTokens += u.TotalTokens
	t.usageTelemetry.ReasoningTokens += u.ReasoningTokens
	cacheHitTokens, cacheMissTokens := t.usageTelemetry.CacheTokenDelta(source, u, e.SessionHit, e.SessionMiss)
	t.usageTelemetry.CacheHitTokens += cacheHitTokens
	t.usageTelemetry.CacheMissTokens += cacheMissTokens
	t.usageTelemetry.CacheWriteTokens += u.CacheWriteTokens
	t.usageTelemetry.CacheWriteBilledTokens += u.CacheWriteBilledTokens
	t.usageTelemetry.Estimated = t.usageTelemetry.Estimated || u.Estimated
	requestCount := u.RequestCount
	if requestCount <= 0 {
		requestCount = 1
	}
	t.usageTelemetry.RequestCount += requestCount
	if source == event.UsageSourceExecutor {
		// Persist the latest-attempt context shape for rebind fallback — never
		// the multi-attempt billable aggregate (PromptTokens/CompletionTokens
		// after stream recovery). ContextSnapshot semantics are latest
		// prompt+completion; Context* fields carry that shape.
		prompt, completion, reasoning, hit, miss := contextTelemetryFromUsage(u, cacheHitTokens, cacheMissTokens)
		t.usageTelemetry.LastUsedTokens = prompt + completion
		t.usageTelemetry.LastPromptTokens = prompt
		t.usageTelemetry.LastCompletionTokens = completion
		t.usageTelemetry.LastReasoningTokens = reasoning
		t.usageTelemetry.LastCacheHitTokens = hit
		t.usageTelemetry.LastCacheMissTokens = miss
		t.usageTelemetry.LastEstimated = u.Estimated
	}
	if t.usageTelemetry.Sources == nil {
		t.usageTelemetry.Sources = map[string]UsageSourceStats{}
	}
	src := t.usageTelemetry.Sources[source]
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
		if t.usageTelemetry.CostLedger == nil {
			t.usageTelemetry.CostLedger = billing.NewLedger()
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
		t.usageTelemetry.CostLedger.Add(*q, tokens, time.Now().UTC())
		persistedDisplay := billing.NormalizeCurrency(t.usageTelemetry.SessionCurrency)
		if persistedDisplay == "" && q.Selected != nil {
			persistedDisplay = billing.NormalizeCurrency(q.Selected.Currency)
		}
		if persistedDisplay == "" {
			persistedDisplay = billing.NormalizeCurrency(q.Original.Currency)
		}
		display := billing.NormalizeCurrency(t.runtimeCostDisplayCurrency)
		if display == "" {
			display = persistedDisplay
		}
		total := t.usageTelemetry.CostLedger.Total(display)
		if t.runtimeCostDisplayCurrency != "" {
			t.runtimeCostQuote = &total
		} else {
			t.usageTelemetry.SessionCostQuote = &total
			t.usageTelemetry.SessionCostComplete = total.Complete
		}
		if total.Selected != nil {
			if t.runtimeCostDisplayCurrency == "" {
				t.usageTelemetry.SessionCost = total.Selected.Float64()
				t.usageTelemetry.SessionCurrency = total.LegacyCurrencyCode()
				t.usageTelemetry.SessionCostUsd = t.usageTelemetry.SessionCost
			}
		} else {
			// tl1379: zero-priced (partial_priced) totals arrive here with
			// Selected set, so this branch now only fires for true anomalies
			// (unrecoverable records). Keep the last-known amounts — wiping
			// them would erase accrued history — and mark the quote incomplete
			// so surfaces render「不可估算」instead of a stale number.
			if t.runtimeCostDisplayCurrency == "" {
				t.usageTelemetry.SessionCostComplete = false
			}
		}
		t.usageTelemetry.Sources[source] = src
		// tl1922 (Cost-B): derive per-source cost stats from CostLedger via
		// EntriesBySource() instead of raw float64 addition + currency symbol.
		RebindSourcesFromLedger(&t.usageTelemetry, persistedDisplay)
	} else {
		t.usageTelemetry.Sources[source] = src
	}
	t.telemMu.Unlock()
}

func (t *WorkspaceTab) telemetrySnapshot() tabTelemetrySnapshot {
	t.telemMu.Lock()
	defer t.telemMu.Unlock()
	records := make([]ReadFileRecord, len(t.readTelemetry))
	copy(records, t.readTelemetry)
	usage := t.usageTelemetry
	now := time.Now().UnixMilli()

	if len(t.usageTelemetry.Sources) > 0 {
		usage.Sources = make(map[string]UsageSourceStats, len(t.usageTelemetry.Sources))
		maps.Copy(usage.Sources, t.usageTelemetry.Sources)
	}
	usage.FoldVolatileForSnapshot(now)
	// tl1979: turn 观测块（幂等快照，不消耗 hub 记录）。
	return tabTelemetrySnapshot{Version: 3, ReadFiles: records, Usage: usage, Trace: appTurnTraceHub.snapshotForSession(t.currentSessionPath())}
}

// displayTelemetrySnapshot overlays the live wallet hint onto a copy used by
// UI reads. The persisted snapshot remains the occurrence-time/original view.
func (t *WorkspaceTab) displayTelemetrySnapshot() tabTelemetrySnapshot {
	snapshot := t.telemetrySnapshot()
	t.telemMu.Lock()
	quote := t.runtimeCostQuote
	runtimeDisplay := t.runtimeCostDisplayCurrency
	t.telemMu.Unlock()
	if quote == nil {
		return snapshot
	}
	snapshot.Usage.SessionCostQuote = quote
	snapshot.Usage.SessionCostComplete = quote.Complete
	if quote.Selected != nil {
		snapshot.Usage.SessionCost = quote.Selected.Float64()
		snapshot.Usage.SessionCurrency = quote.LegacyCurrencyCode()
		snapshot.Usage.SessionCostUsd = snapshot.Usage.SessionCost
	} else {
		// tl1379: true anomalies keep the last-known amounts instead of wiping
		// them; SessionCostComplete=false drives the「不可估算」rendering.
		snapshot.Usage.SessionCostComplete = false
	}
	// tl1922 (Cost-B): rebind per-source stats on the display copy so wallet
	// hints keep Sources strictly consistent with the top-line session total
	// without mutating persisted telemetry.
	RebindSourcesFromLedger(&snapshot.Usage, runtimeDisplay)
	return snapshot
}

func (t *WorkspaceTab) resetTelemetry(sessionPath string) {
	t.telemMu.Lock()
	t.readTelemetry = nil
	t.usageTelemetry = SessionUsageStats{}
	t.runtimeCostDisplayCurrency = ""
	t.runtimeCostQuote = nil
	t.runtimeCostGeneration++
	t.telemetrySessionKey = sessionRuntimeKey(sessionPath)
	t.telemMu.Unlock()
}

// syncTelemetryToSession keys the in-memory telemetry to the runtime's current
// session. When the runtime rotated to a different session underneath the tab
// (typed /new routes through Controller.Submit and never reaches App.NewSession),
// the previous session's totals must not bleed into the new one: swap in the
// new session's persisted sidecar, or start from zero when none exists. The
// sidecar is rewritten on every recorded event, so a reload never loses more
// than the sub-second in-memory delta of an in-flight record.
func (t *WorkspaceTab) syncTelemetryToSession(sessionPath string) {
	key := sessionRuntimeKey(sessionPath)
	if key == "" {
		return
	}
	t.telemMu.Lock()
	same := t.telemetrySessionKey == key
	t.telemMu.Unlock()
	if same {
		return
	}
	// File I/O stays outside telemMu; re-check the key after reacquiring in
	// case a concurrent sync or reset re-keyed the tab first.
	snapshot := loadTelemetry(sessionPath + ".telemetry.json")
	t.telemMu.Lock()
	if t.telemetrySessionKey != key {
		t.readTelemetry = snapshot.ReadFiles
		t.usageTelemetry = snapshot.Usage
		t.runtimeCostDisplayCurrency = ""
		t.runtimeCostQuote = nil
		t.runtimeCostGeneration++
		t.telemetrySessionKey = key
	}
	t.telemMu.Unlock()
}

func (t *WorkspaceTab) resetDisplayTurn() {
	state := t.displayBufferState()
	state.mu.Lock()
	if len(state.planner.messages) == 0 {
		state.planner.tools = nil
	}
	if len(state.executor.messages) == 0 {
		state.executor.tools = nil
	}
	state.mu.Unlock()
}

func (t *WorkspaceTab) recordDisplayEvent(e event.Event) {
	state := t.displayBufferState()
	state.mu.Lock()
	defer state.mu.Unlock()
	buffer := &state.executor
	if strings.TrimSpace(e.Source) == event.UsageSourcePlanner {
		buffer = &state.planner
	}
	recordHistoryDisplayEvent(buffer, e)
}

func (t *WorkspaceTab) displayBufferState() *tabDisplayState {
	t.displayStateMu.Lock()
	defer t.displayStateMu.Unlock()
	if t.displayState == nil {
		t.displayState = &tabDisplayState{}
	}
	return t.displayState
}

func (t *WorkspaceTab) adoptDisplayState(state *tabDisplayState) {
	if t == nil || state == nil {
		return
	}
	t.displayStateMu.Lock()
	t.displayState = state
	t.displayStateMu.Unlock()
}

func recoverPendingTurnProjections(tab *WorkspaceTab, ctrl control.SessionAPI) {
	if tab == nil || ctrl == nil {
		return
	}
	projectionCtrl, ok := ctrl.(interface {
		PendingTurnProjections() []turnevent.PendingProjection
		AcknowledgeTurnProjection(string) error
	})
	if !ok {
		return
	}
	pending := projectionCtrl.PendingTurnProjections()
	if len(pending) == 0 {
		return
	}
	users := make([]string, 0)
	for _, message := range ctrl.History() {
		if agent.IsUserAuthoredTurnMessage(message) {
			if text := strings.TrimSpace(agent.UserMessageText(message)); text != "" {
				users = append(users, text)
			}
		}
	}
	firstUser := len(users) - len(pending)
	for i, projection := range pending {
		messages := displayMessagesFromProjection(projection)
		if len(messages) == 0 {
			if err := projectionCtrl.AcknowledgeTurnProjection(projection.TurnID); err != nil {
				slog.Warn("desktop: acknowledge empty recovered projection", "err", err)
			}
			continue
		}
		userIndex := firstUser + i
		if userIndex < 0 || userIndex >= len(users) {
			slog.Warn("desktop: retain unacknowledged projection without matching user turn")
			continue
		}
		turnID := projection.TurnID
		persistOrEnqueueDisplayWrite(tab.displayBufferState(), &pendingDisplayWrite{
			dir: controllerSessionDir(ctrl), sessionPath: ctrl.SessionPath(), userContent: users[userIndex], messages: messages,
			persist: func(dir, sessionPath, userContent string, messages []HistoryMessage) error {
				return recordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent, messages)
			},
			onPersisted: func() {
				if err := projectionCtrl.AcknowledgeTurnProjection(turnID); err != nil {
					slog.Warn("desktop: acknowledge recovered turn projection", "err", err)
				}
			},
			onRetry: func() {
				if observer, ok := ctrl.(interface{ ObserveTurnProjectionRetry() }); ok {
					observer.ObserveTurnProjectionRetry()
				}
			},
		})
	}
}

func ensureDisplayAssistant(buffer *displayTurnBuffer) *bufferedHistoryMessage {
	if n := len(buffer.messages); n > 0 && buffer.messages[n-1].message.Role == "assistant" {
		return buffer.messages[n-1]
	}
	message := &bufferedHistoryMessage{message: HistoryMessage{Role: "assistant"}}
	buffer.messages = append(buffer.messages, message)
	return message
}

func ensureDisplayAssistantForTool(buffer *displayTurnBuffer) *bufferedHistoryMessage {
	if n := len(buffer.messages); n > 0 && buffer.messages[n-1].message.Role == "assistant" && !buffer.messages[n-1].content.hasNonWhitespace() {
		return buffer.messages[n-1]
	}
	message := &bufferedHistoryMessage{message: HistoryMessage{Role: "assistant"}}
	buffer.messages = append(buffer.messages, message)
	return message
}

func updateBufferedHistoryToolCallSummary(messages []*bufferedHistoryMessage, callID, output string) {
	if callID == "" {
		return
	}
	for _, v := range slices.Backward(messages) {
		for j := range v.message.ToolCalls {
			call := &v.message.ToolCalls[j]
			if call.ID != callID {
				continue
			}
			if call.Summary == "" {
				call.Summary = historyToolSummary(call.Name, call.Arguments, output)
			}
			return
		}
	}
}

func plannerToolResultDisplay(content string, failed bool) (display, errPreview string) {
	if strings.TrimSpace(content) == "" {
		return "", ""
	}
	if failed || historyToolResultFailed(content) {
		display = clipHistoryToolPreview(strings.TrimSpace(content))
		return display, display
	}
	return "", ""
}

func (t *WorkspaceTab) takeDisplayTurn(cancelled bool) []HistoryMessage {
	state := t.displayBufferState()
	state.mu.Lock()
	defer state.mu.Unlock()
	out := state.planner.materialize()
	if !cancelled {
		out = append(out, state.executor.resultMessages()...)
	}
	if cancelled {
		out = append(out, state.executor.materialize()...)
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

func enqueuePendingDisplayWrite(state *tabDisplayState, write *pendingDisplayWrite) {
	if state == nil || write == nil || write.persist == nil {
		return
	}
	state.mu.Lock()
	state.pendingWrites = append(state.pendingWrites, write)
	if state.persistRunning {
		state.mu.Unlock()
		return
	}
	state.persistRunning = true
	state.mu.Unlock()
	go retryPendingDisplayWrites(state)
}

func persistOrEnqueueDisplayWrite(state *tabDisplayState, write *pendingDisplayWrite) bool {
	if state == nil || write == nil || write.persist == nil {
		return true
	}
	state.mu.Lock()
	hasPending := len(state.pendingWrites) > 0
	state.mu.Unlock()
	if hasPending {
		enqueuePendingDisplayWrite(state, write)
		return false
	}
	if err := write.persist(write.dir, write.sessionPath, write.userContent, write.messages); err != nil {
		slog.Warn("desktop: persist display-only turn history; queued for retry", "err", err)
		if write.onRetry != nil {
			write.onRetry()
		}
		enqueuePendingDisplayWrite(state, write)
		return false
	}
	if write.onPersisted != nil {
		write.onPersisted()
	}
	return true
}

func retryPendingDisplayWrites(state *tabDisplayState) {
	failures := 0
	for {
		state.mu.Lock()
		if len(state.pendingWrites) == 0 {
			state.persistRunning = false
			state.mu.Unlock()
			return
		}
		write := state.pendingWrites[0]
		state.mu.Unlock()

		if failures > 0 {
			time.Sleep(time.Duration(failures*failures) * 50 * time.Millisecond)
		}
		if err := write.persist(write.dir, write.sessionPath, write.userContent, write.messages); err != nil {
			if write.onRetry != nil {
				write.onRetry()
			}
			failures++
			if failures < displayPersistRetryLimit {
				continue
			}
			state.mu.Lock()
			state.persistRunning = false
			state.mu.Unlock()
			slog.Warn("desktop: display-only turn history remains pending after retries", "err", err)
			return
		}

		state.mu.Lock()
		if len(state.pendingWrites) > 0 && state.pendingWrites[0] == write {
			state.pendingWrites[0] = nil
			state.pendingWrites = state.pendingWrites[1:]
		}
		state.mu.Unlock()
		if write.onPersisted != nil {
			write.onPersisted()
		}
		failures = 0
	}
}

// tabEventSink wraps a parent event.Sink and prepends a tabId to every wire
// event so the frontend can route it to the correct tab's reducer.
//
// tabID and app are rebound while the controller keeps emitting when a running
// session is detached to the background or reattached to another tab, so they
// live under mu like ctx does (a bare field write would data-race Emit). Read
// them via binding(), write via setBinding().
type tabEventSink struct {
	tabID             string
	host              Host
	mu                sync.RWMutex
	ctx               context.Context
	runtimeEpoch      string
	sessionGeneration uint64 // source session binding generation
	runtimeEvents     asyncRuntimeEmitter
	botSink           event.Sink // optional: when set, events are also forwarded here
	botSinkGen        uint64
	turn              turnSubmissionState // stays reserved through the end of TurnDone fan-out
	// #9601: runtime events emitted while ctx is still nil (a tab sink is
	// created before setContext installs the wails context) were previously
	// dropped by emitRuntimeEvent, but the same Emit still set the
	// awaiting_delivery badge via setTabActivityStatus — leaving a "badge yes,
	// frame no" state. Buffer these envelopes here and flush on setContext so
	// the frontend never misses a turn_done it already accounted for.
	pendingRuntimeEvents []runtimeEventEnvelope
	// takeoverMirror, when set, forwards every event to the serve that used to
	// own this session so the remote tab keeps rendering after a local
	// takeover. Atomic so Emit reads it without the sink lock.
	takeoverMirror atomic.Pointer[takeoverMirror]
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
	RearmDecisionPatternsForTab(tabID string, e event.Event)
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

// setTakeoverMirror installs (or clears) the session-takeover frame mirror.
func (s *tabEventSink) setTakeoverMirror(m *takeoverMirror) {
	if s == nil {
		return
	}
	s.takeoverMirror.Store(m)
}

type closeableEventSink interface {
	Close()
}

// binding snapshots the sink's current tab routing under the sink lock.
func (s *tabEventSink) binding() (string, Host) {
	if s == nil {
		return "", nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.tabID, s.host
}

func (s *tabEventSink) runtimeEpochSnapshot() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.runtimeEpoch
}

func (s *tabEventSink) Emit(e event.Event) {
	// Typed-nil sinks can appear as non-nil event.Sink interfaces when a tab
	// controller is built before the tab sink binding is installed.
	if s == nil {
		return
	}
	if e.Kind == event.TurnStarted {
		s.mu.Lock()
		s.turn.inFlight = true
		s.mu.Unlock()
	}
	tabID, app := s.binding()
	var turnStartedAt int64
	if app != nil {
		if e.Kind == event.TurnDone {
			// Keep the legacy completion as a cheap missed-event safety net. The
			// hub owns the actual resource invalidation and coalesces this probe.
			app.ReconcileWorkspaceForTab(tabID)
		}
		// Task 557: foreground sub-agents cannot outlive their parent turn, so
		// the turn boundary is the authoritative count-reset — TurnDone clears
		// normally (interrupted and abnormally ended turns included), and
		// TurnStarted clears defensively so residue from a turn whose TurnDone
		// was lost can never leak into the new turn's count.
		if e.Kind == event.TurnStarted || e.Kind == event.TurnDone {
			app.ClearForegroundSubagents(tabID)
		}
		// tl1447: 子代理活跃性——进度管道的每个事件（带 SubagentRef 的
		// ToolProgress）刷新前台登记行的 lastActivity，运行行静默时长由此
		// 可判（越阈值=心跳警示徽章）。仅刷新既有行：无主 ref 是 no-op，
		// 本钩子永远不凭活动事件造行。
		if e.Kind == event.ToolProgress && e.Tool.SubagentRef != "" {
			app.NoteSubagentActivity(tabID, e.Tool.SubagentRef)
		}
		switch e.Kind {
		case event.TurnStarted:
			s.resetDisplayTurn()
			turnStartedAt = s.recordTurnStarted()
		case event.Usage:
			s.recordUsageTelemetry(e)
		case event.TurnDone:
			s.recordTurnDone()
		}
		if e.Kind == event.TurnDone {
			s.recordDisplay(e)
			s.flushDisplay(e.TurnID, e.Cancelled)
		}
		// 任务731: the abnormal-stop auto-resume watchdog consumes the same
		// in-process turn plane (signal matrix in autopilot_resume.go). The
		// tap only classifies and schedules — real work runs on the
		// watchdog's own timer goroutine, never on the Emit path.
		switch e.Kind {
		case event.TurnStarted:
			app.ObserveAutopilotResumeTurnStarted(tabID)
		case event.TurnDone:
			app.ObserveAutopilotResumeTurnDone(tabID, e)
		}
		// 任务 801（Phase 3）：autopilot 下压缩成功完成后重新置位决策模式注
		// 入标记，下一条消息经同一条提交路径重注入（修订五③）。 aborted pass
		// （空 Summary）不重注入——旧上下文未折叠，已注入块仍在历史中。
		app.RearmDecisionPatternsForTab(tabID, e)
		// tl1979: turn 关闭时收 Go 侧 span 摘要进 telemetry 累计面（独立
		// 打点行，不改变任何既有判定）。
		app.NoteGoTurnTrace(tabID, e)
		app.ObserveMetrics(tabID, e)
	}
	s.emitRuntimeEvent(appruntime.EventChannel, toWireTabWithSubmission(e, tabID, s.runtimeEpochSnapshot(), s.submissionIDSnapshot(), turnStartedAt, s.sessionGenerationSnapshot()))
	if e.Kind == event.AskRequest && app != nil {
		// 任务991: the panel wire event above already reached every tab's
		// reducer; this second hop is only the UI hint for the case the
		// reducer cannot act on — the ask landed on a background tab, so the
		// panel is mounted where the user cannot see or touch it.
		app.NoteBackgroundAskToast(tabID, e, func(_ context.Context, name string, payload ...any) { s.emitRuntimeEvent(name, payload...) })
	}
	if m := s.takeoverMirror.Load(); m != nil {
		m.forwardEvent(e)
	}
	if app != nil {
		if status, update := topicActivityStatusFromEvent(e); update {
			changed := app.SetTabActivityStatus(tabID, status)
			if changed || isBackgroundJobLifecycleNotice(e) {
				// Runtime status is an in-memory projection, not catalog metadata.
				// Publish it directly so a turn never fans out into one catalog read
				// per expanded project folder.
				app.EmitProjectTreeRuntimeChangedWithLegacy()
			}
		}
	}
	// Record read_file successes in the tab's telemetry.
	if e.Kind == event.ToolResult && e.Tool.Name == "read_file" && e.Tool.Err == "" {
		s.recordReadTelemetry(e)
	}
	if app != nil && e.Kind != event.TurnDone {
		s.recordDisplay(e)
	}
	// Persist after each turn so a force-kill loses at most the in-flight prompt.
	if e.Kind == event.TurnDone && app != nil {
		app.ScheduleTabSnapshot(tabID)
	}
	// Forward event to bot channels when a bot forwarder is attached.
	// Read the sink under the read lock so SetBotSink can safely swap it
	// from another goroutine.
	bs, botSinkGen := s.botSinkSnapshot()
	if bs != nil {
		bs.Emit(e)
		// Detach the forwarder after TurnDone so subsequent turns on the
		// same tab do not keep pushing to bot channels.
		if e.Kind == event.TurnDone {
			s.clearBotSink(botSinkGen)
		}
	}
	// Unlike the transient botSink above, the bridge observes every tab for
	// its whole lifetime (god view: /desktop status, watch subscriptions,
	// remote approvals). observe only does in-memory bookkeeping and queueing.
	if app != nil {
		if bb := app.BotBridge(); bb != nil {
			bb.Observe(tabID, e)
		}
	}
	if e.Kind == event.TurnDone {
		s.mu.Lock()
		s.turn = turnSubmissionState{}
		s.mu.Unlock()
	}
}

// SetBotSink atomically sets or clears the bot event forwarder on this sink.
// It is safe to call concurrently with Emit.
func (s *tabEventSink) SetBotSink(sink event.Sink) uint64 {
	s.mu.Lock()
	old := s.botSink
	s.botSink = sink
	s.botSinkGen++
	generation := s.botSinkGen
	s.mu.Unlock()
	if old != nil && old != sink {
		if closer, ok := old.(closeableEventSink); ok {
			closer.Close()
		}
	}
	return generation
}

func (s *tabEventSink) botSinkSnapshot() (event.Sink, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.botSink, s.botSinkGen
}

// clearBotSink clears only the forwarder generation observed by the finishing
// turn. A delayed TurnDone must not detach a replacement installed meanwhile.
func (s *tabEventSink) clearBotSink(generation uint64) {
	s.mu.Lock()
	if s.botSinkGen != generation {
		s.mu.Unlock()
		return
	}
	old := s.botSink
	s.botSink = nil
	s.botSinkGen++
	s.mu.Unlock()
	if closer, ok := old.(closeableEventSink); ok {
		closer.Close()
	}
}

// tryBeginTurn reserves the tab until its TurnDone has finished fan-out. The
// controller clears RuntimeStatus().Running before it emits TurnDone, so the
// controller status alone leaves a window where a new turn can inherit the old
// turn's forwarder or have its replacement cleared by the old completion.
func (s *tabEventSink) tryBeginTurn(submissionID ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.turn.inFlight {
		return false
	}
	s.turn = turnSubmissionState{inFlight: true, submissionID: firstSubmissionID(submissionID)}
	return true
}

func (s *tabEventSink) cancelTurnStart() {
	s.mu.Lock()
	s.turn = turnSubmissionState{}
	s.mu.Unlock()
}

// clearInFlightIfHeld releases a held turn reservation and reports whether it
// did, returning the reserved submissionID for observability (任务922, 886
// 机制①). Distinct from cancelTurnStart, which clears unconditionally: the
// residue self-heal must log only when it actually found and removed a
// stranded reservation.
func (s *tabEventSink) clearInFlightIfHeld() (bool, string) {
	if s == nil {
		return false, ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.turn.inFlight {
		return false, ""
	}
	submissionID := s.turn.submissionID
	s.turn = turnSubmissionState{}
	return true, submissionID
}

// clearStaleTurnReservation (任务922, 886 机制① 接续协议) releases a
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
func clearStaleTurnReservation(ctrl control.SessionAPI, sink *tabEventSink, tabID string) {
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

func (s *tabEventSink) setContext(ctx context.Context) {
	s.mu.Lock()
	s.ctx = ctx
	pending := s.pendingRuntimeEvents
	s.pendingRuntimeEvents = nil
	s.mu.Unlock()
	// Flush any envelopes buffered while ctx was nil (#9601). Fill each with
	// the freshly-installed wails ctx; emit outside the sink lock so the async
	// emitter can enqueue without re-entering s.mu.
	for i := range pending {
		pending[i].ctx = ctx
	}
	for _, env := range pending {
		s.runtimeEvents.Emit(env.ctx, env.name, env.payload...)
	}
}

func (s *tabEventSink) context() context.Context {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.ctx
}

func (s *tabEventSink) emitRuntimeEvent(name string, payload ...any) {
	if s == nil {
		return
	}
	// tl1979: bridge-enqueue span（wire 桥入队边界，tl1970 盲区一侧）——独立
	// 打点行，非 turn 通道载荷零开销路过。
	observeBridgeEnqueueSpan(payload)
	ctx := s.context()
	if ctx == nil {
		// #9601: buffer until setContext installs the ctx instead of silently
		// dropping — the same Emit already recorded the awaiting_delivery badge.
		// ctx is left nil here and filled in at flush time with the real wails
		// context passed to setContext, so runtime.EventsEmit always gets a
		// valid context that can address the webview.
		env := runtimeEventEnvelope{
			name:    name,
			payload: append([]any(nil), payload...),
			at:      time.Now(),
		}
		s.mu.Lock()
		s.pendingRuntimeEvents = append(s.pendingRuntimeEvents, env)
		s.mu.Unlock()
		return
	}
	s.runtimeEvents.Emit(ctx, name, payload...)
}

type runtimeEventEmitFunc func(context.Context, string, ...any)

type runtimeEventEnvelope struct {
	ctx     context.Context
	name    string
	payload []any
	// at stamps the enqueue (or #9601 buffer) time so the drain loop can
	// report queue lag — 任务461-P16: the backend half of the ask-delivery
	// latency trail (emit log → queue → webview post).
	at time.Time
}

type asyncRuntimeEmitter struct {
	mu                     sync.Mutex
	emit                   runtimeEventEmitFunc
	queue                  []runtimeEventEnvelope
	head                   int
	running                bool
	configWarningsRevision atomic.Uint64
}

func (e *asyncRuntimeEmitter) Emit(ctx context.Context, name string, payload ...any) {
	if ctx == nil {
		return
	}
	item := runtimeEventEnvelope{
		ctx:     ctx,
		name:    name,
		payload: append([]any(nil), payload...),
		at:      time.Now(),
	}
	e.mu.Lock()
	e.queue = append(e.queue, item)
	if !e.running {
		e.running = true
		go e.run()
	}
	e.mu.Unlock()
}

func (e *asyncRuntimeEmitter) Clear() {
	e.mu.Lock()
	clear(e.queue)
	e.queue = nil
	e.head = 0
	e.mu.Unlock()
}

func (e *asyncRuntimeEmitter) run() {
	lagWarned := false
	for {
		e.mu.Lock()
		if e.head >= len(e.queue) {
			clear(e.queue)
			e.queue = nil
			e.head = 0
			e.running = false
			e.mu.Unlock()
			return
		}
		item := e.queue[e.head]
		var zero runtimeEventEnvelope
		e.queue[e.head] = zero
		e.head++
		if e.head > 64 && e.head*2 >= len(e.queue) {
			e.queue = append([]runtimeEventEnvelope(nil), e.queue[e.head:]...)
			e.head = 0
		}
		emit := e.emit
		if emit == nil {
			emit = runtimeEventsEmitFallback
		}
		queued := len(e.queue) - e.head
		e.mu.Unlock()

		// 任务461-P16: an event that sat in the queue past the threshold means
		// the single webview event channel is the delivery bottleneck (all
		// tabs share it). Warn once per congestion episode, not per item.
		if age := time.Since(item.at); age >= runtimeEventLagWarnThreshold {
			if !lagWarned {
				lagWarned = true
				runtimeEventLagWarnFunc(item.name, age, queued)
			}
		} else {
			lagWarned = false
		}

		emit(item.ctx, item.name, item.payload...)
	}
}

func topicActivityStatusFromEvent(e event.Event) (string, bool) {
	switch e.Kind {
	case event.TurnStarted, event.Reasoning, event.ToolDispatch, event.ToolProgress, event.ToolResultPreview, event.ToolResult, event.CompactionStarted, event.Retrying:
		return topicStatusThinking, true
	case event.Connecting:
		// 任务1055-A1: an in-flight attempt counts as activity (the project
		// tree stays "thinking" through the dial silence); the zero-attempt
		// clear frame is not activity.
		if e.RetryAttempt > 0 {
			return topicStatusThinking, true
		}
		return "", false
	// CompactionDone is an ending state: the pass finished (successfully or was
	// aborted). Reset the topic to idle instead of leaving it in "thinking",
	// which would otherwise stay until a later TurnDone (manual /compact turns
	// don't always fire one) — #9230.
	case event.CompactionDone:
		return "", true
	case event.Text, event.Message:
		return topicStatusStreaming, true
	case event.ApprovalRequest, event.AskRequest:
		return topicStatusWaitingConfirmation, true
	case event.PromptAnswered:
		// tl1384: the settlement event itself must drive the badge. The user
		// answered, so the turn resumed — advance to thinking (the face the
		// tab bar already shows) instead of leaving "待确认" hanging until a
		// follow-up Reasoning/TurnDone that an interrupt may never deliver.
		return topicStatusThinking, true
	case event.PromptClosed:
		// tl1384: a prompt dropped backend-side without an answer (cancel,
		// timeout, controller teardown) kills its badge with it — the
		// event-driven form of the task-730 rule: waiting_confirmation must
		// never outlive the prompt it is anchored to.
		return "", true
	case event.TurnDone:
		if status, ok := topicStatusFromTurnDone(e.Outcome); ok {
			return status, true
		}
		if e.Err != nil {
			return topicStatusError, true
		}
		return "", true
	case event.Notice:
		if isBackgroundJobLifecycleNotice(e) {
			return "", true
		}
		return "", false
	default:
		return "", false
	}
}

func isBackgroundJobLifecycleNotice(e event.Event) bool {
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

func (s *tabEventSink) recordReadTelemetry(e event.Event) {
	tabID, app := s.binding()
	if app == nil {
		return
	}
	app.mu.RLock()
	tab := app.tabByEventSinkIDLocked(tabID)
	var ctrl control.SessionAPI
	if tab != nil {
		ctrl = tab.Ctrl
	}
	app.mu.RUnlock()
	if tab == nil {
		return
	}
	turn := 0
	if ctrl != nil {
		turn = ctrl.Turn()
	}

	// Parse read_file args: {"path": "...", "offset": N, "limit": N}
	var args struct {
		Path   string `json:"path"`
		Offset int    `json:"offset"`
		Limit  int    `json:"limit"`
	}
	path := e.Tool.Args
	offset := 0
	limit := 0
	if err := json.Unmarshal([]byte(e.Tool.Args), &args); err == nil && args.Path != "" {
		path = args.Path
		offset = args.Offset
		limit = args.Limit
	}

	truncated := e.Tool.Truncated || strings.Contains(e.Tool.Output, "truncated") ||
		strings.Contains(e.Tool.Output, "File truncated")

	sp := ""
	if ctrl != nil {
		sp = ctrl.SessionPath()
	}
	if sp != "" {
		tab.syncTelemetryToSession(sp)
	}
	tab.recordReadFile(ReadFileRecord{
		Path:      path,
		Turn:      turn,
		Time:      time.Now().UnixMilli(),
		Offset:    offset,
		Limit:     limit,
		Truncated: truncated,
	})
	if sp != "" {
		_ = saveTelemetry(sp+".telemetry.json", tab.telemetrySnapshot())
	}
}

func (s *tabEventSink) recordTurnStarted() int64 {
	tab, sp := s.telemetryTab()
	if tab == nil {
		return 0
	}
	if sp != "" {
		tab.syncTelemetryToSession(sp)
	}
	startedAt := tab.recordTurnStarted(time.Now().UnixMilli())
	if sp != "" {
		_ = saveTelemetry(sp+".telemetry.json", tab.telemetrySnapshot())
	}
	return startedAt
}

func (s *tabEventSink) recordTurnDone() {
	tab, sp := s.telemetryTab()
	if tab == nil {
		return
	}
	if sp != "" {
		tab.syncTelemetryToSession(sp)
	}
	tab.recordTurnDone(time.Now().UnixMilli())
	if sp != "" {
		_ = saveTelemetry(sp+".telemetry.json", tab.telemetrySnapshot())
	}
}

func (s *tabEventSink) recordUsageTelemetry(e event.Event) {
	tab, sp := s.telemetryTab()
	if tab == nil {
		return
	}
	if sp != "" {
		tab.syncTelemetryToSession(sp)
	}
	tab.recordUsage(e)
	if sp != "" {
		_ = saveTelemetry(sp+".telemetry.json", tab.telemetrySnapshot())
	}
}

func (s *tabEventSink) resetDisplayTurn() {
	tab, _ := s.eventTabAndController()
	if tab != nil {
		tab.resetDisplayTurn()
	}
}

func (s *tabEventSink) recordDisplay(e event.Event) {
	tab, _ := s.eventTabAndController()
	if tab != nil {
		tab.recordDisplayEvent(e)
	}
}

func (s *tabEventSink) flushDisplay(turnID string, cancelRequested bool) bool {
	tab, ctrl := s.eventTabAndController()
	if tab == nil || ctrl == nil {
		return false
	}
	history := ctrl.History()
	keepExecutorDisplay := cancelRequested && (lastHistoryMessageIsUser(history) || hasPendingInterruptedRecovery(history))
	messages := tab.takeDisplayTurn(keepExecutorDisplay)
	if len(messages) == 0 {
		acknowledgeProjectionForController(ctrl, turnID)
		return true
	}
	sessionPath := ctrl.SessionPath()
	if sessionPath == "" {
		return false
	}
	userContent := lastUserMessageContent(history)
	if strings.TrimSpace(userContent) == "" {
		return false
	}
	return persistOrEnqueueDisplayWrite(tab.displayBufferState(), &pendingDisplayWrite{
		dir:         controllerSessionDir(ctrl),
		sessionPath: sessionPath,
		userContent: userContent,
		messages:    messages,
		persist: func(dir, sessionPath, userContent string, messages []HistoryMessage) error {
			return recordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent, messages)
		},
		onPersisted: func() { acknowledgeProjectionForController(ctrl, turnID) },
		onRetry:     func() { observeProjectionRetryForController(ctrl) },
	})
}

func observeProjectionRetryForController(ctrl control.SessionAPI) {
	if ctrl == nil {
		return
	}
	if observer, ok := ctrl.(interface{ ObserveTurnProjectionRetry() }); ok {
		observer.ObserveTurnProjectionRetry()
	}
}

func acknowledgeProjectionForController(ctrl control.SessionAPI, turnID string) {
	if ctrl == nil || strings.TrimSpace(turnID) == "" {
		return
	}
	if ack, ok := ctrl.(interface{ AcknowledgeTurnProjection(string) error }); ok {
		if err := ack.AcknowledgeTurnProjection(turnID); err != nil {
			slog.Warn("desktop: acknowledge turn display projection", "err", err)
		}
	}
}

func lastHistoryMessageIsUser(history []provider.Message) bool {
	return len(history) > 0 && agent.IsUserAuthoredTurnMessage(history[len(history)-1])
}

func hasPendingInterruptedRecovery(history []provider.Message) bool {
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

func (s *tabEventSink) eventTabAndController() (*WorkspaceTab, control.SessionAPI) {
	tabID, app := s.binding()
	if app == nil {
		return nil, nil
	}
	app.mu.RLock()
	defer app.mu.RUnlock()
	tab := app.tabByEventSinkIDLocked(tabID)
	if tab == nil {
		return nil, nil
	}
	return tab, tab.Ctrl
}

func lastUserMessageContent(msgs []provider.Message) string {
	for _, v := range slices.Backward(msgs) {
		if agent.IsUserAuthoredTurnMessage(v) {
			return agent.UserMessageText(v)
		}
	}
	return ""
}

func (s *tabEventSink) telemetryTab() (*WorkspaceTab, string) {
	tabID, app := s.binding()
	if app == nil {
		return nil, ""
	}
	app.mu.RLock()
	tab := app.tabByEventSinkIDLocked(tabID)
	var ctrl control.SessionAPI
	if tab != nil {
		ctrl = tab.Ctrl
	}
	app.mu.RUnlock()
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

func toWireTab(e event.Event, tabID string, runtimeEpoch ...string) wireEventTab {
	w := eventwire.ToWire(e)
	epoch := ""
	if len(runtimeEpoch) > 0 {
		epoch = runtimeEpoch[0]
	}
	return wireEventTab{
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

// wireEventTab extends the shared event wire with tab routing info. The frontend reducer
// uses tabId to dispatch to the correct per-tab state.
type wireEventTab struct {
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

func enrichTabMeta(meta TabMeta) TabMeta {
	if meta.Active {
		meta.GitBranch = workspaceGitBranchForMeta(meta.WorkspaceRoot)
	}
	return meta
}

func enrichTabMetas(metas []TabMeta) []TabMeta {
	for i := range metas {
		if metas[i].Active {
			metas[i].GitBranch = workspaceGitBranchForMeta(metas[i].WorkspaceRoot)
		}
	}
	return metas
}

func tabMatchesTopicTarget(tab *WorkspaceTab, scope, workspaceRoot, topicID string) bool {
	if tab == nil || tab.Scope != scope || tab.TopicID != topicID {
		return false
	}
	if scope == "global" {
		return true
	}
	return sameProjectRoot(tab.WorkspaceRoot, workspaceRoot)
}

func tabInWorkspace(tab *WorkspaceTab, workspaceRoot string) bool {
	return tab != nil &&
		tab.Scope == "project" &&
		sameProjectRoot(tab.WorkspaceRoot, workspaceRoot)
}

func createEmptySessionFile(dir, model string) (string, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return "", fmt.Errorf("session dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	for range 3 {
		path := agent.NewSessionPath(dir, model)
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

func pinNewEmptySessionBranchMeta(path, scope, workspaceRoot, topicID, topicTitle, toolApprovalMode string) error {
	if err := pinSessionBranchMeta(path, scope, workspaceRoot, topicID, topicTitle, toolApprovalMode); err != nil {
		pinErr := fmt.Errorf("pin empty session metadata: %w", err)
		if cleanupErr := removeDesktopSessionArtifacts(path); cleanupErr != nil {
			return errors.Join(pinErr, fmt.Errorf("clean up unbound empty session: %w", cleanupErr))
		}
		return pinErr
	}
	return nil
}

// pinSessionBranchMeta stores the workspace scope, root, and topic on a newly
// created session before a controller can reconcile the tab against it.
//
// tl1298: toolApprovalMode (when non-empty) is persisted alongside so the
// session's meta carries the approval tier the creating tab actually runs
// under. Without it the next open of this session derives the tab mode from
// an empty meta field and normalizeToolApprovalMode falls back to ask — the
// first turn then waits on an approval panel even though the creator (a
// heartbeat task or an inheriting new-tab) intended yolo/auto. Ask persists
// as the absent key (persistedToolApprovalMode), keeping the on-disk shape of
// ask sessions byte-identical to the pre-tl1298 layout; the read path
// normalizes absent back to ask, so the round-trip is lossless.
func pinSessionBranchMeta(sessionPath, scope, workspaceRoot, topicID, topicTitle, toolApprovalMode string) error {
	unlock, err := agent.LockSessionMetaPath(sessionPath)
	if err != nil {
		return err
	}
	defer unlock()
	m, err := agent.EnsureBranchMetaLocked(sessionPath)
	if err != nil {
		return err
	}
	if strings.TrimSpace(scope) == "project" {
		workspaceRoot = normalizeProjectRoot(workspaceRoot)
		if workspaceRoot == "" {
			return fmt.Errorf("project workspace root is required")
		}
		scope = "project"
	} else {
		scope = "global"
		workspaceRoot = ""
	}
	m.Scope = scope
	m.WorkspaceRoot = workspaceRoot
	m.TopicID = topicID
	m.TopicTitle = topicTitle
	if mode := persistedToolApprovalMode(toolApprovalMode); mode != "" {
		m.ToolApprovalMode = mode
	}
	return agent.SaveBranchMetaPreserveUpdatedLocked(sessionPath, m)
}

// pinSessionToolApprovalMode stamps the approval mode into an existing
// session's branch meta (tl1298). Heartbeat uses it at set time so a
// fresh-conversation session keeps the task's tier across reopen, detach
// re-promote, and app restart, instead of re-deriving ask from an empty
// meta field. Ask resolves to the absent key — a no-op on sessions that
// never carried one — so this never widens what is stored.
func pinSessionToolApprovalMode(sessionPath, toolApprovalMode string) error {
	if strings.TrimSpace(sessionPath) == "" {
		return nil
	}
	mode := persistedToolApprovalMode(toolApprovalMode)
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

func blankTabSessionPathHasNoContent(tab *WorkspaceTab) bool {
	if tab == nil {
		return false
	}
	if strings.TrimSpace(tab.SessionPath) == "" {
		return true
	}
	return sessionPathHasNoContent(tabSessionDir(tab), tab.SessionPath)
}

func sessionPathHasNoContent(sessionDir, sessionPath string) bool {
	if strings.TrimSpace(sessionPath) == "" {
		return true
	}
	path, ok := pinnedTabSessionPath(sessionDir, sessionPath)
	if !ok {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	if info.IsDir() {
		return false
	}
	if info.Size() == 0 {
		return true
	}
	session, err := agent.LoadSession(path)
	if err != nil {
		return false
	}
	return !session.HasContent()
}

func resetReusableBlankTabTitle(tab *WorkspaceTab, scope, workspaceRoot string) error {
	if tab == nil {
		return nil
	}
	topicID := strings.TrimSpace(tab.TopicID)
	if topicID == "" {
		return nil
	}
	titleRoot := topicTitleRoot(scope, workspaceRoot)
	if source := loadTopicTitleSource(titleRoot, topicID); source != topicTitleSourceAuto {
		return nil
	}
	if err := setTopicTitleWithSource(titleRoot, topicID, defaultTopicTitle, topicTitleSourceAuto); err != nil {
		return err
	}
	_ = deleteTopicAutoTitleMeta(titleRoot, topicID)
	tab.TopicTitle = defaultTopicTitle
	tab.topicTitleSource = topicTitleSourceAuto
	return nil
}

// orderTabsActiveFirst returns toBuild with the active tab moved to the
// front, preserving the relative order of everything else (stable). The
// active tab is what the user sees first, so its boot — and therefore its
// sendable state — should not queue behind background restores.
func orderTabsActiveFirst(tabs []*WorkspaceTab, activeTabID string) []*WorkspaceTab {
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

// startupBuildSet returns the subset of restored tabs (already active-first
// ordered) whose controller builds at startup — 任务 619 ②. The first entry
// (the previously-active tab the user is looking at) always builds; an
// autopilot tab builds too because its unattended run resumes across the
// restart (task 49/465 restore gates re-check yolo inside the build). Every
// other tab stays a published skeleton: listed with its sidecar title, no
// controller, transcript still readable cold; SetActiveTab builds it on
// click.
func startupBuildSet(restored []*WorkspaceTab) []*WorkspaceTab {
	selected := make([]*WorkspaceTab, 0, 1)
	foregroundDone := false
	for _, tab := range restored {
		if tab == nil {
			continue
		}
		if !foregroundDone || tab.autopilot {
			selected = append(selected, tab)
			foregroundDone = true
		}
	}
	return selected
}

// lazyTabNeedsBuildLocked reports whether a restored skeleton tab (published
// without a controller — 任务 619 ②) still needs its build kicked. Guards:
// a build already in flight (buildCancel covers the queued and running
// generation) is left alone; a tab with a recorded StartupErr keeps its
// explicit retry surface instead of silently rebuilding. The caller holds
// a.mu.
func lazyTabNeedsBuildLocked(tab *WorkspaceTab) bool {
	return tab != nil && tab.Ctrl == nil &&
		tab.buildCancel == nil && strings.TrimSpace(tab.StartupErr) == ""
}

// buildSlot is the throttled-build semaphore handle. A nil slot (non-startup
// paths) builds unthrottled, exactly as before task 405.
type buildSlot struct{ sem chan struct{} }

func (s buildSlot) acquire() {
	if s.sem != nil {
		s.sem <- struct{}{}
	}
}

func (s buildSlot) release() {
	if s.sem != nil {
		<-s.sem
	}
}

type loadedTabSession struct {
	Path    string
	Session *agent.Session
}

func (s loadedTabSession) matches(path string) bool {
	return s.Session != nil && sessionRuntimeKey(s.Path) != "" && sessionRuntimeKey(s.Path) == sessionRuntimeKey(path)
}

type sessionBinding struct {
	path          string
	scope         string
	workspaceRoot string
	topicID       string
	topicTitle    string
	hasMeta       bool
	meta          agent.BranchMeta
}

// sessionBindingWorkspaceRootBlocked reports whether root lands inside the app's own
// session storage: the two storage trees (sessions/ and sessions-v4/ under the
// support dir) plus the whole projects tree. Task 211 audit-3 M1: the real
// corrupt roots observed were home\projects itself and orphan home\projects\<slug>
// directories — ancestors of the per-project session dirs the old table listed,
// so a leaf-dir prefix check never hit them. Blocking the two tree roots covers
// every current and future slug at once. A real project root never lives there.
func sessionBindingWorkspaceRootBlocked(root string) bool {
	return sessionBindingWorkspaceRootBlockedFor(root, sessionStorageTreeRoots())
}

// sessionStorageTreeRoots lists the whole trees the app owns for session
// storage (task 211 audit-3 M1). sessionBindingWorkspaceRootBlockedFor blocks a
// root that EQUALS one of these trees or lives BENEATH one — not their
// ancestors: home\projects is blocked because it is itself listed here.
func sessionStorageTreeRoots() []string {
	roots := []string{config.SessionDir(), config.SessionStoreDir()}
	if base := config.MemoryUserDir(); base != "" {
		roots = append(roots, filepath.Join(base, "projects"))
	}
	return roots
}

// pruneShadowProjectRoots is the task 211 P2 startup self-check: registry entries
// whose root lives inside the app's own session storage are legacy corruption from
// pre-156.B writers. The binding-side heal already refuses to use them, but leaving
// them in desktop-projects.json resurrects the shadow project node on every boot.
// The untouched registry is kept as <desktop-projects>.prune-bak before any write,
// and every removal is logged, so a rollback is a file rename plus the log.
func pruneShadowProjectRoots() {
	f := loadProjectsFile()
	if len(f.Projects) == 0 {
		return
	}
	// Audit M4: only refresh the rollback copy when a prune actually happens,
	// so a later unrelated registry failure cannot destroy the only backup.
	// Task 211 audit-3 M1: block the whole storage trees, not the leaf session
	// dirs — the corrupt roots observed were the projects tree root and orphan
	// slugs beneath it.
	storages := sessionStorageTreeRoots()
	prunedAny := false
	_ = updateProjectsFile(func(cur *desktopProjectFile) (bool, error) {
		kept, pruned := pruneShadowProjectsFor(cur.Projects, storages)
		if len(pruned) == 0 {
			return false, nil
		}
		for _, p := range pruned {
			slog.Warn("desktop: pruned shadow project root from registry", "root", p.Root, "title", p.Title)
		}
		cur.Projects = kept
		prunedAny = true
		return true, nil
	})
	// Keep the untouched registry as the rollback copy only when we actually
	// pruned something (audit M4).
	if prunedAny {
		if b, err := json.MarshalIndent(f, "", "  "); err == nil {
			_ = os.WriteFile(filepath.Join(desktopConfigDir(), desktopProjectsFile+".prune-bak"), b, 0o644)
		}
	}
}

// pruneShadowProjectsFor splits registry entries into the ones that keep and the
// ones whose root is the app's own session storage.
func pruneShadowProjectsFor(projects []desktopProject, storages []string) (kept, pruned []desktopProject) {
	for _, p := range projects {
		if sessionBindingWorkspaceRootBlockedFor(p.Root, storages) {
			pruned = append(pruned, p)
			continue
		}
		kept = append(kept, p)
	}
	return kept, pruned
}

func sessionBindingWorkspaceRootBlockedFor(root string, storages []string) bool {
	root = normalizeProjectRoot(root)
	if root == "" {
		return false
	}
	for _, storage := range storages {
		storage = normalizeProjectRoot(storage)
		if storage == "" {
			continue
		}
		if sameDesktopPath(root, storage) {
			return true
		}
		if strings.HasPrefix(strings.ToLower(root), strings.ToLower(storage)+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func sessionBindingWorkspaceNotice(oldScope, oldWorkspaceRoot, scope, workspaceRoot string) string {
	return "Session belongs to " + describeSessionBindingWorkspace(scope, workspaceRoot) +
		"; switched tab from " + describeSessionBindingWorkspace(oldScope, oldWorkspaceRoot) +
		" to match the saved session."
}

func describeSessionBindingWorkspace(scope, workspaceRoot string) string {
	if strings.TrimSpace(scope) == "project" && strings.TrimSpace(workspaceRoot) != "" {
		// %q escapes Windows separators, which turns a user-facing path into
		// C:\\Users\\... in the notice. Preserve native separators while escaping
		// only the delimiters that can appear in a Unix path.
		root := strings.ReplaceAll(strings.TrimSpace(workspaceRoot), `"`, `\"`)
		return `project workspace "` + root + `"`
	}
	return "global workspace"
}

func sessionBindingCandidateDirs(meta agent.BranchMeta) []string {
	if meta.DefaultScope() == "project" {
		if root := normalizeProjectRoot(meta.WorkspaceRoot); root != "" {
			return []string{desktopSessionDir(root)}
		}
		return nil
	}
	return []string{desktopSessionDir(globalWorkspaceRoot()), config.SessionDir()}
}

func sessionBindingInDir(dir, sessionPath string) (sessionBinding, bool) {
	path, ok := pinnedTabSessionPath(dir, sessionPath)
	if !ok {
		return sessionBinding{}, false
	}
	meta, hasMeta, err := agent.LoadBranchMeta(path)
	if err != nil {
		return sessionBinding{}, false
	}
	scope, workspaceRoot, _, ownerOK := legacyMigrationTargetForDir(dir)
	if !ownerOK {
		if !hasMeta {
			return sessionBinding{}, false
		}
		return sessionBindingFromMeta(path, meta)
	}
	if scope == "global" {
		if !hasMeta {
			return sessionBinding{}, false
		}
		return sessionBindingFromMeta(path, meta)
	}
	binding := sessionBinding{
		path:          path,
		scope:         scope,
		workspaceRoot: workspaceRoot,
		hasMeta:       hasMeta,
		meta:          meta,
	}
	if hasMeta {
		binding.topicID = strings.TrimSpace(meta.TopicID)
		binding.topicTitle = strings.TrimSpace(meta.TopicTitle)
	}
	if binding.scope == "project" {
		binding.workspaceRoot = normalizeProjectRoot(binding.workspaceRoot)
		// Task 211: defensive mirror of the meta-side heal — a derived project
		// binding must never point into the app's own session storage.
		if sessionBindingWorkspaceRootBlocked(binding.workspaceRoot) {
			slog.Warn("desktop: healed shadow workspace binding from directory derivation", "path", binding.path, "root", binding.workspaceRoot)
			binding.scope = "global"
			binding.workspaceRoot = globalTabWorkspaceRoot()
		}
	}
	return binding, true
}

func sessionBindingFromMeta(path string, meta agent.BranchMeta) (sessionBinding, bool) {
	scope := meta.DefaultScope()
	workspaceRoot := ""
	if scope == "project" {
		workspaceRoot = normalizeProjectRoot(meta.WorkspaceRoot)
		if workspaceRoot == "" {
			return sessionBinding{}, false
		}
		// Task 211: meta written before 156.B could name the app's own session
		// storage as the workspace root. Open the session as global instead of
		// resurrecting a shadow project tab, and leave a log trail.
		if sessionBindingWorkspaceRootBlocked(workspaceRoot) {
			slog.Warn("desktop: healed shadow workspace binding from session meta", "path", path, "metaRoot", workspaceRoot)
			scope = "global"
			workspaceRoot = globalTabWorkspaceRoot()
		}
	} else {
		scope = "global"
		workspaceRoot = globalTabWorkspaceRoot()
	}
	return sessionBinding{
		path:          path,
		scope:         scope,
		workspaceRoot: workspaceRoot,
		topicID:       strings.TrimSpace(meta.TopicID),
		topicTitle:    strings.TrimSpace(meta.TopicTitle),
		hasMeta:       true,
		meta:          meta,
	}, true
}

func tabSnapshotRetryDelay(failures int) time.Duration {
	switch {
	case failures <= 1:
		return 100 * time.Millisecond
	case failures == 2:
		return 250 * time.Millisecond
	default:
		return 500 * time.Millisecond
	}
}

func autoTitleTopicFromSession(workspaceRoot, topicID, sessionPath string) (string, bool) {
	if source := loadTopicTitleSource(workspaceRoot, topicID); source != topicTitleSourceAuto {
		return "", false
	}
	if sessionHasManualDisplayTitle(sessionPath) {
		return "", false
	}
	// P18-R2: this runs on the tab autosave goroutine after every snapshot, and
	// deriving the proposal re-reads the session's user turns. Skip the whole
	// derivation while the session content identity is unchanged since the last
	// pass — shouldApplyAutoTopicTitle would reject an identical BasisHash
	// anyway, so the replay was pure cost. The identity is a sidecar read
	// (revision + content digest), not a transcript decode.
	if autoTitleIdentityUnchanged(sessionPath) {
		return "", false
	}
	proposal := autoTopicTitleProposalFromSession(sessionPath)
	if proposal.Title == "" {
		return "", false
	}
	rememberAutoTitleIdentity(sessionPath)
	if !shouldApplyAutoTopicTitle(workspaceRoot, topicID, proposal) {
		return "", false
	}
	nextTitle := proposal.Title
	sameTitle := nextTitle == strings.TrimSpace(loadTopicTitle(workspaceRoot, topicID))
	applied, err := applyAutoTopicTitle(workspaceRoot, topicID, nextTitle, proposal)
	if err != nil || !applied {
		return "", false
	}
	if sameTitle {
		return "", false
	}
	return nextTitle, true
}

type autoTopicTitleProposal struct {
	Title     string
	Stage     int
	UserTurns int
	BasisHash string
}

// autoTitleIdentityUnchanged reports whether the session content identity
// matches the one recorded at the last derivation, meaning the BasisHash check
// downstream can only reject the proposal again. Unknown identity (first pass,
// missing sidecar) derives as before.
func autoTitleIdentityUnchanged(sessionPath string) bool {
	state, known, err := agent.SessionContentIdentity(sessionPath)
	if err != nil || !known || state.DigestHex == "" {
		return false
	}
	autoTitleIdentityMu.Lock()
	defer autoTitleIdentityMu.Unlock()
	last, ok := autoTitleIdentitySeen[sessionPath]
	return ok && last == state.DigestHex
}

// rememberAutoTitleIdentity records the session content identity just derived
// against, and counts one derivation for tests and on-device proof.
func rememberAutoTitleIdentity(sessionPath string) {
	state, known, err := agent.SessionContentIdentity(sessionPath)
	if err != nil || !known || state.DigestHex == "" {
		return
	}
	autoTitleIdentityMu.Lock()
	autoTitleIdentitySeen[sessionPath] = state.DigestHex
	autoTitleIdentityMu.Unlock()
	autoTitleDerivations.Add(1)
}

func autoTopicTitleProposalFromSession(path string) autoTopicTitleProposal {
	users := topicTitleUserTurnsFromSession(path)
	if len(users) == 0 {
		return autoTopicTitleProposal{}
	}
	stage := 1
	if len(users) >= 3 {
		stage = 3
	}
	basis := users
	if len(basis) > stage {
		basis = basis[:stage]
	}
	title := topicTitleFromUserTurns(basis)
	if title == "" {
		return autoTopicTitleProposal{}
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d\x00%s", stage, strings.Join(basis, "\x00")))
	return autoTopicTitleProposal{
		Title:     title,
		Stage:     stage,
		UserTurns: len(users),
		BasisHash: hex.EncodeToString(sum[:8]),
	}
}

func shouldApplyAutoTopicTitle(workspaceRoot, topicID string, proposal autoTopicTitleProposal) bool {
	if proposal.Stage <= 0 || proposal.BasisHash == "" {
		return false
	}
	meta := loadTopicAutoTitleMeta(workspaceRoot)[topicID]
	if meta.Stage > proposal.Stage {
		return false
	}
	if meta.Stage == proposal.Stage && meta.BasisHash == proposal.BasisHash {
		return false
	}
	return true
}

func sessionHasManualDisplayTitle(sessionPath string) bool {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return false
	}
	if meta, ok, err := agent.LoadBranchMeta(sessionPath); err == nil && ok {
		if strings.TrimSpace(meta.CustomTitle) != "" {
			return true
		}
	}
	dir := filepath.Dir(sessionPath)
	if dir == "." || dir == string(filepath.Separator) {
		return false
	}
	return strings.TrimSpace(loadSessionTitles(dir)[filepath.Base(sessionPath)]) != ""
}

func topicTitleFallbackForOpen(workspaceRoot, topicID, sessionPath string) (string, string, bool) {
	topicID = strings.TrimSpace(topicID)
	sessionPath = strings.TrimSpace(sessionPath)
	if topicID == "" || sessionPath == "" {
		return "", "", false
	}
	storedTitle := strings.TrimSpace(loadTopicTitle(workspaceRoot, topicID))
	storedSource := strings.TrimSpace(loadTopicTitleSource(workspaceRoot, topicID))
	if storedTitle != "" {
		if storedSource == topicTitleSourceManual || !isDefaultTopicTitle(storedTitle) {
			return "", "", false
		}
	}

	if storedTitle == "" {
		dir := filepath.Dir(sessionPath)
		if meta, ok, err := agent.LoadBranchMeta(sessionPath); err == nil && ok {
			// Task 755: a sidecar topic title of exactly the workspace label is
			// the corruption shape (the old display fallback pinned by a save),
			// not a name — never promote it into the registry as manual.
			if title := storedSessionTopicTitle(dir, sessionPath, meta); title != "" && title != globalWorkspaceTabLabel {
				return title, topicTitleSourceManual, true
			}
		} else if title := topicTitleFromText(loadSessionTitles(dir)[filepath.Base(sessionPath)]); title != "" {
			return title, topicTitleSourceManual, true
		}
	}

	if storedSource == topicTitleSourceManual {
		return "", "", false
	}
	if storedSource == "" || storedSource == topicTitleSourceAuto {
		if title := topicTitleFromSession(sessionPath); title != "" {
			return title, topicTitleSourceAuto, true
		}
	}
	return "", "", false
}

func topicTitleFromSession(path string) string {
	users := topicTitleUserTurnsFromSession(path)
	if len(users) == 0 {
		return ""
	}
	return topicTitleFromText(users[0])
}

func topicTitleUserTurnsFromSession(path string) []string {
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
		content = control.StripReferencedContextPrefix(content)
		if strings.TrimSpace(content) != "" {
			users = append(users, content)
		}
	}
	return users
}

func topicTitleFromUserTurns(users []string) string {
	type candidate struct {
		title string
		score int
	}
	best := candidate{score: -1}
	for i, text := range users {
		title := topicTitleFromText(text)
		if title == "" || lowSignalTopicTitle(title) {
			continue
		}
		runes := len([]rune(title))
		score := min(runes, 24)
		if i == 0 {
			score += 3
		}
		if runes < 5 {
			score -= 6
		}
		if score > best.score {
			best = candidate{title: title, score: score}
		}
	}
	if best.title != "" {
		return best.title
	}
	if len(users) > 0 {
		return topicTitleFromText(users[0])
	}
	return ""
}

func lowSignalTopicTitle(title string) bool {
	normalized := strings.ToLower(strings.TrimSpace(title))
	normalized = strings.Trim(normalized, " \t\r\n，。！？；：、,.!?;:\"'`“”‘’()（）[]【】")
	switch normalized {
	case "", "好", "好的", "好啊", "可以", "嗯", "对", "是的", "继续", "继续吧", "采纳建议", "采用建议", "收到", "明白", "ok", "okay", "yes", "yep", "go on", "continue", "thanks", "thank you":
		return true
	default:
		return false
	}
}

func topicTitleFromText(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	text = strings.Join(strings.Fields(text), " ")
	text = strings.Trim(text, " \t\r\n，。！？；：、,.!?;:\"'`“”‘’()（）[]【】")
	if text == "" {
		return ""
	}
	const maxRunes = 18
	runes := []rune(text)
	if len(runes) > maxRunes {
		text = strings.TrimRightFunc(string(runes[:maxRunes]), unicode.IsPunct) + "…"
	}
	if isDefaultTopicTitle(text) {
		return ""
	}
	return text
}

func desktopConfigDir() string {
	return config.ReasonixHomeDir()
}

// loadTabsFile reads the persisted tab snapshot. Task 371 (B3): an unreadable
// or corrupt file used to be indistinguishable from "no tabs" — the very next
// save then overwrote the file with an empty snapshot and every tab layout /
// session binding was gone for good. A corrupt file is now backed up beside
// itself before that happens and the loss is logged.
func loadTabsFile() desktopTabsFile {
	path := filepath.Join(desktopConfigDir(), tabsFileName)
	b, err := readFileUTF8(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("desktop: failed to read tabs file; starting with empty tab layout", "path", path, "err", err)
		}
		return desktopTabsFile{}
	}
	var f desktopTabsFile
	if err := json.Unmarshal(b, &f); err != nil {
		if bakErr := backupCorruptJSONFile(path, b, 0o644); bakErr != nil {
			slog.Error("desktop: tabs file corrupt AND backup failed; next save destroys the only copy", "path", path, "err", err, "backupErr", bakErr)
		} else {
			slog.Error("desktop: tabs file corrupt; corrupt copy backed up, starting with empty tab layout", "path", path, "backup", path+".corrupt", "err", err)
		}
		return desktopTabsFile{}
	}
	return f
}

func desktopMCPMigrationRoots(tabs desktopTabsFile) []string {
	seen := map[string]bool{}
	var roots []string
	add := func(root string) {
		root = normalizeProjectRoot(root)
		key := projectRootKey(root)
		if root == "" || seen[key] {
			return
		}
		seen[key] = true
		roots = append(roots, root)
	}
	if cur := loadWorkspace(); cur != "" {
		add(cur)
	}
	for _, root := range loadWorkspaces() {
		add(root)
	}
	for _, entry := range tabs.Tabs {
		if entry.Scope == "project" {
			add(entry.WorkspaceRoot)
		}
	}
	for _, project := range loadProjectsFile().Projects {
		add(project.Root)
	}
	return roots
}

func recoverLegacyProjectSidebarRoots(tabs desktopTabsFile) (bool, error) {
	markerPath := filepath.Join(desktopConfigDir(), legacyProjectSidebarRecoveryMarker)
	if _, err := os.Stat(markerPath); err == nil {
		return false, nil
	}

	changed := false
	err := updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		seen := map[string]bool{}
		for _, project := range f.Projects {
			root := normalizeProjectRoot(project.Root)
			if root != "" {
				seen[projectRootKey(root)] = true
			}
		}

		add := func(root string) {
			root = normalizeProjectRoot(root)
			key := projectRootKey(root)
			if root == "" || seen[key] || !existingDirectory(root) {
				return
			}
			seen[key] = true
			f.Projects = append(f.Projects, desktopProject{Root: root})
			changed = true
		}
		if cur := loadWorkspace(); cur != "" {
			add(cur)
		}
		for _, root := range loadWorkspaces() {
			add(root)
		}
		for _, entry := range tabs.Tabs {
			if entry.Scope == "project" {
				add(entry.WorkspaceRoot)
			}
		}
		return changed, nil
	})
	if err != nil {
		return false, err
	}
	return changed, writeLegacyProjectSidebarRecoveryMarker(markerPath)
}

func existingDirectory(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func writeLegacyProjectSidebarRecoveryMarker(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte("ok\n"), 0o644)
}

func loadProjectsFile() desktopProjectFile {
	path := filepath.Join(desktopConfigDir(), desktopProjectsFile)
	b, err := readFileUTF8(path)
	if err != nil {
		return desktopProjectFile{}
	}
	var f desktopProjectFile
	_ = json.Unmarshal(b, &f)
	f = normalizeProjectsFile(f)
	if organization, ok := loadProjectOrganizationFile(); ok {
		return stripBuiltinProjects(applyProjectOrganization(f, organization))
	}
	// Upgrade existing inline organization state immediately. The sidecar is
	// what makes a later old-version save non-destructive.
	if projectsFileHasOrganization(f) {
		_ = saveProjectOrganizationFile(f)
	}
	return stripBuiltinProjects(f)
}

func saveProjectsFile(f desktopProjectFile) error {
	dir := desktopConfigDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f = normalizeProjectsFile(f)
	if err := saveProjectOrganizationFile(f); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, desktopProjectsFile)
	return fileutil.AtomicWriteFile(path, b, 0o644)
}

func updateProjectsFile(mutator func(*desktopProjectFile) (bool, error)) error {
	desktopProjectsFileMu.Lock()
	defer desktopProjectsFileMu.Unlock()

	f := loadProjectsFile()
	changed, err := mutator(&f)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	// Task 186: a mutator can add a builtin root — or re-add the entry the user just
	// deleted. Strip it before the write so the node cannot come back on the next boot.
	return saveProjectsFile(stripBuiltinProjects(f))
}

// indexNewTopicForSidebar prepends a freshly created topic to the projects-file
// index the sidebar renders from, then reads that index back so topic creation
// can tell "listed" apart from "silently not listed".
//
// One successful call lands the topic in both sidebar data sources: the write
// goes through the registerTopic funnel, and saveProjectsFile mirrors the resulting
// order into the organization sidecar (global.topicOrder) on the way out.
// Failures here are usually transient lock/IO errors, hence the single retry;
// the read-back also catches a write that reports success but changes nothing.
func indexNewTopicForSidebar(workspaceRoot, topicID string) error {
	ensureProject := workspaceRoot != ""
	// tl1208: 写口收点（前置插入语义不变；索引随写同步）。
	err := registerTopic(scopeForTopicRoot(workspaceRoot), workspaceRoot, topicRegisterOpts{ensureProject: ensureProject}, topicID)
	if err == nil && topicIndexedInProjectsFile(workspaceRoot, topicID) {
		return nil
	}
	retryErr := registerTopic(scopeForTopicRoot(workspaceRoot), workspaceRoot, topicRegisterOpts{ensureProject: ensureProject}, topicID)
	if retryErr == nil && topicIndexedInProjectsFile(workspaceRoot, topicID) {
		return nil
	}
	if retryErr != nil {
		err = retryErr
	}
	if err == nil {
		err = fmt.Errorf("topic %q absent from the sidebar index after the write", topicID)
	}
	return err
}

// scopeForTopicRoot 由项目根推导注册 scope（空根 = global）。tl1208 收点
// 调用侧共用，避免各处重复推导。
func scopeForTopicRoot(workspaceRoot string) string {
	if strings.TrimSpace(workspaceRoot) == "" {
		return "global"
	}
	return "project"
}

// topicIndexedInProjectsFile reports whether topicID is listed in the sidebar
// index for the given root ("" = Global).
func topicIndexedInProjectsFile(workspaceRoot, topicID string) bool {
	desktopProjectsFileMu.Lock()
	defer desktopProjectsFileMu.Unlock()
	f := loadProjectsFile()
	if workspaceRoot == "" {
		return containsDesktopString(f.GlobalTopics, topicID) ||
			containsDesktopString(f.GlobalPinnedTopics, topicID)
	}
	for _, p := range f.Projects {
		if sameProjectRoot(p.Root, workspaceRoot) {
			return containsDesktopString(p.Topics, topicID) ||
				containsDesktopString(p.PinnedTopics, topicID)
		}
	}
	return false
}

func normalizeProjectRoot(root string) string {
	root = strings.TrimSpace(root)
	if root == "" {
		return ""
	}
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

func sameProjectRoot(a, b string) bool {
	// Strict identity: two project roots must resolve to the same normalized
	// path. Case-folded on Windows (sameDesktopPath), trailing slashes cleaned.
	// Two projects with the same path are one project — never two.
	return sameDesktopPath(normalizeProjectRoot(a), normalizeProjectRoot(b))
}

// projectRootExists reports whether any project in the file already uses this
// root. Callers that are about to append a new project MUST check this first —
// appending a duplicate root silently creates two entries that the sidebar
// renders as separate projects with identical paths.
func projectRootExists(f *desktopProjectFile, root string) bool {
	return projectIndexByRoot(f.Projects, root) >= 0
}

func projectIndexByRoot(projects []desktopProject, root string) int {
	root = normalizeProjectRoot(root)
	if root == "" {
		return -1
	}
	for i, project := range projects {
		if sameProjectRoot(project.Root, root) {
			return i
		}
	}
	return -1
}

func projectRootInList(roots []string, root string) bool {
	root = normalizeProjectRoot(root)
	if root == "" {
		return false
	}
	for _, candidate := range roots {
		if sameProjectRoot(candidate, root) {
			return true
		}
	}
	return false
}

func normalizeProjectsFile(f desktopProjectFile) desktopProjectFile {
	out := desktopProjectFile{
		GlobalTitle:            strings.TrimSpace(f.GlobalTitle),
		GlobalColor:            normalizeProjectColor(f.GlobalColor),
		GlobalTopics:           uniqueStrings(f.GlobalTopics),
		GlobalPinnedTopics:     uniqueStrings(f.GlobalPinnedTopics),
		GlobalManualTopicOrder: f.GlobalManualTopicOrder,
		GlobalGroups:           normalizeGroups(f.GlobalGroups),
		GlobalGroupsRevision:   f.GlobalGroupsRevision,
		DeletedTopics:          uniqueStrings(f.DeletedTopics),
		// Task 892: the project-group catalog rides the same normalize-on-load
		// path as every other field; an absent key reads as an empty slice.
		ProjectGroups: normalizeProjectGroups(f.ProjectGroups),
	}
	for _, p := range f.Projects {
		root := normalizeProjectRoot(p.Root)
		if root == "" {
			continue
		}
		p.Root = root
		p.Title = strings.TrimSpace(p.Title)
		p.Color = normalizeProjectColor(p.Color)
		p.Topics = uniqueStrings(p.Topics)
		p.PinnedTopics = uniqueStrings(p.PinnedTopics)
		p.Groups = normalizeGroups(p.Groups)
		if i := projectIndexByRoot(out.Projects, root); i >= 0 {
			if out.Projects[i].Title == "" && p.Title != "" {
				out.Projects[i].Title = p.Title
			}
			if out.Projects[i].Color == "" && p.Color != "" {
				out.Projects[i].Color = p.Color
			}
			out.Projects[i].Topics = uniqueStrings(append(out.Projects[i].Topics, p.Topics...))
			out.Projects[i].PinnedTopics = uniqueStrings(append(out.Projects[i].PinnedTopics, p.PinnedTopics...))
			out.Projects[i].ManualTopicOrder = out.Projects[i].ManualTopicOrder || p.ManualTopicOrder
			out.Projects[i].Groups = mergeDesktopGroups(out.Projects[i].Groups, p.Groups)
			out.Projects[i].GroupsRevision = max(out.Projects[i].GroupsRevision, p.GroupsRevision)
			continue
		}
		out.Projects = append(out.Projects, p)
	}
	for _, root := range uniqueStrings(f.PinnedProjects) {
		root = normalizeProjectRoot(root)
		if i := projectIndexByRoot(out.Projects, root); i >= 0 && !projectRootInList(out.PinnedProjects, out.Projects[i].Root) {
			out.PinnedProjects = append(out.PinnedProjects, out.Projects[i].Root)
		}
	}
	out.SidebarOrder = normalizeSidebarOrder(f.SidebarOrder, out.Projects)
	return out
}

func normalizeSidebarOrder(order []string, projects []desktopProject) []string {
	seenGlobal := false
	// Dedupe roots against a roots-only list: out also holds the global order
	// token, which must never be path-compared against project roots.
	var seenRoots []string
	out := make([]string, 0, len(order))
	for _, value := range order {
		value = strings.TrimSpace(value)
		if value == desktopGlobalOrderToken {
			if !seenGlobal {
				seenGlobal = true
				out = append(out, value)
			}
			continue
		}
		root := normalizeProjectRoot(value)
		i := projectIndexByRoot(projects, root)
		if i < 0 {
			continue
		}
		root = projects[i].Root
		if projectRootInList(seenRoots, root) {
			continue
		}
		seenRoots = append(seenRoots, root)
		out = append(out, root)
	}
	return out
}

func sameProjectOrder(a, b []desktopProject) bool {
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

func uniqueStrings(values []string) []string {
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

func prependUniqueString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return uniqueStrings(values)
	}
	return uniqueStrings(append([]string{value}, values...))
}

func removeString(values []string, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return uniqueStrings(values)
	}
	out := make([]string, 0, len(values))
	for _, item := range uniqueStrings(values) {
		if item != value {
			out = append(out, item)
		}
	}
	return out
}

func containsDesktopString(values []string, value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	return slices.Contains(uniqueStrings(values), value)
}

func pinnedTopicIDs(topicIDs []string, pinned []string) []string {
	if len(topicIDs) == 0 || len(pinned) == 0 {
		return topicIDs
	}
	available := make(map[string]bool, len(topicIDs))
	for _, tid := range topicIDs {
		available[tid] = true
	}
	out := make([]string, 0, len(topicIDs))
	seen := make(map[string]bool, len(topicIDs))
	for _, tid := range uniqueStrings(pinned) {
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

// orderedTopicIDs orders the registered sidebar list: trim, drop empties,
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
func orderedTopicIDs(explicit []string) []string {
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

func projectTreeOrderKey(node ProjectNode) string {
	switch node.Kind {
	case "global_folder":
		return desktopGlobalOrderToken
	case "project":
		return normalizeProjectRoot(node.Root)
	default:
		return ""
	}
}

func applyProjectTreeOrder(nodes []ProjectNode, order []string) []ProjectNode {
	if len(order) == 0 {
		return nodes
	}
	byKey := make(map[string]ProjectNode, len(nodes))
	for _, node := range nodes {
		key := projectTreeOrderKey(node)
		if key != "" {
			byKey[key] = node
		}
	}
	seen := make(map[string]bool, len(nodes))
	out := make([]ProjectNode, 0, len(nodes))
	for _, value := range order {
		key := strings.TrimSpace(value)
		if key != desktopGlobalOrderToken {
			key = normalizeProjectRoot(key)
		}
		if key == "" || seen[key] {
			continue
		}
		node, ok := byKey[key]
		if !ok {
			continue
		}
		seen[key] = true
		out = append(out, node)
	}
	for _, node := range nodes {
		key := projectTreeOrderKey(node)
		if key != "" && seen[key] {
			continue
		}
		if key != "" {
			seen[key] = true
		}
		out = append(out, node)
	}
	return out
}

func applyPinnedProjectOrder(nodes []ProjectNode, pinnedRoots []string) []ProjectNode {
	pinnedRoots = uniqueStrings(pinnedRoots)
	if len(pinnedRoots) == 0 {
		return nodes
	}
	byRoot := make(map[string]ProjectNode, len(nodes))
	for _, node := range nodes {
		if node.Kind == "project" && node.Root != "" {
			byRoot[normalizeProjectRoot(node.Root)] = node
		}
	}
	seen := make(map[string]bool, len(pinnedRoots))
	out := make([]ProjectNode, 0, len(nodes))
	for _, root := range pinnedRoots {
		root = normalizeProjectRoot(root)
		node, ok := byRoot[root]
		if !ok || seen[root] {
			continue
		}
		seen[root] = true
		out = append(out, node)
	}
	for _, node := range nodes {
		if node.Kind == "project" && node.Root != "" && seen[normalizeProjectRoot(node.Root)] {
			continue
		}
		out = append(out, node)
	}
	return out
}

func projectDisplayName(p desktopProject) string {
	if title := strings.TrimSpace(p.Title); title != "" {
		return title
	}
	return workspaceName(p.Root)
}

func normalizeProjectColor(color string) string {
	switch strings.TrimSpace(strings.ToLower(color)) {
	case "red", "orange", "amber", "green", "teal", "blue", "purple", "pink":
		return strings.TrimSpace(strings.ToLower(color))
	default:
		return ""
	}
}

func projectColor(root string) string {
	root = normalizeProjectRoot(root)
	if root == "" {
		return globalProjectColor()
	}
	for _, p := range loadProjectsFile().Projects {
		if sameProjectRoot(p.Root, root) {
			return normalizeProjectColor(p.Color)
		}
	}
	return ""
}

func globalProjectColor() string {
	return normalizeProjectColor(loadProjectsFile().GlobalColor)
}

func globalProjectTitle() string {
	if title := strings.TrimSpace(loadProjectsFile().GlobalTitle); title != "" {
		return title
	}
	return "Global"
}

func addProject(root, title string) error {
	root = normalizeProjectRoot(root)
	if root == "" {
		return fmt.Errorf("project root is required")
	}
	title = strings.TrimSpace(title)
	return updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		for i, p := range f.Projects {
			if sameProjectRoot(p.Root, root) {
				changed := false
				if f.Projects[i].Root != root {
					f.Projects[i].Root = root
					changed = true
				}
				if title != "" && f.Projects[i].Title != title {
					f.Projects[i].Title = title
					changed = true
				}
				if !changed {
					return false, nil
				}
				return true, nil
			}
		}
		f.Projects = append(f.Projects, desktopProject{Root: root, Title: title})
		return true, nil
	})
}

func renameProject(root, title string) error {
	title = strings.TrimSpace(title)
	root = normalizeProjectRoot(root)
	return updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		if root == "" {
			if f.GlobalTitle == title {
				return false, nil
			}
			f.GlobalTitle = title
			return true, nil
		}
		for i, p := range f.Projects {
			if sameProjectRoot(p.Root, root) {
				if f.Projects[i].Root == root && f.Projects[i].Title == title {
					return false, nil
				}
				f.Projects[i].Root = root
				f.Projects[i].Title = title
				return true, nil
			}
		}
		f.Projects = append(f.Projects, desktopProject{Root: root, Title: title})
		return true, nil
	})
}

func setProjectColor(root, color string) error {
	root = normalizeProjectRoot(root)
	color = normalizeProjectColor(color)
	return updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		if root == "" {
			if f.GlobalColor == color {
				return false, nil
			}
			f.GlobalColor = color
			return true, nil
		}
		for i, p := range f.Projects {
			if sameProjectRoot(p.Root, root) {
				if f.Projects[i].Root == root && f.Projects[i].Color == color {
					return false, nil
				}
				f.Projects[i].Root = root
				f.Projects[i].Color = color
				return true, nil
			}
		}
		f.Projects = append(f.Projects, desktopProject{Root: root, Color: color})
		return true, nil
	})
}

func removeProject(root string) error {
	root = normalizeProjectRoot(root)
	return updateProjectsFile(func(f *desktopProjectFile) (bool, error) {
		projects := make([]desktopProject, 0, len(f.Projects))
		for _, p := range f.Projects {
			if !sameProjectRoot(p.Root, root) {
				projects = append(projects, p)
			}
		}
		if len(projects) == len(f.Projects) {
			return false, nil
		}
		f.Projects = projects
		return true, nil
	})
}

func isDefaultTopicTitle(title string) bool {
	switch strings.TrimSpace(title) {
	case defaultTopicTitle, defaultTopicTitleEn, defaultTopicTitleZhTW:
		return true
	default:
		return false
	}
}

func readFileWithTimeout(path string, timeout time.Duration) ([]byte, error) {
	if timeout <= 0 {
		return readFileUTF8(path)
	}
	select {
	case readFileWithTimeoutSlots <- struct{}{}:
	default:
		return nil, fmt.Errorf("too many pending file reads")
	}
	type result struct {
		data []byte
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		data, err := readFileUTF8(path)
		<-readFileWithTimeoutSlots
		ch <- result{data: data, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.data, r.err
	case <-timer.C:
		return nil, fmt.Errorf("timed out after %v reading %s", timeout, filepath.Base(path))
	}
}

type topicAutoTitleMeta struct {
	Stage     int    `json:"stage,omitempty"`
	UserTurns int    `json:"userTurns,omitempty"`
	BasisHash string `json:"basisHash,omitempty"`
	UpdatedAt int64  `json:"updatedAt,omitempty"`
}

func loadStringMapForUpdate(path string) (map[string]string, error) {
	m := map[string]string{}
	b, err := readFileUTF8(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return m, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil || m == nil {
		return map[string]string{}, nil
	}
	return m, nil
}

func loadTopicTitlesForUpdate(workspaceRoot string) (map[string]string, error) {
	snapshot, err := desktopTopicState.snapshot(workspaceRoot)
	if err != nil {
		if !legacyTopicFilesExist(workspaceRoot) {
			return nil, err
		}
		legacy, legacyErr := loadLegacyStringMap(topicTitlesPath(workspaceRoot))
		if legacyErr != nil {
			return nil, errors.Join(err, legacyErr)
		}
		return legacy, nil
	}
	values := make(map[string]string, len(snapshot.Records))
	for id, record := range snapshot.Records {
		if record.Title != "" {
			values[id] = agent.UserPreviewText(record.Title)
		}
	}
	return values, nil
}

func loadTopicTitleSourcesForUpdate(workspaceRoot string) (map[string]string, error) {
	snapshot, err := desktopTopicState.snapshot(workspaceRoot)
	if err != nil {
		if !legacyTopicFilesExist(workspaceRoot) {
			return nil, err
		}
		legacy, legacyErr := loadLegacyStringMap(topicTitleSourcesPath(workspaceRoot))
		if legacyErr != nil {
			return nil, errors.Join(err, legacyErr)
		}
		return legacy, nil
	}
	values := make(map[string]string, len(snapshot.Records))
	for id, record := range snapshot.Records {
		if record.TitleSource != "" {
			values[id] = record.TitleSource
		}
	}
	return values, nil
}

func saveTopicTitles(workspaceRoot string, m map[string]string) error {
	return desktopTopicState.replaceTitles(workspaceRoot, m)
}

func saveTopicTitleSources(workspaceRoot string, m map[string]string) error {
	return desktopTopicState.replaceSources(workspaceRoot, m)
}

func saveTopicCreatedAts(workspaceRoot string, m map[string]int64) error {
	return desktopTopicState.replaceCreatedAts(workspaceRoot, m)
}

func loadTopicTitle(workspaceRoot, topicID string) string {
	return loadTopicTitles(workspaceRoot)[topicID]
}

func loadTopicTitleSource(workspaceRoot, topicID string) string {
	return loadTopicTitleSources(workspaceRoot)[topicID]
}

func loadTopicCreatedAt(workspaceRoot, topicID string) int64 {
	return loadTopicCreatedAts(workspaceRoot)[topicID]
}

func topicIDCreatedAt(topicID string) int64 {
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

func topicCreatedAtForTree(createdAts map[string]int64, topicID string) int64 {
	if createdAt := createdAts[topicID]; createdAt > 0 {
		return createdAt
	}
	return topicIDCreatedAt(topicID)
}

func topicTitleForTab(scope, workspaceRoot, topicID string) string {
	titleRoot := topicTitleRoot(scope, workspaceRoot)
	if title := strings.TrimSpace(loadTopicTitle(titleRoot, topicID)); title != "" {
		return title
	}
	// Task 755: only a topic-less surface wears the workspace label. A tab
	// bound to a concrete topic falls back to the same default title a
	// project-scope topic gets — the old "Global" fallback for global scope is
	// exactly how conversations got renamed "Global" once their registry entry
	// went missing.
	if strings.TrimSpace(topicID) == "" {
		return globalWorkspaceTabLabel
	}
	return defaultTopicTitle
}

// sessionBindingDisplayTitle resolves the name a session-bound tab carries.
//
// Task 718 made the topic-title registry the authority for a conversation's
// name; the session sidecar's topic_title is a tab-opinion cache that a save
// can pin stale, so it only fills a registry gap. Task 755 adds the corruption
// guard: a title of exactly the workspace label is the shape the old display
// fallback leaked into persisted stores, so it reads as absent and the next
// source in the chain fills the gap. Order: registry → sidecar → topic-bound
// default.
func sessionBindingDisplayTitle(scope, workspaceRoot, topicID, sidecarTitle string) string {
	if title := strings.TrimSpace(loadTopicTitle(topicTitleRoot(scope, workspaceRoot), topicID)); title != "" && title != globalWorkspaceTabLabel {
		return title
	}
	if title := strings.TrimSpace(sidecarTitle); title != "" && title != globalWorkspaceTabLabel {
		return title
	}
	if strings.TrimSpace(topicID) == "" {
		return globalWorkspaceTabLabel
	}
	return defaultTopicTitle
}

// bindingApplyFillsTabTitle reports whether the tab's current title is a
// vacant value a binding apply may fill. Task 791: a real name already on
// the tab is never overwritten — only the vacant shapes are, and those are
// exactly the values 755 treats as absent: empty, the workspace label
// itself, or a default conversation title.
func bindingApplyFillsTabTitle(current string) bool {
	current = strings.TrimSpace(current)
	if current == "" || current == globalWorkspaceTabLabel {
		return true
	}
	return isDefaultTopicTitle(current)
}

func topicTitleRoot(scope, workspaceRoot string) string {
	if scope == "global" {
		return ""
	}
	return workspaceRoot
}

type sessionRecoveryEvent struct {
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

type sessionRecoveryFailedEvent struct {
	Reason          string `json:"reason,omitempty"`
	ConversationID  string `json:"conversationId,omitempty"`
	TopicID         string `json:"topicId,omitempty"`
	RecoveryPath    string `json:"recoveryPath,omitempty"`
	WorkspaceRoot   string `json:"workspaceRoot,omitempty"`
	CanContinue     bool   `json:"canContinue"`
	RecoveryPending bool   `json:"recoveryPending"`
}

func setTopicTitle(workspaceRoot, topicID, title string) error {
	return setTopicTitleWithSource(workspaceRoot, topicID, title, topicTitleSourceManual)
}

func setTopicTitleWithSource(workspaceRoot, topicID, title, source string) error {
	return desktopTopicState.setTitle(workspaceRoot, topicID, title, source)
}

func createTopicState(workspaceRoot, topicID, title, source string, createdAt int64) error {
	return desktopTopicState.createTopic(workspaceRoot, topicID, title, source, createdAt)
}

func recordTopicAutoTitleMeta(workspaceRoot, topicID string, proposal autoTopicTitleProposal) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || proposal.Stage <= 0 || proposal.BasisHash == "" {
		return nil
	}
	value := topicAutoTitleMeta{
		Stage:     proposal.Stage,
		UserTurns: proposal.UserTurns,
		BasisHash: proposal.BasisHash,
		UpdatedAt: time.Now().UnixMilli(),
	}
	return desktopTopicState.setAutoMeta(workspaceRoot, topicID, &value)
}

func applyAutoTopicTitle(workspaceRoot, topicID, title string, proposal autoTopicTitleProposal) (bool, error) {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" || proposal.Stage <= 0 || proposal.BasisHash == "" {
		return false, nil
	}
	return desktopTopicState.applyAutoTitle(workspaceRoot, topicID, title, topicAutoTitleMeta{
		Stage: proposal.Stage, UserTurns: proposal.UserTurns,
		BasisHash: proposal.BasisHash, UpdatedAt: time.Now().UnixMilli(),
	})
}

func deleteTopicAutoTitleMeta(workspaceRoot, topicID string) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return nil
	}
	return desktopTopicState.setAutoMeta(workspaceRoot, topicID, nil)
}

func setTopicCreatedAt(workspaceRoot, topicID string, createdAt int64) error {
	return desktopTopicState.setCreatedAt(workspaceRoot, topicID, createdAt)
}

func deleteTopicState(workspaceRoot, topicID string) error {
	return desktopTopicState.delete(workspaceRoot, topicID)
}

func ensureTopicIndexed(scope, workspaceRoot, topicID, title, source string) error {
	return ensureTopicIndexedState(scope, workspaceRoot, topicID, title, source, 0)
}

func ensureTopicIndexedWithCreatedAt(scope, workspaceRoot, topicID, title, source string, createdAt int64) error {
	return ensureTopicIndexedState(scope, workspaceRoot, topicID, title, source, createdAt)
}

// topicDeletedTombstoned reports whether the topic id sits in DeletedTopics —
// the one deleteTopic leaves behind precisely so scans and repairs cannot
// resurrect it. tl1363b: the runtime write-back faces (tab-build repair, the
// heartbeat bound-topic reuse) consult this instead of re-reading the projects
// file by hand.
func topicDeletedTombstoned(topicID string) bool {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return false
	}
	return containsDesktopString(loadProjectsFile().DeletedTopics, topicID)
}

// resolveTopicIndexTarget 是 tl1283 的唯一归属改道口：global 补登先问注册
// 表唯一归属——topic 已注册在某项目时按归属改道 project scope（754 绑定
// 纠正同款），补登与后续 meta 重钉（restoreSessionTopicIndex）都落归属侧，
// 而不是把项目会话灌回 Global（tab 修复按 tab.Scope 补登、空壳 meta 按
// meta.Scope 重钉即本批复发面）。读侧 miss（冷机索引未建）保持原路径；
// 归属为 global 不改道；反方向（project 调用撞 global 归属）不动——归属
// 裁决判 project。改道发生时打一条 Info，复发现场可直接归因。
func resolveTopicIndexTarget(scope, workspaceRoot, topicID string) (string, string) {
	if strings.TrimSpace(scope) != "global" {
		return scope, workspaceRoot
	}
	if owner, ok := topicRegistryOwnerOf(topicID); ok &&
		owner.Scope == topicregistry.ScopeProject && strings.TrimSpace(owner.Root) != "" {
		slog.Info("desktop: global topic index repair retargeted to project owner",
			"topic", topicID, "root", owner.Root)
		return "project", owner.Root
	}
	return scope, workspaceRoot
}

func ensureTopicIndexedState(scope, workspaceRoot, topicID, title, source string, createdAt int64) error {
	topicID = strings.TrimSpace(topicID)
	if topicID == "" {
		return fmt.Errorf("topicID is required")
	}
	topicIndexMu.Lock()
	defer topicIndexMu.Unlock()
	scope, workspaceRoot = resolveTopicIndexTarget(scope, workspaceRoot, topicID)
	if strings.TrimSpace(scope) == "global" {
		workspaceRoot = ""
	} else {
		workspaceRoot = normalizeProjectRoot(workspaceRoot)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		title = defaultTopicTitle
	}
	source = strings.TrimSpace(source)
	if source == "" {
		source = topicTitleSourceManual
	}
	wasDeleted := containsDesktopString(loadProjectsFile().DeletedTopics, topicID)
	if wasDeleted {
		// A migrated scope prunes tombstoned SQLite rows before mirroring. Clear
		// the tombstone first for an explicit restore; if the authoritative state
		// write then fails, restore the tombstone so the topic cannot be half shown.
		// tl1208: 登记一律走写口收点 registerTopic（默认路径清墓碑复活）。
		if err := registerTopic(scope, workspaceRoot, topicRegisterOpts{ensureProject: true}, topicID); err != nil {
			return err
		}
	}
	var err error
	if createdAt > 0 {
		err = createTopicState(workspaceRoot, topicID, title, source, createdAt)
	} else {
		err = setTopicTitleWithSource(workspaceRoot, topicID, title, source)
	}
	if err != nil {
		if wasDeleted {
			if rollbackErr := unregisterTopic(topicID, topicUnregisterOpts{tombstone: true}); rollbackErr != nil {
				return errors.Join(err, fmt.Errorf("restore topic tombstone: %w", rollbackErr))
			}
		}
		return err
	}
	if wasDeleted {
		return nil
	}
	// tl1208: 常规补登同样走收点（前置插入语义不变，索引随写同步）。
	return registerTopic(scope, workspaceRoot, topicRegisterOpts{ensureProject: true}, topicID)
}

func saveTelemetry(path string, snapshot tabTelemetrySnapshot) error {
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

func loadTelemetry(path string) tabTelemetrySnapshot {
	b, err := readFileUTF8(path)
	if err != nil {
		return tabTelemetrySnapshot{Version: 3, ReadFiles: []ReadFileRecord{}}
	}
	var snapshot tabTelemetrySnapshot
	if err := json.Unmarshal(b, &snapshot); err == nil && (snapshot.Version > 0 || snapshot.ReadFiles != nil) {
		if snapshot.ReadFiles == nil {
			snapshot.ReadFiles = []ReadFileRecord{}
		}
		if snapshot.Usage.SessionCost == 0 && snapshot.Usage.SessionCostUsd > 0 {
			snapshot.Usage.SessionCost = snapshot.Usage.SessionCostUsd
		}
		// Lazy-migrate pre-CostQuote telemetry: keep original amount, mark legacy.
		// Never reconstruct wiped mixed-currency zeros from current price tables.
		if snapshot.Version < 3 && snapshot.Usage.CostLedger == nil && snapshot.Usage.SessionCost > 0 {
			q := billing.MigrateLegacyUsage(billing.LegacyUsageRecord{
				SessionCost:     snapshot.Usage.SessionCost,
				SessionCurrency: snapshot.Usage.SessionCurrency,
				EndedAt:         time.Now().UTC(),
			})
			ledger := billing.NewLedger()
			ledger.Add(q, billing.UsageTokens{
				PromptTokens:     snapshot.Usage.PromptTokens,
				CompletionTokens: snapshot.Usage.CompletionTokens,
			}, time.Now().UTC())
			snapshot.Usage.CostLedger = ledger
			total := ledger.Total(billing.NormalizeCurrency(snapshot.Usage.SessionCurrency))
			snapshot.Usage.SessionCostQuote = &total
			snapshot.Usage.SessionCostComplete = total.Complete
			snapshot.Version = 3
		} else if snapshot.Version < 3 && snapshot.Usage.SessionCost <= 0 && strings.TrimSpace(snapshot.Usage.SessionCurrency) != "" {
			// Explicit zero with currency: prior mixed-currency wipe — mark incomplete.
			q := billing.MigrateLegacyUsage(billing.LegacyUsageRecord{
				SessionCost:     0,
				SessionCurrency: snapshot.Usage.SessionCurrency,
			})
			snapshot.Usage.SessionCostQuote = &q
			snapshot.Usage.SessionCostComplete = false
			snapshot.Version = 3
		} else if snapshot.Version < 3 {
			snapshot.Version = 3
		}
		return snapshot
	}
	var records []ReadFileRecord
	if err := json.Unmarshal(b, &records); err != nil || records == nil {
		records = []ReadFileRecord{}
	}
	return tabTelemetrySnapshot{Version: 1, ReadFiles: records}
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

func normalizeTopicStatus(status string) string {
	switch status {
	case topicStatusThinking, topicStatusStreaming, topicStatusWaitingConfirmation, topicStatusBackgroundJob, topicStatusPaused, topicStatusAwaitingDelivery, topicStatusError, topicStatusDivergedRecovery:
		return status
	default:
		return ""
	}
}

func legacySessionMetaMatchesMigrationTarget(meta agent.BranchMeta, scope, workspaceRoot string) bool {
	if strings.TrimSpace(meta.TopicID) != "" {
		return false
	}
	return legacySessionScopeMatchesMigrationTarget(meta, scope, workspaceRoot)
}

func legacySessionScopeMatchesMigrationTarget(meta agent.BranchMeta, scope, workspaceRoot string) bool {
	metaScope := strings.TrimSpace(meta.Scope)
	if metaScope != "" && metaScope != scope {
		return false
	}
	metaRoot := normalizeProjectRoot(meta.WorkspaceRoot)
	if scope == "project" {
		return metaRoot == "" || sameProjectRoot(workspaceRoot, metaRoot)
	}
	return metaRoot == "" || sameProjectRoot(globalWorkspaceRoot(), metaRoot)
}

func cleanDesktopPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return filepath.Clean(path)
}

func sameDesktopPath(a, b string) bool {
	a = cleanDesktopPath(a)
	b = cleanDesktopPath(b)
	if a == "" || b == "" {
		return false
	}
	if os.PathSeparator == '\\' {
		return strings.EqualFold(a, b)
	}
	return a == b
}

// projectRootKey is the map-key form of a project root: cleaned, absolute,
// and case-folded on Windows — the same key form agent.CanonicalSessionPath
// uses for session paths, so equivalent spellings never split lookups.
func projectRootKey(root string) string {
	root = cleanDesktopPath(root)
	if os.PathSeparator == '\\' {
		return strings.ToLower(root)
	}
	return root
}

// restoreSessionTopicIndex heals a session file's sidebar index after the
// file landed. It returns the session path the heal ended at: a tl1331 (G11)
// empty-shell move relocates the file, and the caller must tell the session
// catalog about BOTH paths.
func restoreSessionTopicIndex(dir, sessionPath string) (string, error) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return sessionPath, nil
	}
	meta, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil {
		return sessionPath, err
	}
	if !ok || strings.TrimSpace(meta.TopicID) == "" {
		// The migration pass takes per-session meta locks itself, so it must
		// run outside the lock taken below.
		migrateLegacySessionsIntoGlobalTopics(dir)
		return sessionPath, nil
	}

	// tl1331 (G11 空壳自愈扩展): resolve ownership the same way the heal
	// below will, and before taking any meta lock relocate a 0-byte shell
	// whose registry owner is a project into the owning scope's session dir.
	// tl1283 healed the shell's meta + registration but left the file in the
	// global dir — the directory kept regenerating catalog_sessions(global,
	// T) rows, which shielded the leaked catalog topic row from SyncMetadata
	// cleanup forever (catalog_sessions 永存 → 清理豁免 → 永不收敛). Moving
	// the shell removes that fuel; catalog convergence then flows through the
	// existing removal path. Best-effort by contract: any failure logs and
	// heals in place, exactly as pre-tl1331. Content-bearing files never move
	// here — their placement is G9/G12 范畴，需用户确认，不归自动自愈裁决。
	shellScope := strings.TrimSpace(meta.Scope)
	shellRoot := strings.TrimSpace(meta.WorkspaceRoot)
	if shellScope != "global" && shellScope != "project" {
		if shellRoot == "" {
			shellScope = "global"
		} else {
			shellScope = "project"
		}
	}
	healedFrom := ""
	if healScope, healRoot := resolveTopicIndexTarget(shellScope, shellRoot, strings.TrimSpace(meta.TopicID)); healScope == "project" {
		moved, moveErr := moveEmptyShellSessionToScope(sessionPath, healRoot)
		if moveErr != nil {
			slog.Warn("desktop: empty shell stays in place after move failure; healing at original path",
				"path", sessionPath, "err", moveErr)
		} else if moved != sessionPath {
			healedFrom = sessionPath
			sessionPath = moved
			dir = filepath.Dir(moved)
		}
	}

	// Read-modify-write on the branch-meta sidecar: re-read and save under the
	// per-path meta lock so a concurrent save's revision bump can't land in
	// between and get rolled back by the write at the end.
	unlock, err := agent.LockSessionMetaPath(sessionPath)
	if err != nil {
		return sessionPath, err
	}
	defer unlock()
	meta, ok, err = agent.LoadBranchMeta(sessionPath)
	if err != nil {
		return sessionPath, err
	}
	if !ok || strings.TrimSpace(meta.TopicID) == "" {
		return sessionPath, nil
	}

	topicID := strings.TrimSpace(meta.TopicID)
	scope := strings.TrimSpace(meta.Scope)
	workspaceRoot := strings.TrimSpace(meta.WorkspaceRoot)
	if scope != "global" && scope != "project" {
		if workspaceRoot == "" {
			scope = "global"
		} else {
			scope = "project"
		}
	}
	if scope == "global" {
		workspaceRoot = ""
	} else {
		workspaceRoot = normalizeProjectRoot(workspaceRoot)
		if workspaceRoot == "" {
			scope = "global"
		}
	}
	// tl1283: meta 推导出的 global 落点先过唯一归属改道——项目归属的会话
	// （含 global 目录里的空壳误钉件）按注册表归属重钉 meta + 补登，补登与
	// 下方 meta 回写共用同一改道结果，杜绝「补登落了项目、meta 又钉回
	// global」的半程收敛。
	scope, workspaceRoot = resolveTopicIndexTarget(scope, workspaceRoot, topicID)
	if scope == "global" {
		workspaceRoot = ""
	} else {
		workspaceRoot = normalizeProjectRoot(workspaceRoot)
	}

	title := restoredSessionTopicTitle(dir, sessionPath, meta)
	if title == "" {
		title = defaultTopicTitle
	}
	if err := ensureTopicIndexed(scope, workspaceRoot, topicID, title, topicTitleSourceManual); err != nil {
		return sessionPath, err
	}

	if scope == "global" {
		meta.Scope = "global"
		meta.WorkspaceRoot = ""
	} else {
		meta.Scope = "project"
		meta.WorkspaceRoot = workspaceRoot
	}
	meta.TopicID = topicID
	meta.TopicTitle = title
	if err := agent.SaveBranchMetaPreserveUpdatedLocked(sessionPath, meta); err != nil {
		return sessionPath, err
	}
	if healedFrom != "" {
		invalidateTopicSessionIndexForPath(healedFrom)
	}
	invalidateTopicSessionIndexForPath(sessionPath)
	return sessionPath, nil
}

// moveEmptyShellSessionToScope relocates a 0-byte empty shell session file
// (plus its branch-meta sidecar) into the owning scope's session directory.
// Returns the path the shell lives at afterwards (input path when nothing
// moved). tl1331 (G11): the transcript is empty, so the move is lossless —
// the topic binding rides the meta, which the heal re-pins at the new path.
// On a meta-sidecar failure the transcript is rolled back so the shell never
// sits split across scopes.
func moveEmptyShellSessionToScope(sessionPath, workspaceRoot string) (string, error) {
	info, err := os.Stat(sessionPath)
	if err != nil {
		return sessionPath, err
	}
	if info.Size() != 0 {
		return sessionPath, nil
	}
	targetDir := desktopSessionDir(workspaceRoot)
	if sameDesktopPath(filepath.Dir(sessionPath), targetDir) {
		return sessionPath, nil
	}
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return sessionPath, err
	}
	target := filepath.Join(targetDir, filepath.Base(sessionPath))
	if _, statErr := os.Stat(target); os.IsNotExist(statErr) {
		// Name free — keep it.
	} else if statErr != nil {
		return sessionPath, statErr
	} else {
		// Name collision in the owning scope: an empty shell may take a fresh
		// name (topic binding rides the meta, not the filename).
		target = agent.NewSessionPath(targetDir, "")
	}
	if err := os.Rename(sessionPath, target); err != nil {
		return sessionPath, err
	}
	metaPath := agent.BranchMetaPath(sessionPath)
	_, statErr := os.Stat(metaPath)
	if os.IsNotExist(statErr) {
		slog.Info("desktop: empty shell session moved to owning scope (no meta sidecar)",
			"from", sessionPath, "to", target)
		return target, nil
	}
	if statErr != nil {
		_ = os.Rename(target, sessionPath)
		return sessionPath, statErr
	}
	if renameErr := os.Rename(metaPath, agent.BranchMetaPath(target)); renameErr != nil {
		if backErr := os.Rename(target, sessionPath); backErr != nil {
			return sessionPath, errors.Join(renameErr, fmt.Errorf("roll back shell move: %w", backErr))
		}
		return sessionPath, renameErr
	}
	slog.Info("desktop: empty shell session moved to owning scope",
		"from", sessionPath, "to", target)
	return target, nil
}

func restoredSessionTopicTitle(dir, sessionPath string, meta agent.BranchMeta) string {
	if title := storedSessionTopicTitle(dir, sessionPath, meta); title != "" {
		return title
	}
	if s, err := agent.LoadSession(sessionPath); err == nil {
		for _, msg := range s.Messages {
			if agent.IsUserAuthoredTurnMessage(msg) {
				if title := topicTitleFromText(agent.UserMessageText(msg)); title != "" {
					return title
				}
			}
		}
	}
	return ""
}

func storedSessionTopicTitle(dir, sessionPath string, meta agent.BranchMeta) string {
	if title := topicTitleFromText(meta.TopicTitle); title != "" {
		return title
	}
	return topicTitleFromText(loadSessionTitles(dir)[filepath.Base(sessionPath)])
}

func legacySessionTopicID(path string) string {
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
// topicSummary is used by ListProjectTree and mergeSessionInfos to track
// per-topic turn count and last activity.
type topicSummary struct {
	turns                int
	adoptedRecoveryTurns int
	lastActivityAt       int64
	hasNormalSession     bool
	hasRecoveryOnly      bool
	hasAdoptedRecovery   bool
}

func (s topicSummary) displayTurns() int {
	if s.adoptedRecoveryTurns > s.turns {
		return s.adoptedRecoveryTurns
	}
	return s.turns
}

// runtimeSessionStatus is one open or detached runtime session, as shown in
// the sidebar tree.
type runtimeSessionStatus struct {
	open    bool
	running bool
}

// topicHiddenAsRecoveryOnly keeps the legacy runtime fallback from creating a
// duplicate row for an idle recovery-only topic. The catalog-backed tree now
// supplies one logical row for recovery-only topics, and physical branches
// remain available from History.
func topicHiddenAsRecoveryOnly(summary topicSummary, pinned bool, runtimeSessions []runtimeSessionStatus) bool {
	if !summary.hasRecoveryOnly || summary.hasNormalSession || summary.hasAdoptedRecovery || pinned {
		return false
	}
	for _, session := range runtimeSessions {
		if session.open || session.running {
			return false
		}
	}
	return true
}

func topicSummaryKey(scope, workspaceRoot, topicID string) string {
	if scope == "global" {
		return "global::" + topicID
	}
	// Producers key by the live tab's root spelling while the sidebar keys by
	// the registry's canonical spelling; fold both so runtime status never
	// splits across equivalent roots.
	return "project:" + projectRootKey(workspaceRoot) + ":" + topicID
}

func projectSessionNodeKey(scope, sessionPath string) string {
	sum := sha256.Sum256([]byte(sessionRuntimeKey(sessionPath)))
	return scope + "_session_" + hex.EncodeToString(sum[:8])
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
	// context conversation otherwise reads as a few hundred "推理" tokens.
	SessionCacheHitTokens   int                                 `json:"sessionCacheHitTokens"`
	SessionCacheMissTokens  int                                 `json:"sessionCacheMissTokens"`
	SessionCompletionTokens int                                 `json:"sessionCompletionTokens"`
	SessionReasoningTokens  int                                 `json:"sessionReasoningTokens,omitempty"`
	SessionEstimated        bool                                `json:"sessionEstimated,omitempty"`
	RequestCount            int                                 `json:"requestCount"`
	ElapsedMs               int64                               `json:"elapsedMs"`
	SessionCost             float64                             `json:"sessionCost"`
	SessionCurrency         string                              `json:"sessionCurrency,omitempty"`
	SessionCostUsd          float64                             `json:"sessionCostUsd,omitempty"`
	SessionCostComplete     bool                                `json:"sessionCostComplete,omitempty"`
	SessionCostEstimated    bool                                `json:"sessionCostEstimated,omitempty"`
	SessionBillingMode      string                              `json:"sessionBillingMode,omitempty"`
	SessionCostQuote        *billing.CostQuote                  `json:"sessionCostQuote,omitempty"`
	Sources                 map[string]UsageSourceStats `json:"sources,omitempty"`
	Mock                    bool                                `json:"mock,omitempty"`
	ReadFiles               []ReadFileRecord            `json:"readFiles"`
	ChangedFiles            []ChangedFileInfo                   `json:"changedFiles"`
	ContextBudget           *ContextBudgetInfo                  `json:"contextBudget,omitempty"`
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
	// StandingMemoryTokens=跨会话记忆索引（session-context BackgroundMemory），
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

func normalizeTabMode(mode string) string {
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

func tabModeFromAxes(plan, autoApproveTools bool) string {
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

func tabModeHasPlan(mode string) bool {
	switch normalizeTabMode(mode) {
	case "plan", "plan-yolo":
		return true
	default:
		return false
	}
}

func tabModeHasAutoApproveTools(mode string) bool {
	switch normalizeTabMode(mode) {
	case "yolo", "plan-yolo":
		return true
	default:
		return false
	}
}

func currentTabMode(tab *WorkspaceTab) string {
	if tab == nil {
		return "normal"
	}
	if tab.Ctrl != nil {
		return tabModeFromAxes(tab.Ctrl.PlanMode(), tab.Ctrl.AutoApproveTools())
	}
	return normalizeTabMode(tab.mode)
}

func currentTabGoal(tab *WorkspaceTab) string {
	if tab == nil {
		return ""
	}
	if tab.Ctrl != nil {
		return tab.Ctrl.Goal()
	}
	return strings.TrimSpace(tab.goal)
}

func currentTabGoalStatus(tab *WorkspaceTab) string {
	if tab == nil {
		return control.GoalStatusStopped
	}
	if tab.Ctrl != nil {
		return tab.Ctrl.GoalStatus()
	}
	if strings.TrimSpace(tab.goal) != "" {
		return control.GoalStatusRunning
	}
	return control.GoalStatusStopped
}

func currentTabCollaborationMode(tab *WorkspaceTab) string {
	if tab == nil {
		return "normal"
	}
	if tabModeHasPlan(currentTabMode(tab)) {
		return "plan"
	}
	if strings.TrimSpace(currentTabGoal(tab)) != "" && currentTabGoalStatus(tab) == control.GoalStatusRunning {
		return "goal"
	}
	// 任务 711: this helper feeds the tab-strip TabMeta (ListTabs and the tab
	// events), and it used to be structurally incapable of saying "autopilot" —
	// the same X4 断点 B hole the composer path fixed in
	// tabRuntimeSnapshot.collaborationMode. An autopilot tab therefore reported
	// "normal" on the wire while the composer reported "autopilot" (the two
	// readers are NOT the same source), so the tab badge fell through to
	// toolApprovalMode=yolo (autopilot implies yolo) and showed red YOLO
	// instead of orange autopilot. Precedence mirrors the snapshot form:
	// plan > running goal > autopilot > normal.
	if tab.autopilot {
		return "autopilot"
	}
	return "normal"
}

func currentTabToolApprovalMode(tab *WorkspaceTab) string {
	if tab == nil {
		return control.ToolApprovalAsk
	}
	if tab.Ctrl != nil {
		return tab.Ctrl.ToolApprovalMode()
	}
	return normalizeToolApprovalMode(tab.toolApprovalMode)
}

// tabRuntimeSnapshot is a consistent under-a.mu copy of the per-tab fields
// that bound methods and rebuild paths need after releasing the lock. The
// build/rebuild goroutines write these fields under a.mu, so lock-free reads
// from other goroutines are data races (same class as the sessionLease race
// fixed for #5955). Controller methods are invoked on the snapshot's ctrl
// AFTER unlocking, never while holding a.mu.
type tabRuntimeSnapshot struct {
	ctrl                          control.SessionAPI
	sink                          *tabEventSink
	label                         string
	ready                         bool
	readOnly                      bool
	startupErr                    string
	scope                         string
	workspaceRoot                 string
	sessionPath                   string
	topicID                       string
	topicTitle                    string
	sharedHostKey                 string
	model                         string
	effort                        *string
	tokenMode, qualityFloor, mode string
	goal, toolApprovalMode        string
	// Autopilot settings for this tab (task 49): unattended run bounds and the
	// grace period before the reviewer answers an approval prompt.
	autopilot              bool
	autopilotMaxRuntime    time.Duration
	autopilotApprovalGrace time.Duration
	// Task 477: the ask-timeout sub-option travels with the snapshot so the
	// rebuild paths cannot drift from the toggle that set it.
	autopilotAskTimeoutEnabled bool
	autopilotAskWait           time.Duration
	// Task 544: the ask auto-continue switch travels with the snapshot too.
	autopilotAskAutoContinue bool
}

// normalizedTabRuntime is the internal, orthogonal runtime profile restored
// across controller rebuilds. Goal sidecars remain authoritative; legacyGoal is
// only a fallback for a running legacy Goal with no sidecar.
type normalizedTabRuntime struct {
	collaborationMode, toolApprovalMode, tokenMode string
	qualityFloor, legacyGoal                       string
}

// snapshotTabRuntimeLocked copies the racy per-tab fields. Callers must hold
// a.mu (read or write side).
func snapshotTabRuntimeLocked(tab *WorkspaceTab) tabRuntimeSnapshot {
	if tab == nil {
		return tabRuntimeSnapshot{}
	}
	return tabRuntimeSnapshot{
		ctrl:                       tab.Ctrl,
		sink:                       tab.sink,
		label:                      tab.Label,
		ready:                      tab.Ready,
		readOnly:                   tab.ReadOnly,
		startupErr:                 tab.StartupErr,
		scope:                      tab.Scope,
		workspaceRoot:              tab.WorkspaceRoot,
		sessionPath:                tab.SessionPath,
		topicID:                    tab.TopicID,
		topicTitle:                 tab.TopicTitle,
		sharedHostKey:              tab.SharedHostKey,
		model:                      tab.model,
		effort:                     cloneStringPtr(tab.effort),
		tokenMode:                  currentTabTokenMode(tab),
		qualityFloor:               tab.qualityFloor,
		mode:                       tab.mode,
		goal:                       tab.goal,
		toolApprovalMode:           tab.toolApprovalMode,
		autopilot:                  tab.autopilot,
		autopilotMaxRuntime:        tab.autopilotMaxRuntime,
		autopilotApprovalGrace:     tab.autopilotApprovalGrace,
		autopilotAskTimeoutEnabled: tab.autopilotAskTimeoutEnabled,
		autopilotAskWait:           tab.autopilotAskWait,
	}
}

func (s tabRuntimeSnapshot) currentMode() string {
	if s.ctrl != nil {
		return tabModeFromAxes(s.ctrl.PlanMode(), s.ctrl.AutoApproveTools())
	}
	return normalizeTabMode(s.mode)
}

func (s tabRuntimeSnapshot) currentGoal() string {
	if s.ctrl != nil {
		return s.ctrl.Goal()
	}
	return strings.TrimSpace(s.goal)
}

func (s tabRuntimeSnapshot) currentGoalStatus() string {
	if s.ctrl != nil {
		return s.ctrl.GoalStatus()
	}
	if strings.TrimSpace(s.goal) != "" {
		return control.GoalStatusRunning
	}
	return control.GoalStatusStopped
}

func (s tabRuntimeSnapshot) collaborationMode() string {
	if tabModeHasPlan(s.currentMode()) {
		return "plan"
	}
	if strings.TrimSpace(s.currentGoal()) != "" && s.currentGoalStatus() == control.GoalStatusRunning {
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
	if s.autopilot {
		return "autopilot"
	}
	return "normal"
}

func (s tabRuntimeSnapshot) currentToolApprovalMode() string {
	if s.ctrl != nil {
		return s.ctrl.ToolApprovalMode()
	}
	return normalizeToolApprovalMode(s.toolApprovalMode)
}

// normalizedRuntime reads live Controller state only after the App snapshot has
// released a.mu. Rebuild callers hold turnStartMu while invoking it, so all
// three axes and the legacy Goal fallback describe one admitted runtime state.
func (s tabRuntimeSnapshot) normalizedRuntime() normalizedTabRuntime {
	plan := tabModeHasPlan(normalizeTabMode(s.mode))
	approvalMode := normalizeToolApprovalMode(s.toolApprovalMode)
	goal := strings.TrimSpace(s.goal)
	goalStatus := control.GoalStatusStopped
	if goal != "" {
		goalStatus = control.GoalStatusRunning
	}
	if s.ctrl != nil {
		plan = s.ctrl.PlanMode()
		approvalMode = normalizeToolApprovalMode(s.ctrl.ToolApprovalMode())
		goal = strings.TrimSpace(s.ctrl.Goal())
		goalStatus = s.ctrl.GoalStatus()
	}

	qualityFloor := s.qualityFloor
	if qualityFloor == "" {
		qualityFloor = tabQualityFloor(s.workspaceRoot, "")
	}
	runtime := normalizedTabRuntime{
		collaborationMode: "normal",
		toolApprovalMode:  approvalMode,
		tokenMode:         boot.NormalizeTokenMode(s.tokenMode),
		qualityFloor:      qualityFloor,
	}
	switch {
	case plan:
		runtime.collaborationMode = "plan"
	case goal != "" && goalStatus == control.GoalStatusRunning:
		runtime.collaborationMode = "goal"
		runtime.legacyGoal = goal
	}
	return runtime
}

func (r normalizedTabRuntime) tabMode() string {
	return tabModeFromAxes(r.collaborationMode == "plan", r.toolApprovalMode == control.ToolApprovalYolo)
}

func applyNormalizedRuntimeToTabLocked(tab *WorkspaceTab, runtime normalizedTabRuntime) {
	if tab == nil {
		return
	}
	tab.mode = runtime.tabMode()
	tab.toolApprovalMode = normalizeToolApprovalMode(runtime.toolApprovalMode)
	tab.qualityFloor = runtime.qualityFloor
	if runtime.collaborationMode == "goal" {
		tab.goal = strings.TrimSpace(runtime.legacyGoal)
	} else {
		tab.goal = ""
	}
}

func normalizeToolApprovalMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case control.ToolApprovalAuto:
		return control.ToolApprovalAuto
	case control.ToolApprovalYolo, "full", "full-access", "bypass":
		return control.ToolApprovalYolo
	default:
		return control.ToolApprovalAsk
	}
}

func persistedToolApprovalMode(mode string) string {
	switch normalizeToolApprovalMode(mode) {
	case control.ToolApprovalAuto, control.ToolApprovalYolo:
		return normalizeToolApprovalMode(mode)
	default:
		return ""
	}
}

// persistedTabMode is the composer mode saved with a tab so it survives reload
// and app relaunch. plan, yolo, and plan-yolo are remembered (a restored yolo
// tab keeps its status-bar indicator); "normal" is the default and isn't
// persisted. (#3517)
func persistedTabMode(mode string) string {
	switch normalizeTabMode(mode) {
	case "plan", "yolo", "plan-yolo":
		return normalizeTabMode(mode)
	}
	return ""
}

func newTabID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := time.Now().UTC()
		return "tab_" + now.Format("20060102150405") + "_" + fmt.Sprintf("%09d", now.Nanosecond())
	}
	return "tab_" + hex.EncodeToString(b[:])
}

func newTopicID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		now := time.Now().UTC()
		return "topic_" + now.Format("20060102-150405") + "_" + fmt.Sprintf("%09d", now.Nanosecond())
	}
	return "topic_" + time.Now().UTC().Format("20060102-150405") + "_" + hex.EncodeToString(b[:])
}

func globalWorkspaceRoot() string {
	return filepath.Join(desktopConfigDir(), "global-workspace")
}

func ensureGlobalWorkspaceRoot() (string, error) {
	root := globalWorkspaceRoot()
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	return root, nil
}

func globalTabWorkspaceRoot() string {
	root, err := ensureGlobalWorkspaceRoot()
	if err != nil {
		return globalWorkspaceRoot()
	}
	return root
}

func loadPinnedTabSession(dir, sessionPath string) (*agent.Session, string, bool, error) {
	return loadPinnedTabSessionWithPreloadAndMigrationFallback(dir, sessionPath, loadedTabSession{}, true)
}

func loadPinnedTabSessionWithPreload(dir, sessionPath string, preloaded loadedTabSession) (*agent.Session, string, bool, error) {
	return loadPinnedTabSessionWithPreloadAndMigrationFallback(dir, sessionPath, preloaded, false)
}

func loadPinnedTabSessionWithPreloadAndMigrationFallback(dir, sessionPath string, preloaded loadedTabSession, allowMigrationFallback bool) (*agent.Session, string, bool, error) {
	path, ok := pinnedTabSessionPath(dir, sessionPath)
	if !ok && allowMigrationFallback {
		path, ok = migratedPinnedTabSessionPath(dir, sessionPath)
	}
	if !ok {
		return nil, "", false, nil
	}
	if agent.IsCleanupPending(path) {
		return nil, "", false, nil
	}
	if preloaded.matches(path) {
		if preloaded.Session != nil && len(preloaded.Session.Snapshot()) == 0 {
			return nil, path, true, nil
		}
		return preloaded.Session, path, true, nil
	}
	loaded, err := agent.LoadSession(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, path, true, nil
		}
		return nil, path, true, err
	}
	// An empty file (0 messages) is a pre-created placeholder, not a real
	// session to resume.  Treating it as valid would make ctrl.Resume replace
	// the executor's live session (with system prompt) with the empty one,
	// causing the saved transcript to lack the agent identity contract.
	if len(loaded.Snapshot()) == 0 {
		return nil, path, true, nil
	}
	return loaded, path, true, nil
}

func migratedPinnedTabSessionPath(dir, sessionPath string) (string, bool) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" || dir == "" || !filepath.IsAbs(sessionPath) {
		return "", false
	}
	if _, err := os.Stat(sessionPath); err == nil || !os.IsNotExist(err) {
		return "", false
	}
	base := filepath.Base(sessionPath)
	if base == "." || base == string(filepath.Separator) || !strings.HasSuffix(base, ".jsonl") {
		return "", false
	}
	path, _, err := validateSessionPath(dir, filepath.Join(dir, base))
	if err != nil {
		return "", false
	}
	return path, true
}

func pinnedTabSessionPath(dir, sessionPath string) (string, bool) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" || dir == "" {
		return "", false
	}
	path, _, err := validateSessionPath(dir, sessionPath)
	if err != nil {
		if filepath.IsAbs(sessionPath) {
			return "", false
		}
		base := filepath.Base(sessionPath)
		if base == "." || base == string(filepath.Separator) || !strings.HasSuffix(base, ".jsonl") {
			return "", false
		}
		path, _, err = validateSessionPath(dir, filepath.Join(dir, base))
		if err != nil {
			return "", false
		}
	}
	return path, true
}

func pinnedTabSessionPathForBuild(scope, workspaceRoot, targetDir, sessionPath string) (string, bool) {
	if path, ok := pinnedTabSessionPath(targetDir, sessionPath); ok {
		return path, true
	}
	// Before per-project storage, desktop tabs persisted exact paths under the
	// global session directory. Accept only that owned legacy root, and require
	// project ownership metadata before routing a project tab through it.
	legacyDir := config.SessionDir()
	path, ok := pinnedTabSessionPath(legacyDir, sessionPath)
	if !ok {
		return "", false
	}
	meta, hasMeta, err := agent.LoadBranchMeta(path)
	if strings.TrimSpace(scope) == "project" {
		if err != nil || !hasMeta || meta.Scope != "project" || !sameProjectRoot(meta.WorkspaceRoot, workspaceRoot) {
			return "", false
		}
	} else if err == nil && hasMeta && meta.Scope == "project" {
		return "", false
	}
	return path, true
}

type tabSessionMetaSnapshot struct {
	path, scope, workspaceRoot string
	topicID, topicTitle        string
	tokenMode, qualityFloor    string
	mode, toolApprovalMode     string
	goal                       string
}

func saveTabSessionMetaSnapshot(snap tabSessionMetaSnapshot) error {
	if strings.TrimSpace(snap.path) == "" {
		return nil
	}
	// Read-modify-write on the branch-meta sidecar: hold the per-path meta lock
	// so agent-side writers (autosave UpdateSessionMeta, in-flight markers)
	// can't interleave and drop fields.
	unlock, err := agent.LockSessionMetaPath(snap.path)
	if err != nil {
		return err
	}
	defer unlock()
	m, err := agent.EnsureBranchMetaLocked(snap.path)
	if err != nil {
		return err
	}
	scope := snap.scope
	workspaceRoot := snap.workspaceRoot
	if ownerScope, ownerRoot, _, ok := legacyMigrationTargetForDir(filepath.Dir(snap.path)); ok {
		if ownerScope == "project" {
			scope = ownerScope
			workspaceRoot = ownerRoot
		}
	}
	if scope == "project" {
		workspaceRoot = normalizeProjectRoot(workspaceRoot)
	} else {
		scope = "global"
		workspaceRoot = ""
	}
	m.Scope = scope
	m.WorkspaceRoot = workspaceRoot
	m.TopicID = snap.topicID
	m.TopicTitle = snap.topicTitle
	delivery := strings.TrimSpace(snap.qualityFloor) == control.QualityFloorDelivery
	m.QualityFloor, m.TokenMode, m.AgentPreset = "", boot.TokenModeFull, ""
	if delivery {
		m.QualityFloor, m.TokenMode, m.AgentPreset = control.QualityFloorDelivery, boot.TokenModeDelivery, boot.AgentPresetDelivery
	}
	m.Mode = persistedTabMode(snap.mode)
	m.ToolApprovalMode = persistedToolApprovalMode(snap.toolApprovalMode)
	m.Goal = strings.TrimSpace(snap.goal)
	if err := agent.SaveBranchMetaPreserveUpdatedLocked(snap.path, m); err != nil {
		return err
	}
	invalidateTopicSessionIndexForPath(snap.path)
	return nil
}

func tabSessionMetaPathForSession(runtimeDir, sessionDir, sessionPath string) string {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return ""
	}
	for _, dir := range []string{runtimeDir, sessionDir} {
		if resolved, ok := pinnedTabSessionPath(dir, sessionPath); ok {
			return resolved
		}
	}
	path := canonicalTabSessionPath(sessionPath)
	if filepath.IsAbs(path) {
		return path
	}
	return ""
}

type tabSessionProfile struct {
	tokenMode, qualityFloor, mode string
	toolApprovalMode, goal        string
}

func defaultTabSessionProfile() tabSessionProfile {
	return tabSessionProfile{
		tokenMode:        boot.TokenModeFull,
		mode:             "normal",
		toolApprovalMode: control.ToolApprovalAsk,
	}
}

func tabSessionProfileFromMeta(sessionPath string, meta agent.BranchMeta) tabSessionProfile {
	profile := defaultTabSessionProfile()
	// Prefer agent_preset/quality_floor; fall back to legacy token_mode.
	profile.tokenMode = boot.NormalizeTokenMode(meta.TokenMode)
	if meta.AgentPreset != "" {
		profile.tokenMode = boot.TokenModeFromAgentPreset(meta.AgentPreset)
	}
	switch {
	case strings.TrimSpace(meta.QualityFloor) != "":
		profile.qualityFloor = meta.QualityFloor
	case boot.NormalizeTokenMode(meta.TokenMode) == boot.TokenModeDelivery || meta.AgentPreset == boot.AgentPresetDelivery:
		profile.qualityFloor = control.QualityFloorDelivery
	default:
		profile.qualityFloor = control.QualityFloorStandard
	}
	profile.mode = normalizeTabMode(meta.Mode)
	profile.toolApprovalMode = normalizeToolApprovalMode(meta.ToolApprovalMode)
	if profile.toolApprovalMode == control.ToolApprovalAsk && tabModeHasAutoApproveTools(meta.Mode) {
		profile.toolApprovalMode = control.ToolApprovalYolo
	}
	profile.goal = runningTabSessionGoal(sessionPath, meta.Goal)
	return profile
}

func loadTabSessionProfile(sessionPath string) tabSessionProfile {
	meta, ok, err := agent.LoadBranchMeta(sessionPath)
	if err != nil || !ok {
		return defaultTabSessionProfile()
	}
	return tabSessionProfileFromMeta(sessionPath, meta)
}

func applyTabSessionProfile(tab *WorkspaceTab, profile tabSessionProfile) {
	if tab == nil {
		return
	}
	tab.qualityFloor = profile.qualityFloor
	tab.mode = normalizeTabMode(profile.mode)
	tab.toolApprovalMode = normalizeToolApprovalMode(profile.toolApprovalMode)
	if tab.toolApprovalMode == control.ToolApprovalAsk && tabModeHasAutoApproveTools(tab.mode) {
		tab.toolApprovalMode = control.ToolApprovalYolo
	}
	tab.mode = tabModeFromAxes(tabModeHasPlan(tab.mode), tab.toolApprovalMode == control.ToolApprovalYolo)
	tab.goal = strings.TrimSpace(profile.goal)
}

func persistedTabGoal(tab *WorkspaceTab) string {
	goal := strings.TrimSpace(currentTabGoal(tab))
	if goal == "" || currentTabGoalStatus(tab) != control.GoalStatusRunning {
		return ""
	}
	return goal
}

type tabSessionGoalState struct {
	Goal   string `json:"goal,omitempty"`
	Status string `json:"status,omitempty"`
	// Autopilot is the flag the run itself was started with (task 49 A2). Resuming
	// reads it instead of the current preferences so a restart continues the run
	// that existed, not one the settings would choose today.
	Autopilot bool `json:"autopilot,omitempty"`
}

// tabSessionAutopilot reports whether the persisted goal state says this run was
// unattended (task 49 A2). A missing or unreadable sidecar is not evidence of an
// unattended run, so it returns false and the tab keeps whatever the preferences
// decided at build time.
func tabSessionAutopilot(sessionPath string) bool {
	if strings.TrimSpace(sessionPath) == "" {
		return false
	}
	data, err := readFileUTF8(store.SessionGoalState(sessionPath))
	if err != nil {
		return false
	}
	var state tabSessionGoalState
	if err := json.Unmarshal(data, &state); err != nil {
		return false
	}
	return state.Autopilot && state.Status == control.GoalStatusRunning
}

func runningTabSessionGoal(sessionPath, fallback string) string {
	fallback = strings.TrimSpace(fallback)
	if fallback == "" {
		return ""
	}
	data, err := readFileUTF8(store.SessionGoalState(sessionPath))
	if err != nil {
		return fallback
	}
	var state tabSessionGoalState
	if err := json.Unmarshal(data, &state); err != nil {
		return fallback
	}
	switch state.Status {
	case control.GoalStatusRunning:
		if goal := strings.TrimSpace(state.Goal); goal != "" {
			return goal
		}
		return fallback
	case "", control.GoalStatusStopped:
		return ""
	default:
		return ""
	}
}

func canonicalTabSessionPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	if validPath, _, err := validateSessionPath(config.SessionDir(), path); err == nil {
		return validPath
	}
	// Project-scope sessions live outside config.SessionDir(), so validation
	// against it always fails. Still normalize the shape: without clean+abs,
	// the same file spelled with a different separator or a relative prefix
	// splits into distinct runtime keys.
	cleaned := filepath.Clean(path)
	if abs, err := filepath.Abs(cleaned); err == nil {
		return abs
	}
	return cleaned
}

func topicSessionMatchMatchesTarget(match topicSessionMatch, scope, workspaceRoot string) bool {
	if scope == "project" {
		return match.scope == "project" && sameProjectRoot(match.workspaceRoot, workspaceRoot)
	}
	return match.scope == "" || match.scope == "global"
}

type topicSessionFileSignature struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

type topicSessionMatch struct {
	path          string
	updatedAt     time.Time
	scope         string
	workspaceRoot string
}

type topicSessionDirIndex struct {
	signature []topicSessionFileSignature
	byTopic   map[string][]topicSessionMatch
}

// mergeSessionInfos merges one directory's session listing into the maps used by
// ListProjectTree. The result collection loop calls it serially.
func mergeSessionInfos(dir string, infos []agent.SessionInfo, titles map[string]string, sessionInfos map[string]agent.SessionInfo, sessionTitles map[string]string, topicSummaries map[string]topicSummary) {
	for _, info := range infos {
		sessionKey := sessionRuntimeKey(info.Path)
		if sessionKey != "" {
			sessionInfos[sessionKey] = info
			title := strings.TrimSpace(info.CustomTitle)
			if title == "" {
				title = titles[filepath.Base(info.Path)]
			}
			sessionTitles[sessionKey] = title
		}
		if strings.TrimSpace(info.TopicID) == "" {
			continue
		}
		key := topicSummaryKey(info.Scope, info.WorkspaceRoot, info.TopicID)
		summary := topicSummaries[key]
		lastActivityAt := info.LastActivityAt.UnixMilli()
		if sessionInfoIsAutomaticRecovery(info) {
			// A covered conflict copy duplicates its parent, so its turns must not
			// be added. Any branch with unique content keeps the topic visible.
			if sessionInfoIsUnmodifiedRecoveryCopy(info, dir) {
				summary.hasRecoveryOnly = true
			} else {
				summary.hasAdoptedRecovery = true
				if info.Turns > summary.adoptedRecoveryTurns {
					summary.adoptedRecoveryTurns = info.Turns
				}
			}
			if lastActivityAt > summary.lastActivityAt {
				summary.lastActivityAt = lastActivityAt
			}
			topicSummaries[key] = summary
			continue
		}
		summary.hasNormalSession = true
		summary.turns += info.Turns
		if lastActivityAt > summary.lastActivityAt {
			summary.lastActivityAt = lastActivityAt
		}
		topicSummaries[key] = summary
	}
}

func topicSessionDirKey(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

func topicSessionDirSnapshot(dir string) ([]topicSessionFileSignature, []string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	signature := []topicSessionFileSignature{}
	sessionNames := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		isSession := store.IsSessionTranscriptName(name)
		isMeta := strings.HasSuffix(name, store.SessionMetaFileSuffix)
		if !isSession && !isMeta {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		signature = append(signature, topicSessionFileSignature{
			Name:    name,
			Size:    info.Size(),
			ModTime: info.ModTime().UnixNano(),
		})
		if isSession {
			sessionNames = append(sessionNames, name)
		}
	}
	sort.Slice(signature, func(i, j int) bool {
		return signature[i].Name < signature[j].Name
	})
	sort.Strings(sessionNames)
	return signature, sessionNames, nil
}

func topicSessionIndexForDir(dir string) (topicSessionDirIndex, error) {
	key := topicSessionDirKey(dir)
	if key == "" {
		return topicSessionDirIndex{}, nil
	}
	signature, sessionNames, err := topicSessionDirSnapshot(key)
	if err != nil {
		if os.IsNotExist(err) {
			return topicSessionDirIndex{}, nil
		}
		return topicSessionDirIndex{}, err
	}
	topicSessionIndexCache.Lock()
	cached, ok := topicSessionIndexCache.byDir[key]
	if ok && slices.Equal(cached.signature, signature) {
		topicSessionIndexCache.Unlock()
		return cached, nil
	}
	topicSessionIndexCache.Unlock()

	index := topicSessionDirIndex{
		signature: signature,
		byTopic:   map[string][]topicSessionMatch{},
	}
	for _, name := range sessionNames {
		path := filepath.Join(key, name)
		meta, ok, err := agent.LoadBranchMeta(path)
		if err != nil || !ok {
			continue
		}
		topicID := strings.TrimSpace(meta.TopicID)
		if topicID == "" {
			continue
		}
		index.byTopic[topicID] = append(index.byTopic[topicID], topicSessionMatch{
			path:          path,
			updatedAt:     meta.UpdatedAt,
			scope:         meta.DefaultScope(),
			workspaceRoot: meta.WorkspaceRoot,
		})
	}

	topicSessionIndexCache.Lock()
	topicSessionIndexCache.byDir[key] = index
	topicSessionIndexCache.Unlock()
	return index, nil
}

func topicSessionIndexHasContentTopic(index topicSessionDirIndex, topicID string) bool {
	matches := index.byTopic[strings.TrimSpace(topicID)]
	for _, match := range matches {
		if sessionFileHasConversationContent(match.path) {
			return true
		}
	}
	return false
}

// topicSessionIndexHasForeignLeaseTopic reports whether any session file
// indexed under topicID is currently lease-held by a runtime other than this
// process. A blank topic can still be lease-held — its session lease keeper
// keeps a leftover blank tab's lease alive across a hide-to-tray close, and a
// stale-but-live holder blocks a genuinely new session from ever settling on
// this path. Reusing it anyway would make the "new" tab collide with that
// holder: every lease-gated switch (effort/model/token mode) would fail as if
// a foreign window owned it, and creating another "new" conversation would
// keep re-picking the same stuck topic (#6028, #6109).
func topicSessionIndexHasForeignLeaseTopic(index topicSessionDirIndex, topicID string) bool {
	matches := index.byTopic[strings.TrimSpace(topicID)]
	for _, match := range matches {
		if agent.SessionLeaseHeldByOtherRuntime(match.path) {
			return true
		}
	}
	return false
}

// topicIDForSessionPath reverse-maps a session file to its project-tree topic
// (id + workspace root) using the topic-session index. ok=false when the
// session has no indexed topic (catalog-only sessions, cleanup-pending
// entries, or an index that failed to build).
func topicIDForSessionPath(dir, sessionPath string) (topicID, workspaceRoot string, ok bool) {
	index, err := topicSessionIndexForDir(dir)
	if err != nil {
		return "", "", false
	}
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" {
		return "", "", false
	}
	for id, matches := range index.byTopic {
		for _, match := range matches {
			if match.path == sessionPath {
				return id, match.workspaceRoot, true
			}
		}
	}
	return "", "", false
}

func topicSessionMatches(dir, topicID string) []topicSessionMatch {
	index, err := topicSessionIndexForDir(dir)
	if err != nil {
		return nil
	}
	matches := index.byTopic[strings.TrimSpace(topicID)]
	if len(matches) == 0 {
		return nil
	}
	out := make([]topicSessionMatch, 0, len(matches))
	for _, match := range matches {
		if agent.IsCleanupPending(match.path) {
			continue
		}
		out = append(out, match)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func invalidateTopicSessionIndex(dir string) {
	key := topicSessionDirKey(dir)
	if key == "" {
		return
	}
	topicSessionIndexCache.Lock()
	delete(topicSessionIndexCache.byDir, key)
	topicSessionIndexCache.Unlock()
}

func invalidateTopicSessionIndexForPath(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	invalidateTopicSessionIndex(filepath.Dir(path))
}

// findTopicSession returns the most recently updated .jsonl file whose .meta
// carries the given topicID, using a directory-level sidecar index cache.
func findTopicSession(dir, topicID string) string {
	if topicID == "" || dir == "" {
		return ""
	}
	var bestPath string
	var bestTime time.Time
	for _, match := range topicSessionMatches(dir, topicID) {
		if match.updatedAt.After(bestTime) {
			bestTime = match.updatedAt
			bestPath = match.path
		}
	}
	return bestPath
}

type displayTurnBuffer struct {
	messages   []*bufferedHistoryMessage
	tools      map[string]string
	completion *eventwire.CompletionSummary
}

// HistoryMessage is one prior turn, for the frontend to repopulate its transcript
// after a reload.
type HistoryMessage struct {
	CompletionReceipt *eventwire.CompletionReceipt `json:"completionReceipt,omitempty"`
	CompletionSummary *eventwire.CompletionSummary `json:"completionSummary,omitempty"`
	TurnID            string                       `json:"turnId,omitempty"`
	Role              string                       `json:"role"`
	Content           string                       `json:"content"`
	Detail            string                       `json:"detail,omitempty"`
	Code              string                       `json:"code,omitempty"`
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

type tabModelApplicationState struct {
	startupRetry bool
	failure      *modelSettingsApplyFailure
}

// tabReconcileMemo is the stored outcome of one full reconcile plus the
// input fingerprint it was true under.
type tabReconcileMemo struct {
	key  tabReconcileMemoKey
	path string
	ok   bool
}

type turnSubmissionState struct {
	inFlight     bool
	submissionID string
}

// takeoverMirror forwards one local tab's events to the serve that used to own
// the session, so the remote tab keeps rendering, and watches the heartbeat
// responses for a reclaim request. One mirror per session key.
type takeoverMirror struct {
	host        Host
	key         string
	sessionPath string

	// sendMu serializes every binding user and writer: HTTP forwarding,
	// re-adoption, grant replacement, reverse reservation, and mirror-end.
	// Code holding sendMu may take mu; the inverse order is forbidden.
	sendMu          sync.Mutex
	mu              sync.Mutex
	tabID           string
	sink            *tabEventSink
	client          *http.Client
	record          takeoverServeRecord
	grant           takeoverGrant
	bindingRevision uint64
	queue           eventwire.MirrorQueue
	pendingReturn   *agent.SessionLease
	returnNextTry   time.Time
	returnBackoff   time.Duration
	releaseHandoff  func(*agent.SessionLease, string, string) error

	reclaimRequested    atomic.Bool
	returned            atomic.Bool
	stopping            atomic.Bool
	consecutiveFailures int32
	stop                chan struct{}
	done                chan struct{}
	wake                chan struct{}
	stopOnce            sync.Once
	detachOnce          sync.Once
}

// takeoverServeRecord is one resident serve discovered from this machine's
// remote state directory, reachable over loopback HTTP.
type takeoverServeRecord struct {
	slug  string
	state bootstrap.ServeState
	base  string
	token string
}

type takeoverGrant struct {
	SessionPath     string `json:"sessionPath"`
	MirrorID        string `json:"mirrorId"`
	HandoffID       string `json:"handoffId,omitempty"`
	ReturnHandoffID string `json:"returnHandoffId"`
	SourceWriterID  string `json:"sourceWriterId"`
	TargetWriterID  string `json:"targetWriterId"`
	Status          string `json:"status"`
}

type modelSettingsApplyFailure struct {
	controller control.SessionAPI
	revision   string
	message    string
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
	message   HistoryMessage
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

// tabMetaExtras is the per-tab cached snapshot of the MetaForTab fields that
// are too expensive to compute on the request path. It is keyed conservatively
// by the workspace root the values were computed for: a root mismatch serves
// empty values rather than another root's branch/capability. model keys the
// image-input computation so a model switch invalidates it without
// invalidating the (root-scoped) git branch or fallback setting.
type tabMetaExtras struct {
	workspaceRoot         string
	model                 string
	gitBranch             string
	imageInputEnabled     bool
	audioInputEnabled     bool // task 1008: gates the composer audio attachment entry
	videoInputEnabled     bool // tl1767: gates the composer video attachment entry
	visionFallbackEnabled bool
	fetchedAt             time.Time
}

// tabReconcileMemoKey is the fingerprint of every input the session-binding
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
type tabReconcileMemoKey struct {
	sessionPath   string
	scope         string
	workspaceRoot string
	topicID       string
	buildGen      uint64
	projectsStamp appstate.ConfigFileStamp
	orgStamp      appstate.ConfigFileStamp
	sessionStamp  appstate.ConfigFileStamp
	metaStamp     appstate.ConfigFileStamp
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
	Turns   []turnTraceRecord `json:"turns,omitempty"`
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

type desktopProject struct {
	Root             string         `json:"root"`
	Title            string         `json:"title,omitempty"`
	Color            string         `json:"color,omitempty"`
	ProjectGroup     string         `json:"projectGroup,omitempty"`
	Topics           []string       `json:"topics"`
	PinnedTopics     []string       `json:"pinnedTopics,omitempty"`
	ManualTopicOrder bool           `json:"manualTopicOrder,omitempty"`
	Groups           []desktopGroup `json:"groups,omitempty"`
	GroupsRevision   uint64         `json:"-"`
}

// turnTraceRecord 是一个回合的观测计数行（无正文、无路径，仅计数与毫秒
// 边界——与 metrics 既有隐私口径一致）。
type turnTraceRecord struct {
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
	FenceDrops   int64 `json:"fenceDrops,omitempty"`   // stream-fence 丢弃
	ReplaySkips  int64 `json:"replaySkips,omitempty"`  // replay 已渲染跳过
}

type desktopTabsFile struct {
	Tabs           []desktopTabEntry       `json:"tabs"`
	ActiveTab      string                  `json:"activeTab"`
	RemoteTabs     []desktopRemoteTabEntry `json:"remoteTabs,omitempty"`
	RemoteTabOrder []string                `json:"remoteTabOrder,omitempty"`
	TabOrder       []string                `json:"tabOrder,omitempty"`
}

type desktopGroup struct {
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

type desktopProjectFile struct {
	GlobalTitle            string         `json:"globalTitle,omitempty"`
	GlobalColor            string         `json:"globalColor,omitempty"`
	GlobalTopics           []string       `json:"globalTopics,omitempty"`
	GlobalPinnedTopics     []string       `json:"globalPinnedTopics,omitempty"`
	GlobalManualTopicOrder bool           `json:"globalManualTopicOrder,omitempty"`
	GlobalGroups           []desktopGroup `json:"globalGroups,omitempty"`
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
	ProjectGroups []desktopProjectGroup `json:"projectGroups,omitempty"`
	Projects      []desktopProject      `json:"projects"`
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
	sessionRuntimeStarting     SessionRuntimePhase = "starting"
	sessionRuntimeReady        SessionRuntimePhase = "ready"
	sessionRuntimeLeaseBlocked SessionRuntimePhase = "lease_blocked"
	sessionRuntimeFailed       SessionRuntimePhase = "failed"
	sessionRuntimeClosing      SessionRuntimePhase = "closing"
)


// desktopSessionRuntime is the process-local ownership record for one writable
// session. WorkspaceTab still carries compatibility projections of controller
// and lease fields while the desktop code migrates, but this registry is the
// authority that prevents a second local build from competing for the same
// session path.
//
// All fields are guarded by App.mu.
type desktopSessionRuntime struct {
	ID, Key, Epoch         string
	Phase                  SessionRuntimePhase
	Issue                  *SessionRuntimeIssue
	Owner                  *WorkspaceTab
	suppressStartupRestore bool
	readyCh                chan struct{}
}

// desktopProjectGroup is one project-group entity in the catalog, mirroring
// desktopGroup's nesting contract: parent references another project group's
// id, empty = top level. Hierarchy is display organization only (层级≠指挥权);
// a project references its group through the desktopProject.ProjectGroup id.
type desktopProjectGroup struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Parent    string `json:"parent,omitempty"`
	SortOrder int    `json:"sortOrder,omitempty"`
}

type desktopRemoteTabEntry struct {
	ID           string `json:"id"`
	HostID       string `json:"hostId"`
	Workspace    string `json:"workspace"`
	TopicTitle   string `json:"topicTitle,omitempty"`
	Model        string `json:"model,omitempty"`
	SessionName  string `json:"sessionName,omitempty"`
	SessionPath  string `json:"sessionPath,omitempty"`
	SessionReset bool   `json:"sessionReset,omitempty"`
}

type desktopTabEntry struct {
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

var sessionLeaseAcquireHookForTest func()

// ---- pinned_files.go recv methods ----
func (t *WorkspaceTab) setPinnedFiles(files []string) {
	t.setPinnedFilesState(files, nil)
}

func (t *WorkspaceTab) setPinnedFilesState(files, pendingLegacy []string) {
	if t == nil {
		return
	}
	t.pinnedFilesMu.Lock()
	t.PinnedFiles = append([]string(nil), files...)
	t.pendingLegacyPinnedFiles = append([]string(nil), pendingLegacy...)
	t.pinnedFilesMu.Unlock()
}

func (t *WorkspaceTab) pinnedFilesState() ([]string, []string) {
	if t == nil {
		return []string{}, []string{}
	}
	t.pinnedFilesMu.RLock()
	defer t.pinnedFilesMu.RUnlock()
	return append([]string{}, t.PinnedFiles...), append([]string{}, t.pendingLegacyPinnedFiles...)
}

func (t *WorkspaceTab) retainLegacyPinnedFiles(files []string) {
	normalized, err := normalizePinnedContextFiles(files)
	if err != nil {
		normalized = []string{}
	}
	t.setPinnedFilesState(normalized, files)
}

func (t *WorkspaceTab) pendingLegacyPinnedFilesForPersistence() []string {
	_, pending := t.pinnedFilesState()
	return pending
}

func (t *WorkspaceTab) clearPendingLegacyPinnedFiles() {
	if t == nil {
		return
	}
	t.pinnedFilesMu.Lock()
	t.pendingLegacyPinnedFiles = nil
	t.pinnedFilesMu.Unlock()
}

// PinFile updates the tab-local cache. Durable desktop mutations go through
// PinFileForTab so the session sidecar and controller change atomically.
func (t *WorkspaceTab) PinFile(relPath string) (PinnedFileInfo, error) {
	if t == nil {
		return PinnedFileInfo{}, errors.New("tab is nil")
	}
	clean, err := normalizePinnedRelPath(relPath)
	if err != nil {
		return PinnedFileInfo{}, err
	}
	files := t.GetPinnedFiles()
	if slices.Contains(files, clean) {
		build := buildPinnedContext(t.WorkspaceRoot, files)
		info, _ := pinnedInfoForPath(build.Infos, clean)
		return info, nil
	}
	if len(files) >= maxPinnedFileCount {
		return PinnedFileInfo{}, fmt.Errorf("at most %d files can be pinned", maxPinnedFileCount)
	}
	candidate := append(files, clean)
	candidate, err = normalizePinnedContextFiles(candidate)
	if err != nil {
		return PinnedFileInfo{}, err
	}
	build := buildPinnedContext(t.WorkspaceRoot, candidate)
	info, ok := pinnedInfoForPath(build.Infos, clean)
	if !ok {
		return PinnedFileInfo{}, errors.New("pinned file could not be inspected")
	}
	if info.Error != "" {
		return PinnedFileInfo{}, errors.New(info.Error)
	}
	t.setPinnedFiles(candidate)
	return info, nil
}

func (t *WorkspaceTab) UnpinFile(relPath string) error {
	if t == nil {
		return errors.New("tab is nil")
	}
	clean, err := normalizePinnedRelPath(relPath)
	if err != nil {
		return err
	}
	files := t.GetPinnedFiles()
	next := make([]string, 0, len(files))
	for _, path := range files {
		if path != clean {
			next = append(next, path)
		}
	}
	t.setPinnedFiles(next)
	return nil
}

func (t *WorkspaceTab) GetPinnedFiles() []string {
	if t == nil {
		return []string{}
	}
	t.pinnedFilesMu.RLock()
	defer t.pinnedFilesMu.RUnlock()
	return append([]string{}, t.PinnedFiles...)
}

func (t *WorkspaceTab) GetPinnedFilesInfo() []PinnedFileInfo {
	if t == nil {
		return []PinnedFileInfo{}
	}
	return buildPinnedContext(t.WorkspaceRoot, t.GetPinnedFiles()).Infos
}

// ---- session_lease_handoff.go recv methods ----
// handoffSessionLease acquires path and publishes it on the tab without
// releasing the previous lease. Recovery callbacks use the returned lease to
// retire the old path only after the current authority-guarded save returns.
func (t *WorkspaceTab) handoffSessionLease(path string) (*agent.SessionLease, error) {
	if t == nil || t.ReadOnly {
		return nil, nil
	}
	key := sessionRuntimeKey(path)
	if key == "" {
		return nil, nil
	}
	t.sessionLeaseMu.Lock()
	if t.sessionLease != nil && sessionRuntimeKey(t.sessionLease.Path()) == key {
		t.storeSessionLeaseRuntimeKey(key)
		t.sessionLeaseMu.Unlock()
		return nil, nil
	}
	lease, err := agent.TryAcquireSessionLease(key)
	if err != nil {
		t.sessionLeaseMu.Unlock()
		return nil, err
	}
	if hook := sessionLeaseAcquireHookForTest; hook != nil {
		hook()
	}
	old := t.sessionLease
	t.sessionLease = lease
	t.storeSessionLeaseRuntimeKey(key)
	t.sessionLeaseMu.Unlock()
	t.startTakeoverRequestWatcher(key)
	return old, nil
}

func (t *WorkspaceTab) swapSessionLease(lease *agent.SessionLease) *agent.SessionLease {
	if t == nil {
		return lease
	}
	t.sessionLeaseMu.Lock()
	old := t.sessionLease
	t.sessionLease = lease
	key := ""
	if lease != nil {
		key = sessionRuntimeKey(lease.Path())
	}
	t.storeSessionLeaseRuntimeKey(key)
	t.sessionLeaseMu.Unlock()
	if lease != nil {
		t.startTakeoverRequestWatcher(key)
	} else {
		t.stopTakeoverRequestWatcher()
	}
	return old
}

// startTakeoverRequestWatcher polls for a remote takeover request marker
// (<session>.takeover-request, written by the serve takeover endpoint) while
// this tab holds the session lease. When a request arrives the tab prompts;
// on accept (or headless) the tab ENTERS THE YIELDING STATE (539 route A):
// the lease is kept, the running turn finishes, then the lease is released
// with a handoff reservation and the marker flips to the yielded ack. The
// tab never cancels the turn here — only a forced request does (T3).
func (t *WorkspaceTab) startTakeoverRequestWatcher(path string) {
	if t == nil || t.takeoverWatchStop != nil {
		return
	}
	stop := make(chan struct{})
	t.takeoverWatchStop = stop
	go func() {
		marker := path[:len(path)-len(".jsonl")] + ".takeover-request"
		slog.Info("desktop: takeover watcher started", "path", path, "marker", marker)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if _, err := os.Stat(marker); err != nil {
					continue
				}
				raw, rerr := os.ReadFile(marker)
				if rerr != nil {
					continue
				}
				state := agent.ParseTakeoverMarker(string(raw))
				switch state.Kind {
				case agent.TakeoverMarkerKindForced:
					// Remote forced takeover (GC's double-gated button) in the
					// direct-serve topology: no desktop prompt — cancel and
					// yield (T3). The machine cancels the running turn.
					slog.Info("desktop: forced takeover request detected, yielding without prompt", "marker", marker)
					beginSessionYieldToTakeover(t, path, marker, true)
					return
				case agent.TakeoverMarkerKindPending, agent.TakeoverMarkerKindYielded:
					// A takeover already in flight (the gateway gate accepted
					// it, or this very tab's yield machine published the ack):
					// never double-prompt.
					continue
				case agent.TakeoverMarkerKindRequest:
					if sessionYieldActiveForTab(t) {
						// Our own yield machine is about to rewrite this
						// marker to pending; don't race it with a prompt.
						continue
					}
				default:
					continue
				}
				from := state.TargetWriterID
				takeoverBridgeMu.Lock()
				sink := takeoverPromptSink
				takeoverBridgeMu.Unlock()
				if sink == nil {
					// Headless: no prompt, but the yield still honors the
					// running turn (539: headless skips the dialog, not the
					// wait).
					slog.Info("desktop: takeover request detected, yielding (no prompt sink)", "marker", marker)
					beginSessionYieldToTakeover(t, path, marker, false)
					return
				}
				slog.Info("desktop: takeover request detected, prompting user", "marker", marker, "from", from)
				reply := registerTakeoverPending(marker)
				sink(takeoverDecisionReq{Marker: marker, Path: path, From: from, Reply: reply})
				promptTimeout := takeoverPromptTimeoutForTest
				select {
				case accept := <-reply:
					unregisterTakeoverPending(marker)
					if !accept {
						slog.Info("desktop: takeover request rejected by user", "marker", marker)
						_ = os.Remove(marker)
						continue // tab keeps its lease; keep watching
					}
					beginSessionYieldToTakeover(t, path, marker, false)
					return
				case <-time.After(promptTimeout):
					// Serve's takeover poll waits T2 for a PENDING yield; a
					// never-answered prompt must resolve as a refusal so the
					// remote side is not strung along.
					unregisterTakeoverPending(marker)
					slog.Info("desktop: takeover prompt timed out, refusing", "marker", marker)
					_ = os.Remove(marker)
				case <-stop:
					unregisterTakeoverPending(marker)
					return
				}
			}
		}
	}()
}

func (t *WorkspaceTab) stopTakeoverRequestWatcher() {
	if t == nil || t.takeoverWatchStop == nil {
		return
	}
	select {
	case <-t.takeoverWatchStop:
	default:
		close(t.takeoverWatchStop)
	}
	t.takeoverWatchStop = nil
}

// releaseSessionLeaseQuietly drops this tab's lease without touching
// persisted ReadOnly and without detaching the tab's terminal.
func (t *WorkspaceTab) releaseSessionLeaseQuietly() {
	if t == nil {
		return
	}
	t.sessionLeaseMu.Lock()
	old := t.sessionLease
	t.sessionLease = nil
	// Task 611: clear the runtime key like every other release path
	// (releaseSessionLease / releaseSessionLeaseForKey) — this is the single
	// convergence point that stops the takeover-request watcher and syncs the
	// 485 leak-sweeper tracker. Skipping it leaked one 3s os.Stat poller per
	// quiet-released tab for the rest of the process lifetime (a long-lived
	// desktop process only grows; in the test binary the leaked pollers were
	// the "leftover watcher" population every full-package goroutine dump
	// pointed at — 327/439/611 dumps alike).
	t.storeSessionLeaseRuntimeKey("")
	t.sessionLeaseMu.Unlock()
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


// sessionLeaseLeakSweepInterval is the sweeper cadence; reusing the detached
// idle release tick keeps the two backstops phase-aligned.
const sessionLeaseLeakSweepInterval = detachedIdleReleaseTick

// sessionLeaseLeakMinAge is how long a lease must sit orphaned before the
// sweeper acts: two release ticks, so an acquire still inside its
// registration middle window (acquired, not yet bound to a tab) can never be
// mistaken for a leak. Var only so tests can shrink the window; production
// keeps the two-tick buffer.
var sessionLeaseLeakMinAge = 2 * detachedIdleReleaseTick

// trackedSessionLease is one tab-bound lease. Holding the lease object is the
// whole point: without it the leaked OS handle is unreachable and the lock
// could only be broken by deleting the file out from under it.
type trackedSessionLease struct {
	tab   *WorkspaceTab
	lease *agent.SessionLease
}

var (
	sessionLeaseTrackerMu sync.Mutex
	sessionLeaseTracker   = map[string]trackedSessionLease{}
)

// syncSessionLeaseTracker mirrors every tab lease mutation into the tracker.
// Callers are the storeSessionLeaseRuntimeKey sites, all of which hold
// t.sessionLeaseMu; reading t.sessionLease here is safe under that same lock.
// A tab owns at most one tracked entry: rebinding to a new key retires the
// old entry, clearing the key (release/take) drops the tab's entries.
func syncSessionLeaseTracker(t *WorkspaceTab, key string) {
	sessionLeaseTrackerMu.Lock()
	defer sessionLeaseTrackerMu.Unlock()
	for k, entry := range sessionLeaseTracker {
		if entry.tab == t && (key == "" || k != key) {
			delete(sessionLeaseTracker, k)
		}
	}
	if key == "" || t == nil || t.sessionLease == nil {
		return
	}
	sessionLeaseTracker[key] = trackedSessionLease{tab: t, lease: t.sessionLease}
}

// PinnedFileInfo holds metadata about one pinned context file.
type PinnedFileInfo struct {
	Path          string `json:"path"`
	SizeBytes     int64  `json:"sizeBytes"`
	TokenEstimate int    `json:"tokenEstimate"`
	Error         string `json:"error,omitempty"`
}

var appTurnTraceHub = &turnTraceHub{sessions: map[string]*turnTraceSession{}}

func recordHistoryDisplayEvent(buffer *displayTurnBuffer, e event.Event) {
	switch e.Kind {
	case event.CompletionSummary:
		wire := eventwire.ToWire(e)
		buffer.completion = wire.Completion
	case event.TurnDone:
		wire := eventwire.ToWire(e)
		if wire.Receipt != nil || buffer.completion != nil {
			buffer.messages = append(buffer.messages, &bufferedHistoryMessage{message: HistoryMessage{
				Role: "notice", Code: "turn_result", Level: "info", TurnID: e.TurnID,
				CompletionReceipt: wire.Receipt, CompletionSummary: buffer.completion, CheckpointTurn: e.CheckpointTurn,
			}})
		}
	case event.Phase:
		if strings.TrimSpace(e.Text) != "" {
			buffer.messages = append(buffer.messages, &bufferedHistoryMessage{message: HistoryMessage{Role: "phase", Content: e.Text}})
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
				hm.message.MemoryCitations = append([]provider.MemoryCitation(nil), e.MemoryCitations...)
			}
		}
	case event.ToolDispatch:
		recordHistoryToolDispatch(buffer, e)
	case event.ToolResult:
		callID := strings.TrimSpace(e.Tool.ID)
		content := firstNonEmpty(e.Tool.Output, e.Tool.Err)
		display, errPreview := plannerToolResultDisplay(content, e.Tool.Err != "")
		if callID != "" {
			updateBufferedHistoryToolCallSummary(buffer.messages, callID, content)
		}
		toolName := e.Tool.Name
		if toolName == "" && buffer.tools != nil {
			toolName = buffer.tools[callID]
		}
		buffer.messages = append(buffer.messages, &bufferedHistoryMessage{message: HistoryMessage{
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
			buffer.messages = append(buffer.messages, &bufferedHistoryMessage{message: HistoryMessage{
				Role:            "notice",
				Level:           level,
				Content:         e.Text,
				Detail:          e.Detail,
				Code:            e.Code,
				Suggestion:      e.Suggestion,
				DecisionReceipt: cloneDecisionReceipt(e.DecisionReceipt),
			}})
		}
	}
}

const detachedIdleReleaseTick = 5 * time.Minute

func displayMessagesFromProjection(projection turnevent.PendingProjection) []HistoryMessage {
	var planner displayTurnBuffer
	var executor displayTurnBuffer
	for _, envelope := range projection.Events {
		e, ok := displayEventFromEnvelope(envelope)
		if !ok {
			continue
		}
		buffer := &executor
		if strings.TrimSpace(e.Source) == event.UsageSourcePlanner {
			buffer = &planner
		}
		recordHistoryDisplayEvent(buffer, e)
	}
	out := planner.materialize()
	interrupted := projection.Status == event.TurnInterrupted || projection.Status == event.TurnRecoveryRequired
	if !interrupted {
		out = append(out, executor.resultMessages()...)
	}
	if interrupted {
		out = append(out, executor.materialize()...)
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

func historyToolSummary(name, args, output string) string {
	if historyToolResultFailed(output) {
		return ""
	}
	a := parseHistoryToolArgs(args)
	switch name {
	case "write_file":
		if content := historyArgString(a, "content"); content != "" {
			return fmt.Sprintf("%d lines", historyLineCount(content))
		}
	case "edit_file":
		oldText := historyArgString(a, "old_string")
		newText := historyArgString(a, "new_string")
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
		return clipSingleLine(strings.SplitN(output, "\n", 2)[0], 80)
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
	out          map[string]string
	todos        []evidence.TodoItem
	latestTodoID string
}

func newHistoryTodoArgsState(successful map[string]bool) *historyTodoArgsState {
	return &historyTodoArgsState{successful: successful, out: map[string]string{}}
}

func (state *historyTodoArgsState) consume(m provider.Message) {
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
				state.out[state.latestTodoID] = args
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
				state.out[state.latestTodoID] = args
			}
		}
	}
}

func successfulHistoryToolCallIDs(msgs []provider.Message) map[string]bool {
	successful := map[string]bool{}
	for _, msg := range msgs {
		if msg.Role != provider.RoleTool || msg.ToolCallID == "" {
			continue
		}
		if !historyToolResultFailed(msg.Content) {
			successful[msg.ToolCallID] = true
		}
	}
	return successful
}

func historyToolResultFailed(content string) bool {
	content = strings.TrimSpace(content)
	return strings.HasPrefix(content, "error:") ||
		strings.HasPrefix(content, "blocked:") ||
		strings.HasPrefix(content, "Error:") ||
		strings.HasPrefix(content, "[error")
}

func clipHistoryToolPreview(s string) string {
	if len(s) <= historyToolPreviewLimit {
		return s
	}
	return strings.TrimSpace(clipStringBytes(s, historyToolPreviewLimit)) + "\n..."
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
	out := m.message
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

func (b *displayTurnBuffer) reset() {
	b.messages = nil
	b.tools = nil
	b.completion = nil
}

func (b *displayTurnBuffer) resultMessages() []HistoryMessage {
	var out []HistoryMessage
	for _, m := range b.messages {
		if m.message.Code == "turn_result" {
			out = append(out, m.materialize())
		}
	}
	return out
}

func (b *displayTurnBuffer) materialize() []HistoryMessage {
	if len(b.messages) == 0 {
		return nil
	}
	out := make([]HistoryMessage, 0, len(b.messages))
	for _, message := range b.messages {
		out = append(out, message.materialize())
	}
	return out
}

func controllerSessionDir(ctrl control.SessionAPI) string {
	if ctrl != nil {
		if dir := ctrl.SessionDir(); dir != "" {
			return dir
		}
	}
	return desktopSessionDir("")
}

func recordSessionPlannerDisplayForTurn(dir, sessionPath, turnID, userContent string, messages []HistoryMessage) error {
	if strings.TrimSpace(sessionPath) == "" || strings.TrimSpace(userContent) == "" || len(messages) == 0 {
		return nil
	}
	key := filepath.Base(sessionPath)
	turn := plannerDisplayTurn{
		TurnID:   strings.TrimSpace(turnID),
		UserHash: messageDisplayKey(userContent),
		Messages: cloneHistoryMessages(messages),
	}
	return updateSessionPlannerDisplays(dir, false, func(m sessionPlannerDisplayMap) bool {
		if turn.TurnID != "" {
			for i := range m[key] {
				if m[key][i].TurnID == turn.TurnID {
					m[key][i] = turn
					return true
				}
			}
		}
		m[key] = append(m[key], turn)
		return true
	})
}

// turnTraceSession 是一个会话的累计面：按 turnId 归并、按到达序成环
// （bounded window），快照幂等（不 drain——额外一次快照不丢记录）。
type turnTraceSession struct {
	order   []string // turnId 到达序，旧者先出窗
	byTurn  map[string]*turnTraceRecord
	iostate iostate.Snapshot
}

// turnTraceHub 是进程级 hub：sessionPath → 累计面。
type turnTraceHub struct {
	mu       sync.Mutex
	sessions map[string]*turnTraceSession
}

func (h *turnTraceHub) snapshotForSession(sessionPath string) *turnTraceSnapshotBlock {
	if sessionPath == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	s := h.sessions[sessionPath]
	if s == nil {
		return nil
	}
	block := &turnTraceSnapshotBlock{Iostate: iostate.CurrentSnapshot()}
	if len(s.order) == 0 {
		return block
	}
	block.Turns = make([]turnTraceRecord, 0, len(s.order))
	for _, id := range s.order {
		if rec := s.byTurn[id]; rec != nil {
			block.Turns = append(block.Turns, *rec)
		}
	}
	return block
}

func (s *tabEventSink) sessionGenerationSnapshot() uint64 {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessionGeneration
}

func (s *tabEventSink) submissionIDSnapshot() string {
	if s == nil {
		return ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.turn.submissionID
}

// 任务581: 事发（2026-10-07 11:42-11:43，580 诊断）用户提交在 desktop 受理链
// 某段卡死且全程零日志——turns ledger、会话 WAL、desktop.log 均无痕迹，事后只
// 能圈定区间无法定位段。这里给每条提交链的各段计时：超过 submitAdmissionSlowWarn
// 的段留一行 Warn（带 stage 名），把「卡在哪一段」变成下一次事故可以直接读出的
// 答案。纯观测：不改任何受理语义、不加锁、不设超时（有界失败模式是另一个决策）。

// submitAdmissionSlowWarn 是单段受理耗时留痕阈值。var 以便测试收窄。
var submitAdmissionSlowWarn = 2 * time.Second

func timedSubmitStage(stage string, fn func()) {
	start := time.Now()
	fn()
	if elapsed := time.Since(start); elapsed >= submitAdmissionSlowWarn {
		slog.Warn("desktop: submit admission stage slow", "stage", stage, "ms", elapsed.Milliseconds())
	}
}


func (t *WorkspaceTab) recordTurnStarted(now int64) int64 {
	t.telemMu.Lock()
	defer t.telemMu.Unlock()
	return t.usageTelemetry.BeginTurn(now)
}

func (t *WorkspaceTab) turnStartedAt() int64 {
	if t == nil {
		return 0
	}
	t.telemMu.Lock()
	defer t.telemMu.Unlock()
	return t.usageTelemetry.TurnStartedAt()
}

// setBinding reroutes the sink while invalidating correlations that were
// created for a different frontend tab.
func (s *tabEventSink) setBinding(tabID string, app *App, generation ...uint64) {
	s.mu.Lock()
	previous := s.tabID
	if s.tabID != tabID {
		s.turn.submissionID = ""
	}
	s.tabID = tabID
	if len(generation) > 0 {
		if s.sessionGeneration != generation[0] {
			s.turn.submissionID = ""
		}
		s.sessionGeneration = generation[0]
	}
	if app != nil {
		s.app = app
	}
	boundApp := s.app
	s.mu.Unlock()
	// Task 557: the same controller keeps emitting across a detach (tab closed,
	// session kept running) or a reattach onto another tab, so its running
	// foreground sub-agents move with the binding — otherwise the old tab's
	// entries would linger with no turn left to clear them. Runs outside the
	// sink lock; the registry mutex is never taken under s.mu.
	if previous != tabID {
		boundApp.moveForegroundSubagents(previous, tabID)
	}
}

func (s *tabEventSink) setSessionGeneration(generation uint64) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.sessionGeneration != generation {
		s.turn.submissionID = ""
	}
	s.sessionGeneration = generation
	s.mu.Unlock()
}


func (s *tabEventSink) setRuntimeEpoch(epoch string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.runtimeEpoch != epoch {
		s.turn.submissionID = ""
	}
	s.runtimeEpoch = epoch
	s.mu.Unlock()
}

func (s *tabEventSink) clearContext() {
	s.mu.Lock()
	s.ctx = nil
	// The #9601 context-less buffer is the second resting place for the same
	// stale events the runtimeEvents.Clear() below drains: events that arrived
	// in the ctx=nil window sit in pendingRuntimeEvents, and a reused sink's
	// setContext flushes them onto the new context — the small window of the
	// same #5352 "stale AI output bleeds into the visible session" shape this
	// method exists to prevent. Drop the buffer with the queue.
	s.pendingRuntimeEvents = nil
	s.turn.submissionID = ""
	s.mu.Unlock()
	s.runtimeEvents.Clear()
}

func firstSubmissionID(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}


type correlatedWireEventTab struct {
	wireEventTab
	SubmissionID string `json:"submissionId,omitempty"`
}

func toWireTabWithSubmission(e event.Event, tabID, runtimeEpoch, submissionID string, turnStartedAt int64, sessionGeneration ...uint64) any {
	wire := toWireTab(e, tabID, runtimeEpoch)
	if len(sessionGeneration) > 0 {
		wire.SessionGeneration = sessionGeneration[0]
	}
	if e.Kind == event.TurnStarted {
		wire.TurnStartedAt = turnStartedAt
	}
	if submissionID == "" {
		return wire
	}
	return correlatedWireEventTab{wireEventTab: wire, SubmissionID: submissionID}
}

// forwardEvent enqueues one local event for the mirror. Called from the tab
// sink's Emit; must never block the agent loop.
func (m *takeoverMirror) forwardEvent(e event.Event) {
	if m == nil {
		return
	}
	wired := eventwire.ToWire(e)
	m.mu.Lock()
	m.queue.Push(wired)
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}
