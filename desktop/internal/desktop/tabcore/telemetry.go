// Package tabcore hosts the desktop tab-core state and logic (tl1942 batch C).
//
// This file sinks the session usage telemetry family from package main's
// tabs.go: the per-tab usage/cost accumulator (SessionUsageStats) and its
// helpers. The WorkspaceTab struct keeps its field slots; their types now
// come from here, so domain packages can consume tab telemetry without
// importing the main package.
//
// Lock discipline (inherited verbatim from tabs.go): SessionUsageStats
// itself carries no lock — callers guard WorkspaceTab telemetry state via
// the tab's telemMu, acquired main-side. CacheTokenDelta and the clone /
// rebind helpers only touch their receiver and external billing/provider
// values, never App state.
package tabcore

import (
	"maps"
	"sort"

	"reasonix/internal/billing"
	"reasonix/internal/event"
	"reasonix/internal/provider"
)

// UsageSourceStats is the per-source (executor/planner/...) usage slice of a
// session's telemetry. Persisted inside SessionUsageStats JSON.
type UsageSourceStats struct {
	PromptTokens           int                `json:"promptTokens"`
	CompletionTokens       int                `json:"completionTokens"`
	TotalTokens            int                `json:"totalTokens"`
	ReasoningTokens        int                `json:"reasoningTokens"`
	CacheHitTokens         int                `json:"cacheHitTokens"`
	CacheMissTokens        int                `json:"cacheMissTokens"`
	CacheWriteTokens       int                `json:"cacheWriteTokens,omitempty"`
	CacheWriteBilledTokens float64            `json:"cacheWriteBilledTokens,omitempty"`
	Estimated              bool               `json:"estimated,omitempty"`
	RequestCount           int                `json:"requestCount"`
	SessionCost            float64            `json:"sessionCost,omitempty"`
	SessionCurrency        string             `json:"sessionCurrency,omitempty"`
	SessionCostUsd         float64            `json:"sessionCostUsd,omitempty"`
	CostQuote              *billing.CostQuote `json:"costQuote,omitempty"`
}

// SessionUsageStats is one tab session's cumulative usage/cost telemetry.
// Exported (JSON-tagged) fields persist to the session sidecar; the unexported
// tail is process-local bookkeeping that never persists.
type SessionUsageStats struct {
	PromptTokens     int `json:"promptTokens"`
	CompletionTokens int `json:"completionTokens"`
	TotalTokens      int `json:"totalTokens"`
	ReasoningTokens  int `json:"reasoningTokens"`
	CacheHitTokens   int `json:"cacheHitTokens"`
	CacheMissTokens  int `json:"cacheMissTokens"`
	CacheWriteTokens int `json:"cacheWriteTokens,omitempty"`
	// CacheWriteBilledTokens preserves provider-specific cache-write pricing
	// across persisted telemetry repricing without changing hit-rate totals.
	CacheWriteBilledTokens float64 `json:"cacheWriteBilledTokens,omitempty"`
	Estimated              bool    `json:"estimated,omitempty"`
	// LastUsedTokens is the executor-reported Context fill (prompt+completion)
	// from the most recent turn. It is persisted so the status bar / Context
	// panel can show a meaningful fill percentage after a session rebind
	// rebuilds the controller (which resets the in-memory executor state).
	LastUsedTokens int `json:"lastUsedTokens,omitempty"`
	// Per-turn token breakdown from the most recent turn. Persisted separately
	// from the cumulative totals above so the Context-panel donut chart and
	// type breakdown survive a session rebind (which resets executor.LastUsage).
	LastPromptTokens     int     `json:"lastPromptTokens,omitempty"`
	LastCompletionTokens int     `json:"lastCompletionTokens,omitempty"`
	LastReasoningTokens  int     `json:"lastReasoningTokens,omitempty"`
	LastCacheHitTokens   int     `json:"lastCacheHitTokens,omitempty"`
	LastCacheMissTokens  int     `json:"lastCacheMissTokens,omitempty"`
	LastEstimated        bool    `json:"lastEstimated,omitempty"`
	RequestCount         int     `json:"requestCount"`
	ElapsedMs            int64   `json:"elapsedMs"`
	SessionCost          float64 `json:"sessionCost,omitempty"`
	SessionCurrency      string  `json:"sessionCurrency,omitempty"`
	SessionCostUsd       float64 `json:"sessionCostUsd,omitempty"`
	// SessionCostComplete is false only for true anomalies (unrecoverable cost
	// facts); zero-priced segments stay complete with a partialPricedCount on
	// the session quote (tl1379 口径).
	SessionCostComplete bool `json:"sessionCostComplete,omitempty"`
	// CostLedger stores occurrence-time quotes keyed by model+source+fingerprint+rateDate.
	CostLedger *billing.Ledger `json:"costLedger,omitempty"`
	// SessionCostQuote is the aggregate quote for the current display currency.
	SessionCostQuote *billing.CostQuote          `json:"sessionCostQuote,omitempty"`
	Sources          map[string]UsageSourceStats `json:"sources,omitempty"`

	activeTurnStartedAt int64
	sourceSessionCache  map[string]sourceSessionCacheCounters
}

// BeginTurn opens the elapsed-time window if no turn is open and returns the
// effective window start (upstream: WorkspaceTab.recordTurnStarted, telemMu
// held by caller).
func (s *SessionUsageStats) BeginTurn(now int64) int64 {
	if s.activeTurnStartedAt == 0 {
		s.activeTurnStartedAt = now
	}
	return s.activeTurnStartedAt
}

