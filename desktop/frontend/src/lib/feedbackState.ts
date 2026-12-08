// Lightweight module state for FeedbackPanel (tl2115).
// Kept outside FeedbackPanel.tsx so App.tsx and desktop preference hooks can
// read/toggle visibility without statically pulling the FeedbackPanel UI chunk
// into the initial shell bundle.
import { reportFrontendLog } from "./frontendLog";

let feedbackOpen = false;
let feedbackEnabled = false;
const openListeners = new Set<(open: boolean) => void>();
const enabledListeners = new Set<(enabled: boolean) => void>();

export function isFeedbackOpen(): boolean {
  return feedbackOpen;
}

export function setFeedbackEnabled(next: boolean): void {
  if (feedbackEnabled === next) return;
  feedbackEnabled = next;
  if (!next) setFeedbackOpen(false);
  for (const listener of enabledListeners) listener(next);
}

export function setFeedbackOpen(next: boolean): void {
  // DIAG (task 121): see the matching note in lib/sessionMonitor.ts — listeners=
  // distinguishes a silent no-op click from a store change nobody renders.
  if (feedbackOpen === next) {
    reportFrontendLog("session-monitor", "feedback open request ignored", `requested=${next} current=${feedbackOpen} listeners=${openListeners.size}`);
    return;
  }
  feedbackOpen = next;
  reportFrontendLog("session-monitor", "feedback open changed", `open=${next} listeners=${openListeners.size}`);
  for (const listener of openListeners) listener(next);
}

export function onFeedbackOpenChange(cb: (open: boolean) => void): () => void {
  openListeners.add(cb);
  return () => openListeners.delete(cb);
}
