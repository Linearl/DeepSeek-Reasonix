// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2256r4-identity-chain-dom.test.tsx
//
// tl2256 R4（验收门槛 1/3 的 DOM 面）：恢复矩阵与现场报障路径的实际 DOM
// 断言——主问题 1、同轮补充 1、提前删除/重复显示/漏显都算失败。状态数组面
// 判定见 tl2256r4-identity-chain.test.ts（73 断言）；本文件把同一批场景
// 物化到组件层，按气泡元素计数（与现场「两份同构气泡」语义同构）。
//
// 破坏即红对偶（与 node 文件同源四守卫）：撤直发关联→场景 A 红；撤 steer
// 身份透传→场景 B 前半红；撤回执补身份→场景 B 后半红；摘异 ID 不退回文本
// 比较→场景 D 红。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Item, State } from "../lib/useController";

let passed = 0;
let failed = 0;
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
const { AssistantMessage, UserMessage } = await import("../components/Message");
const { SteerCard } = await import("../components/TranscriptCards");
const { initialState, reducer, STEER_NOTICE_PREFIX } = await import("../lib/useController");

const PROMPT = "拉取 main 后把引用删除的三选一菜单做出来 @[clipboard.png](.reasonix/attachments/a.png)";
const PROMPT_PERSISTED = "拉取 main 后把引用删除的三选一菜单做出来 @.reasonix/attachments/a.png";
const PROMPT_KEY = "拉取 main 后把引用删除的三选一菜单做出来";
const STEER_TEXT = `${STEER_NOTICE_PREFIX}补一张时序图佐证`;
const STEER_BODY = "补一张时序图佐证";
const MSG_MAIN = "01JZR4DOMMAINAAAAAAAAAAAAAAAAAA";
const MSG_MAIN2 = "01JZR4DOMMAINBBBBBBBBBBBBBBBBBB";
const MSG_STEER = "01JZR4DOMSTEERAAAAAAAAAAAAAAAAA";
const ANSWER_A = "回答 A：三选一菜单已有设计稿，先落删除菜单。";

async function renderRows(rows: { id: string; kind: string }[]): Promise<void> {
  // 每块清场重挂——计数只反映本块 items。
  dom.window.document.getElementById("root")!.innerHTML = "";
  const container = dom.window.document.createElement("div");
  dom.window.document.getElementById("root")!.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <LocaleProvider>
        {rows.map((row) => {
          if (row.kind === "user") {
            const item = row as unknown as Extract<Item, { kind: "user" }>;
            return <UserMessage key={row.id} text={item.text} submitText={item.submitText} id={row.id} />;
          }
          if (row.kind === "notice") {
            const item = row as unknown as Extract<Item, { kind: "notice" }>;
            return <SteerCard key={row.id} id={row.id} text={item.text} deferred={item.steerDeferred === true} createdAt={item.createdAt} />;
          }
          const item = row as unknown as Extract<Item, { kind: "assistant" }>;
          return <AssistantMessage key={row.id} item={item as never} />;
        })}
      </LocaleProvider>,
    );
  });
}

function countUserBubbles(fragment: string): number {
  let count = 0;
  for (const el of Array.from(dom.window.document.querySelectorAll(".msg--user"))) {
    if ((el.textContent ?? "").includes(fragment)) count += 1;
  }
  return count * 0 + count; // 保持元素级计数语义
}
function countSteerBubbles(): number {
  return Array.from(dom.window.document.querySelectorAll(".steer-line__bubble"))
    .filter((el) => (el.textContent ?? "").includes(STEER_BODY)).length;
}

// ── 场景 A：现场报障路径（直发→受理回执标签→切回 rebase）───────────────────
console.log("\n场景 A: 直发身份链——切回 rebase 后主问题 1、回答顺序不变");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "user", text: PROMPT, seq: 7, submissionId: "sub-dom" } as never);
  s = reducer(s, { type: "turn_admitted", turnId: "turn-dom", submissionId: "sub-dom", messageId: MSG_MAIN } as never);
  s = reducer(s, {
    type: "history_rebase",
    items: [
      { kind: "user", id: "he:0", text: PROMPT_PERSISTED, messageId: MSG_MAIN },
      { kind: "assistant", id: "he:1", text: ANSWER_A, reasoning: "", streaming: false, messageId: "01JZR4DOMANSWAAAAAAAAAAAAAAAAA" },
    ],
    startTurn: 1, totalTurns: 3, hasOlder: false, revision: 2,
  } as never);
  eq(s.items.filter((i) => i.kind === "user").length, 1, "A 状态数组：主问题单份");
  const surface = s.items.filter((i) => i.kind === "user" || i.kind === "assistant" || (i.kind === "notice" && i.text.startsWith(STEER_NOTICE_PREFIX)));
  await renderRows(surface);
  eq(countUserBubbles(PROMPT_KEY), 1, "A DOM：主问题恰一个气泡（隐藏第二份 DOM=失败形态的反面）");
  eq((dom.window.document.querySelector(".msg--assistant")?.textContent ?? "").includes("三选一菜单已有设计稿"), true, "A DOM：回答在屏（顺序不变半边）");
}

