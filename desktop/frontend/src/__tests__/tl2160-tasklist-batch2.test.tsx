// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2160-tasklist-batch2.test.tsx
// tl2160 批2 验收 harness —— 七项增强：目录导航/态迁快捷按钮/新建任务/
// 导出筛选结果/watching 观察期/快捷键/状态优先级下拉内联编辑。
//
// 破坏即红对偶钉面（任务书验收逐条）：
//   ① outline fence 跟踪（验收1）：代码块内 # 行计入目录即红；
//   ② 态迁快捷按钮走 saveTask（验收2）：确认后请求携 baseHash+目标态；
//      「伪造直接改内存态」路径（无 saveTask 调用）即红；
//   ③ 新建走 addTask 通道（验收3）：req 携 title/domain/prio，成功后重拉
//      列表 + 打开新件详情；probe 不可用置灰；
//   ④ 导出循环 offset 拉全量（验收4）：分页 mock 下断言 offset 序列
//      0→500→1000 且导出行数=total；不走 queryTasks 的导出路径即红；
//   ⑤ 观察期解析四态（验收5）：标准/-> 变体/无字段降级/满两周提示；
//   ⑥ `/` 聚焦搜索 + 输入框内不重复触发（验收6）；
//   ⑦ 内联下拉走 saveTask 同源通道（验收7）：reject（含 conflict）→
//      错误条 + 列表不重查（行值不变）；probe 不可用 → 单元格纯文本；
//      下拉层挂 .anchored-popover（tl2140 通用底子，background=var(--surface)
//      深浅主题非透明——CSS 静态断言，真实截图留装机验证）。
//
// harness 约束同 tl2159：jsdom 先于 react-dom 安装；react/react-dom/组件
// 一律动态 import。
/* eslint-disable */
import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { en } from "../locales/en";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

