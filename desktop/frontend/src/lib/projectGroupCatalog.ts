// Task 892-B ⑤: project-group roster migration — the A-slice backend keeps
// the roster in desktop-projects.json (top-level `projectGroups`, the
// "catalog"); the frontend used to keep it in localStorage only. Read via
// ManageSessionsList, write via Create/Rename/DeleteProjectGroup. One-time
// import when the catalog is empty and localStorage still has groups; from
// then on the backend is the source of truth (handoff §三.2).
//
// tl2293 (包158): the last 892-A residual closes — project→group ASSIGNMENTS
// now write through too (SetProjectGroup → desktop-projects.json
// Projects[].ProjectGroup), with the localStorage assign key migrated once
// (fill-blanks only, never overwriting newer backend state) and then deleted:
// the store is the single source of truth and the manifest/tabs group keys
// stop shipping empty values. Roster/sortOrder residuals below are unchanged.
//
// Residuals by design (handoff §一.1 — no backend API in 892-A):
//   • sortOrder stays a localStorage shadow (no reorder API for project
//     groups; the catalog appends in creation order).
// Every method is optional: without the binding (older backend / dev mock)
// pull returns null and the caller keeps the pure-local behavior.

import { app } from "./bridge";
import { asArray } from "./array";
import { clearProjectGroupAssign, loadProjectGroupAssign } from "./projectGroups";
import type { ProjectGroup } from "./projectGroups";
import type { DeleteGroupsPlan, ManageSessionsGroupResult, ManageSessionsListResult } from "./types";

export interface ProjectGroupCatalogBindings {
  ManageSessionsList?: () => Promise<ManageSessionsListResult>;
  CreateProjectGroup?: (groupID: string, title: string, parentID: string) => Promise<ManageSessionsGroupResult>;
  RenameProjectGroup?: (groupID: string, title: string) => Promise<ManageSessionsGroupResult>;
  DeleteProjectGroup?: (groupID: string, cascade: boolean, confirm: boolean) => Promise<ManageSessionsGroupResult>;
  // tl2293: project→group assignment setter (backend may predate it — absent
  // binding keeps the legacy localStorage-only assignment behavior).
  SetProjectGroup?: (root: string, groupID: string) => Promise<ManageSessionsGroupResult>;
}

// The bridge proxies any method to window.go.main.App at call time, so the
// A-slice methods reach the backend even though the generated wailsjs d.ts in
// this branch predates them. Typed through this narrow optional interface.
export function defaultProjectGroupCatalogBindings(): ProjectGroupCatalogBindings {
  return app as unknown as ProjectGroupCatalogBindings;
}

// catalogToProjectGroups maps the view spelling (parentId) to the storage
// spelling (parent); sortOrder is the backend's own ranking.
export function catalogToProjectGroups(
  views: ManageSessionsListResult["projectGroups"] | undefined,
): ProjectGroup[] {
  return asArray(views).map((view, index) => ({
    id: view.id,
    title: view.title,
    sortOrder: typeof view.sortOrder === "number" ? view.sortOrder : index,
    ...(view.parentId ? { parent: view.parentId } : {}),
  }));
}

export interface ProjectGroupPull {
  roster: ProjectGroup[];
  /** imported: a one-time catalog import just ran (caller should clear the
   * localStorage roster shadow so deleted groups cannot resurrect). */
  imported: boolean;
  /** assignments: the store-side project→group map (tl2293). Empty until the
   * backend populates it; catalog-mode callers hydrate from here instead of
   * localStorage. */
  assignments: Record<string, string>;
}

// pullProjectGroupCatalog reads the catalog; null means "no binding / read
// failed — stay on localStorage". When the catalog is empty and localStorage
// still holds groups, each local group is created once (parents first so a
// nested roster imports in one pass); a failed create is skipped and the rest
// still migrate.
export async function pullProjectGroupCatalog(
  bindings: ProjectGroupCatalogBindings,
  local: ProjectGroup[],
): Promise<ProjectGroupPull | null> {
  if (typeof bindings.ManageSessionsList !== "function") return null;
  try {
    const first = await bindings.ManageSessionsList();
    let roster = catalogToProjectGroups(first.projectGroups);
    const assignments = assignmentMap(first.projectAssignments);
    if (roster.length === 0 && local.length > 0 && typeof bindings.CreateProjectGroup === "function") {
      const parentsFirst = [...local].sort((a, b) => Number(Boolean(a.parent)) - Number(Boolean(b.parent)));
      for (const group of parentsFirst) {
        try {
          await bindings.CreateProjectGroup(group.id, group.title, group.parent ?? "");
        } catch {
          /* one bad group must not strand the rest of the migration */
        }
      }
      const again = await bindings.ManageSessionsList();
      roster = catalogToProjectGroups(again.projectGroups);
      return { roster, imported: true, assignments: assignmentMap(again.projectAssignments) };
    }
    return { roster, imported: false, assignments };
  } catch {
    return null;
  }
}

