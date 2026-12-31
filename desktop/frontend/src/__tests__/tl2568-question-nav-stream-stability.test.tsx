// Run（在 desktop/frontend 下）：
//   node node_modules/tsx/dist/cli.mjs --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2568-question-nav-stream-stability.test.tsx
//
// tl2568：流式思考持续输出时，右侧问题导航的红色定位刻度反复闪烁。
//
// 根因：useTranscriptQuestionNavigation.ts 的定位初始化副作用以问题列表的引用为依赖。
// 流式输出每来一片都会重建 items 与问题列表（tl2251 的回复预览要跟着内容更新），副作用
// 就先把定位重置为末问，下一动画帧再按视口算回当前问。读者停在中段时，高亮、抽样刻度
// 与无障碍读数每片都「末问 → 当前问」往返一次；QuestionJumpBar 的 200 毫秒颜色过渡把它
// 放大成肉眼可见的闪动。
//
// 修法：定位初始化只跟「末问是谁」走（turn 加 id）。切会话、新提问、回退都会换掉末问，
// 仍重置；其余更新只做位置同步，值不变就不产生重渲染。
//
// 验收矩阵（任务书「修复与验收」第 2、3 条）：
//   A  177 问、只加载末两问，第 177 问锚点距视口顶 390 像素：思考流 / 正文流 / 工具状态
//      变化 / 相同问题列表重建，各 12 次连续三轮。每次重渲染当刻与下一动画帧后，定位、
//      高亮对应的 data-turn 与高亮样式都不动，抽样刻度序列不重选。
//      —— 本段在未修基线上必红（每次都是「末问 → 当前问」）。
//   B  对照：同一数组引用重绘 12 次零变化；末问贴顶时稳定停在末问。
//   C  真实滚动越过问题边界仍能切换（锚点移到视口顶之上再移回）。
//   D  该重置的仍重置：新提问、切换会话、回退两问，重渲染当刻定位落到新的末问。
//   E  内容更新照常生效：回复从流式变为完成时预览文本更新，而定位不动。
//   F  流式期间导航可用：键盘上下跳转仍派发，底部锚仍在。
//   G  短会话、向上读历史（视口停在最早一问）同样稳定。
//   装机复验另记：浅色深色主题与 200% 缩放下的观感，隔离测试覆盖不到。

import { JSDOM } from "jsdom";
import React, { act } from "react";
import type { Item } from "../lib/useController";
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