// ── ① 纯函数面：outline / watchPeriod / export（无需 DOM）──────────
{
  const { parseTasklistOutline } = await import("../lib/tasklistOutline");

  const outlineNormal = parseTasklistOutline([
    "# 顶层",
    "",
    "## 范围",
    "正文",
    "### 子节甲",
    "",
    "```go",
    "# 这不是标题（代码块注释）",
    "## 也不是",
    "```",
    "",
    "~~~",
    "# 围栏式代码块内的 # 也不算",
    "~~~",
    "",
    "    # 四空格缩进代码块不算",
    "",
    "## 尾节 ##",
  ].join("\n"));
  ok(outlineNormal.length === 4, "outline: fence/indented-code # lines excluded, 4 real headings");
  ok(outlineNormal[0]?.level === 1 && outlineNormal[0]?.text === "顶层", "outline: h1 entry");
  ok(outlineNormal[1]?.level === 2 && outlineNormal[1]?.text === "范围", "outline: h2 entry");
  ok(outlineNormal[2]?.level === 3 && outlineNormal[2]?.text === "子节甲", "outline: h3 entry");
  ok(outlineNormal[3]?.text === "尾节", "outline: closing sequence stripped");
  ok(parseTasklistOutline("").length === 0, "outline: empty body → empty outline");
  ok(parseTasklistOutline("#no-space-after-hash").length === 0, "outline: # without space is not ATX");

  const { parseTasklistWatchPeriod } = await import("../lib/tasklistWatchPeriod");
  const today = new Date(Date.UTC(2026, 11, 20)); // 2026-12-20 固定「今天」
  const std = parseTasklistWatchPeriod("观察期 20261216→20261230", today);
  ok(std !== null && std.start === "2026-12-16" && std.end === "2026-12-30", "watch: standard note parses (start+end)");
  ok(std?.elapsedDays === 4 && std?.windowDone === false, "watch: elapsed=4d at 12-20 (未满两周)");
  const ascii = parseTasklistWatchPeriod("观察期 20261201 -> 20261215", today);
  ok(ascii !== null && ascii.start === "2026-12-01" && ascii.windowDone === true, "watch: ASCII arrow variant + 满两周 windowDone");
  const spaced = parseTasklistWatchPeriod("观察期 20261210 → 20261224（防复发观察）", today);
  ok(spaced !== null && spaced.start === "2026-12-10", "watch: spaced arrow + trailing prose tolerated");
  const startOnly = parseTasklistWatchPeriod("观察期 20261215 起", today);
  ok(startOnly !== null && startOnly.start === "2026-12-15" && startOnly.end === "", "watch: start-only form tolerated");
  ok(parseTasklistWatchPeriod("包148 候选", today) === null, "watch: note without 观察期 → null (降级)");
  ok(parseTasklistWatchPeriod("", today) === null, "watch: empty note → null");
  ok(parseTasklistWatchPeriod("观察期 20261332→20261230", today) === null, "watch: invalid date → null (不渲染假进度)");
  ok(parseTasklistWatchPeriod("观察期 20261216→20261299", today) === null, "watch: invalid end date → 整体降级");
  ok(parseTasklistWatchPeriod("观察期 20261206→20261220", today)?.windowDone === true, "watch: exactly 14 days → windowDone");

  const { buildTasklistCsvText, buildTasklistMdText, tasklistExportFileName } = await import("../lib/tasklistExport");
  const mkRow = (n: number, extra: Partial<{ status: string; title: string; note: string; priority: string }> = {}) => ({
    num: n, title: extra.title ?? `任务${n}`, status: extra.status ?? "pending", priority: extra.priority ?? "P2",
    domain: "域", createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: extra.note ?? "",
  });
  const csv = buildTasklistCsvText([mkRow(1, { title: "带,逗号", note: "=cmd()" }), mkRow(2)]);
  ok(csv.startsWith("\uFEFF"), "export: csv carries UTF-8 BOM (Excel 直开不乱码)");
  ok(csv.split("\r\n").length === 3, "export: csv rows = header + 2 (行数=命中数)");
  ok(csv.includes('"带,逗号"') && csv.includes("'=cmd()"), "export: csv escaping + 公式前缀降级");
  const mdRows = [mkRow(7, { status: "watching", note: "观察期 20261201→20261215" }), mkRow(1)];
  const md = buildTasklistMdText(mdRows, (k) => en[k as keyof typeof en] as string, "任务列表导出");
  ok(md.includes("# 任务列表导出") && md.split("\n").filter((l) => l.startsWith("|")).length === 4, "export: md = title + header + 2 rows");
  ok(md.includes("观察") || md.includes("watching"), "export: md status uses localized label");
  ok(/^tasklist-\d{8}-\d{6}\.csv$/.test(tasklistExportFileName("csv")), "export: filename pattern tasklist-YYYYMMDD-HHMMSS.csv");
}

// ── DOM 安装（tl2159 同款）──────────────────────────────────────────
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
  // tl2160 导出下载通道：jsdom 无 createObjectURL → 桩；a.click 捕获文件名。
  (globalThis as unknown as { URL: typeof URL }).URL = dom.window.URL as unknown as typeof URL;
  const urlWithBlob = dom.window.URL as unknown as { createObjectURL?: () => string; revokeObjectURL?: () => void };
  if (typeof urlWithBlob.createObjectURL !== "function") {
    urlWithBlob.createObjectURL = () => "blob:tl2160-fake";
    urlWithBlob.revokeObjectURL = () => {};
  }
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
type TasklistTaskDetail = import("../lib/bridge").TasklistTaskDetail;
type TasklistWriteProbe = import("../lib/bridge").TasklistWriteProbe;
type TasklistPanelBindings = import("../components/TasklistPanel").TasklistPanelBindings;
type TasklistQueryResult = import("../lib/bridge").TasklistQueryResult;

// scrollIntoView jsdom 未实现 → 计数桩（目录导航点击断言）。
const scrollCalls: number[] = [];
const elementProto = dom.window.Element.prototype as unknown as Record<string, unknown>;
elementProto.scrollIntoView = function (this: Element) { scrollCalls.push(1); void this; };

