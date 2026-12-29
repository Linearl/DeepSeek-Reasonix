package effort

// fetch.go — effort 有界读机器（tl2087 自根 effort_fetch.go 随迁，语义保持）：
// 读缓存、stale-serve 快路径、单飞后台刷新、2s 超时回退、639/889 分段打点。
// 宿主面收敛在 FetchHost 端口（依赖倒置：域声明所需宿主能力，根侧
// effort_wiring.go 的 effortFetchHost 适配器实现；域内测试注入假宿主）。

import (
	"fmt"
	"log/slog"
	"sync"
	"time"

	"reasonix/internal/boottrace"
)

// readTimeout caps one synchronous effort re-fetch: the read behind the
// EffortForTab binding that the frontend awaits in the switch-tab ancillary
// batch (useController.ts "ancillary effort"). Task 421 field telemetry (n=7,
// 2026-09-30): the fetch was normally 431-1350ms (p99 ~1.4s) but bimodal, with
// 7.6s/14.8s outliers, because every read walked a full config.LoadForRoot
// disk load (including on-disk migration) plus a session-binding reconcile.
// Task 609 moved the read onto the per-root config snapshot
// (config_snapshot.go), so warm reads no longer pay a full load; the cap
// stays as the bound on whatever disk work remains (first load per root,
// reload after a config change, the session reconcile). On Windows an
// antivirus scan can still stall those reads for seconds; without a cap the
// whole tab switch waits on a sidebar value.
//
// 2s rationale: ~1.4x the observed p99, so a healthy read is virtually never
// cut off, while a bad sample is bounded at the cap instead of running 7-15s.
// Deliberately not a user-facing knob - no existing effort config surface
// carries timings - but a package-level constant the tests can bypass through
// the Fetcher's ReadLimitOverride. Task 148 (per-request effort) removed the
// switch-path rebuild and task 609 removed the read-path full config load;
// this fetch-path cap remains the last-resort bound and does not touch the
// boot chain.
const readTimeout = 2 * time.Second

// staleServeMaxAge bounds how long a cache entry may serve the task-1161 fast
// path (FreshCachedEffortForTab): an entry whose inputs still match and that
// is younger than this serves the caller immediately while a background
// refresh recomputes the real value. 15s rationale: the window only needs to
// cover one disk-congestion episode (the 2026-10-25 timeouts ran minutes, but
// those minutes were many separate reads each re-stalling on the same walk —
// with the task-1161 stamp fix a single walk completes once and the cache
// settles), while capping how stale a value config-file edits can show.
// Deliberately conservative: beyond the window the read falls back to the
// synchronous bounded path (task 421 semantics unchanged).
const staleServeMaxAge = 15 * time.Second

// breakdownLogMs is the threshold under which a task-639 effort read
// breakdown is not worth a log line, matching slowTabSwitchLogMs: tab
// switches happen constantly and the log should carry only the reads the user
// experiences as slow. After the task-639 memo a warm read is two os.Stat
// freshness checks plus in-memory resolution, so a line here means something
// regressed (snapshot reload, registry change, or disk stall).
const breakdownLogMs = 150

// Breakdown is the segment split for one completed effort read, the task-639
// answer to "what is left of the read" and the task-889 answer to "which step
// exactly". Top level: reconcile vs snapshot vs model resolve, as before.
// Task 889 adds the sub-splits so a congestion-window sample localizes
// without cross-reading the phase logs: memo/walk split reconcile into "memo
// key computation (settled path, disk stats)" vs "binding resolve + apply",
// and wait/stat/load split snapshot into "queued behind a sibling's load" vs
// "freshness stats" vs "LoadForRoot". afterTimeout pairs the line back to the
// 2s-cap warn for the same read (set when the cap fired before this
// completion), so grep finds both halves of one incident. (tl2087 cut&paste
// from root effortReadBreakdown.)
type Breakdown struct {
	TabID            string
	Total            time.Duration
	Reconcile        time.Duration
	Memo             time.Duration // part of reconcile: memo key compute + lookup
	Walk             time.Duration // part of reconcile: binding resolve + apply after a memo miss
	MemoHit          bool          // the memo served this read (walk = 0 by construction)
	Snapshot         time.Duration
	SnapshotWait     time.Duration // part of snapshot: per-root mutex wait
	SnapshotStat     time.Duration // part of snapshot: freshness fingerprints
	SnapshotLoad     time.Duration // part of snapshot: configLoadForRoot (0 when warm)
	SnapshotReloaded bool
	Resolve          time.Duration
	AfterTimeout     bool
}

