package applog

// tl1980 模块 1（metrics 趋势）落盘出口测试：行格式、追加、nil 容忍。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrendLogAppendsRows(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trend.jsonl")
	tl := NewTrendLog(path)
	if tl == nil {
		t.Fatal("NewTrendLog nil")
	}
	tl.AppendRow(TrendRow{TS: 1000, Boot: 900, Ver: "test-1", Turns: 1, Wire: 10, FenceDrops: 2, GapLt50: 3})
	tl.AppendRow(TrendRow{TS: 2000, Boot: 900, Turns: 2, Wire: 25})
	if err := tl.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("行数=%d want 2:\n%s", len(lines), data)
	}
	var row0 TrendRow
	if err := json.Unmarshal([]byte(lines[0]), &row0); err != nil {
		t.Fatalf("row0 解析: %v", err)
	}
	if row0.TS != 1000 || row0.Boot != 900 || row0.Ver != "test-1" || row0.Turns != 1 || row0.Wire != 10 || row0.FenceDrops != 2 || row0.GapLt50 != 3 {
		t.Fatalf("row0 字段不保真: %+v", row0)
	}
	var row1 TrendRow
	if err := json.Unmarshal([]byte(lines[1]), &row1); err != nil {
		t.Fatalf("row1 解析: %v", err)
	}
	if row1.Ver != "" || row1.Turns != 2 {
		t.Fatalf("row1 字段不保真: %+v", row1)
	}
}

func TestTrendLogNilTolerant(t *testing.T) {
	var tl *TrendLog
	tl.AppendRow(TrendRow{TS: 1}) // 不 panic
	if err := tl.Close(); err != nil {
		t.Fatalf("nil close: %v", err)
	}
	if NewTrendLog("") != nil {
		t.Fatal("空路径应返回 nil")
	}
}
