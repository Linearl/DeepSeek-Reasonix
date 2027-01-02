// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2657-cross-page-jump.test.ts
//
// tl2657 跨页直达钉（store 层 + 分页纯函数）：
//   ① 一次请求直达目标问邻页：请求带 beforeTurn（窗口上界=目标问），距离不
//      换请求数——线性逐页补读判红。
//   ② 替换语义 + 跨页空档：直达页替换驻留窗口（kind "jump"），页与最新内容
//      之间留空档（endTurn < totalTurns），绝不拼接不相邻页。
//   ③ 双向阅读：直达页的 nextCursor 继续向老翻页；身份/stale 防护逐条复用。
//   ④ 过期响应丢弃：store 代次变化后到达的直达页不 publish（不覆盖在用窗）。
//   ⑤ 逐问预览按需摘录：previewTurnSnapshot 只读不驻留（预览不动阅读位置），
//      请求带小预算，LRU 有界 + 同目标单飞。
//   ⑥ 直达判定与预算纯函数：够不着一次 prepend 预算才直达；直达页预算有界。

import { TranscriptStore } from "../lib/transcriptStore";
import { historyDirectJumpBudget, historyPageRequestBudget, shouldJumpDirectly, HISTORY_JUMP_MAX_TURNS } from "../lib/historyPaging";
import type { HistoryMessage, HistorySlice, HistorySliceRequest } from "../lib/types";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0));

// ── backend: full turn-window semantics incl. BeforeTurn (Go pageHistorySliceSource 镜像) ──

class SliceBackend {
  requests: HistorySliceRequest[] = [];
  staleNext = false;
  // Optional slow-gate for the discarded-response test: requests matching the
  // predicate park on the gate promise until released.
  gate: { match: (req: HistorySliceRequest) => boolean; promise: Promise<HistorySlice> } | undefined;
  constructor(private readonly messages: HistoryMessage[]) {}

  private turnsOf(): number[] {
    let turn = 0;
    const turns: number[] = [];
    for (const message of this.messages) {
      if (message.role === "user") turn += 1;
      turns.push(turn);
    }
    return turns;
  }

  private slice(lo: number, hi: number): HistorySlice {
    const turns = this.turnsOf();
    const entries = this.messages.slice(lo, hi).map((message, offset) => ({
      entryId: `s1:r0:m${lo + offset}:o0`,
      turn: turns[lo + offset],
      order: lo + offset,
      message,
      refs: [],
    }));
    const visible = entries.map((entry) => entry.turn).filter((value) => value > 0);
    return {
      entries,
      nextCursor: lo > 0 ? btoa(JSON.stringify({ v: 2, before: lo })) : "",
      hasOlder: lo > 0,
      totalTurns: turns[turns.length - 1] ?? 0,
      startTurn: visible.length > 0 ? Math.min(...visible) : 0,
      endTurn: visible.length > 0 ? Math.max(...visible) : 0,
      stale: false,
      revision: 1,
      revisionKnown: true,
      digest: "digest-1",
    };
  }

  async HistorySliceForTab(_tabID: string, req: HistorySliceRequest): Promise<HistorySlice> {
    this.requests.push(req);
    if (this.gate && this.gate.match(req)) return this.gate.promise;
    if (this.staleNext) {
      this.staleNext = false;
      return { entries: [], nextCursor: "", hasOlder: false, totalTurns: 0, startTurn: 0, endTurn: 0, stale: true, revision: 1, revisionKnown: true, digest: "digest-1" };
    }
    const turns = this.turnsOf();
    let hi = this.messages.length;
    if (req.cursor) {
      const decoded = JSON.parse(atob(req.cursor)) as { before?: number };
      hi = Math.min(hi, decoded.before ?? hi);
    }
    // tl2657 BeforeTurn：窗口上界收缩到最后一个 turn <= beforeTurn。
    if (req.beforeTurn !== undefined && req.beforeTurn > 0) {
      const cut = turns.findIndex((value) => value > req.beforeTurn!);
      if (cut >= 0 && cut < hi) hi = cut;
    }
    if (hi <= 0) return this.slice(0, 0);
    const budgetTurns = Math.max(1, Math.floor(req.turns || 12));
    const newestTurn = turns[hi - 1];
    const oldestTurn = newestTurn > 0 ? Math.max(newestTurn - budgetTurns + 1, 1) : 0;
    let lo = 0;
    if (oldestTurn > 1) {
      lo = hi;
      for (let i = 0; i < hi; i += 1) {
        if (turns[i] >= oldestTurn) { lo = i; break; }
      }
    }
    return this.slice(lo, hi);
  }

