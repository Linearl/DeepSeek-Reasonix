// Run: tsx src/__tests__/tl2293-project-group-assign-sync.test.tsx
//
// tl2293（包158，GC 分组显示治本件）：项目分组归属同步写入 organization。
//   ① 停写门：catalog 采用后 localStorage assign 键停写（move/delete-dissolve/
//      relocate/prune 四个写点共用 persistAssign 门），legacy 模式逐字节不变；
//      clearProjectGroupAssign 绕门直删（迁移收口=停写+停读）。
//   ② 投影：树外消费者（CollabInboxPanel hover）读投影优先、localStorage 回退。
//   ③ setProjectGroupViaCatalog：参数钉（null→空串=取消分组）、缺绑定/失败→false。
//   ④ pull 携带 store 归属映射；缺字段读为空 map。
//   ⑤ 迁移：只补空位（backend 已有 root 跳过，绝不覆盖新态）、死组/空值跳过、
//      单条失败不搁浅、收口删键；缺 SetProjectGroup 绑定（legacy）不动键。
//   ⑥ ProjectTree 接线源码钉：handleMoveToGroup 同步写（破坏即红——删同步写
//      →本用例红）、hydrate setAssign(pull.assignments)、一次性迁移+停写门、
//      新建分组 catalog→assign→refresh 顺序、relocate 仅 legacy 重写键。
//   ⑦ CollabInboxPanel 读口切投影（localStorage 直读清零）。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { JSDOM } from "jsdom";
import type { ProjectGroupCatalogBindings } from "../lib/projectGroupCatalog";
import type { ManageSessionsGroupResult, ManageSessionsListResult } from "../lib/types";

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
  const same = actual === expected || JSON.stringify(actual) === JSON.stringify(expected);
  if (same) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

// jsdom 提供 localStorage（projectGroups lib 的行为级验证）。
const dom = new JSDOM("<!doctype html><html><body></body></html>", { url: "http://localhost/" });
(globalThis as unknown as { localStorage: Storage }).localStorage = dom.window.localStorage;

// 库在 DOM 全局安装后动态加载（bridge 模块在加载时探测 window）。
const {
  clearProjectGroupAssign,
  deleteProjectGroup,
  loadProjectGroupAssign,
  moveProjectToGroup,
  pruneProjectGroupAssign,
  projectGroupAssignView,
  projectGroupRosterView,
  relocateProjectGroupAssign,
  setProjectGroupAssignPersistEnabled,
  setProjectGroupAssignProjection,
  setProjectGroupRosterProjection,
} = await import("../lib/projectGroups");
const {
  migrateProjectGroupAssignments,
  pullProjectGroupCatalog,
  setProjectGroupViaCatalog,
} = await import("../lib/projectGroupCatalog");

const ASSIGN_KEY = "projectTree:projectGroupAssign";
const thisFile = fileURLToPath(import.meta.url);
const dir = dirname(thisFile);
const treeSource = readFileSync(resolve(dir, "../components/ProjectTree.tsx"), "utf8");
const inboxSource = readFileSync(resolve(dir, "../components/CollabInboxPanel.tsx"), "utf8");

function rawAssign(): Record<string, string> {
  const raw = dom.window.localStorage.getItem(ASSIGN_KEY);
  return raw ? (JSON.parse(raw) as Record<string, string>) : {};
}

