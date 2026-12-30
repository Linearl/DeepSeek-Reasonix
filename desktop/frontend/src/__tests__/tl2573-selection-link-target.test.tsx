// Run: node scripts/tsx-test.mjs src/__tests__/tl2573-selection-link-target.test.tsx
//
// tl2573 选中文字 ↔ 链接目标：选中标题（「主报告」）后，解释/翻译只用选中文字；
// 「用默认应用打开 / 打开所在目录」落到选区所在链接的真实目标。标题形似另一个
// 文件时按链接目标打开（按标题打开即失败）；跨链接混选不自动挑；裸路径 chip 与
// 逻辑选区（虚拟化快照）同样可定位；换选/切会话不沿用旧路径。

import { JSDOM } from "jsdom";

import { act } from "react";
import { createElement, type ReactNode } from "react";
import { createRoot } from "react-dom/client";

type View = { status: string; path: string; isDir: boolean; openable: boolean };
let passed = 0;
let failed = 0;
function ok(value: unknown, label: string) {
  if (value) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected || JSON.stringify(actual) === JSON.stringify(expected)) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}
function flushTimers(): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, 0));
}
async function drain(rounds = 6) {
  for (let i = 0; i < rounds; i += 1) {
    await act(async () => {
      await new Promise<void>((r) => setTimeout(r, 5));
    });
  }
}

type Harness = {
  dom: JSDOM;
  window: JSDOM["window"];
  container: HTMLElement;
  opened: string[];
  revealed: string[];
  quick: Array<{ action: string; text: string; context: string }>;
  added: string[];
  legacyProbes: string[];
  render(): Promise<void>;
  openPathButtons(): HTMLButtonElement[];
  actionState(): string | undefined;
  select(start: Node, startOffset: number, end: Node, endOffset: number): Range;
  pointerUp(target: Node): Promise<void>;
  toolbarButton(label: string): HTMLButtonElement | undefined;
  unmount(): Promise<void>;
};

