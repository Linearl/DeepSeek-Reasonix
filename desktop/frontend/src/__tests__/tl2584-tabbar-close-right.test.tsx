// Run: node scripts/tsx-test.mjs src/__tests__/tl2584-tabbar-close-right.test.tsx
import { strict as assert } from "node:assert";
import { JSDOM } from "jsdom";
import type { TabMeta } from "../lib/types";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window, document: dom.window.document, Node: dom.window.Node,
  HTMLElement: dom.window.HTMLElement, IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
window.HTMLElement.prototype.scrollIntoView = () => {};
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { TabBar } = await import("../components/TabBar");
const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
const { setSplitViewEnabled } = await import("../lib/splitView");
setSplitViewEnabled(true);
await preloadLocale("zh");
Object.defineProperty(navigator, "language", { configurable: true, value: "zh" });

const root = createRoot(document.getElementById("root")!);
const calls: [string[], string | undefined][] = [];
const unexpectedActions: string[] = [];
const unexpected = (id: string) => { unexpectedActions.push(id); };
const abc = ["A", "B", "C"];
function render(ids: string[], active: string, split: string | null = null) {
  const tabs = ids.map((id): TabMeta => ({
    id, label: id, topicTitle: id, topicId: id, scope: "global", mode: "normal",
    workspaceName: "", workspaceRoot: "", cwd: "", ready: true, running: id === "B", active: id === active,
  }));
  root.render(
    <LocaleProvider>
      <TabBar tabs={tabs} activeTabId={active} splitTabId={split}
        onTabChange={unexpected} onTabClose={unexpected} onTabStopAndClose={unexpected} onNewTab={() => {}}
        onToggleSplit={(id) => render(ids, active, split === id ? null : id)}
        onTabsReorder={(order) => render(order, active, split)}
        onTabsClose={(closed, next) => {
          calls.push([closed, next]);
          render(ids.filter((id) => !closed.includes(id)), next ?? active, split);
        }}
      />
    </LocaleProvider>,
  );
}

const labels = () => Array.from(document.querySelectorAll(".tabbar__tab-label"), (el) => el.textContent ?? "");
function tab(id: string) {
  const button = Array.from(document.querySelectorAll<HTMLButtonElement>(".tabbar__tab"))
    .find((el) => el.querySelector(".tabbar__tab-label")?.textContent === id);
  assert.ok(button, `missing tab ${id}`);
  return button;
}
function item(label: string) {
  const items = Array.from(document.querySelectorAll<HTMLButtonElement>('[role="menuitem"]'));
  const button = items.find((el) => el.textContent === label);
  assert.ok(button, `missing ${label} in ${items.map((el) => el.textContent).join(", ")}`);
  return button;
}
async function open(id: string) {
  await act(async () => {
    tab(id).dispatchEvent(new window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, button: 2 }));
  });
}
async function key(target: Element, key: string) {
  await act(async () => {
    target.dispatchEvent(new window.KeyboardEvent("keydown", { key, shiftKey: key === "F10", bubbles: true, cancelable: true }));
  });
}
async function checkClose(expected: string[], activeAfter: string, next?: string) {
  const button = item(`关闭右侧标签页（${expected.length}）`);
  assert.equal(button.disabled, expected.length === 0);
  const before = labels();
  await act(async () => button.click());
  assert.deepEqual(calls.splice(0), expected.length ? [[expected, next]] : []);
  assert.deepEqual(labels(), before.filter((id) => !expected.includes(id)));
  assert.equal(document.querySelector(".tabbar__tab--active"), tab(activeAfter));
  if (expected.length) assert.equal(document.querySelector('[role="menu"]'), null);
}

// Start with the same backing order every time. Enter split through the actual menu.
for (const [split, anchor, closed, next] of [
  [false, "A", ["B", "C"], "A"], [false, "B", ["C"], undefined], [false, "C", [], undefined],
  [true, "B", [], undefined], [true, "C", ["B"], "C"], [true, "A", ["C", "B"], "A"],
] as const) {
  const active = split && anchor === "B" ? "C" : "B";
  await act(async () => render(abc, active));
  if (split) {
    await open("B");
    await act(async () => item("分栏显示").click());
  }
  assert.deepEqual(labels(), split ? ["A", "C", "B"] : abc);
  await open(anchor);
  await checkClose([...closed], next ?? active, next);
}

