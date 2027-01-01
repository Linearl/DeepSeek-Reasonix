import assert from "node:assert/strict";
import { test } from "node:test";
import { managementDom } from "../test-support/managementDom";
import type { TaskCardReceipt } from "../lib/heartbeatReceipt";
import type { HeartbeatDetail, HeartbeatTarget } from "../custom/features/heartbeat/heartbeat.bridge";
import type { HeartbeatTask } from "../custom/features/heartbeat/heartbeat.types";

const dom = managementDom();
const { act, StrictMode } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { HeartbeatReceiptScope, HeartbeatReceiptRow } = await import("../components/HeartbeatReceiptScope");
const { useAutomationDraftStore: store } = await import("../store/automationDrafts");
const { onHeartbeatTaskSaved } = await import("../custom/features/heartbeat/heartbeat.bridge");
await import("../custom/features/heartbeat/HeartbeatReceiptCard");
await import("../custom/features/heartbeat/HeartbeatTaskDialog");

const tasks: HeartbeatTask[] = Array.from({ length: 100 }, (_, i) => ({
  id: "same-" + i, createdAt: 1000 + i, title: "weekly", prompt: "private-" + i,
  interval: i === 43 ? "1h" : "2h", enabled: i !== 43, topicId: "topic-" + i,
}));
const a = tasks[43], b = tasks[44];
const target = (task: HeartbeatTask) => ({ id: task.id, createdAt: task.createdAt! });
const card = (task: HeartbeatTask): TaskCardReceipt => ({
  callId: "call-" + task.id, taskId: task.id, createdAt: task.createdAt!, revision: 1,
  title: task.title, enabled: task.enabled, interval: task.interval, action: "created",
});
const receipts = [card(a), card(b)];
let revision = 1;
const view = (task: HeartbeatTask): HeartbeatDetail => ({ task: { ...task }, etag: "v" + revision, revision, readOnly: false });
const reads: HeartbeatTarget[] = [];
type Update = Pick<HeartbeatDetail, "revision" | "etag"> & { target: HeartbeatTarget; changes: Partial<HeartbeatTask> };
const writes: Update[] = [];
const saved: HeartbeatTask[] = [];
const unsubscribe = onHeartbeatTaskSaved((task) => saved.push(task));
const unrelated: string[] = [];
const forbid = (name: string) => async () => { unrelated.push(name); throw new Error(name); };
let managerOpen = false;
let listReads = 0;
const workspaces = deferred<never[]>();
const find = (ref: HeartbeatTarget) => {
  const task = tasks.find((item) => item.id === ref.id && item.createdAt === ref.createdAt);
  if (!task) throw new Error("heartbeat task missing or replaced");
  return task;
};
const read = async (ref: HeartbeatTarget) => view(find(ref));
let onRead = read;
let beforeWrite: (() => Promise<void>) | undefined;
let settings = 0;
Object.assign(window, { go: { main: { App: {
  async HeartbeatGetTask(ref: HeartbeatTarget) { reads.push(ref); return onRead(ref); },
  async HeartbeatUpdateTask(update: Update) {
    writes.push(update);
    await beforeWrite?.();
    const task = find(update.target);
    if (update.revision !== revision || update.etag !== view(task).etag) throw new Error("heartbeat config changed concurrently");
    Object.assign(task, update.changes);
    revision++;
    return view(task);
  },
  async HeartbeatReloadConfig() {
    if (!managerOpen) return forbid("reload")();
    listReads++;
    return { revision, etag: "v" + revision, tasks: structuredClone(tasks) };
  },
  HeartbeatSaveConfig: forbid("save all"),
  HeartbeatListTasks: forbid("list"), HeartbeatTriggerNow: forbid("trigger"), HeartbeatGenerateID: forbid("new"),
  ListWorkspaces: () => managerOpen ? workspaces.promise : forbid("workspaces")(),
  ListProjectTree: forbid("projects"),
  ListAddressableSessions: async () => managerOpen ? [] : forbid("sessions")(),
  async Settings() { settings++; return { providers: [] }; },
} } } });

