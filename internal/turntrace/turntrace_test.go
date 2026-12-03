package turntrace

// tl1979 对偶测试：每个 Go 侧 span 行为一条断言——埋点行被删（或 Observe
// 不再被调用）时这里必红。同时钉住 schema 三字段（trace_id/span/dur_ms）
// 缺一即红的契约。

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"
	"testing"
)

// captureSpanLines swaps the default slog logger for a TextHandler buffer —
// the production desktop.log format — and restores it on cleanup.
func captureSpanLines(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// spanLineRe matches one turn-trace span line and exposes its attrs. The
// three schema fields (trace_id/span/dur_ms) are each separately asserted:
// dropping any of them from emitSpanLine reds the corresponding test.
var spanLineRe = regexp.MustCompile(`msg="desktop: turn trace span"`)

func spanLines(buf *bytes.Buffer) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if spanLineRe.MatchString(line) {
			out = append(out, line)
		}
	}
	return out
}

func assertHas(t *testing.T, buf *bytes.Buffer, wantTraceID, wantSpan, wantPhase string, wantDeltas int64) {
	t.Helper()
	for _, line := range spanLines(buf) {
		if !strings.Contains(line, "trace_id="+wantTraceID) {
			continue
		}
		if !strings.Contains(line, "span="+wantSpan) || !strings.Contains(line, "phase="+wantPhase) {
			continue
		}
		if !strings.Contains(line, "dur_ms=") {
			t.Fatalf("span line missing schema field dur_ms: %s", line)
		}
		if !strings.Contains(line, "feature=turn-trace") {
			t.Fatalf("span line missing feature=turn-trace: %s", line)
		}
		if wantDeltas >= 0 && !strings.Contains(line, " deltas="+itoa(wantDeltas)+" ") && !strings.HasSuffix(line, " deltas="+itoa(wantDeltas)) {
			continue // deltas mismatch on this line; keep scanning
		}
		return
	}
	t.Fatalf("no span line for trace_id=%s span=%s phase=%s (lines=%v)", wantTraceID, wantSpan, wantPhase, spanLines(buf))
}

