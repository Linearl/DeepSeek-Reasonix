// tl2272: transcript date separators (今天 / 昨天 / YYYY-MM-DD day strips).
//
// A DERIVED presentation row — not a message row. It never enters the
// controller's item stream, so the tl2256 durable-id admission gate (K9) never
// sees one: separator rows carry no item/messageId, contribute no find text,
// and are not selectable. Day grouping is a pure function of the turn models'
// anchor timestamps, so every rebuild path (streaming chunks, tab switches,
// fold toggles) reproduces the same separator set — the virtual window's row
// model stays stable (the strip is an ordinary row of its day-opening turn's
// block and rides that block's measurement, no separate scroll-measurement
// surface).
//
// Label SSOT: formatDayLabel (tl1924, shared with HistoryPanel) renders the
// three forms; the day key itself reuses formatCalendarDate (tl1547, local
// calendar) so keys and labels can never disagree about what "a day" is.

import { formatCalendarDate, formatDayLabel } from "./messageTimestamp";
import type { Translator } from "./i18n";
import type { TurnModel } from "./transcriptRows";
import type { Item } from "./useController";

/** The day-opening anchor a separator row is built from. */
export interface DateSeparatorAnchor {
  /** Local YYYY-MM-DD key of the day this strip opens (= the row key suffix). */
  dayKey: string;
  /** The anchor timestamp (ms) the day was derived from. */
  atMs: number;
}

// The Item union only carries createdAt on user/assistant/notice/compaction
// members; duck-type the read so a new item kind stays source-compatible
// without widening this module's input type.
function itemCreatedAtMs(item: Item): number | undefined {
  const ms = (item as { createdAt?: unknown }).createdAt;
  return typeof ms === "number" && Number.isFinite(ms) && ms > 0 ? ms : undefined;
}

/**
 * A turn's date anchor: the user message's send time. Turns without a user
 * message (prelude / notice-only stretches) fall back to their first timed
 * item. undefined = untimed turn — it joins the previous day's segment and
 * never opens a separator of its own.
 */
export function turnDateAnchorMs(model: TurnModel): number | undefined {
  if (model.user) {
    const ms = itemCreatedAtMs(model.user);
    if (ms !== undefined) return ms;
  }
  for (const item of model.turnItems) {
    const ms = itemCreatedAtMs(item);
    if (ms !== undefined) return ms;
  }
  return undefined;
}

/**
 * Per-model separator decision, one forward pass over the chronological turn
 * models: the first turn of each new local day carries that day's anchor;
 * every later same-day turn carries undefined (同日不重复). Untimed turns
 * inherit the running day segment (they neither open a day nor shift the
 * boundary). buildTranscriptRowBlocks runs its row loop in reverse and reads
 * this precomputed decision by model index.
 */
export function computeDateSeparators(models: readonly TurnModel[]): Array<DateSeparatorAnchor | undefined> {
  const anchors: Array<DateSeparatorAnchor | undefined> = new Array(models.length);
  let lastDayKey: string | undefined;
  for (let index = 0; index < models.length; index += 1) {
    const atMs = turnDateAnchorMs(models[index]);
    // formatCalendarDate returns "" for non-finite input; atMs is already
    // validated, so the empty check only guards a hypothetical format change.
    const dayKey = atMs !== undefined ? formatCalendarDate(atMs) : "";
    if (atMs !== undefined && dayKey !== "" && dayKey !== lastDayKey) {
      anchors[index] = { dayKey, atMs };
      lastDayKey = dayKey;
    } else {
      anchors[index] = undefined;
    }
  }
  return anchors;
}

/** Row identity: one separator per local day per transcript. */
export function dateSeparatorRowKey(dayKey: string): string {
  return `d:${dayKey}`;
}

/**
 * The strip's label — tl1924's shared day-bucket formatter (今天/昨天/绝对
 * 日期), the same SSOT HistoryPanel and the session palette use. `now` is
 * explicit so tests can pin the render instant deterministically.
 */
export function dateSeparatorLabel(atMs: number, translator: Translator, now: Date): string {
  return formatDayLabel(atMs, translator, now) || formatCalendarDate(atMs);
}
