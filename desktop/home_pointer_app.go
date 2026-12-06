package main

// Task 846: Wails bindings for the change-data-home lab feature. The wizard
// lives in the lab tab behind experimental_home_pointer; these methods are the
// whole write surface (查看路径 / 迁移 / 恢复默认). Storage settings page stays
// read-only by design — these bindings are named HomePointer*/HomeMigration*
// and are NOT referenced from StorageSettingsPage.

import (

	"reasonix/internal/homemigrate"
)

// HomePointerStatusView is the lab card's boot state.
type HomePointerStatusView struct {
	// ExperimentalEnabled mirrors desktop.experimental_home_pointer.
	ExperimentalEnabled bool `json:"experimentalEnabled"`
	// PointerPath is where the pointer file would live (OS-default home).
	PointerPath string `json:"pointerPath"`
	// ActiveHome is the home the process is actually using right now.
	ActiveHome string `json:"activeHome"`
	// DefaultHome is the OS-implied home (the reset target).
	DefaultHome string `json:"defaultHome"`
	// PointerActive is true when the active home came from the pointer file.
	PointerActive bool `json:"pointerActive"`
	// PointerError carries the fallback reason when a pointer file exists
	// but could not be honored (risk 2 diagnostics).
	PointerError string `json:"pointerError"`
	// MigrationLockActive reports a live migration mutex from any process.
	MigrationLockActive bool `json:"migrationLockActive"`
}

// HomeMigrationPreviewView is the wizard's step-2 payload: validation result,
// advisory warnings, and the six risks to acknowledge.
type HomeMigrationPreviewView struct {
	Valid    bool               `json:"valid"`
	Source   string             `json:"source"`
	Target   string             `json:"target"`
	Warnings []string           `json:"warnings"`
	Error    string             `json:"error"`
	Risks    []homemigrate.Risk `json:"risks"`
}

// HomeMigrationResultView is Execute's terminal outcome.
type HomeMigrationResultView struct {
	Success bool   `json:"success"`
	Phase   string `json:"phase"`
	Detail  string `json:"detail"`
}










