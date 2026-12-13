// check-codeql-open-alerts 冒烟测（node --test scripts/check-codeql-open-alerts.test.mjs；tl2210 P3）。
// 全部走 --from-file 注入/单元注入，不触网（CI 内不依赖 gh 凭据）。
// 破坏即红双向（只测正向等于没测）：
//   ① 真实仓库根 CLI --from-file 空 open 清单 → 绿（登记表空+origin open=0 现状对账）
//   ② 合成 open 清单+空登记表 → 必须红（UNREGISTERED OPEN 主路径，#370 形态）
//   ③ 登记条目命中且未过期 → 放行；过期 → 必须红（govulncheck 到期回阻断纪律）
//   ④ 登记条目不在 open 清单 → RECOVERED 提示不红（棘轮向下）
//   ⑤ fetch 失败/空输出 → 必须红（fail-closed，拉不到≠无告警）
//   ⑥ 登记表缺字段/乱序 → 必须红 + 解析器单元口径
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { adjudicate, loadRegistry, parseAlertsOutput, runChecks } from "./check-codeql-open-alerts.mjs";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const scriptPath = join(repoRoot, "scripts", "check-codeql-open-alerts.mjs");

function alert(number, rule = "go/allocation-size-overflow", path = "internal/serve/history_delta.go") {
  return { number, rule: { id: rule }, most_recent_instance: { location: { path } } };
}

function tmpRoot(registryEntries) {
  const root = mkdtempSync(join(tmpdir(), "codeql-alerts-smoke-"));
  const reg = {
    _meta: { note: "tl2210 self-test registry", task: "tl2210" },
    entries: registryEntries,
  };
  mkdirSync(join(root, "scripts"), { recursive: true });
  writeFileSync(join(root, "scripts", "codeql-open-alerts.json"), JSON.stringify(reg, null, 2), "utf8");
  return root;
}

test("① 真实仓库根 CLI --from-file 空清单 → 绿（现状对账：origin open=0）", () => {
  const tmp = mkdtempSync(join(tmpdir(), "codeql-alerts-smoke-"));
  // 空输出文件 = fail-closed 红——先验证拉不到/空输出不被误当空清单。
  const emptyFile = join(tmp, "empty.json");
  writeFileSync(emptyFile, "", "utf8");
  const run = spawnSync(process.execPath, [scriptPath, "--from-file", emptyFile], { cwd: repoRoot, encoding: "utf8" });
  assert.equal(run.status, 1, "empty from-file output must fail closed");
  assert.ok(run.stdout.includes("empty output"), run.stdout);
  // 真正的空清单用例：注入字面 "[]"。
  const tmp2 = mkdtempSync(join(tmpdir(), "codeql-alerts-smoke-"));
  const listFile = join(tmp2, "alerts.json");
  writeFileSync(listFile, "[]", "utf8");
  try {
    const clean = spawnSync(process.execPath, [scriptPath, "--from-file", listFile], { cwd: repoRoot, encoding: "utf8" });
    assert.equal(clean.status, 0, `real repo with 0 open alerts must pass; output: ${clean.stdout}${clean.stderr}`);
    assert.match(clean.stdout, /clean: 0 open alert/, clean.stdout);
  } finally {
    rmSync(tmp2, { recursive: true, force: true });
  }
  rmSync(tmp, { recursive: true, force: true });
});

