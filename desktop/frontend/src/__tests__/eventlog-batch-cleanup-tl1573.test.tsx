// Run: tsx src/__tests__/eventlog-batch-cleanup-tl1573.test.tsx
//
// tl1573: 会话存储页的「schema-2 批量清理」按钮——渲染层验收钉四点：
//  ① 入口按钮以「schema-2 批量清理」可见（清理动作在页面上读得出来）；
//  ② 点击触发清理流程：先 plan（只读清单），确认层逐行列出将删文件与体量；
//  ③ 危险操作带确认：执行键在归零门/将删清单俱全时才出现，未确认不 run；
//  ④ run 后结果可见（删除份数+释放体量+失败数），plan 被拒（仍有未迁移）
//     时只给关闭不给删除键。
// tl1573-r2（20261114 用户实测三缺陷返修）追加钉：
//  ⑧⑨ 缺陷①复现钉——同卡迁移段的 nil-slice wire（`sessions: null`，Go nil
//      slice 序列化形态）不得崩渲染（原样即「扫描后页面加载失败」P1）。
//  ⑩⑪⑫ 缺陷③——清理结果改模态面板+表格（标题/时间/体积/状态），旧后端
//      无 rows 时由 plan 清单合成行（nil 家族防线）。
// tl1595（20261115 包93 复验回归补钉）追加钉：
//  ⑭ 干净 plan 的 wire 无 error 键（Go error,omitempty 成功省键）→ 确认按钮
//      必须渲染——修复前 `plan.error === ""` 对 undefined 判 false，按钮永不
//      出现=清理入口不可达（复验 06-confirm-btn-missing.png）；
//  ⑮ 负钉：plan 带非空 error → 错误展示+不给删除键+run 不触达（error 路径
//      零回退）。
// 后端语义（倒序删/保留最近一份/归零门/互斥）由 desktop/dag_backup_cleanup_test.go
// 覆盖；源码契约（挂载位置/键面）由 eventlog-backup-cleanup.test.ts 钉住。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import type { EventLogBackupCleanupPlanView, EventLogBackupCleanupRunView, EventLogMigrationScanView } from "../lib/bridge";
import type { Translator } from "../lib/i18n";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { pretendToBeVisual: true, url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "en-US" });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.localStorage = dom.window.localStorage;

const { EventLogBackupCleanupSection } = await import("../components/EventLogBackupCleanupSection");
const { LocaleProvider, useT } = await import("../lib/i18n");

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

function bodyText(): string {
  return document.body.textContent || "";
}

const PLAN_OK: EventLogBackupCleanupPlanView = {
  backups: [
    { path: "/sessions/a.jsonl.dagbak-tl1227", bytes: 300, modifiedAt: 1793000000000 },
    { path: "/sessions/b.jsonl.dagbak-tl1227", bytes: 500, modifiedAt: 1793007200000 },
  ],
  deletable: [{ path: "/sessions/a.jsonl.dagbak-tl1227", bytes: 300, modifiedAt: 1793000000000 }],
  keepPath: "/sessions/b.jsonl.dagbak-tl1227",
  keepBytes: 500,
  deleteBytes: 300,
  remainingMigrations: 0,
  // tl1595 勘误：此处带 error: "" 并非「后端真实形态」——Go 侧 Error 带
  // error,omitempty（dag_migration.go），成功时整个键缺席=前端读 undefined。
  // 保留显式空串形态（旧假说下的 wire 也算成功），无键形态由 ⑭ 专钉。
  error: "",
};

const RUN_OK: EventLogBackupCleanupRunView = { deleted: 1, deletedBytes: 300, failed: 0, keptPath: "/sessions/b.jsonl.dagbak-tl1227" };

type Spies = {
  planCalls: number;
  runCalls: number;
};

