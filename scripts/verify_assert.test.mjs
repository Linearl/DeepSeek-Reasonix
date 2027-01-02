// verify_assert 单测（node --test scripts/verify_assert.test.mjs）。
// 库本体是 Python（采点判读脚本主流语言），沿 check-known-failures.test.mjs
// 惯例由 node --test 驱动 CLI：--selftest 覆盖原语/汇总/退出码/JSON 落盘，
// 另以 verify-log-grep CLI 双向钉退出码语义（0 全过 / 1 有 fail / 2 用法错）。
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const PY = join(HERE, "verify_assert.py");
const GREP = join(HERE, "verify-log-grep.py");

function runPython(file, args) {
  const p = spawnSync("python", [file, ...args], { encoding: "utf8", timeout: 60_000 });
  return { rc: p.status ?? 1, out: `${p.stdout ?? ""}${p.stderr ?? ""}` };
}

test("verify_assert --selftest 全过退出 0", () => {
  const { rc, out } = runPython(PY, ["--selftest"]);
  assert.equal(rc, 0, out);
  assert.match(out, /SELFTEST OK \d+ cases/);
});

test("verify_assert 无参给用法退出 2", () => {
  const { rc, out } = runPython(PY, []);
  assert.equal(rc, 2, out);
});

test("verify-log-grep 退出码语义：全过 0 / 有 fail 1 / 用法 2", () => {
  const dir = mkdtempSync(join(tmpdir(), "verify-assert-"));
  const log = join(dir, "app.log");
  writeFileSync(log, "POST /tabs/open -> 200\nGET /tabs/t1/inbox -> 200\n", "utf8");
  const rulesGood = join(dir, "good.json");
  writeFileSync(
    rulesGood,
    JSON.stringify({ rules: [{ case: "inbox-200", pattern: "inbox -> 200", expect: "present" }] }),
    "utf8",
  );
  const rulesBad = join(dir, "bad.json");
  writeFileSync(
    rulesBad,
    JSON.stringify({ rules: [{ case: "no-panic", pattern: "panic", expect: "absent" }, { case: "inbox-500", pattern: "inbox -> 500", expect: "present" }] }),
    "utf8",
  );
  const logBad = join(dir, "empty.log");
  writeFileSync(logBad, "", "utf8");

  const ok = runPython(GREP, ["--log", log, "--rules", rulesGood]);
  assert.equal(ok.rc, 0, ok.out);
  const bad = runPython(GREP, ["--log", log, "--rules", rulesBad]);
  assert.equal(bad.rc, 1, bad.out);
  const empty = runPython(GREP, ["--log", logBad, "--rules", rulesGood]);
  assert.equal(empty.rc, 1, empty.out);
  assert.match(empty.out, /采点面无效/);
  const usage = runPython(GREP, []);
  assert.equal(usage.rc, 2, usage.out);
});
