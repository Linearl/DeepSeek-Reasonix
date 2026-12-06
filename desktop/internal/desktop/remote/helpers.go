package desktopremote

import "strings"

// RemoteWorkspaceName is posix-safe (remote paths on a Windows host must not
// go through filepath).
func RemoteWorkspaceName(ws string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(ws), "/")
	if trimmed == "" || trimmed == "~" {
		return "~"
	}
	if i := strings.LastIndex(trimmed, "/"); i >= 0 {
		return trimmed[i+1:]
	}
	return trimmed
}