function stubBridge(overrides: { plan?: () => EventLogBackupCleanupPlanView; run?: () => Promise<EventLogBackupCleanupRunView> }, spies: Spies) {
  window.go = {
    main: {
      App: {
        PlanEventLogBackupCleanup: async () => {
          spies.planCalls += 1;
          return overrides.plan ? overrides.plan() : PLAN_OK;
        },
        RunEventLogBackupCleanup: async () => {
          spies.runCalls += 1;
          if (overrides.run) return await overrides.run();
          return RUN_OK;
        },
      } as unknown as AppBindingsLike,
    },
  } as typeof window.go;
}

type AppBindingsLike = Record<string, unknown>;

/** The section takes a Translator prop; wrap it the way the lab card hosts it. */
function Host() {
  const t = useT();
  return <EventLogBackupCleanupSection t={t as Translator} busy={false} />;
}

async function mount(spies: Spies, overrides: { plan?: () => EventLogBackupCleanupPlanView; run?: () => Promise<EventLogBackupCleanupRunView> } = {}): Promise<Root> {
  stubBridge(overrides, spies);
  const root = createRoot(installDom());
  await act(async () => {
    root.render(<LocaleProvider><Host /></LocaleProvider>);
  });
  await flush();
  return root;
}

console.log("\nDAG batch cleanup button (tl1573)");

// ① 入口可见 + ② 点击触发流程（plan → 逐行确认）。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies);
  const entry = buttonByText("Schema-2 batch cleanup");
  ok(Boolean(entry), "① the entry button reads as Schema-2 batch cleanup");
  ok(Boolean(entry?.disabled === false), "① the entry is clickable");
  await act(async () => { entry?.click(); });
  await flush();
  ok(spies.planCalls === 1, "② the click plans first (one read-only scan)");
  const confirmBox = document.querySelector("[data-eventlog-backup-cleanup-confirm]");
  ok(Boolean(confirmBox), "② the confirm step renders");
  ok(bodyText().includes("/sessions/a.jsonl.dagbak-tl1227"), "② the confirm lists each deletable file by path");
  ok(bodyText().includes("300 B"), "② the confirm shows per-file size");
  ok(bodyText().includes("keeping the newest"), "② the keep-newest rule stays visible at the confirm step");
  ok(spies.runCalls === 0, "③ nothing is deleted before the explicit confirm click");
  // ③ 确认键出现 → 点击执行 → ④ 结果可见。
  const runButton = buttonByText("Delete 1 old backup(s)");
  ok(Boolean(runButton), "③ the run button names the delete count");
  await act(async () => { runButton?.click(); });
  await flush();
  ok(spies.runCalls === 1, "③ the confirmed click runs the cleanup exactly once");
  const resultBox = document.querySelector("[data-eventlog-backup-cleanup-result]");
  ok(Boolean(resultBox), "④ the receipt renders after the run");
  ok(bodyText().includes("1") && bodyText().includes("300 B"), "④ the receipt names the deleted count and freed size");
  await act(async () => root.unmount());
}

// ⑤ 归零门拒绝：仍有未迁移时只给关闭，不给删除键。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    plan: () => ({ ...PLAN_OK, remainingMigrations: 2 }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  ok(bodyText().includes("not migrated yet"), "⑤ the blocked reason names the un-migrated sessions");
  ok(!buttonByText("Delete 1 old backup(s)"), "⑤ no delete button is offered while the gate refuses");
  ok(spies.runCalls === 0, "⑤ the gate refusal keeps the run untouched");
  await act(async () => root.unmount());
}

// ⑥ 无可删清单（不足两份）时同样不给删除键。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    plan: () => ({ ...PLAN_OK, deletable: [] }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  ok(bodyText().includes("Nothing to clean up"), "⑥ the nothing-to-clean state is named");
  ok(!buttonByText("Delete 1 old backup(s)"), "⑥ no delete button without a deletable list");
  ok(spies.runCalls === 0, "⑥ the run stays untouched");
  await act(async () => root.unmount());
}

// ⑦ run 失败可见（失败计数进回执，不静默）。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    run: async () => ({ deleted: 0, deletedBytes: 0, failed: 1 }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  await act(async () => { buttonByText("Delete 1 old backup(s)")?.click(); });
  await flush();
  ok(bodyText().includes("1 failed"), "⑦ a failed run names the failure count in the receipt");
  await act(async () => root.unmount());
}

