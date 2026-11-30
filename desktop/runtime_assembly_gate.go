package main

// tl1868 同 root 冷装配错峰串行化。包123 装机实测（20261129 08:49 日志，Global
// 4 tab）：启动窗内同 root 多路构建并行冷装配全部 miss——三路各付 ~30s 的
// prompt 冷路径（shell 探测+记忆加载+skills 扫描）后才各自 store，第 4 路起才
// hit。既有 task-405 Q2 的 2 槽错峰拦不住：它按「启动 leg」全局计数
// （desktop/tabs.go startupBootConcurrency），既没有同 root 维度，也只罩住
// startTabControllerBuildThrottled 一条路——同 ms 级到场的旁路构建（懒构建/
// deferred rebuild 等，均经 buildTabControllerWithContextCore 汇流）不占槽、
// 先于骨架发布就开了冷建。
//
// 修复面 = 装配入口等待点（最小侵入，不做全局调度器）：同 root 键上首个到场
// 的构建注册为 leader 直接冷建（首响零回退）；其余同 root 构建有界等待
// leader 终局（store 或失败释放），醒来后经既有 acquire 转 hit。等待超时则
// 自行冷装配，不无限等。跨 root 不串行（non-goal：不同 root 各自为 leader）。
//
// 与 363A/tl1859 池的关系：键同一身份（runtimeAssemblyKeyForTab，root-only），
// 池的读写语义零改动——gate 只协调「谁去冷建」，不碰 acquire/store。

import (
	"log/slog"
	"sync"
	"time"
)

// runtimeAssemblyGateWaitTimeout bounds how long a same-root builder waits for
// the in-flight leader before falling back to its own cold build. The leader
// releases on every terminal path (store, boot failure, supersede, panic), so
// the timeout only bites when a leader hard-hangs; 90s covers the measured
// ~34s cold build with margin on slower disks. Var (not const) so tests can
// shrink it.
var runtimeAssemblyGateWaitTimeout = 90 * time.Second

// runtimeAssemblyGate coordinates same-key cold assembly. The zero value is
// ready; fields are guarded by mu.
type runtimeAssemblyGate struct {
	mu sync.Mutex
	// inflight maps a pool key to the leader's terminal channel (closed on
	// release). At most one entry per key at a time.
	inflight map[string]chan struct{}
}

var runtimeAssemblyGateSingleton = &runtimeAssemblyGate{inflight: map[string]chan struct{}{}}

// enterRuntimeAssemblyGate serializes same-root cold assembly at the assembly
// entry. The first caller for a key becomes the leader (led=true) and must
// call the returned release when its build attempt ends (store, failure, or
// abandon — wire it with defer so every return path releases). Later same-key
// callers block until the leader releases and return led=false with a no-op
// release: the pool has the leader's store by then and the caller's acquire
// turns into a hit. If the leader has not finished within
// runtimeAssemblyGateWaitTimeout, the caller stops waiting and builds cold
// itself (last-writer-wins keeps the pool consistent).
func (a *App) enterRuntimeAssemblyGate(key string) (release func(), led bool) {
	noop := func() {}
	g := runtimeAssemblyGateSingleton
	g.mu.Lock()
	if done, busy := g.inflight[key]; busy {
		g.mu.Unlock()
		waitedAt := time.Now()
		select {
		case <-done:
		case <-time.After(runtimeAssemblyGateWaitTimeout):
			obsEmit("gate_wait_timeout", key)
			slog.Warn("desktop: runtime assembly gate wait timed out; building cold",
				"key", key, "waited_ms", time.Since(waitedAt).Milliseconds())
			return noop, false
		}
		obsEmit("gate_wait_hit", key)
		slog.Info("desktop: runtime assembly gate waited for first store",
			"key", key, "waited_ms", time.Since(waitedAt).Milliseconds())
		return noop, false
	}
	done := make(chan struct{})
	g.inflight[key] = done
	g.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			// 只删自己的注册：池被 Drop 复位（测试卫生）后可能有新 leader 挂在
			// 同键上，迟到释放不得误删它（生产路径 leader 串行衔接，不会走到）。
			if g.inflight[key] == done {
				delete(g.inflight, key)
			}
			g.mu.Unlock()
			close(done)
		})
	}, true
}

// resetRuntimeAssemblyGateForTest empties the gate. Test hygiene only: a test
// that drops the pool between scenarios must not inherit a stale leader
// registration or the next same-key build would wait out the full timeout.
func resetRuntimeAssemblyGateForTest() {
	g := runtimeAssemblyGateSingleton
	g.mu.Lock()
	defer g.mu.Unlock()
	g.inflight = map[string]chan struct{}{}
}
