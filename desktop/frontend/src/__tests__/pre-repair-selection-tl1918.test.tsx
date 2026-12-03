// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/pre-repair-selection-tl1918.test.tsx
//
// tl1918 (r2 用户装机包135打回返修) 前端验收钉：
//  ① 复现用户原始报障路径：在「对话版本管理」面板展开改写前备份（pre-repair），
//     勾选一条含 normalizedDirty/Diet 降级登记形态的 pre-repair 副本 → 底部
//     「合并回主线」与「检查健康」按钮从 disabled 变 enabled → 分别调用包135
//     已放行的后端通道 MergePreRepairBackup(dir) 与 InspectSessionHealthFor(ownerPath)，
//     回执如实展示接回条数与健康报告，且不误报「旧内容留在回收站」。
//  ② 破坏即红对偶用例（未勾选/取消勾选）：未勾选任何项时底部按钮保持 disabled；
//     勾选后再取消勾选立刻恢复 disabled，点击零后端调用。
//  ③ 破坏即红对偶用例（后端拒绝透传）：勾选项被后端判定不可合并（含侧别+归因
//     如 backup: event log damaged，以及孤儿/归档拒绝）时，前端不做陈旧预判吞掉，
//     原样交由后端权威判定，并将后端返回的侧别+归因原文展现在面板错误区、回执列
//     与 toast 中，绝不静默或吞成通用文案（含行内合并与健康检查失败路径）。
//  ④ 同宿主多备份批量勾选：同一会话（如调研员3）勾选两份 pre-repair 备份 →
//     检查健康按宿主路径去重只检一次；批量合并逐 dir 调 MergePreRepairBackup，
//     幂等出口（merged=false）如实显示「主线已包含全部历史」而非错套「未确认强制合并」。
//  ⑤ 共存与只读边界：有常规副本组时默认按钮仍为「以选定 HEAD 合成最长链」(disabled)；
//     勾选活宿主 pre-repair 可启用修复并仅作用于宿主主线，勾选纯孤儿备份不启用修复
//     （绝不改写备份树）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type {
  AppBindings,
  PreRepairBackupView,
  PreRepairMergeView,
  RecoveryCopyGroupView,
  SelfHealReportView,
  SessionHealthReportView,
} from "../lib/bridge";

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
const { LocaleProvider } = await import("../lib/i18n");
const { ToastProvider } = await import("../lib/toast");

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else failed += 1;
}

async function flush() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

function installDom(): HTMLElement {
  document.getElementById("root")?.remove();
  window.localStorage.clear();
  const root = document.createElement("div");
  root.id = "root";
  document.body.appendChild(root);
  return root;
}

function buttonByText(text: string): HTMLButtonElement | undefined {
  return Array.from(document.querySelectorAll<HTMLButtonElement>("button")).find((b) =>
    b.textContent?.includes(text),
  );
}

function query<T extends HTMLElement = HTMLElement>(selector: string): T | undefined {
  return document.querySelector<T>(selector) ?? undefined;
}

function queryAll<T extends HTMLElement = HTMLElement>(selector: string): T[] {
  return Array.from(document.querySelectorAll<T>(selector));
}

function bodyText(): string {
  return document.body.textContent || "";
}

function toastText(): string {
  return document.getElementById("rt-notice-stack")?.textContent || "";
}

function dialogConfirm(): HTMLButtonElement | undefined {
  const actions = document.querySelector<HTMLElement>(".reasonix-confirm-dialog__actions");
  const buttons = actions?.querySelectorAll<HTMLButtonElement>("button");
  return buttons && buttons.length > 0 ? buttons[buttons.length - 1] : undefined;
}

