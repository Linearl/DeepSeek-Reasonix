package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/desktop/internal/desktop/procutil"
	"reasonix/internal/agent"
	"reasonix/internal/billing"
	"reasonix/internal/boot"
	"reasonix/internal/config"
	"reasonix/internal/control"
	"reasonix/internal/event"
	"reasonix/internal/plugin"
	"reasonix/internal/secrets"
	"reasonix/internal/store"
)

// Task 297: before a long conversation goes cold, compact it once while its
// prefix cache is still warm — one compaction fee now beats a full-price
// input on every later wake, and a switched model invalidates the whole
// prefix anyway (promptCacheKey carries modelRef). The pass is a desktop
// process tick, not a heartbeat prompt: the heartbeat engine only submits
// scheduled prompts into topics (heartbeat.go header contract) and the
// target conversations are idle — there is no turn to hang the work on.
//
// The loop always runs; every tick does a live config read, so the lab
// switch gates the behaviour with zero restart and the OFF path touches
// nothing but one config load (iron rule 2).

const coldCacheCompactTickInterval = 10 * time.Minute

// coldCacheCompactConfig is the effective knob set for one tick: file values
// fall back to the built-in defaults (600 KiB / 5h), mirroring the
// session_graph_cache_capacity 0-means-default pattern (task 196fix2).
type coldCacheCompactConfig struct {
	Enabled     bool
	MinBytes    int64
	IdleMinutes int
}

func loadColdCacheCompactConfig() coldCacheCompactConfig {
	cfg, err := config.Load()
	if err != nil || cfg == nil {
		return coldCacheCompactConfig{}
	}
	return normalizeColdCacheCompactKnobs(
		cfg.Agent.ExperimentalColdCacheCompact,
		cfg.Agent.ColdCacheCompactMinBytes,
		cfg.Agent.ColdCacheCompactIdleMinutes,
	)
}

// normalizeColdCacheCompactKnobs applies the file-value rules: 0/negative
// falls back to the built-in default (600 KiB / 5h) and never disables —
// only the switch does that (task 196fix2's 0-means-default pattern).
func normalizeColdCacheCompactKnobs(enabled bool, minBytes int64, idleMinutes int) coldCacheCompactConfig {
	out := coldCacheCompactConfig{Enabled: enabled, MinBytes: minBytes, IdleMinutes: idleMinutes}
	if out.MinBytes <= 0 {
		out.MinBytes = config.ColdCacheCompactMinBytesDefault
	}
	if out.IdleMinutes <= 0 {
		out.IdleMinutes = config.ColdCacheCompactIdleMinutesDefault
	}
	return out
}

// coldCacheCompactDecision is the whole policy in one testable function: it
// reports whether the pass should compact a session right now, and why not
// otherwise (the reason is the skip taxonomy the tick and the tests share).
//
// The once-per-cooling-window guard keys on LastActivityAt itself: an
// attempt is remembered together with the activity it was made for, so the
// same cooling window never compacts twice, while a conversation the user
// touches again and lets cool a second time stays eligible — that is the
// "compact before it goes cold, not in a loop" contract.
//
// Task 424 adds the park guard: a session whose last attempt ended in the
// terminal "no foldable region remains" class is parked for its current
// activity stamp — retrying cannot succeed until the session itself changes
// (a new write bumps LastActivityAt, which re-arms eligibility).
func coldCacheCompactDecision(enabled bool, now time.Time, lastActivityAt, lastOpenedAt, attemptedActivityAt, parkedActivityAt, sizeBytes int64, minBytes int64, idleMinutes int) (bool, string) {
	if !enabled {
		return false, "switch off"
	}
	if idleMinutes <= 0 || minBytes <= 0 {
		return false, "invalid config"
	}
	if lastActivityAt <= 0 {
		return false, "no activity stamp"
	}
	// Task 380-A: opening a conversation is a wake-up. The idle clock runs
	// from the later of (last activity, last open) so a cold session the user
	// just opened is not compacted synchronously on their wait path — that is
	// the 297 symptom this task fixes; the headless path covers it before.
	idleAnchor := lastActivityAt
	if lastOpenedAt > idleAnchor {
		idleAnchor = lastOpenedAt
	}
	idle := now.Sub(time.UnixMilli(idleAnchor))
	if idle < time.Duration(idleMinutes)*time.Minute {
		return false, "not idle long enough"
	}
	if sizeBytes < minBytes {
		return false, "context under size floor"
	}
	if parkedActivityAt == lastActivityAt {
		return false, "parked: no foldable region remains (re-arms on new activity)"
	}
	if attemptedActivityAt == lastActivityAt {
		return false, "already compacted this cooling window"
	}
	return true, "eligible"
}

