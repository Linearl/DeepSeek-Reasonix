import assert from "node:assert/strict";
import { test } from "node:test";
import { setImmediate as nextTurn } from "node:timers/promises";
import { createSchedule, runSchedule } from "./ci-test-scheduler.mjs";
import { buildReportPayload } from "./runtime-test-baseline.mjs";

// Acceptance matrix (no subprocesses):
// - CI/filter keep the rolling pool and serial tail. Targeted runs are opt-in
//   parallel, at most two reviewed pure suites, with every other suite alone.
// - Drain active workers before retry, retry normal nonzero exits once, and retain both
//   attempts. A recovered retry, known debt and a new failure differ.
// - Fail-fast, keep-going, interruption and executor errors must never turn
//   missing work into a pass. Only genuinely run suites can recover baseline.
// - A process that never started is not a run. Abnormal termination on either
//   attempt blocks outside the baseline and cannot trigger another attempt.
const bytes = "src/__tests__/format-bytes.test.ts";
const parse = "src/__tests__/completion-report-parse.test.ts";
const benchmark = "src/__tests__/history-performance-benchmark.tsx";
const timing = "src/__tests__/timer-deadline.test.ts";
const other = "src/__tests__/other.test.ts";
const targeted = ["affected", "exact"];

function schedule(keys, mode = "all", configured) {
  const plan = keys.map(key => ({ key, args: ["tsx", key], serial: key === benchmark }));
  return createSchedule(plan, { mode, reasons: ["fixture"] }, configured);
}

function outcome(code, durationMs = 1) {
  return { result: { code, signal: null }, durationMs };
}

// Record actual overlap, not just the requested concurrency or queue labels.
function fakeExecutor(execute = () => outcome(0)) {
  const active = new Set();
  const starts = [];
  async function runOnce(entry, attempt) {
    const { key } = entry;
    starts.push({ key, attempt, peers: [...active] });
    assert.ok(!active.has(key), "a suite cannot overlap itself");
    active.add(key);
    try {
      await nextTurn();
      return await execute(entry, attempt);
    } finally {
      active.delete(key);
    }
  }
  return { runOnce, starts, active };
}

test("reject zero matches and invalid CI concurrency before dispatch", () => {
  assert.throws(() => schedule([], "filter"), /no .*match/i);
  for (const keys of [[], [bytes, parse]]) {
    assert.throws(() => schedule(keys, "review-required"), /review-required.*--suite/);
  }
  assert.throws(() => schedule([bytes, parse], "unknown"), /unknown/);
  for (const value of ["", "0", "-1", "1.5", "bad", "5"]) {
    assert.throws(() => schedule([bytes], "all", value), /concurrency/);
  }
  assert.throws(() => schedule([bytes], "exact", "bad"), /concurrency/);
});

test("all and filter keep CI defaults, fill available slots and run serial entries last", async () => {
  for (const mode of ["all", "filter"]) {
    const plan = schedule([benchmark, other, timing, bytes], mode);
    assert.equal(plan.concurrency, 2);
    assert.equal(schedule([bytes], mode, "4").concurrency, 4);
    const fake = fakeExecutor(async ({ key }) => {
      if (key === other) await nextTurn();
      return outcome(0);
    });
    const { report } = await runSchedule(plan, fake);
    assert.deepEqual(report.ranKeys, [other, timing, bytes, benchmark]);
    assert.deepEqual(fake.starts.map(s => s.peers), [[], [other], [other], []]);
  }
});

test("affected and exact default to one, and cap explicit concurrency at two", async () => {
  const keys = [other, bytes, timing, parse, benchmark, "src/components/format-bytes.test.ts"];
  for (const mode of targeted) {
    for (const value of [undefined, "1", "2", "4"]) {
      const parallel = Number(value) >= 2;
      const plan = schedule(keys, mode, value);
      assert.equal(plan.concurrency, parallel ? 2 : 1);
      const fake = fakeExecutor();
      const { report } = await runSchedule(plan, fake);
      assert.deepEqual(report.scope, { mode, reasons: ["fixture"] });
      assert.deepEqual(report.plannedKeys, keys);
      assert.deepEqual([...report.ranKeys].sort(), [...keys].sort());
      assert.deepEqual(report.notRunKeys, []);
      assert.deepEqual(fake.starts.filter(s => s.peers.length), parallel
        ? [{ key: parse, attempt: 1, peers: [bytes] }] : []);
    }
  }
});

