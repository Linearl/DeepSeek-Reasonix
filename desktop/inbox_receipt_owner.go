package main

import (
	"reasonix/internal/control"
)

type localReceiptOwner struct {
	tab        *WorkspaceTab
	ctrl       control.SessionAPI
	path       string
	generation uint64
	boundTabID string
}
