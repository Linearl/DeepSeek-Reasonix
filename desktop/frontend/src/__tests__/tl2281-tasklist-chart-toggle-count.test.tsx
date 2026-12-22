// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2281-tasklist-chart-toggle-count.test.tsx
// tl2281 验收 harness —— 任务面板可视化改进：统计子卡片条形↔饼图切换 +
// 任务列表 tab 命中计数。
//
// 验收矩阵（任务书逐条）：
//   R1-a  3 个统计子卡片右上角切换钮存在；点击条形↔饼图互切（该卡 bars 消失/
//         tl-pie 出现，他卡不受牵连）；头行结构断言（标题+钮 flex 两端）。
//   R1-a2 饼图分片比例与条形数值一致：纯函数停靠序列精确断言 + DOM disc
//         style 与 fixture counts 推导一致（状态 8 桶含 1 个零计数桶）。
//   R1-b  切换跨会话持久：localStorage 键写入 → 卸载重挂直接渲染饼图；
//         切回全默认时键清除。
//   R2-a  任务列表 tab 命中计数 `命中/全库`：真总数口径（fixture rows=3 但
//         total=7——rows.length 基实现即红）；筛选变化实时更新；全库=
//         overview.total；样式对齐 tl2231 双数字（CSS 静态断言）。
//   破坏即红对偶：
//   ① 均分实现即红——gradient 精确停靠断言（[3,1]≠50/50）；
//   ② rows.length 基计数实现即红——3/20≠7/20 断言；
//   ③ overview 缺席不渲染计数——杜绝 total/total 误导（tl2231 同约定）。
// tl2281 R1（20261217 返修四点）追加面：
//   R1① 盘面 150px 放大（CSS 静态）；
//   R1② 饼居中 + 图例两列均分（左 ceil 半右余，grid 三列 CSS 静态）；
//   R1③ 图例名称+数值齐全、色槽一一对应；
//   R1④ hover 双向联动：图例行 hover ↔ 扇区高亮（dim 盘面 + data-hot-index
//        单片高亮层，DOM 级可断言=破坏即红）；扇区 hover（角度命中纯函数 +
//        注入矩形 mousemove）↔ 图例行高亮 + tooltip（名称+数值）。
//   R1 恒等：图例行数 = gradient 停靠数（status 8=8、domain 3=3）。
//
// harness 约束同 tl2160/tl1907：jsdom 先于 react-dom 安装；react/react-dom/
// 组件一律动态 import。
/* eslint-disable */
import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { join } from "node:path";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

