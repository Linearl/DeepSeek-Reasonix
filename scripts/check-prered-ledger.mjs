#!/usr/bin/env node
// check-prered-ledger.mjs — 预存红台账收敛两门（tl2206 治理件）。
//
// 机制根因（tl2201 测试健康度普查定稿 §结论2 / 提案 T9）：预存红申报（交付
// 报告 / notes 质量账）与机械化登记（known-failures.json / 前端
// runtime-test-baseline.json）两轨脱节——申报不落登记、修了不销笔、计数漂移
// （十四笔随件修清单无单一权威清单，P11 已修未销笔为其活体）。本门把
// 「申报面」与「登记面」缝进同一入口，全部复用两登记表既有校验，不造第二套
// 判定语义、不新增第三本账：
//
//   门1（申报落登记，破坏即红）：release-notes/FORK-*.md（仓内申报面）中提及
//     「预存红/预存失败」的行必须同时带登记指针（known-failures.json /
//     runtime-test-baseline.json / 登记 / registered）或终态标记（已修 / 已收口 /
//     收口 / 已退役 / RECOVERED / 销笔 / 无预存红 / 零预存红）。历史文件（文件名
//     日期 <= 门生效日）豁免——棘轮只向前，不改写历史。边界：本门只看得到仓内
//     面（release-notes）；workspace 侧申报（to-main / handoff 报告）走登记纪律
//     约定，git 看不到的面 git 门管不了，如实声明。
//   门2（修了销笔的静态面）：两登记表静态位置校验合并入口——
//     - known-failures.json：loadRegistry + validateFamilyCaps +
//       validateRegistryLocations（tl1909/tl2104 既有防线；测试删改后残条目=红，
//       逼销笔/退役）
//     - runtime-test-baseline.json：loadBaseline + validateBaseline（tl1909 既有
//       防线；套件文件删改后残条目=红）
//     - 跨表活跃重叠=红（同一红进两本活账=双真相源复发；archived 对照仅提示）。
//   运行时半边（RECOVERED 提示→人工退役）：根模块三腿 + desktop-go 腿的
//     check-known-failures 裁决（tl2206 已接线）+ 前端 run-tests 三态裁决——
//     「修了仍挂着」由运行时每轮提示，本门补齐其静态必须面。
//
// 用法：
//   node scripts/check-prered-ledger.mjs [--repo-root <dir>] [--notes-dir <dir>]
//                                        [--gate-date YYYY-MM-DD]
// 自测：node --test scripts/check-prered-ledger.test.mjs
// 接线：CI lint job 步骤 + node --test 自测（同 fork-integrity / known-failures
// 门先例：门坏先修门）。

