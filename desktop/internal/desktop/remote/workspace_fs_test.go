package desktopremote

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/remote/sftpfs"
)

type fakeWorkspaceSFTP struct {
	realPaths   map[string]string
	realPathErr map[string]error
	dirs        map[string][]sftpfs.Entry
	stats       map[string]sftpfs.Entry
	files       map[string][]byte
	downloaded  map[string]string
}

func (f *fakeWorkspaceSFTP) RealPath(_ context.Context, p string) (string, error) {
	if err, ok := f.realPathErr[p]; ok {
		return "", err
	}
	if rp, ok := f.realPaths[p]; ok {
		return rp, nil
	}
	return path.Clean(p), nil
}

func (f *fakeWorkspaceSFTP) List(_ context.Context, p string) ([]sftpfs.Entry, error) {
	if es, ok := f.dirs[p]; ok {
		return es, nil
	}
	return nil, os.ErrNotExist
}

func (f *fakeWorkspaceSFTP) Stat(_ context.Context, p string) (sftpfs.Entry, error) {
	if st, ok := f.stats[p]; ok {
		return st, nil
	}
	return sftpfs.Entry{}, os.ErrNotExist
}

func (f *fakeWorkspaceSFTP) ReadFile(_ context.Context, p string, maxBytes int64) ([]byte, bool, sftpfs.Kind, error) {
	data, ok := f.files[p]
	if !ok {
		return nil, false, sftpfs.KindText, os.ErrNotExist
	}
	truncated := false
	if maxBytes > 0 && int64(len(data)) > maxBytes {
		data = data[:maxBytes]
		truncated = true
	}
	return data, truncated, sftpfs.KindText, nil
}

func (f *fakeWorkspaceSFTP) Download(_ context.Context, remotePath string, w io.Writer) (int64, error) {
	data, ok := f.files[remotePath]
	if !ok {
		return 0, os.ErrNotExist
	}
	n, err := w.Write(data)
	return int64(n), err
}

func TestResolveWorkspacePath_GuardsTraversalSymlinkAndSibling(t *testing.T) {
	fs := &fakeWorkspaceSFTP{
		realPaths: map[string]string{
			"/srv/app":                "/srv/app",
			"/srv/app/README.md":      "/srv/app/README.md",
			"/srv/app/inner-link":     "/srv/app/docs/guide.md",
			"/srv/app/escape-link":    "/etc/passwd",
			"/srv/app/sibling-link":   "/srv/app-secret/token.txt",
		},
		realPathErr: map[string]error{
			"/srv/app/dangling-link": os.ErrNotExist,
		},
	}

	ctx := context.Background()

	// 1. Valid path inside workspace.
	got, err := resolveWorkspacePath(ctx, fs, "/srv/app", "README.md")
	if err != nil || got != "/srv/app/README.md" {
		t.Fatalf("expected valid path /srv/app/README.md, got (%q, %v)", got, err)
	}

	// 2. Valid symlink staying inside workspace.
	got, err = resolveWorkspacePath(ctx, fs, "/srv/app", "inner-link")
	if err != nil || got != "/srv/app/docs/guide.md" {
		t.Fatalf("expected valid inner symlink, got (%q, %v)", got, err)
	}

	// 3. Lexical traversal "../../etc/passwd" MUST be rejected.
	if _, err := resolveWorkspacePath(ctx, fs, "/srv/app", "../../etc/passwd"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected ErrPermission for lexical traversal, got %v", err)
	}

	// 4. Sibling directory prefix confusion ("/srv/app-secret/token.txt") MUST be rejected.
	if _, err := resolveWorkspacePath(ctx, fs, "/srv/app", "../app-secret/token.txt"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected ErrPermission for sibling prefix traversal, got %v", err)
	}
	if _, err := resolveWorkspacePath(ctx, fs, "/srv/app", "/srv/app-secret/token.txt"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected ErrPermission for absolute sibling path, got %v", err)
	}

	// 5. Symlink inside workspace pointing outside ("/etc/passwd") MUST be rejected.
	if _, err := resolveWorkspacePath(ctx, fs, "/srv/app", "escape-link"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected ErrPermission for symlink escape, got %v", err)
	}

	// 6. Symlink inside workspace pointing to sibling ("/srv/app-secret/token.txt") MUST be rejected.
	if _, err := resolveWorkspacePath(ctx, fs, "/srv/app", "sibling-link"); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected ErrPermission for sibling symlink escape, got %v", err)
	}

	// 7. Dangling symlink MUST be rejected.
	if _, err := resolveWorkspacePath(ctx, fs, "/srv/app", "dangling-link"); err == nil {
		t.Fatalf("expected error for dangling symlink, got nil")
	}

	// 8. NUL byte injection MUST be rejected.
	if _, err := resolveWorkspacePath(ctx, fs, "/srv/app", "README.md\x00.txt"); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("expected ErrInvalid for NUL byte, got %v", err)
	}
}