const dom = new JSDOM('<div id="root"></div><main id="scroller"></main>', {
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
globalThis.localStorage = dom.window.localStorage;

// 受控动画帧：hook 的位置同步排进这个队列，测试自己决定何时执行。
const frames: FrameRequestCallback[] = [];
let frameSequence = 0;
globalThis.requestAnimationFrame = (callback: FrameRequestCallback) => { frames.push(callback); return ++frameSequence; };
globalThis.cancelAnimationFrame = () => {};

// react-dom 要在 JSDOM 全局装好之后再加载。
const { createRoot } = await import("react-dom/client");
const { useTranscriptQuestions } = await import("../lib/useTranscriptQuestionNavigation");
const { QuestionJumpBar } = await import("../components/QuestionJumpBar");
const { LocaleProvider } = await import("../lib/i18n");

type UserItem = Extract<Item, { kind: "user" }>;
type AssistantItem = Extract<Item, { kind: "assistant" }>;
const user = (turn: number, prefix = "u"): UserItem => ({ kind: "user", id: `${prefix}${turn}`, text: `Q${turn}`, historyTurn: turn });
const assistant = (patch: Partial<AssistantItem> = {}): AssistantItem => ({ kind: "assistant", id: "a", text: "", reasoning: "", streaming: true, ...patch });
const tool = (id: string, status: string): Item => ({ kind: "tool", id, status } as unknown as Item);

const scroller = document.getElementById("scroller") as HTMLElement;
scroller.getBoundingClientRect = () => ({ top: 90 }) as DOMRect;
// 锚点是转录里真实存在的行（id = question-anchor-<消息 id>）；位置由这里给定并可随时移动。
const anchorOffsets = new Map<string, number>();
function mountAnchor(itemId: string, offset: number) {
  const id = `question-anchor-${itemId}`;
  let node = document.getElementById(id);
  if (!node) {
    node = document.createElement("div");
    node.id = id;
    node.setAttribute("data-question-anchor", "true");
    scroller.append(node);
  }
  anchorOffsets.set(id, offset);
  node.getBoundingClientRect = () => ({ top: 90 + (anchorOffsets.get(id) ?? 0) }) as DOMRect;
}
function moveAnchor(itemId: string, offset: number) {
  anchorOffsets.set(`question-anchor-${itemId}`, offset);
}

type Navigation = ReturnType<typeof useTranscriptQuestions>;
let navigation: Navigation | null = null;
let scheduleSyncRef: (() => void) | null = null;
const jumps: number[] = [];
const noop = () => {};

function View({ items, start, total }: { items: Item[]; start: number; total: number }) {
  const result = useTranscriptQuestions(items, start, total, scroller, noop, false);
  navigation = result;
  scheduleSyncRef = result[5];
  const [questions, , totalQuestions, activeQuestion] = result;
  return (
    <QuestionJumpBar
      loadedQuestions={questions}
      totalQuestions={totalQuestions}
      activeTurn={activeQuestion}
      onJump={(question: QuestionAnchor) => { jumps.push(question.turn); }}
      onJumpBottom={noop}
    />
  );
}

const root = createRoot(document.getElementById("root")!);
const render = (items: Item[], start = 176, total = 177) => act(() => {
  root.render(<LocaleProvider><View items={items} start={start} total={total} /></LocaleProvider>);
});
const tick = () => act(() => {
  const pending = frames.splice(0);
  for (const callback of pending) callback(performance.now());
});

type RailState = { value: number; turns: number[]; widths: string[]; markers: string };
function rail(): RailState {
  const element = document.querySelector(".jump-scroll") as HTMLElement;
  const items = Array.from(element.querySelectorAll<HTMLElement>(".jump-item:not(.jump-item--bottom)"));
  // 高亮与宽度都从 style 特性文本读：色值是 var(--accent)，JSDOM 对带变量的简写属性解析后读不出来。
  const styleOf = (item: HTMLElement) => (item.firstElementChild as HTMLElement).getAttribute("style") ?? "";
  const highlighted = items.filter((item) => styleOf(item).includes("accent"));
  return {
    value: Number(element.getAttribute("aria-valuenow")),
    turns: highlighted.map((item) => Number(item.dataset.turn)),
    widths: highlighted.map((item) => /width:\s*(\d+px)/.exec(styleOf(item))?.[1] ?? ""),
    markers: items.map((item) => item.dataset.turn).join(","),
  };
}
// 「停在当前问」的完整形态：无障碍读数、唯一一枚高亮及其 data-turn 与宽度。
function settledAt(state: RailState, ariaValue: number, turn: number): boolean {
  return state.value === ariaValue && state.turns.length === 1 && state.turns[0] === turn && state.widths[0] === "18px";
}

console.log("\ntl2568 question navigation stays put while the answer streams");

// ── 场景：177 问的长会话，只加载末两问（turn 175、176），读者停在第 176 问 ──
mountAnchor("u176", -180);
mountAnchor("u177", 390);
const loaded = [user(176), user(177)];
render(loaded);
tick();
eq(settledAt(rail(), 176, 175), true, "starting point: the reader sits on question 176, last question still below");

function stream(label: string, make: (step: number) => Item[]) {
  let departures = 0;
  let reselections = 0;
  const markersBefore = rail().markers;
  for (let round = 0; round < 3; round += 1) {
    for (let step = 1; step <= 12; step += 1) {
      render(make(step));
      const atRender = rail();
      tick();
      const afterFrame = rail();
      if (!settledAt(atRender, 176, 175)) departures += 1;
      if (!settledAt(afterFrame, 176, 175)) departures += 1;
      if (atRender.markers !== markersBefore || afterFrame.markers !== markersBefore) reselections += 1;
    }
  }
  eq(departures, 0, `${label}: 12 updates x 3 rounds, aria value, highlighted data-turn and style never move`);
  eq(reselections, 0, `${label}: sampled marker sequence is never reselected`);
}

// ── A：四类流式更新 ──
stream("reasoning stream", (step) => [...loaded, assistant({ reasoning: "x".repeat(step) })]);
stream("answer text stream", (step) => [...loaded, assistant({ reasoning: "r", text: "y".repeat(step) })]);
stream("tool status changes", (step) => [...loaded, assistant({ reasoning: "r", text: "t" }), tool("t1", step % 2 === 0 ? "done" : "running")]);
stream("identical question list rebuilt", () => [...loaded]);

// ── B：对照 ──
{
  const same = [...loaded, assistant({ reasoning: "r" })];
  let changes = 0;
  for (let step = 0; step < 12; step += 1) {
    render(same);
    tick();
    if (!settledAt(rail(), 176, 175)) changes += 1;
  }
  eq(changes, 0, "control: rerendering the same array 12 times never moves");
}
{
  moveAnchor("u177", -20);
  scheduleSyncRef!();
  tick();
  eq(settledAt(rail(), 177, 176), true, "control: with the last question at the viewport top the position is the last question");
  let changes = 0;
  for (let step = 1; step <= 12; step += 1) {
    render([...loaded, assistant({ reasoning: "x".repeat(step) })]);
    tick();
    if (!settledAt(rail(), 177, 176)) changes += 1;
  }
  eq(changes, 0, "control: last question pinned to the top stays put through 12 updates");
  moveAnchor("u177", 390);
  scheduleSyncRef!();
  tick();
}

// ── C：真实滚动越过问题边界仍能切换 ──
{
  moveAnchor("u177", -20);
  scheduleSyncRef!();
  tick();
  eq(settledAt(rail(), 177, 176), true, "scrolling past the boundary switches to the last question");
  moveAnchor("u177", 390);
  scheduleSyncRef!();
  tick();
  eq(settledAt(rail(), 176, 175), true, "scrolling back switches to the question at the top again");
}

// ── D：该重置的仍重置（看重渲染当刻；每步之后清空动画帧队列，不带陈旧的位置同步进下一步） ──
{
  mountAnchor("u178", 620);
  render([user(176), user(177), assistant({ reasoning: "r", text: "answer", streaming: false }), user(178)], 176, 178);
  const afterNewQuestion = rail();
  tick();
  eq(afterNewQuestion.value, 178, "a new question moves the position to the new last question");
  render([user(3, "s2-"), user(4, "s2-")], 3, 4);
  const afterSwitch = rail();
  tick();
  eq(afterSwitch.value, 4, "switching sessions moves the position to that session's last question");
  // 回到长会话的末三问，读者停在第 177 问：第 176、177 问都在视口顶之上，第 178 问还在下方。
  moveAnchor("u177", -10);
  moveAnchor("u178", 390);
  render([user(176), user(177), user(178)], 176, 178);
  tick();
  eq(settledAt(rail(), 177, 176), true, "three loaded questions: the reader sits on question 177");
  render([user(176)], 176, 176);
  const afterRewind = rail();
  tick();
  eq(afterRewind.value, 176, "rewinding two questions moves the position to the question that is now last");
  moveAnchor("u177", 390);
  scheduleSyncRef!();
  tick();
}

// ── E：内容更新照常生效，定位不动 ──
{
  render([user(176), user(177), assistant({ reasoning: "thinking" })]);
  tick();
  eq(settledAt(rail(), 176, 175), true, "back on question 176 before the reply update");
  // 回复预览挂在「最后一个 user」（user(177)=turn 176）名下——assistant 紧随其后。
  const streamingPreview = navigation![1].get(176)?.response;
  render([user(176), user(177), assistant({ reasoning: "thinking", text: "settled answer", streaming: false })]);
  tick();
  const settledPreview = navigation![1].get(176)?.response;
  eq(streamingPreview, undefined, "preview carries no reply while the answer is streaming");
  eq(settledPreview, "settled answer", "preview picks up the reply once it settles");
  eq(settledAt(rail(), 176, 175), true, "the reply update leaves the position where it was");
}

// ── F：流式期间导航可用 ──
{
  render([...loaded, assistant({ reasoning: "x" })]);
  tick();
  const element = document.querySelector(".jump-scroll") as HTMLElement;
  const press = (key: string) => act(() => {
    element.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key, bubbles: true }));
  });
  jumps.length = 0;
  press("ArrowDown");
  press("ArrowUp");
  // 从第 176 问向下是第 177 问；向上是第 175 问（未加载，派发的是占位锚）。
  eq(jumps.join(","), "176,174", "keyboard jumps still dispatch to the next and the previous question mid-stream");
  eq(document.querySelectorAll(".jump-item--bottom").length, 1, "the bottom anchor is still rendered mid-stream");
}

