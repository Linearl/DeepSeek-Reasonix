import { useCallback, useLayoutEffect, useRef, useState } from "react";
import { loadSplitState, persistSplitState, type SplitState } from "./splitView";

type SplitTarget = "primary" | "secondary" | "both";

export function useSplitView() {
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
    setView((current) => current.splitTarget === target ? current : { ...current, splitTarget: target });
  }, []);

  const toggleSplit = useCallback((tabId: string) => {
    setView((current) => {
      const secondaryTabId = current.splitState.secondaryTabId === tabId ? null : tabId;
      return { ...current, splitState: { ...current.splitState, secondaryTabId } };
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

  return { splitState, splitTarget, setSplitTarget, toggleSplit, onTabClosed };
}
