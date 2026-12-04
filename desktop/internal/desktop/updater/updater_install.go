package updater

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"reasonix/desktop/internal/update"
)

// Install modes reported to the frontend and used to pick the update asset.
const (
	InstallModePortable = "portable"
	InstallModeDeb      = "deb"
	InstallModeManual   = "manual"

	ArtifactKindTarball = "tarball"
	ArtifactKindDeb     = "deb"

	linuxUpdateHelperPath = "/usr/lib/reasonix/reasonix-update-helper"
	linuxPkexecPath       = "/usr/bin/pkexec"
	linuxDebPackageName   = "reasonix-desktop"
)

// InstallProfile is the runtime install classification used by evaluate and install.
type InstallProfile struct {
	Mode          string
	CanSelfUpdate bool
	RequiresElev  bool
	ManualReason  string
	ArtifactKind  string // ArtifactKindTarball | ArtifactKindDeb | ""
}

// DetectInstallProfile classifies how this binary was installed and which update
// path is available. ProfileForManifest then may downgrade deb → manual when the
// manifest has no native package entry.
func DetectInstallProfile() InstallProfile {
	switch runtime.GOOS {
	case "linux":
		return detectLinuxInstallProfile()
	case "windows":
		return InstallProfile{
			Mode:          InstallModePortable,
			CanSelfUpdate: true,
			ArtifactKind:  ArtifactKindTarball,
		}
	case "darwin":
		if CanSelfUpdate() {
			return InstallProfile{
				Mode:          InstallModePortable,
				CanSelfUpdate: true,
				ArtifactKind:  ArtifactKindTarball,
			}
		}
		return InstallProfile{
			Mode:          InstallModeManual,
			CanSelfUpdate: false,
			ManualReason:  ManualUpdateReason(),
		}
	default:
		return InstallProfile{
			Mode:          InstallModeManual,
			CanSelfUpdate: false,
			ManualReason:  fmt.Sprintf("self-update unsupported on %s", runtime.GOOS),
		}
	}
}

// ProfileForManifest adjusts a detected profile against the published assets:
// deb installs need native_packages; portable needs platforms.
func ProfileForManifest(base InstallProfile, m *update.Manifest) InstallProfile {
	if m == nil {
		return base
	}
	switch base.Mode {
	case InstallModeDeb:
		if _, ok := m.NativePackage(); !ok {
			base.Mode = InstallModeManual
			base.CanSelfUpdate = false
			base.RequiresElev = false
			base.ArtifactKind = ""
			base.ManualReason = "this update does not include a Debian package; install manually from the download page"
			return base
		}
		if !linuxDebHelperReady() {
			base.Mode = InstallModeManual
			base.CanSelfUpdate = false
			base.RequiresElev = false
			base.ArtifactKind = ""
			base.ManualReason = "system update helper is unavailable; install with: sudo apt install ./Reasonix-linux-amd64.deb"
			return base
		}
		base.ArtifactKind = ArtifactKindDeb
		base.CanSelfUpdate = true
		base.RequiresElev = true
		return base
	case InstallModePortable:
		if _, ok := m.Asset(); !ok {
			base.Mode = InstallModeManual
			base.CanSelfUpdate = false
			base.ArtifactKind = ""
			base.ManualReason = "no update artifact is published for this platform"
			return base
		}
		base.ArtifactKind = ArtifactKindTarball
		return base
	default:
		return base
	}
}

// SelectUpdateAsset returns the downloadable asset for the active install profile.
func SelectUpdateAsset(m *update.Manifest, profile InstallProfile) (update.Asset, string, bool) {
	switch profile.Mode {
	case InstallModeDeb:
		if a, ok := m.NativePackage(); ok {
			return a, ArtifactKindDeb, true
		}
	case InstallModePortable:
		if a, ok := m.Asset(); ok {
			return a, ArtifactKindTarball, true
		}
	}
	return update.Asset{}, "", false
}

func linuxDebHelperReady() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if _, err := os.Stat(linuxUpdateHelperPath); err != nil {
		return false
	}
	if _, err := os.Stat(linuxPkexecPath); err != nil {
		return false
	}
	return true
}

func ManualDebInstallHint() string {
	return "Install manually with: sudo apt install ./Reasonix-linux-amd64.deb"
}

func ArtifactKindFromMeta(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case ArtifactKindDeb:
		return ArtifactKindDeb
	case ArtifactKindTarball, "":
		// Empty means legacy portable cache written before artifactKind existed.
		return ArtifactKindTarball
	default:
		return kind
	}
}
