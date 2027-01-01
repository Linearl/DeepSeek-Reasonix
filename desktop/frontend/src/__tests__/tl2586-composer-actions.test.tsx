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
      assert.equal(send().textContent, label);
      assert.equal(send().getAttribute("aria-label"), label);
      assert(!send().disabled);
      await act(async () => { send().focus(); await tick(); });
      assert.equal(document.activeElement, send());
      assert.match(document.querySelector(".tooltip")?.textContent ?? "", /Enter/);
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
  assert.equal(send().textContent, "等待停止");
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
  assert.equal(send().textContent, "等待停止");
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

test("the same draft queues once per turn with a single receipt bubble", async t => {
  let turn = "A";
  const events: string[] = [];
  const view = await mount(t, {
    running: true, turnId: turn, onQueueGuidanceBubble: (_, id) => { events.push(`bubble:${id}`); },
  }, {
    ListTabs: async () => [{ id: "tab-a", turnId: turn }],
    EnqueueInboxSteer: async () => { events.push("unbound"); },
    EnqueueInboxSteerForTurn: async (tab: string, id: string, text: string) => {
      events.push(`queue:${tab}:${id}:${text}`);
      return { itemId: id };
    },
  });
  for (turn of ["A", "A", "B"]) {
    await view.rerender({ turnId: turn });
    await type("same");
    await submitDraft();
  }
  assert.deepEqual(events, ["queue:tab-a:A:same", "bubble:A", "queue:tab-a:B:same", "bubble:B"]);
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

test("scaled labels retain intrinsic width and a keyboard focus ring on narrow toolbars", () => {
  const css = readFileSync(new URL("../styles.css", import.meta.url), "utf8");
  const action = /\.composer-submit-trigger \.composer__btn--send \{([^}]*)\}/.exec(css)?.[1] ?? "";
  assert.match(action, /width: auto;/);
  assert.match(action, /font-size: var\(--font-control-small\);/);
  assert.match(css, /\.composer-submit-trigger \.composer__btn--send:focus-visible \{[^}]*var\(--focus-ring\)/);
  assert.match(css, /@container \(max-width: 520px\) \{[^}]*\.composer-meta__params \{[^}]*flex-wrap: wrap;/);
});
