// tl2494 acceptance (batch model-selection set operations, lib level):
//   1. 60-model scenario — select-all → clear → pick 3, and deselect-3 → invert
//      keeps exactly those 3 (user imports OpenAI and keeps 3 of 60 in four
//      selection operations);
//   2. invert twice is the identity under the caller's canonical candidate
//      order — set AND order restore, default model (first entry) never
//      drifts, for partial / full / empty selections;
//   3. scope discipline — filtering narrows the actionable range: hidden
//      selected items survive clear (dual case: hidden items wiped), locked /
//      out-of-scope items are never flipped by invert (dual case: invert
//      touching locked items), additions never duplicate.
//
// Run: node scripts/tsx-test.mjs src/__tests__/tl2494-model-selection.test.ts

import assert from "node:assert/strict";
import { invertModelSelection, subtractModelSelection, unionModelSelection } from "../lib/providerModelSelection";

const candidates = Array.from({ length: 60 }, (_, i) => `model-${String(i + 1).padStart(2, "0")}`);
// Canonical caller normalization (both pickers re-express a selection through
// the candidate order before it reaches state — editor: modelCandidateNames
// filter, draft picker: draft.candidates filter).
const normalize = (selection: string[]) => candidates.filter((id) => new Set(selection).has(id));
const allSelected = [...candidates];

// ── 1. 60-model scenario ────────────────────────────────────────────────────
{
  // select all (from empty) then clear everything: empty selection is a legal
  // draft state (staging allowed, saving still gated downstream).
  assert.deepEqual(normalize(unionModelSelection([], candidates)), candidates, "select-all from empty selects all 60");
  assert.deepEqual(subtractModelSelection(allSelected, candidates), [], "clear empties the selection in one operation");
  // clear → pick 3: single toggles land exactly those three, in pick order.
  const picked = unionModelSelection([], ["model-07", "model-31", "model-60"]);
  assert.deepEqual(picked, ["model-07", "model-31", "model-60"], "pick 3 after clear keeps exactly the three targets");
  // deselect 3 from the full list, then invert with the full scope: only the
  // three deselected models remain.
  const deselected = subtractModelSelection(allSelected, ["model-05", "model-25", "model-45"]);
  assert.equal(deselected.length, 57, "deselect 3 leaves 57 selected");
  const inverted = normalize(invertModelSelection(deselected, candidates));
  assert.deepEqual(inverted, ["model-05", "model-25", "model-45"], "invert after deselect-3 keeps exactly those 3");
  assert.equal(inverted[0], "model-05", "default-model priority: first entry is the first candidate in scope");
}

// ── 2. invert twice is the identity (partial / full / empty) ────────────────
{
  const partial = ["model-02", "model-17", "model-33", "model-48"];
  for (const [label, selection] of [["partial", partial], ["full", allSelected], ["empty", []]] as const) {
    const once = normalize(invertModelSelection([...selection], candidates));
    const twice = normalize(invertModelSelection(once, candidates));
    assert.deepEqual(twice, normalize([...selection]), `invert twice restores the ${label} selection set and order`);
  }
  // Explicit order pin: partial selection in a non-candidate order still
  // restores exactly, so the default model never drifts.
  const unordered = ["model-40", "model-03", "model-22"];
  const twice = normalize(invertModelSelection(normalize(invertModelSelection(unordered, candidates)), candidates));
  assert.deepEqual(twice, ["model-03", "model-22", "model-40"], "double invert restores non-candidate input order after normalization");
}

// ── 3. scope discipline ─────────────────────────────────────────────────────
{
  // Search matches 8 of 60; 6 editable, 2 locked (caller excludes them from
  // the scope — mirrors the discovery dialog where added rows are locked).
  const matched = candidates.slice(10, 18);
  const locked = matched.slice(0, 2);
  const editableScope = matched.filter((id) => !locked.includes(id));
  assert.equal(editableScope.length, 6, "scenario shape: 8 matched, 6 editable, 2 locked");
  // Selected before the search: the 2 locked matched models + 2 of the
  // editable 6 + two hidden models. Invert may only flip the editable 6 —
  // the 2 selected editable ones flip off (6-2=4 stay selected among the
  // editable matches), locked and hidden selections stay untouched.
  const before = ["model-11", "model-12", "model-13", "model-14", "model-30", "model-50"];
  const after = normalize(invertModelSelection(before, editableScope));
  assert.deepEqual(after, ["model-11", "model-12", "model-15", "model-16", "model-17", "model-18", "model-30", "model-50"], "invert flips only the 6 editable matches (4 selected within scope afterwards)");
  for (const lockedID of locked) {
    assert.ok(after.includes(lockedID), `dual: invert never flips locked model ${lockedID}`);
  }
  for (const hidden of ["model-30", "model-50"]) {
    assert.ok(after.includes(hidden), `hidden selected model ${hidden} survives the filtered invert`);
  }
  // Dual case: hidden items wiped — clear with the filtered scope must keep
  // every selected model the filter hides.
  const cleared = normalize(subtractModelSelection(before, editableScope));
  assert.deepEqual(cleared, ["model-11", "model-12", "model-30", "model-50"], "filtered clear keeps hidden and locked selections (dual: hidden wiped)");
  assert.deepEqual(normalize(unionModelSelection(before, editableScope)), ["model-11", "model-12", "model-13", "model-14", "model-15", "model-16", "model-17", "model-18", "model-30", "model-50"], "filtered select-all unions only the editable matches");
  // Additions never duplicate an already-selected ID.
  assert.deepEqual(unionModelSelection(["model-11", "model-99"], ["model-11", "model-12"]), ["model-11", "model-99", "model-12"], "union dedupes and keeps incoming order");
  // Empty / zero-match scope is inert for all three operations.
  for (const op of [unionModelSelection, subtractModelSelection, invertModelSelection]) {
    assert.deepEqual(op(before, []), before, "empty scope leaves the selection untouched");
  }
}

console.log("PASS tl2494: batch selection set operations (60-model scenario, double-invert identity, scope discipline)");
