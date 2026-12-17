package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"reasonix/desktop/internal/desktop/appstats"
	"reasonix/desktop/internal/desktop/relaunch"
	"reasonix/desktop/internal/desktop/updater"
	"regexp"
	"runtime"
	"strings"

	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"reasonix/desktop/internal/update"
	"reasonix/internal/forkupdate"
	"reasonix/internal/installlayout"
	"reasonix/internal/plannedexit"
	"reasonix/internal/repair"
)

// updater_app.go is the auto-updater's bound command surface — the App methods the
// frontend calls — mirroring settings_app.go's "one file per concern" split. The
// transport-free logic lives in updater.go; this file is the Wails glue: it streams
// download progress as "updater:progress" events and routes macOS to the manual
// download path unless the macOS build was Developer ID signed and notarized.

var errUpdateManualRequired = errors.New("update: manual update required")
var errUpdateInProgress = errors.New("update: another download or install is already in progress")

var updaterRequestIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

var (
	pendingUpdateExistsForInstall            = repair.PendingUpdateExists
	archiveSupersededPendingUpdateForInstall = archiveSupersededPendingUpdateAfterReady
	reconcilePendingUpdateForInstall         = repair.ReconcilePendingUpdate
	readPendingUpdateForHealth               = repair.ReadPendingUpdate
	markPendingUpdateHealthyAfterReady       = repair.MarkUpdateHealthyExact
)

func validateUpdaterRequest(requestID, selectedChannel, expectedVersion string) (string, string, string, error) {
	requestID = strings.TrimSpace(requestID)
	if !updaterRequestIDRE.MatchString(requestID) {
		return "", "", "", fmt.Errorf("update: invalid request id")
	}
	selectedChannel = targetUpdateChannel(selectedChannel)
	expectedVersion = strings.TrimSpace(expectedVersion)
	if !stableDesktopVersionRE.MatchString(expectedVersion) {
		return "", "", "", fmt.Errorf("update: invalid %s version %q", selectedChannel, expectedVersion)
	}
	return requestID, selectedChannel, expectedVersion, nil
}

func (a *App) beginUpdaterOperation(requestID string) (func(), error) {
	a.UpdaterOperationMu.Lock()
	defer a.UpdaterOperationMu.Unlock()
	if a.UpdaterOperationID != "" {
		return nil, errUpdateInProgress
	}
	a.UpdaterOperationID = requestID
	return func() {
		a.UpdaterOperationMu.Lock()
		if a.UpdaterOperationID == requestID {
			a.UpdaterOperationID = ""
		}
		a.UpdaterOperationMu.Unlock()
	}, nil
}

func ensureExpectedUpdateVersion(selectedChannel, expectedVersion, actualVersion string) error {
	if actualVersion == expectedVersion {
		return nil
	}
	return fmt.Errorf(
		"update: %s pointer changed from %s to %s; check again before downloading",
		selectedChannel,
		expectedVersion,
		actualVersion,
	)
}

// Version returns the build version injected via -ldflags (see main.go). The
// frontend displays it; CheckUpdate compares against it.
func (a *App) Version() string { return version }

