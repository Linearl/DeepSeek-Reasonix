// check-prered-ledger.test.mjs — 台账收敛两门自测（tl2206，门坏先修门）。
// 红绿双路全走合成树（tmp 隔离，不读仓内真实登记表，防存量状态腐化测试）：
//   绿：登记位置/族上限/baseline/申报指针全合法 → ok
//   红：申报行缺登记指针（enforcing 文件）/ 登记位置失配 / 族超限 /
//       baseline 残条目 / 跨表活跃重叠
//   豁免：同形态申报行落在门生效日前的历史文件 → 不红
import assert from "node:assert/strict";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import test from "node:test";
import {
  checkDeclarations,
  checkLedger,
  crossRegistryDuplicates,
  noteFileDate,
} from "./check-prered-ledger.mjs";

function makeTree({ registry, baseline, notes = {} }) {
  const root = mkdtempSync(join(tmpdir(), "prered-ledger-"));
  mkdirSync(join(root, "scripts"), { recursive: true });
  // go.mod modulePath=synth 且模块根=root ⇒ import path `synth/pkg` 的物理目录
  // 是 <root>/pkg（validateRegistryLocations 按 modulePath 剥前缀找目录）。
  mkdirSync(join(root, "pkg"), { recursive: true });
  mkdirSync(join(root, "desktop", "frontend", "scripts"), { recursive: true });
  mkdirSync(join(root, "desktop", "frontend", "src", "__tests__"), { recursive: true });
  mkdirSync(join(root, "release-notes"), { recursive: true });
  writeFileSync(join(root, "go.mod"), "module synth\n\ngo 1.24\n");
  writeFileSync(join(root, "pkg", "pkg.go"), "package pkg\n");
  writeFileSync(join(root, "pkg", "pkg_test.go"), "package pkg\n\nfunc TestPkgThing(t *testing.T) {}\n");
  writeFileSync(join(root, "desktop", "frontend", "src", "__tests__", "suite-a.test.tsx"), "// existing suite\n");
  const registryPath = join(root, "scripts", "known-failures.json");
  const baselinePath = join(root, "desktop", "frontend", "scripts", "runtime-test-baseline.json");
  if (registry !== null) writeFileSync(registryPath, JSON.stringify(registry, null, 2));
  if (baseline !== null) writeFileSync(baselinePath, JSON.stringify(baseline, null, 2));
  for (const [name, text] of Object.entries(notes)) {
    writeFileSync(join(root, "release-notes", name), text);
  }
  return {
    root,
    cleanup() {
      rmSync(root, { recursive: true, force: true });
    },
    run: () =>
      checkLedger({
        repoRoot: root,
        notesDir: join(root, "release-notes"),
        baselinePath,
        frontendRoot: join(root, "desktop", "frontend"),
      }),
  };
}

function validRegistry() {
  return {
    _meta: { note: "synthetic" },
    family_caps: { "synth-slow": 1 },
    entries: [
      {
        family: "synth-slow",
        package: "synth/pkg",
        test: "TestPkgThing",
        reason: "synthetic known red",
        registered: "2026-12-13",
        source: "unit-test",
      },
    ],
  };
}

function validBaseline() {
  return {
    _meta: { note: "synthetic", count: 1, history: [] },
    entries: {
      "src/__tests__/suite-a.test.tsx": {
        category: "literal-drift",
        reason: "synthetic known red",
        registered: "2026-12-13",
        source: "unit-test",
      },
    },
  };
}

test("noteFileDate parses FORK note dates and rejects non-dated names", () => {
  assert.equal(noteFileDate("FORK-1.38.3-20261212-1040.md"), "2026-12-12");
  assert.equal(noteFileDate("README.md"), null);
});

test("green path: valid declarations, registries, and locations pass", () => {
  const tree = makeTree({
    registry: validRegistry(),
    baseline: validBaseline(),
    notes: {
      "FORK-1.39.0-20261220-1000.md": "# notes\n\n预存红申报：synth/pkg :: TestPkgThing（registered=2026-12-13，known-failures.json synth-slow）\n",
    },
  });
  try {
    const { ok, issues } = tree.run();
    assert.deepEqual(issues, []);
    assert.equal(ok, true);
  } finally {
    tree.cleanup();
  }
});

