// Run: node scripts/tsx-test.mjs src/__tests__/tl2088-lab-jump-scroll.test.tsx
//
// tl2088 验收套（设置搜索跳实验室后无滚动定位——命中 pane 行滚入视口）：
//  现象（20261208 用户报障）：搜索「级联审批」跳到实验室 sessionCollab 卡后
//  无滚动定位——该行在卡 pane 下方，用户需手动滚（764 管线只滚 rail 行）。
//  修复 = 命中面扩 pane 行锚（findLabSearchHit.anchor）+ 焦点 effect 补
//  「最后一跳」（别名行 lab-row-<DictKey> / 成员行 lab-toggle-<id> 既有锚，
//  锚缺失回退现行为零风险）。
//  ① 命中面单元：别名命中 → {卡id, 别名键}；成员命中 → {父卡, 成员id}；
//     卡头命中 → anchor=null；findLabEntryIdByQuery id 契约经委托零变化
//     （764 面回归锚）；空查询/无命中 → null。
//  ② 渲染断言（jsdom 挂全量 SettingsPanel，tl1791 同款桩桥）：搜索「级联审批」
//     点实验室 → 事故行（lab-row-settings.cascadeApproval）收到 scrollIntoView
//     且合成几何下滚入视口（getBoundingClientRect 可见性断言）；
//     764 rail 行滚动回归保留（同批两跳）。
//  ③ 成员命中面：「回答风格」→ lab-toggle-outputStyle 行收到 scrollIntoView
//     并滚入视口（tl1791 既有稳定锚零新增登记的机制面）。
//  ④ 破坏即红：去掉最后一跳调用（anchor 不消费）→ scrollIntoView 不发生 →
//     scrollTop 停留 0 → 可见性断言必红；锚缺失行（卡头命中/深链）回退
//     现行为——只滚 rail 行，零 pane 滚动（④c 零行为锚）。

import { readFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { JSDOM } from "jsdom";
import type { DictKey } from "../locales/en";

// tl 1284/1791 同款：SettingsPanel import 图带 vite 资源约定（.css / ?raw yaml /
// ?url），tsx-runner 不认——resolve 层就地内联。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css")) {
      return { url: "data:text/javascript,export default {};", shortCircuit: true };
    }
    if (specifier.endsWith("?raw")) {
      const resolved = nextResolve(specifier.slice(0, -"?raw".length), context);
      const text = readFileSync(new URL(resolved.url), "utf8");
      return { url: `data:text/javascript,export default ${encodeURIComponent(JSON.stringify(text))};`, shortCircuit: true };
    }
    if (specifier.endsWith("?url")) {
      const resolved = nextResolve(specifier.slice(0, -"?url".length), context);
      return { url: `data:text/javascript,export default ${encodeURIComponent(JSON.stringify(resolved.url))};`, shortCircuit: true };
    }
    return nextResolve(specifier, context);
  },
});

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}

console.log("\ntl2088 lab jump scroll (hit pane row scrolls into view)");

// ── ① 命中面单元：anchor 语义 ───────────────────────────────────────────────
const { findLabEntryIdByQuery, findLabSearchHit } = await import("../lab/labLayout");
const { LAB_LAYOUT_DEFAULT_DATA } = await import("../lab/labLayoutDefault");
const { zh } = await import("../locales/zh");
const zhT = (key: DictKey) => zh[key];

{
  const hit = findLabSearchHit(LAB_LAYOUT_DEFAULT_DATA, "级联审批", zhT);
  ok(hit?.id === "sessionCollab" && hit?.anchor === "settings.cascadeApproval",
    "incident query 级联审批 → sessionCollab card + pane-row anchor (settings.cascadeApproval)");
  ok(findLabEntryIdByQuery(LAB_LAYOUT_DEFAULT_DATA, "级联审批", zhT) === "sessionCollab",
    "findLabEntryIdByQuery id contract unchanged via delegation (764 face)");
  const member = findLabSearchHit(LAB_LAYOUT_DEFAULT_DATA, "回答风格", zhT);
  ok(member?.id === "interactionPresentation" && member?.anchor === "outputStyle",
    "member hit 回答风格 → parent card + member-id anchor (lab-toggle-outputStyle)");
  const card = findLabSearchHit(LAB_LAYOUT_DEFAULT_DATA, "跨会话协作", zhT);
  ok(card?.id === "sessionCollab" && card?.anchor === null,
    "card-label hit → anchor null (pane top = card head, no last hop needed)");
  ok(findLabSearchHit(LAB_LAYOUT_DEFAULT_DATA, "", zhT) === null
    && findLabSearchHit(LAB_LAYOUT_DEFAULT_DATA, "   ", zhT) === null
    && findLabSearchHit(LAB_LAYOUT_DEFAULT_DATA, "绝对不存在的条目词", zhT) === null,
    "empty / blank / no-hit query → null (zero behavior)");
}