  async HistoryContentForTab(): Promise<never> {
    throw new Error("not expected in this suite");
  }
}

function pairTranscript(turns: number): HistoryMessage[] {
  const messages: HistoryMessage[] = [];
  for (let i = 0; i < turns; i += 1) {
    messages.push({ role: "user", content: `question ${i}` });
    messages.push({ role: "assistant", content: `answer ${i}` });
  }
  return messages;
}

const PATH = "sessions/long.jsonl";
const TAB = "t1";

console.log("\ntl2657 cross-page direct jump");

// ── 纯函数：直达判定与预算 ──────────────────────────────────────────────────
{
  eq(shouldJumpDirectly(20, 5), false, "a near target inside one prepend budget stays on the linear path");
  eq(shouldJumpDirectly(600, 1), true, "a far target beyond the 500-turn prepend budget jumps directly");
  eq(shouldJumpDirectly(600, 600), false, "the resident tail never jumps");
  eq(shouldJumpDirectly(Number.NaN, 1), false, "degenerate inputs never jump");
  const budget = historyDirectJumpBudget();
  ok(budget.turns > 0 && budget.turns <= HISTORY_JUMP_MAX_TURNS, "direct-jump page budget is bounded");
  const legacy = historyPageRequestBudget(600, 6000, 1);
  eq(legacy.turns, HISTORY_JUMP_MAX_TURNS, "the legacy jump budget stays capped at the prepend maximum");
}

// ── ①+② 一次请求直达 + 替换语义 + 跨页空档 ─────────────────────────────────
{
  const backend = new SliceBackend(pairTranscript(800));
  const store = new TranscriptStore(backend);
  const latest = await store.loadLatest(TAB, PATH);
  ok(Boolean(latest && latest.endTurn === 800), "fixture: latest page ends at the newest turn");
  backend.requests.length = 0;

  const jump = await store.loadPageNearTurn(TAB, PATH, 0, { turns: 60, entries: 1000 });
  ok(Boolean(jump), "the direct page loads");
  eq(jump?.kind, "jump", "the direct page reports the jump (replace) kind");
  eq(jump?.startTurn, 1, "the direct page lands on the first question's neighbourhood");
  eq(backend.requests.length, 1, "ONE request serves the far target (no linear paging)");
  eq(backend.requests[0]?.beforeTurn, 1, "the request caps the window at the target turn (beforeTurn = target+1)");
  eq(backend.requests[0]?.cursor, "", "the direct request starts from the newest bound, not a page cursor");
  eq(jump?.endTurn !== undefined && jump.endTurn <= 60, true, "the page stays inside the target neighbourhood");
  eq(jump?.endTurn !== undefined && (jump.endTurn ?? 0) < (jump?.totalTurns ?? 0), true, "the gap to the latest content is preserved (never stitched)");
  // 会话首问邻页已到顶：hasOlder=false 是正确语义（无更老内容），续读 exhausted。
  const atTop = await store.loadOlder(TAB, PATH, { turns: 10 });
  eq(atTop?.kind, "exhausted", "a direct page at the session head reports exhaustion (no fabricated cursor)");
}

// ── ③ 双向阅读：中部直达页继续向老翻页（页序不重不漏） ──────────────────────
// 注：slice.startTurn/endTurn 沿用后端 1-based 可见回合（与 Go HistorySlice
// 同域）；前端导航 turn 是 0-based，直达请求 beforeTurn = target+1。
{
  const backend = new SliceBackend(pairTranscript(800));
  const store = new TranscriptStore(backend);
  await store.loadLatest(TAB, PATH);
  const jump = await store.loadPageNearTurn(TAB, PATH, 100, { turns: 60, entries: 1000 });
  eq(jump?.startTurn, 42, "a mid-session direct page spans the target's neighbourhood (visible turns 42..101)");
  eq(jump?.endTurn, 101, "the direct page ends exactly at the target turn");
  const older = await store.loadOlder(TAB, PATH, { turns: 10 });
  eq(older?.kind, "prepend", "after the jump, older paging prepends from the direct page's cursor");
  eq(older?.startTurn, 32, "the older page continues without overlap (visible turns 32..41)");
}

