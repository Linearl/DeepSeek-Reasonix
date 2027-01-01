import { formatDurationLabel } from "./durationFormat";
import type { Translator } from "./i18n";

export interface RecoveryStatus {
  state?: "recovery_required" | string;
  call_id?: string;
  attempt_id?: string;
  requires_user_decision?: boolean;
  read_only?: boolean;
  phase?: string;
  reason?: string;
  next_attempt_at?: number;
  waited_ms?: number;
  wait_budget_ms?: number;
  waiting?: boolean;
  // Task 845 (user-ratified retry semantics): the queue face (429 — "service
  // busy, queued") and the quota long-wait face ("quota exhausted, resuming
  // in ~N"). Both waits stay cancellable; the strip keeps Stop available.
  queue?: boolean;
  quota_wait?: boolean;
  // Task 372 (visibility only): the task-243 A4 sliding-window counts, so the
  // strip can say "auto-retried N (N/limit) times" and name the give-up end
  // state. Admission semantics live in Go and are untouched here.
  budget_used?: number;
  budget_limit?: number;
  budget_exhausted?: boolean;
}

export interface RecoveryRetry {
  attempt: number;
  max: number;
  recovery?: RecoveryStatus;
}

export interface RecoveryEventFields {
  recovery?: RecoveryStatus;
  retryAttempt?: number;
  retryMax?: number;
}

export function recoveryNextAttemptSeconds(recovery: RecoveryStatus, now: number): number {
  return Math.max(0, Math.ceil(((recovery.next_attempt_at ?? now) - now) / 1000));
}

// Omit the clock for a stable screen-reader announcement of the same retry lane.
export function recoveryStatusText(t: Translator, retry: RecoveryRetry, now?: number): string {
  const r = retry.recovery;
  // Task 372 end state first: the budget window or the attempt cap refused
  // another round — name the termination instead of flipping to idle.
  if (r?.budget_exhausted) {
    const limit = r.budget_limit || retry.max;
    const used = r.budget_used || retry.attempt;
    return t("status.retryExhausted", { used, limit });
  }
  // Task 845 lane faces, before the generic budget/wait wording: the quota
  // long-wait names the reset expectation, the 429 queue names the busy
  // state — both keep the cancellable cue so Stop reads as available.
  // tl1299：等待秒数走统一格式化（配额等待可长达小时级，裸秒不可读），
  // 三处 {seconds} 均为预格式化时长标签（"45秒"/"2小时3分钟"）。
  if (r?.quota_wait) {
    if (now === undefined) return t("status.quotaWaitingAnnouncement");
    return t("status.quotaWaiting", { seconds: formatDurationLabel(recoveryNextAttemptSeconds(r, now), t) });
  }
  if (r?.queue) {
    if (now === undefined) return t("status.queueAnnouncement");
    return t("status.queuing", { seconds: formatDurationLabel(recoveryNextAttemptSeconds(r, now), t) });
  }
  // In-window frame carrying the budget counts: the "auto-retried N (N/limit)"
  // face the user asked for (372 scope 1).
  if (r?.budget_limit) {
    return t("status.retryingBudget", { used: r.budget_used ?? retry.attempt, limit: r.budget_limit });
  }
  if (!r?.waiting) return t("status.retrying", { attempt: retry.attempt, max: retry.max });
  if (now === undefined) return t(r.phase === "connect" ? "status.recoveryWaitTitleNetwork" : "status.recoveryWaitTitleProvider");
  const phase = t(r.phase === "connect" ? "status.recoveryNetwork" : "status.recoveryProvider");
  return t("status.recoveryWaiting", { seconds: formatDurationLabel(recoveryNextAttemptSeconds(r, now), t), phase });
}
