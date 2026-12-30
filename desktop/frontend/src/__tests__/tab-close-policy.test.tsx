// Run: tsx src/__tests__/tab-close-policy.test.tsx
// Task 223 pins: batch close (关闭右侧/关闭其他) targets and the fork's
// detach-don't-block policy, including the upstream comparison record.
// Task 368 adds 关闭非活跃标签页 (keep the ACTIVE tab) to the same policy module.

import { readFileSync } from "node:fs";
import { resolve, dirname } from "node:path";
import { fileURLToPath } from "node:url";
import { selectCloseInactiveIds, selectCloseOtherIds, selectCloseRightIds, batchClosePolicy } from "../lib/tabClosePolicy";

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

const tabs = [{ id: "a" }, { id: "b" }, { id: "c" }, { id: "d" }];

console.log("\nTab batch-close policy (task 223)");

// 关闭其他: every tab except the menu tab; menu tab stays active.
const others = selectCloseOtherIds(tabs, "b");
ok(others.ids.join(",") === "a,c,d", "close-others selects every tab but the menu tab");
ok(others.nextActiveTabId === "b", "close-others activates the menu tab");

// 关闭右侧: strict right side; active tab on the right falls back to menu tab.
const right = selectCloseRightIds(tabs, "b", "d");
ok(right.ids.join(",") === "c,d", "close-right selects tabs strictly to the right");
ok(right.nextActiveTabId === "b", "closing the active right-side tab activates the menu tab");
const rightIdle = selectCloseRightIds(tabs, "b", "a");
ok(rightIdle.nextActiveTabId === undefined, "active tab outside the range keeps its selection");

// Boundary cases: last tab has no right side; empty menu is a no-op.
ok(selectCloseRightIds(tabs, "d", "d").ids.length === 0, "last tab closes nothing");
ok(selectCloseRightIds(tabs, null, "b").ids.length === 0, "no menu anchor closes nothing");
ok(selectCloseRightIds(tabs, "gone", "b").ids.length === 0, "a missing anchor never selects the entire strip");
ok(selectCloseRightIds([], "b", "b").ids.length === 0, "an empty strip closes nothing");
const split = [tabs[0], tabs[2], tabs[1]];
ok(selectCloseRightIds(split, "b", "c").ids.length === 0, "the secondary tab never closes its left neighbour");
const beforeSplit = selectCloseRightIds(split, "c", "b");
ok(beforeSplit.ids.join(",") === "b" && beforeSplit.nextActiveTabId === "c", "the last primary tab closes the active secondary and takes focus");
const noActive = selectCloseRightIds(split, "a", undefined);
ok(noActive.ids.join(",") === "c,b" && noActive.nextActiveTabId === undefined, "no active tab still uses visible order without forcing focus");
ok(selectCloseOtherIds(tabs, null).ids.length === 0, "no menu tab closes nothing");

// The policy itself: batch close never blocks — the residual upstream
// stop-prompt must not come back through this entry (task 223 acceptance 1/3),
// while the explicit stop entry remains the only stop_and_close path.
ok(batchClosePolicy() === "keep_running", "batch close always detaches active work (never stop_and_close)");

// 任务 368: 关闭非活跃标签页 — keep the ACTIVE tab, not the right-clicked one.
// Keyed differently from 关闭其他 on purpose: right-clicking a background tab
// and choosing it must not keep that background tab alive.
const inactive = selectCloseInactiveIds(tabs, "c");
ok(inactive.ids.join(",") === "a,b,d", "close-inactive selects every tab but the active one");
ok(inactive.nextActiveTabId === "c", "close-inactive keeps the active tab selected");
ok(selectCloseInactiveIds(tabs, null).ids.length === 0, "no active tab closes nothing");
const activeOnly = selectCloseInactiveIds([{ id: "only" }], "only");
ok(activeOnly.ids.length === 0, "single active tab closes nothing");
ok(hierarchyIsDisplayOnlyInactive(tabs, inactive), "close-inactive never reorders or renames the kept set");

function hierarchyIsDisplayOnlyInactive(all: { id: string }[], target: { ids: string[] }): boolean {
  const closed = new Set(target.ids);
  const kept = all.filter((tab) => !closed.has(tab.id)).map((tab) => tab.id);
  return kept.length === 1 && kept[0] === target.nextActiveTabId;
}

// Wiring guard: the menu entry exists in the TabBar and goes through the same
// helper (the policy module stays the single decision point, task 223 style).
{
  const tabBar = readFileSync(resolve(dirnameOf(), "../components/TabBar.tsx"), "utf8");
  ok(tabBar.includes('key: "close-inactive"'), "TabBar context menu offers 关闭非活跃标签页");
  ok(tabBar.includes("selectCloseInactiveIds(tabs, resolvedActiveTabId)"), "the menu entry keys off the ACTIVE tab id");
  // tl1290: the last tab is closable — the two per-tab close entries must not
  // be disabled when a single tab remains (the backend replenishes a fresh
  // session tab after the close). The structural guards on split-view /
  // close-other / close-inactive stay as they are.
  const closeCurrentBlock = tabBar.match(/key: "close-current",[\s\S]*?closeTabsFromMenu\(\[menuTabId\]\)/)?.[0] ?? "";
  ok(closeCurrentBlock.length > 0 && !closeCurrentBlock.includes("disabled"), "close-current stays enabled on the last tab (tl1290)");
  const stopCloseBlock = tabBar.match(/key: "stop-and-close",[\s\S]*?onTabStopAndClose\(target\)/)?.[0] ?? "";
  ok(stopCloseBlock.length > 0 && !stopCloseBlock.includes("disabled"), "stop-and-close stays enabled on the last tab (tl1290)");
}

// A split session can follow channel/replay tabs. Closing a registry entry must
// not short-circuit the remaining batch or skip a fallback to a session.
{
  const app = readFileSync(resolve(dirnameOf(), "../App.tsx"), "utf8");
  const finish = app.slice(app.indexOf("const finishTabClose ="), app.indexOf("const handleTabClose ="));
  ok(app.match(/\bonTabClosed\(/g)?.length === 1 &&
    /const closed = await closeTab\(id, policy\);\s*if \(!closed\) \{[^}]*return false;\s*\}\s*onTabClosed\(id\);/.test(finish),
    "a pending or failed close must never clear the split");
  ok(app.includes("splitActive={splitTabId !== null}") && app.includes("splitTarget={splitTarget}") &&
    app.includes("const secondary = splitState.secondaryTabId;"),
    "composer targets and actual send routing still consume the current split");
  const batch = app.slice(app.indexOf("const handleTabsClose ="), app.indexOf("const handleTabsReorder ="));
  const close = batch.indexOf("finishTabClose(id, batchClosePolicy())");
  ok(close >= 0, "the batch handler keeps running work attached to the background runtime");
  ok(batch.indexOf("activateChannelTab(nextActiveTabId)") > close &&
    batch.indexOf("activateSubagentReplayTab(nextActiveTabId)") > close,
    "channel/replay fallback cannot skip session closes");
  ok(!/if \(targets\.length === 0\)\s*\{?\s*[^}]*?return;/.test(batch) && batch.includes("enqueueTabSwitch(nextActiveTabId"),
    "a registry-only close can still focus the menu session");
  ok(!batch.includes("activateChannelTab(null)") && !batch.includes("activateSubagentReplayTab(null)"),
    "closing a split session does not deactivate an unrelated registry tab");
}

function dirnameOf(): string {
  return dirname(fileURLToPath(import.meta.url));
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
process.exit(failed > 0 ? 1 : 0);