// ── ① 纯函数面：buildTasklistPieSlices（无需 DOM）────────────────────
{
  const {
    buildTasklistPieSlices,
    buildTasklistPieHotGradient,
    tasklistPieAngleFromPoint,
    tasklistPieIndexAtAngle,
    TASKLIST_PIE_PALETTE_SIZE,
  } = await import("../lib/tasklistPieChart");

  // R1-a2 + 破坏即红①：[3,1] → 75/25，非均分。色槽必须包 var()——裸
  // `--tl-pie-1` 为无效 CSS 值会被整体丢弃（首跑 DOM 面实锤的缺陷形态）。
  const two = buildTasklistPieSlices([{ key: "a", count: 3 }, { key: "b", count: 1 }]);
  ok(two.slices[0]?.percent === 75 && two.slices[1]?.percent === 25, "pie: [3,1] percents 75/25");
  ok(two.gradient.includes("var(--tl-pie-1) 0% 75%") && two.gradient.includes("var(--tl-pie-2) 75% 100%)"), "pie: gradient stops 0-75 / 75-100 with var() slots");
  const equalSplit = "conic-gradient(from 0deg, var(--tl-pie-1) 0% 50%, var(--tl-pie-2) 50% 100%)";
  ok(two.gradient !== equalSplit, "pie red-dual: equal-split implementation would fail (75/25 ≠ 50/50)");

  // 零计数桶保留零宽停靠段（色槽下标与图例一一对应）。
  const zero = buildTasklistPieSlices([{ key: "a", count: 3 }, { key: "b", count: 0 }, { key: "c", count: 1 }]);
  ok(zero.gradient.includes("var(--tl-pie-2) 75% 75%"), "pie: zero-count slice keeps zero-width stop");
  ok(zero.gradient.includes("var(--tl-pie-3) 75% 100%)"), "pie: last non-zero slice closes at 100%");

  // 全零数据集 → gradient 空串（调用方渲染空态盘面）。
  const empty = buildTasklistPieSlices([{ key: "a", count: 0 }, { key: "b", count: 0 }]);
  ok(empty.gradient === "" && empty.slices.length === 2 && empty.slices.every((s) => s.percent === 0), "pie: all-zero dataset → empty gradient");

  // 末片收口 100%（浮点累计兜底）：[1,1,1] → 33.33/66.67/100。
  const thirds = buildTasklistPieSlices([{ key: "a", count: 1 }, { key: "b", count: 1 }, { key: "c", count: 1 }]);
  ok(thirds.gradient.includes("var(--tl-pie-1) 0% 33.33%") && thirds.gradient.includes("var(--tl-pie-2) 33.33% 66.67%") && thirds.gradient.includes("var(--tl-pie-3) 66.67% 100%)"), "pie: thirds rounding chains without gaps, last closes 100%");

  // 色槽循环：>8 项回到 --tl-pie-1。
  const nine = buildTasklistPieSlices(Array.from({ length: 9 }, (_, i) => ({ key: `k${i}`, count: 1 })));
  ok(TASKLIST_PIE_PALETTE_SIZE === 8, "pie: palette size contract = 8 (styles.css --tl-pie-1..8)");
  ok(nine.slices[8]?.colorVar === "--tl-pie-1", "pie: 9th slice cycles back to slot 1");

  // tl2281 R1 — hover 命中纯函数面：角度（0°=12 点钟顺时针）与停靠口径。
  ok(tasklistPieAngleFromPoint(0, 0, 0, -1) === 0 && tasklistPieAngleFromPoint(0, 0, 1, 0) === 90, "pie r1: angle map top=0 right=90");
  ok(tasklistPieAngleFromPoint(0, 0, 0, 1) === 180 && tasklistPieAngleFromPoint(0, 0, -1, 0) === 270, "pie r1: angle map bottom=180 left=270");
  ok(tasklistPieIndexAtAngle(two.slices, 0) === 0 && tasklistPieIndexAtAngle(two.slices, 280) === 1, "pie r1: index at angle hits percent band (280°=77.8% → slice 1)");
  ok(tasklistPieIndexAtAngle(two.slices, 269.9) === 0 && tasklistPieIndexAtAngle(two.slices, 270.1) === 1, "pie r1: 75% boundary (270°) splits slices left-open/right-closed");
  ok(tasklistPieIndexAtAngle([], 90) === null && tasklistPieIndexAtAngle(empty.slices, 90) === null, "pie r1: empty/zero-total dataset → null hit");

  // tl2281 R1 — 单片高亮层 gradient：只涂 hot 片、两侧透明停靠与主盘同源。
  ok(buildTasklistPieHotGradient(two.slices, 0) === "conic-gradient(from 0deg, transparent 0% 0%, var(--tl-pie-1) 0% 75%, transparent 75% 75%)", "pie r1: hot gradient paints only slice 0");
  ok(buildTasklistPieHotGradient(two.slices, 1) === "conic-gradient(from 0deg, transparent 75% 75%, var(--tl-pie-2) 75% 100%, transparent 100% 100%)", "pie r1: hot gradient slice 1 closes at 100%");
  ok(buildTasklistPieHotGradient(two.slices, 2) === "" && buildTasklistPieHotGradient(empty.slices, 0) === "", "pie r1: hot gradient out-of-range/zero-total → empty");
}

// ── DOM 安装（tl2160 同款）──────────────────────────────────────────
function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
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
  globalThis.HTMLTextAreaElement = dom.window.HTMLTextAreaElement;
  globalThis.HTMLSelectElement = dom.window.HTMLSelectElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.HTMLAnchorElement = dom.window.HTMLAnchorElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.UIEvent = dom.window.UIEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: true,
      media: "(prefers-reduced-motion: reduce)",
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

