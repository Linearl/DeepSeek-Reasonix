// verify-claims-buildpoint 单测（node --test scripts/verify-claims-buildpoint.test.mjs）。
// 用本仓真实对象库做只读正反双测：正（已滚合件在 HEAD）=0、反（expect-out 已含入
// /expect-in 缺对象/坏构建点）=1。全程 merge-base 对象库查证，不检出不动工作树。
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = resolve(HERE, "..");
const CLI = join(HERE, "verify-claims-buildpoint.py");

function run(args) {
  const p = spawnSync("python", [CLI, ...args], { encoding: "utf8", timeout: 120_000 });
  return { rc: p.status ?? 1, out: `${p.stdout ?? ""}${p.stderr ?? ""}` };
}

function runGit(args) {
  const p = spawnSync("git", ["-C", REPO_ROOT, ...args], { encoding: "utf8" });
  return p.stdout?.trim() ?? "";
}

test("claims --selftest（本仓对象库正反双测）退出 0", () => {
  const { rc, out } = run(["--selftest", "--repo", REPO_ROOT]);
  assert.equal(rc, 0, out);
  assert.match(out, /SELFTEST OK 5 cases/);
});

test("claims 正测：构建点=HEAD、expect-in 已滚合 tl 号 → PASS 退出 0", () => {
  const head = runGit(["rev-parse", "HEAD"]);
  assert.match(head, /^[0-9a-f]{40}$/);
  // HEAD 滚合提交自含 tl2670（cd1932c7db fix(tl2670)），expect-in 必过。
  const { rc, out } = run(["--repo", REPO_ROOT, "--buildpoint", head,
    "--expect-in", "2670", "--mainline", "HEAD"]);
  assert.equal(rc, 0, out);
  assert.match(out, /\[PASS\] in:2670/);
  assert.match(out, /SUMMARY pass=\d+\/\d+/);
});

test("claims 反测：expect-in 不存在的 tl 号 → FAIL 退出 1", () => {
  const head = runGit(["rev-parse", "HEAD"]);
  const { rc, out } = run(["--repo", REPO_ROOT, "--buildpoint", head,
    "--expect-in", "999999", "--mainline", "HEAD"]);
  assert.equal(rc, 1, out);
  assert.match(out, /\[FAIL\] in:999999/);
});

test("claims 反测：坏构建点 → 采点无效 FAIL 退出 1（防呆③）", () => {
  const { rc, out } = run(["--repo", REPO_ROOT,
    "--buildpoint", "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
    "--expect-in", "2670", "--mainline", "HEAD"]);
  assert.equal(rc, 1, out);
  assert.match(out, /\[FAIL\] buildpoint-resolves/);
  assert.match(out, /不是可解析的 commit 对象/);
});

test("claims 无参用法退出 2", () => {
  const { rc } = run([]);
  assert.equal(rc, 2);
});
