import { replaceAttachmentRefsForDisplay } from "./attachmentDisplay";
import { JUMP_PREVIEW_RESPONSE_MAX_CHARS } from "./jumpPreview";
import type { Item } from "./useController";

/**
 * tl2657: per-question preview state. Distinguishes answered turns from
 * in-flight ones (streaming), attachment-only prompts (no reply, no prompt
 * text beyond attachment references), plain unanswered turns, and turns the
 * navigator has not loaded yet (index-pending, assigned at the rail layer).
 */
export type QuestionPreviewStatus = "answered" | "streaming" | "attachments-only" | "unanswered" | "index-pending";

export type QuestionAnchor = {
  id: string;
  text: string;
  turn: number;
  checkpointTurn?: number;
  /** tl2251: the turn's first assistant reply (cleaned, capped) — feeds the
   *  jump bar's hover preview response segment; absent when there is none. */
  response?: string;
  loaded?: boolean;
  /** tl2657: preview state of the turn (undefined = legacy callers). */
  status?: QuestionPreviewStatus;
};

/**
 * tl2657: a prompt whose visible text is only attachment references
 * ("[image]", "[file:name]") after display replacement — the preview must
 * label it as attachment-only instead of a bare unanswered turn.
 */
export function attachmentOnlyQuestionText(text: string): boolean {
  if (text.trim() === "") return false;
  return text.replace(/\[(?:image|file:[^\]]*)\]/g, "").replace(/\s+/g, "").length === 0;
}
export type QuestionAnchorPosition = { turn: number; top: number };

export function activeQuestionTurn(
  positions: readonly QuestionAnchorPosition[],
  viewportTop = 0,
): number | undefined {
  let active = positions[0];
  for (const position of positions) {
    if (position.top > viewportTop) break;
    active = position;
  }
  return active?.turn;
}

export interface TurnGroup {
  userItem: Item;
  assistantPreview: string;
  toolCount: number;
  startIdx: number;
  endIdx: number;
}

export interface StepGroup {
  items: Item[];
  isFinal: boolean;
  isComplete: boolean;
}

export function questionAnchorId(id: string): string {
  return `question-anchor-${id}`;
}

export function compactQuestionText(text: string): string {
  const cleaned = replaceAttachmentRefsForDisplay(text).replace(/\s+/g, " ").trim();
  if (cleaned.length <= 80) return cleaned;
  return cleaned.slice(0, 80);
}

/**
 * tl2251: map each user item id to its turn's first assistant reply, so the
 * jump bar's hover preview can show the agent side next to the question.
 *
 * Mirrors buildTurnGroups' assistantPreview rule (first non-empty text from a
 * settled assistant item, skipping streaming rows and tool output) but runs
 * as a single O(n) pass over the flat item list instead of one scan per turn.
 * Streaming-only turns map to "" — the preview segment is omitted rather than
 * showing half-written text that churns while the reply grows.
 */
export function assistantResponsesByUser(items: Item[]): Map<string, string> {
  const responses = new Map<string, string>();
  let pendingUserId: string | null = null;
  for (const item of items) {
    if (item.kind === "user") {
      pendingUserId = item.id;
    } else if (pendingUserId !== null && item.kind === "assistant" && !item.streaming && item.text.trim() !== "") {
      const cleaned = replaceAttachmentRefsForDisplay(item.text).replace(/\s+/g, " ").trim();
      responses.set(pendingUserId, cleaned.slice(0, JUMP_PREVIEW_RESPONSE_MAX_CHARS));
      pendingUserId = null;
    }
  }
  return responses;
}

// tl1571: hasCheckpoints — 该会话的 checkpoint 列表非空。可见序号回退只服务
// 完全没有 checkpoint 的会话（此时 rewind 入口本来全部禁用，序号只是导航
// 编号）。会话有 checkpoint 但没有任何消息带 checkpointTurn（Diet fold/
// recovery 之后，旧 checkpoint 的消息索引坐标系与当前转录错位）时，序号
// 绝不能冒充 rewind 目标：display 序号与 checkpoint turn 两个编号域数值
// 重叠，后端 boundary(turn) 会命中旧边界，静默多回退（tl1571 事故丢了
// 209 条）。此时该气泡拿不到权威目标就不提供 rewind/edit/fork 入口。
export function questionTurnsById(questions: QuestionAnchor[], hasCheckpoints = false): Map<string, number> {
  const hasCheckpointTurns = questions.some((question) => question.checkpointTurn != null);
  const turns = new Map<string, number>();
  for (const question of questions) {
    if (question.checkpointTurn != null) {
      turns.set(question.id, question.checkpointTurn);
    } else if (!hasCheckpointTurns && !hasCheckpoints) {
      turns.set(question.id, question.turn);
    }
  }
  return turns;
}

export function lastQuestionTurn(questions: readonly QuestionAnchor[], turns: ReadonlyMap<string, number>): number | undefined {
  for (let i = questions.length - 1; i >= 0; i -= 1) {
    const turn = turns.get(questions[i].id);
    if (turn != null) return turn;
  }
  return undefined;
}

export function scrollVersion(items: Item[]): string {
  return items
    .map((it) => {
      switch (it.kind) {
        case "assistant":
          return `${it.id}:a:${it.streaming ? 1 : 0}`;
        case "tool":
          return `${it.id}:t:${it.status}`;
        default:
          return `${it.id}:${it.kind}`;
      }
    })
    .join("|");
}

function warmUserPreview(text: string): string {
  const cleaned = replaceAttachmentRefsForDisplay(text).replace(/\s+/g, " ").trim();
  return cleaned.length <= 80 ? cleaned : cleaned.slice(0, 77) + "...";
}

export function buildTurnGroups(items: Item[]): TurnGroup[] {
  const groups: TurnGroup[] = [];
  let start = -1;
  for (let i = 0; i < items.length; i += 1) {
    if (items[i].kind === "user") {
      if (start >= 0) {
        groups[groups.length - 1].endIdx = i;
      }
      start = i;
      groups.push({
        userItem: items[i],
        assistantPreview: "",
        toolCount: 0,
        startIdx: i,
        endIdx: items.length,
      });
    } else if (start >= 0 && groups.length > 0) {
      const group = groups[groups.length - 1];
      const item = items[i];
      if (item.kind === "assistant" && !item.streaming) {
        const previewText = item.text?.trim() || "";
        if (previewText) {
          group.assistantPreview = warmUserPreview(previewText);
        }
      }
      if (item.kind === "tool" && !item.parentId) {
        group.toolCount += 1;
      }
    }
  }
  return groups;
}

export function buildStepGroups(items: Item[], startIdx = 0): StepGroup[] {
  const groups: StepGroup[] = [];
  let current: Item[] = [];

  const flush = (isComplete: boolean) => {
    if (current.length === 0) return;
    groups.push({ items: current, isFinal: hasVisibleAssistantText(current), isComplete });
    current = [];
  };

  for (let i = startIdx; i < items.length; i++) {
    const it = items[i];
    if (it.kind === "user") {
      flush(true);
      groups.push({ items: [it], isFinal: false, isComplete: true });
      continue;
    }
    if (it.kind === "assistant") {
      flush(true);
    }
    current.push(it);
  }
  flush(false);
  return groups;
}

function hasVisibleAssistantText(items: Item[]): boolean {
  return items.some((it) => it.kind === "assistant" && !it.streaming && it.text.trim() !== "");
}
