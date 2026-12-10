// Run: tsx src/__tests__/tl2157-compaction-failed-state.test.tsx
//
// tl2157 验收（前端半）：分块压缩失败后分段进度卡切「压缩失败」态——
//  1) 08:39 现场回放：Started(pass=1) → Progress(15/15 · 179068 tokens · 236
//     t/s · 15 段全 done) → Done(failed, attempt=1, errType="merge",
//     foldInstalled=false, segments 直带) → 卡同步翻失败态：pending=false、
//     计时停、TPS 清、15/15 完成分段保留、err_type 一行可展开、卡面不再有
//     「压缩中/分块压缩中」；破坏即红对偶=旧形态（segments/done/total/errType
//     丢弃）在本断言集上为红。
//  2) 07:52 现场回放（Done 丢失腿）：Progress(16/16) 后无 Done——摘要回执
//     context_maintenance(status=blocked/failed, action=summary,
//     foldInstalled=false) 单独到达也必须翻卡（消费侧兼容；foldInstalled=true
//     的「压缩保留、仅刷新失败」腿不得翻）。
//  3) 成功态回归（tl2134 面）：ok Done 终局卡不受影响。

import { JSDOM } from "jsdom";
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { LocaleProvider } from "../lib/i18n";
import { CompactionCard } from "../components/TranscriptCards";
import { initialState, reducer, type Item, type State } from "../lib/useController";
import type { CompactionSegmentView, WireEvent } from "../lib/types";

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

type CompactionItem = Extract<Item, { kind: "compaction" }>;

