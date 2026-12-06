package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/control"
)

// TabSessionEventsSize (task 997) is the current-conversation half of the
// overview events card: the byte size of THIS tab session's own event log.
// It is one os.Stat on the resolved log path — no walk, no sampler dependency
// — so the panel can refresh it on every save without a disk scan (the total
// half keeps riding the perf sampler's cached eventsMb walk, task 932).
// Missing tab / booting controller / no session yet / stat failure all report
// 0, which the frontend renders as a dash, never as a fake zero-size claim.
func (a *App) TabSessionEventsSize(tabID string) int64 {
	a.mu.RLock()
	tab, ok := a.tabs[tabID]
	var ctrl control.SessionAPI
	if ok && tab != nil {
		ctrl = tab.Ctrl
	}
	a.mu.RUnlock()
	if ctrl == nil {
		return 0
	}
	sp := strings.TrimSpace(ctrl.SessionPath())
	if sp == "" {
		return 0
	}
	// tl 1172 L2: 归档态按归档字节数计（明文优先，缺失回落 .zst）。
	return agent.SessionEventLogZstSize(sp)
}

// SessionEventsInventory lists every session across every known session
// directory with their event-log sizes (largest first) and the over-limit
// marks (task 333). Task 1073: the enumeration used to be a.ListSessions(),
// which only covers the ACTIVE tab's directory — the user's >50MiB count was
// 9 disk-wide but the panel only showed 3 because the other 6 sat in
// project/session directories the active tab does not own. The idle sweep
// already walks knownSessionDirs(); this now matches so the panel's count can
// reconcile with a disk-wide scan. Busy/open marks come from the same
// runtime+lease facts the sweep uses (cross-directory), not just the active
// tab's "open" flag.
func (a *App) SessionEventsInventory() SessionEventsInventoryView {
	cfg, loadErr := config.Load()
	// 任务 1073 面板值一致性：loadErr 时三个字段全部落回默认/manual，与
	// eventsRotationJudgmentFrom(nil) 同一取值口径——此前 mode 默认 manual
	// 而 factor 落回 DefaultFactor(4.0)、cap 落回 0，与 config 生效值
	// (auto,3.0,50) 出现过用户看到的「4/0 vs 3/50」错位。
	mode := config.EventsAutoRotationManual
	factor := config.EventsRotationFactorDefault
	var capMB int64
	if loadErr == nil {
		mode = config.EventsAutoRotationMode(cfg)
		factor, capMB = eventsRotationJudgmentFrom(cfg)
	}
	view := SessionEventsInventoryView{Entries: []SessionEventsEntry{}, Mode: mode, Factor: factor, CapMB: capMB}
	// Task 1073: cap=0 in auto mode means the idle sweep is off; say so instead
	// of silently disabling the maintenance rewrite.
	view.IdleSweepOff = mode == config.EventsAutoRotationAuto && capMB == 0
	for _, meta := range a.allSessionMetasAcrossDirs() {
		if meta.DeletedAt != 0 {
			continue
		}
		eventsBytes := agent.SessionEventLogZstSize(meta.Path)
		liveBytes := int64(0)
		if info, err := os.Stat(meta.Path); err == nil {
			liveBytes = info.Size()
		}
		name := sessionEventsDisplayTitle(a.localizedTopicTitle(meta.TopicTitle, topicTitleSourceAuto), meta.Title, meta.Preview, meta.Path)
		// Task 345: an open tab keeps this process's lease on the session and
		// any live lease record (foreign writer, serve, or stale holder)
		// blocks CompactSessionFile - surface it before the click.
		busy := meta.Open
		if !busy {
			if _, ctrl := a.controllerForSessionPath(meta.Path); ctrl != nil {
				busy = true
			} else if info, leaseErr := agent.LoadSessionLeaseInfo(meta.Path); leaseErr == nil && info != nil {
				busy = true
			}
		}
		ratio := float64(0)
		if liveBytes > 0 {
			ratio = float64(eventsBytes) / float64(liveBytes)
		}
		entry := SessionEventsEntry{
			Path:        meta.Path,
			Name:        name,
			EventsBytes: eventsBytes,
			LiveBytes:   liveBytes,
			Ratio:       ratio,
			OverLimit:   agent.EventsLogAboveThreshold(eventsBytes, liveBytes, factor, capMB),
			Open:        meta.Open,
			Busy:        busy,
		}
		sessionEventsEntryJudgment(&entry, mode, capMB)
		if entry.OverLimit {
			view.OverCount++
		}
		view.Entries = append(view.Entries, entry)
	}
	// Over-limit first (largest), then the rest by size — the card shows the
	// top three names directly off this order.
	sort.SliceStable(view.Entries, func(i, j int) bool {
		a, b := view.Entries[i], view.Entries[j]
		if a.OverLimit != b.OverLimit {
			return a.OverLimit
		}
		return a.EventsBytes > b.EventsBytes
	})
	return view
}

