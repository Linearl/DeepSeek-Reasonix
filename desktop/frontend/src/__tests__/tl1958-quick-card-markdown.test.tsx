// Run: node scripts/tsx-test.mjs src/__tests__/tl1958-quick-card-markdown.test.tsx
//
// tl1958 (补做 tl1930③): explain/translate quick-action result card renders
// Markdown through the shared main-conversation Markdown pipeline
// (Markdown -> MarkdownHistory -> lib/markdownPipeline + remarkLocalPathLinks
// + markdownComponents / RichMarkdownLink / CodeViewer).
//
// Acceptance coverage:
// 1. DOM-level rendering: **bold**, `inline code`, fenced code blocks, external
//    links, absolute local paths, workspace-relative paths (via tabId), and
//    unsafe URL sanitization.
// 2. Zero regression: plain text byte-identical textContent without spurious
//    tags; empty / loading / error / speak states unchanged.
// 3. Long fenced code blocks: contained inside the card without breaking
//    tl1949 viewport flip/clamp or tl1898r2 / tl1929 pointer drag.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

const dom = new JSDOM(
  '<!doctype html><html><body><div id="root"></div><div class="transcript"><div class="msg"><div class="msg__body"><p id="p1">Explainable selection text</p></div></div></div></body></html>',
  { url: "https://reasonix.local/" },
);
const { window } = dom;

class MockPointerEvent extends window.MouseEvent {
  pointerId: number;
  pointerType: string;
  constructor(type: string, init: MouseEventInit & { pointerId?: number; pointerType?: string } = {}) {
    super(type, init);
    this.pointerId = init.pointerId ?? 1;
    this.pointerType = init.pointerType ?? "mouse";
  }
}

Object.assign(globalThis, {
  window,
  document: window.document,
  Node: window.Node,
  Element: window.Element,
  HTMLElement: window.HTMLElement,
  Event: window.Event,
  MouseEvent: window.MouseEvent,
  KeyboardEvent: window.KeyboardEvent,
  PointerEvent: MockPointerEvent,
  requestAnimationFrame: (cb: FrameRequestCallback) => setTimeout(() => cb(Date.now()), 0),
  cancelAnimationFrame: (id: number) => clearTimeout(id),
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: window.navigator });
Object.assign(window, { PointerEvent: MockPointerEvent });

const openedPaths: string[] = [];
const browsedUrls: string[] = [];
const probeCalls: Array<{ tabId: string; path: string }> = [];
const probeMap: Record<string, string> = {};

(window as unknown as Record<string, unknown>).go = {
  main: {
    App: {
      OpenLocalPath: async (path: string) => {
        openedPaths.push(path);
      },
      ExternalOpeners: async () => ({
        openers: [{ id: "vscode", name: "VS Code", kind: "editor" as const }],
        preferred: "vscode",
      }),
      OpenLocalPathInExternalOpener: async () => {},
      RevealPath: async () => {},
      ResolveOpenablePathForTab: async (tabId: string, path: string) => {
        probeCalls.push({ tabId, path });
        return probeMap[`${tabId}:${path}`] ?? "";
      },
    },
  },
};
(window as unknown as Record<string, unknown>).runtime = {
  BrowserOpenURL: (url: string) => {
    browsedUrls.push(url);
  },
};

// Mock card box dimensions for tl1949 clamp / tl1898 drag checks.
const origGetBoundingClientRect = window.HTMLElement.prototype.getBoundingClientRect;
window.HTMLElement.prototype.getBoundingClientRect = function mockRect(this: HTMLElement) {
  if (this.classList?.contains("transcript-selection-result-card")) {
    const left = parseFloat(this.style.left || "0") || 0;
    const top = parseFloat(this.style.top || "0") || 0;
    return {
      x: left,
      y: top,
      left,
      top,
      right: left + 420,
      bottom: top + 280,
      width: 420,
      height: 280,
      toJSON: () => ({}),
    } as DOMRect;
  }
  return origGetBoundingClientRect.call(this);
};

