#!/usr/bin/env node
// tl2210 P4：测试文件单协议黑名单形态禁令（tl2202 §三 P4 提案落地）。
//
// Why: js 族 CodeQL 告警 10 条中 9 条落 `__tests__`，三批复发（11-05 #271/#272
// → 11-18 #334/#343/#345/#346 → 12-07 #359 → 12-10 #362），终态配方=白名单
// 恒等断言（tl2176:35）。本门把「测试里用单协议黑名单断言（如
// `!href.startsWith("javascript:")`）」的形态在写时拦住——该形态正是 CodeQL
// js 族告警在测试面的复发源，且 used-in-tests dismiss 的教训=测试形态不该
// 进安全告警流。生产面（组件白名单恒等守卫）不扫。
//
// 机械判据（判据收窄为**否定形态**——复查修正推荐口径，保持空基线纯防复活；
// 宽正则会误红 tl1568/tl1817 两处合法正向断言，复查 5.1 表实证）：
//   形态 A：`!ident.startsWith('javascript:'|'http:'|'data:'`（取反黑名单）
//   形态 B：同行同时出现 startsWith(三黑名单协议) 与 `.not.` / `.toBe(false)`
//           / `.toEqual(false)` / `.toStrictEqual(false)`（expect 负断言）
// 数据位出现 javascript: 字面量（tl2159 攻击样本形态）、白名单恒等断言
// `expect(transform(href)).toBe(href)` 均不匹配——零误报。
//
// 基线：空（全仓实测否定形态 0 命中，2026-12-14；正向断言 2 处
// tl1568-md-image-width.test.tsx:127 / tl1817-mimo-tts.test.tsx:276 为
// data: URI 产出的合法正向断言，不匹配否定形态）。
//
// 扫描面：src/**/*.{test,spec}.{ts,tsx} + scripts/*.test.mjs（前端门自测面）。
// 非测试文件不扫——生产面的单协议守卫（tl2176 白名单配方）是护栏不是复发形态。
//
// 用法：node scripts/check-test-url-scheme.mjs   (from desktop/frontend)
// Exit 0 = clean; exit 1 = blacklist-negation shape in a test file.

import { readdirSync, readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const frontendRoot = resolve(here, "..");

// 形态 A：取反的单协议黑名单 startsWith。
export const NEGATED_STARTS_WITH_RE =
  /!\s*[A-Za-z_$][\w$.]*\.startsWith\(\s*(['"])(javascript:|http:|data:)/;
// 形态 B 的两个因子（同行同现才算）。
export const SCHEME_STARTS_WITH_RE = /\.startsWith\(\s*(['"])(javascript:|http:|data:)/;
export const EXPECT_NEGATION_RE = /\.not\.|\.toBe\(false\)|\.toEqual\(false\)|\.toStrictEqual\(false\)/;

function walkTestSources(dir, out = []) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (entry.name === "node_modules") continue;
      walkTestSources(join(dir, entry.name), out);
    } else if (entry.isFile()) {
      out.push(join(dir, entry.name));
    }
  }
  return out;
}

// Scan one source: hits for both shapes, each with a 1-based line number.
export function scanTestUrlScheme(source) {
  const hits = [];
  const lines = source.split("\n");
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i];
    if (NEGATED_STARTS_WITH_RE.test(line)) {
      hits.push({ line: i + 1, shape: "negated", text: line.trim().slice(0, 160) });
      continue;
    }
    if (SCHEME_STARTS_WITH_RE.test(line) && EXPECT_NEGATION_RE.test(line)) {
      hits.push({ line: i + 1, shape: "expect-negation", text: line.trim().slice(0, 160) });
    }
  }
  return hits;
}

// Test-file collection: src/**/*.{test,spec}.{ts,tsx} + scripts/*.test.mjs.
// The gate's own self-test is excluded by exact name: it embeds synthetic
// violation fixtures by design (guardian fixture, not a candidate violator —
// tl2192 测试面豁免口径同款).
export const SELF_TEST_EXEMPT = ["scripts/check-test-url-scheme.test.mjs"];

export function collectTestFiles(root = frontendRoot) {
  const files = [];
  const srcDir = join(root, "src");
  for (const abs of walkTestSources(srcDir)) {
    if (/\.(test|spec)\.(ts|tsx)$/.test(abs)) files.push(abs);
  }
  const scriptsDir = join(root, "scripts");
  for (const abs of walkTestSources(scriptsDir)) {
    if (/\.test\.mjs$/.test(abs)) files.push(abs);
  }
  return files
    .filter((abs) => {
      const rel = abs.slice(root.length + 1).replace(/\\/g, "/");
      return !SELF_TEST_EXEMPT.includes(rel);
    })
    .sort();
}

export function runChecks(root = frontendRoot) {
  const lines = [];
  let ok = true;
  let scanned = 0;
  for (const abs of collectTestFiles(root)) {
    scanned += 1;
    let source;
    try {
      source = readFileSync(abs, "utf8");
    } catch {
      continue;
    }
    for (const hit of scanTestUrlScheme(source)) {
      ok = false;
      const rel = abs.slice(root.length + 1).replace(/\\/g, "/");
      lines.push(
        `[test-url-scheme] BLACKLIST-NEGATION SHAPE: ${rel}:${hit.line} (${hit.shape} form) — ${hit.text}\n` +
          `  fix: assert the whitelist identity instead (tl2176 recipe, e.g. expect(markdownUrlTransform(href)).toBe(href));\n` +
          `  fixture data with scheme literals is fine — only the negated startsWith assertion shape is banned`,
      );
    }
  }
  if (ok) {
    lines.push(`[test-url-scheme] clean: ${scanned} test file(s) scanned, no single-scheme blacklist negation (empty baseline, tl2202 §三 P4)`);
  }
  return { ok, lines, scanned };
}

function main() {
  const { ok, lines } = runChecks();
  for (const line of lines) console.log(line);
  process.exitCode = ok ? 0 : 1;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  main();
}
