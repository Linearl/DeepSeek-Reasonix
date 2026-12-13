#!/usr/bin/env node
// tl2210 P2：make 尺寸算术棘轮（tl2202 §三 P2 提案落地）。
//
// Why: allocation 族两代反复（#53-58/#61 → #361 → #370 同文件重开）；
// 「钳制重赋值」形态被实证无效（tl2176 钳制后 #370 仍重开 ≥6 轮重扫），
// 「尺寸位无算术」形态被实证有效（10-05 批 #53-#61 cap-hint 化后 closed
// 不再重开）。本门把教训制度化：exact-size 位出现 +/- 算术即红档（基线
// 豁免制，棘轮向下），cap-hint 位（实证有效形态）只计数不拦。
//
// 机械判据（两档，tl2202 §三 P2 复查修正版）：
//   绿档 cap-hint：make(T, 0, <cap 位>) —— cap 位算术不拦，只随报告计数；
//   红档 exact-size：make(T, <size 位>) 且 size 位含 +/- 算术且非 "0"
//     ——不在基线即红。先分档再测算术（旧伪代码 sizePos=capPos??第二实参
//     会把绿档误判入红档，复查 6.8 修正）。
//
// 提取纪律：不用单正则——类型组尾部 [^,]* 有跨语句吞段缺陷（复查同款
// 正则复现垃圾命中），且 capability_error_coaching.go:484 `make([]int, len(b)+1)`
// 类嵌套形态单正则漏检（git grep 实证漏检，落地双实现对账判例）。本脚本
// 括号配平提取 make( 实参（与 P1 同法），顶层逗号切分感知 [] {} 嵌套，
// 扫描前剥离注释与字符串字面量。
//
// 基线豁免制（四例先例：architecture-baseline/reachability-baseline/
// css-color-ratchet/known-failures）：`const+1` 类可证安全形态走基线
// （零行为变化）；基线缺失/乱序/非法 = 红（fail-closed，govulncheck 形态）；
// 基线条目实际消失 = 提示 shrink 退役不红（棘轮向下）；禁止自动增项。
//
// Usage: node scripts/check-make-size-arithmetic.mjs          (repo root)
//        node scripts/check-make-size-arithmetic.mjs --list   (dump hits JSON, 基线维护用)
// Exit 0 = clean; exit 1 = exact-size arithmetic outside the baseline.

import { readdirSync, readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = process.cwd();
const BASELINE_FILE = "scripts/make-size-baseline.json";

const SKIP_DIRS = new Set([".git", "node_modules", "docs", "docs-site", "release-notes", "tmp", "testdata", ".reasonix"]);
const MAKE_RE = /\bmake\s*\(/g;

function walkGoFiles(dir, out = []) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    if (entry.isDirectory()) {
      if (SKIP_DIRS.has(entry.name)) continue;
      walkGoFiles(join(dir, entry.name), out);
    } else if (entry.isFile() && entry.name.endsWith(".go") && !entry.name.endsWith("_test.go")) {
      out.push(join(dir, entry.name));
    }
  }
  return out;
}

// Strip // line and /* block */ comments and mask string literal contents,
// string-literal aware (so `//` inside a string is not a comment). Reuses the
// P1 extractors' semantics (check-taint-path-barriers.mjs).
export function stripGoComments(source) {
  let out = "";
  let i = 0;
  let inLine = false;
  let inBlock = false;
  let strCh = null;
  while (i < source.length) {
    const ch = source[i];
    const next = source[i + 1];
    if (inLine) {
      if (ch === "\n") {
        inLine = false;
        out += ch;
      }
      i += 1;
      continue;
    }
    if (inBlock) {
      if (ch === "*" && next === "/") {
        inBlock = false;
        i += 2;
        continue;
      }
      if (ch === "\n") out += ch;
      i += 1;
      continue;
    }
    if (strCh) {
      if (strCh !== "`" && ch === "\\") {
        out += "  ";
        i += 2;
        continue;
      }
      out += ch === strCh ? ch : ch === "\n" ? "\n" : " ";
      if (ch === strCh) strCh = null;
      i += 1;
      continue;
    }
    if (ch === "/" && next === "/") {
      inLine = true;
      i += 2;
      continue;
    }
    if (ch === "/" && next === "*") {
      inBlock = true;
      i += 2;
      continue;
    }
    if (ch === '"' || ch === "'" || ch === "`") {
      strCh = ch;
      out += ch;
      i += 1;
      continue;
    }
    out += ch;
    i += 1;
  }
  return out;
}

// Paren/bracket/brace-balanced argument list of the make( call whose "(" sits
// at openIdx, split on top-level commas ( [] {} aware: make([]map[string]int, 0, n) ).
function makeArgs(source, openIdx) {
  let depth = 0;
  const parts = [];
  let start = openIdx + 1;
  for (let i = openIdx; i < source.length; i++) {
    const ch = source[i];
    if (ch === "(" || ch === "[" || ch === "{") depth += 1;
    else if (ch === ")" || ch === "]" || ch === "}") {
      depth -= 1;
      if (depth === 0) {
        parts.push(source.slice(start, i));
        return parts;
      }
    } else if (ch === "," && depth === 1) {
      parts.push(source.slice(start, i));
      start = i + 1;
    }
  }
  parts.push(source.slice(start));
  return parts;
}

export function hasArith(expr) {
  return /[+\-]/.test(expr);
}

// Classify one make( call's arguments. Returns null (not a size-carrying
// make), { kind: "cap-hint", expr } (green tier), or { kind: "exact", expr }
// (red tier when expr carries arithmetic).
export function classifyMakeArgs(args) {
  const trimmed = args.map((a) => a.trim()).filter((a) => a.length > 0);
  if (trimmed.length < 2) return null;
  if (trimmed.length >= 3 && trimmed[1] === "0") {
    return { kind: "cap-hint", expr: trimmed[2] };
  }
  return { kind: "exact", expr: trimmed[1] };
}