// LogReadBreakdown emits the segment split for one effort read (see the
// root's currentProviderEntryForTab). The stage tag matches the frontend's
// switch-tab ancillary batch name so a "switch-tab:ancillary effort" timing
// line pairs with the Go-side breakdown of the same read. Threshold semantics
// unchanged (task 639): under breakdownLogMs the line stays silent.
func LogReadBreakdown(b Breakdown) {
	if b.Total.Milliseconds() < breakdownLogMs {
		return
	}
	slog.Info("desktop: effort read breakdown",
		"tab", b.TabID,
		"stage", "switch-tab:ancillary effort",
		"total_ms", b.Total.Milliseconds(),
		"reconcile_ms", b.Reconcile.Milliseconds(),
		"memo_ms", b.Memo.Milliseconds(),
		"reconcile_walk_ms", b.Walk.Milliseconds(),
		"memo_hit", b.MemoHit,
		"snapshot_ms", b.Snapshot.Milliseconds(),
		"snapshot_wait_ms", b.SnapshotWait.Milliseconds(),
		"snapshot_stat_ms", b.SnapshotStat.Milliseconds(),
		"snapshot_load_ms", b.SnapshotLoad.Milliseconds(),
		"resolve_ms", b.Resolve.Milliseconds(),
		"snapshot_reloaded", b.SnapshotReloaded,
		"after_timeout", b.AfterTimeout)
}

// Fingerprint is the tab-state part of one effort read's inputs: the entry
// resolution in the root's currentProviderEntryForTab reads the tab's model
// ref and effort override (and a rebuild bumps buildGeneration), so a cache
// entry may only fast-serve while this fingerprint still matches the tab.
// The config side of the inputs is covered by the age window
// (staleServeMaxAge) on top of the task-609 snapshot's own file-stamp
// invalidation. (tl2087 cut&paste from root effortServeFingerprint.)
type Fingerprint struct {
	ModelRef  string
	EffortOvr string // "" = no override (tab.effort nil)
	BuildGen  uint64
}

// cacheEntry is the last completed effort read for one tab, kept so a
// timed-out re-fetch can serve the previous value instead of blanking the
// control, and (task 1161) so a fresh-enough entry can serve immediately.
// Value semantics only: the next successful read overwrites it, and an
// abandoned (timed-out) read still lands here when it eventually finishes,
// which keeps the fallback as fresh as the source allows.
type cacheEntry struct {
	info EffortInfo
	at   time.Time
	fp   Fingerprint
}

// CompactionProbe is the narrow surface tl1702 consults: whether a compaction
// pass is in flight for this tab's controller. Same shape as
// compaction_state.go's probe — a fake or older controller without the
// capability simply reports "not compacting" (the pre-tl1702 behavior).
// (tl2087 cut&paste from root effortCompactionProbe.)
type CompactionProbe interface {
	CompactionRunning() bool
}

