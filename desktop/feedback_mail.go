package main

import (
	"time"
)

// 任务 1016 —— 意见箱并入信件中心的桌面接线（采集层双写 + 兜底扫描）。
//
// 双写：submit_feedback 工具写完 md（权威源）后调用 builtin 的通知钩子，由
// collab.NewFeedbackMailNotifier 构造的 agent.FeedbackMailConfig 投递一条引用 md
// 文件名的通知消息到固定名「意见箱」会话（会话首次使用时创建，contactId
// 经地址注册表持久化，转线只更新注册表）。通知失败绝不影响提交结果。
//
// 兜底：本进程周期性跑一遍 BackfillFeedbackNotifications——扫 feedback-inbox
// 下缺少 notified 标记的 md 并补投通知，然后把标记写回 md。这覆盖「消息
// 丢失 / 降级 / 开轮失败」的已知缺陷面（1016 可靠性兜底②），且天然幂等：
// 有标记的 md 永远不会被重复投递。
const feedbackBackfillInterval = 15 * time.Minute
