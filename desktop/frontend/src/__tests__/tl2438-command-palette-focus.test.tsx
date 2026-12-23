// Run: node scripts/tsx-test.mjs src/__tests__/tl2438-command-palette-focus.test.tsx
// tl2438 命令面板打开/关闭连贯，退场立即交还键盘焦点。
// 验收矩阵三行（Esc/遮罩/命令跳转三关闭路径；退场未结束重开×3+旧回调返回；
// 减动直接定位、动画事件未到也能关闭、焦点不困在不可见层）。
// 反例对应：
//   R1 恢复 App 层立即卸载（{paletteOpen && (…)}）→ 组 7 源码断言红 + 组 4 宿主节点漂移红；
//   R2 仅延后关闭但退场层仍响应回车/点击 → 组 1/组 3 的「无二次提交」断言红；
//   R3 删 closing 焦点交还 → 组 1/组 2/组 5 的「焦点回触发点」断言红。
// 时序类用例同路径 ×3（偶发口径，20261216 拍板）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { useState } from "react";
import { CommandPalette, type PaletteItem } from "../components/CommandPalette";
import { LocaleProvider } from "../lib/i18n";

const testDir = dirname(fileURLToPath(import.meta.url));
// tl2438 源码契约断言：App 层挂载策略与 CSS 档位（app-chrome-tabs.test.ts 同法）。
const appSource = readFileSync(resolve(testDir, "../App.tsx"), "utf8");
const paletteSource = readFileSync(resolve(testDir, "../components/CommandPalette.tsx"), "utf8");
const stylesSource = readFileSync(resolve(testDir, "../styles.css"), "utf8");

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

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

async function wait(ms: number) {
  await new Promise((resolve) => setTimeout(resolve, ms));
}

function installDom(opts: { reduceMotion?: boolean } = {}) {
  const reduceMotion = opts.reduceMotion ?? false;
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLInputElement = dom.window.HTMLInputElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  // React 19 input polyfill（ChangeEventPlugin）探 IE 旧接口，jsdom 缺失时抛错。
  Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: (query: string) => ({
      matches: reduceMotion && query.includes("prefers-reduced-motion"),
      media: query,
      onchange: null,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
      dispatchEvent: () => false,
    }),
  });
  return dom;
}

// —— harness：宿主组件复刻 App 层「曾开常挂载」模式（tl2438 交付形态），
//    使「退场保留 + 快速重开不卸载子树」在组件树层面真实发生 ——

interface Harness {
  dom: JSDOM;
  root: Root;
  setOpen: (open: boolean) => Promise<void>;
  setItems: (items: PaletteItem[]) => Promise<void>;
  rerender: () => Promise<void>;
  queryInput: () => HTMLInputElement | null;
  hostNode: () => HTMLElement | null;
  runs: string[];
  closes: () => number;
}

let closeCount = 0;
let currentOpen = true;
let currentItems: PaletteItem[] = [];
const runLog: string[] = [];

function makeItem(id: string, title: string, group: string, extra: Partial<PaletteItem> = {}): PaletteItem {
  return {
    id,
    group,
    title,
    run: () => {
      runLog.push(id);
    },
    ...extra,
  };
}

function commandItems(count: number): PaletteItem[] {
  return Array.from({ length: count }, (_, i) =>
    makeItem(`cmd-${i}`, `Command ${i}`, "Commands", { compact: true }),
  );
}

function sessionItems(count: number): PaletteItem[] {
  return Array.from({ length: count }, (_, i) =>
    makeItem(`sess-${i}`, `Session ${i}`, "Sessions", { hint: `project-${i}` }),
  );
}

async function mountHarness(dom: JSDOM, initialItems: PaletteItem[]): Promise<Harness> {
  return mountHarnessWithHost(dom, initialItems, "persistent");
}

