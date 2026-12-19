// turn-trace.mjs tl1980 跨进程合并测试（node --test scripts/turn-trace-crossproc.test.mjs）。
// 覆盖：serve-send/serve-recv 枚举放行、多来源按 trace_id 归并、跨源逐值
// 全同去重、link 行解析与双向匹配、CLI --serve-log 端到端。
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, mkdirSync, writeFileSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { collectTraces, extractLinkLine, extractSpanLine, pairSpans, toChromeTrace, tokenizeSlogLine } from "./turn-trace.mjs";

const scriptPath = fileURLToPath(new URL("./turn-trace.mjs", import.meta.url));

// serve 侧 serve-recv 对（Go 行形态，internal/serve reqTraceMiddleware 产出）。
const RECV_BEGIN = 'time=2026-12-19T10:00:00.000+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-recv phase=begin dur_ms=0 deltas=0';
const RECV_END = 'time=2026-12-19T10:00:00.090+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-recv phase=end dur_ms=88 deltas=0 status=ok';
// desktop 侧 serve-send 对（desktop/internal/desktop/remote 出站）。
const SEND_BEGIN = 'time=2026-12-19T10:00:00.005+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-send phase=begin dur_ms=0 deltas=0';
const SEND_END = 'time=2026-12-19T10:00:00.095+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=req_0123456789abcdef span=serve-send phase=end dur_ms=90 deltas=0 status=ok';
// 子代理关联行（internal/agent task.go 派发点）。
const LINK_LINE = 'time=2026-12-19T10:00:00.010+08:00 level=INFO msg="desktop: turn trace link" feature=turn-trace trace_id=sub_ref_1 relation=subagent parent=agent_parent';
// 一期既有五环节行（本地回合，desktop.log + serve.log 双源场景）。
const WIRE_BEGIN = 'time=2026-12-19T10:00:00.100+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_r1 span=wire-arrive phase=begin dur_ms=0 deltas=0';
const WIRE_END = 'time=2026-12-19T10:00:02.000+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_r1 span=wire-arrive phase=end dur_ms=1900 deltas=42';
const BRIDGE_BEGIN = 'time=2026-12-19T10:00:00.110+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_r1 span=bridge-enqueue phase=begin dur_ms=0 deltas=0';
const BRIDGE_END = 'time=2026-12-19T10:00:02.010+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_r1 span=bridge-enqueue phase=end dur_ms=1900 deltas=42';

function mkDirs() {
  const root = mkdtempSync(join(tmpdir(), "turn-trace-xp-"));
  const desktopDir = join(root, "desktop");
  const serveDir = join(root, "serve");
  mkdirSync(desktopDir, { recursive: true });
  mkdirSync(serveDir, { recursive: true });
  return { root, desktopDir, serveDir };
}

test("extractSpanLine 放行传输 span、拒绝未知名", () => {
  const ok = extractSpanLine(tokenizeSlogLine(RECV_END), "t:1");
  assert.equal(ok.corrupt, undefined);
  assert.equal(ok.span, "serve-recv");
  assert.equal(ok.status, "ok");
  const bad = extractSpanLine(tokenizeSlogLine(RECV_END.replace("span=serve-recv", "span=http-hop")), "t:2");
  assert.match(bad.corrupt, /span 名不在枚举内/);
});

test("extractLinkLine 解析关联行、缺字段判损坏", () => {
  const link = extractLinkLine(tokenizeSlogLine(LINK_LINE), "t:1");
  assert.equal(link.trace_id, "sub_ref_1");
  assert.equal(link.relation, "subagent");
  assert.equal(link.parent, "agent_parent");
  const bad = extractLinkLine(tokenizeSlogLine(LINK_LINE.replace("relation=subagent", "")), "t:2");
  assert.match(bad.corrupt, /relation/);
  assert.equal(extractLinkLine(tokenizeSlogLine(GO_LINE_PLAIN), "t:3"), null);
});

const GO_LINE_PLAIN = 'time=2026-12-19T10:00:00.000+08:00 level=INFO msg="desktop: turn trace span" feature=turn-trace trace_id=turn_x span=wire-arrive phase=begin dur_ms=0 deltas=0';

