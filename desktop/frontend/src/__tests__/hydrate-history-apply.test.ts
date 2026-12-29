// Run: tsx src/__tests__/hydrate-history-apply.test.ts

import {
  activeTabHydrationPlan,
  canAdoptUnboundLiveSurface,
  duplicateLiveItemIds,
  hasCachedLiveTurn,
  hasReusableCachedTranscript,
  hydratedHistoryApplyMode,
  sameSessionHydrateIdentity,
  sameSessionPlaceholderItems,
  shouldPreferResidentHistory,
} from "../lib/hydrateHistoryApply";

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

console.log("\nhydrate history apply");

const mode = hydratedHistoryApplyMode;

// Task 232 (757e55058) reworked the skipHistory contract: a populated surface
// still skips, but an empty one must apply the peeked snapshot or switch-back
// renders nothing. The old blanket "skipHistory blocks apply" assertion was
// never updated with that change (main-line pre-existing red, 2026-09-25).
ok(mode(true, true, false, { items: [{ kind: "user" }] }) === "skip", "skipHistory blocks apply on a populated surface");
ok(mode(true, true, false, { items: [] }) === "replace", "skipHistory still applies the snapshot onto an empty surface (task 232)");
ok(mode(false, false, false, { items: [] }) === "skip", "missing projection blocks apply");
ok(mode(false, true, false, { items: [] }) === "replace", "idle empty surface applies history");
ok(mode(false, true, true, { running: true, items: [] }) === "replace", "running empty surface applies history");
ok(
  mode(false, true, true, { running: true, live: { text: "partial" }, items: [] }) === "replace",
  "a mid-stream surface with no rows yet applies history",
);
ok(
  mode(false, true, true, { running: true, items: [{ kind: "user" }] }) === "prepend",
  "a running turn with no history page behind it gets one prepended",
);
ok(
  mode(false, true, true, { running: true, historyTotalTurns: 3, items: [{ kind: "user" }] }) === "skip",
  "an already-hydrated running transcript is left alone",
);
// 任务726 (2026-10-10 调研-1): a live turn over a resident page the fetch just
// proved stale must REBASE — the legacy skip assumed the resident page covers
// the fetched one, which a background turn (idle→steer→auto-open) invalidates.
// The page landed in the bit bucket and the transcript stayed on the pre-turn
// surface until the projector caught up on its own.
ok(
  mode(false, true, true, { running: true, historyTotalTurns: 3, historyRevision: 10, items: [{ kind: "user" }] }, { items: [{ kind: "user" }], revision: 12 }) === "rebase",
  "a live turn over a provably older resident page rebases onto the fetched page (726)",
);
ok(
  mode(false, true, true, { running: true, historyTotalTurns: 3, historyRevision: 12, items: [{ kind: "user" }] }, { items: [{ kind: "user" }], revision: 12 }) === "skip",
  "a live turn over a same-revision resident page keeps the zero-cost skip",
);
ok(
  mode(false, true, true, { running: true, historyTotalTurns: 3, historyRevision: 15, items: [{ kind: "user" }] }, { items: [{ kind: "user" }], revision: 12 }) === "skip",
  "a fetched page older than the resident page never rolls the transcript back",
);
ok(
  mode(false, true, true, { running: true, historyTotalTurns: 3, items: [{ kind: "user" }] }, { items: [{ kind: "user" }], revision: 12 }) === "skip",
  "an unrevisioned resident page keeps the legacy skip (no ordering proof)",
);
ok(
  hasCachedLiveTurn({
    running: true,
    historyTotalTurns: 2,
    items: [{ kind: "assistant", streaming: true }],
  }),
  "streaming assistant counts as a cached live turn",
);
ok(
  !hasCachedLiveTurn({ running: true, items: [{ kind: "assistant", streaming: true }] }),
  "a live turn with no history page behind it is not cached",
);
ok(
  duplicateLiveItemIds(
    [{ kind: "user", id: "h1", text: "ask" }],
    [{ kind: "user", id: "l1", text: "ask" }, { kind: "assistant", id: "l2", text: "" }],
  ).join(",") === "l1",
  "a live row the page already carries is dropped",
);
ok(
  duplicateLiveItemIds(
    [{ kind: "user", id: "h1", text: "ask" }],
    [{ kind: "assistant", id: "l2", text: "" }],
  ).length === 0,
  "a live tail the page does not carry is kept",
);
ok(
  sameSessionPlaceholderItems({ sessionPath: "a.jsonl" }, { meta: { sessionPath: "b.jsonl" }, items: [{ kind: "user" }] }) === undefined,
  "foreign session items are not placeholders",
);
ok(
  (sameSessionPlaceholderItems({ sessionPath: "a.jsonl" }, { meta: { sessionPath: "a.jsonl" }, items: [{ kind: "user" }] }) ?? []).length === 1,
  "same-session items stay placeholders",
);
ok(
  sameSessionHydrateIdentity(
    { sessionPath: "a.jsonl", sessionGeneration: 3 },
    { sessionPath: "a.jsonl", sessionGeneration: 3 },
  ),
  "same path and generation prove the same session",
);
ok(
  !sameSessionHydrateIdentity(
    { sessionPath: "a.jsonl", sessionGeneration: 4 },
    { sessionPath: "a.jsonl", sessionGeneration: 3 },
  ),
  "different generations reject placeholders even when paths match",
);
ok(
  !sameSessionHydrateIdentity({ sessionPath: "" }, { sessionPath: "" }),
  "empty identities cannot prove the same session",
);
const sameSessionPlan = activeTabHydrationPlan(
  { sessionPath: "a.jsonl", sessionGeneration: 3, sessionRevision: 8, sessionDigest: "rev-8" },
  { sessionPath: "a.jsonl", sessionGeneration: 3 },
  false,
);
ok(sameSessionPlan.surfacePolicy === "preserve-current", "backend sync preserves a proven same-session surface");
ok(sameSessionPlan.loadOptions.preserveCachedHistory, "same-session backend sync may reuse its resident history");
const reboundPlan = activeTabHydrationPlan(
  { sessionPath: "a.jsonl", sessionGeneration: 4, sessionRevision: 9, sessionDigest: "rev-9" },
  { sessionPath: "a.jsonl", sessionGeneration: 3 },
  false,
);
ok(reboundPlan.surfacePolicy === "replace-surface", "backend sync replaces a generation-rebound surface");
ok(reboundPlan.loadOptions.sessionGeneration === 4, "replace-surface hydration carries the target generation fence");
const zero = { sessionPath: "a.jsonl" };
ok(sameSessionHydrateIdentity(zero, { ...zero, sessionGeneration: 0 }), "omitted and explicit zero describe the same binding");
ok(!sameSessionHydrateIdentity({ ...zero, sessionGeneration: 1 }, zero), "first positive generation replaces a bound zero generation");
const tail = { running: true, live: { text: "partial" }, items: [{ kind: "assistant", streaming: true }] };
ok(canAdoptUnboundLiveSurface({ ...zero, sessionGeneration: 1 }, undefined, tail, true, "live", "live"),
  "first binding adopts the same runtime's unpersisted live tail");
