package main

import (
	"fmt"
	"strings"

	"reasonix/internal/control"
	"reasonix/internal/sessiontemp"
)

// sessionTempFromController returns the logical-session private temporary
// directory manager for a same-session controller rebuild. Nil when the
// controller is missing or is not a *control.Controller.
func sessionTempFromController(ctrl control.SessionAPI) *sessiontemp.Manager {
	c, ok := ctrl.(*control.Controller)
	if !ok || c == nil {
		return nil
	}
	return c.SessionTemp()
}









// sessionDirForSnapshot mirrors tabSessionDir for callers that hold a
// tabRuntimeSnapshot instead of reading the live tab.
func sessionDirForSnapshot(s tabRuntimeSnapshot) string {
	if s.WorkspaceRoot != "" {
		return desktopSessionDir(s.WorkspaceRoot)
	}
	if s.Ctrl != nil {
		if dir := s.Ctrl.SessionDir(); dir != "" {
			return dir
		}
	}
	return desktopSessionDir("")
}

func readOnlyChannelErr() error {
	return fmt.Errorf("channel session is read-only")
}

// ctrlDurableSnapshot snapshots a SessionAPI with the action/teardown
// semantics (always writes, never coalesces), falling back to the plain
// Snapshot for controllers that predate the 任务 710 gate.
func ctrlDurableSnapshot(ctrl control.SessionAPI) error {
	if d, ok := ctrl.(interface{ SnapshotDurable() error }); ok {
		return d.SnapshotDurable()
	}
	return ctrl.Snapshot()
}



// durableSnapshotController is the optional capability for action-time and
// teardown saves: those must land a real write even when a durable snapshot
// just landed, because the caller is about to mutate, rebind, or discard the
// controller state the transcript is about to outlive.
type durableSnapshotController interface{ SnapshotDurable() error }







// snapshotInternalErrorMarkers flag Go-internal error texts that must never
// reach the chat notice verbatim (tl1317 P3). The full error stays in the
// slog line above; curated errors — like the damaged-store one that names the
// offending event index and kind — pass through unchanged.
var snapshotInternalErrorMarkers = []string{
	"json.RawMessage", "MarshalJSON", "json: error calling", "goroutine", "panic: ",
}

// snapshotUserNoticeReason reduces a snapshot error to the text the chat
// notice may show.
func snapshotUserNoticeReason(err error) string {
	text := err.Error()
	for _, marker := range snapshotInternalErrorMarkers {
		if strings.Contains(text, marker) {
			return "internal serialization error (details in logs)"
		}
	}
	return text
}





func safeControllerWorkspaceRoot(ctrl control.SessionAPI) (root string, ok bool) {
	if ctrl == nil {
		return "", false
	}
	defer func() {
		if recover() != nil {
			root = ""
			ok = false
		}
	}()
	return ctrl.WorkspaceRoot(), true
}

func safeControllerSessionDir(ctrl control.SessionAPI) (dir string, ok bool) {
	if ctrl == nil {
		return "", false
	}
	defer func() {
		if recover() != nil {
			dir = ""
			ok = false
		}
	}()
	return ctrl.SessionDir(), true
}


