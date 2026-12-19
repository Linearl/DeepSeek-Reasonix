// observe-panel.mjs 单测（node --test scripts/observe-panel.test.mjs）。
// 覆盖：趋势区块/回合表与 turn-metrics 同源对账/跨进程瀑布/关联树/渲染侧
// 脱敏破坏即红（token 样本不出 HTML）/自包含（零外链零脚本）/CLI 空数据
// 退出码 6。
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, mkdirSync, writeFileSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { fromTelemetry } from "./turn-metrics.mjs";
import { buildReport } from "./metrics-trend.mjs";
import { collectTraces, pairSpans } from "./turn-trace.mjs";
import { esc, redactHtml, renderPanel } from "./observe-panel.mjs";

const scriptPath = fileURLToPath(new URL("./observe-panel.mjs", import.meta.url));

const DAY1 = new Date(2026, 11, 18, 22, 0, 0).getTime();
const DAY2 = new Date(2026, 11, 19, 8, 0, 0).getTime();
const trendRow = (boot, ts, over = {}) => ({ ts, boot, ver: "v-test", turns: 0, wire: 0, bridge: 0, sub: 0, commit: 0, flush: 0, fenceDrops: 0, replaySkips: 0, gapLt50: 0, gapLt200: 0, gapLt1000: 0, gapGe1000: 0, lockWaits: 0, hydrateCount: 0, ...over });

const TELEMETRY = {
  version: 3,
  turnTrace: {
    turns: [
      { turnId: "turn_a", wireDeltas: 42, bridgeDeltas: 40, gapBuckets: [30, 8, 3, 1], subDeltas: 42, commitDeltas: 40, flushCount: 12, fenceDrops: 1, replaySkips: 0 },
      { turnId: "turn_b", wireDeltas: 10, bridgeDeltas: 9, subDeltas: 10, commitDeltas: 9, flushCount: 5 },
    ],
    iostate: { lockWaits: 3, lockWaitMaxMs: 850 },
  },
};

const DESKTOP_LINES = [
  'time=2026-12-19T10:00:00.005+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-send phase=begin dur_ms=0 deltas=0',
  'time=2026-12-19T10:00:00.095+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-send phase=end dur_ms=90 deltas=0 status=ok',
  'time=2026-12-19T10:00:00.110+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_a span=bridge-enqueue phase=begin dur_ms=0 deltas=0',
  'time=2026-12-19T10:00:02.010+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_a span=bridge-enqueue phase=end dur_ms=1900 deltas=42',
  'time=2026-12-19T10:00:01.000+08:00 level=INFO msg="desktop: turn trace link" feature=turn-trace trace_id=sub_ref_1 relation=subagent parent=agent_parent',
];
const SERVE_LINES = [
  'time=2026-12-19T10:00:00.000+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-recv phase=begin dur_ms=0 deltas=0',
  'time=2026-12-19T10:00:00.090+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-recv phase=end dur_ms=88 deltas=0 status=ok',
  'time=2026-12-19T10:00:00.100+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_a span=wire-arrive phase=begin dur_ms=0 deltas=0',
  'time=2026-12-19T10:00:02.000+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_a span=wire-arrive phase=end dur_ms=1900 deltas=42',
];

function mkTree() {
  const root = mkdtempSync(join(tmpdir(), "observe-panel-"));
  mkdirSync(join(root, "logs", "desktop"), { recursive: true });
  mkdirSync(join(root, "logs", "serve-proj"), { recursive: true });
  mkdirSync(join(root, "logs", "metrics"), { recursive: true });
  writeFileSync(join(root, "logs", "metrics", "trend.jsonl"), [
    trendRow(100, DAY1, { turns: 2, fenceDrops: 1 }),
    trendRow(100, DAY2, { turns: 6, fenceDrops: 1 }),
    trendRow(100, DAY2 + 60000, { turns: 7, fenceDrops: 4, lockWaits: 3, hydrateCount: 2 }),
  ].map((r) => JSON.stringify(r)).join("\n") + "\n", "utf8");
  writeFileSync(join(root, "logs", "desktop", "desktop.log"), DESKTOP_LINES.join("\n") + "\n", "utf8");
  writeFileSync(join(root, "logs", "serve-proj", "serve.log"), SERVE_LINES.join("\n") + "\n", "utf8");
  writeFileSync(join(root, "s.telemetry.json"), JSON.stringify(TELEMETRY), "utf8");
  return root;
}

test("redactHtml 替换凭据与用户路径", () => {
  const out = redactHtml("key=sk-proj-abcdefghijklmnopqrstuvwxyz123456 at C:\\Users\\yinji\\x");
  assert.ok(!out.includes("sk-proj-abcdefghijklmnopqrstuvwxyz123456"));
  assert.ok(out.includes("sk-[redacted]"));
  assert.ok(out.includes("C:\\Users\\<user>"));
  assert.ok(!out.includes("yinji"));
});

test("renderPanel 趋势区块：按天表/突增/sparkline/boot", () => {
  const report = buildReport([
    trendRow(100, DAY1, { turns: 2, fenceDrops: 1 }),
    trendRow(100, DAY2, { turns: 6, fenceDrops: 1 }),
    trendRow(100, DAY2 + 60000, { turns: 7, fenceDrops: 4 }),
  ], {});
  const html = renderPanel({ report, turns: [], turnSources: new Map(), traces: null, links: [], turnId: null });
  assert.ok(html.includes("2026-12-18"));
  assert.ok(html.includes("2026-12-19"));
  assert.ok(html.includes('class="spike"')); // fenceDrops 当日 4 ≥ 3×中位
  assert.ok(html.includes("<svg")); // sparkline
  assert.ok(html.includes("100@v-test")); // boot 分段行
});

