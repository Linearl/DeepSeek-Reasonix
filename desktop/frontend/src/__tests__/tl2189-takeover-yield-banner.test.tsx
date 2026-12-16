// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2189-takeover-yield-banner.test.tsx
// tl2189 组件行为验收：下移 in-flow（A1）+ 超时折叠呼吸 chip（A2）+ 拖拽位置
// 记忆（A3）+ 三语文案消费（A4 组件侧）。挂载点层级序与三语键文本级断言在
// scripts/check-takeover-yield-banner.mjs（破坏即红契约）。
//
// 注意：App 用 key={notice.at} 让每条新通知重挂载（重置折叠相位）；本测试的
// 各场景渲染同样按 at 换 key 镜像该语义——同 root 不换 key 会让 useState 初
// 始化不重跑（实例复用），与生产行为不符。

import { JSDOM } from "jsdom";
import { act } from "react";
import type { AppBindings } from "../lib/bridge";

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

console.log("\ntl2189 takeover yield banner");

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
(window as unknown as { go?: unknown }).go = { main: { App: {} as Partial<AppBindings> } };

const [{ createRoot }, { LocaleProvider }, { TakeoverYieldBanner }] = await Promise.all([
  import("react-dom/client"),
  import("../lib/i18n"),
  import("../components/TakeoverYieldBanner"),
]);

const host = document.getElementById("root");
if (!host) throw new Error("missing root");
const root = createRoot(host);
const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
// LocaleProvider 字典异步加载；轮询等待内容出现（上限 ~2s），避免时序假红。
const until = async (probe: () => boolean, budgetMs = 2000) => {
  const deadline = Date.now() + budgetMs;
  while (Date.now() < deadline) {
    if (probe()) return true;
    await sleep(20);
  }
  return probe();
};

let noticeSeq = 0;
const notice = (kind: string, detail = "") => ({ kind, path: "/s.jsonl", detail, at: ++noticeSeq });
// unmount/remount 场景下切换活跃 root；renderNotice 始终打在活跃 root 上。
let currentRoot = root;

const renderNotice = async (kind: string, opts: { detail?: string; foldMs?: number; onExpand?: () => void } = {}) => {
  const at = noticeSeq + 1;
  await act(async () => {
    currentRoot.render(
      <LocaleProvider>
        <TakeoverYieldBanner key={at} notice={notice(kind, opts.detail)} onExpand={opts.onExpand} foldMs={opts.foldMs} />
      </LocaleProvider>,
    );
  });
  await act(async () => {
    await sleep(20);
  });
};

const bannerEl = () => document.querySelector<HTMLElement>("[data-takeover-yield-banner]");
const chipEl = () => document.querySelector<HTMLElement>("[data-takeover-yield-chip]");

// ── A1：展开态 in-flow（无 fixed 内联定位）───────────────────────────────
await renderNotice("forced", { detail: "远端中断", foldMs: 60000 });
const banner = bannerEl();
ok(banner !== null, "expanded banner renders at session area (in-flow slot)");
ok(banner?.style.position === "" && !banner?.style.top, "expanded banner carries no fixed/absolute inline positioning");
ok(banner?.getAttribute("role") === "status", "expanded banner exposes role=status");
ok(
  await until(() => bannerEl()?.textContent?.includes("took over forcibly: 远端中断") === true),
  "forced+detail message renders localized (en) with detail",
);

// ── A2：超时折叠呼吸 chip + 点击展开 ────────────────────────────────────
// 「折叠前」用长时限实例断言（30ms 实例的计时器会在渲染 flush 间隙触发，
// 折叠前状态断言与折叠断言拆两个实例，互不抢跑）。
await renderNotice("yielding", { foldMs: 60000 });
ok(bannerEl() !== null && chipEl() === null, "before timeout: banner stays expanded, no chip");
await renderNotice("yielding", { foldMs: 30 });
await act(async () => {
  await sleep(80);
});
const chip = chipEl();
ok(chip !== null && bannerEl() === null, "after fold timeout: banner collapses to floating chip");
ok(chip?.classList.contains("takeover-yield-chip--breath") === true, "folded chip carries the breathing animation class");
ok(chip?.getAttribute("aria-label") === "Show the takeover notice", "folded chip exposes localized expand hint (en)");

