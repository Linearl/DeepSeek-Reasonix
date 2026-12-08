// check-known-failures 单测（node --test scripts/check-known-failures.test.mjs）。
// 覆盖：go test -json 宽容解析（混流行忽略）/ 三类判定（登记放行·新红阻断·已愈退役提示）/
// 包级失败匹配 / 子测试路径精确匹配 / 重复登记与坏 JSON fail-closed / exit 语义。
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import {
  classify,
  loadRegistry,
  parseGoTestJSON,
  validateFamilyCaps,
  validateRegistryLocations,
} from "./check-known-failures.mjs";

const HERE = dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = resolve(HERE, "..");
const CLI_PATH = join(HERE, "check-known-failures.mjs");

const ev = (action, pkg, test) =>
  JSON.stringify({ Time: "2026-11-15T00:00:00Z", Action: action, Package: pkg, ...(test ? { Test: test } : {}) });

function registryOf(entries) {
  // 经由真实 JSON 路径加载，保证 fail-closed 语义被测到。
  const dir = mkdtempSync(join(tmpdir(), "knownfail-"));
  const path = join(dir, "kf.json");
  writeFileSync(path, JSON.stringify({ entries }), "utf8");
  return loadRegistry(path);
}

test("parseGoTestJSON 忽略非 JSON 混流行并统计", () => {
  const text = [ev("run", "p1", "TestA"), "build output noise", "", ev("pass", "p1", "TestA"), "{broken json"].join("\n");
  const { events, skippedLines } = parseGoTestJSON(text);
  assert.equal(events.length, 2);
  assert.equal(skippedLines, 2);
});

test("未登记失败 → unregistered（新红阻断）", () => {
  const reg = registryOf([]);
  const { events } = parseGoTestJSON([ev("run", "pkg/x", "TestNew"), ev("fail", "pkg/x", "TestNew")].join("\n"));
  const result = classify(events, reg);
  assert.equal(result.unregistered.length, 1);
  assert.equal(result.registered.length, 0);
  assert.deepEqual(result.unregistered[0], { package: "pkg/x", test: "TestNew" });
});

test("登记失败 → registered（放行）", () => {
  const reg = registryOf([{ package: "pkg/x", test: "TestOld", reason: "r", registered: "2026-11-15", source: "tl1" }]);
  const { events } = parseGoTestJSON([ev("run", "pkg/x", "TestOld"), ev("fail", "pkg/x", "TestOld")].join("\n"));
  const result = classify(events, reg);
  assert.equal(result.registered.length, 1);
  assert.equal(result.unregistered.length, 0);
});

// tl1819 修复用例：真实 go test -json 对失败包发双事件（测试级 + 包级聚合，
// scratch 必败模块实证 2026-11-26）。聚合事件不得把登记红重新拦下。
test("真实 go 形态：测试级登记红 + 包级聚合 → 放行（tl1819 修复）", () => {
  const reg = registryOf([{ package: "pkg/x", test: "TestOld", reason: "r", registered: "d", source: "s" }]);
  const events = parseGoTestJSON(
    [ev("run", "pkg/x", "TestOld"), ev("fail", "pkg/x", "TestOld"), ev("fail", "pkg/x")].join("\n"),
  ).events;
  const result = classify(events, reg);
  assert.equal(result.registered.length, 2); // 测试级 + 包级聚合都归放行
  assert.equal(result.unregistered.length, 0);
});

test("真实 go 形态：包级聚合不能替未登记的测试红遮掩", () => {
  const reg = registryOf([{ package: "pkg/x", test: "TestOld", reason: "r", registered: "d", source: "s" }]);
  const events = parseGoTestJSON(
    [
      ev("fail", "pkg/x", "TestOld"),
      ev("run", "pkg/x", "TestNewRed"),
      ev("fail", "pkg/x", "TestNewRed"),
      ev("fail", "pkg/x"),
    ].join("\n"),
  ).events;
  const result = classify(events, reg);
  assert.equal(result.registered.length, 2);
  assert.equal(result.unregistered.length, 1);
  assert.equal(result.unregistered[0].test, "TestNewRed");
});

