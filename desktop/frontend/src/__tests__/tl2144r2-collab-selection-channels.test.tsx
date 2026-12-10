// Run: node scripts/tsx-test.mjs src/__tests__/tl2144r2-collab-selection-channels.test.tsx
//
// tl2144 r2（用户实测报障返修 20261210）：群聊/信件（对话链）两面划选通道补齐。
//
// r1 交付（feat-tl2144 → 滚合 9b435423c8）给两面只接了 MESSAGE_SELECTION_SELECTOR
// （native 工具条门）+ 行 meta 尾复制钮，未挂 data-transcript-selectable marker，
// 且 TranscriptSelectionOverlay 扫描根硬编码 .transcript__row[data-row-key]
// 祖先结构——协作中心行 DOM 不是这套结构。r2 双补：
//
//   ① marker 契约：两组件可读正文挂 data-transcript-selectable（与 transcript
//      内各面同值 message），行容器挂 data-transcript-row-key 行身份（与
//      data-message-id 同源单一真相）；墓碑行零 marker。
//   ② 扫描根兼容：overlay query 放宽为双臂（transcript 祖先结构 ∪ 协作行
//      属性结构）+ 行键解析 transcript 优先协作回落。transcript 侧命中集合
//      与旧 query 全等（等价钉）；协作行按行属性可扫可解析（契约钉）。
//   ③ 工具条端到端：真实 TranscriptSelectionMenu（App 同款全局挂载形态）+
//      真实两面组件——选区+pointerup → .transcript-selection-action 弹出
//      （组件级确定性证据，rx 复测用户路径的对偶面）；负对照钉门语义
//      （非成员子树选区不弹）。
//   ④ 复制钮核对：两面钮在位 + payload 正确（群聊=body 原文；对话链=
//      e.body||e.preview 全文，tl2147 指针升级形态）；派活卡同享行钮。
//   ⑤ 零回归：r1 套件 70 断言另行复跑；本套件钉 overlay 等价与对话链右键
//      菜单（tl2147 面）不回归。

import { JSDOM } from "jsdom";

let passed = 0;
let failed = 0;
function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
  url: "http://localhost/",
  pretendToBeVisual: true,
});
Object.assign(globalThis, {
  window: dom.window as unknown as Window & typeof globalThis,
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
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.ResizeObserver = class { observe() {} unobserve() {} disconnect() {} } as unknown as typeof ResizeObserver;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");

// 剪贴板 spy：复制钮 payload 实测（CopyButton 三层通道第一层）。
const clipboardWrites: string[] = [];
Object.defineProperty(dom.window.navigator, "clipboard", {
  configurable: true,
  value: { writeText: async (text: string) => { clipboardWrites.push(text); } },
});

const rootEl = document.getElementById("root")!;
const root = createRoot(rootEl);
const flush = async (): Promise<void> => {
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 0)); });
};
async function drainFrame(): Promise<void> {
  await new Promise<void>((resolve) => requestAnimationFrame(() => resolve()));
  await flush();
}

// ── 真实 TranscriptSelectionMenu（App.tsx:8067 同款全局挂载形态，enabled 恒开）──
const { TranscriptSelectionMenu } = await import("../components/TranscriptSelectionMenu");
await act(async () => {
  root.render(
    <LocaleProvider>
      <TranscriptSelectionMenu
        resetKey="tab-r2"
        tabId="tab-r2"
        onAddToChat={(text: string) => void text}
        onQuickAction={async () => "stub"}
      />
      {/* 两面挂载区（工具条 portal 到 document.body，与挂载区位置无关） */}
      <div id="r2-streams" />
    </LocaleProvider>,
  );
  await flush();
});

const streamsEl = document.getElementById("r2-streams")!;
const toolbar = (): HTMLElement | null =>
  document.querySelector<HTMLElement>('.transcript-selection-action[data-surface="transcript"]');

async function openToolbar(target: HTMLElement): Promise<void> {
  const range = document.createRange();
  range.selectNodeContents(target.firstChild as Node);
  const selection = document.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
  await act(async () => {
    target.dispatchEvent(new window.MouseEvent("pointerup", { bubbles: true, button: 0 }));
    await drainFrame();
    await flush();
    await flush();
  });
}

