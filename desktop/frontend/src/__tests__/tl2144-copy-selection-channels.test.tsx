// Run: node scripts/tsx-test.mjs src/__tests__/tl2144-copy-selection-channels.test.tsx
// tl2144（tl2129 #2+#3）：复制 + 划选两通道补齐——逐面接线验收。
//
//   ① 划选通道：缺口面补 data-transcript-selectable marker（retention 的
//      pointerdown capture 在无 marker 处会 removeAllRanges 清选区——报告 #3
//      的机制根因），overlay 扫描根（.transcript__row[data-row-key]
//      [data-transcript-selectable]，TranscriptSelectionOverlay.tsx:55）逐行
//      扫到；浮动工具条/⌘C 规范化/右键复制经 MESSAGE_SELECTION_SELECTOR
//      增补类全量接线（含 transcript 外的群聊/对话链两面——它们无 retention
//      marker 需求，原生选区不被清，缺的只是工具条门）。
//   ② 复制钮通道：notice（正文+详情）/host 注入块（展开态）/压缩卡（展开态）/
//      群聊行/对话链行五面补 CopyButton；unapplied_steer（自带钮）与
//      decisionReceipt（结构化回执行）不重复挂；折叠态默认视图零改动。
//   ③ 破坏即红对偶：任一面 marker/selector 类/复制钮被移除 → 对应用例红
//      （每面独立断言即红）；另设负对照（非成员容器 gate 恒 null）钉住
//      selector 的门语义，防止 selector 膨胀成「全 DOM 都弹工具条」。
//   ④ 既有三面零回归（用户/assistant/思考体 marker）与逻辑行模型零改动 pin
//      （transcriptSelectableRows 只发 user/answer/reasoning——新缺口面走
//      native 单行划选 + 工具条通道，跨行 promote 不含它们是本件的设计边界，
//      有人无意扩逻辑行时本 pin 逼其显式改判）。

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

const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
await preloadLocale("zh");

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");

// 剪贴板 spy：CopyButton 的三层通道第一层（navigator.clipboard.writeText）。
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

// ── ① 划选 marker + overlay 扫描（transcript 内八面）───────────────────────
console.log("\ntl2144 ① 划选通道：marker + overlay 扫描根覆盖");

const { NoticeCard, SteerCard, HostProtocolNoticeCard, CompactionCard, PhaseCard } = await import("../components/TranscriptCards");
const { ExtensionCard } = await import("../components/ExtensionCard");
const { ToolCard } = await import("../components/ToolCard");

type NoticeItem = import("../lib/transcriptRows").NoticeItem;
type CompactionItem = import("../lib/transcriptRows").CompactionItem;
type ToolItem = Extract<import("../lib/useController").Item, { kind: "tool" }>;

const plainNotice = {
  kind: "notice", id: "n1", level: "info",
  text: "Error: ECONNRESET while talking to provider",
  detail: "at tls.wrapSocket (node:_tls_wrap:1539)\nretry budget exhausted",
  createdAt: 1_700_000_000_000,
} as NoticeItem;
const steerNotice = { kind: "notice", id: "n2", level: "info", text: "user guidance body", code: "unapplied_steer" } as NoticeItem;
const receiptNotice = {
  kind: "notice", id: "n3", level: "info", text: "receipt body",
  decisionReceipt: { kind: "ask", outcome: "answered" },
} as unknown as NoticeItem;
const compactionItem = {
  kind: "compaction", id: "c1", pending: false, trigger: "manual",
  messages: 3, summary: "compressed summary text\nsecond line",
} as CompactionItem;
const toolItem = {
  kind: "tool", id: "tool1", name: "read_file", args: "{}", readOnly: true, status: "done",
} as ToolItem;
const extensionItem = {
  kind: "extension", id: "x1", surfaceKey: "plug:surf", pluginId: "plug", surfaceId: "surf",
  card: { title: "Ext", text: "extension plain body" },
} as unknown as import("../lib/useController").ExtensionItem;

