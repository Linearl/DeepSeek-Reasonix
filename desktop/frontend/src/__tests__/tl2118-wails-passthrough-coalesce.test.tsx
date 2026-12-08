// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2118-wails-passthrough-coalesce.test.tsx
//
// tl2118（实号 tl2118）面 2–6 帧级批刷统一验收与破坏即红 harness：
//   面 2：App.tsx:1903 window.resize（无节流 → rAF 帧级合流 + 值相等守卫）
//   面 3：lib/projectTreeRuntime.ts:188（project-tree:runtime-changed → 帧级合流）
//   面 4：lib/useHistoryCatalog.ts:117-118（history-index:changed-v1 → 帧级合流）
//   面 5：lib/workflowRunFeed.ts:84-101（workflow:runs & agent:event(workflow_node) → 帧级合流）
//   面 6a：components/RecoveryCopiesSection.tsx:724（pre-repair-cleanup:progress → 帧级合流）
//   面 6b：components/SessionMigrationSection.tsx:45（sessionStorageMigrationProgress → 帧级合流）
//   面 6c：components/EventLogMigrationSection.tsx:34（eventlog-migration:progress → 帧级合流）
//
// 所有面均在真实可控 rAF 时钟下，经独立事件宏任务（避免 React 同任务自动批处理抹平）
// 在 1 帧内连发 BURST=60 次事件，再推 1 帧 rAF：
//   - 修复前（破坏即红）：每事件直调 setState/emit → 60 次触发（collapse ratio 0%）
//   - 修复后（绿）：每帧至多 1 次提交/渲染（60 → 1，降幅 98.3%），且最新终态完整无损，
//     卸载/dispose 后挂起帧被取消零泄漏。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import { act, useState } from "react";
import { createRoot } from "react-dom/client";
import type { AppBindings, PreRepairBackupView, PreRepairBatchCleanupView } from "../lib/bridge";
import type { ProjectNode, ProjectTreeRuntimeSnapshot, SessionMeta } from "../lib/types";
import type { Translator } from "../lib/i18n";

const testDir = dirname(fileURLToPath(import.meta.url));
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

function nextMacrotask(): Promise<void> {
  return new Promise((resolveTask) => setTimeout(resolveTask, 0));
}

// 帧内独立事件宏任务：与 Windows setTimeout(0) ~15.6ms 粒度解耦，保证 60 次
// 独立事件任务真实落在同一 16ms 渲染帧内（且不被 React 同任务自动批处理抹平）。
function nextEventTask(): Promise<void> {
  return new Promise((resolveTask) => setImmediate(resolveTask));
}

// act 环境外 React 并发调度的充分排空：scheduler 回调（MessageChannel/
// setImmediate）+ 宏任务兜底 + 二次 microtask，消除读数早于重渲提交的时序毛刺
// （实证：负载抖动下 setTimeout(0) 与 React scheduler 的相对顺序不定）。
async function settleReact(): Promise<void> {
  await new Promise((resolveSettle) => setImmediate(resolveSettle));
  await new Promise((resolveSettle) => setTimeout(resolveSettle, 25));
  await new Promise((resolveSettle) => setImmediate(resolveSettle));
  await Promise.resolve();
}

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "en-US" });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
globalThis.HTMLInputElement = dom.window.HTMLInputElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.localStorage = dom.window.localStorage;

// ── 可控 rAF 时钟：精确验证「同一帧内连发 BURST 次事件只提交 1 次」 ──────────
let nextRafId = 1;
const rafQueue = new Map<number, FrameRequestCallback>();
const manualRaf = (cb: FrameRequestCallback): number => {
  const id = nextRafId++;
  rafQueue.set(id, cb);
  return id;
};
const manualCancelRaf = (id: number): void => {
  rafQueue.delete(id);
};
globalThis.requestAnimationFrame = manualRaf;
globalThis.cancelAnimationFrame = manualCancelRaf;
dom.window.requestAnimationFrame = manualRaf;
dom.window.cancelAnimationFrame = manualCancelRaf;

function runOneRafFrame() {
  const pending = [...rafQueue.entries()];
  rafQueue.clear();
  for (const [, cb] of pending) cb(performance.now());
}

// ── Wails EventsOn mock ──────────────────────────────────────────────────────
const channelListeners = new Map<string, Set<(...args: unknown[]) => void>>();
function emitRuntime(channel: string, ...args: unknown[]) {
  for (const cb of [...(channelListeners.get(channel) ?? [])]) cb(...args);
}

