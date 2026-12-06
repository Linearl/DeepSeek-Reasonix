package main

import (
	"sync/atomic"

)

const rewindForkAttachError = "conversation fork was created but could not be opened; open the recovery branch from session history"

// forkTabBeforePublishHookForTest forces the persistence-to-publish interleaving.
var forkTabBeforePublishHookForTest atomic.Pointer[func()]

type forkedSessionTabOpen struct {
	tab                 TabMeta
	workspaceReferenced bool
}

// ForkWorktreeResultView distinguishes a real isolated fork from a safe shared
// fallback and from a dirty-source refusal. The ordinary ForkForTab contract is
// intentionally unchanged for embedded frontend/backend compatibility.
type ForkWorktreeResultView struct {
	Tab              TabMeta `json:"tab"`
	Isolated         bool    `json:"isolated"`
	FallbackToShared bool    `json:"fallbackToShared,omitempty"`
	SourceDirty      bool    `json:"sourceDirty,omitempty"`
	Branch           string  `json:"branch,omitempty"`
}










