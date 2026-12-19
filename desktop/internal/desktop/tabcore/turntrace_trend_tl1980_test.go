package tabcore

// tl1980 模块 1：hub 进程级趋势累计面测试。破坏即红对偶=重复 Go 摘要
// （tl1979r2 实证的 TurnDone 双落形态）不得重复计趋势。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/desktop/internal/desktop/applog"
	"reasonix/internal/turntrace"
)

func newTrendTestHub(t *testing.T, trendPath string) *TurnTraceHub {
	t.Helper()
	h := &TurnTraceHub{Sessions: map[string]*TurnTraceSession{}}
	h.SetTrendLog(applog.NewTrendLog(trendPath))
	t.Cleanup(func() { _ = h.trendLog.Close() }) // Windows：句柄不落盘关闭会挡 TempDir 清理
	return h
}

func readTrendRows(t *testing.T, path string) []applog.TrendRow {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read trend: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) == 0 || lines[0] == "" {
		t.Fatal("trend 文件为空")
	}
	rows := make([]applog.TrendRow, 0, len(lines))
	for _, ln := range lines {
		var r applog.TrendRow
		if err := json.Unmarshal([]byte(ln), &r); err != nil {
			t.Fatalf("行解析 %q: %v", ln, err)
		}
		rows = append(rows, r)
	}
	return rows
}

// TestTurnTraceTrendCumulative 累计语义：多回合累加、重复 Go 摘要不重复计、
// 前端回传随行累加；行读数与累计面对账（打点校准的对偶）。
func TestTurnTraceTrendCumulative(t *testing.T) {
	prevInterval := trendMinIntervalMs
	trendMinIntervalMs = 0 // 测试内节流关闭
	defer func() { trendMinIntervalMs = prevInterval }()

	path := filepath.Join(t.TempDir(), "trend.jsonl")
	h := newTrendTestHub(t, path)

	sumA := turntrace.Summary{TurnID: "turn_a", WireDeltas: 42, BridgeDeltas: 40, GapBuckets: []int64{30, 8, 3, 1}}
	sumB := turntrace.Summary{TurnID: "turn_b", WireDeltas: 10, BridgeDeltas: 9, GapBuckets: []int64{5, 3, 1, 1}}
	h.NoteGoSummary("/s/a", sumA)
	// tl1979r2 双落形态：同一回合的第二次 Go 摘要（重复 TurnDone）不重复计。
	h.NoteGoSummary("/s/a", sumA)
	h.NoteGoSummary("/s/b", sumB)
	h.NoteFrontendMetrics("/s/a", TurnTraceRecord{TurnID: "turn_a", SubDeltas: 42, CommitDeltas: 40, FlushCount: 12, FenceDrops: 1})
	h.NoteFrontendMetrics("/s/b", TurnTraceRecord{TurnID: "turn_b", SubDeltas: 10, CommitDeltas: 9, FlushCount: 5, ReplaySkips: 2})

	rows := readTrendRows(t, path)
	last := rows[len(rows)-1]
	if last.Turns != 2 {
		t.Fatalf("turns=%d want 2（重复 Go 摘要重复计即红）", last.Turns)
	}
	if last.Wire != 52 || last.Bridge != 49 {
		t.Fatalf("wire=%d bridge=%d want 52/49", last.Wire, last.Bridge)
	}
	if last.Sub != 52 || last.Commit != 49 || last.Flush != 17 || last.FenceDrops != 1 || last.ReplaySkips != 2 {
		t.Fatalf("前端计数不保真: %+v", last)
	}
	if last.GapLt50 != 35 || last.GapLt200 != 11 || last.GapLt1000 != 4 || last.GapGe1000 != 2 {
		t.Fatalf("间隔桶不保真: %+v", last)
	}
	// 每行携带同一 boot 分段键
	for _, r := range rows {
		if r.Boot == 0 {
			t.Fatalf("行缺 boot 分段键: %+v", r)
		}
	}
}

// TestTurnTraceTrendThrottle 默认节流：首行必落，节流窗内的后续事件不落行
// （计数继续累计，行数有界）。
func TestTurnTraceTrendThrottle(t *testing.T) {
	prevInterval := trendMinIntervalMs
	trendMinIntervalMs = 60_000
	defer func() { trendMinIntervalMs = prevInterval }()

	path := filepath.Join(t.TempDir(), "trend.jsonl")
	h := newTrendTestHub(t, path)
	h.NoteGoSummary("/s/a", turntrace.Summary{TurnID: "turn_a", WireDeltas: 1})
	h.NoteGoSummary("/s/b", turntrace.Summary{TurnID: "turn_b", WireDeltas: 1})
	h.NoteGoSummary("/s/c", turntrace.Summary{TurnID: "turn_c", WireDeltas: 1})

	rows := readTrendRows(t, path)
	if len(rows) != 1 {
		t.Fatalf("节流窗内行数=%d want 1", len(rows))
	}
	if rows[0].Turns != 1 {
		t.Fatalf("首行 turns=%d want 1（后续计数只在下一节流窗落行）", rows[0].Turns)
	}
}

// TestTurnTraceTrendHydrateSeam hydrate 函数缝注入读数进趋势行。
func TestTurnTraceTrendHydrateSeam(t *testing.T) {
	prevInterval := trendMinIntervalMs
	trendMinIntervalMs = 0
	prevHydrate := TrendHydrateCounters
	defer func() {
		trendMinIntervalMs = prevInterval
		TrendHydrateCounters = prevHydrate
	}()
	TrendHydrateCounters = func() (int64, int64, int64) { return 7, 900, 120 }

	path := filepath.Join(t.TempDir(), "trend.jsonl")
	h := newTrendTestHub(t, path)
	h.NoteGoSummary("/s/a", turntrace.Summary{TurnID: "turn_a", WireDeltas: 1})

	rows := readTrendRows(t, path)
	last := rows[len(rows)-1]
	if last.HydrateCount != 7 || last.HydrateMaxMs != 900 || last.HydrateLastMs != 120 {
		t.Fatalf("hydrate 读数未进趋势行: %+v", last)
	}
}
