// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/transcript-find-bar.test.tsx
// Task 399: the find bar UI — counter, empty state, keyboard nav, Escape.
// tl2412: 输入经 React 合成 onChange 驱动——React 必须在 jsdom globals 就绪后
// 动态加载（静态加载时点击/键盘仍工作，但 change 事件链静默失效）。

import { JSDOM } from "jsdom";
import type { Root } from "react-dom/client";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost" });
(globalThis as unknown as { document: Document }).document = dom.window.document;
(globalThis as unknown as { window: Window }).window = dom.window as unknown as Window;
if (!("navigator" in globalThis)) {
  Object.defineProperty(globalThis, "navigator", {
    value: dom.window.navigator,
    configurable: true,
    writable: true,
  });
}
(globalThis as unknown as { requestAnimationFrame: (cb: FrameRequestCallback) => number }).requestAnimationFrame =
  (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 0) as unknown as number;
(globalThis as unknown as { cancelAnimationFrame: (id: number) => void }).cancelAnimationFrame = (id: number) => clearTimeout(id);
// Tell React that this harness uses act and provide browser input event hooks.
(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
(dom.window.HTMLElement.prototype as unknown as { attachEvent?: () => void }).attachEvent = () => {};
(dom.window.HTMLElement.prototype as unknown as { detachEvent?: () => void }).detachEvent = () => {};

const React = (await import("react")).default;
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { TranscriptFindBar } = await import("../components/TranscriptFindBar");
const { LocaleProvider } = await import("../lib/i18n");

let passed = 0;
let failed = 0;
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

type BarProps = React.ComponentProps<typeof TranscriptFindBar>;

function Harness(props: { initial: Partial<BarProps>; onPrev: () => void; onNext: () => void; onClose: () => void }) {
  const [query, setQuery] = React.useState(props.initial.query ?? "");
  return (
    <LocaleProvider>
      <TranscriptFindBar
        open
        query={query}
        onQueryChange={setQuery}
        activeIndex={1}
        matchCount={0}
        capped={false}
        noMatches={false}
        onPrev={props.onPrev}
        onNext={props.onNext}
        onClose={props.onClose}
        {...props.initial}
        query={query}
      />
    </LocaleProvider>
  );
}

async function render(initial: Partial<BarProps>) {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root: Root = createRoot(container);
  const calls = { prev: 0, next: 0, close: 0 };
  await act(async () => {
    root.render(
      <Harness
        initial={initial}
        onPrev={() => { calls.prev += 1; }}
        onNext={() => { calls.next += 1; }}
        onClose={() => { calls.close += 1; }}
      />,
    );
  });
  // Let the open-focus rAF fire.
  await act(async () => {
    await new Promise((resolve) => setTimeout(resolve, 10));
  });
  return {
    container,
    root,
    calls,
    input: container.querySelector("input.transcript-find__input") as HTMLInputElement,
    counter: container.querySelector(".transcript-find__count") as HTMLElement,
    buttons: Array.from(container.querySelectorAll("button.transcript-find__btn")),
    unmount: async () => {
      await act(async () => root.unmount());
      container.remove();
    },
  };
}

async function keydown(target: Element, init: KeyboardEventInit) {
  const event = new dom.window.KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
  await act(async () => {
    target.dispatchEvent(event);
  });
  return event;
}

console.log("\ntranscript find bar (task 399)");

// 1. Counter + count display
{
  const h = await render({ matchCount: 7, activeIndex: 3 });
  eq(h.counter.textContent, "3/7", "counter shows active/total");
  await h.unmount();
}
{
  const h = await render({ matchCount: 7, activeIndex: 1, capped: true });
  eq(h.counter.textContent, "1/7+", "capped counts render with a + suffix");
  await h.unmount();
}

// 2. Explicit empty state
{
  const h = await render({ matchCount: 0, activeIndex: 0, noMatches: true });
  // Locale follows the environment; assert the empty-state copy, not a language.
  eq(["No matches", "无匹配", "無匹配"].includes(h.counter.textContent ?? ""), true, "no-match query shows the explicit empty state");
  eq(h.buttons[0].disabled, true, "prev is disabled without hits");
  eq(h.buttons[1].disabled, true, "next is disabled without hits");
  await h.unmount();
}

// 3. Enter → next, Shift+Enter → prev, ArrowDown/ArrowUp
{
  const h = await render({ matchCount: 3 });
  await keydown(h.input, { key: "Enter" });
  eq(h.calls.next, 1, "Enter steps to the next match");
  eq(h.calls.prev, 0, "Enter does not step backward");
  await keydown(h.input, { key: "Enter", shiftKey: true });
  eq(h.calls.prev, 1, "Shift+Enter steps to the previous match");
  await keydown(h.input, { key: "ArrowDown" });
  eq(h.calls.next, 2, "ArrowDown steps forward");
  await keydown(h.input, { key: "ArrowUp" });
  eq(h.calls.prev, 2, "ArrowUp steps backward");
  await h.unmount();
}

// 4. Escape closes (document-level)
{
  const h = await render({ matchCount: 2 });
  await act(async () => {
    document.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
  });
  eq(h.calls.close, 1, "Escape closes the bar");
  await h.unmount();
}

// 5. Buttons fire handlers (the tail trio prev/next/close stays at the DOM
// tail regardless of locale or earlier/search buttons added before them)
{
  const h = await render({ matchCount: 5 });
  const [prev, next, close] = h.buttons.slice(-3);
  await act(async () => {
    prev.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    next.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
    close.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true }));
  });
  eq(h.calls.prev, 1, "prev button steps backward");
  eq(h.calls.next, 1, "next button steps forward");
  eq(h.calls.close, 1, "close button closes");
  await h.unmount();
}

