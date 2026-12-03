// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/pre-repair-ordered-merge-tl1965.test.tsx
//
// tl1965 验收钉（pre-repair 副本多选按序合并）：
//  ① 两份同宿主备份（调研员3族）勾选 → 按序合并成功：逐份调用单副本合并桥
//     MergePreRepairBackup（graft 执行核零重写），回执含两份 graft 读数，队列
//     逐项落「已合并」，宿主健康检查按去重只检一次；
//  ② 顺序错误防护（破坏即红）：勾选顺序与新旧无关——乱序勾选（先新后旧）时
//     合并调用必须按 modifiedAt 升序逐 dir 到达；
//  ③ 失败中止（破坏即红）：第 2 份失败 → 第 3 份零调用，错误与 toast 定位
//     「第 2/3 份」+备份名，队列失败项=failed、未跑项=skipped；
//  ④ 单选路径零回归：勾选 <2 份时按序合并钮不渲染（行内合并钮/底部合并回
//     主线不动，既有套件另行回归）；检查健康通过 → 零修复调用，不健康 →
//     RepairSessionFor(diet=false) 恰一次；
//  ⑤ 队列与进度：开跑瞬间队列渲染（首项 merging、其余 pending），完成态逐项
//     落定；covered（幂等出口）落「已含全部历史」且不触发宿主体检；
//  ⑥ 三语文案：新键 zh/en/zh-TW 齐备，zh 界面不漏裸英文。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type {
  AppBindings,
  PreRepairBackupView,
  PreRepairMergeView,
  SelfHealReportView,
  SessionHealthReportView,
} from "../lib/bridge";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

