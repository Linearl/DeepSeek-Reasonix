// Run: node scripts/tsx-test.mjs src/__tests__/tl2573-local-link-targets.test.tsx
//
// tl2573 真实 Markdown 渲染层：三种输入（Markdown 标题链接 / 裸路径 / 裸地址）
// 在流式完成、历史重开、完成汇报卡三条路径上的链接目标一致性；显式本地链接
// 格式兼容（file URL、盘符、带前导斜线盘符、项目相对路径、中文空格）；空地址；
// 逐个失效状态与动作禁用；右键「复制文件内容 / 复制路径 / 另存为」；乱序返回。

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

type View = { status: string; path: string; isDir: boolean; openable: boolean };
const probes: Array<{ tabID: string; path: string }> = [];
const opened: string[] = [];
const revealed: string[] = [];
const saved: string[] = [];
const browsed: string[] = [];
const clipboard: string[] = [];
const reads: string[] = [];
let clipboardSucceeds = true;
let readError: Error | null = null;
let readText = "line1\nline2\n";
let views: Record<string, View> = {};
let probeGate: ((path: string) => Promise<void>) | null = null;

(window as unknown as Record<string, unknown>).go = {
  main: {
    App: {
      OpenLocalPath: async (path: string) => { opened.push(path); },
      RevealPath: async (path: string) => { revealed.push(path); },
      SaveLocalPathAs: async (path: string) => { saved.push(path); return ""; },
      ExternalOpeners: async () => ({ openers: [], preferred: "" }),
      OpenLocalPathInExternalOpener: async () => {},
      ReadLocalTextFile: async (path: string) => {
        reads.push(path);
        if (readError) throw readError;
        return readText;
      },
      ResolveOpenablePathForTab: async () => "",
      ResolveLocalLinkTargetForTab: async (tabID: string, path: string) => {
        probes.push({ tabID, path });
        if (probeGate) await probeGate(path);
        const view = views[path];
        if (!view) throw new Error(`no probe stub for ${path}`);
        return view;
      },
    },
  },
};
(window as unknown as Record<string, unknown>).runtime = {
  BrowserOpenURL: (url: string) => { browsed.push(url); },
  ClipboardSetText: async (value: string) => {
    if (!clipboardSucceeds) return false;
    clipboard.push(value);
    return true;
  },
};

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

const { createElement } = await import("react");
const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { preloadMarkdownHistory, Markdown } = await import("../components/Markdown");
const { CompletionReportCard } = await import("../components/CompletionReportCard");
const { MarkdownImageTabContext } = await import("../components/MarkdownImageContext");
const { ToastProvider } = await import("../lib/toast");
const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
const { __resetLocalLinkProbeForTests, LOCAL_LINK_PROBE_TTL_MS } = await import("../lib/localLinkProbe");

await preloadMarkdownHistory();
await preloadLocale("en");

async function flushAsync(rounds = 8) {
  for (let i = 0; i < rounds; i += 1) {
    await act(async () => {
      await new Promise<void>((resolveTimer) => setTimeout(resolveTimer, 5));
    });
  }
}

type Handle = { container: HTMLElement; rerender: (text: string) => Promise<void>; unmount: () => Promise<void> };
const roots: Array<{ unmount: () => void }> = [];

async function renderMarkdown(text: string, opts: { tabId?: string; streaming?: boolean } = {}): Promise<Handle> {
  window.document.body.innerHTML = "";
  const container = window.document.createElement("div");
  window.document.body.appendChild(container);
  const root = createRoot(container);
  roots.push(root);
  const build = (value: string) => {
    const md = createElement(Markdown, { text: value, streaming: opts.streaming ?? false });
    return opts.tabId !== undefined
      ? createElement(MarkdownImageTabContext.Provider, { value: opts.tabId }, md)
      : md;
  };
  await act(async () => {
    root.render(createElement(LocaleProvider, null, createElement(ToastProvider, null, build(text))));
  });
  await flushAsync();
  return {
    container,
    rerender: async (value: string) => {
      await act(async () => {
        root.render(createElement(LocaleProvider, null, createElement(ToastProvider, null, build(value))));
      });
      await flushAsync();
    },
    unmount: async () => { await act(async () => { root.unmount(); }); },
  };
}

