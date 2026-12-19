package applog

// tl1980 观测出口脱敏接线的对偶测试：desktop.log 全量出口与
// desktop-alerts.log 告警出口在真实 rolling writer 上验证「含 token 样本的
// 行落盘后无泄漏」。接线行被删/改判时这里必红（破坏即红对偶）。

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reasonix/internal/obsredact"
)

const fakeTl1980Key = "sk-proj-abcdefghijklmnopqrstuvwxyz123456"
const fakeTl1980Token = "tok_abcdefghij1234567890"

// TestRedactionBoundaryOnFullLogWriter 全量出口：slog 渲染行经 obsredact
// 边界落进真实 rollingLogWriter，凭据样本无泄漏、良性观测行逐字节保留。
func TestRedactionBoundaryOnFullLogWriter(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "desktop.log")
	w := newRollingLogWriter(path)
	// 与 InstallDesktopLogging 同构的出口栈：TextHandler → obsredact → rolling。
	h := slog.NewTextHandler(obsredact.NewWriter(w), &slog.HandlerOptions{Level: slog.LevelInfo})
	logger := slog.New(h)
	logger.Info("provider diagnostics", "feature", "turn-trace", "key", fakeTl1980Key)
	logger.Info("desktop: turn trace span", "feature", "turn-trace",
		"trace_id", "turn_abc", "span", "wire-arrive", "phase", "end", "dur_ms", 1200, "deltas", 42)
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	out := string(data)
	if strings.Contains(out, fakeTl1980Key) {
		t.Fatalf("desktop.log 出口泄漏凭据样本:\n%s", out)
	}
	if !strings.Contains(out, "sk-[redacted]") {
		t.Fatalf("脱敏形态缺失:\n%s", out)
	}
	if !strings.Contains(out, "trace_id=turn_abc span=wire-arrive phase=end dur_ms=1200 deltas=42") {
		t.Fatalf("良性观测行被改写:\n%s", out)
	}
}

// TestAlertSplitHandlerRedactsAlertLog 告警出口：WARN 行经 split handler 落进
// alert writer 时同样脱敏；INFO 行不落（告警面既有语义不变）。
func TestAlertSplitHandlerRedactsAlertLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "desktop-alerts.log")
	aw := newRollingLogWriterWithMax(path, 1<<20, 50)
	defer aw.Close()
	full := slog.NewTextHandler(io.Discard, nil)
	h := desktopAlertSplitHandler(full, &alertLogLevelWriter{w: aw})
	logger := slog.New(h)
	logger.Info("info line must not reach alert log", "key", fakeTl1980Key)
	logger.Warn("auth rejected", "feature", "turn-trace", "token", fakeTl1980Token)
	if err := aw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	out := string(data)
	if strings.Contains(out, fakeTl1980Token) || strings.Contains(out, fakeTl1980Key) {
		t.Fatalf("desktop-alerts.log 出口泄漏:\n%s", out)
	}
	if !strings.Contains(out, "token=[redacted]") {
		t.Fatalf("告警行脱敏形态缺失:\n%s", out)
	}
	if strings.Contains(out, "info line must not reach alert log") {
		t.Fatalf("INFO 行漏进告警日志（告警面语义被破坏）:\n%s", out)
	}
}