// 模拟包135现场：调研员3 的两份 pre-repair 备份（含良性 normalizedDirty /
// Diet 降级登记形态 splicedDegraded="backup"）+ 一份孤儿备份。
const DIRTY_BACKUP_1: PreRepairBackupView = {
  dir: "/sessions/researcher3.pre-repair-20261201T150000",
  transcript: "/sessions/researcher3.pre-repair-20261201T150000/researcher3.jsonl",
  ownerPath: "/sessions/researcher3.jsonl",
  spliced: true,
  splicedBy: "auto",
  splicedDegraded: "backup",
  label: "researcher3",
  stamp: "20261201T150000",
  bytes: 204800,
  files: 3,
  modifiedAt: "2026-12-01T15:00:00Z",
};

const DIRTY_BACKUP_2: PreRepairBackupView = {
  dir: "/sessions/researcher3.pre-repair-20261201T140000",
  transcript: "/sessions/researcher3.pre-repair-20261201T140000/researcher3.jsonl",
  ownerPath: "/sessions/researcher3.jsonl",
  label: "researcher3",
  stamp: "20261201T140000",
  bytes: 102400,
  files: 3,
  modifiedAt: "2026-12-01T14:00:00Z",
};

const ORPHAN_BACKUP: PreRepairBackupView = {
  dir: "/sessions/orphan.pre-repair-20261120T010000",
  transcript: "/sessions/orphan.pre-repair-20261120T010000/orphan.jsonl",
  ownerPath: "",
  label: "orphan conversation",
  stamp: "20261120T010000",
  bytes: 4096,
  files: 2,
  modifiedAt: "2026-11-20T01:00:00Z",
};

const MAIN_GROUP: RecoveryCopyGroupView = {
  mainPath: "/sessions/other.jsonl",
  mainLabel: "other conversation",
  directory: "/sessions",
  mainExists: true,
  mainMessages: 20,
  mainTurns: 5,
  mainBytes: 4096,
  mainModified: "2026-12-01T12:00:00Z",
  copies: [
    {
      path: "/sessions/other-recovery-0123456789abcdef.jsonl",
      label: "other copy 1",
      bytes: 512,
      modified: "2026-12-01T12:00:00Z",
      messages: 6,
      turns: 2,
      shared: 4,
      unique: 2,
      scanned: true,
    },
  ],
};

type Spies = {
  mergeCalls: string[];
  inspectCalls: string[];
  repairCalls: [string, boolean, boolean, boolean][];
  listCalls: number;
};

function stubBridge(
  spies: Spies,
  opts: {
    groups?: RecoveryCopyGroupView[];
    backups?: PreRepairBackupView[];
    mergeImpl?: (dir: string) => Promise<PreRepairMergeView>;
    inspectImpl?: (path: string) => Promise<SessionHealthReportView>;
    repairImpl?: (path: string, promoteHead: boolean, hydrate: boolean, diet: boolean) => Promise<SelfHealReportView>;
  } = {},
) {
  const backups = opts.backups ?? [DIRTY_BACKUP_1, DIRTY_BACKUP_2, ORPHAN_BACKUP];
  const groups = opts.groups ?? [];
  const base = {
    ListRecoveryCopyGroups: async () => groups,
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
    ListPreRepairBackups: async () => {
      spies.listCalls += 1;
      return backups;
    },
    DeletePreRepairBackup: async () => ({ trashed: true }),
    DeletePreRepairBackups: async (dirs: string[]) => ({
      trashed: dirs.length,
      trashedBytes: 1024,
      staged: 0,
      failed: 0,
      failures: [],
    }),
    MergePreRepairBackup: async (dir: string) => {
      spies.mergeCalls.push(dir);
      if (opts.mergeImpl) return opts.mergeImpl(dir);
      return {
        merged: true,
        grafted: 12,
        ownerPath: "/sessions/researcher3.jsonl",
        afterMessages: 143,
      };
    },
    InspectSessionHealthFor: async (path: string) => {
      spies.inspectCalls.push(path);
      if (opts.inspectImpl) return opts.inspectImpl(path);
      return { path, healthy: true };
    },
    RepairSessionFor: async (path: string, promoteHead: boolean, hydrate: boolean, diet: boolean) => {
      spies.repairCalls.push([path, promoteHead, hydrate, diet]);
      if (opts.repairImpl) return opts.repairImpl(path, promoteHead, hydrate, diet);
      return {
        path,
        healthy: true,
        repaired: true,
        backupDir: "/sessions/researcher3.pre-repair-20261203T100000",
        actions: [{ action: "hydrate", status: "done" }],
      };
    },
  };
  window.go = {
    main: {
      App: base as unknown as AppBindings,
    },
  } as typeof window.go;
}

