package main

import (

	"reasonix/internal/agentimport"
)

// AgentImportSourceView reports one external tool's detection state for the
// import panel (tl1422). An undetected tool still appears so the UI can say so.
type AgentImportSourceView struct {
	Tool     string            `json:"tool"`
	Detected bool              `json:"detected"`
	Paths    map[string]string `json:"paths,omitempty"` // kind → discovered path
	Note     string            `json:"note,omitempty"`
	Items    int               `json:"items"`
}

// AgentImportItemView is one importable item with its converted content
// preview and the conflict state of Reasonix's target storage.
type AgentImportItemView struct {
	ID          string `json:"id"`
	Tool        string `json:"tool"`
	Kind        string `json:"kind"` // "command" | "skill" | "mcp"
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	SourcePath  string `json:"sourcePath,omitempty"`
	Preview     string `json:"preview,omitempty"`
	Conflict    bool   `json:"conflict"`
	// NativelyActive marks items Reasonix already discovers in the home
	// convention dirs (~/.claude …); importing duplicates them into the
	// Reasonix home dirs.
	NativelyActive bool     `json:"nativelyActive"`
	Recommended    bool     `json:"recommended"`
	Notes          []string `json:"notes,omitempty"`
}

// AgentImportScanView is the import panel's data.
type AgentImportScanView struct {
	Sources []AgentImportSourceView `json:"sources"`
	Items   []AgentImportItemView   `json:"items"`
}

// AgentImportRequestView selects one scanned item plus its conflict handling.
type AgentImportRequestView struct {
	ID     string `json:"id"`
	Policy string `json:"policy"` // "skip" | "overwrite" | "rename"; default skip
}

// AgentImportOutcomeView is one receipt line.
type AgentImportOutcomeView struct {
	ID     string `json:"id"`
	Tool   string `json:"tool"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Status string `json:"status"` // "imported" | "renamed" | "skipped" | "failed"
	Detail string `json:"detail,omitempty"`
}

// AgentImportReceiptView is the import summary: success/skip/fail counts plus
// the per-item detail the UI can expand on failures.
type AgentImportReceiptView struct {
	Imported int                      `json:"imported"`
	Skipped  int                      `json:"skipped"`
	Failed   int                      `json:"failed"`
	Items    []AgentImportOutcomeView `json:"items"`
	// Refreshed reports which live surfaces were reloaded after the import
	// (skills rebuild + command rescan). False entries mean the session was
	// busy; the files are on disk and load on the next rebuild.
	SkillsRefreshed  bool `json:"skillsRefreshed"`
	CommandsReloaded bool `json:"commandsReloaded"`
}

// agentImportScanner builds the read-only scanner over the real home and
// Reasonix target dirs, with current MCP names for conflict detection.
func agentImportScanner() agentimport.Scanner {
	return agentimport.Scanner{
		ExistingMCPNames: agentimport.LoadExistingMCPNames(),
	}
}






