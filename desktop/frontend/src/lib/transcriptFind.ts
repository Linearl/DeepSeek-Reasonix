// Task 399: in-conversation Ctrl+F search over transcript rows.
//
// The transcript is virtualized (block windowing), so searching the DOM would
// silently miss rows that are not mounted. This module searches the row MODEL
// instead: every row contributes the text it renders (folded process segments
// contribute through their header row), matches are keyed by blockKey+rowKey,
// and the jump reuses the sanctioned mountBlock + jumpToBlock path so the
// single scroll-writer contract stays intact.
//
// Keep this file free of React: it is pure data logic so tests can drive it
// without a render harness.

import type { TranscriptRow, ToolItem } from "./transcriptRows";
import type { TimelineBlock } from "./transcriptTimeline";
import type { Item } from "./useController";

/** One row of searchable text beyond which we clip (head 80% + tail 20%).
 *  Tool outputs are the long tail; the tail slice keeps end-of-output errors
 *  like stack traces findable, which is where users actually search. */
const FIND_FIELD_CLIP = 50_000;

/** Row-level hit cap so a 10k-row session with a one-letter query cannot
 *  materialize an unbounded array on every keystroke. */
export const TRANSCRIPT_FIND_HIT_CAP = 500;

export interface TranscriptFindHit {
  blockKey: string;
  rowKey: string;
  /** Occurrences inside this row (row-level navigation, count for display). */
  occurrences: number;
}

export interface TranscriptFindResult {
  hits: TranscriptFindHit[];
  /** True when more rows matched than `hits.length` (display shows "N+"). */
  capped: boolean;
}

export interface TranscriptFindEntry {
  blockKey: string;
  rowKey: string;
  /** Lowercased, clipped row text. */
  text: string;
}

/** Find-highlight payload threaded down to row views. `null` = find closed,
 *  which keeps the stable identity that memoized rows depend on.
 *  tl2148: `query` is the committed needle the substring flash paints with
 *  (same string the model matcher ran on — one matching semantic, two faces);
 *  `flash` carries the rowKeys inside their 2.6s highlight window
 *  (SEARCH_HIGHLIGHT_FLASH_MS, the group-chat flash duration semantic). */
export type TranscriptFindHighlight = {
  hits: ReadonlySet<string>;
  active: string | null;
  query: string;
  flash: ReadonlySet<string>;
} | null;

export const EMPTY_FIND_INDEX: readonly TranscriptFindEntry[] = [];
export const EMPTY_FIND_RESULT: TranscriptFindResult = { hits: [], capped: false };

function clip(text: string): string {
  if (text.length <= FIND_FIELD_CLIP) return text;
  const head = Math.ceil(FIND_FIELD_CLIP * 0.8);
  const tail = FIND_FIELD_CLIP - head;
  return `${text.slice(0, head)}\n…${text.slice(text.length - tail)}`;
}

function join(parts: Array<string | undefined | null>): string {
  return parts.filter((part): part is string => Boolean(part)).join("\n");
}

function toolFindText(item: ToolItem): string {
  return join([item.name, item.args, item.summary, item.subject, item.searchSummary, item.error, item.output]);
}

function noticeFindText(item: Extract<Item, { kind: "notice" }>): string {
  return join([item.title, item.text, item.detail]);
}

function extensionFindText(item: Extract<Item, { kind: "extension" }>): string {
  const card = item.card;
  return join([
    card.title,
    card.text,
    card.markdown,
    ...(card.fields ?? []).flatMap((field) => [field.key, field.value]),
  ]);
}

/** Text for one item inside a process fold (matches what the fold renders:
 *  assistant items reach folds stripped to their reasoning). */
function itemFindText(item: Item): string {
  switch (item.kind) {
    case "user":
      return item.text;
    case "assistant":
      return item.reasoning;
    case "tool":
      return toolFindText(item);
    case "phase":
      return item.text;
    case "notice":
      return noticeFindText(item);
    case "compaction":
      return item.summary;
    case "extension":
      return extensionFindText(item);
    default:
      return "";
  }
}