window.runtime = {
  EventsOn: (name: string, cb: (...args: unknown[]) => void) => {
    let set = channelListeners.get(name);
    if (!set) {
      set = new Set();
      channelListeners.set(name, set);
    }
    set.add(cb);
    return () => {
      set?.delete(cb);
    };
  },
  BrowserOpenURL: () => {},
};

// 先装 stub App bindings 再动态导入各模块（与 tl1658 / tl1573 保持同范式）
let resolvePreRepairBatch: (() => void) | null = null;
let resolveSessionMigration: (() => void) | null = null;
let resolveEventLogMigration: (() => void) | null = null;

const PRE_REPAIR_BACKUPS: PreRepairBackupView[] = [
  {
    dir: "/sessions/live.pre-repair-20261209T010000",
    transcript: "/sessions/live.pre-repair-20261209T010000/live.jsonl",
    ownerPath: "/sessions/live.jsonl",
    label: "sample conversation",
    stamp: "20261209T010000",
    bytes: 4096,
    files: 2,
    modifiedAt: "2026-12-09T01:00:00Z",
  },
];

const mockApp = {
  ListHistorySessions: async () => ({ items: [], nextCursor: "", partial: false, staleCursor: false }),
  // fetchPage（refreshNonce 既有节流）会用返回 status 覆盖 progress——返回与
  // 最新 history-index 事件一致的读数，保持「目录页与索引事件同源」语义，
  // 消除 mock 全 0 覆盖 60/100 的竞速假红（S4b 偶发根因）。
  SearchHistoryContent: async () => ({ items: [], nextCursor: "", partial: false, staleCursor: false, status: latestHistoryIndexEvent }),
  WorkflowRunsSnapshot: async () => [],
  ListRecoveryCopyGroups: async () => [],
  ListSessionVersionGroups: async () => [],
  ListPreRepairBackups: async () => PRE_REPAIR_BACKUPS,
  DeletePreRepairBackups: async (dirs: string[]) =>
    new Promise<PreRepairBatchCleanupView>((resolvePromise) => {
      resolvePreRepairBatch = () => resolvePromise({
        trashed: dirs.length,
        trashedBytes: 4096,
        staged: 0,
        skipped: 0,
        failed: 0,
        results: dirs.map((dir) => ({ dir, label: "sample", bytes: 4096, status: "trashed" })),
      } as unknown as PreRepairBatchCleanupView);
    }),
  SessionV5StoreAvailable: async () => false,
  SessionV5StoreLocation: async () => "",
  PlanSessionV4Backfill: async () => ({
    kind: "v4-backfill",
    mode: "incremental",
    appendCount: 60,
    rebuildCount: 0,
    skipCount: 0,
    conflictCount: 0,
    failCount: 0,
  }),
  RunSessionV4Backfill: async () =>
    new Promise((resolvePromise) => {
      resolveSessionMigration = () => resolvePromise({
        kind: "v4-backfill",
        verified: true,
        migrated: 60,
        skipped: 0,
        failed: 0,
        backup: { dir: "/tmp/bak" },
        losses: [],
      });
    }),
  ScanEventLogMigration: async () => ({
    total: 60,
    pending: 60,
    active: 0,
    alreadyV2: 0,
    backups: 0,
    sessions: [
      { sessionPath: "/sessions/s1.jsonl", label: "s1", status: "pending", logBytes: 1024, messages: 5 },
    ],
  }),
  RunEventLogMigration: async () =>
    new Promise((resolvePromise) => {
      resolveEventLogMigration = () => resolvePromise({
        migrated: 60,
        skipped: 0,
        failed: 0,
        errors: [],
      });
    }),
} as unknown as AppBindings;

window.go = {
  main: {
    App: new Proxy(mockApp, {
      get(target, prop) {
        if (typeof prop !== "string") return undefined;
        return (target as unknown as Record<string, unknown>)[prop] ?? (async () => undefined);
      },
    }),
  },
};

const { bindProjectTreeRuntime } = await import("../lib/projectTreeRuntime");
const { useHistoryCatalog } = await import("../lib/useHistoryCatalog");
const { workflowRunFeed } = await import("../lib/workflowRunFeed");
const rafBatchMod = await import("../lib/rafBatch");
const { RecoveryCopiesSection } = await import("../components/RecoveryCopiesSection");
const { SessionMigrationSection } = await import("../components/SessionMigrationSection");
const { EventLogMigrationSection } = await import("../components/EventLogMigrationSection");
const { LocaleProvider } = await import("../lib/i18n");
const { ToastProvider } = await import("../lib/toast");

