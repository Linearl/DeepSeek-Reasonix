package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/remote"
	"reasonix/internal/control"
	"reasonix/internal/jobs"
	"reasonix/internal/workspacelease"
)

type backgroundRuntimeController struct {
	stubSessionAPI
	status     control.RuntimeStatus
	jobs       []jobs.View
	lease      workspacelease.State
	leaseKeys  []string
	cancelled  []string
	turnCancel int
	closed     bool
}

func (c *backgroundRuntimeController) RuntimeStatus() control.RuntimeStatus { return c.status }
func (c *backgroundRuntimeController) Jobs() []jobs.View {
	return append([]jobs.View(nil), c.jobs...)
}
func (c *backgroundRuntimeController) CancelJob(id string) bool {
	for _, job := range c.jobs {
		if job.ID == id {
			c.cancelled = append(c.cancelled, id)
			return true
		}
	}
	return false
}
func (c *backgroundRuntimeController) Cancel() { c.turnCancel++ }
func (c *backgroundRuntimeController) WorkspaceLeaseState() workspacelease.State {
	state := c.lease
	state.HeldKeys = append([]string(nil), c.leaseKeys...)
	return state
}
func (c *backgroundRuntimeController) WorkspaceLeaseHeldKeys() []string {
	return append([]string(nil), c.leaseKeys...)
}
func (c *backgroundRuntimeController) Snapshot() error          { return nil }
func (c *backgroundRuntimeController) SetSessionPath(string)    {}
func (c *backgroundRuntimeController) SessionPath() string      { return "" }
func (c *backgroundRuntimeController) SessionDir() string       { return "" }
func (c *backgroundRuntimeController) PlanMode() bool           { return false }
func (c *backgroundRuntimeController) AutoApproveTools() bool   { return false }
func (c *backgroundRuntimeController) Goal() string             { return "" }
func (c *backgroundRuntimeController) ToolApprovalMode() string { return control.ToolApprovalAsk }
func (c *backgroundRuntimeController) Close()                   { c.closed = true }
func (c *backgroundRuntimeController) Label() string            { return "" }
func (c *backgroundRuntimeController) ModelRef() string         { return "" }
func (c *backgroundRuntimeController) WorkspaceRoot() string    { return "" }

func TestBackgroundRuntimeAPIsKeepDetachedJobsActionable(t *testing.T) {
	targetCtrl := &backgroundRuntimeController{
		status: control.RuntimeStatus{BackgroundJobs: 1},
		jobs:   []jobs.View{{ID: "job-target", Kind: "bash", Label: "target tests", Status: "running", StartedAt: 1}},
	}
	focusedCtrl := &backgroundRuntimeController{
		status: control.RuntimeStatus{BackgroundJobs: 1},
		jobs:   []jobs.View{{ID: "job-focused", Kind: "bash", Label: "focused tests", Status: "running", StartedAt: 2}},
	}
	target := &WorkspaceTab{ID: "target", TopicTitle: "Detached task", Ctrl: targetCtrl}
	focused := &WorkspaceTab{ID: "focused", TopicTitle: "Focused task", Ctrl: focusedCtrl}
	app := &App{
		registry:         desktopremote.NewRegistry(),
		tabs:             map[string]*WorkspaceTab{"focused": focused},
		tabOrder:         []string{"focused"},
		activeTabID:      "focused",
		detachedSessions: map[string]*WorkspaceTab{"session-target": target},
	}

	work := app.ActiveWorkForTab("target")
	if len(work.Jobs) != 1 || work.Jobs[0].ID != "job-target" {
		t.Fatalf("ActiveWorkForTab(target) = %+v, want target job", work)
	}
	result, err := app.CancelJobsForTab("target", []string{"job-target", "job-target", "missing"})
	if err != nil {
		t.Fatalf("CancelJobsForTab: %v", err)
	}
	if len(result.Cancelled) != 1 || result.Cancelled[0] != "job-target" || len(result.NotRunning) != 1 || result.NotRunning[0] != "missing" {
		t.Fatalf("CancelJobsForTab result = %+v", result)
	}
	if len(targetCtrl.cancelled) != 1 || len(focusedCtrl.cancelled) != 0 {
		t.Fatalf("cancellation routing target=%v focused=%v", targetCtrl.cancelled, focusedCtrl.cancelled)
	}

	runtimes := app.BackgroundRuntimes()
	if len(runtimes) != 2 {
		t.Fatalf("BackgroundRuntimes = %+v, want visible and detached", runtimes)
	}
	var foundDetached bool
	for _, runtime := range runtimes {
		if runtime.TabID == "target" {
			foundDetached = runtime.Detached && runtime.Title == "Detached task" && len(runtime.Jobs) == 1
		}
	}
	if !foundDetached {
		t.Fatalf("detached runtime missing from %+v", runtimes)
	}
}

