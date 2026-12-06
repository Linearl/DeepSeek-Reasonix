package main

// latest_session_workspace_shells.go — task 546 绑定壳（tl2011 波3a C2：实现迁包）。
import (
	"reasonix/desktop/internal/desktop/session"
	"reasonix/internal/agent"
)

// LastSessionWorkspaceInfo is the payload behind the new-session option
// "reuse the latest session's directory" (task 546). An empty Path means no
// recent session declares a project directory and the frontend must not offer
// the option at all. Usable=false means the declared directory no longer
// exists on this machine — never silently fall back.
type LastSessionWorkspaceInfo = session.LastSessionWorkspaceInfo

// LatestSessionWorkspace resolves the payload across every session store the
// desktop knows about. Remote-device sessions are not part of these local
// stores, so a workspace root is never carried across machines.
func (a *App) LatestSessionWorkspace() LastSessionWorkspaceInfo {
	latest, ok := agent.LatestSessionWorkspaceRoot(a.knownSessionDirs())
	return session.LatestSessionWorkspaceFrom(latest, ok, a.recoveredSessionLabelSuffix())
}
