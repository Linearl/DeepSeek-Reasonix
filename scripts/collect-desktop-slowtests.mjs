#!/usr/bin/env node
// collect-desktop-slowtests.mjs — tl1944 desktop 域慢测性能预算治理：采集端。
//
// 背景（tl1862 / 挂死排查 20261128）：desktop 全包 30m 超时=病态变慢（probeBash
// 探测缓存被测试环境结构性击穿，3925 测试×1.87s≈122min），known-failures 里
// 6 条测试级+1 条包级「因慢放行」条目只有治本前的单跑取样值（56.97s 等），
// 无量化跟踪、无趋势基线。tl1862 M1 治本（desktop TestMain
// PinResolveShellForTest + 恒真探针 stub，desktop/main_test.go:142-168）落地后，
// 本脚本提供治本后健康口径的慢测 P50/P95 基线采集，供趋势告警与 CI 分片做输入。
//
// 形态对齐仓内先例（同族复用，不造第二套语义）：
//   - scripts/tsc-test-baseline.json + tsc-test-gate.mjs（任务 745 / tl1807 /
//     tl1756）：_meta（note/generated/commit/统计字段/history 谱系）+ entries
//     dict；每轮采集刷新顶层 _meta.generated/commit，旧值追加进 _meta.history。
//   - scripts/known-failures.json + check-known-failures.mjs（tl1819/tl1879/
//     tl1909）：登记制纪律——fail-closed 加载、条目带 registered/source；沿用其
//     go test -json 宽容解析（非 JSON 行忽略）。
//
// 用法（三步，全部可独立复跑——下次批次直接重跑对比趋势）：
//   node scripts/collect-desktop-slowtests.mjs discover --top 18 --out tmp/desktop-slowtests-list.json
//       全包跑一遍 `go test -json -count=1 ./...`，按顶层测试 Elapsed 降序取
//       Top-N 写清单（[{package,test,ms}]，collect 的 --list 输入）。
//   node scripts/collect-desktop-slowtests.mjs collect --list tmp/desktop-slowtests-list.json \
//       --runs 5 [--baseline scripts/desktop-slowtest-baseline.json] [--task tlXXXX]
//       对清单每条 `go test -json -run '^<Test>$' -count=<runs> <pkg>` 定向重采样
//       算 P50/P95（线性插值）；同时采一条轻量对照测试估计环境争用（对照 P50
//       超 2s 视为 contention_suspected，写进 _meta 提示错峰复测，不阻断）。
//       --baseline 已存在：顶层 _meta.generated/commit 刷新为本次，旧值+变更
//       摘要追加进 _meta.history（对齐 tsc 形态）；条目带 prev_p50/prev_p95。
//   node scripts/collect-desktop-slowtests.mjs check --baseline scripts/desktop-slowtest-baseline.json \
//       [--from tmp/desktop-slowtests-collect-result.json]
//       趋势告警（本轮明确先不阻断）：P50/P95 超预算（budget_ms 或上轮
//       P95×1.5）逐条打 SLOWTEST_BUDGET_WARN；恒 exit 0。转阻断需批次拍板
//       （见 docs/slowtest-budget-governance.md §趋势告警）。
//   node scripts/collect-desktop-slowtests.mjs --self-test
//
// 设计文档（门槛/告警通道/分片策略/非阻断边界）：docs/slowtest-budget-governance.md。
//
// non-goals（有意不做）：不改 go test 本身；不做通配匹配（精确 package+test）；
// 不做自动增项（discover 清单显式生成、collect 显式 --list）；不测子测试粒度
// （顶层测试 Elapsed 已含全部子测试时长）；不自动删基线条目（清单收缩后旧条目
// 留待人工核对退役，对齐 tsc「条目只减不增」）。
//
// 已知口径边界（刻意取舍，趋势纵向可比即可）：
//   - 采集口径=「定向单跑（-run 锚定，独立测试进程）」的测试级 Elapsed（纯运行
//     时长，不含编译/链接/TestMain setup）。与全包跑内的 Elapsed 横向可比性有限
//     （全包跑缓存热态），但 known-failures 现有登记值同为单跑取样（挂死排查
//     复现取样），纵向口径一致。
//   - Elapsed 精度 10ms（go test -json 秒值两位小数），对秒级~分钟级慢测足够。
//   - 宿主多代理并发构建会造成 IO 争用读数偏高：脚本记录对照测试 P50 与
//     contention_suspected 标注；趋势判断以同环境错峰复测为准。
//   - 本轮（tl1944）宿主处于多代理并发构建时段，首轮读数按「偏高风险」登记，
//     P95 取偏保守值；后续批次错峰复测刷新。

