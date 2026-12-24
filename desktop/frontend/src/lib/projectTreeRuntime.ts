import { asArray } from "./array";
import { createRafSignal } from "./rafBatch";
import { runtimeStateStore } from "./runtimeStateStore";
import type { ProjectNode, ProjectRuntimeTopic, ProjectTreeRuntimeSnapshot } from "./types";

const noExcludedTopicIds: ReadonlySet<string> = new Set();

function withoutRuntimeState(node: ProjectNode): ProjectNode {
  return { ...node, open: undefined, running: undefined, status: undefined, children: [] };
}

function runtimeChildren(runtime: ProjectNode, catalog?: ProjectNode): ProjectNode[] {
  const known = new Map(asArray(catalog?.children).map(child => [child.key, child]));
  return asArray(runtime.children).map(child => {
    const metadata = known.get(child.key);
    return metadata ? { ...metadata, open: child.open, running: child.running, status: child.status,
      children: runtimeChildren(child, metadata) } : child;
  });
}

function runtimeTopicKey(scope: string, workspaceRoot: string, topicId: string): string {
  return `${scope}\u0000${workspaceRoot}\u0000${topicId}`;
}

function sameOwnFields(current: ProjectNode, next: ProjectNode): boolean {
  const keys = new Set([...Object.keys(current), ...Object.keys(next)]);
  keys.delete("children");
  for (const key of keys) {
    if (current[key as keyof ProjectNode] !== next[key as keyof ProjectNode]) return false;
  }
  return true;
}

function reconcileNode(current: ProjectNode | undefined, next: ProjectNode): ProjectNode {
  const currentChildren = asArray(current?.children);
  const currentByKey = new Map(currentChildren.map((child) => [child.key, child]));
  const nextChildren = asArray(next.children).map((child) => reconcileNode(currentByKey.get(child.key), child));
  if (current
    && sameOwnFields(current, next)
    && currentChildren.length === nextChildren.length
    && currentChildren.every((child, index) => child === nextChildren[index])) {
    return current;
  }
  return { ...next, children: nextChildren };
}

function rememberResidentTopics(
  tree: ProjectNode[],
  residentTopics: Map<string, ProjectNode>,
  excludedTopicIds: ReadonlySet<string>,
): Set<string> {
  const catalogKeys = new Set<string>();
  for (const project of tree) {
    if (project.kind !== "project" && project.kind !== "global_folder") continue;
    const scope = project.kind === "project" ? "project" : "global";
    const root = scope === "project" ? project.root ?? "" : "";
    for (const topic of asArray(project.children)) {
      if (topic.runtimeOnly || !topic.topicId || excludedTopicIds.has(topic.topicId)) continue;
      const key = runtimeTopicKey(scope, root, topic.topicId);
      catalogKeys.add(key);
      residentTopics.set(key, { ...withoutRuntimeState(topic), children: asArray(topic.children) });
    }
  }
  return catalogKeys;
}

function activeRuntimeTopicKeys(
  topics: ProjectRuntimeTopic[],
  excludedTopicIds: ReadonlySet<string>,
  archivedTopicIds: ReadonlySet<string> = noExcludedTopicIds,
): Set<string> {
  return new Set(topics.flatMap((topic) => {
    const topicId = topic.node.topicId;
    if (!topicId || excludedTopicIds.has(topicId) || archivedTopicIds.has(topicId)) return [];
    return [runtimeTopicKey(topic.scope, topic.scope === "project" ? topic.workspaceRoot ?? "" : "", topicId)];
  }));
}

// tl2471: a confirmed-archived topic must never ride a stale runtime snapshot
// back into the tree as a runtime-only shell (the Global-group empty row that
// vanished only on fold/unfold). The announced set lives for the session and
// gains a topicId when its archive commits on the backend; the catalog is the
// authoritative un-archive signal, so a topicId present as a catalog row
// (restored from trash) drops out of the effective set here and its runtime
// surface — live-badge merge and runtime-only rows alike — resumes.
export function projectTreeEffectiveArchivedTopics(
  tree: ProjectNode[],
  archivedTopicIds: ReadonlySet<string>,
): ReadonlySet<string> {
  if (archivedTopicIds.size === 0) return archivedTopicIds;
  const present = new Set<string>();
  for (const project of tree) {
    if (project.kind !== "project" && project.kind !== "global_folder") continue;
    for (const node of asArray(project.children)) {
      if (!node.runtimeOnly && node.topicId) present.add(node.topicId);
    }
  }
  const effective = new Set<string>();
  for (const topicId of archivedTopicIds) {
    if (!present.has(topicId)) effective.add(topicId);
  }
  return effective;
}

