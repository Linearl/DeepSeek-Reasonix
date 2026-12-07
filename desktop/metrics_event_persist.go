package main

import (
	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/internal/event"
)

// persistMetricsEvent snapshots controller-owned recovery counters after
// display persistence has acknowledged the final projection.
//
// tl2079: the metrics family itself lives in appstats; this stays in root as
// the *App adapter because the tab->controller lookup (tabByID) is App-owned.
// No new App methods are introduced — the existing package-level function keeps
// its original signature, only the aggregate type and family calls move to the
// domain package.
func persistMetricsEvent(app *App, metrics *appstats.Aggregator, tabID string, e event.Event) {
	if !appstats.EventRequiresPersist(e) {
		return
	}
	if e.Kind == event.TurnDone {
		if tab := app.tabByID(tabID); tab != nil && tab.Ctrl != nil {
			appstats.ObserveControllerRecoveryMetrics(metrics, tab.Ctrl)
			appstats.ObserveControllerTurnEventMetrics(metrics, tab.Ctrl)
		}
	}
	metrics.Persist()
}
