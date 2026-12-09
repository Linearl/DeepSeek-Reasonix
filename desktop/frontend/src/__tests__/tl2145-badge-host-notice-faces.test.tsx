// Run: node scripts/tsx-test.mjs src/__tests__/tl2145-badge-host-notice-faces.test.tsx
//
// tl2145: 技能徽章补两面（tl2129 盘点 #4，tl2124 延伸半边）——
//   面 D（一般 notice）: NoticeCard 普通文本分支（notice-line__body，此前纯文本
//     直出）接 InvocationRichText——与 tl2124 三面同一提取器同一 Badge。
//   面 E（host 注入块）: HostProtocolNoticeCard 展开态正文（host-protocol-bar__body
//     的 <pre>，此前原文直出）接同一渲染道——hostGuidanceRows 产物正文可能以
//     已知技能命令开头。
//
// 提取契约（tl1947/tl2124 语义不变）：无结构化 submit 配对的面只走 metadata
// 白名单 leading-slash fallback——正文以【已知技能命令】开头才出徽章；未知命令、
// 路径形态、中段 slash、前导语先行一律纯文本。
//
// 零 DOM 变化规则（本套件的破坏即红对偶）：no-badge 时 InvocationRichText 原样
// 返回字符串——notice-line__body / <pre> 保持单文本节点，与接线前逐字节一致。
// 「删白名单命中即红复绿」：徽章断言在 metadata 表删掉该命令后转红（徽章消失），
// 恢复后复绿；零 DOM 断言在两态都保持绿（no-badge 面不受白名单影响）。

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import React, { act } from "react";
import { createRoot, type Root } from "react-dom/client";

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

const SKILL_META = { "code-reviewer": { kind: "skill" as const } };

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

const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");
const { InvocationMetadataContext } = await import("../components/Message");
const { NoticeCard, HostProtocolNoticeCard } = await import("../components/TranscriptCards");

const rootEl = document.getElementById("root")!;
let liveRoot: Root | null = null;
// 面 metadata Provider——生产环境由 Transcript.tsx 全 transcript 包裹，
// 这里同构。context 经 Message.tsx 的 re-export 面导入（钉住历史 import 面）。
const render = async (node: React.ReactElement, metadata: Record<string, { kind: "skill" | "subagent"; color?: string }> = SKILL_META) => {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
  liveRoot = createRoot(rootEl);
  await act(async () => {
    liveRoot!.render(
      React.createElement(InvocationMetadataContext.Provider, { value: metadata },
        React.createElement(LocaleProvider, null, node)),
    );
    await new Promise((r) => setTimeout(r, 0));
  });
};
const click = async (el: Element) => {
  await act(async () => {
    el.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    await new Promise((r) => setTimeout(r, 0));
  });
};

// 零 DOM 变化断言：容器必须恰有一个子节点且为文本节点（TEXT_NODE=3），
// 文本逐字等于原文——包装 span、多节点、结构变化一律红。
function assertSingleTextNode(containerSelector: string, expected: string, label: string) {
  const container = document.querySelector(containerSelector);
  const only = container?.childNodes.length === 1 ? container!.childNodes[0] : null;
  ok(only !== null && only.nodeType === 3 && only.textContent === expected, label);
}

const noticeItem = (text: string, extra: Record<string, unknown> = {}) =>
  ({ kind: "notice", id: `n-${Math.random().toString(36).slice(2)}`, level: "info", text, createdAt: Date.now(), ...extra } as never);

console.log("\ntl2145 技能徽章补两面（一般 notice / host 注入块）");

