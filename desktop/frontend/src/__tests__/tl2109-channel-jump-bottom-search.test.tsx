// Run: node scripts/tsx-test.mjs src/__tests__/tl2109-channel-jump-bottom-search.test.tsx
// tl2109 验收（群聊/协作中心聊天面板交互补强：消息流跳到底部 + 关键字搜索消息）：
//   验收 1（群聊跳底 + 自动贴底）：
//     - 滚离底部 → 悬浮「跳到底部」按钮出现；
//     - 点击按钮 → 回到底部且按钮消失；
//     - 回底后新消息到达 → 自动贴底；滚离底部时新消息到达 → 不抢滚、按钮保持可见。
//   验收 2（关键字搜索 + 高亮 + 定位 + 空态）：
//     - 空关键字 → 明确空态 [data-search-state="empty-query"]；
//     - 无命中 → 明确空态 [data-search-state="no-match"]；
//     - 关键字命中（大小写不敏感）→ 命中列表 <mark class="collab-search__mark"> 高亮；
//     - 点击命中项 → 目标消息 scrollIntoView + 高亮标识 [data-search-highlighted="true"]。
//   验收 3（双视图覆盖）：群聊（ChannelChatPanel）+ 单聊（CollabChatView directs）均生效。
//   破坏即红对偶：删掉跳底钮挂载/搜索条挂载/过滤契约任一处即红。

import * as React from "react";
void React;
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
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

const pairs = [
  { pairId: "sc_a\u0000sc_b", a: "sc_a", b: "sc_b", count: 3, firstAt: 1_700_000_000_000, lastAt: 1_700_000_200_000, preview: "Deploy BETA build now" },
];
const directEntries = [
  { id: "d1", from: "sc_a", to: "sc_b", at: 1_700_000_000_000, threadId: "d1", bucket: "mention", preview: "Check ALPHA status", delivered: true, read: true },
  { id: "d2", from: "sc_b", to: "sc_a", at: 1_700_000_100_000, threadId: "d2", bucket: "mention", preview: "ALPHA is green", delivered: true, read: true },
  { id: "d3", from: "sc_a", to: "sc_b", at: 1_700_000_200_000, threadId: "d3", bucket: "mention", preview: "Deploy BETA build now", delivered: true, read: true },
];

(window as { go?: unknown }).go = {
  main: {
    App: {
      ListCollabDirectChains: () => Promise.resolve({ revision: "1.0.0", total: pairs.length, pairs }),
      ReadCollabDirectChain: () => Promise.resolve({
        revision: "1.0.0",
        pairId: pairs[0].pairId,
        a: "sc_a",
        b: "sc_b",
        total: directEntries.length,
        entries: directEntries,
      }),
      ListAddressableSessions: () => Promise.resolve([
        { contactId: "sc_a", title: "AlphaSession", purpose: "", workspace: "/w" },
        { contactId: "sc_b", title: "BetaSession", purpose: "", workspace: "/w" },
      ]),
      ListCollabChannels: () => Promise.resolve([]),
    },
  },
};

const { createRoot } = await import("react-dom/client");
const { act } = await import("react");
const { LocaleProvider } = await import("../lib/i18n");
const { ChannelChatPanel } = await import("../components/ChannelChatPanel");
const { CollabChatView } = await import("../components/CollabChatView");
const { filterChatSearchItems } = await import("../components/ChannelStreamTools");
import type { ChannelChatBindings } from "../components/ChannelChatPanel";
import type { CollabChannelMessageView, CollabChannelView } from "../lib/bridge";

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