// ── ① marker 契约：群聊面真实挂载 ────────────────────────────────────────────
console.log("\ntl2144r2 ① 划选 marker：群聊面（ChannelMessageStream）");
let chatRoot: ReturnType<typeof createRoot> | null = null;
let chatRow: HTMLElement;
{
  const { ChannelMessageStream } = await import("../components/ChannelMessageStream");
  const { HUMAN_LOCAL } = await import("../components/ChannelChatPanel");
  type CollabChannelMessageView = import("../lib/bridge").CollabChannelMessageView;
  type CollabChannelMemberView = import("../lib/bridge").CollabChannelMemberView;
  const memberDetails: CollabChannelMemberView[] = [
    { contact: HUMAN_LOCAL, type: "human", joinedAt: 1 },
    { contact: "sc_dev", type: "session", joinedAt: 2 },
  ];
  const longBody = Array.from({ length: 10 }, (_, i) => `folded line ${i + 1}`).join("\n");
  const messages: CollabChannelMessageView[] = [
    { id: "m1", sender: "sc_dev", body: "group chat body text", at: 1_700_000_000_000, fanout: [] },
    { id: "m2", sender: "sc_dev", body: "dispatch body text", at: 1_700_000_010_000, fanout: [], routedTo: ["sc_dev"] },
    { id: "m3", sender: "sc_dev", body: longBody, at: 1_700_000_020_000, fanout: [] },
    { id: "m4", sender: HUMAN_LOCAL, body: "own message body", at: 1_700_000_030_000, fanout: [], cancelledAt: 1_700_000_040_000 },
  ];
  chatRow = document.createElement("div");
  chatRow.id = "r2-chat-mount";
  streamsEl.appendChild(chatRow);
  chatRoot = createRoot(chatRow);
  await act(async () => {
    chatRoot!.render(
      <LocaleProvider>
        <ChannelMessageStream
          messages={messages}
          memberDetails={memberDetails}
          directoryTitle={(contact) => contact}
        />
      </LocaleProvider>,
    );
  });
  await flush();

  const bubbleOf = (id: string): HTMLElement =>
    chatRow.querySelector<HTMLElement>(`.channel-chat__row[data-message-id="${id}"] .channel-chat__bubble`)!;
  ok(bubbleOf("m1")?.dataset.transcriptSelectable === "message", "① 群聊普通气泡：data-transcript-selectable=message 在位");
  const dispatchBody = chatRow.querySelector<HTMLElement>(".channel-chat__row[data-message-id=\"m2\"] .channel-chat__dispatchbody");
  ok(dispatchBody?.dataset.transcriptSelectable === "message", "① 群聊派活卡：dispatchbody marker 在位");
  ok(chatRow.querySelector(".channel-chat__row[data-message-id=\"m2\"] .channel-chat__dispatchhead [data-transcript-selectable]") == null
    && chatRow.querySelector(".channel-chat__row[data-message-id=\"m2\"] .channel-chat__dispatchhead[data-transcript-selectable]") == null,
    "① 群聊派活卡：卡头（徽标+谁→谁）在 marker 外（ToolCard 头行边界同款）");
  ok(bubbleOf("m3")?.dataset.transcriptSelectable === "message", "① 群聊长文本折叠态：折叠摘要条在 marker 内（真实可读文本，与 host/压缩卡内容离 DOM 先例不同域）");
  ok(chatRow.querySelectorAll(".channel-chat__row[data-message-id=\"m3\"] [data-transcript-selectable]").length === 1,
    "① 群聊长文本折叠态：整行恰一个 marker（折叠壳不重复挂）");
  ok(chatRow.querySelector(".channel-chat__tombstone[data-transcript-selectable], .channel-chat__tombstone [data-transcript-selectable]") == null,
    "① 群聊撤回墓碑行：零 marker（非消息行不入划选）");
  for (const id of ["m1", "m2", "m3"]) {
    const row = chatRow.querySelector<HTMLElement>(`.channel-chat__row[data-message-id="${id}"]`)!;
    eq(row.dataset.transcriptRowKey, id, `① 群聊行身份：data-transcript-row-key 与 data-message-id 同源（${id}）`);
  }
  // marker 挂在可读容器、meta 行（时间戳/复制钮 chrome）不在 marker 子树内。
  ok(chatRow.querySelector(".channel-chat__rowmeta[data-transcript-selectable]") == null,
    "① 群聊行 meta（时间戳/复制钮 chrome）不在 marker 子树");
}