import { existsSync, readdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { loadRegistry, validateFamilyCaps, validateRegistryLocations } from "./check-known-failures.mjs";
import { loadBaseline, validateBaseline } from "../desktop/frontend/scripts/runtime-test-baseline.mjs";

const here = dirname(fileURLToPath(import.meta.url));
export const DEFAULT_REPO_ROOT = resolve(here, "..");
export const DEFAULT_NOTES_DIR = join(DEFAULT_REPO_ROOT, "release-notes");
export const DEFAULT_BASELINE_PATH = join(DEFAULT_REPO_ROOT, "desktop", "frontend", "scripts", "runtime-test-baseline.json");
export const DEFAULT_FRONTEND_ROOT = join(DEFAULT_REPO_ROOT, "desktop", "frontend");
export const DEFAULT_GATE_DATE = "2026-12-13"; // tl2206 门生效日（此前 notes=历史基线豁免）

const REGISTRY_POINTERS = ["known-failures.json", "runtime-test-baseline.json", "登记", "registered"];
const CLOSURE_MARKERS = ["已修", "已收口", "收口", "已退役", "RECOVERED", "销笔", "无预存红", "零预存红"];
const DECLARATION_PATTERN = /预存红|预存失败|pre-existing (?:red|failure)/i;
// FORK-1.38.3-20261212-1040.md 形态；无日期文件名不入 enforcing 面（不猜日期）。
const NOTES_FILE_PATTERN = /^FORK-.+-(\d{4})(\d{2})(\d{2})-\d+\.md$/;

/** 文件名日期 → "YYYY-MM-DD"；不匹配返回 null。 */
export function noteFileDate(name) {
  const m = NOTES_FILE_PATTERN.exec(name);
  if (!m) return null;
  return `${m[1]}-${m[2]}-${m[3]}`;
}

/**
 * 门1 纯函数：单文件申报行检查。声明行缺登记指针且缺终态标记 → issue。
 * 文件日期早于 gateDate（含不可解析日期）→ 豁免（返回 []）。
 */
export function checkDeclarations(text, fileName, gateDate) {
  const fileDate = noteFileDate(fileName);
  // 门生效日当天也豁免（<=）：棘轮从次一日期文件起，落地日既有 notes 不回改。
  if (!fileDate || fileDate <= gateDate) return [];
  const issues = [];
  const lines = text.split(/\r?\n/);
  for (let i = 0; i < lines.length; i += 1) {
    const line = lines[i];
    if (!DECLARATION_PATTERN.test(line)) continue;
    const hasPointer = REGISTRY_POINTERS.some((marker) => line.includes(marker));
    // 「候收口/候选收口」= 待收口（非终态），先剔除防「收口」子串误豁免（假
    // 阴性=申报漏网，正是本门要堵的洞；行内并存真终态标记时仍正常触发）。
    const closureScan = line.replace(/候(?:选)?收口/g, "");
    const hasClosure = CLOSURE_MARKERS.some((marker) => closureScan.includes(marker));
    if (!hasPointer && !hasClosure) {
      issues.push({
        code: "DECLARATION_WITHOUT_LEDGER",
        where: `${fileName}:${i + 1}`,
        reason: `预存红申报行缺登记指针或终态标记——申报必须落 known-failures.json / runtime-test-baseline.json（修了必须销笔）`,
      });
    }
  }
  return issues;
}

/** 跨表重叠纯函数：活跃 Go 登记与活跃前端登记指同一支 → 双真相源，红。 */
export function crossRegistryDuplicates(registry, baseline) {
  const issues = [];
  const normalize = (s) => String(s ?? "").toLowerCase().replace(/[_\-.]/g, "");
  for (const entry of registry.entries) {
    const pkg = normalize(entry.package);
    const test = normalize(entry.test);
    if (!test) continue;
    for (const key of Object.keys(baseline.entries)) {
      const stem = normalize(key.replace(/^src\/(?:__tests__|components)\//, "").replace(/\.test\.tsx?$/, ""));
      if (!stem) continue;
      if (test.includes(stem) || pkg.includes(stem)) {
        issues.push({
          code: "CROSS_REGISTRY_DUPLICATE",
          where: `known-failures.json :: ${entry.package} :: ${entry.test}`,
          reason: `同一支红同时挂在 known-failures 活跃登记与前端 baseline（${key}）——双真相源，二选一收敛`,
        });
      }
    }
  }
  return issues;
}

/**
 * 两门合并入口：{ ok, issues[] }。全部复用两登记表既有校验导出，本脚本零私有
 * 判定语义（声明行判定除外——那是门1 的本体）。
 */
export function checkLedger({
  repoRoot = DEFAULT_REPO_ROOT,
  notesDir = DEFAULT_NOTES_DIR,
  gateDate = DEFAULT_GATE_DATE,
  baselinePath = DEFAULT_BASELINE_PATH,
  frontendRoot = DEFAULT_FRONTEND_ROOT,
} = {}) {
  const issues = [];
  const root = resolve(repoRoot);

  // ── 门2a：known-failures 静态三件套 ──────────────────────────────
  let registry = null;
  try {
    registry = loadRegistry(join(root, "scripts", "known-failures.json"));
  } catch (err) {
    issues.push({ code: "KF_LOAD", where: "scripts/known-failures.json", reason: err.message });
  }
  if (registry) {
    const capCheck = validateFamilyCaps(registry);
    for (const issue of capCheck.issues) {
      const label = issue.entry ? `${issue.entry.package} :: ${issue.entry.test ?? "(package-level)"}` : `family:${issue.family ?? "?"}`;
      issues.push({ code: issue.code, where: `scripts/known-failures.json :: ${label}`, reason: issue.reason });
    }
    const locCheck = validateRegistryLocations(registry, root);
    for (const issue of locCheck.issues) {
      const label = issue.entry ? `${issue.entry.package} :: ${issue.entry.test ?? "(package-level)"}` : "(registry)";
      issues.push({ code: "INVALID_KF_LOCATION", where: `scripts/known-failures.json :: ${label}`, reason: issue.reason });
    }
  }

  // ── 门2b：前端 baseline 静态校验 ─────────────────────────────────
  let baseline = null;
  if (existsSync(baselinePath)) {
    try {
      baseline = loadBaseline(baselinePath);
      const check = validateBaseline(baseline, frontendRoot);
      for (const issue of check.issues) {
        issues.push({ code: "BASELINE_INVALID", where: issue.suite ?? "(baseline _meta)", reason: issue.reason });
      }
    } catch (err) {
      issues.push({ code: "BASELINE_LOAD", where: baselinePath, reason: err.message });
    }
  }
  // baseline 文件缺席不红：前端 baseline 属 desktop/frontend 可选防线，仓形
  // 变更（如文件迁移）时由前端门自身 fail-closed 报错，此处不重复断言存在性。

  // ── 门2c：跨表活跃重叠 ──────────────────────────────────────────
  if (registry && baseline) {
    issues.push(...crossRegistryDuplicates(registry, baseline));
  }

  // ── 门1：release-notes 申报行落登记 ──────────────────────────────
  if (existsSync(notesDir)) {
    for (const name of readdirSync(notesDir).sort()) {
      if (!name.endsWith(".md")) continue;
      if (!noteFileDate(name)) continue;
      const text = readFileSync(join(notesDir, name), "utf8");
      issues.push(...checkDeclarations(text, name, gateDate));
    }
  }

  return { ok: issues.length === 0, issues };
}

function main(argv) {
  let repoRoot = DEFAULT_REPO_ROOT;
  let notesDir = DEFAULT_NOTES_DIR;
  let gateDate = DEFAULT_GATE_DATE;
  let baselinePath = DEFAULT_BASELINE_PATH;
  let frontendRoot = DEFAULT_FRONTEND_ROOT;
  for (let i = 0; i < argv.length; i += 1) {
    if (argv[i] === "--repo-root") repoRoot = argv[++i] ?? repoRoot;
    else if (argv[i] === "--notes-dir") notesDir = argv[++i] ?? notesDir;
    else if (argv[i] === "--gate-date") gateDate = argv[++i] ?? gateDate;
    else if (argv[i] === "--baseline") baselinePath = argv[++i] ?? baselinePath;
    else if (argv[i] === "--frontend-root") frontendRoot = argv[++i] ?? frontendRoot;
    else {
      process.stderr.write(`check-prered-ledger: unknown argument ${argv[i]}\n`);
      process.exitCode = 2;
      return;
    }
  }
  const { ok, issues } = checkLedger({ repoRoot, notesDir, gateDate, baselinePath, frontendRoot });
  for (const issue of issues) {
    process.stdout.write(`  ${issue.code}  ${issue.where}: ${issue.reason}\n`);
  }
  process.stdout.write(
    ok
      ? `check-prered-ledger: ok — declarations carry ledger pointers; both registries statically valid (gate-date=${gateDate})\n`
      : `check-prered-ledger: ${issues.length} ledger convergence check(s) failed — declare-to-register, fix-to-retire\n`,
  );
  process.exitCode = ok ? 0 : 1;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main(process.argv.slice(2));
}
