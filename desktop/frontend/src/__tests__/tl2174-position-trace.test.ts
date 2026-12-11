// Run: node scripts/tsx-test.mjs src/__tests__/tl2174-position-trace.test.ts
//
// tl2174 — 会话视图非用户操作位置变动打点（纯观测、零行为变更）单测。
//
// 验收矩阵（对照任务书 tl2174 验收 1/2/4）：
//   A  判定口径·用户操作零日志（破坏即红对偶：误报即红）——
//      A1 滚动条拖动族（custom-scrollbar / selection-edge-scroll /
//         nested-scroll）零行；A2 点击锚点跳转（question-jump）零行；
//      A3 跳底按钮抑制窗内 tail-follow 写零行（userJumpSkip 计数挂下一条）。
//   B  程序性位移必打点且调用源标识正确（破坏即红对偶：漏打点红证）——
//      B1 贴底补偿 tail-follow；B2 hydrate restore / writer:restore
//      （tl2017 winner 路径）；B3 折叠展开回位 display-change；
//      B4 历史加载 history-prepend；B5 虚拟化调整 block-window-prepend；
//      B6 输入框回位 composer-resize。各断言行数≥1 且 src/owner 标识正确。
//   C  控量（验收 4）——C1 同源 1 秒合并为 1 条且下一条带 merged=N；
//      C2 分钟上限溢出记聚合、窗口滚动后先落 minute-cap aggregate 汇总行；
//      C3 无位移写（moved≤0.5px）零行。
//   D  日志格式可对照（验收 3 前提）——top=before->after / moved / sess /
//      gen / intent / t=<epoch ms> 字段齐备。

import {
  createTranscriptPositionTracer,
  type PositionWriteSample,
} from "../lib/transcriptPositionTrace";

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

type LogLine = { feature: string; message: string; detail: string; level: string };

function makeHarness(options?: { minuteCap?: number }) {
  let time = 1_700_000_000_000;
  const lines: LogLine[] = [];
  const tracer = createTranscriptPositionTracer({
    now: () => time,
    minuteCap: options?.minuteCap ?? 20,
    reportLog: (feature, message, detail, level) => {
      lines.push({ feature, message, detail: detail ?? "", level: level ?? "info" });
    },
  });
  return {
    tracer,
    lines,
    advance: (ms: number) => { time += ms; },
  };
}

function sample(overrides: Partial<PositionWriteSample> = {}): PositionWriteSample {
  return {
    source: "writer.tail-follow",
    owner: "tail-follow",
    session: "sess-A",
    generation: 1,
    intent: "tail",
    beforeTop: 500,
    afterTop: 700,
    scrollTop: 700,
    scrollHeight: 5_000,
    clientHeight: 1_000,
    smoothEnabled: false,
    smoothAnimating: false,
    smoothTarget: null,
    outcome: "accepted",
    ...overrides,
  };
}

// ── A 判定口径：用户主动滚动零日志（误报即红） ──────────────────────────
{
  const h = makeHarness();
  h.tracer.recordWrite(sample({ source: "writer.custom-scrollbar", owner: "custom-scrollbar", intent: "reader", beforeTop: 0, afterTop: 400 }));
  h.tracer.recordWrite(sample({ source: "writer.selection-edge-scroll", owner: "selection-edge-scroll", intent: "reader", beforeTop: 0, afterTop: 400 }));
  h.tracer.recordWrite(sample({ source: "writer.nested-scroll", owner: "nested-scroll", intent: "reader", beforeTop: 0, afterTop: 400 }));
  eq(h.lines.length, 0, "A1 滚动条拖动/选区/嵌套滚动（kernel user-controlled 族）零日志");

  h.tracer.recordWrite(sample({ source: "writer.question-jump", owner: "question-jump", intent: "reader", beforeTop: 0, afterTop: 1_200 }));
  eq(h.lines.length, 0, "A2 点击锚点跳转（question-jump）零日志");
}

{
  const h = makeHarness();
  h.tracer.noteUserInitiatedJump();
  h.tracer.recordWrite(sample({ beforeTop: 200, afterTop: 4_000 }));
  eq(h.lines.length, 0, "A3 跳底按钮抑制窗内 tail-follow 写零日志");
  h.advance(2_000);
  h.tracer.recordWrite(sample({ beforeTop: 4_000, afterTop: 4_100 }));
  eq(h.lines.length, 1, "A3 抑制窗外恢复打点");
  ok(h.lines[0]!.detail.includes("userJumpSkip=1"), "A3 抑制窗跳过计数挂到同源下一条");
}