const root = createRoot(document.getElementById("root")!);
const render = async (session: string) => act(async () => root.render(<StrictMode><LocaleProvider>
  <HeartbeatReceiptScope session={session}>
    {receipts.map((receipt) => <HeartbeatReceiptRow key={receipt.callId} receipt={receipt} />)}
  </HeartbeatReceiptScope>
</LocaleProvider></StrictMode>));
const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
const cards = () => document.querySelectorAll<HTMLElement>(".heartbeat-receipt");
const button = (text: string) => {
  const result = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="dialog"] button')).find((node) => node.textContent?.trim() === text);
  assert.ok(result, "missing button " + text);
  return result;
};
const click = async (node: HTMLElement) => act(async () => node.click());
const open = async (i: number) => click(cards()[i].querySelector("button")!);
const close = async () => act(async () => { window.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape" })); });
const prompt = () => document.querySelector<HTMLTextAreaElement>(".heartbeat-editor__textarea")!;
const title = () => document.querySelector<HTMLInputElement>(".heartbeat-editor__title")!;
const frequency = () => document.querySelector<HTMLInputElement>(".heartbeat-editor__freq-input")!;
const type = async (field: HTMLTextAreaElement | HTMLInputElement, value: string) => act(async () => {
  Object.getOwnPropertyDescriptor(Object.getPrototypeOf(field), "value")!.set!.call(field, value);
  field.dispatchEvent(new window.Event("input", { bubbles: true }));
});
async function settled(selector: string) {
  for (let i = 0; i < 40 && !document.querySelector(selector); i++) {
    await act(async () => { await new Promise<void>((resolve) => setImmediate(resolve)); });
  }
  assert.ok(document.querySelector(selector), "did not mount " + selector);
}
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>((done) => { resolve = done; });
  return { resolve, promise };
}

await test("one click reads A only, saves changed fields, reloads and cancels without disturbing B or the composer", async () => {
  const before = structuredClone(tasks);
  store.getState().ensure(b);
  store.getState().edit(b.id, (task) => ({ ...task, prompt: "B draft" }));
  const sibling = store.getState().entries[b.id];
  const composer = document.createElement("textarea");
  document.body.prepend(composer);
  composer.value = "message draft";
  composer.focus();
  await render("tab-a");
  await settled(".heartbeat-receipt");
  assert.equal(cards().length, 2);
  assert.match(cards()[0].textContent!, /Created.*Paused.*Open/);
  assert.match(cards()[1].textContent!, /Created.*Enabled.*Open/);
  assert.doesNotMatch(document.body.textContent!, /private-|B draft/);
  assert.equal(reads.length, 0);
  await open(0);
  await settled(".heartbeat-editor__title");
  assert.deepEqual(reads, [target(a)]);
  assert.equal(settings, 0);
  assert.equal(writes.length, 0);
  assert.equal(title().value, "weekly");
  assert.equal(prompt().value, "private-43");
  assert.equal(frequency().value, "1");
  assert.equal(button("Save").disabled, true);
  assert.equal(dialog()!.querySelector("details")?.open, false);
  assert.equal(dialog()!.querySelector('[type="search"], [role="tab"], .heartbeat-run-history'), null);
  assert.doesNotMatch(dialog()!.outerHTML, /private-44|B draft|Save as new|Delete|Run now/);
  await type(prompt(), "changed A");
  await type(frequency(), "3");
  await click(button("Save"));
  assert.deepEqual(writes, [{ target: target(a), revision: 1, etag: "v1", changes: { prompt: "changed A", interval: "3h" } }]);
  assert.deepEqual(saved, [a]);
  assert.equal(button("Save").disabled, true);
  assert.match(cards()[0].textContent!, /3/);
  await close();
  assert.equal(dialog(), null);
  assert.equal(document.activeElement, composer);
  assert.equal(composer.value, "message draft");
  await open(0);
  assert.equal(prompt().value, "changed A");
  assert.equal(frequency().value, "3");
  await type(prompt(), "cancel this");
  await click(button("Cancel"));
  assert.equal(dialog(), null);
  assert.equal(writes.length, 1);
  assert.equal(a.prompt, "changed A");
  assert.equal(store.getState().entries[b.id], sibling);
  assert.deepEqual(tasks.filter((task) => task.id !== a.id), before.filter((task) => task.id !== a.id));
  assert.deepEqual(unrelated, []);
});

await test("old receipt refreshes by identity, merges disjoint edits and keeps unsaved fields out of both toggles", async () => {
  await open(0);
  await type(prompt(), "unsaved instruction");
  await close();
  a.title = "renamed";
  revision++;
  await open(0);
  assert.equal(title().value, "renamed");
  assert.equal(prompt().value, "unsaved instruction");
  assert.match(cards()[0].textContent!, /renamed/);
  await click(button("Start"));
  assert.match(cards()[0].textContent!, /Enabled/);
  await click(button("Pause"));
  assert.match(cards()[0].textContent!, /Paused/);
  assert.deepEqual(writes.slice(-2).map((write) => write.changes), [{ enabled: true }, { enabled: false }]);
  assert.equal(a.prompt, "changed A");
  assert.equal(prompt().value, "unsaved instruction");
  await click(button("Save"));
  assert.deepEqual(writes.at(-1)?.changes, { prompt: "unsaved instruction" });
  await click(dialog()!.querySelector("summary")!);
  assert.equal(settings, 1);
  assert.equal(dialog()!.querySelector("details")?.open, true);
  await act(async () => store.getState().edit(a.id, (task) => ({ ...task, maxRuns: 0, reuseSession: false, goalText: "" })));
  assert.equal(button("Save").disabled, true, "returning to omitted defaults is a no-op");
  await close();
});

await test("same-field conflict blocks overwrite and retry until explicit reconciliation", async () => {
  await open(0);
  const start = writes.length;
  await type(prompt(), "local");
  a.prompt = "external";
  revision++;
  await click(button("Save"));
  assert.match(dialog()!.textContent!, /configuration changed/);
  assert.equal(prompt().value, "local");
  assert.equal(button("Save").disabled, true);
  assert.equal(button("Start").disabled, true);
  await click(button("Load latest configuration"));
  assert.deepEqual(store.getState().entries[a.id].conflicts, ["prompt"]);
  assert.equal(button("Save").disabled, true);
  assert.equal(writes.length, start + 1);
  assert.equal(a.prompt, "external");
  await close();
  await open(0);
  assert.equal(prompt().value, "local");
  await click(button("Discard changes"));
  assert.equal(prompt().value, "external");
  await close();
});

await test("three reversed responses, close and conversation switch ignore late reads", async () => {
  for (let i = 0; i < 3; i++) {
    const delayed = deferred<HeartbeatDetail>();
    onRead = () => delayed.promise;
    await open(0);
    assert.ok(dialog()!.querySelector('[role="status"]'));
    assert.equal(prompt(), null);
    onRead = read;
    await open(1);
    assert.equal(prompt().value, "B draft");
    assert.equal(frequency().value, "2");
    await act(async () => delayed.resolve({ ...view(a), task: { ...a, title: "late" } }));
    assert.equal(prompt().value, "B draft");
    assert.equal(store.getState().entries[a.id].baseline?.title, "renamed");
    await close();
  }
  for (const leave of [close, () => render("tab-b")]) {
    const delayed = deferred<HeartbeatDetail>();
    onRead = () => delayed.promise;
    await open(0);
    await leave();
    await act(async () => delayed.resolve({ ...view(a), task: { ...a, title: "late" } }));
    assert.equal(dialog(), null);
    assert.equal(store.getState().entries[a.id].baseline?.title, "renamed");
  }
  onRead = read;
  await render("tab-a");
});

await test("late save cannot select A, erase another draft, or replace B's editor", async () => {
  const pending = deferred<void>();
  beforeWrite = () => pending.promise;
  await open(0);
  await type(prompt(), "delayed write");
  await click(button("Save"));
  assert.equal(store.getState().entries[a.id].busy, true);
  await open(1);
  assert.equal(store.getState().entries[a.id].busy, false);
  await act(async () => pending.resolve());
  beforeWrite = undefined;
  assert.equal(prompt().value, "B draft");
  assert.equal(store.getState().entries[a.id].baseline?.prompt, "external");
  await close();
  await open(0);
  assert.equal(prompt().value, "delayed write");
  assert.equal(button("Save").disabled, true);
  await close();
});

await test("bad identity, missing version and transient errors never mount another task, retry re-reads only A", async () => {
  const start = writes.length;
  for (const bad of [view(b), { ...view(a), etag: "" }, { ...view(a), revision: 0 }, { ...view(a), revision: 1 },
    { ...view(a), task: { ...a, createdAt: 99 } }]) {
    onRead = async () => bad;
    await open(0);
    assert.ok(dialog()!.querySelector('[role="alert"]'));
    assert.equal(prompt(), null);
    assert.doesNotMatch(dialog()!.outerHTML, /private-|B draft/);
    await close();
  }
  onRead = async () => { throw new Error("temporary"); };
  await open(0);
  onRead = async () => ({ ...view(a), readOnly: true });
  await click(button("Retry"));
  assert.match(dialog()!.textContent!, /read-only/);
  assert.equal(button("Save").disabled, true);
  assert.equal(button("Start").disabled, true);
  assert.equal(dialog()!.querySelector("fieldset")?.disabled, true);
  await close();
  assert.equal(writes.length, start);
  onRead = read;
});

await test("a pending management-page read cannot roll back a newer card save when leaving the page", async () => {
  const { HeartbeatView } = await import("../custom/features/heartbeat/HeartbeatPanel");
  const host = document.createElement("div");
  document.body.append(host);
  const panel = createRoot(host);
  const show = async (active: boolean) => {
    managerOpen = active;
    await act(async () => panel.render(<LocaleProvider><HeartbeatView active={active} /></LocaleProvider>));
  };
  await show(true);
  assert.equal(listReads, 1);
  await show(false);
  await open(0);
  await type(title(), "saved from card");
  await click(button("Save"));
  await close();
  await act(async () => workspaces.resolve([]));
  assert.equal(listReads, 1);
  assert.equal(store.getState().entries[a.id].baseline?.title, "saved from card");
  assert.equal(store.getState().entries[b.id].draft.prompt, "B draft");
  await show(true);
  assert.equal(listReads, 2);
  assert.match(host.textContent!, /saved from card/);
  await act(async () => panel.unmount());
  host.remove();
  managerOpen = false;
});

await test("deleting and re-creating with the same name cannot redirect an old receipt", async () => {
  const start = writes.length;
  await open(0);
  await type(prompt(), "draft after deletion");
  tasks[43] = { ...a, id: "replacement", createdAt: 5000 };
  await click(button("Save"));
  assert.match(dialog()!.textContent!, /deleted or replaced/);
  assert.equal(prompt(), null);
  assert.equal(store.getState().entries[a.id].draft.prompt, "draft after deletion");
  assert.equal(tasks[43].prompt, "delayed write");
  await close();
  await open(0);
  assert.match(dialog()!.textContent!, /deleted or replaced/);
  assert.equal(prompt(), null);
  assert.equal(tasks.length, 100);
  assert.equal(writes.length, start + 1);
  assert.deepEqual(writes.at(-1)?.target, target(a));
  assert.deepEqual(unrelated, []);
  await close();
});
unsubscribe();
await act(async () => root.unmount());
dom.window.close();
