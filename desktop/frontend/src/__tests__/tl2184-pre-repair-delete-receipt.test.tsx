// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2184-pre-repair-delete-receipt.test.tsx
//
// tl2184: pre-repair 删除回执消歧——「回收站」双义（Windows 系统回收站 vs
// 应用内会话级回收站 sidebar.trash）致用户在应用内找不到已删副本，误以为
// 没删成。行为正常（后端真送系统回收站，rx 已实证），本件只钉回执文案：
//  ① 单删成功：回执明示「系统回收站」去向（破坏即红钉：摘字样即红）且带
//     备份目录名——系统回收站里显示与可检索的正是这个名字（view.label 是
//     会话标题，回收站搜不到）；
//  ② 单删经短路径中转（viaStaging）：条目名 + 中转披露并存；
//  ③ 批量全成功：回执带成功项目录名（≤3 全列）；
//  ④ 批量 >3 份：「前 3 + {n} more」截断（tl1672 有 70 份级批量，全列是
//     数千字长墙）；
//  ⑤ 强制轮成功：回执补「system recycle bin」去向（原 ForceDone 裸报
//     「Force-deleted n item(s)」不含去向）+ 条目名；
//  ⑥ 三语契约：CleanItemsMore 新键齐全；ForceDone 三语都带系统回收站字样
//     （zh 系统回收站 / en system recycle bin / zh-TW 系統回收桶）。
//
// non-goals（任务书）：不改删除行为；不合并两套「回收站」语义。

import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { AppBindings, PreRepairBackupView, PreRepairBatchCleanupView } from "../lib/bridge";

