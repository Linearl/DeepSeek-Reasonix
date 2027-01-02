import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test, type TestContext } from "node:test";
import { act } from "react";
import { installBridgeApp, installDom, renderComposer } from "./composerInboxHarness";
import { loadPersistedComposerDraft } from "../lib/composerDraftPersistence";
import { preloadDetectedLocale } from "../lib/i18n";
import { resetInboxDedup } from "../lib/inboxDedup";
import { saveCustomShortcut } from "../lib/keyboardShortcuts";
import { followupSessionKey, pendingFollowups, type InboxTarget } from "../lib/pendingFollowup";
import { runtimeStateStore, type RuntimeState } from "../lib/runtimeStateStore";
import "../lib/inboxGuidanceSubmit";

const tick = () => new Promise<void>(resolve => setTimeout(resolve, 0));
const input = () => document.querySelector<HTMLTextAreaElement>("textarea.composer__input:not([aria-hidden=true])")!;
const send = () => document.querySelector<HTMLButtonElement>(".composer__btn--send")!;
const stop = () => document.querySelector<HTMLButtonElement>(".composer__btn--stop")!;
const status = () => document.querySelector(".composer-submit-status[role=status]")?.textContent ?? "";
const session = followupSessionKey("session-a");
let revision = 0;

async function project(phase: RuntimeState["phase"], turnStatus: string, unknown = false) {
  await act(async () => {
    runtimeStateStore.commit({ epoch: "test", revision: ++revision, topics: [], sessions: [{
      tabId: "tab-a", scope: "project", workspaceRoot: "/repo", topicId: "topic", sessionPath: "session-a",
      sessionGeneration: 1, open: true, remote: false, freshness: unknown ? "unknown" : "synced",
      state: { schemaVersion: 1, runtimeEpoch: "test", revision, phase, running: phase !== "idle",
        turnId: phase === "idle" ? "" : "A", turnStatus, turnEventSeq: revision, pendingPrompt: false,
        cancelRequested: false, cancellable: phase === "executing", backgroundJobs: 0, activity: "" },
    }] });
    runtimeStateStore.flush();
  });
}

async function mount(t: TestContext, props: Parameters<typeof renderComposer>[0], methods: Record<string, unknown> = {}, lang = "zh-CN") {
  const dom = installDom(lang);
  resetInboxDedup();
  installBridgeApp(methods);
  await preloadDetectedLocale();
  await project("idle", "");
  const view = await renderComposer(props);
  t.after(async () => {
    await act(async () => view.root.unmount());
    const pending = pendingFollowups.get(session);
    if (pending) pendingFollowups.clear(session, pending);
    dom.window.close();
  });
  return view;
}

async function type(value: string) {
  await act(async () => {
    const ta = input();
    ta.focus();
    Object.getOwnPropertyDescriptor(window.HTMLTextAreaElement.prototype, "value")!.set!.call(ta, value);
    ta.dispatchEvent(new window.InputEvent("input", { bubbles: true, data: value, inputType: "insertText" }));
    ta.dispatchEvent(new window.KeyboardEvent("keyup", { bubbles: true, key: "x" }));
    await tick();
  });
  assert.equal(input().value, value);
}

async function enter(options: KeyboardEventInit = {}) {
  await act(async () => {
    input().dispatchEvent(new window.KeyboardEvent("keydown", { bubbles: true, cancelable: true, key: "Enter", ...options }));
    await tick();
  });
}

async function click(button: HTMLButtonElement) {
  await act(async () => { button.click(); await tick(); });
}

async function submitDraft() {
  await click(send());
  // The inbox module loads asynchronously, sometimes beyond the first timer tick.
  const limit = performance.now() + 2000;
  while (send().getAttribute("aria-busy") === "true" && performance.now() < limit) await act(tick);
  assert.equal(send().getAttribute("aria-busy"), "false");
}

