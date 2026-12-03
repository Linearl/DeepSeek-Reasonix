// Run: node scripts/tsx-test.mjs src/__tests__/pre-repair-scan-tl1919.test.tsx
//
// tl1919 验收钉（对话版本管理面板 —— pre-repair 副本批量 dry-run 扫描预判）：
//  ① 同源一致性（核心）：覆盖可合并 / 已含全部历史 / backup-damaged / owner-dirty /
//     transcript-missing / orphan 六种形态，断言扫描三态与随后实际执行合并逐一对应；
//  ② 破坏即红对偶用例：
//     - (a) 活宿主但后端报 owner-dirty/backup-damaged 仍判不可合并，含降级标记但后端放行
//       仍判可合并（证明前端零自猜、100% 委派 CheckPreRepairMergeability）；
//     - (b) 若把判定换成前端按 view 字段自猜（naiveFrontendGuess），同源一致性校验函数
//       必须立刻判红（检出 backup-damaged / owner-dirty / covered 三类失配）；
//  ③ 「一键只对可合并项执行」+ 徽章刷新：仅对判定可合并项调用 MergePreRepairBackup，
//     不可项与已含项零调用；执行后受影响项自动经后端复扫刷新为「已含全部历史」，汇总条
//     同步更新且一键钮在可合并数归零后收起；
//  ④ 选中项扫描 vs 全量扫描 + 自动展开：勾选部分项只扫勾选项，未勾选扫全部；
//  ⑤ 47 项批量异步扫描 + 进度反馈 + 无后台定时器：打开面板零自动扫描，触发后逐项异步
//     更新进度条，47 项全部落标并打印耗时读数；
//  ⑥ 三语人话文案（zh / zh-TW / en）：全量 reasonCode 均有三语人话，绝不泄漏裸英文内部错。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type {
  AppBindings,
  PreRepairBackupView,
  PreRepairMergeCheckView,
  PreRepairMergeView,
} from "../lib/bridge";
import {
  formatPreRepairScanBadge,
  formatPreRepairScanReason,
  normalizePreRepairScanStatus,
} from "../lib/preRepairMergeScan";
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

function dialogConfirm(): HTMLButtonElement | undefined {
  const actions = document.querySelector<HTMLElement>(".reasonix-confirm-dialog__actions");
  const buttons = actions?.querySelectorAll<HTMLButtonElement>("button");
  return buttons && buttons.length > 0 ? buttons[buttons.length - 1] : undefined;
}

// 构造 6 形态测试样本（均挂载同一套模拟后端权威表，确保 Check 与 Merge 严格同源）。
const SAMPLE_MERGEABLE: PreRepairBackupView = {
  dir: "/sessions/conv-mergeable.pre-repair-20261201T100000",
  transcript: "/sessions/conv-mergeable.pre-repair-20261201T100000/conv-mergeable.jsonl",
  ownerPath: "/sessions/conv-mergeable.jsonl",
  spliced: true,
  splicedBy: "auto",
  splicedDegraded: "backup",
  label: "conv-mergeable",
  stamp: "20261201T100000",
  bytes: 120_000,
  files: 3,
  modifiedAt: "2026-12-01T10:00:00Z",
};

const SAMPLE_MERGEABLE_2: PreRepairBackupView = {
  dir: "/sessions/conv-mergeable-2.pre-repair-20261201T103000",
  transcript: "/sessions/conv-mergeable-2.pre-repair-20261201T103000/conv-mergeable-2.jsonl",
  ownerPath: "/sessions/conv-mergeable-2.jsonl",
  label: "conv-mergeable-2",
  stamp: "20261201T103000",
  bytes: 80_000,
  files: 3,
  modifiedAt: "2026-12-01T10:30:00Z",
};

const SAMPLE_COVERED: PreRepairBackupView = {
  dir: "/sessions/conv-covered.pre-repair-20261201T110000",
  transcript: "/sessions/conv-covered.pre-repair-20261201T110000/conv-covered.jsonl",
  ownerPath: "/sessions/conv-covered.jsonl",
  label: "conv-covered",
  stamp: "20261201T110000",
  bytes: 64_000,
  files: 3,
  modifiedAt: "2026-12-01T11:00:00Z",
};

