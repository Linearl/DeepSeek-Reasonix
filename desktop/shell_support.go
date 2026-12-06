package main

import (
	"fmt"
	"strings"

	"reasonix/internal/sandbox"
)

// Shell support discovery and repair guidance. The Git.Git winget manifest may
// elevate even with user scope, so Reasonix never launches that installer and
// Windows exposes only the official manual link.

// shellInstallActionGitForWindows is the single install action id hosts may
// request today; unknown ids are rejected as errors rather than no-ops so a
// frontend typo cannot silently do nothing.
const shellInstallActionGitForWindows = "git-for-windows"

// GitForWindowsManualURL is the official download page handed to Windows users.
const GitForWindowsManualURL = "https://git-scm.com/download/win"

// Structured outcomes retained by the Wails contract. Invalid action ids remain
// errors; supported Windows requests always return manual_required.
const (
	shellInstallStatusManualRequired = "manual_required"
	shellInstallStatusUnsupported    = "unsupported_platform"
)

// ShellInstallResult is the structured outcome of InstallShellSupport.
type ShellInstallResult struct {
	Status    string `json:"status"`
	Path      string `json:"path,omitempty"`
	Reason    string `json:"reason,omitempty"`
	ManualURL string `json:"manualUrl,omitempty"`
}



func installShellSupportForGOOS(goos, id string) (ShellInstallResult, error) {
	if strings.TrimSpace(id) != shellInstallActionGitForWindows {
		return ShellInstallResult{}, fmt.Errorf("unknown shell support action %q", id)
	}
	if goos != "windows" {
		return ShellInstallResult{
			Status: shellInstallStatusUnsupported,
			Reason: "shell helper install is only available on Windows",
		}, nil
	}
	return ShellInstallResult{
		Status:    shellInstallStatusManualRequired,
		Reason:    "automatic installation is disabled because Git for Windows cannot reliably honor user scope",
		ManualURL: GitForWindowsManualURL,
	}, nil
}





// shellInstallActionViewForGOOS exposes the official manual link on Windows.
// Other platforms use their native detect-and-guide policy.
func shellInstallActionViewForGOOS(goos string) *ShellInstallActionView {
	if goos != "windows" {
		return nil
	}
	return &ShellInstallActionView{
		ID:        shellInstallActionGitForWindows,
		Mode:      "manual",
		Available: false,
		ManualURL: GitForWindowsManualURL,
	}
}



func sandboxEffectiveShellView(sh sandbox.Shell) string {
	if sh.Kind == sandbox.ShellZsh {
		return "zsh"
	}
	if sh.Kind == sandbox.ShellSh {
		return "sh"
	}
	if sh.Kind == sandbox.ShellPowerShell {
		if sh.SupportsChaining() {
			return "pwsh"
		}
		return "powershell"
	}
	path := strings.ToLower(strings.ReplaceAll(sh.Path, "\\", "/"))
	if strings.Contains(path, "/git/") && strings.HasSuffix(path, "bash.exe") {
		return "git-bash"
	}
	return "bash"
}

func gitCapabilityView(prefer, configPath string) *ShellCapabilityView {
	// tl1257: 展示面走 stale-while-revalidate 读（见 sandboxViewFor 注释）。
	capability := sandbox.GitCapabilityForView(prefer, configPath)
	return &ShellCapabilityView{
		ID: capability.ID, Available: capability.Available, Path: capability.Path,
		Source: capability.Source, Reason: capability.Reason,
	}
}

// sandboxCapabilityViews projects the discovered shell inventory for the
// settings surface. The slice is never nil so the Wails binding always
// encodes a JSON array, not null.
func sandboxCapabilityViews(prefer, configPath string) []ShellCapabilityView {
	// tl1257: 展示面走 stale-while-revalidate 读（见 sandboxViewFor 注释）。
	caps := sandbox.ShellCapabilitiesForView(prefer, configPath)
	out := make([]ShellCapabilityView, 0, len(caps))
	for _, cap := range caps {
		out = append(out, ShellCapabilityView{
			ID:        cap.ID,
			Variant:   cap.Variant,
			Available: cap.Available,
			Path:      cap.Path,
			Source:    cap.Source,
			Reason:    cap.Reason,
		})
	}
	return out
}
