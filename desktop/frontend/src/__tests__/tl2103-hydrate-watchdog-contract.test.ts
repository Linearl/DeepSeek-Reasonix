// Run: npx tsx src/__tests__/tl2103-hydrate-watchdog-contract.test.ts
// tl2103: the「加载中…」hydrate spinner must have a hard upper bound — the
// 2026-12-08 freeze ended with the user staring at an endless spinner while
// backend load/save lock contention starved the hydrate. This contract pins
// the watchdog wiring so removing it fails the gate.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const controller = readFileSync(join(root, "lib/useController.ts"), "utf8");
const hydrateErrorState = readFileSync(join(root, "lib/hydrateErrorState.ts"), "utf8");

assert.match(hydrateErrorState, /export const HYDRATE_WATCHDOG_MS = 60_000/,
  "hydrateErrorState exports the 60s watchdog bound");
assert.match(hydrateErrorState, /hydrateWatchdogShouldFire/,
  "the watchdog guard helper exists");
assert.match(controller, /HYDRATE_WATCHDOG_MS/,
  "the controller arms the watchdog with the shared bound");
assert.match(controller, /setTimeout\(\(\) => \{[\s\S]{0,900}?type: "hydrate_error", reason, error: timeoutText[\s\S]{0,300}?\}, HYDRATE_WATCHDOG_MS\)/,
  "the watchdog dispatches hydrate_error (failure banner) on timeout");
assert.match(controller, /dispatchTo\(tabId, \{ type: "hydrate_done", completed: true \}\);\s*\n\s*disarmHydrateWatchdog\(\)/,
  "the watchdog is disarmed on hydrate_done");
assert.match(controller, /disarmHydrateWatchdog\(\);\s*\n\s*addBreadcrumb\("tab\.hydrate", `history failed/,
  "the watchdog is disarmed on the history failure exit");

for (const locale of ["zh", "en", "zh-TW"]) {
  const src = readFileSync(join(root, "locales", `${locale}.ts`), "utf8");
  assert.match(src, /"history\.hydrateTimeout"/, `${locale} carries the timeout banner copy`);
}

console.log("  PASS  tl2103 hydrate watchdog contract");
