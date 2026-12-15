// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2032-project-hover-card.test.tsx
//
// tl2032（P2）：侧栏**项目行**悬浮卡片——hover 显示项目路径/会话数/最近活跃。
// 三层钉：
//   ① 纯函数层：maskProjectPath 用户名脱敏（Windows/macOS/Linux 三家目录形态
//     + 已缩写 ~/ 与工作盘路径不动）；projectSessionStatsFromPages 聚合
//     （多页拼接 / 无时间戳会话只计数 / 空项目）；projectHoverCardModel 行文
//     （路径行=脱敏路径；meta=「Sessions: N · Last active: age」；空项目行文）。
//   ② 加载器层：createProjectHoverStatsLoader——沿游标取全（50/83 两页合成）、
//     30s TTL 内复用缓存（第二次 load 不再发请求）、in-flight 去重（并发 load
//     共享同一次 pull）、游标终结（nextCursor 缺省即停）。
//   ③ 渲染层（真实 mount ProjectTree + bridge demo mock，tl1769r2 骨架）：
//     hover 项目行 ~350ms 后 body portal 出 .project-tree__hover-card--project，
//     首行=项目名、路径行=root（demo root ~/projects/... 无用户名段→原样）、
//     meta 含「Sessions: 3」；mouseleave 即收（验收「0.2s 内消失」的实现脸=
//     同步卸载）；打开项目右键菜单再 hover 不出卡（破坏即红对偶：gate 摘除
//     此断言即红——菜单/卡片同屏即回归）。

import { JSDOM } from "jsdom";

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/", pretendToBeVisual: true });
(globalThis as unknown as { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
(globalThis as unknown as { Node: unknown }).Node = dom.window.Node;
(globalThis as unknown as { Element: unknown }).Element = dom.window.Element;
(globalThis as unknown as { HTMLElement: unknown }).HTMLElement = dom.window.HTMLElement;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1; else { failed += 1; process.exitCode = 1; }
}

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));

// ── ① 纯函数层（不依赖 bridge/locale）───────────────────────────────────────
const { maskProjectPath, projectSessionStatsFromPages, projectHoverCardModel, createProjectHoverStatsLoader } = await import("../lib/projectHoverCard");
import type { ProjectNode, ProjectTopicPage } from "../lib/types";

const stubT = ((key: string, vars?: Record<string, string | number>) => {
  const table: Record<string, string> = {
    "projectTree.hoverCard.sessionCount": "Sessions: {n}",
    "projectTree.hoverCard.noSessions": "No sessions",
    "projectTree.hoverCard.lastActive": "Last active: {time}",
    "time.relative.justNow": "just now",
  };
  let out = table[key] ?? key;
  for (const [k, v] of Object.entries(vars ?? {})) out = out.replaceAll(`{${k}}`, String(v));
  return out;
}) as never as Parameters<typeof projectHoverCardModel>[2];

console.log("\ntl2032 maskProjectPath（隐私脱敏）");
ok(maskProjectPath("C:\\Users\\yinji\\projects\\reasonix") === "C:\\Users\\…\\projects\\reasonix",
  "Windows 家目录：C:\\Users\\<用户> 段折叠为 …");
ok(maskProjectPath("/Users/alice/work/demo") === "/Users/…/work/demo",
  "macOS 家目录：/Users/<用户> 段折叠为 …");
ok(maskProjectPath("/home/bob/dev") === "/home/…/dev",
  "Linux 家目录：/home/<用户> 段折叠为 …");
ok(maskProjectPath("~/projects/reasonix") === "~/projects/reasonix",
  "已缩写 ~/ 形态原样不动（树内 root 常态）");
ok(maskProjectPath("D:\\work\\reasonix") === "D:\\work\\reasonix",
  "工作盘路径无家目录段，原样不动");
ok(maskProjectPath("C:\\Users\\yinji\\Users\\yinji\\nested") === "C:\\Users\\…\\Users\\yinji\\nested",
  "只折叠第一段（家目录用户段），子树同名段不受影响");
ok(maskProjectPath("") === "", "空路径返回空串");
ok(maskProjectPath("/Users/yinji") === "/Users/…", "家目录本身（无子段）也折叠");

