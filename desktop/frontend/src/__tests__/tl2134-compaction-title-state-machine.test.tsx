// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2134-compaction-title-state-machine.test.tsx
//
// tl2134 验收（局部压缩卡标题状态机，最小方案=只改文案和状态、机制不动）：
//  A) 破坏即红（主钉·用户现场）：终局卡 + 同段思考续流（live reasoning 未完）
//     → fold header 标题=「压缩中」，不得再恒显「上下文已压缩」（改前必红）。
//     段模型用生产 buildTurnModels 真算 hasRunningWork，不吃测试手设值。
//  B) 选卡状态机（Started 已发、Done 未到窗口）：同段 [终局 pass1 留痕(tl1648),
//     pending pass2] → header 读最后一张（pending），不落任何终局文案（改前
//     find 首卡→「上下文已压缩」必红）。
//  C) 卡面三态：终局卡 segmentActive=true→「压缩中」；缺省（既有调用点/水合卡）
//     →「上下文已压缩」逐字节不变；pass>1 轮次后缀两态都不回归；pending 卡
//     文案零回归（973 精确串钉）。
//  D) 完成态：段落沉降（无在飞工作）→ header/卡回「上下文已压缩」。
//  E) 接线三环：行模型 segmentActive 直传 → 渲染器透传 → 卡消费；三语键在场。
//  F) 抽查（机制未动面）：ReasoningContent 承载的思考行在压缩后仍在段内
//    （foldDisplayItems 保留 reasoning 项）——可见性不回归的结构钉。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import React from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider } from "../lib/i18n";
import { ProcessFoldHeader } from "../components/ProcessFoldHeader";
import { CompactionCard } from "../components/TranscriptCards";
import { buildTurnModels, NO_LIVE, type CompactionItem, type SegmentModel } from "../lib/transcriptRows";
import type { Item } from "../lib/useController";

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

// 三语容忍正则（task1021 惯用法：测试环境默认语言不确定 zh/en）。
// 中间态：zh「压缩中」/ en "Compacting"（context.windowStatusCompacting）。
// 完成态：zh「上下文已压缩」/ en "Context compacted"。
const INTERMEDIATE = /压缩中|Compacting/;
const TERMINAL = /已压缩|compacted/;

function terminalCard(over: Partial<CompactionItem> = {}): Item {
  return {
    kind: "compaction",
    id: "c1",
    pending: false,
    trigger: "pressure",
    messages: 5,
    summary: "- goal: done",
    archive: "",
    pass: 1,
    ...over,
  } as Item;
}

function userItem(): Item {
  return { kind: "user", id: "u1", text: "hi" } as Item;
}

function streamingAssistant(id = "a1"): Item {
  // ReasoningContent 承载面：思考文本走 live 缓冲（hasReasoning），条目本体
  // reasoning 空但 live 指针挂在上面——生产恢复/首 delta 前的真实形态。
  return { kind: "assistant", id, text: "", reasoning: "", streaming: true } as Item;
}

/** 生产真算段模型：buildTurnModels → 最后回合最后段的 SegmentModel。 */
function realSegment(items: readonly Item[], live = NO_LIVE, running = false): SegmentModel {
  const turns = buildTurnModels(items, live, running);
  const model = turns[turns.length - 1];
  return model.segments[model.segments.length - 1];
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
  globalThis.MouseEvent = dom.window.MouseEvent;
  globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
  globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);
  return dom;
}

const dom = installDom();
const container = dom.window.document.getElementById("root") as HTMLElement;
let root: Root | null = null;

function renderHeader(segment: SegmentModel) {
  const header = React.createElement(ProcessFoldHeader, {
    segment,
    open: false,
    onToggle: () => {},
  });
  root!.render(React.createElement(LocaleProvider, null, header));
}

function headerLabel(): string {
  const el = container.querySelector(".turn-collapse__label, .readonly-batch__label");
  return el ? el.textContent ?? "" : "";
}

