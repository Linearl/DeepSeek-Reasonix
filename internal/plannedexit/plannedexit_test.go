package plannedexit

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// isolate pins the registry to a fresh temp dir for one test.
func isolate(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "diagnostics")
	restore := SetDirForTest(dir)
	t.Cleanup(restore)
	return dir
}

func readEntries(t *testing.T) []Entry {
	t.Helper()
	body, err := os.ReadFile(Path())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		t.Fatalf("read registry: %v", err)
	}
	var reg registry
	if err := json.Unmarshal(body, &reg); err != nil {
		t.Fatalf("parse registry: %v", err)
	}
	return reg.Entries
}

// TestRegisterVouchConsumeLifecycle walks the acceptance core: a registration
// vouches for its own PID, the consume spends it exactly once, another PID
// never vouches.
func TestRegisterVouchConsumeLifecycle(t *testing.T) {
	isolate(t)

	if err := Register(ReasonUpdatePublish, "v1.40.0"); err != nil {
		t.Fatalf("register: %v", err)
	}
	// Peek (launcher face): hit without spending.
	if _, ok := Vouch(os.Getpid()); !ok {
		t.Fatal("a fresh same-PID registration must vouch")
	}
	// Peek again: still there (read-only).
	if _, ok := Vouch(os.Getpid()); !ok {
		t.Fatal("Vouch is read-only; the entry must survive a peek")
	}
	// Consume (desktop disposition face): hit once, then gone.
	entry, ok := Consume(os.Getpid())
	if !ok {
		t.Fatal("Consume must hit the fresh registration")
	}
	if entry.Reason != ReasonUpdatePublish || entry.Detail != "v1.40.0" {
		t.Fatalf("entry fields lost: %+v", entry)
	}
	if _, ok := Consume(os.Getpid()); ok {
		t.Fatal("Consume must spend the entry: the second death of the same PID must not be excused")
	}
	// A different PID never vouches.
	if err := Register(ReasonQuit, ""); err != nil {
		t.Fatalf("register: %v", err)
	}
	if _, ok := Vouch(os.Getpid() + 100000); ok {
		t.Fatal("a different PID must never vouch")
	}
}

// TestTTLExpiryAcceptanceMatrixRow3: a registration whose exit never happened
// expires, and a real crash after expiry is NOT swallowed.
func TestTTLExpiryAcceptanceMatrixRow3(t *testing.T) {
	isolate(t)
	if err := Register(ReasonWebview2Restart, "renderer.browser_process"); err != nil {
		t.Fatalf("register: %v", err)
	}
	// Inside the TTL the entry vouches.
	if _, ok := Vouch(os.Getpid()); !ok {
		t.Fatal("entry must vouch within TTL")
	}
	// Past the TTL it must not (and the sweep drops it from the file).
	now = func() time.Time { return time.Now().Add(TTL + time.Minute) }
	t.Cleanup(func() { now = func() time.Time { return time.Now() } })
	if _, ok := Consume(os.Getpid()); ok {
		t.Fatal("an expired registration must not vouch (row 3: 到期失效，不吞后续真崩溃)")
	}
	if entries := readEntries(t); len(entries) != 0 {
		t.Fatalf("expired entries must be swept on read, got %d", len(entries))
	}
}

// TestWatermarkAcceptanceMatrixRow4: entries left between boots are bounded —
// expired ones are swept, surplus live ones are pruned oldest-first.
func TestWatermarkAcceptanceMatrixRow4(t *testing.T) {
	isolate(t)
	// Plant MaxEntries+5 live entries by direct Register (same PID is fine for
	// the watermark mechanics; distinct reasons keep them distinguishable).
	for i := 0; i < MaxEntries+5; i++ {
		if err := Register(fmt.Sprintf("stress_%d", i), ""); err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
	}
	entries := readEntries(t)
	if len(entries) > MaxEntries {
		t.Fatalf("watermark exceeded: %d entries > %d", len(entries), MaxEntries)
	}
	// The pruned entries are the OLDEST ones.
	if got := entries[0].Reason; got != "stress_5" {
		t.Fatalf("oldest entries must be pruned first; survivor[0]=%q want stress_5", got)
	}
	if got := entries[len(entries)-1].Reason; got != fmt.Sprintf("stress_%d", MaxEntries+4) {
		t.Fatalf("newest must survive; survivor[last]=%q", got)
	}
}

// TestConcurrentRegistersSameProcess: goroutine-level concurrency keeps every
// entry (no lost updates inside one process).
func TestConcurrentRegistersSameProcess(t *testing.T) {
	isolate(t)
	const n = 12
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if err := Register(fmt.Sprintf("conc_%02d", i), ""); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent register failed: %v", err)
	}
	if got := len(readEntries(t)); got != n {
		t.Fatalf("concurrent registers lost updates: %d entries, want %d", got, n)
	}
}

