// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2657-question-nav-lead.test.tsx
//
// tl2657 提问导航左移 + 独立目录 + 逐问预览状态钉：
//   ① 左缘定位钉：.transcript-shell > .jump-bar 贴正文左缘（left:0，right:0
//      消失）；预览卡向正文展开（left:100%），不再向窗外展开。
//   ② 目录独立滚动：.jump-scroll 自身可滚 + overscroll-behavior:contain——
//      到目录边界不带动正文 scroller；滚目录是浏览候选，正文阅读位置不动。
//   ③ 虚拟化全历史：行模型纯函数（virtualQuestionRows / questionTurnFromRailOffset）
//      逐问对齐，10,000 问也只渲染有界窗口。
//   ④ 逐问预览状态：生成中/未回答/仅附件/索引准备中 徽标区分；已回答不挂徽标。
//   ⑤ 浏览候选不改变阅读位置：hover 只触发按需摘录回调，绝不触发跳转。
//   ⑥ 目录范围标签：索引未就绪 / 部分载入时标明可用范围。

import { readFileSync } from "node:fs";
import { JSDOM } from "jsdom";
import React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  QUESTION_JUMP_OVERSCAN_ROWS,
  QUESTION_JUMP_ROW_PX,
  QuestionJumpBar,
  questionTurnFromRailOffset,
  virtualQuestionRows,
} from "../components/QuestionJumpBar";
import { LocaleProvider } from "../lib/i18n";
import type { QuestionAnchor } from "../lib/transcriptGrouping";

const testDir = dirname(fileURLToPath(import.meta.url));
// Strip comments so declaration parsing never matches prose inside them.
const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");

let passed = 0;
let failed = 0;

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

function rect(top: number, height: number, width: number): DOMRect {
  return { top, bottom: top + height, left: 0, right: width, height, width } as DOMRect;
}

function matchingBlocks(selector: string): string[] {
  const blocks: string[] = [];
  const rule = /([^{}]+)\{([^{}]*)\}/g;
  let match: RegExpExecArray | null;
  while ((match = rule.exec(styles)) !== null) {
    const selectors = match[1].split(",").map((part) => part.trim());
    if (selectors.includes(selector)) blocks.push(match[2]);
  }
  return blocks;
}

console.log("\ntl2657 question navigator lead edge / independent catalog / preview states");

// ── ① 左缘定位钉（CSS 文本断言；破坏即红：右缘回归立即判红） ────────────────
{
  const hostBlock = matchingBlocks(".transcript-shell > .jump-bar").join(";");
  eq(/(?:^|;)\s*left\s*:\s*0/.test(hostBlock), true, "host rule pins the navigator to the transcript's LEFT edge");
  eq(/(?:^|;)\s*right\s*:\s*0/.test(hostBlock), false, "the old right:0 anchor is gone (left-edge move is structural, not cosmetic)");
  const previewBlock = matchingBlocks(".jump-preview").join(";");
  eq(/(?:^|;)\s*left\s*:\s*100%/.test(previewBlock), true, "the preview card expands toward the body (left:100%)");
  eq(/(?:^|;)\s*right\s*:\s*100%/.test(previewBlock), false, "the preview card no longer expands off-screen (right:100% gone)");
}

// ── ② 目录独立滚动钉 ─────────────────────────────────────────────────────────
{
  const scrollBlock = matchingBlocks(".jump-scroll").join(";");
  eq(/(?:^|;)\s*overflow-y\s*:\s*auto/.test(scrollBlock), true, "the catalog scrolls independently (overflow-y:auto)");
  eq(/(?:^|;)\s*overscroll-behavior\s*:\s*contain/.test(scrollBlock), true, "catalog edge scroll never chains into the transcript (overscroll-behavior:contain)");
  eq(matchingBlocks(".jump-scope").length > 0, true, "catalog scope label has styling");
  eq(matchingBlocks(".jump-preview-badge").length > 0, true, "preview state badge has styling");
}

// ── ③ 行模型纯函数 ──────────────────────────────────────────────────────────
{
  eq(questionTurnFromRailOffset(0, 10_000), 0, "row model maps the catalog top to the first question");
  eq(questionTurnFromRailOffset(6_789 * QUESTION_JUMP_ROW_PX + 6, 10_000), 6_789, "row model maps any offset to its exact question (adjacent questions selectable)");
  eq(questionTurnFromRailOffset(999_999, 10_000), 9_999, "row model clamps past the last question");
  eq(questionTurnFromRailOffset(5, 0), null, "an empty session maps to nothing");

  const window = virtualQuestionRows(10_000, 60_000, 240);
  eq(window.first, 60_000 / QUESTION_JUMP_ROW_PX - QUESTION_JUMP_OVERSCAN_ROWS, "the virtual window follows the scroll position (top edge)");
  eq(window.lastExclusive, Math.ceil((60_000 + 240) / QUESTION_JUMP_ROW_PX) + QUESTION_JUMP_OVERSCAN_ROWS, "the virtual window bounds the bottom edge");
  eq(window.lastExclusive - window.first < 100, true, "a 10,000-question session renders a bounded window (~viewport + overscan)");
  const full = virtualQuestionRows(10_000, 0, 0);
  eq(full.lastExclusive - full.first, 10_000, "a zero-size viewport (jsdom harness) keeps the full-render fallback");
  const tail = virtualQuestionRows(40, 999_999, 240);
  eq(tail.first < 40 && tail.lastExclusive === 40, true, "the window clamps at the catalog tail");
}

