package main

import (
	"os"
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"time"

	"reasonix/internal/config"
)

// Task 609: the effort read path (EffortForTab → effortForTabDirect →
// currentProviderEntryForTab) used to run a full config.LoadForRoot on every
// call. LoadForRoot is not a plain file read: it loads the credential store,
// resolves config access twice, runs the on-disk legacy-key migrations (which
// rewrite files when they fire), and merges user + project TOML. Task 421
// field telemetry measured the read at 431-1350ms normally with multi-second
// outliers whenever the disk or an antivirus scan was busy — which is exactly
// when a tab switch awaits the read, and why "effort read timed out" kept
// firing after task 148 covered only the switch path and task 421 only capped
// the read.
//
// cachedConfigForRoot gives those read paths an in-memory snapshot instead:
// the first call for a workspace root — or the first call after a tracked
// config file changes — pays one LoadForRoot, and every later call is a
// couple of os.Stat freshness checks. The tracked sources are the files an
// effort-relevant writer touches: the user config and the project
// reasonix.toml (applyConfigChange writes the former, project-owned skill
// edits the latter; both are where providers, default_model and
// provider_access live). What the loader reads beyond those — credential
// store, .env expansion, legacy fallback paths — is deliberately not tracked:
// the effort display derives from provider entries and capability tables,
// which those files do not move. LoadForRoot stays the loader, so the on-disk
// migration still runs (once per real change) instead of being skipped.
//
// The snapshot serves reads only. Every config write keeps going through
// applyConfigChange / LoadForEdit*, which reload from disk; the stamped
// mtime/size pair then invalidates the snapshot before the next read, so an
// effort or provider change shows up on the very next EffortForTab.

// configLoadForRoot is the snapshot's loader indirection: tests wrap it to
// count how often the read path really hits the disk (task 609 acceptance:
// zero full loads on warm reads).
var configLoadForRoot = config.LoadForRoot

// cachedConfigForRoot returns the config snapshot for root, reloading it when
// any tracked source changed since the cached load. Same-root callers
// serialize on the snapshot's own lock, so a slow load delays only that
// root's readers — and EffortForTab still bounds the wait with its timeout
// cap (task 421). Task 889 keeps it as the untimed wrapper for callers that
// only want the config.
func (a *App) cachedConfigForRoot(root string) (*config.Config, error) {
	cfg, _, err := a.cachedConfigForRootTimed(root, nil)
	return cfg, err
}

// cachedConfigForRootTimed is the task-889 instrumented form: same snapshot
// semantics plus the wait/stat/load timing for the effort-read breakdown and
// an optional mark callback announcing each sub-step to the tab's
// effort-read phase trail (nil for callers without a trail, e.g. tests and
// non-effort reads — a nil mark costs nothing).
func (a *App) cachedConfigForRootTimed(root string, mark func(segment string)) (*config.Config, appstate.SnapshotTiming, error) {
	key := filepath.Clean(root)
	a.cfgSnapshotsMu.Lock()
	if a.cfgSnapshots == nil {
		a.cfgSnapshots = make(map[string]*appstate.ConfigSnapshot)
	}
	snap := a.cfgSnapshots[key]
	if snap == nil {
		snap = &appstate.ConfigSnapshot{}
		a.cfgSnapshots[key] = snap
	}
	a.cfgSnapshotsMu.Unlock()
	return configSnapshotGetTimed(snap, root, mark)
}

// get serves the cached config while every tracked source fingerprint still
// matches, and reloads exactly once otherwise.
func configSnapshotGet(s *appstate.ConfigSnapshot, root string) (*config.Config, error) {
	cfg, _, err := configSnapshotGetTimed(s, root, nil)
	return cfg, err
}