// 6. Typing flows through onQueryChange
{
  const h = await render({ matchCount: 0 });
  await act(async () => {
    const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
    setter?.call(h.input, "needle");
    h.input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  });
  eq(h.input.value, "needle", "typing updates the input through controlled state");
  await h.unmount();
}

// 7. Focus lands in the input when open
{
  const h = await render({ matchCount: 0 });
  eq(document.activeElement === h.input, true, "opening the bar focuses the search input");
  await h.unmount();
}

// 8. Focus signal re-selects on repeat chord
{
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <TranscriptFindBar open query="abc" onQueryChange={() => {}} activeIndex={1} matchCount={2}
          capped={false} noMatches={false} onPrev={() => {}} onNext={() => {}} onClose={() => {}} focusSignal={1} />
      </LocaleProvider>,
    );
  });
  await act(async () => { await new Promise((resolve) => setTimeout(resolve, 10)); });
  const input = container.querySelector("input.transcript-find__input") as HTMLInputElement;
  eq(document.activeElement === input, true, "focusSignal=1 focuses the input");
  eq(input.selectionEnd, 3, "repeat Ctrl+F selects the whole query");
  await act(async () => root.unmount());
  container.remove();
}

// Earlier-history UI states and actions.
{
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  const calls = { search: 0, cancel: 0, selected: "", prev: 0 };
  const earlier = (status: "idle"|"searching"|"ready"|"partial"|"error"|"locating"|"stale", hits: {entryId:string;turn:number;snippet:string}[] = []) => ({
    status, hits, onSearch: () => { calls.search++; }, onCancel: () => { calls.cancel++; },
    onSelect: (id: string) => { calls.selected = id; },
  });
  const renderEarlier = async (status: "idle"|"searching"|"ready"|"partial"|"error"|"locating"|"stale", hits: {entryId:string;turn:number;snippet:string}[] = []) => act(async () => {
    root.render(<LocaleProvider><TranscriptFindBar open query="needle" onQueryChange={() => {}} activeIndex={1}
      matchCount={1} capped={false} noMatches={false} onPrev={() => { calls.prev++; }} onNext={() => {}} onClose={() => {}}
      earlier={earlier(status, hits)} /></LocaleProvider>);
  });
  await renderEarlier("idle");
  eq(container.textContent?.includes("搜索更早"), true, "idle exposes explicit earlier search");
  eq(container.querySelector(".transcript-find__earlier"), null, "idle has no results panel");
  await renderEarlier("partial");
  eq(container.textContent?.includes("查找不完整"), true, "partial state explains incomplete search");
  await renderEarlier("error");
  eq(container.textContent?.includes("查找失败"), true, "error state explains failed search");
  await renderEarlier("locating", [{entryId:"entry-7",turn:7,snippet:"<b>plain text</b>"}]);
  const cancel = Array.from(container.querySelectorAll("button")).find(b => b.textContent === "取消定位");
  await act(async () => cancel?.dispatchEvent(new dom.window.MouseEvent("click", {bubbles:true})));
  eq(calls.cancel, 1, "locating can be cancelled");
  eq(container.querySelector(".transcript-find__earlier")?.textContent?.includes("<b>plain text</b>"), true, "locating retains plain-text summary");
  eq(container.querySelector("b"), null, "snippet is never interpreted as HTML");
  await renderEarlier("ready", [{entryId:"target-id",turn:4,snippet:"needle result"}]);
  const hit = Array.from(container.querySelectorAll(".transcript-find__earlier button")).find(b => b.textContent?.includes("needle result"));
  await act(async () => hit?.dispatchEvent(new dom.window.MouseEvent("click", {bubbles:true})));
  eq(calls.selected, "target-id", "ready hit selects the exact entry id");
  const searchButton = Array.from(container.querySelectorAll("button")).find(b => b.textContent === "搜索更早")!;
  await act(async () => searchButton.dispatchEvent(new dom.window.KeyboardEvent("keydown", {key:"Enter",bubbles:true})));
  eq(calls.prev, 0, "Enter on earlier button does not trigger local navigation");
  await act(async () => root.unmount());
  container.remove();
}

