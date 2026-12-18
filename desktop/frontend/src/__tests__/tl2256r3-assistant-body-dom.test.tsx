// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2256r3-assistant-body-dom.test.tsx
//
// tl2256 R3 验收③（DOM 单份面）：双源并发场景断 DOM 单份——合并点折叠后
// items 只含一份 assistant 正文 → 渲染恰一个 `.msg--assistant .msg__body`
// 气泡；破坏即红对偶=双面共存形态（修前 items）渲染两个气泡（DOM 计数
// 如实反映双绘，证明计数器与气泡面同源，不是摆设）。
// 渲染不因源而异（验收④）：页面行面渲染全文形态与 live 面同构（同一
// AssistantMessage 组件，无源分叉）。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Item, State } from "../lib/useController";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`); failed += 1; process.exitCode = 1; }
}

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
  MutationObserver: dom.window.MutationObserver,
  InputEvent: dom.window.InputEvent,
  KeyboardEvent: dom.window.KeyboardEvent,
  MouseEvent: dom.window.MouseEvent,
  File: dom.window.File,
  FileReader: dom.window.FileReader,
});

const { LocaleProvider } = await import("../lib/i18n");
const { AssistantMessage } = await import("../components/Message");
const { historyMessagesToItems, initialState, reducer } = await import("../lib/useController");

const TURN_ID = "turn-tl2256r3-dom";
const MSG_ID = "01JZTL2256R3DOMAAAAAAAAAAAAA";
const PROMPT = "出包前把装机验证清单过一遍";
const BODY = "包161 验证收口：8 项高频路径 5 过 1 返修 2 待实测，证据已归档 tmp/cdp-161。";
const REASONING = "先核对六步装机链，再逐件对照 handoff 条目。";

async function renderAssistantRows(rows: { id: string }[]): Promise<void> {
  // 每块清场重挂——计数只反映本块 items（不受前块 DOM 残留干扰）。
  dom.window.document.getElementById("root")!.innerHTML = "";
  const container = dom.window.document.createElement("div");
  dom.window.document.getElementById("root")!.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <LocaleProvider>
        {rows.map((row) => <AssistantMessage key={row.id} item={row as never} />)}
      </LocaleProvider>,
    );
  });
}

// 同文气泡计数：含 BODY 正文的 `.msg--assistant` 元素数（与现场 dup 语义同构
// ——「同文本两份 msg__body<msg--assistant 同构气泡」；组件内部 reasoning/
// text 分支各挂 msg__body，按元素级文本匹配免结构漂移）。
function countBubbles(): number {
  let count = 0;
  for (const el of Array.from(dom.window.document.querySelectorAll(".msg--assistant"))) {
    if ((el.textContent ?? "").includes("包161 验证收口")) count += 1;
  }
  return count;
}

function settledLiveTurn(s: State): State {
  s = reducer(s, { type: "event", e: { kind: "user_input", turnId: TURN_ID, text: PROMPT, seq: 100 } });
  s = reducer(s, { type: "event", e: { kind: "turn_started", turnId: TURN_ID, seq: 101 } });
  s = reducer(s, { type: "stream_batch", segments: [{ kind: "reasoning", delta: REASONING, seq: 102 }, { kind: "text", delta: BODY, seq: 103 }] });
  s = reducer(s, { type: "event", e: { kind: "turn_done", turnId: TURN_ID, seq: 104 } });
  return s;
}

function pageItems(): Item[] {
  return historyMessagesToItems([
    { role: "user", content: PROMPT },
    { role: "assistant", content: BODY, reasoning: REASONING, messageId: MSG_ID },
  ] as unknown as never[], "h", 0).items;
}

// 破坏即红对偶：双面共存 items（修前形态）→ DOM 两个气泡（计数如实反映双绘）。
{
  let s: State = reducer(initialState, { type: "reset" });
  s = settledLiveTurn(s);
  const dualFaceRows = [...pageItems(), ...s.items.filter((i): i is Extract<Item, { kind: "assistant" }> => i.kind === "assistant" && i.text === BODY)];
  await renderAssistantRows(dualFaceRows);
  eq(countBubbles(), 2, "破坏即红对偶：双面 items → DOM 两个 msg__body 气泡（修前双绘形态）");
}

// 修复面：rebase 折叠后 items 单份 → DOM 恰一个气泡（页面行面全文渲染）。
{
  let s: State = reducer(initialState, { type: "reset" });
  s = settledLiveTurn(s);
  s = reducer(s, { type: "history_rebase", items: pageItems(), startTurn: 0, totalTurns: 3, hasOlder: false });
  const bodyRows = s.items.filter((i): i is Extract<Item, { kind: "assistant" }> => i.kind === "assistant" && i.text === BODY);
  eq(bodyRows.length, 1, "rebase 折叠后 items 单份（模型面）");
  await renderAssistantRows(s.items.filter((i): i is Extract<Item, { kind: "assistant" }> => i.kind === "assistant"));
  eq(countBubbles(), 1, "R3-③：DOM 恰一个 msg__body 气泡（单份渲染的视觉面）");
  ok((dom.window.document.querySelector(".msg--assistant .msg__body")?.textContent ?? "").includes("包161 验证收口"), "R3-④：留存页面行渲染全文（渲染不因源而异——页行面与 live 面同构全文）");
}

process.stdout.write(`\ntl2256r3 assistant body DOM: ${passed} passed, ${failed} failed\n`);
// jsdom + 组件内定时器（CardTime 的 useTick interval）吊住事件循环——显式收尾。
if (failed > 0) process.exit(1);
process.exit(0);
