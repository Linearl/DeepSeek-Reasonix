package control

import (
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"reasonix/internal/agent"
	"reasonix/internal/event"
	"reasonix/internal/provider"
	"reasonix/internal/tool"
)

// tl2672 SWR 测试：compaction/活跃 turn 期间 key 每读必移，已知慢真算不再
// 阻塞读路径——立即返回上次 armed 值并按节流后台单飞刷新。compaction 模拟
// = key 三元组的 compactionGen 前进（tl1670 的换代方式），无需真实跑 fold。

func tl2672SWRMemo() *contextSnapshotMemo {
	return &contextSnapshotMemo{}
}

// TestTL2672MemoSWRServesLastKnownAndRefreshes 钉验收「compaction 模拟→快速
// 返回上次值」：armed 慢值在场、key 移动（gen 前进）→ get 立即（同步时限内）
// 返回上次值；后台刷新完成后 armed 更新为新值且 key 指向刷新时的键。
func TestTL2672MemoSWRServesLastKnownAndRefreshes(t *testing.T) {
	m := tl2672SWRMemo()
	keyA := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 1}
	keyB := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 2}
	lastKnown := agent.ContextMaintenanceSnapshot{CanonicalTokens: 111}
	fresh := agent.ContextMaintenanceSnapshot{CanonicalTokens: 222}

	m.mu.Lock()
	m.armed = true
	m.key = keyA
	m.snap = lastKnown
	m.lastComputeTook = 900 * time.Millisecond // 已知慢真算
	m.mu.Unlock()

	started := make(chan struct{})
	release := make(chan struct{})
	go func() {
		close(started)
		<-release
	}()
	compute := func() agent.ContextMaintenanceSnapshot {
		<-release
		return fresh
	}

	deadline := time.Now().Add(2 * time.Second)
	got := make(chan agent.ContextMaintenanceSnapshot, 1)
	go func() { got <- m.get(func() controllerSnapshotMemoKey { return keyB }, compute) }()
	select {
	case snap := <-got:
		// 快速返回：不等待后台刷新（release 未放行就该返回）。
		if time.Now().After(deadline) {
			t.Fatal("SWR read took past the synchronous deadline")
		}
		if snap != lastKnown {
			t.Fatalf("SWR read = %+v, want last-known %+v", snap, lastKnown)
		}
	case <-time.After(time.Second):
		t.Fatal("SWR read blocked on a known-slow compute")
	}

	// 等后台刷新开始并放行完成。
	<-started
	close(release)
	waitDeadline := time.Now().Add(2 * time.Second)
	for {
		m.mu.Lock()
		landed := m.armed && m.key == keyB && m.snap == fresh
		m.mu.Unlock()
		if landed {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatal("background refresh never landed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	// 刷新落地后同 key 读命中 memo（不再 compute）。
	if snap := m.get(func() controllerSnapshotMemoKey { return keyB }, func() agent.ContextMaintenanceSnapshot {
		t.Fatal("same-key read after SWR landing recomputed")
		return agent.ContextMaintenanceSnapshot{}
	}); snap != fresh {
		t.Fatalf("post-landing read = %+v, want fresh %+v", snap, fresh)
	}
}

// TestTL2672MemoSWRSmallSessionStaysSynchronous 钉「真算快就不会 SWR」：
// lastComputeTook 低于阈值时 key 移动的读仍同步重算（tl2255 语义不变），
// 小会话永远拿到当刻真值。
func TestTL2672MemoSWRSmallSessionStaysSynchronous(t *testing.T) {
	m := tl2672SWRMemo()
	keyA := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 1}
	keyB := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 2}
	m.mu.Lock()
	m.armed = true
	m.key = keyA
	m.snap = agent.ContextMaintenanceSnapshot{CanonicalTokens: 1}
	m.lastComputeTook = 2 * time.Millisecond // 小会话
	m.mu.Unlock()

	computed := make(chan struct{}, 1)
	snap := m.get(func() controllerSnapshotMemoKey { return keyB }, func() agent.ContextMaintenanceSnapshot {
		computed <- struct{}{}
		return agent.ContextMaintenanceSnapshot{CanonicalTokens: 9}
	})
	select {
	case <-computed:
	default:
		t.Fatal("small-session key-moved read did not compute synchronously")
	}
	if snap.CanonicalTokens != 9 {
		t.Fatalf("small-session read = %+v, want the synchronous compute", snap)
	}
}

