// Run: node scripts/tsx-test.mjs src/__tests__/tl2174-writer-position-integration.test.tsx
//
// tl2174 — writer 全链路集成：TranscriptViewportWriter（唯一生产滚动写入者）
// 接入 transcriptPositionTrace 后的观测面。纯旁路，零行为变更。
//
// 验收矩阵（对照任务书 tl2174 验收 1/2）：
//   H1 三场景打点且标识正确：贴底补偿（tail-follow 落新地板）/
//      hydrate restore（owner=restore 上拉，tl2017 winner=writer:restore
//      路径）/ 新消息锚定（高度增长后 tail 重钉）——各断言日志≥1 且 src 正确；
//   H2 用户主动滚动零日志（误报即红）：滚动条拖动（custom-scrollbar）、
//      点击锚点跳转（question-jump）、跳底按钮抑制窗、no-op 写、reject 写——
//      零 position 行，且写入结果与无 tracer 时逐字节一致（行为零变化对偶）。

import { JSDOM } from "jsdom";
import { TranscriptViewportWriter } from "../lib/transcriptViewportWriter";
import { createTranscriptPositionTracer } from "../lib/transcriptPositionTrace";
import type { TranscriptWriteRequest } from "../lib/transcriptKernel";

let passed = 0;
let failed = 0;
function ok(condition: unknown, label: string): void {
  if (condition) { process.stdout.write(`  PASS  ${label}\n`); passed += 1; }
  else { process.stdout.write(`  FAIL  ${label}\n`); failed += 1; process.exitCode = 1; }
}
function eq(actual: unknown, expected: unknown, label: string): void {
  const good = actual === expected;
  ok(good, good ? label : `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
globalThis.window = dom.window as unknown as Window & typeof globalThis;
globalThis.document = dom.window.document;
globalThis.HTMLElement = dom.window.HTMLElement;

type LogLine = { feature: string; message: string; detail: string };

type StubScroller = {
  el: HTMLElement;
  height: (value: number) => void;
  top: (value: number) => void;
};

function makeScroller(height: number, clientHeight: number): StubScroller {
  const el = document.createElement("div");
  let top = 0;
  let currentHeight = height;
  Object.defineProperty(el, "clientHeight", { configurable: true, value: clientHeight });
  Object.defineProperty(el, "scrollHeight", {
    configurable: true,
    get: () => currentHeight,
    set: (value: number) => { currentHeight = value; },
  });
  Object.defineProperty(el, "scrollTop", {
    configurable: true,
    get: () => top,
    set: (value: number) => { top = value; },
  });
  document.body.appendChild(el);
  return { el, height: (value: number) => { currentHeight = value; }, top: (value: number) => { top = value; } };
}

const timeBox = { time: 1_700_000_000_000 };
const lines: LogLine[] = [];
const positionTrace = createTranscriptPositionTracer({
  now: () => timeBox.time,
  reportLog: (feature, message, detail) => { lines.push({ feature, message, detail: detail ?? "" }); },
});
const writer = new TranscriptViewportWriter({
  positionTrace,
  now: () => timeBox.time,
  smoothFollow: () => false, // 关闭 smooth：走 instant 落点路径（默认装机形态之一）
});
const sc = makeScroller(5_000, 1_000);
writer.attach(sc.el, 1);

function request(overrides: Partial<TranscriptWriteRequest> = {}): TranscriptWriteRequest {
  return {
    session: "sess-tl2174",
    generation: 1,
    transactionId: 1,
    geometryRevision: 1,
    owner: "tail-follow",
    intent: "tail",
    offset: Number.POSITIVE_INFINITY,
    ...overrides,
  };
}

// ── H1 场景一：贴底补偿（tail-follow 从顶部落到地板） ───────────────────
{
  const result = writer.write(request({}));
  eq(result.accepted, true, "H1 贴底写入被接受（行为面）");
  eq(result.offset, 4_000, "H1 落点=地板 4000（行为面）");
  eq(lines.length, 1, "H1 贴底补偿落 1 条日志");
  ok(lines[0]!.detail.includes("src=writer.tail-follow"), "H1 标识=writer.tail-follow");
  ok(lines[0]!.detail.includes("top=0->4000"), "H1 前后 scrollTop=0->4000");
}

// ── H1 场景二：新消息锚定（高度增长 → tail 重钉新地板） ─────────────────
{
  timeBox.time += 1_100; // 出同源合并窗
  sc.height(5_600); // 新消息到达：内容增高
  const result = writer.write(request({ transactionId: 2 }));
  eq(result.offset, 4_600, "H1 新地板=4600（行为面）");
  eq(lines.length, 2, "H1 新消息锚定落新行");
  ok(lines[1]!.detail.includes("src=writer.tail-follow"), "H1 标识=writer.tail-follow");
  ok(lines[1]!.detail.includes("top=4000->4600"), "H1 位移=4000->4600");
}

// ── H1 场景三：hydrate restore / writer:restore（tl2017 winner 路径） ───
{
  timeBox.time += 1_100;
  const result = writer.write(request({ owner: "restore", intent: "reader", offset: 3_000, transactionId: 3 }));
  eq(result.accepted, true, "H1 restore 写入被接受（行为面）");
  eq(lines.length, 3, "H1 restore 位移落行");
  ok(lines[2]!.detail.includes("src=writer.restore"), "H1 标识=writer.restore（tl2017 winner=writer:restore 必覆盖）");
  ok(lines[2]!.detail.includes("owner=restore"), "H1 owner=restore 字段");
  ok(lines[2]!.detail.includes("intent=reader"), "H1 intent=reader 字段");
}

// ── H1 补充族：折叠展开回位 display-change ─────────────────────────────
{
  timeBox.time += 1_100;
  writer.write(request({ owner: "display-change", intent: "reader", offset: 3_200, transactionId: 4 }));
  eq(lines.length, 4, "H1 折叠回位落行");
  ok(lines[3]!.detail.includes("src=writer.display-change"), "H1 标识=writer.display-change");
}

// ── H2 用户主动滚动零日志（误报即红）+ 行为零变化 ───────────────────────
{
  const before = lines.length;
  const result = writer.write(request({ owner: "custom-scrollbar", intent: "reader", offset: 3_500, transactionId: 5 }));
  eq(result.accepted, true, "H2 滚动条写入照常接受（行为零变化）");
  eq(lines.length, before, "H2 滚动条拖动（custom-scrollbar）零日志");

  timeBox.time += 1_100;
  const before2 = lines.length;
  const jump = writer.write(request({ owner: "question-jump", intent: "reader", offset: 1_000, transactionId: 6 }));
  eq(jump.accepted, true, "H2 锚点跳转写入照常接受（行为零变化）");
  eq(lines.length, before2, "H2 点击锚点跳转（question-jump）零日志");
}

{
  const before = lines.length;
  positionTrace.noteUserInitiatedJump(); // 跳底按钮入口（hook scrollToBottom 同型）
  const result = writer.write(request({ transactionId: 7 })); // tail-follow 写
  eq(result.accepted, true, "H2 抑制窗内贴底写照常接受（行为零变化）");
  eq(lines.length, before, "H2 跳底按钮抑制窗零日志");
}

{
  timeBox.time += 1_100;
  const before = lines.length;
  const noOp = writer.write(request({ transactionId: 8 })); // 已在地板 → no-op
  eq(noOp.accepted, true, "H2 no-op 写照常接受（行为零变化）");
  eq(noOp.changed, false, "H2 no-op 写 changed=false（行为面）");
  eq(lines.length, before, "H2 无位移写（no-op）零日志");
}

{
  writer.freeze(true);
  const before = lines.length;
  const rejected = writer.write(request({ transactionId: 9 }));
  eq(rejected.accepted, false, "H2 reject 写被拒（行为面原语义）");
  eq(lines.length, before, "H2 reject 写零日志");
  writer.freeze(false);
}

// ── 零行为变更对偶：有/无 positionTrace 两 writer 结果逐字节一致 ────────
{
  const bare = new TranscriptViewportWriter({ now: () => timeBox.time, smoothFollow: () => false });
  const traced = new TranscriptViewportWriter({ positionTrace, now: () => timeBox.time, smoothFollow: () => false });
  const elA = makeScroller(5_000, 1_000);
  const elB = makeScroller(5_000, 1_000);
  bare.attach(elA.el, 3);
  traced.attach(elB.el, 3);
  const script: TranscriptWriteRequest[] = [
    request({ generation: 3, transactionId: 1, offset: Number.POSITIVE_INFINITY }),
    request({ generation: 3, transactionId: 2, owner: "restore", intent: "reader", offset: 2_500 }),
    request({ generation: 3, transactionId: 3, owner: "custom-scrollbar", intent: "reader", offset: 2_800 }),
    request({ generation: 3, transactionId: 4, offset: Number.POSITIVE_INFINITY }),
  ];
  elA.height(5_800);
  elB.height(5_800);
  let same = true;
  script.forEach((req, index) => {
    const a = bare.write(req);
    const b = traced.write(req);
    if (a.accepted !== b.accepted || a.offset !== b.offset || a.changed !== b.changed || a.reason !== b.reason) {
      same = false;
      process.stdout.write(`    step${index}: bare=${JSON.stringify(a)} traced=${JSON.stringify(b)}\n`);
    }
    if (elA.el.scrollTop !== elB.el.scrollTop) same = false;
  });
  ok(same, "对偶 有/无 positionTrace 写入结果与 scrollTop 逐字节一致（行为零变化）");
}

process.stdout.write(`\ntl2174-writer-position-integration: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