func TestBackgroundRuntimesForwardJobTps(t *testing.T) {
	ctrl := &backgroundRuntimeController{
		status: control.RuntimeStatus{BackgroundJobs: 1},
		jobs:   []jobs.View{{ID: "task-1", Kind: "task", Label: "subagent", Status: "running", StartedAt: 100, Tps: 37, ParentToolCallID: "call-1"}},
	}
	app := &App{
		tabs:        map[string]*WorkspaceTab{"tab-1": {ID: "tab-1", TopicTitle: "Main", Ctrl: ctrl}},
		tabOrder:    []string{"tab-1"},
		activeTabID: "tab-1",
	}
	runtimes := app.BackgroundRuntimes()
	if len(runtimes) != 1 || len(runtimes[0].Jobs) != 1 {
		t.Fatalf("BackgroundRuntimes = %+v, want 1 runtime with 1 job", runtimes)
	}
	if got := runtimes[0].Jobs[0].Tps; got != 37 {
		t.Fatalf("BackgroundRuntimes job Tps = %d, want 37", got)
	}
	if got := runtimes[0].Jobs[0].ParentToolCallID; got != "call-1" {
		t.Fatalf("BackgroundRuntimes job ParentToolCallID = %q, want call-1", got)
	}
}

func TestCancelJobForLocalRuntimeByExplicitTab(t *testing.T) {
	localCtrl := &backgroundRuntimeController{
		status: control.RuntimeStatus{BackgroundJobs: 1},
		jobs:   []jobs.View{{ID: "job-local", Kind: "bash", Status: "running"}},
	}
	app := &App{
		registry:    desktopremote.NewRegistry(),
		tabs:        map[string]*WorkspaceTab{"local": {ID: "local", Ctrl: localCtrl}},
		tabOrder:    []string{"local"},
		activeTabID: "local",
	}

	listed := app.JobsForTab("local")
	if len(listed) != 1 || listed[0].ID != "job-local" {
		t.Fatalf("JobsForTab(local) = %+v, want local job", listed)
	}
	cancelled, err := app.CancelJobForTab("local", "job-local")
	if err != nil {
		t.Fatalf("CancelJobForTab(local): %v", err)
	}
	if !cancelled || len(localCtrl.cancelled) != 1 || localCtrl.cancelled[0] != "job-local" {
		t.Fatalf("local cancellation = %t, calls=%v; want local job cancelled", cancelled, localCtrl.cancelled)
	}
}

func TestWorkspaceConflictIdentifiesExactLocalWriterWithoutIdentity(t *testing.T) {
	root := t.TempDir()
	waiterCtrl := &backgroundRuntimeController{
		status: control.RuntimeStatus{Running: true},
		lease:  workspacelease.State{Waiting: true},
	}
	ownerCtrl := &backgroundRuntimeController{
		status: control.RuntimeStatus{BackgroundJobs: 1},
		jobs:   []jobs.View{{ID: "owner-job", Kind: "bash", Status: "running"}},
		lease:  workspacelease.State{Acquired: true},
	}
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"waiter": {ID: "waiter", WorkspaceRoot: root, Ctrl: waiterCtrl},
			"owner":  {ID: "owner", TopicTitle: "Writing task", WorkspaceRoot: root, Ctrl: ownerCtrl},
		},
		tabOrder:    []string{"waiter", "owner"},
		activeTabID: "waiter",
	}

	conflict := app.WorkspaceConflictForTab("waiter")
	if conflict.State != "local" || conflict.OwnerTabID != "owner" || conflict.OwnerTitle != "Writing task" || !conflict.CanReveal {
		t.Fatalf("WorkspaceConflictForTab = %+v, want exact local owner", conflict)
	}
	if len(conflict.OwnerWork.Jobs) != 1 || conflict.OwnerWork.Jobs[0].ID != "owner-job" {
		t.Fatalf("owner work = %+v, want sanitized active work", conflict.OwnerWork)
	}
}

func TestWorkspaceConflictMatchesTheWaitingFile(t *testing.T) {
	root := t.TempDir()
	aPath := filepath.Join(root, "a.go")
	bPath := filepath.Join(root, "b.go")
	waiterCtrl := &backgroundRuntimeController{lease: workspacelease.State{
		Waiting: true, Scope: "file", Label: "a.go", WaitingKeys: []string{aPath},
	}}
	wrongCtrl := &backgroundRuntimeController{
		lease: workspacelease.State{Acquired: true, Scope: "file", Label: "b.go"}, leaseKeys: []string{bPath},
	}
	rightCtrl := &backgroundRuntimeController{
		lease: workspacelease.State{Acquired: true, Scope: "file", Label: "a.go"}, leaseKeys: []string{aPath},
	}
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"waiter": {ID: "waiter", WorkspaceRoot: root, Ctrl: waiterCtrl},
			"wrong":  {ID: "wrong", WorkspaceRoot: root, Ctrl: wrongCtrl},
			"right":  {ID: "right", WorkspaceRoot: root, Ctrl: rightCtrl},
		},
		tabOrder: []string{"waiter", "wrong", "right"}, activeTabID: "waiter",
	}

	conflict := app.WorkspaceConflictForTab("waiter")
	if conflict.State != "local" || conflict.OwnerTabID != "right" {
		t.Fatalf("WorkspaceConflictForTab = %+v, want right file owner", conflict)
	}
}