console.log("\ntl2032 projectSessionStatsFromPages（聚合）");
{
  const now = 1_700_000_000_000;
  const mk = (over: Partial<ProjectNode>): ProjectNode => ({ key: "k", kind: "topic", label: "x", ...over });
  const stats = projectSessionStatsFromPages([
    [mk({ lastActivityAt: now - 1000 }), mk({ lastActivityAt: now - 5000 })],
    [mk({ lastActivityAt: now - 500 }), mk({})], // 无时间戳：只计数
  ]);
  ok(stats.sessionCount === 4, "跨页计数 2+2=4（含无时间戳会话）");
  ok(stats.lastActivityAt === now - 500, "最近活跃=各页 lastActivityAt 最大值");
  const empty = projectSessionStatsFromPages([[], []]);
  ok(empty.sessionCount === 0 && empty.lastActivityAt === 0, "空项目：count=0 且 lastActivityAt=0（行省略脸）");
  const createdAtOnly = projectSessionStatsFromPages([[mk({ createdAt: now - 99 })]]);
  ok(createdAtOnly.lastActivityAt === now - 99, "无 lastActivityAt 时回落 createdAt");
}

console.log("\ntl2032 projectHoverCardModel（卡片行文）");
{
  const node = { key: "k", kind: "project", label: "reasonix", root: "C:\\Users\\yinji\\projects\\reasonix" } as ProjectNode;
  const model = projectHoverCardModel(node, { sessionCount: 12, lastActivityAt: Date.now() - 3 * 3600_000 }, stubT);
  ok(model.title === "reasonix", "title=项目名");
  ok(model.pathLine === "C:\\Users\\…\\projects\\reasonix", "路径行=脱敏后路径（不是原始路径）");
  ok(model.metaLine.startsWith("Sessions: 12 · Last active: "), "meta=会话数+最近活跃两段");
  const empty = projectHoverCardModel(node, { sessionCount: 0, lastActivityAt: 0 }, stubT);
  ok(empty.metaLine === "No sessions", "空项目 meta=No sessions（无活跃段）");
  const remote = projectHoverCardModel({ ...node, remote: { hostId: "h", workspace: "w" } } as ProjectNode, { sessionCount: 1, lastActivityAt: 1 }, stubT);
  ok(remote.pathLine === "", "remote 行不渲染路径（无本地磁盘路径）");
}

console.log("\ntl2032 createProjectHoverStatsLoader（取全/缓存/去重）");
{
  const TOTAL = 83, LIMIT = 50; // mock 把 loader 的页大小钳到 50，逼出多页路径
  let calls = 0;
  const loader = createProjectHoverStatsLoader(async (req) => {
    calls += 1;
    const cap = Math.min(req.limit ?? 50, LIMIT);
    const start = Number.parseInt(req.cursor ?? "0", 10) || 0;
    const items: ProjectNode[] = [];
    for (let i = start; i < Math.min(start + cap, TOTAL); i += 1) {
      items.push({ key: `t${i}`, kind: "topic", label: `#${i}`, lastActivityAt: 1_000_000 + i });
    }
    const page: ProjectTopicPage = { items, revision: 1 };
    if (start + items.length < TOTAL) page.nextCursor = String(start + items.length);
    return page;
  });
  const first = await loader.load("project", "root-a");
  ok(calls === 2, `83 会话/页 50 → 恰好 2 页取全（got ${calls} calls）`);
  ok(first.sessionCount === TOTAL, `取全计数=83（got ${first.sessionCount}）`);
  ok(first.lastActivityAt === 1_000_000 + TOTAL - 1, "跨页最近活跃取最大");
  await loader.load("project", "root-a");
  ok(calls === 2, "30s TTL 内第二次 load 复用缓存，零新增请求");
  await loader.load("project", "root-b");
  ok(calls === 4, "不同项目 key 互不串缓存（root-b 独立拉取，同 83 条也是 2 页）");
  loader.clear();
  await loader.load("project", "root-a");
  ok(calls === 6, "clear 后缓存失效重拉（root-a 2 页）");
  // in-flight 去重：clear 后并发两次 load 共享同一次 pull。
  loader.clear();
  const [p1, p2] = [loader.load("project", "root-a"), loader.load("project", "root-a")];
  await Promise.all([p1, p2]);
  ok(calls === 8, "并发 load 去重为一次 pull（+2 页），不双倍打点");
}

// ── ③ 渲染层（真实 mount，bridge demo mock）─────────────────────────────────
const { createRoot } = await import("react-dom/client");
const { act } = await import("react");
const { createElement } = await import("react");
const { LocaleProvider } = await import("../lib/i18n");
const projectTreeMod = await import("../components/ProjectTree");
// tl2236: 浏览器 mock 是懒加载 chunk（bridge.ts 首次调用才 import bridgeBrowserMock）。
// 挂树前先触发一次调用把 chunk 落进模块缓存（rot154 批3 同款预触发）：实测不预热
// 首批项目行 331~966ms 才出，预热后 ~105~220ms，原固定 6×20ms 窗口必超。
await (await import("../lib/bridge")).app.GetProjectTreeSnapshot();

