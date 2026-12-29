// tl2574: node --test scripts/merge-point-hint.test.mjs
import assert from "node:assert/strict";
import { execFileSync, spawnSync } from "node:child_process";
import { copyFileSync, mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";

const anchor = { feature: "示例", file: "internal\\demo\\main.go", patterns: ["func main"] };
const output = [
  "HINT[anchor-touch]: 本次改动触及 1 个锚登记文件 / 1 条锚 — 锚字面可能需换代（换锚人工，tl1864 判例；integrity 门红前先知道）：",
  "  internal/demo/main.go",
  "    - 示例 :: func main",
  "HINT[surface]: Go 包改动 → 建议复跑: go test ./internal/demo/...",
  "merge-point-hint: 1 file(s) in range.",
  "",
].join("\n");

// 只在临时仓库注入 CHECKS。用暂存区提供固定 diff，无需提交或依赖当前分支。
function fixture(t, checks) {
  const cwd = mkdtempSync(join(tmpdir(), "merge-point-hint-"));
  t.after(() => rmSync(cwd, { recursive: true, force: true }));
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.startsWith("GIT_")));
  const opts = { cwd, env, encoding: "utf8" };
  execFileSync("git", ["init", "-q"], opts);
  mkdirSync(join(cwd, "internal/demo"), { recursive: true });
  writeFileSync(join(cwd, "internal/demo/main.go"), "package main\n");
  execFileSync("git", ["add", "--", "internal/demo/main.go"], opts);
  const scripts = join(cwd, "scripts");
  mkdirSync(scripts);
  copyFileSync(new URL("./merge-point-hint.mjs", import.meta.url), join(scripts, "merge-point-hint.mjs"));
  writeFileSync(join(scripts, "check-fork-integrity.mjs"), `export const CHECKS = ${JSON.stringify(checks)};`);
  return opts;
}

function hint(opts) {
  return execFileSync(process.execPath, ["scripts/merge-point-hint.mjs", "--repo", ".", "--range", "--cached"], opts);
}

test("无 file 的防回流锚只计入跳过数，文件锚和受影响测试面仍完整输出", (t) => {
  const opts = fixture(t, [{ feature: "已退役", fileMustBeAbsent: "internal/old.go" }, anchor]);
  assert.equal(hint(opts), "HINT[anchor-touch]: 1 项非文件锚已跳过。\n" + output);
});

test("全部为文件锚时保留原输出", (t) => {
  assert.equal(hint(fixture(t, [anchor])), output);
});

test("提示和空差异不拦截，差异读取失败或脚本崩溃必须在汇总报错且禁止 ALL PASS", (t) => {
  const opts = fixture(t, [anchor]);
  const scripts = join(opts.cwd, "scripts");
  copyFileSync(new URL("./merge-point-gate.sh", import.meta.url), join(scripts, "merge-point-gate.sh"));
  // 实质门用临时仓库的空脚本代替，隔离真实前端、绑定和完整性检查。
  const frontend = join(opts.cwd, "desktop/frontend/scripts");
  mkdirSync(frontend, { recursive: true });
  for (const name of ["tsc-test-gate", "check-class-contract", "check-display-consistency"]) {
    writeFileSync(join(frontend, name + ".mjs"), "");
  }
  const bridge = join(scripts, "check-bridge-signatures.mjs");
  writeFileSync(bridge, "");
  const gate = (range = "--cached") => spawnSync("bash", ["scripts/merge-point-gate.sh", range], opts);
  const green = gate();
  assert.equal(green.status, 0, green.stderr || green.stdout);
  assert.ok(green.stdout.includes(output));
  assert.match(green.stdout, /提示门：正常\r?\n==> merge-point gate: ALL PASS/);

  // 只有暂存的文件，没有未暂存差异，也没有可供比较的提交。
  const empty = gate("--");
  assert.equal(empty.status, 0, empty.stderr || empty.stdout);
  assert.match(empty.stdout, /empty diff range/);
  assert.match(empty.stdout, /提示门：正常\r?\n==> merge-point gate: ALL PASS/);

  const unreadable = gate("HEAD~1..HEAD");
  assert.equal(unreadable.status, 1);
  assert.match(unreadable.stderr, /cannot diff range 'HEAD~1\.\.HEAD'/);
  assert.match(unreadable.stdout, /merge-point gate: FAILED — 提示门：无法读取差异（退出码 2，范围 HEAD~1\.\.HEAD）/);
  assert.doesNotMatch(unreadable.stdout, /提示门：正常|nothing to hint|ALL PASS/);

  // 提示正常也不能掩盖已有的实质门失败。
  writeFileSync(bridge, "process.exit(1);");
  const failed = gate("--");
  assert.equal(failed.status, 1);
  assert.match(failed.stdout, /empty diff range/);
  assert.match(failed.stdout, /提示门：正常\r?\n==> merge-point gate: FAILED/);
  writeFileSync(bridge, "");

  for (const [source, code] of [['throw new Error("tl2574");', 1], ["process.exit(23);", 23]]) {
    writeFileSync(join(scripts, "merge-point-hint.mjs"), source);
    const red = gate();
    assert.equal(red.status, 1);
    if (code === 1) assert.match(red.stderr, /Error: tl2574/);
    assert.ok(red.stdout.includes(`merge-point gate: FAILED — 提示门：崩溃（退出码 ${code}）`), red.stdout);
    assert.doesNotMatch(red.stdout, /ALL PASS/);
  }
});
