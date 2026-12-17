// resourceBudgets — single source for the expensive-resource ceilings the
// desktop transcript stack shares (task 137 / upstream #10295 semantics).
// Values match the post-raise defaults already used by transcriptStore; this
// module only consolidates them so store, preview, DOM, and diagnostics read
// one set. Changing a number here is a deliberate budget change, not a drive-by.

/** MiB → bytes as a plain float multiplication. `mb << 20` is an int32 bitwise
 * shift and goes NEGATIVE at 2048 MiB (2048 << 20 === -2147483648) — that was
 * the tl2311 defect swallowing the markdown ceiling's top override. Safe for
 * every value below 2^31 MiB as a JS number. Declared before the defaults so
 * no ceiling above is ever re-encoded with a shift. */
function mibToBytes(mb: number): number {
  return mb * 1024 * 1024;
}

/** Max simultaneously resident transcript sessions (weighted LRU). */
export const MAX_RESIDENT_SESSIONS = 24;

/** Global history body ceiling shared by all resident sessions. */
export const HISTORY_BODY_BUDGET_BYTES = mibToBytes(192); // 192 MiB

/** Global markdown parse-result cache ceiling. */
export const MARKDOWN_BUDGET_BYTES = mibToBytes(256); // 256 MiB

/** Tool payload preview: max UTF-8 bytes kept in a live preview slice. */
export const TOOL_PREVIEW_MAX_BYTES = 16 * 1024;

/** Markdown DOM: max HAST elements published per page/block batch. */
export const MARKDOWN_DOM_MAX_ELEMENTS = 4_000;

/** Markdown DOM: max table cells published before the table degrades. */
export const MARKDOWN_DOM_MAX_TABLE_CELLS = 8_000;

export type ResourceBudgetSnapshot = {
  maxResidentSessions: number;
  historyBodyBudgetBytes: number;
  markdownBudgetBytes: number;
  toolPreviewMaxBytes: number;
  markdownDomMaxElements: number;
  markdownDomMaxTableCells: number;
};

export function resourceBudgetSnapshot(): ResourceBudgetSnapshot {
  return {
    maxResidentSessions: MAX_RESIDENT_SESSIONS,
    historyBodyBudgetBytes: HISTORY_BODY_BUDGET_BYTES,
    markdownBudgetBytes: MARKDOWN_BUDGET_BYTES,
    toolPreviewMaxBytes: TOOL_PREVIEW_MAX_BYTES,
    markdownDomMaxElements: MARKDOWN_DOM_MAX_ELEMENTS,
    markdownDomMaxTableCells: MARKDOWN_DOM_MAX_TABLE_CELLS,
  };
}

// ── Task 161 / tl2311: user-tunable overrides (Settings → 缓存大小调整) ───────
//
// tl2311 single-truth contract: every consumer — store instances, dynamic
// readers, diagnostics, prefetch admission — reads the SAME applied state
// through `currentResourceBudgetSnapshot()` (versioned) or the effective*
// accessors below, which wrap the identical internal state. Nothing else may
// capture these numbers at module init and go stale (that was the defect: the
// transcript store froze DEFAULT_* consts before the preferences sync ran).
//
// `applyDesktopCacheTuning` bumps `snapshotVersion` monotonically on every
// actual change. Versioned snapshots flow to TranscriptStore via
// applyBudgetSnapshot(), which rejects versions older than the one it applied
// (out-of-order push protection) and shrinks releasable parts in place.

let overrideMaxResidentSessions = 0;
let overrideHistoryBodyBudgetBytes = 0;
let overrideMarkdownBudgetBytes = 0;

/**
 * Monotonic version of the applied budget state. 0 = shipped defaults, never
 * tuned; every actual change bumps by one. Consumers compare this against the
 * version they last applied to reject out-of-order (stale) pushes.
 */
let snapshotVersion = 0;

export type ResourceBudgetSnapshotVersioned = ResourceBudgetSnapshot & { version: number };

/**
 * The single live exit for the applied budget state: override-aware ceilings
 * plus the monotonic snapshot version. Store instances, diagnostics, and
 * prefetch admission all read here — no other module may snapshot these
 * numbers at import time (tl2311).
 */
export function currentResourceBudgetSnapshot(): ResourceBudgetSnapshotVersioned {
  return {
    version: snapshotVersion,
    maxResidentSessions: effectiveMaxResidentSessions(),
    historyBodyBudgetBytes: effectiveHistoryBodyBudgetBytes(),
    markdownBudgetBytes: effectiveMarkdownBudgetBytes(),
    toolPreviewMaxBytes: TOOL_PREVIEW_MAX_BYTES,
    markdownDomMaxElements: MARKDOWN_DOM_MAX_ELEMENTS,
    markdownDomMaxTableCells: MARKDOWN_DOM_MAX_TABLE_CELLS,
  };
}

/** Live (override-aware) ceilings; fall back to the shipped defaults. */
export function effectiveMaxResidentSessions(): number {
  return overrideMaxResidentSessions > 0 ? overrideMaxResidentSessions : MAX_RESIDENT_SESSIONS;
}
export function effectiveHistoryBodyBudgetBytes(): number {
  return overrideHistoryBodyBudgetBytes > 0 ? overrideHistoryBodyBudgetBytes : HISTORY_BODY_BUDGET_BYTES;
}
export function effectiveMarkdownBudgetBytes(): number {
  return overrideMarkdownBudgetBytes > 0 ? overrideMarkdownBudgetBytes : MARKDOWN_BUDGET_BYTES;
}

/**
 * Applies user preferences (MB units from [desktop] in config.toml). Bounds
 * clamp mis-tuning into safe ranges: tab states ≤64, body 32–512 MiB,
 * markdown 64–2048 MiB. A defined value ≤ 0 resets that ceiling to the
 * shipped default (0 previously kept a stale override — tl2311). Undefined
 * fields are left untouched. Bumps the snapshot version only when something
 * actually changed, so re-publishes don't churn the version.
 */
export function applyDesktopCacheTuning(prefs: { maxCachedTabs?: number; historyBodyBudgetMb?: number; markdownBudgetMb?: number }): void {
  let changed = false;
  if (prefs.maxCachedTabs !== undefined) {
    const tabs = Math.max(0, Math.min(64, Math.floor(prefs.maxCachedTabs)));
    if (tabs !== overrideMaxResidentSessions) {
      overrideMaxResidentSessions = tabs;
      changed = true;
    }
  }
  if (prefs.historyBodyBudgetMb !== undefined) {
    const mb = Math.floor(prefs.historyBodyBudgetMb);
    const bytes = mb > 0 ? mibToBytes(Math.max(32, Math.min(512, mb))) : 0;
    if (bytes !== overrideHistoryBodyBudgetBytes) {
      overrideHistoryBodyBudgetBytes = bytes;
      changed = true;
    }
  }
  if (prefs.markdownBudgetMb !== undefined) {
    const mb = Math.floor(prefs.markdownBudgetMb);
    const bytes = mb > 0 ? mibToBytes(Math.max(64, Math.min(2048, mb))) : 0;
    if (bytes !== overrideMarkdownBudgetBytes) {
      overrideMarkdownBudgetBytes = bytes;
      changed = true;
    }
  }
  if (changed) snapshotVersion += 1;
}