// ── ① 停写门（先验 legacy 基线，再关门） ─────────────────────────────────────
console.log("\ntl2293① localStorage 停写门（legacy 基线 → catalog 采用后停写）");
{
  dom.window.localStorage.clear();
  // 基线：门开着（legacy 模式）→ 四个写点照旧持久化。
  const moved = moveProjectToGroup({}, "/a", "g1");
  eq(rawAssign(), { "/a": "g1" }, "legacy 基线：move 照旧持久化");
  deleteProjectGroup([{ id: "g1", title: "G1", sortOrder: 0 }], moved, "g1");
  eq(rawAssign(), {}, "legacy 基线：删组清归属并持久化（既有语义）");
  relocateProjectGroupAssign(moveProjectToGroup({}, "/old", "g1"), "/old", "/new");
  eq(rawAssign(), { "/new": "g1" }, "legacy 基线：relocate 键重写持久化（tl2180 不回归）");
  pruneProjectGroupAssign({ "/a": "g1", "/b": "dead" }, new Set(["g1"]));
  eq(rawAssign(), { "/a": "g1" }, "legacy 基线：prune 持久化");

  // 关门：catalog 采用后的单向开关。
  setProjectGroupAssignPersistEnabled(false);
  moveProjectToGroup({}, "/x", "g1");
  eq(rawAssign(), { "/a": "g1" }, "停写门：move 不再持久化（视图态照常返回）");
  eq(moveProjectToGroup({}, "/x", "g1"), { "/x": "g1" }, "停写门：move 返回值仍是完整视图态");
  const groupsAfterDelete = deleteProjectGroup([{ id: "g1", title: "G1", sortOrder: 0 }], { "/a": "g1" }, "g1");
  eq(groupsAfterDelete.assign, {}, "停写门：删组视图态归属仍清（既有语义不回归）");
  eq(rawAssign(), { "/a": "g1" }, "停写门：删组不再持久化归属");
  relocateProjectGroupAssign({ "/old": "g1" }, "/old", "/new");
  eq(rawAssign(), { "/a": "g1" }, "停写门：relocate 不再持久化（catalog 模式由 backend 携带）");
  pruneProjectGroupAssign({ "/a": "g1", "/b": "dead" }, new Set(["g1"]));
  eq(rawAssign(), { "/a": "g1" }, "停写门：prune 不再持久化");
  clearProjectGroupAssign();
  eq(dom.window.localStorage.getItem(ASSIGN_KEY), null, "clearProjectGroupAssign 绕门直删键（迁移收口）");
}

// ── ② 投影（树外消费者读口） ────────────────────────────────────────────────
console.log("\ntl2293② 投影（投影优先 / localStorage 回退）");
{
  dom.window.localStorage.clear();
  localStorage.setItem(ASSIGN_KEY, JSON.stringify({ "/legacy": "g0" }));
  eq(projectGroupAssignView(), { "/legacy": "g0" }, "投影未建立 → 回退 localStorage");
  setProjectGroupAssignProjection({ "/a": "g1" });
  setProjectGroupRosterProjection([{ id: "g1", title: "Store", sortOrder: 0 }]);
  eq(projectGroupAssignView(), { "/a": "g1" }, "投影建立 → 读投影（store 真相转发）");
  eq(projectGroupRosterView().map((g) => g.id), ["g1"], "roster 投影同转发");
}

// ── ③ via-catalog 包装参数钉 ────────────────────────────────────────────────
console.log("\ntl2293③ setProjectGroupViaCatalog（参数钉 / 缺绑定 / 失败）");
{
  const calls: Array<[string, string]> = [];
  const bindings: ProjectGroupCatalogBindings = {
    SetProjectGroup: async (root, groupID) => {
      calls.push([root, groupID]);
      return { kind: "projectAssign", groupId: groupID, applied: true } as ManageSessionsGroupResult;
    },
  };
  ok(await setProjectGroupViaCatalog(bindings, "/a", "g1"), "归组成功返回 true");
  eq(calls.pop(), ["/a", "g1"], "参数逐位（root, groupID）");
  ok(await setProjectGroupViaCatalog(bindings, "/a", null), "取消分组（null）成功");
  eq(calls.pop(), ["/a", ""], "null 归一为空串（后端 ungroup 拼法）");
  ok(await setProjectGroupViaCatalog({}, "/a", "g1") === false, "缺 SetProjectGroup 绑定 → false（legacy 不炸）");
  ok(await setProjectGroupViaCatalog({ SetProjectGroup: async () => { throw new Error("no"); } }, "/a", "g1") === false,
    "后端报错 → false（调用方回拉收敛）");
}

