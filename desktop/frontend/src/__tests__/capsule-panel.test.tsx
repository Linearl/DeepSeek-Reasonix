// Run: tsx src/__tests__/capsule-panel.test.tsx
// Task 447 capsule: composer floating panel — pure helpers (elapsed format,
// job grouping), trigger states, running sections with stop wiring, the
// ended sub-agents directory (ListSubagentsByParent), and the transcript
// detail states (loading/failed via stubbed ReadSubagentSession; the ready
// branch mounts the shared Transcript and is asserted at source level,
// matching the lifecycle-test precedent).
// Task 447c2: the directory's event-driven refresh — a single job finishing
// re-pulls the ended directory while the panel stays open (value-keyed on
// the running identity); closed panels still never poll in the background.

import { JSDOM } from "jsdom";

import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, resolve } from "node:path";
import { LocaleProvider, preloadLocale, tFor } from "../lib/i18n";
import type { BackgroundRuntimeView, ForegroundSubagentView, HistoryMessage, JobView, SubagentArtifactView } from "../lib/types";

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

function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

function section(title: string) {
  process.stdout.write(`\n${title}\n`);
}

const dom = new JSDOM("<!doctype html><html><body></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.SVGElement = dom.window.SVGElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
Object.defineProperty(globalThis.window, "matchMedia", {
  configurable: true,
  value: (query: string) => ({
    matches: false,
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
    addListener: () => {},
    removeListener: () => {},
    dispatchEvent: () => false,
    onchange: null,
  }),
});

// Bridge calls are injected props (same pattern as onCancelJob), so the stubs
// here never load the bridge module graph.
const listCalls: string[] = [];
const readCalls: Array<[string, string]> = [];
let listResult: Promise<SubagentArtifactView[]> = Promise.resolve([]);
let readResult: Promise<unknown> = Promise.resolve([]);
const onListSubagents = (sessionPath: string) => {
  listCalls.push(sessionPath);
  return listResult;
};
const onReadSubagent = (sessionPath: string, ref: string) => {
  readCalls.push([sessionPath, ref]);
  return readResult as Promise<HistoryMessage[]>;
};

const { formatCapsuleElapsed, groupCapsuleJobs, mergeCapsuleWork, splitCapsuleEntries, CapsuleIndicator } = await import("../components/CapsulePanel");

// --- helpers ---

function job(overrides: Partial<JobView> = {}): JobView {
  return {
    id: "bash-1",
    kind: "bash",
    label: "后台拉起 serve (8787)",
    status: "running",
    startedAt: Date.now() - 60_000,
    ...overrides,
  };
}

function runtime(overrides: Partial<BackgroundRuntimeView> = {}): BackgroundRuntimeView {
  return {
    tabId: "tab-detached-1",
    title: "批十二C UI批量三件",
    detached: true,
    running: true,
    pendingPrompt: false,
    jobs: [],
    ...overrides,
  };
}

// 任务 557: one running foreground (synchronous) sub-agent from
// App.RunningSubagents. Own-tab rows arrive with tabId "" (App folds them);
// foreign rows keep their tab id and title.
function subagent(overrides: Partial<ForegroundSubagentView> = {}): ForegroundSubagentView {
  return {
    tabId: "",
    title: "",
    ref: "sa_20261009_090000_000000000_000000000001",
    name: "调研子代理",
    startedAt: Date.now() - 120_000,
    ...overrides,
  };
}

function ended(overrides: Partial<SubagentArtifactView> = {}): SubagentArtifactView {
  return {
    ref: "sa_20261002_100000_000000000_000000000001",
    createdAt: Date.now() - 30_000,
    updatedAt: Date.now() - 20_000,
    status: "completed",
    kind: "task",
    name: "调研子代理",
    model: "test/model",
    parentSession: "capsule-parent",
    hasTranscript: true,
    ...overrides,
  };
}

let activeRoot: Root | null = null;
let activeHost: HTMLElement | null = null;

async function flush(ms = 10) {
  await new Promise((resolve2) => setTimeout(resolve2, ms));
}

async function renderIndicator(props: {
  jobs?: JobView[];
  runtimes?: BackgroundRuntimeView[];
  subagents?: ForegroundSubagentView[];
  onCancelJob?: (jobID: string) => Promise<boolean>;
  onCancelRuntimeJob?: (tabId: string, jobID: string) => Promise<boolean>;
  sessionPath?: string;
  onDeleteSubagent?: (sessionPath: string, ref: string) => Promise<void>;
  onClearEndedSubagents?: (sessionPath: string) => Promise<number>;
}) {
  activeHost = document.createElement("div");
  document.body.appendChild(activeHost);
  activeRoot = createRoot(activeHost);
  await act(async () => {
    activeRoot?.render(
      <LocaleProvider>
        <CapsuleIndicator
          jobs={props.jobs ?? []}
          runtimes={props.runtimes ?? []}
          subagents={props.subagents ?? []}
          onCancelJob={props.onCancelJob}
          onCancelRuntimeJob={props.onCancelRuntimeJob}
          sessionPath={props.sessionPath}
          onListSubagents={onListSubagents}
          onReadSubagent={onReadSubagent}
          onDeleteSubagent={props.onDeleteSubagent}
          onClearEndedSubagents={props.onClearEndedSubagents}
        />
      </LocaleProvider>,
    );
    await flush();
  });
}

async function cleanup() {
  if (activeRoot) {
    await act(async () => activeRoot?.unmount());
  }
  activeHost?.remove();
  activeRoot = null;
  activeHost = null;
}

// rerenderIndicator pushes a new jobs snapshot into the SAME mounted root —
// the way App feeds the panel on controller notice/turn_done events. Used by
// the 447c2 event-driven refresh tests.
async function rerenderIndicator(props: {
  jobs?: JobView[];
  runtimes?: BackgroundRuntimeView[];
  subagents?: ForegroundSubagentView[];
  sessionPath?: string;
}) {
  await act(async () => {
    activeRoot?.render(
      <LocaleProvider>
        <CapsuleIndicator
          jobs={props.jobs ?? []}
          runtimes={props.runtimes ?? []}
          subagents={props.subagents ?? []}
          sessionPath={props.sessionPath}
          onListSubagents={onListSubagents}
          onReadSubagent={onReadSubagent}
        />
      </LocaleProvider>,
    );
    await flush();
  });
}

function triggerButton(): HTMLButtonElement {
  const button = document.querySelector<HTMLButtonElement>(".capsule__trigger");
  if (!button) throw new Error("missing capsule trigger");
  return button;
}

// expandEnded clicks the ended-directory collapse toggle (task 558: the
// directory defaults to collapsed, so any row-level assertion opts in first).
async function expandEnded(waitMs = 10) {
  const toggle = document.querySelector<HTMLButtonElement>(".capsule-panel__ended-toggle");
  if (!toggle) throw new Error("missing ended toggle");
  await act(async () => {
    toggle.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush(waitMs);
  });
}

// clickConfirm clicks an in-place confirm button twice (arm, then confirm) —
// the InlineConfirmButton contract.
async function clickConfirm(button: HTMLButtonElement | null, waitMs = 10) {
  if (!button) throw new Error("missing confirm button");
  for (let i = 0; i < 2; i += 1) {
    await act(async () => {
      button.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
      await flush(waitMs);
    });
  }
}

async function clickTrigger(waitMs = 10) {
  await act(async () => {
    triggerButton().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush(waitMs);
  });
}

// 任务1033: React 的 onMouseEnter 委托自 mouseover（relatedTarget=null 表示
// 指针自元素外进入）——与 tooltip-wrap-command 测试同一 dispatch 口径。
function hoverTrigger(el: Element) {
  el.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true, relatedTarget: null }));
}