func TestWorkspaceConflictMatchesWaitingFileAcrossNestedWorkspaceRoots(t *testing.T) {
	parent := t.TempDir()
	nested := filepath.Join(parent, "nested")
	if err := os.MkdirAll(filepath.Join(nested, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(nested, "shared.go")
	waiterCtrl := &backgroundRuntimeController{lease: workspacelease.State{
		Waiting: true, Scope: "file", Label: "shared.go", WaitingKeys: []string{path},
	}}
	ownerCtrl := &backgroundRuntimeController{
		lease:     workspacelease.State{Acquired: true, Scope: "file", Label: "shared.go"},
		leaseKeys: []string{path},
	}
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"waiter": {ID: "waiter", WorkspaceRoot: parent, Ctrl: waiterCtrl},
			"owner":  {ID: "owner", WorkspaceRoot: nested, Ctrl: ownerCtrl},
		},
		tabOrder: []string{"waiter", "owner"}, activeTabID: "waiter",
	}

	conflict := app.WorkspaceConflictForTab("waiter")
	if conflict.State != "local" || conflict.OwnerTabID != "owner" {
		t.Fatalf("WorkspaceConflictForTab = %+v, want nested local owner", conflict)
	}
}

func TestWorkspaceConflictAllowsAcquiredOwnerToWaitForAnotherFile(t *testing.T) {
	root := t.TempDir()
	aPath := filepath.Join(root, "a.go")
	waiterCtrl := &backgroundRuntimeController{lease: workspacelease.State{
		Acquired: true, Waiting: true, Scope: "file", Label: "a.go", WaitingKeys: []string{aPath},
	}}
	ownerCtrl := &backgroundRuntimeController{
		lease: workspacelease.State{Acquired: true, Scope: "file", Label: "a.go"}, leaseKeys: []string{aPath},
	}
	app := &App{
		tabs: map[string]*WorkspaceTab{
			"waiter": {ID: "waiter", WorkspaceRoot: root, Ctrl: waiterCtrl},
			"owner":  {ID: "owner", WorkspaceRoot: root, Ctrl: ownerCtrl},
		},
		tabOrder: []string{"waiter", "owner"}, activeTabID: "waiter",
	}

	conflict := app.WorkspaceConflictForTab("waiter")
	if conflict.State != "local" || conflict.OwnerTabID != "owner" {
		t.Fatalf("WorkspaceConflictForTab = %+v, want local owner", conflict)
	}
}

// TestStopAndCloseTimeoutStillClosesTheTab guards task 162: a backend that never
// reports idle must not leave an unclosable tab behind. stop_and_close waits out
// the grace period, then closes the tab and detaches the work to the background
// runtime, where the task panel can still observe and reclaim it.
func TestStopAndCloseTimeoutStillClosesTheTab(t *testing.T) {
	previousGrace := stopAndCloseGrace
	stopAndCloseGrace = 20 * time.Millisecond
	defer func() { stopAndCloseGrace = previousGrace }()

	// This controller keeps reporting Running: Cancel() only counts the call, so
	// the wait can never observe idle — the wedged-backend shape.
	wedgePath := filepath.Join(t.TempDir(), "wedged.jsonl")
	wedged := &backgroundRuntimeController{
		status: control.RuntimeStatus{Running: true, Cancellable: true},
	}
	other := &backgroundRuntimeController{}
	app := &App{
		registry: desktopremote.NewRegistry(),
		tabs: map[string]*WorkspaceTab{
			"keep": {ID: "keep", TopicTitle: "Keep", Ctrl: other},
			// ReadOnly keeps the close path off the persistence calls; the
			// active-work decision under test is identical either way.
			"wedged": {ID: "wedged", TopicTitle: "Wedged task", Ctrl: wedged, ReadOnly: true, SessionPath: wedgePath},
		},
		tabOrder:    []string{"keep", "wedged"},
		activeTabID: "keep",
	}

	err := app.CloseTabWithPolicy("wedged", "stop_and_close")
	if err != nil {
		t.Fatalf("stop_and_close failed instead of closing the tab: %v", err)
	}
	if wedged.turnCancel == 0 {
		t.Fatal("stop_and_close never asked the wedged controller to cancel")
	}
	if _, still := app.tabs["wedged"]; still {
		t.Fatal("the tab stayed open after the grace period (task 162: no unclosable tab)")
	}
	if wedged.closed {
		t.Fatal("the detached controller was shut down; the task must keep running in the background")
	}
	var observed bool
	for _, runtime := range app.BackgroundRuntimes() {
		if runtime.TabID == "wedged" {
			observed = runtime.Detached && runtime.Running
		}
	}
	if !observed {
		t.Fatalf("the detached task is missing from the background runtimes: %+v", app.BackgroundRuntimes())
	}
}
