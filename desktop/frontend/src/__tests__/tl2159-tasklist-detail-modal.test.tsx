import type { SettingsView } from "../lib/settingsViewTypes";
// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2159-tasklist-detail-modal.test.tsx
// tl2159 批1 验收 harness —— 详情弹窗 + 写通道护栏 UI + 懒加载续载：
//  ① md 渲染 + XSS 破坏即红对偶（验收1）：标题/列表/表格/代码块渲染正确；
//     含 <script>/<img onerror> 的 body 渲染后零脚本元素、危险标记以纯文本
//     可读（ReactMarkdown 默认无 rehype-raw = 不解析 raw HTML；过滤器拆除
//     ——换成 rehype-raw——即红）。
//  ② 元数据一屏（验收4）：域/创建/完成/备注(commit_ref)/时间线行。
//  ③ 复制全文（验收3）：剪贴板含元数据+body markdown 全文。
//  ④ 编辑保存成功流（验收2 前端面）：saveTask 携 baseHash（护栏2 基准）；
//     成功后回查看态 + onSaved 通知面板重拉。
//  ⑤ 护栏2 破坏即红：conflict → 错误条 data-conflict=true、编辑器内容保留。
//  ⑥ 护栏3 破坏即红：tl.py stderr 原文展示、编辑器内容保留。
//  ⑦ 护栏1 破坏即红：probe available=false → 编辑按钮置灰带原因（未初始化
//     直跑不红——probe=null 时按钮可用性交给 detail 装载态）。
//  ⑧ 懒加载续载（验收6+破坏即红）：滚动到底触发 offset=已累计行数的续载
//     查询、批次 append、limited=false 停续载；Limited 文案批次语义更新。
//  ⑨ 搜索口径文案：placeholder 含 body（搜索范围扩到正文——Go 侧
//     TestQueryTasksSearchBody 钉行为面）。
//
// harness 约束同 tl1746：jsdom 先于 react-dom 安装；react/react-dom/组件
// 一律动态 import。
/* eslint-disable */
import { JSDOM } from "jsdom";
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
const { TasklistTaskModal } = await import("../components/TasklistTaskModal");
const { TasklistPanel } = await import("../components/TasklistPanel");
const { LocaleProvider } = await import("../lib/i18n");
// tl2176（CodeQL js/incomplete-url-scheme-check）：href 判定对齐生产白名单
// 逻辑——单一真相源 = markdownPipeline.markdownUrlTransform（SAFE_PROTOCOL_RE
// https?/ircs?/mailto/xmpp + 本地文件/relpath 形态），替代单协议
// javascript: 黑名单。
const { markdownUrlTransform } = await import("../lib/markdownPipeline");
type TasklistTaskDetail = import("../lib/bridge").TasklistTaskDetail;
type TasklistWriteProbe = import("../lib/bridge").TasklistWriteProbe;
type TasklistModalBindings = import("../components/TasklistTaskModal").TasklistModalBindings;
type TasklistPanelBindings = import("../components/TasklistPanel").TasklistPanelBindings;
type TasklistQueryResult = import("../lib/bridge").TasklistQueryResult;

// ── fixtures ────────────────────────────────────────────────────────

const XSS_BODY = [
  "## 二级标题",
  "",
  "- 列表项甲",
  "- 列表项乙",
  "",
  "| 列A | 列B |",
  "| --- | --- |",
  "| 甲1 | 乙1 |",
  "",
  "```go",
  "fmt.Println(\"code block\")",
  "```",
  "",
  "<script>alert('tl2159-xss')</script>",
  "<img src=x onerror=\"alert('tl2159-xss')\">",
  "<iframe src=\"javascript:alert(1)\"></iframe>",
  "",
  "[safe](https://example.com) [evil](javascript:alert(1))",
].join("\n");

const FIX_DETAIL: TasklistTaskDetail = {
  num: 2159,
  title: "任务面板增强批1",
  status: "in_progress",
  priority: "P2",
  domain: "UI与交互",
  createdAt: "2026-12-10",
  doneAt: "",
  leftover: "",
  blockReason: "",
  commitRef: "包148 候选",
  body: XSS_BODY,
  groupTag: "",
  hash: "a".repeat(64),
  timeline: [
    { at: "2026-12-10 09:00:00", field: "status", from: "pending", to: "in_progress" },
    { at: "2026-12-10 09:30:00", field: "edit", from: "", to: "改了 title, body" },
  ],
};

