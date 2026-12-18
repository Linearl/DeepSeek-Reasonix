package session

// session_titles_display_test.go — 标题/display/planner sidecar 测试族（tl2011 D 批纯移动拆分，源 sessions_test.go）。
// 逐字节搬运零变更。

// 迁移自根（tl2011 S2 测试随迁：域逻辑测试随主体入包，tl1942 §7-3 选项③）。

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
)

// SessionTitlesPath

func TestSessionTitlesPath(t *testing.T) {
	got := SessionTitlesPath("/sessions")
	want := filepath.Join("/sessions", ".titles.json")
	if got != want {
		t.Errorf("SessionTitlesPath = %q, want %q", got, want)
	}
}

func TestSessionDisplayRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "s.jsonl")
	content := "prefix\n--- Begin [Pasted text #1 · 5 lines] ---\nfull text\n--- End [Pasted text #1 · 5 lines] ---"
	display := "[Pasted text #1 · 5 lines]"
	if err := RecordSessionDisplay(dir, sessionPath, content, display); err != nil {
		t.Fatalf("record display: %v", err)
	}
	if got := ResolveSessionDisplay(dir, sessionPath, content); got != display {
		t.Fatalf("display = %q, want %q", got, display)
	}
	if got := ResolveSessionDisplay(dir, sessionPath, "other"); got != "other" {
		t.Fatalf("unknown content should pass through, got %q", got)
	}
}

func TestRecordSessionPlannerDisplayConcurrentPreservesEverySession(t *testing.T) {
	dir := t.TempDir()
	const writers = 32
	start := make(chan struct{})
	errs := make(chan error, writers)
	var wg sync.WaitGroup
	for i := range writers {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			path := filepath.Join(dir, fmt.Sprintf("session-%02d.jsonl", i))
			errs <- RecordSessionPlannerDisplay(dir, path, fmt.Sprintf("prompt-%02d", i), []tabcore.HistoryMessage{{
				Role: "assistant", Content: fmt.Sprintf("answer-%02d", i),
			}})
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("record planner display: %v", err)
		}
	}

	got := LoadSessionPlannerDisplays(dir)
	if len(got) != writers {
		t.Fatalf("planner display sessions = %d, want %d", len(got), writers)
	}
	for i := range writers {
		key := fmt.Sprintf("session-%02d.jsonl", i)
		if len(got[key]) != 1 || len(got[key][0].Messages) != 1 || got[key][0].Messages[0].Content != fmt.Sprintf("answer-%02d", i) {
			t.Fatalf("planner display %s = %+v", key, got[key])
		}
	}
}

func TestRecordSessionPlannerDisplayCrossProcessPreservesEverySession(t *testing.T) {
	if role := os.Getenv("REASONIX_PLANNER_DISPLAY_HELPER"); role != "" {
		dir := os.Getenv("REASONIX_PLANNER_DISPLAY_DIR")
		SessionPlannerDisplayExternalLockTimeout = 5 * time.Second
		attempted := filepath.Join(dir, role+".attempted")
		loaded := filepath.Join(dir, role+".loaded")
		release := filepath.Join(dir, role+".release")
		if err := os.WriteFile(attempted, []byte("ready"), 0o600); err != nil {
			t.Fatal(err)
		}
		if role == "second" && !waitForPlannerDisplayTestFile(filepath.Join(dir, "second.begin"), 10*time.Second) {
			t.Fatal("timed out waiting to begin second update")
		}
		SessionPlannerDisplayUpdateAfterLoad = func() {
			if err := os.WriteFile(loaded, []byte("loaded"), 0o600); err != nil {
				t.Fatal(err)
			}
			if !waitForPlannerDisplayTestFile(release, 10*time.Second) {
				t.Fatalf("timed out waiting for %s release", role)
			}
		}
		err := RecordSessionPlannerDisplay(dir, filepath.Join(dir, role+".jsonl"), role+" prompt", []tabcore.HistoryMessage{{
			Role: "assistant", Content: role + " answer",
		}})
		if err != nil {
			t.Fatal(err)
		}
		return
	}

	dir := t.TempDir()
	startHelper := func(role string, output *strings.Builder) *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRecordSessionPlannerDisplayCrossProcessPreservesEverySession$")
		cmd.Env = append(os.Environ(),
			"REASONIX_PLANNER_DISPLAY_HELPER="+role,
			"REASONIX_PLANNER_DISPLAY_DIR="+dir,
		)
		cmd.Stdout = output
		cmd.Stderr = output
		if err := cmd.Start(); err != nil {
			t.Fatalf("start %s helper: %v", role, err)
		}
		return cmd
	}
	releaseHelper := func(role string) {
		if err := os.WriteFile(filepath.Join(dir, role+".release"), []byte("release"), 0o600); err != nil {
			t.Fatalf("release %s helper: %v", role, err)
		}
	}

	var firstOutput, secondOutput strings.Builder
	first := startHelper("first", &firstOutput)
	if !waitForPlannerDisplayTestFile(filepath.Join(dir, "first.loaded"), 5*time.Second) {
		releaseHelper("first")
		_ = first.Wait()
		t.Fatalf("first helper did not load sidecar: %s", firstOutput.String())
	}
	second := startHelper("second", &secondOutput)
	if !waitForPlannerDisplayTestFile(filepath.Join(dir, "second.attempted"), 5*time.Second) {
		releaseHelper("first")
		_ = os.WriteFile(filepath.Join(dir, "second.begin"), []byte("begin"), 0o600)
		releaseHelper("second")
		_ = first.Wait()
		_ = second.Wait()
		t.Fatalf("second helper did not attempt update: %s", secondOutput.String())
	}
	if err := os.WriteFile(filepath.Join(dir, "second.begin"), []byte("begin"), 0o600); err != nil {
		t.Fatal(err)
	}
	if waitForPlannerDisplayTestFile(filepath.Join(dir, "second.loaded"), time.Second) {
		releaseHelper("first")
		releaseHelper("second")
		_ = first.Wait()
		_ = second.Wait()
		t.Fatal("second process loaded the stale sidecar while the first update still held its transaction lock")
	}

	releaseHelper("first")
	if err := first.Wait(); err != nil {
		releaseHelper("second")
		_ = second.Wait()
		t.Fatalf("first helper failed: %v\n%s", err, firstOutput.String())
	}
	if !waitForPlannerDisplayTestFile(filepath.Join(dir, "second.loaded"), 5*time.Second) {
		releaseHelper("second")
		_ = second.Wait()
		t.Fatalf("second helper did not enter transaction after release: %s", secondOutput.String())
	}
	releaseHelper("second")
	if err := second.Wait(); err != nil {
		t.Fatalf("second helper failed: %v\n%s", err, secondOutput.String())
	}

	got := LoadSessionPlannerDisplays(dir)
	for _, role := range []string{"first", "second"} {
		turns := got[role+".jsonl"]
		if len(turns) != 1 || len(turns[0].Messages) != 1 || turns[0].Messages[0].Content != role+" answer" {
			t.Fatalf("%s planner display lost after cross-process updates: %#v", role, got)
		}
	}
}

