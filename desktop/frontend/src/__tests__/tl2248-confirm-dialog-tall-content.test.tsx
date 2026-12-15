// Run: tsx src/__tests__/tl2248-confirm-dialog-tall-content.test.tsx
//
// Contract (tl2248): 高内容确认弹窗打开态——内容再多，标题/message/按钮三段
// 结构不破、按钮容器（actions）是 message 的兄弟节点（flex column 下位于
// message 滚动区之外，不随内容滚出视口）。用户 20261215 现场：37 会话批量
// 合并回主线确认弹窗列表超长，确认/取消按钮被推出屏幕不可点。
//
// JSDOM 无布局引擎，几何可达性拆成两半在本仓现有模具下锁死：
//   a) DOM 结构断言（本文件）：actions 与 message 恒为兄弟 + wide 类挂接；
//   b) CSS 声明断言（tl2248-dialog-height-css.test.ts）：message 内滚 +
//      actions flex-shrink:0 + .modal 基类 max-height。
// 两者合起来 = 「按钮不随内容滚出」的完整证据链；真实像素几何由装机验证兜底。
//
// 另锁 RecoveryCopiesSection 批量列表 confirm 的 wide 挂接契约：凡 message
// 带 .map() 列表（行数随勾选数线性增长）的确认弹窗必须挂 wide。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { useState } from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { useConfirmDialog } from "../components/ConfirmDialog";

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

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 20));
}

console.log("\ntl2248 tall-content confirm dialog (open-state DOM)");

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

// 高内容 message：37 会话现场的放大复现（200 行列表，行文=截图同款形态
// 「名称 · 大小 · 日期」）。
const rows = Array.from({ length: 200 }, (_, i) => `Heartbeat: 镜头脏污线夜… · ${32 - (i % 30)}.x MB · 2026-11-24 15:01`);
function TallMessage() {
  return (
    <div>
      <p>将以旧主线为基准拼接，把备份里全部孤儿副本拼合回主线上（只增不减，尽量内容零丢失）。</p>
      <ul>
        {rows.map((row, index) => (
          <li key={String(index)}>{row}</li>
        ))}
      </ul>
      <p className="rc-preview__warn">主线转录会被重写；合并后历史在对话内可查。</p>
    </div>
  );
}

function Harness({ wide }: { wide?: boolean }) {
  const { confirm, dialog } = useConfirmDialog();
  const [result, setResult] = useState("pending");
  const open = async () => {
    const confirmed = await confirm({
      title: "合并改写前备份回主线",
      ...(wide ? { wide: true } : {}),
      message: <TallMessage />,
      confirmLabel: "合并回主线",
      cancelLabel: "取消",
      tone: "danger",
    });
    setResult(String(confirmed));
  };
  return (
    <>
      <button id="open-tall" type="button" onClick={() => void open()}>Open</button>
      <output id="tall-result">{result}</output>
      {dialog}
    </>
  );
}

const rootElement = document.getElementById("root");
if (!rootElement) throw new Error("missing root");
const root = createRoot(rootElement);

// ── 幕一：wide 高内容弹窗（批量列表确认的修复形态） ─────────────────────
await act(async () => {
  root.render(<Harness wide />);
  await flush();
});
const openButton = document.getElementById("open-tall") as HTMLButtonElement;
openButton.focus();
await act(async () => {
  openButton.click();
  await flush();
});

const dialog = document.querySelector<HTMLElement>(".reasonix-confirm-dialog");
ok(dialog !== null, "tall confirm dialog renders");
ok(dialog?.classList.contains("reasonix-confirm-dialog--wide") === true, "wide flag lands on the dialog class");

