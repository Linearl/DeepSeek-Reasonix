import { asArray } from "./array";
import type { Translator } from "./i18n";
import { isRuntimeSessionNode, isTopicNode, type WorkbenchOrganizeMode, type WorkbenchSortMode } from "./projectTreeTopic";
import { topicActivityTime } from "./session";
import type { ProjectNode } from "./types";

export type PinnedTreeSections = {
  pinned: ProjectNode[];
  projects: ProjectNode[];
};

// Task 981 (sidebar flicker): a running session's lastActivityAt moves on every
// mid-turn autosave/write, so under pure activity sort its row climbs toward
// the folder top continuously and every other row shifts down with it — the
// reorder the user perceives as flicker. Bucketing ONLY running rows to
// minute granularity freezes their relative order inside a minute (ties fall
// through to the topicId tie-break) while leaving completed sessions on exact
// timestamps: the active row still rises to where its last completed minute
// puts it, it just stops jittering second by second. Report §6.4.
const ACTIVITY_BUCKET_MS = 60_000;

function bucketedActivityTime(node: ProjectNode): number {
  const activity = topicActivityTime(node);
  return node.running ? Math.floor(activity / ACTIVITY_BUCKET_MS) * ACTIVITY_BUCKET_MS : activity;
}

function topicSortValue(node: ProjectNode, sortMode: WorkbenchSortMode): number {
  if (sortMode === "created") return node.createdAt || node.lastActivityAt || 0;
  return bucketedActivityTime(node);
}

// Color sort rank for project/folder nodes: uncolored projects sink last, and
// matching colors cluster together in a stable order. `create`/`updated` modes
// ignore color entirely so the existing activity ordering is preserved.
const COLOR_SORT_ORDER = ["red", "orange", "amber", "green", "teal", "blue", "purple", "pink"];

function projectColorRank(projectColor?: string): number {
  if (!projectColor) return COLOR_SORT_ORDER.length;
  const index = COLOR_SORT_ORDER.indexOf(projectColor);
  return index < 0 ? COLOR_SORT_ORDER.length : index;
}

function projectSortValue(node: ProjectNode, sortMode: WorkbenchSortMode): number {
  return asArray(node.children).reduce((max, child) => {
    if (!isTopicNode(child)) return max;
    return Math.max(max, topicSortValue(child, sortMode));
  }, 0);
}

function manualTopicOrder(a: ProjectNode, b: ProjectNode): number {
  const aOrder = typeof a.sortOrder === "number" && a.sortOrder >= 0 ? a.sortOrder : Number.MAX_SAFE_INTEGER;
  const bOrder = typeof b.sortOrder === "number" && b.sortOrder >= 0 ? b.sortOrder : Number.MAX_SAFE_INTEGER;
  return aOrder === bOrder ? 0 : aOrder - bOrder;
}

function sortWorkbenchChildren(children: ProjectNode[], sortMode: WorkbenchSortMode): ProjectNode[] {
  return [...children].sort((a, b) => {
    if (!isTopicNode(a) || !isTopicNode(b)) return 0;
    if (Boolean(a.pinned) !== Boolean(b.pinned)) return a.pinned ? -1 : 1;
    const manualOrder = manualTopicOrder(a, b);
    if (manualOrder !== 0) return manualOrder;
    const activityOrder = topicSortValue(b, sortMode) - topicSortValue(a, sortMode);
    if (activityOrder !== 0) return activityOrder;
    const aKey = a.topicId || a.key;
    const bKey = b.topicId || b.key;
    return aKey < bKey ? -1 : aKey > bKey ? 1 : 0;
  });
}

export function arrangeWorkbenchTree(
  nodes: ProjectNode[],
  organizeMode: WorkbenchOrganizeMode,
  sortMode: WorkbenchSortMode,
): ProjectNode[] {
  const arranged = nodes.map((node) => {
    if (node.kind !== "project" && node.kind !== "global_folder") return node;
    return { ...node, children: sortWorkbenchChildren(asArray(node.children), sortMode) };
  });
  if (organizeMode === "project") {
    if (sortMode !== "color") return arranged;
    // Stable color grouping: uncolored sink last, same-color projects keep
    // their current relative order (original index as the tie-breaker).
    return arranged
      .map((node, index) => ({ node, index }))
      .sort((a, b) => {
        const rankA = projectColorRank(a.node.projectColor);
        const rankB = projectColorRank(b.node.projectColor);
        if (rankA !== rankB) return rankA - rankB;
        return a.index - b.index;
      })
      .map(({ node }) => node);
  }
  const mode = organizeMode === "recent" ? "updated" : sortMode;
  return [...arranged].sort((a, b) => {
    if (Boolean(a.pinned) !== Boolean(b.pinned)) return a.pinned ? -1 : 1;
    return projectSortValue(b, mode) - projectSortValue(a, mode);
  });
}

export function arrangeClassicProjectTree(nodes: ProjectNode[], sortMode: WorkbenchSortMode): ProjectNode[] {
  return arrangeWorkbenchTree(nodes, "project", sortMode);
}

export const CLASSIC_TOPIC_PREVIEW_LIMIT = 5;