const dom = installDom();
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { TasklistPanel } = await import("../components/TasklistPanel");
type TasklistPanelBindings = import("../components/TasklistPanel").TasklistPanelBindings;
type TasklistQueryResult = import("../lib/bridge").TasklistQueryResult;
type TasklistOverview = import("../lib/bridge").TasklistOverview;

// ── fixture：总览 8 态（含 1 个零计数桶）+ 领域/优先级各 3 桶 ────────
const STATUS_COUNTS: Record<string, number> = {
  pending: 9, in_progress: 3, partial: 1, watching: 1, blocked: 1, done: 3, verified: 2, cancelled: 0,
};
const FIX_OVERVIEW: TasklistOverview = {
  path: "D:/fixture/tasklist.db",
  total: 20, pending: 15, done: 5, cancelled: 0,
  byStatus: Object.entries(STATUS_COUNTS).map(([key, count]) => ({ key, count })),
  byDomain: [], byPriority: [],
  openByDomain: [
    { key: "UI与交互", count: 7 }, { key: "Go后端", count: 5 }, { key: "", count: 3 },
  ],
  openByPriority: [
    { key: "P0", count: 2 }, { key: "P2", count: 8 }, { key: "", count: 5 },
  ],
  generatedAt: "2026-12-16T18:00:00+08:00", cached: false,
};

// 列表 fixture：真总数口径钉面——概念命中 7 条（搜索「观察」命中 2），
// 首页只回 3 行（limited=true 模拟懒加载截断）。rows.length 基计数实现
// 会显示 3/20（红）；查询 total 基实现显示 7/20（绿）。
const LIST_ROWS: TasklistQueryResult["rows"] = [
  { num: 11, title: "观察任务甲", status: "watching", priority: "P1", domain: "UI与交互", createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
  { num: 12, title: "普通任务乙", status: "pending", priority: "P2", domain: "Go后端", createdAt: "2026-12-11", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
  { num: 13, title: "观察任务丙", status: "pending", priority: "", domain: "", createdAt: "2026-12-12", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "" },
];
function fixtureQuery(filters: { search?: string; status?: string }): TasklistQueryResult {
  const matched = LIST_ROWS.filter((r) => {
    if (filters.search && !r.title.includes(filters.search)) return false;
    if (filters.status && r.status !== filters.status) return false;
    return true;
  });
  // 概念总命中：首页 3 行之外还有 4 条在库（搜索「观察」场景 2 条全命中）。
  const conceptTotal = filters.search || filters.status
    ? matched.length + (matched.length > 0 ? 0 : 0) + (matched.length === LIST_ROWS.length ? 4 : 0)
    : matched.length + 4;
  return {
    path: "D:/fixture/tasklist.db",
    rows: matched.map((r) => ({ ...r })),
    total: Math.max(matched.length, conceptTotal),
    limited: matched.length < Math.max(matched.length, conceptTotal),
    elapsedMs: 1,
  };
}

function fixtureBindings(overview: TasklistOverview = FIX_OVERVIEW): TasklistPanelBindings {
  return {
    getOverview: () => Promise.resolve({ ...overview, byStatus: overview.byStatus.map((c) => ({ ...c })), openByDomain: overview.openByDomain.map((c) => ({ ...c })), openByPriority: overview.openByPriority.map((c) => ({ ...c })) }),
    queryTasks: (_path, filters) => Promise.resolve(fixtureQuery(filters)),
    settings: (() => Promise.resolve({ tasklistDbPath: "" })) as unknown as TasklistPanelBindings["settings"],
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: () => Promise.reject(new Error("not used in tl2281")),
    saveTask: () => Promise.reject(new Error("not used in tl2281")),
    addTask: () => Promise.reject(new Error("not used in tl2281")),
    probeWrite: () => Promise.resolve({ available: true, reason: "", python: "python", scriptPath: "C:/tl.py" }),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }), // tl2420：旧库形态降级
  };
}

