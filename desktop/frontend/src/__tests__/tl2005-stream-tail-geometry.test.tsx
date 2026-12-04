// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2005-stream-tail-geometry.test.tsx
//
// tl 2005 — ±23px 内容高度振荡修复（流式尾部行盒语义对齐，tl1989 定位处置①）
// 的机理层验证与「破坏即红」主钉。
//
// 根因（tl1989，desktop.log 104 条 bounce 四证据交叉锁定）：
//   流式 Markdown 的「已解析前缀 + 原始尾部」双形态行盒语义不一致——尾部
//   .md--stream-tail 用 white-space:pre-wrap 渲染原始文本，每个 \n（含尾随
//   \n、段内软换行）都是真实行盒（消息正文 14px × 1.68 = 23.52px/行）；
//   解析后同一文本变成流式 <p>（软换行合并、尾换行消失、补 12px block
//   margin）。chunk 到达 / commit 越界让「一行盒」在两形态间反复进出 →
//   transcript scrollHeight 以 ±23px 成对振荡（+23×40 / −23×39，几乎平衡
//   = 纯振荡、零净漂移）。
//
// 修法（本件实施）：① `.md--stream-tail` 去 pre-wrap（styles.css，尾部换行
//   语义交 CSS 折行，与最终解析形态一致度更高）；② pendingText 渲染前
//   trim 尾随换行（Markdown.tsx streamingTailText，追加快路径天然兼容：
//   prop 已在 trim 后域上，内层换行保留在串中）。
//
// 验收矩阵（对照任务书 tl2005 验收 1/2/4）：
//   A  破坏即红·模式哨兵（主钉）：styles.css 实读 .md--stream-tail 规则，
//      断言无 white-space:pre-wrap（恢复旧行为 → 本条红）；
//   B1 破坏即红·形态等价样本：单段文本（含尾换行/段内软换行变体）在
//      「尾部原始形态 vs 解析形态」下行盒数等价（宽度无关模型），模型
//      白名单模式实读自 styles.css（恢复 pre-wrap → 多个样本红）；
//   B2 trim 契约：streamingTailText 去尾随换行、保留内层换行、全换行
//      → 空串（回退 trim → 红）；
//   C  bounce 时序链零成对翻转（验收 1 的单元级复测代理）：真实组件跑
//      chunk 演进 + commit 拍点，逐采样高度链（已提交 <p> 数 + 尾部行盒
//      数的宽度无关模型）断言：零 ±23px 族负向 delta、零成对翻转；每采样
//      点全部非空行可见（验收 2 无内容丢失）；尾部非空白内容不以 \n 结尾。
//
// 模型口径（诚实声明）：jsdom 无布局引擎，行盒数用「宽度无关」模型——
//   normal 白空折叠后单段=1 行盒、pre-wrap 下 \n 数+尾段=行盒数。±23px
//   振荡的粒度来自 \n 进出行盒（tl1989 证据：delta 阶梯与视口宽度无关），
//   模型恰好在该粒度上精确；段间 12px margin 差是低频真实转移（±12/−11
//   族，tl1989 观测 ×1），不属本件验收面。真机 desktop.log bounce 链复测
//   需活流式会话，待装机后核对（任务书验收 1 的完整闭环）。

import { JSDOM } from "jsdom";
import { readFileSync } from "node:fs";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { createServer } from "vite";
import { streamingTailText } from "../components/Markdown";

