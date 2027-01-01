package main

import (
	"reasonix/internal/control"
)

type localReceiptOwner struct {
	tab              *WorkspaceTab
	ctrl             control.SessionAPI
	path             string
	generation       uint64
	boundTabID       string
	approvalRevision string // remote policy CAS, in addition to the binding
	expectedModelRef string // model that offered the requested effort
}