// TurnStartedAt returns the open turn's window start (0 = no turn open).
func (s *SessionUsageStats) TurnStartedAt() int64 {
	return s.activeTurnStartedAt
}

// EndTurn folds the open turn's elapsed time into ElapsedMs (only when now is
// past the start; a backwards clock still clears the window) and closes it
// (upstream: WorkspaceTab.recordTurnDone).
func (s *SessionUsageStats) EndTurn(now int64) {
	if s.activeTurnStartedAt > 0 && now >= s.activeTurnStartedAt {
		s.ElapsedMs += now - s.activeTurnStartedAt
	}
	s.activeTurnStartedAt = 0
}

// FoldVolatileForSnapshot folds the open turn's elapsed time and clears the
// volatile per-snapshot state (active window + per-source cache-token dedupe
// anchor); neither ever persists (upstream: WorkspaceTab.telemetrySnapshot).
func (s *SessionUsageStats) FoldVolatileForSnapshot(now int64) {
	if s.activeTurnStartedAt > 0 {
		if now >= s.activeTurnStartedAt {
			s.ElapsedMs += now - s.activeTurnStartedAt
		}
		s.activeTurnStartedAt = 0
	}
	s.sourceSessionCache = nil
}

// SourceSessionCacheCounters is the per-source dedupe anchor for cache-token
// deltas (see CacheTokenDelta).
type SourceSessionCacheCounters struct {
	Hit  int
	Miss int
}

type sourceSessionCacheCounters = SourceSessionCacheCounters

// CloneSessionUsageStats deep-copies the maps of a SessionUsageStats value so
// snapshots handed to persistence / readers cannot race the live accumulator.
func CloneSessionUsageStats(in SessionUsageStats) SessionUsageStats {
	out := in
	if len(in.Sources) > 0 {
		out.Sources = make(map[string]UsageSourceStats, len(in.Sources))
		maps.Copy(out.Sources, in.Sources)
	}
	if len(in.sourceSessionCache) > 0 {
		out.sourceSessionCache = make(map[string]sourceSessionCacheCounters, len(in.sourceSessionCache))
		maps.Copy(out.sourceSessionCache, in.sourceSessionCache)
	}
	return out
}

// CacheTokenDelta returns the executor/planner cache-token delta against the
// per-source dedupe anchor, guarding against provider counter resets. Non
// executor/planner sources pass their values through untouched.
func (s *SessionUsageStats) CacheTokenDelta(source string, u *provider.Usage, sessionHit, sessionMiss int) (hit, miss int) {
	if u != nil {
		hit = u.CacheHitTokens
		miss = u.CacheMissTokens
	}
	if source != event.UsageSourceExecutor && source != event.UsageSourcePlanner {
		return hit, miss
	}
	if sessionHit+sessionMiss <= 0 {
		return hit, miss
	}
	if s.sourceSessionCache == nil {
		s.sourceSessionCache = map[string]sourceSessionCacheCounters{}
	}
	prev, ok := s.sourceSessionCache[source]
	s.sourceSessionCache[source] = sourceSessionCacheCounters{Hit: sessionHit, Miss: sessionMiss}
	if !ok {
		return sessionHit, sessionMiss
	}
	if sessionHit < prev.Hit || sessionMiss < prev.Miss {
		if hit+miss > 0 {
			return hit, miss
		}
		return sessionHit, sessionMiss
	}
	return sessionHit - prev.Hit, sessionMiss - prev.Miss
}

// RebindSourcesFromLedger projects per-source cost stats directly from the
// occurrence-time CostLedger via EntriesBySource() for the given display
// currency. This guarantees that switching display currency or applying a
// runtime wallet hint keeps per-source totals strictly bound to the session
// total, uses ISO currency codes, and never sums mixed currencies as float64.
func RebindSourcesFromLedger(usage *SessionUsageStats, display string) {
	if usage == nil || usage.CostLedger == nil || len(usage.CostLedger.Entries) == 0 {
		return
	}
	bySource := usage.CostLedger.EntriesBySource()
	if len(usage.Sources) == 0 && len(bySource) == 0 {
		return
	}
	if usage.Sources == nil {
		usage.Sources = make(map[string]UsageSourceStats, len(bySource))
	}
	display = billing.NormalizeCurrency(display)
	for source, src := range usage.Sources {
		entries := bySource[source]
		if len(entries) == 0 {
			src.CostQuote = nil
			src.SessionCost = 0
			src.SessionCostUsd = 0
			src.SessionCurrency = ""
			usage.Sources[source] = src
			continue
		}
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].Key < entries[j].Key
		})
		quotes := make([]billing.CostQuote, 0, len(entries))
		for _, ent := range entries {
			quotes = append(quotes, ent.Quote)
		}
		sq := billing.AggregateQuotes(quotes, display)
		src.CostQuote = &sq
		if sq.Selected != nil {
			src.SessionCost = sq.Selected.Float64()
			src.SessionCostUsd = src.SessionCost
			src.SessionCurrency = sq.LegacyCurrencyCode()
		} else {
			src.SessionCost = 0
			src.SessionCostUsd = 0
			src.SessionCurrency = ""
		}
		usage.Sources[source] = src
	}
}

// ReadFileRecord is one read_file observation persisted into tab telemetry.
type ReadFileRecord struct {
	Path      string `json:"path"`
	Turn      int    `json:"turn"`
	Time      int64  `json:"time"`
	Offset    int    `json:"offset,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}