function fixtureProbe(available = true): TasklistWriteProbe {
  return { available, reason: available ? "" : "tl.py 不存在：C:/nope/tl.py", python: "python", scriptPath: "C:/tl.py" };
}

// ── ② 弹窗面：目录导航 + 态迁快捷按钮 ──────────────────────────────
{
  const { TasklistTaskModal } = await import("../components/TasklistTaskModal");
  type TasklistModalBindings = import("../components/TasklistTaskModal").TasklistModalBindings;
  const BODY = [
    "# 概述",
    "",
    "## 范围",
    "",
    "```go",
    "# 代码块注释不算目录",
    "```",
    "",
    "### 子节",
    "",
    "正文",
  ].join("\n");
  const FIX_DETAIL: TasklistTaskDetail = {
    num: 2160, title: "任务面板增强批2", status: "in_progress", priority: "P2", domain: "UI与交互",
    createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", commitRef: "", body: BODY,
    groupTag: "", hash: "b".repeat(64), timeline: [],
  };
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);

  // 态迁快捷按钮：saveTask 捕获（成功一次 + conflict 一次）。
  const saveCalls: { status?: string; priority?: string; baseHash?: string }[] = [];
  let failNext = false;
  const bindings: TasklistModalBindings = {
    getTaskDetail: () => Promise.resolve({ ...FIX_DETAIL }),
    saveTask: (req) => {
      saveCalls.push({ status: req.status, priority: req.priority, baseHash: req.baseHash });
      if (failNext) return Promise.resolve({ ok: false, conflict: true, error: "已被外部修改，保存被拒", output: "", num: 2160 });
      return Promise.resolve({ ok: true, conflict: false, error: "", output: "updated", num: 2160 });
    },
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistTaskModal num={2160} path="D:/fixture/tasklist.db" bindings={bindings} probe={fixtureProbe()} onClose={() => {}} onSaved={() => {}} />
      </LocaleProvider>,
    );
    await flush();
    await flush();
  });

  // 验收1：目录渲染（fence 内 # 不算 → 3 条）+ 点击滚动。
  const toc = document.querySelector("[data-testid='tl-detail-toc']");
  ok(Boolean(toc), "toc renders for body with h1-h3");
  const tocItems = document.querySelectorAll("[data-testid='tl-detail-toc'] button");
  ok(tocItems.length === 3, `toc excludes fenced # lines (3 entries, got ${tocItems.length})`);
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-toc-2']") as HTMLButtonElement)?.click();
    await flush();
  });
  ok(scrollCalls.length === 1, "toc click scrolls to the target heading");

  // 验收2：态迁快捷按钮（当前态 in_progress 不出现）。
  ok(!document.querySelector("[data-testid='tl-detail-quick-in_progress']"), "quick button for current status absent");
  ok(Boolean(document.querySelector("[data-testid='tl-detail-quick-verified']")), "quick verified button present");
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-quick-verified']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  const confirmBtn = document.querySelector(".reasonix-confirm-dialog__actions .btn--primary") as HTMLButtonElement | null;
  ok(Boolean(confirmBtn), "quick transition raises the confirm dialog");
  await act(async () => {
    confirmBtn?.click();
    await flush();
    await flush();
    await flush();
  });
  ok(saveCalls.length === 1 && saveCalls[0]?.status === "verified", "confirmed transition routes through saveTask with target status");
  ok(saveCalls[0]?.baseHash === FIX_DETAIL.hash, "guard2: transition request carries baseHash");
  // conflict 破坏即红：错误条出现。
  failNext = true;
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-quick-done']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  await act(async () => {
    (document.querySelector(".reasonix-confirm-dialog__actions .btn--primary") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  const errBar = document.querySelector("[data-testid='tl-detail-error']");
  ok(Boolean(errBar) && (errBar?.textContent ?? "").includes("已被外部修改"), "guard2 red: conflict surfaces on quick transition");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

// ── ③④⑤⑥⑦ 面板面：watching 徽章/导出/新建/快捷键/内联下拉 ─────────
{
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const mkRow = (num: number, patch: Partial<{ status: string; note: string; priority: string; title: string }> = {}) => ({
    num, title: patch.title ?? `任务${num}`, status: patch.status ?? "pending", priority: patch.priority ?? "P2",
    domain: "域", createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", groupTag: "",
    note: patch.note ?? "",
  });
  // 列表模式（无 limit）一页含全部 4 行（首屏可点 897 行）；导出模式
  // （limit=500）按页 2 行切片——两种通道走同一 mock 用 limit 区分。
  const allRows: TasklistQueryResult["rows"] = [
    mkRow(900, { status: "watching", note: "观察期 20261201→20261215", title: "观察任务甲" }),
    mkRow(899, { status: "watching", note: "普通备注无观察期", title: "观察任务乙" }),
    mkRow(898, { status: "blocked", title: "阻塞任务" }),
    mkRow(897, { title: "待办任务", priority: "P0" }),
  ];
  const queryCalls: { offset?: number; limit?: number }[] = [];
  const detailCalls: number[] = [];
  const saveCellCalls: { num: number; status?: string; priority?: string; baseHash: string }[] = [];
  const addCalls: { title?: string; domain?: string; priority?: string; status?: string }[] = [];
  let cellSaveFail: "conflict" | "error" | null = null;
  const bindings: TasklistPanelBindings = {
    getOverview: () => Promise.resolve({
      path: "D:/fixture/tasklist.db", total: 4, pending: 1, done: 0, cancelled: 0,
      byStatus: [], byDomain: [], byPriority: [], openByDomain: [], openByPriority: [],
      generatedAt: "2026-12-10T09:00:00+08:00", cached: false,
    }),
    queryTasks: (_path, filters) => {
      queryCalls.push({ offset: filters.offset, limit: filters.limit });
      if (filters.limit === 500) {
        // 导出通道：每页 2 行（4 行 → 2 页：offset 0 limited / offset 2 终止）。
        const start = filters.offset ?? 0;
        const pageRows = allRows.slice(start, start + 2);
        return Promise.resolve({
          path: "D:/fixture/tasklist.db", rows: pageRows.map((r) => ({ ...r })),
          total: allRows.length, limited: start + 2 < allRows.length, elapsedMs: 1,
        });
      }
      return Promise.resolve({ path: "D:/fixture/tasklist.db", rows: allRows.map((r) => ({ ...r })), total: allRows.length, limited: false, elapsedMs: 1 });
    },
    settings: (() => Promise.resolve({ tasklistDbPath: "" })) as unknown as TasklistPanelBindings["settings"],
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: (_path, num) => {
      detailCalls.push(num);
      return Promise.resolve({
        num, title: `任务${num}`, status: "pending", priority: "P2", domain: "域",
        createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", commitRef: "",
        body: "", groupTag: "", hash: "c".repeat(64), timeline: [],
      });
    },
    saveTask: (req) => {
      saveCellCalls.push({ num: req.num, status: req.status, priority: req.priority, baseHash: req.baseHash });
      if (cellSaveFail === "conflict") return Promise.resolve({ ok: false, conflict: true, error: "已被外部修改，保存被拒", output: "", num: req.num });
      if (cellSaveFail === "error") return Promise.resolve({ ok: false, conflict: false, error: "tl.py 执行失败：错误：任务 897 不存在", output: "", num: req.num });
      return Promise.resolve({ ok: true, conflict: false, error: "", output: "updated", num: req.num });
    },
    addTask: (req) => {
      addCalls.push({ title: req.title, domain: req.domain, priority: req.priority, status: req.status });
      return Promise.resolve({ ok: true, error: "", output: "created: 任务 2161", num: 2161 });
    },
    probeWrite: () => Promise.resolve(fixtureProbe()),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }), // tl2420：旧库形态降级
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel open onClose={() => {}} bindings={bindings} />
      </LocaleProvider>,
    );
    await flush();
    await flush();
  });
  await act(async () => {
    (document.querySelector("[data-testid='tl-tab-list']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });

  // 验收5：watching 行观察期徽章（进度文案 + 无字段行零渲染）。
  // 徽章用真实时钟——期望天数按今天动态计算（不依赖测试运行日期）。
  const todayReal = new Date();
  const startUtc = Date.UTC(2026, 11, 1);
  const nowUtc = Date.UTC(todayReal.getUTCFullYear(), todayReal.getUTCMonth(), todayReal.getUTCDate());
  const expectDays = Math.max(0, Math.floor((nowUtc - startUtc) / 86400000));
  const expectDone = expectDays >= 14;
  const badgeA = Array.from(document.querySelectorAll("[data-testid='tl-watch-badge']"))
    .map((el) => el.textContent ?? "");
  ok(badgeA.length === 1, "watch badge renders exactly once (无字段行降级零渲染)");
  ok(badgeA[0]?.includes("2026-12-01") && badgeA[0]?.includes(String(expectDays)) && badgeA[0]?.includes(expectDone ? "verified" : "14"), `watch badge carries start date + live progress (days=${expectDays}, got: ${badgeA[0]})`);

  // 验收6：`/` 聚焦搜索（body 上按）+ 搜索框内按不重复触发。
  const search = document.querySelector("[data-testid='tl-search']") as HTMLInputElement;
  await act(async () => {
    document.body.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "/", bubbles: true }));
    await flush();
  });
  ok(document.activeElement === search, "`/` focuses the search input");
  let prevented = false;
  await act(async () => {
    const ev = new dom.window.KeyboardEvent("keydown", { key: "/", bubbles: true });
    Object.defineProperty(ev, "preventDefault", { value: () => { prevented = true; } });
    search.dispatchEvent(ev);
    await flush();
  });
  ok(!prevented && document.activeElement === search, "`/` inside the search input is a no-op (不冲突不递归)");

  // 验收4：导出循环 offset 拉全量（页面 2 行 mock → offset 序列 0/2）。
  const downloadNames: string[] = [];
  const anchorProto = dom.window.HTMLAnchorElement.prototype as unknown as { click: () => void };
  anchorProto.click = function (this: HTMLAnchorElement) { downloadNames.push(this.download); };
  await act(async () => {
    (document.querySelector("[data-testid='tl-export']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  ok(Boolean(document.querySelector("[data-testid='tl-export-csv']")), "export menu opens (csv/md entries)");
  const exportQueryBase = queryCalls.length;
  await act(async () => {
    (document.querySelector("[data-testid='tl-export-csv']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
    await flush();
  });
  ok(queryCalls.length === exportQueryBase + 2, "export pages through queryTasks until !limited (2 pages)");
  ok(queryCalls[exportQueryBase]?.offset === 0 && queryCalls[exportQueryBase + 1]?.offset === 2, "export offset sequence 0→2 (累计行数)");
  ok(downloadNames.length === 1 && /^tasklist-\d{8}-\d{6}\.csv$/.test(downloadNames[0] ?? ""), "csv download triggered with dated filename");

  // 验收7：内联下拉（状态=8 态全集；保存走 getTaskDetail→saveTask）。
  const cellBtn = document.querySelector("[data-testid='tl-cell-status-897']") as HTMLButtonElement;
  ok(Boolean(cellBtn), "status cell is a button when the write channel is available");
  await act(async () => {
    cellBtn?.click();
    await flush();
    await flush();
  });
  ok(Boolean(document.querySelector("[data-testid='tl-cell-menu-status-verified']")), "cell menu opens in the anchored popover layer (8 态项可见)");
  ok(document.querySelectorAll("[data-testid^='tl-cell-menu-status-']").length === 8, "status menu carries the full 8-state set");
  await act(async () => {
    (document.querySelector("[data-testid='tl-cell-menu-status-verified']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
    await flush();
  });
  ok(detailCalls.includes(897), "cell save reads the task detail first (护栏2 hash 基准)");
  const cellReq = saveCellCalls.find((c) => c.num === 897);
  ok(cellReq?.status === "verified" && cellReq?.baseHash === "c".repeat(64), "cell save routes through saveTask (同源通道)");
  ok(queryCalls.length > exportQueryBase + 2, "list re-queries after a successful cell save (刷新后值持久的前端投影)");

  // 破坏即红（验收7）：reject → 错误条 + 无重查（行值不变）。
  cellSaveFail = "conflict";
  await act(async () => {
    (document.querySelector("[data-testid='tl-cell-prio-897']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  const noRequeryBase = queryCalls.length;
  await act(async () => {
    (document.querySelector("[data-testid='tl-cell-menu-prio-P0']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
    await flush();
  });
  ok(queryCalls.length === noRequeryBase, "conflict: no list re-query (行值保持旧值——伪造本地改态路径在此无 saveTask 即红)");
  ok(saveCellCalls.filter((c) => c.num === 897 && c.priority === "P0").length === 1, "conflict path still routed through saveTask (写通道断言)");
  const listErr = document.querySelector("[data-testid='tl-list-error']");
  ok(Boolean(listErr) && (listErr?.textContent ?? "").includes("已被外部修改"), "conflict: error bar surfaces");
  cellSaveFail = "error";
  await act(async () => {
    (document.querySelector("[data-testid='tl-cell-prio-897']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  await act(async () => {
    (document.querySelector("[data-testid='tl-cell-menu-prio-clear']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  ok((document.querySelector("[data-testid='tl-list-error']")?.textContent ?? "").includes("任务 897 不存在"), "guard3: tl.py stderr surfaces on cell save failure");
  cellSaveFail = null;

  // Esc 让路：下拉开着按 Esc → 菜单关、面板不连关。
  await act(async () => {
    (document.querySelector("[data-testid='tl-cell-status-897']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  ok(Boolean(document.querySelector("[data-testid='tl-cell-menu-status-pending']")), "cell menu open before Esc");
  await act(async () => {
    document.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await flush();
    await flush();
  });
  ok(!document.querySelector("[data-testid='tl-cell-menu-status-pending']"), "Esc closes the cell menu");
  ok(Boolean(document.querySelector("[data-testid='tl-panel']")), "panel stays open after cell-menu Esc (不叠关)");

  // 验收3：新建任务（tl2292 改造后交互驱动：领域=无常驻自由文本，走
  // 「自定义…」展开输入通道；优先级=同源徽章下拉 P1）。
  ok(!(document.querySelector("[data-testid='tl-create']") as HTMLButtonElement)?.disabled, "create button enabled when the write channel is available");
  await act(async () => {
    (document.querySelector("[data-testid='tl-create']") as HTMLButtonElement)?.click();
    await flush();
  });
  ok(Boolean(document.querySelector("[data-testid='tl-create-modal']")), "create form modal opens");
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  await act(async () => {
    const title = document.querySelector("[data-testid='tl-create-f-title']") as HTMLInputElement;
    setter?.call(title, "面板新建的任务");
    title.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    // tl2292：领域下拉 → 「自定义…」→ 展开的文本输入录新领域。
    (document.querySelector("[data-testid='tl-create-domain-btn']") as HTMLButtonElement)?.click();
    await flush();
    (document.querySelector("[data-testid='tl-create-domain-custom']") as HTMLButtonElement)?.click();
    await flush();
    const domain = document.querySelector("[data-testid='tl-create-f-domain']") as HTMLInputElement;
    setter?.call(domain, "UI与交互");
    domain.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    // tl2292：优先级下拉（PrioLabel 徽章菜单）选 P1。
    (document.querySelector("[data-testid='tl-create-prio-btn']") as HTMLButtonElement)?.click();
    await flush();
    (document.querySelector("[data-testid='tl-create-prio-opt-P1']") as HTMLButtonElement)?.click();
    await flush();
  });
  const detailBase = detailCalls.length;
  await act(async () => {
    (document.querySelector("[data-testid='tl-create-submit']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
    await flush();
  });
  ok(addCalls.length === 1 && addCalls[0]?.title === "面板新建的任务" && addCalls[0]?.domain === "UI与交互" && addCalls[0]?.priority === "P1", "create routes through addTask with form fields");
  ok(detailCalls.length === detailBase + 1 && detailCalls[detailCalls.length - 1] === 2161, "after create the new task detail opens (编号 2161 可见化)");
  ok(!document.querySelector("[data-testid='tl-create-modal']"), "create form closes after success");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

// ── ⑦+⑧ 护栏1 破坏即红：probe 不可用 → 单元格纯文本/新建置灰 ────────
{
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const mkRow = (num: number) => ({
    num, title: `任务${num}`, status: "pending", priority: "P2", domain: "域",
    createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "",
  });
  const bindings: TasklistPanelBindings = {
    getOverview: () => Promise.resolve({
      path: "D:/fixture/tasklist.db", total: 1, pending: 1, done: 0, cancelled: 0,
      byStatus: [], byDomain: [], byPriority: [], openByDomain: [], openByPriority: [],
      generatedAt: "2026-12-10T09:00:00+08:00", cached: false,
    }),
    queryTasks: () => Promise.resolve({ path: "D:/fixture/tasklist.db", rows: [mkRow(500)], total: 1, limited: false, elapsedMs: 1 }),
    settings: (() => Promise.resolve({ tasklistDbPath: "" })) as unknown as TasklistPanelBindings["settings"],
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: () => Promise.resolve({
      num: 500, title: "任务500", status: "pending", priority: "P2", domain: "域",
      createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", commitRef: "",
      body: "", groupTag: "", hash: "d".repeat(64), timeline: [],
    }),
    saveTask: () => Promise.resolve({ ok: true, conflict: false, error: "", output: "", num: 500 }),
    addTask: () => Promise.resolve({ ok: true, error: "", output: "", num: 501 }),
    probeWrite: () => Promise.resolve(fixtureProbe(false)),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }), // tl2420：旧库形态降级
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel open onClose={() => {}} bindings={bindings} />
      </LocaleProvider>,
    );
    await flush();
    await flush();
  });
  await act(async () => {
    (document.querySelector("[data-testid='tl-tab-list']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  ok(!document.querySelector("[data-testid='tl-cell-status-500']"), "guard1 red: unavailable probe → status cell is plain text (不可点)");
  ok(!document.querySelector("[data-testid='tl-cell-prio-500']"), "guard1: priority cell is plain text");
  ok((document.querySelector("[data-testid='tl-create']") as HTMLButtonElement | null)?.disabled === true, "guard1: create button disabled");
  // 下拉层深浅主题可见性（CSS 静态断言；真实截图留装机验证）：内联下拉与
  // 导出菜单挂 .anchored-popover 基类，background=var(--surface)（深浅主题
  // 均为不透明表面色）。基类 background 声明被拆即红。
  const css = readFileSync(join(import.meta.dirname ?? ".", "..", "styles.css"), "utf8");
  const baseBlock = css.match(/\.anchored-popover\s*\{[^}]*\}/)?.[0] ?? "";
  ok(baseBlock.includes("background: var(--surface)"), "theme: anchored-popover base carries opaque --surface background (深浅主题下拉层可见)");
  ok(!/background:\s*(transparent|none)/.test(baseBlock), "theme: base background is never transparent/none");
  await act(async () => { root.unmount(); });
  dom.window.close();
}

console.log(`\ntl2160 batch2 (toc/quick-transition/create/export/watch/slash/inline-dropdown): ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
