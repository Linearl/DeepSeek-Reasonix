// check-test-url-scheme 冒烟测（node --test scripts/check-test-url-scheme.test.mjs；tl2210 P4）。
// 破坏即红双向（只测正向等于没测）：
//   ① 真实前端仓根 CLI → 绿（空基线：否定形态 0 存量）
//   ② 合成取反黑名单断言 expect(!href.startsWith("javascript:")) → 必须红（形态 A）
//   ③ 合成 expect 负断言 startsWith(...).toBe(false) → 必须红（形态 B）
//   ④ fixture 数据位 javascript: 字面量 + 白名单恒等断言 → 不误报
//   ⑤ 非测试文件不扫（生产面单协议守卫是护栏，tl2176 配方）
//   ⑥ 合法正向断言（tl1568/tl1817 复查实证形态）→ 不误报
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { collectTestFiles, runChecks, scanTestUrlScheme } from "./check-test-url-scheme.mjs";

const frontendRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const scriptPath = join(frontendRoot, "scripts", "check-test-url-scheme.mjs");

function tmpFrontend(files) {
  const root = mkdtempSync(join(tmpdir(), "test-url-scheme-smoke-"));
  mkdirSync(join(root, "src", "__tests__"), { recursive: true });
  mkdirSync(join(root, "scripts"), { recursive: true });
  for (const [rel, content] of Object.entries(files)) {
    const abs = join(root, rel);
    mkdirSync(dirname(abs), { recursive: true });
    writeFileSync(abs, content, "utf8");
  }
  return root;
}

test("① 真实前端仓根 CLI → 绿：否定形态零存量（空基线）", () => {
  const run = spawnSync(process.execPath, [scriptPath], { cwd: frontendRoot, encoding: "utf8" });
  assert.equal(run.status, 0, `CLI should pass on the clean tree; output: ${run.stdout}${run.stderr}`);
  assert.match(run.stdout, /clean:/, "green run must report the clean line");
  assert.ok(!run.stdout.includes("BLACKLIST-NEGATION"), "green run must not report hits");
});

test("② 取反黑名单断言（形态 A）→ 必须红", () => {
  const root = tmpFrontend({
    "src/__tests__/demo.test.ts": `it("rejects js urls", () => {
  expect(!href.startsWith("javascript:")).toBe(true);
});
`,
  });
  try {
    const { ok, lines } = runChecks(root);
    assert.equal(ok, false, "negated blacklist assertion must turn the gate red");
    assert.ok(lines.some((l) => l.includes("demo.test.ts:2") && l.includes("negated")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("③ expect 负断言（形态 B）→ 必须红", () => {
  const root = tmpFrontend({
    "src/__tests__/demo.test.tsx": `it("rejects js urls", () => {
  expect(href.startsWith("javascript:")).toBe(false);
  expect(link.startsWith("data:")).toEqual(false);
});
`,
  });
  try {
    const { ok, lines } = runChecks(root);
    assert.equal(ok, false, "expect-negation shape must turn the gate red");
    assert.equal(lines.filter((l) => l.includes("BLACKLIST-NEGATION")).length, 2, JSON.stringify(lines));
    assert.ok(lines.some((l) => l.includes("expect-negation")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("④ fixture 数据位字面量 + 白名单恒等断言 → 不误报", () => {
  const root = tmpFrontend({
    "src/__tests__/demo.test.ts": `const ATTACK_SAMPLES = ["javascript:alert(1)", "data:text/html,x", "http://evil.example"];

it("whitelist identity (tl2176 recipe)", () => {
  for (const href of ATTACK_SAMPLES) {
    expect(markdownUrlTransform(href)).toBe(href);
  }
});
`,
    "scripts/other.test.mjs": 'const s = "javascript:not-an-assertion";\nconsole.log(s.startsWith("javascript:"));\n',
  });
  try {
    const { ok, lines } = runChecks(root);
    assert.equal(ok, true, `fixture data and whitelist identity must not be killed: ${JSON.stringify(lines)}`);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑤ 非测试文件不扫（生产面单协议守卫=护栏）", () => {
  const root = tmpFrontend({
    "src/__tests__/demo.test.ts": `it("clean", () => {\n  expect(1).toBe(1);\n});\n`,
  });
  // 生产面文件带取反守卫（tl2176 白名单配方形态），但不在扫描面。
  const prod = join(root, "src", "urlGuard.ts");
  writeFileSync(
    prod,
    `export function isSafeHref(href: string): boolean {\n  return !href.startsWith("javascript:") && !href.startsWith("data:");\n}\n`,
    "utf8",
  );
  try {
    const files = collectTestFiles(root);
    assert.ok(!files.some((f) => f.endsWith("urlGuard.ts")), "production files must not be collected");
    const { ok } = runChecks(root);
    assert.equal(ok, true, "production guard shape must stay out of scope");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑥ 合法正向断言（tl1568/tl1817 复查实证形态）→ 不误报", () => {
  const root = tmpFrontend({
    "src/__tests__/tl1568-like.test.tsx": `it("data uri passthrough", () => {\n  expect(source.startsWith("data:")).toBe(true);\n});\n`,
    "src/__tests__/tl1817-like.test.ts": `it("wav data uri", () => {\n  ok(audio.src.startsWith("data:audio/wav;base64,"), "rides a base64 wav data URI");\n});\n`,
  });
  try {
    const { ok, lines } = runChecks(root);
    assert.equal(ok, true, `positive assertions must not be killed (复查 5.1 判例): ${JSON.stringify(lines)}`);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
  // 扫描器单元口径：正向 data: 断言零命中。
  assert.deepEqual(scanTestUrlScheme('expect(source.startsWith("data:")).toBe(true);'), []);
});
