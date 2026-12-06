package main

import (
	"fmt"

	"reasonix/internal/control"
)

// SessionClearResult is the post-clear session identity the frontend must apply
// atomically so hydrate/mode-switch cannot re-bind to the destroyed transcript.
type SessionClearResult struct {
	SessionPath       string `json:"sessionPath"`
	SessionRevision   int64  `json:"sessionRevision,omitempty"`
	SessionDigest     string `json:"sessionDigest,omitempty"`
	SessionGeneration uint64 `json:"sessionGeneration"`
}

func initClearedPins(path string, newCtrl, oldCtrl control.SessionAPI, tab *WorkspaceTab) error {
	if err := savePinnedContextState(path, []string{}); err != nil {
		newCtrl.Close()
		tab.ReleaseSessionLease()
		oldCtrl.CloseAfterDestroy()
		return fmt.Errorf("initialize empty pinned context for cleared session: %w", err)
	}
	return nil
}