test("an explicit serial marker overrides the targeted allowlist", async () => {
  const plan = createSchedule([{ key: bytes, serial: true }, { key: parse }], { mode: "exact" }, "2");
  const fake = fakeExecutor();
  await runSchedule(plan, fake);
  assert.deepEqual(fake.starts.map(s => s.peers), [[], []]);
});

test("drain the slow peer, retry alone with identical entry, then resume the pool", async () => {
  let original;
  const fake = fakeExecutor(async (entry, attempt) => {
    if (entry.key === other) await nextTurn();
    if (entry.key === bytes) {
      if (attempt === 1) {
        original = entry;
        return outcome(1, 13);
      }
      assert.equal(entry, original);
      return outcome(0, 21);
    }
    return outcome(0);
  });
  const { report, classification } = await runSchedule(schedule([bytes, other, parse]), fake);
  assert.deepEqual(fake.starts, [
    { key: bytes, attempt: 1, peers: [] },
    { key: other, attempt: 1, peers: [bytes] },
    { key: bytes, attempt: 2, peers: [] },
    { key: parse, attempt: 1, peers: [] },
  ]);
  assert.deepEqual(report.envFlaky, [bytes]);
  assert.deepEqual(report.retriedKeys, [bytes]);
  assert.deepEqual(report.attempts.filter(a => a.key === bytes).map(a => [a.attempt, a.code, a.durationMs]),
    [[1, 1, 13], [2, 0, 21]]);
  assert.equal(classification.blocked, false);
  assert.equal(classification.ranCount, 3);
});

test("two simultaneous reds each get one exclusive retry even when the first blocks", async () => {
  const fake = fakeExecutor(() => outcome(1));
  const { report, classification } = await runSchedule(schedule([bytes, parse, other], "affected", "2"), fake);
  assert.deepEqual(fake.starts.map(s => s.peers), [[], [bytes], [], []]);
  assert.deepEqual([...report.retriedKeys].sort(), [parse, bytes]);
  assert.equal(classification.unregistered.length, 2);
  assert.equal(classification.blocked, true);
  assert.deepEqual(report.notRunKeys, [other]);
});

test("keep-going resumes after a confirmed failure without clearing the failure", async () => {
  const fake = fakeExecutor(({ key }) => outcome(key === bytes ? 1 : 0));
  const events = [];
  const { report, classification } = await runSchedule(schedule([bytes, other], "exact"), {
    ...fake, keepGoing: true, onEvent: status => events.push(status),
  });
  assert.deepEqual(events, ["REVERIFY", "UNREGISTERED_FAIL", "PASS"]);
  assert.deepEqual(report.ranKeys, [bytes, other]);
  assert.deepEqual(report.notRunKeys, []);
  assert.equal(classification.blocked, true);
});

test("a lost queue entry blocks even if every dispatched command passed", async () => {
  const plan = schedule([bytes, other], "exact");
  // Simulate an accidental omission between selection and execution.
  const { report, classification } = await runSchedule({ ...plan, serial: plan.serial.slice(0, 1) }, {
    ...fakeExecutor(), baseline: { keys: new Set([other]) },
  });
  assert.deepEqual(report.ranKeys, [bytes]);
  assert.deepEqual(report.notRunKeys, [other]);
  assert.deepEqual(classification.recovered, []);
  assert.equal(classification.blocked, true);
});

test("known debt continues, new red stops unless keep-going, missing suites never recover", async () => {
  const keys = [other, timing, bytes, benchmark];
  const baseline = { keys: new Set([other, bytes]) };
  for (const keepGoing of [false, true]) {
    const fake = fakeExecutor(({ key }) => outcome(key === other || key === timing ? 1 : 0));
    const { report, classification } = await runSchedule(schedule(keys, "exact"), {
      ...fake, baseline, keepGoing, reverify: false,
    });
    const json = buildReportPayload("run-ci-tests", classification, report);
    assert.equal(json.summary.blocked, true);
    assert.deepEqual(json.registered.map(item => item.key), [other]);
    assert.deepEqual(json.unregistered.map(item => item.key), [timing]);
    assert.deepEqual(json.recovered, keepGoing ? [bytes] : []);
    assert.deepEqual(json.plannedKeys, keys);
    assert.deepEqual(json.ranKeys, keepGoing ? keys : [other, timing]);
    assert.deepEqual(json.notRunKeys, keepGoing ? [] : [bytes, benchmark]);
    assert.deepEqual(json.retriedKeys, []);
    assert.equal(json.attempts.length, json.ranKeys.length);
  }
});