function setInput(testId: string, value: string) {
  const el = document.querySelector<HTMLInputElement>(`[data-testid='${testId}']`);
  if (!el) throw new Error(`missing input ${testId}`);
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  if (!setter) throw new Error("missing HTMLInputElement value setter");
  setter.call(el, value);
  el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
}

/** 每次挂载新建 root（React 19 禁止复用已 unmount 的 root 重渲染）。 */
async function renderPanel(bindings: TasklistPanelBindings): Promise<ReturnType<typeof createRoot>> {
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel open={true} onClose={() => {}} bindings={bindings} />
      </LocaleProvider>,
    );
    await flush();
    await flush();
    await flush();
  });
  return root;
}

// CSS 静态断言源（结构与 .tlpanel 系契约钉面；块提取式同 tl2160）。
const cssText = readFileSync(join(import.meta.dirname ?? ".", "..", "styles.css"), "utf8");
function cssBlock(selector: string): string {
  return cssText.match(new RegExp(`${selector}\\s*\\{[^}]*\\}`))?.[0] ?? "";
}

// ── ② 面板面：R1-a/R1-a2/R1-b（总览饼图切换 + 持久化）────────────────
{
  window.localStorage.clear();
  let root = await renderPanel(fixtureBindings());

  // R1-a：3 个切换钮存在；默认 bar 态（无 tl-pie）。
  for (const card of ["status", "domain", "prio"]) {
    const btn = document.querySelector(`[data-testid='tl-chart-toggle-${card}']`);
    ok(Boolean(btn), `R1-a: toggle button exists for ${card}`);
    ok(Boolean(btn?.getAttribute("aria-label")), `R1-a: toggle aria-label present for ${card}`);
    ok(!document.querySelector(`[data-testid='tl-pie-${card}']`), `R1-a: default bar mode (no tl-pie-${card})`);
  }
  // 右上角位结构断言：头行容器含标题+钮，flex 两端对齐（CSS 静态）。
  const head = document.querySelector(".tlpanel__dist-head");
  ok(Boolean(head?.querySelector(".res-panel__section-title") && head?.querySelector("button")), "R1-a: dist-head holds title + toggle (top-right slot)");
  const distHeadBlock = cssBlock("\\.tlpanel__dist-head");
  ok(distHeadBlock.includes("display: flex") && distHeadBlock.includes("justify-content: space-between"), "R1-a: dist-head flex space-between (top-right placement, CSS static)");
  ok(cssBlock("\\.tlpanel__pie-disc").includes("border-radius: 50%"), "R1-a: pie disc circular (border-radius 50%, CSS static)");

  // R1-a2：点击 status 切饼图——disc gradient 与 fixture counts 推导一致。
  await act(async () => {
    (document.querySelector("[data-testid='tl-chart-toggle-status']") as HTMLButtonElement).click();
    await flush();
  });
  const pie = document.querySelector("[data-testid='tl-pie-status']");
  ok(Boolean(pie), "R1-a: status card switches to pie");
  const disc = document.querySelector(".tlpanel__pie-disc") as HTMLElement | null;
  // jsdom cssstyle 对 conic-gradient 可能拒绝解析——getAttribute(style) 直读
  // 序列化串兜底（React 写入通道任一成功即可断言）。
  const bg = `${disc?.getAttribute("style") ?? ""} ${disc?.style.background ?? ""}`;
  // 状态 8 桶（9/3/1/1/1/3/2/0，总 20）→ 停靠 0-45/45-60/60-65/65-70/70-75/75-90/90-100/100-100。
  ok(bg.includes("conic-gradient"), "R1-a2: disc uses conic-gradient background");
  ok(bg.includes("var(--tl-pie-1) 0% 45%"), "R1-a2: first stop 0-45% (pending 9/20)");
  ok(bg.includes("var(--tl-pie-2) 45% 60%"), "R1-a2: second stop 45-60% (in_progress 3/20)");
  ok(bg.includes("var(--tl-pie-8) 100% 100%)"), "R1-a2: zero-count cancelled keeps zero-width closing stop");
  // 该卡条形消失、他卡不受牵连。
  ok(!document.querySelector("[data-testid='tl-status-pending']"), "R1-a: status bars gone in pie mode");
  ok(!document.querySelector("[data-testid='tl-pie-domain']") && Boolean(document.querySelector("[data-testid='tl-chart-toggle-domain']")), "R1-a: domain card untouched (still bar)");
  // 图例：8 项；零计数桶计数 0；色槽与分片同槽。
  const legendItems = document.querySelectorAll("[data-testid='tl-pie-status'] .tlpanel__pie-legend-item");
  ok(legendItems.length === 8, "R1-a2: legend has all 8 status buckets");
  const lastCount = legendItems[7]?.querySelector(".tlpanel__pie-legend-count")?.textContent;
  ok(lastCount === "0", "R1-a2: zero-count bucket shows 0 in legend");
  const lastSwatch = legendItems[7]?.querySelector(".tlpanel__pie-swatch") as HTMLElement | null;
  ok((lastSwatch?.style.background ?? "").includes("var(--tl-pie-8)"), "R1-a2: legend swatch slot matches slice slot");

  // tl2281 R1①③：盘面 150px 放大 + 饼居中三列 grid（CSS 静态）；图例名称+数值齐全。
  const discBlock = cssBlock("\\.tlpanel__pie-disc");
  ok(discBlock.includes("width: 150px") && discBlock.includes("height: 150px"), "R1: disc enlarged 108→150px (CSS static)");
  const pieBlock = cssBlock("\\.tlpanel__pie ");
  ok(pieBlock.includes("grid-template-columns") && pieBlock.includes("minmax(0, 1fr)"), "R1: pie centered 3-track grid (CSS static)");
  let legendComplete = true;
  for (const row of legendItems) {
    const label = row.querySelector(".tlpanel__pie-legend-label")?.textContent ?? "";
    const count = row.querySelector(".tlpanel__pie-legend-count")?.textContent ?? "";
    if (!label || count === "" || Number.isNaN(Number(count))) legendComplete = false;
  }
  ok(legendComplete, "R1: every legend row carries name + numeric value");

  // tl2281 R1② 破坏即红：图例两列均分（8 扇区 4/4）+ 行数=停靠数恒等。
  const leftRows = document.querySelectorAll("[data-testid='tl-pie-status'] .tlpanel__pie-legend--left .tlpanel__pie-legend-item");
  const rightRows = document.querySelectorAll("[data-testid='tl-pie-status'] .tlpanel__pie-legend--right .tlpanel__pie-legend-item");
  ok(leftRows.length === 4 && rightRows.length === 4, "R1: legend split two flanking columns 4/4 for 8 slices");
  const stopCount = (disc?.getAttribute("style") ?? "").split("var(--tl-pie-").length - 1;
  ok(stopCount === legendItems.length && stopCount === 8, "R1 red-dual: gradient stops === legend rows identity (8=8)");

  // tl2281 R1④ 破坏即红：hover 图例行 ↔ 对应扇区 DOM 级高亮（dim + 单片高亮层）。
  const fire = (el: Element | null, type: string, x = 0, y = 0) => {
    if (!el) throw new Error(`missing element for ${type}`);
    el.dispatchEvent(new dom.window.MouseEvent(type, { bubbles: true, clientX: x, clientY: y }));
  };
  const row0 = document.querySelector("[data-testid='tl-pie-status-legend-0']");
  const row1 = document.querySelector("[data-testid='tl-pie-status-legend-1']");
  await act(async () => { fire(row1, "mouseover"); await flush(); });
  const statusDisc = document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-disc");
  ok((statusDisc?.className ?? "").includes("tlpanel__pie-disc--dim"), "R1 red-dual: legend hover dims disc (DOM class asserted)");
  const hotLayer = document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-hot") as HTMLElement | null;
  ok(hotLayer?.getAttribute("data-hot-index") === "1", "R1 red-dual: hot layer targets slice 1 (data-hot-index)");
  ok((hotLayer?.getAttribute("style") ?? "").includes("var(--tl-pie-2)"), "R1 red-dual: hot layer paints slice-1 slot var");
  ok((row1?.className ?? "").includes("tlpanel__pie-legend-item--hot"), "R1: hovered legend row highlighted");
  ok(!(row0?.className ?? "").includes("tlpanel__pie-legend-item--hot"), "R1: non-hovered legend row not highlighted");
  await act(async () => { fire(row1, "mouseout"); await flush(); });
  ok(!document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-hot"), "R1: legend mouseleave clears hot layer");
  ok(!((document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-disc")?.className ?? "").includes("tlpanel__pie-disc--dim")), "R1: legend mouseleave clears dim");

  // tl2281 R1④ hover 扇区 ↔ 图例行高亮 + tooltip（名称+数值）：注入矩形 + mousemove。
  const pieDisc = document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-disc") as HTMLElement | null;
  if (!pieDisc) throw new Error("missing pie disc for hover test");
  pieDisc.getBoundingClientRect = () => ({ left: 0, top: 0, right: 100, bottom: 100, width: 100, height: 100, x: 0, y: 0, toJSON: () => ({}) }) as DOMRect;
  await act(async () => { fire(pieDisc, "mousemove", 50, 0); await flush(); });
  ok(document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-hot")?.getAttribute("data-hot-index") === "0", "R1: disc hover top quadrant hits slice 0");
  ok((row0?.className ?? "").includes("tlpanel__pie-legend-item--hot"), "R1: disc hover highlights matching legend row (bidirectional)");
  const tip = document.querySelector("[data-testid='tl-pie-status-tip']");
  ok(Boolean(tip?.textContent?.includes("Pending") && tip?.textContent?.includes("9")), `R1: sector tooltip shows name + value (got ${tip?.textContent})`);
  await act(async () => { fire(pieDisc, "mousemove", 50, 100); await flush(); });
  ok(document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-hot")?.getAttribute("data-hot-index") === "1", "R1: disc hover bottom quadrant (50%) hits slice 1");
  await act(async () => { fire(pieDisc, "mouseout"); await flush(); });
  ok(!document.querySelector("[data-testid='tl-pie-status-tip']"), "R1: disc mouseleave clears tooltip");

  // R1-b：localStorage 写入。
  const stored = window.localStorage.getItem("reasonix.tasklist.chartmodes");
  ok(stored === '{"status":"pie","domain":"bar","prio":"bar"}', `R1-b: chartmodes persisted (got ${stored})`);

  // 跨会话模拟：卸载重挂 → status 直接饼图。
  await act(async () => { root.unmount(); });
  root = await renderPanel(fixtureBindings());
  ok(Boolean(document.querySelector("[data-testid='tl-pie-status']")), "R1-b: remount restores pie mode (cross-session)");
  ok(!document.querySelector("[data-testid='tl-status-pending']"), "R1-b: remount keeps bars absent for persisted pie card");

  // 切回 bar → 全默认 → 键清除。
  await act(async () => {
    (document.querySelector("[data-testid='tl-chart-toggle-status']") as HTMLButtonElement).click();
    await flush();
  });
  ok(Boolean(document.querySelector("[data-testid='tl-status-pending']")), "R1-b: toggling back restores bars");
  ok(window.localStorage.getItem("reasonix.tasklist.chartmodes") === null, "R1-b: all-default → storage key cleared");

  // 空库 fixture（byStatus 空数组）+ 持久 pie：空态素盘（--empty）。
  window.localStorage.setItem("reasonix.tasklist.chartmodes", '{"status":"pie","domain":"bar","prio":"bar"}');
  const EMPTY_OVERVIEW: TasklistOverview = { ...FIX_OVERVIEW, total: 0, pending: 0, done: 0, cancelled: 0, byStatus: [], openByDomain: [], openByPriority: [] };
  await act(async () => { root.unmount(); });
  root = await renderPanel(fixtureBindings(EMPTY_OVERVIEW));
  const emptyDisc = document.querySelector("[data-testid='tl-pie-status'] .tlpanel__pie-disc");
  ok(Boolean(emptyDisc?.className.includes("tlpanel__pie-disc--empty")), "R1-b: empty db + persisted pie → empty disc (no fake gradient)");
  ok((emptyDisc as HTMLElement | null)?.style.background === "", "R1-b: empty disc carries no background");
  await act(async () => { root.unmount(); });
  window.localStorage.clear();

  // tl2281 R1 恒等跨卡：领域卡 3 扇区 → 3 图例行（行数=停靠数）、奇数片左列 ceil 均分 2/1。
  root = await renderPanel(fixtureBindings());
  await act(async () => {
    (document.querySelector("[data-testid='tl-chart-toggle-domain']") as HTMLButtonElement).click();
    await flush();
  });
  const domainRows = document.querySelectorAll("[data-testid='tl-pie-domain'] .tlpanel__pie-legend-item");
  const domainStops = (document.querySelector("[data-testid='tl-pie-domain'] .tlpanel__pie-disc")?.getAttribute("style") ?? "").split("var(--tl-pie-").length - 1;
  ok(domainRows.length === 3 && domainStops === 3, "R1 red-dual: domain pie rows=stops identity (3=3)");
  ok(document.querySelectorAll("[data-testid='tl-pie-domain'] .tlpanel__pie-legend--left .tlpanel__pie-legend-item").length === 2, "R1: odd slices split ceil-left (2/1)");
  await act(async () => { root.unmount(); });
  window.localStorage.clear();
}

// ── ③ 列表计数面：R2-a + 破坏即红②③ ────────────────────────────────
{
  let root = await renderPanel(fixtureBindings());
  await act(async () => {
    (document.querySelector("[data-testid='tl-tab-list']") as HTMLButtonElement).click();
    await flush();
    await flush();
  });

  // R2-a：计数出现 = 7/20（fixture：首页 3 行、查询 total 7、全库 20）。
  const count = document.querySelector("[data-testid='tl-list-count']");
  ok(Boolean(count), "R2-a: list count element renders on list tab");
  ok(count?.textContent === "7/20", `R2-a red-dual: true-total 7/20 (rows.length-based impl shows 3/20, got ${count?.textContent})`);
  // 对齐 tl2231 双数字样式（弱色小字 + tabular-nums，CSS 静态）。
  const tabCountBlock = cssBlock("\\.tlpanel__tab-count");
  ok(tabCountBlock.includes("var(--fg-faint)") && tabCountBlock.includes("font-variant-numeric: tabular-nums"), "R2-a: count style aligns tl2231 (faint + tabular-nums, CSS static)");

  // 筛选变化实时更新：搜索「观察」→ 命中 2。
  await act(async () => {
    setInput("tl-search", "观察");
    await flush();
    await flush();
  });
  const count2 = document.querySelector("[data-testid='tl-list-count']");
  ok(count2?.textContent === "2/20", `R2-a: count updates on filter change (got ${count2?.textContent})`);
  ok(count2?.getAttribute("title") !== "" && Boolean(count2?.getAttribute("title")), "R2-a: count has hint title");

  // overview 缺席不渲染（破坏即红③：杜绝 total/total 误导）——错误态面板
  // list tab 不渲染内容（overview && 门），计数随之门禁。
  await act(async () => { root.unmount(); });
  const errBindings = fixtureBindings();
  errBindings.getOverview = () => Promise.reject(new Error("数据库不存在"));
  root = await renderPanel(errBindings);
  await act(async () => {
    (document.querySelector("[data-testid='tl-tab-list']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  ok(!document.querySelector("[data-testid='tl-list-count']"), "red-dual: count absent when overview missing (no misleading x/x)");
  ok(Boolean(document.querySelector("[data-testid='tl-error']")), "red-dual: overview error card still renders (existing behavior intact)");

  await act(async () => { root.unmount(); });
  window.localStorage.clear();
  dom.window.close();
}

process.stdout.write(`\ntl2281: ${passed} passed, ${failed} failed\n`);
process.exit(failed === 0 ? 0 : 1);