// sessionContextBytes is the stored proxy for "how big is the visible
// context": live transcript + events, the same two files the task-333
// statistic card measures. It never errors — a missing file reads as zero
// (a session with no transcript is under any floor).
func sessionContextBytes(path string) int64 {
	var total int64
	if info, err := os.Stat(path); err == nil {
		total += info.Size()
	}
	if info, err := os.Stat(store.SessionEventLog(path)); err == nil {
		total += info.Size()
	}
	return total
}

type coldCacheCompactLoop struct {
	a    *App
	mu   sync.Mutex
	done map[string]int64 // session path -> LastActivityAt the attempt was made for
	// Task 424: parked records the terminal "no foldable region remains"
	// outcome the same way done records success — keyed by the LastActivityAt
	// the failed attempt was made for. A parked session is skipped until its
	// activity stamp changes (a new write re-arms it); the other failure
	// classes keep the per-tick retry.
	parked map[string]int64
	// Task 380-A/B: firstSeen records when this process first noticed a live
	// controller for a session (≈ open time, bounded by the tick interval);
	// inFlight marks a compact currently running so later ticks don't stack
	// duplicate passes on the same session (an in-flight pass runs to
	// completion, it is never interrupted).
	firstSeen map[string]int64
	inFlight  map[string]bool
	// tl2239: memoPath is the persisted copy of done/parked (empty = memory
	// only, the pre-tl2239 behaviour); memoLoaded gates the one-time restore;
	// memoSaveErr dedupes save-failure logs.
	memoPath    string
	memoLoaded  bool
	memoSaveErr string
	// headlessPass is a test seam over headlessCompactOne (nil = the real pass).
	headlessPass func(path, workspaceRoot string, sink event.Sink) error
}

// startColdCacheCompactLoop boots the unconditioned ticker: the lab switch is
// read live on every tick, so OFF costs one config read and never touches a
// session, while ON takes effect without a restart.
func (a *App) startColdCacheCompactLoop() {
	l := &coldCacheCompactLoop{
		a:         a,
		done:      make(map[string]int64),
		parked:    make(map[string]int64),
		firstSeen: make(map[string]int64),
		inFlight:  make(map[string]bool),
		memoPath:  coldCacheMemoPath(),
	}
	procutil.GoSafe("coldCacheCompactLoop", l.run, a.panicSink)
}

const (
	coldCacheCompactModeLive     = "live"
	coldCacheCompactModeHeadless = "headless"
)

// coldCacheUsageCapture collects the billable usage of one headless compact
// pass (task 380 sixth-acceptance accounting log). boot.Build wraps opts.Sink
// with the cost-quote sink, so Usage events arrive with CostQuote already
// priced from the billing catalog — the capture only sums. Non-usage events
// are dropped exactly like the event.Discard this replaces.
type coldCacheUsageCapture struct {
	mu               sync.Mutex
	promptTokens     int
	completionTokens int
	cacheHitTokens   int
	requests         int
	cost             billing.Money
	costKnown        bool
	costMixed        bool
	// tl2036 R1 验收①：本趟 pass 实际服务的 model ref（usage 事件自带），
	// 随完成日志落盘——实验室循环「摘要请求 model ref=对话模型」的运行时
	// 证据面（agent 侧 per-request readout 行 model_ref+summary_lane 为
	// 逐请求证据，两者互证）。多 ref 混跑（如 preFold 把个别请求翻进冷道）
	// 落 mixed 标记，不冒充单一 ref。
	servingRef      string
	servingRefMixed bool
}

