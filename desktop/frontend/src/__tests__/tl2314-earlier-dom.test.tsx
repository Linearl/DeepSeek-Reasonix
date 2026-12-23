// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2314-earlier-dom.test.tsx
// tl2428: JSX 需要 React 绑定在作用域——本文件被主 tsconfig.json 的
// "exclude": ["src/__tests__"] 过滤，裸 tsx 直跑吃不到 jsx=react-jsx，
// esbuild 回落 classic transform（React.createElement），无 React 绑定即崩
// 「React is not defined」。React 需被显式引用（React.act）以满足 noUnusedLocals。
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";
import React from "react";
import { createRoot } from "react-dom/client";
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
let release: (() => void) | undefined;
let loads = 0;
let scans = 0;
let jumps = 0;
let holdScan = false;
const hold = () => new Promise<void>(resolve => { release = resolve; });
const kernel = { generation: 4, interactionRevision: 0 };
const store = getTranscriptStore();
Object.assign(dom.window, { go: { main: { App: {
  async HistorySliceForTab(_tab: string, req: HistorySliceRequest) {
    const turn = req.cursor ? 1 : 2;
    return { entries: [{ entryId: "entry" + turn, turn, order: turn, refs: [],
      message: { role: "user", content: "needle" } }], nextCursor: turn === 2 ? "one" : "",
      hasOlder: turn === 2, totalTurns: 2, startTurn: turn, endTurn: turn,
      stale: false, revision: 1, revisionKnown: true, digest: "a" };
  },
  async FindHistoryPageForTab(tab: string, cursor: string, query: string) {
    assert.deepEqual([tab, cursor, query], ["dom", "one", "needle"]);
    scans++;
    if (holdScan) await hold();
    return { hits: [{ entryId: "entry1", turn: 1, snippet: "needle in first" }],
      nextCursor: "", hasOlder: false, partial: false, stale: false, startTurn: 1, endTurn: 1 };
  },
} } } });
let path = "/dom";
await store.loadLatest("dom", path);
const root = createRoot(document.getElementById("app")!);
const button = (text: string) => Array.from(document.querySelectorAll("button")).find(b => b.textContent?.includes(text));
const click = (text: string) => React.act(async () => {
  const b = button(text);
  assert.ok(b, text + " missing " + document.body.textContent);
  b.click();
});
const settle = () => React.act(async () => {
  assert.ok(release);
  release();
  release = undefined;
  await new Promise(resolve => setTimeout(resolve, 20));
});
const render = (query = "needle", tab = "dom") => React.act(async () => {
  root.render(<LocaleProvider><HistoryFindBar open query={query} onQueryChange={() => {}}
    onPrev={() => {}} onNext={() => {}} onClose={() => {}} noMatches activeIndex={0} matchCount={0} capped={false}
    tabId={tab} path={path} enabled surface={tab} kernel={kernel}
    requestOlder={async (turn, trigger) => {
      assert.deepEqual([turn, trigger], [1, "question-jump"]);
      loads++;
      await hold();
      return !!(await store.loadOlder("dom", path));
    }}
    blocks={[{ key: "target", rows: [{ kind: "user", key: "row", item: { id: "he:entry1" } }] }]}
    localHits={[{ blockKey: "target", rowKey: "row", occurrences: 1 }]} selectIndex={() => {}}
    jump={hit => { assert.equal(hit.rowKey, "row"); jumps++; return true; }}
    jumpTurn={() => { throw Error("wrong fallback"); }} /></LocaleProvider>);
});

await render();
assert.equal(scans, 0);
holdScan = true;
for (const action of ["cancel", "query", "tab"]) {
  await click("搜索更早");
  if (action === "cancel") await click("取消搜索");
  if (action === "query") await render("new");
  if (action === "tab") await render("needle", "other");
  await settle();
  assert.equal(button("needle in first"), undefined);
  await render();
}
holdScan = false;
await click("搜索更早");
assert.ok(button("第 1 轮"), "the hit must show the turn number without template braces");
assert.equal(loads, 0);
await click("needle in first");
assert.ok(button("取消定位"));
kernel.interactionRevision++;
await settle();
assert.equal(jumps, 0, "late load stole scroll after gesture");
assert.equal(loads, 1);
for (const cancel of [true, false]) {
  path += "-next";
  await store.loadLatest("dom", path);
  await render();
  await click("搜索更早");
  await click("needle in first");
  if (cancel) await click("取消定位");
  await settle();
  assert.equal(jumps, cancel ? 0 : 1);
  assert.equal(button("取消定位"), undefined);
}
await React.act(async () => { root.unmount(); });
dom.window.close();
console.log("tl2314 pending query, switch, cancel and user gesture passed");