const message = dialog?.querySelector<HTMLElement>(":scope > .reasonix-confirm-dialog__message") ?? null;
const actions = dialog?.querySelector<HTMLElement>(":scope > .reasonix-confirm-dialog__actions") ?? null;
ok(message !== null, "message renders as a direct child of the dialog (scroll region owner)");
ok(actions !== null, "actions render as a direct child of the dialog (outside the scroll region)");
ok(
  message !== null && actions !== null && message.nextElementSibling === actions,
  "actions immediately follow message as a sibling: buttons never live inside the scroll region",
);
const mergeButton = Array.from(dialog?.querySelectorAll("button") ?? []).find((b) => b.textContent === "合并回主线");
const cancelButton = Array.from(dialog?.querySelectorAll("button") ?? []).find((b) => b.textContent === "取消");
ok(mergeButton !== null && cancelButton !== null, "both batch-merge action buttons render");
ok(actions?.contains(mergeButton ?? null) === true && actions?.contains(cancelButton ?? null) === true, "both buttons are anchored in the actions container");
ok((message?.querySelectorAll("li").length ?? 0) === 200, "tall list content (200 rows) renders inside the message region");

await act(async () => {
  document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  await flush();
});
ok(document.querySelector(".reasonix-confirm-dialog") === null, "Escape closes the tall dialog");

// ── 幕二：非 wide 高内容弹窗（基类限高契约同样覆盖） ─────────────────────
await act(async () => {
  root.render(<Harness />);
  await flush();
});
const openButton2 = document.getElementById("open-tall") as HTMLButtonElement;
await act(async () => {
  openButton2.click();
  await flush();
});
const dialog2 = document.querySelector<HTMLElement>(".reasonix-confirm-dialog");
ok(dialog2 !== null && !dialog2.classList.contains("reasonix-confirm-dialog--wide"), "non-wide tall dialog renders without the wide class");
const message2 = dialog2?.querySelector<HTMLElement>(":scope > .reasonix-confirm-dialog__message") ?? null;
const actions2 = dialog2?.querySelector<HTMLElement>(":scope > .reasonix-confirm-dialog__actions") ?? null;
ok(
  message2 !== null && actions2 !== null && message2.nextElementSibling === actions2,
  "non-wide tall dialog keeps the same three-section contract (base-cap path)",
);

await act(async () => {
  root.unmount();
});
dom.window.close();

// ── 幕三：批量列表 confirm 的 wide 挂接契约（源码结构断言） ──────────────
console.log("\ntl2248 batch confirm wide flag (source contract)");
const testDir = dirname(fileURLToPath(import.meta.url));
const sectionSource = readFileSync(resolve(testDir, "../components/RecoveryCopiesSection.tsx"), "utf8");

// 按 title 锚点断言：每个批量列表 confirm 的 title 到 confirmLabel 之间必须
// 出现 wide: true。破坏即红：既有 7 处 wide 被删、或新增带列表的确认弹窗
// 忘挂 wide（新增 title 进清单即被锁）都红。
const batchTitles = [
  "settings.recoveryCopiesPreRepairMergeTitle", // 批量合并回主线（37 会话截图现场）
  "settings.recoveryCopiesPreRepairMergeOrderedTitle",
  "settings.recoveryCopiesClearHistoryTitle",
  "settings.recoveryCopiesCleanupNonMainTitle",
  "settings.recoveryCopiesDeleteBatchTitle",
  "settings.recoveryCopiesDeleteConversationTitle",
  "settings.recoveryCopiesSynthesizeTitle",
];
for (const title of batchTitles) {
  // 该 title 的每一处调用点（PreRepairMergeTitle 有单/批两处，批量处带列表
  // 的判定挂 wide）——窗口取 title 起点到下一个 confirmLabel 之间。
  let found = false;
  let searchFrom = 0;
  for (;;) {
    const at = sectionSource.indexOf(`t("${title}")`, searchFrom);
    if (at === -1) break;
    const windowEnd = sectionSource.indexOf("confirmLabel", at);
    const window = windowEnd === -1 ? sectionSource.slice(at) : sectionSource.slice(at, windowEnd);
    if (window.includes("wide: true")) {
      found = true;
      break;
    }
    searchFrom = at + title.length;
  }
  ok(found, `batch confirm "${title}" carries wide: true`);
}
const wideCount = (sectionSource.match(/wide: true/g) ?? []).length;
// 9 = 链预览 2（togglePick/previewPreRepair，tailLines 行同型超高源）+ 批量列表 7。
ok(wideCount >= 9, `total wide: true count >= 9 (found ${wideCount})`);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