// getTimed is the task-889 instrumented get: identical freshness/reload
// semantics, with the mutex-wait / fingerprint-stat / load durations split
// out (appstate.SnapshotTiming) and each sub-step announced through mark when the
// caller has one (the effort read's phase trail, so a 2s timeout can say
// snapshot.load instead of just snapshot).
func configSnapshotGetTimed(s *appstate.ConfigSnapshot, root string, mark func(segment string)) (*config.Config, appstate.SnapshotTiming, error) {
	var timing appstate.SnapshotTiming
	markSeg := func(segment string) {
		if mark != nil {
			mark(segment)
		}
	}
	waitStart := time.Now()
	s.Mu.Lock()
	defer s.Mu.Unlock()
	timing.Wait = time.Since(waitStart)
	markSeg("stat")
	statStart := time.Now()
	sources, stamps := configSnapshotSources(root)
	timing.Stat = time.Since(statStart)
	if s.Loaded && configStampsUnchanged(s.Sources, s.Stamps, sources, stamps) {
		return s.Cfg, timing, nil
	}
	markSeg("load")
	loadStart := time.Now()
	cfg, err := configLoadForRoot(root)
	timing.Load = time.Since(loadStart)
	if err != nil {
		// Preserve today's read-path behavior: surface the load error and
		// keep the stale stamps so the next read retries the reload.
		return nil, timing, err
	}
	s.Sources, s.Stamps, s.Cfg, s.Loaded = sources, stamps, cfg, true
	s.Reloads++
	return cfg, timing, nil
}

// cfgSnapshotReloadCount reports how many full loads the root's snapshot has
// performed (0 before the snapshot exists). Task 639: lets the effort read
// breakdown distinguish a warm snapshot hit from a load paid on this read.
func (a *App) cfgSnapshotReloadCount(root string) uint64 {
	a.cfgSnapshotsMu.Lock()
	snap := a.cfgSnapshots[filepath.Clean(root)]
	a.cfgSnapshotsMu.Unlock()
	if snap == nil {
		return 0
	}
	snap.Mu.Lock()
	defer snap.Mu.Unlock()
	return snap.Reloads
}

// configSnapshotSources mirrors loadForRoot's file selection for the sources
// that can move effort-relevant config, fingerprinting each one. Mirrors, not
// reuses: the config package keeps its path resolution unexported, and this
// list must stay limited to what a snapshot reader may wait on.
func configSnapshotSources(root string) ([]string, []appstate.ConfigFileStamp) {
	projectTOML := "reasonix.toml"
	if cleaned := filepath.Clean(root); cleaned != "" && cleaned != "." {
		projectTOML = filepath.Join(cleaned, "reasonix.toml")
	}
	paths := []string{config.UserConfigPath(), projectTOML}
	stamps := make([]appstate.ConfigFileStamp, len(paths))
	for i, path := range paths {
		stamps[i] = configFileStampOf(path)
	}
	return paths, stamps
}

func configFileStampOf(path string) appstate.ConfigFileStamp {
	info, err := os.Stat(path)
	if err != nil {
		return appstate.ConfigFileStamp{}
	}
	return appstate.ConfigFileStamp{Exists: true, Size: info.Size(), Mtime: info.ModTime()}
}

// sessionTranscriptStampOf fingerprints a session transcript file for the
// binding caches — existence only, deliberately not size/mtime (task 1161).
// A live session appends to its transcript constantly (every turn, every
// streamed event), so an mtime/size fingerprint here invalidated the
// session-binding memo and the task-691 resolve cache on EVERY read of an
// active tab — field evidence (desktop.log 2026-10-25 23:37-23:39):
// memo_hit=false with reconcile_walk_ms 8571-9767 on every switch-tab effort
// read, each blowing the 2s cap. The binding outcome never reads transcript
// content: sessionBindingInDir consults only the branch-meta sidecar, the
// project registries, and path existence, so an appended-to transcript
// cannot move a binding. The changes that CAN move one still register:
// a move/delete/rename flips the exists bit (and changes the memo key's
// sessionPath field outright), and the sidecar keeps its full mtime/size
// fingerprint (bindingRecordMeta), so topic renames and scope changes
// re-heal exactly as before.
func sessionTranscriptStampOf(path string) appstate.ConfigFileStamp {
	if _, err := os.Stat(path); err != nil {
		return appstate.ConfigFileStamp{}
	}
	return appstate.ConfigFileStamp{Exists: true}
}

func configStampsUnchanged(oldSources []string, oldStamps []appstate.ConfigFileStamp, sources []string, stamps []appstate.ConfigFileStamp) bool {
	if len(oldSources) != len(sources) || len(oldStamps) != len(stamps) {
		return false
	}
	for i := range sources {
		if oldSources[i] != sources[i] || oldStamps[i] != stamps[i] {
			return false
		}
	}
	return true
}
