// Run: node scripts/tsx-test.mjs src/__tests__/tl2147-collab-replay-fullbody-fold-search.test.tsx
// tl2147 验收（对话链回放双面缺口：160 rune 截断 preview 无全文入口 + 气泡无折叠 + 搜索只吃首行）：
//   验收 1（超 160 rune 信件看到全文——A 数据面形态）：气泡渲染 Go 回放全文 body，
//     首行外 + 160 rune 外 token 均在 DOM；旧 backend 无 body → 回落 preview 不崩（读路径两形态兼容）。
//   验收 2（搜索命中首行外内容）：搜索索引吃全量回放文本——第二行/160 rune 外 token 均可命中；
//     preview-only 旧条目仍可命中（回落索引）。
//   验收 3（长文气泡到达即折叠，tl2125 口径同款）：14 估算行长文到达即摘要条
//     （首行+展开钮，内容离 DOM）；展开/收起往返；搜索命中折叠体内文本 →
//     高亮定位时自动展开（命中不能只露摘要条）。
//   破坏即红对偶：Go body join 撤（body 缺失）→ 验收 1/2 红；折叠撤 →
//     DEEP_FOLDED_TOKEN 直出红；搜索退回 preview-only → 首行外命中红。

import * as React from "react";
void React;
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  HTMLInputElement: dom.window.HTMLInputElement,
  Node: dom.window.Node,
  Event: dom.window.Event,
  MouseEvent: dom.window.MouseEvent,
  KeyboardEvent: dom.window.KeyboardEvent,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
// jsdom 无 scrollIntoView：搜索命中定位/滚动工具都会调，全局桩掉。
dom.window.Element.prototype.scrollIntoView = () => {};

const pair = {
  pairId: "sc_a\u0000sc_b",
  a: "sc_a",
  b: "sc_b",
  count: 3,
  firstAt: 1_700_000_000_000,
  lastAt: 1_700_000_300_000,
  preview: "dispatch the big plan",
};

const d1FirstLine = "dispatch the big plan";
const d1Body = [
  d1FirstLine,
  "second line carries SECOND_LINE_TOKEN far past the first line",
  "filler line with operational content pushing length beyond every triage cap",
  "another filler line to be safely past the 160-rune boundary for sure",
  "TAIL_TOKEN_BEYOND_160",
].join("\n");
if ([...d1Body].length <= 160) throw new Error("fixture d1Body must exceed the 160-rune cap");

const d3Body = Array.from({ length: 15 }, (_, i) => `foldline-${i + 1}`).join("\n") + "\nDEEP_FOLDED_TOKEN";

const directEntries = [
  // 全文条目（Go 侧 tl2147 形态：preview=首行截断 + body=未截断全文）
  { id: "d1", from: "sc_a", to: "sc_b", at: 1_700_000_000_000, threadId: "d1", bucket: "mention", preview: d1FirstLine, body: d1Body, delivered: true, read: true },
  // 旧 backend 形态：只有 preview，无 body（读路径两形态兼容的对偶面）
  { id: "d2", from: "sc_b", to: "sc_a", at: 1_700_000_100_000, threadId: "d2", bucket: "mention", preview: "legacy preview line", delivered: true, read: true },
  // 14+ 估算行长文 → 到达即折叠
  { id: "d3", from: "sc_a", to: "sc_b", at: 1_700_000_300_000, threadId: "d3", bucket: "mention", preview: "foldline-1", body: d3Body, delivered: true, read: true },
];

(window as { go?: unknown }).go = {
  main: {
    App: {
      ListCollabDirectChains: () => Promise.resolve({ revision: "1.0.0", total: 1, pairs: [pair] }),
      ReadCollabDirectChain: () => Promise.resolve({
        pairId: pair.pairId,
        a: pair.a,
        b: pair.b,
        entries: directEntries,
      }),
      ListAddressableSessions: () => Promise.resolve([
        { contactId: "sc_a", title: "AlphaSession", purpose: "", workspace: "/w" },
        { contactId: "sc_b", title: "BetaSession", purpose: "", workspace: "/w" },
      ]),
    },
  },
};

const { createRoot } = await import("react-dom/client");
const { act } = await import("react");
const { LocaleProvider } = await import("../lib/i18n");
const { CollabChatView } = await import("../components/CollabChatView");

const flush = async (ticks = 6) => {
  for (let i = 0; i < ticks; i += 1) {
    await act(async () => {
      await new Promise((r) => setTimeout(r, 0));
    });
  }
};

function setInputValue(input: HTMLInputElement, value: string) {
  const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, "value")?.set;
  setter?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

