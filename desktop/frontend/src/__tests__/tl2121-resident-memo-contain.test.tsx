// Run: tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/svg-stub-register.mjs --import ./scripts/css-stub-register.mjs src/__tests__/tl2121-resident-memo-contain.test.tsx
//
// tl2121 验收④（破坏即红对偶）：
// 1. 五常驻区组件（AppChrome / TabBar / Transcript / ContextPanel / TodoPanel）
//    均被 React.memo 包裹，且在父组件无关状态变更时，稳定 props 跳过无效重渲染；
// 2. CSS contain: layout style 覆盖四大主容器（.sidebar / .chat-pane /
//    .workbench-dock / .statusbar），且严禁误加 paint/strict/content containment
//    导致阴影/溢出被裁切；
// 3. Windows 带背景图主题包下的 .chat-pane 显式回退 contain: style（保护全视口
//    position: fixed 背景伪元素）；
// 4. TodoPanel 悬停预览卡 .todobar__group-preview 通过 createPortal 挂至
//    document.body，避免被 .chat-pane 的 contain: layout 截断固定定位包含块。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  HTMLButtonElement: dom.window.HTMLButtonElement,
  Node: dom.window.Node,
  Event: dom.window.Event,
  MouseEvent: dom.window.MouseEvent,
  localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
  getComputedStyle: dom.window.getComputedStyle.bind(dom.window),
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const React = await import("react");
const { act, useState } = React;
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { AppChrome } = await import("../components/AppChrome");
const { TabBar } = await import("../components/TabBar");
const { Transcript } = await import("../components/Transcript");
const { ContextPanel } = await import("../components/ContextPanel");
const { TodoPanel } = await import("../components/TodoPanel");

const here = dirname(fileURLToPath(import.meta.url));
const stylesCss = readFileSync(resolve(here, "../styles.css"), "utf8");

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

// ── 1. 五常驻区 React.memo 契约（破坏即红：移除任一 memo 即红） ─────────────
const REACT_MEMO_TYPE = Symbol.for("react.memo");
const residentComponents: Array<[string, unknown]> = [
  ["AppChrome", AppChrome],
  ["TabBar", TabBar],
  ["Transcript", Transcript],
  ["ContextPanel", ContextPanel],
  ["TodoPanel", TodoPanel],
];
for (const [name, comp] of residentComponents) {
  const isMemo = Boolean(comp && typeof comp === "object" && (comp as { $$typeof?: symbol }).$$typeof === REACT_MEMO_TYPE);
  ok(isMemo, `resident memo contract: ${name} is wrapped in React.memo`);
}

// ── 2. 行为实证：父级无关状态刷新时，稳定 props 的 TodoPanel 不重渲染 ────────
// 通过 Proxy 观测 todos 引用在 TodoPanel 渲染期的读取次数：若未包 React.memo，
// 每次父级无关 state 更新都会重新执行 TodoPanel 函数体并再次读取 todos；
// 套 React.memo 后浅比较命中 bailout，读取次数增量严格为 0（破坏即红）。
{
  let todosPropReads = 0;
  const rawTodos = [
    { id: "1", content: "已完成步骤", status: "completed" as const },
    { id: "2", content: "进行中步骤", status: "in_progress" as const },
    { id: "3", content: "待做步骤", status: "pending" as const },
  ];
  const stableTodos = new Proxy(rawTodos, {
    get(target, prop, receiver) {
      if (prop === "length") todosPropReads += 1;
      return Reflect.get(target, prop, receiver);
    },
  });
  let bumpUnrelated: (() => void) | null = null;
  let hostRenderCount = 0;
  const stableDismiss = () => {};

  function HostHarness() {
    hostRenderCount += 1;
    const [unrelatedTick, setUnrelatedTick] = useState(0);
    bumpUnrelated = () => setUnrelatedTick((v) => v + 1);
    return (
      <div data-tick={unrelatedTick}>
          <TodoPanel
            stateKey="tl2121-memo-probe"
            todos={stableTodos}
            running={true}
            pendingPrompt={false}
            onDismiss={stableDismiss}
          />
      </div>
    );
  }

  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(<LocaleProvider><HostHarness /></LocaleProvider>);
  });
  const readsAfterMount = todosPropReads;
  const hostAfterMount = hostRenderCount;
  ok(readsAfterMount > 0, `memo runtime probe: TodoPanel mounted and read todos (${readsAfterMount} reads)`);

  await act(async () => { bumpUnrelated?.(); });
  await act(async () => { bumpUnrelated?.(); });
  await act(async () => { bumpUnrelated?.(); });
  ok(
    hostRenderCount === hostAfterMount + 3,
    `memo runtime probe: parent re-rendered 3 times (${hostAfterMount} -> ${hostRenderCount})`,
  );
  ok(
    todosPropReads === readsAfterMount,
    `memo runtime probe: 3 unrelated parent state updates trigger 0 TodoPanel re-renders (reads ${readsAfterMount} -> ${todosPropReads})`,
  );

  // ── 3. TodoPanel 悬停预览卡 portal 护栏（避免被 .chat-pane contain: layout 囚禁）
  const groupHead = host.querySelector<HTMLElement>(".todobar__group-head");
  if (groupHead) {
    await act(async () => {
      groupHead.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true }));
    });
    const previewInBody = document.body.querySelector<HTMLElement>(".todobar__group-preview");
    const previewInsideHost = host.querySelector<HTMLElement>(".todobar__group-preview");
    ok(Boolean(previewInBody), "contain guard: .todobar__group-preview mounts into document.body");
    ok(!previewInsideHost, "contain guard: .todobar__group-preview is portaled outside resident container");
  }

  await act(async () => { root.unmount(); });
  host.remove();
}

// ── 4. CSS contain: layout style 覆盖与非裁切（无 paint/strict）断言 ──────────
{
  const containBlockMatch = stylesCss.match(
    /\.sidebar,\s*\.chat-pane,\s*\.workbench-dock,\s*\.statusbar\s*\{([^}]*)\}/,
  );
  ok(Boolean(containBlockMatch), "css contain: all 4 resident containers share the contain block");
  const containBody = containBlockMatch?.[1] ?? "";
  ok(
    /\bcontain\s*:\s*layout\s+style\s*;/.test(containBody),
    "css contain: resident containers declare `contain: layout style;`",
  );
  // 破坏即红对偶：禁止 paint / strict / content containment（会裁切 box-shadow 与溢出层）。
  ok(
    !/\bcontain\s*:[^;]*\b(paint|strict|content)\b/.test(containBody),
    "css contain shadow/overflow guard: no paint/strict/content containment on resident containers",
  );
  // 破坏即红对偶：Windows 带背景图主题包下的 .chat-pane 必须回退 contain: style，
  // 避免 ::before/::after 的 position: fixed 被限制在 .chat-pane 内。
  const winBgFallback = /:root\[data-platform="windows"\]\[data-theme-pack\]\[data-theme-has-bg="true"\]\s+\.chat-pane\s*\{[^}]*contain\s*:\s*style\s*;/.test(stylesCss);
  ok(
    winBgFallback,
    "css contain fixed-bg guard: Windows background-image theme relaxes .chat-pane to `contain: style`",
  );
}

dom.window.close();
process.stdout.write(`\ntl2121 resident memo & contain assertions: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
