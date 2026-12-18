// check-architecture 规则引擎单测（node --test scripts/check-architecture.test.mjs）。
// 夹具树落在临时目录，逐条验证：方向规则 / testutil 隔离 / 禁环 / 禁深导入 /
// 基线只报新增与陈旧指纹 / 直接反向依赖（一层，有界）/ 源码扩展名过滤 /
// --context 输出。同时承担 `check-architecture.mjs --self-test` 的实际执行体。
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

import {
  expandTouched,
  filterBaseline,
  fingerprint,
  findCycles,
  formatContext,
  formatContextPackage,
  isSourceFile,
  loadPolicy,
  moduleForPath,
  resolveTsTarget,
  runEdgeRules,
  scanGraph,
} from "./check-architecture.mjs";

function makeFixture(policyOver = {}) {
  const root = mkdtempSync(join(tmpdir(), "archcheck-"));
  const w = (rel, body) => {
    mkdirSync(join(root, rel, ".."), { recursive: true });
    writeFileSync(join(root, rel), body);
  };
  // Go：干净边 a->b、直接反向链 p<-q<-r、更长链 c1<-c2<-c3（有界性证明）、
  // 违规样例（host/testonly/环/深导入）
  w("internal/a/a.go", `package a\n\nimport (\n\t"reasonix/internal/b"\n)\n\nvar _ = b.X\n`);
  w("internal/b/b.go", `package b\n\nconst X = 1\n`);
  w("internal/p/p.go", `package p\nconst P = 1\n`);
  w("internal/q/q.go", `package q\n\nimport "reasonix/internal/p"\n\nvar _ = p.P\n`);
  w("internal/q/helper.go", `package q\nconst H = 1\n`);
  w("internal/r/r.go", `package r\n\nimport "reasonix/internal/q"\n\nvar _ = q.P\n`);
  w("internal/c1/c1.go", `package c1\nconst C1 = 1\n`);
  w("internal/c2/c2.go", `package c2\n\nimport "reasonix/internal/c1"\n\nvar _ = c1.C1\n`);
  w("internal/c3/c3.go", `package c3\n\nimport "reasonix/internal/c2"\n\nvar _ = c2.C2\n`);
  w("internal/y/y.go", `package y\n\nimport "reasonix/desktop/app"\n\nvar _ = app.X\n`);
  w("desktop/app.go", `package desktop\n\nconst X = 1\n`);
  w("internal/x/x.go", `package x\n\nimport "reasonix/internal/agent/testutil"\n\nvar _ = testutil.T\n`);
  w("internal/agent/testutil/t.go", `package testutil\n\nconst T = 1\n`);
  w("internal/m/m.go", `package m\n\nimport "reasonix/internal/n"\n\nvar _ = n.N\n`);
  w("internal/n/n.go", `package n\n\nimport "reasonix/internal/m"\n\nvar _ = m.M\n`);
  w("internal/z/z.go", `package z\n\nimport "reasonix/internal/tree/sub"\n\nvar _ = sub.S\n`);
  w("internal/tree/root.go", `package tree\n\nconst R = 1\n`);
  w("internal/tree/sub/s.go", `package sub\n\nconst S = 1\n`);
  // TS：内核->展示违规、纯类型导入豁免、透传导入链（闭包用）
  w("src/lib/k.ts", `import { renderP } from "../components/P";\nexport const k = renderP;\n`);
  w("src/components/P.tsx", `export const renderP = () => null;\n`);
  w("src/lib/ktype.ts", `import type { Shape } from "../components/P";\nexport const k2: Shape = null;\n`);
  // tl2286 回归对偶：中段（非首行）导入的行提取。修复前行尾从匹配锚点找，
  // 锚点吃掉的换行令行内容恒为空串 → 中段 import type 豁免永不命中（假阳性）、
  // 中段运行时导入则靠空串侥幸报出。两条都必须按行语义判定。
  w("src/lib/ktype2.ts", `const a = 1;\nimport type { Shape } from "../components/P";\nexport const k3: Shape = null;\n`);
  w("src/lib/kmid.ts", `const b = 2;\nimport { renderP } from "../components/P";\nexport const k4 = renderP;\n`);
  w("src/store/s.ts", `import { k } from "../lib/k";\nexport const s = k;\n`);
  const policy = {
    version: 1,
    modules: [
      { id: "go/host", kind: "go", roots: ["desktop"], host: true, managed: true },
      { id: "go/testutil", kind: "go", patterns: ["internal/**/testutil"], testOnly: true, managed: true },
      { id: "go/tree", kind: "go", roots: ["internal/tree"], managed: true, publicEntrypoints: ["internal/tree"] },
      { id: "ts/lib", kind: "ts", roots: ["src/lib"], managed: true },
      { id: "ts/store", kind: "ts", roots: ["src/store"], managed: true },
      { id: "ts/components", kind: "ts", roots: ["src/components"], managed: true },
    ],
    directionRules: [{ id: "ts-kernel-no-presentation", from: ["ts/lib", "ts/store"], forbid: ["ts/components"], note: "内核不得反向依赖展示" }],
    cycleRule: { roots: ["internal"] },
    ...policyOver,
  };
  writeFileSync(join(root, "architecture-policy.json"), JSON.stringify(policy, null, 2));
  return { root, policy, cleanup: () => rmSync(root, { recursive: true, force: true }) };
}