// ⑧ tl1573-r2 缺陷①复现钉：旧后端 wire 送 `sessions: null`（Go nil slice 序列化
// 形态，全库已迁移=零命中时必现）时，迁移卡的确认层必须照常渲染（零待迁移
// 文案），页面不得崩进「设置加载失败」。崩点原样：render 期对 null 调
// .filter（EventLogMigrationSection 确认层的 pending/activeRows 读数）。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const { EventLogMigrationSection } = await import("../components/EventLogMigrationSection");
  const nullSessionsScan = { sessions: null, scanned: 0, backups: 0, elapsedMs: 0 } as unknown as EventLogMigrationScanView;
  window.go = {
    main: {
      App: {
        ScanEventLogMigration: async () => nullSessionsScan,
        RunEventLogMigration: async () => ({ sessions: null, migrated: 0, active: 0, skipped: 0, failed: 0, elapsedMs: 0 }),
      } as unknown as AppBindingsLike,
    },
  } as typeof window.go;
  const root = createRoot(installDom());
  let crashed: unknown = null;
  const Host2 = () => {
    const t2 = useT();
    return <EventLogMigrationSection t={t2 as Translator} busy={false} apply={async () => true} />;
  };
  try {
    await act(async () => {
      root.render(<LocaleProvider><Host2 /></LocaleProvider>);
    });
    await flush();
    await act(async () => { buttonByText("Scan")?.click(); });
    await flush();
  } catch (e) {
    crashed = e;
  }
  ok(crashed === null, "⑧ a null-sessions scan must not crash the render (the tl1573-r2 P1 page-load failure)");
  ok(Boolean(document.querySelector('[data-eventlog-migration-confirm]')), "⑧ the migration confirm step still renders on a null-sessions wire");
  ok(bodyText().includes("Nothing to migrate"), "⑧ the zero-pending state keeps its copy");
  ok(!buttonByText("Migrate now"), "⑧ no migrate button without pending sessions");
  await act(async () => root.unmount());
}

// ⑨ tl1573-r2 缺陷①同族：run 结果 `sessions: null` 时 done 态的 failed 清单读数
// （.some/.filter 链）不得崩——同一个 nil-slice wire 家族。
{
  const { EventLogMigrationSection } = await import("../components/EventLogMigrationSection");
  window.go = {
    main: {
      App: {
        ScanEventLogMigration: async () => ({
          sessions: [{ sessionPath: "/s/x.jsonl", label: "x", logBytes: 10, messages: 1, status: "pending" }],
          scanned: 1, backups: 0, elapsedMs: 0,
        } as unknown as EventLogMigrationScanView),
        RunEventLogMigration: async () => ({ sessions: null, migrated: 1, active: 0, skipped: 0, failed: 0, elapsedMs: 5 }),
      } as unknown as AppBindingsLike,
    },
  } as typeof window.go;
  const root = createRoot(installDom());
  let crashed: unknown = null;
  const Host3 = () => {
    const t2 = useT();
    // apply 桩必须真的执行回调——真实 apply（SettingsPanel 的保存包装）会调用
    // fn()；桩吞掉回调会让 run 的内层永不执行、phase 卡在 running。
    return <EventLogMigrationSection t={t2 as Translator} busy={false} apply={async (fn) => { await fn(); return true; }} />;
  };
  try {
    await act(async () => {
      root.render(<LocaleProvider><Host3 /></LocaleProvider>);
    });
    await flush();
    await act(async () => { buttonByText("Scan")?.click(); });
    await flush();
    await act(async () => { buttonByText("Migrate now")?.click(); });
    await flush();
  } catch (e) {
    crashed = e;
  }
  ok(crashed === null, "⑨ a null-sessions run result must not crash the done-state render");
  ok(Boolean(document.querySelector("[data-eventlog-migration-result]")), "⑨ the migration receipt renders on a null-sessions wire");
  await act(async () => root.unmount());
}

