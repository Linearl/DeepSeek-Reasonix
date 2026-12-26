package main

// tl2530: adoption of sessions held by THIS desktop's own spawned project
// serve.
//
// The desktop spawns a per-project `reasonix-cli serve` (servepool.Manager)
// as its regular proxy runtime for remote clients (GC 打字机). When such a
// serve holds a session lease (the remote client opened/resumed the session
// on the serve) and the desktop user then opens the same session in a tab,
// the lease acquire fails with a holder pid that is neither this process nor
// a dead orphan — the three-state lease decision (app_lease.go
// leaseReclaimDecision: self / dead orphan / live foreign) called it a
// "leftover background process" and advised restart/taskkill, even though
// the holder is a child this desktop spawned, tracks in serve.spawn, and can
// stop at will.
//
// The fix is not a new lease semantic (exclusive ownership stays): the serve
// already exposes POST /release-session (internal/serve/serve.go
// releaseSession — only the currently bound session, refused while a turn is
// running, and the desktop's next acquire takes the lease cleanly). What was
// missing is the wiring: recognise the holder as our own serve, ask it to
// release, and retry the acquire once. The decision reads the manager's
// in-memory spawn record (ServePIDForRoot) — backend-authoritative across
// tab switches and immune to pid reuse — never the pid alone.
//
// Failure modes family ② (gate judged on unstable state) is addressed by
// that registry: the pid comes from the exec.Cmd this process started, the
// record dies with the desktop process, and after a restart the Job Object
// has already reaped every serve, so "manager says 0" and "no such holder
// exists" agree without any parent-pid sniffing.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/agent"
)

// ownServeLeaseHolder reports whether a lease-held error's on-disk holder is
// the serve this desktop spawned for the session's project. Pure so the
// adoption gate stays testable without a real serve; both zero pids mean
// "cannot prove it" and fail toward the historical foreign-holder respect.
func ownServeLeaseHolder(info *agent.SessionLeaseInfo, servePID int) bool {
	if info == nil || info.PID <= 0 || servePID <= 0 {
		return false
	}
	return info.PID == servePID
}

// ownServeLeaseBusyError is the user-facing outcome when the own-serve
// adoption could not complete. It keeps the ErrSessionLeaseHeld identity (so
// retryable-startup classification and deferred rebuilds keep working — the
// serve releases the session once its turn ends, and the next build attempt
// adopts it) while replacing the leftover/taskkill copy with a next step
// that actually exists: wait for the serve's turn, then reopen.
type ownServeLeaseBusyError struct {
	pid   int
	cause error
}

func (e *ownServeLeaseBusyError) Error() string {
	if e == nil {
		return ""
	}
	base := fmt.Sprintf("this session is held by this desktop's own background runtime for the project (pid %d) — it hands the session back to the desktop once it is no longer using it", e.pid)
	if errors.Is(e.cause, errOwnServeBusyRefused) {
		return base + "; wait for its current turn to finish, then reopen the session"
	}
	return fmt.Sprintf("%s; it could not be asked to release the session right now (%v) — retry in a moment, or restart the desktop (which stops it)", base, e.cause)
}

// Is keeps the lease-held classification for retryable-startup handling
// while the serve is still working on the session.
func (e *ownServeLeaseBusyError) Is(target error) bool {
	return target == agent.ErrSessionLeaseHeld
}