import { spawnSync } from "node:child_process";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const DEFAULT_REPO_ROOT = resolve(here, "..");
const DEFAULT_BASELINE = resolve(here, "desktop-slowtest-baseline.json");
const EXIT_OK = 0;
const EXIT_USAGE = 2;
const EXIT_ENV = 3; // go 缺失/编译失败等环境性问题（与采集读数无关）

export const DEFAULT_CONTROL_TEST = "TestTestMainShellPinIsActive";
// 对照测试健康上限：治本后该测试为纯内存断言（<0.2s）。P50 超过 2s 视为环境争用。
export const CONTROL_P50_CAP_MS = 2000;
// 默认趋势预算系数：无显式 budget_ms 时，budget = 上一轮 P95 × 1.5。
export const DEFAULT_BUDGET_FACTOR = 1.5;

// known-failures 因慢放行条目的家族标注（来自其 reason 字段，tl1862 登记）。
// 未命中映射的测试归 "unknown"。
const KNOWN_FAMILY = {
  TestStampExecutableSupportsWindowsReleaseArchitectures: "windows-resource-出包族（多架构重编译）",
  TestLegacyClassicLayoutQuickClicksSerializeWorkspaceRebuild: "rebuild 链族（多轮 workspace rebuild）",
  TestCompactReconcilesStaleWorkspaceBeforeCompaction: "rebuild 链族（compact 前 reconcile）",
  TestWorkbenchLayoutQuickClicksSerializeWorkspaceRebuild: "rebuild 链族（多轮 workspace rebuild）",
  TestEffortCommandUsesPinnedSessionOwnerBeforeStaleWorkspaceRoot: "rebuild 链族（时敏 victim 候选，tl1846 判例同族）",
  TestEnsureBlankTabStartsProjectRuntimeWithCurrentWorkspaceContext: "boot 链族（blank tab 启动）",
};

function familyOf(test) {
  return KNOWN_FAMILY[test] ?? "unknown";
}

/** 宽容解析 go test -json：逐行 JSON，非 JSON 行忽略（对齐 check-known-failures）。 */
export function parseGoTestEvents(text) {
  const events = [];
  let skippedLines = 0;
  for (const line of text.split(/\r?\n/)) {
    const trimmed = line.trim();
    if (!trimmed.startsWith("{")) {
      if (trimmed) skippedLines += 1;
      continue;
    }
    try {
      const event = JSON.parse(trimmed);
      if (event && typeof event.Action === "string") events.push(event);
    } catch {
      skippedLines += 1;
    }
  }
  return { events, skippedLines };
}

/**
 * 从 go test -json 事件流提取顶层测试耗时样本。
 * 只取带 Test 且不含 "/" 的事件（父测试 Elapsed 已含全部子测试，子测试事件剔除
 * 避免双计）。Elapsed 单位秒 -> 毫秒。pass/fail/skip 都计入（耗时事实与断言红
 * 无关；last_action 单独记录供标注）。
 */
export function topLevelElapsedMs(events) {
  const samples = [];
  for (const event of events) {
    if (event.Action !== "pass" && event.Action !== "fail" && event.Action !== "skip") continue;
    if (typeof event.Package !== "string" || !event.Package) continue;
    if (typeof event.Test !== "string" || !event.Test || event.Test.includes("/")) continue;
    const elapsed = typeof event.Elapsed === "number" ? event.Elapsed : Number(event.Elapsed);
    if (!Number.isFinite(elapsed)) continue;
    samples.push({
      package: event.Package,
      test: event.Test,
      ms: Math.round(elapsed * 1000),
      action: event.Action,
    });
  }
  return samples;
}

/** 线性插值分位（numpy 默认）：q∈[0,1]，样本升序。 */
export function percentile(sortedAsc, q) {
  if (!sortedAsc.length) throw new Error("percentile: empty samples");
  if (sortedAsc.length === 1) return sortedAsc[0];
  const h = (sortedAsc.length - 1) * q;
  const lo = Math.floor(h);
  const frac = h - lo;
  if (lo + 1 >= sortedAsc.length) return sortedAsc[sortedAsc.length - 1];
  return sortedAsc[lo] * (1 - frac) + sortedAsc[lo + 1] * frac;
}