// FetchHost is the host surface the read machine needs (tl2087 端口形态，参照
// ManageSessionsHost 先例：端口在壳调用时逐次传入——无 init 时序、无全局态，
// 域内测试注入假宿主): the direct read itself, the tab-state fingerprint,
// the compaction probe, the tab notice lane and the task-889 phase-trail
// hooks (trail state stays host-side; observation only).
type FetchHost interface {
	// Compute is the unbounded direct read (the root's effortForTabDirect);
	// the Fetcher's ReadStub overrides it so tests can simulate a slow source
	// without real config disk I/O.
	Compute(tabID string) EffortInfo
	// FingerprintOf snapshots the tab-state inputs behind one effort read.
	// Empty/unknown tabs read as the zero fingerprint consistently, so the
	// active-tab form ("") behaves like any other key.
	FingerprintOf(tabID string) Fingerprint
	// CompactionRunning reports whether the tab's controller has a compaction
	// pass in flight (tl1702). No controller / no capability = false.
	CompactionRunning(tabID string) bool
	// Notice posts a fallback notice onto the tab (noticeForTab lane).
	Notice(tabID, msg string)

	// ── task-889 phase trail hooks（observability only；trail 状态留宿主）──
	BeginReadPhase(tabID string) uint64
	FinishReadPhase(tabID string, gen uint64)
	PhaseTrailString(tabID string, gen uint64) string
	MarkReadTimedOut(tabID string, gen uint64)
	ReadAfterTimeout(tabID string) bool
}

// Fetcher owns the effort read machine state (tl2087：根 App 上的
// effortCache/effortRefresh/override 字段整体随迁入域). The stub and the
// override fields are test-only (catalogReconcileHook convention: set before
// concurrent calls, zero/nil in production).
type Fetcher struct {
	// ReadStub replaces the host Compute for tests (nil in production).
	ReadStub func(tabID string) EffortInfo
	// ReadLimitOverride shortens the 2s cap for tests (0 = production const).
	ReadLimitOverride time.Duration
	// StaleServeAgeOverride shortens the stale-serve window for tests
	// (0 = production const).
	StaleServeAgeOverride time.Duration

	warmupOnce sync.Once

	cacheMu    sync.Mutex
	cache      map[string]cacheEntry
	refreshMu  sync.Mutex
	refreshing map[string]bool
}

// NewFetcher builds the empty machine. Production wires it into the App at
// construction; tests may build standalone ones against a fake host.
func NewFetcher() *Fetcher {
	return &Fetcher{}
}

// ForTab returns the effort control state for a tab. Task 1161 fast path: a
// cache entry whose input fingerprint (tab model/effort/build generation)
// still matches and that is younger than staleServeMaxAge serves immediately
// — the switch never waits on disk — while a single-flight background refresh
// recomputes the real value for the next read. Without a servable entry, the
// direct read runs on its own goroutine bounded by the read limit (task 421);
// if it exceeds the cap, the last cached value is served (or a defined
// default on the first read, before any cache exists) and a warn log plus a
// tab notice record the fallback, so a degraded sample is diagnosable instead
// of silently slow.
//
// tl1702: a running compaction pass is exactly the disk/queue-heavy window
// where the bounded read degrades noisiest — the 2s cap fires on reads
// QUEUED behind the summarizer's disk work and the fallback records a
// "timed out" notice for a value that was never wrong (the 20261119 板面
// 现场：压缩重活期 effort fetch 降级 default=auto+notice 刷屏). For the
// pass's duration the synchronous refresh is SKIPPED: serve the last
// completed read (value semantics, same trust as the timeout fallback) or
// the defined default on a first read, no notice either way, and the
// single-flight background refresh keeps the cache evolving — a
// post-compaction read takes the normal path again. The task-421 bounded
// read itself (cap, select, timeout branch) is untouched and still governs
// every non-compaction read.
func (f *Fetcher) ForTab(h FetchHost, tabID string) EffortInfo {
	if h.CompactionRunning(tabID) {
		info, _, ok := f.CachedEffortForTab(tabID)
		if !ok {
			info = EffortInfo{Current: "auto", Levels: []string{}}
		}
		f.SpawnRefresh(h, tabID)
		return info
	}
	if cached, ok := f.FreshCachedEffortForTab(h, tabID); ok {
		// Not logged: this is the healthy path (tab switches are constant,
		// see breakdownLogMs) — the refresh keeps the cache evolving
		// and a genuinely slow recompute still shows up in its own read.
		f.SpawnRefresh(h, tabID)
		return cached
	}
	limit := f.ReadLimit()
	// Task 889: register this attempt's in-flight phase trail; the timeout
	// branch renders it and flags it for the breakdown's after_timeout
	// pairing, and completion drops it (generation-checked).
	phaseGen := h.BeginReadPhase(tabID)
	// Buffered channel: once the timeout branch has returned, the late send
	// lands in the buffer and the goroutine exits - an abandoned read never
	// leaks on the send, and its store still lands.
	done := make(chan EffortInfo, 1)
	go func() {
		defer h.FinishReadPhase(tabID, phaseGen)
		fp := h.FingerprintOf(tabID)
		info := f.Compute(h, tabID)
		f.Store(h, tabID, info, fp)
		done <- info
	}()
	select {
	case info := <-done:
		return info
	case <-time.After(limit):
		// Task 889: snapshot the trail before flagging; "" means a newer
		// attempt replaced the record — no attribution beats the wrong one.
		phases := h.PhaseTrailString(tabID, phaseGen)
		h.MarkReadTimedOut(tabID, phaseGen)
		if cached, at, ok := f.CachedEffortForTab(tabID); ok {
			// A fallback hit is not an error for the caller - the switch must
			// go through - but it must leave a trace, or the bad samples that
			// motivated task 421 would stay invisible forever.
			attrs := []any{
				"tab", tabID,
				"limit", limit,
				"cache_age", time.Since(at).Round(time.Millisecond),
			}
			if phases != "" {
				attrs = append(attrs, "phases", phases)
			}
			slog.Warn("desktop: effort read timed out; serving cached value", attrs...)
			h.Notice(tabID, fmt.Sprintf("effort read timed out (>%s); showing last known value", limit))
			return cached
		}
		attrs := []any{"tab", tabID, "limit", limit}
		if phases != "" {
			attrs = append(attrs, "phases", phases)
		}
		slog.Warn("desktop: effort read timed out; no cached value, serving default", attrs...)
		h.Notice(tabID, fmt.Sprintf("effort read timed out (>%s); showing default", limit))
		return EffortInfo{Current: "auto", Levels: []string{}}
	}
}

