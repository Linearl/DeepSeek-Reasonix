// Run: npx tsx src/__tests__/tl2467-steer-refcard.test.tsx
//
// tl2467: steer 消息引用其他对话时卡片未渲染——[N]（{N} 占位）显示为纯文本。
// 根因：steer 注入记为 info notice（↪ 前缀，useController.steer case），渲染
// 走 SteerCard；tl2413 的卡片解析只挂 user 行（refSummary/重开识别），notice
// 路径零解析 → 编号头块（Composer steer 分支提交的 guidanceSubmitText 随带
// `{N} 条目行` 头）原样铺开成纯文本墙，无卡。
//
// 修法：SteerCard 非 deferred 主面接入与用户消息同一解析源（refSummary.
// refCardsFromHeadBlock ← parseSubmitHeadRefBlock）；「有卡才剥头」，复制钮
// 仍取完整原文。notice 语义（↪ 前缀/role=status/信息型展示）不回退（A3）。
//
// 本文件钉六件事：
//  A1 编号头块 steer → 引用卡渲染（悬停 title/复制钮/槽位/标题同款）+ 剥头
//     显示体（正文不带头块，与用户消息同款形态）；
//  A2 破坏即红对偶：卡数据只认头块结构——伪 {N} 正文（无合法头块）不出卡
//     不剥字；解析命中但产不出编号卡（裸指针块）不剥头（不净删字）；
//  A3 notice 语义不回退：↪ icon/role=status/title=transcript.steer/复制钮
//     在；复制 payload=完整原文（含头块，重发保真）；
//  D 无引用普通 steer 零改动（无卡、正文逐字）；
//  E deferred 占位面不接卡（723 占位语义保持）；
//  F 历史/重开面同组件即同款（SteerRows notice 行同走 SteerCard，本文件
//     直挂渲染等价于历史行路径）。

import { JSDOM } from "jsdom";
import { registerHooks } from "node:module";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";

// TranscriptCards 拉了传递性 CSS import；tsx 无 asset loader，按 Vite 方式
// 重定向到共享 stub（758/1611/2108 同款）。
registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".css") || specifier.endsWith(".svg")) {
      return nextResolve("./asset-stub-for-tests.ts", { ...context, parentURL: import.meta.url });
    }
    return nextResolve(specifier, context);
  },
});

import { STEER_NOTICE_PREFIX } from "../lib/useController";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string, detail = "") {
  if (value) {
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

const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { pretendToBeVisual: true, url: "http://localhost/" });
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
// 断言按 zh 文案写：强制 locale。
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
Object.defineProperty(dom.window.HTMLElement.prototype, "scrollIntoView", { configurable: true, value: () => {} });

// 剪贴板捕获（A3 复制 payload 断言）。
const clipboardWrites: string[] = [];
Object.defineProperty(dom.window.navigator, "clipboard", {
  configurable: true,
  value: { writeText: async (value: string) => { clipboardWrites.push(value); } },
});

const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
const { SteerCard } = await import("../components/TranscriptCards");
const zhDict = ((await import("../locales/zh")) as unknown as { zh: Record<string, string> }).zh;

// 现场同构头块行（tl2413-ref-bubble-dom 同款三语同源对偶产物；模板漂移由
// tl2413-ref-cards 同源对偶测试钉死）。
const POINTER_ZH = zhDict["composer.sessionPointerEntry"]
  .replace("{title}", "联网调研1").replace("{contactId}", "sc_contact_0001").replace("{topicId}", "topic_1");
const GROUP_ZH = zhDict["composer.referenceEntryTopicGroup"]
  .replace("{projectName}", "Global").replace("{title}", "1.常用");
// steer 气泡正文（用户打的那句话）。
const STEER_TEXT = "把这个反馈给 {1}，让他优化下工具，结论同步 {3}。";
// Composer steer 分支提交形态：编号头块（{N} 前缀+条目文案，R9 统一格式化
// 入口产物）+ 空行 + 正文（guidanceSubmitText）。
const STEER_SUBMIT = `{1} ${POINTER_ZH}\n{3} ${GROUP_ZH}\n\n${STEER_TEXT}`;

const rootEl = document.getElementById("root")!;
let liveRoot: Root | null = null;
const render = async (node: React.ReactElement) => {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
  clipboardWrites.length = 0;
  liveRoot = createRoot(rootEl);
  await act(async () => {
    liveRoot!.render(<LocaleProvider>{node}</LocaleProvider>);
    await new Promise((r) => setTimeout(r, 0));
  });
};
const click = async (el: Element) => {
  await act(async () => {
    el.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 0));
  });
};