// ── ② 渲染断言：jsdom 挂全量 SettingsPanel，走真实搜索→跳转管线 ────────────
const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  Event: dom.window.Event,
  CustomEvent: dom.window.CustomEvent,
  localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
// 强制 zh locale（LocaleProvider readPref 恒 ""，detectLocale 走 navigator.
// language；jsdom 默认 en-US → 英文界面，查询词/导航定位都需 zh 词面）。
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

// —— 合成几何模型（anchored-popover-scroll 同款手法）：jsdom 无布局，给命中
// —— pane 行预定义「文档纵坐标」，scrollIntoView 桩按 block:center 推进假
// —— scrollTop，getBoundingClientRect 反映滚动后位置。去掉最后一跳调用 →
// —— scrollTop 停 0 → 行 rect 仍在视口外 → 可见性断言红（破坏即红）。
const VIEW_H = 600;
const ROW_H = 64;
// 合成文档位：都远在首屏（600px）之下——模拟「目标项在页面下方」。
const SYNTH_TOP = new Map<string, number>([
  ["lab-row-settings.cascadeApproval", 2400],
  ["lab-toggle-outputStyle", 1800],
]);
let fakeScrollTop = 0;
type ScrollRecord = { el: Element; block: string | undefined };
const scrollCalls: ScrollRecord[] = [];
const originalGetBoundingClientRect = dom.window.HTMLElement.prototype.getBoundingClientRect;
dom.window.HTMLElement.prototype.getBoundingClientRect = function getBoundingClientRect(this: HTMLElement) {
  const tid = this.getAttribute?.("data-testid");
  if (tid != null && SYNTH_TOP.has(tid)) {
    const top = SYNTH_TOP.get(tid)! - fakeScrollTop;
    return { top, bottom: top + ROW_H, left: 0, right: 400, width: 400, height: ROW_H, x: 0, y: top, toJSON: () => ({}) } as DOMRect;
  }
  return originalGetBoundingClientRect.call(this);
};
dom.window.Element.prototype.scrollIntoView = function scrollIntoView(
  this: Element,
  arg?: boolean | ScrollIntoViewOptions,
) {
  const block = typeof arg === "object" ? arg?.block : undefined;
  scrollCalls.push({ el: this, block });
  const tid = this.getAttribute?.("data-testid");
  if (tid != null && SYNTH_TOP.has(tid)) {
    const docTop = SYNTH_TOP.get(tid)!;
    // block:"center" 语义：行中心对齐视口中心（与实现面 block:"center" 对齐）。
    fakeScrollTop = docTop + ROW_H / 2 - VIEW_H / 2;
  }
};
Object.defineProperty(dom.window, "innerHeight", { configurable: true, value: VIEW_H });

// 桩桥：tl1791 同款（fixture 可变，其余方法兜底 async()=>null）。
const fixture: Record<string, unknown> = { desktopLanguage: "zh" };
Object.assign(dom.window, {
  go: {
    main: {
      App: new Proxy({
        Settings: async () => JSON.parse(JSON.stringify(fixture)) as Record<string, unknown>,
        DesktopStartupSettings: async () => JSON.parse(JSON.stringify(fixture)) as Record<string, unknown>,
        GetModelSettingsApplication: async () => ({ application: "current" as const }),
        ListAddressableSessions: async () => [],
      }, {
        get(target, prop: string) {
          if (prop in target) return (target as Record<string, unknown>)[prop];
          return async () => null;
        },
      }),
    },
  },
});

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { SettingsPanel } = await import("../components/SettingsPanel");
// 预热实验室 lazy chunk（同一 ESM 缓存，Suspense promise 立即就绪）。
await import("../components/ExperimentalLabSection");