// TestCrossProcessConcurrentRegisters is the CLI+desktop concurrency face
// (acceptance 5): separate OS processes serializing through the file lock,
// every registration landing. The helper re-execs this test binary.
func TestCrossProcessConcurrentRegisters(t *testing.T) {
	if os.Getenv("PLANNEDEXIT_HELPER") == "" {
		isolate(t)
		dir := Dir()
		exe, err := os.Executable()
		if err != nil {
			t.Fatalf("resolve test binary: %v", err)
		}
		const procs = 4
		const each = 3
		cmds := make([]*exec.Cmd, 0, procs)
		for p := 0; p < procs; p++ {
			cmd := exec.Command(exe, "-test.run=TestPlannedExitHelperChild", "-test.v")
			cmd.Env = append(os.Environ(), "PLANNEDEXIT_HELPER=1", "PLANNEDEXIT_DIR="+dir, fmt.Sprintf("PLANNEDEXIT_SEQ=%d", p))
			cmds = append(cmds, cmd)
		}
		var wg sync.WaitGroup
		outputs := make([][]byte, procs)
		for i, cmd := range cmds {
			wg.Add(1)
			go func(i int, cmd *exec.Cmd) {
				defer wg.Done()
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Errorf("helper %d failed: %v\n%s", i, err, out)
				}
				outputs[i] = out
			}(i, cmd)
		}
		wg.Wait()
		entries := readEntries(t)
		if got := len(entries); got != procs*each {
			t.Fatalf("cross-process registers lost updates: %d entries, want %d\noutputs: %s", got, procs*each, outputs)
		}
		seen := map[string]bool{}
		for _, e := range entries {
			seen[e.Reason] = true
		}
		for p := 0; p < procs; p++ {
			for k := 0; k < each; k++ {
				want := fmt.Sprintf("proc%d_item%d", p, k)
				if !seen[want] {
					t.Fatalf("entry %q lost in cross-process race", want)
				}
			}
		}
	}
}

// TestPlannedExitHelperChild is re-exec'd by TestCrossProcessConcurrentRegisters
// in a separate OS process; it writes its share of registrations.
func TestPlannedExitHelperChild(t *testing.T) {
	if os.Getenv("PLANNEDEXIT_HELPER") == "" {
		t.Skip("helper-only process (never silently skipped in production suites: this SKIP only fires when the parent did not arm the helper env)")
	}
	dir := os.Getenv("PLANNEDEXIT_DIR")
	if dir == "" {
		t.Fatal("PLANNEDEXIT_DIR missing")
	}
	restore := SetDirForTest(dir)
	defer restore()
	seq := os.Getenv("PLANNEDEXIT_SEQ")
	for k := 0; k < 3; k++ {
		if err := Register(fmt.Sprintf("proc%s_item%d", seq, k), "helper"); err != nil {
			t.Fatalf("helper register: %v", err)
		}
	}
}

// TestCorruptAndFutureRegistryFilesFailClosed: an unreadable or future-schema
// file never vouches, and a read never destroys it (only a real write may).
func TestCorruptAndFutureRegistryFilesFailClosed(t *testing.T) {
	isolate(t)
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	path := Path()
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := Vouch(os.Getpid()); ok {
		t.Fatal("a corrupt registry must never vouch (fail-closed)")
	}
	body, _ := os.ReadFile(path)
	if string(body) != "{not json" {
		t.Fatal("a read must not rewrite a file it cannot parse")
	}
	// Future schema: preserved on read, replaced only by a real write.
	future := []byte(`{"schemaVersion":99,"entries":[{"pid":1,"at":"2026-01-01T00:00:00Z","reason":"x"}]}`)
	if err := os.WriteFile(path, future, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := Vouch(1); ok {
		t.Fatal("a future-schema registry must never vouch")
	}
	if body, _ := os.ReadFile(path); !strings.Contains(string(body), `"schemaVersion":99`) {
		t.Fatal("a read must preserve a future-schema file verbatim")
	}
	// A real write (Register) replaces it — a missing registration costs a
	// false crash, a spent entry costs nothing.
	if err := Register(ReasonQuit, ""); err != nil {
		t.Fatalf("register over future schema: %v", err)
	}
	entries := readEntries(t)
	if len(entries) != 1 || entries[0].Reason != ReasonQuit {
		t.Fatalf("Register must write a parseable v1 registry, got %+v", entries)
	}
}

// TestUnregisterRollback: a registration whose exit never happened (relaunch
// failure) must be withdrawable so the process's later real death reports.
func TestUnregisterRollback(t *testing.T) {
	isolate(t)
	if err := Register(ReasonWebview2Restart, "will_fail"); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := Unregister(ReasonWebview2Restart); err != nil {
		t.Fatalf("unregister: %v", err)
	}
	if _, ok := Vouch(os.Getpid()); ok {
		t.Fatal("an unregistered entry must not vouch")
	}
	if entries := readEntries(t); len(entries) != 0 {
		t.Fatalf("unregister must remove the entry, got %d", len(entries))
	}
	// Unregister only the caller's own (pid, reason) pair.
	other := filepath.Join(t.TempDir(), "other")
	restore := SetDirForTest(other)
	defer restore()
	_ = os.MkdirAll(other, 0o700)
	// Simulate a same-reason entry from another PID via direct file write.
	body, _ := json.Marshal(&registry{SchemaVersion: SchemaVersion, Entries: []Entry{{
		PID: os.Getpid() + 1, At: time.Now().UTC().Format(time.RFC3339Nano), Reason: ReasonWebview2Restart,
	}}})
	if err := os.WriteFile(Path(), body, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Unregister(ReasonWebview2Restart); err != nil {
		t.Fatalf("unregister: %v", err)
	}
	if entries := readEntries(t); len(entries) != 1 {
		t.Fatal("unregister must not touch another PID's entry")
	}
}

// TestZeroPIDNeverVouches guards the pid<=0 degenerate input.
func TestZeroPIDNeverVouches(t *testing.T) {
	isolate(t)
	if _, ok := Vouch(0); ok {
		t.Fatal("pid<=0 must never vouch")
	}
	if _, ok := Consume(-1); ok {
		t.Fatal("pid<=0 must never consume")
	}
}