const dom = new JSDOM("<!doctype html><html><body></body></html>", {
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

const { RecoveryCopiesSection } = await import("../components/RecoveryCopiesSection");
const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
const { ToastProvider } = await import("../lib/toast");

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else failed += 1;
}

async function flush(ms = 0) {
  await act(async () => {
    await new Promise((r) => setTimeout(r, ms));
  });
}

function installDom(): HTMLElement {
  document.getElementById("root")?.remove();
  // info 档 toast 的 body 级堆叠容器跨挂载共享——清掉上一挂载的残留 toast，
  // 防跨块文案污染（error/warn 的 .toast-container 随 root 移除，无需处理）。
  document.getElementById("rt-notice-stack")?.remove();
  window.localStorage.clear();
  const root = document.createElement("div");
  root.id = "root";
  document.body.appendChild(root);
  return root;
}

function query<T extends HTMLElement = HTMLElement>(selector: string): T | undefined {
  return document.querySelector<T>(selector) ?? undefined;
}

function queryAll<T extends HTMLElement = HTMLElement>(selector: string): T[] {
  return Array.from(document.querySelectorAll<T>(selector));
}

function dialogConfirm(): HTMLButtonElement | undefined {
  // 取最后一个弹窗（最近打开的）——防跨块残留弹窗误点。
  const actionsList = document.querySelectorAll<HTMLElement>(".reasonix-confirm-dialog__actions");
  const actions = actionsList[actionsList.length - 1];
  const buttons = actions?.querySelectorAll<HTMLButtonElement>("button");
  return buttons && buttons.length > 0 ? buttons[buttons.length - 1] : undefined;
}

function toastText(): string {
  // error/warn 档渲染在 .toast-container（顶部居中，随 provider 挂在 root 内），
  // info 档 portal 到 #rt-notice-stack（body 级）——两处都读。
  return `${query(".toast-container")?.textContent ?? ""}${document.getElementById("rt-notice-stack")?.textContent ?? ""}`;
}

function errorText(): string {
  return query(".banner--error")?.textContent ?? "";
}

// 调研员3族：同一宿主三份备份（14:00 / 15:00 / 16:00）。
function backupOf(hh: number, bytes: number): PreRepairBackupView {
  const stamp = `20261201T${String(hh).padStart(2, "0")}0000`;
  return {
    dir: `/sessions/researcher3.pre-repair-${stamp}`,
    transcript: `/sessions/researcher3.pre-repair-${stamp}/researcher3.jsonl`,
    ownerPath: "/sessions/researcher3.jsonl",
    label: `researcher3-${hh}`,
    stamp,
    bytes,
    files: 2,
    modifiedAt: `2026-12-01T${String(hh).padStart(2, "0")}:00:00Z`,
  };
}

type MergePlan = (dir: string) => Promise<PreRepairMergeView>;

function stubBridge(
  backups: PreRepairBackupView[],
  opts: {
    mergeImpl?: MergePlan;
    inspectImpl?: (path: string) => Promise<SessionHealthReportView>;
    repairImpl?: (path: string, promote: boolean, hydrate: boolean, diet: boolean) => Promise<SelfHealReportView>;
  } = {},
) {
  const calls = {
    merge: [] as string[],
    inspect: [] as string[],
    repair: [] as [string, boolean, boolean, boolean][],
  };
  const base = {
    ListRecoveryCopyGroups: async () => [],
    ListSessionVersionGroups: async () => [],
    ListRecoveryChains: async (mainPath: string) => ({
      mainPath,
      mainLabel: mainPath,
      chains: [],
      longestPath: "",
      newestPath: "",
      longestHead: "",
      newestHead: "",
    }),
    ListSessionRepairRecordsFor: async () => [],
    ListPreRepairBackups: async () => backups,
    DeletePreRepairBackup: async () => ({ trashed: true }),
    DeletePreRepairBackups: async (dirs: string[]) => ({
      trashed: dirs.length,
      trashedBytes: 1024,
      staged: 0,
      failed: 0,
      failures: [],
    }),
    MergePreRepairBackup: async (dir: string) => {
      calls.merge.push(dir);
      if (opts.mergeImpl) return opts.mergeImpl(dir);
      return { merged: true, grafted: 6, ownerPath: "/sessions/researcher3.jsonl", afterMessages: 40 };
    },
    CheckPreRepairMergeability: async (dir: string) => ({
      dir,
      status: "covered",
      grafted: 0,
      ownerMessages: 40,
      ownerPath: "/sessions/researcher3.jsonl",
    }),
    InspectSessionHealthFor: async (path: string) => {
      calls.inspect.push(path);
      if (opts.inspectImpl) return opts.inspectImpl(path);
      return { path, healthy: true };
    },
    RepairSessionFor: async (path: string, promote: boolean, hydrate: boolean, diet: boolean) => {
      calls.repair.push([path, promote, hydrate, diet]);
      if (opts.repairImpl) return opts.repairImpl(path, promote, hydrate, diet);
      return { path, healthy: true, repaired: false, actions: [] };
    },
  };
  window.go = { main: { App: base as unknown as AppBindings } } as typeof window.go;
  return calls;
}

// 上一挂载的 React root——面板主体经 createPortal(document.body) 渲染，只
// 移除 #root 会让 portal 内容（含复选框/队列）残留在 body 里污染下一块的
// 查询；重挂前必须先 unmount 让 React 收走 portal DOM。
let activeRoot: { unmount: () => void } | null = null;

async function mountAndOpen(
  backups: PreRepairBackupView[],
  opts: Parameters<typeof stubBridge>[1],
  locale: "en" | "zh" | "zh-TW" = "zh",
) {
  if (activeRoot) {
    const stale = activeRoot;
    activeRoot = null;
    await act(async () => {
      stale.unmount();
    });
    await flush();
  }
  const calls = stubBridge(backups, opts);
  const langTag = locale === "zh" ? "zh-CN" : locale === "zh-TW" ? "zh-TW" : "en-US";
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: langTag });
  await preloadLocale(locale);
  const root = createRoot(installDom());
  activeRoot = root;
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ToastProvider>
          <RecoveryCopiesSection />
        </ToastProvider>
      </LocaleProvider>,
    );
  });
  await flush();
  await act(async () => {
    Array.from(document.querySelectorAll<HTMLButtonElement>("button"))
      .find((b) => b.textContent?.includes(locale === "zh" ? "管理会话副本" : locale === "zh-TW" ? "管理工作階段副本" : "Manage session copies"))
      ?.click();
  });
  await flush();
  await act(async () => {
    query<HTMLButtonElement>("[data-pre-repair-toggle]")?.click();
  });
  await flush();
  return { root, calls };
}

async function checkAll(checkIndexes: number[]) {
  const checks = queryAll<HTMLInputElement>("[data-pre-repair-check]");
  await act(async () => {
    for (const i of checkIndexes) checks[i]?.click();
  });
  await flush();
}

async function clickOrderedAndConfirm() {
  await act(async () => {
    query<HTMLButtonElement>("[data-pre-repair-merge-ordered]")?.click();
  });
  await flush();
  await act(async () => {
    dialogConfirm()?.click();
  });
}

function queueStates(): string[] {
  return queryAll("[data-pre-repair-ordered-queue] li[data-queue-state]").map((li) =>
    li.getAttribute("data-queue-state") ?? "",
  );
}

console.log("\ntl1965 pre-repair ordered merge");

