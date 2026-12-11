package desktopremote

// tl2167 remote explorer media path: a remote image previously hit the text
// pipeline, came back binary=true, and rendered as "Binary file — not
// editable". This file adds the extension allow-list + magic-byte + size-cap
// gate (the same safety shape as the tl2119 M2 tab path) for the host-level
// explorer ReadFile, so RemoteFilePreview can carry bounded image bytes for
// the short-lived media proxy. Arbitrary binaries are never returned: an
// extension hit must also pass its magic prefix, and anything above the cap
// is reported as MediaTooLarge instead of buffered.

import (
	"bytes"
	"path"
	"strings"
)

// remoteMediaMIMEs is the explorer preview allow-list. Mirrors the local
// panel's image set (previewMediaMIMEs in main); video/pdf/html stay out of
// the explorer path for now — they need more than <img>/<video> parity and
// the tab path already serves them.
var remoteMediaMIMEs = map[string]string{
	".bmp":  "image/bmp",
	".gif":  "image/gif",
	".jpeg": "image/jpeg",
	".jpg":  "image/jpeg",
	".png":  "image/png",
	".svg":  "image/svg+xml",
	".webp": "image/webp",
}

// remoteSVGMaxBytes bounds SVG previews: SVG is text and can be arbitrarily
// large; a 1 MiB ceiling keeps the magic sniff cheap and the LRU pool sane.
const remoteSVGMaxBytes int64 = 1 << 20

// remoteMediaKind maps a remote path to (kind, mime) when its extension is on
// the preview allow-list, else ("", "").
func remoteMediaKind(p string) (string, string) {
	ext := strings.ToLower(path.Ext(p))
	mime, ok := remoteMediaMIMEs[ext]
	if !ok || !strings.HasPrefix(mime, "image/") {
		return "", ""
	}
	return "image", mime
}

// validateRemoteImageBytes checks the magic prefix for the declared mime, so
// a renamed binary can never ride the image path into the media proxy.
// SVG validates as a text document (xml/svg prefix) within its byte cap.
func validateRemoteImageBytes(mime string, data []byte) bool {
	switch mime {
	case "image/png":
		return bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A})
	case "image/jpeg":
		return bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF})
	case "image/gif":
		return bytes.HasPrefix(data, []byte("GIF87a")) || bytes.HasPrefix(data, []byte("GIF89a"))
	case "image/webp":
		return bytes.HasPrefix(data, []byte("RIFF")) && len(data) >= 12 && bytes.Equal(data[8:12], []byte("WEBP"))
	case "image/bmp":
		return bytes.HasPrefix(data, []byte("BM"))
	case "image/svg+xml":
		head := strings.TrimSpace(string(data[:min(len(data), 512)]))
		return strings.Contains(head, "<svg") || strings.HasPrefix(head, "<?xml")
	default:
		return false
	}
}
