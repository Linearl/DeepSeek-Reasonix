package effort

import (
	"errors"
	"sync"
	"testing"
	"time"

	"reasonix/desktop/internal/desktop/tabcore"
	"reasonix/internal/config"
	"reasonix/internal/control"
)

// tl2087 域包机器单测：Fetcher 读机器与 Switcher 合并语义的核心对偶（假宿主
// 注入，无磁盘 I/O）。根 effort_fetch_test.go / effort_fetch_tl1702_test.go /
// async_effort_rebuild_test.go 继续经真实 App 把守集成面。

// ── FetchHost 假宿主 ─────────────────────────────────────────────────────────

type fakeFetchHost struct {
	FetchHost // 未覆写方法即 nil-panic：用例只允许触达声明面
	fp        Fingerprint
	compute   func(tabID string) EffortInfo
	notices   []string
}

func (h *fakeFetchHost) Compute(tabID string) EffortInfo { return h.compute(tabID) }
func (h *fakeFetchHost) FingerprintOf(string) Fingerprint {
	return h.fp
}
func (h *fakeFetchHost) CompactionRunning(string) bool          { return false }
func (h *fakeFetchHost) BeginReadPhase(string) uint64           { return 1 }
func (h *fakeFetchHost) FinishReadPhase(string, uint64)         {}
func (h *fakeFetchHost) PhaseTrailString(string, uint64) string { return "" }
func (h *fakeFetchHost) MarkReadTimedOut(string, uint64)        {}
func (h *fakeFetchHost) ReadAfterTimeout(string) bool           { return false }
func (h *fakeFetchHost) Notice(_, msg string)                   { h.notices = append(h.notices, msg) }

func infoFor(level string) EffortInfo {
	return EffortInfo{Supported: true, Current: level, Levels: []string{"low", "high"}}
}

// Fetcher: a fresh fingerprint-matched entry serves instantly without a
// synchronous compute (task-1161 fast path), and a fingerprint bust forces
// the synchronous read (a switched-to value can never be answered with the
// pre-switch one).
func TestFetcherFreshServeAndFingerprintBust(t *testing.T) {
	f := NewFetcher()
	h := &fakeFetchHost{compute: func(string) EffortInfo { return infoFor("low") }}
	if got := f.ForTab(h, "t1"); got.Current != "low" {
		t.Fatalf("first read = %q, want low", got.Current)
	}
	// Fresh + matching: serve from cache even when the source now hangs.
	h.compute = func(string) EffortInfo { time.Sleep(5 * time.Second); return infoFor("high") }
	f.ReadLimitOverride = 30 * time.Millisecond
	started := time.Now()
	if got := f.ForTab(h, "t1"); got.Current != "low" {
		t.Fatalf("fast-path read = %q, want cached low", got.Current)
	}
	if time.Since(started) >= f.ReadLimit() {
		t.Fatal("fast-path read waited out the cap; want an instant serve")
	}
	// Fingerprint bust: the tab moved (effort switch) — the fast path is
	// dead, the read goes synchronous and serves the NEW value.
	h.fp = Fingerprint{ModelRef: "m2"}
	h.compute = func(string) EffortInfo { return infoFor("high") }
	if got := f.ForTab(h, "t1"); got.Current != "high" {
		t.Fatalf("post-bust read = %q, want synchronous high", got.Current)
	}
}

// Fetcher.Store: a completed read whose fingerprint went stale mid-flight is
// dropped (value semantics — the entry must not advertise the new state with
// the old value).
func TestFetcherStoreDropsStaleFingerprint(t *testing.T) {
	f := NewFetcher()
	h := &fakeFetchHost{fp: Fingerprint{ModelRef: "m1"}}
	f.Store(h, "t1", infoFor("low"), Fingerprint{ModelRef: "m0"})
	if _, _, ok := f.CachedEffortForTab("t1"); ok {
		t.Fatal("stale-fingerprint entry must be dropped, not stored")
	}
	f.Store(h, "t1", infoFor("low"), h.fp)
	if info, _, ok := f.CachedEffortForTab("t1"); !ok || info.Current != "low" {
		t.Fatalf("matching entry not stored: %+v ok=%v", info, ok)
	}
}

// ── SwitchHost 假宿主（合并/排水对偶）───────────────────────────────────────

type fakeSwitchHost struct {
	SwitchHost // 未覆写方法即 nil-panic：用例只走到声明覆盖面
	tab        *tabcore.WorkspaceTab
	spawns     int
	acquires   int
	release    chan struct{} // 非nil时：AcquireRebuildLocks 阻塞直至关闭
	applying   int
	settled    int
	warns      []string
	mu         sync.Mutex
}

func (h *fakeSwitchHost) TabByID(tabID string) *tabcore.WorkspaceTab {
	if tabID == "t1" {
		return h.tab
	}
	return nil
}

func (h *fakeSwitchHost) SerializeWithSwitchLocks(_ *tabcore.WorkspaceTab, fn func() (bool, error)) (bool, error) {
	return fn()
}

func (h *fakeSwitchHost) AcquireRebuildLocks(_ *tabcore.WorkspaceTab) func() {
	h.mu.Lock()
	h.acquires++
	ch := h.release
	h.mu.Unlock()
	if ch != nil {
		<-ch
	}
	return func() {}
}

