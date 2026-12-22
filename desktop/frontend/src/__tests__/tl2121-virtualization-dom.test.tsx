// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2121-virtualization-dom.test.tsx
//
// tl2121 验收①（破坏即红对偶）：三面板虚拟化生效证据——≥500 项构造数据下，
// 面板容器挂载的 DOM 行数必须远小于数据条数（可视区窗口 + overscan），且
// data-virtual-total 等于数据条数（数据没有丢，只是没挂载）。虚拟化被移除
// （回退全量 .map 直渲）时，挂载行数=数据条数，本测试立即变红。
//
// 机制归属：组件级 DOM 计数断言，不依赖 jsdom 布局（安全视口兜底保证
// rect=0 时窗口仍按 initialRect 折算）。

import assert from "node:assert/strict";
import { JSDOM } from "jsdom";

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  sessionStorage: dom.window.sessionStorage,
  requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window),
  cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window),
  getComputedStyle: dom.window.getComputedStyle.bind(dom.window),
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });

const { act } = await import("react");
const { createRoot } = await import("react-dom/client");
const { LocaleProvider } = await import("../lib/i18n");
const { TasklistPanel } = await import("../components/TasklistPanel");
const { HistoryPanel } = await import("../components/HistoryPanel");
const { CollabInboxPanel, setCollabInboxOpen } = await import("../components/CollabInboxPanel");

type TasklistPanelBindings = import("../components/TasklistPanel").TasklistPanelBindings;
type CollabInboxBindings = import("../components/CollabInboxPanel").CollabInboxBindings;

const N = 500;
let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

async function flush(times = 8) {
  for (let i = 0; i < times; i++) {
    await act(async () => { await new Promise((r) => setTimeout(r, 5)); });
  }
}

// ── ① TasklistPanel：600 行任务表只挂载可视区窗口 ──────────────────────────
{
  const rows = Array.from({ length: N }, (_, i) => ({
    num: 3000 - i,
    status: i % 3 === 0 ? "pending" : i % 3 === 1 ? "in_progress" : "done",
    priority: `P${i % 4}`,
    domain: "UI与交互",
    title: `虚拟化证据条目 ${i}`,
    leftover: "",
    blockReason: "",
    createdAt: "2026-12-09",
    doneAt: "",
  }));
  const bindings: TasklistPanelBindings = {
    getOverview: async () => ({
      dbPath: "", total: N, pending: 100, done: 100, cancelled: 0,
      byStatus: [{ key: "pending", count: 100 }], openByDomain: [], openByPriority: [],
      byDomain: [], byPriority: [],
      generatedAt: new Date().toISOString(), cached: false,
    } as never),
    queryTasks: async () => ({ dbPath: "", total: N, limited: false, rows } as never),
    settings: async () => ({ tasklistDbPath: "" } as never),
    openBoard: async () => ({ opened: true, stale: false, error: "" } as never),
    // tl2159 批1：详情弹窗/写通道注入缝（既有用例不触达，给可用桩保形状齐）。
    getTaskDetail: () => Promise.reject(new Error("not wired in this fixture")),
    saveTask: () => Promise.reject(new Error("not wired in this fixture")),
    addTask: () => Promise.resolve({ ok: true, error: "", output: "", num: 0 }),
    probeWrite: () => Promise.resolve({ available: true, reason: "", python: "python", scriptPath: "tl.py" }),
    listVersions: () => Promise.resolve({ path: "", hasTable: false, versions: [] }), // tl2420：旧库形态降级
  };
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(<LocaleProvider><TasklistPanel open onClose={() => {}} bindings={bindings} /></LocaleProvider>);
  });
  await flush();
  const listTab = host.querySelector<HTMLButtonElement>('[data-testid="tl-tab-list"]');
  assert.ok(listTab, "tasklist: list tab renders");
  await act(async () => { listTab!.click(); });
  await flush();
  const wrap = host.querySelector<HTMLElement>('[data-testid="tl-table"]');
  ok(Boolean(wrap?.getAttribute("data-virtualized")), "tasklist: table wrap carries the virtualization marker");
  ok(wrap?.getAttribute("data-virtual-total") === String(N), "tasklist: data-virtual-total equals the full row count (no data loss)");
  const mounted = wrap!.querySelectorAll("tbody tr[data-testid^='tl-row-']").length;
  ok(mounted < N, `tasklist: mounted rows (${mounted}) << total (${N}) — windowing active`);
  ok(mounted > 0, "tasklist: the visible window mounts rows (no blank list)");
  // 验收②+③：排序交互在虚拟化下仍正确重排首行，且滚动推进后挂载窗切换至目标区间（破坏即红）。
  const firstRowBeforeSort = wrap!.querySelector("tbody tr[data-testid^='tl-row-']")?.getAttribute("data-testid");
  const sortNumBtn = host.querySelector<HTMLButtonElement>('[data-testid="tl-sort-num"]');
  assert.ok(sortNumBtn, "tasklist: num sort button renders");
  await act(async () => { sortNumBtn!.click(); });
  await flush(3);
  const firstRowAfterSort = wrap!.querySelector("tbody tr[data-testid^='tl-row-']")?.getAttribute("data-testid");
  ok(
    firstRowBeforeSort !== firstRowAfterSort && firstRowAfterSort === `tl-row-${3000 - (N - 1)}`,
    `tasklist: num sort ascending moves lowest num (${3000 - (N - 1)}) to top under virtualization (was ${firstRowBeforeSort}, now ${firstRowAfterSort})`,
  );
  // 模拟向下滚动 5000px，验证虚拟窗口随滚动推进（不再停留在顶部首行）。
  Object.defineProperty(wrap!, "scrollTop", { configurable: true, writable: true, value: 5000 });
  await act(async () => {
    wrap!.dispatchEvent(new dom.window.Event("scroll", { bubbles: true }));
  });
  await flush(4);
  const firstRowAfterScroll = wrap!.querySelector("tbody tr[data-testid^='tl-row-']")?.getAttribute("data-testid");
  ok(
    firstRowAfterScroll !== firstRowAfterSort,
    `tasklist: scrolling advances mounted window away from top row (${firstRowAfterSort} -> ${firstRowAfterScroll})`,
  );
  await act(async () => { root.unmount(); });
  host.remove();
}

