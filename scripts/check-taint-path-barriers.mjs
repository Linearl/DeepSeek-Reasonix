#!/usr/bin/env node
// tl2210 P1：path-injection barrier 覆盖门禁（tl2202 §三 P1 提案落地）。
//
// Why: path-injection 五批复发 243 条，复发根因全部是「barrier 缺失或挂在派生
// key」（tl2169 三处=guard 挂派生 key；tl2132R2/session_events=无 barrier）。
// 现有拦截只靠 CodeQL Release 重扫（滞后一轮出包）。本门在写时/合并时点拦
// 「注册函数丢 barrier / guard 挂错标识符」——把发现点左移，不替代 CodeQL
// 语义终审。
//
// SSOT = internal/security/taintentry.go 的 TaintEntryFuncs map
// （登记纪律见该文件头注；tl2192 retired.go SSOT 形态同款）。
//
// 机械判据（从 DotDot 形态 closed 批次真实修法反推，tl2202 §三 P1）：
//   sink 集合 = os.Stat|os.Open|os.OpenFile|os.Create|os.WriteFile|os.MkdirAll|sql.Open
//   guard 集合 = strings.Contains(x, "..") 的 x
//   违例 = 函数体存在 sink 且没有任何 sink 实参标识符 ∈ guard 集合
//   （tl2169 形态：guard 挂 key 而 sink 用 logPath → 精确红）
//
// 已知局限（如实登记，误报控制 (c)）：
//   - guard 分支退出性（是否 return）不在判据内——仓内先例全为
//     `if Contains { return }` 形态，破坏即红测试兜底；
//   - 注册清单漂移（新污点入口未注册）本门不可见——兜底=CodeQL 扫描面
//     照旧 + 新告警即注册（P3 门闭环另一半）；
//   - sink 提取做括号配平（多行 sink 不漏检）且扫描前剥离注释与字符串
//     字面量（注释里提 os.Open / `!strings.Contains(p, "..")` 文档形态
//     不计入，internal/tasklist/db.go:79 先例）。
//
// Usage: node scripts/check-taint-path-barriers.mjs   (from the repo root)
// Exit 0 = clean; exit 1 = a registered taint-entry function lost its barrier.

import { readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = process.cwd();

const TAINT_ENTRY_FILE = "internal/security/taintentry.go";

// Mechanical sink list per tl2202 §三 P1. Keep minimal: a wider list needs a
// re-review of every registered function's barrier shape before it lands.
const SINK_RE = /\b(?:os\.(?:Stat|Open|OpenFile|Create|WriteFile|MkdirAll)|sql\.Open)\s*\(/g;

// The only barrier shape this gate accepts: strings.Contains(<ident>, "..").
// tl2296: <ident> widened to dotted selectors (s.dir / g.path / id.SessionPath)
// — barriered fields are real dataflow variables and their sinks take the same
// selector form; the guard shape itself stays exactly strings.Contains(x, "..").
const GUARD_RE = /strings\.Contains\(\s*([A-Za-z_][\w.]*)\s*,\s*"\.\."\s*\)/g;

// Blank out string literal / rune contents (keep the quote characters and
// line structure) so brace counting in extractFuncBody never sees braces or
// quotes inside literals. Single pass — no cross-literal regex.
export function maskGoLiterals(source) {
  let out = "";
  let i = 0;
  let strCh = null;
  while (i < source.length) {
    const ch = source[i];
    const next = source[i + 1];
    if (strCh) {
      if (strCh !== "`" && ch === "\\") {
        out += "  ";
        i += 2;
        continue;
      }
      if (ch === strCh) {
        strCh = null;
        out += ch;
        i += 1;
        continue;
      }
      out += ch === "\n" ? "\n" : " ";
      i += 1;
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

// Strip // line and /* block */ comments, string-literal aware; literal
// contents stay INTACT (the guard regex must see the ".." literal).
// Braces, sinks and guards inside comments must not count: tasklist/db.go:79
// documents `!strings.Contains(p, "..")` inside a comment, and
// session_load_cache.go prose mentions os.Stat — neither is code.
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
        out += ch + (next ?? "");
        i += 2;
        continue;
      }
      out += ch;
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

// Parse the TaintEntryFuncs map entries out of the SSOT Go source. Returns
// { "file:FuncName": reason }.
export function parseTaintEntryFuncs(goSource) {
  const entries = {};
  const mapStart = goSource.indexOf("var TaintEntryFuncs = map[string]string{");
  if (mapStart === -1) {
    throw new Error("internal/security/taintentry.go: TaintEntryFuncs map not found");
  }
  const rest = goSource.slice(mapStart);
  const end = rest.indexOf("\n}");
  const body = end === -1 ? rest : rest.slice(0, end);
  const rowRe = /"([^"]+)"\s*:\s*"((?:[^"\\]|\\.)*)"/g;
  let m;
  while ((m = rowRe.exec(body)) !== null) {
    entries[m[1]] = m[2];
  }
  if (Object.keys(entries).length === 0) {
    throw new Error("internal/security/taintentry.go: TaintEntryFuncs parsed empty; the registration list is load-bearing");
  }
  return entries;
}

// Extract a function body by brace balancing, starting from the
// `func (recv)? Name(` line. `lines` come from comment-stripped source
// (stripGoComments); literal contents are masked before brace counting so
// braces inside strings never skew the balance. Returns null when the
// function is missing — that is SSOT drift and the gate must turn red, not
// silently pass.
export function extractFuncBody(lines, funcName) {
  const headRe = new RegExp(`^func\\s+(?:\\([^)]*\\)\\s+)?${funcName}\\s*\\(`);
  for (let i = 0; i < lines.length; i++) {
    if (!headRe.test(lines[i])) continue;
    let depth = 0;
    let seen = false;
    const buf = [];
    for (let j = i; j < lines.length; j++) {
      buf.push(lines[j]);
      for (const ch of maskGoLiterals(lines[j])) {
        if (ch === "{") {
          depth += 1;
          seen = true;
        } else if (ch === "}") {
          depth -= 1;
        }
      }
      if (seen && depth <= 0) return buf.join("\n");
    }
    return buf.join("\n");
  }
  return null;
}

// Paren-balanced sink argument extraction: returns the text between the
// parens of the call whose "(" sits at index openIdx.
function balancedArgs(source, openIdx) {
  let depth = 0;
  for (let i = openIdx; i < source.length; i++) {
    const ch = source[i];
    if (ch === "(") depth += 1;
    else if (ch === ")") {
      depth -= 1;
      if (depth === 0) return source.slice(openIdx + 1, i);
    }
  }
  return source.slice(openIdx + 1);
}

// Scan one stripped function body: sinks, guards, and the mechanical verdict.
export function scanTaintFuncBody(body) {
  const guards = new Set();
  for (const m of body.matchAll(GUARD_RE)) guards.add(m[1]);
  const sinks = [];
  for (const m of body.matchAll(SINK_RE)) {
    const openIdx = m.index + m[0].length - 1;
    const args = balancedArgs(body, openIdx);
    const idents = new Set();
    // tl2296: dotted-selector tokens (s.dir / id.SessionPath / filepath.Dir)
    // count as ONE token so barriered fields match their sink arguments
    // verbatim; plain identifiers behave exactly as before.
    for (const id of args.matchAll(/\b[A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*\b/g)) idents.add(id[0]);
    sinks.push({ call: m[0].replace(/\s+/g, " ").trim(), args: args.replace(/\s+/g, " ").trim(), idents: [...idents] });
  }
  const violated = sinks.length > 0 && !sinks.some((s) => s.idents.some((id) => guards.has(id)));
  return { sinks, guards: [...guards], violated };
}

export function runIntegrityChecks(root = ROOT) {
  const ssotPath = resolve(root, TAINT_ENTRY_FILE);
  let entries;
  try {
    entries = parseTaintEntryFuncs(readFileSync(ssotPath, "utf8"));
  } catch (err) {
    return { ok: false, lines: [`[taint-path-barriers] ${TAINT_ENTRY_FILE}: ${err.message}`] };
  }

  const byFile = {};
  for (const [key, reason] of Object.entries(entries)) {
    const sep = key.lastIndexOf(":");
    const file = key.slice(0, sep);
    const funcName = key.slice(sep + 1);
    (byFile[file] ??= []).push({ funcName, reason, key });
  }

  const lines = [];
  let ok = true;
  let checked = 0;
  for (const [rel, funcs] of Object.entries(byFile)) {
    let abs;
    let strippedLines;
    try {
      strippedLines = stripGoComments(readFileSync(resolve(root, rel), "utf8")).split("\n");
    } catch {
      ok = false;
      lines.push(`[taint-path-barriers] MISSING registered source file: ${rel}`);
      continue;
    }
    for (const { funcName, reason, key } of funcs) {
      checked += 1;
      const body = extractFuncBody(strippedLines, funcName);
      if (body === null) {
        ok = false;
        lines.push(`[taint-path-barriers] REGISTERED FUNC NOT FOUND: ${key} — registration drifted from code`);
        continue;
      }
      const { sinks, violated } = scanTaintFuncBody(body);
      if (violated) {
        ok = false;
        const sinkDesc = sinks.map((s) => `${s.call} (${s.args})`).join("; ");
        lines.push(
          `[taint-path-barriers] UNGUARDED SINK: ${key} — barrier basis: ${reason}\n` +
            `  sinks: ${sinkDesc}\n` +
            `  expected a strings.Contains(<sinkArg>, "..") guard on the sink argument (tl2202 §三 P1).`,
        );
      }
    }
  }
  if (ok) {
    lines.push(`[taint-path-barriers] clean: ${checked} registered taint-entry function(s) keep their DotDot barrier (SSOT: ${TAINT_ENTRY_FILE})`);
  }
  return { ok, lines };
}

function main() {
  const { ok, lines } = runIntegrityChecks(resolve(process.cwd(), join(fileURLToPath(import.meta.url), "..", "..")));
  for (const line of lines) console.log(line);
  process.exitCode = ok ? 0 : 1;
}

if (process.argv[1] && fileURLToPath(import.meta.url) === resolve(process.argv[1])) {
  main();
}