const ids = (findings) => findings.map((f) => `${f.rule}:${f.file}`);

test("干净边不报、五类规则各自命中样例", async () => {
  const fx = makeFixture();
  try {
    const graph = await scanGraph(fx.root);
    const findings = runEdgeRules(graph, fx.policy);
    // a->b 是合法内核边；q->p、r->q 合法；type-only 不构成边（首行与中段形态都豁免）。
    assert.ok(!ids(findings).some((id) => id.startsWith("go-host-import:internal/a/")));
    assert.ok(ids(findings).includes("go-host-import:internal/y/y.go"));
    assert.ok(ids(findings).includes("go-testonly:internal/x/x.go"));
    assert.ok(ids(findings).includes("ts-kernel-no-presentation:src/lib/k.ts"));
    assert.ok(!ids(findings).includes("ts-kernel-no-presentation:src/lib/ktype.ts"));
    assert.ok(!ids(findings).includes("ts-kernel-no-presentation:src/lib/ktype2.ts"),
      "中段 import type 同样豁免（tl2286：行提取修复前此处假阳性）");
    assert.ok(ids(findings).includes("ts-kernel-no-presentation:src/lib/kmid.ts"),
      "中段运行时导入仍报（对偶：豁免不得吞掉真实边）");
    assert.ok(ids(findings).includes("deep-import:go/tree:internal/z/z.go"));
    assert.equal(findings.filter((f) => f.rule.startsWith("deep-import")).length, 1, "经入口 internal/tree 的导入不违规");
  } finally {
    fx.cleanup();
  }
});

test("禁环：互导包成环，单包不成环", async () => {
  const fx = makeFixture();
  try {
    const graph = await scanGraph(fx.root);
    const cycles = findCycles(graph, ["internal"]);
    assert.equal(cycles.length, 1);
    assert.deepEqual(cycles[0], ["internal/m", "internal/n"]);
  } finally {
    fx.cleanup();
  }
});

test("基线：指纹精确吸收存量，新增仍报，陈旧指纹提示", async () => {
  const fx = makeFixture();
  try {
    const graph = await scanGraph(fx.root);
    const findings = runEdgeRules(graph, fx.policy);
    const target = findings.find((f) => f.rule === "go-host-import");
    const baseline = { violations: { [fingerprint(target)]: { rule: target.rule } } };
    const { fresh, stale, suppressed } = filterBaseline(findings, baseline);
    assert.ok(!fresh.some((f) => f.rule === "go-host-import"), "登记过的指纹不再报");
    assert.equal(suppressed, 1);
    assert.ok(stale.length === 0);
    const { stale: stale2 } = filterBaseline(findings.filter((f) => f.rule !== "go-host-import"), baseline);
    assert.equal(stale2.length, 1, "违规消失后基线条目转陈旧");
  } finally {
    fx.cleanup();
  }
});

test("CLI 契约红线不可由基线豁免回流", () => {
  const findings = [
    { rule: "go-cli-no-adapters", file: "internal/cli/a.go", target: "reasonix/internal/secrets" },
    { rule: "deep-import:go/cli", file: "internal/serve/a.go", target: "reasonix/internal/cli/sub" },
  ];
  const baseline = { violations: Object.fromEntries(findings.map((f) => [fingerprint(f), { rule: f.rule }])) };
  const { fresh, suppressed } = filterBaseline(findings, baseline);
  assert.deepEqual(fresh, findings, "CLI 禁直连与禁深导入即使出现旧指纹也必须报错");
  assert.equal(suppressed, 0);
});