const SAMPLE_BACKUP_DAMAGED: PreRepairBackupView = {
  dir: "/sessions/conv-bdam.pre-repair-20261201T120000",
  transcript: "/sessions/conv-bdam.pre-repair-20261201T120000/conv-bdam.jsonl",
  ownerPath: "/sessions/conv-bdam.jsonl",
  label: "conv-bdam",
  stamp: "20261201T120000",
  bytes: 96_000,
  files: 3,
  modifiedAt: "2026-12-01T12:00:00Z",
};

const SAMPLE_OWNER_DIRTY: PreRepairBackupView = {
  dir: "/sessions/conv-odirty.pre-repair-20261201T130000",
  transcript: "/sessions/conv-odirty.pre-repair-20261201T130000/conv-odirty.jsonl",
  ownerPath: "/sessions/conv-odirty.jsonl",
  label: "conv-odirty",
  stamp: "20261201T130000",
  bytes: 48_000,
  files: 3,
  modifiedAt: "2026-12-01T13:00:00Z",
};

const SAMPLE_TRANSCRIPT_MISSING: PreRepairBackupView = {
  dir: "/sessions/conv-missing.pre-repair-20261201T140000",
  transcript: "",
  ownerPath: "/sessions/conv-missing.jsonl",
  label: "conv-missing",
  stamp: "20261201T140000",
  bytes: 2_048,
  files: 1,
  modifiedAt: "2026-12-01T14:00:00Z",
};

const SAMPLE_ORPHAN: PreRepairBackupView = {
  dir: "/sessions/conv-orphan.pre-repair-20261201T150000",
  transcript: "/sessions/conv-orphan.pre-repair-20261201T150000/conv-orphan.jsonl",
  ownerPath: "",
  label: "conv-orphan",
  stamp: "20261201T150000",
  bytes: 16_384,
  files: 2,
  modifiedAt: "2026-12-01T15:00:00Z",
};

type BackendRowState =
  | { kind: "mergeable"; grafted: number; ownerMessages: number; ownerPath: string }
  | { kind: "covered"; ownerMessages: number; ownerPath: string }
  | { kind: "blocked"; side: string; reasonCode: string; reasonDetail: string };

/** createAuthoritativeBackend models the real Go SSOT: CheckPreRepairMergeability
 *  and MergePreRepairBackup read the exact same state table, and merging a
 *  mergeable entry flips it to covered (idempotent). */
function createAuthoritativeBackend(initial: Map<string, BackendRowState>) {
  const state = new Map(initial);
  const checkCalls: string[] = [];
  const mergeCalls: string[] = [];

  const check = async (dir: string): Promise<PreRepairMergeCheckView> => {
    checkCalls.push(dir);
    const entry = state.get(dir);
    if (!entry) {
      return {
        dir,
        status: "blocked",
        grafted: 0,
        ownerMessages: 0,
        side: "backup",
        reasonCode: "invalid-path",
        reasonDetail: "unknown backup dir",
      };
    }
    if (entry.kind === "mergeable") {
      return {
        dir,
        status: "mergeable",
        grafted: entry.grafted,
        ownerMessages: entry.ownerMessages,
        ownerPath: entry.ownerPath,
      };
    }
    if (entry.kind === "covered") {
      return {
        dir,
        status: "covered",
        grafted: 0,
        ownerMessages: entry.ownerMessages,
        ownerPath: entry.ownerPath,
      };
    }
    return {
      dir,
      status: "blocked",
      grafted: 0,
      ownerMessages: 0,
      side: entry.side,
      reasonCode: entry.reasonCode,
      reasonDetail: entry.reasonDetail,
    };
  };

  const merge = async (dir: string): Promise<PreRepairMergeView> => {
    mergeCalls.push(dir);
    const entry = state.get(dir);
    if (!entry || entry.kind === "blocked") {
      throw new Error(entry?.kind === "blocked" ? entry.reasonDetail : "unknown backup dir");
    }
    if (entry.kind === "covered") {
      return { merged: false, grafted: 0, ownerPath: entry.ownerPath, afterMessages: entry.ownerMessages };
    }
    const after = entry.ownerMessages + entry.grafted;
    const grafted = entry.grafted;
    const ownerPath = entry.ownerPath;
    state.set(dir, { kind: "covered", ownerMessages: after, ownerPath });
    return { merged: true, grafted, ownerPath, afterMessages: after };
  };

  return { state, checkCalls, mergeCalls, check, merge };
}

