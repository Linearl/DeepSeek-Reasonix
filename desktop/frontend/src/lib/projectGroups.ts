// Project-level grouping: organize projects into user-defined groups (e.g.
// "Work", "Personal") so different project types are easy to manage (#9222).
// A project belongs to at most one group (single-select). Storage is local-only,
// following the existing project-tree localStorage precedent (WORKBENCH_*_KEY).

// 908：归属数据是 data-loss 面（用户唯一的分组归属副本），清理动作必须留下
// 可追溯的条数证据 —— 走 frontendLog（ring + console + desktop.log 三落点）。
import { reportFrontendLog } from "./frontendLog";

export interface ProjectGroup {
  id: string;
  title: string;
  sortOrder: number;
  // Task 892-B ⑤: arbitrary nesting, storage spelling `parent` (A-slice
  // handoff §2.1 — tool input uses parent_id, view/response uses parentId).
  // Absent = top level; legacy flat rosters load without ever growing it.
  parent?: string;
}

const GROUPS_KEY = "projectTree:groups";
const ASSIGN_KEY = "projectTree:projectGroupAssign";
const COLLAPSED_KEY = "projectTree:projectGroupCollapsed";

let groupSeq = 0;
// Exported for 892-B: the catalog write path generates ids frontend-side too
// (CreateProjectGroup takes an explicit groupID), same as the session path.
export function nextProjectGroupID(): string {
  groupSeq += 1;
  return `group-${groupSeq}-${Date.now().toString(36)}`;
}
const nextGroupID = nextProjectGroupID;

function read<T>(key: string): T | null {
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return null;
    return JSON.parse(raw) as T;
  } catch {
    return null;
  }
}

function write(key: string, value: unknown): void {
  try {
    localStorage.setItem(key, JSON.stringify(value));
  } catch {
    /* storage unavailable — grouping degrades to in-memory */
  }
}

export function loadProjectGroups(): ProjectGroup[] {
  const groups = read<ProjectGroup[]>(GROUPS_KEY);
  return Array.isArray(groups) ? groups : [];
}

function persistGroups(groups: ProjectGroup[]): void {
  write(GROUPS_KEY, groups);
}

export function loadProjectGroupAssign(): Record<string, string> {
  const assign = read<Record<string, string>>(ASSIGN_KEY);
  return assign && typeof assign === "object" ? assign : {};
}

// tl2293（GC 分组显示治本件）：catalog 模式采用后 localStorage 停写——归属
// 单一真相源收口到 organization（desktop-projects.json Projects[].ProjectGroup，
// 经 SetProjectGroup host 绑定写入）。门是一次性单向开关：ProjectTree 在首次
// catalog pull 成功后关掉写侧，legacy（无 bindings/旧后端/dev mock）模式保持
// 原localStorage 行为逐字节不变。
let assignPersistEnabled = true;

export function setProjectGroupAssignPersistEnabled(enabled: boolean): void {
  assignPersistEnabled = enabled;
}

// clearProjectGroupAssign removes the assign key itself (migration 收口：
// 停写+停读一起落——键没了，后续挂载 loadProjectGroupAssign 读到空，剩余
// 消费者走 backend 投影）。绕过写门：这是删除不是持久化。
export function clearProjectGroupAssign(): void {
  try {
    localStorage.removeItem(ASSIGN_KEY);
  } catch {
    /* storage unavailable — nothing to clear */
  }
}

function persistAssign(assign: Record<string, string>): void {
  if (!assignPersistEnabled) return;
  write(ASSIGN_KEY, assign);
}

// tl2293 归属/目录投影：catalog 模式下 roster 影子在迁移时已清空（892-B）、
// 归属键迁移后也删除，树外消费者（CollabInboxPanel hover 面包屑）再读
// localStorage 只会拿到空。ProjectTree 把自己的 groups/assign 态同步推到
// 这两个投影，消费者优先读投影、投影未建立（legacy 模式/首挂载 pull 未归）
// 时回退 localStorage 原读取。投影是同一状态的只读转发，唯一写者是
// ProjectTree——不是第二真相源。
let assignProjection: Record<string, string> | null = null;
let rosterProjection: ProjectGroup[] | null = null;

export function setProjectGroupAssignProjection(assign: Record<string, string>): void {
  assignProjection = assign;
}

export function setProjectGroupRosterProjection(groups: ProjectGroup[]): void {
  rosterProjection = groups;
}

export function projectGroupAssignView(): Record<string, string> {
  return assignProjection ?? loadProjectGroupAssign();
}

