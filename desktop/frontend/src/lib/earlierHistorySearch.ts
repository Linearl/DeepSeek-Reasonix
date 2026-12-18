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

export function sameHistory(a: EarlierPosition, b?: EarlierPosition) {
  return a.identity === b?.identity && a.generation === b.generation;
}

const maxResults = 500;

// Only the current page and display snippets travel through this path. Never
// merge a scanning response into the resident transcript or its paging cursor.
export async function scanEarlier(
  cursor: string, fetch: (cursor: string) => Promise<EarlierPage>, current: () => boolean,
  publish: (hits: EarlierHit[]) => void,
) {
  const seen = new Set<string>();
  const matches = new Map<string, EarlierHit>();
  const finish = <T extends string>(status: T) => ({ status, hits: [...matches.values()] });
  let partial = false;
  try {
    while (cursor) {
      if (!current()) return finish("cancelled");
      if (seen.has(cursor)) return finish("partial");
      seen.add(cursor);
      const page = await fetch(cursor);
      if (!current()) return finish("cancelled");
      if (page.stale) return finish("stale");
      if (page.error) return finish("error");
      partial ||= page.partial;
      const count = matches.size;
      for (let i = page.hits.length - 1; i >= 0; i--) {
        const hit = page.hits[i];
        if (!hit.entryId || hit.turn < 1) { partial = true; continue; }
        if (matches.has(hit.entryId)) continue;
        if (matches.size === maxResults) return finish("partial");
        matches.set(hit.entryId, hit);
      }
      if (count !== matches.size) publish([...matches.values()]);
      if (!page.hasOlder) return finish(partial ? "partial" : "ready");
      if (matches.size >= maxResults || !page.nextCursor) return finish("partial");
      cursor = page.nextCursor;
    }
    return finish("stale");
  } catch {
    return finish(current() ? "error" : "cancelled");
  }
}

// A hit is a bookmark, not a detached page. Advance the normal paging path
// only on selection. A changed cursor is required after each successful load.
export async function locateEarlier(
  hit: EarlierHit, source: EarlierPosition, read: () => EarlierPosition | undefined,
  older: () => Promise<boolean>, current: () => boolean,
  paint: () => Promise<void>, jump: (itemIds: string[]) => boolean,
): Promise<"stale" | "error" | "cancelled" | "located"> {
  const seen = new Set<string>();
  try {
    while (current()) {
      const pos = read();
      if (!pos || !sameHistory(source, pos)) return "stale";
      if (pos.turn !== undefined) {
        if (pos.turn !== hit.turn) return "stale";
        return jump(pos.itemIds ?? []) ? "located" : "stale";
      }
      if (!pos.cursor || seen.has(pos.cursor)) return "stale";
      seen.add(pos.cursor);
      const ok = await older();
      if (!current()) return "cancelled";
      if (!ok) return "error";
      await paint();
    }
    return "cancelled";
  } catch {
    return current() ? "error" : "cancelled";
  }
}
