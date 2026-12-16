package control

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"reasonix/internal/provider"
)

// tl2277: the image attachment gate. The write side (pasted data URL, native
// clipboard bytes, OS path drop) and the assembly/read side (vision data URLs,
// preview serving) must both refuse a single image above the ceiling, so an
// oversized image can never land in the transcript or the provider request.
// Tests narrow the imageAttachmentLimit seam instead of materialising 50 MiB
// fixtures on disk.

// imageSeamMu serialises the tests that narrow the seam: it is a package-level
// var, and a parallel test would race the restore. New tests touching the seam
// must hold this lock for their whole body.
var imageSeamMu sync.Mutex

// narrowImageAttachmentLimit shrinks the seam for the test and restores the
// production value on cleanup.
func narrowImageAttachmentLimit(t *testing.T, limit int64) {
	t.Helper()
	imageSeamMu.Lock()
	imageAttachmentLimit = limit
	t.Cleanup(func() {
		imageAttachmentLimit = int64(provider.MaxImageAttachmentBytes)
		imageSeamMu.Unlock()
	})
}

// sizedPNG builds a PNG-shaped byte sequence of exactly n bytes: a valid
// minimal PNG prefix followed by padding. detectedImageMime only inspects the
// leading bytes (http.DetectContentType), so trailing padding stays a
// recognised image for the gate — which is all the write path checks.
func sizedPNG(n int) []byte {
	if n < len(testPNGBase) {
		panic("sizedPNG: n smaller than the minimal PNG fixture")
	}
	out := make([]byte, n)
	copy(out, testPNGBase)
	for i := len(testPNGBase); i < n; i++ {
		out[i] = 0x41
	}
	return out
}

func TestImageAttachmentLimitMatchesProviderCeiling(t *testing.T) {
	if provider.MaxImageAttachmentBytes != 50<<20 {
		t.Fatalf("provider.MaxImageAttachmentBytes = %d, want 50 MiB", provider.MaxImageAttachmentBytes)
	}
	if imageAttachmentLimit != int64(provider.MaxImageAttachmentBytes) {
		t.Fatalf("seam default %d drifted from provider ceiling %d", imageAttachmentLimit, provider.MaxImageAttachmentBytes)
	}
	if MaxImageAttachmentBytes != provider.MaxImageAttachmentBytes {
		t.Fatalf("control.MaxImageAttachmentBytes = %d, want the provider ceiling", MaxImageAttachmentBytes)
	}
}

// Write-side boundary (acceptance row: seam narrowed to 1 KiB — 999 B passes,
// 1001 B is refused). The exact-limit case stays legal, mirroring the audio
// gate's `> MaxAudioAttachmentBytes` shape.
func TestSaveImageBytesNarrowedBoundary(t *testing.T) {
	t.Chdir(t.TempDir())
	narrowImageAttachmentLimit(t, 1024)

	under, err := SaveImageBytes("image/png", sizedPNG(999))
	if err != nil {
		t.Fatalf("999-byte image should pass the 1 KiB seam: %v", err)
	}
	if !strings.HasPrefix(under, ".reasonix/attachments/") {
		t.Fatalf("under-limit image saved to %q, want an attachment path", under)
	}

	exact, err := SaveImageBytes("image/png", sizedPNG(1024))
	if err != nil {
		t.Fatalf("exactly-1024-byte image should pass: %v", err)
	}
	if !strings.HasPrefix(exact, ".reasonix/attachments/") {
		t.Fatalf("exact-limit image saved to %q", exact)
	}

	_, err = SaveImageBytes("image/png", sizedPNG(1025))
	if err == nil {
		t.Fatal("1025-byte image must be refused by the 1 KiB seam")
	}
	if !errors.Is(err, ErrImageAttachmentTooLarge) {
		t.Fatalf("oversize error = %v, want ErrImageAttachmentTooLarge", err)
	}
	if !strings.Contains(err.Error(), "50 MB inline limit") {
		t.Fatalf("oversize error %q must carry the stable frontend-classifier substring", err)
	}
}

// Pasted-data-URL entry (composer paste, web drag of image bytes, screenshot
// confirm — SaveImageDataURLIn decodes and hands bytes to the same gate).
func TestSaveImageDataURLNarrowedBoundary(t *testing.T) {
	t.Chdir(t.TempDir())
	narrowImageAttachmentLimit(t, 1024)

	_, err := SaveImageDataURL("data:image/png;base64," + tinyPNG)
	if err != nil {
		t.Fatalf("tiny PNG must still pass: %v", err)
	}

	oversize := make([]byte, 2048)
	copy(oversize, testPNGBase)
	_, err = SaveImageDataURL("data:image/png;base64," + base64.StdEncoding.EncodeToString(oversize))
	if err == nil {
		t.Fatal("oversize data URL must be refused")
	}
	if !errors.Is(err, ErrImageAttachmentTooLarge) {
		t.Fatalf("data-URL oversize error = %v, want ErrImageAttachmentTooLarge", err)
	}
}

