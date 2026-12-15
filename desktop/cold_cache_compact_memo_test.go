package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/config"
	"reasonix/internal/event"
)

const memoTestSize = int64(700 * 1024)

// memoHeadlessStub counts headless passes and answers with a fixed outcome
// (the terminal no-foldable class unless told otherwise).
type memoHeadlessStub struct {
	mu      sync.Mutex
	calls   []string
	outcome func(path string) error
}

func (s *memoHeadlessStub) pass(path, _ string, _ event.Sink) error {
	s.mu.Lock()
	s.calls = append(s.calls, path)
	s.mu.Unlock()
	if s.outcome != nil {
		return s.outcome(path)
	}
	return agent.ErrNoFoldableRegion
}

func (s *memoHeadlessStub) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

// newMemoTestLoop builds the loop the way the existing park-cycle tests do,
// with the memo path and the headless seam added.
func newMemoTestLoop(memoPath string, stub *memoHeadlessStub) *coldCacheCompactLoop {
	l := &coldCacheCompactLoop{
		a:         &App{},
		done:      map[string]int64{},
		parked:    map[string]int64{},
		firstSeen: map[string]int64{},
		inFlight:  map[string]bool{},
		memoPath:  memoPath,
	}
	if stub != nil {
		l.headlessPass = stub.pass
	}
	return l
}

// scanAsTick mirrors the tick body over a fixed session list: the one-time
// memo restore, then per session the decision read and the pass when
// eligible. Returns how many passes ran.
func scanAsTick(l *coldCacheCompactLoop, now time.Time, stamps map[string]int64, root string) int {
	l.ensureMemoLoaded()
	ran := 0
	for path, stamp := range stamps {
		if do, _ := l.decisionFor(path, now, stamp, memoTestSize); do {
			l.compactOne(path, root, memoTestSize, now.Sub(time.UnixMilli(stamp)), stamp)
			ran++
		}
	}
	return ran
}

// TestColdCacheMemoRestartSkipsUnchangedSessions is the tl2239 red line: a
// restart must not rescan sessions whose activity stamp the last launch
// already parked. The dual is the exit path — with the memo gone the same
// restart costs a full rescan, exactly the pre-tl2239 behaviour.
func TestColdCacheMemoRestartSkipsUnchangedSessions(t *testing.T) {
	dir := t.TempDir()
	memoPath := filepath.Join(dir, "cold-cache-compact-state.json")
	now := time.UnixMilli(1790600000000)
	stamp := now.Add(-6 * time.Hour).UnixMilli()
	stamps := map[string]int64{}
	for i := range 74 {
		stamps[filepath.Join(dir, "sessions", fmt.Sprintf("s%02d.jsonl", i))] = stamp
	}

	// Launch 1: nothing parked yet — every eligible session gets one pass.
	stubA := &memoHeadlessStub{}
	if ran := scanAsTick(newMemoTestLoop(memoPath, stubA), now, stamps, dir); ran != 74 {
		t.Fatalf("first launch ran %d passes, want 74", ran)
	}
	if memo := loadColdCacheMemo(memoPath); len(memo.Parked) != 74 {
		t.Fatalf("memo holds %d parked stamps after launch 1, want 74", len(memo.Parked))
	}

	// Launch 2 (restart, stamps unchanged): zero passes.
	stubB := &memoHeadlessStub{}
	if ran := scanAsTick(newMemoTestLoop(memoPath, stubB), now.Add(10*time.Minute), stamps, dir); ran != 0 || stubB.count() != 0 {
		t.Fatalf("restart rescanned %d unchanged sessions (passes=%d), want 0", ran, stubB.count())
	}

	// Launch 3: three sessions saw real activity while the app was down.
	changed := map[string]int64{}
	i := 0
	for path, at := range stamps {
		if i < 3 {
			at += int64(5 * time.Minute / time.Millisecond)
		}
		changed[path] = at
		i++
	}
	if ran := scanAsTick(newMemoTestLoop(memoPath, &memoHeadlessStub{}), now.Add(20*time.Minute), changed, dir); ran != 3 {
		t.Fatalf("restart with 3 changed stamps ran %d passes, want 3", ran)
	}

	// Dual: the memo is lost (or never existed) — the full rescan is back.
	if err := os.Remove(memoPath); err != nil {
		t.Fatal(err)
	}
	if ran := scanAsTick(newMemoTestLoop(memoPath, &memoHeadlessStub{}), now.Add(30*time.Minute), stamps, dir); ran != 74 {
		t.Fatalf("without the memo the restart ran %d passes, want 74 (exit path must degrade to a full rescan)", ran)
	}
}