Object.defineProperty(window, "innerWidth", { configurable: true, writable: true, value: 800 });
Object.defineProperty(window, "innerHeight", { configurable: true, writable: true, value: 600 });

let passed = 0;
let failed = 0;

function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) {
    ok(true, label);
  } else {
    ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
  }
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolveTimer) => setTimeout(resolveTimer, ms));
}

const { createElement } = await import("react");
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { preloadMarkdownHistory } = await import("../components/Markdown");
const {
  TranscriptSelectionMenu,
  QUICK_CARD_LONG_PRESS_MS,
} = await import("../components/TranscriptSelectionMenu");
const { LocaleProvider } = await import("../lib/i18n");
const { ToastProvider } = await import("../lib/toast");

await preloadMarkdownHistory();

async function flushAsync(rounds = 6): Promise<void> {
  for (let i = 0; i < rounds; i += 1) {
    await act(async () => {
      await sleep(5);
    });
  }
}

async function selectTargetAndOpenToolbar(rect = { left: 120, top: 100, right: 260, bottom: 118 }): Promise<void> {
  const p1 = window.document.getElementById("p1")!;
  const textNode = p1.firstChild!;
  const range = window.document.createRange();
  range.setStart(textNode, 0);
  range.setEnd(textNode, (textNode.textContent ?? "").length);
  const domRect = {
    x: rect.left,
    y: rect.top,
    left: rect.left,
    top: rect.top,
    right: rect.right,
    bottom: rect.bottom,
    width: rect.right - rect.left,
    height: rect.bottom - rect.top,
    toJSON: () => ({}),
  } as DOMRect;
  range.getBoundingClientRect = () => domRect;
  range.getClientRects = (() => {
    const list = [domRect] as unknown as DOMRectList;
    Object.defineProperty(list, "item", { value: (index: number) => (index === 0 ? domRect : null) });
    return list;
  }) as unknown as typeof range.getClientRects;
  const sel = window.document.getSelection()!;
  sel.removeAllRanges();
  sel.addRange(range);
  await act(async () => {
    p1.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, button: 0, clientX: rect.right, clientY: rect.bottom }));
    await sleep(10);
  });
}

function getToolbarButton(labelSubstr: string): HTMLButtonElement | undefined {
  return Array.from(window.document.querySelectorAll<HTMLButtonElement>(".transcript-selection-action button"))
    .find((btn) => btn.textContent?.includes(labelSubstr));
}

function getCard(): HTMLElement | null {
  return window.document.querySelector<HTMLElement>(".transcript-selection-result-card");
}

function getCardBody(): HTMLElement | null {
  return getCard()?.querySelector<HTMLElement>(".transcript-selection-result-card__body") ?? null;
}

const rootEl = window.document.getElementById("root")!;
const root = createRoot(rootEl);

async function mountMenu(
  runner: (action: string, text: string, contextText: string) => Promise<string>,
  tabId = "tab-md-1",
): Promise<void> {
  await act(async () => {
    root.render(
      createElement(
        LocaleProvider,
        null,
        createElement(
          ToastProvider,
          null,
          createElement(TranscriptSelectionMenu, {
            enabled: true,
            resetKey: tabId,
            tabId,
            onAddToChat: () => {},
            quickActionsEnabled: true,
            onQuickAction: runner,
          }),
        ),
      ),
    );
  });
  await flushAsync(2);
}

async function closeCardByEscape(): Promise<void> {
  await act(async () => {
    window.document.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    await sleep(10);
  });
}

process.stdout.write("\ntl1958 — quick-action card markdown rendering\n");

