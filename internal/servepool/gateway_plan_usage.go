package servepool

import (
	"net/http"
	"strings"
)

const planCapability = "provider-plan-usage"

func isPlanPath(path string) bool { return path == "/capabilities" || path == "/"+planCapability }

// SetPlanUsage wires a read-only handler before the gateway starts. A nil
// handler denies access even with a current gateway token. No project routes
// or environment variables can enable it.
func (g *Gateway) SetPlanUsage(handler http.Handler) { g.planUsage = handler }

func (g *Gateway) handlePlanRoute(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	reject := func(status int, code string) { writeJSONStatus(w, status, map[string]string{"error": code}) }
	// Only the standard paired token is trusted, and it must be in a header on
	// these endpoints. Avoid calling the legacy query fallback on any failure.
	if len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(strings.TrimSpace(r.Header.Get("Authorization")), "Bearer ") || r.URL.Query().Has("token") || !g.authorized(r) {
		w.Header().Set("WWW-Authenticate", "Bearer")
		reject(http.StatusUnauthorized, "unauthorized")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		reject(http.StatusMethodNotAllowed, "method_not_allowed")
		return
	}
	if r.URL.Path == "/capabilities" {
		caps := []string{}
		if g.planUsage != nil {
			caps = append(caps, planCapability)
		}
		writeJSON(w, map[string]any{"protocol": 1, "minProtocol": 1, "capabilities": caps})
		return
	}
	if g.planUsage == nil {
		reject(http.StatusForbidden, "plan_usage_forbidden")
		return
	}
	g.planUsage.ServeHTTP(w, r)
}
