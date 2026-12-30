package main

import (
	"log/slog"

	"reasonix/internal/agent"
	"reasonix/internal/provider"
)

// Both cold fallbacks charge only the authoritative read to cold-eventlog.
func (tr *historySliceTrace) loadColdEventLog(sessionPath string) (
	messages []provider.Message, state agent.PersistedState, repairable bool, err error,
) {
	tr.run("cold-eventlog", func() {
		messages, state, repairable, err = tr.startupReads().LoadSessionDisplayMessages(sessionPath)
	})
	return
}

// Attribute the tie-breaking scan to the same caller as the cold read.
func verifyHistoryIndexTimestampTie(
	indexPath, sessionPath string, idx *agent.SessionDisplayIndex, reads *agent.StartupReads,
) bool {
	scanned, err := reads.ScanSessionDisplayIndex(sessionPath)
	matches := err == nil && scanned.TranscriptSize == idx.TranscriptSize &&
		scanned.MessageCount == idx.MessageCount && scanned.ContentDigest == idx.ContentDigest
	if matches {
		if err := agent.WriteSessionDisplayIndex(indexPath, idx); err != nil {
			slog.Debug("desktop: history display index tie republish failed", "path", sessionPath, "err", err)
		}
	}
	return matches
}