// ── ① marker 契约：对话链面真实挂载 ─────────────────────────────────────────
console.log("\ntl2144r2 ① 划选 marker：对话链面（CollabChatView）");
let collabRowEl: HTMLElement;
let collabRoot: ReturnType<typeof createRoot> | null = null;
{
  const calls: { name: string; args: unknown[] }[] = [];
  const pairs = [
    { pairId: "sc_a\u0000sc_b", a: "sc_a", b: "sc_b", count: 2, firstAt: 1_700_000_000_000, lastAt: 1_700_000_100_000, preview: "ack, slice committed" },
  ];
  const longText = Array.from({ length: 16 }, (_, i) => `replay line ${i + 1}`).join("\n");
  const replayEntries = [
    { id: "r1", from: "sc_a", to: "sc_b", at: 1_700_000_000_000, threadId: "r1", bucket: "mention", preview: "dispatch the slice", body: "dispatch the slice, then verify the committed state end to end", delivered: true, read: true },
    { id: "r2", from: "sc_b", to: "sc_a", at: 1_700_000_050_000, threadId: "r2", bucket: "mention", preview: longText.slice(0, 160), body: longText, delivered: true, read: true },
  ];
  (dom.window as unknown as { go?: unknown }).go = {
    main: {
      App: {
        ListCollabDirectChains: () => Promise.resolve({ revision: "1.0.0", total: pairs.length, pairs }),
        ReadCollabDirectChain: (pairId: string, limit: number) => {
          calls.push({ name: "ReadCollabDirectChain", args: [pairId, limit] });
          return Promise.resolve({ pairId, a: "sc_a", b: "sc_b", entries: replayEntries });
        },
        ListAddressableSessions: () => Promise.resolve([
          { contactId: "sc_a", title: "主对话-开发线", sessionPath: "/w/a", topicId: "ta", scope: "project", open: true },
          { contactId: "sc_b", title: "fork开发-新6", sessionPath: "/w/b", topicId: "tb", scope: "project", open: true },
        ]),
        ListCollabChannels: () => Promise.resolve([]),
        ReadCollabChannel: () => Promise.resolve({ channel: null as never, messages: [] }),
        ChannelMessagesForHuman: () => Promise.resolve({ channel: null as never, messages: [] }),
        GetCollabViewOverview: () => Promise.resolve({ sessions: [], generatedAt: 0 }),
        ChannelCreateForHuman: () => Promise.reject(new Error("not wired")),
        ChannelJoinHuman: () => Promise.reject(new Error("not wired")),
        ChannelLeaveHuman: () => Promise.reject(new Error("not wired")),
        ChannelSendFromHuman: () => Promise.reject(new Error("not wired")),
        ChannelInvite: () => Promise.reject(new Error("not wired")),
        ChannelRemoveMember: () => Promise.reject(new Error("not wired")),
        ChannelCancelFromHuman: () => Promise.reject(new Error("not wired")),
      },
    },
  };
  const { CollabChatView } = await import("../components/CollabChatView");
  collabRowEl = document.createElement("div");
  collabRowEl.id = "r2-collab-mount";
  streamsEl.appendChild(collabRowEl);
  collabRoot = createRoot(collabRowEl);
  await act(async () => {
    collabRoot.render(<LocaleProvider><CollabChatView /></LocaleProvider>);
  });
  await flush();
  const tabs = Array.from(collabRowEl.querySelectorAll<HTMLButtonElement>(".collab-chat-view__tab"));
  await act(async () => { tabs.find((b) => b.textContent === "Direct chains")!.click(); });
  await flush();
  await act(async () => { (collabRowEl.querySelector<HTMLElement>(".collab-chat-view__diritem")!).click(); });
  await flush();

  const msgOf = (id: string): HTMLElement =>
    collabRowEl.querySelector<HTMLElement>(`.collab-chat-view__msg[data-message-id="${id}"]`)!;
  const unfoldedBubble = msgOf("r1")!.querySelector<HTMLElement>(".collab-chat-view__bubble:not(.collab-chat-view__bubble--folded)");
  ok(unfoldedBubble?.dataset.transcriptSelectable === "message", "① 对话链展开态气泡：data-transcript-selectable=message 在位");
  const foldedBubble = msgOf("r2")!.querySelector<HTMLElement>(".collab-chat-view__bubble--folded");
  ok(foldedBubble != null, "① 对话链长文折叠态：摘要条形态渲染（tl2125 折叠口径零回归前提）");
  ok(foldedBubble?.dataset.transcriptSelectable === "message", "① 对话链折叠态：摘要条（首行 preview）在 marker 内");
  for (const id of ["r1", "r2"]) {
    const row = msgOf(id)!;
    eq(row.dataset.transcriptRowKey, id, `① 对话链行身份：data-transcript-row-key 与 data-message-id 同源（${id}）`);
  }
  ok(collabRowEl.querySelector(".collab-chat-view__msgmeta[data-transcript-selectable]") == null,
    "① 对话链行 meta（时间戳/复制钮 chrome）不在 marker 子树");
  // 撞面零回归：tl2147 右键跳转菜单仍只两项（本件只增属性）。
  await act(async () => {
    unfoldedBubble!.dispatchEvent(
      new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 }),
    );
  });
  await flush();
  eq(document.querySelectorAll(".collab-chat-view__ctx button").length, 2, "① 撞面零回归：对话链右键跳转菜单仍只两项（tl2147 面）");
  await act(async () => { document.body.click(); });
  await flush();
}

