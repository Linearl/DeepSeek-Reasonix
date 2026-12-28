package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"reasonix/internal/control"
	"reasonix/internal/doctor"
)

// These probes also compile against the affected build. TryLock gives a
// deterministic failure instead of wedging the test on the old read lock.
type analysisProbe2566 struct {
	control.SessionAPI
	read func(string)
	path string
}

func (c *analysisProbe2566) SessionPath() string {
	c.read("path")
	return c.path
}

func (c *analysisProbe2566) SessionDir() string {
	c.read("dir")
	return "  synthetic  "
}

func analysisApp2566(t *testing.T) (*App, *WorkspaceTab, *analysisProbe2566) {
	t.Helper()
	a := &App{}
	ctrl := &analysisProbe2566{read: func(string) {}, path: "  synthetic.jsonl  "}
	tab := &WorkspaceTab{ID: "one", Ctrl: ctrl, SessionGeneration: 1}
	a.tabs = map[string]*WorkspaceTab{tab.ID: tab}
	a.activeTabID = tab.ID
	source, auth, collect := crashAnalysisSourceDir, crashAnalysisGhAuth, hangResponsivenessCollect
	t.Cleanup(func() {
		crashAnalysisSourceDir, crashAnalysisGhAuth, hangResponsivenessCollect = source, auth, collect
	})
	crashAnalysisSourceDir = func() string { return "synthetic" }
	crashAnalysisGhAuth = func() (bool, string) { return true, "" }
	hangResponsivenessCollect = func(string, time.Time) (doctor.ResponsivenessReport, error) {
		t.Fatal("unexpected probe")
		return doctor.ResponsivenessReport{}, nil
	}
	return a, tab, ctrl
}

func TestAnalysisProbe2566ExternalReads(t *testing.T) {
	a, tab, ctrl := analysisApp2566(t)
	check := func(step string) {
		if !a.mu.TryLock() {
			t.Fatalf("%s called while holding App.mu", step)
		}
		a.mu.Unlock()
	}
	ctrl.read = check
	hangResponsivenessCollect = func(path string, _ time.Time) (doctor.ResponsivenessReport, error) {
		check("doctor")
		if path != "synthetic.jsonl" {
			t.Fatalf("unexpected path %q", path)
		}
		return doctor.ResponsivenessReport{Verdict: "idle"}, nil
	}
	if got := a.HangAnalysisAvailability(); !got.Ready || got.Verdict != "idle" || got.Hung {
		t.Fatalf("live session lost: %+v", got)
	}
	if got := a.CrashAnalysisAvailability(); !got.WorkspaceReady || !got.Ready {
		t.Fatalf("live workspace lost: %+v", got)
	}
	a.activeTabID = "elsewhere"
	if path, dir := a.sessionLocationForTab(tab.ID); path != "synthetic.jsonl" || dir != "synthetic" {
		t.Fatalf("named tab not pinned: %q, %q", path, dir)
	}
}

func TestAnalysisProbe2566Unavailable(t *testing.T) {
	for _, kind := range []string{"absent", "readonly", "starting"} {
		t.Run(kind, func(t *testing.T) {
			a, tab, ctrl := analysisApp2566(t)
			ctrl.read = func(step string) { t.Fatalf("unavailable tab read %s", step) }
			switch kind {
			case "absent":
				delete(a.tabs, tab.ID)
			case "readonly":
				tab.ReadOnly = true
			case "starting":
				tab.Ctrl = nil
			}
			if report := a.CrashAnalysisAvailability(); report.WorkspaceReady || !report.Ready {
				t.Fatalf("workspace is informational only: %+v", report)
			}
			if got := a.HangAnalysisAvailability(); got.Ready || got.SessionPath != "" {
				t.Fatalf("unexpected hang target: %+v", got)
			}
			if path, dir := a.sessionLocationForTab(tab.ID); path != "" || dir != "" {
				t.Fatalf("unexpected location %q, %q", path, dir)
			}
		})
	}
}