const root: ReturnType<typeof createRoot> = createRoot(document.getElementById("root")!);
let mountSeq = 0;
const mountPanel = () => act(async () => {
  mountSeq += 1;
  root.render(
    <LocaleProvider>
      <SettingsPanel
        key={`tl2088-mount-${mountSeq}`}
        desktopPlatform="windows"
        onClose={() => {}}
        onChanged={() => {}}
        onUseSubagent={() => {}}
      />
    </LocaleProvider>,
  );
});
const settle = async (rounds = 8) => {
  for (let i = 0; i < rounds; i += 1) await act(async () => { await new Promise((r) => setTimeout(r, 0)); });
};
const waitFor = async (predicate: () => boolean, label: string) => {
  for (let i = 0; i < 120 && !predicate(); i += 1) {
    await act(async () => { await new Promise((r) => setTimeout(r, 4)); });
  }
  ok(predicate(), label);
};
const q = (selector: string) => document.querySelector(selector);

/** 搜索框输入查询词（React 受控 input：原生 setter + input 事件，act 包裹）。 */
const typeQuery = (text: string) => {
  const input = q(".settings-center__nav input");
  if (!input) throw new Error("nav search input not found");
  const proto = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!;
  act(() => {
    proto.call(input, text);
    input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  });
};
const clickLabNavItem = () => {
  const btn = Array.from(document.querySelectorAll("nav.settings-center__nav button"))
    .find((b) => b.textContent?.includes("实验室"));
  if (!btn) throw new Error("lab nav item not found");
  act(() => { btn.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true, cancelable: true })); });
};
const inViewport = (el: Element | null): boolean => {
  if (!el) return false;
  const r = el.getBoundingClientRect();
  return r.top >= 0 && r.bottom <= VIEW_H && r.height > 0;
};

// ── ②a 事故主路径：搜索「级联审批」→ 跳转 → 事故行滚入视口 ─────────────────
scrollCalls.length = 0;
fakeScrollTop = 0;
await mountPanel();
await settle(12);
typeQuery("级联审批");
clickLabNavItem();
const incidentRow = () => q('[data-testid="lab-row-settings.cascadeApproval"]');
await waitFor(() => incidentRow() !== null
  && scrollCalls.some((c) => c.el === incidentRow()),
  "incident jump fires scrollIntoView ON the lab-row-settings.cascadeApproval pane row (last hop wired)");
ok(scrollCalls.some((c) => c.el === incidentRow() && c.block === "center"),
  "pane-row hop requests block:center (row lands mid-viewport)");
ok(inViewport(incidentRow()),
  "incident row is inside the viewport after the jump (getBoundingClientRect visibility assert)");
ok(scrollCalls.some((c) => c.el === q('[data-testid="lab-entry-sessionCollab"]')),
  "764 rail-row scroll still rides the same jump (regression face)");

// ── ②b 破坏即红（模型内证明）：同查询但无最后一跳 → 行不可见 ───────────────
{
  // 反事实模拟：scrollTop 停 0（等价于去掉 scrollIntoView 调用——行从未被滚）
  // 时，同一可见性断言必红。此处直接对模型断言「未滚 → 视口外」，与实现面
  // 「去滚动调用即红」同构：无调用 → 无 scrollTop 推进 → inViewport=false。
  const before = fakeScrollTop;
  fakeScrollTop = 0;
  ok(!inViewport(incidentRow()),
    "counterfactual: without the scroll, the row stays below the fold (break-if-red by construction)");
  fakeScrollTop = before;
}

// ── ③ 成员命中面：搜索「回答风格」→ lab-toggle-outputStyle 行滚入视口 ──────
scrollCalls.length = 0;
fakeScrollTop = 0;
await mountPanel();
await settle(12);
typeQuery("回答风格");
clickLabNavItem();
const memberRow = () => q('[data-testid="lab-toggle-outputStyle"]');
await waitFor(() => memberRow() !== null && scrollCalls.some((c) => c.el === memberRow()),
  "member hit 回答风格 fires scrollIntoView ON the lab-toggle-outputStyle pane row (existing tl1791 anchor, zero new registration)");
ok(inViewport(memberRow()),
  "member row is inside the viewport after its jump (getBoundingClientRect visibility assert)");

// ── ④ 零行为锚：卡头命中（无 anchor）→ 只滚 rail 行，无 pane 滚动 ──────────
scrollCalls.length = 0;
fakeScrollTop = 0;
await mountPanel();
await settle(12);
typeQuery("跨会话协作");
clickLabNavItem();
await waitFor(() => q('[data-testid="lab-entry-sessionCollab"]') !== null
  && scrollCalls.some((c) => c.el === q('[data-testid="lab-entry-sessionCollab"]')),
  "card-head hit still scrolls the rail row (764 contract, no anchor)");
ok(!scrollCalls.some((c) => c.el?.getAttribute?.("data-testid")?.startsWith("lab-row-")),
  "card-head hit fires NO pane-row hop (anchor null → zero behavior)");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
