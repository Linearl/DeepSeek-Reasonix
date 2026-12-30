package boot

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reasonix/internal/event"
	"reasonix/internal/iostate"
	"reasonix/internal/turnevent"
)

// These producers live in separate modules. Check the actual calls, not
// comments or the existence of the consumer that our timing tests exercise.
func TestTL2598ProducerWiring(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	for _, pin := range []struct{ path, fn, call, arg string }{
		{"internal/desktoplauncher/launcher.go", "Run", "LauncherStamp", ""},
		{"desktop/main.go", "main", "StartDesktopTiming", ""},
		{"desktop/tab_timing.go", "ReportFrontendLog", "BootTimelineNoteFrontendEvent", ""},
		{"desktop/internal/desktop/effort/fetch.go", "Warmup", "Info", "boot_ms"},
		{"internal/control/controller.go", "Resume", "record", "state_restore"},
		{"internal/control/resume_timing.go", "finish", "Info", "state_restore_boot_ms"},
		{"internal/control/resume_timing.go", "finish", "SampleStage", "controller_resume"},
		{"internal/agent/session_startup_reads.go", "BeginStartupReads", "SampleStage", ""},
		{"desktop/session_lease_reconcile.go", "dedupeRestoredTabEntries", "NoteStartupRestoredSessions", ""},
		{"desktop/history_slice.go", "readSessionMessagesAtOffsets", "IndexedReader", ""},
		{"desktop/binds_history.go", "coldHistorySliceRead", "ScanSessionDisplayIndex", ""},
		{"desktop/internal/desktop/boot/first_message.go", "noteFirstMessageLocked", "MarkInteractive", ""},
		{"desktop/binds_session_recovery.go", "scanRecentSessionHealth", "BeginStartupReads", "session_health"},
		{"desktop/memory_suggestions.go", "loadSuggestionSessions", "BeginStartupReads", "memory_suggestions"},
		{"desktop/history_idle_prefetch.go", "historyIdlePrefetchRound", "BeginStartupReads", "history_idle_prefetch"},
		{"desktop/binds_history.go", "HistorySliceForTab", "BeginStartupReads", "history_slice"},
		{"internal/historycatalog/catalog.go", "reconcileRoot", "BeginStartupReads", "history_index_reconcile"},
		{"desktop/tabs.go", "loadPinnedTabSessionWithPreloadAndMigrationFallback", "BeginStartupReads", "resume_pinned"},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(root, pin.path), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Name.Name != pin.fn {
				continue
			}
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != pin.call {
					return true
				}
				if pin.arg == "" {
					found = true
				}
				for _, arg := range call.Args {
					if lit, ok := arg.(*ast.BasicLit); ok && lit.Value == fmt.Sprintf("%q", pin.arg) {
						found = true
					}
				}
				return true
			})
		}
		if !found {
			t.Errorf("%s: %s missing %s(%q)", pin.path, pin.fn, pin.call, pin.arg)
		}
	}
}

func TestTL2598ComposerBeforeAndAfterSummary(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("late=%v", late), func(t *testing.T) {
			obs := replaceBootTimeline(t)
			obs.startedAt = time.UnixMilli(1100)
			obs.first = firstMessageTiming{origin: 1000, source: "launcher_process"}
			var log bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
			t.Cleanup(func() { slog.SetDefault(prev) })
			for _, detail := range []string{
				"kind=hydrate atMs=10 epochMs=1150", "kind=input_editable atMs=20 epochMs=1200",
				"kind=send_capable atMs=30 epochMs=1210", "kind=composer_ready atMs=1",
				"kind=composer_ready atMs=1 epochMs=1099",
			} {
				BootTimelineNoteFrontendEvent(detail)
			}
			if _, ok := obs.first.marks["interactive_ms"]; ok {
				t.Fatal("input, hydrate or malformed timing forged interactive readiness")
			}
			if late {
				obs.emitted, obs.wallMs = true, 200
			}
			BootTimelineNoteFrontendEvent("kind=composer_ready atMs=80 epochMs=1520")
			BootTimelineNoteFrontendEvent("kind=composer_ready atMs=90 epochMs=1600")
			BootTimelineNoteFrontendEvent("kind=send_enabled atMs=100 epochMs=1700")
			line := renderStartupMetricsLineLocked(obs, "test")
			for _, want := range []string{"origin_to_boot_init_ms=100", "input_editable_ms=200", "send_capable_ms=210",
				"interactive_ms=520", "send_enabled_ms=700", "wall_ms="} {
				if !strings.Contains(line, want) {
					t.Fatalf("missing %s in %s", want, line)
				}
			}
			if strings.Count(log.String(), "boot: composer ready") != 1 ||
				late && (!strings.Contains(log.String(), "wall_ms=200") || !strings.Contains(log.String(), "interactive_ms=520")) {
				t.Fatalf("missing or duplicate INFO supplement: %s", log.String())
			}
		})
	}
}

