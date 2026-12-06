package main

import (
	"errors"

)

// 任务 1065：版本管理面板「选 HEAD → 反向合成最长链」。
//
// 操作模型（沿用 1.34「查看并合并会话副本」的既有规则，继承不重造）：
// 用户看一眼候选链列表（轮次优先推荐 + tail 预览），选定一个想保留的 HEAD，
// 系统把**其余分支的独有事件**以该 HEAD 为主线合成进一条链——结果=单一最长
// 链，其余分支随后可用 1064 的删除入口清理（空间诉求）。
//
// 数据层前身就是 ConsolidateSessionRecoveryBranchesWithOptions：它已经会
//  ① 把指定分支（WinnerPath）提升为主线；
//  ② 用 SessionContentPrefixGap + graftPrefixOntoLines 把「落败链的独有前缀」
//     逐字节拼回新主线（graft 只新增不重写，重复事件零双份）；
//  ③ 把被覆盖的其余副本折进可恢复回收站（ArchiveLeftovers）。
// v3 事件日志的 heads 在 promoted 之后由 promoteRecoveryCopyToMain 的第 3 步
// 跟着 winner 的事件日志一起搬进主线，再经 catalog 对账变成主线的活 heads——
// 合成结果在两个数据层都成立，不需要新造机制。
//
// 本文件只做三件前端接线必需的事：
//  1. 把「指定分支为 HEAD」翻译成 ConsolidateOptions{WinnerPath}（带 Force
//     语义：用户已对着链表做出选择，覆盖证明不再拦路）；
//  2. 逐条重放其余分支的独有事件计数，作为合成进度/结果的读数；
//  3. 报告合成后主线的读数（条数/轮次），让「总条数≈并集」可核对。

// HeadSynthesisItem is one participant branch's reading before the synthesis.
type HeadSynthesisItem struct {
	Path string `json:"path"`
	// Unique is how many events this branch holds that the chosen HEAD's chain
	// does not - the work that synthesis would otherwise lose, and the number
	// the panel shows next to the progress line.
	Unique int `json:"unique"`
	// Shared is the overlap with the chosen chain: after synthesis these events
	// are in the winner exactly once (零双份).
	Shared int `json:"shared"`
	// Grated counts how many of this branch's turns were actually grafted onto
	// the new main (only meaningful for the losing chain, i.e. the former main).
	// The other branches are archived as a whole rather than spliced.
	UniqueToHead int  `json:"uniqueToHead"`
	Archived     bool `json:"archived"`
}

// HeadSynthesisReport is the panel's record of one synthesis run: what went in,
// what the new main reads as afterwards, and which branches were folded away.
type HeadSynthesisReport struct {
	MainPath string `json:"mainPath"`
	// HeadID is the branch the user chose as the synthesis's main line. Empty
	// means the current main was kept.
	HeadID string `json:"headId,omitempty"`
	// WinnerPath is the branch file that became the main transcript ("" when the
	// current main already was the winner).
	WinnerPath string `json:"winnerPath,omitempty"`
	Promoted   bool   `json:"promoted"`
	// Prefixed is how many of the losing chain's turns were grafted onto the
	// new main instead of being archived (the 1.34 merge's "独有事件并入主线").
	Prefixed int `json:"prefixed,omitempty"`
	// Trashed lists the branches folded into the recoverable trash by the run.
	Trashed []string `json:"trashed"`
	// Items carries each participating branch's pre-synthesis overlap reading.
	Items []HeadSynthesisItem `json:"items"`
	// AfterMessages / AfterTurns are the new main's readings after synthesis,
	// so the panel can show "总条数≈并集" against the pre-run counts.
	AfterMessages int `json:"afterMessages"`
	AfterTurns    int `json:"afterTurns"`
	// Skipped names branches the run could not fold (lease held, unloadable):
	// they stay in the list and are deletable through 1064.
	Skipped []string `json:"skipped"`
	// SwitchedTo is the head the conversation now points at after a v3-only
	// synthesis (任务 1146 返修2): the chosen HEAD became the selected chain.
	// Empty when no switch was needed (the chosen head was already selected).
	SwitchedTo string `json:"switchedTo,omitempty"`
	// RetiredHeads lists the v3 head ids the run folded away via the 1064
	// retire marker — hidden from the versions table immediately, recoverable
	// by replay until the next single-writer rotation prunes them.
	RetiredHeads []string `json:"retiredHeads,omitempty"`
}

// errHeadSynthesisNoBranch is what the panel shows when a conversation has no
// second branch to synthesize: one head is already a single longest chain.
var errHeadSynthesisNoBranch = errors.New("this conversation has only one chain; there is nothing to synthesize")