const testDir = import.meta.dirname;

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
  // 双泵：微任务与宏任务各放一拍——React 18 的并发调度走 MessageChannel，
  // 单泵 setTimeout 在 jsdom 冷启动首轮会饿死渲染（实证：首用例间歇拿不到
  // 行/按钮）。act 作用域内两种任务队列都排空一次。
  await act(async () => {
    await Promise.resolve();
    await new Promise((r) => setTimeout(r, 0));
    await Promise.resolve();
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

function query(selector: string): HTMLElement | undefined {
  return document.querySelector<HTMLElement>(selector) ?? undefined;
}

function toastText(): string {
  return document.getElementById("rt-notice-stack")?.textContent || "";
}

function dialogConfirm(): HTMLButtonElement | undefined {
  const actions = document.querySelector<HTMLElement>(".reasonix-confirm-dialog__actions");
  const buttons = actions?.querySelectorAll<HTMLButtonElement>("button");
  return buttons && buttons.length > 0 ? buttons[buttons.length - 1] : undefined;
}

/** 目录名（系统回收站条目显示名）——断言用，与组件 preRepairRecycleEntryName
 *  同一提取口径（不 import 组件私有函数，钉住行为而非实现）。 */
function entryName(dir: string): string {
  const parts = dir.split(/[\\/]+/).filter(Boolean);
  return parts[parts.length - 1] ?? dir;
}

const SINGLE: PreRepairBackupView[] = [
  {
    dir: "/sessions/sick.pre-repair-20261110T010000",
    transcript: "/sessions/sick.pre-repair-20261110T010000/sick.jsonl",
    ownerPath: "/sessions/sick.jsonl",
    label: "sick conversation",
    stamp: "20261110T010000",
    bytes: 2048,
    files: 2,
    modifiedAt: "2026-11-10T01:00:00Z",
  },
];

function fiveBackups(): PreRepairBackupView[] {
  return Array.from({ length: 5 }, (_, i) => ({
    dir: `/sessions/conv${i + 1}.pre-repair-2026120${i + 1}T010000`,
    transcript: `/sessions/conv${i + 1}.pre-repair-2026120${i + 1}T010000/conv${i + 1}.jsonl`,
    ownerPath: `/sessions/conv${i + 1}.jsonl`,
    label: `conversation ${i + 1}`,
    stamp: `2026120${i + 1}T010000`,
    bytes: 1024,
    files: 1,
    modifiedAt: `2026-12-0${i + 1}T01:00:00Z`,
  }));
}

type Spies = {
  deleteCalls: [string, boolean][];
  batchCalls: [string[], boolean][];
};

function stubBridge(
  spies: Spies,
  backups: PreRepairBackupView[],
  opts: {
    deleteResult?: (dir: string, force: boolean) => Promise<{ trashed: boolean; viaStaging?: boolean }> | undefined;
    batchResult?: (dirs: string[], force: boolean) => Promise<PreRepairBatchCleanupView>;
  } = {},
) {
  const base = {
    ListRecoveryCopyGroups: async () => [],
    ListSessionVersionGroups: async () => [],
    ListRecoveryChains: async () => ({
      mainPath: "", mainLabel: "", chains: [], longestPath: "", newestPath: "", longestHead: "", newestHead: "",
    }),
    ListSessionRepairRecordsFor: async () => [],
    ListPreRepairBackups: async () => backups,
    DeletePreRepairBackup: async (dir: string, force: boolean) => {
      spies.deleteCalls.push([dir, force]);
      if (opts.deleteResult) return opts.deleteResult(dir, force);
      return { trashed: true, viaStaging: false };
    },
    DeletePreRepairBackupPermanent: async () => {},
    DeletePreRepairBackups: async (dirs: string[], force: boolean) => {
      spies.batchCalls.push([dirs, force]);
      if (opts.batchResult) return opts.batchResult(dirs, force);
      return { trashed: dirs.length, trashedBytes: 1024 * dirs.length, staged: 0, failed: 0, failures: [] };
    },
    PreviewRecoveryChain: async (_mainPath: string, chainPath: string) => ({
      path: chainPath, isMain: true, messageCount: 1, turns: 1, firstUserText: "", tailLines: ["[user]: x"], sharedWithMain: 1, uniqueToChain: 0, lastActivity: "", degraded: false,
    }),
  };
  window.go = { main: { App: base as unknown as AppBindings } } as typeof window.go;
}

/** jsdom 冷启动下首个 render（含动态 import 的 en 字典 preloadLocale）可能
 *  跨多轮事件循环才完成——固定拍数的单击会 no-op（此前实证：tab 点空，
 *  bodyLen=160 的壳态）。每步都轮询等目标元素真实出现再点击，到点未现
 *  抛错硬失败（禁静默续跑出假绿）。 */
async function waitAndClick(finder: () => HTMLElement | undefined, label: string) {
  const el = await waitFor(finder, label);
  await act(async () => { el.click(); });
  await flush();
}

/** 只等待出现、不点击——用于「就绪锚点」（行/按钮渲染即列表就绪）。 */
async function waitFor(finder: () => HTMLElement | undefined, label: string): Promise<HTMLElement> {
  for (let i = 0; i < 200 && !finder(); i += 1) {
    await flush();
  }
  const el = finder();
  if (!el) throw new Error(`openPanel: ${label} never rendered (cold-start flush starved)`);
  return el;
}

async function openPanel(spies: Spies, backups: PreRepairBackupView[], opts: Parameters<typeof stubBridge>[2] = {}) {
  stubBridge(spies, backups, opts);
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
  await waitAndClick(() => buttonByText("Manage session copies"), "the panel tab button");
  await waitAndClick(() => query("[data-pre-repair-toggle]"), "the pre-repair section toggle");
  // 行与单删按钮同批渲染（preRepairCanCleanup 恒真：stub 桥两方法齐全）——
  // 删除按钮上屏即代表列表就绪（只等待不点击，单删/批量用例各自点自己的
  // 入口）；到点未现抛错硬失败。
  await waitFor(() => query("[data-pre-repair-delete]"), "the pre-repair delete button");
  return root;
}

console.log("\ntl2184: pre-repair delete receipt names the system recycle bin + entry");

// ① 单删成功：回执含「system recycle bin」字样 + 备份目录名（破坏即红钉）。
{
  const spies: Spies = { deleteCalls: [], batchCalls: [] };
  const root = await openPanel(spies, SINGLE);
  await act(async () => { (query("[data-pre-repair-delete]") as HTMLButtonElement | null)?.click(); });
  await flush();
  await act(async () => { dialogConfirm()?.click(); });
  await flush();
  ok(spies.deleteCalls.length === 1, "① the single delete calls the bridge once");
  const toast = toastText();
  // 破坏即红对偶：实现摘掉「system recycle bin」字样 → 本断言红；摘掉条目
  // 名拼接 → 下一条红。两断言合起来钉住验收 1（去向字样 + 条目名）。
  ok(toast.includes("system recycle bin"), `① the receipt names the system recycle bin (got: ${toast})`);
  const name = entryName(SINGLE[0].dir);
  ok(toast.includes(name), `① the receipt carries the recycle-bin entry name ${name} (got: ${toast})`);
  ok(!toast.includes(SINGLE[0].label) || toast.includes(name), "① the receipt anchors on the directory name (searchable in the bin)");
  await act(async () => root.unmount());
}

// ② 单删经短路径中转：条目名 + 中转还原披露并存。
{
  const spies: Spies = { deleteCalls: [], batchCalls: [] };
  const root = await openPanel(spies, SINGLE, {
    deleteResult: async () => ({ trashed: true, viaStaging: true }),
  });
  await act(async () => { (query("[data-pre-repair-delete]") as HTMLButtonElement | null)?.click(); });
  await flush();
  await act(async () => { dialogConfirm()?.click(); });
  await flush();
  const toast = toastText();
  ok(toast.includes("system recycle bin"), "② the staged receipt still names the system recycle bin");
  ok(toast.includes(entryName(SINGLE[0].dir)), "② the staged receipt carries the entry name");
  ok(toast.includes("staging dir"), "② the staged receipt keeps the transit restore disclosure");
  await act(async () => root.unmount());
}

// ③ 批量 2 份全成功：回执带两枚目录名。
{
  const backups = fiveBackups().slice(0, 2);
  const spies: Spies = { deleteCalls: [], batchCalls: [] };
  const root = await openPanel(spies, backups);
  await act(async () => { (query("[data-pre-repair-clean-all]") as HTMLButtonElement | null)?.click(); });
  await flush();
  await act(async () => { dialogConfirm()?.click(); });
  await flush();
  ok(spies.batchCalls.length === 1, "③ the batch cleanup calls the bridge once");
  const toast = toastText();
  ok(toast.includes("system recycle bin"), "③ the batch receipt names the system recycle bin");
  ok(
    backups.every((b) => toast.includes(entryName(b.dir))),
    `③ the batch receipt lists every entry name (got: ${toast})`,
  );
  await act(async () => root.unmount());
}

// ④ 批量 5 份：前 3 全列 + "and 5 more" 截断，不列第 4、5 名。
{
  const backups = fiveBackups();
  const spies: Spies = { deleteCalls: [], batchCalls: [] };
  const root = await openPanel(spies, backups);
  await act(async () => { (query("[data-pre-repair-clean-all]") as HTMLButtonElement | null)?.click(); });
  await flush();
  await act(async () => { dialogConfirm()?.click(); });
  await flush();
  const toast = toastText();
  const first3 = backups.slice(0, 3).map((b) => entryName(b.dir));
  const rest = backups.slice(3).map((b) => entryName(b.dir));
  ok(first3.every((n) => toast.includes(n)), "④ the truncated receipt lists the first three entry names");
  ok(toast.includes("and 5 more"), `④ the receipt closes with the "{n} more" tail (got: ${toast})`);
  ok(rest.every((n) => !toast.includes(n)), "④ the truncated receipt does not list the 4th/5th names");
  await act(async () => root.unmount());
}

// ⑤ 强制轮成功：回执补「system recycle bin」去向 + 条目名（tl1834 的
// "Force-deleted n item(s)" 前缀保持）。
{
  const UNHEALTHY = "the owner session is not healthy — repair first";
  const spies: Spies = { deleteCalls: [], batchCalls: [] };
  const root = await openPanel(spies, SINGLE, {
    batchResult: async (dirs, force) =>
      force
        ? { trashed: 1, trashedBytes: 2048, staged: 0, failed: 0, failures: [] }
        : {
            trashed: 0, trashedBytes: 0, staged: 0, failed: 1,
            failures: [{ dir: dirs[0], label: "sick conversation", reason: "owner-unhealthy", detail: UNHEALTHY }],
          },
  });
  await act(async () => { (query("[data-pre-repair-clean-all]") as HTMLButtonElement | null)?.click(); });
  await flush();
  await act(async () => { dialogConfirm()?.click(); }); // 第一段：批量（1 删 1 拒）
  await flush();
  await act(async () => { dialogConfirm()?.click(); }); // 第二段：确认强制
  await flush();
  ok(spies.batchCalls.length === 2 && spies.batchCalls[1][1] === true, "⑤ the force round recalls the bridge with force=true");
  const toast = toastText();
  ok(toast.includes("Force-deleted 1 item(s)"), "⑤ the force receipt keeps the tl1834 prefix");
  ok(toast.includes("system recycle bin"), `⑤ the force receipt now names the system recycle bin (got: ${toast})`);
  ok(toast.includes(entryName(SINGLE[0].dir)), "⑤ the force receipt carries the entry name");
  await act(async () => root.unmount());
}

// ⑥ 三语契约：CleanItemsMore 键齐全；ForceDone 三语带系统回收站字样。
{
  const locales: Record<string, string> = {
    en: readFileSync(resolve(testDir, "../locales/en.ts"), "utf8"),
    zh: readFileSync(resolve(testDir, "../locales/zh.ts"), "utf8"),
    "zh-TW": readFileSync(resolve(testDir, "../locales/zh-TW.ts"), "utf8"),
  };
  for (const [lang, dict] of Object.entries(locales)) {
    ok(
      dict.includes('"settings.recoveryCopiesPreRepairCleanItemsMore"'),
      `⑥ ${lang} carries the CleanItemsMore truncation key`,
    );
  }
  ok(locales.zh.includes("已移入系统回收站"), "⑥ zh ForceDone states the system recycle bin");
  ok(/system recycle bin/i.test(locales.en), "⑥ en ForceDone states the system recycle bin");
  ok(locales["zh-TW"].includes("已移入系統回收桶"), "⑥ zh-TW ForceDone states the system recycle bin");
}

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
