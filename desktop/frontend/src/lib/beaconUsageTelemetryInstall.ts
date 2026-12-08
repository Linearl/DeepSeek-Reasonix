// tl2122 — installBeaconUsageTelemetry: post-first-frame observer wiring for
// panel_open and dock_tab signals.
//
// Zero-overlap design: observes existing Zustand stores (layout, navigation,
// historyView, overlays), sessionMonitor open-change callback, and overlay
// dialog mount transitions via a lightweight MutationObserver — zero edits to
// App.tsx, bridge.ts, or any feature panel component, and dynamically imported
// from main.tsx after first paint (zero initial bundle impact).

import { useAppNavigationStore } from "../store/appNavigation";
import { useHistoryViewStore } from "../store/historyView";
import { useLayoutStore } from "../store/layout";
import { useOverlayStore } from "../store/overlays";
import { onSessionMonitorOpenChange } from "./sessionMonitor";
import {
  noteDockTab,
  notePanelOpen,
  settingsTabToPanelId,
  type UsagePanelId,
} from "./beaconUsageTelemetry";

const OVERLAY_PANEL_SELECTORS: ReadonlyArray<readonly [UsagePanelId, string]> = [
  ["tasklist", '[data-testid="tl-panel"]'],
  ["resource", '[data-testid="res-panel"]'],
  ["workflow", 'section.wf-panel[role="dialog"]'],
  ["session_wall", '.session-wall[role="dialog"]'],
  ["collab_hub", '.collab-hub-panel[role="dialog"]'],
  ["collab_inbox", '.collab-inbox-panel[role="dialog"]'],
  ["feedback", '.feedback-panel[role="dialog"]'],
];

let activeCleanup: (() => void) | null = null;

function isInsideHotStreamSubtree(node: Node): boolean {
  const el = node instanceof Element ? node : node.parentElement;
  if (!el || typeof el.closest !== "function") return false;
  return Boolean(el.closest(".transcript, .composer"));
}

export function installBeaconUsageTelemetry(): () => void {
  // Idempotent singleton guard: repeated installs never double-subscribe.
  if (activeCleanup) return activeCleanup;

  const disposers: Array<() => void> = [];

  // 1. Layout store: WorkspacePanel open, TerminalPanel open, and all 8 right-dock tab switches.
  let prevWorkspaceOpen = useLayoutStore.getState().workspacePanelOpen;
  let prevTerminalOpen = useLayoutStore.getState().terminalPanelOpen;
  let prevDockMode = useLayoutStore.getState().rightDockMode;
  disposers.push(
    useLayoutStore.subscribe((state) => {
      if (!prevWorkspaceOpen && state.workspacePanelOpen) {
        notePanelOpen("workspace");
      }
      prevWorkspaceOpen = state.workspacePanelOpen;

      if (!prevTerminalOpen && state.terminalPanelOpen) {
        notePanelOpen("terminal");
      }
      prevTerminalOpen = state.terminalPanelOpen;

      if (state.rightDockMode !== prevDockMode) {
        prevDockMode = state.rightDockMode;
        noteDockTab(state.rightDockMode);
      }
    }),
  );

  // 2. Navigation store: Settings (all 22 panes), TrashPage, Automation/HeartbeatPanel.
  let prevPage = useAppNavigationStore.getState().page;
  disposers.push(
    useAppNavigationStore.subscribe((state) => {
      const next = state.page;
      if (next.kind === "settings") {
        if (prevPage.kind !== "settings" || prevPage.tab !== next.tab) {
          const panelId = settingsTabToPanelId(next.tab);
          if (panelId) notePanelOpen(panelId);
        }
      } else if (next.kind === "trash" && prevPage.kind !== "trash") {
        notePanelOpen("trash");
      } else if (next.kind === "automation" && prevPage.kind !== "automation") {
        notePanelOpen("heartbeat");
      }
      prevPage = next;
    }),
  );

  // 3. HistoryView store: HistoryPanel open transition (null -> non-null).
  let prevHistOpen = useHistoryViewStore.getState().histView !== null;
  disposers.push(
    useHistoryViewStore.subscribe((state) => {
      const nextOpen = state.histView !== null;
      if (!prevHistOpen && nextOpen) {
        notePanelOpen("history");
      }
      prevHistOpen = nextOpen;
    }),
  );

  // 4. Overlay store: CommandPalette and ShortcutsCheatsheet.
  let prevPaletteOpen = useOverlayStore.getState().paletteOpen;
  let prevShortcutsOpen = useOverlayStore.getState().shortcutsOpen;
  disposers.push(
    useOverlayStore.subscribe((state) => {
      if (!prevPaletteOpen && state.paletteOpen) {
        notePanelOpen("command_palette");
      }
      prevPaletteOpen = state.paletteOpen;

      if (!prevShortcutsOpen && state.shortcutsOpen) {
        notePanelOpen("shortcuts");
      }
      prevShortcutsOpen = state.shortcutsOpen;
    }),
  );

  // 5. SessionMonitor panel open transition.
  let prevMonitorOpen = false;
  disposers.push(
    onSessionMonitorOpenChange((open) => {
      if (!prevMonitorOpen && open) {
        notePanelOpen("session_monitor");
      }
      prevMonitorOpen = open;
    }),
  );

  // 6. Mount-transition MutationObserver for App-local overlay panels
  //    (TasklistPanel, ResourcePanel, WorkflowPanel, SessionWallPanel,
  //    CollabHubPanel, CollabInboxPanel, FeedbackPanel). Ignores mutations
  //    inside .transcript / .composer so streaming turns incur zero scan work.
  if (typeof document !== "undefined" && typeof MutationObserver !== "undefined" && document.body) {
    const mounted = new Map<UsagePanelId, boolean>();
    for (const [id, selector] of OVERLAY_PANEL_SELECTORS) {
      mounted.set(id, Boolean(document.querySelector(selector)));
    }
    const syncOverlayPresence = () => {
      for (const [id, selector] of OVERLAY_PANEL_SELECTORS) {
        const present = Boolean(document.querySelector(selector));
        const wasPresent = mounted.get(id) ?? false;
        if (!wasPresent && present) {
          notePanelOpen(id);
        }
        mounted.set(id, present);
      }
    };
    const observer = new MutationObserver((records) => {
      let relevant = false;
      for (const rec of records) {
        if (rec.addedNodes.length === 0 && rec.removedNodes.length === 0) continue;
        if (isInsideHotStreamSubtree(rec.target)) continue;
        relevant = true;
        break;
      }
      if (relevant) syncOverlayPresence();
    });
    observer.observe(document.body, { childList: true, subtree: true });
    disposers.push(() => observer.disconnect());
  }

  const cleanup = () => {
    for (const dispose of disposers) {
      try {
        dispose();
      } catch {
        // Never throw during teardown.
      }
    }
    if (activeCleanup === cleanup) activeCleanup = null;
  };
  activeCleanup = cleanup;
  return cleanup;
}