for (const [language, direct, queue, lookup] of [
  ["zh-CN", "发送", "加入队列", "查回执"],
  ["zh-TW", "傳送", "加入佇列", "查回執"],
  ["en-US", "Send", "Add to queue", "Check send result"],
]) {
  test(`${language} labels survive typing and focus, including a lost finishing receipt`, async t => {
    const posts: string[] = [];
    const view = await mount(t, {}, {
      CaptureInboxTarget: async () => ({ tabId: "tab-a", sessionPath: "session-a" }),
      EnqueueInboxFollowupForTarget: async (target: InboxTarget, value: string) => {
        posts.push(`${target.sessionPath}:${value}`);
        throw new Error("lost reply");
      },
      LookupInboxFollowupForTarget: async () => { throw new Error("still unknown"); },
    }, language);
    const check = async (label: string) => {
      // tl2586-r1：按钮纯图标——文案不再铺在按钮文本节点上，读屏名与悬浮卡片承载。
      assert.equal(send().textContent, "");
      assert.equal(send().getAttribute("aria-label"), label);
      assert(send().querySelector("svg"), "icon-only button keeps an icon in every state");
      assert(!send().disabled);
      await act(async () => { send().focus(); await tick(); });
      assert.equal(document.activeElement, send());
      const card = document.querySelector(".tooltip")?.textContent ?? "";
      assert.match(card, /Enter/);
      assert.ok(card.includes(label), "hover card names the current action");
    };
    assert(send().disabled);
    await type("same draft");
    await check(direct);
    await view.rerender({ running: true, turnId: "A", turnRuntimeState: "queued_followup", submitDisabled: true });
    await check(queue);
    await project("finishing", "completed");
    await submitDraft();
    assert.deepEqual(posts, ["session-a:same draft"]);
    await check(lookup);
    assert.equal(input().value, "same draft");
  });
}

test("a stop blocks both submit routes, keeps the draft across sessions and remount, then waits for explicit send", async t => {
  const events: string[] = [];
  const props = {
    onSend: (value: string, _submit?: string, tab?: string) => { events.push(`send:${tab}:${value}`); },
    onCancel: async (_ids?: string[], id?: string) => { events.push(`stop:${id}`); return { discardedItemIds: [] }; },
  };
  const view = await mount(t, props, {
    EnqueueInboxFollowup: async () => { events.push("queue"); return { itemId: "wrong" }; },
  });
  await type("保留草稿");
  await project("executing", "in_progress");
  await view.rerender({ running: true, turnId: "A", turnRuntimeState: "running", lastTurnDoneAt: 0 });
  assert.equal(stop().getAttribute("aria-label"), "停止（Esc）");
  await click(stop());
  await enter();
  await click(send());
  assert.deepEqual(events, ["stop:A"]);
  assert(send().disabled && !input().disabled);
  assert.equal(send().getAttribute("aria-label"), "等待停止");
  assert(send().querySelector("svg"), "waiting state keeps the icon on the button");
  assert.match(status(), /本轮.*停止.*草稿.*不会自动/);
  await view.rerender({ stopLevel: 3, turnRuntimeState: "stopping" });
  assert.equal(send().getAttribute("aria-label"), "等待确认");
  assert.match(status(), /本轮.*待确认/);
  await view.rerender({ sessionKey: "session-b", inboxSessionPath: "session-b", tabId: "tab-b",
    running: false, turnId: undefined, stopLevel: 0, turnRuntimeState: "idle" });
  assert.equal(status(), "");
  assert.equal(input().value, "");
  assert.equal(loadPersistedComposerDraft("session-a")?.text, "保留草稿");
  await type("B");
  await view.rerender({ sessionKey: "session-a", inboxSessionPath: "session-a", tabId: "tab-a",
    running: true, turnId: "A", stopLevel: 3, turnRuntimeState: "stopping" });
  assert.equal(input().value, "保留草稿");
  await act(async () => view.root.unmount());
  Object.assign(view, await renderComposer({ ...props, running: true, turnId: "A", stopLevel: 3 }));
  assert.equal(input().value, "保留草稿");
  await project("idle", "interrupted", true);
  await view.rerender({ running: false, turnId: undefined, stopLevel: 0, turnRuntimeState: "unknown" });
  assert(send().disabled);
  assert.match(status(), /待确认/);
  assert.doesNotMatch(status(), /已中断/);
  await project("idle", "interrupted");
  await view.rerender({ turnRuntimeState: "idle" });
  assert.match(status(), /上一轮已中断.*手动/);
  assert.deepEqual(events, ["stop:A"]);
  await enter({ isComposing: true });
  assert.deepEqual(events, ["stop:A"]);
  await enter();
  assert.deepEqual(events, ["stop:A", "send:tab-a:保留草稿"]);
  await view.rerender({ running: true, turnId: "B", turnRuntimeState: "running", lastTurnDoneAt: 42 });
  assert.equal(status(), "");
  assert.equal(input().value, "");
});

