import { useCallback, useEffect, useRef, type Dispatch, type SetStateAction } from "react";
import { app } from "./bridge";
import type { ProjectNode } from "./types";

const noArchivedTopicIds: ReadonlySet<string> = new Set();

type RuntimeProjection = {
  apply(tree: ProjectNode[]): ProjectNode[];
  dispose(): void;
};

export function useProjectTreeRuntimeProjection(
  setTree: Dispatch<SetStateAction<ProjectNode[]>>,
  excludedTopicIds: () => ReadonlySet<string>,
  // tl2471: the confirmed-archived set — the projection reconciles it before
  // its runtimeOnly insertion so a stale runtime snapshot cannot rebuild an
  // archived topic as an empty shell.
  archivedTopicIds: () => ReadonlySet<string> = () => noArchivedTopicIds,
) {
  const projectionRef = useRef<RuntimeProjection | null>(null);
  useEffect(() => {
    let active = true;
    void import("./projectTreeRuntime").then((runtime) => {
      if (active) projectionRef.current = runtime.bindProjectTreeRuntime(
        setTree,
        () => app.GetProjectTreeRuntimeSnapshot?.(),
        excludedTopicIds,
        archivedTopicIds,
      );
    }).catch(() => {});
    return () => {
      active = false;
      projectionRef.current?.dispose();
    };
  }, [archivedTopicIds, excludedTopicIds, setTree]);
  return useCallback((tree: ProjectNode[]) => projectionRef.current?.apply(tree) ?? tree, []);
}