test("子测试路径精确匹配，父名不吞子名", () => {
  const reg = registryOf([{ package: "pkg/x", test: "TestOld/Sub", reason: "r", registered: "d", source: "s" }]);
  const events = parseGoTestJSON(ev("fail", "pkg/x", "TestOld/Sub")).events;
  assert.equal(classify(events, reg).registered.length, 1);
  const other = parseGoTestJSON(ev("fail", "pkg/x", "TestOld/Other")).events;
  assert.equal(classify(other, reg).unregistered.length, 1);
});

test("包级失败（无 Test）匹配 test 省略的条目", () => {
  const reg = registryOf([{ package: "pkg/y", reason: "compile fail", registered: "d", source: "s" }]);
  const events = parseGoTestJSON(ev("fail", "pkg/y")).events;
  const result = classify(events, reg);
  assert.equal(result.registered.length, 1);
  assert.equal(result.unregistered.length, 0);
});

test("已愈提示：包实际运行过且未复失败 → recovered；没跑过 → 不提示", () => {
  const reg = registryOf([{ package: "pkg/z", test: "TestHealed", reason: "r", registered: "d", source: "s" }]);
  const ran = parseGoTestJSON([ev("run", "pkg/z", "TestHealed"), ev("pass", "pkg/z", "TestHealed")].join("\n")).events;
  assert.equal(classify(ran, reg).recovered.length, 1);
  const notRan = parseGoTestJSON(ev("run", "pkg/other", "TestX")).events;
  assert.equal(classify(notRan, reg).recovered.length, 0);
});

test("同一登记失败一次即 matched，重复 fail 事件不产生幽灵 recovered", () => {
  const reg = registryOf([{ package: "pkg/z", test: "TestStillRed", reason: "r", registered: "d", source: "s" }]);
  const events = parseGoTestJSON([ev("run", "pkg/z", "TestStillRed"), ev("fail", "pkg/z", "TestStillRed"), ev("fail", "pkg/z", "TestStillRed")].join("\n")).events;
  const result = classify(events, reg);
  assert.equal(result.registered.length, 2); // 两个 fail 事件都归类 registered
  assert.equal(result.recovered.length, 0);
});

test("registry fail-closed：坏 JSON / 重复条目 / 缺 package 均抛错", () => {
  const dir = mkdtempSync(join(tmpdir(), "knownfail-bad-"));
  const path = join(dir, "kf.json");
  writeFileSync(path, "{not json", "utf8");
  assert.throws(() => loadRegistry(path), /not valid JSON/);
  writeFileSync(path, JSON.stringify({ entries: [{ package: "a", test: "T" }, { package: "a", test: "T" }] }), "utf8");
  assert.throws(() => loadRegistry(path), /duplicate entry/);
  writeFileSync(path, JSON.stringify({ entries: [{ test: "T" }] }), "utf8");
  assert.throws(() => loadRegistry(path), /missing "package"/);
});

// tl1909 静态可匹配校验：真仓 known-failures.json 全量条目须能在声明 Go 包位置匹配到。
test("in-repo scripts/known-failures.json 全部条目在声明 Go 包位置静态可匹配（防 tl1879 包错位空挂）", () => {
  const reg = loadRegistry();
  const check = validateRegistryLocations(reg, REPO_ROOT);
  assert.equal(check.ok, true, check.issues.map((i) => `${i.entry?.package}::${i.entry?.test ?? "(pkg)"}: ${i.reason}`).join("\n"));
});

