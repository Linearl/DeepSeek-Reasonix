package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"reasonix/internal/fileutil"
	"reasonix/internal/store"
)

// sessionEventLogTailRepairMinAge keeps tail repair from truncating a line another
// writer is still appending: a torn tail is only cut once the log has been
// quiet for this long.
const sessionEventLogTailRepairMinAge = 2 * time.Second

type sessionEventLogHeader struct {
	generation   int64
	upgradedFrom int
}

// encodeSessionEventLogEntries serializes entries one per line, filling in the
// schema version and the default writer/timestamp.
func encodeSessionEventLogEntries(entries []sessionEventLogEntry, now time.Time) ([]byte, error) {
	var buf bytes.Buffer
	for i := range entries {
		e := &entries[i]
		e.SchemaVersion = sessionEventLogSchemaVersion
		if e.At.IsZero() {
			e.At = now
		}
		if e.Writer == "" {
			e.Writer = SessionWriterID()
		}
		b, err := json.Marshal(e)
		if err != nil {
			return nil, fmt.Errorf("encode session entry: %w", err)
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return buf.Bytes(), nil
}

// appendSessionEventLogEntries writes entries as one contiguous batch and returns
// the log size afterwards. Callers hold the session file lock: JSON lines
// exceed PIPE_BUF, so the flock, not O_APPEND, is what keeps two writers'
// batches from interleaving.
func appendSessionEventLogEntries(sessionPath string, entries []sessionEventLogEntry, sync bool) (int64, error) {
	path := store.SessionEventLog(sessionPath)
	if path == "" {
		return 0, fmt.Errorf("empty session event log path")
	}
	if len(entries) == 0 {
		info, err := os.Stat(path)
		if err != nil {
			return 0, err
		}
		return info.Size(), nil
	}
	fileutil.Crash("eventlog-append", path)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return 0, err
	}
	// tl 1172 L2: 归档态日志（明文缺失）先物化再追加——O_CREATE 直接追加会在
	// 明文缺失时另起空日志，把归档里的历史从读取视野里切断。保存路径的探针
	// 已先物化过，这里是追加原语的独立防线（一次 stat 短路）。
	if _, err := ensureSessionEventLogPlain(sessionPath); err != nil {
		return 0, err
	}
	data, err := encodeSessionEventLogEntries(entries, time.Now().UTC())
	if err != nil {
		return 0, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open session event log: %w", err)
	}
	if err := f.Chmod(0o600); err != nil {
		_ = f.Close()
		return 0, fmt.Errorf("protect session event log: %w", err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return 0, fmt.Errorf("append session entries: %w", err)
	}
	if sync {
		if err := f.Sync(); err != nil {
			_ = f.Close()
			return 0, err
		}
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return 0, err
	}
	return info.Size(), f.Close()
}

// readSessionEventLogHeader decodes the leading log entry without reading the rest
// of the file, so a writer can notice a rotation (new generation) cheaply.
func readSessionEventLogHeader(sessionPath string) (sessionEventLogHeader, bool, error) {
	path := store.SessionEventLog(sessionPath)
	if path == "" {
		return sessionEventLogHeader{}, false, nil
	}
	// tl2021 (CodeQL go/path-injection #348): sessionPath rides the remote
	// client-controlled session path, and this derived log path feeds
	// os.Open. DotDotCheck-shaped barrier (TaintedPathCustomizations.qll
	// DotDotCheck; same recipe as tl1999 #342). Behaviorally a no-op on real
	// paths (absolute, resolution-cleaned upstream); a traversal-shaped path
	// lands on the same ok=false outcome as the not-found branch below — the
	// guard only pins it earlier and keeps a ".."-keyed file from being read.
	if strings.Contains(path, "..") {
		return sessionEventLogHeader{}, false, nil
	}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return sessionEventLogHeader{}, false, nil
		}
		return sessionEventLogHeader{}, false, err
	}
	defer f.Close()
	var e sessionEventLogEntry
	if err := json.NewDecoder(io.LimitReader(f, sessionEventProbeMaxBytes)).Decode(&e); err != nil {
		return sessionEventLogHeader{}, false, nil
	}
	if e.SchemaVersion != sessionEventLogSchemaVersion || e.Type != sessionEventLogTypeLog {
		return sessionEventLogHeader{}, false, nil
	}
	return sessionEventLogHeader{generation: e.Generation, upgradedFrom: e.UpgradedFrom}, true, nil
}

// repairSchema2EventLogTail truncates a torn tail found by replay once the log has
// been quiet long enough that no writer can still be finishing that line. The
// discarded bytes go to the .damaged sidecar first. Callers hold the file lock.
func repairSchema2EventLogTail(sessionPath string, st *sessionEventLogState, now time.Time) (bool, error) {
	if st == nil || !st.damaged || st.lastGoodEnd >= st.size {
		return false, nil
	}
	path := store.SessionEventLog(sessionPath)
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if info.Size() != st.size || now.Sub(info.ModTime()) < sessionEventLogTailRepairMinAge {
		return false, nil
	}
	if preserveErr := preserveDamagedEventLogTail(sessionPath, path, st.lastGoodEnd, st.size); preserveErr != nil {
		slog.Warn("session: could not preserve damaged log tail; truncating anyway",
			"path", path, "from", st.lastGoodEnd, "size", st.size, "err", preserveErr)
	}
	if err := os.Truncate(path, st.lastGoodEnd); err != nil {
		return false, err
	}
	if st.lastGoodEnd > 0 {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return false, err
		}
		if _, err := f.Write([]byte{'\n'}); err != nil {
			_ = f.Close()
			return false, err
		}
		if err := f.Close(); err != nil {
			return false, err
		}
	}
	st.size = st.lastGoodEnd
	if st.lastGoodEnd > 0 {
		st.size++
	}
	st.damaged = false
	return true, nil
}
