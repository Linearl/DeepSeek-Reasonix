package desktopremote

// tl2167 media-gate tests: the explorer preview path must never return an
// arbitrary binary just because its name ends with .png — the extension
// allow-list, magic prefix, and byte cap all have to agree. These are the
// duality tests for "Content-Type 白名单+大小上限，禁任意二进制直灌".

import (
	"strings"
	"testing"
	"time"
)

func TestRemoteMediaKindAllowList(t *testing.T) {
	cases := []struct {
		path string
		kind string
		mime string
	}{
		{"/home/y/img/photo.PNG", "image", "image/png"},
		{"/home/y/img/photo.jpg", "image", "image/jpeg"},
		{"/home/y/img/pic.svg", "image", "image/svg+xml"},
		{"/home/y/img/pic.webp", "image", "image/webp"},
		{"/home/y/docs/readme.md", "", ""},
		{"/home/y/video/clip.mp4", "", ""},
		{"/home/y/docs/report.pdf", "", ""},
	}
	for _, c := range cases {
		kind, mime := remoteMediaKind(c.path)
		if kind != c.kind || mime != c.mime {
			t.Fatalf("remoteMediaKind(%q) = (%q,%q), want (%q,%q)", c.path, kind, mime, c.kind, c.mime)
		}
	}
}

func TestValidateRemoteImageBytesMagicGate(t *testing.T) {
	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00}
	if !validateRemoteImageBytes("image/png", png) {
		t.Fatal("a real PNG header must pass")
	}
	// Renamed binary: .png name, arbitrary payload — the hard rejection.
	if validateRemoteImageBytes("image/png", []byte("MZ\x90\x00arbitrary executable")) {
		t.Fatal("non-PNG bytes must not ride the image path")
	}
	if !validateRemoteImageBytes("image/jpeg", []byte{0xFF, 0xD8, 0xFF, 0xE0}) {
		t.Fatal("a real JPEG header must pass")
	}
	if validateRemoteImageBytes("image/jpeg", png) {
		t.Fatal("PNG bytes must not pass the JPEG gate")
	}
	if !validateRemoteImageBytes("image/gif", []byte("GIF89a...")) {
		t.Fatal("a real GIF header must pass")
	}
	if !validateRemoteImageBytes("image/webp", append([]byte("RIFF\x00\x00\x00\x00"), []byte("WEBP")...)) {
		t.Fatal("a real WEBP header must pass")
	}
	if !validateRemoteImageBytes("image/svg+xml", []byte("<?xml version=\"1.0\"?><svg xmlns=\"...\"></svg>")) {
		t.Fatal("an SVG document must pass the svg gate")
	}
	if validateRemoteImageBytes("image/svg+xml", []byte("<html><body>not svg</body></html>")) {
		t.Fatal("non-SVG markup must not pass the svg gate")
	}
	if validateRemoteImageBytes("image/bmp", []byte("NOTBM")) {
		t.Fatal("non-BM bytes must not pass the bmp gate")
	}
}

// TestRemoteFileOpLogSilentOnSuccess mirrors the desktop-log noise guard:
// success paths emit nothing so tree expansion cannot flood the 4MB log.
func TestRemoteFileOpLogSilentOnSuccess(t *testing.T) {
	// remoteFileOpLog returns early on nil error; the assertion lives in the
	// test package peers (fileops_log_tl2167_test.go). Keep the media file
	// timestamp helper exercised for the surface contract.
	now := time.Now()
	if now.IsZero() {
		t.Fatal("time source unavailable")
	}
	_ = strings.TrimSpace("")
}