for (const state of [{ ...tail, historyPrefixCount: 1 }, { ...tail, items: [{ kind: "user", historyTurn: 1 }] }]) {
  ok(!canAdoptUnboundLiveSurface(zero, undefined, state, true, "live", "live"), "a persisted prefix cannot pass as an unbound live tail");
}
ok(
  canAdoptUnboundLiveSurface(
    { sessionPath: "a.jsonl", sessionGeneration: 3 },
    undefined,
    { running: true, live: { text: "partial" }, items: [{ kind: "assistant", streaming: true }] },
    true,
  ),
  "an unbound live runtime tail can be adopted before its first metadata snapshot",
);
ok(
  !canAdoptUnboundLiveSurface(
    { sessionPath: "a.jsonl" },
    { sessionPath: "b.jsonl" },
    { running: true, live: { text: "stale" }, items: [{ kind: "assistant", streaming: true }] },
    true,
  ),
  "a differently identified surface cannot be adopted as a live tail",
);
ok(
  !canAdoptUnboundLiveSurface(
    { sessionPath: "a.jsonl" },
    undefined,
    { running: true, historyTotalTurns: 1, hydrateHistoryLoaded: true, items: [{ kind: "assistant", streaming: true }] },
    true,
  ),
  "a surface with persisted history is never adopted without session identity",
);
ok(
  !canAdoptUnboundLiveSurface(
    { sessionPath: "a.jsonl" },
    undefined,
    { running: true, live: { text: "stale epoch" }, items: [{ kind: "assistant", streaming: true }] },
    true,
    "runtime-new",
    "runtime-old",
  ),
  "a mismatched runtime epoch rejects an unbound live tail",
);