export function projectGroupRosterView(): ProjectGroup[] {
  return rosterProjection ?? loadProjectGroups();
}

// loadProjectGroupCollapsed restores the per-group expanded/collapsed state
// across app restarts and project-tree remounts. Only collapsed ids are
// persisted, so groups created later default to expanded. Local-only, same
// precedent as the groups/assign keys.
export function loadProjectGroupCollapsed(): ReadonlySet<string> {
  const raw = read<string[]>(COLLAPSED_KEY);
  return new Set(Array.isArray(raw) ? raw : []);
}

export function persistProjectGroupCollapsed(ids: ReadonlySet<string>): void {
  write(COLLAPSED_KEY, [...ids]);
}

// Session groups (#8194 family, ProjectTreeOrganization) carry their own
// collapse state keyed by `${organizationKey}|${groupId}`. It used to live
// only in component memory, so every reopen auto-expanded every group —
// persist it exactly like the project-group collapse above.
const SESSION_GROUP_COLLAPSED_KEY = "projectTree:sessionGroupCollapsed";

export function loadSessionGroupCollapsed(): ReadonlySet<string> {
  const raw = read<string[]>(SESSION_GROUP_COLLAPSED_KEY);
  return new Set(Array.isArray(raw) ? raw : []);
}

export function persistSessionGroupCollapsed(ids: ReadonlySet<string>): void {
  write(SESSION_GROUP_COLLAPSED_KEY, [...ids]);
}

// relocateSessionGroupCollapsedKeys rewrites the `${organizationKey}|${groupId}`
// collapse entries after a relocate (tl2180 顺手面): the key embeds the project
// root (`project|<root>|<groupId>`), so the moved project's session groups
// would reopen expanded while the dead path kept the collapsed markers.
export function relocateSessionGroupCollapsedKeys(fromRoot: string, toRoot: string): void {
  if (!fromRoot || !toRoot || fromRoot === toRoot) return;
  const fromKey = `project|${fromRoot}|`;
  const toKey = `project|${toRoot}|`;
  const raw = read<string[]>(SESSION_GROUP_COLLAPSED_KEY);
  if (!Array.isArray(raw)) return;
  let changed = false;
  const next = raw.map((entry) => {
    if (typeof entry === "string" && entry.startsWith(fromKey)) {
      changed = true;
      return `${toKey}${entry.slice(fromKey.length)}`;
    }
    return entry;
  });
  if (!changed) return;
  write(SESSION_GROUP_COLLAPSED_KEY, next);
}

// dropProjectGroupCollapsed removes a deleted group's collapsed marker so the
// persisted set never accumulates stale ids.
export function dropProjectGroupCollapsed(ids: ReadonlySet<string>, id: string): ReadonlySet<string> {
  if (!ids.has(id)) return ids;
  const next = new Set(ids);
  next.delete(id);
  persistProjectGroupCollapsed(next);
  return next;
}

export function addProjectGroup(title: string, groups: ProjectGroup[], parent?: string): { groups: ProjectGroup[]; group: ProjectGroup } {
  const next = [...groups];
  const order = next.reduce((max, g) => Math.max(max, g.sortOrder), -1) + 1;
  // parent is only set when given, so the legacy flat roster never grows a
  // `parent` key (A-slice migration compatibility, handoff §1.4).
  const group: ProjectGroup = { id: nextGroupID(), title: title.trim() || "Group", sortOrder: order, ...(parent ? { parent } : {}) };
  next.push(group);
  persistGroups(next);
  return { groups: next, group };
}

export function renameProjectGroup(groups: ProjectGroup[], id: string, title: string): ProjectGroup[] {
  const next = groups.map((g) => (g.id === id ? { ...g, title: title.trim() || g.title } : g));
  persistGroups(next);
  return next;
}

// deleteProjectGroup removes the group and its project assignments. If
// deleteProjects is true the caller is expected to also remove the projects;
// here we only clear the assignment (projects return to "ungrouped").
export function deleteProjectGroup(
  groups: ProjectGroup[],
  assign: Record<string, string>,
  id: string,
): { groups: ProjectGroup[]; assign: Record<string, string> } {
  const nextGroups = groups.filter((g) => g.id !== id);
  persistGroups(nextGroups);
  const nextAssign: Record<string, string> = {};
  for (const [root, groupId] of Object.entries(assign)) {
    if (groupId !== id) nextAssign[root] = groupId;
  }
  persistAssign(nextAssign);
  return { groups: nextGroups, assign: nextAssign };
}