type ReportFields = { deliverables: string; changes: string; verification: string; remaining: string };
type ReportHandle = { container: HTMLElement; unmount: () => Promise<void> };

async function renderReport(fields: ReportFields, tabId: string): Promise<ReportHandle> {
  window.document.body.innerHTML = "";
  const container = window.document.createElement("div");
  window.document.body.appendChild(container);
  const root = createRoot(container);
  roots.push(root);
  await act(async () => {
    root.render(createElement(
      LocaleProvider, null,
      createElement(ToastProvider, null,
        createElement(MarkdownImageTabContext.Provider, { value: tabId },
          createElement(CompletionReportCard, { fields, id: "msg-2573" }))),
    ));
  });
  await flushAsync();
  return { container, unmount: async () => { await act(async () => { root.unmount(); }); } };
}

type LinkReading = { label: string; title: string; path: string | null; state: string | null; copyPath: string | null };
function localLinks(container: HTMLElement): HTMLAnchorElement[] {
  return Array.from(container.querySelectorAll<HTMLAnchorElement>("a.md-rich-link--local, span.md-rich-link--local"));
}
function reading(link: HTMLElement): LinkReading {
  return {
    label: link.querySelector(".md-rich-link__label")?.textContent ?? "",
    title: link.getAttribute("title") ?? "",
    path: link.getAttribute("data-local-path"),
    state: link.getAttribute("data-link-state"),
    copyPath: null,
  };
}
async function rightClick(link: HTMLElement) {
  await act(async () => {
    link.dispatchEvent(new window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 40, clientY: 40 }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
}
function menuRows(): Element[] {
  const menu = window.document.querySelector<HTMLElement>(".context-menu:not(.context-menu--flyout)");
  return menu ? Array.from(menu.children) : [];
}
function rowLabels(): string[] {
  return menuRows().map((row) => (row.getAttribute("role") ?? row.tagName.toLowerCase()) + ":" + (row.textContent ?? ""));
}
function rowByLabel(label: string): Element | undefined {
  return menuRows().find((row) => (row.textContent ?? "").includes(label));
}
async function clickRow(label: string, settle = 4) {
  const row = rowByLabel(label);
  ok(row !== undefined, `menu has a "${label}" row`);
  await act(async () => {
    row?.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
  await flushAsync(settle);
}
async function closeMenu() {
  await act(async () => {
    window.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Escape" }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
}
async function clickLink(link: HTMLElement) {
  await act(async () => {
    link.dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
  await flushAsync(4);
}
function toastText(kind: "info" | "error"): string {
  return Array.from(window.document.querySelectorAll(`.toast--${kind}`)).map((el) => el.textContent ?? "").join("|");
}
const exists = (path: string, extra: Partial<View> = {}): View => ({ status: "exists", path, isDir: false, openable: true, ...extra });
function reset(next: Record<string, View>) {
  __resetLocalLinkProbeForTests();
  views = next;
  probes.length = 0;
  opened.length = 0;
  revealed.length = 0;
  saved.length = 0;
  browsed.length = 0;
  clipboard.length = 0;
  reads.length = 0;
  readError = null;
  readText = "line1\nline2\n";
  clipboardSucceeds = true;
  probeGate = null;
  window.document.body.innerHTML = "";
}

console.log("\ntl2573 ① 三种地址形式 → 同一本地文件组件（流式完成）");
{
  // 探针返回的规范化路径（Windows 原生分隔符）是悬停/复制路径/打开共用的目标。
  const win = "D:\\项目\\实验 报告\\index.html";
  const winPlain = "D:\\项目\\index.html";
  reset({
    "D:/项目/实验 报告/index.html": exists(win),
    "D:/项目/index.html": exists(winPlain),
    "D:/docs/report.md": exists("D:\\docs\\report.md"),
    "docs/report.md": exists("D:\\ws\\docs\\report.md"),
  });
  // 未加尖括号的地址不能含空格（CommonMark 语法），带空格的地址必须写成 <…>。
  const text = [
    "A [主报告](file:///D:/项目/index.html)",
    "B [主报告](<file:///D:/项目/实验 报告/index.html>)",
    "C [主报告](<D:/项目/实验 报告/index.html>)",
    "D [主报告](</D:/项目/实验 报告/index.html>)",
    "E [报告](docs/report.md)",
    "F [报告](D:/docs/report.md)",
  ].join("\n\n");
  const { container, unmount } = await renderMarkdown(text, { tabId: "tab-1", streaming: true });
  const links = localLinks(container);
  eq(links.length, 6, "six explicit local links all render as local links");
  eq(links.filter((l) => l.tagName === "A" && (l.getAttribute("href") ?? "").startsWith("file:///")).length, 6,
    "each explicit local link resolves to a file:/// href (no blank href left by URL sanitisation)");
  const expectedTitle = [winPlain, win, win, win, "D:\\ws\\docs\\report.md", "D:\\docs\\report.md"];
  for (const [i, link] of links.entries()) {
    const r = reading(link);
    eq(r.state, null, `link ${"ABCDEF"[i]}: an existing target carries no warning state`);
    eq(r.title, expectedTitle[i], `link ${"ABCDEF"[i]}: hover shows the full readable path`);
    ok(link.querySelector(".md-rich-link__warning") === null, `link ${"ABCDEF"[i]}: no warning marker for an existing file`);
  }
  eq(reading(links[0]).label, "主报告", "explicit title is kept verbatim");
  eq(reading(links[3]).path, win, "leading-slash drive form opens the same drive path as the plain drive form");
  eq(links[4].getAttribute("href"), "file:///D:/ws/docs/report.md", "project-relative link resolves through the tab probe");
  ok(probes.some((p) => p.tabID === "tab-1" && p.path === "docs/report.md"), "the relative target is probed under its own tab");
  for (const link of links) await clickLink(link);
  // The opener binding receives the decoded file-URL form (forward slashes) of
  // the same target the DOM attribute exposes in native separators.
  eq(opened, expectedTitle.map((p) => p.replace(/\\/g, "/")), "each click opens the link's own real file");
  eq(browsed.length, 0, "no explicit local link ever falls through to the system browser");
  await unmount();
}

console.log("\ntl2573 ② 流式完成 / 历史重开 / 完成汇报卡：显示名、悬停、复制路径、打开目标一致");
{
  const win = "D:\\ws\\out\\主报告.html";
  reset({ "out/主报告.html": exists(win), [win.replace(/\\/g, "/")]: exists(win) });
  const line = "见 [主报告](out/主报告.html)。";
  const expected = { label: "主报告", path: win };
  const readings: LinkReading[] = [];
  for (const mode of ["streaming", "history"] as const) {
    const { container, unmount } = await renderMarkdown(line, { tabId: "tab-m", streaming: mode === "streaming" });
    const link = localLinks(container)[0];
    ok(link !== undefined, `${mode}: the titled relative link renders as a local link`);
    if (link) {
      const r = reading(link);
      await rightClick(link);
      await clickRow("Copy path", 2);
      r.copyPath = clipboard.at(-1) ?? null;
      await closeMenu();
      readings.push(r);
    }
    await unmount();
  }
  const report = await renderReport({ deliverables: line, changes: "", verification: "", remaining: "" }, "tab-m");
  const cardLink = localLinks(report.container)[0];
  ok(cardLink !== undefined, "completion report card: the titled relative link renders as a local link");
  if (cardLink) {
    const r = reading(cardLink);
    await rightClick(cardLink);
    await clickRow("Copy path", 2);
    r.copyPath = clipboard.at(-1) ?? null;
    await closeMenu();
    readings.push(r);
  }
  await report.unmount();
  eq(readings.length, 3, "three render paths produce a reading each");
  for (const [i, r] of readings.entries()) {
    eq(r.label, expected.label, `path ${i}: display name`);
    eq(r.path, expected.path, `path ${i}: DOM target`);
    eq(r.copyPath, expected.path, `path ${i}: copy-path writes the same target`);
    ok(r.title.includes(expected.path), `path ${i}: hover shows the same target (${r.title})`);
  }
  eq(new Set(readings.map((r) => `${r.label}|${r.path}|${r.copyPath}|${r.title}`)).size, 1, "all three paths agree on one target");
}

console.log("\ntl2573 ③ 两个同名文件、同名不同工作区、文件夹、长路径");
{
  const long = "D:\\" + "很长的目录名\\".repeat(28) + "主报告.html";
  reset({
    "D:/a/index.html": exists("D:\\a\\index.html"),
    "D:/b/index.html": exists("D:\\b\\index.html"),
    "D:/a/docs": exists("D:\\a\\docs", { isDir: true }),
    [long.replace(/\\/g, "/")]: exists(long),
  });
  const { container, unmount } = await renderMarkdown(
    "[主报告](D:/a/index.html) 与 [主报告](D:/b/index.html)，[文档](D:/a/docs/)，[长](<" + long.replace(/\\/g, "/") + ">)",
    { tabId: "tab-s" },
  );
  const [a, b, dir, longLink] = localLinks(container);
  eq(reading(a).path, "D:\\a\\index.html", "first same-title link keeps its own target");
  eq(reading(b).path, "D:\\b\\index.html", "second same-title link keeps its own target");
  eq(dir.getAttribute("data-path-kind"), "directory", "a folder link keeps the directory hint");
  ok(reading(longLink).title.includes(long), "a long path is shown whole in the hover title");
  await clickLink(b);
  eq(opened, ["D:/b/index.html"], "clicking the second same-title link opens B, never A");
  await unmount();

  // 同名相对路径、不同标签：各按各的工作区根解析。
  reset({ "docs/主报告.md": exists("D:\\ws1\\docs\\主报告.md"), "D:\\ws1\\docs\\主报告.md": exists("D:\\ws1\\docs\\主报告.md") });
  const first = await renderMarkdown("[主报告](docs/主报告.md)", { tabId: "ws1" });
  eq(reading(localLinks(first.container)[0]).path, "D:\\ws1\\docs\\主报告.md", "tab ws1 resolves against ws1's root");
  await first.unmount();
  reset({ "docs/主报告.md": exists("D:\\ws2\\docs\\主报告.md") });
  const second = await renderMarkdown("[主报告](docs/主报告.md)", { tabId: "ws2" });
  eq(reading(localLinks(second.container)[0]).path, "D:\\ws2\\docs\\主报告.md", "tab ws2 resolves the same relative target against ws2's root");
  await second.unmount();
}

console.log("\ntl2573 ④ 网页 / 锚点 / 邮件 / 协议 / 被拦截协议不被误判为本地文件或空地址");
{
  reset({});
  const { container, unmount } = await renderMarkdown(
    "[站点](https://example.com/a/b.md) [锚](#sec) [邮件](mailto:a@b.c) [库](obsidian://open?vault=x) [坏](javascript:alert(1)) [说明](README) [接口](api/v2)",
    { tabId: "tab-g" },
  );
  eq(localLinks(container).length, 0, "none of them render as a local file link");
  eq(probes.length, 0, "none of them fire a filesystem probe");
  eq(container.querySelectorAll(".md-rich-link__warning").length, 0, "a blocked protocol is NOT reported as an empty address");
  ok(container.textContent?.includes("坏") === true, "a blocked protocol keeps its title readable");
  const external = container.querySelector<HTMLAnchorElement>('a[href="https://example.com/a/b.md"]');
  ok(external !== null && external.classList.contains("md-rich-link--external"), "a web .md URL stays an external web link");
  const readme = container.querySelector<HTMLAnchorElement>('a[href="README"]');
  ok(readme !== null && !readme.classList.contains("md-rich-link--local"), "a bare non-file relative address stays an ordinary link");
  await unmount();
}

console.log("\ntl2573 ⑤ 明确空目标：保留标题 + ⚠「链接地址为空」，无文件动作");
{
  reset({});
  const { container, unmount } = await renderMarkdown("[主报告]() 与 [附件](<>)", { tabId: "tab-e" });
  const empties = Array.from(container.querySelectorAll<HTMLElement>('[data-link-state="empty"]'));
  eq(empties.length, 2, "both empty-target links are flagged");
  eq(empties[0]?.tagName, "SPAN", "an empty-target link has no href at all (cannot open the current page)");
  eq(empties.map((e) => e.querySelector(".md-rich-link__label")?.textContent).join(","), "主报告,附件", "titles are kept");
  ok(empties.every((e) => (e.querySelector(".md-rich-link__warning")?.textContent ?? "").includes("Link address is empty")), "⚠ Link address is empty is shown");
  await clickLink(empties[0]);
  eq(opened.length + browsed.length, 0, "clicking an empty-target link opens nothing");
  await rightClick(empties[0]);
  eq(menuRows().length, 0, "an empty-target link has no file actions menu");
  await unmount();
}

console.log("\ntl2573 ⑥ 逐个失效状态（显式链接）");
{
  const base = "D:\\gone\\主报告.html";
  const cases: Array<{ status: string; path: string; label: string; notLabel: string }> = [
    { status: "missing", path: base, label: "File not found", notLabel: "Cannot verify yet" },
    { status: "no-root", path: "", label: "Cannot verify yet", notLabel: "File not found" },
    { status: "outside", path: "", label: "Not accessible", notLabel: "File not found" },
    { status: "invalid", path: "", label: "Cannot verify yet", notLabel: "File not found" },
    { status: "denied", path: base, label: "Not accessible", notLabel: "File not found" },
    { status: "unknown", path: "", label: "Cannot verify yet", notLabel: "File not found" },
  ];
  for (const c of cases) {
    reset({ [`D:/gone/${c.status}.html`]: { status: c.status, path: c.path, isDir: false, openable: false }, "docs/x.md": { status: c.status, path: c.path, isDir: false, openable: false } });
    const rel = c.status === "no-root";
    const md = rel ? "[主报告](docs/x.md)" : `[主报告](D:/gone/${c.status}.html)`;
    const { container, unmount } = await renderMarkdown(md, { tabId: rel ? "" : "tab-f" });
    const link = localLinks(container)[0];
    ok(link !== undefined, `${c.status}: link renders`);
    eq(link?.getAttribute("data-link-state"), c.status, `${c.status}: state attribute`);
    const warning = link?.querySelector(".md-rich-link__warning")?.textContent ?? "";
    ok(warning.includes(c.label), `${c.status}: warning says "${c.label}" (${warning})`);
    ok(!warning.includes(c.notLabel), `${c.status}: warning must not say "${c.notLabel}"`);
    // 失效期间标题仍是可读可选中文字
    eq(link?.querySelector(".md-rich-link__label")?.textContent, "主报告", `${c.status}: title stays selectable text`);
    await clickLink(link);
    eq(opened.length, 0, `${c.status}: clicking a broken link does not call OpenLocalPath`);
    ok(toastText("error").includes(c.label), `${c.status}: click explains why (${toastText("error")})`);
    await unmount();
  }
}
{
  const gone = "D:\\gone\\主报告.html";
  reset({ "D:/gone/主报告.html": { status: "missing", path: gone, isDir: false, openable: false } });
  const { container, unmount } = await renderMarkdown("[主报告](D:/gone/主报告.html)", { tabId: "tab-f" });
  const link = localLinks(container)[0];
  const title = link?.getAttribute("title") ?? "";
  ok(title.includes(gone), `missing: hover shows the original target (${title})`);
  ok(title.includes("File not found"), `missing: hover states the reason (${title})`);
  await rightClick(link);
  const labels = rowLabels();
  ok(labels.some((l) => l.includes("Copy path")), "missing: copy-path row exists");
  const disabledNames = ["Open with default application", "Reveal in file manager", "Open with", "Copy file contents", "Save as…"];
  for (const name of disabledNames) {
    const row = rowByLabel(name) as HTMLButtonElement | undefined;
    eq(row?.disabled, true, `missing: "${name}" is disabled`);
  }
  eq((rowByLabel("Copy path") as HTMLButtonElement | undefined)?.disabled, false, "missing: copy-path is NOT disabled");
  const before = { opened: opened.length, saved: saved.length, reads: reads.length, revealed: revealed.length };
  (rowByLabel("Copy path") as HTMLElement).dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  await flushAsync(2);
  eq(clipboard.at(-1), gone, "missing: copy-path still copies the original valid address");
  await rightClick(link);
  (rowByLabel("Copy file contents") as HTMLElement).dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  (rowByLabel("Save as…") as HTMLElement).dispatchEvent(new window.MouseEvent("click", { bubbles: true, cancelable: true }));
  await flushAsync(2);
  eq(reads.length, before.reads, "missing: copy-contents does not read the file");
  eq(saved.length, before.saved, "missing: save-as does not run");
  eq(opened.length, before.opened, "missing: no open");
  await closeMenu();
  await unmount();
}

console.log("\ntl2573 ⑦ 存在但空文件 / 目录 / 可执行目标 / 探测不可用 / 远程路径：不误报");
{
  reset({
    "D:/e/empty.md": exists("D:\\e\\empty.md"),
    "D:/e/docs": exists("D:\\e\\docs", { isDir: true }),
    "D:/e/run.bat": exists("D:\\e\\run.bat", { openable: false }),
  });
  const { container, unmount } = await renderMarkdown(
    "[空](D:/e/empty.md) [目录](D:/e/docs) [脚本](D:/e/run.bat) [未知](D:/e/no-probe.md) [远程](\\\\nas\\share\\a.md)",
    { tabId: "tab-z" },
  );
  const [empty, dir, bat, unknown, remote] = localLinks(container);
  ok(remote !== undefined, "remote: a UNC target renders as a local link (backslashes survive as %5C)");
  for (const [name, link] of [["zero-byte file", empty], ["directory", dir], ["executable", bat], ["probe unavailable", unknown], ["remote share", remote]] as const) {
    eq(link?.getAttribute("data-link-state") ?? null, null, `${name}: no warning state`);
    ok(link?.querySelector(".md-rich-link__warning") == null, `${name}: no warning marker`);
  }
  eq(probes.some((p) => p.path.includes("nas")), false, "a remote share target is never probed automatically");
  eq(dir.getAttribute("data-path-kind"), "directory", "directory: directory hint from the probe result");
  await clickLink(bat);
  eq(opened.at(-1), "D:/e/run.bat", "executable: clicking is still decided by the backend gate (toast on refusal)");
  await unmount();
}

console.log("\ntl2573 ⑧ 裸路径（自动识别）：绝对路径失效给紧凑 ⚠，相对路径失效退回纯文本（不变）");
{
  reset({ "D:/gone/ghost.md": { status: "missing", path: "D:\\gone\\ghost.md", isDir: false, openable: false } });
  const { container, unmount } = await renderMarkdown("见 D:\\gone\\ghost.md 与 docs/missing.md 两处", { tabId: "tab-auto" });
  const links = localLinks(container);
  eq(links.length, 1, "only the absolute bare path stays a chip; the missing relative bare path degrades to text");
  eq(links[0]?.getAttribute("data-link-auto"), "true", "the auto chip is marked as linkified");
  eq(links[0]?.getAttribute("data-link-state"), "missing", "missing absolute bare path carries the missing state");
  const warning = links[0]?.querySelector(".md-rich-link__warning")?.textContent ?? "";
  ok(!warning.includes("File not found"), `auto chip keeps the warning compact (icon only) (${warning})`);
  ok((links[0]?.getAttribute("title") ?? "").includes("File not found"), "auto chip explains in the hover title");
  ok(container.textContent?.includes("docs/missing.md") === true, "missing relative bare path stays readable text");
  eq(container.querySelectorAll('a[href^="relpath:"]').length, 0, "a missing relpath:// chip is plain text, never a dead plain anchor");
  await unmount();
}

console.log("\ntl2573 ⑨ 右键菜单：复制文件内容 / 复制路径 / 另存为 / 取消");
{
  reset({ "D:/iso/a.md": exists("D:\\iso\\a.md"), "D:/iso/dir": exists("D:\\iso\\dir", { isDir: true }) });
  const { container, unmount } = await renderMarkdown("[甲](D:/iso/a.md) [乙](D:/iso/dir)", { tabId: "tab-menu" });
  const [fileLink, dirLink] = localLinks(container);
  await rightClick(fileLink);
  const labels = rowLabels();
  ok(labels.some((l) => l.includes("Copy path")), "menu keeps copy-path");
  ok(labels.some((l) => l.includes("Copy file contents")), "menu gains copy-file-contents");
  ok(labels.some((l) => l.includes("Save as…")), "menu keeps save-as");
  ok(labels.some((l) => l.includes("Open with")), "menu keeps the Open with submenu");
  eq(labels.filter((l) => l.startsWith("menuitem")).length, 6, "level-1 has six menu items (five existing + copy file contents)");
  await clickRow("Copy file contents", 2);
  eq(reads, ["D:\\iso\\a.md"], "copy-file-contents reads exactly the link's own target");
  eq(clipboard.at(-1), "line1\nline2\n", "clipboard receives the file content (not the path)");
  ok(toastText("info").includes("Copied"), "copy-file-contents confirms with a toast");
  await rightClick(fileLink);
  await clickRow("Copy path", 1);
  eq(clipboard.at(-1), "D:\\iso\\a.md", "copy-path writes the path (a different action from contents)");
  await rightClick(fileLink);
  await clickRow("Save as…", 2);
  eq(saved, ["D:\\iso\\a.md"], "save-as hands the same target to SaveLocalPathAs");
  eq(toastText("info").split("Saved to").length - 1, 0, "a cancelled save dialog shows no success toast");
  await closeMenu();

  // 目录：复制文件内容不提供（目录没有文本内容），其余照旧。
  await rightClick(dirLink);
  ok(!rowLabels().some((l) => l.includes("Copy file contents")), "a directory link offers no copy-file-contents row");
  await closeMenu();

  // 读取失败：错误 toast，剪贴板不被覆盖。
  readError = new Error("file exceeds the 2 MiB text-copy limit");
  const before = clipboard.length;
  await rightClick(fileLink);
  await clickRow("Copy file contents", 2);
  eq(clipboard.length, before, "a failed read does not touch the clipboard");
  ok(toastText("error").includes("Could not copy file contents") && toastText("error").includes("2 MiB"), `the read error is surfaced accurately (${toastText("error")})`);
  await closeMenu();

  // 剪贴板写失败：复制失败 toast。
  readError = null;
  clipboardSucceeds = false;
  await rightClick(fileLink);
  await clickRow("Copy file contents", 2);
  ok(toastText("error").includes("Could not copy"), "a clipboard write failure shows the copy-failed toast");
  await closeMenu();
  clipboardSucceeds = true;
  await unmount();
}

console.log("\ntl2573 ⑩ 快切 A→B 且颠倒返回顺序，连续三轮不串目标、不标错警告");
{
  const other = "D:/switch/other.html";
  const target = "D:/switch/target.html";
  const win = (p: string) => p.replace(/\//g, "\\");
  reset({});
  views = { [other]: exists(win(other)) };
  // 只让 target 的探针挂起，由测试手动按「与预期相反」的顺序放行。
  const gates: Array<() => void> = [];
  probeGate = async (path: string) => {
    if (path !== target) return;
    await new Promise<void>((resolve) => { gates.push(() => resolve()); });
  };
  const base = (status: string) => ({ status, path: win(target), isDir: false, openable: status === "exists" });
  const { container, rerender, unmount } = await renderMarkdown(`[T](${other})`, { tabId: "tab-race" });
  const link = () => localLinks(container)[0];
  eq(reading(link()).title, win(other), "round 0: starts on A (other), no warning");

  // 三轮：A→B 切换时 B 的探针挂起；放行顺序与到达顺序相反（先切回 A 再放行迟到的 B）。
  for (let round = 1; round <= 3; round += 1) {
    const lateStatus = round % 2 === 1 ? "missing" : "exists";   // 迟到的 B 结果
    const finalStatus = round % 2 === 1 ? "exists" : "missing";  // B 最终应以这个状态落定
    views = { ...views, [target]: base(lateStatus) };
    // 清掉上一轮的缓存，B 的探针才会真正挂起（否则缓存命中会立刻落定）。
    __resetLocalLinkProbeForTests();
    await rerender(`[T](${target})`);
    eq(link()?.getAttribute("data-link-state") ?? null, null, `round ${round}: switching to B shows no stale warning while pending`);
    eq(reading(link()).title, target, `round ${round}: pending hover names the new target`);
    // 切回 A（缓存里 A 仍存在）——此时 B 的探针仍挂起。
    await rerender(`[T](${other})`);
    // 放行迟到的 B：它属于已被替换的目标，必须被丢弃。
    __resetLocalLinkProbeForTests();
    const late = gates.splice(0);
    for (const release of late) release();
    await flushAsync(3);
    eq(reading(link()).title, win(other), `round ${round}: the late answer for B does not overwrite A`);
    eq(link()?.getAttribute("data-link-state") ?? null, null, `round ${round}: A carries no warning from B's late ${lateStatus}`);
    // 再切到 B，这次让它以最终状态落定。
    probeGate = null;
    __resetLocalLinkProbeForTests();
    views = { [other]: exists(win(other)), [target]: base(finalStatus) };
    await rerender(`[T](${target})`);
    eq(link()?.getAttribute("data-link-state") ?? null, finalStatus === "exists" ? null : "missing", `round ${round}: B settles on its own latest result (${finalStatus})`);
    eq((link()?.querySelector(".md-rich-link__warning")?.textContent ?? "").includes("File not found"), finalStatus === "missing", `round ${round}: warning matches the latest result`);
    await rerender(`[T](${other})`);
    probeGate = async (path: string) => {
      if (path !== target) return;
      await new Promise<void>((resolve) => { gates.push(() => resolve()); });
    };
  }
  await unmount();
  probeGate = null;
}

console.log("\ntl2573 ⑪ 悬停与选中不读正文、不出网、不改消息");
{
  reset({ "D:/iso/b.md": exists("D:\\iso\\b.md") });
  const text = "[乙](D:/iso/b.md)";
  const { container, unmount } = await renderMarkdown(text, { tabId: "tab-side" });
  const link = localLinks(container)[0];
  await act(async () => {
    link?.dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true }));
    link?.focus();
    await new Promise<void>((r) => setTimeout(r, 0));
  });
  await flushAsync(3);
  eq(reads.length, 0, "hover/focus never reads the file body");
  eq(browsed.length, 0, "hover/focus never touches the network");
  const probesBefore = probes.length;
  await act(async () => {
    link?.dispatchEvent(new window.KeyboardEvent("focusin", { bubbles: true }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
  await flushAsync(2);
  ok(probes.length - probesBefore <= 1, "a focus refresh re-verifies at most once (metadata only)");
  await unmount();
}

console.log("\ntl2573 ⑫ 对话后文件被删除 / 补建：再次悬停按需刷新，旧结果不覆盖新结果");
{
  const target = "D:/later/report.html";
  const win = "D:\\later\\report.html";
  reset({ [target]: exists(win) });
  const { container, unmount } = await renderMarkdown(`[主报告](${target})`, { tabId: "tab-later" });
  const link = () => localLinks(container)[0];
  eq(link()?.getAttribute("data-link-state") ?? null, null, "initially the file exists → no warning");

  // 文件被删除：缓存过期后再次悬停 → 重新探测 → ⚠ 文件不存在。
  views = { [target]: { status: "missing", path: win, isDir: false, openable: false } };
  const realNow = Date.now.bind(Date);
  Date.now = () => realNow() + LOCAL_LINK_PROBE_TTL_MS + 1;
  await act(async () => {
    link()?.dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
  await flushAsync(4);
  eq(link()?.getAttribute("data-link-state") ?? null, "missing", "after deletion a stale hover re-probes and shows missing");
  ok((link()?.getAttribute("title") ?? "").includes("File not found"), "the hover title states the reason");
  const before = opened.length;
  await clickLink(link());
  eq(opened.length, before, "a deleted file is not opened on click");
  ok(toastText("error").includes("File not found"), "clicking explains the file is gone");

  // 文件被补建：再次过期悬停 → 警告消失。
  views = { [target]: exists(win) };
  Date.now = () => realNow() + LOCAL_LINK_PROBE_TTL_MS * 2 + 2;
  await act(async () => {
    link()?.dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
  await flushAsync(4);
  Date.now = realNow;
  eq(link()?.getAttribute("data-link-state") ?? null, null, "after the file is recreated the warning clears on the next stale hover");
  await clickLink(link());
  eq(opened.length, before + 1, "the recreated file opens again");

  // 未过期的悬停不重复探测（不按每次渲染查盘）。
  const probesBefore = probes.length;
  await act(async () => {
    link()?.dispatchEvent(new window.MouseEvent("mouseover", { bubbles: true }));
    await new Promise<void>((r) => setTimeout(r, 0));
  });
  await flushAsync(2);
  eq(probes.length, probesBefore, "a hover inside the TTL does not re-probe");
  await unmount();
}

await act(async () => {
  for (const root of roots) root.unmount();
});
process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
dom.window.close();