test("a late A stop must not restore into B or release B's stop", async t => {
  const requests: (string | undefined)[] = [];
  const release: (() => void)[] = [];
  const view = await mount(t, { running: true, turnId: "A", lastTurnDoneAt: 0,
    onCancel: (_, id) => new Promise(resolve => {
      requests.push(id);
      release.push(() => resolve({ discardedItemIds: [], restoredText: `withdrawn ${id}` }));
    }),
  });
  await click(stop());
  await view.rerender({ turnId: "B", lastTurnDoneAt: 11 });
  await type("new draft");
  await click(stop());
  await act(async () => { release[0](); await tick(); });
  assert.deepEqual(requests, ["A", "B"]);
  assert(stop().disabled);
  assert.equal(input().value, "new draft");
  await act(async () => { release[1](); await tick(); });
  assert.equal(input().value, "withdrawn B\nnew draft");
});

test("a resumed turn invalidates the previous stop before another click", async t => {
  let release!: () => void;
  const view = await mount(t, { running: true, turnId: "same", lastTurnDoneAt: 1,
    onCancel: () => new Promise(resolve => {
      release = () => resolve({ discardedItemIds: [], restoredText: "old text" });
    }),
  });
  await click(stop());
  await view.rerender({ lastTurnDoneAt: 2 });
  assert(!stop().disabled);
  await type("new draft");
  await act(async () => { release(); await tick(); });
  assert.equal(input().value, "new draft");
  assert.equal(status(), "");
});

