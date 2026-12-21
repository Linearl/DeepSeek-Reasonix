import type { PendingGuidance } from "../components/ComposerGuidanceShelf";
import { asArray } from "./array";
import { STEER_NOTICE_PREFIX } from "./useController";

export type InboxSnapshotLike = {
  paused?: boolean;
  recovered?: boolean;
  recoveredCount?: number;
  revision?: number;
  sessionPath?: string;
  items?: Array<{
    id: string;
    preview?: string;
    state?: string;
    intent?: string;
    source?: string;
    /** 任务998：inbox CreatedAt（RFC3339/ISO 字符串，time.Time JSON）——
     *  队列行入队时刻的来源；旧宿主不给此字段时保持 undefined。 */
    createdAt?: string;
  }>;
};

export function inboxScopeKey(sessionPath?: string, workspaceScopeKey?: string): string {
  return (sessionPath || "").trim() || workspaceScopeKey || "";
}

export function inboxSnapshotBelongsToScope(snapshotPath: string | undefined, scopeKey: string): boolean {
  const path = (snapshotPath || "").trim();
  if (!path || !scopeKey) return true;
  if (scopeKey === path) return true;
  return scopeKey.split("\u0000").includes(path);
}

// Task 237 (次修①): the preview key arrives as the caller's item array, not a
// joined string — splitting on "\n" used to shred any message that itself
// contains newlines back into fake queue rows. Each entry stays whole.
export function localGuidanceFallback(previewItems: readonly string[]): PendingGuidance[] {
  return previewItems
    .filter((text) => text.trim() !== "")
    .map((text, i) => ({ id: `local-${i}`, text, submitText: text }));
}

export function guidanceFromInboxSnapshot(snap: InboxSnapshotLike | null | undefined): PendingGuidance[] {
  const visible = asArray(snap?.items).filter((it) => it.state !== "steer_consumed" && it.state !== "running");
  return visible.map((it) => ({
    id: it.id,
    text: it.preview || "",
    submitText: "",
    state: it.state,
    intent: it.intent,
    source: it.source,
    paused: Boolean(snap?.paused),
    recoveredCount: snap?.paused && snap?.recovered
      ? visible.length
      : undefined,
    // 任务998：createdAt 透传（RFC3339 → epoch ms；解析失败保持 undefined，
    // 队列行不渲染时间而不是显示 NaN）。
    createdAt: parseInboxCreatedAt(it.createdAt),
  }));
}

// 任务998：inbox CreatedAt（RFC3339 UTC，time.Time JSON）→ epoch ms。非
// RFC3339 的历史格式（Go 的 "2006-01-02T15:04:05Z"）Date 能直接解析。
function parseInboxCreatedAt(value: string | undefined): number | undefined {
  if (!value) return undefined;
  const at = Date.parse(value);
  return Number.isFinite(at) ? at : undefined;
}

export async function hydrateEmptyGuidancePreviews(
  items: PendingGuidance[],
  readItem: (id: string) => Promise<{ displayText?: string; submitText?: string; rawText?: string }>,
): Promise<PendingGuidance[]> {
  const missing = items.filter((item) => !item.text.trim() && !item.id.startsWith("local-"));
  if (missing.length === 0) return items;
  await Promise.all(missing.map(async (item) => {
    try {
      const env = await readItem(item.id);
      const text = (env.displayText || env.submitText || env.rawText || "").trim();
      if (text) item.text = text;
    } catch {
      // Preview-only snapshot remains if the body cannot be read.
    }
  }));
  return items;
}

export function mergeGuidanceSnapshot(durable: PendingGuidance[], fallback: PendingGuidance[]): PendingGuidance[] {
  return durable.length > 0 ? durable : fallback;
}

// Task 258: rows whose receipt already landed (steer accepted, or a follow-up
// queued for later dispatch) stay retired across snapshot refreshes — the
// backend still reports them as queued/steer_accepted, and re-showing the row
// right after the click is the reported "flash, then the row is back" no-op.
export function retireSubmittedGuidance(items: PendingGuidance[], submitted: ReadonlySet<string>): PendingGuidance[] {
  return submitted.size === 0 ? items : items.filter((item) => !submitted.has(item.id));
}

// Task 336: ids of every guidance item whose injection receipt already landed
// in the transcript (the durable ↪ steer notice, prefix is the only marker —
// see STEER_NOTICE_PREFIX). The set is derived from the live items on every
// change, so a tab round-trip re-filters the inbox snapshot instead of
// trusting one keyed one-shot effect: host guidance and collab replies are
// injected without ever passing through the shelf's submitted set, and the
// backend still reports them until its own acknowledgement lands.
export function consumedGuidanceIdsFromItems(
  items: ReadonlyArray<{ kind: string; text?: string; inboxItemId?: string }>,
): Set<string> {
  const ids = new Set<string>();
  for (const item of items) {
    if (item.kind === "notice" && (item.text ?? "").startsWith(STEER_NOTICE_PREFIX) && item.inboxItemId) {
      ids.add(item.inboxItemId);
    }
  }
  return ids;
}

// Task 153: the manual "merge next" affordance. Joining is a plain double
// newline — no separator prose, no rephrasing — so both bodies stay verbatim
// and the merged row keeps the first entry's id (its durable row is the one
// that gets updated; the next entry's row is removed by the caller).
export function mergeGuidanceTexts(current: string, next: string): string {
  return `${current.trimEnd()}\n\n${next.trimStart()}`;
}

// tl2409 批 A（R15）：含 {N} 编号引用的队列项不参与合并——两段各自带
// `{1}` 定义时合并产物会出现两个 {1} 定义（同一编号指两个对象）。手工
// 合并路径在 Composer 里给出提示；本守卫覆盖 mergeGuidanceWithNext 的
// 全部调用者（含未来任何自动合并路径），语义=「含编号引用的项不跨段
// 认号」，含引用即跳过合并、两行原样保留。
export function mergeGuidanceWithNext<T extends { id: string; text: string; submitText: string }>(
  items: T[],
  id: string,
): T[] {
  const index = items.findIndex((item) => item.id === id);
  if (index < 0 || index + 1 >= items.length) return items;
  const current = items[index];
  const next = items[index + 1];
  const hasNumberedRef = (value: string): boolean => /\{\d+\}/u.test(value);
  if (hasNumberedRef(current.text) || hasNumberedRef(next.text)
    || hasNumberedRef(current.submitText) || hasNumberedRef(next.submitText)) {
    return items;
  }
  const merged: T = {
    ...current,
    text: mergeGuidanceTexts(current.text, next.text),
    submitText: mergeGuidanceTexts(current.submitText || current.text, next.submitText || next.text),
  };
  return [...items.slice(0, index), merged, ...items.slice(index + 2)];
}
