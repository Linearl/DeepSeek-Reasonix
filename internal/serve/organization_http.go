package serve

import (
	"net/http"

	"reasonix/internal/organization"
)

// tl2610: GET /organization — the protocol v2 group tree (session groups of
// the global scope plus every registered project, empty groups included).
// The same shared projection the session rows use; a missing/unreadable
// roster answers {"groups":[]} rather than an error or fabricated nodes.
func (s *Server) organization(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, organization.LoadProjection().Tree())
}
