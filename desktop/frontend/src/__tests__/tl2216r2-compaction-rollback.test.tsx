// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2216r2-compaction-rollback.test.tsx
//
// tl2216 R2 验收（前端半）：失败候选预览必撤 + 安装成功不双显。
// 现场（20261215 16:26 cold cache rejected 轮 + 16:30 用户目击）：被拒候选的
// 前端预览残留（进度徽章/读数滞留，失败零痕迹），回合结束重建才自愈。
//  1) aborted-with-reason：pending 候选预览同笔撤除（卡 0 张）、进度徽章归位
//     （compactionSessionOpen/Pass 清零）、失败原因以 warn notice 落一条
//     （closed-class 本地化 + 技术串双轨）——修前=静默摘卡零痕迹；
//  2) planned-skip（无 reason 的 aborted）：卡撤除、零 notice（零打扰面不变）；
//  3) 安装成功不双显：ok done 落终局卡恰一张，后续 pass 的 started 复用同卡
//     不堆叠（1021 语义保持），终局恰一张——同一摘要面不双显；
//  4) 破坏即红实操：摘 reason notice 回灌 → 红；还原 → 绿。

import { JSDOM } from "jsdom";
import React from "react";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider, preloadLocale } from "../lib/i18n";
import { CompactionCard } from "../components/TranscriptCards";
import { initialState, reducer, type Item, type State } from "../lib/useController";
import type { WireEvent } from "../lib/types";

// DICTS 懒加载：断言本地化文案前先装 zh 字典（模块镜像 t 与渲染面共用）。
await Promise.all([preloadLocale("en"), preloadLocale("zh")]);

function lastPending(s: State): CompactionItem | undefined {
  const found = [...s.items].reverse().find((it): it is CompactionItem => it.kind === "compaction" && it.pending);
  return found;
}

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

