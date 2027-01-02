// Run: tsx src/__tests__/question-jump-bar.test.tsx

import { JSDOM } from "jsdom";
import React, { act } from "react";
import { createRoot } from "react-dom/client";
import { QUESTION_JUMP_MAX_MARKERS, QUESTION_JUMP_OVERSCAN_ROWS, QuestionJumpBar, questionTurnFromRailY, sampledQuestionTurns } from "../components/QuestionJumpBar";
import { LocaleProvider } from "../lib/i18n";
import type { QuestionAnchor } from "../lib/transcriptGrouping";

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
globalThis.KeyboardEvent = dom.window.KeyboardEvent;
globalThis.localStorage = dom.window.localStorage;

const questions: QuestionAnchor[] = [
  { id: "u1", text: "first question", turn: 0, loaded: true },
  { id: "u2", text: "second question", turn: 1, loaded: true },
  { id: "u3", text: "third question", turn: 2, loaded: true },
];
const jumps: QuestionAnchor[] = [];
const root = createRoot(document.getElementById("root")!);

function ControlledJumpBar({
  loadedQuestions,
  totalQuestions,
}: {
  loadedQuestions: QuestionAnchor[];
  totalQuestions: number;
}) {
  const [activeTurn, setActiveTurn] = React.useState<number | null>(totalQuestions - 1);
  return (
    <QuestionJumpBar
      loadedQuestions={loadedQuestions}
      totalQuestions={totalQuestions}
      activeTurn={activeTurn}
      onJump={(question) => {
        jumps.push(question);
        setActiveTurn(question.turn);
      }}
    />
  );
}

console.log("\nquestion jump bar");

await act(async () => {
  root.render(
    <LocaleProvider>
      <ControlledJumpBar key="short" loadedQuestions={questions} totalQuestions={3} />
    </LocaleProvider>,
  );
  await flushTimers();
});

let bar = document.querySelector(".jump-bar") as HTMLElement;
let rail = document.querySelector(".jump-scroll") as HTMLElement;
bar.getBoundingClientRect = () => rect(0, 240, 56);
rail.getBoundingClientRect = () => rect(0, 240, 32);

await act(async () => {
  // A real mouse activation emits both events. Only mousedown owns the jump.
  rail.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true, button: 0, clientY: 1 }));
  rail.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0, clientY: 1, detail: 1 }));
  await flushTimers();
});
eq(jumps.length, 1, "one physical rail click emits one question jump");
eq(jumps[0]?.id, "u1", "the rail maps its top directly to the first question");

await act(async () => {
  rail.dispatchEvent(new KeyboardEvent("keydown", { bubbles: true, cancelable: true, key: "ArrowDown" }));
  await flushTimers();
});
eq(jumps.length, 2, "one slider keypress emits one question jump");
eq(jumps[1]?.id, "u2", "slider keyboard navigation advances by one exact question");
eq(rail.getAttribute("aria-valuenow"), "2", "the slider exposes its active absolute question");

const sampled = sampledQuestionTurns(10_000, 6_789);
eq(sampled.length, QUESTION_JUMP_MAX_MARKERS, "very long sessions keep a fixed marker count");
eq(sampled[0], 0, "aggregated markers retain the first question");
eq(sampled.at(-1), 9_999, "aggregated markers retain the last question");
eq(sampled.includes(6_789), true, "aggregated markers retain the exact active question");
eq(questionTurnFromRailY(120, 0, 240, 10_000), 5_000, "rail geometry maps to an absolute turn without reading marker layout");

const longQuestions: QuestionAnchor[] = [questions[0], { id: "u10000", text: "last loaded question", turn: 9_999, loaded: true }];
await act(async () => {
  root.render(
    <LocaleProvider>
      <ControlledJumpBar key="long" loadedQuestions={longQuestions} totalQuestions={10_000} />
    </LocaleProvider>,
  );
  await flushTimers();
});
bar = document.querySelector(".jump-bar") as HTMLElement;
rail = document.querySelector(".jump-scroll") as HTMLElement;
bar.getBoundingClientRect = () => rect(0, 240, 56);
rail.getBoundingClientRect = () => rect(0, 240, 32);
// tl2657 行模型：目录可滚动后，虚拟窗口按视口（mock 240px）+ overscan 有界
// 渲染。挂载时视口未就绪退化为全渲染，先触发一次 scroll 让窗口按 mock 视口
// 重算——这也是真实环境窗口尺寸变化的同步路径。
rail.scrollTop = 0;
await act(async () => {
  rail.dispatchEvent(new Event("scroll"));
  await flushTimers();
});
const markers = Array.from(document.querySelectorAll<HTMLElement>(".jump-item"));
const bounded = Math.ceil(240 / 12) + 2 * QUESTION_JUMP_OVERSCAN_ROWS + 1;
eq(markers.length <= bounded, true, `10,000 questions render only the virtual window (${markers.length} <= ${bounded} rows)`);
eq(markers.length < 10_000, true, "10,000 questions never render the whole catalog");
for (const marker of markers) {
  marker.getBoundingClientRect = () => { throw new Error("marker geometry must not be read"); };
}

