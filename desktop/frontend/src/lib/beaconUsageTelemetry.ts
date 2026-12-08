// tl2122 — anonymous usage telemetry bridge (panel_open / dock_tab).
//
// Privacy contract (tl1979 / tl2122 delivery):
//   - identifiers only: the strings below are a FIXED ID vocabulary, never
//     user content, never file paths, never free-form input;
//   - counts only: each accepted event is one bounded (signal, bucket) count
//     on the existing fork beacon counters channel;
//   - default-off: nothing is recorded unless the Go-side
//     [desktop].experimental_beacon_usage_signals switch is on; the Go gate
//     re-validates every event against its closed allowlist and drops
//     duplicates, so this module is best-effort fire-and-forget.
//
// Connection shape: resolves window.go.main.App.RecordBeaconUsage at call
// time (desktopWebViewHeartbeat precedent — late-injected wails bindings stay
// resolvable, browser dev / test doubles without the binding are silent
// no-ops). This module is dynamically imported from main.tsx AFTER first
// paint, so it never joins the initial JS bundle.

/** Closed panel id vocabulary — mirrors desktop/internal/desktop/beaconusage
 *  AllowedPanelIDs (Go is the authority; this list exists only so call sites
 *  stay typo-free). Settings panes ride the SettingsTab union. */
export type UsagePanelId =
  | "workspace"
  | "tasklist"
  | "history"
  | "collab_hub"
  | "collab_inbox"
  | "collab_chat"
  | "terminal"
  | "heartbeat"
  | "trash"
  | "workflow"
  | "session_wall"
  | "resource"
  | "feedback"
  | "session_monitor"
  | "command_palette"
  | "shortcuts"
  | `settings_${string}`;

/** Closed dock tab id vocabulary — mirrors dockTabs.ts DockTabId. */
export type UsageDockTabId =
  | "context"
  | "files"
  | "changed"
  | "remote"
  | "todos"
  | "artifacts"
  | "references"
  | "subagents";

const SIGNAL_PANEL_OPEN = "panel_open";
const SIGNAL_DOCK_TAB = "dock_tab";

/** Module-level kill switch: once a binding proves missing (browser dev,
 *  harness doubles without the method), stop calling entirely — one probe
 *  per session instead of one failed property read per event. */
let bindingMissing = false;

function bindings(): { record: (signal: string, bucket: string, ts: number) => Promise<void> } | null {
  if (bindingMissing || typeof window === "undefined") return null;
  const app = window.go?.main?.App as unknown as {
    RecordBeaconUsage?: (signal: string, bucket: string, ts: number) => Promise<void>;
  } | null;
  if (!app || typeof app.RecordBeaconUsage !== "function") {
    bindingMissing = true;
    return null;
  }
  const record = app.RecordBeaconUsage.bind(app);
  return { record: (signal, bucket, ts) => Promise.resolve(record(signal, bucket, ts)) };
}

/** Fire-and-forget one panel_open event. Never throws, never awaits. */
export function notePanelOpen(panelId: UsagePanelId): void {
  const channel = bindings();
  if (!channel) return;
  try {
    void channel.record(SIGNAL_PANEL_OPEN, panelId, Date.now()).catch(() => {});
  } catch {
    // A partially initialized binding can still throw synchronously; the
    // beacon channel must never surface an error into the UI path.
  }
}

/** Fire-and-forget one dock_tab switch event. Never throws, never awaits. */
export function noteDockTab(tabId: UsageDockTabId): void {
  const channel = bindings();
  if (!channel) return;
  try {
    void channel.record(SIGNAL_DOCK_TAB, tabId, Date.now()).catch(() => {});
  } catch {
    // Same swallow posture as notePanelOpen.
  }
}

/** Test seam: reset the module-level binding-missing latch. */
export function __resetBeaconUsageForTest(): void {
  bindingMissing = false;
}
