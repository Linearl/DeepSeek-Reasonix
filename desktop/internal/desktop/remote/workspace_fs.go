package desktopremote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"reasonix/internal/fileref"
	fileenc "reasonix/internal/fileutil/encoding"
	"reasonix/internal/remote/sftpfs"
)

const (
	// workspaceListTimeout bounds a single SFTP directory listing.
	//
	// tl2188r3: raised from 10s. The old value was the sole true killer of
	// huge NAS listings (74K entries run hundreds of READDIR round trips;
	// on a slow link that takes minutes, and the 10s deadline cut every one
	// of them down mid-transfer). True idle-aware timeouts (WinSCP's 15s
	// no-response detector, SecureShell.cpp:1901-1951) are not reachable at
	// this layer — pkg/sftp exposes no per-packet hooks — so the deadline is
	// the WinSCP equivalence in its other two parts: generous enough that a
	// slow-but-flowing transfer always completes, and when it does fire the
	// listing now delivers the entries received so far (sftpfs.ErrPartial)
	// instead of an error card. User navigation away still cancels
	// instantly; a dead transport is torn down by keepalive/heal, not by
	// this deadline.
	workspaceListTimeout = 2 * time.Minute
	// workspaceReadTimeout bounds a single SFTP file preview read.
	workspaceReadTimeout = 15 * time.Second
	// maxSymlinkHops matches POSIX MAXSYMLINKS (and filebrowser ScopedFs).
	maxSymlinkHops = 255
	// DefaultRemoteMediaMaxBytes caps a single remote media preview buffered in memory.
	DefaultRemoteMediaMaxBytes int64 = 10 * 1024 * 1024
)

// WorkspaceFS is the narrow read-only workspace filesystem capability
// implemented by *Manager for remote project tabs.
type WorkspaceFS interface {
	ListWorkspaceDir(ctx context.Context, hostID, workspace, rel string) ([]WorkspaceDirEntry, error)
	ReadWorkspaceFile(ctx context.Context, hostID, workspace, rel string, previewLimit int64, mediaMaxBytes int64, mediaKindFn func(string) (string, string)) WorkspaceFileResult
	DownloadWorkspaceFile(ctx context.Context, hostID, workspace, rel, localPath string) error
}

// workspaceSFTP is the narrow SFTP subset required by the remote workspace
// read-only adapter. *sftpfs.FS satisfies it directly; tests can supply fakes
// to verify path-guard and symlink-escape invariants without a live SSH server.
type workspaceSFTP interface {
	List(ctx context.Context, p string) ([]sftpfs.Entry, error)
	Stat(ctx context.Context, p string) (sftpfs.Entry, error)
	ReadFile(ctx context.Context, p string, maxBytes int64) ([]byte, bool, sftpfs.Kind, error)
	RealPath(ctx context.Context, p string) (string, error)
	Download(ctx context.Context, remotePath string, w io.Writer) (int64, error)
}

// WorkspaceDirEntry is the domain-level directory entry returned for a remote
// workspace tab, matching the local WorkspacePanel DirEntry contract.
type WorkspaceDirEntry struct {
	Name    string
	IsDir   bool
	Symlink bool
}

// WorkspaceFileResult is the domain-level read-only file preview payload.
type WorkspaceFileResult struct {
	Path          string
	Filename      string
	Body          string
	Size          int64
	ModTime       time.Time
	Truncated     bool
	Binary        bool
	Kind          string
	Mime          string
	MediaBytes    []byte
	MediaTooLarge bool
	Err           string
}

// withinScope reports whether target is equal to or strictly inside root.
// Both paths are POSIX-cleaned and compared with a trailing separator to
// prevent sibling-prefix confusion (e.g. "/srvother" vs "/srv").
func withinScope(root, target string) bool {
	root = path.Clean(root)
	target = path.Clean(target)
	if !strings.HasPrefix(root, "/") || !strings.HasPrefix(target, "/") {
		return false
	}
	if root == "/" {
		return strings.HasPrefix(target, "/")
	}
	if target == root {
		return true
	}
	return strings.HasPrefix(target, root+"/")
}

