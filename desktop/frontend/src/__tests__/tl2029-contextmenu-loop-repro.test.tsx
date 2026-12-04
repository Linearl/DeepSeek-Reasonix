// Run: node scripts/tsx-test.mjs src/__tests__/tl2029-contextmenu-loop-repro.test.tsx
//
// tl2029 破坏即红：ContextMenu 定位 effect（useLayoutEffect [open,point,items]）
// 在依赖引用每次渲染重建时无条件 setState 全新 clamp 对象 → 每次宿主重渲必然
// +1 次嵌套更新。装机包 f698b3cb82 现场（tab 切换后开输入框右键菜单 + running
// tick/流式 delta 风暴）嵌套更新累积过 50 → React #185 全树熔断（堆栈
// dispatchSetState@commitHookEffectListMount@commitPassiveMountOnFiber@ContextMenu@Composer）。
//
// 本测用 Profiler onRender 计数 ContextMenu 子树 commit 数（Profiler 置于
// churn 状态之下：父层驱动 commit 计数，ContextMenu 自引发的嵌套 commit 也
// 计数——守卫修后自引发=0）：
//   - 首次打开 = 2 commit（父渲 1 + 初次 clamp 1）——语义钉，不判别；
//   - churn×10（每渲新 items+新 onClose）= 10（修后守卫零自引发）；
//     修前 20（每 churn 多 1 次 clamp commit）→ 红；
//   - point 移动 = 2（父渲 1 + 重定位 1）——重定位语义不受守卫影响；
//   - 关闭→同点重开 = 1（修后守卫：位置已对不重设）；修前 2 → 红。

import { JSDOM } from "jsdom";
import { Profiler, StrictMode, act, useState } from "react";
import { createRoot } from "react-dom/client";
import { ContextMenu, type ContextMenuItem, type ContextMenuPoint } from "../components/ContextMenu";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1; else failed += 1;
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label} (expected=${String(expected)} actual=${String(actual)})`);
}

function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
// 视口 1024×768：point(120,300) + 菜单 360×120 → clamp 前后值完全相同（稳定定位）。
Object.defineProperty(dom.window, "innerWidth", { configurable: true, value: 1024 });
Object.defineProperty(dom.window, "innerHeight", { configurable: true, value: 768 });
dom.window.HTMLElement.prototype.getBoundingClientRect = function () {
  const self = this as HTMLElement;
  if (self.classList.contains("context-menu")) {
    return { top: 300, left: 120, bottom: 420, right: 480, width: 360, height: 120, x: 120, y: 300, toJSON: () => {} };
  }
  return { top: 0, left: 0, bottom: 0, right: 0, width: 0, height: 0, x: 0, y: 0, toJSON: () => {} };
};

let renderCount = 0;
let onCloseCalls = 0;
const commitLog: string[] = [];
const baseItems: ContextMenuItem[] = [
  { key: "undo", label: "Undo", onSelect: () => {} },
  { key: "copy", label: "Copy", onSelect: () => {} },
];

// ChurnParent：每次重渲都给 ContextMenu 全新 items 数组 + 全新 onClose——
// 复刻 Composer 调用点（5813 行内联数组 + 6631 行内联闭包）的引用形态。
// Profiler 只包 ContextMenu（churn 状态在其上）：父层驱动与自引发 commit 都入计数。
function ChurnParent({ point }: { point: ContextMenuPoint | null }) {
  const [tick, setTick] = useState(0);
  (ChurnParent as unknown as { churn: () => void }).churn = () => setTick((v) => v + 1);
  void tick;
  // 每次渲染新建 items 数组（元素也是新对象）与 onClose 闭包——与 Composer 相同。
  const perRenderItems: ContextMenuItem[] = baseItems.map((item) => ({ ...item }));
  return (
    <Profiler id="tl2029" onRender={(_id, phase, _duration, _baseDuration, _startTime, commitTime) => {
      renderCount += 1;
      commitLog.push(`commit#${renderCount} phase=${phase} t=${commitTime.toFixed(1)}`);
    }}>
      <ContextMenu
        open={point !== null}
        point={point}
        items={perRenderItems}
        minWidth={180}
        ariaLabel="input menu"
        onClose={() => { onCloseCalls += 1; }}
      />
    </Profiler>
  );
}

async function main() {
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const basePoint: ContextMenuPoint = { left: 120, top: 300 };

  const paint = async (point: ContextMenuPoint | null) => {
    await act(async () => {
      root.render(
        <StrictMode>
          <ChurnParent point={point} />
        </StrictMode>,
      );
      await flushTimers();
    });
  };
  const churn = async (times: number) => {
    for (let i = 0; i < times; i++) {
      await act(async () => {
        (ChurnParent as unknown as { churn: () => void }).churn();
        await flushTimers();
      });
    }
  };

  process.stdout.write("\ntl2029 破坏即红：ContextMenu 嵌套更新守卫\n");

  // 1) 菜单关闭态挂载。
  renderCount = 0;
  await paint(null);
  ok(renderCount >= 1, "closed mount renders the tree");

  // 2) 首次打开：父渲 1 + 初次 clamp 1（position 初值 null 必须落位）。
  renderCount = 0;
  await paint(basePoint);
  eq(renderCount, 2, "first open = parent render + one initial clamp commit");

  // 3) churn 风暴：10 次宿主重渲（新 items + 新 onClose）→ 守卫零自引发。
  //    修前此处=20（每 churn +1 次 clamp commit）——核心判别点。
  renderCount = 0;
  commitLog.length = 0;
  await churn(10);
  for (const line of commitLog) process.stdout.write(`    [probe] ${line}\n`);
  eq(renderCount, 10, "10-churn storm adds zero self-induced commits (guarded)");

  // 4) point 移动：父渲 1 + 重定位 1——重定位语义保持。
  renderCount = 0;
  await paint({ left: 200, top: 400 });
  eq(renderCount, 2, "moved point repositions with exactly one extra commit");

  // 5) 关闭 → 同点重开（断言 4 已把 position 落在 200,400，重开须同点才判守卫）：
  // 位置已对不重设（修后=1；修前=2 判别）。
  await paint(null);
  renderCount = 0;
  await paint({ left: 200, top: 400 });
  eq(renderCount, 1, "reopen at the last point skips redundant clamp commit");

  eq(onCloseCalls, 0, "no spurious onClose during churn (open flips only via point=null)");

  // 菜单内容仍在（churn 后功能面不受伤）。
  const rowCount = document.body.querySelectorAll(".context-menu button[role='menuitem']").length;
  eq(rowCount, 2, "menu rows render intact after churn");

  process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
  if (failed > 0) process.exit(1);
}

await main().catch((err) => {
  process.stdout.write(`FATAL ${err?.stack ?? err}\n`);
  process.exit(1);
});