function install(options: { tabId?: string; resetKey?: string; markdown: string; views: Record<string, View> }): Harness {
  const dom = new JSDOM('<!doctype html><html><body><div id="root"></div></body></html>', {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  const { window } = dom;
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = window as unknown as Window & typeof globalThis;
  globalThis.document = window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: window.navigator });
  globalThis.Node = window.Node;
  globalThis.Element = window.Element;
  globalThis.HTMLElement = window.HTMLElement;
  globalThis.Event = window.Event;
  globalThis.MouseEvent = window.MouseEvent;
  globalThis.KeyboardEvent = window.KeyboardEvent;
  globalThis.PointerEvent = window.MouseEvent as unknown as typeof PointerEvent;
  globalThis.MutationObserver = window.MutationObserver;
  globalThis.localStorage = window.localStorage;
  globalThis.requestAnimationFrame = window.requestAnimationFrame.bind(window);
  globalThis.cancelAnimationFrame = window.cancelAnimationFrame.bind(window);

  const opened: string[] = [];
  const revealed: string[] = [];
  const quick: Array<{ action: string; text: string; context: string }> = [];
  const added: string[] = [];
  const legacyProbes: string[] = [];
  const slash = (p: string) => p.replace(/\\/g, "/").toLowerCase();
  const lookup = (path: string) => {
    const key = Object.keys(options.views).find((k) => slash(k) === slash(path));
    return key ? options.views[key] : undefined;
  };
  (window as unknown as { go: unknown }).go = {
    main: {
      App: {
        OpenLocalPath: async (path: string) => { opened.push(path); },
        RevealPath: async (path: string) => { revealed.push(path); },
        ExternalOpeners: async () => ({ openers: [], preferred: "" }),
        // 旧探针只在「选区文字本身是路径」时被调用（裸路径文字）；返回空串迫使
        // 新链路必须靠链接目标而非文字识别。
        ResolveOpenablePathForTab: async (_tabID: string, path: string) => { legacyProbes.push(path); const v = lookup(path); return v?.status === "exists" ? v.path : ""; },
        ResolveLocalLinkTargetForTab: async (_tabID: string, path: string) => {
          const view = lookup(path);
          if (!view) return { status: "unknown", path: "", isDir: false, openable: false };
          return view;
        },
      },
    },
  };
  (window as unknown as { runtime: unknown }).runtime = { BrowserOpenURL: () => {} };

  const container = window.document.createElement("div");
  window.document.body.appendChild(container);
  const root = createRoot(container);
  const state = { tabId: options.tabId ?? "tab-sel", resetKey: options.resetKey ?? options.tabId ?? "tab-sel" };

  // `render` is attached below via Object.assign (it closes over dynamic imports).
  const harness: Omit<Harness, "render"> = {
    dom,
    window,
    container,
    opened,
    revealed,
    quick,
    added,
    legacyProbes,
    openPathButtons: () => Array.from(window.document.querySelectorAll<HTMLButtonElement>("[data-selection-path-action]")),
    actionState: () => window.document.querySelector<HTMLElement>('.transcript-selection-action[data-surface="transcript"]')?.dataset.state,
    select(start, startOffset, end, endOffset) {
      const range = window.document.createRange();
      range.setStart(start, startOffset);
      range.setEnd(end, endOffset);
      const selection = window.document.getSelection();
      selection?.removeAllRanges();
      selection?.addRange(range);
      return range;
    },
    async pointerUp(target) {
      // The toolbar gate resolves the message body from an Element target.
      const element = target.nodeType === 1 ? (target as Element) : target.parentElement ?? target;
      await act(async () => {
        element.dispatchEvent(new window.MouseEvent("pointerup", { bubbles: true, button: 0 }));
        await drain();
      });
    },
    toolbarButton(label) {
      return Array.from(window.document.querySelectorAll<HTMLButtonElement>(".transcript-selection-action button"))
        .find((b) => (b.textContent ?? "").includes(label));
    },
    async unmount() {
      await act(async () => { root.unmount(); });
      dom.window.close();
    },
  };
  return Object.assign(harness, {
    async render(): Promise<void> {
      const { Markdown } = await import("../components/Markdown");
      const { MarkdownImageTabContext } = await import("../components/MarkdownImageContext");
      const { TranscriptSelectionMenu } = await import("../components/TranscriptSelectionMenu");
      const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
      const { preloadMarkdownHistory } = await import("../components/Markdown");
      const { ToastProvider } = await import("../lib/toast");
      const { __resetLocalLinkProbeForTests } = await import("../lib/localLinkProbe");
      await preloadLocale("en");
      await preloadMarkdownHistory();
      __resetLocalLinkProbeForTests();
      const md = createElement(
        "div",
        { className: "msg__body", "data-transcript-selectable": "message" },
        createElement(MarkdownImageTabContext.Provider, { value: state.tabId },
          createElement(Markdown, { text: options.markdown })),
      );
      const tree = (child: ReactNode) => createElement(LocaleProvider, null, createElement(ToastProvider, null, child));
      await act(async () => {
        root.render(tree(createElement(
          "div",
          null,
          md,
          createElement(TranscriptSelectionMenu, {
            resetKey: state.resetKey,
            tabId: state.tabId,
            onAddToChat: (text: string) => { added.push(text); },
            onQuickAction: async (action: string, text: string, context: string) => {
              quick.push({ action, text, context });
              return `result:${action}`;
            },
          }),
        )));
        await drain();
      });
    },
  });
}

async function labelNode(h: Harness, index: number): Promise<Text> {
  const labels = Array.from(h.window.document.querySelectorAll(".msg__body .md-rich-link__label"));
  const label = labels[index];
  if (!label) throw new Error(`no link label #${index}`);
  // 标题文字节点（穿透 strong 等内部节点时取首个文本节点）
  const walker = h.window.document.createTreeWalker(label, h.window.NodeFilter.SHOW_TEXT);
  const first = walker.nextNode() as Text | null;
  if (!first) throw new Error(`label #${index} has no text`);
  return first;
}
function wholeLabel(h: Harness, index: number): { node: Node; start: number; end: number } {
  const labels = Array.from(h.window.document.querySelectorAll(".msg__body .md-rich-link__label"));
  const label = labels[index];
  if (!label) throw new Error(`no link label #${index}`);
  const text = label.textContent ?? "";
  const walker = h.window.document.createTreeWalker(label, h.window.NodeFilter.SHOW_TEXT);
  const nodes: Text[] = [];
  for (let n = walker.nextNode(); n; n = walker.nextNode()) nodes.push(n as Text);
  return { node: nodes[0], start: 0, end: text.length };
}

