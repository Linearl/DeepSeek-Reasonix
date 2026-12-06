package main

import (
	"context"

	"reasonix/internal/plugin"
)







type sharedHostMCPRegistration struct {
	scope     *plugin.RegistrationScope
	finished  bool
	committed bool
}

// beginSharedHostMCPRegistration attributes only context-scoped connections to
// this build. Unrelated Host writes never become rollback candidates.
func beginSharedHostMCPRegistration(ctx context.Context, host *plugin.Host) (context.Context, *sharedHostMCPRegistration) {
	registration := &sharedHostMCPRegistration{}
	if host == nil {
		return ctx, registration
	}
	registration.scope = host.BeginRegistrationScope()
	return plugin.ContextWithRegistrationScope(ctx, registration.scope), registration
}

func (r *sharedHostMCPRegistration) rollback() {
	if r == nil || r.finished {
		return
	}
	r.finished = true
	if r.scope != nil {
		r.scope.AbortAndRollback()
	}
}

func (r *sharedHostMCPRegistration) commit() bool {
	if r == nil {
		return true
	}
	if r.finished {
		return r.committed
	}
	if r.scope != nil && !r.scope.Commit() {
		r.finished = true
		return false
	}
	r.finished = true
	r.committed = true
	return true
}



// sharedPluginHost is a reference-counted plugin.Host shared across tabs
// that share the same workspace root. Multiple controllers (one per tab)
// use the same Host so MCP subprocesses (CodeGraph, etc.) are spawned once.
type sharedPluginHost struct {
	host *plugin.Host
	refs int
}











// takeTabSharedHostKey clears the tab's shared-host key and returns it so the
// caller can release it later. Use from inside a.Mu critical sections:
// releaseSharedHost may close the host and reap MCP subprocesses, which is far
// too slow to run under the app lock — call a.releaseSharedHost(key) after
// unlocking.
func takeTabSharedHostKey(tab *WorkspaceTab) string {
	if tab == nil || tab.SharedHostKey == "" {
		return ""
	}
	key := tab.SharedHostKey
	tab.SharedHostKey = ""
	return key
}