// CheckUpdate queries the fork's own release channel (tl1680, issue #96) and
// reports whether a newer fork build is available for this platform.
//
// The pre-tl1680 face fetched the UPSTREAM manifest chain (R2, then the
// crash.reasonix.io release gateway, then the esengine GitHub fallback). The
// gateway is shut down (NXDOMAIN) and the fallbacks serve upstream versions —
// a fork client must never install one, so the whole chain is off the check
// path now. A channel lookup that cannot complete (dead channel, GitHub 403
// rate limit, transport EOF) degrades SILENTLY: checkFailed=true, no Err, no
// UI error — a failed check is not a failed update, and a user already on the
// latest fork build must see the normal "you're up to date" feedback, never
// `update: invalid stable version ”` noise.
//
// Safe to call on startup: nothing here returns a transport error to the
// caller; the boolean return exists for the Wails binding shape.
func (a *App) CheckUpdate(selectedChannel string) (*UpdateInfo, error) {
	selectedChannel = targetUpdateChannel(selectedChannel)
	profile := updater.DetectInstallProfile()
	info := &UpdateInfo{
		Current:           version,
		Channel:           selectedChannel,
		CanSelfUpdate:     profile.CanSelfUpdate && updater.CanSelfUpdate(),
		ManualOnly:        !(profile.CanSelfUpdate && updater.CanSelfUpdate()),
		ManualReason:      firstNonEmptyStr(profile.ManualReason, updater.ManualUpdateReason()),
		InstallMode:       profile.Mode,
		RequiresElevation: profile.RequiresElev,
		DownloadURL:       forkupdate.ReleasesPage,
	}
	// Dev builds never prompt (pre-existing semantics) and never error — the
	// version they run has no channel identity to compare against.
	if version == "" || version == "dev" {
		return info, nil
	}
	running, ok := forkupdate.ParseForkVersion(version)
	if !ok {
		// A build identity outside the fork channel (e.g. a dev-injected
		// non-fork label) has no meaningful comparison; stay quiet.
		info.CheckFailed = true
		return info, nil
	}
	ctx, cancel := context.WithTimeout(a.reqCtx(), httpTimeout)
	defer cancel()
	c, err := forkCheckClient()
	if err != nil {
		// tl1680: 检查失败≠更新失败 — degrade silently (no Err), log only.
		info.CheckFailed = true
		return info, nil
	}
	rel, err := checkForkRelease(ctx, c)
	if err != nil {
		// tl1680: 检查失败≠更新失败 — degrade silently (no Err), log only.
		info.CheckFailed = true
		return info, nil
	}
	info.Latest = rel.Version
	info.Notes = rel.Notes
	info.Available = rel.CompareVersion(running) > 0
	if asset, okAsset := rel.SelectPlatformAsset(runtime.GOOS, runtime.GOARCH); okAsset {
		// Surface the platform artifact's size so the apply path can show a
		// real download denominator before any manifest-equivalent fetch.
		info.AssetSize = asset.Size
	}
	return info, nil
}

// OpenDownloadPage opens the fork releases page in the browser — the macOS
// manual-update path and the manual fallback everywhere else. tl1680: the page
// is the fork's own GitHub releases page (the old manifest-refined first-party
// download page belonged to the upstream channel this fork never targets).
func (a *App) OpenDownloadPage() {
	a.openDownloadPage(targetUpdateChannel(""))
}

func (a *App) openDownloadPage(selectedChannel string) {
	selectedChannel = targetUpdateChannel(selectedChannel)
	_ = selectedChannel
	if a.ctx != nil {
		wruntime.BrowserOpenURL(a.ctx, forkupdate.ReleasesPage)
	}
}

// downloadUpdateRequest downloads, verifies, and caches the exact version bound
// to a request. Used only by ApplyUpdateRequest; not exposed as a Wails binding.
func (a *App) downloadUpdateRequest(selectedChannel, expectedVersion, requestID string) (*UpdateDownloadResult, error) {
	requestID, selectedChannel, expectedVersion, err := validateUpdaterRequest(requestID, selectedChannel, expectedVersion)
	if err != nil {
		return nil, err
	}
	profile := updater.DetectInstallProfile()
	if !profile.CanSelfUpdate || !updater.CanSelfUpdate() {
		return nil, a.requireManualUpdate(requestID, selectedChannel, expectedVersion, profile)
	}
	c, err := httpClient()
	if err != nil {
		return nil, a.failUpdate(requestID, selectedChannel, expectedVersion, err)
	}
	ctx, cancel := context.WithTimeout(a.reqCtx(), httpTimeout)
	defer cancel()
	v4, _ := httpClientIPv4()
	m, err := fetchManifest(ctx, c, v4, selectedChannel)
	if err != nil {
		return nil, a.failUpdate(requestID, selectedChannel, expectedVersion, err)
	}
	if err := ensureExpectedUpdateVersion(selectedChannel, expectedVersion, m.Version); err != nil {
		return nil, a.failUpdate(requestID, selectedChannel, expectedVersion, err)
	}
	profile = updater.ProfileForManifest(profile, m)
	if !profile.CanSelfUpdate {
		return nil, a.requireManualUpdate(requestID, selectedChannel, expectedVersion, profile)
	}
	asset, kind, ok := updater.SelectUpdateAsset(m, profile)
	if !ok {
		return nil, a.failUpdate(requestID, selectedChannel, expectedVersion, fmt.Errorf("no update artifact for %s", update.CurrentPlatform()))
	}

	data, sig, err := a.downloadVerify(requestID, selectedChannel, expectedVersion, asset)
	if err != nil {
		return nil, a.failUpdate(requestID, selectedChannel, expectedVersion, err)
	}
	meta, err := saveCachedUpdateForChannel(selectedChannel, m.Version, asset, data, kind, sig)
	if err != nil {
		return nil, a.failUpdate(requestID, selectedChannel, expectedVersion, err)
	}
	a.emitProgress(requestID, selectedChannel, meta.Version, "downloaded", meta.Size, meta.Size, "")
	return &UpdateDownloadResult{
		RequestID: requestID,
		Version:   meta.Version,
		Channel:   meta.Channel,
		Path:      meta.Path,
		Size:      meta.Size,
		SHA256:    meta.SHA256,
	}, nil
}

