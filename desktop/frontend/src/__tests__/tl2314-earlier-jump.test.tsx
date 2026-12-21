// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2314-earlier-jump.test.tsx
// tl2314 返修复现：用户实测「跳转不过去」。
//
// 机制（取证 20261221）：store 在 loadOlder 里同步更新，但补页后的新
// blocks/localHits 由 React 稍后提交。跳转链若在一次 paint 后就把落点定型：
//   ① land 用旧 blocks/localHits 反查行落空 → jumpTurn 兜底（块顶）或整链 stale
//     （=「跳了但没到」/「跳转不过去」）；
//   ③ 过时拒绝（并发加载让位返回 false）被当致命错误，页明明已到也直接终止。
// 测试以确定性顺序模拟：补页先落 store，携带命中行的新 blocks 在 20ms 后
// （约第 20 个重试帧）才提交；定位重试预算 30 帧，窗口内必须落到命中行。
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import HistoryFindBar from "../components/HistoryFindBar";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import { getTranscriptStore } from "../lib/transcriptStore";
import type { HistorySliceRequest } from "../lib/types";

const dom = new JSDOM("<!doctype html><div id='app'></div>", { url: "http://localhost" });
const { document } = dom.window;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: { language: "zh-CN" } });
await preloadLocale("zh");
Object.assign(globalThis, { window: dom.window, document, IS_REACT_ACT_ENVIRONMENT: true,
  requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 1),
  cancelAnimationFrame: clearTimeout });
Object.assign(dom.window.HTMLElement.prototype, { attachEvent() {}, detachEvent() {} });

const tab = "jump";
let path = "/jump";
let loads = 0;
let jumps = 0;
let turnJumps = 0;
let jumpedHit: { blockKey: string; rowKey: string } | null = null;
const kernel = { generation: 7, interactionRevision: 0 };
const store = getTranscriptStore();

const entry = (turn: number) => ({ entryId: "entry" + turn, turn, order: turn, refs: [],
  message: { role: "user" as const, content: "needle" } });

Object.assign(dom.window, { go: { main: { App: {
  async HistorySliceForTab(_t: string, req: HistorySliceRequest) {
    const turn = req.cursor ? 1 : 2;
    return { entries: [entry(turn)], nextCursor: turn === 2 ? "one" : "",
      hasOlder: turn === 2, totalTurns: 2, startTurn: turn, endTurn: turn,
      stale: false, revision: 1, revisionKnown: true, digest: "a" };
  },
  async FindHistoryPageForTab(_t: string, cursor: string, query: string) {
    assert.deepEqual([cursor, query], ["one", "needle"]);
    return { hits: [{ entryId: "entry1", turn: 1, snippet: "needle in first" }],
      nextCursor: "", hasOlder: false, partial: false, stale: false, startTurn: 1, endTurn: 1 };
  },
} } } });

// 补页前的 UI 形态：只有 entry2 的行；补页提交后才有 entry1 的命中行。
const beforeBlocks = [{ key: "b2", rows: [{ kind: "user" as const, key: "row2", item: { id: "he:entry2" } }] }];
const afterBlocks = [
  { key: "b1", rows: [{ kind: "user" as const, key: "row1", item: { id: "he:entry1" } }] },
  ...beforeBlocks,
];
const afterLocalHits = [{ blockKey: "b1", rowKey: "row1", occurrences: 1 }];

await store.loadLatest(tab, path);
const root: Root = createRoot(document.getElementById("app")!);

const button = (text: string) => Array.from(document.querySelectorAll("button")).find(b => b.textContent?.includes(text));
type Blocks = typeof beforeBlocks;
type LocalHits = { blockKey: string; rowKey: string; occurrences: number }[];
type RenderOptions = {
  blocks?: Blocks;
  localHits?: LocalHits;
  requestOlder?: (turn: number, trigger: "question-jump") => Promise<boolean>;
};
let renderOptions: RenderOptions = {};
const render = (options: RenderOptions = {}) => act(async () => {
  renderOptions = { ...renderOptions, ...options };
  root.render(<LocaleProvider><HistoryFindBar open query="needle" onQueryChange={() => {}}
    onPrev={() => {}} onNext={() => {}} onClose={() => {}} noMatches activeIndex={0} matchCount={0} capped={false}
    tabId={tab} path={path} enabled surface={tab} kernel={kernel}
    requestOlder={renderOptions.requestOlder ?? (async () => true)}
    blocks={renderOptions.blocks ?? beforeBlocks} localHits={renderOptions.localHits ?? []}
    selectIndex={() => {}}
    jump={hit => { jumpedHit = { blockKey: hit.blockKey, rowKey: hit.rowKey }; jumps++; return true; }}
    jumpTurn={() => { turnJumps++; return false; }} /></LocaleProvider>);
});