function pruneResidentTopics(
  residentTopics: Map<string, ProjectNode>,
  catalogKeys: ReadonlySet<string>,
  runtimeKeys: ReadonlySet<string>,
) {
  for (const key of residentTopics.keys()) {
    if (!catalogKeys.has(key) && !runtimeKeys.has(key)) residentTopics.delete(key);
  }
}

// This structural-sharing overlay is loaded after the project tree mounts so
// runtime reconciliation does not enlarge the first-paint bundle. Subscription
// still precedes the initial snapshot read, so loading the module cannot lose
// an ownership transition.
export function projectTreeApplyRuntimeTopics(
  tree: ProjectNode[],
  topics: ProjectRuntimeTopic[],
  excludedTopicIds: ReadonlySet<string> = noExcludedTopicIds,
  residentTopics?: ReadonlyMap<string, ProjectNode>,
  archivedTopicIds: ReadonlySet<string> = noExcludedTopicIds,
): ProjectNode[] {
  // tl2471: the archived reconciliation runs BEFORE the runtimeOnly insertion,
  // so a stale snapshot that still lists an archived topic cannot construct the
  // empty shell — the tombstones alone only covered the catalog-response race.
  const archived = projectTreeEffectiveArchivedTopics(tree, archivedTopicIds);
  const nextTree = tree.map((project) => {
    if (project.kind !== "project" && project.kind !== "global_folder") return project;
    const scope = project.kind === "project" ? "project" : "global";
    const root = scope === "project" ? project.root ?? "" : "";
    const runtimeByTopic = new Map(topics
      .filter((topic) => topic.node.topicId
        && !excludedTopicIds.has(topic.node.topicId)
        && !archived.has(topic.node.topicId)
        && topic.scope === scope
        && (scope !== "project" || topic.workspaceRoot === root))
      .map((topic) => [topic.node.topicId!, topic]));
    const currentChildren = asArray(project.children);
    const base: ProjectNode[] = [];
    for (const node of currentChildren) {
      if (node.runtimeOnly || excludedTopicIds.has(node.topicId ?? "")) continue;
      const runtime = node.topicId ? runtimeByTopic.get(node.topicId) : undefined;
      if (runtime) runtimeByTopic.delete(node.topicId!);
      const next = runtime ? {
        ...withoutRuntimeState(node),
        sessionPath: runtime.node.sessionPath,
        open: runtime.node.open,
        running: runtime.node.running,
        status: runtime.node.status,
        children: runtimeChildren(runtime.node, node),
      } : withoutRuntimeState(node);
      base.push(reconcileNode(node, next));
    }
    const runtimeOnly: ProjectNode[] = [];
    for (const topic of runtimeByTopic.values()) {
      const topicId = topic.node.topicId!;
      const current = currentChildren.find((node) => node.runtimeOnly && node.topicId === topicId);
      const resident = residentTopics?.get(runtimeTopicKey(scope, root, topicId));
      const stable = withoutRuntimeState(resident ?? current ?? topic.node);
      runtimeOnly.push(reconcileNode(current, {
        ...stable,
        key: topic.node.key,
        kind: topic.node.kind,
        label: resident?.label ?? topic.node.label,
        root: topic.node.root,
        topicId,
        sessionPath: topic.node.sessionPath,
        open: topic.node.open,
        running: topic.node.running,
        status: topic.node.status,
        runtimeOnly: true,
        children: runtimeChildren(topic.node, resident ?? current),
      }));
    }
    return reconcileNode(project, { ...project, children: [...runtimeOnly, ...base] });
  });
  return nextTree.every((project, index) => project === tree[index]) ? tree : nextTree;
}