func TestAnalysisProbe2566RejectsChangedBinding(t *testing.T) {
	for _, change := range []string{"active", "replace", "controller", "generation", "readonly", "path", "lease", "during-doctor", "during-dir"} {
		t.Run(change, func(t *testing.T) {
			a, tab, ctrl := analysisApp2566(t)
			mutate := func() {
				if !a.mu.TryLock() {
					t.Fatal("external call blocked a concurrent writer")
				}
				defer a.mu.Unlock()
				switch change {
				case "active":
					a.activeTabID = "elsewhere"
				case "replace":
					a.tabs[tab.ID] = &WorkspaceTab{ID: tab.ID, Ctrl: ctrl, SessionGeneration: 1}
				case "controller":
					tab.Ctrl = &analysisProbe2566{}
				case "readonly":
					tab.ReadOnly = true
				case "path":
					tab.SessionPath = "other.jsonl"
				case "lease":
					tab.StoreSessionLeaseRuntimeKey("new-lease")
				default:
					tab.SessionGeneration++
				}
			}
			ctrl.read = func(step string) {
				when := "path"
				if change == "during-dir" {
					when = "dir"
				}
				if change != "during-doctor" && step == when {
					mutate()
				}
			}
			if change == "during-dir" {
				if path, dir := a.sessionLocationForTab(tab.ID); path != "" || dir != "" {
					t.Fatalf("mixed location %q, %q", path, dir)
				}
				return
			}
			if change == "during-doctor" {
				hangResponsivenessCollect = func(string, time.Time) (doctor.ResponsivenessReport, error) {
					mutate()
					return doctor.ResponsivenessReport{Verdict: "silent"}, nil
				}
			}
			if report, path, err := a.collectActiveSessionResponsiveness(); err == nil || path != "" || report.Verdict != "" {
				t.Fatalf("stale result %+v, %q, %v", report, path, err)
			}
		})
	}
}

func TestAnalysisProbe2566EmptyAndError(t *testing.T) {
	a, tab, ctrl := analysisApp2566(t)
	tab.Ctrl = &hangProbeCtrlStub{sessionPath: "  "}
	if _, path, err := a.collectActiveSessionResponsiveness(); err == nil || path != "" {
		t.Fatalf("empty path admitted %q, %v", path, err)
	}
	tab.Ctrl = ctrl
	want := errors.New("probe failed")
	hangResponsivenessCollect = func(string, time.Time) (doctor.ResponsivenessReport, error) {
		return doctor.ResponsivenessReport{}, want
	}
	if _, path, err := a.collectActiveSessionResponsiveness(); !errors.Is(err, want) || path != scrubUserPaths("synthetic.jsonl") {
		t.Fatalf("probe failure lost %q, %v", path, err)
	}
}

func TestAnalysisProbe2566LeaseHandoff(t *testing.T) {
	a, tab, _ := analysisApp2566(t)
	tab.SessionPath = "new.jsonl"
	// A stale tab field without a matching lease must not hide a live controller.
	if path, _ := a.sessionLocationForTab(tab.ID); path != "synthetic.jsonl" {
		t.Fatalf("unleased field shadowed controller: %q", path)
	}
	tab.StoreSessionLeaseRuntimeKey(sessionRuntimeKey(tab.SessionPath))
	if path, dir := a.sessionLocationForTab(tab.ID); path != "" || dir != "" {
		t.Fatalf("controller still at old path during lease handoff: %q, %q", path, dir)
	}
	if _, path, err := a.collectActiveSessionResponsiveness(); err == nil || path != "" {
		t.Fatalf("probed old path during lease handoff: %q, %v", path, err)
	}
	tab.SessionPath = "synthetic.jsonl"
	tab.StoreSessionLeaseRuntimeKey(sessionRuntimeKey(tab.SessionPath))
	if path, dir := a.sessionLocationForTab(tab.ID); path != "synthetic.jsonl" || dir != "synthetic" {
		t.Fatalf("matching lease rejected: %q, %q", path, dir)
	}
}

func TestAnalysisProbe2566ControllerPromotesBeforeTab(t *testing.T) {
	for _, step := range []string{"dir", "doctor"} {
		t.Run(step, func(t *testing.T) {
			a, tab, ctrl := analysisApp2566(t)
			tab.SessionPath = "synthetic.jsonl"
			tab.StoreSessionLeaseRuntimeKey(sessionRuntimeKey(tab.SessionPath))
			if step == "dir" {
				ctrl.read = func(op string) {
					if op == "dir" {
						ctrl.path = "promoted.jsonl"
					}
				}
				if path, dir := a.sessionLocationForTab(tab.ID); path != "" || dir != "" {
					t.Fatalf("stale pre-promotion location %q, %q", path, dir)
				}
				return
			}
			hangResponsivenessCollect = func(string, time.Time) (doctor.ResponsivenessReport, error) {
				ctrl.path = "promoted.jsonl"
				return doctor.ResponsivenessReport{Verdict: "silent"}, nil
			}
			if report, path, err := a.collectActiveSessionResponsiveness(); err == nil || path != "" || report.Verdict != "" {
				t.Fatalf("stale pre-promotion verdict %+v, %q, %v", report, path, err)
			}
		})
	}
}

// The crash readiness check never calls a controller, so external read probes
// alone cannot catch a rollback of just this entry to the recursive reader.
func TestAnalysisProbe2566CrashAvailabilityLock(t *testing.T) {
	src, err := os.ReadFile("crash_analysis.go")
	if err != nil {
		t.Fatal(err)
	}
	body, ok := extractGoFuncBody(string(src), "CrashAnalysisAvailability")
	if !ok || strings.Contains(body, ".tabIsReadOnly(") || !strings.Contains(body, ".analysisTarget(") {
		t.Fatal("crash availability must use the single-lock target snapshot")
	}
}
