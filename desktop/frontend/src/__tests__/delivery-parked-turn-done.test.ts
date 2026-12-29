// Run: tsx src/__tests__/delivery-parked-turn-done.test.ts
// #9601: a new user turn supersedes the previous readiness checkpoint.
// A late completion from A must neither settle B nor offer A's checks again.

import { t } from "../lib/i18n";
import { initialState, reducer, type Item } from "../lib/useController";
import type { WireFinalReadiness } from "../lib/types";

type ReducerState = ReturnType<typeof reducer>;

let passed = 0;
let failed = 0;

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

function deliveryCards(state: ReducerState) {
  return state.items.filter((item): item is Extract<Item, { kind: "notice" }> =>
    item.kind === "notice" && item.variant === "delivery");
}

const readinessA: WireFinalReadiness = { missing: ["signoff"] };
const readinessB: WireFinalReadiness = { missing: ["verification"] };

function afterLateTurnA(outcome: "final_readiness" | "completed") {
  let state = reducer(initialState, { type: "user", text: "q0", seq: 0, submissionId: "s0" });
  state = reducer(state, { type: "turn_admitted", turnId: "turn-a", submissionId: "s0" });
  eq(state.activeTurnId, "turn-a", "the first turn owns the tab");
  // B's admission reaches the UI before A's terminal event.
  state = reducer(state, { type: "user", text: "q1", seq: 1, submissionId: "s1" });
  state = reducer(state, { type: "turn_admitted", turnId: "turn-b", submissionId: "s1" });
  eq(state.activeTurnId, "turn-b", "the newer turn owns the tab");

  const itemCount = state.items.length;
  state = reducer(state, { type: "event", e: {
    kind: "turn_done", turnId: "turn-a", outcome,
    ...(outcome === "final_readiness" ? { readiness: readinessA, err: "A needs sign-off" } : {}),
  } });
  eq(state.activeTurnId, "turn-b", "the newer turn keeps ownership");
  eq(state.running, true, "A's late event cannot stop B");
  eq(state.lastTurnIdAtDone, undefined, "A's late event does not record a completion");
  eq(state.items.length, itemCount, "A's late event adds no transcript rows");
  eq(deliveryCards(state).length, 0, "no acceptance card renders while B is in flight");
  return state;
}

for (const outcome of ["final_readiness", "completed"] as const) {
  process.stdout.write(`\nlate A (${outcome}) followed by normal completion of B\n`);
  const state = reducer(afterLateTurnA(outcome), { type: "event", e: { kind: "turn_done", turnId: "turn-b" } });
  eq(state.running, false, "B settles normally");
  eq(state.activeTurnId, undefined, "B releases the tab");
  eq(state.lastTurnIdAtDone, "turn-b", "B's own completion is recorded");
  eq(deliveryCards(state).length, 0, "B's completion cannot revive an acceptance card for A");
}

{
  process.stdout.write("\nonly B's own readiness requirements are actionable\n");
  const state = reducer(afterLateTurnA("final_readiness"), { type: "event", e: {
    kind: "turn_done", turnId: "turn-b", outcome: "final_readiness", readiness: readinessB, err: "B needs verification",
  } });
  eq(state.running, false, "B is no longer running when its acceptance card appears");
  eq(state.activeTurnId, undefined, "B's readiness completion releases the tab");
  eq(state.lastTurnIdAtDone, "turn-b", "B's readiness completion is recorded");
  const cards = deliveryCards(state);
  eq(cards.length, 1, "exactly one acceptance card remains");
  eq(cards[0]?.action, "continue_delivery", "B's card offers the recovery action");
  eq(cards[0]?.missing?.length, 1, "B does not inherit A's sign-off requirement");
  eq(cards[0]?.missing?.[0], "verification", "the only missing requirement belongs to B");
  eq(cards[0]?.detail, t("notice.deliveryIncompleteMissing", { items: t("notice.deliveryRequirementVerification") }),
    "the visible detail describes only B's verification requirement");
}

if (failed > 0) {
  console.error(`\n${failed} parked delivery test(s) failed; ${passed} passed.`);
  process.exit(1);
}
console.log(`\n${passed} parked delivery tests passed.`);