test("CLI 受限基建清单与 deep-import 入口保持常开", () => {
  const policy = loadPolicy();
  const cli = policy.modules.find((mod) => mod.id === "go/cli");
  const rule = policy.directionRules.find((item) => item.id === "go-cli-no-adapters");
  assert.deepEqual(cli.publicEntrypoints, ["internal/cli"]);
  assert.deepEqual(rule.forbid, [
    "go/store", "go/proc", "go/netclient", "go/provider", "go/fileutil", "go/shellrun", "go/mcplaunch",
    "go/secrets", "go/gitcmd", "go/crashreport", "go/projectiondb", "go/filelock",
  ], "配置回退或漏掉任一长尾包时立即失败");
});

test("直接反向依赖（一层）：改动 p 收直接导入方 q，不收传递导入方 r", async () => {
  const fx = makeFixture();
  try {
    const graph = await scanGraph(fx.root);
    const touched = expandTouched(graph, new Set(["internal/p/p.go", "src/components/P.tsx"]));
    assert.ok(touched.has("internal/p/p.go"), "改动文件本身入集");
    assert.ok(touched.has("internal/q/q.go"), "Go 直接导入方（一层）入集");
    assert.ok(!touched.has("internal/r/r.go"), "Go 传递导入方（二层）不入集：一层展开即止");
    assert.ok(touched.has("src/lib/k.ts"), "TS 直接导入方入集");
    assert.ok(!touched.has("src/store/s.ts"), "TS 传递导入方不入集");
    assert.ok(!touched.has("internal/a/a.go"), "无关包不入集");
  } finally {
    fx.cleanup();
  }
});

test("有界性：Go 按包粒度收齐，增量集大小不随反向链深增长", async () => {
  const fx = makeFixture();
  try {
    const graph = await scanGraph(fx.root);
    // 长链 c1<-c2<-c3：触 c1 只收 c2，链再深也不扩大
    const t1 = expandTouched(graph, new Set(["internal/c1/c1.go"]));
    assert.ok(t1.has("internal/c2/c2.go"), "直接导入方入集");
    assert.ok(!t1.has("internal/c3/c3.go"), "链深第二层不入集");
    // 改 q 包任一文件：同包文件整体入集 + 直接导入包 r 整体入集
    const tq = expandTouched(graph, new Set(["internal/q/helper.go"]));
    assert.ok(tq.has("internal/q/q.go"), "同包文件随包入集");
    assert.ok(tq.has("internal/r/r.go"), "直接导入包整体入集");
    assert.ok(!tq.has("internal/c2/c2.go"), "非反向侧的链不入集");
  } finally {
    fx.cleanup();
  }
});

test("源码扩展名过滤：构建产物不进收集集（613 OOM 根因）", async () => {
  assert.ok(isSourceFile("main.go"));
  assert.ok(isSourceFile("app.ts"));
  assert.ok(isSourceFile("comp.tsx"));
  assert.ok(isSourceFile("legacy.js"));
  assert.ok(isSourceFile("legacy.jsx"));
  assert.ok(!isSourceFile("reasonix.exe"), "构建产物不入集");
  assert.ok(!isSourceFile("alert.wav"));
  assert.ok(!isSourceFile("desktop"), "无扩展名二进制不入集");
  assert.ok(!isSourceFile("bundle.min.css"));
  assert.ok(!isSourceFile("tsconfig.json"));
  // scanGraph 全程不碰二进制：夹具塞入构建产物后图规模不变
  const fx = makeFixture();
  try {
    mkdirSync(join(fx.root, "desktop", "build", "bin-old"), { recursive: true });
    writeFileSync(join(fx.root, "desktop", "build", "bin-old", "reasonix.exe"), Buffer.from([0x4d, 0x5a, 0x00, 0x01]));
    writeFileSync(join(fx.root, "desktop", "desktop"), Buffer.alloc(4096, 0x7f));
    const graph = await scanGraph(fx.root);
    assert.equal(graph.tsFiles.size, 6, "夹具 6 个 TS 生产文件，二进制不影响图");
    assert.equal(graph.go.size, 17, "夹具 17 个 Go 包，.exe 不成包");
  } finally {
    fx.cleanup();
  }
});

