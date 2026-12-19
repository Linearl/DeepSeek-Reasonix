package turntrace

// tl1980 模块 3：跨进程原语行形态测试。破坏即红对偶=行形态偏离 schema
// （缺 feature/trace_id、deltas 非 0、status 越界出现）时聚合面即红。

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func captureSlogLines(t *testing.T, fn func()) []string {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	fn()
	var lines []string
	for _, ln := range strings.Split(strings.TrimRight(buf.String(), "\n"), "\n") {
		if ln != "" {
			lines = append(lines, ln)
		}
	}
	return lines
}

func TestSpanNoteLineShape(t *testing.T) {
	lines := captureSlogLines(t, func() {
		SpanNote("serve-send", "req_abc", "begin", 0, "")
		SpanNote("serve-send", "req_abc", "end", 42, "ok")
	})
	if len(lines) != 2 {
		t.Fatalf("行数=%d want 2:\n%s", len(lines), lines)
	}
	begin, end := lines[0], lines[1]
	for _, want := range []string{
		`msg="desktop: turn trace span"`,
		"feature=turn-trace",
		"trace_id=req_abc",
		"span=serve-send",
		"phase=begin",
		"dur_ms=0",
		"deltas=0",
	} {
		if !strings.Contains(begin, want) {
			t.Fatalf("begin 行缺 %q:\n%s", want, begin)
		}
	}
	for _, want := range []string{"phase=end", "dur_ms=42", "status=ok"} {
		if !strings.Contains(end, want) {
			t.Fatalf("end 行缺 %q:\n%s", want, end)
		}
	}
	if strings.Contains(begin, "status=") {
		t.Fatalf("begin 行不得携带 status:\n%s", begin)
	}
}

func TestSpanNoteRejectsInvalidInput(t *testing.T) {
	lines := captureSlogLines(t, func() {
		SpanNote("wire-arrive", "req_x", "begin", 0, "") // 五环节名不是传输 span
		SpanNote("serve-recv", "", "begin", 0, "")       // 空 trace_id
		SpanNote("serve-recv", "req_x", "mid", 0, "")    // 非法 phase
	})
	if len(lines) != 0 {
		t.Fatalf("非法输入必须静默，实得 %d 行:\n%s", len(lines), lines)
	}
}

func TestLinkLineShape(t *testing.T) {
	lines := captureSlogLines(t, func() {
		Link("subagent", "agent_parent", "sub_ref_1")
		Link("", "agent_parent", "sub_ref_2") // 空 relation 拒绝
		Link("subagent", "agent_parent", "")  // 空 child 拒绝
	})
	if len(lines) != 1 {
		t.Fatalf("行数=%d want 1:\n%s", len(lines), lines)
	}
	line := lines[0]
	for _, want := range []string{
		`msg="desktop: turn trace link"`,
		"feature=turn-trace",
		"trace_id=sub_ref_1",
		"relation=subagent",
		"parent=agent_parent",
	} {
		if !strings.Contains(line, want) {
			t.Fatalf("link 行缺 %q:\n%s", want, line)
		}
	}
}