// immediate = App 旧形态（{paletteOpen && …} 关闭即卸载），作 R1 反例对照组：
// 该形态下「退场中间帧仍在」必须失败，证明常挂载组的行为断言有区分力。
async function mountHarnessWithHost(
  dom: JSDOM,
  initialItems: PaletteItem[],
  hostKind: "persistent" | "immediate",
): Promise<Harness> {
  closeCount = 0;
  runLog.length = 0;
  currentOpen = true;
  currentItems = initialItems;
  const rootEl = document.getElementById("root");
  if (!rootEl) throw new Error("missing root");
  const root = createRoot(rootEl);

  // 与 App.tsx tl2438 交付形态一致的宿主：首次打开前不挂载（懒加载语义），
  // 打开过后常挂载，由 CommandPalette 内部经 useMountTransition 管理退场。
  // immediate 宿主 = 旧形态（{open && …} 关闭即卸载），仅 R1 对照组使用。
  function Host() {
    const [everOpened, setEverOpened] = useState(false);
    if (currentOpen && !everOpened) setEverOpened(true);
    const showPalette = hostKind === "persistent" ? everOpened : currentOpen;
    return (
      <>
        {showPalette ? (
          <CommandPalette
            open={currentOpen}
            onClose={() => {
              closeCount += 1;
              currentOpen = false; // App 真实行为：onClose 后 open prop 翻 false
            }}
            items={currentItems}
            placeholder="Search"
            emptyText="No results"
          />
        ) : null}
      </>
    );
  }

  const rerender = async () => {
    await act(async () => {
      root.render(
        <LocaleProvider>
          <Host />
        </LocaleProvider>,
      );
      await flush();
    });
  };
  await rerender();
  return {
    dom,
    root,
    rerender,
    setOpen: async (open: boolean) => {
      currentOpen = open;
      await rerender();
    },
    setItems: async (items: PaletteItem[]) => {
      currentItems = items;
      await rerender();
    },
    queryInput: () => document.querySelector<HTMLInputElement>(".palette__input"),
    hostNode: () => document.querySelector<HTMLElement>(".palette"),
    runs: runLog,
    closes: () => closeCount,
  };
}

// jsdom 下 React 走 change-detection polyfill（先例：tl2433 typeText）。
function typeText(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(
    (input.ownerDocument.defaultView as unknown as typeof globalThis).HTMLInputElement.prototype,
    "value",
  )?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
  input.dispatchEvent(new KeyboardEvent("keyup", { key: "Process", bubbles: true }));
}

function pressKey(key: string, init: Partial<KeyboardEventInit> = {}) {
  const ev = new KeyboardEvent("keydown", { key, bubbles: true, cancelable: true, ...init });
  document.dispatchEvent(ev);
  return ev;
}

// 「触发点」：呼出面板前持焦点的元素（模拟从编辑器/按钮呼出）。
function installTrigger(): HTMLButtonElement {
  const btn = document.createElement("button");
  btn.textContent = "trigger";
  document.body.appendChild(btn);
  btn.focus();
  return btn;
}

function backdrop(): HTMLElement {
  const el = document.querySelector<HTMLElement>(".drawer-backdrop");
  if (!el) throw new Error("missing palette backdrop");
  return el;
}

// 「动画事件未到也能关闭」：jsdom 从不派发 animationend，卸载只能靠计时器兜底。
// 用轮询断言「终将卸载」（不钉固定时刻，避免与具体时长档位赛跑）；时长档位
// 本身由源码契约断言（--dur-fast / DUR_FAST）承载。
async function pollUntilGone(h: Harness, timeoutMs = 500) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    if (h.hostNode() === null) return true;
    // act 包让步：期间到期的退场计时器 setState 被提交；DOM 判断留在 act 外
    //（act 内读 DOM 只能看到排队前状态，会误判「未卸载」）。
    await act(async () => {
      await flush();
    });
  }
  return h.hostNode() === null;
}

function firstItem(): HTMLButtonElement {
  const el = document.querySelector<HTMLButtonElement>("[role='option']");
  if (!el) throw new Error("missing palette item");
  return el;
}

async function teardown(h: Harness) {
  await act(async () => {
    h.root.unmount();
  });
  h.dom.window.close();
}

console.log("\ntl2438 command palette open/close continuity");

// ── 首帧可输入（验收矩阵行 1 前提，×1 非时序）──
{
  const dom = installDom();
  const h = await mountHarness(dom, commandItems(6));
  const input = h.queryInput();
  ok(input !== null && document.activeElement === input, "input is focused on first open frame");
  ok(input !== null && input.value === "", "query is empty on first open");
  const selected = document.querySelector("[aria-selected='true']");
  ok(selected !== null, "first item is highlighted on first open");

  // 打开前宿主外无残留：宿主节点恰一个（曾开常挂载不产生双实例）
  ok(document.querySelectorAll(".palette").length === 1, "exactly one live palette after open");

  await teardown(h);
}