async function openPreRepairPanel(
  spies: Spies,
  opts: Parameters<typeof stubBridge>[1] = {},
) {
  stubBridge(spies, opts);
  const root = createRoot(installDom());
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
    buttonByText("Manage session copies")?.click();
  });
  await flush();
  await act(async () => {
    query<HTMLButtonElement>("[data-pre-repair-toggle]")?.click();
  });
  await flush();
  return root;
}

console.log("\ntl1918 pre-repair frontend selection -> footer check-health / merge-into-main wiring");

// ① 复现用户原始报障路径：勾选含 normalizedDirty/splicedDegraded 形态的 pre-repair 副本
//    → 底部「合并回主线」与「检查健康」从 disabled 变 enabled → 调用正确的后端通道。
{
  const spies: Spies = { mergeCalls: [], inspectCalls: [], repairCalls: [], listCalls: 0 };
  const root = await openPreRepairPanel(spies, { backups: [DIRTY_BACKUP_1] });
  const mergeBtnBefore = query<HTMLButtonElement>("[data-footer-merge]");
  const checkBtnBefore = query<HTMLButtonElement>("[data-footer-check-health]");
  ok(Boolean(mergeBtnBefore) && mergeBtnBefore?.disabled === true, "① footer merge starts disabled before checking any pre-repair row");
  ok(Boolean(checkBtnBefore) && checkBtnBefore?.disabled === true, "① footer check-health starts disabled before checking any pre-repair row");
  ok((mergeBtnBefore?.textContent ?? "").includes("Merge into main"), "① footer merge shows pre-repair merge label when only pre-repair backups exist");
  ok((query(".rc-foot__label")?.textContent ?? "").includes("0"), "① footer selected count starts at 0");

  const checkbox = query<HTMLInputElement>("[data-pre-repair-check]");
  ok(Boolean(checkbox), "① pre-repair row renders a selectable checkbox");
  await act(async () => {
    checkbox?.click();
  });
  await flush();

  const mergeBtnAfter = query<HTMLButtonElement>("[data-footer-merge]");
  const checkBtnAfter = query<HTMLButtonElement>("[data-footer-check-health]");
  ok(mergeBtnAfter?.disabled === false, "① checking normalizedDirty pre-repair row enables footer merge-into-main button");
  ok(checkBtnAfter?.disabled === false, "① checking normalizedDirty pre-repair row enables footer check-health button");
  ok((query(".rc-foot__label")?.textContent ?? "").includes("1"), "① footer selected count updates to 1");
  ok(!bodyText().includes("Tick the conversations to work on first"), "① pick-first hint clears once a pre-repair row is checked");

  // 触发检查健康
  await act(async () => {
    checkBtnAfter?.click();
  });
  await flush();
  ok(
    spies.inspectCalls.length === 1 && spies.inspectCalls[0] === DIRTY_BACKUP_1.ownerPath,
    `① clicking check-health calls InspectSessionHealthFor with the live owner path (${JSON.stringify(spies.inspectCalls)})`,
  );
  ok(
    (query("[data-health-report]")?.textContent ?? "").includes("Healthy"),
    "① health report renders visibly in the panel",
  );

  // 触发合并回主线 → 二次确认 → 调 MergePreRepairBackup(dir)
  await act(async () => {
    query<HTMLButtonElement>("[data-footer-merge]")?.click();
  });
  await flush();
  ok(bodyText().includes("Merge pre-repair backup into the main line"), "① footer merge opens the pre-repair merge confirm dialog");
  await act(async () => {
    dialogConfirm()?.click();
  });
  await flush();
  ok(
    spies.mergeCalls.length === 1 && spies.mergeCalls[0] === DIRTY_BACKUP_1.dir,
    `① confirming footer merge calls MergePreRepairBackup with the backup dir (${JSON.stringify(spies.mergeCalls)})`,
  );
  ok(
    toastText().includes("Grafted 12 messages back into the main line"),
    "① receipt toast reports the grafted message count",
  );
  ok(bodyText().includes("131 → 143"), "① outcome row displays before -> after message counts");
  ok(
    !bodyText().includes("the old content stays in the trash"),
    "① pre-repair merge does not falsely claim backup was moved to trash",
  );
  ok(spies.listCalls >= 2, "① list reloads after pre-repair merge completes");
  ok(
    query<HTMLButtonElement>("[data-footer-merge]")?.disabled === true,
    "① selection resets and footer merge returns to disabled after completion",
  );
  await act(async () => root.unmount());
}

