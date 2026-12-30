// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2407-openwith-submenu.test.tsx
//
// tl2407: the local-path chip context menu used to splice "separator + N
// openers" INTO the middle of the level-1 menu once the async opener
// discovery returned — "Reveal in file manager" jumped from row 2 to row 6
// while the user's pointer was travelling toward it (mis-clicks into an
// editor). The fix moves the openers into a "Open with ▸" submenu (ContextMenu
// type:"submenu", tl 1168 contract) so the level-1 menu is a FIXED row set
// (tl2573 added a seventh row "Copy file contents"; the position contract is
// unchanged):
//
//   open default / reveal in file manager / Open with ▸ / ── / copy path / copy file contents / save as
//
// The submenu body has three states keyed off the discovery lifecycle:
// pending → disabled "Searching…"; failed or empty → disabled "No other
// applications found"; ready → the non-file-manager openers (backend order).
// Discovery results live in a module-level shared cache (TTL mirrors the
// backend catalog TTL, 15s) so sibling chips do not re-fire the IPC.
//
// Sections:
// - A1+B1: level-1 geometry snapshot before/after an 800ms-delayed discovery
//   (deterministic per-row rect stubs make "rows did not move" observable in
//   JSDOM — the rect function recomputes the row's live DOM index, so an
//   inserted row shifts every later row's recorded top);
// - A2: reveal is ALWAYS row 2 (pending and resolved) and routes to RevealPath;
// - A3: submenu body equals the backend list minus file-manager entries, in
//   backend order; selecting a leaf calls OpenLocalPathInExternalOpener(path,
//   id) and closes the whole menu; hover-dwell / click / ArrowRight all expand;
// - A4+B2: the three submenu states (pending / empty / rejected) never change
//   the level-1 row count and never hide the "Open with" entry; a rejection
//   must not surface an unhandled rejection;
// - A5: keyboard contract (→ enters, ← returns with focus on the trigger row,
//   Escape closes the whole chain) — the ContextMenu tl 1168 implementation is
//   reused untouched;
// - shared cache: a second chip's right-click within the TTL does not re-fire
//   ExternalOpeners; after TTL expiry it does;
// - B3: the relative-path chip (resolved through ResolveOpenablePathForTab)
//   renders the exact same fixed level-1 structure as the absolute-path chip.

import { readFileSync } from "node:fs";
import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "https://reasonix.local/" });
const { window } = dom;

(globalThis as Record<string, unknown>).window = window;
(globalThis as Record<string, unknown>).document = window.document;
(globalThis as Record<string, unknown>).HTMLElement = window.HTMLElement;
(globalThis as Record<string, unknown>).MouseEvent = window.MouseEvent;
(globalThis as Record<string, unknown>).KeyboardEvent = window.KeyboardEvent;
(globalThis as Record<string, unknown>).Node = window.Node;
(globalThis as Record<string, unknown>).Element = window.Element;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: window.navigator });
(globalThis as Record<string, unknown>).IS_REACT_ACT_ENVIRONMENT = true;

// ── Bridge mocks ────────────────────────────────────────────────────────────
type MockOpener = { id: string; name: string; kind: "editor" | "terminal" | "file-manager" };
const FOUR_OPENERS: MockOpener[] = [
  { id: "vscode", name: "VS Code", kind: "editor" },
  { id: "wt", name: "Windows Terminal", kind: "terminal" },
  { id: "pwsh", name: "PowerShell", kind: "terminal" },
  { id: "cmd", name: "Command Prompt", kind: "terminal" },
];
const FIVE_WITH_FILE_MANAGER: MockOpener[] = [
  ...FOUR_OPENERS.slice(0, 2),
  { id: "explorer", name: "File Explorer", kind: "file-manager" },
  ...FOUR_OPENERS.slice(2),
];

let openersCalls = 0;
let openersList: MockOpener[] = FOUR_OPENERS;
// hang → returns a promise resolved manually; delay → resolves after delayMs.
let openersMode: "ok" | "hang" | "reject" | "delay" | "empty" = "ok";
let openersDelayMs = 0;
let hangResolve: ((value: { openers: MockOpener[]; preferred: string }) => void) | null = null;
const openedWith: Array<[string, string]> = [];
const revealed: string[] = [];
const opened: string[] = [];
const probeMap: Record<string, string> = {};
let unhandledRejections = 0;
process.on("unhandledRejection", () => { unhandledRejections += 1; });

