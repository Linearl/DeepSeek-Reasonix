import assert from "node:assert/strict";
import { createProjectTreeRuntimeProjection, projectTreeApplyRuntimeTopics } from "../lib/projectTreeRuntime";
import type { ProjectNode } from "../lib/types";

const catalog: ProjectNode[] = [
  { key: "project-a", kind: "project", label: "A", root: "/a", children: [
    { key: "known", kind: "topic", label: "Known", root: "/a", topicId: "known", children: [] },
  ] },
  { key: "project-b", kind: "project", label: "B", root: "/b", children: [] },
];
const overlaid = projectTreeApplyRuntimeTopics(catalog, [
  { scope: "project", workspaceRoot: "/a", node: {
    key: "known", kind: "topic", label: "Known live", root: "/a", topicId: "known", running: true, status: "thinking", children: [
      { key: "known-a", kind: "session", label: "Session A", topicId: "known", sessionPath: "/a/a.jsonl" },
      { key: "known-b", kind: "session", label: "Session B", topicId: "known", sessionPath: "/a/b.jsonl" },
    ],
  } },
  { scope: "project", workspaceRoot: "/b", node: {
    key: "new", kind: "topic", label: "New live", root: "/b", topicId: "new", running: true, status: "streaming", children: [],
  } },
]);
const shape = (tree: ProjectNode[]) => tree.map((project) => project.children?.map((topic) => [
  topic.topicId, topic.running, topic.runtimeOnly,
]));
assert.deepEqual(shape(overlaid), [[['known', true, undefined]], [['new', true, true]]]);
assert.equal(overlaid[0]?.children?.[0]?.children?.length, 2);
assert.deepEqual(shape(projectTreeApplyRuntimeTopics(overlaid, [])), [[['known', undefined, undefined]], []]);
assert.equal(projectTreeApplyRuntimeTopics(overlaid, [
  { scope: "project", workspaceRoot: "/a", node: {
    key: "known", kind: "topic", label: "Known live", root: "/a", topicId: "known", running: true, children: [],
  } },
], new Set(["known"]))[0]?.children?.length, 0);
assert.equal(projectTreeApplyRuntimeTopics(overlaid, [])[0]?.children?.[0]?.children?.length, 0);

const projects: ProjectNode[] = Array.from({ length: 100 }, (_, index) => ({
  key: `p-${index}`, kind: "project", label: `P ${index}`, root: `/p/${index}`, children: [],
}));
const topics = projects.map((project, index) => ({
  scope: "project", workspaceRoot: project.root, node: {
    key: `t-${index}`, kind: "topic" as const, label: `T ${index}`, root: project.root,
    topicId: `t-${index}`, running: true, status: "thinking" as const, children: [],
  },
}));
const hundred = projectTreeApplyRuntimeTopics(projects, topics);
assert.equal(hundred.reduce((count, project) => count + (project.children?.filter((topic) => topic.running).length ?? 0), 0), 100);

const colliding = projectTreeApplyRuntimeTopics([
  { key: "collision-a", kind: "project", label: "A", root: "/collision/a", children: [] },
  { key: "collision-b", kind: "project", label: "B", root: "/collision/b", children: [] },
], [
  { scope: "project", workspaceRoot: "/collision/a", node: {
    key: "shared-a", kind: "topic", label: "Shared A", root: "/collision/a", topicId: "shared",
    sessionPath: "/collision/a/a.jsonl", running: true, children: [],
  } },
  { scope: "project", workspaceRoot: "/collision/b", node: {
    key: "shared-b", kind: "topic", label: "Shared B", root: "/collision/b", topicId: "shared",
    sessionPath: "/collision/b/b.jsonl", open: true, children: [],
  } },
]);
assert.deepEqual(
  colliding.map((project) => project.children?.map((topic) => [topic.label, topic.sessionPath, topic.running, topic.open])),
  [[['Shared A', '/collision/a/a.jsonl', true, undefined]], [['Shared B', '/collision/b/b.jsonl', undefined, true]]],
  "runtime rows with the same topic id stay inside their project scope",
);