// ② 破坏即红对偶用例 A：未勾选时保持 disabled；勾选后取消勾选立即回到 disabled 且点击零调用。
{
  const spies: Spies = { mergeCalls: [], inspectCalls: [], repairCalls: [], listCalls: 0 };
  const root = await openPreRepairPanel(spies, { backups: [DIRTY_BACKUP_1] });
  const mergeBtn = query<HTMLButtonElement>("[data-footer-merge]");
  const checkBtn = query<HTMLButtonElement>("[data-footer-check-health]");
  ok(mergeBtn?.disabled === true && checkBtn?.disabled === true, "②-a both buttons stay disabled when nothing is checked");
  await act(async () => {
    mergeBtn?.click();
    checkBtn?.click();
  });
  await flush();
  ok(spies.mergeCalls.length === 0 && spies.inspectCalls.length === 0, "②-a clicking disabled buttons triggers zero backend calls");

  const checkbox = query<HTMLInputElement>("[data-pre-repair-check]");
  await act(async () => {
    checkbox?.click();
  });
  await flush();
  ok(query<HTMLButtonElement>("[data-footer-merge]")?.disabled === false, "②-b checking enables footer merge");
  await act(async () => {
    checkbox?.click();
  });
  await flush();
  ok(
    query<HTMLButtonElement>("[data-footer-merge]")?.disabled === true &&
      query<HTMLButtonElement>("[data-footer-check-health]")?.disabled === true,
    "②-b unchecking immediately disables both footer buttons again",
  );
  await act(async () => root.unmount());
}

