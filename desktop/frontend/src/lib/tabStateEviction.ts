import { runtimeStateStore } from "./runtimeStateStore";
import type { State } from "./useController";

// The runtime projection also covers background jobs that never dispatched
// a local turn. Its freshness and the local optimistic state are independent.
export function protectedRuntimeTabs(): Set<string> {
  const ids = new Set<string>();
  for (const { tabId, open, remote, freshness, state } of runtimeStateStore.getLatestSnapshot()?.sessions ?? []) {
    if (open && (remote || freshness !== "synced" || state.phase !== "idle" || state.running ||
        state.pendingPrompt || state.cancelRequested || state.backgroundJobs > 0 || state.pendingCards)) {
      ids.add(tabId);
    }
  }
  return ids;
}

export function canReleaseTabState(s: State | undefined): boolean {
  if (!s?.bootHydrated || !s.meta?.ready || !s.meta.sessionPath || s.meta.remote || s.meta.autopilot || s.meta.startupErr ||
      s.hydrating || s.hydrateError || s.historyOlderLoading || s.historyOlderError || s.backendActivationPending ||
      s.running || s.turnActive || s.live || s.backgroundJobs || s.cancelRequested || s.messageAction ||
      s.pendingPrompt || s.approval || s.ask || s.mcpInteraction || s.extensionForm ||
      s.pendingSubmissionId || s.awaitingTurnSubmissionId || s.pendingUser !== undefined ||
      s.queuedFollowup || s.deliveryRecoveryActive) return false;
  // Only the persisted prefix is reproducible. A failed save can leave a
  // non-streaming answer or a recovery notice behind that prefix.
  if (s.items.length > s.historyPrefixCount) return false;
  return !s.items.some((item) =>
    (item.kind === "user" && item.failed) ||
    (item.kind === "assistant" && item.streaming) || (item.kind === "tool" && item.status === "running"));
}