const stableProjection = createProjectTreeRuntimeProjection();
const stableCatalog: ProjectNode[] = [{
  key: "stable-project", kind: "project", label: "Stable", root: "/stable", children: [
    { key: "topic-a", kind: "topic", label: "A", root: "/stable", topicId: "a", createdAt: 300, lastActivityAt: 600, children: [] },
    { key: "topic-b", kind: "topic", label: "B", root: "/stable", topicId: "b", createdAt: 200, lastActivityAt: 500, children: [] },
    { key: "topic-c", kind: "topic", label: "C", root: "/stable", topicId: "c", createdAt: 100, lastActivityAt: 400, children: [] },
  ],
}];
const runtimeB = [{
  scope: "project", workspaceRoot: "/stable", node: {
    key: "topic-b", kind: "topic" as const, label: "B", root: "/stable", topicId: "b",
    open: true, running: false, children: [],
  },
}];
const projected = stableProjection.apply(stableCatalog, runtimeB);
assert.strictEqual(projected[0]?.children?.[0], stableCatalog[0]?.children?.[0], "an unrelated row keeps its object identity");
assert.strictEqual(projected[0]?.children?.[2], stableCatalog[0]?.children?.[2], "every unrelated row keeps its object identity");
const repeated = stableProjection.apply(projected, structuredClone(runtimeB));
assert.strictEqual(repeated, projected, "an equivalent runtime snapshot is a tree-level no-op");

const transientCatalog: ProjectNode[] = [{
  ...stableCatalog[0],
  children: [stableCatalog[0]!.children![0]!, stableCatalog[0]!.children![2]!],
}];
const transient = stableProjection.apply(transientCatalog, structuredClone(runtimeB));
const restoredRuntimeB = transient[0]?.children?.find((topic) => topic.topicId === "b");
assert.equal(restoredRuntimeB?.runtimeOnly, true, "a catalog-lag row remains marked as runtime-only");
assert.equal(restoredRuntimeB?.createdAt, 200, "a catalog-lag row retains its resident creation time");
assert.equal(restoredRuntimeB?.lastActivityAt, 500, "a catalog-lag row retains its resident activity time");
assert.deepEqual(
  [...(transient[0]?.children ?? [])]
    .sort((a, b) => (b.lastActivityAt || b.createdAt || 0) - (a.lastActivityAt || a.createdAt || 0))
    .map((topic) => topic.topicId),
  ["a", "b", "c"],
  "catalog lag cannot move the active row to a zero-time sort position",
);

const pruningProjection = createProjectTreeRuntimeProjection();
const pruningCatalog: ProjectNode[] = [{
  key: "pruning-project", kind: "project", label: "Pruning", root: "/pruning", children: [
    { key: "stale", kind: "topic", label: "Stale metadata", root: "/pruning", topicId: "stale", createdAt: 10, children: [] },
  ],
}];
pruningProjection.apply(pruningCatalog, []);
const emptyPruningCatalog: ProjectNode[] = [{ ...pruningCatalog[0]!, children: [] }];
pruningProjection.apply(emptyPruningCatalog, []);
const afterPrune = pruningProjection.apply(emptyPruningCatalog, [{
  scope: "project", workspaceRoot: "/pruning", node: {
    key: "fresh", kind: "topic", label: "Fresh runtime", root: "/pruning", topicId: "stale", running: true, children: [],
  },
}]);
assert.equal(afterPrune[0]?.children?.[0]?.label, "Fresh runtime", "deleted resident metadata is not resurrected");
assert.equal(afterPrune[0]?.children?.[0]?.createdAt, undefined, "deleted resident timestamps are released");

// ── tl2471: 归档后的 topic 不得随滞后 runtime 快照插回成空壳 ──────────────
// 归档只清 catalog；runtime 快照（事件节奏决定滞后时长）仍报该 topic。旧形态
// 在墓碑释放（reload 启动即释放；批量路径根本没有墓碑）后把它构造成
// runtimeOnly 节点插回 Global 分组——有名字无内容，折叠展开才消失。
// 修向（任务书方向 1）：确认归档集（会话期持久、commit 时入集、catalog 在册
// 即解除）在投影 runtimeOnly 插入前对账，拦住残留插回。

const archiveShellCatalog: ProjectNode[] = [
  { key: "global_folder", kind: "global_folder", label: "Global", children: [
    { key: "global_topic_stay", kind: "global_topic", label: "Stay", topicId: "stay", children: [] },
  ] },
];
const staleShellRuntimeTopic = {
  scope: "global",
  node: {
    key: "global_topic_shell-1", kind: "global_topic" as const, label: "Heartbeat shell",
    topicId: "shell-1", open: false, running: false, children: [],
  },
};
const noTombstones = new Set<string>();
const announcedArchived = new Set(["shell-1"]);

const shellProjection = createProjectTreeRuntimeProjection();
// 基线（bug 形态留证）：无归档集时滞后快照确实把 shell 插回——这是修前空壳
// 的机制本体，也是 B1 对偶的灵敏度基线。
const shellBugForm = shellProjection.apply(archiveShellCatalog, [structuredClone(staleShellRuntimeTopic)], noTombstones);
assert.equal(
  shellBugForm[0]?.children?.some((topic) => topic.runtimeOnly && topic.topicId === "shell-1"),
  true,
  "without an archived set the stale snapshot reinserts the archived shell (bug form)",
);

