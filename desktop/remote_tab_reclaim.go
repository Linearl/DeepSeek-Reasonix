package main

import (
	"context"
	"net/http"
	"reasonix/desktop/internal/desktop/procutil"
	"time"
)

func takeoverViewLocallyOwned(view SessionTakeoverView) bool {
	return view.Mirrored || view.Holder == "external" || view.Holder == "other"
}

// reconcileRemoteTabReclaimOwnership keeps an ambiguous reclaim response from
// changing input authority. Only a successful, generation-fenced ownership
// probe may update the spectator pin.
func (a *App) reconcileRemoteTabReclaimOwnership(
	tabID string,
	client *http.Client,
	base, expectedPath string,
	stillCurrent func(*remoteTab) bool,
) {
	procutil.GoRemoteTabSafe(&a.remoteTabTasks, "reclaimOwnershipProbe", func() {
		probeCtx, probeCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer probeCancel()
		view, err := takeoverOwnership(probeCtx, client, base, expectedPath)
		if err != nil {
			return
		}
		locallyOwned := takeoverViewLocallyOwned(view)
		a.remoteTabMu.Lock()
		current := a.remoteTabs[tabID]
		if !stillCurrent(current) || current.Session.TakenOver == locallyOwned {
			a.remoteTabMu.Unlock()
			return
		}
		current.Session.TakenOver = locallyOwned
		meta := remoteTabMetaLocked(current)
		a.remoteTabMu.Unlock()
		a.emitRemoteEvent("remote-tab:updated", meta)
	}, a.panicSink)
}
