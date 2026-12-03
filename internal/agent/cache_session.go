package agent

import (
	"context"
	"reasonix/internal/provider"
)

func (a *Agent) withProviderCacheSession(ctx context.Context) context.Context {
	// A bound path is stable across resume. Sub-agents leave SessionPath empty
	// (so .context.json projection sidecars are never activated) and pass an
	// explicit CacheSessionIdentity ("subagent:" + ref) so multi-round wakes
	// share a stable provider cache routing header (tl1950). Ephemeral sessions
	// fall back to a per-instance random ID, never inheriting the parent's header.
	identity := a.SessionPath()
	if identity == "" {
		identity = a.cacheSessionIdentity
	}
	if identity == "" {
		s := a.Session()
		s.mu.Lock()
		if s.cacheSessionID == "" {
			s.cacheSessionID = provider.NewCacheSessionID()
		}
		identity = s.cacheSessionID
		s.mu.Unlock()
	}
	return provider.WithCacheSession(ctx, identity)
}