// ── 场景 B：同轮补充——历史先到 + 回执后到 + 事件重放补身份折叠 ─────────────
console.log("\n场景 B: steer 身份链——↪ 行全程单份（补身份后再去重的 DOM 证据）");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, {
    type: "history_replace",
    items: [{ kind: "notice", id: "he:s0", text: STEER_TEXT, level: "info", code: "steer", messageId: MSG_STEER, createdAt: 900 }],
    startTurn: 1, totalTurns: 2, hasOlder: false, revision: 2,
  } as never);
  // 回执后到（无共同键，不凭文本拦——现状允许入列）。
  s = reducer(s, { type: "guidance_bubble", text: STEER_BODY, inboxItemId: "item-dom-late", createdAt: 1100 } as never);
  eq(s.items.filter((i) => i.kind === "notice").length, 2, "B 修中形态：气泡+水合行两份（无共同键）");
  await renderRows(s.items.filter((i) => i.kind === "notice"));
  eq(countSteerBubbles(), 2, "B DOM：此刻如实两份（计数器与气泡面同源）");
  // 事件（重放）到达：按队列项号补身份 → 前缀同 id 在场 → 折叠回执气泡。
  const e: Record<string, unknown> = { kind: "steer", text: STEER_BODY, itemId: "item-dom-late", messageId: MSG_STEER, seq: 900 };
  s = reducer(s, { type: "event", e: e as unknown as never });
  eq(s.items.filter((i) => i.kind === "notice").length, 1, "B 状态数组：映射到达补合并后单份");
  await renderRows(s.items.filter((i) => i.kind === "notice"));
  eq(countSteerBubbles(), 1, "B DOM：↪ 行恰一个（保留水合行）");
}

// ── 场景 C：通知延后转新一轮（R2 配对 + 角色感知 K9）────────────────────────
console.log("\n场景 C: steer 转新一轮——实体行物化 + 气泡降级占位，均单份");
{
  let s: State = reducer(initialState, { type: "reset" });
  const se: Record<string, unknown> = { kind: "steer", text: STEER_BODY, itemId: "item-dom-c", messageId: MSG_STEER, seq: 100 };
  s = reducer(s, { type: "event", e: se as unknown as never });
  const ui: Record<string, unknown> = { kind: "user_input", turnId: "turn-dom-c", text: STEER_BODY, itemId: "item-dom-c", messageId: MSG_STEER, seq: 101 };
  s = reducer(s, { type: "event", e: ui as unknown as never });
  eq(s.items.filter((i) => i.kind === "user").length, 1, "C 状态数组：实体行物化（同 id notice 面不拒 user 面）");
  const notices = s.items.filter((i) => i.kind === "notice");
  eq(notices.length, 1, "C 状态数组：↪ 行单份");
  eq((notices[0] as Extract<Item, { kind: "notice" }>).steerDeferred, true, "C 占位形态：723 降级保持");
  await renderRows([notices[0], ...s.items.filter((i) => i.kind === "user")]);
  eq(countSteerBubbles(), 1, "C DOM：↪ 占位一个");
  eq(countUserBubbles(STEER_BODY), 1, "C DOM：实体行一个");
}

// ── 场景 D：非空前缀拉旧页防误删（异 ID 同文都渲染）─────────────────────────
console.log("\n场景 D: 防同文误删——异 ID 同文两条都渲染（绝不按正文折叠）");
{
  let s: State = reducer(initialState, { type: "reset" });
  s = reducer(s, { type: "user", text: PROMPT, seq: 7, submissionId: "sub-dom-d" } as never);
  s = reducer(s, { type: "turn_admitted", turnId: "turn-dom-d", submissionId: "sub-dom-d", messageId: MSG_MAIN2 } as never);
  // 切回：页内是 10 分钟前同文历史（MSG_MAIN），在途行 MSG_MAIN2 留尾区。
  s = reducer(s, {
    type: "history_rebase",
    items: [{ kind: "user", id: "he:0", text: PROMPT_PERSISTED, messageId: MSG_MAIN }],
    startTurn: 1, totalTurns: 5, hasOlder: true, revision: 2,
  } as never);
  eq(s.items.filter((i) => i.kind === "user").length, 2, "D 状态数组：异 ID 同文两条都在");
  // 拉旧页：更老的页到达，在途行不得被预删/被顶掉。
  s = reducer(s, {
    type: "history_prepend",
    items: [{ kind: "assistant", id: "he:old", text: "更早的回答", reasoning: "" }],
    removeIds: [], startTurn: 0, totalTurns: 6, hasOlder: false, revision: 3,
  } as never);
  const users = s.items.filter((i) => i.kind === "user");
  eq(users.length, 2, "D 状态数组：拉旧页后在途行原样保留");
  await renderRows(users);
  eq(countUserBubbles(PROMPT_KEY), 2, "D DOM：同文两条气泡都在（漏显=失败）");
}

process.stdout.write(`\ntl2256r4 identity chain DOM: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
process.exit(0);