function stubBridge(
  backups: PreRepairBackupView[],
  opts: {
    checkImpl: (dir: string) => Promise<PreRepairMergeCheckView>;
    mergeImpl: (dir: string) => Promise<PreRepairMergeView>;
  },
) {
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
    CheckPreRepairMergeability: opts.checkImpl,
    MergePreRepairBackup: opts.mergeImpl,
    InspectSessionHealthFor: async (path: string) => ({ path, healthy: true }),
    RepairSessionFor: async (path: string) => ({ path, healthy: true, repaired: false, actions: [] }),
  };
  window.go = {
    main: {
      App: base as unknown as AppBindings,
    },
  } as typeof window.go;
}

async function mountAndOpen(
  backups: PreRepairBackupView[],
  opts: Parameters<typeof stubBridge>[1],
  locale: "en" | "zh" | "zh-TW" = "en",
  expandPreRepair = true,
) {
  stubBridge(backups, opts);
  const langTag = locale === "zh" ? "zh-CN" : locale === "zh-TW" ? "zh-TW" : "en-US";
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: langTag });
  await preloadLocale(locale);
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
    buttonByText(locale === "zh" ? "管理会话副本" : locale === "zh-TW" ? "管理工作階段副本" : "Manage session copies")?.click();
  });
  await flush();
  if (expandPreRepair) {
    await act(async () => {
      query<HTMLButtonElement>("[data-pre-repair-toggle]")?.click();
    });
    await flush();
  }
  return root;
}

console.log("\ntl1919 pre-repair batch dry-run mergeability scan");

