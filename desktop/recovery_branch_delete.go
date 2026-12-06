package main

import (
	"errors"

)

// 任务 1064：版本管理面板手动删除分支。
//
// 与 DeleteSession（删整个会话转录）和 DeleteRecoveryCopy（只删「主线已覆盖」
// 的冗余副本，后台清理的守卫版）不同，这里的删除对象是用户在面板里明确勾选
// 的一条分支——副本文件（含主线没有的独有内容）或 v3 日志里的一个非选中
// head。用户的判断本身就是覆盖证明：他看到了该分支的读数（条数/轮次/独有）
// 并决定丢弃它，所以不再要求覆盖证明，直接走用户显式选择对应的 forced 归档
// 路径——落进可恢复的 .trash 布局，与 1.34 时代「丢弃分支」的语义一致。
//
// 安全约束（1064 验收）：
//  ① 当前选中的分支（v3 的 selected head）拒绝删除——后端 RetireSessionHead
//     自带该约束；副本路径没有「选中」概念，前端负责禁用主线本身。
//  ② 回收语义：两路都进可恢复的 .trash（副本走 TrashRecoveryBranchForced 的
//     同一条协议；head 走 retire 标记，独有条目在下一次单写轮换时被裁掉，
//     轮换前可随时切回——比文件回收站更保守）。
//  ③ 关联引用：副本删除清自动会话映射 + 目录缓存 + 会话图缓存；head 删除
//     让目录 catalog 重新对账，事件树刷新。
//  ④ 删除后列表即时刷新由前端 load() 负责（本函数只保证后端状态已变）。

// errSessionVersionNotDeletable names the refusal when the panel asks to delete
// the conversation's current version.
var errSessionVersionNotDeletable = errors.New("the current version cannot be deleted; switch to another version first")






