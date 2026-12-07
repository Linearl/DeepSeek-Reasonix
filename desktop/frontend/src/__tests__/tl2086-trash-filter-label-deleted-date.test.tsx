// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2086-trash-filter-label-deleted-date.test.tsx
//
// tl2086（包144 UI 件）：回收站两处纯展示层缺陷。
//   问题 5（筛选维度不可辨）：HistoryFilterSelect 的 label 此前只进 aria-label
//     不上屏，两组筛选共用同一排 history.filterAll「全部」药丸——渲染成可见
//     维度标签（修前红：无 .history-filter__label 元素；修后绿：各自维度名）。
//   问题 6（删除日期不可判）：列表时间此前走 toLocaleTimeString 只有 HH:mm，
//     昨天删的与三天前删的显示一样——接 formatMessageTimestamp 三档契约
//     （tl1012 全局格式；修前红：跨天项无日期段），deletedAt 缺失的异常项给
//     明确占位「删除时间未知」（修前红：显示活动时间冒充删除时间）。
import { JSDOM } from "jsdom";
import { registerHooks } from "node:module";
import assert from "node:assert/strict";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { SessionMeta } from "../lib/types";

registerHooks({
  resolve(specifier, context, nextResolve) {
    if (specifier.endsWith(".svg")) return nextResolve("./asset-stub-for-tests.ts", { ...context, parentURL: import.meta.url });
    return nextResolve(specifier, context);
  },
});

(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", { pretendToBeVisual: true, url: "http://localhost/" });
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  // 钉 zh：维度标签与占位文案按 zh 词典断言（detectLocale 从 navigator 推断）。
  Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "zh-CN" });
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.HTMLButtonElement = dom.window.HTMLButtonElement;
  globalThis.Event = dom.window.Event;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.getComputedStyle = dom.window.getComputedStyle.bind(dom.window);
  return dom;
}

const now = new Date();
const DAY = 86_400_000;
const nowMs = now.getTime();
const pad2 = (n: number) => String(n).padStart(2, "0");

function session(overrides: Partial<SessionMeta> & { path: string; title: string }): SessionMeta {
  return {
    preview: "tl2086 preview",
    turns: 2,
    createdAt: nowMs - 10 * DAY,
    lastActivityAt: nowMs - 4 * DAY,
    modTime: nowMs - 4 * DAY,
    current: false,
    open: false,
    ...overrides,
  };
}

async function renderPanel(props: Record<string, unknown>) {
  const { HistoryPanel } = await import("../components/HistoryPanel");
  const { LocaleProvider, preloadLocale } = await import("../lib/i18n");
  // zh 词典是动态 import；测试 act 窗口内 provider 的懒加载 useEffect 不落地，
  // 预热一次（生产同走 preloadLocale），让 tr 按 navigator(zh-CN) 直接命中 zh。
  await preloadLocale("zh");
  const root = createRoot(document.getElementById("root")!);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <HistoryPanel
          running={false}
          onResume={() => {}}
          onPreview={async () => []}
          onDelete={() => {}}
          onRename={() => {}}
          onClose={() => {}}
          sessions={[]}
          {...props}
        />
      </LocaleProvider>,
    );
    await new Promise((resolve) => setTimeout(resolve, 100));
  });
  return root;
}

const filterLabels = () => Array.from(document.querySelectorAll<HTMLElement>(".history-filter__label")).map((node) => node.textContent?.trim() ?? "");
const timeStatOfRow = (title: string): string => {
  const item = Array.from(document.querySelectorAll<HTMLElement>(".hist-item"))
    .find((node) => node.querySelector(".hist-item__preview")?.textContent === title);
  assert.ok(item, `row ${title} renders`);
  const stats = item.querySelectorAll(".hist-item__stat");
  return stats[stats.length - 1]?.textContent?.trim() ?? "";
};

let dom!: ReturnType<typeof installDom>;
let root!: Awaited<ReturnType<typeof renderPanel>>;

