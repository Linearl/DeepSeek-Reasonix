package main

// tl1868 同 root 冷装配错峰串行化的验收面。验收矩阵（先于实现定稿）：
//
//	A1 同 root 并发冷装配只允许 1 路冷建，其余等首个 store 后转 hit
//	   ——对应 20261129 08:49 日志实证的「3 tab 并行全 miss、各付 ~30s
//	   prompt 冷路径」形态消失；池命中即 prompt ≤100ms 的机制本体。
//	A2 leader（首个到场者）零等待开工——首个 tab 可用时间不回退。
//	A3 等待有界：超时未见 store 则自行冷装配，不无限等。
//	A4 leader 失败（未 store）也释放——等待方醒来自行冷建，永不悬挂。
//	A5 non-goal 守卫：跨 root 不串行（gate 按池键隔离）。
//	A6 tl1859 语义零回退：池键/写侧不动（既有 TestTL1859* 继续把关）。
//	A7 破坏即红对偶：gate 接线被拆（第二路在 leader 在飞时直接冷建）即红。
//
// 每个用例都按 tabs.go 装配入口的接线形状走完整序列：
// enter gate → acquire → 冷建(仅 miss 时) → store → release。

import (
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"reasonix/internal/boot"
)

// tl1868WiredAssemblySequence 按 tabs.go 的接线形状走一遍装配入口：gate 进入
// → acquire → 池冷则冷建（coldBuilds 计数）→ store → release。返回 fromPool
// 区分「池命中」（等待方醒后转 hit）与「自建」（leader 冷建 / 超时兜底）。
func tl1868WiredAssemblySequence(key string, buildWork time.Duration, coldBuilds *atomic.Int64) (fromPool bool) {
	release, _ := enterRuntimeAssemblyGateForTest(key)
	defer release()
	if reuse := acquireRuntimeAssemblyForTest(key); reuse != nil {
		return true
	}
	coldBuilds.Add(1)
	time.Sleep(buildWork) // 冷建代价（prompt 冷路径的替身）
	storeRuntimeAssemblyForTest(key, &boot.ReusedAssembly{SystemPrompt: "tl1868-" + key})
	return false
}

// A1：同 root N 路并发，只允许 1 路冷建、N-1 路池命中——并行全 miss 形态消失。
func TestTL1868SameRootColdAssemblySingleLeaderOthersHit(t *testing.T) {
	DropRuntimeAssemblyPools()
	defer DropRuntimeAssemblyPools()

	key := runtimeAssemblyKeyForTab("D:\\tl1868-same-root")
	var coldBuilds atomic.Int64
	const builders = 3 // 对应日志里的 3 路并行 miss
	start := make(chan struct{})
	var wg sync.WaitGroup
	fromPool := make([]bool, builders)
	for i := 0; i < builders; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			fromPool[idx] = tl1868WiredAssemblySequence(key, 150*time.Millisecond, &coldBuilds)
		}(i)
	}
	close(start)
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("same-root builders deadlocked or starved — gate wait must be bounded")
	}

	if got := coldBuilds.Load(); got != 1 {
		t.Fatalf("cold builds = %d, want exactly 1 (parallel all-miss must not return)", got)
	}
	hitCount := 0
	for _, hit := range fromPool {
		if hit {
			hitCount++
		}
	}
	if hitCount != builders-1 {
		t.Fatalf("pool hits = %d, want %d (N-1 waiters must turn into hits after the first store)", hitCount, builders-1)
	}
}

