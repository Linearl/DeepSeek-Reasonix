// check-taint-path-barriers 冒烟测（node --test scripts/check-taint-path-barriers.test.mjs；tl2210 P1）。
// 破坏即红双向（只测正向等于没测）：
//   ① 真实仓库根 CLI → 绿（登记函数全部带 barrier）
//   ② 合成注册函数 sink 无 guard → 必须红（命中即红主路径）
//   ③ tl2169 反例形态：guard 挂派生 key、sink 用 logPath → 必须红（本门核心价值用例）
//   ④ SSOT 缺失/清空 → 必须红（名单是护栏，删行不可静默）
//   ⑤ sink 与 guard 同标识符（tl2176 修后形态）→ 不误报
//   ⑥ 多行 sink（括号配平提取纪律）→ 仍被识别
//   ⑦ 注释里的 guard 文档形态不充当护栏（db.go:79 形态）+ 解析器单元口径
import { test } from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { extractFuncBody, parseTaintEntryFuncs, runIntegrityChecks, scanTaintFuncBody, stripGoComments } from "./check-taint-path-barriers.mjs";

const repoRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const scriptPath = join(repoRoot, "scripts", "check-taint-path-barriers.mjs");

const SSOT_GO = `package security

// TaintEntryFuncs records taint-entry functions (tl2210).
var TaintEntryFuncs = map[string]string{
	"internal/agent/demo.go:demoFunc": "tl2210 自测用登记",
}
`;

function tmpTree(funcBodySource, ssotGo = SSOT_GO) {
  const root = mkdtempSync(join(tmpdir(), "taint-barrier-smoke-"));
  const demo = join(root, "internal/agent/demo.go");
  mkdirSync(dirname(demo), { recursive: true });
  writeFileSync(demo, `package agent\n\n${funcBodySource}\n`, "utf8");
  const ssot = join(root, "internal/security/taintentry.go");
  mkdirSync(dirname(ssot), { recursive: true });
  writeFileSync(ssot, ssotGo, "utf8");
  return root;
}

test("① 真实仓库根 CLI → 绿：登记的污点入口函数全部带 barrier", () => {
  const run = spawnSync(process.execPath, [scriptPath], { cwd: repoRoot, encoding: "utf8" });
  assert.equal(run.status, 0, `CLI should pass on the clean tree; output: ${run.stdout}${run.stderr}`);
  assert.match(run.stdout, /clean:/, "green run must report the clean line");
  assert.ok(!run.stdout.includes("UNGUARDED SINK"), "green run must not report hits");
});

test("② sink 无任何 guard → 必须红（命中即红主路径）", () => {
  const root = tmpTree(`func demoFunc(logPath string) error {
	if _, err := os.Stat(logPath); err != nil {
		return err
	}
	return nil
}
`);
  try {
    const { ok, lines } = runIntegrityChecks(root);
    assert.equal(ok, false, "an unguarded sink must turn the gate red");
    assert.ok(lines.some((l) => l.includes("UNGUARDED SINK") && l.includes("demo.go:demoFunc")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("③ tl2169 反例形态：guard 挂派生 key、sink 用 logPath → 必须红（核心价值用例）", () => {
  const root = tmpTree(`func demoFunc(key, logPath string) error {
	if strings.Contains(key, "..") {
		return ErrBad
	}
	f, err := os.Open(logPath)
	if err != nil {
		return err
	}
	defer f.Close()
	return nil
}
`);
  try {
    const { ok, lines } = runIntegrityChecks(root);
    assert.equal(ok, false, "guard on a derived key while the sink uses logPath must be red (tl2169 shape)");
    assert.ok(lines.some((l) => l.includes("UNGUARDED SINK")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("④ SSOT 缺失/清空 → 必须红（名单是护栏）", () => {
  const empty = mkdtempSync(join(tmpdir(), "taint-barrier-smoke-"));
  try {
    const missing = runIntegrityChecks(empty);
    assert.equal(missing.ok, false, "missing SSOT must fail the gate");
    const bare = tmpTree("func demoFunc() {}", `package security\n\nvar TaintEntryFuncs = map[string]string{}\n`);
    try {
      const emptied = runIntegrityChecks(bare);
      assert.equal(emptied.ok, false, "an emptied TaintEntryFuncs map must fail the gate");
    } finally {
      rmSync(bare, { recursive: true, force: true });
    }
  } finally {
    rmSync(empty, { recursive: true, force: true });
  }
});

test("⑤ sink 与 guard 同标识符（tl2176 修后形态）→ 不误报", () => {
  const root = tmpTree(`func demoFunc(logPath string) error {
	if strings.Contains(logPath, "..") {
		return ErrBad
	}
	info, err := os.Stat(logPath)
	if err != nil {
		return err
	}
	_ = info
	return nil
}
`);
  try {
    const { ok, lines } = runIntegrityChecks(root);
    assert.equal(ok, true, `guard on the sink identifier itself must stay green: ${JSON.stringify(lines)}`);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑥ 多行 sink 括号配平 → 仍被识别（提取纪律 (d)）", () => {
  const root = tmpTree(`func demoFunc(logPath string) error {
	f, err := os.OpenFile(
		logPath,
		os.O_APPEND|os.O_CREATE|os.O_WRONLY,
		0o600,
	)
	if err != nil {
		return err
	}
	defer f.Close()
	return nil
}
`);
  try {
    const { ok, lines } = runIntegrityChecks(root);
    assert.equal(ok, false, "a multi-line sink must still be caught (paren-balanced extraction)");
    assert.ok(lines.some((l) => l.includes("os.OpenFile")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("⑦ 注释 guard 文档形态不充当护栏 + 解析器/扫描器单元口径", () => {
  // db.go:79 形态：注释里写了 `!strings.Contains(p, "..")`，但代码本身无 guard。
  const root = tmpTree(`func demoFunc(logPath string) error {
	// tlXXXX: the query models \`!strings.Contains(p, "..")\` as a SanitizerGuard
	// barrier; prose mentions os.Stat below.
	if _, err := os.Stat(logPath); err != nil {
		return err
	}
	return nil
}
`);
  try {
    const { ok, lines } = runIntegrityChecks(root);
    assert.equal(ok, false, "a guard documented only in a comment must not green the gate");
    assert.ok(lines.some((l) => l.includes("UNGUARDED SINK")), JSON.stringify(lines));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
  // 单元口径：解析、函数体提取、扫描。
  const parsed = parseTaintEntryFuncs(SSOT_GO);
  assert.deepEqual(Object.keys(parsed), ["internal/agent/demo.go:demoFunc"]);
  const stripped = stripGoComments("func demoFunc() {\n\t// os.Stat prose\n\tos.Stat(logPath)\n}");
  const body = extractFuncBody(stripped.split("\n"), "demoFunc");
  assert.ok(body.includes("os.Stat(logPath)"), "real code survives comment stripping");
  assert.ok(!body.includes("prose"), "comment text is stripped");
  const scanned = scanTaintFuncBody(body);
  assert.equal(scanned.violated, true);
  assert.deepEqual(scanned.sinks[0].idents, ["logPath"]);
});