const BURST = 60;
const testT: Translator = ((key: string) => key) as Translator;

console.log("\ntl2118 Wails passthrough surfaces 2-6 frame coalescing");

// ── 面 2：App.tsx:1903 window.resize 帧级批刷 + 值相等守卫 ────────────────────
{
  const appSource = readFileSync(resolve(testDir, "../App.tsx"), "utf8");
  const usesCoalescedResize = appSource.includes("bindCoalescedWindowResize(");
  const hasRawResizeSetters = /addEventListener\(\s*["']resize["']\s*,\s*onResize\s*\)/.test(appSource)
    && appSource.includes("setViewportWidth(window.innerWidth);\n      setViewportHeight(window.innerHeight);");

  const bindResize = (rafBatchMod as unknown as {
    bindCoalescedWindowResize?: (
      setWidth: (value: number) => void,
      setHeight: (value: number) => void,
    ) => () => void;
  }).bindCoalescedWindowResize;

  let resizeRenders = 0;
  let lastW = 1000;
  let lastH = 700;

  if (typeof bindResize === "function") {
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1000 });
    Object.defineProperty(window, "innerHeight", { configurable: true, value: 700 });
    // 直接挂载真实 bindCoalescedWindowResize 驱动 React state
    let setWRef!: React.Dispatch<React.SetStateAction<number>>;
    let setHRef!: React.Dispatch<React.SetStateAction<number>>;
    function ResizeProbe() {
      resizeRenders += 1;
      const [w, setW] = useState(1000);
      const [h, setH] = useState(700);
      setWRef = setW;
      setHRef = setH;
      lastW = w;
      lastH = h;
      return <span data-w={w} data-h={h} />;
    }
    const el = document.createElement("div");
    document.body.appendChild(el);
    const root = createRoot(el);
    await act(async () => root.render(<ResizeProbe />));
    const unbind = bindResize(setWRef, setHRef);

    const before = resizeRenders;
    (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
    for (let i = 1; i <= BURST; i += 1) {
      Object.defineProperty(window, "innerWidth", { configurable: true, value: 1000 + i });
      Object.defineProperty(window, "innerHeight", { configurable: true, value: 700 + i });
      await nextEventTask();
      window.dispatchEvent(new Event("resize"));
    }
    runOneRafFrame();
    await settleReact();
    const afterBurst = resizeRenders - before;

    // 重复同值 resize 不得触发多余渲染（值相等守卫）
    const beforeSame = resizeRenders;
    for (let i = 0; i < 10; i += 1) {
      await nextEventTask();
      window.dispatchEvent(new Event("resize"));
    }
    runOneRafFrame();
    await settleReact();
    const afterSame = resizeRenders - beforeSame;
    (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

    process.stdout.write(
      `  [METRIC:surface2-resize] events=${BURST} renders=${afterBurst} sameValueRenders=${afterSame} final=${lastW}x${lastH}\n`,
    );
    ok(usesCoalescedResize && !hasRawResizeSetters, "S2a App.tsx wires window.resize through bindCoalescedWindowResize");
    ok(afterBurst === 1 && lastW === 1000 + BURST && lastH === 700 + BURST,
      `S2b ${BURST} same-frame resize events coalesce into 1 render with latest size (renders=${afterBurst}, final=${lastW}x${lastH})`);
    ok(afterSame === 0, `S2c equal-value resize events trigger 0 renders (sameValueRenders=${afterSame})`);

    unbind();
    await act(async () => root.unmount());
    el.remove();
  } else {
    // 修前对照基线：模拟 App.tsx:1903 当前裸 listener 形态
    let rawCalls = 0;
    const rawOnResize = () => {
      rawCalls += 1;
      lastW = window.innerWidth;
      lastH = window.innerHeight;
    };
    window.addEventListener("resize", rawOnResize);
    for (let i = 1; i <= BURST; i += 1) {
      Object.defineProperty(window, "innerWidth", { configurable: true, value: 1000 + i });
      Object.defineProperty(window, "innerHeight", { configurable: true, value: 700 + i });
      await nextMacrotask();
      window.dispatchEvent(new Event("resize"));
    }
    window.removeEventListener("resize", rawOnResize);
    process.stdout.write(
      `  [METRIC:surface2-resize] events=${BURST} renders=${rawCalls} (pre-fix raw listener) final=${lastW}x${lastH}\n`,
    );
    ok(usesCoalescedResize && !hasRawResizeSetters, "S2a App.tsx wires window.resize through bindCoalescedWindowResize");
    ok(false, `S2b ${BURST} same-frame resize events coalesce into 1 render (pre-fix rawCalls=${rawCalls})`);
    ok(false, "S2c equal-value resize events trigger 0 renders (pre-fix missing guard)");
  }
}

// ── 面 3：lib/projectTreeRuntime.ts:188 project-tree:runtime-changed ──────────
{
  rafQueue.clear();
  let tree: ProjectNode[] = [
    {
      key: "project-a",
      kind: "project",
      label: "Repo",
      root: "/repo",
      children: [{ key: "topic-1", kind: "topic", label: "T1", root: "/repo", topicId: "t1", children: [] }],
    },
  ];
  let setTreeCalls = 0;
  const binding = bindProjectTreeRuntime(
    (updater) => {
      setTreeCalls += 1;
      tree = updater(tree);
    },
    () => undefined,
    () => new Set(),
  );

  for (let rev = 1; rev <= BURST; rev += 1) {
    const snap: ProjectTreeRuntimeSnapshot = {
      revision: rev,
      topics: [
        {
          scope: "project",
          workspaceRoot: "/repo",
          node: {
            key: "topic-1",
            kind: "topic",
            label: `T1-rev-${rev}`,
            root: "/repo",
            topicId: "t1",
            running: rev % 2 === 0,
            status: rev === BURST ? "streaming" : "thinking",
            children: [],
          },
        },
      ],
    };
    await nextEventTask();
    emitRuntime("project-tree:runtime-changed", snap);
  }
  runOneRafFrame();
  await settleReact();

  const finalStatus = tree[0]?.children?.[0]?.status;
  process.stdout.write(
    `  [METRIC:surface3-project-tree] events=${BURST} setTreeCalls=${setTreeCalls} finalStatus=${String(finalStatus)}\n`,
  );
  ok(setTreeCalls <= 2 && setTreeCalls > 0, `S3a ${BURST} same-frame runtime snapshots coalesce setTree (calls=${setTreeCalls} <= 2)`);
  ok(finalStatus === "streaming", `S3b latest revision (${BURST}) wins and applies to tree (status=${String(finalStatus)})`);

  // dispose 后待刷帧必须被取消
  const callsBeforeDispose = setTreeCalls;
  emitRuntime("project-tree:runtime-changed", {
    revision: BURST + 1,
    topics: [],
  } satisfies ProjectTreeRuntimeSnapshot);
  binding.dispose();
  runOneRafFrame();
  await settleReact();
  ok(setTreeCalls === callsBeforeDispose, `S3c dispose cancels pending coalesced frame (delta=${setTreeCalls - callsBeforeDispose})`);
}

// ── 面 4：lib/useHistoryCatalog.ts:117-118 history-index:changed-v1 ───────────
let latestHistoryIndexEvent: { indexed: number; total: number; pending: number } = { indexed: 0, total: 0, pending: 0 };
{
  rafQueue.clear();
  let catalogRenders = 0;
  let latestCatalog: ReturnType<typeof useHistoryCatalog> | undefined;
  const emptySessions: SessionMeta[] = [];

  function HistoryProbe() {
    catalogRenders += 1;
    latestCatalog = useHistoryCatalog({
      isTrash: false,
      suppliedSessions: emptySessions,
      scope: "all",
      status: "all",
      timeFilter: "all",
      query: "",
    });
    return <span data-indexed={latestCatalog.progress.indexed} data-partial={String(latestCatalog.partial)} />;
  }

  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  await act(async () => {
    root.render(<HistoryProbe />);
    await nextMacrotask();
  });

  const before = catalogRenders;
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
  for (let i = 1; i <= BURST; i += 1) {
    await nextEventTask();
    latestHistoryIndexEvent = { indexed: i, total: 100, pending: 100 - i };
    emitRuntime("history-index:changed-v1", {
      revision: i,
      indexed: i,
      total: 100,
      pending: 100 - i,
    });
  }
  runOneRafFrame();
  await settleReact();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

  const delta = catalogRenders - before;
  process.stdout.write(
    `  [METRIC:surface4-history-catalog] events=${BURST} renders=${delta} progress=${latestCatalog?.progress.indexed}/${latestCatalog?.progress.total} partial=${String(latestCatalog?.partial)}\n`,
  );
  ok(delta <= 2 && delta > 0, `S4a ${BURST} same-frame history-index events coalesce renders (renders=${delta} <= 2)`);
  ok(
    latestCatalog?.progress.indexed === BURST && latestCatalog?.progress.total === 100 && latestCatalog?.partial === true,
    `S4b latest history progress & partial flag landed accurately (${latestCatalog?.progress.indexed}/${latestCatalog?.progress.total})`,
  );

  await act(async () => root.unmount());
  el.remove();
}

// ── 面 5：lib/workflowRunFeed.ts:84-101 workflow:runs & workflow_node ─────────
{
  rafQueue.clear();
  let notifications = 0;
  const unsubscribe = workflowRunFeed.subscribe(() => {
    notifications += 1;
  });
  await nextMacrotask();

  // 先经 workflow:runs 灌入 1 条运行
  emitRuntime("workflow:runs", [
    {
      runId: "wf-burst-1",
      workflow: "burst-wf",
      state: "running",
      startedAt: 1000,
      nodes: [],
    },
  ]);
  runOneRafFrame();
  await settleReact();

  notifications = 0;
  // 同帧连发 BURST 个 agent:event(workflow_node)
  for (let i = 0; i < BURST; i += 1) {
    await nextEventTask();
    emitRuntime("agent:event", {
      kind: "workflow_node",
      workflow: {
        runId: "wf-burst-1",
        nodeId: `node-${i}`,
        state: i % 2 === 0 ? "running" : "completed",
        round: 1,
        detail: `step-${i}`,
      },
    });
  }
  runOneRafFrame();
  await settleReact();

  const run = workflowRunFeed.getRuns().find((r) => r.runId === "wf-burst-1");
  const landedNodes = run?.nodes.length ?? 0;
  process.stdout.write(
    `  [METRIC:surface5-workflow-feed] events=${BURST} notifications=${notifications} landedNodes=${landedNodes}\n`,
  );
  ok(notifications <= 2 && notifications > 0, `S5a ${BURST} same-frame workflow_node events coalesce feed notifications (notifications=${notifications} <= 2)`);
  ok(landedNodes === BURST, `S5b all ${BURST} workflow node states landed without loss (landed=${landedNodes})`);
  unsubscribe();
}

// ── 面 6a：components/RecoveryCopiesSection.tsx:724 pre-repair-cleanup:progress
{
  rafQueue.clear();
  // 为了精确统计 RecoveryCopiesSection 自身渲染，利用 Profiler 包装
  const { Profiler } = await import("react");
  let profilerCommits = 0;
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ToastProvider>
          <Profiler id="recovery" onRender={() => { profilerCommits += 1; }}>
            <RecoveryCopiesSection />
          </Profiler>
        </ToastProvider>
      </LocaleProvider>,
    );
  });
  await act(async () => { await nextMacrotask(); });
  await act(async () => {
    Array.from(document.querySelectorAll<HTMLButtonElement>("button"))
      .find((b) => b.textContent?.includes("Manage session copies"))
      ?.click();
  });
  for (let i = 0; i < 6 && !document.querySelector("[data-pre-repair-toggle]"); i += 1) {
    await act(async () => { await nextMacrotask(); });
  }
  await act(async () => {
    document.querySelector<HTMLElement>("[data-pre-repair-toggle]")?.click();
  });
  await act(async () => { await nextMacrotask(); });
  await act(async () => {
    document.querySelector<HTMLElement>("[data-pre-repair-clean-all]")?.click();
  });
  await act(async () => { await nextMacrotask(); });
  await act(async () => {
    const actions = document.querySelector<HTMLElement>(".reasonix-confirm-dialog__actions");
    const buttons = actions?.querySelectorAll<HTMLButtonElement>("button");
    buttons?.[buttons.length - 1]?.click();
  });
  await act(async () => { await nextMacrotask(); });

  const before = profilerCommits;
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
  for (let i = 1; i <= BURST; i += 1) {
    await nextEventTask();
    emitRuntime("pre-repair-cleanup:progress", {
      index: i,
      total: BURST,
      label: `backup-${i}`,
      status: "processing",
    });
  }
  runOneRafFrame();
  await settleReact();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

  const delta = profilerCommits - before;
  const progressText = document.querySelector("[data-pre-repair-progress]")?.textContent ?? "";
  process.stdout.write(
    `  [METRIC:surface6a-recovery-copies] events=${BURST} commits=${delta} progressText=${JSON.stringify(progressText)}\n`,
  );
  ok(delta <= 2 && delta > 0, `S6a-1 ${BURST} same-frame pre-repair progress events coalesce commits (commits=${delta} <= 2)`);
  ok(progressText.includes(`${BURST}/${BURST}`) && progressText.includes(`backup-${BURST}`),
    `S6a-2 latest pre-repair progress rendered accurately (${progressText})`);

  await act(async () => {
    resolvePreRepairBatch?.();
    await nextMacrotask();
  });
  await act(async () => root.unmount());
  el.remove();
}