// installUpdateRequest applies the exact cached, verified update bound to a
// request and then exits/relaunches. Used only by ApplyUpdateRequest.
func (a *App) installUpdateRequest(selectedChannel, expectedVersion, requestID string) error {
	requestID, selectedChannel, expectedVersion, err := validateUpdaterRequest(requestID, selectedChannel, expectedVersion)
	if err != nil {
		return err
	}
	profile := updater.DetectInstallProfile()
	if !profile.CanSelfUpdate || !updater.CanSelfUpdate() {
		return a.requireManualUpdate(requestID, selectedChannel, expectedVersion, profile)
	}
	meta, data, err := readVerifiedCachedUpdateForChannel(selectedChannel)
	if err != nil {
		return a.failUpdate(requestID, selectedChannel, expectedVersion, err)
	}
	if meta.Version != expectedVersion {
		return a.failUpdate(requestID, selectedChannel, expectedVersion, fmt.Errorf(
			"update: cached version %s does not match checked version %s",
			meta.Version,
			expectedVersion,
		))
	}
	// Re-detect install type at install time so a path change between download
	// and install cannot apply the wrong artifact kind.
	if c, err := httpClient(); err == nil {
		ctx, cancel := context.WithTimeout(a.reqCtx(), httpTimeout)
		defer cancel()
		v4, _ := httpClientIPv4()
		if m, err := fetchManifest(ctx, c, v4, selectedChannel); err == nil {
			profile = updater.ProfileForManifest(updater.DetectInstallProfile(), m)
		} else {
			profile = updater.DetectInstallProfile()
		}
	} else {
		profile = updater.DetectInstallProfile()
	}
	if !profile.CanSelfUpdate {
		return a.requireManualUpdate(requestID, selectedChannel, expectedVersion, profile)
	}
	if err := updater.EnsureDebCacheMatchesProfile(meta, profile); err != nil {
		return a.failUpdate(requestID, selectedChannel, expectedVersion, err)
	}
	// Portable cache vs deb profile (and the reverse) are also rejected when
	// artifact kinds disagree with the active mode.
	wantKind := profile.ArtifactKind
	if wantKind == "" {
		wantKind = updater.ArtifactKindTarball
	}
	if updater.ArtifactKindFromMeta(meta.ArtifactKind) != updater.ArtifactKindFromMeta(wantKind) {
		return a.failUpdate(requestID, selectedChannel, expectedVersion, updater.ErrUpdateCacheMismatch)
	}
	if err := a.reconcilePendingUpdateForRequest(requestID, meta); err != nil {
		return err
	}

	switch profile.Mode {
	case updater.InstallModeDeb:
		return a.installDebUpdate(requestID, meta)
	default:
		return a.installPortableUpdate(requestID, meta, data)
	}
}