function mockScrollMetrics(el: HTMLElement, metrics: { scrollHeight: number; clientHeight: number; scrollTop: number }) {
  let currentTop = metrics.scrollTop;
  let currentHeight = metrics.scrollHeight;
  Object.defineProperty(el, "scrollHeight", {
    configurable: true,
    get: () => currentHeight,
  });
  Object.defineProperty(el, "clientHeight", {
    configurable: true,
    get: () => metrics.clientHeight,
  });
  Object.defineProperty(el, "scrollTop", {
    configurable: true,
    get: () => currentTop,
    set: (v: number) => {
      currentTop = v;
    },
  });
  return {
    setScrollTop(v: number) {
      currentTop = v;
    },
    setScrollHeight(v: number) {
      currentHeight = v;
    },
    getScrollTop() {
      return currentTop;
    },
  };
}

// ── 0. 纯函数契约（破坏即红） ─────────────────────────────────────────
{
  const items = [
    { id: "1", senderLabel: "A", text: "Hello ALPHA world", at: 1000 },
    { id: "2", senderLabel: "B", text: "Beta message", at: 2000 },
  ];
  assert.deepEqual(filterChatSearchItems(items, ""), [], "empty keyword returns []");
  assert.deepEqual(filterChatSearchItems(items, "   "), [], "whitespace keyword returns []");
  assert.deepEqual(filterChatSearchItems(items, "alpha").map((i) => i.id), ["1"], "case-insensitive match");
  assert.deepEqual(filterChatSearchItems(items, "zzz"), [], "no-match returns []");
}

