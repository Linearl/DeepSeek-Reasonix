// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2292-create-modal.test.tsx
// tl2292 验收 harness —— 新建任务弹窗体验返修四钉面：
//   ① 压缩大片空白：根因=.tlpanel__detail-field 的 flex:1 1 200px 在 column
//      方向父容器里被解释成高度 basis（标题输入框下方撑出 ~150px 空白）——
//      CSS 静态断言钉「基类无该规则 + fieldrow 上下文收窄规则存在」（回滚即红）；
//   ② 领域改下拉：无常驻自由文本直写（自由 input 恢复即红）+ 两条保存路径
//      （选已有域 / 「自定义…」展开输入录新域）都走 addTask 落 domain；
//   ③ 优先级渲染对齐：下拉选项/触发按钮的徽章 class 与任务列表同源
//      （tlpanel__prio tlpanel__prio--p0..p3，PrioLabel 同一出口——class 漂移即红）；
//   ④ 状态三态：pending/in_progress/blocked 恰三态（done/verified 等终态
//      出现在选项即红），徽章 class 同任务列表状态列，文案走 locale（en 字典
//      断言非硬编码），所选状态随 addTask 请求落库（伪造本地改态即红）；
//   + 必填校验零回归（title/domain/prio 缺一 submit 置灰）。
//
// harness 约束同 tl2160 batch2：jsdom 先于 react-dom 安装；react/react-dom/
// 组件一律动态 import。
/* eslint-disable */
import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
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

