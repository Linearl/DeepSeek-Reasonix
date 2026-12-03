// tl1953 r2: 子代理回放面的实时进度取数薄适配。
//
// 边界（派单书硬约束）：并行 tl1970+tl1928r5 正在把 live store 改成跨 tab
// 共享、按 ref 键。本件只要求「取数只经过一个薄适配函数」——今天它委托给
// 现有 lookupSubagentLiveProgress（tl1928 的 ref/callId/itemId 三键查找 +
// lastActivityAt 合并）；对方落地后只改这个函数的函数体，回放面组件与
// App 接线不再散落直读 subagentLiveProgress。
//
// 本模块不引入新的数据通路：写入侧（useController 的 subagentLiveProgress
// 维护、lib/subagentLiveStream.ts、fence）一律不动。

import { lookupSubagentLiveProgress, type SubagentLiveProgressMap } from "./subagentLiveStream";
import type { SubagentProgress } from "./useController";

/**
 * 子代理回放面的实时 SubagentProgress 解析——回放面唯一取数入口。
 *
 * @param liveMap 活动会话的实时进度映射（useController.subagentLiveProgress）
 * @param keys    回放目标的查找键（ref / 派发 callId / 转录卡 itemId）
 * @param fallback 目录/注册表行的静态快照进度（新鲜度合并的兜底）
 */
export function resolveSubagentReplayLiveProgress(
  liveMap: SubagentLiveProgressMap | undefined,
  keys: { ref?: string; callId?: string; itemId?: string },
  fallback?: SubagentProgress,
): SubagentProgress | undefined {
  return lookupSubagentLiveProgress(liveMap, keys, fallback);
}