// ⑩ tl1573-r2 缺陷③：清理结果改弹出面板+表格——新后端 rows 在场时表格逐行
// 呈现（标题/时间/体积/状态四列），保留份与已删份各占一行，回执读数随面板。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    run: async () => ({
      deleted: 1, deletedBytes: 300, failed: 0,
      keptPath: "/sessions/b.jsonl.dagbak-tl1227",
      rows: [
        { path: "/sessions/b.jsonl.dagbak-tl1227", bytes: 500, modifiedAt: 1793007200000, outcome: "kept" },
        { path: "/sessions/a.jsonl.dagbak-tl1227", bytes: 300, modifiedAt: 1793000000000, outcome: "deleted" },
      ],
    }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  await act(async () => { buttonByText("Delete 1 old backup(s)")?.click(); });
  await flush();
  const panel = document.querySelector("[data-eventlog-backup-cleanup-result]");
  ok(Boolean(panel), "⑩ the receipt opens as a modal panel after the run");
  const table = panel?.querySelector("table.eventlog-cleanup-result__table");
  ok(Boolean(table), "⑩ the panel renders the per-row table");
  const headers = Array.from(table?.querySelectorAll("th") ?? []).map((th) => th.textContent);
  ok(JSON.stringify(headers) === JSON.stringify(["Name", "Time", "Size", "Status"]), "⑩ the table carries the name/time/size/status columns");
  const rowTexts = Array.from(table?.querySelectorAll("tbody tr") ?? []).map((tr) => tr.textContent ?? "");
  ok(rowTexts.length === 2, "⑩ one row per backup");
  ok(rowTexts[0]?.includes("b.jsonl.dagbak-tl1227") && rowTexts[0]?.includes("kept"), "⑩ the kept newest backup reads as kept");
  ok(rowTexts[1]?.includes("a.jsonl.dagbak-tl1227") && rowTexts[1]?.includes("deleted"), "⑩ the deleted backup reads as deleted");
  ok(bodyText().includes("300 B"), "⑩ the receipt names the freed size inside the panel");
  ok(rowTexts[1]?.includes("2026-") || rowTexts[1]?.includes("17"), "⑩ the time column carries a stamp");
  await act(async () => root.unmount());
}

// ⑪ tl1573-r2 缺陷③：旧后端无 rows（包92 及更早的 wire 形态）时由 plan 清单
// 合成行——表格照常渲染，不得空面板（nil 家族防线）。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    run: async () => ({ deleted: 1, deletedBytes: 300, failed: 0 }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  await act(async () => { buttonByText("Delete 1 old backup(s)")?.click(); });
  await flush();
  const rows = document.querySelectorAll("[data-eventlog-backup-cleanup-result] tbody tr");
  ok(rows.length === 2, "⑪ without backend rows the table synthesizes rows from the plan (kept + deleted)");
  ok((rows[0]?.textContent ?? "").includes("kept") && (rows[1]?.textContent ?? "").includes("deleted"), "⑪ the synthesized rows keep the kept/deleted statuses");
  await act(async () => root.unmount());
}

// ⑫ tl1573-r2 缺陷③：失败行进表格（状态列=failed + 原因挂 title），回执计数
// 不静默。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    run: async () => ({
      deleted: 0, deletedBytes: 0, failed: 1,
      keptPath: "/sessions/b.jsonl.dagbak-tl1227",
      rows: [
        { path: "/sessions/b.jsonl.dagbak-tl1227", bytes: 500, modifiedAt: 1793007200000, outcome: "kept" },
        { path: "/sessions/a.jsonl.dagbak-tl1227", bytes: 300, modifiedAt: 1793000000000, outcome: "failed", detail: "access is denied" },
      ],
    }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  await act(async () => { buttonByText("Delete 1 old backup(s)")?.click(); });
  await flush();
  const failedCell = document.querySelector("[data-eventlog-backup-cleanup-result] .eventlog-cleanup-result__status--failed");
  ok(Boolean(failedCell) && (failedCell?.textContent ?? "") === "failed", "⑫ the failed row reads as failed in the status column");
  ok((failedCell?.getAttribute("title") ?? "").includes("access is denied"), "⑫ the failure reason rides the row title");
  ok(bodyText().includes("1 failed"), "⑫ the receipt still names the failure count");
  await act(async () => root.unmount());
}

