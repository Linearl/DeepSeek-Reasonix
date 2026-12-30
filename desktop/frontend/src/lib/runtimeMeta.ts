export type RuntimeMetaSnapshot = {
  runtime?: { epoch?: string };
  running: boolean;
  /** Unix milliseconds for the currently active foreground turn. */
  turnStartedAt?: number;
  pendingPrompt?: boolean;
  backgroundJobs?: number;
  cancelRequested?: boolean;
  cancellable?: boolean;
  /** 任务461-P7 三级终止: escalation level (1 normal / 2 force grace / 3 force)
   * and the grace countdown's authoritative end (unix seconds, 0 = none). */
  stopLevel?: number;
  stopDeadlineUnix?: number;
  turnId?: string;
  /** Present only when the current reservation and the turn ledger agree. */
  turnSubmissionId?: string;
  turnStatus?: string;
  turnEventSeq?: number;
  turnReplayAfterSeq?: number;
};

export function foregroundRunningFromRuntimeMeta(meta: RuntimeMetaSnapshot): boolean {
  if (typeof meta.cancellable === "boolean") return meta.cancellable;
  if ((meta.backgroundJobs ?? 0) > 0 && !meta.pendingPrompt) return false;
  return Boolean(meta.running);
}
