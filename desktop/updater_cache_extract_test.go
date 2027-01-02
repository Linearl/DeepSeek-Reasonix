package main

// updater_cache_extract_test.go — updater 测试·缓存与 Linux 解包安装卷（tl2665 纯移动拆分，源 updater_test.go）。
// 更新缓存读写/防篡改/渠道别名降级防护、SHA 校验与 release unit 解包、Linux 版本化落地与替换锁。
// 测试体逐字节搬运零变更。

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/updater"
	"strings"
	"testing"
	"time"

	"reasonix/desktop/internal/update"
	"reasonix/internal/installlayout"
	"reasonix/internal/repair"
)

func withUpdateCacheDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	restore := updater.UpdateCacheBaseDir
	updater.UpdateCacheBaseDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { updater.UpdateCacheBaseDir = restore })
	return dir
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestSaveCachedUpdateMarksEvaluateDownloaded(t *testing.T) {
	withUpdateCacheDir(t)
	oldChannel := channel
	channel = "stable"
	t.Cleanup(func() { channel = oldChannel })

	data := []byte("verified artifact")
	asset := update.Asset{
		URL:    "https://dl.reasonix.io/desktop-v9.9.9/Reasonix-linux-amd64.tar.gz",
		Size:   int64(len(data)),
		SHA256: sha256Hex(data),
	}
	manifest := &update.Manifest{
		Version:   "v9.9.9",
		Platforms: map[string]update.Asset{update.CurrentPlatform(): asset},
	}
	portable := updater.InstallProfile{Mode: updater.InstallModePortable, CanSelfUpdate: true, ArtifactKind: updater.ArtifactKindTarball}
	if got := evaluateWithProfile("v1.0.0", manifest, portable); got.Downloaded {
		t.Fatal("fresh cache should not report a downloaded update")
	}
	meta, err := saveCachedUpdate("v9.9.9", asset, data, updater.ArtifactKindTarball, nil)
	if err != nil {
		t.Fatalf("saveCachedUpdate: %v", err)
	}
	if meta.Version != "v9.9.9" || meta.Channel != "stable" || meta.Platform != update.CurrentPlatform() {
		t.Fatalf("cached metadata mismatch: %+v", meta)
	}
	if got := evaluateWithProfile("v1.0.0", manifest, portable); !got.Downloaded {
		t.Fatalf("evaluate did not detect cached update: %+v", got)
	}
}

