package main

import (
	"time"
)

// tl1281 切换驱逐：非当前 tab 的解码态释放。
//
// 现状（tl1279 实测）：built tab 的控制器持有 executor 全量会话（LoadSession
// 解码后的全部消息），4 个大会话 tab 常驻即 literalStore 313.86MB 的稳态来源。
// 启动侧任务 619② 已保证只有原活跃 tab 构建；本件补齐稳态侧——切走的 tab 在
// 空闲且已落盘时释放控制器与租约，回到 619② 骨架态（冷读可读、点击重建），
// 稳态常驻收敛到「当前 tab 一份」。
//
// 只驱逐 oversize（≥32MiB，与冷读门同一判据）会话的 tab：小会话解码态几十
// KB 级，不值得付重建成本；大会话一份就是几十~两百 MB。
//
// 仅工作或保存暂时受阻时，转闲或保存成功可按原离开序号复查以下守卫。
//   - 仅本地可写会话 tab（ReadOnly / autopilot / detached / 远程不碰）；
//   - 无在跑轮、无挂起提示、无后台作业（hasActiveRuntimeWork）；
//   - 无未保存变更（SessionHasUnsavedChanges；切换路径本身已有 snapshot）；
//   - 非构建中（buildCancel）；无 StartupErr（保留显式重试面）；
//   - 防抖窗内用户切回（activeTabID 回到该 tab）即弃。
//
// 释放序列镜像 closeTabRuntimeAdmissionHeld（SetSessionPath("")→等存落→
// Cancel→Close→SharedHost→sink.clearContext→租约→运行时注销），并持
// lockRuntimeMutation 屏障防「守卫刚过、轮刚起」的竞窗；区别只在 tab 不移除、
// SessionPath 保留，懒构建（lazyTabNeedsBuildLocked）在下次点击自然接管。

// historyTabEvictionDebounce 是切走后的等待窗：覆盖切走快照落盘、也给「误切
// 再切回」留悔手期，避免构建抖动。
//
// var 仅为测试注入（tl2309 故障注入用毫秒级时序验证两连离开竞态）；生产路径
// 不改写，语义与原 const 完全一致。
var historyTabEvictionDebounce = 10 * time.Second

// At most one eligible oversized idle session gets this additional grace period.
var historyTabEvictionRetention = 50 * time.Second

// idleTabAutosaveWaitLimit 是空闲驱逐等待在途快照的上限：超时即放弃本轮
// （保守，下次切走重试）。var 仅为测试注入（tl2309 用短时限驱动中止分支）。
var idleTabAutosaveWaitLimit = 5 * time.Second
