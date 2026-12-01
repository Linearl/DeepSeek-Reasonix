#!/usr/bin/env node
// tl1909：前端运行时测试 baseline 门禁核心与动态收缩接口。
//
// 形态对齐仓内两族先例（同族复用，不造第二套判定语义）：
//   1. scripts/tsc-test-baseline.json + tsc-test-gate.mjs（7bece4385a）：
//      JSON 采用 `_meta`（含 count/history 谱系）+ 字母序 `entries`；无自动增项
//      通道，条目只减不增；带 `--self-test`。
//   2. scripts/known-failures.json + check-known-failures.mjs（tl1819 / tl1879）：
//      三态裁决 UNREGISTERED_FAIL（基线外新增红 -> exit 1 阻断）、
//      REGISTERED_FAIL（基线内已知欠账 -> 报告但不中断）、
//      RECOVERED（本轮实跑且已转绿 -> 提示收缩退役，未跑不误报）。
//      另带「声明位置静态可匹配校验」（防 tl1879 登记错位防线空挂）：每条登记须
//      精确指向 desktop/frontend 下真实存在的测试套件文件，且禁止覆盖契约/typecheck 脚本。
//
// 与 tl1908 清偿件动态收缩联动：
//   - 方式 A（按文件/stem 直接收缩，支持 --verify 复跑确认）：
//       node scripts/runtime-test-baseline.mjs shrink --verify --task=tl1908 \
//         --note="heartbeat 批" heartbeat-maxruns heartbeat-reuse-session
//   - 方式 B（按 run-tests / run-ci-tests 产出的 --report-json 自动收缩 RECOVERED）：
//       node scripts/run-tests.mjs --filter=heartbeat --report-json=tmp-report.json
//       node scripts/runtime-test-baseline.mjs shrink --from-report=tmp-report.json \
//         --task=tl1908 --note="heartbeat 批"
//   - 辅助命令：
//       node scripts/runtime-test-baseline.mjs validate [--baseline=<path>]
//       node scripts/runtime-test-baseline.mjs list [--category=<cat>] [--json]
//       node scripts/runtime-test-baseline.mjs --self-test
//
// 边界（non-goals）：不改变单测试独立执行方式（tsx-test.mjs 不读 baseline）；
// 不做覆盖率门禁；不自动往 baseline 增项（只减不增）。