// TestColdCacheMemoDoneSurvivesRestart: a successful pass is remembered per
// activity stamp across a restart ("already compacted this cooling window"),
// and new activity re-arms it.
func TestColdCacheMemoDoneSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	memoPath := filepath.Join(dir, "cold-cache-compact-state.json")
	now := time.UnixMilli(1790600000000)
	stamp := now.Add(-6 * time.Hour).UnixMilli()
	path := filepath.Join(dir, "sessions", "done.jsonl")

	stubA := &memoHeadlessStub{outcome: func(string) error { return nil }}
	if ran := scanAsTick(newMemoTestLoop(memoPath, stubA), now, map[string]int64{path: stamp}, dir); ran != 1 {
		t.Fatalf("first launch ran %d passes, want 1", ran)
	}
	if memo := loadColdCacheMemo(memoPath); memo.Done[path] != stamp {
		t.Fatalf("memo does not hold the done stamp: %+v", memo.Done)
	}
	stubB := &memoHeadlessStub{}
	loopB := newMemoTestLoop(memoPath, stubB)
	// decisionFor reads the in-memory tables directly; the one-time restore
	// that the real tick performs before any decision must be mirrored here.
	loopB.ensureMemoLoaded()
	if do, why := loopB.decisionFor(path, now.Add(10*time.Minute), stamp, memoTestSize); do || why != "already compacted this cooling window" {
		t.Fatalf("restart must keep the done stamp: do=%v why=%q", do, why)
	}
	if do, why := loopB.decisionFor(path, now.Add(10*time.Minute), stamp+1, memoTestSize); !do {
		t.Fatalf("new activity must re-arm a done session, why=%q", why)
	}
	if stubB.count() != 0 {
		t.Fatalf("restart ran %d passes on a done session, want 0", stubB.count())
	}
}

// TestColdCacheMemoBumpedStampScansOncePerStamp injects the evict/snapshot
// write that bumps LastActivityAt. Under the unchanged re-arm premise the
// bump first resets the idle clock (no pass while the session is not idle),
// and once idle again the new stamp costs exactly one pass — across restarts.
func TestColdCacheMemoBumpedStampScansOncePerStamp(t *testing.T) {
	dir := t.TempDir()
	memoPath := filepath.Join(dir, "cold-cache-compact-state.json")
	now := time.UnixMilli(1790600000000)
	path := filepath.Join(dir, "sessions", "big.jsonl")
	if ran := scanAsTick(newMemoTestLoop(memoPath, &memoHeadlessStub{}), now, map[string]int64{path: now.Add(-6 * time.Hour).UnixMilli()}, dir); ran != 1 {
		t.Fatalf("launch 1 ran %d passes, want 1", ran)
	}

	// The snapshot write lands: the activity stamp moves to "now".
	bumped := now.Add(10 * time.Minute).UnixMilli()
	for k := 1; k <= 29; k++ {
		at := now.Add(time.Duration(k+1) * 10 * time.Minute)
		if ran := scanAsTick(newMemoTestLoop(memoPath, &memoHeadlessStub{}), at, map[string]int64{path: bumped}, dir); ran != 0 {
			t.Fatalf("tick %d inside the idle window after the bump ran %d passes, want 0", k, ran)
		}
	}
	// Idle again (5h past the bump): exactly one pass, then parked for good.
	for k := 30; k <= 40; k++ {
		at := now.Add(time.Duration(k+1) * 10 * time.Minute)
		want := 0
		if k == 30 {
			want = 1
		}
		if ran := scanAsTick(newMemoTestLoop(memoPath, &memoHeadlessStub{}), at, map[string]int64{path: bumped}, dir); ran != want {
			t.Fatalf("tick %d after the bump ran %d passes, want %d (one pass per activity stamp)", k, ran, want)
		}
	}
}