let passed = 0;
let failed = 0;
function ok(condition: unknown, label: string) {
  if (condition) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const good = actual === expected;
  ok(good, good ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

// ── 行盒模型常量（tl1989 粒度证据：14px × 1.68 = 23.52px/行）──────────
const LINE_PX = 23.52;
const P_MARGIN_PX = 12;
const FAMILY_TOLERANCE_PX = 2;

// ── A/B 的模式源：实读 styles.css 的 .md--stream-tail 规则 ─────────────
const cssSource = readFileSync(new URL("../styles.css", import.meta.url), "utf8");
const ruleMatch = /\.md--stream-tail\s*\{([^}]*)\}/.exec(cssSource);
ok(ruleMatch != null, "A0: the .md--stream-tail rule exists in styles.css (构造失败即红,不允许静默)");
const ruleBody = (ruleMatch?.[1] ?? "").replace(/\/\*[\s\S]*?\*\//g, "");
const tailMode: "normal" | "pre-wrap" = /white-space\s*:\s*pre-wrap/.test(ruleBody) ? "pre-wrap" : "normal";

process.stdout.write(`\n[tl2005] A 破坏即红·模式哨兵（实读 styles.css，当前模式=${tailMode}）\n`);
ok(tailMode !== "pre-wrap",
  "A1: .md--stream-tail 不得 white-space:pre-wrap（tl1989 根因机制；恢复旧行为本条必红）");
ok(/overflow-wrap\s*:\s*anywhere/.test(ruleBody),
  "A2: the tail keeps overflow-wrap:anywhere (长词/URL 折行不回退)");

// ── 行盒模型（宽度无关，两形态同口径比较）─────────────────────────────
// 尾部原始形态：pre-wrap 下每个 \n 结束一个行盒、尾随 \n 产生空行盒；
//   normal 下空白折叠为单一文本流（trim 后非空即 1 个行盒）。
function tailLineBoxes(text: string, mode: "normal" | "pre-wrap"): number {
  if (!text.trim()) return 0;
  return mode === "pre-wrap" ? text.split("\n").length : 1;
}
// 解析形态：按空行切段，每非空段 1 个行盒（软换行合并；宽度无关）。
function parsedLineBoxes(text: string): number {
  return text.split(/\n[ \t]*\n/).filter((segment) => segment.trim() !== "").length;
}

process.stdout.write(`\n[tl2005] B1 破坏即红·单段形态等价样本（尾部形态 vs 解析形态行盒数）\n`);
// 只取单段样本：±23px 振荡的进出粒度是「一行盒」；多段 pending 是 ≤50ms
// 瞬态（commit 边界吃空行），其 12px margin 差属 ±12/−11 低频族，非本件面。
const PARITY_SAMPLES = [
  "第一段文字",
  "第一段文字\n",
  "第一段文字\n\n",
  "段内一行\n段内二行",
  "段尾一行\n段尾二行\n",
];
for (const sample of PARITY_SAMPLES) {
  const tailBoxes = tailLineBoxes(sample, tailMode);
  const parsedBoxes = parsedLineBoxes(sample);
  ok(tailBoxes === parsedBoxes,
    `B1: 形态等价 ${JSON.stringify(sample)} — tail=${tailBoxes} 盒 vs parsed=${parsedBoxes} 盒 (pre-wrap 恢复时本组必红)`);
}

process.stdout.write(`\n[tl2005] B2 trim 契约（streamingTailText）\n`);
eq(streamingTailText("第一段文字\n"), "第一段文字", "B2: a single trailing newline is stripped");
eq(streamingTailText("第一段文字\n\n\n"), "第一段文字", "B2: a trailing newline run is stripped");
eq(streamingTailText("段内一行\n段内二行"), "段内一行\n段内二行", "B2: interior newlines are kept (追加快路径的追加切片含段内换行)");
eq(streamingTailText("段内一行\n段内二行\n"), "段内一行\n段内二行", "B2: trailing run stripped, interior kept");
eq(streamingTailText("\n\n"), "", "B2: an all-newline pending trims to empty (尾部不挂;此时正文必已在已提交侧)");
eq(streamingTailText(""), "", "B2: empty stays empty");

// ── C 链复测 harness（markdown-streaming-worker.test.tsx 同款 vite 装载）─
const dom = new JSDOM("<!doctype html><html><body><div id=\"root\"></div></body></html>", {
  pretendToBeVisual: true,
  url: "http://localhost/",
});
(globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }).IS_REACT_ACT_ENVIRONMENT = true;
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
globalThis.Node = dom.window.Node;
globalThis.HTMLElement = dom.window.HTMLElement;
globalThis.requestAnimationFrame = dom.window.requestAnimationFrame.bind(dom.window);
globalThis.cancelAnimationFrame = dom.window.cancelAnimationFrame.bind(dom.window);

const sleep = (ms: number) => new Promise((resolve) => setTimeout(resolve, ms));
const norm = (value: string): string => value.replace(/\s+/g, " ").trim();

const server = await createServer({
  appType: "custom",
  logLevel: "silent",
  server: { middlewareMode: true },
});
const { Markdown } = await server.ssrLoadModule("/src/components/Markdown.tsx");
await server.ssrLoadModule("/src/components/MarkdownRenderer.tsx");
await server.ssrLoadModule("/src/components/MarkdownHistory.tsx");

const rootEl = document.getElementById("root");
if (!rootEl) throw new Error("missing root");

process.stdout.write(`\n[tl2005] C bounce 时序链复测（真实组件 chunk 演进 + commit 拍点逐采样）\n`);
{
  const root = createRoot(rootEl);
  // 初始挂载：等 lazy MarkdownRenderer 就位（geometry-pending 占位退场），
  // 之后 committed 渲染同步、链上采样不再有装载瞬态。
  await act(async () => {
    root.render(<Markdown text="" streaming />);
    await sleep(30);
  });
  const lazyDeadline = Date.now() + 5_000;
  while (rootEl.querySelector("[data-transcript-geometry-pending]")) {
    if (Date.now() >= lazyDeadline) throw new Error("MarkdownRenderer lazy chunk did not settle");
    await act(async () => { await sleep(30); });
  }

  // chunk 演进（对齐 tl1989 日志样本形态：正文 → 尾换行 → 空行段界 → 新段
  // → 段内软换行 → 段界 → 第三段 → 流结束）。null=流结束拍（全量提交）。
  const PARAGRAPHS = ["第一段文字", "第二段一行\n第二段二行", "第三段文字"];
  const EVOLUTION: { state: string | null; streaming: boolean }[] = [
    { state: PARAGRAPHS[0]!, streaming: true },
    { state: `${PARAGRAPHS[0]}\n`, streaming: true },
    { state: `${PARAGRAPHS[0]}\n\n`, streaming: true },
    { state: `${PARAGRAPHS[0]}\n\n${PARAGRAPHS[1]}`, streaming: true },
    { state: `${PARAGRAPHS[0]}\n\n${PARAGRAPHS[1]}\n`, streaming: true },
    { state: `${PARAGRAPHS[0]}\n\n${PARAGRAPHS[1]}\n\n`, streaming: true },
    { state: `${PARAGRAPHS[0]}\n\n${PARAGRAPHS[1]}\n\n${PARAGRAPHS[2]}`, streaming: true },
    { state: PARAGRAPHS.join("\n\n"), streaming: false },
  ];
  const FULL = PARAGRAPHS.join("\n\n");

  const samples: { height: number; stateIndex: number }[] = [];
  const visibilityFailures: string[] = [];
  const tailNewlineFailures: string[] = [];
  // 非空别名（收窄在闭包内不失效应——hoisted 函数体不走控制流分析）。
  const surface: HTMLElement = rootEl;

  function recordSample(stateIndex: number, state: string): void {
    // 已提交侧：committed .md 根内的 <p> 数 ×（行盒+段 margin）。
    const committedParagraphs = surface.querySelectorAll(".md:not(.md--stream-tail) p").length;
    const tailEl = surface.querySelector(".md--stream-tail");
    const tailText = tailEl?.textContent ?? "";
    let height = committedParagraphs * (LINE_PX + P_MARGIN_PX);
    height += tailLineBoxes(tailText, tailMode) * LINE_PX;
    samples.push({ height, stateIndex });
    // 无内容丢失：当前状态全部非空行（空白归一后）必须可见。
    const visible = norm(surface.textContent ?? "");
    for (const line of state.split("\n").map(norm).filter(Boolean)) {
      if (!visible.includes(line)) visibilityFailures.push(`step#${stateIndex}: "${line}" 不可见`);
    }
    // 尾部契约：非空白内容不得以换行结尾（trim 落地证据）。
    if (tailEl && tailText.trim() !== "" && tailText.endsWith("\n")) {
      tailNewlineFailures.push(`step#${stateIndex}: tail 以换行结尾`);
    }
  }

  for (let index = 0; index < EVOLUTION.length; index += 1) {
    const step = EVOLUTION[index]!;
    const text = step.state === null ? FULL : step.state;
    await act(async () => {
      root.render(<Markdown text={text} streaming={step.streaming} />);
    });
    // 240ms 等待窗（覆盖 50ms commit 间隔 + rAF），窗内每 60ms 采样一次：
    // chunk 态与 commit 后态都会被捕到——振荡恰恰发生在这对态的交替上。
    await act(async () => {
      const deadline = Date.now() + 240;
      while (Date.now() < deadline) {
        await sleep(60);
        recordSample(index, text);
      }
    });
  }
  await act(async () => { await sleep(120); });
  recordSample(EVOLUTION.length, FULL);

  const heights = samples.map((sample) => sample.height);
  const deltas: number[] = [];
  for (let i = 1; i < heights.length; i += 1) deltas.push(heights[i]! - heights[i - 1]!);
  const inFamily = (delta: number): boolean => Math.abs(Math.abs(delta) - LINE_PX) < FAMILY_TOLERANCE_PX;

  const negativeFamily = deltas.filter((delta) => inFamily(delta) && delta < 0);
  ok(negativeFamily.length === 0,
    `C1: 链上零 ±23px 族负向 delta（尾部行盒只随 commit 同拍等价转移,不单独消失）读数=${JSON.stringify(deltas.map((d) => Math.round(d * 100) / 100))} 负族=${JSON.stringify(negativeFamily.map((d) => Math.round(d * 100) / 100))}`);
  let pairedFlips = 0;
  for (let i = 0; i < deltas.length; i += 1) {
    if (!inFamily(deltas[i]!)) continue;
    for (let j = i + 1; j <= Math.min(i + 2, deltas.length - 1); j += 1) {
      if (inFamily(deltas[j]!) && Math.sign(deltas[i]!) !== Math.sign(deltas[j]!) && Math.abs(deltas[i]! + deltas[j]!) < 4) pairedFlips += 1;
    }
  }
  eq(pairedFlips, 0, "C2: bounce 时序链零成对翻转（±23px 进出对;tl1989 实锤形态 +23 后 218-232ms 内 −23）");

  eq(visibilityFailures.length, 0,
    `C3: 每采样点全部非空行可见（无内容丢失/闪失）${visibilityFailures.length > 0 ? `失败明细=${JSON.stringify(visibilityFailures.slice(0, 6))}` : ""}`);
  eq(tailNewlineFailures.length, 0,
    `C4: 非空白尾部从不以换行结尾（trim 落地）${tailNewlineFailures.length > 0 ? `失败明细=${JSON.stringify(tailNewlineFailures.slice(0, 6))}` : ""}`);

  // 终态：全量提交后尾部卸载、三段齐全（视觉不回退的终态锚）。
  ok(!rootEl.querySelector(".md--stream-tail"), "C5: the streaming tail unmounts after the stream completes");
  eq(rootEl.querySelectorAll(".md:not(.md--stream-tail) p").length, PARAGRAPHS.length, "C6: all three paragraphs present in the committed view");
  eq(norm(rootEl.textContent ?? ""), norm(FULL), "C7: the committed text equals the full streamed text");

  await act(async () => root.unmount());
}

await server.close();
dom.window.close();

process.stdout.write(`\n[tl2005] passed=${passed} failed=${failed}\n`);
if (failed > 0) process.exit(1);
