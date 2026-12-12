// Run: node scripts/tsx-test.mjs src/__tests__/tl2172-heartbeat-type-priority.test.tsx
//
// tl2172: derived type badge (once / fixed k/N / recurring), task priority
// P0-P3, and the type+priority filters with the four sort modes.
// Contract under test (任务书验收 7 条的前端面):
//   1. 三类类型徽章由现有字段派生（maxRuns 1 / >1 / 0缺省）且正确渲染——破坏即红；
//   2. 历史任务（无 priority）不显示优先级徽章；显式级别渲染并可持久化（重启后仍在）；
//   3. （Go 面）非法优先级写入被拒——见 heartbeat_priority_test.go；
//   4. 类型+优先级筛选 AND 叠加，计数正确，「清除筛选」恢复全量；
//   5. 排序四种模式正确（优先级排序未设级别按 P2）;
//   6/7. 工具与 UI 双侧同步：编辑器保存的 priority 经 mock 后端往返后
//        重载仍在（与 Go 面的 tool/panel 双 face 断言互补）。
//
// R1（20261212 装机反馈，归包150）：徽章 chip 化——
//   R1-a 类型徽章三态三色 + 显式优先级 P0-P3 四色 chip（lab-tier 视觉语言，
//        类名变体 + heartbeat.css 的 color-mix pill 契约双面断言）；
//   R1-b 破坏即红：退化字段（maxRuns 缺失/负值、priority 非法）不炸列表，
//        徽章降级为可读文字标签；
//   回归守卫：徽章不再借用 worktree-node__scope-tag（批1 的纯文字根因）。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import type { HeartbeatTask } from "../custom/features/heartbeat/heartbeat.types";

let passed = 0;
let failed = 0;

