package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// tl2021 (CodeQL go/path-injection #348/#349): sessionPath rides the remote
// client-controlled session path; both readSessionEventLogHeader and
// cachedSessionLoadResult now carry the tl1999-style DotDotCheck barrier
// (strings.Contains(x, "..") guard — the SanitizerGuard shape
// TaintedPathCustomizations.qll recognizes) before their file-system sinks.
//
// 破坏即红 note (tl1999 同款说明, no local CodeQL runner): deleting either
// guard re-opens the flow sessionPath → store.SessionEventLog → os.Open /
// os.Stat, and TestReadSessionEventLogHeaderRefusesDotDotTraversal turns red
// immediately — its traversal path RESOLVES to the same existing log file, so
// without the guard os.Open succeeds and the header decodes (ok=true), while
// the test pins ok=false.

func writeEventLogHeaderFixture(t *testing.T, logPath string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	header, err := json.Marshal(sessionEventLogEntry{
		SchemaVersion: sessionEventLogSchemaVersion,
		Type:          sessionEventLogTypeLog,
		Generation:    7,
	})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	if err := os.WriteFile(logPath, append(header, '\n'), 0o644); err != nil {
		t.Fatalf("write header fixture: %v", err)
	}
}

// 合法路径绿：绝对、无 ".." 的会话路径照常解码出 generation——barrier 对
// 真实入口是 no-op。
func TestReadSessionEventLogHeaderLegitPathGreen(t *testing.T) {
	tmp := t.TempDir()
	sessionPath := filepath.Join(tmp, "s.jsonl")
	writeEventLogHeaderFixture(t, tmp+"/s.events.jsonl")

	hdr, ok, err := readSessionEventLogHeader(sessionPath)
	if err != nil || !ok {
		t.Fatalf("readSessionEventLogHeader(%q) = ok=%v err=%v; want ok=true", sessionPath, ok, err)
	}
	if hdr.generation != 7 {
		t.Fatalf("generation = %d; want 7", hdr.generation)
	}
}

// 恶意穿越红：含 ".." 的会话路径即使解析后指向同一个真实存在的日志文件，
// 也必须被 barrier 拒绝（ok=false）。破坏即红：删守卫 → os.Open 解析同一
// 文件成功 → ok=true → 本用例红。
func TestReadSessionEventLogHeaderRefusesDotDotTraversal(t *testing.T) {
	tmp := t.TempDir()
	writeEventLogHeaderFixture(t, tmp+"/s.events.jsonl")
	// 解析结果与 tmp/s.jsonl 同一文件，但字符串携带 ".."。注意不能用
	// filepath.Join 构造——Join 的 Clean 会把 ".." 洗掉（首轮实测踩坑），
	// 必须字符串拼接保留字面 ".."。
	traversal := filepath.Join(tmp, "x") + `/../s.jsonl`

	_, ok, err := readSessionEventLogHeader(traversal)
	if err != nil {
		t.Fatalf("readSessionEventLogHeader(%q) err = %v; want nil (refusal is a plain miss)", traversal, err)
	}
	if ok {
		t.Fatalf("readSessionEventLogHeader(%q) accepted a ..-traversal path; want the tl2021 barrier to refuse it", traversal)
	}
}

// cachedSessionLoadResult：含 ".." 的路径按普通 miss 处理（调用方契约 =
// 回退全量 replay），不触碰任何文件系统 sink。
func TestCachedSessionLoadResultDotDotPathIsPlainMiss(t *testing.T) {
	tmp := t.TempDir()
	// 同上：字符串拼接保留字面 ".."（Join 会清洗，首轮实测踩坑）。
	traversal := filepath.Join(tmp, "y") + `/../missing.jsonl`

	if _, ok := cachedSessionLoadResult(traversal, nil); ok {
		t.Fatalf("cachedSessionLoadResult(%q) hit; want a plain miss for a ..-traversal path", traversal)
	}
	// 合法路径（无 ".."）在同一构建下行为不变：无事件日志 → 普通 miss。
	legit := filepath.Join(tmp, "missing.jsonl")
	if _, ok := cachedSessionLoadResult(legit, nil); ok {
		t.Fatalf("cachedSessionLoadResult(%q) hit; want a plain miss (no event log)", legit)
	}
}