/** The text a row contributes to search. For a CLOSED process fold the body
 *  rows do not exist, so the header row carries its segment's text — that way
 *  folded tool output stays findable and the hit lands (visibly) on the
 *  header. When the fold is open the body rows search themselves, so the
 *  header contributes nothing and nothing is counted twice. */
export function extractRowFindText(row: TranscriptRow): string {
  switch (row.kind) {
    case "user":
      return join([row.item.text, row.item.submitText]);
    case "answer":
      return row.item.text;
    case "reasoning":
      return row.item.reasoning;
    case "tool":
      return toolFindText(row.item);
    case "tool-batch":
    case "tool-group":
      return row.items.map(toolFindText).join("\n");
    case "phase":
      return row.item.text;
    case "process-notice":
    case "notice":
      return noticeFindText(row.item);
    case "compaction":
      return row.item.summary;
    case "extension":
      return extensionFindText(row.item);
    case "turn-actions":
      return row.text;
    case "process-header":
      return row.open ? "" : row.segment.displayItems.map(itemFindText).join("\n");
    // tl2272: the derived day strip is chrome, not message content — keep it
    // out of the hit set.
    case "date-separator":
    case "older-history":
    default:
      return "";
  }
}

// Rows are stable objects between keystrokes (blocks are memoized), so the
// extraction + lowercasing cost is paid once per row lifetime instead of once
// per keystroke.
const rowTextCache = new WeakMap<object, string>();

export function buildTranscriptFindIndex(blocks: readonly TimelineBlock[]): readonly TranscriptFindEntry[] {
  const entries: TranscriptFindEntry[] = [];
  for (const block of blocks) {
    for (const row of block.rows) {
      let text = rowTextCache.get(row);
      if (text === undefined) {
        text = clip(extractRowFindText(row)).toLowerCase();
        rowTextCache.set(row, text);
      }
      if (text) entries.push({ blockKey: block.key, rowKey: row.key, text });
    }
  }
  return entries;
}

/** Case-insensitive literal substring search (browser-find semantics: no
 *  regex, no word boundaries). Returns row-level hits in document order. */
export function searchTranscriptFind(
  index: readonly TranscriptFindEntry[],
  query: string,
  hitCap: number = TRANSCRIPT_FIND_HIT_CAP,
): TranscriptFindResult {
  const needle = query.trim().toLowerCase();
  if (!needle || index.length === 0) return EMPTY_FIND_RESULT;
  const hits: TranscriptFindHit[] = [];
  for (let i = 0; i < index.length; i += 1) {
    const entry = index[i];
    let occurrences = 0;
    let at = entry.text.indexOf(needle);
    while (at !== -1) {
      occurrences += 1;
      at = entry.text.indexOf(needle, at + needle.length);
    }
    if (occurrences > 0) hits.push({ blockKey: entry.blockKey, rowKey: entry.rowKey, occurrences });
    if (hits.length >= hitCap) {
      // Keep the flag honest: only rows AFTER the cap could still be new hits.
      const more = index.slice(i + 1).some((rest) => rest.text.indexOf(needle) !== -1);
      return { hits, capped: more };
    }
  }
  return { hits, capped: false };
}

/** Wrap-around prev/next step. `current` may be out of range or -1 (no active
 *  hit yet): next starts at the first hit, prev at the last. */
export function stepFindHit(current: number, total: number, direction: 1 | -1): number {
  if (total <= 0) return -1;
  if (current < 0 || current >= total) return direction > 0 ? 0 : total - 1;
  return (current + direction + total) % total;
}

/** Ctrl+F pressed with focus inside a code block must stay with the code
 *  editor's own search (LineNumberCode handles it in its capture path) — the
 *  two shortcut domains are isolated here. Duck-typed on `closest` instead of
 *  `instanceof Element` so cross-realm targets (jsdom in tests) behave the
 *  same as browser ones. */