(window as unknown as Record<string, unknown>).go = {
  main: {
    App: {
      OpenLocalPath: async (path: string) => { opened.push(path); },
      ExternalOpeners: async (): Promise<{ openers: MockOpener[]; preferred: string }> => {
        openersCalls += 1;
        if (openersMode === "hang") {
          return new Promise((resolve) => { hangResolve = resolve; });
        }
        if (openersMode === "delay") {
          await new Promise((resolve) => setTimeout(resolve, openersDelayMs));
        }
        if (openersMode === "reject") {
          throw new Error("discovery exploded");
        }
        if (openersMode === "empty") {
          return { openers: [], preferred: "" };
        }
        return { openers: openersList, preferred: openersList[0]?.id ?? "" };
      },
      OpenLocalPathInExternalOpener: async (path: string, id: string) => {
        openedWith.push([path, id]);
      },
      RevealPath: async (path: string) => { revealed.push(path); },
      SaveLocalPathAs: async () => null,
      ResolveOpenablePathForTab: async (_tabID: string, path: string) => probeMap[path] ?? "",
    },
  },
};
(window as unknown as Record<string, unknown>).runtime = { BrowserOpenURL: (url: string) => { void url; } };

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
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

// ── Deterministic row geometry ──────────────────────────────────────────────
// JSDOM has no layout (every rect is 0), which would make "rows did not move"
// vacuously true. Stub each direct child row of the menu panel with a rect
// that DERIVES from the row's live DOM index: when tl2407's regression shape
// (rows spliced into the middle) appears, the later rows' tops shift and the
// before/after snapshots diverge — a real assertion, not a zero-equals-zero.
type RowSnapshot = { role: string; text: string; top: number; left: number; height: number };
function stubRowGeometry(menu: Element): void {
  for (const row of Array.from(menu.children)) {
    Object.defineProperty(row, "getBoundingClientRect", {
      configurable: true,
      value: function(this: Element) {
        const parent = this.parentElement;
        const index = parent ? Array.prototype.indexOf.call(parent.children, this) : 0;
        return {
          x: 40, y: index * 32, top: index * 32, left: 40,
          width: 220, height: 28, bottom: index * 32 + 28, right: 260,
          toJSON: () => ({}),
        };
      },
    });
  }
}
function snapshotLevel1(menu: Element): RowSnapshot[] {
  return Array.from(menu.children).map((row) => {
    const rect = row.getBoundingClientRect();
    return {
      role: row.getAttribute("role") ?? row.tagName.toLowerCase(),
      text: row.textContent ?? "",
      top: rect.top,
      left: rect.left,
      height: rect.height,
    };
  });
}
function rowsEqual(a: RowSnapshot[], b: RowSnapshot[]): boolean {
  return a.length === b.length && a.every((row, i) =>
    row.role === b[i].role && row.text === b[i].text && row.top === b[i].top && row.left === b[i].left && row.height === b[i].height,
  );
}
// tl2573: a seventh fixed row "Copy file contents" joins the level-1 menu
// between copy-path and save-as; the fixed-position contract is unchanged.
const EXPECTED_FIXED_ROWS: Array<{ role: string; text: string }> = [
  { role: "menuitem", text: "Open with default application" },
  { role: "menuitem", text: "Reveal in file manager" },
  { role: "menuitem", text: "Open with" },
  { role: "separator", text: "" },
  { role: "menuitem", text: "Copy path" },
  { role: "menuitem", text: "Copy file contents" },
  { role: "menuitem", text: "Save as…" },
];
function assertFixedLevel1(menu: Element, label: string): void {
  const rows = Array.from(menu.children);
  eq(rows.length, 7, `${label}: the level-1 menu is exactly 7 rows`);
  EXPECTED_FIXED_ROWS.forEach((expected, i) => {
    const row = rows[i];
    ok(row !== undefined
      && (row.getAttribute("role") ?? row.tagName.toLowerCase()) === expected.role
      && (row.textContent ?? "").includes(expected.text),
      `${label}: row ${i + 1} is "${expected.text}"`);
  if (expected.text === "Open with") {
    ok(row !== undefined && row.getAttribute("aria-haspopup") === "menu",
      `${label}: row 3 is the submenu trigger (aria-haspopup=menu)`);
  }
  });
}

