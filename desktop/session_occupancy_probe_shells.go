package main

// session_occupancy_probe_shells.go — tl1367 绑定壳（tl2011 波2 S3b：实现迁包）。
import "reasonix/desktop/internal/desktop/session"

// SessionOccupancyInfo is the preflight answer for one session. PID/Name/Path
// identify the holder PROCESS (the image path is the program on disk, not a
// session path); Detail carries the same English sentence the refusal would
// render, so an older frontend can fall back to it unchanged.
type SessionOccupancyInfo = session.SessionOccupancyInfo

// ProbeSessionOccupancy reports whether sessionPath's lease would refuse a
// destructive operation right now, and the holder identity when it would.
// Unknown/empty paths answer not-busy: there is nothing to warn about.
func (a *App) ProbeSessionOccupancy(sessionPath string) SessionOccupancyInfo {
	return session.ProbeSessionOccupancy(sessionPath)
}