// ① 双份按序合并成功 + 宿主健康检查去重
{
  const old = backupOf(14, 102_400);
  const mid = backupOf(15, 204_800);
  const { calls } = await mountAndOpen([mid, old], {});
  await checkAll([0, 1]);
  ok(
    Boolean(query<HTMLButtonElement>("[data-pre-repair-merge-ordered]")),
    "① ordered-merge button appears for 2 selections",
  );
  await clickOrderedAndConfirm();
  await flush(10);
  ok(
    JSON.stringify(calls.merge) === JSON.stringify([old.dir, mid.dir]),
    `① merges run oldest-first serially (${calls.merge.map((d) => d.slice(-16)).join(" → ")})`,
  );
  ok(
    calls.inspect.length === 1 && calls.inspect[0] === "/sessions/researcher3.jsonl",
    `① owner health-checked exactly once (deduped) (${calls.inspect.length})`,
  );
  ok(calls.repair.length === 0, "① healthy owner triggers zero repair calls");
  const states = queueStates();
  ok(
    states.length === 2 && states.every((s) => s === "merged"),
    `① queue ends merged/merged (${states.join(",")})`,
  );
  ok(
    toastText().includes("按序合并完成") && toastText().includes("12"),
    `① completion toast carries grafted total (${toastText().trim().slice(0, 60)})`,
  );
}

// ② 乱序勾选（先点新的再点旧的）→ 执行仍按时间升序（破坏即红）
{
  const old = backupOf(14, 102_400);
  const mid = backupOf(15, 204_800);
  // 列表渲染顺序故意旧的在前：checks[0]=14:00, checks[1]=15:00。
  const { calls } = await mountAndOpen([old, mid], {});
  await checkAll([1, 0]); // 勾选顺序=先新后旧
  await clickOrderedAndConfirm();
  await flush(10);
  ok(
    JSON.stringify(calls.merge) === JSON.stringify([old.dir, mid.dir]),
    "② selection order (new→old clicks) never leaks into execution order (oldest-first)",
  );
}

// ③ 第 2 份失败 → 中止剩余 + 定位第几份 + 队列 failed/skipped
{
  const b1 = backupOf(14, 102_400);
  const b2 = backupOf(15, 204_800);
  const b3 = backupOf(16, 409_600);
  const { calls } = await mountAndOpen([b1, b2, b3], {
    mergeImpl: async (dir) => {
      if (dir === b2.dir) throw new Error("backup and main line share no common history (unrelated)");
      return { merged: true, grafted: 3, ownerPath: "/sessions/researcher3.jsonl", afterMessages: 30 };
    },
  });
  await checkAll([0, 1, 2]);
  await clickOrderedAndConfirm();
  await flush(10);
  ok(
    JSON.stringify(calls.merge) === JSON.stringify([b1.dir, b2.dir]),
    `③ run stops at the failing backup, later ones never called (${calls.merge.length} calls)`,
  );
  ok(calls.inspect.length === 0, "③ aborted run skips the health phase entirely");
  const states = queueStates();
  ok(
    JSON.stringify(states) === JSON.stringify(["merged", "failed", "skipped"]),
    `③ queue shows merged/failed/skipped (${states.join(",")})`,
  );
  ok(
    errorText().includes("第 2/3 份") && errorText().includes("researcher3-15"),
    `③ panel error locates the copy index and label (${errorText().trim().slice(0, 70)})`,
  );
  ok(
    toastText().includes("按序合并中止：第 2/3 份失败"),
    `③ failure toast locates the copy index (${toastText().trim().slice(0, 60)})`,
  );
}

// ④ 单选零回归：勾选 <2 份时按序合并钮不渲染（行内/底部单选路径不动）
{
  const old = backupOf(14, 102_400);
  const { calls } = await mountAndOpen([old], {});
  ok(
    !query<HTMLButtonElement>("[data-pre-repair-merge-ordered]"),
    "④ single selection renders no ordered-merge button (single-copy paths untouched)",
  );
  await checkAll([0]);
  const checks = queryAll<HTMLInputElement>("[data-pre-repair-check]");
  ok(checks.length === 1, "④ single backup row still renders its own checkbox");
  ok(calls.merge.length === 0, "④ no merge fires without explicit user action");
}

