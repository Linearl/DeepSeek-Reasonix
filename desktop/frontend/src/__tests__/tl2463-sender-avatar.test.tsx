// Run: node scripts/tsx-test.mjs src/__tests__/tl2463-sender-avatar.test.tsx
// tl2463 SenderAvatar 显示件单测（回退链契约，对标 orca Avatar）：
//   - 占位链：无自定义 → 首字母色块；空名 → 通用图标；
//   - 加载契约：img onLoad 后 --on 放行、首字母隐藏；
//   - B2 破坏即红：onError 后回落首字母占位（不回退的实现本用例必红）；
//   - 色板 token 化：占位背景是 var(--ctx-*/--im-*) 引用（非裸色），同
//     contactId 恒同色（A4 稳定）。
import * as React from "react"; // tsconfig exclude 了 __tests__，tsx classic JSX 需显式绑定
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
const { SenderAvatar } = await import("../components/SenderAvatar");
const { AVATAR_TONE_TOKENS } = await import("../lib/channelAvatars");

let passed = 0;
function ok(cond: boolean, label: string) {
  if (!cond) {
    process.stderr.write(`FAIL ${label}\n`);
    process.exitCode = 1;
    return;
  }
  passed += 1;
  process.stdout.write(`  PASS  ${label}\n`);
}

const container = document.getElementById("root") as HTMLElement;
const root = createRoot(container);
function render(props: React.ComponentProps<typeof SenderAvatar>): void {
  act(() => {
    root.render(<SenderAvatar {...props} />);
  });
}
const avatarNode = (): HTMLElement => container.querySelector("[data-sender-avatar]") as HTMLElement;

console.log("\ntl2463 SenderAvatar: 占位链与 token 色板");
render({ contactId: "sc_dev6", name: "开发会话", size: 28 });
ok(Boolean(avatarNode()), "avatar node renders with data-sender-avatar");
ok(avatarNode().className.includes("channel-chat__avatar"), "base class present");
const initial = avatarNode().querySelector(".channel-chat__avatarinitial");
ok(initial?.textContent === "开", "CJK initial placeholder rendered (no custom src)");
ok(!avatarNode().querySelector("img"), "no img node without custom src");
const bg = avatarNode().style.background;
ok(/var\(--(ctx|im)-/.test(bg), `placeholder background is a token var() reference (got: ${bg})`);
const toneToken = bg.match(/var\((--[\w-]+)\)/)?.[1] ?? "";
ok((AVATAR_TONE_TOKENS as readonly string[]).includes(toneToken), "tone token from the declared palette");
const fg = avatarNode().style.color;
ok(fg.includes("var(--text-on-color)"), "on-color text token used (no bare color)");

render({ contactId: "sc_dev6", name: "开发会话", size: 28 });
ok(avatarNode().style.background === bg, "same contactId -> same tone (A4 deterministic)");

render({ contactId: "human:local", name: "", size: 24 });
ok(!avatarNode().querySelector(".channel-chat__avatarinitial"), "empty name -> no initial");
ok(Boolean(avatarNode().querySelector("svg")), "empty name -> generic user icon fallback");

console.log("\ntl2463 SenderAvatar: 自定义图加载与失败回退（A4/B2）");
const goodUrl = "data:image/png;base64,iVBORw0KGgo=";
render({ contactId: "sc_dev6", name: "开发会话", src: goodUrl, size: 28 });
let img = avatarNode().querySelector("img.channel-chat__avatarimg") as HTMLImageElement;
ok(Boolean(img) && img.getAttribute("src") === goodUrl, "custom src renders an img layer");
ok(!img.className.includes("channel-chat__avatarimg--on"), "img hidden until onLoad (fallback stays visible)");
act(() => { img.dispatchEvent(new dom.window.Event("load")); });
img = avatarNode().querySelector("img.channel-chat__avatarimg") as HTMLImageElement;
ok(img.className.includes("channel-chat__avatarimg--on"), "onLoad -> --on class shows the image");
ok(!avatarNode().querySelector(".channel-chat__avatarinitial"), "loaded image hides the initial fallback");
ok(avatarNode().className.includes("channel-chat__avatar--img"), "loaded state flagged on the avatar node");

const brokenUrl = "data:image/png;base64,BROKEN=";
render({ contactId: "sc_dev6", name: "开发会话", src: brokenUrl, size: 28 });
img = avatarNode().querySelector("img.channel-chat__avatarimg") as HTMLImageElement;
act(() => { img.dispatchEvent(new dom.window.Event("error")); });
ok(!avatarNode().querySelector("img"), "onError -> broken img removed (B2: no cracked image stays)");
ok(avatarNode().querySelector(".channel-chat__avatarinitial")?.textContent === "开", "onError -> initial placeholder restored (A4 fallback)");

act(() => { root.unmount(); });
console.log(`\n${passed} assertions passed`);
if (process.exitCode) {
  process.stderr.write("tl2463-sender-avatar: FAILED\n");
} else {
  process.stdout.write("tl2463-sender-avatar: ALL PASS\n");
}