// allSessionMetasAcrossDirs enumerates every session across every known
// session directory (task 1073 panel enumeration), deduplicating by cleaned
// path so a session reachable from two directories is only counted once.
// Sessions whose listSessionsFromDir probe errors (a damaged sidecar, a
// directory mid-reconcile) are skipped with their error surfaced by the
// caller's own logging; a directory error is skipped the same way the sweep
// skips it.
func (a *App) allSessionMetasAcrossDirs() []SessionMeta {
	seen := make(map[string]bool)
	out := []SessionMeta{}
	for _, dir := range a.knownSessionDirs() {
		for _, meta := range a.listSessionsFromDir(dir, "") {
			key := strings.ToLower(filepath.Clean(meta.Path))
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, meta)
		}
	}
	return out
}

// sessionEventsName resolves a display name for a path from the current list.
// tl 1076: the panel and the per-row repair result share this single chain, so
// a compact result row names the same topic the inventory card just showed
// (pre-1076 the two disagreed whenever the session carried no custom title).
func (a *App) sessionEventsName(path string) string {
	for _, meta := range a.ListSessions() {
		if meta.Path != path {
			continue
		}
		return sessionEventsDisplayTitle(a.localizedTopicTitle(meta.TopicTitle, topicTitleSourceAuto),
			meta.Title, meta.Preview, meta.Path)
	}
	return ""
}

// CompactSessionEvents runs the task-333 "repair this session" action on one
// session. Lease acquisition inside agent.CompactSessionFile is the idleness
// check: a busy session lands in Error+Skipped and — unlike a Go-style error
// return — the result still reaches the UI, because Wails discards a (res,
// err) pair whenever err is non-nil (review finding). before/after are the
// exact file sizes the rewrite saw; the error return stays reserved for
// failures that produce no result at all.
func (a *App) CompactSessionEvents(path string) (SessionEventsCompactResult, error) {
	res := SessionEventsCompactResult{Path: path, Name: a.sessionEventsName(path), Round: 1}
	start := time.Now()
	before, after, err := agent.CompactSessionFile(path)
	res.ElapsedMs = time.Since(start).Milliseconds()
	res.Before, res.After = before, after
	res.Freed = before - after
	if err != nil {
		res.Error = err.Error()
		res.Skipped = isSessionNotIdle(err)
	}
	return res, nil
}

// CompactAllSessionEvents re-runs the scan→compact loop until no session is
// over the judgment threshold or the round budget is spent (task 333's
// multi-round slimmer). Busy sessions are listed as skipped, a failing session
// never stops the rest, and a round that frees nothing ends the loop early —
// the budget exists so a pathological case can never spin.
func (a *App) CompactAllSessionEvents(maxRounds int) []SessionEventsCompactResult {
	return runEventsRepairRounds(maxRounds, a.SessionEventsInventory, agent.CompactSessionFile)
}
