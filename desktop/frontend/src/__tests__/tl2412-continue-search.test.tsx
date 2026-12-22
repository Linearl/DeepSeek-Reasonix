// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2412-continue-search.test.tsx
// tl2412 要点4：「继续搜完剩余」按钮全流程——上限停扫后从游标续扫、命中追加、
// ready 后按钮消失；中途取消同走按钮消失。React 动态加载（globals 先行）。
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><div id='app'></div>", { url: "http://localhost" });
const { document } = dom.window;
Object.defineProperty(globalThis, "navigator", { configurable: true,
  value: { ...globalThis.navigator, language: "zh-CN", userAgent: "node" } });
Object.assign(globalThis, { window: dom.window, document, IS_REACT_ACT_ENVIRONMENT: true,
  requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 1),
  cancelAnimationFrame: clearTimeout });
Object.assign(dom.window.HTMLElement.prototype, { attachEvent() {}, detachEvent() {} });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
type Root = ReturnType<typeof createRoot>;
const { preloadLocale } = await import("../lib/i18n");
const HistoryFindBar = (await import("../components/HistoryFindBar")).default;
const { LocaleProvider } = await import("../lib/i18n");
await preloadLocale("zh");

const tab = "cont";
const path = "/cont";
const kernel = { generation: 3, interactionRevision: 0 };
const store = (await import("../lib/transcriptStore")).getTranscriptStore();
const capPage = {
  hits: Array.from({ length: 500 }, (_, i) => ({ entryId: "entry" + i, turn: i + 1, snippet: "needle " + i })),
  nextCursor: "rest", hasOlder: true, partial: false, stale: false, startTurn: 1, endTurn: 500,
};
const restPage = {
  hits: [{ entryId: "entry-final", turn: 501, snippet: "needle at the end" }],
  nextCursor: "", hasOlder: false, partial: false, stale: false, startTurn: 501, endTurn: 501,
};
let fetches = 0;
let holdRest = false;
let release: (() => void) | undefined = undefined;
Object.assign(dom.window, { go: { main: { App: {
  async HistorySliceForTab() {
    return { entries: [{ entryId: "entry0", turn: 1, order: 1, refs: [], message: { role: "user", content: "seed" } }],
      nextCursor: "start", hasOlder: true, totalTurns: 501, startTurn: 1, endTurn: 1,
      stale: false, revision: 1, revisionKnown: true, digest: "c" };
  },
  async FindHistoryPageForTab(_t: string, cursor: string, query: string) {
    assert.equal(query, "needle");
    fetches++;
    if (cursor === "start") return { ...capPage };
    assert.equal(cursor, "rest");
    if (holdRest) await new Promise<void>(resolve => { release = resolve; });
    return { ...restPage };
  },
} } } });
await store.loadLatest(tab, path);
const root: Root = createRoot(document.getElementById("app")!);
const button = (text: string) => Array.from(document.querySelectorAll("button")).find(b => b.textContent?.trim() === text);
const click = async (text: string) => act(async () => {
  const b = button(text);
  assert.ok(b, `按钮缺失：${text} | body=${document.body.textContent?.slice(0, 140)}`);
  b.click();
});
let blocks: { key: string; rows: { kind: "user"; key: string; item: { id: string } }[] }[] =
  [{ key: "b0", rows: [{ kind: "user", key: "row0", item: { id: "he:entry0" } }] }];
const render = () => act(async () => {
  root.render(<LocaleProvider><HistoryFindBar open query="needle" onQueryChange={() => {}}
    onPrev={() => {}} onNext={() => {}} onClose={() => {}} noMatches={false} activeIndex={0} matchCount={0} capped={false}
    tabId={tab} path={path} enabled surface={tab} kernel={kernel} requestOlder={async () => false}
    blocks={blocks} localHits={[]} selectIndex={() => {}}
    jump={() => false} jumpTurn={() => false} /></LocaleProvider>);
});
const settle = (ms = 40) => act(async () => { await new Promise(resolve => setTimeout(resolve, ms)); });
const panelText = () => document.querySelector(".transcript-find__earlier")?.textContent ?? "";
const continueVisible = () => button("继续搜完剩余") !== undefined;

console.log("\ntl2412 continue-search flow (cap partial → 搜完剩余 → ready)");

for (let round = 1; round <= 3; round += 1) {
  fetches = 0;
  await render();
  await click("搜索更早");
  await settle();
  assert.ok(panelText().includes("已达 500 条上限，仅显示前 500 条"), `第${round}轮：上限文案缺失`);
  assert.ok(continueVisible(), `第${round}轮：继续按钮未出现`);
  const hitsBefore = () => document.querySelectorAll(".transcript-find__earlier > button").length;
  await click("继续搜完剩余");
  await settle();
  assert.equal(fetches, 2, `第${round}轮：续扫应恰好再取一页`);
  assert.equal(panelText().includes("已达 500 条上限"), false, `第${round}轮：ready 后上限文案应消失`);
  assert.equal(continueVisible(), false, `第${round}轮：ready 后按钮必须消失`);
  assert.ok(panelText().includes("needle at the end"), `第${round}轮：续扫新命中应并入列表`);
  assert.ok(hitsBefore() >= 501, `第${round}轮：命中应合并（500+1）`);
  // 再来一轮（复用同一面板状态做取消路径）
  if (round === 1) {
    holdRest = true;
    await click("搜索更早");
    await settle();
    assert.ok(continueVisible(), "取消轮：继续按钮应出现");
    await click("继续搜完剩余");
    await settle();
    await click("取消搜索");
    holdRest = false;
    // 闭包内赋值不进 tsc 模块顶层数据流——显式断言绕开「恒 undefined → never」误窄化。
    if (release) { const r = release as () => void; release = undefined; await act(async () => { r(); }); }
    await settle();
    assert.equal(continueVisible(), false, "中途取消后按钮必须消失");
    assert.equal(button("取消搜索"), undefined, "取消后搜索态应复位");
  }
  await settle();
}

await act(async () => { root.unmount(); });
dom.window.close();
console.log("tl2412 continue-search flow passed (x3)");
