// turn-metrics.mjs 单测（node --test scripts/turn-metrics.test.mjs）。
// 覆盖：telemetry.json 主源解析（含 iostate 锁等待累计）、desktop.log 兜底
// 源解析（多行归并）、损坏行显式拒绝、--turn 过滤、无记录非零退出。
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execFileSync } from "node:child_process";
import { fileURLToPath } from "node:url";
import { fromTelemetry, fromLog } from "./turn-metrics.mjs";

const scriptPath = fileURLToPath(new URL("./turn-metrics.mjs", import.meta.url));

const TELEMETRY = {
  version: 3,
  readFiles: [],
  usage: {},
  turnTrace: {
    turns: [
      {
        turnId: "turn_m1",
        wireDeltas: 42,
        bridgeDeltas: 42,
        subDeltas: 42,
        commitDeltas: 40,
        flushCount: 12,
        fenceDrops: 1,
        replaySkips: 0,
        gapBuckets: [30, 8, 3, 1],
        wireBeginMs: 1793714400123,
        wireLastMs: 1793714408246,
      },
      { turnId: "turn_m2", commitDeltas: 2 },
    ],
    iostate: { canonicalTimeouts: 0, lockWaits: 3, lockWaitMaxMs: 850 },
  },
};

test("telemetry.json 主源：turn 计数与 iostate 锁等待读出", () => {
  const out = fromTelemetry("s.telemetry.json", TELEMETRY);
  assert.equal(out.turns.length, 2);
  const t1 = out.turns.find((t) => t.turnId === "turn_m1");
  assert.equal(t1.wireDeltas, 42);
  assert.equal(t1.bridgeDeltas, 42);
  assert.equal(t1.subDeltas, 42);
  assert.equal(t1.commitDeltas, 40);
  assert.equal(t1.flushCount, 12);
  assert.equal(t1.fenceDrops, 1);
  assert.deepEqual(t1.gapBuckets, [30, 8, 3, 1]);
  assert.equal(out.iostate.lockWaits, 3);
  assert.equal(out.iostate.lockWaitMaxMs, 850);
});

test("desktop.log 兜底源：turn-metrics 行解析与多行归并", () => {
  const log = [
    'time=2026-12-03T22:00:09.000+08:00 level=INFO msg="desktop: frontend turn" feature=turn-metrics detail="trace_id=turn_l1 tab=tab-1 sub_deltas=10 commit_deltas=9 flush_count=2 fence_drops=0 replay_skips=1"',
    'time=2026-12-03T22:01:09.000+08:00 level=INFO msg="desktop: frontend turn" feature=turn-metrics detail="trace_id=turn_l1 tab=tab-1 sub_deltas=5 commit_deltas=4 flush_count=1 fence_drops=2 replay_skips=0"',
    'time=2026-12-03T22:02:09.000+08:00 level=INFO msg="desktop: unrelated"',
  ].join("\n");
  const out = fromLog("desktop.log", log);
  assert.equal(out.turns.length, 1);
  assert.equal(out.turns[0].turnId, "turn_l1");
  assert.equal(out.turns[0].subDeltas, 15); // 两行归并
  assert.equal(out.turns[0].commitDeltas, 13);
  assert.equal(out.turns[0].fenceDrops, 2);
  assert.equal(out.turns[0].replaySkips, 1);
});

test("兜底源损坏行：缺 trace_id 显式抛错", () => {
  const log = 'time=2026-12-03T22:00:09.000+08:00 level=INFO msg="desktop: frontend turn" feature=turn-metrics detail="tab=tab-1 sub_deltas=3"';
  assert.throws(() => fromLog("desktop.log", log), /缺 trace_id/);
});

function runCli(argv, cwdFiles) {
  return execFileSync(process.execPath, [scriptPath, ...argv], { encoding: "utf8" });
}

test("CLI 端到端：telemetry 查询含 --turn 过滤", () => {
  const dir = mkdtempSync(join(tmpdir(), "turn-metrics-"));
  try {
    const f = join(dir, "s.telemetry.json");
    writeFileSync(f, JSON.stringify(TELEMETRY), "utf8");
    const stdout = runCli(["--telemetry", f, "--turn", "turn_m2"]);
    const parsed = JSON.parse(stdout);
    assert.equal(parsed[0].turns.length, 1);
    assert.equal(parsed[0].turns[0].turnId, "turn_m2");
    assert.equal(parsed[0].iostate.lockWaits, 3);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("CLI 端到端：无匹配记录 → 非零退出且提示明确", () => {
  const dir = mkdtempSync(join(tmpdir(), "turn-metrics-"));
  try {
    const f = join(dir, "s.telemetry.json");
    writeFileSync(f, JSON.stringify({ version: 3, readFiles: [] }), "utf8");
    assert.throws(
      () => execFileSync(process.execPath, [scriptPath, "--telemetry", f], { encoding: "utf8" }),
      (err) => err.status !== 0 && /没有.*turn 计数记录/.test(String(err)),
      "空记录必须显式非零退出",
    );
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
