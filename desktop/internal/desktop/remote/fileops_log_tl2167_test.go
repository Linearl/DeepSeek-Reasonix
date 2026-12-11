package desktopremote

// tl2167 hard-acceptance tests: the remote file-op family previously logged
// nothing — desktop.log had zero hits for ReadDir / read / download failures,
// so a user-reported "加载失败: connection lost: EOF" could not be traced.
// These tests pin the wiring: each op's failure path emits one Warn line
// carrying op / host / path / elapsed_ms / error on the default slog logger.

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func captureSlogRemote(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	oldDefault := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(oldDefault) })
	return &buf
}

// fakeSink is the minimal EventSink for a Manager that never connects.
type fakeSink struct{}

func (fakeSink) OnStatus(RemoteConnectionStatusView)                {}
func (fakeSink) OnForwards(string, []RemoteForwardView)             {}
func (fakeSink) OnServer(RemoteServerView)                          {}

func newLoggedManager() *Manager { return NewManager(fakeSink{}) }

func TestListDirFailureLogsHostPathElapsed(t *testing.T) {
	buf := captureSlogRemote(t)
	m := newLoggedManager()

	_, err := m.ListDir(context.Background(), "nas-box", "/home/yjc121/work")
	if err == nil {
		t.Fatal("expected list against an unconnected host to fail")
	}

	logs := buf.String()
	for _, want := range []string{"op=list_dir", "host=nas-box", "path=/home/yjc121/work", "elapsed_ms=", "error="} {
		if !strings.Contains(logs, want) {
			t.Fatalf("list failure log missing %q in:\n%s", want, logs)
		}
	}
}

func TestReadFileFailureLogsOp(t *testing.T) {
	buf := captureSlogRemote(t)
	m := newLoggedManager()

	if _, err := m.ReadFile(context.Background(), "nas-box", "/home/yjc121/work/a.txt"); err == nil {
		t.Fatal("expected read against an unconnected host to fail")
	}
	if !strings.Contains(buf.String(), "op=read_file") {
		t.Fatalf("read failure not logged:\n%s", buf.String())
	}
}

func TestWorkspaceDownloadFailureLogsOp(t *testing.T) {
	buf := captureSlogRemote(t)
	m := newLoggedManager()

	err := m.DownloadWorkspaceFile(context.Background(), "nas-box", "/home/yjc121/work", "a.txt", "unused.local")
	if err == nil {
		t.Fatal("expected workspace download against an unconnected host to fail")
	}
	logs := buf.String()
	if !strings.Contains(logs, "op=tab_download") || !strings.Contains(logs, "host=nas-box") {
		t.Fatalf("workspace download failure not logged with op+host:\n%s", logs)
	}
}

func TestEnsureServerFailureLogsHostWorkspace(t *testing.T) {
	buf := captureSlogRemote(t)
	m := newLoggedManager()

	if _, _, err := m.EnsureServer(context.Background(), "nas-box", "/home/yjc121/work"); err == nil {
		t.Fatal("expected ensure against an unconnected host to fail")
	}
	logs := buf.String()
	for _, want := range []string{"ensure failed", "host=nas-box", "workspace=/home/yjc121/work"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("ensure failure log missing %q in:\n%s", want, logs)
		}
	}
}

// TestSuccessfulOpsStaySilent keeps the 4MB rolling desktop.log free of
// per-expansion noise: success paths must not emit file-op lines.
func TestSuccessfulOpsStaySilent(t *testing.T) {
	buf := captureSlogRemote(t)
	remoteFileOpLog("list_dir", "nas-box", "/x", time.Now(), nil)
	if buf.String() != "" {
		t.Fatalf("nil error must not log, got:\n%s", buf.String())
	}
}