func (h *fakeSwitchHost) ControllerForTab(*tabcore.WorkspaceTab) control.SessionAPI { return nil }
func (h *fakeSwitchHost) ActiveWorkError(*tabcore.WorkspaceTab) error               { return nil }
func (h *fakeSwitchHost) ReconciledSessionPath(*tabcore.WorkspaceTab) string        { return "" }
func (h *fakeSwitchHost) CurrentSessionPath(*tabcore.WorkspaceTab) string           { return "" }
func (h *fakeSwitchHost) TabGone(*tabcore.WorkspaceTab) bool                        { return false }
func (h *fakeSwitchHost) DeferredRebuildSequence(string) uint64                     { return 0 }
func (h *fakeSwitchHost) EnsureTabWorkspace(*tabcore.WorkspaceTab) error {
	return errors.New("boom: workspace refused")
}

func (h *fakeSwitchHost) CurrentEntryForTab(string) (*config.ProviderEntry, error) {
	return &config.ProviderEntry{
		Name: "p", Kind: "openai", Model: "m",
		ReasoningProtocol: "openai",
		SupportedEfforts:  []string{"low", "high"},
	}, nil
}

func (h *fakeSwitchHost) GoSafe(_ string, fn func()) {
	h.mu.Lock()
	h.spawns++
	h.mu.Unlock()
	go fn()
}

func (h *fakeSwitchHost) NotifyApplying(*tabcore.WorkspaceTab) {
	h.mu.Lock()
	h.applying++
	h.mu.Unlock()
}

func (h *fakeSwitchHost) NotifySettled(*tabcore.WorkspaceTab) {
	h.mu.Lock()
	h.settled++
	h.mu.Unlock()
}

func (h *fakeSwitchHost) WarnTab(tabID, msg string) {
	h.mu.Lock()
	h.warns = append(h.warns, tabID+":"+msg)
	h.mu.Unlock()
}

// SetForTab + async coalescing: a second switch while the fallback rebuild is
// in flight coalesces onto the running goroutine (one spawn, latest level
// wins); the drain rebuilds for the coalesced level and the error path
// settles the applying transition and clears the pending entry.
func TestSwitcherAsyncCoalesceLatestWins(t *testing.T) {
	h := &fakeSwitchHost{tab: &tabcore.WorkspaceTab{ID: "t1"}}
	h.release = make(chan struct{})
	s := NewSwitcher()

	if err := s.SetForTab(h, "t1", "low"); err != nil {
		t.Fatalf("first switch: %v", err)
	}
	waitFor(t, func() bool { return s.RebuildInFlight("t1") }, "pending entry registration")
	// Determinism: wait until the drain goroutine is blocked inside the
	// rebuild locks (Latest "low" already consumed), so the coalesced write
	// lands after the consumption, not before it.
	waitFor(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.acquires == 1
	}, "drain goroutine reaching the rebuild locks")
	// Second switch mid-rebuild: coalesces onto the running goroutine.
	if err := s.SetForTab(h, "t1", "high"); err != nil {
		t.Fatalf("coalesced switch: %v", err)
	}
	h.mu.Lock()
	spawns, acquires := h.spawns, h.acquires
	h.mu.Unlock()
	if spawns != 1 {
		t.Fatalf("goroutines spawned = %d, want 1 (coalesce did not collapse)", spawns)
	}
	if acquires != 1 {
		t.Fatalf("rebuild attempts so far = %d, want 1", acquires)
	}

	// Release the blocked rebuild: it fails (EnsureTabWorkspace) and the
	// drain takes the settle path. 原语义保持（tl1388）：失败的重建拆除
	// pending 条目——合流的 latest level 随之丢弃（不排队新 goroutine）。
	close(h.release)
	waitFor(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.warns) > 0 && !s.RebuildInFlight("t1")
	}, "settle path + pending clear")
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.RebuildInFlight("t1") {
		t.Fatal("pending entry not cleared after the failed drain")
	}
	if h.acquires != 1 {
		t.Fatalf("rebuild attempts = %d, want 1 (the error drain tears down the entry; the coalesced level is dropped with it)", h.acquires)
	}
	if h.applying != 2 {
		t.Fatalf("applying transitions = %d, want 2 (one per switch call)", h.applying)
	}
	if h.settled != 1 {
		t.Fatalf("settled transitions = %d, want 1 (the failed rebuild's backstop)", h.settled)
	}
	if len(h.warns) != 1 || h.warns[0] != "t1:effort: boom: workspace refused" {
		t.Fatalf("warns = %v, want the settle-path warn", h.warns)
	}
}

// SetForTab: an unknown non-empty tab id refuses with the tab-not-found error
// (binding contract).
func TestSwitcherUnknownTabRefusal(t *testing.T) {
	h := &fakeSwitchHost{}
	s := NewSwitcher()
	err := s.SetForTab(h, "nope", "high")
	if err == nil || err.Error() != `tab "nope" not found` {
		t.Fatalf("err = %v, want tab not found", err)
	}
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("condition not met in time: %s", what)
}