// ── B 程序性位移必打点且调用源标识正确（漏打点红证） ────────────────────
{
  const h = makeHarness();
  h.tracer.recordWrite(sample({})); // 贴底补偿
  h.advance(1_100);
  h.tracer.recordWrite(sample({ source: "writer.restore", owner: "restore", intent: "reader", beforeTop: 700, afterTop: 100, scrollTop: 100 })); // hydrate restore
  h.advance(1_100);
  h.tracer.recordWrite(sample({ source: "writer.display-change", owner: "display-change", intent: "reader", beforeTop: 100, afterTop: 220 })); // 折叠回位
  h.advance(1_100);
  h.tracer.recordWrite(sample({ source: "writer.history-prepend", owner: "history-prepend", intent: "reader", beforeTop: 220, afterTop: 600 })); // 历史加载
  h.advance(1_100);
  h.tracer.recordWrite(sample({ source: "writer.block-window-prepend", owner: "block-window-prepend", intent: "tail", beforeTop: 600, afterTop: 900 })); // 虚拟化
  h.advance(1_100);
  h.tracer.recordWrite(sample({ source: "writer.composer-resize", owner: "composer-resize", intent: "reader", beforeTop: 900, afterTop: 950 })); // 输入框回位
  h.advance(1_100);
  h.tracer.recordWrite(sample({ source: "writer.restore", owner: "restore", intent: "reader", beforeTop: 950, afterTop: 800, scrollTop: 800 })); // writer:restore 复现

  eq(h.lines.length, 7, "B 六族程序性位移各自落行（7 次位移 7 条）");
  const sources = h.lines.map((line) => line.detail.match(/src=([\w.-]+)/)?.[1]);
  eq(sources[0], "writer.tail-follow", "B1 贴底补偿标识=writer.tail-follow");
  eq(sources[1], "writer.restore", "B2 hydrate restore 标识=writer.restore");
  eq(sources[2], "writer.display-change", "B3 折叠回位标识=writer.display-change");
  eq(sources[3], "writer.history-prepend", "B4 历史加载标识=writer.history-prepend");
  eq(sources[4], "writer.block-window-prepend", "B5 虚拟化调整标识=writer.block-window-prepend");
  eq(sources[5], "writer.composer-resize", "B6 输入框回位标识=writer.composer-resize");
  eq(sources[6], "writer.restore", "B2b writer:restore（tl2017 winner 路径）覆盖");
  eq(h.lines.every((line) => line.feature === "transcript-position"), true, "B 通道标签=transcript-position");
  eq(h.lines.every((line) => line.level === "info"), true, "B 打点级别=info");
}

{
  const h = makeHarness();
  h.tracer.recordWrite(sample({ beforeTop: 500, afterTop: 500.3 }));
  h.tracer.recordWrite(sample({ beforeTop: 500, afterTop: 499.8 }));
  eq(h.lines.length, 0, "C3 无实际位移写（moved≤0.5px）零日志");
}

// ── C 控量 ─────────────────────────────────────────────────────────────
{
  const h = makeHarness();
  h.tracer.recordWrite(sample({ beforeTop: 0, afterTop: 100 }));
  h.advance(200);
  h.tracer.recordWrite(sample({ beforeTop: 100, afterTop: 200 }));
  h.advance(200);
  h.tracer.recordWrite(sample({ beforeTop: 200, afterTop: 300 }));
  eq(h.lines.length, 1, "C1 同源 1 秒合并为 1 条");
  eq(h.tracer.peekCounters().mergedPendingTotal, 2, "C1 合并计数挂起=2");
  h.advance(900);
  h.tracer.recordWrite(sample({ beforeTop: 300, afterTop: 400 }));
  eq(h.lines.length, 2, "C1 合并窗外新写落新行");
  ok(h.lines[1]!.detail.includes("merged=2"), "C1 下一条携带 merged=2");
}

{
  const h = makeHarness({ minuteCap: 3 });
  for (const source of ["writer.tail-follow", "writer.restore", "writer.display-change"]) {
    h.tracer.recordWrite(sample({ source, owner: source.slice("writer.".length) as PositionWriteSample["owner"], beforeTop: 0, afterTop: 50 }));
  }
  h.tracer.recordWrite(sample({ source: "writer.composer-resize", owner: "composer-resize", beforeTop: 50, afterTop: 90 }));
  eq(h.lines.length, 3, "C2 分钟上限 3 条后溢出改记聚合");
  eq(h.tracer.peekCounters().minuteOverflowTotal, 1, "C2 溢出计数=1");
  h.advance(61_000);
  h.tracer.recordWrite(sample({ source: "writer.restore", owner: "restore", beforeTop: 90, afterTop: 130 }));
  const aggregate = h.lines.find((line) => line.message === "minute-cap aggregate");
  ok(aggregate !== undefined, "C2 窗口滚动后先落 minute-cap aggregate 汇总行");
  ok(aggregate?.detail.includes("writer.composer-resizex1") ?? false, "C2 汇总行携带按源计数 writer.composer-resizex1");
  eq(h.lines.length, 5, "C2 汇总行+新窗口正常行各 1");
  eq(h.tracer.peekCounters().minuteLogged, 1, "C2 新窗口计数重置");
}

// ── D 格式可对照 ───────────────────────────────────────────────────────
{
  const h = makeHarness();
  h.tracer.recordWrite(sample({ session: "sess-abc", generation: 7, beforeTop: 100, afterTop: 260.5, scrollHeight: 9_000, clientHeight: 800 }));
  const detail = h.lines[0]!.detail;
  ok(detail.includes("src=writer.tail-follow"), "D 源标识字段");
  ok(detail.includes("owner=tail-follow"), "D owner 字段");
  ok(detail.includes("sess=sess-abc"), "D 会话 tab 标识字段");
  ok(detail.includes("gen=7"), "D generation 字段");
  ok(detail.includes("intent=tail"), "D intent 字段");
  ok(detail.includes("top=100->260.5"), "D 前后 scrollTop 字段");
  ok(detail.includes("moved=160.5"), "D 位移量字段");
  ok(detail.includes("h=9000"), "D 内容高度字段");
  ok(detail.includes("ch=800"), "D 视口高度字段");
  ok(detail.includes("gap="), "D 贴底距离字段");
  ok(detail.includes(`t=${1_700_000_000_000}`), "D epoch 毫秒时间戳（与 desktop.log/现场截图对照）");
}

process.stdout.write(`\ntl2174-position-trace: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