function fixtureProbe(available = true): TasklistWriteProbe {
  return { available, reason: available ? "" : "tl.py 不存在：C:/nope/tl.py", python: "python", scriptPath: "C:/tl.py" };
}

function fixtureModalBindings(overrides: Partial<TasklistModalBindings> = {}): TasklistModalBindings {
  return {
    getTaskDetail: () => Promise.resolve({ ...FIX_DETAIL, timeline: FIX_DETAIL.timeline.map((e) => ({ ...e })) }),
    saveTask: () => Promise.resolve({ ok: true, conflict: false, error: "", output: "updated", num: 2159 }),
    ...overrides,
  };
}

async function renderModal(root: ReturnType<typeof createRoot>, bindings: TasklistModalBindings, probe: TasklistWriteProbe | null, onSaved = () => {}) {
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistTaskModal num={2159} path="D:/fixture/tasklist.db" bindings={bindings} probe={probe} onClose={() => {}} onSaved={onSaved} />
      </LocaleProvider>,
    );
    await flush();
    await flush();
  });
}

// ── ① md 渲染 + XSS 破坏即红 ────────────────────────────────────────
{
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  await renderModal(root, fixtureModalBindings(), fixtureProbe());

  const md = document.querySelector("[data-testid='tl-detail-md']");
  ok(Boolean(md), "modal renders the md body container");
  const heading = md?.querySelector("h2");
  ok(Boolean(heading) && (heading?.textContent ?? "").includes("二级标题"), "md heading renders (h2)");
  ok(Boolean(md?.querySelector("ul li")), "md list renders");
  ok(Boolean(md?.querySelector("table tbody td")), "md table renders (gfm)");
  ok(Boolean(md?.querySelector("pre code")), "md code block renders");

  // XSS 破坏即红对偶：raw HTML 不解析——零 script/iframe/img-onerror 元素。
  ok(!md?.querySelector("script"), "XSS: no <script> element after render");
  ok(!md?.querySelector("iframe"), "XSS: no <iframe> element after render");
  const imgs = Array.from(md?.querySelectorAll("img") ?? []);
  ok(imgs.every((img) => !img.hasAttribute("onerror")), "XSS: no img carries onerror");
  // 危险标记以纯文本保留（可读、未执行、未静默丢弃）。
  const mdText = md?.textContent ?? "";
  ok(mdText.includes("<script>alert('tl2159-xss')</script>"), "XSS: dangerous markup stays as readable text");
  // 链接 href 过生产 urlTransform 白名单判定（tl2176，CodeQL
  // incomplete-url-scheme-check：白名单形态替代单协议 javascript: 黑名单）。
  // 渲染出的每个 href 必须等于「生产 transform 对同一输入的输出」——
  // https 白名单协议原样保留、javascript: 被清空为 ""；urlTransform 白名单
  // 被拆即红（javascript:* 失配，safe 链接原样恒等）。
  const links = Array.from(md?.querySelectorAll("a") ?? []);
  ok(links.every((a) => {
    const href = a.getAttribute("href") ?? "";
    return markdownUrlTransform(href) === href;
  }), "XSS: hrefs survive only the production urlTransform allowlist");

  // ② 元数据 + 时间线（验收4）。
  const meta = document.querySelector("[data-testid='tl-detail-meta']")?.textContent ?? "";
  ok(meta.includes("UI与交互") && meta.includes("2026-12-10"), "meta carries domain/created/done dates");
  const prioBadge = document.querySelector("[data-testid='tl-detail-meta'] .tlpanel__prio--p2");
  ok(Boolean(prioBadge) && (prioBadge?.textContent ?? "").includes("P2"), "meta carries priority badge (P2 chip)");
  ok(Boolean(document.querySelector("[data-testid='tl-detail-commitref']")), "meta carries commit_ref (备注)");
  const timelineRows = document.querySelectorAll("[data-testid='tl-detail-timeline-row']");
  ok(timelineRows.length === 2, "timeline renders both changelog rows");
  ok((timelineRows[0]?.textContent ?? "").includes("pending") && (timelineRows[0]?.textContent ?? "").includes("in_progress"), "timeline row carries from→to");

  // ③ 复制全文（验收3）。
  const clipCalls: string[] = [];
  Object.defineProperty(globalThis.navigator, "clipboard", {
    configurable: true,
    value: { writeText: async (v: string) => { clipCalls.push(v); } },
  });
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-copy']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  ok(clipCalls.length === 1, "copy pushes exactly one clipboard write");
  const copied = clipCalls[0] ?? "";
  ok(copied.includes("# tl2159 任务面板增强批1"), "copied text carries metadata header");
  ok(copied.includes("UI与交互") && copied.includes("包148 候选"), "copied text carries domain + commit_ref");
  ok(copied.includes("## 二级标题") && copied.includes("fmt.Println"), "copied text carries the body verbatim");

  // ⑦ 护栏1：probe 可用 → 编辑按钮可用。
  const editBtn = document.querySelector("[data-testid='tl-detail-edit']") as HTMLButtonElement | null;
  ok(Boolean(editBtn) && !editBtn?.disabled, "guard1: available probe keeps the edit button enabled");
  await act(async () => { root.unmount(); });
  await flush();
}