// reconcilePendingUpdateForRequest runs before download and again before
// install-mode dispatch. The early pass avoids paying download and verification
// costs for a blocked update; the second pass prevents a profile change or a
// concurrent process from bypassing an unfinished release-unit transaction.
func (a *App) reconcilePendingUpdateForRequest(requestID string, meta *updater.CachedUpdate) error {
	if pendingUpdateExistsForInstall() {
		a.emitProgress(requestID, meta.Channel, meta.Version, "recovering", meta.Size, meta.Size, "")
		// A user-initiated update proves the desktop reached a usable UI. Retire
		// an eligible superseded app-bundle or flat-layout transaction here as
		// well as in the delayed post-DOM health task, so an immediate click never
		// has to fail once and ask the user to retry.
		if archived, archiveErr := archiveSupersededPendingUpdateForInstall(); archiveErr != nil {
			slog.Debug("desktop: superseded update was not eligible for automatic archival", "err", archiveErr)
		} else if archived {
			slog.Info("desktop: archived superseded update before install")
		}
		// Visible UI at the pending target is health evidence — heal before
		// reconcile so a missed post-DOM task does not block the next update.
		// Exact and probationary commits are independent best-effort paths.
		refreshPendingUpdateHealthIdentity(a)
		if err := a.commitPendingUpdateHealth(); err != nil {
			slog.Debug("desktop: commit healthy update before install", "err", err)
		}
		if committed, err := repair.CommitProbationaryPendingUpdate(version); err != nil {
			slog.Debug("desktop: probationary update commit before install", "err", err)
		} else if committed {
			slog.Info("desktop: committed probationary update before install")
		}
	}
	if _, err := reconcilePendingUpdateForInstall(version); err != nil {
		if errors.Is(err, repair.ErrPendingUpdateAwaitingHealth) {
			// Retry heal after identity refresh, then always re-reconcile.
			refreshPendingUpdateHealthIdentity(a)
			if commitErr := a.commitPendingUpdateHealth(); commitErr != nil {
				slog.Debug("desktop: commit healthy update on awaiting-health retry", "err", commitErr)
			}
			if committed, commitErr := repair.CommitProbationaryPendingUpdate(version); commitErr != nil {
				slog.Debug("desktop: probationary update commit on awaiting-health retry", "err", commitErr)
			} else if committed {
				slog.Info("desktop: committed probationary update on awaiting-health retry")
			}
			if _, retryErr := reconcilePendingUpdateForInstall(version); retryErr == nil {
				return nil
			} else {
				err = retryErr
			}
		}
		if errors.Is(err, repair.ErrPendingUpdateAwaitingHealth) {
			err = fmt.Errorf("update recovery: the previous update is still completing its startup health check; wait briefly and try again, or discard the previous update")
		} else {
			err = fmt.Errorf("update recovery: could not safely finish the previous update: %w", err)
		}
		return a.failUpdate(requestID, meta.Channel, meta.Version, err)
	}
	return nil
}

// AbandonPendingUpdate is a user-facing recovery action for stuck in-app
// updates. It commits a still-running probationary target when possible,
// otherwise cancels or rolls back the unfinished transaction, and as a last
// resort force-retires a probationary marker that already owns the install.
func (a *App) AbandonPendingUpdate() error {
	if !pendingUpdateExistsForInstall() {
		return nil
	}
	refreshPendingUpdateHealthIdentity(a)
	if err := a.commitPendingUpdateHealth(); err != nil {
		slog.Debug("desktop: commit healthy update during abandon", "err", err)
	}
	if archived, err := archiveSupersededPendingUpdateForInstall(); err != nil {
		slog.Debug("desktop: archive superseded update during abandon", "err", err)
	} else if archived {
		return nil
	}
	if _, err := repair.AbandonPendingUpdate(version); err != nil {
		return fmt.Errorf("could not discard the previous update: %w", err)
	}
	return nil
}