// ── Render harness ──────────────────────────────────────────────────────────
const flush = (): Promise<void> => new Promise((resolve) => setTimeout(resolve, 0));
async function settle(ms: number): Promise<void> {
  await new Promise((resolve) => setTimeout(resolve, ms));
}
function rootPanel(): HTMLElement | null {
  return document.querySelector<HTMLElement>(".context-menu:not(.context-menu--flyout)");
}
function flyoutPanel(): HTMLElement | null {
  return document.querySelector<HTMLElement>(".context-menu--flyout");
}
function level1Rows(menu: Element): HTMLElement[] {
  return Array.from(menu.querySelectorAll<HTMLElement>(":scope > button[role='menuitem']"));
}
function rowByLabel(menu: Element, label: string): HTMLElement | undefined {
  return level1Rows(menu).find((row) => (row.textContent ?? "").includes(label));
}
// The submenu trigger is the ONLY level-1 row carrying aria-haspopup="menu";
// label substrings are ambiguous ("Open with default application" contains
// "Open with"), so every lookup of the tl2407 row goes through this.
function submenuRow(menu: Element): HTMLElement | undefined {
  return level1Rows(menu).find((row) => row.getAttribute("aria-haspopup") === "menu");
}
function flyoutLeaves(panel: HTMLElement | null): HTMLButtonElement[] {
  // A null panel must degrade to "no leaves" (red assertions), never a crash —
  // the pre-fix implementation has no flyout at all.
  return panel ? Array.from(panel.querySelectorAll<HTMLButtonElement>(":scope > button[role='menuitem']")) : [];
}
function hoverEnter(el: HTMLElement): void {
  el.dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true, cancelable: true }));
}
function pressKey(el: HTMLElement, key: string): void {
  el.dispatchEvent(new window.KeyboardEvent("keydown", { key, bubbles: true, cancelable: true }));
}

const { createElement } = await import("react");
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { default: ReactMarkdown, defaultUrlTransform } = await import("react-markdown");
type MarkdownExtraProps = import("react-markdown").ExtraProps;
const { default: remarkGfm } = await import("remark-gfm");
const { remarkLocalPathLinks, relativePathFromHref } = await import("../lib/localPathLinks");
const { localPathFromHref, RichMarkdownLink } = await import("../components/githubLink");
const { ToastProvider } = await import("../lib/toast");
const { preloadLocale } = await import("../lib/i18n");
const { MarkdownImageTabContext } = await import("../components/MarkdownImageContext");

await preloadLocale("en");

const markdownUrlTransform = (value: string) =>
  localPathFromHref(value) !== null || relativePathFromHref(value) !== null
    ? value
    : defaultUrlTransform(value);
// Wrap RichMarkdownLink in a props adapter whose parameter shape matches
// what react-markdown actually passes (anchor attributes + ExtraProps) — the
// component's own narrower props signature is contravariance-incompatible
// with the Components type (the same shape tsc registers as TS2769 debt in
// other test files; here it is typed away instead of baselined).
const components = {
  a: (props: import("react").ComponentPropsWithoutRef<"a"> & MarkdownExtraProps) =>
    createElement(RichMarkdownLink, { href: props.href, children: props.children }),
};

interface Handle { unmount: () => Promise<void> }
async function renderChip(
  markdown: string,
  opts: { tabId?: string } = {},
): Promise<{ chip: HTMLAnchorElement } & Handle> {
  window.document.body.innerHTML = "";
  const container = window.document.createElement("div");
  window.document.body.appendChild(container);
  const root = createRoot(container);
  const markdownElement = createElement(
    ReactMarkdown,
    { remarkPlugins: [remarkGfm, remarkLocalPathLinks], urlTransform: markdownUrlTransform, components },
    markdown,
  );
  const tree = opts.tabId !== undefined
    ? createElement(MarkdownImageTabContext.Provider, { value: opts.tabId }, markdownElement)
    : markdownElement;
  await act(async () => {
    root.render(createElement(ToastProvider, null, tree));
  });
  const chip = container.querySelector<HTMLAnchorElement>("a.md-rich-link--local");
  if (!chip) throw new Error(`no local-path chip rendered for: ${markdown}`);
  async function unmount() {
    await act(async () => { root.unmount(); });
    container.remove();
  }
  return { chip, unmount };
}
async function rightClick(chip: HTMLAnchorElement): Promise<void> {
  await act(async () => {
    chip.dispatchEvent(new window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 60 }));
    await flush();
  });
}
// Reset the module-level shared cache between cases: the cache clock is
// Date.now-based, so shifting the test clock past the TTL expires it. Shift
// must exceed the cache TTL (15s in the implementation under test).
let clockShiftMs = 0;
const realDateNow = Date.now.bind(Date);
Date.now = () => realDateNow() + clockShiftMs;
function expireOpenersCache(): void {
  clockShiftMs += 20_000;
}
function resetMocks(): void {
  openersCalls = 0;
  openersList = FOUR_OPENERS;
  openersMode = "ok";
  openersDelayMs = 0;
  hangResolve = null;
  openedWith.length = 0;
  revealed.length = 0;
  opened.length = 0;
  expireOpenersCache();
}

