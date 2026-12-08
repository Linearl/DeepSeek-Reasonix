// tl2122 — BeaconUsagePanelSignals: fires one anonymous panel_open usage
// signal per mount-gated overlay panel (id + timestamp only, default-off on
// the Go side). Lives in a boundary-less leaf so the dynamic import and the
// signal side effects never ride the panel chunks themselves.
import { useEffect } from "react";

export function BeaconUsagePanelSignals({
  tasklistOpen,
  resourceOpen,
  workflowOpen,
  sessionWallOpen,
}: {
  tasklistOpen: boolean;
  resourceOpen: boolean;
  workflowOpen: boolean;
  sessionWallOpen: boolean;
}) {
  useEffect(() => {
    if (!tasklistOpen) return;
    let cancelled = false;
    void import("./lib/beaconUsageTelemetry")
      .then(({ notePanelOpen }) => {
        if (!cancelled) notePanelOpen("tasklist");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [tasklistOpen]);

  useEffect(() => {
    if (!resourceOpen) return;
    let cancelled = false;
    void import("./lib/beaconUsageTelemetry")
      .then(({ notePanelOpen }) => {
        if (!cancelled) notePanelOpen("resource");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [resourceOpen]);

  useEffect(() => {
    if (!workflowOpen) return;
    let cancelled = false;
    void import("./lib/beaconUsageTelemetry")
      .then(({ notePanelOpen }) => {
        if (!cancelled) notePanelOpen("workflow");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [workflowOpen]);

  useEffect(() => {
    if (!sessionWallOpen) return;
    let cancelled = false;
    void import("./lib/beaconUsageTelemetry")
      .then(({ notePanelOpen }) => {
        if (!cancelled) notePanelOpen("session_wall");
      })
      .catch(() => {});
    return () => {
      cancelled = true;
    };
  }, [sessionWallOpen]);

  return null;
}
