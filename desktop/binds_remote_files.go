package main

// binds_remote_files.go — remote 域绑定卷·远端文件操作与转发面（tl2012 E 批纯移动拆分，源 binds_remote.go）。
// 目录列举/分页、读写删改、下载、文件信息、路径名原语、转发 CRUD。
// 方法体逐字节搬运零变更。

// binds_remote.go — tl2065 binds 收拢卷3（remote 域）。
// 28 根文件 192 方法物理收拢：字节级 cut&paste，零行为变更。
// tl2066 E2-W1 兼容面：方法签名/接收者恒等，NewRegistry 装配面不受文件位置影响。
// 登记见 docs/reasonix/handoff/包143-交付-tl2065-20261207.md
// 来源 28 文件 / 192 方法，字节级搬运（cut&paste）。

import (
	"net/url"
	desktopremote "reasonix/desktop/internal/desktop/remote"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (a *App) ListRemoteDir(hostID, path string) ([]RemoteDirEntry, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return nil, err
	}
	return rt.ListDir(a.bootContext(), hostID, path)
}

// ListRemoteDirPage delivers one page of the paged listing (tl2188r5 S1
// 策略面): the explorer fetches caller-paced chunks (400/页，与前端
// tl2199r2 上屏块对齐) instead of one unbounded ReadDir — the UGREEN NAS
// kills the session 0.2-0.3s into a sustained READDIR burst on a 74K
// directory. Done=true means no further pages exist.
func (a *App) ListRemoteDirPage(hostID, path string) (RemoteDirPageView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteDirPageView{}, err
	}
	return rt.ListDirPage(a.bootContext(), hostID, path)
}

// CloseRemoteDirListing retires the per-dir listing handle when the explorer
// collapses the dir or navigates away (frees the server-side handle early
// instead of waiting for reconnect/GC).
func (a *App) CloseRemoteDirListing(hostID, path string) {
	rt, err := a.remoteRT()
	if err != nil {
		return
	}
	rt.CloseDirListing(hostID, path)
}

func (a *App) ReadRemoteFile(hostID, path string) (RemoteFilePreview, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteFilePreview{}, err
	}
	prev, err := rt.ReadFile(a.bootContext(), hostID, path)
	if err != nil {
		return prev, err
	}
	// tl2167 explorer media preview: swap the bounded in-memory bytes for a
	// tokenized media-proxy URL (same short-lived route as the tab path).
	if len(prev.MediaBytes) > 0 && prev.Kind != "" {
		name := filenameOfRemotePath(prev.Path)
		token := a.ensureMediaTokenStore().createMemory(prev.MediaBytes, name, prev.Mime, prev.Kind, time.Unix(prev.MtimeUnix, 0))
		prev.URL = "/__reasonix_workspace_media/" + token + "/" + url.PathEscape(name)
		prev.MediaBytes = nil
	}
	return prev, nil
}

// filenameOfRemotePath extracts the base name of a POSIX remote path.
func filenameOfRemotePath(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if idx := strings.LastIndex(p, "/"); idx >= 0 {
		return p[idx+1:]
	}
	return p
}

// DownloadRemoteFile opens a native Save dialog and streams one remote file
// to the chosen local path over SFTP (explorer "download to local",
// tl2167). Directories are rejected by the kernel — recursive folder
// download is a registered non-goal.
func (a *App) DownloadRemoteFile(hostID, remotePath string) (string, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return "", err
	}
	defaultName := filenameOfRemotePath(remotePath)
	if defaultName == "" || defaultName == "." || defaultName == "/" {
		defaultName = "download"
	}
	savePath, err := wailsruntime.SaveFileDialog(a.bootContext(), wailsruntime.SaveDialogOptions{
		Title:           "Save Remote File",
		DefaultFilename: defaultName,
	})
	if err != nil || strings.TrimSpace(savePath) == "" {
		return "", err
	}
	if err := rt.Download(a.bootContext(), hostID, remotePath, savePath); err != nil {
		return "", err
	}
	return savePath, nil
}

// RemoteFileInfo returns the explorer "file properties" payload (size,
// permission bits, modification time) for one remote path. tl2167.
func (a *App) RemoteFileInfo(hostID, remotePath string) (desktopremote.RemoteFileInfoView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return desktopremote.RemoteFileInfoView{}, err
	}
	return rt.StatPath(a.bootContext(), hostID, remotePath)
}

func (a *App) WriteRemoteFile(hostID, path, body string, expectMtimeUnix int64) (RemoteWriteResult, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteWriteResult{}, err
	}
	return rt.WriteFile(a.bootContext(), hostID, path, body, expectMtimeUnix)
}

func (a *App) MkdirRemote(hostID, path string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.Mkdir(a.bootContext(), hostID, path)
}

func (a *App) RenameRemotePath(hostID, oldPath, newPath string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.Rename(a.bootContext(), hostID, oldPath, newPath)
}

func (a *App) DeleteRemotePath(hostID, path string, recursive bool) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.Delete(a.bootContext(), hostID, path, recursive)
}

func (a *App) RemoteForwards(hostID string) ([]RemoteForwardView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return nil, err
	}
	return rt.Forwards(hostID), nil
}

func (a *App) AddRemoteForward(hostID string, in RemoteForwardInput) (RemoteForwardView, error) {
	rt, err := a.remoteRT()
	if err != nil {
		return RemoteForwardView{}, err
	}
	return rt.AddForward(hostID, in)
}

func (a *App) RemoveRemoteForward(hostID, forwardID string) error {
	rt, err := a.remoteRT()
	if err != nil {
		return err
	}
	return rt.RemoveForward(hostID, forwardID)
}