console.log("── 面 D：一般 notice（NoticeCard 普通文本分支 notice-line__body）──────");
{
  // D1 验收①：notice 文本以已知技能命令开头 → 徽章渲染（正文 + 徽章同面）。
  await render(<NoticeCard item={noticeItem("/code-reviewer 检查一下这条 notice")} />);
  const badge = document.querySelector(".notice-line__body .invocation-display--message.invocation-display--skill");
  ok(badge !== null, "D1 notice 以 /code-reviewer 开头 → 徽章渲染在 notice-line__body 行内");
  ok((badge?.querySelector(".invocation-display__name")?.textContent ?? "") === "Code Reviewer", "D1 徽章名走 invocationLabel（Code Reviewer）");
  ok((document.querySelector(".notice-line__body")?.textContent ?? "").includes("检查一下这条 notice"), "D1 徽章不吞正文（参数文本保留）");
  ok(badge?.querySelector("svg") !== null, "D1 技能徽章带图标");

  // D2 破坏即红对偶（删白名单命中即红）：空 metadata 表 → 无徽章。徽章断言
  // （D1）在白名单删掉该命令后即红，本条守卫「空表=纯文本」不复挂徽章。
  await render(<NoticeCard item={noticeItem("/code-reviewer 检查一下这条 notice")} />, {});
  ok(document.querySelector(".notice-line__body .invocation-display") === null,
    "D2 空 metadata 表 → 无徽章（白名单守卫生效，删命中即 D1 红复绿后此处恒绿）");

  // D3 白名单守卫三连（tl2124 同口径）：未知命令/路径形态/中段 slash 一律纯文本。
  await render(<NoticeCard item={noticeItem("/totally-unknown-cmd 参数")} />);
  ok(document.querySelector(".notice-line__body .invocation-display") === null, "D3 未知命令（不在 metadata 表）→ 纯文本");
  await render(<NoticeCard item={noticeItem("/usr/local/bin/tool --flag")} />);
  ok(document.querySelector(".notice-line__body .invocation-display") === null, "D3 路径形态 /usr/... → 纯文本");
  await render(<NoticeCard item={noticeItem("请先跑 /code-reviewer 再说")} />);
  ok(document.querySelector(".notice-line__body .invocation-display") === null, "D3 中段 slash → 纯文本（leading-slash 契约）");

  // D4 零 DOM 变化断言（破坏即红对偶：无条件包 span/包装容器即红）——
  //   无 slash 普通文本：notice-line__body 保持单文本节点、逐字节同接线前。
  const PLAIN_NOTICE = "投递未完成：目标会话正忙，稍后自动重试。";
  await render(<NoticeCard item={noticeItem(PLAIN_NOTICE)} />);
  assertSingleTextNode(".notice-line__body", PLAIN_NOTICE, "D4 无命令普通文本 → 单文本节点逐字（no-badge DOM 零变化）");
  //   白名单未命中的 no-badge 形态同钉（未知命令文本也走原样字符串）。
  await render(<NoticeCard item={noticeItem("/totally-unknown-cmd 参数")} />);
  assertSingleTextNode(".notice-line__body", "/totally-unknown-cmd 参数", "D4 白名单未命中（未知命令）→ 同样单文本节点零变化");

  // D5 边界钉（同 tl2124 A6 口径）：前导语先行的 notice（slash 不居首）不出徽章，
  //   若未来要在此面出徽章必须先给结构化通道（禁启发式剥壳）。
  await render(<NoticeCard item={noticeItem("以下命令未能应用：\n/code-reviewer 检查一下")} />);
  ok(document.querySelector(".notice-line__body .invocation-display") === null, "D5 前导语先行 → slash 不居首 → 无徽章（边界钉）");

  // D6 分支守护：decisionReceipt 分支不受影响——结构化回执行替代正文分支，
  //   徽章道不波及（completion 摘要分支同理不在本件改动面）。
  await render(
    <NoticeCard item={noticeItem("结构化摘要文本", { decisionReceipt: { kind: "ask", outcome: "answered" } })} />,
  );
  ok(document.querySelector(".notice-line__decision-receipt") !== null, "D6 decisionReceipt 分支走结构化回执行");
  ok(document.querySelector(".notice-line__body") === null, "D6 结构化分支不渲染 notice-line__body（徽章道不波及）");
}