export function createProjectTreeRuntimeProjection() {
  const residentTopics = new Map<string, ProjectNode>();
  return {
    apply(
      tree: ProjectNode[],
      topics: ProjectRuntimeTopic[],
      excludedTopicIds: ReadonlySet<string> = noExcludedTopicIds,
      archivedTopicIds: ReadonlySet<string> = noExcludedTopicIds,
    ): ProjectNode[] {
      const archived = projectTreeEffectiveArchivedTopics(tree, archivedTopicIds);
      const catalogKeys = rememberResidentTopics(tree, residentTopics, excludedTopicIds);
      // tl2471: archived topicIds leave the runtime keys too, so the resident
      // entry of an archived topic prunes as soon as the catalog lacks it
      // instead of lingering on a stale snapshot's vote.
      pruneResidentTopics(residentTopics, catalogKeys, activeRuntimeTopicKeys(topics, excludedTopicIds, archived));
      return projectTreeApplyRuntimeTopics(tree, topics, excludedTopicIds, residentTopics, archived);
    },
  };
}

export function normalizeProjectTreeRuntimeSnapshot(payload: unknown): ProjectTreeRuntimeSnapshot {
  const value = (payload ?? {}) as Partial<ProjectTreeRuntimeSnapshot>;
  return { revision: value.revision ?? 0, topics: asArray(value.topics) };
}

export function onProjectTreeRuntimeChanged(cb: (event: ProjectTreeRuntimeSnapshot) => void): () => void {
  if (typeof window !== "undefined" && window.runtime) {
    return window.runtime.EventsOn("project-tree:runtime-changed", (payload?: unknown) => cb(normalizeProjectTreeRuntimeSnapshot(payload)));
  }
  return () => {};
}

export function bindProjectTreeRuntime(
  setTree: (update: (tree: ProjectNode[]) => ProjectNode[]) => void,
  getSnapshot: () => Promise<ProjectTreeRuntimeSnapshot> | undefined,
  excludedTopicIds: () => ReadonlySet<string>,
  archivedTopicIds: () => ReadonlySet<string> = () => noExcludedTopicIds,
) {
  let active = true;
  let snapshot: ProjectTreeRuntimeSnapshot | null = null;
  const projection = createProjectTreeRuntimeProjection();
  // tl2471: the confirmed-archived set rides every apply so a stale runtime
  // snapshot (event cadence decides the lag) can never rebuild an archived
  // shell after the tombstone's catalog-response fence has been released.
  const apply = (tree: ProjectNode[]) => snapshot ? projection.apply(tree, snapshot.topics, excludedTopicIds(), archivedTopicIds()) : tree;
  // tl2118 面 3：project-tree:runtime-changed 与 runtimeStateStore 推送走 rAF 帧级合流
  // （snapshot 仍同步更新供 catalog apply 即时读到最新值，setTree 折叠到每帧至多 1 次）。
  const flushTree = createRafSignal(() => {
    if (!active) return;
    setTree(apply);
  });
  const accept = (next: ProjectTreeRuntimeSnapshot) => {
    if (!active || (snapshot && next.revision < snapshot.revision)) return;
    snapshot = next;
    flushTree.schedule();
  };
  const unified = () => {
    const current = runtimeStateStore.getSnapshot();
    if (current) {
      const topics = runtimeStateStore.getFailed() ? current.topics.map(topic => ({ ...topic, node: { ...topic.node, running: false, status: "unknown" as const } })) : current.topics;
      snapshot = null;
      accept({ revision: current.revision, topics });
    }
  };
  const stopUnified = runtimeStateStore.subscribe(unified);
  const stop = onProjectTreeRuntimeChanged(next => { if (!runtimeStateStore.getSnapshot()) accept(next); });
  unified();
  if (!runtimeStateStore.getSnapshot()) void getSnapshot()?.then(next => { if (!runtimeStateStore.getSnapshot()) accept(next); }).catch(() => {});
  return {
    apply,
    dispose() {
      active = false;
      flushTree.cancel();
      stop();
      stopUnified();
    },
  };
}
