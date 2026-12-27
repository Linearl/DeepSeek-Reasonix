// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2510-truncated-tree-label.test.tsx
//
// tl2510（tl2483 方案 A）：侧栏标题按需 tooltip——orca 同款 ResizeObserver 实测
// 截断判定。验收矩阵逐条钉：
//   ① 实测判定本体 isTreeLabelTruncated：溢出 true / 恰好放下 false（纯函数）。
//   ② RO 路径真截断→tooltip 出现：RO stub 观察 + 实测几何 stub（jsdom 无布局
//     引擎，scrollWidth/clientWidth 按实例 getter 注入）→ RO 回调投递后触发器
//     挂上 → hover 出 portal，内容=组装串全量（含换行逐字保留）。
//   ③ RO 翻转：几何改回未截断 → RO 再投递 → 触发器卸下（bare span 复位）。
//   ④ 噪音消除钉（未截断不出现）：未截断几何 + window resize 重测后仍无触发
//     器；hover 300ms 无 portal；bare span 与触发器形态都无原生 title 属性。
//   ⑤ 文本变化重测坑位钉（orca 同款坑位注释的实现脸）：文本变化不触发 RO——
//     不派发任何 resize/RO 事件、仅改 text 重挂渲染，截断态必须翻转（证明
//     useLayoutEffect([text]) 就地重测在岗）。
//   ⑥ 卸载清场：最后一观察者退订后共享 observer 整体 disconnect（空闲零驻留）。
//   ⑦ 渲染层 classic 模式钉（真实 mount ProjectTree + bridge demo mock，
//     tl1769r2 骨架）：行 label 实测截断后 hover——轻量 tooltip portal 与
//     classic hover 卡同屏共存（行本体重获轻量 tooltip、hover card 通道零回归
//     的双通道同屏证据）。

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/", pretendToBeVisual: true });
(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
(globalThis as unknown as { Node: unknown }).Node = dom.window.Node;
(globalThis as unknown as { Element: unknown }).Element = dom.window.Element;
(globalThis as unknown as { HTMLElement: unknown }).HTMLElement = dom.window.HTMLElement;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1; else { failed += 1; process.exitCode = 1; }
}

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

// jsdom 无布局引擎：按实例 getter 注入几何（shadow 原型 getter，可配置可复原）。
function stubGeo(el: Element, scrollWidth: number | (() => number), clientWidth: number): void {
  Object.defineProperty(el, "scrollWidth", { configurable: true, get: () => (typeof scrollWidth === "function" ? scrollWidth() : scrollWidth) });
  Object.defineProperty(el, "clientWidth", { configurable: true, get: () => clientWidth });
}

// ── ① 实测判定本体 ───────────────────────────────────────────────────────────
console.log("\ntl2510 isTreeLabelTruncated（实测判定本体）");
{
  const { isTreeLabelTruncated } = await import("../components/TruncatedTreeLabel");
  const fake = { scrollWidth: 500, clientWidth: 100 };
  ok(isTreeLabelTruncated(fake) === true, "溢出（500>100）= 真截断");
  ok(isTreeLabelTruncated({ scrollWidth: 80, clientWidth: 100 }) === false, "放下（80≤100）= 未截断");
  ok(isTreeLabelTruncated({ scrollWidth: 100, clientWidth: 100 }) === false, "恰好放下（100=100）= 未截断（噪音钉的判定脸）");
}

const { createRoot } = await import("react-dom/client");
const { act } = await import("react");
const { createElement } = await import("react");
const { LocaleProvider } = await import("../lib/i18n");
const { TruncatedTreeLabel } = await import("../components/TruncatedTreeLabel");

type Mounted = {
  container: HTMLElement;
  labelSpan: () => HTMLElement | null;
  trigger: () => HTMLElement | null;
  hover: (el: HTMLElement) => void;
  windowResize: () => void;
  rerender: (text: string) => Promise<void>;
  unmount: () => Promise<void>;
};

// 直接挂组件（LocaleProvider 包裹，Tooltip 走 i18n/portal 同生产路径）。
function mountLabel(props: { text: string; tooltipLabel: string; labelClassName?: string }): Mounted {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  const render = (text: string) => {
    act(() => {
      root.render(
        createElement(
          LocaleProvider,
          null,
          createElement(TruncatedTreeLabel as never, {
            text,
            tooltipLabel: props.tooltipLabel,
            labelClassName: props.labelClassName ?? "project-tree__topic-label",
            children: text,
          } as never),
        ),
      );
    });
  };
  render(props.text);
  return {
    container,
    labelSpan: () => container.querySelector<HTMLElement>(".project-tree__topic-label"),
    trigger: () => container.querySelector<HTMLElement>(".tooltip-trigger"),
    hover: (el) => el.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true })),
    windowResize: () => dom.window.dispatchEvent(new dom.window.Event("resize")),
    rerender: async (text) => { render(text); },
    unmount: async () => { await act(async () => { root.unmount(); }); container.remove(); },
  };
}

