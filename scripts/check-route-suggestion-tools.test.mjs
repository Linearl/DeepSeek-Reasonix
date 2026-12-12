// check-route-suggestion-tools 冒烟测（node --test scripts/check-route-suggestion-tools.test.mjs；tl2192）。
// 破坏即红双向（只测正向等于没测）：
//   ① 真实仓库根 CLI → 绿（建议面无退役工具引用）
//   ② 合成建议面条目引用退役工具 → 必须红（命中即红红路径）
//   ③ 合成建议面条目只引现存工具（use_capability）→ 不误报（防误杀绿路径）
//   ④ 退役名单 SSOT 缺失/清空 → 必须红（名单是护栏，删行不可静默）
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { parseRetiredTools, runIntegrityChecks, scanSuggestionSource } from "./check-route-suggestion-tools.mjs";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const scriptPath = join(repoRoot, "scripts", "check-route-suggestion-tools.mjs");

const RETIRED_GO = `package tool

// RetiredTools records tools removed from the registry (tl2192).
var RetiredTools = map[string]string{
	"connect_tool_source": "已退役不再注册（TOOL_CONTRACT.md）",
}
`;

function tmpTree(surfaceRel, surfaceSource) {
  const root = mkdtempSync(join(tmpdir(), "route-suggestion-smoke-"));
  const surface = join(root, surfaceRel);
  mkdirSync(dirname(surface), { recursive: true });
  writeFileSync(surface, surfaceSource, "utf8");
  const retired = join(root, "internal/tool/retired.go");
  mkdirSync(dirname(retired), { recursive: true });
  writeFileSync(retired, RETIRED_GO, "utf8");
  return root;
}

test("① 真实仓库根 CLI → 绿：建议面无退役工具引用", () => {
  const run = spawnSync(process.execPath, [scriptPath], { cwd: repoRoot, encoding: "utf8" });
  assert.equal(run.status, 0, `CLI should pass on a clean tree; output: ${run.stdout}${run.stderr}`);
  assert.match(run.stdout, /clean:/, "green run must report the clean line");
  assert.ok(!run.stdout.includes("RETIRED tool suggested"), "green run must not report hits");
});

test("② 建议面引用退役工具 → 必须红（破坏即红主路径）", () => {
  const root = tmpTree(
    "internal/capability/capability.go",
    `package capability

func render() string {
	fmt.Fprintf(&line, "; first call connect_tool_source with source=%q", e.ConnectSource)
	fmt.Fprintf(&line, "; call connect_tool_source(source=%q)", src)
}
`,
  );
  try {
    const { ok, lines } = runIntegrityChecks(root, ["internal/capability/capability.go"]);
    assert.equal(ok, false, "a suggestion naming a retired tool must turn the gate red");
    const hits = lines.filter((l) => l.includes("RETIRED tool suggested"));
    assert.equal(hits.length, 2, `both suggestion shapes must be caught: ${JSON.stringify(lines)}`);
    assert.ok(hits.every((l) => l.includes("connect_tool_source")), "hits must name the retired tool");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("③ 建议面只引现存工具 → 不误报", () => {
  const root = tmpTree(
    "internal/capability/capability.go",
    `package capability

func render() string {
	fmt.Fprintf(&line, "; call use_capability(action=\\"call\\", capability_id=%q)", e.ID)
	fmt.Fprintf(&line, "; first call use_capability with source=%q", e.ConnectSource)
}
`,
  );
  try {
    const { ok, lines } = runIntegrityChecks(root, ["internal/capability/capability.go"]);
    assert.equal(ok, true, `live-tool suggestions must not be killed: ${JSON.stringify(lines)}`);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("④ 退役名单 SSOT 缺失 → 必须红（名单是护栏）", () => {
  const root = mkdtempSync(join(tmpdir(), "route-suggestion-smoke-"));
  try {
    const { ok, lines } = runIntegrityChecks(root, []);
    assert.equal(ok, false, "a missing RetiredTools map must fail the gate");
    assert.ok(lines.some((l) => l.includes("internal/tool/retired.go")), "failure must point at the SSOT file");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑤ 解析器与扫描器单元口径", () => {
  const retired = parseRetiredTools(RETIRED_GO);
  assert.deepEqual(Object.keys(retired), ["connect_tool_source"]);
  const hits = scanSuggestionSource('"; first call connect_tool_source with source=\\"skills\\""');
  assert.equal(hits.length, 1);
  assert.equal(hits[0].tool, "connect_tool_source");
  // 对账查询形态不是建议语句，不命中。
  const reconcile = scanSuggestionSource('if t.Name == "connect_tool_source" {');
  assert.equal(reconcile.length, 0, "reconciliation lookups are not suggestion statements");
});
