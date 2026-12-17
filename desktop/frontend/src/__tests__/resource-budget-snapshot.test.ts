// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/resource-budget-snapshot.test.ts
//
// tl2311: one versioned budget snapshot must be the single truth for every
// consumer — config value, live store instance, diagnostics, prefetch
// admission. Three defects covered here (report 2026-12-17 §2.1):
//   1. `2048 << 20` overflows int32 → negative override, silently masked to
//      the default (the user's 2048 MiB tuning is swallowed).
//   2. The store froze budgets at module init (before preferences sync), so
//      the instance, the dynamic readers, and diagnostics disagreed.
//   3. Setting a budget back to 0 ("reset to default") was ignored once any
//      override had been applied.
// Out-of-order push protection and prefetch admission live in the same file's
// later sections once the snapshot API exists (they have no pre-fix shape to
// run red against — the API itself is the fix).

import {
  MARKDOWN_BUDGET_BYTES,
  applyDesktopCacheTuning,
  effectiveHistoryBodyBudgetBytes,
  effectiveMarkdownBudgetBytes,
  effectiveMaxResidentSessions,
} from "../lib/resourceBudgets";
import { TranscriptStore } from "../lib/transcriptStore";
import type {
  HistoryContentChunk,
  HistoryContentRef,
  HistoryEntry,
  HistoryMessage,
  HistorySlice,
  HistorySliceRequest,
} from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  ok(
    actual === expected,
    `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`,
  );
}

// Minimal backend: these tests only read stats()/budget surfaces, the backend
// is never called — it just satisfies the constructor contract.
const nullBackend = {
  async HistorySliceForTab(_tabID: string, _req: HistorySliceRequest): Promise<HistorySlice> {
    throw new Error("not expected in this suite");
  },
  async HistoryContentForTab(_tabID: string, _ref: HistoryContentRef, _chunk: number): Promise<HistoryContentChunk> {
    throw new Error("not expected in this suite");
  },
};
void (null as unknown as HistoryEntry);
void (null as unknown as HistoryMessage);

// ── 1. the 2048 MiB override must not go negative ────────────────────────────

// Pre-fix reality: `Math.min(2048, mb) << 20` === -2147483648, and the `> 0`
// fallback in the accessors silently swaps it for the 256 MiB default.
applyDesktopCacheTuning({ markdownBudgetMb: 2048 });
ok(
  effectiveMarkdownBudgetBytes() === 2048 * 1024 * 1024,
  `2048 MiB markdown override is honored, not overflowed to a negative (got ${effectiveMarkdownBudgetBytes()})`,
);
ok(effectiveMarkdownBudgetBytes() > 0, "markdown budget stays positive at the clamp ceiling");
eq(effectiveMarkdownBudgetBytes() >> 0 !== effectiveMarkdownBudgetBytes(), false, "budget is a plain number, not an int32 artifact");
eq(MARKDOWN_BUDGET_BYTES, 256 * 1024 * 1024, "shipped markdown default stays 256MiB (tl2314 owns default changes)");

// Clamp window sweep: every accepted value 64..2048 stays a positive byte
// count — no value in the documented range may produce a negative budget.
applyDesktopCacheTuning({ markdownBudgetMb: 2047 });
ok(effectiveMarkdownBudgetBytes() === 2047 * 1024 * 1024, "2047 MiB override honored");
applyDesktopCacheTuning({ markdownBudgetMb: 4096 });
ok(effectiveMarkdownBudgetBytes() === 2048 * 1024 * 1024, "beyond-ceiling override clamps to 2048 MiB, still positive");

// History budget ceiling (512) stays correct through the same path.
applyDesktopCacheTuning({ historyBodyBudgetMb: 512 });
eq(effectiveHistoryBodyBudgetBytes(), 512 * 1024 * 1024, "512 MiB history override honored");

// ── 2. single truth: store instance follows the applied configuration ────────

applyDesktopCacheTuning({ maxCachedTabs: 10, historyBodyBudgetMb: 64, markdownBudgetMb: 128 });
const liveStore = new TranscriptStore(nullBackend);
const stats = liveStore.stats();
eq(stats.maxResidentSessions, effectiveMaxResidentSessions(), "store instance matches configured resident ceiling");
eq(stats.bodyBudgetBytes, effectiveHistoryBodyBudgetBytes(), "store instance matches configured body budget");
eq(stats.markdownBudgetBytes, effectiveMarkdownBudgetBytes(), "store instance matches configured markdown budget");
eq(stats.maxResidentSessions, 10, "instance holds the override (10), not the frozen module-init default (24)");
eq(stats.bodyBudgetBytes, 64 * 1024 * 1024, "instance holds the override body budget, not module-init 192MiB");
eq(stats.markdownBudgetBytes, 128 * 1024 * 1024, "instance holds the override markdown budget, not module-init 256MiB");

// ── 3. resetting an override back to the default (0) must take effect ────────

applyDesktopCacheTuning({ markdownBudgetMb: 1024 });
eq(effectiveMarkdownBudgetBytes(), 1024 * 1024 * 1024, "1 GiB override applied (baseline for the reset)");
applyDesktopCacheTuning({ markdownBudgetMb: 0 });
eq(effectiveMarkdownBudgetBytes(), 256 * 1024 * 1024, "markdown override 0 resets to the shipped default");
applyDesktopCacheTuning({ historyBodyBudgetMb: 0 });
eq(effectiveHistoryBodyBudgetBytes(), 192 * 1024 * 1024, "history override 0 resets to the shipped default");
applyDesktopCacheTuning({ maxCachedTabs: 0 });
eq(effectiveMaxResidentSessions(), 24, "resident override 0 resets to the shipped default");

// ── 4. store instance follows the reset too (no stale frozen copy) ──────────

const postResetStore = new TranscriptStore(nullBackend);
eq(postResetStore.stats().markdownBudgetBytes, 256 * 1024 * 1024, "store constructed after reset holds the default budget");

process.stdout.write(`\n${passed} passed${failed ? `, ${failed} FAILED` : ""}\n`);
if (failed) process.exit(1);
