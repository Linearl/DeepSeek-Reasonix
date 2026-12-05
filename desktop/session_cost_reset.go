package main

import (
	"log/slog"
	"time"

	"reasonix/internal/billing"
)

// tl1379 功能层: subscription-plan sessions accrue tokens meaningfully while
// their cumulative token cost is not a billable fact, so the session cost
// surface needs a reset. This clears ONLY the cost bookkeeping — the CostLedger
// occurrence facts, the session cost scalars, and the per-source cost
// accumulators — and rewrites the telemetry sidecar so a reload keeps the
// zeroed state. Token statistics (prompt/completion/cache counters, request
// counts, elapsed time) are deliberately untouched.

// ResetSessionCost resets the active tab's accrued session cost.
func (a *App) ClearSessionCost() error {
	return a.ClearSessionCostForTab("")
}

// ClearSessionCostForTab resets the requested tab's accrued session cost
// regardless of later focus changes. Idempotent: resetting an already-zero
// session rewrites the same zero state and reports no error.
//
// tl1557: a reset is destructive, so the pre-reset value lands in the desktop
// log (slog) for traceability — a deliberate reset of a non-zero cost writes
// one line with the tab, the session path, and the previous amount; resetting
// an already-zero session stays silent (idempotent rewrites do not spam the
// log).
func (a *App) ClearSessionCostForTab(tabID string) error {
	tab := a.tabByID(tabID)
	if tab == nil {
		return a.workspaceNotReadyErr(nil)
	}
	if a.tabIsReadOnly(tab) {
		return readOnlyChannelErr()
	}
	prev := tabClearSessionCost(tab)
	if prev != nil {
		slog.Info("desktop: session cost reset",
			"tab", tab.ID,
			"session", tabCurrentSessionPath(tab),
			"prev_cost", prev.cost,
			"prev_currency", prev.currency,
			"prev_usd", prev.usd,
		)
	}
	if path := tabCurrentSessionPath(tab); path != "" {
		_ = saveTelemetry(path+".telemetry.json", tabTelemetrySnapshotFor(tab))
	}
	return nil
}

// resetCostSnapshot is the pre-reset cost trace (tl1557): nil when the session
// was already zero so the idempotent rewrite stays unlogged, non-nil with the
// cleared amount otherwise.
type resetCostSnapshot struct {
	cost     float64
	currency string
	usd      float64
}

// resetZeroCostQuote is the explicit post-reset quote: a complete, matched zero
// in the session's active currency (defaulting to CNY when none was established)
// so surfaces render ¥0.00 / $0.00 instead of「不可估算」— a deliberate reset is
// a cost fact, unlike a fresh session that merely has no estimate yet.
func resetZeroCostQuote(currency string) billing.CostQuote {
	code := billing.NormalizeCurrency(currency)
	if code == "" {
		code = "CNY"
	}
	zero := billing.MoneyOf(billing.Zero, code)
	return billing.CostQuote{
		Original: zero,
		Valuations: map[string]billing.Valuation{
			code: {Money: zero, Basis: billing.BasisIdentity, Source: "session_cost_reset", AsOf: time.Now().UTC().Format("2006-01-02")},
		},
		Selected:        &zero,
		Estimated:       true,
		CostComplete:    true,
		DisplayComplete: true,
		Complete:        true,
		DisplayStatus:   billing.DisplayStatusMatched,
		AggregateMode:   billing.AggregateModeSingleCurrency,
	}
}