func TestResolveSymlinkChain_HopLimit255(t *testing.T) {
	// Self-looping symlink must fail at maxSymlinkHops (255).
	_, err := ResolveSymlinkChain("/srv/app/loop", func(p string) (string, bool, error) {
		return "loop", true, nil
	})
	if err == nil || !strings.Contains(err.Error(), "too many levels") {
		t.Fatalf("expected symlink loop error, got %v", err)
	}
}

func TestListWorkspaceDir_SortsAndFiltersNoise(t *testing.T) {
	fs := &fakeWorkspaceSFTP{
		realPaths: map[string]string{"/srv/app": "/srv/app"},
		dirs: map[string][]sftpfs.Entry{
			"/srv/app": {
				{Name: "z.txt", IsDir: false},
				{Name: ".git", IsDir: true},
				{Name: "node_modules", IsDir: true},
				{Name: "Beta", IsDir: true},
				{Name: "alpha", IsDir: true},
				{Name: "A.md", IsDir: false},
				{Name: "link.txt", IsDir: false, Symlink: true},
			},
		},
	}

	got, err := listWorkspaceDirWithFS(context.Background(), fs, "/srv/app", "")
	if err != nil {
		t.Fatalf("listWorkspaceDirWithFS error: %v", err)
	}
	wantNames := []string{"alpha", "Beta", "A.md", "link.txt", "z.txt"}
	if len(got) != len(wantNames) {
		t.Fatalf("got %d entries (%+v), want %d (%v)", len(got), got, len(wantNames), wantNames)
	}
	for i, w := range wantNames {
		if got[i].Name != w {
			t.Fatalf("entry[%d] = %q, want %q", i, got[i].Name, w)
		}
	}
	if !got[3].Symlink {
		t.Fatalf("expected link.txt to preserve Symlink=true")
	}
}

