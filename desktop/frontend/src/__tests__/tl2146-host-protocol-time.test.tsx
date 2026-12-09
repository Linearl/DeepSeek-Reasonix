// Run: node scripts/tsx-test.mjs src/__tests__/tl2146-host-protocol-time.test.tsx
//
// tl2146（tl2129 盘点 #5·时间戳补面）：host 注入块（HostProtocolNoticeCard）
// 此前无时间戳，而数据面 NoticeItem.createdAt 本就存在（live 走
// emittedAt ?? Date.now()，水合 notice 行经 appendNoticeItem 透传
// m.createdAt）。修法=只补显示半边：与 NoticeCard 同一 CardTime、同一
// notice-line__time 卡下末尾位置口径，不另起格式化（998 三档契约）。
//
// 破坏即红对偶：无 createdAt 的旧 notice 行（CardTime 对 undefined 返回
// null）卡面与改动前逐字节一致——折叠条本体不新增任何元素。

import { JSDOM } from "jsdom";
import * as React from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider } from "../lib/i18n";
import { HostProtocolNoticeCard } from "../components/TranscriptCards";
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
  // 本件钉的是静态三档文本（Date.now 已钉死）；useTick 的 1s interval 在
  // 多次挂载间会逸出 act 边界制造噪音，钉成 no-op（tick 行为本件不断言）。
  dom.window.setInterval = (() => 0) as typeof dom.window.setInterval;
  dom.window.clearInterval = (() => undefined) as typeof dom.window.clearInterval;
  return dom;
}

// 固定渲染时刻：2026-12-09 10:30（本地时区）。998 三档契约的确定性断言同款钉法。
const FIXED_NOW = new Date(2026, 11, 9, 10, 30, 0).getTime();
const at = (y: number, m: number, d: number, hh: number, mm: number): number => new Date(y, m - 1, d, hh, mm).getTime();

function hostItem(createdAt?: number): NoticeItem {
  return {
    kind: "notice",
    id: "n-host",
    level: "info",
    text: "↪ <session-context>\nActive goal: ship the release\n</session-context>",
    ...(createdAt !== undefined ? { createdAt } : {}),
  };
}

installDom();
const realNow = Date.now;
Date.now = () => FIXED_NOW;
const roots: Root[] = [];
try {
  const render = async (node: React.ReactElement) => {
    // 先卸掉上一棵 root 再挂新树——同容器叠 createRoot 会让 unmount 顺序
    // 冲突（"node to be removed is not a child"）污染断言输出。
    while (roots.length > 0) {
      const prev = roots.pop()!;
      await act(async () => { prev.unmount(); });
    }
    const root = createRoot(document.getElementById("root")!);
    roots.push(root);
    await act(async () => {
      root.render(<LocaleProvider>{node}</LocaleProvider>);
      await new Promise((r) => setTimeout(r, 0));
    });
  };
  const timeText = (cls: string): string | undefined =>
    document.querySelector<HTMLElement>(cls)?.textContent?.trim();

  // 新数据面：createdAt 在 → 卡下时间戳渲染（同日/跨天两档抽查）。
  await render(<HostProtocolNoticeCard item={hostItem(at(2026, 12, 9, 9, 12))} />);
  eq(timeText(".notice-line--host-protocol > .notice-line__time"), "09:12", "host 注入块同日档 = 09:12");
  eq(document.querySelector<HTMLElement>(".notice-line--host-protocol > .notice-line__time")?.tagName.toLowerCase(), "time", "host 注入块时间戳为 time 元素");

  await render(<HostProtocolNoticeCard item={hostItem(at(2026, 12, 5, 22, 9))} />);
  eq(timeText(".notice-line--host-protocol > .notice-line__time"), "12-05 22:09", "host 注入块跨天档 = 12-05 22:09");

  // 破坏即红对偶：无 createdAt（旧水合 notice 行）→ 不渲染时间元素，
  // 折叠条卡面与改动前逐字节一致（无占位、无 NaN）。
  await render(<HostProtocolNoticeCard item={hostItem()} />);
  eq(document.querySelector(".notice-line--host-protocol > .notice-line__time"), null, "无 createdAt 的 host 注入块零新增元素");
} finally {
  Date.now = realNow;
  // 收尾卸载也走 act——裸 unmount 会触发「update to Root not wrapped in
  // act」噪音（断言已全部完成，不影响结果，但输出要干净）。
  while (roots.length > 0) {
    const last = roots.pop()!;
    try {
      await act(async () => { last.unmount(); });
    } catch { /* already gone */ }
  }
}

console.log(`\ntl2146 host-protocol time: ${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