func TestRecordSessionPlannerDisplayDoesNotOverwriteCorruptSidecar(t *testing.T) {
	dir := t.TempDir()
	corrupt := []byte(`{"session.jsonl":[`)
	if err := os.WriteFile(SessionPlannerDisplayPath(dir), corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	err := RecordSessionPlannerDisplay(dir, filepath.Join(dir, "new.jsonl"), "prompt", []tabcore.HistoryMessage{{Role: "assistant", Content: "answer"}})
	if err == nil {
		t.Fatal("record should reject a corrupt sidecar instead of replacing it with an empty map")
	}
	got, readErr := os.ReadFile(SessionPlannerDisplayPath(dir))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if string(got) != string(corrupt) {
		t.Fatalf("corrupt sidecar was overwritten: %q", got)
	}
}

func TestRemoveSessionPlannerDisplayRetiresCorruptSidecar(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(SessionPlannerDisplayPath(dir), []byte(`{"session.jsonl":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveSessionPlannerDisplay(dir, filepath.Join(dir, "session.jsonl")); err != nil {
		t.Fatalf("remove display from corrupt sidecar: %v", err)
	}
	if _, err := os.Stat(SessionPlannerDisplayPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("corrupt sidecar should be retired during destructive cleanup, stat err = %v", err)
	}
}

func waitForPlannerDisplayTestFile(path string, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func TestRemoveDesktopSessionArtifactsPrunesPlannerDisplay(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "session.jsonl")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RecordSessionPlannerDisplay(dir, path, "prompt", []tabcore.HistoryMessage{{
		Role: "tool", ToolName: "read_file", Content: "sensitive cancelled output",
	}}); err != nil {
		t.Fatal(err)
	}
	if err := RemoveDesktopSessionArtifacts(path); err != nil {
		t.Fatal(err)
	}
	if got := SessionPlannerDisplayTurns(dir, path); len(got) != 0 {
		t.Fatalf("planner display retained after permanent session removal: %+v", got)
	}
	if _, err := os.Stat(SessionPlannerDisplayPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("empty planner display sidecar should be removed, stat err = %v", err)
	}
}

func TestPruneSessionPlannerDisplaysRemovesOnlyOrphans(t *testing.T) {
	dir := t.TempDir()
	turn := []PlannerDisplayTurn{{UserHash: MessageDisplayKey("prompt"), Messages: []tabcore.HistoryMessage{{Role: "assistant", Content: "display"}}}}
	if err := SaveSessionPlannerDisplays(dir, SessionPlannerDisplayMap{
		"live.jsonl":           turn,
		"trashed.jsonl":        turn,
		"protected.jsonl":      turn,
		"missing.jsonl":        turn,
		"sidecar.events.jsonl": turn,
	}); err != nil {
		t.Fatalf("save planner displays: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "live.jsonl"), []byte("data"), 0o644); err != nil {
		t.Fatalf("write live session: %v", err)
	}
	trashDir := filepath.Join(dir, SessionTrashDir, "trashed.jsonl")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		t.Fatalf("mkdir trash: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trashDir, "trashed.jsonl"), []byte("data"), 0o644); err != nil {
		t.Fatalf("write trashed session: %v", err)
	}

	if err := PruneSessionPlannerDisplays(dir, map[string]struct{}{"protected.jsonl": {}}); err != nil {
		t.Fatalf("prune planner displays: %v", err)
	}
	got := LoadSessionPlannerDisplays(dir)
	for _, key := range []string{"live.jsonl", "trashed.jsonl", "protected.jsonl"} {
		if got[key] == nil {
			t.Fatalf("%s planner display should be retained; got %#v", key, got)
		}
	}
	for _, key := range []string{"missing.jsonl", "sidecar.events.jsonl"} {
		if got[key] != nil {
			t.Fatalf("%s planner display should be pruned; got %#v", key, got)
		}
	}
}

func TestPruneSessionDisplaysRemovesOnlyOrphans(t *testing.T) {
	dir := t.TempDir()
	content := "expanded prompt"
	if err := SaveSessionDisplays(dir, SessionDisplayMap{
		"live.jsonl":      map[string]string{MessageDisplayKey(content): "live display"},
		"trashed.jsonl":   map[string]string{MessageDisplayKey(content): "trash display"},
		"protected.jsonl": map[string]string{MessageDisplayKey(content): "protected display"},
		"missing.jsonl":   map[string]string{MessageDisplayKey(content): "missing display"},
		"sidecar.events.jsonl": map[string]string{
			MessageDisplayKey(content): "invalid display",
		},
	}); err != nil {
		t.Fatalf("save displays: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "live.jsonl"), []byte("data"), 0o644); err != nil {
		t.Fatalf("write live session: %v", err)
	}
	trashDir := filepath.Join(dir, SessionTrashDir, "trashed.jsonl")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		t.Fatalf("mkdir trash: %v", err)
	}
	if err := os.WriteFile(filepath.Join(trashDir, "trashed.jsonl"), []byte("data"), 0o644); err != nil {
		t.Fatalf("write trashed session: %v", err)
	}

	if err := PruneSessionDisplays(dir, map[string]struct{}{"protected.jsonl": {}}); err != nil {
		t.Fatalf("prune displays: %v", err)
	}

	got := LoadSessionDisplays(dir)
	for _, key := range []string{"live.jsonl", "trashed.jsonl", "protected.jsonl"} {
		if got[key] == nil {
			t.Fatalf("%s display should be retained; got %#v", key, got)
		}
	}
	for _, key := range []string{"missing.jsonl", "sidecar.events.jsonl"} {
		if got[key] != nil {
			t.Fatalf("%s display should be pruned; got %#v", key, got)
		}
	}
}

func TestRecordSessionDisplaySkipsNoop(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "s.jsonl")
	if err := RecordSessionDisplay(dir, sessionPath, "same", "same"); err != nil {
		t.Fatalf("record display: %v", err)
	}
	if _, err := os.Stat(SessionDisplayPath(dir)); !os.IsNotExist(err) {
		t.Fatalf("noop display should not create sidecar, stat err = %v", err)
	}
}

// Task 371 (B7): a corrupt display sidecar must not look like "no names" —
// the bytes are backed up before any later read-modify-write treats the file
// as an empty baseline and wipes every display name.
func TestLoadSessionDisplaysCorruptBacksUpBytes(t *testing.T) {
	dir := t.TempDir()
	path := SessionDisplayPath(dir)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	got := LoadSessionDisplays(dir)
	if len(got) != 0 {
		t.Fatalf("corrupt sidecar should read empty, got %#v", got)
	}
	bak, err := os.ReadFile(path + ".corrupt")
	if err != nil {
		t.Fatalf("corrupt bytes must be backed up: %v", err)
	}
	if string(bak) != "{not json" {
		t.Fatalf("backup content = %q, want original bytes", bak)
	}
}

func TestRecordSessionDisplaySerializesConcurrentTabs(t *testing.T) {
	dir := t.TempDir()
	const tabs = 32
	errs := make(chan error, tabs)
	var wg sync.WaitGroup
	for i := range tabs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			path := filepath.Join(dir, fmt.Sprintf("tab-%02d.jsonl", i))
			content := fmt.Sprintf("expanded-%02d", i)
			display := fmt.Sprintf("display-%02d", i)
			errs <- RecordSessionDisplay(dir, path, content, display)
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("RecordSessionDisplay: %v", err)
		}
	}

	got := LoadSessionDisplays(dir)
	for i := range tabs {
		key := fmt.Sprintf("tab-%02d.jsonl", i)
		content := fmt.Sprintf("expanded-%02d", i)
		if display := got[key][MessageDisplayKey(content)]; display != fmt.Sprintf("display-%02d", i) {
			t.Fatalf("%s display = %q, want retained concurrent value", key, display)
		}
	}
}