func itoa(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestWireArriveSpanLogsBeginAndEnd pins the wire-arrive span contract: the
// first delta logs begin, turn_done closes with end, and every line carries
// the three schema fields. Delete the ledger-side Observe (or emitSpanLine
// fields) and this goes red.
func TestWireArriveSpanLogsBeginAndEnd(t *testing.T) {
	buf := captureSpanLines(t)
	Observe(WireArrive, "turn_w1", KindTurnStart)
	Observe(WireArrive, "turn_w1", KindText)
	Observe(WireArrive, "turn_w1", KindReasoning)
	Observe(WireArrive, "turn_w1", KindText)
	Observe(WireArrive, "turn_w1", KindTurnDone)
	assertHas(t, buf, "turn_w1", "wire-arrive", "begin", 0)
	assertHas(t, buf, "turn_w1", "wire-arrive", "end", 3)
	// Frequency discipline: deltas count, they do not log. 5 crossings =>
	// exactly 2 lines for this turn/stage.
	if got := len(spanLines(buf)); got != 2 {
		t.Fatalf("wire-arrive span line count = %d, want 2 (begin+end only)", got)
	}
}

// TestBridgeEnqueueSpanLogsBeginAndEnd pins the bridge-enqueue stage (the
// tl1970 blind-spot side): same contract, independent stage.
func TestBridgeEnqueueSpanLogsBeginAndEnd(t *testing.T) {
	buf := captureSpanLines(t)
	Observe(BridgeEnqueue, "turn_b1", KindText)
	Observe(BridgeEnqueue, "turn_b1", KindText)
	Observe(BridgeEnqueue, "turn_b1", KindTurnDone)
	assertHas(t, buf, "turn_b1", "bridge-enqueue", "begin", 0)
	assertHas(t, buf, "turn_b1", "bridge-enqueue", "end", 2)
}

// TestTakeTurnSummaryClosesOpenSpansAndCarriesCounts pins the telemetry-side
// contract: taking the summary emits end lines for stages still open and
// returns the per-stage delta counts plus the gap histogram.
func TestTakeTurnSummaryClosesOpenSpansAndCarriesCounts(t *testing.T) {
	buf := captureSpanLines(t)
	Observe(WireArrive, "turn_s1", KindText)
	Observe(WireArrive, "turn_s1", KindText)
	Observe(BridgeEnqueue, "turn_s1", KindText)
	summary, ok := TakeTurnSummary("turn_s1")
	if !ok {
		t.Fatal("TakeTurnSummary returned false for an observed turn")
	}
	if summary.WireDeltas != 2 || summary.BridgeDeltas != 1 {
		t.Fatalf("summary deltas = wire:%d bridge:%d, want 2/1", summary.WireDeltas, summary.BridgeDeltas)
	}
	if len(summary.GapBuckets) != 4 {
		t.Fatalf("GapBuckets len = %d, want 4", len(summary.GapBuckets))
	}
	assertHas(t, buf, "turn_s1", "wire-arrive", "end", 2)
	assertHas(t, buf, "turn_s1", "bridge-enqueue", "end", 1)
	afterTake := len(spanLines(buf)) // 2 begin + 2 end
	if afterTake != 4 {
		t.Fatalf("span lines after take = %d, want 4 (2 begin + 2 end)", afterTake)
	}
	// Post-take residue stays silent (no duplicate end lines).
	Observe(WireArrive, "turn_s1", KindText)
	Observe(WireArrive, "turn_s1", KindTurnDone)
	if got := len(spanLines(buf)); got != afterTake {
		t.Fatalf("post-take residue emitted lines: %d -> %d, want unchanged", afterTake, got)
	}
}

// TestGapBucketsClassifyWireArriveCadence pins the delta-gap histogram edges
// (lt50/lt200/lt1000/ge1000) with an injected clock.
func TestGapBucketsClassifyWireArriveCadence(t *testing.T) {
	buf := captureSpanLines(t)
	clock := int64(1_000_000)
	origNow := nowMsFunc
	nowMsFunc = func() int64 { return clock }
	t.Cleanup(func() { nowMsFunc = origNow })

	Observe(WireArrive, "turn_g1", KindTurnStart) // begin @0
	clock += 20
	Observe(WireArrive, "turn_g1", KindText) // first delta: counted, no gap
	clock += 120
	Observe(WireArrive, "turn_g1", KindText) // gap 120 -> lt200
	clock += 500
	Observe(WireArrive, "turn_g1", KindText) // gap 500 -> lt1000
	clock += 2000
	Observe(WireArrive, "turn_g1", KindText) // gap 2000 -> ge1000
	clock += 20
	Observe(WireArrive, "turn_g1", KindText) // gap 20 -> lt50
	s, _ := TakeTurnSummary("turn_g1")
	want := [4]int64{1, 1, 1, 1}
	for i, w := range want {
		if s.GapBuckets[i] != w {
			t.Fatalf("GapBuckets[%d] = %d, want %d (all=%v)", i, s.GapBuckets[i], w, s.GapBuckets)
		}
	}
	_ = buf
}

// TestClosedTurnDoneWithoutStateLogsHonestEnd pins the restart-mid-turn
// shape: a turn_done for a never-opened turn still leaves one end line so
// the trace shows the stage was reached (no silent gaps in the waterfall).
func TestClosedTurnDoneWithoutStateLogsHonestEnd(t *testing.T) {
	buf := captureSpanLines(t)
	Observe(BridgeEnqueue, "turn_r1", KindTurnDone)
	assertHas(t, buf, "turn_r1", "bridge-enqueue", "end", -1)
}

// TestEvictionEmitsEndLinesAndBoundsMemory pins the lost-turn_done guard:
// overflowing maxOpenTurns evicts the oldest turn, emitting its pending end
// lines so no span is left dangling on the log.
func TestEvictionEmitsEndLinesAndBoundsMemory(t *testing.T) {
	buf := captureSpanLines(t)
	for i := 0; i <= maxOpenTurns; i++ {
		Observe(WireArrive, "turn_e"+itoa(int64(i)), KindText)
	}
	// The oldest turn (e0) was evicted: its span must have a begin AND an end.
	assertHas(t, buf, "turn_e0", "wire-arrive", "end", 1)
	mu.Lock()
	open := len(turns)
	mu.Unlock()
	if open > maxOpenTurns {
		t.Fatalf("open turns = %d exceeds cap %d", open, maxOpenTurns)
	}
}