// ③ 破坏即红对偶用例 B：后端判定不可合并时，前端不预判吞掉，原样透传后端侧别+归因。
{
  const BACKEND_SIDE_REASON =
    "content snapshot unavailable; the merge decision needs both sides readable (backup: event log damaged): /sessions/researcher3.jsonl";
  const ORPHAN_REASON =
    "the original conversation no longer exists — an orphan backup has no main line to merge into";
  const spies: Spies = { mergeCalls: [], inspectCalls: [], repairCalls: [], listCalls: 0 };
  const root = await openPreRepairPanel(spies, {
    backups: [DIRTY_BACKUP_1, ORPHAN_BACKUP],
    mergeImpl: async (dir: string) => {
      if (dir === ORPHAN_BACKUP.dir) throw new Error(ORPHAN_REASON);
      throw new Error(BACKEND_SIDE_REASON);
    },
    inspectImpl: async () => {
      throw new Error("health probe refused: backup sidecar unreadable");
    },
  });

  const checks = queryAll<HTMLInputElement>("[data-pre-repair-check]");
  await act(async () => {
    checks[0]?.click();
    checks[1]?.click();
  });
  await flush();

  // 底部合并：两条都直交后端，后端原因原样展示
  await act(async () => {
    query<HTMLButtonElement>("[data-footer-merge]")?.click();
  });
  await flush();
  await act(async () => {
    dialogConfirm()?.click();
  });
  await flush();
  ok(
    spies.mergeCalls.length === 2 &&
      spies.mergeCalls[0] === DIRTY_BACKUP_1.dir &&
      spies.mergeCalls[1] === ORPHAN_BACKUP.dir,
    `③ frontend delegates every checked row to backend MergePreRepairBackup without stale pre-filtering (${JSON.stringify(spies.mergeCalls)})`,
  );
  const errorBannerText = query(".banner--error")?.textContent ?? "";
  ok(
    errorBannerText.includes("backup: event log damaged"),
    "③ backend side+reason (backup: event log damaged) renders verbatim in panel error banner",
  );
  ok(
    errorBannerText.includes(ORPHAN_REASON),
    "③ backend orphan refusal renders verbatim in panel error banner",
  );
  const failedOutcomes = queryAll(".rc-outcome--failed").map((el) => el.textContent ?? "").join("\n");
  ok(
    failedOutcomes.includes("backup: event log damaged") && failedOutcomes.includes(ORPHAN_REASON),
    "③ per-item failed outcomes carry exact backend refusal reasons (never silent)",
  );

  // 行内合并失败同样落面板错误区（不只留瞬时 toast）
  await act(async () => {
    query<HTMLButtonElement>("[data-pre-repair-merge]")?.click();
  });
  await flush();
  await act(async () => {
    dialogConfirm()?.click();
  });
  await flush();
  ok(
    (query(".banner--error")?.textContent ?? "").includes("backup: event log damaged"),
    "③ inline pre-repair merge failure also persists backend side+reason in the panel error banner",
  );

  // 检查健康失败同样透传后端原因
  await act(async () => {
    queryAll<HTMLInputElement>("[data-pre-repair-check]")[0]?.click();
  });
  await flush();
  await act(async () => {
    query<HTMLButtonElement>("[data-footer-check-health]")?.click();
  });
  await flush();
  ok(
    (query(".banner--error")?.textContent ?? "").includes("health probe refused: backup sidecar unreadable"),
    "③ check-health failure surfaces exact backend error in panel error banner",
  );
  await act(async () => root.unmount());
}

// ④ 同宿主多备份批量勾选：健康检查按宿主路径去重；合并逐 dir 调用且幂等出口文案准确。
{
  const spies: Spies = { mergeCalls: [], inspectCalls: [], repairCalls: [], listCalls: 0 };
  const root = await openPreRepairPanel(spies, {
    backups: [DIRTY_BACKUP_1, DIRTY_BACKUP_2],
    mergeImpl: async (dir: string) =>
      dir === DIRTY_BACKUP_1.dir
        ? { merged: true, grafted: 5, ownerPath: DIRTY_BACKUP_1.ownerPath ?? "", afterMessages: 143 }
        : { merged: false, grafted: 0, ownerPath: DIRTY_BACKUP_2.ownerPath ?? "", afterMessages: 143 },
  });

  const checks = queryAll<HTMLInputElement>("[data-pre-repair-check]");
  await act(async () => {
    checks[0]?.click();
    checks[1]?.click();
  });
  await flush();
  ok((query(".rc-foot__label")?.textContent ?? "").includes("2"), "④ footer shows 2 selected for two checked backups");

  await act(async () => {
    query<HTMLButtonElement>("[data-footer-check-health]")?.click();
  });
  await flush();
  ok(
    spies.inspectCalls.length === 1 && spies.inspectCalls[0] === DIRTY_BACKUP_1.ownerPath,
    `④ check-health deduplicates same ownerPath across multiple selected backups (${JSON.stringify(spies.inspectCalls)})`,
  );

  await act(async () => {
    query<HTMLButtonElement>("[data-footer-merge]")?.click();
  });
  await flush();
  await act(async () => {
    dialogConfirm()?.click();
  });
  await flush();
  ok(
    spies.mergeCalls.length === 2 &&
      spies.mergeCalls[0] === DIRTY_BACKUP_1.dir &&
      spies.mergeCalls[1] === DIRTY_BACKUP_2.dir,
    "④ batch merge calls MergePreRepairBackup once per checked backup dir",
  );
  ok(
    toastText().includes("Grafted 5 messages back into the main line"),
    "④ batch merge toast sums grafted count across backups",
  );
  ok(
    bodyText().includes("The main already contains everything in this backup — nothing to merge"),
    "④ idempotent merged=false row shows honest covered wording (not force-merge skipped wording)",
  );
  ok(
    !bodyText().includes("Skipped (force merge not confirmed)"),
    "④ covered pre-repair outcome never mislabels itself as force-merge skipped",
  );
  await act(async () => root.unmount());
}