// ── 挂载：directs tab → 打开第一条链 → 回放渲染 ─────────────────────────
{
  localStorage.clear();
  const container = document.getElementById("root")!;
  container.innerHTML = "";
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <CollabChatView />
      </LocaleProvider>,
    );
  });
  await flush();

  const tabs = Array.from(document.querySelectorAll('[role="tab"]')) as HTMLButtonElement[];
  assert.ok(tabs.length >= 2, "directs and groups tabs must exist");
  await act(async () => {
    tabs[0].click();
  });
  await flush();

  const pairBtn = document.querySelector(".collab-chat-view__diritem") as HTMLButtonElement | null;
  assert.ok(pairBtn, "direct chain item must exist");
  await act(async () => {
    pairBtn.click();
  });
  await flush();

  // ── 验收 1：全文渲染（160 rune 外可见） ──────────────────────────────
  // 选择器作用域 .collab-chat-view__msg：搜索条打开后 .collab-search__item
  // 也带 data-message-id，裸选择器会命中搜索项（tl2109 同款作用域口径）。
  const d1Row = document.querySelector('.collab-chat-view__msg[data-message-id="d1"]');
  assert.ok(d1Row, "replay entry d1 must render");
  const d1Text = d1Row!.textContent ?? "";
  assert.ok(d1Text.includes("SECOND_LINE_TOKEN"), "首行外 token 必须在气泡 DOM（tl2147 破坏即红：退回 preview-only 即红）");
  assert.ok(d1Text.includes("TAIL_TOKEN_BEYOND_160"), "160 rune 外 token 必须在气泡 DOM（截断放宽）");
  assert.ok(d1Text.includes(d1FirstLine), "首行自然包含");

  // 两形态兼容：旧 backend 无 body → 回落 preview，不崩不空白
  const d2Row = document.querySelector('.collab-chat-view__msg[data-message-id="d2"]');
  assert.ok(d2Row, "replay entry d2 (preview-only) must render");
  assert.ok((d2Row!.textContent ?? "").includes("legacy preview line"), "无 body 回落 preview（读路径两形态兼容）");

  // ── 验收 3：长文气泡到达即折叠（tl2125 口径） ────────────────────────
  const d3Row = document.querySelector('.collab-chat-view__msg[data-message-id="d3"]');
  assert.ok(d3Row, "replay entry d3 must render");
  const d3Bubble = d3Row!.querySelector(".collab-chat-view__bubble") as HTMLElement | null;
  assert.ok(d3Bubble, "d3 bubble must exist");
  assert.ok(
    d3Bubble!.classList.contains("collab-chat-view__bubble--folded"),
    "14 估算行长文到达即折叠（tl2125 通用底门；破坏即红：折叠撤=红）",
  );
  assert.ok(!(document.body.textContent ?? "").includes("DEEP_FOLDED_TOKEN"), "折叠态内容离 DOM（摘要条轨）");
  assert.ok((d3Bubble!.textContent ?? "").includes("foldline-1"), "折叠态露首行摘要");
  const expandBtn = d3Bubble!.querySelector(".collab-chat-view__bubbletoggle") as HTMLButtonElement | null;
  assert.ok(expandBtn, "折叠态必须有展开钮");
  assert.equal(expandBtn!.getAttribute("aria-expanded"), "false", "折叠态 aria-expanded=false");

  await act(async () => {
    expandBtn!.click();
  });
  assert.ok((document.body.textContent ?? "").includes("DEEP_FOLDED_TOKEN"), "展开后全文在 DOM");
  const collapseBtn = d3Row!.querySelector('.collab-chat-view__bubbletoggle[aria-expanded="true"]') as HTMLButtonElement | null;
  assert.ok(collapseBtn, "展开态必须有收起钮");
  await act(async () => {
    collapseBtn!.click();
  });
  assert.ok(!(document.body.textContent ?? "").includes("DEEP_FOLDED_TOKEN"), "收起后回到摘要条（往返闭合）");

  // ── 验收 2：搜索索引吃全量回放文本 ───────────────────────────────────
  const searchToggle = document.querySelector(".collab-chat-view__searchtoggle") as HTMLButtonElement | null;
  assert.ok(searchToggle, "direct search toggle must exist");
  await act(async () => {
    searchToggle!.click();
  });
  await flush();

  const searchInput = document.querySelector(".collab-search__input") as HTMLInputElement | null;
  assert.ok(searchInput, "search input must exist");

  // 首行外 token 命中（破坏即红：索引退回 preview-only 即 no-match 红）
  await act(async () => {
    setInputValue(searchInput!, "SECOND_LINE_TOKEN");
  });
  let d1Hit = document.querySelector('.collab-search__item[data-message-id="d1"]');
  assert.ok(d1Hit, "搜索必须命中首行外内容（SECOND_LINE_TOKEN）");

  // 160 rune 外 token 命中
  await act(async () => {
    setInputValue(searchInput!, "TAIL_TOKEN_BEYOND_160");
  });
  d1Hit = document.querySelector('.collab-search__item[data-message-id="d1"]');
  assert.ok(d1Hit, "搜索必须命中 160 rune 外内容（TAIL_TOKEN_BEYOND_160）");

  // preview-only 旧条目回落索引仍可命中
  await act(async () => {
    setInputValue(searchInput!, "legacy preview line");
  });
  const d2Hit = document.querySelector('.collab-search__item[data-message-id="d2"]');
  assert.ok(d2Hit, "无 body 旧条目按 preview 回落索引仍可命中");

  // ── 命中折叠体 → 高亮定位即自动展开 ─────────────────────────────────
  await act(async () => {
    setInputValue(searchInput!, "DEEP_FOLDED_TOKEN");
  });
  const d3Hit = document.querySelector('.collab-search__item[data-message-id="d3"]') as HTMLButtonElement | null;
  assert.ok(d3Hit, "折叠体内的全文 token 必须可被搜索命中");
  await act(async () => {
    d3Hit!.click();
  });
  const d3RowAfter = document.querySelector('.collab-chat-view__msg[data-message-id="d3"]') as HTMLElement | null;
  assert.ok(d3RowAfter, "d3 row must still exist");
  assert.equal(d3RowAfter!.getAttribute("data-search-highlighted"), "true", "命中目标高亮");
  assert.ok(
    (d3RowAfter!.textContent ?? "").includes("DEEP_FOLDED_TOKEN"),
    "命中折叠体内文本时气泡自动展开（不能只露摘要条）",
  );

  await act(async () => {
    root.unmount();
  });
}

console.log("tl2147-collab-replay-fullbody-fold-search: all assertions passed");
