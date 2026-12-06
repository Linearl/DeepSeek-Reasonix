package main

import (
	"path/filepath"
	"reasonix/desktop/internal/desktop/appstate"
	"runtime"
	"strings"
	"sync"

	"reasonix/internal/agent"
	"reasonix/internal/store"
)

// Task 691: resolveSessionBinding walked the full session-directory list on
// EVERY call — per-dir session path validation (Lstat + two EvalSymlinks
// directory walks per hit candidate) plus per-hit branch-meta sidecar reads
// and project-registry re-reads (legacyMigrationTargetForDir). Field
// telemetry (desktop.log 2026-10-09 20:43, 18:35) shows one tab switch firing
// 30-70 of these walks concurrently (scan_ms 100-170 each under disk
// pressure, 1.4s spikes when an antivirus scan was active) — the storm behind
// the "switch-tab:ancillary context" 0.9-2.0s leg and part of the meta leg.
// The task-639 memo only gated the effort read; every other reconcile caller
// paid the walk again.
//
// This cache memoizes the walk per session path. Freshness follows the
// task-609/639 stamp convention: an entry is served only while every input
// that can move the outcome still fingerprints unchanged —
//   - the project registry + organization sidecar (knownSessionDirs's dir
//     list, legacyMigrationTargetForDir's answers),
//   - the in-memory tab-derived directory set (open/detached tabs contribute
//     directories the registry does not know),
//   - the exact file paths whose existence/content decided the last walk
//     (candidate probes per directory, the matched session file, its
//     branch-meta sidecar).
// Any mismatch re-runs the walk once and re-stamps, so a session that moved,
// grew a sidecar, or changed project membership still heals on the next
// resolve. Concurrent callers of the same path join one walk (single flight)
// instead of stampeding — that is the storm half of the fix.
//
// Task 1161 refinement: the session-file probes (candidate + matched
// transcript) stamp existence-only (sessionTranscriptStampOf) — a live
// session appends to its transcript between resolves, and an mtime/size
// stamp there busted the entry on EVERY resolve of an active tab, which is
// what kept reconcile_walk_ms in the 8-12s range behind the 2026-10-25
// effort-read timeouts. Moves/deletes still flip the exists bit; the sidecar
// keeps its full fingerprint.
//
// Deliberately not tracked (same reasoning as task 609): directory mtimes,
// unrelated session files, and the branch-meta contents of candidate paths
// that never validated — none of them can move a resolved binding without
// also moving a stamped input.

// bindingResolveKey fingerprints every input behind one cached resolve. The
// stamps use the appstate.ConfigFileStamp (exists/size/mtime) convention from
// config_snapshot.go, so an absent file and a present file never compare
// equal.
type bindingResolveKey struct {
	projects appstate.ConfigFileStamp
	org      appstate.ConfigFileStamp
	tabDirs  string
}

// bindingFileStamp pins one file path the walk consulted to its then-current
// fingerprint. existsOnly marks transcript probes (task 1161): lookup must
// re-validate them against a fresh sessionTranscriptStampOf, not a full
// configFileStampOf — comparing an existence-only stamp against a full
// mtime/size stat would mismatch on every resolve and turn the cache into a
// per-call re-walk.
type bindingFileStamp struct {
	path       string
	stamp      appstate.ConfigFileStamp
	existsOnly bool
}

// bindingResolveEntry is the cached outcome of one walk plus the fingerprints
// that were true when it ran.
type bindingResolveEntry struct {
	key     bindingResolveKey
	ok      bool
	binding sessionBinding
	probed  []bindingFileStamp
}

// bindingResolveFlight is the single-flight slot concurrent callers join
// while one walk is running.
type bindingResolveFlight struct {
	done    chan struct{}
	binding sessionBinding
	ok      bool
}

// bindingResolveCache is the App-level memo. Its mutex is its own (never
// a.Mu): the warm path takes it for map access only, and walks run entirely
// outside it so one slow disk never blocks unrelated resolves.
type bindingResolveCache struct {
	mu       sync.Mutex
	entries  map[string]*bindingResolveEntry
	flights  map[string]*bindingResolveFlight
	walks    uint64
	walkHook func() // test-only, fires at the top of every real walk
}