test("collectTraces 跨源归并同 trace_id 且去重全同行", () => {
  const { desktopDir, serveDir } = mkDirs();
  writeFileSync(join(desktopDir, "desktop.log"), [BRIDGE_BEGIN, BRIDGE_END].join("\n") + "\n", "utf8");
  // serve.log 同时含 wire-arrive 与一份重复的 bridge 行（逐值全同 → 去重）
  writeFileSync(join(serveDir, "serve.log"), [WIRE_BEGIN, WIRE_END, BRIDGE_BEGIN, BRIDGE_END].join("\n") + "\n", "utf8");
  const { records, links } = collectTraces([join(desktopDir, "desktop.log"), join(serveDir, "serve.log")], "turn_r1");
  const bridge = records.filter((r) => r.span === "bridge-enqueue");
  assert.equal(bridge.length, 2, "跨源重复行必须去重（2 行=begin+end）");
  const wire = records.filter((r) => r.span === "wire-arrive");
  assert.equal(wire.length, 2);
  const spans = pairSpans(records);
  assert.equal(spans.length, 2);
  assert.deepEqual(links, []);
});

test("collectTraces link 双向匹配（trace_id 或 parent）", () => {
  const { desktopDir } = mkDirs();
  writeFileSync(join(desktopDir, "desktop.log"), LINK_LINE, "utf8");
  const asChild = collectTraces([join(desktopDir, "desktop.log")], "sub_ref_1");
  assert.equal(asChild.links.length, 1);
  const asParent = collectTraces([join(desktopDir, "desktop.log")], "agent_parent");
  assert.equal(asParent.links.length, 1);
  const asOther = collectTraces([join(desktopDir, "desktop.log")], "turn_other");
  assert.equal(asOther.links.length, 0);
});

test("toChromeTrace 传输 span 落 hop 槽位且 links 进 otherData", () => {
  const records = [extractSpanLine(tokenizeSlogLine(SEND_BEGIN), "a"), extractSpanLine(tokenizeSlogLine(SEND_END), "b")];
  const spans = pairSpans(records);
  const trace = toChromeTrace(spans, "req_0123456789abcdef", [{ trace_id: "sub_ref_1", relation: "subagent", parent: "agent_parent" }]);
  assert.equal(trace.traceEvents[0].tid, 5); // STAGES.length + 0
  assert.equal(trace.traceEvents[0].cat, "cross-process");
  assert.equal(trace.otherData.links.length, 1);
});

test("CLI 端到端：--serve-log 合并双源，req 瀑布含 send+recv", () => {
  const { root, desktopDir, serveDir } = mkDirs();
  writeFileSync(join(desktopDir, "desktop.log"), [SEND_BEGIN, SEND_END].join("\n") + "\n", "utf8");
  writeFileSync(join(serveDir, "serve.log"), [RECV_BEGIN, RECV_END].join("\n") + "\n", "utf8");
  const out = join(root, "out.json");
  try {
    const stdout = execFileSync(
      process.execPath,
      [scriptPath, "--turn", "req_0123456789abcdef", "--log", desktopDir, "--serve-log", serveDir, "--out", out],
      { encoding: "utf8" },
    );
    assert.match(stdout, /wrote 2 spans/);
    const parsed = JSON.parse(readFileSync(out, "utf8"));
    const names = parsed.traceEvents.map((e) => e.name).sort();
    assert.deepEqual(names, ["serve-recv", "serve-send"]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI 端到端：本地回合 + serve.log 双源五环节合并", () => {
  const { root, desktopDir, serveDir } = mkDirs();
  writeFileSync(join(desktopDir, "desktop.log"), [BRIDGE_BEGIN, BRIDGE_END].join("\n") + "\n", "utf8");
  writeFileSync(join(serveDir, "serve.log"), [WIRE_BEGIN, WIRE_END].join("\n") + "\n", "utf8");
  const out = join(root, "out.json");
  try {
    const stdout = execFileSync(
      process.execPath,
      [scriptPath, "--turn", "turn_r1", "--log", desktopDir, "--serve-log", serveDir, "--out", out],
      { encoding: "utf8" },
    );
    assert.match(stdout, /wrote 2 spans/);
    const parsed = JSON.parse(readFileSync(out, "utf8"));
    // tid 固定槽位：wire-arrive=0，bridge-enqueue=1
    const byTid = Object.fromEntries(parsed.traceEvents.map((e) => [e.tid, e.name]));
    assert.equal(byTid[0], "wire-arrive");
    assert.equal(byTid[1], "bridge-enqueue");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