// --- pure: formatCapsuleElapsed ---

section("formatCapsuleElapsed");
const t0 = 1_700_000_000_000;
const tEn = tFor("en");
await preloadLocale("zh");
const tZh = tFor("zh");
eq(formatCapsuleElapsed(t0, t0, tEn), "0s", "刚启动显示 0s");
eq(formatCapsuleElapsed(t0, t0 + 59_000, tEn), "59s", "59s 保持秒格式");
eq(formatCapsuleElapsed(t0, t0 + 60_000, tEn), "1m 0s", "60s 进位为 1m 0s（统一 durationFormat）");
eq(formatCapsuleElapsed(t0, t0 + 95 * 60_000 + 14_000, tEn), "1h 35m 14s", "95m14s 进位为 1h 35m 14s（统一 durationFormat）");
eq(formatCapsuleElapsed(t0 + 5_000, t0, tEn), "0s", "时钟偏差钳制为 0s");
eq(formatCapsuleElapsed(t0, t0 + 65_000, tZh), "1分5秒", "zh 65s 走三语时长（零裸英文）");
eq(formatCapsuleElapsed(t0, t0 + 95 * 60_000 + 14_000, tZh), "1小时35分14秒", "zh 95m14s 走三语时长");

// --- pure: groupCapsuleJobs ---

section("groupCapsuleJobs");
{
  const jobs = [
    job({ id: "task-2", kind: "task", label: "调研" }),
    job({ id: "bash-1", kind: "bash", label: "serve" }),
    job({ id: "fleet-3", kind: "fleet", label: "fleet(3)" }),
    job({ id: "bash-2", kind: "bash", label: "build" }),
  ];
  const groups = groupCapsuleJobs(jobs);
  eq(groups.agents.length, 2, "task/fleet 归智能体组");
  eq(groups.commands.length, 2, "bash 归命令组");
  ok(groups.agents.every((item) => item.kind !== "bash") && groups.commands.every((item) => item.kind === "bash"), "两组互不混 kind");
  eq(groupCapsuleJobs([]).agents.length + groupCapsuleJobs([]).commands.length, 0, "空输入两组皆空");
}

// --- pure: mergeCapsuleWork / splitCapsuleEntries（任务 440 跨 tab 合并） ---

section("mergeCapsuleWork：跨 tab 合并去重 + 当前会话优先");
{
  const activeJobs = [
    job({ id: "bash-active", kind: "bash", label: "当前会话 serve" }),
    job({ id: "task-shared", kind: "task", label: "同源重复" }),
  ];
  const runtimes = [
    runtime({ tabId: "tab-a", title: "批十二C UI批量三件", jobs: [job({ id: "task-shared", kind: "task", label: "同源重复" }), job({ id: "task-a", kind: "task", label: "跨 tab 子代理" })] }),
    runtime({ tabId: "tab-b", title: "", jobs: [job({ id: "bash-b", kind: "bash", label: "分离会话命令" })] }),
  ];
  const merged = mergeCapsuleWork(activeJobs, runtimes, "未知任务");
  eq(merged.length, 4, "同 id 去重后共 4 条（2 当前 + 2 跨 tab）");
  ok(merged[0].tabId === "" && merged[0].job.id === "bash-active", "当前会话条目排最前（tabId 空标记）");
  ok(merged.some((entry) => entry.tabId === "" && entry.job.id === "task-shared"), "同源重复 job 以当前会话条目为准（App 已过滤 active tab 的 runtime，此处为防御性去重）");
  eq(merged.filter((entry) => entry.job.id === "task-shared").length, 1, "重复 id 只出现一次");
  const unlabeled = merged.find((entry) => entry.tabId === "tab-b");
  eq(unlabeled?.origin, "未知任务", "无标题 runtime 回退到未知任务文案");
  const split = splitCapsuleEntries(merged);
  eq(split.commands.length, 2, "bash 条目归命令节");
  eq(split.agents.length, 2, "task 条目归智能体节");
  eq(mergeCapsuleWork([], [], "x").length, 0, "空输入合并为空");
}

// --- pure: 任务 557 前台同步子代理第三路合并 ---

section("mergeCapsuleWork：前台子代理并入运行列表（557 第三路数据源）");
{
  const activeJobs = [job({ id: "bash-active", kind: "bash", label: "当前会话 serve" })];
  const runtimes = [runtime({ tabId: "tab-a", title: "别的会话", jobs: [job({ id: "task-a", kind: "task" })] })];
  const subs = [
    subagent({ ref: "sa_own", name: "调研子代理" }),
    subagent({ tabId: "tab-x", title: "邻居会话", ref: "sa_foreign", name: "" }),
  ];
  const merged = mergeCapsuleWork(activeJobs, runtimes, "未知任务", subs);
  eq(merged.length, 4, "前台子代理条目并入且不挤掉 job 条目");
  const own = merged.find((entry) => entry.job.id === "sa_own");
  ok(own !== undefined && own.tabId === "" && own.origin === "", "自身子代理行 tabId 空、无来源标签");
  eq(own?.job.kind, "subagent", "子代理行 kind 为 subagent（tl1209 起据此走单子代理终止链）");
  eq(own?.job.label, "调研子代理", "行标题取子代理名");
  eq(own?.job.startedAt, subs[0].startedAt, "行起始时间来自生命周期 StartUnixMs");
  const foreign = merged.find((entry) => entry.job.id === "sa_foreign");
  ok((foreign?.origin ?? "").includes("邻居会话"), "外 tab 子代理行显示来源标题");
  eq(foreign?.job.label, "sa_foreign", "无名子代理行回退为 ref");
  const split = splitCapsuleEntries(merged);
  eq(split.agents.length, 3, "子代理行归智能体节（非 bash）");
  eq(mergeCapsuleWork([], [], "x", [subagent()]).length, 1, "仅子代理时也有条目");
}

section("mergeCapsuleWork：tl1209 派单描述优先于 profile 名（ask 派十个也能分清）");
{
  const subs = [
    subagent({ ref: "sa_d1", name: "ask", description: "核对凭据文件的读取链" }),
    subagent({ ref: "sa_d2", name: "ask", description: "" }),
  ];
  const merged = mergeCapsuleWork([], [], "未知任务", subs);
  const d1 = merged.find((entry) => entry.job.id === "sa_d1");
  eq(d1?.job.label, "核对凭据文件的读取链", "有派单描述时行标题取描述");
  const d2 = merged.find((entry) => entry.job.id === "sa_d2");
  eq(d2?.job.label, "ask", "无描述回退 profile 名（再回退 ref），不渲染裸空");
}