test("② 合成 open 清单+空登记表 → 必须红（UNREGISTERED OPEN，#370 形态）", () => {
  const root = tmpRoot([]);
  try {
    const { ok, lines } = runChecks(root, { alerts: [alert(370)], today: "2026-12-14" });
    assert.equal(ok, false, "an open alert outside the registry must turn the gate red");
    assert.ok(lines.some((l) => l.includes("UNREGISTERED OPEN") && l.includes("#370")), JSON.stringify(lines));
    assert.ok(lines.some((l) => l.includes("document-only closure does not count")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("③ 登记条目命中未过期 → 放行；过期 → 必须红", () => {
  const entry = { number: 370, rule: "go/allocation-size-overflow", path: "internal/serve/history_delta.go", reason: "测试登记", expires: "2027-01-15" };
  const root = tmpRoot([entry]);
  try {
    const pass = runChecks(root, { alerts: [alert(370)], today: "2026-12-14" });
    assert.equal(pass.ok, true, `registered+unexpired must pass: ${JSON.stringify(pass.lines)}`);
    const expired = runChecks(root, { alerts: [alert(370)], today: "2027-01-16" });
    assert.equal(expired.ok, false, "lapsed exemption must turn the gate red");
    assert.ok(expired.lines.some((l) => l.includes("EXPIRED")), JSON.stringify(expired.lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("④ 登记条目已 fixed（不在 open 清单）→ RECOVERED 提示不红", () => {
  const entry = { number: 370, rule: "go/allocation-size-overflow", path: "internal/serve/history_delta.go", reason: "tl2186 销案-待改写", expires: "2027-01-15" };
  const root = tmpRoot([entry]);
  try {
    const { ok, lines } = runChecks(root, { alerts: [], today: "2026-12-14" });
    assert.equal(ok, true, "recovered alert is a shrink hint, not a failure");
    assert.ok(lines.some((l) => l.includes("RECOVERED") && l.includes("#370")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑤ fetch 失败/清单非法 → 必须红（fail-closed）", () => {
  const root = tmpRoot([]);
  try {
    const failed = runChecks(root, { fetchError: "gh api exited 1: bad credentials", alerts: undefined });
    assert.equal(failed.ok, false, "fetch failure must be red");
    assert.ok(failed.lines[0].includes("FETCH FAILED"), JSON.stringify(failed.lines));
    assert.throws(() => parseAlertsOutput(""), Error, "empty output must throw (fail-closed)");
    assert.throws(() => parseAlertsOutput('{"a":1}'), Error, "non-array output must throw");
    const missing = runChecks(root, { alerts: null });
    assert.equal(missing.ok, false, "no alert source must not silently pass");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑥ 登记表缺字段/乱序 → 必须红 + 裁决器单元口径", () => {
  const noExpiry = tmpRoot([{ number: 1, rule: "go/x", path: "a.go", reason: "r" }]);
  try {
    const bad = loadRegistry(noExpiry);
    assert.match(bad.error, /expires/, "missing expires must be rejected (no permanent silences)");
  } finally {
    rmSync(noExpiry, { recursive: true, force: true });
  }
  const unordered = tmpRoot([
    { number: 5, rule: "go/x", path: "a.go", reason: "r", expires: "2027-01-01" },
    { number: 2, rule: "go/y", path: "b.go", reason: "r", expires: "2027-01-01" },
  ]);
  try {
    const bad = loadRegistry(unordered);
    assert.match(bad.error, /order/);
  } finally {
    rmSync(unordered, { recursive: true, force: true });
  }
  // 裁决器：rule/path 漂移=红。
  const entry = { number: 370, rule: "go/allocation-size-overflow", path: "internal/serve/history_delta.go", reason: "r", expires: "2027-01-15" };
  const root = tmpRoot([entry]);
  try {
    const mismatch = runChecks(root, { alerts: [alert(370, "go/x", "elsewhere.go")], today: "2026-12-14" });
    assert.equal(mismatch.ok, false);
    assert.ok(mismatch.lines.some((l) => l.includes("REGISTRY MISMATCH")), JSON.stringify(mismatch.lines));
    // 多条 open 全绿汇总口径。
    const two = tmpRoot([
      { number: 1, rule: "go/a", path: "a.go", reason: "r1", expires: "2027-01-15" },
      { number: 2, rule: "go/b", path: "b.go", reason: "r2", expires: "2027-02-15" },
    ]);
    try {
      const clean = runChecks(two, { alerts: [alert(1, "go/a", "a.go"), alert(2, "go/b", "b.go")], today: "2026-12-14" });
      assert.equal(clean.ok, true, JSON.stringify(clean.lines));
      assert.match(clean.lines.at(-1), /clean: 2 open alert/);
    } finally {
      rmSync(two, { recursive: true, force: true });
    }
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

// adjudicate 直接引用防未使用告警（同文件 ⑥ 已覆盖其行为）。
void adjudicate;
