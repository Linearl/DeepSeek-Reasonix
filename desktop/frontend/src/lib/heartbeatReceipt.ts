import type { HistoryMessage, HistoryToolCall, WireTool } from "./types";
import type { ToolItem } from "./transcriptRows";

export type HeartbeatReceipt = {
  callId: string;
  taskId: string;
  createdAt: number;
  revision: number;
  enabled: boolean;
} & (
  | { action: "created" | "updated"; title: string; interval: string }
  | { action: "toggled" }
);
export type TaskCardReceipt = Exclude<HeartbeatReceipt, { action: "toggled" }>;

function confirmed(receipt: HeartbeatReceipt | undefined, id: string, name: string): receipt is HeartbeatReceipt {
  if (!receipt || typeof id !== "string" || !id.trim() || receipt.callId !== id
    || typeof receipt.taskId !== "string" || !receipt.taskId.trim()
    || !Number.isSafeInteger(receipt.createdAt) || receipt.createdAt <= 0
    || !Number.isSafeInteger(receipt.revision) || receipt.revision <= 0
    || typeof receipt.enabled !== "boolean") return false;
  if (receipt.action === "toggled") return name === "heartbeat_task_enable";
  return name === "heartbeat_task_upsert" && (receipt.action === "created" || receipt.action === "updated")
    && typeof receipt.title === "string" && !!receipt.title.trim()
    && typeof receipt.interval === "string" && !!receipt.interval.trim();
}

export function liveHeartbeatReceipt(call: ToolItem, result: WireTool): HeartbeatReceipt | undefined {
  if (result.runState !== "completed" || result.err || result.parentId || result.readOnly
    || result.id !== call.id || result.name !== call.name || (result.resolvedName && result.resolvedName !== call.name)) return;
  if (confirmed(result.heartbeatReceipt, call.id, call.name)) return result.heartbeatReceipt;
}

export function historyHeartbeatReceipt(call: HistoryToolCall, result?: HistoryMessage): HeartbeatReceipt | undefined {
  if (result?.role !== "tool" || result.toolResultError || result.toolCallId !== call.id || result.toolName !== call.name) return;
  if (confirmed(result.heartbeatReceipt, call.id, call.name)) return result.heartbeatReceipt;
}

// One mutable display snapshot per task within this partition only. Never
// mutate a stored receipt or let a toggle invent a card.
export function collectHeartbeatCard(cards: Map<string, TaskCardReceipt>, item: ToolItem): TaskCardReceipt | undefined {
  const receipt = item.heartbeatReceipt;
  if (item.status !== "done" || item.error || item.parentId || item.readOnly
    || (item.resolvedName && item.resolvedName !== item.name) || !confirmed(receipt, item.id, item.name)) return;
  const prior = cards.get(receipt.taskId);
  if (prior) {
    if (prior.createdAt !== receipt.createdAt || prior.revision >= receipt.revision || prior.callId === receipt.callId) return;
    prior.enabled = receipt.enabled;
    prior.revision = receipt.revision;
    if (receipt.action !== "toggled") {
      prior.title = receipt.title;
      prior.interval = receipt.interval;
    }
  } else if (receipt.action !== "toggled") {
    const card = { ...receipt };
    cards.set(card.taskId, card);
    return card;
  }
}
