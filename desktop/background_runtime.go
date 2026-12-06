package main

import (
	"time"

	"reasonix/internal/control"
	"reasonix/internal/workspacelease"
)

// ActiveWorkView is the structured Desktop contract for work that prevents a
// controller rebuild or a destructive tab action. Jobs is always a JSON array.
type ActiveWorkView struct {
	Running       bool      `json:"running"`
	PendingPrompt bool      `json:"pendingPrompt"`
	Cancellable   bool      `json:"cancellable"`
	Jobs          []JobView `json:"jobs"`
}

// JobCancelBatchView reports which requested jobs accepted cancellation. Both
// slices are initialized so Wails never sends null to React.
type JobCancelBatchView struct {
	Cancelled  []string `json:"cancelled"`
	NotRunning []string `json:"notRunning"`
}

// BackgroundRuntimeView is one visible or detached runtime with active work.
// TabID is an opaque process-local handle; paths and session writer ids are
// deliberately omitted from this user-facing contract.
type BackgroundRuntimeView struct {
	TabID         string    `json:"tabId"`
	Title         string    `json:"title"`
	Detached      bool      `json:"detached"`
	Running       bool      `json:"running"`
	PendingPrompt bool      `json:"pendingPrompt"`
	Jobs          []JobView `json:"jobs"`
}

// WorkspaceConflictView describes a currently-waiting Delivery writer without
// exposing the lock path, process id, or session path.
type WorkspaceConflictView struct {
	State             string         `json:"state"`
	OwnerTabID        string         `json:"ownerTabId,omitempty"`
	OwnerTitle        string         `json:"ownerTitle,omitempty"`
	OwnerScope        string         `json:"ownerScope,omitempty"`
	OwnerLabel        string         `json:"ownerLabel,omitempty"`
	OwnerWork         ActiveWorkView `json:"ownerWork"`
	CanReveal         bool           `json:"canReveal"`
	CanCreateWorktree bool           `json:"canCreateWorktree"`
}

func activeWorkForController(ctrl control.SessionAPI) ActiveWorkView {
	view := ActiveWorkView{Jobs: []JobView{}}
	if ctrl == nil {
		return view
	}
	status := ctrl.RuntimeStatus()
	view.Running = status.Running
	view.PendingPrompt = status.PendingPrompt
	view.Cancellable = status.Cancellable
	for _, job := range ctrl.Jobs() {
		// Interrupted jobs are already stopped and must not block close/archive.
		if string(job.Status) == "interrupted" {
			continue
		}
		view.Jobs = append(view.Jobs, JobView{
			ID: job.ID, Kind: job.Kind, Label: job.Label, Detail: job.Detail,
			Status: job.Status, StartedAt: job.StartedAt, Tps: job.Tps,
			ParentToolCallID: job.ParentToolCallID,
		})
	}
	return view
}

func (v ActiveWorkView) active() bool {
	return v.Running || v.PendingPrompt || len(v.Jobs) > 0
}







type backgroundRuntimeSnapshot struct {
	id       string
	ctrl     control.SessionAPI
	detached bool
	title    string
}







type workspaceLeaseReporter interface {
	WorkspaceLeaseState() workspacelease.State
	WorkspaceLeaseHeldKeys() []string
}

func controllerWorkspaceLeaseState(ctrl control.SessionAPI) workspacelease.State {
	if reporter, ok := ctrl.(workspaceLeaseReporter); ok {
		return reporter.WorkspaceLeaseState()
	}
	return workspacelease.State{}
}

func leaseDomainsOverlap(waitingRoot string, waiting workspacelease.State, holderRoot string, holder workspacelease.State) bool {
	return workspacelease.LeaseStatesOverlap(waitingRoot, waiting, holderRoot, holder)
}





// stopAndCloseGrace bounds how long stop_and_close waits for owned work to exit
// before it closes the tab and detaches the work instead (task 162). A variable
// so tests can shrink the wait.
var stopAndCloseGrace = 15 * time.Second


