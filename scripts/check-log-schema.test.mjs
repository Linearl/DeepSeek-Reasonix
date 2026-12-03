// check-log-schema.mjs 单测（node --test scripts/check-log-schema.test.mjs）。
// 夹具仓库（临时目录）：文档双向一致性——代码多标签红 / 文档陈旧红 / 一致绿；
// 提取模式覆盖多行调用与 turnTrace 的 report 间接层。
import { test } from "node:test";
import assert from "node:assert/strict";
import { mkdtempSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { extractFeaturesFromSource, parseDocList, checkConsistency } from "./check-log-schema.mjs";

function makeFixtureRepo() {
  const root = mkdtempSync(join(tmpdir(), "log-schema-"));
  mkdirSync(join(root, "desktop", "frontend", "src", "lib"), { recursive: true });
  mkdirSync(join(root, "desktop"), { recursive: true });
  mkdirSync(join(root, "internal", "pkg"), { recursive: true });
  mkdirSync(join(root, "docs"), { recursive: true });
  return root;
}

function w(root, rel, body) {
  writeFileSync(join(root, rel), body, "utf8");
}

const DOC_HEAD = (feList, goList) => `# 观测日志 schema
### 4.1 前端
<!-- FEATURE-LIST:frontend -->
${feList.join("\n")}
<!-- /FEATURE-LIST:frontend -->
### 4.2 Go
<!-- FEATURE-LIST:go -->
${goList.join("\n")}
<!-- /FEATURE-LIST:go -->
`;

test("提取：多行 reportFrontendLog / report 间接层 / Go feature 三模式", () => {
  const root = makeFixtureRepo();
  try {
    w(root, join("desktop", "frontend", "src", "lib", "a.ts"), [
      'import { reportFrontendLog } from "./frontendLog";',
      "reportFrontendLog(",
      '  "alpha-tag",',
      '  "msg",',
      ");",
      'reportFrontendLog("beta-tag", "m2");',
      'env.report("turn-trace", "span", "k=v");',
    ].join("\n"));
    w(root, join("internal", "pkg", "x.go"), 'slog.Info("m", "feature", "go-tag", "k", v)');
    const extracted = extractFeaturesFromSource({
      frontendFiles: [join(root, "desktop", "frontend", "src", "lib", "a.ts")],
      goFiles: [join(root, "internal", "pkg", "x.go")],
    });
    assert.deepEqual(extracted.frontend, ["alpha-tag", "beta-tag", "turn-trace"]);
    assert.deepEqual(extracted.go, ["go-tag"]);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("双向一致性：一致绿 / 代码多标签红 / 文档陈旧红", () => {
  const root = makeFixtureRepo();
  try {
    const doc = join(root, "docs", "OBSERVABILITY_LOG_SCHEMA.md");
    const extracted = { frontend: ["alpha-tag", "beta-tag"], go: ["go-tag"] };

    w(root, join("docs", "OBSERVABILITY_LOG_SCHEMA.md"), DOC_HEAD(["alpha-tag", "beta-tag"], ["go-tag"]));
    assert.deepEqual(checkConsistency(doc, extracted).problems, []);

    // 代码多了 beta-tag 但文档没登记 → 红。
    w(root, join("docs", "OBSERVABILITY_LOG_SCHEMA.md"), DOC_HEAD(["alpha-tag"], ["go-tag"]));
    const p1 = checkConsistency(doc, extracted).problems;
    assert.equal(p1.length, 1);
    assert.match(p1[0], /beta-tag/);

    // 文档登记了已删除的 stale-tag → 红。
    w(root, join("docs", "OBSERVABILITY_LOG_SCHEMA.md"), DOC_HEAD(["alpha-tag", "beta-tag", "stale-tag"], ["go-tag"]));
    const p2 = checkConsistency(doc, extracted).problems;
    assert.equal(p2.length, 1);
    assert.match(p2[0], /stale-tag/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("parseDocList：跳过注释行与空行", () => {
  const body = "<!-- FEATURE-LIST:frontend -->\na-tag\n\nb-tag\n<!-- /FEATURE-LIST:frontend -->";
  assert.deepEqual(parseDocList(body, "frontend"), ["a-tag", "b-tag"]);
});
