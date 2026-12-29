package control

import (
	"os"
	"path/filepath"
	"testing"

	"reasonix/internal/provider"
)

func TestOpenAttachmentInRootUsesExplicitMIMEAllowlist(t *testing.T) {
	allowed := []struct {
		ext  string
		mime string
	}{
		{".png", "image/png"},
		{".PDF", "application/pdf"},
		{".jpg", "image/jpeg"},
		{".jpeg", "image/jpeg"},
		{".gif", "image/gif"},
		{".webp", "image/webp"},
		{".pdf", "application/pdf"},
		{".txt", "text/plain; charset=utf-8"},
		{".md", "text/markdown; charset=utf-8"},
		{".csv", "text/csv; charset=utf-8"},
		{".json", "application/json"},
		{".doc", "application/msword"},
		{".docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document"},
		{".rtf", "application/rtf"},
		{".xls", "application/vnd.ms-excel"},
		{".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"},
		{".ppt", "application/vnd.ms-powerpoint"},
		{".pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation"},
		{".zip", "application/zip"},
		{".mp3", "audio/mpeg"},
		{".wav", "audio/wav"},
		{".flac", "audio/flac"},
		{".m4a", "audio/mp4"},
		{".ogg", "audio/ogg"},
		{".aac", "audio/aac"},
		{".pcm", "application/octet-stream"},
		{".mp4", "video/mp4"},
		{".webm", "video/webm"},
		{".mov", "video/quicktime"},
		{".mkv", "video/x-matroska"},
		{".avi", "video/x-msvideo"},
		{".bin", "application/octet-stream"},
	}

	for _, ext := range provider.AudioAttachmentExts {
		if attachmentMime(ext) == "" {
			t.Errorf("provider audio extension %q is not readable", ext)
		}
	}
	for _, ext := range provider.VideoAttachmentExts {
		if attachmentMime(ext) == "" {
			t.Errorf("provider video extension %q is not readable", ext)
		}
	}
	for _, mime := range []string{"audio/wav", "audio/mpeg", "audio/flac", "audio/ogg", "audio/aac", "audio/pcm"} {
		if ext := audioExt(mime); ext == "" || attachmentMime(ext) == "" {
			t.Errorf("audioExt(%q) returns unreadable extension %q", mime, ext)
		}
	}
	denied := []string{
		".html", ".htm", ".svg", ".js", ".mjs", ".vbs", ".exe", ".dll",
		".bat", ".cmd", ".ps1", ".msi", ".scr", ".lnk", ".url",
		".sh", ".unknown",
	}

	root := t.TempDir()
	attDir := filepath.Join(root, ".reasonix", "attachments")
	if err := os.MkdirAll(attDir, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, tc := range allowed {
		t.Run("allowed_"+tc.ext, func(t *testing.T) {
			name := "sample" + tc.ext
			if err := os.WriteFile(filepath.Join(attDir, name), []byte("payload"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := OpenAttachmentInRoot(root, ".reasonix/attachments/"+name)
			if err != nil {
				t.Fatalf("OpenAttachmentInRoot: %v", err)
			}
			defer got.Close()
			if got.Mime != tc.mime {
				t.Errorf("MIME = %q, want %q", got.Mime, tc.mime)
			}
			if got.Name != name {
				t.Errorf("name = %q, want %q", got.Name, name)
			}
		})
	}

	for _, ext := range denied {
		t.Run("rejected_"+ext, func(t *testing.T) {
			name := "sample" + ext
			if err := os.WriteFile(filepath.Join(attDir, name), []byte("must not be returned"), 0o600); err != nil {
				t.Fatal(err)
			}
			if got, err := OpenAttachmentInRoot(root, ".reasonix/attachments/"+name); err == nil {
				_ = got.Close()
				t.Fatal("rejected extension returned attachment data")
			}
		})
	}

	if got := attachmentMime(".unlisted"); got != "" {
		t.Fatalf("unlisted extension MIME = %q, want empty", got)
	}
	if err := os.WriteFile(filepath.Join(attDir, "missing.unlisted"), []byte("must not be returned"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenAttachmentInRoot(root, ".reasonix/attachments/missing.unlisted"); err == nil {
		t.Fatal("unlisted extension returned attachment data")
	}
}

func TestGenericSavedAttachmentsReadBackAndImageGateRemainsImageOnly(t *testing.T) {
	root := t.TempDir()
	for _, tc := range []struct {
		name string
		data []byte
		mime string
	}{
		{"payload.bin", []byte{0x00, 0x01, 0xff}, "application/octet-stream"},
		{"notes.rtf", []byte(`{\\rtf1 test}`), "application/rtf"},
	} {
		rel, err := SaveAttachmentBytesInRoot(root, tc.name, tc.data)
		if err != nil {
			t.Fatalf("SaveAttachmentBytesInRoot(%q): %v", tc.name, err)
		}
		got, err := OpenAttachmentInRoot(root, rel)
		if err != nil {
			t.Fatalf("OpenAttachmentInRoot(%q): %v", rel, err)
		}
		if got.Mime != tc.mime {
			t.Errorf("%s MIME = %q, want %q", tc.name, got.Mime, tc.mime)
		}
		buf := make([]byte, len(tc.data))
		n, err := got.File.Read(buf)
		_ = got.Close()
		if err != nil {
			t.Fatalf("read %s: %v", tc.name, err)
		}
		if n != len(tc.data) || string(buf) != string(tc.data) {
			t.Errorf("readback %s = %v, want %v", tc.name, buf[:n], tc.data)
		}
		if image, err := OpenAttachmentImageInRoot(root, rel); err == nil {
			_ = image.Close()
			t.Errorf("image reader accepted non-image %s", tc.name)
		}
	}
}