section("mergeCapsuleWork：子代理 ref 与 job id 相撞时防御性去重（557 双源断言前端侧）");
{
  // 后端按构造互斥（Background 位），此前端去重是把不变量当作承重墙：
  // 万一同一标识从两路到来，徽标也不虚高。
  const jobs = [job({ id: "sa_dup", kind: "task", label: "同标识 job" })];
  const merged = mergeCapsuleWork(jobs, [], "未知任务", [subagent({ ref: "sa_dup" })]);
  eq(merged.length, 1, "同标识只保留先到的 job 行");
  eq(merged[0].job.kind, "task", "保留的是 job 行");
}

// --- component ---

section("空态：用户点开空面板保持打开并显示空态（任务 440 ③）");
{
  let resolveList: (views: SubagentArtifactView[]) => void = () => {};
  listResult = new Promise((res) => { resolveList = res; });
  await renderIndicator({ jobs: [], sessionPath: "s.jsonl" });
  const trigger = triggerButton();
  ok(trigger.classList.contains("capsule__trigger--idle"), "无任务时入口灰显");
  ok(trigger.querySelector(".capsule__badge") === null, "无任务且目录未加载时无徽标");
  ok(document.querySelector(".capsule-panel") === null, "初始不渲染面板");
  await clickTrigger();
  ok(document.querySelector(".capsule-panel") !== null, "打开后渲染面板");
  await act(async () => {
    resolveList([]);
    await flush(300);
  });
  const panel = document.querySelector(".capsule-panel");
  ok(panel !== null, "用户明确点开的空面板保持打开（不自动收起）");
  ok(document.querySelector("[data-capsule-empty]") !== null, "面板显示空态文案");
  await clickTrigger(220);
  await act(async () => {
    await flush(200);
  });
  ok(document.querySelector(".capsule-panel") === null, "用户再次点击可关闭空面板");
  await cleanup();
}

section("排空自动收起：打开时有内容、全部结束且目录为空才自动关（保留 447 防噪音）");
{
  listCalls.length = 0;
  const jobsStart = [job({ id: "task-drain", kind: "task", label: "即将结束" })];
  listResult = Promise.resolve([]);
  await renderIndicator({ jobs: jobsStart, sessionPath: "s.jsonl" });
  await clickTrigger(30);
  ok(document.querySelector(".capsule-panel") !== null, "面板已打开且有运行条目");
  await rerenderIndicator({ jobs: [], runtimes: [], sessionPath: "s.jsonl" });
  await act(async () => {
    await flush(300); // drain auto-close fires; popover enters its 140ms closing phase
  });
  await act(async () => {
    await flush(200);
  });
  ok(document.querySelector(".capsule-panel") === null, "内容排空且目录为空时面板自动收起");
  await cleanup();
}

section("全部运行面：跨 tab/分离会话条目入列 + 徽标计数 + 来源标签");
{
  listResult = Promise.resolve([]);
  const activeJobs = [job({ id: "bash-active", kind: "bash", label: "当前会话 serve" })];
  const runtimes = [
    runtime({ tabId: "tab-a", title: "批十二C UI批量三件", jobs: [job({ id: "task-a", kind: "task", label: "跨 tab 子代理", startedAt: Date.now() - 95 * 60_000 })] }),
    runtime({ tabId: "tab-b", title: "", jobs: [job({ id: "bash-b", kind: "bash", label: "分离会话命令" })] }),
  ];
  await renderIndicator({ jobs: activeJobs, runtimes, sessionPath: "s.jsonl" });
  const trigger = triggerButton();
  ok(trigger.classList.contains("capsule__trigger--active"), "任一来源有任务时入口高亮");
  eq(trigger.querySelector(".capsule__badge")?.textContent, "3", "徽标计数含跨 tab 条目（1 当前 + 2 跨 tab）");
  await clickTrigger(30);
  eq(document.querySelectorAll(".capsule-panel__row").length, 3, "面板列出全部来源的运行条目");
  const crossRow = document.querySelector('[data-capsule-job-id="task-a"]');
  ok(crossRow !== null, "跨 tab 条目渲染");
  eq(crossRow?.getAttribute("data-capsule-job-tab"), "tab-a", "跨 tab 条目带来源 tab 标记");
  ok((crossRow?.querySelector(".capsule-panel__origin")?.textContent ?? "").includes("批十二C UI批量三件"), "跨 tab 条目显示来源标题");
  const currentRow = document.querySelector('[data-capsule-job-id="bash-active"]');
  eq(currentRow?.querySelector(".capsule-panel__origin"), null, "当前会话条目无来源标签");
  const unknownRow = document.querySelector('[data-capsule-job-id="bash-b"]');
  ok((unknownRow?.querySelector(".capsule-panel__origin")?.textContent ?? "").length > 0, "无标题来源回退为未知任务文案");
  await cleanup();
}

