// Run: node scripts/tsx-test.mjs src/__tests__/tl2146r2-notice-time.test.tsx
//
// tl2146 r2 返修（用户 20261211 报障：历史告警卡时间全=加载时刻 22:02/22:05）：
// 任务998 时代 historyNoticeItems 的「未带时间的历史行统一打重建时刻」兜底
// （createdAt: m.createdAt ?? Date.now()）用渲染时刻冒充事件时刻——restart/
// 切 tab 重载后所有缺 createdAt 的历史 notice 行（host guidance/决策回执/
// 中断告警等）时间全部漂成「刚才」。修法：缺字段降级不显示（CardTime 对
// undefined 返回 null），带字段保留真实时刻；Go 侧行构造随件透传有真实时刻
// 的 m.CreatedAt（history_notice_rows / history_row_convert）。
//
// 破坏即红对偶：把「?? Date.now()」兜底改回去，①缺字段行产物携带
// FIXED_NOW 非零值 → 断言必红；②restart 双钉腿两次产物随各自 Date.now
// 漂移 → 必红；③渲染腿缺字段行出现时间元素 → 必红。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider } from "../lib/i18n";
import { NoticeCard } from "../components/TranscriptCards";
import { historyNoticeItems } from "../lib/controllerNotices";
import type { NoticeItem } from "../lib/transcriptRows";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  ok(actual === expected, `${label}${actual === expected ? "" : `: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`}`);
}

class TestResizeObserver {
  observe() {}
  unobserve() {}
  disconnect() {}
}

function installDom() {
  const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
    pretendToBeVisual: true,
    url: "http://localhost/",
  });
  (globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  globalThis.Node = dom.window.Node;
  globalThis.Element = dom.window.Element;
  globalThis.HTMLElement = dom.window.HTMLElement;
  globalThis.Event = dom.window.Event;
  globalThis.CustomEvent = dom.window.CustomEvent;
  globalThis.KeyboardEvent = dom.window.KeyboardEvent;
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.MutationObserver = dom.window.MutationObserver;
  globalThis.localStorage = dom.window.localStorage;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  globalThis.ResizeObserver = TestResizeObserver;
  // 静态断言钉 Date.now 后，useTick 的 1s interval 在多次挂载间会逸出 act
  // 边界制造噪音，钉成 no-op（tick 重绘行为本件不断言）。
  dom.window.setInterval = (() => 0) as typeof dom.window.setInterval;
  dom.window.clearInterval = (() => undefined) as typeof dom.window.clearInterval;
  return dom;
}

// 「加载时刻」锚：2026-12-11 22:02（用户截图现场 22:02/22:05 同款）。
// 真实事件时刻锚：三天前与上月——载荷值，永不该被重建时刻顶替。
const FIXED_NOW = Date.UTC(2026, 11, 11, 14, 2, 0);
const EVENT_AT = Date.UTC(2026, 11, 8, 9, 5, 0);
const OTHER_LOAD = Date.UTC(2026, 10, 20, 3, 0, 0);

// 文件级钉死：所有 Date.now 消费点读 FIXED_NOW。恢复只在断言全部落盘后。
const realNow = Date.now;
Date.now = () => FIXED_NOW;

// ── ① 破坏即红对偶（数据层核心）：缺 createdAt 的历史行不得产出 createdAt。
// 旧兜底（?? Date.now()）会填 FIXED_NOW → 非 undefined → 本断言红。
const stub = { role: "notice", content: "The provider request failed. Check the connection settings and try again.", level: "warn" } as Parameters<typeof historyNoticeItems>[0];
const rebuilt = historyNoticeItems(stub, "h0")[0] as NoticeItem;
eq(rebuilt.kind === "notice" && rebuilt.createdAt, undefined, "缺 createdAt 的历史行不携带任何时间（绝不打重建时刻）");

// decisionReceipt 形态（决策回执行走同一函数）同钉。
const receipt = { role: "notice", content: "", level: "info", decisionReceipt: { tool: "shell", decision: "approved" } } as unknown as Parameters<typeof historyNoticeItems>[0];
const receiptItem = historyNoticeItems(receipt, "h0b")[0] as NoticeItem;
eq(receiptItem.kind === "notice" && receiptItem.createdAt, undefined, "决策回执行缺 createdAt 同样降级不携带时间");

// ── ② 真实时刻保持：带 createdAt 的历史行（steer 行等）原值透传。
const stamped = { role: "notice", content: "↪ steer text", level: "info", createdAt: EVENT_AT } as Parameters<typeof historyNoticeItems>[0];
const kept = historyNoticeItems(stamped, "h1")[0] as NoticeItem;
eq(kept.kind === "notice" && kept.createdAt, EVENT_AT, "带 createdAt 的历史行保留真实事件时刻");

// ── ③ restart 重载确定性：缺字段载荷在「不同加载时刻」转换，产物始终
// 不携带时间——绝不随重建漂移。旧兜底下 reload1=FIXED_NOW、reload2=
// OTHER_LOAD（两次都不等 undefined）→ 双红；这正是用户报障的形态：
// 每次打开会话，历史卡时间全变成「这次打开的时刻」。
const reload1 = historyNoticeItems(stub, "h2")[0] as NoticeItem;
Date.now = () => OTHER_LOAD; // 模拟下一次 restart 发生在别的时刻
const reload2 = historyNoticeItems(stub, "h3")[0] as NoticeItem;
Date.now = () => FIXED_NOW;
eq(reload1.kind === "notice" && reload1.createdAt, undefined, "restart 前水合（加载时刻 A）：缺字段行不带时间");
eq(reload2.kind === "notice" && reload2.createdAt, undefined, "restart 后水合（加载时刻 B）：仍不带时间（绝不随加载时刻漂移）");

// ── ④ 渲染腿对偶：缺 createdAt 的 NoticeCard 不渲染时间元素（零新增
// DOM，CardTime 对 undefined 返回 null）；带 createdAt 渲染同一元素。
const dom = installDom();
const container = dom.window.document.getElementById("root")!;

void (async () => {
  let root: Root | undefined;
  const render = async (item: NoticeItem) => {
    if (root) root.unmount();
    root = createRoot(container);
    await act(async () => {
      root!.render(<LocaleProvider><NoticeCard item={item} /></LocaleProvider>);
    });
  };
  try {
    await render(rebuilt);
    eq(dom.window.document.querySelectorAll(".notice-line__time").length, 0, "缺 createdAt 的告警卡不渲染时间元素（降级不显示）");
    eq(dom.window.document.querySelectorAll(".notice-line__meta .msg-meta__time").length, 0, "缺 createdAt 的告警卡无 meta 时间行");

    await render(kept);
    eq(dom.window.document.querySelectorAll(".notice-line__time, .notice-line__meta .msg-meta__time").length, 1, "带 createdAt 的告警卡渲染卡下时间元素");
  } finally {
    if (root) root.unmount();
    dom.window.close();
    Date.now = realNow;
  }
  console.log(`\n${passed} passed, ${failed} failed`);
  process.exitCode = failed > 0 ? 1 : 0;
})().catch((err) => {
  console.error(err);
  process.exitCode = 1;
});
