// Run: tsx src/__tests__/tl2035-channel-longtext-fold.test.tsx
//
// tl2035: 侧栏长文本粘贴块默认折叠（对齐跨会话消息原则）。
//
// 验收矩阵钉点：
//  A. 长文本消息（≥8 估算行，如 236 行粘贴）默认折叠为摘要行——首行 preview +
//     「N 行 · M 字符」徽标 + 展开钮；折叠态正文不可见；
//  B. 点击展开 → 全文可见（@提及/附件承载不变）+ 收起钮；点击收起 → 回摘要行；
//  C. 短粘贴（阈值以下：3 行短文本 / 7 行短 CJK）保持展开不折叠（避免过度折叠
//     打扰）；8 行短 CJK 恰达阈值折叠——证明门就是 COLLAB_MSG_FOLD_LINE_THRESHOLD；
//  D. 折叠态跨重启/重挂保持：无 per-message 展开态持久化，重挂后同一文本走
//     同一确定性判定 → 回默认折叠（与跨会话卡 705/811 同口径）；
//  E. 带附件引用的长消息：折叠判定基于剥引用后的显示文本，preview 不裸露
//     附件路径；展开后正文照旧；
//  F. 派活卡（tl1564 dispatch）body 同走折叠门——长文本不因换装任务卡而裸奔。
// 破坏即红：删掉 ChannelLongTextFold 的折叠分支（或把判定恒 false）会让 A/D/F 红；
// 把阈值误调低会让 C 红（短文本被折叠），误调高会让 A 红。

import { JSDOM } from "jsdom";
import React, { act } from "react";
import { createRoot } from "react-dom/client";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}

// ── 样本 ────────────────────────────────────────────────────────────────────
// 236 行粘贴块（用户截图实证形态）：每行短文本，估算行=真实行数=236 ≥ 8。
const PASTE_236 = Array.from({ length: 236 }, (_, i) => `粘贴行 ${i + 1}：示例数据内容`).join("\n");

// 短粘贴：3 行英文短句。
const SHORT_3 = ["line 1", "line 2", "line 3"].join("\n");

// CJK 边界对照：短中文行（9 个汉字 = 18 units → 每行 1 估算行）。
// 7 行 = 7 估算行 < 8（不折叠）；8 行 = 8 估算行 ≥ 8（折叠）。
const cjkLine = "帮我确认下构建状态";
const CJK_7 = Array.from({ length: 7 }, () => cjkLine).join("\n");
const CJK_8 = Array.from({ length: 8 }, () => cjkLine).join("\n");

// 带附件引用的长消息：引用行剥除后正文仍有 12 行（≥8 估算行）。
const ATTACH_LONG = `@.reasonix/attachments/pic.png\n${Array.from({ length: 12 }, (_, i) => `附件正文 ${i + 1} 行`).join("\n")}`;

// 派活卡长正文。
const DISPATCH_LONG = Array.from({ length: 14 }, (_, i) => `任务明细 ${i + 1}：确认构建状态并回报`).join("\n");

const HUMAN = "human:local";
const SESSION = "sc_fixture0000000000000000";

function memberOf(contact: string) {
  return { contact, type: contact === HUMAN ? "human" : "session", joinedAt: 1 };
}

function msgOf(id: string, body: string, extra: Record<string, unknown> = {}) {
  return { id, sender: HUMAN, body, at: 1, ...extra };
}

// ── DOM 装置（task811 同款）────────────────────────────────────────────────
async function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
  globalThis.Node = dom.window.Node;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  return dom;
}

const bodyText = (el: Element | null): string => {
  if (!el) return "";
  let out = "";
  for (const node of el.querySelectorAll("*")) {
    for (const child of node.childNodes) {
      if (child.nodeType === 3) out += child.textContent ?? "";
    }
  }
  // 叶子 span（如 fold-meta 徽标）的文本是元素自身的直接 text node，
  // querySelectorAll("*") 遍历不到——补上自身直接文本。
  for (const child of el.childNodes) {
    if (child.nodeType === 3) out += child.textContent ?? "";
  }
  return out;
};