// ── ② HistoryPanel：500 条历史会话只挂载可视区窗口 ─────────────────────────
{
  const now = Date.now();
  const sessions = Array.from({ length: N }, (_, i) => ({
    path: `/s/v-${i}.jsonl`,
    title: `虚拟化证据会话 ${i}`,
    preview: `预览 ${i}`,
    turns: 3,
    createdAt: now - (i + 1) * 60_000,
    lastActivityAt: now - i * 60_000,
    modTime: now,
    current: false,
    open: false,
  })) as never[];
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <HistoryPanel
          presentation="page"
          kind="trash"
          sessions={sessions}
          running={false}
          onResume={() => {}}
          onPreview={async () => []}
          onDelete={() => {}}
          onRename={() => {}}
          onClose={() => {}}
        />
      </LocaleProvider>,
    );
  });
  await flush();
  const list = host.querySelector<HTMLElement>(".history-list[data-virtualized='true']");
  ok(Boolean(list), "history: list container carries the virtualization marker");
  const historyTotal = Number(list?.getAttribute("data-virtual-total") ?? "0");
  ok(historyTotal >= N, `history: data-virtual-total (${historyTotal}) >= session count (${N}, includes day headers)`);
  const mounted = list!.querySelectorAll(".hist-item").length;
  ok(mounted < N, `history: mounted rows (${mounted}) << total (${N}) — windowing active`);
  ok(mounted > 0, "history: the visible window mounts rows (no blank list)");
  // 数据完整性抽验：首条会话的标题在首屏可视窗口可见，右键菜单与点击选中可用。
  const firstTitleVisible = list!.textContent?.includes("虚拟化证据会话 0");
  ok(Boolean(firstTitleVisible), "history: the first session is mounted in the initial window");
  const firstItem = list!.querySelector<HTMLElement>(".hist-item");
  assert.ok(firstItem, "history: first item renders");
  await act(async () => {
    firstItem!.dispatchEvent(new dom.window.MouseEvent("contextmenu", { bubbles: true, cancelable: true, clientX: 80, clientY: 80 }));
  });
  await flush(3);
  ok(Boolean(document.querySelector(".context-menu")), "history: right-click context menu still opens on virtualized row");
  // 验收②+③：滚动推进窗口 + 搜索过滤（useDeferredValue）仍准确命中深处条目。
  Object.defineProperty(list!, "scrollTop", { configurable: true, writable: true, value: 6000 });
  await act(async () => {
    list!.dispatchEvent(new dom.window.Event("scroll", { bubbles: true }));
  });
  await flush(4);
  ok(
    !list!.textContent?.includes("虚拟化证据会话 0"),
    "history: scrolling down unmounts top item 0 and advances virtual window",
  );
  const searchInput = host.querySelector<HTMLInputElement>(".history-search input");
  assert.ok(searchInput, "history: search input renders");
  const nativeSetter = Object.getOwnPropertyDescriptor(dom.window.HTMLInputElement.prototype, "value")!.set!;
  await act(async () => {
    nativeSetter.call(searchInput, "虚拟化证据会话 499");
    searchInput!.dispatchEvent(new dom.window.Event("input", { bubbles: true }));
  });
  await flush(6);
  const filteredTotal = Number(host.querySelector<HTMLElement>(".history-list")?.getAttribute("data-virtual-total") ?? "0");
  ok(
    filteredTotal > 0 && filteredTotal <= 3 && Boolean(host.querySelector(".history-list")?.textContent?.includes("虚拟化证据会话 499")),
    `history: deferred search narrows 500 sessions to target match (virtual-total=${filteredTotal})`,
  );
  await act(async () => { root.unmount(); });
  host.remove();
}