// ── ④⑤⑥⑦ 编辑保存成功流 + 护栏2/3 + probe 不可用 ──────────────────
{
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const saveCalls: unknown[] = [];
  let savedOnce = false;
  const bindings = fixtureModalBindings({
    saveTask: (req) => {
      saveCalls.push(req);
      if (!savedOnce) {
        savedOnce = true;
        return Promise.resolve({ ok: false, conflict: true, error: "已被外部修改（tl.py / 其他面板），保存被拒绝", output: "", num: 2159 });
      }
      return Promise.resolve({ ok: true, conflict: false, error: "", output: "updated: 任务 2159", num: 2159 });
    },
  });
  await renderModal(root, bindings, fixtureProbe(), () => { /* panel refresh signal */ });

  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-edit']") as HTMLButtonElement)?.click();
    await flush();
  });
  const titleInput = document.querySelector("[data-testid='tl-detail-f-title']") as HTMLInputElement;
  const bodyArea = document.querySelector("[data-testid='tl-detail-f-body']") as HTMLTextAreaElement;
  ok(Boolean(titleInput) && Boolean(bodyArea), "edit mode renders title/body form fields");
  ok(titleInput.value === FIX_DETAIL.title && bodyArea.value === XSS_BODY, "form fields prefill from detail (editor content baseline)");

  // 改标题后保存 → 第一次 conflict（护栏2 破坏即红）。
  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  await act(async () => {
    setter?.call(titleInput, "改后标题");
    titleInput.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    await flush();
  });
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-save']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  const req = saveCalls[0] as { baseHash?: string; title?: string; num?: number; path?: string } | undefined;
  ok(req?.baseHash === FIX_DETAIL.hash, "guard2: save request carries the load-time content hash (baseHash)");
  ok(req?.title === "改后标题" && req?.num === 2159 && Boolean(req?.path), "save request carries edited title/num/path");
  const errBar = document.querySelector("[data-testid='tl-detail-error']");
  ok(Boolean(errBar) && errBar?.getAttribute("data-conflict") === "true", "guard2 red: conflict error bar visible with data-conflict=true");
  ok((document.querySelector("[data-testid='tl-detail-f-title']") as HTMLInputElement).value === "改后标题",
    "guard2: editor content preserved after conflict (不丢稿)");
  // 仍在编辑态（保存被拒不退出编辑器）。
  ok(Boolean(document.querySelector("[data-testid='tl-detail-f-body']")), "guard2: still in edit mode after conflict");

  // 再保存 → 成功：回查看态 + 重读详情（新哈希）+ onSaved 已回调。
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-save']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
    await flush();
  });
  ok(saveCalls.length === 2, "retry save fires exactly once more");
  ok(!document.querySelector("[data-testid='tl-detail-error']"), "successful save clears the error bar");
  ok(Boolean(document.querySelector("[data-testid='tl-detail-md']")), "successful save returns to view mode");
  ok((document.querySelector("[data-testid='tl-detail-title']")?.textContent ?? "").includes("任务面板增强批1"),
    "detail reloaded after save (fresh hash for the next edit)");

  // ⑥ 护栏3：stderr 原文展示 + 编辑器保留。
  const failBindings = fixtureModalBindings({
    saveTask: () => Promise.resolve({ ok: false, conflict: false, error: "tl.py 执行失败：错误：任务 2159 不存在", output: "", num: 2159 }),
  });
  await act(async () => { root.unmount(); });
  await flush();
  const root2 = createRoot(rootEl);
  await renderModal(root2, failBindings, fixtureProbe());
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-edit']") as HTMLButtonElement)?.click();
    await flush();
  });
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-save']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  const failBar = document.querySelector("[data-testid='tl-detail-error']");
  ok(Boolean(failBar) && (failBar?.textContent ?? "").includes("错误：任务 2159 不存在"), "guard3 red: stderr原文 surfaced verbatim");
  ok(Boolean(document.querySelector("[data-testid='tl-detail-f-body']")), "guard3: editor content preserved after tl.py failure");
  await act(async () => { root2.unmount(); });
  await flush();

  // ⑦ 护栏1：probe 不可用 → 编辑置灰 + 原因可见（title/attr 双通道）。
  const root3 = createRoot(rootEl);
  await renderModal(root3, fixtureModalBindings(), fixtureProbe(false));
  const editBtn = document.querySelector("[data-testid='tl-detail-edit']") as HTMLButtonElement | null;
  ok(Boolean(editBtn?.disabled), "guard1 red: unavailable probe disables the edit button (只读降级)");
  ok((editBtn?.getAttribute("data-edit-disabled-reason") ?? "").includes("tl.py 不存在"), "guard1: disabled reason carries the probe reason");
  // 面板不崩（弹窗照常渲染查看态）。
  ok(Boolean(document.querySelector("[data-testid='tl-detail-md']")), "guard1: modal stays functional in read-only fallback");
  await act(async () => { root3.unmount(); });
  dom.window.close();
}