await act(async () => {
  root.render(
    <LocaleProvider>
      {/* overlay 扫描根容器：与 TranscriptSelectionOverlay.tsx:55 同一 query */}
      <div className="transcript" id="sizer">
        <div className="transcript__row" data-row-key="r-notice"><NoticeCard item={plainNotice} /></div>
        <div className="transcript__row" data-row-key="r-notice-steer"><NoticeCard item={steerNotice} /></div>
        <div className="transcript__row" data-row-key="r-notice-receipt"><NoticeCard item={receiptNotice} /></div>
        <div className="transcript__row" data-row-key="r-steer"><SteerCard id="s1" text="steer bubble body" /></div>
        <div className="transcript__row" data-row-key="r-steer-deferred"><SteerCard id="s2" text="deferred body" deferred /></div>
        <div className="transcript__row" data-row-key="r-host"><HostProtocolNoticeCard item={plainNotice} /></div>
        <div className="transcript__row" data-row-key="r-compaction"><CompactionCard item={compactionItem} /></div>
        <div className="transcript__row" data-row-key="r-phase"><PhaseCard id="p1" text="phase line" /></div>
        <div className="transcript__row" data-row-key="r-extension"><ExtensionCard item={extensionItem} /></div>
        <div className="transcript__row" data-row-key="r-tool"><ToolCard item={toolItem} /></div>
      </div>
    </LocaleProvider>,
  );
});
await flush();

const sizer = document.getElementById("sizer")!;
const rowOf = (key: string): HTMLElement => sizer.querySelector<HTMLElement>(`.transcript__row[data-row-key="${key}"]`)!;

// 折叠态面先展开（host/压缩卡/723 deferred 展开体的 marker 只在展开态挂——
// 折叠态默认视图零改动是验收边界）。
await act(async () => { (rowOf("r-host").querySelector<HTMLElement>(".host-protocol-bar")!).click(); });
await act(async () => { (rowOf("r-compaction").querySelector<HTMLElement>(".compaction__head")!).click(); });
await act(async () => { (rowOf("r-steer-deferred").querySelector<HTMLElement>(".steer-line__bubble--deferred")!).click(); });
await flush();

const overlayScan = (): string[] =>
  Array.from(sizer.querySelectorAll<HTMLElement>(".transcript__row[data-row-key] [data-transcript-selectable]"))
    .map((el) => el.closest<HTMLElement>(".transcript__row[data-row-key]")?.dataset.rowKey ?? "");

const scanKeys = () => new Set(overlayScan());
for (const key of ["r-notice", "r-notice-steer", "r-notice-receipt", "r-steer", "r-steer-deferred", "r-host", "r-compaction", "r-phase", "r-extension", "r-tool"]) {
  const row = rowOf(key);
  ok(row.querySelector("[data-transcript-selectable]") != null, `① ${key}: marker 存在`);
  ok(scanKeys().has(key), `① ${key}: overlay 扫描根扫到（TranscriptSelectionOverlay.tsx:55 同一 query）`);
}
// 逐面 marker 落点钉死（防止 marker 挂错层把按钮/头行卷进选区投影）。
ok(rowOf("r-notice").querySelector(".notice-line__text[data-transcript-selectable]") != null, "① notice marker 落在 .notice-line__text 可读区");
ok(rowOf("r-steer").querySelector(".steer-line__bubble[data-transcript-selectable]") != null, "① steer marker 落在 .steer-line__bubble 气泡");
ok(rowOf("r-steer-deferred").querySelector(".steer-line__expanded[data-transcript-selectable]") != null, "① 723 展开体 marker 落在 .steer-line__expanded");
ok(rowOf("r-host").querySelector("pre.host-protocol-bar__body[data-transcript-selectable]") != null, "① host marker 落在展开体 pre");
ok(rowOf("r-compaction").querySelector("pre.compaction__body[data-transcript-selectable]") != null, "① 压缩卡 marker 落在展开摘要 pre");
ok(rowOf("r-phase").querySelector(".phase[data-transcript-selectable]") != null, "① phase marker 落在 .phase 行");
ok(rowOf("r-extension").querySelector(".extension-card__body[data-transcript-selectable]") != null, "① 扩展卡 marker 落在正文");
ok(rowOf("r-tool").querySelector(".tool__body[data-transcript-selectable]") != null, "① 工具卡 marker 落在 .tool__body（头行 button 在 marker 外）");
// 折叠态零改动：host/压缩卡收起后行内无 marker（默认视图零回归的 DOM 面）。
// 收尾保持折叠态——③ 段的「折叠态无复制行」断言依赖该状态。
{
  await act(async () => { (rowOf("r-host").querySelector<HTMLElement>(".host-protocol-bar")!).click(); });
  await act(async () => { (rowOf("r-compaction").querySelector<HTMLElement>(".compaction__head")!).click(); });
  await flush();
  ok(rowOf("r-host").querySelector("[data-transcript-selectable]") == null, "① host 折叠态零 marker（默认视图零改动）");
  ok(rowOf("r-compaction").querySelector("[data-transcript-selectable]") == null, "① 压缩卡折叠态零 marker（默认视图零改动）");
}