export function summarize(samplesMs) {
  const sorted = [...samplesMs].sort((a, b) => a - b);
  const n = sorted.length;
  const mean = sorted.reduce((acc, v) => acc + v, 0) / n;
  const variance = sorted.reduce((acc, v) => acc + (v - mean) ** 2, 0) / n;
  return {
    runs: n,
    min_ms: sorted[0],
    max_ms: sorted[n - 1],
    p50_ms: Math.round(percentile(sorted, 0.5)),
    p95_ms: Math.round(percentile(sorted, 0.95)),
    mean_ms: Math.round(mean),
    cv: n > 1 ? Number((Math.sqrt(variance) / mean).toFixed(3)) : 0,
  };
}

/** Top-N：按 ms 降序，同 ms 稳定按 package+test 字典序（diff 稳定）。 */
export function topN(samples, n) {
  return [...samples]
    .sort((a, b) => b.ms - a.ms || (a.package + a.test < b.package + b.test ? -1 : 1))
    .slice(0, n);
}

export function escapeRegExp(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function runGoTestJSON(repoDesktopDir, args, timeoutMs) {
  const proc = spawnSync("go", ["test", "-json", ...args], {
    cwd: repoDesktopDir,
    env: process.env,
    timeout: timeoutMs,
    encoding: "utf8",
    maxBuffer: 512 * 1024 * 1024,
    windowsHide: true,
  });
  // go test 对「测试失败」返回非 0 属预期（采样已知红测试）；只有 spawn 错误才
  // 是环境性问题。超时以 error.code === "ETIMEDOUT" 上抛。
  if (proc.error) {
    const reason = proc.error.code === "ETIMEDOUT" ? `timed out after ${timeoutMs}ms` : proc.error.message;
    throw new Error(`go test spawn failed (${args.join(" ")}): ${reason}`);
  }
  return { stdout: proc.stdout ?? "", stderr: proc.stderr ?? "", status: proc.status };
}

function gitHeadCommit(repoRoot) {
  const proc = spawnSync("git", ["rev-parse", "HEAD"], { cwd: repoRoot, encoding: "utf8", windowsHide: true });
  return proc.status === 0 ? (proc.stdout ?? "").trim().slice(0, 10) : "unknown";
}

function today() {
  return new Date().toISOString().slice(0, 10);
}

/**
 * 对单条测试定向重采样：`go test -json -run '^<Test>$' -count=<runs> <pkg>`。
 * 返回 {samples:[ms], last_action, go_exit}；samples 为空视为编译/setup 失败。
 */
export function sampleOne(desktopDir, pkg, test, runs, timeoutMs) {
  const proc = runGoTestJSON(desktopDir, ["-count=" + runs, "-run", `^${escapeRegExp(test)}$`, pkg], timeoutMs);
  const { events } = parseGoTestEvents(proc.stdout);
  const samples = [];
  let lastAction = null;
  for (const ev of events) {
    if (ev.Package !== pkg || ev.Test !== test) continue;
    if (ev.Action !== "pass" && ev.Action !== "fail" && ev.Action !== "skip") continue;
    const elapsed = typeof ev.Elapsed === "number" ? ev.Elapsed : Number(ev.Elapsed);
    if (!Number.isFinite(elapsed)) continue;
    samples.push(Math.round(elapsed * 1000));
    lastAction = ev.Action;
  }
  return { samples, last_action: lastAction, go_exit: proc.status };
}

// ---------------------------------------------------------------------------
// 基线读写（fail-closed，对齐 runtime-test-baseline loadBaseline）
// ---------------------------------------------------------------------------

export function loadBaseline(path) {
  let parsed;
  try {
    parsed = JSON.parse(readFileSync(path, "utf8"));
  } catch (err) {
    throw new Error(`slowtest baseline unreadable: ${path} (${err.message})`);
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(`slowtest baseline root must be an object: ${path}`);
  }
  if (!parsed._meta || typeof parsed._meta !== "object") {
    throw new Error(`slowtest baseline missing "_meta": ${path}`);
  }
  if (!parsed.entries || typeof parsed.entries !== "object" || Array.isArray(parsed.entries)) {
    throw new Error(`slowtest baseline missing "entries": ${path}`);
  }
  return parsed;
}

export function entryKey(pkg, test) {
  return `${pkg}::${test}`;
}

/**
 * merge 采集结果进基线：顶层 _meta.generated/commit 刷新为本次；旧顶层快照
 * （generated/commit/task/count + 摘要 note）追加进 _meta.history；entries 逐键
 * 覆盖/新增，已存在的条目叠 prev_p50_ms/prev_p95_ms/prev_generated（只叠一层，
 * 更老轮次由 _meta.history 汇总承载）。基线条目只增不删（收缩退役人工做）。
 */
export function mergeCollectResultIntoBaseline(baseline, collectResult) {
  const prevMeta = baseline._meta;
  const meta = {
    ...prevMeta,
    generated: collectResult.generated,
    commit: collectResult.commit,
    task: collectResult.task,
    count: Object.keys(collectResult.entries).length,
    control: collectResult.control ?? prevMeta.control,
  };
  meta.history = [
    ...(Array.isArray(prevMeta.history) ? prevMeta.history : []),
    {
      generated: prevMeta.generated ?? "(init)",
      commit: prevMeta.commit ?? "(init)",
      task: prevMeta.task ?? "(init)",
      action: prevMeta.action ?? "collect",
      count: prevMeta.count ?? Object.keys(prevMeta.entries ?? baseline.entries).length,
      note: collectResult.supersededNote ?? "(superseded by next collect)",
    },
  ];
  const entries = { ...baseline.entries };
  for (const [key, fresh] of Object.entries(collectResult.entries)) {
    const old = entries[key];
    if (old) {
      // budget 棘轮（只减不增）：复采重算的 budget 若比旧的高，保留旧的——
      // 测试变慢不该自动抬高门槛；收紧（变低）立即生效。人工改小同理。
      const budget =
        old.budget_ms != null && fresh.budget_ms != null
          ? Math.min(old.budget_ms, fresh.budget_ms)
          : (old.budget_ms ?? fresh.budget_ms);
      entries[key] = {
        ...old,
        ...fresh,
        budget_ms: budget,
        prev_p50_ms: old.p50_ms,
        prev_p95_ms: old.p95_ms,
        prev_generated: prevMeta.generated,
      };
    } else {
      entries[key] = fresh;
    }
  }
  return { _meta: meta, entries };
}

// ---------------------------------------------------------------------------
// CLI
// ---------------------------------------------------------------------------

function parseArgs(argv) {
  const args = { _: [] };
  for (let i = 0; i < argv.length; i += 1) {
    const a = argv[i];
    if (a === "--self-test") args.selfTest = true;
    else if (a === "--top") args.top = Number(argv[++i]);
    else if (a === "--runs") args.runs = Number(argv[++i]);
    else if (a === "--out" || a === "--list" || a === "--baseline" || a === "--from" || a === "--repo-root" || a === "--control") {
      args[a.slice(2)] = argv[++i];
    } else if (a === "--timeout-min") args.timeoutMin = Number(argv[++i]);
    else if (a === "--task") args.task = argv[++i];
    else if (a === "--note") args.note = argv[++i];
    else if (a === "discover" || a === "collect" || a === "check") args.cmd = a;
    else args._.push(a);
  }
  return args;
}

function cmdDiscover(args) {
  const repoRoot = resolve(args.repoRoot ?? DEFAULT_REPO_ROOT);
  const desktopDir = join(repoRoot, "desktop");
  const top = args.top ?? 18;
  const timeoutMs = (args.timeoutMin ?? 60) * 60 * 1000;
  process.stdout.write(`discover: go test -json -count=1 ./... (cwd=${desktopDir}, timeout=${timeoutMs / 60000}min) — this runs the full desktop package once\n`);
  const t0 = Date.now();
  let proc;
  try {
    proc = runGoTestJSON(desktopDir, ["-count=1", "./..."], timeoutMs);
  } catch (err) {
    process.stderr.write(`collect-desktop-slowtests: ${err.message}\n`);
    process.exitCode = EXIT_ENV;
    return;
  }
  const { events, skippedLines } = parseGoTestEvents(proc.stdout);
  const samples = topLevelElapsedMs(events);
  if (samples.length === 0) {
    process.stderr.write("collect-desktop-slowtests: discover produced zero test samples — check go toolchain / package build\n");
    if ((proc.stderr ?? "").trim()) process.stderr.write(proc.stderr.split(/\r?\n/).slice(-10).join("\n") + "\n");
    process.exitCode = EXIT_ENV;
    return;
  }
  const chosen = topN(samples, top);
  const outPath = resolve(args.out ?? join(repoRoot, "tmp", "desktop-slowtests-list.json"));
  mkdirSync(dirname(outPath), { recursive: true });
  const payload = {
    _meta: {
      note: "discover 清单：单次全包跑按顶层测试 Elapsed 降序 Top-N（collect 的 --list 输入）；单次跑无分位，分位由 collect 定向重采样提供",
      generated: new Date().toISOString(),
      commit: gitHeadCommit(repoRoot),
      duration_ms: Date.now() - t0,
      total_tests: samples.length,
      skipped_lines: skippedLines,
      go_test_exit: proc.status,
    },
    items: chosen,
  };
  writeFileSync(outPath, JSON.stringify(payload, null, 2) + "\n", "utf8");
  process.stdout.write(`discover: ${samples.length} tests timed, top ${chosen.length} -> ${outPath} (${((Date.now() - t0) / 60000).toFixed(1)} min)\n`);
  for (const item of chosen) process.stdout.write(`  ${String(item.ms).padStart(7)}ms  ${item.package} :: ${item.test}\n`);
}

function cmdCollect(args) {
  const repoRoot = resolve(args.repoRoot ?? DEFAULT_REPO_ROOT);
  const desktopDir = join(repoRoot, "desktop");
  const runs = args.runs ?? 5;
  if (!Number.isInteger(runs) || runs < 1) {
    process.stderr.write("collect: --runs must be a positive integer\n");
    process.exitCode = EXIT_USAGE;
    return;
  }
  const task = args.task ?? "tl1944";
  const timeoutMs = (args.timeoutMin ?? 15) * 60 * 1000;
  const listPath = resolve(args.list ?? join(repoRoot, "tmp", "desktop-slowtests-list.json"));
  let items;
  try {
    const parsed = JSON.parse(readFileSync(listPath, "utf8"));
    items = Array.isArray(parsed.items) ? parsed.items : [];
  } catch (err) {
    process.stderr.write(`collect: cannot read list ${listPath}: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }
  if (items.length === 0) {
    process.stderr.write("collect: list has no items\n");
    process.exitCode = EXIT_USAGE;
    return;
  }

  const entries = {};
  const itemFailures = [];
  const t0 = Date.now();
  for (const item of items) {
    if (!item.package || !item.test) {
      itemFailures.push({ ...item, reason: "list item missing package/test" });
      continue;
    }
    process.stdout.write(`collect: sampling ${item.package} :: ${item.test} x${runs} ...\n`);
    let result;
    try {
      result = sampleOne(desktopDir, item.package, item.test, runs, timeoutMs);
    } catch (err) {
      itemFailures.push({ ...item, reason: err.message });
      continue;
    }
    if (result.samples.length === 0) {
      itemFailures.push({ ...item, reason: `no per-test events (go exit=${result.go_exit}; compile/setup failure?)` });
      process.stdout.write(`collect:   NO SAMPLES (go exit=${result.go_exit})\n`);
      continue;
    }
    const s = summarize(result.samples);
    const key = entryKey(item.package, item.test);
    entries[key] = {
      ...s,
      runs_requested: runs,
      budget_ms: Math.ceil(s.p95_ms * DEFAULT_BUDGET_FACTOR),
      family: familyOf(item.test),
      last_action: result.last_action,
      registered: today(),
      source: `${task} / collect-desktop-slowtests.mjs 实测（-run 锚定 -count=${runs} 定向单跑）`,
    };
    process.stdout.write(`collect:   p50=${s.p50_ms}ms p95=${s.p95_ms}ms n=${s.runs} cv=${s.cv} last=${result.last_action}\n`);
  }

  // 对照测试：估环境争用（治本后应为纯内存断言，P50 << 2s）。
  let control = null;
  const controlTest = args.control ?? DEFAULT_CONTROL_TEST;
  try {
    const c = sampleOne(desktopDir, "reasonix/desktop", controlTest, Math.min(runs, 5), timeoutMs);
    if (c.samples.length) {
      const cs = summarize(c.samples);
      control = { test: controlTest, ...cs, cap_ms: CONTROL_P50_CAP_MS, contention_suspected: cs.p50_ms > CONTROL_P50_CAP_MS };
    }
  } catch (err) {
    control = { test: controlTest, error: err.message };
  }

  const contention = control?.contention_suspected ?? null;
  const note =
    args.note ??
    (contention
      ? "对照测试 P50 超过健康上限：本轮读数受环境争用影响（偏高），建议错峰复测刷新"
      : "对照测试 P50 在健康上限内：本轮读数环境正常（宿主并发构建时段的残余影响仍不可全排除，趋势判断结合 cv 与 prev_* 对照）");

  const result = {
    generated: new Date().toISOString(),
    commit: gitHeadCommit(repoRoot),
    task,
    note,
    control,
    duration_ms: Date.now() - t0,
    entries,
  };
  const outPath = resolve(args.out ?? join(repoRoot, "tmp", "desktop-slowtests-collect-result.json"));
  mkdirSync(dirname(outPath), { recursive: true });
  writeFileSync(
    outPath,
    JSON.stringify({ _meta: { note, generated: result.generated, commit: result.commit, task, control, duration_ms: result.duration_ms, item_failures: itemFailures }, entries }, null, 2) + "\n",
    "utf8",
  );
  process.stdout.write(`collect: ${Object.keys(entries).length} entries, ${itemFailures.length} failures -> ${outPath}\n`);
  if (itemFailures.length) for (const f of itemFailures) process.stdout.write(`  ITEM_FAIL  ${f.package} :: ${f.test}  ${f.reason}\n`);
  if (control) process.stdout.write(`collect: control ${control.test} p50=${control.p50_ms}ms contention_suspected=${control.contention_suspected}\n`);
  process.stdout.write(`collect: note=${note}\n`);

  // merge 进基线（若指定且存在）；首启可 --baseline 指向不存在路径新建。
  const baselinePath = args.baseline ? resolve(args.baseline) : null;
  if (baselinePath) {
    if (existsSync(baselinePath)) {
      const baseline = loadBaseline(baselinePath);
      result.supersededNote = args.note ?? `(superseded by ${result.generated.slice(0, 10)} ${task} collect)`;
      const merged = mergeCollectResultIntoBaseline(baseline, result);
      writeFileSync(baselinePath, JSON.stringify(merged, null, 2) + "\n", "utf8");
      process.stdout.write(`collect: baseline updated -> ${baselinePath} (entries=${Object.keys(merged.entries).length}, history=${merged._meta.history.length})\n`);
    } else {
      const meta = {
        note:
          "tl1944 desktop 域慢测性能预算基线：登记 Top-N 慢测治本后健康口径 P50/P95。known-failures 因慢放行条目（tl1862 登记，治本前病态口径取样）在此逐条有对应实测新口径。check 模式只告警不阻断（本轮先不阻断，转阻断需批次拍板）。",
        generated: result.generated,
        commit: result.commit,
        task,
        action: "init",
        scope: "reasonix/desktop + reasonix/desktop/cmd/windows-resource（desktop 域 Go 顶层测试）",
        method:
          "go test -json 测试级 Elapsed；discover=全包单跑排序取 Top-N；collect=-run 锚定定向单跑 -count=R 重采样，P50/P95 线性插值；口径=定向单跑纯运行时长（不含编译/链接/TestMain setup）；TestMain shell pin 已生效（tl1862 M1 治本）口径",
        runnerFaces: ["collect-desktop-slowtests.mjs (discover/collect/check)"],
        count: Object.keys(entries).length,
        control,
        history: [],
      };
      writeFileSync(baselinePath, JSON.stringify({ _meta: meta, entries }, null, 2) + "\n", "utf8");
      process.stdout.write(`collect: baseline created -> ${baselinePath} (entries=${Object.keys(entries).length})\n`);
    }
  }
}

/**
 * check（趋势告警，先不阻断）：
 *   --from 有采集结果 → 对比基线：本轮 P50/P95 超 budget（entries.budget_ms 或
 *   基线 P95×DEFAULT_BUDGET_FACTOR）打 SLOWTEST_BUDGET_WARN；基线条目本轮缺席
 *   打 SLOWTEST_BUDGET_MISS（防「没跑=没超」假象，语义对齐 known-failures 的
 *   RECOVERED 需实跑前提）。
 *   无 --from → 仅对基线内 prev_* 对比打 WARN（两轮同存于一份基线时）。
 * 恒 exit 0；转阻断需批次拍板（设计文档 §趋势告警）。
 */
export function checkBudgets(baseline, freshEntries, { budgetFactor = DEFAULT_BUDGET_FACTOR } = {}) {
  const warns = [];
  const misses = [];
  for (const [key, entry] of Object.entries(baseline.entries)) {
    const budget = entry.budget_ms ?? Math.round((entry.p95_ms ?? entry.p50_ms) * budgetFactor);
    if (freshEntries) {
      const cur = freshEntries[key];
      if (!cur) {
        misses.push(key);
        continue;
      }
      if (cur.p50_ms > budget) warns.push({ key, metric: "p50", value: cur.p50_ms, budget });
      if (cur.p95_ms > budget) warns.push({ key, metric: "p95", value: cur.p95_ms, budget });
    } else if (entry.prev_p50_ms != null) {
      if (entry.p50_ms > budget) warns.push({ key, metric: "p50", value: entry.p50_ms, budget });
      if (entry.p95_ms > budget) warns.push({ key, metric: "p95", value: entry.p95_ms, budget });
    }
  }
  return { warns, misses };
}

function cmdCheck(args) {
  const baselinePath = resolve(args.baseline ?? DEFAULT_BASELINE);
  let baseline;
  try {
    baseline = loadBaseline(baselinePath);
  } catch (err) {
    process.stderr.write(`collect-desktop-slowtests: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }
  let freshEntries = null;
  if (args.from) {
    try {
      freshEntries = JSON.parse(readFileSync(resolve(args.from), "utf8")).entries ?? {};
    } catch (err) {
      process.stderr.write(`collect-desktop-slowtests: cannot read --from: ${err.message}\n`);
      process.exitCode = EXIT_USAGE;
      return;
    }
  }
  const { warns, misses } = checkBudgets(baseline, freshEntries);
  for (const w of warns) {
    process.stdout.write(`SLOWTEST_BUDGET_WARN  ${w.key}  ${w.metric}=${w.value}ms > budget=${w.budget}ms\n`);
  }
  for (const key of misses) process.stdout.write(`SLOWTEST_BUDGET_MISS  ${key} (not in this round; no-budget implication only)\n`);
  const contention = baseline._meta?.control?.contention_suspected;
  if (contention) process.stdout.write(`SLOWTEST_BUDGET_NOTE  baseline control flagged contention_suspected — prefer off-peak re-collect before acting on warnings\n`);
  process.stdout.write(`check: warn=${warns.length} miss=${misses.length} — 先不阻断（恒 exit 0）；转阻断需批次拍板，见 docs/slowtest-budget-governance.md\n`);
}

function selfTest() {
  const assert = (cond, msg) => {
    if (!cond) {
      process.stderr.write(`self-test FAIL: ${msg}\n`);
      process.exitCode = 1;
    }
  };
  assert(percentile([10], 0.95) === 10, "percentile single");
  assert(percentile([1, 2, 3, 4, 5], 0.5) === 3, "percentile p50 odd");
  assert(percentile([1, 2, 3, 4], 0.5) === 2.5, "percentile p50 even interp");
  assert(Math.abs(percentile([1, 2, 3, 4], 0.95) - 3.85) < 1e-9, "percentile p95 interp (h=2.85 -> 3*0.15+4*0.85, float-tolerant)");
  const events = [
    { Action: "run", Package: "p", Test: "T" },
    { Action: "pass", Package: "p", Test: "T", Elapsed: 1.5 },
    { Action: "pass", Package: "p", Test: "T/sub", Elapsed: 0.5 },
    { Action: "fail", Package: "p", Test: "F", Elapsed: 0.03 },
    { Action: "skip", Package: "p", Test: "S", Elapsed: 0 },
    { Action: "pass", Package: "", Test: "X", Elapsed: 9 },
    { Action: "pass", Package: "p", Elapsed: 9 },
  ];
  const got = topLevelElapsedMs(events);
  assert(got.length === 3, `topLevelElapsedMs filters subtests/non-test events (got ${got.length})`);
  assert(got.find((s) => s.test === "T").ms === 1500, "elapsed sec->ms");
  assert(got.find((s) => s.test === "F").action === "fail", "fail action preserved");
  const tn = topN(
    [
      { package: "a", test: "T1", ms: 100 },
      { package: "b", test: "T2", ms: 200 },
      { package: "a", test: "T3", ms: 200 },
    ],
    2,
  );
  assert(tn.length === 2 && tn[0].test === "T3" && tn[1].test === "T2", "topN desc + stable tie");
  const sum = summarize([100, 200, 300, 400, 5000]);
  assert(sum.runs === 5 && sum.p50_ms === 300 && sum.p95_ms === 4080, `summarize p50/p95 (got p50=${sum.p50_ms} p95=${sum.p95_ms})`);
  assert(sum.min_ms === 100 && sum.max_ms === 5000, "summarize min/max");
  assert(escapeRegExp("TestX (a+b)") === "TestX \\(a\\+b\\)", "escapeRegExp");
  // merge：顶层刷新 + history 追加 + prev_* 叠加 + 条目只增不删 + budget 棘轮
  const base = {
    _meta: { generated: "2026-12-01", commit: "abc", task: "tl1944", count: 1, history: [], control: { p50_ms: 10 } },
    entries: {
      "p::A": { p50_ms: 100, p95_ms: 200, budget_ms: 400 },
      "p::OLD": { p50_ms: 1, p95_ms: 2, budget_ms: 400 },
    },
  };
  const merged = mergeCollectResultIntoBaseline(base, {
    generated: "2026-12-02",
    commit: "def",
    task: "tl1944",
    note: "n",
    control: { p50_ms: 12 },
    supersededNote: "sn",
    entries: {
      "p::A": { p50_ms: 150, p95_ms: 260, budget_ms: 390 },
      "p::B": { p50_ms: 5, p95_ms: 6, budget_ms: 9 },
      "p::OLD": { p50_ms: 1, p95_ms: 2, budget_ms: 500 },
    },
  });
  assert(merged._meta.generated === "2026-12-02" && merged._meta.commit === "def", "merge refreshes top-level");
  assert(merged._meta.history.length === 1 && merged._meta.history[0].generated === "2026-12-01" && merged._meta.history[0].commit === "abc", "merge appends history");
  assert(merged.entries["p::A"].prev_p50_ms === 100 && merged.entries["p::A"].p50_ms === 150, "merge stacks prev_*");
  assert(merged.entries["p::A"].budget_ms === 390, `budget ratchet: fresh tighter wins (got ${merged.entries["p::A"].budget_ms})`);
  assert(merged.entries["p::OLD"].budget_ms === 400, `budget ratchet: keep old when fresh looser (got ${merged.entries["p::OLD"].budget_ms})`);
  assert(merged.entries["p::OLD"] !== undefined, "merge keeps uncovered entries");
  assert(merged.entries["p::B"].prev_p50_ms === undefined && merged.entries["p::B"].budget_ms === 9, "merge does not stack prev on new entry");
  assert(merged._meta.control.p50_ms === 12, "merge refreshes control");
  // checkBudgets
  const b2 = {
    _meta: {},
    entries: {
      "p::ok": { p50_ms: 100, p95_ms: 200 },
      "p::over": { p50_ms: 500, p95_ms: 600 },
      "p::missing": { p50_ms: 1, p95_ms: 2 },
      "p::capped": { p50_ms: 1000, p95_ms: 1100, budget_ms: 1050 },
    },
  };
  const chk = checkBudgets(b2, {
    "p::ok": { p50_ms: 150, p95_ms: 220 },
    "p::over": { p50_ms: 901, p95_ms: 901 },
    "p::capped": { p50_ms: 1000, p95_ms: 1100 },
  });
  assert(chk.misses.length === 1 && chk.misses[0] === "p::missing", "checkBudgets misses");
  assert(chk.warns.some((w) => w.key === "p::over" && w.metric === "p50"), "checkBudgets p50 warn");
  assert(chk.warns.some((w) => w.key === "p::over" && w.metric === "p95"), "checkBudgets p95 warn");
  assert(chk.warns.some((w) => w.key === "p::capped" && w.metric === "p95"), "checkBudgets explicit budget_ms wins over factor");
  assert(!chk.warns.some((w) => w.key === "p::capped" && w.metric === "p50"), "checkBudgets explicit budget below p95 factor");
  assert(!chk.warns.some((w) => w.key === "p::ok"), "checkBudgets within budget");
  if (process.exitCode !== 1) process.stdout.write("collect-desktop-slowtests: self-test OK\n");
}

function main(argv) {
  const args = parseArgs(argv);
  if (args.selfTest) return selfTest();
  if (!args.cmd) {
    process.stdout.write(
      "usage:\n" +
        "  collect-desktop-slowtests.mjs discover --top 18 --out tmp/desktop-slowtests-list.json [--repo-root <dir>]\n" +
        "  collect-desktop-slowtests.mjs collect --list tmp/desktop-slowtests-list.json --runs 5 [--baseline scripts/desktop-slowtest-baseline.json] [--task tlXXXX] [--note ...]\n" +
        "  collect-desktop-slowtests.mjs check --baseline scripts/desktop-slowtest-baseline.json [--from tmp/desktop-slowtests-collect-result.json]\n" +
        "  collect-desktop-slowtests.mjs --self-test\n",
    );
    process.exitCode = EXIT_USAGE;
    return;
  }
  if (args.cmd === "discover") return cmdDiscover(args);
  if (args.cmd === "collect") return cmdCollect(args);
  if (args.cmd === "check") return cmdCheck(args);
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2));
}