// TestColdCacheTickTouchesMemoOnlyWhenSwitchOn wires the restore into the
// real tick: the OFF tick returns at the switch and never reads the memo;
// the first ON tick restores it.
func TestColdCacheTickTouchesMemoOnlyWhenSwitchOn(t *testing.T) {
	rebuildFallbackTestConfig(t)
	memoPath := filepath.Join(t.TempDir(), "cold-cache-compact-state.json")
	now := time.UnixMilli(1790600000000)
	stamp := now.Add(-6 * time.Hour).UnixMilli()
	parked := filepath.Join(t.TempDir(), "sessions", "parked.jsonl")
	if err := saveColdCacheMemo(memoPath, coldCacheCompactMemo{
		Version: coldCacheMemoVersion, Parked: map[string]int64{parked: stamp},
	}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(memoPath)
	if err != nil {
		t.Fatal(err)
	}

	loop := newMemoTestLoop(memoPath, nil)
	loop.a = NewApp()
	loop.tick(now)
	if loop.memoLoaded || len(loop.parked) != 0 {
		t.Fatalf("switch-OFF tick must not read the memo: loaded=%v parked=%d", loop.memoLoaded, len(loop.parked))
	}
	if after, _ := os.ReadFile(memoPath); string(after) != string(before) {
		t.Fatal("switch-OFF tick rewrote the memo file")
	}

	cfg := config.Default()
	cfg.DefaultModel = "ds/deepseek-v4-pro"
	cfg.Providers = []config.ProviderEntry{{
		Name: "ds", Kind: "openai", BaseURL: "https://api.deepseek.com",
		Model: "deepseek-v4-pro", APIKeyEnv: "REASONIX_TEST_KEY",
	}}
	cfg.Agent.ExperimentalColdCacheCompact = true
	if err := cfg.SaveTo(config.UserConfigPath()); err != nil {
		t.Fatalf("save config: %v", err)
	}
	if knobs := loadColdCacheCompactConfig(); !knobs.Enabled {
		t.Fatalf("test config should read the switch on: %+v", knobs)
	}
	loop.tick(now)
	if !loop.memoLoaded || loop.parked[parked] != stamp {
		t.Fatalf("switch-ON tick must restore the memo: loaded=%v parked=%d", loop.memoLoaded, len(loop.parked))
	}
}

// TestColdCacheMemoLoadFallbacks: anything missing, corrupt or from another
// schema version reads as empty maps, and a saved memo round-trips.
func TestColdCacheMemoLoadFallbacks(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if body != "" {
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return path
	}
	cases := []struct {
		name string
		path string
	}{
		{"empty path", ""},
		{"missing file", write("none.json", "")},
		{"corrupt json", write("corrupt.json", "{not json")},
		{"wrong version", write("v99.json", `{"version":99,"parked":{"a":1}}`)},
		{"null maps", write("null.json", `{"version":1,"parked":null,"done":null}`)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			memo := loadColdCacheMemo(c.path)
			if memo.Version != coldCacheMemoVersion || len(memo.Parked) != 0 || len(memo.Done) != 0 || memo.Parked == nil || memo.Done == nil {
				t.Fatalf("must read as empty usable maps: %+v", memo)
			}
		})
	}
	round := filepath.Join(dir, "round.json")
	if err := saveColdCacheMemo(round, coldCacheCompactMemo{
		Version: coldCacheMemoVersion, Parked: map[string]int64{"a": 5}, Done: map[string]int64{"b": 6},
	}); err != nil {
		t.Fatal(err)
	}
	got := loadColdCacheMemo(round)
	if got.Version != coldCacheMemoVersion || got.Parked["a"] != 5 || got.Done["b"] != 6 || len(got.Parked) != 1 || len(got.Done) != 1 {
		t.Fatalf("round trip drifted: %+v", got)
	}
	// A nil-map memo saves and reloads as empty maps (never nil downstream).
	if err := saveColdCacheMemo(round, coldCacheCompactMemo{}); err != nil {
		t.Fatal(err)
	}
	if got := loadColdCacheMemo(round); got.Parked == nil || got.Done == nil {
		t.Fatalf("nil maps must reload usable: %+v", got)
	}
}

