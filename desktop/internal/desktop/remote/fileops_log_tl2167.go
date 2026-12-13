package desktopremote

// tl2167: the remote explorer family previously failed silently — desktop.log
// had zero hits for ReadDir / file read / write / delete failures, so a
// user-reported "加载失败: EOF" could not be traced. Every file-op failure
// lands one Warn line (op / host / path / elapsed_ms / error) in the default
// slog logger, which the desktop installs as the rolling desktop.log. Success
// paths stay silent: listings fire on every tree expansion and would flood
// the 4MB rolling file.
//
// tl2188r3 adds one gated observation face on the listing path: directory
// loads that are partial (interrupted by cancel/deadline, entries delivered
// anyway) or large (>= largeDirListObsThreshold entries) emit a single Info
// line with the entry count, elapsed time and partial form — the evidence
// base for tuning the list timeout against the real NAS (the tl2167 failure
// Warn only fires when the listing is dropped entirely, which tl2188r3 made
// the rare residual case, not the representative one).

import (
	"log/slog"
	"time"
)

// largeDirListObsThreshold gates the listing observation line: below it and
// complete, a listing is routine (fires on every tree expansion) and stays
// silent.
const largeDirListObsThreshold = 10000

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

// remoteListObsLog emits one Info line for a delivered directory listing when
// it is partial (interrupted) or large — the tl2188r3 observation face.
// Complete small listings stay silent (see the package comment).
func remoteListObsLog(op, hostID, path string, start time.Time, entries int, partial bool) {
	if !partial && entries < largeDirListObsThreshold {
		return
	}
	slog.Info("remote: dir listing delivered",
		"op", op,
		"host", hostID,
		"path", path,
		"entries", entries,
		"elapsed_ms", time.Since(start).Milliseconds(),
		"partial", partial,
	)
}