section("跨 tab 停止路由：按来源走 onCancelRuntimeJob(tabId, jobId)");
{
  const cancelledActive: string[] = [];
  const cancelledRuntime: Array<[string, string]> = [];
  let releaseRuntime: (() => void) | null = null;
  const runtimes = [
    runtime({ tabId: "tab-a", title: "批十二C UI批量三件", jobs: [job({ id: "task-a", kind: "task", label: "跨 tab 子代理" })] }),
  ];
  listResult = Promise.resolve([]);
  await renderIndicator({
    jobs: [job({ id: "bash-active", kind: "bash", label: "当前会话 serve" })],
    runtimes,
    onCancelJob: (id) => new Promise<boolean>((resolve) => { cancelledActive.push(id); resolve(true); }),
    onCancelRuntimeJob: (tabId, id) => new Promise<boolean>((resolve) => { cancelledRuntime.push([tabId, id]); releaseRuntime = () => resolve(true); }),
    sessionPath: "s.jsonl",
  });
  await clickTrigger();
  const crossStop = document.querySelector<HTMLButtonElement>('[data-capsule-job-id="task-a"] .capsule-panel__stop');
  const activeStop = document.querySelector<HTMLButtonElement>('[data-capsule-job-id="bash-active"] .capsule-panel__stop');
  await act(async () => {
    crossStop?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(cancelledRuntime.length, 1, "跨 tab 停止走 per-tab 链");
  eq(cancelledRuntime[0]?.[0], "tab-a", "per-tab 停止携带来源 tabId");
  eq(cancelledRuntime[0]?.[1], "task-a", "per-tab 停止携带 job id");
  eq(crossStop?.disabled, true, "停止中按钮禁用防重复");
  eq(cancelledActive.length, 0, "跨 tab 停止不误触 active 链");
  await act(async () => {
    releaseRuntime?.();
    await flush();
  });
  await act(async () => {
    activeStop?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  eq(cancelledActive.length, 1, "当前会话条目仍走 onCancelJob 链");
  eq(cancelledActive[0], "bash-active", "active 停止携带本tab job id");
  await cleanup();
}

section("未接 per-tab 停止链时：跨 tab 条目不渲染说谎的停止按钮");
{
  listResult = Promise.resolve([]);
  await renderIndicator({
    jobs: [job({ id: "bash-active", kind: "bash", label: "当前会话 serve" })],
    runtimes: [runtime({ tabId: "tab-a", title: "别的会话", jobs: [job({ id: "task-a", kind: "task" })] })],
    onCancelJob: () => Promise.resolve(true),
    sessionPath: "s.jsonl",
  });
  await clickTrigger();
  eq(document.querySelector('[data-capsule-job-id="task-a"] .capsule-panel__stop'), null, "无 per-tab 链的跨 tab 行无停止按钮（不渲染无效按钮）");
  ok(document.querySelector('[data-capsule-job-id="bash-active"] .capsule-panel__stop') !== null, "当前会话行停止按钮不受影响");
  await cleanup();
}

section("任务 557：前台同步子代理入徽标计数、可展开看到条目、无说谎停止按钮");
{
  listResult = Promise.resolve([]);
  const runningSub = subagent({ ref: "sa_live", name: "调研子代理", startedAt: Date.now() - 60_000 });
  await renderIndicator({ jobs: [], subagents: [runningSub], sessionPath: "s.jsonl" });
  const trigger = triggerButton();
  ok(trigger.classList.contains("capsule__trigger--active"), "前台子代理运行时入口高亮（截图缺口：此前计数恒 0）");
  eq(trigger.querySelector(".capsule__badge")?.textContent, "1", "前台子代理计徽标（≥1）");
  await clickTrigger(30);
  const row = document.querySelector('[data-capsule-job-id="sa_live"]');
  ok(row !== null, "展开可见前台子代理条目");
  eq(row?.getAttribute("data-capsule-job-kind"), "subagent", "条目标记为 subagent 种类");
  ok((row?.textContent ?? "").includes("调研子代理"), "条目显示子代理名");
  eq(row?.querySelector(".capsule-panel__stop"), null, "前台子代理无独立停止按钮（随父 turn 结束，不渲染无效按钮）");
  eq(row?.querySelector(".capsule-panel__origin"), null, "自身条目无来源标签");
  await cleanup();
}

section("任务 557：外 tab 前台子代理带来源标题；多路并发计数 = 实际运行数");
{
  listResult = Promise.resolve([]);
  const subs = [
    subagent({ ref: "sa_1", name: "调研一" }),
    subagent({ ref: "sa_2", name: "调研二" }),
    subagent({ tabId: "tab-other", title: "邻居会话", ref: "sa_3", name: "调研三" }),
  ];
  await renderIndicator({ jobs: [job({ id: "bash-active", kind: "bash", label: "serve" })], subagents: subs, sessionPath: "s.jsonl" });
  eq(triggerButton().querySelector(".capsule__badge")?.textContent, "4", "1 命令 + 3 前台子代理 = 4（fleet/parallel_tasks 口径）");
  await clickTrigger(30);
  eq(document.querySelectorAll('[data-capsule-job-kind="subagent"]').length, 3, "三个并发前台子代理各一行");
  const foreignRow = document.querySelector('[data-capsule-job-id="sa_3"]');
  ok((foreignRow?.querySelector(".capsule-panel__origin")?.textContent ?? "").includes("邻居会话"), "外 tab 子代理行显示来源标题");
  await cleanup();
}

section("任务 557：结束后计数及时归零（轮询快照驱动，不悬挂）");
{
  listResult = Promise.resolve([]);
  const runningSub = subagent({ ref: "sa_live", name: "调研子代理" });
  await renderIndicator({ jobs: [], subagents: [runningSub], sessionPath: "s.jsonl" });
  eq(triggerButton().querySelector(".capsule__badge")?.textContent, "1", "运行中计 1");
  await clickTrigger(30);
  ok(document.querySelector('[data-capsule-job-id="sa_live"]') !== null, "面板可见运行条目");
  // 模拟一次 1s 轮询：后端生命周期终态/TurnDone 清零后，RunningSubagents 返回空。
  await rerenderIndicator({ jobs: [], subagents: [], sessionPath: "s.jsonl" });
  eq(triggerButton().querySelector(".capsule__badge"), null, "结束后徽标消失（归零，不悬挂）");
  ok(triggerButton().classList.contains("capsule__trigger--idle"), "入口回到灰显");
  await cleanup();
}

section("运行区空态行：目录有条目但无运行任务时明确显示空态（任务 440 ③）");
{
  listResult = Promise.resolve([ended({ ref: "sa_only", name: "已结束件" })]);
  await renderIndicator({ jobs: [], sessionPath: "s.jsonl" });
  await clickTrigger(30);
  ok(document.querySelector("[data-capsule-running-empty]") !== null, "无运行任务时运行区显示空态行");
  ok(document.querySelector('[data-capsule-group="ended"]') !== null, "已结束目录同时可见");
  await cleanup();
}

section("运行分组与停止接线");
{
  const cancelled: string[] = [];
  let releaseCancel: (() => void) | null = null;
  const jobs = [
    job({ id: "task-2", kind: "task", label: "批十二C UI批量三件", startedAt: Date.now() - 5_000 }),
    job({ id: "bash-1", kind: "bash", label: "后台拉起 serve (8787)", startedAt: Date.now() - 61_000 }),
  ];
  listResult = Promise.resolve([]);
  await renderIndicator({
    jobs,
    onCancelJob: (id) => new Promise<boolean>((resolve) => { cancelled.push(id); releaseCancel = () => resolve(true); }),
    sessionPath: "s.jsonl",
  });
  const trigger = triggerButton();
  ok(trigger.classList.contains("capsule__trigger--active"), "有任务时入口高亮");
  eq(trigger.querySelector(".capsule__badge")?.textContent, "2", "徽标计数为运行任务总数");
  await clickTrigger();
  ok(document.querySelector('[data-capsule-group="agent"]') !== null, "智能体节渲染");
  ok(document.querySelector('[data-capsule-group="terminal"]') !== null, "命令节渲染");
  eq(document.querySelectorAll(".capsule-panel__stop").length, 2, "每行都有停止按钮");
  const stopButton = document.querySelector<HTMLButtonElement>('[data-capsule-job-id="task-2"] .capsule-panel__stop');
  await act(async () => {
    stopButton?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  ok(cancelled.includes("task-2"), "停止按钮走 onCancelJob 链");
  eq(stopButton?.disabled, true, "停止中按钮禁用防重复");
  await act(async () => {
    releaseCancel?.();
    await flush();
  });
  await cleanup();
}

section("时长实时跳动：面板打开且运行中每秒刷新（任务 440 ①）");
{
  // Same clock-capture pattern as tool-card-running-elapsed: the panel ticks
  // through window.setInterval; capturing the callbacks lets the test advance
  // the clock without waiting real seconds.
  listResult = Promise.resolve([]);
  const realNow = Date.now;
  const BASE = realNow();
  const realSetInterval = window.setInterval.bind(window);
  const realClearInterval = window.clearInterval.bind(window);
  const intervals = new Map<number, () => void>();
  let nextIntervalId = 1;
  window.setInterval = ((handler: TimerHandler) => {
    const id = nextIntervalId++;
    if (typeof handler === "function") intervals.set(id, handler as () => void);
    return id;
  }) as typeof window.setInterval;
  window.clearInterval = ((id?: number) => {
    if (id !== undefined) intervals.delete(id);
  }) as typeof window.clearInterval;
  try {
    Date.now = () => BASE + 2_000;
    await renderIndicator({
      jobs: [job({ id: "bash-tick", kind: "bash", label: "后台拉起 serve (8787)", startedAt: BASE - 62_000 })],
      sessionPath: "s.jsonl",
    });
    await clickTrigger(30);
    eq(intervals.size, 1, "面板打开且有运行任务时恰好注册一个秒级刷新定时器");
    const elapsed = () => document.querySelector('[data-capsule-job-id="bash-tick"] .capsule-panel__elapsed')?.getAttribute("data-elapsed") ?? "";
    const started = BASE - 62_000;
    eq(elapsed(), formatCapsuleElapsed(started, BASE + 2_000), "打开时刻显示已运行时长（62s 命令 + 2s 打开基准）");
    Date.now = () => BASE + 5_000;
    await act(async () => {
      for (const fire of [...intervals.values()]) fire();
      await flush();
    });
    eq(elapsed(), formatCapsuleElapsed(started, BASE + 5_000), "定时器触发后时长标签实时跳动（+3s）");
    Date.now = () => BASE + 8_000;
    await act(async () => {
      for (const fire of [...intervals.values()]) fire();
      await flush();
    });
    eq(elapsed(), formatCapsuleElapsed(started, BASE + 8_000), "时长标签随秒级定时器持续推进（再 +3s）");
    await clickTrigger(300);
    eq(intervals.size, 0, "面板关闭时清理秒级刷新定时器");
  } finally {
    await cleanup();
    window.setInterval = realSetInterval;
    window.clearInterval = realClearInterval;
    Date.now = realNow;
  }
}

section("已结束子代理目录：过滤运行中、缺失转录禁点");
{
  listCalls.length = 0;
  readCalls.length = 0;
  const views = [
    ended({ ref: "sa_1", name: "已完成", status: "completed" }),
    ended({ ref: "sa_2", name: "失败件", status: "failed", outcome: "partial" }),
    ended({ ref: "sa_3", name: "仍在跑", status: "running" }),
    ended({ ref: "sa_4", name: "缺转录", status: "completed", hasTranscript: false }),
  ];
  listResult = Promise.resolve(views);
  await renderIndicator({ jobs: [], sessionPath: "capsule-parent.jsonl" });
  const trigger = triggerButton();
  eq(trigger.querySelector(".capsule__badge"), null, "目录只在打开后加载，未开无徽标");
  await clickTrigger(30);
  ok(document.querySelector('[data-capsule-group="ended"]') !== null, "已结束节渲染");
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 0, "任务 558：已结束目录默认折叠，行不渲染");
  await expandEnded();
  const rows = document.querySelectorAll("[data-capsule-ended-id]");
  eq(rows.length, 3, "目录只列非 running 条目");
  const missing = document.querySelector<HTMLButtonElement>('[data-capsule-ended-id="sa_4"] .capsule-panel__row-main');
  eq(missing?.disabled, true, "缺转录条目禁用不可点");
  eq(document.querySelector('[data-capsule-ended-id="sa_4"]')?.getAttribute("data-capsule-ended-openable"), "false", "缺转录条目标记 openable=false");
  eq(document.querySelector('[data-capsule-ended-id="sa_1"]')?.getAttribute("data-capsule-ended-status"), "completed", "条目带状态标记");
  ok(listCalls.length > 0, "目录查询已发起");
  eq(listCalls[0], "capsule-parent.jsonl", "目录查询携带会话路径");
  await clickTrigger(220);
  await act(async () => {
    await flush(200);
  });
  eq(triggerButton().querySelector(".capsule__badge"), null, "开合一次后空闲（无运行任务）无徽标：已结束数不回填徽标（任务 497）");
  await cleanup();
}

section("目录事件驱动刷新：面板常开期间单个任务结束即重拉（447c2）");
{
  listCalls.length = 0;
  readCalls.length = 0;
  const jobsTwo = [
    job({ id: "task-2", kind: "task", label: "调研" }),
    job({ id: "bash-1", kind: "bash", label: "serve" }),
  ];
  listResult = Promise.resolve([ended({ ref: "sa_old", name: "旧条目" })]);
  await renderIndicator({ jobs: jobsTwo, sessionPath: "s.jsonl" });
  await clickTrigger(30);
  await expandEnded();
  const callsAfterOpen = listCalls.length;
  ok(callsAfterOpen > 0, "打开时目录已拉取");
  ok(document.querySelector('[data-capsule-ended-id="sa_old"]') !== null, "既有条目在目录中");
  // 部分排空：一个子代理任务结束（快照 2→1），面板保持打开。
  // 完成事件会把 jobs 快照换成新数组——目录应当随之重拉。
  listResult = Promise.resolve([
    ended({ ref: "sa_old", name: "旧条目" }),
    ended({ ref: "sa_new", name: "新条目" }),
  ]);
  await rerenderIndicator({ jobs: [jobsTwo[1]], sessionPath: "s.jsonl" });
  eq(listCalls.length, callsAfterOpen + 1, "单个任务结束后目录自动重拉（无需重开面板）");
  ok(document.querySelector('[data-capsule-ended-id="sa_new"]') !== null, "新结束的子代理即时进入目录");
  ok(document.querySelector('[data-capsule-ended-id="sa_old"]') !== null, "既有条目保持");
  // 值等价快照（新数组、同 id 集）不触发重拉：防控制器同集重渲染造成抖动。
  await rerenderIndicator({ jobs: [{ ...jobsTwo[1] }], sessionPath: "s.jsonl" });
  eq(listCalls.length, callsAfterOpen + 1, "值等价快照（新数组同 id）不触发重拉");
  await cleanup();
}

section("面板关闭时不做后台目录轮询（一期口径保持，447c2 不越界）");
{
  listCalls.length = 0;
  listResult = Promise.resolve([ended({ ref: "sa_idle", name: "空闲件" })]);
  await renderIndicator({ jobs: [], sessionPath: "s.jsonl" });
  await clickTrigger(30);
  ok(document.querySelector(".capsule-panel") !== null, "面板已打开");
  const callsOpen = listCalls.length;
  ok(callsOpen > 0, "打开期间目录已拉取");
  await clickTrigger(220); // 用户关闭面板
  await act(async () => {
    await flush(200); // closing phase elapses; the portal unmounts
  });
  ok(document.querySelector(".capsule-panel") === null, "面板已关闭");
  const callsClosed = listCalls.length;
  await rerenderIndicator({ jobs: [job({ id: "task-9", kind: "task" })], sessionPath: "s.jsonl" });
  eq(listCalls.length, callsClosed, "关闭期间 jobs 变化不触发目录拉取（不后台轮询）");
  await cleanup();
}

section("任务 497：徽标只计运行中（混合态计数正确 + 全部结束归零）");
{
  listCalls.length = 0;
  const jobsMixed = [
    job({ id: "task-r1", kind: "task", label: "运行中调研" }),
    job({ id: "bash-r1", kind: "bash", label: "运行中命令" }),
  ];
  listResult = Promise.resolve([
    ended({ ref: "sa_e1", name: "已完成件", status: "completed" }),
    ended({ ref: "sa_e2", name: "失败件", status: "failed" }),
    ended({ ref: "sa_e3", name: "中断件", status: "interrupted" }),
  ]);
  await renderIndicator({ jobs: jobsMixed, sessionPath: "s.jsonl" });
  const badge = triggerButton().querySelector(".capsule__badge");
  eq(badge?.textContent, "2", "混合态徽标只计运行中（2 运行 + 3 已结束 → 2）");
  eq(badge?.getAttribute("data-capsule-badge"), "running", "徽标只呈现 running 态（ended 态已移除）");
  await clickTrigger(30);
  const endedTitle = document.querySelector('[data-capsule-group="ended"] .capsule-panel__group-title')?.textContent ?? "";
  ok(endedTitle.includes("3"), "面板内已结束节标题仍如实计已结束数（3）");
  // 全部结束：运行快照排空，3 条进已结束目录；徽标必须归零消失，不回填已结束数。
  await rerenderIndicator({ jobs: [], sessionPath: "s.jsonl" });
  await act(async () => {
    await flush(300); // directory re-pull settles while the panel stays open
  });
  await clickTrigger(220); // 用户关闭面板
  await act(async () => {
    await flush(200);
  });
  eq(triggerButton().querySelector(".capsule__badge"), null, "全部结束归零：无运行任务即无徽标");
  await cleanup();
}

section("子代理历史：加载态与失败态");
{
  listCalls.length = 0;
  readCalls.length = 0;
  let rejectRead: ((reason: unknown) => void) | null = null;
  listResult = Promise.resolve([ended({ ref: "sa_load", name: "历史件" })]);
  readResult = new Promise((_resolve, reject) => { rejectRead = reject; });
  await renderIndicator({ jobs: [], sessionPath: "capsule-parent.jsonl" });
  await clickTrigger();
  await expandEnded();
  const row = document.querySelector<HTMLButtonElement>('[data-capsule-ended-id="sa_load"] .capsule-panel__row-main');
  await act(async () => {
    row?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  const history = document.querySelector("[data-capsule-history]");
  eq(history?.getAttribute("data-capsule-history"), "sa_load", "详情容器带 ref 标记");
  eq(history?.getAttribute("data-capsule-history-state"), "loading", "点击后先进入加载态");
  eq(readCalls[readCalls.length - 1]?.[0], "capsule-parent.jsonl", "读取调用携带会话路径");
  eq(readCalls[readCalls.length - 1]?.[1], "sa_load", "读取调用携带子代理 ref");
  ok(document.querySelector(".capsule-panel--detail") !== null, "详情态面板加宽类生效");
  await act(async () => {
    rejectRead?.(new Error("boom"));
    await flush();
  });
  eq(document.querySelector("[data-capsule-history]")?.getAttribute("data-capsule-history-state"), "failed", "读取失败进入失败态");
  ok((document.querySelector(".capsule-panel__history-empty")?.textContent ?? "").length > 0, "失败态有用户可读文案");
  const back = document.querySelector<HTMLButtonElement>(".capsule-panel__back");
  await act(async () => {
    back?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  ok(document.querySelector("[data-capsule-history]") === null, "返回按钮退出详情视图");
  ok(document.querySelector('[data-capsule-ended-id="sa_load"]') !== null, "返回后目录仍在");
  await cleanup();
}

section("任务 558 折叠规则：已结束默认折叠（failed/interrupted 同口径）、运行中始终展开、会话内记住");
{
  listCalls.length = 0;
  const views = [
    ended({ ref: "sa_c1", name: "完成件", status: "completed" }),
    ended({ ref: "sa_c2", name: "失败件", status: "failed" }),
    ended({ ref: "sa_c3", name: "中断件", status: "interrupted" }),
  ];
  listResult = Promise.resolve(views);
  await renderIndicator({ jobs: [job({ id: "task-live", kind: "task", label: "运行中" })], sessionPath: "s.jsonl" });
  await clickTrigger(30);
  const group = document.querySelector('[data-capsule-group="ended"]');
  ok(group !== null, "已结束节头（计数标题）始终可见");
  eq(group?.getAttribute("data-capsule-ended-expanded"), "false", "默认折叠");
  eq(document.querySelector('.capsule-panel__ended-toggle')?.getAttribute("aria-expanded"), "false", "开关 aria-expanded=false");
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 0, "折叠时不渲染行（12 项平铺撑满整屏的反例不再出现）");
  ok(document.querySelector('[data-capsule-job-id="task-live"]') !== null, "运行区不受折叠影响，始终展开");
  // failed / interrupted 与 completed 同口径：折叠态下三者都不可见，展开后一齐出现。
  await expandEnded();
  eq(group?.getAttribute("data-capsule-ended-expanded"), "true", "手动展开生效");
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 3, "展开后 completed/failed/interrupted 全部可见");
  eq(document.querySelector('.capsule-panel__ended-toggle')?.getAttribute("aria-expanded"), "true", "开关 aria-expanded=true");
  await expandEnded();
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 0, "再点收起，行随之隐藏");
  // 会话内记住：展开状态跨面板开合保留（组件常驻，不随面板卸载）。
  await expandEnded();
  await clickTrigger(220); // 关闭面板
  await act(async () => { await flush(200); });
  await clickTrigger(30); // 重新打开
  await act(async () => { await flush(300); });
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 3, "重开面板仍保持展开（会话内记住）");
  await cleanup();
  // 重启语义：重新挂载回到默认折叠（不持久化）。
  listResult = Promise.resolve(views);
  await renderIndicator({ jobs: [], sessionPath: "s.jsonl" });
  await clickTrigger(30);
  await act(async () => { await flush(200); });
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 0, "重新挂载后回到默认折叠（重启回到默认）");
  await cleanup();
}

section("任务 558 单条删除：两段确认 → (sessionPath, ref) → 重拉目录 → 行消失");
{
  listCalls.length = 0;
  readCalls.length = 0;
  const holder: { rows: SubagentArtifactView[] } = {
    rows: [ended({ ref: "sa_d1", name: "待删件" }), ended({ ref: "sa_d2", name: "保留件" })],
  };
  listResult = Promise.resolve(holder.rows);
  const deleted: Array<[string, string]> = [];
  await renderIndicator({
    jobs: [],
    sessionPath: "capsule-parent.jsonl",
    onDeleteSubagent: (sessionPath, ref) => {
      deleted.push([sessionPath, ref]);
      holder.rows = holder.rows.filter((row) => row.ref !== ref);
      // 模拟后端：下一次目录查询反映删除后的状态。
      listResult = Promise.resolve(holder.rows);
      return Promise.resolve();
    },
  });
  await clickTrigger(30);
  await expandEnded();
  const callsBefore = listCalls.length;
  const deleteButton = document.querySelector<HTMLButtonElement>('[data-capsule-ended-id="sa_d1"] .inline-confirm button');
  ok(deleteButton !== null, "每行有删除入口");
  await clickConfirm(deleteButton);
  await act(async () => { await flush(30); });
  eq(deleted.length, 1, "两段确认后删除调用恰好一次");
  eq(deleted[0]?.[0], "capsule-parent.jsonl", "删除调用携带会话路径");
  eq(deleted[0]?.[1], "sa_d1", "删除调用携带目标 ref");
  eq(listCalls.length, callsBefore + 1, "删除成功后目录自动重拉（刷新为真值来源）");
  ok(document.querySelector('[data-capsule-ended-id="sa_d1"]') === null, "已删条目从目录消失");
  ok(document.querySelector('[data-capsule-ended-id="sa_d2"]') !== null, "其余条目保持");
  await cleanup();
}

section("任务 558 单条删除失败：错误行内展示，记录保留");
{
  listCalls.length = 0;
  listResult = Promise.resolve([ended({ ref: "sa_err", name: "删不掉件" })]);
  await renderIndicator({
    jobs: [],
    sessionPath: "s.jsonl",
    onDeleteSubagent: () => Promise.reject(new Error("disk busy")),
  });
  await clickTrigger(30);
  await expandEnded();
  const button = document.querySelector<HTMLButtonElement>('[data-capsule-ended-id="sa_err"] .inline-confirm button');
  await clickConfirm(button);
  await act(async () => { await flush(30); });
  ok(document.querySelector("[data-capsule-record-error]") !== null, "失败显示行内错误");
  ok((document.querySelector("[data-capsule-record-error]")?.textContent ?? "").includes("disk busy"), "错误含后端原因");
  ok(document.querySelector('[data-capsule-ended-id="sa_err"]') !== null, "删除失败的记录保留在目录");
  await cleanup();
}

section("任务 558 查看详情后删除：返回列表再删，记录与文件一并消失");
{
  readCalls.length = 0;
  const holder: { rows: SubagentArtifactView[] } = { rows: [ended({ ref: "sa_open", name: "打开件" })] };
  listResult = Promise.resolve(holder.rows);
  readResult = Promise.resolve([]);
  await renderIndicator({
    jobs: [],
    sessionPath: "s.jsonl",
    onDeleteSubagent: () => {
      holder.rows = [];
      listResult = Promise.resolve(holder.rows);
      return Promise.resolve();
    },
  });
  await clickTrigger(30);
  await expandEnded();
  const rowMain = document.querySelector<HTMLButtonElement>('[data-capsule-ended-id="sa_open"] .capsule-panel__row-main');
  await act(async () => {
    rowMain?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush(30);
  });
  ok(document.querySelector("[data-capsule-history]") !== null, "详情已打开");
  const back = document.querySelector<HTMLButtonElement>(".capsule-panel__back");
  await act(async () => {
    back?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await flush();
  });
  ok(document.querySelector("[data-capsule-history]") === null, "返回退出详情视图");
  const confirmButton = document.querySelector<HTMLButtonElement>('[data-capsule-ended-id="sa_open"] .inline-confirm button');
  await clickConfirm(confirmButton);
  await act(async () => { await flush(30); });
  ok(document.querySelector('[data-capsule-ended-id="sa_open"]') === null, "记录删除后目录清空");
  ok(document.querySelector("[data-capsule-history]") === null, "详情不再显示");
  await cleanup();
}

section("任务 558 清空已结束：调 onClearEndedSubagents(sessionPath)，运行区不受影响");
{
  listCalls.length = 0;
  const holder: { rows: SubagentArtifactView[] } = {
    rows: [
      ended({ ref: "sa_x1", name: "完一件", status: "completed" }),
      ended({ ref: "sa_x2", name: "败一件", status: "failed" }),
      ended({ ref: "sa_x3", name: "断一件", status: "interrupted" }),
    ],
  };
  listResult = Promise.resolve(holder.rows);
  const cleared: string[] = [];
  await renderIndicator({
    jobs: [job({ id: "task-keep", kind: "task", label: "仍在运行" })],
    sessionPath: "s.jsonl",
    onClearEndedSubagents: (sessionPath) => {
      cleared.push(sessionPath);
      holder.rows = [];
      listResult = Promise.resolve(holder.rows);
      return Promise.resolve(holder.rows.length);
    },
  });
  await clickTrigger(30);
  await expandEnded();
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 3, "清空前 3 条已结束可见");
  const callsBefore = listCalls.length;
  const clearButton = document.querySelector<HTMLButtonElement>('.capsule-panel__ended-head .inline-confirm button');
  ok(clearButton !== null, "已结束节头有清空入口");
  await clickConfirm(clearButton);
  await act(async () => { await flush(30); });
  eq(cleared.length, 1, "两段确认后清空调用恰好一次");
  eq(cleared[0], "s.jsonl", "清空调用携带会话路径");
  eq(listCalls.length, callsBefore + 1, "清空成功后目录自动重拉");
  eq(document.querySelectorAll("[data-capsule-ended-id]").length, 0, "已结束目录清空");
  ok(document.querySelector('[data-capsule-job-id="task-keep"]') !== null, "运行中的任务不受清空影响");
  await cleanup();
}

section("任务 558 未接删除链时不渲染说谎的删除/清空入口");
{
  listResult = Promise.resolve([ended({ ref: "sa_nochain", name: "无链件" })]);
  await renderIndicator({ jobs: [], sessionPath: "s.jsonl" });
  await clickTrigger(30);
  await expandEnded();
  eq(document.querySelector(".inline-confirm"), null, "无 onDeleteSubagent 时不渲染删除按钮");
  eq(document.querySelector(".capsule-panel__ended-head .inline-confirm"), null, "无 onClearEndedSubagents 时不渲染清空按钮");
  ok(document.querySelector('[data-capsule-ended-id="sa_nochain"]') !== null, "目录展示不受影响");
  await cleanup();
}

section("详情就绪分支：源级契约断言（Transcript 挂载）");
{
  const here = dirname(fileURLToPath(import.meta.url));
  const source = readFileSync(resolve(here, "../components/CapsulePanel.tsx"), "utf8");
  ok(
    source.includes("<LazyTranscript")
      && source.includes("items={displayDetailItems}")
      && source.includes("live={detailLiveStream}")
      && source.includes("onPrompt={() => {}}")
      && source.includes("questionNavigator={false}")
      && source.includes("rewindDisabled"),
    "就绪分支以只读参数挂载共享 Transcript（惰性）",
  );
  ok(source.includes('lazy(async () => ({ default: (await import("./Transcript")).Transcript }))'), "Transcript 走惰性导入，不拖入完整转录模块图");
  ok(source.includes('historyMessagesToItems(detail.messages, "capsule")'), "历史消息走既有 historyMessagesToItems 管道");
  ok(source.includes('onReadSubagent(sessionPath ?? "", selected.ref)'), "读取按 (sessionPath, ref) 走注入的 Wails 方法");
  ok(source.includes('view.status !== "running"'), "目录过滤 running 条目");
  ok(source.includes('data-capsule-badge="running"'), "徽标只以 running 态渲染（任务 497）");
  ok(!source.includes("data-capsule-badge={"), "徽标不再按运行/结束二态切换取值");
  // 任务 558 源级契约：折叠默认值、删除经注入的 Wails 方法、成功后重拉。
  ok(source.includes("const [endedExpanded, setEndedExpanded] = useState(false)"), "已结束目录默认折叠（useState(false)）");
  ok(source.includes("onDeleteSubagent(sessionPath ?? \"\", view.ref)"), "单条删除按 (sessionPath, ref) 走注入的 Wails 方法");
  ok(source.includes("onClearEndedSubagents(sessionPath ?? \"\")"), "清空已结束走注入的 Wails 方法");
  ok(source.includes("setListNonce((n) => n + 1)"), "删除/清空成功后经 nonce 触发目录重拉");
  ok(source.includes('status !== "running"') || source.includes('view.status !== "running"'), "已结束目录口径排除 running");
}

section("任务 558 限高：列表内部滚动 CSS 契约（空态走 .capsule-panel__empty，无大空块）");
{
  const here = dirname(fileURLToPath(import.meta.url));
  const css = readFileSync(resolve(here, "../styles.css"), "utf8");
  const listBlock = css.match(/\.capsule-panel__list\s*{[^}]*}/);
  ok(listBlock !== null, ".capsule-panel__list 规则存在");
  ok((listBlock?.[0] ?? "").includes("max-height"), "列表限高（超出滚动而非撑满整屏）");
  ok((listBlock?.[0] ?? "").includes("min(46vh"), "限高随视口缩放（约 46% 视口封顶 430px）");
  ok((listBlock?.[0] ?? "").includes("overflow-y: auto"), "超出部分列表内部滚动");
  const source = readFileSync(resolve(here, "../components/CapsulePanel.tsx"), "utf8");
  ok(source.includes('className="capsule-panel__empty"'), "空数据走空态分支，不渲染限高列表（无怪异大空块）");
}

section("tl1209 源级契约：前台子代理行走单子代理终止链（不落 job 取消链）");
{
  const here = dirname(fileURLToPath(import.meta.url));
  const source = readFileSync(resolve(here, "../components/CapsulePanel.tsx"), "utf8");
  // 行为链（渲染+点击+ref 传递）由 subagent-panel-dock 断言闭合（同一 App 注
  // 入桥）；这里锁 capsule 侧的承重契约：subagent kind 的停止绝不 fall through
  // 到 jobs 管理器——取消 job id 什么也停不掉。
  ok(source.includes('if (entry.job.kind === "subagent") {'), "stop() 对子代理行走独立分支");
  ok(source.includes("onCancelSubagent(entry.tabId, entry.job.id)"), "子代理终止按 (tabId, ref) 走注入的单子代理桥");
  ok(source.includes("? Boolean(onCancelSubagent)"), "子代理行停止按钮以桥 prop 存在为渲染前提（无桥逐字节回到 pre-1209）");
}

section("任务1033 hover 全文：bash 行 hover 卡读 job.detail 全文，行内文本保持预览");
{
  listResult = Promise.resolve([]);
  const fullCommand = Array.from({ length: 10 }, () => "npm run build --silent && node scripts/check-bundle-budget.mjs").join(" && ");
  const preview = "npm run build --silent && node scripts/check-b…";
  ok(fullCommand.length >= 500, `fixture 达到 500 字符门槛（${fullCommand.length}）`);
  ok(fullCommand.length > preview.length, "detail 全文长于行内预览（预览不再解释 hover 上限）");
  await renderIndicator({
    jobs: [
      job({ id: "bash-detail", kind: "bash", label: preview, detail: fullCommand }),
      job({ id: "bash-plain", kind: "bash", label: "短命令 echo hi" }),
    ],
    sessionPath: "s.jsonl",
  });
  await clickTrigger(30);
  const detailRow = document.querySelector('[data-capsule-job-id="bash-detail"]');
  ok(detailRow !== null, "带 detail 的 bash 行渲染");
  eq(detailRow?.querySelector(".capsule-panel__copy strong")?.textContent, preview, "行内文本仍是 48 字级预览（显示面不变）");
  const detailTrigger = detailRow?.querySelector(".tooltip-trigger");
  ok(detailTrigger !== null, "行标题包在 tooltip-trigger 里");
  await act(async () => {
    hoverTrigger(detailTrigger!);
    await flush(240);
  });
  let card = document.querySelector('[role="tooltip"]');
  ok(card !== null, "hover 卡渲染（portal 到 body）");
  eq(card?.querySelector(".tooltip__text")?.textContent, fullCommand, "hover 卡展示 detail 全文（500+ 字符完整可读）");
  eq(card?.querySelector(".tooltip__foot"), null, "未超 30 行无截断脚注");
  ok(detailTrigger?.getAttribute("aria-describedby") === card?.id, "aria-describedby 指向卡片（读屏可取全文）");

  // 回退：Go 侧未带 detail 的 job（task 类、tl1033 之前的恢复 meta）hover 退回 label。
  // 先让第一张卡收起（interactive 模式离开触发器有 200ms 宽限），再 hover 下一行。
  await act(async () => {
    detailTrigger!.dispatchEvent(new dom.window.MouseEvent("mouseout", { bubbles: true, relatedTarget: document.body }));
    await flush(300);
  });
  eq(document.querySelector('[role="tooltip"]'), null, "离开触发器后第一张卡收起");
  const plainRow = document.querySelector('[data-capsule-job-id="bash-plain"]');
  const plainTrigger = plainRow?.querySelector(".tooltip-trigger");
  ok(plainTrigger !== null, "无 detail 行同样有 tooltip-trigger");
  await act(async () => {
    hoverTrigger(plainTrigger!);
    await flush(240);
  });
  card = document.querySelector('[role="tooltip"]');
  eq(card?.querySelector(".tooltip__text")?.textContent ?? card?.textContent, "短命令 echo hi", "无 detail 时 hover 回退 label，不落空");
  await cleanup();
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