function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function flush(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

function button(label: string): HTMLButtonElement | undefined {
  return Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((item) => item.textContent?.trim() === label);
}

class NoopResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
globalThis.HTMLInputElement = dom.window.HTMLInputElement;
globalThis.HTMLTextAreaElement = dom.window.HTMLTextAreaElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.ResizeObserver = NoopResizeObserver as unknown as typeof ResizeObserver;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
// AnchoredPopover reads prefers-reduced-motion at mount; JSDOM has no matchMedia.
const matchMediaStub = (query: string): MediaQueryList => ({
  matches: false,
  media: query,
  onchange: null,
  addListener() {},
  removeListener() {},
  addEventListener() {},
  removeEventListener() {},
  dispatchEvent() { return false; },
} as unknown as MediaQueryList);
(dom.window as unknown as { matchMedia: typeof matchMediaStub }).matchMedia = matchMediaStub;
globalThis.matchMedia = matchMediaStub as unknown as typeof window.matchMedia;

let nextID = 0;
let backendTasks: HeartbeatTask[] = [];
Object.assign(window, {
  go: {
    main: {
      App: {
        async HeartbeatReloadConfig() { return { revision: 1, etag: "test", tasks: backendTasks }; },
        async HeartbeatSaveConfig(update: { tasks?: HeartbeatTask[] }) {
          backendTasks = update.tasks ?? [];
          return { revision: 2, etag: "saved", tasks: backendTasks };
        },
        async HeartbeatTriggerNow() {},
        async HeartbeatGenerateID() { nextID += 1; return `draft-${nextID}`; },
        async ListWorkspaces() { return []; },
        async ListAddressableSessions() { return []; },
        async Settings() { return { providers: [] }; },
      },
    },
  },
});

// react-dom must load AFTER the JSDOM globals exist (see heartbeat-maxruns
// precedent): static imports compute canUseDOM too early for typed input.
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { HeartbeatView, TaskEditor } = await import("../custom/features/heartbeat/HeartbeatPanel");
const { LocaleProvider } = await import("../lib/i18n");
const {
  heartbeatTaskType,
  heartbeatTaskPriority,
  hasExplicitHeartbeatPriority,
  prepareTasksByNextRun,
  sortHeartbeatEntries,
} = await import("../custom/features/heartbeat/heartbeat.presentation");

// ── 纯函数面：类型派生 / 优先级缺省 / 排序四态（验收 5 破坏即红） ──

console.log("\ntl2172 pure: type derivation from existing fields (no new storage)");
ok(heartbeatTaskType({ maxRuns: 1 }) === "once", "maxRuns=1 derives once");
ok(heartbeatTaskType({ maxRuns: 3 }) === "fixed", "maxRuns=3 derives fixed");
ok(heartbeatTaskType({ maxRuns: 0 }) === "recurring", "maxRuns=0 derives recurring");
ok(heartbeatTaskType({}) === "recurring", "no maxRuns derives recurring (the破坏即红 third state)");

console.log("\ntl2172 pure: priority read-side default (empty = P2, only explicit shows a badge)");
ok(heartbeatTaskPriority({ priority: undefined }) === "P2", "absent priority reads P2");
ok(heartbeatTaskPriority({ priority: "" }) === "P2", "empty priority reads P2");
ok(heartbeatTaskPriority({ priority: "P0" }) === "P0", "explicit P0 stays P0");
ok(heartbeatTaskPriority({ priority: "garbage" as string }) === "P2", "invalid local value falls back to P2 (never rendered as truth)");
ok(hasExplicitHeartbeatPriority({ priority: "P3" }) === true, "explicit level is badge-worthy");
ok(hasExplicitHeartbeatPriority({ priority: "" }) === false, "unset level stays badge-less (quiet default view)");

console.log("\ntl2172 pure: four sort modes (priority sorts unset as P2)");
const NOW = 1_000_000_000_000;
const minute = 60_000;
const sortTasks: HeartbeatTask[] = [
  { id: "low", title: "low", prompt: "p", interval: "30m", enabled: true, priority: "P3", lastRunAt: NOW - 10 * minute },
  { id: "mid", title: "mid", prompt: "p", interval: "30m", enabled: true, lastRunAt: NOW - 10 * minute },
  { id: "high", title: "high", prompt: "p", interval: "30m", enabled: true, priority: "P0", lastRunAt: NOW - 10 * minute },
  { id: "p1", title: "p1", prompt: "p", interval: "30m", enabled: true, priority: "P1", lastRunAt: NOW - 10 * minute },
];
const prepared = prepareTasksByNextRun(sortTasks, NOW);
const ids = (entries: { task: HeartbeatTask }[]) => entries.map((entry) => entry.task.id);

ok(JSON.stringify(ids(sortHeartbeatEntries(prepared, "default", NOW))) === JSON.stringify(ids(prepared)), "default keeps the existing order untouched");
ok(JSON.stringify(ids(sortHeartbeatEntries(prepared, "priority", NOW))) === JSON.stringify(["high", "p1", "mid", "low"]), "priority sorts P0→P3 with unset mid at P2");

const runTasks: HeartbeatTask[] = [
  { id: "later", title: "later", prompt: "p", interval: "30m", enabled: true, lastRunAt: NOW - 10 * minute },
  { id: "sooner", title: "sooner", prompt: "p", interval: "30m", enabled: true, lastRunAt: NOW - 28 * minute },
  { id: "paused", title: "paused", prompt: "p", interval: "30m", enabled: false },
];
const runPrepared = prepareTasksByNextRun(runTasks, NOW);
ok(JSON.stringify(ids(sortHeartbeatEntries(runPrepared, "nextRun", NOW))) === JSON.stringify(["sooner", "later", "paused"]), "nextRun sorts near→far with no-next-run last");

const namePrepared = prepareTasksByNextRun([
  { id: "b", title: "banana", prompt: "p", interval: "30m", enabled: true },
  { id: "a", title: "apple", prompt: "p", interval: "30m", enabled: true },
  { id: "c", title: "cherry", prompt: "p", interval: "30m", enabled: true },
], NOW);
ok(JSON.stringify(ids(sortHeartbeatEntries(namePrepared, "name", NOW))) === JSON.stringify(["a", "b", "c"]), "name sorts alphabetically");

// ── DOM 面：面板徽章 / 筛选 AND 叠加 / 计数 / 清除 / 编辑器保存 ──

const rootElement = document.getElementById("root");
if (!rootElement) throw new Error("missing root");
const root = createRoot(rootElement);
const noopDelete = async () => true;

// Panel mounting: HeartbeatView only loads tasks on mount/activation, so a
// change of backendTasks needs a forced remount to exercise the reload path.
let mountKey = 0;
async function mountPanel() {
  mountKey += 1;
  const key = mountKey;
  await act(async () => {
    root.render(<LocaleProvider><div key={key}><HeartbeatView /></div></LocaleProvider>);
    await flush();
    await flush();
  });
}

function renderEditor(task: HeartbeatTask, onSave: (task: HeartbeatTask) => Promise<boolean>, key: string) {
  root.render(
    <LocaleProvider>
      <TaskEditor
        key={key}
        task={task}
        onSave={onSave}
        onDelete={noopDelete}
        onCloseDetail={() => {}}
      />
    </LocaleProvider>,
  );
}

console.log("\ntl2172 editor: priority picker defaults to Default (P2) and saves explicit levels");
const baseTask: HeartbeatTask = {
  id: "prio",
  title: "Prioritized",
  prompt: "Work on the queue",
  interval: "30m",
  enabled: true,
  createdAt: 1,
};
let submitted: HeartbeatTask | null = null;
await act(async () => {
  renderEditor(baseTask, async (task) => { submitted = task; return true; }, "defaults");
  await flush();
});
ok(document.querySelector("[data-testid='heartbeat-priority-option-default']")?.className.includes("set-seg__btn--on") === true, "unset priority selects the Default (P2) segment");
ok(button("Save") == null, "default priority is not dirty");

await act(async () => {
  (document.querySelector<HTMLButtonElement>("[data-testid='heartbeat-priority-option-P1']"))?.click();
  await flush();
});
ok(button("Save") !== null, "choosing P1 makes the editor dirty");
await act(async () => {
  button("Save")?.click();
  await flush();
});
ok((submitted as HeartbeatTask | null)?.priority === "P1", "save persists priority=P1");

console.log("\ntl2172 panel: three derived type badges hit (验收1 破坏即红)");
backendTasks = [
  { ...baseTask, id: "once", title: "Once task", maxRuns: 1 },
  { ...baseTask, id: "fixed", title: "Fixed task", maxRuns: 3, runsUsed: 1 },
  { ...baseTask, id: "cycle", title: "Cycle task" },
];
await mountPanel();
const typeBadges = Array.from(document.querySelectorAll<HTMLElement>("[data-testid='heartbeat-type-badge']"));
ok(typeBadges.length === 3, "all three tasks carry a type badge");
const badgeFor = (id: string) => typeBadges.find((badge) => {
  const row = badge.closest(".worktree-node--task");
  return row?.querySelector("button.automation-task-select")?.textContent?.includes(id === "once" ? "Once task" : id === "fixed" ? "Fixed task" : "Cycle task") ?? false;
});
ok(badgeFor("once")?.getAttribute("data-task-type") === "once", "maxRuns=1 row shows the once badge");
ok(badgeFor("fixed")?.getAttribute("data-task-type") === "fixed" && badgeFor("fixed")?.textContent?.includes("1/3"), "maxRuns=3 row shows the fixed badge with k/N");
ok(badgeFor("cycle")?.getAttribute("data-task-type") === "recurring", "no-maxRuns row shows the recurring badge");

console.log("\ntl2172 R1-a: type chips carry the three color variants (三态三色)");
ok(badgeFor("once")?.className.includes("heartbeat-type-badge--once") === true, "once badge carries the once chip variant");
ok(badgeFor("fixed")?.className.includes("heartbeat-type-badge--fixed") === true, "fixed badge carries the fixed chip variant");
ok(badgeFor("cycle")?.className.includes("heartbeat-type-badge--recurring") === true, "recurring badge carries the recurring chip variant");
ok(typeBadges.every((badge) => !badge.className.includes("worktree-node__scope-tag")), "R1 回归守卫: type badges no longer borrow scope-tag (the meta-row flatten turned them into plain gray text)");

console.log("\ntl2172 panel: priority badge only for explicit levels, persists across reload");
ok(document.querySelectorAll("[data-testid='heartbeat-priority-badge']").length === 0, "unset priorities show no badge");
backendTasks = [{ ...baseTask, id: "hot", title: "Hot task", priority: "P0" }];
await mountPanel();
const p0 = document.querySelector<HTMLElement>("[data-testid='heartbeat-priority-badge']");
ok(p0?.textContent === "P0", "explicit P0 renders its badge after reload (persisted state)");
ok(p0?.className.includes("worktree-node__scope-tag") === false, "R1 回归守卫: priority badge no longer borrows scope-tag");

console.log("\ntl2172 R1-a: explicit P0-P3 each render the matching chip variant (四色命中)");
backendTasks = [
  { ...baseTask, id: "hot", title: "Hot task", priority: "P0" },
  { ...baseTask, id: "warm", title: "Warm task", priority: "P1" },
  { ...baseTask, id: "mild", title: "Mild task", priority: "P2" },
  { ...baseTask, id: "cool", title: "Cool task", priority: "P3" },
];
await mountPanel();
const prioBadges = Array.from(document.querySelectorAll<HTMLElement>("[data-testid='heartbeat-priority-badge']"));
ok(prioBadges.length === 4, "all four explicit levels render a priority badge");
for (const level of ["p0", "p1", "p2", "p3"] as const) {
  const badge = prioBadges.find((item) => item.className.includes(`heartbeat-priority-badge--${level}`));
  ok(badge !== undefined && badge.textContent === level.toUpperCase(), `${level.toUpperCase()} renders the ${level} chip variant with its level text`);
}

console.log("\ntl2172 R1-b: degenerate badge data degrades to a readable label, the list never crashes");
backendTasks = [
  { ...baseTask, id: "deg1", title: "Degraded A", maxRuns: 0, priority: "P9" } as unknown as HeartbeatTask,
  { ...baseTask, id: "deg2", title: "Degraded B", maxRuns: -5 } as unknown as HeartbeatTask,
];
await mountPanel();
ok(document.querySelectorAll(".worktree-node--task").length === 2, "degenerate maxRuns/priority fields do not break the list render");
const degBadges = Array.from(document.querySelectorAll<HTMLElement>("[data-testid='heartbeat-type-badge']"));
ok(degBadges.length === 2 && degBadges.every((badge) => (badge.textContent ?? "").length > 0), "type badges degrade to readable text labels, never empty");
ok(degBadges.every((badge) => badge.getAttribute("data-task-type") === "recurring"), "missing/invalid maxRuns degrades to the recurring derivation (0/缺省 → 周期), never throws");
ok(document.querySelectorAll("[data-testid='heartbeat-priority-badge']").length === 0, "garbage priority (P9) never renders as a badge");

console.log("\ntl2172 R1-a: chip CSS rides the lab-tier visual language (color-mix pill on theme tokens)");
const css = readFileSync(new URL("../custom/features/heartbeat/heartbeat.css", import.meta.url), "utf8");
ok(/\.heartbeat-type-badge,\s*\.heartbeat-priority-badge\s*\{[^}]*border-radius:\s*var\(--radius-pill\)/.test(css), "chip base shares the pill radius with .lab-tier-badge");
ok(/\.heartbeat-type-badge,\s*\.heartbeat-priority-badge\s*\{[^}]*font-weight:\s*700/.test(css), "chip base carries the tier badge weight");
const variantToken = (selector: string, token: string) =>
  new RegExp(selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&") + "\\s*(?:,[^{}]*)?\\{[^}]*color-mix\\(in srgb,\\s*var\\(--" + token + "\\)").test(css);
ok(variantToken(".heartbeat-type-badge--once", "fg-faint"), "once chip mixes the neutral token (tier 中性灰)");
ok(variantToken(".heartbeat-type-badge--fixed", "info"), "fixed chip mixes the info token (tier 蓝)");
ok(variantToken(".heartbeat-type-badge--recurring", "ok"), "recurring chip mixes the ok token (tier 绿)");
ok(variantToken(".heartbeat-priority-badge--p0", "danger"), "P0 chip mixes the danger token (红)");
ok(variantToken(".heartbeat-priority-badge--p1", "warn"), "P1 chip mixes the warn token (橙)");
ok(variantToken(".heartbeat-priority-badge--p2", "accent"), "P2 chip mixes the accent token (蓝)");
ok(variantToken(".heartbeat-priority-badge--p3", "fg-faint"), "P3 chip mixes the neutral token (灰)");
ok(/\.heartbeat-type-badge--recurring,\s*\.heartbeat-type-badge--done\s*\{[^}]*color-mix\(in srgb,\s*var\(--ok\)/.test(css), "done terminal state shares the recurring chip colors");

console.log("\ntl2172 panel: type+priority filters AND-stack with count and clear (验收4)");
backendTasks = [
  { ...baseTask, id: "a1", title: "A1", maxRuns: 3, runsUsed: 1, priority: "P0" },
  { ...baseTask, id: "a2", title: "A2", maxRuns: 3, runsUsed: 1 },
  { ...baseTask, id: "b1", title: "B1" },
  { ...baseTask, id: "b2", title: "B2", priority: "P2" },
];
await mountPanel();
const rows = () => document.querySelectorAll(".worktree-node--task").length;
ok(rows() === 4, "no filters: all four rows render, no count chip");
ok(document.querySelector("[data-testid='heartbeat-filter-count']") === null, "default view stays untouched (no count chip)");

await act(async () => {
  button("All types")?.click();
  await flush();
});
ok(button("Fixed count") !== null, "type menu opens with the three type options");
await act(async () => {
  button("Fixed count")?.click();
  await flush();
});
ok(rows() === 2, "type=fixed narrows to the two fixed tasks");

await act(async () => {
  button("All priorities")?.click();
  await flush();
});
await act(async () => {
  button("P0")?.click();
  await flush();
});
ok(rows() === 1, "priority=P0 AND-stacks: only the fixed∧P0 task survives");
const chip = document.querySelector("[data-testid='heartbeat-filter-count']");
ok(chip?.textContent?.includes("1") === true, "count chip reports the AND result");
await act(async () => {
  Array.from(document.querySelectorAll<HTMLButtonElement>("[data-testid='heartbeat-filter-count'] button")).find((item) => item.textContent?.trim() === "Clear filters")?.click();
  await flush();
});
ok(rows() === 4 && document.querySelector("[data-testid='heartbeat-filter-count']") === null, "clear filters restores the full list and hides the chip");

console.log("\ntl2172 panel: priority filter P2 includes unset legacy tasks (验收2 参与口径)");
await act(async () => {
  button("All priorities")?.click();
  await flush();
});
await act(async () => {
  Array.from(document.querySelectorAll<HTMLButtonElement>("button")).filter((item) => item.textContent?.trim() === "P2").at(-1)?.click();
  await flush();
});
ok(rows() === 3, "P2 filter matches unset AND explicit-P2 tasks (a2/b1 unset + b2 explicit-P2; the P0 task is out)");
await act(async () => {
  Array.from(document.querySelectorAll<HTMLButtonElement>("[data-testid='heartbeat-filter-count'] button")).find((item) => item.textContent?.trim() === "Clear filters")?.click();
  await flush();
});

console.log("\ntl2172 panel: editor-saved priority survives the save→reload roundtrip (双侧同步 UI 面)");
await act(async () => {
  renderEditor({ ...baseTask, id: "sync", title: "Sync task", priority: "" }, async (task) => {
    backendTasks = [...backendTasks.filter((item) => item.id !== task.id), task];
    return true;
  }, "sync");
  await flush();
});
await act(async () => {
  (document.querySelector<HTMLButtonElement>("[data-testid='heartbeat-priority-option-P1']"))?.click();
  await flush();
  button("Save")?.click();
  await flush();
  await flush();
});
const savedTask = backendTasks.find((item) => item.id === "sync");
ok(savedTask?.priority === "P1", "UI save wrote priority into the shared store the tool face also writes");

await act(async () => root.unmount());
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