// ⑤ 与常规主表共存 + 修复只读边界：
//    有常规副本组且未勾选时主按钮保持「Merge into longest chain」(disabled)；
//    勾选活宿主 pre-repair 后底部主按钮切换「Merge into main」(enabled) 且修复只作用于宿主；
//    仅勾选孤儿 pre-repair 时修复保持 disabled（绝不改写备份目录），合并与健康检查可用。
{
  const spies: Spies = { mergeCalls: [], inspectCalls: [], repairCalls: [], listCalls: 0 };
  const root = await openPreRepairPanel(spies, {
    groups: [MAIN_GROUP],
    backups: [DIRTY_BACKUP_1, ORPHAN_BACKUP],
  });
  const footMergeInitial = query<HTMLButtonElement>("[data-footer-merge]");
  ok(
    (footMergeInitial?.textContent ?? "").includes("Merge into longest chain") && footMergeInitial?.disabled === true,
    "⑤ with main-table groups present and nothing checked, footer keeps disabled longest-chain label",
  );

  const checks = queryAll<HTMLInputElement>("[data-pre-repair-check]");
  // 先只勾选孤儿备份
  await act(async () => {
    checks[1]?.click();
  });
  await flush();
  const repairBtnForOrphan = Array.from(document.querySelectorAll<HTMLButtonElement>(".rc-modal__foot button")).find(
    (b) => b.textContent?.trim() === "repair",
  );
  ok(query<HTMLButtonElement>("[data-footer-merge]")?.disabled === false, "⑤ orphan pre-repair enables merge (backend decides)");
  ok(query<HTMLButtonElement>("[data-footer-check-health]")?.disabled === false, "⑤ orphan pre-repair enables check-health");
  ok(repairBtnForOrphan?.disabled === true, "⑤ orphan pre-repair keeps repair disabled (never mutates backup dir)");

  // 改勾活宿主备份
  await act(async () => {
    checks[1]?.click();
    checks[0]?.click();
  });
  await flush();
  const repairBtnForLive = Array.from(document.querySelectorAll<HTMLButtonElement>(".rc-modal__foot button")).find(
    (b) => b.textContent?.trim() === "repair",
  );
  ok(
    (query<HTMLButtonElement>("[data-footer-merge]")?.textContent ?? "").includes("Merge into main") &&
      query<HTMLButtonElement>("[data-footer-merge]")?.disabled === false,
    "⑤ checking live pre-repair with main groups present switches footer merge to enabled Merge into main",
  );
  ok(repairBtnForLive?.disabled === false, "⑤ live-owner pre-repair enables footer repair for the owner session");
  await act(async () => {
    repairBtnForLive?.click();
  });
  await flush();
  ok(
    spies.repairCalls.length === 1 &&
      spies.repairCalls[0][0] === DIRTY_BACKUP_1.ownerPath &&
      spies.repairCalls[0][3] === false,
    `⑤ footer repair targets only the live owner path without diet (${JSON.stringify(spies.repairCalls)})`,
  );
  await act(async () => root.unmount());
}

console.log(`\ntl1918 pre-repair frontend wiring: ${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