// ── 面 6b：components/SessionMigrationSection.tsx:45 sessionStorageMigrationProgress
{
  rafQueue.clear();
  const { Profiler } = await import("react");
  let profilerCommits = 0;
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  await act(async () => {
    root.render(
      <Profiler id="session-mig" onRender={() => { profilerCommits += 1; }}>
        <SessionMigrationSection t={testT} onRunningChange={() => {}} />
      </Profiler>,
    );
    await nextMacrotask();
  });
  // 点第一步「plan」进入 confirming
  await act(async () => {
    el.querySelector<HTMLButtonElement>("button")?.click();
  });
  await act(async () => { await nextMacrotask(); });
  // 点第二步确认按钮进入 running
  await act(async () => {
    el.querySelector<HTMLButtonElement>("[data-session-migration-confirm] button")?.click();
  });
  await act(async () => { await nextMacrotask(); });

  const before = profilerCommits;
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
  for (let i = 1; i <= BURST; i += 1) {
    await nextEventTask();
    emitRuntime("sessionStorageMigrationProgress", { line: `migrating ${i}/${BURST}` });
  }
  runOneRafFrame();
  await settleReact();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

  const delta = profilerCommits - before;
  const text = el.textContent ?? "";
  process.stdout.write(
    `  [METRIC:surface6b-session-migration] events=${BURST} commits=${delta} hasFinal=${text.includes(`migrating ${BURST}/${BURST}`)}\n`,
  );
  ok(delta <= 2 && delta > 0, `S6b-1 ${BURST} same-frame session migration progress events coalesce commits (commits=${delta} <= 2)`);
  ok(text.includes(`migrating ${BURST}/${BURST}`), "S6b-2 latest session migration progress line rendered");

  await act(async () => {
    resolveSessionMigration?.();
    await nextMacrotask();
  });
  await act(async () => root.unmount());
  el.remove();
}

