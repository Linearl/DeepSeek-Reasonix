#!/usr/bin/env node
// check-log-schema.mjs —— tl1979 验收 4 的执行体：docs/OBSERVABILITY_LOG_SCHEMA.md
// 的 feature 标签枚举清单与代码字面量双向一致性校验。
//
//   代码 → 文档：代码里出现清单外的 feature 字面量 = 红（新标签必须登记）；
//   文档 → 代码：清单里的标签在代码中消失 = 红（陈旧清单催清理）。
//
// 提取模式（多行容错）：
//   前端：desktop/frontend/src 下 `reportFrontendLog("<lit>"` 与 turnTrace 的
//         `report("<lit>"`（env 间接层）；
//   Go：  internal/ + desktop/（非 _test）`"feature", "<lit>"`。
//
// 用法：node scripts/check-log-schema.mjs [--repo <仓库根>]（默认本脚本上级目录）。
// 退出码：0 = 一致；1 = 有差异（逐条列出）。

import { readFileSync, readdirSync, statSync } from "node:fs";
import { join } from "node:path";
import { pathToFileURL, fileURLToPath } from "node:url";

const DOC_REL = "docs/OBSERVABILITY_LOG_SCHEMA.md";

function fail(message) {
  process.stderr.write(`check-log-schema: ERROR: ${message}\n`);
  process.exit(1);
}

function listFiles(root, extFilter, skipDirs, acc = []) {
  let st;
  try {
    st = statSync(root);
  } catch {
    return acc;
  }
  if (st.isFile()) {
    if (extFilter.test(root)) acc.push(root);
    return acc;
  }
  if (!st.isDirectory()) return acc;
  for (const name of readdirSync(root)) {
    if (skipDirs.has(name)) continue;
    listFiles(join(root, name), extFilter, skipDirs, acc);
  }
  return acc;
}

// extractFirstStringLiterals 在源码文本里找 `callName(` 后的第一个字符串字面量
// （容忍多行与空白）；返回字面量集合。
function extractCallStringLiterals(text, callName, out) {
  const re = new RegExp(callName + "\\s*\\(\\s*\"([A-Za-z0-9:_-]+)\"", "g");
  let m;
  while ((m = re.exec(text)) !== null) out.add(m[1]);
}

export function extractFeaturesFromSource({ frontendFiles, goFiles }) {
  const frontend = new Set();
  for (const file of frontendFiles) {
    const text = readFileSync(file, "utf8");
    extractCallStringLiterals(text, "reportFrontendLog", frontend);
    extractCallStringLiterals(text, "\\breport", frontend);
  }
  const go = new Set();
  for (const file of goFiles) {
    const text = readFileSync(file, "utf8");
    const re = /"feature",\s*"([A-Za-z0-9:_-]+)"/g;
    let m;
    while ((m = re.exec(text)) !== null) go.add(m[1]);
  }
  return { frontend: [...frontend].sort(), go: [...go].sort() };
}

// parseDocList 从文档的 FEATURE-LIST 区块取标签清单。
export function parseDocList(docText, section) {
  const begin = `<!-- FEATURE-LIST:${section}`;
  const end = `<!-- /FEATURE-LIST:${section} -->`;
  const i = docText.indexOf(begin);
  const j = docText.indexOf(end);
  if (i < 0 || j < 0 || j < i) throw new Error(`文档缺少 FEATURE-LIST:${section} 校验区`);
  const body = docText.slice(i + begin.length, j);
  return body
    .split(/\r?\n/)
    .map((l) => l.trim())
    .filter((l) => l.length > 0 && !l.startsWith("#") && !l.includes("<!--") && !l.includes("-->"));
}

export function checkConsistency(docPath, extracted) {
  const docText = readFileSync(docPath, "utf8");
  const docFrontend = parseDocList(docText, "frontend");
  const docGo = parseDocList(docText, "go");
  const problems = [];
  for (const tag of extracted.frontend) {
    if (!docFrontend.includes(tag)) problems.push(`代码新增前端标签未登记文档：${tag}`);
  }
  for (const tag of docFrontend) {
    if (!extracted.frontend.includes(tag)) problems.push(`文档前端标签在代码中已不存在（陈旧清单）：${tag}`);
  }
  for (const tag of extracted.go) {
    if (!docGo.includes(tag)) problems.push(`代码新增 Go 标签未登记文档：${tag}`);
  }
  for (const tag of docGo) {
    if (!extracted.go.includes(tag)) problems.push(`文档 Go 标签在代码中已不存在（陈旧清单）：${tag}`);
  }
  return { problems, docFrontend, docGo };
}

function main() {
  const argv = process.argv.slice(2);
  let repoRoot = "";
  for (let i = 0; i < argv.length; i++) {
    if (argv[i] === "--repo") repoRoot = argv[++i] ?? "";
    else fail(`未知参数 ${argv[i]}`);
  }
  if (!repoRoot) {
    // 默认：本脚本上级目录（scripts/..）。
    repoRoot = fileURLToPath(new URL("..", import.meta.url)).replace(/[\\/]+$/, "");
  }
  const docPath = join(repoRoot, DOC_REL);
  let docStat;
  try {
    docStat = statSync(docPath);
  } catch {
    fail(`找不到 ${docPath}`);
  }
  if (!docStat.isFile()) fail(`${docPath} 不是文件`);

  const frontendFiles = listFiles(join(repoRoot, "desktop", "frontend", "src"), /\.(ts|tsx)$/, new Set(["node_modules", "__wailsjs", "wailsjs"]));
  const goFiles = [
    ...listFiles(join(repoRoot, "internal"), /\.go$/, new Set(["testdata"])).filter((f) => !_test(f)),
    ...listFiles(join(repoRoot, "desktop"), /\.go$/, new Set(["third_party", "frontend", "node_modules"])).filter((f) => !_test(f)),
  ];
  const extracted = extractFeaturesFromSource({ frontendFiles, goFiles });
  let result;
  try {
    result = checkConsistency(docPath, extracted);
  } catch (err) {
    fail(String(err?.message ?? err));
  }
  if (result.problems.length > 0) {
    process.stderr.write(`check-log-schema: ${result.problems.length} 处不一致：\n`);
    for (const p of result.problems) process.stderr.write(`  - ${p}\n`);
    process.stderr.write("（权威源：docs/OBSERVABILITY_LOG_SCHEMA.md §4；新增/删除 feature 标签必须同步该清单）\n");
    process.exit(1);
  }
  process.stdout.write(
    `check-log-schema: clean（前端 ${result.docFrontend.length} 个、Go ${result.docGo.length} 个标签与文档一致）\n`,
  );
}

function _test(filePath) {
  return /_test\.go$/.test(filePath);
}

const isMain = Boolean(process.argv[1]) && import.meta.url === pathToFileURL(process.argv[1]).href;
if (isMain || process.env.LOG_SCHEMA_FORCE_MAIN === "1") {
  main();
}
