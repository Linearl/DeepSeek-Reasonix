import { useCallback, useRef } from "react";
import { app } from "./bridge";
import { getLocale } from "./i18n";
import { requestSessionCancel, type CancelOutcome } from "./inboxCancel";
import { formatInboxCancelError } from "./inboxError";
import { asArray } from "./array";
import { invalidateSharedQuery } from "./queryCoalesce";
import type { State } from "./useController";

type CancelAction = { type: "unsend" } | { type: "cancel_requested" } |
  { type: "local_notice"; text: string; level: "warn"; preserveRuntime: true };

type CancelPorts = {
  activeTabId?: string;
  activeState: State;
  statesRef: { current: ReadonlyMap<string, State> };
  dispatchTo: (tabId: string, action: CancelAction) => void;
  bumpCancelHydrateSeq: (tabId: string) => number;
  cancelHydrateCurrent: (tabId: string, seq: number) => boolean;
  scheduleCancelReconcile: (tabId: string, attempt: number) => void;
};

export function useTurnCancel({
  activeTabId, activeState, statesRef, dispatchTo, bumpCancelHydrateSeq, cancelHydrateCurrent, scheduleCancelReconcile,
}: CancelPorts) {
  // A poll can still see idle while a submission is in flight. Retain its
  // own acknowledgment, including APIs that return no turn number.
  const admissions = useRef(new Map<string, Promise<unknown>>());
  const trackAdmission = useCallback((id: string, pending: Promise<unknown>) => {
    admissions.current.set(id, pending);
    const clear = () => { admissions.current.delete(id); };
    void pending.then(clear, clear);
  }, []);

  const cancelTab = useCallback(async (tabId: string, inboxItemIDs: string[], turnId?: string, submissionId?: string): Promise<Omit<CancelOutcome, "restoredText">> => {
    const seq = bumpCancelHydrateSeq(tabId);
    try {
      const exactAPIAvailable = inboxItemIDs.length > 0
        ? typeof app.InterruptTurnWithInboxItemsForTab === "function"
        : typeof app.InterruptTurnForTab === "function";
      if (!turnId && exactAPIAvailable) {
        const before = statesRef.current.get(tabId);
        const admission = submissionId ? admissions.current.get(submissionId) : undefined;
        // A list started before a void acknowledgment can still report idle.
        if (submissionId && !admission) invalidateSharedQuery("ListTabs", []);
        const target = asArray(await app.ListTabs()).find((tab) => tab.id === tabId);
        // A successor can be live before either of its events reaches this view.
        // A newly discovered turn ID alone cannot identify the pending message.
        if (!target || (submissionId && target.turnId && target.turnSubmissionId !== submissionId)) {
          return { discardedItemIds: [] };
        }
        turnId = target.turnId || undefined;
        if (submissionId && !turnId) {
          const receipt = await admission;
          if (receipt && typeof receipt === "object" && "turnId" in receipt) {
            if ("submissionId" in receipt && receipt.submissionId && receipt.submissionId !== submissionId) {
              return { discardedItemIds: [] };
            }
            if (typeof receipt.turnId === "string") turnId = receipt.turnId;
          } else if (admission) {
            // A display, invocation, recovery or goal is acknowledged without an ID.
            // Only a fresh reservation matching this exact submission can bind it.
            invalidateSharedQuery("ListTabs", []);
            const admitted = asArray(await app.ListTabs()).find((tab) => tab.id === tabId);
            if (admitted?.turnSubmissionId === submissionId) turnId = admitted.turnId;
          }
          if (!turnId) return { discardedItemIds: [] };
        }
        const now = statesRef.current.get(tabId);
        if (!cancelHydrateCurrent(tabId, seq) || !now || !before || now.sessionGen !== before.sessionGen ||
            now.turnLifecycleObservedAt !== before.turnLifecycleObservedAt || (now.activeTurnId && now.activeTurnId !== turnId)) {
          return { discardedItemIds: [] };
        }
      }
      const result = await requestSessionCancel(app, tabId, inboxItemIDs, turnId);
      if (result.warning) dispatchTo(tabId, { type: "local_notice", level: "warn", text: result.warning, preserveRuntime: true });
      return result;
    } catch (error) {
      // tl1931 档①: a failed stop MUST NOT flip running=false locally
      // (preserveRuntime: true) — otherwise the stop button vanishes while the
      // turn is still running on the backend. Also return failed/error so
      // Composer surfaces an immediate top-center toast in addition to the
      // transcript notice.
      const text = formatInboxCancelError(error, getLocale());
      dispatchTo(tabId, { type: "local_notice", level: "warn", text, preserveRuntime: true });
      return { discardedItemIds: [], failed: true, error: text };
    } finally {
      scheduleCancelReconcile(tabId, 0);
    }
  }, [bumpCancelHydrateSeq, cancelHydrateCurrent, dispatchTo, scheduleCancelReconcile, statesRef]);

  const cancelForTab = useCallback(async (tabId: string, inboxItemIDs: string[] = [], expected?: string): Promise<CancelOutcome> => {
    const cur = statesRef.current.get(tabId);
    if (expected && expected !== cur?.activeTurnId) return { discardedItemIds: [] };
    let restoredText: string | undefined;
    if (cur?.running && cur.pendingUser !== undefined) {
      restoredText = cur.pendingUser;
      dispatchTo(tabId, { type: "unsend" });
    } else {
      dispatchTo(tabId, { type: "cancel_requested" });
    }
    const result = await cancelTab(tabId, inboxItemIDs, expected || cur?.activeTurnId, cur?.pendingSubmissionId ?? cur?.awaitingTurnSubmissionId);
    return { restoredText, ...result };
  }, [cancelTab, dispatchTo, statesRef]);

  // Two messages may have the same text while neither has a turn number yet.
  // Guard the local withdrawal before mutating the transcript or calling the bridge.
  const { activeTurnId, lastTurnDoneAt, sessionGen } = activeState;
  const submissionId = activeState.pendingSubmissionId ?? activeState.awaitingTurnSubmissionId;
  const cancel = useCallback(async (inboxItemIDs: string[] = [], turnId = activeTurnId): Promise<CancelOutcome> => {
    if (!activeTabId) return { discardedItemIds: [] };
    const cur = statesRef.current.get(activeTabId);
    if (!cur || cur.sessionGen !== sessionGen || cur.lastTurnDoneAt !== lastTurnDoneAt ||
        (!turnId && (cur.activeTurnId || (cur.pendingSubmissionId ?? cur.awaitingTurnSubmissionId) !== submissionId))) {
      return { discardedItemIds: [] };
    }
    return cancelForTab(activeTabId, inboxItemIDs, turnId);
  }, [activeTabId, activeTurnId, submissionId, lastTurnDoneAt, sessionGen, cancelForTab, statesRef]);

  return { cancel, cancelForTab, trackAdmission };
}