// ⑬ tl1573-r2 缺陷③：Escape 关面板回到入口态（模态家族惯例），入口按钮
// 复得。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    run: async () => ({
      deleted: 1, deletedBytes: 300, failed: 0,
      keptPath: "/sessions/b.jsonl.dagbak-tl1227",
      rows: [
        { path: "/sessions/b.jsonl.dagbak-tl1227", bytes: 500, modifiedAt: 1793007200000, outcome: "kept" },
        { path: "/sessions/a.jsonl.dagbak-tl1227", bytes: 300, modifiedAt: 1793000000000, outcome: "deleted" },
      ],
    }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  await act(async () => { buttonByText("Delete 1 old backup(s)")?.click(); });
  await flush();
  ok(Boolean(document.querySelector("[data-eventlog-backup-cleanup-result]")), "⑬ the panel is open before the escape");
  const KeyboardEventCtor = (window as unknown as { KeyboardEvent: typeof KeyboardEvent }).KeyboardEvent;
  await act(async () => {
    document.dispatchEvent(new KeyboardEventCtor("keydown", { key: "Escape", bubbles: true }));
  });
  await flush();
  ok(!document.querySelector("[data-eventlog-backup-cleanup-result]"), "⑬ escape closes the panel");
  ok(Boolean(buttonByText("Schema-2 batch cleanup")), "⑬ closing returns to the idle entry");
  await act(async () => root.unmount());
}

// ⑭ tl1595 回归钉（包93 复验 06-confirm-btn-missing.png）：干净 plan 的 wire
// 带 error,omitempty（dag_migration.go:350），成功时整个键缺席=plan.error 是
// undefined。修复前执行键门 `plan.error === ""` 对 undefined 判 false——确认
// 按钮「删除 N 份旧备份」永不渲染，清理入口 UI 不可达。本钉用无 error 键的
// plan（真实成功 wire 形态，dev mock 同形态）直击：按钮必须在、流程必须通。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    plan: () => ({
      backups: PLAN_OK.backups,
      deletable: PLAN_OK.deletable,
      keepPath: PLAN_OK.keepPath,
      keepBytes: PLAN_OK.keepBytes,
      deleteBytes: PLAN_OK.deleteBytes,
      remainingMigrations: PLAN_OK.remainingMigrations,
      // 不写 error 键：Go omitempty 成功形态（键缺席=undefined）。
    }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  ok(Boolean(buttonByText("Delete 1 old backup(s)")), "⑭ the confirm button renders when the wire omits the error key (Go error,omitempty success shape)");
  ok(!bodyText().includes("not migrated yet") && Boolean(document.querySelector("[data-eventlog-backup-cleanup-confirm]")), "⑭ the clean plan reads as clean, not blocked");
  await act(async () => { buttonByText("Delete 1 old backup(s)")?.click(); });
  await flush();
  ok(spies.runCalls === 1, "⑭ the confirmed click runs the cleanup on an omitted-error plan");
  await act(async () => root.unmount());
}

// ⑮ tl1595 负钉（error 路径零回退）：plan 自带非空 error 时——错误文案展示、
// 不给删除键、run 不被触达。判据放宽只许吞掉「成功省键」（undefined），不许
// 吞掉真实失败（非空 error 仍拦在归零门外）。
{
  const spies: Spies = { planCalls: 0, runCalls: 0 };
  const root = await mount(spies, {
    plan: () => ({ ...PLAN_OK, error: "scan failed: data dir unreadable" }),
  });
  await act(async () => { buttonByText("Schema-2 batch cleanup")?.click(); });
  await flush();
  ok(bodyText().includes("scan failed: data dir unreadable"), "⑮ a plan-level error is displayed at the confirm step");
  ok(!buttonByText("Delete 1 old backup(s)"), "⑮ no delete button when the plan carries an error");
  ok(spies.runCalls === 0, "⑮ the run stays untouched when the plan carries an error");
  await act(async () => root.unmount());
}

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
