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
  currentResourceBudgetSnapshot,
  effectiveHistoryBodyBudgetBytes,
  effectiveMarkdownBudgetBytes,
  effectiveMaxResidentSessions,
} from "../lib/resourceBudgets";
import { TranscriptMarkdownCache } from "../lib/transcriptMarkdownCache";
import { TranscriptStore } from "../lib/transcriptStore";
import { prefetchTabTranscript, resetPrefetchState } from "../lib/transcriptPrefetch";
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

// ── 5. versioned snapshot push: monotonic, out-of-order pushes rejected ─────

const seqStore = new TranscriptStore(nullBackend);
const seedVersion = seqStore.budgetVersion;
const newer = { ...currentResourceBudgetSnapshot(), version: seedVersion + 1, maxResidentSessions: 6 };
ok(seqStore.applyBudgetSnapshot(newer), "a strictly newer snapshot is applied");
eq(seqStore.budgetVersion, seedVersion + 1, "applied version advances monotonically");
eq(seqStore.stats().maxResidentSessions, 6, "new snapshot's ceiling is live");
ok(!seqStore.applyBudgetSnapshot({ ...newer, version: seedVersion + 1, maxResidentSessions: 99 }), "an equal-version re-push is rejected");
ok(!seqStore.applyBudgetSnapshot({ ...newer, version: seedVersion, maxResidentSessions: 1 }), "an older (out-of-order) push is rejected");
ok(!seqStore.applyBudgetSnapshot({ ...newer, version: 0, maxResidentSessions: 2 }), "a version-0 push is rejected");
eq(seqStore.stats().maxResidentSessions, 6, "rejected pushes left no trace on the live ceilings");
ok(!Number.isNaN(seqStore.stats().budgetVersion) && seqStore.stats().budgetVersion === seedVersion + 1, "stats report the applied version");

// ── 6. runtime shrink in place: evictable session released, current page kept ──

function heavyEntries(tag: string, megChars: number): HistoryEntry[] {
  return [
    { entryId: `${tag}-e0`, turn: 1, order: 0, message: { role: "user", content: `${tag} question ${"x".repeat(megChars)}` }, refs: [] },
    { entryId: `${tag}-e1`, turn: 1, order: 1, message: { role: "assistant", content: `${tag} answer ${"y".repeat(megChars)}` }, refs: [] },
  ];
}

// Per-tab slice backend so loadLatest (the real session-creation path) seeds
// both sessions through the store's front door.
const shrinkBackend = {
  async HistorySliceForTab(tabID: string, _req: HistorySliceRequest): Promise<HistorySlice> {
    const entries = heavyEntries(tabID === "tab-live" ? "live" : "old", 512 * 1024);
    return {
      entries,
      nextCursor: "",
      hasOlder: false,
      totalTurns: 1,
      startTurn: 1,
      endTurn: 1,
      stale: false,
      revision: 1,
      revisionKnown: true,
      digest: `digest-${tabID}`,
    };
  },
  async HistoryContentForTab(): Promise<HistoryContentChunk> {
    return { data: "", done: true, stale: false } as HistoryContentChunk;
  },
};

const shrinkStore = new TranscriptStore(shrinkBackend);
await shrinkStore.loadLatest("tab-live", "C:/sessions/live.jsonl", { turns: 60, preferResident: false });
await shrinkStore.loadLatest("tab-old", "C:/sessions/old.jsonl", { turns: 60, preferResident: false });
shrinkStore.noteActiveTab("tab-live"); // the current page: pinned, never evictable
ok(shrinkStore.isResident("tab-live", "C:/sessions/live.jsonl"), "live session resident before the shrink");
ok(shrinkStore.isResident("tab-old", "C:/sessions/old.jsonl"), "old session resident before the shrink");
const before = shrinkStore.stats();
ok(before.bodyBytes > 2 * 1024 * 1024, `both sessions accounted (${before.bodyBytes} bytes)`);

