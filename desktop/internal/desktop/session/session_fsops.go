package session

// session_fsops.go — 会话域文件搬运原语与子代理工件族（tl2011 D 批纯移动拆分，源 sessions.go）。
// MovePathIfExists/CopyAndRemove/CopyPath/CopyDir/CopyFile/CopySymlink、TrashSubagentArtifacts/CheckRestore/Restore。
// 逐字节搬运零变更；分层归属=域服务。

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

func MovePathIfExists(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	if _, err := os.Lstat(src); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	// Try os.Rename first — it's atomic and fast when it works.
	if err := os.Rename(src, dst); err == nil {
		return nil
	} else if sourcePathMissing(src) {
		return nil
	} else if !isRenameCrossDeviceOrBusy(err) {
		return err
	}
	// Fallback: copy then remove. This handles cross-device moves and the
	// Windows case where a directory rename fails because a handle is briefly
	// held open (e.g. antivirus scan, indexing, or a just-closed file).
	return CopyAndRemove(src, dst)
}

// isRenameCrossDeviceOrBusy reports whether err is a cross-device rename or
// a "file busy" error that a copy+remove fallback can recover from.
func isRenameCrossDeviceOrBusy(err error) bool {
	if err == nil {
		return false
	}
	// Cross-device link.
	le := &os.LinkError{}
	if errors.As(err, &le) {
		if errors.Is(le.Err, syscall.EXDEV) {
			return true
		}
		// Windows: "The process cannot access the file because it is being used by another process."
		var errno syscall.Errno
		if errors.As(le.Err, &errno) {
			return errno == 32 // ERROR_SHARING_VIOLATION
		}
	}
	return false
}

func sourcePathMissing(src string) bool {
	// tl2296 path-injection barrier: missing = skip the move (conservative).
	if strings.Contains(src, "..") {
		return true
	}
	if strings.TrimSpace(src) == "" {
		return true
	}
	_, err := os.Lstat(src)
	return os.IsNotExist(err)
}

// CopyPathFn is a seam for tests to simulate a source vanishing mid-copy.
var CopyPathFn = CopyPath

// CopyAndRemove recursively copies src to dst, then removes src. Used as a
// fallback when os.Rename fails (cross-device or Windows file-lock races).
func CopyAndRemove(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	if err := CopyPathFn(src, dst); err != nil {
		if sourcePathMissing(src) {
			// The source vanished mid-copy; drop the partial destination so
			// the trash never keeps a truncated artifact that a later restore
			// would resurrect as a corrupted transcript.
			_ = os.RemoveAll(dst)
			return nil
		}
		return err
	}
	// On Windows, wait briefly for any file handle release.
	time.Sleep(10 * time.Millisecond)
	return os.RemoveAll(src)
}

func CopyPath(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	info, err := os.Lstat(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	mode := info.Mode()
	switch {
	case mode&os.ModeSymlink != 0:
		return CopySymlink(src, dst)
	case mode.IsDir():
		return CopyDir(src, dst, mode.Perm())
	case mode.IsRegular():
		return CopyFile(src, dst, mode.Perm())
	default:
		return fmt.Errorf("unsupported file type in rename fallback: %s", src)
	}
}

func CopyDir(src, dst string, mode os.FileMode) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	if err := os.MkdirAll(dst, mode); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		if os.IsNotExist(err) {
			_ = os.RemoveAll(dst)
			return nil
		}
		return err
	}
	for _, e := range entries {
		srcPath := filepath.Join(src, e.Name())
		dstPath := filepath.Join(dst, e.Name())
		if err := CopyPath(srcPath, dstPath); err != nil {
			return err
		}
	}
	return nil
}

func CopyFile(src, dst string, mode os.FileMode) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	// Open source file.
	in, err := os.Open(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	// Create destination file.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, mode)
	if err != nil {
		in.Close()
		return err
	}
	// Copy content.
	_, err = io.Copy(out, in)
	// Close both files before any removal.
	closeErr := out.Close()
	in.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return nil
}

func CopySymlink(src, dst string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(src, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", src)
	}
	if strings.Contains(dst, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dst)
	}
	target, err := os.Readlink(src)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.Symlink(target, dst)
}

func TrashSubagentArtifacts(dir, sessionPath, itemDir string, report *agent.TrashMoveReport) error {
	artifacts, err := agent.ListSubagentsByParent(dir, agent.BranchID(sessionPath))
	if err != nil {
		return err
	}
	trashSubagentDir := filepath.Join(itemDir, "subagents")
	for _, artifact := range artifacts {
		stem := strings.TrimSuffix(filepath.Base(artifact.SessionPath), store.SessionTranscriptSuffix)
		paths := []string{artifact.SessionPath, artifact.MetaPath}
		paths = append(paths, store.SessionSidecarFiles(artifact.SessionPath)...)
		for _, src := range paths {
			if strings.TrimSpace(src) == "" {
				continue
			}
			if _, err := agent.MoveTrashArtifactTo(src, filepath.Join(trashSubagentDir, filepath.Base(src)), stem, report); err != nil {
				return err
			}
		}
	}
	return nil
}

func CheckRestoreSubagentConflicts(dir, itemDir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	trashSubagentDir := filepath.Join(itemDir, "subagents")
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(trashSubagentDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", trashSubagentDir)
	}
	entries, err := os.ReadDir(trashSubagentDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		target := filepath.Join(dir, "subagents", entry.Name())
		// tl2296 path-injection barrier: guard the exact sink-reaching variable.
		if strings.Contains(target, "..") {
			return err
		}
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("subagent artifact already exists: %s", entry.Name())
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func RestoreSubagentArtifacts(dir, itemDir string) error {
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(dir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", dir)
	}
	if strings.Contains(itemDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", itemDir)
	}
	trashSubagentDir := filepath.Join(itemDir, "subagents")
	// tl2296 path-injection barrier: session paths never contain ".." (tl1681 semantics); fail closed.
	if strings.Contains(trashSubagentDir, "..") {
		return fmt.Errorf("invalid path %q: traversal not allowed", trashSubagentDir)
	}
	entries, err := os.ReadDir(trashSubagentDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := MovePathIfExists(filepath.Join(trashSubagentDir, entry.Name()), filepath.Join(dir, "subagents", entry.Name())); err != nil {
			return err
		}
	}
	return nil
}