// 提交滞后模型：补页先落 store；「React 提交」由 settle 在 20ms 后按顺序执行
// （不嵌套 act），重试窗口内必须等到提交并落到命中行。
let pendingCommit: (() => Promise<void>) | null = null;
const commitLagRequestOlder = async (_turn: number, _trigger: "question-jump") => {
  loads++;
  const ok = !!(await store.loadOlder(tab, path));
  pendingCommit = () => render({ blocks: afterBlocks, localHits: afterLocalHits });
  return ok;
};
const sleep = (ms: number) => new Promise(resolve => setTimeout(resolve, ms));
const settleWithLag = async (ms = 120) => {
  await act(async () => { await sleep(Math.min(20, ms)); });
  if (pendingCommit) { await pendingCommit(); pendingCommit = null; }
  await act(async () => { await sleep(ms); });
};
const searchEarlier = async () => {
  assert.ok(button("搜索更早"), "搜索更早按钮缺失");
  await act(async () => { button("搜索更早")!.click(); });
  await act(async () => { await sleep(30); });
};
const clickHit = async () => {
  assert.ok(button("needle in first"), "早期命中缺失：" + document.body.textContent);
  await act(async () => { button("needle in first")!.click(); });
};

console.log("\ntl2314 earlier-jump repro (user path: click an earlier hit)");

// ── 断点①：补页提交滞后 → land 反查落空（用户报障路径）────────────────────────
{
  await render({ requestOlder: commitLagRequestOlder });
  await searchEarlier();
  assert.ok(button("第 1 轮"), "命中应带轮次展示");
  await clickHit();
  await settleWithLag();
  const landed = jumpedHit;
  console.log(`  [fix ①] loads=${loads} jumps=${jumps} turnJumps=${turnJumps} jumpHit=${JSON.stringify(landed)}`);
  assert.equal(loads, 1, "补页应发生一次");
  assert.equal(jumps, 1, "命中行必须被跳到（补页提交滞后不得吞掉跳转）");
  assert.deepEqual(landed, { blockKey: "b1", rowKey: "row1" }, "落点必须是命中行，不是兜底块顶");
  // turnJumps>0 = 提交滞后窗口内的重试试探（锚未提交时为无害 false）；终态必须落命中行。
  assert.equal(button("取消定位"), undefined, "定位完成后应回到就绪");
}

// ── 断点③：过时拒绝（false）不得吞掉已到达的页 ────────────────────────────────
jumps = 0; turnJumps = 0; jumpedHit = null; loads = 0;
path = "/jump-2";
await store.loadLatest(tab, path);
{
  // 模拟并发加载让位：请求返回 false，但页经同一 store 实际到达（提交同样滞后）。
  const supersededRequestOlder = async (_turn: number, _trigger: "question-jump") => {
    loads++;
    void store.loadOlder(tab, path).then(() => {
      pendingCommit = () => render({ blocks: afterBlocks, localHits: afterLocalHits });
    });
    return false;
  };
  await render({ blocks: beforeBlocks, localHits: [], requestOlder: supersededRequestOlder });
  await searchEarlier();
  await clickHit();
  await settleWithLag();
  console.log(`  [fix ③] loads=${loads} jumps=${jumps} turnJumps=${turnJumps} jumpHit=${JSON.stringify(jumpedHit)}`);
  assert.equal(jumps, 1, "页已到达时，过时拒绝不得把定位判成失败");
  assert.deepEqual(jumpedHit, { blockKey: "b1", rowKey: "row1" }, "落点必须是命中行");
}

// ── 断点①b：行已提交但不在 localHits（前后端匹配语义差异）→ 兜底跳行 ────────────
jumps = 0; turnJumps = 0; jumpedHit = null; loads = 0;
path = "/jump-3";
await store.loadLatest(tab, path);
{
  await render({ blocks: afterBlocks, localHits: [], requestOlder: commitLagRequestOlder });
  await searchEarlier();
  await clickHit();
  await settleWithLag();
  console.log(`  [fix ①b] loads=${loads} jumps=${jumps} turnJumps=${turnJumps} jumpHit=${JSON.stringify(jumpedHit)}`);
  assert.deepEqual(jumpedHit, { blockKey: "b1", rowKey: "row1" }, "无 localHit 时兜底必须仍落在命中行");
  assert.equal(turnJumps, 0, "行已在 UI 中时不得退化为回合级兜底");
}

// ── 偶发口径：同一报障路径连跑 3 次（时序竞争类按 ×3 验收）──────────────────────
for (let round = 1; round <= 3; round += 1) {
  jumps = 0; turnJumps = 0; jumpedHit = null; loads = 0;
  path = `/jump-lag${round}`;
  await store.loadLatest(tab, path);
  await render({ blocks: beforeBlocks, localHits: [], requestOlder: commitLagRequestOlder });
  await searchEarlier();
  await clickHit();
  await settleWithLag();
  console.log(`  [repro ×${round}] loads=${loads} jumps=${jumps} jumpHit=${JSON.stringify(jumpedHit)}`);
  assert.equal(jumps, 1, `第 ${round} 次补页提交滞后路径必须落到命中行`);
  assert.deepEqual(jumpedHit, { blockKey: "b1", rowKey: "row1" });
}

await act(async () => { root.unmount(); });
dom.window.close();
console.log("tl2314 earlier-jump repro passed");
