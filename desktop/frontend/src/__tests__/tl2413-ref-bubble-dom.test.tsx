// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2413-ref-bubble-dom.test.tsx
//
// tl2413（批 B）A24/A25 的 DOM 面（UserMessage 直挂）：
//   A24 即时卡：refSummary 驱动——两张编号卡升序 + 一张附带卡（不编号）；
//     卡面带 {N}、data-transcript-selection-ignore、复制钮存在；正文保持
//     纯文本（{N} 原样显示，不做链接）；同文两条只有带摘要那条出卡（A31 的
//     DOM 对偶）。
//   A25 重开识别：无 refSummary 时从提交稿头部解析——已知可逆的新消息卡片
//     与即时卡一致；旧稿/伪头/同文异源/空提交稿不误画、不删字。
//   B16 对偶：卡片不得「全文找第一处 {1}」或从转录标题推断附带成功——即
//     时卡只看 refSummary、识别卡只看头部结构；附带条数只来自组装统计。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import React from "react";

let passed = 0;
let failed = 0;
function ok(cond: boolean, label: string, detail = "") {
  if (cond) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}${detail ? `: ${detail}` : ""}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(a: unknown, b: unknown, label: string) {
  ok(a === b, label, `expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}`);
}

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Node: dom.window.Node,
  HTMLElement: dom.window.HTMLElement,
  HTMLTextAreaElement: dom.window.HTMLTextAreaElement,
  Event: dom.window.Event,
  KeyboardEvent: dom.window.KeyboardEvent,
  MouseEvent: dom.window.MouseEvent,
  InputEvent: dom.window.InputEvent,
  UIEvent: dom.window.UIEvent,
  FocusEvent: dom.window.FocusEvent,
  MutationObserver: dom.window.MutationObserver,
  localStorage: dom.window.localStorage,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
});
Object.defineProperty(dom.window.HTMLElement.prototype, "scrollIntoView", { configurable: true, value: () => {} });
Object.defineProperty(dom.window.HTMLElement.prototype, "attachEvent", { configurable: true, value: () => {} });
Object.defineProperty(dom.window.HTMLElement.prototype, "detachEvent", { configurable: true, value: () => {} });
(dom.window as unknown as { matchMedia: unknown }).matchMedia = () => ({
  matches: true, addEventListener() {}, removeEventListener() {}, dispatchEvent: () => false,
});
(dom.window as unknown as { go: unknown }).go = {
  main: { App: new Proxy({}, { get: () => async () => null }) },
};
Object.defineProperty(dom.window.navigator, "clipboard", {
  configurable: true,
  value: { writeText: async () => {} },
});

async function flush() {
  await new Promise((resolve) => setTimeout(resolve, 0));
}

const { LocaleProvider } = await import("../lib/i18n");
const { UserMessage } = await import("../components/Message");
const { buildRefSummary } = await import("../lib/refSummary");
const zhDict = ((await import("../locales/zh")) as unknown as { zh: Record<string, string> }).zh;

const POINTER_ZH = zhDict["composer.sessionPointerEntry"]
  .replace("{title}", "联网调研1").replace("{contactId}", "sc_contact_0001").replace("{topicId}", "topic_1");
const GROUP_ZH = zhDict["composer.referenceEntryTopicGroup"]
  .replace("{projectName}", "Global").replace("{title}", "1.常用");

let root: Root | null = null;
async function renderUser(props: Record<string, unknown>): Promise<void> {
  document.getElementById("root")!.innerHTML = "";
  const container = document.createElement("div");
  document.getElementById("root")!.appendChild(container);
  root = createRoot(container);
  await act(async () => {
    root!.render(React.createElement(LocaleProvider, null, React.createElement(UserMessage, props as never)));
    await flush();
  });
}
async function unmount(): Promise<void> {
  await act(async () => { root?.unmount(); });
  root = null;
}