console.log("\ntl2573 选区 ↔ 链接目标");

// A. 选中标题「主报告」（标题不是路径）→ 解释/翻译收到选中文字；打开/定位收到链接真实目标。
{
  const h = install({
    markdown: "[主报告](D:/real/B.md) 已生成。",
    views: { "D:/real/B.md": { status: "exists", path: "D:\\real\\B.md", isDir: false, openable: true } },
  });
  await h.render();
  const text = await labelNode(h, 0);
  h.select(text, 0, text, 3);
  await h.pointerUp(text);
  eq(h.actionState(), "open", "A: selecting a titled link opens the selection toolbar");
  const buttons = h.openPathButtons();
  eq(buttons.length, 2, "A: the two path actions appear for a titled link selection");
  eq(h.legacyProbes, ["D:\\real\\B.md"], "A: the backend gate receives the link's own target, never the selected title");
  await act(async () => { h.toolbarButton("Explain")?.click(); await flushTimers(); });
  eq(h.quick.at(-1)?.text, "主报告", "A: explain receives exactly the selected words");
  ok(!(h.quick.at(-1)?.context ?? "").includes("D:"), "A: explain context carries no full path");
  await act(async () => { h.toolbarButton("Translate")?.click(); await flushTimers(); });
  eq(h.quick.at(-1)?.text, "主报告", "A: translate receives exactly the selected words");
  await act(async () => { buttons[0]?.click(); await flushTimers(); });
  eq(h.opened, ["D:\\real\\B.md"], "A: open lands on the link's real target (never the title text)");
  // 重新选中 → 定位
  h.select(text, 0, text, 3);
  await h.pointerUp(text);
  await act(async () => { h.openPathButtons()[1]?.click(); await flushTimers(); });
  eq(h.revealed, ["D:\\real\\B.md"], "A: reveal lands on the same target");
  await h.unmount();
}

// B. 反例：标题是 A 路径、实际指向 B —— 按标题打开 A 必须使测试失败。
{
  const h = install({
    markdown: "[C:\\fake\\A.md](D:/real/B.md)",
    views: {
      "D:/real/B.md": { status: "exists", path: "D:\\real\\B.md", isDir: false, openable: true },
      "C:\\fake\\A.md": { status: "exists", path: "C:\\fake\\A.md", isDir: false, openable: true },
    },
  });
  await h.render();
  const text = await labelNode(h, 0);
  h.select(text, 0, text, text.textContent!.length);
  await h.pointerUp(text);
  eq(h.openPathButtons().length, 2, "B: path actions appear for the selection");
  await act(async () => { h.openPathButtons()[0]?.click(); await flushTimers(); });
  eq(h.opened, ["D:\\real\\B.md"], "B: opens B (the link target) — opening the title path A would fail here");
  await h.unmount();
}

// C. 两个链接同名：只取选区对应链接的目标；跨两个链接混选不自动挑第一个。
{
  const h = install({
    markdown: "[主报告](D:/a/index.html) 与 [主报告](D:/b/index.html)",
    views: {
      "D:/a/index.html": { status: "exists", path: "D:\\a\\index.html", isDir: false, openable: true },
      "D:/b/index.html": { status: "exists", path: "D:\\b\\index.html", isDir: false, openable: true },
    },
  });
  await h.render();
  const a = await labelNode(h, 0);
  const b = await labelNode(h, 1);
  h.select(b, 0, b, 3);
  await h.pointerUp(b);
  eq(h.openPathButtons().length, 2, "C: selecting the second same-title link offers path actions");
  await act(async () => { h.openPathButtons()[0]?.click(); await flushTimers(); });
  eq(h.opened, ["D:\\b\\index.html"], "C: the second link's own target is used (never the first)");
  h.select(a, 0, b, 3);
  await h.pointerUp(a);
  eq(h.openPathButtons().length, 0, "C: a selection spanning two links picks no file");
  ok(h.toolbarButton("Explain") !== undefined, "C: text actions stay available for an ambiguous selection");
  await h.unmount();
}