const unloadedTurn = 6_789;
await act(async () => {
  // tl2657 行模型：目录滚到目标行附近（浏览候选），行偏移命中即逐问对齐——
  // 10,000 问下任意相邻两问都可单独选中，不再受 60 刻度抽样限制。
  rail.scrollTop = unloadedTurn * 12 - 100;
  rail.dispatchEvent(new Event("scroll"));
  await flushTimers();
  // 目标行中心相对目录顶：offsetY = clientY - railTop + scrollTop = 6789*12 + 6。
  const clientY = (unloadedTurn * 12 + 6) - rail.scrollTop;
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY }));
  rail.dispatchEvent(new MouseEvent("mousedown", { bubbles: true, cancelable: true, button: 0, clientY }));
  await flushTimers();
});
eq(jumps.at(-1)?.turn, unloadedTurn, "the scrolling catalog still targets the exact unloaded question");
eq(jumps.at(-1)?.loaded, false, "an unloaded aggregate target keeps the lazy-load contract");

// ── tl2251: the hover preview renders the agent-side response segment.
// 破坏即红：带 response 的锚点 hover 后卡片 DOM 必含回复段；无回复/空白
// 回复的锚点不渲染空段。
const questionsWithResponse: QuestionAnchor[] = [
  { id: "r1", text: "第一问怎么处理", turn: 0, loaded: true, response: "第一问的回复正文" },
  { id: "r2", text: "第二问没有回复", turn: 1, loaded: true },
  { id: "r3", text: "第三问只有空白回复", turn: 2, loaded: true, response: "   \n  " },
];
await act(async () => {
  root.render(
    <LocaleProvider>
      <ControlledJumpBar key="response" loadedQuestions={questionsWithResponse} totalQuestions={3} />
    </LocaleProvider>,
  );
  await flushTimers();
});
bar = document.querySelector(".jump-bar") as HTMLElement;
rail = document.querySelector(".jump-scroll") as HTMLElement;
bar.getBoundingClientRect = () => rect(0, 240, 56);
rail.getBoundingClientRect = () => rect(0, 240, 32);

await act(async () => {
  // tl2657 行模型：Turn 0 的行中心 = 0 × 12 + 6。
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 6 }));
  await flushTimers();
});
eq(document.querySelector(".jump-preview-response")?.textContent, "第一问的回复正文", "a non-empty response renders the agent-side segment");

await act(async () => {
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 18 }));
  await flushTimers();
});
eq(document.querySelector(".jump-preview-response"), null, "a response-less turn renders no empty response segment");

await act(async () => {
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 30 }));
  await flushTimers();
});
eq(document.querySelector(".jump-preview-response"), null, "a whitespace-only response renders no response segment");
eq(Boolean(document.querySelector(".jump-preview")), true, "a whitespace-only response still shows the question-side card");

// 未加载聚合轮次：placeholder 卡沿用，不带回复段，不崩。
await act(async () => {
  root.render(
    <LocaleProvider>
      <ControlledJumpBar key="placeholder-response" loadedQuestions={[questionsWithResponse[0]]} totalQuestions={50} />
    </LocaleProvider>,
  );
  await flushTimers();
});
bar = document.querySelector(".jump-bar") as HTMLElement;
rail = document.querySelector(".jump-scroll") as HTMLElement;
bar.getBoundingClientRect = () => rect(0, 240, 56);
rail.getBoundingClientRect = () => rect(0, 240, 32);
await act(async () => {
  // tl2657 行模型：Turn 30 的行中心 = 30 × 12 + 6 = 366；目录滚过 300px 后
  // 它落在视口内（clientY = 366 − 300）。
  rail.scrollTop = 300;
  rail.dispatchEvent(new Event("scroll"));
  await flushTimers();
  rail.dispatchEvent(new MouseEvent("mousemove", { bubbles: true, clientY: 66 }));
  await flushTimers();
});
eq(document.querySelector(".jump-preview")?.getAttribute("data-placeholder"), "true", "an unloaded turn still shows the placeholder card");
eq(document.querySelector(".jump-preview-response"), null, "the placeholder card carries no response segment");

await act(async () => root.unmount());
dom.window.close();

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
