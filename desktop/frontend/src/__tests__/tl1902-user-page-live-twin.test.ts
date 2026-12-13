// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl1902-user-page-live-twin.test.ts
//
// tl1902: user 消息重复渲染复发（tl1739/tl1802 复发件）——多通道入列路径归一化。
// 现场（20261201 00:02，新15 会话截图 clipboard-20261201-000337）：同一条 user
// 消息渲染两份、时间戳同为 00:02。根因=矩阵 W2×W5 空白格（消息渲染通道盘点
// §3.2）：页面行到达（history_rebase / history_prepend / history_page prepend）
// 时对 live user 行的同文互认只覆盖 hostAnnounced 行（tl1712 form-2），乐观行
// （case "user"，无标记）与带 itemId 的 announce 行全部漏网；history_page
// prepend 更是零判定直拼。
//
// 20261211 零份面复发语义修订：上述三合并点统一折叠在 prepend 两通道
// （history_prepend 前缀非空 / history_page prepend）被撤除——无孪生在场证据
// 的同文全集折叠会误杀在途行（零份面，fence 紧则不流）；rebase 与空前缀首页
// 折叠保留（改持 pageUserTwinExtension 序列增长在场证据）。双份面判定不回退。
//
// 方向性判据（用户 20261201 定调「路径归一化」）：乐观行必先于本条消息的落盘
// （send → 落盘），故「页面行到达 + 同文 live user 行」= 同一消息的两个面 →
// 折叠 live 行、保页面行；反方向（乐观行入列时同文页面已在）= 用户重复发同文
// 新消息 → 保留（1712 族钉 580 case 5「typed as typed」）。折叠造成的短暂让位
// 无损：页面行本身在屏，live 行消息落盘后由其页面行接管。
//
// 红场景 = 修复前应 FAIL（空白格复现）；no-regression = 1712 族钉必须恒绿。

import { initialState, reducer } from "../lib/useController";
import type { Item, State } from "../lib/useController";
import type { WireEvent } from "../lib/types";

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

function ev(e: Record<string, unknown>): { type: "event"; e: WireEvent } {
  return { type: "event", e: { turnId: "t1", ...e } as unknown as WireEvent };
}

function userRows(s: State): Array<Extract<Item, { kind: "user" }>> {
  return s.items.filter((it): it is Extract<Item, { kind: "user" }> => it.kind === "user");
}

const USER_LINE = "总结卡片的路径无法渲染为可点击的链接";
const RESUME_PROMPT = "The app updated and restarted itself while this autopilot session was working. Continue from where it stopped; do not restate the plan or wait for input.";

function optimistic(text: string, seq = 0, submissionId = "sub1"): { type: "user"; seq: number; text: string; submissionId: string } {
  return { type: "user", seq, text, submissionId } as never;
}

function rebasePageWith(text: string, revision = 2): { type: "history_rebase"; items: Item[]; startTurn: number; totalTurns: number; hasOlder: boolean; revision: number } {
  return {
    type: "history_rebase",
    items: [{ kind: "user", id: "h1-0", text }],
    startTurn: 1,
    totalTurns: 1,
    hasOlder: false,
    revision,
  };
}

function prependPageWith(text: string, revision = 2): { type: "history_prepend"; items: Item[]; removeIds: string[]; startTurn: number; totalTurns: number; hasOlder: boolean; revision: number } {
  return {
    type: "history_prepend",
    items: [{ kind: "user", id: "h0-0", text }],
    removeIds: [],
    startTurn: 1,
    totalTurns: 2,
    hasOlder: true,
    revision,
  };
}

// Action 未从 useController 导出；从 reducer 签名反推，page 与真实 HistoryPage
// 形态联动（原手写 `page: unknown` 无法赋给 HistoryPage，TS2345）。
type ReducerAction = Parameters<typeof reducer>[1];

function historyPagePrepend(text: string): ReducerAction {
  return {
    type: "history_page",
    page: { messages: [{ role: "user", content: text }], revision: 3, totalTurns: 3, hasOlder: true },
    mode: "prepend",
  } as ReducerAction;
}

console.log("\ntl1902 user page-live twin admission (W2×W5 blank cell)");

// ── 红1：乐观行 × rebase 页面同文（00:02 现场主路径：乐观渲染后落盘行随
// rebase 回流，1712 hostAnnounced 折叠不盖乐观行）────────────────────────────
{
  let s = reducer(initialState, optimistic(USER_LINE));
  ok(userRows(s).length === 1, "optimistic row renders once");
  s = reducer(s, rebasePageWith(USER_LINE));
  ok(userRows(s).filter((r) => r.text === USER_LINE).length === 1, "RED1 rebase collapses the optimistic twin into the persisted page row");
}

