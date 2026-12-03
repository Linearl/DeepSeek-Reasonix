package turnevent

// tl1979 对偶测试：wire-arrive span 埋点（ledger.appendLocked 内的
// turntrace.Observe 独立打点行）。埋点行被删/改判时这里必红；同时钉住
// trace_id=turn_id 的天然关联键与 delta 只计数不刷行的纪律。

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"reasonix/internal/event"
)

// captureTurnTraceLines swaps the default slog logger for a TextHandler
// buffer (the production desktop.log shape) and restores it on cleanup.
func captureTurnTraceLines(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func turnTraceLines(buf *bytes.Buffer) []string {
	var out []string
	for _, line := range strings.Split(buf.String(), "\n") {
		if strings.Contains(line, "msg=\"desktop: turn trace span\"") {
			out = append(out, line)
		}
	}
	return out
}

// TestLedgerEmitsWireArriveSpanWithTurnIdentity pins the first of the five
// tl1979 spans: appending streaming deltas under an active turn emits the
// wire-arrive begin line carrying trace_id=<turnId>, span=wire-arrive and
// the schema fields dur_ms/deltas. Deleting the Observe line in
// appendLocked reds this test.
func TestLedgerEmitsWireArriveSpanWithTurnIdentity(t *testing.T) {
	buf := captureTurnTraceLines(t)
	l := openTestLedger(t, testSessionPath(t), "session")
	if _, err := l.Begin(); err != nil {
		t.Fatalf("Begin: %v", err)
	}
	if _, ok, err := l.Append(event.Event{Kind: event.TurnStarted}, event.TurnInProgress); err != nil || !ok {
		t.Fatalf("append turn_started: ok=%v err=%v", ok, err)
	}
	done, ok, err := l.Append(event.Event{Kind: event.Text, Text: "增量一"}, event.TurnInProgress)
	if err != nil || !ok {
		t.Fatalf("append text delta: ok=%v err=%v", ok, err)
	}
	if _, ok, err := l.Append(event.Event{Kind: event.Reasoning, Text: "思"}, event.TurnInProgress); err != nil || !ok {
		t.Fatalf("append reasoning delta: ok=%v err=%v", ok, err)
	}
	traceID := done.TurnID
	if traceID == "" {
		t.Fatal("appended event carries empty TurnID; trace_id=turn_id linkage broken")
	}

	lines := turnTraceLines(buf)
	var begin, end string
	for _, line := range lines {
		if !strings.Contains(line, "trace_id="+traceID) || !strings.Contains(line, "span=wire-arrive") {
			continue
		}
		if strings.Contains(line, "phase=begin") && begin == "" {
			begin = line
		}
		if strings.Contains(line, "phase=end") && end == "" {
			end = line
		}
	}
	if begin == "" {
		t.Fatalf("no wire-arrive begin line for trace_id=%s; lines=%v", traceID, lines)
	}
	for _, field := range []string{"dur_ms=", "deltas=", "feature=turn-trace"} {
		if !strings.Contains(begin, field) {
			t.Fatalf("begin line missing schema field %s: %s", field, begin)
		}
	}
	if end == "" {
		// turn_done closes the span; append it and require the end line.
		if _, ok, err := l.Append(event.Event{Kind: event.TurnDone}, event.TurnCompleted); err != nil || !ok {
			t.Fatalf("append turn_done: ok=%v err=%v", ok, err)
		}
		end = ""
		for _, line := range turnTraceLines(buf) {
			if strings.Contains(line, "trace_id="+traceID) && strings.Contains(line, "span=wire-arrive") && strings.Contains(line, "phase=end") {
				end = line
			}
		}
		if end == "" {
			t.Fatalf("no wire-arrive end line after turn_done for trace_id=%s", traceID)
		}
	}
	// Frequency discipline: 4 streaming-path crossings (turn_started, text,
	// reasoning, turn_done) must cost exactly 2 span lines.
	if got := len(turnTraceLines(buf)); got != 2 {
		t.Fatalf("wire-arrive span lines = %d, want 2 (begin+end; deltas must not log)", got)
	}
}