// The open menu tracks the anchor ID, even across a committed drag or an equal-size replacement.
await act(async () => render(abc, "A"));
await open("B");
assert.equal(item("关闭右侧标签页（1）").disabled, false);
await act(async () => {
  const drop = new window.MouseEvent("drop", { bubbles: true, cancelable: true, clientX: 0 });
  Object.defineProperty(drop, "dataTransfer", { value: { getData: () => "B" } });
  tab("A").dispatchEvent(drop);
});
assert.deepEqual(labels(), ["B", "A", "C"]);
await checkClose(["A", "C"], "B", "B");
await act(async () => render(abc, "C"));
await open("B");
await act(async () => render(["C", "B", "A"], "C"));
await checkClose(["A"], "C");

// Changing only the active tab must refresh the fallback, even with identical IDs.
await act(async () => render(abc, "A", "B"));
await open("C");
await act(async () => render(abc, "B", "B"));
await checkClose(["B"], "C", "C");

await act(async () => render(abc, "A", "B"));
await open("B");
assert.equal(item("关闭右侧标签页（0）").disabled, true);
await act(async () => render(abc, "C")); // unsplit and change active tab while open
await checkClose(["C"], "B", "B");
await act(async () => render(abc, "C"));
await open("B");
await act(async () => render(abc, "C", "B"));
await checkClose([], "C");

await open("C");
const stale = item("关闭右侧标签页（1）");
await act(async () => render(["A", "B"], "A"));
assert.equal(document.querySelector('[role="menu"]'), null);
await act(async () => render(abc, "A"));
assert.equal(document.querySelector('[role="menu"]'), null, "a removed anchor cannot reopen its old menu");
await act(async () => stale.click());
await open("A");
await act(async () => render(["A"], "A"));
await checkClose([], "A");
assert.equal(item("关闭标签页").disabled, false);
assert.equal(item("停止任务并关闭").disabled, false);

// Keyboard focus and active selection are separate. At the right edge End must skip the disabled row.
await act(async () => render(abc, "B", "B"));
await key(tab("B"), "ContextMenu");
await key(document.activeElement!, "End");
assert.equal(document.activeElement, item("关闭非活跃标签页"));
await key(document.activeElement!, "Escape");
assert.equal(document.activeElement, tab("B"));
await key(tab("C"), "F10");
await key(document.activeElement!, "End");
assert.equal(document.activeElement, item("关闭右侧标签页（1）"));
await checkClose(["B"], "C", "C");
assert.equal(document.activeElement, tab("C"));

// App appends channel/replay tabs before TabBar moves the split session to the right.
const channel = "channel:K";
const replay = "subagent-replay:R@sample";
await act(async () => render(["A", "B", channel, "channel:L", replay], "B", "B"));
await open(channel);
await checkClose(["channel:L", replay, "B"], channel, channel);
await act(async () => render(["A", "B", channel, replay], channel, "B"));
await open(replay);
await checkClose(["B"], channel);
await act(async () => render(["A", "B", channel, replay], replay));
await open("B");
await checkClose([channel, replay], "B", "B");

// A smaller CSS viewport approximates zoom for interaction only. jsdom cannot check painted geometry.
Object.defineProperty(window, "innerWidth", { configurable: true, value: 360 });
for (const [language, label] of [["zh-TW", "關閉右側標籤頁（1）"], ["en", "Close tabs to right (1)"]] as const) {
  await preloadLocale(language);
  Object.defineProperty(navigator, "language", { configurable: true, value: language });
  await act(async () => render(abc, "A", "B"));
  await open("C");
  await act(async () => item(label).click());
  assert.deepEqual(calls.splice(0), [[["B"], undefined]]);
  assert.deepEqual(labels(), ["A", "C"]);
  assert.equal(document.querySelector(".tabbar__tab--active"), tab("A"));
}
assert.deepEqual(unexpectedActions, [], "batch actions must not stop work, single-close or separately switch tabs");
await act(async () => root.unmount());
dom.window.close();
console.log("PASS tl2584 visible close-right targets, menu updates, focus and locales");