func (e *ownServeLeaseBusyError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

// errOwnServeBusyRefused marks the serve's explicit 409 refusal (turn
// running / session not its current binding) — the copy tells the user to
// wait rather than suggesting a restart.
var errOwnServeBusyRefused = errors.New("serve refused to release the session")

// errOwnServePoolUnavailable marks "no pool / no such serve" states inside
// releaseSessionFromOwnServe. It still lands in an ownServeLeaseBusyError on
// purpose: the holder was already identified as this desktop's own serve, so
// the copy must keep naming that runtime (retry in a moment; a restart stops
// it) instead of falling back to the foreign leftover wording.
var errOwnServePoolUnavailable = errors.New("serve pool unavailable")

// ownServePIDForRoot resolves the spawned-serve pid for a workspace root.
// Production reads the live pool; tests inject ownServePIDForRootFn.
func (a *App) ownServePIDForRoot(root string) int {
	if a == nil {
		return 0
	}
	if a.ownServePIDForRootFn != nil {
		return a.ownServePIDForRootFn(root)
	}
	if a.servePool == nil {
		return 0
	}
	return a.servePool.ServePIDForRoot(root)
}

// sessionTranscriptName derives the name serve's session endpoints expect:
// the transcript base name without the .jsonl suffix (sessionFileForName in
// internal/serve re-appends ".jsonl" under the project's session directory,
// which desktopSessionDir(root) resolves to the same directory).
func sessionTranscriptName(sessionPath string) string {
	base := filepath.Base(strings.TrimSpace(sessionPath))
	// Empty input reads as Base(".") — no name to release, same guard shape
	// as servepool.WorkspaceSlug's drive-root fallback.
	if base == "" || base == "." || base == "/" || base == string(filepath.Separator) {
		return ""
	}
	return strings.TrimSuffix(base, ".jsonl")
}

// releaseSessionFromOwnServe asks the project's spawned serve to release its
// lease on sessionPath (POST /release-session, same channel as the sidebar's
// ownership request). 204/200 = released; any 409 maps to
// errOwnServeBusyRefused so the user-facing copy can say "wait" instead of
// "kill".
func (a *App) releaseSessionFromOwnServe(root, sessionPath string) error {
	if a == nil {
		return errOwnServePoolUnavailable
	}
	if a.ownServeReleaseLeaseFn != nil {
		return a.ownServeReleaseLeaseFn(root, sessionPath)
	}
	if a.servePool == nil {
		return errOwnServePoolUnavailable
	}
	slug := a.servePool.IDForRoot(root)
	if slug == "" {
		return errOwnServePoolUnavailable
	}
	port := a.servePool.Port(slug)
	if port == 0 {
		return errOwnServePoolUnavailable
	}
	token := a.servePool.Token(slug)
	name := sessionTranscriptName(sessionPath)
	if name == "" {
		return errOwnServePoolUnavailable
	}
	body := fmt.Sprintf(`{"name":%q}`, name)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost,
		fmt.Sprintf("http://127.0.0.1:%d/release-session?token=%s", port, token), strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("serve unreachable: %w", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNoContent, resp.StatusCode == http.StatusOK:
		slog.Info("desktop: own serve released the session for adoption",
			"project", slug, "session", name)
		return nil
	case resp.StatusCode == http.StatusConflict:
		return fmt.Errorf("%w: serve returned 409", errOwnServeBusyRefused)
	default:
		return fmt.Errorf("serve returned %d", resp.StatusCode)
	}
}

// withOwnServeLeaseAdoption wraps one lease-acquire attempt: when the acquire
// fails because the session is held by THIS desktop's spawned project serve,
// ask that serve to release the session and retry the acquire once. Every
// other failure (foreign live holder, nil info, no pool) returns the original
// error untouched, byte-for-byte historical behaviour.
func (a *App) withOwnServeLeaseAdoption(root, path string, acquire func() error) error {
	err := acquire()
	if err == nil || !errors.Is(err, agent.ErrSessionLeaseHeld) {
		return err
	}
	var leaseErr *agent.SessionLeaseError
	if !errors.As(err, &leaseErr) || leaseErr == nil {
		return err
	}
	servePID := a.ownServePIDForRoot(root)
	if !ownServeLeaseHolder(leaseErr.Info, servePID) {
		return err
	}
	slog.Info("desktop: session lease held by this desktop's spawned serve; asking it to release",
		"session", filepath.Base(path), "serve_pid", servePID)
	if adoptErr := a.releaseSessionFromOwnServe(root, path); adoptErr != nil {
		slog.Warn("desktop: own-serve lease adoption failed",
			"session", filepath.Base(path), "serve_pid", servePID, "err", adoptErr)
		return &ownServeLeaseBusyError{pid: servePID, cause: adoptErr}
	}
	return acquire()
}