process.stdout.write("\ntl2467 steer 引用卡（notice 面接同一解析源）\n");

process.stdout.write("\nA1 编号头块 steer → 引用卡渲染 + 剥头显示体\n");
{
  await render(<SteerCard id="tl2467" text={`${STEER_NOTICE_PREFIX}${STEER_SUBMIT}`} />);
  // 破坏即红（A2 主断言）：回归回纯文本 = 这里直接红。
  const cards = Array.from(document.querySelectorAll(".msg-refcard"));
  eq(cards.length, 2, "两张编号卡（1+3）");
  const slots = cards.map((el) => el.querySelector(".msg-refcard__slot")?.textContent ?? "");
  eq(slots[0], "{1}", "第一张槽位 {1}");
  eq(slots[1], "{3}", "第二张槽位 {3}");
  ok((cards[0]?.textContent ?? "").includes("联网调研1"), "会话卡标题");
  ok((cards[1]?.textContent ?? "").includes("1.常用"), "分组卡标题");
  // 悬停预览同款：title 属性=副标题（tl2413 同款「仅提供地址 · 短 ID」）。
  const hover = cards[0]?.getAttribute("title") ?? "";
  ok(hover.length > 0, "卡面带悬停预览（title 属性非空）");
  ok(hover.includes("仅提供地址"), "会话卡悬停副标题（tl2413 同款文案）");
  ok(hover.includes("sc_contact"), "会话卡悬停含短 ID");
  // 显式复制钮同款（!= null 连 undefined 一起拦，防 optional-chaining 假绿）。
  ok((cards[0]?.querySelector(".msg-refcard__copy") ?? null) != null, "卡面复制钮存在");
  // 剥头显示体：正文不带头块（与用户消息同款形态），用户原话逐字保留。
  const bubbleText = document.querySelector(".steer-line__bubble")?.textContent ?? "";
  ok(!bubbleText.includes("[会话指针]"), "显示体剥头（头块行不进正文）");
  ok(bubbleText.includes("把这个反馈给 {1}"), "正文原话逐字保留");
  await unmountAll();
}

process.stdout.write("\nA3 notice 语义不回退（前缀壳/信息型展示/复制保真）\n");
{
  await render(<SteerCard id="tl2467a3" text={`${STEER_NOTICE_PREFIX}${STEER_SUBMIT}`} />);
  ok(document.querySelector(".steer-line__icon") !== null, "↪ icon 在（steer 前缀形态保持）");
  eq(document.querySelector(".steer-line__bubble")?.getAttribute("role"), "status", "气泡 role=status（信息型播报语义保持）");
  const bubbleTitle = document.querySelector(".steer-line__bubble")?.getAttribute("title") ?? "";
  ok(bubbleTitle === zhDict["transcript.steer"], "气泡 title=transcript.steer（信息型展示保持）");
  // meta 行复制钮：payload=完整原文（含头块，重发保真）。
  const metaCopy = document.querySelector(".steer-meta .steer-line__copy") as HTMLButtonElement | null;
  ok(metaCopy !== null, "meta 行复制钮存在");
  await click(metaCopy!);
  eq(clipboardWrites.length, 1, "复制恰好一次");
  eq(clipboardWrites[0], STEER_SUBMIT, "复制 payload=完整提交原文（含头块）");
  await unmountAll();
}

