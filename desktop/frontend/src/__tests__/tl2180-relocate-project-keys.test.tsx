// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2180-relocate-project-keys.test.tsx
//
// tl2180 破坏即红（前端半）：RelocateProject 迁移成功后，localStorage 按路径 key
// 的数据必须跟随重写——
//   ① relocateProjectGroupAssign：projectTree:projectGroupAssign 的 key 旧根→新根
//      （迁移后分组归属丢失=立项层1，验收②）；
//   ② relocateSessionGroupCollapsedKeys：projectTree:sessionGroupCollapsed 的
//      `project|<root>|<groupId>` 折叠态条目跟随（顺手面）；
//   ③ ProjectTree 接线钉死：relocateProject 仅在 RelocateProject 成功后重写两个
//      key（失败不误伤——迁移失败不丢数据）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";

let passed = 0;
let failed = 0;

function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else {
    failed += 1;
    process.exitCode = 1;
  }
}

function eq(actual: unknown, expected: unknown, label: string) {
  const same = actual === expected || stableJson(actual) === stableJson(expected);
  if (same) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

// 键序无关的深度比较（对象字面量键序不承载语义）。
function stableJson(value: unknown): string {
  if (Array.isArray(value)) return `[${value.map(stableJson).join(",")}]`;
  if (value && typeof value === "object") {
    const entries = Object.entries(value as Record<string, unknown>)
      .sort(([a], [b]) => (a < b ? -1 : 1))
      .map(([k, v]) => `${JSON.stringify(k)}:${stableJson(v)}`);
    return `{${entries.join(",")}}`;
  }
  return JSON.stringify(value);
}

const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as unknown as { localStorage: Storage }).localStorage = dom.window.localStorage;

const { loadProjectGroupAssign, relocateProjectGroupAssign, relocateSessionGroupCollapsedKeys } = await import(
  "../lib/projectGroups"
);

const thisFile = fileURLToPath(import.meta.url);
const dir = dirname(thisFile);
const treeSource = readFileSync(resolve(dir, "../components/ProjectTree.tsx"), "utf8");

const OLD = String.raw`D:\1.workspace\anc_host_rebuild_v2`;
const NEW = String.raw`D:\1.工作空间\anc_host_rebuild_v2`;

// ── ① 分组归属 key 重写 ──────────────────────────────────────────────────────
console.log("\ntl2180 relocateProjectGroupAssign（旧根→新根，验收②）");
{
  dom.window.localStorage.setItem("projectTree:projectGroupAssign", JSON.stringify({ [OLD]: "g-work", "/other": "g2" }));
  const next = relocateProjectGroupAssign(loadProjectGroupAssign(), OLD, NEW);
  eq(next[NEW], "g-work", "新根继承分组归属");
  eq(OLD in next, false, "旧根 key 零残留");
  eq(next["/other"], "g2", "无关归属不动");
  eq(JSON.parse(dom.window.localStorage.getItem("projectTree:projectGroupAssign") ?? "{}"), { [NEW]: "g-work", "/other": "g2" },
    "重写已持久化");
}
{
  // 无旧根归属：引用不变（调用方可跳过渲染），存储不被误写。
  dom.window.localStorage.setItem("projectTree:projectGroupAssign", JSON.stringify({ "/x": "g1" }));
  const current = loadProjectGroupAssign();
  const next = relocateProjectGroupAssign(current, OLD, NEW);
  ok(next === current, "无旧根归属 → 同引用（不触发无谓渲染）");
  eq(JSON.parse(dom.window.localStorage.getItem("projectTree:projectGroupAssign") ?? "{}"), { "/x": "g1" }, "存储零改动");
}
{
  const current = { "/x": "g1" };
  ok(relocateProjectGroupAssign(current, OLD, OLD) === current, "from==to 同引用短路");
  ok(relocateProjectGroupAssign(current, "", NEW) === current, "空 from 短路");
}

// ── ② 折叠态 key 重写 ────────────────────────────────────────────────────────
console.log("\ntl2180 relocateSessionGroupCollapsedKeys（project|<root>|<gid> 跟随）");
{
  dom.window.localStorage.setItem(
    "projectTree:sessionGroupCollapsed",
    JSON.stringify([`project|${OLD}|sg1`, `project|${OLD}|sg2`, "project|/untouched|sg3", "global|sg4"]),
  );
  relocateSessionGroupCollapsedKeys(OLD, NEW);
  const after = JSON.parse(dom.window.localStorage.getItem("projectTree:sessionGroupCollapsed") ?? "[]") as string[];
  ok(after.includes(`project|${NEW}|sg1`) && after.includes(`project|${NEW}|sg2`), "旧根折叠条目改挂新根");
  ok(!after.some((entry) => entry.startsWith(`project|${OLD}|`)), "旧根折叠 key 零残留");
  ok(after.includes("project|/untouched|sg3") && after.includes("global|sg4"), "无关折叠条目不动");
}
{
  dom.window.localStorage.setItem("projectTree:sessionGroupCollapsed", JSON.stringify(["project|/x|sg1"]));
  relocateSessionGroupCollapsedKeys(OLD, NEW);
  eq(JSON.parse(dom.window.localStorage.getItem("projectTree:sessionGroupCollapsed") ?? "[]"), ["project|/x|sg1"],
    "无匹配 → 存储零改动");
}

// ── ③ 接线钉死 ───────────────────────────────────────────────────────────────
console.log("\ntl2180 ProjectTree relocateProject 接线");
{
  const slice = treeSource.slice(treeSource.indexOf("const relocateProject = async"), treeSource.indexOf("const reloadSessions"));
  ok(slice.includes("await app.RelocateProject(path, picked)"), "后端迁移仍是唯一事实源调用");
  ok(slice.indexOf("await app.RelocateProject(path, picked)") < slice.indexOf("relocateProjectGroupAssign"),
    "key 重写排在后端成功之后（失败不误伤）");
  ok(slice.includes("setAssign((current) => relocateProjectGroupAssign(current, path, picked))"), "assign 状态经重写函数推进");
  ok(slice.includes("relocateSessionGroupCollapsedKeys(path, picked)"), "折叠态 key 跟随重写");
}

console.log(`\n${passed} passed, ${failed} failed`);
if (failed > 0) process.exit(1);
