package desktopremote

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"reasonix/desktop/internal/desktop/tabcore"

	"reasonix/internal/agent"
)

// listing.go — tl2083 波3 批7：listing 余段自 main（binds_remote.go/
// remote_listing.go）迁入。remoteSessionListing 是 fetch 编排段的私有载荷
// （tl2070 波1 后余段），随迁全字段导出（波2 字段全导出先例）。

// SessionListing is one listing snapshot plus the live-running overlay used
// to reconcile listed rows against observed serve activity.
type SessionListing struct {
	Entries         []ServeSessionEntry
	LiveRunning     map[string]bool
	LiveCurrentPath string
	PreferLive      bool
}

// FetchSessionListing fetches /sessions and reconciles the running cache and
// current route against it. Without a newer SSE/status revision, the listing
// replaces both; a raced revision retries (bounded) and preserves the newer
// live route instead of marking both its row and the stale server row current.
func (r *Registry) FetchSessionListing(ctx context.Context, client *http.Client, base, hostID, workspace string) (SessionListing, error) {
	const maxRaceRetries = 2

listingAttempt:
	for attempt := 0; ; attempt++ {
		r.Mu.Lock()
		var observedTab *Tab
		var observedRevision uint64
		for _, tab := range r.Tabs {
			if tab.Ref.HostID == hostID && tab.Ref.Workspace == workspace {
				observedTab, observedRevision = tab, tab.Routing.Revision
				break
			}
		}
		r.Mu.Unlock()
		entries, err := ServeSessions(ctx, client, base)
		if err != nil {
			return SessionListing{}, err
		}
		authoritativeCurrent := SingleCurrentServeSession(entries)
		authoritativeTitle := AuthoritativeSessionTitle(hostID, workspace, authoritativeCurrent)
		unlockRoute := LockTabRoute(observedTab)
		r.Mu.Lock()
		liveRunning := map[string]bool{}
		liveCurrentPath := ""
		preferLiveCurrent := false
		var routeUpdate *tabcore.TabMeta
		routeReadyBarrier := false
		for _, tab := range r.Tabs {
			if tab.Ref.HostID != hostID || tab.Ref.Workspace != workspace {
				continue
			}
			// Without a newer SSE/status revision, /sessions replaces the running
			// cache and current route. A raced revision preserves the newer live route
			// instead of marking both its row and the stale server row current.
			authoritativeListing := tab == observedTab && tab.Routing.Revision == observedRevision
			if !authoritativeListing && attempt < maxRaceRetries && SessionRunningConflict(entries, tab.Routing.Running) {
				r.Mu.Unlock()
				unlockRoute()
				continue listingAttempt
			}
			if authoritativeListing {
				authoritative := make(map[string]bool, len(entries))
				for _, entry := range entries {
					authoritative[entry.Path] = entry.Running
					if agent.CanonicalSessionPath(entry.Path) == agent.CanonicalSessionPath(tab.Routing.CurrentPath) {
						tab.Session.TakenOver = entry.TakenOver
					}
				}
				tab.Routing.Running = authoritative
				if authoritativeCurrent != nil {
					path := strings.TrimSpace(authoritativeCurrent.Path)
					// The listing's "current" is Serve's foreground; it must not
					// re-route a spectator's explicitly selected session.
					if path == tab.Routing.CurrentPath || !tab.Session.TakenOver {
						pathChanged := AdoptTabSessionPathLocked(tab, path)
						tab.Session.Name = strings.TrimSpace(authoritativeCurrent.Name)
						if pathChanged {
							tab.TopicTitle = authoritativeTitle
							meta := RemoteTabMetaLocked(tab)
							routeUpdate = &meta
							routeReadyBarrier = TabReadyBarrier(tab, true)
						}
					}
				}
			} else {
				preferLiveCurrent = true
			}
			liveCurrentPath = tab.Routing.CurrentPath
			for path, running := range tab.Routing.Running {
				liveRunning[path] = running
			}
			break
		}
		r.Mu.Unlock()
		if routeUpdate != nil {
			r.emitRemoteEvent("remote-tab:updated", *routeUpdate)
			if routeReadyBarrier {
				r.emitRemoteEvent(fmt.Sprintf("remote-tab:%s:state", routeUpdate.ID), RemoteTabStateView{State: "ready"})
			}
		}
		unlockRoute()
		return SessionListing{
			Entries: entries, LiveRunning: liveRunning,
			LiveCurrentPath: liveCurrentPath, PreferLive: preferLiveCurrent,
		}, nil
	}
}
