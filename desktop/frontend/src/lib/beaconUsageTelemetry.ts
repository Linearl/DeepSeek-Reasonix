// tl2122 — anonymous usage telemetry tap (panel_open / dock_tab).
//
// Privacy contract (tl1979 / tl2122):
//   - identifiers only: fixed closed ID allowlist mirrored from Go
//     (desktop/internal/desktop/beaconusage); zero user content, zero file
//     paths, zero free-form input;
//   - counts only: each accepted event carries (signal, bucket, tsUnixMs) onto
//     the existing fork beacon counters channel via RecordBeaconUsage;
//   - default-off: Go enforces [desktop].experimental_beacon_usage_signals
//     (default false) + master [desktop].beacon_telemetry + env opt-out +
//     server-side closed allowlist and dedup;
//   - zero overlap: augments AppBindings via TypeScript module declaration
//     merging instead of editing lib/bridge.ts (keeps zero diff against
//     in-flight tl2116/tl2118 bridge changes) and resolves
//     window.go.main.App.RecordBeaconUsage dynamically at call time.

declare module "./bridge" {
  interface AppBindings {
    RecordBeaconUsage(signal: string, bucket: string, tsUnixMs: number): Promise<void>;
  }
}

export const ALLOWED_PANEL_IDS = new Set([
  "workspace",
  "tasklist",
  "history",
  "collab_hub",
  "collab_inbox",
  "collab_chat",
  "terminal",
  "heartbeat",
  "trash",
  "workflow",
  "session_wall",
  "resource",
  "feedback",
  "session_monitor",
  "command_palette",
  "shortcuts",
  "settings_general",
  "settings_models",
  "settings_model_stats",
  "settings_providers",
  "settings_bots",
  "settings_mcp",
  "settings_remote",
  "settings_localserver",
  "settings_skills",
  "settings_subagents",
  "settings_plugins",
  "settings_experimental",
  "settings_memory",
  "settings_hooks",
  "settings_diagnostics",
  "settings_shortcuts",
  "settings_permissions",
  "settings_sandbox",
  "settings_network",
  "settings_appearance",
  "settings_storage",
  "settings_updates",
] as const);

export const ALLOWED_DOCK_TAB_IDS = new Set([
  "context",
  "files",
  "changed",
  "remote",
  "todos",
  "artifacts",
  "references",
  "subagents",
] as const);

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
  | "settings_general"
  | "settings_models"
  | "settings_model_stats"
  | "settings_providers"
  | "settings_bots"
  | "settings_mcp"
  | "settings_remote"
  | "settings_localserver"
  | "settings_skills"
  | "settings_subagents"
  | "settings_plugins"
  | "settings_experimental"
  | "settings_memory"
  | "settings_hooks"
  | "settings_diagnostics"
  | "settings_shortcuts"
  | "settings_permissions"
  | "settings_sandbox"
  | "settings_network"
  | "settings_appearance"
  | "settings_storage"
  | "settings_updates";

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

const PANEL_OPEN_DEDUP_MS = 500;
const DOCK_TAB_DEDUP_MS = 200;

let clockFn: () => number = () => Date.now();
const lastPanelOpenAt = new Map<string, number>();
let lastDockTab: { id: string; at: number } | null = null;

// tl2123: round clock readings to non-negative integer Unix milliseconds at
// the frontend reporting boundary so a fractional clock source (e.g.
// performance.timeOrigin + performance.now()) can never emit a float into
// RecordBeaconUsage over Wails IPC.
function normalizeUnixMs(ts: number): number {
  return Number.isFinite(ts) && ts > 0 ? Math.round(ts) : 0;
}

/** Maps a SettingsTab id (e.g. "model-stats") to its closed settings_* bucket. */
export function settingsTabToPanelId(tab: string): UsagePanelId | null {
  const normalized = `settings_${tab.trim().toLowerCase().replace(/-/g, "_")}`;
  return ALLOWED_PANEL_IDS.has(normalized as UsagePanelId) ? (normalized as UsagePanelId) : null;
}

function resolveRecorder(): ((signal: string, bucket: string, ts: number) => Promise<void>) | null {
  if (typeof window === "undefined") return null;
  const app = window.go?.main?.App as unknown as {
    RecordBeaconUsage?: (signal: string, bucket: string, ts: number) => Promise<void>;
  } | null;
  if (!app || typeof app.RecordBeaconUsage !== "function") return null;
  return app.RecordBeaconUsage.bind(app);
}

/** Fire-and-forget one panel_open event (id + timestamp). Rejects any
 *  non-allowlisted bucket and suppresses duplicate emissions within the dedup
 *  window. Returns true iff dispatched to the bridge. */
export function notePanelOpen(panelId: string): boolean {
  const id = panelId.trim();
  if (!ALLOWED_PANEL_IDS.has(id as UsagePanelId)) return false;
  const now = normalizeUnixMs(clockFn());
  const prev = lastPanelOpenAt.get(id);
  if (prev !== undefined && now - prev >= 0 && now - prev < PANEL_OPEN_DEDUP_MS) {
    return false;
  }
  const record = resolveRecorder();
  if (!record) return false;
  lastPanelOpenAt.set(id, now);
  try {
    void Promise.resolve(record(SIGNAL_PANEL_OPEN, id, now)).catch(() => {});
  } catch {
    // Partially initialized Wails bindings may throw synchronously; never leak to UI.
  }
  return true;
}

/** Fire-and-forget one dock_tab switch event. Rejects any non-allowlisted tab
 *  id and suppresses rapid duplicate consecutive emissions of the same tab.
 *  Returns true iff dispatched to the bridge. */
export function noteDockTab(tabId: string): boolean {
  const id = tabId.trim();
  if (!ALLOWED_DOCK_TAB_IDS.has(id as UsageDockTabId)) return false;
  const now = normalizeUnixMs(clockFn());
  if (lastDockTab && lastDockTab.id === id && now - lastDockTab.at >= 0 && now - lastDockTab.at < DOCK_TAB_DEDUP_MS) {
    return false;
  }
  const record = resolveRecorder();
  if (!record) return false;
  lastDockTab = { id, at: now };
  try {
    void Promise.resolve(record(SIGNAL_DOCK_TAB, id, now)).catch(() => {});
  } catch {
    // Same swallow posture as notePanelOpen.
  }
  return true;
}

/** Test seam: reset dedup state and optionally inject a deterministic clock. */
export function __resetBeaconUsageForTest(nowFn?: () => number): void {
  lastPanelOpenAt.clear();
  lastDockTab = null;
  clockFn = nowFn ?? (() => Date.now());
}
