// tl2656 — the gateway plan list extends beyond the GLM coding plan to the
// other plan-capable families the desktop adapters already parse (kimi,
// minimax, mimo). planusage stays family-agnostic: it owns transport, HTTP
// status mapping, caching, rate limits and the anonymous alias; the gateway
// host (package main) owns each family's wire parser and registers it through
// Options.FamilyParsers. Family "" and "zhipu" keep the original GLM-only
// contract untouched.
package planusage

import (
	"context"
	"net/http"
)

// zhipuFamily names the original GLM coding-plan family. The zero-value Family
// ("") means the same thing so pre-tl2656 sources keep working.
const zhipuFamily = "zhipu"

// FamilyParser is one registered non-zhipu family. Parse decodes the family's
// 2xx body: windows==nil with code=="" never happens — code "" means the
// windows carry the reading, any other code uses the shared failure vocabulary
// (upstream_unavailable, parse_error, auth_failed, rate_limited, timeout) and
// the windows are ignored. Endpoints allow-lists the family's official quota
// endpoints — the same structural style as the zhipu pair: a source whose
// endpoint is not listed exactly never reaches the network. Alias is the
// STATIC anonymous alias prefix for the family ("mimo" — never a credential,
// connection name or env value; sanitized before use).
type FamilyParser struct {
	Endpoints []string
	Alias     string
	Parse     func(body []byte) (windows []Window, code string)
}

// fetchFamily is the non-zhipu query path: the endpoint allow-list, then the
// shared GET with Bearer auth and the family's own parser.
func fetchFamily(ctx context.Context, src Source, transport http.RoundTripper, parser FamilyParser) result {
	for _, endpoint := range parser.Endpoints {
		if src.Endpoint == endpoint {
			return queryEndpoint(ctx, src, transport, true, parser.Parse)
		}
	}
	return result{code: "unsupported"}
}
