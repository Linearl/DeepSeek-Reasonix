package servepool

// tl1980 观测出口脱敏对偶（serve.log 出口）：实例 stderr 捕获块经 obsredact
// 边界落盘，凭据样本（含跨 chunk 切开的形态）不落 serve.log。接线点
// writeChunk→redact 被删/改判时这里必红。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestServeLogRedactsCredentialSamples(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "serve.log")
	const fakeKey = "sk-proj-abcdefghijklmnopqrstuvwxyz123456"

	w := newServeLogFile(path, 1<<20, 3, 8, "[serve-log] header line")
	if w == nil {
		t.Fatal("serve log handle nil")
	}
	// 同一行被 pipe copier 切成两块（真实捕获形态），拼接后必须整体脱敏。
	line := `provider call failed key=` + fakeKey + ` retry=1` + "\n"
	mid := strings.Index(line, fakeKey) + 5
	w.Write([]byte(line[:mid]))
	w.Write([]byte(line[mid:]))
	w.Write([]byte("normal turn trace line feature=turn-trace trace_id=turn_abc\n"))
	w.Close()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read serve.log: %v", err)
	}
	out := string(data)
	if strings.Contains(out, fakeKey) {
		t.Fatalf("serve.log 出口泄漏凭据样本:\n%s", out)
	}
	if !strings.Contains(out, "sk-[redacted]") {
		t.Fatalf("serve.log 脱敏形态缺失:\n%s", out)
	}
	if !strings.Contains(out, "normal turn trace line feature=turn-trace trace_id=turn_abc") {
		t.Fatalf("良性行被改写:\n%s", out)
	}
	if !strings.Contains(out, "[serve-log] header line") {
		t.Fatalf("header 行丢失:\n%s", out)
	}
}