test("registered failures alone do not block, including a serial retry", async () => {
  const fake = fakeExecutor(({ key }) => outcome(key === bytes ? 1 : 0));
  const { classification, report } = await runSchedule(schedule([bytes, other], "exact"), {
    ...fake, baseline: { keys: new Set([bytes]) },
  });
  assert.equal(classification.blocked, false);
  assert.equal(report.exitCode, 0);
  assert.deepEqual(report.infrastructureFailures, []);
  assert.deepEqual(report.ranKeys, [bytes, other]);
  assert.deepEqual(report.retriedKeys, [bytes]);
  assert.deepEqual(report.envFlaky, []);
});

function assertInfrastructureFailure(json, kind, attempt = 1) {
  assert.equal(json.summary.blocked, true);
  assert.equal(json.exitCode, 1);
  assert.deepEqual(json.registered, []);
  assert.deepEqual(json.unregistered, []);
  assert.deepEqual(json.recovered, []);
  assert.deepEqual(json.envFlaky, []);
  assert.ok(!json.passed.includes(bytes));
  assert.ok(!json.completedKeys.includes(bytes));
  assert.deepEqual(json.infrastructureFailures.map(a => [a.key, a.attempt, a.outcome]), [[bytes, attempt, kind]]);
}

test("spawn failures block even registered suites, without counting a run or retry", async () => {
  const error = Object.assign(new Error("spawn failed"), { code: "ENOENT" });
  for (const result of [{ error }, { started: false, error, code: -4058 }, { error, code: null }]) {
    const fake = fakeExecutor(() => ({ result, durationMs: 3 }));
    const events = [];
    const { classification, report } = await runSchedule(schedule([bytes, other], "exact"), {
      ...fake, baseline: { keys: new Set([bytes, other]) }, onEvent: status => events.push(status),
    });
    const json = buildReportPayload("run-ci-tests", classification, report);
    assertInfrastructureFailure(json, "spawn-error");
    assert.deepEqual(events, ["INFRA_FAIL"]);
    assert.equal(fake.starts.length, 1);
    assert.equal(json.summary.ran, 0);
    assert.deepEqual(json.ranKeys, []);
    assert.deepEqual(json.notRunKeys, [bytes, other]);
    assert.deepEqual(json.retriedKeys, []);
    assert.equal(json.attempts[0].started, false);
    assert.equal(json.attempts[0].errorCode, "ENOENT");
    assert.equal(json.attempts[0].error, "spawn failed");
  }
});

test("timeouts, signals, missing exit codes and post-spawn errors never enter baseline or retry", async () => {
  const timeout = Object.assign(new Error("deadline"), { code: "ETIMEDOUT" });
  for (const [kind, result] of [
    ["timeout", { code: null, signal: "SIGTERM", timedOut: true }],
    ["timeout", { code: 1, timedOut: true }],
    ["timeout", { code: null, error: timeout }],
    ["signal", { code: null, signal: "SIGKILL" }],
    ["signal", { code: 0, signal: "SIGTERM" }],
    ["no-exit-code", { code: null }],
    ["process-error", { code: 0, error: new Error("child failed") }],
  ]) {
    const fake = fakeExecutor(() => ({ result: { started: true, ...result }, durationMs: 9 }));
    const { report, classification } = await runSchedule(schedule([bytes], "affected"), {
      ...fake, baseline: { keys: new Set([bytes]) },
    });
    const json = buildReportPayload("run-ci-tests", classification, report);
    assertInfrastructureFailure(json, kind);
    assert.equal(fake.starts.length, 1);
    assert.deepEqual(json.ranKeys, [bytes]);
    assert.equal(json.summary.ran, 1);
    assert.deepEqual(json.notRunKeys, []);
    assert.deepEqual(json.retriedKeys, []);
    assert.equal(json.attempts[0].signal, result.signal ?? null);
  }
});