// Warmup precomputes the effort read for restored tabs at boot (tl2502, the
// read-timeout family's fourth recurrence tl421→tl609→tl1161). Neither prior
// fix covers the cold first read: the task-1161 fast path needs an existing
// cache entry (empty at boot) and the task-609 snapshot still pays its first
// per-root load, so the first awaited read is the residual full-cost path
// (20261225 evidence: the abandoned read landed at 9.3s — reconcile 1.9s +
// snapshot load 7.2s — while both awaited reads hit the 2s cap with no cached
// fallback). Warmup runs the same compute in the background right after tab
// restore, warming the reconcile memo, the per-root snapshot and the cache
// entry before the first awaited read. A fingerprint change between warmup
// and read (a controller build bumping BuildGeneration) just falls back to
// the bounded read on an already-warm memo/snapshot — never worse than
// without the warmup. Sequential by design: one boot-disk walk at a time;
// Store stays fingerprint-guarded and SpawnRefresh single-flight.
func (f *Fetcher) Warmup(h FetchHost, tabIDs []string) {
	started := time.Now()
	warmed, skipped := 0, 0
	for _, tabID := range tabIDs {
		if tabID == "" {
			continue
		}
		if _, ok := f.FreshCachedEffortForTab(h, tabID); ok {
			skipped++
			continue
		}
		fp := h.FingerprintOf(tabID)
		f.Store(h, tabID, f.Compute(h, tabID), fp)
		warmed++
	}
	// One line per warmup round: the boot chain's proof that the cold-read
	// fix ran (grep pair for the effort-timeout family's field reports).
	end := time.Now()
	slog.Info("desktop: effort warmup",
		"tabs", len(tabIDs), "warmed", warmed, "skipped", skipped,
		"elapsed_ms", end.Sub(started).Milliseconds(), "boot_ms", boottrace.At(end))
}