console.log("\ntl2407 A1+B1 — level-1 menu is fixed across an 800ms-delayed discovery");
{
  resetMocks();
  openersMode = "delay";
  openersDelayMs = 800;
  const { chip, unmount } = await renderChip("文件在 D:\\报告\\demo.md 已生成");
  await rightClick(chip);
  const menu = rootPanel();
  ok(menu !== null, "the context menu opens immediately (discovery still in flight)");
  assertFixedLevel1(menu!, "pending");
  ok(!(menu!.textContent ?? "").includes("Open in VS Code"),
    "B1: no 'Open in …' opener label at level 1 while discovery is in flight");
  stubRowGeometry(menu!);
  const before = snapshotLevel1(menu!);
  eq(before.length, 7, "B1: snapshot captured 7 rows (6 items + separator)");

  await act(async () => {
    await settle(900);
  });
  ok(openersCalls === 1, "the delayed discovery fired exactly once");
  const after = snapshotLevel1(menu!);
  ok(rowsEqual(before, after), "A1/B1: every level-1 row (role/text/top/left/height) is identical before and after the discovery returns");
  assertFixedLevel1(menu!, "resolved");
  ok(!(menu!.textContent ?? "").includes("Open in VS Code"),
    "A1/B1: still no opener label at level 1 after 4 openers arrived");

  // A2: reveal is row 2 in both phases and routes to RevealPath.
  const revealPending = level1Rows(menu!)[1];
  ok((revealPending?.textContent ?? "").includes("Reveal in file manager"), "A2: reveal is level-1 row 2 (resolved phase)");
  await act(async () => {
    const revealRow = rowByLabel(menu!, "Reveal in file manager") ?? level1Rows(menu!)[0];
    (revealRow).dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
    await flush();
  });
  eq(JSON.stringify(revealed), JSON.stringify(["D:/报告/demo.md"]), "A2: reveal click routes RevealPath with the decoded path");
  await unmount();
}

console.log("\ntl2407 A2 — reveal stays row 2 during the pending phase too");
{
  resetMocks();
  openersMode = "hang";
  const { chip, unmount } = await renderChip("see file:///D:/hang/reveal-row.md done");
  await rightClick(chip);
  const menu = rootPanel()!;
  assertFixedLevel1(menu, "hang");
  const revealRow = level1Rows(menu)[1];
  ok((revealRow?.textContent ?? "").includes("Reveal in file manager"), "A2: reveal is level-1 row 2 while discovery hangs");
  // Fold the menu before resolving the hang so later cases start clean.
  await act(async () => {
    hangResolve?.({ openers: openersList, preferred: "vscode" });
    await flush();
  });
  await unmount();
}

