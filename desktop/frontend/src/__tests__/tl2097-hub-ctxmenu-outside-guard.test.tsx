// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2097-hub-ctxmenu-outside-guard.test.tsx
// tl2097：协作中心外点关闭守卫对 body-portal 菜单的豁免（同机制补齐）。
//
// 背景：Hub（CollabHubPanel）980① 的 mousedown 外点关闭此前只豁免
// .modal-backdrop 与 .collab-chat-view__ctx；群聊视图的消息右键菜单
// （.channel-chat__menu）与 tl2097 新增的列表右键菜单同为 body portal、语义
// 属面板——修前点菜单项会先触发外点把 Hub 连带关掉（菜单项永远点不中，且
// tl2097 菜单的「详情/重命名」动作全废）。本件把 .channel-chat__menu 并入
// 豁免（列表菜单同时挂该类，一并覆盖）。
//
// 破坏即红对偶：修前形态（豁免串无 .channel-chat__menu）本测试的「菜单内
// mousedown 不关 Hub」两断言必红（Hub 被外点关闭）。

import * as React from "react";
import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { CollabHubPanel, setCollabHubOpen, isCollabHubOpen } = await import("../components/CollabHubPanel");

const root = createRoot(document.getElementById("root")!);
await act(async () => {
  root.render(
    React.createElement(
      LocaleProvider,
      null,
      React.createElement(CollabHubPanel, null),
    ),
  );
});

await act(async () => { setCollabHubOpen(true); });
assert.ok(isCollabHubOpen(), "the hub opens");

async function mousedownOn(className: string): Promise<void> {
  const fake = document.createElement("div");
  fake.className = className;
  const button = document.createElement("button");
  fake.appendChild(button);
  document.body.appendChild(fake);
  await act(async () => {
    button.dispatchEvent(new dom.window.MouseEvent("mousedown", { bubbles: true }));
    await new Promise((resolve) => setTimeout(resolve, 0));
  });
  fake.remove();
}

// 菜单内 mousedown（列表右键菜单 .channel-chat__listmenu）→ Hub 不关。
await mousedownOn("channel-chat__menu channel-chat__listmenu");
assert.ok(isCollabHubOpen(), "tl2097: mousedown inside the list context menu must NOT outside-close the hub (red before the guard fix)");

// 同一豁免覆盖既有消息右键菜单（同机制同类收口）。
await mousedownOn("channel-chat__menu");
assert.ok(isCollabHubOpen(), "tl2097(同类收口): mousedown inside the message context menu must NOT outside-close the hub");

// 真外点（无豁免类）→ Hub 照旧关闭（守卫语义不放宽）。
await mousedownOn("unrelated-overlay");
assert.ok(!isCollabHubOpen(), "the existing outside-close semantics stay intact for plain outside clicks");

console.log("tl2097-hub-ctxmenu-outside-guard: all assertions passed");
await act(async () => { root.unmount(); });