func (a *App) installDebUpdate(requestID string, meta *updater.CachedUpdate) error {
	// authorizing = Polkit password dialog. The helper streams
	// REASONIX_UPDATE_PHASE=installing on stderr after validation and before
	// apt-get, so the UI can leave authorizing while the package manager runs.
	a.emitProgress(requestID, meta.Channel, meta.Version, "authorizing", meta.Size, meta.Size, "")
	err := updater.ApplyDebLinux(meta.Path, meta.SignaturePath, func(phase string) {
		if phase == "installing" {
			a.emitProgress(requestID, meta.Channel, meta.Version, "installing", meta.Size, meta.Size, "")
		}
	})
	if updater.IsAuthCancelled(err) {
		// User dismissed the Polkit dialog: keep the verified cache and return to
		// the downloaded state so they can retry. Do not count as an update error.
		a.recordUpdateEvent("authorization_cancelled")
		a.emitProgress(requestID, meta.Channel, meta.Version, "downloaded", meta.Size, meta.Size, "")
		return nil
	}
	if err != nil {
		if errors.Is(err, updater.ErrUpdateAuthFailed) {
			// Surface a manual-install hint without writing /usr/bin ourselves.
			return a.failUpdate(requestID, meta.Channel, meta.Version, fmt.Errorf("%w. %s", err, updater.ManualDebInstallHint()))
		}
		return a.failUpdate(requestID, meta.Channel, meta.Version, err)
	}
	// Ensure installing was shown even if a phase line was missed (older helper).
	a.emitProgress(requestID, meta.Channel, meta.Version, "installing", meta.Size, meta.Size, "")
	a.emitProgress(requestID, meta.Channel, meta.Version, "done", meta.Size, meta.Size, "")
	// 任务461-P2: the official update channel's relaunch is an update restart —
	// record it before shutdown so the next launch's auto-resume gate opens.
	writeUpdateRestartMarker("updater", meta.Version)
	// 任务763: same commit point — arm the shutdown retire-superseded
	// exemption (running ≠ active is the design past the swap).
	// tl2295: armed immediately after the marker — the two are one
	// commit-point pair, and the structure guard pins them within 8 lines.
	a.updateRestartExit.Store(true)
	// tl2259: same commit point — register the planned exit for the single
	// crash-judge registry (deb channel). 破坏即红：删掉本行，
	// TestUpdaterRegistersPlannedExit 必红。
	if err := plannedexit.Register(plannedexit.ReasonUpdater, meta.Version); err != nil {
		slog.Warn("update: register planned updater exit", "err", err)
	}
	a.shutdown(a.ctx)
	_ = relaunch.RelaunchThroughLauncher()
	os.Exit(0)
	return nil
}