export function shouldIgnoreFindShortcutTarget(target: unknown): boolean {
  if (!target || typeof target !== "object") return false;
  const closest = (target as { closest?: unknown }).closest;
  if (typeof closest !== "function") return false;
  try {
    return (target as { closest: (selector: string) => unknown }).closest(".code-block__wrap") != null;
  } catch {
    return false;
  }
}

/** Attribute selector for a row/block key (keys are ids but may contain
 *  quotes/backslashes once downstream data feeds them). */
export function findAttributeSelector(name: string, value: string): string {
  const escaped = value.replace(/\\/g, "\\\\").replace(/"/g, '\\"');
  return `[${name}="${escaped}"]`;
}

// Both find and fold navigation land below the 56px find bar. A missing row
// can still mount on the next frame, so callers decide when to retry.
export function measureTranscriptRowOffset(element: HTMLElement | null, blockKey: string, rowKey: string): number | null {
  if (!element) return null;
  const block = element.querySelector<HTMLElement>(findAttributeSelector("data-transcript-block-key", blockKey));
  const row = element.querySelector<HTMLElement>(findAttributeSelector("data-row-key", rowKey));
  if (!block || !row) return null;
  const offset = Math.round(row.getBoundingClientRect().top - block.getBoundingClientRect().top);
  return Math.max(0, offset - 56);
}

// tl2314 返修断点②：mountBlock 钉住块后行可能仍晚一帧才可测量——旧逻辑单帧
// 测不到就落块顶（offset 0）=「跳了但没到」。这里跨帧重测，预算内拿到行偏移
// 才返回；预算耗尽返回 null（调用方落块顶，诚实兜底不变）。
export const LATE_MEASURE_BUDGET_FRAMES = 10;

export function measureRowOffsetWhenMounted(
  element: HTMLElement | null, blockKey: string, rowKey: string,
  options: { schedule: (step: () => void) => void; cancelled?: () => boolean; budget?: number },
): Promise<number | null> {
  const budget = options.budget ?? LATE_MEASURE_BUDGET_FRAMES;
  return new Promise(resolve => {
    let frames = 0;
    const step = () => {
      if (options.cancelled?.()) { resolve(null); return; }
      const offset = measureTranscriptRowOffset(element, blockKey, rowKey);
      if (offset !== null) { resolve(offset); return; }
      if (frames >= budget) { resolve(null); return; }
      frames += 1;
      options.schedule(step);
    };
    options.schedule(step);
  });
}

// ── tl2148 ②: fold-expansion flash handoff ────────────────────────────────────
// A hit on a CLOSED process fold lands on the header row (`ph:<segment.key>`,
// the row model carries the segment's text for search). When the user expands
// that fold the body rows mount and re-index as their own hits, but nothing
// told the reader where the words are. The header→body flash handoff paints
// the needle across exactly the rows this segment owns. Rows are contiguous
// in the block: header first, then body rows until the next structural row
// (another header, or an outside row — user/answer/notice/extension/…).

const PROCESS_BODY_ROW_KINDS: ReadonlySet<TranscriptRow["kind"]> = new Set([
  "tool",
  "tool-batch",
  "tool-group",
  "reasoning",
  "phase",
  "process-notice",
  "compaction",
] as Array<TranscriptRow["kind"]>);

/** Row keys belonging to the fold body directly after the header row with
 *  `headerRowKey` (the row key as indexed: `ph:<segmentKey>`). Empty when the
 *  header carries no body rows yet (still closed / blocks not rebuilt). */
export function foldBodyRowKeys(blocks: readonly TimelineBlock[], headerRowKey: string): string[] {
  for (const block of blocks) {
    const rows = block.rows;
    let headerIndex = -1;
    for (let i = 0; i < rows.length; i += 1) {
      if (String(rows[i].key) === headerRowKey) {
        headerIndex = i;
        break;
      }
    }
    if (headerIndex === -1) continue;
    const bodyKeys: string[] = [];
    for (let i = headerIndex + 1; i < rows.length; i += 1) {
      if (!PROCESS_BODY_ROW_KINDS.has(rows[i].kind)) break;
      bodyKeys.push(String(rows[i].key));
    }
    return bodyKeys;
  }
  return [];
}