// ── ② 扫描根兼容：等价钉 + 协作行契约钉 ─────────────────────────────────────
console.log("\ntl2144r2 ② 扫描根兼容：transcript 等价钉 + 协作行契约钉");
{
  // transcript 结构容器（r1 ①同构）：旧 query 与新 query 命中集合全等。
  const tRow = document.createElement("div");
  tRow.className = "transcript__row";
  tRow.dataset.rowKey = "r-pin";
  const tBody = document.createElement("div");
  tBody.className = "msg__body";
  tBody.setAttribute("data-transcript-selectable", "message");
  tBody.textContent = "transcript body";
  tRow.appendChild(tBody);
  const sizer = document.createElement("div");
  sizer.className = "transcript";
  sizer.id = "r2-sizer";
  sizer.appendChild(tRow);
  document.body.appendChild(sizer);
  const oldQuery = ".transcript__row[data-row-key] [data-transcript-selectable]";
  const newQuery = ".transcript__row[data-row-key] [data-transcript-selectable], [data-transcript-row-key] [data-transcript-selectable]";
  const oldRoots = Array.from(sizer.querySelectorAll<HTMLElement>(oldQuery));
  const newRoots = Array.from(sizer.querySelectorAll<HTMLElement>(newQuery));
  ok(oldRoots.length === 1 && newRoots.length === oldRoots.length && newRoots[0] === oldRoots[0],
    "② 等价钉：transcript 结构上新 query 命中集合与旧 query 全等（零回归前提）");
  const rowKeyOf = (rootElOf: HTMLElement): string | undefined =>
    rootElOf.closest<HTMLElement>(".transcript__row[data-row-key]")?.dataset.rowKey
      ?? rootElOf.closest<HTMLElement>("[data-transcript-row-key]")?.dataset.transcriptRowKey;
  eq(rowKeyOf(newRoots[0]), "r-pin", "② 等价钉：transcript 行键解析不变（closest 祖先优先）");
  sizer.remove();

  // 协作行结构容器：旧 query 零命中（结构差异实锤），新 query 命中且行键=
  // message id（overlay measure 的 rowKey 推导契约）。
  const cRow = document.createElement("div");
  cRow.className = "channel-chat__row";
  cRow.dataset.messageId = "m1";
  cRow.dataset.transcriptRowKey = "m1";
  const cBubble = document.createElement("div");
  cBubble.className = "channel-chat__bubble";
  cBubble.setAttribute("data-transcript-selectable", "message");
  cBubble.textContent = "group chat body text";
  cRow.appendChild(cBubble);
  const cSizer = document.createElement("div");
  cSizer.id = "r2-collab-sizer";
  cSizer.appendChild(cRow);
  document.body.appendChild(cSizer);
  eq(cSizer.querySelectorAll(oldQuery).length, 0, "② 结构差异：transcript 旧 query 对协作行结构零命中（r1 缺口实锤）");
  const cRoots = Array.from(cSizer.querySelectorAll<HTMLElement>(newQuery));
  ok(cRoots.length === 1 && cRoots[0] === cBubble, "② 契约钉：新 query 扫到协作行 marker（TranscriptSelectionOverlay.tsx:55 同一 query）");
  eq(rowKeyOf(cRoots[0]), "m1", "② 契约钉：协作行键解析=data-transcript-row-key 属性（message id）");
  cSizer.remove();
}

