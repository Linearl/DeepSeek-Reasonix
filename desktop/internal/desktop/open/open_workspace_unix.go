//go:build !darwin && !windows

package open

import "os/exec"

func OpenWorkspacePath(path string) error {
	return exec.Command("xdg-open", path).Start()
}

func openWorkspacePathWithType(path string, _ bool) error {
	return OpenWorkspacePath(path)
}