// ── ④ pull 携带归属映射 ─────────────────────────────────────────────────────
console.log("\ntl2293④ pullProjectGroupCatalog 携带 store 归属映射");
{
  const bindings: ProjectGroupCatalogBindings = {
    ManageSessionsList: async () => ({
      groups: {},
      projectGroups: [{ id: "g1", title: "G1", depth: 0, sortOrder: 0 }],
      sessions: [],
      projectAssignments: { "/a": "g1", "/empty": "" },
    } as unknown as ManageSessionsListResult),
  };
  const pull = await pullProjectGroupCatalog(bindings, []);
  eq(pull?.assignments, { "/a": "g1" }, "归属映射随 pull 返回（空值条目剔除）");
  const noField: ProjectGroupCatalogBindings = {
    ManageSessionsList: async () => ({ groups: {}, projectGroups: [], sessions: [] } as unknown as ManageSessionsListResult),
  };
  const pull2 = await pullProjectGroupCatalog(noField, []);
  eq(pull2?.assignments, {}, "缺 projectAssignments 字段（旧后端）读为空 map");
}

// ── ⑤ 迁移（只补空位 / 收口删键 / legacy 不动键） ────────────────────────────
console.log("\ntl2293⑤ localStorage→store 存量迁移（fill-blanks + 删键收口）");
{
  dom.window.localStorage.clear();
  const writes: Array<[string, string]> = [];
  let applied = true;
  const bindings: ProjectGroupCatalogBindings = {
    SetProjectGroup: async (root, groupID) => {
      if (root === "/broken") throw new Error("boom"); // 单条失败不搁浅其余
      writes.push([root, groupID]);
      return { kind: "projectAssign", groupId: groupID, applied } as ManageSessionsGroupResult;
    },
  };
  localStorage.setItem(ASSIGN_KEY, JSON.stringify({
    "/fresh": "g1",       // backend 没有该 root → 迁移
    "/owned": "g1",       // backend 已有归属 → 跳过（绝不覆盖新态）
    "/dead-group": "gX",  // 组已离开 roster → 跳过（prune 语义）
    "/empty": "",         // 空值 → 跳过
    "": "g1",             // 空 root → 跳过
    "/broken": "g1",      // 写失败 → 不搁浅其余
    "/last": "g2",        // 失败之后仍迁移
  }));
  const migrated = await migrateProjectGroupAssignments(
    bindings,
    new Set(["g1", "g2"]),
    { "/owned": "g1" },
  );
  eq(writes, [["/fresh", "g1"], ["/last", "g2"]], "只补空位：backend 已有/死组/空值/空 root 全跳过");
  eq(migrated, 2, "返回迁移条数（applied 计数）");
  eq(dom.window.localStorage.getItem(ASSIGN_KEY), null, "迁移收口：assign 键删除（此后停读停写）");
  eq(loadProjectGroupAssign(), {}, "收口后 raw 读为空（后续挂载不再吃 localStorage）");

  // applied=false（幂等 no-op）不计迁移数，但收口照做。
  dom.window.localStorage.clear();
  localStorage.setItem(ASSIGN_KEY, JSON.stringify({ "/same": "g1" }));
  applied = false;
  const zero = await migrateProjectGroupAssignments(bindings, new Set(["g1"]), {}, { "/same": "g1" });
  eq(zero, 0, "幂等 no-op（applied=false）不计迁移数");
  eq(dom.window.localStorage.getItem(ASSIGN_KEY), null, "no-op 情形键同样收口删除");

  // 缺绑定（legacy 后端）→ 0 且键保留（兼容态不下手）。
  dom.window.localStorage.clear();
  localStorage.setItem(ASSIGN_KEY, JSON.stringify({ "/keep": "g1" }));
  eq(await migrateProjectGroupAssignments({}, new Set(["g1"]), {}), 0, "缺 SetProjectGroup 绑定 → 不迁移");
  eq(loadProjectGroupAssign(), { "/keep": "g1" }, "legacy 兼容态：键保留不动");
}