// ── 验收矩阵行 1a：Esc 关闭——退场立即交还焦点、退场层不响应事件、不被读屏访问（×3 时序）──
for (let round = 1; round <= 3; round += 1) {
  const dom = installDom();
  const trigger = installTrigger(); // open 边沿发生前触发点持焦点
  const h = await mountHarness(dom, commandItems(6));
  ok(document.activeElement === h.queryInput(), `[esc r${round}] input took focus on open (precondition)`);

  await act(async () => {
    pressKey("Escape");
    await h.rerender();
  });

  ok(h.closes() === 1, `[esc r${round}] onClose fired once`);
  ok(document.activeElement === trigger, `[esc r${round}] focus returned to trigger on the closing edge`);

  // 正常退场有连续画面：~40ms（<120ms）中间帧面板仍在 DOM
  await act(async () => {
    await wait(40);
  });
  const mid = h.hostNode();
  ok(mid !== null, `[esc r${round}] palette still mounted mid-exit (continuous exit)`);
  ok(mid !== null && mid.hasAttribute("inert"), `[esc r${round}] exiting palette is inert`);
  ok(backdrop().getAttribute("aria-hidden") === "true", `[esc r${round}] exiting palette is aria-hidden`);

  // 退场层不响应事件：点条目不执行（无二次提交）、回车不执行（键盘捕获已释放）
  const runsBefore = h.runs.length;
  await act(async () => {
    firstItem().click();
    pressKey("Enter");
    await h.rerender();
  });
  ok(h.runs.length === runsBefore, `[esc r${round}] item click and Enter during exit do not re-run`);

  // 退场完成：面板卸载（动画事件从未派发也按时长关闭——计时器兜底）
  ok(await pollUntilGone(h), `[esc r${round}] palette unmounted after exit window`);

  await teardown(h);
}

// ── 验收矩阵行 1b：遮罩点击关闭——同路径焦点交还（×3 时序）──
for (let round = 1; round <= 3; round += 1) {
  const dom = installDom();
  const trigger = installTrigger();
  const h = await mountHarness(dom, commandItems(6));

  await act(async () => {
    backdrop().click(); // 遮罩点击关闭（面板内点击不关闭）
    await h.rerender();
  });

  ok(h.closes() === 1, `[backdrop r${round}] onClose fired once`);
  ok(document.activeElement === trigger, `[backdrop r${round}] focus returned to trigger on the closing edge`);

  ok(await pollUntilGone(h), `[backdrop r${round}] palette unmounted after exit window`);

  await teardown(h);
}

// ── 验收矩阵行 1c：命令跳转关闭——新目标立即接管焦点，旧面板不抢回、无二次提交（×3 时序）──
for (let round = 1; round <= 3; round += 1) {
  const dom = installDom();
  const newTarget = document.createElement("input");
  newTarget.id = "new-surface-input";
  document.body.appendChild(newTarget);
  // 命令项：run 同步打开新面板并让新目标抓焦点（App 内跳转命令的真实形态）
  const h = await mountHarness(dom, [
    makeItem("jump-cmd", "Jump to somewhere", "Commands", {
      run: () => {
        runLog.push("jump-cmd");
        newTarget.focus();
      },
    }),
  ]);

  await act(async () => {
    pressKey("Enter"); // 执行高亮命令（跳转关闭路径）
    await h.rerender();
  });

  ok(h.runs.length === 1, `[jump r${round}] command executed exactly once (no double submit)`);
  ok(document.activeElement === newTarget, `[jump r${round}] new target keeps focus (palette does not steal it back)`);
  ok(h.closes() === 1, `[jump r${round}] onClose fired once`);

  ok(await pollUntilGone(h), `[jump r${round}] palette unmounted after exit window`);

  await teardown(h);
}

// ── 验收矩阵行 2：退场未结束重开连做 3 次 + 旧回调返回——单面板、词与高亮正确、无残留（×3 时序）──
for (let round = 1; round <= 3; round += 1) {
  const dom = installDom();
  const h = await mountHarness(dom, commandItems(6));
  let hostNodeAtFirstOpen: HTMLElement | null = h.hostNode();

  // 退出动画（120ms）未结束时重开，连做 3 次
  await act(async () => {
    await h.setOpen(false);
    await wait(30);
    await h.setOpen(true);
    await wait(30);
    await h.setOpen(false);
    await wait(30);
    await h.setOpen(true);
    await h.rerender();
  });

  const input = h.queryInput();
  ok(document.querySelectorAll(".palette").length === 1, `[reopen r${round}] exactly one live palette`);
  ok(hostNodeAtFirstOpen !== null && h.hostNode() === hostNodeAtFirstOpen, `[reopen r${round}] palette host node was never remounted`);
  ok(input !== null && input.value === "", `[reopen r${round}] query cleared on the new open edge`);
  ok(input !== null && document.activeElement === input, `[reopen r${round}] input re-focused on the new open edge`);
  ok(document.querySelector("[aria-selected='true']") !== null, `[reopen r${round}] first item highlighted on the new open edge`);

  // 旧回调返回：迟到一轮的 items 增补不得卸载新面板或破坏状态
  await act(async () => {
    await h.setItems([...commandItems(6), ...sessionItems(12)]);
  });
  ok(document.querySelectorAll(".palette").length === 1, `[reopen r${round}] single palette after stale callback returns`);
  const after = h.queryInput();
  ok(after !== null && document.activeElement === after, `[reopen r${round}] focus stable after stale callback`);

  // 旧 timer 不卸载新面板：越过最初一轮的 120ms 退场窗口后面板仍挂载
  await act(async () => {
    await wait(150);
  });
  ok(h.hostNode() !== null, `[reopen r${round}] stale exit timer did not unmount the new panel`);

  // 关闭后无监听/计时器残留：再关闭等退场完，按键无行为、无 onClose 触发
  await act(async () => {
    await h.setOpen(false);
  });
  await act(async () => {
    await wait(160);
  });
  const runsBefore = h.runs.length;
  await act(async () => {
    pressKey("Enter");
    pressKey("ArrowDown");
    pressKey("Escape");
    await h.rerender();
  });
  ok(h.runs.length === runsBefore && h.closes() === 0, `[reopen r${round}] no keyboard listener residue after final close`);
  ok(await pollUntilGone(h), `[reopen r${round}] palette fully unmounted after final close`);

  await teardown(h);
}

