// Run: tsx src/__tests__/checkpoint-drift-banner.test.tsx
//
// tl2024：checkpoint 外部改动漂移横幅组件测试（破坏即红对偶的渲染半边——
// 检测器半边在 internal/agent/session_checkpoint_drift_tl2024_test.go）。
// 契约：有 drift → 横幅出现且带两侧条数（15:03 形态可见，不再静默）；
// 无 drift（undefined = 检测关/未评估/无漂移）→ 横幅零渲染（默认视图零改动）。

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement, Node: dom.window.Node, localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { CheckpointDriftBanner } = await import("../components/CheckpointDriftBanner");
const { LocaleProvider } = await import("../lib/i18n");

const root = createRoot(document.getElementById("root")!);

async function render(drift: Parameters<typeof CheckpointDriftBanner>[0]["drift"]) {
  await act(async () => root.render(
    <LocaleProvider>
      <CheckpointDriftBanner drift={drift} />
    </LocaleProvider>,
  ));
}

// 15:03 形态：checkpoint 277 条 vs 事件日志 35 条。
const scene: Parameters<typeof CheckpointDriftBanner>[0]["drift"] = {
  replayMessages: 35,
  checkpointMessages: 277,
  checkpointMtimeUnix: 1764825780,
  eventsMtimeUnix: 1764825000,
};

await render(undefined);
assert.equal(document.querySelectorAll(".banner--warning").length, 0, "no drift = no banner (default view untouched)");
console.log("  PASS  absent verdict renders nothing");

await render(scene);
const banners = document.querySelectorAll(".banner--warning");
assert.equal(banners.length, 1, "drift present = exactly one advisory banner");
const text = banners[0].textContent ?? "";
assert.ok(text.length > 0, "banner carries copy");
assert.ok(text.includes("277"), "banner names the checkpoint count (15:03 shape made visible)");
assert.ok(text.includes("35"), "banner names the replay count");
const shelf = document.querySelector(".composer-guidance-shelf");
assert.equal(shelf?.getAttribute("role"), "status", "advisory banner is non-blocking (role=status, not alert)");
console.log("  PASS  15:03 shape renders one non-blocking advisory banner with both counts");

await render(undefined);
assert.equal(document.querySelectorAll(".banner--warning").length, 0, "verdict clearing removes the banner");
console.log("  PASS  cleared verdict unmounts the banner");

await act(async () => root.unmount());
dom.window.close();
console.log("\ncheckpoint-drift-banner: all assertions passed");
