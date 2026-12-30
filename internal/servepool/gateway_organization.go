package servepool

import (
	"net/http"

	"reasonix/internal/organization"
)

// handleOrganization answers GET /organization (tl2610): the protocol v2
// session-group tree (global + every registered project, empty groups
// included), built by the same shared projection the session/tab rows use.
// A missing or unreadable roster answers {"groups":[]} — never an error and
// never fabricated levels.
func (g *Gateway) handleOrganization(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, organization.LoadProjection().Tree())
}
