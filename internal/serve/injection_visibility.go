package serve

import (
	"net/http"

	"reasonix/internal/injectionvisibility"
)

// tl2508: GET /injection-visibility — the wire half of the injection-visibility
// SSOT. The rules themselves live in internal/injectionvisibility/rules.json
// (single definition point); this endpoint is how remote clients (GC) read the
// SAME rules the desktop applies, so show/fold/hide cannot drift between ends.
//
// Client contract: fetch once per session (capability "injection-visibility"
// advertises it), verify `checksum` against the client's embedded copy of
// rules.json, and re-fetch when it changes. On fetch failure or checksum
// mismatch the client falls back to its embedded copy — never to hand-written
// rules; with no embedded copy either, fail open to visible and log loudly
// (the same degradation the desktop and this host obey).
type injectionVisibilityResponse struct {
	Protocol   int                             `json:"protocol"`
	Version    int                             `json:"version"`
	Checksum   string                          `json:"checksum"`
	Injections []injectionvisibility.Injection `json:"injections"`
}

func (s *Server) injectionVisibility(w http.ResponseWriter, r *http.Request) {
	rs := injectionvisibility.Default()
	writeJSON(w, injectionVisibilityResponse{
		Protocol:   serveProtocolVersion,
		Version:    rs.Version,
		Checksum:   rs.Checksum(),
		Injections: rs.Injections,
	})
}