export function classicTopicWindow(children: ProjectNode[], showAll: boolean): { visible: ProjectNode[]; hiddenCount: number } {
  if (showAll || children.length <= CLASSIC_TOPIC_PREVIEW_LIMIT) return { visible: children, hiddenCount: 0 };
  return {
    visible: children.slice(0, CLASSIC_TOPIC_PREVIEW_LIMIT),
    hiddenCount: children.length - CLASSIC_TOPIC_PREVIEW_LIMIT,
  };
}

function projectTreeTopicIdentity(node: ProjectNode): string | null {
  if ((!isTopicNode(node) && !isRuntimeSessionNode(node)) || !node.topicId) return null;
  const global = node.kind === "global_topic" || node.kind === "global_session";
  return `${global ? "global" : "project"}\u001f${global ? "" : node.root ?? ""}\u001f${node.topicId}`;
}

export function splitPinnedProjectTree(
  nodes: ProjectNode[],
  sortMode: WorkbenchSortMode,
  includePinnedProjects = true,
): PinnedTreeSections {
  const pinnedTopics: ProjectNode[] = [];
  const pinnedProjects: ProjectNode[] = [];
  const projects: ProjectNode[] = [];
  // A pinned topic shell can coexist briefly with a runtime session projection.
  // Collect identities first so its source folder cannot paint it twice.
  const pinnedTopicIdentities = new Set<string>();
  for (const node of nodes) {
    const identity = projectTreeTopicIdentity(node);
    if (identity && node.pinned) pinnedTopicIdentities.add(identity);
    if (node.kind !== "project" && node.kind !== "global_folder") continue;
    for (const child of asArray(node.children)) {
      const childIdentity = projectTreeTopicIdentity(child);
      if (childIdentity && child.pinned) pinnedTopicIdentities.add(childIdentity);
    }
  }

  for (const node of nodes) {
    if (!node) continue;
    const isFolder = node.kind === "project" || node.kind === "global_folder";
    if (!isFolder) {
      const identity = projectTreeTopicIdentity(node);
      if (node.pinned) pinnedTopics.push(node);
      else if (!identity || !pinnedTopicIdentities.has(identity)) projects.push(node);
      continue;
    }

    if (includePinnedProjects && node.pinned && node.kind === "project") {
      pinnedProjects.push(node);
      continue;
    }

    const nextChildren: ProjectNode[] = [];
    for (const child of asArray(node.children)) {
      const identity = projectTreeTopicIdentity(child);
      if (isTopicNode(child) && child.pinned) {
        pinnedTopics.push(child);
        continue;
      }
      if (identity && pinnedTopicIdentities.has(identity)) continue;
      nextChildren.push(child);
    }
    projects.push({ ...node, children: nextChildren });
  }

  pinnedTopics.sort((a, b) => topicSortValue(b, sortMode) - topicSortValue(a, sortMode));
  pinnedProjects.sort((a, b) => projectSortValue(b, sortMode) - projectSortValue(a, sortMode));
  return { pinned: [...pinnedTopics, ...pinnedProjects], projects };
}

// Task 186: the Global folder legitimately carries the host's own workspace
// root, and the backend whitelist keeps that root out of the project list.
// This render-side backstop drops a project node pointing at that same root,
// so even a backend path that forgets the whitelist cannot put the builtin
// workspace back into the sidebar as a manageable project. Everything else —
// including the Global folder itself — passes through untouched.
export function projectTreeWithoutBuiltinWorkspaceNodes(projects: ProjectNode[]): ProjectNode[] {
  const globalRoot = projects.find((node) => node.kind === "global_folder")?.root;
  if (!globalRoot) return projects;
  return projects.filter((node) => node.kind !== "project" || node.root !== globalRoot);
}

// Task 403 (upstream #10957→#10963): while the first project-tree read is in
// flight the sidebar must not paint the "no projects yet" empty state — it is
// visually identical to "data lost". Tri-state body: a loading row until the
// first read settles, then rows, and only a settled empty read shows the
// empty state.
export type ProjectTreeBodyState = "loading" | "rows" | "empty";

export function projectTreeBodyState(options: { initialReadSettled: boolean; hasRows: boolean }): ProjectTreeBodyState {
  if (!options.initialReadSettled) return "loading";
  return options.hasRows ? "rows" : "empty";
}

export function revealLabelKey(platform: string): "projectTree.revealInFinder" | "projectTree.revealInExplorer" | "projectTree.revealInFileManager" {
  if (platform === "darwin") return "projectTree.revealInFinder";
  if (platform === "windows") return "projectTree.revealInExplorer";
  return "projectTree.revealInFileManager";
}

export function projectColorLabel(t: Translator, color?: string): string {
  switch (color) {
    case "red": return t("projectTree.colorRed");
    case "orange": return t("projectTree.colorOrange");
    case "amber": return t("projectTree.colorAmber");
    case "green": return t("projectTree.colorGreen");
    case "teal": return t("projectTree.colorTeal");
    case "blue": return t("projectTree.colorBlue");
    case "purple": return t("projectTree.colorPurple");
    case "pink": return t("projectTree.colorPink");
    default: return t("projectTree.colorDefault");
  }
}