// ── ④+⑤ fallback 路径（无 RO 环境=jsdom 原生）：噪音钉 + 文本重测坑位钉 ──────
console.log("\ntl2510 未截断零输出（噪音钉）+ 文本变化重测（坑位钉）");
{
  const ui = mountLabel({ text: "短名", tooltipLabel: "全名\n预览行" });
  const span = ui.labelSpan();
  ok(span !== null, "setup: bare label span 渲染");
  // 未截断几何注入后经 window resize 重测：仍零触发器、hover 零 portal。
  stubGeo(span!, 80, 100);
  await act(async () => {
    ui.windowResize();
    await sleep(30);
  });
  ok(ui.trigger() === null, "噪音钉：未截断几何经 resize 重测后仍无 tooltip 触发器");
  await act(async () => {
    ui.hover(span!);
    await sleep(300); // Tooltip delay 180ms 余量
  });
  ok(document.body.querySelector(".tooltip") === null, "噪音钉：hover 未截断 label 无任何 tooltip portal");
  ok(span!.hasAttribute("title") === false && ui.trigger() === null, "噪音钉：bare span 无原生 title、无触发器包裹");

  // 坑位钉：文本变化不触发 RO——不派发任何 resize/RO 事件，仅改 text 重挂，
  // 截断态必须翻转（useLayoutEffect([text]) 就地重测在岗的证据）。
  stubGeo(span!, () => (span!.textContent?.length ?? 0) * 10, 100);
  await ui.rerender("这是一个远超容器宽度的超长会话标题名称");
  ok(ui.trigger() !== null, "坑位钉：仅文本变长（无 resize/RO 事件）即翻出触发器（重测在岗）");
  await act(async () => {
    ui.hover(ui.trigger()!);
    await sleep(300);
  });
  const tip = document.body.querySelector<HTMLElement>(".tooltip");
  ok(tip?.textContent === "全名\n预览行", `tooltip 内容=组装串逐字保留（got ${JSON.stringify(tip?.textContent)}）`);
  await ui.unmount();
}

// ── ②+③+⑥ RO 路径：真截断出 / 翻转收 / 卸载清场 ─────────────────────────────
console.log("\ntl2510 RO 路径：真截断→tooltip 出现、翻转收起、卸载 disconnect");
{
  // RO stub：捕获 observe/回调，手动投递 entries（模拟浏览器首报+尺寸变化）。
  class ROStub implements ResizeObserver {
    static instances: ROStub[] = [];
    observed: Element[] = [];
    disconnected = false;
    callback: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.callback = cb;
      ROStub.instances.push(this);
    }
    observe(el: Element) { this.observed.push(el); }
    unobserve(el: Element) { this.observed = this.observed.filter((x) => x !== el); }
    disconnect() { this.disconnected = true; this.observed = []; }
    fire() {
      const entries: ResizeObserverEntry[] = this.observed.map((target) => ({
        target,
        contentRect: target.getBoundingClientRect(),
        borderBoxSize: [],
        contentBoxSize: [],
        devicePixelContentBoxSize: [],
      }));
      this.callback(entries, this);
    }
  }
  Object.assign(globalThis, { ResizeObserver: ROStub });

  const ui = mountLabel({ text: "超长标题", tooltipLabel: "完整名" });
  // 翻转/remount 会引发共享观察器「空表 disconnect→重建」——任何时点都用
  // 最新实例投递（见 ⑥ 卸载清场断言）。
  const liveStub = () => ROStub.instances[ROStub.instances.length - 1]!;
  ok(liveStub().observed.length === 1, "setup: 共享 RO stub 已观察 label 元素（单例接观察）");
  const span = ui.labelSpan();

  stubGeo(span!, 500, 100);
  await act(async () => { liveStub().fire(); await sleep(10); });
  ok(ui.trigger() !== null, "RO 实测：真截断（500>100）经 RO 投递后触发器挂上");
  ok(span!.hasAttribute("title") === false, "触发器形态零原生 title（噪音通道不留残迹）");
  await act(async () => {
    ui.hover(ui.trigger()!);
    await sleep(300);
  });
  const tip = document.body.querySelector<HTMLElement>(".tooltip");
  ok(tip?.textContent === "完整名", `RO 截断态 hover 出 portal 且内容逐字（got ${JSON.stringify(tip?.textContent)}）`);

  // 翻转：几何改回未截断 → RO 再投递 → 触发器卸下（portal 同步收）。截断翻转
  // 已引发 label remount，几何 stub 必须落在重挂后的活元素上。
  stubGeo(ui.labelSpan()!, 80, 100);
  await act(async () => { liveStub().fire(); await sleep(10); });
  ok(ui.trigger() === null, "RO 实测：几何改回未截断经 RO 投递后触发器卸下");
  ok(document.body.querySelector(".tooltip") === null, "翻转后 portal 同步消失");

  await ui.unmount();
  ok(ROStub.instances.some((instance) => instance.disconnected), "卸载清场：最后一观察者退订后共享 RO 整体 disconnect（空闲零驻留）");
  delete (globalThis as unknown as { ResizeObserver?: unknown }).ResizeObserver;
}

