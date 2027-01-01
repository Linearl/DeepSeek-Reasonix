import { useSyncExternalStore } from "react";

// Keep the original key and explicit choices. With no preference, the
// overview shows costs first and leaves secondary session metrics folded.

const STORAGE_KEY = "reasonix-session-metrics-fold";

let current = true;
let hydrated = false;
const listeners = new Set<() => void>();

function emit(): void {
  for (const listener of listeners) listener();
}

function readStored(): boolean {
  try {
    return localStorage.getItem(STORAGE_KEY) !== "expanded";
  } catch {
    return true; // Storage unavailable (hardened webviews): keep the default.
  }
}

export function getSessionMetricsCollapsed(): boolean {
  if (!hydrated) {
    hydrated = true;
    current = readStored();
  }
  return current;
}

export function setSessionMetricsCollapsed(collapsed: boolean): void {
  const next = collapsed === true;
  if (getSessionMetricsCollapsed() === next) return;
  current = next;
  try {
    localStorage.setItem(STORAGE_KEY, next ? "collapsed" : "expanded");
  } catch {
    // Storage may be unavailable; the in-memory value still applies this run.
  }
  emit();
}

export function useSessionMetricsCollapsed(): boolean {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    getSessionMetricsCollapsed,
    () => true,
  );
}

/** 测试隔离口：清掉水合态与存储键，让每个用例从默认态起跑。 */
export function resetSessionMetricsFoldForTests(): void {
  try {
    localStorage.removeItem(STORAGE_KEY);
  } catch {
    /* ignore */
  }
  hydrated = false;
  current = true;
  emit();
}
