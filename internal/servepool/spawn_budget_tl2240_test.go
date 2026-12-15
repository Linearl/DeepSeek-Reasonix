package servepool

// tl2240: the fixed 30s spawn budget cannot cover a cold model-class serve
// start (GC 真机 A-1: qwen27b serve needs >30s, the single request hit the
// 30s wall and came back 503 after 31s). Three pinned fixes, all tested
// break-me-red here:
//
//  1. DefaultSpawnTimeout 30s → 120s — the first cold request must succeed
//     outright for qwen27b-class starts (~3× headroom, the task-1049 ratio).
//  2. Dead-serve fail-fast — the spawn wait loop now checks processAlive, so
//     a serve that dies before binding (port conflict, panic) fails in
//     sub-seconds instead of riding out the whole (now larger) budget. This
//     is what makes raising the default affordable: real failures stay fast.
//  3. Adaptive per-project budget — a spawn that timed out doubles the next
//     attempt's budget (capped), a successful spawn records its measured
//     elapsed so later cold starts start from measured×2+5s. Even if the
//     static default is still short on some machine, the SECOND request
//     succeeds — the old code failed identically forever.
//
// Under pre-fix code: test 1 fails on the 30s constant, tests 2 fails on the
// full-budget wait, and tests 3/4 fail because the second attempt times out
// again at the same fixed budget — exactly the "second request still 503s"
// defect surface injected at test scale (1000ms budget vs a ~1.5-1.8s helper
// start, the budget-vs-real-cold-start shape of 30s vs qwen27b).

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestDefaultSpawnTimeoutCoversSlowModelColdStart pins fix 1. The constant is
// the ONLY thing standing between a qwen27b-class first request and a 503:
// nothing else knows the start is slow until a spawn has actually completed.
func TestDefaultSpawnTimeoutCoversSlowModelColdStart(t *testing.T) {
	if DefaultSpawnTimeout < 120*time.Second {
		t.Fatalf("DefaultSpawnTimeout = %s, want ≥120s (tl2240: qwen27b-class cold start >30s must fit the FIRST request's budget; pre-fix 30s hit the wall at 31s)", DefaultSpawnTimeout)
	}
}

// TestSpawnFailsFastWhenServeDies pins fix 2: a serve that exits without ever
// writing the port file must fail the spawn immediately, not after the whole
// budget. Pre-fix the loop polled only the port file, so this Open rode out
// the full 3s override; post-fix it returns well inside it, with the serve's
// captured output in the error.
func TestSpawnFailsFastWhenServeDies(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_SERVEPOOL_HELPER_EXIT_NOW", "1")
	root := t.TempDir()
	m, err := NewManager(Config{
		ReasonixBin:  self,
		ProjectRoots: []string{root},
		SpawnTimeout: 3 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)

	start := time.Now()
	err = m.Open(WorkspaceSlug(root))
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("Open = nil, want failure for a serve that died before ready")
	}
	if !strings.Contains(err.Error(), "exited before becoming ready") {
		t.Fatalf("error = %q, want the dead-serve fail-fast wording", err)
	}
	if !strings.Contains(err.Error(), "SERVEPOOL1049 fake serve output") {
		t.Fatalf("error = %q, want it to carry the captured serve output", err)
	}
	if elapsed >= 3*time.Second {
		t.Fatalf("Open returned after %s, want fail-fast well before the 3s budget (pre-fix: the wait loop cannot see the dead process)", elapsed.Round(time.Millisecond))
	}
}

