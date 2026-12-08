package devnotify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"reasonix/internal/fileutil"
)

const stateFileName = "dev-notify-state.json"

type persistedState struct {
	ReadUUIDs     map[string]bool   `json:"read_uuids"`
	PendingVotes  map[string]string `json:"pending_votes"`
	Notifications []Notification    `json:"notifications,omitempty"`
	Polls         []Poll            `json:"polls,omitempty"`
	LastFetchedAt string            `json:"last_fetched_at,omitempty"`
}

// Store persists read notification UUIDs, pending votes, and cached items across restarts.
type Store struct {
	mu   sync.Mutex
	path string
}

// NewStore creates a Store backed by <dir>/dev-notify-state.json.
func NewStore(dir string) *Store {
	return &Store{path: filepath.Join(dir, stateFileName)}
}

func (s *Store) loadLocked() persistedState {
	st := persistedState{
		ReadUUIDs:    map[string]bool{},
		PendingVotes: map[string]string{},
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		return st
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return persistedState{
			ReadUUIDs:    map[string]bool{},
			PendingVotes: map[string]string{},
		}
	}
	if st.ReadUUIDs == nil {
		st.ReadUUIDs = map[string]bool{}
	}
	if st.PendingVotes == nil {
		st.PendingVotes = map[string]string{}
	}
	return st
}

func (s *Store) saveLocked(st persistedState) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(s.path, b, 0o644)
}

// MarkRead persists uuid in the read set so it stays dismissed across restarts.
func (s *Store) MarkRead(uuid string) error {
	uuid = strings.TrimSpace(uuid)
	if uuid == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.ReadUUIDs[uuid] = true
	return s.saveLocked(st)
}

// IsRead reports whether uuid has already been marked read.
func (s *Store) IsRead(uuid string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	return st.ReadUUIDs[strings.TrimSpace(uuid)]
}

// QueueVote records or updates a pending vote for pollID (supports changing vote).
// The vote is piggybacked on the next randomized poll cycle.
func (s *Store) QueueVote(pollID, optionID string) error {
	pollID = strings.TrimSpace(pollID)
	optionID = strings.TrimSpace(optionID)
	if pollID == "" || optionID == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.PendingVotes[pollID] = optionID
	// Optimistically reflect MyVote in cached polls so UI shows immediate feedback.
	for i := range st.Polls {
		if st.Polls[i].ID == pollID {
			st.Polls[i].MyVote = optionID
		}
	}
	return s.saveLocked(st)
}

// PendingVotes returns a copy of queued votes awaiting piggyback submission.
func (s *Store) PendingVotes() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	out := make(map[string]string, len(st.PendingVotes))
	for k, v := range st.PendingVotes {
		out[k] = v
	}
	return out
}

// ClearPendingVote removes a pending vote only if its optionID still matches
// what was sent (prevents clobbering a newer vote change made during in-flight POST).
func (s *Store) ClearPendingVote(pollID, sentOptionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	if cur, ok := st.PendingVotes[pollID]; ok && cur == sentOptionID {
		delete(st.PendingVotes, pollID)
		return s.saveLocked(st)
	}
	return nil
}

// SaveFetched updates the cached notifications and polls from a poll round.
func (s *Store) SaveFetched(notifications []Notification, polls []Poll, fetchedAt time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	st.Notifications = sanitizeNotifications(notifications)
	// Preserve pending optimistic vote choice over stale server MyVote.
	for i := range polls {
		if pendingOpt, ok := st.PendingVotes[polls[i].ID]; ok {
			polls[i].MyVote = pendingOpt
		}
	}
	st.Polls = polls
	st.LastFetchedAt = fetchedAt.UTC().Format(time.RFC3339)
	return s.saveLocked(st)
}

// Snapshot builds the filtered view for the UI (excluding read and expired notifications).
func (s *Store) Snapshot(enabled bool, now time.Time) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.loadLocked()
	unread := make([]Notification, 0, len(st.Notifications))
	for _, n := range st.Notifications {
		if n.UUID == "" || st.ReadUUIDs[n.UUID] || IsExpired(n.ExpiresAt, now) {
			continue
		}
		unread = append(unread, n)
	}
	polls := make([]Poll, 0, len(st.Polls))
	for _, p := range st.Polls {
		if p.ID == "" || IsExpired(p.ExpiresAt, now) {
			continue
		}
		if pendingOpt, ok := st.PendingVotes[p.ID]; ok {
			p.MyVote = pendingOpt
		}
		polls = append(polls, p)
	}
	pending := make(map[string]string, len(st.PendingVotes))
	for k, v := range st.PendingVotes {
		pending[k] = v
	}
	return Snapshot{
		Enabled:       enabled,
		Notifications: unread,
		Polls:         polls,
		PendingVotes:  pending,
		LastFetchedAt: st.LastFetchedAt,
	}
}

func sanitizeNotifications(in []Notification) []Notification {
	out := make([]Notification, 0, len(in))
	for _, n := range in {
		if strings.TrimSpace(n.UUID) == "" {
			continue
		}
		if n.Accept != nil && ValidateAction(n.Accept) != nil {
			// Strip unsupported action directives fail-closed rather than executing unknown commands.
			n.Accept = nil
		}
		out = append(out, n)
	}
	return out
}
