package main

// tl2431: the "already analyzed" consumption record for pending crash
// reports. Analysis success records the identity in
// diagnostics/crash-analyzed.json; repeats log a notice (fork issue #132).

// 红线（non-goals）：标记是消费记录，不是现场。队列文件永不因分析而删除——
// 报告被多方读、分析失败时证据不可再生。

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"reasonix/internal/config"
	"reasonix/internal/fileutil"
)

const (
	crashAnalyzedFile    = "crash-analyzed.json"
	crashAnalyzedVersion = 1
	// Queue caps at 10 live files, but markers accumulate across queue churn
	// within the retention window; overflow evicts the OLDEST entries.
	maxCrashAnalyzed = 128
)

// crashAnalyzedList mirrors the upload-ledger shape: version + key→timestamp.
// Entries age out on pendingCrashRetention (14 days) — a marker never
// outlives its evidence.
type crashAnalyzedList struct {
	Version int               `json:"version"`
	Entries map[string]string `json:"entries"`
}

func crashAnalyzedPath() string {
	return filepath.Join(config.MemoryUserDir(), "diagnostics", crashAnalyzedFile)
}

// crashAnalyzedKey is the repeat-analysis identity: eventId first (the
// analysisReplay payload keeps the ORIGINAL id, issue #45), dedupKey as the
// fallback. Frontend mirror = pendingCrashEntry.ts pendingCrashAnalyzedKey.
func crashAnalyzedKey(r crashReport) string {
	if key := strings.TrimSpace(r.EventID); key != "" {
		return key
	}
	return strings.TrimSpace(r.DedupKey)
}

// loadCrashAnalyzed reads the list and drops entries past the retention
// window. Failure direction (tl2431 对偶): missing or corrupt fails OPEN —
// unanalyzed treatment, entry stays usable; corrupt additionally warns.
func loadCrashAnalyzed(path string, now time.Time) crashAnalyzedList {
	list := crashAnalyzedList{Version: crashAnalyzedVersion, Entries: map[string]string{}}
	body, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			slog.Warn("crash-analysis: analyzed list unreadable; treating every report as unanalyzed",
				"path", filepath.Base(path), "err", err)
		}
		return list
	}
	if json.Unmarshal(body, &list) != nil || list.Version != crashAnalyzedVersion || list.Entries == nil {
		slog.Warn("crash-analysis: analyzed list unreadable; treating every report as unanalyzed",
			"path", filepath.Base(path))
		return crashAnalyzedList{Version: crashAnalyzedVersion, Entries: map[string]string{}}
	}
	cutoff := now.Add(-pendingCrashRetention)
	for key, value := range list.Entries {
		at, parseErr := time.Parse(time.RFC3339Nano, value)
		if parseErr != nil || at.Before(cutoff) {
			delete(list.Entries, key)
		}
	}
	return list
}

// saveCrashAnalyzed persists the list atomically, evicting the oldest entries
// past the cap (timestamp-descending, upload-ledger policy).
func saveCrashAnalyzed(path string, list crashAnalyzedList) error {
	if len(list.Entries) > maxCrashAnalyzed {
		type row struct{ key, at string }
		rows := make([]row, 0, len(list.Entries))
		for key, at := range list.Entries {
			rows = append(rows, row{key: key, at: at})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].at > rows[j].at })
		for _, item := range rows[maxCrashAnalyzed:] {
			delete(list.Entries, item.key)
		}
	}
	body, err := json.Marshal(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return fileutil.AtomicWriteFile(path, body, 0o600)
}

// recordCrashAnalyzed marks one report as successfully submitted for
// analysis; earlier failures return first, so failure never writes. Under
// pendingCrashMu so a concurrent 「清空」 wipe cannot interleave.
func recordCrashAnalyzed(r crashReport) {
	key := crashAnalyzedKey(r)
	if key == "" {
		return
	}
	path := crashAnalyzedPath()
	now := time.Now()
	pendingCrashMu.Lock()
	list := loadCrashAnalyzed(path, now)
	list.Entries[key] = now.UTC().Format(time.RFC3339Nano)
	err := saveCrashAnalyzed(path, list)
	pendingCrashMu.Unlock()
	// Best-effort: a write failure only costs the next run its repeat notice
	// (noisy, never lossy — watermark direction); the analysis keeps running.
	if err != nil {
		slog.Warn("crash-analysis: analyzed list write failed (a repeat run of this report will not be flagged)",
			"eventId", key, "err", err)
	}
}

// crashAnalysisRepeatNotice logs the repeat-analysis marker when the report
// about to be analyzed is already consumed. Advisory only — re-analysis
// stays allowed; the line makes「同一事故被分析多次」attributable.
func crashAnalysisRepeatNotice(r crashReport) {
	key := crashAnalyzedKey(r)
	if key == "" {
		return
	}
	list := loadCrashAnalyzed(crashAnalyzedPath(), time.Now())
	priorAt, seen := list.Entries[key]
	if !seen {
		return
	}
	slog.Info("crash-analysis: repeat analysis", "eventId", key, "kind", r.Kind, "priorAt", priorAt)
}

// crashAnalyzedKeys returns the live (post-age-out) marker keys for the
// frontend membership check: the banner paints the「已分析 · 再次分析」face
// when the newest payload's key is in this list.
func crashAnalyzedKeys() []string {
	list := loadCrashAnalyzed(crashAnalyzedPath(), time.Now())
	keys := make([]string, 0, len(list.Entries))
	for key := range list.Entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