// ── 1 & 2. 群聊视图（ChannelChatPanel）：跳到底部 + 自动贴底 + 关键字搜索 ──
{
  const channel: CollabChannelView = {
    id: "ch-1",
    name: "dev-room",
    topic: "tl2109 test",
    ownerId: "human:local",
    ownerType: "human",
    members: ["human:local", "sc_a"],
    memberDetails: [
      { contact: "human:local", joinedAt: 1000, type: "human" },
      { contact: "sc_a", joinedAt: 1000, type: "session" },
    ],
    messageCount: 3,
    hourlyLimit: 0,
    createdAt: 1000,
    updatedAt: 3000,
  };
  let groupMessages: CollabChannelMessageView[] = [
    { id: "m1", sender: "sc_a", body: "First message ALPHA release", at: 1_700_000_000_000 },
    { id: "m2", sender: "human:local", body: "Second message about beta", at: 1_700_000_060_000 },
    { id: "m3", sender: "sc_a", body: "Third message alpha follow-up", at: 1_700_000_120_000 },
  ];

  const bindings: ChannelChatBindings = {
    ListCollabChannels: () => Promise.resolve([{ ...channel, messageCount: groupMessages.length }]),
    ReadCollabChannel: () => Promise.resolve({ channel, messages: groupMessages.slice(-1) }),
    ChannelMessagesForHuman: () => Promise.resolve({ channel: { ...channel, messageCount: groupMessages.length }, messages: [...groupMessages] }),
    ChannelCreateForHuman: async () => channel,
    ChannelLeaveHuman: async () => undefined,
    ChannelDissolveForHuman: async () => undefined,
    ChannelClearHistoryForHuman: async () => ({ channel, clearedAt: 0 } as never),
    ChannelRestoreHistoryForHuman: async () => channel,
    ChannelSendFromHuman: async (_ref, body) => {
      const next: CollabChannelMessageView = {
        id: `m${groupMessages.length + 1}`,
        sender: "human:local",
        body,
        at: 1_700_000_180_000 + groupMessages.length * 1000,
      };
      groupMessages = [...groupMessages, next];
      return next;
    },
    ChannelInvite: async () => channel,
    ChannelRemoveMember: async () => channel,
    ChannelSetDeputy: async () => channel,
    ChannelUnsetDeputy: async () => channel,
    ChannelCancelFromHuman: async () => ({ messageId: "" } as never),
    ListAddressableSessions: async () => [{ contactId: "sc_a", title: "AlphaSession", purpose: "", workspace: "/w" } as never],
  };

  const container = document.getElementById("root")!;
  container.innerHTML = "";
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <ChannelChatPanel bindings={bindings} initialOpenChannelId="ch-1" />
      </LocaleProvider>,
    );
  });
  await flush();

  const streamEl = document.querySelector(".channel-chat__stream") as HTMLElement | null;
  assert.ok(streamEl, "group stream container must exist");

  // 初始在底部 → 跳底钮不显示
  const metrics = mockScrollMetrics(streamEl, { scrollHeight: 1200, clientHeight: 300, scrollTop: 900 });
  assert.equal(document.querySelector(".collab-stream__jump-bottom"), null, "jump-bottom hidden when at bottom");

  // 向上滚离底部 → 跳底钮出现
  metrics.setScrollTop(200);
  await act(async () => {
    streamEl.dispatchEvent(new Event("scroll"));
  });
  const jumpBtn = document.querySelector(".collab-stream__jump-bottom") as HTMLButtonElement | null;
  assert.ok(jumpBtn, "jump-bottom button must appear after scrolling away from bottom");

  // 点击跳底钮 → 回到底部且按钮消失
  await act(async () => {
    jumpBtn.click();
  });
  assert.equal(metrics.getScrollTop(), 1200, "clicking jump-bottom must scroll to bottom");
  assert.equal(document.querySelector(".collab-stream__jump-bottom"), null, "jump-bottom must disappear after clicking");

  // 回底后新消息到达 → 自动贴底
  metrics.setScrollHeight(1400);
  const textarea = document.querySelector(".channel-chat__input") as HTMLTextAreaElement | null;
  const sendBtn = document.querySelector(".channel-chat__send") as HTMLButtonElement | null;
  assert.ok(textarea && sendBtn, "composer input and send button must exist");
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, "value")?.set;
    setter?.call(textarea, "new arrival while at bottom");
    textarea.dispatchEvent(new Event("input", { bubbles: true }));
  });
  await act(async () => {
    sendBtn.click();
  });
  await flush();
  assert.equal(metrics.getScrollTop(), 1400, "new message arriving while at bottom must auto-stick to bottom");
  assert.equal(document.querySelector(".collab-stream__jump-bottom"), null, "jump-bottom stays hidden after auto-stick");

  // 验收 2：群聊关键字搜索
  const searchToggle = document.querySelector(".channel-chat__searchtoggle") as HTMLButtonElement | null;
  assert.ok(searchToggle, "group search toggle button must exist");
  await act(async () => {
    searchToggle.click();
  });
  assert.ok(document.querySelector('[data-search-state="empty-query"]'), "empty keyword must show empty-query state");

  const searchInput = document.querySelector(".collab-search__input") as HTMLInputElement | null;
  assert.ok(searchInput, "search input must exist");

  // 无命中 → 明确空态
  await act(async () => {
    setInputValue(searchInput, "no-such-keyword-999");
  });
  assert.ok(document.querySelector('[data-search-state="no-match"]'), "unmatched keyword must show no-match state");

  // 命中 → 列表高亮 + 点击定位可见并高亮标识
  await act(async () => {
    setInputValue(searchInput, "alpha");
  });
  const hitItems = Array.from(document.querySelectorAll(".collab-search__item")) as HTMLButtonElement[];
  assert.equal(hitItems.length, 2, "keyword 'alpha' must match 2 group messages (case-insensitive)");
  const marks = document.querySelectorAll(".collab-search__mark");
  assert.ok(marks.length >= 2, "matched keyword must be highlighted with <mark>");

  const targetRow = document.querySelector('.channel-chat__row[data-message-id="m1"]') as HTMLElement | null;
  assert.ok(targetRow, "target message row m1 must exist with data-message-id");
  let scrolledIntoView = false;
  targetRow.scrollIntoView = () => {
    scrolledIntoView = true;
  };
  await act(async () => {
    hitItems[0].click();
  });
  assert.equal(scrolledIntoView, true, "clicking search hit must scroll target message into view");
  assert.equal(targetRow.getAttribute("data-search-highlighted"), "true", "target message must be highlighted after click");
  assert.ok(targetRow.classList.contains("channel-chat__row--highlighted"), "target message must have highlighted class");

  await act(async () => {
    root.unmount();
  });
}

