package agent

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"reasonix/internal/provider"
	"reasonix/internal/store"
)

// ContentDigest returns the canonical digest used by the session WAL and
// revision ledger for the current in-memory transcript.
func (s *Session) ContentDigest() (string, error) {
	if s == nil {
		return "", fmt.Errorf("nil session")
	}
	return ContentDigestForMessages(s.Snapshot())
}

// ContentDigestForMessages returns the canonical transcript digest for an
// immutable message snapshot. Frontends use it to bind a rendered history page
// to the exact content it contains instead of sampling a sidecar revision that
// may have advanced before or after the page was built.
func ContentDigestForMessages(msgs []provider.Message) (string, error) {
	digest, err := digestSessionMessages(msgs)
	if err != nil {
		return "", err
	}
	return digestString(digest), nil
}

// SessionsShareContent reports whether two saved sessions decode to the same
// transcript. It replaces byte-comparing the .jsonl checkpoints, which stopped
// implying transcript equality once the event log became authoritative: two
// identical checkpoints can hide diverged event logs.
func SessionsShareContent(pathA, pathB string) (bool, error) {
	msgsA, _, _, err := loadSessionMessages(pathA)
	if err != nil {
		return false, err
	}
	msgsB, _, _, err := loadSessionMessages(pathB)
	if err != nil {
		return false, err
	}
	digestA, err := digestSessionMessages(msgsA)
	if err != nil {
		return false, err
	}
	digestB, err := digestSessionMessages(msgsB)
	if err != nil {
		return false, err
	}
	return bytes.Equal(digestA[:], digestB[:]), nil
}

// SessionUserMessage is one complete user-role message with the best-known
// wall-clock time. Keeping the provider.Message preserves durable origin and
// RawContent so current display/history consumers never fall back to text
// prefixes. Messages restored from a replace event (compaction, rewind) lose
// their per-turn times and report zero; callers apply their own fallback.
type SessionUserMessage struct {
	Message provider.Message
	At      time.Time
}

// LoadSessionUserMessages returns the session's user-role messages in
// transcript order, event-log aware. Direct .jsonl decoding misses everything
// after the first save once an event log exists, so surfaces like prompt
// history must use this instead.
func LoadSessionUserMessages(path string) ([]SessionUserMessage, error) {
	return loadSessionUserMessagesWithLimits(path, defaultSessionReplayLimits)
}

func loadSessionUserMessagesWithLimits(path string, limits sessionReplayLimits) ([]SessionUserMessage, error) {
	// P18-R1: serve the projection from the cached graph when it still matches
	// the bytes on disk. This is the hot loop the schema-2 replay investigation measured
	// (topic-title derivation re-decoding a 589MB log twice a minute); the hit
	// window holds the save-path lock for an O(materialize) pass instead of a
	// full decode. Every guard failure falls through to the replay below.
	if users, ok := loadSessionUserMessagesCached(path); ok {
		return users, nil
	}
	// Size the byte budget to the file before deciding anything about it. The budget exists so a
	// damaged log cannot exhaust memory while decoding, and the size is known here - refusing an
	// oversize log instead of sizing to it left sessions that were fractions of a percent over
	// the default permanently unopenable (task 104). Applied at every entry that has a path, so
	// no caller has to remember; the record, message and collection caps are untouched and the
	// adaptive allowance keeps its own 1 GiB ceiling.
	limits = limitsForSessionLog(path, limits)
	res, err := loadSessionTranscript(context.Background(), path, limits, nil)
	if err != nil {
		return nil, err
	}
	out := make([]SessionUserMessage, 0, len(res.msgs))
	for i, m := range res.msgs {
		if m.Role != provider.RoleUser || IsPinnedContextRevision(m) {
			continue
		}
		at := time.Time{}
		if i < len(res.times) {
			at = res.times[i]
		}
		if m.CreatedAt > 0 {
			at = time.UnixMilli(m.CreatedAt)
		}
		out = append(out, SessionUserMessage{Message: m, At: at})
	}
	return out, nil
}

// SessionContentModTime returns when the session transcript last changed on
// disk: the newer of the .jsonl checkpoint and the event log. The checkpoint
// alone goes stale between checkpoints, so recency ordering must use this.
func SessionContentModTime(path string) time.Time {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(path, "..") {
		return time.Time{}
	}
	var mod time.Time
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		mod = info.ModTime()
	}
	if logPath := store.SessionEventLog(path); logPath != "" {
		if info, err := os.Stat(logPath); err == nil && !info.IsDir() && info.ModTime().After(mod) {
			mod = info.ModTime()
		}
	}
	return mod
}