// ── 1. DOM-level Markdown rendering (explain + translate + links) ───────────
{
  openedPaths.length = 0;
  browsedUrls.length = 0;
  probeCalls.length = 0;
  const relPath = "desktop/frontend/src/components/TranscriptSelectionMenu.tsx";
  const resolvedAbs = "C:\\repo\\desktop\\frontend\\src\\components\\TranscriptSelectionMenu.tsx";
  const absPath = "C:\\Users\\yinji\\demo\\guide.md";
  probeMap[`tab-md-1:${relPath}`] = resolvedAbs;

  const mdExplain = [
    "这是 **核心概念** 的解释，调用 `useLayoutEffect` 完成测量。",
    "",
    "```ts",
    "const answer = 42;",
    "console.log(answer);",
    "```",
    "",
    "参考 [官方文档](https://example.com/docs/markdown) 与本地说明 " + absPath + " 以及 " + relPath + "。",
    "危险链接 [xss](javascript:alert(1)) 应被清洗。",
    "数据与脚本链接 [d](data:text/html,<b>hi</b>) 与 [v](vbscript:msgbox) 同样应被清洗。",
  ].join("\n");

  const mdTranslate = "翻译：**粗体术语** 对应 `inlineToken` 与 [参考页](https://example.com/zh)。";

  await mountMenu(async (action) => (action === "translate" ? mdTranslate : mdExplain));
  await selectTargetAndOpenToolbar();

  const explainBtn = getToolbarButton("Explain");
  ok(explainBtn != null, "toolbar exposes Explain button");
  await act(async () => {
    explainBtn!.click();
  });
  await flushAsync();

  const body = getCardBody();
  ok(body != null, "explain result card body mounts");
  eq(body?.dataset.state, "done", "explain result card reaches done state");
  ok(body?.querySelector(".md") != null, "explain card renders through main .md pipeline wrapper");

  // Bold
  const strongEl = body?.querySelector("strong");
  ok(strongEl != null, "explain renders **bold** as <strong>");
  eq(strongEl?.textContent, "核心概念", "<strong> contains exact bold text");
  eq(body?.textContent?.includes("**核心概念**"), false, "raw ** markers are not shown literally");

  // Inline code (outside <pre>)
  const inlineCodeEls = Array.from(body?.querySelectorAll("code") ?? []).filter((el) => !el.closest("pre"));
  ok(inlineCodeEls.length >= 1, "explain renders `inline code` as <code> outside <pre>");
  eq(inlineCodeEls[0]?.textContent, "useLayoutEffect", "inline <code> carries exact code text");
  eq(inlineCodeEls[0]?.classList.contains("md-code"), true, "inline <code> uses main .md-code class");

  // Fenced code block
  const preEl = body?.querySelector("pre");
  const fencedCodeEl = preEl?.querySelector("code");
  ok(preEl != null, "explain renders fenced code block as <pre>");
  ok(fencedCodeEl != null, "fenced <pre> contains <code>");
  ok(fencedCodeEl?.textContent?.includes("const answer = 42;") === true, "fenced code block preserves code text");
  eq(body?.textContent?.includes("```ts"), false, "raw ``` fence markers are not shown literally");

  // External link click -> BrowserOpenURL (same as main conversation)
  const extLink = body?.querySelector<HTMLAnchorElement>('a[href="https://example.com/docs/markdown"]');
  ok(extLink != null, "explain renders [label](url) as <a href=...>");
  eq(extLink?.textContent, "官方文档", "external link displays link label");
  if (extLink) {
    await act(async () => {
      extLink.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
      await sleep(5);
    });
  }
  eq(browsedUrls.length, 1, "clicking external link invokes BrowserOpenURL once");
  eq(browsedUrls[0], "https://example.com/docs/markdown", "BrowserOpenURL receives exact URL");
  ok(getCard() != null, "clicking link inside card does not dismiss card");

  // Absolute local path auto-linkified by remarkLocalPathLinks -> OpenLocalPath
  const localLinks = Array.from(body?.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local") ?? []);
  const absLink = localLinks.find((a) => a.textContent?.includes("guide.md"));
  ok(absLink != null, "remarkLocalPathLinks linkifies absolute Windows path into .md-rich-link--local");
  if (absLink) {
    await act(async () => {
      absLink.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
      await sleep(5);
    });
  }
  eq(openedPaths[0], "C:/Users/yinji/demo/guide.md", "clicking absolute local path calls OpenLocalPath with normalized local path");

  // Workspace-relative path resolved via MarkdownImageTabContext(tabId) -> OpenLocalPath
  ok(
    probeCalls.some((call) => call.tabId === "tab-md-1" && call.path === relPath),
    "workspace-relative path probes ResolveOpenablePathForTab with card tabId",
  );
  const relLink = localLinks.find((a) => a.textContent?.includes("TranscriptSelectionMenu.tsx"));
  ok(relLink != null, "workspace-relative path renders as clickable .md-rich-link--local chip");
  if (relLink) {
    await act(async () => {
      relLink.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
      await sleep(5);
    });
  }
  eq(
    openedPaths[1],
    "C:/repo/desktop/frontend/src/components/TranscriptSelectionMenu.tsx",
    "clicking workspace-relative path calls OpenLocalPath with resolved path",
  );

  // Unsafe javascript:/data:/vbscript: URLs sanitized by markdownUrlTransform
  // (tl1972 #346: 断言面从单 scheme 补全为三种危险 scheme——生产侧清洗器是
  // 白名单式，这三种本就都清空；补全后查询不再判「incomplete check」)
  const allAnchors = Array.from(body?.querySelectorAll<HTMLAnchorElement>("a") ?? []);
  const unsafeHrefPrefixes = ["javascript:", "data:", "vbscript:"];
  eq(
    allAnchors.some((a) => unsafeHrefPrefixes.some((p) => (a.getAttribute("href") ?? "").toLowerCase().startsWith(p))),
    false,
    "unsafe javascript:/data:/vbscript: hrefs are sanitized out",
  );

  // Translate action also renders Markdown
  await closeCardByEscape();
  await selectTargetAndOpenToolbar();
  const translateBtn = getToolbarButton("Translate");
  ok(translateBtn != null, "toolbar exposes Translate button");
  await act(async () => {
    translateBtn!.click();
  });
  await flushAsync();
  const tBody = getCardBody();
  eq(tBody?.querySelector("strong")?.textContent, "粗体术语", "translate renders **bold** as <strong>");
  eq(tBody?.querySelector("code.md-code")?.textContent, "inlineToken", "translate renders `inline code` as <code>");
  ok(tBody?.querySelector('a[href="https://example.com/zh"]') != null, "translate renders [link](url) as <a>");

  await closeCardByEscape();
}

// ── 2. Zero regression: plain text byte-identical + empty / loading / error / speak ─
{
  // 2a. Single-line plain text
  const plainSingle = "这是一段纯文本解释，没有任何标记。";
  await mountMenu(async () => plainSingle);
  await selectTargetAndOpenToolbar();
  await act(async () => {
    getToolbarButton("Explain")!.click();
  });
  await flushAsync();
  const body1 = getCardBody();
  eq(body1?.dataset.state, "done", "plain single-line reaches done state");
  eq(body1?.textContent, plainSingle, "plain single-line textContent is byte-identical to raw output");
  eq(body1?.querySelectorAll("strong, code, pre, a").length, 0, "plain single-line renders zero markdown tags");
  await closeCardByEscape();

  // 2b. Multi-line plain text (single newline)
  const plainMulti = "第一行说明\n第二行补充";
  await mountMenu(async () => plainMulti);
  await selectTargetAndOpenToolbar();
  await act(async () => {
    getToolbarButton("Translate")!.click();
  });
  await flushAsync();
  const body2 = getCardBody();
  eq(body2?.textContent, plainMulti, "plain multi-line textContent is byte-identical to raw output");
  eq(body2?.querySelectorAll("strong, code, pre, a").length, 0, "plain multi-line renders zero markdown tags");
  await closeCardByEscape();

  // 2c. Empty result -> fallback text intact
  await mountMenu(async () => "");
  await selectTargetAndOpenToolbar();
  await act(async () => {
    getToolbarButton("Explain")!.click();
  });
  await flushAsync();
  const bodyEmpty = getCardBody();
  eq(bodyEmpty?.dataset.state, "done", "empty result keeps done state");
  eq(bodyEmpty?.textContent, "(no result)", "empty result displays exact fallback notice");
  eq(bodyEmpty?.querySelectorAll("strong, code, pre, a").length, 0, "empty result has zero markdown tags");
  await closeCardByEscape();

  // 2d. Loading state -> plain thinking notice, no .md wrapper
  let resolvePending: ((value: string) => void) | null = null;
  await mountMenu(
    () => new Promise<string>((resolvePromise) => {
      resolvePending = resolvePromise;
    }),
  );
  await selectTargetAndOpenToolbar();
  await act(async () => {
    getToolbarButton("Explain")!.click();
    await sleep(5);
  });
  const bodyLoading = getCardBody();
  eq(bodyLoading?.dataset.state, "loading", "pending promise keeps loading state");
  ok((bodyLoading?.textContent ?? "").length > 0, "loading state displays thinking text");
  eq(bodyLoading?.querySelector(".md"), null, "loading state does not mount .md wrapper");
  await act(async () => {
    resolvePending?.("done");
  });
  await flushAsync();
  await closeCardByEscape();

  // 2e. Error state -> plain error notice, no .md wrapper
  await mountMenu(async () => {
    throw new Error("boom");
  });
  await selectTargetAndOpenToolbar();
  await act(async () => {
    getToolbarButton("Explain")!.click();
  });
  await flushAsync();
  const bodyErr = getCardBody();
  eq(bodyErr?.dataset.state, "error", "rejected promise keeps error state");
  ok(bodyErr?.textContent?.includes("failed") === true, "error state shows failure text");
  eq(bodyErr?.querySelector(".md"), null, "error state does not mount .md wrapper");
  await closeCardByEscape();

  // 2f. Speak state -> plain notice, no .md wrapper
  delete (window as unknown as Record<string, unknown>).speechSynthesis;
  await selectTargetAndOpenToolbar();
  await act(async () => {
    getToolbarButton("Read aloud")!.click();
  });
  await flushAsync(2);
  const bodySpeakErr = getCardBody();
  eq(bodySpeakErr?.dataset.state, "error", "speak unsupported keeps error state");
  eq(bodySpeakErr?.querySelector(".md"), null, "speak card does not mount .md wrapper");
  await closeCardByEscape();
}

// ── 3. Long fenced code block containment + tl1949 clamp + tl1898r2 drag ────
{
  const longLine = "const veryLongIdentifier = \"" + "x".repeat(240) + "\";";
  const tallLines = Array.from({ length: 24 }, (_, idx) => `const line_${idx + 1} = ${idx + 1};`).join("\n");
  const longCodeMd = [
    "**长代码示例**，含 [链接](https://example.com/long)：",
    "",
    "```ts",
    longLine,
    tallLines,
    "```",
  ].join("\n");

  await mountMenu(async () => longCodeMd);
  // Anchor near bottom-right of 800x600 viewport to verify tl1949 flip/clamp.
  await selectTargetAndOpenToolbar({ left: 680, top: 500, right: 760, bottom: 512 });
  await act(async () => {
    getToolbarButton("Explain")!.click();
  });
  await flushAsync();

  const card = getCard()!;
  const body = getCardBody()!;
  ok(card != null, "long code block card opens");
  ok(body.querySelector(".code-block pre code") != null, "long code block renders inside .code-block pre code");

  const initLeft = parseFloat(card.style.left);
  const initTop = parseFloat(card.style.top);
  ok(initLeft >= 8 && initLeft + 420 <= 800 - 8, `long code card clamps left inside 800px viewport (left=${initLeft})`);
  ok(initTop >= 8 && initTop + 280 <= 600 - 8, `long code card flips/clamps top inside 600px viewport (top=${initTop})`);

  // Clicking/pressing on a Markdown <a> inside the card never starts drag.
  const mdLink = body.querySelector<HTMLAnchorElement>('a[href="https://example.com/long"]');
  ok(mdLink != null, "long code card exposes markdown link");
  if (mdLink) {
    await act(async () => {
      mdLink.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 50, pointerType: "mouse", clientX: 200, clientY: 200 }));
      await sleep(QUICK_CARD_LONG_PRESS_MS + 30);
    });
  }
  eq(card.dataset.dragging, undefined, "pressing markdown <a> inside card does not start drag");
  if (mdLink) {
    await act(async () => {
      window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 50, pointerType: "mouse", clientX: 200, clientY: 200 }));
    });
  }

  // tl1898r2: head immediate mouse drag still moves and clamps the card.
  const head = card.querySelector<HTMLElement>(".transcript-selection-result-card__head")!;
  const dragStartLeft = parseFloat(card.style.left);
  const dragStartTop = parseFloat(card.style.top);
  await act(async () => {
    head.dispatchEvent(new MockPointerEvent("pointerdown", { bubbles: true, button: 0, pointerId: 51, pointerType: "mouse", clientX: 250, clientY: 160 }));
    window.dispatchEvent(new MockPointerEvent("pointermove", { bubbles: true, pointerId: 51, pointerType: "mouse", clientX: 210, clientY: 190 }));
  });
  eq(card.dataset.dragging, "true", "head immediate mouse drag still activates with markdown code block body");
  eq(parseFloat(card.style.left), dragStartLeft - 40, "head drag updates left by -40px");
  eq(parseFloat(card.style.top), dragStartTop + 30, "head drag updates top by +30px");
  await act(async () => {
    window.dispatchEvent(new MockPointerEvent("pointerup", { bubbles: true, pointerId: 51, pointerType: "mouse", clientX: 210, clientY: 190 }));
  });
  eq(card.dataset.dragging, undefined, "head drag pointerup clears dragging state");

  // CSS containment contract in styles.css
  const testDir = dirname(fileURLToPath(import.meta.url));
  const css = readFileSync(resolve(testDir, "../styles.css"), "utf8").replace(/\/\*[\s\S]*?\*\//g, "");
  function blockOf(selector: string): string {
    const start = css.indexOf(selector);
    if (start < 0) return "";
    const open = css.indexOf("{", start);
    if (open < 0) return "";
    let depth = 0;
    for (let i = open; i < css.length; i += 1) {
      if (css[i] === "{") depth += 1;
      else if (css[i] === "}") {
        depth -= 1;
        if (depth === 0) return css.slice(open + 1, i);
      }
    }
    return "";
  }
  const bodyCss = blockOf(".transcript-selection-result-card__body {");
  const mdCss = blockOf(".transcript-selection-result-card__body > .md {");
  const mdChildrenCss = blockOf(".transcript-selection-result-card__body > .md > * {");
  const preCss = blockOf(".transcript-selection-result-card__body > .md pre.code {");
  ok(/\bmin-width:\s*0\b/.test(bodyCss) && /\boverflow-y:\s*auto\b/.test(bodyCss), "CSS: card body keeps min-width:0 and overflow-y:auto");
  ok(/\bmax-width:\s*100%/.test(mdCss) && /\bwhite-space:\s*normal\b/.test(mdCss), "CSS: card .md enforces max-width:100% and white-space:normal");
  ok(/\bcontent-visibility:\s*visible\b/.test(mdChildrenCss), "CSS: card .md children disable content-visibility:auto to avoid height drift");
  ok(/\bmax-width:\s*100%/.test(preCss) && /\boverflow-x:\s*auto\b/.test(preCss) && /\bmax-height:/.test(preCss), "CSS: card pre.code caps width/height and scrolls horizontally inside itself");

  await closeCardByEscape();
}

await act(async () => {
  root.unmount();
});
dom.window.close();

process.stdout.write(`\n${passed} passed, ${failed} failed, ${passed + failed} total\n`);
if (failed > 0) process.exit(1);