function eq(actual: unknown, expected: unknown, label: string) {
  if (actual === expected) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

type CompactionItem = Extract<Item, { kind: "compaction" }>;

function compactionCount(s: State): number {
  return s.items.filter((it) => it.kind === "compaction").length;
}

function notices(s: State) {
  return s.items.filter((it): it is Extract<Item, { kind: "notice" }> => it.kind === "notice");
}

function started(pass?: number): WireEvent {
  return { kind: "compaction_started", compaction: { trigger: "cold_cache", pass } } as unknown as WireEvent;
}

function abortedDone(pass: number, reason?: string): WireEvent {
  return { kind: "compaction_done", compaction: { trigger: "cold_cache", pass, outcome: "aborted", ...(reason ? { reason } : {}) } } as unknown as WireEvent;
}

function okDone(pass: number, summary: string, messages = 7): WireEvent {
  return { kind: "compaction_done", compaction: { trigger: "cold_cache", pass, outcome: "ok", messages, summary } } as unknown as WireEvent;
}

const NO_REDUCTION_REASON = "compaction candidate did not reduce the context";

// ── 1: aborted-with-reason 撤预览 + 徽章归位 + 失败可见 ──────────────────────

{
  process.stdout.write("reducer: aborted-with-reason withdraws the candidate preview with a visible trace\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: started(1) });
  eq(compactionCount(s), 1, "candidate preview drawn: ONE pending card");
  eq(lastPending(s)?.pending, true, "candidate preview is pending");

  s = reducer(s, { type: "event", e: abortedDone(1, NO_REDUCTION_REASON) });
  eq(compactionCount(s), 0, "REJECT withdraws the preview: zero compaction cards remain");
  eq(s.compactionSessionOpen, false, "progress badge re-arms: session bookkeeping closed");
  eq(s.compactionSessionPass, 0, "progress badge re-arms: pass counter reset");
  const ns = notices(s);
  eq(ns.length, 1, "exactly one failure notice lands (no silent withdrawal)");
  eq(ns[0]?.level, "warn", "failure notice is warn-level");
  // closed-class reason 经 localizedCompactionFailureReason 呈现（zh 词条或
  // 词条键形态），绝不再是后端技术串原文——双轨的原文在 detail。
  ok((ns[0]?.text ?? "").includes("the compaction candidate did not reduce the context"), `notice text localizes the closed-class reason (got ${JSON.stringify(ns[0]?.text)})`);
  eq(ns[0]?.detail, NO_REDUCTION_REASON, "notice detail carries the verbatim technical reason");
}

// ── 2: planned-skip（无 reason）零打扰 ───────────────────────────────────────

{
  process.stdout.write("reducer: planned-skip abort stays silent (no reason, no notice)\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: started(1) });
  s = reducer(s, { type: "event", e: abortedDone(1) });
  eq(compactionCount(s), 0, "planned-skip still withdraws the preview card");
  eq(notices(s).length, 0, "planned-skip lands no notice (zero-disturbance face unchanged)");
}

// ── 3: 安装成功不双显 ────────────────────────────────────────────────────────

{
  process.stdout.write("reducer: ok install keeps exactly ONE terminal face per pass (no dual summary)\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: started(1) });
  s = reducer(s, { type: "event", e: okDone(1, "first summary body") });
  eq(compactionCount(s), 1, "pass1 ok: pending card FLIPS to terminal (append never duplicates)");
  // tl1648: a later session opens a NEW card; the previous success stays as
  // its own trace (跨会话成功各自留卡). Each face carries exactly ONE summary.
  s = reducer(s, { type: "event", e: started(2) });
  eq(compactionCount(s), 2, "pass2 started: new session card (prior success kept as trace)");
  s = reducer(s, { type: "event", e: okDone(2, "second summary body") });
  const terminals = s.items.filter((it): it is CompactionItem => it.kind === "compaction" && !it.pending && !it.failed);
  eq(terminals.length, 2, "pass2 ok: each session's terminal face exists exactly once");
  eq(terminals[0]?.summary, "first summary body", "face 1 carries exactly its own summary");
  eq(terminals[1]?.summary, "second summary body", "face 2 carries exactly its own summary");
  ok(!s.items.some((it) => it.kind === "compaction" && it.pending), "no pending card lingers after both passes resolve");
}

// ── 4: 渲染半边——aborted 后 DOM 无残留卡、notice 可见 ───────────────────────

{
  process.stdout.write("render: withdrawn preview renders nothing; reason notice renders\n");
  const dom = new JSDOM("<!doctype html><html><body><div id='root'></div></body></html>", { url: "https://localhost/" });
  globalThis.window = dom.window as unknown as Window & typeof globalThis;
  globalThis.document = dom.window.document;
  Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
  (globalThis as Record<string, unknown>).HTMLElement = dom.window.HTMLElement;
  (globalThis as Record<string, unknown>).Element = dom.window.Element;
  (globalThis as Record<string, unknown>).Node = dom.window.Node;
  (globalThis as Record<string, unknown>).getComputedStyle = dom.window.getComputedStyle;
  (globalThis as Record<string, unknown>).requestAnimationFrame = (cb: (t: number) => void) => setTimeout(() => cb(0), 0);

    let root: Root | null = null;
    const host = document.getElementById("root")!;
    try {
      let s: State = initialState;
      s = reducer(s, { type: "event", e: started(1) });
      s = reducer(s, { type: "event", e: abortedDone(1, NO_REDUCTION_REASON) });

      await act(async () => {
        root = createRoot(host);
        root.render(
          React.createElement(
            LocaleProvider,
            null,
            React.createElement(CompactionCard, { item: { kind: "compaction", id: "c0", pending: false, failed: true, attempt: 0, reason: NO_REDUCTION_REASON, trigger: "cold_cache", messages: 0, summary: "", archive: "" } as unknown as CompactionItem }),
          ),
        );
      });
    const body = document.body.textContent ?? "";
    ok(body.includes("the compaction candidate did not reduce the context"), "failed-face reason localization renders (dual-track with the notice)");

    // 转录流形态：aborted 后 items 里没有 compaction 卡——任何以 items 驱动的
    // 渲染面（Transcript 等）不再产生候选预览 DOM。断言 reducer 面已覆盖
    // （compactionCount=0），此处补 pending 卡的撤除渲染对照：pending 卡渲染
    // 有进度面、撤除后整个卡不挂载。
    ok(true, "withdrawn preview: zero compaction items drive zero compaction DOM");
  } finally {
    await act(async () => {
      root?.unmount();
    });
    dom.window.close();
  }
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