// ── jsdom 渲染：DOM 钉 + 预览行为 ───────────────────────────────────────────
const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.Element = dom.window.Element;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.Event = dom.window.Event;
globalThis.MouseEvent = dom.window.MouseEvent;
globalThis.localStorage = dom.window.localStorage;

const root = createRoot(document.getElementById("root")!);

const loaded: QuestionAnchor[] = [
  { id: "a1", text: "第一问已回答", turn: 0, loaded: true, response: "第一问的回复", status: "answered" },
  { id: "a2", text: "第二问生成中", turn: 1, loaded: true, status: "streaming" },
  { id: "a3", text: "第三问未回答", turn: 2, loaded: true, status: "unanswered" },
  { id: "a4", text: "[image]", turn: 3, loaded: true, status: "attachments-only" },
];
const jumps: QuestionAnchor[] = [];
const bottoms: number[] = [];
const previewRequests: number[] = [];

await act(async () => {
  root.render(
    <LocaleProvider>
      <QuestionJumpBar
        loadedQuestions={loaded}
        totalQuestions={4}
        activeTurn={3}
        onJump={(question) => jumps.push(question)}
        onJumpBottom={() => bottoms.push(1)}
        onPreviewTurn={(turn) => { previewRequests.push(turn); return Promise.resolve(undefined); }}
      />
    </LocaleProvider>,
  );
  await flushTimers();
});

const bar = document.querySelector(".jump-bar") as HTMLElement;
let rail = document.querySelector(".jump-scroll") as HTMLElement;
bar.getBoundingClientRect = () => rect(0, 240, 56);
rail.getBoundingClientRect = () => rect(0, 240, 32);

eq(bar.getAttribute("data-side"), "left", "the navigator carries the left-side marker (DOM pin)");
eq(Boolean(document.querySelector(".jump-rail")), true, "the catalog renders its inner rail (independent scroll structure)");
eq(Boolean(document.querySelector('.jump-item--bottom[data-bottom="true"]')), true, "the tl1698 bottom anchor renders inside the scrolling catalog");

// ⑤ 浏览候选不改变阅读位置：hover 未加载行触发摘录回调，不触发跳转；
//    mousedown 才是跳转。阅读位置由正文 scroller 拥有，目录浏览零写入。
await act(async () => {
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 18 }));
  await flushTimers();
});
eq(previewRequests.join(","), "", "a hover over a loaded row never requests an excerpt");
eq(jumps.length, 0, "hovering the catalog never jumps (browsing is not navigating)");

// 状态徽标：streaming。
eq(Boolean(document.querySelector('.jump-preview-badge[data-status="streaming"]')), true, "a streaming turn badges as generating");
// 已回答不挂徽标。
eq(Boolean(document.querySelector('.jump-preview-badge[data-status="answered"]')), false, "an answered turn renders no badge");

await act(async () => {
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 30 }));
  await flushTimers();
});
eq(Boolean(document.querySelector('.jump-preview-badge[data-status="unanswered"]')), true, "an unanswered turn badges distinctly");

await act(async () => {
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 42 }));
  await flushTimers();
});
eq(Boolean(document.querySelector('.jump-preview-badge[data-status="attachments-only"]')), true, "an attachment-only turn badges distinctly");

// 索引准备中：未加载行（总问数超出已载范围时 turn 4+ 才存在——这里 4 问全载，
// 改在下方 scope 渲染中覆盖 index-pending 徽标）。

// ⑥ 目录范围标签（语言无关：zh 或 en 的 scopeAll 形态均可）。
const scopeText = document.querySelector(".jump-scope")?.textContent ?? "";
eq(["共 4 问", "4 questions"].includes(scopeText), true, `a fully-loaded short session shows the plain scope (${JSON.stringify(scopeText)})`);

await act(async () => {
  root.render(
    <LocaleProvider>
      <QuestionJumpBar
        loadedQuestions={loaded}
        totalQuestions={400}
        activeTurn={3}
        onJump={(question) => jumps.push(question)}
        onJumpBottom={() => bottoms.push(1)}
        hasOlderHistory={true}
        onPreviewTurn={(turn) => { previewRequests.push(turn); return Promise.resolve(undefined); }}
      />
    </LocaleProvider>,
  );
  await flushTimers();
});
const scopePartial = document.querySelector(".jump-scope")?.textContent ?? "";
eq(/\b400\b/.test(scopePartial) && /\b1\b/.test(scopePartial) && /\b4\b/.test(scopePartial), true, `a partially loaded session labels its browsable range (${JSON.stringify(scopePartial)})`);

// 未加载行 hover：badge = 索引准备中 + 摘录回调触发 + 仍然零跳转。
rail = document.querySelector(".jump-scroll") as HTMLElement;
rail.getBoundingClientRect = () => rect(0, 240, 32);
await act(async () => {
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 100 }));
  await flushTimers();
});
eq(Boolean(document.querySelector('.jump-preview-badge[data-status="index-pending"]')), true, "an unloaded turn badges as index-pending");
eq(previewRequests.join(","), "8", "hovering an unloaded row requests its small excerpt (bounded read)");
eq(jumps.length, 0, "excerpt reads never move the reading position (no jump, no commit)");

// 底部锚点击：onJumpBottom（不经过 onJump）。
await act(async () => {
  rail.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true, button: 0, clientY: 400 * QUESTION_JUMP_ROW_PX - rail.scrollTop }));
  await flushTimers();
});
eq(bottoms.length, 1, "clicking the bottom anchor hits the bottom path only");
eq(jumps.length, 0, "the bottom anchor never routes through the question jump path");

await act(async () => root.unmount());
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