// TestSpawnBudgetAdaptsAfterTimeout pins fix 3 (the core tl2240 red twin):
// inject "budget < real cold start" at test scale (1000ms budget vs a helper
// whose measured ready time is ~1.5-1.8s including process-start overhead —
// the 30s-vs-qwen27b shape). The FIRST attempt must still fail (that is the
// honest injected old defect), but the SECOND attempt must succeed on the
// adapted budget. Pre-fix code has a fixed budget, so the second attempt
// fails with the identical timeout — this is exactly the "user retries and
// hits 503 forever" surface. Parameter shape: the doubled budget must clear
// the real ready time with margin (measured helper overhead on Windows is
// ~0.5s on top of the sleep), hence 1000ms→2000ms against ~1.75s worst.
func TestSpawnBudgetAdaptsAfterTimeout(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_SERVEPOOL_HELPER_SLOW_READY_MS", "1000")
	root := t.TempDir()
	m, err := NewManager(Config{
		ReasonixBin:  self,
		ProjectRoots: []string{root},
		SpawnTimeout: 1000 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	id := WorkspaceSlug(root)

	// Attempt 1: the injected defect surface — 1000ms budget < ~1.5s start.
	if err := m.Open(id); err == nil {
		t.Fatal("first Open = nil, want the injected timeout (budget must be genuinely too short for the red twin to mean anything)")
	}

	// Attempt 2: adaptive budget (1000ms → doubled 2000ms) covers the ~1.5s
	// start. Pre-fix: fixed budget, identical timeout again.
	if err := m.Open(id); err != nil {
		t.Fatalf("second Open = %v, want success on the adapted budget (pre-fix: the budget never adapts, every retry hits the same wall)", err)
	}
	if port := m.Port(id); port == 0 {
		t.Fatal("Port = 0 after the adapted spawn succeeded, want the running serve's port")
	}
	m.mu.Lock()
	budget := m.projects[id].spawnBudget
	m.mu.Unlock()
	if budget < 2*time.Second {
		t.Fatalf("learned spawnBudget = %s, want ≥ the doubled 2000ms after a timeout", budget)
	}
}

// TestSpawnBudgetLearnsFromMeasuredElapsed pins the success-half of fix 3:
// after a slow-but-successful spawn, the learned budget must be at least
// measured×2+5s, so a later cold start (idle reclaim → next visit) never
// retries with a budget below what this model actually needed.
func TestSpawnBudgetLearnsFromMeasuredElapsed(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_SERVEPOOL_HELPER_SLOW_READY_MS", "400")
	root := t.TempDir()
	m, err := NewManager(Config{
		ReasonixBin:  self,
		ProjectRoots: []string{root},
		SpawnTimeout: 10 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	id := WorkspaceSlug(root)
	if err := m.Open(id); err != nil {
		t.Fatalf("Open = %v, want success", err)
	}
	m.mu.Lock()
	budget := m.projects[id].spawnBudget
	m.mu.Unlock()
	// ~400ms measured → 2×+5s floor ≈ 5.8s. Allow scheduling slop on the low
	// side but the floor must stay well above the 10s config default's
	// irrelevant — what matters is the floor formula, not the config value.
	if budget < 5*time.Second {
		t.Fatalf("learned spawnBudget = %s, want ≥ measured(~400ms)×2+5s ≈ 5.8s", budget)
	}
	if budget > maxSpawnBudget {
		t.Fatalf("learned spawnBudget = %s, want capped at %s", budget, maxSpawnBudget)
	}
}

// TestGatewayColdStartSecondAttemptSucceeds is the tl2240 acceptance probe at
// the gateway surface: the same injected slow-start shape through POST
// /projects/open — first request 503s inside the injected budget, the retry
// must come back 200 running (pre-fix: 503 again, forever).
func TestGatewayColdStartSecondAttemptSucceeds(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REASONIX_SERVEPOOL_HELPER_SLOW_READY_MS", "1000")
	root := t.TempDir()
	m, err := NewManager(Config{
		ReasonixBin:  self,
		ProjectRoots: []string{root},
		SpawnTimeout: 1000 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	g := NewGateway(m, "secret")
	ts := httptest.NewServer(g)
	defer ts.Close()
	id := WorkspaceSlug(root)

	openProject := func() *http.Response {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/projects/open", strings.NewReader(`{"id":"`+id+`"}`))
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := openProject()
	bodyBytes, _ := io.ReadAll(resp.Body)
	body := string(bodyBytes)
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("first open status = %d body=%s, want the injected 503 (budget 1000ms < ~1.5s start)", resp.StatusCode, body)
	}
	resp.Body.Close()

	resp = openProject()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second open status = %d, want 200 on the adapted budget (pre-fix: fixed budget → 503 on every retry)", resp.StatusCode)
	}
	if b, _ := io.ReadAll(resp.Body); !strings.Contains(string(b), "running") {
		t.Fatalf("second open body = %q, want the running status", b)
	}
}
