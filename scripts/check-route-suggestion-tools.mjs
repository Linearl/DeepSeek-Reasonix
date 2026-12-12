#!/usr/bin/env node
// tl2192：route 建议面退役工具静态门禁。
//
// Why: route 建议面（<capability-route> 渲染模板、建议词表）与工具注册表是
// 双真相源——工具退役/改名后建议表没回改，宿主继续建议模型调用已不存在的
// 工具（实证：connect_tool_source 已退役不再注册，docs/TOOL_CONTRACT.md，而
// 渲染模板仍产出 "first call connect_tool_source with source=..." 幽灵引导，
// 意见箱 feedback-20261017-055531 早已发现同款）。运行时校验（BuildCatalog
// 对账 + RenderTransientBlock KnownTools 校验，internal/capability）挡住产出；
// 本脚本在提交时拦源头：静态扫描建议面源码中的建议语句工具名引用，比对退役
// 名单，命中即红——「工具退役了但建议表没回改」在 CI 就被拦，不依赖运行时。
//
// 退役名单 SSOT = internal/tool/retired.go 的 RetiredTools map（本脚本解析
// 它，维护纪律见该文件头注释）。
//
// 扫描口径（机械零误报）：
//   只提取「建议语句形态」的工具名引用：
//     - `first call <tool> ...`（first-call 引导）
//     - `call <tool>(`（调用指令模板）
//   对账查询（如 catalog.go 的 `t.Name == "connect_tool_source"` 存在性查询）
//   不匹配上述形态，天然豁免——对账点引用退役名恰恰是修复机制本身。
//   测试文件（*_test.go）不扫：测试断言退役名不出现在产出里，是守护不是建议。
//
// Usage: node scripts/check-route-suggestion-tools.mjs   (from the repo root)
// Exit 0 = clean; exit 1 = retired tool named on the suggestion surface.

import { readFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = process.cwd();

// Route suggestion surface: every file whose source can produce a call
// suggestion aimed at the model. Add a row when a new suggestion surface
// lands. Test files are deliberately excluded (they assert absence).
export const SUGGESTION_SURFACE_FILES = [
  "internal/capability/capability.go",
  "internal/capability/catalog.go",
  "internal/agent/task_registry.go",
];

const RETIRED_LIST_FILE = "internal/tool/retired.go";

// Suggestion-statement shapes. Keep this list minimal and mechanical: a match
// is only a ghost when the named tool is retired; live tools never trip.
const SUGGESTION_PATTERNS = [
  /\bfirst\s+call\s+([A-Za-z_][A-Za-z0-9_]*)/g,
  /\bcall\s+([A-Za-z_][A-Za-z0-9_]*)\s*\(/g,
];

// Parse the RetiredTools map keys out of internal/tool/retired.go. Returns
// { tool: reason }.
export function parseRetiredTools(retiredGoSource) {
  const tools = {};
  const mapStart = retiredGoSource.indexOf("var RetiredTools = map[string]string{");
  if (mapStart === -1) {
    throw new Error("internal/tool/retired.go: RetiredTools map not found");
  }
  const rest = retiredGoSource.slice(mapStart);
  const end = rest.indexOf("\n}");
  const body = end === -1 ? rest : rest.slice(0, end);
  const rowRe = /"([A-Za-z_][A-Za-z0-9_]*)"\s*:\s*"((?:[^"\\]|\\.)*)"/g;
  let m;
  while ((m = rowRe.exec(body)) !== null) {
    tools[m[1]] = m[2];
  }
  if (Object.keys(tools).length === 0) {
    throw new Error("internal/tool/retired.go: RetiredTools map parsed empty; the retirement list is load-bearing");
  }
  return tools;
}

// Scan one file's source for suggestion statements naming retired tools.
export function scanSuggestionSource(source) {
  const hits = [];
  for (const re of SUGGESTION_PATTERNS) {
    re.lastIndex = 0;
    let m;
    while ((m = re.exec(source)) !== null) {
      hits.push({ tool: m[1], statement: m[0].trim() });
    }
  }
  return hits;
}

export function runIntegrityChecks(root = ROOT, files = SUGGESTION_SURFACE_FILES) {
  const retiredListPath = resolve(root, RETIRED_LIST_FILE);
  let retired;
  try {
    retired = parseRetiredTools(readFileSync(retiredListPath, "utf8"));
  } catch (err) {
    return { ok: false, lines: [`[route-suggestion-tools] ${RETIRED_LIST_FILE}: ${err.message}`] };
  }

  const lines = [];
  let ok = true;
  for (const rel of files) {
    const abs = resolve(root, rel);
    let source;
    try {
      source = readFileSync(abs, "utf8");
    } catch {
      ok = false;
      lines.push(`[route-suggestion-tools] MISSING suggestion-surface file: ${rel}`);
      continue;
    }
    for (const hit of scanSuggestionSource(source)) {
      if (retired[hit.tool]) {
        ok = false;
        lines.push(
          `[route-suggestion-tools] RETIRED tool suggested: ${rel} names "${hit.tool}" (${retired[hit.tool]}) — statement: ${hit.statement}`,
        );
      }
    }
  }
  if (ok) {
    lines.push(
      `[route-suggestion-tools] clean: ${files.length} suggestion-surface file(s) reference no retired tool (retired list: ${Object.keys(retired).join(", ")})`,
    );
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
