package main

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"

	"reasonix/internal/forkupdate"
	"reasonix/internal/installlayout"
)

// fork_update.go is the fork's own update channel face (tl1680, issue #96).
//
// The legacy desktop updater (updater.go / updater_app.go) is the UPSTREAM
// signed-manifest chain: dl.reasonix.io, the crash.reasonix.io release gateway
// (shut down — NXDOMAIN — and the direct cause of the issue #96 noise), and
// the esengine GitHub fallback. None of those is a fork update target — the
// worst case is not noise but silently replacing a fork install with an
// upstream build and losing every fork feature. This file adds the fork
// channel instead of touching that chain:
//
//   - CheckUpdate (updater_app.go) calls checkForkRelease: the fork's GitHub
//     releases (Linearl/DeepSeek-Reasonix, tags desktop-v*), compared with the
//     running fork version by forkupdate's timestamp-aware comparator. A
//     channel failure (NXDOMAIN, 403 rate limit, EOF) degrades SILENTLY: the
//     check result carries checkFailed, never a UI error — a failed check is
//     not a failed update.
//   - ForkApplyUpdate is the one-action seamless upgrade: download the pinned
//     fork artifact, lay the release unit out in the staging directory (the
//     exact payload shape the restart-and-update path publishes), then hand
//     off to publishStagedVersion — the same ActivateVersion + launcher
//     relaunch sequence the task-81/210/tl1615 chain uses. The user clicks
//     once; the app relaunches onto the new version. Progress rides the
//     existing "updater:progress" events; the frontend shows phases only.
//
// Scope note (tl1680 v1): the staging publish path requires the complete
// release unit (desktop + CLI + update helper + launcher). Only the Windows
// portable zip carries all four, so the seamless apply is offered on Windows
// versioned installs; every other platform gets the check plus a manual
// download link, the same disposition as the official macOS manual path.

// forkCheckClient builds the transport for fork channel lookups (tl1690).
// httpClient() already resolves the user's [network] proxy settings through
// netclient (auto = env, then the OS system proxy on Windows), so the channel
// check rides the same proxy as the rest of the app — a desktop app without
// process env vars used to dial api.github.com direct and die on TLS handshake
// timeout ("fork release channel unreachable; check skipped"). The forkupdate
// package's own newChannelClient is the fallback when the updater's config
// load fails (a broken config must not turn the check into a hard error — it
// degrades to the auto default instead). A var so tests can point the whole
// face at a local mock transport.
var forkCheckClient = func() (*http.Client, error) {
	if c, err := httpClient(); err == nil {
		return c, nil
	}
	return forkupdate.NewChannelClient()
}

// forkCheckSeam indirection so tests can pin the channel result without a
// network. Production wires the package's real fetch.
var forkCheckSeam = func(ctx context.Context, c *http.Client) (*forkupdate.Release, error) {
	return forkupdate.FetchLatestRelease(ctx, c)
}

// forkPublishSeam is the publish handoff, intercepted in tests the same way
// restartStartLauncher/versionSwitchQuit are.
var forkPublishSeam = func(a *App, sourceDir, version string) (string, error) {
	return a.publishStagedVersion(sourceDir, version, "")
}

// forkStagingDir is the staging layout seam (tests point it at a scratch dir
// instead of the real install root).
var forkStagingDir = stagingRoot

// forkApplyGate reports whether this platform/install can run the seamless
// publish (tl1680 v1: Windows versioned installs only — the only fork artifact
// that carries the complete release unit, on the only layout the publish path
// swaps). Intercepted in tests.
var forkApplyGate = func() bool {
	return runtime.GOOS == "windows" && installlayout.HasCurrent(currentInstallDir())
}

// checkForkRelease is the shared channel probe behind CheckUpdate and
// ForkApplyUpdate. Never returns a UI-facing error: a failed lookup is an
// expected environment condition (issue #96 taught this the hard way), and the
// callers degrade on it.
func checkForkRelease(ctx context.Context, c *http.Client) (*forkupdate.Release, error) {
	rel, err := forkCheckSeam(ctx, c)
	if err != nil {
		if forkupdate.RateLimited(err) {
			slog.Info("update: fork release channel rate limited; check skipped")
		} else {
			slog.Info("update: fork release channel unreachable; check skipped", "err", err)
		}
		return nil, err
	}
	return rel, nil
}