func (c *coldCacheUsageCapture) Emit(e event.Event) {
	if c == nil || e.Kind != event.Usage || e.Usage == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.promptTokens += e.Usage.PromptTokens
	c.completionTokens += e.Usage.CompletionTokens
	c.cacheHitTokens += e.Usage.CacheHitTokens
	c.requests += e.Usage.RequestCount
	if ref := strings.TrimSpace(e.ModelRef); ref != "" {
		if c.servingRef == "" {
			c.servingRef = ref
		} else if c.servingRef != ref {
			c.servingRefMixed = true
		}
	}
	if e.CostQuote == nil {
		return
	}
	if !c.costKnown {
		c.cost, c.costKnown = e.CostQuote.Original, true
		return
	}
	if sum, err := billing.AddMoney(c.cost, e.CostQuote.Original); err == nil {
		c.cost = sum
	} else {
		c.costMixed = true
	}
}

// logFields renders the capture as slog fields for the accounting log. A nil
// capture (the live path) renders nothing — that pass's usage already lands in
// the session's own ledger, so the cost is not double-counted here.
func (c *coldCacheUsageCapture) logFields() []any {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	fields := []any{
		"usagePromptTokens", c.promptTokens,
		"usageCompletionTokens", c.completionTokens,
		"usageCacheHitTokens", c.cacheHitTokens,
		"usageRequests", c.requests,
	}
	// tl2036 R1 验收①：完成日志自带本趟服务的 model ref（headless 腿的
	// usage 事件归因）。live 腿 usage 不经过本 capture，ref 证据走 agent
	// 侧 per-request readout 行（model_ref + summary_lane）。
	if c.servingRef != "" {
		fields = append(fields, "usageModelRef", c.servingRef)
		if c.servingRefMixed {
			fields = append(fields, "usageModelRefsMixed", true)
		}
	}
	switch {
	case c.costMixed:
		fields = append(fields, "costMixedCurrency", true)
	case c.costKnown:
		fields = append(fields, "costAmount", c.cost.Float64(), "costCurrency", c.cost.Currency)
	}
	return fields
}

func (l *coldCacheCompactLoop) run() {
	ticker := time.NewTicker(coldCacheCompactTickInterval)
	defer ticker.Stop()
	for now := range ticker.C {
		l.tick(now)
	}
}

func (l *coldCacheCompactLoop) tick(now time.Time) {
	knobs := loadColdCacheCompactConfig()
	if !knobs.Enabled {
		return
	}
	// tl2239: past the OFF early-return above, restore the persisted stamps
	// once so a restart does not rescan sessions whose activity is unchanged.
	l.ensureMemoLoaded()
	active := l.a.activeTab()
	for _, meta := range l.a.ListSessions() {
		if meta.DeletedAt != 0 {
			continue
		}
		// Task 380-B: a tab the user is actively looking at is never a
		// compaction candidate — only background/cold tabs qualify.
		tab, ctrl := l.a.controllerForSessionPath(meta.Path)
		if tab != nil && tab == active {
			continue
		}
		l.mu.Lock()
		attempted := l.done[meta.Path]
		parked := l.parked[meta.Path]
		if ctrl != nil {
			if _, seen := l.firstSeen[meta.Path]; !seen {
				l.firstSeen[meta.Path] = now.UnixMilli()
			}
		}
		openedAt := l.firstSeen[meta.Path]
		busy := l.inFlight[meta.Path]
		l.mu.Unlock()
		if busy {
			// An in-flight pass runs to completion; never stack a second one.
			continue
		}
		size := sessionContextBytes(meta.Path)
		ok, _ := coldCacheCompactDecision(knobs.Enabled, now, meta.LastActivityAt, openedAt, attempted, parked, size, knobs.MinBytes, knobs.IdleMinutes)
		if !ok {
			continue
		}
		l.compactOne(meta.Path, meta.WorkspaceRoot, size, now.Sub(time.UnixMilli(meta.LastActivityAt)), meta.LastActivityAt)
	}
}