// resolveWorkspacePath enforces the filebrowser ScopedFs boundary algorithm
// over SFTP:
//  1. Canonicalize workspace root via RealPath.
//  2. Lexically join and clean rel against realRoot, rejecting NUL bytes and
//     any lexical escape outside realRoot (with trailing-separator comparison).
//  3. Canonicalize the target via RealPath (evaluating symlinks on the remote
//     host) and re-check withinScope(realRoot, realTarget). Dangling symlinks
//     or symlink loops fail RealPath and are rejected.
func resolveWorkspacePath(ctx context.Context, fsys workspaceSFTP, workspace, rel string) (string, error) {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return "", os.ErrInvalid
	}
	if strings.ContainsRune(rel, 0) {
		return "", os.ErrInvalid
	}

	realRoot, err := fsys.RealPath(ctx, ws)
	if err != nil {
		return "", err
	}
	realRoot = path.Clean(realRoot)
	if !strings.HasPrefix(realRoot, "/") {
		return "", os.ErrInvalid
	}

	rel = strings.ReplaceAll(strings.TrimSpace(rel), "\\", "/")
	var lexical string
	if rel == "" || rel == "." {
		lexical = realRoot
	} else if strings.HasPrefix(rel, "/") {
		lexical = path.Clean(rel)
	} else {
		lexical = path.Clean(path.Join(realRoot, rel))
	}

	if !withinScope(realRoot, lexical) {
		return "", os.ErrPermission
	}

	realTarget, err := fsys.RealPath(ctx, lexical)
	if err != nil {
		return "", err
	}
	realTarget = path.Clean(realTarget)
	if !withinScope(realRoot, realTarget) {
		return "", os.ErrPermission
	}
	return realTarget, nil
}

// ResolveSymlinkChain follows a symlink chain using readlink up to
// maxSymlinkHops (255), resolving relative link targets against the real parent
// directory. Exposed for deterministic unit tests of dangling/looping links.
func ResolveSymlinkChain(start string, readlink func(p string) (string, bool, error)) (string, error) {
	cur := path.Clean(start)
	for hop := 0; hop <= maxSymlinkHops; hop++ {
		target, isLink, err := readlink(cur)
		if err != nil {
			return "", err
		}
		if !isLink {
			return cur, nil
		}
		if hop == maxSymlinkHops {
			return "", errors.New("too many levels of symbolic links")
		}
		if strings.HasPrefix(target, "/") {
			cur = path.Clean(target)
		} else {
			cur = path.Clean(path.Join(path.Dir(cur), target))
		}
	}
	return "", errors.New("too many levels of symbolic links")
}

func workspaceEntryRel(rel, name string) string {
	rel = strings.Trim(strings.ReplaceAll(rel, "\\", "/"), "/")
	if rel == "" || rel == "." {
		return name
	}
	return rel + "/" + name
}

func trimUTF8PartialSuffix(data []byte) []byte {
	if utf8.Valid(data) {
		return data
	}
	for i := len(data) - 1; i >= 0 && len(data)-i <= utf8.UTFMax; i-- {
		if !utf8.RuneStart(data[i]) {
			continue
		}
		if !utf8.Valid(data[:i]) || utf8.FullRune(data[i:]) {
			return data
		}
		return data[:i]
	}
	return data
}

// sftpOp runs fn with the host's shared SFTP handle through WithSFTP
// (tl2188): a server-side SFTP subsystem kill poisons the handle; the op
// layer rides out the forced reconnect and retries once before failing.
func (m *Manager) sftpOp(ctx context.Context, hostID string, fn func(fsys *sftpfs.FS) error) error {
	c, err := m.fs(ctx, hostID)
	if err != nil {
		return err
	}
	return c.WithSFTP(ctx, fn)
}