// Scan one comment-stripped Go source: every size-carrying make call with the
// file-relative line number.
export function scanMakeCalls(source) {
  const hits = [];
  let inFunc = false;
  for (const m of source.matchAll(MAKE_RE)) {
    const args = makeArgs(source, m.index + m[0].length - 1);
    const classified = classifyMakeArgs(args);
    if (!classified) continue;
    const line = source.slice(0, m.index).split("\n").length;
    const arith = hasArith(classified.expr);
    hits.push({
      line,
      kind: classified.kind,
      expr: classified.expr.replace(/\s+/g, " "),
      arith,
      red: classified.kind === "exact" && arith,
    });
  }
  return hits;
}

function compareEntry(a, b) {
  return a.file === b.file ? a.line - b.line : (a.file < b.file ? -1 : 1);
}

export function loadBaseline(root) {
  const path = resolve(root, BASELINE_FILE);
  let raw;
  try {
    raw = readFileSync(path, "utf8");
  } catch {
    return { error: `${BASELINE_FILE} missing — the ratchet baseline is load-bearing (fail-closed)` };
  }
  let parsed;
  try {
    parsed = JSON.parse(raw);
  } catch (err) {
    return { error: `${BASELINE_FILE} is not valid JSON: ${err.message}` };
  }
  if (!Array.isArray(parsed.entries)) {
    return { error: `${BASELINE_FILE}: entries array missing` };
  }
  for (const e of parsed.entries) {
    if (typeof e.file !== "string" || typeof e.line !== "number" || typeof e.expr !== "string" || typeof e.reason !== "string") {
      return { error: `${BASELINE_FILE}: every entry needs file/line/expr/reason` };
    }
  }
  const sorted = [...parsed.entries].sort(compareEntry);
  for (let i = 0; i < parsed.entries.length; i++) {
    if (parsed.entries[i] !== sorted[i]) {
      return { error: `${BASELINE_FILE}: entries not in (file,line) order — keep the ratchet list reviewed` };
    }
  }
  return { entries: parsed.entries, meta: parsed._meta ?? {} };
}

export function runChecks(root = ROOT, files = null) {
  const baseline = loadBaseline(root);
  if (baseline.error) {
    return { ok: false, lines: [`[make-size-arithmetic] ${baseline.error}`] };
  }

  // Multiset matching: entries with identical file+expr (e.g. three chat_tui
  // preview sites) consume observed hits one-to-one; an occurrence beyond the
  // registered count is a genuinely new hit and turns red.
  const open = new Map();
  for (const entry of baseline.entries) {
    const key = `${entry.file}\u0000${entry.expr}`;
    if (!open.has(key)) open.set(key, []);
    open.get(key).push(entry);
  }

  const goFiles = files ?? walkGoFiles(root);
  const lines = [];
  let ok = true;
  let redHits = 0;
  let capHintArith = 0;
  const consumed = [];

  for (const abs of goFiles) {
    const rel = abs.slice(root.length + 1).replace(/\\/g, "/");
    let source;
    try {
      source = readFileSync(abs, "utf8");
    } catch {
      continue;
    }
    for (const hit of scanMakeCalls(stripGoComments(source))) {
      if (hit.kind === "cap-hint" && hit.arith) capHintArith += 1;
      if (!hit.red) continue;
      redHits += 1;
      const key = `${rel}\u0000${hit.expr}`;
      const queue = open.get(key) ?? [];
      const entry = queue.shift();
      if (!entry) {
        ok = false;
        lines.push(
          `[make-size-arithmetic] UNREGISTERED exact-size arithmetic: ${rel}:${hit.line} — make(..., ${hit.expr})\n` +
            `  fix: make(T, 0, <cap>) cap-hint form (10-05 batch proven shape), or register in ${BASELINE_FILE} with a reason`,
        );
        continue;
      }
      consumed.push(entry);
      if (entry.line !== hit.line) {
        lines.push(`[make-size-arithmetic] drift note: ${rel} baseline line ${entry.line} -> now ${hit.line} (expr matched; not red)`);
      }
    }
  }

  for (const entry of baseline.entries) {
    if (!consumed.includes(entry)) {
      lines.push(
        `[make-size-arithmetic] RECOVERED: ${entry.file} no longer contains make(..., ${entry.expr}) — shrink the baseline entry (ratchet down)`,
      );
    }
  }

  if (ok) {
    lines.push(
      `[make-size-arithmetic] clean: ${redHits} exact-size arithmetic hit(s), all registered; ${capHintArith} cap-hint arithmetic call(s) counted (green tier); baseline ${baseline.entries.length} entr(ies)`,
    );
  }
  return { ok, lines };
}

function main() {
  const root = resolve(process.cwd(), join(fileURLToPath(import.meta.url), "..", ".."));
  if (process.argv.includes("--list")) {
    const goFiles = walkGoFiles(root);
    const hits = [];
    for (const abs of goFiles) {
      const rel = abs.slice(root.length + 1).replace(/\\/g, "/");
      let source;
      try {
        source = readFileSync(abs, "utf8");
      } catch {
        continue;
      }
      for (const hit of scanMakeCalls(stripGoComments(source))) {
        if (hit.red) hits.push({ file: rel, line: hit.line, expr: hit.expr });
      }
    }
    console.log(JSON.stringify(hits, null, 2));
    return;
  }
  const { ok, lines } = runChecks(root);
  for (const line of lines) console.log(line);
  process.exitCode = ok ? 0 : 1;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  main();
}
