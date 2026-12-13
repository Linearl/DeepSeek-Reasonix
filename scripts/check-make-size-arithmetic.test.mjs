// check-make-size-arithmetic 冒烟测（node --test scripts/check-make-size-arithmetic.test.mjs；tl2210 P2）。
// 破坏即红双向（只测正向等于没测）：
//   ① 真实仓库根 CLI → 绿（46 处红档全在基线，零误报）
//   ② 合成 make([]byte, len(x)+1) 不在基线 → 必须红（命中即红主路径）
//   ③ make([]byte, 0, len(x)+1) cap-hint 形态 → 不误杀（10-05 批实证有效形态）
//   ④ 基线缺失/乱序 → 必须红（fail-closed，govulncheck 形态）
//   ⑤ 基线条目实际消失 → 提示 shrink 退役不红（棘轮向下）
//   ⑥ 嵌套实参与 [] 切分的单元口径（单正则漏检判例形态）
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { classifyMakeArgs, loadBaseline, runChecks, scanMakeCalls, stripGoComments } from "./check-make-size-arithmetic.mjs";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const scriptPath = join(repoRoot, "scripts", "check-make-size-arithmetic.mjs");

const BASELINE_META = {
  _meta: { note: "tl2210 self-test baseline", generated: "2026-12-14", task: "tl2210", action: "test" },
};

function tmpTree(goSource, baselineEntries) {
  const root = mkdtempSync(join(tmpdir(), "make-size-smoke-"));
  const demo = join(root, "internal/agent/demo.go");
  mkdirSync(dirname(demo), { recursive: true });
  writeFileSync(demo, `package agent\n\n${goSource}\n`, "utf8");
  writeBaseline(root, baselineEntries);
  return root;
}

function writeBaseline(root, entries, raw = null) {
  mkdirSync(join(root, "scripts"), { recursive: true });
  const content = raw ?? JSON.stringify({ ...BASELINE_META, entries }, null, 2);
  writeFileSync(join(root, "scripts", "make-size-baseline.json"), content, "utf8");
}

test("① 真实仓库根 CLI → 绿：红档全部登记在基线（零误报）", () => {
  const run = spawnSync(process.execPath, [scriptPath], { cwd: repoRoot, encoding: "utf8" });
  assert.equal(run.status, 0, `CLI should pass with the registered baseline; output: ${run.stdout}${run.stderr}`);
  assert.match(run.stdout, /clean: 46 exact-size arithmetic hit/, "green run must report the clean line");
  assert.ok(!run.stdout.includes("UNREGISTERED"), "green run must not report unregistered hits");
});

test("② make 尺寸位算术不在基线 → 必须红（命中即红主路径）", () => {
  const root = tmpTree("func demo(x []byte) []byte {\n\tbuf := make([]byte, len(x)+1)\n\treturn buf\n}\n", []);
  try {
    const { ok, lines } = runChecks(root, [join(root, "internal/agent/demo.go")]);
    assert.equal(ok, false, "unregistered exact-size arithmetic must turn the gate red");
    assert.ok(lines.some((l) => l.includes("UNREGISTERED exact-size arithmetic") && l.includes("len(x)+1")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("③ cap-hint 形态 make(T, 0, arith) → 不误杀（绿档只计数）", () => {
  const root = tmpTree("func demo(x []byte) []byte {\n\tout := make([]byte, 0, len(x)+1)\n\treturn append(out, x...)\n}\n", []);
  try {
    const { ok, lines } = runChecks(root, [join(root, "internal/agent/demo.go")]);
    assert.equal(ok, true, `proven cap-hint form must stay green: ${JSON.stringify(lines)}`);
    assert.ok(lines.some((l) => /1 cap-hint arithmetic call/.test(l)), "green tier must be counted in the summary");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("④ 基线缺失/乱序/非法 → 必须红（fail-closed）", () => {
  const bare = mkdtempSync(join(tmpdir(), "make-size-smoke-"));
  const missing = runChecks(bare, []);
  assert.equal(missing.ok, false, "missing baseline must fail the gate");
  assert.ok(missing.lines[0].includes("missing"), JSON.stringify(missing.lines));
  rmSync(bare, { recursive: true, force: true });

  const outOfOrder = tmpTree("func demo() {}", [
    { file: "b.go", line: 1, expr: "n+1", reason: "b" },
    { file: "a.go", line: 1, expr: "n+1", reason: "a" },
  ]);
  try {
    const bad = runChecks(outOfOrder, []);
    assert.equal(bad.ok, false, "out-of-order entries must fail the gate");
    assert.ok(bad.lines[0].includes("order"), JSON.stringify(bad.lines));
  } finally {
    rmSync(outOfOrder, { recursive: true, force: true });
  }
});

test("⑤ 基线条目实际消失 → 提示 shrink 退役不红（棘轮向下）", () => {
  const root = tmpTree("func demo(x []byte) []byte {\n\treturn x\n}\n", [
    { file: "internal/agent/demo.go", line: 3, expr: "len(x)+1", reason: "已改写掉的条目" },
  ]);
  try {
    const { ok, lines } = runChecks(root, [join(root, "internal/agent/demo.go")]);
    assert.equal(ok, true, "a shrunk entry is a hint, not a failure");
    assert.ok(lines.some((l) => l.includes("RECOVERED") && l.includes("len(x)+1")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑥ 嵌套实参/[]切分单元口径（单正则漏检判例形态）", () => {
  // git grep 单正则漏检判例：嵌套实参先遇右括号。
  const source = stripGoComments("func demo(b string) []int {\n\tprev := make([]int, len(b)+1)\n\treturn prev\n}\n");
  const hits = scanMakeCalls(source).filter((h) => h.red);
  assert.equal(hits.length, 1, "nested-argument exact arithmetic must be caught");
  assert.equal(hits[0].expr, "len(b)+1");
  // [] {} 感知的顶层逗号切分：类型组内的逗号不切分实参。
  const capHint = classifyMakeArgs(["[]map[string]int", " 0 ", " n+1 "]);
  assert.deepEqual(capHint, { kind: "cap-hint", expr: "n+1" });
  const exact = classifyMakeArgs(["[]byte", " len(b)+1 "]);
  assert.deepEqual(exact, { kind: "exact", expr: "len(b)+1" });
  // 基线加载器单元口径：条目缺 reason 即非法。
  const noReason = mkdtempSync(join(tmpdir(), "make-size-smoke-"));
  writeBaseline(noReason, [{ file: "a.go", line: 1, expr: "n+1" }]);
  try {
    const bad = loadBaseline(noReason);
    assert.match(bad.error, /reason/);
  } finally {
    rmSync(noReason, { recursive: true, force: true });
  }
});