// --- 问题 5：筛选维度标签（修前红 / 修后绿） ---
dom = installDom();
try {
  root = await renderPanel({
    kind: "trash",
    presentation: "page",
    sessions: [session({ path: "/t/a", title: "回收站A", deletedAt: nowMs - 3 * DAY })],
  });
  const labels = filterLabels();
  assert.equal(labels.length, 2, `trash shows a visible label per filter group (got ${labels.length}: ${JSON.stringify(labels)})`);
  assert.deepEqual(labels, ["范围", "删除时间"], "trash labels are the two distinct dimension names (scope/deleted-at), not the shared filterAll");
  assert.notEqual(labels[0], labels[1], "the two filter groups no longer share one caption");
  // 「全部」药丸仍在——标签只是新增，筛选选项集合零回归。
  const pills = Array.from(document.querySelectorAll<HTMLElement>(".history-filter__pill")).map((node) => node.textContent?.trim() ?? "");
  assert.ok(pills.filter((text) => text.startsWith("全部")).length === 2, "both filterAll pills survive (filter options unchanged)");
  console.log("PASS tl2086 trash filter dimension labels render (red before: label existed only in aria-label)");
} finally {
  await act(async () => root.unmount());
  dom.window.close();
}

dom = installDom();
try {
  // history 模式三组各有维度标签（含「状态」）。
  root = await renderPanel({
    kind: "history",
    presentation: "page",
    sessions: [session({ path: "/h/a", title: "历史A" })],
  });
  const historyLabels = filterLabels();
  assert.equal(historyLabels.length, 3, `history mode renders all three dimension labels (got ${JSON.stringify(historyLabels)})`);
  assert.deepEqual(historyLabels, ["范围", "状态", "活动时间"], "history labels are scope/status/activity");
  console.log("PASS tl2086 history filter dimension labels render");
} finally {
  await act(async () => root.unmount());
  dom.window.close();
}

// --- 问题 6：列表删除日期（修前红 / 修后绿） ---
dom = installDom();
try {
  const d3 = new Date(nowMs - 3 * DAY);
  const crossDayExpected = `${pad2(d3.getMonth() + 1)}-${pad2(d3.getDate())} ${pad2(d3.getHours())}:${pad2(d3.getMinutes())}`;
  const sameDay = new Date(nowMs - 60_000);
  const sameDayExpected = `${pad2(sameDay.getHours())}:${pad2(sameDay.getMinutes())}`;
  root = await renderPanel({
    kind: "trash",
    presentation: "page",
    sessions: [
      session({ path: "/t/old", title: "三天前删的", deletedAt: nowMs - 3 * DAY }),
      session({ path: "/t/today", title: "今天删的", lastActivityAt: nowMs, modTime: nowMs, deletedAt: nowMs - 60_000 }),
      session({ path: "/t/nodate", title: "缺删除时间的", }),
    ],
  });
  assert.ok(
    timeStatOfRow("三天前删的").includes(crossDayExpected),
    `cross-day deletion renders with its date (${crossDayExpected}); got ${JSON.stringify(timeStatOfRow("三天前删的"))} — bare HH:mm cannot tell how long ago`,
  );
  assert.equal(
    timeStatOfRow("今天删的"), sameDayExpected,
    "same-day deletion keeps the HH:mm form (zero regression on today's rows)",
  );
  assert.equal(
    timeStatOfRow("缺删除时间的"), "删除时间未知",
    `missing deletedAt renders an explicit placeholder; got ${JSON.stringify(timeStatOfRow("缺删除时间的"))} — activity time must not pose as deletion time`,
  );
  console.log("PASS tl2086 deletion dates via formatMessageTimestamp tiers + explicit missing-deletedAt placeholder");
} finally {
  await act(async () => root.unmount());
  dom.window.close();
}

// --- 三语言 locale key 同步（zh / en / zh-TW） ---
{
  const { zh } = await import("../locales/zh");
  const { en } = await import("../locales/en");
  const { zhTW } = await import("../locales/zh-TW");
  const keys = [
    "history.filterScope",
    "history.filterStatus",
    "history.filterDeletedAt",
    "history.filterActivity",
    "history.filterAll",
    "history.deletedAtUnknown",
  ] as const;
  for (const [name, dict] of [["zh", zh], ["en", en], ["zh-TW", zhTW]] as const) {
    for (const key of keys) {
      const value = (dict as Record<string, string | undefined>)[key];
      assert.ok(typeof value === "string" && value.length > 0 && value !== key, `${name}.${key} present and non-empty (got ${JSON.stringify(value)})`);
    }
  }
  console.log("PASS tl2086 locale keys synced across zh/en/zh-TW");
}
console.log("PASS tl2086-trash-filter-label-deleted-date");