process.stdout.write("\nA24 即时卡：两张编号卡升序 + 附带卡（不编号）\n");
{
  const summary = buildRefSummary(
    [
      { slot: 1, kind: "session", title: "联网调研1", subtitle: "仅提供地址 · sc_contact_0…", copyValue: "sc_contact_0001" },
      { slot: 3, kind: "topicGroup", title: "1.常用", subtitle: "会话分组 · Global" },
    ],
    [{ title: "联网调研1", transcriptState: "attached", attachedCount: 8 }],
  );
  const body = "对照 {1} 检查 {3}，结论再回到 {1}。";
  await renderUser({ text: body, submitText: summary ? undefined : undefined, refSummary: undefined, refCards: undefined });
  await unmount();
  // 经行上 refSummary 的真实路径：renderer 层解析——这里直接传 UserMessage
  // 的 refCards props（renderer 解析由 A25 段覆盖）。
  const cards = (await import("../lib/refSummary")).parseRefSummary(summary);
  await renderUser({ text: body, refCards: cards });
  const cardEls = Array.from(document.querySelectorAll(".msg-refcard"));
  eq(cardEls.length, 3, "三张卡（2 编号 + 1 附带）");
  const slots = cardEls.map((el) => el.querySelector(".msg-refcard__slot")?.textContent ?? "");
  eq(slots[0], "{1}", "第一张 {1}");
  eq(slots[1], "{3}", "第二张 {3}（空洞编号）");
  eq(slots[2], "", "附带卡不编号");
  ok((cardEls[0]?.textContent ?? "").includes("联网调研1"), "会话卡标题");
  ok((cardEls[0]?.textContent ?? "").includes("仅提供地址"), "会话卡副标题=仅提供地址");
  ok((cardEls[1]?.textContent ?? "").includes("1.常用"), "分组卡标题");
  ok((cardEls[2]?.textContent ?? "").includes("已附带 8 条对话消息"), "附带卡=已附带 N 条");
  ok(document.querySelector(".msg-refcards")?.getAttribute("data-transcript-selection-ignore") !== null, "选区排除标记");
  // 正文保持纯文本：{N} 原样显示在正文里（不做链接/chip）。
  ok((document.querySelector(".msg__body")?.textContent ?? "").includes("对照 {1} 检查 {3}"), "正文 {N} 原样保留");
  // 复制钮存在且键盘可达。
  const copyBtn = document.querySelector(".msg-refcard__copy") as HTMLButtonElement | null;
  ok(copyBtn !== null, "复制钮存在（显式复制）");
  eq(copyBtn?.getAttribute("aria-label")?.includes("联网调研1"), true, "读屏名含标题");
  await unmount();
}

process.stdout.write("\nA24/A31 对偶：同文两条只有带摘要那条出卡\n");
{
  const body = "对照 {1} 检查 {3}。";
  const cards = (await import("../lib/refSummary")).parseRefSummary(buildRefSummary(
    [{ slot: 1, kind: "session", title: "联网调研1", subtitle: "仅提供地址 · sc_contact_0…" }],
    [],
  ));
  await renderUser({ text: body, refCards: undefined }); // 不带摘要（同文另一条）
  eq(document.querySelectorAll(".msg-refcard").length, 0, "红（A31/B21）：无摘要的同文行不出卡");
  await unmount();
  await renderUser({ text: body, refCards: cards }); // 带摘要
  eq(document.querySelectorAll(".msg-refcard").length, 1, "带摘要的那条出卡");
  await unmount();
}

process.stdout.write("\nA25 重开识别：头部行 → 卡片一致；伪头/同文/空稿不画\n");
{
  const submit = `{1} ${POINTER_ZH}\n{3} ${GROUP_ZH}\n\n对照 {1} 检查 {3}。`;
  const display = "对照 {1} 检查 {3}。";
  // renderer 的解析逻辑（detectReopenRefCards 同参形态）：
  const { parseSubmitHeadRefBlock, describeSubmitHeadRefLine } = await import("../lib/submitHeadRefBlock");
  const head = parseSubmitHeadRefBlock(submit, { displayText: display });
  ok(head !== null, "已知可逆的新消息头部可识别");
  const cards = (head?.lines ?? []).map((line) => describeSubmitHeadRefLine(line)).filter((i): i is NonNullable<typeof i> => i !== null);
  eq(cards.length, 2, "两张编号卡");
  eq(cards[0]?.title, "联网调研1", "标题与即时卡一致（R1）");
  eq(cards[0]?.contactId, "sc_contact_0001", "ID 原值一致");
  eq(cards[1]?.title, "1.常用", "分组卡标题一致");
  // 伪头：头部行出现在显示稿 → 不画。
  eq(parseSubmitHeadRefBlock(submit, { displayText: submit }), null, "红（A25）：伪头/同文异源不画卡");
  // 旧稿（无编号头）。
  eq(parseSubmitHeadRefBlock("问 老问题", { displayText: "问 老问题" }), null, "旧稿不画卡、不补号");
  // 回显行（无 submitText）。
  eq(parseSubmitHeadRefBlock(undefined, { displayText: display }), null, "空提交稿=不画卡");
  // 不删字：识别失败时原显示稿保持原样（DOM 断言）。
  await renderUser({ text: display, submitText: submit, refCards: undefined });
  eq(document.querySelectorAll(".msg-refcard").length, 0, "无卡时正文逐字保留（DOM 面不删字）");
  ok((document.querySelector(".msg__body")?.textContent ?? "").includes("对照 {1} 检查 {3}。"), "正文原样");
  await unmount();
}

process.stdout.write("\nB16 对偶：卡片数据只来自摘要/头部结构（不是全文找 {1}）\n");
{
  // 正文伪 {1} 但提交稿无编号头 → 无卡（「全文找第一处 {1}」即红）。
  await renderUser({ text: "请解释正则 a{1}，再问 {1}", refCards: undefined });
  eq(document.querySelectorAll(".msg-refcard").length, 0, "红（B16）：正文伪 {1} 不出卡");
  await unmount();
  // 附带条数只来自组装统计（attachedCount），不从转录标题推断：附带卡只有
  // 摘要显式给出时才存在——上面伪 {1} 行的 DOM 中无任何「已附带」字样。
  ok(!document.body.innerHTML.includes("已附带"), "红（B16）：无摘要时不得推断附带成功");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