// ── 3. 单聊视图（CollabChatView directs）：跳到底部 + 关键字搜索均生效 ────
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

  // 切到「对话链（单聊）」tab 并打开第一条链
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

  const directStream = document.querySelector(".collab-chat-view__stream") as HTMLElement | null;
  assert.ok(directStream, "direct chat stream container must exist");

  const directMetrics = mockScrollMetrics(directStream, { scrollHeight: 1000, clientHeight: 280, scrollTop: 720 });
  assert.equal(document.querySelector(".collab-stream__jump-bottom"), null, "direct jump-bottom hidden at bottom");

  directMetrics.setScrollTop(100);
  await act(async () => {
    directStream.dispatchEvent(new Event("scroll"));
  });
  const directJumpBtn = document.querySelector(".collab-stream__jump-bottom") as HTMLButtonElement | null;
  assert.ok(directJumpBtn, "direct jump-bottom must appear when scrolled up");

  await act(async () => {
    directJumpBtn.click();
  });
  assert.equal(directMetrics.getScrollTop(), 1000, "direct jump-bottom click scrolls to bottom");
  assert.equal(document.querySelector(".collab-stream__jump-bottom"), null, "direct jump-bottom disappears after click");

  // 单聊关键字搜索
  const directSearchToggle = document.querySelector(".collab-chat-view__searchtoggle") as HTMLButtonElement | null;
  assert.ok(directSearchToggle, "direct search toggle button must exist");
  await act(async () => {
    directSearchToggle.click();
  });
  assert.ok(document.querySelector('[data-search-state="empty-query"]'), "direct search empty-query state");

  const directSearchInput = document.querySelector(".collab-search__input") as HTMLInputElement | null;
  assert.ok(directSearchInput, "direct search input must exist");
  await act(async () => {
    setInputValue(directSearchInput, "alpha");
  });
  const directHits = Array.from(document.querySelectorAll(".collab-search__item")) as HTMLButtonElement[];
  assert.equal(directHits.length, 2, "direct search 'alpha' matches 2 messages");

  const directTarget = document.querySelector('.collab-chat-view__msg[data-message-id="d1"]') as HTMLElement | null;
  assert.ok(directTarget, "direct message d1 must exist");
  let directScrolled = false;
  directTarget.scrollIntoView = () => {
    directScrolled = true;
  };
  await act(async () => {
    directHits[0].click();
  });
  assert.equal(directScrolled, true, "clicking direct search hit scrolls target message into view");
  assert.equal(directTarget.getAttribute("data-search-highlighted"), "true", "direct target message highlighted");
  assert.ok(directTarget.classList.contains("collab-chat-view__msg--highlighted"), "direct target message has highlighted class");

  await act(async () => {
    root.unmount();
  });
}

// ── 4. 破坏即红对偶：源码契约守卫（删挂载逻辑即红） ─────────────────────
{
  const panelSrc = readFileSync(resolve("src/components/ChannelChatPanel.tsx"), "utf8");
  const viewSrc = readFileSync(resolve("src/components/CollabChatView.tsx"), "utf8");
  assert.match(panelSrc, /<ChatJumpBottomButton\b/, "ChannelChatPanel must mount ChatJumpBottomButton");
  assert.match(panelSrc, /<ChatMessageSearchBar\b/, "ChannelChatPanel must mount ChatMessageSearchBar");
  assert.match(viewSrc, /<ChatJumpBottomButton\b/, "CollabChatView must mount ChatJumpBottomButton");
  assert.match(viewSrc, /<ChatMessageSearchBar\b/, "CollabChatView must mount ChatMessageSearchBar");
}

console.log("tl2109-channel-jump-bottom-search: all assertions passed");