// ── ② 工具条门：MESSAGE_SELECTION_SELECTOR 逐类 + 负对照 ───────────────────
console.log("\ntl2144 ② 工具条门：messageSelectionContextText 逐面接线 + 负对照");
{
  const { messageSelectionContextText } = await import("../lib/messageSelectionCopy");
  // 门断言复用主 dom（messageSelectionCopy 内部 instanceof Element 以全局
  // realm 判定——跨 realm 的第二 JSDOM 会让 elementFromEventTarget 恒 null，
  // 与生产环境「同一 window」不符）。挂载点放在 React root 之外的游离容器。
  const gdoc = dom.window.document;
  const gateHost = gdoc.createElement("div");
  gateHost.id = "gate-host";
  gdoc.body.appendChild(gateHost);
  const gateCase = (className: string, label: string): void => {
    gateHost.innerHTML = "";
    const holder = gdoc.createElement("div");
    holder.className = className;
    holder.textContent = "selectable face text";
    gateHost.appendChild(holder);
    const range = gdoc.createRange();
    range.selectNodeContents(holder);
    const selection = dom.window.getSelection()!;
    selection.removeAllRanges();
    selection.addRange(range);
    ok(messageSelectionContextText(gdoc, holder) != null, `② ${label}（.${className}）选区弹工具条门放行`);
  };
  // 新增七类。
  gateCase("compaction__body", "压缩卡展开摘要");
  gateCase("phase", "phase 行");
  gateCase("extension-card__body", "扩展卡正文");
  gateCase("tool__body", "工具卡正文");
  gateCase("channel-chat__bubble", "群聊气泡");
  gateCase("channel-chat__dispatchbody", "群聊派活卡正文");
  gateCase("collab-chat-view__bubble", "对话链回放气泡");
  // 既有八类零回归（tl1609 面不动）。
  gateCase("msg__body", "用户/assistant 消息体（既有）");
  gateCase("reasoning__body", "思考体（既有）");
  gateCase("notice-line__text", "notice 可读区（既有）");
  gateCase("steer-line__bubble", "steer 气泡（既有）");
  gateCase("steer-line__expanded", "steer 展开体（既有）");
  gateCase("im-source-card__text", "跨会话卡正文（既有）");
  gateCase("completion-report", "完成报告卡（既有）");
  gateCase("host-protocol-bar__body", "host 展开体（既有）");
  // 破坏即红负对照：非成员容器恒 null——钉住 selector 的门语义。
  gateHost.innerHTML = "";
  const outsider = gdoc.createElement("div");
  outsider.className = "channel-chat__rowmeta";
  outsider.textContent = "chrome text not selectable";
  gateHost.appendChild(outsider);
  const range = gdoc.createRange();
  range.selectNodeContents(outsider);
  const selection = dom.window.getSelection()!;
  selection.removeAllRanges();
  selection.addRange(range);
  eq(messageSelectionContextText(gdoc, outsider), null, "② 负对照：非 selector 成员的容器不弹工具条（门语义钉住）");
  gateHost.remove();
  dom.window.getSelection()?.removeAllRanges();
}