// compactOne runs the same pass as the "compact now" button — through the
// live controller when the session has one (task 380-B: background tabs
// only), or through the task-380 headless path when it does not. Either way
// the pass is marked in-flight so later ticks never stack a duplicate, and
// the attempt stamp is only written on success.
func (l *coldCacheCompactLoop) compactOne(path, workspaceRoot string, size int64, idle time.Duration, lastActivityAt int64) {
	l.mu.Lock()
	if l.inFlight[path] {
		l.mu.Unlock()
		return
	}
	l.inFlight[path] = true
	l.mu.Unlock()
	defer func() {
		l.mu.Lock()
		delete(l.inFlight, path)
		l.mu.Unlock()
	}()

	_, ctrl := l.a.controllerForSessionPath(path)
	// Task 380 sixth-acceptance accounting: every pass logs the trigger moment
	// (log timestamp; durationMs derives it), the target session, the
	// before/after context bytes and the catalog-priced cost of the summary
	// call. The usage capture only exists on the headless path — a live tab's
	// usage already lands in its own session ledger.
	started := time.Now()
	var usage *coldCacheUsageCapture
	mode := coldCacheCompactModeLive
	var err error
	if ctrl != nil {
		// tl2036 R1: the loop compacts sessions BEFORE they go cold — the
		// whole point is that the conversation prefix cache is still warm,
		// so the pass carries its own cold_cache label: the aligned replay
		// form rides the hot conversation-model lane (a switched model would
		// burn the prefix — promptCacheKey carries modelRef), and only a
		// miss-shaped request falls to the cold lane. Fold semantics are the
		// manual class, identical to the pre-tl2036 cold_batch label.
		err = ctrl.CompactForTrigger(l.a.ctx, "", agent.CompactionTriggerColdCache)
	} else {
		// Task 380 main fix: cold sessions with no live controller used to be
		// skipped forever, so the whole compaction landed on the user's wait
		// path when they opened the conversation. Build a throwaway headless
		// controller on the same compact chain instead — the user is not
		// present (idle >5h, background), so a background build here is the
		// cheap side of the trade.
		mode = coldCacheCompactModeHeadless
		usage = &coldCacheUsageCapture{}
		err = l.headlessCompact(path, workspaceRoot, usage)
	}
	duration := time.Since(started)
	if err != nil {
		// Task 424: the terminal "no foldable region remains" class parks the
		// session for its current activity stamp instead of retrying every
		// tick — the session state itself cannot yield a compaction, so the
		// old per-tick WARN turned into an endless 10-minute log burst (one
		// ~5s headless build per dead session). New activity bumps
		// LastActivityAt, which re-arms the pass.
		// tl2216 R2 B-2: the checkpoint no-reduction rejection joins the same
		// park class — the same view re-planned next tick produces the same
		// rejection, so parking (re-arm on new activity) replaces the per-tick
		// summary-request burn. The park reason names which terminal class
		// fired so the log answers "why did it stop retrying" in one line.
		if coldCacheCompactTerminal(err) {
			l.parkNoFoldable(path, lastActivityAt)
			parkReason := "nothing foldable left"
			if agent.CompactionDeterministicallyRejected(err) {
				parkReason = "fold cannot reduce the view (candidate rejected; re-plans on new activity)"
			}
			slog.Info("desktop: cold cache compact parked (re-arms on next session activity)",
				"path", path, "bytes", size, "mode", mode,
				"parkReason", parkReason,
				"idleMinutes", int(idle.Minutes()))
			return
		}
		// Failed passes stay invisible to the user (no dialog) and retry on
		// the next tick: the attempt stamp is only written on success, so a
		// transient provider error does not park the conversation until the
		// user touches it again. err 链可引入 provider/config 回显文本，日志边界
		// 统一脱敏（418 同一纪律；codeql[go/clear-text-logging]）。
		slog.Warn("desktop: cold cache compact failed (will retry next tick)",
			"path", path, "mode", mode, "bytes", size,
			"durationMs", duration.Milliseconds(), "err", secrets.RedactError(err))
		return
	}
	l.markDone(path, lastActivityAt)
	// Task 1077 (378-B2 ②)：headless 预热完成后立即释放该会话的物化数据
	// （graph cache 精准剔除），用完即走不积内存。live 路径（ctrl != nil）不
	// 走这里——live tab 的 Session 由 tab 自己管，关 tab 链（tabs.go）负责释放。
	// 开关关态 tick 在 knobs.Enabled 处早退，本函数根本不会被调用，逐字节不变。
	if mode == coldCacheCompactModeHeadless {
		l.releasePrewarmedSession(path)
	}
	fields := append([]any{
		"path", path, "mode", mode,
		"bytesBefore", size, "bytesAfter", sessionContextBytes(path),
		"idleMinutes", int(idle.Minutes()), "durationMs", duration.Milliseconds(),
	}, usage.logFields()...)
	slog.Info("desktop: cold cache compact completed", fields...)
}