test("a reused tab and turn number cannot carry a stop press into another session", async t => {
  const events: string[] = [];
  const view = await mount(t, { running: true, turnId: "same",
    onCancel: async (_, id) => { events.push(`A:${id}`); return { discardedItemIds: [] }; },
  });
  const old = stop();
  await view.rerender({ inboxSessionPath: "session-b",
    onCancel: async (_, id) => { events.push(`B:${id}`); return { discardedItemIds: [] }; },
  });
  await click(old);
  await act(async () => {
    input().dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", repeat: true, bubbles: true }));
  });
  assert.deepEqual(events, []);
  await act(async () => {
    input().dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  assert.deepEqual(events, ["B:same"]);
});

test("the same topic draft in a different tab does not inherit an old withdrawal", async t => {
  let release!: () => void;
  const view = await mount(t, { running: true, turnId: "A",
    onCancel: () => new Promise(resolve => {
      release = () => resolve({ discardedItemIds: [], restoredText: "old tab" });
    }),
  });
  await click(stop());
  await view.rerender({ tabId: "tab-b", turnId: "B" });
  await type("current tab");
  assert(!send().disabled);
  await view.rerender({ tabId: "tab-a", turnId: "A" });
  assert(send().disabled && stop().disabled, "the original stop is still in flight");
  assert.equal(send().getAttribute("aria-label"), "等待停止");
  await view.rerender({ tabId: "tab-b", turnId: "B" });
  await act(async () => { release(); await tick(); });
  assert.equal(input().value, "current tab");
});

test("receipt lookup uses the captured request only, even on double click or held Enter", async t => {
  const events: string[] = [];
  const target: InboxTarget = { tabId: "tab-a", sessionPath: "session-a", generation: 2, selection: 0, remote: false };
  let key = "";
  let release!: () => void;
  await mount(t, { onSend: () => { events.push("sent"); } }, {
    CaptureInboxTarget: async () => target,
    EnqueueInboxFollowupForTarget: async (owner: InboxTarget, _display: string, _text: string, _items: unknown[], id: string) => {
      events.push(`post:${owner.sessionPath}`);
      key = id;
      throw new Error("lost reply");
    },
    LookupInboxFollowupForTarget: async (owner: InboxTarget, id: string) => {
      events.push(`lookup:${owner.sessionPath}:${id === key}`);
      await new Promise<void>(resolve => { release = resolve; });
      return { itemId: "original", disposition: "idempotent_hit", paused: false, position: 0 };
    },
  });
  await project("finishing", "completed");
  await type("original");
  await submitDraft();
  await project("idle", "completed");
  await type("edited");
  const lookup = send();
  await click(lookup);
  await click(lookup);
  await enter();
  assert.deepEqual(events, ["post:session-a", "lookup:session-a:true"]);
  await act(async () => { release(); await tick(); });
  assert(!pendingFollowups.get(session));
  await click(lookup);
  await enter({ repeat: true });
  assert.equal(input().value, "edited");
  assert.deepEqual(events, ["post:session-a", "lookup:session-a:true"]);
  await click(send());
  assert.deepEqual(events, ["post:session-a", "lookup:session-a:true", "sent"]);
});

test("the same draft queues once per turn; tl2679 lands rows on the shelf instead of a receipt bubble", async t => {
  let turn = "A";
  const events: string[] = [];
  let queued = 0;
  const view = await mount(t, {
    running: true, turnId: turn, onQueueGuidanceBubble: (_, id) => { events.push(`bubble:${id}`); },
  }, {
    ListTabs: async () => [{ id: "tab-a", turnId: turn }],
    EnqueueInboxFollowup: async () => {
      queued += 1;
      events.push(`queue:${queued}`);
      return { itemId: `item-${queued}` };
    },
    EnqueueInboxSteer: async () => { events.push("unbound"); return { itemId: "unbound" }; },
    EnqueueInboxSteerForTurn: async () => { events.push("unbound-turn"); return { itemId: "unbound-turn" }; },
  });
  for (turn of ["A", "A", "B"]) {
    await view.rerender({ turnId: turn });
    await type("same");
    await submitDraft();
  }
  // tl2679 方案A（用户 20270102 17:35 拍板）：busy「加入队列」= durable
  // followup 真排队——零 steer 递交、零 receipt bubble（气泡面只留给「插入
  // 当前轮」与行级 steer）；同轮同文短窗去重恰好入队一次（「每轮一次」由
  // stopKey 随轮变承载 fp），换轮同文按新一轮再入队一次。
  assert.deepEqual(events.filter(e => e.startsWith("queue:")), ["queue:1", "queue:2"], "queues once per turn");
  assert.deepEqual(events.filter(e => e.startsWith("bubble:")), [], "no receipt bubble on queue rows (tl2679: rows stay on the shelf)");
  assert.deepEqual(events.filter(e => e.startsWith("unbound")), [], "never steers the active turn");
});

test("a missing lookup binding cannot turn an uncertain post into a retry", async t => {
  const events: string[] = [];
  await mount(t, { onSend: () => { events.push("send"); } }, {
    EnqueueInboxFollowup: async () => { events.push("post"); throw new Error("unknown"); },
  });
  await project("finishing", "completed");
  await type("still here");
  await submitDraft();
  await project("idle", "completed");
  assert(send().disabled);
  assert.match(status(), /无法查回执/);
  await enter();
  await click(send());
  assert.deepEqual(events, ["post"]);
  assert.equal(input().value, "still here");
});

test("a configured chord is announced and IME confirmation still does not send", async t => {
  const sent: string[] = [];
  await mount(t, { onSend: value => { sent.push(value); } });
  await act(async () => saveCustomShortcut("composer.send", { key: "Enter", ctrl: true }));
  try {
    await type("中文");
    assert.match(send().getAttribute("aria-description") ?? "", /发送.*Ctrl\+Enter/);
    await enter();
    await enter({ ctrlKey: true, isComposing: true });
    assert.deepEqual(sent, []);
    await enter({ ctrlKey: true });
    assert.deepEqual(sent, ["中文"]);
  } finally {
    await act(async () => saveCustomShortcut("composer.send", null));
  }
});

test("a turn switch while a withdrawn item is being read cannot change the new draft", async t => {
  const events: string[] = [];
  let release!: () => void;
  const view = await mount(t, { running: true, turnId: "A", onCancel: async (ids, id) => {
    events.push(`stop:${id}:${ids?.join()}`);
    return { discardedItemIds: ["withdrawn"] };
  } }, {
    InboxSnapshot: async () => ({ revision: 1, paused: false, recovered: false, itemsCount: 1,
      items: [{ id: "withdrawn", intent: "followup", state: "queued", preview: "preview", source: "desktop", position: 1 }] }),
    ReadInboxItem: async (tab: string, id: string) => {
      events.push(`read:${tab}:${id}`);
      await new Promise<void>(resolve => { release = resolve; });
      return { displayText: "full old item" };
    },
  });
  await act(async () => { await import("../components/ComposerGuidanceShelf"); });
  assert(document.querySelector(".composer-guidance-item"), "queued row is visible before stopping");
  await click(stop());
  assert.deepEqual(events, ["stop:A:withdrawn", "read:tab-a:withdrawn"]);
  await view.rerender({ turnId: "B" });
  await type("new");
  await act(async () => { release(); await tick(); });
  assert.equal(input().value, "new");
});

test("tl2586-r1: the send button is an icon-only fixed square; labels live in the hover card", () => {
  const css = readFileSync(new URL("../styles.css", import.meta.url), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  // 1259 装机打回：r0 的 width:auto + nowrap 让六态文案铺在按钮上、按钮随文案
  // 伸缩（「加入队列/等待确认」最长，en+300px+xxlarge 另有 tl2587 在案裁切）。
  // jsdom 无布局，行为断言的等价物 = CSS 契约钉：宽高逐态一致由「这些声明在
  // 位」承载，任何一条被回删即红。
  const action = /\.composer-toolbar-send \.composer-submit-trigger \.composer__btn--send \{([^}]*)\}/.exec(css)?.[1] ?? "";
  assert.match(action, /width: var\(--button-small-height\);/);
  assert.match(action, /height: var\(--button-small-height\);/);
  assert.match(action, /min-width: var\(--button-small-height\);/);
  // 物理上限回归护栏（同 tl1847 停止钮 72px 的做法）。
  assert.match(action, /max-width: var\(--button-small-height\);/);
  assert.doesNotMatch(action, /width: auto/);
  // 破坏即红对偶①：文案塞回按钮文本节点即红（JSX 文本节点形态 = 行首缩进或
  // 紧跟 ">"；aria-label={submitLabel} 属性形态前导是 "="，不误伤）。
  const tsx = readFileSync(new URL("../components/Composer.tsx", import.meta.url), "utf8");
  const buttonJsx = /composer__btn--send[\s\S]*?<\/button>/.exec(tsx)?.[0] ?? "";
  assert.ok(buttonJsx, "send button JSX found");
  assert.ok(!/(^|[\n>])\s*\{submitLabel\}/.test(buttonJsx), "no label text node on the icon-only button");
  // 六态图标映射钉（idle/queue/receipt/waiting 四态另有行为断言）：
  // 引导保存 Check、等待 Clock 两个分支不得回退成「无图标纯文字」形态。
  assert.match(buttonJsx, /guidanceCompose \? <Check size=\{16\} \/>/);
  assert.match(buttonJsx, /receipt \? <Search size=\{16\} \/>/);
  assert.match(buttonJsx, /waiting \? <Clock size=\{16\} \/>/);
  assert.match(buttonJsx, /running \? <CornerDownRight size=\{16\} \/>/);
  assert.match(buttonJsx, /: <ArrowUp size=\{16\} \/>/);
  // 破坏即红对偶②：窄容器隐藏图标的旧规则不得回归（纯图标钮藏图标=空按钮）。
  assert.doesNotMatch(css, /\.composer-submit-trigger \.composer__btn--send > svg \{ display: none/);
  // 键盘聚焦 ring 保留（可访问性不回退）。
  assert.match(css, /\.composer-toolbar-send \.composer-submit-trigger \.composer__btn--send:focus-visible \{[^}]*var\(--focus-ring\)/);
  // 悬浮卡片两行载体在位（主行动作 + 状态说明第二行）。
  assert.match(css, /\.composer-submit-tip \{[^}]*flex-direction: column;/);
  assert.match(css, /\.composer-submit-tip__note \{[^}]*var\(--fg-dim\)/);
  assert.match(css, /@container \(max-width: 520px\) \{[^}]*\.composer-meta__params \{[^}]*flex-wrap: wrap;/);
});
