import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { canOpenSplit, isLocalSessionTab, loadSplitState, persistSplitState, type SplitState } from "./splitView";
import type { TabMeta } from "./types";

type SplitTarget = "primary" | "secondary" | "both";

export function useSplitView(tabs: readonly TabMeta[], activeTabId?: string) {
  const [{ splitState, splitTarget }, setView] = useState<{ splitState: SplitState; splitTarget: SplitTarget }>(
    () => ({ splitState: loadSplitState(), splitTarget: "primary" }),
  );

  // Persist committed layout changes only. The send target is session-local.
  const persisted = useRef(splitState);
  useLayoutEffect(() => {
    if (persisted.current === splitState) return;
    persistSplitState(splitState);
    persisted.current = splitState;
  }, [splitState]);

  const setSplitTarget = useCallback((target: SplitTarget) => {
    setView((current) => !current.splitState.secondaryTabId || current.splitTarget === target ? current : { ...current, splitTarget: target });
  }, []);

  const selection = useRef({ tabs, activeTabId });
  const toggleSplit = useCallback((tabId: string) => {
    setView((current) => {
      const closing = current.splitState.secondaryTabId === tabId;
      const { tabs, activeTabId } = selection.current;
      if (!closing && !canOpenSplit(tabs, activeTabId, tabId)) return current;
      return {
        splitState: { ...current.splitState, secondaryTabId: closing ? null : tabId },
        splitTarget: closing ? "primary" : current.splitTarget,
      };
    });
  }, []);

  // tl2584: a close can settle after another tab took the secondary pane.
  // Check the latest ID and clear both fields in the same update.
  const onTabClosed = useCallback((id: string) => {
    setView((current) => current.splitState.secondaryTabId !== id ? current : {
      splitState: { ...current.splitState, secondaryTabId: null },
      splitTarget: "primary",
    });
  }, []);

  useLayoutEffect(() => {
    selection.current = { tabs, activeTabId };
    const secondary = splitState.secondaryTabId;
    if (!secondary) return;
    // Metadata can still be loading on restore. Only a known conflict closes
    // a live split here. Confirmed tab removals are handled by onTabClosed.
    const primaryTab = tabs.find(tab => tab.id === activeTabId);
    const secondaryTab = tabs.find(tab => tab.id === secondary);
    if (secondary === activeTabId || (primaryTab && !isLocalSessionTab(primaryTab)) || (secondaryTab && !isLocalSessionTab(secondaryTab))) {
      onTabClosed(secondary);
    }
  }, [activeTabId, onTabClosed, splitState.secondaryTabId, tabs]);

  return { splitState, splitTarget, setSplitTarget, toggleSplit, onTabClosed };
}
