package secperm

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// fakeToken is what every fixture here stores in a token-shaped file. Tests
// must never carry a real token value (tl2543 constraint).
const fakeToken = "test-token-not-a-real-credential"

// warnRecorder is a minimal slog handler capturing WARN+ records, used to
// assert the degrade path actually logs (降级验收：WARN 日志存在).
type warnRecorder struct {
	mu      sync.Mutex
	records []slog.Record
}

func (w *warnRecorder) Enabled(_ context.Context, level slog.Level) bool {
	return level >= slog.LevelWarn
}

func (w *warnRecorder) Handle(_ context.Context, r slog.Record) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.records = append(w.records, r.Clone())
	return nil
}

func (w *warnRecorder) WithAttrs(attrs []slog.Attr) slog.Handler { return w }
func (w *warnRecorder) WithGroup(name string) slog.Handler       { return w }

func (w *warnRecorder) messages() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]string, 0, len(w.records))
	for _, r := range w.records {
		out = append(out, r.Message)
	}
	return out
}

func TestHardenFileBestEffortSurvivesFailure(t *testing.T) {
	// 降级验收：设置失败 → WARN 日志与计数存在，函数照常返回。
	before := FailureCount()
	rec := &warnRecorder{}
	prev := slog.Default()
	slog.SetDefault(slog.New(rec))
	defer slog.SetDefault(prev)

	HardenFileBestEffort(KindGatewayToken, filepath.Join(t.TempDir(), "does-not-exist"))
	if got := FailureCount() - before; got < 1 {
		t.Fatalf("FailureCount delta = %d, want >= 1 after a failed harden", got)
	}
	found := false
	for _, msg := range rec.messages() {
		if strings.Contains(msg, "harden failed") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no WARN log emitted for the failed harden; got %v", rec.messages())
	}
}

func TestHardenBestEffortEmptyPathNoop(t *testing.T) {
	before := FailureCount()
	HardenFileBestEffort(KindEnvFile, "   ")
	HardenDirBestEffort(KindCredentialDir, "")
	if got := FailureCount() - before; got != 0 {
		t.Fatalf("FailureCount delta = %d, want 0 for empty-path no-op", got)
	}
}

func TestNonWindowsContract(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("non-Windows chmod contract")
	}
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("KEY=value\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := HardenFile(path)
	if err != nil {
		t.Fatalf("HardenFile: %v", err)
	}
	if !changed {
		t.Fatal("changed = false, want true")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("perm = %o, want 600", perm)
	}
	dir := t.TempDir()
	if _, err := HardenDir(dir); err != nil {
		t.Fatalf("HardenDir: %v", err)
	}
	if st, err := inspect(dir, true); err != nil || !st.ok() {
		t.Fatalf("dir not compliant after HardenDir: %+v err=%v", st, err)
	}
	if _, _, err := ProbeSDDL(path); err == nil {
		t.Fatal("ProbeSDDL on non-Windows must return an error, got nil")
	}
}
