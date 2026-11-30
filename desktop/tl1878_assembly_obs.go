package main

// tl1878 一级（包124巡检 A-2/A-3，观测先行）：runtime assembly 启动窗聚合计数——
//   - 双付频率：rebind/model/effort 三链绕过 gate 直接 build+store，同 root
//     并行时 last-writer-wins 覆盖=第二次 build 白付（浪费非腐化）。store 的
//     同 key 覆盖即双付实证，计数+打点给二级（是否扩 gate 挂点）提供数据；
//   - gate 90s 退化与等待成功计数：醒后 waiter 群体自冷建的频率面。
//
// 纪律：纯计数不改任何正确性路径（last-writer-wins/池语义原样）；non-goal
// 一级不扩 gate 挂点。落盘口径=slog 进 desktop.log（每 10 次聚合一行 +
// 首次立即打，防刷屏）。

import (
	"log/slog"
	"sync/atomic"
)

var runtimeAssemblyObsWaitTimeout atomic.Int64 // gate 90s 超时自冷建
var runtimeAssemblyObsWaitHit atomic.Int64     // 等 leader store 后命中
var runtimeAssemblyObsOverwrite atomic.Int64   // store 同 key 覆盖 = 双付实证

// obsEmit 打点：第 1 次与每 10 次输出一行聚合计数（reason 标识来源）。
func obsEmit(reason, key string) {
	var n int64
	switch reason {
	case "gate_wait_timeout":
		n = runtimeAssemblyObsWaitTimeout.Add(1)
	case "gate_wait_hit":
		n = runtimeAssemblyObsWaitHit.Add(1)
	case "assembly_overwrite":
		n = runtimeAssemblyObsOverwrite.Add(1)
	default:
		return
	}
	if n == 1 || n%10 == 0 {
		slog.Info("desktop: runtime assembly observation",
			"reason", reason, "key", key,
			"wait_timeout_total", runtimeAssemblyObsWaitTimeout.Load(),
			"wait_hit_total", runtimeAssemblyObsWaitHit.Load(),
			"double_pay_total", runtimeAssemblyObsOverwrite.Load())
	}
}