console.log("\ntl2407 A3 — submenu body, filtering, selection, and the three expansion gestures");
{
  resetMocks();
  openersList = FIVE_WITH_FILE_MANAGER; // 4 usable + 1 file-manager (filtered out)
  const { chip, unmount } = await renderChip("[过滤口径](file:///D:/filter/scope.md)");
  await rightClick(chip);
  const menu = rootPanel()!;

  // Hover dwell expands (tl 1168 timing: MENU_HOVER_OPEN_DELAY_MS + margin).
  await act(async () => {
    hoverEnter(submenuRow(menu) ?? menu);
    await settle(400);
  });
  let fly = flyoutPanel();
  ok(fly !== null, "hover-dwell on 'Open with' expands the flyout");
  const leafLabels = flyoutLeaves(fly).map((leaf) => leaf.textContent ?? "");
  eq(JSON.stringify(leafLabels), JSON.stringify([
    "Open in VS Code",
    "Open in Windows Terminal",
    "Open in PowerShell",
    "Open in Command Prompt",
  ]), "A3: submenu lists exactly the non-file-manager openers in backend order");
  ok(!(fly?.textContent ?? "").includes("File Explorer"), "A3: the file-manager opener is filtered out of the submenu");

  // Selection closes the whole menu and routes the call.
  const vscodeLeaf = flyoutLeaves(fly).find((leaf) => (leaf.textContent ?? "").includes("VS Code"));
  await act(async () => {
    vscodeLeaf?.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
    await flush();
  });
  eq(JSON.stringify(openedWith), JSON.stringify([["D:/filter/scope.md", "vscode"]]), "A3: leaf click calls OpenLocalPathInExternalOpener(path, id)");
  ok(rootPanel() === null && flyoutPanel() === null, "A3: selecting a leaf closes the whole menu chain");

  // Re-open: click gesture expands.
  await rightClick(chip);
  const menu2 = rootPanel()!;
  const openWithRow = submenuRow(menu2) ?? menu2;
  await act(async () => {
    openWithRow.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
    await flush();
  });
  ok(flyoutPanel() !== null, "A3: clicking the 'Open with' row expands the flyout (tap path)");
  await act(async () => {
    openWithRow.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
    await flush();
  });
  ok(flyoutPanel() === null, "A3: clicking again collapses the flyout");

  // → expands with focus on the first leaf; ← folds and refocuses the row.
  const trigger = submenuRow(menu2) ?? menu2;
  await act(async () => {
    trigger.focus();
    pressKey(trigger, "ArrowRight");
    await flush();
  });
  const fly2 = flyoutPanel();
  ok(fly2 !== null, "A3/A5: ArrowRight expands the flyout");
  const firstLeaf = fly2?.querySelector<HTMLElement>("button[role='menuitem']:not(:disabled)") ?? null;
  ok(firstLeaf !== null && document.activeElement === firstLeaf, "A5: focus lands on the first enabled leaf");
  await act(async () => {
    pressKey(firstLeaf ?? trigger, "ArrowLeft");
    await flush();
  });
  ok(flyoutPanel() === null, "A5: ArrowLeft folds the flyout back to level 1");
  ok(document.activeElement === trigger, "A5: focus returns to the 'Open with' row");

  // Escape closes the whole chain.
  await act(async () => {
    pressKey(trigger, "ArrowRight");
    await flush();
    pressKey(flyoutPanel()?.querySelector<HTMLElement>("button[role='menuitem']") ?? trigger, "Escape");
    await flush();
  });
  ok(rootPanel() === null && flyoutPanel() === null, "A5: Escape closes the whole chain");
  await unmount();
}

console.log("\ntl2407 A4+B2 — the three submenu states keep level 1 fixed");
{
  // (a) pending (hang): disabled searching placeholder.
  resetMocks();
  openersMode = "hang";
  const { chip, unmount } = await renderChip("[pending](file:///D:/state/pending.md)");
  await rightClick(chip);
  let menu = rootPanel()!;
  assertFixedLevel1(menu, "pending state");
  await act(async () => {
    hoverEnter(submenuRow(menu) ?? menu);
    await settle(400);
  });
  let fly = flyoutPanel();
  ok(fly !== null, "pending: the submenu still expands");
  const searching = flyoutLeaves(fly!)[0];
  ok((searching?.textContent ?? "").includes("Searching for available apps…"), "A4: pending shows the searching placeholder");
  ok(searching?.disabled === true, "A4: the searching placeholder is disabled");
  await act(async () => {
    hangResolve?.({ openers: [], preferred: "" });
    await flush();
  });
  await unmount();

  // (b) resolved-empty: disabled "none found" placeholder.
  resetMocks();
  openersMode = "empty";
  const { chip: chipB, unmount: unmountB } = await renderChip("[empty](file:///D:/state/empty.md)");
  await rightClick(chipB);
  menu = rootPanel()!;
  assertFixedLevel1(menu, "empty state");
  await act(async () => {
    hoverEnter(submenuRow(menu) ?? menu);
    await settle(400);
  });
  fly = flyoutPanel();
  const noneFound = flyoutLeaves(fly!)[0];
  ok((noneFound?.textContent ?? "").includes("No other applications found"), "A4: empty result shows the none-found placeholder");
  ok(noneFound?.disabled === true, "A4: the none-found placeholder is disabled");
  await unmountB();

  // (c) rejected: same placeholder, level 1 intact, no unhandled rejection.
  const rejectionsBefore = unhandledRejections;
  resetMocks();
  openersMode = "reject";
  const { chip: chipC, unmount: unmountC } = await renderChip("[rejected](file:///D:/state/rejected.md)");
  await rightClick(chipC);
  menu = rootPanel()!;
  assertFixedLevel1(menu, "rejected state");
  ok(submenuRow(menu) !== undefined && (submenuRow(menu)!.textContent ?? "").startsWith("Open with"),
    "B2: the 'Open with' submenu entry survives a failed discovery");
  await act(async () => {
    hoverEnter(submenuRow(menu) ?? menu);
    await settle(400);
  });
  fly = flyoutPanel();
  const rejectedPlaceholder = flyoutLeaves(fly!)[0];
  ok((rejectedPlaceholder?.textContent ?? "").includes("No other applications found"), "A4: rejected discovery shows the none-found placeholder");
  ok(rejectedPlaceholder?.disabled === true, "A4: the rejected placeholder is disabled");
  await act(async () => { await flush(); });
  eq(unhandledRejections, rejectionsBefore, "A4: the rejection does not surface as an unhandled rejection");
  await unmountC();
}