process.stdout.write("\nA2 对偶1：伪 {N} 正文（无合法头块）不出卡不剥字\n");
{
  const fake = "请解释正则 a{1}，再对照 {1} 检查。\n{1} 这行像条目但没有空行终点";
  await render(<SteerCard id="tl2467b" text={`${STEER_NOTICE_PREFIX}${fake}`} />);
  eq(document.querySelectorAll(".msg-refcard").length, 0, "红（B16 对偶）：伪 {N} 不出卡");
  const bubbleText = document.querySelector(".steer-line__bubble")?.textContent ?? "";
  ok(bubbleText.includes("请解释正则 a{1}"), "正文逐字保留（不删字）");
  ok(bubbleText.includes("{1} 这行像条目但没有空行终点"), "伪条目行原样保留");
  await unmountAll();
}

process.stdout.write("\nA2 对偶2：解析命中但产不出编号卡（裸指针块）不剥头\n");
{
  // 旧式裸指针块（无 {N} 前缀）：结构合法但映射不出编号卡——不剥头（净删
  // 字换不来卡=红线），正文原样。
  const bare = `${POINTER_ZH}\n\n普通正文`;
  await render(<SteerCard id="tl2467c" text={`${STEER_NOTICE_PREFIX}${bare}`} />);
  eq(document.querySelectorAll(".msg-refcard").length, 0, "裸指针块不出编号卡");
  const bubbleText = document.querySelector(".steer-line__bubble")?.textContent ?? "";
  ok(bubbleText.includes("[会话指针]"), "裸指针头行原样保留（有卡才剥头）");
  ok(bubbleText.includes("普通正文"), "正文保留");
  await unmountAll();
}

process.stdout.write("\nD 无引用普通 steer 零改动\n");
{
  const plain = "记得补一份对照表再汇报";
  await render(<SteerCard id="tl2467d" text={`${STEER_NOTICE_PREFIX}${plain}`} />);
  eq(document.querySelectorAll(".msg-refcard").length, 0, "无头块=零卡");
  const bubbleText = document.querySelector(".steer-line__bubble")?.textContent ?? "";
  ok(bubbleText.includes(plain), "正文逐字保留");
  ok(document.querySelector(".msg-fold") === null, "短文不进折叠（零改动）");
  await unmountAll();
}

process.stdout.write("\nE deferred 占位面不接卡（723 占位语义保持）\n");
{
  await render(<SteerCard id="tl2467e" text={`${STEER_NOTICE_PREFIX}${STEER_SUBMIT}`} deferred={true} />);
  eq(document.querySelectorAll(".msg-refcard").length, 0, "deferred 占位不出卡");
  ok(document.querySelector(".steer-line__bubble--deferred") !== null, "占位按钮形态保持");
  await unmountAll();
}

process.stdout.write("\nF 剥头后折叠门按显示体计（长正文接 clamp，头块不进行数估算）\n");
{
  // 正文长文（>14 估算行）+ 头块：折叠判定应按剥头后的显示体——若按全文算，
  // 头块行数会吞进折叠门（回归=显示体已剥头但折叠阈值被头块顶高/顶低）。
  const longBody = Array.from({ length: 20 }, (_, i) => `第${i + 1}行对照说明`).join("\n");
  await render(<SteerCard id="tl2467f" text={`${STEER_NOTICE_PREFIX}{1} ${POINTER_ZH}\n\n${longBody}`} />);
  const cards = Array.from(document.querySelectorAll(".msg-refcard"));
  eq(cards.length, 1, "头块出单卡");
  ok(document.querySelector(".msg-fold") !== null, "长正文接折叠容器");
  const foldText = document.querySelector(".msg-fold")?.textContent ?? "";
  ok(!foldText.includes("[会话指针]"), "折叠体内也不带头块（显示体统一剥头）");
  ok(foldText.includes("第1行对照说明"), "折叠体=正文原话");
  await unmountAll();
}

async function unmountAll() {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
    liveRoot = null;
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