// D. 部分选中、反向选择、跨内部节点（加粗）同样落到该链接。
{
  const h = install({
    markdown: "[**主**报告](D:/p/x.md)",
    views: { "D:/p/x.md": { status: "exists", path: "D:\\p\\x.md", isDir: false, openable: true } },
  });
  await h.render();
  const { node, end } = wholeLabel(h, 0);
  const walker = h.window.document.createTreeWalker(h.window.document.querySelector(".md-rich-link__label")!, h.window.NodeFilter.SHOW_TEXT);
  const nodes: Text[] = [];
  for (let n = walker.nextNode(); n; n = walker.nextNode()) nodes.push(n as Text);
  h.select(node, 0, node, 1);
  await h.pointerUp(node);
  eq(h.openPathButtons().length, 2, "D: a partial selection inside the link maps to it");
  const last = nodes[nodes.length - 1];
  // 反向选择：anchor 在后、focus 在前（Range 本身总是文档序，反向信息在 Selection）。
  const selection = h.window.getSelection()!;
  if (typeof selection.setBaseAndExtent === "function") {
    selection.setBaseAndExtent(last, last.textContent!.length, nodes[0], 0);
  } else {
    h.select(nodes[0], 0, last, last.textContent!.length);
  }
  await h.pointerUp(last);
  eq(h.openPathButtons().length, 2, "D: a backward selection across inner nodes maps to it");
  void end;
  await act(async () => { h.openPathButtons()[0]?.click(); await flushTimers(); });
  eq(h.opened, ["D:\\p\\x.md"], "D: opening uses the link target");
  await h.unmount();
}

// E. 选中裸路径 chip（自动识别）→ 仍可打开；选中纯文本裸地址 / 普通文字 / 网页链接 → 原规则。
{
  const h = install({
    markdown: "见 D:\\bare\\note.md 与 docs/plan.md，还有 [站点](https://example.com) 普通文字。",
    views: {
      "D:/bare/note.md": { status: "exists", path: "D:\\bare\\note.md", isDir: false, openable: true },
      "docs/plan.md": { status: "exists", path: "D:\\ws\\docs\\plan.md", isDir: false, openable: true },
      "D:\\bare\\note.md": { status: "exists", path: "D:\\bare\\note.md", isDir: false, openable: true },
      "D:\\ws\\docs\\plan.md": { status: "exists", path: "D:\\ws\\docs\\plan.md", isDir: false, openable: true },
    },
  });
  await h.render();
  const chips = Array.from(h.window.document.querySelectorAll<HTMLAnchorElement>(".msg__body a.md-rich-link--local"));
  eq(chips.map((c) => c.getAttribute("href")), ["file:///D:/bare/note.md", "file:///D:/ws/docs/plan.md"], "E: both bare paths render as chips (a relpath:// chip never falls through to a plain anchor)");
  const chipA = chips[0].querySelector(".md-rich-link__label")!.firstChild as Text;
  h.select(chipA, 0, chipA, chipA.textContent!.length);
  await h.pointerUp(chipA);
  eq(h.openPathButtons().length, 2, "E: selecting a bare-path chip offers path actions");
  await act(async () => { h.openPathButtons()[0]?.click(); await flushTimers(); });
  eq(h.opened, ["D:\\bare\\note.md"], "E: opening uses the chip's resolved target");
  const chipB = chips[1].querySelector(".md-rich-link__label")!.firstChild as Text;
  h.select(chipB, 0, chipB, chipB.textContent!.length);
  await h.pointerUp(chipB);
  eq(h.openPathButtons().length, 2, "E: a relative bare-path chip is still openable");
  const site = h.window.document.querySelector(".msg__body a.md-rich-link--external span")!.firstChild as Text;
  h.select(site, 0, site, site.textContent!.length);
  await h.pointerUp(site);
  eq(h.openPathButtons().length, 0, "E: a web link selection offers no local-file actions");
  const plain = (() => {
    const walker = h.window.document.createTreeWalker(h.window.document.querySelector(".msg__body")!, h.window.NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) if ((n.textContent ?? "").includes("普通文字")) return n as Text;
    throw new Error("no plain text");
  })();
  h.select(plain, plain.textContent!.indexOf("普通文字"), plain, plain.textContent!.indexOf("普通文字") + 4);
  await h.pointerUp(plain);
  eq(h.openPathButtons().length, 0, "E: ordinary words offer no path actions");
  ok(h.toolbarButton("Explain") !== undefined, "E: text actions remain for ordinary words");
  await h.unmount();
}

