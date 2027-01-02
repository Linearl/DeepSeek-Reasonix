// verify-http-probe 单测（node --test scripts/verify-http-probe.test.mjs）。
// 判读面正反双测离线跑：主路径+旁路并存=0；只有旁路（防呆①②）=1；503 越期望=1；
// 空证据=1；无参=2。采点面经 --selftest 桩传输层覆盖，不发真实请求不碰端口。
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const CLI = join(HERE, "verify-http-probe.py");

function run(args) {
  const p = spawnSync("python", [CLI, ...args], { encoding: "utf8", timeout: 60_000 });
  return { rc: p.status ?? 1, out: `${p.stdout ?? ""}${p.stderr ?? ""}` };
}

function writeJson(dir, name, doc) {
  const p = join(dir, name);
  writeFileSync(p, JSON.stringify(doc), "utf8");
  return p;
}

const RULES_INBOX = {
  title: "inbox 投递可用（期望值来源：GC173v2 复验 §二 证据链）",
  bypass_paths: ["/tabs/open"],
  rules: [{
    case: "inbox-200", path_pattern: "/tabs/[^/]+/inbox", method: "GET",
    expect_status: [200], body_contains: "messages", latency_max_ms: 800, primary: true,
  }],
};

test("http-probe --selftest（桩传输层）退出 0", () => {
  const { rc, out } = run(["--selftest"]);
  assert.equal(rc, 0, out);
  assert.match(out, /SELFTEST OK 7 cases/);
});

test("http-probe 判读正测：主路径采点满足 primary → 退出 0", () => {
  const dir = mkdtempSync(join(tmpdir(), "httpprobe-"));
  const ev = writeJson(dir, "ev.json", { records: [
    { path: "/tabs/open", method: "POST", status: 200, body: "", latency_ms: 324 },
    { path: "/tabs/tab_92961f/inbox", method: "GET", status: 200,
      body: "messages ok", latency_ms: 12.5 },
  ] });
  const rules = writeJson(dir, "rules.json", RULES_INBOX);
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 0, out);
  assert.match(out, /SUMMARY pass=3\/3/); // status+body+latency
});

test("http-probe 防呆①②：只有旁路 /tabs/open 采点 → FAIL 退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "httpprobe-"));
  const ev = writeJson(dir, "ev.json", { records: [
    { path: "/tabs/open", method: "POST", status: 200, body: "", latency_ms: 5 },
  ] });
  const rules = writeJson(dir, "rules.json", RULES_INBOX);
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /旁路/);
});

test("http-probe 反测：主路径 503 越期望 → FAIL 退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "httpprobe-"));
  const ev = writeJson(dir, "ev.json", { records: [
    { path: "/tabs/tab_x/inbox", method: "GET", status: 503,
      body: "target desktop controller is unavailable", latency_ms: 2 },
  ] });
  const rules = writeJson(dir, "rules.json", RULES_INBOX);
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /\[FAIL\] inbox-200:status/);
});

test("http-probe 反测：空证据 → 采点无效 FAIL 退出 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "httpprobe-"));
  const ev = writeJson(dir, "ev.json", {});
  const rules = writeJson(dir, "rules.json", RULES_INBOX);
  const { rc, out } = run(["--evidence", ev, "--rules", rules]);
  assert.equal(rc, 1, out);
  assert.match(out, /采点记录为空/);
});

test("http-probe 无参用法退出 2", () => {
  const { rc } = run([]);
  assert.equal(rc, 2);
});