ok(
  !shouldPreferResidentHistory(false, false),
  "retry / explicit no-cache hydrates must not serve the resident snapshot",
);
ok(shouldPreferResidentHistory(false, true), "preserveCachedHistory still allows a resident hit");
ok(shouldPreferResidentHistory(false, undefined), "unspecified preserveCachedHistory still allows a resident hit");
ok(!shouldPreferResidentHistory(true, true), "reset hydrates never prefer the resident snapshot");

const liveIdle = {
  items: [{ kind: "user" }, { kind: "assistant" }, { kind: "user" }],
  historyRevision: 10,
  historyDigest: "rev-10",
};
ok(
  mode(false, true, false, liveIdle, {
    items: [{ kind: "user" }],
    revision: 10,
    digest: "rev-10",
  }) === "skip",
  "idle transcript is not replaced by a shorter same-fingerprint resident snapshot",
);
ok(
  mode(false, true, false, liveIdle, {
    items: [{ kind: "user" }, { kind: "assistant" }, { kind: "user" }, { kind: "assistant" }],
    revision: 11,
    digest: "rev-11",
  }) === "replace",
  "a newer backend page still replaces the idle transcript",
);
ok(
  mode(false, true, false, { items: [] }, {
    items: [{ kind: "user" }],
    revision: 10,
    digest: "rev-10",
  }) === "replace",
  "empty idle surface still applies history",
);

// 2026-09-18 idle-resume regression: a surface that still holds rows but no history
// prefix (session resumed after a long idle, or a tab opened over a stale surface)
// used to pass the reuse check on `items.length > 0` alone while nothing was
// streaming, so the shared fetch was skipped and the user saw a transcript without
// its history — closing and reopening the tab appeared to fix it, because that clears
// the surface. Reuse now requires a history prefix in every case.
const sessionFile = "C:\\sessions\\20260917-012626.485579400-minimax-MiniMax-M3.jsonl";
const resumedSurface = {
  items: [{ kind: "assistant", streaming: false }],
  running: false,
  turnActive: false,
  historyPrefixCount: 0,
  meta: { sessionPath: sessionFile },
};
ok(
  hasReusableCachedTranscript(resumedSurface, sessionFile) === false,
  "an idle surface without a history prefix is not reusable (idle-resume regression)",
);
ok(
  hasReusableCachedTranscript({ ...resumedSurface, historyPrefixCount: 12 }, sessionFile) === true,
  "a resident surface with a history prefix is still reusable (task 151 fast path)",
);
ok(
  hasReusableCachedTranscript({ ...resumedSurface, running: true, historyPrefixCount: 3 }, sessionFile) === true,
  "a streaming surface behind a history prefix is still reusable (#8727)",
);
ok(
  hasReusableCachedTranscript({ items: [], historyPrefixCount: 0, meta: { sessionPath: sessionFile } }, sessionFile) === false,
  "an empty surface is never reusable",
);
ok(
  hasReusableCachedTranscript({ ...resumedSurface, historyPrefixCount: 5, meta: { sessionPath: "C:\\sessions\\other.jsonl" } }, sessionFile) === false,
  "a history prefix does not excuse a different session",
);

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