// ListWorkspaceDir lists one directory level inside a remote tab's workspace,
// applying the same panel skip rules and directory-first alphabetical ordering
// as the local WorkspacePanel.
//
// tl2188r3: a listing interrupted by cancel or deadline is delivered as a
// partial result (entries so far, nil error) instead of an error card — the
// transfer was already paid for; dropping the prefix was the shape behind the
// production "connection lost" error cards on the 74K-entry NAS directory.
// The observation line (remoteListObsLog) keeps the partial/large forms
// visible in desktop.log.
func (m *Manager) ListWorkspaceDir(ctx context.Context, hostID, workspace, rel string) ([]WorkspaceDirEntry, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, workspaceListTimeout)
	defer cancel()
	var entries []WorkspaceDirEntry
	err := m.sftpOp(ctx, hostID, func(fsys *sftpfs.FS) error {
		var lerr error
		entries, lerr = listWorkspaceDirWithFS(ctx, fsys, workspace, rel)
		return lerr
	})
	partial := errors.Is(err, sftpfs.ErrPartial)
	if err != nil && !partial {
		remoteFileOpLog("tab_list_dir", hostID, workspace+":"+rel, start, err)
		return nil, err
	}
	remoteListObsLog("tab_list_dir", hostID, workspace+":"+rel, start, len(entries), partial)
	return entries, nil
}

func listWorkspaceDirWithFS(ctx context.Context, fsys workspaceSFTP, workspace, rel string) ([]WorkspaceDirEntry, error) {
	dir, err := resolveWorkspacePath(ctx, fsys, workspace, rel)
	if err != nil {
		return nil, err
	}
	entries, err := fsys.List(ctx, dir)
	// tl2188r3: keep the received prefix on partial listings — skip rules and
	// ordering run on whatever arrived; the caller decides delivery via
	// errors.Is(err, sftpfs.ErrPartial).
	dirs := make([]WorkspaceDirEntry, 0, len(entries))
	files := make([]WorkspaceDirEntry, 0, len(entries))
	for _, e := range entries {
		name := e.Name
		if fileref.SkipEntryForPanel(workspaceEntryRel(rel, name), name, e.IsDir) {
			continue
		}
		item := WorkspaceDirEntry{Name: name, IsDir: e.IsDir, Symlink: e.Symlink}
		if e.IsDir {
			dirs = append(dirs, item)
		} else {
			files = append(files, item)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name) })
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i].Name) < strings.ToLower(files[j].Name) })
	return append(dirs, files...), err
}

// ReadWorkspaceFile reads a bounded, read-only preview of a file inside a
// remote tab's workspace. Text files go through the same BOM/fileenc/UTF-8
// truncation-trimming pipeline as local ReadFileForTab; supported media files
// are returned as bounded in-memory bytes for the short-lived media proxy.
func (m *Manager) ReadWorkspaceFile(
	ctx context.Context,
	hostID, workspace, rel string,
	previewLimit int64,
	mediaMaxBytes int64,
	mediaKindFn func(string) (string, string),
) WorkspaceFileResult {
	start := time.Now()
	ctx, cancel := context.WithTimeout(ctx, workspaceReadTimeout)
	defer cancel()
	var res WorkspaceFileResult
	err := m.sftpOp(ctx, hostID, func(fsys *sftpfs.FS) error {
		res = readWorkspaceFileWithFS(ctx, fsys, workspace, rel, previewLimit, mediaMaxBytes, mediaKindFn)
		if res.Err != "" {
			return errors.New(res.Err)
		}
		return nil
	})
	if err != nil {
		remoteFileOpLog("tab_read_file", hostID, workspace+":"+rel, start, err)
		return WorkspaceFileResult{Path: rel, Err: err.Error()}
	}
	return res
}

