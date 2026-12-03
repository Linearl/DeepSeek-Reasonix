// tl1932: 主对话工具执行态投影 ——「任务与子代理」面板主对话行的数据源。
//
// 复用任务1015 的既有观测面：transcript items 里最后一个 status==="running"
// 的工具卡（Composer 的「正在执行 <工具>」就是这条扫描），不新建事件管道、
// 不新建后端状态。本模块是那条扫描的唯一实现：Composer 与任务面板两处共用
// 同一函数，两面口径恒一致（两 UI 面各说各话 = 状态不一致，tl1932 实锤）。
//
// startedAt 是派发时戳（内存态；历史水合卡没有）——有就带出供面板折算
// 「已耗时」，没有就只显工具名（不拿墙钟冒充起点）。
import type { Item } from "./useController";

export interface MainTurnToolExec {
  /** 展示名：resolvedName 优先（与 Composer currentToolLabel 同口径）。 */
  name: string;
  /** 派发时戳（Date.now() 毫秒）；缺省 = 无法折算耗时（不伪造）。 */
  startedAt?: number;
}

export function mainTurnToolExecOf(items: readonly Item[]): MainTurnToolExec | undefined {
  for (let index = items.length - 1; index >= 0; index -= 1) {
    const item = items[index];
    if (item.kind === "tool" && item.status === "running") {
      return { name: item.resolvedName || item.name, startedAt: item.startedAt };
    }
  }
  return undefined;
}