function mount(): Mounted {
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  act(() => {
    root.render(createElement(LocaleProvider, null, createElement(projectTreeMod.ProjectTree as never, { variant: "classic", timeFilter: "all" } as never)));
  });
  return {
    folders: () => Array.from(container.querySelectorAll<HTMLElement>(".project-tree__folder")),
    folderLabel: (folder: HTMLElement) => folder.querySelector<HTMLElement>(".project-tree__folder-label")?.textContent ?? "",
    hover(folder: HTMLElement) {
      folder.dispatchEvent(new dom.window.MouseEvent("mouseover", { bubbles: true }));
    },
    leave(folder: HTMLElement) {
      folder.dispatchEvent(new dom.window.MouseEvent("mouseout", { bubbles: true }));
    },
    contextMenu(folder: HTMLElement) {
      folder.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true }));
    },
    async unmount() { await act(async () => { root.unmount(); }); container.remove(); },
  };
}

type Mounted = {
  folders: () => HTMLElement[];
  folderLabel: (folder: HTMLElement) => string;
  hover: (folder: HTMLElement) => void;
  leave: (folder: HTMLElement) => void;
  contextMenu: (folder: HTMLElement) => void;
  unmount: () => Promise<void>;
};

function projectCard(): HTMLElement | null {
  return document.body.querySelector<HTMLElement>(".project-tree__hover-card--project");
}
function cardLines(): string[] {
  const card = projectCard();
  if (!card) return [];
  return Array.from(card.children).map((child) => (child as HTMLElement).textContent ?? "");
}
async function flushCycles(cycles = 6) {
  for (let i = 0; i < cycles; i += 1) {
    await act(async () => { await sleep(20); });
  }
}
// tl2236: setup 等待用有界轮询——条件成立即返回；上限内不成立仍由原断言判红，
// 断言不变。JSDOM 首渲染耗时随机器负载漂移，固定时长窗口必然偶发超窗。
async function waitFor(cond: () => boolean, attempts = 100): Promise<void> {
  for (let i = 0; i < attempts && !cond(); i += 1) {
    await act(async () => { await sleep(20); });
  }
}

console.log("\ntl2032 渲染层：项目行 hover 卡（demo mock 全链）");
{
  const ui = mount();
  await flushCycles();
  await waitFor(() => ui.folders().length >= 2);
  const folders = ui.folders();
  ok(folders.length >= 2, `setup: 项目行渲染（got ${folders.length} 行）`);
  const first = folders[0];
  const label = ui.folderLabel(first);
  ok(label.length > 0, "setup: 项目行有名称");

  await act(async () => {
    ui.hover(first);
    await sleep(600); // 350ms 延迟 + stats 拉取余量；真实定时器包在 act 内
  });
  const card = projectCard();
  ok(card !== null, "hover ~0.4s 后项目卡 portal 挂上 body");
  const lines = cardLines();
  ok(lines[0] === label, `卡首行=项目名（expected ${JSON.stringify(label)}, got ${JSON.stringify(lines[0])}）`);
  ok(lines.some((line) => line.includes("~/projects/")), `路径行携带项目 root（demo root 已是 ~/ 缩写形态，got ${JSON.stringify(lines)}）`);
  ok(lines.some((line) => /Sessions: \d+|会话数：\d+/.test(line)), `meta 含会话数（got ${JSON.stringify(lines)}）`);
  ok(lines.some((line) => /Last active:|最近活跃：/.test(line)), `meta 含最近活跃相对时间（got ${JSON.stringify(lines)}）`);

  // 移开即收（实现脸=同步卸载，验收「0.2s 内消失」的上界内）。
  await act(async () => {
    ui.leave(first);
    await sleep(30);
  });
  ok(projectCard() === null, "mouseleave 后卡片立即卸载（<0.2s）");

  // 换行 hover：第二项目行的卡挂上后首行=其名称（seq 换行不串卡）。
  const second = folders[1];
  const secondLabel = ui.folderLabel(second);
  await act(async () => {
    ui.hover(second);
    await sleep(600);
  });
  ok(cardLines()[0] === secondLabel, `换行 hover 出第二项目卡（got ${JSON.stringify(cardLines()[0])}）`);
  await act(async () => {
    ui.leave(second);
    await sleep(30);
  });

  // 破坏即红对偶：项目右键菜单开着时 hover 不出卡（菜单与卡不同屏）。
  await act(async () => {
    ui.contextMenu(first);
    await sleep(30);
  });
  const menuOpen = document.querySelector(".context-menu") !== null;
  ok(menuOpen, "setup: 右键菜单真实开启（gate 前置证据）");
  await act(async () => {
    ui.hover(first);
    await sleep(600);
  });
  ok(projectCard() === null && document.querySelector(".context-menu") !== null,
    "右键菜单开启期间 hover 不出卡（gate 生效；菜单/卡片同屏即回归）");

  await ui.unmount();
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
