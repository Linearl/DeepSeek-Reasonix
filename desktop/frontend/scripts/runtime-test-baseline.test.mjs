import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import {
  FRONTEND_ROOT,
  SCRIPT_DIR,
  applyShrink,
  classifyResults,
  formatBaselineJSON,
  isRegisteredSuite,
  loadBaseline,
  normalizeSuiteKey,
  resolveShrinkTargets,
  validateBaseline,
} from "./runtime-test-baseline.mjs";

const CLI_BASELINE = join(SCRIPT_DIR, "runtime-test-baseline.mjs");
const CLI_RUN_TESTS = join(SCRIPT_DIR, "run-tests.mjs");
const CLI_RUN_CI_TESTS = join(SCRIPT_DIR, "run-ci-tests.mjs");
const CLI_TSX_TEST = join(SCRIPT_DIR, "tsx-test.mjs");

// 稳定长青绿测（仅用于 run-ci-tests.mjs 的 RECOVERED 端到端校验，不耦合任何待清偿红测）。
const REAL_GREEN_SUITE = "src/__tests__/format-tokens.test.ts";

// 从 run-tests.mjs 提取 OWNED_ELSEWHERE 列表，供隔离临时测试目录构造最小占位文件，
// 从而在真实 run-tests.mjs 进程上端到端验证三态，且永不污染仓内 src/__tests__/，
// 也不会因 tl1908 将存量红清零而腐化。
function extractOwnedElsewhereNames() {
  const src = readFileSync(CLI_RUN_TESTS, "utf8");
  const start = src.indexOf("const OWNED_ELSEWHERE");
  const end = src.indexOf("}));", start);
  const block = src.slice(start, end);
  return [...block.matchAll(/"([^"]+\.test\.tsx?)":/g)].map((m) => m[1]);
}

function makeIsolatedFrontendRoot() {
  const root = mkdtempSync(join(tmpdir(), "rt-e2e-fe-"));
  const testsDir = join(root, "src", "__tests__");
  mkdirSync(testsDir, { recursive: true });
  for (const name of extractOwnedElsewhereNames()) {
    writeFileSync(join(testsDir, name), "// stub owned suite\n", "utf8");
  }
  writeFileSync(join(testsDir, "probe-green.test.ts"), 'console.log("probe-green pass");\n', "utf8");
  writeFileSync(join(testsDir, "probe-red.test.ts"), 'console.error("probe-red intentional fail"); process.exit(1);\n', "utf8");
  return root;
}

function makeTempBaseline(entries, metaOverrides = {}) {
  const dir = mkdtempSync(join(tmpdir(), "rt-baseline-"));
  const filePath = join(dir, "baseline.json");
  const sortedEntries = Object.fromEntries(
    Object.entries(entries).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0)),
  );
  const data = {
    _meta: {
      note: "synthetic test baseline",
      generated: "2026-12-01",
      commit: "2f7015a9eb",
      task: "tl1909",
      source: "unit-test",
      count: Object.keys(sortedEntries).length,
      history: [
        {
          date: "2026-12-01",
          commit: "2f7015a9eb",
          task: "tl1909",
          action: "init",
          count: Object.keys(sortedEntries).length,
          note: "seed",
        },
      ],
      ...metaOverrides,
    },
    entries: sortedEntries,
  };
  writeFileSync(filePath, formatBaselineJSON(data), "utf8");
  return { dir, filePath, data };
}

function makeEntry(overrides = {}) {
  return {
    category: "mock-gap",
    reason: "known red for unit test",
    registered: "2026-12-01",
    source: "unit-test",
    ...overrides,
  };
}

test("normalizeSuiteKey normalizes separators, ./ prefix, and bare filenames", () => {
  assert.equal(normalizeSuiteKey("src\\__tests__\\foo.test.tsx"), "src/__tests__/foo.test.tsx");
  assert.equal(normalizeSuiteKey("./src/__tests__/foo.test.ts"), "src/__tests__/foo.test.ts");
  assert.equal(normalizeSuiteKey("foo.test.tsx"), "src/__tests__/foo.test.tsx");
  assert.equal(normalizeSuiteKey("src/components/TaskMonitorPanel.test.tsx"), "src/components/TaskMonitorPanel.test.tsx");
});