// ① + ② 同源一致性（6 形态）+ 破坏即红对偶（前端自猜必红）
{
  const backups = [
    SAMPLE_MERGEABLE,
    SAMPLE_COVERED,
    SAMPLE_BACKUP_DAMAGED,
    SAMPLE_OWNER_DIRTY,
    SAMPLE_TRANSCRIPT_MISSING,
    SAMPLE_ORPHAN,
  ];
  const truth = new Map<string, BackendRowState>([
    [SAMPLE_MERGEABLE.dir, { kind: "mergeable", grafted: 6, ownerMessages: 40, ownerPath: SAMPLE_MERGEABLE.ownerPath! }],
    [SAMPLE_COVERED.dir, { kind: "covered", ownerMessages: 30, ownerPath: SAMPLE_COVERED.ownerPath! }],
    [
      SAMPLE_BACKUP_DAMAGED.dir,
      {
        kind: "blocked",
        side: "backup",
        reasonCode: "backup-damaged",
        reasonDetail: "content snapshot unavailable; the merge decision needs both sides readable (backup: event log damaged)",
      },
    ],
    [
      SAMPLE_OWNER_DIRTY.dir,
      {
        kind: "blocked",
        side: "owner",
        reasonCode: "owner-dirty",
        reasonDetail: "content snapshot unavailable (main line: non-deterministic transcript normalization mismatch)",
      },
    ],
    [
      SAMPLE_TRANSCRIPT_MISSING.dir,
      {
        kind: "blocked",
        side: "backup",
        reasonCode: "transcript-missing",
        reasonDetail: "this backup has no main transcript inside to merge",
      },
    ],
    [
      SAMPLE_ORPHAN.dir,
      {
        kind: "blocked",
        side: "owner",
        reasonCode: "orphan",
        reasonDetail: "the original conversation no longer exists — an orphan backup has no main line to merge into",
      },
    ],
  ]);

  const backend = createAuthoritativeBackend(truth);
  const root = await mountAndOpen(backups, { checkImpl: backend.check, mergeImpl: backend.merge }, "zh", false);

  // 打开面板零自动扫描（无后台定时器）
  ok(backend.checkCalls.length === 0, "① opening panel triggers zero automatic scans (user-triggered only)");

  // 点击扫描钮（列表折叠时自动展开）
  const scanBtn = query<HTMLButtonElement>("[data-pre-repair-scan]");
  ok(Boolean(scanBtn) && (scanBtn?.textContent ?? "").includes("扫描可合并性"), "① scan button renders in zh");
  await act(async () => {
    scanBtn?.click();
  });
  await flush(30);

  ok(
    backend.checkCalls.length === backups.length,
    `① scan delegates all 6 backups to backend CheckPreRepairMergeability (${backend.checkCalls.length}/6)`,
  );
  ok(Boolean(query("[data-pre-repair-list]")), "① clicking scan auto-expands pre-repair list to show inline badges");

  // 汇总条读数
  const summaryText = query("[data-pre-repair-scan-summary]")?.textContent ?? "";
  ok(
    summaryText.includes("1 可合并") && summaryText.includes("4 不可合并") && summaryText.includes("1 已含全部历史"),
    `① summary bar shows exact 3-state counts (${summaryText.trim()})`,
  );

  // 行内徽章与真实合并逐一核对同源一致性
  const rows = queryAll<HTMLLIElement>("[data-pre-repair-list] > li");
  const scannedVerdicts = new Map<string, string>();
  for (let i = 0; i < backups.length; i += 1) {
    const verdictEl = rows[i]?.querySelector<HTMLElement>("[data-pre-repair-verdict]");
    const status = verdictEl?.getAttribute("data-pre-repair-verdict") ?? "";
    scannedVerdicts.set(backups[i].dir, status);
  }
  ok(scannedVerdicts.get(SAMPLE_MERGEABLE.dir) === "mergeable", "① mergeable row (even with splicedDegraded) gets mergeable badge");
  ok(scannedVerdicts.get(SAMPLE_COVERED.dir) === "covered", "① covered row gets covered badge");
  ok(scannedVerdicts.get(SAMPLE_BACKUP_DAMAGED.dir) === "blocked", "① backup-damaged row gets blocked badge");
  ok(scannedVerdicts.get(SAMPLE_OWNER_DIRTY.dir) === "blocked", "① owner-dirty row gets blocked badge");
  ok(scannedVerdicts.get(SAMPLE_TRANSCRIPT_MISSING.dir) === "blocked", "① transcript-missing row gets blocked badge");
  ok(scannedVerdicts.get(SAMPLE_ORPHAN.dir) === "blocked", "① orphan row gets blocked badge");

  // 中文模式下绝不出现裸英文内部错
  const listText = query("[data-pre-repair-list]")?.textContent ?? "";
  ok(
    !listText.includes("content snapshot unavailable") &&
      !listText.includes("event log damaged") &&
      !listText.includes("non-deterministic") &&
      !listText.includes("orphan backup"),
    "① zh inline badges contain zero raw English internal error strings",
  );
  ok(
    listText.includes("备份事件日志已损坏") &&
      listText.includes("主线存在未验证的格式变更") &&
      listText.includes("备份内缺少主线对话记录文件") &&
      listText.includes("原对话已不存在"),
    "① zh inline badges show clear humanized Chinese reasons for every blocked shape",
  );

  // 逐一与实际 MergePreRepairBackup 核对同源一致性
  const parityCheck = async (predictor: (v: PreRepairBackupView) => string) => {
    const probeBackend = createAuthoritativeBackend(truth);
    const mismatches: string[] = [];
    for (const v of backups) {
      const predicted = predictor(v);
      try {
        const res = await probeBackend.merge(v.dir);
        const actual = res.merged ? "mergeable" : "covered";
        if (predicted !== actual) mismatches.push(`${v.label}: predicted=${predicted}, actual=${actual}`);
      } catch {
        if (predicted !== "blocked") mismatches.push(`${v.label}: predicted=${predicted}, actual=blocked`);
      }
    }
    return mismatches;
  };

  const realMismatches = await parityCheck((v) => scannedVerdicts.get(v.dir) ?? "");
  ok(realMismatches.length === 0, `① real scan verdicts match actual merge 6/6 with zero drift (${JSON.stringify(realMismatches)})`);

  // ② 破坏即红对偶：把扫描判定替换成前端按 view 字段自猜（不调后端），一致性用例必须立刻变红！
  const naiveFrontendGuess = (v: PreRepairBackupView): string => {
    if (!v.ownerPath || v.ownerArchived || !v.transcript) return "blocked";
    return "mergeable";
  };
  const naiveMismatches = await parityCheck(naiveFrontendGuess);
  ok(
    naiveMismatches.length === 3 &&
      naiveMismatches.some((m) => m.includes("conv-bdam")) &&
      naiveMismatches.some((m) => m.includes("conv-odirty")) &&
      naiveMismatches.some((m) => m.includes("conv-covered")),
    `② tamper-fails-red dual: replacing backend scan with frontend guessing immediately fails parity (${naiveMismatches.length} mismatches caught)`,
  );

  await act(async () => root.unmount());
}