// Task 827 ④: reorderProjectGroups moves one group before/after another and
// rewrites sortOrder to 0..n-1 so the field stays a dense ranking. The dropped
// order is persisted to the same GROUPS_KEY immediately, so a refresh or an
// app restart reads it back (acceptance ④). A drag whose endpoints vanished
// (another window dissolved a group mid-drag) is a no-op, mirroring the
// session-group moveGroup behaviour.
export function reorderProjectGroups(
  groups: ProjectGroup[],
  draggedId: string,
  targetId: string,
  position: "before" | "after",
): ProjectGroup[] {
  if (draggedId === targetId) return groups;
  const from = groups.findIndex((g) => g.id === draggedId);
  const to = groups.findIndex((g) => g.id === targetId);
  if (from < 0 || to < 0) return groups;
  const next = groups.slice();
  const [moved] = next.splice(from, 1);
  const targetIndex = next.findIndex((g) => g.id === targetId);
  next.splice(position === "before" ? targetIndex : targetIndex + 1, 0, moved);
  const ordered = next.map((g, index) => (g.sortOrder === index ? g : { ...g, sortOrder: index }));
  persistGroups(ordered);
  return ordered;
}

// moveProjectToGroup assigns a project root to a single group (pass null to
// ungroup). Single-select semantics, per #9222.
export function moveProjectToGroup(
  assign: Record<string, string>,
  root: string,
  groupId: string | null,
): Record<string, string> {
  const next = { ...assign };
  if (groupId === null) {
    delete next[root];
  } else {
    next[root] = groupId;
  }
  persistAssign(next);
  return next;
}

// relocateProjectGroupAssign rewrites the group-assignment key after a
// successful RelocateProject (tl2180). Group membership is stored under the
// project's root path, and the backend rewrite cannot touch localStorage —
// without this key rewrite the relocated project comes back ungrouped while
// the dead path keeps the assignment (the incident's "分组归属丢失"). Returns
// the same reference when nothing to rewrite so the caller can skip a render.
export function relocateProjectGroupAssign(
  assign: Record<string, string>,
  fromRoot: string,
  toRoot: string,
): Record<string, string> {
  if (!fromRoot || !toRoot || fromRoot === toRoot) return assign;
  const groupId = assign[fromRoot];
  if (groupId === undefined) return assign;
  const next: Record<string, string> = {};
  for (const [root, id] of Object.entries(assign)) {
    if (root === fromRoot) continue;
    next[root] = id;
  }
  next[toRoot] = groupId;
  persistAssign(next);
  return next;
}

export function groupForProject(assign: Record<string, string>, root?: string): string | null {
  if (!root) return null;
  return assign[root] ?? null;
}

// Task 892-B ⑤: after a catalog pull the local roster shadow is cleared — the
// backend is the source of truth from then on, and a leftover copy would
// resurrect deleted groups the next time the catalog comes back empty.
export function clearProjectGroupRoster(): void {
  persistGroups([]);
}

// pruneProjectGroupAssign drops assignments whose group id left the roster
// (deleted directly, or cascade-deleted as a child). Same-reference when
// nothing changed so setState can skip the render; persists when it did.
//
// 908（data-loss 返修）：空 roster 一律不清归属。拉取返回空集合是异常过渡态
// （启动竞态下 ManageSessionsList 为空/缺 projectGroups 字段，本地影子又已被
// 迁移清掉 → 返回 {roster: [], imported: false} 而非 null），按差集 prune 会
// 把全部归属一次清空并持久化（892B 引入的回归）。守卫：validIDs 空且归属非空
// → 跳过清理并 WARN；只有 roster 非空才按差集 prune，正常删组（其余组仍在）
// 语义不变。
export function pruneProjectGroupAssign(
  assign: Record<string, string>,
  validIDs: ReadonlySet<string>,
): Record<string, string> {
  if (validIDs.size === 0) {
    const kept = Object.keys(assign).length;
    if (kept > 0) {
      reportFrontendLog(
        "project-group-assign",
        "empty roster — prune skipped, assignments kept (908)",
        `kept=${kept}`,
        "warn",
      );
    }
    return assign;
  }
  const next: Record<string, string> = {};
  let changed = false;
  for (const [root, groupId] of Object.entries(assign)) {
    if (validIDs.has(groupId)) next[root] = groupId;
    else changed = true;
  }
  if (!changed) return assign;
  // 908 ②：清理前的归属快照入遥测 —— 归属一旦被清，条数证据必须可追溯。
  reportFrontendLog(
    "project-group-assign",
    "assignments pruned to roster",
    `before=${Object.keys(assign).length} kept=${Object.keys(next).length}`,
    "info",
  );
  persistAssign(next);
  return next;
}
