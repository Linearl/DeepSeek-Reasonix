package desktopremote

// tl2167: the remote explorer family previously failed silently — desktop.log
// had zero hits for ReadDir / file read / write / delete failures, so a
// user-reported "加载失败: EOF" could not be traced. Every file-op failure
// lands one Warn line (op / host / path / elapsed_ms / error) in the default
// slog logger, which the desktop installs as the rolling desktop.log. Success
// paths stay silent: listings fire on every tree expansion and would flood
// the 4MB rolling file.

import (
	"log/slog"
	"time"
)

// remoteFileOpLog emits one structured failure line for a remote file
// operation. elapsed starts at the operation entry; call sites own the clock.
func remoteFileOpLog(op, hostID, path string, start time.Time, err error) {
	if err == nil {
		return
	}
	slog.Warn("remote: file op failed",
		"op", op,
		"host", hostID,
		"path", path,
		"elapsed_ms", time.Since(start).Milliseconds(),
		"error", err.Error(),
	)
}
