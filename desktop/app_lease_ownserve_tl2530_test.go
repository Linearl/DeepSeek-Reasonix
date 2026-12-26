package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"reasonix/internal/agent"
)

// tl2530: the desktop's own spawned project serve (servepool) holding a
// session lease must be an adoptable holder, not a "leftover background
// process". These tests pin the recognition, the release-then-retry
// adoption, and the user-facing copy. The adoption orchestration test IS the
// break-means-red case: reverting to the old three-state judgement (self /
// dead orphan / live foreign) never asks the serve to release, so the first
// acquire error surfaces verbatim and the test goes red.

func TestOwnServeLeaseHolderRecognizesSpawnedServeOnly(t *testing.T) {
	servePID := 4242
	cases := []struct {
		name     string
		info     *agent.SessionLeaseInfo
		servePID int
		want     bool
	}{
		{"matching pid", &agent.SessionLeaseInfo{PID: servePID, WriterID: "serve-writer"}, servePID, true},
		{"foreign pid", &agent.SessionLeaseInfo{PID: 9999, WriterID: "other"}, servePID, false},
		{"self pid without serve", &agent.SessionLeaseInfo{PID: 1234}, 0, false},
		{"nil info", nil, servePID, false},
		{"zero holder pid", &agent.SessionLeaseInfo{PID: 0}, servePID, false},
		{"zero serve pid", &agent.SessionLeaseInfo{PID: servePID}, 0, false},
	}
	for _, tc := range cases {
		if got := ownServeLeaseHolder(tc.info, tc.servePID); got != tc.want {
			t.Fatalf("%s: ownServeLeaseHolder = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestWithOwnServeLeaseAdoptionReleasesAndRetries(t *testing.T) {
	const servePID = 4242
	path := `D:\proj\.reasonix\sessions\tl2530-adopt.jsonl`
	root := `D:\proj`

	attempts := 0
	acquireErr := func() error {
		attempts++
		if attempts == 1 {
			// The exact shape agent.TryAcquireSessionLease produces when the
			// OS lock/registry is held and the on-disk identity names the
			// spawned serve.
			return &agent.SessionLeaseError{
				Path: path,
				Info: &agent.SessionLeaseInfo{SessionPath: path, PID: servePID, WriterID: "serve-writer"},
			}
		}
		return nil
	}
	releaseCalls := 0
	app := &App{
		ownServePIDForRootFn:   func(string) int { return servePID },
		ownServeReleaseLeaseFn: func(gotRoot, gotPath string) error { releaseCalls++; return nil },
	}

	if err := app.withOwnServeLeaseAdoption(root, path, acquireErr); err != nil {
		t.Fatalf("adoption failed: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("acquire attempts = %d, want 2 (fail once, adopt, retry once)", attempts)
	}
	if releaseCalls != 1 {
		t.Fatalf("release-session calls = %d, want 1", releaseCalls)
	}
}

func TestWithOwnServeLeaseAdoptionLeavesForeignHolderUntouched(t *testing.T) {
	path := `D:\proj\.reasonix\sessions\tl2530-foreign.jsonl`
	held := &agent.SessionLeaseError{
		Path: path,
		Info: &agent.SessionLeaseInfo{SessionPath: path, PID: 9999, WriterID: "third-party"},
	}
	releaseCalls := 0
	app := &App{
		ownServePIDForRootFn:   func(string) int { return 4242 },
		ownServeReleaseLeaseFn: func(string, string) error { releaseCalls++; return nil },
	}
	err := app.withOwnServeLeaseAdoption(`D:\proj`, path, func() error { return held })
	if !errors.Is(err, agent.ErrSessionLeaseHeld) {
		t.Fatalf("foreign holder error changed identity: %v", err)
	}
	if releaseCalls != 0 {
		t.Fatalf("release-session called %d times for a foreign holder, want 0", releaseCalls)
	}
	var leaseErr *agent.SessionLeaseError
	if !errors.As(err, &leaseErr) {
		t.Fatalf("foreign holder error lost its SessionLeaseError shape: %T", err)
	}
}

func TestWithOwnServeLeaseAdoptionNilInfoKeepsHistoricalPath(t *testing.T) {
	held := &agent.SessionLeaseError{Path: `D:\proj\s.jsonl`} // no Info
	releaseCalls := 0
	app := &App{
		ownServePIDForRootFn:   func(string) int { return 4242 },
		ownServeReleaseLeaseFn: func(string, string) error { releaseCalls++; return nil },
	}
	err := app.withOwnServeLeaseAdoption(`D:\proj`, `D:\proj\s.jsonl`, func() error { return held })
	if !errors.Is(err, agent.ErrSessionLeaseHeld) || releaseCalls != 0 {
		t.Fatalf("nil-Info path must stay historical (no adoption), got err=%v releaseCalls=%d", err, releaseCalls)
	}
}

func TestWithOwnServeLeaseAdoptionBusyRefusalCarriesWaitCopy(t *testing.T) {
	const servePID = 4242
	path := `D:\proj\.reasonix\sessions\tl2530-busy.jsonl`
	attempts := 0
	app := &App{
		ownServePIDForRootFn: func(string) int { return servePID },
		ownServeReleaseLeaseFn: func(string, string) error {
			return fmt.Errorf("%w: serve returned 409", errOwnServeBusyRefused)
		},
	}
	err := app.withOwnServeLeaseAdoption(`D:\proj`, path, func() error {
		attempts++
		if attempts == 1 {
			return &agent.SessionLeaseError{
				Path: path,
				Info: &agent.SessionLeaseInfo{PID: servePID, WriterID: "serve-writer"},
			}
		}
		t.Fatal("acquire must not be retried after a busy refusal")
		return nil
	})
	if err == nil {
		t.Fatal("busy refusal must surface an error")
	}
	if !errors.Is(err, agent.ErrSessionLeaseHeld) {
		t.Fatalf("own-serve busy error must keep the lease-held identity for retryable-startup, got %v", err)
	}
	var busy *ownServeLeaseBusyError
	if !errors.As(err, &busy) {
		t.Fatalf("expected *ownServeLeaseBusyError, got %T", err)
	}
	msg := err.Error()
	if strings.Contains(msg, "leftover") || strings.Contains(msg, "taskkill") {
		t.Fatalf("own-serve copy must not read as a leftover (got %q)", msg)
	}
	if !strings.Contains(msg, "wait for its current turn") {
		t.Fatalf("busy copy must point at the real next step (got %q)", msg)
	}
	if !strings.Contains(msg, fmt.Sprintf("pid %d", servePID)) {
		t.Fatalf("copy must name the holder pid (got %q)", msg)
	}
}

func TestWithOwnServeLeaseAdoptionUnavailablePoolKeepsErrorButOwnCopy(t *testing.T) {
	const servePID = 4242
	path := `D:\proj\.reasonix\sessions\tl2530-nopool.jsonl`
	attempts := 0
	app := &App{
		ownServePIDForRootFn: func(string) int { return servePID },
		// release fn absent AND servePool nil -> unavailable.
	}
	err := app.withOwnServeLeaseAdoption(`D:\proj`, path, func() error {
		attempts++
		if attempts == 1 {
			return &agent.SessionLeaseError{
				Path: path,
				Info: &agent.SessionLeaseInfo{PID: servePID, WriterID: "serve-writer"},
			}
		}
		return nil
	})
	if err == nil {
		t.Fatal("unavailable pool must surface an error")
	}
	var busy *ownServeLeaseBusyError
	if !errors.As(err, &busy) {
		t.Fatalf("expected *ownServeLeaseBusyError, got %T (%v)", err, err)
	}
	msg := err.Error()
	if strings.Contains(msg, "leftover") || strings.Contains(msg, "taskkill") {
		t.Fatalf("own-serve copy must not read as a leftover (got %q)", msg)
	}
	if !strings.Contains(msg, "retry in a moment") {
		t.Fatalf("unavailable-pool copy must point at retrying (got %q)", msg)
	}
}

// Foreign and self holders keep the historical sessionLeaseBusyError copy —
// the adoption path must not have flattened the three-state decision.
func TestSessionLeaseBusyErrorForeignAndSelfCopyUnchanged(t *testing.T) {
	foreign := userFacingSessionLeaseError("", &agent.SessionLeaseError{
		Path: `D:\p\s.jsonl`,
		Info: &agent.SessionLeaseInfo{PID: 9999, WriterID: "third-party"},
	})
	foreignMsg := foreign.Error()
	if !strings.Contains(foreignMsg, "leftover background process (pid 9999)") || !strings.Contains(foreignMsg, "taskkill /PID 9999") {
		t.Fatalf("foreign holder copy changed (got %q)", foreignMsg)
	}

	selfErr := userFacingSessionLeaseError("", &agent.SessionLeaseError{
		Path: `D:\p\s.jsonl`,
		Info: &agent.SessionLeaseInfo{PID: os.Getpid(), WriterID: "own"},
	})
	if msg := selfErr.Error(); !strings.Contains(msg, "already open in this Reasonix instance") {
		t.Fatalf("self holder copy changed (got %q)", msg)
	}
}

// setTabStartupError funnels every startup error through
// userFacingSessionLeaseError; the own-serve copy must survive that pass
// unwrapped (no leftover/taskkill flattening on the startup banner).
func TestUserFacingSessionLeaseErrorKeepsOwnServeBusyVerbatim(t *testing.T) {
	busy := &ownServeLeaseBusyError{pid: 4242, cause: errOwnServeBusyRefused}
	got := userFacingSessionLeaseError("", busy)
	if _, isBusy := got.(*ownServeLeaseBusyError); !isBusy {
		t.Fatalf("own-serve busy error was re-wrapped into %T (%v)", got, got)
	}
	if got.Error() != busy.Error() {
		t.Fatalf("own-serve copy changed through the wrapper: %q -> %q", busy.Error(), got.Error())
	}
	if !errors.Is(got, agent.ErrSessionLeaseHeld) {
		t.Fatalf("wrapped pass must keep the lease-held identity, got %v", got)
	}
}

func TestSessionTranscriptNameStripsSuffix(t *testing.T) {
	cases := map[string]string{
		`D:\proj\.reasonix\sessions\abc.jsonl`: "abc",
		`/proj/sessions/abc.jsonl`:             "abc",
		`D:\proj\sessions\abc`:                 "abc",
		"":                                     "",
	}
	for in, want := range cases {
		if got := sessionTranscriptName(in); got != want {
			t.Fatalf("sessionTranscriptName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReleaseSessionFromOwnServeWithoutPoolIsUnavailable(t *testing.T) {
	app := &App{} // no pool, no seams
	if err := app.releaseSessionFromOwnServe(`D:\proj`, `D:\proj\.reasonix\sessions\s.jsonl`); !errors.Is(err, errOwnServePoolUnavailable) {
		t.Fatalf("no-pool release = %v, want errOwnServePoolUnavailable", err)
	}
}
