package boot

import (
	"hash/fnv"
	"log/slog"
	"strconv"
	"time"

	"reasonix/internal/boottrace"
)

// The renderer reports actual commit/submit times, not IPC delivery time.
// Join the first few attempts in either arrival order without logging the
// submission ID (which embeds tab and runtime identities).
type firstMessageTiming struct {
	origin  int64
	source  string
	pending bool // original file line appended without interactive_ms
	marks   map[string]int64
	sends   map[uint32]int64
	queues  map[uint32]int64
}

func StartDesktopTiming() *boottrace.Clock {
	obs := BootTimelineObs
	clock := boottrace.Start(obs.startedAt, obs.noteQueued)
	obs.first = firstMessageTiming{origin: clock.StartMS, source: clock.Source}
	return clock
}

// The legacy wall starts at boot package init. interactive_ms and all
// boot_ms fields use the earliest evidenced origin, including launcher time.
func (f *firstMessageTiming) attrs() []any {
	if f.origin == 0 {
		return nil
	}
	out := []any{"origin", f.source, "origin_epoch_ms", f.origin}
	for _, key := range []string{"input_editable_ms", "send_capable_ms", "interactive_ms", "send_enabled_ms", "first_submit_ms", "first_queued_ms"} {
		if ms, ok := f.marks[key]; ok {
			out = append(out, key, ms)
		} else if key == "interactive_ms" {
			out = append(out, "interactive_pending", true)
		}
	}
	return out
}

func (obs *BootTimeline) noteFirstMessageLocked(a BootTimelineArrival, fields map[string]string) bool {
	var key string
	switch a.Kind {
	case "input_editable", "send_capable", "send_enabled":
		key = a.Kind + "_ms"
	case "composer_ready":
		key = "interactive_ms"
	case "composer_submit":
		key = "first_submit_ms"
	default:
		return false
	}
	f := &obs.first
	epoch, valid := rendererEventMillis(a, obs.startedAt.UnixMilli(), time.Now().UnixMilli())
	if f.origin == 0 || !valid {
		return true
	}
	ms := epoch - f.origin
	if f.marks == nil {
		f.marks = make(map[string]int64)
	}
	if key == "first_submit_ms" {
		hash, err := strconv.ParseUint(fields["key"], 10, 32)
		if err != nil {
			return true
		}
		if _, seen := f.marks[key]; !seen {
			f.marks[key] = ms
			slog.Info("boot: composer submit", key, ms)
		}
		f.join(uint32(hash), ms, false)
		return true
	}
	if _, seen := f.marks[key]; seen {
		return true
	}
	f.marks[key] = ms
	if key == "interactive_ms" {
		boottrace.MarkInteractive(epoch)
		attrs := f.attrs()
		if obs.emitted {
			attrs = append(attrs, "wall_ms", obs.wallMs, "summary_supplement", true)
		}
		slog.Info("boot: composer ready", attrs...)
	} else {
		slog.Info("boot: composer milestone", key, ms)
	}
	return true
}

func (obs *BootTimeline) noteQueued(id string, epochMs int64) {
	obs.mu.Lock()
	defer obs.mu.Unlock()
	f := &obs.first
	if _, done := f.marks["first_queued_ms"]; done || id == "" || f.origin == 0 || epochMs < f.origin {
		return
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	f.join(h.Sum32(), epochMs-f.origin, true)
}

func (f *firstMessageTiming) join(key uint32, ms int64, queued bool) {
	if _, done := f.marks["first_queued_ms"]; done {
		return
	}
	if f.sends == nil {
		f.sends, f.queues = make(map[uint32]int64), make(map[uint32]int64)
	}
	target := f.sends
	if queued {
		target = f.queues
	}
	if _, seen := target[key]; !seen && len(target) < 16 {
		target[key] = ms
	}
	start, sent := f.sends[key]
	end, accepted := f.queues[key]
	if !sent || !accepted || end < start {
		return
	}
	f.marks["first_queued_ms"] = end
	f.sends, f.queues = nil, nil
	attrs := []any{"first_queued_ms", end, "submit_ms", start, "submit_to_queue_ms", end - start}
	if ready, ok := f.marks["interactive_ms"]; ok && start >= ready {
		attrs = append(attrs, "ready_to_submit_ms", start-ready)
	}
	slog.Info("boot: first message queued", attrs...)
}

// WebView and Go can round the same instant to adjacent milliseconds.
// Cap a one-tick lead at receipt and reject larger clock discrepancies.
func rendererEventMillis(a BootTimelineArrival, startedMS, receivedMS int64) (int64, bool) {
	if !a.AtGoValid || a.AtMs < 0 || receivedMS < startedMS || a.EpochMs < startedMS || a.EpochMs > receivedMS+1 {
		return 0, false
	}
	return min(a.EpochMs, receivedMS), true
}
