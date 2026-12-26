// Run: tsx src/__tests__/layout-style-defaults.test.ts

import { JSDOM } from "jsdom";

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

console.log("\nlayout style defaults");

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost" });
Object.defineProperty(dom.window, "innerWidth", { configurable: true, value: 1920 });
globalThis.window = dom.window as unknown as Window & typeof globalThis;

const layout = await import("../store/layout");

// tl2511: 1920×0.18=345.6 → round=346——响应式默认 clamp 上限随 SIDEBAR_MAX_WIDTH
// 300→400 抬升后，1920 视口的默认宽不再顶到旧上限 300，而是落在 346。
eq(layout.defaultSidebarWidth(), 346, "wide classic default remains responsive");
eq(layout.useLayoutStore.getState().sidebarWidth, 346, "shared store starts from the classic sidebar default");
eq(layout.useLayoutStore.getState().rightDockTreeWidth, 300, "shared store starts from the classic dock default");

// tl1450: both surviving layouts hydrate the same workbench-derived defaults.
layout.applyLayoutStyleDefaults();
eq(dom.window.localStorage.getItem("reasonix.layoutPreferences.v1"), null, "applying defaults does not overwrite user preferences");

eq(layout.useLayoutStore.getState().sidebarWidth, 346, "switching to workbench restores its responsive sidebar default");
eq(layout.useLayoutStore.getState().rightDockTreeWidth, 300, "switching to workbench restores its dock default");

layout.saveSidebarWidth(286);
layout.saveRightDockTreeWidth(344);
layout.useLayoutStore.getState().setSidebarWidth(286);
layout.useLayoutStore.getState().setRightDockTreeWidth(344);
layout.applyLayoutStyleDefaults();
eq(layout.useLayoutStore.getState().sidebarWidth, 286, "style hydration preserves a saved sidebar width");
eq(layout.useLayoutStore.getState().rightDockTreeWidth, 344, "style hydration preserves a saved dock width");

dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