async function main() {
  const dom = await installDom();
  const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
  await preloadLocale("zh");
  const { ChannelMessageStream } = await import("../components/ChannelMessageStream");

  const rootEl = document.getElementById("root")!;
  let host = document.createElement("div");
  let root = createRoot(host);
  const freshRoot = () => {
    host = document.createElement("div");
    rootEl.appendChild(host);
    root = createRoot(host);
  };

  const directoryTitle = (contact: string) => (contact === HUMAN ? "我" : `会话 ${contact}`);
  const members = [memberOf(HUMAN), memberOf(SESSION)];

  const renderStream = async (messages: Array<Record<string, unknown>>) => {
    await act(async () => {
      const tree: React.ReactElement = (
        <LocaleProvider>
          <ChannelMessageStream
            messages={messages as never}
            memberDetails={members as never}
            directoryTitle={directoryTitle}
          />
        </LocaleProvider>
      );
      root.render(tree);
    });
  };

  // ── A. 236 行粘贴块默认折叠为摘要行 ──────────────────────────────────────
  await renderStream([msgOf("m-a", PASTE_236)]);
  const fold = host.querySelector(".channel-chat__fold");
  ok(fold !== null, "A1 236 行粘贴默认折叠：摘要行存在");
  ok(fold?.getAttribute("data-longtext-fold") === "folded", "A2 折叠态标记 data-longtext-fold=folded");
  const previewEl = host.querySelector(".channel-chat__fold-preview");
  ok((previewEl?.textContent ?? "").startsWith("粘贴行 1"), "A3 摘要行 preview=首行");
  const metaText = bodyText(host.querySelector(".channel-chat__fold-meta"));
  ok(metaText.includes("236 行") && metaText.includes("字符"), `A4 摘要行含行数/字符数徽标（got: ${metaText}）`);
  ok(!bodyText(host.querySelector(".channel-chat__bubble")).includes("粘贴行 200"), "A5 折叠态正文不可见");
  const expandBtn = host.querySelector<HTMLButtonElement>(".channel-chat__fold-toggle");
  ok(expandBtn !== null && expandBtn.getAttribute("aria-expanded") === "false", "A6 展开钮存在且初始收起");

  // ── B. 展开 → 全文 + 收起钮；收起 → 回摘要行 ────────────────────────────
  await act(async () => { expandBtn?.click(); });
  ok(bodyText(host.querySelector(".channel-chat__bubble")).includes("粘贴行 200"), "B1 展开后全文可见");
  const collapseBtn = host.querySelector<HTMLButtonElement>(".channel-chat__unfold .channel-chat__fold-toggle");
  ok(collapseBtn !== null && collapseBtn.getAttribute("aria-expanded") === "true", "B2 展开态有收起钮（aria-expanded=true）");
  await act(async () => { collapseBtn?.click(); });
  ok(host.querySelector(".channel-chat__fold") !== null, "B3 收起后回摘要行");
  ok(!bodyText(host.querySelector(".channel-chat__bubble")).includes("粘贴行 200"), "B4 收起后正文重新不可见");

  // ── C. 阈值以下保持展开（短粘贴不折叠）──────────────────────────────────
  await renderStream([msgOf("m-c1", SHORT_3), msgOf("m-c2", CJK_7)]);
  ok(host.querySelectorAll(".channel-chat__fold").length === 0, "C1 3 行短文本/7 行短CJK 不折叠（阈值以下零打扰）");
  ok(host.querySelectorAll(".channel-chat__fold-toggle").length === 0, "C2 短消息无折叠控件");
  ok(bodyText(host.querySelector(".channel-chat__bubble")).includes("line 3"), "C3 短消息全文直渲");
  // CJK_8 单独一组：恰达 8 估算行 → 折叠（证明门=COLLAB_MSG_FOLD_LINE_THRESHOLD）。
  freshRoot();
  await renderStream([msgOf("m-c4", CJK_8)]);
  ok(host.querySelector(".channel-chat__fold") !== null, "C4 8 行短 CJK 恰达阈值 → 折叠（门与跨会话卡同源）");

  // ── D. 重挂（重启/翻历史口径）：无展开态持久化，回默认折叠 ────────────────
  freshRoot();
  await renderStream([msgOf("m-d", PASTE_236)]);
  const dBtn = host.querySelector<HTMLButtonElement>(".channel-chat__fold-toggle");
  ok(dBtn !== null, "D1 重挂后仍默认折叠");
  await act(async () => { dBtn?.click(); });
  ok(bodyText(host.querySelector(".channel-chat__bubble")).includes("粘贴行 200"), "D2 手动展开可见全文");
  freshRoot(); // 模拟重启/重挂：全新组件树重渲染同一持久化文本
  await renderStream([msgOf("m-d", PASTE_236)]);
  ok(host.querySelector(".channel-chat__fold")?.getAttribute("data-longtext-fold") === "folded", "D3 重挂回默认折叠（确定性判定=跨重启保持）");

  // ── E. 带附件引用的长消息：判定基于剥引用文本，preview 不裸露路径 ─────────
  freshRoot();
  await renderStream([msgOf("m-e", ATTACH_LONG)]);
  ok(host.querySelector(".channel-chat__fold") !== null, "E1 引用+长文本消息折叠");
  const ePreview = bodyText(host.querySelector(".channel-chat__fold-preview"));
  ok(!ePreview.includes("pic.png") && ePreview.startsWith("附件正文 1"), "E2 preview 不含附件路径、从正文首行开始");
  const eMeta = bodyText(host.querySelector(".channel-chat__fold-meta"));
  ok(eMeta.includes("12 行"), `E3 行数按剥引用后的正文计（got: ${eMeta}）`);
  const eBtn = host.querySelector<HTMLButtonElement>(".channel-chat__fold-toggle");
  await act(async () => { eBtn?.click(); });
  ok(bodyText(host.querySelector(".channel-chat__bubble")).includes("附件正文 12"), "E4 展开后正文可见");

  // ── F. 派活卡（tl1564 dispatch）body 同走折叠门 ─────────────────────────
  freshRoot();
  await renderStream([msgOf("m-f", DISPATCH_LONG, { routedTo: [SESSION] })]);
  ok(host.querySelector(".channel-chat__dispatch") !== null, "F1 派活卡换装成立");
  ok(host.querySelector(".channel-chat__dispatchbody .channel-chat__fold") !== null, "F2 派活卡内长文本同样默认折叠");
  const fBtn = host.querySelector<HTMLButtonElement>(".channel-chat__dispatchbody .channel-chat__fold-toggle");
  ok(fBtn !== null, "F3 派活卡折叠态有展开钮");
  await act(async () => { fBtn?.click(); });
  ok(bodyText(host.querySelector(".channel-chat__dispatchbody")).includes("任务明细 14"), "F4 派活卡展开后全文可见");

  // ── 回归：撤回墓碑/回执标注零影响 ────────────────────────────────────────
  freshRoot();
  await renderStream([
    msgOf("m-g1", "会被撤回的消息", { cancelledAt: 2 }),
    msgOf("m-g2", "已读短消息", { fanout: [{ messageId: "m-g2", member: SESSION, fanoutId: "f1", state: "delivered", readAt: 3 }] }),
  ]);
  ok(bodyText(host).includes("撤回了一条消息"), "G1 撤回墓碑照旧");
  ok(bodyText(host).includes("已读"), "G2 已读标注照旧");

  await act(async () => { root.unmount(); });
  host.remove();
  dom.window.close();
}

void main().then(() => {
  console.log(`\n${passed} passed, ${failed} failed`);
  if (failed > 0) process.exit(1);
});