// ③ 「一键只对可合并项执行」+ 执行后徽章刷新（不可项与已含项零调用）
{
  const backups = [
    SAMPLE_MERGEABLE,
    SAMPLE_MERGEABLE_2,
    SAMPLE_COVERED,
    SAMPLE_BACKUP_DAMAGED,
    SAMPLE_ORPHAN,
  ];
  const truth = new Map<string, BackendRowState>([
    [SAMPLE_MERGEABLE.dir, { kind: "mergeable", grafted: 6, ownerMessages: 40, ownerPath: SAMPLE_MERGEABLE.ownerPath! }],
    [SAMPLE_MERGEABLE_2.dir, { kind: "mergeable", grafted: 3, ownerMessages: 25, ownerPath: SAMPLE_MERGEABLE_2.ownerPath! }],
    [SAMPLE_COVERED.dir, { kind: "covered", ownerMessages: 30, ownerPath: SAMPLE_COVERED.ownerPath! }],
    [
      SAMPLE_BACKUP_DAMAGED.dir,
      { kind: "blocked", side: "backup", reasonCode: "backup-damaged", reasonDetail: "backup: event log damaged" },
    ],
    [
      SAMPLE_ORPHAN.dir,
      { kind: "blocked", side: "owner", reasonCode: "orphan", reasonDetail: "orphan backup" },
    ],
  ]);

  const backend = createAuthoritativeBackend(truth);
  const root = await mountAndOpen(backups, { checkImpl: backend.check, mergeImpl: backend.merge }, "en", true);

  await act(async () => {
    query<HTMLButtonElement>("[data-pre-repair-scan]")?.click();
  });
  await flush(30);

  const mergeMergeableBtn = query<HTMLButtonElement>("[data-pre-repair-merge-mergeable]");
  ok(
    Boolean(mergeMergeableBtn) && (mergeMergeableBtn?.textContent ?? "").includes("Merge mergeable only (2)"),
    `③ one-click mergeable button renders with count 2 (${mergeMergeableBtn?.textContent})`,
  );

  // 点击一键只对可合并项执行 → 确认弹窗 → 只合并 2 个可合并项
  await act(async () => {
    mergeMergeableBtn?.click();
  });
  await flush();
  await act(async () => {
    dialogConfirm()?.click();
  });
  await flush(30);

  ok(
    backend.mergeCalls.length === 2 &&
      backend.mergeCalls.includes(SAMPLE_MERGEABLE.dir) &&
      backend.mergeCalls.includes(SAMPLE_MERGEABLE_2.dir) &&
      !backend.mergeCalls.includes(SAMPLE_COVERED.dir) &&
      !backend.mergeCalls.includes(SAMPLE_BACKUP_DAMAGED.dir) &&
      !backend.mergeCalls.includes(SAMPLE_ORPHAN.dir),
    `③ one-click merge calls MergePreRepairBackup ONLY for the 2 mergeable items (${JSON.stringify(backend.mergeCalls)})`,
  );

  // 执行后徽章自动刷新：两项 mergeable 转为 covered，汇总条更新为 0 mergeable / 2 blocked / 3 covered
  const rowsAfter = queryAll<HTMLLIElement>("[data-pre-repair-list] > li");
  const v0 = rowsAfter[0]?.querySelector<HTMLElement>("[data-pre-repair-verdict]")?.getAttribute("data-pre-repair-verdict");
  const v1 = rowsAfter[1]?.querySelector<HTMLElement>("[data-pre-repair-verdict]")?.getAttribute("data-pre-repair-verdict");
  const v3 = rowsAfter[3]?.querySelector<HTMLElement>("[data-pre-repair-verdict]")?.getAttribute("data-pre-repair-verdict");
  ok(v0 === "covered" && v1 === "covered", `③ merged rows refresh their badges to covered (got ${v0}, ${v1})`);
  ok(v3 === "blocked", `③ untouched blocked row keeps its blocked badge (got ${v3})`);

  const summaryAfter = query("[data-pre-repair-scan-summary]")?.textContent ?? "";
  ok(
    summaryAfter.includes("0 mergeable") && summaryAfter.includes("2 blocked") && summaryAfter.includes("3 already covered"),
    `③ summary bar refreshes to 0 mergeable / 2 blocked / 3 already covered (${summaryAfter.trim()})`,
  );
  ok(
    !query("[data-pre-repair-merge-mergeable]"),
    "③ one-click mergeable button hides once mergeable count reaches 0",
  );

  await act(async () => root.unmount());
}