// ── 验收矩阵行 3a：系统减弱动画——直接定位，无平移无等待，焦点不困在不可见层（×3 时序）──
for (let round = 1; round <= 3; round += 1) {
  const dom = installDom({ reduceMotion: true });
  const h = await mountHarness(dom, commandItems(6));
  const trigger = installTrigger();
  await act(async () => {
    trigger.focus();
    await h.rerender();
  });

  await act(async () => {
    pressKey("Escape");
    await h.rerender();
  });

  // 减动：不等待 120ms 退场窗口——10ms 内已卸载（直接定位）
  await act(async () => {
    await wait(10);
  });
  ok(h.hostNode() === null, `[reduced r${round}] palette unmounted without the exit wait`);
  ok(document.activeElement === trigger, `[reduced r${round}] focus returned before/at unmount (not trapped)`);

  await teardown(h);
}

// ── R1 反例对照组（内建）：父层立即卸载形态（App 旧形态）下退场画面断掉——
//    证明常挂载组的「中间帧仍在」「焦点交还」断言有区分力（×1）──
{
  const dom = installDom();
  const trigger = installTrigger();
  const h = await mountHarnessWithHost(dom, commandItems(6), "immediate");
  ok(h.hostNode() !== null, "[legacy-host] palette mounts while open (precondition)");

  await act(async () => {
    pressKey("Escape");
    await h.rerender();
  });
  await act(async () => {
    await wait(40);
  });
  ok(h.hostNode() === null, "[legacy-host] immediate-unmount host kills the palette mid-exit (control assertion)");
  ok(document.activeElement !== h.queryInput(), "[legacy-host] focus is not left on the unmounted input");

  await teardown(h);
}

// ── 源码契约断言（App 挂载策略 + CSS 档位 + 主题 closing 修复，×1）──
{
  // R1 反例锚点：App 层不得再按打开状态立即卸载命令面板
  ok(appSource.includes("paletteEverOpened"), "App keeps the palette mounted once opened (paletteEverOpened)");
  ok(!appSource.includes("{paletteOpen && ("), "App no longer unmounts the palette immediately on close ({paletteOpen && (…)})");
  ok(appSource.includes("<CommandPalette\n            open={paletteOpen}"), "App passes open={paletteOpen} to a persistent palette host");

  // JS 退场计时与 CSS 共享档位对齐（120ms = --dur-fast / DUR_FAST），无新增私有常量
  ok(paletteSource.includes("useMountTransition(open, DUR_FAST * 1000)"), "palette exit timer uses the shared fast token (120ms)");
  ok(paletteSource.includes('import { DUR_FAST } from "../lib/motion"'), "exit duration imported from shared motion tokens");

  // CSS：面板退场走 fast 档；遮罩退场与面板同步；退场层不吃指针事件
  ok(/\.palette\[data-state="closing"\]\s*\{[^}]*var\(--dur-fast\)/.test(stylesSource), "palette closing animation uses --dur-fast");
  ok(
    /\.drawer-backdrop:has\(> \.palette\)\[data-state="closing"\]\s*\{[^}]*animation-duration:\s*var\(--dur-fast\)/.test(stylesSource),
    "palette backdrop closing animation is pinned to the same fast token",
  );
  ok(
    /\.drawer-backdrop:has\(> \.palette\)\[data-state="closing"\]\s*\{[^}]*pointer-events:\s*none/.test(stylesSource),
    "exiting palette backdrop ignores pointer events",
  );

  // graphite 主题 closing 不再被入场动画覆盖（特异性修复）
  ok(
    /:root\[data-theme-style\] \.palette\[data-state="closing"\]\s*\{[^}]*palette-out/.test(stylesSource),
    "graphite theme keeps the exit animation in the closing state",
  );
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
