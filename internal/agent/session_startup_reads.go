package agent

import (
	"context"
	"fmt"
	"hash/maphash"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"reasonix/internal/boottrace"
	"reasonix/internal/store"
)

// StartupReads belongs to one synchronous caller/loop, never a global
// before/after counter. Concurrent batches cannot charge one another. A nil
// receiver keeps the normal load path, including locks and cache decisions.
type StartupReads struct {
	callpoint                        string
	start                            time.Time
	loads                            int
	loadTime                         time.Duration
	lockWait                         time.Duration
	files                            int
	replays                          int
	checkpoint, full, tail, logSizes int64
	indexed, scan, rescue            int64
	memoryHits, cursorHits           int
	extraReplays                     []any
}

func BeginStartupReads(callpoint string) *StartupReads {
	now := time.Now()
	if !boottrace.SampleStage(now, callpoint) {
		return nil
	}
	return &StartupReads{callpoint: callpoint, start: now}
}

func (b *StartupReads) Finish() {
	if b == nil {
		return
	}
	end := time.Now()
	slog.Info("boot: session reads", b.attrs(end)...)
}

func (b *StartupReads) attrs(end time.Time) []any {
	attrs := []any{
		"callpoint", b.callpoint, "start_boot_ms", boottrace.At(b.start), "boot_ms", boottrace.At(end),
		"elapsed_ms", end.Sub(b.start).Milliseconds(), "loads", b.loads,
		"load_sum_ms", b.loadTime.Milliseconds(), "lock_wait_ms", b.lockWait.Milliseconds(),
		"replays", b.replays, "memory_hits", b.memoryHits, "cursor_hits", b.cursorHits, "log_size_sum_bytes", b.logSizes,
		"byte_scope", "instrumented_body_streams", "body_streams", b.files,
		"body_read_bytes", b.checkpoint + b.full + b.tail + b.indexed + b.scan + b.rescue,
		"checkpoint_read_bytes", b.checkpoint, "full_replay_bytes", b.full, "tail_replay_bytes", b.tail,
		"indexed_read_bytes", b.indexed, "scan_read_bytes", b.scan, "rescue_read_bytes", b.rescue,
	}
	return append(attrs, b.extraReplays...)
}

type startupReadsKey struct{}

func (b *StartupReads) readContext() context.Context {
	ctx := context.Background()
	if b == nil {
		return ctx
	}
	return context.WithValue(ctx, startupReadsKey{}, b)
}

func startupReads(ctx context.Context) *StartupReads {
	if ctx == nil {
		return nil
	}
	b, _ := ctx.Value(startupReadsKey{}).(*StartupReads)
	return b
}

func readReplayRescue(ctx context.Context, r io.ReaderAt, buf []byte, offset int64) error {
	n, err := r.ReadAt(buf, offset)
	if b := startupReads(ctx); b != nil && n > 0 {
		b.files++
		b.rescue += int64(n)
	}
	return err
}

func limitedReplayReader(ctx context.Context, r io.Reader, maxBytes, from int64) *io.LimitedReader {
	limited := &io.LimitedReader{R: &contextReader{ctx: ctx, reader: r}, N: maxBytes + 1 - from}
	if b := startupReads(ctx); b != nil {
		bytes := &b.full
		if from > 0 {
			bytes = &b.tail
		}
		limited.R = &startupDecoderReader{Reader: limited.R, batch: b, bytes: bytes}
	}
	return limited
}

// Only count bytes returned by instrumented body readers, including retries
// and partial reads. Excludes probes, index/sidecar I/O, refreshes, archives
// and physical disk traffic. files counts nonempty streams, including repeats.
type startupDecoderReader struct {
	io.Reader
	batch *StartupReads
	bytes *int64
	read  bool
}

func (r *startupDecoderReader) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.count(n)
	return n, err
}

func (r *startupDecoderReader) count(n int) {
	if n > 0 && !r.read {
		r.batch.files++
		r.read = true
	}
	*r.bytes += int64(n)
}

type startupIndexedReader struct {
	io.ReaderAt
	counter startupDecoderReader
}

// IndexedReader counts both contiguous ReadAt and oversized section reads.
func (b *StartupReads) IndexedReader(r io.ReaderAt) io.ReaderAt {
	if b == nil {
		return r
	}
	return &startupIndexedReader{r, startupDecoderReader{batch: b, bytes: &b.indexed}}
}

func (r *startupIndexedReader) ReadAt(p []byte, off int64) (int, error) {
	n, err := r.ReaderAt.ReadAt(p, off)
	r.counter.count(n)
	return n, err
}

var startupPathSeed = maphash.MakeSeed()
var startupRestored atomic.Pointer[map[uint64]bool]

// Reuse the deduplicated local tab keys at restore. No additional path
// resolution, no retained paths, no claim about live tab state after that.
func NoteStartupRestoredSessions(canonicalPaths map[string]bool) {
	keys := make(map[uint64]bool, len(canonicalPaths))
	for path := range canonicalPaths {
		keys[maphash.String(startupPathSeed, store.SessionEventLog(path))] = true
	}
	startupRestored.Store(&keys)
}

func (b *StartupReads) noteReplay(obs sessionReplayCacheLoadObs) {
	if b == nil {
		return
	}
	b.logSizes += obs.logBytes
	b.replays++
	layer := "miss"
	switch {
	case obs.reason == replayLoadHit && obs.detail == "cursor_disk":
		b.cursorHits++
		layer = "cursor_disk"
	case obs.reason == replayLoadHit || obs.reason == replayLoadResumed:
		b.memoryHits++
		layer = "memory"
	case obs.reason == "":
		layer = "bypass"
	}
	// A per-process key links repeated reads without publishing a path.
	// No additional Stat or file read for telemetry.
	if obs.canonicalKey == "" || (b.replays > 32 && (b.callpoint != "session_health" || b.replays > 40)) {
		return
	}
	key := maphash.String(startupPathSeed, obs.canonicalKey)
	var open any = "unknown"
	if restored := startupRestored.Load(); restored != nil {
		open = (*restored)[key]
	}
	fields := []any{"session_key", key, "open_at_restore", open, "cache", layer,
		"log_size_bytes", obs.logBytes, "log_mtime_ns", obs.logModNS,
		"elapsed_ms", time.Since(obs.start).Milliseconds(), "boot_ms", boottrace.At(time.Now())}
	if b.replays <= 32 {
		slog.Info("boot: session replay", append([]any{"callpoint", b.callpoint}, fields...)...)
	} else {
		// Keep the 32-line cap even on a full 40-session health scan.
		b.extraReplays = append(b.extraReplays, slog.Group(fmt.Sprintf("replay_%d", b.replays), fields...))
	}
}