await act(async () => {
  chip?.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0 }));
  chip?.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, cancelable: true, button: 0 }));
  await sleep(10);
});
ok(bannerEl() !== null && chipEl() === null, "clicking the chip (no drag) re-expands the banner");

let expands = 0;
await renderNotice("yielding", { foldMs: 30, onExpand: () => { expands += 1; } });
await act(async () => {
  await sleep(80);
});
await act(async () => {
  const chip2 = chipEl();
  chip2?.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0 }));
  chip2?.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, cancelable: true, button: 0 }));
  await sleep(10);
});
ok(expands === 1, "chip expansion fires the onExpand callback (App lifetime re-arm)");

// ── A3：拖拽 + 位置记忆 ─────────────────────────────────────────────────
dom.window.localStorage.setItem("reasonix.takeoverYieldChip.v1", JSON.stringify({ x: 100, y: 100 }));
await renderNotice("rollback", { detail: "请求已撤回", foldMs: 10 });
await act(async () => {
  await sleep(60);
});
const chip3 = chipEl();
ok(chip3 !== null, "rollback notice folds to chip as well");
ok(chip3?.style.left === "100px" && chip3?.style.top === "100px", "chip restores persisted position from localStorage");
await act(async () => {
  chip3?.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 100, clientY: 100 }));
  chip3?.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, cancelable: true, clientX: 140, clientY: 160 }));
  chip3?.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, cancelable: true, button: 0, clientX: 140, clientY: 160 }));
  await sleep(10);
});
ok(chip3?.style.left === "140px" && chip3?.style.top === "160px", "drag moves the chip to the dropped position");
const stored = JSON.parse(dom.window.localStorage.getItem("reasonix.takeoverYieldChip.v1") ?? "{}") as { x?: number; y?: number };
ok(stored.x === 140 && stored.y === 160, "dragged position is persisted to localStorage");

// 重新挂载读回（刷新/重启等价场景：新实例从 localStorage 起位）
await act(async () => {
  root.unmount();
});
const root2 = createRoot(host);
currentRoot = root2;
const atRemount = noticeSeq + 1;
await act(async () => {
  root2.render(
    <LocaleProvider>
      <TakeoverYieldBanner key={atRemount} notice={notice("yielded")} foldMs={10} />
    </LocaleProvider>,
  );
});
await act(async () => {
  await sleep(60);
});
const chip4 = chipEl();
ok(chip4?.style.left === "140px" && chip4?.style.top === "160px", "fresh instance restores the persisted position after remount");

// 拖拽阈值：小于 4px 的指针序列视为点击（展开），不是拖动。
// 断言紧跟 act 之后同 tick 进行——该实例 foldMs=10，展开后 10ms 会重新折叠，
// 断言不得引入 sleep 让重折叠抢跑（重折叠本身是 A2 已验语义）。
await act(async () => {
  const chipNow = chipEl();
  chipNow?.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, cancelable: true, button: 0, clientX: 140, clientY: 160 }));
  chipNow?.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, cancelable: true, clientX: 142, clientY: 161 }));
  chipNow?.dispatchEvent(new MouseEvent("pointerup", { bubbles: true, cancelable: true, button: 0, clientX: 142, clientY: 161 }));
});
ok(bannerEl() !== null, "sub-threshold pointer sequence counts as a click (expands, does not drag)");
ok(chipEl() === null, "sub-threshold click collapsed the chip (expanded banner took its place)");

// ── A4 组件侧：rollbackPlain / unknown kind 透传 ────────────────────────
await renderNotice("rollback", { foldMs: 60000 });
ok(
  await until(() => bannerEl()?.textContent?.includes("wait timed out or the request was withdrawn") === true),
  "rollback without detail renders the plain fallback sentence",
);

await renderNotice("mystery-kind", { detail: "raw detail passthrough", foldMs: 60000 });
ok(
  await until(() => bannerEl()?.textContent?.includes("raw detail passthrough") === true),
  "unknown kind falls back to detail passthrough",
);

await act(async () => {
  root2.unmount();
});
dom.window.close();
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
