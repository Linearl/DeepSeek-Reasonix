// verify-log-grep 单测（node --test scripts/verify-log-grep.test.mjs）。
// 正反双测：好日志+好判据=0；期望不可能成立判据/空日志/marker 缺锚=1；无参=2。
// 采点形制对照包173-GC173v2真机复验 §二 网关证据链。
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const CLI = join(HERE, "verify-log-grep.py");

function run(args) {
  const p = spawnSync("python", [CLI, ...args], { encoding: "utf8", timeout: 60_000 });
  return { rc: p.status ?? 1, out: `${p.stdout ?? ""}${p.stderr ?? ""}` };
}

const GOOD_LOG = [
  "[gateway] POST /tabs/open -> 200 (324ms)",
  "[gateway] POST /tabs/tab_92961f/inbox -> 409 (2ms)",
  "[gateway] GET /tabs/tab_92961f/inbox -> 503 target desktop controller is unavailable",
  "desktop: session lease acquired on tab bind",
].join("\n");

test("log-grep 正测：租约链判据全过退出 0，计数有界断言生效", () => {
  const dir = mkdtempSync(join(tmpdir(), "loggrep-"));
  const log = join(dir, "gateway.log");
  writeFileSync(log, GOOD_LOG, "utf8");
  const rules = join(dir, "rules.json");
  writeFileSync(rules, JSON.stringify({
    title: "正测",
    marker: "\\[gateway\\]",
    rules: [
      { case: "open-200", pattern: "POST /tabs/open -> 200", expect: "present" },
      { case: "503-出现", pattern: "inbox -> 503", expect: "present", min_count: 1 },
      { case: "租约恰一次", pattern: "lease acquired", expect: "present", min_count: 1, max_count: 1 },
      { case: "无 panic", pattern: "panic", expect: "absent" },
    ],
  }), "utf8");
  const { rc, out } = run(["--log", log, "--rules", rules]);
  assert.equal(rc, 0, out);
  assert.match(out, /SUMMARY pass=5\/5/); // marker + 4 rules
});

test("log-grep 反测：期望不可能成立判据 → FAIL 退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "loggrep-"));
  const log = join(dir, "gateway.log");
  writeFileSync(log, GOOD_LOG, "utf8");
  const rules = join(dir, "rules.json");
  writeFileSync(rules, JSON.stringify({
    rules: [
      { case: "inbox-200", pattern: "inbox -> 200", expect: "present" },
      { case: "无409", pattern: "-> 409", expect: "absent" },
    ],
  }), "utf8");
  const { rc, out } = run(["--log", log, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /\[FAIL\] inbox-200/);
  assert.match(out, /\[FAIL\] 无409/);
});

test("log-grep 防呆①：空日志 absent 不放行 → 退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "loggrep-"));
  const log = join(dir, "empty.log");
  writeFileSync(log, "", "utf8");
  const rules = join(dir, "rules.json");
  writeFileSync(rules, JSON.stringify({
    rules: [{ case: "无错误", pattern: "panic", expect: "absent" }],
  }), "utf8");
  const { rc, out } = run(["--log", log, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /日志为空/);
});

test("log-grep 防呆②：marker 锚点未命中整批判 FAIL → 退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "loggrep-"));
  const log = join(dir, "gateway.log");
  writeFileSync(log, GOOD_LOG, "utf8");
  const rules = join(dir, "rules.json");
  writeFileSync(rules, JSON.stringify({
    marker: "log-level=debug",
    rules: [{ case: "网关在场", pattern: "gateway", expect: "present" }],
  }), "utf8");
  const { rc, out } = run(["--log", log, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /锚点/);
});

test("log-grep 无参用法退出 2", () => {
  const { rc } = run([]);
  assert.equal(rc, 2);
});