// bindingResolveCacheCapacity bounds the memo. The working set is the number
// of distinct session paths the process resolves (open tabs, history panels,
// recovery flows) — tens, not thousands. On overflow the map resets: entries
// rebuild on the next resolve at one walk each, which is the pre-cache cost.
const bindingResolveCacheCapacity = 256

// bindingResolveKeyPath canonicalizes the map key: same file spelled with
// different separators or case (Windows) must share one entry.
func bindingResolveKeyPath(sessionPath string) string {
	path := filepath.Clean(sessionPath)
	if runtime.GOOS == "windows" {
		path = strings.ToLower(path)
	}
	return path
}















// bindingWalkProbe appends a probed path once.
func bindingWalkProbe(probed []bindingFileStamp, path string) []bindingFileStamp {
	for _, f := range probed {
		if sameDesktopPath(f.path, path) {
			return probed
		}
	}
	return append(probed, bindingFileStamp{path: filepath.Clean(path), stamp: configFileStampOf(path)})
}

// bindingWalkProbeTranscript is the transcript-file twin of bindingWalkProbe:
// same dedupe, existence-only stamp (sessionTranscriptStampOf). Task 1161:
// the walk probes the candidate transcript and the matched transcript per
// directory; a live session appends to its transcript between reads, so a
// full mtime/size stamp there busted the cache on EVERY resolve of an active
// tab and sent each one back into the full directory walk. Sidecar probes
// keep the full stamp (bindingRecordMeta below) — sidecar content is binding
// truth.
func bindingWalkProbeTranscript(probed []bindingFileStamp, path string) []bindingFileStamp {
	for _, f := range probed {
		if sameDesktopPath(f.path, path) {
			return probed
		}
	}
	return append(probed, bindingFileStamp{path: filepath.Clean(path), stamp: sessionTranscriptStampOf(path), existsOnly: true})
}

// bindingProbeCandidate reports the file validateSessionPath would Lstat for
// (dir, sessionPath) when its cheap pre-checks pass — the path whose
// existence decides this directory's answer. best effort: a false ok just
// means the directory rejects the path before any stat, nothing to record.
func bindingProbeCandidate(dir, sessionPath string) (string, bool) {
	sessionPath = strings.TrimSpace(sessionPath)
	if sessionPath == "" || dir == "" {
		return "", false
	}
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return "", false
	}
	path := sessionPath
	if !filepath.IsAbs(path) {
		path = filepath.Join(absDir, path)
	}
	absPath, err := filepath.Abs(path)
	if err != nil {
		return "", false
	}
	if !store.IsSessionTranscriptName(filepath.Base(absPath)) {
		return "", false
	}
	rel, err := filepath.Rel(absDir, absPath)
	if err != nil || rel == "." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || rel == ".." || filepath.IsAbs(rel) {
		return "", false
	}
	return absPath, true
}

// bindingRecordMeta stamps the branch-meta sidecar a resolved binding was
// read from, so a sidecar rewrite (topic rename, scope change) invalidates
// the entry. The sidecar keeps its full mtime/size fingerprint — unlike the
// transcript probes (task 1161), its content is binding truth.
func bindingRecordMeta(probed []bindingFileStamp, sessionFile string) []bindingFileStamp {
	if metaPath := agent.BranchMetaPath(sessionFile); metaPath != "" {
		probed = bindingWalkProbe(probed, metaPath)
	}
	return probed
}

// bindingResolveInDir is sessionBindingInDir with probe recording threaded
// through: the walk's outcome for this directory depends on the candidate
// file's fingerprint (validated or absent) and, on a hit, its sidecar.
func sessionBindingInDirTracked(dir, sessionPath string, record func(string)) (sessionBinding, bool) {
	if candidate, ok := bindingProbeCandidate(dir, sessionPath); ok {
		record(candidate)
	}
	binding, ok := sessionBindingInDir(dir, sessionPath)
	if ok {
		record(binding.Path)
	}
	return binding, ok
}
