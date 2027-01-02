package skill

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// One ordered queue per history, shared by rebuilt controllers. Jobs capture
// only metadata, never a skill body, context, tool result or error message.
type usageWrite struct {
	op      string
	at      int64
	apply   func(*sql.DB) error
	flushed chan struct{}
}

type usageWriter struct {
	dir   string
	queue chan usageWrite
	db    *sql.DB
}

const maxUsageBacklog = 1024

var usageWriters = struct {
	sync.Mutex
	active map[string]*usageWriter
	gaps   map[string]int64
}{active: make(map[string]*usageWriter), gaps: make(map[string]int64)}

var usageFailures atomic.Uint64

func (j *usageJournal) write(op string, fn func(*sql.DB) error) bool {
	event := usageWrite{op: op, at: j.now().UnixMilli(), apply: fn}
	usageWriters.Lock()
	defer usageWriters.Unlock()
	w := usageWriters.active[j.dir]
	if w == nil {
		// Reserve a barrier slot so shutdown can still drain a full queue.
		w = &usageWriter{dir: j.dir, queue: make(chan usageWrite, maxUsageBacklog+1)}
		usageWriters.active[j.dir] = w
		go w.run()
	}
	if len(w.queue) >= maxUsageBacklog {
		// The worker will persist the interruption on its next drain.
		usageWriters.gaps[j.dir] = max(usageWriters.gaps[j.dir], event.at)
		usageFailures.Add(1)
		return false
	}
	w.queue <- event
	return true
}

// FlushUsage is the shutdown barrier. Report reads use flushUsage directly
// so an abandoned read never invalidates otherwise complete history.
func FlushUsage(ctx context.Context, dir string) error {
	if dir == "" {
		return nil
	}
	path := filepath.Join(dir, "skill-usage")
	if err := flushUsage(ctx, path); err != nil {
		// The worker may never run again. Record this outside its queue.
		recordUsageGap(path, usageWrite{op: "shutdown", at: time.Now().UnixMilli()})
		return err
	}
	return nil
}

func flushUsage(ctx context.Context, dir string) error {
	usageWriters.Lock()
	w := usageWriters.active[dir]
	if w == nil {
		usageWriters.Unlock()
		return nil
	}
	done := make(chan struct{})
	select {
	case w.queue <- usageWrite{flushed: done}:
		usageWriters.Unlock()
	default:
		usageWriters.Unlock()
		return errors.New("skill usage backlog")
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (w *usageWriter) closeDB() {
	if w.db != nil {
		_ = w.db.Close()
		w.db = nil
	}
}

// Enqueue and removal use the same lock. Producers arriving while the DB
// closes either keep this writer alive or create the next one.
func (w *usageWriter) retireIfDrained() bool {
	w.closeDB()
	usageWriters.Lock()
	defer usageWriters.Unlock()
	if len(w.queue) > 0 {
		return false
	}
	delete(usageWriters.active, w.dir)
	return true
}

func (w *usageWriter) run() {
	idle := time.NewTimer(time.Second)
	defer idle.Stop()
	for {
		select {
		case ev := <-w.queue:
			if ev.flushed != nil {
				done := w.retireIfDrained()
				close(ev.flushed)
				if done {
					return
				}
			} else {
				w.execute(ev)
			}
			idle.Reset(time.Second)
		case <-idle.C:
			if w.retireIfDrained() {
				return
			}
		}
	}
}

func (w *usageWriter) execute(ev usageWrite) {
	ok := false
	defer func() {
		if recover() != nil || !ok {
			w.closeDB()
			recordUsageGap(w.dir, ev)
		}
	}()
	var err error
	if w.db == nil {
		// Only the enable job may create the initial file. Freeze the clock
		// before dispatch so an idle writer never observes a later timestamp.
		j := usageJournal{dir: w.dir, now: func() time.Time { return time.UnixMilli(ev.at) }}
		w.db, err = j.open(ev.op == "enable", false)
		if err != nil {
			return
		}
		at, err := usageGap(w.dir)
		if err != nil {
			return
		}
		if at != 0 {
			if err = w.persistGap(at); err != nil {
				return
			}
		}
	} else if at := pendingUsageGap(w.dir); at != 0 {
		if err = w.persistGap(at); err != nil {
			return
		}
	}
	ok = ev.apply(w.db) == nil
}

func pendingUsageGap(dir string) int64 {
	usageWriters.Lock()
	defer usageWriters.Unlock()
	return usageWriters.gaps[dir]
}

func usageGap(dir string) (int64, error) {
	dir = filepath.Clean(dir)
	// tl2076 form: usage dirs come from the stats dir and never carry ".." —
	// fail-closed on traversal shapes (CodeQL go/path-injection DotDotCheck barrier).
	if strings.Contains(dir, "..") {
		return 0, fmt.Errorf("usage gap: traversal in dir %q", dir)
	}
	at := pendingUsageGap(dir)
	for _, path := range []string{filepath.Join(dir, "gap"), dir + ".gap"} {
		info, err := os.Stat(path)
		if err == nil {
			at = max(at, info.ModTime().UnixMilli())
		} else if !os.IsNotExist(err) {
			return 0, err
		}
	}
	return at, nil
}

func (w *usageWriter) persistGap(at int64) error {
	if _, err := w.db.Exec("UPDATE meta SET gap=max(gap,?) WHERE gap<?", at, at); err != nil {
		return err
	}
	usageWriters.Lock()
	if usageWriters.gaps[w.dir] <= at {
		delete(usageWriters.gaps, w.dir)
	}
	usageWriters.Unlock()
	return nil
}

func recordUsageGap(dir string, ev usageWrite) {
	dir = filepath.Clean(dir)
	// tl2076 form: fail-closed on traversal shapes (CodeQL go/path-injection DotDotCheck barrier).
	if strings.Contains(dir, "..") {
		slog.Warn("skill usage: recording failed", "operation", ev.op, "failures", usageFailures.Add(1), "marker_saved", false)
		return
	}
	usageWriters.Lock()
	at := max(usageWriters.gaps[dir], ev.at)
	usageWriters.gaps[dir] = at
	usageWriters.Unlock()
	data := []byte(time.UnixMilli(at).UTC().Format(time.RFC3339Nano))
	err := os.WriteFile(filepath.Join(dir, "gap"), data, 0600)
	if err != nil {
		err = os.WriteFile(dir+".gap", data, 0600)
	}
	slog.Warn("skill usage: recording failed", "operation", ev.op, "failures", usageFailures.Add(1), "marker_saved", err == nil)
}