test("模块归属与 TS 目标解析", async () => {
  const fx = makeFixture();
  try {
    const graph = await scanGraph(fx.root);
    assert.equal(moduleForPath("internal/agent/testutil/t.go", fx.policy).id, "go/testutil");
    assert.equal(moduleForPath("internal/agent/agent.go", fx.policy), null);
    const known = new Set(graph.tsFiles.keys());
    assert.equal(resolveTsTarget(fx.root, "src/lib/k.ts", "../components/P", known), "src/components/P.tsx");
    assert.equal(resolveTsTarget(fx.root, "src/lib/k.ts", "../components/P.css", known), null);
    assert.equal(resolveTsTarget(fx.root, "src/lib/k.ts", "react", known), null);
  } finally {
    fx.cleanup();
  }
});

test("--context：已知模块含方向红线，未知模块列出注册表", async () => {
  const fx = makeFixture();
  try {
    const ctx = formatContext(fx.policy, "ts/lib");
    assert.match(ctx, /ts-kernel-no-presentation/);
    assert.match(ctx, /spec-first 五步/);
    const miss = formatContext(fx.policy, "ts/nope");
    assert.match(miss, /未注册模块/);
    assert.match(miss, /ts\/components/);
  } finally {
    fx.cleanup();
  }
});

// bounded context 包（任务 682）：模块文件清单 + 跨模块消费方。
test("formatContextPackage：文件清单圈定模块内、消费方只收直接外部导入", async () => {
  const fx = makeFixture();
  try {
    const graph = await scanGraph(fx.root);
    // ts/lib：本模块文件 = k.ts + ktype.ts + ktype2.ts + kmid.ts；消费方 = src/store/s.ts（直接导入）。
    const pkg = formatContextPackage(fx.policy, graph, "ts/lib");
    assert.match(pkg, /本模块文件/);
    assert.match(pkg, /src\/lib\/k\.ts/);
    assert.match(pkg, /src\/lib\/ktype\.ts/);
    assert.doesNotMatch(pkg, /本模块文件[\s\S]*src\/components\/P\.tsx/); // 清单不含外模块文件
    assert.match(pkg, /src\/store\/s\.ts → ts\/store/);
    // go/tree：包粒度清单 + 直接消费方（z 经深导入 tree/sub 触碰模块）。
    const goPkg = formatContextPackage(fx.policy, graph, "go/tree");
    assert.match(goPkg, /internal\/tree\/ \(1 files\)/);
    assert.match(goPkg, /internal\/z/);
    // 未注册模块返回 null（调用方走 formatContext 的报错分支）。
    assert.equal(formatContextPackage(fx.policy, graph, "no/such"), null);
  } finally {
    fx.cleanup();
  }
});

