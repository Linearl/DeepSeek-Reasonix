package history

import (
	"reasonix/internal/provider"
)

// 迁移自根（tl2013 波2，服务端搜索过滤族）；分层归属=域服务。

// ServerSearch copies card-visible search fields and drops encrypted
// replay payloads. Those stay on the session message for the next provider turn.
func ServerSearch(in []provider.ServerSearchCall) []provider.ServerSearchCall {
	if len(in) == 0 {
		return nil
	}
	out := make([]provider.ServerSearchCall, 0, len(in))
	for _, search := range in {
		copied := provider.ServerSearchCall{ID: search.ID, Query: search.Query, SourcesStatus: search.SourcesStatus}
		if len(search.Results) > 0 {
			copied.Results = append([]provider.ServerSearchHit(nil), search.Results...)
		}
		out = append(out, copied)
	}
	return out
}
