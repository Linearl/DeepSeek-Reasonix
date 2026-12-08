#!/usr/bin/env node
// check-known-failures.mjs — 预存红登记制的机械化执行端（2026-11-15 体系补强件①）。
//
// 站规「预存红治理=回归挖矿」要求：红必须登记、新红必须拦、已愈红必须退役。
// 此前清单只存在于 workspace memory 与派单板（跨会话/跨线一致性靠人），
// 本脚本把它落成 in-repo 权威源 scripts/known-failures.json，并在读取
// `go test -json` 输出时做三类判定：
//
//   UNREGISTERED_FAIL  失败且不在清单 → exit 1（新红阻断，防「新红被当预存红放行」）
//   REGISTERED_FAIL    失败且在清单   → 放行，逐条打印（防「已知红被当新回归重复排查」）
//   RECOVERED          清单条目本轮包已实际运行且未见失败 → 提示退役（棘轮向下）
//
// 用法：
//   node scripts/check-known-failures.mjs --from-file gotest.json
//   node scripts/check-known-failures.mjs --registry path/to/known-failures.json
//   node scripts/check-known-failures.mjs --validate-locations [--repo-root <dir>]
//
// 静态可匹配校验（tl1909，防 tl1879 包错位空挂判例）：
//   每条登记必须在声明 Go 包目录内真实存在（package 匹配仓库内 go.mod module
//   前缀且目录含 .go 文件；声明 test 时顶层函数 `func <RootTest>(` 必须在对应包
//   *_test.go 内存在）。默认清单运行 `--from-file` 前自动执行校验，失配即 exit 1。
//
// 语义边界（有意不做）：不做通配匹配（精确 package+test，含 "/" 子测试路径）；
// 不改 go test 本身；skip 视同「未见失败」参与 RECOVERED 提示（提示语义，不阻断）。