func (a *App) installPortableUpdate(requestID string, meta *updater.CachedUpdate, data []byte) error {
	a.emitProgress(requestID, meta.Channel, meta.Version, "installing", meta.Size, meta.Size, "")
	var preparedUpdate *repair.UpdateTransaction
	versionedPortable := (runtime.GOOS == "windows" || runtime.GOOS == "linux") && installlayout.HasCurrent(currentInstallDir())
	if (runtime.GOOS == "windows" || runtime.GOOS == "linux") && !versionedPortable {
		// Back up the complete legacy release unit (main binary plus launcher
		// and migration siblings) so rollback never leaves a mixed-version
		// install. Deb installs deliberately skip this because package-manager
		// state owns /usr/bin.
		var err error
		preparedUpdate, err = repair.PrepareFileUpdate(version, meta.Version, currentExecutablePath(), updateSiblingArtifacts()...)
		if err != nil {
			return a.failUpdate(requestID, meta.Channel, meta.Version, err)
		}
	}
	var err error
	switch runtime.GOOS {
	case "windows":
		err = applyWindowsFile(meta.Path, meta.SHA256, meta.Version, preparedUpdate)
	case "darwin":
		err = updater.ApplyMac(meta.Path, meta.Version)
	case "linux":
		if versionedPortable {
			err = applyLinuxVersioned(data, meta.Version)
		} else {
			err = applyLinux(data, preparedUpdate)
		}
	default:
		err = fmt.Errorf("self-update unsupported on %s", runtime.GOOS)
	}
	if err != nil {
		if runtime.GOOS == "linux" {
			// applyLinux replaces the legacy migration member before the main
			// binary swap, so a failure can already have produced a mixed
			// install. Restore the recorded release unit immediately; if that
			// fails, retain the transaction for explicit repair/reconciliation.
			if preparedUpdate != nil {
				if _, rollbackErr := repair.RollbackPendingUpdateExact(preparedUpdate); rollbackErr != nil {
					err = errors.Join(err, fmt.Errorf("restore prepared release unit: %w", rollbackErr))
				} else if clearErr := repair.ClearUpdateApplyFailureExact(preparedUpdate); clearErr != nil {
					err = errors.Join(err, fmt.Errorf("clear update recovery marker: %w", clearErr))
				}
			}
		} else if runtime.GOOS == "windows" {
			// The helper may fail to start after another same-version attempt
			// has prepared a newer transaction. Cancel only this attempt.
			if preparedUpdate != nil {
				if cancelErr := repair.CancelPendingUpdateExact(preparedUpdate); cancelErr != nil {
					err = errors.Join(err, fmt.Errorf("cancel prepared update: %w", cancelErr))
				}
			}
		} else if runtime.GOOS != "darwin" {
			if preparedUpdate != nil {
				if cancelErr := repair.CancelPendingUpdateExact(preparedUpdate); cancelErr != nil {
					err = errors.Join(err, fmt.Errorf("cancel prepared update: %w", cancelErr))
				}
			}
		}
		return a.failUpdate(requestID, meta.Channel, meta.Version, err)
	}

	a.emitProgress(requestID, meta.Channel, meta.Version, "done", meta.Size, meta.Size, "")

	// 任务461-P2: this install succeeded and the handoff relaunches the new
	// version (helper-driven on Windows/macOS, direct on Linux) — an update
	// restart. Record it before shutdown so the next launch's resume gate opens.
	writeUpdateRestartMarker("updater", meta.Version)
	// 任务763: same commit point — arm the shutdown retire-superseded
	// exemption (running ≠ active is the design past the swap).
	// tl2295: armed immediately after the marker — the two are one
	// commit-point pair, and the structure guard pins them within 8 lines.
	a.updateRestartExit.Store(true)
	// tl2259: same commit point — register the planned exit for the single
	// crash-judge registry (portable channel). 破坏即红：删掉本行，
	// TestUpdaterRegistersPlannedExit 必红。
	if err := plannedexit.Register(plannedexit.ReasonUpdater, meta.Version); err != nil {
		slog.Warn("update: register planned updater exit", "err", err)
	}

	// Persist the conversation and stop subprocesses before handing off (same as
	// shutdown). On Linux the binary is now replaced, so relaunch it; on Windows and
	// macOS the installer/helper we launched takes over once we exit.
	a.shutdown(a.ctx)
	if runtime.GOOS == "linux" {
		_ = relaunch.RelaunchThroughLauncher()
	}
	os.Exit(0)
	return nil
}

// ApplyUpdateRequest downloads, verifies, installs, and relaunches the exact
// version bound to a frontend request. This is the v1.20+ single-action update
// path ("更新并重启"); there is no durable cross-restart pending state when the
// operation fails — the user simply retries.
func (a *App) ApplyUpdateRequest(selectedChannel, expectedVersion, requestID string) error {
	requestID, selectedChannel, expectedVersion, err := validateUpdaterRequest(requestID, selectedChannel, expectedVersion)
	if err != nil {
		return err
	}
	finish, err := a.beginUpdaterOperation(requestID)
	if err != nil {
		return err
	}
	// One owner covers the complete download -> verify -> install -> relaunch
	// sequence, so another request cannot slip into the former phase gap.
	defer finish()

	if err := a.reconcilePendingUpdateForRequest(requestID, &updater.CachedUpdate{
		Channel: selectedChannel,
		Version: expectedVersion,
	}); err != nil {
		return err
	}
	if _, err := a.downloadUpdateRequest(selectedChannel, expectedVersion, requestID); err != nil {
		return err
	}
	a.emitProgress(requestID, selectedChannel, expectedVersion, "installing", 0, 0, "")
	if err := a.installUpdateRequest(selectedChannel, expectedVersion, requestID); err != nil {
		return err
	}
	a.emitProgress(requestID, selectedChannel, expectedVersion, "relaunching", 0, 0, "")
	return nil
}