func readWorkspaceFileWithFS(
	ctx context.Context,
	fsys workspaceSFTP,
	workspace, rel string,
	previewLimit int64,
	mediaMaxBytes int64,
	mediaKindFn func(string) (string, string),
) WorkspaceFileResult {
	out := WorkspaceFileResult{Path: rel}
	if strings.TrimSpace(rel) == "" {
		out.Err = "invalid path"
		return out
	}
	absPath, err := resolveWorkspacePath(ctx, fsys, workspace, rel)
	if err != nil {
		if errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrInvalid) {
			out.Err = "invalid path"
		} else {
			out.Err = err.Error()
		}
		return out
	}
	st, err := fsys.Stat(ctx, absPath)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	if st.IsDir {
		out.Err = "path is a directory"
		return out
	}
	out.Size = st.Size
	out.Filename = path.Base(absPath)
	if st.ModTime > 0 {
		out.ModTime = time.Unix(st.ModTime, 0)
	}

	if mediaKindFn != nil {
		if kind, mimeType := mediaKindFn(absPath); kind != "" {
			out.Kind = kind
			out.Mime = mimeType
			if mediaMaxBytes <= 0 {
				mediaMaxBytes = DefaultRemoteMediaMaxBytes
			}
			if st.Size > mediaMaxBytes {
				out.MediaTooLarge = true
				return out
			}
			data, truncated, _, rerr := fsys.ReadFile(ctx, absPath, mediaMaxBytes)
			if rerr != nil {
				out.Err = rerr.Error()
				return out
			}
			if truncated {
				out.MediaTooLarge = true
				return out
			}
			out.MediaBytes = data
			return out
		}
	}

	data, truncated, _, err := fsys.ReadFile(ctx, absPath, previewLimit)
	if err != nil {
		out.Err = err.Error()
		return out
	}
	out.Truncated = truncated

	// Mirror local ReadFileForTab encoding pipeline (BOM -> NUL -> UTF-8 trim -> fileenc).
	bomKind := fileenc.DetectQuick(data)
	if bomKind != fileenc.UTF8 {
		enc, _ := fileenc.Detect(data)
		if enc == fileenc.LossyUTF8 {
			out.Binary = true
			return out
		}
		out.Body = string(fileenc.Decode(data, enc))
		return out
	}
	if bytes.Contains(data, []byte{0}) {
		out.Binary = true
		return out
	}
	if out.Truncated {
		data = trimUTF8PartialSuffix(data)
	}
	enc, _ := fileenc.Detect(data)
	if enc == fileenc.LossyUTF8 {
		out.Binary = true
		return out
	}
	out.Body = string(fileenc.Decode(data, enc))
	return out
}

// DownloadWorkspaceFile streams a remote workspace file to localPath after
// validating the workspace boundary.
func (m *Manager) DownloadWorkspaceFile(ctx context.Context, hostID, workspace, rel, localPath string) error {
	start := time.Now()
	if err := m.sftpOp(ctx, hostID, func(fsys *sftpfs.FS) error {
		return downloadWorkspaceFileWithFS(ctx, fsys, workspace, rel, localPath)
	}); err != nil {
		remoteFileOpLog("tab_download", hostID, workspace+":"+rel+" -> "+localPath, start, err)
		return err
	}
	return nil
}

func downloadWorkspaceFileWithFS(ctx context.Context, fsys workspaceSFTP, workspace, rel, localPath string) error {
	if strings.TrimSpace(rel) == "" || strings.TrimSpace(localPath) == "" {
		return os.ErrInvalid
	}
	absPath, err := resolveWorkspacePath(ctx, fsys, workspace, rel)
	if err != nil {
		return err
	}
	st, err := fsys.Stat(ctx, absPath)
	if err != nil {
		return err
	}
	if st.IsDir {
		return errors.New("path is a directory")
	}
	f, err := os.Create(localPath)
	if err != nil {
		return err
	}
	_, dlErr := fsys.Download(ctx, absPath, f)
	closeErr := f.Close()
	if dlErr != nil {
		_ = os.Remove(localPath)
		return dlErr
	}
	return closeErr
}