// WarmupOnce runs Warmup exactly once per process (the boot-time gate; later
// calls are no-ops). The round state lives on the machine so the root keeps
// no extra App field (repolint struct-state budget).
func (f *Fetcher) WarmupOnce(h FetchHost, tabIDs []string) {
	f.warmupOnce.Do(func() { f.Warmup(h, tabIDs) })
}

// ReadLimit resolves the timeout for one read: the production constant,
// unless a test shortened it via ReadLimitOverride.
func (f *Fetcher) ReadLimit() time.Duration {
	if f.ReadLimitOverride > 0 {
		return f.ReadLimitOverride
	}
	return readTimeout
}

// Compute is the unbounded direct read; the stub exists so tests can simulate
// a slow source without real config disk I/O.
func (f *Fetcher) Compute(h FetchHost, tabID string) EffortInfo {
	if f.ReadStub != nil {
		return f.ReadStub(tabID)
	}
	return h.Compute(tabID)
}

// CachedEffortForTab reports the last completed read for tab regardless of
// freshness (the timeout fallback source).
func (f *Fetcher) CachedEffortForTab(tabID string) (EffortInfo, time.Time, bool) {
	f.cacheMu.Lock()
	defer f.cacheMu.Unlock()
	entry, ok := f.cache[tabID]
	if !ok {
		return EffortInfo{}, time.Time{}, false
	}
	return entry.info, entry.at, true
}

// StaleServeAge resolves the fast-path freshness window: the production
// constant, unless a test shortened it via StaleServeAgeOverride.
func (f *Fetcher) StaleServeAge() time.Duration {
	if f.StaleServeAgeOverride > 0 {
		return f.StaleServeAgeOverride
	}
	return staleServeMaxAge
}

// FreshCachedEffortForTab reports the cached effort for tab when it may serve
// the task-1161 fast path: the tab-state fingerprint still matches (an effort
// or model switch busts it, so a switched-to value can never be answered with
// the pre-switch one) and the entry is younger than the stale-serve window.
func (f *Fetcher) FreshCachedEffortForTab(h FetchHost, tabID string) (EffortInfo, bool) {
	fp := h.FingerprintOf(tabID)
	f.cacheMu.Lock()
	entry, ok := f.cache[tabID]
	f.cacheMu.Unlock()
	if !ok || entry.fp != fp {
		return EffortInfo{}, false
	}
	if time.Since(entry.at) > f.StaleServeAge() {
		return EffortInfo{}, false
	}
	return entry.info, true
}

// SpawnRefresh recomputes the effort for tab in the background after a
// fast-path serve, single-flighted per tab: concurrent serves join the
// in-flight refresh instead of stampeding one goroutine each. The refresh
// carries no phase trail and no timeout semantics — it is the cache's own
// upkeep, and its completion lands in Store like any read.
func (f *Fetcher) SpawnRefresh(h FetchHost, tabID string) {
	f.refreshMu.Lock()
	if f.refreshing == nil {
		f.refreshing = map[string]bool{}
	}
	if f.refreshing[tabID] {
		f.refreshMu.Unlock()
		return
	}
	f.refreshing[tabID] = true
	f.refreshMu.Unlock()
	go func() {
		defer func() {
			f.refreshMu.Lock()
			delete(f.refreshing, tabID)
			f.refreshMu.Unlock()
		}()
		fp := h.FingerprintOf(tabID)
		info := f.Compute(h, tabID)
		f.Store(h, tabID, info, fp)
	}()
}

// Store lands a completed read in the cache.
func (f *Fetcher) Store(h FetchHost, tabID string, info EffortInfo, fp Fingerprint) {
	// The result was computed under fp; if the tab state moved mid-read (an
	// effort/model switch landed while the disk crawled), the entry would
	// advertise the new fingerprint with the old value — drop it instead and
	// let the next read recompute under the settled state.
	if now := h.FingerprintOf(tabID); now != fp {
		return
	}
	f.cacheMu.Lock()
	defer f.cacheMu.Unlock()
	if f.cache == nil {
		f.cache = make(map[string]cacheEntry)
	}
	f.cache[tabID] = cacheEntry{info: info, at: time.Now(), fp: fp}
}