// F. 逻辑选区（虚拟化快照）落在一个链接内 → 目标 = 该链接；跨行 → 不挑。
{
  const h = install({
    markdown: "[主报告](D:/L/x.md) 尾巴",
    views: { "D:/L/x.md": { status: "exists", path: "D:\\L\\x.md", isDir: false, openable: true } },
  });
  await h.render();
  // 把消息体包进一个 transcript row，逻辑选区按 (rowKey, offset) 定位。
  const body = h.window.document.querySelector<HTMLElement>(".msg__body")!;
  const row = h.window.document.createElement("div");
  row.className = "transcript__row";
  row.dataset.rowKey = "row-l";
  body.parentNode!.insertBefore(row, body);
  row.appendChild(body);
  const { transcriptSelectionStore } = await import("../lib/transcriptSelectionStore");
  const { projectTranscriptSelectableDom } = await import("../lib/transcriptSelectionDom");
  const projection = projectTranscriptSelectableDom(body);
  const labelStart = projection.text.indexOf("主报告");
  const rows = [{ rowKey: "row-l", sourceText: projection.text, contentRevision: 1, resolveText: async () => projection.text }];
  await act(async () => {
    transcriptSelectionStore.clear("test");
    transcriptSelectionStore.beginNative("tab-sel");
    transcriptSelectionStore.promoteToLogical("tab-sel", { rowKey: "row-l", textOffset: labelStart, affinity: "forward" }, { rowKey: "row-l", textOffset: labelStart + 3, affinity: "forward" }, rows);
    transcriptSelectionStore.settleLogical();
    await drain();
  });
  eq(h.actionState(), "open", "F: a logical selection opens the toolbar");
  eq(h.openPathButtons().length, 2, "F: a logical selection inside one link offers path actions");
  await act(async () => { h.openPathButtons()[0]?.click(); await flushTimers(); });
  eq(h.opened, ["D:\\L\\x.md"], "F: the logical selection opens the link's target");
  await act(async () => { transcriptSelectionStore.clear("cleanup"); });
  await h.unmount();
}

// G. 换选 / 切会话不沿用旧路径。
{
  const h = install({
    markdown: "[甲](D:/g/one.md) [乙](D:/g/two.md) 文字",
    views: {
      "D:/g/one.md": { status: "exists", path: "D:\\g\\one.md", isDir: false, openable: true },
      "D:/g/two.md": { status: "exists", path: "D:\\g\\two.md", isDir: false, openable: true },
    },
  });
  await h.render();
  const a = await labelNode(h, 0);
  h.select(a, 0, a, 1);
  await h.pointerUp(a);
  eq(h.openPathButtons().length, 2, "G: first link selected → path actions");
  const b = await labelNode(h, 1);
  h.select(b, 0, b, 1);
  await h.pointerUp(b);
  await act(async () => { h.openPathButtons()[0]?.click(); await flushTimers(); });
  eq(h.opened, ["D:\\g\\two.md"], "G: after re-selecting, open uses the new link (not the previous one)");
  // 选中普通文字：旧路径不得沿用
  const plain = (() => {
    const walker = h.window.document.createTreeWalker(h.window.document.querySelector(".msg__body")!, h.window.NodeFilter.SHOW_TEXT);
    for (let n = walker.nextNode(); n; n = walker.nextNode()) if ((n.textContent ?? "").includes("文字")) return n as Text;
    throw new Error("no plain text");
  })();
  h.select(plain, plain.textContent!.indexOf("文字"), plain, plain.textContent!.indexOf("文字") + 2);
  await h.pointerUp(plain);
  eq(h.openPathButtons().length, 0, "G: re-selecting plain words drops the previous path (no stale target)");
  await h.unmount();
}

