package agent

import "reasonix/internal/provider"

// tl2007: sidecar 折叠区间登记字段——折叠落盘 append-only 登记（源消息范围↔
// 笔记 ref 范围，~100B/折），读取侧笔记 ref→canonical 翻译由现算变查表。
//
// 背景（tl1993 交付报告 §0/候拍板1，用户 20261204 批准立项）：ranges 笔记的
// #n 源引用是折叠时可见视图坐标，recall 的 positions 语义是 canonical 坐标；
// tl1993 只修了 ref ≥ covered 的假性误报（诚实拒因），ref < covered 的静默
// 读错文消费侧不可检测——精确翻译需要每折的折叠时几何，sidecar 原本无此
// 信息。本件把该几何在折叠事务随件登记（写入点唯一，见 rangesFoldRangeRecord），
// 读取侧查表翻译；旧会话无字段回退 tl1993 现算路径（零迁移，non-goals：
// 不碰 tl1993 已交付的回退路径）。

// rangesFoldRangeRecord 构造一次 ranges 折叠的登记记录；返回 nil = 本折不
// 登记（纯继承）。分支结构与 projectionCoverageForFold 同构，保证登记的
// canonical 区间与 commit 的 covered 几何恒一致：
//
//	onProjection=false：视图=canonical，CanonicalStart=segStart；
//	onProjection=true 且 segStart >= body（ranges 常态：segStart 是投影体
//	末尾之后，= body）：CanonicalStart = covered 起第 (segStart-body) 个可见
//	canonical 槽（tl2152：canonical 权威摘要副本被按键去重从视图隐藏，映射
//	跳过这些槽位——与 commit 的 covered 用同一映射，恒等式保持）；
//	onProjection=true 且 segStart < body：线性映射不成立（段起点落在旧投影
//	体内，视图消息无逐字 canonical 对应）→ 拒登（宁缺勿错；该形态在 ranges
//	路径结构性不可能，纯防御）。
//
// 恒等式：CanonicalStart + (end - segStart) = covEnd（commit 的 covered），
// 即登记区间右端 = 折叠段最后一个 canonical 位置。
func rangesFoldRangeRecord(stateSnapshot CompactionState, canonical []provider.Message, onProjection bool, segStart, end int, projectionVersion uint64, summary string) *FoldRangeRecord {
	if end <= segStart {
		return nil
	}
	canonicalStart := segStart
	if onProjection {
		body := len(stateSnapshot.Projection.Messages)
		if segStart < body {
			return nil
		}
		canonicalStart = visibleCanonicalSlot(stateSnapshot.Projection.Messages, canonical, stateSnapshot.Projection.CoveredCount, segStart-body)
	}
	return &FoldRangeRecord{
		NoteHash:          summaryContentHash(summary),
		RefStart:          segStart,
		RefEnd:            end - 1,
		CanonicalStart:    canonicalStart,
		ProjectionVersion: projectionVersion,
	}
}

// foldRangeTranslate 在登记日志里查 pos：命中任一 [RefStart, RefEnd] 闭区间
// → 返回 canonical 位置。多条重叠时取最新登记（append-only 日志的尾部语义：
// 最新的折描述最新的视图布局）。未命中返回 ok=false（调用方回退现算路径）。
// 翻译结果是否可读（< covered、< len(canonical)）由调用方守门——本函数只做
// 纯查表。
//
// tl2152: 命中后的翻译走「可见槽行走」（visibleCanonicalSlot，与 commit 的
// covered 同一映射）——折叠段的 canonical 跨度内可能嵌着被视图按键去重隐藏
// 的权威摘要副本，线性 CanonicalStart+(pos-RefStart) 会差这些槽位数。body/
// canonical/covered 由调用方（recallContext 已持有）传入；旧会话折叠段内无
// 隐藏槽时行走与线性公式逐槽等价。
func foldRangeTranslate(records []FoldRangeRecord, pos int, body, canonical []provider.Message, covered int) (int, bool) {
	for i := len(records) - 1; i >= 0; i-- {
		r := &records[i]
		if pos >= r.RefStart && pos <= r.RefEnd {
			return visibleCanonicalSlot(body, canonical, r.CanonicalStart, pos-r.RefStart), true
		}
	}
	return 0, false
}