test("静态可匹配校验破坏即红：包错位 / 缺模块前缀 / 函数不存在均拦截，子测试匹配顶层函数放行", () => {
  const root = mkdtempSync(join(tmpdir(), "knownfail-loc-"));
  writeFileSync(join(root, "go.mod"), "module example/app\n\ngo 1.24\n", "utf8");
  mkdirSync(join(root, "internal", "control"), { recursive: true });
  writeFileSync(join(root, "internal", "control", "shell.go"), "package control\n", "utf8");
  writeFileSync(join(root, "internal", "control", "shell_test.go"), "package control\nfunc TestRunShell(t *testing.T) {}\n", "utf8");
  mkdirSync(join(root, "desktop"), { recursive: true });
  writeFileSync(join(root, "desktop", "go.mod"), "module example/app/desktop\n\ngo 1.24\n", "utf8");
  writeFileSync(join(root, "desktop", "main.go"), "package main\n", "utf8");
  writeFileSync(join(root, "desktop", "main_test.go"), "package main\nfunc TestDesktop(t *testing.T) {}\n", "utf8");

  // 合法：包级条目 + 精确测试 + 子测试路径均通过
  const valid = registryOf([
    { package: "example/app/desktop" },
    { package: "example/app/internal/control", test: "TestRunShell" },
    { package: "example/app/internal/control", test: "TestRunShell/SubCase" },
  ]);
  assert.equal(validateRegistryLocations(valid, root).ok, true);

  // 破坏①（tl1879 判例）：测试声明在错误包下 → 静态校验必红
  const wrongPkg = registryOf([{ package: "example/app/desktop", test: "TestRunShell" }]);
  const wrongPkgRes = validateRegistryLocations(wrongPkg, root);
  assert.equal(wrongPkgRes.ok, false);
  assert.match(wrongPkgRes.issues[0].reason, /not declared/);

  // 破坏②（tl1862 判例）：裸目录名缺 go.mod 模块前缀 → 静态校验必红
  const bareDir = registryOf([{ package: "desktop", test: "TestDesktop" }]);
  const bareDirRes = validateRegistryLocations(bareDir, root);
  assert.equal(bareDirRes.ok, false);
  assert.match(bareDirRes.issues[0].reason, /does not match any go\.mod/);

  // 破坏③：包目录不存在 → 静态校验必红
  const missingDir = registryOf([{ package: "example/app/internal/ghost" }]);
  const missingDirRes = validateRegistryLocations(missingDir, root);
  assert.equal(missingDirRes.ok, false);
  assert.match(missingDirRes.issues[0].reason, /does not exist/);
});

test("CLI 静态可匹配校验 fail-closed：--validate-locations 与 --from-file --repo-root 对错位条目均 exit 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "knownfail-cli-"));
  const badReg = join(dir, "bad.json");
  writeFileSync(
    badReg,
    JSON.stringify({ entries: [{ package: "reasonix/desktop", test: "TestRunShell_HeredocCancelReleasesTurn" }] }),
    "utf8",
  );
  const emptyLog = join(dir, "gotest.json");
  writeFileSync(emptyLog, `${ev("pass", "reasonix/desktop", "TestSomething")}\n`, "utf8");

  const r1 = spawnSync(process.execPath, [CLI_PATH, "--validate-locations", "--registry", badReg, "--repo-root", REPO_ROOT], {
    encoding: "utf8",
  });
  assert.equal(r1.status, 1);
  assert.match(r1.stderr, /INVALID_LOCATION/);

  const r2 = spawnSync(process.execPath, [CLI_PATH, "--from-file", emptyLog, "--registry", badReg, "--repo-root", REPO_ROOT], {
    encoding: "utf8",
  });
  assert.equal(r2.status, 1);
  assert.match(r2.stderr, /INVALID_LOCATION/);
});