// Push a synthetic newer snapshot shrinking the body budget below the total:
// the evictable (non-pinned, cooldown-elapsed) session is released in place,
// the pinned current page survives, no rebuild.
ok(
  shrinkStore.applyBudgetSnapshot({
    ...currentResourceBudgetSnapshot(),
    version: shrinkStore.budgetVersion + 1,
    historyBodyBudgetBytes: 512 * 1024,
    maxResidentSessions: 24,
    markdownBudgetBytes: currentResourceBudgetSnapshot().markdownBudgetBytes,
  }),
  "shrinking snapshot applied",
);
const after = shrinkStore.stats();
ok(after.bodyBytes < before.bodyBytes, `body shrank in place (${before.bodyBytes} -> ${after.bodyBytes})`);
ok(after.historyEvictions >= 1, "the released session is named as a budget eviction");
ok(shrinkStore.isResident("tab-live", "C:/sessions/live.jsonl"), "the pinned current page survives the shrink");
ok(!shrinkStore.isResident("tab-old", "C:/sessions/old.jsonl"), "the evictable background session was released");

// ── 7. markdown cache: runtime re-budget evicts unpinned entries, keeps pins ──

const cache = new TranscriptMarkdownCache(10 * 1024 * 1024);
cache.set("a", 1, { source: "a", blocks: [], selectionText: "", selectionRevision: 0, bytes: 100 * 1024 });
cache.set("b", 2, { source: "b", blocks: [], selectionText: "", selectionRevision: 0, bytes: 100 * 1024 });
cache.set("c", 3, { source: "c", blocks: [], selectionText: "", selectionRevision: 0, bytes: 100 * 1024 });
const releasePin = cache.pin("b", 2); // the "current page" of the markdown cache
cache.setBudgetBytes(50 * 1024); // runtime shrink to 50 KiB
ok(cache.bytes <= 100 * 1024 + 1, `cache shrank below budget+one entry (${cache.bytes})`);
ok(cache.get("b", 2) !== undefined, "the pinned selection entry survives the re-budget");
ok(cache.size() >= 1, "enforcement never empties the cache");
ok(cache.budgetBytes === 50 * 1024, "the cache budget itself is updated");
releasePin();

// ── 8. prefetch admission: unconfirmed snapshot blocks speculative reads ─────

resetPrefetchState();
const prefetchBackend = {
  sliceCalls: 0,
  async HistorySliceForTab(_tabID: string, _req: HistorySliceRequest): Promise<HistorySlice> {
    this.sliceCalls += 1;
    const entries: HistoryEntry[] = [1, 2, 3, 4].map((i) => ({
      entryId: `pf-${i}`,
      turn: Math.ceil(i / 2),
      order: i,
      message: { role: i % 2 ? "user" : "assistant", content: `pf ${i}` } as HistoryMessage,
      refs: [],
    }));
    return {
      entries,
      nextCursor: "",
      hasOlder: false,
      totalTurns: 2,
      startTurn: 1,
      endTurn: 2,
      stale: false,
      revision: 1,
      revisionKnown: true,
      digest: "digest-1",
    };
  },
  async HistoryContentForTab(): Promise<HistoryContentChunk> {
    return { data: "", done: true, stale: false } as HistoryContentChunk;
  },
};
const pfStore = new TranscriptStore(prefetchBackend, { evictCooldownMs: 0 });
const pfCandidate = { tabId: "tab-pf", sessionPath: "C:/sessions/pf.jsonl" };
// Store constructed before this tuning → its applied version is behind the
// live snapshot → speculative reads must wait for confirmation.
applyDesktopCacheTuning({ historyBodyBudgetMb: 480 });
ok(
  pfStore.budgetVersion !== currentResourceBudgetSnapshot().version,
  "precondition: store has not confirmed the newest snapshot",
);
prefetchTabTranscript(pfCandidate, { store: pfStore, force: true });
await Promise.resolve();
eq((prefetchBackend as { sliceCalls: number }).sliceCalls, 0, "unconfirmed snapshot blocks new speculative reads");
ok(pfStore.applyBudgetSnapshot(currentResourceBudgetSnapshot()), "confirmation applies the pending snapshot");
prefetchTabTranscript(pfCandidate, { store: pfStore, force: true });
await new Promise((resolve) => setTimeout(resolve, 20));
eq((prefetchBackend as { sliceCalls: number }).sliceCalls, 1, "after confirmation the speculative read proceeds");

process.stdout.write(`\n${passed} passed${failed ? `, ${failed} FAILED` : ""}\n`);
if (failed) process.exit(1);