// OS-path-drop entry (AttachDropped copies out-of-tree images through
// SaveImageFileIn).
func TestSaveImageFileNarrowedBoundary(t *testing.T) {
	base := t.TempDir()
	t.Chdir(t.TempDir())
	narrowImageAttachmentLimit(t, 1024)

	src := filepath.Join(t.TempDir(), "oversize.png")
	if err := os.WriteFile(src, sizedPNG(4096), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := SaveImageFileIn(base, src)
	if err == nil {
		t.Fatal("oversize dropped image file must be refused")
	}
	if !errors.Is(err, ErrImageAttachmentTooLarge) {
		t.Fatalf("file oversize error = %v, want ErrImageAttachmentTooLarge", err)
	}
	// Nothing may be written into the attachment root either.
	entries, readErr := os.ReadDir(filepath.Join(base, ".reasonix", "attachments"))
	if readErr != nil && !os.IsNotExist(readErr) {
		t.Fatal(readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("refused image must not land in attachments, got %d entries", len(entries))
	}
}

// RED-proof (acceptance: removing the gate lets an oversize attachment reach
// provider assembly): a fixture that bypassed the write gate — written into
// the attachment root directly, as a legacy client or an external process
// would — must still be refused on every read/assembly path. If the read-side
// gate is removed, these cases start returning data URLs and this file goes
// red.
func TestAssemblyPathsRefuseOversizeStoredAttachment(t *testing.T) {
	base := t.TempDir()
	t.Chdir(t.TempDir())
	narrowImageAttachmentLimit(t, 1024)

	if err := ensureAttachmentRootIn(base); err != nil {
		t.Fatal(err)
	}
	rel := filepath.Join(".reasonix", "attachments", "legacy-oversize.png")
	if err := os.WriteFile(filepath.Join(base, rel), sizedPNG(4096), 0o644); err != nil {
		t.Fatal(err)
	}
	slashRel := filepath.ToSlash(rel)

	if _, err := visionImageDataURL(base, slashRel); !errors.Is(err, ErrImageAttachmentTooLarge) {
		t.Fatalf("visionImageDataURL error = %v, want ErrImageAttachmentTooLarge", err)
	}
	if _, err := ImageDataURLIn(base, slashRel); !errors.Is(err, ErrImageAttachmentTooLarge) {
		t.Fatalf("ImageDataURLIn (preview read) error = %v, want ErrImageAttachmentTooLarge", err)
	}
	if _, err := OpenAttachmentImageInRoot(base, slashRel); !errors.Is(err, ErrImageAttachmentTooLarge) {
		t.Fatalf("OpenAttachmentImageInRoot (HTTP serve) error = %v, want ErrImageAttachmentTooLarge", err)
	}

	// Under-limit stored attachments keep working (acceptance row 1).
	small := filepath.Join(".reasonix", "attachments", "legacy-small.png")
	if err := os.WriteFile(filepath.Join(base, small), testPNGBase, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := visionImageDataURL(base, filepath.ToSlash(small))
	if err != nil {
		t.Fatalf("under-limit stored attachment must still assemble: %v", err)
	}
	if !strings.HasPrefix(got, "data:image/") {
		t.Fatalf("under-limit assembly = %q, want an image data URL", got)
	}
}

// The refs.go in-place image reference path (@-reference to a workspace image
// that was never copied into attachments) shares the ceiling.
func TestVisionFileImageRefNarrowedBoundary(t *testing.T) {
	base := t.TempDir()
	narrowImageAttachmentLimit(t, 1024)

	big := filepath.Join(base, "big.png")
	if err := os.WriteFile(big, sizedPNG(4096), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := visionFileImageDataURL("big.png", base); !errors.Is(err, ErrImageAttachmentTooLarge) {
		t.Fatalf("visionFileImageDataURL error = %v, want ErrImageAttachmentTooLarge", err)
	}

	small := filepath.Join(base, "small.png")
	if err := os.WriteFile(small, testPNGBase, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := visionFileImageDataURL("small.png", base); err != nil {
		t.Fatalf("under-limit in-tree image must still assemble: %v", err)
	}
}