test("red path: declaration line without registry pointer or closure marker fails (破坏即红)", () => {
  const tree = makeTree({
    registry: validRegistry(),
    baseline: validBaseline(),
    notes: {
      "FORK-1.39.0-20261220-1000.md": "# notes\n\n预存红申报累计两笔候收口\n",
    },
  });
  try {
    const { ok, issues } = tree.run();
    assert.equal(ok, false);
    assert.equal(issues.filter((i) => i.code === "DECLARATION_WITHOUT_LEDGER").length, 1);
    assert.match(issues[0].where, /FORK-1\.39\.0-20261220-1000\.md:3/);
  } finally {
    tree.cleanup();
  }
});

test("historical notes before/equal the gate date are exempt (棘轮只向前)", () => {
  const text = "# notes\n\n预存红申报累计十四笔候收口\n";
  assert.deepEqual(checkDeclarations(text, "FORK-1.38.3-20261212-1040.md", "2026-12-13"), []);
  assert.deepEqual(checkDeclarations(text, "FORK-1.38.4-20261213-0900.md", "2026-12-13"), []);
  assert.deepEqual(checkDeclarations(text, "FORK-x-undated.md", "2026-12-13"), []);
  assert.equal(checkDeclarations(text, "FORK-1.39.0-20261220-1000.md", "2026-12-13").length, 1);
});

test("red path: registry entry with wrong package fails location validation (修了销笔静态面)", () => {
  const registry = validRegistry();
  registry.entries.push({
    family: "synth-slow",
    package: "synth/ghost",
    test: "TestGhost",
    reason: "stale entry whose test is gone",
    registered: "2026-12-13",
    source: "unit-test",
  });
  registry.family_caps["synth-slow"] = 2;
  const tree = makeTree({ registry, baseline: validBaseline() });
  try {
    const { ok, issues } = tree.run();
    assert.equal(ok, false);
    assert.ok(issues.some((i) => i.code === "INVALID_KF_LOCATION" && i.where.includes("synth/ghost")));
  } finally {
    tree.cleanup();
  }
});

test("red path: family cap exceeded fails", () => {
  const registry = validRegistry();
  registry.entries.push({
    family: "synth-slow",
    package: "synth/pkg",
    test: "TestPkgOther",
    reason: "second entry beyond cap 1",
    registered: "2026-12-13",
    source: "unit-test",
  });
  const tree = makeTree({ registry, baseline: validBaseline() });
  try {
    const { ok, issues } = tree.run();
    assert.equal(ok, false);
    assert.ok(issues.some((i) => i.code === "FAMILY_CAP_EXCEEDED"));
    assert.ok(issues.some((i) => i.code === "INVALID_KF_LOCATION"));
  } finally {
    tree.cleanup();
  }
});

test("red path: baseline stale entry (missing suite file / count mismatch) fails", () => {
  const baseline = validBaseline();
  baseline._meta.count = 2;
  baseline.entries["src/__tests__/ghost.test.tsx"] = {
    reason: "suite deleted, entry left behind",
    registered: "2026-12-13",
    source: "unit-test",
  };
  const tree = makeTree({ registry: validRegistry(), baseline });
  try {
    const { ok, issues } = tree.run();
    assert.equal(ok, false);
    assert.ok(issues.some((i) => i.code === "BASELINE_INVALID"));
  } finally {
    tree.cleanup();
  }
});

test("red path: same red active in both registries fails (双真相源)", () => {
  const registry = validRegistry();
  registry.entries[0] = {
    family: "synth-slow",
    package: "synth/pkg",
    test: "TestSuiteA",
    reason: "front-end suite registered as a Go test",
    registered: "2026-12-13",
    source: "unit-test",
  };
  const dupes = crossRegistryDuplicates(
    { entries: registry.entries },
    { entries: validBaseline().entries },
  );
  assert.equal(dupes.length, 1);
  assert.equal(dupes[0].code, "CROSS_REGISTRY_DUPLICATE");
  const tree = makeTree({ registry, baseline: validBaseline() });
  try {
    const { ok, issues } = tree.run();
    assert.equal(ok, false);
    assert.ok(issues.some((i) => i.code === "CROSS_REGISTRY_DUPLICATE"));
  } finally {
    tree.cleanup();
  }
});