func TestReadWorkspaceFile_TextTruncateBinaryAndMedia(t *testing.T) {
	// "你好世界" is 12 bytes in UTF-8; truncating at 5 bytes cuts mid-rune.
	utf8Chinese := []byte("你好世界")
	fs := &fakeWorkspaceSFTP{
		realPaths: map[string]string{
			"/srv/app":            "/srv/app",
			"/srv/app/cn.txt":     "/srv/app/cn.txt",
			"/srv/app/bin.dat":    "/srv/app/bin.dat",
			"/srv/app/pic.png":    "/srv/app/pic.png",
			"/srv/app/huge.pdf":   "/srv/app/huge.pdf",
			"/srv/app/escape":     "/etc/passwd",
		},
		stats: map[string]sftpfs.Entry{
			"/srv/app/cn.txt":   {Name: "cn.txt", Size: int64(len(utf8Chinese))},
			"/srv/app/bin.dat":  {Name: "bin.dat", Size: 8},
			"/srv/app/pic.png":  {Name: "pic.png", Size: 4},
			"/srv/app/huge.pdf": {Name: "huge.pdf", Size: 20 * 1024 * 1024},
		},
		files: map[string][]byte{
			"/srv/app/cn.txt":  utf8Chinese,
			"/srv/app/bin.dat": {0x89, 0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06},
			"/srv/app/pic.png": {0x89, 'P', 'N', 'G'},
		},
	}

	mediaFn := func(p string) (string, string) {
		switch strings.ToLower(path.Ext(p)) {
		case ".png":
			return "image", "image/png"
		case ".pdf":
			return "pdf", "application/pdf"
		default:
			return "", ""
		}
	}

	ctx := context.Background()

	// 1. Truncated UTF-8 trims partial rune cleanly instead of false binary.
	res := readWorkspaceFileWithFS(ctx, fs, "/srv/app", "cn.txt", 5, DefaultRemoteMediaMaxBytes, mediaFn)
	if res.Err != "" || res.Binary || !res.Truncated || res.Body != "你" {
		t.Fatalf("unexpected truncated UTF-8 result: %+v", res)
	}

	// 2. Binary file with NUL byte.
	res = readWorkspaceFileWithFS(ctx, fs, "/srv/app", "bin.dat", 1024, DefaultRemoteMediaMaxBytes, mediaFn)
	if res.Err != "" || !res.Binary {
		t.Fatalf("expected binary=true, got %+v", res)
	}

	// 3. Media image within limit.
	res = readWorkspaceFileWithFS(ctx, fs, "/srv/app", "pic.png", 1024, DefaultRemoteMediaMaxBytes, mediaFn)
	if res.Err != "" || res.Kind != "image" || res.Mime != "image/png" || len(res.MediaBytes) != 4 {
		t.Fatalf("unexpected media image result: %+v", res)
	}

	// 4. Oversized PDF (>10 MiB) sets MediaTooLarge without reading whole file.
	res = readWorkspaceFileWithFS(ctx, fs, "/srv/app", "huge.pdf", 1024, DefaultRemoteMediaMaxBytes, mediaFn)
	if res.Err != "" || !res.MediaTooLarge || res.Kind != "pdf" {
		t.Fatalf("expected MediaTooLarge=true for huge.pdf, got %+v", res)
	}

	// 5. Symlink escape returns "invalid path".
	res = readWorkspaceFileWithFS(ctx, fs, "/srv/app", "escape", 1024, DefaultRemoteMediaMaxBytes, mediaFn)
	if res.Err != "invalid path" {
		t.Fatalf("expected invalid path for symlink escape, got %+v", res)
	}
}

func TestDownloadWorkspaceFile_GuardsEscape(t *testing.T) {
	fs := &fakeWorkspaceSFTP{
		realPaths: map[string]string{
			"/srv/app":        "/srv/app",
			"/srv/app/ok.txt": "/srv/app/ok.txt",
			"/srv/app/escape": "/etc/shadow",
		},
		stats: map[string]sftpfs.Entry{
			"/srv/app/ok.txt": {Name: "ok.txt", Size: 2},
		},
		files: map[string][]byte{
			"/srv/app/ok.txt": []byte("ok"),
		},
	}

	ctx := context.Background()
	outPath := filepath.Join(t.TempDir(), "ok.txt")
	if err := downloadWorkspaceFileWithFS(ctx, fs, "/srv/app", "escape", outPath); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("expected ErrPermission for download escape, got %v", err)
	}
	if err := downloadWorkspaceFileWithFS(ctx, fs, "/srv/app", "ok.txt", outPath); err != nil {
		t.Fatalf("expected download success, got %v", err)
	}
	got, err := os.ReadFile(outPath)
	if err != nil || string(got) != "ok" {
		t.Fatalf("expected downloaded content 'ok', got (%q, %v)", string(got), err)
	}
}