// 共用：把消息体包进 transcript row，按投影偏移建逻辑选区。
async function logicalSelect(h: Harness, from: number, to: number) {
  const body = h.window.document.querySelector<HTMLElement>(".msg__body")!;
  const row = h.window.document.createElement("div");
  row.className = "transcript__row";
  row.dataset.rowKey = "row-l";
  body.parentNode!.insertBefore(row, body);
  row.appendChild(body);
  const { transcriptSelectionStore } = await import("../lib/transcriptSelectionStore");
  const { projectTranscriptSelectableDom } = await import("../lib/transcriptSelectionDom");
  const projection = projectTranscriptSelectableDom(body);
  const rows = [{ rowKey: "row-l", sourceText: projection.text, contentRevision: 1, resolveText: async () => projection.text }];
  await act(async () => {
    transcriptSelectionStore.clear("test");
    transcriptSelectionStore.beginNative("tab-sel");
    transcriptSelectionStore.promoteToLogical("tab-sel", { rowKey: "row-l", textOffset: from, affinity: "forward" }, { rowKey: "row-l", textOffset: to, affinity: "forward" }, rows);
    transcriptSelectionStore.settleLogical();
    await drain();
  });
  return { transcriptSelectionStore, projection };
}

// H. 逻辑选区跨两个同名链接 → 目标不唯一，不挑文件；文本动作仍在。
{
  const h = install({
    markdown: "[主报告](D:/h/one.md) 和 [主报告](D:/h/two.md)",
    views: {
      "D:/h/one.md": { status: "exists", path: "D:\\h\\one.md", isDir: false, openable: true },
      "D:/h/two.md": { status: "exists", path: "D:\\h\\two.md", isDir: false, openable: true },
    },
  });
  await h.render();
  const text = h.window.document.querySelector(".msg__body")!.textContent ?? "";
  const start = text.indexOf("主报告");
  const end = text.lastIndexOf("主报告") + 3;
  const { transcriptSelectionStore } = await logicalSelect(h, start, end);
  eq(h.actionState(), "open", "H: a logical selection across two links opens the toolbar");
  eq(h.openPathButtons().length, 0, "H: spanning two links picks no file (never the first)");
  ok(h.toolbarButton("Explain") !== undefined, "H: text actions stay available for an ambiguous logical selection");
  await act(async () => { transcriptSelectionStore.clear("cleanup"); });
  await h.unmount();
}

// I. 选区存在时在链接上右键：出现的是文本右键菜单（复制/翻译/解释），不是链接
//    文件菜单——链接右键不得覆盖既有文本操作。无选区时仍是链接菜单。
{
  const h = install({
    markdown: "[主报告](D:/i/x.md)",
    views: { "D:/i/x.md": { status: "exists", path: "D:\\i\\x.md", isDir: false, openable: true } },
  });
  await h.render();
  const link = h.window.document.querySelector<HTMLAnchorElement>(".msg__body a.md-rich-link--local")!;
  const menus = () => Array.from(h.window.document.querySelectorAll<HTMLElement>('[role="menu"]'));
  const labels = () => menus().map((m) => Array.from(m.querySelectorAll('[role="menuitem"]')).map((r) => r.textContent ?? "").join("|")).join(" // ");

  // 无选区：链接自己的文件菜单。
  await act(async () => {
    link.dispatchEvent(new h.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 30, clientY: 30 }));
    await flushTimers();
  });
  ok(labels().includes("Copy file contents"), `I: without a selection the link menu appears (${labels()})`);
  await act(async () => { h.window.dispatchEvent(new h.window.KeyboardEvent("keydown", { key: "Escape" })); await flushTimers(); });

  // 有选区：文本菜单。
  const text = await labelNode(h, 0);
  h.select(text, 0, text, 3);
  await h.pointerUp(text);
  await act(async () => {
    link.dispatchEvent(new h.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 30, clientY: 30 }));
    await flushTimers();
  });
  ok(!labels().includes("Copy file contents"), `I: with a selection the link file menu does NOT appear (${labels()})`);
  ok(labels().includes("Translate") && labels().includes("Explain"), `I: with a selection the text context menu appears (${labels()})`);
  await h.unmount();
}

console.log(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
