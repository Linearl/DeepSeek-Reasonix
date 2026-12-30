import { CODE_PREFIX, isTurnNotRunning } from "./inboxError";

// tl2567 停止简化: the escalation press route (escalateStop) is retired —
// every stop click rides the one idempotent entry (requestInboxCancel below).

export type InboxCancelReceipt = {
  discardedItemIds: string[];
  warning?: string;
};

export type CancelOutcome = InboxCancelReceipt & {
  restoredText?: string;
  /** tl1931 档①: set when the stop request failed to reach the backend so
   * Composer can surface a visible receipt even when the controller handled
   * the rejection locally instead of rethrowing. */
  failed?: boolean;
  /** tl1931 档①: localized failure text paired with failed=true. */
  error?: string;
};

type InboxCancelBridge = {
  CancelTab(tabId: string): Promise<void>;
  CancelTabWithResult?(tabId: string): Promise<{ tabId: string; cancelled: boolean; ownerElsewhere: boolean; noRunningTurn: boolean }>;
  CancelTabWithInboxItems(tabId: string, itemIds: string[]): Promise<void>;
  CancelTabWithInboxItemsResult?(tabId: string, itemIds: string[]): Promise<InboxCancelReceipt>;
  InterruptTurnForTab?(tabId: string, turnId: string): Promise<void>;
  InterruptTurnWithInboxItemsForTab?(tabId: string, turnId: string, itemIds: string[]): Promise<InboxCancelReceipt>;
};

// An idle turn has already settled. A stale target or a lost reply must not
// be retried as an unnumbered stop: that could cancel the following turn.
export async function requestSessionCancel(
  app: InboxCancelBridge,
  tabId: string,
  itemIds: string[],
  turnId?: string,
): Promise<InboxCancelReceipt> {
  try {
    return await requestInboxCancel(app, tabId, itemIds, turnId);
  } catch (error) {
    if (isTurnNotRunning(error)) return { discardedItemIds: [] };
    throw error;
  }
}

export async function requestInboxCancel(
  app: InboxCancelBridge,
  tabId: string,
  itemIds: string[],
  turnId?: string,
): Promise<InboxCancelReceipt> {
  if (turnId && itemIds.length > 0 && typeof app.InterruptTurnWithInboxItemsForTab === "function") {
    const receipt = await app.InterruptTurnWithInboxItemsForTab(tabId, turnId, itemIds);
    return {
      discardedItemIds: Array.isArray(receipt?.discardedItemIds) ? receipt.discardedItemIds.map(String) : [],
      warning: receipt?.warning?.trim() || undefined,
    };
  }
  if (turnId && itemIds.length === 0 && typeof app.InterruptTurnForTab === "function") {
    await app.InterruptTurnForTab(tabId, turnId);
    return { discardedItemIds: [] };
  }
  if (turnId) throw new Error(`${CODE_PREFIX}turn_changed`);
  if (itemIds.length > 0 && typeof app.CancelTabWithInboxItemsResult === "function") {
    const receipt = await app.CancelTabWithInboxItemsResult(tabId, itemIds);
    return {
      discardedItemIds: Array.isArray(receipt?.discardedItemIds) ? receipt.discardedItemIds.map(String) : [],
      warning: receipt?.warning?.trim() || undefined,
    };
  }
  if (itemIds.length > 0) {
    // Compatibility fallback: an old backend has no per-item receipt, so
    // durable messages remain in the queue instead of returning to the draft.
    await app.CancelTabWithInboxItems(tabId, itemIds);
  } else if (typeof app.CancelTabWithResult === "function") {
    // Session-level stop: the backend reports whether the turn belongs to
    // another process instead of leaving the user with a generic failure.
    const outcome = await app.CancelTabWithResult(tabId);
    if (outcome?.ownerElsewhere) throw new Error(`${CODE_PREFIX}owner_elsewhere`);
  } else {
    await app.CancelTab(tabId);
  }
  return { discardedItemIds: [] };
}