// ── ③ CollabInboxPanel：500 封信件 & 500 条对话链均只挂载可视区窗口 ──────────
{
  const at = Date.now();
  const entries = Array.from({ length: N }, (_, i) => ({
    id: `vm-${i}`,
    from: `agent-${i % 7}`,
    to: "sc_main",
    at: at - i * 1000,
    threadId: `vm-${i}`,
    bucket: "mention",
    preview: `虚拟化证据信件 ${i}`,
    delivered: true,
    read: true,
  }));
  const chainsList = Array.from({ length: N }, (_, i) => ({
    threadId: `th-${i}`,
    participants: ["agent-a", "sc_main"],
    count: 2,
    firstAt: at - i * 2000,
    lastAt: at - i * 1000,
    preview: `链预览 ${i}`,
    entries: [entries[i]!],
  }));
  const snapshot = {
    revision: "1",
    settings: { retention: "7d" },
    total: N,
    returned: N,
    truncated: false,
    entries,
  };
  const bindings: CollabInboxBindings = {
    ListCollabMail: async () => snapshot as never,
    ListCollabMailChains: async () => ({ revision: "1", settings: { retention: "7d" }, total: N, chains: chainsList } as never),
    CountUnreadCollabMail: async () => 0,
    DismissCollabMail: async () => snapshot as never,
    MarkCollabMailRead: async () => snapshot as never,
    UndismissCollabMail: async () => snapshot as never,
    MarkCollabMailDecided: async () => snapshot as never,
    SetCollabMailRetention: async () => snapshot as never,
    SetCollabMailCleanupRule: async () => snapshot as never,
    CleanCollabMailNow: async () => ({ removed: 0, snapshot } as never),
    DeleteCollabMail: async () => snapshot as never,
    ClearAllCollabMail: async () => ({ removed: 0, snapshot } as never),
  };
  setCollabInboxOpen(true);
  const host = document.createElement("div");
  document.body.appendChild(host);
  const root = createRoot(host);
  await act(async () => {
    root.render(<LocaleProvider><CollabInboxPanel bindings={bindings} embedded /></LocaleProvider>);
  });
  await flush(10);
  const vrows = host.querySelector<HTMLElement>(".collab-inbox-panel__vrows");
  ok(Boolean(vrows), "inbox: list container carries the virtualization marker");
  ok(vrows?.getAttribute("data-virtual-total") === String(N), "inbox: data-virtual-total equals the full entry count");
  const mounted = vrows!.querySelectorAll(".collab-inbox-panel__row").length;
  ok(mounted < N, `inbox: mounted rows (${mounted}) << total (${N}) — windowing active`);
  ok(mounted > 0, "inbox: the visible window mounts rows (no blank list)");
  // 验收②+③：多选勾选 + 滚动推进虚拟窗口。
  const multiBtn = Array.from(host.querySelectorAll<HTMLButtonElement>(".collab-inbox-panel__toolbar button"))
    .find((b) => /Multi-select|多选/i.test(b.textContent ?? ""));
  assert.ok(multiBtn, "inbox: multi-select button renders");
  await act(async () => { multiBtn!.click(); });
  await flush(3);
  const firstCheck = host.querySelector<HTMLInputElement>(".collab-inbox-panel__check input");
  assert.ok(firstCheck, "inbox: row checkbox mounts in multi mode");
  await act(async () => { firstCheck!.click(); });
  await flush(2);
  ok(Boolean(firstCheck!.checked), "inbox: selecting a virtualized row toggles checkbox state");
  const panelEl = host.querySelector<HTMLElement>(".collab-inbox-panel");
  assert.ok(panelEl, "inbox: scroll container renders");
  Object.defineProperty(panelEl!, "scrollTop", { configurable: true, writable: true, value: 8000 });
  await act(async () => {
    panelEl!.dispatchEvent(new dom.window.Event("scroll", { bubbles: true }));
  });
  await flush(4);
  ok(
    !vrows!.textContent?.includes("虚拟化证据信件 0"),
    "inbox: scrolling advances virtual window past top entry 0",
  );
  // 切到对话链视图：500 条链同样走虚拟化窗口
  const chainsBtn = Array.from(host.querySelectorAll<HTMLButtonElement>("button")).find((b) => /Threads|对话链|Chains/i.test(b.textContent ?? ""));
  if (chainsBtn) {
    await act(async () => { chainsBtn.click(); });
    await flush(10);
    const vchains = host.querySelector<HTMLElement>(".collab-inbox-panel__vrows");
    const mountedChains = vchains?.querySelectorAll(".collab-inbox-panel__chain").length ?? 0;
    ok(vchains?.getAttribute("data-virtual-total") === String(N), "inbox chains: data-virtual-total equals full chain count");
    ok(mountedChains > 0 && mountedChains < N, `inbox chains: mounted (${mountedChains}) << total (${N}) — windowing active`);
  }
  setCollabInboxOpen(false);
  await act(async () => { root.unmount(); });
  host.remove();
}

dom.window.close();
process.stdout.write(`\ntl2121 virtualization DOM evidence: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
