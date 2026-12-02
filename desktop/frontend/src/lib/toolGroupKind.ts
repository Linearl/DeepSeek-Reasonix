// tl1943（结构债首批）：shell 工具分组判定从 components/ToolGroup.tsx 下沉。
// toolGroupKind 是纯判定逻辑（无 React/DOM/翻译依赖），transcriptRows（内核
// lib 层）按 Item 构造转写行时需要它——原先 lib 反向 import 展示组件
// （architecture-baseline ts-kernel-no-presentation 存量条目之一），本文件
// 归位后 kernel→presentation 单向恢复。ToolGroup.tsx 从这里 re-export 保持
// 组件侧消费面（props 类型与既有测试 import）不变。
import type { Item } from "./useController";

type ToolItem = Extract<Item, { kind: "tool" }>;

// tl1450: the explore/modify/delegate grouping kinds were reachable only from
// the retired creation layout; the surviving feature is the shell tool batch,
// available in every layout behind the task-668 grouping toggle.
export type ToolGroupKind = "shell";

const SHELL_TOOLS = new Set(["bash", "bash_output", "wait", "waitJob", "kill_shell"]);

export function toolGroupKind(item: ToolItem): ToolGroupKind | null {
  if (item.parentId || item.name === "todo_write" || item.name === "exit_plan_mode" || item.name === "web_search" || item.name === "run_skill") return null;
  if (SHELL_TOOLS.has(item.name)) return "shell";
  return null;
}