// ── G：短会话、向上读历史 ──
{
  // 三问的短会话：前两问都在视口顶之上，读者停在第 2 问，第 3 问还在下方。
  mountAnchor("s3-1", -150);
  mountAnchor("s3-2", -10);
  mountAnchor("s3-3", 390);
  render([user(1, "s3-"), user(2, "s3-"), user(3, "s3-")], 1, 3);
  tick();
  eq(settledAt(rail(), 2, 1), true, "short session: the reader sits on question 2 of 3");
  let changes = 0;
  for (let step = 1; step <= 12; step += 1) {
    render([user(1, "s3-"), user(2, "s3-"), user(3, "s3-"), assistant({ text: "z".repeat(step) })], 1, 3);
    tick();
    if (!settledAt(rail(), 2, 1)) changes += 1;
  }
  eq(changes, 0, "short session: 12 updates never move the position");

  mountAnchor("h1", -10);
  mountAnchor("h2", 300);
  render([user(1, "h"), user(2, "h")], 1, 177);
  tick();
  eq(settledAt(rail(), 1, 0), true, "reading up into history: the reader sits on the earliest loaded question");
  changes = 0;
  for (let step = 1; step <= 12; step += 1) {
    render([user(1, "h"), user(2, "h"), assistant({ reasoning: "x".repeat(step) })], 1, 177);
    tick();
    if (!settledAt(rail(), 1, 0)) changes += 1;
  }
  eq(changes, 0, "reading up into history: 12 updates never move the position");
}

await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
await act(() => root.unmount());
dom.window.close();

console.log(`\ntl2568 question navigation stream stability: ${passed} passed, ${failed} failed`);
process.exitCode = failed > 0 ? 1 : 0;