// ── ③ 复制钮五面：分支门 + 折叠态零改动 + payload 实测 ─────────────────────
console.log("\ntl2144 ③ 复制钮通道：五面接线 + 分支门 + payload");
{
  // 3a 一般 notice：正文+详情一并进剪贴板（报告场景：错误详情贴出去）。
  const copyBtn = rowOf("r-notice").querySelector<HTMLElement>(".notice-line__meta .notice-line__copy");
  ok(copyBtn != null, "③ 一般 notice：复制钮在卡下 meta 行（notice-line__meta）");
  ok(rowOf("r-notice").querySelector(".notice-line__meta .msg-meta__time") != null, "③ 一般 notice：时间戳与复制钮同行（tl1639 同构）");
  clipboardWrites.length = 0;
  await act(async () => { copyBtn!.click(); });
  await flush();
  eq(clipboardWrites.length, 1, "③ notice 复制钮点击写剪贴板一次");
  eq(clipboardWrites[0], "Error: ECONNRESET while talking to provider\nat tls.wrapSocket (node:_tls_wrap:1539)\nretry budget exhausted", "③ notice payload=正文+详情原文（错误详情一并进剪贴板）");

  // 3b 分支门：unapplied_steer（自带钮）与 decisionReceipt（结构化回执行）不重复挂。
  ok(rowOf("r-notice-steer").querySelector(".notice-line__copy") == null, "③ unapplied_steer 不重复挂钮（SteerGuidanceBody 自带）");
  ok(rowOf("r-notice-steer").querySelector(".notice-line__meta") == null, "③ unapplied_steer 时间戳保持 notice-line__time 单元素原形态");
  ok(rowOf("r-notice-receipt").querySelector(".notice-line__copy") == null, "③ decisionReceipt 结构化回执行不挂钮");

  // 3c host 注入块：折叠态无钮（默认视图零改动），展开态有钮且 payload=全文。
  ok(rowOf("r-host").querySelector(".host-protocol-bar__meta") == null, "③ host 折叠态无复制行（默认视图零改动）");
  await act(async () => { (rowOf("r-host").querySelector<HTMLElement>(".host-protocol-bar")!).click(); });
  await flush();
  const hostCopy = rowOf("r-host").querySelector<HTMLElement>(".host-protocol-bar__meta .host-protocol-bar__copy");
  ok(hostCopy != null, "③ host 展开态复制钮出现");
  clipboardWrites.length = 0;
  await act(async () => { hostCopy!.click(); });
  await flush();
  eq(clipboardWrites[0], plainNotice.text, "③ host payload=注入块全文（hostProtocolNoticeBody 产物）");
  await act(async () => { (rowOf("r-host").querySelector<HTMLElement>(".host-protocol-bar")!).click(); });
  await flush();

  // 3d 压缩卡：折叠态无钮，展开态有钮且 payload=摘要原文。
  ok(rowOf("r-compaction").querySelector(".compaction__copyrow") == null, "③ 压缩卡折叠态无复制行（默认视图零改动）");
  await act(async () => { (rowOf("r-compaction").querySelector<HTMLElement>(".compaction__head")!).click(); });
  await flush();
  const compCopy = rowOf("r-compaction").querySelector<HTMLElement>(".compaction__copyrow .compaction__copy");
  ok(compCopy != null, "③ 压缩卡展开态复制钮出现");
  clipboardWrites.length = 0;
  await act(async () => { compCopy!.click(); });
  await flush();
  eq(clipboardWrites[0], compactionItem.summary, "③ 压缩卡 payload=摘要原文");
}