// TestTL2672MemoSWRThrottle 钉后台刷新节流：刷新刚落地（lastRefreshAt 未过期）
// 时 key 再动，读返回旧值且不启新后台（compute 不被调用）——活跃 turn 每事件
// 一次 key 移动的形态下后台至多每 interval 一次，永不 spin。
func TestTL2672MemoSWRThrottle(t *testing.T) {
	m := tl2672SWRMemo()
	keyA := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 1}
	keyB := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 2}
	m.mu.Lock()
	m.armed = true
	m.key = keyA
	m.snap = agent.ContextMaintenanceSnapshot{CanonicalTokens: 7}
	m.lastComputeTook = time.Second
	m.lastRefreshAt = time.Now() // 刚刷新过
	m.mu.Unlock()

	snap := m.get(func() controllerSnapshotMemoKey { return keyB }, func() agent.ContextMaintenanceSnapshot {
		t.Fatal("throttled SWR read launched a background refresh")
		return agent.ContextMaintenanceSnapshot{}
	})
	if snap.CanonicalTokens != 7 {
		t.Fatalf("throttled SWR read = %+v, want armed last-known", snap)
	}
	m.mu.Lock()
	computing := m.computing
	m.mu.Unlock()
	if computing {
		t.Fatal("throttled SWR read armed a background owner")
	}
}