// ④ 选中项扫描：只扫勾选的那 2 条
{
  const backups = [SAMPLE_MERGEABLE, SAMPLE_COVERED, SAMPLE_BACKUP_DAMAGED];
  const truth = new Map<string, BackendRowState>([
    [SAMPLE_MERGEABLE.dir, { kind: "mergeable", grafted: 4, ownerMessages: 20, ownerPath: SAMPLE_MERGEABLE.ownerPath! }],
    [SAMPLE_COVERED.dir, { kind: "covered", ownerMessages: 20, ownerPath: SAMPLE_COVERED.ownerPath! }],
    [
      SAMPLE_BACKUP_DAMAGED.dir,
      { kind: "blocked", side: "backup", reasonCode: "backup-damaged", reasonDetail: "backup: event log damaged" },
    ],
  ]);
  const backend = createAuthoritativeBackend(truth);
  const root = await mountAndOpen(backups, { checkImpl: backend.check, mergeImpl: backend.merge }, "en", true);

  const checks = queryAll<HTMLInputElement>("[data-pre-repair-check]");
  await act(async () => {
    checks[0]?.click();
    checks[2]?.click();
  });
  await flush();

  const scanBtn = query<HTMLButtonElement>("[data-pre-repair-scan]");
  ok((scanBtn?.textContent ?? "").includes("Scan mergeability (2)"), `④ scan button adapts label to selected count (${scanBtn?.textContent})`);

  await act(async () => {
    scanBtn?.click();
  });
  await flush(30);

  ok(
    backend.checkCalls.length === 2 &&
      backend.checkCalls[0] === SAMPLE_MERGEABLE.dir &&
      backend.checkCalls[1] === SAMPLE_BACKUP_DAMAGED.dir,
    `④ selected scan checks only the 2 checked dirs (${JSON.stringify(backend.checkCalls)})`,
  );

  await act(async () => root.unmount());
}