// tl2288：directionRules Go 侧（go-cli-no-adapters 同构）。
// 落点文件精确（非包级连坐）、from/forbid 两侧子包随根归属、_test.go 豁免、
// 非 forbid 模块的边不报、基线指纹吸收与未登记仍报（破坏即红）。
test("Go 方向红线：cli→基建直连按落点文件报，子包归属，测试豁免", async () => {
  const root = mkdtempSync(join(tmpdir(), "archcheck-godir-"));
  const w = (rel, body) => {
    mkdirSync(join(root, rel, ".."), { recursive: true });
    writeFileSync(join(root, rel), body);
  };
  w("internal/cli/conn.go", `package cli\n\nimport (\n\t"reasonix/internal/store"\n\t"reasonix/internal/provider/openai"\n)\n\nvar _ = store.S\nvar _ = openai.O\n`);
  // 多 import 块形态（tl2288 实证）：仓内边落在第二块，goImports 旧实现
  // match 只取首块 → 此边漏报（读数缺口伪装成无违规，假绿族）。
  w("internal/cli/multi.go", `package cli\n\nimport (\n\t"context"\n\t"fmt"\n)\n\nimport (\n\t"reasonix/internal/netclient"\n)\n\nimport (\n\t"golang.org/x/term"\n)\n\nvar _ = netclient.N\n`);
  w("internal/cli/helper.go", `package cli\n\nconst H = 1\n`);
  w("internal/cli/sub/deep.go", `package sub\n\nimport "reasonix/internal/fileutil"\n\nvar _ = fileutil.F\n`);
  w("internal/cli/core_edge.go", `package cli\n\nimport "reasonix/internal/control"\n\nvar _ = control.C\n`);
  w("internal/cli/conn_test.go", `package cli\n\nimport "reasonix/internal/netclient"\n\nvar _ = netclient.N\n`);
  w("internal/store/store.go", `package store\n\nconst S = 1\n`);
  w("internal/provider/openai/openai.go", `package openai\n\nconst O = 1\n`);
  w("internal/fileutil/fileutil.go", `package fileutil\n\nconst F = 1\n`);
  w("internal/netclient/netclient.go", `package netclient\n\nconst N = 1\n`);
  w("internal/control/control.go", `package control\n\nconst C = 1\n`);
  const policy = {
    version: 1,
    modules: [
      { id: "go/cli", kind: "go", roots: ["internal/cli"], managed: true },
      { id: "go/store", kind: "go", roots: ["internal/store"], managed: false },
      { id: "go/provider", kind: "go", roots: ["internal/provider"], managed: false },
      { id: "go/fileutil", kind: "go", roots: ["internal/fileutil"], managed: false },
      { id: "go/netclient", kind: "go", roots: ["internal/netclient"], managed: false },
      { id: "go/control", kind: "go", roots: ["internal/control"], managed: true },
    ],
    directionRules: [{
      id: "go-cli-no-adapters",
      from: ["go/cli"],
      forbid: ["go/store", "go/provider", "go/fileutil", "go/netclient"],
      note: "cli 不得直连基建 adapters",
    }],
    cycleRule: { roots: ["internal"] },
  };
  try {
    const graph = await scanGraph(root);
    const findings = runEdgeRules(graph, policy);
    const hits = findings.filter((f) => f.rule === "go-cli-no-adapters");
    const hitKeys = hits.map((f) => `${f.file} -> ${f.target}`).sort();
    assert.deepEqual(hitKeys, [
      "internal/cli/conn.go -> reasonix/internal/provider/openai",
      "internal/cli/conn.go -> reasonix/internal/store",
      "internal/cli/multi.go -> reasonix/internal/netclient",
      "internal/cli/sub/deep.go -> reasonix/internal/fileutil",
    ], "forbid 侧子包（provider/openai）随根归属；落点精确到文件（helper.go 不连坐）；多 import 块第二块的仓内边必须收到（tl2288 对偶）");
    assert.ok(!hits.some((f) => f.file.endsWith("_test.go")), "_test.go 导入不构成生产边");
    assert.ok(!hits.some((f) => f.target === "reasonix/internal/control"), "非 forbid 模块的边不报");
    // 基线吸收与销账：登记后不报（基线外=0）；未登记的仍报。
    const baseline = { violations: {} };
    for (const f of hits) baseline.violations[fingerprint(f)] = { rule: f.rule, file: f.file, target: f.target };
    const { fresh, stale, suppressed } = filterBaseline(hits, baseline);
    assert.equal(fresh.length, 4, "CLI 红线指纹不得被基线吸收");
    assert.equal(suppressed, 0);
    assert.equal(stale.length, 0);
    const partial = { violations: { [fingerprint(hits[0])]: { rule: hits[0].rule } } };
    const { fresh: fresh2 } = filterBaseline(hits, partial);
    assert.equal(fresh2.length, 4, "无论登记与否，CLI 红线均报（破坏即红对偶）");
    // 销账可用：边消失后指纹转陈旧（批1 收编后销指纹的机制前提）。
    const pruned = await (async () => {
      const root2 = mkdtempSync(join(tmpdir(), "archcheck-godir2-"));
      try {
        mkdirSync(join(root2, "internal/cli"), { recursive: true });
        writeFileSync(join(root2, "internal/cli/conn.go"), `package cli\n\nconst H = 1\n`);
        const g2 = await scanGraph(root2);
        const f2 = runEdgeRules(g2, policy).filter((f) => f.rule === "go-cli-no-adapters");
        return { stale: filterBaseline(f2, baseline).stale, cleanup: null };
      } finally {
        rmSync(root2, { recursive: true, force: true });
      }
    })();
    assert.equal(pruned.stale.length, 4, "四处直连边全部还清后指纹转陈旧");
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});