// ── ① CSS 静态断言：空白根因修复钉面（无需 DOM）────────────────────
{
  const here = dirname(fileURLToPath(import.meta.url));
  const css = readFileSync(join(here, "..", "styles.css"), "utf8");
  const baseIdx = css.indexOf(".tlpanel__detail-field {");
  ok(baseIdx >= 0, "css: .tlpanel__detail-field base rule exists");
  const baseEnd = css.indexOf("}", baseIdx);
  const baseRule = css.slice(baseIdx, baseEnd);
  ok(!baseRule.includes("flex: 1 1 200px"), "css: base field rule carries NO column-direction flex basis (空白根因已拆——回滚即红)");
  ok(/\.tlpanel__detail-fieldrow \.tlpanel__detail-field \{[\s\S]*?flex: 1 1 200px;/.test(css), "css: horizontal flex basis scoped to fieldrow context (行内伸缩保持)");
  ok(css.includes(".tlpanel__detail-fieldrow .tlpanel__detail-field--ctl"), "css: badge-picker field variant (--ctl) present");
  ok(css.includes(".tlpanel__create-select"), "css: create-modal dropdown trigger style present");
}

// ── DOM 安装（tl2160 batch2 同款）──────────────────────────────────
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
  (globalThis as unknown as { URL: typeof URL }).URL = dom.window.URL as unknown as typeof URL;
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

const elementProto = dom.window.Element.prototype as unknown as Record<string, unknown>;
elementProto.scrollIntoView = function (this: Element) { void this; };

function fixtureProbe(available = true) {
  return { available, reason: available ? "" : "tl.py 不存在", python: "python", scriptPath: "C:/tl.py" };
}

// ── ②③④ DOM 面：领域两路径 / 徽章同源 / 状态三态 ────────────────────
{
  const rootEl = document.getElementById("root")!;
  const root = createRoot(rootEl);
  const mkRow = (num: number, patch: Partial<{ domain: string; title: string }> = {}) => ({
    num, title: patch.title ?? `任务${num}`, status: "pending", priority: "P2",
    domain: patch.domain ?? "域", createdAt: "2026-12-10", doneAt: "", leftover: "",
    blockReason: "", groupTag: "", note: "",
  });
  // 行领域带重复（"UI与交互" 同时出现在 byDomain 与行里）→ 去重断言的素材。
  const allRows: TasklistQueryResult["rows"] = [
    mkRow(2290, { domain: "UI与交互", title: "甲" }),
    mkRow(2289, { domain: "域", title: "乙" }),
  ];
  const addCalls: { title?: string; domain?: string; priority?: string; status?: string }[] = [];
  const bindings: TasklistPanelBindings = {
    getOverview: () => Promise.resolve({
      path: "D:/fixture/tasklist.db", total: 2, pending: 2, done: 0, cancelled: 0,
      byStatus: [],
      byDomain: [{ key: "UI与交互", count: 3 }, { key: "记忆", count: 1 }],
      byPriority: [], openByDomain: [], openByPriority: [],
      generatedAt: "2026-12-10T09:00:00+08:00", cached: false,
    }),
    queryTasks: () => Promise.resolve({ path: "D:/fixture/tasklist.db", rows: allRows.map((r) => ({ ...r })), total: allRows.length, limited: false, elapsedMs: 1 }),
    settings: (() => Promise.resolve({ tasklistDbPath: "" })) as unknown as TasklistPanelBindings["settings"],
    openBoard: () => Promise.resolve({ path: "", stale: false, opened: false, error: "", refreshed: false, refreshMs: 0, refreshError: "" }),
    getTaskDetail: (_path, num) => Promise.resolve({
      num, title: `任务${num}`, status: "pending", priority: "P2", domain: "域",
      createdAt: "2026-12-10", doneAt: "", leftover: "", blockReason: "", commitRef: "",
      body: "", groupTag: "", hash: "e".repeat(64), timeline: [],
    }),
    saveTask: () => Promise.resolve({ ok: true, conflict: false, error: "", output: "", num: 0 }),
    addTask: (req) => {
      addCalls.push({ title: req.title, domain: req.domain, priority: req.priority, status: req.status });
      return Promise.resolve({ ok: true, error: "", output: `created: 任务 ${2292 + addCalls.length}`, num: 2292 + addCalls.length });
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

  const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
  const openModal = async () => {
    await act(async () => {
      (document.querySelector("[data-testid='tl-create']") as HTMLButtonElement)?.click();
      await flush();
    });
  };
  const typeInto = async (testid: string, value: string) => {
    await act(async () => {
      const el = document.querySelector(`[data-testid='${testid}']`) as HTMLInputElement;
      setter?.call(el, value);
      el.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
      await flush();
    });
  };
  const click = async (selector: string) => {
    await act(async () => {
      (document.querySelector(selector) as HTMLButtonElement | null)?.click();
      await flush();
      await flush();
    });
  };

  // ── 第1轮：领域下拉（已有域路径）+ 优先级徽章同源 + 状态三态 ──
  await openModal();
  ok(Boolean(document.querySelector("[data-testid='tl-create-modal']")), "modal opens");

  // ② 破坏即红：无常驻自由文本直写——「自定义…」选中前自由 input 不存在
  //    （旧自由文本 input 回潮 → tl-create-f-domain 常驻 → 此断言红）。
  ok(!document.querySelector("[data-testid='tl-create-f-domain']"), "no always-on free-text domain input (自由文本直写已拆除)");
  ok(Boolean(document.querySelector("[data-testid='tl-create-domain-btn']")), "domain dropdown trigger present");

  // ② 已有域路径：去重候选 = byDomain ∪ 行领域（"UI与交互" 只出现一次）。
  await click("[data-testid='tl-create-domain-btn']");
  const opts = Array.from(document.querySelectorAll("[data-testid='tl-create-domain-opt']"));
  ok(opts.length === 3, `domain options deduped to 3 (got ${opts.length})`);
  ok(opts.some((o) => o.getAttribute("data-domain") === "UI与交互") &&
     opts.some((o) => o.getAttribute("data-domain") === "记忆") &&
     opts.some((o) => o.getAttribute("data-domain") === "域"), "domain options carry expected keys");
  ok(Boolean(document.querySelector("[data-testid='tl-create-domain-custom']")), "custom option present in the domain menu");
  await click("[data-testid='tl-create-domain-opt'][data-domain='UI与交互']");
  ok(((document.querySelector("[data-testid='tl-create-domain-btn']") as HTMLButtonElement | null)?.textContent ?? "").includes("UI与交互"), "picked existing domain shows in the trigger");

  // ③ 优先级徽章同源：选项=任务列表同一 PrioLabel 出口（class 契约一致）。
  await click("[data-testid='tl-create-prio-btn']");
  for (const p of ["P0", "P1", "P2", "P3"]) {
    const badge = document.querySelector(`[data-testid='tl-create-prio-opt-${p}'] .tlpanel__prio`);
    ok(badge !== null && badge.className === `tlpanel__prio tlpanel__prio--${p.toLowerCase()}`,
       `prio option ${p} badge class matches the task-list badge contract (got: ${badge?.className ?? "null"})`);
  }
  await click("[data-testid='tl-create-prio-opt-P1']");
  ok(document.querySelector("[data-testid='tl-create-prio-btn'] .tlpanel__prio--p1") !== null, "picked P1 renders the same badge on the trigger");

  // ④ 状态三态：恰 3 态（终态不入——non-goals 破坏即红）+ 徽章同源 + locale 文案。
  const statusBtn = document.querySelector("[data-testid='tl-create-status-btn']");
  ok(statusBtn !== null && (statusBtn.querySelector(".tlpanel__status")?.className ?? "").includes("tlpanel__status--pending"), "status trigger defaults to pending badge");
  await click("[data-testid='tl-create-status-btn']");
  const statusOpts = Array.from(document.querySelectorAll("[data-testid^='tl-create-status-opt-']"));
  ok(statusOpts.length === 3, `status menu carries exactly 3 options (got ${statusOpts.length})`);
  ok(!document.querySelector("[data-testid='tl-create-status-opt-done']") &&
     !document.querySelector("[data-testid='tl-create-status-opt-verified']") &&
     !document.querySelector("[data-testid='tl-create-status-opt-cancelled']"), "terminal statuses absent from the create menu (non-goals 破坏即红)");
  for (const [key, label] of [["pending", en["tasklist.status.pending"]], ["in_progress", en["tasklist.status.in_progress"]], ["blocked", en["tasklist.status.blocked"]]] as const) {
    const opt = document.querySelector(`[data-testid='tl-create-status-opt-${key}']`);
    const badge = opt?.querySelector(".tlpanel__status");
    ok(badge != null && badge.className === `tlpanel__status tlpanel__status--${key}`, `status option ${key} badge class matches the list column contract`);
    ok((badge?.textContent ?? "").includes(label as string), `status option ${key} label comes from locale (${label})`);
  }
  await click("[data-testid='tl-create-status-opt-in_progress']");
  ok(document.querySelector("[data-testid='tl-create-status-btn'] .tlpanel__status--in_progress") !== null, "picked in_progress renders on the trigger");

  // 保存路径①：已有域 + in_progress 随 addTask 落库。
  await typeInto("tl-create-f-title", "tl2292 已有域件");
  const submit1 = document.querySelector("[data-testid='tl-create-submit']") as HTMLButtonElement;
  ok(!submit1.disabled, "submit enabled with title+domain+priority");
  await click("[data-testid='tl-create-submit']");
  ok(addCalls.length === 1 &&
     addCalls[0]?.domain === "UI与交互" &&
     addCalls[0]?.priority === "P1" &&
     addCalls[0]?.status === "in_progress",
     "addTask request carries domain+priority+status (伪造本地改态无 addTask 调用即红)");
  ok(!document.querySelector("[data-testid='tl-create-modal']"), "modal closes after success");

  // ── 第2轮：自定义域路径（「自定义…」→ 展开输入 → 落 domain）。──
  await openModal();
  await click("[data-testid='tl-create-domain-btn']");
  await click("[data-testid='tl-create-domain-custom']");
  const customInput = document.querySelector("[data-testid='tl-create-f-domain']") as HTMLInputElement | null;
  ok(customInput !== null, "custom path expands the free-text input");
  await typeInto("tl-create-f-domain", "全新领域");
  await typeInto("tl-create-f-title", "tl2292 自定义域件");
  await click("[data-testid='tl-create-prio-btn']");
  await click("[data-testid='tl-create-prio-opt-P2']");
  await click("[data-testid='tl-create-submit']");
  ok(addCalls.length === 2 && addCalls[1]?.domain === "全新领域" && addCalls[1]?.status === "pending",
     "custom domain saves through addTask (status resets to default pending)");

  // ── 第3轮：必填校验零回归（缺优先级 → submit 置灰）。──
  await openModal();
  await click("[data-testid='tl-create-domain-btn']");
  await click("[data-testid='tl-create-domain-opt'][data-domain='记忆']");
  await typeInto("tl-create-f-title", "缺优先级件");
  const submit3 = document.querySelector("[data-testid='tl-create-submit']") as HTMLButtonElement;
  ok(submit3.disabled, "required-validation regression: submit disabled without priority");
  await act(async () => { root.unmount(); });
  dom.window.close();
}

process.stdout.write(`\ntl2292-create-modal: ${passed} passed, ${failed} failed\n`);
process.exit(failed === 0 ? 0 : 1);