// assignmentMap normalizes the store-side assignment payload: only string
// entries with a non-empty value survive (an absent/legacy backend field is
// just an empty map).
function assignmentMap(payload: ManageSessionsListResult["projectAssignments"] | undefined): Record<string, string> {
  const out: Record<string, string> = {};
  if (!payload || typeof payload !== "object") return out;
  for (const [root, groupID] of Object.entries(payload)) {
    if (typeof groupID === "string" && groupID !== "" && root !== "") out[root] = groupID;
  }
  return out;
}

// createProjectGroupViaCatalog writes one group; false when the write did not
// go through (missing binding or backend error — the caller re-pulls either
// way, so a slow failure still converges on the backend truth).
export async function createProjectGroupViaCatalog(
  bindings: ProjectGroupCatalogBindings,
  groupID: string,
  title: string,
  parentID: string | null,
): Promise<boolean> {
  if (typeof bindings.CreateProjectGroup !== "function") return false;
  try {
    await bindings.CreateProjectGroup(groupID, title, parentID ?? "");
    return true;
  } catch {
    return false;
  }
}

export async function renameProjectGroupViaCatalog(
  bindings: ProjectGroupCatalogBindings,
  groupID: string,
  title: string,
): Promise<boolean> {
  if (typeof bindings.RenameProjectGroup !== "function") return false;
  try {
    await bindings.RenameProjectGroup(groupID, title);
    return true;
  } catch {
    return false;
  }
}

// proposeProjectGroupDelete: A-slice 提案制 — confirm=false returns the plan
// with zero writes; null = no binding / proposal failed (caller falls back to
// the legacy local dissolve).
export async function proposeProjectGroupDelete(
  bindings: ProjectGroupCatalogBindings,
  groupID: string,
): Promise<DeleteGroupsPlan | null> {
  if (typeof bindings.DeleteProjectGroup !== "function") return null;
  try {
    const result = await bindings.DeleteProjectGroup(groupID, false, false);
    return result.plan ?? { deleted: [groupID] };
  } catch {
    return null;
  }
}

// executeProjectGroupDelete commits the confirmed deletion: children are
// promoted unless cascade deletes the whole subtree. Projects themselves are
// never deleted — pointing ones get ungrouped (backend clears the field).
export async function executeProjectGroupDelete(
  bindings: ProjectGroupCatalogBindings,
  groupID: string,
  cascade: boolean,
): Promise<void> {
  if (typeof bindings.DeleteProjectGroup !== "function") return;
  try {
    await bindings.DeleteProjectGroup(groupID, cascade, true);
  } catch {
    /* the caller's re-pull reflects whatever the backend actually did */
  }
}

// setProjectGroupViaCatalog writes one project→group assignment through the
// host (tl2293); null ungroups. False when the write did not go through
// (missing binding or backend error) — the caller's next pull reflects the
// store truth either way.
export async function setProjectGroupViaCatalog(
  bindings: ProjectGroupCatalogBindings,
  root: string,
  groupID: string | null,
): Promise<boolean> {
  if (typeof bindings.SetProjectGroup !== "function") return false;
  try {
    await bindings.SetProjectGroup(root, groupID ?? "");
    return true;
  } catch {
    return false;
  }
}

// migrateProjectGroupAssignments replays the localStorage assign key into the
// store once (tl2293). Strictly fill-blanks: a root the backend already has
// an assignment for is skipped, so a stale local copy can never overwrite
// newer store state; entries whose group left the roster are skipped too
// (prune semantics, 908 family). The key is removed afterwards — 停写+停读
// 一起收口，写侧从此单源。Returns how many entries migrated.
export async function migrateProjectGroupAssignments(
  bindings: ProjectGroupCatalogBindings,
  validIDs: ReadonlySet<string>,
  current: Record<string, string>,
  local: Record<string, string> = loadProjectGroupAssign(),
): Promise<number> {
  if (typeof bindings.SetProjectGroup !== "function") return 0;
  let migrated = 0;
  for (const [root, groupID] of Object.entries(local)) {
    if (!root || typeof groupID !== "string" || groupID === "") continue;
    if (!validIDs.has(groupID)) continue;
    if (current[root]) continue;
    try {
      const result = await bindings.SetProjectGroup(root, groupID);
      if (result?.applied) migrated += 1;
    } catch {
      /* one bad entry must not strand the rest of the migration */
    }
  }
  clearProjectGroupAssign();
  return migrated;
}