// ⑤ 47 项批量异步扫描 + 进度反馈 + 耗时读数
{
  const total = 47;
  const backups: PreRepairBackupView[] = [];
  const truth = new Map<string, BackendRowState>();
  for (let i = 0; i < total; i += 1) {
    const label = `batch-${String(i).padStart(2, "0")}`;
    const dir = `/sessions/${label}.pre-repair-20261201T100000`;
    const isOrphan = i % 4 === 2;
    backups.push({
      dir,
      transcript: `${dir}/${label}.jsonl`,
      ownerPath: isOrphan ? "" : `/sessions/${label}.jsonl`,
      label,
      stamp: "20261201T100000",
      bytes: 16_384,
      files: 3,
      modifiedAt: "2026-12-01T10:00:00Z",
    });
    if (i % 4 === 0) {
      truth.set(dir, { kind: "mergeable", grafted: 2, ownerMessages: 10, ownerPath: `/sessions/${label}.jsonl` });
    } else if (i % 4 === 1) {
      truth.set(dir, { kind: "covered", ownerMessages: 10, ownerPath: `/sessions/${label}.jsonl` });
    } else if (i % 4 === 2) {
      truth.set(dir, { kind: "blocked", side: "owner", reasonCode: "orphan", reasonDetail: "orphan" });
    } else {
      truth.set(dir, { kind: "blocked", side: "backup", reasonCode: "backup-damaged", reasonDetail: "damaged" });
    }
  }

  let releaseFirst: (() => void) | null = null;
  const backend = createAuthoritativeBackend(truth);
  const root = await mountAndOpen(
    backups,
    {
      checkImpl: async (dir: string) => {
        if (backend.checkCalls.length === 0) {
          await new Promise<void>((resolve) => {
            releaseFirst = resolve;
          });
        }
        return backend.check(dir);
      },
      mergeImpl: backend.merge,
    },
    "en",
    true,
  );

  const startedAt = performance.now();
  await act(async () => {
    query<HTMLButtonElement>("[data-pre-repair-scan]")?.click();
  });
  await flush();

  // 在途时进度反馈可见且按钮防重入
  const progressInFlight = query("[data-pre-repair-scan-progress]")?.textContent ?? "";
  ok(
    progressInFlight.includes("0/47") && query<HTMLButtonElement>("[data-pre-repair-scan]")?.disabled === true,
    `⑤ 47-item scan displays live progress while in-flight (${progressInFlight.trim()})`,
  );

  // 放行全部 47 项
  await act(async () => {
    releaseFirst?.();
  });
  for (let tick = 0; tick < 20; tick += 1) {
    await flush(15);
    if (!query("[data-pre-repair-scan-progress]") && backend.checkCalls.length === total) break;
  }
  const elapsedMs = Math.round(performance.now() - startedAt);
  process.stdout.write(`  INFO  47-item frontend async batch scan completed in ${elapsedMs}ms (mocked backend)\n`);

  ok(backend.checkCalls.length === 47, `⑤ all 47 items scanned asynchronously (${backend.checkCalls.length}/47)`);
  ok(!query("[data-pre-repair-scan-progress]"), "⑤ progress line clears upon scan completion");
  const summary47 = query("[data-pre-repair-scan-summary]")?.textContent ?? "";
  ok(
    summary47.includes("12 mergeable") && summary47.includes("23 blocked") && summary47.includes("12 already covered"),
    `⑤ 47-item summary counts accurate (${summary47.trim()})`,
  );
  ok(
    queryAll("[data-pre-repair-verdict]").length === 47,
    `⑤ all 47 rows render inline verdict badges (${queryAll("[data-pre-repair-verdict]").length}/47)`,
  );

  await act(async () => root.unmount());
}