test("renderPanel 回合表与 turn-metrics 同源对账", () => {
  const src = fromTelemetry("s.telemetry.json", TELEMETRY);
  const turns = src.turns;
  const html = renderPanel({ report: null, turns, turnSources: new Map(turns.map((t) => [t, "telemetry"])), traces: null, links: [], turnId: null });
  // 对账：面板行值必须与 turn-metrics CLI 解析值逐项一致
  const a = turns[0];
  assert.ok(html.includes(`<td>${a.wireDeltas}</td><td>${a.bridgeDeltas}</td><td>${a.subDeltas}</td><td>${a.commitDeltas}</td><td>${a.flushCount}</td><td>${a.fenceDrops}</td><td>${a.replaySkips}</td>`));
  assert.ok(html.includes("turn_a"));
});

test("renderPanel 跨进程瀑布与关联边", () => {
  const root = mkTree();
  const desktopLog = join(root, "logs", "desktop", "desktop.log");
  const serveLog = join(root, "logs", "serve-proj", "serve.log");
  // 复用 turn-trace 导出走同一合并路径（面板与脚本同源）
  const collected = collectTraces([desktopLog, serveLog], "req_0123456789abcdef");
  const spans = pairSpans(collected.records);
  const html = renderPanel({ report: null, turns: [], turnSources: new Map(), traces: { spans, links: collected.links }, links: collected.links, turnId: "req_0123456789abcdef" });
  assert.ok(html.includes("serve-send"));
  assert.ok(html.includes("serve-recv"));
  assert.ok(html.includes('wfbar hop')); // 传输 span 高亮
  // 该 req trace 无关联边（link 的 trace_id/parent 都不是 req id）——瀑布
  // 关联边区块不渲染属正确行为；关联树见独立用例。
  rmSync(root, { recursive: true, force: true });
});

test("renderPanel 关联树列出 link 行", () => {
  const html = renderPanel({
    report: null, turns: [], turnSources: new Map(), traces: null,
    links: [{ trace_id: "sub_ref_1", relation: "subagent", parent: "agent_parent", tsMs: DAY1, source: "x" }],
    turnId: null,
  });
  assert.ok(html.includes("agent_parent"));
  assert.ok(html.includes("sub_ref_1"));
  assert.ok(html.includes("subagent"));
});

test("renderPanel 脱敏破坏即红：token 形态 trace_id 不出 HTML", () => {
  // 边界语义与 Go obsredact 同镜像：\b 在词中不命中，串首/分隔符后的
  // sk- 形态命中——破坏即红样本用串首形态（被污染字段的现实形态）。
  const leaked = "sk-proj-abcdefghijklmnopqrstuvwxyz123456";
  const html = renderPanel({
    report: null,
    turns: [{ turnId: leaked, wireDeltas: 1 }],
    turnSources: new Map(),
    traces: null, links: [],
    turnId: leaked,
  });
  assert.ok(!html.includes(leaked), "裸 token 样本泄漏进面板出口");
  assert.ok(html.includes("sk-[redacted]"));
});

test("HTML 自包含：零外链零脚本", () => {
  const html = renderPanel({ report: null, turns: [], turnSources: new Map(), traces: null, links: [], turnId: null });
  assert.ok(!html.includes("<script"));
  assert.ok(!html.includes("http://"));
  assert.ok(!html.includes("https://"));
  assert.ok(!html.includes("<link "));
});

test("CLI 端到端：生成面板含四区块", () => {
  const root = mkTree();
  const out = join(root, "panel.html");
  try {
    const stdout = execFileSync(process.execPath, [
      scriptPath,
      "--metrics", join(root, "logs", "metrics", "trend.jsonl"),
      "--telemetry", join(root, "s.telemetry.json"),
      "--log", join(root, "logs", "desktop"),
      "--serve-log", join(root, "logs", "serve-proj"),
      "--turn", "req_0123456789abcdef",
      "--out", out,
    ], { encoding: "utf8" });
    assert.match(stdout, /wrote .*panel\.html/);
    const html = readFileSync(out, "utf8");
    assert.ok(html.includes("metrics 趋势"));
    assert.ok(html.includes("回合计数"));
    assert.ok(html.includes("trace 瀑布"));
    assert.ok(html.includes("关联树"));
    assert.ok(html.includes("serve-recv"));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI 全空数据退出码 6", () => {
  const root = mkdtempSync(join(tmpdir(), "observe-panel-empty-"));
  // 有数据源（空 trend 文件）但零数据 → 显式空 6；完全无数据源是另一条
  // 参数校验路径（exit 2）。
  writeFileSync(join(root, "trend.jsonl"), "", "utf8");
  try {
    assert.throws(
      () => execFileSync(process.execPath, [scriptPath, "--metrics", join(root, "trend.jsonl"), "--out", join(root, "p.html")], { stdio: "pipe" }),
      (err) => err.status === 6,
    );
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("esc 转义 HTML 特殊字符", () => {
  assert.equal(esc(`<a href="x">&`), "&lt;a href=&quot;x&quot;&gt;&amp;");
});