// releasePrewarmedSession drops the process-wide materialized session data that
// the headless prewarm just touched: the session graph cache entry for this
// session (agent.InvalidateSessionGraph — the same precise invalidation the
// tab-close and detached-release paths use) plus any other session-scoped
// caches that would otherwise retain the replayed graph after the throwaway
// controller is gone. The prewarm build's ctrl.Close() already tore down the
// controller; what remains in the process is the shared cache, which is
// exactly what this function releases. Called only on the ON switch path
// (headless compact success), so the default-OFF state never runs it.
func (l *coldCacheCompactLoop) releasePrewarmedSession(path string) {
	freed, ok := agent.InvalidateSessionGraph(path)
	if !ok {
		return
	}
	slog.Info("desktop: released prewarmed session graph cache after cold compact",
		"path", path, "freed_bytes", freed)
}

// parkNoFoldable records the task-424 park stamp: the compact attempt for
// this LastActivityAt ended in the terminal no-foldable-region class, so the
// tick skips the session until its activity stamp changes. tl2239: the stamp
// is persisted so it survives a restart (same activity stamp = still parked).
func (l *coldCacheCompactLoop) parkNoFoldable(path string, lastActivityAt int64) {
	l.mu.Lock()
	l.parked[path] = lastActivityAt
	l.mu.Unlock()
	l.persistMemo()
}

// coldCacheCompactTerminal reports whether a compact failure is the task-424
// terminal class: the context is over the maintenance threshold with no
// foldable region left, so retrying over the unchanged session state can never
// succeed (task 297's missing termination condition). tl2216 R2 B-2 adds the
// checkpoint no-reduction rejection to the same class — the same view
// re-planned next tick produces the same oversized digest and the same guard
// rejection, so the old per-tick retry burned a full-price summary request
// every round (20261215 16:06/16:16/16:26, ~60s each). Every other failure
// class (provider errors, cancellations) stays retryable on the next tick.
func coldCacheCompactTerminal(err error) bool {
	// tl2369: the merge no-progress terminal class joins the same park
	// contract — the identical digests under the identical window re-produce
	// the identical no-progress verdict, so the per-tick retry is a pure
	// summary-request burn (the 20261210 08:39 现场 shape: 40,715 >= 40,715).
	return errors.Is(err, agent.ErrNoFoldableRegion) ||
		agent.CompactionDeterministicallyRejected(err) ||
		agent.CompactionMergeRecoveryExhausted(err)
}

// headlessCompactOne compacts a controller-less session: a throwaway
// boot.Build carries the session's saved state (SessionDir = the session's
// directory, same fold the restart checks use), runs the one compact pass on
// the standard chain, and closes. No sink output, no tab, no hydrate of any
// UI surface — the cost is one cold build plus the compaction itself, paid
// while the user is away instead of in front of them. sink collects the pass's
// billable usage for the task-380 accounting log; boot.Build wraps it with the
// cost-quote sink so usage arrives already priced from the billing catalog.
func (l *coldCacheCompactLoop) headlessCompactOne(path, workspaceRoot string, sink event.Sink) error {
	// tl2036 R1：本 headless 通道是 task-297 冷缓存循环的伴生腿，与 live
	// 路径（compactOne）同带 cold_cache 标签（tl2036 语义——对齐重放形态
	// 走对话模型命中还热的前缀缓存，miss 形态才落冷道）；标签只进回执/事件
	// 归因与分派车道，折叠核心对全部 manual 族标签一致（IsManualClassTrigger）。
	return l.a.headlessCompactWithTrigger(path, workspaceRoot, sink, agent.CompactionTriggerColdCache)
}

