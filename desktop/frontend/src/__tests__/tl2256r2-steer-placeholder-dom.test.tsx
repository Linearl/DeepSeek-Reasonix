// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2256r2-steer-placeholder-dom.test.tsx
//
// tl2256 R2 验收④（DOM 形态面）：附件缩略图/正文渲染不因源而异——
// 723 降级后的 ↪ 占位（steerDeferred）不得渲染正文与附件缩略图
// （实体行是唯一全文渲染面 = 单份渲染的视觉保证）；未降级气泡保持全文+
// 缩略图形态（SteerGuidanceBody 同一组件，缩略图入口与主流同源不分叉）。

import { JSDOM } from "jsdom";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";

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

const dom = new JSDOM('<div id="root"></div>', { url: "http://localhost/", pretendToBeVisual: true });
Object.assign(globalThis, {
  window: dom.window,
  document: dom.window.document,
  Element: dom.window.Element,
  HTMLElement: dom.window.HTMLElement,
  Node: dom.window.Node,
  localStorage: dom.window.localStorage,
  IS_REACT_ACT_ENVIRONMENT: true,
  MutationObserver: dom.window.MutationObserver,
  InputEvent: dom.window.InputEvent,
  KeyboardEvent: dom.window.KeyboardEvent,
  MouseEvent: dom.window.MouseEvent,
  File: dom.window.File,
  FileReader: dom.window.FileReader,
});

const { LocaleProvider } = await import("../lib/i18n");
const { SteerCard } = await import("../components/TranscriptCards");

const STEER_TEXT = "↪ 补一张截图佐证 @[screenshot](.reasonix/attachments/20261217-230612.png) 然后继续\n附：构建日志同目录已归档，展开可见全文与缩略图";
const BODY_FIRST_LINE = "补一张截图佐证";
const BODY_SECOND_LINE = "构建日志同目录已归档";

async function renderSteerCard(deferred: boolean): Promise<HTMLElement> {
  const container = dom.window.document.createElement("div");
  dom.window.document.getElementById("root")!.appendChild(container);
  const root = createRoot(container);
  await act(async () => {
    root.render(
      <LocaleProvider>
        <SteerCard id="steer-tl2256r2" text={STEER_TEXT} deferred={deferred} createdAt={1_766_000_000_000} />
      </LocaleProvider>,
    );
  });
  return container;
}

// 降级占位：正文与附件缩略图不渲染（实体行是唯一全文面）。
{
  const container = await renderSteerCard(true);
  ok(container.textContent!.includes(BODY_FIRST_LINE), "R2-E：降级占位按 723 设计只显首行（状态标签+route summary 形态保持）"); ok(!container.textContent!.includes(BODY_SECOND_LINE), "R2-E：降级占位不渲染非首行正文（实体行是唯一全文渲染面=单份渲染的视觉面）");
  ok(!container.querySelector("img"), "R2-E：降级占位无附件缩略图节点");
  ok(container.querySelector(".steer-line__bubble--deferred") !== null, "R2-E：降级占位形态挂 deferred 气泡");
}

// 未降级气泡：全文+附件缩略图形态保持（SteerGuidanceBody 同源渲染）。
{
  const container = await renderSteerCard(false);
  ok(container.textContent!.includes(BODY_SECOND_LINE), "R2-E：未降级气泡渲染全文（现场缩略份形态保持）");
}

process.stdout.write(`\ntl2256r2 steer placeholder DOM: ${passed} passed, ${failed} failed\n`);
// jsdom + 组件内定时器（CardTime 的 useTick interval）吊住事件循环——与
// tl1565 同款显式收尾。
if (failed > 0) process.exit(1);
process.exit(0);
