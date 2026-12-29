package serve

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

const (
	sessionPathHeader           = "X-Reasonix-Session-Path"
	expectedSessionPathHeader   = "X-Reasonix-Expected-Session-Path"
	expectedModelSettingsHeader = "X-Reasonix-Expected-Model-Settings"
	deviceIDHeader              = "X-Reasonix-Device-Id"
	foregroundMutationMaxBody   = 8 << 20
)

var errExpectedSessionChanged = errors.New("active session changed; retry on the current session")

// PinSessionTarget translates an explicit session selector into the existing
// foreground fence. The gateway resolves virtual names across projects first.
// Keep the full path in the query too: spectator reads use it directly.
func PinSessionTarget(r *http.Request, dir, target string) bool {
	q := r.URL.Query()
	target = strings.TrimSpace(target)
	if len(q["session"]) != 1 || dir == "" || target == "" || strings.ContainsAny(target, "\r\n\x00") {
		return false
	}
	if isBareSessionName(target) {
		target = filepath.Join(dir, strings.TrimSuffix(target, ".jsonl")+".jsonl")
	}
	if !filepath.IsAbs(target) || !store.IsSessionTranscriptName(filepath.Base(target)) {
		return false
	}
	key := agent.CanonicalSessionPath(target)
	if filepath.Dir(key) != agent.CanonicalSessionPath(dir) {
		return false
	}
	if expected := r.Header.Get(expectedSessionPathHeader); expected != "" && agent.CanonicalSessionPath(expected) != key {
		return false
	}
	r.Header.Set(expectedSessionPathHeader, target)
	if q.Get("session") != target {
		q.Set("session", target)
		r.URL.RawQuery = q.Encode()
	}
	return true
}

// Direct serve clients and pooled requests share the same validation. Writes
// check the resulting header under bindMu at admission, after body decoding.
func (s *Server) sessionTarget(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || (q.Has("session") && !PinSessionTarget(r, s.ctl().SessionDir(), q.Get("session"))) {
			http.Error(w, errExpectedSessionChanged.Error(), http.StatusConflict)
			return
		}
		next(w, r)
	}
}

// A missing explicit status target must never reveal the foreground view.
func (s *Server) selectedSessionStatus(w http.ResponseWriter, raw string) {
	path, err := s.resolveSessionPath(raw)
	if err != nil {
		http.Error(w, errExpectedSessionChanged.Error(), http.StatusConflict)
		return
	}
	held := s.sessionMirrored(path) || leaseHeldByForeignRuntime(path)
	if !held {
		if view, ok := s.ownedRuntimeStatusView(path); ok {
			// Keep the takeover poll fields on the owned runtime view as well.
			writeJSON(w, s.decorateTakeoverStatus(path, view))
			return
		}
	}
	writeJSON(w, s.statusViewForPath(path, held))
	if s.sessionMirrored(path) {
		s.maybeAutoReclaimMirrored(path)
	}
}

// expectedSessionErrorLocked fences a foreground mutation to the session the
// caller displayed when it issued the request. The header is optional for
// compatibility with browser clients and older Desktop builds. bindMu must be
// held so validation and controller use share one publication epoch.
func (s *Server) expectedSessionErrorLocked(r *http.Request) error {
	return s.expectedSessionPathErrorLocked(r.Header.Get(expectedSessionPathHeader))
}

func (s *Server) expectedSessionPathErrorLocked(rawExpected string) error {
	expected := agent.CanonicalSessionPath(strings.TrimSpace(rawExpected))
	if expected == "" {
		return nil
	}
	actual := agent.CanonicalSessionPath(strings.TrimSpace(s.ctl().SessionPath()))
	if actual != expected {
		return errExpectedSessionChanged
	}
	return nil
}

// expectedSessionIsSpectatorPinLocked reports whether the caller's expected
// session is one a local runtime owns (a spectator pin). Such a caller is
// deliberately viewing a non-foreground session; write commands to it must be
// refused with the takeover wording, while foreground-switch commands may pass
// (validated by validateSwitchExpectedLocked).
func (s *Server) expectedSessionIsSpectatorPinLocked(r *http.Request) bool {
	return s.sessionMirrored(r.Header.Get(expectedSessionPathHeader))
}

func (s *Server) validateExpectedSessionLocked(w http.ResponseWriter, r *http.Request) bool {
	if expected := r.Header.Get(expectedModelSettingsHeader); expected != "" {
		snapshot, ok := s.ctl().(interface{ ModelSettingsSourceRevision() string })
		if !ok || snapshot.ModelSettingsSourceRevision() != expected {
			http.Error(w, "session model settings changed; apply the latest saved settings before starting this run", http.StatusConflict)
			return false
		}
	}
	if err := s.expectedSessionErrorLocked(r); err != nil {
		// A spectator pinned to a local-owned session is not misrouted — it is
		// read-only by ownership. Answer with the takeover wording instead of
		// the generic "active session changed".
		if s.expectedSessionIsSpectatorPinLocked(r) {
			http.Error(w, errSessionTakenOver, http.StatusConflict)
			return false
		}
		http.Error(w, err.Error(), http.StatusConflict)
		return false
	}
	return true
}

// validateSwitchExpectedLocked is the fence for foreground-switch commands
// (/new, /clear, /resume). A spectator pinned to a local-owned session is
// allowed to switch: it is leaving its read-only pin for a real foreground
// session, which is the only way "the remote" regains the ability to act.
func (s *Server) validateSwitchExpectedLocked(w http.ResponseWriter, r *http.Request) bool {
	if err := s.expectedSessionErrorLocked(r); err != nil {
		if s.expectedSessionIsSpectatorPinLocked(r) {
			return true
		}
		http.Error(w, err.Error(), http.StatusConflict)
		return false
	}
	return true
}

func (s *Server) foregroundMutation(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !bufferForegroundMutationBody(w, r) {
			return
		}
		s.bindMu.Lock()
		defer s.bindMu.Unlock()
		if !s.validateExpectedSessionLocked(w, r) {
			return
		}
		// A mirrored foreground is owned by a local runtime; every mutation
		// (submit-adjacent commands, inbox, approvals) is read-only-refused
		// until the remote side reclaims the session.
		if s.rejectMirroredForegroundLocked(w) {
			return
		}
		switch r.URL.Path {
		case "/goal/resume", "/compact", "/summarize":
			if err := s.refreshRunModelSettingsLocked(r.Context()); err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			if !s.validateExpectedSessionLocked(w, r) {
				return
			}
		}
		next(w, r)
	}
}

// bufferForegroundMutationBody drains the bounded JSON body before acquiring
// bindMu. An authenticated client that uploads slowly can occupy its own
// handler, but cannot freeze every foreground command and session transition.
func bufferForegroundMutationBody(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	limited := http.MaxBytesReader(w, r.Body, foregroundMutationMaxBody)
	body, err := io.ReadAll(limited)
	_ = limited.Close()
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "failed to read request body", http.StatusBadRequest)
		}
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ContentLength = int64(len(body))
	return true
}