// ForkReleaseAsset is one downloadable artifact on a release-list row (tl1693):
// the version page links the installers directly, same URLs the channel page shows.
type ForkReleaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Size int64  `json:"size"`
}

// ForkReleaseItem is one row of the version page's release list (tl1693).
// Current marks the running version's own row (the marker the user looks for);
// Notes is the release body truncated to forkReleaseNotesLimit — the full body
// already has its release-notes button, so the list stays light.
type ForkReleaseItem struct {
	Tag       string             `json:"tag"`
	Version   string             `json:"version"`
	Notes     string             `json:"notes"`
	Published string             `json:"published"` // RFC3339; "" when the channel did not report one
	Current   bool               `json:"current"`
	Assets    []ForkReleaseAsset `json:"assets"`
}

// ForkReleaseList is the ForkListReleases result. Failed reports a channel
// lookup that could not complete (rate limit, unreachable) — the same
// silent-degrade face the check carries: the UI hides the list, never errors.
type ForkReleaseList struct {
	Releases []ForkReleaseItem `json:"releases"`
	Failed   bool              `json:"failed"`
}

// forkReleaseNotesLimit caps one row's release body so a long notes payload
// cannot bloat the list response; the full body rides the release-notes face.
const forkReleaseNotesLimit = 4000

// forkListSeam indirection so tests can pin the list result without a network,
// mirroring forkCheckSeam.
var forkListSeam = forkupdate.FetchReleases





// forkReleaseUnitMembers lists the members a fork release artifact must carry
// for the staging publish path: the version-dir whitelist (desktop, CLI,
// update helper) plus the root launcher.
func forkReleaseUnitMembers() []string {
	return []string{
		installlayout.DesktopBinaryName(),
		installlayout.CLIBinaryName(),
		installlayout.UpdateHelperBinaryName(),
		installlayout.LauncherBinaryName(),
	}
}

// stageForkReleaseUnit extracts the release unit from the downloaded fork
// artifact (Windows portable zip: flat payload of executables) into the
// staging directory and writes version.txt — the exact payload shape
// publishStagedVersion validates and publishes. Extra members (guard,
// uninstaller, payload manifests) are ignored: the publish whitelist decides
// what enters a version tree.
//
// The fork channel publishes no signature manifest, so artifact integrity on
// this path is: HTTPS transport + GitHub release immutability + the publish
// path's own member checks. (Follow-up candidate: publish SHA256SUMS assets in
// the fork workflow and verify here.)
func stageForkReleaseUnit(data []byte, stagingDir, version string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("update: fork release artifact is not a readable zip: %w", err)
	}
	members := make(map[string]string, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		members[filepath.Base(f.Name)] = f.Name
	}
	for _, name := range forkReleaseUnitMembers() {
		if _, ok := members[name]; !ok {
			return fmt.Errorf("update: fork release artifact is missing %s; refusing to stage an incomplete release unit", name)
		}
	}
	if err := os.MkdirAll(stagingDir, 0o755); err != nil {
		return fmt.Errorf("update: create staging directory: %w", err)
	}
	for _, name := range forkReleaseUnitMembers() {
		src, err := zr.Open(members[name])
		if err != nil {
			return fmt.Errorf("update: open staged %s: %w", name, err)
		}
		info, err := src.Stat()
		if err != nil || !info.Mode().IsRegular() {
			src.Close()
			return fmt.Errorf("update: staged %s is not a regular file", name)
		}
		dst, err := os.OpenFile(filepath.Join(stagingDir, name), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
		if err != nil {
			src.Close()
			return fmt.Errorf("update: write staged %s: %w", name, err)
		}
		if _, err := io.Copy(dst, src); err != nil {
			src.Close()
			dst.Close()
			return fmt.Errorf("update: copy staged %s: %w", name, err)
		}
		if err := src.Close(); err != nil {
			dst.Close()
			return fmt.Errorf("update: close staged %s: %w", name, err)
		}
		if err := dst.Close(); err != nil {
			return fmt.Errorf("update: close staged %s: %w", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(stagingDir, "version.txt"), []byte(version), 0o644); err != nil {
		return fmt.Errorf("update: write staging version: %w", err)
	}
	slog.Info("update: fork release unit staged", "version", version, "stagingDir", stagingDir)
	return nil
}