// A2：leader（首个到场者）零等待开工；等待方在 leader 在飞期间被挡住。
func TestTL1868GateLeaderEntersWithoutWait(t *testing.T) {
	DropRuntimeAssemblyPools()
	defer DropRuntimeAssemblyPools()

	key := runtimeAssemblyKeyForTab("D:\\tl1868-leader-first")
	leaderRelease, led := enterRuntimeAssemblyGateForTest(key)
	if !led || leaderRelease == nil {
		t.Fatal("first caller must lead — a nil release or led=false means it was treated as a waiter (first tab would queue behind itself)")
	}

	// leader 在飞、未 store：第二个同键 caller 必须被挡在门外（不得直接开工）。
	entered := make(chan bool, 1)
	waiterStarted := make(chan struct{})
	go func() {
		close(waiterStarted)
		release, waiterLed := enterRuntimeAssemblyGateForTest(key)
		entered <- waiterLed
		release()
	}()
	<-waiterStarted
	select {
	case got := <-entered:
		t.Fatalf("waiter passed the gate before the leader released (led=%v)", got)
	case <-time.After(150 * time.Millisecond):
		// 期望形态：leader 未释放，等待方一直被挡。
	}

	leaderRelease()
	select {
	case got := <-entered:
		if got {
			t.Fatal("waiter became a leader after waking — it must proceed as a waiter (pool hit), not re-register")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not finish after the leader released — wait must be bounded")
	}

	// leader 释放后，下一个 caller 立即成为 leader（注册不残留）。
	release, ledAgain := enterRuntimeAssemblyGateForTest(key)
	if !ledAgain {
		t.Fatal("caller after a released leader must lead immediately (stale registration?)")
	}
	release()
}

// A7 破坏即红对偶：leader 持锁在飞、尚未 store 时，等待方不得提前冷建——
// 拆掉 gate 接线（或让 gate 恒放行）时本用例红。
func TestTL1868GateBlocksSecondBuilderWhileLeaderInflight(t *testing.T) {
	DropRuntimeAssemblyPools()
	defer DropRuntimeAssemblyPools()

	key := runtimeAssemblyKeyForTab("D:\\tl1868-block-second")
	var coldBuilds atomic.Int64
	leaderRelease, led := enterRuntimeAssemblyGateForTest(key)
	if !led {
		t.Fatal("first caller must lead")
	}

	entered := make(chan bool, 1)
	waiterStarted := make(chan struct{})
	go func() {
		close(waiterStarted)
		entered <- tl1868WiredAssemblySequence(key, 0, &coldBuilds)
	}()
	<-waiterStarted
	select {
	case <-entered:
		t.Fatal("waiter completed while the leader was still in flight and had not stored — the all-miss shape would reproduce")
	case <-time.After(150 * time.Millisecond):
		// 期望形态：等待方被 gate 挡住，未开工。
	}

	// leader 冷建完成后 store，再释放——等待方醒来必须拿到池命中（A1 机制），
	// 而不是自己再冷建一遍。
	storeRuntimeAssemblyForTest(key, &boot.ReusedAssembly{SystemPrompt: "tl1868-leader"})
	leaderRelease()
	select {
	case got := <-entered:
		if !got {
			t.Fatal("waiter built cold despite the leader having stored — it must turn into a pool hit after waking")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("waiter did not wake after the leader released")
	}
	if got := coldBuilds.Load(); got != 0 {
		t.Fatalf("waiter cold-built despite a stored leader assembly: %d cold builds", got)
	}
}

// A3 超时兜底：leader 持锁不放（硬挂死场景），等待方等满收缩后的超时即自行
// 冷装配并成功 store，不无限等。
func TestTL1868GateWaitTimeoutFallsBackToColdBuild(t *testing.T) {
	DropRuntimeAssemblyPools()
	defer DropRuntimeAssemblyPools()

	oldTimeout := runtimeAssemblyGateWaitTimeout
	runtimeAssemblyGateWaitTimeout = 120 * time.Millisecond
	defer func() { runtimeAssemblyGateWaitTimeout = oldTimeout }()

	key := runtimeAssemblyKeyForTab("D:\\tl1868-timeout")
	var coldBuilds atomic.Int64
	leaderRelease, _ := enterRuntimeAssemblyGateForTest(key)
	defer leaderRelease() // leader 全程不放（store 永不发生）

	waiterDone := make(chan bool, 1)
	go func() {
		waiterDone <- tl1868WiredAssemblySequence(key, 10*time.Millisecond, &coldBuilds)
	}()
	select {
	case fromPool := <-waiterDone:
		if fromPool {
			t.Fatal("timed-out waiter reported a pool hit — the leader never stored, so this must be the cold fallback path")
		}
		if got := coldBuilds.Load(); got != 1 {
			t.Fatalf("cold builds = %d, want 1 (timeout fallback builds once)", got)
		}
		if acquireRuntimeAssemblyForTest(key) == nil {
			t.Fatal("timeout fallback did not store its cold build into the pool")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter waited far beyond the shrunk timeout — the bounded wait regressed into an unbounded one")
	}
}

// A4 leader 失败（未 store 即释放）也必须唤醒等待方；等待方池空 → 自行冷建。
func TestTL1868GateLeaderFailureWakesWaitersToColdBuild(t *testing.T) {
	DropRuntimeAssemblyPools()
	defer DropRuntimeAssemblyPools()

	key := runtimeAssemblyKeyForTab("D:\\tl1868-leader-fail")
	var coldBuilds atomic.Int64
	leaderRelease, _ := enterRuntimeAssemblyGateForTest(key)
	leaderRelease() // 失败路径：直接释放，不 store

	waiterDone := make(chan bool, 1)
	go func() {
		waiterDone <- tl1868WiredAssemblySequence(key, 10*time.Millisecond, &coldBuilds)
	}()
	select {
	case fromPool := <-waiterDone:
		if fromPool {
			t.Fatal("waiter reported a pool hit after a failed leader stored nothing — pool must be empty here")
		}
		if acquireRuntimeAssemblyForTest(key) == nil {
			t.Fatal("waiter's recovery build did not store into the pool")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiter hung after a leader failed without storing — release must fire on every terminal path")
	}
}

// A5 non-goal 守卫：跨 root 不串行——两个不同键的 leader 必须能同时在飞。
// 若有人把 gate 改成全局单飞（跨 root 串行回归），本用例红。
func TestTL1868GateDoesNotSerializeDifferentRoots(t *testing.T) {
	DropRuntimeAssemblyPools()
	defer DropRuntimeAssemblyPools()

	keyA := runtimeAssemblyKeyForTab("D:\\tl1868-root-a")
	keyB := runtimeAssemblyKeyForTab("D:\\tl1868-root-b")
	releaseA, ledA := enterRuntimeAssemblyGateForTest(keyA)
	if !ledA {
		t.Fatal("first caller for root A must lead")
	}
	releaseB, ledB := enterRuntimeAssemblyGateForTest(keyB)
	if !ledB {
		t.Fatal("first caller for root B must lead concurrently — cross-root serialization is a non-goal violation")
	}
	releaseA()
	releaseB()
}

// 源码形状防线（TestTL1859FourChainsUseRootOnlyKeyWiring 先例）：装配入口的
// gate 接线被拆（回到裸 acquire）时本用例红——行为测试只保护组件，这一条
// 保护接线本身。
func TestTL1868TabChainEntersGateBeforeAcquire(t *testing.T) {
	src, err := os.ReadFile("tabs.go")
	if err != nil {
		t.Fatalf("read tabs.go: %v", err)
	}
	text := string(src)
	enterIdx := strings.Index(text, "a.enterRuntimeAssemblyGate(assemblyKey)")
	if enterIdx < 0 {
		t.Fatal("tabs.go lost the tl1868 assembly-entry gate — same-root cold assembly serialization is unwired")
	}
	gateReuse := strings.Index(text, "ReuseAssembly: gateReuse")
	if gateReuse < 0 {
		t.Fatal("tabs.go no longer feeds the boot literal from the post-gate acquire (gateReuse) — the waiter would not see the leader's store")
	}
	if strings.Contains(text, "ReuseAssembly: a.acquireRuntimeAssembly(assemblyKey)") {
		t.Fatal("tabs.go re-acquired the assembly inline in the boot literal — it must acquire after entering the gate so waiters turn into hits")
	}
	if gateReuse < enterIdx {
		t.Fatal("tabs.go acquires the assembly before entering the gate — the gate must come first")
	}
}

// —— 下列 helper 走池/gate 的真实生产方法（acquireRuntimeAssembly /
// storeRuntimeAssembly / enterRuntimeAssemblyGate 只操作包级单例，不依赖 App
// 状态），语义与 tabs.go 装配入口逐字对应：enter → acquire → 冷建 → store →
// release。

func enterRuntimeAssemblyGateForTest(key string) (release func(), led bool) {
	return (&App{}).enterRuntimeAssemblyGate(key)
}

func acquireRuntimeAssemblyForTest(key string) *boot.ReusedAssembly {
	return (&App{}).acquireRuntimeAssembly(key)
}

func storeRuntimeAssemblyForTest(key string, assembly *boot.ReusedAssembly) {
	(&App{}).storeRuntimeAssembly(key, assembly)
}
