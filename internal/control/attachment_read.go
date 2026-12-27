package control

import (
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// imageAttachmentMime returns the content type for supported image extensions.
func imageAttachmentMime(ext string) string {
	switch strings.ToLower(strings.TrimSpace(ext)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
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
	if deniedAttachmentExtension(filepath.Ext(name)) {
		return nil, fmt.Errorf("attachment type is not servable")
	}
	contentType := attachmentMime(filepath.Ext(name))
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

func deniedAttachmentExtension(ext string) bool {
	switch strings.ToLower(ext) {
	case ".html", ".htm", ".svg", ".js", ".mjs", ".vbs", ".exe", ".dll", ".bat", ".cmd", ".ps1", ".msi", ".scr", ".lnk", ".url":
		return true
	default:
		return false
	}
}

func attachmentMime(ext string) string {
	switch strings.ToLower(ext) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return imageAttachmentMime(ext)
	case ".pdf":
		return "application/pdf"
	case ".txt", ".md", ".csv", ".json":
		switch strings.ToLower(ext) {
		case ".txt":
			return "text/plain; charset=utf-8"
		case ".md":
			return "text/markdown; charset=utf-8"
		case ".csv":
			return "text/csv; charset=utf-8"
		default:
			return "application/json"
		}
	case ".doc":
		return "application/msword"
	case ".docx":
		return "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	case ".xls":
		return "application/vnd.ms-excel"
	case ".xlsx":
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case ".ppt":
		return "application/vnd.ms-powerpoint"
	case ".pptx":
		return "application/vnd.openxmlformats-officedocument.presentationml.presentation"
	case ".zip":
		return "application/zip"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".flac":
		return "audio/flac"
	case ".ogg":
		return "audio/ogg"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	default:
		return "application/octet-stream"
	}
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
