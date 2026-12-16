package main

// tl1979 desktop 侧对偶测试：bridge-enqueue span、hub 归并/出窗/幂等快照、
// 前端回传行解析（损坏显式拒绝），以及两处既有文件接线（只增不改的独立
// 打点行）的源码钉——接线行被删则这里必红。

import (
	"bytes"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/event"
	"reasonix/internal/turntrace"
)

func captureTurnTraceSpanLines(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// TestObserveBridgeEnqueueSpanLogsSchemaFields pins the second Go-side span:
// a turn-channel payload crossing emitRuntimeEvent must produce the
// bridge-enqueue span line with trace_id/span/dur_ms. Deleting the Observe
// call inside tabcore.ObserveBridgeEnqueueSpan reds this.
func TestObserveBridgeEnqueueSpanLogsSchemaFields(t *testing.T) {
	buf := captureTurnTraceSpanLines(t)
	payload := []any{tabcore.ToWireTab(event.Event{Kind: event.Text, TurnID: "turn_bridge_1"}, "tab-1")}
	tabcore.ObserveBridgeEnqueueSpan(payload)
	tabcore.ObserveBridgeEnqueueSpan([]any{tabcore.ToWireTab(event.Event{Kind: event.Reasoning, TurnID: "turn_bridge_1"}, "tab-1")})
	tabcore.ObserveBridgeEnqueueSpan([]any{tabcore.ToWireTab(event.Event{Kind: event.TurnDone, TurnID: "turn_bridge_1"}, "tab-1")})
	var begin, end string
	for _, line := range strings.Split(buf.String(), "\n") {
		if !strings.Contains(line, "trace_id=turn_bridge_1") || !strings.Contains(line, "span=bridge-enqueue") {
			continue
		}
		if strings.Contains(line, "phase=begin") {
			begin = line
		}
		if strings.Contains(line, "phase=end") {
			end = line
		}
	}
	if begin == "" || end == "" {
		t.Fatalf("bridge-enqueue begin/end missing: begin=%q end=%q buf=%s", begin, end, buf.String())
	}
	for _, field := range []string{"dur_ms=", "deltas=", "feature=turn-trace"} {
		if !strings.Contains(begin, field) {
			t.Fatalf("begin line missing schema field %s: %s", field, begin)
		}
	}
	// Non-turn-channel payloads must stay silent.
	tabcore.ObserveBridgeEnqueueSpan([]any{map[string]string{"tabId": "tab-1"}})
	tabcore.ObserveBridgeEnqueueSpan(nil)
	// The turn_done crossing closed the bridge span but the per-turn state
	// lives until the desktop telemetry path takes it (sink.Emit TurnDone);
	// the take must succeed and is the cleanup point for this global state.
	if _, ok := turntrace.TakeTurnSummary("turn_bridge_1"); !ok {
		t.Fatal("turn state vanished before the desktop take — close/take contract broken")
	}
}

// TestObserveBridgeEnqueueSpanSeesCorrelatedWrapper pins tl2216 G8: every
// event inside a submit window crosses as CorrelatedWireEventTab (the
// ToWireTabWithSubmission wrapper), which is every normal turn's entire
// stream. The bridge-enqueue span used to blind-drop those (the turn_ca1a1d77
// wire-arrive=4888 vs bridge-enqueue=2429 mismatch). The correlated shape
// must produce the same bridge-enqueue span as the bare shape; stripping the
// wrapper match reds this.
func TestObserveBridgeEnqueueSpanSeesCorrelatedWrapper(t *testing.T) {
	buf := captureTurnTraceSpanLines(t)
	correlated := tabcore.ToWireTabWithSubmission(event.Event{Kind: event.Text, TurnID: "turn_bridge_corr"}, "tab-1", "", "sub-1", 0)
	if _, ok := correlated.(tabcore.CorrelatedWireEventTab); !ok {
		t.Fatalf("tabcore.ToWireTabWithSubmission did not produce the correlated wrapper: %T", correlated)
	}
	tabcore.ObserveBridgeEnqueueSpan([]any{correlated})
	tabcore.ObserveBridgeEnqueueSpan([]any{tabcore.ToWireTabWithSubmission(event.Event{Kind: event.TurnDone, TurnID: "turn_bridge_corr"}, "tab-1", "", "sub-1", 0)})
	var begin, end string
	for _, line := range strings.Split(buf.String(), "\n") {
		if !strings.Contains(line, "trace_id=turn_bridge_corr") || !strings.Contains(line, "span=bridge-enqueue") {
			continue
		}
		if strings.Contains(line, "phase=begin") {
			begin = line
		}
		if strings.Contains(line, "phase=end") {
			end = line
		}
	}
	if begin == "" || end == "" {
		t.Fatalf("correlated bridge-enqueue span blind (tl2216 G8 regression): begin=%q end=%q buf=%s", begin, end, buf.String())
	}
	if _, ok := turntrace.TakeTurnSummary("turn_bridge_corr"); !ok {
		t.Fatal("correlated turn state vanished before the desktop take — close/take contract broken")
	}
}

// TestTurnTraceHubMergesAndBounds pins the telemetry accumulation contract:
// Go summary + frontend metrics merge by turnId; the 32-turn window rolls
// the oldest out; snapshots are idempotent (no drain).
func TestTurnTraceHubMergesAndBounds(t *testing.T) {
	hub := &tabcore.TurnTraceHub{Sessions: map[string]*turnTraceSession{}}
	sum := turntrace.Summary{TurnID: "turn_h1", WireDeltas: 7, BridgeDeltas: 7, GapBuckets: []int64{1, 2, 3, 1}}
	hub.NoteGoSummary("s.jsonl", sum)
	hub.NoteFrontendMetrics("s.jsonl", turnTraceRecord{TurnID: "turn_h1", SubDeltas: 7, CommitDeltas: 6, FlushCount: 5, FenceDrops: 1, ReplaySkips: 2})
	// A second turn arrives only from the frontend (Go summary lost — e.g.
	// crash before TurnDone): the record must still exist.
	hub.NoteFrontendMetrics("s.jsonl", turnTraceRecord{TurnID: "turn_h2", CommitDeltas: 1})

	snap := hub.SnapshotForSession("s.jsonl")
	if snap == nil || len(snap.Turns) != 2 {
		t.Fatalf("snapshot turns = %v", snap)
	}
	first := snap.Turns[0]
	if first.TurnID != "turn_h1" || first.WireDeltas != 7 || first.SubDeltas != 7 || first.CommitDeltas != 6 || first.FlushCount != 5 || first.FenceDrops != 1 || first.ReplaySkips != 2 {
		t.Fatalf("merged record wrong: %+v", first)
	}
	if len(first.GapBuckets) != 4 || first.GapBuckets[2] != 3 {
		t.Fatalf("gap buckets lost: %v", first.GapBuckets)
	}
	// Idempotent snapshot.
	if again := hub.SnapshotForSession("s.jsonl"); len(again.Turns) != 2 {
		t.Fatalf("second snapshot drained records: %d turns", len(again.Turns))
	}
	// Window bound: 33 turns keep the newest 32.
	for i := 0; i < maxTraceTurnsPerSession+1; i++ {
		hub.NoteFrontendMetrics("s.jsonl", turnTraceRecord{TurnID: "turn_roll_" + strconv.Itoa(i), CommitDeltas: 1})
	}
	if got := hub.SnapshotForSession("s.jsonl"); len(got.Turns) != maxTraceTurnsPerSession {
		t.Fatalf("window holds %d turns, want %d", len(got.Turns), maxTraceTurnsPerSession)
	}
	if hub.SnapshotForSession("") != nil || hub.SnapshotForSession("unknown.jsonl") != nil {
		t.Fatal("empty/unknown session snapshot contract broken")
	}
}

// TestParseTurnMetricsDetailRejectsCorruptLines pins acceptance 5 on the
// ingest side: a line without trace_id is refused (not silently recorded);
// numeric garbage clamps to 0 instead of poisoning the record.
func TestParseTurnMetricsDetailRejectsCorruptLines(t *testing.T) {
	if rec, _ := parseTurnMetricsDetail(""); rec != nil {
		t.Fatal("empty detail must refuse")
	}
	if rec, _ := parseTurnMetricsDetail("tab=tab-1 sub_deltas=3"); rec != nil {
		t.Fatalf("missing trace_id must refuse, got %+v", rec)
	}
	rec, tabID := parseTurnMetricsDetail("trace_id=turn_p1 tab=tab-1 sub_deltas=3 commit_deltas=4 flush_count=2 fence_drops=0 replay_skips=1")
	if rec == nil || tabID != "tab-1" {
		t.Fatalf("valid line refused: %+v tab=%q", rec, tabID)
	}
	if rec.SubDeltas != 3 || rec.CommitDeltas != 4 || rec.FlushCount != 2 || rec.ReplaySkips != 1 {
		t.Fatalf("parsed counters wrong: %+v", rec)
	}
	bad, _ := parseTurnMetricsDetail("trace_id=turn_p2 sub_deltas=NaN")
	if bad == nil || bad.SubDeltas != 0 {
		t.Fatalf("numeric garbage must clamp to 0: %+v", bad)
	}
}

// TestTurnTraceCallSitesPinnedInExistingFiles 是「只增不改」的破坏即红对偶：
// 两处既有文件里的独立打点行（sink.Emit 的 noteGoTurnTrace 与
// emitRuntimeEvent 的 tabcore.ObserveBridgeEnqueueSpan）被删即红。
func TestTurnTraceCallSitesPinnedInExistingFiles(t *testing.T) {
	// tl2066 预存红随件：sink.Emit/emitRuntimeEvent 随 tabcore 簇迁移离根
	// （emit 打点现落 tab_host_app.go 与 tabcore/types.go），钉面随迁，语义不变。
	hostSrc, err := os.ReadFile("tab_host_app.go")
	if err != nil {
		t.Fatalf("read tab_host_app.go: %v", err)
	}
	if !strings.Contains(string(hostSrc), "noteGoTurnTrace(h.a, tabID, e)") {
		t.Fatal("tab_host_app.go sink.Emit no longer calls noteGoTurnTrace — tl1979 wire-arrive summary collection deleted")
	}
	tabcoreSrc, err := os.ReadFile("internal/desktop/tabcore/types.go")
	if err != nil {
		t.Fatalf("read internal/desktop/tabcore/types.go: %v", err)
	}
	if !strings.Contains(string(tabcoreSrc), "ObserveBridgeEnqueueSpan(payload)") {
		t.Fatal("tabcore types.go Emit no longer calls ObserveBridgeEnqueueSpan — tl1979 bridge-enqueue span deleted")
	}
	timingSrc, err := os.ReadFile("tab_timing.go")
	if err != nil {
		t.Fatalf("read tab_timing.go: %v", err)
	}
	if !strings.Contains(string(timingSrc), `feature == "turn-metrics"`) {
		t.Fatal("tab_timing.go ReportFrontendLog no longer routes turn-metrics — frontend stage counters would be lost")
	}
}
