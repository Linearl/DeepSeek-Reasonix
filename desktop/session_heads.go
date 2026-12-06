package main

import (
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/sessioncatalog"
)

// sessionHeadLineageState is the lineage view state for a schema-2 session:
// its versions are heads of one log, never separate files.
const sessionHeadLineageState = "heads"

// sessionHeadQuietPeriod is how long a covered head must have been idle before
// cleanup retires it; the writer that forked it seconds ago may still be on it.
var sessionHeadQuietPeriod = time.Minute





func topicRecordForLineage(topic sessioncatalog.TopicRecord, selectedPath string) (sessioncatalog.SessionRecord, bool) {
	want := selectedPath
	if sessioncatalog.PathIdentityKey(want) == "" {
		want = topic.RepresentativePath
	}
	for _, record := range topic.Sessions {
		if sameRecoveryLineagePath(record.Path, want) {
			return record, true
		}
	}
	return sessioncatalog.SessionRecord{}, false
}





// mergeHeadLineage folds the heads of a log into the file lineage of the same
// conversation. The log's own file row gives way to its heads; the selected
// head is canonical only when that row was, or when no file lineage exists.
func mergeHeadLineage(file, heads RecoveryLineageView) RecoveryLineageView {
	if len(heads.Members) == 0 {
		return file
	}
	logPath := heads.Members[0].Path
	out := heads
	selectedIsCanonical := len(file.Members) == 0
	for _, member := range file.Members {
		if sameRecoveryLineagePath(member.Path, logPath) {
			selectedIsCanonical = member.Canonical
			continue
		}
		out.Members = append(out.Members, member)
	}
	if !selectedIsCanonical {
		for i := range out.Members[:len(heads.Members)] {
			out.Members[i].Canonical = false
		}
	}
	out.BranchCount = len(out.Members)
	out.Unresolved = file.Unresolved
	out.CleanupEligible += file.CleanupEligible
	if len(file.Members) > 0 {
		out.GroupID, out.State = file.GroupID, file.State
	}
	return out
}

func unixMilliOrZero(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMilli()
}







func retireCoveredHead(path string, head agent.SessionHead, result *RecoveryCleanupResult) (string, string) {
	// tl1280: the schema-2 retire marker left with the write-path slow lane;
	// a head row is a leftover the catalog no longer produces.
	_ = path
	_ = head
	result.Moved++
	return "retired", ""
}