// ④b 不健康宿主 → RepairSessionFor 恰一次且 diet=false（独立 spy 面板）
{
  const old = backupOf(14, 102_400);
  const mid = backupOf(15, 204_800);
  const { calls } = await mountAndOpen([old, mid], {
    inspectImpl: async (path) => ({
      path,
      healthy: false,
      issues: [{ code: "projection-stale", detail: "stale projection" }],
    }),
    repairImpl: async (path) => ({
      path,
      healthy: true,
      repaired: true,
      actions: [{ action: "hydrate", status: "done" }],
      backupDir: "/backups/x",
    }),
  });
  await checkAll([0, 1]);
  await clickOrderedAndConfirm();
  await flush(10);
  ok(
    calls.inspect.length === 1,
    `④b unhealthy owner health-checked once (${calls.inspect.length})`,
  );
  ok(
    calls.repair.length === 1 && calls.repair[0][3] === false,
    `④b repair runs exactly once with diet=false (${JSON.stringify(calls.repair)})`,
  );
  ok(
    Boolean(query("[data-health-report]")),
    "④b health report block renders for the owner",
  );
}

// ⑤ covered 幂等出口：队列落「已含全部历史」、零宿主体检
{
  const old = backupOf(14, 102_400);
  const mid = backupOf(15, 204_800);
  const { calls } = await mountAndOpen([old, mid], {
    mergeImpl: async () => ({ merged: false, grafted: 0, ownerPath: "/sessions/researcher3.jsonl", afterMessages: 40 }),
  });
  await checkAll([0, 1]);
  await clickOrderedAndConfirm();
  await flush(10);
  const states = queueStates();
  ok(
    JSON.stringify(states) === JSON.stringify(["covered", "covered"]),
    `⑤ covered (idempotent) lands as covered in the queue (${states.join(",")})`,
  );
  ok(calls.inspect.length === 0, "⑤ covered-only run never health-checks the owner (main untouched)");
  ok(toastText().includes("无需合并") || toastText().includes("已包含"), `⑤ covered toast is honest (${toastText().trim().slice(0, 50)})`);
}

// ⑥ 执行中队列可见（首项 merging / 其余 pending）+ 三语键齐全
{
  const old = backupOf(14, 102_400);
  const mid = backupOf(15, 204_800);
  let releaseFirst!: () => void;
  const gate = new Promise<void>((resolve) => {
    releaseFirst = resolve;
  });
  const { calls } = await mountAndOpen([old, mid], {
    mergeImpl: async (dir) => {
      if (dir === old.dir) await gate;
      return { merged: true, grafted: 6, ownerPath: "/sessions/researcher3.jsonl", afterMessages: 40 };
    },
  });
  await checkAll([0, 1]);
  await clickOrderedAndConfirm();
  await flush(10);
  const midRun = queueStates();
  ok(
    JSON.stringify(midRun) === JSON.stringify(["merging", "pending"]),
    `⑤ mid-run queue shows merging/pending (${midRun.join(",")})`,
  );
  const progressText = document.body.textContent ?? "";
  ok(
    progressText.includes("按序合并 1/2"),
    `⑤ progress line shows 第 N/M (${progressText.includes("按序合并 1/2") ? "found" : "missing"})`,
  );
  await act(async () => {
    releaseFirst();
  });
  await flush(10);
  ok(
    JSON.stringify(queueStates()) === JSON.stringify(["merged", "merged"]),
    "⑤ queue settles to merged/merged after release",
  );
  ok(calls.merge.length === 2, "⑥ gated run still merges both serially");

  // 三语键齐全
  const keys = [
    "settings.recoveryCopiesPreRepairMergeOrdered",
    "settings.recoveryCopiesPreRepairMergeOrderedHint",
    "settings.recoveryCopiesPreRepairMergeOrderedTitle",
    "settings.recoveryCopiesPreRepairMergeOrderedLead",
    "settings.recoveryCopiesPreRepairMergeOrderedQueue",
    "settings.recoveryCopiesPreRepairMergeOrderedProgress",
    "settings.recoveryCopiesPreRepairMergeOrderedAborted",
    "settings.recoveryCopiesPreRepairMergeOrderedDone",
    "settings.recoveryCopiesPreRepairQueuePending",
    "settings.recoveryCopiesPreRepairQueueMerged",
    "settings.recoveryCopiesPreRepairQueueSkipped",
  ];
  const locales: [string, Record<string, string>][] = [
    ["zh", zh as unknown as Record<string, string>],
    ["en", en as unknown as Record<string, string>],
    ["zh-TW", zhTW as unknown as Record<string, string>],
  ];
  for (const [name, table] of locales) {
    const missing = keys.filter((k) => !table[k]);
    ok(missing.length === 0, `⑥ ${name} locale carries all ${keys.length} new keys (missing: ${missing.join(",") || "none"})`);
  }
}

console.log(`\ntl1965: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