// ── ④ 过期响应丢弃（代次变化后不覆盖在用窗口） ───────────────────────────────
{
  const backend = new SliceBackend(pairTranscript(800));
  const store = new TranscriptStore(backend);
  await store.loadLatest(TAB, PATH);
  const before = await store.loadLatest(TAB, PATH, { preferResident: true });
  const beforeItems = before?.items.length ?? 0;

  // 直达在飞（慢门）期间代次推进（loadLatest，模拟切标签回来重水合）：
  // 迟到的直达页必须被丢弃，绝不覆盖在用窗口。
  const backend2 = new SliceBackend(pairTranscript(800));
  const store2 = new TranscriptStore(backend2);
  await store2.loadLatest(TAB, PATH);
  let release!: () => void;
  const gate = new Promise<HistorySlice>((resolve) => {
    release = () => {
      const turns: number[] = [];
      let turn = 0;
      const messages = pairTranscript(800);
      for (const message of messages) {
        if (message.role === "user") turn += 1;
        turns.push(turn);
      }
      const entries = messages.slice(0, 2).map((message, index) => ({
        entryId: `s1:r0:m${index}:o0`, turn: turns[index], order: index, message, refs: [],
      }));
      resolve({ entries, nextCursor: btoa(JSON.stringify({ v: 2, before: 0 })), hasOlder: false, totalTurns: 800, startTurn: 1, endTurn: 1, stale: false, revision: 1, revisionKnown: true, digest: "digest-1" });
    };
  });
  backend2.gate = { match: (req) => req.beforeTurn === 101 && req.cursor === "", promise: gate };
  const jumpPromise = store2.loadPageNearTurn(TAB, PATH, 100, { turns: 60, entries: 1000 });
  await flush();
  const refreshed = await store2.loadLatest(TAB, PATH, { turns: 12, entries: 120 });
  ok((refreshed?.items.length ?? 0) > 0, "the refreshed window is resident");
  release();
  const jump = await jumpPromise;
  eq(jump, undefined, "a direct page that lands after a generation change is DISCARDED (never overwrites the live window)");
  eq(beforeItems > 0, true, "the resident window survived the discarded page");
}

// ── ⑤ 逐问预览：只读不驻留 + 小预算 + 单飞 + LRU 有界 ──────────────────────
{
  const backend = new SliceBackend(pairTranscript(200));
  const store = new TranscriptStore(backend);
  await store.loadLatest(TAB, PATH);
  backend.requests.length = 0;

  const preview = await store.previewTurnSnapshot(TAB, PATH, 100);
  eq(preview?.text, "question 100", "the excerpt carries the question text");
  eq(preview?.response, "answer 100", "the excerpt carries the first visible reply");
  const request = backend.requests[0];
  eq(request?.beforeTurn, 101, "the preview request caps at the target turn");
  eq((request?.turns ?? 99) <= 2, true, "the preview read is a SMALL slice (2 turns)");
  eq((request?.entries ?? 999) <= 12, true, "the preview read never decodes unrelated large results (entry budget)");

  // 只读不驻留：预览后驻留窗口仍是末页（阅读位置未动）。
  const projection = await store.loadLatest(TAB, PATH, { preferResident: true });
  eq(projection?.startTurn, 189, "the resident window is untouched by preview reads (still the latest page)");

  // 同目标单飞（未缓存的新目标）。
  backend.requests.length = 0;
  const [a, b] = await Promise.all([
    store.previewTurnSnapshot(TAB, PATH, 150),
    store.previewTurnSnapshot(TAB, PATH, 150),
  ]);
  eq(backend.requests.length, 1, "concurrent previews of the same turn join one flight");
  eq(a?.text, "question 150", "the excerpt resolves");
  eq(a?.text, b?.text, "both callers see the same excerpt");

  // LRU 有界：40 个新目标各读一次；缓存命中不再发请求。
  backend.requests.length = 0;
  for (let turn = 0; turn < 40; turn += 1) await store.previewTurnSnapshot(TAB, PATH, turn);
  eq(backend.requests.length, 40, "each distinct turn reads exactly once");
  const recent = await store.previewTurnSnapshot(TAB, PATH, 39);
  eq(backend.requests.length, 40, "a cached (most recent) excerpt answers without a request");
  eq(recent?.text, "question 39", "the cached excerpt content matches");
}

// ── stale 直达：过期标记走 reload ──────────────────────────────────────────
{
  const backend = new SliceBackend(pairTranscript(100));
  const store = new TranscriptStore(backend);
  await store.loadLatest(TAB, PATH);
  backend.staleNext = true;
  const result = await store.loadPageNearTurn(TAB, PATH, 10, { turns: 20 });
  eq(result?.kind, "reload", "a stale direct page degrades to the latest-page reload (never wrong-jumps)");
  eq(result?.endTurn, 100, "the reload lands back on the newest content");
}

await flush();
console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