// ── ③ 工具条端到端：真实 menu + 真实两面 ────────────────────────────────────
console.log("\ntl2144r2 ③ 工具条端到端：两面弹出 + 负对照门语义");
{
  // 正对照 0：主会话消息体（用户实测正常的面，对照基线）。
  const probe = document.createElement("div");
  probe.className = "msg__body";
  probe.textContent = "main session body";
  document.getElementById("root")!.appendChild(probe);
  await openToolbar(probe);
  ok(toolbar()?.dataset.state === "open", "③ 正对照：主会话 .msg__body 工具条弹出（既有面零回归）");
  await act(async () => { document.dispatchEvent(new window.MouseEvent("pointerdown", { bubbles: true, button: 0 })); });
  await flush();

  // 群聊气泡：选区+pointerup → 工具条弹出。
  const chatBubble = chatRow.querySelector<HTMLElement>(".channel-chat__row[data-message-id=\"m1\"] .channel-chat__bubble")!;
  await openToolbar(chatBubble);
  ok(toolbar()?.dataset.state === "open", "③ 群聊 .channel-chat__bubble：划选工具条弹出（组件级确定性证据）");

  // 对话链气泡：同上。
  const collabBubble = collabRowEl.querySelector<HTMLElement>(".collab-chat-view__msg[data-message-id=\"r1\"] .collab-chat-view__bubble")!;
  await openToolbar(collabBubble);
  ok(toolbar()?.dataset.state === "open", "③ 对话链 .collab-chat-view__bubble：划选工具条弹出（组件级确定性证据）");

  // 负对照：非成员子树（行 meta chrome）选区不弹（门语义钉住，防 selector 膨胀）。
  await act(async () => { document.dispatchEvent(new window.MouseEvent("pointerdown", { bubbles: true, button: 0 })); });
  await flush();
  const meta = chatRow.querySelector<HTMLElement>(".channel-chat__row[data-message-id=\"m1\"] .channel-chat__rowmeta")!;
  await openToolbar(meta);
  ok(toolbar()?.dataset.state !== "open", "③ 负对照：群聊行 meta 非成员子树选区不弹工具条（门语义）");
  await act(async () => { document.dispatchEvent(new window.MouseEvent("pointerdown", { bubbles: true, button: 0 })); });
  await flush();
  probe.remove();
}

// ── ④ 复制钮核对：两面在位 + payload ────────────────────────────────────────
console.log("\ntl2144r2 ④ 复制钮核对：两面在位 + payload 正确性");
{
  const chatMetaCopy = chatRow.querySelector<HTMLElement>(".channel-chat__row[data-message-id=\"m1\"] .channel-chat__rowmeta .channel-chat__copy");
  ok(chatMetaCopy != null, "④ 群聊：复制钮在行 meta 尾（r1 落点 ChannelMessageStream 复核在位）");
  clipboardWrites.length = 0;
  await act(async () => { chatMetaCopy!.click(); });
  await flush();
  eq(clipboardWrites[0], "group chat body text", "④ 群聊 payload=body 原文");

  const dispatchMetaCopy = chatRow.querySelector<HTMLElement>(".channel-chat__row[data-message-id=\"m2\"] .channel-chat__rowmeta .channel-chat__copy");
  ok(dispatchMetaCopy != null, "④ 群聊派活卡：与普通气泡同享行 meta 尾钮（r1 口径复核）");

  const collabMetaCopy = collabRowEl.querySelector<HTMLElement>(".collab-chat-view__msg[data-message-id=\"r1\"] .collab-chat-view__msgmeta .collab-chat-view__copy");
  ok(collabMetaCopy != null, "④ 对话链：复制钮在消息 meta 尾（r1 落点复核在位）");
  clipboardWrites.length = 0;
  await act(async () => { collabMetaCopy!.click(); });
  await flush();
  eq(clipboardWrites[0], "dispatch the slice, then verify the committed state end to end", "④ 对话链 payload=e.body 全文（wire 有 body 优先；无 body 回落 preview 两形态兼容）");

  // 长文折叠态：行钮仍可达（meta 行在折叠壳外）。
  const foldedMetaCopy = collabRowEl.querySelector<HTMLElement>(".collab-chat-view__msg[data-message-id=\"r2\"] .collab-chat-view__msgmeta .collab-chat-view__copy");
  ok(foldedMetaCopy != null, "④ 对话链长文折叠态：行 meta 尾钮不受折叠影响（payload 通道恒可达）");
}

await act(async () => { chatRoot?.unmount(); });
await act(async () => { collabRoot?.unmount(); });
await act(async () => { root.unmount(); });
await flush();
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