console.log("── 面 E：host 注入块（HostProtocolNoticeCard 展开态 <pre>）──────────");
{
  // 现场同构 hostGuidanceRows 产物：↪ 前缀 + 正文以已知技能命令开头
  // （hostProtocolNoticeBody 剥前缀后 slash 居首）。
  const HOST_WITH_SKILL = "↪ /code-reviewer 请审查当前回合的改动";

  // E1 验收②：折叠态（默认）不出徽章（摘要条首行预览保持纯文本、<pre> 不挂载）；
  //   点击展开 → 徽章渲染在 host-protocol-bar__body 内。
  await render(<HostProtocolNoticeCard item={noticeItem(HOST_WITH_SKILL)} />);
  ok(document.querySelector(".notice-line--host-protocol .host-protocol-bar") !== null, "E1 折叠条形态在（tl1350 面不回归）");
  ok(document.querySelector(".host-protocol-bar__summary")?.textContent === "/code-reviewer 请审查当前回合的改动", "E1 折叠态摘要条首行预览逐字（纯文本不加徽章）");
  ok(document.querySelector(".host-protocol-bar__body") === null, "E1 折叠态 <pre> 不挂载（徽章不泄漏）");
  await click(document.querySelector(".host-protocol-bar")!);
  const badge = document.querySelector(".host-protocol-bar__body .invocation-display--message.invocation-display--skill");
  ok(badge !== null, "E1 展开态 /code-reviewer → 徽章渲染在 host-protocol-bar__body 行内");
  ok((badge?.querySelector(".invocation-display__name")?.textContent ?? "") === "Code Reviewer", "E1 徽章名 Code Reviewer");
  ok((document.querySelector(".host-protocol-bar__body")?.textContent ?? "").includes("请审查当前回合的改动"), "E1 徽章不吞正文");
  const preTag = document.querySelector(".host-protocol-bar__body");
  ok(preTag?.tagName === "PRE", "E1 载体仍是 <pre>（白空间形态不换）");

  // E2 破坏即红对偶（删白名单命中即红）：空 metadata 表 → 展开态无徽章。
  await render(<HostProtocolNoticeCard item={noticeItem(HOST_WITH_SKILL)} />, {});
  await click(document.querySelector(".host-protocol-bar")!);
  ok(document.querySelector(".host-protocol-bar__body .invocation-display") === null,
    "E2 空 metadata 表 → 无徽章（白名单守卫生效，删命中即 E1 红复绿后此处恒绿）");

  // E3 白名单守卫三连（tl2124 同口径）。
  await render(<HostProtocolNoticeCard item={noticeItem("↪ /usr/local/bin/tool --flag")} />);
  await click(document.querySelector(".host-protocol-bar")!);
  ok(document.querySelector(".host-protocol-bar__body .invocation-display") === null, "E3 路径形态 /usr/... → 纯文本");
  await render(<HostProtocolNoticeCard item={noticeItem("↪ Compact the preceding conversation prefix into a durable resume briefing. Then run /code-reviewer") } />);
  await click(document.querySelector(".host-protocol-bar")!);
  ok(document.querySelector(".host-protocol-bar__body .invocation-display") === null,
    "E3 host 引导语先行（slash 中段）→ 无徽章（leading-slash 契约，host lead 锚点形态）");
  await render(<HostProtocolNoticeCard item={noticeItem("↪ /totally-unknown-cmd 参数")} />);
  await click(document.querySelector(".host-protocol-bar")!);
  ok(document.querySelector(".host-protocol-bar__body .invocation-display") === null, "E3 未知命令 → 纯文本");

  // E4 零 DOM 变化断言（破坏即红对偶）：host 引导正文无已知命令开头 →
  //   <pre> 保持单文本节点、逐字节同接线前（含换行的多行 host 块）。
  const PLAIN_HOST = [
    "<session-context>",
    "project: reasonix fork",
    "</session-context>",
  ].join("\n");
  await render(<HostProtocolNoticeCard item={noticeItem(PLAIN_HOST)} />);
  await click(document.querySelector(".host-protocol-bar")!);
  assertSingleTextNode(".host-protocol-bar__body", PLAIN_HOST, "E4 多行 host 块无命令开头 → <pre> 单文本节点逐字（no-badge DOM 零变化）");
}

try {
  if (liveRoot) {
    await act(async () => { liveRoot!.unmount(); });
  }
} catch { /* harness teardown */ }

console.log(`\ntl2145 两面: ${passed} checks passed, ${failed} failed`);
if (failed > 0) process.exit(1);
assert.ok(true);