// headlessCompact runs the headless pass, through the test seam when one is
// installed (nil seam = the real pass).
func (l *coldCacheCompactLoop) headlessCompact(path, workspaceRoot string, sink event.Sink) error {
	if l.headlessPass != nil {
		return l.headlessPass(path, workspaceRoot, sink)
	}
	return l.headlessCompactOne(path, workspaceRoot, sink)
}

// headlessCompactWithTrigger is the shared headless pass behind the task-297
// loop (tl2036 R1: label cold_cache) and the tl2001 cold batch (label
// cold_batch): a throwaway boot.BuildWithAssembly on the session's saved
// state (tl2181: pool-integrated — acquire before, store after), one
// CompactForTrigger pass carrying the caller's entry label, then close. The
// label flows through to the receipt/events and the dispatch lane (only
// cold_batch forces the cold lane) — the fold core is identical for every
// manual-class label (agent.IsManualClassTrigger).
func (a *App) headlessCompactWithTrigger(path, workspaceRoot string, sink event.Sink, trigger string) error {
	sessionDir := filepath.Dir(path)
	// tl2181（根因 a 定谳）：headless 腿原先走裸 boot.Build——既不从 363A 装配
	// 复用池取，也不往池存。20261211 22:08-22:15 desktop.log 实证：一次 tick 对
	// ~60 个合格会话逐个全额冷建（assembly reuse prompt/memory/shell 全 false、
	// 无 hit 无 stored 行），每轮 3.4-6.7s prompt 全额组装 + 全量转录解码，
	// 8 分钟 121 轮——「切 tab 25 秒 5 轮完整 boot」的读数就是这条风暴。
	// 接入池后：命中同 root 条目跳过 prompt/skills/commands/hooks 发现
	// （tl1859 键=root-only，与 tab 构建同键），构建完成回存池，后续同 root
	// tab 构建/下一轮 headless pass 都转 hit。池冷时行为与原 boot.Build 同形。
	assemblyKey := runtimeAssemblyKeyForTab(workspaceRoot)
	gateRelease, _ := a.enterRuntimeAssemblyGate(assemblyKey)
	defer gateRelease()
	ctrl, assembly, err := boot.BuildWithAssembly(a.bootContext(), boot.Options{
		Sink:                     sink,
		RequireKey:               false,
		StatsSource:              "cold-cache-compact",
		SessionDir:               sessionDir,
		WorkspaceRoot:            workspaceRoot,
		MCPHostProfile:           plugin.HostProfileDesktopApps,
		CleanupPendingReconciler: a.reconcileDesktopCleanupPending,
		RuntimeReload: boot.RuntimeReload{
			ReuseAssembly: a.acquireRuntimeAssembly(assemblyKey),
			PreviousPlan:  boot.FullReusePlan(),
		},
	})
	if err != nil {
		return fmt.Errorf("headless build: %w", err)
	}
	defer ctrl.Close()
	a.storeRuntimeAssembly(assemblyKey, assembly)
	// The caller's label picks the dispatch lane + receipt attribution only
	// (fold core identical for every manual-class label): the task-297 loop's
	// headless leg rides cold_batch with its live path (tl2002), the tl2001
	// project-menu batch passes its own label through headlessCompactOne.
	return ctrl.CompactForTrigger(a.ctx, "", trigger)
}

// controllerForSessionPath finds the live tab/controller bound to a session
// path (identity comparison through sessionRuntimeKey, the same fold the
// restart and lease checks use). Callers must not hold a.Mu.
func (a *App) controllerForSessionPath(path string) (*WorkspaceTab, control.SessionAPI) {
	want := sessionRuntimeKey(path)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, tab := range a.tabs {
		if tab == nil || tab.Ctrl == nil {
			continue
		}
		if sp := tab.Ctrl.SessionPath(); sp != "" && sessionRuntimeKey(sp) == want {
			return tab, tab.Ctrl
		}
	}
	return nil, nil
}