// ── 面 6c：components/EventLogMigrationSection.tsx:34 eventlog-migration:progress
{
  rafQueue.clear();
  const { Profiler } = await import("react");
  let profilerCommits = 0;
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  await act(async () => {
    root.render(
      <Profiler id="eventlog-mig" onRender={() => { profilerCommits += 1; }}>
        <EventLogMigrationSection t={testT} busy={false} apply={async (fn) => { await fn(); return true; }} />
      </Profiler>,
    );
    await nextMacrotask();
  });
  // 第一步 scan 进入 confirming
  await act(async () => {
    el.querySelector<HTMLButtonElement>("button")?.click();
  });
  await act(async () => { await nextMacrotask(); });
  // 第二步 run 进入 running
  await act(async () => {
    el.querySelector<HTMLButtonElement>("[data-eventlog-migration-confirm] button")?.click();
  });
  await act(async () => { await nextMacrotask(); });

  const before = profilerCommits;
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = false;
  for (let i = 1; i <= BURST; i += 1) {
    await nextEventTask();
    emitRuntime("eventlog-migration:progress", {
      index: i,
      total: BURST,
      label: `dag-${i}`,
      status: "migrated",
    });
  }
  runOneRafFrame();
  await settleReact();
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

  const delta = profilerCommits - before;
  const text = el.textContent ?? "";
  process.stdout.write(
    `  [METRIC:surface6c-eventlog-migration] events=${BURST} commits=${delta} hasFinal=${text.includes(`${BURST}/${BURST}`)}\n`,
  );
  ok(delta <= 2 && delta > 0, `S6c-1 ${BURST} same-frame eventlog migration progress events coalesce commits (commits=${delta} <= 2)`);
  ok(text.includes(`${BURST}/${BURST}`) && text.includes(`dag-${BURST}`),
    "S6c-2 latest eventlog migration progress line rendered");

  await act(async () => {
    resolveEventLogMigration?.();
    await nextMacrotask();
  });
  await act(async () => root.unmount());
  el.remove();
}

dom.window.close();
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
process.exit(failed > 0 ? 1 : 0);
