package main

// tl1787 件3/B：改写前备份（*.pre-repair-*）的「合并回主线」桥。
//
// 需求原话：pre-repair 没有提供合并选项，希望实现分叉后的合并，而不是历史
// 消息被折叠后就永久丢失。执行核在 agent.GraftSessionExternalPrefix（1.34
// 合并体系同一 graft 原语：SessionContentPrefixGap 轮次对齐 + graftPrefixOntoLines
// 只增不改 + compactSessionEventLog 索引折叠，promote-prefix-graft 同款），
// 纯本地数据操作零 token；本文件只做四件接线必需的事：
//  1. 路径闸（与删除闸同一纪律：备份形态校验 + knownSessionDirs 包含校验）；
//  2. 目标闸：只允许合并进活宿主——宿主不在（孤儿备份，无可回主线）与宿主
//     已归档（躺进 .trash 桶，先还原对话再合并）都拒绝并给人话原因；
//  3. 锁面与 synthesize-session-heads 同款（runtime 变更互斥 + sessionRemovalMu，
//     与删除/归档链不穿插）；
//  4. 收尾与合成同款（catalog 对账 + 树事件 + 开着的标签页经
//     session:consolidated 事件刷新——tl1402 的原机制，不新造刷新通道）。
//
// non-goals：不改「备份树永不作为会话加载」约束（备份只被当数据读）；不做
// 活宿主健康闸（合并只增不改，快照装载 fail-closed 已拦损坏日志；健康闸的
// 职责是删除保护，合并不是删除）。

import (

)

// PreRepairMergeView 是合并回执：接回多少条、合并后主线条数（「合并后历史
// 可查」的对屏核对数）。merged=false = 主线已包含备份全部历史（幂等出口）。
type PreRepairMergeView struct {
	Merged        bool   `json:"merged"`
	Grafted       int    `json:"grafted"`
	OwnerPath     string `json:"ownerPath"`
	AfterMessages int    `json:"afterMessages"`
}

// PreRepairMergeCheckView 是 tl1919 pre-repair 副本可合并性 dry-run 预判结果：
// 与 MergePreRepairBackup 共用同一目标闸与 agent.PlanGraftSessionExternalPrefix
// 原语，保证「扫描说行=点合并必成功或幂等退出；扫描说不行=点合并必失败且归因对应」。
type PreRepairMergeCheckView struct {
	Dir           string `json:"dir"`
	Status        string `json:"status"` // "mergeable" | "covered" | "blocked"
	Grafted       int    `json:"grafted"`
	OwnerMessages int    `json:"ownerMessages"`
	OwnerPath     string `json:"ownerPath,omitempty"`
	Degraded      string `json:"degraded,omitempty"`
	Side          string `json:"side,omitempty"`         // "owner" | "backup" | "both"
	ReasonCode    string `json:"reasonCode,omitempty"`   // stable machine code for localized display
	ReasonDetail  string `json:"reasonDetail,omitempty"` // technical detail matching MergePreRepairBackup error
	// ForkIndex (tl2004) is the splice point for the preview: 0 = the whole
	// backup chain prepends at the head (kinship/anchor channel); n>0 = the
	// main line already holds the first n backup messages and the graft
	// continues from there; -1 on blocked verdicts.
	ForkIndex int `json:"forkIndex"`
	// Kinship (tl2004) marks the directory-kinship channel (backup directory
	// name ties the backup to this main line; content-level admission passed).
	// The preview uses it to phrase the splice point as a whole-chain prepend.
	Kinship bool `json:"kinship,omitempty"`
}

type preRepairMergeTargetRefusal struct {
	side       string
	reasonCode string
	err        error
}