// ── ⑥ ProjectTree 接线源码钉（破坏即红） ─────────────────────────────────────
console.log("\ntl2293⑥ ProjectTree 接线（同步写破坏即红 / hydrate / 迁移一次性 / 新建顺序 / relocate 门）");
{
  // 破坏即红主用例：handleMoveToGroup 必须带 store 同步写——删掉这两行 → 本用例红。
  ok(treeSource.includes("void setProjectGroupViaCatalog(projectGroupCatalogRef.current, root, groupId);"),
    "handleMoveToGroup 同步写 organization（破坏即红：删同步写 → 用例红）");
  ok(treeSource.includes("if (projectGroupsFromCatalog) {"), "同步写以 catalog 模式为门（legacy 逐字节不变）");
  ok(treeSource.includes("setAssign(pull.assignments);"),
    "catalog 模式归属读源 = store payload（hydrate 替代 prune）");
  ok(treeSource.includes("assignMigrationDoneRef.current = true;"),
    "迁移一次性（ref 单次闸）");
  ok(treeSource.includes("setProjectGroupAssignPersistEnabled(false);"),
    "catalog 采用即关 localStorage 写门");
  ok(treeSource.includes("void migrateProjectGroupAssignments("),
    "首次 catalog pull 触发存量迁移");
  const createIdx = treeSource.indexOf("await createProjectGroupViaCatalog(projectGroupCatalogRef.current, groupID, trimmed, null);");
  const assignIdx = treeSource.indexOf("if (root) await setProjectGroupViaCatalog(projectGroupCatalogRef.current, root, groupID);");
  const refreshIdx = treeSource.indexOf("await refreshProjectGroups();", createIdx > 0 ? createIdx : 0);
  ok(createIdx > 0 && assignIdx > createIdx && refreshIdx > assignIdx,
    "新建分组顺序：catalog 建条目 → 归属写 → 回拉（归属校验先于读回）");
  const relocateIdx = treeSource.indexOf("if (!projectGroupsFromCatalog) {");
  ok(relocateIdx > -1 && treeSource.indexOf("relocateProjectGroupAssign(current, path, picked)") > relocateIdx,
    "relocate 键重写仅 legacy 模式（catalog 模式归属随 Root 重写由 backend 携带）");
  ok(treeSource.includes("setProjectGroupRosterProjection(groups);") && treeSource.includes("setProjectGroupAssignProjection(assign);"),
    "groups/assign 投影每次渲染同步（树外消费者读口）");
  ok(treeSource.includes("typeof projectGroupCatalogRef.current.SetProjectGroup === \"function\""),
    "hydrate 以 SetProjectGroup 绑定存在为门（同构建族才切读源，legacy 走 908 prune）");
  // 类型面：list payload 带归属字段。
  const typesSource = readFileSync(resolve(dir, "../lib/sessionCatalogTypes.ts"), "utf8");
  ok(typesSource.includes("projectAssignments?: Record<string, string>;"),
    "ManageSessionsListResult 类型带 projectAssignments（store 归属映射）");
}

// ── ⑦ CollabInboxPanel 读口 ─────────────────────────────────────────────────
console.log("\ntl2293⑦ CollabInboxPanel 读口（投影替代 localStorage 直读）");
{
  ok(inboxSource.includes("groupForProject(projectGroupAssignView(), row.workspaceRoot)"),
    "hover 归属读投影（catalog 模式 localStorage 影子已清，直读必空）");
  ok(inboxSource.includes("projectGroupRosterView().find((g) => g.id === groupId)"),
    "hover 组名读 roster 投影");
  ok(!inboxSource.includes("loadProjectGroupAssign(") && !inboxSource.includes("loadProjectGroups("),
    "guard: localStorage 直读已从 CollabInboxPanel 清除");
}

process.stdout.write(`\ntl2293-project-group-assign-sync: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
