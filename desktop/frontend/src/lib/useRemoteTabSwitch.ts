import { useCallback, type Dispatch, type MutableRefObject, type SetStateAction } from "react";
import { app } from "./bridge";
import { activateChannelTab, loadActiveChannelTabId } from "./channelTabStore";
import { activateSubagentReplayTab, loadActiveSubagentReplayTabId } from "./subagentReplayTabs";
import type { TabMeta } from "./types";

type RemoteTabSwitchOptions = {
  activeTabIdRef: MutableRefObject<string | undefined>;
  setActiveTabId: Dispatch<SetStateAction<string | undefined>>;
  beginNavigation: () => number;
  requireRegisteredNavigation: (seq: number) => Promise<void>;
  navigationCanComplete: (seq: number, kind: string, tabId: string) => boolean;
  navigationIsCurrent: (seq: number) => boolean;
  confirmBackendActiveTab: (tabId: string) => void;
  reassertVisibleTab: (kind: string, staleTabId: string) => Promise<void>;
};

// Channel and replay selections do not advance the backend navigation epoch.
// Capture their foreground at enqueue time, before either bridge call can wait.
export function captureRemoteForeground() {
  const channel = loadActiveChannelTabId();
  const replay = loadActiveSubagentReplayTabId();
  return () => channel === loadActiveChannelTabId() && replay === loadActiveSubagentReplayTabId();
}

// Remote surfaces hydrate from Serve events, not the local session history API.
export function useRemoteTabSwitch(options: RemoteTabSwitchOptions) {
  const {
    activeTabIdRef, setActiveTabId, beginNavigation, requireRegisteredNavigation, navigationCanComplete,
    navigationIsCurrent, confirmBackendActiveTab, reassertVisibleTab,
  } = options;
  return useCallback(async (meta: TabMeta, navigationIntentSeq?: number, foregroundCurrent = captureRemoteForeground()): Promise<boolean> => {
    if (!meta.remote) return false;
    const tabId = meta.id;
    const navigationSeq = navigationIntentSeq ?? beginNavigation();
    const previousTabId = activeTabIdRef.current;
    try {
      await requireRegisteredNavigation(navigationSeq);
      if (!navigationCanComplete(navigationSeq, "tab.switch-remote", tabId) || !foregroundCurrent()) {
        await reassertVisibleTab("tab.switch-remote", tabId);
        return false;
      }
      await app.SetActiveTab(tabId);
    } catch (error) {
      // OpenRemoteProjectTab can already have moved the backend selection.
      await reassertVisibleTab("tab.switch-remote", tabId);
      throw error;
    }
    if (!navigationIsCurrent(navigationSeq) || activeTabIdRef.current !== previousTabId || !foregroundCurrent()) {
      await reassertVisibleTab("tab.switch-remote", tabId);
      return false;
    }
    activeTabIdRef.current = tabId;
    setActiveTabId(tabId);
    confirmBackendActiveTab(tabId);
    activateChannelTab(null);
    activateSubagentReplayTab(null);
    return true;
  }, [activeTabIdRef, beginNavigation, confirmBackendActiveTab, navigationCanComplete, navigationIsCurrent, reassertVisibleTab, requireRegisteredNavigation, setActiveTabId]);
}
