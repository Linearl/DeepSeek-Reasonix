type Binding = { sessionPath?: string; sessionGeneration?: number };

// Remote topic IDs are internal host/workspace/session routing keys. A cached
// row can outlive its remote metadata, so keep the wire format as a guard.
export function isRemoteTopicId(topicId?: string): boolean {
  return Boolean(topicId?.includes("\u0000"));
}

// The desktop omits zero on the wire. Once a path is bound, missing is
// generation zero, not permission to reuse a page from any generation.
export function sameGeneration(a?: number, b?: number): boolean {
  return (a ?? 0) === (b ?? 0);
}

// A delayed tab snapshot can predate a move to a different file.
export function olderSessionGeneration(current: Binding | undefined, incoming: Binding): boolean {
  return (incoming.sessionGeneration ?? 0) < (current?.sessionGeneration ?? 0);
}

/** True when a hydrate started for loadPath/loadGen still matches live meta. */
export function hydrateIdentityCurrent(
  loadPath: string,
  loadGeneration: number | undefined,
  metaPath: string | undefined,
  metaGeneration: number | undefined,
): boolean {
  const path = loadPath.trim();
  if (path && metaPath?.trim()) return metaPath.trim() === path && sameGeneration(loadGeneration, metaGeneration);
  if (loadGeneration !== undefined && metaGeneration !== undefined && metaGeneration !== loadGeneration) {
    return false;
  }
  return true;
}

// tl1403: a push for another path may be a delayed emission from the
// outgoing controller. Only a strictly newer generation establishes a move.
// A same-path move needs the same protection, even with identical fingerprints.
export function sessionRefresh(current: Binding | undefined, incoming: Binding, pageApplied = false): "merge" | "move" | "ignore" {
  const path = current?.sessionPath?.trim();
  if (!path || incoming.sessionPath === undefined) return "merge";
  const next = incoming.sessionPath.trim();
  const delta = (incoming.sessionGeneration ?? 0) - (current?.sessionGeneration ?? 0);
  // continuePathForOpen can resolve a parent to its continuation without
  // bumping the generation. Only the explicit open already delivered its page.
  if (pageApplied && next && delta === 0) return "merge";
  if (next && delta > 0) return "move";
  return next === path && delta === 0 ? "merge" : "ignore";
}