// TestColdCacheMemoSavePrunesDeadAndCaps bounds the memo: dead paths go once
// the entry count passes the prune threshold, and the hard cap keeps the
// newest activity stamps.
func TestColdCacheMemoSavePrunesDeadAndCaps(t *testing.T) {
	oldPruneFrom, oldMax := coldCacheMemoPruneFrom, coldCacheMemoMaxStamps
	t.Cleanup(func() { coldCacheMemoPruneFrom, coldCacheMemoMaxStamps = oldPruneFrom, oldMax })
	coldCacheMemoPruneFrom, coldCacheMemoMaxStamps = 8, 20

	dir := t.TempDir()
	memoPath := filepath.Join(dir, "memo.json")
	dead := func(n int) map[string]int64 {
		out := map[string]int64{}
		for i := range n {
			out[filepath.Join(dir, "gone", fmt.Sprintf("s%d.jsonl", i))] = int64(i)
		}
		return out
	}
	// Under the threshold nothing is stat'ed: dead entries stay.
	if err := saveColdCacheMemo(memoPath, coldCacheCompactMemo{Parked: dead(5)}); err != nil {
		t.Fatal(err)
	}
	if got := loadColdCacheMemo(memoPath); len(got.Parked) != 5 {
		t.Fatalf("under the prune threshold dead entries must stay, got %d", len(got.Parked))
	}
	// Over the threshold dead entries are dropped, live ones stay.
	live := map[string]int64{}
	for i := range 3 {
		path := filepath.Join(dir, "sessions", fmt.Sprintf("live%d.jsonl", i))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		live[path] = int64(100 + i)
	}
	memo := coldCacheCompactMemo{Parked: dead(10), Done: map[string]int64{}}
	for path, at := range live {
		memo.Done[path] = at
	}
	if err := saveColdCacheMemo(memoPath, memo); err != nil {
		t.Fatal(err)
	}
	if got := loadColdCacheMemo(memoPath); len(got.Parked) != 0 || len(got.Done) != 3 {
		t.Fatalf("dead entries must go and live ones stay: parked=%d done=%d", len(got.Parked), len(got.Done))
	}
	// Over the cap: the newest stamps survive, split across both maps.
	over := coldCacheCompactMemo{Parked: map[string]int64{}, Done: map[string]int64{}}
	for i := range 30 {
		path := filepath.Join(dir, "sessions", fmt.Sprintf("cap%d.jsonl", i))
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			over.Parked[path] = int64(i)
		} else {
			over.Done[path] = int64(i)
		}
	}
	if err := saveColdCacheMemo(memoPath, over); err != nil {
		t.Fatal(err)
	}
	got := loadColdCacheMemo(memoPath)
	total := len(got.Parked) + len(got.Done)
	if total != coldCacheMemoMaxStamps {
		t.Fatalf("cap not enforced: %d entries, want %d", total, coldCacheMemoMaxStamps)
	}
	for _, stamps := range []map[string]int64{got.Parked, got.Done} {
		for _, at := range stamps {
			if at < 10 {
				t.Fatalf("the oldest stamps must be dropped first, kept stamp %d", at)
			}
		}
	}
}

// TestColdCacheMemoEmptyPathIsMemoryOnly: a loop without a memo path (the
// struct-literal form the existing tests use) keeps the pure in-memory
// behaviour and writes nothing.
func TestColdCacheMemoEmptyPathIsMemoryOnly(t *testing.T) {
	isolateDesktopUserDirs(t)
	loop := newMemoTestLoop("", &memoHeadlessStub{})
	now := time.UnixMilli(1790600000000)
	stamp := now.Add(-6 * time.Hour).UnixMilli()
	loop.parkNoFoldable("/x/parked.jsonl", stamp)
	loop.markDone("/x/done.jsonl", stamp)
	if loop.parked["/x/parked.jsonl"] != stamp || loop.done["/x/done.jsonl"] != stamp || loop.memoLoaded {
		t.Fatalf("memory-only loop must keep stamps in memory and stay unloaded: loaded=%v", loop.memoLoaded)
	}
	if ran := scanAsTick(loop, now, map[string]int64{"/x/parked.jsonl": stamp}, t.TempDir()); ran != 0 {
		t.Fatalf("in-memory park must still skip, ran %d", ran)
	}
	if _, err := os.Stat(coldCacheMemoPath()); !os.IsNotExist(err) {
		t.Fatalf("a memory-only loop must not write the memo file, stat err=%v", err)
	}
}

// TestColdCacheMemoSaveFailureStaysInMemory: an unwritable memo location is
// logged once and never surfaces — the stamps stay in memory.
func TestColdCacheMemoSaveFailureStaysInMemory(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	loop := newMemoTestLoop(filepath.Join(blocker, "memo.json"), nil)
	loop.parkNoFoldable("/a.jsonl", 1)
	loop.parkNoFoldable("/b.jsonl", 2)
	if loop.parked["/a.jsonl"] != 1 || loop.parked["/b.jsonl"] != 2 {
		t.Fatalf("stamps must stay in memory after a failed save: %+v", loop.parked)
	}
	if loop.memoSaveErr == "" {
		t.Fatal("a failed save must be recorded for log de-duplication")
	}
}