// ── tl2412：防抖兜底 + 显式提交 + 上限文案 + 继续搜完 ──────────────────────────
// Fake timers scoped to these blocks: install after render (real timers settle
// the focus rAF), restore before unmount.
{
  const realSetTimeout = globalThis.setTimeout;
  const realClearTimeout = globalThis.clearTimeout;
  let now = 0;
  let seq = 0;
  const tasks = new Map<number, { at: number; cb: () => void }>();
  const fakeInstall = () => {
    (globalThis as unknown as { setTimeout: typeof setTimeout }).setTimeout = ((cb: (...args: unknown[]) => void, delay = 0) => {
      seq += 1;
      tasks.set(seq, { at: now + delay, cb });
      return seq as unknown as ReturnType<typeof setTimeout>;
    }) as typeof setTimeout;
    (globalThis as unknown as { clearTimeout: typeof clearTimeout }).clearTimeout = ((id: unknown) => {
      tasks.delete(Number(id));
    }) as typeof clearTimeout;
  };
  const fakeRestore = () => {
    globalThis.setTimeout = realSetTimeout;
    globalThis.clearTimeout = realClearTimeout;
    tasks.clear();
  };
  const advance = async (ms: number) => {
    now += ms;
    for (;;) {
      const due = Array.from(tasks.entries()).filter(([, task]) => task.at <= now)
        .sort((a, b) => a[1].at - b[1].at);
      if (due.length === 0) break;
      for (const [id, task] of due) {
        tasks.delete(id);
        await act(async () => { task.cb(); });
      }
    }
  };
  const typeInto = async (input: HTMLInputElement, value: string) => {
    await act(async () => {
      const setter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")?.set;
      setter?.call(input, value);
      input.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
    });
  };

  // 要点1：300ms 内连续多键只触发一次全量匹配（破坏即红对偶：移除防抖→红）。
  // 防抖时序按偶发口径 ×3（同路径三轮全过）。
  for (let round = 1; round <= 3; round += 1) {
    now = 0;
    seq = 0;
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    const commits: string[] = [];
    const Harness = () => {
      const [query, setQuery] = React.useState("");
      return <LocaleProvider><TranscriptFindBar open query={query}
        onQueryChange={(q: string) => { commits.push(q); setQuery(q); }}
        activeIndex={0} matchCount={0} capped={false} noMatches={false}
        onPrev={() => {}} onNext={() => {}} onClose={() => {}} /></LocaleProvider>;
    };
    await act(async () => { root.render(<Harness />); });
    await act(async () => { await new Promise(resolve => realSetTimeout(resolve, 10)); });
    const input = container.querySelector("input.transcript-find__input") as HTMLInputElement;
    fakeInstall();
    await typeInto(input, "a");
    await advance(150);
    eq(commits.length, 0, `[round ${round}] debounce holds the first commit inside the 300ms window (去防抖→红)`);
    await typeInto(input, "ab");
    await advance(150);
    eq(commits.length, 0, `[round ${round}] each keystroke resets the debounce window`);
    await typeInto(input, "abc");
    await advance(299);
    eq(commits.length, 0, `[round ${round}] still holding at 299ms after the last keystroke`);
    await advance(10);
    eq(commits.length, 1, `[round ${round}] multi-key burst commits exactly once`);
    eq(commits[0], "abc", `[round ${round}] the committed value is the full typed query`);
    eq(document.activeElement === input, true, `[round ${round}] focus stays on the input across the commit re-render`);
    fakeRestore();
    await act(async () => root.unmount());
    container.remove();
  }

  // 要点2：Enter 显式提交跳过防抖；提交后定时器不得二次提交
  {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    const commits: string[] = [];
    const Harness = () => {
      const [query, setQuery] = React.useState("");
      return <LocaleProvider><TranscriptFindBar open query={query}
        onQueryChange={(q: string) => { commits.push(q); setQuery(q); }}
        activeIndex={0} matchCount={0} capped={false} noMatches={false}
        onPrev={() => {}} onNext={() => {}} onClose={() => {}} /></LocaleProvider>;
    };
    await act(async () => { root.render(<Harness />); });
    await act(async () => { await new Promise(resolve => realSetTimeout(resolve, 10)); });
    const input = container.querySelector("input.transcript-find__input") as HTMLInputElement;
    fakeInstall();
    await typeInto(input, "needle");
    await advance(50);
    await act(async () => {
      input.dispatchEvent(new dom.window.KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));
    });
    eq(commits.length, 1, "Enter commits the pending draft immediately (跳过防抖)");
    eq(commits[0], "needle", "Enter commits the typed value");
    await advance(400);
    eq(commits.length, 1, "the debounce timer must not double-commit after an explicit commit");
    fakeRestore();
    await act(async () => root.unmount());
    container.remove();
  }

  // 要点2：「搜索」按钮显式提交；无待提交差异时禁用
  {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    const commits: string[] = [];
    const Harness = () => {
      const [query, setQuery] = React.useState("");
      return <LocaleProvider><TranscriptFindBar open query={query}
        onQueryChange={(q: string) => { commits.push(q); setQuery(q); }}
        activeIndex={0} matchCount={0} capped={false} noMatches={false}
        onPrev={() => {}} onNext={() => {}} onClose={() => {}} /></LocaleProvider>;
    };
    await act(async () => { root.render(<Harness />); });
    await act(async () => { await new Promise(resolve => realSetTimeout(resolve, 10)); });
    const input = container.querySelector("input.transcript-find__input") as HTMLInputElement;
    const searchNow = () => Array.from(container.querySelectorAll("button"))
      .find(b => b.getAttribute("aria-label") === "搜索" || b.getAttribute("aria-label") === "Search") as HTMLButtonElement;
    eq(searchNow().disabled, true, "search button is disabled without a pending draft");
    fakeInstall();
    await typeInto(input, "explicit");
    await advance(50);
    fakeRestore();
    eq(searchNow().disabled, false, "search button enables while a draft is pending");
    await act(async () => { searchNow().dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
    eq(commits.length, 1, "search button commits immediately (跳过防抖)");
    eq(commits[0], "explicit", "search button commits the typed value");
    await act(async () => root.unmount());
    container.remove();
  }
}

// tl2412 要点3/4：上限文案、真截断原因、继续搜完按钮
{
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  let continues = 0;
  const renderEarlierState = async (extra: Record<string, unknown>) => act(async () => {
    root.render(<LocaleProvider><TranscriptFindBar open query="needle" onQueryChange={() => {}}
      activeIndex={1} matchCount={1} capped={false} noMatches={false}
      onPrev={() => {}} onNext={() => {}} onClose={() => {}}
      earlier={{ status: "partial", hits: [{ entryId: "e1", turn: 3, snippet: "hit" }],
        onSearch: () => {}, onCancel: () => {}, onSelect: () => {}, ...extra }} /></LocaleProvider>);
  });
  await renderEarlierState({ hitLimit: 500, onContinue: () => { continues += 1; } });
  const text = container.querySelector(".transcript-find__earlier")?.textContent ?? "";
  eq(text.includes("已达 500 条上限，仅显示前 500 条"), true, "cap-stop shows the hit-limit copy (回退旧文案→红)");
  eq(text.includes("查找不完整"), false, "cap-stop must NOT show the misleading incomplete copy");
  const continueButton = Array.from(container.querySelectorAll(".transcript-find__earlier button"))
    .find(b => b.textContent === "继续搜完剩余");
  eq(continueButton !== undefined, true, "cap-stop exposes the continue-search button");
  await act(async () => { continueButton?.dispatchEvent(new dom.window.MouseEvent("click", { bubbles: true })); });
  eq(continues, 1, "continue-search button triggers onContinue");
  await renderEarlierState({ partialReason: "cursor" });
  eq((container.querySelector(".transcript-find__earlier")?.textContent ?? "").includes("查找不完整（游标异常）"),
    true, "cursor truncation keeps 查找不完整 with the reason phrase");
  await renderEarlierState({ partialReason: "page" });
  eq((container.querySelector(".transcript-find__earlier")?.textContent ?? "").includes("结果页中断"),
    true, "page truncation keeps 查找不完整 with the reason phrase");
  await renderEarlierState({ partialReason: "cursor", onContinue: () => {} });
  eq(Array.from(container.querySelectorAll(".transcript-find__earlier button"))
    .find(b => b.textContent === "继续搜完剩余") === undefined, true,
    "true truncation offers no continue button");
  await act(async () => root.unmount());
  container.remove();
}

console.log(`\n${passed}/${passed + failed} passed`);
if (failed > 0) process.exit(1);