// ── ④ 群聊行 / 对话链回放行复制钮 ──────────────────────────────────────────
console.log("\ntl2144 ④ 群聊/对话链复制钮 + 划选门");
{
  const { ChannelMessageStream } = await import("../components/ChannelMessageStream");
  const { HUMAN_LOCAL } = await import("../components/ChannelChatPanel");
  type CollabChannelMessageView = import("../lib/bridge").CollabChannelMessageView;
  type CollabChannelMemberView = import("../lib/bridge").CollabChannelMemberView;
  const memberDetails: CollabChannelMemberView[] = [
    { contact: HUMAN_LOCAL, type: "human", joinedAt: 1 },
    { contact: "sc_dev", type: "session", joinedAt: 2 },
  ];
  const messages: CollabChannelMessageView[] = [
    { id: "m1", sender: "sc_dev", body: "group chat body text", at: 1_700_000_000_000, fanout: [] },
    { id: "m2", sender: HUMAN_LOCAL, body: "own message body", at: 1_700_000_050_000, fanout: [], cancelledAt: 1_700_000_060_000 },
  ];
  const chatRow = document.createElement("div");
  chatRow.id = "chat-mount";
  rootEl.appendChild(chatRow);
  const chatRoot = createRoot(chatRow);
  await act(async () => {
    chatRoot.render(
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
  const rows = Array.from(chatRow.querySelectorAll<HTMLElement>(".channel-chat__row"));
  eq(rows.length, 1, "④ 群聊：撤回墓碑行不渲染 .channel-chat__row（墓碑行零改动）");
  const metaCopy = rows[0].querySelector<HTMLElement>(".channel-chat__rowmeta .channel-chat__copy");
  ok(metaCopy != null, "④ 群聊：复制钮在行 meta 尾");
  clipboardWrites.length = 0;
  await act(async () => { metaCopy!.click(); });
  await flush();
  eq(clipboardWrites[0], "group chat body text", "④ 群聊 payload=body 原文（含 @ 提及/附件引用便于重发）");
  await act(async () => { chatRoot.unmount(); });
}

// 对话链回放（CollabChatView 全挂载，读口 stub 同 collab-chat-view.test.tsx）。
{
  const calls: { name: string; args: unknown[] }[] = [];
  const pairs = [
    { pairId: "sc_a\u0000sc_b", a: "sc_a", b: "sc_b", count: 1, firstAt: 1_700_000_000_000, lastAt: 1_700_000_100_000, preview: "ack, slice committed" },
  ];
  const replayEntries = [
    { id: "r1", from: "sc_a", to: "sc_b", at: 1_700_000_000_000, threadId: "r1", bucket: "mention", preview: "dispatch the slice", body: "dispatch the slice, then verify the committed state end to end", delivered: true, read: true },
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
  const chatRow = document.createElement("div");
  chatRow.id = "collab-mount";
  rootEl.appendChild(chatRow);
  const collabRoot = createRoot(chatRow);
  await act(async () => {
    collabRoot.render(<LocaleProvider><CollabChatView /></LocaleProvider>);
  });
  await flush();
  const tabs = Array.from(chatRow.querySelectorAll<HTMLButtonElement>(".collab-chat-view__tab"));
  await act(async () => { tabs.find((b) => b.textContent === "Direct chains")!.click(); });
  await flush();
  await act(async () => { (chatRow.querySelector<HTMLElement>(".collab-chat-view__diritem")!).click(); });
  await flush();
  const msg = chatRow.querySelector<HTMLElement>(".collab-chat-view__msg");
  ok(msg != null, "④ 对话链：回放行渲染");
  const replayCopy = msg!.querySelector<HTMLElement>(".collab-chat-view__msgmeta .collab-chat-view__copy");
  ok(replayCopy != null, "④ 对话链：复制钮在消息 meta 尾");
  clipboardWrites.length = 0;
  await act(async () => { replayCopy!.click(); });
  await flush();
  eq(clipboardWrites[0], "dispatch the slice, then verify the committed state end to end", "④ 对话链 payload=全文 body（tl2147 指针升级随件——wire 有 body 时剪贴板得全文；无 body 旧 backend 回落 preview 两形态兼容同 tl2147 读口契约）");
  // 右键跳转菜单零回归（本件改动面限定复制/划选，勿动回放/菜单逻辑）。
  await act(async () => {
    msg!.querySelector<HTMLElement>(".collab-chat-view__bubble")!.dispatchEvent(
      new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 20, clientY: 20 }),
    );
  });
  await flush();
  const ctxButtons = document.querySelectorAll(".collab-chat-view__ctx button");
  eq(ctxButtons.length, 2, "④ 对话链右键跳转菜单零回归（仍只两项，portal 挂 document.body）");
  await act(async () => { collabRoot.unmount(); });
}

// ── ⑤ 既有三面零回归 + 逻辑行模型零改动 pin ────────────────────────────────
console.log("\ntl2144 ⑤ 零回归 pin：既有三面 marker + 逻辑行模型只发三 kind");
{
  const { readFileSync } = await import("node:fs");
  const { dirname, resolve } = await import("node:path");
  const { fileURLToPath } = await import("node:url");
  const testDir = dirname(fileURLToPath(import.meta.url));
  const read = (p: string): string => readFileSync(resolve(testDir, "..", p), "utf8");
  const messageSource = read("components/Message.tsx");
  eq((messageSource.match(/data-transcript-selectable="message"/g) ?? []).length, 2, "⑤ 用户/assistant 消息体两处 marker 原样（零回归）");
  ok(read("components/InlineAssistantReasoning.tsx").includes('data-transcript-selectable="reasoning"'), "⑤ 内联思考体 marker 原样");
  ok(read("components/AssistantReasoningPanel.tsx").includes('data-transcript-selectable="reasoning"'), "⑤ 思考面板 marker 原样");

  // 逻辑行模型零改动：transcriptSelectableRows 只发 user/answer/reasoning——
  // 新缺口面走 native 划选 + 工具条通道是本件设计边界（见文件头注）。
  const { transcriptSelectableRows } = await import("../lib/transcriptSelectionText");
  type TranscriptRow = import("../lib/transcriptRows").TranscriptRow;
  const mixedRows = [
    { kind: "user", key: "u:1", item: { kind: "user", id: "i1", text: "hello" }, turn: 1 },
    { kind: "answer", key: "a:1", item: { kind: "assistant", id: "i2", text: "**answer**" } },
    { kind: "notice", key: "n:1", item: plainNotice },
    { kind: "tool", key: "t:1", item: toolItem },
    { kind: "compaction", key: "c:1", item: compactionItem },
    { kind: "phase", key: "p:1", item: { kind: "phase", id: "p1", text: "phase" } },
    { kind: "extension", key: "x:1", item: extensionItem },
  ] as unknown as readonly TranscriptRow[];
  const selectable = transcriptSelectableRows(mixedRows);
  eq(selectable.map((row) => row.rowKey).join(","), "u:1,a:1", "⑤ 逻辑行模型零改动：notice/tool/compaction/phase/extension 不发逻辑行（native 划选兜底）");
}

await act(async () => { root.unmount(); });
console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