// ── ⑦ 渲染层 classic 模式钉：轻量 tooltip 与 hover 卡同屏共存 ─────────────────
console.log("\ntl2510 渲染层 classic：行本体重获轻量 tooltip、hover 卡零回归");
{
  const { LocaleProvider: LP } = { LocaleProvider };
  const projectTreeMod = await import("../components/ProjectTree");
  // tl2236: 浏览器 mock 懒加载 chunk 预触发（rot154 批3 同款）。
  await (await import("../lib/bridge")).app.GetProjectTreeSnapshot();

  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => {
    root.render(createElement(LP, null, createElement(projectTreeMod.ProjectTree as never, { variant: "classic", timeFilter: "all" } as never)));
  });
  const waitFor = async (cond: () => boolean, attempts = 100) => {
    for (let i = 0; i < attempts && !cond(); i += 1) {
      await act(async () => { await sleep(20); });
    }
  };
  await waitFor(() => container.querySelectorAll(".project-tree__folder-main").length > 0);
  // 展开首项目出会话行。
  const firstFolder = container.querySelector<HTMLElement>(".project-tree__folder-main");
  firstFolder?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
  await waitFor(() => container.querySelectorAll(".project-tree__topic").length >= 3);

  // 先钉 hover 卡通道零回归（未截断行 hover → 卡照常出）。
  const row = container.querySelectorAll<HTMLElement>(".project-tree__topic")[1]!;
  const rowLabel = row.querySelector<HTMLElement>(".project-tree__topic-label")!;
  const name = rowLabel.textContent ?? "";
  ok(name.length > 0, "setup: classic 会话行有名称");
  await act(async () => {
    row.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true }));
    await sleep(500); // 卡延迟 350ms + 余量
  });
  const card = document.body.querySelector(".project-tree__hover-card");
  ok(card !== null, "hover 卡零回归：未截断行 hover 出 classic 卡（通道原样）");
  ok(document.body.querySelector(".tooltip") === null, "hover 卡零回归：未截断行 hover 不附带 tooltip portal（噪音钉）");
  await act(async () => {
    row.dispatchEvent(new dom.window.MouseEvent("mouseout", { bubbles: true }));
    await sleep(30);
  });
  ok(document.body.querySelector(".project-tree__hover-card") === null, "hover 卡零回归：mouseout 即收");

  // classic 行本体重获轻量 tooltip：实测截断 stub → resize 重测 → 触发器挂上
  // → hover 出 tooltip portal；再 hover 行 → 卡照常出（双通道同屏共存证据）。
  stubGeo(rowLabel, 500, 100);
  await act(async () => {
    dom.window.dispatchEvent(new dom.window.Event("resize"));
    await sleep(30);
  });
  const trigger = row.querySelector<HTMLElement>(".project-tree__topic-main .tooltip-trigger");
  ok(trigger !== null, "classic 截断行本体挂上 tooltip 触发器（轻量通道在岗）");
  await act(async () => {
    trigger?.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true }));
    await sleep(300);
  });
  const tip = document.body.querySelector<HTMLElement>(".tooltip");
  ok(tip !== null && (tip.textContent ?? "").split("\n")[0] === name, `classic 轻量 tooltip 首行=完整对话名（got ${JSON.stringify((tip?.textContent ?? "").split("\n")[0])}）`);
  await act(async () => {
    row.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true }));
    await sleep(600); // 卡延迟 350ms + 拉取余量
  });
  ok(document.body.querySelector(".project-tree__hover-card") !== null && document.body.querySelector(".tooltip") !== null,
    "双通道同屏：截断行 hover 轻量 tooltip 与 classic 卡共存（卡零回归）");

  await act(async () => { root.unmount(); });
  container.remove();
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