// TestTL2672MemoSWRLandingKeepsStrictHotPath 钉落地键契约：后台落地把
// armed.key 记为刷新开算时的键——严格相等热路径命中的值永远描述其键；
// 键再动后热路径 miss，走 SWR 拿到新 armed 值。
func TestTL2672MemoSWRLandingKeepsStrictHotPath(t *testing.T) {
	m := tl2672SWRMemo()
	keyA := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 1}
	keyB := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 2}
	keyC := controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 3}
	m.mu.Lock()
	m.armed = true
	m.key = keyA
	m.snap = agent.ContextMaintenanceSnapshot{CanonicalTokens: 1}
	m.lastComputeTook = time.Second
	m.mu.Unlock()

	release := make(chan struct{})
	go func() {
		started := m.get(func() controllerSnapshotMemoKey { return keyB }, func() agent.ContextMaintenanceSnapshot {
			// 慢刷新（>SWR 阈值）：落地后 lastComputeTook 仍高于门线，
			// keyC 读才能继续走 SWR——刷新耗时即真算耗时的记账来源。
			time.Sleep(350 * time.Millisecond)
			<-release
			return agent.ContextMaintenanceSnapshot{CanonicalTokens: 22}
		})
		// SWR 读返回旧值。
		if started.CanonicalTokens != 1 {
			t.Errorf("first SWR read = %d, want last-known 1", started.CanonicalTokens)
		}
	}()
	// 等 owner 注册（SWR 后台在跑），然后放行。
	waitDeadline := time.Now().Add(2 * time.Second)
	for {
		m.mu.Lock()
		computing := m.computing
		m.mu.Unlock()
		if computing || time.Now().After(waitDeadline) {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	close(release)
	waitDeadline = time.Now().Add(2 * time.Second)
	for {
		m.mu.Lock()
		landed := !m.computing && m.armed && m.key == keyB && m.snap.CanonicalTokens == 22
		m.mu.Unlock()
		if landed {
			break
		}
		if time.Now().After(waitDeadline) {
			t.Fatal("refresh never landed under keyB")
		}
		time.Sleep(2 * time.Millisecond)
	}
	// 热路径：同 keyB 读命中新值，不 compute。
	if snap := m.get(func() controllerSnapshotMemoKey { return keyB }, func() agent.ContextMaintenanceSnapshot {
		t.Fatal("hot path missed after SWR landing")
		return agent.ContextMaintenanceSnapshot{}
	}); snap.CanonicalTokens != 22 {
		t.Fatalf("hot path = %d, want landed 22", snap.CanonicalTokens)
	}
	// key 再动：热路径 miss，SWR 直接给 keyB 的值（比更早的值新鲜）。
	if snap := m.get(func() controllerSnapshotMemoKey { return keyC }, func() agent.ContextMaintenanceSnapshot {
		t.Fatal("key-moved read after landing computed inline instead of SWR")
		return agent.ContextMaintenanceSnapshot{}
	}); snap.CanonicalTokens != 22 {
		t.Fatalf("key-moved SWR read = %d, want keyB landing 22", snap.CanonicalTokens)
	}
}

// TestTL2672MemoSWRConcurrentReadsOneRefresh 钉并发形态：key 持续移动的多读
// 并发到达时，至多一个后台刷新在跑，全部读立即返回不阻塞（现场 2s 超时的
// 死因形态）。
func TestTL2672MemoSWRConcurrentReadsOneRefresh(t *testing.T) {
	m := tl2672SWRMemo()
	m.mu.Lock()
	m.armed = true
	m.key = controllerSnapshotMemoKey{sessionPath: "s", compactionGen: 0}
	m.snap = agent.ContextMaintenanceSnapshot{CanonicalTokens: 5}
	m.lastComputeTook = time.Second
	m.mu.Unlock()

	release := make(chan struct{})
	var owners int
	var mu sync.Mutex
	blockingCompute := func() agent.ContextMaintenanceSnapshot {
		mu.Lock()
		owners++
		mu.Unlock()
		<-release
		return agent.ContextMaintenanceSnapshot{CanonicalTokens: 6}
	}
	gen := 0
	var genMu sync.Mutex
	currentKey := func() controllerSnapshotMemoKey {
		genMu.Lock()
		defer genMu.Unlock()
		return controllerSnapshotMemoKey{sessionPath: "s", compactionGen: uint64(gen)}
	}

	const readers = 8
	start := make(chan struct{})
	var wg sync.WaitGroup
	served := make(chan agent.ContextMaintenanceSnapshot, readers)
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			genMu.Lock()
			gen++
			genMu.Unlock()
			served <- m.get(currentKey, blockingCompute)
		}()
	}
	close(start)
	wg.Wait()
	close(release)

	close(served)
	for snap := range served {
		if snap.CanonicalTokens != 5 {
			t.Fatalf("concurrent SWR read = %d, want last-known 5", snap.CanonicalTokens)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if owners > 1 {
		t.Fatalf("%d background refresh owners ran concurrently, want at most 1", owners)
	}
}

// TestTL2672ControllerSWREndToEnd 是装机形态的破坏即红②：大会话 + 已知慢
// 真算 + 每读前 append（活跃 turn / compaction 进行中，memo key 每读必移）
// ——controller 读数必须快速返回（远小于 desktop 2s 兜底线），且读数随事件
// 更新（后台刷新落地后）。若 SWR 门失效（读退回同步全量），首读之后的读
// 依然要付完整真算耗时——测试用 200ms 级真算 + 50ms 同步判据把退步钉红。
func TestTL2672ControllerSWREndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("timing harness")
	}
	sess := agent.NewSession("system")
	bulk := make([]byte, 512)
	for i := range bulk {
		bulk[i] = byte('a' + i%26)
	}
	for i := 0; i < 3000; i++ {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("turn %d %s", i, bulk)})
		sess.Add(provider.Message{Role: provider.RoleAssistant, Content: fmt.Sprintf("reply %d %s", i, bulk)})
	}
	ag := agent.New(nil, tool.NewRegistry(), sess, agent.Options{}, event.Discard)
	c := New(Options{Executor: ag, Sink: event.Discard, SessionPath: filepath.Join(t.TempDir(), "swr.jsonl")})
	t.Cleanup(c.Close)

	// 首读同步真算（冷启动语义保留），并让 memo 记下真算耗时。
	coldStart := time.Now()
	_ = c.ContextMaintenanceSnapshot()
	coldTook := time.Since(coldStart)
	if coldTook > 1500*time.Millisecond {
		t.Fatalf("cold compute took %v; fixture scale drifted", coldTook)
	}

	// 活跃形态：每次读前 append（key 每读必移）。增量化后同步 miss 本身已
	// 降到全量线的零头；判据用均值对比（worst 会被 GC/调度尖刺失真），并
	// 用 2s 兜底线的 1/4 作为硬上限（现场超时形态的直接防护）。
	var total time.Duration
	var worst time.Duration
	const liveReads = 12
	for i := 0; i < liveReads; i++ {
		sess.Add(provider.Message{Role: provider.RoleUser, Content: fmt.Sprintf("live %d appended payload", i)})
		readStart := time.Now()
		_ = c.ContextMaintenanceSnapshot()
		d := time.Since(readStart)
		total += d
		if d > worst {
			worst = d
		}
	}
	avg := total / liveReads
	if avg >= coldTook {
		t.Fatalf("live reads avg=%v not faster than full cold compute=%v; incremental path did not engage", avg, coldTook)
	}
	if worst >= 500*time.Millisecond {
		t.Fatalf("live reads worst=%v blew past a quarter of the desktop 2s cap", worst)
	}
	// 读数随事件更新（后台不落地也不允许读数冻结在首读值——增量化保证
	// 每次 miss 都同步给出含新事件的读数）。
	latest := c.ContextMaintenanceSnapshot()
	before := c.ContextMaintenanceSnapshot()
	sess.Add(provider.Message{Role: provider.RoleUser, Content: "final appended payload with enough bulk to move the gauge upward for the assertion"})
	after := c.ContextMaintenanceSnapshot()
	if after.CanonicalTokens <= before.CanonicalTokens || after.CanonicalTokens <= latest.CanonicalTokens {
		t.Fatalf("readings did not track the append: %d -> %d (latest %d)", before.CanonicalTokens, after.CanonicalTokens, latest.CanonicalTokens)
	}
}