func TestCachedUpdateRejectsTamperedArtifact(t *testing.T) {
	withUpdateCacheDir(t)
	oldChannel := channel
	channel = "stable"
	t.Cleanup(func() { channel = oldChannel })

	data := []byte("verified artifact")
	asset := update.Asset{
		URL:    "https://dl.reasonix.io/desktop-v9.9.9/Reasonix-linux-amd64.tar.gz",
		Size:   int64(len(data)),
		SHA256: sha256Hex(data),
	}
	meta, err := saveCachedUpdate("v9.9.9", asset, data, updater.ArtifactKindTarball, nil)
	if err != nil {
		t.Fatalf("saveCachedUpdate: %v", err)
	}
	if err := os.WriteFile(meta.Path, []byte("tampered"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cachedUpdateMatches("v9.9.9", asset, updater.ArtifactKindTarball) {
		t.Fatal("tampered cached artifact should not match")
	}
	if _, _, err := readVerifiedCachedUpdate(); err == nil {
		t.Fatal("readVerifiedCachedUpdate should reject a tampered artifact")
	}
}

func TestCachedUpdateAcceptsLegacyChannelAlias(t *testing.T) {
	withUpdateCacheDir(t)

	data := []byte("verified artifact")
	asset := update.Asset{
		URL:    "https://dl.reasonix.io/desktop-v9.9.9/Reasonix-linux-amd64.tar.gz",
		Size:   int64(len(data)),
		SHA256: sha256Hex(data),
	}
	if _, err := saveCachedUpdateForChannel("stable", "v9.9.9", asset, data, updater.ArtifactKindTarball, nil); err != nil {
		t.Fatalf("saveCachedUpdateForChannel: %v", err)
	}
	if _, _, err := readVerifiedCachedUpdateForChannel("preview"); err != nil {
		t.Fatalf("legacy Preview alias did not read official cache: %v", err)
	}
}

func TestLegacyChannelAliasDoesNotPermitDowngrade(t *testing.T) {
	oldChannel := channel
	channel = "preview"
	t.Cleanup(func() { channel = oldChannel })

	m := &update.Manifest{
		Version: "v1.6.0",
		Platforms: map[string]update.Asset{
			update.CurrentPlatform(): {Size: 100},
		},
	}
	got := evaluateWithProfileForChannel(
		"v1.7.0-preview.12",
		"stable",
		m,
		updater.InstallProfile{Mode: updater.InstallModePortable, CanSelfUpdate: true},
	)
	if got.Available {
		t.Fatalf("legacy Preview alias permitted an official downgrade: %+v", got)
	}
	if got.Channel != "stable" {
		t.Fatalf("channel = %q, want stable", got.Channel)
	}
}

func TestDebCacheRequiresSignatureAndRejectsTarballReuse(t *testing.T) {
	withUpdateCacheDir(t)
	oldChannel := channel
	channel = "stable"
	t.Cleanup(func() { channel = oldChannel })

	data := []byte("deb-bytes")
	asset := update.Asset{
		URL:    "https://dl.reasonix.io/desktop-v9.9.9/Reasonix-linux-amd64.deb",
		Size:   int64(len(data)),
		SHA256: sha256Hex(data),
	}
	if _, err := saveCachedUpdate("v9.9.9", asset, data, updater.ArtifactKindDeb, nil); err == nil {
		t.Fatal("deb cache without signature must fail")
	}
	sig := []byte("minisig-bytes")
	meta, err := saveCachedUpdate("v9.9.9", asset, data, updater.ArtifactKindDeb, sig)
	if err != nil {
		t.Fatalf("saveCachedUpdate deb: %v", err)
	}
	if meta.SignaturePath == "" {
		t.Fatal("deb cache must record signature path")
	}
	if !cachedUpdateMatches("v9.9.9", asset, updater.ArtifactKindDeb) {
		t.Fatal("deb cache with matching signature should match")
	}
	// A tarball install must not reuse a deb cache.
	if cachedUpdateMatches("v9.9.9", asset, updater.ArtifactKindTarball) {
		t.Fatal("deb cache must not match tarball requests")
	}
	// Signature removal invalidates the download marker.
	if err := os.Remove(meta.SignaturePath); err != nil {
		t.Fatal(err)
	}
	if cachedUpdateMatches("v9.9.9", asset, updater.ArtifactKindDeb) {
		t.Fatal("deb cache without signature file must not match")
	}

	// Portable legacy cache (no artifactKind) remains valid for tarball.
	tarball := []byte("tarball-bytes")
	tAsset := update.Asset{
		URL:    "https://dl.reasonix.io/desktop-v9.9.9/Reasonix-linux-amd64.tar.gz",
		Size:   int64(len(tarball)),
		SHA256: sha256Hex(tarball),
	}
	meta, err = saveCachedUpdate("v9.9.9", tAsset, tarball, updater.ArtifactKindTarball, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate pre-artifactKind metadata.
	meta.ArtifactKind = ""
	raw, _ := json.MarshalIndent(meta, "", "  ")
	path, _ := updateMetadataPath()
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if !cachedUpdateMatches("v9.9.9", tAsset, updater.ArtifactKindTarball) {
		t.Fatal("legacy portable cache should still match tarball")
	}
	if cachedUpdateMatches("v9.9.9", tAsset, updater.ArtifactKindDeb) {
		t.Fatal("legacy portable cache must not match deb")
	}
}

func TestCheckSHA256(t *testing.T) {
	data := []byte("hello world")
	// echo -n "hello world" | shasum -a 256
	const sum = "b94d27b9934d3e08a52e52d7da7dabfac484efe37a5380ee9088f7ace2efcde9"
	if err := checkSHA256(data, sum); err != nil {
		t.Errorf("matching digest should pass: %v", err)
	}
	if err := checkSHA256(data, "deadbeef"); err == nil {
		t.Error("mismatched digest should fail")
	}
	// Case-insensitive hex.
	if err := checkSHA256(data, "B94D27B9934D3E08A52E52D7DA7DABFAC484EFE37A5380EE9088F7ACE2EFCDE9"); err != nil {
		t.Errorf("uppercase digest should pass: %v", err)
	}
}

func TestExtractBinary(t *testing.T) {
	want := []byte("#!/bin/sh\necho reasonix\n")
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	files := map[string][]byte{"README": []byte("ignore me"), "reasonix-desktop": want}
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()

	got, err := extractBinary(buf.Bytes(), "reasonix-desktop")
	if err != nil {
		t.Fatalf("extractBinary: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("extracted %q, want %q", got, want)
	}
	if _, err := extractBinary(buf.Bytes(), "missing"); err == nil {
		t.Error("missing entry should error")
	}
}

func TestExtractLinuxReleaseUnitRejectsAmbiguousMembers(t *testing.T) {
	makeArchive := func(t *testing.T, headers []tar.Header, bodies [][]byte) []byte {
		t.Helper()
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		tw := tar.NewWriter(gz)
		for i, header := range headers {
			if err := tw.WriteHeader(&header); err != nil {
				t.Fatal(err)
			}
			if i < len(bodies) {
				if _, err := tw.Write(bodies[i]); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := gz.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	base := func(name string, body []byte) tar.Header {
		return tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
	}
	headers := []tar.Header{
		base("reasonix-desktop", []byte("desktop")),
		base("reasonix-guard", []byte("guard")),
		base("reasonix", []byte("cli")),
	}
	bodies := [][]byte{[]byte("desktop"), []byte("guard"), []byte("cli")}
	if got, err := extractLinuxReleaseUnit(makeArchive(t, headers, bodies)); err != nil ||
		string(got["reasonix-desktop"]) != "desktop" {
		t.Fatalf("complete release extraction = %v, %q", err, got["reasonix-desktop"])
	}

	duplicateHeaders := append(append([]tar.Header(nil), headers...), base("nested/reasonix", []byte("duplicate")))
	duplicateBodies := append(append([][]byte(nil), bodies...), []byte("duplicate"))
	if _, err := extractLinuxReleaseUnit(makeArchive(t, duplicateHeaders, duplicateBodies)); err == nil ||
		!strings.Contains(err.Error(), "appears more than once") {
		t.Fatalf("duplicate release member error = %v", err)
	}

	nonRegular := append([]tar.Header(nil), headers...)
	nonRegular[1] = tar.Header{Name: "reasonix-guard", Typeflag: tar.TypeSymlink, Linkname: "outside"}
	nonRegularBodies := [][]byte{bodies[0], nil, bodies[2]}
	if _, err := extractLinuxReleaseUnit(makeArchive(t, nonRegular, nonRegularBodies)); err == nil ||
		!strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("non-regular release member error = %v", err)
	}
}

func TestApplyLinuxVersionedActivatesWithoutPersistingGuard(t *testing.T) {
	root := robustTempDir(t)
	source := robustTempDir(t)
	for _, name := range []string{installlayout.DesktopBinaryName(), installlayout.CLIBinaryName()} {
		if err := os.WriteFile(filepath.Join(source, name), []byte("old-"+name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := installlayout.ActivateVersion(installlayout.ActivationRequest{
		InstallRoot: root,
		Version:     "v1.20.0",
		RequestID:   "seed-linux",
		Members: []installlayout.Member{
			{Name: installlayout.DesktopBinaryName(), Path: filepath.Join(source, installlayout.DesktopBinaryName())},
			{Name: installlayout.CLIBinaryName(), Path: filepath.Join(source, installlayout.CLIBinaryName())},
		},
		RequiredNames: []string{installlayout.DesktopBinaryName(), installlayout.CLIBinaryName()},
	}); err != nil {
		t.Fatal(err)
	}

	originalRoot := currentInstallDirForLinuxUpdate
	currentInstallDirForLinuxUpdate = func() string { return root }
	t.Cleanup(func() { currentInstallDirForLinuxUpdate = originalRoot })

	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"reasonix-desktop", "reasonix-guard", "reasonix"} {
		body := []byte("new-" + name)
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	if err := applyLinuxVersioned(archive.Bytes(), "1.20.1"); err != nil {
		t.Fatal(err)
	}
	ptr, err := installlayout.ReadCurrent(root)
	if err != nil || ptr.ActiveVersion != "v1.20.1" {
		t.Fatalf("pointer=%+v err=%v", ptr, err)
	}
	activeDesktop, err := installlayout.ActiveDesktopPath(root)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(activeDesktop)
	if err != nil || string(data) != "new-reasonix-desktop" {
		t.Fatalf("active desktop=%q err=%v", data, err)
	}
	for _, guardPath := range []string{
		filepath.Join(root, "reasonix-guard"),
		filepath.Join(root, "versions", "v1.20.1", "reasonix-guard"),
	} {
		if _, err := os.Lstat(guardPath); !os.IsNotExist(err) {
			t.Fatalf("Guard persisted at %s: %v", guardPath, err)
		}
	}
}

func TestApplyLinuxHoldsReleaseUnitLockDuringReplace(t *testing.T) {
	dir := robustTempDir(t)
	t.Setenv("REASONIX_HOME", robustTempDir(t))
	exe := filepath.Join(dir, "reasonix-desktop")
	releasePaths := releaseUnitPathsFor(dir, "linux")
	for _, path := range releasePaths {
		if err := os.WriteFile(path, []byte("old"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	prepared, err := repair.PrepareFileUpdate("v1", "v2", exe, releasePaths[1:]...)
	if err != nil {
		t.Fatal(err)
	}
	originalPath := currentExecutablePathForLinux
	originalApply := applyLinuxReleaseUnit
	currentExecutablePathForLinux = func() string { return exe }
	entered := make(chan struct{})
	releaseReplace := make(chan struct{})
	applyLinuxReleaseUnit = func(
		tx *repair.UpdateTransaction,
		exe string,
		bin, guard, cli []byte,
	) ([]repair.FileUpdateInstallReceipt, error) {
		close(entered)
		<-releaseReplace
		return originalApply(tx, exe, bin, guard, cli)
	}
	t.Cleanup(func() {
		currentExecutablePathForLinux = originalPath
		applyLinuxReleaseUnit = originalApply
	})

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, name := range []string{"reasonix-desktop", "reasonix-guard", "reasonix"} {
		body := []byte(name)
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	applyDone := make(chan error, 1)
	go func() { applyDone <- applyLinux(buf.Bytes(), prepared) }()
	select {
	case <-entered:
	case err := <-applyDone:
		t.Fatalf("applyLinux failed before replacement: %v", err)
	}

	lockDone := make(chan error, 1)
	go func() {
		unlock, err := repair.LockRepairMutations(releasePaths...)
		if err == nil {
			unlock()
		}
		lockDone <- err
	}()
	select {
	case err := <-lockDone:
		close(releaseReplace)
		t.Fatalf("competing updater lock acquired during Linux replacement: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(releaseReplace)
	if err := <-applyDone; err != nil {
		t.Fatalf("applyLinux: %v", err)
	}
	if err := <-lockDone; err != nil {
		t.Fatalf("competing lock after replacement: %v", err)
	}
	if _, ok := repair.ReadUpdateApplyFailure(); ok {
		t.Fatal("successful Linux release-unit publish left an interruption marker")
	}
}