import { existsSync, readdirSync, readFileSync, statSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const DEFAULT_REPO_ROOT = resolve(here, "..");
const DEFAULT_REGISTRY = resolve(here, "known-failures.json");

const SKIP_DIRS = new Set([".git", "node_modules", "vendor", "dist", "dist-web", "tmp", "worktrees"]);

export const EXIT_OK = 0;
export const EXIT_UNREGISTERED = 1;
export const EXIT_USAGE = 2;

/** 宽容解析 go test -json 文本：逐行 JSON，非 JSON 行忽略（build 输出可能混流）。 */
export function parseGoTestJSON(text) {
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

function entryKey(entry) {
  return `${entry.package}\x00${entry.test ?? ""}`;
}

/** 加载登记清单：缺文件/坏 JSON/非法 family_caps fail-closed（宁可报错不可静默放行）。 */
export function loadRegistry(path = DEFAULT_REGISTRY) {
  let raw;
  try {
    raw = readFileSync(path, "utf8");
  } catch (err) {
    throw new Error(`known-failures registry unreadable: ${path} (${err.message})`);
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    throw new Error(`known-failures registry is not valid JSON: ${path} (${err.message})`);
  }
  const entries = Array.isArray(parsed.entries) ? parsed.entries : [];
  const seen = new Map();
  for (const entry of entries) {
    if (!entry || typeof entry.package !== "string" || !entry.package) {
      throw new Error(`known-failures registry entry missing "package": ${JSON.stringify(entry)}`);
    }
    const key = entryKey(entry);
    if (seen.has(key)) throw new Error(`known-failures registry duplicate entry: ${key.replace("\x00", " :: ")}`);
    seen.set(key, entry);
  }
  let familyCaps = null;
  if (parsed.family_caps !== undefined) {
    if (!parsed.family_caps || typeof parsed.family_caps !== "object" || Array.isArray(parsed.family_caps)) {
      throw new Error(`known-failures registry "family_caps" must be an object`);
    }
    familyCaps = new Map();
    for (const [family, cap] of Object.entries(parsed.family_caps)) {
      if (!family.trim() || !Number.isInteger(cap) || cap < 0) {
        throw new Error(`known-failures registry invalid family_caps entry "${family}": ${JSON.stringify(cap)}`);
      }
      familyCaps.set(family, cap);
    }
  }
  return { entries, seen, familyCaps };
}

/**
 * 族上限棘轮校验（tl2104，遵循「已知遗留写成上限+新增即红」纪律）：
 * 清单声明 family_caps 时，每条活跃登记必须归属已声明族，且各族实有条目数不得超过
 * family_caps 上限；超限/未声明族/漏标族一律 fail-closed 拦截。
 */
export function validateFamilyCaps(registry) {
  const counts = new Map();
  const issues = [];
  if (!registry.familyCaps) {
    return { ok: true, issues, counts };
  }
  for (const entry of registry.entries) {
    if (typeof entry.family !== "string" || !entry.family.trim()) {
      issues.push({ code: "MISSING_FAMILY", entry, reason: `entry missing required "family" tag while family_caps is enforced` });
      continue;
    }
    if (!registry.familyCaps.has(entry.family)) {
      issues.push({
        code: "UNDECLARED_FAMILY",
        entry,
        reason: `family "${entry.family}" is not declared in family_caps`,
      });
      continue;
    }
    counts.set(entry.family, (counts.get(entry.family) ?? 0) + 1);
  }
  for (const [family, cap] of registry.familyCaps.entries()) {
    const count = counts.get(family) ?? 0;
    if (count > cap) {
      issues.push({
        code: "FAMILY_CAP_EXCEEDED",
        entry: null,
        family,
        reason: `family "${family}" has ${count} entries, exceeding cap ${cap}`,
      });
    }
  }
  return { ok: issues.length === 0, issues, counts };
}

function formatFamilyCapsSummary(registry, counts) {
  if (!registry.familyCaps) return "";
  const parts = [];
  for (const [family, cap] of registry.familyCaps.entries()) {
    parts.push(`${family}:${counts.get(family) ?? 0}/${cap}`);
  }
  return parts.join(",");
}

/**
 * 三类判定。matched 记录命中的清单 key（供 RECOVERED 对减）；
 * ranPackages 收集本轮出现过 run（或 fail）事件的包——只有真实运行过的包
 * 才能谈「已愈」，没跑过的包不进 RECOVERED（防「没跑=绿」假象）。
 *
 * tl1819 修复（真实 go test -json 形态实证 2026-11-26，scratch 必败模块）：
 * 测试失败时 go 会同时发测试级 fail 事件（含 Test）与无 Test 字段的包级
 * 聚合 fail 事件。聚合事件不含新信息——包内任一测试级失败命中清单、或清单
 * 存在该包包级条目时，聚合随包放行；否则（典型=compile/setup fail，零测试
 * 事件）维持独立包级判定。未修复时登记红照样被自家聚合事件拦下，放行语义
 * 失灵（此前零消费方从未暴露）。
 */
export function classify(events, registry) {
  const ranPackages = new Set();
  const failed = []; // {package, test|null}
  for (const event of events) {
    if (typeof event.Package !== "string" || !event.Package) continue;
    switch (event.Action) {
      case "run":
      case "fail":
        ranPackages.add(event.Package);
        break;
      default:
        break;
    }
    if (event.Action === "fail") {
      failed.push({ package: event.Package, test: typeof event.Test === "string" ? event.Test : null });
    }
  }
  const pkgHasMatchedTestFail = new Set();
  for (const failure of failed) {
    if (failure.test === null) continue;
    if (registry.seen.has(`${failure.package}\x00${failure.test}`)) pkgHasMatchedTestFail.add(failure.package);
  }
  const matched = new Set();
  const registered = [];
  const unregistered = [];
  for (const failure of failed) {
    const testKey = `${failure.package}\x00${failure.test ?? ""}`;
    const pkgKey = failure.test === null ? `${failure.package}\x00` : null;
    const registeredFail =
      registry.seen.has(testKey) ||
      (pkgKey !== null && (registry.seen.has(pkgKey) || pkgHasMatchedTestFail.has(failure.package)));
    if (registeredFail) {
      if (registry.seen.has(testKey)) matched.add(testKey);
      else if (pkgKey !== null && registry.seen.has(pkgKey)) matched.add(pkgKey);
      registered.push(failure);
    } else {
      unregistered.push(failure);
    }
  }
  const recovered = registry.entries
    .map((entry) => ({ entry, key: entryKey(entry) }))
    .filter(({ entry, key }) => !matched.has(key) && ranPackages.has(entry.package))
    .map(({ entry }) => entry);
  return { registered, unregistered, recovered, ranPackages };
}

function formatFailure(failure) {
  return failure.test ? `${failure.package} :: ${failure.test}` : `${failure.package} :: (package-level)`;
}

function escapeRegExp(text) {
  return text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** 扫描仓库内 go.mod（最深 3 层），返回按 modulePath 长度降序排列的模块表（最长前缀优先）。 */
export function discoverGoModules(repoRoot = DEFAULT_REPO_ROOT, maxDepth = 3) {
  const modules = [];
  function walk(dir, depth) {
    let entries;
    try {
      entries = readdirSync(dir, { withFileTypes: true });
    } catch {
      return;
    }
    for (const item of entries) {
      if (item.isFile() && item.name === "go.mod") {
        const text = readFileSync(join(dir, item.name), "utf8");
        const match = /^\s*module\s+(\S+)/m.exec(text);
        if (match) {
          modules.push({
            modulePath: match[1].replace(/^["']|["']$/g, ""),
            dir,
            relDir: relative(repoRoot, dir).replaceAll("\\", "/") || ".",
          });
        }
      } else if (item.isDirectory() && depth < maxDepth) {
        if (SKIP_DIRS.has(item.name) || item.name.startsWith("_recycle")) continue;
        walk(join(dir, item.name), depth + 1);
      }
    }
  }
  walk(resolve(repoRoot), 0);
  modules.sort((a, b) => b.modulePath.length - a.modulePath.length);
  return modules;
}

/**
 * 静态可匹配校验（tl1909，防 tl1879 包错位防线空挂）：
 * 核验每条登记的 package 对应真实 Go 包目录（含 *.go），且声明 test 时其顶层
 * 函数（subtest 取 "/" 前首段）在该包 *_test.go 中真实声明。
 */
export function validateRegistryLocations(registry, repoRoot = DEFAULT_REPO_ROOT) {
  const root = resolve(repoRoot);
  const modules = discoverGoModules(root);
  const issues = [];
  if (modules.length === 0) {
    issues.push({ entry: null, reason: `no go.mod found under ${root}` });
    return { ok: false, issues };
  }
  const testFileCache = new Map();
  function readPackageTestSources(pkgDir) {
    if (testFileCache.has(pkgDir)) return testFileCache.get(pkgDir);
    const names = readdirSync(pkgDir);
    const goFiles = names.filter((n) => n.endsWith(".go"));
    const testSources = goFiles
      .filter((n) => n.endsWith("_test.go"))
      .map((n) => readFileSync(join(pkgDir, n), "utf8"));
    const info = { goFiles, testSources };
    testFileCache.set(pkgDir, info);
    return info;
  }

  for (const entry of registry.entries) {
    const matchedMod = modules.find(
      (mod) => entry.package === mod.modulePath || entry.package.startsWith(`${mod.modulePath}/`),
    );
    if (!matchedMod) {
      issues.push({
        entry,
        reason: `package "${entry.package}" does not match any go.mod module prefix (${modules.map((m) => m.modulePath).join(", ")})`,
      });
      continue;
    }
    const suffix = entry.package === matchedMod.modulePath ? "" : entry.package.slice(matchedMod.modulePath.length + 1);
    const pkgDir = suffix ? resolve(matchedMod.dir, suffix) : matchedMod.dir;
    const relPkgDir = relative(root, pkgDir).replaceAll("\\", "/") || ".";
    if (!existsSync(pkgDir) || !statSync(pkgDir).isDirectory()) {
      issues.push({ entry, reason: `package directory does not exist: ${relPkgDir}` });
      continue;
    }
    const { goFiles, testSources } = readPackageTestSources(pkgDir);
    if (goFiles.length === 0) {
      issues.push({ entry, reason: `package directory contains no .go files: ${relPkgDir}` });
      continue;
    }
    if (typeof entry.test === "string" && entry.test.length > 0) {
      const rootTest = entry.test.split("/")[0];
      if (testSources.length === 0) {
        issues.push({ entry, reason: `declared test "${entry.test}" but ${relPkgDir} has no *_test.go files` });
        continue;
      }
      const declPattern = new RegExp(`^func\\s+${escapeRegExp(rootTest)}\\s*\\(`, "m");
      const found = testSources.some((src) => declPattern.test(src));
      if (!found) {
        issues.push({
          entry,
          reason: `test "${rootTest}" (from "${entry.test}") not declared in ${relPkgDir}/*_test.go (possible package mismatch)`,
        });
      }
    }
  }
  return { ok: issues.length === 0, issues };
}

function main(argv) {
  let fromFile = null;
  let registryPath = DEFAULT_REGISTRY;
  let repoRoot = DEFAULT_REPO_ROOT;
  let explicitRepoRoot = false;
  let validateOnly = false;
  let skipLocationValidation = false;
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === "--from-file") fromFile = argv[++i] ?? null;
    else if (argv[i] === "--registry") registryPath = argv[++i] ?? null;
    else if (argv[i] === "--repo-root") {
      repoRoot = argv[++i] ?? null;
      explicitRepoRoot = true;
    } else if (argv[i] === "--validate-locations") validateOnly = true;
    else if (argv[i] === "--no-validate-locations") skipLocationValidation = true;
    else {
      process.stderr.write(`check-known-failures: unknown argument ${argv[i]}\n`);
      process.exitCode = EXIT_USAGE;
      return;
    }
  }
  if (!registryPath || !repoRoot) {
    process.stderr.write("check-known-failures: missing value for --registry or --repo-root\n");
    process.exitCode = EXIT_USAGE;
    return;
  }
  let registry;
  try {
    registry = loadRegistry(registryPath);
  } catch (err) {
    process.stderr.write(`check-known-failures: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }
  const capCheck = validateFamilyCaps(registry);
  if (!capCheck.ok) {
    for (const issue of capCheck.issues) {
      const label = issue.entry ? formatFailure(issue.entry) : `family:${issue.family ?? "?"}`;
      process.stderr.write(`  ${issue.code}  ${label}: ${issue.reason}\n`);
    }
    process.stderr.write(
      `check-known-failures: ${capCheck.issues.length} family cap check(s) failed — keep entries within declared family_caps\n`,
    );
    process.exitCode = EXIT_UNREGISTERED;
    return;
  }
  const capsSummary = formatFamilyCapsSummary(registry, capCheck.counts);
  const shouldValidateLocations =
    validateOnly || (!skipLocationValidation && (explicitRepoRoot || resolve(registryPath) === DEFAULT_REGISTRY));
  if (shouldValidateLocations) {
    const check = validateRegistryLocations(registry, repoRoot);
    if (!check.ok) {
      for (const issue of check.issues) {
        const label = issue.entry ? formatFailure(issue.entry) : "(registry)";
        process.stderr.write(`  INVALID_LOCATION  ${label}: ${issue.reason}\n`);
      }
      process.stderr.write(
        `check-known-failures: ${check.issues.length} registry entry location check(s) failed — fix package/test mapping before gating\n`,
      );
      process.exitCode = EXIT_UNREGISTERED;
      return;
    }
    if (validateOnly) {
      const capSuffix = capsSummary ? ` (family_caps=${capsSummary})` : "";
      process.stdout.write(
        `check-known-failures: all ${registry.entries.length} registry entries statically matched under ${resolve(repoRoot)}${capSuffix}\n`,
      );
      return;
    }
  }
  if (fromFile === null) {
    process.stderr.write("check-known-failures: stdin intake not supported; pass --from-file <go-test-json>\n");
    process.exitCode = EXIT_USAGE;
    return;
  }
  let text;
  try {
    text = readFileSync(fromFile, "utf8");
  } catch (err) {
    process.stderr.write(`check-known-failures: cannot read input: ${err.message}\n`);
    process.exitCode = EXIT_USAGE;
    return;
  }
  const { events, skippedLines } = parseGoTestJSON(text);
  const { registered, unregistered, recovered } = classify(events, registry);

  for (const failure of registered) process.stdout.write(`  REGISTERED_FAIL  ${formatFailure(failure)}\n`);
  for (const entry of recovered) {
    const label = entry.test ? `${entry.package} :: ${entry.test}` : `${entry.package} :: (package-level)`;
    process.stdout.write(`  RECOVERED (candidate for retirement): ${label} registered=${entry.registered ?? "?"} source=${entry.source ?? "?"}\n`);
  }
  if (skippedLines) process.stdout.write(`  (ignored ${skippedLines} non-JSON line(s))\n`);
  const capField = capsSummary ? ` family_caps=${capsSummary}` : "";
  process.stdout.write(
    `  summary: registered_fail=${registered.length} unregistered_fail=${unregistered.length} recovered=${recovered.length} registry=${registry.entries.length}${capField}\n`,
  );
  if (unregistered.length) {
    for (const failure of unregistered) process.stderr.write(`  UNREGISTERED_FAIL  ${formatFailure(failure)}\n`);
    process.stderr.write("  fail: unregistered failures present — register in scripts/known-failures.json or fix before gating\n");
    process.exitCode = EXIT_UNREGISTERED;
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2));
}