// downloadVerify downloads the asset (streaming progress), verifies its minisign
// signature against the embedded public key, then its sha256. It returns the
// verified bytes and the raw signature (needed for deb helper re-verification).
func (a *App) downloadVerify(requestID, selectedChannel, expectedVersion string, asset update.Asset) (data, sig []byte, err error) {
	c, err := httpClient()
	if err != nil {
		return nil, nil, err
	}
	v4, _ := httpClientIPv4() // best-effort IPv4 fallback; nil just means retries reuse c
	data, err = downloadForChannel(a.reqCtx(), c, v4, selectedChannel, asset.URL, asset.Size, func(rcv, total int64) {
		a.emitProgress(requestID, selectedChannel, expectedVersion, "downloading", rcv, total, "")
	})
	if err != nil {
		return nil, nil, err
	}
	a.emitProgress(requestID, selectedChannel, expectedVersion, "verifying", asset.Size, asset.Size, "")
	sig, err = fetchBytesFallbackForChannelSized(
		a.reqCtx(),
		c,
		v4,
		selectedChannel,
		asset.Sig,
		maxDesktopSignatureSize,
	)
	if err != nil {
		return nil, nil, err
	}
	if err := update.Verify(data, sig); err != nil {
		return nil, nil, err
	}
	if err := checkSHA256(data, asset.SHA256); err != nil {
		return nil, nil, err
	}
	return data, sig, nil
}

// reqCtx is the context for updater HTTP calls — the Wails context once startup has
// run, else Background (CheckUpdate may, in theory, be reached before startup).
func (a *App) reqCtx() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func (a *App) emitProgress(requestID, selectedChannel, expectedVersion, phase string, received, total int64, errMsg string) {
	if a.ctx == nil {
		return
	}
	wruntime.EventsEmit(a.ctx, "updater:progress", updateProgress{
		RequestID: requestID,
		Version:   expectedVersion,
		Channel:   normalizeUpdateChannel(selectedChannel),
		Phase:     phase, Received: received, Total: total, Err: errMsg,
	})
}

// failUpdate emits an error progress event and returns the error to the caller.
func (a *App) failUpdate(requestID, selectedChannel, expectedVersion string, err error) error {
	a.recordUpdateError(err)
	a.emitProgress(requestID, selectedChannel, expectedVersion, "error", 0, 0, err.Error())
	return err
}

// requireManualUpdate moves the frontend out of its busy state before opening
// the download page. Install mode and manifest availability are re-checked at
// each updater boundary, so either can legitimately change after the frontend
// started downloading or authorizing.
func (a *App) requireManualUpdate(requestID, selectedChannel, expectedVersion string, profile updater.InstallProfile) error {
	err := a.failUpdate(requestID, selectedChannel, expectedVersion, manualUpdateRequiredError(profile))
	a.openDownloadPage(selectedChannel)
	return err
}

func manualUpdateRequiredError(profile updater.InstallProfile) error {
	reason := firstNonEmptyStr(profile.ManualReason, updater.ManualUpdateReason(), "automatic update is unavailable for this install")
	return fmt.Errorf("%w: %s", errUpdateManualRequired, reason)
}

func (a *App) recordUpdateError(err error) {
	if err == nil || version == "dev" {
		return
	}
	if updater.IsAuthCancelled(err) {
		// Cancellation is an expected user action, not a failure rate signal.
		return
	}
	if m := a.metrics.Load(); m != nil {
		m.Inc("updater_error", appstats.ErrorClass(err.Error()))
	}
}

// recordUpdateEvent records a non-failure updater signal (e.g. auth cancelled).
func (a *App) recordUpdateEvent(bucket string) {
	if version == "dev" {
		return
	}
	if m := a.metrics.Load(); m != nil {
		m.Inc("updater_event", bucket)
	}
}

func firstNonEmptyStr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