// tl2104 族上限防线：真仓清单须声明 family_caps 且全量满足上限；超限/未声明族/漏标族破坏即红。
test("in-repo scripts/known-failures.json 声明 family_caps 且全量活跃条目满足族上限", () => {
  const reg = loadRegistry();
  assert.ok(reg.familyCaps && reg.familyCaps.size > 0, "in-repo registry must declare non-empty family_caps");
  const check = validateFamilyCaps(reg);
  assert.equal(check.ok, true, check.issues.map((i) => `${i.code}: ${i.reason}`).join("\n"));
});

test("族上限破坏即红：超 cap / 未声明族 / 漏标 family / 非法 cap 均拦截", () => {
  const dir = mkdtempSync(join(tmpdir(), "knownfail-caps-"));
  const writeReg = (name, obj) => {
    const p = join(dir, name);
    writeFileSync(p, JSON.stringify(obj), "utf8");
    return p;
  };

  // 破坏①：超上限 → FAMILY_CAP_EXCEEDED
  const overCap = loadRegistry(
    writeReg("over.json", {
      family_caps: { "fam-a": 1 },
      entries: [
        { family: "fam-a", package: "reasonix/internal/proc", test: "TestA" },
        { family: "fam-a", package: "reasonix/internal/proc", test: "TestB" },
      ],
    }),
  );
  const overRes = validateFamilyCaps(overCap);
  assert.equal(overRes.ok, false);
  assert.equal(overRes.issues[0].code, "FAMILY_CAP_EXCEEDED");

  // 破坏②：未声明族 → UNDECLARED_FAMILY
  const undeclared = loadRegistry(
    writeReg("undeclared.json", {
      family_caps: { "fam-a": 1 },
      entries: [{ family: "fam-sneak", package: "reasonix/internal/proc", test: "TestA" }],
    }),
  );
  const undRes = validateFamilyCaps(undeclared);
  assert.equal(undRes.ok, false);
  assert.equal(undRes.issues[0].code, "UNDECLARED_FAMILY");

  // 破坏③：漏标 family → MISSING_FAMILY
  const missingFam = loadRegistry(
    writeReg("missing.json", {
      family_caps: { "fam-a": 1 },
      entries: [{ package: "reasonix/internal/proc", test: "TestA" }],
    }),
  );
  const missRes = validateFamilyCaps(missingFam);
  assert.equal(missRes.ok, false);
  assert.equal(missRes.issues[0].code, "MISSING_FAMILY");

  // 破坏④：非法 cap（负数/非整数）→ loadRegistry fail-closed
  assert.throws(
    () => loadRegistry(writeReg("badcap.json", { family_caps: { "fam-a": -1 }, entries: [] })),
    /invalid family_caps/,
  );
});

test("CLI 族上限破坏即红：--validate-locations 与 --from-file 遇超上限均 exit 1", () => {
  const dir = mkdtempSync(join(tmpdir(), "knownfail-caps-cli-"));
  const overReg = join(dir, "over.json");
  writeFileSync(
    overReg,
    JSON.stringify({
      family_caps: { "provider-connection-reuse": 0 },
      entries: [
        {
          family: "provider-connection-reuse",
          package: "reasonix/internal/provider",
          test: "TestConnectionReuseBaseline",
        },
      ],
    }),
    "utf8",
  );
  const okLog = join(dir, "gotest.json");
  writeFileSync(okLog, `${ev("pass", "reasonix/internal/provider", "TestSomething")}\n`, "utf8");

  const r1 = spawnSync(process.execPath, [CLI_PATH, "--validate-locations", "--registry", overReg, "--repo-root", REPO_ROOT], {
    encoding: "utf8",
  });
  assert.equal(r1.status, 1);
  assert.match(r1.stderr, /FAMILY_CAP_EXCEEDED/);

  const r2 = spawnSync(process.execPath, [CLI_PATH, "--from-file", okLog, "--registry", overReg, "--repo-root", REPO_ROOT], {
    encoding: "utf8",
  });
  assert.equal(r2.status, 1);
  assert.match(r2.stderr, /FAMILY_CAP_EXCEEDED/);
});