func TestTL2598StartupMetricsFile(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprintf("late=%v", late), func(t *testing.T) {
			t.Chdir(t.TempDir())
			iostate.SetStatePath(filepath.Join(t.TempDir(), "missing.json"))
			t.Cleanup(func() { iostate.SetStatePath("") })
			obs := replaceBootTimeline(t)
			obs.startedAt = time.Now().Add(-time.Second)
			origin := obs.startedAt.UnixMilli() - 100
			obs.first = firstMessageTiming{origin: origin, source: "launcher_process"}
			read := func() string {
				t.Helper()
				data, err := os.ReadFile(startupMetricsPath())
				if err != nil {
					t.Fatal(err)
				}
				return string(data)
			}
			ready := func() int64 {
				now := time.Now().UnixMilli()
				BootTimelineNoteFrontendEvent(fmt.Sprintf("kind=composer_ready atMs=1 epochMs=%d", now))
				return now - origin
			}
			var ms int64
			if !late {
				ms = ready()
			}
			if !BootTimelineEmitSummary("test") {
				t.Fatal("missing original summary")
			}
			initial := read()
			if !strings.HasPrefix(initial, "[startup] ") || strings.Contains(initial, "interactive_pending=true") != late {
				t.Fatalf("wrong original summary: %s", initial)
			}
			if late {
				ms = ready()
			}
			ready()
			BootTimelineEmitSummary("duplicate")
			final := read()
			lines := strings.Split(strings.TrimSpace(final), "\n")
			if !strings.HasPrefix(final, initial) || strings.Count(final, "pid=") != 1 ||
				(!late && len(lines) != 1) || (late && (len(lines) != 2 || !strings.HasPrefix(lines[1], "[startup-interactive] "))) {
				t.Fatalf("lost or duplicated startup record: %s", final)
			}
			first, last := parseKeyValueFields(lines[0]), parseKeyValueFields(lines[len(lines)-1])
			if last["interactive_ms"] != fmt.Sprint(ms) || last["wall_ms"] != fmt.Sprint(obs.wallMs) ||
				last["wall_ms"] != first["wall_ms"] || last["origin_epoch_ms"] != fmt.Sprint(origin) ||
				last["origin_epoch_ms"] != first["origin_epoch_ms"] || (late && last["process_id"] != first["pid"]) {
				t.Fatalf("missing or mismatched final reading: %s", final)
			}
		})
	}
}

func TestTL2598LedgerQueueRequiresMatchingComposer(t *testing.T) {
	obs := replaceBootTimeline(t)
	clock := StartDesktopTiming()
	ledger, err := turnevent.Open(filepath.Join(t.TempDir(), "session.jsonl"), "test")
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	// Known FNV-1a vector for "hello", shared with the renderer test.
	emit := func(key uint32) {
		BootTimelineNoteFrontendEvent(fmt.Sprintf("kind=composer_submit atMs=1 epochMs=%d key=%d", time.Now().UnixMilli(), key))
	}
	emit(42) // refused/unrelated attempt
	ledger.SetRoutingMetadata("epoch", "hello")
	if _, err := ledger.Begin(); err != nil {
		t.Fatal(err)
	}
	emit(0x4f9f2cab)
	if _, ok := obs.first.marks["first_queued_ms"]; ok {
		t.Fatal("Begin is not an appended queue record")
	}
	before := time.Now().UnixMilli() - clock.StartMS
	if _, ok, err := ledger.Append(event.Event{Kind: event.TurnStatusChanged, Status: event.TurnQueued}, event.TurnQueued); !ok || err != nil {
		t.Fatalf("append queue: %t %v", ok, err)
	}
	got, ok := obs.first.marks["first_queued_ms"]
	if !ok || got < before || got > time.Now().UnixMilli()-clock.StartMS {
		t.Fatalf("missing live queue observation: %v", obs.first.marks)
	}
	obs.noteQueued("hello", time.Now().Add(time.Minute).UnixMilli())
	if obs.first.marks["first_queued_ms"] != got {
		t.Fatal("duplicate moved the first queue time")
	}
}

func TestTL2598QueueBeforeFrontendLog(t *testing.T) {
	obs := replaceBootTimeline(t)
	obs.startedAt = time.UnixMilli(1000)
	obs.first = firstMessageTiming{origin: 1000}
	obs.noteQueued("hello", 1430)
	BootTimelineNoteFrontendEvent("kind=composer_submit atMs=10 epochMs=1100 key=42")
	if _, ok := obs.first.marks["first_queued_ms"]; ok {
		t.Fatal("unrelated admission counted")
	}
	BootTimelineNoteFrontendEvent("kind=composer_submit atMs=20 epochMs=1200 key=1335831723")
	if obs.first.marks["first_queued_ms"] != 430 || obs.first.marks["first_submit_ms"] != 100 {
		t.Fatalf("IPC arrival order corrupted timestamps: %v", obs.first.marks)
	}
}

func TestTL2598RendererClock(t *testing.T) {
	for _, tc := range []struct {
		epoch, want int64
	}{
		{1099, 0}, {1100, 1100}, {1199, 1199}, {1200, 1200}, {1201, 1200}, {1202, 0},
	} {
		a := BootTimelineArrival{Kind: "input_editable", AtGoValid: true, AtMs: 2, EpochMs: tc.epoch}
		if got, ok := rendererEventMillis(a, 1100, 1200); got != tc.want || ok != (tc.want != 0) {
			t.Errorf("epoch %d: got %d, %t, want %d", tc.epoch, got, ok, tc.want)
		}
	}
	a := BootTimelineArrival{AtGoValid: true, EpochMs: 1100}
	if _, ok := rendererEventMillis(a, 1100, 1099); ok {
		t.Error("accepted receipt before process start")
	}
}