// ⑥ 三语人话文案完整性 + 零裸英文内部错泄漏
{
  const requiredKeys = [
    "settings.recoveryCopiesPreRepairScanBtn",
    "settings.recoveryCopiesPreRepairScanSelectedBtn",
    "settings.recoveryCopiesPreRepairScanHint",
    "settings.recoveryCopiesPreRepairScanProgress",
    "settings.recoveryCopiesPreRepairScanSummary",
    "settings.recoveryCopiesPreRepairMergeMergeable",
    "settings.recoveryCopiesPreRepairMergeMergeableHint",
    "settings.recoveryCopiesPreRepairVerdictMergeable",
    "settings.recoveryCopiesPreRepairVerdictCovered",
    "settings.recoveryCopiesPreRepairVerdictBlocked",
    "settings.recoveryCopiesPreRepairReasonOrphan",
    "settings.recoveryCopiesPreRepairReasonOwnerArchived",
    "settings.recoveryCopiesPreRepairReasonTranscriptMissing",
    "settings.recoveryCopiesPreRepairReasonInvalidPath",
    "settings.recoveryCopiesPreRepairReasonOwnerDamaged",
    "settings.recoveryCopiesPreRepairReasonBackupDamaged",
    "settings.recoveryCopiesPreRepairReasonBothDamaged",
    "settings.recoveryCopiesPreRepairReasonOwnerUnreadable",
    "settings.recoveryCopiesPreRepairReasonBackupUnreadable",
    "settings.recoveryCopiesPreRepairReasonBothUnreadable",
    "settings.recoveryCopiesPreRepairReasonOwnerDirty",
    "settings.recoveryCopiesPreRepairReasonBackupDirty",
    "settings.recoveryCopiesPreRepairReasonBothDirty",
    "settings.recoveryCopiesPreRepairReasonOwnerDigestFailed",
    "settings.recoveryCopiesPreRepairReasonBackupDigestFailed",
    "settings.recoveryCopiesPreRepairReasonBothDigestFailed",
    "settings.recoveryCopiesPreRepairReasonBothRefused",
    "settings.recoveryCopiesPreRepairReasonUnrelated",
    "settings.recoveryCopiesPreRepairReasonFallback",
  ];
  const enMap = en as Record<string, string>;
  const zhMap = zh as Record<string, string>;
  const zhTWMap = zhTW as Record<string, string>;
  const missingEn = requiredKeys.filter((k) => !enMap[k]);
  const missingZh = requiredKeys.filter((k) => !zhMap[k]);
  const missingZhTW = requiredKeys.filter((k) => !zhTWMap[k]);
  ok(
    missingEn.length === 0 && missingZh.length === 0 && missingZhTW.length === 0,
    `⑥ all ${requiredKeys.length} i18n keys present in en/zh/zh-TW (missing: en=${missingEn.length}, zh=${missingZh.length}, zh-TW=${missingZhTW.length})`,
  );

  const allReasonCodes = [
    "orphan",
    "owner-archived",
    "transcript-missing",
    "invalid-path",
    "not-pre-repair",
    "outside-session-dirs",
    "owner-damaged",
    "backup-damaged",
    "both-damaged",
    "owner-unreadable",
    "backup-unreadable",
    "both-unreadable",
    "owner-dirty",
    "backup-dirty",
    "both-dirty",
    "owner-digest-failed",
    "backup-digest-failed",
    "both-digest-failed",
    "both-refused",
    "unrelated",
    "unknown-raw-code",
  ];
  const tZh = (k: string) => zhMap[k] ?? k;
  const tZhTW = (k: string) => zhTWMap[k] ?? k;
  const tEn = (k: string) => enMap[k] ?? k;

  let leakedRaw = false;
  for (const code of allReasonCodes) {
    const verdict: PreRepairMergeCheckView = {
      dir: "/sessions/x.pre-repair-20261201T000000",
      status: "blocked",
      grafted: 0,
      ownerMessages: 0,
      reasonCode: code,
      reasonDetail: "RAW_INTERNAL_ENG_ERROR: content snapshot unavailable (fail-closed)",
    };
    const rZh = formatPreRepairScanReason(verdict, tZh);
    const rZhTW = formatPreRepairScanReason(verdict, tZhTW);
    const rEn = formatPreRepairScanReason(verdict, tEn);
    const bZh = formatPreRepairScanBadge(verdict, tZh);
    if (
      rZh.includes("RAW_INTERNAL_ENG_ERROR") ||
      rZhTW.includes("RAW_INTERNAL_ENG_ERROR") ||
      rEn.includes("RAW_INTERNAL_ENG_ERROR") ||
      bZh.includes("RAW_INTERNAL_ENG_ERROR") ||
      /[a-zA-Z]{4,}/.test(rZh) ||
      /[a-zA-Z]{4,}/.test(rZhTW)
    ) {
      leakedRaw = true;
    }
  }
  ok(!leakedRaw, "⑥ all 21 reason codes map to humanized zh/zh-TW/en copy with zero raw English internal error leakage");
  ok(
    normalizePreRepairScanStatus("unexpected-status") === "blocked",
    "⑥ unknown backend status fails closed to blocked (never silently mergeable)",
  );
}

console.log(`\ntl1919 pre-repair mergeability scan: ${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