// A3：滞后快照 + 确认归档集 → 投影不得插入该节点。
const guardedAgainstStaleSnapshot = shellProjection.apply(
  archiveShellCatalog, [structuredClone(staleShellRuntimeTopic)], noTombstones, announcedArchived,
);
assert.equal(
  guardedAgainstStaleSnapshot[0]?.children?.some((topic) => topic.runtimeOnly && topic.topicId === "shell-1"),
  false,
  "a confirmed-archived topic is never reinserted from a stale runtime snapshot",
);

// A2：折叠/展开=重新拉 catalog 页+投影重对齐；空壳不得依赖折叠清除——
// 重复 apply（同路径 ×3 口径）任何一次都不出现。
for (let round = 0; round < 3; round += 1) {
  const refolded = shellProjection.apply(
    structuredClone(archiveShellCatalog), [structuredClone(staleShellRuntimeTopic)], noTombstones, announcedArchived,
  );
  assert.equal(
    refolded[0]?.children?.some((topic) => topic.runtimeOnly && topic.topicId === "shell-1"),
    false,
    `fold/unfold re-apply round ${round + 1} cannot resurrect the archived shell`,
  );
}

// B1 对偶：归档集为空（=墓碑释放后裸奔形态）必须仍能插回——修复不得把
// runtimeOnly 通道整体焊死（A5 的运行态表面还靠它）。
const bareGuard = shellProjection.apply(
  archiveShellCatalog, [structuredClone(staleShellRuntimeTopic)], noTombstones, new Set<string>(),
);
assert.equal(
  bareGuard[0]?.children?.some((topic) => topic.runtimeOnly && topic.topicId === "shell-1"),
  true,
  "an unannounced runtime topic still surfaces as runtime-only (B1/A5 sensitivity)",
);

// B2 对偶：还原形态——已归档 topic 回到 catalog 后，归档集必须解除对它的
// 压制（目录在册=权威未归档信号），否则还原会话永久丢失运行态合并。
const restoredCatalog: ProjectNode[] = [
  { key: "global_folder", kind: "global_folder", label: "Global", children: [
    { key: "global_topic_stay", kind: "global_topic", label: "Stay", topicId: "stay", children: [] },
    { key: "global_topic_shell-1", kind: "global_topic", label: "Restored shell", topicId: "shell-1", children: [] },
  ] },
];
const restoredOverlay = shellProjection.apply(
  restoredCatalog, [structuredClone(staleShellRuntimeTopic)], noTombstones, announcedArchived,
);
const restoredRow = restoredOverlay[0]?.children?.find((topic) => topic.topicId === "shell-1");
assert.equal(restoredRow?.runtimeOnly, undefined, "a restored catalog row is never suppressed as runtime-only");
assert.equal(restoredRow?.label, "Restored shell", "the restored catalog row keeps its catalog label");
assert.equal(restoredRow?.running, false, "the restored row merges the live runtime state again");

// A5：归档集不误伤未归档的活跃会话——运行态表面照常。
const activeRuntimeTopic = {
  scope: "global",
  node: {
    key: "global_topic_active", kind: "global_topic" as const, label: "Active live", topicId: "active-1",
    open: true, running: true, status: "streaming" as const, children: [],
  },
};
const withActiveNeighbor = shellProjection.apply(
  archiveShellCatalog,
  [structuredClone(staleShellRuntimeTopic), structuredClone(activeRuntimeTopic)],
  noTombstones,
  announcedArchived,
);
assert.equal(
  withActiveNeighbor[0]?.children?.some((topic) => topic.runtimeOnly && topic.topicId === "active-1" && topic.running === true),
  true,
  "unarchived live sessions keep the runtime-only surface (A5)",
);

// 纯函数面：直传 projectTreeApplyRuntimeTopics 的归档集同样拦住插回。
const directGuarded = projectTreeApplyRuntimeTopics(
  archiveShellCatalog, [structuredClone(staleShellRuntimeTopic)], noTombstones, undefined, announcedArchived,
);
assert.equal(
  directGuarded[0]?.children?.some((topic) => topic.runtimeOnly && topic.topicId === "shell-1"),
  false,
  "the pure apply surface honors the archived set too",
);
console.log("  PASS  project tree archived shell guards (tl2471)");
console.log("  PASS  project tree runtime projection");
