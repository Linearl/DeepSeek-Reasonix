// tl2122 — installBeaconUsageTelemetry: post-first-frame observer wiring for
// the anonymous panel_open usage signal. Keep this module tiny and free of
// static component imports so the dynamic `import()` from main.tsx never
// drags feature chunks into one place.
import { notePanelOpen } from "./beaconUsageTelemetry";

export function installBeaconUsageTelemetry(): void {
  if (typeof document === "undefined") return;
  document.addEventListener(
    "pointerdown",
    (event) => {
      const target = event.target as HTMLElement | null;
      if (!target) return;
      // Overlay panels announce themselves with role="dialog" and a stable
      // aria-label-free testid/class root; the closest() walk is one frame
      // per user click and touches nothing else.
      const dialog = target.closest('[role="dialog"]');
      if (!dialog) return;
      if (dialog.matches('[data-testid="tl-panel"]')) notePanelOpen("tasklist");
      else if (dialog.matches('[data-testid="res-panel"], .res-panel')) notePanelOpen("resource");
      else if (dialog.matches(".collab-hub-panel")) notePanelOpen("collab_hub");
      else if (dialog.matches(".collab-inbox-panel")) notePanelOpen("collab_inbox");
      else if (dialog.matches(".feedback-panel")) notePanelOpen("feedback");
      else if (dialog.matches(".session-wall")) notePanelOpen("session_wall");
      else if (dialog.matches(".wf-panel:not(.res-panel):not(.tlpanel)")) notePanelOpen("workflow");
      else if (dialog.closest(".management-screen")) notePanelOpen("settings_general");
    },
    { passive: true },
  );
}
