package main

import (
	"errors"

	"reasonix/internal/agent"
)

type startupFailureRestorePolicy uint8

const (
	keepStartupRestore startupFailureRestorePolicy = iota
	suppressStartupRestore
)

type tabsSaveRequest struct {
	dir      string
	entries  []desktopTabEntry
	activeID string
	version  uint64
}







func persistedActiveTabID(entries []desktopTabEntry, activeID string) string {
	for _, entry := range entries {
		if entry.ID == activeID {
			return activeID
		}
	}
	if len(entries) > 0 {
		return entries[0].ID
	}
	return ""
}

func failedStartupSnapshotError(err error) bool {
	return errors.Is(err, agent.ErrSessionWriteAuthorityMissing) ||
		errors.Is(err, agent.ErrSessionWriteAuthorityStale)
}
