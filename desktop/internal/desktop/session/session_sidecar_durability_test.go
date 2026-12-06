package session

// 迁移自根（tl2011 S2 测试随迁：域逻辑测试随主体入包，tl1942 §7-3 选项③）。

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reasonix/desktop/internal/desktop/tabcore"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/internal/filelock"
	"reasonix/internal/fileutil"
)

func TestSessionSidecarSavesUseDurableAtomicWrite(t *testing.T) {
	tests := []struct {
		name string
		path func(string) string
		save func(string) error
	}{
		{
			name: "titles",
			path: SessionTitlesPath,
			save: func(dir string) error {
				return SaveSessionTitles(dir, map[string]string{"session.jsonl": "Durable title"})
			},
		},
		{
			name: "displays",
			path: SessionDisplayPath,
			save: func(dir string) error {
				return SaveSessionDisplays(dir, SessionDisplayMap{
					"session.jsonl": {MessageDisplayKey("expanded prompt"): "visible prompt"},
				})
			},
		},
		{
			name: "planner displays",
			path: SessionPlannerDisplayPath,
			save: func(dir string) error {
				return SaveSessionPlannerDisplays(dir, SessionPlannerDisplayMap{
					"session.jsonl": {{UserHash: "prompt-digest", Messages: []tabcore.HistoryMessage{}}},
				})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			path := tt.path(dir)
			previousCrashPoint := fileutil.CrashPoint
			t.Cleanup(func() { fileutil.CrashPoint = previousCrashPoint })
			usedDurableWrite := false
			fileutil.CrashPoint = func(op, gotPath string) {
				if op == "atomic-write" && gotPath == path {
					usedDurableWrite = true
				}
			}

			if err := tt.save(dir); err != nil {
				t.Fatalf("save %s sidecar: %v", tt.name, err)
			}
			if !usedDurableWrite {
				t.Fatalf("%s sidecar bypassed fileutil.AtomicWriteFile", tt.name)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatalf("stat %s sidecar: %v", tt.name, err)
				}
				if got := info.Mode().Perm(); got != 0o600 {
					t.Fatalf("%s sidecar mode = %o, want 600", tt.name, got)
				}
			}
		})
	}
}

func TestSetSessionTitleHonorsSidecarLock(t *testing.T) {
	dir := t.TempDir()
	release, err := filelock.Acquire(context.Background(), SessionTitlesPath(dir)+".lock")
	if err != nil {
		t.Fatalf("acquire title sidecar lock: %v", err)
	}
	previousTimeout := SessionTitlesQueueTimeout
	SessionTitlesQueueTimeout = 40 * time.Millisecond
	t.Cleanup(func() { SessionTitlesQueueTimeout = previousTimeout })

	err = SetSessionTitle(dir, filepath.Join(dir, "locked.jsonl"), "Locked")
	if err == nil {
		release()
		t.Fatal("SetSessionTitle succeeded while the title sidecar lock was held")
	}
	release()
	if err := SetSessionTitle(dir, filepath.Join(dir, "locked.jsonl"), "Saved"); err != nil {
		t.Fatalf("SetSessionTitle after release: %v", err)
	}
}

func TestRecordSessionDisplayExternalLockUsesShortBudget(t *testing.T) {
	if os.Getenv("REASONIX_DISPLAY_LOCK_HELPER") != "" {
		dir := os.Getenv("REASONIX_DISPLAY_LOCK_DIR")
		release, err := filelock.Acquire(context.Background(), SessionDisplayPath(dir)+".lock")
		if err != nil {
			t.Fatalf("acquire external display lock: %v", err)
		}
		defer release()
		if err := os.WriteFile(filepath.Join(dir, "display-lock.Ready"), []byte("ready"), 0o600); err != nil {
			t.Fatal(err)
		}
		if !waitForPlannerDisplayTestFile(filepath.Join(dir, "display-lock.release"), 10*time.Second) {
			t.Fatal("timed out waiting to release external display lock")
		}
		return
	}

	dir := t.TempDir()
	var output strings.Builder
	cmd := exec.Command(os.Args[0], "-test.run=^TestRecordSessionDisplayExternalLockUsesShortBudget$")
	cmd.Env = append(os.Environ(),
		"REASONIX_DISPLAY_LOCK_HELPER=1",
		"REASONIX_DISPLAY_LOCK_DIR="+dir,
	)
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start external display-lock helper: %v", err)
	}
	releasePath := filepath.Join(dir, "display-lock.release")
	releaseHelper := func() {
		_ = os.WriteFile(releasePath, []byte("release"), 0o600)
	}
	if !waitForPlannerDisplayTestFile(filepath.Join(dir, "display-lock.Ready"), 5*time.Second) {
		releaseHelper()
		_ = cmd.Wait()
		t.Fatalf("external display-lock helper did not start: %s", output.String())
	}

	previousTimeout := SessionDisplayExternalLockTimeout
	SessionDisplayExternalLockTimeout = 100 * time.Millisecond
	t.Cleanup(func() { SessionDisplayExternalLockTimeout = previousTimeout })
	started := time.Now()
	err := RecordSessionDisplay(dir, filepath.Join(dir, "session.jsonl"), "expanded prompt", "visible prompt")
	elapsed := time.Since(started)
	releaseHelper()
	if waitErr := cmd.Wait(); waitErr != nil {
		t.Fatalf("external display-lock helper failed: %v\n%s", waitErr, output.String())
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("record display error = %v, want external lock deadline exceeded", err)
	}
	if elapsed >= 2*time.Second {
		t.Fatalf("record display waited %v, want the short external lock budget", elapsed)
	}
}

func TestSetSessionTitleSerializesConcurrentUpdates(t *testing.T) {
	dir := t.TempDir()
	const sessions = 32
	errs := make(chan error, sessions)
	var wg sync.WaitGroup
	for i := range sessions {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			path := filepath.Join(dir, fmt.Sprintf("session-%02d.jsonl", i))
			errs <- SetSessionTitle(dir, path, fmt.Sprintf("Title %02d", i))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("SetSessionTitle: %v", err)
		}
	}

	titles := LoadSessionTitles(dir)
	if len(titles) != sessions {
		t.Fatalf("title count = %d, want %d: %#v", len(titles), sessions, titles)
	}
	for i := range sessions {
		key := fmt.Sprintf("session-%02d.jsonl", i)
		if got := titles[key]; got != fmt.Sprintf("Title %02d", i) {
			t.Fatalf("%s title = %q, want retained concurrent value", key, got)
		}
	}
}
