package control

import (
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// attachmentMIMETypes is the sole allowlist and MIME mapping for readable
// attachment extensions. Keep .bin for the existing generic-save fallback.
var attachmentMIMETypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
	".pdf":  "application/pdf",
	".txt":  "text/plain; charset=utf-8",
	".md":   "text/markdown; charset=utf-8",
	".csv":  "text/csv; charset=utf-8",
	".json": "application/json",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".rtf":  "application/rtf",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".zip":  "application/zip",
	".mp3":  "audio/mpeg",
	".wav":  "audio/wav",
	".flac": "audio/flac",
	".m4a":  "audio/mp4",
	".ogg":  "audio/ogg",
	".aac":  "audio/aac",
	".pcm":  "application/octet-stream",
	".mp4":  "video/mp4",
	".webm": "video/webm",
	".mov":  "video/quicktime",
	".mkv":  "video/x-matroska",
	".avi":  "video/x-msvideo",
	".bin":  "application/octet-stream",
}

// imageAttachmentMime returns the content type for supported image extensions.
func imageAttachmentMime(ext string) string {
	mime := attachmentMime(ext)
	if strings.HasPrefix(mime, "image/") {
		return mime
	}
	return ""
}

// AttachmentImage is an opened image attachment ready to stream over HTTP.
type AttachmentImage struct {
	File    *os.File
	Mime    string
	Name    string
	ModTime time.Time
	Size    int64
}

// Close releases the underlying file handle.
func (a *AttachmentImage) Close() error {
	if a == nil || a.File == nil {
		return nil
	}
	return a.File.Close()
}

// OpenAttachmentImageInRoot opens one saved image attachment for HTTP serving —
// the read-side mirror of SaveImageBytesInRoot's write-side guarantees. rel
// must lexically resolve to a flat file directly inside
// <root>/.reasonix/attachments (generated names are flat), carry an accepted
// image extension, be a regular non-symlink file, and fit the same 50 MiB
// ceiling the writers enforce. Only files the attachment writers produced can
// therefore come back out.
func OpenAttachmentImageInRoot(root, rel string) (*AttachmentImage, error) {
	img, err := OpenAttachmentInRoot(root, rel)
	if err != nil {
		return nil, err
	}
	if imageAttachmentMime(filepath.Ext(img.Name)) == "" {
		_ = img.Close()
		return nil, fmt.Errorf("not a servable image attachment type")
	}
	return img, nil
}

// OpenAttachmentInRoot opens one regular, flat file in the workspace
// attachment directory. It is the shared read boundary for project files,
// images, and other user-supplied attachments.
func OpenAttachmentInRoot(root, rel string) (*AttachmentImage, error) {
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	req := strings.TrimSpace(rel)
	if req == "" {
		return nil, fmt.Errorf("attachment path is required")
	}
	if filepath.IsAbs(req) {
		return nil, fmt.Errorf("attachment path must be relative")
	}
	clean := filepath.ToSlash(filepath.Clean(req))
	const dirPrefix = ".reasonix/attachments/"
	name := strings.TrimPrefix(clean, dirPrefix)
	if !strings.HasPrefix(clean, dirPrefix) || name == "" || strings.Contains(name, "/") || name == "." || strings.HasPrefix(name, ".") {
		return nil, fmt.Errorf("attachment path must name a file directly inside %s", dirPrefix)
	}
	contentType := attachmentMime(filepath.Ext(name))
	if contentType == "" {
		return nil, fmt.Errorf("attachment type is not servable")
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	full := filepath.Join(absRoot, filepath.FromSlash(clean))
	attRoot := filepath.Join(absRoot, ".reasonix", "attachments")
	for _, dir := range []string{filepath.Join(absRoot, ".reasonix"), attRoot} {
		info, err := os.Lstat(dir)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, fmt.Errorf("attachment directory must be a real directory")
		}
	}
	if inside, err := filepath.Rel(attRoot, full); err != nil || inside == ".." || strings.HasPrefix(filepath.ToSlash(inside), "../") {
		return nil, fmt.Errorf("attachment path escapes the attachments directory")
	}
	info, err := os.Lstat(full)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("attachment path must not be a symlink")
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("attachment path is not a regular file")
	}
	if info.Size() <= 0 || info.Size() > imageAttachmentLimit {
		return nil, fmt.Errorf("attachment must be between 1 byte and 50 MiB: %w", ErrImageAttachmentTooLarge)
	}
	f, err := os.Open(full)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		_ = f.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("attachment changed while opening")
	}
	if opened.Size() <= 0 || opened.Size() > imageAttachmentLimit {
		_ = f.Close()
		return nil, fmt.Errorf("attachment must be between 1 byte and 50 MiB: %w", ErrImageAttachmentTooLarge)
	}
	return &AttachmentImage{File: f, Mime: contentType, Name: name, ModTime: opened.ModTime(), Size: opened.Size()}, nil
}

func attachmentMime(ext string) string {
	return attachmentMIMETypes[strings.ToLower(strings.TrimSpace(ext))]
}

// AttachmentContentDisposition returns a safely quoted download disposition
// for an attachment's flat file name.
func AttachmentContentDisposition(name string) string {
	value := mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(name)})
	if value == "" {
		return "attachment"
	}
	return value
}