test("loadBaseline fails closed on malformed JSON, invalid keys, contract scripts, or missing metadata", () => {
  const dir = mkdtempSync(join(tmpdir(), "rt-baseline-bad-"));
  try {
    const filePath = join(dir, "bad.json");
    assert.throws(() => loadBaseline(join(dir, "missing.json")), /unreadable/);

    writeFileSync(filePath, "{bad json", "utf8");
    assert.throws(() => loadBaseline(filePath), /not valid JSON/);

    // 破坏：试图把契约门禁脚本写进 runtime baseline → 必须拒收
    writeFileSync(
      filePath,
      JSON.stringify({ _meta: { count: 1 }, entries: { "scripts/tsc-test-gate.mjs": makeEntry() } }),
      "utf8",
    );
    assert.throws(() => loadBaseline(filePath), /invalid suite key/);

    // 破坏：通配符键 → 必须拒收
    writeFileSync(
      filePath,
      JSON.stringify({ _meta: { count: 1 }, entries: { "src/__tests__/provider-*.test.tsx": makeEntry() } }),
      "utf8",
    );
    assert.throws(() => loadBaseline(filePath), /invalid suite key/);

    // 破坏：缺 source / reason / registered 日期格式错误 → 必须拒收
    writeFileSync(
      filePath,
      JSON.stringify({ _meta: { count: 1 }, entries: { "src/__tests__/a.test.ts": { reason: "r", registered: "2026-12-01" } } }),
      "utf8",
    );
    assert.throws(() => loadBaseline(filePath), /missing non-empty "source"/);

    writeFileSync(
      filePath,
      JSON.stringify({ _meta: { count: 1 }, entries: { "src/__tests__/a.test.ts": { reason: "r", registered: "bad-date", source: "s" } } }),
      "utf8",
    );
    assert.throws(() => loadBaseline(filePath), /YYYY-MM-DD/);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("validateBaseline static matchability catches dangling files, count drift, unsorted keys, and empty files", () => {
  const fakeRoot = mkdtempSync(join(tmpdir(), "rt-fake-fe-"));
  const { dir, filePath } = makeTempBaseline({
    "src/__tests__/alpha.test.ts": makeEntry(),
    "src/__tests__/beta.test.tsx": makeEntry(),
  });
  try {
    mkdirSync(join(fakeRoot, "src", "__tests__"), { recursive: true });
    writeFileSync(join(fakeRoot, "src", "__tests__", "alpha.test.ts"), "console.log('ok');\n", "utf8");
    writeFileSync(join(fakeRoot, "src", "__tests__", "beta.test.tsx"), "console.log('ok');\n", "utf8");

    // 正常：全部真实存在、排序一致、count 一致
    assert.equal(validateBaseline(loadBaseline(filePath), fakeRoot).ok, true);

    // 破坏①（对偶 tl1879 空挂）：声明的测试文件不存在 → 必红
    const ghost = makeTempBaseline({ "src/__tests__/does-not-exist.test.ts": makeEntry() });
    try {
      const res = validateBaseline(loadBaseline(ghost.filePath), fakeRoot);
      assert.equal(res.ok, false);
      assert.match(res.issues[0].reason, /does not exist/);
    } finally {
      rmSync(ghost.dir, { recursive: true, force: true });
    }

    // 破坏②：_meta.count 与 entries 长度不一致 → 必红
    const drift = makeTempBaseline({ "src/__tests__/alpha.test.ts": makeEntry() }, { count: 99 });
    try {
      const res = validateBaseline(loadBaseline(drift.filePath), fakeRoot);
      assert.equal(res.ok, false);
      assert.match(res.issues[0].reason, /_meta\.count/);
    } finally {
      rmSync(drift.dir, { recursive: true, force: true });
    }

    // 破坏③：entries 未按字母序排列 → 必红
    const unsortedPath = join(dir, "unsorted.json");
    writeFileSync(
      unsortedPath,
      JSON.stringify({
        _meta: { count: 2 },
        entries: {
          "src/__tests__/beta.test.tsx": makeEntry(),
          "src/__tests__/alpha.test.ts": makeEntry(),
        },
      }),
      "utf8",
    );
    const unsortedRes = validateBaseline(loadBaseline(unsortedPath), fakeRoot);
    assert.equal(unsortedRes.ok, false);
    assert.match(unsortedRes.issues[0].reason, /strictly sorted/);

    // 破坏④：0 字节空文件占位 → 必红
    writeFileSync(join(fakeRoot, "src", "__tests__", "empty.test.ts"), "", "utf8");
    const empty = makeTempBaseline({ "src/__tests__/empty.test.ts": makeEntry() });
    try {
      const res = validateBaseline(loadBaseline(empty.filePath), fakeRoot);
      assert.equal(res.ok, false);
      assert.match(res.issues[0].reason, /non-empty file/);
    } finally {
      rmSync(empty.dir, { recursive: true, force: true });
    }
  } finally {
    rmSync(fakeRoot, { recursive: true, force: true });
    rmSync(dir, { recursive: true, force: true });
  }
});

test("classifyResults enforces tri-state verdict and never reports un-run suites as recovered", () => {
  const { dir, filePath } = makeTempBaseline({
    "src/__tests__/known-a.test.ts": makeEntry(),
    "src/__tests__/known-b.test.ts": makeEntry(),
    "src/__tests__/not-ran.test.ts": makeEntry(),
  });
  try {
    const baseline = loadBaseline(filePath);
    assert.equal(isRegisteredSuite("src/__tests__/known-a.test.ts", baseline), true);
    assert.equal(isRegisteredSuite("src/__tests__/fresh.test.ts", baseline), false);

    // 态 1：新增红（baseline 外）→ blocked=true
    const s1 = classifyResults(
      ["src/__tests__/known-a.test.ts", "src/__tests__/fresh-red.test.ts"],
      ["src/__tests__/known-a.test.ts", "src/__tests__/fresh-red.test.ts"],
      baseline,
    );
    assert.equal(s1.blocked, true);
    assert.deepEqual(s1.unregistered.map((x) => x.key), ["src/__tests__/fresh-red.test.ts"]);
    assert.deepEqual(s1.registered.map((x) => x.key), ["src/__tests__/known-a.test.ts"]);
    assert.deepEqual(s1.recovered, []);

    // 态 2：仅 baseline 内红 → blocked=false，报告 registered；未跑的 not-ran 不进 recovered
    const s2 = classifyResults(
      ["src/__tests__/known-a.test.ts", "src/__tests__/healthy.test.ts"],
      ["src/__tests__/known-a.test.ts"],
      baseline,
    );
    assert.equal(s2.blocked, false);
    assert.deepEqual(s2.registered.map((x) => x.key), ["src/__tests__/known-a.test.ts"]);
    assert.deepEqual(s2.unregistered, []);
    assert.deepEqual(s2.recovered, []);

    // 态 3：baseline 内测试本轮实跑转绿 → recovered 精确出现（未跑的 not-ran 仍不出现）
    const s3 = classifyResults(
      ["src/__tests__/known-a.test.ts", "src/__tests__/known-b.test.ts"],
      ["src/__tests__/known-a.test.ts"],
      baseline,
    );
    assert.equal(s3.blocked, false);
    assert.deepEqual(s3.recovered, ["src/__tests__/known-b.test.ts"]);

    // --no-baseline（baseline=null）严格模式：任何失败都是 unregistered
    const strict = classifyResults(["src/__tests__/known-a.test.ts"], ["src/__tests__/known-a.test.ts"], null);
    assert.equal(strict.blocked, true);
    assert.equal(strict.unregistered.length, 1);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("resolveShrinkTargets and applyShrink ratchet down deterministically and fail closed on unknown/ambiguous specs", () => {
  const { dir, filePath } = makeTempBaseline({
    "src/__tests__/alpha.test.ts": makeEntry(),
    "src/__tests__/beta.test.tsx": makeEntry(),
    "src/__tests__/gamma.test.ts": makeEntry(),
  });
  try {
    const baseline = loadBaseline(filePath);
    // 支持完整路径、裸文件名、stem 三种写法
    const targets = resolveShrinkTargets(
      ["src/__tests__/alpha.test.ts", "beta.test.tsx", "gamma"],
      baseline,
    );
    assert.deepEqual(targets, [
      "src/__tests__/alpha.test.ts",
      "src/__tests__/beta.test.tsx",
      "src/__tests__/gamma.test.ts",
    ]);

    // 未登记条目 → 抛错
    assert.throws(() => resolveShrinkTargets(["nonexistent"], baseline), /not registered/);

    // 收缩 2 条：只减不增、同步 _meta.count、追加 _meta.history
    const shrunk = applyShrink(baseline.data, ["src/__tests__/alpha.test.ts", "src/__tests__/gamma.test.ts"], {
      date: "2026-12-02",
      task: "tl1908",
      note: "batch 1",
    });
    assert.equal(shrunk.previousCount, 3);
    assert.equal(shrunk.remainingCount, 1);
    assert.equal(shrunk.nextData._meta.count, 1);
    assert.deepEqual(Object.keys(shrunk.nextData.entries), ["src/__tests__/beta.test.tsx"]);
    const lastHist = shrunk.nextData._meta.history.at(-1);
    assert.equal(lastHist.action, "shrink");
    assert.equal(lastHist.task, "tl1908");
    assert.equal(lastHist.removed, 2);
    assert.equal(lastHist.remaining, 1);
    assert.deepEqual(lastHist.suites, ["src/__tests__/alpha.test.ts", "src/__tests__/gamma.test.ts"]);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});

test("committed scripts/runtime-test-baseline.json is structurally valid and statically matched on disk", () => {
  const baseline = loadBaseline();
  const check = validateBaseline(baseline, FRONTEND_ROOT);
  assert.equal(
    check.ok,
    true,
    check.issues.map((i) => `${i.suite ?? "(_meta)"}: ${i.reason}`).join("\n"),
  );
  assert.match(baseline.data._meta.commit, /^[0-9a-f]{9,40}$/);
  assert.match(baseline.data._meta.generated, /^\d{4}-\d{2}-\d{2}$/);
  assert.equal(baseline.data._meta.task, "tl1909");
  assert.ok(
    Array.isArray(baseline.data._meta.history) &&
      baseline.data._meta.history.some((h) => h.action === "init" && h.task === "tl1909"),
    "history retains tl1909 init seed",
  );
});

test("fail-fast reports only unrun filtered suites and counts an isolated retry once", (t) => {
  const cwd = makeIsolatedFrontendRoot();
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const known = makeTempBaseline({ "src/__tests__/probe-red.test.ts": makeEntry() });
  t.after(() => rmSync(known.dir, { recursive: true, force: true }));
  const run = (filter, args, reverify = "0") => spawnSync(
    process.execPath,
    [CLI_RUN_TESTS, `--filter=${filter}`, ...args],
    { cwd, encoding: "utf8", env: { ...process.env, REASONIX_TEST_BASELINE: "1", REASONIX_TEST_REVERIFY: reverify } },
  );

  // The original green probe sorts before red. The numbered probes sort after it.
  const last = run("probe-", ["--no-baseline"]);
  assert.equal(last.status, 1);
  assert.match(last.stderr, /UNREGISTERED_FAIL at src\/__tests__\/probe-red\.test\.ts/);
  assert.doesNotMatch(last.stderr, /ABORTED EARLY/);

  const addTail = (n) => writeFileSync(join(cwd, "src", "__tests__", `probe-red${n}.test.ts`), `console.log("tail ${n}");\n`);
  addTail(1);
  const half = run("probe-red", ["--no-baseline"]);
  assert.equal(half.status, 1);
  assert.match(half.stderr, /^run-tests: ABORTED EARLY — ran 1\/2 suites \(50%\); 1 suite\(s\) NOT run/m);
  assert.doesNotMatch(half.stdout, /tail 1/);

  const continued = run("probe-red", ["--no-baseline", "--keep-going"]);
  assert.equal(continued.status, 1);
  assert.match(continued.stdout, /tail 1/);
  assert.doesNotMatch(continued.stderr, /ABORTED EARLY/);

  const registered = run("probe-red", [`--baseline=${known.filePath}`]);
  assert.equal(registered.status, 0, registered.stderr);
  assert.match(registered.stdout, /REGISTERED_FAIL/);
  assert.match(registered.stdout, /tail 1/);
  assert.doesNotMatch(registered.stderr, /ABORTED EARLY/);

  addTail(2);
  const early = run("probe-red", ["--no-baseline"], "1");
  assert.equal(early.status, 1);
  assert.equal(early.stderr.match(/probe-red intentional fail/g)?.length, 2);
  assert.match(early.stderr, /^⚠ run-tests: ABORTED EARLY — ran 1\/3 suites \(33%\); 2 suite\(s\) NOT run/m);
  assert.doesNotMatch(early.stdout, /tail [12]/);
});

test("end-to-end three-state acceptance on real run-tests.mjs + shrink --from-report + tsx-test.mjs invariance", () => {
  const fakeRoot = makeIsolatedFrontendRoot();
  const PROBE_RED = "src/__tests__/probe-red.test.ts";
  const PROBE_GREEN = "src/__tests__/probe-green.test.ts";

  const temp = makeTempBaseline({
    [PROBE_RED]: makeEntry({ category: "literal-drift", reason: "known red probe for e2e acceptance" }),
    [PROBE_GREEN]: makeEntry({ category: "mock-gap", reason: "healed probe for shrink e2e acceptance" }),
  });
  const emptyBaseline = makeTempBaseline({});
  const danglingBaseline = makeTempBaseline({
    "src/__tests__/ghost-missing.test.ts": makeEntry({ reason: "dangling entry test" }),
  });
  const reportPath = join(temp.dir, "run-report.json");
  const ciReportPath = join(temp.dir, "ci-report.json");
  const env = { ...process.env, REASONIX_TEST_REVERIFY: "0" };

  try {
    // 破坏即红：悬空不可匹配 baseline → run-tests.mjs 与 run-ci-tests.mjs 均在预检阶段 fail-closed exit 1
    const badRun = spawnSync(
      process.execPath,
      [CLI_RUN_TESTS, "--filter=probe-green", `--baseline=${danglingBaseline.filePath}`],
      { cwd: fakeRoot, env, encoding: "utf8" },
    );
    assert.notEqual(badRun.status, 0);
    assert.match(badRun.stderr, /INVALID_BASELINE/);

    const badCi = spawnSync(
      process.execPath,
      [CLI_RUN_CI_TESTS, "--filter=format-tokens.test.ts", `--baseline=${danglingBaseline.filePath}`],
      { cwd: FRONTEND_ROOT, env, encoding: "utf8" },
    );
    assert.notEqual(badCi.status, 0);
    assert.match(badCi.stderr, /INVALID_BASELINE/);

    // 态 1（新增红 → 门禁红卡住）：probe-red 不在 emptyBaseline 内 → run-tests.mjs 必须 exit 1 且报 UNREGISTERED_FAIL
    const state1 = spawnSync(
      process.execPath,
      [CLI_RUN_TESTS, "--filter=probe-red.test.ts", `--baseline=${emptyBaseline.filePath}`],
      { cwd: fakeRoot, env, encoding: "utf8" },
    );
    assert.notEqual(state1.status, 0, `expected unregistered red to block gate:\n${state1.stdout}\n${state1.stderr}`);
    assert.match(`${state1.stdout}\n${state1.stderr}`, /UNREGISTERED_FAIL/);

    // 态 2（baseline 内红 → 门禁绿并报告清单）：probe-red 在 temp baseline 内 → exit 0 且报 REGISTERED_FAIL
    const state2 = spawnSync(
      process.execPath,
      [CLI_RUN_TESTS, "--filter=probe-red.test.ts", `--baseline=${temp.filePath}`],
      { cwd: fakeRoot, env, encoding: "utf8" },
    );
    assert.equal(state2.status, 0, `expected registered red to pass gate:\n${state2.stdout}\n${state2.stderr}`);
    assert.match(state2.stdout, /REGISTERED_FAIL\s+src\/__tests__\/probe-red\.test\.ts/);
    assert.match(state2.stdout, /gate PASSED/);

    // --no-baseline 严格模式：即便在 baseline 内，显式关掉 baseline 后依然拦截
    const strictRun = spawnSync(
      process.execPath,
      [CLI_RUN_TESTS, "--filter=probe-red.test.ts", "--no-baseline"],
      { cwd: fakeRoot, env, encoding: "utf8" },
    );
    assert.notEqual(strictRun.status, 0);
    assert.match(`${strictRun.stdout}\n${strictRun.stderr}`, /UNREGISTERED_FAIL/);

    // 态 3（清偿收缩 → RECOVERED 落盘报告 + shrink --from-report 同步收缩）：
    const state3Run = spawnSync(
      process.execPath,
      [
        CLI_RUN_TESTS,
        "--filter=probe-green.test.ts",
        `--baseline=${temp.filePath}`,
        `--report-json=${reportPath}`,
      ],
      { cwd: fakeRoot, env, encoding: "utf8" },
    );
    assert.equal(state3Run.status, 0, `expected recovered suite run to pass:\n${state3Run.stdout}\n${state3Run.stderr}`);
    const report = JSON.parse(readFileSync(reportPath, "utf8"));
    assert.deepEqual(report.recovered, [PROBE_GREEN]);

    const state3Shrink = spawnSync(
      process.execPath,
      [
        CLI_BASELINE,
        "shrink",
        `--baseline=${temp.filePath}`,
        `--frontend-root=${fakeRoot}`,
        `--from-report=${reportPath}`,
        "--task=tl1908",
        "--note=e2e shrink test",
      ],
      { cwd: FRONTEND_ROOT, env, encoding: "utf8" },
    );
    assert.equal(state3Shrink.status, 0, `${state3Shrink.stdout}\n${state3Shrink.stderr}`);
    const after = loadBaseline(temp.filePath);
    assert.equal(after.keys.size, 1);
    assert.equal(after.data._meta.count, 1);
    assert.equal(after.keys.has(PROBE_GREEN), false);
    assert.equal(after.keys.has(PROBE_RED), true);
    assert.equal(validateBaseline(after, fakeRoot).ok, true);

    // 破坏即红：shrink --verify 拒绝收缩仍失败的红测（baseline 原样不动）
    const refuseShrink = spawnSync(
      process.execPath,
      [CLI_BASELINE, "shrink", "--verify", `--baseline=${temp.filePath}`, `--frontend-root=${fakeRoot}`, PROBE_RED],
      { cwd: FRONTEND_ROOT, env, encoding: "utf8" },
    );
    assert.equal(refuseShrink.status, 1);
    assert.match(refuseShrink.stderr, /STILL_RED/);
    assert.equal(loadBaseline(temp.filePath).keys.size, 1, "baseline untouched when --verify fails");

    // 单测试独立执行不变式：tsx-test.mjs 对红测依然返回非零退出码（不读 baseline）
    const singleRun = spawnSync(process.execPath, [CLI_TSX_TEST, join(fakeRoot, PROBE_RED)], {
      cwd: FRONTEND_ROOT,
      env,
      encoding: "utf8",
    });
    assert.notEqual(singleRun.status, 0, "tsx-test.mjs must remain unaffected by baseline");

    // 同步核验 run-ci-tests.mjs 对稳定绿测的 RECOVERED 报告 + --verify 收缩通道
    const greenTemp = makeTempBaseline({ [REAL_GREEN_SUITE]: makeEntry() });
    try {
      const ciRun = spawnSync(
        process.execPath,
        [
          CLI_RUN_CI_TESTS,
          "--filter=format-tokens.test.ts",
          `--baseline=${greenTemp.filePath}`,
          `--report-json=${ciReportPath}`,
        ],
        { cwd: FRONTEND_ROOT, env: { ...env, REASONIX_TEST_CONCURRENCY: "1" }, encoding: "utf8" },
      );
      assert.equal(ciRun.status, 0, `${ciRun.stdout}\n${ciRun.stderr}`);
      const ciReport = JSON.parse(readFileSync(ciReportPath, "utf8"));
      assert.deepEqual(ciReport.recovered, [REAL_GREEN_SUITE]);

      const verifyOk = spawnSync(
        process.execPath,
        [CLI_BASELINE, "shrink", "--verify", `--baseline=${greenTemp.filePath}`, "format-tokens"],
        { cwd: FRONTEND_ROOT, env, encoding: "utf8" },
      );
      assert.equal(verifyOk.status, 0, `${verifyOk.stdout}\n${verifyOk.stderr}`);
      assert.equal(loadBaseline(greenTemp.filePath).keys.size, 0);
    } finally {
      rmSync(greenTemp.dir, { recursive: true, force: true });
    }
  } finally {
    rmSync(fakeRoot, { recursive: true, force: true });
    rmSync(temp.dir, { recursive: true, force: true });
    rmSync(emptyBaseline.dir, { recursive: true, force: true });
    rmSync(danglingBaseline.dir, { recursive: true, force: true });
  }
});