// ── 红2：乐观行 × prepend 页面同文 ──────────────────────────────────────────
{
  let s = reducer(initialState, optimistic(USER_LINE, 0, "sub2"));
  s = reducer(s, prependPageWith(USER_LINE));
  ok(userRows(s).filter((r) => r.text === USER_LINE).length === 1, "RED2 prepend collapses the optimistic twin into the persisted page row");
}

// ── 红3→绿3（tl1902 零份面收口 20261211 语义修订）：乐观行 × history_page
// prepend 同文——本通道折叠已整体撤除。prepend 页=旧区页（loadOlder / tl1332
// 后台补史分片），在途 live 行的落盘孪生不可能在其中；页面里的同文行是另一条
// 历史消息（重复 prompt 合法），两行并存=正确渲染。原「同文全集折叠」无孪生
// 在场证据，重复 prompt + 在途回合 + 旧区页到达 = 在途行被顶掉（零份面，
// 20261211 ANC 现场）。新语义钉见 tl1902-user-row-zero-face.test.ts D 节。──
{
  let s = reducer(initialState, optimistic(USER_LINE, 0, "sub3"));
  s = reducer(s, historyPagePrepend(USER_LINE));
  ok(userRows(s).filter((r) => r.text === USER_LINE).length === 2, "GREEN3 history_page prepend (old-region page) keeps both rows — same text is a different historical message (tl1902 zero-face walk-back)");
}

// ── 红4：带 itemId 的 announce 行 × rebase 页面同文（K7 只认同 itemId，页面
// 行无 inboxItemId；1712 form-1 只盖 no-itemId 分支）────────────────────────
{
  let s = reducer(initialState, ev({ kind: "user_input", text: USER_LINE, itemId: "inbox-42" }));
  ok(userRows(s).length === 1, "durable announce renders once");
  s = reducer(s, rebasePageWith(USER_LINE, 3));
  ok(userRows(s).filter((r) => r.text === USER_LINE).length === 1, "RED4 rebase collapses the itemId announce twin into the persisted page row");
}

// ── no-regression A（1712 族钉 580 case 5）：页面无同文时，同文乐观行原样
// 渲染——typed as typed ─────────────────────────────────────────────────────
{
  let s = reducer(initialState, optimistic(USER_LINE, 0, "subA1"));
  s = reducer(s, optimistic(USER_LINE, 1, "subA2"));
  ok(userRows(s).length === 2, "NRA two same-text composer rows render as typed (page has no same-text row)");
  s = reducer(s, rebasePageWith("完全不同的另一句", 4));
  ok(userRows(s).filter((r) => r.text === USER_LINE).length === 2, "NRA rebase with a DIFFERENT-text page keeps both composer rows");
}

// ── no-regression B（1712 form-1）：页面前缀已有同文，no-itemId announce 不
// 重复入列 ──────────────────────────────────────────────────────────────────
{
  let s = reducer(initialState, { type: "history", messages: [{ role: "user", content: RESUME_PROMPT }], remote: false } as never);
  s = reducer(s, ev({ kind: "user_input", text: RESUME_PROMPT }));
  ok(userRows(s).filter((r) => r.text === RESUME_PROMPT).length === 1, "NRB no-itemId announce over an identical hydrated row stays one (1712 form-1)");
}

// ── no-regression C：不同文本各自渲染 ───────────────────────────────────────
{
  let s = reducer(initialState, optimistic("第一句", 0, "subC1"));
  s = reducer(s, ev({ kind: "user_input", text: "第二句", itemId: "inbox-7" }));
  ok(userRows(s).length === 2, "NRC distinct texts render two rows");
}

// ── no-regression D：重复发同文新消息（页面同文已在 + 新乐观行入列）→ 保留
// （入列方向不折叠——这是与红场景相反的方向性）──────────────────────────────
{
  let s = reducer(initialState, { type: "history", messages: [{ role: "user", content: USER_LINE }], remote: false } as never);
  ok(userRows(s).length === 1, "NRD hydrated page row renders");
  s = reducer(s, optimistic(USER_LINE, 0, "subD1"));
  ok(userRows(s).filter((r) => r.text === USER_LINE).length === 2, "NRD a fresh same-text submission over an existing page row still renders (direction: live-arrival is NOT collapsed)");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
