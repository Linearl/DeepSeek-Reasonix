// tl2677: desktop-inline delete for POST /p/global/delete-session (the GC
// 会话列表's left-swipe delete; the gateway 501'd it before this op joined the
// tl2531 gate). The delete rides the desktop's OWN chain (App.deleteSession):
// holding tabs tear down, then artifacts move into the session dir's .trash
// bucket — the recycle semantics (禁硬删, same chain as the desktop sidebar
// delete). Project-scope targets are fenced: they have their own serve
// /p/<id>/delete-session chain, and the desktop must not trash a pooled
// serve's transcript. Rejections are coded {"error","code"}, path-free.
package main

import (
	"errors"
	"log/slog"
	"net/http"

	"reasonix/internal/agent"
)

// virtualGateDeleteSession deletes one Global-scope session through the
// desktop delete chain. Success is the serve-family 204 (no body); failures
// are coded JSON via virtualSessionDeleteErrorResponse.
func (a *App) virtualGateDeleteSession(sessionPath string) (bool, int, string, []byte, http.Header) {
	if !isGlobalScopeSessionPath(sessionPath) {
		return virtualGateJSONError(http.StatusConflict, "scope_mismatch",
			"session is not a Global-scope conversation; delete it through its project endpoint")
	}
	if err := a.deleteSession(sessionPath); err != nil {
		return virtualSessionDeleteErrorResponse(sessionPath, err)
	}
	return true, http.StatusNoContent, "", nil, nil
}

// virtualSessionDeleteErrorResponse maps a desktop delete failure onto the
// coded wire families. The busy families answer 409 session_busy with the
// SENTINEL copy (path-free; errors.Is reaches it through the lease wrapper's
// Unwrap, so the holder detail block stays out of the gateway response).
// FriendlySessionFileError's errno-sanitized copy (locked / access denied /
// disk full) rides 500 delete_failed — still path-free. Anything else is
// logged here with the path and answered generic: raw OS error text (local
// paths) never reaches the client.
func virtualSessionDeleteErrorResponse(sessionPath string, err error) (bool, int, string, []byte, http.Header) {
	switch {
	case errors.Is(err, errSessionBusyElsewhere):
		return virtualGateJSONError(http.StatusConflict, "session_busy", errSessionBusyElsewhere.Error())
	case errors.Is(err, errSessionBusyZombie):
		return virtualGateJSONError(http.StatusConflict, "session_busy", errSessionBusyZombie.Error())
	case errors.Is(err, errSessionBusyUnidentifiedHolder):
		return virtualGateJSONError(http.StatusConflict, "session_busy", errSessionBusyUnidentifiedHolder.Error())
	case errors.Is(err, agent.ErrSessionFileLockHeld):
		return virtualGateJSONError(http.StatusConflict, "session_busy", errSessionBusyElsewhere.Error())
	}
	if friendly := friendlySessionFileError(err); !errors.Is(friendly, err) {
		return virtualGateJSONError(http.StatusInternalServerError, "delete_failed", friendly.Error())
	}
	slog.Warn("servepool: virtual delete-session failed", "session", sessionPath, "err", err)
	return virtualGateJSONError(http.StatusInternalServerError, "delete_failed", "session delete failed; see desktop log")
}