// ── ⑧ 懒加载续载 + Limited 文案 + ⑨ 搜索口径文案（面板级）──────────
{
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  // 首批 3 行 / 共 7 行；续载页 3+1。行号降序（num DESC 与 Go 口径一致）。
  const mkRow = (num: number) => ({
    num, title: `任务${num}`, status: "pending", priority: "P2", domain: "域",
    createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", groupTag: "", note: "",
  });
  const pages: TasklistQueryResult[] = [
    { path: "D:/fixture/tasklist.db", rows: [1000, 999, 998].map(mkRow), total: 7, limited: true, elapsedMs: 1 },
    { path: "D:/fixture/tasklist.db", rows: [997, 996, 995].map(mkRow), total: 7, limited: true, elapsedMs: 1 },
    { path: "D:/fixture/tasklist.db", rows: [994].map(mkRow), total: 7, limited: false, elapsedMs: 1 },
  ];
  let pageIdx = 0;
  const queryCalls: { offset?: number }[] = [];
  const panelBindings: TasklistPanelBindings = {
    getOverview: () => Promise.resolve({
      path: "D:/fixture/tasklist.db", total: 7, pending: 7, done: 0, cancelled: 0,
      byStatus: [{ key: "pending", count: 7 }], byDomain: [], byPriority: [], openByDomain: [], openByPriority: [],
      generatedAt: "2026-12-10T09:00:00+08:00", cached: false,
    }),
    queryTasks: (_path, filters) => {
      queryCalls.push({ offset: filters.offset });
      const res = pages[Math.min(pageIdx, pages.length - 1)];
      pageIdx += 1;
      return Promise.resolve({ ...res, rows: res.rows.map((r) => ({ ...r })) });
    },
    // 面板运行时只消费 tasklistDbPath；SettingsView 全字段由 settingsViewTypes
    // 真实加载面供——测试桩只钉本面板消费的字段（unknown 双跳显式标注类型缝隙）。
    settings: (() => Promise.resolve({ tasklistDbPath: "" })) as unknown as () => Promise<SettingsView>,
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: () => Promise.resolve({ ...FIX_DETAIL }),
    saveTask: () => Promise.resolve({ ok: true, conflict: false, error: "", output: "", num: 0 }),
    addTask: () => Promise.resolve({ ok: true, error: "", output: "", num: 0 }),
    probeWrite: () => Promise.resolve(fixtureProbe()),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }), // tl2420：旧库形态降级
  };
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TasklistPanel open onClose={() => {}} bindings={panelBindings} />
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

  // ⑨ 搜索口径文案：placeholder 覆盖 body。
  const search = document.querySelector("[data-testid='tl-search']") as HTMLInputElement;
  ok((search?.placeholder ?? "").toLowerCase().includes("body"), "search placeholder covers body (title+body 口径可见化)");
  // Limited 文案批次语义（滚动续载）。
  const limited = document.querySelector("[data-testid='tl-limited']")?.textContent ?? "";
  ok(limited.includes("3") && limited.includes("7"), "limited hint carries total/shown counts");
  ok(/load more|滚动到底/.test(limited) || limited.includes(en["tasklist.list.limited"].split("{")[0].trim()),
    "limited hint carries the scroll-to-load wording");

  const tableWrap = document.querySelector("[data-testid='tl-table']") as HTMLElement;
  ok(Boolean(tableWrap), "list tab renders the virtual table");
  const firstCall = queryCalls[0];
  ok(firstCall?.offset === undefined || firstCall?.offset === 0, "first page queries without offset");

  // 滚动到底 → 续载第 2 批（offset=3）。
  const defineScroll = (el: HTMLElement, top: number, height: number, client: number) => {
    Object.defineProperty(el, "scrollTop", { configurable: true, value: top });
    Object.defineProperty(el, "scrollHeight", { configurable: true, value: height });
    Object.defineProperty(el, "clientHeight", { configurable: true, value: client });
  };
  defineScroll(tableWrap, 400, 600, 200);
  await act(async () => {
    tableWrap.dispatchEvent(new dom.window.Event("scroll"));
    await flush();
    await flush();
    await flush();
  });
  ok(queryCalls[1]?.offset === 3, "scroll-to-bottom triggers continuation with offset=accumulated rows");
  ok(document.querySelectorAll("[data-testid='tl-row-997']").length === 1, "second batch appended (row 997 rendered)");
  ok((document.querySelector("[data-testid='tl-table']")?.getAttribute("data-virtual-total") ?? "") === "6",
    "virtual total reflects accumulated rows (3+3)");

  // 再滚到底 → 第 3 批（offset=6，limited=false 终止）。
  defineScroll(tableWrap, 560, 600, 200);
  await act(async () => {
    tableWrap.dispatchEvent(new dom.window.Event("scroll"));
    await flush();
    await flush();
    await flush();
  });
  ok(queryCalls[2]?.offset === 6, "second continuation queries offset=6");
  ok(document.querySelectorAll("[data-testid='tl-row-994']").length === 1, "final batch appended (row 994 rendered)");

  // limited=false 后滚动不再触发查询（终止条件破坏即红对偶）。
  const callsBefore = queryCalls.length;
  defineScroll(tableWrap, 600, 600, 200);
  await act(async () => {
    tableWrap.dispatchEvent(new dom.window.Event("scroll"));
    await flush();
    await flush();
  });
  ok(queryCalls.length === callsBefore, "no further queries after limited=false (终止语义)");

  // Esc 叠关时序破坏即红：详情开着按 Esc 只关弹窗，面板不连关（捕获级
  // stopImmediatePropagation 截断 + 面板 detailNumRef 判空双保险）。
  await act(async () => {
    (document.querySelector("[data-testid='tl-detail-1000']") as HTMLButtonElement)?.click();
    await flush();
    await flush();
  });
  ok(Boolean(document.querySelector("[data-testid='tl-detail-modal']")), "detail button opens the modal from the list");
  await act(async () => {
    document.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await flush();
  });
  ok(!document.querySelector("[data-testid='tl-detail-modal']"), "Esc closes the detail modal");
  ok(Boolean(document.querySelector("[data-testid='tl-panel']")), "panel stays open after modal Esc (不叠关)");

  await act(async () => { root.unmount(); });
  dom.window.close();
}

console.log(`\ntl2159 detail modal + write-channel guards + lazy load: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