function lastCompaction(s: State): CompactionItem {
  const found = [...s.items].reverse().find((it): it is CompactionItem => it.kind === "compaction");
  if (!found) throw new Error("no compaction item in state");
  return found;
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

// 08:39 现场的分段终态：15 段全部 done（desktop.log 08:39:05 fold_done=15
// fold_total=15；tokens=179296 tokens_per_sec=236 与截图 ~236 tokens/s 同源）。
const done15: CompactionSegmentView[] = Array.from({ length: 15 }, (_, i) => ({
  index: i + 1,
  status: "done" as const,
  messages: 12,
  tokens: 45600,
  outputTokens: 890,
}));

// ── Part A: 08:39 现场回放（Done 直达的收敛腿）───────────────────────────────

{
  process.stdout.write("08:39 replay: Done(failed) flips the pending card synchronously (=<5s)\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "slash", pass: 1 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "slash", pass: 1, done: 15, total: 15, tokens: 179068, tokensPerSec: 236, segments: done15 } } as unknown as WireEvent });
  ok(lastCompaction(s).pending === true, "pre-condition: card is pending at 15/15");
  s = reducer(s, { type: "event", e: { kind: "compaction_done", compaction: { trigger: "slash", pass: 1, outcome: "failed", attempt: 1, reason: "summarizer output was truncated", errType: "merge", foldInstalled: false, segments: done15 } } as unknown as WireEvent });
  const card = lastCompaction(s);
  ok(card.pending === false && card.failed === true, "failed event flips the card to the failed state (计时停)");
  ok(card.tokensPerSec === undefined && card.tokens === undefined, "live readout legs are cleared (TPS 清)");
  ok(card.segments?.length === 15 && card.segments.every((seg) => seg.status === "done"), "15/15 完成分段保留可见（信息不丢）");
  ok(card.errType === "merge", "err_type rides the failed card (expandable leg source)");
  ok(card.done === 15 && card.total === 15, "chunk counts 15/15 stay on the failed card");
  ok(card.reason === "summarizer output was truncated", "closed-set reason still localizes");
}

// ── Part B: 失败卡渲染（分段悬浮腿 + err_type 展开腿）────────────────────────

let root: Root | null = null;

function renderCard(item: CompactionItem): string {
  if (!root) root = createRoot(container);
  act(() => {
    root!.render(<LocaleProvider><CompactionCard item={item} /></LocaleProvider>);
  });
  return container.innerHTML;
}

{
  process.stdout.write("component: failed card renders segments hover leg + err_type line, no compacting label\n");
  const item: CompactionItem = { kind: "compaction", id: "f1", pending: false, failed: true, attempt: 1, reason: "summarizer output was truncated", errType: "merge", foldInstalled: false, trigger: "slash", messages: 0, summary: "", archive: "", done: 15, total: 15, segments: done15 };
  const html = renderCard(item);
  ok(html.includes("compaction--failed"), "card renders the failed shape");
  ok(html.includes("err_type") && html.includes("merge"), "err_type 一行 present (expandable summary)");
  ok(html.includes("Hover for segment progress"), "15/15 完成分段 hover leg present (info not lost)");
  ok(!html.includes("Compacting") && !html.includes("compaction--pending"), "no「压缩中」shape remains (破坏即红面)");
  ok(!html.includes("tokens/s") && !html.includes("236"), "no live readout remains on the failed card");
}

{
  process.stdout.write("component: failed card WITHOUT errType/segments stays legacy-shaped (可选字段形态)\n");
  const item: CompactionItem = { kind: "compaction", id: "f2", pending: false, failed: true, attempt: 2, reason: "summarizer request failed", trigger: "slash", messages: 0, summary: "", archive: "" };
  const html = renderCard(item);
  ok(!html.includes("err_type"), "no err_type line on legacy payloads");
  ok(!html.includes("Hover for segment progress"), "no segments leg on legacy payloads");
  ok(html.includes("compaction--failed"), "failed shape unchanged for legacy payloads");
}

// ── Part C: 07:52 现场回放（Done 丢失，摘要回执单独收敛腿）───────────────────

{
  process.stdout.write("07:52 replay: summary receipt (failed/blocked, no fold) flips a pending card without any Done\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "slash", pass: 1 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_progress", compaction: { trigger: "slash", pass: 1, done: 16, total: 16, tokens: 93077, tokensPerSec: 274, segments: done15 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "context_maintenance", maintenance: { status: "blocked", action: "summary", trigger: "slash", operationId: "blocked-summary-1", reason: "context summary failed: merge: merge recovery made no progress (40715 >= 40715 tokens)", foldInstalled: false } } as unknown as WireEvent });
  const card = lastCompaction(s);
  ok(card.pending === false && card.failed === true, "receipt alone converges the pending card (双真相源收口)");
  ok(card.segments?.length === 15, "segments inherited from the pending card");
  ok((card.reason ?? "").includes("merge recovery made no progress"), "receipt reason lands on the card");
  ok(card.tokensPerSec === undefined, "readout cleared on the receipt flip");
}

{
  process.stdout.write("07:52 guard: fold-kept refresh receipt (foldInstalled=true) must NOT flip the card (任务 303 腿)\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "pressure", pass: 1 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "context_maintenance", maintenance: { status: "failed", action: "summary", trigger: "pressure", operationId: "failed-summary-kept", reason: "summary refresh failed after fold was applied (compaction kept): stream error", foldInstalled: true } } as unknown as WireEvent });
  ok(lastCompaction(s).pending === true, "fold-kept receipt keeps the card pending");
}

// ── Part D: 成功态回归（tl2134 面零回退）─────────────────────────────────────

{
  process.stdout.write("regression: ok Done still resolves to the terminal card (tl2134 面)\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "auto", pass: 1 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_done", compaction: { trigger: "auto", pass: 1, outcome: "ok", messages: 46, summary: "the briefing" } } as unknown as WireEvent });
  const card = lastCompaction(s);
  ok(card.pending === false && card.failed !== true && card.summary === "the briefing", "ok outcome keeps the terminal card face");
}

{
  process.stdout.write("regression: failed card restarts on the next Started (任务 867 面零回退)\n");
  let s: State = initialState;
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "slash", pass: 1 } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_done", compaction: { trigger: "slash", pass: 1, outcome: "failed", attempt: 1, reason: "summarizer output was truncated", errType: "merge", foldInstalled: false } } as unknown as WireEvent });
  s = reducer(s, { type: "event", e: { kind: "compaction_started", compaction: { trigger: "slash", pass: 1 } } as unknown as WireEvent });
  const card = lastCompaction(s);
  // 867 观测语义（既有代码，本件不改动）：tracked 重试复用同卡，attempt/reason
  // 作为计数器与上次失败事实保留（pending 态下标签机 pending 分支优先，
  // 卡面仍显示「压缩中」族）。
  ok(card.pending === true && card.attempt === 1 && card.reason !== undefined, "retry reuses the same card, attempt kept (867)");
  // tl2157 新增：pass-scoped 活事实（segments/errType）随重启清位——新分段
  // 结构由新 pass 的首个 Progress 重挂，stale 分段不再显示。
  ok(card.segments === undefined && card.errType === undefined, "restart clears pass-scoped segment/errType facts (tl2157)");
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
