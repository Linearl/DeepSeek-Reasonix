package main

import (
	"errors"
	"strings"

	"reasonix/internal/agent"
)

// tl1240: batch topic archive endpoint. The UI multi-select (batch manage mode)
// submits all selected topics in one bridge call. Design (research report
// tl1240前置, route C): the two global mutation gates are taken ONCE for the
// whole batch, the directory target scan is shared across topics, and the
// fallback runtime / transient-blank sweep / project-tree notification run once
// at the end — per-topic work is only the teardown+move tail, so the batch cost
// is ≈ single + (N-1)×(teardown+move). Lock semantics are unchanged: TryLock or
// busy, no queuing (the B-route async worker pool stays a phase-two item).

type desktopBatchTopicArchiveItem struct {
	TopicID string `json:"topicId"`
	OK      bool   `json:"ok"`
	// Forceable marks failures from the same family TrashTopicForce can clear
	// (active-work gate, session-lease-busy) so the frontend can hint the
	// per-topic force path; see markTopicArchiveForceable (tl 1103).
	Forceable bool   `json:"forceable"`
	Error     string `json:"error,omitempty"`
}

type desktopBatchTopicArchiveResult struct {
	Items     []desktopBatchTopicArchiveItem `json:"items"`
	Succeeded int                            `json:"succeeded"`
	Failed    int                            `json:"failed"`
	TotalMs   int64                          `json:"totalMs"`
}



func batchTopicArchiveFailureItem(topicID string, err error) desktopBatchTopicArchiveItem {
	// tl1258: the lease-busy family gets the complete per-topic reason (holder
	// classification, pid, acquire time, next step) — the bare sentinel text
	// gave every busy topic the same "in use" line with nothing to act on.
	// This must run BEFORE friendlySessionFileError: the wrapped lease error's
	// Unwrap chain contains agent.ErrSessionLeaseHeld, which that rewriter
	// would collapse into the generic sentinel and drop the holder info.
	// Active-work refusals keep their own message below: it already names the
	// next step ("wait for the session to finish…").
	if errors.Is(err, errSessionBusyElsewhere) || errors.Is(err, errSessionBusyZombie) || errors.Is(err, errSessionBusyUnidentifiedHolder) || errors.Is(err, agent.ErrSessionLeaseHeld) {
		return desktopBatchTopicArchiveItem{TopicID: topicID, Forceable: true, Error: sessionLeaseBusyDetail(err)}
	}
	marked := markTopicArchiveForceable(friendlySessionFileError(err))
	item := desktopBatchTopicArchiveItem{TopicID: topicID}
	var forceable *topicArchiveForceableError
	if errors.As(marked, &forceable) {
		item.Forceable = true
		item.Error = forceable.cause.Error()
		return item
	}
	if marked == nil {
		item.Error = "unknown archive failure"
		return item
	}
	item.Error = marked.Error()
	return item
}

// normalizedBatchTopicIDs trims, drops empties and dedupes the batch input,
// preserving first-seen order.
func normalizedBatchTopicIDs(topicIDs []string) []string {
	seen := map[string]bool{}
	ordered := make([]string, 0, len(topicIDs))
	for _, topicID := range topicIDs {
		topicID = strings.TrimSpace(topicID)
		if topicID == "" || seen[topicID] {
			continue
		}
		seen[topicID] = true
		ordered = append(ordered, topicID)
	}
	return ordered
}

// memoizedTopicSessionDirIndex returns a per-directory index getter that builds
// each directory's topic index at most once per call. The batch endpoint uses
// it so N topics × M directories costs M index builds instead of N×M.
func memoizedTopicSessionDirIndex() func(dir string) (topicSessionDirIndex, error) {
	return memoizedTopicSessionDirIndexWith(topicSessionIndexForDir)
}

// memoizedTopicSessionDirIndexWith memoizes an arbitrary per-directory index
// builder; the injectable builder exists so tests can count real index builds.
// Note the cache is keyed by the raw dir string: knownSessionDirs may list the
// same directory twice under different registration keys, and each distinct
// string gets its own entry (mirroring the per-call behavior it wraps).
func memoizedTopicSessionDirIndexWith(build func(dir string) (topicSessionDirIndex, error)) func(dir string) (topicSessionDirIndex, error) {
	cache := map[string]topicSessionDirIndex{}
	return func(dir string) (topicSessionDirIndex, error) {
		if index, ok := cache[dir]; ok {
			return index, nil
		}
		index, err := build(dir)
		if err != nil {
			return topicSessionDirIndex{}, err
		}
		cache[dir] = index
		return index, nil
	}
}