import { spawnSync } from "node:child_process";
import { existsSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { runSuite } from "./tsx-test.mjs";

export const SCRIPT_DIR = dirname(fileURLToPath(import.meta.url));
export const FRONTEND_ROOT = resolve(SCRIPT_DIR, "..");
export const DEFAULT_BASELINE_PATH = join(SCRIPT_DIR, "runtime-test-baseline.json");

// 只允许登记真实前端运行时测试文件（src/__tests__/*.test.ts[x] 与 src/components/*.test.ts[x]），
// 禁止通配符、目录或契约/typecheck 脚本（防止把门禁本体豁免掉）。
export const SUITE_PATH_PATTERN = /^src\/(?:__tests__|components)\/[^/\\*?]+\.test\.tsx?$/;
const BARE_TEST_FILE_PATTERN = /^[^/\\*?]+\.test\.tsx?$/;
const ISO_DATE_PATTERN = /^\d{4}-\d{2}-\d{2}$/;

export function normalizeSuiteKey(rawPath) {
  if (typeof rawPath !== "string") return "";
  let key = rawPath.trim().replaceAll("\\", "/").replace(/^\.\//, "");
  if (BARE_TEST_FILE_PATTERN.test(key)) key = `src/__tests__/${key}`;
  return key;
}

function compareLex(a, b) {
  return a < b ? -1 : a > b ? 1 : 0;
}

/** 加载 baseline JSON：缺文件 / 坏 JSON / 结构非法一律 fail-closed 抛错。 */
export function loadBaseline(baselinePath = DEFAULT_BASELINE_PATH) {
  const resolvedPath = resolve(baselinePath);
  let raw;
  try {
    raw = readFileSync(resolvedPath, "utf8");
  } catch (err) {
    throw new Error(`runtime-test-baseline unreadable: ${resolvedPath} (${err.message})`);
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    throw new Error(`runtime-test-baseline is not valid JSON: ${resolvedPath} (${err.message})`);
  }
  if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
    throw new Error(`runtime-test-baseline root must be a JSON object: ${resolvedPath}`);
  }
  if (!parsed._meta || typeof parsed._meta !== "object" || Array.isArray(parsed._meta)) {
    throw new Error(`runtime-test-baseline missing "_meta" object: ${resolvedPath}`);
  }
  if (!parsed.entries || typeof parsed.entries !== "object" || Array.isArray(parsed.entries)) {
    throw new Error(`runtime-test-baseline missing "entries" object: ${resolvedPath}`);
  }

  const keys = new Set();
  for (const [key, entry] of Object.entries(parsed.entries)) {
    const normalized = normalizeSuiteKey(key);
    if (key !== normalized || !SUITE_PATH_PATTERN.test(key)) {
      throw new Error(`runtime-test-baseline invalid suite key "${key}" (expected canonical src/__tests__/<name>.test.ts[x])`);
    }
    if (keys.has(key)) {
      throw new Error(`runtime-test-baseline duplicate suite key: ${key}`);
    }
    if (!entry || typeof entry !== "object" || Array.isArray(entry)) {
      throw new Error(`runtime-test-baseline entry "${key}" must be an object`);
    }
    if (typeof entry.reason !== "string" || !entry.reason.trim()) {
      throw new Error(`runtime-test-baseline entry "${key}" missing non-empty "reason"`);
    }
    if (typeof entry.registered !== "string" || !ISO_DATE_PATTERN.test(entry.registered)) {
      throw new Error(`runtime-test-baseline entry "${key}" missing valid YYYY-MM-DD "registered"`);
    }
    if (typeof entry.source !== "string" || !entry.source.trim()) {
      throw new Error(`runtime-test-baseline entry "${key}" missing non-empty "source"`);
    }
    if (entry.category !== undefined && (typeof entry.category !== "string" || !entry.category.trim())) {
      throw new Error(`runtime-test-baseline entry "${key}" has invalid "category"`);
    }
    keys.add(key);
  }

  return { path: resolvedPath, data: parsed, entries: parsed.entries, keys };
}

/**
 * 静态可匹配校验（tl1909，防 tl1879 登记错位/悬空防线空挂）：
 * 核验 _meta.count 一致、entries 键严格字母序、且每条登记在 frontendRoot 下精确匹配
 * 真实存在的非空测试文件。
 */
export function validateBaseline(baseline, frontendRoot = FRONTEND_ROOT) {
  const root = resolve(frontendRoot);
  const issues = [];
  const entryKeys = Object.keys(baseline.entries);

  if (typeof baseline.data._meta.count !== "number" || baseline.data._meta.count !== entryKeys.length) {
    issues.push({
      suite: null,
      reason: `_meta.count (${baseline.data._meta.count}) does not match entries length (${entryKeys.length})`,
    });
  }

  for (let i = 1; i < entryKeys.length; i += 1) {
    if (compareLex(entryKeys[i - 1], entryKeys[i]) >= 0) {
      issues.push({
        suite: entryKeys[i],
        reason: `entries keys are not strictly sorted (${entryKeys[i - 1]} >= ${entryKeys[i]})`,
      });
    }
  }

  for (const suite of entryKeys) {
    if (!SUITE_PATH_PATTERN.test(suite)) {
      issues.push({ suite, reason: "suite key does not match canonical runtime test path pattern" });
      continue;
    }
    const fullPath = resolve(root, suite);
    if (!existsSync(fullPath)) {
      issues.push({ suite, reason: `declared test file does not exist: ${suite}` });
      continue;
    }
    let st;
    try {
      st = statSync(fullPath);
    } catch (err) {
      issues.push({ suite, reason: `cannot stat test file: ${err.message}` });
      continue;
    }
    if (!st.isFile() || st.size === 0) {
      issues.push({ suite, reason: `declared test path is not a non-empty file: ${suite}` });
    }
  }

  return { ok: issues.length === 0, issues };
}

export function isRegisteredSuite(suiteKey, baseline) {
  if (!baseline) return false;
  return baseline.keys.has(normalizeSuiteKey(suiteKey));
}

/**
 * 三态裁决：
 *   - registered:   本轮失败且在 baseline 内（已知欠账：报告但不阻断）
 *   - unregistered: 本轮失败且不在 baseline 内（新增红：门禁红，阻断）
 *   - recovered:    在 baseline 内、本轮实际执行且通过（可收缩退役候选；未跑的套件绝不误报）
 */
export function classifyResults(ranSuites, failedSuites, baseline) {
  const ranSet = new Set();
  for (const item of ranSuites) {
    const key = normalizeSuiteKey(typeof item === "string" ? item : item?.key ?? item?.name ?? "");
    if (key) ranSet.add(key);
  }

  const failedMap = new Map();
  for (const item of failedSuites) {
    const rawKey = typeof item === "string" ? item : item?.key ?? item?.name ?? "";
    const key = normalizeSuiteKey(rawKey);
    if (!key) continue;
    const timedOut = Boolean(typeof item === "object" && item?.timedOut);
    failedMap.set(key, { key, timedOut: (failedMap.get(key)?.timedOut ?? false) || timedOut });
    ranSet.add(key);
  }

  const baselineKeys = baseline ? baseline.keys : new Set();
  const registered = [];
  const unregistered = [];
  for (const [key, info] of [...failedMap.entries()].sort(([a], [b]) => compareLex(a, b))) {
    if (baselineKeys.has(key)) registered.push(info);
    else unregistered.push(info);
  }

  const recovered = [...baselineKeys]
    .filter((key) => ranSet.has(key) && !failedMap.has(key))
    .sort(compareLex);

  const passed = [...ranSet]
    .filter((key) => !failedMap.has(key))
    .sort(compareLex);

  return {
    passed,
    registered,
    unregistered,
    recovered,
    blocked: unregistered.length > 0,
    ranCount: ranSet.size,
    baselineTotal: baselineKeys.size,
  };
}

/**
 * 解析收缩目标：支持完整规范路径（src/__tests__/foo.test.tsx）、裸文件名（foo.test.tsx）
 * 或去后缀 stem（foo）。任何未命中或歧义目标均 fail-closed 抛错，防止误删/漏删。
 */
export function resolveShrinkTargets(specs, baseline) {
  const allKeys = Object.keys(baseline.entries);
  const resolved = new Set();

  for (const rawSpec of specs) {
    const spec = String(rawSpec ?? "").trim();
    if (!spec) continue;
    const normalized = normalizeSuiteKey(spec);
    if (baseline.keys.has(normalized)) {
      resolved.add(normalized);
      continue;
    }
    const cleanStem = spec.replaceAll("\\", "/").replace(/^src\/__tests__\//, "").replace(/\.test\.tsx?$/, "");
    const stemHits = allKeys.filter((key) => {
      const file = key.replace(/^src\/(?:__tests__|components)\//, "");
      return file === `${cleanStem}.test.ts` || file === `${cleanStem}.test.tsx`;
    });
    if (stemHits.length === 1) {
      resolved.add(stemHits[0]);
      continue;
    }
    if (stemHits.length > 1) {
      throw new Error(`shrink target "${spec}" is ambiguous (${stemHits.join(", ")}); specify full filename`);
    }
    throw new Error(`shrink target "${spec}" is not registered in baseline (already shrunk or typo)`);
  }

  return [...resolved].sort(compareLex);
}

/** 纯函数收缩：只减不增，同步更新 _meta.count 与 _meta.history，输出确定性排序对象。 */
export function applyShrink(baselineData, targetKeys, options = {}) {
  const currentKeys = Object.keys(baselineData.entries);
  const removeSet = new Set(targetKeys.map(normalizeSuiteKey));
  for (const key of removeSet) {
    if (!Object.prototype.hasOwnProperty.call(baselineData.entries, key)) {
      throw new Error(`cannot shrink unregistered suite: ${key}`);
    }
  }
  const removed = [...removeSet].sort(compareLex);
  const remainingKeys = currentKeys.filter((k) => !removeSet.has(k)).sort(compareLex);
  const nextEntries = {};
  for (const key of remainingKeys) nextEntries[key] = baselineData.entries[key];

  const today = options.date ?? new Date().toISOString().slice(0, 10);
  if (!ISO_DATE_PATTERN.test(today)) {
    throw new Error(`invalid shrink date "${today}" (expected YYYY-MM-DD)`);
  }
  const historyRecord = {
    date: today,
    task: options.task || "tl1908",
    action: "shrink",
    removed: removed.length,
    remaining: remainingKeys.length,
    suites: removed,
    note: options.note || `收缩已清偿测试 ${removed.length} 项`,
  };

  const prevHistory = Array.isArray(baselineData._meta.history) ? baselineData._meta.history : [];
  const nextData = {
    _meta: {
      ...baselineData._meta,
      count: remainingKeys.length,
      history: [...prevHistory, historyRecord],
    },
    entries: nextEntries,
  };

  return {
    nextData,
    removed,
    previousCount: currentKeys.length,
    remainingCount: remainingKeys.length,
  };
}

export function formatBaselineJSON(data) {
  return `${JSON.stringify(data, null, 2)}\n`;
}

/** 打印统一三态报告（供 run-tests.mjs / run-ci-tests.mjs 共同复用）。 */
export function printClassificationReport(prefix, classification, baseline, { showRegisteredList = true } = {}) {
  if (classification.registered.length > 0) {
    console.log(
      `\n${prefix}: ${classification.registered.length} REGISTERED_FAIL (known baseline debt — reported, does NOT fail gate):`,
    );
    if (showRegisteredList) {
      for (const item of classification.registered) {
        const meta = baseline?.entries?.[item.key];
        const cat = meta?.category ? ` [${meta.category}]` : "";
        console.log(`  REGISTERED_FAIL  ${item.key}${item.timedOut ? " (TIMEOUT)" : ""}${cat}`);
      }
    }
  }

  if (classification.recovered.length > 0) {
    console.log(
      `\n${prefix}: ${classification.recovered.length} RECOVERED (baseline entries that ran and PASSED — shrink candidates):`,
    );
    for (const key of classification.recovered) console.log(`  RECOVERED  ${key}`);
    const sampleArgs = classification.recovered.slice(0, 8).join(" ");
    const more = classification.recovered.length > 8 ? ` ... (+${classification.recovered.length - 8} more; prefer --from-report)` : "";
    console.log(`  shrink hint: node scripts/runtime-test-baseline.mjs shrink --task=tl1908 ${sampleArgs}${more}`);
  }

  if (classification.unregistered.length > 0) {
    console.error(
      `\n${prefix}: ${classification.unregistered.length} UNREGISTERED_FAIL (NEW red outside runtime-test-baseline.json — BLOCKING):`,
    );
    for (const item of classification.unregistered) {
      console.error(`  UNREGISTERED_FAIL  ${item.key}${item.timedOut ? " (TIMEOUT)" : ""}`);
    }
    console.error(
      `${prefix}: fix the new failure(s); runtime-test-baseline.json is ratchet-down only (no auto-add).`,
    );
  }

  console.log(
    `\n${prefix}: summary passed=${classification.passed.length} registered_fail=${classification.registered.length} ` +
      `unregistered_fail=${classification.unregistered.length} recovered=${classification.recovered.length} ` +
      `ran=${classification.ranCount} baseline=${classification.baselineTotal}`,
  );
}

/** 构造可供 --report-json 落盘与 shrink --from-report 消费的结构化报告对象。 */
export function buildReportPayload(runner, classification, extra = {}) {
  return {
    runner,
    generatedAt: new Date().toISOString(),
    summary: {
      ran: classification.ranCount,
      passed: classification.passed.length,
      registeredFail: classification.registered.length,
      unregisteredFail: classification.unregistered.length,
      recovered: classification.recovered.length,
      baselineTotal: classification.baselineTotal,
      blocked: classification.blocked,
    },
    passed: classification.passed,
    registered: classification.registered,
    unregistered: classification.unregistered,
    recovered: classification.recovered,
    ...extra,
  };
}

function parseCliArgs(argv) {
  const positionals = [];
  const flags = new Map();
  const valueFlags = new Set(["--baseline", "--frontend-root", "--category", "--from-report", "--task", "--note", "--date"]);
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg.startsWith("--")) {
      const eq = arg.indexOf("=");
      if (eq !== -1) {
        flags.set(arg.slice(0, eq), arg.slice(eq + 1));
      } else if (valueFlags.has(arg)) {
        const next = argv[i + 1];
        if (next === undefined) throw new Error(`missing value for ${arg}`);
        flags.set(arg, next);
        i += 1;
      } else {
        flags.set(arg, true);
      }
    } else {
      positionals.push(arg);
    }
  }
  return { positionals, flags };
}

function main(argv) {
  if (argv.includes("--self-test")) {
    const result = spawnSync(process.execPath, ["--test", join(SCRIPT_DIR, "runtime-test-baseline.test.mjs")], {
      stdio: "inherit",
    });
    return result.status ?? 1;
  }

  let parsed;
  try {
    parsed = parseCliArgs(argv);
  } catch (err) {
    console.error(`runtime-test-baseline: ${err.message}`);
    return 2;
  }
  const { positionals, flags } = parsed;
  const cmd = positionals[0] ?? "validate";
  const baselinePath = flags.get("--baseline") ? resolve(String(flags.get("--baseline"))) : DEFAULT_BASELINE_PATH;
  const frontendRoot = flags.get("--frontend-root") ? resolve(String(flags.get("--frontend-root"))) : FRONTEND_ROOT;

  if (cmd === "validate") {
    let baseline;
    try {
      baseline = loadBaseline(baselinePath);
    } catch (err) {
      console.error(`runtime-test-baseline: ${err.message}`);
      return 1;
    }
    const check = validateBaseline(baseline, frontendRoot);
    if (!check.ok) {
      for (const issue of check.issues) {
        console.error(`  INVALID_BASELINE  ${issue.suite ?? "(_meta)"}: ${issue.reason}`);
      }
      console.error(`runtime-test-baseline: validation failed (${check.issues.length} issue(s))`);
      return 1;
    }
    console.log(`runtime-test-baseline: valid (${baseline.keys.size} entries statically matched under ${frontendRoot})`);
    return 0;
  }

  if (cmd === "list") {
    let baseline;
    try {
      baseline = loadBaseline(baselinePath);
    } catch (err) {
      console.error(`runtime-test-baseline: ${err.message}`);
      return 1;
    }
    const filterCat = flags.get("--category") ? String(flags.get("--category")) : null;
    const items = Object.entries(baseline.entries)
      .filter(([, entry]) => !filterCat || entry.category === filterCat)
      .map(([suite, entry]) => ({ suite, ...entry }));
    if (flags.get("--json")) {
      console.log(JSON.stringify({ count: items.length, total: baseline.keys.size, items }, null, 2));
      return 0;
    }
    const byCategory = new Map();
    for (const item of items) {
      const cat = item.category || "uncategorized";
      byCategory.set(cat, (byCategory.get(cat) ?? 0) + 1);
    }
    console.log(`runtime-test-baseline: ${items.length}/${baseline.keys.size} entries${filterCat ? ` (category=${filterCat})` : ""}`);
    for (const [cat, n] of [...byCategory.entries()].sort(([a], [b]) => compareLex(a, b))) {
      console.log(`  category ${cat}: ${n}`);
    }
    for (const item of items) {
      console.log(`  ${item.suite}  [${item.category || "uncategorized"}]  ${item.reason}`);
    }
    return 0;
  }

  if (cmd === "shrink") {
    let baseline;
    try {
      baseline = loadBaseline(baselinePath);
    } catch (err) {
      console.error(`runtime-test-baseline: ${err.message}`);
      return 1;
    }

    const rawSpecs = positionals.slice(1);
    const fromReport = flags.get("--from-report") ? resolve(String(flags.get("--from-report"))) : null;
    if (fromReport) {
      let report;
      try {
        report = JSON.parse(readFileSync(fromReport, "utf8"));
      } catch (err) {
        console.error(`runtime-test-baseline: cannot read --from-report ${fromReport}: ${err.message}`);
        return 2;
      }
      if (!Array.isArray(report.recovered)) {
        console.error(`runtime-test-baseline: report missing "recovered" array: ${fromReport}`);
        return 2;
      }
      for (const key of report.recovered) rawSpecs.push(key);
    }

    if (rawSpecs.length === 0) {
      if (fromReport) {
        console.log("runtime-test-baseline: shrink skipped — report has 0 recovered suites");
        return 0;
      }
      console.error("usage: node scripts/runtime-test-baseline.mjs shrink <suite...> [--from-report=<json>] [--verify] [--dry-run] [--task=<id>] [--note=<text>]");
      return 2;
    }

    let targets;
    try {
      targets = resolveShrinkTargets(rawSpecs, baseline);
    } catch (err) {
      console.error(`runtime-test-baseline: ${err.message}`);
      return 1;
    }

    if (flags.get("--verify")) {
      const stillFailing = [];
      for (const suite of targets) {
        console.log(`runtime-test-baseline: verifying ${suite} before shrink...`);
        const status = runSuite(resolve(frontendRoot, suite));
        if (status !== 0) stillFailing.push(suite);
      }
      if (stillFailing.length > 0) {
        console.error(`runtime-test-baseline: --verify refused to shrink ${stillFailing.length} suite(s) that still fail:`);
        for (const suite of stillFailing) console.error(`  STILL_RED  ${suite}`);
        return 1;
      }
    }

    let shrunk;
    try {
      shrunk = applyShrink(baseline.data, targets, {
        task: flags.get("--task") ? String(flags.get("--task")) : "tl1908",
        note: flags.get("--note") ? String(flags.get("--note")) : undefined,
        date: flags.get("--date") ? String(flags.get("--date")) : undefined,
      });
    } catch (err) {
      console.error(`runtime-test-baseline: ${err.message}`);
      return 1;
    }

    const nextBaseline = {
      path: baseline.path,
      data: shrunk.nextData,
      entries: shrunk.nextData.entries,
      keys: new Set(Object.keys(shrunk.nextData.entries)),
    };
    const postCheck = validateBaseline(nextBaseline, frontendRoot);
    if (!postCheck.ok) {
      for (const issue of postCheck.issues) {
        console.error(`  INVALID_POST_SHRINK  ${issue.suite ?? "(_meta)"}: ${issue.reason}`);
      }
      console.error("runtime-test-baseline: post-shrink validation failed — refusing to write");
      return 1;
    }

    if (flags.get("--dry-run")) {
      console.log(`runtime-test-baseline: [dry-run] would shrink ${shrunk.removed.length} entries (${shrunk.previousCount} -> ${shrunk.remainingCount}):`);
      for (const key of shrunk.removed) console.log(`  - ${key}`);
      return 0;
    }

    writeFileSync(baseline.path, formatBaselineJSON(shrunk.nextData), "utf8");
    console.log(`runtime-test-baseline: shrunk ${shrunk.removed.length} entries (${shrunk.previousCount} -> ${shrunk.remainingCount}) in ${baseline.path}`);
    for (const key of shrunk.removed) console.log(`  - ${key}`);
    return 0;
  }

  console.error(`runtime-test-baseline: unknown command "${cmd}" (expected: validate | list | shrink | --self-test)`);
  return 2;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  process.exit(main(process.argv.slice(2)));
}
