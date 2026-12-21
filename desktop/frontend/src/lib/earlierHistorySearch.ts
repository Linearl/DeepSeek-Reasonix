export interface EarlierHit {
  entryId: string;
  turn: number;
  snippet: string;
}

export interface EarlierPage {
  hits: EarlierHit[];
  nextCursor: string;
  hasOlder: boolean;
  startTurn: number;
  endTurn: number;
  stale: boolean;
  partial: boolean;
  error?: string;
}

export interface EarlierPosition {
  identity: object;
  generation: number;
  cursor: string;
  turn?: number;
  itemIds?: string[];
}

// tl2412: partial 的两种成因分开上报——达命中上限（可继续搜完）与真截断
// （游标异常/页内中断，文案保留「查找不完整」并给原因）。
export type EarlierPartialReason = "cursor" | "page";

export interface EarlierScanOutcome {
  status: "searching" | "ready" | "partial" | "error" | "stale" | "cancelled";
  hits: EarlierHit[];
  /** Set when the scan stopped at the hit cap; `nextCursor` resumes past it. */
  hitLimit?: number;
  /** Continuation cursor for the「继续搜完剩余」button (cap-stop only). */
  nextCursor?: string;
  /** Why a non-cap scan is incomplete (message copy picks the reason phrase). */
  partialReason?: EarlierPartialReason;
}

export function sameHistory(a: EarlierPosition, b?: EarlierPosition) {
  return a.identity === b?.identity && a.generation === b.generation;
}

export const maxResults = 500;

// tl2412: append-only merge for「继续搜完剩余」——续扫新命中按 entryId 去重后
// 追加，既有顺序（新页在前）不动。
export function mergeEarlierHits(base: readonly EarlierHit[], incoming: readonly EarlierHit[]): EarlierHit[] {
  const seen = new Set(base.map(hit => hit.entryId));
  const merged = base.slice();
  for (const hit of incoming) {
    if (seen.has(hit.entryId)) continue;
    seen.add(hit.entryId);
    merged.push(hit);
  }
  return merged;
}

// Only the current page and display snippets travel through this path. Never
// merge a scanning response into the resident transcript or its paging cursor.
export async function scanEarlier(
  cursor: string, fetch: (cursor: string) => Promise<EarlierPage>, current: () => boolean,
  publish: (hits: EarlierHit[]) => void,
): Promise<EarlierScanOutcome> {
  const seen = new Set<string>();
  const matches = new Map<string, EarlierHit>();
  const finish = (status: EarlierScanOutcome["status"], extra: Partial<EarlierScanOutcome> = {}):
    EarlierScanOutcome => ({ status, hits: [...matches.values()], ...extra });
  let partial = false;
  let partialReason: EarlierPartialReason | undefined;
  try {
    while (cursor) {
      if (!current()) return finish("cancelled");
      if (seen.has(cursor)) return finish("partial", { partialReason: "cursor" });
      seen.add(cursor);
      const page = await fetch(cursor);
      if (!current()) return finish("cancelled");
      if (page.stale) return finish("stale");
      if (page.error) return finish("error");
      if (page.partial && partialReason === undefined) partialReason = "page";
      partial ||= page.partial;
      const count = matches.size;
      for (let i = page.hits.length - 1; i >= 0; i--) {
        const hit = page.hits[i];
        if (!hit.entryId || hit.turn < 1) { partial = true; if (partialReason === undefined) partialReason = "page"; continue; }
        if (matches.has(hit.entryId)) continue;
        if (matches.size === maxResults) {
          // tl2412: cap-stop is not "incomplete" — it is a full first page of
          // results; report the resume cursor so 搜完剩余 can continue.
          return { status: "partial", hits: [...matches.values()], hitLimit: maxResults,
            nextCursor: page.nextCursor || undefined, partialReason };
        }
        matches.set(hit.entryId, hit);
      }
      if (count !== matches.size) publish([...matches.values()]);
      if (!page.hasOlder) return finish(partial ? "partial" : "ready", partial ? { partialReason } : {});
      if (!page.nextCursor) return finish("partial", { partialReason: "cursor" });
      if (matches.size >= maxResults) {
        return { status: "partial", hits: [...matches.values()], hitLimit: maxResults, nextCursor: page.nextCursor };
      }
      cursor = page.nextCursor;
    }
    return finish("stale");
  } catch {
    return finish(current() ? "error" : "cancelled");
  }
}

// A hit is a bookmark, not a detached page. Advance the normal paging path
// only on selection. A changed cursor is required after each successful load.
//
// tl2314 返修：跳转链两级容错——
// ① UI 提交滞后：store 先于 React 提交更新，land 反查 blocks/localHits 可能
//   落空；jump 返回 false 时跨帧重问（预算 JUMP_SETTLE_FRAMES），不再一次定型。
// ③ 过时拒绝：并发加载让位/存储繁忙会让 older() 返回 false，而页可能已随
//   并发请求到达；先重读位置再放弃，有界重试（LOAD_RETRY_ATTEMPTS）。
const JUMP_SETTLE_FRAMES = 30;
const LOAD_RETRY_ATTEMPTS = 3;

export async function locateEarlier(
  hit: EarlierHit, source: EarlierPosition, read: () => EarlierPosition | undefined,
  older: () => Promise<boolean>, current: () => boolean,
  paint: () => Promise<void>, jump: (itemIds: string[]) => boolean | Promise<boolean>,
): Promise<"stale" | "error" | "cancelled" | "located"> {
  const seen = new Set<string>();
  try {
    while (current()) {
      const pos = read();
      if (!pos || !sameHistory(source, pos)) return "stale";
      if (pos.turn !== undefined) {
        if (pos.turn !== hit.turn) return "stale";
        for (let frames = 0; ; frames += 1) {
          if (await jump(pos.itemIds ?? [])) return "located";
          if (!current()) return "cancelled";
          if (frames >= JUMP_SETTLE_FRAMES) return "stale";
          await paint();
        }
      }
      if (!pos.cursor || seen.has(pos.cursor)) return "stale";
      seen.add(pos.cursor);
      let ok = await older();
      if (!current()) return "cancelled";
      if (!ok) {
        // The page may have arrived through the request that won the slot;
        // re-read before declaring failure, then re-ask a bounded number of
        // times (busy store / seq supersession recover on their own).
        for (let attempt = 0; attempt < LOAD_RETRY_ATTEMPTS && !ok; attempt += 1) {
          await paint();
          if (!current()) return "cancelled";
          const retryPos = read();
          if (!retryPos || !sameHistory(source, retryPos)) return "stale";
          if (retryPos.turn !== undefined) { ok = true; break; }
          ok = await older();
          if (!current()) return "cancelled";
        }
      }
      if (!ok) return "error";
      await paint();
    }
    return "cancelled";
  } catch {
    return current() ? "error" : "cancelled";
  }
}