function renderCard(item: Item, segmentActive?: boolean) {
  root!.render(
    React.createElement(
      LocaleProvider,
      null,
      React.createElement(CompactionCard, { item: item as CompactionItem, ...(segmentActive !== undefined ? { segmentActive } : {}) }),
    ),
  );
}

try {
  root = createRoot(container);

  // ── Part A: 破坏即红（主钉）——终局卡 + 同段思考续流 → 「压缩中」 ──────────
  {
    process.stdout.write("break-red: terminal card + live reasoning stream -> intermediate title\n");
    // 用户现场时间线：压缩 Done 已落（卡终局、pass 留痕），摘要后思考继续流。
    const items = [userItem(), terminalCard(), streamingAssistant()];
    const live = { id: "a1", hasAnswerText: false, hasReasoning: true, reasoningComplete: false };
    const segment = realSegment(items, live, true);
    ok(segment.hasRunningWork === true, "production segment reports running work while reasoning streams");
    ok(segment.displayItems.some((it) => it.kind === "compaction") && segment.displayItems.some((it) => it.kind === "assistant"), "compaction card and the streaming reasoning share one fold segment");
    act(() => renderHeader(segment));
    const label = headerLabel();
    ok(INTERMEDIATE.test(label), `header shows intermediate「压缩中」: ${JSON.stringify(label)}`);
    ok(!TERMINAL.test(label), `header must NOT claim the terminal copy mid-stream: ${JSON.stringify(label)}`);
  }

  // ── Part B: 选卡状态机——[终局 pass1 留痕, pending pass2] 读最后一张 ─────────
  {
    process.stdout.write("selection: Started-without-Done window reads the LAST (pending) card\n");
    const items = [userItem(), terminalCard({ id: "c1", pass: 1 }), terminalCard({ id: "c2", pending: true, pass: 2, messages: 0, summary: "", done: 0, total: 0 })];
    const segment = realSegment(items, NO_LIVE, true);
    act(() => renderHeader(segment));
    const label = headerLabel();
    ok(!TERMINAL.test(label), `Started-in-flight window never reads「已压缩」: ${JSON.stringify(label)}`);
    ok(/第 2 轮|round 2/.test(label), `pending pass-2 round marker surfaces: ${JSON.stringify(label)}`);
  }

  // ── Part C: 卡面三态 ──────────────────────────────────────────────────────────
  {
    process.stdout.write("card: three-state title machine\n");
    // 中间态：终局卡 + 段仍在飞 → 「压缩中」。
    act(() => renderCard(terminalCard(), true));
    const midCard = container.textContent ?? "";
    ok(INTERMEDIATE.test(midCard), `terminal card with segmentActive shows intermediate: ${JSON.stringify(midCard.slice(0, 80))}`);
    ok(!TERMINAL.test(midCard), `terminal card with segmentActive must NOT show terminal copy: ${JSON.stringify(midCard.slice(0, 80))}`);

    // 完成态：沉降 → 「上下文已压缩」。
    act(() => renderCard(terminalCard(), false));
    const doneCard = container.textContent ?? "";
    ok(TERMINAL.test(doneCard), `settled card keeps the terminal copy: ${JSON.stringify(doneCard.slice(0, 80))}`);

    // 既有调用点零变化钉：segmentActive 缺省（预览面/水合卡/旧调用）→ 终局文案。
    act(() => renderCard(terminalCard()));
    const legacyCard = container.textContent ?? "";
    ok(TERMINAL.test(legacyCard), `segmentActive undefined keeps the byte-identical legacy face: ${JSON.stringify(legacyCard.slice(0, 80))}`);

    // pass>1 轮次后缀不回归：中间态/完成态都带「共 2 轮」。
    act(() => renderCard(terminalCard({ pass: 2 }), true));
    const midRound = container.textContent ?? "";
    ok(INTERMEDIATE.test(midRound) && /共 2 轮|2 rounds/.test(midRound), `intermediate keeps the rounds suffix: ${JSON.stringify(midRound.slice(0, 90))}`);
    act(() => renderCard(terminalCard({ pass: 2 }), false));
    const doneRound = container.textContent ?? "";
    ok(TERMINAL.test(doneRound) && /共 2 轮|2 rounds/.test(doneRound), `terminal keeps the rounds suffix: ${JSON.stringify(doneRound.slice(0, 90))}`);

    // pending 卡零回归（973 钉）：segmentActive 不改写进行中文案。
    const pendingCard: Item = { kind: "compaction", id: "c9", pending: true, trigger: "pressure", messages: 0, summary: "", archive: "" };
    act(() => renderCard(pendingCard, true));
    const pendText = container.textContent ?? "";
    ok(/正在压缩对话…|Compacting conversation…/.test(pendText), `pending card copy unchanged (973 pin): ${JSON.stringify(pendText.slice(0, 80))}`);
  }

  // ── Part D: 完成态——段落沉降后 header 回「上下文已压缩」 ─────────────────────
  {
    process.stdout.write("settled: header returns to the terminal copy once the episode settles\n");
    const items = [userItem(), terminalCard()];
    const segment = realSegment(items, NO_LIVE, false);
    ok(segment.hasRunningWork === false, "settled segment reports no running work");
    act(() => renderHeader(segment));
    const label = headerLabel();
    ok(TERMINAL.test(label), `settled header shows the terminal copy: ${JSON.stringify(label)}`);
  }

  // ── Part E: 接线三环（行模型→渲染器→卡）+ 三语键 ─────────────────────────────
  {
    process.stdout.write("wiring: row model -> renderer -> card three-ring + locale keys\n");
    const testDir = dirname(fileURLToPath(import.meta.url));
    const rows = readFileSync(resolve(testDir, "../lib/transcriptRows.ts"), "utf8");
    const renderer = readFileSync(resolve(testDir, "../components/useTranscriptRowRenderer.tsx"), "utf8");
    const cards = readFileSync(resolve(testDir, "../components/TranscriptCards.tsx"), "utf8");
    ok(rows.includes("segmentActive: segment.hasRunningWork"), "row model carries the segment activity onto the compaction row");
    ok(renderer.includes("segmentActive={row.segmentActive}"), "renderer threads segmentActive into CompactionCard");
    ok(cards.includes("segmentActive ? t(\"context.windowStatusCompacting\") : t(\"compaction.title\")"), "card head flips between intermediate and terminal copy");
    const zh = readFileSync(resolve(testDir, "../locales/zh.ts"), "utf8");
    const en = readFileSync(resolve(testDir, "../locales/en.ts"), "utf8");
    const zhTw = readFileSync(resolve(testDir, "../locales/zh-TW.ts"), "utf8");
    ok(zh.includes("\"context.windowStatusCompacting\"") && en.includes("\"context.windowStatusCompacting\"") && zhTw.includes("\"context.windowStatusCompacting\""), "intermediate key exists in all three locales");
  }

  // ── Part F: 机制未动抽查——压缩后思考可见性（ReasoningContent 承载面） ────────
  {
    process.stdout.write("mechanism-untouched: post-compaction reasoning stays visible in the segment\n");
    // 结构钉（同 tl2130 抽查口径）：foldDisplayItems 保留带 reasoning 的条目，
    // 摘要后新思考行不因本改动消失。带 reasoning 文本的 assistant（流已完）
    // 在沉降段 displayItems 中在场。
    const items = [userItem(), terminalCard(), { kind: "assistant", id: "a2", text: "", reasoning: "post-summary thinking", streaming: false } as Item];
    const segment = realSegment(items, NO_LIVE, false);
    ok(segment.displayItems.some((it) => it.kind === "assistant" && (it as Extract<Item, { kind: "assistant" }>).reasoning === "post-summary thinking"), "post-compaction reasoning row stays in the fold display items");
  }
} finally {
  act(() => {
    root?.unmount();
    root = null;
  });
  dom.window.close();
}

process.stdout.write(`\ntl2134: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