console.log("\ntl2407 shared cache — sibling chips reuse one discovery within the TTL");
{
  resetMocks();
  const { chip, unmount } = await renderChip("第一份 D:\\cache\\a.md 与第二份 file:///D:/cache/b.md 在同一段");
  const chips = Array.from(window.document.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local"));
  eq(chips.length, 2, "two chips rendered");
  await rightClick(chip);
  await act(async () => { await settle(30); });
  eq(openersCalls, 1, "the first right-click fires one discovery");
  // Escape closes chip A's menu, then chip B right-clicks.
  await act(async () => {
    window.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape" }));
    await flush();
  });
  await rightClick(chips[1]);
  await act(async () => { await settle(30); });
  eq(openersCalls, 1, "a sibling chip's right-click within the TTL reuses the shared cache (no second IPC)");
  // TTL expiry forces a fresh discovery.
  expireOpenersCache();
  await act(async () => {
    window.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape" }));
    await flush();
  });
  await rightClick(chips[1]);
  await act(async () => { await settle(30); });
  eq(openersCalls, 2, "after the TTL expires the next right-click re-discovers");
  await unmount();
}

console.log("\ntl2407 B3 — the relative-path chip renders the same fixed level-1 structure");
{
  resetMocks();
  probeMap["docs/design/tl2407.md"] = "D:/ws/docs/design/tl2407.md";
  const { chip, unmount } = await renderChip("设计见 docs/design/tl2407.md 先看", { tabId: "tab-tl2407" });
  await act(async () => { await settle(20); });
  const resolved = Array.from(window.document.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local"));
  ok(resolved.length === 1 && (resolved[0].getAttribute("href") ?? "").startsWith("file:///D:/ws/"),
    "B3: the relative chip upgraded to the resolved local chip");
  await rightClick(chip);
  const menu = rootPanel()!;
  const rows = snapshotLevel1(menu);
  stubRowGeometry(menu);
  const stubbed = snapshotLevel1(menu);
  void rows;
  // The structure must match the absolute-path chip's fixed rows exactly.
  const texts = stubbed.map((row) => row.text);
  const expectedTexts = [
    "Open with default application",
    "Reveal in file manager",
    "Open with",
    "",
    "Copy path",
    "Copy file contents",
    "Save as…",
  ];
  ok(stubbed.length === 7 && expectedTexts.every((text, i) => texts[i].includes(text)),
    "B3: the relative-path chip's level-1 structure matches the absolute-path chip row for row");
  await unmount();
  delete probeMap["docs/design/tl2407.md"];
}

console.log("\ntl2407 locale — the three new keys exist in zh / zh-TW / en");
{
  for (const key of ["externalOpener.openWith", "externalOpener.searching", "externalOpener.noneFound"]) {
    for (const locale of ["zh", "zh-TW", "en"]) {
      const src = readFileSync(new URL(`../locales/${locale}.ts`, import.meta.url), "utf8");
      ok(src.includes(`"${key}"`), `locales/${locale}: ${key} present`);
    }
  }
}

Date.now = realDateNow;
process.stdout.write(`\ntl2407-openwith-submenu: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
