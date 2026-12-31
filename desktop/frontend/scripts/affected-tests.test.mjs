import test from "node:test";
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, writeFileSync, renameSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { selectTestPlan, selectChanges } from "./affected-tests.mjs";

const a = "src/__tests__/button.test.tsx";
const b = "src/__tests__/css.test.ts";
const c = "src/components/TaskMonitorPanel.test.tsx";
const plan = [a, b, c, '["tsc","--noEmit"]'].map(key => ({ key }));
const sources = new Map([
  ["src/button.tsx", 'import "./style.css"; export { value } from "./helper/index.js"'],
  ["src/helper/index.ts", 'import "../button"; export const value = 42;'],
  ["src/style.css", "button {color: red}"],
  [a, 'const load = () => import("../button");'],
  [b, 'readFileSync(join("src", "style.css"));'],
  [c, "export {};"],
]);
function choose(...names) {
  const paths = names.map(name => "desktop/frontend/" + name);
  return selectChanges(plan, paths, () => sources);
}
const keys = result => result.selectedPlan.map(x => x.key);
function assertReview(result, reason) {
  assert.equal(result.scope.mode, "review-required");
  assert.match(result.scope.reasons.join(" "), reason);
  assert.ok(result.scope.changes.length);
  assert.deepEqual(result.selectedPlan, []);
}

test("no options leaves the complete CI plan intact; exact selectors include owner scripts without duplicates", () => {
  assert.deepEqual(keys(selectTestPlan(plan, [])), plan.map(x => x.key));
  assert.deepEqual(keys(selectTestPlan(plan, ["--suite=" + c, "--suite=button.test.tsx", "--suite=" + a])), [a, c]);
  assert.deepEqual(keys(selectTestPlan(plan, ["--filter=button."])), [a]);
  for (const flags of [["--filter="], ["--suite=button"], ["--suite=missing.test.ts"], ["--filter=invalid"],
    ["--filter=button", "--changed-from=HEAD"], ["--changed-from="], ["--filter=a", "--filter=b"],
    ["--suit=button.test.tsx"], ["--changed-from"], ["--report-json="],
    ["--list", "--report-json=old.json"], ["--explain", "--report-json=old.json"]]) {
    assert.throws(() => selectTestPlan(plan, flags));
  }
  assert.throws(() => selectTestPlan([...plan, {key:"src/button.test.tsx"}], ["--suite=button.test.tsx"]));
});

test("direct tests are included, missing or out-of-plan tests cannot silently vanish", () => {
  assert.deepEqual(keys(choose(c)), [c]);
  assertReview(choose("src/__tests__/absent.test.ts"), /outside the plan/);
  assert.throws(() => selectChanges(plan, [], () => sources));
});

test("exported checks include their caller and the dedicated benchmark participates in the graph", () => {
  const helper = "src/__tests__/project-tree-sort-runtime.test.ts";
  const caller = "src/__tests__/project-tree-runtime.test.ts";
  const bench = "src/__tests__/history-performance-benchmark.tsx";
  const entries = [...plan, ...[helper, caller, bench].map(key => ({ key }))];
  const all = new Map([...sources, [helper, "export function check(){}"],
    [caller, 'import { check } from "./project-tree-sort-runtime.test"; check();'],
    [bench, 'import "../helper/index"']]);
  const select = name => keys(selectChanges(entries, ["desktop/frontend/" + name], () => all));
  assert.deepEqual(select(helper), [helper, caller]);
  assert.deepEqual(select("src/helper/index.ts"), [a, bench]);
  assert.deepEqual(keys(selectTestPlan(entries, ["--suite=history-performance-benchmark.tsx"])), [bench]);
});

test("reverse closure covers re-export, JS specifier, cycle, dynamic import, raw source read and test union", () => {
  assert.deepEqual(keys(choose("src/helper/index.ts")), [a]);
  assert.deepEqual(keys(choose("src/style.css")), [a, b]);
  // The extra tsc command must not disguise selection of every suite.
  assertReview(choose("src/style.css", c), /all .*suites/i);
  assertReview(choose(a, b, c), /all .*suites/i);
  assert.deepEqual(keys(selectTestPlan(plan, ["--filter=.test."])), [a, b, c]);
  assert.deepEqual(keys(selectTestPlan(plan, [a, b, c].map(key => "--suite=" + key))), [a, b, c]);
});

test("unmapped change, non-frontend source, shared entry or config never silently drops a path", () => {
  for (const file of ["src/orphan.ts", "src/App.tsx", "tsconfig.json", "src/lib/useController.ts",
                      "src/locales/zh.ts", "pnpm-lock.yaml", "scripts/tsx-test.mjs"]) {
    const r = choose(a, file);
    assertReview(r, /Missing source|Shared or unknown/);
    assert.ok(r.scope.changes.includes("desktop/frontend/" + file));
  }
  assertReview(selectChanges(plan, ["desktop/binds_runtime.go"], () => sources), /binds_runtime/);
  assertReview(selectChanges(plan, ["desktop/frontend/src/orphan.ts"],
    () => new Map([...sources, ["src/orphan.ts", "export const orphan = 1;"]])), /No mapped test/);
});

test("real diff covers staged, unstaged and new files, fails closed for bad refs and renames", () => {
  const dir = mkdtempSync(join(tmpdir(), "rx-test-selection-"));
  const frontend = join(dir, "desktop", "frontend");
  const git = (...args) => execFileSync("git", args, {cwd:dir, stdio:"pipe"});
  const write = (key, body) => writeFileSync(join(frontend, key), body, "utf8");
  mkdirSync(join(frontend, "src", "__tests__"), { recursive:true });
  mkdirSync(join(frontend, "src", "components"));
  git("init", "-q");
  write(a, 'import "../button"');
  write("src/button.tsx", "export const text = 1;");
  write(b, "const css = 1;");
  git("add", ".");
  git("-c", "user.name=RX test", "-c", "user.email=rx@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture");
  const select = (ref = "HEAD") => selectTestPlan(plan, ["--changed-from=" + ref], frontend);
  assert.throws(() => select("absent-ref"));
  assert.throws(() => select(), /empty run/);
  write("src/button.tsx", "export const text = 2;");
  git("add", ".");
  assert.deepEqual(keys(select()), [a]);
  write(b, "const css = 2;");
  assert.deepEqual(keys(select()), [a, b]);
  write(c, "export {};");
  assertReview(select(), /all .*suites/i);
  write(b, "export function check() {}");
  write(a, 'import { check } from "./css.test"; check();');
  for (const flag of ["--filter=css.test.ts", "--suite=css.test.ts"]) {
    assert.deepEqual(keys(selectTestPlan(plan, [flag], frontend)), [a, b]);
    assertReview(selectTestPlan(plan.slice(0, 2), [flag], frontend), /all test suites/i);
    assertReview(selectTestPlan([plan[0], plan[1], plan[3]], [flag], frontend), /all test suites/i);
    assert.deepEqual(keys(selectTestPlan(plan.slice(0, 2), ["--suite=" + a, "--suite=" + b], frontend)), [a, b]);
  }
  renameSync(join(frontend, b), join(frontend, "src/renamed.test.ts"));
  for (const flags of [[], ["--explain"], ["--list"]]) {
    const r = selectTestPlan(plan, ["--changed-from=HEAD", ...flags], frontend);
    assertReview(r, /D .*css\.test\.ts/);
    assert.ok(r.scope.base);
    assert.ok(r.scope.changes.includes("desktop/frontend/" + b));
    assert.ok(r.scope.changes.includes("desktop/frontend/src/renamed.test.ts"));
  }
});