test("keep-going runs the next command after a failed spawn, preserving the block", async () => {
  const fake = fakeExecutor(({ key }) => key === bytes
    ? { result: { error: new Error("cannot start") }, durationMs: 2 } : outcome(0));
  const { report, classification } = await runSchedule(schedule([bytes, other], "exact"), {
    ...fake, keepGoing: true, reverify: false,
  });
  const json = buildReportPayload("run-ci-tests", classification, report);
  assertInfrastructureFailure(json, "spawn-error");
  assert.deepEqual(json.ranKeys, [other]);
  assert.deepEqual(json.completedKeys, [other]);
  assert.deepEqual(json.notRunKeys, [bytes]);
  assert.deepEqual(json.passed, [other]);
});

test("only the ordinary exit in a mixed batch can retry and count as registered", async () => {
  const fake = fakeExecutor(({ key }) => key === bytes
    ? { result: { started: true, code: null, signal: "SIGKILL" }, durationMs: 7 } : outcome(2));
  const { report, classification } = await runSchedule(schedule([bytes, parse, other], "affected", "2"), {
    ...fake, baseline: { keys: new Set([bytes, parse, other]) },
  });
  const json = buildReportPayload("run-ci-tests", classification, report);
  assert.equal(json.exitCode, 1);
  assert.equal(json.summary.blocked, true);
  assert.deepEqual(json.infrastructureFailures.map(a => a.key), [bytes]);
  assert.deepEqual(json.registered.map(a => a.key), [parse]);
  assert.deepEqual(json.recovered, []);
  assert.deepEqual(json.completedKeys, [parse]);
  assert.deepEqual(json.retriedKeys, [parse]);
  assert.deepEqual(json.notRunKeys, [other]);
  assert.deepEqual(fake.starts.at(-1), { key: parse, attempt: 2, peers: [] });
});

test("an abnormal exclusive retry leaves the first run counted but the suite unclassified", async () => {
  for (const [kind, result] of [
    ["spawn-error", { started: false, error: new Error("retry could not spawn") }],
    ["signal", { code: null, signal: "SIGTERM" }],
  ]) {
    const fake = fakeExecutor(({ key }, number) => {
      if (key === other) return outcome(0);
      return number === 1 ? outcome(1) : { result, durationMs: 4 };
    });
    const events = [];
    const { report, classification } = await runSchedule(schedule([bytes, other]), {
      ...fake, baseline: { keys: new Set([bytes]) },
      onEvent: (status, entry) => { if (entry.key === bytes) events.push(status); },
    });
    const json = buildReportPayload("run-ci-tests", classification, report);
    assertInfrastructureFailure(json, kind, 2);
    assert.deepEqual(events, ["REVERIFY", "INFRA_FAIL"]);
    assert.deepEqual(fake.starts.at(-1), { key: bytes, attempt: 2, peers: [] });
    assert.deepEqual(json.ranKeys, [bytes, other]);
    assert.deepEqual(json.completedKeys, [other]);
    assert.deepEqual(json.notRunKeys, []);
    assert.deepEqual(json.retriedKeys, kind === "spawn-error" ? [] : [bytes]);
    assert.deepEqual(json.attempts.filter(a => a.key === bytes).map(a => a.outcome), ["fail", kind]);
  }
});

test("an interrupt overrides keep-going and prevents new dispatch and retries", async () => {
  let interrupted = false;
  const fake = fakeExecutor(() => {
    interrupted = true;
    return { result: { started: true, code: null, signal: "SIGINT" }, durationMs: 5 };
  });
  const { classification, report } = await runSchedule(schedule([bytes, other], "exact"), {
    ...fake, baseline: { keys: new Set([bytes]) }, keepGoing: true, isInterrupted: () => interrupted,
  });
  assert.equal(classification.blocked, true);
  assert.deepEqual(classification.registered, []);
  assert.equal(report.infrastructureFailures[0].signal, "SIGINT");
  assert.deepEqual(report.notRunKeys, [other]);
  assert.deepEqual(report.retriedKeys, []);
  assert.deepEqual(classification.recovered, []);
});

test("executor exceptions propagate after active workers drain, without dispatching more", async () => {
  const fake = fakeExecutor(async ({ key }) => {
    if (key === bytes) throw new Error("log open failed");
    await nextTurn();
    return outcome(0);
  });
  await assert.rejects(runSchedule(schedule([bytes, other, parse]), { ...fake, keepGoing: true }), /log open failed/);
  assert.equal(fake.active.size, 0);
  assert.deepEqual(fake.starts.map(s => s.key), [bytes, other]);
});
